// Package cypher parses Atlas Graph Query, the knowledge engine's read-only
// openCypher subset (ADR-0592 §1, ake11-query-language.md §2). It turns text into a
// syntax tree and refuses, by name, every feature outside the subset. Compile
// resolves the tree's names against the catalogue and makes the pattern plan that
// query.Engine.Match runs (compile.go). It reads nothing itself.
//
// The grammar, with keywords case-insensitive:
//
//	query       = clause { clause } [ ";" ]          // the last clause is RETURN
//	clause      = [ "OPTIONAL" ] "MATCH" patterns [ "WHERE" expr ]
//	            | "WITH" projection [ "WHERE" expr ]
//	            | "RETURN" projection
//	projection  = [ "DISTINCT" ] ( "*" | item { "," item } )
//	              [ "ORDER" "BY" sort { "," sort } ] [ "SKIP" expr ] [ "LIMIT" expr ]
//	item        = expr [ "AS" name ]
//	sort        = expr [ "ASC" | "ASCENDING" | "DESC" | "DESCENDING" ]
//	patterns    = pattern { "," pattern }
//	pattern     = [ name "=" ] node { rel node }
//	node        = "(" [ name ] [ ":" name { "|" name } ] [ props ] ")"
//	rel         = ( "-" | "<-" ) [ "[" [ name ] [ ":" name { "|" [ ":" ] name } ] [ hops ] [ props ] "]" ] ( "-" | "->" )
//	hops        = "*" ( int | [ int ] ".." int )          // at most MaxHops, never unbounded
//	props       = "{" [ name ":" expr { "," name ":" expr } ] "}"
//	expr        = or
//	or          = and { "OR" and }
//	and         = not { "AND" not }
//	not         = "NOT" not | comparison
//	comparison  = predicate [ ( "=" | "<>" | "<" | "<=" | ">" | ">=" ) predicate ]
//	predicate   = unary [ "IN" unary | "STARTS" "WITH" unary | "ENDS" "WITH" unary
//	                    | "CONTAINS" unary | "IS" [ "NOT" ] "NULL" ]
//	unary       = [ "-" ] postfix
//	postfix     = atom { "." name }
//	atom        = int | float | string | "TRUE" | "FALSE" | "NULL" | "$" name
//	            | "[" [ expr { "," expr } ] "]" | "(" expr ")"
//	            | "EXISTS" "{" [ "MATCH" ] patterns [ "WHERE" expr ] "}"
//	            | function "(" [ "DISTINCT" ] ( "*" | [ expr { "," expr } ] ) ")"
//	            | name
//	function    = "count" | "collect" | "min" | "max" | "sum" | "avg"
//	            | "length" | "nodes" | "relationships"
//
// A name is a letter or "_" followed by letters, digits and "_", or any text in
// backticks. Comments are "//" to the end of the line and "/* … */".
package cypher

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Bounds on the text, so that no input makes the parser slow or deep.
const (
	MaxQueryBytes = 16 << 10
	MaxTokens     = 4096
	MaxDepth      = 64 // nesting of expressions and EXISTS
	MaxHops       = 16 // the longest variable-length relationship, as ADR-0589's MaxDepth
)

// The kinds of error, for errors.Is.
var (
	ErrSyntax      = errors.New("syntax error")
	ErrUnsupported = errors.New("not in Atlas Graph Query")
	ErrTooLarge    = errors.New("query too large")
)

// Pos is a place in the text, from 1.
type Pos struct{ Line, Column int }

func (p Pos) String() string { return fmt.Sprintf("line %d, column %d", p.Line, p.Column) }

// Error is a refusal with its place in the text. Feature names an unsupported
// feature, so that a client can say what is missing.
type Error struct {
	Pos     Pos
	Kind    error
	Feature string
	Msg     string
}

func (e *Error) Error() string { return e.Pos.String() + ": " + e.Msg }
func (e *Error) Unwrap() error { return e.Kind }

func errorAt(p Pos, kind error, feature, format string, args ...any) *Error {
	return &Error{Pos: p, Kind: kind, Feature: feature, Msg: fmt.Sprintf(format, args...)}
}

