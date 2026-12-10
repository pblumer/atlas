package cypher

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/query"
)

// Every clause of the subset parses, and its canonical form is golden. The
// canonical form parses again to itself, so it is a faithful picture of the tree.
func TestTheSubsetParses(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// The questions of ake11-query-language.md §1.
		{"MATCH (a:application)-[:contains]->(:process)-[:uses]->(w:worker)\nWITH w, count(DISTINCT a) AS apps WHERE apps > 3\nRETURN w, apps ORDER BY apps DESC",
			"MATCH (a:application)-[:contains]->(:process)-[:uses]->(w:worker) WITH w, count(DISTINCT a) AS apps WHERE (apps > 3) RETURN w, apps ORDER BY apps DESC"},
		{"MATCH (c:capability) WHERE NOT EXISTS { ()-[:realizes]->(c) } RETURN c",
			"MATCH (c:capability) WHERE (NOT EXISTS { MATCH ()-[:realizes]->(c) }) RETURN c"},
		{"MATCH (pol:policy)-[g:governs]->(p:process)-[:uses]->(w:worker) WHERE g.verification = 'verified' AND w.severity = 'critical' RETURN pol, p, w",
			"MATCH (pol:policy)-[g:governs]->(p:process)-[:uses]->(w:worker) WHERE ((g.verification = 'verified') AND (w.severity = 'critical')) RETURN pol, p, w"},
		{"MATCH p = (a:process)-[:calls*1..16]->(b) WHERE length(p) > 5 RETURN p, nodes(p), relationships(p) LIMIT 10",
			"MATCH p = (a:process)-[:calls*1..16]->(b) WHERE (length(p) > 5) RETURN p, nodes(p), relationships(p) LIMIT 10"},
		// Clauses and projections.
		{"match (n) return n;", "MATCH (n) RETURN n"},
		{"OPTIONAL MATCH (n)<-[r]-(m) RETURN *", "OPTIONAL MATCH (n)<-[r]-(m) RETURN *"},
		{"MATCH (a), (b) MATCH (c) RETURN DISTINCT a.name AS `the name` ORDER BY a.name ASC, b DESCENDING SKIP 5 LIMIT $n",
			"MATCH (a), (b) MATCH (c) RETURN DISTINCT a.name AS `the name` ORDER BY a.name, b DESC SKIP 5 LIMIT $n"},
		{"MATCH (n) WITH DISTINCT n ORDER BY n.name ASCENDING LIMIT 3 RETURN n", "MATCH (n) WITH DISTINCT n ORDER BY n.name LIMIT 3 RETURN n"},
		{"MATCH (n) WITH * RETURN n", "MATCH (n) WITH * RETURN n"},
		// Patterns.
		{"MATCH (n:process|worker {name: 'x', state: $s})-->(m) RETURN m", "MATCH (n:process|worker {name: 'x', state: $s})-[]->(m) RETURN m"},
		{"MATCH (n)<--(m)--(o) RETURN o", "MATCH (n)<-[]-(m)-[]-(o) RETURN o"},
		{"MATCH (n)-[r:calls|:uses *3 {verification: 'verified'}]-(m) RETURN r", "MATCH (n)-[r:calls|uses*3..3 {verification: 'verified'}]-(m) RETURN r"},
		{"MATCH (n)-[*..4]->(m) RETURN m", "MATCH (n)-[*1..4]->(m) RETURN m"},
		{"MATCH (n {}) RETURN n", "MATCH (n) RETURN n"},
		{"MATCH (`odd name`:`has space`) RETURN `odd name`", "MATCH (`odd name`:`has space`) RETURN `odd name`"},
		{"MATCH (`match`:contains {contains: 1}) RETURN `match`.contains AS contains", "MATCH (`match`:contains {contains: 1}) RETURN `match`.contains AS contains"},
		// Expressions.
		{"MATCH (n) WHERE n.a IN ['x', \"y\"] OR n.b STARTS WITH 'p' OR n.c ENDS WITH 'q' OR n.d CONTAINS 'r' RETURN n",
			"MATCH (n) WHERE ((((n.a IN ['x', 'y']) OR (n.b STARTS WITH 'p')) OR (n.c ENDS WITH 'q')) OR (n.d CONTAINS 'r')) RETURN n"},
		{"MATCH (n) WHERE n.a IS NULL AND n.b IS NOT NULL AND NOT NOT n.c RETURN n",
			"MATCH (n) WHERE (((n.a IS NULL) AND (n.b IS NOT NULL)) AND (NOT (NOT n.c))) RETURN n"},
		{"MATCH (n) WHERE n.a <> 1 AND n.b <= 2.5 AND n.c >= -3 AND n.d < -1.5e2 AND n.e = true AND n.f = FALSE AND n.g = null RETURN n",
			"MATCH (n) WHERE (((((((n.a <> 1) AND (n.b <= 2.5)) AND (n.c >= -3)) AND (n.d < -150.0)) AND (n.e = TRUE)) AND (n.f = FALSE)) AND (n.g = NULL)) RETURN n"},
		{"MATCH (n) WHERE (n.a = 1 OR n.b = 2) AND -n.c = 1 RETURN [], [n.a], count(*), collect(n), min(n.x), max(n.x), sum(n.x), avg(n.x), COUNT(n)",
			"MATCH (n) WHERE (((n.a = 1) OR (n.b = 2)) AND ((-n.c) = 1)) RETURN [], [n.a], count(*), collect(n), min(n.x), max(n.x), sum(n.x), avg(n.x), count(n)"},
		{"MATCH (n) WHERE EXISTS { MATCH (n)-[:uses]->(w) WHERE w.state = 'x' } RETURN count()",
			"MATCH (n) WHERE EXISTS { MATCH (n)-[:uses]->(w) WHERE (w.state = 'x') } RETURN count()"},
		{"MATCH (n) WHERE n.s = 'it\\'s\\n\\t\\r\\\\ \\u00e9 \"q\"' RETURN n", `MATCH (n) WHERE (n.s = 'it\'s\n\t\r\\ é "q"') RETURN n`},
		{"// a comment\nMATCH /* inline */ (n) RETURN n // trailing", "MATCH (n) RETURN n"},
		{"MATCH (n) RETURN 2.0, 1e3, 0.5", "MATCH (n) RETURN 2.0, 1000.0, 0.5"},
		{"MATCH (n) WHERE (n) = n RETURN n", "MATCH (n) WHERE (n = n) RETURN n"},
		{"MATCH (n) WHERE (n.a) RETURN (n)", "MATCH (n) WHERE n.a RETURN n"},
		{"MATCH (n) RETURN $1", "MATCH (n) RETURN $1"},
		{"MATCH (n) RETURN 1e-3, 1E+2, 1e300", "MATCH (n) RETURN 0.001, 100.0, 1e+300"},
		{"MATCH (n) RETURN max(n.a, n.b)", "MATCH (n) RETURN max(n.a, n.b)"},
		{"MATCH (n) WHERE (n) RETURN n", "MATCH (n) WHERE n RETURN n"},
	} {
		q, err := Parse(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if got := q.String(); got != c.want {
			t.Errorf("%q\n got %s\nwant %s", c.in, got, c.want)
			continue
		}
		again, err := Parse(c.want)
		if err != nil || again.String() != c.want {
			t.Errorf("the canonical form %q does not parse to itself: %v", c.want, err)
		}
	}
}

