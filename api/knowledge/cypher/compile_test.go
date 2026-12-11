package cypher

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/knowledge/query"
	"github.com/pblumer/atlas/api/objectauth"
)

func compile(t *testing.T, text string, params map[string]any) (query.PatternQuery, error) {
	t.Helper()
	q, err := Parse(text)
	if err != nil {
		t.Fatalf("Parse(%q): %v", text, err)
	}
	return Compile(q, Options{Params: params})
}

// TestCompileMakesThePlan pins down one plan: slots in order of appearance, node
// property maps as conjuncts after the WHERE's, the WHERE split at its ANDs,
// parameters as values, and columns named by their text or alias.
func TestCompileMakesThePlan(t *testing.T) {
	got, err := compile(t, `MATCH p = (a:process {id: $id})-[r:calls*1..3]->(b), (b)<-[u:uses {provenance: 'owner'}]-(c)
		WHERE a.name STARTS WITH 'A' AND NOT b.kind IN $kinds AND -1 < 0
		RETURN a, r, b.name AS name, length(p), nodes(p), relationships(p), c.id IS NULL`,
		map[string]any{"id": "process:orders/Approve", "kinds": []any{"worker", 2, 1.5, nil, true}})
	if err != nil {
		t.Fatal(err)
	}
	want := query.PatternQuery{
		Slots: []query.Slot{{Name: "p", Type: query.SlotPath}, {Name: "a", Type: query.SlotNode}, {Name: "r", Type: query.SlotHops},
			{Name: "b", Type: query.SlotNode}, {Name: "u", Type: query.SlotRel}, {Name: "c", Type: query.SlotNode},
			{Name: "a", Type: query.SlotNode}, {Name: "r", Type: query.SlotHops}, {Name: "name", Type: query.SlotValue},
			{Name: "length(p)", Type: query.SlotValue}, {Name: "nodes(p)", Type: query.SlotValue},
			{Name: "relationships(p)", Type: query.SlotValue}, {Name: "c.id IS NULL", Type: query.SlotValue}},
		Clauses: []query.PatternClause{{
			Chains: []query.Chain{
				{Path: 0, Nodes: []query.NodeStep{{Slot: 1, Kinds: []string{"process"}}, {Slot: 3}},
					Rels: []query.RelStep{{Slot: 2, Kinds: []string{"calls"}, Dir: graphmodel.Out, Hops: true, Min: 1, Max: 3}}},
				{Path: -1, Nodes: []query.NodeStep{{Slot: 3}, {Slot: 5}},
					Rels: []query.RelStep{{Slot: 4, Kinds: []string{"uses"}, Dir: graphmodel.In, Min: 1, Max: 1,
						Props: []query.PropEq{{Key: "provenance", Value: query.Const{Value: "owner"}}}}}},
			},
			Where: []query.Expr{
				query.Op{Op: "=", L: query.PropOf{Slot: 1, Key: "id"}, R: query.Const{Value: "process:orders/Approve"}},
				query.Op{Op: "STARTS WITH", L: query.PropOf{Slot: 1, Key: "name"}, R: query.Const{Value: "A"}},
				query.Not{X: query.Op{Op: "IN", L: query.PropOf{Slot: 3, Key: "kind"}, R: query.Const{Value: []any{"worker", int64(2), 1.5, nil, true}}}},
				query.Op{Op: "<", L: query.Const{Value: int64(-1)}, R: query.Const{Value: int64(0)}},
			},
		}},
		Return: query.ProjectionStep{Columns: []query.Column{
			{Name: "a", Slot: 6, Expr: query.SlotRef{Slot: 1}},
			{Name: "r", Slot: 7, Expr: query.SlotRef{Slot: 2}},
			{Name: "name", Slot: 8, Expr: query.PropOf{Slot: 3, Key: "name"}},
			{Name: "length(p)", Slot: 9, Expr: query.Fn{Name: "length", Slot: 0}},
			{Name: "nodes(p)", Slot: 10, Expr: query.Fn{Name: "nodes", Slot: 0}},
			{Name: "relationships(p)", Slot: 11, Expr: query.Fn{Name: "relationships", Slot: 0}},
			{Name: "c.id IS NULL", Slot: 12, Expr: query.Null{X: query.PropOf{Slot: 5, Key: "id"}}},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("plan\n got %#v\nwant %#v", got, want)
	}

	star, err := compile(t, "MATCH (a)-[]-()-->(a) RETURN *", nil)
	if err != nil || len(star.Slots) != 5 || len(star.Return.Columns) != 1 || star.Return.Columns[0].Name != "a" {
		t.Fatalf("RETURN * returns the named variables only: %+v %v", star.Return, err)
	}
	if star.Clauses[0].Chains[0].Rels[0].Dir != graphmodel.Both {
		t.Fatalf("an undirected relationship: %+v", star.Clauses[0].Chains[0].Rels[0])
	}
	for in, want := range map[string]string{"(a)": "a", "(a) = (b)": "(a) = (b)", "a": "a", "(a": "(a"} {
		if got := bare(in); got != want {
			t.Errorf("bare(%q) = %q, want %q", in, got, want)
		}
	}
	list, err := compile(t, "MATCH (a) RETURN [a.id, -a.id] AS l", nil)
	if err != nil || !reflect.DeepEqual(list.Return.Columns[0].Expr, query.ListOf{Items: []query.Expr{query.PropOf{Slot: 0, Key: "id"}, query.Neg{X: query.PropOf{Slot: 0, Key: "id"}}}}) {
		t.Fatalf("a list: %+v %v", list.Return, err)
	}
}

// TestCompileProjections: WITH starts a new scope, ORDER BY finds a column by its
// text, RETURN * keeps the order variables were bound in, SKIP and LIMIT take
// parameters, and EXISTS reads the outer slots it names.
func TestCompileProjections(t *testing.T) {
	q, err := compile(t, `MATCH (a:application)-[:contains]->(p:process) WITH a, count(DISTINCT p) AS n, collect(p.name) AS names
		WHERE n > 1 RETURN a.name, n ORDER BY n DESC, a.name SKIP $s LIMIT $l`, map[string]any{"s": int64(1), "l": 2.0})
	if err != nil {
		t.Fatal(err)
	}
	with := q.Clauses[1].With
	if len(q.Clauses) != 2 || with == nil || len(with.Columns) != 3 ||
		!reflect.DeepEqual(with.Columns[1].Expr, query.Agg{Fn: "count", Distinct: true, X: query.SlotRef{Slot: 2}}) ||
		q.Slots[with.Columns[0].Slot].Type != query.SlotNode || q.Slots[with.Columns[1].Slot].Type != query.SlotValue ||
		!reflect.DeepEqual(with.Where, []query.Expr{query.Op{Op: ">", L: query.SlotRef{Slot: with.Columns[1].Slot}, R: query.Const{Value: int64(1)}}}) {
		t.Fatalf("WITH %+v", with)
	}
	ret := q.Return
	if ret.Skip != 1 || ret.Limit == nil || *ret.Limit != 2 || len(ret.OrderBy) != 2 || !ret.OrderBy[0].Desc ||
		ret.OrderBy[0].Expr != (query.SlotRef{Slot: ret.Columns[1].Slot}) || ret.OrderBy[1].Expr != (query.SlotRef{Slot: ret.Columns[0].Slot}) {
		t.Fatalf("RETURN %+v", ret)
	}

	star, err := compile(t, "MATCH (n), (m), (k) RETURN *", nil)
	if err != nil || len(star.Return.Columns) != 3 || star.Return.Columns[0].Name != "n" || star.Return.Columns[2].Name != "k" {
		t.Fatalf("RETURN * %+v %v", star.Return, err)
	}
	before, err := compile(t, "MATCH (n) RETURN n.kind AS k ORDER BY n.name", nil)
	if err != nil || before.Return.OrderBy[0].Expr != (query.PropOf{Slot: 0, Key: "name"}) {
		t.Fatalf("ORDER BY a variable before the projection: %+v %v", before.Return, err)
	}
	ex, err := compile(t, "MATCH (n), (o) WHERE NOT EXISTS { MATCH (n)-[:calls]->(m) WHERE m.name <> o.name AND EXISTS { (m)-->(n) } } RETURN n", nil)
	if err != nil {
		t.Fatal(err)
	}
	x := ex.Clauses[0].Where[0].(query.Not).X.(query.Exists)
	inner := x.Clause.Where[1].(query.Exists)
	if !slices.Equal(x.Outer, []int{0, 1}) || len(x.Clause.Chains) != 1 || !slices.Equal(inner.Outer, []int{0, 3}) {
		t.Fatalf("EXISTS outer %v, inner %v, clause %+v", x.Outer, inner.Outer, x.Clause)
	}
	opt, err := compile(t, "MATCH (n) OPTIONAL MATCH (n)-->(m) RETURN m", nil)
	if err != nil || !opt.Clauses[1].Optional {
		t.Fatalf("OPTIONAL MATCH %+v %v", opt.Clauses, err)
	}
}

// TestCompileRefusesByName: every name the catalogue does not declare, every
// variable used wrongly, and every part of the subset a later pull request executes
// is refused with its position, and the later parts by name.
func TestCompileRefusesByName(t *testing.T) {
	for _, tc := range []struct {
		text   string
		params map[string]any
		kind   error
		msg    string
	}{
		{"MATCH (n:robot) RETURN n", nil, ErrInvalid, "node kind robot is not declared; the kinds are application, process"},
		{"MATCH ()-[:likes]->() RETURN 1", nil, ErrInvalid, "relationship kind likes is not declared; the kinds are contains"},
		{"MATCH (n) RETURN n.color", nil, ErrInvalid, "a node has no property color; it has id, kind, name, state, layer, application, elementType, and observed live, completed, severity"},
		{"MATCH (n) RETURN n.live", nil, ErrInvalid, "live is an observed property; ask for the observed numbers"},
		{"MATCH ()-[r]->() RETURN r.taken", nil, ErrInvalid, "taken is an observed property"},
		{"MATCH (n) RETURN n.taken", nil, ErrInvalid, "a node has no property taken"},
		{"MATCH (n) RETURN m", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) RETURN m.id", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) RETURN [1, m]", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) RETURN 1 = m", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) RETURN m = 1", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) RETURN NOT m", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) RETURN m IS NULL", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) WHERE m.id = 1 RETURN n", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) RETURN $x", nil, ErrInvalid, "the parameter $x is not given"},
		{"MATCH (n) RETURN $x", map[string]any{"x": map[string]any{}}, ErrInvalid, "the parameter $x is a map[string]interface {}; Atlas Graph Query takes null"},
		{"MATCH (n) RETURN $x", map[string]any{"x": []any{1, map[string]any{}}}, ErrInvalid, "the parameter $x is a map"},
		{"MATCH p = (n) RETURN p.name", nil, ErrInvalid, "p is a path and has no properties"},
		{"MATCH (n)-[r*1..2]->(m) RETURN r.kind", nil, ErrInvalid, "r is a list of relationships and has no properties"},
		{"MATCH (n) RETURN [1].x", nil, ErrUnsupported, "a property is read from a variable"},
		{"MATCH (n) RETURN length(n)", nil, ErrInvalid, "length() takes one path variable"},
		{"MATCH (n) RETURN nodes(m)", nil, ErrInvalid, "nodes() takes one path variable"},
		{"MATCH (n) RETURN length(1)", nil, ErrInvalid, "length() takes one path variable"},
		{"MATCH (n) RETURN n, n", nil, ErrInvalid, "the column n is in RETURN twice; name one with AS"},
		{"MATCH (n) WITH n, n.id AS n RETURN n", nil, ErrInvalid, "the column n is in WITH twice"},
		{"MATCH (n) RETURN [count(n)]", nil, ErrUnsupported, "count() is a whole column of WITH or RETURN"},
		{"MATCH (n) WHERE count(*) > 1 RETURN n", nil, ErrUnsupported, "count() is a whole column"},
		{"MATCH (n) RETURN count(DISTINCT *)", nil, ErrInvalid, "count(*) counts rows, which are not distinct"},
		{"MATCH (n) RETURN min(n, n)", nil, ErrInvalid, "min() takes one argument"},
		{"MATCH (n) RETURN max(m)", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) RETURN count(m)", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) WITH n.id RETURN 1", nil, ErrInvalid, "WITH needs a name for n.id; write it AS a name"},
		{"MATCH (n) WITH m RETURN 1", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n) WITH n AS m RETURN n", nil, ErrInvalid, "n is not bound"},
		{"MATCH (n) WITH n AS m WHERE n.id = 1 RETURN m", nil, ErrInvalid, "n is not bound"},
		{"MATCH (n) WITH count(*) AS c RETURN c ORDER BY n.id", nil, ErrInvalid, "n is not bound"},
		{"MATCH (n) RETURN DISTINCT n.kind ORDER BY n.name", nil, ErrInvalid, "n is not bound"},
		{"MATCH (n) RETURN n SKIP -1", nil, ErrInvalid, "SKIP takes a whole number of at least 0"},
		{"MATCH (n) RETURN n LIMIT 1.5", nil, ErrInvalid, "LIMIT takes a whole number"},
		{"MATCH (n) RETURN n LIMIT 'x'", nil, ErrInvalid, "LIMIT takes a whole number"},
		{"MATCH (n) RETURN n LIMIT [1]", nil, ErrInvalid, "LIMIT takes a whole number"},
		{"MATCH (n) RETURN n LIMIT $l", nil, ErrInvalid, "the parameter $l is not given"},
		{"MATCH (n) RETURN n LIMIT $l", map[string]any{"l": -2.0}, ErrInvalid, "LIMIT takes a whole number"},
		{"MATCH (n) RETURN n SKIP $s", map[string]any{"s": "x"}, ErrInvalid, "SKIP takes a whole number"},
		{"MATCH (n) WHERE EXISTS { MATCH (n)-[r]->(m:robot) } RETURN n", nil, ErrInvalid, "node kind robot is not declared"},
		{"MATCH (n) WHERE EXISTS { MATCH (n)-->(m) } RETURN m", nil, ErrInvalid, "m is not bound"},
		{"MATCH (n)-[r]->() WHERE EXISTS { MATCH (r)-->() } RETURN n", nil, ErrInvalid, "r is bound to a relationship, not a node"},
		{"MATCH () WITH * RETURN 1", nil, ErrInvalid, "WITH * needs a named variable"},
		{"MATCH ()-[r]->() MATCH (r) RETURN r", nil, ErrInvalid, "r is bound to a relationship, not a node"},
		{"MATCH (n)-[n]->() RETURN n", nil, ErrInvalid, "n is already bound to a node"},
		{"MATCH p = (a), p = (b) RETURN p", nil, ErrInvalid, "p is already bound to a path"},
		{"MATCH (n)-[r {kind: n.kind}]->() RETURN r", nil, ErrUnsupported, "a relationship's property map takes values"},
		{"MATCH (n)-[r {color: 1}]->() RETURN r", nil, ErrInvalid, "a relationship has no property color"},
		{"MATCH (n)-[r {kind: $x}]->() RETURN r", nil, ErrInvalid, "the parameter $x is not given"},
		{"MATCH (n {color: 1}) RETURN n", nil, ErrInvalid, "a node has no property color"},
		{"MATCH (n {name: m}) RETURN n", nil, ErrInvalid, "m is not bound"},
		{"MATCH () RETURN *", nil, ErrInvalid, "RETURN * needs a named variable"},
	} {
		_, err := compile(t, tc.text, tc.params)
		var e *Error
		if !errors.As(err, &e) || !errors.Is(err, tc.kind) || !strings.Contains(err.Error(), tc.msg) || e.Pos.Line != 1 {
			t.Errorf("%s:\n got %v\nwant %v: …%s…", tc.text, err, tc.kind, tc.msg)
		}
		if tc.kind == ErrUnsupported && e != nil && e.Feature == "" {
			t.Errorf("%s: the refusal names no feature", tc.text)
		}
	}
	if _, err := compile(t, "MATCH (n) RETURN $x", map[string]any{"x": int(7)}); err != nil {
		t.Fatalf("a Go int parameter: %v", err)
	}
}

