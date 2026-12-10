package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/query"
)

func krCypher(query string, more ...string) string {
	b, _ := json.Marshal(query)
	return `{"query":` + string(b) + strings.Join(more, "") + `}`
}

type krCypherAnswer struct {
	Columns []string
	Rows    [][]any
	Graph   struct {
		Nodes []struct{ ID string }
		Edges []struct{ Edge, From, To string }
	}
	Partial  string
	Observed *struct {
		Nodes map[string]any
	}
}

func krCypherAnswered(t *testing.T, rec *httptest.ResponseRecorder) krCypherAnswer {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("cypher: %d %s", rec.Code, rec.Body.String())
	}
	var a krCypherAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatalf("answer %q: %v", rec.Body.String(), err)
	}
	return a
}

// TestKnowledgeCypherAnswersAndAuditsWithoutContent: a query answers rows and the
// graph they hold over what the caller may see, and its audit line has the digest,
// the shape and the counts, never the text or what it answered.
func TestKnowledgeCypherAnswersAndAuditsWithoutContent(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	f.srv.knowledgeAuthzOverride = &krRule{hidden: map[string]bool{"process:billing/Pay": true}}
	sink := captureAuditLog(t)
	p := &httpapi.Principal{UserID: "usr_alice", Username: "alice", Roles: []string{RoleUser}, ClientID: "agent-7"}
	body := krCypher("MATCH (a:application)-[:contains]->(p:process)-[:realizes]->(c:capability) WHERE c.id = $cap RETURN a.name AS app, p, c ORDER BY app",
		`,"parameters":{"cap":"capability:cap-a"}`)
	a := krCypherAnswered(t, krServe(f.srv, f.srv.handleKnowledgeCypher, p, http.MethodPost, "/api/v1/knowledge/cypher", body))
	if !slices.Equal(a.Columns, []string{"app", "p", "c"}) || len(a.Rows) != 1 || a.Rows[0][0] != "ORDERS" ||
		len(a.Graph.Nodes) != 2 || len(a.Graph.Edges) != 0 || a.Partial != "" || a.Observed != nil {
		t.Fatalf("answer %+v", a)
	}
	lines := auditLines(t, sink, "knowledge.cypher")
	if len(lines) != 1 {
		t.Fatalf("%d audit lines, want 1: %s", len(lines), sink.String())
	}
	l := lines[0]
	if l["actor"] != "alice" || l["client_id"] != "agent-7" || l["shape"] != "MATCH,WHERE,RETURN" || l["rows"] != 1.0 ||
		l["status"] != 200.0 || len(l["digest"].(string)) != 64 || l["observed"] != false {
		t.Fatalf("audit line %v", l)
	}
	for _, leak := range []string{"ORDERS", "realizes", "cap-a"} {
		if strings.Contains(sink.String(), leak) {
			t.Fatalf("the audit line carries %q: %s", leak, sink.String())
		}
	}

	t.Run("a hidden realizer leaves the capability unrealized", func(t *testing.T) {
		f.srv.knowledgeAuthzOverride = &krRule{hidden: map[string]bool{"process:orders/Approve": true, "process:billing/Pay": true}}
		a := krCypherAnswered(t, krServe(f.srv, f.srv.handleKnowledgeCypher, kaAlice, http.MethodPost, "/api/v1/knowledge/cypher",
			krCypher("MATCH (c:capability) WHERE NOT EXISTS { MATCH (:process)-[:realizes]->(c) } RETURN c.id, count(*) AS n")))
		if fmt.Sprint(a.Rows) != "[[capability:cap-a 1]]" {
			t.Fatalf("rows %v", a.Rows)
		}
	})
	t.Run("only the current statement, with its verification", func(t *testing.T) {
		f.srv.knowledgeAuthzOverride = &krRule{}
		a := krCypherAnswered(t, krServe(f.srv, f.srv.handleKnowledgeCypher, kaAlice, http.MethodPost, "/api/v1/knowledge/cypher",
			krCypher("MATCH (:policy)-[g:governs]->(x) RETURN g.statement, g.verification, x.id", `,"verification":"verifiedOnly","validAt":"2030-01-01T00:00:00Z"`)))
		if fmt.Sprint(a.Rows) != fmt.Sprintf("[[%s verified process:orders/Approve]]", f.cur) || len(a.Graph.Edges) != 0 {
			t.Fatalf("rows %v", a.Rows)
		}
	})
	t.Run("observed numbers are offered when asked for", func(t *testing.T) {
		a := krCypherAnswered(t, krServe(f.srv, f.srv.handleKnowledgeCypher, kaAlice, http.MethodPost, "/api/v1/knowledge/cypher",
			krCypher("MATCH (p:process) WHERE p.live IS NULL RETURN p, p.severity ORDER BY p.id", `,"observed":true`)))
		if len(a.Rows) != 2 || a.Observed == nil {
			t.Fatalf("answer %+v", a)
		}
	})
}

