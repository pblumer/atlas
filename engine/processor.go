// Package engine is the heart of Atlas: a single-writer processor that folds
// commands into durable events and applies them to state.
//
// One partition is driven by one goroutine (invariant I3), so there are no locks
// on process state. Each batch follows the fixed order append → one fsync →
// commit state → side effects (invariants I2, ADR-0005). State changes from a
// record happen in exactly one place, applyToState, used identically live and on
// recovery (invariant I4), which is what makes crash recovery a simple replay.
//
// The processor path is allocation-free per command and per event (invariant
// I1): payloads flow by value (see inflightValue), and the batch buffers, queue,
// side-effect list, and encode buffer are reused across batches. State reads
// (which decode from the store) and the per-batch state transaction are the
// remaining allocation sources, tracked separately.
package engine

import (
	"sync/atomic"
	"time"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/expr"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/wal"
)

// stateTx aliases the state transaction type for brevity in the engine.
type stateTx = state.Tx

// Processor owns one partition's command processing.
type Processor struct {
	partition uint16
	log       *wal.Log
	store     *state.Store
	clock     Clock
	keygen    *keyGen

	// metrics observes each batch (ADR-0142). Nil — the default — means the loop reports
	// nothing and never even reads the clock, so an uninstrumented processor pays nothing.
	metrics Metrics
	// recovery records what the last Recover/RecoverFrom did, for LastRecovery
	// (ADR-0142). Written during recovery, read afterwards.
	recovery RecoveryStats

	processes map[uint64]*compiler.CompiledProcess
	handlers  map[uint16]func(*ProcessingContext)
	behaviors [compiler.NumBpmnTypes]bpmnBehavior

	// messageStarts indexes message start events by message name → the definitions
	// a correlating message instantiates (ADR-0035), each with the element the
	// message flows into so the collaboration replay can name the receiving edge
	// (ADR-0038). It is derived from the compiled definitions, rebuilt by Deploy on
	// every start (the deploy store re-registers definitions on recovery), so it
	// needs no durable state of its own — the instances it creates go through the
	// normal event path and recover from the log.
	messageStarts map[string][]messageStartRef

	// signalStarts indexes signal start events by signal name → the definition keys a
	// broadcast signal instantiates (ADR-0088), mirroring messageStarts. A signal has
	// no correlation key, so this needs only the definition key (no per-name flow or
	// singleton state). Like messageStarts it is derived from the compiled definitions,
	// rebuilt by Deploy on every start, so it needs no durable state of its own — the
	// instances it creates go through the normal event path and recover from the log.
	signalStarts map[string][]signalStartRef

	// latestProcess indexes bpmn process id → the newest deployed definition key, so
	// a call activity with `latest` binding resolves the process to start as a child
	// (ADR-0076). Like messageStarts it is derived from the compiled definitions and
	// rebuilt by Deploy on every start; deployments reload oldest-first on recovery,
	// so the last write wins deterministically (the ADR-0063 binding argument, I6).
	latestProcess map[string]uint64

	// callOverrides redirects, pins, or disables a call activity's target resolution
	// per server, keyed by called bpmn process id (ADR-0105). Unlike latestProcess it
	// is NOT derived from deployments — it is operator config the server layer loads
	// from a sidecar at startup and pushes here via SetCallTargetOverride, owned by
	// this run-loop goroutine (I3). It affects only LIVE resolution: a child's chosen
	// def key is frozen into its create event (ADR-0076), so replay is unaffected and
	// this map need not live in the log (I6).
	callOverrides map[string]CallTargetOverride

	// inactive is the set of definition keys an operator has deactivated (ADR-0119):
	// a deactivated definition does not auto-start new instances from its timer,
	// message, or signal start events. Like callOverrides it is operator config the
	// server layer loads from a sidecar at startup and pushes here via SetProcessActive,
	// owned by this run-loop goroutine (I3). It gates only the LIVE decision to schedule
	// a create followup, never applyToState, so no Activated event is ever suppressed on
	// replay — the flag need not live in the log (I6).
	inactive map[uint64]bool

	// defApplication names the application each deployed definition is filed under on
	// this server, appConstants the constants each application holds here (ADR-0453),
	// serverConstants the ones this installation holds for every application, and
	// serverInfo and appInfo the facts the namespaces carry besides
	// (ADR-0456). A bound constant is resolved from them when an
	// instance is created. Like callOverrides they are operator config: the server layer
	// pushes them, from its deployment registry and sidecars, at startup and on every
	// change, and they are owned by this run-loop goroutine (I3). The value read is frozen
	// into the instance's VariableCreated event, so replay never consults them and they
	// need not live in the log (I6).
	//
	// appNamespace and serverNamespace cache, per definition, the namespace an instance of
	// it starts with — the JSON object of its declared members' values. Each is built the
	// first time an instance of the definition is created after the config changed, and
	// read by every creation after that, so a start allocates nothing for it (I1). Every
	// change to the config drops the entries it can affect.
	defApplication  map[uint64]string
	appConstants    map[string]map[string]ConstantValue
	appInfo         map[string]ApplicationInfo
	serverConstants map[string]ConstantValue
	serverInfo      ServerInfo
	appNamespace    map[uint64]string
	serverNamespace map[uint64]string

	jobNotifier func(jobType int32)

	queue        []Command
	queueScratch []Command // double-buffers queue so advancing it never allocates
	position     uint64    // highest log position assigned
	batchPos     int       // index in queue of the command being processed (for in-transit-token checks)
	flowIn       flowIndex // queued flow activations by the scope they enter (TokenEntering)

	// per-batch reused buffers
	tx           *stateTx
	ctx          ProcessingContext
	batchRecords []eventRecord
	followups    []Command
	sideEffects  []sideEffect
	encBuf       []byte
	// contBuf holds the encoded continuation for the batch being committed. Reused
	// across batches like encBuf, so persisting the outstanding queue costs no
	// allocation per batch (invariant I1).
	contBuf []byte
	// routeBuf holds the outgoing flows an inclusive gateway decided to take, reused
	// across decisions so an OR split allocates nothing per token (invariant I1). It
	// is valid only between a routing decision and the caller taking those flows.
	routeBuf []int32
	// arrivalBuf and joinSetBuf hold a join's waiting tokens and the subset one
	// firing consumes. Two buffers rather than one because an inclusive join re-scans
	// the node while still holding the set it is consuming (ADR-0290).
	// Reused across joins, like the buffers above.
	arrivalBuf []Arrival
	joinSetBuf []Arrival
	// joinSatBuf holds, per incoming flow of the join being decided, whether that flow
	// is satisfied (ADR-0572). Reused across decisions, like the buffers above.
	joinSatBuf []bool
	fatalErr   error

	// halted is set, once and for good, when a batch could not be made durable; see
	// ErrHalted. Atomic because it is the one piece of processor state read from
	// outside the writer's goroutine.
	halted atomic.Pointer[haltedError]

	// tokenSteps counts, per token, how many element activations it has driven in the
	// current run — the execution budget (ADR-0272). It is
	// deliberately not durable: the question it answers is "is one token occupying the
	// single writer right now", and a token that waited for a job or a timer in between
	// was never the problem. Cleared when a run starts, and reused across runs like the
	// per-batch maps beside it.
	tokenSteps map[uint64]int32
	// executionBudget is how many steps one token may take in a single run before the
	// engine stops it with an incident. Set with SetExecutionBudget.
	executionBudget int32
	// maxIterations is how many iterations one multi-instance activity may ask for
	// before the engine refuses it. Set with SetMaxIterations.
	maxIterations int
	// maxVariable and maxCollection are how large one variable's value, and a
	// multi-instance activity's assembled output collection, may be. Two numbers
	// because they bound different things — see engine/budget.go. Set with
	// SetMaxVariable and SetMaxCollection.
	maxVariable   int64
	maxCollection int64

	// condDirty collects the process instances whose variables changed this batch, so the
	// batch loop can schedule a conditional re-check for each (ADR-0137). Reused, not
	// reallocated; drained and cleared at the end of Phase 1.
	condDirty []uint64

	// joinDirty collects the process instances in which an element instance completed
	// or was terminated this batch and whose process has inclusive joins, so the batch
	// loop can schedule a join re-check for each (ADR-0551). Reused, not reallocated;
	// drained and cleared like condDirty.
	joinDirty []uint64

	// startsThisBatch remembers the (defKey, correlationKey) pairs a singleton message
	// start has already scheduled a create for in the current batch (ADR-0094). The
	// durable ActiveStartKey counter only reflects an instance once its Activated
	// followup applies (a later batch), so within one batch several messages for the
	// same key would all read zero; this set closes that same-batch window. Cleared
	// each batch (reused, not reallocated).
	startsThisBatch map[startKeyIdent]struct{}
	// terminatedThisBatch collects the process instances torn down during this
	// batch, so advanceQueue can drop the work they still had scheduled. A cancel
	// terminates what exists *now*; a command already queued for that instance would
	// otherwise run in a later batch and rebuild what the teardown just removed. The
	// map is reused across batches like startsThisBatch.
	terminatedThisBatch map[uint64]struct{}
	// closedScopesThisBatch collects the scopes that ended during this batch while a
	// token was still on its way into them over a sequence flow: a sequential ad-hoc
	// subprocess whose completion condition held as an activity with an outgoing flow
	// completed (ADR-draft-sequential-adhoc-subprocess). advanceQueue drops those
	// activations, as it drops the work of a terminated instance, so the element the
	// flow leads to does not start inside a container that has completed. Reused across
	// batches like terminatedThisBatch.
	closedScopesThisBatch map[uint64]struct{}
	// gatewayRaceTaken holds the event-based gateways (by element-instance key) one of
	// whose catches took a buffered message in this run (ADR-0370, ADR-0110). Its
	// siblings arm in later commands of the same run, before the winner completes and
	// cancels them, and must not take a message of their own: a message taken by a
	// catch the winner then cancels would be spent for nothing. Command-path only, so
	// never consulted on replay (I6); cleared when a run starts.
	gatewayRaceTaken map[uint64]struct{}
}

