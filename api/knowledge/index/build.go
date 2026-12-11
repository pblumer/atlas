package index

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/native"
)

// Source enumerates the nodes and edges one owner holds. The owners' resolvers in
// package api implement it next to graphmodel.Resolver. An error fails the build,
// and the previous snapshot stays in place.
type Source interface {
	Scan(ctx context.Context, node func(graphmodel.Node) error, edge func(graphmodel.Edge) error) error
}

// Assertions enumerates the native store's statements: native.Store.ScanAll.
type Assertions func(fn func(native.Assertion) error) error

// Build builds a snapshot from the owners and the native store.
//
// A node named by an edge and reported by no owner is kept as Unresolved, or as
// Resolved for an asserted kind, which the native store holds by being named.
// A statement whose predicate is a literal property is not an edge; one whose
// predicate is no asserted edge kind of the catalogue, or whose kinds its predicate
// does not join, is skipped and counted in [Stats.Skipped]. An owner's edge of an
// undeclared kind or a forbidden pair fails the build: owners are compiled in.
func Build(ctx context.Context, sources []Source, assertions Assertions, builtAt time.Time) (*Snapshot, error) {
	b := &builder{nodes: map[graphmodel.ID]*pending{}, labels: map[graphmodel.ID]string{}, superseded: map[native.ID]int64{}}
	for _, src := range sources {
		if err := src.Scan(ctx, b.node, b.edge); err != nil {
			return nil, err
		}
	}
	if assertions != nil {
		if err := assertions(b.assertion); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return b.finish(builtAt), nil
}

type pending struct {
	state graphmodel.State
	named bool   // only named by an edge so far
	typ   string // an activity's element type
}

type pendingEdge struct {
	from, to  graphmodel.ID
	kind      uint8
	attrs     Attrs
	assertion native.ID
	at        site
}

type builder struct {
	nodes      map[graphmodel.ID]*pending
	labels     map[graphmodel.ID]string
	edges      []pendingEdge
	superseded map[native.ID]int64
	skipped    int
}

func (b *builder) node(n graphmodel.Node) error {
	if _, ok := graphmodel.KindOf(n.ID.Kind()); !ok {
		return fmt.Errorf("%w: %v", ErrMalformedNode, n.ID)
	}
	b.nodes[n.ID] = &pending{state: n.State, typ: n.ElementType}
	if n.Label != "" {
		b.labels[n.ID] = n.Label
	}
	return nil
}

func (b *builder) name(id graphmodel.ID) {
	if _, ok := b.nodes[id]; !ok {
		b.nodes[id] = &pending{state: namedState(id), named: true}
	}
}

// namedState is the state of a node something names and no owner reported.
func namedState(id graphmodel.ID) graphmodel.State {
	if k, _ := graphmodel.KindOf(id.Kind()); k.Layer == graphmodel.Asserted {
		return graphmodel.Resolved
	}
	return graphmodel.Unresolved
}

func (b *builder) edge(e graphmodel.Edge) error {
	o, ok := edgeOrd[e.Kind]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownEdgeKind, e.Kind)
	}
	if !edgeKinds[o].Allows(e.From.Kind(), e.To.Kind()) {
		return fmt.Errorf("%w: %s %s %s", ErrForbiddenEdge, e.From, e.Kind, e.To)
	}
	b.name(e.From)
	b.name(e.To)
	b.edges = append(b.edges, pendingEdge{from: e.From, to: e.To, kind: o, at: site{e.Element, e.ElementType}})
	return nil
}

func (b *builder) assertion(a native.Assertion) error {
	es, skipped := assertionEdges(a)
	if skipped {
		b.skipped++
	}
	for _, e := range es {
		b.name(e.from)
		b.name(e.to)
		b.edges = append(b.edges, e)
	}
	if !a.Supersedes.IsZero() {
		b.superseded[a.Supersedes] = a.RecordedAt
	}
	return nil
}

