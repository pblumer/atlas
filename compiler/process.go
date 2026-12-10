// Package compiler turns a BPMN model into an immutable, integer-indexed
// CompiledProcess (ADR-0004). Element ids become array indices, topology lives
// in shared contiguous arrays, and per-type data lives in detail tables, so the
// runtime hot path is pointer arithmetic with no strings, maps, or locks
// (invariant I5).
//
// This is the minimal target structure plus a programmatic [Builder]. The XML
// parse/resolve/validate front end (compiler.md stages 1–5) is a later
// milestone; the linearized result here is the shape the engine consumes.
package compiler

import (
	"fmt"
	"math/bits"
	"sort"

	"github.com/pblumer/atlas/expr"
	"github.com/pblumer/atlas/expr/feelers"
)

// BpmnType is the kind of a BPMN element. It is stored in element-instance state
// (as uint8) for O(1) behavior dispatch.
type BpmnType uint8

const (
	TypeUnspecified BpmnType = iota
	TypeStartEvent
	TypeEndEvent
	TypeServiceTask
	TypeScriptTask
	TypeBusinessRuleTask
	TypeExclusiveGateway
	TypeTimerCatchEvent
	TypeMessageCatchEvent
	TypeMessageThrowEvent
	TypeTask              // an undefined/manual task: no execution semantics, passes straight through
	TypeParallelGateway   // AND gateway: forks a token onto every outgoing flow, joins by waiting for all incoming
	TypeInclusiveGateway  // OR gateway: forks onto every flow whose condition holds, joins by waiting for all that could still arrive
	TypeMessageStartEvent // a start event that a correlating message instantiates (ADR-0035); at runtime it behaves like a none start (flows straight on)
	TypeConnectorTask     // a service task that delegates to a server-registered worker via the job path (ADR-0036); like a service task it creates a job and waits
	TypeUserTask          // a human task: parks a token, creates a job, waits for a person to complete it via the Tasks app (ADR-0028)
	TypeBoundaryEvent     // a timer/message event attached to a host activity; arms while the host runs and, when it fires, interrupts the host or spawns a parallel token (ADR-0040)
	TypeScriptJobTask     // a script task authored in a general-purpose language (PowerShell, …) that runs via the job path, not inline like a FEEL script task (ADR-0047); like a service task it creates a job and waits
	TypeTimerStartEvent   // a start event that a due timer instantiates on a schedule (duration/date/cycle/cron, ADR-0051); at runtime it behaves like a none start (flows straight on)
	TypeMessageEndEvent   // an end event that publishes a message, then ends the instance (ADR-0052); the send-and-stop counterpart of a message throw event, so it reuses the throw detail table
	TypeSubProcess        // an embedded subprocess: a container that is itself a scope; a token entering it runs its inner start→…→end in a child scope, and it completes when that scope empties (ADR-0074)
	TypeCallActivity      // a call activity: starts a separate process as a child instance, waits for it, then continues; variables pass in/out by mapping (ADR-0076)
	// TypeEventSubProcessStart is a runtime-only element type: the armed trigger of an
	// event subprocess (ADR-0082). No compiled node carries it (the handler compiles as
	// TypeSubProcess); the engine arms one waiting instance per event subprocess in a
	// scope, and its firing activates the handler. It is excluded from the scope's
	// active-child counter so it never blocks scope completion.
	TypeEventSubProcessStart

	TypeSignalCatchEvent // an intermediate catch event that waits for a broadcast signal by name (ADR-0088)
	TypeSignalThrowEvent // an intermediate throw event that broadcasts a signal by name to every waiting catch (ADR-0088)
	TypeSignalEndEvent   // an end event that broadcasts a signal, then ends the instance (ADR-0088); reuses the throw detail table
	TypeSignalStartEvent // a start event that a broadcast signal instantiates (ADR-0088); at runtime it flows straight on like a message start

	TypeErrorEndEvent // an end event that throws an error, ending its scope abnormally and propagating up to the nearest matching handler (ADR-0089); the send-and-stop counterpart of a BPMN error throw

	TypeReceiveTask // an activity that waits for a correlating message, then continues (ADR-0102); the message intermediate catch's semantics in task form, so it accepts boundary events, I/O mappings, and multi-instance

	TypeCompensationThrowEvent // an intermediate throw event that triggers compensation — runs the handlers of completed compensable activities in its scope, or of one named activity (ADR-0103)
	TypeCompensationEndEvent   // an end event that triggers compensation, then ends its scope (ADR-0103); the trigger-and-stop counterpart of a compensation throw, reusing the throw detail table

	TypeCancelEndEvent // an end event inside a transaction that cancels it: compensates the transaction's completed activities in reverse order, then routes out the transaction's cancel boundary (ADR-0108)

	TypeEventBasedGateway // a deferred choice: arms every target catch event (message/timer/signal) at once and takes the branch whose event fires first, cancelling the rest (ADR-0110)

	TypeSendTask // a send task: a job-creating activity identical in execution to a service task (ADR-0112) — it creates a job and waits, reusing ServiceTaskDetail and serviceTaskBehavior; a distinct type only to preserve the send-task identity, like TypeConnectorTask

	TypeTerminateEndEvent // an end event that ends its enclosing flow scope at once (ADR-0116): it terminates every other live token in the scope (cancelling their jobs), then completes the scope — at the root the instance ends, inside a subprocess that subprocess ends and the parent continues. cancelEndEventBehavior minus compensation and the cancel boundary

	TypeMockupTask // a service task simulated by the engine itself (ADR-0120): on activation it writes an optional FEEL result and arms a one-shot timer for a random duration, then completes (or, per a fail probability, raises an incident) — no external worker. A distinct type because its execution (timer-wait, no job) differs from a service task, like TypeConnectorTask.

	TypeEscalationThrowEvent // an intermediate throw event that raises an escalation, propagating up to the nearest matching handler, then continues on its outgoing flow (ADR-0125); the continue-after-throw counterpart of TypeMessageThrowEvent
	TypeEscalationEndEvent   // an end event that raises an escalation, propagating up to the nearest matching handler, then ends its path (ADR-0125); unlike an error end the catch may be non-interrupting and an uncaught escalation is benign (no incident)

	TypeLinkThrowEvent // a link intermediate throw event: a goto to the link catch of the same name in the same scope (ADR-0133). Resolved at compile to a synthetic sequence flow to the catch; runs as a pass-through (no execution semantics of its own)
	TypeLinkCatchEvent // a link intermediate catch event: the landing point of a link throw of the same name (ADR-0133). Reached only via the compile-time synthetic flow; runs as a pass-through, flowing on its real outgoing flow

	TypeConditionalCatchEvent // a conditional intermediate catch event: waits until its boolean FEEL condition over the process's variables becomes true, then flows on (ADR-0137). Arms inert (no subscription) and is driven to Completing by a variable-change re-check; a conditional boundary/event-sub reuses TypeBoundaryEvent/TypeEventSubProcessStart with BoundaryConditional

	TypeAdHocSubProcess // an ad-hoc subprocess: a container scope whose contained activities run on demand, in any order, zero or more times — not driven by sequence flow from a start event (ADR-0138). On entry it activates every entry activity (a contained node with no incoming flow) at once; after each contained activity completes an optional boolean FEEL completion condition is re-evaluated, and the first time it holds the remaining work is cancelled and the ad-hoc completes (else it completes on scope-drain)

	TypeNoneThrowEvent // an intermediate throw event with no event definition: it throws nothing and waits for nothing, and runs as a pass-through. Its whole purpose is the fact it leaves behind — one named point in the instance's history, on the path, where no task sits (ADR-0307; the method's milestone marker, ADR-0305)

	TypeComplexGateway // a complex gateway (ADR-0551 part 2): waits for its activation condition over the tokens on its incoming flows, then consumes one per occupied flow and routes like an inclusive split; it then waits for reset, which the inclusive-join rule decides, and routes again (OMG BPMN 2.0.2 Table 13.5)

	// TypeComplexGatewayReset is a runtime-only element type: one per incoming flow a
	// complex gateway consumed a token from on activation, recording that the gateway
	// is waiting for reset (ADR-0551). No compiled node carries it; it lives on the
	// gateway's node in the gateway's scope, counts as an active child so the scope does
	// not complete while the gateway waits, and is never a token that can arrive anywhere.
	TypeComplexGatewayReset

	// TypeConditionalStartEvent is a start event at the root of a process that starts an
	// instance when its condition over the installation's environment values becomes true
	// (ADR-0582). The engine evaluates it when an
	// environment value changes; at runtime it flows straight on like a signal start.
	TypeConditionalStartEvent

	// numBpmnTypes bounds behavior dispatch tables. Grow as element types land.
	numBpmnTypes = 46
)

// NumBpmnTypes is the size a behavior dispatch table indexed by BpmnType needs.
const NumBpmnTypes = numBpmnTypes

func (t BpmnType) String() string {
	switch t {
	case TypeStartEvent:
		return "StartEvent"
	case TypeEndEvent:
		return "EndEvent"
	case TypeServiceTask:
		return "ServiceTask"
	case TypeScriptTask:
		return "ScriptTask"
	case TypeBusinessRuleTask:
		return "BusinessRuleTask"
	case TypeExclusiveGateway:
		return "ExclusiveGateway"
	case TypeTimerCatchEvent:
		return "TimerCatchEvent"
	case TypeMessageCatchEvent:
		return "MessageCatchEvent"
	case TypeMessageThrowEvent:
		return "MessageThrowEvent"
	case TypeTask:
		return "Task"
	case TypeParallelGateway:
		return "ParallelGateway"
	case TypeInclusiveGateway:
		return "InclusiveGateway"
	case TypeEventBasedGateway:
		return "EventBasedGateway"
	case TypeMessageStartEvent:
		return "MessageStartEvent"
	case TypeConnectorTask:
		return "ConnectorTask"
	case TypeUserTask:
		return "UserTask"
	case TypeBoundaryEvent:
		return "BoundaryEvent"
	case TypeScriptJobTask:
		return "ScriptJobTask"
	case TypeTimerStartEvent:
		return "TimerStartEvent"
	case TypeMessageEndEvent:
		return "MessageEndEvent"
	case TypeSubProcess:
		return "SubProcess"
	case TypeAdHocSubProcess:
		return "AdHocSubProcess"
	case TypeCallActivity:
		return "CallActivity"
	case TypeEventSubProcessStart:
		return "EventSubProcessStart"
	case TypeSignalCatchEvent:
		return "SignalCatchEvent"
	case TypeSignalThrowEvent:
		return "SignalThrowEvent"
	case TypeSignalEndEvent:
		return "SignalEndEvent"
	case TypeSignalStartEvent:
		return "SignalStartEvent"
	case TypeErrorEndEvent:
		return "ErrorEndEvent"
	case TypeReceiveTask:
		return "ReceiveTask"
	case TypeSendTask:
		return "SendTask"
	case TypeCompensationThrowEvent:
		return "CompensationThrowEvent"
	case TypeCompensationEndEvent:
		return "CompensationEndEvent"
	case TypeCancelEndEvent:
		return "CancelEndEvent"
	case TypeTerminateEndEvent:
		return "TerminateEndEvent"
	case TypeMockupTask:
		return "MockupTask"
	case TypeEscalationThrowEvent:
		return "EscalationThrowEvent"
	case TypeEscalationEndEvent:
		return "EscalationEndEvent"
	case TypeLinkThrowEvent:
		return "LinkThrowEvent"
	case TypeLinkCatchEvent:
		return "LinkCatchEvent"
	case TypeConditionalCatchEvent:
		return "ConditionalCatchEvent"
	case TypeComplexGateway:
		return "ComplexGateway"
	case TypeComplexGatewayReset:
		return "ComplexGatewayReset"
	case TypeConditionalStartEvent:
		return "ConditionalStartEvent"
	case TypeNoneThrowEvent:
		return "NoneThrowEvent"
	default:
		return "Unspecified"
	}
}

// CompiledNode is one BPMN element. It stays small; type-specific data lives in
// detail tables referenced by Detail.
type CompiledNode struct {
	ElementId       int32 // == index in nodes[]
	Type            BpmnType
	OutgoingStart   int32 // offset into outgoingFlows
	OutgoingCount   int32
	IncomingCount   int32 // number of sequence flows targeting this node (a parallel join waits for all)
	FlowScope       int32 // ElementId of enclosing scope, -1 = process root
	Detail          int32 // index into the matching detail table, -1 if none
	BoundaryStart   int32 // offset into boundaryEvents (the node ids of events attached to this activity)
	BoundaryCount   int32 // number of boundary events attached (0 for a non-host node)
	DataOutStart    int32 // offset into dataOutAssocs (the data-output associations of this activity)
	DataOutCount    int32 // number of data-output associations (0 for a node with none)
	DataInStart     int32 // offset into dataInAssocs (the data-input associations of this activity)
	DataInCount     int32 // number of data-input associations (0 for a node with none)
	IOInStart       int32 // offset into ioInputs (the zeebe:ioMapping inputs of this activity)
	IOInCount       int32 // number of input mappings (0 for a node with none)
	IOOutStart      int32 // offset into ioOutputs (the zeebe:ioMapping outputs of this activity)
	IOOutCount      int32 // number of output mappings (0 for a node with none)
	ScopeStartStart int32 // offset into scopeStarts (the start events nested directly in this subprocess)
	ScopeStartCount int32 // number of nested start events (0 for a non-subprocess node)
	MultiInstance   int32 // index into multiInstances, -1 if this node is not a multi-instance loop (ADR-0077)
	EventSub        int32 // index into eventSubProcesses, -1 if this subprocess is not event-triggered (ADR-0082)
	EventSubStart   int32 // offset into eventSubs (the event-subprocess handler nodes nested directly in this scope)
	EventSubCount   int32 // number of event subprocesses in this scope (0 for a node that hosts none)
	Transaction     bool  // this subprocess is a <transaction>: it may hold a cancel end event and host a cancel boundary (ADR-0108)
	// Wizard is atlas:wizard on an embedded subprocess, WizardNone on every other node
	// (ADR-0449). It sits in the padding after Transaction, so the node does not grow.
	Wizard WizardKind
	// CompensationHandler marks an isForCompensation activity some compensation boundary
	// links to (ADR-0103). The engine reads it when such a handler finishes, to release a
	// compensation throw waiting for it (ADR-0508).
	// It too sits in the padding after Transaction, so the node does not grow.
	CompensationHandler bool
	// ConditionalOut marks an activity with an outgoing sequence flow that carries a
	// condition or is the activity's default flow: when it completes it decides which
	// flows get a token instead of taking all of them
	// (ADR-0574). Computed once at compile time, so an
	// activity without such a flow completes exactly as before and pays nothing for the
	// rule (I1, I5). It fills the last byte of the padding after Transaction, so the
	// node does not grow.
	ConditionalOut bool
	Lane           int32 // index into lanes, -1 if this node is in no lane; organizational metadata with no execution effect (ADR-0121)
}

// WizardKind says whether, and for whom, an embedded subprocess is a wizard: one
// sitting of one filler, walked user task by user task (ADR-0449). The engine runs a
// wizard exactly like any other subprocess. What the mark changes is how the API
// carries a filler from one step to the next, and who may fill the steps.
type WizardKind uint8

const (
	WizardNone     WizardKind = iota // an ordinary subprocess, or not a subprocess at all
	WizardInternal                   // atlas:wizard="internal": signed-in fillers
	WizardPublic                     // atlas:wizard="public": the anonymous filler of a public start link
)

// String names the kind as the model writes it.
func (k WizardKind) String() string {
	switch k {
	case WizardInternal:
		return "internal"
	case WizardPublic:
		return "public"
	default:
		return ""
	}
}

// LaneDetail is one BPMN lane: an organizational partition of the process's flow nodes with no
// execution semantics (ADR-0121). Name is the interned lane label; Parent is the index of the
// enclosing lane in a nested laneSet (-1 for a top-level lane), so a node's full lane path can be
// walked leaf-to-root for display.
type LaneDetail struct {
	Name   int32 // interned lane name → index, -1 if unnamed
	Parent int32 // index into lanes of the enclosing lane, -1 for a top-level lane
}

// CompiledFlow is a sequence flow between two nodes. Condition is the compiled
// FEEL guard its source evaluates to decide whether to take this flow (nil =
// unconditional); Default marks the flow taken when no other is. The source that
// reads them is an exclusive, inclusive or complex gateway, or an activity
// (CompiledNode.ConditionalOut).
type CompiledFlow struct {
	Id        int32
	Source    int32 // ElementId
	Target    int32 // ElementId
	Condition *expr.Compiled
	Default   bool
}

// ServiceTaskDetail is the per-service-task data a behavior needs at runtime.
type ServiceTaskDetail struct {
	JobType int32 // interned string → index, local to this compiled process
	Retries int32
	// globalJobType is JobType translated into the engine-wide job-type index space
	// by [CompiledProcess.ResolveJobTypes] at deploy time, or jobTypeUnresolved when
	// the process was never resolved. It exists because JobType is interned *per
	// process* while the activatable-job index is engine-wide, so the same local
	// index means different job types in two definitions and a worker subscribing by
	// it would be handed the wrong work (ADR-0007). Unexported: only resolution may
	// set it, and [ServiceTaskDetail.GlobalJobType] is how a behavior reads it.
	globalJobType int32
}

// jobTypeUnresolved marks a service task whose job type has not been translated
// into the engine-wide index space. It is deliberately not 0 — 0 is the DMN job
// type, so a zero value would silently hand every unresolved service task to the
// DMN worker.
const jobTypeUnresolved int32 = -1

// GlobalJobType is the job type a job created for this task must carry: the
// engine-wide index when the process has been resolved, and otherwise the locally
// interned one, which is what a compiled process used before resolution existed
// and keeps a standalone process (a test, the conformance runner) behaving as it
// always did.
func (d *ServiceTaskDetail) GlobalJobType() int32 {
	if d.globalJobType == jobTypeUnresolved {
		return d.JobType
	}
	return d.globalJobType
}

// ScriptTaskDetail is the per-script-task data a behavior needs at runtime: a
// FEEL expression compiled once at deploy time (ADR-0008/0015) and the name of
// the variable its result is written to.
type ScriptTaskDetail struct {
	Expr      *expr.Compiled
	ResultVar string
}

// CallActivityDetail is the per-call-activity data a behavior needs at runtime: the
// bpmn process id of the process to start as a child instance (interned), the
// binding that picks its version (latest vs this deployment), and whether variables
// propagate wholesale in and out (Zeebe's propagateAll flags — when off, only the
// activity's input/output mappings pass variables, giving an isolated child)
// (ADR-0076). The called def key is resolved at deploy/runtime, not compiled here.
type CallActivityDetail struct {
	CalledProcessId    int32 // interned bpmn process id of the called process
	Binding            DecisionBinding
	PropagateAllParent bool // pass all caller variables into the child (default true)
	PropagateAllChild  bool // return all child variables to the caller (default true)
}

// SafeLoopCeiling is how many runs a standard loop that states no loopMaximum gets
// before the engine stops it and raises an incident (ADR-0133, amended). It is a
// safety net for the one construct that can spin on its own — a FEEL loop condition
// that never turns false — not a semantic limit: a loop that states its own
// loopMaximum is bounded by that number alone, however large, because the author said
// it out loud and the deploy validated it. The engine enforces the ceiling; the
// compiler names it in the loop.unbounded warning, so both read the same number.
const SafeLoopCeiling = 1000

// LoopCounterVariable is the name of the 1-based per-iteration counter a loop binds
// into each round's own scope (ADR-0077/ADR-0133, matching Zeebe). The engine writes
// it and reads it back to know which round just finished, so it is the engine's name
// to own inside a loop: the deploy refuses a model that maps onto it there
// (loop.counter-mapping), and both sides name it from here rather than repeating the
// string.
const LoopCounterVariable = "loopCounter"