// startKeyIdent identifies a (definition, correlation key) pair for the per-batch
// singleton-start dedup set. Both fields are values, so it is a comparable map key
// with no allocation beyond the already-existing correlation-key string.
type startKeyIdent struct {
	defKey uint64
	key    string
}

// New creates a processor for the given partition over an open log and store.
// A nil clock defaults to the system clock.
func New(partition uint16, log *wal.Log, store *state.Store, clock Clock) *Processor {
	if clock == nil {
		clock = SystemClock{}
	}
	p := &Processor{
		partition:     partition,
		log:           log,
		store:         store,
		clock:         clock,
		keygen:        &keyGen{partition: partition},
		processes:     map[uint64]*compiler.CompiledProcess{},
		messageStarts: map[string][]messageStartRef{},
		signalStarts:  map[string][]signalStartRef{},
		inactive:      map[uint64]bool{},
		latestProcess: map[string]uint64{},
		callOverrides: map[string]CallTargetOverride{},

		defApplication:  map[uint64]string{},
		appConstants:    map[string]map[string]ConstantValue{},
		appInfo:         map[string]ApplicationInfo{},
		appNamespace:    map[uint64]string{},
		serverNamespace: map[uint64]string{},
	}
	p.registerHandlers()
	p.registerBehaviors()
	return p
}

// Deploy registers an immutable compiled definition so instances can run it, and
// indexes any message start events so a correlating message instantiates it
// (ADR-0035).
// Partition reports which partition this processor drives. It is read-only and
// fixed for the processor's life, so it is safe to call from any goroutine — the
// API's node descriptor (ADR-0189 §6) reads it while serving a request, off the
// run loop.
func (p *Processor) Partition() uint16 { return p.partition }

func (p *Processor) Deploy(cp *compiler.CompiledProcess) {
	p.processes[cp.Key] = cp
	// Newest definition per process id wins; deployments reload oldest-first on
	// recovery, so this is deterministic (ADR-0076).
	p.latestProcess[cp.ProcessId()] = cp.Key
	// A redeployment supersedes older versions of the same process id: only the
	// latest version may start on a message or signal. Without this, every deployed
	// version's start subscription stays live, so one incoming event instantiates the
	// process once per version — the reported "one request, N welcome e-mails" fan-out
	// when a model is iterated in the modeler. Timer starts already retire a prior
	// version's armed timers on re-arm (see handleTimerStartArm); message and signal
	// starts must match (ADR-0035/0076/0088).
	p.supersedeStarts(cp.Key)
	for _, ms := range cp.MessageStartEvents() {
		p.messageStarts[ms.MessageName] = append(p.messageStarts[ms.MessageName],
			messageStartRef{defKey: cp.Key, elementId: ms.ElementId, correlationKey: ms.CorrelationKey, singletonStart: ms.SingletonStart, parallel: ms.Parallel})
	}
	// Index signal start events too, so a broadcast signal instantiates them (ADR-0088).
	for _, ss := range cp.SignalStartEvents() {
		p.signalStarts[ss.SignalName] = append(p.signalStarts[ss.SignalName],
			signalStartRef{defKey: cp.Key, elementId: ss.ElementId})
	}
}

// CallTargetOverride redirects, pins, or disables a call activity's target on this
// server (ADR-0105). Exactly one shape is meaningful per record; the resolution
// precedence (see ProcessingContext.resolveCallTarget) is Disabled, then
// PinnedDefKey, then RedirectProcessId, else the default `latest` resolution. It is
// operator config, not derived from deployments and not event-sourced — it changes
// only future resolutions; a child already created carries its frozen def key, so
// replay is unaffected (I6).
type CallTargetOverride struct {
	// Disabled parks the call (as an undeployed callee does) instead of resolving.
	Disabled bool
	// PinnedDefKey resolves to exactly this definition key (0 = not pinned). The
	// server layer picks the key from an operator-named version; the engine is
	// version-agnostic and simply uses it, parking if it is no longer deployed.
	PinnedDefKey uint64
	// RedirectProcessId resolves the newest deployment of this process id instead of
	// the called one ("" = no redirect). A redirect uses the default `latest`
	// resolution for its target (no chaining), so overrides cannot form a cycle.
	RedirectProcessId string
}

// SetCallTargetOverride installs (or replaces) the per-server override for a called
// process id. Must be called on the run-loop goroutine (the map's single owner):
// the server layer calls it at startup and on an admin change (ADR-0105).
func (p *Processor) SetCallTargetOverride(calledProcessId string, ov CallTargetOverride) {
	p.callOverrides[calledProcessId] = ov
}

// ClearCallTargetOverride removes a called process id's override, restoring the
// default `latest` resolution. Idempotent. Run-loop goroutine only.
func (p *Processor) ClearCallTargetOverride(calledProcessId string) {
	delete(p.callOverrides, calledProcessId)
}

// SetProcessActive marks a deployed definition active or inactive (ADR-0119). An
// inactive definition does not auto-start new instances when its timer, message, or
// signal start events fire; existing instances run to completion, and an explicit
// operator/API start is unaffected. The server layer loads the flag from the
// deployment sidecar at startup and calls this on an operator toggle. Like
// SetCallTargetOverride it is operator config, not event-sourced: it changes only the
// live decision to schedule a create, so replay is unaffected (I6). Run-loop goroutine
// only (the map's single owner).
func (p *Processor) SetProcessActive(defKey uint64, active bool) {
	if active {
		delete(p.inactive, defKey)
		return
	}
	p.inactive[defKey] = true
}

// ProcessActive reports whether a definition may auto-start new instances — the
// inverse of the ADR-0119 deactivation flag. A key that was never deactivated (the
// default) is active. Run-loop goroutine only.
func (p *Processor) ProcessActive(defKey uint64) bool {
	return !p.inactive[defKey]
}

