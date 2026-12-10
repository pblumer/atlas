package engine

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/expr"
	"github.com/pblumer/atlas/model"
)

// bpmnBehavior is the per-element-type logic invoked at lifecycle transitions.
// The element instance lifecycle (Activating → Activated → Completing →
// Completed) is shared; the behavior fills in what each element type does.
type bpmnBehavior interface {
	// OnActivated runs after the element's Activated event. The element may do
	// work (create a job), finish immediately (events), or wait.
	OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue)
	// OnCompleting runs when the element is told to complete. By default it
	// emits Completed and takes the outgoing flows.
	OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue)
}

// handlerKey packs a (ValueType, Intent) pair into a dispatch key.
func handlerKey(vt model.ValueType, intent model.Intent) uint16 {
	return uint16(vt)<<8 | uint16(intent)
}

func (p *Processor) registerHandlers() {
	p.handlers = map[uint16]func(*ProcessingContext){
		handlerKey(model.VTProcessInstance, model.IntentActivating):                handleProcessInstanceActivating,
		handlerKey(model.VTProcessInstance, model.IntentTerminating):               handleProcessInstanceTerminating,
		handlerKey(model.VTProcessInstance, model.IntentPurging):                   handleProcessInstancePurging,
		handlerKey(model.VTProcessMigration, model.IntentMigrating):                handleProcessMigrating,
		handlerKey(model.VTProcessInstance, model.IntentForking):                   handleProcessInstanceForking,
		handlerKey(model.VTVariableIndex, model.IntentVariableReindex):             handleVariableReindex,
		handlerKey(model.VTProcessInstance, model.IntentConditionRecheck):          handleConditionRecheck,
		handlerKey(model.VTProcessInstance, model.IntentJoinRecheck):               handleJoinRecheck,
		handlerKey(model.VTElementInstance, model.IntentActivating):                handleElementActivating,
		handlerKey(model.VTElementInstance, model.IntentCompleting):                handleElementCompleting,
		handlerKey(model.VTJob, model.IntentJobCompleted):                          handleJobCompleted,
		handlerKey(model.VTJob, model.IntentJobFailed):                             handleJobFailed,
		handlerKey(model.VTJob, model.IntentJobErrorThrown):                        handleJobError,
		handlerKey(model.VTJob, model.IntentJobAssigned):                           handleJobAssigned,
		handlerKey(model.VTJob, model.IntentJobActivated):                          handleJobActivate,
		handlerKey(model.VTIncident, model.IntentIncidentResolved):                 handleIncidentResolved,
		handlerKey(model.VTEntitlement, model.IntentEntitlementGranted):            handleEntitlementGranted,
		handlerKey(model.VTEntitlementHistory, model.IntentEntitlementRevoked):     handleEntitlementRevoked,
		handlerKey(model.VTTimer, model.IntentTimerTriggered):                      handleTimerTriggered,
		handlerKey(model.VTTimer, model.IntentTimerStartArm):                       handleTimerStartArm,
		handlerKey(model.VTMessage, model.IntentMessagePublished):                  handleMessagePublished,
		handlerKey(model.VTMessage, model.IntentMessageExpiring):                   handleMessageExpiring,
		handlerKey(model.VTVariable, model.IntentVariableModify):                   handleVariablesModify,
		handlerKey(model.VTTriggerReceipt, model.IntentTriggering):                 handleTriggering,
		handlerKey(model.VTEnvironmentValue, model.IntentEnvironmentValueSetting):  handleEnvironmentValueSetting,
		handlerKey(model.VTEnvironmentValue, model.IntentEnvironmentValueRemoving): handleEnvironmentValueRemoving,
		handlerKey(model.VTConditionalStart, model.IntentConditionalStartArming):   handleConditionalStartArming,
		handlerKey(model.VTTriggerReceipt, model.IntentTriggerReceiptsPruning):     handleTriggerReceiptsPruning,
		handlerKey(model.VTFeedRetention, model.IntentFeedPruning):                 handleFeedPruning,
		handlerKey(model.VTFeedRetention, model.IntentEventLogPruning):             handleEventLogPruning,
		handlerKey(model.VTTriggerReceipt, model.IntentDelivering):                 handleDelivering,
		handlerKey(model.VTActionOutcome, model.IntentActionReporting):             handleActionReporting,
		handlerKey(model.VTAuthorization, model.IntentAuthorizationDeciding):       handleAuthorizationDeciding,
		handlerKey(model.VTActionApproval, model.IntentApprovalDeciding):           handleApprovalDeciding,
	}
}

func (p *Processor) registerBehaviors() {
	p.behaviors[compiler.TypeStartEvent] = startEventBehavior{}
	p.behaviors[compiler.TypeEndEvent] = endEventBehavior{}
	p.behaviors[compiler.TypeServiceTask] = serviceTaskBehavior{}
	// A send task is a service task under a different BPMN label (ADR-0112): it creates a
	// job and waits, so it shares serviceTaskBehavior — which reads its ServiceTaskDetail
	// from the same table (CompiledProcess.SendTask == ServiceTask). Retry backoff, incidents,
	// boundary interruption, and recovery are inherited because they key off the job and the
	// element instance, not the element type.
	p.behaviors[compiler.TypeSendTask] = serviceTaskBehavior{}
	p.behaviors[compiler.TypeScriptTask] = scriptTaskBehavior{}
	p.behaviors[compiler.TypeBusinessRuleTask] = businessRuleTaskBehavior{}
	p.behaviors[compiler.TypeConnectorTask] = connectorTaskBehavior{}
	// A mockup task is simulated by the engine itself (ADR-0120): no job, a timer for
	// a random duration and an optional FEEL result. A distinct behavior because its
	// activation (timer, not job) and completion (write result, maybe fail) differ.
	p.behaviors[compiler.TypeMockupTask] = mockupTaskBehavior{}
	p.behaviors[compiler.TypeScriptJobTask] = scriptJobTaskBehavior{}
	p.behaviors[compiler.TypeUserTask] = userTaskBehavior{}
	p.behaviors[compiler.TypeBoundaryEvent] = boundaryEventBehavior{}
	p.behaviors[compiler.TypeExclusiveGateway] = exclusiveGatewayBehavior{}
	p.behaviors[compiler.TypeTimerCatchEvent] = timerCatchEventBehavior{}
	p.behaviors[compiler.TypeMessageCatchEvent] = messageCatchEventBehavior{}
	p.behaviors[compiler.TypeMessageThrowEvent] = messageThrowEventBehavior{}
	p.behaviors[compiler.TypeReceiveTask] = receiveTaskBehavior{}
	p.behaviors[compiler.TypeSignalCatchEvent] = signalCatchEventBehavior{}
	p.behaviors[compiler.TypeSignalThrowEvent] = signalThrowEventBehavior{}
	p.behaviors[compiler.TypeSignalEndEvent] = signalEndEventBehavior{}
	p.behaviors[compiler.TypeErrorEndEvent] = errorEndEventBehavior{}
	// Escalation throw/end events (ADR-0125): both raise an escalation up the scope chain via
	// propagateEscalation, then — unlike an error end — continue their own path unless an
	// interrupting catch tore them down (an escalation may be caught non-interruptingly, or
	// go uncaught, which is benign).
	p.behaviors[compiler.TypeEscalationThrowEvent] = escalationThrowEventBehavior{}
	p.behaviors[compiler.TypeEscalationEndEvent] = escalationEndEventBehavior{}
	// Link throw/catch events are compile-time gotos (ADR-0133): the throw→catch pair is
	// resolved to a synthetic sequence flow at compile, so both are pure pass-throughs — the
	// token flows throw → synthetic edge → catch → the catch's real outgoing flow. No runtime
	// of their own, exactly like a token passing through a none event.
	p.behaviors[compiler.TypeLinkThrowEvent] = passThroughBehavior{}
	p.behaviors[compiler.TypeLinkCatchEvent] = passThroughBehavior{}
	// A none throw event throws nothing and waits for nothing
	// (ADR-0307), so its execution
	// is a pass-through too. The element is not therefore pointless: what it exists to
	// produce is the record of having been reached, which activation and completion write
	// whatever the behavior does. That is the whole difference between a milestone and a
	// label on a sequence flow.
	p.behaviors[compiler.TypeNoneThrowEvent] = passThroughBehavior{}
	p.behaviors[compiler.TypeComplexGateway] = complexGatewayBehavior{}
	p.behaviors[compiler.TypeComplexGatewayReset] = complexResetBehavior{}
	// A conditional catch arms inert and waits until its FEEL condition becomes true
	// (ADR-0137): OnActivated self-evaluates, else a variable-change re-check drives it to
	// Completing. Conditional boundaries reuse boundaryEventBehavior with BoundaryConditional.
	p.behaviors[compiler.TypeConditionalCatchEvent] = conditionalCatchBehavior{}
	p.behaviors[compiler.TypeCompensationThrowEvent] = compensationThrowEventBehavior{}
	p.behaviors[compiler.TypeCompensationEndEvent] = compensationEndEventBehavior{}
	p.behaviors[compiler.TypeCancelEndEvent] = cancelEndEventBehavior{}
	p.behaviors[compiler.TypeTerminateEndEvent] = terminateEndEventBehavior{}
	// A signal start event is a plain entry point once instantiated: a broadcast
	// signal creates the instance (see broadcastSignal/Deploy) and it then flows
	// straight on like a none start (ADR-0088), the same as a message start.
	p.behaviors[compiler.TypeSignalStartEvent] = startEventBehavior{}
	p.behaviors[compiler.TypeConditionalStartEvent] = startEventBehavior{}
	p.behaviors[compiler.TypeTask] = passThroughBehavior{}
	p.behaviors[compiler.TypeParallelGateway] = parallelGatewayBehavior{}
	p.behaviors[compiler.TypeInclusiveGateway] = inclusiveGatewayBehavior{}
	p.behaviors[compiler.TypeEventBasedGateway] = eventBasedGatewayBehavior{}
	// A message start event is a plain entry point once instantiated: it flows
	// straight on like a none start (ADR-0035). What makes it a start is the
	// deploy-time subscription (see Deploy), not a distinct runtime behavior.
	p.behaviors[compiler.TypeMessageStartEvent] = startEventBehavior{}
	// A timer start event is the same once instantiated: a due timer creates the
	// instance and it flows straight on (ADR-0051). What makes it a start is the
	// deploy-time timer the arm handler creates, not a distinct runtime behavior.
	p.behaviors[compiler.TypeTimerStartEvent] = startEventBehavior{}
	p.behaviors[compiler.TypeMessageEndEvent] = messageEndEventBehavior{}
	p.behaviors[compiler.TypeSubProcess] = subProcessBehavior{}
	p.behaviors[compiler.TypeAdHocSubProcess] = adHocSubProcessBehavior{}
	p.behaviors[compiler.TypeCallActivity] = callActivityBehavior{}
	p.behaviors[compiler.TypeEventSubProcessStart] = eventSubProcessStartBehavior{}
}

// --- command handlers ---

// instanceSeed is everything a new process instance is built from beyond its own key:
// the record it starts life with, the variables and data objects it is seeded with, and
// the elements it starts at.
//
// It exists because an instance is created in two ways now — a creation command, and a
// fork continuing another instance's work (ADR-0389) — and
// both must emit the *identical* events. An instance built by a second code path would
// be an instance recovery rebuilds differently from the one that ran.
type instanceSeed struct {
	// Instance is the record the creation writes: the definition key, plus whichever of
	// CorrelationKey, ParentElementInstanceKey and PredecessorInstanceKey applies.
	Instance model.ProcessInstanceValue
	// Vars are seeded under the instance scope before any element runs; each one's
	// ScopeKey is rewritten to the new instance.
	Vars []model.VariableValue
	// StartElements names the elements to seed a token at, or nil for the process's own
	// entry points (see startElementsFor).
	StartElements []int32
	// DataObjects are values carried in from an instance being continued, by name. A
	// declared object not named here is seeded the way every ordinary creation seeds
	// one: its declared initial state, and no value.
	DataObjects map[string]model.DataObjectValue
}

// handleProcessInstanceActivating creates the process instance and activates
// each start event.
func handleProcessInstanceActivating(c *ProcessingContext) {
	// A child creation names the call activity that will resume when it finishes.
	// If that element instance is already gone, the caller was cancelled between
	// scheduling this command and running it, and starting the child now would
	// produce an execution with nobody to report back to — the same orphan a cancel
	// arriving the other way round produces, from the other side of the batch
	// boundary (ADR-0284). Read through the transaction so
	// a teardown applied earlier in this very batch counts.
	//
	// Only child creations are gated: an API, timer, message or signal start carries
	// no parent element and must always be free to start.
	if parentEl := c.cmd.Value.process.ParentElementInstanceKey; parentEl != 0 {
		if c.GetElementInstance(parentEl) == nil {
			return
		}
	}
	key := c.NewKey()
	if c.cmd.Created != nil {
		*c.cmd.Created = key
	}
	activateInstance(c, key, instanceSeed{
		Instance:      c.cmd.Value.process,
		Vars:          c.cmd.StartVars,
		StartElements: c.cmd.StartElements,
	})
}

// activateInstance writes one process instance into existence: its record, its TTL
// expiry timer, its seed variables and data objects, a token at each element it starts
// at, and its root-scope event subprocesses. It is the only path that does so — a
// creation command and a fork both come through here — so whatever an instance is, it
// is the same thing however it was started.
func activateInstance(c *ProcessingContext, piKey uint64, seed instanceSeed) {
	defKey := seed.Instance.ProcessDefKey
	cp := c.process(defKey)

	// If the definition carries an instance TTL, schedule its self-cleaning expiry
	// (ADR-0085): freeze a due date at command time and record it both on the instance
	// and on a durable timer, so both rebuild identically on replay (I4/I6). The timer
	// reuses the instance key — a globally unique id no other timer holds — so normal
	// completion or an explicit cancel can retire it by key without scanning the index.
	var expiryDue int64
	if ttl := cp.InstanceTtlNanos(); ttl > 0 {
		expiryDue = c.Now() + ttl
	}

	// The correlation key (empty for a timer or API start) rides in on the create
	// command so the instance records which message key it began with (ADR-0020);
	// CreatedAt is stamped from the event timestamp in applyToState.
	activated := seed.Instance
	activated.State = model.PIActive
	activated.ExpiryDueDate = expiryDue
	c.AppendProcessInstanceEvent(piKey, model.IntentActivated, activated)
	if expiryDue > 0 {
		// An expiry timer carries no owning element instance (ElementInstanceKey 0) — the
		// shape handleTimerTriggered dispatches to instance termination (ADR-0085).
		c.AppendTimerEvent(piKey, model.IntentTimerCreated, model.TimerValue{
			ProcessInstanceKey: piKey,
			ElementInstanceKey: 0,
			TargetElementId:    -1,
			DueDate:            expiryDue,
		})
	}

	// Seed the process's constants first (ADR-0454): every instance
	// carries them, however it was started, and writing them before the start variables
	// is what makes a start variable — or a message payload, or a forked instance's
	// value — that names one fall to keepsConstant (context.go) rather than replace it. The
	// values were canonicalised at deploy, so this parses nothing (I5) and replays the
	// events it writes (I6).
	//
	// The constants whose values the installation holds are not variables of their own:
	// they are the members of a namespace, read as application.NAME or server.NAME
	// (ADR-0456), beside the facts the process declares from it. Each
	// takes the value held on this server, else its fallback, else it is absent; the object
	// is built once per definition and configuration and frozen into the event like any
	// other value. A start without a value a person could have supplied was refused before
	// it got here.
	consts := cp.Constants()
	for i := range consts {
		k := &consts[i]
		if k.Bound() {
			continue
		}
		c.AppendVariableEvent(model.IntentVariableCreated, model.VariableValue{
			ScopeKey: piKey,
			Name:     k.Name,
			Kind:     toVarKind(k.Kind),
			Bool:     k.Bool,
			Text:     k.Text,
		})
	}
	for _, ns := range [...]string{compiler.ApplicationNamespace, compiler.ServerNamespace} {
		if cp.Binds(ns) {
			c.AppendVariableEvent(model.IntentVariableCreated, model.VariableValue{
				ScopeKey: piKey,
				Name:     ns,
				Kind:     model.VarJSON,
				Text:     c.namespaceValue(defKey, cp, ns),
			})
		}
	}

	// Seed the instance's start variables under its scope before any element runs.
	for i := range seed.Vars {
		v := seed.Vars[i]
		v.ScopeKey = piKey
		c.AppendVariableEvent(model.IntentVariableCreated, v)
	}

	// And a declared start variable the start did not supply takes the default the process
	// declares (ADR-0455), on every path that starts an instance:
	// the API, MCP, a timer, a message, a signal, a call activity, a CSV row. Supplied
	// means named, so a start that sends null for it keeps its null. A fork is not a start:
	// it continues an instance with the values that instance had reached, and adding one it
	// never had would be a change nobody made. Like the constants, the default was parsed
	// at deploy, so this parses nothing (I5) and replays the events it writes (I6).
	if seed.Instance.PredecessorInstanceKey == 0 {
		decl := cp.StartVariables()
		for i := range decl {
			sv := &decl[i]
			if !sv.HasDefault || suppliesVariable(seed.Vars, sv.Name) {
				continue
			}
			c.AppendVariableEvent(model.IntentVariableCreated, model.VariableValue{
				ScopeKey: piKey,
				Name:     sv.Name,
				Kind:     toVarKind(sv.Kind),
				Bool:     sv.Bool,
				Text:     sv.Text,
			})
		}
	}

	// Seed the process's declared data objects under the instance scope, each with
	// its declared initial data state (value unset for now; data associations write
	// values in a later slice). Like the start variables, this is deterministic
	// state mutation from already-decided data, so it replays identically (ADR-0053).
	for _, d := range cp.DataObjects() {
		obj := model.DataObjectValue{
			ScopeKey: piKey,
			Name:     cp.Intern(d.Name),
			State:    cp.Intern(d.InitialState),
			Kind:     model.VarNull,
		}
		// A fork carries the value and data state the instance it continues had reached
		// (ADR-0389). Resetting an object to its declared
		// initial state would be the one piece of that instance's work silently thrown
		// away — and the declared state is still the answer for an object the
		// predecessor never wrote, because the map simply does not name it.
		if carried, ok := seed.DataObjects[obj.Name]; ok {
			obj.Kind, obj.Text, obj.Bool = carried.Kind, carried.Text, carried.Bool
			if carried.State != "" {
				obj.State = carried.State
			}
		}
		c.AppendDataObjectEvent(model.IntentDataObjectCreated, obj)
	}

	// Behind a Parallel starting gateway every event has to occur. The one that created
	// this instance has, and is seeded like any start event; each of the others is a
	// wait the instance opens now, in the batch that creates it, so that a message
	// following the first one at once finds it
	// (ADR-0577).
	parallelTrigger := parallelStartTrigger(cp, &seed)
	for _, startID := range startElementsFor(cp, seed.StartElements) {
		if cp.ParallelStart(startID) {
			as := compiler.TypeMessageCatchEvent
			if startID == parallelTrigger {
				as = cp.Node(startID).Type
			}
			activateParallelStart(c, piKey, defKey, startID, as)
			continue
		}
		node := cp.Node(startID)
		key := c.NewKey()
		// An entry of a process without a start event is an activity, and a
		// multi-instance one starts as its body, as taking a flow into it would
		// (ADR-0575). A start event has no role.
		c.AppendElementCommand(key, model.IntentActivating, model.ElementInstanceValue{
			ProcessInstanceKey: piKey,
			ProcessDefKey:      defKey,
			ElementId:          startID,
			FlowScopeKey:       piKey, // root elements are scoped by the instance
			BpmnElementType:    uint8(node.Type),
			MultiInstance:      miRoleOf(node),
			TokenID:            key,
			SourceFlowId:       -1,
		})
	}
	if parallelTrigger >= 0 {
		for _, id := range cp.ParallelStartEvents() {
			if id != parallelTrigger {
				activateParallelStart(c, piKey, defKey, id, compiler.TypeMessageCatchEvent)
			}
		}
	}
	// Arm the root-scope event subprocesses: each opens its trigger (message/timer) and
	// waits, ready to run its handler while the instance runs (ADR-0082).
	armEventSubprocesses(c, piKey, defKey, piKey, cp.RootEventSubprocesses())
}

// parallelStartTrigger is the event of a Parallel starting gateway that created the
// instance being seeded, or -1 when none did
// (ADR-0577). A creation names it as the
// one element it starts at. A fork names elements too, but they are where the
// instance it continues was waiting, so none of them is a trigger: an event of the
// gateway among them is one that had not occurred yet, and it goes on waiting.
func parallelStartTrigger(cp *compiler.CompiledProcess, seed *instanceSeed) int32 {
	if len(cp.ParallelStartEvents()) == 0 || seed.Instance.PredecessorInstanceKey != 0 ||
		len(seed.StartElements) != 1 || !cp.ParallelStart(seed.StartElements[0]) {
		return -1
	}
	return seed.StartElements[0]
}

// activateParallelStart activates one event of a Parallel starting gateway in a new
// instance (BPMN 2.0.2 clause 13.4.4: "After the first trigger instantiates the
// Process, the remaining Message triggers will be a part of the Process instance that
// is already active"; ADR-0577).
//
// The element is compiled as a message start event, because it may be the one that
// creates an instance. as says what it is in this one: the start event it is compiled
// as, for the event that created the instance, which then flows straight on; or a
// message catch event, for each of the others, which waits. The element instance's type
// is what the engine dispatches on, as it is for an armed event-subprocess trigger.
//
// It is activated in this batch rather than by a follow-up command, as a re-armed
// trigger is (rearmFiredTrigger). A wait's subscription has to exist before the next
// message of the conversation is looked at, and that message may be the next command
// of this very batch: one that came before the subscription would find the conversation
// taken and nobody waiting, and be lost. The event that created the instance is
// activated the same way so that it stands before the waits in the instance's history,
// as it does in time.
func activateParallelStart(c *ProcessingContext, piKey, defKey uint64, id int32, as compiler.BpmnType) {
	key := c.NewKey()
	v := model.ElementInstanceValue{
		ProcessInstanceKey: piKey,
		ProcessDefKey:      defKey,
		ElementId:          id,
		FlowScopeKey:       piKey,
		BpmnElementType:    uint8(as),
		TokenID:            key,
		SourceFlowId:       -1,
	}
	c.AppendElementEvent(key, model.IntentActivated, v)
	// What the element's own activation writes is the element's (ADR-0219), as it is
	// when an element command runs it.
	prev := c.producer
	c.producer = key
	runElementBehavior(c, key, &v)
	c.producer = prev
}

// suppliesVariable reports whether a start's variables name this one. A scan rather than
// a set: a start carries a handful of variables, and a set would allocate on every start
// of a process that declares a default.
func suppliesVariable(vars []model.VariableValue, name string) bool {
	for i := range vars {
		if vars[i].Name == name {
			return true
		}
	}
	return false
}

// startElementsFor decides which root start events a new instance is seeded at.
//
// A start event is a *trigger*. When one fires — a correlating message, a broadcast
// signal, a start timer coming due — it is that event that instantiates the process, and
// seeding the others as well runs branches nobody triggered. With one start event the
// difference is invisible, which is why ADR-0035 could record a message start as
// behaving "exactly like a none start" and be right about every model that existed then.
// With two it is not invisible at all: a Jira watch started a process whose *other*
// branch created a Jira issue, the watch matched that issue, and the loop only stopped
// when the watch was deleted (ADR-0226).
//
// triggered is what the creating command carried: exactly the event that fired, or nil
// for a create nobody triggered — an API create, a call activity. Those seed the process
// the way pressing Start does: at its **none** start events, the entry points that mean
// "somebody starts this by hand".
//
// A process with no none start at all — its only entry is a message or a timer — keeps
// ADR-0035's recorded permissiveness and is seeded at every entry it has. Narrowing it
// to nothing would create an instance with no token: one that never ends, waiting for
// nothing, which is a worse answer than the permissive one.
func startElementsFor(cp *compiler.CompiledProcess, triggered []int32) []int32 {
	if len(triggered) > 0 {
		return triggered
	}
	starts := cp.StartEvents()
	if cp.ImplicitStart() {
		// No start event: the implicit one has no trigger and begins at every entry
		// activity (ADR-0575).
		return starts
	}
	// The overwhelmingly common shape is one none start, and every none start is one an
	// untriggered create means: answer it with the process's own slice and allocate
	// nothing (invariant I1). Only a process that mixes kinds pays for the filter, and
	// only when it is started by hand.
	mixed := false
	for _, id := range starts {
		if cp.Node(id).Type != compiler.TypeStartEvent {
			mixed = true
			break
		}
	}
	if !mixed {
		return starts
	}
	none := starts[:0:0]
	for _, id := range starts {
		if cp.Node(id).Type == compiler.TypeStartEvent {
			none = append(none, id)
		}
	}
	if len(none) == 0 {
		return starts
	}
	return none
}

// handleProcessInstanceTerminating cancels a running instance: it terminates
// every active element instance (each Terminated event deletes the element and
// decrements its scope's child counter) and then records the instance itself as
// terminated, moving it to the history index. A waiting timer/subscription/job is
// left to self-retire when it next fires (it finds no element instance and does
// nothing). Terminating an instance that is already gone is a no-op.
func handleProcessInstanceTerminating(c *ProcessingContext) {
	piKey := c.cmd.Key
	pi := c.GetProcessInstance(piKey)
	if pi == nil {
		return
	}
	terminateInstance(c, piKey, pi, 0)
}

// terminateInstance is that teardown, with one addition: successor is the instance
// continuing this one's work when the termination is a fork
// (ADR-0389), and 0 for every ordinary cancellation. It is
// written onto the terminal event, so the history record still names where the work
// went — which is what keeps a forked-away instance distinguishable from a cancelled
// one, both of which are PITerminated.
func terminateInstance(c *ProcessingContext, piKey uint64, pi *model.ProcessInstanceValue, successor uint64) {
	cancelExpiryTimer(c, piKey, pi.ExpiryDueDate)
	// A terminated instance is a finished one: schedule its history purge like a
	// completed instance does (ADR-0146), so an instance ended by its TTL, by a bulk
	// cancel, or by an operator is retained for the same declared time.
	terminated := *pi
	terminated.PurgeDueDate = historyPurgeDue(c, terminated.ProcessDefKey)
	if successor != 0 {
		terminated.SuccessorInstanceKey = successor
	}
	c.ForEachElementInstance(piKey, func(elKey uint64) {
		if ei := c.GetElementInstance(elKey); ei != nil {
			terminateChildInstance(c, elKey, ei.BpmnElementType)
			// Cancel any job the element left waiting, so a terminated instance leaves no
			// orphan in the activatable index (the same teardown terminateScope does for a
			// subprocess/multi-instance scope).
			if jobKey, ok := c.JobOfElement(elKey); ok {
				if job := c.GetJob(jobKey); job != nil {
					c.AppendJobEvent(jobKey, model.IntentJobCanceled, *job)
				}
			}
			c.AppendElementEvent(elKey, model.IntentTerminated, *ei)
		}
	})
	c.AppendProcessInstanceEvent(piKey, model.IntentTerminated, terminated)
	// A cancel tears down what exists now, and the work this instance still had
	// scheduled has to go with it. That work is not hypothetical: a call activity's
	// child can be created and its caller cancelled in one batch, which leaves the
	// child's own start event queued at the moment the teardown cascades into it.
	// Left in the queue it would activate against a terminated instance a batch
	// later and rebuild the execution the cancel just removed — an element instance
	// and an activatable job belonging to nobody
	// (ADR-0284).
	//
	// This is scheduling, not state: commands are never persisted and never
	// replayed (I6), so dropping them changes what runs next and nothing about what
	// recovery rebuilds. A waiting timer, subscription or job is left alone, as
	// before — those self-retire when they fire and find no element instance.
	if c.p.terminatedThisBatch == nil {
		c.p.terminatedThisBatch = make(map[uint64]struct{})
	}
	c.p.terminatedThisBatch[piKey] = struct{}{}
}

// handleProcessInstancePurging hard-deletes a finished instance's history (ADR-0115):
// it emits the durable IntentPurged event carrying the instance, which applyToState
// folds into the removal of the terminal record and every per-instance family. The
// retention sweep only enqueues instances it read from the history index and gated on
// age + export position, so the carried value (with its definition key) is present and
// the deletion is safe; a re-enqueued purge just re-runs idempotent deletes.
func handleProcessInstancePurging(c *ProcessingContext) {
	c.AppendProcessInstanceEvent(c.cmd.Key, model.IntentPurged, c.cmd.Value.process)
}

// handleProcessMigrating rebinds a running instance to another deployed version of its
// process (ADR-0162). The API has already validated the mapping and refused the request
// if it could not hold; this re-runs the same check on the run loop, because between
// that answer and this command the instance has been free to move — a token can have
// advanced onto an element the mapping does not cover, or the instance can have
// finished outright. A migration that no longer holds is dropped rather than applied:
// the API's refusal is the one an operator reads, and half-rebinding an instance is the
// failure this whole design exists to prevent.
//
// The rebinding and its audit are two events, as ADR-0159 established for an
// intervention: IntentMigrated is the durable fact the fold reads, and the operator
// action beside it is what makes the migration visible on the instance's timeline —
// including the log position at which the instance stopped being the old version, which
// is what lets the replay resolve each step through the definition in force at it.
func handleProcessMigrating(c *ProcessingContext) {
	v := c.cmd.Value.migration
	pi := c.GetProcessInstance(v.ProcessInstanceKey)
	if pi == nil || pi.ProcessDefKey != v.FromProcessDefKey {
		return // finished, cancelled, or already migrated: nothing this command still describes
	}
	from, to := c.process(v.FromProcessDefKey), c.process(v.ToProcessDefKey)
	if from == nil || to == nil {
		return // a definition was undeployed between the API's check and this command
	}
	mapping := make(map[int32]int32, len(v.Mapping))
	for _, m := range v.Mapping {
		mapping[m.From] = m.To
	}
	var live []MigrationElement
	c.ForEachElementInstance(v.ProcessInstanceKey, func(elKey uint64) {
		if ei := c.GetElementInstance(elKey); ei != nil {
			live = append(live, MigrationElementOf(elKey, ei))
		}
	})
	if len(ValidateMigration(from, to, live, mapping)) > 0 {
		return
	}
	c.AppendMigrationEvent(v)
	c.AppendOperatorActionEvent(model.OperatorActionValue{
		ProcessInstanceKey: v.ProcessInstanceKey,
		Kind:               model.OperatorActionMigrate,
		Actor:              c.cmd.Actor,
		Reason:             c.cmd.Reason,
		FromProcessDefKey:  v.FromProcessDefKey,
	})
	// The instance now runs a version that may declare other variables searchable than
	// the one that stamped its values (ADR-0244). Without this it would be missing from
	// the index its new version's search reads — a wrong answer, not a slow one, because
	// a declared name is answered from the index alone.
	appendVariableIndexChanges(c, v.ProcessInstanceKey, to)
}

// handleVariableReindex brings one instance's variable-index membership back in line
// with what its own process declares — the repair an operator asks for over instances
// that were migrated before the migration itself did this, or after a declaration was
// added to a version that already had instances on it. It emits nothing for an instance
// already in step, so running it twice writes nothing the second time.
func handleVariableReindex(c *ProcessingContext) {
	piKey := c.cmd.Key
	pi := c.GetProcessInstance(piKey)
	if pi == nil {
		return // finished and purged, or never there
	}
	cp := c.process(pi.ProcessDefKey)
	if cp == nil {
		return // the definition was undeployed between the API's check and this command
	}
	appendVariableIndexChanges(c, piKey, cp)
}

// appendVariableIndexChanges compares an instance's root-scope variables against what
// cp declares searchable and emits one event per variable whose membership differs.
//
// Only the root scope is asked, because only it is indexed: an activity-local scope is
// scratch that disappears when the activity completes (ADR-0068). The comparison is by
// name alone, exactly as the write path stamps it — whether a value can be indexed at
// all (a scalar, short enough) is the index's own question, asked where the entry is
// written, so that one answer cannot drift into two.
func appendVariableIndexChanges(c *ProcessingContext, piKey uint64, cp *compiler.CompiledProcess) {
	c.VariablesOfScope(piKey, func(v model.VariableValue) {
		want := cp.IsSearchableVariable(v.Name)
		if want == v.Indexed {
			return
		}
		c.AppendVariableIndexEvent(model.VariableIndexValue{
			ProcessInstanceKey: piKey,
			Name:               v.Name,
			Indexed:            want,
		})
	})
}

// historyPurgeDue freezes when retention may hard-delete an instance's finished record:
// now plus the definition's history TTL, or 0 when it declares none (ADR-0146, opt-in
// like the instance TTL). Frozen here at command time and carried by the terminal event,
// so applyToState indexes the instance by a date it was handed rather than one it reads
// from a clock, and replay rebuilds the identical schedule (I4/I6) — the same discipline
// ADR-0085 applied to the expiry timer. A definition already undeployed schedules
// nothing: its compiled TTL is gone, and only a server-wide max age can still reach the
// record.
func historyPurgeDue(c *ProcessingContext, defKey uint64) int64 {
	cp := c.process(defKey)
	if cp == nil {
		return 0
	}
	if ttl := cp.HistoryTtlNanos(); ttl > 0 {
		return c.Now() + ttl
	}
	return 0
}

// cancelExpiryTimer retires an instance's TTL expiry timer (ADR-0085) when the instance
// ends before its TTL elapses. The timer key is the instance key and its due date is
// stored on the instance record, so it deletes by key without scanning the timer index.
// A zero due date means the instance had no TTL — nothing to retire. The delete is
// idempotent, so this is also harmless when the expiry timer itself just terminated the
// instance (it fired and deleted its own record first).
func cancelExpiryTimer(c *ProcessingContext, piKey uint64, expiryDue int64) {
	if expiryDue == 0 {
		return
	}
	c.AppendTimerEvent(piKey, model.IntentTimerCanceled, model.TimerValue{
		ProcessInstanceKey: piKey,
		DueDate:            expiryDue,
	})
}

