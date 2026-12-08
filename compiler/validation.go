package compiler

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/expr/feelers"
)

// This file is compiler stage 5 (compiler.md): graph-wide validation. Stages 1–4
// catch structural faults one element at a time as they are parsed (a bad FEEL
// expression, an unknown flow reference, an unsupported element) and fail on the
// first one. Stage 5 runs over the *linearized* graph, where topology is knowable,
// and reports every problem it finds at once — the shape ADR-0026's Problems panel
// and the future POST /api/v1/validate dry-run need.
//
// Invariant I5 ("compile, don't interpret"): every check here runs at deploy time
// on the immutable CompiledProcess. Nothing added here touches the processor hot
// path, applyToState, or runtime behavior — a model that compiled and ran before
// runs identically; validation only decides, at deploy, whether it is allowed to.

// Severity ranks a validation Problem. An error refuses deployment (compileProcess
// returns it as a fatal compile error, preserving the "fail at deploy, never at
// runtime" contract); a warning is informational and does not block a deploy. The
// string values are stable and chosen so the future JSON /validate endpoint and
// Problems panel (ADR-0026) can serialize them directly.
type Severity string

const (
	// SeverityError marks a problem that makes the model unrunnable or structurally
	// invalid, so the deploy is refused — the existing all-or-nothing compile-gate
	// behavior, now with a reason attached.
	SeverityError Severity = "error"
	// SeverityWarning marks a modeling smell that does not prevent the reachable
	// part of the process from executing correctly (e.g. dead, unreachable code).
	// It is surfaced to the author but never blocks a deploy.
	SeverityWarning Severity = "warning"
)

// Rule identifiers are stable machine slugs for the check that produced a Problem,
// so a UI can group, filter, or link to documentation by rule without parsing the
// human-readable Message (which is deliberately not a stable API). They are grouped
// by the three validation families of ROADMAP Milestone 1: reachability, gateway
// coverage, and scope consistency.
const (
	RuleReachability           = "reachability"
	RuleGatewayNoOutgoing      = "gateway.no-outgoing"
	RuleGatewayNoIncoming      = "gateway.no-incoming"
	RuleGatewayMultipleDefault = "gateway.multiple-default"
	RuleGatewayMissingDefault  = "gateway.missing-default"
	// RuleActivityMissingDefault marks an activity all of whose outgoing flows carry a
	// condition and which names no default flow: if no condition holds when it
	// completes, it has no flow to take and stops with an incident
	// (ADR-0574). A warning for the reason
	// RuleGatewayMissingDefault is one: whether a condition holds is data. With a single
	// outgoing flow it is also a shape BPMN forbids (clause 8.4.13: a conditional flow
	// from an activity needs at least one other outgoing flow), and the message says so.
	RuleActivityMissingDefault = "activity.missing-default"
	// RuleFlowConditionIgnored marks a sequence flow that carries a condition and leaves
	// an element that does not evaluate one: an event, a parallel gateway or an
	// event-based gateway. atlas takes the flow whenever its source completes. BPMN
	// forbids the condition on the two gateways (clause 8.4.13) and lets it gate the
	// flow of an event; atlas does neither yet, and says so instead of leaving the
	// author to find out (ADR-0574). A warning.
	RuleFlowConditionIgnored = "flow.condition-ignored"
	// RuleEndWithoutStart marks an end event in a process or sub-process that has no
	// start event. BPMN allows a level without a start event — it then starts at its
	// activities without an incoming flow — and forbids an end event on such a level
	// ("If there is an End Event, then there MUST be at least one Start Event", clause
	// 10.5.2). An error at deploy; a stored definition still reloads (ADR-0177,
	// ADR-0393; ADR-0575).
	RuleEndWithoutStart = "scope.end-without-start"
	// RuleProcessNoEntry marks a process that has no start event and no activity
	// without an incoming sequence flow: an instance of it would hold no token and
	// never end (ADR-0575). An error.
	RuleProcessNoEntry       = "process.no-entry"
	RuleBoundaryIncomingFlow = "boundary.incoming-flow"
	RuleBoundaryInvalidHost  = "boundary.invalid-host"
	RuleFlowCrossScope       = "flow.cross-scope"
	// RuleStartIncomingFlow marks a start event that is the target of a sequence flow.
	// BPMN gives a start event no incoming flow; atlas used to deploy one and run the
	// flow back into it (ADR-0547). An error at deploy; a stored definition still
	// reloads (ADR-0177, ADR-0393).
	RuleStartIncomingFlow = "start.incoming-flow"
	// RuleEndOutgoingFlow marks an end event that is the source of a sequence flow.
	// BPMN gives an end event no outgoing flow; atlas used to deploy one and never take
	// the flow, so whatever the author drew after it silently did not run (ADR-0547).
	RuleEndOutgoingFlow = "end.outgoing-flow"
	// RuleGatewayDefaultNotOutgoing marks an exclusive or inclusive gateway whose
	// default attribute names a flow that does not leave that gateway. Naming another
	// gateway's flow made it *that* gateway's default and mis-routed it (ADR-0547).
	RuleGatewayDefaultNotOutgoing = "gateway.default-not-outgoing"
	// RuleComplexActivation marks a complex gateway with no activation condition
	// (ADR-0551). BPMN allows one to be absent and says nothing about what that means,
	// so atlas refuses the deploy rather than guess.
	RuleComplexActivation = "complex.activation-condition"
	// RuleComplexResetToken marks a complex gateway outgoing flow that also receives a
	// token on reset: one without a condition, or the default. Table 13.5 evaluates the
	// outgoing flows again on reset, and §10.6.5 recommends that each flow get a token on
	// activation or on reset but not both, using waitingForStart in its condition. A
	// warning, because the double token can be intended (ADR-0551).
	RuleComplexResetToken = "complex.reset-token"
	// RuleAdHocSequential marks an element inside a sequential ad-hoc subprocess that
	// would run two of its activities side by side: a gateway that forks, an activity
	// or event with several outgoing flows, a non-interrupting boundary event or a
	// non-interrupting event subprocess. ordering="Sequential" says only one activity
	// is performed at a time (BPMN 2.0.2 Table 10.22), and atlas keeps that by starting
	// the next entry activity when the scope has nothing running; it does not hold a
	// token back that a fork inside the scope sets off. So the model that asks for both
	// is refused rather than run with two activities at once
	// (ADR-0578).
	RuleAdHocSequential = "adhoc.sequential-concurrency"
	// RuleAdHocPositionWritten marks a variable the model writes under the name
	// AdHocPositionVariable in a process with a sequential ad-hoc subprocess. The
	// container keeps the position of the entry activity whose turn it is under that
	// name, in its own scope, and reads it back when the scope has drained. A write to
	// it from inside the container moves the sequence or ends it. A warning: the rule
	// sees the writes a model declares (mappings, result variables), not the variables
	// a worker hands back with a job (ADR-0578).
	RuleAdHocPositionWritten = "adhoc.position-written"
	// RuleComplexBindingShadowed marks a variable written under a name a complex
	// gateway binds in its own expressions: activationCount and activatedFlows in the
	// activation condition, waitingForStart in its outgoing conditions. The gateway's
	// value wins there, so the variable is invisible exactly where its name suggests it
	// matters. A warning, because elsewhere the variable reads as usual (ADR-0551).
	RuleComplexBindingShadowed = "complex.binding-shadowed"
	// RuleAgentTool marks a tool of an agent-driven ad-hoc that gives the model nothing to
	// go on: an entry activity with no <bpmn:documentation>, so the model is told the tool
	// exists and not what it is for (ADR-0253). A
	// warning, not an error: the tool still runs, and a model that guesses well enough is
	// not an unrunnable model — but it is one nobody can predict.
	RuleAgentTool = "agent.tool"
	// RuleErrorUnhandled marks an error end event with no statically matching enclosing
	// error boundary or error event subprocess in the same process (ADR-0089). A warning,
	// not an error: the catch may live at a call-activity caller one process cannot see,
	// and the runtime incident is the real terminal for a truly uncaught error.
	RuleErrorUnhandled = "error.unhandled"
	// RuleCancelEndOutsideTransaction marks a cancel end event whose enclosing scope is not a
	// transaction — an error, since BPMN allows a cancel end only within a <transaction> (ADR-0108).
	RuleCancelEndOutsideTransaction = "cancel.end-outside-transaction"
	// RuleCancelBoundaryInvalidHost marks a cancel boundary attached to something other than a
	// transaction — an error, since a cancel boundary may attach only to a <transaction> (ADR-0108).
	RuleCancelBoundaryInvalidHost = "cancel.boundary-invalid-host"
	// RuleTransactionNoCancelBoundary marks a transaction that has a cancel end event but no
	// cancel boundary (ADR-0108). A warning: the cancellation tears the transaction down with
	// no recovery route, usually a modeling mistake, but not structurally invalid.
	RuleTransactionNoCancelBoundary = "transaction.no-cancel-boundary"
	// RuleEventGatewayTarget marks an event-based gateway whose outgoing flow leads to a
	// non-catch element — an error, since a deferred choice can only race catch events
	// (message/timer/signal intermediate catch); a task or gateway cannot participate (ADR-0110).
	RuleEventGatewayTarget = "event-gateway.invalid-target"
	// RuleTimerStartSchedule marks a timer start event whose constant FEEL schedule cannot be
	// resolved to a valid duration/date/cycle at deploy (ADR-0111). It is an error: a start
	// schedule that will not resolve arms nothing, so the process would silently never trigger.
	// A start-event FEEL schedule is compiler-constant (references no variables, ADR-0056), so it
	// evaluates the same way at deploy as at arm and can be checked without an instance.
	RuleTimerStartSchedule = "timer.start-schedule"
	// RuleLoopUnbounded marks a standard loop whose only bound is its FEEL condition
	// (ADR-0133): nothing in the model says how often it may run, so a condition that
	// never turns false loops until the instance is cancelled. A warning, not an error
	// — such a loop is legal BPMN and often correct — and the engine's safety ceiling
	// stops a runaway; the warning is what turns the bound into a stated decision.
	RuleLoopUnbounded = "loop.unbounded"
	// RuleLoopCounterMapping marks a looping activity whose zeebe:ioMapping writes the
	// name the loop's own counter uses (ADR-0077/ADR-0133). An error: the mapping lands
	// in the very scope the engine binds loopCounter into, so it overwrites the fact the
	// loop reads to know which round just finished — every round then looks like the
	// first, the loop never reaches its maximum, and it repeats until someone cancels
	// the instance. Map to a different name and read loopCounter as it is.
	RuleLoopCounterMapping = "loop.counter-mapping"
	// RuleDottedTarget marks a model that writes to a variable name containing a dot —
	// a result variable, an I/O mapping target, a loop's input element or output
	// collection. An error: Atlas writes a *variable of that name*, it does not write a
	// field inside a structure, so `customers.gesamtumsatz` silently produces a variable
	// literally called that beside the `customers` it was meant to extend. The author
	// finds out by reading the variable list and wondering, which is exactly the kind of
	// quiet wrong answer a deploy check exists to prevent.
	RuleDottedTarget = "variable.dotted-target"
	// RuleVariableShadowsDataObject marks a model that writes a variable under the name
	// of one of its own data objects. A warning, not an error: it is legal, and one
	// name for one idea is a reasonable thing to want. But the two are not one thing.
	// A data object carries a type, a data state and a recorded history; a variable
	// carries a value. They live in separate records and are written by separate
	// events, and a FEEL expression can see only the variable — an object is readable
	// solely through a data input association, which copies it into a variable. So a
	// write to either leaves the other as it was, and two things drift apart under one
	// name while every expression in the model quietly means just one of them.
	RuleVariableShadowsDataObject = "variable.shadows-data-object"

	// RuleDecisionVersionTag marks a business rule task bound with Camunda's
	// `versionTag`, which Atlas cannot honour: a decision version carries no tag
	// here. It used to be read as latest, so a model that pinned a tag ran whatever
	// was newest. A deploy refuses it; a definition already deployed with one is
	// brought back on reload and keeps the behaviour it had (ADR-0177,
	// ADR-0423).
	RuleDecisionVersionTag = "decision.version-tag"

	// RuleConditionalStart marks a conditional start event at the root of a process
	// whose condition reads a name other than environment. Such a start runs on the
	// environment values the installation holds
	// (ADR-0582); any other name would be
	// instance data, which the clause rules out (BPMN 2.0.2 Table 10.84) and which a
	// start has none of, so the condition would read null there and never be met. A
	// deploy refuses it; a definition already deployed with one is brought back on
	// reload, where the name reads null (ADR-0177, ADR-0393).
	RuleConditionalStart = "start.conditional"

	// RuleEventGatewayKind marks an event-based gateway of a kind atlas does not run:
	// eventGatewayType="Parallel" on a gateway that does not start the process or leads
	// to fewer than two events, or instantiate="true" in a form that cannot start the
	// process — with an incoming flow, inside a sub-process, or as one of several. atlas runs the
	// exclusive deferred choice inside a running instance (ADR-0110) and, for one
	// gateway without an incoming flow at the process level, at the process's start
	// (ADR-0576), where it also runs the Parallel kind
	// (ADR-0577). It used to run every marked gateway as
	// the in-instance choice, so the model deployed and did something other than its
	// diagram says. A deploy refuses it; a definition already deployed with one is
	// brought back on reload and keeps the behaviour it had (ADR-0177, ADR-0393, #804).
	RuleEventGatewayKind = "event-gateway.kind"
	// RuleEventMultipleDefinitions refuses an event that carries more than one event
	// definition, or is marked parallelMultiple="true": a Multiple or Parallel Multiple
	// event, of which atlas would run only one definition (ADR-0585).
	RuleEventMultipleDefinitions = "event.multiple-definitions"
	// RuleReceiveTaskInstantiate refuses a receive task marked instantiate="true", which
	// BPMN lets create the process instance and atlas runs as an ordinary receive task
	// (ADR-0585).
	RuleReceiveTaskInstantiate = "receive-task.instantiate"
	// RuleEventDefinitionRef refuses an event that refers to an event definition with
	// eventDefinitionRef, which atlas does not read, so the event would run without the
	// trigger or result it names (ADR-0585, amendment of 2026-12-08).
	RuleEventDefinitionRef = "event.definition-ref"

	// The wizard rules (ADR-0449). A wizard is an embedded subprocess marked
	// atlas:wizard: one sitting of one filler, walked user task by user task.
	//
	// RuleWizardValue marks an atlas:wizard value that names no kind. An error: the
	// author meant something by it, and whatever it was would silently not happen.
	RuleWizardValue = "wizard.value"
	// RuleWizardNested marks a wizard inside a wizard. An error: a filler sees one
	// sitting at a time, so a sitting within a sitting has no meaning they could see.
	RuleWizardNested = "wizard.nested"
	// RuleWizardEventSubProcess marks an event subprocess marked as a wizard. An
	// error: nobody enters an event subprocess, so there is no filler to carry.
	RuleWizardEventSubProcess = "wizard.event-subprocess"
	// RuleWizardPublicAssignment marks a user task inside a public wizard that names an
	// assignee or candidate groups. An error: the holder of a public wizard's step is
	// whoever holds the sitting's pass, and a second answer to "who holds this" is one
	// too many.
	RuleWizardPublicAssignment = "wizard.public-assignment"
	// RuleWizardWait marks an element inside a wizard that waits on something other
	// than the filler: a message, a signal, a timer, a condition, an event-based race,
	// or a called process, whose steps live in another instance the continuation does
	// not follow. A warning: it runs, but the filler is left looking at a screen that
	// says to wait.
	RuleWizardWait = "wizard.wait"
	// RuleWizardNoTimeout marks a wizard with no interrupting timer boundary event. A
	// warning: a sitting nobody finishes then stays open for good. For a public wizard
	// the publication of a start link refuses it (UntimedPublicWizard), because there
	// every abandoned attempt of an anonymous visitor would stay a live instance.
	RuleWizardNoTimeout = "wizard.no-timeout"

	// The answer rules (ADR-0523). A user task marked
	// atlas:answeredBy="link" may be answered by whoever holds the link a mail task
	// naming it with answerTask carries.
	//
	// RuleAnswerValue marks an atlas:answeredBy value that names no way of answering. An
	// error: the author meant something by it, and whatever it was would not happen.
	RuleAnswerValue = "answer.value"
	// RuleAnswerForm marks a task answered by link with no form. An error: the page the
	// link opens has nothing to show and nothing to submit.
	RuleAnswerForm = "answer.form"
	// RuleAnswerMultiInstance marks a multi-instance task answered by link. An error: one
	// link names the task, and cannot say which of its iterations it answers.
	RuleAnswerMultiInstance = "answer.multi-instance"
	// RuleAnswerTask marks a mail task whose answerTask names no user task answered by
	// link. An error: either the link would open nothing, or it would open a task that
	// never agreed to be answered by whoever holds a mail.
	RuleAnswerTask = "answer.task"
	// RuleAnswerOperation marks answerTask on a mailbox operation other than send. An
	// error: only a message this task sends can carry a link.
	RuleAnswerOperation = "answer.operation"
	// RuleAnswerUnshown marks a mail task that names a task to answer and whose subject,
	// body and HTML body never read answerLink. An error: the mail would go out without
	// the one thing it is for.
	RuleAnswerUnshown = "answer.unshown"
	// RuleAnswerUnsent marks a task answered by link that no mail task names. A warning:
	// it runs, and can be answered in the Tasks app, but nobody is sent its link.
	RuleAnswerUnsent = "answer.unsent"

	// The password rules (ADR-0526). A
	// password is set by its owner through a one-time link; a process never carries one.
	//
	// RulePasswordOperation marks passwordFor on a mailbox operation other than send. An
	// error: only a message this task sends can carry a link.
	RulePasswordOperation = "password.operation"
	// RulePasswordUnshown marks a mail task that names an account with passwordFor and
	// whose subject, body and HTML body never read passwordLink. An error: the mail would
	// go out without the one thing it is for.
	RulePasswordUnshown = "password.unshown"
	// RuleUserPassword marks a user-provisioning task that carries a password, or that
	// sets one (operation="set-password"). An error: the password would be a process
	// variable — an event in the log for as long as the log is kept, readable by everybody
	// who reads the instance. create makes an account awaiting activation instead, and the
	// owner sets the password through the link a mail task with passwordFor carries.
	RuleUserPassword = "user.password"
)

