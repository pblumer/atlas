package index

import (
	"context"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/native"
)

// Index holds the current snapshot and its delta, and swaps in a rebuilt snapshot.
// It is safe for concurrent use: any number of pins, one writer at a time for
// native changes, and one rebuild at a time.
type Index struct {
	sources    []Source
	assertions Assertions
	now        func() time.Time
	after      func(time.Duration) <-chan time.Time

	rebuilding sync.Mutex // one rebuild at a time
	mu         sync.Mutex // guards log and swaps
	log        []change   // changes since the current snapshot started reading
	cur        atomic.Pointer[delta]
	requests   chan struct{}
}

// New returns an index over the owners' sources and the native store. It holds no
// snapshot until the first [Index.Rebuild].
func New(sources []Source, assertions Assertions, now func() time.Time) *Index {
	return &Index{sources: sources, assertions: assertions, now: now, after: time.After, requests: make(chan struct{}, 1)}
}

// Assert records a statement after its durable commit (I2). Statements recorded
// before the first build are replayed onto it.
func (ix *Index) Assert(a native.Assertion) { ix.record(change{assertion: &a}) }

// Verify records a verdict on a statement after its durable commit.
func (ix *Index) Verify(id native.ID, v native.Verification) {
	ix.record(change{verified: id, verdict: v})
}

func (ix *Index) record(c change) {
	ix.mu.Lock()
	ix.log = append(ix.log, c)
	if d := ix.cur.Load(); d != nil {
		d.apply(c)
	}
	ix.mu.Unlock()
	ix.RequestRebuild()
}

// RequestRebuild asks [Index.Run] for a rebuild. Requests made while one is pending
// fold into it.
func (ix *Index) RequestRebuild() {
	select {
	case ix.requests <- struct{}{}:
	default:
	}
}

// Rebuild builds a snapshot and swaps it in. Changes recorded while it read are
// replayed onto it. On error the current snapshot stays, and so do its pins.
func (ix *Index) Rebuild(ctx context.Context) error {
	ix.rebuilding.Lock()
	defer ix.rebuilding.Unlock()
	ix.mu.Lock()
	mark := len(ix.log)
	ix.mu.Unlock()
	snap, err := Build(ctx, ix.sources, ix.assertions, ix.now())
	if err != nil {
		return err
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	d := newDelta(snap)
	rest := ix.log[mark:]
	for _, c := range rest {
		d.apply(c)
	}
	ix.log = append([]change(nil), rest...)
	ix.cur.Store(d)
	return nil
}

// Run rebuilds whenever one is requested, waiting debounce first so that a burst of
// writes costs one rebuild. It returns when ctx ends. A failed rebuild is reported
// to onErr and leaves the current snapshot in place.
func (ix *Index) Run(ctx context.Context, debounce time.Duration, onErr func(error)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-ix.requests:
		}
		select {
		case <-ctx.Done():
			return
		case <-ix.after(debounce):
		}
		select { // a request made while waiting is answered by this rebuild
		case <-ix.requests:
		default:
		}
		if err := ix.Rebuild(ctx); err != nil && onErr != nil {
			onErr(err)
		}
	}
}

