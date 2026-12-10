package cypher

import (
	"strconv"
	"strings"
)

// functions are the functions of the subset.
var functions = map[string]bool{
	"count": true, "collect": true, "min": true, "max": true, "sum": true, "avg": true,
	"length": true, "nodes": true, "relationships": true,
}

// unsupportedClauses are clause keywords outside the subset, with the feature
// name a refusal gives.
var unsupportedClauses = map[string]string{
	"CREATE": "CREATE", "MERGE": "MERGE", "SET": "SET", "DELETE": "DELETE", "DETACH": "DETACH DELETE",
	"REMOVE": "REMOVE", "FOREACH": "FOREACH", "CALL": "CALL", "LOAD": "LOAD CSV", "UNWIND": "UNWIND",
	"UNION": "UNION", "USE": "USE",
}

// writeFeatures are the unsupported clauses that would write. A query holding one
// is refused before anything else is said about it.
var writeFeatures = map[string]bool{
	"CREATE": true, "MERGE": true, "SET": true, "DELETE": true, "DETACH DELETE": true, "REMOVE": true, "FOREACH": true,
}

// Parse parses one query. Every error is an *Error, whose Kind is ErrSyntax,
// ErrUnsupported or ErrTooLarge.
func Parse(text string) (*Query, error) {
	toks, err := lex(text)
	if err != nil {
		return nil, err
	}
	if w := firstWrite(toks); w != nil {
		return nil, w
	}
	p := &parser{toks: toks}
	q, err := p.query()
	if err != nil {
		return nil, err
	}
	return q, nil
}

// firstWrite refuses a query that holds a writing clause anywhere, whatever
// else is wrong with it, so that the answer to an attempted write is always
// "read-only".
func firstWrite(toks []token) *Error {
	for _, t := range toks {
		if t.kind == tIdent && !t.quoted {
			if f, ok := unsupportedClauses[strings.ToUpper(t.text)]; ok && writeFeatures[f] {
				return errorAt(t.pos, ErrUnsupported, f, "%s writes, and Atlas Graph Query only reads; statements are written through assert and propose", f)
			}
		}
	}
	return nil
}

type parser struct {
	toks  []token
	i     int
	depth int
}

func (p *parser) tok() token { return p.toks[p.i] }
func (p *parser) ahead(k int) token {
	if p.i+k < len(p.toks) {
		return p.toks[p.i+k]
	}
	return p.toks[len(p.toks)-1]
}
func (p *parser) move() token { t := p.toks[p.i]; p.i++; return t }

// is reports whether the token at k ahead is the keyword or punctuation s.
func (p *parser) isAt(k int, s string) bool {
	t := p.ahead(k)
	if t.kind == tPunct {
		return t.text == s
	}
	return t.kind == tIdent && !t.quoted && strings.EqualFold(t.text, s)
}

func (p *parser) is(s string) bool { return p.isAt(0, s) }

func (p *parser) accept(s string) bool {
	if p.is(s) {
		p.i++
		return true
	}
	return false
}

func (p *parser) expect(s string) error {
	if p.accept(s) {
		return nil
	}
	return p.unexpected("expected " + s)
}

func (p *parser) unexpected(what string) *Error {
	t := p.tok()
	if t.kind == tEOF {
		return errorAt(t.pos, ErrSyntax, "", "%s, but the query ends", what)
	}
	return errorAt(t.pos, ErrSyntax, "", "%s, not %s", what, describe(t))
}

func describe(t token) string {
	switch t.kind {
	case tString:
		return "a string"
	case tParam:
		return "$" + t.text
	default:
		return strconv.Quote(t.text)
	}
}

// name reads a name: any identifier, quoted or not.
func (p *parser) name(what string) (string, error) {
	if t := p.tok(); t.kind == tIdent {
		p.i++
		return t.text, nil
	}
	return "", p.unexpected("expected " + what)
}

