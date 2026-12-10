package cypher

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/query"
)

// ErrInvalid: the query names what the catalogue does not declare, a variable that
// is not bound, a parameter that is not given, or uses a value where it cannot be.
var ErrInvalid = errors.New("invalid query")

// Options are what a query is compiled with besides its text.
type Options struct {
	// Params are the parameters' values, JSON's: null, booleans, numbers, strings and
	// lists of them.
	Params map[string]any
	// Observed allows the observed properties (ADR-0591 §2): live, completed and
	// severity of a node, taken of a relationship. The request asks for them, and the
	// engine then needs an observer.
	Observed bool
}

// Compile resolves q's names against the catalogue and the parameters, and makes the
// pattern plan query.Engine.Match runs. The caller sets the plan's time and
// verification mode.
func Compile(q *Query, opts Options) (query.PatternQuery, error) {
	c := &compiler{params: opts.Params, observed: opts.Observed, vars: map[string]int{}}
	for _, cl := range q.Clauses {
		var err error
		switch cl := cl.(type) {
		case *Match:
			err = c.match(cl)
		case *With:
			var step query.ProjectionStep
			if step, err = c.projection(cl.Pos, cl.Projection, cl.Where, true); err == nil {
				c.out.Clauses = append(c.out.Clauses, query.PatternClause{With: &step})
			}
		case *Return:
			c.out.Return, err = c.projection(cl.Pos, cl.Projection, nil, false)
		}
		if err != nil {
			return query.PatternQuery{}, err
		}
	}
	c.out.Slots = c.slots
	return c.out, nil
}

type compiler struct {
	params   map[string]any
	observed bool
	slots    []query.Slot
	vars     map[string]int
	out      query.PatternQuery
}

// nodeProp is a node property map's entry, compiled once the clause's variables are
// all bound.
type nodeProp struct {
	slot int
	prop Prop
}

func (c *compiler) match(m *Match) error {
	cl, err := c.clause(m.Patterns, m.Where)
	cl.Optional = m.Optional
	c.out.Clauses = append(c.out.Clauses, cl)
	return err
}

// clause compiles the patterns and condition of a MATCH or an EXISTS.
func (c *compiler) clause(patterns []Pattern, where Expr) (query.PatternClause, error) {
	var cl query.PatternClause
	var props []nodeProp
	for _, p := range patterns {
		ch, np, err := c.pattern(p)
		if err != nil {
			return cl, err
		}
		cl.Chains = append(cl.Chains, ch)
		props = append(props, np...)
	}
	for _, np := range props {
		if err := c.key(np.prop.Value.Position(), query.SlotNode, np.prop.Key); err != nil {
			return cl, err
		}
		v, err := c.expr(np.prop.Value)
		if err != nil {
			return cl, err
		}
		cl.Where = append(cl.Where, query.Op{Op: "=", L: query.PropOf{Slot: np.slot, Key: np.prop.Key}, R: v})
	}
	ws, err := c.conditions(where)
	cl.Where = append(cl.Where, ws...)
	return cl, err
}