// The demonstration estate of the target questions (ake11-query-language.md §1):
// two applications, a call chain of seven processes, workers, capabilities and
// policies with statements in every verification state.
type estate struct {
	nodes []graphmodel.Node
	edges []graphmodel.Edge
}

func (e *estate) Scan(_ context.Context, node func(graphmodel.Node) error, edge func(graphmodel.Edge) error) error {
	for _, n := range e.nodes {
		if err := node(n); err != nil {
			return err
		}
	}
	for _, x := range e.edges {
		if err := edge(x); err != nil {
			return err
		}
	}
	return nil
}

func (e *estate) node(id, name string) {
	e.nodes = append(e.nodes, graphmodel.Node{ID: graphmodel.MustParse(id), State: graphmodel.Resolved, Label: name})
}

func (e *estate) edge(from, kind, to string) {
	e.edges = append(e.edges, graphmodel.Edge{Kind: kind, From: graphmodel.MustParse(from), To: graphmodel.MustParse(to), Provenance: "derived"})
}

var t0 = time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)

func uid(i int) native.ID {
	var x native.ID
	x[6], x[8] = 0x70, 0x80
	x[15] = byte(i)
	return x
}

func policy(i int) string { return fmt.Sprintf("policy:01890a5d-ac96-774b-bcce-%012d", i) }

