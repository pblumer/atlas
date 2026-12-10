package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

// unbounded lifts every bound, so a differential test compares whole answers.
var unbounded = Limits{VisitCap: 1 << 30, Deadline: time.Hour, ScanCap: 1 << 30, RowCap: 1 << 30, ResultCap: 1 << 30}

// pq builds pattern queries for tests: n declares a node slot, r a relationship slot.
type pq struct{ q PatternQuery }

func (b *pq) slot(name string, t SlotType) int {
	b.q.Slots = append(b.q.Slots, Slot{Name: name, Type: t})
	return len(b.q.Slots) - 1
}

func node(slot int, kinds ...string) NodeStep { return NodeStep{Slot: slot, Kinds: kinds} }

func rel(slot int, dir graphmodel.Direction, kinds ...string) RelStep {
	return RelStep{Slot: slot, Kinds: kinds, Dir: dir, Min: 1, Max: 1}
}

func hops(slot int, dir graphmodel.Direction, lo, hi int, kinds ...string) RelStep {
	return RelStep{Slot: slot, Kinds: kinds, Dir: dir, Hops: true, Min: lo, Max: hi}
}

func chain(nodes []NodeStep, rels ...RelStep) Chain { return Chain{Path: -1, Nodes: nodes, Rels: rels} }

func (b *pq) returnAll() PatternQuery {
	for s, sl := range b.q.Slots {
		if sl.Name != "" {
			b.q.Return = append(b.q.Return, Column{Name: sl.Name, Expr: SlotRef{Slot: s}})
		}
	}
	return b.q
}

func match(t *testing.T, az *rule, lim Limits, pin *index.Pin, q PatternQuery) PatternAnswer {
	t.Helper()
	a, err := New(az, lim, clock).Match(context.Background(), pin, bob, q)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	return a
}

// rowsOf renders rows as sorted JSON lines: a plain match has no order.
func rowsOf(t *testing.T, rows [][]any) []string {
	t.Helper()
	out := make([]string, len(rows))
	for i, r := range rows {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = string(b)
	}
	slices.Sort(out)
	return out
}

// naiveMatch answers q over the materialized visible subgraph: every node and
// statement decided one at a time up front, then every binding enumerated in
// pattern order by backtracking, with no anchors, batches, chunks or caps.
func naiveMatch(t *testing.T, pin *index.Pin, az *rule, q PatternQuery) [][]any {
	t.Helper()
	m := &matcher{pin: pin, q: q, p: plan{validAt: t0.UnixNano(), mode: Default}}
	if err := m.p.filters(q.Time, q.Verification, t0); err != nil {
		t.Fatal(err)
	}
	seen := func(id string) bool { return !az.hidden[id] }
	vis := map[index.Ref]bool{}
	for i := range pin.Len() {
		id, _ := pin.Node(index.Ref(i))
		vis[index.Ref(i)] = seen(id.String())
	}
	adj := func(at index.Ref, dir graphmodel.Direction) []index.Edge {
		var out []index.Edge
		for _, d := range []graphmodel.Direction{graphmodel.Out, graphmodel.In} {
			if dir != graphmodel.Both && dir != d {
				continue
			}
			pin.Neighbours(at, d, index.AllKinds, func(e index.Edge) bool {
				if m.p.admits(e) && vis[e.Other] && (e.Assertion.IsZero() || seen("assertion:"+e.Assertion.String())) {
					out = append(out, e)
				}
				return true
			})
		}
		return out
	}
	kindOK := func(n NodeStep, r index.Ref) bool {
		id, _ := pin.Node(r)
		return len(n.Kinds) == 0 || slices.Contains(n.Kinds, id.Kind())
	}
	used := func(row []any, slots []int, k relKey) bool {
		for _, s := range slots {
			switch v := row[s].(type) {
			case relVal:
				if v.key() == k {
					return true
				}
			case hopsVal:
				for _, x := range v.rels {
					if x.key() == k {
						return true
					}
				}
			}
		}
		return false
	}
	rows := [][]any{make([]any, len(q.Slots))}
	for _, cl := range q.Clauses {
		var clauseRels []int
		for _, ch := range cl.Chains {
			var next [][]any
			for _, row := range rows {
				var starts []index.Ref
				if r, ok := row[ch.Nodes[0].Slot].(index.Ref); ok {
					starts = []index.Ref{r}
				} else {
					for i := range pin.Len() {
						starts = append(starts, index.Ref(i))
					}
				}
				for _, s := range starts {
					if !vis[s] || !kindOK(ch.Nodes[0], s) {
						continue
					}
					r0 := slices.Clone(row)
					r0[ch.Nodes[0].Slot] = s
					partial := [][]any{r0}
					for i, rs := range ch.Rels {
						to := ch.Nodes[i+1]
						prior := slices.Clone(clauseRels)
						var grown [][]any
						for _, pr := range partial {
							var walk func(at index.Ref, rels []relVal, nodes []index.Ref)
							walk = func(at index.Ref, rels []relVal, nodes []index.Ref) {
								if len(rels) >= rs.Min {
									if b, ok := pr[to.Slot].(index.Ref); (!ok || b == at) && kindOK(to, at) {
										nr := slices.Clone(pr)
										nr[to.Slot] = at
										if rs.Hops {
											h := hopsVal{rels: slices.Clone(rels)}
											if len(nodes) > 1 {
												h.nodes = slices.Clone(nodes[:len(nodes)-1])
											}
											nr[rs.Slot] = h
										} else {
											nr[rs.Slot] = rels[0]
										}
										grown = append(grown, nr)
									}
								}
								if len(rels) == rs.Max {
									return
								}
								for _, e := range adj(at, rs.Dir) {
									rv := relVal{from: at, e: e}
									if len(rs.Kinds) > 0 && !slices.Contains(rs.Kinds, e.Kind) {
										continue
									}
									ok := !used(pr, prior, rv.key())
									for _, x := range rels {
										ok = ok && x.key() != rv.key()
									}
									for _, p := range rs.Props {
										ok = ok && equal3(relProp(rv, p.Key), p.Value.eval(&rowCtx{m: m})) == true
									}
									if ok {
										walk(e.Other, append(slices.Clip(rels), rv), append(slices.Clip(nodes), e.Other))
									}
								}
							}
							walk(pr[ch.Nodes[i].Slot].(index.Ref), nil, nil)
						}
						partial = grown
						clauseRels = append(clauseRels, rs.Slot)
					}
					if ch.Path >= 0 {
						for _, pr := range partial {
							p := pathVal{nodes: []index.Ref{pr[ch.Nodes[0].Slot].(index.Ref)}}
							for i, rs := range ch.Rels {
								switch v := pr[rs.Slot].(type) {
								case relVal:
									p.rels = append(p.rels, v)
									p.nodes = append(p.nodes, pr[ch.Nodes[i+1].Slot].(index.Ref))
								case hopsVal:
									p.rels = append(p.rels, v.rels...)
									p.nodes = append(p.nodes, v.nodes...)
									if len(v.rels) > 0 {
										p.nodes = append(p.nodes, pr[ch.Nodes[i+1].Slot].(index.Ref))
									}
								}
							}
							pr[ch.Path] = p
						}
					}
					next = append(next, partial...)
				}
			}
			rows = next
		}
		var kept [][]any
		for _, row := range rows {
			ok := true
			for _, w := range cl.Where {
				ok = ok && w.eval(&rowCtx{m: m, row: row}) == true
			}
			if ok {
				kept = append(kept, row)
			}
		}
		rows = kept
	}
	g := &graphOf{m: m, nodes: map[index.Ref]bool{}, edges: map[relKey]bool{}, out: &PatternGraph{}}
	out := make([][]any, len(rows))
	for i, row := range rows {
		out[i] = make([]any, len(q.Return))
		for j, c := range q.Return {
			out[i][j] = g.render(c.Expr.eval(&rowCtx{m: m, row: row}))
		}
	}
	return out
}

