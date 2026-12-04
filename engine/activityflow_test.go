package engine_test

import (
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
)

// activitySplit builds start → a → {x, y} → end, where a, x and y are service
// tasks, and hands the two flows leaving a to shape so a test can give them
// conditions or mark one the default. Service tasks on both sides make the tokens
// countable: a branch that got a token has a job waiting.
type activitySplit struct {
	cp               *compiler.CompiledProcess
	a                int32
	aType, xType, yT int32
}

func buildActivitySplit(t *testing.T, name string, shape func(b *compiler.Builder, toX, toY int32)) activitySplit {
	t.Helper()
	b := compiler.NewBuilder(1, name, 1)
	start := b.AddStartEvent()
	a := b.AddServiceTask(name+".a", 3)
	x := b.AddServiceTask(name+".x", 3)
	y := b.AddServiceTask(name+".y", 3)
	end := b.AddEndEvent()
	b.Connect(start, a)
	toX := b.Connect(a, x)
	toY := b.Connect(a, y)
	b.Connect(x, end)
	b.Connect(y, end)
	shape(b, toX, toY)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	job := func(id int32) int32 { return cp.ServiceTask(cp.Node(id).Detail).JobType }
	return activitySplit{cp: cp, a: a, aType: job(a), xType: job(x), yT: job(y)}
}

// runToCompletedA starts one instance and completes the job of a, so the next thing
// the engine does is decide which flows leaving a get a token.
func runToCompletedA(t *testing.T, p *engine.Processor, h *harness, s activitySplit) {
	t.Helper()
	p.CreateInstance(s.cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	jobs := activatableJobs(t, h.store, s.aType)
	if len(jobs) != 1 {
		t.Fatalf("jobs of a = %d, want 1", len(jobs))
	}
	p.CompleteJob(jobs[0])
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
}

func startProcessor(t *testing.T, h *harness, cp *compiler.CompiledProcess) *engine.Processor {
	t.Helper()
	p := engine.New(1, h.log, h.store, &manualClock{})
	p.Deploy(cp)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	return p
}

// tokens reports how many jobs wait at x and at y: the tokens the flows leaving a
// produced.
func (s activitySplit) tokens(t *testing.T, h *harness) (x, y int) {
	t.Helper()
	return len(activatableJobs(t, h.store, s.xType)), len(activatableJobs(t, h.store, s.yT))
}

// TestActivityConditionalFlows: the flows leaving an activity that carry a condition
// behave as an inclusive split, the ones without behave as a parallel split, and a
// default flow is taken only when no other is (BPMN 2.0.2 clause 13.3.1 and clause
// 8.4.13). Before ADR-draft-activity-conditional-flows every flow
// got a token whatever its condition said.
func TestActivityConditionalFlows(t *testing.T) {
	cases := []struct {
		name         string
		shape        func(b *compiler.Builder, toX, toY int32)
		wantX, wantY int
	}{
		{"both conditions true", func(b *compiler.Builder, toX, toY int32) {
			b.SetFlowCondition(toX, mustCompile(t, "true"))
			b.SetFlowCondition(toY, mustCompile(t, "true"))
		}, 1, 1},
		{"one condition true", func(b *compiler.Builder, toX, toY int32) {
			b.SetFlowCondition(toX, mustCompile(t, "true"))
			b.SetFlowCondition(toY, mustCompile(t, "false"))
		}, 1, 0},
		{"a flow without a condition beside a true one", func(b *compiler.Builder, toX, toY int32) {
			b.SetFlowCondition(toY, mustCompile(t, "true"))
		}, 1, 1},
		{"a flow without a condition beside a false one", func(b *compiler.Builder, toX, toY int32) {
			b.SetFlowCondition(toY, mustCompile(t, "false"))
		}, 1, 0},
		{"the default is not taken when a condition holds", func(b *compiler.Builder, toX, toY int32) {
			b.SetFlowCondition(toX, mustCompile(t, "true"))
			b.SetFlowDefault(toY)
		}, 1, 0},
		{"the default is taken when no condition holds", func(b *compiler.Builder, toX, toY int32) {
			b.SetFlowCondition(toX, mustCompile(t, "false"))
			b.SetFlowDefault(toY)
		}, 0, 1},
		{"the default is not taken beside a flow without a condition", func(b *compiler.Builder, toX, toY int32) {
			b.SetFlowDefault(toY)
		}, 1, 0},
		{"no condition at all is the parallel split it always was", func(b *compiler.Builder, toX, toY int32) {}, 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := openHarness(t, t.TempDir())
			defer h.close(t)
			s := buildActivitySplit(t, "act-flows", tc.shape)
			p := startProcessor(t, h, s.cp)
			runToCompletedA(t, p, h, s)
			if all := incidents(t, h.store); len(all) != 0 {
				t.Fatalf("incidents = %v, want none", all)
			}
			if x, y := s.tokens(t, h); x != tc.wantX || y != tc.wantY {
				t.Errorf("tokens at x, y = %d, %d; want %d, %d", x, y, tc.wantX, tc.wantY)
			}
		})
	}
}