// eventGatewayKind is one event-based gateway marked as a kind atlas does not run,
// recorded at compile time for stage 5 (RuleEventGatewayKind).
// defaultDeclaration records that a gateway's default attribute named a flow, so stage 5
// can check the flow leaves that gateway (RuleGatewayDefaultNotOutgoing, ADR-0547).
type defaultDeclaration struct {
	Gateway int32 // the declaring gateway node
	Flow    int32 // the flow its default attribute named
}

type eventGatewayKind struct {
	Node        int32
	Instantiate bool // instantiate="true": the gateway starts the instance
	Parallel    bool // eventGatewayType="Parallel": it waits for every event
}

// Rule slugs for whole-model dry-run findings that [ValidateModel] raises outside
// the per-node graph checks — a fault that stops the compile before a linearized
// graph exists, so it cannot be anchored the way the graph rules above are.
const (
	// RuleParse marks a document that will not decode at all, or a model with no
	// executable process — a model-level failure with no single owning element.
	RuleParse = "parse"
	// RuleCompile marks a per-process failure in an earlier compile stage (an
	// unknown flow reference, a bad FEEL expression) — the pool named nothing the
	// graph checks could inspect, so its error is surfaced as one Problem instead.
	RuleCompile = "compile"
	// RuleNullCall marks a stored definition brought back across a reload although
	// it calls a FEEL function this build does not have (ADR-0388). The call keeps
	// compiling to the constant null it has always been, because that is what the
	// definition has been running as; the record is how the operator is told to fix
	// the model, instead of the server refusing to start
	// (ADR-0393). A deploy never raises it —
	// there the same fault is a refusal.
	RuleNullCall = "feel.null-call"

	// RuleConstantName marks a stored definition brought back across a reload although
	// one of its constants is not named in capitals (or takes a reserved name), which a
	// deploy has refused since constant names were written in capitals (ADR-0454,
	// amended). An error, reported rather than raised: the model ran under the name it
	// has, and refusing it on a restart would take the server down for a spelling.
	RuleConstantName = "constant.name"

	// RuleConstantConflict marks a stored definition brought back across a reload although
	// one of its constants contradicts the rest of it — a variable it asks for, declares
	// personal or writes, or a fact the constant's namespace carries — which a deploy
	// refuses (ADR-0454, ADR-0456). 0.12.0 deployed such models before the namespaces
	// made a variable called application one of them. An error, reported rather than
	// raised: the process still runs, its constant seeded first and the write that would
	// replace it dropped, and refusing it on a restart would take the server down
	// (ADR-0393).
	RuleConstantConflict = "constant.conflict"
)

// Problem is one structured validation finding on a compiled process, shaped for
// ADR-0026's Problems panel and the future POST /api/v1/validate endpoint. Element
// is the source BPMN element id it anchors to (the id bpmn-js uses, e.g.
// "Gateway_1"; "" for a process-level finding or a node compiled without a source
// id); Severity ranks it; Rule is the stable machine slug of the check that raised
// it; Message is a human-readable explanation.
type Problem struct {
	Element  string   `json:"element"`
	Severity Severity `json:"severity"`
	Rule     string   `json:"rule"`
	Message  string   `json:"message"`
}

// Validate runs the compiler's graph-wide checks (compiler.md stage 5, ROADMAP
// Milestone 1) over a linearized CompiledProcess and returns every structured
// Problem it finds — not just the first — so a Problems panel can list them all in
// one pass. It never mutates cp and is safe to call concurrently on an immutable
// process. compileProcess calls it as the final compile stage and refuses the
// deploy when [HasErrors] holds; the future /validate dry-run returns the full
// list (errors and warnings) verbatim.
//
// Problems are returned in a deterministic order — by check family, then by node
// or flow index within each — so a caller (and a test) sees a stable sequence.
func Validate(cp *CompiledProcess) []Problem {
	var ps []Problem
	ps = append(ps, checkReachability(cp)...)
	ps = append(ps, checkGateways(cp)...)
	ps = append(ps, checkEventFlowEnds(cp)...)
	ps = append(ps, checkDefaultDeclarations(cp)...)
	ps = append(ps, checkConditionalFlowSources(cp)...)
	ps = append(ps, checkImplicitStart(cp)...)
	ps = append(ps, checkComplexGateways(cp)...)
	ps = append(ps, checkSequentialAdHocs(cp)...)
	ps = append(ps, checkAdHocPositionWritten(cp)...)
	ps = append(ps, checkScopes(cp)...)
	ps = append(ps, checkErrorHandling(cp)...)
	ps = append(ps, checkTransactions(cp)...)
	ps = append(ps, checkTimerStartSchedules(cp)...)
	ps = append(ps, checkConditionalStarts(cp)...)
	ps = append(ps, checkEventGatewayKinds(cp)...)
	ps = append(ps, checkUnreadForms(cp)...)
	ps = append(ps, checkLoopBounds(cp)...)
	ps = append(ps, checkLoopCounterMappings(cp)...)
	ps = append(ps, checkDottedTargets(cp)...)
	ps = append(ps, checkVariableShadowsDataObject(cp)...)
	ps = append(ps, checkAgentTools(cp)...)
	ps = append(ps, checkAgentLimits(cp)...)
	ps = append(ps, checkDecisionBindings(cp)...)
	ps = append(ps, checkWizards(cp)...)
	ps = append(ps, checkAnswerLinks(cp)...)
	ps = append(ps, checkPasswords(cp)...)
	return ps
}