// randomPattern makes a random pattern query over g: chains of up to three nodes,
// shared variables, variable lengths, paths, and conditions that reach every way a
// node is found (by id, by kind, by scan).
func (g *generated) randomPattern(rng *rand.Rand) PatternQuery {
	b := &pq{}
	b.q.Verification = []string{"", VerifiedOnly, IncludeRetired}[rng.IntN(3)]
	if rng.IntN(4) == 0 {
		at := t0.Add(-time.Duration(rng.IntN(100)) * 24 * time.Hour)
		b.q.Time = &Time{ValidAt: &at}
	}
	kinds := append(slices.Clone(ownedKinds), "policy", "source")
	var edgeNames []string
	for _, ek := range graphmodel.EdgeKinds() {
		edgeNames = append(edgeNames, ek.Name)
	}
	var nodes, paths []int
	anyID := func() string {
		if rng.IntN(8) == 0 {
			return "not-an-id"
		}
		ns := g.nodes[kinds[rng.IntN(len(kinds))]]
		return ns[rng.IntN(len(ns))]
	}
	for range 1 + rng.IntN(2) {
		var cl PatternClause
		var rels []int
		for range 1 + rng.IntN(2) {
			ch := Chain{Path: -1}
			if rng.IntN(5) == 0 {
				ch.Path = b.slot(fmt.Sprintf("p%d", len(b.q.Slots)), SlotPath)
				paths = append(paths, ch.Path)
			}
			// After the first pattern, a pattern joins what is bound, or is one node of
			// one kind: a cartesian product of whole scans would measure the naive
			// evaluator, not the executor.
			n := 1 + rng.IntN(3)
			joined := len(nodes) > 0 && rng.IntN(4) != 0
			lone := len(nodes) > 0 && !joined
			if lone {
				n = 1
			}
			for i := range n {
				var ns NodeStep
				if (i == 0 && joined) || (len(nodes) > 0 && rng.IntN(4) == 0 && !lone) {
					ns.Slot = nodes[rng.IntN(len(nodes))]
				} else {
					name := fmt.Sprintf("n%d", len(b.q.Slots))
					if rng.IntN(6) == 0 {
						name = ""
					}
					ns.Slot = b.slot(name, SlotNode)
					nodes = append(nodes, ns.Slot)
				}
				for range rng.IntN(3) {
					if rng.IntN(3) == 0 || lone {
						ns.Kinds = append(ns.Kinds, kinds[rng.IntN(len(kinds))])
					}
				}
				if lone && len(ns.Kinds) == 0 {
					ns.Kinds = []string{kinds[rng.IntN(len(kinds))]}
				}
				ch.Nodes = append(ch.Nodes, ns)
				if i == n-1 {
					break
				}
				rs := rel(0, graphmodel.Direction(1+rng.IntN(3)))
				if rng.IntN(3) == 0 {
					for range 1 + rng.IntN(3) {
						rs.Kinds = append(rs.Kinds, edgeNames[rng.IntN(len(edgeNames))])
					}
				}
				typ := SlotRel
				if rng.IntN(3) == 0 {
					rs.Hops, rs.Min = true, rng.IntN(2)
					rs.Max = max(1, rs.Min+rng.IntN(3))
					typ = SlotHops
				}
				if rng.IntN(5) == 0 {
					rs.Props = []PropEq{{Key: "provenance", Value: Const{Value: []string{"owner", "statement"}[rng.IntN(2)]}}}
				}
				rs.Slot = b.slot(fmt.Sprintf("r%d", len(b.q.Slots)), typ)
				if typ == SlotRel {
					rels = append(rels, rs.Slot)
				}
				ch.Rels = append(ch.Rels, rs)
			}
			cl.Chains = append(cl.Chains, ch)
		}
		for range rng.IntN(2) {
			s := nodes[rng.IntN(len(nodes))]
			var w Expr
			switch rng.IntN(7) {
			case 0:
				w = Op{Op: "=", L: PropOf{Slot: s, Key: "kind"}, R: Const{Value: kinds[rng.IntN(len(kinds))]}}
			case 1:
				w = Op{Op: "=", L: Const{Value: anyID()}, R: PropOf{Slot: s, Key: "id"}}
			case 2:
				w = Not{X: Op{Op: "STARTS WITH", L: PropOf{Slot: s, Key: "id"}, R: Const{Value: "process:"}}}
			case 3:
				w = Null{X: PropOf{Slot: s, Key: "application"}, Not: rng.IntN(2) == 0}
			case 4:
				w = Op{Op: "OR", L: Op{Op: "=", L: PropOf{Slot: s, Key: "layer"}, R: Const{Value: "modeled"}},
					R: Op{Op: "CONTAINS", L: PropOf{Slot: s, Key: "id"}, R: Const{Value: "1"}}}
			case 5:
				if len(rels) > 0 {
					w = Op{Op: "IN", L: PropOf{Slot: rels[rng.IntN(len(rels))], Key: "verification"},
						R: ListOf{Items: []Expr{Const{Value: "verified"}, Const{Value: "unverified"}}}}
				}
			case 6:
				if len(paths) > 0 {
					w = Op{Op: ">=", L: Fn{Name: "length", Slot: paths[rng.IntN(len(paths))]}, R: Const{Value: int64(2)}}
				}
			}
			if w != nil {
				cl.Where = append(cl.Where, w)
			}
		}
		b.q.Clauses = append(b.q.Clauses, cl)
	}
	q := b.returnAll()
	for _, p := range paths {
		q.Return = append(q.Return, Column{Name: fmt.Sprintf("nodes%d", p), Expr: Fn{Name: "nodes", Slot: p}},
			Column{Name: fmt.Sprintf("rels%d", p), Expr: Fn{Name: "relationships", Slot: p}})
	}
	return q
}

