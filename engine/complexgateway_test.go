package engine_test

import (
	"path/filepath"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/wal"
)

// complexSpec describes a test process around one complex gateway (ADR-0551 part 2):
// start → parallel split → one service task per name in branches → the gateway. elsewhere
// adds service task "E" whose exclusive route ends at its own end event by default; its
// conditional flow to the gateway is false. twice adds service tasks "A1" and "A2" that
// meet in an exclusive merge before the gateway, so two tokens arrive on one flow. The
// gateway's flow to service task "after" carries startCond; withReset adds a flow to
// service task "reset" guarded by not(waitingForStart).
type complexSpec struct {
	activation string
	branches   []string
	elsewhere  bool
	twice      bool
	startCond  string
	withReset  bool
}

func complexProcess(t *testing.T, s complexSpec) *compiler.CompiledProcess {
	t.Helper()
	b := compiler.NewBuilder(defKey, "complex", 1)
	start := b.AddStartEvent()
	split := b.AddParallelGateway()
	g := b.AddComplexGateway(mustCompile(t, s.activation))
	b.Connect(start, split)
	for _, name := range s.branches {
		task := b.AddServiceTask(name, 3)
		b.Connect(split, task)
		b.Connect(task, g)
	}
	if s.elsewhere {
		task := b.AddServiceTask("E", 3)
		route := b.AddExclusiveGateway()
		b.Connect(split, task)
		b.Connect(task, route)
		b.SetFlowDefault(b.Connect(route, b.AddEndEvent()))
		b.SetFlowCondition(b.Connect(route, g), mustCompile(t, "false"))
	}
	if s.twice {
		merge := b.AddExclusiveGateway()
		for _, name := range []string{"A1", "A2"} {
			task := b.AddServiceTask(name, 3)
			b.Connect(split, task)
			b.Connect(task, merge)
		}
		b.Connect(merge, g)
	}
	after := b.AddServiceTask("after", 3)
	b.SetFlowCondition(b.Connect(g, after), mustCompile(t, s.startCond))
	b.Connect(after, b.AddEndEvent())
	if s.withReset {
		reset := b.AddServiceTask("reset", 3)
		b.SetFlowCondition(b.Connect(g, reset), mustCompile(t, "not(waitingForStart)"))
		b.Connect(reset, b.AddEndEvent())
	}
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return cp
}

func complexJobsOf(t *testing.T, h *harness, cp *compiler.CompiledProcess, name string) int {
	t.Helper()
	return len(activatableJobs(t, h.store, cp.ServiceTask(cp.Node(branchNode(t, cp, name)).Detail).JobType))
}

func completeAllJobs(t *testing.T, h *harness, p *engine.Processor, cp *compiler.CompiledProcess, name string) {
	t.Helper()
	for _, k := range activatableJobs(t, h.store, cp.ServiceTask(cp.Node(branchNode(t, cp, name)).Detail).JobType) {
		p.CompleteJob(k)
	}
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (%s): %v", name, err)
	}
}

func wantComplexJobs(t *testing.T, h *harness, cp *compiler.CompiledProcess, step string, want map[string]int) {
	t.Helper()
	for name, n := range want {
		if got := complexJobsOf(t, h, cp, name); got != n {
			t.Fatalf("%s: %d %s jobs, want %d", step, got, name, n)
		}
	}
}

// TestComplexGatewayDiscriminator (WCP-9): the first arrival activates the gateway; the
// later ones only complete the reset, which takes the reset flow once.
func TestComplexGatewayDiscriminator(t *testing.T) {
	cp := complexProcess(t, complexSpec{activation: "activatedFlows >= 1", branches: []string{"A", "B", "C"},
		startCond: "waitingForStart", withReset: true})
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	wantComplexJobs(t, h, cp, "after A", map[string]int{"after": 1, "reset": 0})
	completeTask(t, h, p, cp, "B")
	wantComplexJobs(t, h, cp, "after B", map[string]int{"after": 1, "reset": 0})
	completeTask(t, h, p, cp, "C")
	wantComplexJobs(t, h, cp, "after C", map[string]int{"after": 1, "reset": 1})
	completeAllJobs(t, h, p, cp, "after")
	completeAllJobs(t, h, p, cp, "reset")
	if n := len(completedInstances(t, h.store)); n != 1 {
		t.Fatalf("%d completed instances, want 1", n)
	}
	if n := len(incidents(t, h.store)); n != 0 {
		t.Fatalf("%d incidents, want 0", n)
	}
}

