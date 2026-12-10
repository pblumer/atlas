package index

import (
	"context"
	"errors"
	"fmt"
	"go/build"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/native"
)

var t0 = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)

func id(s string) graphmodel.ID { return graphmodel.MustParse(s) }

// fakeSource is an owner: fixed nodes and edges, or an error.
type fakeSource struct {
	nodes []graphmodel.Node
	edges []graphmodel.Edge
	err   error
}

func (f *fakeSource) Scan(ctx context.Context, node func(graphmodel.Node) error, edge func(graphmodel.Edge) error) error {
	for _, n := range f.nodes {
		if err := node(n); err != nil {
			return err
		}
	}
	for _, e := range f.edges {
		if err := edge(e); err != nil {
			return err
		}
	}
	return f.err
}

func n(s, label string) graphmodel.Node {
	return graphmodel.Node{ID: id(s), State: graphmodel.Resolved, Label: label}
}

func e(from, kind, to string) graphmodel.Edge {
	return graphmodel.Edge{Kind: kind, From: id(from), To: id(to), Provenance: "derived"}
}

func uid(i int) native.ID {
	var x native.ID
	x[6], x[8] = 0x70, 0x80 // version 7, RFC 4122 variant
	x[14], x[15] = byte(i>>8), byte(i)
	return x
}

func stmt(i int, s, p, o string, recorded int64) native.Assertion {
	return native.Assertion{ID: uid(i), Subject: s, Predicate: p, Object: o, ValidFrom: 0, ValidTo: math.MaxInt64,
		RecordedAt: recorded, Verification: native.VerificationUnverified}
}

// store is a native store stand-in: statements in ID order.
type store []native.Assertion

func (s *store) scan(fn func(native.Assertion) error) error {
	for _, a := range *s {
		if err := fn(a); err != nil {
			return err
		}
	}
	return nil
}

const (
	app    = "application:orders"
	proc   = "process:orders/Process_Approve"
	proc2  = "process:orders/Process_Ship"
	work   = "worker:io.atlas.http"
	capOne = "capability:order-capture"
	capTwo = "capability:billing"
	pol    = "policy:01890a5d-ac96-774b-bcce-b302099a8057"
	src    = "source:file/policies.jsonl"
)

func estate() *fakeSource {
	return &fakeSource{
		nodes: []graphmodel.Node{n(app, "Order Desk"), n(proc, "Approve order"), n(proc2, "Ship order"), n(work, "HTTP"), n(capOne, "Order capture")},
		edges: []graphmodel.Edge{
			e(app, "contains", proc), e(app, "contains", proc2), e(proc, "calls", proc2), e(proc, "calls", proc2),
			e(proc, "uses", work), e(proc, "realizes", capOne), e(capOne, "requires", capTwo),
		},
	}
}

func built(t *testing.T, sources []Source, st *store) *Index {
	t.Helper()
	var as Assertions
	if st != nil {
		as = st.scan
	}
	ix := New(sources, as, func() time.Time { return t0 })
	if err := ix.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	return ix
}