// nest guards recursion, so that deep nesting is refused rather than exhausting
// the stack.
func (p *parser) nest() (func(), error) {
	p.depth++
	if p.depth > MaxDepth {
		return nil, errorAt(p.tok().pos, ErrTooLarge, "", "the query nests deeper than %d", MaxDepth)
	}
	return func() { p.depth-- }, nil
}

func (p *parser) unsupported(t token, feature, format string, args ...any) *Error {
	return errorAt(t.pos, ErrUnsupported, feature, format, args...)
}

func (p *parser) query() (*Query, error) {
	q := &Query{}
	for {
		t := p.tok()
		var c Clause
		var err error
		switch {
		case p.is("MATCH") || p.is("OPTIONAL"):
			c, err = p.match()
		case p.is("WITH"):
			c, err = p.with()
		case p.is("RETURN"):
			c, err = p.ret()
		case t.kind == tIdent && !t.quoted && unsupportedClauses[strings.ToUpper(t.text)] != "":
			f := unsupportedClauses[strings.ToUpper(t.text)]
			return nil, p.unsupported(t, f, "%s is not in Atlas Graph Query", f)
		default:
			if len(q.Clauses) == 0 {
				return nil, p.unexpected("expected MATCH")
			}
			return nil, p.unexpected("expected MATCH, OPTIONAL MATCH, WITH or RETURN")
		}
		if err != nil {
			return nil, err
		}
		q.Clauses = append(q.Clauses, c)
		if _, ok := c.(*Return); ok {
			if t := p.tok(); t.kind == tIdent && !t.quoted && unsupportedClauses[strings.ToUpper(t.text)] != "" {
				f := unsupportedClauses[strings.ToUpper(t.text)]
				return nil, p.unsupported(t, f, "%s is not in Atlas Graph Query", f)
			}
			p.accept(";")
			if p.tok().kind != tEOF {
				return nil, p.unexpected("RETURN ends the query; expected its end")
			}
			return q, nil
		}
	}
}

func (p *parser) match() (*Match, error) {
	m := &Match{Pos: p.tok().pos, Optional: p.accept("OPTIONAL")}
	if err := p.expect("MATCH"); err != nil {
		return nil, err
	}
	var err error
	if m.Patterns, err = p.patterns(); err != nil {
		return nil, err
	}
	if m.Where, err = p.where(); err != nil {
		return nil, err
	}
	return m, nil
}

func (p *parser) with() (*With, error) {
	w := &With{Pos: p.move().pos}
	var err error
	if w.Projection, err = p.projection(); err != nil {
		return nil, err
	}
	if w.Where, err = p.where(); err != nil {
		return nil, err
	}
	return w, nil
}

func (p *parser) ret() (*Return, error) {
	r := &Return{Pos: p.move().pos}
	var err error
	r.Projection, err = p.projection()
	return r, err
}

func (p *parser) where() (Expr, error) {
	if !p.accept("WHERE") {
		return nil, nil
	}
	return p.expr()
}

func (p *parser) projection() (Projection, error) {
	var pr Projection
	pr.Distinct = p.accept("DISTINCT")
	if p.accept("*") {
		pr.Star = true
	} else {
		for {
			e, err := p.expr()
			if err != nil {
				return pr, err
			}
			it := Item{Expr: e}
			if p.accept("AS") {
				if it.Alias, err = p.name("a name after AS"); err != nil {
					return pr, err
				}
			}
			pr.Items = append(pr.Items, it)
			if !p.accept(",") {
				break
			}
		}
	}
	if p.accept("ORDER") {
		if err := p.expect("BY"); err != nil {
			return pr, err
		}
		for {
			e, err := p.expr()
			if err != nil {
				return pr, err
			}
			s := Sort{Expr: e}
			switch {
			case p.accept("DESC") || p.accept("DESCENDING"):
				s.Desc = true
			case p.accept("ASC") || p.accept("ASCENDING"):
			}
			pr.OrderBy = append(pr.OrderBy, s)
			if !p.accept(",") {
				break
			}
		}
	}
	var err error
	if p.accept("SKIP") {
		if pr.Skip, err = p.expr(); err != nil {
			return pr, err
		}
	}
	if p.accept("LIMIT") {
		if pr.Limit, err = p.expr(); err != nil {
			return pr, err
		}
	}
	return pr, nil
}

