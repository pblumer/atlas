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

// Repeatable non-interrupting conditional events
// (ADR-draft-repeatable-conditional-events): a non-interrupting conditional boundary event
// or event subprocess stays armed after it fires and fires again each time its condition
// becomes true once more — never while it merely stays true.

// conditionalStep sets one variable on the root scope and runs the processor until idle.
func conditionalStep(t *testing.T, p *engine.Processor, v model.VariableValue) {
	t.Helper()
	p.SetVariables(model.NewKey(1, 1), 0, "operator", v)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (after %s): %v", v.Name, err)
	}
}

// buildRepeatingBoundary: a service task with a non-interrupting conditional boundary on
// "flag", whose flow ends at notified.
func buildRepeatingBoundary(t *testing.T, key uint64) (cp *compiler.CompiledProcess, work, notified, done int32) {
	t.Helper()
	b := compiler.NewBuilder(key, "cond-boundary-repeat", 1)
	start := b.AddStartEvent()
	work = b.AddServiceTask("work", 3)
	boundary := b.AddBoundaryConditionalEvent(work, mustCompile(t, "flag"), false)
	done = b.AddEndEvent()
	notified = b.AddEndEvent()
	b.Connect(start, work)
	b.Connect(work, done)
	b.Connect(boundary, notified)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return cp, work, notified, done
}

// TestConditionalBoundaryNonInterruptingFiresOncePerFalseToTrue walks the condition through
// true, true, false, true: the boundary fires on the first and on the last, and the host
// keeps running throughout.
func TestConditionalBoundaryNonInterruptingFiresOncePerFalseToTrue(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	cp, work, notified, done := buildRepeatingBoundary(t, 120)
	jobType := cp.ServiceTask(cp.Node(work).Detail).JobType

	p := engine.New(1, h.log, h.store, &manualClock{})
	p.Deploy(cp)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.CreateInstance(cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}

	for i, step := range []struct {
		v    model.VariableValue
		want int64
		why  string
	}{
		{boolVar("flag", true), 1, "the condition became true"},
		{boolVar("other", true), 1, "a write while the condition stays true"},
		{boolVar("flag", true), 1, "the same value again"},
		{boolVar("flag", false), 1, "the condition became false"},
		{boolVar("flag", true), 2, "the condition became true again"},
		{boolVar("flag", false), 2, "false again"},
		{boolVar("flag", true), 3, "true a third time"},
	} {
		conditionalStep(t, p, step.v)
		if got := elementVisits(t, h.store, cp.Key)[notified]; got != step.want {
			t.Fatalf("step %d (%s): notified visits = %d, want %d", i, step.why, got, step.want)
		}
		if jobGone(t, h.store, jobType) {
			t.Fatalf("step %d (%s): the non-interrupting boundary cancelled the host job", i, step.why)
		}
	}

	// The host completing disarms the boundary, and the instance drains.
	p.CompleteJob(singleActivatableJob(t, h.store, jobType))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (after job): %v", err)
	}
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("after job: process=%d element=%d, want 0 and 0", pi, ei)
	}
	if v := elementVisits(t, h.store, cp.Key)[done]; v != 1 {
		t.Errorf("done visits = %d, want 1 (host completed normally)", v)
	}
}

// TestConditionalBoundaryInterruptingStillFiresOnce: an interrupting conditional boundary is
// untouched by the latch — it fires once and ends its host, so nothing is left to repeat.
func TestConditionalBoundaryInterruptingStillFiresOnce(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	b := compiler.NewBuilder(121, "cond-boundary-int-once", 1)
	start := b.AddStartEvent()
	work := b.AddServiceTask("work", 3)
	boundary := b.AddBoundaryConditionalEvent(work, mustCompile(t, "flag"), true)
	done := b.AddEndEvent()
	escalated := b.AddEndEvent()
	b.Connect(start, work)
	b.Connect(work, done)
	b.Connect(boundary, escalated)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	p := engine.New(1, h.log, h.store, &manualClock{})
	p.Deploy(cp)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.CreateInstance(cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	conditionalStep(t, p, boolVar("flag", true))
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("after the interrupting fire: process=%d element=%d, want 0 and 0", pi, ei)
	}
	if v := elementVisits(t, h.store, cp.Key)[escalated]; v != 1 {
		t.Errorf("escalated visits = %d, want 1", v)
	}
}