func pin(t *testing.T, ix *Index) *Pin {
	t.Helper()
	p, err := ix.Pin()
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// edgesAt lists r's edges as "kind>other" (out) or "kind<other" (in), sorted.
func edgesAt(p *Pin, s string, dir graphmodel.Direction, mask Mask) []string {
	r, ok := p.Lookup(id(s))
	if !ok {
		return nil
	}
	var out []string
	p.Neighbours(r, dir, mask, func(e Edge) bool {
		other, _ := p.Node(e.Other)
		arrow := ">"
		if !e.Out {
			arrow = "<"
		}
		out = append(out, e.Kind+arrow+other.String())
		return true
	})
	slices.Sort(out)
	return out
}

// TestAnEdgePerElement: a calls or uses edge is one per element it is read from, so
// two call activities with one target are two edges, each with its element; the same
// element reported twice is still one, and an edge with no element reads none.
func TestAnEdgePerElement(t *testing.T) {
	at := func(x graphmodel.Edge, el, typ string) graphmodel.Edge { x.Element, x.ElementType = el, typ; return x }
	src := &fakeSource{
		nodes: []graphmodel.Node{n(proc, "Approve"), n(proc2, "Ship"), n(work, "HTTP")},
		edges: []graphmodel.Edge{
			at(e(proc, "calls", proc2), "c2", "callActivity"), at(e(proc, "calls", proc2), "c1", "callActivity"),
			at(e(proc, "calls", proc2), "c1", "callActivity"), at(e(proc, "uses", work), "t", "serviceTask"),
			e(proc2, "uses", work),
		},
	}
	p := pin(t, built(t, []Source{src}, nil))
	r, _ := p.Lookup(id(proc))
	var got []string
	p.Neighbours(r, graphmodel.Out, AllKinds, func(x Edge) bool {
		got = append(got, x.Kind+" "+x.Element+" "+x.ElementType)
		return true
	})
	if want := []string{"calls c1 callActivity", "calls c2 callActivity", "uses t serviceTask"}; !slices.Equal(got, want) {
		t.Fatalf("out of %s = %v, want %v", proc, got, want)
	}
	r2, _ := p.Lookup(id(proc2))
	p.Neighbours(r2, graphmodel.Out, AllKinds, func(x Edge) bool {
		if x.Element != "" || x.ElementType != "" {
			t.Errorf("an edge with no element reads %q %q", x.Element, x.ElementType)
		}
		return true
	})
	// Seen from the other end, the same.
	var in []string
	p.Neighbours(r2, graphmodel.In, AllKinds, func(x Edge) bool { in = append(in, x.Element); return true })
	if !slices.Equal(in, []string{"c1", "c2"}) {
		t.Fatalf("in of %s = %v", proc2, in)
	}
}

func TestBuildAndNeighboursInBothDirections(t *testing.T) {
	st := store{stmt(1, pol, "governs", capOne, 10), stmt(2, pol, "governs", proc, 11)}
	p := pin(t, built(t, []Source{estate()}, &st))
	if got := edgesAt(p, proc, graphmodel.Out, AllKinds); !slices.Equal(got, []string{
		"calls>" + proc2, "realizes>" + capOne, "uses>" + work,
	}) {
		t.Fatalf("out of %s = %v (a call made twice is one edge)", proc, got)
	}
	if got := edgesAt(p, proc, graphmodel.In, AllKinds); !slices.Equal(got, []string{"contains<" + app, "governs<" + pol}) {
		t.Fatalf("in of %s = %v", proc, got)
	}
	m, _ := MaskOf("governs", "realizes")
	if got := edgesAt(p, capOne, graphmodel.Both, m); !slices.Equal(got, []string{"governs<" + pol, "realizes<" + proc}) {
		t.Fatalf("both of %s under %v = %v", capOne, m, got)
	}
	// Stopping early stops.
	r, _ := p.Lookup(id(proc))
	calls := 0
	p.Neighbours(r, graphmodel.Both, AllKinds, func(Edge) bool { calls++; return false })
	if calls != 1 {
		t.Fatalf("fn called %d times after returning false", calls)
	}
	// States: named but unreported owned nodes are unresolved, asserted ones resolved.
	for s, want := range map[string]graphmodel.State{proc: graphmodel.Resolved, capTwo: graphmodel.Unresolved, pol: graphmodel.Resolved} {
		r, ok := p.Lookup(id(s))
		if _, got := p.Node(r); !ok || got != want {
			t.Fatalf("%s: state %v, want %v", s, got, want)
		}
	}
	if _, ok := p.Lookup(id("capability:nope")); ok {
		t.Fatal("found a node nobody named")
	}
	if p.Len() != 7 || !p.BuiltAt().Equal(t0) || p.Changes() != 0 {
		t.Fatalf("Len %d, BuiltAt %v, Changes %d", p.Len(), p.BuiltAt(), p.Changes())
	}
	// Asserted edges carry their filter attributes and their statement.
	r, _ = p.Lookup(id(pol))
	p.Neighbours(r, graphmodel.Out, AllKinds, func(e Edge) bool {
		if e.Assertion.IsZero() || e.Attrs.RecordedAt < 10 || e.Attrs.Verification != native.VerificationUnverified || e.Attrs.ValidTo != math.MaxInt64 {
			t.Fatalf("asserted edge %+v", e)
		}
		return true
	})
}

func TestStatementsTheIndexCannotHold(t *testing.T) {
	lit := stmt(1, pol, "label", "Retention", 1)
	lit.Literal, lit.LiteralType = true, "string"
	st := store{
		lit,
		stmt(2, pol, "acme.rel", capOne, 2),   // an extension edge: not a catalogue kind
		stmt(3, proc, "calls", proc2, 3),      // an owner's kind, never a statement
		stmt(4, pol, "governs", "bogus", 4),   // unparsable object
		stmt(5, pol, "governs", work, 5),      // a pair governs does not join
		stmt(6, pol, "supersedes", pol, 6),    // the store's own predicate
		stmt(7, pol, "governs", capOne, 7),    // fine
		stmt(8, "nope", "governs", capOne, 8), // unparsable subject
		stmt(9, pol, "governs", "", 9),        // a tombstone: no edge, not skipped
	}
	p := pin(t, built(t, nil, &st))
	if s := p.Stats(); s.Skipped != 6 {
		t.Fatalf("Skipped = %d, want 6 (literals are not edges, and not skipped)", s.Skipped)
	}
	if got := edgesAt(p, pol, graphmodel.Out, AllKinds); !slices.Equal(got, []string{"governs>" + capOne}) {
		t.Fatalf("edges = %v", got)
	}
}

func TestSupersessionInTheSnapshot(t *testing.T) {
	old := stmt(1, pol, "governs", capOne, 10)
	old.Verification = native.VerificationSuperseded
	repl := stmt(2, pol, "governs", capTwo, 20)
	repl.Supersedes = old.ID
	st := store{old, repl}
	p := pin(t, built(t, nil, &st))
	attrs := map[string]Attrs{}
	r, _ := p.Lookup(id(pol))
	p.Neighbours(r, graphmodel.Out, AllKinds, func(e Edge) bool {
		other, _ := p.Node(e.Other)
		attrs[other.String()] = e.Attrs
		return true
	})
	if a := attrs[capOne]; a.SupersededAt != 20 || a.Verification != native.VerificationSuperseded {
		t.Fatalf("superseded edge %+v", a)
	}
	if a := attrs[capTwo]; a.SupersededAt != 0 {
		t.Fatalf("live edge %+v", a)
	}
	newID, _ := repl.ID.Assertion()
	oldID, _ := old.ID.Assertion()
	if got := edgesAt(p, newID.String(), graphmodel.Out, AllKinds); !slices.Equal(got, []string{"supersedes>" + oldID.String()}) {
		t.Fatalf("supersedes edges = %v", got)
	}
}

func TestDeltaIsVisibleOnlyToLaterPins(t *testing.T) {
	st := store{stmt(1, pol, "governs", capOne, 10)}
	ix := built(t, []Source{estate()}, &st)
	before := pin(t, ix)

	a := stmt(2, pol, "governs", proc2, 20)
	ix.Assert(a)
	b := stmt(3, "policy:01890a5d-ac96-774b-bcce-b302099a8099", "governs", "capability:brand-new", 21) // two new nodes
	ix.Assert(b)
	ix.Verify(uid(1), native.VerificationVerified)
	repl := stmt(4, pol, "governs", capTwo, 30)
	repl.Supersedes = uid(2)
	ix.Assert(repl)
	ix.Assert(a) // a replay of a statement the delta holds changes nothing
	ix.Assert(st[0])

	after := pin(t, ix)
	if got := edgesAt(before, pol, graphmodel.Out, AllKinds); !slices.Equal(got, []string{"governs>" + capOne}) {
		t.Fatalf("the earlier pin sees %v", got)
	}
	if before.Changes() != 0 || after.Changes() != 6 {
		t.Fatalf("Changes = %d, %d", before.Changes(), after.Changes())
	}
	if _, ok := before.Lookup(id("capability:brand-new")); ok {
		t.Fatal("the earlier pin sees a node added later")
	}
	if got := edgesAt(after, pol, graphmodel.Out, AllKinds); !slices.Equal(got, []string{"governs>" + capTwo, "governs>" + capOne, "governs>" + proc2}) {
		t.Fatalf("the later pin sees %v", got)
	}
	if got := edgesAt(after, "capability:brand-new", graphmodel.In, AllKinds); len(got) != 1 {
		t.Fatalf("new node's edges = %v", got)
	}
	r, _ := after.Lookup(id("capability:brand-new"))
	if _, s := after.Node(r); s != graphmodel.Unresolved {
		t.Fatalf("a named owned node is %v", s)
	}
	verdicts := map[native.ID]Attrs{}
	r, _ = after.Lookup(id(pol))
	after.Neighbours(r, graphmodel.Out, AllKinds, func(e Edge) bool { verdicts[e.Assertion] = e.Attrs; return true })
	if v := verdicts[uid(1)]; v.Verification != native.VerificationVerified {
		t.Fatalf("verdict on a snapshot edge = %+v", v)
	}
	if v := verdicts[uid(2)]; v.Verification != native.VerificationSuperseded || v.SupersededAt != 30 {
		t.Fatalf("superseded delta edge = %+v", v)
	}
	// The earlier pin still reads the old verdict.
	r, _ = before.Lookup(id(pol))
	before.Neighbours(r, graphmodel.Out, AllKinds, func(e Edge) bool {
		if e.Attrs.Verification != native.VerificationUnverified {
			t.Fatalf("the earlier pin sees verdict %v", e.Attrs.Verification)
		}
		return true
	})
	// Stopping early in the delta stops.
	calls := 0
	after.Neighbours(r, graphmodel.Out, AllKinds, func(e Edge) bool { calls++; return e.Assertion == uid(1) })
	if calls != 2 {
		t.Fatalf("fn called %d times", calls)
	}
}

// TestPatchesFoldNewestFirst: a later verdict wins, and a supersession is kept after
// a verdict that does not touch it.
func TestPatchesFoldNewestFirst(t *testing.T) {
	st := store{stmt(1, pol, "governs", capOne, 10)}
	ix := built(t, nil, &st)
	repl := stmt(2, pol, "governs", capTwo, 20)
	repl.Supersedes = uid(1)
	ix.Assert(repl)
	ix.Verify(uid(1), native.VerificationDisputed)
	ix.Verify(uid(1), native.VerificationRejected)
	p := pin(t, ix)
	r, _ := p.Lookup(id(capOne))
	p.Neighbours(r, graphmodel.In, AllKinds, func(e Edge) bool {
		if e.Attrs.Verification != native.VerificationRejected || e.Attrs.SupersededAt != 20 {
			t.Fatalf("folded attrs %+v", e.Attrs)
		}
		return true
	})
}

func TestASwapNeverChangesAPinnedView(t *testing.T) {
	src := estate()
	st := store{stmt(1, pol, "governs", capOne, 10)}
	ix := built(t, []Source{src}, &st)
	ix.Assert(stmt(2, pol, "governs", proc, 20))
	old := pin(t, ix)
	want := edgesAt(old, pol, graphmodel.Out, AllKinds)

	src.edges = append(src.edges, e(proc2, "uses", work))
	st = append(st, stmt(2, pol, "governs", proc, 20), stmt(3, pol, "governs", proc2, 30))
	if err := ix.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := edgesAt(old, pol, graphmodel.Out, AllKinds); !slices.Equal(got, want) {
		t.Fatalf("after the swap the old pin sees %v, want %v", got, want)
	}
	if got := edgesAt(old, proc2, graphmodel.Out, AllKinds); len(got) != 0 {
		t.Fatalf("the old pin sees the new owner edge: %v", got)
	}
	fresh := pin(t, ix)
	if got := edgesAt(fresh, pol, graphmodel.Out, AllKinds); len(got) != 3 || fresh.Changes() != 0 {
		t.Fatalf("the new pin sees %v, %d changes", got, fresh.Changes())
	}
}

func TestBuildErrorsLeaveTheOldSnapshot(t *testing.T) {
	boom := errors.New("owner down")
	src := estate()
	ix := built(t, []Source{src}, nil)
	first := pin(t, ix)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		src  *fakeSource
		as   Assertions
		ctx  context.Context
		want error
	}{
		{"owner error", &fakeSource{err: boom}, nil, context.Background(), boom},
		{"node of no kind", &fakeSource{nodes: []graphmodel.Node{{}}}, nil, context.Background(), ErrMalformedNode},
		{"undeclared edge kind", &fakeSource{edges: []graphmodel.Edge{{Kind: "owns", From: id(app), To: id(proc)}}}, nil, context.Background(), ErrUnknownEdgeKind},
		{"forbidden pair", &fakeSource{edges: []graphmodel.Edge{e(proc, "contains", app)}}, nil, context.Background(), ErrForbiddenEdge},
		{"store error", &fakeSource{}, func(func(native.Assertion) error) error { return boom }, context.Background(), boom},
		{"cancelled", &fakeSource{}, nil, ctx, context.Canceled},
	} {
		ix.sources, ix.assertions = []Source{tc.src}, tc.as
		if err := ix.Rebuild(tc.ctx); !errors.Is(err, tc.want) {
			t.Fatalf("%s: Rebuild = %v, want %v", tc.name, err, tc.want)
		}
		if p := pin(t, ix); p.snap != first.snap {
			t.Fatalf("%s: a failed build replaced the snapshot", tc.name)
		}
	}
}

