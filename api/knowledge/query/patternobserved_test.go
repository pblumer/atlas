package query

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/index"
)

// fakeObserver answers from fixed numbers and records what it was asked.
type fakeObserver struct {
	nodes map[string]ObservedNode
	taken map[EdgeKey]int64
	calls int
	asked []string
	err   error
}

func (f *fakeObserver) observe(_ context.Context, nodes []string, edges []Via) (Observed, error) {
	f.calls++
	f.asked = append(f.asked, nodes...)
	for _, e := range edges {
		f.asked = append(f.asked, e.Edge+" "+e.From+" "+e.To)
	}
	return Observed{Nodes: f.nodes, Taken: f.taken}, f.err
}

func n64(n int64) *int64 { return &n }

// TestPatternObserved: observed properties are read for the visible nodes and
// relationships of the rows only, a chunk at a time, and null where there are none.
func TestPatternObserved(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	obs := &fakeObserver{
		nodes: map[string]ObservedNode{proc1: {Live: n64(3), Completed: n64(9), Severity: "critical"}, proc3: {Live: n64(0)}},
		taken: map[EdgeKey]int64{{Edge: "calls", From: proc1, To: proc2}: 7},
	}
	b := &pq{}
	p, c, x := b.slot("p", SlotNode), b.slot("c", SlotRel), b.slot("x", SlotNode)
	b.q.Clauses = []PatternClause{
		{Chains: []Chain{chain([]NodeStep{node(p, "process")})}, Where: []Expr{Null{X: PropOf{Slot: p, Key: "live"}, Not: true}}},
		{Optional: true, Chains: []Chain{chain([]NodeStep{node(p), node(x)}, rel(c, graphmodel.Out))}},
	}
	q := b.returns(b.col("p", PropOf{Slot: p, Key: "id"}), b.col("live", PropOf{Slot: p, Key: "live"}),
		b.col("completed", PropOf{Slot: p, Key: "completed"}), b.col("severity", PropOf{Slot: p, Key: "severity"}),
		b.col("x", PropOf{Slot: x, Key: "id"}), b.col("taken", PropOf{Slot: c, Key: "taken"}), b.col("xsev", PropOf{Slot: x, Key: "severity"}))
	q.Return.OrderBy = []SortKey{{Expr: SlotRef{Slot: q.Return.Columns[0].Slot}}, {Expr: SlotRef{Slot: q.Return.Columns[4].Slot}}}
	got, err := New(hiding(worker), unbounded, clock).WithObserver(obs.observe).Match(context.Background(), pin, bob, q)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		proc1 + " 3 9 critical " + capA + " <nil> <nil>",
		proc1 + " 3 9 critical " + proc2 + " 7 <nil>",
		proc3 + " 0 <nil> <nil> " + capB + " <nil> <nil>",
	}
	if have := cells(got.Rows); !slices.Equal(have, want) {
		t.Fatalf("rows %q\nwant %q", have, want)
	}
	if slices.Contains(obs.asked, worker) || slices.ContainsFunc(obs.asked, func(s string) bool { return s == "uses "+proc1+" "+worker }) {
		t.Fatalf("the hidden worker was asked about: %q", obs.asked)
	}
	if obs.calls > 4 {
		t.Fatalf("%d calls to the observer for one small answer", obs.calls)
	}

	t.Run("an engine without an observer refuses", func(t *testing.T) {
		if _, err := New(hiding(), unbounded, clock).Match(context.Background(), pin, bob, q); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("an observer's error ends the query", func(t *testing.T) {
		bad := &fakeObserver{err: errOwner}
		if _, err := New(hiding(), unbounded, clock).WithObserver(bad.observe).Match(context.Background(), pin, bob, q); !errors.Is(err, errOwner) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("WITH's WHERE reads a node no chunk read", func(t *testing.T) {
		b := &pq{}
		p := b.slot("p", SlotNode)
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(p, "process")})}}}
		wp := b.col("wp", SlotRef{Slot: p})
		b.q.Clauses = append(b.q.Clauses, PatternClause{With: &ProjectionStep{Columns: []Column{wp},
			Where: []Expr{Op{Op: ">", L: PropOf{Slot: wp.Slot, Key: "live"}, R: Const{Value: int64(1)}}}}})
		got, err := New(hiding(), unbounded, clock).WithObserver(obs.observe).Match(context.Background(), pin, bob, b.returns(b.col("p", PropOf{Slot: wp.Slot, Key: "id"})))
		if err != nil || !slices.Equal(cells(got.Rows), []string{proc1}) {
			t.Fatalf("rows %v, err %v", got.Rows, err)
		}
	})
	t.Run("a stopped query asks nothing more", func(t *testing.T) {
		m := &matcher{stop: true, obsNode: map[index.Ref]ObservedNode{}, obsRel: map[relKey]any{}, pin: pin, observe: obs.observe}
		before := obs.calls
		m.fetch([]index.Ref{0}, nil)
		if obs.calls != before {
			t.Fatal("asked")
		}
	})
}

// TestReadsObserved finds an observed property wherever a query reads it.
func TestReadsObserved(t *testing.T) {
	live := Neg{X: PropOf{Slot: 0, Key: "live"}}
	sub := &PatternClause{Where: []Expr{Op{Op: "=", L: Const{}, R: live}}}
	for name, q := range map[string]PatternQuery{
		"in EXISTS":           {Clauses: []PatternClause{{Where: []Expr{Not{X: Exists{Clause: sub}}}}}},
		"in WITH's ORDER BY":  {Clauses: []PatternClause{{With: &ProjectionStep{OrderBy: []SortKey{{Expr: live}}}}}},
		"in WITH's WHERE":     {Clauses: []PatternClause{{With: &ProjectionStep{Where: []Expr{Null{X: live}}}}}},
		"in an aggregate":     {Return: ProjectionStep{Columns: []Column{{Expr: Agg{Fn: "sum", X: live}}}}},
		"in a list in RETURN": {Return: ProjectionStep{Columns: []Column{{Expr: ListOf{Items: []Expr{live}}}}}},
	} {
		if !readsObserved(q) {
			t.Errorf("%s: not found", name)
		}
	}
	if readsObserved(PatternQuery{Return: ProjectionStep{Columns: []Column{{Expr: Agg{Fn: "count"}}, {Expr: PropOf{Key: "id"}}}}}) {
		t.Fatal("found where there is none")
	}
}