// Query is a parsed query: its clauses in order, the last one RETURN.
type Query struct{ Clauses []Clause }

// Clause is a Match, a With or a Return.
type Clause interface{ clause() }

// Match is MATCH or OPTIONAL MATCH.
type Match struct {
	Pos      Pos
	Optional bool
	Patterns []Pattern
	Where    Expr // nil without WHERE
}

// With is WITH, which projects and may filter.
type With struct {
	Pos        Pos
	Projection Projection
	Where      Expr
}

// Return is the final projection.
type Return struct {
	Pos        Pos
	Projection Projection
}

func (*Match) clause()  {}
func (*With) clause()   {}
func (*Return) clause() {}

// Projection is what WITH and RETURN keep.
type Projection struct {
	Distinct bool
	Star     bool
	Items    []Item
	OrderBy  []Sort
	Skip     Expr
	Limit    Expr
}

// Item is one projected expression and its name; Alias is empty when none is given.
type Item struct {
	Expr  Expr
	Alias string
}

// Sort is one ORDER BY key.
type Sort struct {
	Expr Expr
	Desc bool
}

// Pattern is a chain of nodes joined by relationships: len(Rels) == len(Nodes)-1.
type Pattern struct {
	Pos   Pos
	Var   string // the path variable, or empty
	Nodes []NodePattern
	Rels  []RelPattern
}

// NodePattern is (v:kind|kind {k: v}).
type NodePattern struct {
	Pos   Pos
	Var   string
	Kinds []string // alternatives; empty means any kind
	Props []Prop
}

// Direction of a relationship pattern, as written from left to right.
type Direction int

const (
	Both Direction = iota // -[]-
	Out                   // -[]->
	In                    // <-[]-
)

// RelPattern is -[r:kind|kind *min..max {k: v}]->. MinHops and MaxHops are 1 for
// a single hop.
type RelPattern struct {
	Pos              Pos
	Var              string
	Kinds            []string
	Dir              Direction
	VarLength        bool
	MinHops, MaxHops int
	Props            []Prop
}

// Prop is one key and value of a property map.
type Prop struct {
	Key   string
	Value Expr
}

// Expr is an expression.
type Expr interface {
	Position() Pos
	expr()
}

// Literal is a string, an int64, a float64, a bool or nil.
type Literal struct {
	At    Pos
	Value any
}

// List is [a, b, …].
type List struct {
	At    Pos
	Items []Expr
}

// Param is $name.
type Param struct {
	At   Pos
	Name string
}

// Var is a variable.
type Var struct {
	At   Pos
	Name string
}

// Property is x.key.
type Property struct {
	At  Pos
	Of  Expr
	Key string
}

// Binary is a binary operator: OR, AND, =, <>, <, <=, >, >=, IN, STARTS WITH,
// ENDS WITH, CONTAINS.
type Binary struct {
	At   Pos
	Op   string
	L, R Expr
}

// Unary is NOT x or -x.
type Unary struct {
	At Pos
	Op string
	X  Expr
}

// IsNull is x IS NULL, or x IS NOT NULL when Not.
type IsNull struct {
	At  Pos
	X   Expr
	Not bool
}

// Call is a function call. Star is count(*).
type Call struct {
	At       Pos
	Name     string // lower case
	Distinct bool
	Star     bool
	Args     []Expr
}

// Exists is EXISTS { MATCH … WHERE … }.
type Exists struct {
	At       Pos
	Patterns []Pattern
	Where    Expr
}

func (e *Literal) Position() Pos  { return e.At }
func (e *List) Position() Pos     { return e.At }
func (e *Param) Position() Pos    { return e.At }
func (e *Var) Position() Pos      { return e.At }
func (e *Property) Position() Pos { return e.At }
func (e *Binary) Position() Pos   { return e.At }
func (e *Unary) Position() Pos    { return e.At }
func (e *IsNull) Position() Pos   { return e.At }
func (e *Call) Position() Pos     { return e.At }
func (e *Exists) Position() Pos   { return e.At }