func TestPinBeforeTheFirstBuild(t *testing.T) {
	ix := New(nil, nil, func() time.Time { return t0 })
	if _, err := ix.Pin(); !errors.Is(err, ErrNotBuilt) {
		t.Fatalf("Pin = %v, want ErrNotBuilt", err)
	}
	// A write recorded before the build began is in what the build reads: it is
	// not replayed, and the log drops it.
	ix.Assert(stmt(9, pol, "governs", capTwo, 1))
	if err := ix.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := edgesAt(pin(t, ix), pol, graphmodel.Out, AllKinds); got != nil || len(ix.log) != 0 {
		t.Fatalf("edges = %v, log %d", got, len(ix.log))
	}
}

// TestAWriteDuringTheBuildIsReplayed: a write committed while the build reads may or
// may not be in what it read; either way the new snapshot holds it exactly once.
func TestAWriteDuringTheBuildIsReplayed(t *testing.T) {
	st := store{}
	var ix *Index
	seen, unseen := stmt(1, pol, "governs", capOne, 1), stmt(2, pol, "governs", capTwo, 2)
	during := &hookSource{fn: func() {
		st = append(st, seen) // committed, and the scan below reads it
		ix.Assert(seen)
		ix.Assert(unseen) // committed after the scan read its range
		ix.Verify(uid(1), native.VerificationVerified)
	}}
	ix = New([]Source{during}, st.scan, func() time.Time { return t0 })
	if err := ix.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := pin(t, ix)
	if got := edgesAt(p, pol, graphmodel.Out, AllKinds); !slices.Equal(got, []string{"governs>" + capTwo, "governs>" + capOne}) {
		t.Fatalf("edges = %v", got)
	}
	if p.Changes() != 3 || len(ix.log) != 3 {
		t.Fatalf("Changes %d, log %d", p.Changes(), len(ix.log))
	}
	r, _ := p.Lookup(id(capOne))
	p.Neighbours(r, graphmodel.In, AllKinds, func(e Edge) bool {
		if e.Attrs.Verification != native.VerificationVerified {
			t.Fatalf("replayed verdict lost: %+v", e.Attrs)
		}
		return true
	})
}