// MultiInstanceDetail is the per-multi-instance-activity data a behavior needs at
// runtime (ADR-0077). A multi-instance activity runs its node N times — once per
// element of InputCollection (a FEEL list), or Cardinality times — as inner element
// instances scoped under a body. InputElement (interned, -1 if none) is the local
// variable each iteration binds to its item; the standard loopCounter (1-based) is
// bound alongside it. Each iteration's OutputElement (a FEEL over its variables, nil
// if none) is appended to the OutputCollection (interned, -1 if none) list promoted
// to the parent when the loop completes. CompletionCondition (nil if none) is a FEEL
// early-exit evaluated after each iteration. Sequential runs one iteration at a time;
// parallel (the default) seeds them all at once. Exactly one of InputCollection or
// Cardinality is set — the deploy is refused otherwise.
//
// Standard marks the other BPMN loop marker, <standardLoopCharacteristics> — the
// loop (circular arrow) icon (ADR-0133). It shares this struct because it shares the
// runtime: a standard loop is a sequential loop whose iteration set is not a
// collection but a condition, so it has no InputCollection, Cardinality,
// InputElement, or OutputCollection, and is driven instead by LoopCondition (nil
// means "repeat until LoopMaximum"), TestBefore (check the condition before the first
// iteration — a while loop; else a repeat-until that always runs at least once), and
// LoopMaximum (a hard iteration cap; 0 means uncapped). At least one of LoopCondition
// and LoopMaximum is set — the deploy is refused otherwise, since a loop with neither
// has no way to end.
type MultiInstanceDetail struct {
	InputCollection     *expr.Compiled // FEEL list to iterate; nil when Cardinality is used
	Cardinality         *expr.Compiled // FEEL count; nil when InputCollection is used
	InputElement        int32          // interned per-iteration variable name, -1 if none
	OutputCollection    int32          // interned result-list variable name, -1 if none
	OutputElement       *expr.Compiled // FEEL per-iteration contribution, nil if none
	CompletionCondition *expr.Compiled // FEEL early-exit, nil if none
	Sequential          bool           // one iteration at a time (else parallel)
	Standard            bool           // a <standardLoopCharacteristics> loop (ADR-0133)
	TestBefore          bool           // standard loop: check the condition before iteration 1
	LoopCondition       *expr.Compiled // standard loop: FEEL repeat-while, nil if none
	LoopMaximum         int32          // standard loop: iteration cap, 0 = uncapped
}

// DecisionInputMapping is one explicit input to a DMN decision: the decision's
// input name (Target) fed by a FEEL expression (Source) evaluated over the
// process instance's variables at evaluation time. It is the variable-driven
// replacement for a business rule task's static inputs (ADR-0014): the source
// expression is compiled once at deploy time (invariant I5) and the DMN worker
// evaluates it off the hot path against live variables, so a decision routes on
// real instance data.
type DecisionInputMapping struct {
	Target string         // the decision input name this value binds to
	Source *expr.Compiled // FEEL expression evaluated over instance variables
}

// BusinessRuleTaskDetail is the per-business-rule-task data a behavior needs at
// runtime. A business rule task delegates to a DMN decision, evaluated off the
// hot path by the temis engine (ADR-0014). Like a service task it runs as a job,
// so it carries a JobType (a reserved DMN sentinel) the in-process DMN worker
// subscribes to; DecisionId names the decision to evaluate.
//
// Its inputs come from two layers the worker merges: Inputs is an interned JSON
// object of static constant inputs (a literal base), and InputMappings are the
// variable-driven inputs — FEEL expressions evaluated over the instance's
// variables, which override a static input of the same name. ResultVar, if set,
// is the process variable the decision's result is written back into on job
// completion (the output mapping); -1 if the task discards its result.
//
// Worker selects the evaluation locus (ADR-0050): -1 (the default) means the
// decision is evaluated locally by the embedded temis library (ADR-0014); a set
// Worker is the interned name of a server-registered temis worker that
// evaluates the decision centrally, and the task then carries the temis
// job type instead of the local DMN job type.
type BusinessRuleTaskDetail struct {
	JobType       int32 // interned reserved job type (DMN local, or temis worker) → index
	DecisionId    int32 // interned DMN decision id → index
	Inputs        int32 // interned JSON object of static inputs → index, -1 if none
	ResultVar     int32 // interned result-variable name → index, -1 if none
	Connector     int32 // interned temis worker name → index, -1 = local (in-engine)
	Retries       int32
	Binding       DecisionBinding        // how the decision model is resolved (ADR-0063)
	Version       int32                  // the decision version a BindingVersion task names; 0 otherwise
	InputMappings []DecisionInputMapping // variable-driven inputs, evaluated off the hot path
	// Rows, when set, makes the task evaluate its decision once per record of a file
	// rather than once (ADR-0548); nil for an ordinary business rule task.
	Rows *DecisionRows
}

// DecisionRows is a business rule task over a file (ADR-0548): the decision is
// evaluated once per record of a document, in one job, and the task completes with a
// summary and a result document instead of one decision's outputs. It is authored as
// <atlas:rowsFrom> on the task and read only by the in-process DMN worker, never on
// the run loop, so its fields are plain values rather than interned indices.
type DecisionRows struct {
	// Source is the process variable holding the reference to the document to read, or a
	// dotted path to a field inside one ("benutzer.document").
	Source string
	// Delimiter is the CSV field separator, one character; empty means ",".
	Delimiter string
	// HasHeader says the file's first record names its columns.
	HasHeader bool
	// Columns names the fields of a record, in file order when there is no header row,
	// or picks and orders them by header name when there is one. Empty with a header
	// row means every column, named by its header.
	Columns []string
	// ValidOutput is the decision output that says whether a record is valid; for a
	// decision with a single boolean output it may be left empty.
	ValidOutput string
	// FailureSample is how many failing records the summary carries in its
	// variable; the rest are in the result document.
	FailureSample int32
}

// The defaults and the ceiling of a business rule task over a file (ADR-0548).
const (
	DefaultRowsValidOutput   = "valid"
	DefaultRowsFailureSample = 200
	MaxRowsFailureSample     = 10000
)

// DecisionBinding selects which DMN model version a local business rule task
// evaluates against (ADR-0063). It mirrors Camunda's zeebe:calledDecision
// bindingType. It applies only to local decisions; a central (worker) decision
// resolves through its worker, so Binding is ignored when Worker is set.
type DecisionBinding int32

const (
	// BindingLatest evaluates the newest deployed version of the decision (the
	// default, matching Camunda). It is zero so an unset binding means "latest".
	// When "newest" is settled depends on the deployment's binding policy: when the
	// job is worked for a definition deployed from ADR-0423
	// on, at deploy time for one deployed under ADR-0319.
	BindingLatest DecisionBinding = iota
	// BindingDeployment evaluates the decision snapshotted with this process's own
	// deployment (the ADR-0014 behavior): pinned and reproducible.
	BindingDeployment
	// BindingVersion evaluates the one deployed version of the decision the task
	// names (atlas:version), resolved to its decision deployment when the process is
	// deployed (ADR-0423).
	BindingVersion
	// BindingVersionTag is Camunda's `versionTag` binding, which Atlas does not
	// support: a version cannot carry a tag here. It is kept apart rather than read
	// as latest, so the deploy can refuse it instead of running whatever is newest;
	// a definition already deployed with it keeps evaluating the newest version, as
	// it always has.
	BindingVersionTag
)

// String renders a binding as the lower-case token used on the wire and in the
// Modeler (`bindingType`): "latest" or "deployment". Any unknown value is
// reported verbatim so a drift is visible rather than silently mapped to latest.
func (b DecisionBinding) String() string {
	switch b {
	case BindingLatest:
		return "latest"
	case BindingDeployment:
		return "deployment"
	case BindingVersion:
		return "version"
	case BindingVersionTag:
		return "versionTag"
	default:
		return fmt.Sprintf("DecisionBinding(%d)", int32(b))
	}
}

// UserTaskDetail is the per-user-task data a behavior needs at runtime. A user
// task parks a token and creates a job like a service task; the "worker" is a
// person using the Tasks app (ADR-0028). Assignee and CandidateGroups are
// interned strings from the zeebe:assignmentDefinition extension (-1 if unset).
type UserTaskDetail struct {
	JobType int32
	Retries int32
	Name    int32 // interned element name (the task's human title) → index, -1 if unset
	// Assignee and CandidateGroups are the literal halves of the assignment: the
	// interned strings the model wrote, or -1 when it wrote an expression instead.
	Assignee        int32
	CandidateGroups int32
	// AssigneeExpr and CandidateGroupsExpr are the other half: a FEEL expression
	// the model wrote with a leading "=", evaluated when the task activates and
	// frozen into the job-created event, exactly as the due date below is
	// (ADR-0318). Nil when the model wrote a
	// literal or nothing.
	//
	// The two are exclusive by construction — a value is one or the other — and a
	// reader must consult the expression first: the literal is -1 whenever an
	// expression is present, so reading only the literal silently yields an
	// unassigned task, which is what happened before this existed.
	AssigneeExpr        *expr.Compiled
	CandidateGroupsExpr *expr.Compiled
	FormId              int32 // interned form id bound via zeebe:formDefinition → index, -1 if unset (ADR-0028)
	// AnsweredByLink is atlas:answeredBy="link": whoever holds the link a mail task
	// carries for this task may complete it through its form, beside anybody it is
	// assigned to (ADR-0523).
	AnsweredByLink bool
	// Priority is the task's static importance from zeebe:priorityDefinition
	// (default 50, Camunda's convention); higher sorts first in the inbox.
	Priority int32
	// DueDateNanos is the ISO-8601 duration (from zeebe:taskSchedule dueDate),
	// in nanoseconds, after which the task is due — relative to its creation, so
	// the absolute due instant is frozen when the job is created (ADR-0051).
	// 0 means the task has no due date.
	DueDateNanos int64
}

