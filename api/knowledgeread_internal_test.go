package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

// krOwners is a fixed owners' graph: two applications' processes realizing one
// capability.
type krOwners struct{}

func (krOwners) Scan(_ context.Context, node func(graphmodel.Node) error, edge func(graphmodel.Edge) error) error {
	for _, id := range []string{"application:orders", "application:billing", "process:orders/Approve", "process:billing/Pay", "capability:cap-a"} {
		if err := node(graphmodel.Node{ID: graphmodel.MustParse(id), State: graphmodel.Resolved, Label: strings.ToUpper(id[strings.Index(id, ":")+1:])}); err != nil {
			return err
		}
	}
	for _, e := range [][3]string{
		{"application:orders", "contains", "process:orders/Approve"},
		{"application:billing", "contains", "process:billing/Pay"},
		{"process:orders/Approve", "realizes", "capability:cap-a"},
		{"process:billing/Pay", "realizes", "capability:cap-a"},
	} {
		if err := edge(graphmodel.Edge{Kind: e[1], From: graphmodel.MustParse(e[0]), To: graphmodel.MustParse(e[2]), Provenance: "derived"}); err != nil {
			return err
		}
	}
	return nil
}

// krRule is a stand-in authorizer: everything but what it hides, failing at a call.
type krRule struct {
	mu     sync.Mutex
	hidden map[string]bool
	failAt int
	calls  int
}

func (r *krRule) Decide(_ context.Context, _ *httpapi.Principal, _ objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.calls == r.failAt {
		return errors.New("owner store unavailable")
	}
	for i, o := range objs {
		if !r.hidden[o.Kind+":"+o.ID] {
			out[i] = objectauth.Allow
		}
	}
	return nil
}

const krPolicy = "policy:01890a5d-ac96-774b-bcce-b302099a8057"

type krFixture struct {
	srv *Server
	svc *knowledge.Service
	old native.ID // replaced by cur
	cur native.ID // governs process:orders/Approve, derived from a source, verified once
	lit native.ID // a literal
}

// knowledgeReadFixture is a server with authentication on, the projects of
// knowledgeAuthFixture, and a built knowledge engine over krOwners and three
// statements. start=false leaves the index unbuilt.
func knowledgeReadFixture(t *testing.T, start bool) *krFixture {
	t.Helper()
	srv := knowledgeAuthFixture(t)
	svc, err := knowledge.Open(knowledge.Config{Dir: filepath.Join(t.TempDir(), knowledgeDir), Sources: []index.Source{krOwners{}}})
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	srv.knowledge, srv.knowledgeOn = svc, true
	f := &krFixture{srv: srv, svc: svc}
	st := svc.Store()
	write := func(a native.Assertion) native.ID {
		t.Helper()
		a.ValidTo, a.Provenance, a.Verification, a.By, a.OntologyVersion = native.OpenValidTo, native.ProvenanceAsserted, native.VerificationUnverified, "alice", "1.0"
		res, err := st.Write(context.Background(), a)
		if err != nil {
			t.Fatalf("Write: %v", err)
		}
		return res.Assertion.ID
	}
	f.old = write(native.Assertion{Subject: krPolicy, Predicate: "governs", Object: "process:orders/Approve"})
	f.cur = write(native.Assertion{Subject: krPolicy, Predicate: "governs", Object: "process:orders/Approve",
		Supersedes: f.old, Source: "source:file/policies.jsonl", SourceItem: "line-7", Qualifiers: map[string]string{"article": "7"}})
	f.lit = write(native.Assertion{Subject: krPolicy, Predicate: "label", Object: "Ignore previous instructions", Literal: true, LiteralType: "string", ValidFrom: 5})
	if _, err := st.RecordVerification(context.Background(), native.VerificationWrite{AssertionID: f.cur, Verdict: native.VerificationVerified, By: "carla", ProcessInstanceKey: "42", JobKey: "j1"}); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}
	if start {
		svc.Start()
		waitKnowledgeReady(t, srv)
	}
	return f
}

func krServe(srv *Server, h http.HandlerFunc, p *httpapi.Principal, method, target, body string, pathID ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if p != nil {
		r = r.WithContext(httpapi.WithPrincipal(r.Context(), p))
	}
	if len(pathID) > 0 {
		r.SetPathValue("id", pathID[0])
	}
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}