type hookSource struct{ fn func() }

func (h *hookSource) Scan(context.Context, func(graphmodel.Node) error, func(graphmodel.Edge) error) error {
	h.fn()
	return nil
}

func TestMaskOf(t *testing.T) {
	if _, err := MaskOf("governs", "owns"); !errors.Is(err, ErrUnknownEdgeKind) {
		t.Fatalf("MaskOf = %v", err)
	}
	m, err := MaskOf()
	if err != nil || m != 0 {
		t.Fatalf("MaskOf() = %v, %v", m, err)
	}
	if bits := fmt.Sprintf("%b", AllKinds); len(bits) != len(graphmodel.EdgeKinds()) {
		t.Fatalf("AllKinds = %s", bits)
	}
}

func TestStatisticsOnASkewedEstate(t *testing.T) {
	// One hub process calls 200 processes; 99 others call one each.
	src := &fakeSource{}
	hub := "process:orders/Hub"
	for i := range 200 {
		src.edges = append(src.edges, e(hub, "calls", fmt.Sprintf("process:orders/P%d", i)))
	}
	for i := range 99 {
		src.edges = append(src.edges, e(fmt.Sprintf("process:orders/Q%d", i), "calls", fmt.Sprintf("process:orders/P%d", i)))
	}
	src.nodes = []graphmodel.Node{n(app, "")}
	s := pin(t, built(t, []Source{src}, nil)).Stats()
	out := s.Out["calls"]
	if out.Nodes != 100 || out.Edges != 299 || out.P99 != 1 || math.Abs(out.Mean-2.99) > 1e-9 {
		t.Fatalf("calls out = %+v", out)
	}
	in := s.In["calls"]
	if in.Nodes != 200 || in.Edges != 299 || in.P99 != 2 {
		t.Fatalf("calls in = %+v", in)
	}
	if s.Nodes != 301 || s.PerKind["process"] != 300 || s.PerKind["application"] != 1 {
		t.Fatalf("nodes = %d, per kind %v", s.Nodes, s.PerKind)
	}
	if _, ok := s.Out["governs"]; ok {
		t.Fatal("statistics for a kind with no edges")
	}
	// The result is a copy.
	s.PerKind["process"] = 0
	if pin(t, built(t, []Source{src}, nil)).Stats().PerKind["process"] != 300 {
		t.Fatal("Stats hands out its own maps")
	}
}

