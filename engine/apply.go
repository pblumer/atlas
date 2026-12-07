package engine

import (
	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/expr"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// eventSubTrigger is the element type of an armed event-subprocess trigger (ADR-0082).
// It is excluded from a scope's active-child counter so an armed trigger never keeps
// the scope from completing; it is a real element instance in every other respect.
const eventSubTrigger = uint8(compiler.TypeEventSubProcessStart)

// complexReset is the element type of a complex gateway's reset marker (ADR-0551).
const complexReset = uint8(compiler.TypeComplexGatewayReset)

// firstErr returns the first non-nil error of a sequence, so a run of state
// mutations that each already ran can be checked once instead of after every call.
// The arguments are evaluated eagerly — correct in applyToState, where each step must
// be applied regardless of an earlier one's (in practice unreachable) failure.
func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// applyToState mutates state from a single event record. It is the one place
// state changes from a record, and it runs identically live (in the processor)
// and on recovery (replaying the log) — invariant I4. It must stay deterministic
// and side-effect-free: no time reads, no key generation, no I/O beyond the
// transaction. Timestamps and keys are read from the record, never produced here.
func applyToState(tx *stateTx, h model.RecordHeader, v *inflightValue) error {
	switch h.ValueType {
	case model.VTProcessInstance:
		switch h.Intent {
		case model.IntentActivated:
			// The creation time comes only from this event's header timestamp, so
			// replay rebuilds the identical value — invariants I4/I6. It rides on the
			// active record and is copied into the history record on completion below,
			// so a finished instance still reports when it started.
			v.process.CreatedAt = h.Timestamp
			// One process-instance activation touches several derived indices:
			// the instance record itself, the per-definition active counter and
			// last-activity for the O(1) runtime view / instances summary (ADR-0080/0083),
			// and — for a message-start instance — the per-key live counter a singleton
			// message start gates on (ADR-0094). All are event-driven, so replay rebuilds
			// them (I4/I6). firstErr applies them and reports the first failure.
			err := firstErr(
				tx.PutProcessInstance(h.Key, &v.process),
				tx.IncDefInstanceCount(v.process.ProcessDefKey),
				tx.SetDefLastActivity(v.process.ProcessDefKey, h.Timestamp),
			)
			// A child started by a call activity is indexed under the element instance
			// that started it, so tearing that element down finds its child by lookup
			// rather than by walking every live instance. The link comes off this
			// event's own record, so replay rebuilds the index identically (I4/I6).
			if err == nil && v.process.ParentElementInstanceKey != 0 {
				err = tx.PutChildByParent(v.process.ParentElementInstanceKey, h.Key)
			}
			if err == nil && v.process.CorrelationKey != "" {
				err = tx.IncrementActiveStartKey(v.process.ProcessDefKey, v.process.CorrelationKey)
			}
			return err
		case model.IntentCompleted, model.IntentTerminated:
			// Retain a history record so operators can inspect finished
			// instances, then drop the active record. The terminal state and
			// completion time come only from this event (its intent and header
			// timestamp), so replay rebuilds identical history — invariant I4,
			// ADR-0017.
			hist := v.process
			if h.Intent == model.IntentTerminated {
				hist.State = model.PITerminated
			} else {
				hist.State = model.PICompleted
			}
			hist.CompletedAt = h.Timestamp
			// The terminal event is the instance's last, so its position is the
			// instance's highest. Recording it lets history retention prove every event
			// is exported before hard-deleting the instance (ADR-0115). It comes only
			// from the event header, so replay rebuilds it identically (I4/I6).
			hist.CompletedPosition = h.Position
			// A finishing instance moves to the history, drops the active record, and
			// updates the derived counters: the active count down, the finished count up,
			// and last-activity stamped, so the summary reads both in O(1) (ADR-0083).
			err := firstErr(
				tx.PutProcessInstanceHistory(h.Key, &hist),
				tx.DeleteProcessInstance(h.Key, v.process.ProcessDefKey),
				tx.DecDefInstanceCount(v.process.ProcessDefKey),
				tx.IncDefCompletedCount(v.process.ProcessDefKey),
				tx.SetDefLastActivity(v.process.ProcessDefKey, h.Timestamp),
			)
			// The child is finished, so its reverse link goes with its active record —
			// the index holds live children only, which is what the teardown asks it for.
			if err == nil && v.process.ParentElementInstanceKey != 0 {
				err = tx.DeleteChildByParent(v.process.ParentElementInstanceKey, h.Key)
			}
			// A definition-declared history TTL schedules the record's hard delete: index the
			// finished instance by the purge due date the terminal event carries, so retention
			// selects candidates by asking what is due instead of walking the whole history
			// (ADR-0146). Zero means the definition declares no history TTL — nothing to index.
			if err == nil && hist.PurgeDueDate > 0 {
				err = tx.PutHistoryExpiry(hist.PurgeDueDate, h.Key)
			}
			// Releasing a message-start instance re-opens its correlation key so a later
			// message can start a fresh one (ADR-0094).
			if err == nil && v.process.CorrelationKey != "" {
				err = tx.DecrementActiveStartKey(v.process.ProcessDefKey, v.process.CorrelationKey)
			}
			// The instance's root scope tears down: drop any compensable records still held
			// under it so they never leak past the instance (ADR-0103).
			if err == nil {
				err = tx.DeleteCompensablesOfScope(h.Key)
			}
			return err
		case model.IntentPurged:
			// History retention hard-deletes a finished instance: its terminal record and
			// every per-instance history/live family (ADR-0115). Derived only from the
			// event — the instance key and the definition key it carries — so replay
			// reproduces the identical deletion (I4/I6). Deleting an already-absent key is
			// a no-op, so a re-applied purge (replay, or a double-enqueue) is idempotent.
			// The carried value also supplies the purge due date, so the scheduled-expiry
			// entry that nominated this instance is dropped with it (ADR-0146).
			return tx.PurgeInstanceHistory(h.Key, v.process.ProcessDefKey, v.process.PurgeDueDate)
		}

	case model.VTElementInstance:
		switch h.Intent {
		case model.IntentActivated:
			if err := tx.PutElementInstance(h.Key, &v.element); err != nil {
				return err
			}
			if v.element.BpmnElementType != eventSubTrigger {
				if err := tx.IncrementActiveChildren(v.element.FlowScopeKey); err != nil {
					return err
				}
			}
			// Retain a token-visit count per element so the Operations overlay can
			// show where tokens have flowed even after instances finish (ADR-0022).
			// Derived only from the event payload, so replay rebuilds it (I4). A
			// complex gateway's reset marker records a wait, not a token, so it is
			// neither a visit nor a step (ADR-0551).
			if v.element.BpmnElementType != complexReset {
				if err := tx.RecordElementVisit(v.element.ProcessDefKey, v.element.ProcessInstanceKey, v.element.ElementId); err != nil {
					return err
				}
				// Retain the same activation as an ordered, timestamped step so a single
				// instance can be replayed step by step (ADR-0046). The order comes from
				// the event header's timestamp and position, so replay rebuilds an
				// identically-ordered trail (I4).
				if err := tx.RecordElementStep(v.element.ProcessInstanceKey, h.Timestamp, h.Position, v.element.ElementId); err != nil {
					return err
				}
			}
			if err := tx.RecordElementReplay(v.element.ProcessInstanceKey, h.Timestamp, h.Position, v.element.ElementId, h.Key, v.element.TokenID, v.element.ParentTokenID, v.element.SourceFlowId, state.ReplayActivated); err != nil {
				return err
			}
			// The same step in the instance outline, unless it runs inside a
			// multi-instance iteration (ADR-0517): the bounded overview of a large
			// instance reads the outline instead of every iteration's steps.
			if err := tx.RecordOutlineStep(h.Key, &v.element, h.Timestamp, h.Position, state.ReplayActivated); err != nil {
				return err
			}
			// Persist MI body/round lineage as a deterministic read projection of
			// the same activation fact, including body activation position (ADR-0517).
			if err := tx.RecordMIActivation(h.Key, &v.element, h.Position); err != nil {
				return err
			}
			// Maintain the per-(definition, element) live-token counter and the
			// cumulative-visit counter so the runtime overlay reads them in
			// O(elements) rather than scanning every instance (ADR-0080).
			if err := tx.IncElementToken(v.element.ProcessDefKey, v.element.ElementId); err != nil {
				return err
			}
			// Count the arrow the token came over, so the heatmap can draw the sequence
			// flows and not only the shapes (ADR-0496). A catch armed
			// by an event-based gateway is not counted here: arming every branch is how
			// Atlas runs a deferred choice, not a token taking each arrow, so its flow
			// counts when the race is decided in its favour (the completion arm below).
			if v.element.SourceFlowId >= 0 && v.element.EventGatewayKey == 0 {
				if err := tx.IncFlowTakenAgg(v.element.ProcessDefKey, v.element.SourceFlowId); err != nil {
					return err
				}
			}
			return tx.IncElementVisitAgg(v.element.ProcessDefKey, v.element.ElementId)
		case model.IntentConditionLatched:
			// An armed non-interrupting conditional recorded what its condition was:
			// the value carries the latch, nothing else about the element changes, and
			// it is neither a visit nor a step
			// (ADR-draft-repeatable-conditional-events).
			return tx.PutElementInstance(h.Key, &v.element)
		case model.IntentCompleted, model.IntentTerminated:
			// Completion and termination are distinct token facts, not one "left the
			// element" fact: a completed element hands its token to a successor, a
			// terminated one (interrupted by a boundary event, torn down with its scope,
			// cancelled) does not — nothing downstream ever activates from it. The replay
			// fold needs to tell them apart, so each gets its own action code (ADR-0136).
			action := state.ReplayCompleted
			if h.Intent == model.IntentTerminated {
				action = state.ReplayTerminated
				// Retain the cancellation as its own counter, per instance and per
				// definition, so the overlay's history can say a token got here and
				// did not go on. Without it "passed through" is visits minus live
				// tokens, which counts a cancelled loser exactly like a winner — and
				// on an event-based gateway that is half of every decided race
				// (ADR-0249). Derived from the event payload
				// alone, like the visit beside it, so replay rebuilds it (I4).
				if err := tx.RecordElementTermination(v.element.ProcessDefKey, v.element.ProcessInstanceKey, v.element.ElementId); err != nil {
					return err
				}
				if err := tx.IncElementTerminationAgg(v.element.ProcessDefKey, v.element.ElementId); err != nil {
					return err
				}
			}
			if err := tx.RecordElementReplay(v.element.ProcessInstanceKey, h.Timestamp, h.Position, v.element.ElementId, h.Key, v.element.TokenID, v.element.ParentTokenID, v.element.SourceFlowId, action); err != nil {
				return err
			}
			if err := tx.RecordOutlineStep(h.Key, &v.element, h.Timestamp, h.Position, action); err != nil {
				return err
			}
			// Preserve completed/terminated MI rounds after live element cleanup;
			// old pre-index elements are left unindexed until a safe backfill.
			if err := tx.RecordMIEnd(h.Key, &v.element, h.Position, h.Intent == model.IntentTerminated); err != nil {
				return err
			}
			// The armed branch that won its race: the arrow from the gateway is now the
			// one the token took. A losing branch is terminated, never completed, so it
			// is never counted (ADR-0496).
			if h.Intent == model.IntentCompleted && v.element.EventGatewayKey != 0 && v.element.SourceFlowId >= 0 {
				if err := tx.IncFlowTakenAgg(v.element.ProcessDefKey, v.element.SourceFlowId); err != nil {
					return err
				}
			}
			// Terminating an element clears any incident it carried (a stuck job's,
			// ADR-0061); the delete is idempotent, so it is a no-op for the common
			// element with none.
			if err := tx.DeleteIncident(h.Key); err != nil {
				return err
			}
			if err := tx.DeleteElementInstance(h.Key, &v.element); err != nil {
				return err
			}
			if v.element.BpmnElementType != eventSubTrigger {
				if err := tx.DecrementActiveChildren(v.element.FlowScopeKey); err != nil {
					return err
				}
			}
			// A cancel end event completing marks its enclosing transaction scope cancelling, so
			// when that scope drains the transaction routes out its cancel boundary rather than
			// completing normally (ADR-0108). Derived from the committed Completed event, so replay
			// rebuilds it identically (I4/I6).
			if v.element.BpmnElementType == uint8(compiler.TypeCancelEndEvent) && h.Intent == model.IntentCompleted {
				if err := tx.SetCanceling(v.element.FlowScopeKey); err != nil {
					return err
				}
			}
			// A subprocess scope tearing down (normal completion or termination) drops any
			// compensable records still held under it — its element key is its children's
			// scope key — so they never leak past the scope (ADR-0103). A transaction is a
			// TypeSubProcess, so its cancelling marker is dropped on the same teardown (ADR-0108).
			if v.element.BpmnElementType == uint8(compiler.TypeSubProcess) {
				// The one subprocess that completes while marked cancelling is an event
				// subprocess whose cancel end fired: the compiler admits a cancel end only
				// directly in a transaction or in an event subprocess directly in one. Its
				// mark belongs to the transaction it ran in, which is its flow scope, so it
				// is handed on before it is dropped below — and the transaction, once
				// drained, routes out its cancel boundary
				// (ADR-0508).
				if h.Intent == model.IntentCompleted {
					cancelling, err := tx.IsCanceling(h.Key)
					if err != nil {
						return err
					}
					if cancelling {
						if err := tx.SetCanceling(v.element.FlowScopeKey); err != nil {
							return err
						}
					}
				}
				if err := tx.DeleteCompensablesOfScope(h.Key); err != nil {
					return err
				}
				if err := tx.DeleteCanceling(h.Key); err != nil {
					return err
				}
			}
			return tx.DecElementToken(v.element.ProcessDefKey, v.element.ElementId)
		}

	case model.VTJob:
		switch h.Intent {
		case model.IntentJobCreated, model.IntentJobAssigned, model.IntentJobFailed,
			model.IntentJobActivated, model.IntentJobTimedOut:
			// Assigning re-puts the job with its new assignee; failing re-puts it with
			// its new (decremented, worker-reported) retry count; activating and timing
			// out re-put it with its lease taken and released (ADR-0007). PutJob's
			// activatable-index write is idempotent and keyed on the job having retries
			// left and nothing holding it, so a still-retryable job stays open while an
			// exhausted, backing-off or leased one parks off the index (ADR-0042/0061).
			//
			// Creation stamps when the job opened from this event's header timestamp, the
			// same way an instance's CreatedAt is set: replay reads the identical header,
			// so it rebuilds the identical value (I4/I6). The re-puts carry it on the job
			// value they copied from state.
			if h.Intent == model.IntentJobCreated {
				v.job.CreatedAt = h.Timestamp
			}
			// A user task's turn leaves on the feed
			// (ADR-0510 §1). Whether a creation opens a
			// task is read before the put: a job re-created after an incident was open
			// all along, and is no new task.
			if kind, ok, err := userTaskFeedKind(tx, h, &v.job); err != nil {
				return err
			} else if ok {
				if err := putTaskFeedRow(tx, h, kind, &v.job); err != nil {
					return err
				}
			}
			if err := tx.PutJob(h.Key, &v.job); err != nil {
				return err
			}
			// Taking a task up and handing it back are kept as facts of their own, in the
			// order they happened, because the job keeps only who holds it now and goes
			// when it completes — and waiting and working time are the distance between
			// them (ADR-0496). Creation is neither: a task the model
			// assigns is in somebody's inbox, not yet in their hands.
			if kind := jobTakeKind(h.Intent, &v.job); kind != 0 {
				if err := tx.RecordJobTake(v.job.ProcessInstanceKey, h.Timestamp, h.Position, v.job.ElementInstanceKey, kind); err != nil {
					return err
				}
			}
			// Only creation opens a job. A re-put of one already open moves the
			// engine-wide count by nothing (ADR-0142).
			if h.Intent == model.IntentJobCreated {
				return tx.IncOpenJobs()
			}
			return nil
		case model.IntentJobCompleted, model.IntentJobCanceled:
			// The row first: it reads the element the task waited on, which the job's
			// end leaves in place until the element itself completes or terminates.
			if kind, ok, err := userTaskFeedKind(tx, h, &v.job); err != nil {
				return err
			} else if ok {
				if err := putTaskFeedRow(tx, h, kind, &v.job); err != nil {
					return err
				}
			}
			if err := tx.DeleteJob(h.Key, &v.job); err != nil {
				return err
			}
			return tx.DecOpenJobs()
		}

	case model.VTEntitlement:
		switch h.Intent {
		case model.IntentEntitlementGranted:
			// A function of the event alone — no clock, no lookup, nothing derived
			// — which is what lets an access record rebuild identically from the log
			// years after the instance that produced it was deleted (I4/I6).
			if err := tx.PutEntitlement(&v.entitlement); err != nil {
				return err
			}
			// The grant leaves Atlas on the feed (ADR-0429 §5), keyed by where it
			// sits on the log and stamped with when it was recorded — both in the
			// header, so replay writes the identical row.
			return tx.PutFeedEntry(h.PartitionId, h.Position, h.Timestamp, state.FeedGranted, &v.entitlement)
		case model.IntentEntitlementRevoked:
			// A revocation written before holds left a history behind
			// (ADR-0346). The log is append-only and replayed
			// whole, so this arm cannot be deleted: an installation upgrading into
			// that record replays years of them.
			//
			// It drops the hold without a row, which is what those events meant and
			// all they can mean — the fields a row needs were never written. A
			// history that invented them would be worse than one that starts on the
			// day the family did.
			return tx.DeleteEntitlement(v.entitlement.Principal, v.entitlement.ItemID)
		}

	case model.VTEntitlementHistory:
		if h.Intent == model.IntentEntitlementRevoked {
			// Closing a hold reads the hold. That is a departure from the arm above
			// and stays inside I4/I6, which require the fold to be deterministic and
			// free of side effects, not free of reads: it reads state this same
			// pipeline built, through the same indexed batch, in the same order, live
			// and on replay alike. Everything that could *not* be derived that way —
			// the moment, the reason, who decided — travels in the event.
			e := &v.entitlementEnd
			var row *model.EntitlementHistoryValue
			if e.Exact {
				// One position, the hold an order line granted
				// (ADR-0570).
				r, err := tx.EndHoldRow(e.Principal, e.ItemID, e.OrderID, e.VariantID,
					e.EndedAt, e.EndedReason, e.EndedBy)
				if err != nil || r == nil {
					return err
				}
				row = r
			} else {
				// The whole product: what every revocation written before positions
				// were keyed asked for, and still means. The feed has one row per
				// event, so it publishes the first hold ended. A store built by the
				// binary that wrote such an event held the product at most once; a
				// replay from an empty store can find more, and the rest are in the
				// history, not on the feed.
				rows, err := tx.EndEntitlementRows(e.Principal, e.ItemID, e.EndedAt, e.EndedReason, e.EndedBy)
				if err != nil || len(rows) == 0 {
					return err
				}
				row = &rows[0]
			}
			return tx.PutFeedEntry(h.PartitionId, h.Position, h.Timestamp, state.FeedRevoked, row)
		}

	case model.VTIncident:
		switch h.Intent {
		case model.IntentIncidentCreated:
			if err := tx.PutIncident(&v.incident); err != nil {
				return err
			}
			// Attribute the incident to the innermost multi-instance iteration or
			// body its element belongs to, so the MI history can count and filter
			// iterations that had incidents (ADR-0517). The scope chain is live
			// state, so live and replay attribute identically (I4).
			if err := tx.RecordMIIncidentRaised(&v.incident, h.Position); err != nil {
				return err
			}
			return putIncidentFeedRow(tx, h, state.FeedIncidentRaised, &v.incident)
		case model.IntentIncidentResolved:
			// The row first: it reads the element the incident parked, which the
			// resolution leaves in place, and the incident it names is the one the
			// event carries.
			if err := putIncidentFeedRow(tx, h, state.FeedIncidentResolved, &v.incident); err != nil {
				return err
			}
			if err := tx.RecordMIIncidentResolved(&v.incident, h.Position); err != nil {
				return err
			}
			return tx.DeleteIncident(v.incident.ElementInstanceKey)
		}

	case model.VTVariable:
		switch h.Intent {
		case model.IntentVariableCreated, model.IntentVariableUpdated:
			if err := tx.PutVariable(&v.variable); err != nil {
				return err
			}
			// Retain the change as an ordered, timestamped snapshot so a single
			// instance's replay can show the variable values as of each step
			// (ADR-0048). Derived only from the event header (timestamp/position)
			// and the variable value, so replay rebuilds it identically (I4).
			return tx.RecordVariableSnapshot(h.Timestamp, h.Position, &v.variable)
		case model.IntentVariableElementSet:
			// One element of a list, named rather than carried: the fold reads the
			// collection, sets the element and writes it back
			// (ADR-0296). It is a function of the batch's
			// own state and of the event, so replay reaches the same list (I4).
			//
			// No snapshot of the list: snapshotting the whole collection each round is what
			// made the timeline grow with the square of the count. The element alone is
			// retained instead, the size of one result, so the replay can show the
			// collection as each round left it and the history stays linear
			// (ADR-0549). Only an element the fold actually set is
			// retained, so the history never claims a write the state did not take.
			applied, err := setVariableElement(tx, &v.variable)
			if err != nil || !applied {
				return err
			}
			return recordVariableElement(tx, h, &v.variable)
		case model.IntentVariableDeleted:
			// Dropping an activity-local scope on completion (ADR-0068). The delete is
			// idempotent and carries no snapshot: the local was scratch state, so its
			// removal is not part of the instance's variable timeline.
			return tx.DeleteVariable(v.variable.ScopeKey, v.variable.Name)
		}

	case model.VTDataObject:
		switch h.Intent {
		case model.IntentDataObjectCreated, model.IntentDataObjectStateChanged:
			if err := tx.PutDataObject(&v.dataObject); err != nil {
				return err
			}
			// Retain the change as an ordered, timestamped snapshot so the data
			// object's state history and provenance rebuild on replay — the data
			// analogue of the variable snapshot (ADR-0053, mirroring ADR-0048).
			// Derived only from the event (header timestamp/position and the value),
			// so replay rebuilds it identically (invariant I4).
			return tx.RecordDataObjectSnapshot(h.Timestamp, h.Position, &v.dataObject)
		}

	case model.VTTimer:
		switch h.Intent {
		case model.IntentTimerCreated:
			if err := tx.PutTimer(h.Key, &v.timer); err != nil {
				return err
			}
			return tx.IncPendingTimers()
		case model.IntentTimerTriggered, model.IntentTimerCanceled:
			// Both remove the timer from the due-date index; they differ only in the
			// side effect the command handler runs (a trigger may fire; a cancel does
			// not), which lives outside applyToState (ADR-0051). Either way the timer
			// stops pending, so both move the engine-wide count down (ADR-0142).
			if err := tx.DeleteTimer(h.Key, &v.timer); err != nil {
				return err
			}
			return tx.DecPendingTimers()
		}

	case model.VTMessageSubscription:
		switch h.Intent {
		case model.IntentSubscriptionCreated:
			if err := tx.PutMessageSubscription(&v.subscription); err != nil {
				return err
			}
			return tx.IncMessageSubscriptions()
		case model.IntentSubscriptionCorrelated:
			if err := tx.DeleteMessageSubscription(&v.subscription); err != nil {
				return err
			}
			return tx.DecMessageSubscriptions()
		}

	case model.VTMessage:
		// The message buffer (ADR-0370). Every field the store keys or keeps — the
		// message's key, its expiry and its id — was frozen into the event at command
		// time, so replay keeps and drops exactly what the live run did (I4, I6).
		//
		// Each also folds an event-log row (ADR-0472 §3): a message kept, taken
		// from the buffer, or expired while it still waited — never with its payload.
		switch h.Intent {
		case model.IntentMessageBuffered:
			if err := tx.PutBufferedMessage(h.Key, &v.message); err != nil {
				return err
			}
			bare := v.message.WithoutPayload()
			return tx.PutEventLogRow(h.PartitionId, h.Position, h.Timestamp, h.SourcePos, state.EventLogMessageKept, &bare)
		case model.IntentMessageIdRecorded:
			return tx.RecordMessageId(h.Key, &v.message)
		case model.IntentMessageConsumed:
			if err := tx.ConsumeBufferedMessage(h.Key, &v.message); err != nil {
				return err
			}
			bare := v.message.WithoutPayload()
			return tx.PutEventLogRow(h.PartitionId, h.Position, h.Timestamp, h.SourcePos, state.EventLogMessageTaken, &bare)
		case model.IntentMessageExpired:
			// An expiry also drops the id of a message delivered at once; only a message
			// that still waited was never received, and only that is a row.
			waited, err := tx.BufferedMessageWaits(h.Key, &v.message)
			if err != nil {
				return err
			}
			if err := tx.ExpireMessage(h.Key, &v.message); err != nil || !waited {
				return err
			}
			bare := v.message.WithoutPayload()
			return tx.PutEventLogRow(h.PartitionId, h.Position, h.Timestamp, h.SourcePos, state.EventLogMessageExpired, &bare)
		}

	case model.VTSignal:
		// A signal subscription's lifecycle mirrors a message subscription's: opened
		// when a signal catch activates, retired when a broadcast fires it. Same two
		// intents, a separate column family (ADR-0088).
		//
		// A correlation is a reception and an event-log row, unless it only cleared a
		// subscription whose element no longer waited; a start a broadcast caused is a
		// row and nothing else (ADR-0472 §2).
		switch h.Intent {
		case model.IntentSubscriptionCreated:
			return tx.PutSignalSubscription(&v.signalSub)
		case model.IntentSubscriptionCorrelated:
			if err := tx.DeleteSignalSubscription(&v.signalSub); err != nil || v.signalSub.Stale {
				return err
			}
			return tx.PutEventLogRow(h.PartitionId, h.Position, h.Timestamp, h.SourcePos, state.EventLogSignalReceived, &v.signalSub)
		case model.IntentSignalStarted:
			return tx.PutEventLogRow(h.PartitionId, h.Position, h.Timestamp, h.SourcePos, state.EventLogSignalStarted, &v.signalSub)
		}

	case model.VTMessageFlow:
		if h.Intent == model.IntentMessagePublished {
			// Retain the delivered message flow so the Operations collaboration view
			// can replay it. The record carries everything (receiver, message, key);
			// the timestamp and position come from this event's header, so replay
			// rebuilds identical history — invariant I4, ADR-0038. The event log keeps
			// the delivery too (ADR-0472 §3).
			if err := tx.RecordMessageFlow(h.Timestamp, h.Position, &v.messageFlow); err != nil {
				return err
			}
			return tx.PutEventLogRow(h.PartitionId, h.Position, h.Timestamp, h.SourcePos, state.EventLogMessageDelivered, &v.messageFlow)
		}

	case model.VTDispatch:
		if h.Intent == model.IntentDispatched {
			// A send, with how far it reached, frozen into the event at command time
			// (ADR-0472 §1). It is a row of the event log and nothing else.
			return tx.PutEventLogRow(h.PartitionId, h.Position, h.Timestamp, h.SourcePos, state.EventLogDispatched, &v.dispatch)
		}

	case model.VTActionOutcome:
		if h.Intent == model.IntentActionCompleted {
			// How one action ended (ADR-0429 §3). Everything the record holds — the
			// moment included — was frozen into the event at command time, so replay
			// rebuilds the identical record (I4, I6).
			if err := tx.PutActionOutcome(&v.actionOutcome); err != nil {
				return err
			}
			return tx.PutFeedEntry(h.PartitionId, h.Position, h.Timestamp, state.FeedOutcome, &v.actionOutcome)
		}

	case model.VTFeedRetention:
		if h.Intent == model.IntentFeedPruned {
			// The cut was frozen into the event by the sweep, so replay drops exactly
			// the rows the live run dropped (ADR-0429 §5, I4).
			return tx.PruneFeed(h.PartitionId, v.feedRetention.Through)
		}
		if h.Intent == model.IntentEventLogPruned {
			// The event log's cut, frozen the same way (ADR-0472 §4).
			return tx.PruneEventLog(h.PartitionId, v.feedRetention.Through)
		}

	case model.VTEnvironmentValue:
		// An environment value set or removed
		// (ADR-0582). The value, the actor and
		// the time are in the event, so replay rebuilds the identical set (I4, I6).
		if v.env == nil {
			return nil
		}
		switch h.Intent {
		case model.IntentEnvironmentValueSet:
			return tx.PutEnvironmentValue(v.env)
		case model.IntentEnvironmentValueRemoved:
			return tx.DeleteEnvironmentValue(v.env.Name)
		}

	case model.VTConditionalStart:
		// The latch of a conditional start: what the evaluation decided is in the
		// event; nothing is evaluated here.
		if v.condStart == nil {
			return nil
		}
		switch h.Intent {
		case model.IntentConditionalStartMet:
			return tx.PutConditionalStart(v.condStart, true)
		case model.IntentConditionalStartUnmet:
			return tx.PutConditionalStart(v.condStart, false)
		case model.IntentConditionalStartCleared:
			return tx.DeleteConditionalStart(v.condStart.ProcessId, v.condStart.ElementId)
		}

	case model.VTTriggerReceipt:
		switch h.Intent {
		case model.IntentTriggerReceived:
			// A directed trigger was applied (ADR-0425). Everything the receipt holds
			// is in the event — the instance key and the time were frozen into it —
			// so replay rebuilds the identical set (I4, I6).
			return tx.PutTriggerReceipt(v.trigger.Source, v.trigger.TriggerID, v.trigger.InstanceKey, v.trigger.At)
		case model.IntentTriggerReceiptsPruned:
			return tx.PruneTriggerReceipts(v.trigger.Cutoff)
		}

	case model.VTInboundDelivery:
		if h.Intent == model.IntentInboundDeliveryApplied {
			// Advance the external source's inbound high-water mark (ADR-0075). The
			// sequence comes only from the event payload, so replay rebuilds the
			// identical mark (invariant I4) and a duplicate publish that a replay
			// re-drives is skipped by handleMessagePublished's guard.
			return tx.PutInboundHighWater(v.inbound.SourceID, v.inbound.SourceSeq)
		}

	case model.VTVariableAudit:
		if h.Intent == model.IntentVariableAudited {
			// Retain who set a variable from outside the model — an operator override —
			// as append-only audit history (ADR-0098), the "who changed it" analogue of
			// the decision-evaluation record. The record carries everything (actor, scope,
			// name, value); the timestamp and position come from this event's header, so
			// replay rebuilds identical history without re-running the modify command
			// (invariants I4/I6).
			return tx.RecordVariableAudit(h.Timestamp, h.Position, &v.variableAudit)
		}

	case model.VTAuthorization:
		if h.Intent == model.IntentAuthorizationDecided && v.authorization != nil {
			// A policy decision (ADR-0475 §12). It was
			// made on the command path and frozen into the event; this only stores it, so
			// replay rebuilds the same evidence without evaluating any policy (I4/I6).
			return tx.RecordAuthorization(h.Position, v.authorization)
		}

	case model.VTTaskAnswer:
		if h.Intent == model.IntentTaskAnswered && v.taskAnswer != nil {
			// A person answered a user task (ADR-0554). The handler froze who, through
			// which form revision and where into the event; the header gives the time, so
			// replay rebuilds the same index rows (I4/I6).
			return tx.RecordTaskAnswer(h.Timestamp, h.Position, v.taskAnswer)
		}

	case model.VTAgentRun:
		if h.Intent == model.IntentAgentRunRecorded && v.agentRun != nil {
			// One fact of an agent's run (ADR-0566). The handler froze
			// the round, the sums and the bound into the event, so this is two plain
			// writes and replay rebuilds history and totals without asking a model
			// (I4/I6).
			return tx.RecordAgentRun(h.Timestamp, h.Position, v.agentRun)
		}

	case model.VTActionApproval:
		if h.Intent == model.IntentApprovalRecorded && v.approval != nil {
			// One fact about an approval — requested, answered or withdrawn — frozen on
			// the command path; stored as it is (I4/I6).
			return tx.RecordApprovalFact(h.Position, v.approval)
		}

	case model.VTOperatorAction:
		if h.Intent == model.IntentOperatorActed {
			// Retain who forced a step from outside the model — an operator completing a
			// parked job by hand — as append-only audit history (ADR-0159), the "who did
			// it, and why" analogue of the variable-override record. The record carries
			// everything (actor, reason, element, job); the timestamp and position come
			// from this event's header, so replay rebuilds identical history without
			// re-running the command (invariants I4/I6).
			return tx.RecordOperatorAction(h.Timestamp, h.Position, &v.operatorAct)
		}

	case model.VTProcessMigration:
		if h.Intent == model.IntentMigrated {
			// Rebind a running instance to another deployed version of its process
			// (ADR-0162). Everything the rewrite needs — both definition keys and the
			// whole element mapping — is on the event, so this fold computes nothing and
			// replay reproduces it exactly (invariants I4/I6). It is idempotent: the
			// rewrite is skipped unless the instance is still on the source version, so a
			// re-applied event moves no counter twice.
			return tx.MigrateInstance(&v.migration)
		}

	case model.VTVariableIndex:
		if h.Intent == model.IntentVariableIndexed {
			// Correct one variable's membership in the value index after its instance
			// moved to a version that declares something else (ADR-0244). The comparison
			// was made at command time against the compiled process, because this fold
			// cannot ask one anything; what arrives here is the answer, so replay
			// reproduces the same index from the log alone (invariants I4/I6).
			return tx.SetVariableIndexed(v.variableIndex.ProcessInstanceKey, v.variableIndex.Name, v.variableIndex.Indexed)
		}

	case model.VTDecisionEvaluation:
		if h.Intent == model.IntentDecisionEvaluated {
			// Retain how a business rule task's decision was made — its inputs, outputs
			// and trace — so an operator can inspect it live and after the fact
			// (ADR-0066). The worker already evaluated the decision off the processor
			// goroutine and froze the result onto the completion command; here we only
			// record what the event carries (header timestamp/position plus the frozen
			// evaluation), so replay rebuilds it without re-evaluating — invariants
			// I4/I6.
			if err := tx.RecordDecisionEvaluation(h.Timestamp, h.Position, &v.decisionEval); err != nil {
				return err
			}
			// Name the evaluation under the multi-instance iteration that made it, so
			// one iteration's decisions are read without the instance's others
			// (ADR-0517). The element is live when its job completes, so its scope
			// chain is state and replay attributes identically (I4).
			return tx.RecordMIDecision(&v.decisionEval, h.Timestamp, h.Position)
		}

	case model.VTCompensable:
		switch h.Intent {
		case model.IntentCompensableRecorded:
			// Retain a completed compensable activity under its scope, keyed by this
			// event's log position so a scope scan yields completion order (ADR-0103).
			// The record carries the scope, the activity, and its handler; the position
			// comes from the header, so replay rebuilds the identical index (I4/I6).
			return tx.RecordCompensable(h.Position, &v.compensable)
		case model.IntentCompensableConsumed:
			// The activity was compensated: drop its record so it compensates at most
			// once. The scope and sequence ride on the event, so replay deletes the
			// identical entry.
			return tx.DeleteCompensable(v.compensable.ScopeKey, v.compensable.Seq)
		}
	}
	return nil
}

// setVariableElement folds IntentVariableElementSet: element v.Index of the list
// variable at (v.ScopeKey, v.Name) becomes v's own value. A collection that is absent
// or not a list, or an index outside it, is a no-op rather than an error — the same
// tolerance setListElement had when it did this work in the behaviour, and the reason
// is unchanged: the loop that seeds the collection and the loop that fills it are the
// same loop, so a mismatch here is a bug to find in a test rather than a reason to
// stop a partition.
func setVariableElement(tx *stateTx, v *model.VariableValue) (bool, error) {
	cur, err := tx.GetVariable(v.ScopeKey, v.Name)
	if err != nil || cur == nil || cur.Kind != model.VarJSON {
		return false, err
	}
	elems, ok := expr.AsList(expr.FromStored(expr.KindJSON, false, cur.Text))
	if !ok || v.Index < 0 || int(v.Index) >= len(elems) {
		return false, nil
	}
	elems[v.Index] = expr.FromStored(toExprKind(v.Kind), v.Bool, v.Text)
	kind, b, text := expr.Classify(expr.ListOf(elems...))
	next := *cur
	next.Kind, next.Bool, next.Text = model.VarKind(kind), b, text
	return true, tx.PutVariable(&next)
}

// recordVariableElement retains an applied element write under the process instance
// that owns its scope, so the instance's purge takes it along. The scope is a
// multi-instance body, an element instance live in this very batch; its instance key is
// read from the batch's state, never from a clock, so replay files the row under the
// same key (I4). A scope that is no element instance — a write at an instance root,
// which no loop makes — has no body to show and is not retained.
func recordVariableElement(tx *stateTx, h model.RecordHeader, v *model.VariableValue) error {
	var ei model.ElementInstanceValue
	found, err := tx.GetElementInstanceInto(v.ScopeKey, &ei)
	if err != nil || !found {
		return err
	}
	return tx.RecordVariableElementSnapshot(ei.ProcessInstanceKey, h.Timestamp, h.Position, v)
}

// putIncidentFeedRow puts an incident raised or resolved on the feed (ADR-0435): a
// fact of the engine a receiver beyond Atlas can be told, keyed by where its record
// sits on the log. The definition the instance ran is read from the parked element,
// through the same indexed batch, live and on replay alike (I4); an element the batch
// no longer holds leaves it zero rather than failing the fold. The row carries the
// incident whole, and the feed decides what of it leaves: never the message, which is
// whatever text a worker or an expression produced.
func putIncidentFeedRow(tx *state.Tx, h model.RecordHeader, kind state.FeedKind, inc *model.IncidentValue) error {
	var definition uint64
	var ei model.ElementInstanceValue
	found, err := tx.GetElementInstanceInto(inc.ElementInstanceKey, &ei)
	if err != nil {
		return err
	}
	if found {
		definition = ei.ProcessDefKey
	}
	return tx.PutFeedIncident(h.PartitionId, h.Position, h.Timestamp, kind, definition, inc)
}

// userTaskFeedKind says which turn in a user task's life a job record is, and whether
// it is one at all (ADR-0510 §1): only the user-task
// type is a task; a creation is one only when no job of that key was open, which it
// reads through the same batch, live and on replay alike (I4); an assignment is a
// task taken on or given back by whether it names somebody. A failure, a lease or a
// timeout is no turn of a person's task.
func userTaskFeedKind(tx *stateTx, h model.RecordHeader, job *model.JobValue) (state.FeedKind, bool, error) {
	if job.JobType != compiler.UserTaskJobTypeIndex {
		return 0, false, nil
	}
	switch h.Intent {
	case model.IntentJobCreated:
		var open model.JobValue
		found, err := tx.GetJobInto(h.Key, &open)
		if err != nil || found {
			return 0, false, err
		}
		return state.FeedTaskCreated, true, nil
	case model.IntentJobAssigned:
		if job.Assignee != "" {
			return state.FeedTaskAssigned, true, nil
		}
		return state.FeedTaskUnassigned, true, nil
	case model.IntentJobCompleted:
		return state.FeedTaskCompleted, true, nil
	case model.IntentJobCanceled:
		return state.FeedTaskCancelled, true, nil
	}
	return 0, false, nil
}

// putTaskFeedRow puts a turn in a user task's life on the feed, keyed by where its
// record sits on the log, with the job as the record carries it, the job's key, and
// the element and definition read from the element instance the job waits on —
// through the same indexed batch, live and on replay alike (I4). An element the batch
// no longer holds leaves both zero rather than failing the fold. The row carries the
// job whole, and the feed decides what of it leaves: never the assignee's name.
func putTaskFeedRow(tx *state.Tx, h model.RecordHeader, kind state.FeedKind, job *model.JobValue) error {
	var (
		definition uint64
		element    int32
		ei         model.ElementInstanceValue
	)
	found, err := tx.GetElementInstanceInto(job.ElementInstanceKey, &ei)
	if err != nil {
		return err
	}
	if found {
		definition, element = ei.ProcessDefKey, ei.ElementId
	}
	return tx.PutFeedTask(h.PartitionId, h.Position, h.Timestamp, kind, definition, h.Key, element, job)
}

// jobTakeKind says whether a job event took the task up — a claim by a person, a lease
// by a Worker — or handed it back: an unclaim, a lease that ran out, a failure reported
// by the Worker that held it. 0 for every other event.
func jobTakeKind(intent model.Intent, job *model.JobValue) byte {
	switch intent {
	case model.IntentJobActivated:
		return state.JobTaken
	case model.IntentJobAssigned:
		if job.Assignee != "" {
			return state.JobTaken
		}
		return state.JobReleased
	case model.IntentJobFailed, model.IntentJobTimedOut:
		return state.JobReleased
	}
	return 0
}