// The tree carries what the executor needs: positions, directions, hops, kinds.
func TestTheTreeCarriesPositionsAndPatterns(t *testing.T) {
	q, err := Parse("MATCH p = (a:process)<-[r:calls*2..5]-(b)\n  WHERE a.x = 1\nRETURN b")
	if err != nil {
		t.Fatal(err)
	}
	m := q.Clauses[0].(*Match)
	pt := m.Patterns[0]
	r := pt.Rels[0]
	if pt.Var != "p" || pt.Nodes[0].Kinds[0] != "process" || r.Dir != In || !r.VarLength || r.MinHops != 2 || r.MaxHops != 5 || r.Var != "r" {
		t.Fatalf("pattern %+v", pt)
	}
	if m.Where.Position() != (Pos{2, 13}) || q.Clauses[1].(*Return).Pos != (Pos{3, 1}) || pt.Nodes[1].Pos != (Pos{1, 39}) {
		t.Fatalf("positions %v %v %v", m.Where.Position(), q.Clauses[1].(*Return).Pos, pt.Nodes[1].Pos)
	}
	one, _ := Parse("MATCH (a)-[]->(b) RETURN b")
	if r := one.Clauses[0].(*Match).Patterns[0].Rels[0]; r.VarLength || r.MinHops != 1 || r.MaxHops != 1 || r.Dir != Out {
		t.Fatalf("a single hop %+v", r)
	}
	for _, c := range []Clause{&Match{}, &With{}, &Return{}} {
		c.clause()
	}
	for _, e := range []Expr{&Literal{}, &List{}, &Param{}, &Var{}, &Property{}, &Binary{}, &Unary{}, &IsNull{}, &Call{}, &Exists{}} {
		e.expr()
		if e.Position() != (Pos{}) {
			t.Fatalf("%T position", e)
		}
	}
	if (&parser{toks: []token{{kind: tEOF}}}).ahead(3).kind != tEOF {
		t.Fatal("looking past the end is not the end")
	}
	if (Pos{3, 4}).String() != "line 3, column 4" {
		t.Fatal(Pos{3, 4}.String())
	}
}

