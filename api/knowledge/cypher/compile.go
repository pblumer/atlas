package cypher

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/query"
)

// ErrInvalid: the query names what the catalogue does not declare, a variable that
// is not bound, a parameter that is not given, or uses a value where it cannot be.
var ErrInvalid = errors.New("invalid query")

// observed are the observed properties (ake11-query-language.md §2). They need the
// observed numbers, which the query route reads; they arrive with it.
var observed = []string{"live", "completed", "severity", "taken"}

// later are the parts of the subset that compile in a later pull request of AKE11.
func later(p Pos, feature string) error {
	return errorAt(p, ErrUnsupported, feature, "%s is part of Atlas Graph Query, but not executed yet", feature)
}

// Compile resolves q's names against the catalogue and the parameters, and makes the
// pattern plan query.Engine.Match runs. Parameter values are JSON's: null, booleans,
// numbers, strings and lists of them. The caller sets the plan's time and
// verification mode.
func Compile(q *Query, params map[string]any) (query.PatternQuery, error) {
	c := &compiler{params: params, vars: map[string]int{}}
	for _, cl := range q.Clauses {
		var err error
		switch cl := cl.(type) {
		case *Match:
			err = c.match(cl)
		case *With:
			err = later(cl.Pos, "WITH")
		case *Return:
			err = c.ret(cl)
		}
		if err != nil {
			return query.PatternQuery{}, err
		}
	}
	c.out.Slots = c.slots
	return c.out, nil
}

type compiler struct {
	params map[string]any
	slots  []query.Slot
	vars   map[string]int
	out    query.PatternQuery
}

// nodeProp is a node property map's entry, compiled once the clause's variables are
// all bound.
type nodeProp struct {
	slot int
	prop Prop
}

func (c *compiler) match(m *Match) error {
	if m.Optional {
		return later(m.Pos, "OPTIONAL MATCH")
	}
	var cl query.PatternClause
	var props []nodeProp
	for _, p := range m.Patterns {
		ch, np, err := c.pattern(p)
		if err != nil {
			return err
		}
		cl.Chains = append(cl.Chains, ch)
		props = append(props, np...)
	}
	for _, np := range props {
		if err := c.key(np.prop.Value.Position(), query.SlotNode, np.prop.Key); err != nil {
			return err
		}
		v, err := c.expr(np.prop.Value)
		if err != nil {
			return err
		}
		cl.Where = append(cl.Where, query.Op{Op: "=", L: query.PropOf{Slot: np.slot, Key: np.prop.Key}, R: v})
	}
	if m.Where != nil {
		for _, x := range conjuncts(m.Where) {
			w, err := c.expr(x)
			if err != nil {
				return err
			}
			cl.Where = append(cl.Where, w)
		}
	}
	c.out.Clauses = append(c.out.Clauses, cl)
	return nil
}

// conjuncts splits a condition at its top-level ANDs, so each part can run as soon
// as what it reads is bound.
func conjuncts(e Expr) []Expr {
	if b, ok := e.(*Binary); ok && b.Op == "AND" {
		return append(conjuncts(b.L), conjuncts(b.R)...)
	}
	return []Expr{e}
}

func (c *compiler) pattern(p Pattern) (query.Chain, []nodeProp, error) {
	ch := query.Chain{Path: -1}
	if p.Var != "" {
		s, err := c.declare(p.Pos, p.Var, query.SlotPath)
		if err != nil {
			return ch, nil, err
		}
		ch.Path = s
	}
	var props []nodeProp
	for i, n := range p.Nodes {
		s, err := c.node(n)
		if err != nil {
			return ch, nil, err
		}
		for _, k := range n.Kinds {
			if _, ok := graphmodel.KindOf(k); !ok {
				return ch, nil, errorAt(n.Pos, ErrInvalid, "", "node kind %s is not declared; the kinds are %s", label(k), kindNames())
			}
		}
		ch.Nodes = append(ch.Nodes, query.NodeStep{Slot: s, Kinds: n.Kinds})
		for _, pr := range n.Props {
			props = append(props, nodeProp{slot: s, prop: pr})
		}
		if i < len(p.Rels) {
			r, err := c.rel(p.Rels[i])
			if err != nil {
				return ch, nil, err
			}
			ch.Rels = append(ch.Rels, r)
		}
	}
	return ch, props, nil
}

