package model

import (
	"encoding/binary"
	"encoding/json"
	"sort"
	"strings"
)

// Value is the typed payload of a record. Each implementation owns a fixed
// binary layout. encode appends to a caller-owned buffer (no allocation when
// the buffer has spare capacity, satisfying invariant I1); decode reads a
// payload back, returning ErrShortBuffer if src is truncated.
//
// The methods are unexported on purpose: the set of value types is closed to
// this package, which keeps encode/decode and the newValue dispatch in lockstep.
type Value interface {
	// ValueType reports the discriminator a header should carry for this payload.
	ValueType() ValueType
	encode(dst []byte) []byte
	decode(src []byte) error
}

// Strings carried by payloads (element ids, job types) are interned to int32
// indices at compile time — never stored as text on the log (invariant I5).
// Cross-referenced data (variables) lives in its own state, referenced by key,
// not copied into these payloads.

// ElementInstanceValue is the token-carrying state of one active BPMN element.
type ElementInstanceValue struct {
	ProcessInstanceKey uint64
	ProcessDefKey      uint64
	ElementId          int32  // INDEX into the compiled graph, not a string
	FlowScopeKey       uint64 // parent scope (subprocess instance), 0 = root
	BpmnElementType    uint8  // for fast dispatch
	// AttachedToKey links a boundary event's element instance to the host activity
	// instance it is attached to (0 for every non-boundary element). It lets an
	// interrupting boundary find and terminate its host, and a completing host find
	// and disarm its boundary events (ADR-0040).
	AttachedToKey uint64
	TokenID       uint64
	ParentTokenID uint64
	SourceFlowId  int32
	// MultiInstance marks an element instance's role in a multi-instance activity
	// (ADR-0077): 0 = not multi-instance, 1 = the body (the scope that seeds the
	// iterations), 2 = an inner iteration (running the node's real behavior, scoped
	// under the body). Append-compatible: an old record without it decodes to 0.
	MultiInstance uint8
	// EventGatewayKey labels a catch event armed by an event-based gateway with the
	// gateway's element-instance key — its race group (ADR-0110). The first armed catch to
	// fire cancels every other live instance sharing this key. 0 for every element not armed
	// by an event gateway. Append-compatible: an old record without it decodes to 0.
	EventGatewayKey uint64
	// ConditionMet is the latch of an armed non-interrupting conditional boundary event or
	// event-subprocess trigger: 1 while its condition was true when last evaluated, 0
	// otherwise. It fires again only after its condition was false in between
	// (ADR-draft-repeatable-conditional-events). Written by IntentConditionLatched.
	// Encoded only when set, so every other element instance's record is the size it
	// was; a record without it decodes to 0.
	ConditionMet uint8
}

const elementInstanceLegacySize = 8 + 8 + 4 + 8 + 1 + 8
const elementInstanceSize = elementInstanceLegacySize + 8 + 8 + 4
const elementInstanceMISize = elementInstanceSize + 1
const elementInstanceEGSize = elementInstanceMISize + 8
const elementInstanceCondSize = elementInstanceEGSize + 1

func (*ElementInstanceValue) ValueType() ValueType { return VTElementInstance }

func (v *ElementInstanceValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessDefKey)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.ElementId))
	dst = binary.LittleEndian.AppendUint64(dst, v.FlowScopeKey)
	dst = append(dst, v.BpmnElementType)
	dst = binary.LittleEndian.AppendUint64(dst, v.AttachedToKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.TokenID)
	dst = binary.LittleEndian.AppendUint64(dst, v.ParentTokenID)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.SourceFlowId))
	dst = append(dst, v.MultiInstance)
	dst = binary.LittleEndian.AppendUint64(dst, v.EventGatewayKey)
	if v.ConditionMet != 0 {
		dst = append(dst, v.ConditionMet)
	}
	return dst
}

func (v *ElementInstanceValue) decode(src []byte) error {
	if len(src) < elementInstanceLegacySize {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src[0:])
	v.ProcessDefKey = binary.LittleEndian.Uint64(src[8:])
	v.ElementId = int32(binary.LittleEndian.Uint32(src[16:]))
	v.FlowScopeKey = binary.LittleEndian.Uint64(src[20:])
	v.BpmnElementType = src[28]
	v.AttachedToKey = binary.LittleEndian.Uint64(src[29:])
	if len(src) >= elementInstanceSize {
		v.TokenID = binary.LittleEndian.Uint64(src[37:])
		v.ParentTokenID = binary.LittleEndian.Uint64(src[45:])
		v.SourceFlowId = int32(binary.LittleEndian.Uint32(src[53:]))
	}
	if len(src) >= elementInstanceMISize {
		v.MultiInstance = src[57]
	}
	if len(src) >= elementInstanceEGSize {
		v.EventGatewayKey = binary.LittleEndian.Uint64(src[58:])
	}
	if len(src) >= elementInstanceCondSize {
		v.ConditionMet = src[66]
	}
	return nil
}

// JobValue is service-task work waiting for an external worker. Variables are
// referenced via the element/instance scope, not embedded here. Assignee is the
// user-task assignee (ADR-0042): empty for a service-task job, and for a user
// task it starts at the model's default and is rewritten by claim/unclaim. It is
// the one variable-length field; for a service job it encodes as a 4-byte zero
// length and decodes to "" with no allocation, keeping the hot path clean (I1).
type JobValue struct {
	ProcessInstanceKey uint64
	ElementInstanceKey uint64
	JobType            int32 // interned string → index
	Retries            int32
	// Deadline is the *user task* due date (ADR-0032) — when the work is due, not
	// anything about a worker. It is displayed and sorted on, and a job carrying one is
	// as pullable as any other. The worker lease lives in LeaseExpiresAt below; the two
	// were nearly conflated, and a user task with a due date would then have been
	// invisible to every worker.
	Deadline int64
	Assignee string
	// RetryDueDate is the unix-nano instant a failed-but-retryable job may be handed to a
	// worker again — a retry backoff (ADR-0111). While it is non-zero and in the future the
	// job is held OFF the activatable index; a retry timer clears it when the backoff elapses.
	// 0 means "pullable now" (no backoff), which is every job's steady state. Append-compatible:
	// an old record without it decodes to 0.
	RetryDueDate int64
	// LeaseExpiresAt is the unix-nano instant an external worker's claim on this job runs
	// out (ADR-0007). While it is non-zero the job is held OFF the activatable index and
	// Assignee names the holder; a lease timer clears it when the deadline passes, and the
	// job is offered again. 0 means unheld, which is every job's steady state.
	// Append-compatible: an old record without it decodes to 0.
	LeaseExpiresAt int64
	// LeaseEpoch counts how many times this job has been leased, and is the fencing
	// token a worker presents when it reports an outcome (ADR-0007's third open item).
	// Assignee alone does not fence: two instances of one worker deployment share a
	// name, so a completion from a holder whose lease expired would be accepted while
	// the second instance still holds the job. The epoch differs per lease, so a
	// stale report presents a number the job has moved past and is refused.
	//
	// It is incremented at command time and written into the JobActivated event, never
	// recomputed on replay (I6). Append-compatible: an old record decodes to 0, which
	// reads correctly as "never leased".
	LeaseEpoch uint64
	// CandidateGroups is the resolved group assignment, comma-separated, seeded from
	// the model when the task activates — the same way Assignee is. It lives on the
	// job because a model may name its groups with an expression, and what that
	// expression evaluated to is a fact about *this* instance rather than about the
	// definition (ADR-0318). Append-compatible: a
	// record written before it decodes to "", and a reader falls back to the model's
	// own value for those.
	CandidateGroups string
	// CreatedAt is the unix-nano instant the job was created — when a user task was
	// opened, which the inbox shows on every row. It is the JobCreated event's header
	// timestamp, stamped by applyToState and carried by every later re-put of the job,
	// so replay rebuilds it identically (I4/I6). Append-compatible: a record written
	// before it decodes to 0, read as "not recorded".
	CreatedAt int64
}

const jobSize = 8 + 8 + 4 + 4 + 8

func (*JobValue) ValueType() ValueType { return VTJob }

func (v *JobValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ElementInstanceKey)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.JobType))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.Retries))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.Deadline))
	dst = appendString(dst, v.Assignee)
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.RetryDueDate))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.LeaseExpiresAt))
	dst = binary.LittleEndian.AppendUint64(dst, v.LeaseEpoch)
	dst = appendString(dst, v.CandidateGroups)
	return binary.LittleEndian.AppendUint64(dst, uint64(v.CreatedAt))
}

