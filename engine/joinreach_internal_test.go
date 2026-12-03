package engine

import (
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/model"
)

// TestTokenBlocksJoinReadsOnlyActivations pins what an inclusive join counts as
// "a token still in flight". The scan walks the rest of the batch's queue and the
// followups generated so far, and those hold every kind of command — a job
// completion, a timer firing, a message. Only an element *activation* carries a
// token toward a node; everything else has a zero element payload, and reading it
// as one would let an unrelated command hold a join open forever.
//
// It also checks the scope filter on the same scan: an activation for a sibling
// execution of the same subprocess is on the same node ids and can never arrive
// here (ADR-0277).
func TestTokenBlocksJoinReadsOnlyActivations(t *testing.T) {
	s := openStore(t)
	p := &Processor{store: s, clock: &wbClock{}}
	tx := s.NewTransaction()
	defer tx.Close()
	c := &ProcessingContext{p: p, tx: tx}

	// The reach set comes from a real compiled join rather than a hand-built map: it
	// is computed at compile time now, and a test that made its own would stop
	// exercising the pairing this function depends on
	// (ADR-0279).
	b := compiler.NewBuilder(1, "reach", 1)
	st := b.AddStartEvent()
	split := b.AddInclusiveGateway()
	one, two := b.AddTask(), b.AddTask()
	join := b.AddInclusiveGateway()
	end := b.AddEndEvent()
	b.Connect(st, split)
	b.Connect(split, one)
	b.Connect(split, two)
	b.Connect(one, join)
	b.Connect(two, join)
	b.Connect(join, end)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	reach := cp.IncomingReach(join)
	upstream := one
	open := []bool{false, false} // no flow has its token yet

	const proc, scope, sibling = uint64(1), uint64(10), uint64(20)
	p.batchPos = -1 // so queue[batchPos+1:] is the whole queue

	activation := func(scopeKey uint64, node int32) Command {
		return Command{
			ValueType: model.VTElementInstance,
			Intent:    model.IntentActivating,
			Value: inflightValue{element: model.ElementInstanceValue{
				ProcessInstanceKey: proc, FlowScopeKey: scopeKey, ElementId: node,
			}},
		}
	}

	p.queue = []Command{{ValueType: model.VTJob, Intent: model.IntentJobCompleted, Key: 99}}
	if c.TokenBlocksJoin(proc, scope, join, reach, open) {
		t.Error("a queued job completion was read as a token in flight")
	}

	p.queue = []Command{activation(sibling, upstream)}
	if c.TokenBlocksJoin(proc, scope, join, reach, open) {
		t.Error("an activation in a sibling scope was read as a token that can arrive here")
	}

	p.queue = nil
	p.followups = []Command{activation(scope, upstream)}
	if !c.TokenBlocksJoin(proc, scope, join, reach, open) {
		t.Error("an activation upstream in this scope was not seen")
	}
}

// TestTokenBlocksJoinIsPerFlow pins Table 13.3's per-flow rule on the in-flight half of
// TokenBlocksJoin (ADR-0572): a token blocks only if it reaches a flow without a token and
// none with one, and the join's own activation blocks only on a flow without a token.
func TestTokenBlocksJoinIsPerFlow(t *testing.T) {
	s := openStore(t)
	p := &Processor{store: s, clock: &wbClock{}}
	tx := s.NewTransaction()
	defer tx.Close()
	c := &ProcessingContext{p: p, tx: tx}

	// start → split → one, two; one → choice → (back to one's join flow) or two;
	// two → join; one → join. A token on choice reaches both flows.
	b := compiler.NewBuilder(1, "per-flow", 1)
	st := b.AddStartEvent()
	split := b.AddInclusiveGateway()
	one, two := b.AddTask(), b.AddTask()
	choice := b.AddExclusiveGateway()
	join := b.AddInclusiveGateway()
	end := b.AddEndEvent()
	b.Connect(st, split)
	b.Connect(split, one)
	b.Connect(split, choice)
	b.Connect(choice, one)
	b.Connect(choice, two)
	fromOne := b.Connect(one, join)
	fromTwo := b.Connect(two, join)
	b.Connect(join, end)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	reach := cp.IncomingReach(join)
	satisfied := make([]bool, len(reach))
	for i, fr := range reach {
		satisfied[i] = fr.Flow == fromOne // a token waits on the flow from one
	}

	const proc, scope = uint64(1), uint64(10)
	p.batchPos = -1
	activation := func(node, flow int32) Command {
		return Command{
			ValueType: model.VTElementInstance,
			Intent:    model.IntentActivating,
			Value: inflightValue{element: model.ElementInstanceValue{
				ProcessInstanceKey: proc, FlowScopeKey: scope, ElementId: node, SourceFlowId: flow,
			}},
		}
	}
	cases := []struct {
		name  string
		cmd   Command
		block bool
	}{
		{"a token that reaches only the empty flow", activation(two, -1), true},
		{"a token that reaches only the occupied flow", activation(one, -1), false},
		{"a token that reaches both flows", activation(choice, -1), false},
		{"the join's own activation on the empty flow", activation(join, fromTwo), true},
		{"the join's own activation on the occupied flow", activation(join, fromOne), false},
		{"a token downstream of the join", activation(end, -1), false},
	}
	for _, tc := range cases {
		p.queue = []Command{tc.cmd}
		if got := c.TokenBlocksJoin(proc, scope, join, reach, satisfied); got != tc.block {
			t.Errorf("%s: blocks = %v, want %v", tc.name, got, tc.block)
		}
	}
	// With every flow satisfied, nothing can be waited for.
	p.queue = []Command{activation(two, -1)}
	if c.TokenBlocksJoin(proc, scope, join, reach, []bool{true, true}) {
		t.Error("a join with a token on every flow was held back")
	}
}