func TestSearchIsPrefixMatchedOnNamesAndIdentities(t *testing.T) {
	p := pin(t, built(t, []Source{estate()}, nil))
	find := func(prefix string, limit int) []string {
		var out []string
		p.Search(prefix, func(r Ref) bool {
			id, _ := p.Node(r)
			out = append(out, id.String())
			return len(out) < limit
		})
		return out
	}
	if got := find("ORD", 10); !slices.Equal(got, []string{app, capOne, proc, proc2}) {
		t.Fatalf("ord = %v", got) // label tokens: Order Desk, Order capture, Approve order, Ship order
	}
	if got := find("appr", 10); !slices.Equal(got, []string{proc}) {
		t.Fatalf("appr = %v", got) // both label and identity: once
	}
	if got := find("process:orders/Process_", 10); !slices.Equal(got, []string{proc, proc2}) {
		t.Fatalf("canonical id prefix = %v", got)
	}
	if got := find("process:orders/Process_", 1); !slices.Equal(got, []string{proc}) {
		t.Fatalf("canonical id prefix, limit 1 = %v", got)
	}
	if got := find("process:orders/process_", 10); got != nil {
		t.Fatalf("a canonical id is matched exactly: %v", got)
	}
	if got := find("ord", 2); len(got) != 2 {
		t.Fatalf("limit = %v", got)
	}
	if got := find("", 10); got != nil {
		t.Fatalf("empty prefix = %v", got)
	}
	if got := find("zzz", 10); got != nil {
		t.Fatalf("no match = %v", got)
	}
}