// answerLinkVariable is the variable a mail task's subject and bodies read the link of
// its answer task under (ADR-0523).
const answerLinkVariable = "answerLink"

// AnswerLinkVariable is [answerLinkVariable] for the packages that resolve a mail task.
const AnswerLinkVariable = answerLinkVariable

// checkAnswerLinks holds tasks answered by link and the mail tasks that carry their links
// to the shape ADR-0523 gives them.
func checkAnswerLinks(cp *CompiledProcess) []Problem {
	var ps []Problem
	for _, id := range cp.invalidAnsweredBy {
		ps = append(ps, problem(cp, id, SeverityError, RuleAnswerValue,
			fmt.Sprintf(`%s has an atlas:answeredBy value atlas does not know: "link" lets whoever holds the link a mail task carries answer it`,
				describeNode(cp, id))))
	}
	// The mail tasks in node order, so the problems come out in a stable order.
	mails := make([]int32, 0, len(cp.answerTasks))
	for id := range cp.answerTasks {
		mails = append(mails, id)
	}
	slices.Sort(mails)
	sent := map[int32]bool{}
	for _, id := range mails {
		ref, _ := cp.AnswerTask(id)
		d := cp.ConnectorTask(cp.nodes[id].Detail)
		target, ok := cp.ElementIndexOf(ref)
		switch {
		case !ok || cp.nodes[target].Type != TypeUserTask:
			ps = append(ps, problem(cp, id, SeverityError, RuleAnswerTask,
				fmt.Sprintf("%s names %q as the task its link answers, which is not a user task of this process", describeNode(cp, id), ref)))
		case !cp.UserTask(cp.nodes[target].Detail).AnsweredByLink:
			ps = append(ps, problem(cp, id, SeverityError, RuleAnswerTask,
				fmt.Sprintf(`%s names the user task %q as the task its link answers, but that task does not say atlas:answeredBy="link"; mark it, so the task itself states that whoever holds the mail may answer it`, describeNode(cp, id), ref)))
		case !scopeEncloses(cp, cp.nodes[id].FlowScope, target):
			// The link is bound to the scope the mail is sent from, so it opens only a task
			// in that scope or below it.
			ps = append(ps, problem(cp, id, SeverityError, RuleAnswerTask,
				fmt.Sprintf("%s names the user task %q, which lies outside the scope the mail is sent from; a link opens only a task in that scope or within it, so send the mail from the task's own scope", describeNode(cp, id), ref)))
		default:
			sent[target] = true
		}
		if d.MailOp != "" {
			ps = append(ps, problem(cp, id, SeverityError, RuleAnswerOperation,
				fmt.Sprintf("%s performs the mailbox operation %q and names a task to answer; only a message the task sends can carry a link", describeNode(cp, id), d.MailOp)))
			continue
		}
		if !mailReads(d, answerLinkVariable) {
			ps = append(ps, problem(cp, id, SeverityError, RuleAnswerUnshown,
				fmt.Sprintf("%s names %q as the task its link answers, but neither its subject nor its bodies show %s; put it in the body, as an expression (= ... + %s) or a template ({{%s}})",
					describeNode(cp, id), ref, answerLinkVariable, answerLinkVariable, answerLinkVariable)))
		}
	}
	for i := range cp.nodes {
		id := int32(i)
		n := &cp.nodes[i]
		if n.Type != TypeUserTask || !cp.UserTask(n.Detail).AnsweredByLink {
			continue
		}
		if cp.UserTask(n.Detail).FormId < 0 {
			ps = append(ps, problem(cp, id, SeverityError, RuleAnswerForm,
				fmt.Sprintf("%s is answered by link and has no form, so the page its link opens has nothing to ask; bind a form to it", describeNode(cp, id))))
		}
		if n.MultiInstance >= 0 {
			ps = append(ps, problem(cp, id, SeverityError, RuleAnswerMultiInstance,
				fmt.Sprintf("%s is answered by link and is multi-instance; its link names the task and cannot say which iteration it answers", describeNode(cp, id))))
		}
		if !sent[id] {
			ps = append(ps, problem(cp, id, SeverityWarning, RuleAnswerUnsent,
				fmt.Sprintf("%s is answered by link, but no mail task of this process names it with answerTask, so nobody is sent its link", describeNode(cp, id))))
		}
	}
	return ps
}

// passwordLinkVariable is the variable a mail task's subject and bodies read the password
// link of the account its passwordFor names under
// (ADR-0526).
const passwordLinkVariable = "passwordLink"

// PasswordLinkVariable is [passwordLinkVariable] for the packages that resolve a mail task.
const PasswordLinkVariable = passwordLinkVariable

// checkPasswords holds the two places a password could enter a process to the rule that
// it never does: a user-provisioning task carries none, and a mail task that names an
// account shows its link and sends nothing else
// (ADR-0526).
func checkPasswords(cp *CompiledProcess) []Problem {
	var ps []Problem
	mails := make([]int32, 0, len(cp.passwordFor))
	for id := range cp.passwordFor {
		mails = append(mails, id)
	}
	slices.Sort(mails)
	for _, id := range mails {
		d := cp.ConnectorTask(cp.nodes[id].Detail)
		if d.MailOp != "" {
			ps = append(ps, problem(cp, id, SeverityError, RulePasswordOperation,
				fmt.Sprintf("%s performs the mailbox operation %q and names an account with passwordFor; only a message the task sends can carry a password link", describeNode(cp, id), d.MailOp)))
			continue
		}
		if !mailReads(d, passwordLinkVariable) {
			ps = append(ps, problem(cp, id, SeverityError, RulePasswordUnshown,
				fmt.Sprintf("%s names an account with passwordFor, but neither its subject nor its bodies show %s; put it in the body, as an expression (= ... + %s) or a template ({{%s}})",
					describeNode(cp, id), passwordLinkVariable, passwordLinkVariable, passwordLinkVariable)))
		}
	}
	for i := range cp.nodes {
		id := int32(i)
		n := &cp.nodes[i]
		if n.Type != TypeConnectorTask {
			continue
		}
		d := cp.ConnectorTask(n.Detail)
		if d.JobType != UserConnectorJobTypeIndex {
			continue
		}
		switch {
		case cp.Intern(d.UserOp) == "set-password":
			ps = append(ps, problem(cp, id, SeverityError, RuleUserPassword,
				fmt.Sprintf("%s sets a password; a process never carries one. Send the account its link instead: a mail task with passwordFor, whose body shows %s", describeNode(cp, id), passwordLinkVariable)))
		case d.UserPassword.Literal != "" || d.UserPassword.Expr != nil:
			ps = append(ps, problem(cp, id, SeverityError, RuleUserPassword,
				fmt.Sprintf("%s carries a password; a process never carries one. Drop the password attribute: the account is created awaiting activation, and a mail task with passwordFor sends its owner the link to set one", describeNode(cp, id))))
		}
	}
	return ps
}

// scopeEncloses reports whether scope (a node id, -1 for the process) is node's flow
// scope or encloses it.
func scopeEncloses(cp *CompiledProcess, scope, node int32) bool {
	for s, depth := cp.nodes[node].FlowScope, 0; depth < len(cp.nodes); depth++ {
		if s == scope {
			return true
		}
		if s < 0 {
			return false
		}
		s = cp.nodes[s].FlowScope
	}
	return false
}

// mailReads reports whether a mail task's subject, body or HTML body reads the variable
// name, as an expression or through a template's placeholders.
func mailReads(d *ConnectorTaskDetail, name string) bool {
	for _, e := range []RestExpr{d.MailSubject, d.Body, d.BodyHTML} {
		if e.Expr != nil && slices.Contains(e.Expr.Inputs(), name) {
			return true
		}
	}
	for _, t := range []*feelers.Template{d.MailSubjectTmpl, d.BodyTmpl, d.BodyHTMLTmpl} {
		if t != nil && slices.Contains(t.Inputs(), name) {
			return true
		}
	}
	return false
}

// checkWizards holds a wizard subprocess to the shape ADR-0449 gives it: a known kind,
// not nested, not event-triggered, bounded by a timer, steps in a public wizard
// addressed to nobody, and nothing inside it that waits on anyone but the filler.
func checkWizards(cp *CompiledProcess) []Problem {
	var ps []Problem
	for _, id := range cp.invalidWizards {
		ps = append(ps, problem(cp, id, SeverityError, RuleWizardValue,
			fmt.Sprintf(`%s has an atlas:wizard value atlas does not know: it is "internal" for signed-in fillers or "public" for the anonymous filler of a public start link`,
				describeNode(cp, id))))
	}
	for i := range cp.nodes {
		id := int32(i)
		n := &cp.nodes[i]
		if n.Wizard != WizardNone {
			if n.EventSub >= 0 {
				// The refusal is the whole answer: a timer on it or a wizard around it
				// cannot make an event subprocess something a filler walks.
				ps = append(ps, problem(cp, id, SeverityError, RuleWizardEventSubProcess,
					fmt.Sprintf("%s is an event subprocess marked as a wizard: nobody enters an event subprocess, so there is no filler to carry from step to step", describeNode(cp, id))))
				continue
			}
			if outer := cp.EnclosingWizard(id); outer >= 0 {
				ps = append(ps, problem(cp, id, SeverityError, RuleWizardNested,
					fmt.Sprintf("%s is a wizard inside the wizard %q: a filler walks one sitting at a time, so remove the mark from one of them", describeNode(cp, id), cp.ElementBpmnId(outer))))
			}
			if !cp.timedOut(id) {
				ps = append(ps, problem(cp, id, SeverityWarning, RuleWizardNoTimeout,
					fmt.Sprintf("%s is a wizard with no interrupting timer boundary event, so a sitting nobody finishes stays open for good; attach one to say when it is abandoned", describeNode(cp, id))))
			}
			continue
		}
		w := cp.EnclosingWizard(id)
		if w < 0 {
			continue
		}
		switch n.Type {
		case TypeUserTask:
			if d := cp.UserTask(n.Detail); cp.nodes[w].Wizard == WizardPublic && addressed(d) {
				ps = append(ps, problem(cp, id, SeverityError, RuleWizardPublicAssignment,
					fmt.Sprintf("%s is a step of the public wizard %q and names an assignee or candidate groups: a public wizard's steps belong to the anonymous filler who started it, so leave the assignment empty", describeNode(cp, id), cp.ElementBpmnId(w))))
			}
		case TypeReceiveTask, TypeMessageCatchEvent, TypeSignalCatchEvent, TypeTimerCatchEvent,
			TypeConditionalCatchEvent, TypeEventBasedGateway, TypeCallActivity:
			ps = append(ps, problem(cp, id, SeverityWarning, RuleWizardWait,
				fmt.Sprintf("%s inside the wizard %q waits on something other than the filler, who is left on a screen that says to wait; a called process's steps are not followed at all. Move it after the wizard", describeNode(cp, id), cp.ElementBpmnId(w))))
		}
	}
	return ps
}