func TestKnowledgeCypherStatusCodes(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	building := knowledgeReadFixture(t, false)
	for _, c := range []struct {
		name, body, code, feature string
		srv                       *Server
		rule                      *krRule
		status                    int
	}{
		{"not json", "{", "invalid_query", "", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"unknown field", `{"query":"MATCH (n) RETURN n","start":[]}`, "invalid_query", "", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"a write", krCypher("MATCH (n) DELETE n"), "invalid_query", "DELETE", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"a procedure", krCypher("CALL db.labels()"), "invalid_query", "CALL", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"a syntax error", krCypher("MATCH (n RETURN n"), "invalid_query", "", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"an undeclared kind", krCypher("MATCH (n:robot) RETURN n"), "invalid_query", "", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"an observed property not asked for", krCypher("MATCH (n) RETURN n.live"), "invalid_query", "", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"a missing parameter", krCypher("MATCH (n) RETURN $x"), "invalid_query", "", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"too long", krCypher("MATCH (n) RETURN n //" + strings.Repeat("x", 17<<10)), "query_too_large", "", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"a bad verification mode", krCypher("MATCH (n) RETURN n", `,"verification":"sometimes"`), "invalid_query", "", f.srv, &krRule{}, http.StatusUnprocessableEntity},
		{"authorization fails", krCypher("MATCH (n) RETURN n"), "", "", f.srv, &krRule{failAt: 1}, http.StatusServiceUnavailable},
		{"the index is being built", krCypher("MATCH (n) RETURN n"), "knowledge_index_building", "", building.srv, &krRule{}, http.StatusServiceUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.srv.knowledgeAuthzOverride = c.rule
			sink := captureAuditLog(t)
			rec := krServe(c.srv, c.srv.handleKnowledgeCypher, kaAlice, http.MethodPost, "/api/v1/knowledge/cypher", c.body)
			if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.code) {
				t.Fatalf("%d %s, want %d %s", rec.Code, rec.Body.String(), c.status, c.code)
			}
			if c.status == http.StatusServiceUnavailable && c.code == "" && rec.Body.Len() != 0 {
				t.Fatalf("an authorization failure answered a body: %q", rec.Body.String())
			}
			var refusal cypherRefusal
			_ = json.Unmarshal(rec.Body.Bytes(), &refusal)
			if refusal.Feature != c.feature || (c.feature != "" && (refusal.Line != 1 || refusal.Column < 1)) {
				t.Fatalf("refusal %+v, want feature %q with its place", refusal, c.feature)
			}
			lines := auditLines(t, sink, "knowledge.cypher")
			if len(lines) != 1 || lines[0]["status"] != float64(c.status) || (c.feature != "" && lines[0]["feature"] != c.feature) {
				t.Fatalf("audit lines %v", lines)
			}
		})
	}
}

// TestKnowledgeCypherFailureAnswers: each error of a running query answers its
// status.
func TestKnowledgeCypherFailureAnswers(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("%w: the row cap", query.ErrTooLarge), http.StatusUnprocessableEntity, "query_too_large"},
		{fmt.Errorf("%w: no observer", query.ErrInvalid), http.StatusUnprocessableEntity, "invalid_query"},
		{fmt.Errorf("%w: owner", query.ErrAuthorization), http.StatusServiceUnavailable, ""},
		{errors.New("context canceled"), http.StatusServiceUnavailable, ""},
	} {
		rec := httptest.NewRecorder()
		if got := knowledgeCypherFailed(rec, c.err); got != c.status || rec.Code != c.status ||
			(c.code == "") != (rec.Body.Len() == 0) || !strings.Contains(rec.Body.String(), c.code) {
			t.Errorf("%v: %d %q", c.err, rec.Code, rec.Body.String())
		}
	}
}

// TestKnowledgeCypherObserverReadsTheStarmapsNumbers: the observer the route gives
// the engine reads what observe reads.
func TestKnowledgeCypherObserverReadsTheStarmapsNumbers(t *testing.T) {
	srv := resolveFixture(t)
	nodes := []string{"process:orders/Process_Approve", "worker:office365", "application:orders"}
	edges := []query.Via{via("calls", "process:orders/Process_Approve", "process:billing/Process_Invoice")}
	want, err := srv.observe(context.Background(), nodes, edges)
	if err != nil {
		t.Fatal(err)
	}
	got, err := srv.cypherObserver(context.Background(), nodes, edges)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Nodes["process:orders/Process_Approve"]
	if len(got.Nodes) != len(want.Nodes) || p.Live == nil || int(*p.Live) != *want.Nodes["process:orders/Process_Approve"].Live ||
		p.Severity != want.Nodes["process:orders/Process_Approve"].Severity || got.Nodes["worker:office365"].Live != nil ||
		len(got.Taken) != len(want.Edges) {
		t.Fatalf("observed %+v, want %+v", got, want)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := srv.cypherObserver(ctx, nodes, edges); err == nil {
		t.Fatal("a cancelled request read the numbers")
	}
}

func TestKnowledgeSchemaListsTheVocabulary(t *testing.T) {
	f := knowledgeReadFixture(t, false)
	rec := krServe(f.srv, f.srv.handleKnowledgeSchema, kaAlice, http.MethodGet, "/api/v1/knowledge/schema", "")
	var s knowledgeSchema
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	kinds := map[string]string{}
	for _, k := range s.NodeKinds {
		kinds[k.Name] = k.Layer
	}
	var calls *schemaRelKind
	for i, k := range s.RelationshipKinds {
		if k.Name == "calls" {
			calls = &s.RelationshipKinds[i]
		}
	}
	if kinds["process"] == "" || kinds["policy"] == "" || calls == nil || !slices.Contains(calls.From, "process") ||
		!slices.Contains(s.NodeProperties, "application") || !slices.Contains(s.Observed.NodeProperties, "severity") ||
		!slices.Contains(s.Observed.RelationshipKinds, "uses") || s.MaxHops != 16 || !slices.Contains(s.Functions, "collect") {
		t.Fatalf("schema %+v", s)
	}
}