// ConnectorTaskDetail is the per-connector-task data a behavior needs at runtime.
// A task delegates to a server-registered worker evaluated off the
// hot path by a job worker (ADR-0036). Like a service task it runs as a job, so
// it carries a JobType (a reserved worker sentinel) the in-process worker
// worker subscribes to, and Worker names the server-registered worker to
// resolve at runtime. The JobType also selects which Worker Type this is, and
// thus which of the kind-specific fields below are populated:
//
//   - clio "write-events" (JobType == ClioWriteJobType): Worker names the
//     server-registered clio instance; Subject and EventType are the interned clio
//     coordinates the appended event lands under. The event body is what the task's
//     zeebe:ioMapping inputs map, or — for a task with none — every variable it sees
//     (ADR-0174).
//   - clio "query" (JobType == ClioQueryJobType): Worker names the clio
//     instance; the task reads projected state or runs a stored query and writes
//     the result into ResultVar. Either ClioQuery (a run_query query string) is set
//     — then the worker runs that query — or Subject (with the optional ReduceSpec
//     projection) is set — then the worker reads get_state for that subject.
//   - clio "read" (JobType == ClioReadJobType): Worker names the clio instance;
//     Subject is the subject whose events are read (up to Limit, 0 = the worker's
//     default) into ResultVar as a JSON array.
//   - HTTP REST (JobType == RestJobType): Method and Url are the interned request
//     method (e.g. "POST") and the full endpoint URL authored in the model
//     (ADR-0067, revising ADR-0036 for REST); a method that carries one gets the body
//     described below; ResultVar, if set, is the process variable the JSON response is
//     written back into on completion.
//   - SharePoint (JobType == SharePointJobType for create-item,
//     SharePointOpsJobType for every other operation): Worker names the
//     server-registered SharePoint provider; SharePointOp is the operation, Site
//     addresses the site, List the list or document library, and the SharePoint*
//     fields below the rest of what the operation takes (all literal-or-FEEL); what
//     Graph returned is written into ResultVar when set (ADR-0141, amended).
//   - BMC Remedy (JobType == RemedyJobType): Worker names the server-registered
//     Remedy instance; RemedyForm and RemedyFields are the form and the entry's field
//     values (literal-or-FEEL) an incident/entry is created with through the AR System
//     REST API; ResultVar, if set, receives the created entry's id (ADR-0106).
//   - Google Sheets (JobType == GoogleSheetsJobType): Connector names the Worker whose
//     Google credential the server holds; SheetsOp is the spreadsheet operation and
//     the Sheets* fields below are the values and the shape it takes; ResultVar, if
//     set, receives what Google returned.
//   - Jira (JobType == JiraJobType): Worker names the server-registered Jira
//     instance; JiraOp is the issue-tracker operation and the Jira* fields below are
//     the values it takes (all literal-or-FEEL); ResultVar, if set, receives what Jira
//     returned (ADR-0201).
//   - Discord (JobType == DiscordJobType): Connector names the configured Discord
//     Worker whose bot token the server holds; DiscordOp is the chat operation and the
//     Discord* fields below are the values it takes (all literal-or-FEEL); ResultVar,
//     if set, receives what Discord returned (ADR-0258).
//   - web scrape (JobType == WebScrapeJobType): Url is the model-authored page to
//     fetch (literal-or-FEEL, like REST); ScrapeSelector is the CSS selector whose
//     matches are extracted; ScrapeAttribute names the HTML attribute to read from
//     each match (-1 → each match's text content); ResultVar receives the extracted
//     values as a JSON array (ADR-0118). With ScrapeFields set, the selector picks
//     items instead and each match becomes an object of those fields
//     (ADR-0231).
//
// Unused fields for a given kind are -1 (Intern maps that back to ""); Limit is 0
// when unset. No kind carries its body in the detail: where a payload is a variable
// scope — the clio event body, the REST request body, the SCIM body with no body
// variable named — it is the task's zeebe:ioMapping inputs, or everything the task
// sees when it maps none (ADR-0174).
type ConnectorTaskDetail struct {
	JobType    int32 // interned reserved worker job type → index
	Connector  int32 // interned worker name → index, -1 if not a clio task
	Subject    int32 // interned clio target subject → index, -1 if unused
	EventType  int32 // interned clio event type → index, -1 if not a clio write task
	ClioQuery  int32 // interned clio run_query query string → index, -1 if unused
	ReduceSpec int32 // interned clio get_state reduce-spec name → index, -1 if unused
	Limit      int32 // clio read_events limit, 0 = the worker's default
	Method     int32 // interned HTTP method → index, -1 if not a REST task
	ResultVar  int32 // interned REST/clio result variable name → index, -1 if none
	// Url is the request endpoint, Headers and Query the request headers and query
	// parameters a REST task adds (ADR-0067). Each value is literal or a FEEL
	// expression evaluated over the instance's variables at call time (the
	// Camunda-style fx toggle) — see RestExpr. Url is the zero RestExpr for a
	// non-REST (clio) task; Headers/Query are then nil. Auth is an interned JSON
	// object describing the request's authentication —
	// {"type","username","apiKeyName","secretRef"} — where secretRef names a
	// server-side secret (ADR-0041), never the value; -1 when unauthenticated.
	Url     RestExpr
	Headers []RestKV
	Query   []RestKV
	Auth    int32
	Retries int32
	// Mail worker fields (JobType == MailJobType, ADR-0079). Worker (above)
	// names the server-registered mail provider; the message is authored in the
	// model as literal-or-FEEL values evaluated over the instance's variables at
	// send time. To and Bcc/Cc are comma-separated recipient lists; From overrides
	// the provider's default sender; MailSubject and Body are the message, and
	// BodyHTML is its optional HTML half (sent as multipart/alternative beside Body,
	// or alone as text/html). Each is the zero RestExpr for a non-mail task. Cc/Bcc/
	// From/BodyHTML are also zero when a mail task omits them.
	To          RestExpr
	Cc          RestExpr
	Bcc         RestExpr
	From        RestExpr
	MailSubject RestExpr
	Body        RestExpr
	BodyHTML    RestExpr
	// MailSubjectTmpl, BodyTmpl and BodyHTMLTmpl are set in place of the literal in
	// MailSubject, Body and BodyHTML when the task switched templating on and the value
	// uses the template language (ADR-0487). The worker renders them
	// over the scope's variables, escaping what a placeholder inserts into the HTML
	// body; nil means the RestExpr beside it is the value, as it always was.
	MailSubjectTmpl *feelers.Template
	BodyTmpl        *feelers.Template
	BodyHTMLTmpl    *feelers.Template
	// Mailbox fields (JobType == MailJobType, ADR-0438). MailOp is the
	// operation, "" being send — every mail task authored before mailboxes existed.
	// MailFolder is the folder a list reads, MailMessage the message an operation
	// addresses and MailDestination where a move files it, each literal-or-FEEL.
	// MailMaxResults is a list's effective cap, written here by the compiler so the
	// runtime interprets nothing (I5); MailIncludeBody and MailUnreadOnly are literal
	// flags. ResultVar (above) receives what list, get and move answer.
	MailOp          string
	MailFolder      RestExpr
	MailMessage     RestExpr
	MailDestination RestExpr
	MailMaxResults  int32
	MailIncludeBody bool
	// MailIncludeHTML is a get's includeBody="html": the HTML body is read as well
	// (ADR-0489).
	MailIncludeHTML bool
	MailUnreadOnly  bool
	// The documents half (ADR-0478). MailAttachment is
	// the attachment get-attachment and export-attachment address, literal-or-FEEL;
	// MailAllowedTypes the media types the task accepts, normalized here (I5); MailStore
	// the S3 Worker an export puts the document into — a literal name, so the deploy
	// check can see it — and MailBucket and MailKey where in it.
	MailAttachment   RestExpr
	MailAllowedTypes []string
	MailStore        string
	MailBucket       RestExpr
	MailKey          RestExpr
	// CSV worker fields (JobType == CsvImportJobType, ADR-0139). CsvSource is the
	// interned name of the process variable holding the raw CSV text (-1 → the
	// default "csvText"); CsvResult the variable the parsed rows are written to
	// (-1 → "rows"); CsvDelimiter the field delimiter (-1 → ","); CsvHasHeader
	// whether the first row is a header; CsvColumns the interned field names (empty →
	// derive them from the header row). Each is the zero value for a non-CSV task and
	// is read only by the in-process CSV worker, which the runner dispatches by the
	// CSV job type alone.
	CsvSource    int32
	CsvResult    int32
	CsvDelimiter int32
	CsvHasHeader bool
	CsvColumns   []int32
	// CsvFormat is the interned file format ("csv" | "fixed-width" | "avp"; interned
	// "" is csv, which is what every model authored before formats existed) and
	// CsvOperation the direction ("read" | "write"; interned "" is read). CsvWidths
	// holds each column's character width for a fixed-width file, positionally
	// alongside CsvColumns (ADR-0139, amended).
	CsvFormat    int32
	CsvOperation int32
	CsvWidths    []int32
	// CsvCorrections and CsvDrop are the interned names of apply-corrections' input
	// variables (the corrected records; the line numbers to drop, -1/"" for none), and
	// CsvDocumentName the interned name of the file it writes (ADR-0548, S2).
	CsvCorrections  int32
	CsvDrop         int32
	CsvDocumentName int32
	// SharePoint worker fields (JobType == SharePointJobType or SharePointOpsJobType,
	// ADR-0141, amended). Worker (above) names the server-registered SharePoint
	// provider (its Graph base and OAuth credential live server-side). SharePointOp is
	// the interned operation ("create-item" for every model authored before
	// operations existed), and it decides which of the rest are populated; the
	// compiler refuses a value on an operation that does not use it.
	//
	// Site addresses the site (a Graph site id, a host and path, or the site's URL)
	// and List the list an item operation acts on — or, for a file operation, the
	// document library, which SharePoint keeps as a list too; empty there means the
	// site's default library. Fields are column values: what an item is created or
	// updated with, or the properties an uploaded file is given. SharePointItemID
	// addresses one list item and SharePointPath one file or folder inside the
	// library. SharePointContent is what an upload writes, in the form
	// SharePointEncoding names. SharePointFilter and SharePointSelect are a listing's
	// OData filter and the columns a read returns; SharePointPageToken resumes a
	// listing where an earlier page stopped.
	//
	// SharePointEncoding and SharePointMaxResults are compiled structure rather than
	// authored values, with their defaults already applied, so the runtime interprets
	// nothing (I5). Each RestExpr is a literal-or-FEEL value evaluated over the
	// variables the task sees at call time; all are the zero value for a
	// non-SharePoint task. ResultVar (above), if set, receives what Graph returned.
	Site                 RestExpr
	List                 RestExpr
	Fields               []RestKV
	SharePointOp         int32
	SharePointItemID     RestExpr
	SharePointPath       RestExpr
	SharePointContent    RestExpr
	SharePointEncoding   int32
	SharePointFilter     RestExpr
	SharePointSelect     RestExpr
	SharePointPageToken  RestExpr
	SharePointMaxResults int32
	// SharePointQuotaGB and SharePointWarnPct are what set-site-quota sets: the storage
	// in gigabytes and the share of it, in percent, at which SharePoint warns (ADR-0141,
	// amended 2026-11-04).
	SharePointQuotaGB RestExpr
	SharePointWarnPct RestExpr
	// Remedy worker fields (JobType == RemedyJobType, ADR-0106). Worker (above)
	// names the server-registered BMC Remedy instance; ResultVar (above), if set,
	// receives the created entry's id. RemedyForm is the Remedy form the entry is
	// created in (literal-or-FEEL, the zero RestExpr for a non-remedy task);
	// RemedyFields are the entry's field values as name/literal-or-FEEL pairs, evaluated
	// over the instance's variables at call time (nil for a non-remedy task).
	RemedyForm   RestExpr
	RemedyFields []RestKV
	// Web-scrape worker fields (JobType == WebScrapeJobType, ADR-0118/0190).
	// Url (above) is the model-authored document to fetch. HTML uses ScrapeSelector
	// (literal-or-FEEL) and optional ScrapeAttribute. ScrapeFormat is compiled from
	// format=html|rss|atom; its zero value is HTML so models compiled before ADR-0190
	// keep their semantics. ScrapeMaxItems is the deterministic first-N bound (0 =
	// unlimited). Feed modes return structured entries and never inspect selector or
	// attribute at runtime.
	//
	// ScrapeFields, when non-empty, changes what one HTML match *is*: the selector
	// picks items and every match becomes an object carrying these fields, each read
	// by its own field-relative selector and attribute (ADR-0231).
	// A field list and ScrapeAttribute are mutually exclusive. ScrapeAbsoluteLinks
	// resolves href/src reads against the fetched document's final URL (HTML only);
	// ScrapePlainText strips markup from a feed entry's description (feeds only).
	ScrapeSelector      RestExpr
	ScrapeAttribute     int32
	ScrapeFormat        WebScrapeFormat
	ScrapeMaxItems      int32
	ScrapeFields        []ScrapeField
	ScrapeAbsoluteLinks bool
	ScrapePlainText     bool
	// User-provisioning worker fields (JobType == UserConnectorJobType, ADR-0123).
	// UserOp is the interned operation ("create" | "set-password" | "disable").
	// UserName identifies the account; UserEmail/UserDisplayName/UserRoles/UserPassword
	// are the create/update values — each a literal-or-FEEL value evaluated over the
	// instance's variables at call time. Each is the zero value for a non-user task and
	// is read only by the in-process user-provisioning worker, which the runner
	// dispatches by the user job type alone. There is no Worker and no credential:
	// the worker mutates the internal user store directly, gated to the system project.
	UserOp int32
	// Shop send task fields (JobType == ShopJobType, ADR-0429 §4). ShopMode is what the
	// task does ("outcome": state how the command this instance carries ended);
	// ShopAction the product action's key and ShopOutcome the ending it states. All
	// three are literals fixed at deploy (I5): the publish check reads them to know
	// that every action is answered, which a value computed at runtime would hide.
	ShopMode    string
	ShopAction  string
	ShopOutcome string
	// ShopProduct, ShopOrder and ShopPosition say which position a `command` task
	// acts on: the product is a literal fixed at deploy, the order and the position
	// literal-or-FEEL values evaluated over the instance's variables when the task
	// runs. ShopResultVar, when set, receives the command id the act was asked under.
	ShopProduct   string
	ShopOrder     RestExpr
	ShopPosition  RestExpr
	ShopResultVar string
	// ShopCatalog, ShopRecipient and ShopAnswers belong to an `order` task
	// (ADR-0520): the catalogue whose newest release the order
	// is placed against, a literal fixed at deploy; the recipient's account id and the
	// answers to the products' forms ({product: {field: value}}), literal-or-FEEL
	// values evaluated when the task runs. ShopProduct then names the product ordered
	// and ShopResultVar receives the order's id.
	ShopCatalog     string
	ShopRecipient   RestExpr
	ShopAnswers     RestExpr
	UserName        RestExpr
	UserEmail       RestExpr
	UserDisplayName RestExpr
	UserRoles       RestExpr
	UserPassword    RestExpr
	// SCIM worker fields (JobType == ScimJobType, ADR-0153). ScimBaseURL is the
	// service provider's SCIM v2 base endpoint and ScimResource the resource-type path
	// segment ("Users"/"Groups") — each a literal-or-FEEL value evaluated over the
	// instance's variables at call time. ScimOp is the interned operation
	// ("create"|"get"|"replace"|"patch"|"delete"|"search"), which the worker maps to an
	// HTTP method. ScimResourceID addresses a single resource (get/replace/patch/
	// delete); ScimFilter is the SCIM filter for a search. ScimBody is the interned name
	// of the process variable holding the create/replace/patch payload (interned "" →
	// the whole variable scope, mirroring REST). Each is the zero value for a non-SCIM
	// task; ResultVar (above) receives the JSON response and Auth (above) the
	// bearer/basic/apiKey credential reference. Read only by the in-process SCIM worker.
	ScimBaseURL    RestExpr
	ScimResource   RestExpr
	ScimOp         int32
	ScimResourceID RestExpr
	ScimFilter     RestExpr
	ScimBody       int32
	// LDAP worker fields (JobType == LdapJobType, ADR-0154). LdapURL is the server
	// (ldap://host:389 or ldaps://host:636) and LdapBindDN the bind identity — each a
	// literal-or-FEEL value evaluated over the instance's variables at call time.
	// LdapBindSecret is the interned name of the server-side secret holding the bind
	// password (interned "" → an anonymous bind); LdapStartTLS upgrades a plain
	// connection with STARTTLS. LdapOp is the interned operation
	// ("search"|"add"|"modify"|"add-values"|"delete-values"|"delete"|
	// "modify-password"). LdapDN is the target entry
	// (add/modify/delete/modify-password); LdapBaseDN/LdapFilter/LdapScope (interned
	// "base"|"one"|"sub") address a search. LdapEntryVar is the interned name of the
	// process variable holding the add/modify attribute object; LdapNewPassword is the
	// modify-password value. Each is the zero value for a non-LDAP task; ResultVar
	// (above) receives a search's entries as a JSON array. Read only by the in-process
	// LDAP worker.
	LdapURL         RestExpr
	LdapBindDN      RestExpr
	LdapBindSecret  int32
	LdapStartTLS    bool
	LdapOp          int32
	LdapDN          RestExpr
	LdapBaseDN      RestExpr
	LdapFilter      RestExpr
	LdapScope       int32
	LdapEntryVar    int32
	LdapNewPassword RestExpr
	// LdapPageSize and LdapMaxEntries bound a search (ADR-0154, amended). The compiler
	// writes the effective value here — the default when the model authored none — so
	// the runtime interprets nothing (I5); 0 means unbounded, which a model asks for
	// explicitly. LdapClientCertSecret is the interned name of the secret holding a
	// PEM certificate+key bundle for a TLS client-certificate bind (interned "" →
	// none); with no bind DN it authenticates by SASL EXTERNAL.
	LdapPageSize         int32
	LdapMaxEntries       int32
	LdapClientCertSecret int32
	// LdapSelect is a search's interned attribute selection ("cn,mail"; "" for the
	// server's default set). LdapAsDocument writes the search into a CSV document
	// named LdapDocumentName (interned) instead of into the result variable
	// (docs/planning/ad-search-as-document.md, S3).
	LdapSelect       int32
	LdapAsDocument   bool
	LdapDocumentName int32
	// SOAP worker fields (JobType == SoapJobType, ADR-0165). SoapEndpoint is the
	// web-service URL (from the WSDL's soap:address) — a literal-or-FEEL value evaluated
	// over the instance's variables at call time. SoapOp is the interned operation name,
	// used for diagnostics and as the default SOAPAction. SoapAction is the SOAPAction
	// header value (literal-or-FEEL; the interned SoapOp is used when it evaluates to
	// empty). SoapBody is the literal-or-FEEL XML payload placed inside the envelope's
	// <soap:Body> — the operation's request element, typically FEEL-interpolated with the
	// instance's variables. SoapVersion is the interned protocol version ("1.1"|"1.2"),
	// which selects the envelope namespace and how the action is carried. Each is the zero
	// value for a non-SOAP task; ResultVar (above) receives the parsed response body and
	// Auth (above) the bearer/basic/apiKey credential reference. Read only by the
	// in-process SOAP worker.
	SoapEndpoint RestExpr
	SoapOp       int32
	SoapAction   RestExpr
	SoapBody     RestExpr
	SoapVersion  int32
	// Active Directory worker fields (JobType == AdJobType, ADR-0166). AdURL is the
	// server (ldaps://host:636) and AdBindDN the bind identity — literal-or-FEEL values.
	// AdBindSecret is the interned name of the server-side bind-password secret (interned
	// "" → anonymous); AdStartTLS upgrades a plain connection. AdOp is the interned
	// operation ("create-user"|"set-password"|"enable"|"disable"|"add-group-member"|
	// "remove-group-member", "update-attributes", "move", "delete", "create-group",
	// "search").
	// AdDN is the target user or group entry; AdMemberDN is the
	// member added/removed for the group operations; AdEntryVar is the interned name of
	// the process variable holding the create-user attribute object; AdNewPassword is the
	// set-password value. Each is the zero value for a non-AD task. Read only by the
	// in-process AD worker.
	AdURL         RestExpr
	AdBindDN      RestExpr
	AdBindSecret  int32
	AdStartTLS    bool
	AdOp          int32
	AdDN          RestExpr
	AdMemberDN    RestExpr
	AdEntryVar    int32
	AdNewPassword RestExpr
	// AdNewDN is the move operation's target distinguished name (literal-or-FEEL): the
	// entry's new place in the tree, new relative name, or both — a mover in a
	// directory *is* a DN change, so one value expresses all three.
	AdNewDN RestExpr
	// Read fields, shared by the two AD operations that read a subtree instead of
	// acting on one entry: "sync" (a DirSync delta) and "search" (what is there now).
	// AdBaseDN is the base the read starts from and AdFilter narrows it —
	// literal-or-FEEL values. AdMaxEntries caps the result (0 = the worker's
	// default), and ResultVar (above) receives it.
	//
	// AdScope is the interned search scope ("base"|"one"|"sub", interned "" → -1 for
	// every other operation); a sync authors none, because AD answers DirSync only for
	// the whole subtree. AdCookieVar is the interned name of the variable holding the
	// sync's opaque resume cookie, which the operation reads *and writes back* so a
	// loop carries itself forward, and AdObjectSecurity sets the DirSync flag that
	// lets an account without the replication right read the changes it can see.
	AdBaseDN         RestExpr
	AdFilter         RestExpr
	AdScope          int32
	AdCookieVar      int32
	AdMaxEntries     int32
	AdObjectSecurity bool
	// AdAttributes is the entry of create-user/-group/-contact and update-attributes
	// authored inline: a JSON template compiled to one FEEL context, evaluated by the
	// worker at handoff, and the zero RestExpr when the task names AdEntryVar instead
	// (the compiler requires exactly one). Because the worker evaluates it, it may read
	// a variable the process declares personal (ADR-0314) — which an entry the engine
	// had to build in a variable never could (ADR-0166, amended 2026-11-03).
	//
	// AdSelect is a search's interned attribute selection ("cn,mail", -1 for none: the
	// server's default set). AdFoundVar is the interned name of the variable that
	// receives a search's found on its own (-1 for none), so a gateway can branch on a
	// boolean while the result variable — names, DNs — is declared personal.
	AdAttributes RestExpr
	AdSelect     int32
	AdFoundVar   int32
	// AdAsDocument makes a search write its entries into a CSV document, one row per
	// entry, rather than into the result variable; AdDocumentName is the interned file
	// name (docs/planning/ad-search-as-document.md).
	AdAsDocument   bool
	AdDocumentName int32
	// Generic SQL worker fields (JobType == SqlJobType, ADR-0173). Worker
	// (above) names the database the *worker* is configured for — a SQL task carries
	// no address and no credential, because the DSN never enters the engine. SqlOp is
	// the interned operation ("query"|"query-one"|"execute").
	//
	// SqlStatement is the interned SQL text, and it is an interned string rather than
	// a RestExpr on purpose: a RestExpr could hold a FEEL expression, and a statement
	// assembled from process data is an injection with no quoting bug required. Data
	// reaches the statement only through SqlParamsVar — the interned name of the
	// process variable whose value is bound to the statement's placeholders (a JSON
	// array binds positionally, an object binds by name). SqlMaxRows caps a query's
	// result set (0 = the worker's default); exceeding it fails the job rather than
	// truncating, since a short result set is a wrong answer. ResultVar (above)
	// receives the rows, the single row, or the affected count.
	//
	// Each is the zero value for a non-SQL task. No in-process worker reads these:
	// they are resolved onto the job and read by a worker (ADR-0164/0168).
	SqlOp        int32
	SqlStatement int32
	SqlParamsVar int32
	SqlMaxRows   int32
	// SqlAsDocument writes a query's rows into a CSV document named SqlDocumentName
	// (interned) instead of into the result variable; SqlMaxRows is then the document
	// form's cap, 0 for none but the document limit
	// (docs/planning/ad-search-as-document.md, S3).
	SqlAsDocument   bool
	SqlDocumentName int32
	// Microsoft Entra ID worker fields (JobType == EntraJobType, ADR-0172).
	// Worker (above) names the tenant the *worker* is configured for; a task
	// carries no tenant id and no client secret, because they never enter the engine.
	// EntraConnector, when its Expr is non-nil, resolves that tenant name at runtime
	// instead — a literal-or-FEEL value (e.g. "=tenant") for a process that serves
	// more than one tenant. It overrides Worker at resolve time; Worker then
	// still holds the authored text ("=tenant") for introspection. Only entra offers
	// this, because it is worker-only and no deploy-time credential lookup keys off a
	// fixed worker name (ADR-0172).
	// EntraOp is the interned lifecycle operation ("create-user"|"get-user"|
	// "update-user"|"delete-user"|"enable"|"disable"|"add-group-member"|
	// "remove-group-member"). EntraUserID and EntraGroupID are literal-or-FEEL values
	// addressing the user (a UPN or object id) and the group. EntraAttributesVar is
	// the interned name of the process variable holding the directory properties for
	// create-user and update-user; ResultVar (above) receives what Graph returned.
	//
	// EntraFilter, EntraSelect, EntraPageSize and EntraMaxUsers configure list-users
	// and are zero on every other operation, which the compiler enforces rather than
	// ignores — except EntraSelect, which get-user and get-group also take, because
	// Graph's default property set leaves out what a process may need to read
	// (ADR-0172, amended). EntraFilter is a literal-or-FEEL OData $filter and EntraSelect
	// the interned $select projection. EntraPageSize is the $top asked of each request
	// (0 leaves Graph its own page size) and EntraMaxUsers caps what may reach the
	// result variable (0 is unbounded); the compiler has already applied the defaults,
	// so the runtime interprets nothing (I5). EntraSearch is a literal-or-FEEL $search
	// term and EntraAdvanced asks for Graph's advanced query support; a search sets
	// the flag on its own, because Graph offers no other way to run one.
	//
	// Each is the zero value for a non-Entra task. No in-process worker reads these:
	// they are resolved onto the job and read by a worker (ADR-0164/0168).
	EntraOp            int32
	EntraConnector     RestExpr // literal-or-FEEL tenant name; when Expr != nil it overrides Worker at resolve time
	EntraUserID        RestExpr
	EntraGroupID       RestExpr
	EntraNewPassword   RestExpr // reset-password's new secret (literal-or-FEEL), zero otherwise
	EntraAttributes    RestExpr // inline attributes JSON compiled to a FEEL context, zero when a variable is named instead
	EntraAttributesVar int32
	EntraFilter        RestExpr
	EntraSelect        int32
	EntraPageSize      int32
	EntraMaxUsers      int32
	EntraSearch        RestExpr
	EntraAdvanced      bool
	// EntraDeltaLink resumes a change-tracking query (delta-users, delta-groups): a
	// literal-or-FEEL value naming the @odata.deltaLink a previous run returned, empty
	// (a fresh full enumeration) on the first run. It is the zero RestExpr on every
	// other operation, which the compiler enforces (ADR-0172).
	EntraDeltaLink RestExpr
	// EntraKeep is the interned keep predicate of a delta query: the filter the Worker
	// applies to each page before it answers, so only matching objects leave it
	// (ADR-0553). The compiler has parsed it and held its fields
	// against EntraSelect; the Worker parses it again because a job carries text. -1
	// when the task keeps everything, and on every other operation.
	EntraKeep int32
	// Directory-file worker fields (JobType == LdifJobType, ADR-0171). LdifFormat
	// is the interned file format ("ldif" | "dsml") and LdifOperation the direction
	// ("read" | "write"). LdifSource is the interned name of the variable holding the
	// file text (read) or the entries (write); LdifResult the variable receiving the
	// entries (read) or the rendered file (write).
	//
	// Unlike the text-file worker there is no default format: a file is LDIF or it
	// is DSML, and guessing from the bytes is how a malformed file becomes a
	// plausible-looking empty result.
	LdifFormat    int32
	LdifOperation int32
	LdifSource    int32
	LdifResult    int32
	// Jira worker fields (JobType == JiraJobType, ADR-0201).
	// Worker (above) names the server-registered Jira instance — its base URL and
	// credential live in the managed worker store and the vault, never in a model.
	// JiraOp is the interned operation ("create-issue"|"get-issue"|"update-issue"|
	// "transition-issue"|"add-comment"|"assign-issue"|"search"|"search-users"), and it
	// decides which of the rest are populated; the compiler refuses a value on an
	// operation that does not use it, so a field can never be quietly ignored at call
	// time.
	//
	// JiraIssue addresses one issue by key or id (every operation but create and the two
	// searches). JiraProject, JiraIssueType, JiraSummary and JiraDescription are the
	// created issue's core fields — summary and description also carry an update.
	// JiraTransition names the workflow transition to perform, by id or by the name
	// shown in Jira; JiraComment is a comment body (its own operation, and optionally
	// alongside a transition); JiraAssignee is the account the issue is handed to.
	// JiraJQL is an issue search's query and JiraQuery an account search's term — a
	// fragment of a display name or an address, which JiraProject may restrict to the
	// accounts one project can assign. JiraMaxResults caps what either search may land in
	// the result variable — the compiler has already applied the default, so the runtime
	// interprets nothing (I5).
	//
	// JiraFields are extra issue fields as name/literal-or-FEEL pairs (create, update
	// and transition), which is how a custom field or a field this worker does not
	// name is set. Each RestExpr is a literal-or-FEEL value evaluated over the
	// variables the task sees at call time; all are the zero value for a non-Jira task.
	// ResultVar (above) receives what Jira returned, for the operations that return
	// anything.
	JiraOp          int32
	JiraIssue       RestExpr
	JiraProject     RestExpr
	JiraIssueType   RestExpr
	JiraSummary     RestExpr
	JiraDescription RestExpr
	JiraTransition  RestExpr
	JiraComment     RestExpr
	JiraAssignee    RestExpr
	JiraJQL         RestExpr
	JiraQuery       RestExpr
	JiraMaxResults  int32
	JiraFields      []RestKV
	// Google Sheets fields (JobType == GoogleSheetsJobType,
	// ADR-0235). Connector (above) names the Worker — the field
	// keeps that name because the BPMN attribute it is read from does; its credential
	// lives in the Worker store and the vault, never in a model. SheetsOp is the interned operation ("create-spreadsheet"|
	// "add-sheet"|"read-range"|"write-range"|"append-row"|"clear-range"|"delete-sheet"|
	// "delete-spreadsheet"), and it decides which of the rest are populated; the
	// compiler refuses a value on an operation that does not use it, so a field can
	// never be quietly ignored at call time.
	//
	// SheetsID addresses the spreadsheet (every operation but create). SheetsTab is a
	// tab title — the tab added or deleted, or the first tab of a new file — and
	// SheetsRange the A1 range the four cell-level operations act on, which may name
	// its own sheet ("Anträge!A2:F"). SheetsTitle and SheetsFolder are a new
	// spreadsheet's name and the Drive folder it is moved into. SheetsValues is what
	// the two writing operations write: one literal-or-FEEL value whose result is a
	// list of rows, a list of objects, or one row of cells.
	//
	// SheetsColumns, SheetsInput and SheetsHeader are compiled structure rather than
	// authored values, because each decides the *shape* of a call rather than its
	// content, and a shape that differed per token would not be one. SheetsColumns
	// names the fields and their order a list of objects is projected through;
	// SheetsInput is the interned value-input mode ("user"|"raw", already defaulted so
	// the runtime interprets nothing, I5); SheetsHeader makes a read answer with
	// objects keyed by the range's first row instead of raw rows.
	//
	// Each RestExpr is a literal-or-FEEL value evaluated over the variables the task
	// sees at call time; all are the zero value for a non-Sheets task. ResultVar
	// (above) receives what Google returned, for the operations that return anything.
	SheetsOp      int32
	SheetsID      RestExpr
	SheetsTab     RestExpr
	SheetsRange   RestExpr
	SheetsTitle   RestExpr
	SheetsFolder  RestExpr
	SheetsValues  RestExpr
	SheetsColumns []string
	SheetsInput   int32
	SheetsHeader  bool
	// Discord fields (JobType == DiscordJobType, ADR-0258). Connector
	// (above) names the configured Discord Worker — the field keeps that name because
	// the BPMN attribute it is read from does; its bot token lives in the Worker store
	// and the vault, never in a model. DiscordOp is the interned operation
	// ("send-message"|"edit-message"|"delete-message"|"get-message"|"list-messages"|
	// "create-thread"), and it decides which of the rest are populated; the compiler
	// refuses a value on an operation that does not use it, so a field can never be
	// quietly ignored at call time.
	//
	// DiscordChannel addresses the channel every operation acts in — a thread is a
	// channel in Discord, so replying in one is a send addressing the thread's id
	// rather than an operation of its own. DiscordMessage addresses one message (the
	// three that act on one, and optionally create-thread, where naming a message is
	// what hangs the thread under it instead of starting a standalone one).
	// DiscordContent is a message body and DiscordName a new thread's title.
	//
	// DiscordAfter is a list's lower bound: the message id to read after. It is
	// exclusive and Discord orders by id, so a process can page a channel forward
	// without re-reading what it already has. DiscordMaxResults caps what a list may
	// return, already defaulted by the compiler so the runtime interprets nothing (I5).
	//
	// DiscordFields are extra request-body properties as name/literal-or-FEEL pairs,
	// each keeping the JSON shape its value had — how a model reaches embeds,
	// allowed_mentions or components without this type naming every property Discord
	// will ever add. They are merged last, so a model can override what the worker
	// composed.
	//
	// Each RestExpr is a literal-or-FEEL value evaluated over the variables the task
	// sees at call time; all are the zero value for a non-Discord task. ResultVar
	// (above) receives what Discord returned, for the operations that return anything.
	DiscordOp         int32
	DiscordChannel    RestExpr
	DiscordMessage    RestExpr
	DiscordContent    RestExpr
	DiscordName       RestExpr
	DiscordAfter      RestExpr
	DiscordMaxResults int32
	DiscordFields     []RestKV
	// AI task fields (JobType == AiTaskJobType, ADR-0256). Connector (above) names the
	// agent Worker holding the endpoint, the credential and the wire format;
	// a task carries none of those, because a provider is configured and not authored.
	//
	// AgentModel is the interned language model to ask, -1 when the task names none
	// and inherits the Worker's configured default. It is authored rather than
	// configured for the same reason a decision id or a REST URL is: it says what the
	// step does, not how the deployment reaches anything, and a process wanting a
	// small model for a classification and a strong one for the advice beside it
	// should not need two Workers over one string.
	//
	// AgentPrompt is the question — a literal-or-FEEL value evaluated over the
	// variables the task sees at call time — and ResultVar (above) receives the
	// answer. There is no tool list: a step with tools is the ad-hoc container
	// (ADR-0253), not this.
	AgentModel  int32
	AgentPrompt RestExpr
	// AgentLimits is the ai task's authored timeout for its one call
	// (ADR-0566); its run bounds are a container's and stay zero.
	AgentLimits AgentLimits
	// AgentOutputs are the fields the task's answer must carry, in the order they were
	// authored; empty means the answer is free text. AgentOutputProblems is what was
	// wrong with the declarations (ADR-0567).
	AgentOutputs        []AgentOutput
	AgentOutputProblems []string
	// Object-store fields (JobType == S3JobType, ADR-0442).
	// Connector (above) names the configured S3 Worker — the field keeps that name
	// because the BPMN attribute it is read from does; its access key lives in the
	// Worker store and the vault, never in a model. S3Op is the interned operation
	// ("put-object"|"get-object"|"head-object"|"list-objects"|"copy-object"|
	// "delete-object"|"presign-get"|"presign-put"), and it decides which of the rest are
	// populated; the compiler refuses a value on an operation that does not use it, so a
	// field can never be quietly ignored at call time.
	//
	// S3Bucket addresses the bucket every operation acts in and S3Key the one object the
	// seven object-level operations address — a listing has no key, because it addresses
	// S3Prefix instead. S3Content is the document a put writes and S3ContentType what
	// those bytes are, which a presigned upload also *binds*: a client using that URL
	// must send the same type.
	//
	// S3Prefix, S3Delimiter, S3StartAfter and S3MaxKeys are a listing's shape — what to
	// match, how to roll it up at a separator, where to resume from, and how much to
	// answer with. S3SourceBucket and S3SourceKey are what a copy copies from, which is
	// how a document moves between prefixes without its bytes entering this process.
	// S3ExpiresIn is a presigned URL's lifetime in seconds.
	//
	// S3Encoding, S3MaxKeys and S3ExpiresIn are compiled structure rather than authored
	// values, because each decides the shape of a call rather than its content and a
	// shape that differed per token would not be one; the compiler has already applied
	// their defaults, so the runtime interprets nothing (I5). S3Metadata are extra
	// request headers as name/literal-or-FEEL pairs — user metadata under
	// x-amz-meta-<name>, or an x-amz-* header sent as itself, which is how a model
	// reaches server-side encryption or a storage class.
	//
	// Each RestExpr is a literal-or-FEEL value evaluated over the variables the task
	// sees at call time; all are the zero value for a non-S3 task. ResultVar (above)
	// receives what the store returned, for the operations that return anything.
	S3Op           int32
	S3Bucket       RestExpr
	S3Key          RestExpr
	S3Content      RestExpr
	S3ContentType  RestExpr
	S3Encoding     int32
	S3Prefix       RestExpr
	S3Delimiter    RestExpr
	S3StartAfter   RestExpr
	S3MaxKeys      int32
	S3SourceBucket RestExpr
	S3SourceKey    RestExpr
	S3ExpiresIn    int32
	S3Metadata     []RestKV
	// Exchange fields (JobType == ExchangeJobType, ADR-0462).
	// Connector (above) names the configured Exchange Worker, and ExchangeConnector
	// carries it as literal-or-FEEL when a model picks the organization at runtime, as
	// Entra's does. ExchangeOp is the interned operation — a row of
	// connector/exchange/catalog — and ExchangeCmdlet the interned Get- cmdlet of the
	// generic read, the empty name on every other operation.
	//
	// ExchangeParameters is the authored parameter object, compiled from the model's
	// JSON template to one FEEL context at deploy (I5); ExchangeParametersVar names the
	// variable holding the object instead. At most one is set. ExchangeMaxResults bounds
	// a listing — compiled structure, with its default already applied — and is zero on
	// every other operation. ResultVar (above) receives what the cmdlet returned.
	ExchangeConnector     RestExpr
	ExchangeOp            int32
	ExchangeCmdlet        int32
	ExchangeParameters    RestExpr
	ExchangeParametersVar int32
	ExchangeMaxResults    int32

	// SharePoint Server fields (JobType == SharePointServerJobType,
	// ADR-0540). SharePointServerOp is the interned operation —
	// a row of connector/sharepointserver/catalog — and SharePointServerParameters the
	// authored parameter object, compiled from the model's JSON template to one FEEL
	// context at deploy (I5).
	SharePointServerOp         int32
	SharePointServerParameters RestExpr
	// Teams Phone fields (JobType == TeamsPhoneJobType, ADR-0463).
	// Connector (above) names the configured tenant; its app certificate lives with the
	// worker, never in a model. TeamsPhoneOp is the interned operation
	// ("resolve-users"|"ensure-resource-account"|"ensure-call-queue"|
	// "ensure-auto-attendant"|"remove-auto-attendant"|"remove-call-queue"|
	// "remove-resource-account"), and TeamsPhoneArgs its values keyed by attribute name:
	// the authored ones literal-or-FEEL, the static settings literals the compiler
	// validated and defaulted. The compiler refuses a value the operation does not use,
	// so none is quietly ignored at call time. All are the zero value for a non-Teams
	// task; ResultVar (above) receives the operation's answer.
	TeamsPhoneOp   int32
	TeamsPhoneArgs []RestKV
	// Google Contacts fields (JobType == GoogleContactsJobType,
	// ADR-0476). Connector (above) names the configured address
	// book, and GoogleContactsConnector carries it as literal-or-FEEL when a model picks
	// the account at runtime. GoogleContactsOp is the interned operation — a row of
	// connector/googlecontacts/catalog. ContactID, Query, Field and Group are the
	// literal-or-FEEL values the operation takes; GoogleContactsContact is the authored
	// contact object compiled from the model's JSON template to one FEEL context at
	// deploy (I5), and GoogleContactsContactVar names the variable holding it instead.
	// GoogleContactsMaxResults bounds a listing, with its default applied, and is zero on
	// every other operation. All are the zero value for a task of another kind.
	GoogleContactsConnector  RestExpr
	GoogleContactsOp         int32
	GoogleContactsContactID  RestExpr
	GoogleContactsQuery      RestExpr
	GoogleContactsField      RestExpr
	GoogleContactsGroup      RestExpr
	GoogleContactsContact    RestExpr
	GoogleContactsContactVar int32
	GoogleContactsMaxResults int32
	// CardDAV fields (JobType == CardDAVJobType, ADR-0490): Google
	// Contacts' fields, for the CardDAV Worker Type's own task. Connector (above) names
	// the configured address book, and CardDAVConnector carries it as literal-or-FEEL.
	// CardDAVOp is the interned operation — a row of connector/carddav/catalog.
	// CardDAVContact is the authored contact object compiled to one FEEL context at
	// deploy (I5), and CardDAVContactVar names the variable holding it instead.
	// CardDAVMaxResults bounds a listing, with its default applied, and is zero on every
	// other operation. All are the zero value for a task of another kind.
	CardDAVConnector  RestExpr
	CardDAVOp         int32
	CardDAVContactID  RestExpr
	CardDAVQuery      RestExpr
	CardDAVField      RestExpr
	CardDAVGroup      RestExpr
	CardDAVContact    RestExpr
	CardDAVContactVar int32
	CardDAVMaxResults int32
	// Calendar fields (JobType == CalendarJobType, ADR-0552).
	// Connector (above) names the configured calendar account, and CalendarConnector
	// carries it as literal-or-FEEL. CalendarOp is the interned operation — a row of
	// connector/calendar/catalog. CalendarInput is the authored input object, the
	// operation's contract input, compiled to one FEEL context at deploy (I5). All are
	// the zero value for a task of another kind.
	CalendarConnector RestExpr
	CalendarOp        int32
	CalendarInput     RestExpr
	// wikiwikibangbang fields (JobType == WikiwikibangbangJobType,
	// ADR-0498). Connector (above) names the configured wiki,
	// and WikiConnector carries it as literal-or-FEEL. WikiOp is the interned operation —
	// a row of connector/wikiwikibangbang/catalog. WikiProperties is the authored
	// properties object compiled to one FEEL context at deploy (I5), and
	// WikiPropertiesVar names the variable holding it instead. A literal WikiBlocks is
	// the JSON array the compiler checked. WikiMaxResults bounds a query, with its
	// default applied, and is zero on every other operation. All are the zero value for a
	// task of another kind.
	WikiConnector     RestExpr
	WikiOp            int32
	WikiItem          RestExpr
	WikiSpace         RestExpr
	WikiItemType      RestExpr
	WikiParent        RestExpr
	WikiTitle         RestExpr
	WikiProperties    RestExpr
	WikiPropertiesVar int32
	WikiMatchField    RestExpr
	WikiLabels        RestExpr
	WikiText          RestExpr
	WikiBlocks        RestExpr
	WikiTransition    RestExpr
	WikiComment       RestExpr
	WikiQuery         RestExpr
	// WikiImportConnector is the import connector a connector operation steers
	// (ADR-draft-wiki-import-connector), literal-or-FEEL.
	WikiImportConnector RestExpr
	WikiMaxResults      int32
	// Atlas report fields (JobType == AtlasReportJobType, ADR-0555 §3). Connector
	// (above) names the configured Atlas server, and AtlasReportConnector carries it as
	// literal-or-FEEL. AtlasReportOp is the interned operation — a row of
	// connector/atlasreport/catalog. AtlasReportInput is the authored input object
	// compiled to one FEEL context at deploy (I5), nil when the task authored none. All
	// are the zero value for a task of another kind.
	AtlasReportConnector RestExpr
	AtlasReportOp        int32
	AtlasReportInput     RestExpr
	// MCP task fields (JobType == MCPJobType, ADR-0568). Connector (above)
	// names the configured MCP Worker — the server; McpConnector is that name as an
	// expression when the task computes it. McpTool is the interned name of the one tool
	// the task calls, McpInput its arguments as a FEEL context, and McpTimeoutNanos how
	// long the call may take, 0 for the worker's own bound.
	McpConnector    RestExpr
	McpTool         int32
	McpInput        RestExpr
	McpTimeoutNanos int64
}

