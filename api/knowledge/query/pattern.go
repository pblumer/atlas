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

// NodeProperties and RelationshipProperties are the properties a pattern reads.
var (
	NodeProperties         = []string{"id", "kind", "name", "state", "layer", "application"}
	RelationshipProperties = []string{"kind", "layer", "verification", "provenance", "validFrom", "validTo", "statement"}
)

// SlotType is what a variable holds.
type SlotType uint8

// The slot types.
const (
	SlotNode SlotType = iota + 1 // one node
	SlotRel                      // one relationship
	SlotHops                     // the relationships of a variable-length pattern
	SlotPath                     // a path
)

// PatternQuery is a compiled query: its variables, its MATCH clauses and what it
// returns. Package cypher builds it; Match trusts its slot numbers.
type PatternQuery struct {
	// Slots are the variables, named or anonymous ("").
	Slots   []Slot
	Clauses []PatternClause
	Return  []Column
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
// include the patterns' node property maps.
type PatternClause struct {
	Chains []Chain
	Where  []Expr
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

// Column is one returned value and its name.
type Column struct {
	Name string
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

// relKey identifies a relationship whatever node it was read at.
type relKey struct {
	subject, object index.Ref
	kind            string
	stmt            native.ID
}

func (r relVal) key() relKey {
	k := relKey{subject: r.from, object: r.e.Other, kind: r.e.Kind, stmt: r.e.Assertion}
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
// declared kinds, property keys and hop counts.
func validatePattern(q PatternQuery) error {
	slot := func(i int, want ...SlotType) error {
		if i < 0 || i >= len(q.Slots) || !slices.Contains(want, q.Slots[i].Type) {
			return invalid("slot %d is not a variable of the expected type", i)
		}
		return nil
	}
	var check func(e Expr) error
	check = func(e Expr) error {
		switch e := e.(type) {
		case ListOf:
			for _, x := range e.Items {
				if err := check(x); err != nil {
					return err
				}
			}
		case SlotRef:
			return slot(e.Slot, SlotNode, SlotRel, SlotHops, SlotPath)
		case PropOf:
			if err := slot(e.Slot, SlotNode, SlotRel); err != nil {
				return err
			}
			keys := NodeProperties
			if q.Slots[e.Slot].Type == SlotRel {
				keys = RelationshipProperties
			}
			if !slices.Contains(keys, e.Key) {
				return invalid("property %q is not declared", e.Key)
			}
		case Op:
			if !slices.Contains(operators, e.Op) {
				return invalid("operator %q is not known", e.Op)
			}
			if err := check(e.L); err != nil {
				return err
			}
			return check(e.R)
		case Not:
			return check(e.X)
		case Neg:
			return check(e.X)
		case Null:
			return check(e.X)
		case Fn:
			if !slices.Contains([]string{"length", "nodes", "relationships"}, e.Name) {
				return invalid("function %q is not known", e.Name)
			}
			return slot(e.Slot, SlotPath)
		case Const:
		default:
			return invalid("an expression of type %T", e)
		}
		return nil
	}
	for _, c := range q.Clauses {
		for _, ch := range c.Chains {
			if len(ch.Nodes) != len(ch.Rels)+1 {
				return invalid("a pattern has %d nodes and %d relationships", len(ch.Nodes), len(ch.Rels))
			}
			if ch.Path >= 0 {
				if err := slot(ch.Path, SlotPath); err != nil {
					return err
				}
			}
			for _, n := range ch.Nodes {
				if err := slot(n.Slot, SlotNode); err != nil {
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
				if err := slot(r.Slot, want); err != nil {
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
					refers := false
					p.Value.slots(func(int) { refers = true })
					if refers {
						return invalid("a relationship property map refers to a variable")
					}
					if err := check(p.Value); err != nil {
						return err
					}
				}
			}
		}
		for _, w := range c.Where {
			if err := check(w); err != nil {
				return err
			}
		}
	}
	for _, col := range q.Return {
		if err := check(col.Expr); err != nil {
			return err
		}
	}
	return nil
}

var operators = []string{"AND", "OR", "=", "<>", "<", "<=", ">", ">=", "IN", "STARTS WITH", "ENDS WITH", "CONTAINS"}