// node binds a node variable: a new one, or one bound before as a node.
func (c *compiler) node(n NodePattern) (int, error) {
	if s, ok := c.vars[n.Var]; ok && n.Var != "" {
		if c.slots[s].Type != query.SlotNode {
			return 0, errorAt(n.Pos, ErrInvalid, "", "%s is bound to a %s, not a node", name(n.Var), typeName(c.slots[s].Type))
		}
		return s, nil
	}
	return c.declare(n.Pos, n.Var, query.SlotNode)
}

func (c *compiler) rel(r RelPattern) (query.RelStep, error) {
	typ := query.SlotRel
	if r.VarLength {
		typ = query.SlotHops
	}
	s, err := c.declare(r.Pos, r.Var, typ)
	if err != nil {
		return query.RelStep{}, err
	}
	for _, k := range r.Kinds {
		if _, ok := graphmodel.EdgeKindOf(k); !ok {
			return query.RelStep{}, errorAt(r.Pos, ErrInvalid, "", "relationship kind %s is not declared; the kinds are %s", label(k), edgeKindNames())
		}
	}
	st := query.RelStep{Slot: s, Kinds: r.Kinds, Dir: map[Direction]graphmodel.Direction{Out: graphmodel.Out, In: graphmodel.In, Both: graphmodel.Both}[r.Dir],
		Hops: r.VarLength, Min: r.MinHops, Max: r.MaxHops}
	for _, p := range r.Props {
		if err := c.key(p.Value.Position(), query.SlotRel, p.Key); err != nil {
			return query.RelStep{}, err
		}
		v, err := c.expr(p.Value)
		if err != nil {
			return query.RelStep{}, err
		}
		refers := false
		query.Slots(v, func(int) { refers = true })
		if refers {
			return query.RelStep{}, errorAt(p.Value.Position(), ErrUnsupported, "variable in a relationship property map",
				"a relationship's property map takes values, not variables; compare in WHERE instead")
		}
		st.Props = append(st.Props, query.PropEq{Key: p.Key, Value: v})
	}
	return st, nil
}

// declare adds a variable. Only a node variable may be bound twice, and node binds
// it; an anonymous one always gets a slot of its own.
func (c *compiler) declare(p Pos, v string, typ query.SlotType) (int, error) {
	if s, ok := c.vars[v]; ok && v != "" {
		return 0, errorAt(p, ErrInvalid, "", "%s is already bound to a %s", name(v), typeName(c.slots[s].Type))
	}
	c.slots = append(c.slots, query.Slot{Name: v, Type: typ})
	if v != "" {
		c.vars[v] = len(c.slots) - 1
	}
	return len(c.slots) - 1, nil
}

func typeName(t query.SlotType) string {
	return map[query.SlotType]string{query.SlotNode: "node", query.SlotRel: "relationship",
		query.SlotHops: "list of relationships", query.SlotPath: "path"}[t]
}

// key checks a property name for a node or a relationship.
func (c *compiler) key(p Pos, t query.SlotType, key string) error {
	if slices.Contains(observed, key) {
		return later(p, "the observed property "+key)
	}
	keys := query.NodeProperties
	if t == query.SlotRel {
		keys = query.RelationshipProperties
	}
	if !slices.Contains(keys, key) {
		return errorAt(p, ErrInvalid, "", "a %s has no property %s; it has %s", typeName(t), label(key), strings.Join(keys, ", "))
	}
	return nil
}

func (c *compiler) ret(r *Return) error {
	pr := r.Projection
	switch {
	case pr.Distinct:
		return later(r.Pos, "DISTINCT")
	case len(pr.OrderBy) > 0:
		return later(pr.OrderBy[0].Expr.Position(), "ORDER BY")
	case pr.Skip != nil:
		return later(pr.Skip.Position(), "SKIP")
	case pr.Limit != nil:
		return later(pr.Limit.Position(), "LIMIT")
	}
	if pr.Star {
		for s, sl := range c.slots {
			if sl.Name != "" {
				c.out.Return = append(c.out.Return, query.Column{Name: sl.Name, Expr: query.SlotRef{Slot: s}})
			}
		}
		if len(c.out.Return) == 0 {
			return errorAt(r.Pos, ErrInvalid, "", "RETURN * needs a named variable")
		}
		return nil
	}
	for _, it := range pr.Items {
		x, err := c.expr(it.Expr)
		if err != nil {
			return err
		}
		col := it.Alias
		if col == "" {
			var b strings.Builder
			writeExpr(&b, it.Expr)
			col = bare(b.String())
		}
		if slices.ContainsFunc(c.out.Return, func(k query.Column) bool { return k.Name == col }) {
			return errorAt(it.Expr.Position(), ErrInvalid, "", "the column %s is returned twice; name one with AS", col)
		}
		c.out.Return = append(c.out.Return, query.Column{Name: col, Expr: x})
	}
	return nil
}