func (p *parser) patterns() ([]Pattern, error) {
	var out []Pattern
	for {
		pt, err := p.pattern()
		if err != nil {
			return nil, err
		}
		out = append(out, pt)
		if !p.accept(",") {
			return out, nil
		}
	}
}

func (p *parser) pattern() (Pattern, error) {
	pt := Pattern{Pos: p.tok().pos}
	if p.tok().kind == tIdent && p.isAt(1, "=") {
		pt.Var = p.move().text
		p.move()
	}
	if t := p.tok(); p.is("shortestPath") || p.is("allShortestPaths") {
		return pt, p.unsupported(t, t.text, "%s is not in Atlas Graph Query yet", t.text)
	}
	n, err := p.node()
	if err != nil {
		return pt, err
	}
	pt.Nodes = append(pt.Nodes, n)
	for p.is("-") || p.is("<") {
		r, err := p.rel()
		if err != nil {
			return pt, err
		}
		n, err := p.node()
		if err != nil {
			return pt, err
		}
		pt.Rels, pt.Nodes = append(pt.Rels, r), append(pt.Nodes, n)
	}
	return pt, nil
}

func (p *parser) node() (NodePattern, error) {
	n := NodePattern{Pos: p.tok().pos}
	if err := p.expect("("); err != nil {
		return n, err
	}
	if p.tok().kind == tIdent {
		n.Var = p.move().text
	}
	var err error
	if n.Kinds, err = p.kinds(false); err != nil {
		return n, err
	}
	if n.Props, err = p.props(); err != nil {
		return n, err
	}
	return n, p.expect(")")
}

// kinds reads ":a|b". A node has one kind, so ":a:b" is refused; a relationship
// may repeat the colon after "|", as openCypher allows.
func (p *parser) kinds(rel bool) ([]string, error) {
	if !p.accept(":") {
		return nil, nil
	}
	var out []string
	for {
		k, err := p.name("a kind after :")
		if err != nil {
			return nil, err
		}
		out = append(out, k)
		if p.is(":") {
			return nil, p.unsupported(p.tok(), "several labels", "a node or relationship has one kind; write alternatives as :a|b")
		}
		if !p.accept("|") {
			return out, nil
		}
		if rel {
			p.accept(":")
		}
	}
}

func (p *parser) props() ([]Prop, error) {
	if p.tok().kind == tParam {
		return nil, p.unsupported(p.tok(), "parameter map", "a property map must be written out; use $name for its values")
	}
	if !p.accept("{") {
		return nil, nil
	}
	var out []Prop
	if p.accept("}") {
		return out, nil
	}
	for {
		k, err := p.name("a property name")
		if err != nil {
			return nil, err
		}
		if err := p.expect(":"); err != nil {
			return nil, err
		}
		v, err := p.expr()
		if err != nil {
			return nil, err
		}
		out = append(out, Prop{Key: k, Value: v})
		if !p.accept(",") {
			return out, p.expect("}")
		}
	}
}

func (p *parser) rel() (RelPattern, error) {
	r := RelPattern{Pos: p.tok().pos, Dir: Both, MinHops: 1, MaxHops: 1}
	in := p.accept("<")
	if err := p.expect("-"); err != nil {
		return r, err
	}
	if p.accept("[") {
		if p.tok().kind == tIdent {
			r.Var = p.move().text
		}
		var err error
		if r.Kinds, err = p.kinds(true); err != nil {
			return r, err
		}
		if p.is("*") {
			if err := p.hops(&r); err != nil {
				return r, err
			}
		}
		if r.Props, err = p.props(); err != nil {
			return r, err
		}
		if err := p.expect("]"); err != nil {
			return r, err
		}
	}
	if err := p.expect("-"); err != nil {
		return r, err
	}
	out := p.accept(">")
	switch {
	case in && out:
		return r, errorAt(r.Pos, ErrSyntax, "", "a relationship points one way, or both ways without arrows")
	case in:
		r.Dir = In
	case out:
		r.Dir = Out
	}
	return r, nil
}