// MockupTaskDetail is the per-mockup-task data the engine reads to simulate a
// service task itself (ADR-0120), instead of dispatching a job to an external
// worker. On activation the behavior arms a one-shot timer for a
// random duration in [MinNanos, MaxNanos] and, if Expr is set, evaluates it over
// the instance's variables and writes the result into ResultVar (the input→output
// "script", e.g. a simulated REST response). When the timer fires the task
// completes — unless the fail draw selects failure, in which case a job-less
// incident is raised with FailMessage.
//
// The random duration and the fail decision are derived deterministically from
// the frozen timer key at command time (never re-drawn on replay), so no new
// nondeterministic source enters the engine (invariant I6). FailPerMillion is the
// failure probability scaled to parts-per-million (0 = never fail, 1_000_000 =
// always) so the whole decision stays integer-pure across live and replay.
type MockupTaskDetail struct {
	MinNanos       int64          // minimum simulated duration in nanoseconds
	MaxNanos       int64          // maximum simulated duration in nanoseconds (>= MinNanos)
	ResultVar      string         // result-variable name, "" if none (a raw string, like ScriptTaskDetail.ResultVar)
	Expr           *expr.Compiled // FEEL result expression compiled at deploy time (I5), nil if none
	FailPerMillion int32          // failure probability in parts-per-million, 0..1_000_000
	FailMessage    string         // incident message on a simulated failure, "" for a default
	// ErrorCode, when non-empty, makes a simulated failure throw a BPMN error with this
	// code (caught by a matching error boundary/event subprocess, ADR-0089) instead of
	// raising an incident — so business error paths, not just technical ones, are
	// exercisable. Empty keeps the incident behavior.
	ErrorCode string
}

// RestExpr is a REST worker field value that is either a literal string
// (Expr == nil, use Literal) or a FEEL expression evaluated over the instance's
// variables at call time (Expr != nil), compiled once at deploy time (invariant
// I5, ADR-0008/0067). It backs the modeler's fx toggle: a model value with a
// leading '=' is an expression, otherwise a literal.
type RestExpr struct {
	Literal string
	Expr    *expr.Compiled
}

// Assignment is what a model wrote for a user task's assignee or its candidate
// groups: a literal name, or a FEEL expression to evaluate when the task
// activates. It is a type rather than two strings so the compiler cannot build a
// user task while forgetting that one of them was an expression — which is
// precisely the defect this shape was introduced to make impossible.
type Assignment struct {
	Literal string
	Expr    *expr.Compiled
}

// RestKV is a named REST field value (one request header or query parameter): its
// Name and a value that may be literal or a FEEL expression.
type RestKV struct {
	Name string
	Val  RestExpr
}

// ScrapeField is one named field of a structured HTML scrape
// (ADR-0231): Name is the key the extracted value
// gets in the item's object, Selector an optional CSS selector evaluated *within* the
// matched item (-1 → the item element itself), and Attribute the optional attribute
// read from the element it resolves to (-1 → that element's text). All three are
// interned structural literals, never FEEL: a field list is the result's shape, and a
// shape that varies per instance is not a shape.
type ScrapeField struct {
	Name      int32
	Selector  int32
	Attribute int32
}

// ScriptJobTaskDetail is the per-script-job-task data a behavior needs at
// runtime. Unlike the inline FEEL script task (ScriptTaskDetail), a job script is
// authored in a general-purpose language (PowerShell first; Python/JavaScript
// later) and runs off the hot path in a job worker, exactly as a business rule
// task delegates to the DMN worker (ADR-0047). Like a service task it runs as a
// job, so it carries a JobType — a reserved per-language sentinel (e.g.
// PwshJobType) the in-process script worker subscribes to. Language is the
// interned language name (which also selects the worker/interpreter), Source is
// the interned script text (compiled/validated no further at deploy time — an
// interpreter runs it, invariant I5 keeps only interning and validation off the
// runtime path), and ResultVar is the process variable the script's result is
// written back into on job completion.
type ScriptJobTaskDetail struct {
	JobType   int32 // interned reserved per-language script job type → index
	Language  int32 // interned script language (e.g. "powershell") → index
	Source    int32 // interned script source text → index
	ResultVar int32 // interned result-variable name → index
	Retries   int32
}

// TimerCatchDetail is the per-timer-intermediate-catch-event data: the compiled
// schedule that decides when the waiting token continues. A catch fires once, so
// only duration and date schedules reach here — a cycle is a compile error
// (ADR-0054).
type TimerCatchDetail struct {
	Schedule TimerSchedule
}

// TimerStartDetail is the per-timer-start-event data: the compiled schedule that
// the engine arms at deploy time and consults to compute each due date (ADR-0051).
type TimerStartDetail struct {
	Schedule TimerSchedule
}

// MessageDetail is the per-message-event data a behavior needs at runtime,
// shared by the message intermediate catch and throw events. MessageName is the
// message's name (a subscription matches on it); CorrelationKey is the FEEL
// expression compiled once at deploy time (ADR-0015) that each side evaluates
// over its own variables to produce the correlation key (ADR-0020).
type MessageDetail struct {
	MessageName    string
	CorrelationKey *expr.Compiled
	// SingletonStart marks a message *start* event as one-per-correlation-key: while
	// an instance started with a given key is live, another correlating message starts
	// no duplicate (ADR-0094). Only meaningful on a message start event; ignored on
	// catch/throw/end. Default false keeps ADR-0035's start-per-message behavior.
	SingletonStart bool
}

// SignalDetail is the per-signal-event data a behavior needs at runtime, shared by the
// signal intermediate catch, throw, end, and start events (ADR-0088). A signal is
// broadcast by name: it carries no correlation key and no code, so the name is all a
// catch subscribes on and a throw broadcasts.
type SignalDetail struct {
	SignalName string
}

// EventSubProcessDetail is the per-event-subprocess data the runtime needs to arm its
// trigger (ADR-0082). An event subprocess (`<subProcess triggeredByEvent="true">`) is
// not entered by a sequence flow; instead its start event's event definition is armed
// while the parent scope runs. Interrupting (from the start event's isInterrupting,
// default true) decides whether firing terminates the parent scope's other work before
// the handler runs. Kind reuses BoundaryEventKind: the timer field applies for a timer
// trigger, the message fields for a message trigger. StartNode is the handler's inner
// start event, seeded (like any message/timer start, flowing straight on) when the
// handler is activated on a trigger.
type EventSubProcessDetail struct {
	StartNode      int32 // the handler's inner start event node id
	Interrupting   bool  // true = terminate the parent scope's other work on trigger (isInterrupting)
	Kind           BoundaryEventKind
	Schedule       TimerSchedule  // BoundaryTimer: when the trigger fires
	MessageName    string         // BoundaryMessage: the message it subscribes to
	CorrelationKey *expr.Compiled // BoundaryMessage: correlation-key expression (ADR-0020)
	SignalName     string         // BoundarySignal: the signal it subscribes to (ADR-0088)
	ErrorCode      string         // BoundaryError: the error code it catches; "" is a catch-all (ADR-0089)
	EscalationCode string         // BoundaryEscalation: the escalation code it catches; "" is a catch-all (ADR-0125)
	Condition      *expr.Compiled // BoundaryConditional: the boolean FEEL condition it fires on (ADR-0137)
}

// BoundaryEventKind discriminates what a boundary event waits on.
type BoundaryEventKind uint8