func demo(t testing.TB) *index.Pin {
	t.Helper()
	e := &estate{}
	for _, a := range []string{"orders", "billing"} {
		e.node("application:"+a, a)
	}
	for i := range 7 {
		p := fmt.Sprintf("process:orders/Step%d", i)
		e.node(p, fmt.Sprintf("Step %d", i))
		e.edge("application:orders", "contains", p)
		if i > 0 {
			e.edge(fmt.Sprintf("process:orders/Step%d", i-1), "calls", p)
		}
	}
	e.node("process:billing/Invoice", "Invoice")
	e.edge("application:billing", "contains", "process:billing/Invoice")
	e.edge("process:orders/Step6", "calls", "process:billing/Invoice")
	for _, w := range []string{"mail", "erp", "pdf"} {
		e.node("worker:"+w, w)
	}
	e.edge("process:orders/Step0", "uses", "worker:mail")
	e.edge("process:orders/Step3", "uses", "worker:erp")
	e.edge("process:billing/Invoice", "uses", "worker:pdf")
	e.edge("process:billing/Invoice", "uses", "worker:mail")
	e.node("capability:capture", "Capture")
	e.node("capability:billing", "Billing")
	e.node("capability:audit", "Audit")
	e.edge("process:orders/Step0", "realizes", "capability:capture")
	e.edge("process:billing/Invoice", "realizes", "capability:billing")
	st := []native.Assertion{
		{ID: uid(1), Subject: policy(1), Predicate: "governs", Object: "process:orders/Step3", Verification: native.VerificationVerified},
		{ID: uid(2), Subject: policy(1), Predicate: "governs", Object: "process:billing/Invoice", Verification: native.VerificationVerified},
		{ID: uid(3), Subject: policy(2), Predicate: "governs", Object: "process:orders/Step0", Verification: native.VerificationUnverified},
		{ID: uid(4), Subject: policy(2), Predicate: "governs", Object: "capability:billing", Verification: native.VerificationDisputed},
	}
	for i := range st {
		st[i].ValidFrom, st[i].ValidTo, st[i].RecordedAt = int64(i+1)*int64(time.Second), native.OpenValidTo, int64(i+1)
	}
	ix := index.New([]index.Source{e}, func(fn func(native.Assertion) error) error {
		for _, a := range st {
			if err := fn(a); err != nil {
				return err
			}
		}
		return nil
	}, func() time.Time { return t0 })
	if err := ix.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	pin, err := ix.Pin()
	if err != nil {
		t.Fatal(err)
	}
	return pin
}