func (*Literal) expr()  {}
func (*List) expr()     {}
func (*Param) expr()    {}
func (*Var) expr()      {}
func (*Property) expr() {}
func (*Binary) expr()   {}
func (*Unary) expr()    {}
func (*IsNull) expr()   {}
func (*Call) expr()     {}
func (*Exists) expr()   {}

// Shape is the query's clauses in order, as "MATCH,WHERE,WITH,RETURN": what the
// audit records of it, since its text may carry content.
func (q *Query) Shape() string {
	var parts []string
	for _, c := range q.Clauses {
		switch c := c.(type) {
		case *Match:
			if c.Optional {
				parts = append(parts, "OPTIONAL MATCH")
			} else {
				parts = append(parts, "MATCH")
			}
			if c.Where != nil {
				parts = append(parts, "WHERE")
			}
		case *With:
			parts = append(parts, "WITH")
			if c.Where != nil {
				parts = append(parts, "WHERE")
			}
		case *Return:
			parts = append(parts, "RETURN")
		}
	}
	return strings.Join(parts, ",")
}

// String writes the query in canonical form: keywords in upper case, one space
// between tokens, every subexpression parenthesized. Parsing it again gives the
// same tree.
func (q *Query) String() string {
	var b strings.Builder
	for i, c := range q.Clauses {
		if i > 0 {
			b.WriteByte(' ')
		}
		switch c := c.(type) {
		case *Match:
			if c.Optional {
				b.WriteString("OPTIONAL ")
			}
			b.WriteString("MATCH ")
			writePatterns(&b, c.Patterns)
			writeWhere(&b, c.Where)
		case *With:
			b.WriteString("WITH ")
			writeProjection(&b, c.Projection)
			writeWhere(&b, c.Where)
		case *Return:
			b.WriteString("RETURN ")
			writeProjection(&b, c.Projection)
		}
	}
	return b.String()
}

func writeWhere(b *strings.Builder, w Expr) {
	if w != nil {
		b.WriteString(" WHERE ")
		writeExpr(b, w)
	}
}

func writeProjection(b *strings.Builder, p Projection) {
	if p.Distinct {
		b.WriteString("DISTINCT ")
	}
	if p.Star {
		b.WriteString("*")
	}
	for i, it := range p.Items {
		if i > 0 {
			b.WriteString(", ")
		}
		writeExpr(b, it.Expr)
		if it.Alias != "" {
			b.WriteString(" AS " + label(it.Alias))
		}
	}
	for i, s := range p.OrderBy {
		if i == 0 {
			b.WriteString(" ORDER BY ")
		} else {
			b.WriteString(", ")
		}
		writeExpr(b, s.Expr)
		if s.Desc {
			b.WriteString(" DESC")
		}
	}
	if p.Skip != nil {
		b.WriteString(" SKIP ")
		writeExpr(b, p.Skip)
	}
	if p.Limit != nil {
		b.WriteString(" LIMIT ")
		writeExpr(b, p.Limit)
	}
}

func writePatterns(b *strings.Builder, ps []Pattern) {
	for i, p := range ps {
		if i > 0 {
			b.WriteString(", ")
		}
		if p.Var != "" {
			b.WriteString(name(p.Var) + " = ")
		}
		for j, n := range p.Nodes {
			if j > 0 {
				writeRel(b, p.Rels[j-1])
			}
			b.WriteString("(" + name(n.Var))
			writeKinds(b, n.Kinds)
			writeProps(b, n.Props)
			b.WriteString(")")
		}
	}
}

func writeRel(b *strings.Builder, r RelPattern) {
	if r.Dir == In {
		b.WriteString("<-[")
	} else {
		b.WriteString("-[")
	}
	b.WriteString(name(r.Var))
	writeKinds(b, r.Kinds)
	if r.VarLength {
		fmt.Fprintf(b, "*%d..%d", r.MinHops, r.MaxHops)
	}
	writeProps(b, r.Props)
	if r.Dir == Out {
		b.WriteString("]->")
	} else {
		b.WriteString("]-")
	}
}