func (v *JobValue) decode(src []byte) error {
	if len(src) < jobSize {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src[0:])
	v.ElementInstanceKey = binary.LittleEndian.Uint64(src[8:])
	v.JobType = int32(binary.LittleEndian.Uint32(src[16:]))
	v.Retries = int32(binary.LittleEndian.Uint32(src[20:]))
	v.Deadline = int64(binary.LittleEndian.Uint64(src[24:]))
	assignee, rest, err := readString(src[jobSize:])
	if err != nil {
		return err
	}
	v.Assignee = assignee
	// RetryDueDate, LeaseExpiresAt and LeaseEpoch are appended fields: a record written
	// before any of them ends earlier and leaves it zero (ADR-0111, ADR-0007).
	if len(rest) >= 8 {
		v.RetryDueDate = int64(binary.LittleEndian.Uint64(rest))
	}
	if len(rest) >= 16 {
		v.LeaseExpiresAt = int64(binary.LittleEndian.Uint64(rest[8:]))
	}
	if len(rest) >= 24 {
		v.LeaseEpoch = binary.LittleEndian.Uint64(rest[16:])
	}
	if len(rest) > 24 {
		groups, tail, err := readString(rest[24:])
		if err != nil {
			return err
		}
		v.CandidateGroups = groups
		// CreatedAt follows the groups; a record written before it ends here.
		if len(tail) >= 8 {
			v.CreatedAt = int64(binary.LittleEndian.Uint64(tail))
		}
	}
	return nil
}

// TimerValue is a timer-event subscription. The due-date index makes "which
// timers are due now" a range scan; see data-model.md.
type TimerValue struct {
	ProcessInstanceKey uint64
	ElementInstanceKey uint64
	TargetElementId    int32
	DueDate            int64
	Repetitions        int32 // remaining fires after this one; -1 = infinite (timer cycle), 0 = fire once
	// ProcessDefKey names the definition a *start* timer instantiates when it
	// fires (ADR-0051). It is 0 for an instance-owned timer (catch/boundary),
	// which is identified instead by ProcessInstanceKey/ElementInstanceKey. A
	// start timer is precisely one with ProcessInstanceKey == 0 and
	// ProcessDefKey != 0; TargetElementId then names its timer-start element.
	ProcessDefKey uint64
	// JobKey marks a job timer: non-zero means this timer, when due, acts on the job with
	// that key rather than firing an element. 0 for every ordinary (catch/boundary/start/
	// TTL) timer. Append-compatible: an old record decodes to 0.
	JobKey uint64
	// JobKind says *which* hold on the job this timer releases, and is only meaningful
	// with JobKey set. Two holds can sit on one job at once — a worker leases it and then
	// fails it with a backoff (ADR-0007 and ADR-0111) — and each timer must release only
	// its own, or the lease expiry would hand the job out early and defeat the backoff.
	// Append-compatible: a record written before this field decodes to JobTimerRetry,
	// which is what every job timer was.
	JobKind JobTimerKind
}

// JobTimerKind distinguishes the holds a job timer releases.
type JobTimerKind int32

const (
	// JobTimerRetry releases a retry backoff (ADR-0111). Zero so pre-existing records,
	// which are all retry timers, decode correctly.
	JobTimerRetry JobTimerKind = 0
	// JobTimerLease releases a worker's lease when it expires (ADR-0007).
	JobTimerLease JobTimerKind = 1
)

const timerSize = 8 + 8 + 4 + 8 + 4 + 8
const timerJobSize = timerSize + 8
const timerJobKindSize = timerJobSize + 4

func (*TimerValue) ValueType() ValueType { return VTTimer }

func (v *TimerValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ElementInstanceKey)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.TargetElementId))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.DueDate))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.Repetitions))
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessDefKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.JobKey)
	return binary.LittleEndian.AppendUint32(dst, uint32(v.JobKind))
}

func (v *TimerValue) decode(src []byte) error {
	if len(src) < timerSize {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src[0:])
	v.ElementInstanceKey = binary.LittleEndian.Uint64(src[8:])
	v.TargetElementId = int32(binary.LittleEndian.Uint32(src[16:]))
	v.DueDate = int64(binary.LittleEndian.Uint64(src[20:]))
	v.Repetitions = int32(binary.LittleEndian.Uint32(src[28:]))
	v.ProcessDefKey = binary.LittleEndian.Uint64(src[32:])
	// JobKey is an appended field: a record written before it ends at timerSize and leaves it
	// zero (an ordinary timer, ADR-0111).
	if len(src) >= timerJobSize {
		v.JobKey = binary.LittleEndian.Uint64(src[timerSize:])
	}
	// JobKind likewise: a record written before it decodes to JobTimerRetry, which every
	// job timer was until leases existed (ADR-0007).
	if len(src) >= timerJobKindSize {
		v.JobKind = JobTimerKind(binary.LittleEndian.Uint32(src[timerJobSize:]))
	}
	return nil
}

// ProcessInstanceState marks where an instance is in its lifecycle. The zero
// value is Active; the terminal states are only ever stored in the history
// index (an active instance's record always carries Active). See ADR-0017.
type ProcessInstanceState uint8

const (
	PIActive     ProcessInstanceState = iota // running
	PICompleted                              // reached its end normally
	PITerminated                             // ended by termination
)

func (s ProcessInstanceState) String() string {
	switch s {
	case PICompleted:
		return "completed"
	case PITerminated:
		return "terminated"
	default:
		return "active"
	}
}

// ProcessInstanceValue is the running instance as a whole — the root scope a
// process's element instances live under. CreatedAt is set at activation (the
// activation event's timestamp, so it replays identically — invariant I6);
// CorrelationKey records the message key a message-start instance was created
// with ("" for API/timer/none starts, ADR-0035). State and CompletedAt are set
// only on the history record written when an instance ends (ADR-0017); while
// live, they carry their zero values (Active, 0).
type ProcessInstanceValue struct {
	ProcessDefKey  uint64
	State          ProcessInstanceState
	CompletedAt    int64  // unix nano when it reached a terminal state; 0 while active
	CreatedAt      int64  // unix nano when the instance was activated
	CorrelationKey string // message correlation key a message-start instance began with; "" otherwise
	// ParentElementInstanceKey is the call-activity element instance that started
	// this instance as its child, 0 for a root instance (API/message/timer start).
	// A completing child resumes its caller through it (ADR-0076).
	ParentElementInstanceKey uint64
	// ExpiryDueDate is the due date (unix nano) of this instance's TTL expiry timer,
	// 0 when the definition has no TTL (ADR-0085). Stored so completion/termination can
	// cancel that timer by key (the instance key) without scanning the timer index.
	ExpiryDueDate int64
	// CompletedPosition is the log position of the instance's terminal event, set only
	// on the history record (0 while active, and 0 on records written before this field,
	// ADR-0115). Since the terminal event is an instance's last, it is the instance's
	// highest position — so history retention can prove every event is exported
	// (CompletedPosition <= exported position) before hard-deleting the instance.
	CompletedPosition uint64
	// PurgeDueDate is when history retention is scheduled to hard-delete this finished
	// instance: CompletedAt + the definition's atlas:historyTtl, 0 when it declares none
	// (ADR-0146). Frozen on the terminal event so applyToState can index the instance by
	// it — and read back from the purge event to drop that index entry — without either
	// fold reading a clock or a definition.
	PurgeDueDate int64
	// PredecessorInstanceKey is the instance this one continues: a fork migration ends
	// an instance whose tokens cannot be rebound onto another version and starts this
	// one in that version at operator-named resume points, carrying the data across
	// (ADR-0389). 0 for every instance that began on its own.
	//
	// It is the successor's half of a link both records carry, so either instance
	// answers "where did this come from" and "where did this go" without a scan.
	PredecessorInstanceKey uint64
	// SuccessorInstanceKey is the instance that continues this one: set on the terminal
	// event of a forked-away instance, so the history record still names where the work
	// went. 0 for every instance that ended on its own account — which is what keeps a
	// forked predecessor distinguishable from an ordinary cancellation, both of which
	// are PITerminated (ADR-0389).
	SuccessorInstanceKey uint64
	// PublicPassHash is the SHA-256, hex, of the pass a public start link handed the
	// visitor who started this instance, when its process holds a public wizard
	// (ADR-0449). The pass is what lets that visitor, who has no account, fill the
	// steps of the instance's public wizards and nothing else. It rides in on the
	// creation command and is frozen into the activation event, so it is durable in the
	// same fsync as the instance it unlocks and read back on replay rather than
	// recomputed (I6). Empty for every other instance.
	//
	// Kept out of every JSON rendering of the record (the event export among them): it
	// cannot be turned back into the pass, but a verifier of a credential has no
	// reader outside the one route that checks it.
	PublicPassHash string `json:"-"`
	// StartedBy is the stable principal id ("usr_…") of whoever created the instance
	// through an authenticated API call, frozen into the activation event from the
	// request's principal (ADR-0475 §3). It is the
	// one trusted answer to "who initiated this": a variable naming the starter can be
	// rewritten by any later step, this cannot. Empty when nobody authenticated did —
	// a timer, a message, an open server — and on every record written before it.
	StartedBy string
}