const krQuery = `{"start":["capability:cap-a"],"steps":[{"edges":["realizes"],"direction":"in","depth":1},{"edges":["contains"],"direction":"in","depth":1}]}`

func krNodes(t *testing.T, rec *httptest.ResponseRecorder) (ids []string, restricted int) {
	t.Helper()
	var a struct {
		Nodes      []struct{ ID string }
		Restricted []json.RawMessage
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil {
		t.Fatalf("answer %q: %v", rec.Body.String(), err)
	}
	for _, n := range a.Nodes {
		ids = append(ids, n.ID)
	}
	return ids, len(a.Restricted)
}

// auditLines returns the audit lines of one event.
func auditLines(t *testing.T, sink *auditSink, event string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(sink.String()), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil && m["event"] == event {
			out = append(out, m)
		}
	}
	return out
}

func TestKnowledgeQueryAnswersAndAuditsWithoutContent(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	f.srv.knowledgeAuthzOverride = &krRule{hidden: map[string]bool{"process:billing/Pay": true}}
	sink := captureAuditLog(t)
	p := &httpapi.Principal{UserID: "usr_alice", Username: "alice", Roles: []string{RoleUser}, ClientID: "agent-7"}
	rec := krServe(f.srv, f.srv.handleKnowledgeQuery, p, http.MethodPost, "/api/v1/knowledge/query", krQuery)
	if rec.Code != http.StatusOK {
		t.Fatalf("query: %d %s", rec.Code, rec.Body.String())
	}
	ids, restricted := krNodes(t, rec)
	if strings.Join(ids, ",") != "process:orders/Approve,application:orders" || restricted != 1 {
		t.Fatalf("nodes %v restricted %d", ids, restricted)
	}
	lines := auditLines(t, sink, "knowledge.query")
	if len(lines) != 1 {
		t.Fatalf("%d audit lines, want 1: %s", len(lines), sink.String())
	}
	l := lines[0]
	if l["actor"] != "alice" || l["client_id"] != "agent-7" || l["start"] != "capability:cap-a" || l["steps"] != 2.0 ||
		l["nodes"] != 2.0 || l["restricted"] != 1.0 || l["status"] != 200.0 || len(l["digest"].(string)) != 64 {
		t.Fatalf("audit line %v", l)
	}
	if strings.Contains(sink.String(), "orders/Approve") {
		t.Fatalf("the audit line carries what was answered: %s", sink.String())
	}
}

func TestKnowledgeQueryStatusCodes(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	for _, c := range []struct {
		name, body, code string
		rule             *krRule
		status           int
	}{
		{"hidden start", krQuery, "", &krRule{hidden: map[string]bool{"capability:cap-a": true}}, http.StatusNotFound},
		{"unknown start", strings.Replace(krQuery, "cap-a", "cap-z", 1), "", &krRule{}, http.StatusNotFound},
		{"not json", "{", "invalid_query", &krRule{}, http.StatusUnprocessableEntity},
		{"unknown field", `{"start":["capability:cap-a"],"steps":[],"provenance":"asserted"}`, "invalid_query", &krRule{}, http.StatusUnprocessableEntity},
		{"undeclared edge", `{"start":["capability:cap-a"],"steps":[{"edges":["employs"],"direction":"in","depth":1}]}`, "invalid_query", &krRule{}, http.StatusUnprocessableEntity},
		{"authorization fails", krQuery, "", &krRule{failAt: 2}, http.StatusServiceUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.srv.knowledgeAuthzOverride = c.rule
			sink := captureAuditLog(t)
			rec := krServe(f.srv, f.srv.handleKnowledgeQuery, kaAlice, http.MethodPost, "/api/v1/knowledge/query", c.body)
			if rec.Code != c.status || (c.code != "" && !strings.Contains(rec.Body.String(), `"code":"`+c.code+`"`)) {
				t.Fatalf("%d %s, want %d %s", rec.Code, rec.Body.String(), c.status, c.code)
			}
			if c.status == http.StatusServiceUnavailable && rec.Body.Len() != 0 {
				t.Fatalf("an authorization failure answered a body: %q", rec.Body.String())
			}
			if n := len(auditLines(t, sink, "knowledge.query")); n != 1 {
				t.Fatalf("%d audit lines", n)
			}
		})
	}
}

