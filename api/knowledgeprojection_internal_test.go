package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/query"
)

const krProjection = `{"layers":["derived","modeled","asserted"]}`

func krProjected(t *testing.T, rec *httptest.ResponseRecorder) query.ProjectionAnswer {
	t.Helper()
	var a query.ProjectionAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatalf("answer %q: %v", rec.Body.String(), err)
	}
	return a
}

func TestKnowledgeProjectionAnswersAndAuditsWithoutContent(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	f.srv.knowledgeAuthzOverride = &krRule{hidden: map[string]bool{"process:billing/Pay": true}}
	sink := captureAuditLog(t)
	p := &httpapi.Principal{UserID: "usr_alice", Username: "alice", Roles: []string{RoleUser}, ClientID: "agent-7"}
	rec := krServe(f.srv, f.srv.handleKnowledgeProjection, p, http.MethodPost, "/api/v1/knowledge/projection", krProjection)
	if rec.Code != http.StatusOK {
		t.Fatalf("projection: %d %s", rec.Code, rec.Body.String())
	}
	a := krProjected(t, rec)
	labels := map[string]string{}
	for _, n := range a.Nodes {
		labels[n.ID] = n.Label
	}
	for id, label := range map[string]string{"application:orders": "ORDERS", "process:orders/Approve": "ORDERS/APPROVE", "capability:cap-a": "CAP-A", krPolicy: ""} {
		if got, ok := labels[id]; !ok || got != label {
			t.Fatalf("%s: drawn %v with label %q, want %q; nodes %v", id, ok, got, label, labels)
		}
	}
	if _, ok := labels["process:billing/Pay"]; ok {
		t.Fatalf("a hidden process is drawn: %v", labels)
	}
	var governs []string
	for _, e := range a.Edges {
		if strings.Contains(e.From+e.To, "billing/Pay") {
			t.Fatalf("an edge of a hidden process is drawn: %+v", e)
		}
		if e.Edge == "governs" {
			governs = append(governs, e.Assertion+" "+e.Verification)
		}
	}
	if len(governs) != 1 || governs[0] != f.cur.String()+" verified" {
		t.Fatalf("governs edges %v, want only the current, verified statement", governs)
	}
	lines := auditLines(t, sink, "knowledge.projection")
	if len(lines) != 1 {
		t.Fatalf("%d audit lines, want 1: %s", len(lines), sink.String())
	}
	l := lines[0]
	if l["actor"] != "alice" || l["client_id"] != "agent-7" || l["layers"] != "derived,modeled,asserted" ||
		l["nodes"] != float64(len(a.Nodes)) || l["edges"] != float64(len(a.Edges)) || l["clustered"] != false ||
		l["status"] != 200.0 || len(l["digest"].(string)) != 64 {
		t.Fatalf("audit line %v", l)
	}
	if strings.Contains(sink.String(), "orders/Approve") || strings.Contains(sink.String(), "ORDERS") {
		t.Fatalf("the audit line carries what was answered: %s", sink.String())
	}
}

func TestKnowledgeProjectionStatusCodes(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	for _, c := range []struct {
		name, body, code string
		rule             *krRule
		status           int
	}{
		{"not json", "{", "invalid_projection", &krRule{}, http.StatusUnprocessableEntity},
		{"unknown field", `{"start":["capability:cap-a"]}`, "invalid_projection", &krRule{}, http.StatusUnprocessableEntity},
		{"observed is no layer", `{"layers":["observed"]}`, "invalid_projection", &krRule{}, http.StatusUnprocessableEntity},
		{"authorization fails", krProjection, "", &krRule{failAt: 1}, http.StatusServiceUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.srv.knowledgeAuthzOverride = c.rule
			sink := captureAuditLog(t)
			rec := krServe(f.srv, f.srv.handleKnowledgeProjection, kaAlice, http.MethodPost, "/api/v1/knowledge/projection", c.body)
			if rec.Code != c.status || (c.code != "" && !strings.Contains(rec.Body.String(), `"code":"`+c.code+`"`)) {
				t.Fatalf("%d %s, want %d %s", rec.Code, rec.Body.String(), c.status, c.code)
			}
			if c.status == http.StatusServiceUnavailable && rec.Body.Len() != 0 {
				t.Fatalf("an authorization failure answered a body: %q", rec.Body.String())
			}
			lines := auditLines(t, sink, "knowledge.projection")
			if len(lines) != 1 || lines[0]["status"] != float64(c.status) {
				t.Fatalf("audit lines %v", lines)
			}
		})
	}
}

// TestKnowledgeProjectionFailureAnswers: each error of a projection answers its
// status. A projection too large even clustered names the filters that narrow it.
func TestKnowledgeProjectionFailureAnswers(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{fmt.Errorf("%w: narrow it with applications or kinds", query.ErrProjectionTooLarge), http.StatusUnprocessableEntity, "projection_too_large"},
		{fmt.Errorf("%w: layer", query.ErrInvalid), http.StatusUnprocessableEntity, "invalid_projection"},
		{fmt.Errorf("%w: owner", query.ErrAuthorization), http.StatusServiceUnavailable, ""},
		{errors.New("context canceled"), http.StatusServiceUnavailable, ""},
	} {
		rec := httptest.NewRecorder()
		if got := knowledgeProjectionFailed(rec, c.err); got != c.status || rec.Code != c.status ||
			(c.code != "" && !strings.Contains(rec.Body.String(), `"code":"`+c.code+`"`)) || (c.code == "" && rec.Body.Len() != 0) {
			t.Fatalf("%v: %d %d %q", c.err, got, rec.Code, rec.Body.String())
		}
		if c.code == "projection_too_large" && !strings.Contains(rec.Body.String(), "applications or kinds") {
			t.Fatalf("the refusal does not name the filters: %s", rec.Body.String())
		}
	}
}