// TestConditionalEventSubNonInterruptingFiresOncePerFalseToTrue: a non-interrupting conditional
// event subprocess runs its handler once per false→true of its condition, its trigger stays
// armed between the runs, and the scope completing disarms it.
func TestConditionalEventSubNonInterruptingFiresOncePerFalseToTrue(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)

	b := compiler.NewBuilder(122, "cond-eventsub-repeat", 1)
	start := b.AddStartEvent()
	work := b.AddServiceTask("work", 3)
	mainEnd := b.AddEndEvent()
	b.Connect(start, work)
	b.Connect(work, mainEnd)
	handler := b.AddSubProcess()
	b.PushScope(handler)
	hStart := b.AddStartEvent()
	hEnd := b.AddEndEvent()
	b.Connect(hStart, hEnd)
	b.PopScope()
	b.SetEventSubProcess(handler, compiler.EventSubProcessDetail{
		StartNode: hStart, Interrupting: false, Kind: compiler.BoundaryConditional, Condition: mustCompile(t, "alert"),
	})
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	jobType := cp.ServiceTask(cp.Node(work).Detail).JobType

	p := engine.New(1, h.log, h.store, &manualClock{})
	p.Deploy(cp)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.CreateInstance(cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}

	for i, step := range []struct {
		v    model.VariableValue
		want int64
	}{
		{boolVar("alert", true), 1},
		{boolVar("other", true), 1},
		{boolVar("alert", false), 1},
		{boolVar("alert", true), 2},
		{boolVar("alert", false), 2},
		{boolVar("alert", true), 3},
	} {
		conditionalStep(t, p, step.v)
		if got := elementVisits(t, h.store, cp.Key)[hEnd]; got != step.want {
			t.Fatalf("step %d: handler end visits = %d, want %d", i, got, step.want)
		}
		if jobGone(t, h.store, jobType) {
			t.Fatalf("step %d: the non-interrupting handler cancelled the main-flow job", i)
		}
	}

	// The main flow ending drains the scope; the armed trigger goes with it.
	p.CompleteJob(singleActivatableJob(t, h.store, jobType))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (after job): %v", err)
	}
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("after main flow completes: process=%d element=%d, want 0 and 0", pi, ei)
	}
	if v := elementVisits(t, h.store, cp.Key)[mainEnd]; v != 1 {
		t.Errorf("main end visits = %d, want 1", v)
	}
}

// TestConditionalEventSubNonInterruptingTrueAtArmThenRepeats: a trigger whose condition already
// holds when its scope starts fires once for that, then again only after a false in between.
func TestConditionalEventSubNonInterruptingTrueAtArmThenRepeats(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)

	b := compiler.NewBuilder(123, "cond-eventsub-arm-repeat", 1)
	start := b.AddStartEvent()
	work := b.AddServiceTask("work", 3)
	mainEnd := b.AddEndEvent()
	b.Connect(start, work)
	b.Connect(work, mainEnd)
	handler := b.AddSubProcess()
	b.PushScope(handler)
	hStart := b.AddStartEvent()
	hEnd := b.AddEndEvent()
	b.Connect(hStart, hEnd)
	b.PopScope()
	b.SetEventSubProcess(handler, compiler.EventSubProcessDetail{
		StartNode: hStart, Interrupting: false, Kind: compiler.BoundaryConditional, Condition: mustCompile(t, "alert"),
	})
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	p := engine.New(1, h.log, h.store, &manualClock{})
	p.Deploy(cp)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.CreateInstance(cp.Key, boolVar("alert", true))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if got := elementVisits(t, h.store, cp.Key)[hEnd]; got != 1 {
		t.Fatalf("after a start with the condition true: handler end visits = %d, want 1", got)
	}
	conditionalStep(t, p, boolVar("other", true))
	if got := elementVisits(t, h.store, cp.Key)[hEnd]; got != 1 {
		t.Fatalf("a write while still true: handler end visits = %d, want 1", got)
	}
	conditionalStep(t, p, boolVar("alert", false))
	conditionalStep(t, p, boolVar("alert", true))
	if got := elementVisits(t, h.store, cp.Key)[hEnd]; got != 2 {
		t.Fatalf("false then true: handler end visits = %d, want 2", got)
	}
}