const (
	BoundaryTimer        BoundaryEventKind = iota // waits a fixed duration, then fires
	BoundaryMessage                               // waits for a correlating message, then fires
	BoundarySignal                                // waits for a broadcast signal by name, then fires (ADR-0088)
	BoundaryError                                 // catches an error propagating up to it by code, then fires; always interrupting (ADR-0089)
	BoundaryCompensation                          // links a host activity to its compensation handler; inert — never armed as an element instance, only read on host completion to record the activity as compensable (ADR-0103)
	BoundaryCancel                                // on a transaction only: catches the transaction's cancellation and routes its recovery flow; armed inert like an error boundary, and always interrupting (ADR-0108)
	BoundaryEscalation                            // catches an escalation propagating up to it by code, then fires; honors cancelActivity — may be interrupting or non-interrupting (ADR-0125)
	BoundaryConditional                           // fires while the host runs when its boolean FEEL condition becomes true; armed inert (no subscription), re-evaluated on variable change; honors cancelActivity — may be interrupting or non-interrupting (ADR-0137)
)

// BoundaryEventDetail is the per-boundary-event data a behavior needs at runtime.
// A boundary event is attached to a host activity (HostNode) and arms while the
// host runs; when it fires it either interrupts the host (Interrupting) or spawns
// a parallel token. The timer fields apply when Kind is BoundaryTimer, the message
// fields when Kind is BoundaryMessage (ADR-0040).
type BoundaryEventDetail struct {
	HostNode       int32 // ElementId of the activity this event is attached to
	Interrupting   bool  // true = cancel the host on fire (BPMN cancelActivity); false = run alongside
	Kind           BoundaryEventKind
	Schedule       TimerSchedule  // BoundaryTimer: when it fires; a cycle (non-interrupting only) recurs (ADR-0054)
	MessageName    string         // BoundaryMessage: the message it subscribes to
	CorrelationKey *expr.Compiled // BoundaryMessage: correlation-key expression (ADR-0020)
	SignalName     string         // BoundarySignal: the signal it subscribes to (ADR-0088)
	ErrorCode      string         // BoundaryError: the error code it catches; "" is a catch-all (ADR-0089)
	EscalationCode string         // BoundaryEscalation: the escalation code it catches; "" is a catch-all (ADR-0125)
	Condition      *expr.Compiled // BoundaryConditional: the boolean FEEL condition it fires on (ADR-0137)
	// CompensationHandler is the ElementId of the compensation handler activity this
	// boundary links its host to (BoundaryCompensation, ADR-0103). It is resolved at
	// compile time from the BPMN <association> joining the boundary to the handler;
	// -1 means unresolved (a compensation boundary with no association — a deploy error).
	CompensationHandler int32
}

// CompensationDetail is the per-compensation-throw data the runtime needs (ADR-0103),
// shared by the compensation throw and end events like the message/signal throw table.
// ActivityRef is the ElementId of the single activity to compensate, or -1 to compensate
// every completed compensable activity in the throw's scope (reverse completion order).
type CompensationDetail struct {
	ActivityRef int32
	// WaitForCompletion is BPMN's waitForCompletion: the throw (or end event) goes on only
	// once every handler it started has finished. True unless the model says
	// waitForCompletion="false", which keeps the fire-and-continue behaviour
	// (ADR-0508).
	WaitForCompletion bool
}

// ErrorEndDetail is the per-error-end-event data the runtime needs: the code it throws
// (ADR-0089). A code-less error end throws "", which a code-less catch-all catches. It is
// its own small table (an error end carries no name, correlation key, or schedule).
type ErrorEndDetail struct {
	ErrorCode string
}

// EscalationDetail is the per-escalation-event data the runtime needs: the code it raises
// (ADR-0125). Shared by the escalation throw and end events (like CompensationDetail is
// shared by the compensation throw and end), since both just carry the escalation code. A
// code-less escalation raises "", which a code-less catch-all catches.
type EscalationDetail struct {
	EscalationCode string
}

// ConditionalDetail is the per-conditional-catch-event data the runtime needs: the boolean
// FEEL condition it waits on (ADR-0137). A conditional intermediate catch arms inert and is
// driven to Completing when a variable-change re-check finds the condition true. (Conditional
// boundaries and event subprocesses carry their condition on BoundaryEventDetail /
// EventSubProcessDetail instead.)
type ConditionalDetail struct {
	Condition *expr.Compiled
}

// EnvironmentNamespace is the one variable a conditional start event's condition may
// read: the environment values the installation holds, as an object keyed by name
// (ADR-0582).
const EnvironmentNamespace = "environment"

// ConditionalStartDetail is a conditional start event's data: the condition, compiled at
// deploy, and what of the environment it reads. Members are the names it reads by path
// (environment.bestand), sorted; ReadsAll is true when it also reads environment as a
// whole. Both are read from the syntax tree at deploy and decide which values the
// instance it starts is seeded with. Others are the free names other than environment
// the condition reads: instance data, which a start has none of, and which stage 5
// refuses (RuleConditionalStart).
type ConditionalStartDetail struct {
	Condition *expr.Compiled
	Members   []string
	ReadsAll  bool
	Others    []string
}

// ComplexGatewayDetail is a complex gateway's activation condition (ADR-0551 part 2): a
// boolean FEEL expression over activationCount (a context from incoming-flow id to the
// tokens on that flow), activatedFlows (how many incoming flows have one) and the
// process's variables. Nil when the model gave none, which stage 5 refuses.
type ComplexGatewayDetail struct {
	Activation *expr.Compiled
}

// FlowReach is one incoming flow of an inclusive join or a complex gateway and the nodes a
// token can be on and still reach that flow without passing through the gateway: the
// flow's source and every node from which the source is reachable on a path that does not
// visit the gateway. Table 13.3's inclusive-join rule and Table 13.5's complex-gateway
// reset are stated over these sets (ADR-0551, ADR-0572).
type FlowReach struct {
	Flow  int32
	Reach NodeSet
}

// AdHocDetail is the per-ad-hoc-subprocess configuration the runtime needs (ADR-0138).
// CompletionCondition is an optional boolean FEEL expression re-evaluated after each contained
// activity completes; nil means the ad-hoc completes when its scope drains instead. When it
// holds, CancelRemaining (the BPMN cancelRemainingInstances default, true) decides whether the
// still-running contained activities are cancelled. Ordering is always the BPMN default,
// parallel — every entry activity is activated at once; a model asking for sequential ordering
// is refused at deploy until that driver lands, so no flag is carried for it.
//
// An **agent-driven** ad-hoc (ADR-0253) inverts the
// entry rule: entering it activates nothing and creates one job on the container, and the model
// behind that job picks which contained activity to run. AgentDriven marks it; AgentWorker names
// the configured agent Worker the job resolves against (ADR-0203); ResultCollection /
// ResultElement are where a tool call's result is appended, the multi-instance pair exactly
// (ADR-0077); Tools is the deploy-time index of what the model may choose from. AgentModel names
// the language model the round asks and is -1 when the container names none, in which case the
// Worker's configured model is what runs (ADR-0256). The run's limits ride the agent
// Worker's own configuration (ADR-0117) and are not carried here.
//
// Tools is a slice rather than a span of a shared array like the entry index: it is read once
// per round, when the container's job is built, and never per token — off the hot path (I1).
type AdHocDetail struct {
	CompletionCondition *expr.Compiled
	CancelRemaining     bool
	// Sequential is ordering="Sequential": the entry activities start one after the
	// other, in document order, each when the scope has nothing running
	// (ADR-0578). AdHocEntries is in that order.
	Sequential bool

	AgentDriven bool
	AgentWorker int32 // interned agent Worker name → index, -1 when not agent-driven
	AgentModel  int32 // interned language model name → index, -1 → the Worker's own model
	// AgentContext are the interned names of the process variables this agent is given,
	// in the order they were authored (ADR-0257). Empty means
	// the agent knows its goal, its tools and what its own calls returned, and nothing
	// of the case it is working on — which is a real design, not an oversight, when its
	// tools fetch what it needs.
	//
	// Names rather than values: what an agent may reach is the diagram (ADR-0253), and
	// what it may read is in the diagram for the same reason. A reviewer reads the
	// element and sees what leaves the process.
	AgentContext []int32
	// AgentLimits bound the run: how many rounds, how many tokens, and how long one
	// call to the model may take (ADR-0566).
	AgentLimits AgentLimits
	// AgentOutputs are the fields the agent's final answer must carry; empty means the
	// answer is free text (ADR-0567).
	AgentOutputs        []AgentOutput
	AgentOutputProblems []string
	ResultCollection    int32 // interned variable name a tool result is appended to, -1 if none
	ResultElement       *expr.Compiled
	Tools               []AgentTool
}

// AgentTool is one contained entry activity offered to the model as a tool
// (ADR-0253). It carries no name or description of its
// own on purpose: the tool's name is the element's BPMN id (CompiledProcess.ElementBpmnId) and
// its description is the element's own <bpmn:documentation> (ElementDocumentation, ADR-0025) —
// the sentence a modeler wrote for the next human is the one the model reads, and a second copy
// could only drift from it.
type AgentTool struct {
	Element int32 // the contained node's element id
	Params  []AgentParam
}

// AgentParam is one <atlas:agentParam> declared on a tool activity: a value the model must
// supply when it calls that tool. It is <atlas:startVariable>'s shape (ADR-0028) one level down
// — a typed, named, optionally described input — declared at deploy so a tool's schema is
// compiled rather than recovered from expressions at run time (I5). All string fields are
// interned indices; Description is -1 when none was given.
type AgentParam struct {
	Name        int32
	Type        int32
	Description int32
	Required    bool
}

// CompiledDataObject is one BPMN data object declared by a process: a typed,
// named datum with an optional declared structure and initial data state. Unlike
// a CompiledNode it is not a flow node — no token flows through it (ADR-0053) — so
// it lives in its own table, not the node array, and the engine seeds one under
// each instance's scope at creation. All string fields are interned indices
// (resolve with CompiledProcess.Intern); -1 means unset.
type CompiledDataObject struct {
	Name         int32 // interned data-object name → index
	ItemType     int32 // interned itemDefinition reference → index, -1 if untyped
	InitialState int32 // interned initial data state → index, -1 if none
	IsCollection bool
}

// CompiledDataStore is one BPMN data store a process names: a place instances of a
// class outlive the process that made them. Name is the store's own name — the
// <dataStore>'s where a <dataStoreReference> resolves to one, the reference's own
// otherwise — because the reference is one view on a diagram while the store is the
// thing every process means. ElementId is the reference's BPMN id, so a finding
// about the store can be marked on the box that named it. Both are interned indices.
type CompiledDataStore struct {
	Name      int32
	ElementId int32
}

// DataObjectWrite is one <assignment> of a data output association: a value and the
// member it goes into. Value is the FEEL expression (the assignment's <from>)
// evaluated over the instance's variables to produce what is written.
//
// TargetPath is the interned member path (the assignment's <to>, e.g. "name" or
// "customer.name") the write sets within a structured data object, -1 to write the
// whole value (ADR-0060). A path write reads the object's current JSON, sets that
// member, and keeps the rest.
type DataObjectWrite struct {
	Value      *expr.Compiled
	TargetPath int32
}

// DataOutputAssociation is one compiled <dataOutputAssociation> on an activity: it
// writes a data object and advances that object's data state when the activity
// completes (ADR-0058). DataObject is the interned target data-object name;
// TargetState is the interned data state the write moves the object into (from the
// target <dataObjectReference>'s <dataState>), -1 to keep the object's current state.
//
// Writes are the association's <assignment> elements, in document order — BPMN gives
// a data association `assignment [0..*]`, so one arrow may set several members of one
// object and a step that captures a form's worth of fields need not be drawn as one
// arrow per field (ADR-0350). They are applied
// in order onto one accumulating value and appended as one event, so the order is not
// presentation: two writes to the same member mean the later one. Empty is ADR-0058's
// state-only transition, which keeps the object's value and moves only its state.
type DataOutputAssociation struct {
	DataObject  int32 // interned target data-object name → index
	TargetState int32
	Writes      []DataObjectWrite
}

// DataInputAssociation is one compiled <dataInputAssociation> on an activity: it
// reads a data object into a process variable when the activity activates, so the
// activity's FEEL can see it (ADR-0059). DataObject is the interned source
// data-object name (resolved from the association's sourceRef); Variable is the
// interned target process-variable name (its targetRef) the read value is written
// into; Value is the optional <assignment><from> FEEL transform, evaluated over the
// instance's variables plus the source object bound under its name — nil copies the
// object's value verbatim.
type DataInputAssociation struct {
	DataObject int32 // interned source data-object name → index
	Variable   int32 // interned target process-variable name → index
	Value      *expr.Compiled
}

// IOMapping is one compiled zeebe:ioMapping entry on an activity — an input or an
// output — the generic, task-agnostic variable mapping of ADR-0068. Source is a
// FEEL expression compiled once at deploy time (invariant I5); Target is the
// interned variable name it writes. The two directions differ only in where they
// read and write at runtime (phase 4): an input evaluates Source over the scope
// chain from the activity's flow scope and writes Target into the activity-local
// scope on activation; an output evaluates Source over the local scope and writes
// Target into the parent (flow) scope on completion. The compiler only records
// them; the engine applies them.
type IOMapping struct {
	Target int32          // interned target variable name → index
	Source *expr.Compiled // FEEL expression evaluated to produce the value
	// Verbatim marks an output mapping that hands a value its process declares personal
	// out under that value's own name, source "=iban" for target "iban" (ADR-0314,
	// amended). The engine copies the stored record — the sealed envelope it cannot open
	// — unchanged instead of evaluating Source: evaluating would re-encode the envelope,
	// and anything but the identical bytes under the identical name is a value the engine
	// computed. Set by Build; Source stays for display.
	Verbatim bool
}

// CompiledProcess is the immutable result of compiling one process definition.
// It is safe for concurrent reads without synchronization.
type CompiledProcess struct {
	Key           uint64 // ProcessDefinitionKey
	BpmnProcessId int32  // interned
	Version       int32

	// hasConditional is true if any node is a conditional event (ADR-0137); the runtime
	// only re-checks conditionals for instances of a process that has one.
	hasConditional bool

	nodes []CompiledNode
	flows []CompiledFlow

	// incomingReach is, for each inclusive join and each complex gateway, the reach of
	// every incoming flow, computed at compile time (ADR-0279, ADR-0551, ADR-0572). Nil
	// when the process has neither, which is the common case.
	incomingReach map[int32][]FlowReach
	// hasInclusiveJoins is whether incomingReach holds an inclusive join.
	hasInclusiveJoins bool

	outgoingFlows     []int32 // shared topology: flow ids grouped by source node
	boundaryEvents    []int32 // shared topology: boundary-event node ids grouped by host node
	scopeStarts       []int32 // shared topology: nested start-event node ids grouped by subprocess node
	serviceTasks      []ServiceTaskDetail
	scriptTasks       []ScriptTaskDetail
	callActivities    []CallActivityDetail
	multiInstances    []MultiInstanceDetail
	scriptJobTasks    []ScriptJobTaskDetail
	businessRuleTasks []BusinessRuleTaskDetail
	timerCatches      []TimerCatchDetail
	connectorTasks    []ConnectorTaskDetail
	mockupTasks       []MockupTaskDetail
	userTasks         []UserTaskDetail
	boundaryEventDets []BoundaryEventDetail
	eventSubProcesses []EventSubProcessDetail
	// caughtErrorCodes is every error code an error boundary or error event subprocess
	// in this process catches, sorted and without duplicates — computed once in Build
	// so a script job's lease reads it rather than walking the details (I5).
	caughtErrorCodes    []string
	eventSubs           []int32 // shared topology: event-subprocess handler node ids grouped by parent scope node
	rootEventSubs       []int32 // event-subprocess handler node ids whose parent scope is the process root
	messageCatches      []MessageDetail
	receiveTasks        []MessageDetail // receive tasks — the message-catch shape as an activity (ADR-0102)
	messageThrows       []MessageDetail
	messageStarts       []MessageDetail
	signalCatches       []SignalDetail
	signalThrows        []SignalDetail // shared by signal throw and signal end events
	signalStarts        []SignalDetail
	errorEnds           []ErrorEndDetail       // error end events (ADR-0089)
	escalations         []EscalationDetail     // shared by escalation throw and end events (ADR-0125)
	conditionals        []ConditionalDetail    // conditional intermediate catch events (ADR-0137)
	complexGateways     []ComplexGatewayDetail // complex gateways' activation conditions (ADR-0551)
	complexNoActivation []int32                // complex gateways the model gave no activation condition; read by stage 5 only
	adHocs              []AdHocDetail          // ad-hoc subprocess containers (ADR-0138)
	compensationThrows  []CompensationDetail   // shared by compensation throw and end events (ADR-0103)
	timerStarts         []TimerStartDetail
	dataObjects         []CompiledDataObject
	dataStores          []CompiledDataStore
	dataOutAssocs       []DataOutputAssociation // shared: output associations grouped by activity node
	dataInAssocs        []DataInputAssociation  // shared: input associations grouped by activity node
	ioInputs            []IOMapping             // shared: zeebe:ioMapping inputs grouped by activity node
	ioOutputs           []IOMapping             // shared: zeebe:ioMapping outputs grouped by activity node
	startEvents         []int32
	implicitStart       bool                     // startEvents holds entry activities, not start events: the process has no start event
	startFormId         int32                    // interned start-form id (ADR-0028), -1 if none
	startVars           []StartVariable          // declared start variables (atlas:startForm), nil if none
	constants           []Constant               // process constants (atlas:constants), nil if none
	constantSet         map[string]struct{}      // the same names as a set, for the per-write question
	conditionalStarts   []ConditionalStartDetail // conditional start events at the root (ADR-0582)
	defaultDeclarations []defaultDeclaration     // which gateway declared which flow its default; read by stage 5 only (ADR-0547)
	eventGatewayKinds   []eventGatewayKind       // event-based gateways of a kind atlas does not run; read by stage 5 only
	unreadForms         []unreadForm             // Multiple events, referenced definitions, instantiating receive tasks; read by stage 5 only (ADR-0585)
	startGateways       []int32                  // event-based gateways that start the process; their targets are start events
	parallelStartGate   bool                     // the starting gateway is of the Parallel kind
	parallelStarts      []int32                  // the message start events behind a Parallel starting gateway
	invalidWizards      []int32                  // subprocess nodes whose atlas:wizard named no kind; read by stage 5 only (ADR-0449)
	invalidAnsweredBy   []int32                  // user task nodes whose atlas:answeredBy named no way; read by stage 5 only
	answerTasks         map[int32]int32          // mail task node → interned BPMN id of the task answered by its link
	passwordFor         map[int32]RestExpr       // mail task node → the account whose password link it carries
	versionTag          int32                    // interned atlas:versionTag revision label, -1 if none
	instanceTtlNanos    int64                    // per-definition instance TTL in nanoseconds, 0 = off (ADR-0085)
	historyTtlNanos     int64                    // per-definition history TTL in nanoseconds, 0 = off (ADR-0144)
	searchableVars      []string                 // declared searchable variable names, in the order authored
	searchableSet       map[string]struct{}      // the same names as a set, for the per-write question
	// personalVars and personalSet are the variables declared to hold personal data
	// (ADR-0314), in the order authored and as a set. A declared variable is enciphered
	// under its subject's data key before it becomes a command, which is why it may not
	// be read by any expression — ciphertext cannot be compared, matched or routed on.
	// Build refuses a process that does, so nothing downstream has to check.
	personalVars []string
	personalSet  map[string]struct{}
	// dataSubjectVar is the variable holding the id of the person the personal
	// variables are about: the name the enciphering edge resolves the data key by, and
	// the name an erasure destroys a key under. Empty exactly when nothing is personal
	// — Build refuses one declaration without the other, because personal data with no
	// subject could never be erased and a subject with nothing personal enciphers
	// nothing.
	dataSubjectVar string
	isExecutable   bool         // bpmn:isExecutable — a non-executable process can't be started
	elementIds     []int32      // interned source BPMN id per node id (-1 if unset)
	flowIds        []int32      // interned source BPMN id per flow id (-1 if unset: a link goto, ADR-0133)
	elementDocs    []int32      // interned <bpmn:documentation> per node id (-1 if undocumented, ADR-0025)
	repairForms    []int32      // interned repair form id per node id (-1 if none, ADR-0169)
	documentation  int32        // interned <bpmn:documentation> of the process itself, -1 if none
	lanes          []LaneDetail // organizational lanes (ADR-0121); a node's CompiledNode.Lane indexes this
	strings        []string     // intern table (index → string), for debug/export
	// decisionPins is the exact decision deployment each latest-bound business rule
	// task evaluates against, resolved once when this definition was deployed and
	// restored from the deployment record on reload
	// (ADR-0319). It is not compiled from
	// the model — the model says "latest", the deployment says which one that was —
	// so it is written by PinDecisions after Build and before the definition is
	// visible to the processor, the same post-compile discipline Version and
	// ResolveJobTypes already use. decisionsPinned is the policy marker: false means
	// this definition predates deploy-time pinning and still resolves latest at task
	// activation (ADR-0063).
	decisionPins    map[string]uint64
	decisionsPinned bool
	// latestAtRuntime is the binding policy of a definition deployed from
	// ADR-0423 on: its latest-bound tasks
	// evaluate the newest decision deployment when their job is worked, and nothing
	// about them is pinned. versionPins is the decision deployment each
	// version-bound reference resolved to at deploy time, under the same policy.
	latestAtRuntime bool
	versionPins     map[DecisionVersionRef]uint64
}