// TestComplexGatewayTwoOfThree (WCP-30): activation needs two of the three branches; the
// third completes the reset.
func TestComplexGatewayTwoOfThree(t *testing.T) {
	cp := complexProcess(t, complexSpec{activation: "activatedFlows >= 2", branches: []string{"A", "B", "C"},
		startCond: "waitingForStart", withReset: true})
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	wantComplexJobs(t, h, cp, "after A", map[string]int{"after": 0, "reset": 0})
	completeTask(t, h, p, cp, "B")
	wantComplexJobs(t, h, cp, "after B", map[string]int{"after": 1, "reset": 0})
	completeTask(t, h, p, cp, "C")
	wantComplexJobs(t, h, cp, "after C", map[string]int{"after": 1, "reset": 1})
}

// TestComplexGatewayActivationCountIsPerFlow: activationCount is keyed by flow id, so a
// condition can name the flows it needs.
func TestComplexGatewayActivationCountIsPerFlow(t *testing.T) {
	cp := complexProcess(t, complexSpec{activation: "count(get entries(activationCount)[value > 0]) = 2",
		branches: []string{"A", "B", "C"}, startCond: "waitingForStart"})
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	wantComplexJobs(t, h, cp, "after A", map[string]int{"after": 0})
	completeTask(t, h, p, cp, "B")
	wantComplexJobs(t, h, cp, "after B", map[string]int{"after": 1})
}

// TestComplexGatewayResetWithoutTokenCompletesTheScope: no flow holds on reset, so the
// reset produces no token and raises no incident (Table 13.5); its markers were all that
// still held the instance open, so it completes.
func TestComplexGatewayResetWithoutTokenCompletesTheScope(t *testing.T) {
	cp := complexProcess(t, complexSpec{activation: "activatedFlows >= 1", branches: []string{"A", "B"},
		startCond: "waitingForStart"})
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	completeAllJobs(t, h, p, cp, "after")
	if n := len(completedInstances(t, h.store)); n != 0 {
		t.Fatalf("%d completed instances while B runs, want 0", n)
	}
	completeTask(t, h, p, cp, "B")
	if n := len(incidents(t, h.store)); n != 0 {
		t.Fatalf("%d incidents, want 0: a reset without a token is not an error", n)
	}
	if n := len(completedInstances(t, h.store)); n != 1 {
		t.Fatalf("%d completed instances after the reset, want 1", n)
	}
}

// TestComplexGatewayResetsWhenABranchEndsElsewhere: the branch the gateway waits for ends
// at another end event; Part 1's re-check resets the gateway, which takes the reset flow
// without consuming a token.
func TestComplexGatewayResetsWhenABranchEndsElsewhere(t *testing.T) {
	cp := complexProcess(t, complexSpec{activation: "activatedFlows >= 1", branches: []string{"A"}, elsewhere: true,
		startCond: "waitingForStart", withReset: true})
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	wantComplexJobs(t, h, cp, "after A", map[string]int{"after": 1, "reset": 0})
	completeTask(t, h, p, cp, "E")
	wantComplexJobs(t, h, cp, "after E", map[string]int{"after": 1, "reset": 1})
	completeAllJobs(t, h, p, cp, "after")
	completeAllJobs(t, h, p, cp, "reset")
	if n := len(completedInstances(t, h.store)); n != 1 {
		t.Fatalf("%d completed instances, want 1", n)
	}
}