// Undeploy removes a definition so no new instances of it can be created,
// dropping its message-start index entries too. It is the caller's
// responsibility not to undeploy a definition with running instances (they
// resolve their definition by key on every batch).
func (p *Processor) Undeploy(defKey uint64) {
	if cp := p.processes[defKey]; cp != nil {
		for _, ms := range cp.MessageStartEvents() {
			p.messageStarts[ms.MessageName] = removeStartRef(p.messageStarts[ms.MessageName], defKey)
		}
		for _, ss := range cp.SignalStartEvents() {
			p.signalStarts[ss.SignalName] = removeSignalStart(p.signalStarts[ss.SignalName], defKey)
		}
	}
	delete(p.processes, defKey)
	// Drop any deactivation for this key. The parenthetical this used to carry —
	// "there is none today, keys are monotonic" — was an assumption rather than a
	// fact: the counter was rebuilt from the surviving records, so deleting the
	// highest-keyed definition and restarting handed its key straight back. It is a
	// fact now, because the key space has a durable floor
	// (ADR-0339). This line stays
	// anyway: it costs nothing and it is the right thing to do to a key that is
	// going away.
	delete(p.inactive, defKey)
	delete(p.defApplication, defKey)
	delete(p.appNamespace, defKey)
	delete(p.serverNamespace, defKey)
}

// ConstantValue is the value of one constant the installation holds — for an application
// or for every application — in the canonical form a variable is stored in (ADR-0453,
// ADR-0456). The server layer parses it when it is saved, so the
// engine seeds it without parsing (I5).
type ConstantValue struct {
	Kind model.VarKind
	Bool bool
	Text string
}

// ServerInfo is what the server namespace says about the installation an instance starts
// on: its node identity (ADR-0189 §6). Empty fields are facts not set here.
type ServerInfo struct {
	ID          string
	Name        string
	Environment string
}

// ApplicationInfo is what the application namespace says about the application a
// definition is filed under, besides its constants.
type ApplicationInfo struct {
	Key  string // the portable application key (ADR-0134), the same on every installation
	Name string
}

// SetDefinitionApplication records which application a deployed definition is filed
// under on this server; "" means none. Run-loop goroutine only: the server layer calls it
// at startup, on deploy, and when a definition moves between applications.
func (p *Processor) SetDefinitionApplication(defKey uint64, applicationID string) {
	delete(p.appNamespace, defKey)
	if applicationID == "" {
		delete(p.defApplication, defKey)
		return
	}
	p.defApplication[defKey] = applicationID
}

// HasApplicationConstant reports whether the application a definition is filed under
// holds name on this server — what an instance created now would be seeded with. Run-loop
// goroutine only; the server layer asks it before it lets a person start a definition
// whose bound constant has no fallback.
func (p *Processor) HasApplicationConstant(defKey uint64, name string) bool {
	app, ok := p.defApplication[defKey]
	if !ok {
		return false
	}
	_, ok = p.appConstants[app][name]
	return ok
}

// HasServerConstant reports whether this installation holds the server constant name.
// Run-loop goroutine only, for the same refusal.
func (p *Processor) HasServerConstant(name string) bool {
	_, ok := p.serverConstants[name]
	return ok
}

// SetApplicationConstants replaces the constants an application holds on this server; nil
// or empty removes them. The map is the processor's from here on — the caller must not
// modify it. Run-loop goroutine only: the server layer calls it at startup, when the
// constants are saved, and when the application is deleted. Every cached application
// namespace is dropped: the change is an operator's, rare, and the next start of each
// definition rebuilds its own.
func (p *Processor) SetApplicationConstants(applicationID string, constants map[string]ConstantValue) {
	clear(p.appNamespace)
	if len(constants) == 0 {
		delete(p.appConstants, applicationID)
		return
	}
	p.appConstants[applicationID] = constants
}

// SetApplicationInfo records what the application namespace says about an application;
// the zero value removes it. Run-loop goroutine only: at startup, and when an application
// is created, renamed or deleted.
func (p *Processor) SetApplicationInfo(applicationID string, info ApplicationInfo) {
	clear(p.appNamespace)
	if info == (ApplicationInfo{}) {
		delete(p.appInfo, applicationID)
		return
	}
	p.appInfo[applicationID] = info
}

// SetServerConstants replaces the constants this installation holds for every
// application; nil or empty removes them. Ownership and goroutine as for
// SetApplicationConstants.
func (p *Processor) SetServerConstants(constants map[string]ConstantValue) {
	clear(p.serverNamespace)
	p.serverConstants = constants
}

// SetServerInfo records the node identity the server namespace reports. Run-loop
// goroutine only: at startup and when an operator names the node.
func (p *Processor) SetServerInfo(info ServerInfo) {
	clear(p.serverNamespace)
	p.serverInfo = info
}

// messageStartRef points a starting message at the definition it instantiates
// and the message-start element it flows into (for the collaboration replay).
// correlationKey is the event's compiled correlation-key expression, evaluated
// over the starting message's payload so the created instance records the key it
// began with (ADR-0020); nil when the event declares none.
type messageStartRef struct {
	defKey         uint64
	elementId      int32
	correlationKey *expr.Compiled
	// singletonStart gates instantiation on there being no live instance of defKey
	// already started with the same correlation key (ADR-0094); false = ADR-0035's
	// start-per-message default.
	singletonStart bool
	// parallel marks an event behind a Parallel starting gateway: one conversation,
	// told apart by the correlation key, has one instance, created in the batch of the
	// message that opens it and waiting for the gateway's other messages
	// (ADR-0577).
	parallel bool
}

// signalStartRef is a deployed signal start event: which definition to instantiate and
// which element the broadcast fires. The element travels with the key for the same
// reason a message start's does — the instance is seeded at the trigger that fired, not
// at every entry point the process has (ADR-0226).
type signalStartRef struct {
	defKey    uint64
	elementId int32
}

// supersedeStarts drops every message- and signal-start index entry that points at
// an older version of newKey's process id, so redeploying a process leaves only its
// latest version able to start on an incoming message or signal. newKey must already
// be in p.processes. Entries for a *different* process id that happens to share a
// message or signal name are kept — only same-process-id older versions are retired —
// so two distinct processes started by the same event both keep starting. Rebuilding
// the index by replaying deploys oldest-first therefore converges on the latest
// version deterministically (ADR-0076), matching how a re-armed timer start retires a
// prior version's timers (handleTimerStartArm).
func (p *Processor) supersedeStarts(newKey uint64) {
	cp := p.processes[newKey]
	if cp == nil {
		return
	}
	pid := cp.ProcessId()
	// olderVersion reports whether defKey is a different, same-process-id definition
	// than the one being deployed — i.e. a version this deploy supersedes.
	olderVersion := func(defKey uint64) bool {
		if defKey == newKey {
			return false
		}
		other := p.processes[defKey]
		return other != nil && other.ProcessId() == pid
	}
	for name, refs := range p.messageStarts {
		kept := refs[:0:0]
		for _, r := range refs {
			if !olderVersion(r.defKey) {
				kept = append(kept, r)
			}
		}
		if len(kept) == 0 {
			delete(p.messageStarts, name)
		} else {
			p.messageStarts[name] = kept
		}
	}
	for name, refs := range p.signalStarts {
		kept := refs[:0:0]
		for _, r := range refs {
			if !olderVersion(r.defKey) {
				kept = append(kept, r)
			}
		}
		if len(kept) == 0 {
			delete(p.signalStarts, name)
		} else {
			p.signalStarts[name] = kept
		}
	}
}

// removeStartRef returns refs with the first entry for defKey removed. A name
// whose last message-start definition is undeployed keeps an empty slice, which
// correlates to nothing — harmless and rare, so it is not pruned from the map.
func removeStartRef(refs []messageStartRef, defKey uint64) []messageStartRef {
	for i, r := range refs {
		if r.defKey == defKey {
			return append(refs[:i], refs[i+1:]...)
		}
	}
	return refs
}