// TestActivityConditionReadsWhatTheActivityWrote: the conditions are evaluated when
// the activity completes, over the variables as its own completion left them — the
// result a worker handed in decides the route.
func TestActivityConditionReadsWhatTheActivityWrote(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	s := buildActivitySplit(t, "act-result", func(b *compiler.Builder, toX, toY int32) {
		b.SetFlowCondition(toX, mustCompile(t, "approved"))
		b.SetFlowCondition(toY, mustCompile(t, "not(approved)"))
	})
	p := startProcessor(t, h, s.cp)
	p.CreateInstance(s.cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	jobs := activatableJobs(t, h.store, s.aType)
	if len(jobs) != 1 {
		t.Fatalf("jobs of a = %d, want 1", len(jobs))
	}
	p.CompleteJob(jobs[0], model.VariableValue{Name: "approved", Kind: model.VarBool, Bool: false})
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if all := incidents(t, h.store); len(all) != 0 {
		t.Fatalf("incidents = %v, want none", all)
	}
	if x, y := s.tokens(t, h); x != 0 || y != 1 {
		t.Errorf("tokens at x, y = %d, %d; want 0, 1", x, y)
	}
}

// TestActivityWithoutRouteParksAndResolvesOnce: an activity none of whose conditions
// holds, and which has neither a default nor a flow without a condition, has nowhere
// to send its token. It must not complete. It parks — still there, one incident
// naming it — as a gateway in the same position does (ADR-0273), and nothing
// downstream runs. Supplying what the conditions were missing and resolving decides
// again, exactly once: the flow is taken and the activity's own work is not repeated.
func TestActivityWithoutRouteParksAndResolvesOnce(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	s := buildActivitySplit(t, "act-park", func(b *compiler.Builder, toX, toY int32) {
		b.SetFlowCondition(toX, mustCompile(t, "goX"))
		b.SetFlowCondition(toY, mustCompile(t, "goY"))
	})
	p := startProcessor(t, h, s.cp)
	p.CreateInstance(s.cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	jobs := activatableJobs(t, h.store, s.aType)
	if len(jobs) != 1 {
		t.Fatalf("jobs of a = %d, want 1", len(jobs))
	}
	p.CompleteJob(jobs[0],
		model.VariableValue{Name: "goX", Kind: model.VarBool, Bool: false},
		model.VariableValue{Name: "goY", Kind: model.VarBool, Bool: false})
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}

	elKey, inc := oneIncident(t, h)
	if inc.ElementId != s.a {
		t.Errorf("incident on element %d, want the activity (%d)", inc.ElementId, s.a)
	}
	if inc.Reason != model.IncidentNoFlowTaken {
		t.Errorf("incident reason = %d, want IncidentNoFlowTaken", inc.Reason)
	}
	if _, ok, err := h.store.GetElementInstance(elKey); err != nil || !ok {
		t.Fatalf("the activity completed instead of parking: GetElementInstance(%d) ok=%v err=%v", elKey, ok, err)
	}
	if x, y := s.tokens(t, h); x != 0 || y != 0 {
		t.Fatalf("tokens at x, y = %d, %d while the activity cannot route; want 0, 0", x, y)
	}

	// Resolving without changing anything is a genuine retry: it parks again.
	p.ResolveIncident(elKey, 0)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if _, again := oneIncident(t, h); again.ElementId != s.a {
		t.Fatalf("after a resolve that changed nothing the incident is on %d, want the activity (%d)", again.ElementId, s.a)
	}
	if x, y := s.tokens(t, h); x != 0 || y != 0 {
		t.Fatalf("tokens at x, y = %d, %d after a resolve that changed nothing; want 0, 0", x, y)
	}

	instance := inc.ProcessInstanceKey
	p.SetVariables(instance, instance, "operator",
		model.VariableValue{ScopeKey: instance, Name: "goY", Kind: model.VarBool, Bool: true})
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	p.ResolveIncident(elKey, 0)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}

	if all := incidents(t, h.store); len(all) != 0 {
		t.Errorf("incidents after resolve = %d, want 0", len(all))
	}
	if x, y := s.tokens(t, h); x != 0 || y != 1 {
		t.Fatalf("tokens at x, y after resolve = %d, %d; want 0, 1", x, y)
	}
	if n := len(activatableJobs(t, h.store, s.aType)); n != 0 {
		t.Fatalf("the activity ran again after the resolve: %d jobs", n)
	}
	if _, ok, _ := h.store.GetElementInstance(elKey); ok {
		t.Errorf("the activity is still there after it routed")
	}
}