// TestPatternBatchedEqualsNaive is the differential visibility test (ADR-0592 §6):
// the lazy, batched, anchored executor answers exactly what a naive evaluator
// answers over the materialized visible subgraph, on random estates with random
// hidden sets and random patterns.
func TestPatternBatchedEqualsNaive(t *testing.T) {
	answered, nonEmpty, rows := 0, 0, 0
	for seed := range 100 {
		rng := rand.New(rand.NewPCG(uint64(seed), 7))
		g := generate(t, rng)
		e := New(g.rule, unbounded, clock)
		for qi := range 25 {
			q := g.randomPattern(rng)
			got, err := e.Match(context.Background(), g.pin, bob, q)
			if err != nil {
				t.Fatalf("seed %d query %d: %v", seed, qi, err)
			}
			want := rowsOf(t, naiveMatch(t, g.pin, g.rule, q))
			if have := rowsOf(t, got.Rows); !slices.Equal(have, want) || got.Partial != "" {
				t.Fatalf("seed %d query %d %+v:\nbatched %d rows (partial %q)\nnaive   %d rows\nfirst difference: %s",
					seed, qi, q, len(have), got.Partial, len(want), firstDiff(have, want))
			}
			answered++
			if len(want) > 0 {
				nonEmpty++
			}
			rows += len(want)
		}
	}
	t.Logf("%d of %d random patterns matched, %d rows in all", nonEmpty, answered, rows)
	if nonEmpty < answered/4 {
		t.Fatalf("only %d of %d random patterns matched anything", nonEmpty, answered)
	}
}

func firstDiff(a, b []string) string {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return a[i] + "\n  vs " + b[i]
		}
	}
	return "one is a prefix of the other"
}