// removeSignalStart returns refs with the first entry for defKey removed — the
// signal-start counterpart of removeStartRef (ADR-0088). A name whose last
// signal-start definition is undeployed keeps an empty slice, which instantiates
// nothing; harmless and rare, so it is not pruned from the map.
func removeSignalStart(refs []signalStartRef, defKey uint64) []signalStartRef {
	for i, r := range refs {
		if r.defKey == defKey {
			return append(refs[:i], refs[i+1:]...)
		}
	}
	return refs
}

// SetJobNotifier installs the hook the service-task behavior triggers (after
// fsync) when a job of a type becomes available.
func (p *Processor) SetJobNotifier(fn func(jobType int32)) { p.jobNotifier = fn }

// ArmStartTimers enqueues arming of a freshly deployed definition's timer start
// events: the handler creates their durable timers and retires any that a prior
// version of the same process left armed, so only the latest version's schedule
// is active (ADR-0051). Call it once per *fresh* deploy (not on recovery — the
// restored TimerCreated events already hold the armed timers), then RunUntilIdle
// (or Drive) to process it. It scans the armed start timers, so callers skip it
// for a first-version process with no timer start events (nothing to arm or
// supersede); a re-version still calls it so a removed schedule is retired.
func (p *Processor) ArmStartTimers(defKey uint64) {
	p.queue = append(p.queue, Command{
		Key:       defKey,
		ValueType: model.VTTimer,
		Intent:    model.IntentTimerStartArm,
	})
}

// CreateInstance enqueues creation of a new instance of the given definition,
// optionally seeded with initial variables. Call RunUntilIdle to process it.
func (p *Processor) CreateInstance(defKey uint64, startVars ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		ValueType: model.VTProcessInstance,
		Intent:    model.IntentActivating,
		Value:     inflightValue{process: model.ProcessInstanceValue{ProcessDefKey: defKey}},
		StartVars: startVars,
	})
}

// CreateInstanceReporting is [Processor.CreateInstance] for a caller that needs
// the new instance's key: it is written to *created when the command is processed,
// and left untouched when no instance was created. Read it only after RunUntilIdle
// returned without error.
func (p *Processor) CreateInstanceReporting(defKey uint64, created *uint64, startVars ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		ValueType: model.VTProcessInstance,
		Intent:    model.IntentActivating,
		Value:     inflightValue{process: model.ProcessInstanceValue{ProcessDefKey: defKey}},
		StartVars: startVars,
		Created:   created,
	})
}

// CreateInstanceWithPass is [Processor.CreateInstanceReporting] for the public start of a
// process that holds a public wizard (ADR-0449). passHash is the SHA-256, hex, of the
// pass the start hands its visitor. It rides on the creation command's own instance
// value, which the activation event copies whole, so the hash is durable in the same
// fsync as the instance and read back on replay rather than recomputed (I2, I6), and
// applyToState stores it with the rest of the record unchanged (I4).
func (p *Processor) CreateInstanceWithPass(defKey uint64, created *uint64, passHash string, startVars ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		ValueType: model.VTProcessInstance,
		Intent:    model.IntentActivating,
		Value:     inflightValue{process: model.ProcessInstanceValue{ProcessDefKey: defKey, PublicPassHash: passHash}},
		StartVars: startVars,
		Created:   created,
	})
}

// CreateInstanceStartedBy is [Processor.CreateInstanceReporting] for a start an
// authenticated principal asked for: startedBy, their stable principal id, rides on the
// creation command's instance value, which the activation event copies whole, so who
// initiated the instance is durable in the same fsync as the instance and read back on
// replay (I2, I6) — the trusted "initiated by" of
// ADR-0475 §3.
func (p *Processor) CreateInstanceStartedBy(defKey uint64, created *uint64, startedBy string, startVars ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		ValueType: model.VTProcessInstance,
		Intent:    model.IntentActivating,
		Value:     inflightValue{process: model.ProcessInstanceValue{ProcessDefKey: defKey, StartedBy: startedBy}},
		StartVars: startVars,
		Created:   created,
	})
}

// CompleteJob enqueues completion of a job by a worker, optionally carrying the
// output variables the worker produced (e.g. a business rule task's decision
// result). The outputs are written into the job's process instance scope when the
// completion is processed, before the element completes, so a downstream gateway
// can route on them. They are frozen into VariableCreated events, so replay
// re-applies them without re-running the worker (invariant I6).
func (p *Processor) CompleteJob(jobKey uint64, outputs ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		Key:       jobKey,
		ValueType: model.VTJob,
		Intent:    model.IntentJobCompleted,
		StartVars: outputs,
	})
}

// CompleteUserTask completes a user task's job as a person's answer (ADR-0554): exactly
// as CompleteJob does, and additionally freezes who answered and through which form
// revision into a TaskAnswered event, which the person's list of completed tasks is
// folded from. completer is the principal id; an empty one completes like CompleteJob,
// because there is nobody to list the task for. Use it for every completion a person
// submits through a form; a worker uses CompleteJob and an operator CompleteJobManually.
func (p *Processor) CompleteUserTask(jobKey uint64, completer, formRevision string, outputs ...model.VariableValue) {
	cmd := Command{
		Key:       jobKey,
		ValueType: model.VTJob,
		Intent:    model.IntentJobCompleted,
		StartVars: outputs,
	}
	if completer != "" {
		cmd.Answer = &model.TaskAnswerValue{Completer: completer, FormRevision: formRevision}
	}
	p.queue = append(p.queue, cmd)
}

// CompleteJobManually completes a job the way a worker would, but on an operator's
// say-so rather than because the work was reported (ADR-0159): the job is completed
// exactly as CompleteJob does, and the intervention is additionally frozen into an
// append-only audit event carrying who forced it and why. actor is the acting
// principal's username ("" when auth is off); reason is their justification. Use this,
// never CompleteJob, for anything a person triggers, so a forced step is never
// indistinguishable from one the engine drove.
func (p *Processor) CompleteJobManually(jobKey uint64, actor, reason string, outputs ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		Key:       jobKey,
		ValueType: model.VTJob,
		Intent:    model.IntentJobCompleted,
		StartVars: outputs,
		Actor:     actor,
		Reason:    reason,
		Manual:    true,
	})
}

// CompleteJobWithDecision completes a business rule task's job like CompleteJob,
// additionally carrying the DMN decision evaluation the worker produced (ADR-0066):
// its inputs, outputs, and trace, frozen into a history event when the completion
// is folded so an operator can later inspect how the decision was made. decision
// may be nil, in which case this behaves exactly like CompleteJob.
func (p *Processor) CompleteJobWithDecision(jobKey uint64, decision *model.DecisionEvaluationValue, outputs ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		Key:       jobKey,
		ValueType: model.VTJob,
		Intent:    model.IntentJobCompleted,
		StartVars: outputs,
		Decision:  decision,
	})
}

// CompleteJobWithAgentRun completes a job that was a call to a language model — an
// agent-driven container's round or an ai task — and carries the worker's account of
// that call (ADR-0566). toolCalls are a round's choice, as in
// CompleteJobWithToolCalls; run may be nil. The call is recorded either way: the
// account only adds what the engine cannot know.
func (p *Processor) CompleteJobWithAgentRun(jobKey uint64, run *model.AgentRunValue, toolCalls []model.ToolCall, outputs ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		Key:       jobKey,
		ValueType: model.VTJob,
		Intent:    model.IntentJobCompleted,
		StartVars: outputs,
		ToolCalls: toolCalls,
		AgentRun:  run,
	})
}

// CompleteJobWithToolCalls completes an agent-driven ad-hoc subprocess's round job
// (ADR-0253), carrying the tools the model chose to run next. An empty or nil toolCalls
// is the agent reporting it is done: the container then completes through the ordinary
// path, exactly as CompleteJob would drive it. Any other job type ignores the calls, so
// this is only meaningful on a container's round job.
func (p *Processor) CompleteJobWithToolCalls(jobKey uint64, toolCalls []model.ToolCall, outputs ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		Key:       jobKey,
		ValueType: model.VTJob,
		Intent:    model.IntentJobCompleted,
		StartVars: outputs,
		ToolCalls: toolCalls,
	})
}