func writeKinds(b *strings.Builder, kinds []string) {
	for i, k := range kinds {
		if i == 0 {
			b.WriteString(":")
		} else {
			b.WriteString("|")
		}
		b.WriteString(label(k))
	}
}

func writeProps(b *strings.Builder, props []Prop) {
	if len(props) == 0 {
		return
	}
	b.WriteString(" {")
	for i, p := range props {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(label(p.Key) + ": ")
		writeExpr(b, p.Value)
	}
	b.WriteString("}")
}

func writeExpr(b *strings.Builder, e Expr) {
	switch e := e.(type) {
	case *Literal:
		switch v := e.Value.(type) {
		case string:
			b.WriteString(quote(v))
		case int64:
			b.WriteString(strconv.FormatInt(v, 10))
		case float64:
			s := strconv.FormatFloat(v, 'g', -1, 64)
			if !strings.ContainsAny(s, ".eEn") { // keep it a float: 2 -> 2.0
				s += ".0"
			}
			b.WriteString(s)
		case bool:
			b.WriteString(strings.ToUpper(strconv.FormatBool(v)))
		default:
			b.WriteString("NULL")
		}
	case *List:
		b.WriteString("[")
		for i, x := range e.Items {
			if i > 0 {
				b.WriteString(", ")
			}
			writeExpr(b, x)
		}
		b.WriteString("]")
	case *Param:
		b.WriteString("$" + e.Name) // a parameter name is always word characters
	case *Var:
		b.WriteString(name(e.Name))
	case *Property:
		writeExpr(b, e.Of)
		b.WriteString("." + label(e.Key))
	case *Binary:
		b.WriteString("(")
		writeExpr(b, e.L)
		b.WriteString(" " + e.Op + " ")
		writeExpr(b, e.R)
		b.WriteString(")")
	case *Unary:
		b.WriteString("(" + e.Op)
		if e.Op == "NOT" {
			b.WriteString(" ")
		}
		writeExpr(b, e.X)
		b.WriteString(")")
	case *IsNull:
		b.WriteString("(")
		writeExpr(b, e.X)
		if e.Not {
			b.WriteString(" IS NOT NULL)")
		} else {
			b.WriteString(" IS NULL)")
		}
	case *Call:
		b.WriteString(e.Name + "(")
		if e.Distinct {
			b.WriteString("DISTINCT ")
		}
		if e.Star {
			b.WriteString("*")
		}
		for i, x := range e.Args {
			if i > 0 {
				b.WriteString(", ")
			}
			writeExpr(b, x)
		}
		b.WriteString(")")
	case *Exists:
		b.WriteString("EXISTS { MATCH ")
		writePatterns(b, e.Patterns)
		writeWhere(b, e.Where)
		b.WriteString(" }")
	}
}

// quote writes a string literal that the lexer reads back as s.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\\', '\'':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// name writes a name bare when it lexes back as the same plain identifier and is
// no keyword, and in backticks otherwise.
func name(s string) string {
	if s == "" {
		return ""
	}
	if plainName(s) && !keywords[strings.ToUpper(s)] {
		return s
	}
	return "`" + s + "`"
}

// label writes a name where the grammar expects one, so a keyword needs no quotes:
// a kind, a property key, an alias.
func label(s string) string {
	if plainName(s) {
		return s
	}
	return "`" + s + "`"
}

func plainName(s string) bool {
	toks, err := lex(s)
	return err == nil && len(toks) == 2 && toks[0].kind == tIdent && !toks[0].quoted && toks[0].text == s
}

// keywords are the words a bare name may not be, so that the canonical form
// quotes them.
var keywords = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`MATCH OPTIONAL WHERE WITH RETURN DISTINCT ORDER BY SKIP LIMIT AS ASC ASCENDING DESC
		DESCENDING AND OR XOR NOT IN STARTS ENDS CONTAINS IS NULL TRUE FALSE EXISTS CASE WHEN THEN ELSE END
		CREATE MERGE SET DELETE DETACH REMOVE FOREACH CALL YIELD LOAD UNWIND UNION USE`) {
		keywords[k] = true
	}
}
