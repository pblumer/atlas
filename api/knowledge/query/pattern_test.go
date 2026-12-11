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

// col projects e into a slot of its own: the variable's type when e is one, else a
// value.
func (b *pq) col(name string, e Expr) Column {
	t := SlotValue
	if r, ok := e.(SlotRef); ok {
		t = b.q.Slots[r.Slot].Type
	}
	return Column{Name: name, Slot: b.slot(name, t), Expr: e}
}

// returns sets RETURN's columns and gives the query.
func (b *pq) returns(cols ...Column) PatternQuery {
	b.q.Return.Columns = cols
	return b.q
}

// returnAll returns every named variable.
func (b *pq) returnAll() PatternQuery {
	var cols []Column
	for s, n := 0, len(b.q.Slots); s < n; s++ {
		if b.q.Slots[s].Name != "" {
			cols = append(cols, b.col(b.q.Slots[s].Name, SlotRef{Slot: s}))
		}
	}
	return b.returns(cols...)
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

// oracle answers a pattern query over the materialized visible subgraph: every node
// and statement decided one at a time up front, then every binding enumerated in
// pattern order by backtracking, with no anchors, batches, chunks, pipes or caps.
// EXISTS runs its pattern from the row, OPTIONAL MATCH runs its patterns from each
// row alone, and a projection takes all rows at once.
type oracle struct {
	pin  *index.Pin
	m    *matcher // evaluates expressions, with EXISTS decided by the oracle
	seen func(id string) bool
	vis  map[index.Ref]bool
}

func naiveMatch(t *testing.T, pin *index.Pin, az *rule, q PatternQuery) [][]any {
	t.Helper()
	n := &oracle{pin: pin, m: &matcher{pin: pin, q: q, p: plan{validAt: t0.UnixNano(), mode: Default}, width: len(q.Slots)},
		seen: func(id string) bool { return !az.hidden[id] }, vis: map[index.Ref]bool{}}
	n.m.sub = n.exists
	if err := n.m.p.filters(q.Time, q.Verification, t0); err != nil {
		t.Fatal(err)
	}
	for i := range pin.Len() {
		id, _ := pin.Node(index.Ref(i))
		n.vis[index.Ref(i)] = n.seen(id.String())
	}
	bound := make([]bool, len(q.Slots))
	rows := [][]any{make([]any, len(q.Slots))}
	for _, cl := range q.Clauses {
		switch {
		case cl.With != nil:
			rows = n.project(*cl.With, rows)
			for _, c := range cl.With.Columns {
				bound[c.Slot] = true
			}
			continue
		case cl.Optional:
			var out [][]any
			for _, row := range rows {
				got := n.clause(cl, [][]any{row}, bound)
				if len(got) == 0 {
					got = [][]any{row}
				}
				out = append(out, got...)
			}
			rows = out
		default:
			rows = n.clause(cl, rows, bound)
		}
		for _, ch := range cl.Chains {
			for _, x := range ch.Nodes {
				bound[x.Slot] = true
			}
			for _, r := range ch.Rels {
				bound[r.Slot] = true
			}
			if ch.Path >= 0 {
				bound[ch.Path] = true
			}
		}
	}
	rows = n.project(q.Return, rows)
	g := &graphOf{m: n.m, nodes: map[index.Ref]bool{}, edges: map[relKey]bool{}, out: &PatternGraph{}}
	out := make([][]any, len(rows))
	for i, row := range rows {
		out[i] = make([]any, len(q.Return.Columns))
		for j, c := range q.Return.Columns {
			out[i][j] = g.render(row[c.Slot])
		}
	}
	return out
}

func (n *oracle) exists(x Exists, row []any) bool {
	bound := make([]bool, len(n.m.q.Slots))
	for _, s := range x.Outer {
		bound[s] = true
	}
	return len(n.clause(*x.Clause, [][]any{slices.Clone(row)}, bound)) > 0
}

func (n *oracle) adj(at index.Ref, dir graphmodel.Direction) []index.Edge {
	var out []index.Edge
	for _, d := range []graphmodel.Direction{graphmodel.Out, graphmodel.In} {
		if dir != graphmodel.Both && dir != d {
			continue
		}
		n.pin.Neighbours(at, d, index.AllKinds, func(e index.Edge) bool {
			if n.m.p.admits(e) && n.vis[e.Other] && (e.Assertion.IsZero() || n.seen("assertion:"+e.Assertion.String())) {
				out = append(out, e)
			}
			return true
		})
	}
	return out
}

func (n *oracle) kindOK(ns NodeStep, r index.Ref) bool {
	id, _ := n.pin.Node(r)
	return len(ns.Kinds) == 0 || slices.Contains(ns.Kinds, id.Kind())
}

func used(row []any, slots []int, k relKey) bool {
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

// clause matches one MATCH from rows. A node bound before the clause to null
// matches nothing.
func (n *oracle) clause(cl PatternClause, rows [][]any, bound []bool) [][]any {
	var live [][]any
	for _, row := range rows {
		ok := true
		for _, ch := range cl.Chains {
			for _, x := range ch.Nodes {
				ok = ok && (!bound[x.Slot] || row[x.Slot] != nil)
			}
		}
		if ok {
			live = append(live, row)
		}
	}
	rows = live
	var clauseRels []int
	for _, ch := range cl.Chains {
		var next [][]any
		for _, row := range rows {
			var starts []index.Ref
			if r, ok := row[ch.Nodes[0].Slot].(index.Ref); ok {
				starts = []index.Ref{r}
			} else {
				for i := range n.pin.Len() {
					starts = append(starts, index.Ref(i))
				}
			}
			for _, s := range starts {
				if !n.vis[s] || !n.kindOK(ch.Nodes[0], s) {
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
								if b, ok := pr[to.Slot].(index.Ref); (!ok || b == at) && n.kindOK(to, at) {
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
							for _, e := range n.adj(at, rs.Dir) {
								rv := relVal{from: at, e: e}
								if len(rs.Kinds) > 0 && !slices.Contains(rs.Kinds, e.Kind) {
									continue
								}
								ok := !used(pr, prior, rv.key())
								for _, x := range rels {
									ok = ok && x.key() != rv.key()
								}
								for _, p := range rs.Props {
									ok = ok && equal3(relProp(rv, p.Key), p.Value.eval(&rowCtx{m: n.m})) == true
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
			ok = ok && w.eval(&rowCtx{m: n.m, row: row}) == true
		}
		if ok {
			kept = append(kept, row)
		}
	}
	return kept
}

// project takes all rows at once: groups by key and aggregates each group's values
// directly, then DISTINCT, ORDER BY, SKIP, LIMIT and WHERE.
func (n *oracle) project(pr ProjectionStep, rows [][]any) [][]any {
	eval := func(e Expr, row []any) any { return e.eval(&rowCtx{m: n.m, row: row}) }
	isAgg := func(c Column) bool { _, ok := c.Expr.(Agg); return ok }
	var out [][]any
	if slices.ContainsFunc(pr.Columns, isAgg) {
		var keys []string
		members := map[string][][]any{}
		for _, row := range rows {
			var vals []any
			for _, c := range pr.Columns {
				if !isAgg(c) {
					vals = append(vals, eval(c.Expr, row))
				}
			}
			k := keyOf(vals)
			if _, ok := members[k]; !ok {
				keys = append(keys, k)
			}
			members[k] = append(members[k], row)
		}
		if len(keys) == 0 && !slices.ContainsFunc(pr.Columns, func(c Column) bool { return !isAgg(c) }) {
			keys, members[""] = []string{""}, nil
		}
		for _, k := range keys {
			group := members[k]
			nr := make([]any, len(n.m.q.Slots))
			for _, c := range pr.Columns {
				a, ok := c.Expr.(Agg)
				if !ok {
					nr[c.Slot] = eval(c.Expr, group[0])
					continue
				}
				if a.X == nil {
					nr[c.Slot] = int64(len(group))
					continue
				}
				vals := []any{}
				seen := map[string]bool{}
				for _, row := range group {
					v := eval(a.X, row)
					if v == nil || (a.Distinct && seen[keyOf(v)]) {
						continue
					}
					seen[keyOf(v)] = true
					vals = append(vals, v)
				}
				nr[c.Slot] = naiveAggregate(a.Fn, vals)
			}
			out = append(out, nr)
		}
	} else {
		for _, row := range rows {
			nr := slices.Clone(row)
			for _, c := range pr.Columns {
				nr[c.Slot] = eval(c.Expr, row)
			}
			out = append(out, nr)
		}
	}
	if pr.Distinct {
		seen := map[string]bool{}
		var kept [][]any
		for _, r := range out {
			var vals []any
			for _, c := range pr.Columns {
				vals = append(vals, r[c.Slot])
			}
			if k := keyOf(vals); !seen[k] {
				seen[k] = true
				kept = append(kept, r)
			}
		}
		out = kept
	}
	slices.SortStableFunc(out, func(a, b []any) int {
		for _, k := range pr.OrderBy {
			c := order(eval(k.Expr, a), eval(k.Expr, b))
			if k.Desc {
				c = -c
			}
			if c != 0 {
				return c
			}
		}
		return 0
	})
	out = out[min(pr.Skip, len(out)):]
	if pr.Limit != nil {
		out = out[:min(*pr.Limit, len(out))]
	}
	var kept [][]any
	for _, r := range out {
		ok := true
		for _, w := range pr.Where {
			ok = ok && eval(w, r) == true
		}
		if ok {
			kept = append(kept, r)
		}
	}
	return kept
}

func naiveAggregate(fn string, vals []any) any {
	switch fn {
	case "count":
		return int64(len(vals))
	case "collect":
		return vals
	case "min", "max":
		var best any
		for _, v := range vals {
			if best == nil || (fn == "min") == (order(v, best) < 0) && order(v, best) != 0 {
				best = v
			}
		}
		return best
	}
	var is int64
	var fs float64
	frac := false
	for _, v := range vals {
		switch x := v.(type) {
		case int64:
			is += x
			fs += float64(x)
		case float64:
			fs += x
			frac = true
		default:
			return nil
		}
	}
	switch {
	case fn == "avg" && len(vals) == 0:
		return nil
	case fn == "avg":
		return fs / float64(len(vals))
	case frac:
		return fs
	}
	return is
}

// randomPattern makes a random query over g: one or two MATCH clauses, each perhaps
// OPTIONAL, of chains of up to three nodes with shared variables, variable lengths,
// paths, EXISTS and NOT EXISTS, and conditions that reach every way a node is found
// (by id, by kind, by scan); perhaps a WITH between them; and a RETURN that returns
// the variables, aggregates them, or is DISTINCT, perhaps ordered with SKIP and
// LIMIT.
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
	var nodes, paths, rels, scope []int // in scope: node, path and relationship slots, and the named ones
	anyID := func() string {
		if rng.IntN(8) == 0 {
			return "not-an-id"
		}
		ns := g.nodes[kinds[rng.IntN(len(kinds))]]
		return ns[rng.IntN(len(ns))]
	}
	randRel := func(name string) (RelStep, SlotType) {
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
		rs.Slot = b.slot(name, typ)
		return rs, typ
	}
	clauses := 1 + rng.IntN(2)
	for ci := range clauses {
		cl := PatternClause{Optional: rng.IntN(5) == 0}
		var clauseRels []int
		for range 1 + rng.IntN(2) {
			ch := Chain{Path: -1}
			if rng.IntN(5) == 0 {
				ch.Path = b.slot(fmt.Sprintf("p%d", len(b.q.Slots)), SlotPath)
				paths = append(paths, ch.Path)
				scope = append(scope, ch.Path)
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
					if name != "" {
						scope = append(scope, ns.Slot)
					}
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
				rs, typ := randRel(fmt.Sprintf("r%d", len(b.q.Slots)))
				scope = append(scope, rs.Slot)
				if typ == SlotRel {
					rels = append(rels, rs.Slot)
					clauseRels = append(clauseRels, rs.Slot)
				}
				ch.Rels = append(ch.Rels, rs)
			}
			cl.Chains = append(cl.Chains, ch)
		}
		for range rng.IntN(3) {
			s := nodes[rng.IntN(len(nodes))]
			var w Expr
			switch rng.IntN(9) {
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
				if len(clauseRels) > 0 {
					w = Op{Op: "IN", L: PropOf{Slot: clauseRels[rng.IntN(len(clauseRels))], Key: "verification"},
						R: ListOf{Items: []Expr{Const{Value: "verified"}, Const{Value: "unverified"}}}}
				}
			case 6:
				if len(paths) > 0 {
					w = Op{Op: ">=", L: Fn{Name: "length", Slot: paths[rng.IntN(len(paths))]}, R: Const{Value: int64(2)}}
				}
			default: // EXISTS or NOT EXISTS: from s along one relationship to a node of its own
				rs, _ := randRel("")
				to := NodeStep{Slot: b.slot("", SlotNode)}
				if rng.IntN(2) == 0 {
					to.Kinds = []string{kinds[rng.IntN(len(kinds))]}
				}
				sub := &PatternClause{Chains: []Chain{chain([]NodeStep{{Slot: s}, to}, rs)}}
				if rng.IntN(3) == 0 {
					sub.Where = []Expr{Op{Op: "<>", L: PropOf{Slot: to.Slot, Key: "id"}, R: PropOf{Slot: s, Key: "id"}}}
				}
				w = Exists{Clause: sub, Outer: []int{s}}
				if rng.IntN(2) == 0 {
					w = Not{X: w}
				}
			}
			if w != nil {
				cl.Where = append(cl.Where, w)
			}
		}
		b.q.Clauses = append(b.q.Clauses, cl)
		if ci == clauses-1 || rng.IntN(4) != 0 {
			continue
		}
		// WITH carries some node variables on, perhaps counting or DISTINCT, perhaps
		// ordered and limited; what it does not carry leaves the scope.
		with := &ProjectionStep{Distinct: rng.IntN(4) == 0}
		var carried []int
		for _, s := range nodes {
			if b.q.Slots[s].Name != "" && (len(carried) == 0 || rng.IntN(2) == 0) {
				c := b.col(fmt.Sprintf("w%d", len(b.q.Slots)), SlotRef{Slot: s})
				with.Columns = append(with.Columns, c)
				carried = append(carried, c.Slot)
			}
		}
		if len(carried) == 0 {
			continue
		}
		scope = slices.Clone(carried)
		if rng.IntN(3) == 0 {
			c := b.col(fmt.Sprintf("c%d", len(b.q.Slots)), Agg{Fn: "count"})
			with.Columns = append(with.Columns, c)
			scope = append(scope, c.Slot)
			if rng.IntN(2) == 0 {
				with.Where = []Expr{Op{Op: ">", L: SlotRef{Slot: c.Slot}, R: Const{Value: int64(1)}}}
			}
		}
		if rng.IntN(3) == 0 {
			for _, c := range with.Columns {
				with.OrderBy = append(with.OrderBy, SortKey{Expr: SlotRef{Slot: c.Slot}, Desc: rng.IntN(2) == 0})
			}
			lim := rng.IntN(6)
			with.Skip, with.Limit = rng.IntN(3), &lim
		}
		b.q.Clauses = append(b.q.Clauses, PatternClause{With: with})
		nodes, paths, rels = carried, nil, nil
	}
	var cols []Column
	var ordered bool
	switch rng.IntN(4) {
	case 0: // aggregate, grouped by up to two nodes
		for _, s := range nodes {
			if b.q.Slots[s].Name != "" && rng.IntN(3) == 0 && len(cols) < 2 {
				cols = append(cols, b.col(b.q.Slots[s].Name, SlotRef{Slot: s}))
			}
		}
		x := nodes[rng.IntN(len(nodes))]
		cols = append(cols, b.col("count", Agg{Fn: "count"}),
			b.col("kinds", Agg{Fn: "count", Distinct: true, X: PropOf{Slot: x, Key: "kind"}}),
			b.col("least", Agg{Fn: "min", X: PropOf{Slot: x, Key: "id"}}),
			b.col("most", Agg{Fn: "max", X: SlotRef{Slot: x}}))
		if len(paths) > 0 {
			p := paths[rng.IntN(len(paths))]
			cols = append(cols, b.col("sum", Agg{Fn: "sum", X: Fn{Name: "length", Slot: p}}),
				b.col("avg", Agg{Fn: "avg", X: Fn{Name: "length", Slot: p}}))
		}
		ordered = rng.IntN(2) == 0
		if !ordered {
			cols = append(cols, b.col("ids", Agg{Fn: "collect", Distinct: rng.IntN(2) == 0, X: PropOf{Slot: x, Key: "id"}}))
		}
	case 1: // DISTINCT kinds and names
		b.q.Return.Distinct = true
		for _, s := range nodes {
			if rng.IntN(2) == 0 || len(cols) == 0 {
				cols = append(cols, b.col(fmt.Sprintf("k%d", s), PropOf{Slot: s, Key: "kind"}))
			}
		}
		ordered = rng.IntN(2) == 0
	default:
		for _, s := range scope {
			cols = append(cols, b.col(b.q.Slots[s].Name, SlotRef{Slot: s}))
		}
		for _, p := range paths {
			cols = append(cols, b.col(fmt.Sprintf("nodes%d", p), Fn{Name: "nodes", Slot: p}),
				b.col(fmt.Sprintf("rels%d", p), Fn{Name: "relationships", Slot: p}))
		}
		if len(cols) == 0 {
			cols = append(cols, b.col("one", Const{Value: int64(1)}))
		}
		ordered = rng.IntN(4) == 0
	}
	if ordered {
		for _, c := range cols {
			b.q.Return.OrderBy = append(b.q.Return.OrderBy, SortKey{Expr: SlotRef{Slot: c.Slot}, Desc: rng.IntN(2) == 0})
		}
	}
	if (ordered && rng.IntN(2) == 0) || rng.IntN(5) == 0 {
		lim := rng.IntN(20)
		b.q.Return.Skip, b.q.Return.Limit = rng.IntN(4), &lim
	}
	return b.returns(cols...)
}

// linesOf renders an answer's rows as JSON lines, each collect sorted: the order
// collect meets its values is not part of the answer. Without ORDER BY the lines
// are sorted too.
func linesOf(t *testing.T, q PatternQuery, rows [][]any) []string {
	t.Helper()
	out := make([]string, len(rows))
	for i, r := range rows {
		r = slices.Clone(r)
		for j, c := range q.Return.Columns {
			if a, ok := c.Expr.(Agg); ok && a.Fn == "collect" {
				items := slices.Clone(r[j].([]any))
				slices.SortFunc(items, func(x, y any) int { return strings.Compare(fmt.Sprint(x), fmt.Sprint(y)) })
				r[j] = items
			}
		}
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = string(b)
	}
	if len(q.Return.OrderBy) == 0 {
		slices.Sort(out)
	}
	return out
}

// TestPatternBatchedEqualsNaive is the differential visibility test (ADR-0592 §6):
// the lazy, batched, anchored executor answers exactly what a naive evaluator
// answers over the materialized visible subgraph, on random estates with random
// hidden sets and random queries, aggregating, ordering, negating and optional ones
// among them.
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
			want := linesOf(t, q, naiveMatch(t, g.pin, g.rule, q))
			have := linesOf(t, q, got.Rows)
			if len(q.Return.OrderBy) == 0 && q.Return.Limit != nil {
				// Unordered, SKIP and LIMIT may keep any rows: as many as the whole answer
				// allows, each of them in it.
				whole := q
				whole.Return.Skip, whole.Return.Limit = 0, nil
				all := linesOf(t, whole, naiveMatch(t, g.pin, g.rule, whole))
				if n := min(*q.Return.Limit, max(0, len(all)-q.Return.Skip)); len(have) != n || !within(have, all) {
					t.Fatalf("seed %d query %d %+v: %d rows of %d, want %d of them", seed, qi, q, len(have), len(all), n)
				}
				want = have
			}
			if !slices.Equal(have, want) || got.Partial != "" {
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
	t.Logf("%d of %d random queries matched, %d rows in all", nonEmpty, answered, rows)
	if nonEmpty < answered/4 {
		t.Fatalf("only %d of %d random queries matched anything", nonEmpty, answered)
	}
}

// within reports whether every line of a is in b, as often.
func within(a, b []string) bool {
	left := map[string]int{}
	for _, x := range b {
		left[x]++
	}
	for _, x := range a {
		if left[x]--; left[x] < 0 {
			return false
		}
	}
	return true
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
	b.q.Clauses = []PatternClause{{
		Chains: []Chain{{Path: path, Nodes: []NodeStep{node(p, "policy"), node(c, "capability")}, Rels: []RelStep{rel(g, graphmodel.Out, "governs")}}},
		Where:  []Expr{Op{Op: "=", L: PropOf{Slot: g, Key: "verification"}, R: Const{Value: "verified"}}},
	}}
	q := b.returns(
		b.col("c.name", PropOf{Slot: c, Key: "name"}),
		b.col("g", SlotRef{Slot: g}),
		b.col("length(path)", Fn{Name: "length", Slot: path}),
		b.col("path", SlotRef{Slot: path}),
		b.col("props", ListOf{Items: []Expr{PropOf{Slot: g, Key: "provenance"}, PropOf{Slot: g, Key: "statement"},
			PropOf{Slot: g, Key: "validFrom"}, PropOf{Slot: g, Key: "validTo"}, PropOf{Slot: g, Key: "layer"}, PropOf{Slot: g, Key: "kind"},
			PropOf{Slot: p, Key: "state"}, PropOf{Slot: p, Key: "application"}, PropOf{Slot: p, Key: "name"}}}),
	)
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
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a, "application"), node(x)}, rel(r, graphmodel.Out))},
			Where: []Expr{Op{Op: "=", L: PropOf{Slot: x, Key: "id"}, R: Const{Value: proc1}}}}}
		q := b.returns(b.col("p", ListOf{Items: []Expr{PropOf{Slot: r, Key: "provenance"}, PropOf{Slot: r, Key: "verification"},
			PropOf{Slot: r, Key: "statement"}, PropOf{Slot: x, Key: "application"}, PropOf{Slot: x, Key: "kind"}}}))
		got := match(t, hiding(), unbounded, pin, q)
		if fmt.Sprint(got.Rows) != "[[[owner <nil> <nil> orders process]]]" {
			t.Fatalf("rows %v", got.Rows)
		}
	})
	t.Run("an open statement's validTo is null and a closed one is a time", func(t *testing.T) {
		b := &pq{}
		a, r, x := b.slot("a", SlotNode), b.slot("r", SlotRel), b.slot("x", SlotNode)
		at := time.Unix(0, past0).Add(time.Hour)
		b.q.Time = &Time{ValidAt: &at}
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a), node(x)}, rel(r, graphmodel.Out, "governs"))}}}
		q := b.returns(b.col("to", PropOf{Slot: r, Key: "validTo"}), b.col("x", SlotRef{Slot: x}))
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
			Slots: []Slot{{"a", SlotNode}, {"r", SlotRel}, {"b", SlotNode}, {"p", SlotPath}, {"h", SlotHops}, {"x", SlotValue}},
			Clauses: []PatternClause{{Chains: []Chain{{Path: 3, Nodes: []NodeStep{node(0, "process"), node(2), node(0)},
				Rels: []RelStep{rel(1, graphmodel.Out, "calls"), hops(4, graphmodel.In, 0, 2)}}}}},
			Return: ProjectionStep{Columns: []Column{{Name: "x", Slot: 5, Expr: ListOf{Items: []Expr{SlotRef{Slot: 3}, Fn{Name: "nodes", Slot: 3},
				Not{X: Neg{X: Null{X: PropOf{Slot: 1, Key: "kind"}}}}, Op{Op: "AND", L: Const{}, R: PropOf{Slot: 0, Key: "id"}}}}}}},
		}
	}
	if _, err := New(hiding(), unbounded, clock).Match(context.Background(), nil, bob, PatternQuery{Verification: "sometimes"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad verification mode: %v", err)
	}
	if _, err := New(hiding(), unbounded, clock).Match(context.Background(), nil, bob, PatternQuery{Return: ProjectionStep{Columns: []Column{{Expr: SlotRef{Slot: 1}}}}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a bad plan: %v", err)
	}
	if err := validatePattern(ok()); err != nil {
		t.Fatalf("the valid plan: %v", err)
	}
	type unknownExpr struct{ Const }
	for name, spoil := range map[string]func(*PatternQuery){
		"a slot out of range":           func(q *PatternQuery) { q.Return.Columns[0].Expr = SlotRef{Slot: 9} },
		"a property of a path":          func(q *PatternQuery) { q.Return.Columns[0].Expr = PropOf{Slot: 3, Key: "id"} },
		"an undeclared property":        func(q *PatternQuery) { q.Return.Columns[0].Expr = PropOf{Slot: 1, Key: "name"} },
		"an unknown operator":           func(q *PatternQuery) { q.Return.Columns[0].Expr = Op{Op: "XOR", L: Const{}, R: Const{}} },
		"a bad left operand":            func(q *PatternQuery) { q.Return.Columns[0].Expr = Op{Op: "=", L: SlotRef{Slot: -1}, R: Const{}} },
		"a bad list item":               func(q *PatternQuery) { q.Return.Columns[0].Expr = ListOf{Items: []Expr{SlotRef{Slot: 9}}} },
		"an unknown function":           func(q *PatternQuery) { q.Return.Columns[0].Expr = Fn{Name: "size", Slot: 3} },
		"a function of a node":          func(q *PatternQuery) { q.Return.Columns[0].Expr = Fn{Name: "length", Slot: 0} },
		"an unknown expression":         func(q *PatternQuery) { q.Return.Columns[0].Expr = unknownExpr{} },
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
		"a bad negation":  func(q *PatternQuery) { q.Return.Columns[0].Expr = Neg{X: SlotRef{Slot: 9}} },
		"a bad null test": func(q *PatternQuery) { q.Return.Columns[0].Expr = Null{X: SlotRef{Slot: 9}} },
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

// TestARelationshipPerElement: a call made from two elements is two relationships,
// each with its element and type; counting targets needs DISTINCT, and a
// relationship with no element reads null for both.
func TestARelationshipPerElement(t *testing.T) {
	o := estate()
	for _, el := range []string{"c2", "c1"} {
		o.edges = append(o.edges, graphmodel.Edge{Kind: "calls", From: graphmodel.MustParse(proc3), To: graphmodel.MustParse(proc1),
			Provenance: "derived", Element: el, ElementType: "callActivity"})
	}
	_, pin := pinOf(t, o, nil)

	b := &pq{}
	a, r, x := b.slot("a", SlotNode), b.slot("r", SlotRel), b.slot("x", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a), node(x)}, rel(r, graphmodel.Out, "calls"))},
		Where: []Expr{Op{Op: "=", L: PropOf{Slot: a, Key: "id"}, R: Const{Value: proc3}}}}}
	q := b.returns(b.col("el", PropOf{Slot: r, Key: "element"}), b.col("type", PropOf{Slot: r, Key: "elementType"}), b.col("r", SlotRef{Slot: r}))
	got := match(t, hiding(), unbounded, pin, q)
	if len(got.Rows) != 2 {
		t.Fatalf("rows %v", got.Rows)
	}
	els := []string{}
	for _, row := range got.Rows {
		via := row[2].(Via)
		if row[1] != "callActivity" || via.Element != row[0] || via.ElementType != "callActivity" {
			t.Fatalf("row %#v", row)
		}
		els = append(els, row[0].(string))
	}
	slices.Sort(els)
	if !slices.Equal(els, []string{"c1", "c2"}) || len(got.Graph.Edges) != 2 {
		t.Fatalf("elements %v, graph edges %+v", els, got.Graph.Edges)
	}

	t.Run("counting targets needs DISTINCT", func(t *testing.T) {
		b := &pq{}
		a, r, x := b.slot("a", SlotNode), b.slot("r", SlotRel), b.slot("x", SlotNode)
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a), node(x)}, rel(r, graphmodel.Out, "calls"))},
			Where: []Expr{Op{Op: "=", L: PropOf{Slot: a, Key: "id"}, R: Const{Value: proc3}}}}}
		q := b.returns(b.col("rels", Agg{Fn: "count", X: SlotRef{Slot: r}}), b.col("targets", Agg{Fn: "count", Distinct: true, X: SlotRef{Slot: x}}),
			b.col("distinctRels", Agg{Fn: "count", Distinct: true, X: SlotRef{Slot: r}}))
		if got := match(t, hiding(), unbounded, pin, q); fmt.Sprint(got.Rows) != "[[2 1 2]]" {
			t.Fatalf("rows %v", got.Rows)
		}
	})
	t.Run("a relationship with no element reads null", func(t *testing.T) {
		b := &pq{}
		a, r, x := b.slot("a", SlotNode), b.slot("r", SlotRel), b.slot("x", SlotNode)
		b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(a), node(x)}, rel(r, graphmodel.Out, "uses"))}}}
		q := b.returns(b.col("p", ListOf{Items: []Expr{PropOf{Slot: r, Key: "element"}, PropOf{Slot: r, Key: "elementType"}}}))
		if got := match(t, hiding(), unbounded, pin, q); fmt.Sprint(got.Rows) != "[[[<nil> <nil>]]]" {
			t.Fatalf("rows %v", got.Rows)
		}
	})
	t.Run("the estate view draws one line per target", func(t *testing.T) {
		a := project(t, hiding(), o, nil, Projection{})
		n := 0
		for _, e := range a.Edges {
			if e.From == proc3 && e.Edge == "calls" {
				n++
				if e.Element != "" || e.ElementType != "" {
					t.Fatalf("the line carries an element: %+v", e)
				}
			}
		}
		if n != 1 {
			t.Fatalf("%d lines from %s, want 1: %+v", n, proc3, a.Edges)
		}
	})
}

