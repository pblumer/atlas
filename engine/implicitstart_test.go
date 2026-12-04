package engine_test

import (
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
)

// A process without a start event has an implicit one: the instance starts at every
// activity that has no incoming sequence flow, and a sub-process without a start
// event starts at its own such activities (BPMN 2.0.2 clauses 10.5.2 and 13.3.4;
// ADR-draft-implicit-start). The tests use service tasks, so a token is a waiting job.

// runJobs completes every waiting job of the type and reports how many there were.
func runJobs(t *testing.T, p *engine.Processor, h *harness, jobType int32) int {
	t.Helper()
	jobs := activatableJobs(t, h.store, jobType)
	for _, j := range jobs {
		p.CompleteJob(j)
		if err := p.RunUntilIdle(); err != nil {
			t.Fatalf("RunUntilIdle: %v", err)
		}
	}
	return len(jobs)
}

func entryJob(cp *compiler.CompiledProcess, id int32) int32 {
	return cp.ServiceTask(cp.Node(id).Detail).JobType
}

func mustBuild(t *testing.T, b *compiler.Builder) *compiler.CompiledProcess {
	t.Helper()
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return cp
}

func createAndRun(t *testing.T, p *engine.Processor, cp *compiler.CompiledProcess) {
	t.Helper()
	p.CreateInstance(cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
}

func wantDrained(t *testing.T, h *harness) {
	t.Helper()
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("process instances = %d, element instances = %d; want 0, 0: the instance has ended", pi, ei)
	}
}

// TestProcessWithoutStartEventStartsAtItsEntryActivity: z → y, no start and no end
// event. The instance starts at z, runs y after it, and ends when y is done.
func TestProcessWithoutStartEventStartsAtItsEntryActivity(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	b := compiler.NewBuilder(1, "implicit", 1)
	z := b.AddServiceTask("implicit.z", 3)
	y := b.AddServiceTask("implicit.y", 3)
	b.Connect(z, y)
	cp := mustBuild(t, b)

	p := startProcessor(t, h, cp)
	createAndRun(t, p, cp)
	if n := len(activatableJobs(t, h.store, entryJob(cp, y))); n != 0 {
		t.Fatalf("jobs at y before z is done = %d, want 0: y has an incoming flow and is no entry", n)
	}
	if n := runJobs(t, p, h, entryJob(cp, z)); n != 1 {
		t.Fatalf("jobs at z = %d, want 1", n)
	}
	if n := runJobs(t, p, h, entryJob(cp, y)); n != 1 {
		t.Fatalf("jobs at y = %d, want 1", n)
	}
	wantDrained(t, h)
}

// TestProcessWithoutStartEventStartsEveryEntry: two activities without an incoming
// flow are two parallel paths, each with its own token, and the instance ends when
// both are done.
func TestProcessWithoutStartEventStartsEveryEntry(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	b := compiler.NewBuilder(1, "implicit-two", 1)
	a := b.AddServiceTask("implicit-two.a", 3)
	c := b.AddServiceTask("implicit-two.c", 3)
	cp := mustBuild(t, b)
	if cp.UntriggeredStartAmbiguous() {
		t.Fatal("two entry activities were taken for two triggers; a create by hand would be refused")
	}

	p := startProcessor(t, h, cp)
	createAndRun(t, p, cp)
	if n := runJobs(t, p, h, entryJob(cp, a)); n != 1 {
		t.Fatalf("jobs at a = %d, want 1", n)
	}
	if pi, _ := counts(t, h.store); pi != 1 {
		t.Fatalf("process instances = %d after one of two paths; want 1", pi)
	}
	if n := runJobs(t, p, h, entryJob(cp, c)); n != 1 {
		t.Fatalf("jobs at c = %d, want 1", n)
	}
	wantDrained(t, h)
}

// TestMultiInstanceEntryActivityStartsAsBody: an entry activity that is
// multi-instance starts as its body and fans out, as it would when a flow reached it.
func TestMultiInstanceEntryActivityStartsAsBody(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	b := compiler.NewBuilder(1, "implicit-mi", 1)
	a := b.AddServiceTask("implicit-mi.a", 3)
	b.SetMultiInstance(a, false, "", "", nil, mustCompile(t, "3"), nil, nil)
	cp := mustBuild(t, b)

	p := startProcessor(t, h, cp)
	createAndRun(t, p, cp)
	if n := runJobs(t, p, h, entryJob(cp, a)); n != 3 {
		t.Fatalf("iteration jobs = %d, want 3", n)
	}
	wantDrained(t, h)
}