// processInstanceLegacySize is the original fixed layout (ProcessDefKey, State,
// CompletedAt). CreatedAt and the variable-length CorrelationKey were appended
// later; a record written before them decodes with those fields left zero, so
// old logs replay unchanged (ADR-0017).
const processInstanceLegacySize = 8 + 1 + 8

func (*ProcessInstanceValue) ValueType() ValueType { return VTProcessInstance }

func (v *ProcessInstanceValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessDefKey)
	dst = append(dst, byte(v.State))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.CompletedAt))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.CreatedAt))
	dst = appendString(dst, v.CorrelationKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ParentElementInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.ExpiryDueDate))
	dst = binary.LittleEndian.AppendUint64(dst, v.CompletedPosition)
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.PurgeDueDate))
	dst = binary.LittleEndian.AppendUint64(dst, v.PredecessorInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.SuccessorInstanceKey)
	dst = appendString(dst, v.PublicPassHash)
	return appendString(dst, v.StartedBy)
}

func (v *ProcessInstanceValue) decode(src []byte) error {
	if len(src) < processInstanceLegacySize {
		return ErrShortBuffer
	}
	v.ProcessDefKey = binary.LittleEndian.Uint64(src[0:])
	v.State = ProcessInstanceState(src[8])
	v.CompletedAt = int64(binary.LittleEndian.Uint64(src[9:]))
	// CreatedAt and CorrelationKey are appended fields: a legacy record ends here
	// and leaves them zero-valued.
	rest := src[processInstanceLegacySize:]
	if len(rest) < 8 {
		return nil
	}
	v.CreatedAt = int64(binary.LittleEndian.Uint64(rest))
	key, tail, err := readString(rest[8:])
	if err != nil {
		return err
	}
	v.CorrelationKey = key
	// ParentElementInstanceKey is a later appended field: a record written before it
	// ends after the correlation key and leaves it zero (a root instance).
	if len(tail) >= 8 {
		v.ParentElementInstanceKey = binary.LittleEndian.Uint64(tail)
	}
	// ExpiryDueDate is a later appended field: a record written before it ends after
	// the parent key and leaves it zero (no TTL).
	if len(tail) >= 16 {
		v.ExpiryDueDate = int64(binary.LittleEndian.Uint64(tail[8:]))
	}
	// CompletedPosition is a later appended field: a record written before it ends
	// after the expiry due date and leaves it zero (no terminal position recorded).
	if len(tail) >= 24 {
		v.CompletedPosition = binary.LittleEndian.Uint64(tail[16:])
	}
	// PurgeDueDate is a later appended field: a record written before it ends after
	// the completed position and leaves it zero (no history TTL scheduled it).
	if len(tail) >= 32 {
		v.PurgeDueDate = int64(binary.LittleEndian.Uint64(tail[24:]))
	}
	// The two fork links are the newest appended fields: a record written before them
	// ends after the purge due date and leaves both zero — an instance that neither
	// continues another nor was continued by one
	// (ADR-0389).
	if len(tail) >= 40 {
		v.PredecessorInstanceKey = binary.LittleEndian.Uint64(tail[32:])
	}
	if len(tail) >= 48 {
		v.SuccessorInstanceKey = binary.LittleEndian.Uint64(tail[40:])
	}
	// The public pass hash is the newest appended field: a record written before it
	// ends after the successor key and leaves it empty — an instance no public start
	// handed a pass for (ADR-0449).
	v.StartedBy = ""
	if len(tail) > 48 {
		hash, rest, err := readString(tail[48:])
		if err != nil {
			return err
		}
		v.PublicPassHash = hash
		// The starter follows the pass hash: a record written before it ends there and
		// was started by nobody this log can name.
		if len(rest) > 0 {
			who, _, err := readString(rest)
			if err != nil {
				return err
			}
			v.StartedBy = who
		}
	}
	return nil
}

// VarKind tags the FEEL values Atlas persists for a variable: the scalars, plus
// VarJSON for the structured values (objects and arrays) an author or a script
// produces.
type VarKind uint8

const (
	VarNull   VarKind = iota // no value
	VarBool                  // Bool is meaningful
	VarNumber                // Text is the canonical decimal string
	VarString                // Text is the string contents
	// VarJSON is a structured value (object or array). Text is its canonical
	// JSON encoding; it is re-parsed into a FEEL context/list when bound into an
	// evaluation. Kept as text so the durable record format is unchanged — a new
	// kind byte over the same length-prefixed Text (ADR-0009, ADR-0037).
	VarJSON
)

// VariableValue is a process variable: a named value owned by a scope (the
// process instance root for now). Unlike the graph-derived payloads, a variable
// carries genuine runtime data (its name and contents), so its encoding is
// length-prefixed rather than fixed-size.
type VariableValue struct {
	ScopeKey uint64 // owning scope (process instance key today)
	Name     string
	Kind     VarKind
	Bool     bool
	Text     string // number canonical string or string contents; empty otherwise
	// ProducerKey names the element instance whose processing wrote this value: the
	// task whose job returned it, the activity whose io-mapping or script produced it,
	// the catch event the message payload arrived on. It is the fact that says *who
	// wrote this*, which no diff of two variable snapshots can recover — on two
	// parallel branches both branches see both writes, so both appear to have made
	// them (ADR-0219).
	//
	// 0 means no element wrote it: the instance's start variables, an operator's
	// override (ADR-0098 records that one), or a record written before attribution
	// existed. Stamped at command time and frozen into the event, never recomputed on
	// replay (I6). Append-compatible: an old record ends after Text and decodes to 0.
	ProducerKey uint64
	// Index is which element of a list variable this write sets, or -1 for a write of
	// the whole value — which is what every write outside a multi-instance activity's
	// output collection is.
	//
	// A loop collects one result per iteration into one list. Writing the whole list
	// each time put the growing collection into the log and into the variable timeline
	// once per iteration, so the bytes written grew with the *square* of the iteration
	// count: a hundred thousand results of a kilobyte each cost a hundred gigabytes to
	// record a hundred megabytes of answer. Naming the element instead makes the record
	// the size of one result (ADR-0296).
	Index int32

	// Indexed says this write belongs in the variable value index: its process
	// declared the name searchable (atlas:searchable) and the write is at the
	// instance's root scope.
	//
	// It is decided at command time and frozen into the event, never recomputed on
	// replay (I6) — and it has to be, because applyToState holds the record and
	// nothing else: it cannot ask a compiled process whether a name is searchable.
	// Append-compatible: a record written before the index existed ends after the
	// producer key and decodes to false, which is honest — such a write is not in the
	// index.
	Indexed bool
}

func (*VariableValue) ValueType() ValueType { return VTVariable }

// MaxIndexedValueBytes bounds what the variable value index stores per entry. The
// index exists to find an instance by a business value — an identity, an order
// number, a case reference — and those are short. The bound is what keeps one
// pathological write from dominating the index, and it is checked rather than
// truncated: a truncated key would answer an exact-match query with a wrong row.
const MaxIndexedValueBytes = 256

// IndexText is the value's canonical text for the variable value index, and whether
// it can be indexed at all.
//
// The index is an ordered key-value index, so it answers equality and prefix over a
// byte string and nothing else. That admits the scalars and excludes the rest: a
// structured value is not something anyone searches for by its exact encoding, a NUL
// byte would break the terminator the exact match relies on, and a value past
// [MaxIndexedValueBytes] is refused rather than cut short.
//
// The search side calls this on the query's value, so a query and a write agree on
// the bytes by construction rather than by two implementations happening to match.
func (v *VariableValue) IndexText() (string, bool) {
	var text string
	switch v.Kind {
	case VarString, VarNumber:
		text = v.Text
	case VarBool:
		text = "false"
		if v.Bool {
			text = "true"
		}
	default:
		return "", false // VarNull carries nothing to match; VarJSON is not sought by encoding
	}
	if len(text) > MaxIndexedValueBytes || strings.ContainsRune(text, 0) {
		return "", false
	}
	return text, true
}

// EncipheredMarker opens the JSON envelope a personal value is stored as (ADR-0314).
//
// It lives here, beside the variable's own encoding, because it is part of what a
// stored variable can *be* — and because the engine has to recognise one without being
// able to open it. The sealing and opening live in the vault, which is the only place
// that may hold a key; this const is what keeps the two from drifting, since the vault
// builds and matches its envelopes against it.
const EncipheredMarker = `{"atlas:personal":`