func (b *builder) finish(builtAt time.Time) *Snapshot {
	type keyed struct {
		key string
		id  graphmodel.ID
	}
	ids := make([]keyed, 0, len(b.nodes))
	for id := range b.nodes {
		ids = append(ids, keyed{id.String(), id})
	}
	slices.SortFunc(ids, func(x, y keyed) int { return cmp.Compare(x.key, y.key) })
	nodes := make([]nodeRec, len(ids))
	ref := make(map[graphmodel.ID]Ref, len(ids))
	// The element types are a handful of words, kept once; a node refers to one by
	// number, in the order of the nodes, so two builds of one estate are equal.
	types := []string{""}
	typeOf := map[string]uint16{"": 0}
	for i, k := range ids {
		p := b.nodes[k.id]
		n, ok := typeOf[p.typ]
		if !ok && len(types) <= math.MaxUint16 {
			n = uint16(len(types))
			typeOf[p.typ] = n
			types = append(types, p.typ)
		}
		nodes[i] = nodeRec{id: k.id, state: p.state, label: b.labels[k.id], typ: n}
		ref[k.id] = Ref(i)
	}
	// Sites are numbered in the order of their first edge, which is the owners' scan
	// order; the edges are ordered by the sites' text, not by these numbers, so two
	// builds of one estate are equal whatever the scan order was.
	sites := []site{{}}
	siteOf := map[site]int32{{}: 0}
	edges := make([]edgeRec, len(b.edges))
	for i, e := range b.edges {
		if at, ok := b.superseded[e.assertion]; ok && !e.assertion.IsZero() {
			e.attrs.SupersededAt = at
		}
		n, ok := siteOf[e.at]
		if !ok {
			n = int32(len(sites))
			siteOf[e.at] = n
			sites = append(sites, e.at)
		}
		edges[i] = edgeRec{from: ref[e.from], to: ref[e.to], kind: e.kind, attrs: e.attrs, assertion: e.assertion, site: n}
	}
	return newSnapshot(nodes, types, sortEdges(edges, len(nodes), sites), sites, b.labels, b.skipped, builtAt)
}

// sortEdges orders edges by (from, kind, to, assertion, element) and drops exact
// duplicates: an owner may report one edge twice. Two elements with one target are
// two edges. It places edges by their from node first, so only each node's few edges
// are sorted.
func sortEdges(edges []edgeRec, n int, sites []site) []edgeRec {
	off := make([]int, n+1)
	for _, e := range edges {
		off[e.from+1]++
	}
	for i := range n {
		off[i+1] += off[i]
	}
	out := make([]edgeRec, len(edges))
	pos := slices.Clone(off[:n])
	for _, e := range edges {
		out[pos[e.from]] = e
		pos[e.from]++
	}
	for v := range n {
		if off[v+1]-off[v] > 1 {
			slices.SortFunc(out[off[v]:off[v+1]], func(x, y edgeRec) int { return compareEdges(x, y, sites) })
		}
	}
	return slices.CompactFunc(out, func(x, y edgeRec) bool { return compareEdges(x, y, sites) == 0 })
}

func compareEdges(x, y edgeRec, sites []site) int {
	return cmp.Or(
		cmp.Compare(x.from, y.from),
		cmp.Compare(x.kind, y.kind),
		cmp.Compare(x.to, y.to),
		bytes.Compare(x.assertion[:], y.assertion[:]),
		cmp.Compare(sites[x.site].element, sites[y.site].element),
		cmp.Compare(sites[x.site].typ, sites[y.site].typ),
	)
}

// assertionEdges returns a statement's index edges: its predicate's edge, and a
// supersedes edge when it replaces another. skipped reports a non-literal statement
// the index cannot hold; a purged one is not that.
func assertionEdges(a native.Assertion) (es []pendingEdge, skipped bool) {
	attrs := Attrs{Verification: a.Verification, ValidFrom: a.ValidFrom, ValidTo: a.ValidTo, RecordedAt: a.RecordedAt}
	self, _ := a.ID.Assertion() // a UUID always formats as a canonical assertion id
	if !a.Supersedes.IsZero() {
		old, _ := a.Supersedes.Assertion()
		es = append(es, pendingEdge{from: self, to: old, kind: edgeOrd["supersedes"], attrs: attrs, assertion: a.ID})
	}
	// A literal is no edge, and a tombstone no longer says where its edge went: it
	// keeps only the statement it replaced.
	if a.Literal || a.Purged() {
		return es, false
	}
	o, ok := edgeOrd[a.Predicate]
	if !ok || edgeKinds[o].Layer != graphmodel.Asserted || a.Predicate == "supersedes" {
		return es, true
	}
	from, err1 := graphmodel.Parse(a.Subject)
	to, err2 := graphmodel.Parse(a.Object)
	if err1 != nil || err2 != nil || !edgeKinds[o].Allows(from.Kind(), to.Kind()) {
		return es, true
	}
	return append(es, pendingEdge{from: from, to: to, kind: o, attrs: attrs, assertion: a.ID}), false
}