// TestHiddenNodesLeaveNoTrace: answers, counts and partial are the same with no
// hidden nodes and with a thousand of them, wired into the visible estate.
func TestHiddenNodesLeaveNoTrace(t *testing.T) {
	_, plain := pinOf(t, estate(), assertions())
	o := estate()
	var st statements = assertions()
	az := hiding()
	for i := range 1000 {
		h := fmt.Sprintf("process:orders/Hidden%04d", i)
		o.node(h, "secret")
		az.hidden[h] = true
		o.edge(proc1, "calls", h)
		o.edge(h, "calls", proc3)
		o.edge(h, "realizes", capB)
		if i%10 == 0 {
			hp := fmt.Sprintf("policy:01890a5d-ac96-774b-bcce-%012d", 900000+i)
			az.hidden[hp] = true
			st = append(st, stmt(1000+i, hp, "governs", proc2, native.VerificationVerified))
		}
	}
	_, noisy := pinOf(t, o, st)

	b := &pq{}
	a, c, x := b.slot("a", SlotNode), b.slot("c", SlotHops), b.slot("b", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a, "process"), node(x)}, hops(c, graphmodel.Out, 1, 3, "calls"))}}}
	calls := b.returnAll()

	b = &pq{}
	n := b.slot("n", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(n)})}}}
	scan := b.returnAll()

	b = &pq{}
	p, gv, y := b.slot("p", SlotNode), b.slot("g", SlotRel), b.slot("x", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(p, "policy"), node(y)}, rel(gv, graphmodel.Out, "governs"))}}}
	governs := b.returnAll()

	b = &pq{}
	r1, cp := b.slot("r", SlotRel), b.slot("c", SlotNode)
	pr := b.slot("p", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(pr, "process"), node(cp, "capability")}, rel(r1, graphmodel.Both, "realizes"))}}}
	realizes := b.returnAll()

	for _, tc := range []struct {
		name string
		q    PatternQuery
		lim  Limits
	}{
		{"calls, whole", calls, unbounded},
		{"calls, at the visit cap", calls, Limits{VisitCap: 2}},
		{"scan, whole", scan, unbounded},
		{"scan, at the scan cap", scan, Limits{ScanCap: 4}},
		{"governs", governs, unbounded},
		{"governs, at the result cap", governs, Limits{ResultCap: 1}},
		{"realizes, at the row cap", realizes, Limits{RowCap: 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := match(t, hiding(), tc.lim, plain, tc.q)
			got := match(t, az, tc.lim, noisy, tc.q)
			want.IndexBuiltAt, got.IndexBuiltAt = time.Time{}, time.Time{}
			wj, _ := json.Marshal(want)
			gj, _ := json.Marshal(got)
			if string(wj) != string(gj) {
				t.Fatalf("hidden nodes changed the answer:\nwithout %s\nwith    %s", wj, gj)
			}
		})
	}
}

// TestPatternBounds: every bound ends a plain match with a partial answer that
// keeps the rows already complete.
func TestPatternBounds(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	b := &pq{}
	n := b.slot("n", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(n)})}}}
	scan := b.returnAll()
	b = &pq{}
	a, r, x := b.slot("a", SlotNode), b.slot("r", SlotRel), b.slot("b", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a, "application"), node(x)}, rel(r, graphmodel.Out))}}}
	contains := b.returnAll()

	whole := match(t, hiding(), unbounded, pin, scan)
	if whole.Partial != "" || len(whole.Rows) != whole.Scanned || whole.Scanned < 10 {
		t.Fatalf("whole scan: %d rows, %d scanned, partial %q", len(whole.Rows), whole.Scanned, whole.Partial)
	}
	for _, tc := range []struct {
		name    string
		q       PatternQuery
		lim     Limits
		partial string
		rows    int
	}{
		{"scan cap", scan, Limits{ScanCap: 3}, PartialScanCap, 3},
		{"row cap", scan, Limits{RowCap: 5}, PartialRowCap, 5},
		{"result cap", scan, Limits{ResultCap: 2}, PartialResultCap, 2},
		{"visit cap", contains, Limits{VisitCap: 2}, PartialVisitCap, 2},
		{"exactly at the result cap is whole", contains, Limits{ResultCap: 3}, "", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := match(t, hiding(), tc.lim, pin, tc.q)
			if got.Partial != tc.partial || len(got.Rows) != tc.rows {
				t.Fatalf("partial %q with %d rows, want %q with %d", got.Partial, len(got.Rows), tc.partial, tc.rows)
			}
		})
	}

	t.Run("deadline", func(t *testing.T) {
		calls := 0
		late := func() time.Time { calls++; return t0.Add(time.Duration(calls) * time.Second) }
		got, err := New(hiding(), Limits{Deadline: 2 * time.Second}, late).Match(context.Background(), pin, bob, contains)
		if err != nil || got.Partial != PartialDeadline {
			t.Fatalf("partial %q, err %v", got.Partial, err)
		}
	})
	t.Run("a context cancelled between two levels stops", func(t *testing.T) {
		b := &pq{}
		a, h, x := b.slot("a", SlotNode), b.slot("h", SlotHops), b.slot("b", SlotNode)
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a), node(x)}, hops(h, graphmodel.Out, 1, 3))},
			Where: []Expr{Op{Op: "=", L: PropOf{Slot: a, Key: "id"}, R: Const{Value: app}}}}}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		az := &cancelSecond{rule: hiding(), cancel: cancel}
		if _, err := New(az, unbounded, clock).Match(ctx, pin, bob, b.returnAll()); !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v", err)
		}
	})
	t.Run("a cancelled context stops", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := New(hiding(), unbounded, clock).Match(ctx, pin, bob, contains); !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v", err)
		}
	})
}

