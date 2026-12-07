// Package model defines the records that flow through Atlas and their
// on-disk binary encoding.
//
// Everything the engine processes is a keyed [Record] discriminated by a
// (ValueType, Intent) pair. Commands are intentions and are never persisted;
// events are facts and are appended to the write-ahead log. State is the fold
// of all events. See docs/architecture/data-model.md for the full reference.
//
// The encoding here is the internal log format: a hand-written binary layout
// behind an explicit version byte (ADR-0009). It is deliberately reflection-
// free so that encoding an event on the processor hot path does not allocate
// (invariant I1); callers reuse a single buffer across records.
package model

// RecordType distinguishes the three kinds of record. Only events are written
// to the log; commands and rejections are processed but never persisted.
type RecordType uint8

const (
	// RecordCommand is an intention submitted to the processor. It may be
	// rejected and is never persisted.
	RecordCommand RecordType = iota
	// RecordEvent is a fact that already happened. It is appended to the log
	// and is the only record type that is persisted.
	RecordEvent
	// RecordCommandRejection records that a command was refused. It is not
	// persisted; it is surfaced to the submitter.
	RecordCommandRejection
)

func (t RecordType) String() string {
	switch t {
	case RecordCommand:
		return "Command"
	case RecordEvent:
		return "Event"
	case RecordCommandRejection:
		return "CommandRejection"
	default:
		return "RecordType(?)"
	}
}

// ValueType identifies which entity a record concerns and therefore which
// payload struct its bytes carry. The set mirrors docs/architecture/data-model.md.
type ValueType uint8

