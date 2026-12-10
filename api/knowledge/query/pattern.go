package query

import (
	"slices"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
)

// The pattern plan (ADR-0592 §4, ake11-query-language.md §4): the engine's plan for
// Atlas Graph Query. Package cypher compiles text into a PatternQuery; Engine.Match
// runs it over the graph as the caller may see it. A pattern answer has no
// placeholders: a pattern that would pass a hidden node or statement does not match,
// exactly as if it were not there (§3).

// Pattern limits: the bounds of ADR-0592 beside the walk's visit cap and deadline.
const (
	// DefaultScanCap: visible nodes a scan without a start may decide.
	DefaultScanCap = 100_000
	// DefaultRowCap: intermediate rows one query may make.
	DefaultRowCap = 100_000
	// DefaultResultCap: rows one answer returns.
	DefaultResultCap = 1_000
)

// Partial reasons a pattern answer adds to the walk's.
const (
	PartialScanCap   = "scan-cap"
	PartialRowCap    = "row-cap"
	PartialResultCap = "result-cap"
)

// NodeProperties and RelationshipProperties are the properties a pattern reads from
// the index. The observed ones (ADR-0591 §2) are read through an Observer, and only
// by an engine that has one.
var (
	NodeProperties                 = []string{"id", "kind", "name", "state", "layer", "application", "elementType"}
	RelationshipProperties         = []string{"kind", "layer", "verification", "provenance", "validFrom", "validTo", "statement", "element", "elementType"}
	ObservedNodeProperties         = []string{"live", "completed", "severity"}
	ObservedRelationshipProperties = []string{"taken"}
)

// SlotType is what a variable holds.
type SlotType uint8

// The slot types.
const (
	SlotNode  SlotType = iota + 1 // one node
	SlotRel                       // one relationship
	SlotHops                      // the relationships of a variable-length pattern
	SlotPath                      // a path
	SlotValue                     // what WITH or RETURN computed: any value
)

// PatternQuery is a compiled query: its variables, its clauses and what it returns.
// Package cypher builds it; Match trusts its slot numbers once they are validated.
type PatternQuery struct {
	// Slots are the variables, named or anonymous (""), and the columns of WITH and
	// RETURN.
	Slots   []Slot
	Clauses []PatternClause
	Return  ProjectionStep
	Time    *Time
	// Verification is one of Default (also ""), VerifiedOnly and IncludeRetired.
	Verification string
}

// Slot is one variable.
type Slot struct {
	Name string
	Type SlotType
}

// PatternClause is one MATCH: its patterns and the conjuncts of its WHERE, which
// include the patterns' node property maps. An Optional one keeps each row its
// patterns do not extend once, with the clause's new variables null. A clause with
// With is a WITH instead, and has neither patterns nor conditions of its own.
type PatternClause struct {
	Chains   []Chain
	Where    []Expr
	Optional bool
	With     *ProjectionStep
}

// ProjectionStep is WITH or RETURN: its columns, then DISTINCT, ORDER BY, SKIP and
// LIMIT, then (for WITH) its WHERE. Each column binds a slot of its own. When a
// column is an aggregate, the others are the grouping keys. ORDER BY reads the
// projected row: the columns, and the variables before them unless the projection
// aggregates or is DISTINCT.
type ProjectionStep struct {
	Columns  []Column
	Distinct bool
	OrderBy  []SortKey
	Skip     int
	Limit    *int // nil: no LIMIT
	Where    []Expr
}

// SortKey is one ORDER BY key.
type SortKey struct {
	Expr Expr
	Desc bool
}

// Chain is one pattern: nodes joined by relationships, Rels[i] between Nodes[i] and
// Nodes[i+1].
type Chain struct {
	Path  int // the path variable's slot, or -1
	Nodes []NodeStep
	Rels  []RelStep
}

// NodeStep is one node of a pattern. Kinds are alternatives; none means any kind.
type NodeStep struct {
	Slot  int
	Kinds []string
}