// hops reads "*n", "*m..n" or "*..n". A bound is required, and at most MaxHops.
func (p *parser) hops(r *RelPattern) error {
	star := p.move()
	r.VarLength = true
	num := func() (int, bool, error) {
		t := p.tok()
		if t.kind != tInt {
			return 0, false, nil
		}
		p.i++
		n, err := strconv.Atoi(t.text)
		if err != nil || n > MaxHops {
			return 0, false, errorAt(t.pos, ErrTooLarge, "", "a path is at most %d hops", MaxHops)
		}
		return n, true, nil
	}
	lo, hasLo, err := num()
	if err != nil {
		return err
	}
	if !p.accept("..") {
		if !hasLo {
			return p.unsupported(star, "unbounded path", "a variable-length relationship needs an upper bound, at most %d: write *1..%d", MaxHops, MaxHops)
		}
		r.MinHops, r.MaxHops = lo, lo
		return nil
	}
	hi, hasHi, err := num()
	if err != nil {
		return err
	}
	if !hasHi {
		return p.unsupported(star, "unbounded path", "a variable-length relationship needs an upper bound, at most %d: write *1..%d", MaxHops, MaxHops)
	}
	if !hasLo {
		lo = 1
	}
	if lo > hi {
		return errorAt(star.pos, ErrSyntax, "", "the lower bound %d is above the upper bound %d", lo, hi)
	}
	r.MinHops, r.MaxHops = lo, hi
	return nil
}

func (p *parser) expr() (Expr, error) {
	done, err := p.nest()
	if err != nil {
		return nil, err
	}
	defer done()
	return p.or()
}

func (p *parser) or() (Expr, error) {
	l, err := p.and()
	for err == nil && (p.is("OR") || p.is("XOR")) {
		t := p.move()
		if strings.EqualFold(t.text, "XOR") {
			return nil, p.unsupported(t, "XOR", "XOR is not in Atlas Graph Query; write (a OR b) AND NOT (a AND b)")
		}
		var r Expr
		if r, err = p.and(); err == nil {
			l = &Binary{At: t.pos, Op: "OR", L: l, R: r}
		}
	}
	return l, err
}

func (p *parser) and() (Expr, error) {
	l, err := p.not()
	for err == nil && p.is("AND") {
		t := p.move()
		var r Expr
		if r, err = p.not(); err == nil {
			l = &Binary{At: t.pos, Op: "AND", L: l, R: r}
		}
	}
	return l, err
}

func (p *parser) not() (Expr, error) {
	if !p.is("NOT") {
		return p.comparison()
	}
	t := p.move()
	done, err := p.nest()
	if err != nil {
		return nil, err
	}
	defer done()
	x, err := p.not()
	if err != nil {
		return nil, err
	}
	return &Unary{At: t.pos, Op: "NOT", X: x}, nil
}

var comparisons = []string{"=", "<>", "<=", ">=", "<", ">"}

func (p *parser) comparison() (Expr, error) {
	l, err := p.predicate()
	if err != nil {
		return nil, err
	}
	for _, op := range comparisons {
		if p.is(op) {
			t := p.move()
			r, err := p.predicate()
			if err != nil {
				return nil, err
			}
			for _, again := range comparisons {
				if p.is(again) {
					return nil, p.unsupported(p.tok(), "chained comparison", "write a < b AND b < c instead of a < b < c")
				}
			}
			return &Binary{At: t.pos, Op: op, L: l, R: r}, nil
		}
	}
	return l, nil
}

