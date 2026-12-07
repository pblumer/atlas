package engine_test

import (
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
)

// adHocBeforeTask builds start → ad-hoc{inner} → service task "after" → end, where inner adds
// the contained activities. A second completion of the ad-hoc would put a second token on
// "after", which shows as a second activatable job: that is what these tests count.
func adHocBeforeTask(t *testing.T, key uint64, id string, d compiler.AdHocDetail,
	inner func(bl *compiler.Builder)) (cp *compiler.CompiledProcess, after, end int32) {
	t.Helper()
	bl := compiler.NewBuilder(key, id, 1)
	start := bl.AddStartEvent()
	adhoc := bl.AddAdHocSubProcess(d)
	after = bl.AddServiceTask("after", 3)
	end = bl.AddEndEvent()
	bl.Connect(start, adhoc)
	bl.Connect(adhoc, after)
	bl.Connect(after, end)
	bl.PushScope(adhoc)
	inner(bl)
	bl.PopScope()
	cp, err := bl.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return cp, after, end
}

func startAdHocInstance(t *testing.T, h *harness, cp *compiler.CompiledProcess) *engine.Processor {
	t.Helper()
	p := engine.New(1, h.log, h.store, &manualClock{})
	p.Deploy(cp)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.CreateInstance(cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	return p
}

// finishAfter checks that exactly one token reached "after", completes it, and checks that
// the instance ends with one visit of the end event.
func finishAfter(t *testing.T, h *harness, p *engine.Processor, cp *compiler.CompiledProcess, after, end int32) {
	t.Helper()
	afterType := cp.ServiceTask(cp.Node(after).Detail).JobType
	if jobs := activatableJobs(t, h.store, afterType); len(jobs) != 1 {
		t.Fatalf("jobs on the task after the ad-hoc = %d, want 1 (the ad-hoc completes once)", len(jobs))
	}
	p.CompleteJob(singleActivatableJob(t, h.store, afterType))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (after): %v", err)
	}
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("at the end: process=%d element=%d, want 0 and 0", pi, ei)
	}
	if v := elementVisits(t, h.store, cp.Key)[end]; v != 1 {
		t.Errorf("end visits = %d, want 1", v)
	}
}

// TestAdHocConditionTrueOnItsOnlyActivityCompletesOnce: the completion condition becomes true
// with the completion of the only activity running. That completion drains the scope, which
// completes the ad-hoc; the completion checkpoint must not complete it a second time
// (ADR-0138).
func TestAdHocConditionTrueOnItsOnlyActivityCompletesOnce(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	var a int32
	cp, after, end := adHocBeforeTask(t, 210, "adhoc-once-single", compiler.AdHocDetail{
		CompletionCondition: mustCompile(t, "done"), CancelRemaining: true,
	}, func(bl *compiler.Builder) { a = bl.AddServiceTask("ta", 3) })
	p := startAdHocInstance(t, h, cp)

	p.CompleteJob(singleActivatableJob(t, h.store, cp.ServiceTask(cp.Node(a).Detail).JobType), boolVar("done", true))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (a): %v", err)
	}
	finishAfter(t, h, p, cp, after, end)
}

// TestAdHocConditionTrueOnTheLastOfTwoCompletesOnce: the same with two activities, the
// condition becoming true on the second to complete.
func TestAdHocConditionTrueOnTheLastOfTwoCompletesOnce(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	var a, b int32
	cp, after, end := adHocBeforeTask(t, 211, "adhoc-once-last", compiler.AdHocDetail{
		CompletionCondition: mustCompile(t, "done"), CancelRemaining: true,
	}, func(bl *compiler.Builder) {
		a = bl.AddServiceTask("ta", 3)
		b = bl.AddServiceTask("tb", 3)
	})
	p := startAdHocInstance(t, h, cp)

	p.CompleteJob(singleActivatableJob(t, h.store, cp.ServiceTask(cp.Node(b).Detail).JobType), boolVar("done", false))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (b): %v", err)
	}
	p.CompleteJob(singleActivatableJob(t, h.store, cp.ServiceTask(cp.Node(a).Detail).JobType), boolVar("done", true))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (a): %v", err)
	}
	finishAfter(t, h, p, cp, after, end)
}