// Node returns the node with the given ElementId.
func (p *CompiledProcess) Node(id int32) *CompiledNode { return &p.nodes[id] }

// NodeCount is how many nodes the process compiled to, so a caller outside this
// package can walk them: node ids are the dense range [0, NodeCount).
func (p *CompiledProcess) NodeCount() int { return len(p.nodes) }

// IsTransaction reports whether node id is a <transaction> subprocess — a subprocess
// that may hold a cancel end event and host a cancel boundary (ADR-0108).
func (p *CompiledProcess) IsTransaction(id int32) bool { return p.nodes[id].Transaction }

// Flow returns the flow with the given id.
func (p *CompiledProcess) Flow(id int32) *CompiledFlow { return &p.flows[id] }

// FlowCount is how many sequence flows the process compiled to, so a caller outside
// this package can walk them: flow ids are the dense range [0, FlowCount).
func (p *CompiledProcess) FlowCount() int { return len(p.flows) }

// FlowBpmnId returns the source BPMN id of a sequence flow — the id bpmn-js draws the
// arrow under — or "" when the index is out of range or the flow has no arrow: the goto
// the compiler makes up for a link event (ADR-0133). The engine counts the flows a token
// takes by index; this is how such a count reaches the diagram
// (ADR-0496).
func (p *CompiledProcess) FlowBpmnId(id int32) string {
	if id < 0 || int(id) >= len(p.flowIds) {
		return ""
	}
	return p.Intern(p.flowIds[id])
}

// Outgoing returns the flow ids leaving node id, as a slice into the shared
// topology array (no allocation).
func (p *CompiledProcess) Outgoing(id int32) []int32 {
	n := &p.nodes[id]
	return p.outgoingFlows[n.OutgoingStart : n.OutgoingStart+n.OutgoingCount]
}

// BoundaryEvents returns the element ids of the boundary events attached to the
// activity node id, as a slice into the shared topology array (no allocation).
// Empty for a node with no attached boundary events.
func (p *CompiledProcess) BoundaryEvents(id int32) []int32 {
	n := &p.nodes[id]
	return p.boundaryEvents[n.BoundaryStart : n.BoundaryStart+n.BoundaryCount]
}

// ScopeStartEvents returns the entry points of the subprocess node id, which the
// subprocess behavior seeds on activation: the start events nested directly in it
// (ADR-0074) or, when it has none, its activities without an incoming sequence flow
// (ADR-0575). A slice into the shared topology array (no allocation).
// Empty for a non-subprocess node and for a subprocess with nothing to start.
func (p *CompiledProcess) ScopeStartEvents(id int32) []int32 {
	n := &p.nodes[id]
	return p.scopeStarts[n.ScopeStartStart : n.ScopeStartStart+n.ScopeStartCount]
}

// BoundaryEvent returns the boundary-event detail at the given table index.
func (p *CompiledProcess) BoundaryEvent(detail int32) *BoundaryEventDetail {
	return &p.boundaryEventDets[detail]
}

// IsEventSubProcess reports whether the subprocess node id is event-triggered — a
// `<subProcess triggeredByEvent="true">` armed by its start event's event definition
// rather than entered by a flow (ADR-0082).
func (p *CompiledProcess) IsEventSubProcess(id int32) bool { return p.nodes[id].EventSub >= 0 }

// AnswerTask returns the BPMN id of the user task whose link the mail task node id
// carries, and false when it carries none (ADR-0523). The id
// is what the model wrote; whether it names a task answered by link is stage 5's
// question (RuleAnswerTask).
func (p *CompiledProcess) AnswerTask(id int32) (string, bool) {
	ref, ok := p.answerTasks[id]
	if !ok {
		return "", false
	}
	return p.Intern(ref), true
}

// PasswordFor returns the account — a username, literal or FEEL — whose password link
// the mail task node id carries, and false when it carries none
// (ADR-0526). Whether the process may mint one at all, and to
// whom the mail may go, is decided when the mail is resolved, not here.
func (p *CompiledProcess) PasswordFor(id int32) (RestExpr, bool) {
	e, ok := p.passwordFor[id]
	return e, ok
}

// Wizard reports the wizard kind of node id (ADR-0449): WizardNone for every node but
// an embedded subprocess marked atlas:wizard.
func (p *CompiledProcess) Wizard(id int32) WizardKind { return p.nodes[id].Wizard }

// EnclosingWizard returns the nearest wizard subprocess enclosing node id, and -1 when
// none does (ADR-0449). It walks the compiled FlowScope chain, so the answer is the
// deploy-time graph's and costs the nesting depth; nothing on the processor's path
// asks it.
//
// The walk ends at an index the graph does not hold, and after as many steps as the
// graph has nodes. Validate also runs on processes a Builder assembled by hand, and a
// malformed chain has to end in "none" rather than in a panic or a loop.
func (p *CompiledProcess) EnclosingWizard(id int32) int32 {
	s := p.nodes[id].FlowScope
	for range p.nodes {
		if s < 0 || int(s) >= len(p.nodes) {
			return -1
		}
		if p.nodes[s].Wizard != WizardNone {
			return s
		}
		s = p.nodes[s].FlowScope
	}
	return -1
}

// HasPublicWizard reports whether the process holds a public wizard (ADR-0449): whether
// a public start of it hands its visitor a pass.
func (p *CompiledProcess) HasPublicWizard() bool {
	for i := range p.nodes {
		if p.nodes[i].Wizard == WizardPublic {
			return true
		}
	}
	return false
}

// UntimedPublicWizard returns the BPMN id of a public wizard that no interrupting timer
// boundary event bounds, and "" when the process has none (ADR-0449). A public start link
// is refused for such a process: every sitting an anonymous filler abandons would stay a
// live instance, holding what they typed, for as long as the server runs.
func (p *CompiledProcess) UntimedPublicWizard() string {
	for id := range p.nodes {
		if p.nodes[id].Wizard == WizardPublic && !p.timedOut(int32(id)) {
			return p.ElementBpmnId(int32(id))
		}
	}
	return ""
}

// timedOut reports whether an interrupting timer boundary event is attached to node id:
// the bound ADR-0449 asks every wizard to state, because it is what ends a sitting
// nobody finishes.
func (p *CompiledProcess) timedOut(id int32) bool {
	for _, be := range p.BoundaryEvents(id) {
		if d := p.BoundaryEvent(p.nodes[be].Detail); d.Kind == BoundaryTimer && d.Interrupting {
			return true
		}
	}
	return false
}

// EventSubProcess returns the event-subprocess detail at the given table index — the
// trigger the runtime arms while the parent scope runs (ADR-0082).
func (p *CompiledProcess) EventSubProcess(detail int32) *EventSubProcessDetail {
	return &p.eventSubProcesses[detail]
}

// EventSubprocesses returns the handler node ids of the event subprocesses nested
// directly in the subprocess scope id — the triggers the runtime arms when that
// subprocess is entered — as a slice into the shared topology array (no allocation).
// Empty for a scope that hosts none. Use RootEventSubprocesses for the process root.
func (p *CompiledProcess) EventSubprocesses(id int32) []int32 {
	n := &p.nodes[id]
	return p.eventSubs[n.EventSubStart : n.EventSubStart+n.EventSubCount]
}

// RootEventSubprocesses returns the handler node ids of the event subprocesses at the
// process root — the triggers armed when an instance is created (ADR-0082).
func (p *CompiledProcess) RootEventSubprocesses() []int32 { return p.rootEventSubs }

// NodeSet is a compile-time set of node ids, held as a bitset. It answers
// membership and nothing else, which is all the runtime asks of it, and it is
// immutable once built — so one lives on the CompiledProcess and is shared by every
// instance of it (invariant I5).
//
// The zero NodeSet is empty and safe to query.
type NodeSet struct{ bits []uint64 }

// Has reports whether id is in the set.
func (s NodeSet) Has(id int32) bool {
	if id < 0 {
		return false
	}
	w := int(id) >> 6
	if w >= len(s.bits) {
		return false
	}
	return s.bits[w]&(1<<(uint(id)&63)) != 0
}

// Count returns how many ids the set holds. It is for tests and diagnostics; the
// runtime only ever asks Has.
func (s NodeSet) Count() int {
	n := 0
	for _, w := range s.bits {
		n += bits.OnesCount64(w)
	}
	return n
}

func (s *NodeSet) add(id int32) {
	w := int(id) >> 6
	for len(s.bits) <= w {
		s.bits = append(s.bits, 0)
	}
	s.bits[w] |= 1 << (uint(id) & 63)
}

// IncomingReach returns, for each incoming flow of an inclusive join or a complex gateway,
// the nodes from which a token can still reach that flow without passing the gateway, in
// flow order. Anything else gets nil.
//
// It is computed once, at compile time, for exactly the nodes that need it: the inclusive
// gateways with more than one incoming flow and the complex gateways. It used to be
// derived at runtime, on every arrival at every such join: a reverse adjacency over the
// whole graph, a map and a stack, all allocated and thrown away per token movement. That
// is topology, and topology is compiled, not interpreted (invariants I1 and I5, ADR-0279).
//
// Per flow rather than one set per gateway, because Table 13.3 asks per flow: a token
// holds an inclusive join back only if it can reach an incoming flow without a token and
// none with one (ADR-0572).
func (p *CompiledProcess) IncomingReach(node int32) []FlowReach { return p.incomingReach[node] }

// HasInclusiveJoins reports whether the process has an inclusive gateway with more than
// one incoming flow, so the engine knows whether a token leaving can matter to a parked
// join at all (ADR-0551). A process without one pays nothing for the re-check.
func (p *CompiledProcess) HasInclusiveJoins() bool { return p.hasInclusiveJoins }

// HasComplexGateways reports whether the process has a complex gateway, whose reset the
// engine re-checks when a token leaves, like an inclusive join (ADR-0551).
func (p *CompiledProcess) HasComplexGateways() bool { return len(p.complexGateways) > 0 }

// ComplexGateway returns a complex gateway's detail (ADR-0551).
func (p *CompiledProcess) ComplexGateway(detail int32) *ComplexGatewayDetail {
	return &p.complexGateways[detail]
}

// isReachGateway reports whether node n gets per-flow reach sets: an inclusive join (an
// inclusive gateway with more than one incoming flow) or a complex gateway.
func isReachGateway(n *CompiledNode) bool {
	return n.Type == TypeComplexGateway || (n.Type == TypeInclusiveGateway && n.IncomingCount > 1)
}

// computeIncomingReach builds IncomingReach for every inclusive join and complex gateway:
// for each incoming flow, a reverse walk from the flow's source that does not expand the
// gateway itself, so a path that loops back through the gateway does not count (Tables
// 13.3 and 13.5: paths "that do not visit" the gateway). It runs once per process, so the
// reverse adjacency it needs is built once rather than per arrival.
func computeIncomingReach(nodes []CompiledNode, flowCount int, sourceOf, targetOf func(int32) int32) map[int32][]FlowReach {
	var gateways []int32
	for i := range nodes {
		if isReachGateway(&nodes[i]) {
			gateways = append(gateways, int32(i))
		}
	}
	if len(gateways) == 0 {
		return nil
	}
	preds := make([][]int32, len(nodes))
	for fid := 0; fid < flowCount; fid++ {
		t := targetOf(int32(fid))
		preds[t] = append(preds[t], sourceOf(int32(fid)))
	}
	out := make(map[int32][]FlowReach, len(gateways))
	for _, g := range gateways {
		var reaches []FlowReach
		for fid := 0; fid < flowCount; fid++ {
			if targetOf(int32(fid)) != g {
				continue
			}
			src := sourceOf(int32(fid))
			var set NodeSet
			seen := make([]bool, len(nodes))
			if src != g {
				set.add(src)
				seen[src] = true
			}
			stack := []int32{src}
			for len(stack) > 0 {
				n := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if n == g {
					continue // a path through the gateway does not count
				}
				for _, pd := range preds[n] {
					if !seen[pd] && pd != g {
						seen[pd] = true
						set.add(pd)
						stack = append(stack, pd)
					}
				}
			}
			reaches = append(reaches, FlowReach{Flow: int32(fid), Reach: set})
		}
		out[g] = reaches
	}
	return out
}

// ServiceTask returns the detail at the given table index.
// ResolveJobTypes translates every model-authored job type in this process into
// the engine-wide index space, by handing each one's *name* to intern and keeping
// the index it returns. Service and send tasks are the only elements that need it:
// every other job-creating element carries a reserved job type, which is already
// the same index in every process (see reservedJobTypes).
//
// It is called once per process at deploy time and again for each process on
// reload, so intern must be idempotent — the same name must come back with the
// same index. A failure aborts the whole resolution: a half-resolved process is
// worse than an unresolved one, because only some of its jobs would be findable.
//
// The interner is supplied by the caller rather than imported, so the compiler
// stays independent of where the engine-wide table lives.
func (p *CompiledProcess) ResolveJobTypes(intern func(name string) (int32, error)) error {
	for i := range p.serviceTasks {
		d := &p.serviceTasks[i]
		name := p.Intern(d.JobType)
		if name == "" {
			continue // no task definition type: nothing to resolve
		}
		idx, err := intern(name)
		if err != nil {
			return fmt.Errorf("compiler: resolve job type %q: %w", name, err)
		}
		d.globalJobType = idx
	}
	return nil
}

func (p *CompiledProcess) ServiceTask(detail int32) *ServiceTaskDetail {
	return &p.serviceTasks[detail]
}

// Lane returns the lane at the given table index (ADR-0121).
func (p *CompiledProcess) Lane(idx int32) *LaneDetail { return &p.lanes[idx] }

// NodeLane returns the leaf lane index a node belongs to, or -1 if it is in no lane (ADR-0121).
func (p *CompiledProcess) NodeLane(nodeID int32) int32 { return p.nodes[nodeID].Lane }

// LanePath returns a node's lane names from the outermost lane to the leaf, for display (e.g.
// ["Finance", "Approver"] for a node in a nested lane). Empty when the node is in no lane (ADR-0121).
func (p *CompiledProcess) LanePath(nodeID int32) []string {
	idx := p.nodes[nodeID].Lane
	var leafToRoot []string
	for idx != -1 {
		leafToRoot = append(leafToRoot, p.Intern(p.lanes[idx].Name))
		idx = p.lanes[idx].Parent
	}
	// Reverse to outermost-first.
	for i, j := 0, len(leafToRoot)-1; i < j; i, j = i+1, j-1 {
		leafToRoot[i], leafToRoot[j] = leafToRoot[j], leafToRoot[i]
	}
	return leafToRoot
}

// SendTask returns the detail at the given table index (ADR-0112). A send task is a
// service task under a different label — it reuses ServiceTaskDetail and the same detail
// table, so this is ServiceTask by another name, kept for call-site clarity.
func (p *CompiledProcess) SendTask(detail int32) *ServiceTaskDetail {
	return &p.serviceTasks[detail]
}

// TimerCatch returns the timer-catch detail at the given table index.
func (p *CompiledProcess) TimerCatch(detail int32) *TimerCatchDetail {
	return &p.timerCatches[detail]
}

// MockupTask returns the mockup-task detail at the given table index (ADR-0120).
func (p *CompiledProcess) MockupTask(detail int32) *MockupTaskDetail {
	return &p.mockupTasks[detail]
}

// ReceiveTask returns the receive-task detail at the given table index (ADR-0102). A
// receive task carries the same MessageDetail as a message catch — the message name and the
// compiled correlation-key expression it waits on.
func (p *CompiledProcess) ReceiveTask(detail int32) *MessageDetail {
	return &p.receiveTasks[detail]
}

// MessageCatch returns the message-catch detail at the given table index.
func (p *CompiledProcess) MessageCatch(detail int32) *MessageDetail {
	return &p.messageCatches[detail]
}

// MessageThrow returns the message-throw detail at the given table index.
func (p *CompiledProcess) MessageThrow(detail int32) *MessageDetail {
	return &p.messageThrows[detail]
}

// MessageStart returns the message-start detail at the given table index.
func (p *CompiledProcess) MessageStart(detail int32) *MessageDetail {
	return &p.messageStarts[detail]
}

// MessageStarts returns the definition's message-start-event details, one per
// message start event. The engine indexes these at deploy time so a correlating
// message can instantiate the process (ADR-0035). Empty for a process with no
// message start event.
func (p *CompiledProcess) MessageStarts() []MessageDetail { return p.messageStarts }

// MessageStartEvent pairs a message-start event's message name with its element
// index, so the engine can index which element a starting message flows into for
// the collaboration replay (ADR-0038). CorrelationKey is the FEEL expression
// compiled at deploy time; the engine evaluates it over a starting message's
// payload so the created instance records which key it began with (ADR-0020). It
// is nil when the event declares no correlation key.
type MessageStartEvent struct {
	MessageName    string
	ElementId      int32
	CorrelationKey *expr.Compiled
	SingletonStart bool // one live instance per correlation key (ADR-0094)
	// Parallel marks an event behind a Parallel starting gateway: it starts an
	// instance only for a correlation key that has none, an empty key included, and
	// the instance waits for the gateway's other events
	// (ADR-0577).
	Parallel bool
}

// MessageStartEvents returns each message-start event with its element index and
// compiled correlation-key expression. Computed by scanning the node table at
// deploy time (off the hot path); empty for a process with no message start event.
func (p *CompiledProcess) MessageStartEvents() []MessageStartEvent {
	var out []MessageStartEvent
	for id := range p.nodes {
		n := &p.nodes[id]
		// Only a root-scope message start instantiates the process; a message start
		// nested in an event subprocess is that scope's trigger, not an entry point (ADR-0082).
		if n.Type == TypeMessageStartEvent && n.FlowScope == -1 {
			out = append(out, MessageStartEvent{
				MessageName:    p.messageStarts[n.Detail].MessageName,
				ElementId:      int32(id),
				CorrelationKey: p.messageStarts[n.Detail].CorrelationKey,
				SingletonStart: p.messageStarts[n.Detail].SingletonStart,
				Parallel:       p.ParallelStart(int32(id)),
			})
		}
	}
	return out
}

// SignalCatch returns the signal-catch detail at the given table index (ADR-0088).
func (p *CompiledProcess) SignalCatch(detail int32) *SignalDetail { return &p.signalCatches[detail] }

// SignalThrow returns the signal-throw detail at the given table index — shared by the
// signal throw and signal end events (ADR-0088).
func (p *CompiledProcess) SignalThrow(detail int32) *SignalDetail { return &p.signalThrows[detail] }

// ErrorEnd returns the error-end detail at the given table index (ADR-0089).
func (p *CompiledProcess) ErrorEnd(detail int32) *ErrorEndDetail { return &p.errorEnds[detail] }

// Escalation returns the escalation-event detail (throw or end) at the given table index (ADR-0125).
func (p *CompiledProcess) Escalation(detail int32) *EscalationDetail { return &p.escalations[detail] }

// Conditional returns the conditional-catch detail at the given table index (ADR-0137).
func (p *CompiledProcess) Conditional(detail int32) *ConditionalDetail {
	return &p.conditionals[detail]
}

// HasConditionalEvents reports whether the process contains any conditional event, so the
// runtime only re-checks conditionals for instances that can have one (ADR-0137).
func (p *CompiledProcess) HasConditionalEvents() bool { return p.hasConditional }

// AdHoc returns the ad-hoc subprocess detail at the given table index (ADR-0138).
func (p *CompiledProcess) AdHoc(detail int32) *AdHocDetail { return &p.adHocs[detail] }