// RelStep is one relationship of a pattern. Dir is read from Nodes[i] to Nodes[i+1].
// A Hops step binds a list (SlotHops) of Min to Max relationships; otherwise it
// binds one (SlotRel) and Min and Max are 1. Props must not refer to variables.
type RelStep struct {
	Slot     int
	Kinds    []string // none means every declared kind
	Dir      graphmodel.Direction
	Hops     bool
	Min, Max int
	Props    []PropEq
}

// PropEq requires a relationship property to equal a value.
type PropEq struct {
	Key   string
	Value Expr
}

// Column is one projected value, its name and the slot it binds. A column whose
// slot is a node, relationship, list of relationships or path is that variable
// carried on (a SlotRef); every other column's slot is a SlotValue.
type Column struct {
	Name string
	Slot int
	Expr Expr
}

// Expr is an expression over one row. Its implementations are below.
type Expr interface {
	eval(r *rowCtx) any
	slots(add func(int))
}

// The expressions.
type (
	// Const is a literal or a parameter's value: nil, bool, int64, float64, string,
	// or []any of these.
	Const struct{ Value any }
	// ListOf is a list of expressions.
	ListOf struct{ Items []Expr }
	// SlotRef is a variable's value.
	SlotRef struct{ Slot int }
	// PropOf is a property of a node or relationship variable.
	PropOf struct {
		Slot int
		Key  string
	}
	// Op is a binary operator: AND, OR, =, <>, <, <=, >, >=, IN, STARTS WITH,
	// ENDS WITH or CONTAINS.
	Op struct {
		Op   string
		L, R Expr
	}
	// Not negates.
	Not struct{ X Expr }
	// Neg is the unary minus.
	Neg struct{ X Expr }
	// Null is IS NULL, or IS NOT NULL with Not.
	Null struct {
		X   Expr
		Not bool
	}
	// Fn is length, nodes or relationships of a path variable.
	Fn struct {
		Name string
		Slot int
	}
	// Agg is an aggregate: count, collect, min, max, sum or avg of X, of its
	// distinct values with Distinct. X is nil only for count(*). It is a whole
	// column of a projection, never part of an expression.
	Agg struct {
		Fn       string
		Distinct bool
		X        Expr
	}
	// Exists is true when Clause matches from the row: a semi-join, and with Not
	// an anti-join. Outer are the slots of the row it reads; its other slots are
	// its own. Clause has patterns, and is neither optional nor a WITH.
	Exists struct {
		Clause *PatternClause
		Outer  []int
	}
)

func (Const) slots(func(int))      {}
func (e ListOf) slots(f func(int)) { each(e.Items, f) }
func (e SlotRef) slots(f func(int)) {
	f(e.Slot)
}
func (e PropOf) slots(f func(int)) { f(e.Slot) }
func (e Op) slots(f func(int))     { e.L.slots(f); e.R.slots(f) }
func (e Not) slots(f func(int))    { e.X.slots(f) }
func (e Neg) slots(f func(int))    { e.X.slots(f) }
func (e Null) slots(f func(int))   { e.X.slots(f) }
func (e Fn) slots(f func(int))     { f(e.Slot) }
func (e Agg) slots(f func(int)) {
	if e.X != nil {
		e.X.slots(f)
	}
}
func (e Exists) slots(f func(int)) {
	for _, s := range e.Outer {
		f(s)
	}
}

// Slots calls f with every slot e reads.
func Slots(e Expr, f func(int)) { e.slots(f) }

func each(xs []Expr, f func(int)) {
	for _, x := range xs {
		x.slots(f)
	}
}

// The values a row holds in its slots, before they are rendered.
type (
	// relVal is one relationship, as read at the node from.
	relVal struct {
		from index.Ref
		e    index.Edge
	}
	// hopsVal is a variable-length binding, in the pattern's order: rels, and the
	// nodes between them (one fewer).
	hopsVal struct {
		rels  []relVal
		nodes []index.Ref
	}
	// pathVal is a path: its nodes and the relationships between them.
	pathVal struct {
		nodes []index.Ref
		rels  []relVal
	}
)

// relKey identifies a relationship whatever node it was read at. Two elements with
// one target are two relationships.
type relKey struct {
	subject, object index.Ref
	kind            string
	stmt            native.ID
	element         string
}