// SetVariables enqueues an external, operator-initiated write of variables onto a
// running instance's scope (ADR-0095): each variable is created if its name is new
// in the target scope or overwritten if it already exists. piKey is the process
// instance; scopeKey is the scope the variables land in — pass piKey (or 0, which
// the handler treats as piKey) for the instance root scope, or a live element
// instance key belonging to piKey for a subprocess/multi-instance-body local scope.
// The writes are frozen into VariableCreated/VariableUpdated events, so they replay
// without re-running this command (invariant I6) and appear in the instance's
// variable timeline as the audit trail. Setting variables on an instance that is
// gone (finished or never existed), or on a scope that does not belong to it, is a
// no-op. It does not re-evaluate any gateway a token has already passed — it only
// changes the stored values. Each variable set is additionally recorded as an audit
// event naming actor — who made the change (ADR-0098) — so the "who changed it" trail
// is durable; pass "" when the caller is unidentified. Call RunUntilIdle (or Drive)
// to process it.
func (p *Processor) SetVariables(piKey, scopeKey uint64, actor string, vars ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		Key:       piKey,
		ValueType: model.VTVariable,
		Intent:    model.IntentVariableModify,
		Value:     inflightValue{variable: model.VariableValue{ScopeKey: scopeKey}},
		StartVars: vars,
		Actor:     actor,
	})
}

// FailJob enqueues a worker's failure report for a job (ADR-0061), carrying the
// retries the worker leaves it, a failure message, and a retry backoff (unix-nanoseconds;
// 0 = retry immediately, ADR-0111). With retries > 0 the job is retried — immediately if
// backoff is 0, otherwise held off the activatable index until a retry timer fires backoff
// nanoseconds later; with retries <= 0 an incident is raised on the job's element and the
// token parks there. Failing a job that no longer exists is a no-op. Call RunUntilIdle (or
// Drive) to process it.
func (p *Processor) FailJob(jobKey uint64, retries int32, message string, backoff int64) {
	p.queue = append(p.queue, Command{
		Key:       jobKey,
		ValueType: model.VTJob,
		Intent:    model.IntentJobFailed,
		Value: inflightValue{
			job:      model.JobValue{Retries: retries},
			incident: model.IncidentValue{Message: message},
		},
		RetryBackoff: backoff,
	})
}

// ActivateJob enqueues an external worker's claim on a job (ADR-0007): the job is held
// off the activatable index for leaseFor nanoseconds and recorded as held by worker, so
// no other worker is offered it while this one works.
//
// The lease is a bound, not a lock. When it elapses the job is offered again — that is
// what makes a worker crash recoverable without an operator — so a worker that outlives
// its lease may find its work has been handed on. Activating a job that is gone, or one
// another worker already holds, is a no-op. Call RunUntilIdle (or Drive) to process it.
func (p *Processor) ActivateJob(jobKey uint64, worker string, leaseFor int64) {
	p.queue = append(p.queue, Command{
		Key:       jobKey,
		ValueType: model.VTJob,
		Intent:    model.IntentJobActivated,
		Value:     inflightValue{job: model.JobValue{Assignee: worker}},
		LeaseFor:  leaseFor,
	})
}

// ThrowJobError enqueues a worker's report that its job threw a BPMN error code
// (ADR-0089) — the "throw BPMN error" verb, a sibling of FailJob. Instead of retrying or
// raising an incident, the handler cancels the job and propagates the error from the job's
// element to the nearest matching error boundary or error event subprocess. An error with
// nowhere to go keeps the job, its retries spent, under a job incident, so resolving it
// retries the job. The code rides in the command's incident.Message field, a transient
// command carrier that is never persisted. Throwing on a job that no longer exists is a
// no-op. Call RunUntilIdle (or Drive) to process it.
func (p *Processor) ThrowJobError(jobKey uint64, errorCode string) {
	p.ThrowJobErrorWithMessage(jobKey, errorCode, "")
}

// ThrowJobErrorWithMessage is ThrowJobError with the worker's own words about the error:
// nothing reads them while a handler catches it, and when nothing does they follow the
// code on the incident an operator reads.
func (p *Processor) ThrowJobErrorWithMessage(jobKey uint64, errorCode, message string) {
	p.queue = append(p.queue, Command{
		Key:          jobKey,
		ValueType:    model.VTJob,
		Intent:       model.IntentJobErrorThrown,
		Value:        inflightValue{incident: model.IncidentValue{Message: errorCode}},
		ErrorMessage: message,
	})
}

// ThrowJobErrorManually throws a BPMN error from a parked job on an operator's say-so
// rather than a worker's report (ADR-0089, ADR-0159): the throw runs exactly as
// ThrowJobErrorWithMessage does, and the intervention is additionally frozen into an
// append-only audit event carrying who forced it, why, and the code. actor is the
// acting principal's username ("" when auth is off); reason is their justification.
func (p *Processor) ThrowJobErrorManually(jobKey uint64, errorCode, message, actor, reason string) {
	p.queue = append(p.queue, Command{
		Key:          jobKey,
		ValueType:    model.VTJob,
		Intent:       model.IntentJobErrorThrown,
		Value:        inflightValue{incident: model.IncidentValue{Message: errorCode}},
		ErrorMessage: message,
		Actor:        actor,
		Reason:       reason,
		Manual:       true,
	})
}

// ResolveIncident enqueues an operator's resolution of the incident attached to
// elementKey (ADR-0061): the incident is cleared and its job re-created with
// retries (>= 1), returning it to the activatable index so a worker retries it.
// Resolving an incident that no longer exists is a no-op. Call RunUntilIdle (or
// Drive) to process it.
func (p *Processor) ResolveIncident(elementKey uint64, retries int32) {
	p.queue = append(p.queue, Command{
		Key:       elementKey,
		ValueType: model.VTIncident,
		Intent:    model.IntentIncidentResolved,
		Value:     inflightValue{job: model.JobValue{Retries: retries}},
	})
}

// AssignJob enqueues a (re)assignment of a user task's assignee, identified by
// its job key. A non-empty assignee is a claim; an empty one unclaims the task,
// making it available again. The job stays open either way. Assigning a job that
// no longer exists is a no-op. Call RunUntilIdle to process it (ADR-0042).
func (p *Processor) AssignJob(jobKey uint64, assignee string) {
	p.queue = append(p.queue, Command{
		Key:       jobKey,
		ValueType: model.VTJob,
		Intent:    model.IntentJobAssigned,
		Value:     inflightValue{job: model.JobValue{Assignee: assignee}},
	})
}

// CancelInstance enqueues termination of a running process instance: every
// active element instance is terminated and the instance is recorded as
// terminated in history (ADR-0017). Any timer/subscription/job the instance left
// waiting is self-retiring — when it later fires or correlates it finds no
// element and does nothing. Call RunUntilIdle to process it.
func (p *Processor) CancelInstance(piKey uint64) {
	p.queue = append(p.queue, Command{
		Key:       piKey,
		ValueType: model.VTProcessInstance,
		Intent:    model.IntentTerminating,
	})
}

// PurgeInstance enqueues the hard delete of a finished instance's history (ADR-0115):
// its terminal record and every per-instance family are removed from the state store
// through a durable IntentPurged event, so the deletion replays on recovery. The
// retention sweep calls it for an instance it has already read from the history index
// and gated on age + exported position; the carried value supplies the definition key
// the cleanup needs. Purging an instance that is not (or no longer) in history is a
// harmless no-op — the deletes are idempotent. Call RunUntilIdle to process it.
func (p *Processor) PurgeInstance(piKey uint64, pi *model.ProcessInstanceValue) {
	p.queue = append(p.queue, Command{
		Key:       piKey,
		ValueType: model.VTProcessInstance,
		Intent:    model.IntentPurging,
		Value:     inflightValue{process: *pi},
	})
}