// cancelSecond cancels the query once its second batch is decided: after the lookup
// and the first level of an expansion.
type cancelSecond struct {
	*rule
	cancel func()
}

func (c *cancelSecond) Decide(ctx context.Context, p *httpapi.Principal, a objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	err := c.rule.Decide(ctx, p, a, objs, out)
	if c.calls == 2 {
		c.cancel()
	}
	return err
}

// TestPatternFailsClosed: an authorizer error at a scan, a lookup or an expansion
// answers nothing.
func TestPatternFailsClosed(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	b := &pq{}
	a, r, x := b.slot("a", SlotNode), b.slot("r", SlotRel), b.slot("b", SlotNode)
	b.q.Clauses = []PatternClause{{
		Chains: []Chain{chain([]NodeStep{node(a), node(x)}, rel(r, graphmodel.Out))},
		Where:  []Expr{Op{Op: "=", L: PropOf{Slot: a, Key: "id"}, R: Const{Value: app}}},
	}}
	lookup := b.returnAll()
	b = &pq{}
	n := b.slot("n", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(n)})}}}
	scan := b.returnAll()
	for name, tc := range map[string]struct {
		q      PatternQuery
		failAt int
	}{
		"scan":      {scan, 1},
		"lookup":    {lookup, 1},
		"expansion": {lookup, 2},
	} {
		t.Run(name, func(t *testing.T) {
			az := hiding()
			az.failAt = tc.failAt
			got, err := New(az, unbounded, clock).Match(context.Background(), pin, bob, tc.q)
			if !errors.Is(err, ErrAuthorization) || got.Rows != nil {
				t.Fatalf("err %v, rows %v", err, got.Rows)
			}
		})
	}
}