const (
	VTProcessInstance     ValueType = iota // the running instance as a whole
	VTElementInstance                      // a single active BPMN element instance (token carrier)
	VTJob                                  // service-task work for external workers
	VTTimer                                // timer-event subscription
	VTMessageSubscription                  // waiting for a message (receive task, message event)
	VTMessage                              // an incoming message (buffered)
	VTVariable                             // a process variable
	VTIncident                             // a fault state (job failed, expression error)
	VTSignal
	VTError             // error-event propagation
	VTProcessDefinition // a deployed definition
	// VTMessageFlow is a delivered message flow retained for history: one record
	// per message that correlated to a catch event or instantiated a message-start
	// process. Unlike VTMessageSubscription (an open wait, deleted on correlation)
	// it is never deleted, so the Operations collaboration view can replay the
	// exchange between pools after the fact (ADR-0038).
	VTMessageFlow
	// VTDataObject is a BPMN data object: a typed, named, scope-owned datum with a
	// declared lifecycle state. Unlike a plain variable it carries a data state
	// (order [received] → [approved]) whose every transition is a durable event,
	// so its state history and provenance rebuild from the log (ADR-0053).
	VTDataObject
	// VTDecisionEvaluation is one business rule task's DMN decision evaluation
	// retained for debugging: the input context it was given, the outputs it
	// produced, and the temis trace explaining which rules fired. Like VTMessageFlow
	// it is append-only history (one record per evaluation, never deleted), so an
	// operator can inspect after the fact exactly how a decision was made (ADR-0066).
	VTDecisionEvaluation
	// VTInboundDelivery is a per-source high-water mark for an at-least-once inbound
	// event bridge (ADR-0075): it records that an external source's deliveries up to
	// a sequence have been applied, so a replayed publish is skipped rather than
	// re-correlated (which would double-start a message-start process). It is generic
	// — the engine never interprets the opaque source id — and appended last so every
	// prior value type keeps its numeric value on the log.
	VTInboundDelivery
	// VTVariableAudit is one external variable override retained for audit (ADR-0098):
	// who set which variable, to what value, on which scope, keyed under its process
	// instance. Like VTMessageFlow and VTDecisionEvaluation it is append-only history
	// (one record per variable an operator sets, never deleted), so the "who changed
	// it" trail survives the instance and rebuilds from the log. Appended last so every
	// prior value type keeps its numeric value on the log.
	VTVariableAudit
	// VTCompensable is one completed compensable activity retained so a later
	// compensation throw can run its handler (ADR-0103). Written on the activity's
	// successful completion, keyed under its scope in completion order, and deleted when
	// compensated or when its scope tears down. Appended last so every prior value type
	// keeps its numeric value on the log.
	VTCompensable
	// VTOperatorAction is one operator intervention on a running instance retained for
	// audit (ADR-0159): who completed a parked job by hand, on which element, and why.
	// Like VTVariableAudit it is append-only history keyed under its process instance —
	// never deleted — so a step a person forced is always distinguishable from one the
	// engine drove, and the trail rebuilds from the log. Appended last so every prior
	// value type keeps its numeric value on the log.
	VTOperatorAction

	// VTProcessMigration is a running instance being rebound from one deployed version
	// of its process to another (ADR-0162). It is the only value that rewrites live
	// state in bulk rather than describing one entity's transition: the instance's
	// definition key and every element index its live records carry are translated
	// through the mapping the value holds. That mapping is *in the event* — never
	// derived during the fold — because a fold that recomputed it would depend on the
	// matching algorithm's code, so improving that algorithm would silently replay an
	// old log into a different state (invariants I4/I6). Appended last so every prior
	// value type keeps its numeric value on the log.
	VTProcessMigration

	// VTVariableIndex is one variable's membership in the value index changing after
	// the fact: the instance's process now declares that name searchable, or no longer
	// does (ADR-0244, ADR-0295). It carries no
	// value — the variable holds that — only the name and the membership, because the
	// point is that the value did not change. It exists because a variable's membership
	// is stamped by the version that wrote it (I6), and an instance can change version
	// under an operator's hand: a migration (ADR-0162) or an explicit reindex. Appended
	// last so every prior value type keeps its numeric value on the log.
	VTVariableIndex

	// VTEntitlement is what somebody holds: a principal, a catalogue item, since
	// when, and where the knowledge came from
	// (ADR-0312).
	//
	// It is engine state rather than a sidecar record for one reason that decides
	// it: an entitlement outlives the process instance that produced it, by years.
	// The instance is eligible for retention deletion long before somebody stops
	// holding their VPN access, so the fact cannot live in the instance's history —
	// and a sidecar file would put an access record outside the log that every
	// other engine fact rebuilds from.
	//
	// It carries a principal *reference* and nothing else about a person. That is
	// what keeps applyToState free of any key access, and it is what makes erasure
	// possible at all: an append-only log cannot forget what it was given in the
	// clear. Appended last so every prior value type keeps its numeric value on the
	// log.
	VTEntitlement

	// VTEntitlementHistory is a hold that has ended: the inventory row as it stood,
	// plus when and why it stopped being recorded
	// (ADR-0346).
	//
	// A separate type rather than a flag on VTEntitlement, because the two answer
	// different questions and a value that means one thing on one event and another
	// on another is one nobody can read. It is also the only value type in the
	// portal that is written and never updated: a hold ends once.
	//
	// Appended last so every prior value type keeps its numeric value on the log.
	VTEntitlementHistory

	// VTTriggerReceipt records that a directed trigger was applied: the sender, its
	// trigger id and the instance that answered (ADR-0425). It is what lets an
	// at-least-once sender retry without starting a second instance. Receipts are
	// dropped by an explicit prune event once they are older than the retention, so
	// the set stays bounded. Appended last so every prior value type keeps its
	// numeric value on the log.
	VTTriggerReceipt

	// VTActionOutcome records how one action asked of an order position ended —
	// completed, rejected or failed — with the event type it is published under
	// (ADR-0429 §3). It outlives the order it came from, as an entitlement does.
	// Appended last so every prior value type keeps its numeric value on the log.
	VTActionOutcome

	// VTFeedRetention records how far a table folded from facts has been pruned: the
	// event feed (ADR-0429 §5) with IntentFeedPruned, the event log (ADR-0472)
	// with IntentEventLogPruned. Every row of the partition at or before Through is
	// gone. Such a table is shortened by a fact of its own rather than by a delete
	// nobody replays (I4). Appended last so every prior value type keeps its numeric
	// value on the log.
	VTFeedRetention

	// VTDispatch is the fact that a signal was broadcast or a message published: by
	// whom, under which name, and how far it reached (ADR-0472 §1). One
	// record per send, a send that reached nobody included. It carries no payload.
	// Appended last so every prior value type keeps its numeric value on the log; a
	// version before it decodes it to no value and skips it on replay.
	VTDispatch
	// VTAuthorization is one policy decision about one external Worker action — the
	// evidence written before anything the action needs is released
	// (ADR-0475 §12). Append-only history keyed under
	// its process instance, like VTOperatorAction. Appended last so every prior value
	// type keeps its numeric value on the log.
	VTAuthorization
	// VTActionApproval is one fact about the approval of one action digest: requested,
	// answered, or withdrawn (§9). A separate type from VTAuthorization because the two
	// answer different questions — what was decided, and who agreed to what. Appended
	// last so every prior value type keeps its numeric value on the log.
	VTActionApproval
	// VTTaskAnswer is the fact that a person answered a user task: who completed it,
	// through which form revision, and where it sat (ADR-0554 §1). Append-only history
	// keyed under its process instance, like VTOperatorAction; it is folded into the
	// index a person's completed tasks are listed from. Appended last so every prior
	// value type keeps its numeric value on the log.
	VTTaskAnswer
	// VTAgentRun is one fact about an agent's run: a call to a language model, or what
	// a tool it called returned (ADR-0117, as built by ADR-0566).
	// Append-only history keyed under its process instance, like VTDecisionEvaluation.
	// Appended last so every prior value type keeps its numeric value on the log.
	VTAgentRun
	// VTEnvironmentValue is one value the installation holds about its environment,
	// set or removed by an external system or a person
	// (ADR-0582). Installation-wide state, not
	// keyed under an instance. Appended last so every prior value type keeps its
	// numeric value on the log.
	VTEnvironmentValue
	// VTConditionalStart is the latch of one conditional start event: whether its
	// condition is met, so it starts again only after it was false in between
	// (ADR-0582). Appended last so every prior
	// value type keeps its numeric value on the log.
	VTConditionalStart
)