// MigrateInstance enqueues the rebinding of a running instance from one deployed
// version of its process to another (ADR-0162), carrying the fully materialized element
// mapping the fold will rewrite its live records through, plus who asked and why.
//
// The mapping is built and validated by the caller — it needs both compiled processes
// and the deployment records, which the API holds — and re-checked here on the run loop
// before anything is emitted, because the instance is free to move in between. A
// migration that no longer holds is dropped; the caller's refusal is the one an
// operator reads. Call RunUntilIdle to process it.
func (p *Processor) MigrateInstance(v model.ProcessMigrationValue, actor, reason string) {
	p.queue = append(p.queue, Command{
		Key:       v.ProcessInstanceKey,
		ValueType: model.VTProcessMigration,
		Intent:    model.IntentMigrating,
		Value:     inflightValue{migration: v},
		Actor:     actor,
		Reason:    reason,
	})
}

// ForkInstance enqueues the fork of a running instance onto another deployed version of
// its process (ADR-0389): the instance is ended where it is
// and its work continues in a *new* instance of that version, seeded at the resume
// elements given, carrying its root-scope variables and data objects, with each record
// naming the other.
//
// It is what an operator reaches for when [ValidateMigration] refused a rebinding — a
// token on an element the target version no longer has cannot be carried across, but the
// instance's data and a decision about where the work picks up again can. resume names
// elements by their index in the *target* version; the caller resolves them from BPMN
// ids, because no model string belongs in the log (invariant I5).
//
// The caller validates first — it holds both compiled processes — and the handler
// re-checks on the run loop, because the instance is free to move in between. A fork
// that no longer holds is dropped; the caller's refusal is the one an operator reads.
// Call RunUntilIdle to process it.
func (p *Processor) ForkInstance(piKey, targetDefKey uint64, resume []int32, actor, reason string) {
	p.queue = append(p.queue, Command{
		Key:           piKey,
		ValueType:     model.VTProcessInstance,
		Intent:        model.IntentForking,
		Value:         inflightValue{process: model.ProcessInstanceValue{ProcessDefKey: targetDefKey}},
		StartElements: resume,
		Actor:         actor,
		Reason:        reason,
	})
}

// ReindexInstanceVariables enqueues a repair of one instance's variable-index
// membership: the handler compares the instance's root-scope variables against what its
// own process declares searchable (ADR-0244) and emits a membership event for each one
// that differs. An instance already in step produces no events, so the command is
// idempotent and a repair run over a whole version costs one comparison per variable the
// second time.
//
// It exists for the instances a migration reached before migration itself corrected
// membership. Nothing about it is time- or definition-derived at fold time: the
// comparison happens here, on the run loop, and only its answer reaches the log
// (invariant I6). Call RunUntilIdle to process it.
func (p *Processor) ReindexInstanceVariables(piKey uint64) {
	p.queue = append(p.queue, Command{
		Key:       piKey,
		ValueType: model.VTVariableIndex,
		Intent:    model.IntentVariableReindex,
	})
}

// PublishMessage enqueues publication of a message with the given name and
// correlation key, optionally carrying payload variables that are written into
// every correlated instance's scope. It correlates against open subscriptions
// through the same path a message throw event uses; a message that matches no
// subscription is a no-op (no buffering yet, ADR-0020). Call RunUntilIdle to
// process it.
func (p *Processor) PublishMessage(name, correlationKey string, vars ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		ValueType: model.VTMessage,
		Intent:    model.IntentMessagePublished,
		Value:     inflightValue{subscription: model.MessageSubscriptionValue{MessageName: name, CorrelationKey: correlationKey}},
		StartVars: vars,
	})
}

// PublishMessageWithTTL enqueues publication of a message that is kept when nothing
// waits for it yet (ADR-0370): if it correlates no subscription and starts no instance,
// it is buffered for ttl, and the first subscription that opens on its name and key in
// that time receives it. messageID, when not empty, makes a repeat of the message — the
// same name, key and id — a no-op for as long as the first one lives, delivered or not.
// A ttl of zero is PublishMessage. Call RunUntilIdle to process it.
func (p *Processor) PublishMessageWithTTL(name, correlationKey, messageID string, ttl time.Duration, vars ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		ValueType:  model.VTMessage,
		Intent:     model.IntentMessagePublished,
		Value:      inflightValue{subscription: model.MessageSubscriptionValue{MessageName: name, CorrelationKey: correlationKey}},
		StartVars:  vars,
		MessageTTL: ttl,
		MessageID:  messageID,
	})
}

// PublishInbound enqueues publication of a message that originated from an external
// event source (ADR-0075), carrying the source's identity (sourceID) and monotonic
// sequence (seq) so the publish is deduplicated against the source's durable
// high-water mark: a replayed at-least-once delivery is skipped rather than
// re-correlated (which would double-start a message-start process). Apart from the
// dedup guard it correlates exactly like PublishMessage. Call RunUntilIdle to
// process it.
func (p *Processor) PublishInbound(sourceID string, seq uint64, name, correlationKey string, vars ...model.VariableValue) {
	p.queue = append(p.queue, Command{
		ValueType: model.VTMessage,
		Intent:    model.IntentMessagePublished,
		Value: inflightValue{
			subscription: model.MessageSubscriptionValue{MessageName: name, CorrelationKey: correlationKey},
			inbound:      model.InboundDeliveryValue{SourceID: sourceID, SourceSeq: seq},
		},
		StartVars: vars,
	})
}

// TriggerDueTimers enqueues a trigger command for every timer due at or before
// the current clock, carrying each timer's value so the handler needs no extra
// read. Call RunUntilIdle (or TickTimers) to process them. It is time-driven, so
// it belongs off the command path — a scheduler calls it periodically.
func (p *Processor) TriggerDueTimers() error {
	now := p.clock.Now()
	type due struct {
		key uint64
		v   model.TimerValue
	}
	var fire []due
	if err := p.store.DueTimers(now, func(k uint64, v *model.TimerValue) error {
		fire = append(fire, due{key: k, v: *v})
		return nil
	}); err != nil {
		return err
	}
	for _, d := range fire {
		p.queue = append(p.queue, Command{
			Key:       d.key,
			ValueType: model.VTTimer,
			Intent:    model.IntentTimerTriggered,
			Value:     inflightValue{timer: d.v},
		})
	}
	return nil
}

// TriggerDueMessageExpiries enqueues an expiry command for every buffered message
// whose time to live has passed by the current clock (ADR-0370). Like the timers it is
// time-driven and off the command path; the command it enqueues is what drops the
// message, as an event, so applyToState never reads the clock (I4).
func (p *Processor) TriggerDueMessageExpiries() error {
	now := p.clock.Now()
	type due struct {
		key uint64
		v   model.MessageValue
	}
	var expire []due
	if err := p.store.DueMessageExpiries(now, func(k uint64, v *model.MessageValue) error {
		expire = append(expire, due{key: k, v: *v})
		return nil
	}); err != nil {
		return err
	}
	for _, d := range expire {
		p.queue = append(p.queue, Command{
			Key:       d.key,
			ValueType: model.VTMessage,
			Intent:    model.IntentMessageExpiring,
			Value:     inflightValue{message: d.v},
		})
	}
	return nil
}

// TickTimers fires all due timers, drops the buffered messages whose time to live has
// passed, and processes the resulting work to idle. A server scheduler calls it on the
// partition's goroutine (invariant I3).
func (p *Processor) TickTimers() error {
	if err := p.TriggerDueTimers(); err != nil {
		return err
	}
	if err := p.TriggerDueMessageExpiries(); err != nil {
		return err
	}
	return p.RunUntilIdle()
}