// addressed reports whether a user task names anybody: an assignee or candidate
// groups, written as a literal or as an expression.
func addressed(d *UserTaskDetail) bool {
	return d.Assignee >= 0 || d.CandidateGroups >= 0 || d.AssigneeExpr != nil || d.CandidateGroupsExpr != nil
}

// checkDecisionBindings refuses a local business rule task bound with `versionTag`
// (RuleDecisionVersionTag). A central decision resolves through its worker, which
// has no binding here, so only local tasks are checked.
func checkDecisionBindings(cp *CompiledProcess) []Problem {
	var ps []Problem
	for id := range cp.nodes {
		if cp.nodes[id].Type != TypeBusinessRuleTask {
			continue
		}
		d := cp.BusinessRuleTask(cp.nodes[id].Detail)
		if d.Connector >= 0 || d.Binding != BindingVersionTag {
			continue
		}
		ps = append(ps, problem(cp, int32(id), SeverityError, RuleDecisionVersionTag,
			fmt.Sprintf("%s binds decision %q by versionTag, which atlas does not support; bind it to Latest, to a deployed version (atlas:version), or to Deployment",
				describeNode(cp, int32(id)), cp.Intern(d.DecisionId))))
	}
	return ps
}

// checkAgentTools warns about a tool the model cannot use well. A tool's description is
// the activity's own <bpmn:documentation> (ADR-0025), which is what a model reads to decide
// whether to call it; without one it sees a bare element id. The check is deliberately only
// a warning: an undescribed tool runs exactly as well as a described one, it is just chosen
// worse (ADR-0253).
func checkAgentTools(cp *CompiledProcess) []Problem {
	var ps []Problem
	for id := range cp.nodes {
		if cp.nodes[id].Type != TypeAdHocSubProcess {
			continue
		}
		d := cp.AdHoc(cp.nodes[id].Detail)
		if !d.AgentDriven {
			continue
		}
		for _, tool := range d.Tools {
			if strings.TrimSpace(cp.ElementDocumentation(tool.Element)) != "" {
				continue
			}
			ps = append(ps, Problem{
				Element:  cp.ElementBpmnId(tool.Element),
				Severity: SeverityWarning,
				Rule:     RuleAgentTool,
				Message: fmt.Sprintf("%s is a tool of the agent-driven ad-hoc subprocess %q but has no documentation — "+
					"the agent is told the tool exists and not what it is for; describe when to use it, when not to, and what it returns",
					describeNode(cp, tool.Element), cp.ElementBpmnId(int32(id))),
			})
		}
	}
	return ps
}

// HasErrors reports whether any Problem is error severity — the condition under
// which a deploy is refused. Warnings alone leave a model deployable.
func HasErrors(ps []Problem) bool {
	for i := range ps {
		if ps[i].Severity == SeverityError {
			return true
		}
	}
	return false
}

// ValidateModel runs the compiler's real parse → resolve → build → validate
// pipeline over a BPMN model as a *dry run* — it mints no keys, registers no
// definition, and starts no instance — and returns every validation Problem
// (errors and warnings) across all of the model's executable pools. It is the
// single source of validation truth behind ADR-0026's Problems panel and the
// POST /api/v1/validate endpoint: the panel never re-implements these rules
// (that would be the interpret-don't-compile failure mode I5 forbids), it renders
// what this returns.
//
// Unlike ParseAll, which stops at the first fault so a deploy fails fast, the dry
// run reports everything at once — that is what a Problems panel needs. Faults the
// graph checks cannot anchor to a node still surface as Problems so the panel
// renders them uniformly: a document that will not parse, or a model with no
// executable process, becomes one RuleParse error; a pool that fails an earlier
// compile stage becomes one RuleCompile error rather than aborting the whole run
// and blinding the panel to the other pools.
//
// The returned error is always nil today — every modeling fault is reported as a
// Problem, not an error — but the signature keeps an error so a future source
// that does I/O can report a read failure distinctly from a modeling one.
func ValidateModel(r io.Reader) ([]Problem, error) {
	defs, docs, agentParams, order, forms, err := decodeDefinitions(r)
	if err != nil {
		return []Problem{{Severity: SeverityError, Rule: RuleParse, Message: err.Error()}}, nil
	}
	// A dry run answers "would this deploy", so it compiles as a deploy does.
	g := strictFEEL
	resolveMsg := buildMessageResolver(defs, g)
	resolveSig := buildSignalResolver(defs)
	resolveErr := buildErrorResolver(defs)
	resolveEsc := buildEscalationResolver(defs)
	resolveOp := buildOperationResolver(defs)
	resolveItem := buildItemTypeResolver(defs)
	resolveStore := buildDataStoreResolver(defs)
	var ps []Problem
	executable := 0
	for _, proc := range defs.Processes {
		if !declaresSomethingToRun(&proc) {
			continue // black-box pool: nothing to run, so nothing to validate (ParseAll skips it too)
		}
		// The key is irrelevant to a dry run — the compiled process is inspected and
		// discarded, never registered — so a per-pool ordinal keeps it deterministic
		// without touching the server's key counter.
		cp, cerr := compileProcess(uint64(executable), 1, proc, resolveMsg, resolveSig, resolveErr, resolveEsc, resolveOp, resolveItem, resolveStore, docs, agentParams, order, forms, g)
		executable++
		if cerr != nil {
			// A graph-level failure carries its element-anchored Problems; hand them
			// through verbatim. Any other compile error stopped before the graph
			// existed, so report it as one unanchored compile Problem.
			var ve *ValidationError
			if errors.As(cerr, &ve) {
				ps = append(ps, ve.Problems...)
				continue
			}
			// An element-local fault carries its element when the compile site named one
			// (ADR-0547); the rule stays RuleCompile and the message is unchanged.
			p := Problem{Severity: SeverityError, Rule: RuleCompile, Message: cerr.Error()}
			var ee *ElementError
			if errors.As(cerr, &ee) {
				p.Element = ee.Element
			}
			ps = append(ps, p)
			continue
		}
		ps = append(ps, Validate(cp)...)
	}
	if executable == 0 {
		ps = append(ps, Problem{
			Severity: SeverityError,
			Rule:     RuleParse,
			Message:  noExecutableProcess,
		})
	}
	return ps, nil
}

// ValidationError is the fatal compile error compileProcess returns when
// graph-wide validation finds an error-severity Problem, so a deploy is refused
// (invariant I5, preserving today's compile-gate behavior). It carries the full
// Problem list — warnings included — so a caller that wants the structured findings
// (a future /validate endpoint reusing the compile path) can recover them with a
// type assertion; Error() renders only the error-severity findings into one line,
// matching how the other compile failures read.
type ValidationError struct {
	Problems []Problem
	// Process is the compiled process the gate refused. The model is fully compiled
	// by the time stage 5 runs — validation decides whether it may be *deployed*, it
	// does not decide whether it can run (I5) — so the reload path, which re-reads a
	// definition that passed the gate of its own day, can take the process from here
	// instead of losing it to the gate a second time
	// (ADR-0177). compileProcess always sets it; it is
	// still the zero value of the field, so a caller checks it before use.
	Process *CompiledProcess
}

func (e *ValidationError) Error() string {
	return "compiler: validation failed: " + SummarizeProblems(e.Problems)
}

// SummarizeProblems renders the error-severity Problems into one line — the same
// reading [ValidationError.Error] gives a refused deploy, available to a caller
// that holds the findings rather than the error (the reload path logs them).
// Warnings are left out: they name a smell, not a reason anything was refused.
func SummarizeProblems(ps []Problem) string {
	var b strings.Builder
	for _, p := range ps {
		if p.Severity != SeverityError {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "%s (%s)", p.Message, p.Rule)
	}
	return b.String()
}

// checkReachability flags every flow node not reachable from a start event by
// following sequence flows — dead code (compiler.md). It is a warning, not an
// error: an unreachable element cannot break the reachable part of the process
// (no token ever enters it), so it is a modeling smell worth surfacing but not a
// reason to refuse a deploy. A boundary event is reachable when its host is (a
// token never flows *into* a boundary; it is armed by the running host), so the
// walk treats a reached host's attached boundary events as reached and continues
// from their outgoing flows.
func checkReachability(cp *CompiledProcess) []Problem {
	reachable := make([]bool, len(cp.nodes))
	var stack []int32
	push := func(id int32) {
		if !reachable[id] {
			reachable[id] = true
			stack = append(stack, id)
		}
	}
	for _, s := range cp.startEvents {
		push(s)
	}
	// An event-based gateway that starts the process has no incoming flow by
	// definition; it is the head of the events it chooses between, not dead code.
	for _, g := range cp.startGateways {
		push(g)
	}
	// An event subprocess is reached via its start event's trigger, not by a token
	// flowing in, so seed each event-subprocess container as a reachability root — the
	// subprocess case below then reaches its inner nodes (ADR-0082).
	for id := range cp.nodes {
		if cp.nodes[id].EventSub >= 0 {
			push(int32(id))
		}
	}
	// A compensation handler is reached when its compensation throw runs, not by a token
	// flowing in (it sits off the normal flow, isForCompensation), so seed each handler —
	// the activity a compensation boundary links to — as a reachability root (ADR-0103).
	for i := range cp.boundaryEventDets {
		if d := &cp.boundaryEventDets[i]; d.Kind == BoundaryCompensation && d.CompensationHandler >= 0 {
			push(d.CompensationHandler)
		}
	}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, fid := range cp.Outgoing(n) {
			push(cp.Flow(fid).Target)
		}
		for _, be := range cp.BoundaryEvents(n) {
			push(be)
		}
		// A token entering a subprocess enters its scope through the subprocess's
		// own start event(s), so a reached subprocess makes its inner starts reached
		// and the walk continues from there (ADR-0074). One without a start event is
		// entered at its activities without an incoming flow; ScopeStartEvents holds
		// whichever it is (ADR-0575).
		if cp.nodes[n].Type == TypeSubProcess {
			for _, id := range cp.ScopeStartEvents(n) {
				push(id)
			}
		}
		// An ad-hoc subprocess has no start event: entering it activates its entry
		// activities, so a reached ad-hoc makes those reached and the walk continues
		// from each (ADR-0138).
		if cp.nodes[n].Type == TypeAdHocSubProcess {
			for _, id := range cp.AdHocEntries(n) {
				push(id)
			}
		}
	}
	var ps []Problem
	for id := range cp.nodes {
		if !reachable[id] {
			ps = append(ps, Problem{
				Element:  cp.ElementBpmnId(int32(id)),
				Severity: SeverityWarning,
				Rule:     RuleReachability,
				Message:  fmt.Sprintf("%s is not reachable from a start event", describeNode(cp, int32(id))),
			})
		}
	}
	return ps
}

