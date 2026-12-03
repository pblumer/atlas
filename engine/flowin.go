package engine

import "github.com/pblumer/atlas/model"

// flowIndex counts the flow activations still queued, by the scope they enter, so
// that [ProcessingContext.TokenEntering] answers without scanning the queue.
//
// The scan it replaces read every command after the one being processed. A scope
// asks the question each time its last active child completes, and a parallel
// multi-instance body of N iterations keeps O(N) commands queued while its
// iterations finish one by one, so completing them cost O(N²) in total: about a
// second for 16,000 iterations, growing fourfold with every doubling.
//
// The counts are a pure function of the queue, the batch position and the
// followups, which is why they need no persistence and no replay: they are
// rebuilt from the restored queue after a recovery like anything else derived
// from it (ADR-0271). They are kept in three parts that change at different
// times:
//
//   - queued counts queue[:counted]. Commands outside a batch only ever append to
//     the queue, so the part beyond counted is folded in when the next batch
//     starts; the queue is replaced only when a batch is installed, which applies
//     next, and on recovery, which recounts.
//   - consumed counts the commands of the counted part this batch has taken up,
//     so queued minus consumed is what TokenEntering used to scan.
//   - followups counts this batch's followups, folded in as they are appended.
//
// A command appended to the queue in the middle of a batch is past counted until
// the batch is installed; TokenEntering still scans that tail, which is empty
// unless a handler enqueues directly.
type flowIndex struct {
	queued        map[uint64]int32
	counted       int
	consumed      map[uint64]int32
	followups     map[uint64]int32
	followupsSeen int
	// next is the change installing the batch's queue makes to queued, built with
	// the queue itself so the two cannot disagree.
	next map[uint64]int32
}

// verifyFlowIndex makes every TokenEntering answer checked against a scan of the
// queue. The engine's internal tests switch it on, so the whole suite proves the
// index rather than the one test that measures its speed.
var verifyFlowIndex bool

// flowActivationScope reports the scope a command carries a token into over a
// sequence flow, and whether it is such a command at all. Only a flow's activation
// counts — one with SourceFlowId >= 0; an armed boundary, an event-subprocess
// trigger, a compensation handler or an ad-hoc activity is entered some other way.
func flowActivationScope(cmd *Command) (uint64, bool) {
	if cmd.ValueType == model.VTElementInstance && cmd.Intent == model.IntentActivating &&
		cmd.Value.element.SourceFlowId >= 0 {
		return cmd.Value.element.FlowScopeKey, true
	}
	return 0, false
}

// addFlows adds the flow activations among cmds to m, times sign.
func addFlows(m map[uint64]int32, cmds []Command, sign int32) {
	for i := range cmds {
		if scope, ok := flowActivationScope(&cmds[i]); ok {
			m[scope] += sign
		}
	}
}

// beginBatch folds in what was appended to the queue since the last batch and
// starts the batch's own counts.
func (f *flowIndex) beginBatch(queue []Command) {
	f.ensure()
	f.distrustShrunk(queue)
	addFlows(f.queued, queue[f.counted:], 1)
	f.counted = len(queue)
	clear(f.consumed)
	clear(f.followups)
	f.followupsSeen = 0
}

// ensure makes the maps the first time they are needed, once per processor.
func (f *flowIndex) ensure() {
	if f.queued == nil {
		f.queued = make(map[uint64]int32)
		f.consumed = make(map[uint64]int32)
		f.followups = make(map[uint64]int32)
		f.next = make(map[uint64]int32)
	}
}

// distrustShrunk recounts from nothing when the queue is shorter than the part
// already counted: it was replaced without being installed, and a prefix that no
// longer exists says nothing about the one that does.
func (f *flowIndex) distrustShrunk(queue []Command) {
	if f.counted > len(queue) {
		clear(f.queued)
		f.counted = 0
	}
}

// consume records that the batch takes up queue[i].
func (f *flowIndex) consume(queue []Command, i int) {
	if i >= f.counted {
		return
	}
	if scope, ok := flowActivationScope(&queue[i]); ok {
		f.consumed[scope]++
	}
}

// catchUpFollowups folds in the followups appended since the last call.
func (f *flowIndex) catchUpFollowups(followups []Command) {
	if f.followupsSeen > len(followups) {
		// A new list, not a longer one.
		clear(f.followups)
		f.followupsSeen = 0
	}
	addFlows(f.followups, followups[f.followupsSeen:], 1)
	f.followupsSeen = len(followups)
}

// reset forgets the queue, for a queue replaced wholesale by recovery.
func (f *flowIndex) reset() {
	clear(f.queued)
	f.counted = 0
}

// entering reports whether a flow activation into scope is still queued after
// position batchPos, or among the followups.
func (f *flowIndex) entering(queue, followups []Command, batchPos int, scope uint64) bool {
	if f.queued[scope]-f.consumed[scope] > 0 {
		return true
	}
	if from := max(f.counted, batchPos+1); from < len(queue) && activationEntering(queue[from:], scope) {
		return true
	}
	f.catchUpFollowups(followups)
	return f.followups[scope] > 0
}

// planInstall starts the change to queued for a batch that consumed n commands and
// leaves the rest of queue in place: the consumed counted commands go, the
// uncounted tail and the followups come in. dropped then takes out what the
// terminated-instance filter removes.
func (f *flowIndex) planInstall(queue, followups []Command, n int) {
	f.ensure()
	f.distrustShrunk(queue)
	clear(f.next)
	for scope, c := range f.consumed {
		f.next[scope] -= c
	}
	addFlows(f.next, queue[max(n, f.counted):], 1)
	f.catchUpFollowups(followups)
	for scope, c := range f.followups {
		f.next[scope] += c
	}
}

// dropped takes a command the terminated-instance filter removed out of the plan.
func (f *flowIndex) dropped(cmd *Command) {
	if scope, ok := flowActivationScope(cmd); ok {
		f.next[scope]--
	}
}

// install applies the plan to the queue now live.
func (f *flowIndex) install(queue []Command) {
	for scope, c := range f.next {
		if v := f.queued[scope] + c; v > 0 {
			f.queued[scope] = v
		} else {
			delete(f.queued, scope)
		}
	}
	f.counted = len(queue)
	// The batch's consumed commands and followups are now part of queued; whatever
	// runs next counts its own.
	clear(f.consumed)
	clear(f.followups)
	f.followupsSeen = 0
}