// Everything outside the subset is refused by name, at its place; writes are
// refused before anything else is said about the query.
func TestWhatIsNotInTheSubsetIsRefusedByName(t *testing.T) {
	for _, c := range []struct{ in, feature, at string }{
		{"CREATE (n) RETURN n", "CREATE", "line 1, column 1"},
		{"MATCH (n) SET n.x = 1 RETURN n", "SET", "column 11"},
		{"MATCH (n) DETACH DELETE n", "DETACH DELETE", "column 11"},
		{"MATCH (n) RETURN n UNION MATCH (m) RETURN m", "UNION", "column 20"},
		{"MATCH (n) MERGE (n)", "MERGE", ""},
		{"MATCH (n) REMOVE n.x", "REMOVE", ""},
		{"MATCH (n) FOREACH (x IN [] | x)", "FOREACH", ""},
		{"MATCH (n) DELETE n", "DELETE", ""},
		{"MATCH ((x WHERE", "", ""}, // syntax, not a feature
		{"CALL db.labels()", "CALL", ""},
		{"LOAD CSV FROM 'x' AS r RETURN r", "LOAD CSV", ""},
		{"UNWIND [1] AS x RETURN x", "UNWIND", ""},
		{"USE g MATCH (n) RETURN n", "USE", ""},
		{"MATCH p = shortestPath((a)-[*]-(b)) RETURN p", "shortestPath", ""},
		{"MATCH (n) RETURN allShortestPaths(n)", "allShortestPaths", ""},
		{"MATCH (n:a:b) RETURN n", "several labels", "column 11"},
		{"MATCH (n $props) RETURN n", "parameter map", ""},
		{"MATCH (a)-[*]->(b) RETURN a", "unbounded path", "column 12"},
		{"MATCH (a)-[*2..]->(b) RETURN a", "unbounded path", ""},
		{"MATCH (a)-[*x]->(b) RETURN a", "unbounded path", ""},
		{"MATCH (n) WHERE n.a XOR n.b RETURN n", "XOR", ""},
		{"MATCH (n) WHERE n.a < n.b < n.c RETURN n", "chained comparison", ""},
		{"MATCH (n) RETURN n.a + 1", "arithmetic", ""},
		{"MATCH (n) RETURN n.a - 1", "arithmetic", ""},
		{"MATCH (n) RETURN +1", "arithmetic", ""},
		{"MATCH (n) RETURN n.list[0]", "list indexing", ""},
		{"MATCH (n) RETURN apoc.text.join(n)", "namespaced function", ""},
		{"MATCH (n) RETURN {a: 1}", "map literal", ""},
		{"MATCH (n) RETURN CASE WHEN n THEN 1 END", "CASE", ""},
		{"MATCH (n) WHERE exists(n.x) RETURN n", "exists()", ""},
		{"MATCH (n) RETURN toUpper(n.name)", "toUpper()", ""},
		{"MATCH (n) RETURN [x IN n.l | x]", "list comprehension", ""},
		{"MATCH (n) WHERE (n)-->() RETURN n", "pattern predicate", "column 17"},
		{"MATCH (n) WHERE (n)<-[:x]-() RETURN n", "pattern predicate", ""},
		{"MATCH (n) WHERE (n)-[:x]-() RETURN n", "pattern predicate", ""},
		{"MATCH (n) WHERE ()-->(n) RETURN n", "pattern predicate", ""},
		{"MATCH (n) WHERE (:k)-->(n) RETURN n", "pattern predicate", ""},
		{"MATCH (n) WHERE (m:k) RETURN n", "pattern predicate", ""},
		{"MATCH (n) WHERE (m {a: 1}) RETURN n", "pattern predicate", ""},
	} {
		_, err := Parse(c.in)
		var e *Error
		if !errors.As(err, &e) {
			t.Errorf("%q: %v, want a refusal", c.in, err)
			continue
		}
		if c.feature == "" {
			if !errors.Is(err, ErrSyntax) {
				t.Errorf("%q: %v, want a syntax error", c.in, err)
			}
			continue
		}
		if !errors.Is(err, ErrUnsupported) || e.Feature != c.feature || !strings.Contains(err.Error(), c.at) {
			t.Errorf("%q: %v (feature %q), want %q at %q", c.in, err, e.Feature, c.feature, c.at)
		}
	}
}