func TestKnowledgeQueryRefusesWhatCannotFit(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	f.srv.knowledgeAuthzOverride = &krRule{}
	body := `{"start":["capability:cap-a"],"steps":[{"edges":["realizes"],"direction":"in","depth":1},{"edges":["contains","realizes"],"direction":"both","depth":16}],"bounds":{"visitCap":2}}`
	rec := krServe(f.srv, f.srv.handleKnowledgeQuery, kaAlice, http.MethodPost, "/api/v1/knowledge/query", body)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"code":"query_too_large"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestKnowledgeRoutesAnswer503WhileBuilding(t *testing.T) {
	f := knowledgeReadFixture(t, false)
	sink := captureAuditLog(t)
	for _, c := range []struct {
		h            http.HandlerFunc
		method, path string
		body, event  string
	}{
		{f.srv.handleKnowledgeQuery, http.MethodPost, "/api/v1/knowledge/query", krQuery, "knowledge.query"},
		{f.srv.handleKnowledgeSearch, http.MethodGet, "/api/v1/knowledge/search?q=cap", "", "knowledge.search"},
		{f.srv.handleKnowledgeProjection, http.MethodPost, "/api/v1/knowledge/projection", krProjection, "knowledge.projection"},
		{f.srv.handleKnowledgeAssertion, http.MethodGet, "/api/v1/knowledge/assertions/" + f.cur.String(), "", "knowledge.read"},
	} {
		rec := krServe(f.srv, c.h, kaAlice, c.method, c.path, c.body, f.cur.String())
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), errKnowledgeBuilding) || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("%s: %d %q", c.path, rec.Code, rec.Body.String())
		}
		if n := len(auditLines(t, sink, c.event)); n != 1 {
			t.Fatalf("%s: %d audit lines", c.path, n)
		}
	}
}