func (t ValueType) String() string {
	switch t {
	case VTProcessInstance:
		return "ProcessInstance"
	case VTElementInstance:
		return "ElementInstance"
	case VTJob:
		return "Job"
	case VTTimer:
		return "Timer"
	case VTMessageSubscription:
		return "MessageSubscription"
	case VTMessage:
		return "Message"
	case VTVariable:
		return "Variable"
	case VTIncident:
		return "Incident"
	case VTEntitlement:
		return "Entitlement"
	case VTEntitlementHistory:
		return "EntitlementHistory"
	case VTTriggerReceipt:
		return "TriggerReceipt"
	case VTActionOutcome:
		return "ActionOutcome"
	case VTFeedRetention:
		return "FeedRetention"
	case VTDispatch:
		return "Dispatch"
	case VTAuthorization:
		return "Authorization"
	case VTActionApproval:
		return "ActionApproval"
	case VTTaskAnswer:
		return "TaskAnswer"
	case VTAgentRun:
		return "AgentRun"
	case VTEnvironmentValue:
		return "EnvironmentValue"
	case VTConditionalStart:
		return "ConditionalStart"
	case VTSignal:
		return "Signal"
	case VTError:
		return "Error"
	case VTProcessDefinition:
		return "ProcessDefinition"
	case VTMessageFlow:
		return "MessageFlow"
	case VTDataObject:
		return "DataObject"
	case VTDecisionEvaluation:
		return "DecisionEvaluation"
	case VTInboundDelivery:
		return "InboundDelivery"
	case VTVariableAudit:
		return "VariableAudit"
	case VTCompensable:
		return "Compensable"
	case VTOperatorAction:
		return "OperatorAction"
	case VTProcessMigration:
		return "ProcessMigration"
	case VTVariableIndex:
		return "VariableIndex"
	default:
		return "ValueType(?)"
	}
}

// Intent is the verb of a record: what transition it represents. The element-
// instance lifecycle (Activating → Activated → Completing → Completed, plus
// Terminating → Terminated) is the heart of the model.
type Intent uint8