// TestAdHocConditionTrueStartsNoInnerSuccessor: an activity whose completion makes the
// condition true hands its token to an inner successor. The ad-hoc "completes without
// executing further inner Activities" (BPMN 2.0.2 clause 13.3.5): the successor is not
// started, the other running activity is cancelled, and the ad-hoc completes once
// (ADR-0138).
func TestAdHocConditionTrueStartsNoInnerSuccessor(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	var a, a2, b int32
	cp, after, end := adHocBeforeTask(t, 212, "adhoc-once-successor", compiler.AdHocDetail{
		CompletionCondition: mustCompile(t, "done"), CancelRemaining: true,
	}, func(bl *compiler.Builder) {
		a = bl.AddServiceTask("ta", 3)
		a2 = bl.AddServiceTask("ta2", 3)
		b = bl.AddServiceTask("tb", 3)
		bl.Connect(a, a2)
	})
	p := startAdHocInstance(t, h, cp)

	p.CompleteJob(singleActivatableJob(t, h.store, cp.ServiceTask(cp.Node(a).Detail).JobType), boolVar("done", true))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (a): %v", err)
	}
	if v := elementVisits(t, h.store, cp.Key)[a2]; v != 0 {
		t.Errorf("inner successor visits = %d, want 0 (no further inner activity after the condition held)", v)
	}
	if !jobGone(t, h.store, cp.ServiceTask(cp.Node(b).Detail).JobType) {
		t.Error("the other running activity was not cancelled")
	}
	finishAfter(t, h, p, cp, after, end)
}

// TestAdHocConditionTrueWithoutCancelStartsNoInnerSuccessor: with
// cancelRemainingInstances="false" the running activity is left to finish, but the inner
// successor of the activity that made the condition true is still not started; the ad-hoc
// completes once, when the running activity is done (ADR-0138).
func TestAdHocConditionTrueWithoutCancelStartsNoInnerSuccessor(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	var a, a2, b int32
	cp, after, end := adHocBeforeTask(t, 213, "adhoc-once-nocancel", compiler.AdHocDetail{
		CompletionCondition: mustCompile(t, "done"), CancelRemaining: false,
	}, func(bl *compiler.Builder) {
		a = bl.AddServiceTask("ta", 3)
		a2 = bl.AddServiceTask("ta2", 3)
		b = bl.AddServiceTask("tb", 3)
		bl.Connect(a, a2)
	})
	p := startAdHocInstance(t, h, cp)

	p.CompleteJob(singleActivatableJob(t, h.store, cp.ServiceTask(cp.Node(a).Detail).JobType), boolVar("done", true))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (a): %v", err)
	}
	if v := elementVisits(t, h.store, cp.Key)[a2]; v != 0 {
		t.Errorf("inner successor visits = %d, want 0 (no further inner activity after the condition held)", v)
	}
	bType := cp.ServiceTask(cp.Node(b).Detail).JobType
	if jobGone(t, h.store, bType) {
		t.Fatal("the running activity was cancelled although cancelRemainingInstances is false")
	}
	p.CompleteJob(singleActivatableJob(t, h.store, bType), boolVar("done", true))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (b): %v", err)
	}
	finishAfter(t, h, p, cp, after, end)
}

// TestAdHocConditionTrueOnItsOnlyActivityWithSuccessorCompletesOnce: the only running
// activity makes the condition true and hands its token to an inner successor; the scope has
// not drained (a token is on its way in), the successor is dropped, and the ad-hoc completes
// once.
func TestAdHocConditionTrueOnItsOnlyActivityWithSuccessorCompletesOnce(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	var a, a2 int32
	for _, cancel := range []bool{true, false} {
		key := uint64(214)
		if !cancel {
			key = 215
		}
		cp, after, end := adHocBeforeTask(t, key, "adhoc-once-single-successor", compiler.AdHocDetail{
			CompletionCondition: mustCompile(t, "done"), CancelRemaining: cancel,
		}, func(bl *compiler.Builder) {
			a = bl.AddServiceTask("ta", 3)
			a2 = bl.AddServiceTask("ta2", 3)
			bl.Connect(a, a2)
		})
		p := startAdHocInstance(t, h, cp)
		p.CompleteJob(singleActivatableJob(t, h.store, cp.ServiceTask(cp.Node(a).Detail).JobType), boolVar("done", true))
		if err := p.RunUntilIdle(); err != nil {
			t.Fatalf("cancel=%v: RunUntilIdle (a): %v", cancel, err)
		}
		if v := elementVisits(t, h.store, cp.Key)[a2]; v != 0 {
			t.Errorf("cancel=%v: inner successor visits = %d, want 0", cancel, v)
		}
		finishAfter(t, h, p, cp, after, end)
	}
}