// TestSubProcessWithoutStartEventRunsItsContent: start → sub{ t1 → t2, t3 } → end.
// The sub-process starts at t1 and t3. Before ADR-draft-implicit-start it had no
// entry, completed at once and never ran its content.
func TestSubProcessWithoutStartEventRunsItsContent(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	b := compiler.NewBuilder(1, "implicit-sub", 1)
	start := b.AddStartEvent()
	sub := b.AddSubProcess()
	b.PushScope(sub)
	t1 := b.AddServiceTask("implicit-sub.t1", 3)
	t2 := b.AddServiceTask("implicit-sub.t2", 3)
	t3 := b.AddServiceTask("implicit-sub.t3", 3)
	b.Connect(t1, t2)
	b.PopScope()
	after := b.AddServiceTask("implicit-sub.after", 3)
	end := b.AddEndEvent()
	b.Connect(start, sub)
	b.Connect(sub, after)
	b.Connect(after, end)
	cp := mustBuild(t, b)

	p := startProcessor(t, h, cp)
	createAndRun(t, p, cp)
	if n := len(activatableJobs(t, h.store, entryJob(cp, after))); n != 0 {
		t.Fatalf("the sub-process completed without running its content: %d jobs behind it", n)
	}
	if n := len(activatableJobs(t, h.store, entryJob(cp, t2))); n != 0 {
		t.Fatalf("jobs at t2 = %d, want 0: it has an incoming flow", n)
	}
	if n := runJobs(t, p, h, entryJob(cp, t1)); n != 1 {
		t.Fatalf("jobs at t1 = %d, want 1", n)
	}
	if n := runJobs(t, p, h, entryJob(cp, t3)); n != 1 {
		t.Fatalf("jobs at t3 = %d, want 1", n)
	}
	if n := len(activatableJobs(t, h.store, entryJob(cp, after))); n != 0 {
		t.Fatalf("the sub-process completed with t2 still to run: %d jobs behind it", n)
	}
	if n := runJobs(t, p, h, entryJob(cp, t2)); n != 1 {
		t.Fatalf("jobs at t2 = %d, want 1", n)
	}
	if n := runJobs(t, p, h, entryJob(cp, after)); n != 1 {
		t.Fatalf("jobs behind the sub-process = %d, want 1", n)
	}
	wantDrained(t, h)
}

// TestActivityBesideAStartEventIsNoEntry: where a scope has a start event, the
// instance starts there and nowhere else. An activity nothing leads to stays what it
// was, unreachable (the reading ADR-draft-implicit-start chose).
func TestActivityBesideAStartEventIsNoEntry(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	b := compiler.NewBuilder(1, "implicit-not", 1)
	start := b.AddStartEvent()
	a := b.AddServiceTask("implicit-not.a", 3)
	end := b.AddEndEvent()
	stray := b.AddServiceTask("implicit-not.stray", 3)
	b.Connect(start, a)
	b.Connect(a, end)
	cp := mustBuild(t, b)
	if cp.ImplicitStart() {
		t.Fatal("a process with a start event reports an implicit start")
	}

	p := startProcessor(t, h, cp)
	createAndRun(t, p, cp)
	if n := len(activatableJobs(t, h.store, entryJob(cp, stray))); n != 0 {
		t.Fatalf("jobs at the stray activity = %d, want 0", n)
	}
	if n := runJobs(t, p, h, entryJob(cp, a)); n != 1 {
		t.Fatalf("jobs at a = %d, want 1", n)
	}
	wantDrained(t, h)
}

// TestCallActivityCallsAProcessWithoutStartEvent: a called process starts the way a
// created one does.
func TestCallActivityCallsAProcessWithoutStartEvent(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	cb := compiler.NewBuilder(1, "implicit-child", 1)
	work := cb.AddServiceTask("implicit-child.work", 3)
	other := cb.AddServiceTask("implicit-child.other", 3)
	child := mustBuild(t, cb)

	b := compiler.NewBuilder(9, "implicit-caller", 1)
	start := b.AddStartEvent()
	call := b.AddCallActivity("implicit-child", compiler.BindingLatest, false, false)
	end := b.AddEndEvent()
	b.Connect(start, call)
	b.Connect(call, end)
	caller := mustBuild(t, b)

	p := engine.New(1, h.log, h.store, &manualClock{})
	p.Deploy(child)
	p.Deploy(caller)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	createAndRun(t, p, caller)
	if all := incidents(t, h.store); len(all) != 0 {
		t.Fatalf("incidents = %d, want 0: two entry activities are not two triggers", len(all))
	}
	if n := runJobs(t, p, h, entryJob(child, work)); n != 1 {
		t.Fatalf("jobs at the child's first entry = %d, want 1", n)
	}
	if n := runJobs(t, p, h, entryJob(child, other)); n != 1 {
		t.Fatalf("jobs at the child's second entry = %d, want 1", n)
	}
	wantDrained(t, h)
}

// TestImplicitStartSurvivesRestart: the entry activities are seeded by the create and
// recorded as events, so a restart finds the same tokens and seeds nothing again (I4).
func TestImplicitStartSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	build := func() (*compiler.CompiledProcess, int32, int32) {
		b := compiler.NewBuilder(1, "implicit-restart", 1)
		a := b.AddServiceTask("implicit-restart.a", 3)
		sub := b.AddSubProcess()
		b.PushScope(sub)
		inner := b.AddServiceTask("implicit-restart.inner", 3)
		b.PopScope()
		b.Connect(a, sub)
		cp := mustBuild(t, b)
		return cp, entryJob(cp, a), entryJob(cp, inner)
	}

	h := openHarness(t, dir)
	cp, aType, innerType := build()
	p := startProcessor(t, h, cp)
	createAndRun(t, p, cp)
	if n := len(activatableJobs(t, h.store, aType)); n != 1 {
		t.Fatalf("jobs at a = %d, want 1", n)
	}
	h.close(t)

	h = openHarness(t, dir)
	cp, aType, innerType = build()
	p = startProcessor(t, h, cp)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if n := runJobs(t, p, h, aType); n != 1 {
		t.Fatalf("jobs at a after restart = %d, want 1: the entry was seeded once", n)
	}
	h.close(t)

	// Again, now inside the sub-process that has no start event.
	h = openHarness(t, dir)
	defer h.close(t)
	cp, _, innerType = build()
	p = startProcessor(t, h, cp)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if n := runJobs(t, p, h, innerType); n != 1 {
		t.Fatalf("jobs inside the sub-process after restart = %d, want 1", n)
	}
	wantDrained(t, h)
}
