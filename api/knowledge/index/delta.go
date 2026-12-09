package index

import (
	"sync"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/native"
)

// change is one durable native write, in commit order: a statement, or a verdict
// on one. Replaying a change that a snapshot already holds changes nothing, so a
// rebuild can replay every change logged since it started reading.
type change struct {
	assertion *native.Assertion
	verified  native.ID
	verdict   native.Verification
}

// patch sets an asserted edge's verification and, when non-zero, its superseded-at.
type patch struct {
	assertion    native.ID
	verification native.Verification
	supersededAt int64
	prev         int32 // the previous patch of the same assertion, or -1
}

type deltaEdge struct {
	edgeRec
	prevOut, prevIn int32 // the previous delta edge of the same endpoint, or -1
}

// delta is the append-only part over one snapshot. Its slices only grow, and an
// element never changes once appended, so a pin reads the prefix it captured
// without a lock. Its maps point at the newest element; a pin follows the chain
// back to the first element inside its prefix, under the read lock.
type delta struct {
	snap *Snapshot

	mu          sync.RWMutex
	nodes       []nodeRec // Ref len(snap.nodes)+i
	byID        map[graphmodel.ID]Ref
	edges       []deltaEdge
	outHead     map[Ref]int32
	inHead      map[Ref]int32
	byAssertion map[native.ID]bool
	patches     []patch
	patchHead   map[native.ID]int32
	changes     int
}

func newDelta(s *Snapshot) *delta {
	return &delta{
		snap: s, byID: map[graphmodel.ID]Ref{},
		outHead: map[Ref]int32{}, inHead: map[Ref]int32{},
		byAssertion: map[native.ID]bool{}, patchHead: map[native.ID]int32{},
	}
}

// apply appends one change. The caller holds the index's write lock.
func (d *delta) apply(c change) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.changes++
	if c.assertion == nil {
		d.patch(c.verified, c.verdict, 0)
		return
	}
	a := c.assertion
	if !d.snap.byAssertion[a.ID] && !d.byAssertion[a.ID] {
		es, _ := assertionEdges(*a)
		for _, e := range es {
			d.add(e)
		}
	}
	if !a.Supersedes.IsZero() {
		d.patch(a.Supersedes, native.VerificationSuperseded, a.RecordedAt)
	}
}

func (d *delta) ref(id graphmodel.ID) Ref {
	if r, ok := d.snap.byID[id]; ok {
		return r
	}
	if r, ok := d.byID[id]; ok {
		return r
	}
	r := Ref(len(d.snap.nodes) + len(d.nodes))
	d.nodes = append(d.nodes, nodeRec{id: id, state: namedState(id)})
	d.byID[id] = r
	return r
}

func (d *delta) add(e pendingEdge) {
	rec := edgeRec{from: d.ref(e.from), to: d.ref(e.to), kind: e.kind, attrs: e.attrs, assertion: e.assertion}
	i := int32(len(d.edges))
	d.edges = append(d.edges, deltaEdge{edgeRec: rec, prevOut: head(d.outHead, rec.from), prevIn: head(d.inHead, rec.to)})
	d.outHead[rec.from], d.inHead[rec.to] = i, i
	d.byAssertion[e.assertion] = true
}

func (d *delta) patch(id native.ID, v native.Verification, supersededAt int64) {
	i := int32(len(d.patches))
	d.patches = append(d.patches, patch{assertion: id, verification: v, supersededAt: supersededAt, prev: head(d.patchHead, id)})
	d.patchHead[id] = i
}

func head[K comparable](m map[K]int32, k K) int32 {
	if i, ok := m[k]; ok {
		return i
	}
	return -1
}