// EncipheredSubject returns the data subject a sealed personal value was enciphered for,
// read from the envelope's clear header (ADR-0314: the subject's id is a reference, and
// travels in the clear on purpose). It needs no key. ok is false when text is not an
// envelope with a subject.
//
// The engine uses it to refuse a sealed value copied into a scope whose data subject is
// somebody else: the value would still open, under its own subject's key, but an erasure
// of the instance's subject would leave it readable.
func EncipheredSubject(text string) (string, bool) {
	if !strings.HasPrefix(text, EncipheredMarker) {
		return "", false
	}
	var env map[string]struct {
		Subject string `json:"subject"`
	}
	if json.Unmarshal([]byte(text), &env) != nil || len(env) != 1 {
		return "", false
	}
	for _, e := range env {
		return e.Subject, e.Subject != ""
	}
	return "", false
}

// IsEnciphered reports whether this value holds a sealed personal value rather than a
// readable one. It needs no key, which is the point: the single writer uses it to refuse
// a write of a declared personal variable that arrived in the clear — the one check that
// makes the rule hold on every path into an instance, including the ones no edge can
// seal because the target instance is only known once a message correlates.
func (v *VariableValue) IsEnciphered() bool {
	return v.Kind == VarJSON && strings.HasPrefix(v.Text, EncipheredMarker)
}

func (v *VariableValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ScopeKey)
	dst = appendString(dst, v.Name)
	dst = append(dst, byte(v.Kind))
	if v.Bool {
		dst = append(dst, 1)
	} else {
		dst = append(dst, 0)
	}
	dst = appendString(dst, v.Text)
	dst = binary.LittleEndian.AppendUint64(dst, v.ProducerKey)
	if v.Indexed {
		dst = append(dst, 1)
	} else {
		dst = append(dst, 0)
	}
	return binary.LittleEndian.AppendUint32(dst, uint32(v.Index+1))
}

func (v *VariableValue) decode(src []byte) error {
	if len(src) < 8 {
		return ErrShortBuffer
	}
	v.ScopeKey = binary.LittleEndian.Uint64(src)
	rest := src[8:]
	name, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.Name = name
	if len(rest) < 2 {
		return ErrShortBuffer
	}
	v.Kind = VarKind(rest[0])
	v.Bool = rest[1] != 0
	text, tail, err := readString(rest[2:])
	if err != nil {
		return err
	}
	v.Text = text
	// ProducerKey is an appended field: a record written before it ends after the text
	// and leaves it zero — "no element is known to have written this".
	v.ProducerKey = 0
	if len(tail) >= 8 {
		v.ProducerKey = binary.LittleEndian.Uint64(tail)
	}
	// Indexed is appended after it, and reads false on a record written before the
	// value index existed — such a write really is not in the index.
	v.Indexed = len(tail) >= 9 && tail[8] != 0
	// Index is appended after that, stored one higher so that a record written before
	// it existed — which ends here and reads zero — decodes to -1, "this write is the
	// whole value". Every such record is exactly that.
	v.Index = -1
	if len(tail) >= 13 {
		v.Index = int32(binary.LittleEndian.Uint32(tail[9:])) - 1
	}
	return nil
}

// DataObjectValue is a BPMN data object owned by a scope (the process instance
// root today). It is variable-shaped — a name and a typed value reusing the same
// VarKind machinery, so a data object can hold a structured VarJSON payload
// (ADR-0037) — plus a State: the BPMN data state (e.g. "received", "approved").
// Its encoding mirrors VariableValue with the extra State string between the name
// and the kind byte; like a variable it carries genuine runtime data, so it is
// length-prefixed rather than fixed-size (ADR-0053).
type DataObjectValue struct {
	ScopeKey uint64 // owning scope (process instance key today)
	Name     string
	State    string // BPMN data state; "" when the object declares none
	Kind     VarKind
	Bool     bool
	Text     string // number canonical string, string contents, or canonical JSON; empty otherwise
	// ProducerKey names the element instance whose processing wrote this value: the
	// activity whose data output association produced it (ADR-0058/0060). It is the
	// fact that says *who wrote this*, which no diff of two data-object snapshots can
	// recover — on two parallel branches both branches see both writes, so both appear
	// to have made them. Data objects take the same answer variables took (ADR-0219).
	//
	// 0 means no element wrote it: the seeding at instance creation, or a record
	// written before attribution existed. Stamped at command time and frozen into the
	// event, never recomputed on replay (I6). Append-compatible: an old record ends
	// after Text and decodes to 0.
	ProducerKey uint64
}

func (*DataObjectValue) ValueType() ValueType { return VTDataObject }

func (v *DataObjectValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ScopeKey)
	dst = appendString(dst, v.Name)
	dst = appendString(dst, v.State)
	dst = append(dst, byte(v.Kind))
	if v.Bool {
		dst = append(dst, 1)
	} else {
		dst = append(dst, 0)
	}
	dst = appendString(dst, v.Text)
	return binary.LittleEndian.AppendUint64(dst, v.ProducerKey)
}

func (v *DataObjectValue) decode(src []byte) error {
	if len(src) < 8 {
		return ErrShortBuffer
	}
	v.ScopeKey = binary.LittleEndian.Uint64(src)
	rest := src[8:]
	name, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.Name = name
	state, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.State = state
	if len(rest) < 2 {
		return ErrShortBuffer
	}
	v.Kind = VarKind(rest[0])
	v.Bool = rest[1] != 0
	text, tail, err := readString(rest[2:])
	if err != nil {
		return err
	}
	v.Text = text
	// ProducerKey is an appended field: a record written before it ends after the text
	// and leaves it zero — "no element is known to have written this" (ADR-0219).
	v.ProducerKey = 0
	if len(tail) >= 8 {
		v.ProducerKey = binary.LittleEndian.Uint64(tail)
	}
	return nil
}

// DecisionEvaluationValue is one business rule task's DMN decision evaluation,
// retained for debugging (ADR-0066). It freezes what the worker computed off the
// processor goroutine: the input context the decision was given, the outputs it
// produced, and the temis trace explaining which rules fired. The three payloads
// are canonical JSON text (InputsJSON and OutputsJSON are objects; TraceJSON is the
// temis trace tree, or "" when the evaluator produced none — e.g. a literal-
// expression decision or a remote decision whose worker returned no trace).
//
// It is keyed under its owning ProcessInstanceKey as append-only history — one
// record per evaluation, never overwritten — so an operator can inspect after the
// fact exactly how a decision was made. ElementInstanceKey, ProcessDefKey and
// ElementId locate the business rule task on its instance and diagram. Like a
// variable it carries genuine runtime data, so its encoding is length-prefixed.
type DecisionEvaluationValue struct {
	ProcessInstanceKey uint64 // owning instance (the scope this record is keyed under)
	ElementInstanceKey uint64 // the business rule task instance that evaluated
	ProcessDefKey      uint64 // the process definition, to map ElementId onto the diagram
	ElementId          int32  // interned diagram node id of the business rule task
	DecisionId         string // the evaluated DMN decision id
	InputsJSON         string // canonical JSON object: the decision's input context
	OutputsJSON        string // canonical JSON object: the decision's outputs (name → value)
	TraceJSON          string // temis trace JSON (which rules fired); "" when none
	// DecisionKey is the deployment whose model answered: a decision deployment, or
	// the process's own key for a bundled model. It is what makes the version that
	// ran a fact in the log once latest is resolved when the job is worked
	// (ADR-0423). An appended field: a
	// record written before it ends after TraceJSON and reads 0, "not recorded".
	DecisionKey uint64
}

func (*DecisionEvaluationValue) ValueType() ValueType { return VTDecisionEvaluation }

func (v *DecisionEvaluationValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ElementInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessDefKey)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.ElementId))
	dst = appendString(dst, v.DecisionId)
	dst = appendString(dst, v.InputsJSON)
	dst = appendString(dst, v.OutputsJSON)
	dst = appendString(dst, v.TraceJSON)
	return binary.LittleEndian.AppendUint64(dst, v.DecisionKey)
}

func (v *DecisionEvaluationValue) decode(src []byte) error {
	if len(src) < 28 {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src)
	v.ElementInstanceKey = binary.LittleEndian.Uint64(src[8:])
	v.ProcessDefKey = binary.LittleEndian.Uint64(src[16:])
	v.ElementId = int32(binary.LittleEndian.Uint32(src[24:]))
	rest := src[28:]
	decisionId, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.DecisionId = decisionId
	inputs, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.InputsJSON = inputs
	outputs, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.OutputsJSON = outputs
	trace, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.TraceJSON = trace
	// DecisionKey is appended: a record written before it ends here.
	if len(rest) >= 8 {
		v.DecisionKey = binary.LittleEndian.Uint64(rest)
	}
	return nil
}