// isEventSubTrigger reports whether ei is an armed event-subprocess trigger rather than
// an activity of its own (ADR-0082). A trigger's ElementId is the *handler container*
// node — that is how its behavior reads the trigger detail off the handler — so every
// piece of generic per-activity work keyed off ElementId would otherwise run twice, once
// on the trigger and once on the handler the trigger activates.
//
// For the handler's data associations and zeebe:ioMapping (ADR-0058/0059/0068) the first
// of those runs is not merely redundant, it is wrong, and it fails silently: a trigger is
// armed when its scope is *entered*, so the input mapping evaluated at instance creation,
// against a scope where the main flow had not yet written anything, and the output mapping
// promoted that null into the parent scope the moment the trigger fired — overwriting the
// very variable the handler was about to read. The mappings belong to the handler run
// (activateEventSubHandler), which activates as an ordinary subprocess and applies them
// at the moment its values exist.
func isEventSubTrigger(ei *model.ElementInstanceValue) bool {
	return ei.BpmnElementType == uint8(compiler.TypeEventSubProcessStart)
}

// handleElementActivating emits the Activated lifecycle event, runs the
// element-type behavior, then arms any boundary events attached to this element
// (a no-op for a node with none).
func handleElementActivating(c *ProcessingContext) {
	ei := &c.cmd.Value.element
	c.AppendElementEvent(c.cmd.Key, model.IntentActivated, *ei)
	// The token exists here and its behavior has not run yet, which is the one point
	// where stopping it costs nothing: the element instance is on the log and can
	// carry an incident, and nothing downstream has been set in motion
	// (ADR-0272).
	if c.p.chargeToken(ei.TokenID) {
		parkOverBudget(c, c.cmd.Key, ei)
		return
	}
	runElementBehavior(c, c.cmd.Key, ei)
}

// parkOverBudget stops a token that has used up its execution budget: the element
// stays Activated, its behavior never runs, and an incident says why. Resolving it
// runs the behavior — resumeParkedElement dispatches on the incident's reason, which
// is what makes "this element never got to start" distinguishable from every other
// way an element can be parked (ADR-0272).
func parkOverBudget(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		ElementId:          ei.ElementId,
		RaisedAt:           c.Now(),
		Message:            c.p.overBudgetMessage(),
		Reason:             model.IncidentOverBudget,
	})
}

// runElementBehavior is what an activated element does: seed its iterations if it is
// a multi-instance body, otherwise map its inputs, run its behavior and arm its
// boundary events. Split out of handleElementActivating because an element the
// execution budget stopped runs exactly this, later, when its incident is resolved —
// so the resumed element starts the same way a fresh one would rather than a
// second, drifting copy of it.
func runElementBehavior(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	// A multi-instance body seeds its iterations rather than running the node's real
	// behavior; its per-iteration data-input associations and io-mappings apply on
	// each inner instance, not on the body (ADR-0077). An inner instance (role 2)
	// falls through to the normal path and runs the real behavior.
	if node := c.process(ei.ProcessDefKey).Node(ei.ElementId); node.MultiInstance >= 0 && ei.MultiInstance != miInner {
		seedMultiInstance(c, key, ei)
		armBoundaryEvents(c, key, ei)
		return
	}
	// Read the activity's data-input associations into process variables before its
	// behavior runs, so the activity's own FEEL (e.g. a script task's expression)
	// sees them (ADR-0059), then evaluate its zeebe:ioMapping inputs into its
	// activity-local scope, so the behavior (and any worker) reads the mapped locals
	// resolving up the scope chain (ADR-0068). The mappings run second so one can read
	// an association's result. An armed event-subprocess trigger runs neither: see
	// isEventSubTrigger.
	if !isEventSubTrigger(ei) {
		applyDataInputAssociations(c, ei)
		if hasIOMappings(c.process(ei.ProcessDefKey), ei.ElementId) && !applyInputMappings(c, key, ei) {
			// An input past the budget was refused with an incident on this element.
			// Running the behaviour anyway would work from an input that is not there —
			// a worker would be handed a job missing what the model said to give it — and
			// completing later would clear the incident with the element. So the element
			// stays activated, exactly as the execution budget leaves one (ADR-0272), and
			// resolving re-runs this activation
			// (ADR-0294).
			return
		}
	}
	c.p.behavior(ei.BpmnElementType).OnActivated(c, key, ei)
	armBoundaryEvents(c, key, ei)
}

// Multi-instance element-instance roles (ADR-0077), mirrored on
// model.ElementInstanceValue.MultiInstance.
const (
	miNone  uint8 = 0 // not a multi-instance element instance
	miBody  uint8 = 1 // the body: the scope that seeds and joins the iterations
	miInner uint8 = 2 // one iteration: runs the node's real behavior, scoped under the body
)

// miRoleOf is the role a *fresh* activation of node carries: a multi-instance activity
// is activated as its body — the scope that seeds the iterations and, once they have
// drained, promotes the assembled output collection into the enclosing scope — and
// everything else as an ordinary element instance (ADR-0077).
//
// Every site that activates a node other than a loop's own iteration goes through this
// one function: taking a sequence flow, entering an ad-hoc subprocess, running a
// compensation handler. Two of them once built the activation themselves and left the
// role out — an exclusive gateway taking its flow, and an ad-hoc entering its contained
// activities — and the symptom was not the one you would guess: the loop still ran,
// because the seeding gate does not look at the role. It was the *ending* that broke,
// with nothing promoting the collection and the scope holding it dropped. Keep the
// decision here so there is one place to be right.
func miRoleOf(node *compiler.CompiledNode) uint8 {
	if node.MultiInstance >= 0 {
		return miBody
	}
	return miNone
}

// applyDataInputAssociations evaluates an activating activity's data-input
// associations (ADR-0059): for each, it reads the source data object and writes a
// value into the target process variable the activity reads. With an <assignment>
// <from> transform, it evaluates the FEEL over the instance's variables plus the
// source object bound under its name; with none, it copies the object's value
// verbatim. The value is written as a VariableCreated event, so replay re-applies it
// without re-reading the object or re-evaluating (invariants I4/I6).
func applyDataInputAssociations(c *ProcessingContext, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	assocs := cp.DataInputAssociations(ei.ElementId)
	for i := range assocs {
		a := &assocs[i]
		objName := cp.Intern(a.DataObject)
		obj := c.GetDataObject(ei.ProcessInstanceKey, objName)

		out := model.VariableValue{ScopeKey: ei.ProcessInstanceKey, Name: cp.Intern(a.Variable)}
		switch {
		case a.Value != nil:
			// Bind the instance variables the transform reads plus the source object
			// (under its own name) into the FEEL scope, then evaluate.
			scope := bindInputs(c, a.Value.Inputs(), ei.ProcessInstanceKey)
			if obj != nil {
				if scope == nil {
					scope = map[string]expr.Value{}
				}
				scope[objName] = expr.FromStored(toExprKind(obj.Kind), obj.Bool, obj.Text)
			}
			result, err := a.Value.Eval(scope)
			if err != nil {
				result = expr.Null
			}
			kind, b, text := expr.Classify(result)
			out.Kind, out.Bool, out.Text = toVarKind(kind), b, text
		case obj != nil:
			// No transform: copy the object's value into the variable verbatim.
			out.Kind, out.Bool, out.Text = obj.Kind, obj.Bool, obj.Text
		}

		c.AppendVariableEvent(model.IntentVariableCreated, out)
	}
}

// handleElementCompleting runs the element-type completion behavior, then — if
// this element hosts boundary events — disarms any still armed, now that it has
// completed normally (their timers/subscriptions self-retire).
func handleElementCompleting(c *ProcessingContext) {
	ei := &c.cmd.Value.element
	// Write the activity's data-output associations before it completes, so a data
	// object it produces is in state before any outgoing flow activates the next
	// element (ADR-0058). Any element type may carry associations, so this is a
	// single shared point rather than per-behavior logic. An armed event-subprocess
	// trigger is the one exception: see isEventSubTrigger.
	if !isEventSubTrigger(ei) {
		applyDataOutputAssociations(c, ei)
	}
	// Promote the activity's zeebe:ioMapping outputs to the parent scope, then drop
	// its activity-local scope, before it completes and any outgoing flow activates
	// the next element — so downstream FEEL sees the promoted values and never the
	// dropped locals (ADR-0068). Gated so a mapping-free activity keeps the pre-0068
	// behaviour with no scope-drop scan.
	if !isEventSubTrigger(ei) && hasIOMappings(c.process(ei.ProcessDefKey), ei.ElementId) {
		// A call activity's output mappings are applied against the child instance's
		// variables when the child completes (resumeCaller), not against this
		// element's local scope, so the generic promotion is skipped for it — but its
		// input-mapped local scope is still dropped (ADR-0076).
		//
		// A loop *body* is skipped too, and for the same kind of reason: it runs no
		// work of its own. Each round applied the activity's output mappings over its
		// own scope, where its result was, and promoted them (ADR-0068 with ADR-0077).
		// Re-evaluating them over the body scope — which holds no round's raw result —
		// evaluated to null, and wrote that null into the enclosing scope, fabricating
		// a variable no run produced and overwriting any real value of that name.
		if c.process(ei.ProcessDefKey).Node(ei.ElementId).Type != compiler.TypeCallActivity && ei.MultiInstance != miBody &&
			!applyOutputMappings(c, c.cmd.Key, ei) {
			// An output past the budget was refused with an incident on this element.
			// Completing it would clear that incident and drop the result the mapping was
			// meant to promote, leaving an activity that looks finished and produced
			// nothing (ADR-0294). The local scope is not dropped
			// either: it still holds the raw result the mapping reads, and resolving
			// re-runs this completion over it.
			return
		}
		// A loop's element instances drop their own scope further down this same
		// command, and it must not happen before the loop has read it: an iteration's
		// scope carries the engine's loopCounter (and its bound item), which
		// finishMultiInstanceIteration reads to know which run just finished — drop it
		// here and every run looks like the first, so a sequential loop repeats one
		// item forever and a standard loop never reaches its loopMaximum. The body's
		// scope carries what the loop produced, which promoteMultiInstanceOutput lifts
		// into the enclosing scope (ADR-0068 with ADR-0077/ADR-0133).
		if ei.MultiInstance == miNone {
			dropLocalScope(c, c.cmd.Key)
		}
	}
	// An inner multi-instance iteration does not take the node's outgoing flow (the
	// body owns it): it completes, decrementing the body's active-child counter, and
	// the body completes once the last iteration drains (ADR-0077).
	if ei.MultiInstance == miInner {
		finishMultiInstanceIteration(c, c.cmd.Key, ei)
		return
	}
	// A completing multi-instance body promotes its assembled output collection to the
	// enclosing scope and drops its own locals before it takes its outgoing flow, so
	// downstream FEEL sees the collected list (ADR-0077).
	if ei.MultiInstance == miBody {
		promoteMultiInstanceOutput(c, c.cmd.Key, ei)
	}
	// A tool of an agent-driven ad-hoc contributes its result to the container's
	// collection while its own scope is still readable — before OnCompleting drops it
	// (ADR-0253).
	collectAgentToolResult(c, c.cmd.Key, ei)
	c.p.behavior(ei.BpmnElementType).OnCompleting(c, c.cmd.Key, ei)
	afterElementCompleted(c, c.cmd.Key, ei)
}

// afterElementCompleted is what follows an element's completion behavior: its boundary
// events are disarmed and an enclosing ad-hoc gets its completion checkpoint. Both
// belong to an element that has completed, so an activity that parked because it could
// not route (activityRouteOrPark) gets neither: it is still there, its boundary events
// stay armed — an interrupting one remains a way out — and the ad-hoc around it has
// not seen it finish. They follow when the incident is resolved and the activity does
// complete, which is why resumeParkedElement calls this too.
func afterElementCompleted(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	node := c.process(ei.ProcessDefKey).Node(ei.ElementId)
	if node.ConditionalOut && c.GetElementInstance(key) != nil {
		return
	}
	if node.BoundaryCount > 0 {
		disarmBoundaryEvents(c, key, ei.ProcessInstanceKey)
	}
	// A contained activity of an ad-hoc subprocess completing is that ad-hoc's completion
	// checkpoint: re-evaluate its FEEL completion condition and, if it now holds, cancel the
	// remaining work and complete the ad-hoc (ADR-0138). A no-op for every element whose flow
	// scope is not an ad-hoc with a condition.
	checkAdHocCompletion(c, ei.FlowScopeKey)
}

// applyDataOutputAssociations evaluates a completing activity's data-output
// associations (ADR-0058): for each, it computes the written value from the
// association's FEEL expression over the instance's variables (a nil expression is
// a state-only transition that keeps the object's current value), and emits a
// DataObjectStateChanged event moving the object into the association's target data
// state (an unset target keeps the object's current state). The value and state ride
// in the event, so applyToState re-applies them on replay without re-evaluating
// (invariants I4/I6) — exactly as a script task's result variable does.
func applyDataOutputAssociations(c *ProcessingContext, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	assocs := cp.DataOutputAssociations(ei.ElementId)
	for i := range assocs {
		a := &assocs[i]
		name := cp.Intern(a.DataObject)
		cur := c.GetDataObject(ei.ProcessInstanceKey, name)

		// One arrow is one fact (invariant I6), whatever the number of members it sets:
		// the writes accumulate into a single value here and are appended once below.
		// An arrow with no writes is ADR-0058's state-only transition, and falls out of
		// the same loop running zero times over the object's current value.
		out := model.DataObjectValue{ScopeKey: ei.ProcessInstanceKey, Name: name}
		if cur != nil {
			out.Kind, out.Bool, out.Text = cur.Kind, cur.Bool, cur.Text
		}
		for j := range a.Writes {
			w := &a.Writes[j]
			result, err := w.Value.Eval(bindInputs(c, w.Value.Inputs(), ei.ProcessInstanceKey))
			if err != nil {
				// Incidents are not modeled yet; FEEL is null-propagating, so a failed
				// evaluation writes null rather than halting the processor.
				result = expr.Null
			}
			if w.TargetPath < 0 {
				// No path: this write replaces the whole value, including whatever an
				// earlier write on the same arrow put there (ADR-0058).
				kind, b, text := expr.Classify(result)
				out.Kind, out.Bool, out.Text = toVarKind(kind), b, text
				continue
			}
			// Write only one member of the (structured) object, keeping the rest
			// (ADR-0060): read the value built so far, set the member to the result,
			// and keep the merged canonical value. Reading what this loop has built
			// rather than the stored object is what lets several members of one object
			// be set from one arrow — and with one write the two are the same thing.
			leaf, ok := expr.ToJSON(result)
			if !ok {
				leaf = "null"
			}
			current := ""
			if out.Kind == model.VarJSON {
				current = out.Text
			}
			if merged, err := setJSONMember(current, cp.Intern(w.TargetPath), leaf); err == nil {
				out.Kind, out.Bool, out.Text = model.VarJSON, false, merged
			}
			// A merge that fails leaves the value as it stands — the same nothing an
			// unmergeable write did before, now stated once rather than per write.
		}

		if a.TargetState >= 0 {
			out.State = cp.Intern(a.TargetState)
		} else if cur != nil {
			out.State = cur.State // no target state: keep the current one
		}

		c.AppendDataObjectEvent(model.IntentDataObjectStateChanged, out)
	}
}

// setJSONMember returns the canonical JSON of the object `current` with the dotted
// member `path` set to the pre-encoded canonical JSON `leaf`, creating intermediate
// objects as needed (ADR-0060). A `current` that is empty or not a JSON object
// starts from an empty object — so writing a member into an unset data object creates
// it. Numbers are decoded as json.Number so decimals stay exact, and the result
// marshals with sorted keys, matching the canonical form (ADR-0037).
func setJSONMember(current, path, leaf string) (string, error) {
	root := map[string]any{}
	if strings.TrimSpace(current) != "" {
		dec := json.NewDecoder(strings.NewReader(current))
		dec.UseNumber()
		var v any
		if dec.Decode(&v) == nil {
			if m, ok := v.(map[string]any); ok {
				root = m
			}
		}
	}
	parts := strings.Split(path, ".")
	m := root
	for i, p := range parts {
		if i == len(parts)-1 {
			m[p] = json.RawMessage(leaf)
			break
		}
		child, ok := m[p].(map[string]any)
		if !ok {
			child = map[string]any{}
			m[p] = child
		}
		m = child
	}
	b, err := json.Marshal(root)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// handleJobCompleted retires the job, writes the worker's output variables into
// the job's process instance scope, and tells its element to complete. The
// outputs (carried on the completion command as StartVars) are written before the
// element completes so a downstream condition can read them; the values are frozen
// into VariableCreated events, so replay re-applies them rather than re-running
// the worker (invariant I6). Writing here mirrors how instance creation seeds its
// start variables — deterministic state mutation from already-decided data.
func handleJobCompleted(c *ProcessingContext) {
	job := c.GetJob(c.cmd.Key)
	if job == nil {
		return // already gone or never existed; nothing to do
	}
	c.AppendJobEvent(c.cmd.Key, model.IntentJobCompleted, *job)

	// The worker's output variables land in the job's element scope: its
	// activity-local scope when the task has output mappings (so those mappings can
	// read the raw result before it is dropped on completion), otherwise the process
	// scope — the pre-ADR-0068 merge behaviour. Frozen into VariableCreated events,
	// so replay re-applies them rather than re-running the worker (invariant I6).
	resultScope := job.ProcessInstanceKey
	if ei := c.GetElementInstance(job.ElementInstanceKey); ei != nil {
		resultScope = ioResultScope(c.process(ei.ProcessDefKey), job.ElementInstanceKey, ei)
	}
	// The command names the job, not the element, so the task the result belongs to has
	// to be stated here — without it a worker's result would be the one write no element
	// claims, which is the whole of what a service task produces
	// (ADR-0219).
	c.producer = job.ElementInstanceKey
	refused := false
	for i := range c.cmd.StartVars {
		v := c.cmd.StartVars[i]
		v.ScopeKey = resultScope
		if !c.AppendVariableEvent(model.IntentVariableCreated, v) {
			refused = true
		}
	}

	// A business rule task's worker evaluates its decision off the processor
	// goroutine and rides the inputs/outputs/trace back on the completion. Freeze it
	// into a history event so an operator can inspect how the decision was made, live
	// and after the fact (ADR-0066). The worker sees the job, so its keys are set;
	// stamp the scope from the authoritative job in case the worker left it zero.
	if d := c.cmd.Decision; d != nil {
		dv := *d
		dv.ProcessInstanceKey = job.ProcessInstanceKey
		dv.ElementInstanceKey = job.ElementInstanceKey
		c.AppendDecisionEvaluationEvent(dv)
	}

	// A job that was a call to a language model leaves the fact of that call on the
	// record, in this batch (ADR-0566).
	recordAgentRun(c, c.cmd.Key, job)

	// A shop send task states how an action ended (ADR-0429 §4); the outcome rides
	// the completion and is appended here, in the same batch, stamped with the
	// instance that carried the action out.
	if o := c.cmd.Value.actionOutcome; o.Valid() {
		o.InstanceKey = job.ProcessInstanceKey
		appendActionOutcome(c, o)
	}

	// An operator forced this completion rather than a worker reporting real work
	// (ADR-0159). Freeze who did it and why into append-only audit history, alongside
	// the completion events themselves, so the timeline can mark the step as manual and
	// replay rebuilds the identical trail without re-running the command (invariant I6).
	if c.cmd.Manual {
		c.AppendOperatorActionEvent(model.OperatorActionValue{
			ProcessInstanceKey: job.ProcessInstanceKey,
			ElementInstanceKey: job.ElementInstanceKey,
			JobKey:             c.cmd.Key,
			Kind:               model.OperatorActionCompleteJob,
			Actor:              c.cmd.Actor,
			Reason:             c.cmd.Reason,
		})
	}

	// A person answered a user task (ADR-0554). Who and through which form revision
	// came on the command; where the task sat is read here, while its element instance
	// is still live, and frozen into the event beside the completion (I6). A forced
	// completion is an operator's act, recorded above, and is not anybody's answer.
	if a := c.cmd.Answer; a != nil && a.Completer != "" && !c.cmd.Manual && job.JobType == compiler.UserTaskJobTypeIndex {
		a.ProcessInstanceKey = job.ProcessInstanceKey
		a.ElementInstanceKey = job.ElementInstanceKey
		a.JobKey = c.cmd.Key
		a.Assignee = job.Assignee
		a.CandidateGroups = job.CandidateGroups
		if ei := c.GetElementInstance(job.ElementInstanceKey); ei != nil {
			a.ProcessDefKey, a.ElementId = ei.ProcessDefKey, ei.ElementId
		}
		c.appendEvent(job.ProcessInstanceKey, model.VTTaskAnswer, model.IntentTaskAnswered, inflightValue{taskAnswer: a})
	}

	if ei := c.GetElementInstance(job.ElementInstanceKey); ei != nil {
		// A result past the variable budget was refused above, with an incident on this
		// element. Completing anyway would take that incident with it — terminating an
		// element clears the one it carries — and the task would look successful while
		// its result was never written. So the element stays activated: the job is done
		// and cannot be redone, and resolving the incident is what moves it on
		// (ADR-0294).
		if refused {
			return
		}
		// An agent-driven ad-hoc's round job is not a step that finishes its element: it
		// decides the next one. When it comes back naming tools, the container activates
		// them and stays Activated; only a completion naming none falls through to the
		// ordinary Completing below (ADR-0253).
		if driveAgentRound(c, job.ElementInstanceKey, ei) {
			return
		}
		c.AppendElementCommand(job.ElementInstanceKey, model.IntentCompleting, *ei)
	}
}

// handleVariablesModify applies an operator's external variable write to a running
// instance (ADR-0095). It is the manual counterpart to the variable writes a model
// makes for itself — start variables, job outputs, io-mappings — reusing the same
// VariableCreated/VariableUpdated events over the same applyToState, so the change
// is durable, replayable (invariant I6), and recorded in the instance's variable
// timeline as the audit trail, never a raw store write.
//
// The command carries the process instance in Key and the target scope in
// Value.variable.ScopeKey (0 means the instance root). It writes only when the
// instance is live and the scope belongs to it, so a correction to a finished
// instance or a foreign scope is a safe no-op. It deliberately does not re-drive the
// token: a variable a gateway has already routed on is not re-evaluated, only its
// stored value changes.
func handleVariablesModify(c *ProcessingContext) {
	piKey := c.cmd.Key
	if c.GetProcessInstance(piKey) == nil {
		return // instance finished or never existed: nothing to modify
	}
	scope := c.cmd.Value.variable.ScopeKey
	if scope == 0 {
		scope = piKey
	}
	if scope != piKey {
		// A non-root target must be a live element instance of this instance (a
		// subprocess or multi-instance body local scope); anything else is rejected so
		// a stray key cannot orphan variables under a scope no FEEL lookup reaches.
		if ei := c.GetElementInstance(scope); ei == nil || ei.ProcessInstanceKey != piKey {
			return
		}
	}
	for i := range c.cmd.StartVars {
		v := c.cmd.StartVars[i]
		v.ScopeKey = scope
		// Created for a name new to the scope, Updated for one already present — the
		// honest intent for an operator override, though applyToState upserts either
		// way. GetVariable reads through the in-flight transaction, so it sees a write
		// made earlier in this same call.
		intent := model.IntentVariableCreated
		if c.GetVariable(scope, v.Name) != nil {
			intent = model.IntentVariableUpdated
		}
		c.AppendVariableEvent(intent, v)
		// Record who made this override, alongside the variable event, so the "who
		// changed it" trail is durable and replayable (ADR-0098). The actor rides in on
		// the command; the value mirrors what was written so the audit row is
		// self-contained.
		c.AppendVariableAuditEvent(model.VariableAuditValue{
			ProcessInstanceKey: piKey,
			ScopeKey:           scope,
			Actor:              c.cmd.Actor,
			Name:               v.Name,
			Kind:               v.Kind,
			Bool:               v.Bool,
			Text:               v.Text,
		})
	}
}

// handleJobFailed applies a worker's failure report for a job (ADR-0061). The
// command carries the remaining retry count (in the job payload) and a failure
// message (in the incident payload). The job's retries are set to that count and
// the job is re-emitted: with retries left it returns to the activatable index for
// another attempt; with none it parks off the index and an incident is raised on
// its element instance, holding the token there until an operator resolves it.
// Failing a job that is gone (already completed or canceled) is a no-op.
func handleJobFailed(c *ProcessingContext) {
	job := c.GetJob(c.cmd.Key)
	if job == nil {
		return
	}
	job.Retries = c.cmd.Value.job.Retries
	// A worker reporting a failure has given the job back, so its lease is released
	// here rather than left to elapse. Without this a failed job stayed held for the
	// rest of its lease — invisible to every worker including the one that just
	// reported — which with a five-minute default lease turned an immediate retry
	// into five minutes of dead time per attempt.
	//
	// Only the lease is cleared, not Assignee: that field is also a *user task's*
	// claimant (ADR-0042), and an operator failing a user task's job must not silently
	// unclaim it. Clearing the lease is what returns the job to the index, and it is
	// also what stops the reporting worker from reporting twice, since a fenced report
	// requires a live lease.
	job.LeaseExpiresAt = 0
	recordJobFailure(c, c.cmd.Key, job, c.cmd.RetryBackoff, c.cmd.Value.incident.Message, model.IncidentUnclassified)
}

// recordJobFailure emits a failed job — its retries already set and its lease already
// released — and what its retry count makes of it: another attempt, held off by backoff
// nanoseconds when that is positive, while it has retries left; an incident with message
// and reason once it has none. It is a worker's failure report (handleJobFailed) and also
// a worker error nothing catches (handleJobError), which is a failure with no retries
// left: the job stays, and resolving the incident is the retry (ADR-0061).
func recordJobFailure(c *ProcessingContext, key uint64, job *model.JobValue, backoff int64, message string, reason model.IncidentReason) {
	// A worker-requested retry backoff (ADR-0111): with retries left and a positive delay,
	// hold the job off the activatable index (RetryDueDate keeps PutJob from indexing it) and
	// arm a retry timer that re-activates it when the backoff elapses. The due date is read
	// from the clock here and frozen into the event (I6). A zero backoff is the pre-0111 path.
	if job.Retries > 0 && backoff > 0 {
		job.RetryDueDate = c.Now() + backoff
		c.AppendJobEvent(key, model.IntentJobFailed, *job)
		c.AppendTimerEvent(c.NewKey(), model.IntentTimerCreated, model.TimerValue{
			ProcessInstanceKey: job.ProcessInstanceKey,
			JobKey:             key,
			DueDate:            job.RetryDueDate,
		})
		return
	}
	c.AppendJobEvent(key, model.IntentJobFailed, *job)
	// With retries left and nothing holding it, the job is back on the activatable index
	// the moment this batch is durable, and a worker long-polling its type must be told —
	// every other path that puts a job there does (creation, a backoff or a lease
	// running out, a resolved incident). Without it a waiting worker slept out its whole
	// poll while the job it was waiting for sat there, which is the dead time releasing
	// the lease above was meant to remove.
	if job.Retries > 0 && job.RetryDueDate == 0 {
		c.NotifyJobAvailable(job.JobType)
	}
	if job.Retries <= 0 {
		var elementId int32
		if ei := c.GetElementInstance(job.ElementInstanceKey); ei != nil {
			elementId = ei.ElementId
		}
		c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
			ProcessInstanceKey: job.ProcessInstanceKey,
			ElementInstanceKey: job.ElementInstanceKey,
			JobKey:             key,
			ElementId:          elementId,
			RaisedAt:           c.Now(),
			Message:            message,
			Reason:             reason,
		})
	}
}

// reactivateJobAfterBackoff re-activates a job whose retry-backoff timer just fired (ADR-0111):
// it clears the job's RetryDueDate and re-emits it, so PutJob returns it to the activatable
// index, then notifies workers. A job that is gone (its instance was cancelled during the
// backoff) is a no-op — the timer self-retires.
func reactivateJobAfterBackoff(c *ProcessingContext, jobKey uint64) {
	job := c.GetJob(jobKey)
	if job == nil {
		return
	}
	job.RetryDueDate = 0
	c.AppendJobEvent(jobKey, model.IntentJobCreated, *job)
	c.NotifyJobAvailable(job.JobType)
}

// handleJobActivate leases a job to an external worker (ADR-0007). The job stays stored
// and stays owned by its element; what changes is that it leaves the activatable index
// and records who holds it until when, so a second worker pulling the same type is not
// handed the same work.
//
// The deadline is read from the clock here and frozen into the event (invariant I6), and
// a lease timer is armed to release it. Activating a job that is gone — completed,
// cancelled, or interrupted by a boundary event while the worker was deciding — is a
// no-op, as is activating one another worker already holds: the index is what offers a
// job, and a held job is not on it, so this only happens on a stale or racing command.
func handleJobActivate(c *ProcessingContext) {
	job := c.GetJob(c.cmd.Key)
	if job == nil || job.LeaseExpiresAt != 0 {
		return
	}
	job.Assignee = c.cmd.Value.job.Assignee
	job.LeaseExpiresAt = c.Now() + c.cmd.LeaseFor
	// Every lease gets its own epoch, and it is the token the worker presents when it
	// reports the outcome (ADR-0007's fencing item). Assignee alone cannot fence: two
	// instances of one worker deployment share a name, so a report from a holder whose
	// lease elapsed would be accepted while the second instance still holds the job.
	// Incremented here, at command time, and frozen into the event — never recomputed
	// on replay (I6), or a worker holding a lease across a restart would be fenced out
	// of its own job.
	job.LeaseEpoch++
	c.AppendJobEvent(c.cmd.Key, model.IntentJobActivated, *job)
	c.AppendTimerEvent(c.NewKey(), model.IntentTimerCreated, model.TimerValue{
		ProcessInstanceKey: job.ProcessInstanceKey,
		JobKey:             c.cmd.Key,
		DueDate:            job.LeaseExpiresAt,
		JobKind:            model.JobTimerLease,
	})
}

// expireJobLease releases a lease whose deadline has passed (ADR-0007): the worker
// holding the job never reported, so the job is offered again. A job that is gone — the
// normal case, because a worker that finishes before its deadline leaves the timer behind
// — is a no-op, and so is one whose lease was already released.
//
// It clears *only* the lease. A job can also be held by a retry backoff (ADR-0111), and
// PutJob returns it to the index only when nothing holds it, so a lease expiring during a
// backoff releases its own hold and leaves the job waiting out the rest of the backoff.
// Workers are notified only if the job actually became pullable, for the same reason.
func expireJobLease(c *ProcessingContext, jobKey uint64) {
	job := c.GetJob(jobKey)
	if job == nil || job.LeaseExpiresAt == 0 {
		return
	}
	job.Assignee = ""
	job.LeaseExpiresAt = 0
	c.AppendJobEvent(jobKey, model.IntentJobTimedOut, *job)
	if job.Retries > 0 && job.RetryDueDate == 0 {
		c.NotifyJobAvailable(job.JobType)
	}
}

// handleJobError handles a worker throwing a BPMN error from its job (ADR-0089): it
// cancels the job (the token neither retries nor completes) and propagates the error from
// the job's element to the nearest matching error handler. A matching error boundary on the
// service task — or an enclosing scope — catches it, and an error leaving a call
// activity's child goes on to the caller. The thrown code rides in the command's
// incident.Message (a transient command carrier). Throwing on a job that is gone is a
// no-op.
//
// An error with nowhere to go is the exception: the job is kept rather than canceled,
// its retries spent, under a job incident naming the code. That is the shape a failed
// job with no retries left has, so resolving it is the same genuine retry — the job
// goes back to the workers (ADR-0061). Canceling it instead left the incident pointing
// at nothing, and resolving that cleared the incident and left the token on the task
// with neither a job nor an incident.
func handleJobError(c *ProcessingContext) {
	job := c.GetJob(c.cmd.Key)
	if job == nil {
		return
	}
	code := c.cmd.Value.incident.Message
	// An operator forced this throw rather than a worker reporting it (ADR-0159): who,
	// why and which code are frozen into the audit history ahead of whatever the throw
	// does, caught or not, so replay rebuilds the trail without re-running the command.
	if c.cmd.Manual {
		c.AppendOperatorActionEvent(model.OperatorActionValue{
			ProcessInstanceKey: job.ProcessInstanceKey,
			ElementInstanceKey: job.ElementInstanceKey,
			JobKey:             c.cmd.Key,
			Kind:               model.OperatorActionThrowJobError,
			Actor:              c.cmd.Actor,
			Reason:             c.cmd.Reason,
			ErrorCode:          code,
		})
	}
	throwJobError(c, c.cmd.Key, job, code, c.cmd.ErrorMessage)
}

// throwJobError throws code from the job's element: to the nearest handler that
// catches it, or — with nowhere to go — onto an incident that keeps the job, its
// retries spent. A worker's report and an enforcement point's request for approval
// (ADR-0475 §9) throw through here alike.
func throwJobError(c *ProcessingContext, key uint64, job *model.JobValue, code, message string) {
	if ei := c.GetElementInstance(job.ElementInstanceKey); ei != nil && errorUncaughtAtRoot(c, job.ElementInstanceKey, ei, code) {
		// Given back as a failing worker gives it back (handleJobFailed): the lease is
		// released, Assignee left alone.
		job.Retries = 0
		job.LeaseExpiresAt = 0
		msg := unhandledErrorMessage(code)
		if message != "" {
			msg += ": " + message
		}
		recordJobFailure(c, key, job, 0, msg, model.IncidentUnhandledError)
		return
	}
	c.AppendJobEvent(key, model.IntentJobCanceled, *job)
	propagateError(c, job.ElementInstanceKey, code)
}