// checkGateways validates gateway coverage: a gateway with nowhere to route a
// token (no outgoing) or that nothing can reach (no incoming) is a structural
// error, and a data-based (exclusive/inclusive) split's condition/default coverage
// is checked by checkDataGatewayCoverage.
func checkGateways(cp *CompiledProcess) []Problem {
	var ps []Problem
	for id := range cp.nodes {
		n := &cp.nodes[id]
		if !isGateway(n.Type) {
			continue
		}
		// A gateway must both be reachable by a token and have somewhere to send it;
		// either missing side leaves a token dead-ended (split) or the gateway
		// unreachable (join). Both are errors: unlike dead code, a broken gateway on
		// a live path deadlocks the instance at runtime, so it must fail at deploy.
		if n.OutgoingCount == 0 {
			ps = append(ps, problem(cp, int32(id), SeverityError, RuleGatewayNoOutgoing,
				fmt.Sprintf("%s has no outgoing sequence flow", describeNode(cp, int32(id)))))
		}
		// The one gateway BPMN gives no incoming flow is the event-based gateway that
		// starts the process (clause 10.5.6).
		if n.IncomingCount == 0 && !cp.StartGateway(int32(id)) {
			ps = append(ps, problem(cp, int32(id), SeverityError, RuleGatewayNoIncoming,
				fmt.Sprintf("%s has no incoming sequence flow", describeNode(cp, int32(id)))))
		}
		if n.Type == TypeExclusiveGateway || n.Type == TypeInclusiveGateway {
			ps = append(ps, checkDataGatewayCoverage(cp, int32(id))...)
		}
		if n.Type == TypeEventBasedGateway {
			ps = append(ps, checkEventGatewayTargets(cp, int32(id))...)
		}
	}
	return ps
}

// checkEventFlowEnds refuses a start event with an incoming sequence flow
// (RuleStartIncomingFlow) and an end event with an outgoing one (RuleEndOutgoingFlow),
// the two flow ends BPMN does not give those events (ADR-0547). Both are read off the
// compiled graph, so the check sits in stage 5 and a stored definition that has one
// still reloads, unchanged, with the problem reported (ADR-0177).
func checkEventFlowEnds(cp *CompiledProcess) []Problem {
	var ps []Problem
	// A catch event behind an event-based gateway that starts the process is a start
	// event with one incoming flow: the gateway's. No token travels it — it says which
	// events the gateway chooses between. Any further flow into the event is refused
	// like one into any start event (clause 10.6.6: the targets of an event gateway
	// have no additional incoming flow).
	var fromStartGateway map[int32]int32
	for _, g := range cp.startGateways {
		for _, fid := range cp.Outgoing(g) {
			if fromStartGateway == nil {
				fromStartGateway = map[int32]int32{}
			}
			fromStartGateway[cp.Flow(fid).Target]++
		}
	}
	for i := range cp.nodes {
		id := int32(i)
		n := &cp.nodes[i]
		switch {
		case isStartEvent(n.Type) && fromStartGateway[id] > 0:
			if n.IncomingCount > fromStartGateway[id] {
				ps = append(ps, problem(cp, id, SeverityError, RuleStartIncomingFlow,
					fmt.Sprintf("%s starts the process through an event-based gateway and is also the target of another sequence flow; the event creates the instance and cannot be waited at again — put a second catch event on that path instead", describeNode(cp, id))))
			}
		case isStartEvent(n.Type) && n.IncomingCount > 0:
			ps = append(ps, problem(cp, id, SeverityError, RuleStartIncomingFlow,
				fmt.Sprintf("%s is the target of a sequence flow; a start event has no incoming flow — route the flow to the element after the start event instead", describeNode(cp, id))))
		case isEndEventType(n.Type) && n.OutgoingCount > 0:
			ps = append(ps, problem(cp, id, SeverityError, RuleEndOutgoingFlow,
				fmt.Sprintf("%s is the source of a sequence flow, which would never be taken; an end event has no outgoing flow — end the path later or remove the flow", describeNode(cp, id))))
		}
	}
	return ps
}

// checkDefaultDeclarations refuses an exclusive or inclusive gateway whose default
// attribute names a flow that does not leave it (RuleGatewayDefaultNotOutgoing,
// ADR-0547). The compile still marks the named flow as a default exactly as it always
// has — a stored definition reloads and routes as it did — and records which gateway
// declared it, so this check can say so at deploy.
func checkDefaultDeclarations(cp *CompiledProcess) []Problem {
	var ps []Problem
	for _, d := range cp.defaultDeclarations {
		source := cp.Flow(d.Flow).Source
		if source == d.Gateway {
			continue
		}
		kind := "gateway"
		if isActivity(cp.nodes[d.Gateway].Type) {
			kind = "activity"
		}
		ps = append(ps, problem(cp, d.Gateway, SeverityError, RuleGatewayDefaultNotOutgoing,
			fmt.Sprintf("%s names sequence flow %q as its default, but that flow leaves %s, not this %s; a default must be one of the %s's own outgoing flows",
				describeNode(cp, d.Gateway), cp.FlowBpmnId(d.Flow), describeNode(cp, source), kind, kind)))
	}
	return ps
}

// checkConditionalFlowSources reads every conditional sequence flow by what it leaves
// (ADR-0574). An activity evaluates its
// conditions when it completes, so one with nothing to fall back on is warned about
// like a gateway (RuleActivityMissingDefault). An event, a parallel gateway and an
// event-based gateway do not evaluate them, and the author is told that the condition
// has no effect (RuleFlowConditionIgnored). Warnings only: nothing here stops a deploy.
// checkImplicitStart holds a level without a start event to what BPMN 2.0.2 clause
// 10.5.2 says of one (ADR-0575): it has no end event either, and the
// process has something to start at. A level is the process root or an embedded
// sub-process; an ad-hoc sub-process has no start event by definition and is not
// one, and an event sub-process always has its triggering start event.
func checkImplicitStart(cp *CompiledProcess) []Problem {
	var ps []Problem
	if len(cp.startEvents) == 0 {
		ps = append(ps, Problem{Severity: SeverityError, Rule: RuleProcessNoEntry,
			Message: fmt.Sprintf("process %q has no start event and no activity without an incoming sequence flow, so an instance would have nothing to start at — add a start event", cp.ProcessId())})
	}
	hasStart := func(scope int32) bool {
		for i := range cp.nodes {
			if cp.nodes[i].FlowScope == scope && isStartEvent(cp.nodes[i].Type) {
				return true
			}
		}
		return false
	}
	// The root, then every embedded sub-process. The answer per level is computed once
	// and only for a level that has an end event to complain about.
	started := map[int32]bool{}
	for id := range cp.nodes {
		n := &cp.nodes[id]
		if !isEndEventType(n.Type) {
			continue
		}
		scope := n.FlowScope
		if scope >= 0 && (int(scope) >= len(cp.nodes) || cp.nodes[scope].Type != TypeSubProcess) {
			continue
		}
		ok, seen := started[scope]
		if !seen {
			ok = hasStart(scope)
			started[scope] = ok
		}
		if ok {
			continue
		}
		where := "the process"
		if scope >= 0 {
			where = describeNode(cp, scope)
		}
		ps = append(ps, problem(cp, int32(id), SeverityError, RuleEndWithoutStart,
			fmt.Sprintf("%s is an end event, but %s has no start event; BPMN allows a level without a start event only if it has no end event either — add a start event, or remove the end event and let the path end at its last activity",
				describeNode(cp, int32(id)), where)))
	}
	return ps
}

func checkConditionalFlowSources(cp *CompiledProcess) []Problem {
	var ps []Problem
	for i := range cp.nodes {
		id := int32(i)
		t := cp.nodes[i].Type
		switch {
		case isActivity(t):
			var defaults, conditional, unconditional int
			for _, fid := range cp.Outgoing(id) {
				f := cp.Flow(fid)
				switch {
				case f.Default:
					defaults++
				case f.Condition != nil:
					conditional++
				default:
					unconditional++
				}
			}
			if defaults > 0 || unconditional > 0 || conditional == 0 {
				continue
			}
			msg := fmt.Sprintf("%s has only conditional flows and no default flow; if no condition holds when it completes it stops with an incident", describeNode(cp, id))
			if conditional == 1 {
				msg = fmt.Sprintf("%s has one outgoing flow and it carries a condition; BPMN requires at least one other outgoing flow beside a conditional one, and if the condition does not hold the activity stops with an incident", describeNode(cp, id))
			}
			ps = append(ps, problem(cp, id, SeverityWarning, RuleActivityMissingDefault, msg))
		case t == TypeExclusiveGateway || t == TypeInclusiveGateway || t == TypeComplexGateway:
			// These evaluate their conditions (checkGateways covers them).
		default:
			for _, fid := range cp.Outgoing(id) {
				if cp.Flow(fid).Condition == nil {
					continue
				}
				ps = append(ps, problem(cp, id, SeverityWarning, RuleFlowConditionIgnored,
					fmt.Sprintf("the outgoing flow %q of %s carries a condition that has no effect: atlas takes the flow whenever %s completes. Put the condition on a flow that leaves an activity or an exclusive, inclusive or complex gateway",
						cp.FlowBpmnId(fid), describeNode(cp, id), describeNode(cp, id))))
			}
		}
	}
	return ps
}

// checkComplexGateways refuses a complex gateway without an activation condition
// (RuleComplexActivation) and warns about each outgoing flow that would also receive a
// token on reset (RuleComplexResetToken, ADR-0551).
func checkComplexGateways(cp *CompiledProcess) []Problem {
	var ps []Problem
	for _, id := range cp.complexNoActivation {
		ps = append(ps, problem(cp, id, SeverityError, RuleComplexActivation,
			fmt.Sprintf("%s has no activation condition; say which tokens activate it, for example activatedFlows >= 2 or activationCount.Flow_1 >= 1", describeNode(cp, id))))
	}
	for i := range cp.nodes {
		id := int32(i)
		if cp.nodes[i].Type != TypeComplexGateway {
			continue
		}
		for _, fid := range cp.Outgoing(id) {
			f := cp.Flow(fid)
			if f.Condition != nil && !f.Default {
				continue
			}
			kind := "has no condition"
			if f.Default {
				kind = "is its default"
			}
			ps = append(ps, problem(cp, id, SeverityWarning, RuleComplexResetToken,
				fmt.Sprintf("the outgoing flow %q of %s %s, so it receives a token on activation and again on reset; give it a condition on waitingForStart if it should fire only once",
					cp.FlowBpmnId(fid), describeNode(cp, id), kind)))
		}
	}
	ps = append(ps, checkComplexBindingShadowed(cp)...)
	return ps
}