// AdHocEntries returns the element ids of an ad-hoc subprocess's entry activities — the
// contained flow nodes with no incoming sequence flow, which the runtime activates when the
// ad-hoc is entered (ADR-0138). Like ScopeStartEvents it is a slice into the shared topology
// array (no allocation); empty for a non-ad-hoc node or an ad-hoc with no contained activity.
func (p *CompiledProcess) AdHocEntries(id int32) []int32 {
	n := &p.nodes[id]
	return p.scopeStarts[n.ScopeStartStart : n.ScopeStartStart+n.ScopeStartCount]
}

// CompensationThrow returns the compensation-throw detail at the given table index —
// shared by the compensation throw and end events (ADR-0103).
func (p *CompiledProcess) CompensationThrow(detail int32) *CompensationDetail {
	return &p.compensationThrows[detail]
}

// SignalStart returns the signal-start detail at the given table index (ADR-0088).
func (p *CompiledProcess) SignalStart(detail int32) *SignalDetail { return &p.signalStarts[detail] }

// SignalStartEvents returns each root-scope signal-start event's signal name and element
// index. The engine indexes these at deploy time so a broadcast signal can instantiate the
// process (ADR-0088), mirroring MessageStartEvents. A signal start nested in an event
// subprocess is that scope's trigger, not a process entry point.
func (p *CompiledProcess) SignalStartEvents() []SignalStartEvent {
	var out []SignalStartEvent
	for id := range p.nodes {
		n := &p.nodes[id]
		if n.Type == TypeSignalStartEvent && n.FlowScope == -1 {
			out = append(out, SignalStartEvent{SignalName: p.signalStarts[n.Detail].SignalName, ElementId: int32(id)})
		}
	}
	return out
}

// ConditionalStart returns the conditional-start detail at the given table index.
func (p *CompiledProcess) ConditionalStart(detail int32) *ConditionalStartDetail {
	return &p.conditionalStarts[detail]
}

// HasConditionalStarts reports whether the process has a conditional start event at its
// root, without walking its nodes: the engine asks it of every process on each change
// of an environment value.
func (p *CompiledProcess) HasConditionalStarts() bool { return len(p.conditionalStarts) > 0 }

// ConditionalStartEvents returns the element index of each conditional start event at the
// root of the process, in node order. The engine indexes them at deploy so a change of an
// environment value evaluates them (ADR-0582).
func (p *CompiledProcess) ConditionalStartEvents() []int32 {
	var out []int32
	for id := range p.nodes {
		if n := &p.nodes[id]; n.Type == TypeConditionalStartEvent && n.FlowScope == -1 {
			out = append(out, int32(id))
		}
	}
	return out
}

// SignalStartEvent pairs a signal-start event's signal name with its element index, so the
// engine can index which element a starting signal flows into (ADR-0088).
type SignalStartEvent struct {
	SignalName string
	ElementId  int32
}

// TimerStart returns the timer-start detail at the given table index.
func (p *CompiledProcess) TimerStart(detail int32) *TimerStartDetail { return &p.timerStarts[detail] }

// TimerStartEvent pairs a timer-start event's compiled schedule with its element
// index, so the engine can arm the right timer for the right node (ADR-0051).
type TimerStartEvent struct {
	Schedule  TimerSchedule
	ElementId int32
}

// TimerStartEvents returns each timer-start event with its element index and
// compiled schedule. Computed by scanning the node table at deploy time (off the
// hot path); empty for a process with no timer start event.
func (p *CompiledProcess) TimerStartEvents() []TimerStartEvent {
	var out []TimerStartEvent
	for id := range p.nodes {
		n := &p.nodes[id]
		// Only a root-scope timer start arms a process-instantiating timer; a timer start
		// nested in an event subprocess is that scope's trigger, not an entry point (ADR-0082).
		if n.Type == TypeTimerStartEvent && n.FlowScope == -1 {
			out = append(out, TimerStartEvent{
				Schedule:  p.timerStarts[n.Detail].Schedule,
				ElementId: int32(id),
			})
		}
	}
	return out
}

// ProcessId returns the source BPMN process id (the <process id="…">), used to
// tell one process's versions apart from another's when superseding start timers
// (ADR-0051).
func (p *CompiledProcess) ProcessId() string { return p.Intern(p.BpmnProcessId) }

// ScriptTask returns the detail at the given table index.
func (p *CompiledProcess) ScriptTask(detail int32) *ScriptTaskDetail {
	return &p.scriptTasks[detail]
}

// CallActivity returns the call-activity detail at the given table index.
func (p *CompiledProcess) CallActivity(detail int32) *CallActivityDetail {
	return &p.callActivities[detail]
}

// CallActivityRef is the static, read-only view of one call activity: the BPMN
// element that hosts it, the process id it calls, the version binding, whether
// variables propagate wholesale in/out, and whether it is a multi-instance loop
// (spawning one child per collection element). It carries no resolved def key —
// which deployed definition the call reaches is a per-server, deploy-time fact
// the server layer computes on top of this (ADR-0076).
type CallActivityRef struct {
	ElementId string
	// ElementIndex is the same element as ElementId, by the identity the engine uses:
	// the node's position in the compiled table. It is what joins a reference to a
	// maintained per-element counter, since those are keyed by (definition, element
	// index) and never by the id a modeller typed (ADR-0080, ADR-0400). It is
	// version-local — the interning is per compiled process — so it means nothing
	// outside the definition it came from.
	ElementIndex       int32
	CalledProcessId    string
	Binding            DecisionBinding
	PropagateAllParent bool
	PropagateAllChild  bool
	MultiInstance      bool
	// Loop is true when the call activity carries a standard loop marker instead —
	// it calls the process again and again while a condition holds (ADR-0133), where
	// MultiInstance calls it once per collection element. At most one is ever true.
	Loop bool
}

// ConnectorRef is one model reference to a server-registered worker: the element
// carrying it, the reserved job type that says which *kind* of worker it needs, and
// the name it asks for. A model refers to a worker by name only and never carries
// an endpoint or a secret (ADR-0036/0041), so nothing inside the model can tell whether
// that name is configured anywhere — which is exactly why the references have to be
// enumerable from outside, where the worker store is (ADR-0158).
type ConnectorRef struct {
	ElementId string
	// ElementIndex is the same element as ElementId, by the identity the engine uses:
	// the node's position in the compiled table. It is what joins a reference to a
	// maintained per-element counter, since those are keyed by (definition, element
	// index) and never by the id a modeller typed (ADR-0080, ADR-0400). It is
	// version-local — the interning is per compiled process — so it means nothing
	// outside the definition it came from.
	ElementIndex int32
	JobType      int32
	Connector    string
}

// NodeConnectorRef returns the worker reference one node makes, and false when it
// makes none. Both shapes are covered: a task (mail, REST, SharePoint, …)
// and a business rule task delegating to a remote decision service, which names its
// worker the same way. An element that names no worker — a local decision, a
// REST task with its URL in the model, anything that is not one of those two task
// types — is not a reference.
//
// It answers the question one element at a time because that is how an *incident* asks
// it: a token is parked on this element, which worker is it stuck on (ADR-0160)?
// ConnectorRefs asks the same question of every node.
func (p *CompiledProcess) NodeConnectorRef(id int32) (ConnectorRef, bool) {
	if id < 0 || int(id) >= len(p.nodes) {
		return ConnectorRef{}, false
	}
	var jobType, connector int32 = -1, -1
	switch p.nodes[id].Type {
	case TypeConnectorTask:
		d := p.ConnectorTask(p.nodes[id].Detail)
		jobType, connector = d.JobType, d.Connector
	case TypeBusinessRuleTask:
		d := p.BusinessRuleTask(p.nodes[id].Detail)
		jobType, connector = d.JobType, d.Connector
	case TypeAdHocSubProcess:
		// An agent-driven ad-hoc names its Worker on the *container* rather than on a
		// task (ADR-0253), which is the only reason it was missed here — and being
		// missed here is not cosmetic. This is the enumeration a deploy warns from when
		// nothing answers to a name (ADR-0158) and a delete refuses from while a
		// deployed model still depends on one (ADR-0163). Left out, an agent Worker
		// deleted out from under a running process took every round with it, silently,
		// which is exactly the mistake those two records exist to prevent.
		//
		// A plain ad-hoc names no Worker and contributes none.
		d := p.AdHoc(p.nodes[id].Detail)
		if !d.AgentDriven {
			return ConnectorRef{}, false
		}
		jobType, connector = AgentJobTypeIndex, d.AgentWorker
	default:
		return ConnectorRef{}, false
	}
	if connector < 0 {
		return ConnectorRef{}, false
	}
	return ConnectorRef{
		ElementId:    p.ElementBpmnId(id),
		ElementIndex: id,
		JobType:      jobType,
		Connector:    p.Intern(connector),
	}, true
}

// ConnectorRefs returns every worker reference the process makes, in node order.
// An element that names no worker is left out; see NodeConnectorRef.
// ReceivableMessageNames returns every message name this definition can be
// *delivered* on, sorted and without duplicates: a message start event, an
// intermediate catch, a receive task, a boundary message event, and a
// message-triggered event subprocess.
//
// Message *throws* are deliberately absent. A throw sends; this answers the
// question "what would arrive here", which is what an operator deciding who may
// receive an inbound event needs (ADR-0205). Computed by scanning the detail
// tables, so it belongs off the hot path — a deploy-time or console question, never
// a per-message one.
// CaughtErrorCodes is every error code an error boundary or error event subprocess in
// this process catches, sorted, with no duplicates. A code-less catch-all is not in it:
// it catches every code but names none. It is what decides whether a script that fails
// with a code threw a BPMN error or simply failed (ADR-0461). The
// slice is shared; a caller must not modify it.
func (p *CompiledProcess) CaughtErrorCodes() []string { return p.caughtErrorCodes }

// CatchesErrorCode reports whether code is one of [CompiledProcess.CaughtErrorCodes].
func (p *CompiledProcess) CatchesErrorCode(code string) bool {
	i := sort.SearchStrings(p.caughtErrorCodes, code)
	return code != "" && i < len(p.caughtErrorCodes) && p.caughtErrorCodes[i] == code
}