// TestPatternAnswers pins down the rendering: columns, nodes, relationships,
// paths, the graph, the lookup that finds nothing, and the times of a past answer.
func TestPatternAnswers(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	b := &pq{}
	p, g, c, path := b.slot("p", SlotNode), b.slot("g", SlotRel), b.slot("c", SlotNode), b.slot("path", SlotPath)
	q := b.q
	q.Clauses = []PatternClause{{
		Chains: []Chain{{Path: path, Nodes: []NodeStep{node(p, "policy"), node(c, "capability")}, Rels: []RelStep{rel(g, graphmodel.Out, "governs")}}},
		Where:  []Expr{Op{Op: "=", L: PropOf{Slot: g, Key: "verification"}, R: Const{Value: "verified"}}},
	}}
	q.Return = []Column{
		{Name: "c.name", Expr: PropOf{Slot: c, Key: "name"}},
		{Name: "g", Expr: SlotRef{Slot: g}},
		{Name: "length(path)", Expr: Fn{Name: "length", Slot: path}},
		{Name: "path", Expr: SlotRef{Slot: path}},
		{Name: "props", Expr: ListOf{Items: []Expr{PropOf{Slot: g, Key: "provenance"}, PropOf{Slot: g, Key: "statement"},
			PropOf{Slot: g, Key: "validFrom"}, PropOf{Slot: g, Key: "validTo"}, PropOf{Slot: g, Key: "layer"}, PropOf{Slot: g, Key: "kind"},
			PropOf{Slot: p, Key: "state"}, PropOf{Slot: p, Key: "application"}, PropOf{Slot: p, Key: "name"}}}},
	}
	got := match(t, hiding(), unbounded, pin, q)
	if !slices.Equal(got.Columns, []string{"c.name", "g", "length(path)", "path", "props"}) || len(got.Rows) != 1 {
		t.Fatalf("columns %v, rows %v", got.Columns, got.Rows)
	}
	row := got.Rows[0]
	via := row[1].(Via)
	pv := row[3].(PathValue)
	props := row[4].([]any)
	if row[0] != "Order capture" || via.From != pol || via.To != capA || via.Verification != "verified" || row[2] != int64(1) ||
		len(pv.Nodes) != 2 || pv.Nodes[1].Label != "Order capture" || len(pv.Relationships) != 1 ||
		props[0] != "statement" || props[1] != uid(1).String() || props[2] != "1970-01-01T00:00:00Z" || props[3] != nil ||
		props[4] != "asserted" || props[5] != "governs" || props[6] != "resolved" || props[7] != nil || props[8] != nil {
		t.Fatalf("row %#v", row)
	}
	if len(got.Graph.Nodes) != 2 || len(got.Graph.Edges) != 1 {
		t.Fatalf("graph %+v", got.Graph)
	}

	t.Run("an owner's relationship has no statement", func(t *testing.T) {
		b := &pq{}
		a, r, x := b.slot("a", SlotNode), b.slot("r", SlotRel), b.slot("x", SlotNode)
		q := b.q
		q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a, "application"), node(x)}, rel(r, graphmodel.Out))},
			Where: []Expr{Op{Op: "=", L: PropOf{Slot: x, Key: "id"}, R: Const{Value: proc1}}}}}
		q.Return = []Column{{Name: "p", Expr: ListOf{Items: []Expr{PropOf{Slot: r, Key: "provenance"}, PropOf{Slot: r, Key: "verification"},
			PropOf{Slot: r, Key: "statement"}, PropOf{Slot: x, Key: "application"}, PropOf{Slot: x, Key: "kind"}}}}}
		got := match(t, hiding(), unbounded, pin, q)
		if fmt.Sprint(got.Rows) != "[[[owner <nil> <nil> orders process]]]" {
			t.Fatalf("rows %v", got.Rows)
		}
	})
	t.Run("an open statement's validTo is null and a closed one is a time", func(t *testing.T) {
		b := &pq{}
		a, r, x := b.slot("a", SlotNode), b.slot("r", SlotRel), b.slot("x", SlotNode)
		at := time.Unix(0, past0).Add(time.Hour)
		q := b.q
		q.Time = &Time{ValidAt: &at}
		q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a), node(x)}, rel(r, graphmodel.Out, "governs"))}}}
		q.Return = []Column{{Name: "to", Expr: PropOf{Slot: r, Key: "validTo"}}, {Name: "x", Expr: SlotRef{Slot: x}}}
		got := match(t, hiding(), unbounded, pin, q)
		closed := 0
		for _, row := range got.Rows {
			if !row[1].(ProjectedNode).Current {
				t.Fatalf("an owner's node in a past answer is not marked current: %v", row)
			}
			if row[0] != nil {
				closed++
				if row[0] != time.Unix(0, past1).UTC().Format(time.RFC3339Nano) || row[1].(ProjectedNode).ID != proc3 {
					t.Fatalf("row %v", row)
				}
			}
		}
		if closed != 1 || len(got.Rows) < 2 {
			t.Fatalf("rows %v", got.Rows)
		}
	})
	t.Run("an unknown, malformed or hidden id matches nothing", func(t *testing.T) {
		for _, id := range []string{"process:orders/Nope", "nope", proc2, capA} {
			b := &pq{}
			n := b.slot("n", SlotNode)
			b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(n, "process")})},
				Where: []Expr{Op{Op: "=", L: PropOf{Slot: n, Key: "id"}, R: Const{Value: id}}}}}
			if got := match(t, hiding(proc2), unbounded, pin, b.returnAll()); len(got.Rows) != 0 {
				t.Fatalf("%s: rows %v", id, got.Rows)
			}
		}
	})
	t.Run("a node bound before is checked against a later pattern's kinds", func(t *testing.T) {
		b := &pq{}
		n := b.slot("n", SlotNode)
		b.q.Clauses = []PatternClause{
			{Chains: []Chain{chain([]NodeStep{node(n)})}},
			{Chains: []Chain{chain([]NodeStep{node(n, "worker")})}},
		}
		if got := match(t, hiding(), unbounded, pin, b.returnAll()); len(got.Rows) != 1 {
			t.Fatalf("rows %v", got.Rows)
		}
	})
	t.Run("a constant condition runs first", func(t *testing.T) {
		b := &pq{}
		n := b.slot("n", SlotNode)
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(n)})}, Where: []Expr{Const{Value: false}}}}
		if got := match(t, hiding(), unbounded, pin, b.returnAll()); len(got.Rows) != 0 || got.Scanned != 0 {
			t.Fatalf("rows %v, scanned %d", got.Rows, got.Scanned)
		}
	})
	t.Run("a long cartesian product flows in chunks", func(t *testing.T) {
		b := &pq{}
		a, x, y := b.slot("a", SlotNode), b.slot("b", SlotNode), b.slot("c", SlotNode)
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a)}), chain([]NodeStep{node(x)}), chain([]NodeStep{node(y)})}}}
		got := match(t, hiding(), unbounded, pin, b.returnAll())
		if n := pin.Len(); len(got.Rows) != n*n*n {
			t.Fatalf("%d rows, want %d", len(got.Rows), n*n*n)
		}
	})
}