// TestConditionalBoundaryLatchSurvivesRecovery: the latch is in the log. After the boundary
// fired, the state is rebuilt from the log alone; a write while the condition stays true
// fires nothing, and a false then true fires it again — once.
func TestConditionalBoundaryLatchSurvivesRecovery(t *testing.T) {
	dir := t.TempDir()
	cp, work, notified, _ := buildRepeatingBoundary(t, 124)
	jobType := cp.ServiceTask(cp.Node(work).Detail).JobType

	h1 := openHarness(t, dir)
	p1 := engine.New(1, h1.log, h1.store, &manualClock{})
	p1.Deploy(cp)
	if err := p1.Recover(); err != nil {
		t.Fatalf("Recover 1: %v", err)
	}
	p1.CreateInstance(cp.Key)
	if err := p1.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	conditionalStep(t, p1, boolVar("flag", true))
	if got := elementVisits(t, h1.store, cp.Key)[notified]; got != 1 {
		t.Fatalf("before the restart: notified visits = %d, want 1", got)
	}
	h1.close(t)

	log2, err := wal.Open(wal.Options{Dir: filepath.Join(dir, "wal")})
	if err != nil {
		t.Fatalf("wal.Open 2: %v", err)
	}
	store2, err := state.Open(filepath.Join(dir, "state2"))
	if err != nil {
		t.Fatalf("state.Open 2: %v", err)
	}
	defer func() { _ = store2.Close(); _ = log2.Close() }()
	p2 := engine.New(1, log2, store2, &manualClock{})
	p2.Deploy(cp)
	if err := p2.Recover(); err != nil {
		t.Fatalf("Recover 2 (replay): %v", err)
	}
	if got := elementVisits(t, store2, cp.Key)[notified]; got != 1 {
		t.Fatalf("after replay: notified visits = %d, want 1", got)
	}

	conditionalStep(t, p2, boolVar("other", true))
	if got := elementVisits(t, store2, cp.Key)[notified]; got != 1 {
		t.Fatalf("a write while still true after the restart: notified visits = %d, want 1 (the latch was lost)", got)
	}
	conditionalStep(t, p2, boolVar("flag", false))
	conditionalStep(t, p2, boolVar("flag", true))
	if got := elementVisits(t, store2, cp.Key)[notified]; got != 2 {
		t.Fatalf("false then true after the restart: notified visits = %d, want 2", got)
	}
	if jobGone(t, store2, jobType) {
		t.Fatal("the host job is gone after the restart")
	}
}

// TestConditionalBoundaryLatchClearedBeforeRestartFiresAfter: a latch cleared before a restart
// stays cleared, so the first true after it fires.
func TestConditionalBoundaryLatchClearedBeforeRestartFiresAfter(t *testing.T) {
	dir := t.TempDir()
	cp, _, notified, _ := buildRepeatingBoundary(t, 125)

	h1 := openHarness(t, dir)
	p1 := engine.New(1, h1.log, h1.store, &manualClock{})
	p1.Deploy(cp)
	if err := p1.Recover(); err != nil {
		t.Fatalf("Recover 1: %v", err)
	}
	p1.CreateInstance(cp.Key)
	if err := p1.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	conditionalStep(t, p1, boolVar("flag", true))
	conditionalStep(t, p1, boolVar("flag", false))
	h1.close(t)

	log2, err := wal.Open(wal.Options{Dir: filepath.Join(dir, "wal")})
	if err != nil {
		t.Fatalf("wal.Open 2: %v", err)
	}
	store2, err := state.Open(filepath.Join(dir, "state2"))
	if err != nil {
		t.Fatalf("state.Open 2: %v", err)
	}
	defer func() { _ = store2.Close(); _ = log2.Close() }()
	p2 := engine.New(1, log2, store2, &manualClock{})
	p2.Deploy(cp)
	if err := p2.Recover(); err != nil {
		t.Fatalf("Recover 2 (replay): %v", err)
	}
	conditionalStep(t, p2, boolVar("flag", true))
	if got := elementVisits(t, store2, cp.Key)[notified]; got != 2 {
		t.Fatalf("true after a restart with the latch cleared: notified visits = %d, want 2", got)
	}
}