// Malformed text is a syntax error that says where and what was expected.
func TestMalformedTextIsASyntaxErrorWithItsPlace(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", "expected MATCH, but the query ends"},
		{"RETURN", "expected an expression, but the query ends"},
		{"MATCH (n)", "expected MATCH, OPTIONAL MATCH, WITH or RETURN, but the query ends"},
		{"MATCH (n) RETURN n MATCH (m)", "RETURN ends the query"},
		{"MATCH (n) RETURN n; x", "RETURN ends the query"},
		{"OPTIONAL (n)", `expected MATCH, not "("`},
		{"MATCH n RETURN n", `expected (, not "n"`},
		{"MATCH (n RETURN n", `expected ), not "RETURN"`},
		{"MATCH (n:) RETURN n", "expected a kind after :"},
		{"MATCH (n {a 1}) RETURN n", "expected :"},
		{"MATCH (n {1: 1}) RETURN n", "expected a property name"},
		{"MATCH (n {a: 1 RETURN n", "expected }"},
		{"MATCH (n {a: }) RETURN n", "expected an expression"},
		{"MATCH (n)-[r RETURN n", "expected ]"},
		{"MATCH (n)-[r:]->(m) RETURN n", "expected a kind"},
		{"MATCH (n)-[r {a: }]->(m) RETURN n", "expected an expression"},
		{"MATCH (n)<-[r]->(m) RETURN n", "points one way"},
		{"MATCH (n)-[r]>(m) RETURN n", "expected -"},
		{"MATCH (n)<[r]-(m) RETURN n", "expected -"},
		{"MATCH (n)-[*5..2]->(m) RETURN n", "lower bound 5 is above the upper bound 2"},
		{"MATCH (n)-->(m RETURN n", "expected )"},
		{"MATCH (n)--> RETURN n", "expected ("},
		{"MATCH (n), RETURN n", "expected ("},
		{"MATCH p = RETURN p", "expected ("},
		{"MATCH (n) WHERE RETURN n", "expected an expression"},
		{"MATCH (n) WHERE n.a = RETURN n", "expected an expression"},
		{"MATCH (n) WHERE n.a IN RETURN n", "expected an expression"},
		{"MATCH (n) WHERE n.a STARTS n RETURN n", "expected WITH"},
		{"MATCH (n) WHERE n.a IS 1 RETURN n", "expected NULL"},
		{"MATCH (n) WHERE NOT RETURN n", "expected an expression"},
		{"MATCH (n) WHERE n.a OR RETURN n", "expected an expression"},
		{"MATCH (n) WHERE n.a AND RETURN n", "expected an expression"},
		{"MATCH (n) WHERE n. = 1 RETURN n", "expected a property name after ."},
		{"MATCH (n) WHERE - RETURN n", "expected an expression"},
		{"MATCH (n) WHERE (n.a RETURN n", "expected )"},
		{"MATCH (n) WHERE (1 RETURN n", "expected )"},
		{"MATCH (n) RETURN [1, 2", "expected ]"},
		{"MATCH (n) RETURN [1,", "expected an expression"},
		{"MATCH (n) RETURN count(n", "expected )"},
		{"MATCH (n) RETURN count(", "expected an expression"},
		{"MATCH (n) RETURN collect(*)", "only count takes *"},
		{"MATCH (n) RETURN count(* ", "expected )"},
		{"MATCH (n) WHERE EXISTS { (n) RETURN n", "expected }"},
		{"MATCH (n) WHERE EXISTS { (n) WHERE } RETURN n", "expected an expression"},
		{"MATCH (n) WHERE EXISTS { RETURN n }", "expected ("},
		{"MATCH (n) RETURN n AS", "expected a name after AS"},
		{"MATCH (n) RETURN n ORDER n", "expected BY"},
		{"MATCH (n) RETURN n ORDER BY", "expected an expression"},
		{"MATCH (n) RETURN n SKIP", "expected an expression"},
		{"MATCH (n) RETURN n LIMIT", "expected an expression"},
		{"MATCH (n) RETURN n,", "expected an expression"},
		{"MATCH (n) WITH n, RETURN n", "expected an expression"},
		{"MATCH (n) WITH n WHERE RETURN n", "expected an expression"},
		{"MATCH (n) RETURN 99999999999999999999", "too large"},
		{"MATCH (n) RETURN 1e999", "out of range"},
		{"MATCH (n) RETURN )", `expected an expression, not ")"`},
		{"MATCH (n) RETURN 'a' 'b'", "RETURN ends the query; expected its end, not a string"},
		{"MATCH (n) RETURN n $p", "not $p"},
		{"MATCH (n) RETURN 2e", `not "e"`},
		{"MATCH (n) RETURN WHERE", "expected an expression"},
		{"MATCH (n) RETURN 'unterminated", "the string is not closed"},
		{"MATCH (n) RETURN 'bad \\q'", "unknown escape"},
		{"MATCH (n) RETURN 'bad \\u12'", "four hexadecimal digits"},
		{"MATCH (n) RETURN 'bad \\uZZZZ'", "four hexadecimal digits"},
		{"MATCH (n) RETURN 'end \\", "unknown escape"},
		{"MATCH (`n) RETURN n", "quoted name is not closed"},
		{"MATCH (``) RETURN 1", "quoted name is empty"},
		{"MATCH (n) RETURN $", "a parameter needs a name"},
		{"MATCH (n) RETURN n /* open", "comment is not closed"},
		{"MATCH (n) RETURN n ~ 1", `unexpected character '~'`},
		{"MATCH (n) RETURN \xff", "not valid UTF-8"},
	} {
		_, err := Parse(c.in)
		if !errors.Is(err, ErrSyntax) || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "line ") {
			t.Errorf("%q: %v, want a syntax error containing %q", c.in, err, c.want)
		}
	}
}