// VariableAuditValue records one external variable override for audit (ADR-0098):
// who set which variable, to what value, on which scope. It is keyed under its
// owning ProcessInstanceKey as append-only history — one record per variable an
// operator sets — so the "who changed it" trail folds into the same instance
// timeline as the variable snapshot at the same log position, and survives the
// instance finishing. Actor is the acting principal's username, or "" when auth is
// off (single-user) or the caller is unidentified. Name/Kind/Bool/Text mirror the
// VariableValue that was written, so the audit row is self-contained. Like a variable
// it carries genuine runtime data, so its encoding is length-prefixed.
type VariableAuditValue struct {
	ProcessInstanceKey uint64 // owning instance (the scope this record is keyed under)
	ScopeKey           uint64 // the scope the variable was written to (root or a sub-scope)
	Actor              string // who performed the override; "" when auth is off / unidentified
	Name               string // the variable that was set
	Kind               VarKind
	Bool               bool
	Text               string // number canonical string, string contents, or canonical JSON; empty otherwise
}

func (*VariableAuditValue) ValueType() ValueType { return VTVariableAudit }

func (v *VariableAuditValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ScopeKey)
	dst = appendString(dst, v.Actor)
	dst = appendString(dst, v.Name)
	dst = append(dst, byte(v.Kind))
	if v.Bool {
		dst = append(dst, 1)
	} else {
		dst = append(dst, 0)
	}
	return appendString(dst, v.Text)
}

func (v *VariableAuditValue) decode(src []byte) error {
	if len(src) < 16 {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src)
	v.ScopeKey = binary.LittleEndian.Uint64(src[8:])
	rest := src[16:]
	actor, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.Actor = actor
	name, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.Name = name
	if len(rest) < 2 {
		return ErrShortBuffer
	}
	v.Kind = VarKind(rest[0])
	v.Bool = rest[1] != 0
	text, _, err := readString(rest[2:])
	if err != nil {
		return err
	}
	v.Text = text
	return nil
}

// OperatorActionKind is the verb of an operator intervention. It is a small closed
// vocabulary encoded as a byte rather than free text, so the log never carries a
// model string (invariant I5) and the record stays fixed-width apart from its two
// genuinely free-form fields.
type OperatorActionKind uint8

const (
	// OperatorActionCompleteJob is an operator completing a parked job by hand, the
	// job a worker would otherwise have completed (ADR-0159).
	OperatorActionCompleteJob OperatorActionKind = iota + 1
	// OperatorActionMigrate is an operator rebinding a running instance to another
	// deployed version of its process (ADR-0162). It is the audit half of the
	// migration: the rebinding itself is VTProcessMigration, and this record is what
	// makes it visible — who, why, and at which log position the instance stopped being
	// the old version and started being the new one, which is what lets the replay
	// resolve each step through the definition that was in force at it.
	OperatorActionMigrate
	// OperatorActionForkedTo is written on the instance an operator forked *away from*:
	// its tokens could not be rebound onto the target version, so it was terminated and
	// its work continued in a new instance of that version
	// (ADR-0389). Which instance that is, is on the record —
	// SuccessorInstanceKey — so this kind carries only who ended it and why.
	OperatorActionForkedTo
	// OperatorActionForkedFrom is the same fork seen from the successor: the instance
	// did not begin at a start event but continued another instance's work at resume
	// points an operator named. Its predecessor is on its record; this is what makes the
	// successor's timeline open with the reason it exists rather than with a token
	// appearing in the middle of the diagram.
	OperatorActionForkedFrom
	// OperatorActionThrowJobError is an operator throwing a BPMN error from a parked job
	// by hand, the error a worker would otherwise have thrown (ADR-0089, ADR-0159). Like a
	// completion by hand it forces a path the engine did not take on its own — here the
	// error flow — so it is recorded with who and why, and with the code it threw.
	OperatorActionThrowJobError
)

func (k OperatorActionKind) String() string {
	switch k {
	case OperatorActionCompleteJob:
		return "completeJob"
	case OperatorActionMigrate:
		return "migrate"
	case OperatorActionForkedTo:
		return "forkedTo"
	case OperatorActionForkedFrom:
		return "forkedFrom"
	case OperatorActionThrowJobError:
		return "throwJobError"
	default:
		return "OperatorActionKind(?)"
	}
}

// OperatorActionValue records one operator intervention on a running instance for
// audit (ADR-0159): who forced what, on which element, and why. ADR-0098 made an
// operator's variable corrections durable and replayable; this is its counterpart for
// the act itself — completing a parked job by hand — so a step the engine did not drive
// on its own is never indistinguishable from one it did. It is keyed under its owning
// ProcessInstanceKey as append-only history, folds into the same instance timeline at
// its log position, and survives the instance finishing.
//
// The element is referenced by ElementInstanceKey, never by its id: element ids are
// interned at compile time and never written to the log as text (invariant I5), so a
// reader resolves the id from the element instance exactly as the timeline already
// does. Actor is the acting principal's username, or "" when auth is off (single-user)
// or the caller is unidentified; Reason is the operator's justification, required by
// the surfaces that mint these records. Both are genuine runtime data, so — like a
// variable — the encoding is length-prefixed.
type OperatorActionValue struct {
	ProcessInstanceKey uint64 // owning instance (the scope this record is keyed under)
	ElementInstanceKey uint64 // the element the action was applied to; 0 when instance-wide
	JobKey             uint64 // the job that was acted on; 0 when the action is not job-scoped
	Kind               OperatorActionKind
	Actor              string // who performed it; "" when auth is off / unidentified
	Reason             string // why — free text supplied by the operator
	// FromProcessDefKey is the definition the instance was on *before* the action, set
	// only by OperatorActionMigrate and 0 for every other kind (ADR-0162). The instance
	// record names the definition it is on now; each migration record names the one
	// before it, so a chain of migrations reads back as a chain of log-position ranges
	// — which is how the replay knows to resolve a step recorded under the old version
	// through the old version's compiled graph. Append-compatible: a record written
	// before this field decodes to 0, which is what every non-migration record means.
	FromProcessDefKey uint64
	// ErrorCode is the BPMN error code an OperatorActionThrowJobError threw, and "" for
	// every other kind (ADR-0089). It is written only when set, after FromProcessDefKey,
	// so a record of any other kind keeps the layout it always had and an older reader
	// stops where it always stopped.
	ErrorCode string
}

func (*OperatorActionValue) ValueType() ValueType { return VTOperatorAction }

func (v *OperatorActionValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ElementInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.JobKey)
	dst = append(dst, byte(v.Kind))
	dst = appendString(dst, v.Actor)
	dst = appendString(dst, v.Reason)
	dst = binary.LittleEndian.AppendUint64(dst, v.FromProcessDefKey)
	if v.ErrorCode != "" {
		dst = appendString(dst, v.ErrorCode)
	}
	return dst
}

func (v *OperatorActionValue) decode(src []byte) error {
	if len(src) < 25 {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src)
	v.ElementInstanceKey = binary.LittleEndian.Uint64(src[8:])
	v.JobKey = binary.LittleEndian.Uint64(src[16:])
	v.Kind = OperatorActionKind(src[24])
	actor, rest, err := readString(src[25:])
	if err != nil {
		return err
	}
	v.Actor = actor
	reason, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.Reason = reason
	// Appended after the two strings, so a record written before it simply ends here
	// and the field stays 0 — which is what every kind but a migration means by it.
	v.FromProcessDefKey = 0
	v.ErrorCode = ""
	if len(rest) >= 8 {
		v.FromProcessDefKey = binary.LittleEndian.Uint64(rest)
		// The code follows only on a thrown error's record; any other ends here.
		if rest = rest[8:]; len(rest) > 0 {
			code, _, err := readString(rest)
			if err != nil {
				return err
			}
			v.ErrorCode = code
		}
	}
	return nil
}

// MaxMigrationMappings bounds the element mapping a single migration event may carry.
// The mapping covers the element indices an instance's *live* records reference — a
// handful for an ordinary instance, more for a wide multi-instance activity — never the
// size of either graph, so this is far above anything real and exists to keep a
// corrupt or hostile record from asking the decoder for an unbounded allocation.
const MaxMigrationMappings = 4096

// ElementMapping is one element index in the source definition's compiled graph and
// the index that means the same element in the target's. Indices, never ids: element
// ids are interned at compile time and never written to the log as text (invariant I5),
// so the API resolves an operator's element-id overrides into indices before the
// command is ever submitted.
type ElementMapping struct {
	From int32
	To   int32
}