// RunUntilIdle processes batches until the queue (including generated followups)
// drains. Deterministic and synchronous — the basis for tests and simple
// embedding; the channel-driven concurrent loop arrives with the API milestone.
func (p *Processor) RunUntilIdle() error {
	// A run is the unit the execution budget is measured in: this is where a token's
	// step count starts over, because this is where the writer was last free.
	clear(p.tokenSteps)
	// An event-based gateway's catches arm within the run that activated it, so which
	// race a buffered message already decided is a question for one run (ADR-0370).
	clear(p.gatewayRaceTaken)
	for len(p.queue) > 0 {
		if err := p.processBatch(); err != nil {
			return err
		}
	}
	return nil
}

// scheduleConditionRechecks enqueues a transient ConditionRecheck follow-up for each instance
// whose variables changed this batch and that has conditional events (ADR-0137). The re-check
// runs in the next batch and reads the now-committed variables; its firing is the persisted
// Completing chain, so it is deterministic and never runs on replay (I6).
func (p *Processor) scheduleConditionRechecks() {
	for _, piKey := range p.condDirty {
		p.followups = append(p.followups, Command{
			Key:       piKey,
			ValueType: model.VTProcessInstance,
			Intent:    model.IntentConditionRecheck,
		})
	}
}

// scheduleJoinRechecks enqueues a transient JoinRecheck follow-up for each instance in which
// a token left this batch and whose process has inclusive joins (ADR-0551). It is appended
// after the batch's other follow-ups, so a token that left by taking a flow is already
// activated, or still queued, when the re-check looks for it — either way it still counts
// as able to reach the join.
func (p *Processor) scheduleJoinRechecks() {
	for _, piKey := range p.joinDirty {
		p.followups = append(p.followups, Command{
			Key:       piKey,
			ValueType: model.VTProcessInstance,
			Intent:    model.IntentJoinRecheck,
		})
	}
}

func (p *Processor) processBatch() error {
	if h := p.halted.Load(); h != nil {
		return h
	}
	p.batchRecords = p.batchRecords[:0]
	p.followups = p.followups[:0]
	p.sideEffects = p.sideEffects[:0]
	p.condDirty = p.condDirty[:0]
	p.joinDirty = p.joinDirty[:0]
	p.fatalErr = nil
	for k := range p.startsThisBatch {
		delete(p.startsThisBatch, k) // reuse the map; empty by the next batch (ADR-0094)
	}
	for k := range p.terminatedThisBatch {
		delete(p.terminatedThisBatch, k)
	}
	for k := range p.closedScopesThisBatch {
		delete(p.closedScopesThisBatch, k)
	}

	p.flowIn.beginBatch(p.queue)

	tx := p.store.NewTransaction()
	p.tx = tx

	// Phase 1: process commands (pure in-memory, no I/O).
	n := 0
	for n < len(p.queue) && n < maxBatchSize {
		p.batchPos = n
		p.flowIn.consume(p.queue, n)
		p.processOne(p.queue[n])
		n++
		if p.fatalErr != nil {
			tx.Close()
			return p.fatalErr
		}
	}

	// A variable write in an instance with conditional events schedules a re-check of that
	// instance's armed conditionals as a follow-up (ADR-0137). It runs in the next batch, on
	// the live command path only (never replay, I6); firing is the persisted Completing chain.
	p.scheduleConditionRechecks()
	p.scheduleJoinRechecks()

	if len(p.batchRecords) == 0 {
		// Nothing durable to write (e.g. a command with no handler). Advance
		// past the consumed commands and queue any followups.
		tx.Close()
		p.advanceQueue(n)
		// Still a batch, and its commands were still consumed — but with no events there
		// is no fsync and no commit to time, so the durations stay zero (ADR-0142).
		if p.metrics != nil {
			p.metrics.BatchCommitted(BatchStats{Commands: n, QueueDepth: len(p.queue)})
		}
		return nil
	}

	// Phase 2: durability — encode events, append, then the ONLY fsync.
	for i := range p.batchRecords {
		er := &p.batchRecords[i]
		rec := model.Record{Header: er.header, Value: er.value.asValue(er.header.ValueType)}
		p.encBuf = model.AppendRecord(p.encBuf[:0], &rec)
		if err := p.log.Append(p.encBuf); err != nil {
			// A record the log refuses to stage (an oversized one) is not a disk
			// failure, so it does not halt the engine — but the records staged before
			// it must not ride along with the next batch.
			p.log.Discard()
			tx.Close()
			return err
		}
	}
	// The work this batch still owes, in the same frame as the events that caused
	// it. Built before the sync because that is the only way it can be durable at
	// the same instant: a continuation written afterwards could be lost while its
	// events survived, which is the failure it exists to prevent. Built from the
	// queue that will actually be installed, so work this batch dropped — a
	// terminated instance's, say — is not resurrected on restart.
	p.buildNextQueue(n)
	p.contBuf = encodeContinuation(p.contBuf[:0], p.queueScratch)
	if err := p.log.AppendContinuation(p.contBuf); err != nil {
		p.log.Discard()
		tx.Close()
		return err
	}

	var syncSeconds, commitSeconds float64
	var started time.Time
	if p.metrics != nil {
		started = time.Now()
	}
	if err := p.log.Sync(); err != nil {
		if p.metrics != nil {
			p.metrics.SyncFailed()
		}
		tx.Close()
		return p.halt(err)
	}
	if p.metrics != nil {
		syncSeconds = time.Since(started).Seconds()
		started = time.Now()
	}

	// Phase 3: make state visible, recording the applied position atomically.
	lastPos := p.batchRecords[len(p.batchRecords)-1].header.Position
	// From here on the batch is in the log, so a failure leaves the state store behind
	// it. Recovery replays the store forward from its applied position; carrying on
	// instead would process the same commands again and log their events twice.
	if err := tx.SetLastAppliedPosition(lastPos); err != nil {
		tx.Close()
		return p.halt(err)
	}
	if err := tx.Commit(); err != nil {
		if p.metrics != nil {
			p.metrics.CommitFailed()
		}
		tx.Close()
		return p.halt(err)
	}
	tx.Close()
	if p.metrics != nil {
		commitSeconds = time.Since(started).Seconds()
	}

	// Phase 4: followups go to the next batch; Phase 5: side effects post-fsync.
	// The queue was assembled before the sync so it could be persisted with the
	// batch; this is where it becomes live.
	p.installNextQueue()
	// Everything this batch wrote is now durable and visible, which is the earliest
	// point at which counting it is honest (invariant I2, ADR-0142). QueueDepth is read
	// after advanceQueue so it includes the follow-ups this batch scheduled.
	if p.metrics != nil {
		p.metrics.BatchCommitted(BatchStats{
			Commands:      n,
			Events:        len(p.batchRecords),
			QueueDepth:    len(p.queue),
			SyncSeconds:   syncSeconds,
			CommitSeconds: commitSeconds,
			Jobs:          p.jobStats(),
		})
	}
	for _, se := range p.sideEffects {
		p.notifyJobAvailable(se.jobType)
	}
	return nil
}

// jobStats counts the job-lifecycle transitions in the batch just committed (ADR-0142
// slice 5). It walks records already in cache and counts into locals, so it allocates
// nothing (invariant I1), and it runs only when metrics are attached.
//
// Reading the intents here rather than in applyToState is deliberate: applyToState must
// stay deterministic and side-effect-free because it runs identically on replay
// (invariant I4), and a counter incremented there would be double-counted by every
// recovery.
func (p *Processor) jobStats() JobStats {
	var s JobStats
	for i := range p.batchRecords {
		h := &p.batchRecords[i].header
		if h.ValueType != model.VTJob {
			continue
		}
		switch h.Intent {
		case model.IntentJobCreated:
			s.Created++
		case model.IntentJobActivated:
			s.Activated++
		case model.IntentJobCompleted:
			s.Completed++
		case model.IntentJobFailed:
			s.Failed++
		case model.IntentJobTimedOut:
			s.TimedOut++
		case model.IntentJobCanceled:
			s.Canceled++
		}
	}
	return s
}