func (p *parser) predicate() (Expr, error) {
	l, err := p.unary()
	if err != nil {
		return nil, err
	}
	t := p.tok()
	var op string
	switch {
	case p.accept("IN"):
		op = "IN"
	case p.is("STARTS") || p.is("ENDS"):
		op = strings.ToUpper(p.move().text) + " WITH"
		if err := p.expect("WITH"); err != nil {
			return nil, err
		}
	case p.accept("CONTAINS"):
		op = "CONTAINS"
	case p.accept("IS"):
		not := p.accept("NOT")
		if err := p.expect("NULL"); err != nil {
			return nil, err
		}
		return &IsNull{At: t.pos, X: l, Not: not}, nil
	default:
		if p.tok().kind == tPunct && strings.Contains("+*/%^", p.tok().text) || p.is("-") {
			return nil, p.unsupported(p.tok(), "arithmetic", "arithmetic is not in Atlas Graph Query")
		}
		if p.is("[") {
			return nil, p.unsupported(p.tok(), "list indexing", "indexing and slicing lists is not in Atlas Graph Query")
		}
		return l, nil
	}
	r, err := p.unary()
	if err != nil {
		return nil, err
	}
	return &Binary{At: t.pos, Op: op, L: l, R: r}, nil
}

func (p *parser) unary() (Expr, error) {
	if p.is("-") {
		t := p.move()
		x, err := p.postfix()
		if err != nil {
			return nil, err
		}
		if lit, ok := x.(*Literal); ok {
			switch v := lit.Value.(type) {
			case int64:
				return &Literal{At: t.pos, Value: -v}, nil
			case float64:
				return &Literal{At: t.pos, Value: -v}, nil
			}
		}
		return &Unary{At: t.pos, Op: "-", X: x}, nil
	}
	if p.is("+") {
		return nil, p.unsupported(p.tok(), "arithmetic", "arithmetic is not in Atlas Graph Query")
	}
	return p.postfix()
}

func (p *parser) postfix() (Expr, error) {
	x, err := p.atom()
	for err == nil && p.is(".") {
		t := p.move()
		var key string
		if key, err = p.name("a property name after ."); err == nil {
			if p.is("(") {
				return nil, p.unsupported(t, "namespaced function", "functions with a namespace and procedures are not in Atlas Graph Query")
			}
			x = &Property{At: t.pos, Of: x, Key: key}
		}
	}
	return x, err
}

func (p *parser) atom() (Expr, error) {
	t := p.tok()
	switch t.kind {
	case tInt:
		p.i++
		v, err := strconv.ParseInt(t.text, 10, 64)
		if err != nil {
			return nil, errorAt(t.pos, ErrSyntax, "", "the number %s is too large", t.text)
		}
		return &Literal{At: t.pos, Value: v}, nil
	case tFloat:
		p.i++
		v, err := strconv.ParseFloat(t.text, 64)
		if err != nil {
			return nil, errorAt(t.pos, ErrSyntax, "", "the number %s is out of range", t.text)
		}
		return &Literal{At: t.pos, Value: v}, nil
	case tString:
		p.i++
		return &Literal{At: t.pos, Value: t.text}, nil
	case tParam:
		p.i++
		return &Param{At: t.pos, Name: t.text}, nil
	case tPunct:
		switch t.text {
		case "[":
			return p.list()
		case "(":
			return p.paren()
		case "{":
			return nil, p.unsupported(t, "map literal", "map literals are not in Atlas Graph Query")
		}
		return nil, p.unexpected("expected an expression")
	case tIdent:
		if t.quoted {
			p.i++
			return &Var{At: t.pos, Name: t.text}, nil
		}
		return p.word(t)
	}
	return nil, p.unexpected("expected an expression")
}