// ProcessMigrationValue rebinds a running instance from one deployed version of its
// process to another (ADR-0162). It carries the two definition keys and the fully
// materialized element mapping — every index the instance's live records reference —
// because applyToState must reproduce the rebinding from the event alone.
//
// That is the whole design constraint. A fold that *derived* the mapping from the two
// compiled processes would depend on the matching algorithm's code, so an algorithm
// improved in a later release would replay an old log into a different state, and two
// builds of Atlas could disagree about where a token is (invariants I4/I6). The
// matching runs once, at command time, where it can also be refused.
//
// Element instance keys are *not* in the mapping and never change: a migration rewrites
// bindings, it does not terminate and recreate, which is what lets variables, data
// objects, jobs and the whole scope tree ride through untouched — they are keyed by
// element instance key, not by element index.
type ProcessMigrationValue struct {
	ProcessInstanceKey uint64
	FromProcessDefKey  uint64
	ToProcessDefKey    uint64
	// Mapping is ordered by From and carries no duplicate From, so a fold can binary
	// search it and a reader can compare two migrations without normalizing first.
	// NewProcessMigration establishes both.
	Mapping []ElementMapping
}

// NewProcessMigration builds a migration value from a from→to index map, ordering the
// mapping by source index so the encoding of a given migration is byte-identical
// whatever order the caller discovered it in. A map has no order, and an event whose
// bytes depend on Go's map iteration is an event whose log is not reproducible.
func NewProcessMigration(piKey, fromDefKey, toDefKey uint64, mapping map[int32]int32) ProcessMigrationValue {
	v := ProcessMigrationValue{
		ProcessInstanceKey: piKey,
		FromProcessDefKey:  fromDefKey,
		ToProcessDefKey:    toDefKey,
		Mapping:            make([]ElementMapping, 0, len(mapping)),
	}
	for from, to := range mapping {
		v.Mapping = append(v.Mapping, ElementMapping{From: from, To: to})
	}
	sort.Slice(v.Mapping, func(i, j int) bool { return v.Mapping[i].From < v.Mapping[j].From })
	return v
}

// Target returns the index the given source element index maps to, and whether the
// mapping covers it. An uncovered index is not an error here — the fold leaves such a
// record alone — because validation at command time is what guarantees no *live* record
// carries one (ADR-0162).
func (v *ProcessMigrationValue) Target(from int32) (int32, bool) {
	i := sort.Search(len(v.Mapping), func(i int) bool { return v.Mapping[i].From >= from })
	if i < len(v.Mapping) && v.Mapping[i].From == from {
		return v.Mapping[i].To, true
	}
	return 0, false
}

func (*ProcessMigrationValue) ValueType() ValueType { return VTProcessMigration }

func (v *ProcessMigrationValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.FromProcessDefKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ToProcessDefKey)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(v.Mapping)))
	for _, m := range v.Mapping {
		dst = binary.LittleEndian.AppendUint32(dst, uint32(m.From))
		dst = binary.LittleEndian.AppendUint32(dst, uint32(m.To))
	}
	return dst
}

func (v *ProcessMigrationValue) decode(src []byte) error {
	if len(src) < 28 {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src)
	v.FromProcessDefKey = binary.LittleEndian.Uint64(src[8:])
	v.ToProcessDefKey = binary.LittleEndian.Uint64(src[16:])
	n := binary.LittleEndian.Uint32(src[24:])
	if n > MaxMigrationMappings {
		return ErrShortBuffer // a count no real migration produces: refuse to size an allocation from it
	}
	rest := src[28:]
	if uint32(len(rest)) < n*8 {
		return ErrShortBuffer
	}
	v.Mapping = make([]ElementMapping, n)
	for i := range v.Mapping {
		v.Mapping[i].From = int32(binary.LittleEndian.Uint32(rest[i*8:]))
		v.Mapping[i].To = int32(binary.LittleEndian.Uint32(rest[i*8+4:]))
	}
	return nil
}

// VariableIndexValue is one variable's membership in the value index, changed after
// the fact. It carries no value, deliberately: the variable holds that, and the point
// of this record is that the value did not change — only whether the index answers for
// it (ADR-0244).
//
// It exists because membership is stamped by the version that wrote the value (I6),
// while an instance can be moved to another version under an operator's hand. A
// migration onto a version that declares more names, or fewer, would otherwise leave
// the instance missing from the index its new version's search reads, or listed in it
// under a version that never promised to be searchable by that name. The comparison is
// made at command time against the compiled process, and one of these is emitted per
// variable whose membership differs — so the fold, which cannot ask a compiled process
// anything, is handed the answer.
type VariableIndexValue struct {
	ProcessInstanceKey uint64 // the root scope the variable lives in: only that scope is indexed
	Name               string
	Indexed            bool
}

func (*VariableIndexValue) ValueType() ValueType { return VTVariableIndex }

func (v *VariableIndexValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = appendString(dst, v.Name)
	if v.Indexed {
		return append(dst, 1)
	}
	return append(dst, 0)
}

func (v *VariableIndexValue) decode(src []byte) error {
	if len(src) < 8 {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src)
	name, rest, err := readString(src[8:])
	if err != nil {
		return err
	}
	v.Name = name
	if len(rest) < 1 {
		return ErrShortBuffer
	}
	v.Indexed = rest[0] != 0
	return nil
}

// MessageSubscriptionValue is an open subscription: an element instance (a
// message intermediate catch event) waiting for a named message whose
// correlation key matches. Like a variable it carries genuine runtime data (the
// message name and the evaluated correlation key), so its encoding is
// length-prefixed rather than fixed-size. The (MessageName, CorrelationKey) pair
// is the match key a publish scans for; see ADR-0020.
type MessageSubscriptionValue struct {
	ProcessInstanceKey uint64
	ElementInstanceKey uint64
	MessageName        string
	CorrelationKey     string // FEEL correlation key, evaluated at subscribe time
	// ProcessDefKey and ElementId identify the waiting catch event on its diagram.
	// They are carried so that when the subscription correlates, the retained
	// message-flow history record can name the receiving element without a lookup
	// (ADR-0038); they are set at subscribe time from the element instance.
	ProcessDefKey uint64
	ElementId     int32
}

func (*MessageSubscriptionValue) ValueType() ValueType { return VTMessageSubscription }

func (v *MessageSubscriptionValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ElementInstanceKey)
	dst = appendString(dst, v.MessageName)
	dst = appendString(dst, v.CorrelationKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessDefKey)
	return binary.LittleEndian.AppendUint32(dst, uint32(v.ElementId))
}

func (v *MessageSubscriptionValue) decode(src []byte) error {
	if len(src) < 16 {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src[0:])
	v.ElementInstanceKey = binary.LittleEndian.Uint64(src[8:])
	rest := src[16:]
	name, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.MessageName = name
	key, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.CorrelationKey = key
	if len(rest) < 12 {
		return ErrShortBuffer
	}
	v.ProcessDefKey = binary.LittleEndian.Uint64(rest[0:])
	v.ElementId = int32(binary.LittleEndian.Uint32(rest[8:]))
	return nil
}

// SignalSubscriptionValue is an open subscription to a broadcast signal: an
// element instance (a signal intermediate catch event, later a signal boundary
// or event subprocess) waiting for a named signal. It is the
// MessageSubscriptionValue shape (ADR-0020) minus the correlation key — a signal
// matches by name alone and fans out 1:n, so there is nothing to correlate on
// (ADR-0088). The SignalName is the sole match key a broadcast scans for.
type SignalSubscriptionValue struct {
	ProcessInstanceKey uint64
	ElementInstanceKey uint64
	SignalName         string
	// ProcessDefKey and ElementId identify the waiting catch on its diagram; set at
	// subscribe time from the element instance and carried so the record locates its
	// own state index entry (invariant I4), mirroring MessageSubscriptionValue.
	ProcessDefKey uint64
	ElementId     int32
	// SenderProcessInstanceKey is the instance whose throw a correlation delivered,
	// set on SubscriptionCorrelated and on IntentSignalStarted (ADR-0472 §2).
	// Stale marks a correlation that only cleared a subscription whose element no
	// longer waited: no delivery, so no row in the event log. Both are appended
	// fields: a record written before them ends after ElementId and decodes them as
	// zero, and a version before them stops reading where they begin.
	SenderProcessInstanceKey uint64
	Stale                    bool
}

func (*SignalSubscriptionValue) ValueType() ValueType { return VTSignal }

func (v *SignalSubscriptionValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ElementInstanceKey)
	dst = appendString(dst, v.SignalName)
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessDefKey)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.ElementId))
	dst = binary.LittleEndian.AppendUint64(dst, v.SenderProcessInstanceKey)
	if v.Stale {
		return append(dst, 1)
	}
	return append(dst, 0)
}