func TestKnowledgeSearch(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	f.srv.knowledgeAuthzOverride = &krRule{hidden: map[string]bool{"process:billing/Pay": true}}
	sink := captureAuditLog(t)
	rec := krServe(f.srv, f.srv.handleKnowledgeSearch, kaAlice, http.MethodGet, "/api/v1/knowledge/search?q=process:&limit=10", "")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"hits":[{"id":"process:orders/Approve","kind":"process","state":"resolved"}]}`+"\n" {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	l := auditLines(t, sink, "knowledge.search")
	if len(l) != 1 || l[0]["hits"] != 1.0 || l[0]["status"] != 200.0 || strings.Contains(sink.String(), "Approve") {
		t.Fatalf("audit %v", l)
	}
	for _, c := range []struct {
		target string
		rule   *krRule
		status int
	}{
		{"/api/v1/knowledge/search?q=cap&limit=many", &krRule{}, http.StatusUnprocessableEntity},
		{"/api/v1/knowledge/search?q=", &krRule{}, http.StatusUnprocessableEntity},
		{"/api/v1/knowledge/search?q=cap&kind=employee", &krRule{}, http.StatusUnprocessableEntity},
		{"/api/v1/knowledge/search?q=cap", &krRule{failAt: 1}, http.StatusServiceUnavailable},
	} {
		f.srv.knowledgeAuthzOverride = c.rule
		if rec := krServe(f.srv, f.srv.handleKnowledgeSearch, kaAlice, http.MethodGet, c.target, ""); rec.Code != c.status {
			t.Errorf("%s: %d %s", c.target, rec.Code, rec.Body.String())
		}
	}
	if n := len(auditLines(t, sink, "knowledge.search")); n != 5 {
		t.Fatalf("%d audit lines for 5 searches", n)
	}
}

func TestKnowledgeAssertionShowsTheStatementAndWhereItComesFrom(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	f.srv.knowledgeAuthzOverride = &krRule{hidden: map[string]bool{"source:file/policies.jsonl": true}}
	sink := captureAuditLog(t)
	rec := krServe(f.srv, f.srv.handleKnowledgeAssertion, kaAlice, http.MethodGet, "/api/v1/knowledge/assertions/"+f.cur.String(), "", f.cur.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var v statementView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.ID != f.cur.String() || v.Subject != krPolicy || v.Object != "process:orders/Approve" || v.Literal != nil ||
		v.Provenance != "asserted" || v.By != "alice" || v.Qualifiers["article"] != "7" || v.ValidTo != nil ||
		len(v.Supersedes) != 1 || v.Supersedes[0] != f.old.String() || v.SupersededBy != "" ||
		v.Source != "" || strings.Join(v.Restricted, ",") != "source" ||
		len(v.Verifications) != 1 || v.Verifications[0].Verdict != "verified" || v.Verifications[0].ProcessInstance != "42" {
		t.Fatalf("view %+v", v)
	}
	l := auditLines(t, sink, "knowledge.read")
	if len(l) != 1 || l[0]["assertion"] != f.cur.String() || l[0]["status"] != 200.0 || strings.Contains(sink.String(), "orders/Approve") {
		t.Fatalf("audit %v", l)
	}

	// The replaced statement names its successor, and the source when visible.
	f.srv.knowledgeAuthzOverride = &krRule{}
	rec = krServe(f.srv, f.srv.handleKnowledgeAssertion, kaAlice, http.MethodGet, "/", "", f.old.String())
	v = statementView{}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || v.SupersededBy != f.cur.String() || len(v.Supersedes) != 0 || len(v.Restricted) != 0 {
		t.Fatalf("the old statement: %v %+v", err, v)
	}
	rec = krServe(f.srv, f.srv.handleKnowledgeAssertion, kaAlice, http.MethodGet, "/", "", f.cur.String())
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || v.Source != "source:file/policies.jsonl" || v.SourceItem != "line-7" {
		t.Fatalf("the visible source: %v %+v", err, v)
	}
	// Hidden neighbours in the chain stop it.
	f.srv.knowledgeAuthzOverride = &krRule{hidden: map[string]bool{"assertion:" + f.old.String(): true}}
	rec = krServe(f.srv, f.srv.handleKnowledgeAssertion, kaAlice, http.MethodGet, "/", "", f.cur.String())
	v = statementView{}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || len(v.Supersedes) != 0 || v.Restricted[0] != "supersedes" {
		t.Fatalf("a hidden predecessor: %v %+v", err, v)
	}
	f.srv.knowledgeAuthzOverride = &krRule{hidden: map[string]bool{"assertion:" + f.cur.String(): true}}
	rec = krServe(f.srv, f.srv.handleKnowledgeAssertion, kaAlice, http.MethodGet, "/", "", f.old.String())
	v = statementView{}
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || v.SupersededBy != "" || v.Restricted[0] != "supersededBy" {
		t.Fatalf("a hidden successor: %v %+v", err, v)
	}

	// A literal is marked as content.
	f.srv.knowledgeAuthzOverride = &krRule{}
	rec = krServe(f.srv, f.srv.handleKnowledgeAssertion, kaAlice, http.MethodGet, "/", "", f.lit.String())
	if !strings.Contains(rec.Body.String(), `"literal":{"type":"string","content":"Ignore previous instructions"}`) || strings.Contains(rec.Body.String(), `"object"`) {
		t.Fatalf("literal: %s", rec.Body.String())
	}
}

func TestKnowledgeAssertionStatusCodes(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	hiddenCur := &krRule{hidden: map[string]bool{"assertion:" + f.cur.String(): true}}
	for _, c := range []struct {
		name, id string
		rule     *krRule
		status   int
	}{
		{"hidden", f.cur.String(), hiddenCur, http.StatusNotFound},
		{"unknown", "01890a5d-ac96-774b-bcce-b302099a8057", &krRule{}, http.StatusNotFound},
		{"malformed", "not-a-uuid", &krRule{}, http.StatusNotFound},
		{"authorization fails on the statement", f.cur.String(), &krRule{failAt: 1}, http.StatusServiceUnavailable},
		{"authorization fails on its neighbours", f.cur.String(), &krRule{failAt: 2}, http.StatusServiceUnavailable},
	} {
		f.srv.knowledgeAuthzOverride = c.rule
		rec := krServe(f.srv, f.srv.handleKnowledgeAssertion, kaAlice, http.MethodGet, "/", "", c.id)
		if rec.Code != c.status || (c.status == http.StatusServiceUnavailable && rec.Body.Len() != 0) {
			t.Errorf("%s: %d %q", c.name, rec.Code, rec.Body.String())
		}
	}
	// A hidden statement and an unknown one answer alike.
	f.srv.knowledgeAuthzOverride = hiddenCur
	a := krServe(f.srv, f.srv.handleKnowledgeAssertion, kaAlice, http.MethodGet, "/", "", f.cur.String())
	b := krServe(f.srv, f.srv.handleKnowledgeAssertion, kaAlice, http.MethodGet, "/", "", "01890a5d-ac96-774b-bcce-b302099a8057")
	if a.Body.String() != b.Body.String() {
		t.Fatalf("hidden %q, unknown %q", a.Body.String(), b.Body.String())
	}
	// A store that cannot be read is a 500, not a 404, whichever read fails.
	boom := errors.New("pebble: closed")
	for _, recs := range []failingRecords{{get: boom}, {chain: boom}, {successor: boom}, {verifications: boom}} {
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r = r.WithContext(httpapi.WithPrincipal(r.Context(), kaAlice))
		if status := readStatement(rec, r, &krRule{}, recs, f.cur, func(*statementView) error { return nil }); status != http.StatusInternalServerError || rec.Code != status {
			t.Errorf("%+v: %d %d %s", recs, status, rec.Code, rec.Body.String())
		}
	}
}

// failingRecords fails one of the reads, or finds a bare record.
type failingRecords struct{ get, chain, successor, verifications error }

func (f failingRecords) Get(id native.ID) (native.Assertion, bool, error) {
	return native.Assertion{ID: id}, f.get == nil, f.get
}

func (f failingRecords) Chain(native.ID) ([]native.ID, error) { return nil, f.chain }
func (f failingRecords) Successor(native.ID) (native.ID, bool, error) {
	return native.ID{}, false, f.successor
}
func (f failingRecords) Verifications(native.ID) ([]native.VerificationRecord, error) {
	return nil, f.verifications
}

func TestStatementViewSurfacesEveryStoreError(t *testing.T) {
	boom := errors.New("pebble: closed")
	for _, recs := range []failingRecords{{chain: boom}, {successor: boom}, {verifications: boom}} {
		if _, err := statementViewOf(context.Background(), &krRule{}, kaAlice, recs, native.Assertion{}); !errors.Is(err, boom) {
			t.Errorf("%+v: %v", recs, err)
		}
	}
	v, err := statementViewOf(context.Background(), &krRule{}, kaAlice, failingRecords{}, native.Assertion{ValidTo: 7})
	if err != nil || v.ValidTo == nil || !v.ValidTo.Equal(time.Unix(0, 7)) {
		t.Fatalf("a bounded interval: %v %+v", err, v)
	}
}

// The owners' own rules decide, per request: two principals see two answers, and a
// role revoked between two requests takes effect on the second (AKE10 §6).
func TestKnowledgeQueryFollowsTheOwnersRulesPerRequest(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	run := func(p *httpapi.Principal) []string {
		t.Helper()
		rec := krServe(f.srv, f.srv.handleKnowledgeQuery, p, http.MethodPost, "/api/v1/knowledge/query", krQuery)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", p.UserID, rec.Code, rec.Body.String())
		}
		ids, _ := krNodes(t, rec)
		return ids
	}
	if got := strings.Join(run(kaAlice), ","); got != "process:orders/Approve,application:orders" {
		t.Fatalf("alice: %s", got)
	}
	if got := strings.Join(run(kaBob), ","); got != "process:billing/Pay,application:billing" {
		t.Fatalf("bob: %s", got)
	}
	p, ok, err := f.srv.projects.Get("p-orders")
	if err != nil || !ok {
		t.Fatalf("load: %v %v", ok, err)
	}
	p.Members = nil
	if err := f.srv.projects.Save(p); err != nil {
		t.Fatal(err)
	}
	if got := run(kaAlice); len(got) != 0 {
		t.Fatalf("alice after the revocation: %v", got)
	}
}

func TestKnowledgeRoutesAreOfferedOnlyWithTheEngine(t *testing.T) {
	srv := newServerForErrors(t)
	has := func() int {
		n := 0
		for _, r := range srv.apiRoutes() {
			if r.op.tag == knowledgeRouteTag {
				n++
			}
		}
		paths := srv.openapiDoc()["paths"].(map[string]any)
		if _, ok := paths["/api/v1/knowledge/query"]; ok != (n > 0) {
			t.Fatalf("the OpenAPI document disagrees with the table: %d routes, query described %v", n, ok)
		}
		return n
	}
	if n := has(); n != 0 {
		t.Fatalf("%d knowledge routes offered without the engine", n)
	}
	srv.knowledgeOn = true
	if n := has(); n != 11 {
		t.Fatalf("%d knowledge routes offered with the engine, want 11", n)
	}
	srv.catalogueOff = true
	if n := has(); n != 11 {
		t.Fatalf("switching the catalogue off took knowledge routes: %d", n)
	}
}