// TestComplexGatewayActivationThatCannotRouteRaisesOneIncident: the activation holds but
// no outgoing flow does and there is no default, so the gateway parks on an incident; a
// later re-check does not raise it again.
func TestComplexGatewayActivationThatCannotRouteRaisesOneIncident(t *testing.T) {
	cp := complexProcess(t, complexSpec{activation: "activatedFlows >= 1", branches: []string{"A", "B", "C"},
		startCond: "false"})
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	first := incidents(t, h.store)
	if len(first) != 1 {
		t.Fatalf("after A: %d incidents, want 1", len(first))
	}
	completeTask(t, h, p, cp, "B")
	again := incidents(t, h.store)
	if len(again) != 1 {
		t.Fatalf("after B: %d incidents, want still 1", len(again))
	}
	for k, inc := range first {
		if again[k].RaisedAt != inc.RaisedAt {
			t.Fatalf("the incident was raised again: RaisedAt %d, then %d", inc.RaisedAt, again[k].RaisedAt)
		}
	}
}

// TestComplexGatewayNullActivationKeepsWaiting: FEEL renders a failing expression as
// null, and null is not true, so the gateway keeps waiting for start without an incident.
func TestComplexGatewayNullActivationKeepsWaiting(t *testing.T) {
	cp := complexProcess(t, complexSpec{activation: `1 / "a"`, branches: []string{"A", "B"},
		startCond: "waitingForStart"})
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	if n := len(incidents(t, h.store)); n != 0 {
		t.Fatalf("%d incidents, want 0", n)
	}
	wantComplexJobs(t, h, cp, "after A", map[string]int{"after": 0})
}

// TestComplexGatewaySecondActivationFromATokenParkedDuringReset: a second token arrives on
// a flow the gateway already consumed from while it waits for reset; it parks, and once
// the reset happens it activates the gateway again at once.
func TestComplexGatewaySecondActivationFromATokenParkedDuringReset(t *testing.T) {
	cp := complexProcess(t, complexSpec{activation: "activatedFlows >= 1", branches: []string{"B"}, twice: true,
		startCond: "waitingForStart", withReset: true})
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A1")
	wantComplexJobs(t, h, cp, "after A1", map[string]int{"after": 1, "reset": 0})
	completeTask(t, h, p, cp, "A2")
	wantComplexJobs(t, h, cp, "after A2", map[string]int{"after": 1, "reset": 0})
	completeTask(t, h, p, cp, "B")
	// B resets the gateway; A2's parked token activates it again; nothing can reach B's
	// flow any more, so that activation resets at once.
	wantComplexJobs(t, h, cp, "after B", map[string]int{"after": 2, "reset": 2})
	completeAllJobs(t, h, p, cp, "after")
	completeAllJobs(t, h, p, cp, "reset")
	if n := len(completedInstances(t, h.store)); n != 1 {
		t.Fatalf("%d completed instances, want 1", n)
	}
}

// TestComplexGatewayWaitingForResetSurvivesARestart: the reset markers are replayed from
// the log, so a gateway waiting for reset still waits after recovery and resets on the
// next arrival.
func TestComplexGatewayWaitingForResetSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	cp := complexProcess(t, complexSpec{activation: "activatedFlows >= 1", branches: []string{"A", "B"},
		startCond: "waitingForStart", withReset: true})
	clock := &manualClock{}
	h1 := openHarness(t, dir)
	p1 := engine.New(1, h1.log, h1.store, clock)
	p1.Deploy(cp)
	if err := p1.Recover(); err != nil {
		t.Fatalf("Recover 1: %v", err)
	}
	p1.CreateInstance(cp.Key)
	if err := p1.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	completeTask(t, h1, p1, cp, "A")
	h1.close(t)

	log2, err := wal.Open(wal.Options{Dir: filepath.Join(dir, "wal")})
	if err != nil {
		t.Fatalf("wal.Open 2: %v", err)
	}
	store2, err := state.Open(filepath.Join(dir, "state2"))
	if err != nil {
		t.Fatalf("state.Open 2: %v", err)
	}
	h2 := &harness{dir: dir, log: log2, store: store2}
	defer h2.close(t)
	p2 := engine.New(1, log2, store2, clock)
	p2.Deploy(cp)
	if err := p2.Recover(); err != nil {
		t.Fatalf("Recover 2 (replay): %v", err)
	}
	wantComplexJobs(t, h2, cp, "after replay", map[string]int{"after": 1, "reset": 0})
	completeTask(t, h2, p2, cp, "B")
	wantComplexJobs(t, h2, cp, "after B", map[string]int{"after": 1, "reset": 1})
}

