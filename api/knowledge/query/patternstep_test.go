package query

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/index"
)

func limit(n int) *int { return &n }

// cells renders an answer's rows as text, a node as its id.
func cells(rows [][]any) []string {
	var out []string
	for _, r := range rows {
		var cs []string
		for _, c := range r {
			switch c := c.(type) {
			case ProjectedNode:
				cs = append(cs, c.ID)
			default:
				cs = append(cs, fmt.Sprint(c))
			}
		}
		out = append(out, strings.Join(cs, " "))
	}
	return out
}

// TestStrictQueriesRefuseAtBounds: a query that aggregates, orders, negates or
// matches optionally is refused at every bound but the result cap, which only
// shortens a whole answer.
func TestStrictQueriesRefuseAtBounds(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	b := &pq{}
	n := b.slot("n", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(n)})}}}
	count := b.returns(b.col("n", Agg{Fn: "count"}))
	b = &pq{}
	a, r, x := b.slot("a", SlotNode), b.slot("r", SlotRel), b.slot("b", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a, "application"), node(x)}, rel(r, graphmodel.Out))}}}
	ordered := b.returnAll()
	ordered.Return.OrderBy = []SortKey{{Expr: PropOf{Slot: x, Key: "id"}}}
	b = &pq{}
	n = b.slot("n", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(n)})}}}
	byID := b.returnAll()
	byID.Return.OrderBy = []SortKey{{Expr: PropOf{Slot: n, Key: "id"}}}

	for _, tc := range []struct {
		name  string
		q     PatternQuery
		lim   Limits
		bound string
	}{
		{"scan cap", count, Limits{ScanCap: 3}, PartialScanCap},
		{"row cap", count, Limits{RowCap: 5}, PartialRowCap},
		{"visit cap", ordered, Limits{VisitCap: 2}, PartialVisitCap},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(hiding(), tc.lim, clock).Match(context.Background(), pin, bob, tc.q)
			if !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), tc.bound) {
				t.Fatalf("err %v, want ErrTooLarge naming %s", err, tc.bound)
			}
		})
	}
	t.Run("deadline", func(t *testing.T) {
		calls := 0
		late := func() time.Time { calls++; return t0.Add(time.Duration(calls) * time.Second) }
		if _, err := New(hiding(), Limits{Deadline: 2 * time.Second}, late).Match(context.Background(), pin, bob, ordered); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("the result cap shortens an ordered answer", func(t *testing.T) {
		got := match(t, hiding(), Limits{ResultCap: 2}, pin, byID)
		whole := match(t, hiding(), unbounded, pin, byID)
		if got.Partial != PartialResultCap || !slices.Equal(cells(got.Rows), cells(whole.Rows)[:2]) {
			t.Fatalf("partial %q, rows %v of %v", got.Partial, cells(got.Rows), cells(whole.Rows))
		}
	})
	t.Run("a negated EXISTS in RETURN is strict", func(t *testing.T) {
		q := PatternQuery{Return: ProjectionStep{Columns: []Column{{Expr: Neg{X: Exists{}}}}}}
		if !strictQuery(q) || strictQuery(PatternQuery{Return: ProjectionStep{Columns: []Column{{Expr: Neg{X: Const{}}}}}}) {
			t.Fatal("strictQuery")
		}
	})
	t.Run("count is whole without a bound", func(t *testing.T) {
		if got := match(t, hiding(), unbounded, pin, count); fmt.Sprint(got.Rows) != fmt.Sprint([][]any{{int64(pin.Len())}}) {
			t.Fatalf("rows %v", got.Rows)
		}
	})
}

// TestPatternSteps pins down WITH, OPTIONAL MATCH, EXISTS, the aggregates,
// DISTINCT, ORDER BY, SKIP and LIMIT on the fixture estate.
func TestPatternSteps(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	ask := func(t *testing.T, q PatternQuery) []string {
		t.Helper()
		got := match(t, hiding(), unbounded, pin, q)
		if got.Partial != "" {
			t.Fatalf("partial %q", got.Partial)
		}
		return cells(got.Rows)
	}
	is := func(t *testing.T, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Fatalf("got %q\nwant %q", got, want)
		}
	}
	// processes: the application's three processes, by id.
	processes := func(b *pq) (int, int) {
		a, p := b.slot("a", SlotNode), b.slot("p", SlotNode)
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a, "application"), node(p)}, rel(b.slot("", SlotRel), graphmodel.Out, "contains"))}}}
		return a, p
	}

	t.Run("OPTIONAL MATCH keeps the rows it does not extend, with nulls", func(t *testing.T) {
		b := &pq{}
		_, p := processes(b)
		w := b.slot("w", SlotNode)
		b.q.Clauses = append(b.q.Clauses, PatternClause{Optional: true,
			Chains: []Chain{chain([]NodeStep{node(p), node(w)}, rel(b.slot("", SlotRel), graphmodel.Out, "uses"))}})
		q := b.returns(b.col("p", PropOf{Slot: p, Key: "id"}), b.col("w", PropOf{Slot: w, Key: "id"}))
		q.Return.OrderBy = []SortKey{{Expr: PropOf{Slot: p, Key: "id"}}}
		is(t, ask(t, q), proc1+" "+worker, proc3+" <nil>", proc2+" <nil>")
	})
	t.Run("a later MATCH from a null matches nothing", func(t *testing.T) {
		b := &pq{}
		_, p := processes(b)
		w, y := b.slot("w", SlotNode), b.slot("y", SlotNode)
		b.q.Clauses = append(b.q.Clauses,
			PatternClause{Optional: true, Chains: []Chain{chain([]NodeStep{node(p), node(w)}, rel(b.slot("", SlotRel), graphmodel.Out, "uses"))}},
			PatternClause{Chains: []Chain{chain([]NodeStep{node(w), node(y)}, rel(b.slot("", SlotRel), graphmodel.Both))}})
		q := b.returns(b.col("p", PropOf{Slot: p, Key: "id"}), b.col("y", PropOf{Slot: y, Key: "id"}))
		is(t, ask(t, q), proc1+" "+proc1)
	})
	t.Run("a LIMIT after OPTIONAL MATCH stops it", func(t *testing.T) {
		b := &pq{}
		n, x, y := b.slot("n", SlotNode), b.slot("x", SlotNode), b.slot("y", SlotNode)
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(n)})}},
			{Optional: true, Chains: []Chain{chain([]NodeStep{node(x)}), chain([]NodeStep{node(y)})}}}
		q := b.returns(b.col("n", SlotRef{Slot: n}))
		q.Return.Limit = limit(1)
		got := match(t, hiding(), unbounded, pin, q)
		if len(got.Rows) != 1 || got.Partial != "" {
			t.Fatalf("rows %v, partial %q", got.Rows, got.Partial)
		}
	})
	t.Run("NOT EXISTS is an anti-join, EXISTS a semi-join", func(t *testing.T) {
		for _, negate := range []bool{true, false} {
			b := &pq{}
			_, p := processes(b)
			sub := &PatternClause{Chains: []Chain{chain([]NodeStep{node(p), node(b.slot("", SlotNode))}, rel(b.slot("", SlotRel), graphmodel.Out, "uses"))}}
			var w Expr = Exists{Clause: sub, Outer: []int{p}}
			if negate {
				w = Not{X: w}
			}
			b.q.Clauses[0].Where = []Expr{w}
			q := b.returns(b.col("p", PropOf{Slot: p, Key: "id"}))
			q.Return.OrderBy = []SortKey{{Expr: SlotRef{Slot: q.Return.Columns[0].Slot}}}
			if negate {
				is(t, ask(t, q), proc3, proc2)
			} else {
				is(t, ask(t, q), proc1)
			}
		}
	})
	t.Run("aggregates", func(t *testing.T) {
		b := &pq{}
		a, p := processes(b)
		q := b.returns(b.col("a", PropOf{Slot: a, Key: "id"}), b.col("n", Agg{Fn: "count"}),
			b.col("ps", Agg{Fn: "collect", X: PropOf{Slot: p, Key: "name"}}),
			b.col("least", Agg{Fn: "min", X: PropOf{Slot: p, Key: "name"}}), b.col("most", Agg{Fn: "max", X: PropOf{Slot: p, Key: "name"}}),
			b.col("sum", Agg{Fn: "sum", X: Const{Value: int64(2)}}), b.col("fsum", Agg{Fn: "sum", X: Const{Value: 1.5}}),
			b.col("avg", Agg{Fn: "avg", X: Const{Value: int64(1)}}), b.col("bad", Agg{Fn: "sum", X: Const{Value: "x"}}),
			b.col("apps", Agg{Fn: "count", Distinct: true, X: SlotRef{Slot: a}}), b.col("none", Agg{Fn: "max", X: Const{}}))
		is(t, ask(t, q), app+" 3 [Approve order Invoice order Ship order] Approve order Ship order 6 4.5 1 <nil> 1 <nil>")
	})
	t.Run("aggregates of no rows", func(t *testing.T) {
		b := &pq{}
		_, p := processes(b)
		b.q.Clauses[0].Where = []Expr{Const{Value: false}}
		is(t, ask(t, b.returns(b.col("n", Agg{Fn: "count"}), b.col("c", Agg{Fn: "collect", X: SlotRef{Slot: p}}),
			b.col("s", Agg{Fn: "sum", X: Const{Value: int64(1)}}), b.col("avg", Agg{Fn: "avg", X: Const{Value: int64(1)}}),
			b.col("m", Agg{Fn: "min", X: SlotRef{Slot: p}}))), "0 [] 0 <nil> <nil>")
		b = &pq{}
		a, _ := processes(b)
		b.q.Clauses[0].Where = []Expr{Const{Value: false}}
		is(t, ask(t, b.returns(b.col("a", SlotRef{Slot: a}), b.col("n", Agg{Fn: "count"}))))
	})
	t.Run("WITH aggregates, then a MATCH goes on from what it carried", func(t *testing.T) {
		b := &pq{}
		a, _ := processes(b)
		wa := b.col("wa", SlotRef{Slot: a})
		n := b.col("n", Agg{Fn: "count"})
		b.q.Clauses = append(b.q.Clauses, PatternClause{With: &ProjectionStep{Columns: []Column{wa, n},
			Where: []Expr{Op{Op: ">", L: SlotRef{Slot: n.Slot}, R: Const{Value: int64(2)}}}}})
		c := b.slot("c", SlotNode)
		b.q.Clauses = append(b.q.Clauses, PatternClause{Chains: []Chain{chain([]NodeStep{node(wa.Slot), node(c)}, rel(b.slot("", SlotRel), graphmodel.Out, "contains"))}})
		q := b.returns(b.col("n", SlotRef{Slot: n.Slot}), b.col("c", PropOf{Slot: c, Key: "id"}))
		q.Return.OrderBy = []SortKey{{Expr: SlotRef{Slot: q.Return.Columns[1].Slot}, Desc: true}}
		is(t, ask(t, q), "3 "+proc2, "3 "+proc3, "3 "+proc1)
	})
	t.Run("a met LIMIT in WITH cuts what comes before it", func(t *testing.T) {
		b := &pq{}
		a, _ := processes(b)
		wa := b.col("wa", SlotRef{Slot: a})
		b.q.Clauses = append(b.q.Clauses, PatternClause{With: &ProjectionStep{Columns: []Column{wa}, Limit: limit(1)}})
		is(t, ask(t, b.returns(b.col("a", SlotRef{Slot: wa.Slot}))), app)
	})
	t.Run("DISTINCT, SKIP and LIMIT as the rows come", func(t *testing.T) {
		b := &pq{}
		a, _ := processes(b)
		q := b.returns(b.col("a", SlotRef{Slot: a}))
		q.Return.Distinct = true
		is(t, ask(t, q), app)
		q.Return.Distinct, q.Return.Skip, q.Return.Limit = false, 1, limit(5)
		is(t, ask(t, q), app, app)
	})
	t.Run("ORDER BY DESC puts null first", func(t *testing.T) {
		b := &pq{}
		n := b.slot("n", SlotNode)
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(n)})},
			Where: []Expr{Op{Op: "IN", L: PropOf{Slot: n, Key: "id"}, R: Const{Value: []any{proc1, worker}}}}}}
		q := b.returns(b.col("app", PropOf{Slot: n, Key: "application"}))
		q.Return.OrderBy = []SortKey{{Expr: SlotRef{Slot: q.Return.Columns[0].Slot}, Desc: true}}
		is(t, ask(t, q), "<nil>", "orders")
	})
	t.Run("an aggregate is no expression, and subqueries read their outer slots", func(t *testing.T) {
		var got []int
		Slots(ListOf{Items: []Expr{Agg{Fn: "count"}, Agg{Fn: "min", X: SlotRef{Slot: 4}}, Exists{Outer: []int{7, 8}}}}, func(s int) { got = append(got, s) })
		Slots(Const{}, func(s int) { got = append(got, s) })
		if !slices.Equal(got, []int{4, 7, 8}) || (Agg{Fn: "count"}).eval(nil) != nil {
			t.Fatalf("slots %v", got)
		}
	})
}

