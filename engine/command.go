package engine

import (
	"time"

	"github.com/pblumer/atlas/model"
)

// maxBatchSize caps how many commands one batch folds before flushing. Under
// load batches fill to this; when idle they are as small as one command
// (ADR-0005 group commit).
const maxBatchSize = 1024

// Command is an intention handed to the processor. Commands are processed but
// never persisted (only the events they produce are); on recovery they are not
// replayed (invariant I6). The payload is held by value (see inflightValue) so
// queuing a command does not allocate.
type Command struct {
	Key       uint64
	ValueType model.ValueType
	Intent    model.Intent
	Value     inflightValue
	// SourcePos is the log position of the event that scheduled this command
	// (0 for externally submitted commands), used to thread causality into the
	// events the command produces.
	SourcePos uint64
	// StartVars carries variables attached to a command: the initial variables for
	// a process-instance creation command, or the output variables a worker
	// produced for a job-completion command. Both are external, non-hot-path
	// intents, so a slice here does not affect the token-movement fast path.
	StartVars []model.VariableValue
	// StartElements names the root start events an instance-creation command seeds a
	// token at. A *triggered* start — a correlating message, a broadcast signal, a
	// fired start timer — carries exactly the one that fired, because a start event is
	// a trigger and the one that happened is the one that instantiates.
	//
	// nil is the untriggered create (the API, a call activity), which seeds the
	// process's own entry points instead; see startElementsFor. The zero value is
	// therefore the safe one: a command that forgets to say what triggered it starts
	// the process the way pressing Start does, never at somebody else's trigger.
	//
	// It rides only on the non-hot-path creation intent, alongside StartVars, so it
	// never touches token movement (invariant I1).
	StartElements []int32
	// Decision carries a DMN decision evaluation a worker produced for a
	// job-completion command (ADR-0066): the inputs, outputs, and trace it froze off
	// the processor goroutine, recorded as history when the completion is folded. It
	// is nil for every other command and for job completions that are not decisions,
	// so — like StartVars, on the same non-hot-path completion intent — it never
	// touches the token-movement fast path.
	Decision *model.DecisionEvaluationValue
	// ToolCalls carries the tools an agent chose for the next round of an agent-driven
	// ad-hoc subprocess (ADR-0253), riding on that container's job-completion command the
	// way Decision rides on a business rule task's. It is engine control data, not process
	// data: putting it in StartVars would leak it into FEEL, the variable timeline and
	// every downstream expression. Empty for every other command — and an empty list on
	// an agent container's completion is the agent saying it is done, which is why the
	// zero value is the ending, not an error.
	ToolCalls []model.ToolCall
	// AgentRun is a worker's account of the model call this completion ends: the model
	// that answered, its token counts, the texts (ADR-0566). The API
	// allocates it off the run loop; the handler states everything that decides
	// anything — element, round, sums, bound — and freezes it into an AgentRun event
	// beside JobCompleted. nil when the worker reported nothing, which still records
	// the call.
	AgentRun *model.AgentRunValue
	// Actor identifies who submitted an external variable-modify command (ADR-0098):
	// the acting principal's username, frozen into the audit event the modify emits so
	// the "who changed it" trail is durable and replayable. Empty for every other
	// command (and for a modify made with auth off / by an unidentified caller). It
	// rides only on the non-hot-path IntentVariableModify command, so it never touches
	// the token-movement fast path.
	Actor string
	// Reason is the operator's justification for an intervention that forces a step the
	// engine would not have taken on its own — completing a parked job by hand (ADR-0159).
	// It rides only on such a command, alongside Manual, and is frozen into the audit event
	// the handler emits, so "why" is as durable and replayable as "who". Empty for every
	// other command, so it never touches the token-movement fast path.
	Reason string
	// Manual marks a completion an operator forced rather than a worker reporting real
	// work (ADR-0159). It is the explicit gate for the audit record — never inferred from
	// Reason being set — so a manual completion is always attributable even if the reason
	// is somehow empty, and a worker's completion never mints an operator-action record.
	// A BPMN error thrown by hand carries it for the same reason (ADR-0089).
	Manual bool
	// Answer marks a user task's completion as a person's answer (ADR-0554): who
	// completed it and through which form revision. The API allocates it off the run
	// loop; the handler fills in where the task sat and freezes it into a TaskAnswered
	// event beside JobCompleted. nil for every other completion — a worker's, an
	// operator's forced one — and it rides only on the non-hot-path completion intent.
	Answer *model.TaskAnswerValue
	// ErrorMessage is what a worker said about the BPMN error it threw (ADR-0089), the
	// text an operator reads on the incident when nothing catches the error. It rides
	// only on the non-hot-path IntentJobErrorThrown command, beside the code in
	// Value.incident.Message, so it never touches the token-movement fast path.
	ErrorMessage string
	// RetryBackoff is the delay (unix-nanoseconds) a worker asked to wait before its failed
	// job may be retried (ADR-0111). It rides only on the non-hot-path IntentJobFailed command;
	// the handler reads the clock at command time and freezes now+RetryBackoff into the job's
	// RetryDueDate (invariant I6). 0 means retry immediately (the pre-0111 behavior).
	RetryBackoff int64
	// LeaseFor is how long (in nanoseconds) a worker asked to hold a job it is activating
	// (ADR-0007). It rides only on the non-hot-path IntentJobActivated command; like
	// RetryBackoff, the handler reads the clock at command time and freezes
	// now+LeaseFor into the job's LeaseExpiresAt, so a replay lands on the same instant
	// (invariant I6).
	LeaseFor int64
	// Created, when set, is where an instance-creation command reports the key the
	// new instance was given. The key is minted while the command is processed, so a
	// caller that needs it — the API start, which records which instance works an
	// order's position — cannot know it before, and nothing afterwards could tell its
	// instance from one another caller started in the same batch.
	//
	// Written on the processor goroutine during RunUntilIdle and read by the caller
	// only after that returned without error, so it is read once the instance is
	// durable (invariant I2) and the loop's rendezvous orders the two. nil on every
	// other command; it rides only on the non-hot-path creation intent, and a
	// pointer the caller owns allocates nothing here (invariant I1). Commands are
	// never replayed (I6), so recovery never writes through it.
	Created *uint64
	// Triggered is where a directed trigger's answer is written (ADR-0425): whether
	// it created an instance, answered from a receipt, or was refused and why. The
	// same contract as Created — written on the processor goroutine, read after
	// RunUntilIdle returned, never on a replayed command.
	Triggered *TriggerResult
	// Environment is where a change of an environment value reports what it did
	// (ADR-draft-environment-values-conditional-start): whether anything changed, and
	// the instances conditional starts created. Same contract as Triggered.
	Environment *EnvironmentResult
	// Delivered is where a directed delivery's answer is written
	// (ADR-0428), under the
	// same contract as Triggered.
	Delivered *DeliveryResult
	// Reported is where an action outcome report's answer is written (ADR-0429 §3):
	// recorded now, answered from the record, or refused as a second ending of the
	// same command. Same contract as Triggered.
	Reported *OutcomeResult
	// Authorized is where a decision's recording is answered
	// (ADR-0475): recorded, or refused because the
	// lease it was made for is gone. Same contract as Triggered.
	Authorized *AuthorizationResult
	// Approved is where an approver's answer is answered. Same contract as Triggered.
	Approved *ApprovalResult
	// MessageTTL is how long a published message stays useful when nothing waits for
	// it yet (ADR-0370): zero, the default, keeps ADR-0020's no-op for an unmatched
	// publish, and a positive value buffers it for a subscription that opens later.
	// It rides only on a client's publish command, never on token movement.
	MessageTTL time.Duration
	// MessageID is the sender's id for a published message, "" for none. With a
	// MessageTTL it makes a repeat of the same message a no-op while the first lives.
	MessageID string
}

// sideEffect is work to run after the batch's fsync (invariant I2). It is a
// typed value, not a closure, so registering one does not allocate.
type sideEffect struct {
	jobType int32 // notify that a job of this type became available
}

// Clock supplies wall-clock time. It is injected so tests can drive time
// deterministically (invariant I4: time is read into events, never inside
// applyToState).
type Clock interface {
	Now() int64 // unix nanoseconds
}

// SystemClock reads the host clock.
type SystemClock struct{}

func (SystemClock) Now() int64 { return time.Now().UnixNano() }

// keyGen mints globally unique keys for a partition. The counter is restored on
// recovery to the highest key seen so live keys never collide with replayed
// ones; keys themselves are frozen into events and read back on replay, never
// regenerated (invariant I6).
type keyGen struct {
	partition uint16
	counter   uint64
}

func (k *keyGen) next() uint64 {
	k.counter++
	return model.NewKey(k.partition, k.counter)
}