const (
	// ElementInstance lifecycle (every BPMN element goes through this).
	IntentActivating Intent = iota
	IntentActivated
	IntentCompleting
	IntentCompleted
	IntentTerminating
	IntentTerminated

	// SequenceFlow.
	IntentSequenceFlowTaken

	// Job.
	IntentJobCreated
	IntentJobActivated // picked up by a worker
	IntentJobCompleted
	IntentJobFailed
	IntentJobTimedOut
	IntentJobAssigned // user-task assignee set/changed/cleared (claim/unclaim, ADR-0042)

	// Timer.
	IntentTimerCreated
	IntentTimerTriggered

	// Message / Signal.
	IntentSubscriptionCreated
	IntentSubscriptionCorrelated
	IntentMessagePublished

	// Variable.
	IntentVariableCreated
	IntentVariableUpdated

	// Incident.
	IntentIncidentCreated
	IntentIncidentResolved

	// IntentJobCanceled retires a job whose element was interrupted (e.g. by an
	// interrupting boundary event) rather than completed by a worker. It applies
	// like JobCompleted/JobFailed (the job is deleted), and is appended here rather
	// than beside the other job intents so the existing intents keep their numeric
	// values on the log.
	IntentJobCanceled

	// IntentTimerCanceled retires a timer without firing it — used when a new
	// version of a process supersedes a prior version's timer start event, so the
	// old schedule stops (ADR-0051). It applies like TimerTriggered (the timer is
	// deleted from the due-date index) but, unlike it, drives no side effect: no
	// instance is created. Appended at the end so existing intents keep their log
	// values.
	IntentTimerCanceled

	// IntentTimerStartArm is a command-only intent (never persisted as an event):
	// it directs the processor to arm a freshly deployed definition's timer start
	// events, creating their durable timers and retiring any that a prior version
	// left armed (ADR-0051). Because commands are not replayed (invariant I6), its
	// numeric value never reaches the log.
	IntentTimerStartArm

	// DataObject. Appended after the existing intents so every prior intent keeps
	// its numeric value on the log (ADR-0053). Created seeds a data object under a
	// scope with its declared initial data state; StateChanged transitions the data
	// state (and, later, the value) as an activity writes to it.
	IntentDataObjectCreated
	IntentDataObjectStateChanged

	// IntentDecisionEvaluated records that a business rule task's DMN decision was
	// evaluated (ADR-0066). Appended after the existing intents so every prior
	// intent keeps its numeric value on the log. It is a pure history event: the
	// worker has already evaluated the decision off the processor goroutine, and the
	// resulting inputs/outputs/trace are frozen into the event so replay re-applies
	// them without re-evaluating (invariant I6).
	IntentDecisionEvaluated

	// IntentVariableDeleted removes a variable from its scope. It applies like the
	// inverse of VariableCreated (the variable is deleted rather than put), and is
	// appended at the end so every prior intent keeps its numeric value on the log.
	// Its use is dropping an activity-local variable scope when the activity
	// completes, after I/O output mappings have promoted the values that escape
	// (ADR-0068): the drop is emitted as one VariableDeleted per local variable, so
	// replay reproduces it exactly (invariant I6) rather than recomputing it.
	IntentVariableDeleted

	// IntentInboundDeliveryApplied advances an external source's inbound high-water
	// mark (ADR-0075). It applies by upserting the source's last-applied sequence,
	// and is appended at the end so every prior intent keeps its numeric value on the
	// log. It rides in the same batch as the message publish it guards, so the
	// dedup mark and the correlate/start effects it authorizes commit atomically.
	IntentInboundDeliveryApplied

	// IntentVariableModify is a command-only intent (never persisted as an event),
	// like IntentTimerStartArm: it directs the processor to set or overwrite
	// variables on a running instance's scope from outside the model — an operator
	// correction to a live instance (ADR-0095). The handler validates the target
	// scope, then emits a VariableCreated event for a new name or a VariableUpdated
	// event for an existing one, so the change is a durable, replayable fact recorded
	// in the instance's variable timeline (the audit trail), not a raw store write.
	// Because commands are not replayed (invariant I6), its numeric value never
	// reaches the log, so it is appended at the end without disturbing the persisted
	// intents' values.
	IntentVariableModify

	// IntentVariableAudited records that an external actor set a variable on a running
	// instance (ADR-0098). It is a pure history event, like IntentDecisionEvaluated:
	// emitted alongside the VariableCreated/VariableUpdated the override produces, it
	// freezes who made the change into the log so replay rebuilds the identical audit
	// trail without re-running the command (invariant I6). Appended at the end so every
	// prior intent keeps its numeric value on the log.
	IntentVariableAudited

	// IntentJobErrorThrown is a command-only intent (never persisted as an event): a
	// worker reports that its job threw a BPMN error code (ADR-0089). Its handler cancels
	// the job and propagates the error from the job's element to the nearest matching error
	// handler — so, unlike IntentJobFailed, it is control flow, not a retry/incident.
	// Because commands are not replayed (invariant I6), its numeric value never reaches the
	// log. Appended at the end so every prior intent keeps its numeric value.
	IntentJobErrorThrown

	// IntentCompensableRecorded records that a compensable activity (one bearing a
	// compensation boundary) completed successfully, so a later compensation throw can
	// run its handler (ADR-0103). It is a pure state event, keyed under the activity's
	// scope in completion order: applyToState writes it into the compensable index off
	// the completion event, so recovery rebuilds the identical index (invariant I6).
	// Appended at the end so every prior intent keeps its numeric value on the log.
	IntentCompensableRecorded
	// IntentCompensableConsumed removes a compensable record once its activity has been
	// compensated (the handler was activated), so it is compensated at most once (ADR-0103).
	// It carries the record's scope and sequence; applyToState deletes that index entry.
	IntentCompensableConsumed

	// IntentOperatorActed records that an operator intervened on a running instance —
	// completing a parked job by hand, say (ADR-0159). Like IntentVariableAudited it is a
	// pure history event emitted alongside the events the intervention produces, freezing
	// who acted and why into the log so replay rebuilds the identical audit trail without
	// re-running the command (invariant I6). Appended at the end so every prior intent
	// keeps its numeric value on the log.
	IntentOperatorActed

	// IntentPurging is a command-only intent (never persisted as an event), like
	// IntentTimerStartArm: the retention sweep directs the processor to hard-delete a
	// finished instance's history (ADR-0115). Its handler emits IntentPurged for the
	// instance it carries. Because commands are not replayed (invariant I6), its numeric
	// value never reaches the log. Appended at the end so every prior intent keeps its
	// numeric value.
	IntentPurging
	// IntentPurged removes a finished process instance's history from the state store —
	// the terminal record and every per-instance family (ADR-0115). It is the durable
	// delete: applyToState folds it into the removals, so recovery reproduces the purge
	// (invariants I4/I6). Appended at the end so every prior intent keeps its numeric
	// value on the log.
	IntentPurged

	// IntentConditionRecheck is a command-only intent (never persisted as an event), like
	// IntentJobErrorThrown: after a batch writes one or more variables in an instance, the
	// processor schedules a re-check of that instance's armed conditional events (ADR-0137).
	// Its handler evaluates each armed conditional's FEEL condition over its scope chain and
	// drives the ones now true to Completing. Because commands are not replayed (invariant
	// I6) — the fire is the persisted Completing→Completed chain — its numeric value never
	// reaches the log. Appended at the end so every prior intent keeps its numeric value.
	IntentConditionRecheck

	// IntentMigrating is a command-only intent (never persisted as an event), like
	// IntentPurging: an operator directs the processor to rebind a running instance to
	// another deployed version of its process (ADR-0162). Its handler re-checks what the
	// API validated, then emits IntentMigrated for the instance it carries. Because
	// commands are not replayed (invariant I6), its numeric value never reaches the log.
	// Appended at the end so every prior intent keeps its numeric value.
	IntentMigrating
	// IntentMigrated rebinds a running instance to another deployed version: the
	// durable fact applyToState folds, carrying both definition keys and the element
	// mapping it rewrites the instance's live records through (ADR-0162). Appended at
	// the end so every prior intent keeps its numeric value on the log.
	IntentMigrated

	// IntentVariableReindex is a command-only intent (never persisted as an event), like
	// IntentMigrating: an operator asks that one instance's variable-index membership be
	// brought back in line with what its process declares searchable (ADR-0244). Its
	// handler compares the instance's root-scope variables against the declaration and
	// emits IntentVariableIndexed for each one whose membership differs — none, on an
	// instance already in step. Because commands are not replayed (invariant I6), its
	// numeric value never reaches the log. Appended at the end so every prior intent
	// keeps its numeric value.
	IntentVariableReindex
	// IntentVariableIndexed changes one variable's membership in the value index without
	// touching its value: the durable fact applyToState folds when a migration or a
	// reindex moves an instance to a declaration that differs from the one its values
	// were stamped under. Appended at the end so every prior intent keeps its numeric
	// value on the log.
	IntentVariableIndexed

	// IntentVariableElementSet sets one element of a list variable, naming the element
	// rather than carrying the whole list. It is what a multi-instance activity emits
	// per finished iteration, and it exists because the alternative grows with the
	// square of the iteration count: writing the collection each round put the growing
	// list into the log and into the variable timeline once per round
	// (ADR-0296).
	//
	// It folds by reading the collection, setting the element and writing it back —
	// deterministic, a function of the batch's own state, so replay reaches the same
	// list (I4). It records no snapshot: a loop's half-filled collection is scratch at
	// the body scope until the loop promotes it, the same reasoning that keeps the
	// dropping of an activity-local scope out of the timeline. Appended at the end so
	// every prior intent keeps its numeric value on the log.
	IntentVariableElementSet

	// IntentForking is a command-only intent (never persisted as an event), like
	// IntentMigrating: an operator directs the processor to end a running instance and
	// continue its work in a *new* instance of another deployed version, at resume
	// points they named (ADR-0389). It is the answer to the
	// migration ADR-0162's validator has to refuse — a token whose element the target
	// version no longer has cannot be rebound, but the instance's data and the decision
	// about where to pick it up again can still cross.
	//
	// Its handler re-checks what the API validated and then emits only events that
	// already exist: the successor's IntentActivated (carrying PredecessorInstanceKey),
	// the predecessor's IntentTerminated (carrying SuccessorInstanceKey), and an
	// operator action on each. Because commands are not replayed (invariant I6), its
	// numeric value never reaches the log. Appended at the end so every prior intent
	// keeps its numeric value.
	IntentForking

	// IntentEntitlementGranted and IntentEntitlementRevoked record that somebody
	// started or stopped holding a catalogue item
	// (ADR-0312).
	//
	// They are the inventory's only two events, and there is deliberately no third
	// for editing one. An entitlement is observed or derived, never authored: the
	// day somebody can edit one directly is the day the inventory stops being
	// evidence and becomes an opinion. A correction is a revoke and a grant, both of
	// which say when they happened.
	//
	// Appended at the end so every prior intent keeps its numeric value on the log.
	IntentEntitlementGranted
	IntentEntitlementRevoked

	// IntentTriggering is a command-only intent (never persisted, like IntentForking):
	// a directed trigger asks to start one deployed process at one of its message
	// start events (ADR-0425). Its handler answers from a receipt when the sender
	// already delivered this trigger, and otherwise creates the instance and records
	// IntentTriggerReceived in the same batch, so the instance and the fact that it
	// answered this trigger are durable together or not at all (I2).
	IntentTriggering
	// IntentTriggerReceived records a trigger's receipt: sender, trigger id, the
	// instance that answered and when.
	IntentTriggerReceived
	// IntentTriggerReceiptsPruning is a command-only intent: drop the receipts older
	// than a cutoff. IntentTriggerReceiptsPruned is its event, carrying that cutoff, so
	// replay drops exactly what was dropped live (I6). Appended at the end so every
	// prior intent keeps its numeric value on the log.
	IntentTriggerReceiptsPruning
	IntentTriggerReceiptsPruned
	// IntentDelivering is a command-only intent: a directed delivery asks to hand one
	// message to one running instance — the instance a product's lifecycle runs in
	// for one order position (ADR-0428).
	// Its handler correlates the instance's open subscriptions for that message and
	// records IntentTriggerReceived in the same batch, so a retry answers from the
	// receipt instead of delivering twice. Appended at the end so every prior intent
	// keeps its numeric value on the log.
	IntentDelivering
	// IntentActionReporting is a command-only intent: somebody reports how an action
	// asked of a position ended (ADR-0429 §3). Its handler answers a repeated
	// identical report from state and refuses a different outcome for the same
	// command, so only a first report becomes IntentActionCompleted.
	IntentActionReporting
	// IntentActionCompleted is the fact that an action ended, with its outcome.
	IntentActionCompleted
	// IntentFeedPruning is a command-only intent: the retention sweep asks the event
	// feed to drop its rows through a log position (ADR-0429 §5).
	IntentFeedPruning
	// IntentFeedPruned is the fact that it did, with the position it was pruned
	// through, which a feed reader is answered 410 below.
	IntentFeedPruned
	// IntentMessageBuffered is the fact that a message published with a time to live
	// correlated nothing and is kept, payload and all, for the subscription that opens
	// for it later (ADR-0370). Appended at the end so every prior intent keeps its
	// numeric value on the log.
	IntentMessageBuffered
	// IntentMessageIdRecorded is the fact that a message carrying an id was delivered
	// at once: the id is remembered until the message would have expired, so a repeat
	// of it is recognised as the same message (ADR-0370 idempotency).
	IntentMessageIdRecorded
	// IntentMessageConsumed is the fact that a buffered message was delivered to a
	// subscription that opened after it was published.
	IntentMessageConsumed
	// IntentMessageExpiring is a command-only intent: the timer sweep asks that a
	// message whose time to live has passed be dropped.
	IntentMessageExpiring
	// IntentMessageExpired is the fact that it was: the buffered message, if it still
	// waited, and its id are gone.
	IntentMessageExpired
	// IntentDispatched is the fact that a signal was broadcast or a message published
	// (VTDispatch, ADR-0472 §1). Appended at the end so every prior intent
	// keeps its numeric value on the log.
	IntentDispatched
	// IntentSignalStarted is the fact that a broadcast started an instance of a
	// definition with a matching signal start event: the definition, its start
	// element, the signal and the sender (VTSignal, ADR-0472 §2). It changes
	// no subscription; the event log folds a row from it.
	IntentSignalStarted
	// IntentEventLogPruning is a command-only intent: the retention sweep asks the event
	// log to drop its rows through a log position (ADR-0472 §4).
	IntentEventLogPruning
	// IntentEventLogPruned is the fact that it did, with the position it was pruned
	// through (VTFeedRetention).
	IntentEventLogPruned

	// IntentAuthorizationDeciding is a command-only intent: an enforcement point asks
	// that a decision it made be recorded for a job it holds a lease on
	// (ADR-0475 §5). Its handler re-checks the lease,
	// records IntentAuthorizationDecided and, for an enforced refusal, fails the job or
	// asks for approval in the same batch, so the decision and its consequence are
	// durable together (I2). Appended at the end so every prior intent keeps its value.
	IntentAuthorizationDeciding
	// IntentAuthorizationDecided is the decision, as a fact.
	IntentAuthorizationDecided
	// IntentApprovalDeciding is a command-only intent: an approver answers an approval,
	// or withdraws an answer. Its handler checks the approval is open and records
	// IntentApprovalRecorded.
	IntentApprovalDeciding
	// IntentApprovalRecorded is one fact about an approval — requested, answered or
	// withdrawn; the value's Kind says which.
	IntentApprovalRecorded
	// IntentTaskAnswered is the fact that a person answered a user task (VTTaskAnswer,
	// ADR-0554). It is appended by the job completion's handler, never submitted as a
	// command. Appended at the end so every prior intent keeps its value.
	IntentTaskAnswered
	// IntentAgentRunRecorded is one fact of an agent's run (VTAgentRun): a model call
	// or a tool's result. It is appended by the handler that completes the job or the
	// tool, never submitted as a command. Appended at the end so every prior intent
	// keeps its value.
	IntentAgentRunRecorded
	// IntentJoinRecheck is a command-only intent (never persisted as an event), like
	// IntentConditionRecheck: after a batch completes or terminates an element instance
	// in an instance with inclusive joins, the processor schedules a re-check of the
	// joins parked there (ADR-0551 part 1). A join's firing condition is a state of the
	// instance's tokens, not something an arrival triggers, so a token that ends
	// elsewhere can be what lets a parked join fire. Its handler runs the same check an
	// arrival runs; the fire is the persisted Completed/Activating chain, so the intent
	// never reaches the log. Appended at the end so every prior intent keeps its value.
	IntentJoinRecheck
	// IntentEnvironmentValueSetting is a command-only intent: set an environment value
	// (VTEnvironmentValue). Its handler writes IntentEnvironmentValueSet when the value
	// differs from what the installation holds, then evaluates the conditional starts
	// in the same batch (ADR-0582).
	IntentEnvironmentValueSetting
	// IntentEnvironmentValueSet is the fact that an environment value was set.
	IntentEnvironmentValueSet
	// IntentEnvironmentValueRemoving is a command-only intent: remove an environment
	// value. Its handler writes IntentEnvironmentValueRemoved when the value was held.
	IntentEnvironmentValueRemoving
	// IntentEnvironmentValueRemoved is the fact that an environment value was removed.
	IntentEnvironmentValueRemoved
	// IntentConditionalStartArming is a command-only intent submitted after a fresh
	// deploy: bring the latches of the new version's conditional starts in line with
	// the environment as it is, without starting anything.
	IntentConditionalStartArming
	// IntentConditionalStartMet is the fact that a conditional start's condition
	// became true (VTConditionalStart).
	IntentConditionalStartMet
	// IntentConditionalStartUnmet is the fact that a conditional start's condition is
	// not true (VTConditionalStart). Error says why, when the evaluation failed.
	IntentConditionalStartUnmet
	// IntentConditionalStartCleared is the fact that a latch was dropped: the newest
	// version of its process no longer has the start event (VTConditionalStart).
	IntentConditionalStartCleared
	// IntentConditionLatched is the fact that an armed non-interrupting conditional
	// boundary event or event-subprocess trigger recorded what its condition was when
	// evaluated (VTElementInstance; the value's ConditionMet). The element instance
	// stays armed; nothing else about it changes
	// (ADR-draft-repeatable-conditional-events).
	IntentConditionLatched
)