// TestActivities: an activity answers its element type, every other node null; the
// answer's nodes carry it; the estate view leaves activities out unless asked for by
// kind, and then scopes them by their application.
func TestActivities(t *testing.T) {
	o := estate()
	review, send := "activity:orders/Approve/review", "activity:orders/Approve/send"
	o.nodes = append(o.nodes,
		graphmodel.Node{ID: graphmodel.MustParse(review), State: graphmodel.Resolved, Label: "Review", ElementType: "userTask"},
		graphmodel.Node{ID: graphmodel.MustParse(send), State: graphmodel.Resolved, Label: "Send", ElementType: "serviceTask"})
	o.edge(proc1, "contains", review)
	o.edge(proc1, "contains", send)
	o.edge(send, "uses", worker)
	_, pin := pinOf(t, o, nil)

	b := &pq{}
	p, c, a := b.slot("p", SlotNode), b.slot("c", SlotRel), b.slot("a", SlotNode)
	b.q.Clauses = []PatternClause{{Chains: []Chain{chain([]NodeStep{node(p, "process"), node(a, "activity")}, rel(c, graphmodel.Out, "contains"))},
		Where: []Expr{Op{Op: "=", L: PropOf{Slot: a, Key: "elementType"}, R: Const{Value: "userTask"}}}}}
	q := b.returns(b.col("p", ListOf{Items: []Expr{PropOf{Slot: p, Key: "elementType"}, PropOf{Slot: a, Key: "name"}, PropOf{Slot: a, Key: "application"}}}),
		b.col("a", SlotRef{Slot: a}))
	got := match(t, hiding(), unbounded, pin, q)
	if len(got.Rows) != 1 || fmt.Sprint(got.Rows[0][0]) != "[<nil> Review orders]" {
		t.Fatalf("rows %v", got.Rows)
	}
	if n := got.Rows[0][1].(ProjectedNode); n.ElementType != "userTask" || n.Kind != "activity" || n.Layer != "derived" {
		t.Fatalf("the activity is %+v", n)
	}
	for _, n := range got.Graph.Nodes {
		if (n.Kind == "activity") != (n.ElementType != "") {
			t.Fatalf("graph node %+v", n)
		}
	}

	t.Run("the estate view leaves activities out", func(t *testing.T) {
		a := project(t, hiding(), o, nil, Projection{})
		for _, n := range a.Nodes {
			if n.Kind == "activity" {
				t.Fatalf("the default projection draws %s", n.ID)
			}
		}
	})
	t.Run("asked for by kind, it draws them, scoped by application", func(t *testing.T) {
		a := project(t, hiding(), o, nil, Projection{Kinds: []string{"process", "activity", "worker"}, Applications: []string{"orders"}})
		var acts []string
		for _, n := range a.Nodes {
			if n.Kind == "activity" {
				acts = append(acts, n.ID+" "+n.ElementType)
			}
		}
		slices.Sort(acts)
		if want := []string{review + " userTask", send + " serviceTask"}; !slices.Equal(acts, want) {
			t.Fatalf("activities %v, want %v", acts, want)
		}
		if a := project(t, hiding(), o, nil, Projection{Kinds: []string{"activity"}, Applications: []string{"billing"}}); len(a.Nodes) != 0 {
			t.Fatalf("another application's projection draws %v", a.Nodes)
		}
	})
}