// caughtErrorCodes collects the codes the error catches among boundaries and event
// subprocesses name, for [CompiledProcess.CaughtErrorCodes].
func caughtErrorCodes(boundaries []BoundaryEventDetail, eventSubs []EventSubProcessDetail) []string {
	seen := map[string]bool{}
	for _, d := range boundaries {
		if d.Kind == BoundaryError && d.ErrorCode != "" {
			seen[d.ErrorCode] = true
		}
	}
	for _, d := range eventSubs {
		if d.Kind == BoundaryError && d.ErrorCode != "" {
			seen[d.ErrorCode] = true
		}
	}
	out := make([]string, 0, len(seen))
	for code := range seen {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

func (p *CompiledProcess) ReceivableMessageNames() []string {
	seen := map[string]bool{}
	add := func(name string) {
		if name != "" {
			seen[name] = true
		}
	}
	for _, tables := range [][]MessageDetail{p.messageStarts, p.messageCatches, p.receiveTasks} {
		for _, d := range tables {
			add(d.MessageName)
		}
	}
	// A boundary event and an event subprocess carry a message name only when they
	// wait on one; the same struct serves timers, signals, errors and the rest.
	for _, d := range p.boundaryEventDets {
		if d.Kind == BoundaryMessage {
			add(d.MessageName)
		}
	}
	for _, d := range p.eventSubProcesses {
		if d.Kind == BoundaryMessage {
			add(d.MessageName)
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// MessageReceipt is one element that waits for a message by name: a place a message
// published to this server under that name can reach.
type MessageReceipt struct {
	ElementId   string
	MessageName string
	// Starts is set on a root-scope message start event, where a message arriving
	// under this name creates an instance rather than continuing one.
	Starts bool
}

// MessageReceipts lists every element that receives a message, in node order — the
// same five places [CompiledProcess.ReceivableMessageNames] reads, one entry per
// element rather than one per name, so a reader can trace a name back to the element
// that states it (ADR-0471).
//
// A message start nested in an event subprocess is not listed on its own: the event
// subprocess carries the trigger, and it is listed once, as the subprocess element.
func (p *CompiledProcess) MessageReceipts() []MessageReceipt {
	var out []MessageReceipt
	for i := range p.nodes {
		n := &p.nodes[i]
		var name string
		starts := false
		switch {
		case n.EventSub >= 0:
			if d := p.eventSubProcesses[n.EventSub]; d.Kind == BoundaryMessage {
				name = d.MessageName
			}
		case n.Type == TypeMessageStartEvent:
			if n.FlowScope == -1 {
				name, starts = p.messageStarts[n.Detail].MessageName, true
			}
		case n.Type == TypeMessageCatchEvent:
			name = p.messageCatches[n.Detail].MessageName
		case n.Type == TypeReceiveTask:
			name = p.receiveTasks[n.Detail].MessageName
		case n.Type == TypeBoundaryEvent:
			if d := p.boundaryEventDets[n.Detail]; d.Kind == BoundaryMessage {
				name = d.MessageName
			}
		}
		if name != "" {
			out = append(out, MessageReceipt{ElementId: p.ElementBpmnId(int32(i)), MessageName: name, Starts: starts})
		}
	}
	return out
}

// JobTypeRef is one service or send task and the job type it creates: work any
// worker that subscribes to that type may lease (ADR-0007).
type JobTypeRef struct {
	ElementId string
	JobType   string
}

// JobTypeRefs lists the authored job types of the process's service and send tasks,
// in node order. A connector task is not listed: it names its worker instead of a
// type, and [CompiledProcess.ConnectorRefs] reports it (ADR-0471).
func (p *CompiledProcess) JobTypeRefs() []JobTypeRef {
	var out []JobTypeRef
	for i := range p.nodes {
		if t := p.nodes[i].Type; t != TypeServiceTask && t != TypeSendTask {
			continue
		}
		if jobType := p.Intern(p.serviceTasks[p.nodes[i].Detail].JobType); jobType != "" {
			out = append(out, JobTypeRef{ElementId: p.ElementBpmnId(int32(i)), JobType: jobType})
		}
	}
	return out
}

// MailboxUse is one mail task that reads or changes its Worker's mailbox rather than
// sending through it: the Worker it names and the operation.
type MailboxUse struct {
	ElementID string
	Worker    string
	Operation string
	// Store is the S3 Worker an export-attachment writes into, "" for every other
	// operation: a second Worker the task uses, and so a second one the deployer must
	// be able to reach (ADR-0478).
	Store string
}

// MailboxUses lists the mail tasks whose operation is not send, in node order. It is
// what the deploy check reads to decide whether the deployer may use each mailbox
// (ADR-0438); a send is not listed, because who may use a sender is
// not what that check governs.
func (p *CompiledProcess) MailboxUses() []MailboxUse {
	var out []MailboxUse
	for i := range p.nodes {
		if p.nodes[i].Type != TypeConnectorTask {
			continue
		}
		d := p.ConnectorTask(p.nodes[i].Detail)
		if d.JobType != MailJobTypeIndex || d.MailOp == "" {
			continue
		}
		out = append(out, MailboxUse{ElementID: p.ElementBpmnId(int32(i)), Worker: p.Intern(d.Connector), Operation: d.MailOp, Store: d.MailStore})
	}
	return out
}

func (p *CompiledProcess) ConnectorRefs() []ConnectorRef {
	var out []ConnectorRef
	for i := range p.nodes {
		if ref, ok := p.NodeConnectorRef(int32(i)); ok {
			out = append(out, ref)
		}
	}
	return out
}

// CallActivities returns every call activity in this process, in node order —
// empty if it has none. It mirrors BusinessRuleDecisions: a static enumeration of
// an outbound reference (here the called process id) that the server surfaces so
// operators can see and manage the call activities deployed on a server — which
// process calls which, and whether the target resolves (ADR-0076).
func (p *CompiledProcess) CallActivities() []CallActivityRef {
	var out []CallActivityRef
	for i := range p.nodes {
		if p.nodes[i].Type != TypeCallActivity {
			continue
		}
		d := p.CallActivity(p.nodes[i].Detail)
		out = append(out, CallActivityRef{
			ElementId:          p.ElementBpmnId(int32(i)),
			ElementIndex:       int32(i),
			CalledProcessId:    p.Intern(d.CalledProcessId),
			Binding:            d.Binding,
			PropagateAllParent: d.PropagateAllParent,
			PropagateAllChild:  d.PropagateAllChild,
			MultiInstance:      p.nodes[i].MultiInstance >= 0 && !p.loops(int32(i)),
			Loop:               p.loops(int32(i)),
		})
	}
	return out
}

// loops reports whether a node's loop marker is a standard loop rather than a
// multi-instance one (ADR-0133) — the two share the loop table, so the flag on the
// detail is what tells them apart.
func (p *CompiledProcess) loops(node int32) bool {
	idx := p.nodes[node].MultiInstance
	return idx >= 0 && p.multiInstances[idx].Standard
}

// MultiInstance returns the loop characteristics at the given table index — the
// per-activity multi-instance detail a node's MultiInstance field points at
// (ADR-0077).
func (p *CompiledProcess) MultiInstance(detail int32) *MultiInstanceDetail {
	return &p.multiInstances[detail]
}

// ScriptJobTask returns the script-job-task detail at the given table index.
func (p *CompiledProcess) ScriptJobTask(detail int32) *ScriptJobTaskDetail {
	return &p.scriptJobTasks[detail]
}

// BusinessRuleTask returns the detail at the given table index.
func (p *CompiledProcess) BusinessRuleTask(detail int32) *BusinessRuleTaskDetail {
	return &p.businessRuleTasks[detail]
}

// BusinessRuleDecisions returns the DMN decision ids this process's business rule
// tasks reference, distinct and in node order — empty if it has none. The server
// uses it at deploy time to pick and deploy the DMN model that provides those
// decisions into the DMN registry, so the tasks can be evaluated (ADR-0014).
func (p *CompiledProcess) BusinessRuleDecisions() []string {
	var out []string
	seen := map[string]bool{}
	for i := range p.nodes {
		if p.nodes[i].Type != TypeBusinessRuleTask {
			continue
		}
		detail := p.BusinessRuleTask(p.nodes[i].Detail)
		// A worker-mode (central) decision is evaluated by a remote temis
		// service, so it has no local model to resolve and snapshot at deploy time
		// (ADR-0050). Only local decisions contribute to the deploy-time gate.
		if detail.Connector >= 0 {
			continue
		}
		id := p.Intern(detail.DecisionId)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// BusinessRuleDecisionRef is one business rule task and the local decision it calls.
//
// It is [CompiledProcess.BusinessRuleDecisions] without the de-duplication, which is
// the whole reason it exists as a second method rather than a changed one. That
// enumeration answers "which decisions must exist for this model to deploy", so one
// entry per decision is right and the deploy-time gate reads it. This one answers
// "how often was this decision reached, and from where", and for that two tasks
// calling one decision are two places: the count on the edge is their sum, and
// collapsing them first would lose half of it (ADR-0400).
type BusinessRuleDecisionRef struct {
	// DecisionId is the local decision the task calls, already interned to a string.
	DecisionId string
	// ElementIndex is the calling business rule task, by the identity the per-element
	// counters are keyed on. See [CallActivityRef.ElementIndex].
	ElementIndex int32
}

// BusinessRuleDecisionRefs returns one reference per business rule task that calls a
// local decision, in node order — the same elements [CompiledProcess.BusinessRuleDecisions]
// walks, before it collapses them by decision id.
//
// Worker-mode tasks are skipped here for the same reason they are skipped there: a
// central decision is evaluated by a remote temis service (ADR-0050), so there is no
// local decision for an edge to point at.
func (p *CompiledProcess) BusinessRuleDecisionRefs() []BusinessRuleDecisionRef {
	var out []BusinessRuleDecisionRef
	for i := range p.nodes {
		if p.nodes[i].Type != TypeBusinessRuleTask {
			continue
		}
		detail := p.BusinessRuleTask(p.nodes[i].Detail)
		if detail.Connector >= 0 {
			continue
		}
		if id := p.Intern(detail.DecisionId); id != "" {
			out = append(out, BusinessRuleDecisionRef{DecisionId: id, ElementIndex: int32(i)})
		}
	}
	return out
}

// LatestBoundDecisions returns the DMN decision ids this process's *local,
// latest-bound* business rule tasks reference, distinct and in node order — the
// references a deployment has to resolve to an exact decision deployment
// (ADR-0319).
//
// It is deliberately narrower than [CompiledProcess.BusinessRuleDecisions]: a
// deployment-bound task already names its model (the snapshot registered under
// this process's own key) and a central decision resolves through its worker
// (ADR-0050), so neither has a version to pin.
func (p *CompiledProcess) LatestBoundDecisions() []string {
	var out []string
	seen := map[string]bool{}
	for i := range p.nodes {
		if p.nodes[i].Type != TypeBusinessRuleTask {
			continue
		}
		detail := p.BusinessRuleTask(p.nodes[i].Detail)
		// A versionTag binding is refused at deploy, but a definition deployed with
		// one before that is still loaded, and it has always resolved as latest.
		if detail.Connector >= 0 || (detail.Binding != BindingLatest && detail.Binding != BindingVersionTag) {
			continue
		}
		id := p.Intern(detail.DecisionId)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// BundleBoundDecisions returns the DMN decision ids this process's *local,
// deployment-bound* business rule tasks reference, distinct and in node order —
// the references that need a model bundled with this deployment, because that is
// literally what they evaluate (ADR-0063).
//
// It is the complement of [CompiledProcess.LatestBoundDecisions] over the same
// local tasks, and the deploy-time gate reads the two differently: a latest-bound
// reference can be satisfied by a decision deployment already in the registry, and
// a deployment-bound one cannot
// (ADR-0327).
func (p *CompiledProcess) BundleBoundDecisions() []string {
	var out []string
	seen := map[string]bool{}
	for i := range p.nodes {
		if p.nodes[i].Type != TypeBusinessRuleTask {
			continue
		}
		detail := p.BusinessRuleTask(p.nodes[i].Detail)
		if detail.Connector >= 0 || detail.Binding != BindingDeployment {
			continue
		}
		id := p.Intern(detail.DecisionId)
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// PinDecisions records the decision deployment each latest-bound reference
// resolved to, and marks this definition as one that resolved them at deploy time
// (ADR-0319). An empty or nil map is a
// meaningful call: it says "this definition was deployed under the pinning policy
// and had nothing to pin".
//
// It mutates the compiled process, so it must be called on the deploying
// goroutine before the definition is handed to the processor — the same window
// Version and ResolveJobTypes are set in. After that the definition is read-only
// and safe for concurrent evaluation.
func (p *CompiledProcess) PinDecisions(pins map[string]uint64) {
	p.decisionPins = pins
	p.decisionsPinned = true
}

// DecisionVersionRef names one deployed version of a decision: what a
// version-bound business rule task evaluates.
type DecisionVersionRef struct {
	DecisionID string
	Version    int32
}

// VersionBoundDecisions returns the distinct (decision, version) pairs this
// process's local, version-bound business rule tasks name, in node order — the
// references a deploy resolves to exact decision deployments
// (ADR-0423).
func (p *CompiledProcess) VersionBoundDecisions() []DecisionVersionRef {
	var out []DecisionVersionRef
	seen := map[DecisionVersionRef]bool{}
	for i := range p.nodes {
		if p.nodes[i].Type != TypeBusinessRuleTask {
			continue
		}
		detail := p.BusinessRuleTask(p.nodes[i].Detail)
		if detail.Connector >= 0 || detail.Binding != BindingVersion {
			continue
		}
		ref := DecisionVersionRef{DecisionID: p.Intern(detail.DecisionId), Version: detail.Version}
		if ref.DecisionID != "" && !seen[ref] {
			seen[ref] = true
			out = append(out, ref)
		}
	}
	return out
}

// ResolveLatestAtRuntime marks this definition as deployed under the runtime
// policy: its latest-bound tasks evaluate the newest decision deployment when the
// job is worked, and pins records the decision deployment each version-bound
// reference resolved to
// (ADR-0423). Like PinDecisions it
// mutates the compiled process and must be called before the processor sees it.
func (p *CompiledProcess) ResolveLatestAtRuntime(pins map[DecisionVersionRef]uint64) {
	p.latestAtRuntime = true
	p.versionPins = pins
}

// LatestAtRuntime reports whether this definition's latest-bound tasks resolve
// the newest decision deployment when their job is worked.
func (p *CompiledProcess) LatestAtRuntime() bool { return p.latestAtRuntime }

// VersionPinnedKey returns the decision deployment a version-bound task naming
// this decision and version evaluates, and ok=false when the deploy recorded none.
// A caller must not fall back to another version on false: a task that names v2
// and runs v3 is the answer this binding exists to rule out.
func (p *CompiledProcess) VersionPinnedKey(decisionId string, version int32) (uint64, bool) {
	key, ok := p.versionPins[DecisionVersionRef{DecisionID: decisionId, Version: version}]
	return key, ok
}

// DecisionsPinned reports whether this definition resolved its latest-bound
// decision references at deploy time. False means it was deployed before that
// existed, and its latest-bound tasks still resolve the newest deployed model at
// task activation (ADR-0063) — the behavior it has been running under.
func (p *CompiledProcess) DecisionsPinned() bool { return p.decisionsPinned }

// PinnedDecisionKey returns the decision deployment a latest-bound task on this
// decision id must evaluate against, and ok=false when there is none to use —
// either because this definition was never pinned, or (defensively) because the
// pin map does not carry that id. Both fall back to the runtime lookup rather
// than to a key nobody chose.
func (p *CompiledProcess) PinnedDecisionKey(decisionId string) (uint64, bool) {
	if !p.decisionsPinned {
		return 0, false
	}
	key, ok := p.decisionPins[decisionId]
	return key, ok
}

// UserTask returns the user-task detail at the given table index.
func (p *CompiledProcess) UserTask(detail int32) *UserTaskDetail {
	return &p.userTasks[detail]
}

// ConnectorTask returns the connector-task detail at the given table index.
func (p *CompiledProcess) ConnectorTask(detail int32) *ConnectorTaskDetail {
	return &p.connectorTasks[detail]
}

// ConnectorTaskOf returns the connector-task detail for element node id, or an
// error if id is not a task in this compiled process. It is the
// bounds-checked accessor for the job-worker path: a persisted job can outlive
// the process definition that compiled its element as a task (e.g. a
// job created before a redeploy that recompiled the element into something else,
// or dropped its worker-task table), and resolving such a stale job must fail
// it into an incident (ADR-0061) rather than index out of range and panic the
// job-runner goroutine — an unrecovered panic there crashes the whole server. A
// worker that gets an error returns it, and FailJob retries then parks the token.
func (p *CompiledProcess) ConnectorTaskOf(id int32) (*ConnectorTaskDetail, error) {
	if id < 0 || int(id) >= len(p.nodes) {
		return nil, fmt.Errorf("element %d out of range (%d nodes)", id, len(p.nodes))
	}
	detail := p.nodes[id].Detail
	if detail < 0 || int(detail) >= len(p.connectorTasks) {
		return nil, fmt.Errorf("element %d is not a task (detail index %d, %d tasks)", id, detail, len(p.connectorTasks))
	}
	return &p.connectorTasks[detail], nil
}

// StartEvents returns the process's entry-point element ids: its root start events,
// or, for a process without one, the activities its implicit start event begins at
// (ImplicitStart).
func (p *CompiledProcess) StartEvents() []int32 { return p.startEvents }

// StartGateway reports whether the event-based gateway id starts the process: it is
// marked instantiate="true", has no incoming flow, and the catch events it leads to are
// the process's start events of their kind. No token ever enters such a gateway — the
// event that occurs creates the instance at that event
// (ADR-0576).
func (p *CompiledProcess) StartGateway(id int32) bool {
	for _, g := range p.startGateways {
		if g == id {
			return true
		}
	}
	return false
}

// ParallelStartGateway reports whether the event-based gateway id starts the process
// and is of the Parallel kind: every message behind it has to occur, the first one
// creating the instance (BPMN 2.0.2 clauses 10.6.6 and 13.4.4;
// ADR-0577).
func (p *CompiledProcess) ParallelStartGateway(id int32) bool {
	return p.parallelStartGate && p.StartGateway(id)
}

// ParallelStartEvents returns the message start events behind a Parallel starting
// gateway, or nil when the process has none. They are one group: the message that
// creates an instance is one of them, and the instance waits for each of the others.
// The slice is the process's own; callers must not modify it.
func (p *CompiledProcess) ParallelStartEvents() []int32 { return p.parallelStarts }

// ParallelStart reports whether the element id is one of ParallelStartEvents.
func (p *CompiledProcess) ParallelStart(id int32) bool {
	for _, s := range p.parallelStarts {
		if s == id {
			return true
		}
	}
	return false
}

// MessageWait returns the message an element waits for when it waits as a message
// catch does, or nil when the element is of no kind that can. An intermediate message
// catch event always waits. A message start event behind a Parallel starting gateway
// waits in an instance that another event of the gateway created; it is compiled as a
// start event, so its message is in the start table rather than the catch table
// (ADR-0577).
func (p *CompiledProcess) MessageWait(id int32) *MessageDetail {
	n := &p.nodes[id]
	switch n.Type {
	case TypeMessageCatchEvent:
		return &p.messageCatches[n.Detail]
	case TypeMessageStartEvent:
		return &p.messageStarts[n.Detail]
	}
	return nil
}

// ImplicitStart reports whether the process has no start event and starts at its
// activities without an incoming sequence flow instead (BPMN 2.0.2 clause 10.5.2;
// ADR-0575). StartEvents then returns those activities. The implicit
// start event has no trigger, so such a process is started by hand or by a call
// activity and by nothing else.
func (p *CompiledProcess) ImplicitStart() bool { return p.implicitStart }

// UntriggeredStartAmbiguous reports whether a create that nobody triggered — the
// API, a call activity — has no answer to where the instance begins: the process
// has no none start event and more than one start event (ADR-0426).
//
// Each of those start events is a trigger, and a create by hand fired none of them.
// With one, seeding it is what "start this by hand" has always meant (ADR-0035).
// With several, seeding all of them runs branches nobody triggered — a lifecycle
// process would provision and deprovision in the same instant — so a caller refuses
// the create instead. It reads the slice the create reads anyway and allocates
// nothing (invariant I1).
func (p *CompiledProcess) UntriggeredStartAmbiguous() bool {
	// Several entry activities are not several triggers: the one implicit start event
	// begins at all of them, and that is what the text gives a create by hand.
	if len(p.startEvents) < 2 || p.implicitStart {
		return false
	}
	for _, id := range p.startEvents {
		if p.nodes[id].Type == TypeStartEvent {
			return false
		}
	}
	return true
}

// DataObjects returns the process's declared data objects — the typed, named
// data seeded under each instance's scope at creation (ADR-0053). Empty for a
// process that declares none. String fields are interned; resolve with Intern.
func (p *CompiledProcess) DataObjects() []CompiledDataObject { return p.dataObjects }

// DataStores returns the data stores this process names — where its data lives
// beyond one instance (ADR-0230). Like a data object a
// store is not a flow node: no token passes through it, so it carries no behavior
// and adds nothing to the dispatch table. The engine does not read this table at
// all; it exists so a deploy can resolve the store against the owning application's
// information model and say whether the sentence the model wrote is true.
func (p *CompiledProcess) DataStores() []CompiledDataStore { return p.dataStores }

// DataOutputAssociations returns the data-output associations of activity node id,
// as a slice into the shared array (no allocation). Empty for a node with none. The
// engine evaluates them when the activity completes to write its data objects
// (ADR-0058).
func (p *CompiledProcess) DataOutputAssociations(id int32) []DataOutputAssociation {
	n := &p.nodes[id]
	return p.dataOutAssocs[n.DataOutStart : n.DataOutStart+n.DataOutCount]
}

// DataInputAssociations returns the data-input associations of activity node id, as
// a slice into the shared array (no allocation). Empty for a node with none. The
// engine evaluates them when the activity activates to read its data objects into
// process variables (ADR-0059).
func (p *CompiledProcess) DataInputAssociations(id int32) []DataInputAssociation {
	n := &p.nodes[id]
	return p.dataInAssocs[n.DataInStart : n.DataInStart+n.DataInCount]
}

// IOInputs returns the zeebe:ioMapping input mappings of activity node id, as a
// slice into the shared array (no allocation). Empty for a node with none. The
// engine evaluates them when the activity activates to write its activity-local
// scope (ADR-0068).
func (p *CompiledProcess) IOInputs(id int32) []IOMapping {
	n := &p.nodes[id]
	return p.ioInputs[n.IOInStart : n.IOInStart+n.IOInCount]
}

// IOOutputs returns the zeebe:ioMapping output mappings of activity node id, as a
// slice into the shared array (no allocation). Empty for a node with none. The
// engine evaluates them when the activity completes to promote selected values to
// the parent scope (ADR-0068).
func (p *CompiledProcess) IOOutputs(id int32) []IOMapping {
	n := &p.nodes[id]
	return p.ioOutputs[n.IOOutStart : n.IOOutStart+n.IOOutCount]
}

// StartFormId returns the id of the form the UI shows before starting an
// instance, or "" if the process has no start form (ADR-0028). It is design-time
// metadata; the engine never reads it.
func (p *CompiledProcess) StartFormId() string { return p.Intern(p.startFormId) }

// StartVariable is one start variable a process declares (<atlas:startVariable> inside
// <atlas:startForm>): a name, one of the types the start surfaces render (string,
// number, boolean, json), the default they prefill, and whether they refuse to start
// without it.
//
// The default is also what an instance starts with when whoever started it did not supply
// the variable (ADR-0455): Kind, Bool and Text are it in the
// canonical form a variable is stored as, computed once at deploy so the engine seeds it
// without parsing (I5), and meaningful only when HasDefault is set. A declaration whose
// default cannot be seeded has none, and DefaultProblem says why — the deploy warns with
// it rather than refusing, because a stored model is compiled again on every restart.
type StartVariable struct {
	Name     string
	Type     string
	Default  string // as authored, for the start surfaces to prefill
	Required bool

	HasDefault     bool
	Kind           expr.ValueKind
	Bool           bool
	Text           string
	DefaultProblem string
}

// startVariableTypes are the types a declared start variable can take, the same four the
// Modeler's typed start form renders (START_VAR_TYPES in api/web/editor.js).
var startVariableTypes = []string{"string", "number", "boolean", "json"}

// StartVariables returns the process's declared start variables in the order they were
// authored, nil when it declares none. The start surfaces render them beside the start
// form, so a value the form does not ask for is still asked, and the engine seeds the
// default of each one a start did not supply (ADR-0455). The
// slice is shared and must not be modified.
func (p *CompiledProcess) StartVariables() []StartVariable { return p.startVars }

// IsExecutable reports the process's bpmn:isExecutable flag. A non-executable
// process is descriptive-only: the API refuses to start it and omits it from the
// start surfaces. Absent in the source defaults to true (see the parser).
func (p *CompiledProcess) IsExecutable() bool { return p.isExecutable }

// VersionTag returns the process's atlas:versionTag revision label ("" if none). It
// is design-time metadata Operations shows beside the deploy version; the engine
// never reads it.
func (p *CompiledProcess) VersionTag() string { return p.Intern(p.versionTag) }

// InstanceTtlNanos returns the process's instance TTL in nanoseconds, or 0 when no TTL
// is configured. A positive value is the self-cleaning expiry bound (ADR-0085): the
// engine schedules a durable expiry timer at CreatedAt+TTL when an instance activates.
func (p *CompiledProcess) InstanceTtlNanos() int64 { return p.instanceTtlNanos }

// HistoryTtlNanos returns the process's history TTL in nanoseconds, or 0 when none is
// configured. A positive value is this definition's own retention max age (ADR-0144):
// the retention sweep hard-deletes a finished instance of this definition once it is
// older than the TTL and its events are provably exported. Zero falls back to the
// server-wide max age.
func (p *CompiledProcess) HistoryTtlNanos() int64 { return p.historyTtlNanos }

// SearchableVariables are the variable names this process declared an instance can
// be found by (atlas:searchable), in the order they were authored. nil when the
// process declares none.
func (p *CompiledProcess) SearchableVariables() []string { return p.searchableVars }

// HasSearchableVariables reports whether this process declares any. The engine asks
// this first on every variable write, so a process that declares none pays one
// comparison rather than a lookup.
func (p *CompiledProcess) HasSearchableVariables() bool { return len(p.searchableSet) > 0 }

// PersonalVariables are the variable names this process declared as personal data
// (ADR-0314), in the order they were authored.
func (p *CompiledProcess) PersonalVariables() []string { return p.personalVars }

// IsPersonal reports whether a variable name was declared personal. The engine asks it
// where a value crosses an edge — enciphering on the way in, deciphering on the way out —
// and never in an expression, because [Builder.Build] has already refused a process whose
// expressions read one.
func (p *CompiledProcess) IsPersonal(name string) bool {
	_, ok := p.personalSet[name]
	return ok
}

// DataSubjectVariable is the variable holding the id of the person this process's
// personal variables are about (ADR-0314), or "" when nothing is personal. An edge that
// enciphers reads this variable's value to find the data key; an edge that deciphers
// does not need it, because an enciphered value names its own subject.
func (p *CompiledProcess) DataSubjectVariable() string { return p.dataSubjectVar }

// HasPersonalVariables reports whether this process declares any, so a process that
// declares none pays one length check and nothing else.
func (p *CompiledProcess) HasPersonalVariables() bool { return len(p.personalSet) > 0 }

// IsSearchableVariable reports whether name is one of the declared names — the
// question the engine asks per variable write to decide whether the write is
// indexed. Resolved at deploy time (I5): this is a set lookup, not a parse.
func (p *CompiledProcess) IsSearchableVariable(name string) bool {
	_, ok := p.searchableSet[name]
	return ok
}

// searchableSet turns the authored order into the set the per-write question uses.
// nil for no declaration, so HasSearchableVariables is one length check.
func searchableSet(names []string) map[string]struct{} {
	if len(names) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(names))
	for _, n := range names {
		set[n] = struct{}{}
	}
	return set
}

// Intern returns the string for an interned index, or "" if out of range.
func (p *CompiledProcess) Intern(idx int32) string {
	if idx < 0 || int(idx) >= len(p.strings) {
		return ""
	}
	return p.strings[idx]
}

// ElementBpmnId returns the source BPMN element id for a node (the string id
// bpmn-js uses, e.g. "StartEvent_1"), or "" if the node index is out of range or
// no id was recorded. Used to map runtime element instances back onto a diagram.
func (p *CompiledProcess) ElementBpmnId(id int32) string {
	if id < 0 || int(id) >= len(p.elementIds) {
		return ""
	}
	return p.Intern(p.elementIds[id])
}

// ElementIndexOf is [CompiledProcess.ElementBpmnId] read backwards: the node index
// for a source BPMN element id, and false when the model has no such element. A
// caller that arrives with an id off a diagram — an operator clicking a shape —
// needs this direction to reach anything the engine keyed by node index.
//
// It is a scan of the id table rather than a map, because it answers one lookup per
// request on a read path and a model has tens to hundreds of elements. It is never
// called from the processor: the hot path deals in indices already (I5).
func (p *CompiledProcess) ElementIndexOf(bpmnId string) (int32, bool) {
	if bpmnId == "" {
		return 0, false
	}
	for i := range p.elementIds {
		if p.Intern(p.elementIds[i]) == bpmnId {
			return int32(i), true
		}
	}
	return 0, false
}

// ElementDocumentation returns the prose an author wrote about a node — its
// <bpmn:documentation> (ADR-0025) — or "" when the node is undocumented or the index is
// out of range. It is design-time metadata the engine never reads: it changes no
// execution, and is carried so a surface that shows an element to a person can read it
// here rather than re-parsing the model. The Tasks app uses it as a user task's work
// instruction.
func (p *CompiledProcess) ElementDocumentation(id int32) string {
	if id < 0 || int(id) >= len(p.elementDocs) {
		return ""
	}
	return p.Intern(p.elementDocs[id])
}

// RepairForm returns the form an operator should be offered when a token parks on this
// node with an incident (ADR-0169), or "" when the node names none or the index is out
// of range.
//
// It is a *better editor over an existing write path*, not a new one: the form names the
// variables worth looking at, and submitting it writes them through the same audited
// operator override the raw JSON editor uses (ADR-0098). The binding lives here, in the
// compiled model, because whoever authored the task is who knows which values its retry
// depends on — so it is versioned with the model, costs nothing at runtime, and rides an
// instance's migration (ADR-0162) rather than being runtime configuration that could
// drift from the task it describes.
func (p *CompiledProcess) RepairForm(id int32) string {
	if id < 0 || int(id) >= len(p.repairForms) {
		return ""
	}
	return p.Intern(p.repairForms[id])
}

// Documentation returns the process's own <bpmn:documentation> — the summary that
// describes the process as a whole — or "" if it has none.
func (p *CompiledProcess) Documentation() string { return p.Intern(p.documentation) }