// TestValidatePatternRefusesWhatItCannotRun covers every refusal of validatePattern.
func TestValidatePatternRefusesWhatItCannotRun(t *testing.T) {
	ok := func() PatternQuery {
		return PatternQuery{
			Slots: []Slot{{"a", SlotNode}, {"r", SlotRel}, {"b", SlotNode}, {"p", SlotPath}, {"h", SlotHops}},
			Clauses: []PatternClause{{Chains: []Chain{{Path: 3, Nodes: []NodeStep{node(0, "process"), node(2), node(0)},
				Rels: []RelStep{rel(1, graphmodel.Out, "calls"), hops(4, graphmodel.In, 0, 2)}}}}},
			Return: []Column{{Name: "x", Expr: ListOf{Items: []Expr{SlotRef{Slot: 3}, Fn{Name: "nodes", Slot: 3},
				Not{X: Neg{X: Null{X: PropOf{Slot: 1, Key: "kind"}}}}, Op{Op: "AND", L: Const{}, R: PropOf{Slot: 0, Key: "id"}}}}}},
		}
	}
	if _, err := New(hiding(), unbounded, clock).Match(context.Background(), nil, bob, PatternQuery{Verification: "sometimes"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad verification mode: %v", err)
	}
	if _, err := New(hiding(), unbounded, clock).Match(context.Background(), nil, bob, PatternQuery{Return: []Column{{Expr: SlotRef{Slot: 1}}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad plan: %v", err)
	}
	if err := validatePattern(ok()); err != nil {
		t.Fatalf("the valid plan: %v", err)
	}
	type unknownExpr struct{ Const }
	for name, spoil := range map[string]func(*PatternQuery){
		"a slot out of range":           func(q *PatternQuery) { q.Return[0].Expr = SlotRef{Slot: 9} },
		"a property of a path":          func(q *PatternQuery) { q.Return[0].Expr = PropOf{Slot: 3, Key: "id"} },
		"an undeclared property":        func(q *PatternQuery) { q.Return[0].Expr = PropOf{Slot: 1, Key: "name"} },
		"an unknown operator":           func(q *PatternQuery) { q.Return[0].Expr = Op{Op: "XOR", L: Const{}, R: Const{}} },
		"a bad left operand":            func(q *PatternQuery) { q.Return[0].Expr = Op{Op: "=", L: SlotRef{Slot: -1}, R: Const{}} },
		"a bad list item":               func(q *PatternQuery) { q.Return[0].Expr = ListOf{Items: []Expr{SlotRef{Slot: 9}}} },
		"an unknown function":           func(q *PatternQuery) { q.Return[0].Expr = Fn{Name: "size", Slot: 3} },
		"a function of a node":          func(q *PatternQuery) { q.Return[0].Expr = Fn{Name: "length", Slot: 0} },
		"an unknown expression":         func(q *PatternQuery) { q.Return[0].Expr = unknownExpr{} },
		"a short pattern":               func(q *PatternQuery) { q.Clauses[0].Chains[0].Nodes = q.Clauses[0].Chains[0].Nodes[:2] },
		"a path slot of the wrong type": func(q *PatternQuery) { q.Clauses[0].Chains[0].Path = 0 },
		"a node slot of the wrong type": func(q *PatternQuery) { q.Clauses[0].Chains[0].Nodes[1].Slot = 1 },
		"an undeclared node kind":       func(q *PatternQuery) { q.Clauses[0].Chains[0].Nodes[0].Kinds = []string{"robot"} },
		"a rel slot of the wrong type":  func(q *PatternQuery) { q.Clauses[0].Chains[0].Rels[0].Slot = 4 },
		"an undeclared rel kind":        func(q *PatternQuery) { q.Clauses[0].Chains[0].Rels[0].Kinds = []string{"likes"} },
		"too many hops":                 func(q *PatternQuery) { q.Clauses[0].Chains[0].Rels[1].Max = MaxDepth + 1 },
		"a single hop of two":           func(q *PatternQuery) { q.Clauses[0].Chains[0].Rels[0].Max = 2 },
		"no direction":                  func(q *PatternQuery) { q.Clauses[0].Chains[0].Rels[0].Dir = 0 },
		"an undeclared rel property":    func(q *PatternQuery) { q.Clauses[0].Chains[0].Rels[0].Props = []PropEq{{Key: "id", Value: Const{}}} },
		"a rel property of a variable": func(q *PatternQuery) {
			q.Clauses[0].Chains[0].Rels[0].Props = []PropEq{{Key: "kind", Value: SlotRef{Slot: 0}}}
		},
		"a rel property that is not valid": func(q *PatternQuery) {
			q.Clauses[0].Chains[0].Rels[0].Props = []PropEq{{Key: "kind", Value: Op{Op: "?", L: Const{}, R: Const{}}}}
		},
		"a bad condition": func(q *PatternQuery) { q.Clauses[0].Where = []Expr{Not{X: SlotRef{Slot: 9}}} },
		"a bad negation":  func(q *PatternQuery) { q.Return[0].Expr = Neg{X: SlotRef{Slot: 9}} },
		"a bad null test": func(q *PatternQuery) { q.Return[0].Expr = Null{X: SlotRef{Slot: 9}} },
	} {
		q := ok()
		spoil(&q)
		if err := validatePattern(q); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestPatternExpressions pins down the three-valued logic and the comparisons.
func TestPatternExpressions(t *testing.T) {
	c := func(v any) Expr { return Const{Value: v} }
	null := c(nil)
	list := func(xs ...any) Expr {
		var items []Expr
		for _, x := range xs {
			items = append(items, c(x))
		}
		return ListOf{Items: items}
	}
	rv := relVal{from: 1, e: index.Edge{Kind: "calls", Other: 2, Out: true}}
	rvIn := relVal{from: 2, e: index.Edge{Kind: "calls", Other: 1}}
	other := relVal{from: 1, e: index.Edge{Kind: "uses", Other: 3, Out: true}}
	row := []any{rv, rvIn, other, hopsVal{rels: []relVal{rv}}, hopsVal{rels: []relVal{rvIn}}, hopsVal{rels: []relVal{other}},
		pathVal{nodes: []index.Ref{1, 2}, rels: []relVal{rv}}, pathVal{nodes: []index.Ref{1, 2}, rels: []relVal{rvIn}},
		pathVal{nodes: []index.Ref{1, 3}, rels: []relVal{rv}}, index.Ref(1), hopsVal{rels: []relVal{rv, other}},
		pathVal{nodes: []index.Ref{1}, rels: []relVal{rv}}}
	s := func(i int) Expr { return SlotRef{Slot: i} }
	for _, tc := range []struct {
		e    Expr
		want any
	}{
		{Op{Op: "AND", L: c(true), R: null}, nil},
		{Op{Op: "AND", L: null, R: c(false)}, false},
		{Op{Op: "AND", L: c(true), R: c(true)}, true},
		{Op{Op: "OR", L: null, R: c(true)}, true},
		{Op{Op: "OR", L: c(false), R: c(false)}, false},
		{Op{Op: "OR", L: c(false), R: null}, nil},
		{Not{X: null}, nil},
		{Not{X: c(true)}, false},
		{Op{Op: "=", L: c(int64(2)), R: c(2.0)}, true},
		{Op{Op: "=", L: c(int64(2)), R: c(int64(3))}, false},
		{Op{Op: "=", L: c("a"), R: c(int64(1))}, false},
		{Op{Op: "=", L: null, R: c(int64(1))}, nil},
		{Op{Op: "<>", L: c("a"), R: c("b")}, true},
		{Op{Op: "<>", L: null, R: c("b")}, nil},
		{Op{Op: "=", L: list(int64(1), "a"), R: list(1.0, "a")}, true},
		{Op{Op: "=", L: list(int64(1)), R: list(int64(1), int64(2))}, false},
		{Op{Op: "=", L: list(int64(1)), R: c("x")}, false},
		{Op{Op: "=", L: list(int64(1), nil), R: list(int64(1), int64(2))}, nil},
		{Op{Op: "=", L: list(int64(1), nil), R: list(int64(2), int64(2))}, false},
		{Op{Op: "=", L: s(0), R: s(1)}, true},
		{Op{Op: "=", L: s(0), R: s(2)}, false},
		{Op{Op: "=", L: s(0), R: s(9)}, false},
		{Op{Op: "=", L: s(3), R: s(4)}, true},
		{Op{Op: "=", L: s(3), R: s(5)}, false},
		{Op{Op: "=", L: s(3), R: s(10)}, false},
		{Op{Op: "=", L: s(3), R: s(0)}, false},
		{Op{Op: "=", L: s(6), R: s(7)}, true},
		{Op{Op: "=", L: s(6), R: s(8)}, false},
		{Op{Op: "=", L: s(6), R: s(0)}, false},
		{Op{Op: "=", L: s(6), R: s(11)}, false},
		{Op{Op: "=", L: s(9), R: s(9)}, true},
		{Op{Op: "IN", L: c(int64(2)), R: list(int64(1), 2.0)}, true},
		{Op{Op: "IN", L: c(int64(3)), R: list(int64(1), nil)}, nil},
		{Op{Op: "IN", L: c(int64(3)), R: list(int64(1))}, false},
		{Op{Op: "IN", L: c(int64(3)), R: c("x")}, nil},
		{Op{Op: "STARTS WITH", L: c("process:a"), R: c("process")}, true},
		{Op{Op: "ENDS WITH", L: c("process:a"), R: c(":a")}, true},
		{Op{Op: "CONTAINS", L: c("process:a"), R: c("ss:")}, true},
		{Op{Op: "CONTAINS", L: c(int64(1)), R: c("1")}, nil},
		{Op{Op: "<", L: c(int64(1)), R: c(int64(2))}, true},
		{Op{Op: "<=", L: c(int64(2)), R: c(1.5)}, false},
		{Op{Op: ">", L: c("b"), R: c("a")}, true},
		{Op{Op: ">=", L: c(1.5), R: c(int64(1))}, true},
		{Op{Op: ">=", L: c(int64(1)), R: c(int64(1))}, true},
		{Op{Op: ">", L: c(int64(1)), R: c(int64(1))}, false},
		{Op{Op: "<", L: c(2.5), R: c(2.5)}, false},
		{Op{Op: ">", L: c(int64(3)), R: c(int64(1))}, true},
		{Op{Op: "<", L: c(true), R: c(false)}, nil},
		{Op{Op: "<", L: c("a"), R: c(int64(1))}, nil},
		{Neg{X: c(int64(2))}, int64(-2)},
		{Neg{X: c(2.5)}, -2.5},
		{Neg{X: c("x")}, nil},
		{Null{X: null}, true},
		{Null{X: c(int64(1)), Not: true}, true},
		{PropOf{Slot: 3, Key: "id"}, nil},
		{PropOf{Slot: 12, Key: "id"}, nil},
		{Fn{Name: "length", Slot: 9}, nil},
	} {
		row := append(slices.Clone(row), nil)
		got := tc.e.eval(&rowCtx{row: row})
		if fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%+v = %v, want %v", tc.e, got, tc.want)
		}
	}
	var refs []int
	Slots(ListOf{Items: []Expr{Op{Op: "=", L: SlotRef{Slot: 1}, R: Neg{X: PropOf{Slot: 2, Key: "id"}}}, Not{X: Null{X: Fn{Name: "length", Slot: 3}}}}},
		func(s int) { refs = append(refs, s) })
	if !slices.Equal(refs, []int{1, 2, 3}) {
		t.Fatalf("slots %v", refs)
	}
	if !strings.Contains(fmt.Sprint(NodeProperties), "application") {
		t.Fatal("node properties")
	}
}