// TestPatternStepsFailClosed: an authorizer error inside an EXISTS, or after a
// barrier, answers nothing; so does a bad verification mode.
func TestPatternStepsFailClosed(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	b := &pq{}
	p := b.slot("p", SlotNode)
	sub := &PatternClause{Chains: []Chain{chain([]NodeStep{node(p), node(b.slot("", SlotNode))}, rel(b.slot("", SlotRel), graphmodel.Out))}}
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(p, "process")})}, Where: []Expr{Exists{Clause: sub, Outer: []int{p}}}}}
	exists := b.returnAll()
	b = &pq{}
	a := b.slot("a", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a, "application")})}}}
	wa, n := b.col("wa", SlotRef{Slot: a}), b.col("n", Agg{Fn: "count"})
	x := b.slot("x", SlotNode)
	b.q.Clauses = append(b.q.Clauses, PatternClause{With: &ProjectionStep{Columns: []Column{wa, n}}},
		PatternClause{Chains: []Chain{chain([]NodeStep{node(wa.Slot), node(x)}, rel(b.slot("", SlotRel), graphmodel.Out))}})
	afterBarrier := b.returns(b.col("x", SlotRef{Slot: x}))
	for name, q := range map[string]PatternQuery{"in EXISTS": exists, "after a barrier": afterBarrier} {
		az := hiding()
		az.failAt = 2
		if _, err := New(az, unbounded, clock).Match(context.Background(), pin, bob, q); !errors.Is(err, ErrAuthorization) {
			t.Errorf("%s: %v", name, err)
		}
	}
	b = &pq{}
	p = b.slot("p", SlotNode)
	w := b.slot("w", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(p, "process")})}},
		{Optional: true, Chains: []Chain{chain([]NodeStep{node(p), node(w)}, rel(b.slot("", SlotRel), graphmodel.Out))}}}
	az := hiding()
	az.failAt = 2
	if _, err := New(az, unbounded, clock).Match(context.Background(), pin, bob, b.returnAll()); !errors.Is(err, ErrAuthorization) {
		t.Errorf("in OPTIONAL MATCH: %v", err)
	}
	exists.Verification = "sometimes"
	if _, err := New(hiding(), unbounded, clock).Match(context.Background(), pin, bob, exists); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad verification mode: %v", err)
	}
}