// TestRebuildEqualsIncremental: an index that saw random writes through its delta
// answers like one rebuilt from the same store.
func TestRebuildEqualsIncremental(t *testing.T) {
	subjects := []string{pol, "policy:01890a5d-ac96-774b-bcce-b302099a8058", "policy:01890a5d-ac96-774b-bcce-b302099a8059"}
	objects := []string{capOne, capTwo, proc, proc2, "capability:fresh"}
	verdicts := []native.Verification{native.VerificationVerified, native.VerificationDisputed, native.VerificationRejected}
	for seed := range uint64(40) {
		rng := rand.New(rand.NewPCG(seed, 7))
		st := store{}
		apply := func(ix *Index, a native.Assertion) {
			st = append(st, a)
			if ix != nil {
				ix.Assert(a)
			}
		}
		live := []int{}
		next := 1
		write := func(ix *Index) {
			a := stmt(next, subjects[rng.IntN(len(subjects))], "governs", objects[rng.IntN(len(objects))], int64(next))
			if len(live) > 0 && rng.IntN(3) == 0 {
				k := rng.IntN(len(live))
				a.Supersedes = uid(live[k])
				for i := range st {
					if st[i].ID == a.Supersedes {
						st[i].Verification = native.VerificationSuperseded
					}
				}
				live = slices.Delete(live, k, k+1)
			}
			live = append(live, next)
			next++
			apply(ix, a)
		}
		verify := func(ix *Index) {
			if len(live) == 0 {
				return
			}
			k, v := live[rng.IntN(len(live))], verdicts[rng.IntN(len(verdicts))]
			for i := range st {
				if st[i].ID == uid(k) {
					st[i].Verification = v
				}
			}
			ix.Verify(uid(k), v)
		}
		for range rng.IntN(20) {
			write(nil)
		}
		inc := built(t, []Source{estate()}, &st)
		for range 1 + rng.IntN(30) {
			if rng.IntN(4) == 0 {
				verify(inc)
			} else {
				write(inc)
			}
		}
		full := built(t, []Source{estate()}, &st)
		a, b := view(pin(t, inc)), view(pin(t, full))
		if !slices.Equal(a, b) {
			t.Fatalf("seed %d: incremental\n%v\nrebuilt\n%v", seed, a, b)
		}
	}
}

// view renders every edge of a pin with its attributes, sorted.
func view(p *Pin) []string {
	var out []string
	for r := range p.Len() {
		from, state := p.Node(Ref(r))
		out = append(out, fmt.Sprintf("node %s %v", from, state))
		p.Neighbours(Ref(r), graphmodel.Out, AllKinds, func(e Edge) bool {
			to, _ := p.Node(e.Other)
			out = append(out, fmt.Sprintf("%s %s %s %+v %v", from, e.Kind, to, e.Attrs, e.Assertion))
			return true
		})
	}
	sort.Strings(out)
	return out
}

