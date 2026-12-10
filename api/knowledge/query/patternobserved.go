package query

import (
	"context"
	"slices"

	"github.com/pblumer/atlas/api/knowledge/index"
)

// Observed properties (ADR-0591 §2, ADR-0592 §1): live, completed and severity of a
// process, worker or decision, and how often a calls or uses relationship was taken.
// They are not in the index; an Observer reads them from the counters the starmap
// reads. The executor asks it only for nodes and relationships already bound in a
// row, and every one of those the caller may see, so nothing is read for a hidden
// one. It asks a chunk's worth at a time, and remembers the answers for the query.

// ObservedNode is one node's observed numbers. Live and Completed are nil when they
// could not be read, or the node has none; Severity is empty when it has none.
type ObservedNode struct {
	Live, Completed *int64
	Severity        string
}

// EdgeKey names a relationship as a Via does.
type EdgeKey struct{ Edge, From, To string }

// Observed is what an Observer read: the nodes it holds numbers for by id, and the
// relationships by key with how often each was taken. What it leaves out is null.
type Observed struct {
	Nodes map[string]ObservedNode
	Taken map[EdgeKey]int64
}

// Observer reads the observed numbers of nodes and relationships.
type Observer func(ctx context.Context, nodes []string, edges []Via) (Observed, error)

// WithObserver returns an engine that reads observed properties through o. An engine
// without one refuses a query that reads them.
func (e *Engine) WithObserver(o Observer) *Engine {
	c := *e
	c.observe = o
	return &c
}

// observedKey reports whether key is an observed property.
func observedKey(key string) bool {
	return slices.Contains(ObservedNodeProperties, key) || slices.Contains(ObservedRelationshipProperties, key)
}

// readsObserved reports whether q reads an observed property anywhere.
func readsObserved(q PatternQuery) bool {
	found := false
	f := func(e Expr) {
		if p, ok := e.(PropOf); ok && observedKey(p.Key) {
			found = true
		}
	}
	var clause func(c PatternClause)
	proj := func(p ProjectionStep) {
		for _, c := range p.Columns {
			walkExpr(c.Expr, f, clause)
		}
		for _, k := range p.OrderBy {
			walkExpr(k.Expr, f, clause)
		}
		for _, w := range p.Where {
			walkExpr(w, f, clause)
		}
	}
	clause = func(c PatternClause) {
		if c.With != nil {
			proj(*c.With)
		}
		for _, w := range c.Where {
			walkExpr(w, f, clause)
		}
	}
	for _, c := range q.Clauses {
		clause(c)
	}
	proj(q.Return)
	return found
}

// walkExpr calls f with e and every expression in it, and sub with the clause of
// every EXISTS in it, when sub is not nil.
func walkExpr(e Expr, f func(Expr), sub func(PatternClause)) {
	f(e)
	switch e := e.(type) {
	case ListOf:
		for _, x := range e.Items {
			walkExpr(x, f, sub)
		}
	case Op:
		walkExpr(e.L, f, sub)
		walkExpr(e.R, f, sub)
	case Not:
		walkExpr(e.X, f, sub)
	case Neg:
		walkExpr(e.X, f, sub)
	case Null:
		walkExpr(e.X, f, sub)
	case Agg:
		if e.X != nil {
			walkExpr(e.X, f, sub)
		}
	case Exists:
		if sub != nil {
			sub(*e.Clause)
		}
	}
}

// prefetch reads, in one call, the observed properties exprs read from rows. An
// EXISTS reads its own when it runs.
func (m *matcher) prefetch(exprs []Expr, rows [][]any) {
	if m.observe == nil {
		return
	}
	var slots []int
	for _, e := range exprs {
		walkExpr(e, func(x Expr) {
			if p, ok := x.(PropOf); ok && observedKey(p.Key) && !slices.Contains(slots, p.Slot) {
				slots = append(slots, p.Slot)
			}
		}, nil)
	}
	var nodes []index.Ref
	var rels []relVal
	for _, row := range rows {
		for _, s := range slots {
			switch v := row[s].(type) {
			case index.Ref:
				nodes = append(nodes, v)
			case relVal:
				rels = append(rels, v)
			}
		}
	}
	m.fetch(nodes, rels)
}

// fetch asks the observer about the nodes and relationships not asked about yet.
func (m *matcher) fetch(nodes []index.Ref, rels []relVal) {
	var ids []string
	var asked []index.Ref
	for _, r := range nodes {
		if _, ok := m.obsNode[r]; !ok && !slices.Contains(asked, r) {
			id, _ := m.pin.Node(r)
			asked, ids = append(asked, r), append(ids, id.String())
		}
	}
	var vias []Via
	var keys []relKey
	for _, rv := range rels {
		if _, ok := m.obsRel[rv.key()]; !ok && !slices.Contains(keys, rv.key()) {
			keys, vias = append(keys, rv.key()), append(vias, viaOf(m.pin, rv.from, rv.e, m.p.past))
		}
	}
	if len(ids) == 0 && len(vias) == 0 || m.stop {
		return
	}
	got, err := m.observe(m.ctx, ids, vias)
	if err != nil {
		m.fail(err)
		return
	}
	for i, r := range asked {
		m.obsNode[r] = got.Nodes[ids[i]]
	}
	for i, k := range keys {
		var taken any
		if t, ok := got.Taken[EdgeKey{Edge: vias[i].Edge, From: vias[i].From, To: vias[i].To}]; ok {
			taken = t
		}
		m.obsRel[k] = taken
	}
}

// observedNode is an observed property of a node, read now if no chunk read it.
func (m *matcher) observedNode(r index.Ref, key string) any {
	m.fetch([]index.Ref{r}, nil)
	n := m.obsNode[r]
	switch key {
	case "live":
		return deref(n.Live)
	case "completed":
		return deref(n.Completed)
	}
	if n.Severity == "" {
		return nil
	}
	return n.Severity
}

// taken is how often a relationship was taken, read now if no chunk read it.
func (m *matcher) taken(rv relVal) any {
	m.fetch(nil, []relVal{rv})
	return m.obsRel[rv.key()]
}

func deref(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