// hide is the stand-in authorizer: everything is visible except what it hides.
type hide map[string]bool

func (h hide) Decide(_ context.Context, _ *httpapi.Principal, _ objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	for i, o := range objs {
		if !h[o.Kind+":"+o.ID] {
			out[i] = objectauth.Allow
		}
	}
	return nil
}

// TestTheTargetQuestionsAnswer: the questions of §1, in Cypher, each against a
// hand-computed answer. Observed properties wait for the route (PR 4).
func TestTheTargetQuestionsAnswer(t *testing.T) {
	pin := demo(t)
	ask := func(az hide, text string, params map[string]any) query.PatternAnswer {
		t.Helper()
		q, err := compile(t, text, params)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		a, err := query.New(az, query.DefaultLimits, func() time.Time { return t0 }).Match(context.Background(), pin, &httpapi.Principal{UserID: "u"}, q)
		if err != nil {
			t.Fatalf("%s: %v", text, err)
		}
		return a
	}
	cells := func(a query.PatternAnswer) []string {
		var out []string
		for _, r := range a.Rows {
			var cs []string
			for _, c := range r {
				switch c := c.(type) {
				case query.ProjectedNode:
					cs = append(cs, c.ID)
				case query.PathValue:
					cs = append(cs, fmt.Sprintf("path of %d", len(c.Relationships)))
				default:
					cs = append(cs, fmt.Sprint(c))
				}
			}
			out = append(out, strings.Join(cs, " "))
		}
		slices.Sort(out)
		return out
	}
	for _, tc := range []struct {
		name, text string
		params     map[string]any
		az         hide
		want       []string
	}{
		{
			"processes a verified policy governs, with the workers they use",
			`MATCH (p:policy)-[g:governs]->(x:process)-[:uses]->(w:worker) WHERE g.verification = 'verified' RETURN x, w`,
			nil, nil,
			[]string{"process:billing/Invoice worker:mail", "process:billing/Invoice worker:pdf", "process:orders/Step3 worker:erp"},
		},
		{
			"call chains longer than five",
			`MATCH path = (a:process)-[:calls*1..16]->(b:process) WHERE length(path) > 5 RETURN a, b, path`,
			nil, nil,
			[]string{"process:orders/Step0 process:billing/Invoice path of 7", "process:orders/Step0 process:orders/Step6 path of 6",
				"process:orders/Step1 process:billing/Invoice path of 6"},
		},
		{
			"unverified statements about my application",
			`MATCH (p:policy)-[g:governs]->(x) WHERE g.verification IN ['unverified', 'disputed'] AND x.application = $app RETURN p, g.verification, x`,
			map[string]any{"app": "orders"}, nil,
			[]string{policy(2) + " unverified process:orders/Step0"},
		},
		{
			"workers used by two applications",
			`MATCH (a:application)-[:contains]->(:process)-[:uses]->(w:worker)<-[:uses]-(:process)<-[:contains]-(b:application) WHERE a.id < b.id RETURN a, w, b`,
			nil, nil,
			[]string{"application:billing worker:mail application:orders"},
		},
		{
			"workers used by more than one application",
			`MATCH (a:application)-[:contains]->(:process)-[:uses]->(w:worker) WITH w, count(DISTINCT a) AS apps WHERE apps > 1 RETURN w, apps`,
			nil, nil,
			[]string{"worker:mail 2"},
		},
		{
			"capabilities nothing realizes",
			`MATCH (c:capability) WHERE NOT EXISTS { MATCH ()-[:realizes]->(c) } RETURN c`,
			nil, nil,
			[]string{"capability:audit"},
		},
		{
			"a hidden realizer leaves its capability unrealized",
			`MATCH (c:capability) WHERE NOT EXISTS { MATCH ()-[:realizes]->(c) } RETURN c`,
			nil, hide{"process:billing/Invoice": true},
			[]string{"capability:audit", "capability:billing"},
		},
		{
			"policies that govern processes in more than one application",
			`MATCH (p:policy)-[:governs]->(:process)<-[:contains]-(a:application) WITH p, count(DISTINCT a) AS apps WHERE apps > 1 RETURN p, apps`,
			nil, nil,
			[]string{policy(1) + " 2"},
		},
		{
			"the oldest statement that is not verified",
			`MATCH (:policy)-[g:governs]->() WHERE g.verification <> 'verified' RETURN g.statement, g.verification ORDER BY g.validFrom LIMIT $n`,
			map[string]any{"n": 1.0}, nil,
			[]string{uid(3).String() + " unverified"},
		},
		{
			"how many workers each application's processes use, none counted as 0",
			`MATCH (a:application)-[:contains]->(p:process) OPTIONAL MATCH (p)-[:uses]->(w:worker) RETURN a, count(w) AS uses, count(*) AS rows`,
			nil, hide{"worker:erp": true},
			[]string{"application:billing 2 2", "application:orders 1 7"},
		},
		{
			"a hidden process breaks the chain, as if it were not there",
			`MATCH path = (a:process)-[:calls*1..16]->(b:process) WHERE length(path) > 5 RETURN a, b, path`,
			nil, hide{"process:orders/Step3": true},
			nil,
		},
		{
			"a hidden statement is not there",
			`MATCH (p:policy)-[g:governs]->(x) RETURN g.statement, x`,
			nil, hide{"assertion:" + uid(1).String(): true, "assertion:" + uid(2).String(): true, "assertion:" + uid(4).String(): true},
			[]string{uid(3).String() + " process:orders/Step0"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ask(tc.az, tc.text, tc.params)
			if have := cells(got); !slices.Equal(have, tc.want) || got.Partial != "" {
				t.Fatalf("got %q (partial %q)\nwant %q", have, got.Partial, tc.want)
			}
		})
	}
}