// checkSequentialAdHocs refuses, inside a sequential ad-hoc subprocess, what would run
// two of its activities at once (RuleAdHocSequential). Only the container's own scope
// is looked at: what a contained subprocess does inside itself is one activity being
// performed, and a multi-instance activity is one activity too.
func checkSequentialAdHocs(cp *CompiledProcess) []Problem {
	var ps []Problem
	for i := range cp.nodes {
		adhoc := int32(i)
		if cp.nodes[i].Type != TypeAdHocSubProcess || !cp.AdHoc(cp.nodes[i].Detail).Sequential {
			continue
		}
		in := fmt.Sprintf("in the sequential ad-hoc subprocess %q, where one activity runs at a time", cp.ElementBpmnId(adhoc))
		for j := range cp.nodes {
			id := int32(j)
			n := &cp.nodes[j]
			if n.FlowScope != adhoc {
				continue
			}
			switch {
			case n.EventSub >= 0:
				if !cp.EventSubProcess(n.EventSub).Interrupting {
					ps = append(ps, problem(cp, id, SeverityError, RuleAdHocSequential,
						fmt.Sprintf("the event subprocess %q is non-interrupting, so it would run beside an activity %s; make it interrupting or set the ordering to parallel", cp.ElementBpmnId(id), in)))
				}
			case n.Type == TypeBoundaryEvent:
				// A compensation boundary event never fires on its own: it names the
				// handler a compensation throw runs, and leads to nothing.
				if d := cp.BoundaryEvent(n.Detail); !d.Interrupting && d.Kind != BoundaryCompensation {
					ps = append(ps, problem(cp, id, SeverityError, RuleAdHocSequential,
						fmt.Sprintf("the boundary event %q is non-interrupting, so what it leads to would run beside its activity %s; make it interrupting or set the ordering to parallel", cp.ElementBpmnId(id), in)))
				}
			case n.Type == TypeParallelGateway || n.Type == TypeInclusiveGateway || n.Type == TypeComplexGateway:
				if len(cp.Outgoing(id)) > 1 {
					ps = append(ps, problem(cp, id, SeverityError, RuleAdHocSequential,
						fmt.Sprintf("%s forks into %d flows %s; use an exclusive gateway, or set the ordering to parallel", describeNode(cp, id), len(cp.Outgoing(id)), in)))
				}
			case !isGateway(n.Type):
				if len(cp.Outgoing(id)) > 1 {
					ps = append(ps, problem(cp, id, SeverityError, RuleAdHocSequential,
						fmt.Sprintf("%s has %d outgoing flows %s; lead them through an exclusive gateway, or set the ordering to parallel", describeNode(cp, id), len(cp.Outgoing(id)), in)))
				}
			}
		}
	}
	return ps
}

// AdHocPositionVariable is the variable a sequential ad-hoc subprocess keeps in its own
// scope: the position, from 1, of the entry activity whose turn it is
// (ADR-0578). The engine writes and reads it; the name is
// declared here so that stage 5 can warn about a model that writes it too.
const AdHocPositionVariable = "adHocPosition"

// checkAdHocPositionWritten reports a variable the model writes under
// AdHocPositionVariable in a process with a sequential ad-hoc subprocess
// (RuleAdHocPositionWritten).
func checkAdHocPositionWritten(cp *CompiledProcess) []Problem {
	sequential := false
	for i := range cp.nodes {
		if cp.nodes[i].Type == TypeAdHocSubProcess && cp.AdHoc(cp.nodes[i].Detail).Sequential {
			sequential = true
			break
		}
	}
	if !sequential {
		return nil
	}
	var ps []Problem
	forEachVariableWrite(cp, func(elementID int32, what, name string) {
		if name != AdHocPositionVariable {
			return
		}
		ps = append(ps, problem(cp, elementID, SeverityWarning, RuleAdHocPositionWritten, fmt.Sprintf(
			"writes %s to %q, the name under which a sequential ad-hoc subprocess keeps the position of the entry activity whose turn it is; "+
				"written inside such a subprocess it moves the sequence or ends it. Give the variable another name.",
			what, name)))
	})
	return ps
}

// complexBindings are the names a complex gateway binds in its own expressions.
var complexBindings = map[string]string{
	"activationCount": "the activation condition",
	"activatedFlows":  "the activation condition",
	"waitingForStart": "the outgoing conditions",
}

// checkComplexBindingShadowed reports a variable written under one of complexBindings'
// names in a process with a complex gateway (RuleComplexBindingShadowed).
func checkComplexBindingShadowed(cp *CompiledProcess) []Problem {
	if !cp.HasComplexGateways() {
		return nil
	}
	var ps []Problem
	forEachVariableWrite(cp, func(elementID int32, what, name string) {
		where, ok := complexBindings[name]
		if !ok {
			return
		}
		ps = append(ps, problem(cp, elementID, SeverityWarning, RuleComplexBindingShadowed, fmt.Sprintf(
			"writes %s to %q, a name every complex gateway in this process binds itself in %s; "+
				"there the gateway's value hides this variable. Give the variable another name.",
			what, name, where)))
	})
	return ps
}

// isEndEventType reports whether a node type is an end event of any result type.
func isEndEventType(t BpmnType) bool {
	switch t {
	case TypeEndEvent, TypeMessageEndEvent, TypeSignalEndEvent, TypeErrorEndEvent,
		TypeCompensationEndEvent, TypeCancelEndEvent, TypeTerminateEndEvent, TypeEscalationEndEvent:
		return true
	}
	return false
}

// checkEventGatewayTargets validates that every outgoing flow of an event-based gateway
// leads to a catch event (ADR-0110). A deferred choice races catch events; a target that is
// a task, a gateway, or an end event cannot participate, so it is a deploy error — the
// runtime would arm nothing on that branch and the token would deadlock.
func checkEventGatewayTargets(cp *CompiledProcess, id int32) []Problem {
	var ps []Problem
	if cp.ParallelStartGateway(id) {
		// "When used at the Process start as a Parallel Event Gateway, only message-based
		// triggers are allowed", and the messages "MUST be part of a Conversation with
		// the same correlation information" (clause 13.4.4). The correlation key is how
		// a later message finds the instance the first one created, so an event without
		// one could never be reached.
		for _, fid := range cp.Outgoing(id) {
			target := cp.Flow(fid).Target
			switch {
			case cp.nodes[target].Type != TypeMessageStartEvent:
				ps = append(ps, problem(cp, id, SeverityError, RuleEventGatewayTarget,
					fmt.Sprintf("%s is a parallel gateway that starts the process and targets %s, which is not a message intermediate catch event — every event of such a gateway is a message of one conversation, so that the later ones find the instance the first one created", describeNode(cp, id), describeNode(cp, target))))
			case cp.messageStarts[cp.nodes[target].Detail].CorrelationKey == nil:
				ps = append(ps, problem(cp, id, SeverityError, RuleEventGatewayTarget,
					fmt.Sprintf("%s is a parallel gateway that starts the process and targets %s, whose message has no correlation key — the key is what tells one conversation from another, and without it a later message could not find the instance the first one created. Give the message a correlation key that reads the conversation's id from its payload", describeNode(cp, id), describeNode(cp, target))))
			}
		}
		return ps
	}
	if cp.StartGateway(id) {
		// The message, timer and signal catch events such a gateway leads to were
		// registered as start events; anything else it leads to cannot start a process.
		for _, fid := range cp.Outgoing(id) {
			target := cp.Flow(fid).Target
			switch cp.nodes[target].Type {
			case TypeMessageStartEvent, TypeTimerStartEvent, TypeSignalStartEvent:
			default:
				ps = append(ps, problem(cp, id, SeverityError, RuleEventGatewayTarget,
					fmt.Sprintf("%s starts the process and targets %s, which is not a message/timer/signal intermediate catch event — atlas starts a process on a message, a timer or a signal", describeNode(cp, id), describeNode(cp, target))))
			}
		}
		return ps
	}
	for _, fid := range cp.Outgoing(id) {
		target := cp.Flow(fid).Target
		if !isCatchEvent(cp.nodes[target].Type) {
			ps = append(ps, problem(cp, id, SeverityError, RuleEventGatewayTarget,
				fmt.Sprintf("%s targets %s, which is not a message/timer/signal intermediate catch event — an event-based gateway can only race catch events", describeNode(cp, id), describeNode(cp, target))))
		}
	}
	return ps
}

// checkDataGatewayCoverage validates the outgoing-flow coverage of one
// exclusive/inclusive gateway split (compiler.md). Two findings:
//
//   - More than one default flow is an error: the runtime picks "the" default when
//     no condition holds, and two candidates is a contradiction the model must
//     resolve before it deploys. (The XML front end cannot express this — the
//     `default` attribute is single-valued — but the programmatic Builder can, and
//     it is cheap to guard.)
//   - Conditional flows with no default and no unconditional fallback is a warning:
//     if no condition holds at runtime the token has nowhere to go and the branch
//     deadlocks. It is only a warning because whether a condition holds is
//     data-dependent and unknowable at deploy — the model may be correct for every
//     real input — so it is surfaced but does not refuse the deploy.
func checkDataGatewayCoverage(cp *CompiledProcess, id int32) []Problem {
	var defaults, conditional, unconditional int
	for _, fid := range cp.Outgoing(id) {
		f := cp.Flow(fid)
		switch {
		case f.Default:
			defaults++
		case f.Condition != nil:
			conditional++
		default:
			unconditional++
		}
	}
	var ps []Problem
	if defaults > 1 {
		ps = append(ps, problem(cp, id, SeverityError, RuleGatewayMultipleDefault,
			fmt.Sprintf("%s has %d default flows, at most one is allowed", describeNode(cp, id), defaults)))
	}
	if defaults == 0 && conditional > 0 && unconditional == 0 {
		ps = append(ps, problem(cp, id, SeverityWarning, RuleGatewayMissingDefault,
			fmt.Sprintf("%s has only conditional flows and no default flow; a token deadlocks if no condition holds", describeNode(cp, id))))
	}
	return ps
}

// checkScopes validates scope consistency (compiler.md). Today the flat model puts
// every flow node at the process root (FlowScope -1) — embedded subprocesses are a
// Milestone 3 concern — so the load-bearing checks now are the two boundary-event
// structural rules, with the same-scope sequence-flow check written to hold as the
// scope model grows. Cross-pool sequence flows need no check here: ParseAll
// compiles each pool into its own CompiledProcess, so a flow crossing a pool
// boundary already fails stage 2 as an unknown sourceRef/targetRef.
func checkScopes(cp *CompiledProcess) []Problem {
	var ps []Problem
	for id := range cp.nodes {
		n := &cp.nodes[id]
		if n.Type != TypeBoundaryEvent {
			continue
		}
		// A boundary event is triggered by its host, never by a token flowing into
		// it, so an incoming sequence flow is structurally invalid BPMN — an error.
		if n.IncomingCount > 0 {
			ps = append(ps, problem(cp, int32(id), SeverityError, RuleBoundaryIncomingFlow,
				fmt.Sprintf("%s is a boundary event and must have no incoming sequence flow", describeNode(cp, int32(id)))))
		}
		// A boundary event must attach to an activity — the only element a token
		// dwells in long enough to arm it. Attached to a gateway or event it could
		// never fire, so the attachment is an error rather than dead metadata.
		host := cp.boundaryEventDets[n.Detail].HostNode
		if !isActivity(cp.nodes[host].Type) {
			ps = append(ps, problem(cp, int32(id), SeverityError, RuleBoundaryInvalidHost,
				fmt.Sprintf("%s attaches to %s, which is not an activity", describeNode(cp, int32(id)), describeNode(cp, host))))
		}
	}
	// A sequence flow connects two elements of the same scope level. With the flat
	// model this holds by construction; the check earns its keep once nested scopes
	// (subprocesses) land, at which point a flow crossing a scope boundary is a real
	// structural error rather than an impossibility.
	for fi := range cp.flows {
		f := &cp.flows[fi]
		if cp.nodes[f.Source].FlowScope != cp.nodes[f.Target].FlowScope {
			ps = append(ps, problem(cp, f.Source, SeverityError, RuleFlowCrossScope,
				fmt.Sprintf("sequence flow from %s crosses a scope boundary to %s", describeNode(cp, f.Source), describeNode(cp, f.Target))))
		}
	}
	return ps
}