// TestPatternValueOrder: ORDER BY's total order, and the keys of DISTINCT and
// grouping.
func TestPatternValueOrder(t *testing.T) {
	r1 := relVal{from: 1, e: index.Edge{Kind: "calls", Other: 2, Out: true}}
	r2 := relVal{from: 1, e: index.Edge{Kind: "uses", Other: 3, Out: true}}
	asc := []any{index.Ref(1), index.Ref(2), r1, r2, []any{int64(1)}, []any{int64(1), int64(2)}, []any{int64(2)},
		hopsVal{rels: []relVal{r1}}, hopsVal{rels: []relVal{r1, r2}}, hopsVal{rels: []relVal{r2}},
		pathVal{nodes: []index.Ref{1}}, pathVal{nodes: []index.Ref{1, 2}, rels: []relVal{r1}}, pathVal{nodes: []index.Ref{1, 2}, rels: []relVal{r2}},
		pathVal{nodes: []index.Ref{2}}, "a", "b", false, true, int64(1), 1.5, int64(2), nil}
	for i, a := range asc {
		for j, b := range asc {
			want := 0
			switch {
			case i < j:
				want = -1
			case i > j:
				want = 1
			}
			if got := order(a, b); got != want {
				t.Errorf("order(%v, %v) = %d, want %d", a, b, got, want)
			}
			if (keyOf(a) == keyOf(b)) != (i == j) {
				t.Errorf("keyOf(%v) = %q, keyOf(%v) = %q", a, keyOf(a), b, keyOf(b))
			}
		}
	}
	if keyOf(int64(3)) != keyOf(3.0) || keyOf(1e300) == keyOf(1e299) || keyOf(nil) == keyOf("~") {
		t.Fatal("keys of numbers")
	}
}