// TestShapeAndDigest: what the audit records of a query instead of its text.
func TestShapeAndDigest(t *testing.T) {
	q, err := Parse("MATCH (a) WHERE a.id = 'x' OPTIONAL MATCH (a)-->(b) WITH a, b WHERE b IS NULL WITH a RETURN a")
	if err != nil {
		t.Fatal(err)
	}
	if got := q.Shape(); got != "MATCH,WHERE,OPTIONAL MATCH,WITH,WHERE,WITH,RETURN" {
		t.Fatalf("shape %q", got)
	}
	a := Digest("MATCH (n) RETURN n", map[string]any{"a": 1, "b": "x"})
	if len(a) != 64 || a != Digest("MATCH (n) RETURN n", map[string]any{"b": "x", "a": 1}) ||
		a == Digest("MATCH (n) RETURN n", map[string]any{"a": 2, "b": "x"}) || a == Digest("MATCH (m) RETURN m", map[string]any{"a": 1, "b": "x"}) {
		t.Fatal("digest")
	}
	if Digest("x", map[string]any{"f": func() {}}) == Digest("x", nil) {
		t.Fatal("a parameter JSON cannot write has the digest of none")
	}
}

// TestTheObservedTargetQuestion: §1's question that needs observed properties, with
// a stand-in for the counters.
func TestTheObservedTargetQuestion(t *testing.T) {
	pin := demo(t)
	ast, err := Parse(`MATCH (p:policy)-[g:governs]->(x:process)-[u:uses]->(w:worker)
		WHERE g.verification = 'verified' AND w.severity = 'critical' RETURN x, w, u.taken`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compile(ast, Options{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("without observed: %v", err)
	}
	q, err := Compile(ast, Options{Observed: true})
	if err != nil {
		t.Fatal(err)
	}
	observer := func(_ context.Context, nodes []string, edges []query.Via) (query.Observed, error) {
		out := query.Observed{Nodes: map[string]query.ObservedNode{"worker:pdf": {Severity: "critical"}, "worker:erp": {Severity: "ok"}},
			Taken: map[query.EdgeKey]int64{{Edge: "uses", From: "process:billing/Invoice", To: "worker:pdf"}: 12}}
		return out, nil
	}
	a, err := query.New(hide{}, query.DefaultLimits, func() time.Time { return t0 }).WithObserver(observer).
		Match(context.Background(), pin, &httpapi.Principal{UserID: "u"}, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Rows) != 1 || a.Rows[0][0].(query.ProjectedNode).ID != "process:billing/Invoice" ||
		a.Rows[0][1].(query.ProjectedNode).ID != "worker:pdf" || a.Rows[0][2] != int64(12) {
		t.Fatalf("rows %v", a.Rows)
	}
}