// checkErrorHandling warns for each error end event that no enclosing error handler in the
// same process statically catches its code (ADR-0089) — the compile-time shadow of the
// runtime propagateError walk. It is a warning, not an error, on purpose: an error
// unhandled here may still be caught at a call-activity caller (ADR-0076), which one
// process cannot see, and a genuinely uncaught error becomes a runtime incident, not a
// deploy failure. Matching mirrors propagation: a catch matches when its code equals the
// thrown code or the catch is code-less (a catch-all).
func checkErrorHandling(cp *CompiledProcess) []Problem {
	var ps []Problem
	for id := range cp.nodes {
		n := &cp.nodes[id]
		if n.Type != TypeErrorEndEvent {
			continue
		}
		code := cp.errorEnds[n.Detail].ErrorCode
		if errorCaught(cp, n.FlowScope, code) {
			continue
		}
		msg := "error end event throws"
		if code != "" {
			msg += fmt.Sprintf(" %q", code)
		}
		msg += ", but no enclosing error boundary or error event subprocess in this process catches it"
		ps = append(ps, Problem{Element: cp.ElementBpmnId(int32(id)), Severity: SeverityWarning, Rule: RuleErrorUnhandled, Message: msg})
	}
	return ps
}

// errorCaught reports whether an error with the given code, thrown in the scope rooted at
// scope (a subprocess node id, or -1 for the process root), has a statically matching
// enclosing error boundary or error event subprocess (ADR-0089). It walks up the FlowScope
// chain; at each level it checks the scope's error event subprocesses and, for a subprocess
// scope, the error boundaries on that subprocess — the static shadow of propagateError. A
// catch matches by equal code or a code-less catch-all. Bounded by the node count (a scope
// chain has no cycles), so a malformed FlowScope cannot loop forever.
func errorCaught(cp *CompiledProcess, scope int32, code string) bool {
	for steps := 0; steps <= len(cp.nodes); steps++ {
		handlers := cp.RootEventSubprocesses()
		if scope >= 0 {
			handlers = cp.EventSubprocesses(scope)
		}
		for _, h := range handlers {
			d := cp.EventSubProcess(cp.nodes[h].EventSub)
			if d.Kind == BoundaryError && errorCodeMatches(d.ErrorCode, code) {
				return true
			}
		}
		if scope < 0 {
			return false // reached the process root with no catch
		}
		for _, be := range cp.BoundaryEvents(scope) {
			d := cp.BoundaryEvent(cp.nodes[be].Detail)
			if d.Kind == BoundaryError && errorCodeMatches(d.ErrorCode, code) {
				return true
			}
		}
		scope = cp.nodes[scope].FlowScope
	}
	return false
}

// checkTransactions validates the transaction constructs (ADR-0108). A cancel end event must
// sit directly inside a transaction — or in an event subprocess that sits directly inside one,
// the place a model handles a cancellation that can arrive at any point of the transaction
// (ADR-0508) — and a cancel boundary may attach only
// to a transaction — both errors (BPMN restricts them so, and the runtime relies on it). A transaction that has a
// cancel end event but no cancel boundary is a warning: the cancellation runs, but the token
// leaves the transaction with no recovery route, usually a modeling mistake.
func checkTransactions(cp *CompiledProcess) []Problem {
	var ps []Problem
	for id := range cp.nodes {
		n := &cp.nodes[id]
		switch {
		case n.Type == TypeCancelEndEvent:
			if _, ok := cancelEndTransaction(cp, n); !ok {
				ps = append(ps, problem(cp, int32(id), SeverityError, RuleCancelEndOutsideTransaction,
					"cancel end event is not directly inside a transaction — a cancel end event may appear only within a <transaction>, or in an event subprocess directly inside one"))
			}
		case n.Type == TypeBoundaryEvent && cp.boundaryEventDets[n.Detail].Kind == BoundaryCancel:
			if !cp.IsTransaction(cp.boundaryEventDets[n.Detail].HostNode) {
				ps = append(ps, problem(cp, int32(id), SeverityError, RuleCancelBoundaryInvalidHost,
					"cancel boundary event is not attached to a transaction — a cancel boundary may attach only to a <transaction>"))
			}
		}
	}
	// A transaction with a cancel end event but no cancel boundary: warn.
	for id := range cp.nodes {
		if !cp.nodes[id].Transaction || !scopeHasCancelEnd(cp, int32(id)) {
			continue
		}
		hasCancelBoundary := false
		for _, be := range cp.BoundaryEvents(int32(id)) {
			if cp.BoundaryEvent(cp.Node(be).Detail).Kind == BoundaryCancel {
				hasCancelBoundary = true
				break
			}
		}
		if !hasCancelBoundary {
			ps = append(ps, problem(cp, int32(id), SeverityWarning, RuleTransactionNoCancelBoundary,
				"transaction has a cancel end event but no cancel boundary — the cancellation would tear the transaction down with no recovery route"))
		}
	}
	return ps
}

// checkTimerStartSchedules validates that every timer start event's FEEL schedule actually
// resolves (ADR-0111). A start-event FEEL schedule is compiler-constant — it references no
// variables (ADR-0056), enforced at parse — so it evaluates at deploy exactly as it will at
// arm, against an empty scope. A constant that compiles but does not resolve to a valid
// duration/date/cycle (e.g. ="not-a-duration") would arm no timer and the process would
// silently never trigger, so it is a deploy error rather than a runtime surprise. A literal
// (non-FEEL) schedule is validated at parse and always resolves here.
func checkTimerStartSchedules(cp *CompiledProcess) []Problem {
	var ps []Problem
	for _, s := range cp.TimerStartEvents() {
		if !s.Schedule.IsFeel() {
			continue
		}
		if _, err := s.Schedule.ResolveConstant(); err != nil {
			ps = append(ps, problem(cp, s.ElementId, SeverityError, RuleTimerStartSchedule,
				fmt.Sprintf("%s has a constant FEEL timer schedule that does not resolve: %s",
					describeNode(cp, s.ElementId), err)))
		}
	}
	return ps
}

// checkConditionalStarts refuses a conditional start event at the root whose condition
// reads anything but environment (RuleConditionalStart). The compile keeps the start and
// records what its condition reads, so this check can say so at deploy while a reload
// still brings the definition back.
func checkConditionalStarts(cp *CompiledProcess) []Problem {
	var ps []Problem
	for _, id := range cp.ConditionalStartEvents() {
		d := cp.ConditionalStart(cp.nodes[id].Detail)
		if len(d.Others) == 0 {
			continue
		}
		ps = append(ps, problem(cp, id, SeverityError, RuleConditionalStart,
			fmt.Sprintf("%s is a conditional start event whose condition reads %s: before an instance exists there are no variables, so a start condition may read only the environment values the installation holds, as %s.NAME",
				describeNode(cp, id), quotedNames(d.Others), EnvironmentNamespace)))
	}
	return ps
}

// quotedNames lists names for a finding: "a", "b" and "c".
func quotedNames(names []string) string {
	q := make([]string, len(names))
	for i, n := range names {
		q[i] = strconv.Quote(n)
	}
	switch len(q) {
	case 0:
		return ""
	case 1:
		return q[0]
	}
	return strings.Join(q[:len(q)-1], ", ") + " and " + q[len(q)-1]
}

// checkEventGatewayKinds refuses an event-based gateway of a kind atlas does not run
// (RuleEventGatewayKind). The compile keeps it as the exclusive choice it has always
// run as, and records what it was marked as, so this check can say so at deploy while
// a reload still brings the definition back unchanged.
//
// A gateway marked instantiate="true" that the compile took as the process's start is
// not in the list (ADR-0576). One that is here and is not
// Parallel missed a condition of that form, and the message names which.
func checkEventGatewayKinds(cp *CompiledProcess) []Problem {
	var ps []Problem
	for _, k := range cp.eventGatewayKinds {
		n := &cp.nodes[k.Node]
		switch {
		case k.Parallel && !k.Instantiate:
			ps = append(ps, problem(cp, k.Node, SeverityError, RuleEventGatewayKind,
				fmt.Sprintf(`%s is marked eventGatewayType="Parallel" without instantiate="true"; BPMN gives the Parallel type only to a gateway that starts the process (clause 10.6.6), and inside the flow atlas runs an event-based gateway as the exclusive choice, where the first event wins and the others are withdrawn. Remove the eventGatewayType attribute — to wait for every event inside the flow, use a parallel gateway with a catch event on each branch`,
					describeNode(cp, k.Node))))
		case n.FlowScope != -1:
			ps = append(ps, problem(cp, k.Node, SeverityError, RuleEventGatewayKind,
				fmt.Sprintf(`%s is marked instantiate="true" inside a sub-process; only a process is instantiated, so the gateway can start one only at the process level. Remove the attribute, or move the gateway out of the sub-process`,
					describeNode(cp, k.Node))))
		case n.IncomingCount > 0:
			ps = append(ps, problem(cp, k.Node, SeverityError, RuleEventGatewayKind,
				fmt.Sprintf(`%s is marked instantiate="true" and has an incoming sequence flow; a gateway that starts the process has none, and one inside the flow does not start anything. Remove the attribute or the incoming flow`,
					describeNode(cp, k.Node))))
		default:
			ps = append(ps, problem(cp, k.Node, SeverityError, RuleEventGatewayKind,
				fmt.Sprintf(`%s is one of several event-based gateways marked instantiate="true"; BPMN then waits for one event of each gateway and finds the instance by correlation, and atlas runs one starting gateway per process. Keep one such gateway and let it lead to every event that may start the process`,
					describeNode(cp, k.Node))))
		}
	}
	// A Parallel starting gateway waits for every event it leads to. With one event
	// there is nothing to wait for beside the one that created the instance, and a
	// create by hand would have no way to say which conversation it opens.
	for _, g := range cp.startGateways {
		if cp.ParallelStartGateway(g) && len(cp.Outgoing(g)) < 2 {
			ps = append(ps, problem(cp, g, SeverityError, RuleEventGatewayKind,
				fmt.Sprintf(`%s is marked eventGatewayType="Parallel" and leads to fewer than two events; a parallel gateway waits for every event it leads to, so it needs at least two. Remove the eventGatewayType attribute, or let the gateway lead to each message of the conversation`,
					describeNode(cp, g))))
		}
	}
	return ps
}

// checkLoopBounds warns about a standard loop that states no bound of its own
// (ADR-0133): with a <loopCondition> but no loopMaximum, how often the activity runs
// is decided entirely at runtime, and a condition that never turns false would repeat
// until the instance is cancelled. The engine caps such a loop with a safety ceiling
// and raises an incident rather than spinning, so this is a warning — the model still
// deploys and runs — nudging the author to say the bound out loud instead of leaning
// on the engine's backstop. A multi-instance needs no such warning: its collection or
// cardinality is the bound.
func checkLoopBounds(cp *CompiledProcess) []Problem {
	var ps []Problem
	for id := range cp.nodes {
		idx := cp.nodes[id].MultiInstance
		if idx < 0 {
			continue
		}
		d := &cp.multiInstances[idx]
		if !d.Standard || d.LoopMaximum > 0 {
			continue
		}
		ps = append(ps, problem(cp, int32(id), SeverityWarning, RuleLoopUnbounded,
			fmt.Sprintf("%s repeats while its loop condition holds and sets no maximum: "+
				"if the condition never turns false the engine stops it after %d runs with an incident. "+
				"Set a loop maximum to state the bound.", describeNode(cp, int32(id)), SafeLoopCeiling)))
	}
	return ps
}