// handleIncidentResolved clears an incident and resumes the work it blocked
// (ADR-0061). The command is keyed by the incident's element instance and carries
// a positive retry count: the incident is deleted and its job re-created with that
// many retries, so the job returns to the activatable index and a worker retries it
// — the same path a fresh job takes. If the cause is unfixed the job fails again
// and a new incident is raised. Resolving an incident that is gone is a no-op.
//
// A write refused for its size (ADR-0294) is the exception: nothing can retry it yet
// (#1123), so resolving raises it again instead of resuming (raiseRefusedWriteAgain).
func handleIncidentResolved(c *ProcessingContext) {
	inc := c.GetIncident(c.cmd.Key)
	if inc == nil {
		return
	}
	c.AppendIncidentEvent(model.IntentIncidentResolved, *inc)
	if inc.Reason == model.IncidentVariableTooLarge {
		raiseRefusedWriteAgain(c, *inc)
		return
	}
	if inc.JobKey == 0 {
		// A timer incident carries no job (ADR-0064): re-arm the parked catch/boundary
		// element instead of re-creating one.
		resumeParkedElement(c, inc.ElementInstanceKey, inc.Reason)
		return
	}
	job := c.GetJob(inc.JobKey)
	if job == nil {
		return // the job vanished (e.g. its instance was canceled); nothing to resume
	}
	job.Retries = c.cmd.Value.job.Retries
	c.AppendJobEvent(inc.JobKey, model.IntentJobCreated, *job)
	c.NotifyJobAvailable(job.JobType)
}

// refusedWriteAgainPrefix opens the message of a refusal that resolving raised again.
const refusedWriteAgainPrefix = "Resolving cannot write this value again, so the incident was raised again. " +
	"The element moves on only by an interrupting event, or when the instance is canceled. "

// raiseRefusedWriteAgain answers the resolve of a write refused for its size (ADR-0294)
// with the same incident, raised again on the same element. Resolving has nothing to
// re-run for such a write yet (#1123): a job's result and a message's payload existed
// only in the command that brought them, and no resume path re-runs a mapping, a script
// or a loop round from the point it stopped. Clearing the incident left the element
// standing with no incident at all, and the resume by node type did worse for two of
// them: a user task was created without its refused input, or asked its question a
// second time, and a call activity started its child again. Raising it again keeps the
// report beside the element until the operator ends it another way.
//
// The incident is the resolved one, sizes and variable included; only the time it was
// raised is new, read here and frozen into the event (I6). The prefix is added once, so
// resolving again and again does not grow the message.
func raiseRefusedWriteAgain(c *ProcessingContext, inc model.IncidentValue) {
	inc.RaisedAt = c.Now()
	if !strings.HasPrefix(inc.Message, refusedWriteAgainPrefix) {
		inc.Message = refusedWriteAgainPrefix + inc.Message
	}
	c.AppendIncidentEvent(model.IntentIncidentCreated, inc)
}

// resumeParkedElement resumes a parked element whose incident carries no job: it
// re-runs whatever the element was doing when it stopped. That began as re-arming a
// catch/boundary timer whose FEEL schedule failed (ADR-0064) and now covers a
// mockup task's next attempt (ADR-0120), a runaway loop's next runs (ADR-0133) and a
// gateway's routing decision (ADR-0273). In every case the
// work is *re-run*, not skipped: it either succeeds and the token moves on, or fails
// again and raises a fresh incident. Resolve is a genuine retry, never a blind clear.
//
// The element cannot actually be gone here, despite what the check below reads
// like: this is only reached from handleIncidentResolved once it has found the
// incident, and terminating an element deletes the incident it carried (applyToState),
// so an incident never outlives its element. The check stays because the processor
// loop has no recover() — if that invariant ever shifts, returning is a no-op while
// dereferencing nil would take the whole partition down with it.
func resumeParkedElement(c *ProcessingContext, elKey uint64, reason model.IncidentReason) {
	ei := c.GetElementInstance(elKey)
	if ei == nil {
		return
	}
	cp := c.process(ei.ProcessDefKey)
	if cp == nil {
		return
	}
	// An element the execution budget stopped never ran at all, whatever its type, so
	// running it now is the whole of the resume (ADR-0272). The
	// reason says so outright; every case below infers the resume from the node type,
	// which only works while a node type has one way of getting stuck.
	switch reason {
	case model.IncidentOverBudget, model.IncidentTooManyIterations:
		runElementBehavior(c, elKey, ei)
		return
	case model.IncidentAgentLimit:
		// An agent parked at a bound (ADR-0566): the operator grants
		// the allowance once more, which is simply the next round. Nothing is reset —
		// the count and the sums run on, and the next multiple parks it again.
		createAgentRoundJob(c, elKey, ei)
		return
	case model.IncidentNoFlowTaken:
		// An activity that finished and could not route (activityRouteOrPark). The
		// retry is the decision and what follows a completion, not the completion
		// behavior: that ran, and running it again would apply output mappings over a
		// scope that is gone. It decides against the variables as they are now, so it
		// takes its flows exactly once or parks again on a fresh incident. The value is
		// copied because completing deletes the element this pointer reads.
		parked := *ei
		completeAndTakeFlows(c, elKey, &parked)
		afterElementCompleted(c, elKey, &parked)
		return
	}
	// A parked runaway loop carries a job-less incident too (ADR-0133, amended), on the
	// loop body rather than on a timer element: resolving it resumes the loop.
	if ei.MultiInstance == miBody && standardLoop(cp, ei.ElementId) {
		resumeStandardLoop(c, elKey, ei)
		return
	}
	node := cp.Node(ei.ElementId)
	switch node.Type {
	case compiler.TypeUserTask:
		// A user task whose assignment expression could not be resolved parked
		// without a job. Re-running the activation re-evaluates it against the
		// variables as they are now, which is the whole of the retry: it either
		// addresses somebody and creates the job, or parks again on a fresh
		// incident. It never creates a job addressed to nobody.
		c.p.behavior(ei.BpmnElementType).OnActivated(c, elKey, ei)
	case compiler.TypeExclusiveGateway, compiler.TypeInclusiveGateway, compiler.TypeComplexGateway:
		// A gateway that could not route parked holding its token
		// (ADR-0273). Resolving re-runs the decision from
		// the same entry point the arrival ran, so the retry is genuine: a gateway
		// that still cannot route parks again on a fresh incident instead of
		// quietly clearing, and one that now can takes its flow exactly once. A
		// complex gateway's incident sits on an arrival or a reset marker, and both
		// advance the gateway as a whole (ADR-0551).
		c.p.behavior(ei.BpmnElementType).OnActivated(c, elKey, ei)
	case compiler.TypeCallActivity:
		// A call activity whose target only its triggers can start parked without
		// creating the child (ADR-0426). Re-running the activation resolves the
		// target again, as it is now: a target that gained a none start or was
		// redirected is called, one that still cannot say where to begin parks again.
		c.p.behavior(ei.BpmnElementType).OnActivated(c, elKey, ei)
	case compiler.TypeErrorEndEvent:
		// An error end parks only when nothing caught its error (ADR-0089), so an
		// incident recorded before IncidentUnhandledError existed is that one too.
		// Resolving throws the error again rather than clearing the incident and
		// leaving the token behind none: a handler that has come into reach catches
		// it, and one still missing parks it again on a fresh incident.
		if reason == model.IncidentUnhandledError || reason == model.IncidentUnclassified {
			propagateError(c, elKey, cp.ErrorEnd(node.Detail).ErrorCode)
		}
	case compiler.TypeMockupTask:
		// A resolved mockup-failure incident (ADR-0120): re-arm a fresh attempt. The
		// new timer key drives an independent duration and failure draw, so a retry can
		// make progress rather than deterministically failing again.
		armMockupTimer(c, elKey, ei)
	case compiler.TypeTimerCatchEvent:
		armOneShotTimer(c, elKey, ei, cp.TimerCatch(node.Detail).Schedule)
	case compiler.TypeBoundaryEvent:
		if d := cp.BoundaryEvent(node.Detail); d.Kind == compiler.BoundaryTimer {
			armOneShotTimer(c, elKey, ei, d.Schedule)
		}
	case compiler.TypeEventSubProcessStart:
		// A recurring event-subprocess timer trigger whose FEEL cycle failed to re-arm
		// (ADR-0111): re-run its arm, which re-resolves against current variables.
		if d := cp.EventSubProcess(node.EventSub); d.Kind == compiler.BoundaryTimer {
			armOneShotTimer(c, elKey, ei, d.Schedule)
		}
	}
}

// handleJobAssigned rewrites a job's user-task assignee (claim sets it, unclaim
// clears it) and re-emits the job so the change is persisted through the one
// applyToState (ADR-0042). Assigning a job that is gone — already completed or
// never existed — is a no-op. The command carries only the new assignee; every
// other job field is preserved from the stored job.
func handleJobAssigned(c *ProcessingContext) {
	job := c.GetJob(c.cmd.Key)
	if job == nil {
		return
	}
	job.Assignee = c.cmd.Value.job.Assignee
	c.AppendJobEvent(c.cmd.Key, model.IntentJobAssigned, *job)
}

// handleTimerTriggered fires a due timer. The command carries the timer value
// (supplied by TriggerDueTimers), so no extra read is needed. A start timer (no
// owning instance, ADR-0051) instantiates its definition and, if it recurs, arms
// its next occurrence; an instance timer tells its waiting element to complete.
func handleTimerTriggered(c *ProcessingContext) {
	timer := c.cmd.Value.timer
	c.AppendTimerEvent(c.cmd.Key, model.IntentTimerTriggered, timer)
	if timer.JobKey != 0 {
		// A job timer: it releases one of the holds on a job rather than firing an element.
		// Checked first — a job timer carries no element. Which hold it releases is the
		// timer's own kind, because a job can carry both at once (see expireJobLease).
		if timer.JobKind == model.JobTimerLease {
			expireJobLease(c, timer.JobKey) // a worker's lease elapsed (ADR-0007)
		} else {
			reactivateJobAfterBackoff(c, timer.JobKey) // a retry backoff elapsed (ADR-0111)
		}
		return
	}
	if timer.ProcessInstanceKey == 0 {
		fireStartTimer(c, timer)
		return
	}
	if timer.ElementInstanceKey == 0 {
		// An instance-expiry (TTL) timer owns no element — its firing terminates the whole
		// instance through the ordinary cancellation path (ADR-0085). Terminating an
		// instance already gone (completed or cancelled first) is a no-op, so a race with
		// normal completion is safe.
		if pi := c.GetProcessInstance(timer.ProcessInstanceKey); pi != nil {
			c.AppendProcessInstanceCommand(timer.ProcessInstanceKey, model.IntentTerminating, *pi)
		}
		return
	}
	ei := c.GetElementInstance(timer.ElementInstanceKey)
	if ei == nil {
		return // element gone (cancelled/completed/host-interrupted): self-retire
	}
	if raw, ok := recurringBoundarySchedule(c, ei); ok {
		fireRecurringOrIncident(c, timer, ei, raw, fireRecurringBoundary)
		return
	}
	if raw, ok := recurringEventSubSchedule(c, ei); ok {
		fireRecurringOrIncident(c, timer, ei, raw, fireRecurringEventSub)
		return
	}
	// A mockup task's duration timer (ADR-0120): per its fail probability, drawn from
	// this fired timer's key, simulate a failure instead of completing. With an error
	// code it throws a BPMN error (caught by a matching error boundary/event subprocess,
	// ADR-0089); otherwise it raises a job-less incident that parks the element. The
	// TimerTriggered event is already appended above, so the fired timer is consumed on
	// the failure path too.
	if detail := mockupFailureDetail(c, ei, c.cmd.Key); detail != nil {
		if detail.ErrorCode != "" {
			propagateError(c, timer.ElementInstanceKey, detail.ErrorCode)
		} else {
			raiseMockupIncident(c, timer.ElementInstanceKey, ei, mockupFailMessage(detail))
		}
		return
	}
	c.AppendElementCommand(timer.ElementInstanceKey, model.IntentCompleting, *ei)
}

// fireRecurringOrIncident resolves a recurring timer's (possibly FEEL) schedule on the
// occurrence that just fired and either fires it (arming the next occurrence) or, if the FEEL
// can't be re-evaluated against the instance's current variables, raises the ADR-0064 job-less
// incident and parks — instead of silently ceasing to recur (ADR-0111). Resolving the incident
// re-arms the element (resumeParkedElement).
func fireRecurringOrIncident(c *ProcessingContext, timer model.TimerValue, ei *model.ElementInstanceValue, raw compiler.TimerSchedule, fire func(*ProcessingContext, model.TimerValue, *model.ElementInstanceValue, compiler.TimerSchedule)) {
	sched, err := resolveScheduleErr(c, raw, ei.ProcessInstanceKey)
	if err != nil {
		raiseTimerScheduleIncident(c, timer.ElementInstanceKey, ei, err)
		return
	}
	fire(c, timer, ei, sched)
}

// recurringBoundarySchedule reports whether ei is a non-interrupting boundary timer whose
// schedule recurs, and returns its *unresolved* schedule to re-arm from (ADR-0054). This is a
// pure compiled-type check; the caller (fireRecurringOrIncident) resolves the schedule — a FEEL
// cycle is re-evaluated on each occurrence against the instance's current variables (ADR-0056),
// and a failure raises an incident rather than silently stopping (ADR-0111).
func recurringBoundarySchedule(c *ProcessingContext, ei *model.ElementInstanceValue) (compiler.TimerSchedule, bool) {
	cp := c.process(ei.ProcessDefKey)
	node := cp.Node(ei.ElementId)
	if node.Type != compiler.TypeBoundaryEvent {
		return compiler.TimerSchedule{}, false
	}
	d := cp.BoundaryEvent(node.Detail)
	if d.Kind != compiler.BoundaryTimer || d.Interrupting || !d.Schedule.Repeats() {
		return compiler.TimerSchedule{}, false
	}
	return d.Schedule, true
}

// fireRecurringBoundary spawns the boundary's outgoing (reminder) token without
// completing the boundary element instance — it stays armed — then arms the next
// occurrence, re-anchored to the clock and frozen into the event (I6), counting a
// finite Rn cycle down. When the count runs out it stops arming; the idle boundary
// is removed when its host completes (existing disarm). If its host is later
// interrupted or completes, the last re-armed timer finds no instance and does
// nothing (ADR-0054).
func fireRecurringBoundary(c *ProcessingContext, timer model.TimerValue, ei *model.ElementInstanceValue, sched compiler.TimerSchedule) {
	takeOutgoingFlows(c, ei)
	if timer.Repetitions == 0 {
		return // finite cycle exhausted: stop arming, leave the boundary idle
	}
	// NextDue only reports !ok for a one-shot schedule, which cannot reach here: the
	// caller gates on Repeats(), and resolving a FEEL cycle goes through parseTimeCycle,
	// which yields only cycle kinds. The check stays because the alternative is arming a
	// timer at the zero due date — permanently overdue, re-firing and re-arming on every
	// tick — which is a far worse failure than returning.
	next, ok := sched.NextDue(c.Now())
	if !ok {
		return
	}
	reps := timer.Repetitions
	if reps > 0 {
		reps-- // count down a finite cycle; an infinite one (-1) stays -1
	}
	c.AppendTimerEvent(c.NewKey(), model.IntentTimerCreated, model.TimerValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: timer.ElementInstanceKey,
		TargetElementId:    ei.ElementId,
		DueDate:            next,
		Repetitions:        reps,
	})
}

// recurringEventSubSchedule reports whether ei is a non-interrupting timer-triggered
// event-subprocess trigger whose schedule recurs (a cycle), and returns the concrete
// schedule to re-arm from — the event-subprocess analog of recurringBoundarySchedule
// (ADR-0082). A one-shot (duration/date) or interrupting trigger fires once through the
// generic Completing path instead; ok is false if the schedule can't resolve.
func recurringEventSubSchedule(c *ProcessingContext, ei *model.ElementInstanceValue) (compiler.TimerSchedule, bool) {
	if ei.BpmnElementType != uint8(compiler.TypeEventSubProcessStart) {
		return compiler.TimerSchedule{}, false
	}
	cp := c.process(ei.ProcessDefKey)
	d := cp.EventSubProcess(cp.Node(ei.ElementId).EventSub)
	if d.Kind != compiler.BoundaryTimer || d.Interrupting || !d.Schedule.Repeats() {
		return compiler.TimerSchedule{}, false
	}
	return d.Schedule, true
}

// fireRecurringEventSub fires a recurring non-interrupting event-subprocess timer: it
// activates a fresh handler run without completing the trigger (which stays armed), then
// arms the next occurrence — re-anchored to the clock, frozen into the event (I6), and
// counting a finite Rn cycle down. When the count runs out it stops arming; the idle
// trigger is disarmed when its scope completes. It mirrors fireRecurringBoundary (ADR-0054).
func fireRecurringEventSub(c *ProcessingContext, timer model.TimerValue, ei *model.ElementInstanceValue, sched compiler.TimerSchedule) {
	activateEventSubHandler(c, ei, ei.FlowScopeKey)
	if timer.Repetitions == 0 {
		return // finite cycle exhausted: stop arming, leave the trigger idle
	}
	// NextDue only reports !ok for a one-shot schedule, which cannot reach here: the
	// caller gates on Repeats(), and resolving a FEEL cycle goes through parseTimeCycle,
	// which yields only cycle kinds. The check stays because the alternative is arming a
	// timer at the zero due date — permanently overdue, re-firing and re-arming on every
	// tick — which is a far worse failure than returning.
	next, ok := sched.NextDue(c.Now())
	if !ok {
		return
	}
	reps := timer.Repetitions
	if reps > 0 {
		reps-- // count down a finite cycle; an infinite one (-1) stays -1
	}
	c.AppendTimerEvent(c.NewKey(), model.IntentTimerCreated, model.TimerValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: timer.ElementInstanceKey,
		TargetElementId:    ei.ElementId,
		DueDate:            next,
		Repetitions:        reps,
	})
}

// fireStartTimer instantiates the definition a due start timer names — through the
// same create-instance command an API create uses, so the instance's events and
// recovery are identical (ADR-0035) — then, if the timer recurs, arms its next
// occurrence with a due date re-anchored to the current clock (so a long outage
// does not replay a backlog) and frozen into the arming event (I6). A timer whose
// definition was undeployed or superseded finds no compiled process and stops.
func fireStartTimer(c *ProcessingContext, timer model.TimerValue) {
	cp := c.process(timer.ProcessDefKey)
	if cp == nil {
		return
	}
	// A deactivated definition keeps its start timer ticking and re-arming below, but
	// does not instantiate while inactive — the operator paused new runs (ADR-0119). A
	// recurring schedule resumes cleanly when reactivated; a one-shot that came due
	// while paused is simply skipped.
	if c.p.ProcessActive(timer.ProcessDefKey) {
		// A timer start has no correlation key, and instantiates at the timer that fired.
		c.AppendCreateInstanceCommand(timer.ProcessDefKey, nil, "", timer.TargetElementId)
	}
	if timer.Repetitions == 0 {
		return // one-shot (duration/date) or a finite cycle that has run out
	}
	node := cp.Node(timer.TargetElementId)
	if node.Type != compiler.TypeTimerStartEvent {
		return
	}
	// A start-event FEEL schedule is constant (the compiler enforces it), so it
	// resolves against an empty scope (ADR-0056).
	sched, ok := resolveSchedule(c, cp.TimerStart(node.Detail).Schedule, 0)
	if !ok {
		return
	}
	// NextDue only reports !ok for a one-shot schedule, and a one-shot start timer
	// carries Repetitions 0 and returned above — so only a recurring one gets here, and
	// a recurring schedule always has a next occurrence. The check stays because the
	// alternative is arming a timer at the zero due date: permanently overdue, re-firing
	// and re-arming on every tick, which is a far worse failure than returning.
	next, ok := sched.NextDue(c.Now())
	if !ok {
		return
	}
	reps := timer.Repetitions
	if reps > 0 {
		reps-- // count down a finite cycle; an infinite one (-1) stays -1
	}
	c.AppendTimerEvent(c.NewKey(), model.IntentTimerCreated, model.TimerValue{
		ProcessDefKey:   timer.ProcessDefKey,
		TargetElementId: timer.TargetElementId,
		DueDate:         next,
		Repetitions:     reps,
	})
}

// handleTimerStartArm arms a freshly deployed definition's timer start events and
// retires any that a prior version of the same process left armed, so only the
// latest version's schedule is active (ADR-0051). It runs once per fresh deploy,
// never on recovery — commands are not replayed (I6), and the restored
// TimerCreated events already hold the armed timers. The command carries the new
// definition key in cmd.Key.
func handleTimerStartArm(c *ProcessingContext) {
	defKey := c.cmd.Key
	cp := c.process(defKey)
	if cp == nil {
		return
	}
	// Retire a prior version's start timers for the same process id, and note which
	// of this definition's elements are already armed (idempotency if arm repeats).
	armed := map[int32]bool{}
	c.ForEachStartTimer(func(key uint64, v model.TimerValue) {
		if v.ProcessDefKey == defKey {
			armed[v.TargetElementId] = true
			return
		}
		if other := c.process(v.ProcessDefKey); other != nil && other.ProcessId() == cp.ProcessId() {
			c.AppendTimerEvent(key, model.IntentTimerCanceled, v)
		}
	})
	now := c.Now()
	for _, s := range cp.TimerStartEvents() {
		if armed[s.ElementId] {
			continue
		}
		// A start-event FEEL schedule is constant (compiler-enforced), so it
		// resolves against an empty scope; an unresolvable one is not armed (ADR-0056).
		sched, ok := resolveSchedule(c, s.Schedule, 0)
		if !ok {
			continue
		}
		c.AppendTimerEvent(c.NewKey(), model.IntentTimerCreated, model.TimerValue{
			ProcessDefKey:   defKey,
			TargetElementId: s.ElementId,
			DueDate:         sched.FirstDue(now),
			Repetitions:     sched.Repetitions,
		})
	}
}

// publisher is who sent a message no instance sent: an inbound watch when the publish
// carries a source id (ADR-0075), and otherwise a publish — the route, or atlas's own
// order and fulfilment publishes.
func publisher(src model.InboundDeliveryValue) sender {
	if src.SourceID != "" {
		return sender{source: model.DispatchFromInbound}
	}
	return sender{source: model.DispatchFromPublish}
}

// handleMessagePublished correlates an externally published message (from the
// HTTP API) against the open subscriptions. The command carries the message name
// and correlation key (in its subscription payload) and any payload variables (in
// StartVars); correlation is the same path a message throw event uses.
func handleMessagePublished(c *ProcessingContext) {
	pub := c.cmd.Value.subscription
	// A publish from an external event source (ADR-0075) carries a source id and
	// sequence; deduplicate it against the source's durable high-water mark so an
	// at-least-once replay is skipped rather than re-correlated (which would
	// double-start a message-start process). An API/throw publish has an empty
	// source id and is never deduplicated. The high-water advance rides this same
	// batch as the correlate/start effects, so one fsync commits them atomically.
	src := c.cmd.Value.inbound
	if src.SourceID != "" {
		hw, err := c.tx.InboundHighWater(src.SourceID)
		if err != nil {
			c.p.fail(err)
			return
		}
		if src.SourceSeq <= hw {
			return // already applied; a duplicate delivery is a no-op
		}
		c.AppendInboundDeliveryEvent(src)
	}
	ttl := c.cmd.MessageTTL
	id := c.cmd.MessageID
	if ttl <= 0 {
		// No time to live: ADR-0020's publish, a no-op when nothing matches, and an id
		// means nothing without a lifetime to remember it for.
		correlateMessage(c, pub.MessageName, pub.CorrelationKey, c.cmd.StartVars, publisher(src))
		return
	}
	// A message with an id that is still remembered is the same message again: a
	// sender's retry. It is dropped whether the first copy waits in the buffer or was
	// delivered at once (ADR-0370 idempotency).
	if id != "" {
		taken, err := c.tx.MessageIdTaken(pub.MessageName, pub.CorrelationKey, id)
		if err != nil {
			c.p.fail(err)
			return
		}
		if taken {
			return
		}
	}
	// An API publish has no sending instance, so the recorded flow's sender is 0.
	delivered := correlateMessage(c, pub.MessageName, pub.CorrelationKey, c.cmd.StartVars, publisher(src))
	// The expiry is read from the clock here and frozen into the event, so replay
	// keeps the message exactly as long as the live run did (I6).
	now := c.Now()
	msg := model.MessageValue{
		MessageName:    pub.MessageName,
		CorrelationKey: pub.CorrelationKey,
		MessageId:      id,
		ExpiresAt:      now + int64(ttl),
		BufferedAt:     now,
	}
	switch {
	case !delivered:
		msg.Variables = c.cmd.StartVars
		c.AppendMessageEvent(c.NewKey(), model.IntentMessageBuffered, msg)
	case id != "":
		c.AppendMessageEvent(c.NewKey(), model.IntentMessageIdRecorded, msg)
	}
}

// handleMessageExpiring drops a message whose time to live has passed (ADR-0370). The
// sweep read the due entry outside the batch, so the handler checks it is still there:
// two sweeps may offer the same message, and a message without an id that was consumed
// meanwhile has no entry left to expire. Expiry is not an incident — a message nobody
// was waiting for is an ordinary outcome (ADR-0370, ADR-0337).
func handleMessageExpiring(c *ProcessingContext) {
	msg := c.cmd.Value.message
	pending, err := c.tx.MessageExpiryPending(c.cmd.Key, msg.ExpiresAt)
	if err != nil {
		c.p.fail(err)
		return
	}
	if !pending {
		return
	}
	c.AppendMessageEvent(c.cmd.Key, model.IntentMessageExpired, msg.WithoutPayload())
}

// openMessageSubscription opens the subscription an element waits on and, when a
// message for its name and key already waits in the buffer, delivers the oldest one at
// once (ADR-0370): the subscription that opens after its message was published is the
// one the buffer exists for. The four places a message subscription opens — a catch
// event, a receive task, a boundary event and an event subprocess's trigger — share it,
// so a buffered message reaches each of them the same way.
func openMessageSubscription(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue, sub model.MessageSubscriptionValue) {
	c.AppendMessageSubscriptionEvent(key, model.IntentSubscriptionCreated, sub)
	// One catch per event-based gateway takes a buffered message. The others arm after
	// it in the same run and are cancelled when it completes (ADR-0110); a message one
	// of them took would be spent on a branch that never runs, so they leave theirs
	// waiting.
	gateway := ei.EventGatewayKey
	if gateway != 0 {
		if _, taken := c.p.gatewayRaceTaken[gateway]; taken {
			return
		}
	}
	msgKey, msg, ok, err := c.tx.OldestBufferedMessage(sub.MessageName, sub.CorrelationKey, c.Now())
	if err != nil {
		c.p.fail(err)
		return
	}
	if !ok {
		return
	}
	c.AppendMessageEvent(msgKey, model.IntentMessageConsumed, msg.WithoutPayload())
	// A buffered message has no sending instance to name, as an API publish has none.
	deliverToSubscriptions(c, []subscriptionMatch{{elKey: key, sub: sub}}, sub.MessageName, sub.CorrelationKey, msg.Variables, 0, false)
	if gateway != 0 {
		if c.p.gatewayRaceTaken == nil {
			c.p.gatewayRaceTaken = map[uint64]struct{}{}
		}
		c.p.gatewayRaceTaken[gateway] = struct{}{}
	}
}

// behavior resolves the behavior for a BPMN element type.
func (p *Processor) behavior(bpmnType uint8) bpmnBehavior {
	return p.behaviors[bpmnType]
}

// --- element behaviors ---

// completeAndTakeFlows is the default OnCompleting: emit Completed, then
// activate the targets of every outgoing flow.
func completeAndTakeFlows(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	// A catch event armed by an event-based gateway wins the deferred choice when it fires:
	// before it continues, it cancels every other armed catch in its race group, so only this
	// branch proceeds (ADR-0110). A loser whose Completing was already queued when a sibling
	// cancelled it finds itself gone and drops out (a same-event double-fire). The guard is a
	// no-op for every element not armed by an event gateway (EventGatewayKey == 0).
	if ei.EventGatewayKey != 0 {
		if c.GetElementInstance(key) == nil {
			return
		}
		cancelEventGatewaySiblings(c, ei.ProcessInstanceKey, ei.EventGatewayKey, key)
	}
	cp := c.process(ei.ProcessDefKey)
	// An activity with a conditional or a default outgoing flow decides which flows get
	// a token, and it decides before it completes: one that cannot decide must still be
	// there, holding its token, for an operator to see and resume (activityRouteOrPark).
	// Every other element takes all its flows, as it always has, and pays one flag
	// read for the rule (I1, I5).
	var route []int32
	routed := cp.Node(ei.ElementId).ConditionalOut
	if routed {
		flows, ok := activityRouteOrPark(c, key, ei)
		if !ok {
			return
		}
		route = flows
	}
	c.AppendElementEvent(key, model.IntentCompleted, *ei)
	recordCompensable(c, key, ei)
	if routed {
		// Whether a branch is a fork follows the model, not the decision: an activity
		// with several outgoing flows minted a token per branch before it could route,
		// and one flow taken out of several still does.
		fork := len(cp.Outgoing(ei.ElementId)) > 1
		for _, flowID := range route {
			activateElement(c, ei, flowID, fork)
		}
		return
	}
	if len(cp.Outgoing(ei.ElementId)) == 0 {
		// A node that completes with no outgoing flow is a dead end — the token has left
		// the scope like an implicit end, so check the scope for completion. Today this is
		// only a compensation handler (ADR-0103): an off-flow activity a compensation throw
		// activates, which must let its scope finish once it and its siblings drain. A throw
		// waiting for the handlers it started goes on once the last of them is done.
		if ei.MultiInstance != miInner && cp.Node(ei.ElementId).CompensationHandler {
			releaseCompensationWaiters(c, ei.ProcessInstanceKey, ei.FlowScopeKey)
		}
		completeScope(c, ei.FlowScopeKey)
		return
	}
	takeOutgoingFlows(c, ei)
}

// completeScope finishes a scope whose last child just left. It is called after an
// end event's Completed decrements the scope's active-child counter: if the counter
// reached zero, the scope has drained and its owner completes. The owner is either
// the process-instance root (no element instance for the scope key) or an embedded
// subprocess element instance (ADR-0074). For a subprocess it schedules the
// container's Completing, so the subprocess behavior completes it and takes its
// outgoing flow — which may in turn drain the parent scope. The decision is a pure
// function of state (GetElementInstance / ActiveChildren), so recovery reconstructs
// it identically (I4/I6). A no-op while the scope still has active children.
//
// Nor while a token is still on its way into the scope (TokenEntering). The
// active-child counter drops when an element completes and rises only when its
// successor activates, a batch later, so a branch that ended in between used to find
// the scope empty and complete it — and the successor then ran inside an instance
// that had reported itself done, a job for it left with no instance to collect it
// (#1013). The token that is on its way ends in an end event or a dead end of its own,
// and that calls here again. A liveness guard on activation must not be the fix for
// this: it drops exactly that token (ADR-0284).
func completeScope(c *ProcessingContext, scope uint64) {
	if c.ActiveChildren(scope) != 0 || c.TokenEntering(scope) {
		return
	}
	if ei := c.GetElementInstance(scope); ei != nil {
		// An agent-driven ad-hoc's drained scope is the end of a *round*, not of the
		// container: every tool the agent asked for has run, so it is asked what comes
		// next instead of being completed (ADR-0253). This is the one funnel every drain
		// path goes through, which is why the round boundary lives here rather than in
		// each of them.
		if startNextAgentRound(c, scope, ei) {
			return
		}
		// A sequential ad-hoc's drained scope is the end of one entry activity's turn:
		// the next one starts, if there is one (ADR-0578).
		if startNextAdHocEntry(c, scope, ei) {
			return
		}
		// A subprocess scope: disarm its event-subprocess triggers (they are uncounted, so
		// the scope drained with them still armed), then drive its container to Completing.
		disarmEventSubprocesses(c, ei.ProcessInstanceKey, scope)
		c.AppendElementCommand(scope, model.IntentCompleting, *ei)
		return
	}
	// The process-instance root scope: the instance itself completes. If it is a
	// child of a call activity, its completion resumes the caller (ADR-0076).
	if pi := c.GetProcessInstance(scope); pi != nil {
		disarmEventSubprocesses(c, scope, scope)
		// Finishing before the TTL: retire the instance's expiry timer in the same batch
		// so a completed instance leaves no armed timer behind (ADR-0085).
		cancelExpiryTimer(c, scope, pi.ExpiryDueDate)
		// Finishing schedules the record's own expiry: how long the *history* is kept is
		// the definition's second TTL (ADR-0146), frozen here and carried by the event.
		done := *pi
		done.PurgeDueDate = historyPurgeDue(c, done.ProcessDefKey)
		c.AppendProcessInstanceEvent(scope, model.IntentCompleted, done)
		if pi.ParentElementInstanceKey != 0 {
			resumeCaller(c, scope, pi.ParentElementInstanceKey)
		}
	}
}