func (v *SignalSubscriptionValue) decode(src []byte) error {
	if len(src) < 16 {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src[0:])
	v.ElementInstanceKey = binary.LittleEndian.Uint64(src[8:])
	rest := src[16:]
	name, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.SignalName = name
	if len(rest) < 12 {
		return ErrShortBuffer
	}
	v.ProcessDefKey = binary.LittleEndian.Uint64(rest[0:])
	v.ElementId = int32(binary.LittleEndian.Uint32(rest[8:]))
	// The sender and the stale mark are appended fields (above).
	if rest = rest[12:]; len(rest) >= 9 {
		v.SenderProcessInstanceKey = binary.LittleEndian.Uint64(rest[0:])
		v.Stale = rest[8] != 0
	}
	return nil
}

// MessageFlowValue is one delivered message flow, retained as history so the
// collaboration replay can show which message crossed to which receiving element
// and when (ADR-0038). It is produced when a message correlates a catch event or
// instantiates a message-start process. The receiving element identifies the
// message-flow edge on the diagram; the sender/receiver instance keys tie the two
// pools' instances together. ReceiverProcessInstanceKey is 0 when the message
// created the receiver via a message start event (no instance existed yet).
type MessageFlowValue struct {
	SenderProcessInstanceKey   uint64
	ReceiverProcessInstanceKey uint64
	ReceiverProcessDefKey      uint64
	ReceiverElementId          int32 // INDEX into the receiver definition's graph
	MessageName                string
	CorrelationKey             string
}

func (*MessageFlowValue) ValueType() ValueType { return VTMessageFlow }

// InboundDeliveryValue advances an external event source's inbound high-water mark
// (ADR-0075). SourceID is an opaque per-source identifier (e.g. a clio worker +
// watched subject) the engine never interprets; SourceSeq is that source's
// monotonic sequence up to which delivery has been applied. Folding these into a
// per-source high-water mark lets a replayed at-least-once publish be skipped.
type InboundDeliveryValue struct {
	SourceID  string
	SourceSeq uint64
}

func (*InboundDeliveryValue) ValueType() ValueType { return VTInboundDelivery }

func (v *InboundDeliveryValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.SourceSeq)
	return appendString(dst, v.SourceID)
}

func (v *InboundDeliveryValue) decode(src []byte) error {
	if len(src) < 8 {
		return ErrShortBuffer
	}
	v.SourceSeq = binary.LittleEndian.Uint64(src[0:])
	id, _, err := readString(src[8:])
	if err != nil {
		return err
	}
	v.SourceID = id
	return nil
}

func (v *MessageFlowValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.SenderProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ReceiverProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ReceiverProcessDefKey)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.ReceiverElementId))
	dst = appendString(dst, v.MessageName)
	return appendString(dst, v.CorrelationKey)
}

func (v *MessageFlowValue) decode(src []byte) error {
	if len(src) < 28 {
		return ErrShortBuffer
	}
	v.SenderProcessInstanceKey = binary.LittleEndian.Uint64(src[0:])
	v.ReceiverProcessInstanceKey = binary.LittleEndian.Uint64(src[8:])
	v.ReceiverProcessDefKey = binary.LittleEndian.Uint64(src[16:])
	v.ReceiverElementId = int32(binary.LittleEndian.Uint32(src[24:]))
	rest := src[28:]
	name, rest, err := readString(rest)
	if err != nil {
		return err
	}
	v.MessageName = name
	key, _, err := readString(rest)
	if err != nil {
		return err
	}
	v.CorrelationKey = key
	return nil
}

// appendString writes a uint32 length prefix followed by the bytes of s.
func appendString(dst []byte, s string) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

// readString reads a length-prefixed string from the front of src, returning the
// string and the remaining bytes.
func readString(src []byte) (string, []byte, error) {
	if len(src) < 4 {
		return "", nil, ErrShortBuffer
	}
	n := binary.LittleEndian.Uint32(src)
	src = src[4:]
	if uint32(len(src)) < n {
		return "", nil, ErrShortBuffer
	}
	return string(src[:n]), src[n:], nil
}

// IncidentValue is a durable fault attached to the element instance where progress
// stalled — today, a job whose retries were exhausted (ADR-0061). It is keyed by
// ElementInstanceKey (one activity holds at most one job, so at most one incident)
// and points at the job, so resolving the incident can re-activate it. Message is
// the worker-reported failure reason; it is genuine runtime data, so the value is
// length-prefixed rather than fixed-size.
type IncidentValue struct {
	ProcessInstanceKey uint64
	ElementInstanceKey uint64
	JobKey             uint64
	ElementId          int32 // the compiled-graph element the token is stuck on (maps to a BPMN element id for the operator)
	RaisedAt           int64 // unix nanoseconds the incident was raised; read at command time and frozen into the event (I6)
	Message            string
	// Reason says what raised the incident, where the message says it in words. It
	// exists because resolving one is not one act: an incident the element never got
	// to run past needs its behavior run, where a failed job needs the job re-created.
	// The engine used to infer that from the element's node type, which works only as
	// long as each node type has one way of getting stuck.
	//
	// Zero is IncidentUnclassified and means exactly that — nothing was recorded —
	// which is what every incident written before this field existed decodes as, and
	// what the sources still resolved by node type write today.
	Reason IncidentReason
}

// IncidentReason classifies why an incident was raised, for the resolve path and for
// an operator reading a list of them.
type IncidentReason uint8

const (
	// IncidentUnclassified is "not recorded": an older record, or a source whose
	// resolution the element's node type still decides.
	IncidentUnclassified IncidentReason = 0
	// IncidentOverBudget marks an element that was activated but never ran, because
	// its token had used up the execution budget for this run
	// (ADR-0272). Resolving it runs the behavior that never ran.
	IncidentOverBudget IncidentReason = 1
	// IncidentTooManyIterations marks a multi-instance activity that asked for more
	// iterations than the instance budget allows (ADR-0276). Like
	// IncidentOverBudget it names an element that never ran, so resolving it runs the
	// behavior — which re-evaluates the count, and parks again if it is still too
	// large.
	IncidentTooManyIterations IncidentReason = 2
	// IncidentVariableTooLarge marks an element whose write was refused because the
	// value was past the budget for a variable, or for a multi-instance activity's
	// output collection (ADR-0294). Unlike the two above it
	// names an element that *did* run: the work happened and its result is the thing
	// that will not fit. Resolving it does not write the value again: nothing re-runs
	// the element's write, so the incident goes and the element stays where it stopped
	// (#1123).
	IncidentVariableTooLarge IncidentReason = 3
	// IncidentPersonalInTheClear marks an element whose write was refused because it
	// carried a value the process declared personal (ADR-0314) and carried it in the
	// clear. Such a value is enciphered where it enters Atlas — a form, a worker's
	// result, an operator's write — and the engine cannot do it: it holds no key, by
	// the same invariant that keeps applyToState free of side effects (I4).
	//
	// So a write that arrives readable came from a path with no edge to seal at, and
	// the honest outcome is to refuse it: writing it would put a value in the log that
	// no erasure could ever reach, while the model said the opposite. Resolving retries
	// the write, so re-delivering the value through a path that does seal lets it
	// through.
	IncidentPersonalInTheClear IncidentReason = 4
	// IncidentDataSubjectMoved marks an element whose write was refused because it
	// would have changed the instance's data subject after values were already sealed
	// under the previous one (ADR-0314).
	//
	// Allowing it would split one person's data across two keys, and then erasing
	// either of them would leave the other half readable — silently, which is the
	// failure the whole mechanism exists to prevent. Before anything is sealed the
	// change is harmless and goes through; afterwards the honest remedy is a new
	// instance with the right subject, so this does not become a retry somebody can
	// resolve their way out of.
	IncidentDataSubjectMoved IncidentReason = 5
	// IncidentPersonalOfAnotherSubject marks an element whose write was refused because it
	// carried a sealed personal value enciphered for a different data subject than the one
	// the target scope names (ADR-0314). A value only reaches a scope sealed for someone
	// else by being copied there — an output mapping handing a value out of a subprocess
	// that shadowed the subject, say. It would still open under its own subject's key, so
	// nothing would look wrong, but erasing the instance's subject would leave it readable.
	// The same reason refuses the other order: the data subject's first write into a scope
	// that already holds such a copy, which a call activity seeding its child produces.
	IncidentPersonalOfAnotherSubject IncidentReason = 6
	// IncidentUnhandledError marks a BPMN error that no handler caught (ADR-0089): a
	// worker's thrown error, an error end event, a mockup task's simulated one. The
	// element did not finish what it was doing, so resolving retries the thing that
	// threw — the job, which an uncaught worker error leaves in place with its retries
	// spent, or the throw itself — and an error still uncaught parks again on a fresh
	// incident rather than leaving the token parked behind none.
	IncidentUnhandledError IncidentReason = 7
	// IncidentAuthorizationDenied marks a job whose external action a policy refused
	// (ADR-0475 §5): the decision is recorded beside it
	// and its message names the reason and the decision. Retrying would only be refused
	// again, so the job parks here with its retries spent; resolving it re-offers the
	// job, and the next lease is decided afresh — under whatever the policies, the
	// account and the connection say by then.
	IncidentAuthorizationDenied IncidentReason = 8
	// IncidentAgentLimit marks an agent-driven container that reached a bound its model
	// states — its rounds or its token budget — before the agent said it was done
	// (ADR-0566). The container is parked, not failed: resolving the
	// incident grants the same allowance once more and asks for the next round.
	IncidentAgentLimit IncidentReason = 9
	// IncidentNoFlowTaken marks an activity that finished its work and could not decide
	// which of its outgoing sequence flows to take: none of their conditions held and it
	// has neither a default flow nor a flow without a condition, or a condition could
	// not be evaluated (ADR-0574). The activity
	// has not completed and holds its token, as a gateway in the same position does
	// (ADR-0273). Resolving decides again and does nothing else: the activity's work,
	// its output mappings and its scope are behind it and are not run a second time,
	// which is why the resume cannot be inferred from the node type.
	IncidentNoFlowTaken IncidentReason = 10
)

