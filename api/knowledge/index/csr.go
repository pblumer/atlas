// Package index is the knowledge engine's derived traversal index (ADR-0588 §3,
// ADR-0589 §5–§7): an immutable CSR/CSC snapshot built from the owners'
// [Source]s and the native store, with per-kind degree statistics and name and
// identity token postings, plus an append-only delta for native writes and
// verification changes. A background rebuild swaps in a new snapshot.
//
// The index carries the filters, not the facts. For an asserted edge it keeps
// verification, valid interval, recorded time and superseded-at; it holds no literal
// and no text beyond the tokens a name search needs. It is never a source of truth,
// and it never decides visibility: the query asks objectauth about what it walks
// (ADR-0587). A query pins one snapshot and one delta length ([Index.Pin]), so what
// it reads does not change while it runs.
//
// It imports nothing of package api, engine or state (ADR-0590).
package index

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/native"
)

// Errors of the index.
var (
	// ErrNotBuilt: no snapshot has been built yet. The knowledge routes answer 503.
	ErrNotBuilt = errors.New("index: not built yet")
	// ErrUnknownEdgeKind: an edge kind the catalogue does not declare.
	ErrUnknownEdgeKind = errors.New("index: undeclared edge kind")
	// ErrForbiddenEdge: an owner reported an edge between kinds its kind does not join.
	ErrForbiddenEdge = errors.New("index: edge between kinds its kind does not join")
	// ErrMalformedNode: an owner reported a node whose id has no declared kind.
	ErrMalformedNode = errors.New("index: node of no declared kind")
)

// Ref is a node's position in one pinned view. It is meaningful only with the
// [Pin] that returned it.
type Ref int32

// Attrs are an edge's filter attributes (ADR-0589 §5). An edge of an owner carries
// the zero value: it is a current fact with no verification.
type Attrs struct {
	Verification native.Verification
	ValidFrom    int64
	ValidTo      int64
	RecordedAt   int64
	SupersededAt int64 // the recorded time of the superseding statement; 0 while live
}

// Mask is a set of edge kinds, by their position in the catalogue.
type Mask uint32

// AllKinds is every declared edge kind.
var AllKinds Mask = 1<<len(edgeKinds) - 1

var (
	edgeKinds = graphmodel.EdgeKinds()
	edgeOrd   = func() map[string]uint8 {
		m := make(map[string]uint8, len(edgeKinds))
		for i, e := range edgeKinds {
			m[e.Name] = uint8(i)
		}
		return m
	}()
)

// MaskOf returns the mask of the named edge kinds. It refuses an undeclared one.
func MaskOf(names ...string) (Mask, error) {
	var m Mask
	for _, n := range names {
		o, ok := edgeOrd[n]
		if !ok {
			return 0, fmt.Errorf("%w: %q", ErrUnknownEdgeKind, n)
		}
		m |= 1 << o
	}
	return m, nil
}

type nodeRec struct {
	id    graphmodel.ID
	state graphmodel.State
	label string // the owner's name for it; none for a node only named or added by the delta
	typ   uint16 // an activity's element type, in the snapshot's types; 0 for none
}

type edgeRec struct {
	from, to  Ref
	kind      uint8
	attrs     Attrs
	assertion native.ID // zero for an owner's edge
	site      int32     // the element it is read from, in the snapshot's sites; 0 for none
}

// site is the BPMN element a calls or uses edge is read from: its id and its type
// (ADR-0595). The snapshot keeps each once, so an edge
// pays an index for it, and an edge with none pays nothing more.
type site struct{ element, typ string }

// Snapshot is one immutable CSR/CSC build. Nodes are numbered in the order of their
// canonical ids, so two builds of the same estate are equal.
type Snapshot struct {
	builtAt     time.Time
	nodes       []nodeRec
	byID        map[graphmodel.ID]Ref
	edges       []edgeRec
	sites       []site   // sites[0] is no element
	types       []string // the element types of activities; types[0] is none
	byAssertion map[native.ID]bool
	outOff      []uint32 // outEdge[outOff[v]:outOff[v+1]] are v's outgoing edges
	inOff       []uint32
	outEdge     []int32
	inEdge      []int32
	stats       Stats
	post        postings
}

// newSnapshot numbers nodes, which must be sorted by id, and lays out edges, which
// must be sorted by (from, kind, to, assertion), as CSR and CSC.
func newSnapshot(nodes []nodeRec, types []string, edges []edgeRec, sites []site, labels map[graphmodel.ID]string, skipped int, builtAt time.Time) *Snapshot {
	s := &Snapshot{
		builtAt:     builtAt,
		nodes:       nodes,
		byID:        make(map[graphmodel.ID]Ref, len(nodes)),
		edges:       edges,
		sites:       sites,
		types:       types,
		byAssertion: map[native.ID]bool{},
	}
	for i, n := range nodes {
		s.byID[n.id] = Ref(i)
	}
	n := len(nodes)
	s.outOff, s.inOff = make([]uint32, n+1), make([]uint32, n+1)
	s.outEdge, s.inEdge = make([]int32, len(edges)), make([]int32, len(edges))
	for _, e := range edges {
		s.outOff[e.from+1]++
		s.inOff[e.to+1]++
		if !e.assertion.IsZero() {
			s.byAssertion[e.assertion] = true
		}
	}
	for i := range n {
		s.outOff[i+1] += s.outOff[i]
		s.inOff[i+1] += s.inOff[i]
	}
	op, ip := slices.Clone(s.outOff[:n]), slices.Clone(s.inOff[:n])
	for i, e := range edges {
		s.outEdge[op[e.from]] = int32(i)
		op[e.from]++
		s.inEdge[ip[e.to]] = int32(i)
		ip[e.to]++
	}
	s.stats = statsOf(s, skipped)
	s.post = postingsOf(nodes, labels)
	return s
}

// adjacent returns v's edges in one direction, as positions in edges.
func (s *Snapshot) adjacent(v Ref, in bool) []int32 {
	if in {
		return s.inEdge[s.inOff[v]:s.inOff[v+1]]
	}
	return s.outEdge[s.outOff[v]:s.outOff[v+1]]
}