func (p *Processor) processOne(cmd Command) {
	h := p.handlers[handlerKey(cmd.ValueType, cmd.Intent)]
	if h == nil {
		return // unknown command: rejected (not persisted)
	}
	p.ctx = ProcessingContext{cmd: cmd, tx: p.tx, p: p, lastPos: cmd.SourcePos}
	// An element command names its element instance in Key, so every variable the
	// element's own behavior writes — its io-mappings, a script's result, a loop's
	// promoted output — is attributed to it for free, with no lookup on the hot path
	// (ADR-0219). The handlers that write on behalf of a
	// different element (a job's outputs, a correlated message's payload) set it
	// themselves.
	if cmd.ValueType == model.VTElementInstance {
		p.ctx.producer = cmd.Key
	}
	h(&p.ctx)
}

// advanceQueue drops the n consumed commands and appends this batch's followups,
// reusing a scratch buffer so it does not allocate once warmed.
func (p *Processor) advanceQueue(n int) {
	p.buildNextQueue(n)
	p.installNextQueue()
}

// buildNextQueue assembles the queue the next batch will run — the unconsumed
// tail plus this batch's followups, less anything belonging to an instance this
// batch terminated — into queueScratch, without installing it.
//
// It is separate from installing so the batch can *persist* that queue before it
// commits: the continuation has to describe the work that will actually survive,
// which means it is computed after the terminated-instance filter and not before
// (ADR-0271).
func (p *Processor) buildNextQueue(n int) {
	p.queueScratch = append(p.queueScratch[:0], p.queue[n:]...)
	p.queueScratch = append(p.queueScratch, p.followups...)
	p.flowIn.planInstall(p.queue, p.followups, n)
	if len(p.terminatedThisBatch) > 0 || len(p.closedScopesThisBatch) > 0 {
		kept := p.queueScratch[:0]
		for i := range p.queueScratch {
			if pi := commandInstanceKey(&p.queueScratch[i]); pi != 0 {
				if _, gone := p.terminatedThisBatch[pi]; gone {
					p.flowIn.dropped(&p.queueScratch[i])
					continue
				}
			}
			if scope, ok := flowActivationScope(&p.queueScratch[i]); ok {
				if _, closed := p.closedScopesThisBatch[scope]; closed {
					p.flowIn.dropped(&p.queueScratch[i])
					continue
				}
			}
			kept = append(kept, p.queueScratch[i])
		}
		p.queueScratch = kept
	}
}

// installNextQueue makes the queue built by buildNextQueue the live one.
func (p *Processor) installNextQueue() {
	p.queue, p.queueScratch = p.queueScratch, p.queue
	p.flowIn.install(p.queue)
}

// commandInstanceKey is the process instance whose *execution* a queued command
// would advance, or 0 when it names none. Only the three token-carrying value
// types answer: an element, a job and a timer each record the instance they
// belong to, and each would rebuild a piece of an execution after that instance
// is gone.
//
// Process-instance commands are deliberately excluded, for two reasons. Their key
// does not mean one thing — a creation mints its instance key in the handler, so
// cmd.Key is not an instance at all there — and their handlers already retire
// themselves against a missing instance. More importantly, one of them must
// survive: IntentPurging operates on an instance that has *already* finished, and
// dropping it would leave history that is never purged.
func commandInstanceKey(cmd *Command) uint64 {
	switch cmd.ValueType {
	case model.VTElementInstance:
		return cmd.Value.element.ProcessInstanceKey
	case model.VTJob:
		return cmd.Value.job.ProcessInstanceKey
	case model.VTTimer:
		return cmd.Value.timer.ProcessInstanceKey
	default:
		return 0
	}
}

func (p *Processor) fail(err error) {
	if err != nil && p.fatalErr == nil {
		p.fatalErr = err
	}
}

func (p *Processor) notifyJobAvailable(jobType int32) {
	if p.jobNotifier != nil {
		p.jobNotifier(jobType)
	}
}

// Recover rebuilds in-memory position/key state and catches the store up to the
// log. It replays events after the store's last applied position through the
// same applyToState used live (invariant I4), and restores the key counter and
// log position from what the log already froze (invariant I6). Call once after
// New, before processing.
func (p *Processor) Recover() error { return p.RecoverFrom("") }

// RecoverFrom is Recover with a recovery-checkpoint root (ADR-0131). When the root
// holds a checkpoint this processor may skip past, replay starts after the position
// that checkpoint covers instead of at genesis, and the highest log position and key
// counter it recorded seed what the skipped prefix would have contributed.
//
// An empty root, or no usable checkpoint, replays the whole log exactly as before:
// falling back is always correct, only slower, so a missing, corrupt, foreign, or
// too-new checkpoint can never produce wrong state (invariant I2 is untouched — the
// WAL remains the source of truth).
func (p *Processor) RecoverFrom(checkpointRoot string) error {
	started := time.Now()
	replayed := 0
	lastApplied, err := p.store.LastAppliedPosition()
	if err != nil {
		return err
	}
	after, seedPos, seedCounter := p.checkpointSeed(checkpointRoot, lastApplied)

	// Prove the log still holds the prefix this state needs, before replaying a
	// suffix and calling it a recovery. Compaction deletes the segments a checkpoint
	// covers, so after one the log no longer starts at genesis — and a replay of what
	// remains is indistinguishable from a replay of everything unless somebody checks
	// where what remains begins (ADR-0280).
	if err := p.proveThePrefix(lastApplied, after, checkpointRoot); err != nil {
		return err
	}

	tx := p.store.NewTransaction()
	defer tx.Close()

	maxPos := lastApplied
	if seedPos > maxPos {
		maxPos = seedPos
	}
	maxApplied := lastApplied
	maxCounter := seedCounter
	applied := false

	onRecord := func(data []byte) error {
		replayed++
		rec, err := model.ReadRecord(data)
		if err != nil {
			return err
		}
		h := rec.Header
		if h.Position > maxPos {
			maxPos = h.Position
		}
		if model.PartitionOf(h.Key) == p.partition {
			if cnt := model.CounterOf(h.Key); cnt > maxCounter {
				maxCounter = cnt
			}
		}
		if h.RecordType != model.RecordEvent || h.Position <= lastApplied {
			return nil // commands aren't replayed; already-applied events are skipped
		}
		iv := inflightFromRecord(rec)
		if err := applyToState(tx, h, &iv); err != nil {
			return err
		}
		applied = true
		if h.Position > maxApplied {
			maxApplied = h.Position
		}
		return nil
	}

	// Skipping the prefix needs a record's position, which only the model layer can
	// decode; the wal package asks for it through this. ReplayForRecovery also hands
	// back the continuation the last batch carried — the work the engine had
	// scheduled and not yet run when it stopped.
	continuation, err := p.log.ReplayForRecovery(after, recordPosition, onRecord)
	if err != nil {
		return err
	}

	if applied {
		if err := tx.SetLastAppliedPosition(maxApplied); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	p.position = maxPos
	p.keygen.counter = maxCounter

	// Restore the obligation, not just the facts. Folding events rebuilds what
	// happened; the queue is what still has to happen, and without it an instance
	// interrupted at a batch boundary comes back correctly materialized and never
	// moves again (ADR-0271). The commands are re-run, not
	// re-applied: they go through the normal handlers, which is why the events they
	// produce are written once and only once — the batch that scheduled them never
	// got to run them.
	if len(continuation) > 0 {
		cmds, derr := decodeContinuation(continuation)
		if derr != nil {
			return derr
		}
		p.queue = append(p.queue[:0], cmds...)
		p.flowIn.reset()
		// A restored command already holds a key that no event carries yet — the
		// event it would have produced is what the crash prevented. Minting from the
		// replayed events alone would hand that number out a second time.
		if c := highestRestoredCounter(p.partition, cmds); c > p.keygen.counter {
			p.keygen.counter = c
		}
	}

	// Recorded last, so a recovery that failed leaves no stats claiming it succeeded.
	p.recovery = RecoveryStats{Seconds: time.Since(started).Seconds(), Replayed: replayed, Done: true}
	return nil
}