// checkLoopCounterMappings refuses a looping activity that maps a value onto the loop's
// own counter variable (ADR-0077/ADR-0133). Each round's loopCounter lives in that
// round's local scope — the same scope an ioMapping input writes into and an output
// reads from — and the engine reads it back to know which round finished. A mapping
// that targets the name overwrites it, so the loop loses count: it repeats one
// collection element forever, or runs past its loopMaximum until the instance is
// cancelled. There is no useful model behind it either — the counter is the engine's to
// set — so this is an error at deploy rather than a puzzle at 3am.
func checkLoopCounterMappings(cp *CompiledProcess) []Problem {
	var ps []Problem
	for id := range cp.nodes {
		if cp.nodes[id].MultiInstance < 0 {
			continue
		}
		elementID := int32(id)
		for _, dir := range []struct {
			what     string
			mappings []IOMapping
		}{
			{"input", cp.IOInputs(elementID)},
			{"output", cp.IOOutputs(elementID)},
		} {
			for _, m := range dir.mappings {
				if cp.Intern(m.Target) != LoopCounterVariable {
					continue
				}
				ps = append(ps, problem(cp, elementID, SeverityError, RuleLoopCounterMapping,
					fmt.Sprintf("%s loops and has an I/O mapping %s named %[3]q, the loop's own round counter: "+
						"it would overwrite the count the loop keeps there and the loop would never end. "+
						"Map to another name; %[3]q is readable as it is.",
						describeNode(cp, elementID), dir.what, LoopCounterVariable)))
			}
		}
	}
	return ps
}

// checkDottedTargets refuses a model that writes to a variable name containing a dot.
//
// Every write in a model names a *variable*, not a path: a result variable, a
// zeebe:ioMapping target, a loop's input element or output collection. Write to
// `customers.gesamtumsatz` and Atlas creates a variable of exactly that name, sitting
// beside the `customers` the author meant to extend — no error, no field added, and a
// variable list that reads as if it had worked. A dot in a target is therefore almost
// always a path someone expected the engine to walk, and saying so at deploy costs one
// message where discovering it costs an afternoon.
//
// Data-object associations are untouched: their <assignment><to> *is* a member path
// (ADR-0058), and a dot there means what it says.
func checkDottedTargets(cp *CompiledProcess) []Problem {
	var ps []Problem
	report := func(id int32, what, name string) {
		if !strings.Contains(name, ".") {
			return
		}
		root, _, _ := strings.Cut(name, ".")
		ps = append(ps, problem(cp, id, SeverityError, RuleDottedTarget, fmt.Sprintf(
			"%s writes %s to %q. A dot in a target is not a path: Atlas creates a variable of exactly "+
				"that name rather than a field inside %q. Use a name without a dot — to add a field to a "+
				"structure, build the structure in the expression and write that (FEEL: context put(…)).",
			describeNode(cp, id), what, name, root)))
	}
	forEachVariableWrite(cp, report)
	return ps
}

// forEachVariableWrite calls report for every place a node names a *process variable*
// it writes: the I/O mappings, a loop's input element and output collection, and the
// result of the work itself wherever the node type keeps it.
//
// Two rules walk this list, and a node kind added to one and forgotten in the other is
// the kind of gap nobody notices — a new worker's result variable silently exempt
// from both checks — so the walk is written once and the rules differ only in what
// they do with each name.
//
// Data associations are deliberately not here. An output association's <to> is a
// *member path* inside the object (ADR-0058), not a variable at all; an input
// association's <to> is a variable, but it is the one write site where naming it after
// the object is the whole point of the question, so the shadowing rule reports it
// itself with a message about that rather than the generic one.
func forEachVariableWrite(cp *CompiledProcess, report func(id int32, what, name string)) {
	for id := range cp.nodes {
		elementID, n := int32(id), &cp.nodes[id]
		for _, m := range cp.IOInputs(elementID) {
			report(elementID, "an input mapping", cp.Intern(m.Target))
		}
		for _, m := range cp.IOOutputs(elementID) {
			report(elementID, "an output mapping", cp.Intern(m.Target))
		}
		if n.MultiInstance >= 0 {
			d := cp.MultiInstance(n.MultiInstance)
			report(elementID, "its loop's input element", cp.Intern(d.InputElement))
			report(elementID, "its loop's output collection", cp.Intern(d.OutputCollection))
		}
		// The result of the work itself, wherever the node type keeps it.
		switch n.Type {
		case TypeScriptTask:
			report(elementID, "its result", cp.ScriptTask(n.Detail).ResultVar)
		case TypeScriptJobTask:
			report(elementID, "its result", cp.Intern(cp.ScriptJobTask(n.Detail).ResultVar))
		case TypeBusinessRuleTask:
			report(elementID, "its decision result", cp.Intern(cp.BusinessRuleTask(n.Detail).ResultVar))
		case TypeMockupTask:
			report(elementID, "its result", cp.MockupTask(n.Detail).ResultVar)
		case TypeConnectorTask:
			// CsvResult and LdifResult are read only by the worker each belongs to,
			// dispatched by job type — so every other worker leaves them at the zero
			// value, which is a *valid* interned index (0 is the first reserved job type),
			// not the -1 that means "none". Ask the job type first, as the offloads do.
			d := cp.ConnectorTask(n.Detail)
			report(elementID, "its result", cp.Intern(d.ResultVar))
			switch cp.Intern(d.JobType) {
			case CsvImportJobType:
				report(elementID, "its parsed rows", cp.Intern(d.CsvResult))
			case LdifJobType:
				report(elementID, "its entries", cp.Intern(d.LdifResult))
			}
		}
	}
}

// checkVariableShadowsDataObject reports a variable written under the name of one of
// the process's own data objects (RuleVariableShadowsDataObject).
//
// The trap is that the two look like one thing on the diagram and are two everywhere
// else. `order` the data object has a declared type, a data state and a recorded
// history of every write; `order` the variable has a value. Nothing links them: a
// data-output association *copies* into the object, evaluating its expression once,
// and a data-input association copies back out. Write either afterwards and the other
// keeps what it had.
//
// And only one of them answers to the name. A FEEL expression is bound from the
// variables alone, so `order` in a condition, a mapping or a worker's payload is
// always the variable — even in a model whose whole point is the object. Somebody
// reading the diagram sees one `order`; the engine has two, and every expression
// silently means the same one of them.
func checkVariableShadowsDataObject(cp *CompiledProcess) []Problem {
	objects := cp.DataObjects()
	if len(objects) == 0 {
		return nil
	}
	names := make(map[string]bool, len(objects))
	for i := range objects {
		if n := cp.Intern(objects[i].Name); n != "" {
			names[n] = true
		}
	}
	var ps []Problem
	for id := range cp.nodes {
		elementID := int32(id)
		// A data input association names the object it reads *and* the variable it
		// reads it into, so it can say the specific thing instead of the general one.
		for _, a := range cp.DataInputAssociations(elementID) {
			v := cp.Intern(a.Variable)
			if v == "" || !names[v] || cp.Intern(a.DataObject) != v {
				continue
			}
			ps = append(ps, problem(cp, elementID, SeverityWarning, RuleVariableShadowsDataObject, fmt.Sprintf(
				"reads the data object %q into a variable also called %q. That leaves two %q in the "+
					"instance — the object, which keeps the type, the data state and the history, and a "+
					"copy of its value taken at this moment. Only the variable is visible to FEEL, so "+
					"every expression from here on means the copy, and a later write to either leaves "+
					"the other behind. Read it into a differently named variable.", v, v, v)))
		}
	}
	forEachVariableWrite(cp, func(elementID int32, what, name string) {
		if name == "" || !names[name] {
			return
		}
		ps = append(ps, problem(cp, elementID, SeverityWarning, RuleVariableShadowsDataObject, fmt.Sprintf(
			"writes %s to %q, and this process has a data object called %q as well. They are two "+
				"separate things: the data object carries the type, the data state and the recorded "+
				"history, the variable carries a value, and writing one never changes the other. A FEEL "+
				"expression sees only variables, so %q in an expression always means this one. Give one "+
				"of them another name, or write the object through a data output association.",
			what, name, name, name)))
	})
	return ps
}

// scopeHasCancelEnd reports whether any cancel end event sits directly in the scope rooted at
// the transaction node id.
func scopeHasCancelEnd(cp *CompiledProcess, txID int32) bool {
	for j := range cp.nodes {
		if cp.nodes[j].Type != TypeCancelEndEvent {
			continue
		}
		if tx, ok := cancelEndTransaction(cp, &cp.nodes[j]); ok && tx == txID {
			return true
		}
	}
	return false
}

// cancelEndTransaction returns the transaction a cancel end event cancels: its own scope when
// that is a transaction, or the scope of the event subprocess it sits in when that event
// subprocess sits directly in a transaction. ok is false for a cancel end with neither.
func cancelEndTransaction(cp *CompiledProcess, n *CompiledNode) (tx int32, ok bool) {
	scope := n.FlowScope
	if scope < 0 {
		return -1, false
	}
	if cp.IsTransaction(scope) {
		return scope, true
	}
	if parent := cp.nodes[scope].FlowScope; cp.IsEventSubProcess(scope) && parent >= 0 && cp.IsTransaction(parent) {
		return parent, true
	}
	return -1, false
}

// errorCodeMatches reports whether a catch with catchCode catches a thrown throwCode: an
// equal code, or a code-less catch-all (ADR-0089).
func errorCodeMatches(catchCode, throwCode string) bool {
	return catchCode == "" || catchCode == throwCode
}

// problem builds a Problem anchored to node id, resolving its source BPMN id.
func problem(cp *CompiledProcess, id int32, sev Severity, rule, msg string) Problem {
	return Problem{Element: cp.ElementBpmnId(id), Severity: sev, Rule: rule, Message: msg}
}

// describeNode renders a node for a human-readable message: its type plus its
// source BPMN id when one was recorded (e.g. `ExclusiveGateway "Gateway_1"`),
// falling back to the type alone.
func describeNode(cp *CompiledProcess, id int32) string {
	if bid := cp.ElementBpmnId(id); bid != "" {
		return fmt.Sprintf("%s %q", cp.nodes[id].Type, bid)
	}
	return cp.nodes[id].Type.String()
}

// isGateway reports whether a node type is a gateway — the elements the gateway
// coverage checks apply to.
func isGateway(t BpmnType) bool {
	return t == TypeExclusiveGateway || t == TypeInclusiveGateway || t == TypeParallelGateway ||
		t == TypeEventBasedGateway || t == TypeComplexGateway
}

// isCatchEvent reports whether a node type is an intermediate catch event — a valid
// target of an event-based gateway's deferred choice (ADR-0110).
func isCatchEvent(t BpmnType) bool {
	return t == TypeMessageCatchEvent || t == TypeTimerCatchEvent || t == TypeSignalCatchEvent
}

// isActivity reports whether a node type is an activity — an element a token
// dwells in and thus a valid boundary-event host. Events and gateways are not
// activities; the undefined/manual pass-through task is (it is structurally an
// activity even though it does not wait).
func isActivity(t BpmnType) bool {
	switch t {
	case TypeServiceTask, TypeScriptTask, TypeScriptJobTask, TypeBusinessRuleTask,
		TypeUserTask, TypeConnectorTask, TypeTask, TypeReceiveTask, TypeSendTask,
		TypeMockupTask, TypeSubProcess, TypeAdHocSubProcess, TypeCallActivity:
		return true
	default:
		return false
	}
}