// The bounds on the text hold: size, tokens and nesting are refused as too large,
// never exhausting the parser.
func TestTheBoundsOnTheTextHold(t *testing.T) {
	for name, in := range map[string]string{
		"bytes":               "MATCH (n) RETURN '" + strings.Repeat("x", MaxQueryBytes) + "'",
		"tokens":              "MATCH (n) RETURN " + strings.Repeat("1, ", MaxTokens/2) + "1",
		"hops":                "MATCH (n)-[*17]->(m) RETURN n",
		"hops overflowing":    "MATCH (n)-[*1..99999999999999999999]->(m) RETURN n",
		"nesting parentheses": "MATCH (n) RETURN " + strings.Repeat("(", MaxDepth+1) + "1" + strings.Repeat(")", MaxDepth+1),
		"nesting NOT":         "MATCH (n) WHERE " + strings.Repeat("NOT ", MaxDepth+1) + "n RETURN n",
		"nesting EXISTS":      "MATCH (n) WHERE " + strings.Repeat("EXISTS { (n) WHERE ", MaxDepth) + "n" + strings.Repeat(" }", MaxDepth) + " RETURN n",
	} {
		if _, err := Parse(in); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v, want too large", name, err)
		}
	}
	deep := "MATCH (n) RETURN " + strings.Repeat("(", MaxDepth-2) + "1" + strings.Repeat(")", MaxDepth-2)
	if _, err := Parse(deep); err != nil {
		t.Fatalf("nesting within the bound: %v", err)
	}
}

