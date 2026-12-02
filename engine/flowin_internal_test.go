package engine

import (
	"math/rand/v2"
	"testing"

	"github.com/pblumer/atlas/model"
)

// Every TokenEntering answer in the engine's tests is checked against a scan of
// the queue, so the suite as a whole proves the flow index.
func init() { verifyFlowIndex = true }

// TestFlowIndexAgreesWithAScanOfTheQueue drives the flow index through the same
// calls processBatch makes — commands appended between batches and in the middle
// of one, batches that consume part of the queue, followups, the
// terminated-instance filter, a batch that fails before it is installed, and a
// queue restored by recovery — and asks after every step whether a token is
// entering each scope, comparing the answer with a scan.
//
// The suite's processes rarely leave a token entering a scope across a batch
// boundary, so without this the counts carried from one batch to the next would
// be checked almost only where they are zero.
func TestFlowIndexAgreesWithAScanOfTheQueue(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	cmd := func() Command {
		intent := model.IntentActivating
		if r.IntN(4) == 0 {
			intent = model.IntentCompleting
		}
		return Command{
			ValueType: model.VTElementInstance,
			Intent:    intent,
			Value: inflightValue{element: model.ElementInstanceValue{
				ProcessInstanceKey: uint64(1 + r.IntN(3)),
				FlowScopeKey:       uint64(1 + r.IntN(6)),
				SourceFlowId:       int32(r.IntN(3) - 1),
			}},
		}
	}
	p := &Processor{}
	check := func(step string) {
		t.Helper()
		for scope := uint64(1); scope <= 6; scope++ {
			want := activationEntering(p.queue[p.batchPos+1:], scope) || activationEntering(p.followups, scope)
			if got := p.flowIn.entering(p.queue, p.followups, p.batchPos, scope); got != want {
				t.Fatalf("%s: scope %d entering = %v, the queue says %v", step, scope, got, want)
			}
		}
	}
	for round := range 3000 {
		for range r.IntN(4) {
			p.queue = append(p.queue, cmd())
		}
		if round%97 == 96 {
			// Recovery: the queue comes back from the continuation as a new slice.
			p.queue = append([]Command(nil), p.queue...)
			p.flowIn.reset()
		}
		p.followups = p.followups[:0]
		p.terminatedThisBatch = nil
		if r.IntN(5) == 0 {
			p.terminatedThisBatch = map[uint64]struct{}{uint64(1 + r.IntN(3)): {}}
		}
		p.flowIn.beginBatch(p.queue)
		n := 0
		if len(p.queue) > 0 {
			n = 1 + r.IntN(len(p.queue))
		}
		for i := range n {
			p.batchPos = i
			p.flowIn.consume(p.queue, i)
			for range r.IntN(3) {
				p.followups = append(p.followups, cmd())
			}
			if r.IntN(20) == 0 {
				p.queue = append(p.queue, cmd()) // a handler enqueuing directly
			}
			check("in a batch")
		}
		if r.IntN(10) == 0 {
			continue // the batch failed before its queue was installed
		}
		p.advanceQueue(n)
		p.batchPos = -1
		check("after installing")
	}
}