// TestConcurrentPinsAppendsAndSwaps runs readers, a writer and rebuilds together;
// -race is the judge. Each reader checks that its pin never changes while it reads.
func TestConcurrentPinsAppendsAndSwaps(t *testing.T) {
	var mu sync.Mutex
	st := store{}
	scan := func(fn func(native.Assertion) error) error {
		mu.Lock()
		cp := slices.Clone(st)
		mu.Unlock()
		return cp.scan(fn)
	}
	ix := New([]Source{estate()}, scan, time.Now)
	if err := ix.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // writer: commit, then tell the index
		defer wg.Done()
		for i := 1; i <= 400; i++ {
			a := stmt(i, pol, "governs", []string{capOne, capTwo, proc}[i%3], int64(i))
			mu.Lock()
			st = append(st, a)
			mu.Unlock()
			ix.Assert(a)
			if i%7 == 0 {
				ix.Verify(uid(i-1), native.VerificationVerified)
			}
		}
	}()
	wg.Add(1)
	go func() { // rebuilds
		defer wg.Done()
		for range 20 {
			if err := ix.Rebuild(ctx); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				p, err := ix.Pin()
				if err != nil {
					t.Error(err)
					return
				}
				a := view(p)
				p.Search("ord", func(Ref) bool { return true })
				if b := view(p); !slices.Equal(a, b) {
					t.Error("a pinned view changed while it was read")
					return
				}
			}
		}()
	}
	wg.Wait()
	if err := ix.Rebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if got := edgesAt(pin(t, ix), pol, graphmodel.Out, AllKinds); len(got) != 400 {
		t.Fatalf("after the run: %d edges", len(got))
	}
}

// TestRunDebouncesRebuilds: a burst of requests costs one rebuild, a failed
// rebuild is reported, and Run ends with its context.
func TestRunDebouncesRebuilds(t *testing.T) {
	builds := make(chan struct{}, 10)
	fail := false
	src := &countingSource{builds: builds, fail: &fail}
	ix := New([]Source{src}, nil, func() time.Time { return t0 })
	release := make(chan time.Time)
	ix.after = func(time.Duration) <-chan time.Time { return release }
	errs := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { ix.Run(ctx, time.Second, func(err error) { errs <- err }); close(done) }()

	for range 5 {
		ix.RequestRebuild()
	}
	release <- t0 // the debounce ends; the pending request folds into this rebuild
	<-builds
	ix.RequestRebuild()
	fail = true
	release <- t0
	if err := <-errs; err == nil {
		t.Fatal("no error reported")
	}
	<-builds
	if len(builds) != 0 {
		t.Fatalf("%d extra rebuilds", len(builds))
	}
	cancel() // ends while idle
	<-done

	// It ends while debouncing too, and a nil onErr is allowed.
	fail = true
	debouncing := make(chan struct{})
	ix.after = func(time.Duration) <-chan time.Time { // signal, then end the wait at once
		debouncing <- struct{}{}
		c := make(chan time.Time, 1)
		c <- t0
		return c
	}
	ctx, cancel = context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { ix.Run(ctx, time.Second, nil); close(done) }()
	ix.RequestRebuild()
	<-debouncing // a failed rebuild, reported to nobody
	<-builds
	// Set before the request that makes Run read it: the send happens before Run's receive.
	ix.after = func(time.Duration) <-chan time.Time { close(debouncing); return nil }
	ix.RequestRebuild()
	<-debouncing // now waiting for a debounce that never ends
	cancel()
	<-done
}

type countingSource struct {
	builds chan struct{}
	fail   *bool
}

func (c *countingSource) Scan(context.Context, func(graphmodel.Node) error, func(graphmodel.Edge) error) error {
	defer func() { c.builds <- struct{}{} }()
	if *c.fail {
		return errors.New("owner down")
	}
	return nil
}