func (i Intent) String() string {
	switch i {
	case IntentActivating:
		return "Activating"
	case IntentActivated:
		return "Activated"
	case IntentCompleting:
		return "Completing"
	case IntentCompleted:
		return "Completed"
	case IntentTerminating:
		return "Terminating"
	case IntentTerminated:
		return "Terminated"
	case IntentSequenceFlowTaken:
		return "SequenceFlowTaken"
	case IntentJobCreated:
		return "JobCreated"
	case IntentJobActivated:
		return "JobActivated"
	case IntentJobCompleted:
		return "JobCompleted"
	case IntentJobFailed:
		return "JobFailed"
	case IntentJobCanceled:
		return "JobCanceled"
	case IntentJobTimedOut:
		return "JobTimedOut"
	case IntentJobAssigned:
		return "JobAssigned"
	case IntentTimerCreated:
		return "TimerCreated"
	case IntentTimerTriggered:
		return "TimerTriggered"
	case IntentTimerCanceled:
		return "TimerCanceled"
	case IntentTimerStartArm:
		return "TimerStartArm"
	case IntentSubscriptionCreated:
		return "SubscriptionCreated"
	case IntentSubscriptionCorrelated:
		return "SubscriptionCorrelated"
	case IntentMessagePublished:
		return "MessagePublished"
	case IntentVariableCreated:
		return "VariableCreated"
	case IntentVariableUpdated:
		return "VariableUpdated"
	case IntentIncidentCreated:
		return "IncidentCreated"
	case IntentEntitlementGranted:
		return "EntitlementGranted"
	case IntentEntitlementRevoked:
		return "EntitlementRevoked"
	case IntentIncidentResolved:
		return "IncidentResolved"
	case IntentDataObjectCreated:
		return "DataObjectCreated"
	case IntentDataObjectStateChanged:
		return "DataObjectStateChanged"
	case IntentDecisionEvaluated:
		return "DecisionEvaluated"
	case IntentVariableDeleted:
		return "VariableDeleted"
	case IntentInboundDeliveryApplied:
		return "InboundDeliveryApplied"
	case IntentVariableModify:
		return "VariableModify"
	case IntentVariableAudited:
		return "VariableAudited"
	case IntentOperatorActed:
		return "OperatorActed"
	case IntentCompensableRecorded:
		return "CompensableRecorded"
	case IntentCompensableConsumed:
		return "CompensableConsumed"
	case IntentJobErrorThrown:
		return "JobErrorThrown"
	case IntentPurging:
		return "Purging"
	case IntentPurged:
		return "Purged"
	case IntentConditionRecheck:
		return "ConditionRecheck"
	case IntentMigrating:
		return "Migrating"
	case IntentMigrated:
		return "Migrated"
	case IntentVariableReindex:
		return "VariableReindex"
	case IntentVariableIndexed:
		return "VariableIndexed"
	case IntentVariableElementSet:
		return "VariableElementSet"
	case IntentForking:
		return "Forking"
	case IntentTriggering:
		return "Triggering"
	case IntentTriggerReceived:
		return "TriggerReceived"
	case IntentTriggerReceiptsPruning:
		return "TriggerReceiptsPruning"
	case IntentTriggerReceiptsPruned:
		return "TriggerReceiptsPruned"
	case IntentDelivering:
		return "Delivering"
	case IntentActionReporting:
		return "ActionReporting"
	case IntentActionCompleted:
		return "ActionCompleted"
	case IntentFeedPruning:
		return "FeedPruning"
	case IntentFeedPruned:
		return "FeedPruned"
	case IntentMessageBuffered:
		return "MessageBuffered"
	case IntentMessageIdRecorded:
		return "MessageIdRecorded"
	case IntentMessageConsumed:
		return "MessageConsumed"
	case IntentMessageExpiring:
		return "MessageExpiring"
	case IntentMessageExpired:
		return "MessageExpired"
	case IntentDispatched:
		return "Dispatched"
	case IntentSignalStarted:
		return "SignalStarted"
	case IntentEventLogPruning:
		return "EventLogPruning"
	case IntentEventLogPruned:
		return "EventLogPruned"
	case IntentAuthorizationDeciding:
		return "AuthorizationDeciding"
	case IntentAuthorizationDecided:
		return "AuthorizationDecided"
	case IntentApprovalDeciding:
		return "ApprovalDeciding"
	case IntentApprovalRecorded:
		return "ApprovalRecorded"
	case IntentTaskAnswered:
		return "TaskAnswered"
	case IntentAgentRunRecorded:
		return "AgentRunRecorded"
	case IntentJoinRecheck:
		return "JoinRecheck"
	case IntentEnvironmentValueSetting:
		return "EnvironmentValueSetting"
	case IntentEnvironmentValueSet:
		return "EnvironmentValueSet"
	case IntentEnvironmentValueRemoving:
		return "EnvironmentValueRemoving"
	case IntentEnvironmentValueRemoved:
		return "EnvironmentValueRemoved"
	case IntentConditionalStartArming:
		return "ConditionalStartArming"
	case IntentConditionalStartMet:
		return "ConditionalStartMet"
	case IntentConditionalStartUnmet:
		return "ConditionalStartUnmet"
	case IntentConditionalStartCleared:
		return "ConditionalStartCleared"
	case IntentConditionLatched:
		return "ConditionLatched"
	default:
		return "Intent(?)"
	}
}