func (r relVal) key() relKey {
	k := relKey{subject: r.from, object: r.e.Other, kind: r.e.Kind, stmt: r.e.Assertion, element: r.e.Element}
	if !r.e.Out {
		k.subject, k.object = k.object, k.subject
	}
	return k
}

// PathValue is a returned path.
type PathValue struct {
	Nodes         []ProjectedNode `json:"nodes"`
	Relationships []Via           `json:"relationships"`
}

// PatternGraph holds the distinct nodes and relationships of an answer's rows, in
// the projection's shapes, so a view can draw them.
type PatternGraph struct {
	Nodes []ProjectedNode `json:"nodes"`
	Edges []Via           `json:"edges"`
}

// PatternAnswer is what a pattern query returns.
type PatternAnswer struct {
	Columns []string `json:"columns"`
	// Rows hold one value per column: null, a boolean, a number, a string, a list,
	// a node (ProjectedNode), a relationship (Via) or a path (PathValue).
	Rows  [][]any      `json:"rows"`
	Graph PatternGraph `json:"graph"`
	// Partial names the bound that ended a plain match early.
	Partial string `json:"partial,omitempty"`
	// Visits counts the visible relationships followed, Scanned the visible nodes
	// scans decided.
	Visits       int       `json:"visits"`
	Scanned      int       `json:"scanned"`
	IndexBuiltAt time.Time `json:"indexBuiltAt"`
}

// validatePattern checks what Match must be able to trust: slot numbers and types,
// declared kinds, property keys, hop counts, and aggregates only as whole columns.
func validatePattern(q PatternQuery) error {
	v := &validator{q: q}
	for _, c := range q.Clauses {
		if err := v.clause(c, true); err != nil {
			return err
		}
	}
	if len(q.Return.Columns) == 0 {
		return invalid("RETURN has no columns")
	}
	return v.projection(q.Return)
}

type validator struct{ q PatternQuery }

func (v *validator) slot(i int, want ...SlotType) error {
	if i < 0 || i >= len(v.q.Slots) || !slices.Contains(want, v.q.Slots[i].Type) {
		return invalid("slot %d is not a variable of the expected type", i)
	}
	return nil
}

var anySlot = []SlotType{SlotNode, SlotRel, SlotHops, SlotPath, SlotValue}

func (v *validator) clause(c PatternClause, top bool) error {
	if c.With != nil {
		if !top || len(c.Chains) > 0 || len(c.Where) > 0 || c.Optional {
			return invalid("a WITH has neither patterns nor conditions of its own")
		}
		return v.projection(*c.With)
	}
	if len(c.Chains) == 0 {
		return invalid("a MATCH has no pattern")
	}
	if c.Optional && !top {
		return invalid("EXISTS takes a plain MATCH")
	}
	for _, ch := range c.Chains {
		if err := v.chain(ch); err != nil {
			return err
		}
	}
	return v.exprs(c.Where)
}

func (v *validator) chain(ch Chain) error {
	if len(ch.Nodes) != len(ch.Rels)+1 {
		return invalid("a pattern has %d nodes and %d relationships", len(ch.Nodes), len(ch.Rels))
	}
	if ch.Path >= 0 {
		if err := v.slot(ch.Path, SlotPath); err != nil {
			return err
		}
	}
	for _, n := range ch.Nodes {
		if err := v.slot(n.Slot, SlotNode); err != nil {
			return err
		}
		for _, k := range n.Kinds {
			if _, ok := graphmodel.KindOf(k); !ok {
				return invalid("node kind %q is not declared", k)
			}
		}
	}
	for _, r := range ch.Rels {
		want := SlotRel
		if r.Hops {
			want = SlotHops
		}
		if err := v.slot(r.Slot, want); err != nil {
			return err
		}
		if _, err := index.MaskOf(r.Kinds...); err != nil {
			return invalid("%v", err)
		}
		if r.Min < 0 || r.Min > r.Max || r.Max > MaxDepth || (!r.Hops && (r.Min != 1 || r.Max != 1)) {
			return invalid("hops %d..%d are not between 0 and %d", r.Min, r.Max, MaxDepth)
		}
		if r.Dir < graphmodel.Out || r.Dir > graphmodel.Both {
			return invalid("direction %d is not known", r.Dir)
		}
		for _, p := range r.Props {
			if !slices.Contains(RelationshipProperties, p.Key) {
				return invalid("property %q is not declared", p.Key)
			}
			if !constant(p.Value) {
				return invalid("a relationship property map takes a value")
			}
		}
	}
	return nil
}