func (*IncidentValue) ValueType() ValueType { return VTIncident }

func (v *IncidentValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ElementInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.JobKey)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.ElementId))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(v.RaisedAt))
	// Reason rides after the message, so a record written before it existed is simply
	// one byte shorter and decodes as IncidentUnclassified.
	return append(appendString(dst, v.Message), byte(v.Reason))
}

func (v *IncidentValue) decode(src []byte) error {
	const incidentFixed = 8 + 8 + 8 + 4 + 8
	if len(src) < incidentFixed {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src[0:])
	v.ElementInstanceKey = binary.LittleEndian.Uint64(src[8:])
	v.JobKey = binary.LittleEndian.Uint64(src[16:])
	v.ElementId = int32(binary.LittleEndian.Uint32(src[24:]))
	v.RaisedAt = int64(binary.LittleEndian.Uint64(src[28:]))
	msg, rest, err := readString(src[incidentFixed:])
	if err != nil {
		return err
	}
	v.Message = msg
	v.Reason = IncidentUnclassified
	if len(rest) > 0 {
		v.Reason = IncidentReason(rest[0])
	}
	return nil
}

// CompensableValue is one completed compensable activity: an activity that bore a
// compensation boundary and finished successfully, retained so a later compensation
// throw can run its handler (ADR-0103). It is keyed under ScopeKey in completion order
// (by the event's log position), so a reverse scan yields reverse completion order.
// ElementId identifies the compensated activity (for activityRef matching); HandlerNode
// is the compensation handler to activate; Seq carries the record's key sequence back on
// the consume event so its index entry can be deleted. All fields are fixed-width.
type CompensableValue struct {
	ProcessInstanceKey uint64
	ProcessDefKey      uint64
	ScopeKey           uint64 // FlowScopeKey the compensable activity lived in
	ElementInstanceKey uint64 // the completed activity's element-instance key
	Seq                uint64 // the record's key sequence (log position), set on consume
	ElementId          int32  // the compensable activity's compiled node id
	HandlerNode        int32  // the compensation handler's compiled node id
}

const compensableSize = 8 + 8 + 8 + 8 + 8 + 4 + 4

func (*CompensableValue) ValueType() ValueType { return VTCompensable }

func (v *CompensableValue) encode(dst []byte) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ProcessDefKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ScopeKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.ElementInstanceKey)
	dst = binary.LittleEndian.AppendUint64(dst, v.Seq)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(v.ElementId))
	return binary.LittleEndian.AppendUint32(dst, uint32(v.HandlerNode))
}

func (v *CompensableValue) decode(src []byte) error {
	if len(src) < compensableSize {
		return ErrShortBuffer
	}
	v.ProcessInstanceKey = binary.LittleEndian.Uint64(src[0:])
	v.ProcessDefKey = binary.LittleEndian.Uint64(src[8:])
	v.ScopeKey = binary.LittleEndian.Uint64(src[16:])
	v.ElementInstanceKey = binary.LittleEndian.Uint64(src[24:])
	v.Seq = binary.LittleEndian.Uint64(src[32:])
	v.ElementId = int32(binary.LittleEndian.Uint32(src[40:]))
	v.HandlerNode = int32(binary.LittleEndian.Uint32(src[44:]))
	return nil
}

// newValue returns a zero payload for the value types that have one. Value
// types without a payload yet return nil; their records carry only a header.
func newValue(vt ValueType) Value {
	switch vt {
	case VTProcessInstance:
		return &ProcessInstanceValue{}
	case VTElementInstance:
		return &ElementInstanceValue{}
	case VTJob:
		return &JobValue{}
	case VTTimer:
		return &TimerValue{}
	case VTVariable:
		return &VariableValue{}
	case VTMessageSubscription:
		return &MessageSubscriptionValue{}
	case VTSignal:
		return &SignalSubscriptionValue{}
	case VTMessageFlow:
		return &MessageFlowValue{}
	case VTDataObject:
		return &DataObjectValue{}
	case VTIncident:
		return &IncidentValue{}
	case VTDecisionEvaluation:
		return &DecisionEvaluationValue{}
	case VTInboundDelivery:
		return &InboundDeliveryValue{}
	case VTVariableAudit:
		return &VariableAuditValue{}
	case VTCompensable:
		return &CompensableValue{}
	case VTOperatorAction:
		return &OperatorActionValue{}
	case VTProcessMigration:
		return &ProcessMigrationValue{}
	case VTVariableIndex:
		return &VariableIndexValue{}
	case VTEntitlement:
		return &EntitlementValue{}
	case VTEntitlementHistory:
		return &EntitlementHistoryValue{}
	case VTActionOutcome:
		return &ActionOutcomeValue{}
	case VTFeedRetention:
		return &FeedRetentionValue{}
	case VTTriggerReceipt:
		return &TriggerReceiptValue{}
	case VTMessage:
		return &MessageValue{}
	case VTDispatch:
		return &DispatchValue{}
	case VTAuthorization:
		return &AuthorizationValue{}
	case VTActionApproval:
		return &ActionApprovalValue{}
	case VTTaskAnswer:
		return &TaskAnswerValue{}
	case VTAgentRun:
		return &AgentRunValue{}
	case VTEnvironmentValue:
		return &EnvironmentValue{}
	case VTConditionalStart:
		return &ConditionalStartValue{}
	default:
		return nil
	}
}

// ToolCall is one tool an agent chose for the next round of an agent-driven ad-hoc
// subprocess (ADR-0253): the BPMN id of the contained activity to activate, and the
// arguments it supplies for that activity's declared parameters.
//
// Unlike everything else in this file it is **not a persisted record** — it has no
// ValueType and no codec. It rides on a job-completion command and on the Completion a
// worker hands back, and what becomes durable is the activation the engine derives from
// it: a replay re-activates exactly the same activities without asking the model again
// (invariant I6). It lives here rather than in engine because the job protocol carries it
// too, and job must not depend on the engine's implementation.
type ToolCall struct {
	Tool      string          // the tool activity's BPMN id, as the model was told it
	CallId    string          // the model's own id for this call, carried into the activation
	Arguments []VariableValue // written into the activated activity's own scope
}

// VariableNumberUint reads an encoded VariableValue record — the bytes the state
// store keeps under a variable key — and returns its value when it is a VarNumber
// holding a positive decimal integer that fits in a uint64. It decodes nothing
// else and allocates nothing, so a deterministic projection can read a counter
// the engine wrote (a multi-instance iteration's loopCounter, ADR-0517) from the
// apply path without materialising the record's strings (invariant I1).
//
// Anything else — a short or malformed record, another kind, a sign, a fraction,
// an exponent, a leading zero, an overflow — reports ok=false. The caller then
// records "not known" rather than a guessed number (invariant I6).
func VariableNumberUint(raw []byte) (uint64, bool) {
	if len(raw) < 8+4 {
		return 0, false
	}
	rest := raw[8:]
	nameLen := binary.LittleEndian.Uint32(rest)
	rest = rest[4:]
	if uint64(len(rest)) < uint64(nameLen)+2 {
		return 0, false
	}
	rest = rest[nameLen:]
	if VarKind(rest[0]) != VarNumber {
		return 0, false
	}
	rest = rest[2:]
	if len(rest) < 4 {
		return 0, false
	}
	textLen := binary.LittleEndian.Uint32(rest)
	rest = rest[4:]
	if textLen == 0 || textLen > 20 || uint64(len(rest)) < uint64(textLen) {
		return 0, false
	}
	text := rest[:textLen]
	if text[0] == '0' {
		return 0, false
	}
	var n uint64
	for _, c := range text {
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if n > (^uint64(0)-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}
