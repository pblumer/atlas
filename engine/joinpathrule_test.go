package engine_test

import (
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
)

// ADR-0572: the inclusive join fires by OMG BPMN 2.0.2 Table 13.3's path rule. A token
// holds the join back only if it can reach an incoming flow without a token and none with
// one; a token that could also arrive on an occupied flow belongs to a later activation.

// pathRuleProcess builds start → inclusive split → a (script) → join, and → x (service
// task "x") → exclusive route, whose default goes to a and whose other flow goes to b
// (script) → join. The split's flow to b is false, so only a and x start. toB makes the
// route's flow to b true, so x's token goes to b instead of a.
func pathRuleProcess(t *testing.T, toB bool) (*compiler.CompiledProcess, int32) {
	t.Helper()
	b := compiler.NewBuilder(defKey, "join-path-rule", 1)
	start := b.AddStartEvent()
	split := b.AddInclusiveGateway()
	a := b.AddScriptTask(mustCompile(t, `1`), "a")
	bb := b.AddScriptTask(mustCompile(t, `2`), "b")
	x := b.AddServiceTask("x", 3)
	route := b.AddExclusiveGateway()
	join := b.AddInclusiveGateway()
	after := b.AddServiceTask("after", 3)
	b.Connect(start, split)
	b.Connect(split, a)
	b.Connect(split, x)
	b.SetFlowCondition(b.Connect(split, bb), mustCompile(t, "false"))
	b.Connect(x, route)
	b.SetFlowDefault(b.Connect(route, a))
	cond := "false"
	if toB {
		cond = "true"
	}
	b.SetFlowCondition(b.Connect(route, bb), mustCompile(t, cond))
	b.Connect(a, join)
	b.Connect(bb, join)
	b.Connect(join, after)
	b.Connect(after, b.AddEndEvent())
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return cp, cp.ServiceTask(cp.Node(after).Detail).JobType
}

// TestInclusiveJoinFiresForATokenThatCanAlsoReachAnOccupiedFlow: a is at the join at
// once; x can still reach the occupied flow from a and the empty one from b. Under Table
// 13.3 x does not block, so the join fires for a without waiting for x. Before ADR-0572
// it waited, because x can reach the join at all.
func TestInclusiveJoinFiresForATokenThatCanAlsoReachAnOccupiedFlow(t *testing.T) {
	cp, afterJob := pathRuleProcess(t, false)
	h, p := startRecheck(t, cp)
	defer h.close(t)
	if n := len(activatableJobs(t, h.store, afterJob)); n != 1 {
		t.Fatalf("while x waits: %d after jobs, want 1 (the join fired for a)", n)
	}
	// x goes to a: a second activation on the same flow, a second firing.
	completeTask(t, h, p, cp, "x")
	if n := len(activatableJobs(t, h.store, afterJob)); n != 2 {
		t.Fatalf("after x: %d after jobs, want 2", n)
	}
}

// TestInclusiveJoinFiresAgainForATokenThatTakesTheEmptyFlow: as above, but x's token goes
// to b. The join already fired for a, so b's token is a second activation of its own and
// fires the join again. Before ADR-0572 the join waited and fired once for both.
func TestInclusiveJoinFiresAgainForATokenThatTakesTheEmptyFlow(t *testing.T) {
	cp, afterJob := pathRuleProcess(t, true)
	h, p := startRecheck(t, cp)
	defer h.close(t)
	if n := len(activatableJobs(t, h.store, afterJob)); n != 1 {
		t.Fatalf("while x waits: %d after jobs, want 1", n)
	}
	completeTask(t, h, p, cp, "x")
	if n := len(activatableJobs(t, h.store, afterJob)); n != 2 {
		t.Fatalf("after x went to b: %d after jobs, want 2 (a second firing for b)", n)
	}
}

// TestInclusiveJoinRetestsTheRuleBetweenFirings pins the firing loop's re-test. Two
// tokens wait on the flow from mergeA. When b1's token arrives on the flow from mergeB,
// both flows are occupied and the join fires once. That firing leaves the flow from mergeB
// empty, and t, which can reach only that flow, now blocks: the surplus token waits for t
// instead of firing alone. Without the re-test the loop fired it at once.
//
//	start → fork ⇉ s1, s2 → mergeA ─→ join → after
//	             ⇉ b1, t  → mergeB ─↗
func TestInclusiveJoinRetestsTheRuleBetweenFirings(t *testing.T) {
	b := compiler.NewBuilder(defKey, "join-retest", 1)
	start := b.AddStartEvent()
	fork := b.AddParallelGateway()
	s1, s2 := b.AddScriptTask(mustCompile(t, `1`), "s1"), b.AddScriptTask(mustCompile(t, `2`), "s2")
	b1, tt := b.AddServiceTask("b1", 3), b.AddServiceTask("t", 3)
	mergeA, mergeB := b.AddExclusiveGateway(), b.AddExclusiveGateway()
	join := b.AddInclusiveGateway()
	after := b.AddServiceTask("after", 3)
	b.Connect(start, fork)
	for _, n := range []int32{s1, s2, b1, tt} {
		b.Connect(fork, n)
	}
	b.Connect(s1, mergeA)
	b.Connect(s2, mergeA)
	b.Connect(b1, mergeB)
	b.Connect(tt, mergeB)
	b.Connect(mergeA, join)
	b.Connect(mergeB, join)
	b.Connect(join, after)
	b.Connect(after, b.AddEndEvent())
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	afterJob := cp.ServiceTask(cp.Node(after).Detail).JobType

	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p := engine.New(1, h.log, h.store, &manualClock{})
	p.Deploy(cp)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.CreateInstance(cp.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	pi := model.NewKey(1, 1)
	if n := len(activatableJobs(t, h.store, afterJob)); n != 0 {
		t.Fatalf("with b1 and t pending: %d after jobs, want 0", n)
	}
	if n := liveOnNode(t, h, pi, join); n != 2 {
		t.Fatalf("%d tokens parked on the join, want 2 (s1 and s2)", n)
	}
	completeTask(t, h, p, cp, "b1")
	if n := len(activatableJobs(t, h.store, afterJob)); n != 1 {
		t.Fatalf("after b1: %d after jobs, want 1 (one firing; the surplus waits for t)", n)
	}
	if n := liveOnNode(t, h, pi, join); n != 1 {
		t.Fatalf("after b1: %d tokens parked on the join, want 1", n)
	}
	completeTask(t, h, p, cp, "t")
	if n := len(activatableJobs(t, h.store, afterJob)); n != 2 {
		t.Fatalf("after t: %d after jobs, want 2", n)
	}
	if n := liveOnNode(t, h, pi, join); n != 0 {
		t.Fatalf("after t: %d tokens parked on the join, want 0", n)
	}
}