// bare drops the parentheses the canonical form puts around a whole expression, so
// a column reads as it was written: "c.id IS NULL", not "(c.id IS NULL)".
func bare(s string) string {
	if !strings.HasPrefix(s, "(") || !strings.HasSuffix(s, ")") {
		return s
	}
	depth := 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 && i < len(s)-1 {
			return s // the first parenthesis closes before the end: (a) = (b)
		}
	}
	return s[1 : len(s)-1]
}

var aggregates = []string{"count", "collect", "min", "max", "sum", "avg"}

func (c *compiler) expr(e Expr) (query.Expr, error) {
	switch e := e.(type) {
	case *Literal:
		return query.Const{Value: e.Value}, nil
	case *List:
		items, err := c.exprs(e.Items)
		return query.ListOf{Items: items}, err
	case *Param:
		v, ok := c.params[e.Name]
		if !ok {
			return nil, errorAt(e.At, ErrInvalid, "", "the parameter $%s is not given", e.Name)
		}
		v, err := value(v)
		if err != nil {
			return nil, errorAt(e.At, ErrInvalid, "", "the parameter $%s %v", e.Name, err)
		}
		return query.Const{Value: v}, nil
	case *Var:
		s, ok := c.vars[e.Name]
		if !ok {
			return nil, errorAt(e.At, ErrInvalid, "", "%s is not bound", name(e.Name))
		}
		return query.SlotRef{Slot: s}, nil
	case *Property:
		v, ok := e.Of.(*Var)
		if !ok {
			return nil, errorAt(e.At, ErrUnsupported, "property of an expression", "a property is read from a variable, as n.name")
		}
		s, ok := c.vars[v.Name]
		if !ok {
			return nil, errorAt(v.At, ErrInvalid, "", "%s is not bound", name(v.Name))
		}
		if t := c.slots[s].Type; t == query.SlotHops || t == query.SlotPath {
			return nil, errorAt(e.At, ErrInvalid, "", "%s is a %s and has no properties", name(v.Name), typeName(t))
		}
		if err := c.key(e.At, c.slots[s].Type, e.Key); err != nil {
			return nil, err
		}
		return query.PropOf{Slot: s, Key: e.Key}, nil
	case *Binary:
		l, err := c.expr(e.L)
		if err != nil {
			return nil, err
		}
		r, err := c.expr(e.R)
		return query.Op{Op: e.Op, L: l, R: r}, err
	case *Unary:
		x, err := c.expr(e.X)
		if e.Op == "NOT" {
			return query.Not{X: x}, err
		}
		return query.Neg{X: x}, err
	case *IsNull:
		x, err := c.expr(e.X)
		return query.Null{X: x, Not: e.Not}, err
	case *Call:
		if slices.Contains(aggregates, e.Name) {
			return nil, later(e.At, "aggregation with "+e.Name+"()")
		}
		if len(e.Args) == 1 {
			if v, ok := e.Args[0].(*Var); ok {
				if s, ok := c.vars[v.Name]; ok && c.slots[s].Type == query.SlotPath {
					return query.Fn{Name: e.Name, Slot: s}, nil
				}
			}
		}
		return nil, errorAt(e.At, ErrInvalid, "", "%s() takes one path variable, as %s(p) for MATCH p = (…)", e.Name, e.Name)
	}
	return nil, later(e.Position(), "EXISTS")
}

func (c *compiler) exprs(xs []Expr) ([]query.Expr, error) {
	out := make([]query.Expr, len(xs))
	for i, x := range xs {
		var err error
		if out[i], err = c.expr(x); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// value reads a parameter's value. Numbers stay JSON's: float64, or int64 from a Go
// caller.
func value(v any) (any, error) {
	switch v := v.(type) {
	case nil, bool, string, int64, float64:
		return v, nil
	case int:
		return int64(v), nil
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			var err error
			if out[i], err = value(x); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("is a %T; Atlas Graph Query takes null, booleans, numbers, strings and lists", v)
}

func kindNames() string {
	var names []string
	for _, k := range graphmodel.Kinds() {
		names = append(names, k.Name)
	}
	return strings.Join(names, ", ")
}

func edgeKindNames() string {
	var names []string
	for _, k := range graphmodel.EdgeKinds() {
		names = append(names, k.Name)
	}
	return strings.Join(names, ", ")
}