// TestComplexGatewayTokenThatCanStillReachAConsumedFlowDoesNotBlockTheReset: X sits where
// it can reach both the flow the gateway consumed from (through A) and the flow it waits
// on (through route's default). Table 13.5 lets such a token not block the reset, so the
// gateway resets as soon as it has activated.
func TestComplexGatewayTokenThatCanStillReachAConsumedFlowDoesNotBlockTheReset(t *testing.T) {
	b := compiler.NewBuilder(defKey, "complex-satisfied", 1)
	start, split := b.AddStartEvent(), b.AddParallelGateway()
	g := b.AddComplexGateway(mustCompile(t, "activatedFlows >= 1"))
	a, x, route := b.AddServiceTask("A", 3), b.AddServiceTask("X", 3), b.AddExclusiveGateway()
	b.Connect(start, split)
	b.Connect(split, a)
	b.Connect(split, x)
	b.Connect(a, g)
	b.Connect(x, route)
	b.SetFlowDefault(b.Connect(route, g))
	b.SetFlowCondition(b.Connect(route, a), mustCompile(t, "false"))
	after, reset := b.AddServiceTask("after", 3), b.AddServiceTask("reset", 3)
	b.SetFlowCondition(b.Connect(g, after), mustCompile(t, "waitingForStart"))
	b.SetFlowCondition(b.Connect(g, reset), mustCompile(t, "not(waitingForStart)"))
	b.Connect(after, b.AddEndEvent())
	b.Connect(reset, b.AddEndEvent())
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	wantComplexJobs(t, h, cp, "after A", map[string]int{"after": 1, "reset": 1})
	completeTask(t, h, p, cp, "X")
	wantComplexJobs(t, h, cp, "after X", map[string]int{"after": 2, "reset": 2})
}

// TestComplexGatewayResetsBeforeADownstreamInclusiveJoinDecides: the gateway's reset flow
// leads to an inclusive join where C already waits. When E ends elsewhere, the re-check
// resets the gateway first, so the join sees the reset token on its way and fires once
// with both, not once early and again when that token arrives.
func TestComplexGatewayResetsBeforeADownstreamInclusiveJoinDecides(t *testing.T) {
	b := compiler.NewBuilder(defKey, "complex-then-join", 1)
	start, split := b.AddStartEvent(), b.AddParallelGateway()
	g := b.AddComplexGateway(mustCompile(t, "activatedFlows >= 1"))
	join := b.AddInclusiveGateway()
	a, c, e := b.AddServiceTask("A", 3), b.AddServiceTask("C", 3), b.AddServiceTask("E", 3)
	route := b.AddExclusiveGateway()
	b.Connect(start, split)
	b.Connect(split, a)
	b.Connect(split, c)
	b.Connect(split, e)
	b.Connect(a, g)
	b.Connect(c, join)
	b.Connect(e, route)
	b.SetFlowDefault(b.Connect(route, b.AddEndEvent()))
	b.SetFlowCondition(b.Connect(route, g), mustCompile(t, "false"))
	after, joined := b.AddServiceTask("after", 3), b.AddServiceTask("joined", 3)
	b.SetFlowCondition(b.Connect(g, after), mustCompile(t, "waitingForStart"))
	b.SetFlowCondition(b.Connect(g, join), mustCompile(t, "not(waitingForStart)"))
	b.Connect(after, b.AddEndEvent())
	b.Connect(join, joined)
	b.Connect(joined, b.AddEndEvent())
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "C")
	completeTask(t, h, p, cp, "A")
	wantComplexJobs(t, h, cp, "after C and A", map[string]int{"after": 1, "joined": 0})
	completeTask(t, h, p, cp, "E")
	wantComplexJobs(t, h, cp, "after E", map[string]int{"after": 1, "joined": 1})
	completeAllJobs(t, h, p, cp, "after")
	completeAllJobs(t, h, p, cp, "joined")
	if n := len(completedInstances(t, h.store)); n != 1 {
		t.Fatalf("%d completed instances, want 1", n)
	}
}