// activateElement schedules activation of a fresh element instance on targetId,
// scoped like ei. It is the single "take a flow" primitive the flow-taking
// behaviors share.
func activateElement(c *ProcessingContext, ei *model.ElementInstanceValue, flowID int32, fork bool) {
	targetId := c.process(ei.ProcessDefKey).Flow(flowID).Target
	target := c.process(ei.ProcessDefKey).Node(targetId)
	key := c.NewKey()
	tokenID, parentID := ei.TokenID, uint64(0)
	if tokenID == 0 || fork {
		parentID, tokenID = ei.TokenID, key
		// Taking a flow continues a thread of control even where it mints a new token
		// id — a fork's branches, a join's continuation, a subprocess's exit — so the
		// execution budget carries over. Otherwise a cycle through any of them would
		// reset its own budget every lap (ADR-0272). A parallel
		// join hands over a continuation whose own TokenID is already cleared and
		// whose lineage is in ParentTokenID, so that is where its ancestry is read.
		from := parentID
		if from == 0 {
			from = ei.ParentTokenID
		}
		c.p.inheritTokenSteps(tokenID, from)
	}
	c.AppendElementCommand(key, model.IntentActivating, model.ElementInstanceValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ProcessDefKey:      ei.ProcessDefKey,
		ElementId:          targetId,
		FlowScopeKey:       ei.FlowScopeKey,
		BpmnElementType:    uint8(target.Type),
		MultiInstance:      miRoleOf(target),
		TokenID:            tokenID,
		ParentTokenID:      parentID,
		SourceFlowId:       flowID,
	})
}

// armBoundaryEvents activates a waiting element instance for each boundary event
// attached to the host activity that just activated (ei/hostKey). Each armed
// instance carries AttachedToKey = hostKey so it can later interrupt its host, and
// its own OnActivated arms the timer/subscription it waits on. A no-op for a node
// with no attached boundary events (ADR-0040).
func armBoundaryEvents(c *ProcessingContext, hostKey uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	for _, beID := range cp.BoundaryEvents(ei.ElementId) {
		// A compensation boundary is inert: it is compile-time metadata linking the host
		// to its compensation handler, never an armed waiting instance (ADR-0103). Arming
		// it would create an instance that disarmBoundaryEvents retires exactly when the
		// host completes — the moment compensation becomes available — so skip it.
		if cp.BoundaryEvent(cp.Node(beID).Detail).Kind == compiler.BoundaryCompensation {
			continue
		}
		c.AppendElementCommand(c.NewKey(), model.IntentActivating, model.ElementInstanceValue{
			ProcessInstanceKey: ei.ProcessInstanceKey,
			ProcessDefKey:      ei.ProcessDefKey,
			ElementId:          beID,
			FlowScopeKey:       ei.FlowScopeKey,
			BpmnElementType:    uint8(compiler.TypeBoundaryEvent),
			AttachedToKey:      hostKey,
			SourceFlowId:       -1, // attached to its host, not entered over a flow
		})
	}
}

// disarmBoundaryEvents terminates every still-armed boundary event instance
// attached to hostKey, when the host completes normally. A Terminated event drops
// the instance and decrements the scope's child count; the boundary's timer or
// subscription is left to self-retire (it fires later, finds no element, and does
// nothing) — the same pattern instance cancellation uses.
func disarmBoundaryEvents(c *ProcessingContext, hostKey, procKey uint64) {
	var boundaries []uint64
	c.ForEachElementInstance(procKey, func(elKey uint64) {
		if b := c.GetElementInstance(elKey); b != nil && b.AttachedToKey == hostKey {
			boundaries = append(boundaries, elKey)
		}
	})
	for _, bk := range boundaries {
		if b := c.GetElementInstance(bk); b != nil {
			c.AppendElementEvent(bk, model.IntentTerminated, *b)
		}
	}
}

// scopeContains reports whether elKey lies within the scope rooted at ancestor —
// i.e. ancestor appears on elKey's flow-scope chain. It is how an interrupted
// subprocess finds the inner tokens it must terminate. Bounded by scope-chain
// depth (the same defensive bound variable resolution walks, ADR-0074).
func scopeContains(c *ProcessingContext, ancestor, elKey uint64) bool {
	for cur := c.GetElementInstance(elKey); cur != nil; cur = c.GetElementInstance(cur.FlowScopeKey) {
		if cur.FlowScopeKey == ancestor {
			return true
		}
	}
	return false
}

// terminateChildInstance tears down the child process instance a call-activity
// element started, when that element is terminated (a cancel of the caller, or an
// interrupting boundary event). The child is found by its persisted parent link, so
// this stays a pure function of committed state (I6); terminating it enqueues the
// same Terminating command an API cancel does, which recurses into the child's own
// element instances — and, through this helper, into any call activities the child
// itself is running. A no-op for an element with no live child (a plain activity, or
// a call activity whose child already completed).
func terminateChildInstance(c *ProcessingContext, callElKey uint64, elemType uint8) {
	if elemType != uint8(compiler.TypeCallActivity) {
		return
	}
	children := c.ChildInstancesOf(callElKey)
	for _, ck := range children {
		if pi := c.GetProcessInstance(ck); pi != nil {
			c.AppendProcessInstanceCommand(ck, model.IntentTerminating, *pi)
		}
	}
}

// terminateScope terminates every active element instance inside the scope rooted
// at scopeKey (a subprocess), recursively, cancelling any job each holds. Each
// Terminated event drops the element and decrements its own scope's child counter
// (apply.go). Victims are collected before any termination so the scope-chain walk
// sees an intact tree. A no-op for a plain activity — nothing is scoped under it.
func terminateScope(c *ProcessingContext, procKey, scopeKey uint64) {
	terminateScopeExcept(c, procKey, scopeKey, 0)
}

// terminateScopeExcept is terminateScope but spares one element instance (exceptKey). A cancel
// end event uses it to terminate the transaction's other live tokens while it is itself still
// being processed — so the scope drains to just the compensation handlers it then starts
// (ADR-0108). exceptKey == 0 spares nothing (the plain terminateScope). Completed compensable
// activities are not live instances, so their compensable records are untouched here; they are
// dropped only when the transaction element itself tears down (apply.go).
func terminateScopeExcept(c *ProcessingContext, procKey, scopeKey, exceptKey uint64) {
	terminateScopeSparing(c, procKey, scopeKey, exceptKey, 0)
}

// terminateScopeSparing is terminateScopeExcept sparing a second element instance too:
// a cancel end inside an event subprocess spares itself and the handler run it sits in
// (ADR-0508). A zero key spares nothing.
func terminateScopeSparing(c *ProcessingContext, procKey, scopeKey, exceptKey, alsoExceptKey uint64) {
	var victims []uint64
	c.ForEachElementInstance(procKey, func(elKey uint64) {
		if elKey != exceptKey && (alsoExceptKey == 0 || elKey != alsoExceptKey) && scopeContains(c, scopeKey, elKey) {
			victims = append(victims, elKey)
		}
	})
	for _, k := range victims {
		ei := c.GetElementInstance(k)
		if ei == nil {
			continue
		}
		terminateChildInstance(c, k, ei.BpmnElementType)
		if jobKey, ok := c.JobOfElement(k); ok {
			if job := c.GetJob(jobKey); job != nil {
				c.AppendJobEvent(jobKey, model.IntentJobCanceled, *job)
			}
		}
		c.AppendElementEvent(k, model.IntentTerminated, *ei)
	}
}

// interruptHost terminates the host activity an interrupting boundary event fired
// on: it tears down the host's inner scope (for a subprocess), cancels the host's
// job (if any), terminates the host element instance, and terminates the host's
// other boundary siblings (their timers/subscriptions self-retire). It is
// idempotent — if the host is already gone (it completed, or a sibling boundary
// already interrupted it), it does nothing.
func interruptHost(c *ProcessingContext, hostKey, selfKey uint64) {
	host := c.GetElementInstance(hostKey)
	if host == nil {
		return
	}
	// If the host is a subprocess, its inner tokens must not outlive it: tear down
	// everything inside its scope (recursively) before the host itself. A no-op for
	// a plain activity, which is no one's flow scope (ADR-0074).
	terminateScope(c, host.ProcessInstanceKey, hostKey)
	// If the host is a call activity, its child instance must die with it (ADR-0076).
	terminateChildInstance(c, hostKey, host.BpmnElementType)
	if jobKey, ok := c.JobOfElement(hostKey); ok {
		if job := c.GetJob(jobKey); job != nil {
			c.AppendJobEvent(jobKey, model.IntentJobCanceled, *job)
		}
	}
	c.AppendElementEvent(hostKey, model.IntentTerminated, *host)
	// Terminate the host's other boundary events (not this one — it completes and
	// takes its outgoing flow).
	var siblings []uint64
	c.ForEachElementInstance(host.ProcessInstanceKey, func(elKey uint64) {
		if elKey == selfKey {
			return
		}
		if s := c.GetElementInstance(elKey); s != nil && s.AttachedToKey == hostKey {
			siblings = append(siblings, elKey)
		}
	})
	for _, sk := range siblings {
		if s := c.GetElementInstance(sk); s != nil {
			c.AppendElementEvent(sk, model.IntentTerminated, *s)
		}
	}
}

// takeOutgoingFlows activates a fresh element instance for each outgoing flow's
// target. (Sequence-flow-taken audit events are deferred; the lifecycle events
// are enough to drive and recover state.)
func takeOutgoingFlows(c *ProcessingContext, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	flows := cp.Outgoing(ei.ElementId)
	for _, flowID := range flows {
		activateElement(c, ei, flowID, len(flows) > 1)
	}
}

// inclusiveRouteOrPark decides which outgoing flows an inclusive gateway takes:
// every flow whose FEEL condition holds (an unconditional, non-default flow always
// holds), or the default flow if none do. Unlike the exclusive gateway it may take
// more than one branch, which is why fork is reported separately — the default
// alone is one token continuing, not a fork.
//
// It decides, it does not act: the caller consumes tokens and takes the flows, in
// that order, so a gateway that cannot decide still has its tokens
// (ADR-0273). When it cannot decide it parks the gateway
// with an incident itself and returns ok=false; the caller must then do nothing at
// all.
func inclusiveRouteOrPark(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) (flows []int32, fork, ok bool) {
	flows, fork, why := inclusiveRoute(c, ei)
	if why != "" {
		parkUnroutableGateway(c, key, ei, why)
		return nil, false, false
	}
	return flows, fork, true
}

// inclusiveRoute is the decision of an inclusive split, shared by the inclusive
// gateway and by an activity whose outgoing flows carry conditions (BPMN 2.0.2 clause
// 13.3.1 gives the two the same rule): every flow whose condition holds, every flow
// without a condition, or the default flow if none of them. why is empty when it
// decided; otherwise it says why it could not — noRouteMessage, or the condition
// that failed to evaluate — and the caller parks its element in its own way.
func inclusiveRoute(c *ProcessingContext, ei *model.ElementInstanceValue) (flows []int32, fork bool, why string) {
	cp := c.process(ei.ProcessDefKey)
	// The buffer is processor-owned and reused, so an OR split allocates nothing per
	// decision (I1). Nothing between here and the caller taking the flows routes
	// again, so the alias stays valid.
	taken := c.p.routeBuf[:0]
	defaultFlow := int32(-1)
	for _, flowID := range cp.Outgoing(ei.ElementId) {
		f := cp.Flow(flowID)
		if f.Default {
			defaultFlow = flowID
			continue
		}
		if f.Condition == nil {
			taken = append(taken, flowID)
			continue
		}
		// Over the element's scope chain, matching the exclusive gateway (ADR-0086).
		v, err := f.Condition.Eval(bindInputsChain(c, f.Condition.Inputs(), ei.FlowScopeKey))
		if err != nil {
			c.p.routeBuf = taken
			return nil, false, conditionFailure(cp, flowID, err)
		}
		if expr.IsTrue(v) {
			taken = append(taken, flowID)
		}
	}
	c.p.routeBuf = taken
	if len(taken) > 0 {
		return taken, true, ""
	}
	if defaultFlow >= 0 {
		// The default is one token continuing, not a branch of a fork.
		taken = append(taken, defaultFlow)
		c.p.routeBuf = taken
		return taken, false, ""
	}
	return nil, false, noRouteMessage
}

// activityNoRouteMessage is the incident an operator sees when an activity finished
// and none of its outgoing flows could be taken. Like noRouteMessage it names the
// modeling error, because it is the diagram that has to change.
const activityNoRouteMessage = "the activity finished, but no outgoing sequence flow was taken: no condition held and it has neither a default flow nor a flow without a condition"

// activityRouteOrPark decides which outgoing flows a completing activity takes
// (ADR-0574): the rule of the inclusive split,
// which BPMN 2.0.2 clause 13.3.1 gives an activity whose flows carry conditions, with
// the flows that carry none always taken beside it and the default flow of clause
// 8.4.13 taken when no other is.
//
// It decides, it does not act. When it cannot decide — no flow can be taken, or a
// condition could not be evaluated, which is not the same as false (ADR-0273) — it
// leaves the activity exactly where it is and raises an incident: no Completed event,
// so nothing downstream runs and the scope does not drain around a token that went
// nowhere. The incident carries IncidentNoFlowTaken, because the retry is this
// decision and nothing before it: the activity's work, its output mappings and its
// local scope are done and gone (resumeParkedElement).
func activityRouteOrPark(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) ([]int32, bool) {
	flows, _, why := inclusiveRoute(c, ei)
	if why == "" {
		return flows, true
	}
	if why == noRouteMessage {
		why = activityNoRouteMessage
	}
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		ElementId:          ei.ElementId,
		RaisedAt:           c.Now(),
		Message:            why,
		Reason:             model.IncidentNoFlowTaken,
	})
	return nil, false
}

// builtinProcessInstanceKey is a reserved FEEL identifier that resolves to the
// evaluating instance's own process-instance key, as a string so the full 64-bit
// key survives exactly (a FEEL number is a float and would lose precision on
// large keys). It lets a model correlate a reply back to the requesting instance
// without a hand-authored business key (ADR-0035). A process variable of the same
// name is shadowed by the built-in.
const builtinProcessInstanceKey = "processInstanceKey"

// resolveSchedule returns the concrete schedule to compute a timer from: a fixed
// schedule as-is, or a FEEL schedule (ADR-0055/0056) evaluated against scope and
// reduced to the duration/date/cycle it names. ok is false if a FEEL
// expression can't be evaluated or its result isn't valid for the field. scope is
// the instance whose variables the expression reads; it is 0 for a start-event
// timer, whose FEEL must be constant (the compiler enforces this), so an empty
// scope still resolves it. Variables and the clock are read at command time and
// frozen into the event (invariants I4/I6).
func resolveSchedule(c *ProcessingContext, s compiler.TimerSchedule, scope uint64) (compiler.TimerSchedule, bool) {
	r, err := resolveScheduleErr(c, s, scope)
	return r, err == nil
}

// resolveScheduleErr is resolveSchedule but reports *why* a FEEL schedule could
// not be resolved — an evaluation error, or a result that isn't a usable temporal
// for the field — so a catch/boundary arm can put the reason in an incident's
// message (ADR-0064). A non-FEEL schedule always resolves.
func resolveScheduleErr(c *ProcessingContext, s compiler.TimerSchedule, scope uint64) (compiler.TimerSchedule, error) {
	if !s.IsFeel() {
		return s, nil
	}
	v, err := s.Expr.Eval(bindInputs(c, s.Expr.Inputs(), scope))
	if err != nil {
		return compiler.TimerSchedule{}, err
	}
	// Prefer a first-class FEEL temporal (exact nanoseconds/instant); fall back to
	// the canonical string form for a variable holding an ISO string, or a cycle
	// (ADR-0057).
	r, ok := s.ResolveFeelValue(v)
	if !ok {
		return compiler.TimerSchedule{}, errors.New("result is not a valid " + feelKindName(s.Kind))
	}
	return r, nil
}

// feelKindName names a FEEL schedule's field for an incident message.
func feelKindName(k compiler.TimerScheduleKind) string {
	switch k {
	case compiler.TimerFeelDate:
		return "date"
	case compiler.TimerFeelCycle:
		return "cycle"
	default:
		return "duration"
	}
}

// armOneShotTimer resolves a catch/boundary timer's schedule and appends its
// TimerCreated event. If the schedule is a FEEL expression that can't be
// evaluated, it raises an incident on the element instead of firing the timer
// immediately, so the token parks visibly and an operator can fix the data and
// resolve it (ADR-0064). Either way the element stays Activated; only a created
// timer will ever fire it. The clock and variables are read here (command time)
// and frozen into the event (I4/I6).
func armOneShotTimer(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue, s compiler.TimerSchedule) {
	sched, err := resolveScheduleErr(c, s, ei.ProcessInstanceKey)
	if err != nil {
		raiseTimerScheduleIncident(c, key, ei, err)
		return
	}
	now := c.Now()
	c.AppendTimerEvent(c.NewKey(), model.IntentTimerCreated, model.TimerValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		TargetElementId:    ei.ElementId,
		DueDate:            sched.FirstDue(now),
		Repetitions:        sched.Repetitions,
	})
}

// raiseTimerScheduleIncident raises a job-less incident on a timer-bearing element whose FEEL
// schedule could not be evaluated (ADR-0064/0111): the initial arm (armOneShotTimer) and a
// recurring re-arm (handleTimerTriggered) share it, so a failure at either point parks the
// element visibly with the same operator-resolvable incident (JobKey stays zero — the marker
// that routes resolution back to resumeParkedElement).
func raiseTimerScheduleIncident(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue, err error) {
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		ElementId:          ei.ElementId,
		RaisedAt:           c.Now(),
		Message:            "timer schedule: " + err.Error(),
	})
}

// bindInputs reads the named variables from a scope into a FEEL binding map for
// evaluation. A name absent from the scope is simply left unbound (FEEL null). The
// reserved name processInstanceKey binds to the scope's own key (the built-in
// above); at every call site the scope is the process instance, so it is the
// instance's key.
func bindInputs(c *ProcessingContext, inputs []string, scope uint64) map[string]expr.Value {
	if len(inputs) == 0 {
		return nil
	}
	vars := make(map[string]expr.Value, len(inputs))
	for _, name := range inputs {
		if name == builtinProcessInstanceKey {
			vars[name] = expr.FromStored(expr.KindString, false, strconv.FormatUint(scope, 10))
			continue
		}
		if vv := c.GetVariable(scope, name); vv != nil {
			vars[name] = expr.FromStored(toExprKind(vv.Kind), vv.Bool, vv.Text)
		}
	}
	return vars
}

// bindInputsChain is bindInputs resolving each name up the scope chain from
// startScope (nearest scope wins), rather than from a single scope (ADR-0068). An
// activity with I/O mappings starts its own FEEL evaluation from its
// activity-local scope, so it sees its input-mapped locals shadowing anything
// inherited; without a local scope (no variables at startScope) it degenerates to
// reading the enclosing scope, exactly like bindInputs. The reserved
// processInstanceKey built-in still binds to startScope's key.
func bindInputsChain(c *ProcessingContext, inputs []string, startScope uint64) map[string]expr.Value {
	if len(inputs) == 0 {
		return nil
	}
	vars := make(map[string]expr.Value, len(inputs))
	var piKey uint64
	havePI := false
	for _, name := range inputs {
		if name == builtinProcessInstanceKey {
			// The built-in is the process-instance key, not the (possibly local)
			// start scope; resolve it lazily from the start scope's element instance.
			if !havePI {
				piKey, havePI = c.processInstanceKeyOfScope(startScope), true
			}
			vars[name] = expr.FromStored(expr.KindString, false, strconv.FormatUint(piKey, 10))
			continue
		}
		if vv := c.ResolveVariable(startScope, name); vv != nil {
			vars[name] = expr.FromStored(toExprKind(vv.Kind), vv.Bool, vv.Text)
		}
	}
	return vars
}

// processInstanceKeyOfScope returns the process-instance key that owns a scope: the
// scope's element instance's ProcessInstanceKey for an activity-local scope, or the
// scope itself when it is the process-instance root (which has no element instance).
func (c *ProcessingContext) processInstanceKeyOfScope(scope uint64) uint64 {
	if ei := c.GetElementInstance(scope); ei != nil {
		return ei.ProcessInstanceKey
	}
	return scope
}

// hasIOMappings reports whether an activity node carries any zeebe:ioMapping input
// or output mappings (ADR-0068). It gates the activity-local-scope machinery so the
// common mapping-free activity keeps reading and writing the process scope exactly
// as before — no local writes, no scope-drop scan.
func hasIOMappings(cp *compiler.CompiledProcess, elementId int32) bool {
	n := cp.Node(elementId)
	return n.IOInCount > 0 || n.IOOutCount > 0
}

// ioResultScope returns the scope an activity's result variables are written to: its
// activity-local scope (the element-instance key) when it has output mappings, so
// the mappings can read the raw result before it is dropped; otherwise the
// activity's enclosing (flow) scope — the process instance for a top-level activity,
// or the subprocess for one nested inside it, so an inner result stays local to its
// subprocess rather than leaking to the process root (ADR-0068/0074). For a
// top-level activity FlowScopeKey == ProcessInstanceKey, so this is unchanged there.
func ioResultScope(cp *compiler.CompiledProcess, elementKey uint64, ei *model.ElementInstanceValue) uint64 {
	// A multi-instance iteration's result is its own — inner-scoped, so each iteration's
	// output element reads this iteration's value and it is dropped with the iteration
	// rather than colliding at the shared body scope (ADR-0077). A standard loop's
	// iterations are successive runs of one activity, not independent ones, so their
	// results are *not* inner-scoped: they land on the body like an ordinary activity's
	// (the next iteration and the loop condition read them up the chain) and the body
	// promotes them when the loop ends (ADR-0133). Otherwise the local scope when the
	// node has output mappings, else the enclosing scope (ADR-0068).
	if (ei.MultiInstance == miInner && !standardLoop(cp, ei.ElementId)) || cp.Node(ei.ElementId).IOOutCount > 0 {
		return elementKey
	}
	return ei.FlowScopeKey
}

// applyInputMappings evaluates an activating activity's zeebe:ioMapping inputs and
// writes each into the activity-local scope (keyed by the element-instance key),
// so the activity's own FEEL and its worker see the mapped locals resolving up the
// scope chain (ADR-0068). Each source is evaluated over the chain from the local
// scope, so a later input can read an earlier one and unmapped names resolve to the
// enclosing scope. The value is frozen into a VariableCreated event, so replay
// re-applies it rather than re-evaluating (invariants I4/I6).
func applyInputMappings(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) bool {
	cp := c.process(ei.ProcessDefKey)
	fits := true
	for _, m := range cp.IOInputs(ei.ElementId) {
		if !c.AppendVariableEvent(model.IntentVariableCreated, evalMapping(c, cp, m, key, key)) {
			fits = false
		}
	}
	return fits
}

// evalMapping evaluates one I/O mapping's FEEL source over the scope chain from
// evalScope and returns the variable to write at destScope under the mapping's
// interned target name (ADR-0068). FEEL is null-propagating, so a failed evaluation
// yields null rather than halting the processor — the same rule the inline script
// task and data associations follow.
func evalMapping(c *ProcessingContext, cp *compiler.CompiledProcess, m compiler.IOMapping, evalScope, destScope uint64) model.VariableValue {
	if m.Verbatim {
		return copyMapping(c, cp, m, evalScope, destScope)
	}
	result, err := m.Source.Eval(bindInputsChain(c, m.Source.Inputs(), evalScope))
	if err != nil {
		result = expr.Null
	}
	kind, b, text := expr.Classify(result)
	return model.VariableValue{
		ScopeKey: destScope,
		Name:     cp.Intern(m.Target),
		Kind:     toVarKind(kind),
		Bool:     b,
		Text:     text,
	}
}

// copyMapping hands a personal value out under its own name (ADR-0314, amended): the
// stored record, a sealed envelope the engine holds no key for, is copied unchanged,
// resolved over the same scope chain an evaluated source would read. Evaluating it
// instead would decode the envelope as a FEEL context and encode it again, which
// reorders its members — still openable, but only by accident, and not the identical
// bytes every copy of a sealed value is supposed to carry. A value nobody wrote copies
// as null, as `=name` over a missing variable evaluates.
func copyMapping(c *ProcessingContext, cp *compiler.CompiledProcess, m compiler.IOMapping, evalScope, destScope uint64) model.VariableValue {
	out := model.VariableValue{ScopeKey: destScope, Name: cp.Intern(m.Target), Kind: model.VarNull}
	if vv := c.ResolveVariable(evalScope, out.Name); vv != nil {
		out.Kind, out.Bool, out.Text = vv.Kind, vv.Bool, vv.Text
	}
	return out
}

// applyOutputMappings evaluates a completing activity's zeebe:ioMapping outputs over
// its activity-local scope and promotes each into the parent (flow) scope, so only
// the selected, possibly reshaped values escape the activity (ADR-0068). Sources are
// evaluated here (command processing) and frozen into VariableCreated events, so
// replay re-applies them without re-evaluating (I4/I6). The raw result and input
// locals are removed separately by dropLocalScope.
func applyOutputMappings(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) bool {
	cp := c.process(ei.ProcessDefKey)
	fits := true
	for _, m := range cp.IOOutputs(ei.ElementId) {
		// Evaluate over the local scope chain (key), promote to the parent (flow) scope.
		if !c.AppendVariableEvent(model.IntentVariableCreated, evalMapping(c, cp, m, key, ei.FlowScopeKey)) {
			fits = false
		}
	}
	return fits
}

// dropLocalScope deletes every variable in an activity's local scope when it
// completes, after output mappings have promoted what escapes (ADR-0068). Each
// deletion is a VariableDeleted event so replay reproduces the drop exactly (I6);
// the scope holds only the activity's input-mapped locals and (with output
// mappings) its raw result, so scratch data never accumulates in the instance.
func dropLocalScope(c *ProcessingContext, key uint64) {
	c.VariablesOfScope(key, func(v model.VariableValue) {
		c.AppendVariableEvent(model.IntentVariableDeleted, v)
	})
}

// startEventBehavior: a none start event has no work; it completes at once.
type startEventBehavior struct{}