// TestActivityConditionErrorParks: a condition that cannot be evaluated is not a
// false one. Treating it as false would send the token down the default, which
// nobody chose (ADR-0273); the activity parks instead.
func TestActivityConditionErrorParks(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	s := buildActivitySplit(t, "act-err", func(b *compiler.Builder, toX, toY int32) {
		b.SetFlowCondition(toX, mustCompile(t, runawayFEEL)) // fails at evaluation time
		b.SetFlowDefault(toY)
	})
	p := startProcessor(t, h, s.cp)
	runToCompletedA(t, p, h, s)
	_, inc := oneIncident(t, h)
	if inc.ElementId != s.a {
		t.Errorf("incident on element %d, want the activity (%d)", inc.ElementId, s.a)
	}
	if x, y := s.tokens(t, h); x != 0 || y != 0 {
		t.Fatalf("tokens at x, y = %d, %d; want 0, 0 — the default must not be taken on an error", x, y)
	}
}

// TestActivityWithoutRouteSurvivesRestart: the parked activity is state like any
// other. After a restart the incident and the activity are there, nothing ran
// downstream, and resolving routes exactly as it would have before (I4, I6).
func TestActivityWithoutRouteSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	h := openHarness(t, dir)
	shape := func(b *compiler.Builder, toX, toY int32) {
		b.SetFlowCondition(toX, mustCompile(t, "goX"))
		b.SetFlowCondition(toY, mustCompile(t, "goY"))
	}
	s := buildActivitySplit(t, "act-restart", shape)
	p := startProcessor(t, h, s.cp)
	p.CreateInstance(s.cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	jobs := activatableJobs(t, h.store, s.aType)
	if len(jobs) != 1 {
		t.Fatalf("jobs of a = %d, want 1", len(jobs))
	}
	p.CompleteJob(jobs[0],
		model.VariableValue{Name: "goX", Kind: model.VarBool, Bool: false},
		model.VariableValue{Name: "goY", Kind: model.VarBool, Bool: false})
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	elKey, inc := oneIncident(t, h)
	h.close(t)

	h = openHarness(t, dir)
	defer h.close(t)
	s = buildActivitySplit(t, "act-restart", shape)
	p = startProcessor(t, h, s.cp)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if k, again := oneIncident(t, h); k != elKey || again.Reason != model.IncidentNoFlowTaken {
		t.Fatalf("after restart: incident on %d reason %d, want %d reason IncidentNoFlowTaken", k, again.Reason, elKey)
	}
	if x, y := s.tokens(t, h); x != 0 || y != 0 {
		t.Fatalf("tokens at x, y after restart = %d, %d; want 0, 0", x, y)
	}
	instance := inc.ProcessInstanceKey
	p.SetVariables(instance, instance, "operator",
		model.VariableValue{ScopeKey: instance, Name: "goX", Kind: model.VarBool, Bool: true})
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	p.ResolveIncident(elKey, 0)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if all := incidents(t, h.store); len(all) != 0 {
		t.Errorf("incidents after resolve = %d, want 0", len(all))
	}
	if x, y := s.tokens(t, h); x != 1 || y != 0 {
		t.Fatalf("tokens at x, y after resolve = %d, %d; want 1, 0", x, y)
	}
}