// The canonical form's quoting reads back as written: names that are keywords or
// not plain words are quoted, strings escape what they must.
func TestTheCanonicalFormQuotesWhatItMust(t *testing.T) {
	for in, want := range map[string]string{"n": "n", "match": "`match`", "has space": "`has space`", "1x": "`1x`", "": ""} {
		if got := name(in); got != want {
			t.Errorf("name(%q) = %q, want %q", in, got, want)
		}
	}
	if got := label("contains"); got != "contains" {
		t.Errorf("label(contains) = %q", got)
	}
	if got := quote("a'b\\c\n\r\td"); got != `'a\'b\\c\n\r\td'` {
		t.Errorf("quote = %s", got)
	}
}

// FuzzParse: no input panics or runs unbounded, every error is an *Error with a
// kind, and whatever parses prints a canonical form that parses to itself.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"MATCH (a:application)-[:contains]->(:process) WITH a, count(*) AS n WHERE n > 3 RETURN a ORDER BY n DESC LIMIT 5",
		"MATCH (c:capability) WHERE NOT EXISTS { ()-[:realizes]->(c) } RETURN c",
		"MATCH p = (a)-[:calls*1..16]->(b) RETURN p, length(p)",
		"OPTIONAL MATCH (n {name: 'x\\'y'})<-[r:a|b *2]-(m) RETURN DISTINCT n.name AS `n m`, $p SKIP 1",
		"MATCH (n) WHERE n.a IN [1, -2.5e3, null, true] AND n.b IS NOT NULL RETURN *",
		"CREATE (n)", "MATCH (n) RETURN n + 1", "MATCH (n)-[*]->() RETURN n", "/* c */ MATCH (`x`) RETURN `x` // e",
	} {
		f.Add(s)
	}
	pin := demo(f)
	small := query.New(hide{}, query.Limits{VisitCap: 500, ScanCap: 50, RowCap: 5_000, ResultCap: 50, Deadline: time.Second}, time.Now).
		WithObserver(func(context.Context, []string, []query.Via) (query.Observed, error) { return query.Observed{}, nil })
	f.Fuzz(func(t *testing.T, in string) {
		q, err := Parse(in)
		if err != nil {
			var e *Error
			if !errors.As(err, &e) || e.Kind == nil || e.Pos.Line < 1 || e.Pos.Column < 1 {
				t.Fatalf("%q: an error without a kind or place: %#v", in, err)
			}
			return
		}
		canon := q.String()
		again, err := Parse(canon)
		if err != nil {
			t.Fatalf("%q: the canonical form %q does not parse: %v", in, canon, err)
		}
		if again.String() != canon {
			t.Fatalf("%q: the canonical form is not stable:\n%s\n%s", in, canon, again.String())
		}
		// What parses also compiles, or is refused with a kind and a place; and what
		// compiles is a valid plan that runs, or is refused at a bound.
		plan, err := Compile(q, Options{Params: map[string]any{"p": "x"}, Observed: true})
		if err != nil {
			var e *Error
			if !errors.As(err, &e) || e.Kind == nil || e.Pos.Line < 1 {
				t.Fatalf("%q: a compile error without a kind or place: %#v", in, err)
			}
			return
		}
		if _, err := small.Match(context.Background(), pin, &httpapi.Principal{UserID: "u"}, plan); err != nil && !errors.Is(err, query.ErrTooLarge) {
			t.Fatalf("%q: the compiled plan does not run: %v", in, err)
		}
	})
}