// constant reports whether e reads no row: no slot and no subquery.
func constant(e Expr) bool {
	switch e := e.(type) {
	case Const:
		return true
	case ListOf:
		return !slices.ContainsFunc(e.Items, func(x Expr) bool { return !constant(x) })
	case Neg:
		return constant(e.X)
	}
	return false
}

func (v *validator) projection(p ProjectionStep) error {
	seen := map[int]bool{}
	for _, c := range p.Columns {
		if err := v.slot(c.Slot, anySlot...); err != nil {
			return err
		}
		if seen[c.Slot] {
			return invalid("slot %d is projected twice", c.Slot)
		}
		seen[c.Slot] = true
		// A column carries a variable on only as itself; anything else is a value.
		if t := v.q.Slots[c.Slot].Type; t != SlotValue {
			if ref, ok := c.Expr.(SlotRef); !ok || v.slot(ref.Slot, t) != nil {
				return invalid("column %q is not a variable of its slot's type", c.Name)
			}
		}
		if a, ok := c.Expr.(Agg); ok {
			if !slices.Contains(aggregates, a.Fn) || (a.X == nil && (a.Fn != "count" || a.Distinct)) {
				return invalid("aggregate %q is not known", a.Fn)
			}
			if a.X == nil {
				continue
			}
			if err := v.expr(a.X); err != nil {
				return err
			}
			continue
		}
		if err := v.expr(c.Expr); err != nil {
			return err
		}
	}
	for _, k := range p.OrderBy {
		if err := v.expr(k.Expr); err != nil {
			return err
		}
	}
	if p.Skip < 0 || (p.Limit != nil && *p.Limit < 0) {
		return invalid("SKIP and LIMIT are not negative")
	}
	return v.exprs(p.Where)
}

var aggregates = []string{"count", "collect", "min", "max", "sum", "avg"}

func (v *validator) exprs(xs []Expr) error {
	for _, x := range xs {
		if err := v.expr(x); err != nil {
			return err
		}
	}
	return nil
}

func (v *validator) expr(e Expr) error {
	switch e := e.(type) {
	case ListOf:
		return v.exprs(e.Items)
	case SlotRef:
		return v.slot(e.Slot, anySlot...)
	case PropOf:
		if err := v.slot(e.Slot, SlotNode, SlotRel); err != nil {
			return err
		}
		keys := slices.Concat(NodeProperties, ObservedNodeProperties)
		if v.q.Slots[e.Slot].Type == SlotRel {
			keys = slices.Concat(RelationshipProperties, ObservedRelationshipProperties)
		}
		if !slices.Contains(keys, e.Key) {
			return invalid("property %q is not declared", e.Key)
		}
	case Op:
		if !slices.Contains(operators, e.Op) {
			return invalid("operator %q is not known", e.Op)
		}
		if err := v.expr(e.L); err != nil {
			return err
		}
		return v.expr(e.R)
	case Not:
		return v.expr(e.X)
	case Neg:
		return v.expr(e.X)
	case Null:
		return v.expr(e.X)
	case Fn:
		if !slices.Contains([]string{"length", "nodes", "relationships"}, e.Name) {
			return invalid("function %q is not known", e.Name)
		}
		return v.slot(e.Slot, SlotPath)
	case Exists:
		if e.Clause == nil {
			return invalid("EXISTS has no pattern")
		}
		for _, s := range e.Outer {
			if err := v.slot(s, anySlot...); err != nil {
				return err
			}
		}
		return v.clause(*e.Clause, false)
	case Const:
	case Agg:
		return invalid("an aggregate is a whole column of WITH or RETURN")
	default:
		return invalid("an expression of type %T", e)
	}
	return nil
}

var operators = []string{"AND", "OR", "=", "<>", "<", "<=", ">", ">=", "IN", "STARTS WITH", "ENDS WITH", "CONTAINS"}