// Pin returns one consistent view for one query: the current snapshot and the
// delta as long as it is now. Later changes and swaps do not reach it.
func (ix *Index) Pin() (*Pin, error) {
	d := ix.cur.Load()
	if d == nil {
		return nil, ErrNotBuilt
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return &Pin{snap: d.snap, d: d, nodes: d.nodes, edges: d.edges, patches: d.patches, changes: d.changes}, nil
}

// Pin is one pinned view. It is safe for concurrent use.
type Pin struct {
	snap    *Snapshot
	d       *delta
	nodes   []nodeRec
	edges   []deltaEdge
	patches []patch
	changes int
}

// Edge is one edge at a node, seen from it.
type Edge struct {
	Kind      string
	Other     Ref  // the node at the other end
	Out       bool // the edge leaves the node it was read at
	Attrs     Attrs
	Assertion native.ID // the statement behind an asserted edge; zero for an owner's
	// Element and ElementType are the BPMN element a calls or uses edge is read from;
	// empty on every other edge.
	Element, ElementType string
}

// BuiltAt is when the snapshot was built; answers report its age (ADR-0590).
func (p *Pin) BuiltAt() time.Time { return p.snap.builtAt }

// Changes is the number of native changes in the delta this pin sees.
func (p *Pin) Changes() int { return p.changes }

// Stats returns the snapshot's statistics. The result is a copy.
func (p *Pin) Stats() Stats { return p.snap.stats.clone() }

// Len is the number of nodes this pin sees.
func (p *Pin) Len() int { return len(p.snap.nodes) + len(p.nodes) }

// Lookup returns the node with id.
func (p *Pin) Lookup(id graphmodel.ID) (Ref, bool) {
	if r, ok := p.snap.byID[id]; ok {
		return r, true
	}
	p.d.mu.RLock()
	r, ok := p.d.byID[id]
	p.d.mu.RUnlock()
	return r, ok && int(r) < p.Len()
}

// Node returns the id and state of r, which must come from this pin.
func (p *Pin) Node(r Ref) (graphmodel.ID, graphmodel.State) {
	n := p.node(r)
	return n.id, n.state
}

// ElementType is an activity's BPMN element type, or "" for every other node.
func (p *Pin) ElementType(r Ref) string { return p.snap.types[p.node(r).typ] }

// Label returns the name r's owner reported for it, or "" when it reported none. A
// node the delta added has none until the next rebuild.
func (p *Pin) Label(r Ref) string { return p.node(r).label }

func (p *Pin) node(r Ref) nodeRec {
	if int(r) < len(p.snap.nodes) {
		return p.snap.nodes[r]
	}
	return p.nodes[int(r)-len(p.snap.nodes)]
}

// Neighbours calls fn with each edge of the kinds in mask at r, in direction dir,
// until fn returns false. The snapshot's edges come first, in a stable order, then
// the delta's, newest first.
func (p *Pin) Neighbours(r Ref, dir graphmodel.Direction, mask Mask, fn func(Edge) bool) {
	if dir != graphmodel.In && !p.neighbours(r, false, mask, fn) {
		return
	}
	if dir != graphmodel.Out {
		p.neighbours(r, true, mask, fn)
	}
}

func (p *Pin) neighbours(r Ref, in bool, mask Mask, fn func(Edge) bool) bool {
	if int(r) < len(p.snap.nodes) {
		for _, i := range p.snap.adjacent(r, in) {
			if e := p.snap.edges[i]; mask&(1<<e.kind) != 0 && !fn(p.edge(e, in)) {
				return false
			}
		}
	}
	for i := p.edgeHead(r, in); i >= 0; i = p.edges[i].prev(in) {
		if e := p.edges[i].edgeRec; mask&(1<<e.kind) != 0 && !fn(p.edge(e, in)) {
			return false
		}
	}
	return true
}

// edgeHead is r's newest delta edge in the direction within the pin's prefix, or -1.
// Edges past the prefix are read from the delta itself, under its read lock.
func (p *Pin) edgeHead(r Ref, in bool) int32 {
	p.d.mu.RLock()
	defer p.d.mu.RUnlock()
	i := head(p.d.outHead, r)
	if in {
		i = head(p.d.inHead, r)
	}
	for i >= int32(len(p.edges)) {
		i = p.d.edges[i].prev(in)
	}
	return i
}

func (e deltaEdge) prev(in bool) int32 {
	if in {
		return e.prevIn
	}
	return e.prevOut
}

func (p *Pin) edge(e edgeRec, in bool) Edge {
	at := p.snap.sites[e.site]
	out := Edge{Kind: edgeKinds[e.kind].Name, Other: e.to, Out: !in, Attrs: e.attrs, Assertion: e.assertion, Element: at.element, ElementType: at.typ}
	if in {
		out.Other = e.from
	}
	if !e.assertion.IsZero() {
		out.Attrs = p.patched(e.assertion, out.Attrs)
	}
	return out
}

// patched applies the newest patches of id within the pin's prefix.
func (p *Pin) patched(id native.ID, a Attrs) Attrs {
	i := p.patchHead(id)
	verdict, superseded := false, false
	for ; i >= 0 && !(verdict && superseded); i = p.patches[i].prev {
		pt := p.patches[i]
		if !verdict {
			a.Verification, verdict = pt.verification, true
		}
		if !superseded && pt.supersededAt != 0 {
			a.SupersededAt, superseded = pt.supersededAt, true
		}
	}
	return a
}

// patchHead is id's newest patch within the pin's prefix, or -1.
func (p *Pin) patchHead(id native.ID) int32 {
	p.d.mu.RLock()
	defer p.d.mu.RUnlock()
	i := head(p.d.patchHead, id)
	for i >= int32(len(p.patches)) {
		i = p.d.patches[i].prev
	}
	return i
}

// Search calls fn with each node whose name or identity has a token starting with
// prefix, ignoring case, in ascending order, until fn returns false. A prefix with a
// colon is matched against canonical ids instead, exactly. It searches the snapshot:
// a node the delta added is found after the next rebuild.
func (p *Pin) Search(prefix string, fn func(Ref) bool) {
	if strings.Contains(prefix, ":") {
		nodes := p.snap.nodes
		i := sort.Search(len(nodes), func(i int) bool { return nodes[i].id.String() >= prefix })
		for ; i < len(nodes) && strings.HasPrefix(nodes[i].id.String(), prefix); i++ {
			if !fn(Ref(i)) {
				return
			}
		}
		return
	}
	for _, r := range p.snap.post.match(prefix) {
		if !fn(Ref(r)) {
			return
		}
	}
}