func (startEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (startEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// passThroughBehavior: an undefined/manual task with no execution semantics. It
// has no work of its own, so it completes on activation and takes its outgoing
// flow — the token flows straight through, exactly like a none event. This makes
// a routing test (e.g. of a gateway) runnable before its tasks are implemented.
type passThroughBehavior struct{}

func (passThroughBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (passThroughBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// serviceTaskBehavior: create a job on activation and wait; complete when the
// job is completed by a worker.
type serviceTaskBehavior struct{}

func (serviceTaskBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.ServiceTask(cp.Node(ei.ElementId).Detail)
	// A service task is the only element whose job type is authored in the model, so
	// it is the only one whose index is interned per process rather than reserved.
	// The job carries the engine-wide index resolved at deploy time, because the
	// activatable index a worker subscribes to is engine-wide (ADR-0007). An
	// unresolved process falls back to the local index, which is what it carried
	// before resolution existed.
	jobType := detail.GlobalJobType()
	jobKey := c.NewKey()
	c.AppendJobEvent(jobKey, model.IntentJobCreated, model.JobValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		JobType:            jobType,
		Retries:            detail.Retries,
	})
	c.NotifyJobAvailable(jobType)
	// Stays Activated: no Completing until a worker completes the job.
}

func (serviceTaskBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// scriptTaskBehavior: on activation, evaluate the task's compiled FEEL
// expression, write the result to its result variable, and complete — the whole
// task runs inside the engine, so the instance advances without an external
// worker. FEEL evaluation happens here (command processing), and its result is
// written into the variable event; on replay applyToState re-applies that stored
// result rather than re-evaluating (invariant I6), so applyToState stays pure.
type scriptTaskBehavior struct{}

func (scriptTaskBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.ScriptTask(cp.Node(ei.ElementId).Detail)

	// Bind the process variables the expression reads (its inputs) resolving up the
	// activity's scope chain, so it sees any input-mapped locals shadowing inherited
	// values (ADR-0068); with no I/O mappings this reads the instance scope exactly
	// as before. Then evaluate.
	result, err := detail.Expr.Eval(bindInputsChain(c, detail.Expr.Inputs(), key))
	if err != nil {
		// Incidents are not modeled yet (Milestone 2); FEEL is null-propagating,
		// so a failed evaluation yields null rather than halting the processor.
		result = expr.Null
	}

	kind, b, text := expr.Classify(result)
	if !c.AppendVariableEvent(model.IntentVariableCreated, model.VariableValue{
		ScopeKey: ioResultScope(cp, key, ei),
		Name:     detail.ResultVar,
		Kind:     toVarKind(kind),
		Bool:     b,
		Text:     text,
	}) {
		// A result past the variable budget was refused with an incident on this task.
		// Completing it would clear that incident with the element and leave a script
		// that looks to have run and produced nothing (ADR-0294). The task stays
		// activated; resolving re-runs it, which re-evaluates the expression.
		return
	}
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (scriptTaskBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// timerCatchEventBehavior: an intermediate timer catch event. On activation it
// creates a timer due after the configured duration and then waits (stays
// Activated). A due timer is fired by TriggerDueTimers, which drives
// handleTimerTriggered → the element completes and takes its outgoing flows.
type timerCatchEventBehavior struct{}

func (timerCatchEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.TimerCatch(cp.Node(ei.ElementId).Detail)
	// A catch schedule is a duration or date (a cycle is rejected at compile time),
	// so it fires once. armOneShotTimer computes the due date here (command
	// processing) and freezes it into the event (I4/I6), or — for an unresolvable
	// FEEL schedule — raises an incident and parks (ADR-0064).
	armOneShotTimer(c, key, ei, detail.Schedule)
	// Stays Activated: no Completing until the timer fires (or the incident resolves).
}

func (timerCatchEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// mockupTaskBehavior: a service task the engine simulates itself (ADR-0120),
// instead of dispatching a job to an external worker. On activation it
// writes the optional FEEL result (the input→output "script", e.g. a simulated REST
// response) and arms a one-shot timer for a random duration, then waits. When the
// timer fires the task completes — unless the fail draw selects failure, in which
// case handleTimerTriggered raises a job-less incident and the element parks
// (resolving it re-arms a fresh attempt). The result is written in OnActivated, not
// OnCompleting: handleElementCompleting runs output mappings and then drops the
// activity-local scope before OnCompleting, so a result written there would be
// discarded and invisible to output mappings.
type mockupTaskBehavior struct{}

func (mockupTaskBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.MockupTask(cp.Node(ei.ElementId).Detail)
	// Evaluate the result expression here (command processing), exactly like a FEEL
	// script task, and freeze the result into the variable event; on replay
	// applyToState re-applies the stored result rather than re-evaluating (I6). The
	// input mappings are already bound in the local scope, so the FEEL sees them.
	if detail.Expr != nil {
		result, err := detail.Expr.Eval(bindInputsChain(c, detail.Expr.Inputs(), key))
		if err != nil {
			// Match the inline script task: FEEL is null-propagating, so a failed
			// evaluation yields null rather than halting the processor.
			result = expr.Null
		}
		kind, b, text := expr.Classify(result)
		c.AppendVariableEvent(model.IntentVariableCreated, model.VariableValue{
			ScopeKey: ioResultScope(cp, key, ei),
			Name:     detail.ResultVar,
			Kind:     toVarKind(kind),
			Bool:     b,
			Text:     text,
		})
	}
	armMockupTimer(c, key, ei)
	// Stays Activated: no Completing until the simulated-duration timer fires.
}

func (mockupTaskBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// mockupDurationSalt and mockupFailSalt make the duration and the failure decision
// independent draws from the same timer key (ADR-0120): mockupHash mixes the key
// with each salt so the two never correlate.
const (
	mockupDurationSalt uint64 = 0x6d6f636b75705f64 // "mockup_d"
	mockupFailSalt     uint64 = 0x6d6f636b75705f66 // "mockup_f"
)

// armMockupTimer arms the one-shot timer that drives a mockup task to completion
// (ADR-0120). It mints a fresh timer key, derives the random duration deterministically
// from that key, and freezes the resulting due date into the TimerCreated event, so
// the duration reproduces on replay without any new nondeterministic source (I6).
// Because the key is fresh on every arm, each re-arm (after a simulated failure is
// resolved) draws an independent duration and failure outcome. Shared by OnActivated
// and resumeParkedElement so the two never diverge.
func armMockupTimer(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.MockupTask(cp.Node(ei.ElementId).Detail)
	tkey := c.NewKey()
	dur := mockupDurationNanos(tkey, detail.MinNanos, detail.MaxNanos)
	c.AppendTimerEvent(tkey, model.IntentTimerCreated, model.TimerValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		TargetElementId:    ei.ElementId,
		DueDate:            c.Now() + dur,
	})
}

// mockupFailureDetail returns the mockup task's detail when ei is a mockup task
// whose duration timer, fired with key tkey, should simulate a failure — else nil.
// It is a pure function of the frozen timer key, so live and replay agree (though it
// runs only live, since handleTimerTriggered is never replayed). A non-mockup element
// never fails here.
func mockupFailureDetail(c *ProcessingContext, ei *model.ElementInstanceValue, tkey uint64) *compiler.MockupTaskDetail {
	cp := c.process(ei.ProcessDefKey)
	node := cp.Node(ei.ElementId)
	if node.Type != compiler.TypeMockupTask {
		return nil
	}
	detail := cp.MockupTask(node.Detail)
	if !mockupShouldFail(tkey, detail.FailPerMillion) {
		return nil
	}
	return detail
}

// mockupFailMessage is the incident message for a simulated failure with no error
// code: the authored message, or a default.
func mockupFailMessage(detail *compiler.MockupTaskDetail) string {
	if detail.FailMessage != "" {
		return detail.FailMessage
	}
	return "mockup task simulated failure"
}

// raiseMockupIncident parks a mockup task with a job-less incident on a simulated
// failure (ADR-0120), mirroring raiseTimerScheduleIncident: JobKey stays zero, the
// marker that routes resolution back through resumeParkedElement — which re-arms a
// fresh attempt.
func raiseMockupIncident(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue, message string) {
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		ElementId:          ei.ElementId,
		RaisedAt:           c.Now(),
		Message:            message,
	})
}

// mockupDurationNanos derives a mockup task's simulated duration, uniformly in
// [minNanos, maxNanos], from the frozen timer key (ADR-0120). span is non-negative
// because the compiler validates maxNanos >= minNanos.
func mockupDurationNanos(tkey uint64, minNanos, maxNanos int64) int64 {
	span := maxNanos - minNanos
	if span <= 0 {
		return minNanos
	}
	off := int64(mockupHash(tkey, mockupDurationSalt) % uint64(span+1))
	return minNanos + off
}

// mockupShouldFail reports whether a mockup task with the given failure probability
// (parts-per-million) fails on the attempt whose timer key is tkey (ADR-0120). The
// endpoints short-circuit so 0 never fails and 1_000_000 always does.
func mockupShouldFail(tkey uint64, failPerMillion int32) bool {
	if failPerMillion <= 0 {
		return false
	}
	if failPerMillion >= 1_000_000 {
		return true
	}
	return mockupHash(tkey, mockupFailSalt)%1_000_000 < uint64(failPerMillion)
}

// mockupHash is a deterministic, self-contained mixer (splitmix64) over a key and a
// salt (ADR-0120). It must stay pure — no math/rand, no seeded hash/maphash — so the
// mockup duration and failure draws it feeds are identical live and on replay.
func mockupHash(seed, salt uint64) uint64 {
	x := seed ^ salt
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

// messageCatchEventBehavior: an intermediate message catch event. On activation
// it evaluates its correlation-key expression over the instance's variables,
// opens a subscription on (message name, key), and waits (stays Activated). A
// later publish or throw that matches correlates the subscription, which drives
// the element to complete and take its outgoing flows (ADR-0020). The key is
// evaluated here (command processing) and frozen into the SubscriptionCreated
// event; applyToState never re-evaluates it (invariant I6).
type messageCatchEventBehavior struct{}

func (messageCatchEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.MessageWait(ei.ElementId)
	var correlationKey string
	if cp.ParallelStart(ei.ElementId) {
		// An event of a Parallel starting gateway waits for a message of the
		// conversation its instance belongs to, and the instance records that
		// conversation's key: the one the message that created it carried. The event's
		// own expression reads the key from its message's payload, which is not here
		// yet, so it is not evaluated over the instance's variables
		// (ADR-0577).
		if pi := c.GetProcessInstance(ei.ProcessInstanceKey); pi != nil {
			correlationKey = pi.CorrelationKey
		}
	} else {
		correlationKey = evalCorrelationKey(c, detail.CorrelationKey, key)
	}
	openMessageSubscription(c, key, ei, model.MessageSubscriptionValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		MessageName:        detail.MessageName,
		CorrelationKey:     correlationKey,
		ProcessDefKey:      ei.ProcessDefKey,
		ElementId:          ei.ElementId,
	})
	// Stays Activated: no Completing until a message correlates.
}

func (messageCatchEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// receiveTaskBehavior: a receive task waits for a correlating message, then continues —
// the message intermediate catch event's semantics in task form (ADR-0102). On activation
// it opens a subscription on the task's (message name, correlation key) and stays Activated;
// a correlating publish or throw drives it to Completing through the same correlateMessage
// path a catch event uses, and it then completes and takes its outgoing flows (running any
// I/O output mappings and data associations, since it is an activity). It reads the
// receive-task detail table rather than the message-catch table; otherwise it is
// messageCatchEventBehavior. An attached boundary event arms and fires unchanged.
type receiveTaskBehavior struct{}

func (receiveTaskBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.ReceiveTask(cp.Node(ei.ElementId).Detail)
	openMessageSubscription(c, key, ei, model.MessageSubscriptionValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		MessageName:        detail.MessageName,
		CorrelationKey:     evalCorrelationKey(c, detail.CorrelationKey, key),
		ProcessDefKey:      ei.ProcessDefKey,
		ElementId:          ei.ElementId,
	})
	// Stays Activated: no Completing until a message correlates.
}

func (receiveTaskBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// messageThrowEventBehavior: an intermediate message throw event. On activation
// it evaluates the referenced message's correlation-key expression over its own
// variables and correlates — waking any instance already waiting on that (name,
// key) — then completes and takes its outgoing flows. Producing and consuming a
// message share one path (correlateMessage), so a throw event and an API publish
// behave identically (ADR-0020).
type messageThrowEventBehavior struct{}

func (messageThrowEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.MessageThrow(cp.Node(ei.ElementId).Detail)
	// The throw carries the throwing instance's variables as the message payload,
	// so a correlated catch — or a message-start instance the throw creates — is
	// seeded with them (ADR-0035). Reading the payload here (command processing)
	// keeps applyToState pure (I4).
	payload := instanceVariables(c, ei.ProcessInstanceKey)
	correlateMessage(c, detail.MessageName, evalCorrelationKey(c, detail.CorrelationKey, key), payload, fromElement(ei))
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (messageThrowEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// messageEndEventBehavior: an end event that publishes a message, then ends the
// instance (ADR-0052). It is the send-and-stop union of a message throw event and
// a none end event: OnActivated correlates exactly like a throw (reusing the
// throw detail table), and OnCompleting ends the instance exactly like a none end
// event rather than taking outgoing flows. Correlating on the command path keeps
// applyToState pure (I4/I6), the same reasoning as the throw event.
type messageEndEventBehavior struct{}

func (messageEndEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.MessageThrow(cp.Node(ei.ElementId).Detail)
	payload := instanceVariables(c, ei.ProcessInstanceKey)
	correlateMessage(c, detail.MessageName, evalCorrelationKey(c, detail.CorrelationKey, key), payload, fromElement(ei))
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (messageEndEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementEvent(key, model.IntentCompleted, *ei) // decrements scope's active children
	completeScope(c, ei.FlowScopeKey)                     // completes the scope owner if it drained
}

// evalCorrelationKey evaluates a compiled correlation-key expression over the
// variables visible from startScope — the waiting or sending element's own instance,
// resolving up its scope chain — and returns its FEEL canonical string form — the value a
// subscription is keyed by and a publish matches against. A nil expression (an
// empty correlationKey) or an evaluation error yields "".
func evalCorrelationKey(c *ProcessingContext, e *expr.Compiled, startScope uint64) string {
	if e == nil {
		return ""
	}
	// Resolved up the scope chain from the element that waits or sends, like every other
	// FEEL expression a model evaluates (ADR-0068). Evaluated on the instance root alone, a
	// key could not see a variable local to the element's subprocess, event-subprocess run
	// or its own input mappings, and two runs of one event subprocess waiting at once
	// subscribed with whichever value the root last held
	// (ADR-0508).
	v, err := e.Eval(bindInputsChain(c, e.Inputs(), startScope))
	if err != nil {
		return ""
	}
	return v.String()
}

// evalStartCorrelationKey evaluates a message-start event's correlation-key
// expression over an incoming message's payload variables — the instance does
// not exist yet, so there is no scope to read from as evalCorrelationKey does.
// A nil expression (no correlation key declared) or an evaluation error yields
// "", so the started instance simply records no key.
func evalStartCorrelationKey(e *expr.Compiled, vars []model.VariableValue) string {
	v, ok := evalOverPayload(e, vars)
	if !ok {
		return ""
	}
	return v.String()
}

// evalOverPayload evaluates a start event's expression over a message's payload, and
// reports false for no expression or one that fails.
func evalOverPayload(e *expr.Compiled, vars []model.VariableValue) (expr.Value, bool) {
	if e == nil {
		return nil, false
	}
	inputs := e.Inputs()
	binding := make(map[string]expr.Value, len(inputs))
	for _, name := range inputs {
		for i := range vars {
			if vars[i].Name == name {
				binding[name] = expr.FromStored(toExprKind(vars[i].Kind), vars[i].Bool, vars[i].Text)
				break
			}
		}
	}
	v, err := e.Eval(binding)
	if err != nil {
		return nil, false
	}
	return v, true
}

// startKeyFor is the correlation key a message start event reads from a payload. For an
// event behind a Parallel starting gateway it is the key of the conversation, and a
// payload that gives the expression no value names none: null is "", where an ordinary
// message start records the null it read as the text "null"
// (ADR-0577).
func startKeyFor(ref *messageStartRef, vars []model.VariableValue) string {
	if !ref.parallel {
		return evalStartCorrelationKey(ref.correlationKey, vars)
	}
	v, ok := evalOverPayload(ref.correlationKey, vars)
	if !ok {
		return ""
	}
	if kind, _, _ := expr.Classify(v); kind == expr.KindNull {
		return ""
	}
	return v.String()
}

// subscriptionMatch is one open message subscription a delivery reaches.
type subscriptionMatch struct {
	elKey uint64
	sub   model.MessageSubscriptionValue
}

// deliverToSubscriptions hands a message to each matched subscription: it retires
// the subscription, records the message flow, writes the payload into the waiting
// instance's scope and commands the waiting element to complete. Shared by the
// name-correlated publish and the directed delivery to one instance, so a message
// arrives the same way whichever of the two sent it. reached is how many of the
// subscriptions still had a waiting element: the others are only cleared.
//
// rearmNow re-arms a non-interrupting event-subprocess trigger in the same step that fires
// it, so a second message for it — published right behind the first — finds a subscription
// waiting instead of the gap until the re-armed trigger subscribes (rearmFiredTrigger). A
// delivery from the message buffer passes false: it runs inside a trigger's own
// subscribing, and re-arming from there would take the next buffered message recursively;
// the buffer keeps those messages, so the ordinary re-arm takes them one by one.
func deliverToSubscriptions(c *ProcessingContext, matches []subscriptionMatch, name, correlationKey string, vars []model.VariableValue, senderPIKey uint64, rearmNow bool) (reached int) {
	// A payload is attributed to the catch event that received it (below); the command
	// driving this may itself be an element's — a throw event publishing the message — so
	// the producer is put back rather than zeroed (ADR-0219).
	prevProducer := c.producer
	for i := range matches {
		m := matches[i]
		c.AppendMessageSubscriptionEvent(m.elKey, model.IntentSubscriptionCorrelated, m.sub)
		// A subscription whose element no longer waits — the losing branch of an
		// event-based gateway, a boundary whose host finished — was left behind to be
		// cleared lazily, and the correlation above is that clearing and nothing more.
		// The message reaches nobody there: it leaves no flow, writes nothing into an
		// instance that may have moved on, and is not counted as delivered, so a
		// message with a time to live that only such a subscription matched is kept
		// (ADR-0370, amendment of 2026-10-23).
		if c.GetElementInstance(m.elKey) == nil {
			continue
		}
		reached++
		// Retain the delivery to the waiting catch event for the collaboration
		// replay (ADR-0038), before the subscription's fields are needed elsewhere.
		c.AppendMessageFlowEvent(model.MessageFlowValue{
			SenderProcessInstanceKey:   senderPIKey,
			ReceiverProcessInstanceKey: m.sub.ProcessInstanceKey,
			ReceiverProcessDefKey:      m.sub.ProcessDefKey,
			ReceiverElementId:          m.sub.ElementId,
			MessageName:                name,
			CorrelationKey:             correlationKey,
		})
		// The payload is what this catch event produced for its instance, so it is
		// attributed to the element that received it and not to whatever published the
		// message.
		c.producer = m.elKey
		fits := writePayload(c, m.elKey, m.sub.ProcessInstanceKey, vars)
		c.producer = prevProducer
		// A payload past the budget was refused with an incident on this catch event.
		// Completing it anyway would clear that incident with the element and let the
		// instance carry on as though the message had been received in full — the
		// subscription is already correlated, so the message will not come again
		// (ADR-0294).
		if ei := c.GetElementInstance(m.elKey); ei != nil && fits {
			c.AppendElementCommand(m.elKey, model.IntentCompleting, *ei)
			if rearmNow {
				rearmFiredTrigger(c, ei)
			}
		}
	}
	return reached
}

// writePayload writes the payload of a message or signal into the instance of the element
// that received it, and reports whether every variable fitted the budget (ADR-0294). A
// receiver with zeebe:ioMapping outputs gets the payload in its own local scope — it is
// that element's result, as a worker's result is a service task's (ioResultScope), and its
// output mappings decide what reaches the instance when it completes. Otherwise each
// variable updates the nearest scope from the receiver's flow scope up that already
// declares it, and a variable no scope declares lands on the root, where every payload
// landed before (ADR-0508). The scopes are decided
// here, on the command path, and frozen into the VariableCreated events, so replay writes
// the same places without deciding again (I4/I6).
//
// A receiver that is an event-subprocess trigger also keeps a copy in its own scope, which
// the run it starts takes over (bindTriggerPayload). The run must read the message that
// started it: through the root alone it read whichever message was delivered last, and two
// messages delivered before the first run activated gave both runs the second one's values.
func writePayload(c *ProcessingContext, receiverKey, piKey uint64, vars []model.VariableValue) bool {
	start, local, trigger := piKey, uint64(0), false
	if r := c.GetElementInstance(receiverKey); r != nil {
		if r.FlowScopeKey != 0 {
			start = r.FlowScopeKey
		}
		trigger = isEventSubTrigger(r)
		if !trigger && c.process(r.ProcessDefKey).Node(r.ElementId).IOOutCount > 0 {
			local = receiverKey
		}
	}
	fits := true
	for j := range vars {
		vv := vars[j]
		if local != 0 {
			vv.ScopeKey = local
		} else {
			vv.ScopeKey = c.propagationScope(start, piKey, vv.Name)
		}
		if !c.AppendVariableEvent(model.IntentVariableCreated, vv) {
			fits = false
		}
		if trigger {
			vv.ScopeKey = receiverKey
			if !c.AppendVariableEvent(model.IntentVariableCreated, vv) {
				fits = false
			}
		}
	}
	return fits
}

// bindTriggerPayload moves the payload a fired event-subprocess trigger kept in its own
// scope (writePayload) into the scope of the handler run it started, so the run — its
// input mappings first — reads the message that started it, shadowing whatever a later
// message wrote to the root. The run drops the copy with the rest of its locals when it
// completes. Collected before writing, as dropLocalScope's iteration must not see its own
// writes.
func bindTriggerPayload(c *ProcessingContext, triggerKey, handlerKey uint64) {
	var vars []model.VariableValue
	c.VariablesOfScope(triggerKey, func(v model.VariableValue) { vars = append(vars, v) })
	for i := range vars {
		moved := vars[i]
		moved.ScopeKey = handlerKey
		c.AppendVariableEvent(model.IntentVariableCreated, moved)
		c.AppendVariableEvent(model.IntentVariableDeleted, vars[i])
	}
}

// correlateMessage delivers a message with the given name and correlation key to
// every open subscription that matches. For each match it emits
// SubscriptionCorrelated (which retires the subscription), writes the message's
// payload variables into that instance's scope, and commands the waiting element
// instance to complete. Matches are collected before any mutation so retiring a
// subscription can't disturb the scan. A message that matches nothing is a no-op here;
// it reports so, and a publish with a time to live then buffers it (ADR-0370).
// delivered is whether a subscription received the message or an instance was started
// from it. from is who sent it: the send is recorded once, after its deliveries, with
// how far it reached (ADR-0472 §1).
func correlateMessage(c *ProcessingContext, name, correlationKey string, vars []model.VariableValue, from sender) (delivered bool) {
	var matches []subscriptionMatch
	c.p.fail(c.tx.CorrelatableSubscriptions(name, correlationKey, func(elKey uint64, v *model.MessageSubscriptionValue) error {
		matches = append(matches, subscriptionMatch{elKey: elKey, sub: *v})
		return nil
	}))
	// The conversations of a Parallel starting gateway this message is already an event
	// of: those whose wait the scan above found, and below those it joins or opens.
	// Read before the delivery, which completes the waiting elements.
	var entered []conversation
	for _, ref := range c.p.messageStarts[name] {
		if ref.parallel {
			entered = conversationsAmong(c, matches, correlationKey)
			break
		}
	}
	reached := deliverToSubscriptions(c, matches, name, correlationKey, vars, from.piKey, true)
	started := 0
	delivered = reached > 0
	// A message also instantiates every deployed process with a matching message
	// start event, seeded with the payload (ADR-0035). Matching is by name; the
	// created instance additionally records the correlation key its start event
	// evaluates over the payload, so operators can see which key it began with
	// (ADR-0020). This runs after the subscription scan so a single message can
	// both correlate a waiting instance and start new ones, all recovered from the
	// events the created instances emit.
	for _, ref := range c.p.messageStarts[name] {
		if ref.parallel {
			// An event behind a Parallel starting gateway is one message of a
			// conversation, and the key is what tells one conversation from another
			// (ADR-0577). A message whose payload gives the key
			// no value belongs to none that could be found again, so it starts nothing.
			startKey := startKeyFor(&ref, vars)
			if startKey == "" {
				continue
			}
			conv := conversation{process: c.process(ref.defKey).ProcessId(), key: startKey}
			// One message is one event: where it has reached a wait of this
			// conversation, or opened it through another event of the same name, it is
			// spent.
			if conv.in(entered) {
				continue
			}
			// The conversation may have its instance, in this version of the process or
			// in an earlier one, and this message is then part of it. The subscriptions
			// above were found by the key the publisher named; the instance waits under
			// the key its first message carried, which is the one this event reads from
			// the payload. Where the two differ — a publish that names no key, as one to
			// a message start may — the wait is looked up by the payload's. That is a
			// delivery and not a start, so a deactivated definition does not stand in
			// its way.
			if startKey != correlationKey {
				if n := deliverToConversation(c, conv, name, correlationKey, vars, from.piKey); n > 0 {
					reached += n
					delivered = true
					entered = append(entered, conv)
					continue
				}
			}
			if !c.p.ProcessActive(ref.defKey) {
				continue
			}
			live, err := c.conversationLive(ref.defKey, startKey)
			if err != nil {
				c.p.fail(err)
				return delivered
			}
			if live {
				continue // the event has already occurred in this conversation
			}
			// Created in this batch, with its waits: see activateParallelStart.
			entered = append(entered, conv)
			prev := c.producer
			c.producer = 0 // the payload is the instance's start variables, written by no element
			activateInstance(c, c.NewKey(), instanceSeed{
				Instance:      model.ProcessInstanceValue{ProcessDefKey: ref.defKey, CorrelationKey: startKey},
				Vars:          vars,
				StartElements: []int32{ref.elementId},
			})
			c.producer = prev
		} else {
			// A deactivated definition does not start on a correlating message
			// (ADR-0119): skip it entirely, so no instance and no message-flow record
			// are created for it.
			if !c.p.ProcessActive(ref.defKey) {
				continue
			}
			startKey := evalStartCorrelationKey(ref.correlationKey, vars)
			// A singleton message start (ADR-0094) instantiates only if no instance of
			// this definition is already live for this correlation key. An empty key
			// identifies no entity, so it is never singleton (it always starts).
			if ref.singletonStart && startKey != "" {
				taken, err := c.singletonStartTaken(ref.defKey, startKey)
				if err != nil {
					c.p.fail(err)
					return delivered
				}
				if taken {
					continue // a live instance for this key already exists (or is being started this batch)
				}
			}
			c.AppendCreateInstanceCommand(ref.defKey, vars, startKey, ref.elementId)
		}
		delivered = true
		started++
		// Retain the delivery into the message-start event too, so the replay shows
		// the message that opened the receiving pool. The receiver instance does not
		// exist yet (the create is a followup), so its key is left 0 (ADR-0038).
		c.AppendMessageFlowEvent(model.MessageFlowValue{
			SenderProcessInstanceKey: from.piKey,
			ReceiverProcessDefKey:    ref.defKey,
			ReceiverElementId:        ref.elementId,
			MessageName:              name,
			CorrelationKey:           correlationKey,
		})
	}
	c.appendDispatch(model.DispatchMessage, from, name, correlationKey, reached, started)
	return delivered
}

// conversation names one run of a Parallel starting gateway's group of events: the
// process, by its BPMN id and so across its versions, and the key the first message
// carried (ADR-0577).
type conversation struct {
	process string
	key     string
}

func (v conversation) in(list []conversation) bool {
	for _, o := range list {
		if o == v {
			return true
		}
	}
	return false
}

// conversationOfWait reports the conversation an element instance waits in, if it is a
// live wait at an event behind a Parallel starting gateway. The waiting element says
// whose wait it is, not the subscription: a migration rebinds the element instance to
// the version it moved to and leaves the subscription's label as it was written.
func conversationOfWait(c *ProcessingContext, elKey uint64, key string) (conversation, bool) {
	ei := c.GetElementInstance(elKey)
	if ei == nil {
		return conversation{}, false
	}
	cp := c.process(ei.ProcessDefKey)
	if cp == nil || !cp.ParallelStart(ei.ElementId) {
		return conversation{}, false
	}
	return conversation{process: cp.ProcessId(), key: key}, true
}

// conversationsAmong lists the conversations whose waits are among matches, the
// subscriptions found under key.
func conversationsAmong(c *ProcessingContext, matches []subscriptionMatch, key string) []conversation {
	var list []conversation
	for _, m := range matches {
		if conv, ok := conversationOfWait(c, m.elKey, key); ok && !conv.in(list) {
			list = append(list, conv)
		}
	}
	return list
}

// deliverToConversation delivers a message to the instance of a Parallel starting
// gateway's conversation that waits for it, found by the key the event reads from the
// payload rather than by the one the publisher named
// (ADR-0577). The instance may be of any version of the
// process: a conversation that began before a redeployment goes on in the version it
// began in. It reports how many waits it reached: none when the event has already
// occurred in that conversation, or when there is none.
func deliverToConversation(c *ProcessingContext, conv conversation, name, publishedKey string, vars []model.VariableValue, senderPIKey uint64) int {
	var matches []subscriptionMatch
	c.p.fail(c.tx.CorrelatableSubscriptions(name, conv.key, func(elKey uint64, v *model.MessageSubscriptionValue) error {
		matches = append(matches, subscriptionMatch{elKey: elKey, sub: *v})
		return nil
	}))
	kept := matches[:0]
	for _, m := range matches {
		if at, ok := conversationOfWait(c, m.elKey, conv.key); ok && at == conv {
			kept = append(kept, m)
		}
	}
	return deliverToSubscriptions(c, kept, name, publishedKey, vars, senderPIKey, true)
}

// startKeyTaken is the singleton check of a keyed message start: for an event behind a
// Parallel starting gateway across the versions of its process, otherwise for the
// definition (ADR-0094).
func (c *ProcessingContext) startKeyTaken(ref *messageStartRef, key string) (bool, error) {
	if ref.parallel {
		return c.conversationLive(ref.defKey, key)
	}
	return c.singletonStartTaken(ref.defKey, key)
}

// conversationLive reports whether a conversation of defKey's process is live under
// key — in this version, which also takes the key for the rest of the batch
// (singletonStartTaken), or in another version of the process, where an instance that
// began before a redeployment may still run. The count per version is the durable one
// of ADR-0094; an instance created earlier in this batch is in it already, because a
// Parallel start creates its instance in the batch.
func (c *ProcessingContext) conversationLive(defKey uint64, key string) (bool, error) {
	pid := c.process(defKey).ProcessId()
	for other, cp := range c.p.processes {
		if other == defKey || cp.ProcessId() != pid {
			continue
		}
		n, err := c.tx.ActiveStartKeyCount(other, key)
		if err != nil {
			return false, err
		}
		if n > 0 {
			return true, nil
		}
	}
	return c.singletonStartTaken(defKey, key)
}

// signalCatchEventBehavior: an intermediate signal catch event. On activation it
// opens a name-only signal subscription and waits (stays Activated). A later
// signal broadcast of the same name fires the subscription, driving the element
// to complete and take its outgoing flows — the message-catch shape (ADR-0020)
// minus the correlation key (ADR-0088).
type signalCatchEventBehavior struct{}

func (signalCatchEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.SignalCatch(cp.Node(ei.ElementId).Detail)
	c.AppendSignalSubscriptionEvent(key, model.IntentSubscriptionCreated, model.SignalSubscriptionValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		SignalName:         detail.SignalName,
		ProcessDefKey:      ei.ProcessDefKey,
		ElementId:          ei.ElementId,
	})
	// Stays Activated: no Completing until a signal broadcasts.
}

func (signalCatchEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// signalThrowEventBehavior: an intermediate signal throw event. On activation it
// broadcasts the signal to every waiting catch of the same name — across all
// instances — then completes and takes its outgoing flows. The throw carries the
// throwing instance's variables as the broadcast payload, so every catch it fires
// is seeded with them (ADR-0088), mirroring messageThrowEventBehavior. Reading the
// payload here (command processing) keeps applyToState pure (I4).
type signalThrowEventBehavior struct{}

func (signalThrowEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.SignalThrow(cp.Node(ei.ElementId).Detail)
	payload := instanceVariables(c, ei.ProcessInstanceKey)
	broadcastSignal(c, detail.SignalName, payload, fromElement(ei))
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (signalThrowEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// signalEndEventBehavior: an end event that broadcasts a signal, then ends the
// instance (ADR-0088). It is the send-and-stop union of a signal throw event and
// a none end event: OnActivated broadcasts exactly like a throw (reusing the
// throw detail table), and OnCompleting ends the instance exactly like a none end
// event rather than taking outgoing flows. Broadcasting on the command path keeps
// applyToState pure (I4/I6), the same reasoning as the throw event — and mirrors
// messageEndEventBehavior.
type signalEndEventBehavior struct{}

func (signalEndEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.SignalThrow(cp.Node(ei.ElementId).Detail)
	payload := instanceVariables(c, ei.ProcessInstanceKey)
	broadcastSignal(c, detail.SignalName, payload, fromElement(ei))
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (signalEndEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementEvent(key, model.IntentCompleted, *ei) // decrements scope's active children
	completeScope(c, ei.FlowScopeKey)                     // completes the scope owner if it drained
}

// broadcastSignal delivers a signal with the given name to every open signal
// subscription — a 1:n broadcast, across all instances, matching by name alone
// (a signal has no correlation key). For each match it emits SubscriptionCorrelated
// (which retires the subscription — a catch fires once), writes the broadcast
// payload into that instance's scope, and commands the waiting element to
// complete. Matches are collected before any mutation so retiring one can't
// disturb the scan. A signal that matches nothing is a no-op — a broadcast is
// fire-and-forget, with no buffering (ADR-0088). It mirrors correlateMessage,
// and — like a correlating message — also instantiates every deployed process
// with a matching signal start event (ADR-0088).
//
// from is the throwing element. Every correlation names it, a correlation that only
// clears a subscription whose element no longer waits says so, each start the
// broadcast causes is recorded, and the broadcast itself is recorded last, with how
// far it reached (ADR-0472 §1, §2).
func broadcastSignal(c *ProcessingContext, name string, vars []model.VariableValue, from sender) {
	type match struct {
		elKey uint64
		sub   model.SignalSubscriptionValue
	}
	var matches []match
	c.p.fail(c.tx.SubscribedSignals(name, func(elKey uint64, v *model.SignalSubscriptionValue) error {
		matches = append(matches, match{elKey: elKey, sub: *v})
		return nil
	}))
	reached, started := 0, 0
	prevProducer := c.producer
	for i := range matches {
		m := matches[i]
		m.sub.SenderProcessInstanceKey = from.piKey
		m.sub.Stale = c.GetElementInstance(m.elKey) == nil
		c.AppendSignalSubscriptionEvent(m.elKey, model.IntentSubscriptionCorrelated, m.sub)
		// As for a message (deliverToSubscriptions): a subscription whose element no
		// longer waits is only cleared, and the broadcast writes nothing into an
		// instance it did not reach.
		if m.sub.Stale {
			continue
		}
		reached++
		// As in correlateMessage: the broadcast payload is the catch event's own
		// production, not the broadcaster's, and the producer of the command that got
		// here is put back afterwards (ADR-0219).
		c.producer = m.elKey
		fits := writePayload(c, m.elKey, m.sub.ProcessInstanceKey, vars)
		c.producer = prevProducer
		// A payload past the budget was refused with an incident on this catch event.
		// Completing it anyway would clear that incident with the element and let the
		// instance carry on as though the signal had been received in full — and a
		// broadcast is not replayed for a subscriber that missed it
		// (ADR-0294).
		if ei := c.GetElementInstance(m.elKey); ei != nil && fits {
			c.AppendElementCommand(m.elKey, model.IntentCompleting, *ei)
			rearmFiredTrigger(c, ei)
		}
	}
	// A broadcast also instantiates every deployed process with a matching signal
	// start event, seeded with the payload (ADR-0088), mirroring message-start
	// instantiation. A signal carries no correlation key, so the created instance
	// records none. This runs after the subscription scan so one broadcast can both
	// fire waiting catches and start fresh instances, all recovered from the events
	// the created instances emit.
	for _, ref := range c.p.signalStarts[name] {
		// A deactivated definition does not start on a broadcast signal (ADR-0119).
		if !c.p.ProcessActive(ref.defKey) {
			continue
		}
		c.AppendCreateInstanceCommand(ref.defKey, vars, "", ref.elementId)
		started++
		// The instance does not exist yet (the create is a followup), so the start is
		// recorded by its definition and start element, as a message start's flow is.
		c.AppendSignalSubscriptionEvent(0, model.IntentSignalStarted, model.SignalSubscriptionValue{
			SignalName: name, ProcessDefKey: ref.defKey, ElementId: ref.elementId,
			SenderProcessInstanceKey: from.piKey,
		})
	}
	c.appendDispatch(model.DispatchSignal, from, name, "", reached, started)
}

// errorEndEventBehavior: an end event that throws a BPMN error (ADR-0089). Unlike a none
// end event it does not complete its scope; instead OnCompleting calls propagateError,
// which routes the error up the live scope chain to the nearest matching error boundary —
// aborting the scope below the catch and taking the boundary's recovery flow — or raises
// an incident if nothing catches it. Throwing on the command path keeps applyToState pure
// (I4/I6). OnActivated hops to Completing exactly like a none end.
type errorEndEventBehavior struct{}

func (errorEndEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (errorEndEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	code := cp.ErrorEnd(cp.Node(ei.ElementId).Detail).ErrorCode
	// The error end does NOT emit Completed: propagation tears its scope down, and the
	// throwing element instance is terminated by interruptHost's terminateScope (or, when
	// unhandled, parked under the incident). Emitting Completed here would double-count.
	propagateError(c, key, code)
}

// propagateError routes a thrown error up the live scope chain to the nearest matching
// error handler (ADR-0089). Starting from the throwing element, it walks up FlowScopeKey;
// at each enclosing scope it checks that scope's armed error event subprocesses and, for an
// activity scope, its armed error boundaries for a code match (equal code, or a code-less
// catch-all) and drives the first match to Completing — an error catch is always
// interrupting, so a boundary's interruptHost tears the activity down and it takes its
// recovery flow, while an event-subprocess trigger terminateScopes its scope and runs its
// handler. When the instance root is reached uncaught, the error crosses process boundaries:
// if the instance is a call-activity child, the child is terminated (the error aborts it)
// and propagation continues from the caller's call-activity element in the parent instance
// (ADR-0076); a top-level instance instead raises an incident on the throwing element and
// parks (ADR-0061). It reads only committed state and the compiled codes — a pure function
// of committed state (I6) — and runs only on the command path (a throw is a command), never
// on replay. Bounded by maxScopeDepth (both the scope-chain walk and the caller-hop count).
func propagateError(c *ProcessingContext, fromKey uint64, code string) {
	for hop := 0; hop <= maxScopeDepth; hop++ {
		ei := c.GetElementInstance(fromKey)
		if ei == nil {
			return // the throwing/caller element vanished (already torn down): nothing to do
		}
		if errorCaughtInInstance(c, ei.ProcessInstanceKey, fromKey, code) {
			return
		}
		// Uncaught in this instance. A call-activity child's error propagates to its caller:
		// terminate the child (the error aborts it), then continue from the caller's element.
		pi := c.GetProcessInstance(ei.ProcessInstanceKey)
		if pi != nil && pi.ParentElementInstanceKey != 0 {
			c.AppendProcessInstanceCommand(ei.ProcessInstanceKey, model.IntentTerminating, *pi)
			fromKey = pi.ParentElementInstanceKey
			continue
		}
		raiseErrorIncident(c, fromKey, code)
		return
	}
}

// errorCaughtInInstance fires the nearest matching error catch in one instance
// (errorCatchInInstance) and reports whether one fired (ADR-0089).
func errorCaughtInInstance(c *ProcessingContext, piKey, fromKey uint64, code string) bool {
	return fireErrorCatch(c, errorCatchInInstance(c, piKey, fromKey, code))
}

// errorCatchInInstance walks the scope chain of one instance from fromKey up to its root
// and returns the nearest matching error catch — an event subprocess before a boundary at
// each scope, the root's event subprocesses last — or 0 when nothing in the instance
// catches the code (ADR-0089). It only looks: firing is errorCaughtInInstance's, so a
// caller can ask where an error would go before anything is torn down.
func errorCatchInInstance(c *ProcessingContext, piKey, fromKey uint64, code string) uint64 {
	for depth, scope := 0, fromKey; depth <= maxScopeDepth; depth++ {
		ei := c.GetElementInstance(scope)
		if ei == nil {
			break // walked past the process root: no enclosing element scope left
		}
		// An error event subprocess declared in this scope catches errors thrown within it,
		// nearer than a boundary on the scope's activity (which catches the error leaving it).
		if k := findErrorEventSub(c, piKey, scope, code); liveCatch(c, k) {
			return k
		}
		if k := findErrorBoundary(c, piKey, scope, code); liveCatch(c, k) {
			return k
		}
		scope = ei.FlowScopeKey
	}
	// The process root's own error event subprocesses are keyed by the instance scope, which
	// is not an element instance — so they are checked here, after the element-scope walk.
	if k := findErrorEventSub(c, piKey, piKey, code); liveCatch(c, k) {
		return k
	}
	return 0
}

// liveCatch reports whether a found catch key names an element instance that is still
// there. A zero or vanished key is not a catch.
func liveCatch(c *ProcessingContext, catchKey uint64) bool {
	return catchKey != 0 && c.GetElementInstance(catchKey) != nil
}

// errorUncaughtAtRoot reports whether an error thrown from element elKey (ei) has nowhere
// to go: no catch in its own instance, and no caller for it to leave to, because the
// instance is not a call activity's child (ADR-0076). It is propagateError's terminal
// case, asked before anything is torn down.
func errorUncaughtAtRoot(c *ProcessingContext, elKey uint64, ei *model.ElementInstanceValue, code string) bool {
	if errorCatchInInstance(c, ei.ProcessInstanceKey, elKey, code) != 0 {
		return false
	}
	pi := c.GetProcessInstance(ei.ProcessInstanceKey)
	return pi == nil || pi.ParentElementInstanceKey == 0
}

// fireErrorCatch drives a found error catch (a boundary or event-subprocess trigger element)
// to Completing and reports whether it fired. A zero or vanished key is not a catch.
func fireErrorCatch(c *ProcessingContext, catchKey uint64) bool {
	if catchKey == 0 {
		return false
	}
	catch := c.GetElementInstance(catchKey)
	if catch == nil {
		return false
	}
	c.AppendElementCommand(catchKey, model.IntentCompleting, *catch)
	return true
}

// findErrorBoundary returns the element-instance key of an armed error boundary attached to
// hostKey whose code catches the thrown code (equal, or a code-less catch-all), or 0 if the
// host has none (ADR-0089). It scans the instance's element instances for a boundary whose
// AttachedToKey is hostKey — the same lookup interruptHost/disarmBoundaryEvents use.
func findErrorBoundary(c *ProcessingContext, piKey, hostKey uint64, code string) uint64 {
	var found uint64
	c.ForEachElementInstance(piKey, func(elKey uint64) {
		if found != 0 {
			return
		}
		b := c.GetElementInstance(elKey)
		if b == nil || b.AttachedToKey != hostKey || b.BpmnElementType != uint8(compiler.TypeBoundaryEvent) {
			return
		}
		cp := c.process(b.ProcessDefKey)
		d := cp.BoundaryEvent(cp.Node(b.ElementId).Detail)
		if d.Kind == compiler.BoundaryError && errorCodeMatches(d.ErrorCode, code) {
			found = elKey
		}
	})
	return found
}

// findErrorEventSub returns the element-instance key of an armed error event-subprocess
// trigger in the scope scopeKey whose code catches the thrown code (equal, or a code-less
// catch-all), or 0 if the scope hosts none (ADR-0089, reusing ADR-0082). A trigger is a
// TypeEventSubProcessStart element scoped by scopeKey; driving it to Completing runs its
// handler (always interrupting for an error).
func findErrorEventSub(c *ProcessingContext, piKey, scopeKey uint64, code string) uint64 {
	var found uint64
	c.ForEachScopeTrigger(scopeKey, func(elKey uint64) {
		if found != 0 {
			return
		}
		if t := c.GetElementInstance(elKey); isScopeTrigger(t, piKey, scopeKey) {
			cp := c.process(t.ProcessDefKey)
			d := cp.EventSubProcess(cp.Node(t.ElementId).EventSub)
			if d.Kind == compiler.BoundaryError && errorCodeMatches(d.ErrorCode, code) {
				found = elKey
			}
		}
	})
	return found
}

// errorCodeMatches reports whether a catch with catchCode catches a thrown code: an equal
// code, or a code-less catch-all (ADR-0089) — the runtime twin of the compiler's
// same-named check.
func errorCodeMatches(catchCode, code string) bool {
	return catchCode == "" || catchCode == code
}

// raiseErrorIncident records an incident on a throwing element whose error no enclosing
// handler caught, and parks (ADR-0089/ADR-0061). A vanished element is a harmless no-op.
func raiseErrorIncident(c *ProcessingContext, elKey uint64, code string) {
	ei := c.GetElementInstance(elKey)
	if ei == nil {
		return
	}
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: elKey,
		ElementId:          ei.ElementId,
		RaisedAt:           c.Now(),
		Message:            unhandledErrorMessage(code),
		Reason:             model.IncidentUnhandledError,
	})
}

// unhandledErrorMessage is an uncaught error's incident message, naming its code.
func unhandledErrorMessage(code string) string {
	if code == "" {
		return "unhandled error"
	}
	return "unhandled error '" + code + "'"
}

// --- Escalation (ADR-0125) ---

// escalationThrowEventBehavior: an intermediate throw event that raises an escalation
// (ADR-0125). OnActivated raises it up the scope chain via propagateEscalation, then — unlike
// a compensation/message throw that always continues — continues on its outgoing flow only if
// the throw was NOT caught by an interrupting handler (which would have torn this token down;
// continuing would double-count). A non-interrupting or uncaught escalation leaves the token
// alive, so it flows on. Running on the command path keeps applyToState pure (I4/I6).
type escalationThrowEventBehavior struct{}

func (escalationThrowEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	code := cp.Escalation(cp.Node(ei.ElementId).Detail).EscalationCode
	if propagateEscalation(c, key, code) {
		// An interrupting catch fired: this token is inside the scope being torn down, so it
		// must not take its outgoing flow (the interrupt handles teardown). Do nothing.
		return
	}
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (escalationThrowEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// escalationEndEventBehavior: an end event that raises an escalation, then ends its path
// (ADR-0125). OnActivated hops to Completing like a none end; OnCompleting raises the
// escalation and then — unless an interrupting catch tore this token down — ends its path
// exactly like a none end (emit Completed, maybe complete the scope). This is the escalation
// twin of errorEndEventBehavior, except an error end never completes (its catch always
// interrupts) whereas an escalation end usually does (its catch may be non-interrupting, or
// the escalation may go uncaught — both benign).
type escalationEndEventBehavior struct{}

func (escalationEndEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (escalationEndEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	code := cp.Escalation(cp.Node(ei.ElementId).Detail).EscalationCode
	if propagateEscalation(c, key, code) {
		// An interrupting catch fired: interruptHost's terminateScope tears this end event down,
		// so emitting Completed here would double-count. Leave the teardown to the interrupt.
		return
	}
	// Non-interrupting or uncaught: end the path like a none end event.
	c.AppendElementEvent(key, model.IntentCompleted, *ei) // decrements scope's active children
	completeScope(c, ei.FlowScopeKey)                     // completes the scope owner if it drained
}

// propagateEscalation routes a raised escalation up the live scope chain to the nearest
// matching escalation handler (ADR-0125) — the non-interrupting, benign-when-uncaught sibling
// of propagateError. Starting from the raising element it walks up FlowScopeKey; at each
// enclosing scope it checks that scope's armed escalation event subprocesses and, for an
// activity scope, its armed escalation boundaries for a code match (equal, or a code-less
// catch-all), driving the first match to Completing. It differs from propagateError in two
// ways: (1) a matching catch may be non-interrupting — its boundary/event-sub OnCompleting
// honors d.Interrupting, running the handler alongside the still-running scope; and (2) an
// escalation that reaches a top-level root uncaught is BENIGN — no incident (an escalation is
// a notification, not a failure). A call-activity child's uncaught escalation continues from
// the caller's element (ADR-0076) without aborting the child. It returns whether it fired an
// INTERRUPTING catch: true means the raising scope will be torn down, so the caller must not
// also complete its own path; false means the raising token survives and flows on/ends
// normally. Pure function of committed state (I6); command path only, never replay. Bounded by
// maxScopeDepth (both the scope walk and the caller-hop count).
func propagateEscalation(c *ProcessingContext, fromKey uint64, code string) (interrupted bool) {
	for hop := 0; hop <= maxScopeDepth; hop++ {
		ei := c.GetElementInstance(fromKey)
		if ei == nil {
			return false // the raising/caller element vanished (already torn down): nothing to do
		}
		if caught, interrupting := escalationCaughtInInstance(c, ei.ProcessInstanceKey, fromKey, code); caught {
			return interrupting
		}
		// Uncaught in this instance. Unlike an error, a call-activity child's escalation does
		// NOT abort the child — it is benign: continue from the caller's element to look for a
		// handler there (an interrupting boundary on the call activity, if it catches, tears the
		// child down; otherwise both run on).
		pi := c.GetProcessInstance(ei.ProcessInstanceKey)
		if pi != nil && pi.ParentElementInstanceKey != 0 {
			fromKey = pi.ParentElementInstanceKey
			continue
		}
		return false // uncaught at a top-level root: benign, no incident
	}
	return false
}

// escalationCaughtInInstance walks the scope chain of one instance from fromKey up to its
// root, firing the nearest matching escalation catch (an event subprocess before a boundary at
// each scope; the root's event subprocesses last), and reports whether one fired and, if so,
// whether it was interrupting (ADR-0125). Mirrors errorCaughtInInstance.
func escalationCaughtInInstance(c *ProcessingContext, piKey, fromKey uint64, code string) (caught, interrupting bool) {
	for depth, scope := 0, fromKey; depth <= maxScopeDepth; depth++ {
		ei := c.GetElementInstance(scope)
		if ei == nil {
			break // walked past the process root: no enclosing element scope left
		}
		if k := findEscalationEventSub(c, piKey, scope, code); k != 0 {
			return true, fireEscalationCatch(c, k)
		}
		if k := findEscalationBoundary(c, piKey, scope, code); k != 0 {
			return true, fireEscalationCatch(c, k)
		}
		scope = ei.FlowScopeKey
	}
	// The process root's own escalation event subprocesses are keyed by the instance scope,
	// which is not an element instance — so they are checked here, after the element-scope walk.
	if k := findEscalationEventSub(c, piKey, piKey, code); k != 0 {
		return true, fireEscalationCatch(c, k)
	}
	return false, false
}

// fireEscalationCatch drives a found escalation catch (a boundary or event-subprocess trigger)
// to Completing and returns whether that catch is interrupting — read from the compiled detail,
// the same flag its OnCompleting path acts on (ADR-0125). A vanished catch is treated as
// non-interrupting (nothing tears the raiser down).
func fireEscalationCatch(c *ProcessingContext, catchKey uint64) bool {
	catch := c.GetElementInstance(catchKey)
	if catch == nil {
		return false
	}
	interrupting := catchInterrupting(c, catch)
	c.AppendElementCommand(catchKey, model.IntentCompleting, *catch)
	return interrupting
}

// catchInterrupting reports whether an escalation catch element (a boundary or an
// event-subprocess trigger) is interrupting, reading its compiled detail (ADR-0125). It
// switches on the element *instance's* BpmnElementType, not the compiled node's Type: an
// event-sub trigger instance is a TypeEventSubProcessStart whose ElementId points at the
// handler container node (a TypeSubProcess) carrying the EventSub detail.
func catchInterrupting(c *ProcessingContext, catch *model.ElementInstanceValue) bool {
	cp := c.process(catch.ProcessDefKey)
	node := cp.Node(catch.ElementId)
	switch compiler.BpmnType(catch.BpmnElementType) {
	case compiler.TypeBoundaryEvent:
		return cp.BoundaryEvent(node.Detail).Interrupting
	case compiler.TypeEventSubProcessStart:
		return cp.EventSubProcess(node.EventSub).Interrupting
	}
	return true
}

// findEscalationBoundary returns the element-instance key of an armed escalation boundary
// attached to hostKey whose code catches the raised code (equal, or a code-less catch-all), or
// 0 if the host has none (ADR-0125). Mirrors findErrorBoundary but matches BoundaryEscalation.
func findEscalationBoundary(c *ProcessingContext, piKey, hostKey uint64, code string) uint64 {
	var found uint64
	c.ForEachElementInstance(piKey, func(elKey uint64) {
		if found != 0 {
			return
		}
		b := c.GetElementInstance(elKey)
		if b == nil || b.AttachedToKey != hostKey || b.BpmnElementType != uint8(compiler.TypeBoundaryEvent) {
			return
		}
		cp := c.process(b.ProcessDefKey)
		d := cp.BoundaryEvent(cp.Node(b.ElementId).Detail)
		if d.Kind == compiler.BoundaryEscalation && errorCodeMatches(d.EscalationCode, code) {
			found = elKey
		}
	})
	return found
}

// findEscalationEventSub returns the element-instance key of an armed escalation
// event-subprocess trigger in scope scopeKey whose code catches the raised code, or 0 if the
// scope hosts none (ADR-0125, reusing ADR-0082). Mirrors findErrorEventSub but matches
// BoundaryEscalation; driving the trigger to Completing runs its handler, interrupting or not
// per its compiled Interrupting flag.
func findEscalationEventSub(c *ProcessingContext, piKey, scopeKey uint64, code string) uint64 {
	var found uint64
	c.ForEachScopeTrigger(scopeKey, func(elKey uint64) {
		if found != 0 {
			return
		}
		if t := c.GetElementInstance(elKey); isScopeTrigger(t, piKey, scopeKey) {
			cp := c.process(t.ProcessDefKey)
			d := cp.EventSubProcess(cp.Node(t.ElementId).EventSub)
			if d.Kind == compiler.BoundaryEscalation && errorCodeMatches(d.EscalationCode, code) {
				found = elKey
			}
		}
	})
	return found
}

// --- Compensation (ADR-0103) ---

// compensationThrowEventBehavior triggers compensation, then flows on. OnActivated runs
// the handlers of completed compensable activities in the throw's scope (or of the one
// named by activityRef) via compensate — a command-path scope walk, the structural twin of
// propagateError — then hops to Completing exactly like a signal throw. Running compensation
// on the command path keeps applyToState pure (I4/I6).
type compensationThrowEventBehavior struct{}

func (compensationThrowEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	triggerCompensation(c, key, ei)
}

func (compensationThrowEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// compensationEndEventBehavior triggers compensation, then ends its scope — the
// trigger-and-stop counterpart of a compensation throw, ending like a signal end rather
// than taking outgoing flows (ADR-0103).
type compensationEndEventBehavior struct{}

func (compensationEndEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	triggerCompensation(c, key, ei)
}

// triggerCompensation is what a compensation throw or end event does on activation: it
// compensates its compensation scope (compensationScope) and goes on — at once when it
// started no handler or does not wait, otherwise when the handlers it started have
// finished (BPMN waitForCompletion, default true): it stays Activated, and
// releaseCompensationWaiters drives it on (ADR-0508).
func triggerCompensation(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	d := cp.CompensationThrow(cp.Node(ei.ElementId).Detail)
	if started := compensate(c, compensationScope(c, ei), d.ActivityRef); started > 0 && d.WaitForCompletion {
		return
	}
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

// compensationScope is the scope a compensation throw or end event compensates: its own
// flow scope, except when it sits directly in an event subprocess — then the scope that
// event subprocess handles. That is where the work a cancellation or failure has to undo
// was done; the event subprocess's own run holds nothing to compensate
// (ADR-0508).
func compensationScope(c *ProcessingContext, ei *model.ElementInstanceValue) uint64 {
	scope := ei.FlowScopeKey
	if s := c.GetElementInstance(scope); s != nil && s.BpmnElementType == uint8(compiler.TypeSubProcess) &&
		c.process(s.ProcessDefKey).IsEventSubProcess(s.ElementId) {
		return s.FlowScopeKey
	}
	return scope
}

// releaseCompensationWaiters drives on the compensation throw and end events waiting for
// handlers in scope, once none is left running there — called when a compensation handler
// in scope finishes. A waiting event is recognised from state alone: a compensation throw
// or end event that is still live, compensates scope, and carries no incident (one parked
// before its behaviour ran has compensated nothing and must not be passed). Several
// events compensating one scope at once are released together, when the last of all
// their handlers is done.
func releaseCompensationWaiters(c *ProcessingContext, piKey, scope uint64) {
	running := false
	var waiting []uint64
	c.ForEachElementInstance(piKey, func(k uint64) {
		el := c.GetElementInstance(k)
		if el == nil || running {
			return
		}
		cp := c.process(el.ProcessDefKey)
		switch {
		case el.FlowScopeKey == scope && el.MultiInstance != miInner && cp.Node(el.ElementId).CompensationHandler:
			running = true
		case el.BpmnElementType == uint8(compiler.TypeCompensationThrowEvent) || el.BpmnElementType == uint8(compiler.TypeCompensationEndEvent):
			if compensationScope(c, el) == scope && c.GetIncident(k) == nil {
				waiting = append(waiting, k)
			}
		}
	})
	if running {
		return
	}
	for _, k := range waiting {
		if el := c.GetElementInstance(k); el != nil {
			c.AppendElementCommand(k, model.IntentCompleting, *el)
		}
	}
}

func (compensationEndEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementEvent(key, model.IntentCompleted, *ei) // decrements scope's active children
	completeScope(c, ei.FlowScopeKey)                     // completes the scope owner if it drained
}

// compensate runs the compensation handlers of the completed compensable activities in
// scope, newest first (reverse completion order), and returns how many it started. When
// activityRef >= 0 it compensates only that activity's completed instances; otherwise the
// whole scope. For
// each matching record it activates the handler in the scope and consumes the record so it
// is compensated at most once. Records and handler links are read from committed state and
// the compiled graph — a pure function of committed state (I6) — and this runs only on the
// command path (a throw is a command). It collects matches before activating so consuming
// one cannot disturb the scan.
func compensate(c *ProcessingContext, scope uint64, activityRef int32) (started int) {
	type match struct {
		seq uint64
		v   model.CompensableValue
	}
	var matches []match
	c.p.fail(c.tx.CompensablesOfScopeDesc(scope, func(seq uint64, v *model.CompensableValue) error {
		if activityRef < 0 || v.ElementId == activityRef {
			matches = append(matches, match{seq: seq, v: *v})
		}
		return nil
	}))
	for i := range matches {
		m := matches[i]
		activateCompensationHandler(c, &m.v)
		consumed := m.v
		consumed.Seq = m.seq
		c.AppendCompensableEvent(model.IntentCompensableConsumed, consumed)
	}
	return len(matches)
}

// activateCompensationHandler activates a compensation handler activity in the scope of the
// activity it compensates. The handler runs its ordinary behavior (a service task creates a
// job, …) and, having no outgoing flow, completes without taking one; it is counted in the
// scope's active children, so a compensation throw's scope does not finish until its handlers
// do (ADR-0103).
func activateCompensationHandler(c *ProcessingContext, v *model.CompensableValue) {
	target := c.process(v.ProcessDefKey).Node(v.HandlerNode)
	key := c.NewKey()
	c.AppendElementCommand(key, model.IntentActivating, model.ElementInstanceValue{
		ProcessInstanceKey: v.ProcessInstanceKey,
		ProcessDefKey:      v.ProcessDefKey,
		ElementId:          v.HandlerNode,
		FlowScopeKey:       v.ScopeKey,
		BpmnElementType:    uint8(target.Type),
		MultiInstance:      miRoleOf(target),
		TokenID:            key,
		SourceFlowId:       -1, // reached by a compensation throw, not over a flow
	})
}

// recordCompensable, when the just-completed element is a compensable activity (one bearing
// a compensation boundary), appends a durable record so a later compensation throw can run
// its handler (ADR-0103). It is called only on successful completion (completeAndTakeFlows),
// never on termination — a terminated activity did not succeed and is not compensable.
func recordCompensable(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	handler := compensationHandlerOf(c.process(ei.ProcessDefKey), ei.ElementId)
	if handler < 0 {
		return
	}
	c.AppendCompensableEvent(model.IntentCompensableRecorded, model.CompensableValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ProcessDefKey:      ei.ProcessDefKey,
		ScopeKey:           ei.FlowScopeKey,
		ElementInstanceKey: key,
		ElementId:          ei.ElementId,
		HandlerNode:        handler,
	})
}

// compensationHandlerOf returns the compensation handler node linked to elementId by a
// compensation boundary, or -1 if the element is not compensable. A bounded scan over the
// element's (usually zero or one) boundary events, so it is cheap on the completion path.
func compensationHandlerOf(cp *compiler.CompiledProcess, elementId int32) int32 {
	for _, beID := range cp.BoundaryEvents(elementId) {
		if d := cp.BoundaryEvent(cp.Node(beID).Detail); d.Kind == compiler.BoundaryCompensation {
			return d.CompensationHandler
		}
	}
	return -1
}

// cancelEndEventBehavior cancels the enclosing transaction (ADR-0108). Its FlowScopeKey is the
// transaction (the compiler requires a cancel end directly inside one). On activation it
// terminates the transaction's other live tokens — sparing itself — so the scope drains to just
// the compensation handlers it then starts, compensates every completed compensable activity in
// the transaction (newest first, reverse completion order) via the same command-path walk a
// compensation end event uses, and hops to Completing. Its Completed event marks the transaction
// scope cancelling (applyToState); completeScope then fires the transaction's Completing once
// the handlers drain, where subProcessBehavior's cancel branch routes out the cancel boundary.
type cancelEndEventBehavior struct{}

func (cancelEndEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	// A cancel end may also sit in an event subprocess directly inside the transaction — the
	// handler of a cancellation that can arrive at any point of it. Then the transaction is
	// the handler's scope, and the handler run is spared with the cancel end: the handler
	// completes when the cancel end does, and hands the transaction its cancelling mark
	// (applyToState) (ADR-0508).
	txKey, handlerKey := ei.FlowScopeKey, uint64(0)
	if h := c.GetElementInstance(ei.FlowScopeKey); h != nil && h.BpmnElementType == uint8(compiler.TypeSubProcess) &&
		c.process(h.ProcessDefKey).IsEventSubProcess(h.ElementId) {
		txKey, handlerKey = h.FlowScopeKey, ei.FlowScopeKey
	}
	terminateScopeSparing(c, ei.ProcessInstanceKey, txKey, key, handlerKey)
	compensate(c, txKey, -1) // compensate the whole transaction scope, reverse completion order
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (cancelEndEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementEvent(key, model.IntentCompleted, *ei) // decrements the transaction scope; applyToState marks it cancelling
	completeScope(c, ei.FlowScopeKey)                     // fires the transaction's Completing once compensation drains
}

// terminateEndEventBehavior ends the enclosing flow scope at once (ADR-0116): on activation it
// terminates every other live token in the scope — recursively, cancelling their jobs — sparing
// itself, then hops to Completing; on completing its own Completed event drains the scope's last
// child and completeScope fires. At the process root that ends the instance (resuming a
// call-activity caller if any); inside a subprocess it completes that subprocess, so the parent
// continues on its outgoing flow. It is cancelEndEventBehavior minus compensation and minus the
// cancel boundary — a terminate runs no compensation or event handling (BPMN 13.4.6). No new
// events, so recovery replays the Terminated/Completed history unchanged (I4).
type terminateEndEventBehavior struct{}

func (terminateEndEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	terminateScopeExcept(c, ei.ProcessInstanceKey, ei.FlowScopeKey, key)
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (terminateEndEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementEvent(key, model.IntentCompleted, *ei) // decrements the now-drained scope's last child
	completeScope(c, ei.FlowScopeKey)                     // subprocess → outgoing flow; root → instance ends
}

// cancelTransaction completes a cancelled transaction whose scope has drained (compensation
// finished): it retires the transaction element and fires its inert cancel boundary to take the
// recovery flow (ADR-0108). Retiring the transaction first drops its compensable records and the
// cancelling marker (apply.go) and decrements the parent scope; completing the cancel boundary
// then takes the recovery flow, and the boundary being gone makes the subsequent
// disarmBoundaryEvents (handleElementCompleting) skip it while still disarming the transaction's
// other boundaries. With no cancel boundary (a compile warning), the transaction is simply torn
// down and the parent scope drained.
func cancelTransaction(c *ProcessingContext, txKey uint64, ei *model.ElementInstanceValue) {
	c.AppendElementEvent(txKey, model.IntentTerminated, *ei)
	if bKey := findCancelBoundary(c, ei.ProcessInstanceKey, txKey); bKey != 0 {
		if b := c.GetElementInstance(bKey); b != nil {
			completeAndTakeFlows(c, bKey, b)
			return
		}
	}
	completeScope(c, ei.FlowScopeKey)
}

// findCancelBoundary returns the armed cancel-boundary element instance attached to the
// transaction txKey, or 0 if none (ADR-0108).
func findCancelBoundary(c *ProcessingContext, procKey, txKey uint64) uint64 {
	var found uint64
	c.ForEachElementInstance(procKey, func(elKey uint64) {
		if found != 0 {
			return
		}
		b := c.GetElementInstance(elKey)
		if b == nil || b.AttachedToKey != txKey {
			return
		}
		cp := c.process(b.ProcessDefKey)
		if cp.BoundaryEvent(cp.Node(b.ElementId).Detail).Kind == compiler.BoundaryCancel {
			found = elKey
		}
	})
	return found
}

// singletonStartTaken reports whether a singleton message start for (defKey, key)
// should be skipped because a live instance already exists — either durably (the
// ActiveStartKey counter, maintained by applyToState) or already scheduled earlier in
// this batch (the per-batch set, which closes the window before the durable counter
// reflects a same-batch create). When it returns false it records the pair so a second
// message for the same key in the same batch is skipped (ADR-0094).
func (c *ProcessingContext) singletonStartTaken(defKey uint64, key string) (bool, error) {
	if c.p.startsThisBatch == nil {
		c.p.startsThisBatch = make(map[startKeyIdent]struct{})
	}
	ident := startKeyIdent{defKey: defKey, key: key}
	if _, ok := c.p.startsThisBatch[ident]; ok {
		return true, nil
	}
	n, err := c.tx.ActiveStartKeyCount(defKey, key)
	if err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	c.p.startsThisBatch[ident] = struct{}{}
	return false, nil
}

// instanceVariables reads all of an instance's variables into a fresh slice, to
// carry as a message payload. Unlike hot-path token movement this deliberately
// allocates — a message payload is runtime data, not a per-command cost. Returns
// nil if the instance has no variables.
func instanceVariables(c *ProcessingContext, scope uint64) []model.VariableValue {
	var vars []model.VariableValue
	c.p.fail(c.tx.VariablesOfScope(scope, func(v *model.VariableValue) error {
		vars = append(vars, *v)
		return nil
	}))
	return vars
}

// exclusiveGatewayBehavior: a data-based XOR split. It takes exactly one outgoing
// flow — the first whose FEEL condition is true (in flow order), an unconditional
// flow, or the default flow if none match. Like any gateway it has no work of its
// own, so it decides and completes at once. The decision is captured by which
// target gets an Activating command (and thus an Activated event); on replay that
// event is re-applied, not re-evaluated (invariant I6), so the same branch runs.
type exclusiveGatewayBehavior struct{}

func (exclusiveGatewayBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (exclusiveGatewayBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	// Decide first, complete second. The gateway used to emit Completed and *then*
	// look for a flow, so a decision that found none had already consumed the token:
	// the instance stayed active with nothing in it, nothing downstream, and nothing
	// to resolve (audit F08). A gateway that cannot route now never completes.
	flowID, failure := selectExclusiveFlow(c, cp, ei)
	if failure != "" {
		parkUnroutableGateway(c, key, ei, failure)
		return
	}
	if flowID < 0 {
		parkUnroutableGateway(c, key, ei, noRouteMessage)
		return
	}
	c.AppendElementEvent(key, model.IntentCompleted, *ei)
	// Taking the flow goes through activateElement rather than building the element
	// instance here: it is the one place that knows a flow into a multi-instance
	// activity activates its *body* (ADR-0077). Hand-rolled, the gateway activated the
	// loop as an ordinary element — it still seeded and ran every iteration, but on
	// completion nothing promoted the assembled output collection to the enclosing
	// scope, so a loop a gateway routed into silently lost its whole result.
	activateElement(c, ei, flowID, false)
}

// parallelGatewayBehavior: an AND gateway. As a fork (one incoming) it fires at
// once, producing a token on every outgoing flow. As a join (several incoming) it
// waits until a token has arrived on each incoming flow — every arrival parks as a
// live element instance on the gateway — then consumes them all and fires the
// outgoing flow(s) once. It synchronizes *within its own execution scope*: two
// iterations of a multi-instance subprocess each have their own join
// (ADR-0277). The synchronization is captured entirely by which
// element instances exist and by the Completed/Activating events emitted, so it
// replays deterministically without re-counting (invariants I4/I6).
type parallelGatewayBehavior struct{}

// consumeSet completes the tokens one join firing takes — exactly the set chosen by
// OldestPerFlow, one per incoming flow, leaving anything else on the node alone. It
// returns the token the continuation descends from: the one consumed on the flow the
// triggering arrival came in on, which is either that arrival or the older token it
// was queued behind. Falls back to fallback when that flow is not in the set, which
// is how an inclusive join's later firings find a lineage at all.
func consumeSet(c *ProcessingContext, set []Arrival, arrivedOn int32, fallback uint64) uint64 {
	parent := fallback
	for _, a := range set {
		if v := c.GetElementInstance(a.Key); v != nil {
			if a.Flow == arrivedOn {
				parent = v.TokenID
			}
			c.AppendElementEvent(a.Key, model.IntentCompleted, *v)
		}
	}
	return parent
}

func (parallelGatewayBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	node := c.process(ei.ProcessDefKey).Node(ei.ElementId)
	if node.IncomingCount <= 1 {
		c.AppendElementCommand(key, model.IntentCompleting, *ei) // fork: fire now
		return
	}
	// Join: fire only when a token sits on *every incoming flow* — BPMN 2.0.2 §13.4,
	// and a different question from how many tokens are on the node. Until then this
	// arrival waits here (stays Activated).
	//
	// A set is completed only by an arrival, so checking once per arrival is both
	// sufficient and complete: no set can become full while nothing is arriving.
	set := c.OldestPerFlow(c.ArrivalsOnNode(ei.ProcessInstanceKey, ei.FlowScopeKey, ei.ElementId))
	if int32(len(set)) < node.IncomingCount {
		return
	}
	// One token from each flow is consumed. Anything else waiting here belongs to the
	// next firing and stays put (ADR-0290).
	continuation := *ei
	continuation.ParentTokenID = consumeSet(c, set, ei.SourceFlowId, ei.TokenID)
	continuation.TokenID = 0
	takeOutgoingFlows(c, &continuation)
}

func (parallelGatewayBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// inclusiveGatewayBehavior: an OR gateway. As a split (one incoming) it fires at
// once, taking every outgoing flow whose condition holds (or the default). As a
// join (several incoming) it waits, *in its own execution scope* (ADR-0277), while a
// token could still arrive on an incoming flow that has none and could not arrive on
// one that has (Table 13.3, ADR-0572), then consumes one token per occupied flow and
// fires the outgoing flow(s). That test is what distinguishes it from a parallel join,
// which waits for a fixed count: an inclusive join waits only for the branches the
// split actually took.
type inclusiveGatewayBehavior struct{}

func (inclusiveGatewayBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	if cp.Node(ei.ElementId).IncomingCount <= 1 {
		c.AppendElementCommand(key, model.IntentCompleting, *ei) // split: fire now
		return
	}
	fireInclusiveJoinIfReady(c, key, ei)
}

// fireInclusiveJoinIfReady is the inclusive join's firing rule, run when a token arrives
// and again when a token leaves somewhere in the instance (ADR-0551): BPMN 2.0.2 Table
// 13.3 states it as a condition on the instance's tokens, not as something only an
// arrival triggers, so a branch that ends elsewhere can be what lets a parked join fire.
// key and ei are any one of the arrivals parked on the join; the rule reads all of them.
//
// The rule is Table 13.3's path rule (ADR-0572): the join fires unless a token can reach
// an incoming flow without a token and none with one. A token that could also arrive on
// an occupied flow does not hold the join back; it belongs to a later activation.
func fireInclusiveJoinIfReady(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	reach := cp.IncomingReach(ei.ElementId)
	var flows []int32
	var fork, routed bool
	// One token per occupied incoming flow, per firing — §13.4, with the inclusive
	// gateway's "the flows that have one" in place of the parallel one's "every flow"
	// (ADR-0290). The rule is tested again before every firing: a firing empties the
	// flows it consumed the last token of, and a token that could reach only those and
	// the still-empty ones did not block before and may block now. A surplus left behind
	// waits for the arrival or the re-check (ADR-0551) that releases it.
	//
	// Every firing consumes at least one waiting token and nothing arrives while this
	// runs — an activation is a queued command, not an immediate one — so the tokens
	// waiting at the start bound the number of firings. The loop re-scans; it cannot
	// run on.
	for range len(c.ArrivalsOnNode(ei.ProcessInstanceKey, ei.FlowScopeKey, ei.ElementId)) {
		arrivals := c.ArrivalsOnNode(ei.ProcessInstanceKey, ei.FlowScopeKey, ei.ElementId)
		if len(arrivals) == 0 {
			return
		}
		if inclusiveJoinBlocked(c, ei, reach, arrivals) {
			return
		}
		if !routed {
			// Route before consuming: a join that cannot decide must leave every arrival
			// parked, or the tokens are gone and the incident has nothing to resume (F08).
			// Once, not per firing: the conditions read variables nothing below changes.
			var ok bool
			if flows, fork, ok = inclusiveRouteOrPark(c, key, ei); !ok {
				return
			}
			routed = true
		}
		set := c.OldestPerFlow(arrivals)
		// A firing after the first consumes tokens this arrival is not among, so the
		// continuation is a fresh token descending from the one consumed on its flow —
		// as at the parallel join, and unlike the old code, which carried this arrival's
		// own token through however many firings it triggered.
		continuation := *ei
		continuation.ParentTokenID = consumeSet(c, set, ei.SourceFlowId, ei.TokenID)
		continuation.TokenID = 0
		for _, flowID := range flows {
			activateElement(c, &continuation, flowID, fork)
		}
	}
}

// inclusiveJoinBlocked applies Table 13.3 to the join ei waits on, given the arrivals
// parked on it: a flow is satisfied when one of them came in on it (ADR-0572).
func inclusiveJoinBlocked(c *ProcessingContext, ei *model.ElementInstanceValue, reach []compiler.FlowReach, arrivals []Arrival) bool {
	satisfied := c.p.joinSatBuf[:0]
	for _, fr := range reach {
		occupied := false
		for _, a := range arrivals {
			if a.Flow == fr.Flow {
				occupied = true
				break
			}
		}
		satisfied = append(satisfied, occupied)
	}
	c.p.joinSatBuf = satisfied
	return c.TokenBlocksJoin(ei.ProcessInstanceKey, ei.FlowScopeKey, ei.ElementId, reach, satisfied)
}

func (inclusiveGatewayBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	flows, fork, ok := inclusiveRouteOrPark(c, key, ei)
	if !ok {
		return
	}
	c.AppendElementEvent(key, model.IntentCompleted, *ei)
	for _, flowID := range flows {
		activateElement(c, ei, flowID, fork)
	}
}

// eventBasedGatewayBehavior is a deferred choice (ADR-0110): on activation it arms every
// target catch event at once — each outgoing flow's target, a message/timer/signal
// intermediate catch — stamping each with this gateway's key as its race group, then
// completes. The armed catches open their own subscriptions/timers and wait unchanged;
// whichever fires first cancels the rest (the group prologue in completeAndTakeFlows). The
// gateway itself takes no outgoing flow — the targets were armed on activation.
type eventBasedGatewayBehavior struct{}

func (eventBasedGatewayBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	for _, flowID := range cp.Outgoing(ei.ElementId) {
		targetId := cp.Flow(flowID).Target
		target := cp.Node(targetId)
		k := c.NewKey()
		c.AppendElementCommand(k, model.IntentActivating, model.ElementInstanceValue{
			ProcessInstanceKey: ei.ProcessInstanceKey,
			ProcessDefKey:      ei.ProcessDefKey,
			ElementId:          targetId,
			FlowScopeKey:       ei.FlowScopeKey,
			BpmnElementType:    uint8(target.Type),
			TokenID:            k,
			ParentTokenID:      ei.TokenID,
			SourceFlowId:       flowID,
			EventGatewayKey:    key, // the race group: this gateway's element-instance key
		})
	}
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (eventBasedGatewayBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementEvent(key, model.IntentCompleted, *ei)
}

// cancelEventGatewaySiblings terminates every live element instance in the same event-gateway
// race group as the winner (groupKey), except the winner itself (selfKey) — the deferred
// choice's losing branches (ADR-0110). Each loser's message subscription or timer self-retires
// (a later correlate/fire finds no element and drops the stale entry), the same lazy cleanup a
// disarmed boundary uses. Mirrors interruptHost's sibling-terminate loop, keyed by the
// event-gateway group instead of a boundary host. Victims are collected before any termination
// so the scan sees an intact set.
func cancelEventGatewaySiblings(c *ProcessingContext, procKey, groupKey, selfKey uint64) {
	var losers []uint64
	c.ForEachElementInstance(procKey, func(elKey uint64) {
		if elKey == selfKey {
			return
		}
		if s := c.GetElementInstance(elKey); s != nil && s.EventGatewayKey == groupKey {
			losers = append(losers, elKey)
		}
	})
	for _, lk := range losers {
		if s := c.GetElementInstance(lk); s != nil {
			c.AppendElementEvent(lk, model.IntentTerminated, *s)
		}
	}
}

// selectExclusiveFlow returns the outgoing flow an exclusive gateway takes: the
// first (in flow order) whose FEEL condition is true, an unconditional non-default
// flow, or the default flow; -1 if none apply.
//
// A condition that *fails to evaluate* stops the scan and comes back as a non-empty
// failure message instead. It is deliberately not folded into "false". Atlas's rule
// for a failed FEEL evaluation elsewhere is to write null and let the token carry on
// (the rule TestFeelEvaluationFailureWritesNull pins) — that rule works because there
// is a value to write and null is a defensible one. A routing decision has no such answer: treating an unevaluable
// condition as false sends the token down the default branch, which nobody chose, or
// nowhere at all (ADR-0273).
func selectExclusiveFlow(c *ProcessingContext, cp *compiler.CompiledProcess, ei *model.ElementInstanceValue) (int32, string) {
	defaultFlow := int32(-1)
	for _, flowID := range cp.Outgoing(ei.ElementId) {
		f := cp.Flow(flowID)
		if f.Default {
			defaultFlow = flowID
			continue
		}
		if f.Condition == nil {
			return flowID, "" // an unconditional flow is taken whenever reached
		}
		// Resolve the condition over the gateway's scope chain, so a gateway inside a
		// subprocess or multi-instance body branches on that scope's variables, not
		// only the process root (ADR-0086). For a top-level gateway FlowScopeKey is
		// the process-instance key, so this reads exactly the root as before.
		v, err := f.Condition.Eval(bindInputsChain(c, f.Condition.Inputs(), ei.FlowScopeKey))
		if err != nil {
			return -1, conditionFailure(cp, flowID, err)
		}
		if expr.IsTrue(v) {
			return flowID, ""
		}
	}
	return defaultFlow, ""
}

// noRouteMessage is the incident an operator sees when a gateway's conditions all
// held false and the model gave it no default flow. The wording names the modeling
// error rather than the engine's internals: it is a diagram to fix, and until it is
// fixed the token waits here.
const noRouteMessage = "no outgoing sequence flow was taken and the gateway has no default flow"

// conditionFailure is the incident message for a sequence-flow condition that could
// not be evaluated, naming the flow by its target so the operator can find it in the
// diagram. Built only on the failure path, so its concatenation costs nothing on a
// gateway that routes (I1).
func conditionFailure(cp *compiler.CompiledProcess, flowID int32, err error) string {
	return "the condition on the sequence flow to " + cp.ElementBpmnId(cp.Flow(flowID).Target) +
		" could not be evaluated: " + err.Error()
}

// parkUnroutableGateway leaves a gateway that could not decide exactly where it is —
// Activated, holding its token — and raises an incident naming why (audit F08,
// ADR-0273). It is the gateway's form of parkRunawayLoop:
// no Completed event, so nothing downstream runs on a decision that was never made,
// and the token is a thing an operator can see and resume rather than one that
// silently left the process.
func parkUnroutableGateway(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue, why string) {
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		ElementId:          ei.ElementId,
		RaisedAt:           c.Now(),
		Message:            why,
	})
}

// toVarKind maps the expr scalar kind to the model's stored kind (same order,
// mapped explicitly so the two enums can evolve independently).
func toVarKind(k expr.ValueKind) model.VarKind {
	switch k {
	case expr.KindBool:
		return model.VarBool
	case expr.KindNumber:
		return model.VarNumber
	case expr.KindString:
		return model.VarString
	case expr.KindJSON:
		return model.VarJSON
	default:
		return model.VarNull
	}
}

// toExprKind is the inverse of toVarKind, for binding a stored variable back into
// an evaluation.
func toExprKind(k model.VarKind) expr.ValueKind {
	switch k {
	case model.VarBool:
		return expr.KindBool
	case model.VarNumber:
		return expr.KindNumber
	case model.VarString:
		return expr.KindString
	case model.VarJSON:
		return expr.KindJSON
	default:
		return expr.KindNull
	}
}

// businessRuleTaskBehavior: delegate a DMN decision to the temis engine. The
// engine treats it exactly like a service task — create a job on activation and
// wait — but the job carries the reserved DMN job type, so the in-process DMN
// worker (package dmn) picks it up, evaluates the decision off the hot path, and
// completes it. Keeping DMN evaluation on the worker side, not in a behavior,
// keeps the processor allocation-free (I1) and the temis dependency out of the
// engine hot path (ADR-0014).
type businessRuleTaskBehavior struct{}

func (businessRuleTaskBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.BusinessRuleTask(cp.Node(ei.ElementId).Detail)
	jobKey := c.NewKey()
	c.AppendJobEvent(jobKey, model.IntentJobCreated, model.JobValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		JobType:            detail.JobType,
		Retries:            detail.Retries,
	})
	c.NotifyJobAvailable(detail.JobType)
	// Stays Activated until the DMN worker completes the job.
}

func (businessRuleTaskBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// connectorTaskBehavior: delegate to a server-registered worker (e.g. a clio
// event store). The engine treats it exactly like a service task — create a job
// on activation and wait — but the job carries the worker's reserved job type,
// so the in-process worker (package clio) picks it up, performs the
// outbound call off the hot path after fsync, and completes it. Keeping the call
// on the worker side, not in a behavior, keeps the processor allocation-free (I1)
// and the worker's network I/O out of applyToState (I4). See ADR-0036.
type connectorTaskBehavior struct{}

func (connectorTaskBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.ConnectorTask(cp.Node(ei.ElementId).Detail)
	jobKey := c.NewKey()
	c.AppendJobEvent(jobKey, model.IntentJobCreated, model.JobValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		JobType:            detail.JobType,
		Retries:            detail.Retries,
	})
	c.NotifyJobAvailable(detail.JobType)
	// Stays Activated until the worker completes the job.
}

func (connectorTaskBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// scriptJobTaskBehavior: run a script authored in a general-purpose language
// (PowerShell, …) off the hot path. Unlike the inline FEEL script task, whose
// pure expression the engine evaluates on the processor goroutine, a job script
// is arbitrary side-effecting code: the engine treats it exactly like a service
// task — create a job on activation and wait — but the job carries the language's
// reserved job type, so the in-process script worker picks it up, runs the
// interpreter off the hot path after fsync, and completes the job with the
// script's result. Keeping the interpreter on the worker side, not in a behavior,
// keeps the processor allocation-free (I1) and the script's I/O out of
// applyToState (I4). See ADR-0047.
type scriptJobTaskBehavior struct{}

func (scriptJobTaskBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.ScriptJobTask(cp.Node(ei.ElementId).Detail)
	jobKey := c.NewKey()
	c.AppendJobEvent(jobKey, model.IntentJobCreated, model.JobValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		JobType:            detail.JobType,
		Retries:            detail.Retries,
	})
	c.NotifyJobAvailable(detail.JobType)
	// Stays Activated until the script worker completes the job.
}

func (scriptJobTaskBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// userTaskBehavior: a human task. On activation it creates a job (carrying the
// reserved user-task job type) and waits — the "worker" is a person using the
// Tasks app, not an external service (ADR-0028). Completing the job (via the
// task API) drives the token onward, exactly like a service task.
type userTaskBehavior struct{}

func (userTaskBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.UserTask(cp.Node(ei.ElementId).Detail)
	// A due date is authored as a duration relative to task creation, so the
	// absolute due instant is computed here and frozen into the job-created event
	// (ADR-0051). Now() is read at command processing and recorded, so recovery
	// replays the identical deadline — exactly like a timer's due date. 0 means
	// the task has no due date.
	var deadline int64
	if detail.DueDateNanos != 0 {
		deadline = c.Now() + detail.DueDateNanos
	}
	// Who the task is for. A model may name the person and the group outright or
	// write a FEEL expression for either; the expression is evaluated here, at
	// command processing, and frozen into the job-created event below — exactly
	// like the due date above, and for the same reason: replay must reproduce the
	// assignment rather than re-evaluate it against variables that have moved on
	// (I4/I6).
	assignee, err := resolveAssignment(c, cp, key, detail.Assignee, detail.AssigneeExpr)
	if err != nil {
		raiseAssignmentIncident(c, key, ei, "assignee", err)
		return
	}
	groups, err := resolveAssignment(c, cp, key, detail.CandidateGroups, detail.CandidateGroupsExpr)
	if err != nil {
		raiseAssignmentIncident(c, key, ei, "candidateGroups", err)
		return
	}

	jobKey := c.NewKey()
	c.AppendJobEvent(jobKey, model.IntentJobCreated, model.JobValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		JobType:            detail.JobType,
		Retries:            detail.Retries,
		Deadline:           deadline,
		// Seed the runtime assignee with the model's default; claim/unclaim
		// rewrites it through the job lifecycle (ADR-0042).
		Assignee:        assignee,
		CandidateGroups: groups,
	})
	c.NotifyJobAvailable(detail.JobType)
}

// resolveAssignment reads one half of a user task's assignment: the interned
// literal when the model wrote a name, or the value of the expression it wrote
// instead. An absent assignment is the empty string and not an error — most tasks
// name nobody.
//
// A non-string result is refused rather than coerced. "Who is this for" has one
// correct shape, and a number or a context stringified into an assignee is a task
// addressed to somebody who does not exist — silently, and to the one gate that
// decides who may act on it. A FEEL *list* of candidate groups is likewise refused
// for now: the engine stores them as one comma-separated string, and a model that
// wants two writes ="a,b".
func resolveAssignment(c *ProcessingContext, cp *compiler.CompiledProcess, scope uint64, literal int32, e *expr.Compiled) (string, error) {
	if e == nil {
		return cp.Intern(literal), nil
	}
	v, err := e.Eval(bindInputsChain(c, e.Inputs(), scope))
	if err != nil {
		return "", err
	}
	kind, _, text := expr.Classify(v)
	if kind != expr.KindString {
		return "", errors.New("evaluated to something that is not a name")
	}
	if strings.TrimSpace(text) == "" {
		// An empty result is the dangerous case, not a harmless one: a task nobody
		// was addressed to is open work, so an approval whose approver could not be
		// resolved would become everybody's. It parks instead.
		return "", errors.New("evaluated to nothing, which would leave the task addressed to nobody")
	}
	return text, nil
}

// raiseAssignmentIncident parks a user task whose assignment could not be
// resolved (ADR-0318), with no job created: the
// element stays Activated and visible, an operator fixes the data, and resolving
// the incident re-runs the activation against the corrected variables. The job-less
// incident is the same shape a failed timer schedule raises (ADR-0064).
func raiseAssignmentIncident(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue, what string, err error) {
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		ElementId:          ei.ElementId,
		RaisedAt:           c.Now(),
		Message:            "user task " + what + ": " + err.Error(),
	})
}

func (userTaskBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// boundaryEventBehavior: a timer/message event attached to a host activity
// (ADR-0040). On activation it arms its trigger — a timer keyed to itself (like an
// intermediate timer catch) or a message subscription — and waits. When the
// trigger fires, the existing timer/message path drives it to Completing:
//   - interrupting: cancel the host (and its job and other boundary siblings),
//     then take the boundary's outgoing flow;
//   - non-interrupting: just take the outgoing flow, leaving the host running.
//
// A boundary instance that a sibling's interrupt already terminated is skipped
// (its Completing command was queued before the sibling fired).
type boundaryEventBehavior struct{}

func (boundaryEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	d := cp.BoundaryEvent(cp.Node(ei.ElementId).Detail)
	switch d.Kind {
	case compiler.BoundaryTimer:
		// The schedule is resolved here (command processing) — reading the clock and,
		// for a FEEL schedule, the instance's variables — and the due date and cycle
		// count are frozen into the event; applyToState never reads either (I4/I6). A
		// non-interrupting cycle boundary seeds Repetitions so a finite Rn cycle counts
		// down as it recurs (ADR-0054). An unresolvable FEEL schedule raises an
		// incident and parks instead of firing immediately (ADR-0064).
		armOneShotTimer(c, key, ei, d.Schedule)
	case compiler.BoundaryMessage, compiler.BoundarySignal:
		// Both open a subscription and wait. A message subscription correlates on a key
		// evaluated over the instance's variables; a signal subscription is name-only, and
		// a broadcast of the name drives this boundary instance to Completing exactly as a
		// correlating message does — the fire path (interrupt-or-take-flow) is shared
		// (ADR-0088). OnCompleting re-opens the subscription through the same function when
		// the boundary is non-interrupting, so it stays armed for the next occurrence.
		openBoundarySubscription(c, key, ei, d)
	case compiler.BoundaryError:
		// An error boundary opens nothing — it is inert, armed only to be *found* by
		// propagateError walking the scope chain when an error is thrown, then driven to
		// Completing (ADR-0089). No subscription, timer, or record.
	case compiler.BoundaryCancel:
		// A cancel boundary opens nothing either — it is inert, armed only to be *found* when
		// its host transaction is cancelled (its scope has drained after compensation), then
		// driven to Completing to take the recovery flow (ADR-0108).
	case compiler.BoundaryEscalation:
		// An escalation boundary opens nothing — it is inert, armed only to be *found* by
		// propagateEscalation walking the scope chain when an escalation is raised, then driven
		// to Completing (ADR-0125). Its OnCompleting path already honors d.Interrupting, so a
		// non-interrupting escalation boundary runs its handler while the host keeps running.
	case compiler.BoundaryConditional:
		// A conditional boundary opens nothing either — it arms inert and is driven to
		// Completing by a variable-change re-check when its FEEL condition becomes true
		// (ADR-0137). If the condition already holds the moment the host activates, defer the
		// fire to a re-check (mark the instance dirty) rather than firing synchronously: an
		// interrupting boundary on a subprocess host would otherwise tear the host down while
		// its inner flow is still activating in the same wave, orphaning the not-yet-activated
		// inner elements. The re-check runs on the next batch, once the host has settled, so
		// interruptHost tears it down cleanly. Its OnCompleting honors d.Interrupting.
		if conditionHolds(c, d.Condition, ei.FlowScopeKey) {
			c.markConditionDirty(ei.FlowScopeKey)
		}
	}
	// Stays Activated: waits until the timer fires, the message correlates, the signal
	// broadcasts, or (for an error/escalation/conditional boundary) it is found/fires.
}

func (boundaryEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	// A sibling boundary's interrupt may have terminated this instance after its
	// Completing command was queued; if so, there is nothing to fire.
	if c.GetElementInstance(key) == nil {
		return
	}
	d := c.process(ei.ProcessDefKey).BoundaryEvent(c.process(ei.ProcessDefKey).Node(ei.ElementId).Detail)
	// A non-interrupting message or signal boundary is a repeating reminder, not a
	// one-shot: BPMN keeps it armed for as long as its host runs, so every later
	// message or broadcast takes its outgoing flow again. Fire it the way a recurring
	// timer boundary fires (fireRecurringBoundary, ADR-0054) — spawn the reminder token
	// and re-open the subscription, without ever completing the element instance
	// (ADR-0236).
	//
	// Completing it and arming a fresh instance would look equivalent and is not: the
	// replacement is only a queued command while the rest of the batch runs, so a host
	// completing in that window would disarm the boundary that no longer exists and
	// miss the one about to, leaving an armed instance counted against a scope that has
	// already drained — an instance that can never finish. Staying armed has no window.
	if !d.Interrupting && (d.Kind == compiler.BoundaryMessage || d.Kind == compiler.BoundarySignal) {
		takeOutgoingFlows(c, ei)
		openBoundarySubscription(c, key, ei, d)
		return
	}
	// A non-interrupting conditional boundary stays armed the same way: it opens nothing,
	// and its latch (ConditionMet, set by the re-check that fired it) keeps it from firing
	// again until its condition was false in between
	// (ADR-0583).
	if !d.Interrupting && d.Kind == compiler.BoundaryConditional {
		takeOutgoingFlows(c, ei)
		return
	}
	if d.Interrupting {
		interruptHost(c, ei.AttachedToKey, key)
	}
	completeAndTakeFlows(c, key, ei)
}

// openBoundarySubscription opens the message or signal subscription a boundary event
// waits on, keyed by the boundary's own element instance. Arming and re-arming share it,
// so a re-armed non-interrupting boundary waits on exactly what a freshly armed one does.
// The subscription is created by an event, so replay rebuilds it (I4/I6).
func openBoundarySubscription(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue, d *compiler.BoundaryEventDetail) {
	if d.Kind == compiler.BoundarySignal {
		c.AppendSignalSubscriptionEvent(key, model.IntentSubscriptionCreated, model.SignalSubscriptionValue{
			ProcessInstanceKey: ei.ProcessInstanceKey,
			ElementInstanceKey: key,
			SignalName:         d.SignalName,
			ProcessDefKey:      ei.ProcessDefKey,
			ElementId:          ei.ElementId,
		})
		return
	}
	openMessageSubscription(c, key, ei, model.MessageSubscriptionValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		MessageName:        d.MessageName,
		CorrelationKey:     evalCorrelationKey(c, d.CorrelationKey, boundaryCorrelationScope(key, ei)),
	})
}

// boundaryCorrelationScope is where a boundary event's correlation key is evaluated: the
// host activity it is attached to, so the key sees the host's input-mapped locals — the
// boundary waits on the host's behalf. An unattached boundary falls back to its own
// instance, whose chain is the host's enclosing scope.
func boundaryCorrelationScope(key uint64, ei *model.ElementInstanceValue) uint64 {
	if ei.AttachedToKey != 0 {
		return ei.AttachedToKey
	}
	return key
}

// endEventBehavior: a none end event completes and, if it was the last active
// element in its scope, completes the process instance.
// subProcessBehavior runs an embedded subprocess: a container that is itself a
// scope. On activation it seeds the subprocess's inner start event(s) as element
// instances scoped by the subprocess (their FlowScopeKey is the container's key),
// so each increments the subprocess's active-child counter. The subprocess then
// waits — it is not driven to Completing by a token flowing through it but by its
// scope draining: when its last inner token leaves, an inner end event's
// completeScope schedules the container's Completing (ADR-0074). On completion it
// behaves like any activity: emit Completed (decrementing its parent scope) and
// take its outgoing flow.
type subProcessBehavior struct{}

func (subProcessBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	// The scope's entry points: its start events, or, without one, its activities
	// that have no incoming flow (ADR-0575).
	starts := cp.ScopeStartEvents(ei.ElementId)
	if len(starts) == 0 {
		// Nothing to start — an empty sub-process, or one whose every activity has an
		// incoming flow. The scope is already empty; complete it immediately rather
		// than parking a token forever.
		c.AppendElementCommand(key, model.IntentCompleting, *ei)
		return
	}
	// Arm this subprocess scope's event subprocesses (ADR-0082 Phase 4) — the analog of
	// arming the root's at instance creation. They are disarmed when this scope completes
	// (completeScope) or is torn down by an interrupt (terminateScope terminates every
	// element scoped under it, triggers included).
	armEventSubprocesses(c, ei.ProcessInstanceKey, ei.ProcessDefKey, key, cp.EventSubprocesses(ei.ElementId))
	for _, startID := range starts {
		node := cp.Node(startID)
		k := c.NewKey()
		c.AppendElementCommand(k, model.IntentActivating, model.ElementInstanceValue{
			ProcessInstanceKey: ei.ProcessInstanceKey,
			ProcessDefKey:      ei.ProcessDefKey,
			ElementId:          startID,
			FlowScopeKey:       key, // inner elements are scoped by this subprocess instance
			BpmnElementType:    uint8(node.Type),
			MultiInstance:      miRoleOf(node), // an entry activity may be multi-instance; a start event has no role
			TokenID:            k,
			SourceFlowId:       -1,
		})
	}
}

func (subProcessBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	// A subprocess is a scope: its locals (input mappings, and the results inner
	// activities wrote into it) are dropped when it completes, so only an explicit
	// output mapping escapes. A subprocess *with* output mappings was already
	// drained by handleElementCompleting (after promoting), so this is a no-op there;
	// one without mappings is drained here (ADR-0074).
	dropLocalScope(c, key)
	// A cancelled transaction: its scope drained after compensation, so route the
	// cancellation out its cancel boundary instead of taking the transaction's normal
	// outgoing flow (ADR-0108).
	if c.process(ei.ProcessDefKey).IsTransaction(ei.ElementId) && c.IsCanceling(key) {
		cancelTransaction(c, key, ei)
		return
	}
	// An event-subprocess handler has no outgoing flow; its completion instead drains
	// the parent scope it ran in, which may in turn complete that scope (ADR-0082).
	if c.process(ei.ProcessDefKey).IsEventSubProcess(ei.ElementId) {
		c.AppendElementEvent(key, model.IntentCompleted, *ei)
		completeScope(c, ei.FlowScopeKey)
		return
	}
	completeAndTakeFlows(c, key, ei)
}

// armEventSubprocesses activates one waiting trigger instance per event subprocess in a
// scope, scoped by it (ADR-0082). A trigger is a TypeEventSubProcessStart element whose
// ElementId is the handler container node — so its behavior can read the handler's
// trigger detail and, on firing, seed the handler — and is excluded from the scope's
// active-child counter (apply.go), so an armed trigger never blocks scope completion.
// Called when a scope is entered: the process root at instance creation (and, later,
// a subprocess on its activation).
func armEventSubprocesses(c *ProcessingContext, piKey, defKey, scopeKey uint64, handlers []int32) {
	for _, handlerNode := range handlers {
		armEventSubTrigger(c, piKey, defKey, scopeKey, handlerNode)
	}
}

// armEventSubTrigger activates one waiting event-subprocess trigger instance for a
// handler, scoped by its parent (ADR-0082). It is used both to arm at scope entry and
// to re-arm a non-interrupting message trigger after it fires, so a later message
// triggers it again.
func armEventSubTrigger(c *ProcessingContext, piKey, defKey, scopeKey uint64, handlerNode int32) {
	c.AppendElementCommand(c.NewKey(), model.IntentActivating, model.ElementInstanceValue{
		ProcessInstanceKey: piKey,
		ProcessDefKey:      defKey,
		ElementId:          handlerNode, // the handler container; its EventSub detail names the trigger
		FlowScopeKey:       scopeKey,
		BpmnElementType:    uint8(compiler.TypeEventSubProcessStart),
		SourceFlowId:       -1, // armed with its scope, not entered over a flow
	})
}

// activateEventSubHandler activates the handler subprocess of a fired event-subprocess
// trigger, in the parent scope (ADR-0082). The handler seeds its inner start (which
// flows straight on) and runs to its end; having no outgoing flow, its completion
// drains the parent scope (subProcessBehavior.OnCompleting).
func activateEventSubHandler(c *ProcessingContext, ei *model.ElementInstanceValue, parentScope uint64) uint64 {
	k := c.NewKey()
	c.AppendElementCommand(k, model.IntentActivating, model.ElementInstanceValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ProcessDefKey:      ei.ProcessDefKey,
		ElementId:          ei.ElementId,
		FlowScopeKey:       parentScope,
		BpmnElementType:    uint8(c.process(ei.ProcessDefKey).Node(ei.ElementId).Type), // TypeSubProcess
		TokenID:            k,
		SourceFlowId:       -1,
	})
	return k
}

// disarmEventSubprocesses terminates every still-armed event-subprocess trigger in a
// scope, when the scope completes (ADR-0082). A trigger is uncounted, so the scope
// drained with it still armed; its Terminated event drops the element and its
// message subscription / timer self-retires (it fires later, finds no element, does
// nothing) — the same pattern disarmBoundaryEvents uses.
func disarmEventSubprocesses(c *ProcessingContext, procKey, scope uint64) {
	var triggers []uint64
	c.ForEachScopeTrigger(scope, func(elKey uint64) {
		if t := c.GetElementInstance(elKey); isScopeTrigger(t, procKey, scope) {
			triggers = append(triggers, elKey)
		}
	})
	for _, tk := range triggers {
		if t := c.GetElementInstance(tk); t != nil {
			c.AppendElementEvent(tk, model.IntentTerminated, *t)
		}
	}
}

// eventSubProcessStartBehavior is the armed trigger of an event subprocess (ADR-0082).
// On activation it opens its trigger — a message/signal subscription or a one-shot timer,
// exactly as a boundary event does — and waits. When the trigger fires, the existing
// timer/message/signal path drives it to Completing: it terminates the parent scope's
// other work if interrupting, then activates the handler subprocess. The handler runs as
// an ordinary subprocess scope; its inner start (a message/timer/signal start) flows
// straight on.
type eventSubProcessStartBehavior struct{}

func (eventSubProcessStartBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	d := cp.EventSubProcess(cp.Node(ei.ElementId).EventSub)
	switch d.Kind {
	case compiler.BoundaryTimer:
		armOneShotTimer(c, key, ei, d.Schedule)
	case compiler.BoundaryMessage:
		openMessageSubscription(c, key, ei, model.MessageSubscriptionValue{
			ProcessInstanceKey: ei.ProcessInstanceKey,
			ElementInstanceKey: key,
			MessageName:        d.MessageName,
			CorrelationKey:     evalCorrelationKey(c, d.CorrelationKey, key),
		})
	case compiler.BoundarySignal:
		// A name-only subscription (no correlation key). A broadcast of the name drives
		// this trigger to Completing through the shared fire path (ADR-0088), exactly as
		// a boundary signal — then the handler runs and a non-interrupting trigger re-arms.
		c.AppendSignalSubscriptionEvent(key, model.IntentSubscriptionCreated, model.SignalSubscriptionValue{
			ProcessInstanceKey: ei.ProcessInstanceKey,
			ElementInstanceKey: key,
			SignalName:         d.SignalName,
			ProcessDefKey:      ei.ProcessDefKey,
			ElementId:          ei.ElementId,
		})
	case compiler.BoundaryError:
		// An error event subprocess arms inert — it opens nothing, waiting only to be found
		// by propagateError when an error is thrown in its scope, then driven to Completing
		// (ADR-0089). Always interrupting, so firing terminates the scope and runs the handler.
	case compiler.BoundaryConditional:
		// A conditional event subprocess arms inert too — it opens nothing and is driven to
		// Completing by a variable-change re-check when its FEEL condition over the parent
		// scope's variables becomes true (ADR-0137). Unlike a boundary (which arms on an
		// already-established host and may fire at once), this trigger arms while its scope's
		// inner flow is still activating in the same wave, so firing synchronously here would
		// interrupt the scope mid-activation and orphan the not-yet-activated inner elements.
		// If the condition already holds, defer the fire to a re-check (mark the instance dirty):
		// it runs on the next batch, once the inner flow has settled and terminateScope can tear
		// it down cleanly. OnCompleting honors d.Interrupting.
		if conditionHolds(c, d.Condition, ei.FlowScopeKey) {
			c.markConditionDirty(ei.FlowScopeKey)
		}
	}
	// Stays Activated: waits until the trigger fires.
}

func (eventSubProcessStartBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	// A parent-scope interrupt (or the scope completing) may have terminated this armed
	// trigger after its Completing command was queued; if so, there is nothing to fire.
	if c.GetElementInstance(key) == nil {
		return
	}
	cp := c.process(ei.ProcessDefKey)
	handlerNode := ei.ElementId
	d := cp.EventSubProcess(cp.Node(handlerNode).EventSub)
	parentScope := ei.FlowScopeKey
	// A non-interrupting conditional trigger does not complete: it stays armed, as a
	// non-interrupting conditional boundary does, and its latch (ConditionMet) keeps it
	// from firing again until its condition was false in between. Completing it and
	// arming a fresh one would lose the latch, and the fresh one would fire at once while
	// the condition still holds (ADR-0583).
	if !d.Interrupting && d.Kind == compiler.BoundaryConditional {
		activateEventSubHandler(c, ei, parentScope)
		return
	}
	// The trigger fired: it completes (uncounted, so no counter change).
	c.AppendElementEvent(key, model.IntentCompleted, *ei)
	if d.Interrupting {
		// Terminate the parent scope's other work — the main flow and, since event-sub
		// triggers live in the same scope, the sibling triggers — before the handler runs.
		terminateScope(c, ei.ProcessInstanceKey, parentScope)
		// A sequential ad-hoc the handler interrupts does not go on to its next entry
		// when the handler ends.
		closeAdHocSequence(c, parentScope)
	}
	bindTriggerPayload(c, key, activateEventSubHandler(c, ei, parentScope))
	// A non-interrupting message or signal trigger re-arms a fresh subscription so a
	// subsequent message/broadcast fires it again (ADR-0082/ADR-0088). A live delivery has
	// re-armed it already, in the step that fired it (rearmFiredTrigger); this re-arm is
	// for a trigger fired from the message buffer, and it must not arm a second trigger
	// beside the first. A one-shot timer fires once (no re-arm); a recurring timer re-arms
	// through the timer path (fireRecurringEventSub), not here.
	if !d.Interrupting && (d.Kind == compiler.BoundaryMessage || d.Kind == compiler.BoundarySignal) &&
		!triggerArmed(c, ei.ProcessInstanceKey, parentScope, handlerNode, key) {
		armEventSubTrigger(c, ei.ProcessInstanceKey, ei.ProcessDefKey, parentScope, handlerNode)
	}
}

// rearmFiredTrigger re-arms a non-interrupting message or signal event-subprocess trigger
// in the step a delivery fires it, rather than when the fired trigger completes two batches
// later. The trigger's subscription is retired by the delivery; until a new one exists, a
// message for it reaches nobody and, without a time to live, is lost — so two findings
// reported back to back ran one handler, not two
// (ADR-0508). The new trigger is activated here,
// by its Activated event and its behaviour, exactly as an Activating command would — so
// its subscription is in state before the next command — and is recovered from those
// events like any other. A no-op for every element that is not such a trigger.
func rearmFiredTrigger(c *ProcessingContext, ei *model.ElementInstanceValue) {
	if !isEventSubTrigger(ei) {
		return
	}
	cp := c.process(ei.ProcessDefKey)
	d := cp.EventSubProcess(cp.Node(ei.ElementId).EventSub)
	if d.Interrupting || (d.Kind != compiler.BoundaryMessage && d.Kind != compiler.BoundarySignal) {
		return
	}
	k := c.NewKey()
	v := model.ElementInstanceValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ProcessDefKey:      ei.ProcessDefKey,
		ElementId:          ei.ElementId,
		FlowScopeKey:       ei.FlowScopeKey,
		BpmnElementType:    uint8(compiler.TypeEventSubProcessStart),
		SourceFlowId:       -1,
	}
	c.AppendElementEvent(k, model.IntentActivated, v)
	runElementBehavior(c, k, &v)
}

// triggerArmed reports whether scope holds an armed trigger of handlerNode other than
// except — a trigger a live delivery re-armed already (rearmFiredTrigger).
func triggerArmed(c *ProcessingContext, piKey, scope uint64, handlerNode int32, except uint64) bool {
	armed := false
	c.ForEachScopeTrigger(scope, func(k uint64) {
		if armed || k == except {
			return
		}
		if t := c.GetElementInstance(k); isScopeTrigger(t, piKey, scope) && t.ElementId == handlerNode {
			armed = true
		}
	})
	return armed
}

// isScopeTrigger reports whether t is a live event-subprocess trigger of the
// process instance piKey armed in scope — what the index names, checked against
// the record itself, the conditions the walk of every element instance applied.
func isScopeTrigger(t *model.ElementInstanceValue, piKey, scope uint64) bool {
	return t != nil && t.BpmnElementType == uint8(compiler.TypeEventSubProcessStart) &&
		t.FlowScopeKey == scope && t.ProcessInstanceKey == piKey
}

// LoopCounterVariable is the standard multi-instance per-iteration counter variable
// (1-based), bound into each inner iteration's scope (ADR-0077, matching Zeebe).
// Exported so read-side surfaces can name the variable they are looking for without
// re-inventing the string and drifting from what the engine actually writes. It is the
// compiler's constant, so the deploy check that keeps a model from mapping onto it
// (loop.counter-mapping) and the runtime that writes it can never disagree.
const LoopCounterVariable = compiler.LoopCounterVariable

// seedMultiInstance runs a multi-instance body's activation (ADR-0077): it evaluates
// the loop's input collection (or cardinality) over the body's scope chain to N items
// and seeds inner iterations of the same node scoped under the body — all N at once
// (parallel), or just the first (sequential; the rest follow one per completion). Each
// inner carries loopCounter (1-based) and, when the loop names an input element, its
// item, written into the inner's own scope so the iteration's behavior resolves them up
// the chain. When the loop has an output collection, a slot-per-iteration list is
// initialised on the body scope so each iteration writes its own index (order-
// preserving). An empty collection seeds nothing and completes the body at once. The
// collection is evaluated live; the inner Activated and variable events persist, so
// replay rebuilds the iterations without re-evaluating (I6).
func seedMultiInstance(c *ProcessingContext, bodyKey uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	d := cp.MultiInstance(cp.Node(ei.ElementId).MultiInstance)
	if d.Standard {
		// A standard loop's iteration set is a condition, not a collection (ADR-0133):
		// with testBefore the condition is checked before the first iteration — a while
		// loop that may run zero times — otherwise the first iteration always runs and
		// the condition decides on every next one, one at a time.
		if d.TestBefore && !standardLoopContinues(c, d, bodyKey, 0) {
			c.AppendElementCommand(bodyKey, model.IntentCompleting, *ei)
			return
		}
		seedMultiInstanceIteration(c, bodyKey, ei, cp, d, 0, expr.Null)
		return
	}
	items, asked := multiInstanceItems(c, d, bodyKey)
	if asked > 0 {
		parkOversizedLoop(c, bodyKey, ei, asked)
		return
	}
	if d.OutputCollection >= 0 && !writeList(c, bodyKey, cp.Intern(d.OutputCollection), nullList(len(items))) {
		// The collection did not fit, so it was not written and an incident says so.
		// Returning is the other half of that refusal: the body stays activated holding
		// its token, no iteration is seeded, and resolving runs this behaviour again.
		// Carrying on would seed a loop whose results have nowhere to land, and the
		// instance would complete as though nothing were wrong — taking the incident
		// with it (ADR-0294).
		return
	}
	if len(items) == 0 {
		// No iterations: the body completes immediately, taking its outgoing flow.
		c.AppendElementCommand(bodyKey, model.IntentCompleting, *ei)
		return
	}
	if d.Sequential {
		seedMultiInstanceIteration(c, bodyKey, ei, cp, d, 0, items[0])
		return
	}
	for i := range items {
		seedMultiInstanceIteration(c, bodyKey, ei, cp, d, i, items[i])
	}
}

// seedMultiInstanceIteration activates one inner iteration i (0-based) of the body,
// scoped under it, binding its loopCounter (1-based) and — when the loop names an input
// element — its item, both as variable events in the inner's own scope (ADR-0077).
func seedMultiInstanceIteration(c *ProcessingContext, bodyKey uint64, body *model.ElementInstanceValue, cp *compiler.CompiledProcess, d *compiler.MultiInstanceDetail, i int, item expr.Value) {
	k := c.NewKey()
	c.AppendElementCommand(k, model.IntentActivating, model.ElementInstanceValue{
		ProcessInstanceKey: body.ProcessInstanceKey,
		ProcessDefKey:      body.ProcessDefKey,
		ElementId:          body.ElementId, // the same node, run again
		FlowScopeKey:       bodyKey,        // scoped under the body
		BpmnElementType:    body.BpmnElementType,
		MultiInstance:      miInner,
		TokenID:            k,
		ParentTokenID:      body.TokenID,
		SourceFlowId:       -1,
	})
	c.AppendVariableEvent(model.IntentVariableCreated, model.VariableValue{
		ScopeKey: k, Name: LoopCounterVariable, Kind: model.VarNumber, Text: strconv.Itoa(i + 1),
	})
	if inputElem := cp.Intern(d.InputElement); inputElem != "" {
		kind, b, text := expr.Classify(item)
		c.AppendVariableEvent(model.IntentVariableCreated, model.VariableValue{
			ScopeKey: k, Name: inputElem, Kind: toVarKind(kind), Bool: b, Text: text,
		})
	}
}

// standardLoopContinues reports whether a standard loop runs (another) iteration
// (ADR-0133): its cap is not reached and its condition still holds. done is the number
// of iterations already finished; scope starts the chain the condition is evaluated
// over — the finished iteration's own scope, so the condition reads its loopCounter
// and everything the iteration wrote, or the body's scope for the testBefore check
// before the first iteration, where loopCounter is bound to 0. A condition-less loop
// is bounded by the cap alone; an evaluation error ends the loop rather than spinning.
func standardLoopContinues(c *ProcessingContext, d *compiler.MultiInstanceDetail, scope uint64, done int32) bool {
	if d.LoopMaximum > 0 && done >= d.LoopMaximum {
		return false
	}
	if d.LoopCondition == nil {
		return true
	}
	vars := bindInputsChain(c, d.LoopCondition.Inputs(), scope)
	if _, ok := vars[LoopCounterVariable]; !ok && vars != nil {
		vars[LoopCounterVariable] = expr.FromStored(expr.KindNumber, false, strconv.FormatInt(int64(done), 10))
	}
	v, err := d.LoopCondition.Eval(vars)
	return err == nil && expr.IsTrue(v)
}

// parkRunawayLoop stops a standard loop that has run SafeLoopCeiling times without
// stating a maximum, and raises an incident on its body (ADR-0133, amended). The body
// stays active and takes no outgoing flow — the loop is parked, not finished, so
// nothing downstream runs on a result the loop never reached. done (the number of runs
// so far) is written to the body's own scope so a resolve resumes the count instead of
// restarting it; it rides there as the standard loopCounter, shadowed by each
// iteration's own, and is dropped rather than promoted when the loop ends.
func parkRunawayLoop(c *ProcessingContext, bodyKey uint64, body *model.ElementInstanceValue, done int) {
	c.AppendVariableEvent(model.IntentVariableCreated, model.VariableValue{
		ScopeKey: bodyKey, Name: LoopCounterVariable, Kind: model.VarNumber, Text: strconv.Itoa(done),
	})
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: body.ProcessInstanceKey,
		ElementInstanceKey: bodyKey,
		ElementId:          body.ElementId,
		RaisedAt:           c.Now(),
		Message: "loop ran " + strconv.Itoa(done) +
			" times without a loop maximum; resolve to run " + strconv.Itoa(compiler.SafeLoopCeiling) + " more",
	})
}

// resumeStandardLoop continues a parked runaway loop when its incident is resolved: it
// seeds the next iteration, counting on from where the loop stopped (the body scope's
// loopCounter), so the operator grants another SafeLoopCeiling runs rather than
// restarting the loop. A vanished body — its instance was cancelled — is a no-op.
func resumeStandardLoop(c *ProcessingContext, bodyKey uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	d := cp.MultiInstance(cp.Node(ei.ElementId).MultiInstance)
	// The body scope holds the *count* of finished runs, which is already the next
	// iteration's 0-based index — unlike an iteration's own 1-based loopCounter, so this
	// deliberately does not go through iterationIndex.
	next := 0
	if v := c.GetVariable(bodyKey, LoopCounterVariable); v != nil {
		if n, err := strconv.Atoi(v.Text); err == nil && n > 0 {
			next = n
		}
	}
	seedMultiInstanceIteration(c, bodyKey, ei, cp, d, next, expr.Null)
}

// standardLoop reports whether a node's loop marker is a standard loop rather than a
// multi-instance one (ADR-0133). The two share the compiled loop table and the body/
// iteration runtime, but differ in what an iteration's result means: multi-instance
// iterations are independent (each result is its own, aggregated into the output
// collection), while a standard loop's iterations are successive runs of one activity
// whose state carries forward and escapes the loop.
func standardLoop(cp *compiler.CompiledProcess, elementId int32) bool {
	idx := cp.Node(elementId).MultiInstance
	return idx >= 0 && cp.MultiInstance(idx).Standard
}

// multiInstanceItems evaluates a loop's iteration set over the body's scope chain to a
// concrete list of N items: the input collection's elements, or — for a cardinality —
// N nulls (there is no input element to bind). A non-list collection, a non-integer or
// negative cardinality, or an evaluation error yields no iterations rather than a panic.
//
// asked is non-zero when the loop wanted more iterations than the budget allows, and
// then items is nil: the count comes from the model or from an instance variable, so
// the check happens *before* the list is built rather than after
// (ADR-0276). The caller parks the body.
func multiInstanceItems(c *ProcessingContext, d *compiler.MultiInstanceDetail, bodyKey uint64) (items []expr.Value, asked int) {
	ceiling := c.p.iterationCeiling()
	if d.InputCollection != nil {
		v, err := d.InputCollection.Eval(bindInputsChain(c, d.InputCollection.Inputs(), bodyKey))
		if err != nil {
			return nil, 0
		}
		got, ok := expr.AsList(v)
		if !ok {
			return nil, 0
		}
		// The list itself already exists — it came from a variable — but seeding an
		// iteration per element does not, and that is the part that is unbounded.
		if len(got) > ceiling {
			return nil, len(got)
		}
		return got, 0
	}
	if d.Cardinality != nil {
		v, err := d.Cardinality.Eval(bindInputsChain(c, d.Cardinality.Inputs(), bodyKey))
		if err != nil {
			return nil, 0
		}
		if n, ok := expr.AsInt(v); ok && n >= 0 {
			// Before nullList(n), not after: n is whatever the expression produced, and
			// a variable holding a billion is a billion FEEL nulls in one call.
			if n > ceiling {
				return nil, n
			}
			return nullList(n), 0
		}
	}
	return nil, 0
}

// parkOversizedLoop refuses a multi-instance activity that asked for more iterations
// than the budget allows: the body stays activated holding its token, no iteration is
// seeded, and an incident says how many were asked for and what the limit is
// (ADR-0276). Resolving re-evaluates the count, so fixing the data
// — or raising the budget — lets the loop run, and leaving it parks it again.
func parkOversizedLoop(c *ProcessingContext, bodyKey uint64, body *model.ElementInstanceValue, asked int) {
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: body.ProcessInstanceKey,
		ElementInstanceKey: bodyKey,
		ElementId:          body.ElementId,
		RaisedAt:           c.Now(),
		Message:            c.p.tooManyIterationsMessage(asked),
		Reason:             model.IncidentTooManyIterations,
	})
}

// finishMultiInstanceIteration completes one inner iteration (ADR-0077): it collects the
// iteration's output element into the body's output collection (at its own index, so
// the list preserves iteration order regardless of completion order), drops the
// iteration's local scope, and emits Completed — which decrements the body's
// active-child counter. Then it decides how the loop proceeds: a satisfied completion
// condition ends the loop early (cancelling any still-running iterations); otherwise a
// sequential loop seeds the next iteration if one remains, and the body completes once
// the last iteration has drained. An inner never takes an outgoing flow; the body owns it.
func finishMultiInstanceIteration(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	d := cp.MultiInstance(cp.Node(ei.ElementId).MultiInstance)
	bodyKey := ei.FlowScopeKey
	idx := iterationIndex(c, key)
	if d.OutputCollection >= 0 && d.OutputElement != nil {
		val, err := d.OutputElement.Eval(bindInputsChain(c, d.OutputElement.Inputs(), key))
		if err != nil {
			val = expr.Null
		}
		if !setListElement(c, bodyKey, cp.Intern(d.OutputCollection), idx, val) {
			// The collection outgrew its budget on this iteration. The iteration's own
			// work is done and its result is the thing that will not fit, so the
			// iteration stays where it is with the incident on it rather than
			// completing: a loop that carried on would drop this result and every later
			// one, and finish looking successful
			// (ADR-0294).
			return
		}
	}
	// The completion condition — for a standard loop, the loop condition (ADR-0133) —
	// is evaluated over this iteration's scope chain (so it can read loopCounter, the
	// item, and the accumulating output collection at the body) before the iteration's
	// locals are dropped (ADR-0077).
	done, again := false, false
	switch {
	case d.Standard:
		again = standardLoopContinues(c, d, key, int32(idx)+1)
	case d.CompletionCondition != nil:
		v, err := d.CompletionCondition.Eval(bindInputsChain(c, d.CompletionCondition.Inputs(), key))
		done = err == nil && expr.IsTrue(v)
	}
	dropLocalScope(c, key)
	c.AppendElementEvent(key, model.IntentCompleted, *ei)
	if done {
		// Early exit: cancel any iterations still running (a no-op for a sequential loop,
		// where this was the only one live), then complete the body once its scope drains.
		terminateScope(c, ei.ProcessInstanceKey, bodyKey)
		completeScope(c, bodyKey)
		return
	}
	if d.Standard {
		// The condition still holds (and the cap is not reached): run the activity again.
		if again {
			if body := c.GetElementInstance(bodyKey); body != nil {
				// A loop that states no maximum is bounded only by a FEEL condition, which
				// may never turn false. Every SafeLoopCeiling runs it parks with an incident
				// rather than spinning on the partition (ADR-0133, amended): the operator
				// sees why it stopped and resolves it to grant another ceiling's worth. A
				// loop that states its own maximum is governed by that number instead.
				if d.LoopMaximum == 0 && (idx+1)%compiler.SafeLoopCeiling == 0 {
					parkRunawayLoop(c, bodyKey, body, idx+1)
					return
				}
				seedMultiInstanceIteration(c, bodyKey, body, cp, d, idx+1, expr.Null)
				return // the body completes after this next iteration, not yet
			}
		}
	} else if d.Sequential {
		// A loop that got past the budget when it was seeded is under it here too, so
		// the refusal count is not re-examined: an over-budget answer would mean the
		// collection grew mid-loop, and the empty list it yields ends the loop, which
		// is the same thing a shrunk collection does.
		if items, _ := multiInstanceItems(c, d, bodyKey); idx+1 < len(items) {
			if body := c.GetElementInstance(bodyKey); body != nil {
				seedMultiInstanceIteration(c, bodyKey, body, cp, d, idx+1, items[idx+1])
			}
			return // the body completes after this next iteration, not yet
		}
	}
	completeScope(c, bodyKey)
}

// promoteMultiInstanceOutput moves a completed body's output collection up to its
// enclosing scope and drops the body's own locals (the collection plus any per-
// iteration scratch), so only the assembled list escapes (ADR-0077). A no-op for a loop
// with no output collection beyond the scope drop.
func promoteMultiInstanceOutput(c *ProcessingContext, bodyKey uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	d := cp.MultiInstance(cp.Node(ei.ElementId).MultiInstance)
	if d.Standard {
		// A standard loop has no output collection: what its iterations wrote *is* its
		// result, held at the body scope so each round could read the previous one's work
		// (ADR-0133). Promoting all of it to the enclosing scope makes a looping activity
		// leave behind exactly what the same activity would have left running once.
		c.VariablesOfScope(bodyKey, func(v model.VariableValue) {
			if v.Name == LoopCounterVariable {
				return // the parked-run bookkeeping of parkRunawayLoop, not the loop's work
			}
			v.ScopeKey = ei.FlowScopeKey
			c.AppendVariableEvent(model.IntentVariableCreated, v)
		})
		dropLocalScope(c, bodyKey)
		return
	}
	if d.OutputCollection >= 0 {
		if v := c.GetVariable(bodyKey, cp.Intern(d.OutputCollection)); v != nil {
			out := *v
			out.ScopeKey = ei.FlowScopeKey // promote to the parent scope
			// The collection's own budget, not the variable one: it fitted at the body
			// scope, so refusing it one scope up would park a loop for having finished.
			// It fitted because setListElement measured every round against this same
			// budget before recording it. That measure is what keeps the refusal below
			// unreachable — were it reached, the collection would be dropped with the
			// scope and the loop would complete without it (ADR-0296, amended).
			c.appendCollection(model.IntentVariableCreated, out)
		}
	}
	dropLocalScope(c, bodyKey)
}

// iterationIndex reads an inner iteration's 0-based index from its loopCounter (1-based).
func iterationIndex(c *ProcessingContext, key uint64) int {
	if v := c.GetVariable(key, LoopCounterVariable); v != nil {
		if n, err := strconv.Atoi(v.Text); err == nil && n > 0 {
			return n - 1
		}
	}
	return 0
}

// nullList returns a slice of n FEEL nulls — the initial output-collection slots and a
// cardinality loop's (bindingless) items.
func nullList(n int) []expr.Value {
	items := make([]expr.Value, n)
	for i := range items {
		items[i] = expr.Null
	}
	return items
}

// writeList writes a FEEL list value (canonical JSON) into scope under name
// (ADR-0077), unless the serialised collection is past the collection budget — then
// nothing is written and the element owning the scope is parked with an incident
// (ADR-0294). It reports whether the write happened.
//
// The check is on the serialised text rather than before it, and the difference is
// worth stating: the elements are already in memory, so what this bounds is the
// canonical copy and everything downstream of it — the event, the log record, the
// state write, and every later re-serialisation of the same collection. It is not the
// "before the allocation" the iteration budget manages (ADR-0276), because by the
// time a list is being written its elements exist; it is the point past which the
// engine stops making the problem durable.
func writeList(c *ProcessingContext, scope uint64, name string, elems []expr.Value) bool {
	kind, b, text := expr.Classify(expr.ListOf(elems...))
	return c.appendCollection(model.IntentVariableCreated, model.VariableValue{
		ScopeKey: scope, Name: name, Kind: toVarKind(kind), Bool: b, Text: text,
	})
}

// parkOversizedWrite refuses a write whose value is past its budget: nothing is
// written, and an incident on the element that produced it names the variable and both
// sizes (ADR-0294). Resolving the incident does not retry the write: nothing re-runs
// it yet, so resolving raises the same incident again (raiseRefusedWriteAgain, #1123).
//
// The element is the scope's own when the scope is one (a loop's body, a container),
// and otherwise the write's producer, which is the element instance whose processing
// wrote the value (ADR-0219). One of the two always names something an operator can
// act on.
func parkOversizedWrite(c *ProcessingContext, scope uint64, name string, size, ceiling int64) {
	inc := model.IncidentValue{
		ElementInstanceKey: scope,
		RaisedAt:           c.Now(),
		Message:            c.p.tooLargeVariableMessage(name, size, ceiling),
		Reason:             model.IncidentVariableTooLarge,
	}
	if ei := c.GetElementInstance(scope); ei != nil {
		inc.ProcessInstanceKey, inc.ElementId = ei.ProcessInstanceKey, ei.ElementId
	} else if ei := c.GetElementInstance(c.producer); ei != nil {
		inc.ElementInstanceKey = c.producer
		inc.ProcessInstanceKey, inc.ElementId = ei.ProcessInstanceKey, ei.ElementId
	} else {
		inc.ProcessInstanceKey = scope // an instance-root write: the instance is the subject
	}
	c.AppendIncidentEvent(model.IntentIncidentCreated, inc)
}

// parkClearPersonalWrite refuses a write of a declared personal variable that arrived
// readable, and parks an incident naming it (ADR-0314). It mirrors parkOversizedWrite,
// including how it locates the element to attach to, because the two are the same shape:
// the work happened and its *result* is what cannot be written.
func parkClearPersonalWrite(c *ProcessingContext, scope uint64, name string) {
	inc := model.IncidentValue{
		ElementInstanceKey: scope,
		RaisedAt:           c.Now(),
		Message: "the value written to \"" + name + "\" is declared personal (atlas:personal) and arrived in the clear. " +
			"A personal value is enciphered where it enters atlas — a form submission, a worker's result, an operator's write — " +
			"and the engine cannot encipher it, because it holds no key. This write came from a path with no such edge, " +
			"most likely a message payload or an inbound event. Deliver the value through a task or a worker result, " +
			"or stop declaring it personal; then resolve to retry the write",
		Reason: model.IncidentPersonalInTheClear,
	}
	if ei := c.GetElementInstance(scope); ei != nil {
		inc.ProcessInstanceKey, inc.ElementId = ei.ProcessInstanceKey, ei.ElementId
	} else if ei := c.GetElementInstance(c.producer); ei != nil {
		inc.ElementInstanceKey = c.producer
		inc.ProcessInstanceKey, inc.ElementId = ei.ProcessInstanceKey, ei.ElementId
	} else {
		inc.ProcessInstanceKey = scope // an instance-root write: the instance is the subject
	}
	c.AppendIncidentEvent(model.IntentIncidentCreated, inc)
}

// parkMovedDataSubject refuses a write that would change the instance's data subject
// after values were sealed under the previous one, and parks an incident naming it
// (ADR-0314).
func parkMovedDataSubject(c *ProcessingContext, scope uint64, name string) {
	inc := model.IncidentValue{
		ElementInstanceKey: scope,
		RaisedAt:           c.Now(),
		Message: "the write to \"" + name + "\" would change this instance's data subject, and personal values are " +
			"already enciphered under the previous one. Allowing it would split one person's data across two keys, " +
			"so erasing either subject would leave the other half readable. Start an instance with the correct " +
			"data subject instead; resolving this will only retry the same write",
		Reason: model.IncidentDataSubjectMoved,
	}
	if ei := c.GetElementInstance(scope); ei != nil {
		inc.ProcessInstanceKey, inc.ElementId = ei.ProcessInstanceKey, ei.ElementId
	} else if ei := c.GetElementInstance(c.producer); ei != nil {
		inc.ElementInstanceKey = c.producer
		inc.ProcessInstanceKey, inc.ElementId = ei.ProcessInstanceKey, ei.ElementId
	} else {
		inc.ProcessInstanceKey = scope
	}
	c.AppendIncidentEvent(model.IntentIncidentCreated, inc)
}

// parkPersonalOfAnotherSubject refuses a sealed personal value written into a scope whose
// data subject is somebody else, and parks an incident naming it (ADR-0314).
func parkPersonalOfAnotherSubject(c *ProcessingContext, scope uint64, name string) {
	parkForeignSubject(c, scope, "the value written to \""+name+"\" is personal and enciphered for a different "+
		"data subject than the one this scope names. It would still open under its own subject's key, so erasing "+
		"this instance's subject would leave it readable. It most likely reached here through an output mapping "+
		"out of a scope that set its own data subject; keep the data subject the same across the instance "+
		"instead. Resolving this only retries the same write")
}

// parkSubjectOfAnotherPerson is the same refusal from the other side: the data subject
// written to name arrives in a scope already holding a personal value sealed for somebody
// else, which got there as a copy before the subject did (ADR-0314, amended).
func parkSubjectOfAnotherPerson(c *ProcessingContext, scope uint64, name string) {
	parkForeignSubject(c, scope, "the data subject written to \""+name+"\" names a different person than a "+
		"personal value already sealed in this scope. That value arrived as a copy before the subject did — "+
		"seeded by a call activity, or handed out of a subprocess that set its own data subject — and would "+
		"stay readable after erasing the subject named now. Keep the data subject the same across the "+
		"instance instead. Resolving this only retries the same write")
}

// parkForeignSubject parks the incident both refusals share, on the scope's element when
// there is one and on the producing element otherwise, as parkMovedDataSubject does.
func parkForeignSubject(c *ProcessingContext, scope uint64, message string) {
	inc := model.IncidentValue{
		ElementInstanceKey: scope,
		RaisedAt:           c.Now(),
		Message:            message,
		Reason:             model.IncidentPersonalOfAnotherSubject,
	}
	if ei := c.GetElementInstance(scope); ei != nil {
		inc.ProcessInstanceKey, inc.ElementId = ei.ProcessInstanceKey, ei.ElementId
	} else if ei := c.GetElementInstance(c.producer); ei != nil {
		inc.ElementInstanceKey = c.producer
		inc.ProcessInstanceKey, inc.ElementId = ei.ProcessInstanceKey, ei.ElementId
	} else {
		inc.ProcessInstanceKey = scope
	}
	c.AppendIncidentEvent(model.IntentIncidentCreated, inc)
}

// readList reads a stored JSON list variable back into FEEL values; nil if absent or
// not a list.
func readList(c *ProcessingContext, scope uint64, name string) []expr.Value {
	if v := c.GetVariable(scope, name); v != nil && v.Kind == model.VarJSON {
		if elems, ok := expr.AsList(expr.FromStored(expr.KindJSON, false, v.Text)); ok {
			return elems
		}
	}
	return nil
}

// setListElement sets index idx of a stored JSON list variable and writes it back; a
// no-op if idx is out of range (ADR-0077).
// It reports whether the collection was written: an index out of range is nothing to
// write and counts as written, while a collection past its budget is a refusal the
// caller has to act on.
func setListElement(c *ProcessingContext, scope uint64, name string, idx int, val expr.Value) bool {
	kind, b, text := expr.Classify(val)
	if int64(len(text)) > c.p.variableCeiling() {
		// One iteration's own result, measured against the budget for one value: it is
		// a business record, and the collection it joins has its own, larger ceiling
		// (ADR-0294). Refusing here rather than after the round trip means the element
		// that produced it is the one the incident names.
		parkOversizedWrite(c, scope, name, int64(len(text)), c.p.variableCeiling())
		return false
	}
	vk := toVarKind(kind)
	// The collection this element produces, measured against the collection's own
	// budget before the element is recorded. The element event does not carry the list
	// (ADR-0296), so this is the last point at which anything can: the promotion that
	// measures it again when the loop finishes cannot refuse without dropping every
	// result the loop produced, and did exactly that.
	if size, fits := collectionAfter(c, scope, name, idx, expr.FromStored(toExprKind(vk), b, text)); !fits {
		parkOversizedWrite(c, scope, name, size, c.p.collectionCeiling())
		return false
	}
	return c.appendVariableElement(model.VariableValue{
		ScopeKey: scope, Name: name, Index: int32(idx),
		Kind: vk, Bool: b, Text: text,
	})
}

// collectionAfter reports whether the list at (scope, name) still fits the collection
// budget once element idx is el, and, where it does not, the size it would have — the
// size setVariableElement would store when the element event is applied, computed the
// same way. A write that fold ignores — no list there, or an index outside it — fits.
//
// It does not re-serialise the list on the common path. The list as it stands plus
// the element as the list will hold it is an upper bound, since setting an element
// replaces one; only a list within one element of its budget is folded to learn its
// exact size. That is the one case where the difference decides anything, and a bound
// used there would refuse a loop that ends exactly at the budget, which is allowed.
func collectionAfter(c *ProcessingContext, scope uint64, name string, idx int, el expr.Value) (int64, bool) {
	ceiling := c.p.collectionCeiling()
	cur := c.GetVariable(scope, name)
	if cur == nil || cur.Kind != model.VarJSON {
		return 0, true
	}
	_, _, elem := expr.Classify(expr.ListOf(el))
	if int64(len(cur.Text)+len(elem)) <= ceiling {
		return 0, true
	}
	elems, ok := expr.AsList(expr.FromStored(expr.KindJSON, false, cur.Text))
	if !ok || idx < 0 || idx >= len(elems) {
		return 0, true
	}
	elems[idx] = el
	_, _, text := expr.Classify(expr.ListOf(elems...))
	return int64(len(text)), int64(len(text)) <= ceiling
}

// callActivityBehavior runs a call activity: on activation it starts a separate
// process as a child instance (in this partition) seeded with the variables to
// pass in, then parks — it does not complete until the child does. Variables in:
// the input mappings (evaluated generically into this element's local scope on
// activation) plus, when propagateAllParentVariables is on, all the caller's
// instance variables; the mapped locals win on name clash. The child records this
// element instance as its parent so its completion resumes the caller (see
// completeScope / resumeCaller). Variables out are applied there, not here, so the
// generic output-mapping path is skipped for a call activity in
// handleElementCompleting (ADR-0076).
type callActivityBehavior struct{}

func (callActivityBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	cp := c.process(ei.ProcessDefKey)
	detail := cp.CallActivity(cp.Node(ei.ElementId).Detail)
	childDefKey, ok := c.resolveCallTarget(cp.Intern(detail.CalledProcessId))
	if !ok {
		// The called process is not deployed (yet), or a per-server override
		// disabled it or pinned/redirected to a target that is not deployed
		// (ADR-0105). Park — the token stays on the call activity; a
		// deploy-then-retry / incident is a follow-up (ADR-0076).
		return
	}
	// A call activity is an untriggered create: the child would be seeded by
	// startElementsFor at its none starts, or, having none, at every start it has.
	// With several, that runs branches nobody triggered — a product's lifecycle
	// process would provision and deprovision at once — so the child is not created
	// and the token parks on an incident instead (ADR-0426). The check reads the
	// slice the create reads anyway; resolving re-runs this activation, so a target
	// fixed and redeployed meanwhile is called then.
	if child := c.process(childDefKey); child != nil && child.UntriggeredStartAmbiguous() {
		raiseAmbiguousCallIncident(c, key, ei, child)
		return
	}
	var startVars []model.VariableValue
	if detail.PropagateAllParent {
		c.VariablesOfScope(ei.ProcessInstanceKey, func(v model.VariableValue) {
			startVars = append(startVars, v)
		})
	}
	// The input-mapped locals are appended last so they override same-named
	// propagated variables when re-applied to the child (last write wins).
	c.VariablesOfScope(key, func(v model.VariableValue) {
		startVars = append(startVars, v)
	})
	c.AppendCreateChildInstanceCommand(childDefKey, startVars, key)
	// Stays Activated: no Completing until the child instance completes.
}

func (callActivityBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	completeAndTakeFlows(c, key, ei)
}

// raiseAmbiguousCallIncident parks a call activity whose target only its triggers
// can start (ADR-0426). Job-less, like a mockup or gateway incident, so resolving
// it goes through resumeParkedElement and re-runs the activation. The message names
// the target's start events, because what the operator has to decide is which of
// them the caller meant — and a call activity cannot say.
func raiseAmbiguousCallIncident(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue, child *compiler.CompiledProcess) {
	var names strings.Builder
	for i, id := range child.StartEvents() {
		if i > 0 {
			names.WriteString(", ")
		}
		names.WriteString(child.ElementBpmnId(id))
	}
	c.AppendIncidentEvent(model.IntentIncidentCreated, model.IncidentValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: key,
		ElementId:          ei.ElementId,
		RaisedAt:           c.Now(),
		Message: "called process " + child.ProcessId() + " has no none start event and " +
			"several start events (" + names.String() + "); a call activity triggers none " +
			"of them and would run every branch at once — start it through one of its " +
			"triggers, or give it a none start (ADR-0426)",
	})
}

// resumeCaller promotes a completed child instance's variables into its caller and
// resumes the caller's call-activity element (ADR-0076). It is called from
// completeScope when a completing instance has a parent element instance, and is a
// pure function of persisted state (the child's ParentElementInstanceKey, the
// child's variables, the caller's compiled output mappings), so recovery
// reconstructs it identically. A caller already gone (interrupted) is a no-op.
func resumeCaller(c *ProcessingContext, childScope, callerKey uint64) {
	caller := c.GetElementInstance(callerKey)
	if caller == nil {
		return
	}
	callerCp := c.process(caller.ProcessDefKey)
	detail := callerCp.CallActivity(callerCp.Node(caller.ElementId).Detail)
	// What the child leaves in the caller is the call activity's own output, so it is
	// attributed to it and not to whichever element of the *child* was completing when
	// this ran (ADR-0219). Restored before returning rather
	// than deferred: a closure would allocate on the command path (I1).
	prevProducer := c.producer
	c.producer = callerKey
	fits := true
	if detail.PropagateAllChild {
		// All child variables merge into the caller's instance scope.
		c.VariablesOfScope(childScope, func(v model.VariableValue) {
			v.ScopeKey = caller.ProcessInstanceKey
			if !c.AppendVariableEvent(model.IntentVariableCreated, v) {
				fits = false
			}
		})
	} else {
		// Only the output mappings escape: each source is FEEL over the child's
		// variables, promoted to the caller's instance scope.
		for _, m := range callerCp.IOOutputs(caller.ElementId) {
			if !c.AppendVariableEvent(model.IntentVariableCreated, evalMapping(c, callerCp, m, childScope, caller.ProcessInstanceKey)) {
				fits = false
			}
		}
	}
	c.producer = prevProducer
	// A result past the budget was refused with an incident on the call activity.
	// Resuming it anyway would clear that incident with the element and let the caller
	// carry on without the result it called for — and the child is already gone, so
	// nothing would produce it again (ADR-0294).
	if !fits {
		return
	}
	c.AppendElementCommand(callerKey, model.IntentCompleting, *caller)
}

type endEventBehavior struct{}

func (endEventBehavior) OnActivated(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementCommand(key, model.IntentCompleting, *ei)
}

func (endEventBehavior) OnCompleting(c *ProcessingContext, key uint64, ei *model.ElementInstanceValue) {
	c.AppendElementEvent(key, model.IntentCompleted, *ei) // decrements scope's active children
	completeScope(c, ei.FlowScopeKey)                     // completes the scope owner if it drained
}