// RecordHeader is the fixed-size metadata every record carries. SourcePos
// threads a causal chain through the log: every record points at the record
// that produced it.
type RecordHeader struct {
	Position    uint64 // monotonic log position (sequence number)
	SourcePos   uint64 // position of the record that caused this one (causality)
	Key         uint64 // entity key
	Timestamp   int64  // unix nano
	RecordType  RecordType
	ValueType   ValueType
	Intent      Intent
	PartitionId uint16
}

// Record bundles a header with its typed payload. Value is nil for records
// whose ValueType carries no payload yet.
type Record struct {
	Header RecordHeader
	Value  Value
}

// Key layout: the partition is baked into the high bits so routing an entity to
// its owning partition is a bit-shift, never a lookup. See data-model.md.
const (
	partitionShift = 48
	counterMask    = (uint64(1) << partitionShift) - 1
)

// NewKey composes a globally unique 64-bit key from a partition id and a
// per-partition monotonic counter.
func NewKey(partition uint16, counter uint64) uint64 {
	return uint64(partition)<<partitionShift | (counter & counterMask)
}

// PartitionOf returns the partition that owns key.
func PartitionOf(key uint64) uint16 { return uint16(key >> partitionShift) }

// CounterOf returns the per-partition counter component of key.
func CounterOf(key uint64) uint64 { return key & counterMask }