// conditions compiles a WHERE into its conjuncts.
func (c *compiler) conditions(where Expr) ([]query.Expr, error) {
	if where == nil {
		return nil, nil
	}
	var out []query.Expr
	for _, x := range conjuncts(where) {
		w, err := c.expr(x)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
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

// key checks a property name for a node or a relationship. An observed one needs
// the request to ask for the observed numbers.
func (c *compiler) key(p Pos, t query.SlotType, key string) error {
	keys, seen := query.NodeProperties, query.ObservedNodeProperties
	if t == query.SlotRel {
		keys, seen = query.RelationshipProperties, query.ObservedRelationshipProperties
	}
	switch {
	case slices.Contains(keys, key):
	case slices.Contains(seen, key) && !c.observed:
		return errorAt(p, ErrInvalid, "", "%s is an observed property; ask for the observed numbers (\"observed\": true) to read it", label(key))
	case !slices.Contains(seen, key):
		return errorAt(p, ErrInvalid, "", "a %s has no property %s; it has %s, and observed %s", typeName(t), label(key),
			strings.Join(keys, ", "), strings.Join(seen, ", "))
	}
	return nil
}

// projection compiles WITH or RETURN. Each column binds a new slot, and after a WITH
// its columns are the only variables. A column is named by its alias, else by its
// variable, else (in RETURN) by its text. ORDER BY reads the columns, by name or by
// the same text, and the variables before them unless the projection aggregates or is
// DISTINCT; WITH's WHERE reads the columns.
func (c *compiler) projection(pos Pos, pr Projection, where Expr, with bool) (query.ProjectionStep, error) {
	clause := map[bool]string{true: "WITH", false: "RETURN"}[with]
	step := query.ProjectionStep{Distinct: pr.Distinct}
	items := pr.Items
	if pr.Star {
		for _, v := range c.scope() {
			items = append(items, Item{Expr: &Var{At: pos, Name: v}})
		}
		if len(items) == 0 {
			return step, errorAt(pos, ErrInvalid, "", "%s * needs a named variable", clause)
		}
	}
	scope := map[string]int{}
	texts := map[string]int{}
	aggregates := false
	for _, it := range items {
		x, err := c.item(it.Expr)
		if err != nil {
			return step, err
		}
		_, isAgg := x.(query.Agg)
		aggregates = aggregates || isAgg
		text := canonical(it.Expr)
		col := it.Alias
		if v, ok := it.Expr.(*Var); ok && col == "" {
			col = v.Name
		}
		if col == "" {
			if with {
				return step, errorAt(it.Expr.Position(), ErrInvalid, "", "WITH needs a name for %s; write it AS a name", bare(text))
			}
			col = bare(text)
		}
		if _, dup := scope[col]; dup {
			return step, errorAt(it.Expr.Position(), ErrInvalid, "", "the column %s is in %s twice; name one with AS", col, clause)
		}
		typ := query.SlotValue
		if ref, ok := x.(query.SlotRef); ok {
			typ = c.slots[ref.Slot].Type
		}
		c.slots = append(c.slots, query.Slot{Name: col, Type: typ})
		s := len(c.slots) - 1
		scope[col], texts[text] = s, s
		step.Columns = append(step.Columns, query.Column{Name: col, Slot: s, Expr: x})
	}
	before := c.vars
	c.vars = scope
	if !aggregates && !pr.Distinct {
		c.vars = maps.Clone(before)
		maps.Copy(c.vars, scope)
	}
	for _, k := range pr.OrderBy {
		key := query.SortKey{Desc: k.Desc}
		if s, same := texts[canonical(k.Expr)]; same {
			key.Expr = query.SlotRef{Slot: s}
		} else {
			x, err := c.expr(k.Expr)
			if err != nil {
				return step, err
			}
			key.Expr = x
		}
		step.OrderBy = append(step.OrderBy, key)
	}
	c.vars = scope
	var err error
	if step.Skip, err = c.count(pr.Skip, "SKIP"); err != nil {
		return step, err
	}
	if pr.Limit != nil {
		n, err := c.count(pr.Limit, "LIMIT")
		if err != nil {
			return step, err
		}
		step.Limit = &n
	}
	step.Where, err = c.conditions(where)
	return step, err
}

// scope lists the named variables in scope, in the order they were bound.
func (c *compiler) scope() []string {
	names := slices.Collect(maps.Keys(c.vars))
	slices.SortFunc(names, func(a, b string) int { return c.vars[a] - c.vars[b] })
	return names // an anonymous variable is never in scope
}

func canonical(e Expr) string {
	var b strings.Builder
	writeExpr(&b, e)
	return b.String()
}

// item compiles a projected expression, which may be an aggregate as a whole.
func (c *compiler) item(e Expr) (query.Expr, error) {
	call, ok := e.(*Call)
	if !ok || !slices.Contains(aggregates, call.Name) {
		return c.expr(e)
	}
	if call.Star { // the parser lets only count take *
		if call.Distinct {
			return nil, errorAt(call.At, ErrInvalid, "", "count(*) counts rows, which are not distinct; write count(DISTINCT x)")
		}
		return query.Agg{Fn: "count"}, nil
	}
	if len(call.Args) != 1 {
		return nil, errorAt(call.At, ErrInvalid, "", "%s() takes one argument", call.Name)
	}
	x, err := c.expr(call.Args[0])
	return query.Agg{Fn: call.Name, Distinct: call.Distinct, X: x}, err
}

// count reads SKIP's or LIMIT's number: a whole number of at least 0, written or a
// parameter's.
func (c *compiler) count(e Expr, clause string) (int, error) {
	if e == nil {
		return 0, nil
	}
	var v any
	switch e := e.(type) {
	case *Literal:
		v = e.Value
	case *Param:
		x, err := c.expr(e)
		if err != nil {
			return 0, err
		}
		v = x.(query.Const).Value
	}
	switch n := v.(type) {
	case int64:
		if n >= 0 && n <= math.MaxInt32 {
			return int(n), nil
		}
	case float64:
		if n >= 0 && n <= math.MaxInt32 && n == math.Trunc(n) {
			return int(n), nil
		}
	}
	return 0, errorAt(e.Position(), ErrInvalid, "", "%s takes a whole number of at least 0, or a parameter that is one", clause)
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
			return nil, errorAt(e.At, ErrUnsupported, "aggregate inside an expression",
				"%s() is a whole column of WITH or RETURN, as WITH a, %s(…) AS n; filter or compute on n after it", e.Name, e.Name)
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
	return c.exists(e.(*Exists))
}

// exists compiles EXISTS { … }: its new variables are its own, and Outer are the
// slots of the row it reads.
func (c *compiler) exists(e *Exists) (query.Expr, error) {
	before, start := c.vars, len(c.slots)
	c.vars = maps.Clone(before)
	cl, err := c.clause(e.Patterns, e.Where)
	c.vars = before
	if err != nil {
		return nil, err
	}
	var outer []int
	add := func(s int) {
		if s < start && !slices.Contains(outer, s) {
			outer = append(outer, s)
		}
	}
	for _, ch := range cl.Chains {
		for _, n := range ch.Nodes {
			add(n.Slot)
		}
	}
	for _, w := range cl.Where {
		query.Slots(w, add)
	}
	slices.Sort(outer)
	return query.Exists{Clause: &cl, Outer: outer}, nil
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