// TestComplexGatewayRoutingIncidentResolves: the activation holds but its only flow needs
// a variable that is missing, so the gateway parks on an incident. Resolving without the
// variable parks it again; with it, the gateway routes once (ADR-0273, ADR-0551).
func TestComplexGatewayRoutingIncidentResolves(t *testing.T) {
	cp := complexProcess(t, complexSpec{activation: "activatedFlows >= 1", branches: []string{"A", "B"},
		startCond: "waitingForStart and go = true"})
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	one := func() (uint64, model.IncidentValue) {
		t.Helper()
		all := incidents(t, h.store)
		if len(all) != 1 {
			t.Fatalf("%d incidents, want 1", len(all))
		}
		for k, v := range all {
			return k, v
		}
		return 0, model.IncidentValue{}
	}
	elKey, inc := one()
	p.ResolveIncident(elKey, 0)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatal(err)
	}
	again, _ := one()
	if again != elKey {
		t.Fatalf("the retry parked another element (%d, was %d)", again, elKey)
	}
	wantComplexJobs(t, h, cp, "after a retry without the variable", map[string]int{"after": 0})
	piKey := inc.ProcessInstanceKey
	p.SetVariables(piKey, piKey, "operator", model.VariableValue{ScopeKey: piKey, Name: "go", Kind: model.VarBool, Bool: true})
	if err := p.RunUntilIdle(); err != nil {
		t.Fatal(err)
	}
	p.ResolveIncident(elKey, 0)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatal(err)
	}
	if n := len(incidents(t, h.store)); n != 0 {
		t.Fatalf("%d incidents after the resolve, want 0", n)
	}
	wantComplexJobs(t, h, cp, "after the resolve", map[string]int{"after": 1})
	completeTask(t, h, p, cp, "B")
	wantComplexJobs(t, h, cp, "after B", map[string]int{"after": 1})
}

// TestComplexGatewayTakesItsDefaultOnBothPhases: no conditional flow holds, so the
// default receives the token on activation and again on reset (the reset-token warning's
// case).
func TestComplexGatewayTakesItsDefaultOnBothPhases(t *testing.T) {
	b := compiler.NewBuilder(defKey, "complex-default", 1)
	start, split := b.AddStartEvent(), b.AddParallelGateway()
	g := b.AddComplexGateway(mustCompile(t, "activatedFlows >= 1"))
	b.Connect(start, split)
	for _, name := range []string{"A", "B"} {
		task := b.AddServiceTask(name, 3)
		b.Connect(split, task)
		b.Connect(task, g)
	}
	never, fallback := b.AddServiceTask("never", 3), b.AddServiceTask("fallback", 3)
	b.SetFlowCondition(b.Connect(g, never), mustCompile(t, "false"))
	b.SetFlowDefault(b.Connect(g, fallback))
	b.Connect(never, b.AddEndEvent())
	b.Connect(fallback, b.AddEndEvent())
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	h, p := startRecheck(t, cp)
	defer h.close(t)
	completeTask(t, h, p, cp, "A")
	wantComplexJobs(t, h, cp, "after A", map[string]int{"fallback": 1, "never": 0})
	completeTask(t, h, p, cp, "B")
	wantComplexJobs(t, h, cp, "after B", map[string]int{"fallback": 2, "never": 0})
}