// TestPackageImportsNoServer (ADR-0590).
func TestPackageImportsNoServer(t *testing.T) {
	pkg, err := build.Import("github.com/pblumer/atlas/api/knowledge/index", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range pkg.Imports {
		switch imp {
		case "github.com/pblumer/atlas/api", "github.com/pblumer/atlas/engine", "github.com/pblumer/atlas/state":
			t.Fatalf("imports %s", imp)
		}
	}
}

// BenchmarkBuild builds an estate of b.N-independent size: 100k processes in 1k
// applications, each calling two others and realizing a capability, plus 50k
// statements. ADR-0588 §3 measured 1.3 s at 1M nodes.
func BenchmarkBuild(b *testing.B) {
	for _, n := range []int{100_000, 1_000_000} {
		b.Run(fmt.Sprintf("nodes=%d", n), func(b *testing.B) {
			src := &fakeSource{}
			apps, caps := n/100, n/20
			for i := range n {
				p := fmt.Sprintf("process:app%d/P%d", i%apps, i)
				src.nodes = append(src.nodes, graphmodel.Node{ID: id(p), State: graphmodel.Resolved, Label: fmt.Sprintf("Process %d", i)})
				src.edges = append(src.edges,
					e(fmt.Sprintf("application:app%d", i%apps), "contains", p),
					e(p, "calls", fmt.Sprintf("process:app%d/P%d", (i+1)%n%apps, (i+1)%n)),
					e(p, "realizes", fmt.Sprintf("capability:c%d", i%caps)))
			}
			st := store{}
			for i := range n / 2 {
				st = append(st, stmt(i, fmt.Sprintf("policy:01890a5d-ac96-774b-bcce-%012x", i%(n/50)), "governs", fmt.Sprintf("capability:c%d", i%caps), int64(i)))
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := Build(context.Background(), []Source{src}, st.scan, t0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkBuildWithActivities builds the same kind of estate with three activities
// per process, each with its element type, so that a quarter of the nodes are
// processes (ADR-draft-knowledge-activity-nodes): nodes=1000000 is 250k processes
// and 750k activities.
func BenchmarkBuildWithActivities(b *testing.B) {
	types := []string{"userTask", "serviceTask", "scriptTask", "subProcess", "callActivity", "sendTask"}
	for _, n := range []int{100_000, 1_000_000} {
		b.Run(fmt.Sprintf("nodes=%d", n), func(b *testing.B) {
			src := &fakeSource{}
			procs := n / 4
			apps := procs / 100
			for i := range procs {
				p := fmt.Sprintf("process:app%d/P%d", i%apps, i)
				src.nodes = append(src.nodes, graphmodel.Node{ID: id(p), State: graphmodel.Resolved, Label: fmt.Sprintf("Process %d", i)})
				src.edges = append(src.edges, e(fmt.Sprintf("application:app%d", i%apps), "contains", p))
				for j := range 3 {
					a := fmt.Sprintf("activity:app%d/P%d/T%d", i%apps, i, j)
					src.nodes = append(src.nodes, graphmodel.Node{ID: id(a), State: graphmodel.Resolved, Label: fmt.Sprintf("Task %d", j), ElementType: types[(i+j)%len(types)]})
					src.edges = append(src.edges, e(p, "contains", a))
				}
				src.edges = append(src.edges, e(p, "calls", fmt.Sprintf("process:app%d/P%d", (i+1)%procs%apps, (i+1)%procs)))
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := Build(context.Background(), []Source{src}, (&store{}).scan, t0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// TestLabelsAreTheOwnersNames: a pin answers the name an owner reported, and none
// for a node only something names or only the delta holds.
func TestLabelsAreTheOwnersNames(t *testing.T) {
	ix := built(t, []Source{estate()}, &store{})
	ix.Assert(stmt(1, pol, "governs", "capability:brand-new", 10))
	p := pin(t, ix)
	for s, want := range map[string]string{app: "Order Desk", proc2: "Ship order", capTwo: "", "capability:brand-new": ""} {
		r, ok := p.Lookup(id(s))
		if !ok {
			t.Fatalf("%s is not in the pin", s)
		}
		if got := p.Label(r); got != want {
			t.Fatalf("Label(%s) = %q, want %q", s, got, want)
		}
	}
}

// TestAnActivityKeepsItsElementType: the index keeps each activity's element type,
// once per type, and every other node, also one only named by an edge, has none.
func TestAnActivityKeepsItsElementType(t *testing.T) {
	act := func(el, typ string) graphmodel.Node {
		return graphmodel.Node{ID: id("activity:orders/Process_Approve/" + el), State: graphmodel.Resolved, Label: el, ElementType: typ}
	}
	src := &fakeSource{
		nodes: []graphmodel.Node{n(proc, "Approve"), act("review", "userTask"), act("send", "serviceTask"), act("notify", "serviceTask")},
		edges: []graphmodel.Edge{e(proc, "contains", "activity:orders/Process_Approve/review"), e(proc, "uses", work)},
	}
	p := pin(t, built(t, []Source{src}, nil))
	for s, want := range map[string]string{
		"activity:orders/Process_Approve/review": "userTask",
		"activity:orders/Process_Approve/send":   "serviceTask",
		"activity:orders/Process_Approve/notify": "serviceTask",
		proc:                                     "",
		work:                                     "", // named by an edge only
	} {
		r, ok := p.Lookup(id(s))
		if !ok {
			t.Fatalf("%s is not in the index", s)
		}
		if got := p.ElementType(r); got != want {
			t.Errorf("ElementType(%s) = %q, want %q", s, got, want)
		}
	}
	if got := len(p.snap.types); got != 3 {
		t.Fatalf("the snapshot keeps %d types, want 3 (none, userTask, serviceTask): %q", got, p.snap.types)
	}
}