// TestValidateProjectionsAndSubqueries covers validatePattern's refusals of WITH,
// RETURN, aggregates and EXISTS.
func TestValidateProjectionsAndSubqueries(t *testing.T) {
	ok := func() PatternQuery {
		sub := &PatternClause{Chains: []Chain{chain([]NodeStep{node(0), node(3)}, rel(4, graphmodel.Out))}}
		return PatternQuery{
			Slots: []Slot{{"a", SlotNode}, {"wa", SlotNode}, {"n", SlotValue}, {"", SlotNode}, {"", SlotRel}, {"out", SlotValue}},
			Clauses: []PatternClause{
				{Chains: []Chain{chain([]NodeStep{node(0)})}, Where: []Expr{Exists{Clause: sub, Outer: []int{0}}},
					Optional: true},
				{With: &ProjectionStep{Columns: []Column{{Name: "wa", Slot: 1, Expr: SlotRef{Slot: 0}}, {Name: "n", Slot: 2, Expr: Agg{Fn: "count"}}},
					OrderBy: []SortKey{{Expr: SlotRef{Slot: 2}}}, Limit: limit(3), Where: []Expr{Const{Value: true}}}},
			},
			Return: ProjectionStep{Columns: []Column{{Name: "out", Slot: 5, Expr: Agg{Fn: "collect", Distinct: true, X: PropOf{Slot: 1, Key: "id"}}}}},
		}
	}
	if err := validatePattern(ok()); err != nil {
		t.Fatalf("the valid plan: %v", err)
	}
	constant := ok()
	constant.Clauses[0].Where[0].(Exists).Clause.Chains[0].Rels[0].Props = []PropEq{{Key: "kind",
		Value: ListOf{Items: []Expr{Neg{X: Const{Value: int64(1)}}}}}}
	if err := validatePattern(constant); err != nil {
		t.Fatalf("a constant list in a relationship property map: %v", err)
	}
	with := func(q *PatternQuery) *ProjectionStep { return q.Clauses[1].With }
	// exists spoils a copy of the EXISTS and puts it in place of the shared one.
	exists := func(f func(x *Exists)) func(*PatternQuery) {
		return func(q *PatternQuery) {
			x := q.Clauses[0].Where[0].(Exists)
			c := *x.Clause
			c.Chains = []Chain{{Path: -1, Nodes: slices.Clone(c.Chains[0].Nodes), Rels: slices.Clone(c.Chains[0].Rels)}}
			x.Clause = &c
			f(&x)
			q.Clauses[0].Where = []Expr{x}
		}
	}
	for name, spoil := range map[string]func(*PatternQuery){
		"a WITH with a pattern":       func(q *PatternQuery) { q.Clauses[1].Chains = q.Clauses[0].Chains },
		"a MATCH without a pattern":   func(q *PatternQuery) { q.Clauses[0].Chains = nil },
		"no columns":                  func(q *PatternQuery) { q.Return.Columns = nil },
		"a column slot out of range":  func(q *PatternQuery) { with(q).Columns[0].Slot = 9 },
		"a slot projected twice":      func(q *PatternQuery) { with(q).Columns[1].Slot = 1 },
		"a node column of a value":    func(q *PatternQuery) { with(q).Columns[0].Expr = Const{} },
		"a node column of a rel":      func(q *PatternQuery) { with(q).Columns[0].Expr = SlotRef{Slot: 4} },
		"an unknown aggregate":        func(q *PatternQuery) { with(q).Columns[1].Expr = Agg{Fn: "median", X: Const{}} },
		"count(DISTINCT *)":           func(q *PatternQuery) { with(q).Columns[1].Expr = Agg{Fn: "count", Distinct: true} },
		"sum(*)":                      func(q *PatternQuery) { with(q).Columns[1].Expr = Agg{Fn: "sum"} },
		"a bad aggregate argument":    func(q *PatternQuery) { with(q).Columns[1].Expr = Agg{Fn: "sum", X: SlotRef{Slot: 9}} },
		"a bad column":                func(q *PatternQuery) { with(q).Columns[1].Expr = SlotRef{Slot: 9} },
		"an aggregate in ORDER BY":    func(q *PatternQuery) { with(q).OrderBy[0].Expr = Agg{Fn: "count"} },
		"a negative SKIP":             func(q *PatternQuery) { with(q).Skip = -1 },
		"a negative LIMIT":            func(q *PatternQuery) { with(q).Limit = limit(-1) },
		"a bad WITH condition":        func(q *PatternQuery) { with(q).Where = []Expr{SlotRef{Slot: 9}} },
		"EXISTS without a pattern":    func(q *PatternQuery) { q.Clauses[0].Where[0] = Exists{} },
		"EXISTS of a bad outer slot":  exists(func(x *Exists) { x.Outer = []int{9} }),
		"an optional EXISTS":          exists(func(x *Exists) { x.Clause.Optional = true }),
		"a WITH in EXISTS":            exists(func(x *Exists) { x.Clause.With = &ProjectionStep{} }),
		"a bad pattern in EXISTS":     exists(func(x *Exists) { x.Clause.Chains = []Chain{{Path: -1}} }),
		"a rel property of EXISTS":    exists(func(x *Exists) { x.Clause.Chains[0].Rels[0].Props = []PropEq{{Key: "kind", Value: Exists{}}} }),
		"a rel property of a pointer": exists(func(x *Exists) { x.Clause.Chains[0].Rels[0].Props = []PropEq{{Key: "kind", Value: &Const{}}} }),
	} {
		q := ok()
		spoil(&q)
		if err := validatePattern(q); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