// TestParkedActivityKeepsItsBoundaryEventArmed: an activity that cannot route has not
// completed, so the boundary events on it are still armed. An interrupting one is a
// way out the model itself offers: it terminates the activity, the incident goes with
// it, and the token leaves by the boundary's flow.
func TestParkedActivityKeepsItsBoundaryEventArmed(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	const dur = int64(30e9)

	b := compiler.NewBuilder(1, "act-boundary", 1)
	start := b.AddStartEvent()
	a := b.AddServiceTask("act-boundary.a", 3)
	timeout := b.AddBoundaryTimerEvent(a, true, dur)
	x := b.AddServiceTask("act-boundary.x", 3)
	rescue := b.AddServiceTask("act-boundary.rescue", 3)
	end := b.AddEndEvent()
	b.Connect(start, a)
	toX := b.Connect(a, x)
	b.SetFlowCondition(toX, mustCompile(t, "false"))
	b.Connect(x, end)
	b.Connect(timeout, rescue)
	b.Connect(rescue, end)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	job := func(id int32) int32 { return cp.ServiceTask(cp.Node(id).Detail).JobType }

	clk := &fixedClock{t: 1_000}
	p := engine.New(1, h.log, h.store, clk)
	p.Deploy(cp)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.CreateInstance(cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	jobs := activatableJobs(t, h.store, job(a))
	if len(jobs) != 1 {
		t.Fatalf("jobs of a = %d, want 1", len(jobs))
	}
	p.CompleteJob(jobs[0])
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if _, inc := oneIncident(t, h); inc.ElementId != a {
		t.Fatalf("incident on element %d, want the activity (%d)", inc.ElementId, a)
	}
	if _, ei := counts(t, h.store); ei != 2 {
		t.Fatalf("element instances = %d, want 2 (the parked activity and its armed boundary)", ei)
	}

	clk.t = 1_000 + dur + 1
	if err := p.TickTimers(); err != nil {
		t.Fatalf("TickTimers: %v", err)
	}
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if all := incidents(t, h.store); len(all) != 0 {
		t.Errorf("incidents after the interrupt = %d, want 0: the activity is gone", len(all))
	}
	if n := len(activatableJobs(t, h.store, job(rescue))); n != 1 {
		t.Fatalf("rescue jobs = %d, want 1", n)
	}
	if n := len(activatableJobs(t, h.store, job(x))); n != 0 {
		t.Fatalf("x jobs = %d, want 0", n)
	}
}

// TestSubProcessRoutesOnCompletion: a sub-process is an activity too. Its outgoing
// conditions are read when its scope has drained, over the scope the flows are in; one
// that cannot route parks with its content finished, and resolving routes it without
// running the content again.
func TestSubProcessRoutesOnCompletion(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)

	b := compiler.NewBuilder(1, "act-sub", 1)
	start := b.AddStartEvent()
	sub := b.AddSubProcess()
	b.PushScope(sub)
	iStart := b.AddStartEvent()
	inner := b.AddServiceTask("act-sub.inner", 3)
	iEnd := b.AddEndEvent()
	b.Connect(iStart, inner)
	b.Connect(inner, iEnd)
	b.PopScope()
	x := b.AddServiceTask("act-sub.x", 3)
	y := b.AddServiceTask("act-sub.y", 3)
	end := b.AddEndEvent()
	b.Connect(start, sub)
	toX := b.Connect(sub, x)
	toY := b.Connect(sub, y)
	b.SetFlowCondition(toX, mustCompile(t, "goX"))
	b.SetFlowCondition(toY, mustCompile(t, "goY"))
	b.Connect(x, end)
	b.Connect(y, end)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	job := func(id int32) int32 { return cp.ServiceTask(cp.Node(id).Detail).JobType }

	p := startProcessor(t, h, cp)
	p.CreateInstance(cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	jobs := activatableJobs(t, h.store, job(inner))
	if len(jobs) != 1 {
		t.Fatalf("inner jobs = %d, want 1", len(jobs))
	}
	p.CompleteJob(jobs[0])
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	elKey, inc := oneIncident(t, h)
	if inc.ElementId != sub {
		t.Fatalf("incident on element %d, want the sub-process (%d)", inc.ElementId, sub)
	}
	if _, ei := counts(t, h.store); ei != 1 {
		t.Fatalf("element instances = %d, want 1 (the parked sub-process, its content done)", ei)
	}

	instance := inc.ProcessInstanceKey
	p.SetVariables(instance, instance, "operator",
		model.VariableValue{ScopeKey: instance, Name: "goX", Kind: model.VarBool, Bool: true},
		model.VariableValue{ScopeKey: instance, Name: "goY", Kind: model.VarBool, Bool: false})
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	p.ResolveIncident(elKey, 0)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if all := incidents(t, h.store); len(all) != 0 {
		t.Errorf("incidents after resolve = %d, want 0", len(all))
	}
	if nx, ny := len(activatableJobs(t, h.store, job(x))), len(activatableJobs(t, h.store, job(y))); nx != 1 || ny != 0 {
		t.Fatalf("tokens at x, y = %d, %d; want 1, 0", nx, ny)
	}
	if n := len(activatableJobs(t, h.store, job(inner))); n != 0 {
		t.Fatalf("the sub-process ran its content again: %d inner jobs", n)
	}
}

// TestMultiInstanceActivityRoutesOncePerBody: the flows leaving a multi-instance
// activity belong to its body, not to its iterations. The conditions are read once,
// when the last iteration has drained, and one that cannot route parks the body with
// a single incident.
func TestMultiInstanceActivityRoutesOncePerBody(t *testing.T) {
	for _, tc := range []struct {
		name         string
		condX, condY string
		wantX, wantY int
		wantIncident int
	}{
		{"one condition holds", "true", "false", 1, 0, 0},
		{"none holds", "false", "false", 0, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := openHarness(t, t.TempDir())
			defer h.close(t)
			b := compiler.NewBuilder(1, "act-mi", 1)
			start := b.AddStartEvent()
			a := b.AddServiceTask("act-mi.a", 3)
			b.SetMultiInstance(a, false, "", "", nil, mustCompile(t, "3"), nil, nil)
			x := b.AddServiceTask("act-mi.x", 3)
			y := b.AddServiceTask("act-mi.y", 3)
			end := b.AddEndEvent()
			b.Connect(start, a)
			b.SetFlowCondition(b.Connect(a, x), mustCompile(t, tc.condX))
			b.SetFlowCondition(b.Connect(a, y), mustCompile(t, tc.condY))
			b.Connect(x, end)
			b.Connect(y, end)
			cp, err := b.Build()
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			job := func(id int32) int32 { return cp.ServiceTask(cp.Node(id).Detail).JobType }
			s := activitySplit{cp: cp, a: a, aType: job(a), xType: job(x), yT: job(y)}
			p := startProcessor(t, h, s.cp)
			p.CreateInstance(s.cp.Key)
			if err := p.RunUntilIdle(); err != nil {
				t.Fatalf("RunUntilIdle: %v", err)
			}
			jobs := activatableJobs(t, h.store, s.aType)
			if len(jobs) != 3 {
				t.Fatalf("iteration jobs = %d, want 3", len(jobs))
			}
			for i, j := range jobs {
				p.CompleteJob(j)
				if err := p.RunUntilIdle(); err != nil {
					t.Fatalf("RunUntilIdle: %v", err)
				}
				if i < len(jobs)-1 {
					if x, y := s.tokens(t, h); x != 0 || y != 0 {
						t.Fatalf("after iteration %d: tokens at x, y = %d, %d; an iteration took the body's flows", i+1, x, y)
					}
					if n := len(incidents(t, h.store)); n != 0 {
						t.Fatalf("after iteration %d: %d incidents; an iteration tried to route", i+1, n)
					}
				}
			}
			if x, y := s.tokens(t, h); x != tc.wantX || y != tc.wantY {
				t.Errorf("tokens at x, y = %d, %d; want %d, %d", x, y, tc.wantX, tc.wantY)
			}
			all := incidents(t, h.store)
			if len(all) != tc.wantIncident {
				t.Fatalf("incidents = %d, want %d", len(all), tc.wantIncident)
			}
			for _, inc := range all {
				if inc.ElementId != s.a || inc.Reason != model.IncidentNoFlowTaken {
					t.Errorf("incident on element %d with reason %d; want the body (%d), IncidentNoFlowTaken", inc.ElementId, inc.Reason, s.a)
				}
			}
		})
	}
}