// word is an atom that starts with an unquoted identifier: a literal word,
// EXISTS, a function call or a variable.
func (p *parser) word(t token) (Expr, error) {
	up := strings.ToUpper(t.text)
	switch up {
	case "TRUE", "FALSE":
		p.i++
		return &Literal{At: t.pos, Value: up == "TRUE"}, nil
	case "NULL":
		p.i++
		return &Literal{At: t.pos, Value: nil}, nil
	case "CASE":
		return nil, p.unsupported(t, "CASE", "CASE is not in Atlas Graph Query")
	case "EXISTS":
		if p.isAt(1, "{") {
			return p.exists()
		}
		return nil, p.unsupported(t, "exists()", "write EXISTS { MATCH … } instead of exists(…)")
	case "SHORTESTPATH", "ALLSHORTESTPATHS":
		return nil, p.unsupported(t, t.text, "%s is not in Atlas Graph Query yet", t.text)
	}
	if !p.isAt(1, "(") {
		if keywords[up] {
			return nil, p.unexpected("expected an expression")
		}
		p.i++
		return &Var{At: t.pos, Name: t.text}, nil
	}
	fn := strings.ToLower(t.text)
	if !functions[fn] {
		return nil, p.unsupported(t, t.text+"()", "the function %s is not in Atlas Graph Query", t.text)
	}
	p.i += 2
	c := &Call{At: t.pos, Name: fn, Distinct: p.accept("DISTINCT")}
	if p.accept("*") {
		if fn != "count" {
			return nil, errorAt(t.pos, ErrSyntax, "", "only count takes *")
		}
		c.Star = true
		return c, p.expect(")")
	}
	if p.accept(")") {
		return c, nil
	}
	for {
		a, err := p.expr()
		if err != nil {
			return nil, err
		}
		c.Args = append(c.Args, a)
		if !p.accept(",") {
			return c, p.expect(")")
		}
	}
}

func (p *parser) list() (Expr, error) {
	t := p.move()
	if p.tok().kind == tIdent && p.isAt(1, "IN") {
		return nil, p.unsupported(t, "list comprehension", "list comprehensions are not in Atlas Graph Query")
	}
	l := &List{At: t.pos}
	if p.accept("]") {
		return l, nil
	}
	for {
		x, err := p.expr()
		if err != nil {
			return nil, err
		}
		l.Items = append(l.Items, x)
		if !p.accept(",") {
			return l, p.expect("]")
		}
	}
}

// paren is "(" expr ")", or a pattern written as a predicate, which is refused in
// favour of EXISTS.
func (p *parser) paren() (Expr, error) {
	t := p.tok()
	if p.looksLikePattern() {
		return nil, p.unsupported(t, "pattern predicate", "write a pattern as EXISTS { MATCH (…)-[…]-(…) }")
	}
	p.i++
	x, err := p.expr()
	if err != nil {
		return nil, err
	}
	return x, p.expect(")")
}

// looksLikePattern reports whether "(" starts a node pattern: "()", "(:k", "(v:",
// "(v {", or "(v)" followed by a relationship.
func (p *parser) looksLikePattern() bool {
	switch {
	case p.isAt(1, ")") || p.isAt(1, ":"):
		return true
	case p.ahead(1).kind != tIdent:
		return false
	case p.isAt(2, ":") || p.isAt(2, "{"):
		return true
	case p.isAt(2, ")"):
		return (p.isAt(3, "-") && (p.isAt(4, "-") || p.isAt(4, "["))) || (p.isAt(3, "<") && p.isAt(4, "-"))
	}
	return false
}

func (p *parser) exists() (Expr, error) {
	t := p.move()
	p.move() // {; nesting is counted by the expressions inside
	e := &Exists{At: t.pos}
	p.accept("MATCH")
	var err error
	if e.Patterns, err = p.patterns(); err != nil {
		return nil, err
	}
	if e.Where, err = p.where(); err != nil {
		return nil, err
	}
	return e, p.expect("}")
}
