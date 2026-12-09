package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

// The people of the write tests. alice edits the orders application, dave views
// it, bob owns billing, carol has nothing; an agent acts for alice.
var (
	kwAlice = &httpapi.Principal{UserID: "usr_alice", Roles: []string{RoleModeler}}
	kwDave  = &httpapi.Principal{UserID: "usr_dave", Roles: []string{RoleModeler}}
	kwBob   = &httpapi.Principal{UserID: "usr_bob", Roles: []string{RoleModeler}}
	kwCarol = &httpapi.Principal{UserID: "usr_carol", Roles: []string{RoleModeler}}
	kwAgent = &httpapi.Principal{UserID: "usr_alice", Roles: []string{RoleUser}, ClientID: "agent-7"}
)

// knowledgeWriteFixture is a server under authentication with the projects of
// knowledgeAuthFixture, alice raised to editor of orders and dave added as its
// viewer, and a knowledge engine over krOwners with an empty store, built.
func knowledgeWriteFixture(t *testing.T) *Server {
	t.Helper()
	srv := knowledgeAuthFixture(t)
	p, ok, err := srv.projects.Get("p-orders")
	if err != nil || !ok {
		t.Fatalf("load orders: %v %v", ok, err)
	}
	p.Members = []projectMember{
		{Ref: principalRef{Type: PrincipalTypeUser, ID: "usr_alice"}, Role: ScopeRoleEditor},
		{Ref: principalRef{Type: PrincipalTypeUser, ID: "usr_dave"}, Role: ScopeRoleViewer},
	}
	if err := srv.projects.Save(p); err != nil {
		t.Fatal(err)
	}
	svc, err := knowledge.Open(knowledge.Config{Dir: filepath.Join(t.TempDir(), knowledgeDir), Sources: []index.Source{krOwners{}}})
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	srv.knowledge, srv.knowledgeOn = svc, true
	svc.Start()
	waitKnowledgeReady(t, srv)
	return srv
}

// kwWritten is a write's answer.
type kwWritten struct {
	ID, Subject, Container, Provenance, Verification, OntologyVersion string
	Created                                                           bool
}

// kwPost writes body through h as p and decodes the answer.
func kwPost(t *testing.T, srv *Server, h http.HandlerFunc, p *httpapi.Principal, body string) (*httptest.ResponseRecorder, kwWritten) {
	t.Helper()
	rec := krServe(srv, h, p, http.MethodPost, "/api/v1/knowledge/assertions", body)
	var got kwWritten
	if rec.Code < 300 {
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
	}
	return rec, got
}

// kwMust writes body and fails unless it was created.
func kwMust(t *testing.T, srv *Server, h http.HandlerFunc, p *httpapi.Principal, body string) kwWritten {
	t.Helper()
	rec, got := kwPost(t, srv, h, p, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("write %s: %d %s", body, rec.Code, rec.Body.String())
	}
	return got
}

// kwCode is the error code of a refusal.
func kwCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var e struct{ Code string }
	_ = json.Unmarshal(rec.Body.Bytes(), &e)
	return e.Code
}

// kwPolicy mints a policy labelled name into container as alice.
func kwPolicy(t *testing.T, srv *Server, name, container string) kwWritten {
	t.Helper()
	return kwMust(t, srv, srv.handleKnowledgeAssert, kwAlice,
		`{"mint":"policy","predicate":"label","literal":{"type":"string","content":"`+name+`"},"container":"`+container+`"}`)
}

// kwRead is the status of a point read of id as p.
func kwRead(srv *Server, p *httpapi.Principal, id string) int {
	return krServe(srv, srv.handleKnowledgeAssertion, p, http.MethodGet, "/api/v1/knowledge/assertions/"+id, "", id).Code
}

// The §6 path: a person asserts, the statement is durable with the provenance the
// server decided, and the writer's next query sees it; who may see it follows the
// container they filed it into.
func TestKnowledgeAssertIsVisibleToTheWritersNextQuery(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	label := kwPolicy(t, srv, "Four eyes", "application:orders")
	if !strings.HasPrefix(label.Subject, "policy:") || label.Container != "application:orders" ||
		label.Provenance != "asserted" || label.Verification != "unverified" || label.OntologyVersion == "" || !label.Created {
		t.Fatalf("label: %+v", label)
	}
	// Its container defaults to the policy's: the application it was filed into.
	gov := kwMust(t, srv, srv.handleKnowledgeAssert, kwAlice,
		`{"subject":"`+label.Subject+`","predicate":"governs","object":"process:orders/Approve","qualifiers":{"article":"7"}}`)
	if gov.Container != "application:orders" {
		t.Fatalf("default container: %+v", gov)
	}
	id, _ := native.ParseID(gov.ID)
	a, found, err := srv.knowledge.Store().Get(id)
	if err != nil || !found || a.By != "usr_alice" || a.ActingFor != "" || a.Provenance != native.ProvenanceAsserted {
		t.Fatalf("stored: %v %v %+v", found, err, a)
	}

	q := `{"start":["process:orders/Approve"],"steps":[{"edges":["governs"],"direction":"in","depth":1}]}`
	query := func(p *httpapi.Principal) (int, []string) {
		rec := krServe(srv, srv.handleKnowledgeQuery, p, http.MethodPost, "/api/v1/knowledge/query", q)
		if rec.Code != http.StatusOK {
			return rec.Code, nil
		}
		ids, _ := krNodes(t, rec)
		return rec.Code, ids
	}
	for _, p := range []*httpapi.Principal{kwAlice, kwDave} {
		if code, ids := query(p); code != http.StatusOK || strings.Join(ids, ",") != label.Subject {
			t.Fatalf("%s: %d %v", p.UserID, code, ids)
		}
		if code := kwRead(srv, p, gov.ID); code != http.StatusOK {
			t.Fatalf("%s reads: %d", p.UserID, code)
		}
	}
	if code, _ := query(kwBob); code != http.StatusNotFound {
		t.Fatalf("bob queries a process he may not see: %d", code)
	}
	if code := kwRead(srv, kwBob, gov.ID); code != http.StatusNotFound {
		t.Fatalf("bob reads: %d", code)
	}
}

// T4: who wrote a statement, for whom and how is the server's to say. A payload
// naming any of it is refused before anything else, and audited.
func TestKnowledgeWriteRefusesForgedProvenance(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	sink := captureAuditLog(t)
	rec, _ := kwPost(t, srv, srv.handleKnowledgeProposal, kwAgent,
		`{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"},"by":"usr_bob","provenance":"asserted","verification":"verified"}`)
	if rec.Code != http.StatusUnprocessableEntity || kwCode(t, rec) != "forged_provenance" {
		t.Fatalf("forged: %d %s", rec.Code, rec.Body.String())
	}
	lines := auditLines(t, sink, "knowledge.refused")
	if len(lines) != 1 || lines[0]["reason"] != "provenance" || lines[0]["fields"] != "by,provenance,verification" ||
		lines[0]["client_id"] != "agent-7" || lines[0]["level"] != "WARN" {
		t.Fatalf("audit: %v", lines)
	}
	if strings.Contains(sink.String(), `"x"`) {
		t.Fatal("the audit line carries the statement")
	}
}

// The ontology decides what may be said: undeclared, system and forbidden pairs,
// a literal of the wrong type and a second value of a 0..1 property are refused and
// audited; a supersession replaces the value instead.
func TestKnowledgeWriteValidatesAgainstTheOntology(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	pol := kwPolicy(t, srv, "Four eyes", "application:orders")
	// Another predicate on the same subject does not count against label's 0..1.
	kwMust(t, srv, srv.handleKnowledgeAssert, kwAlice, `{"subject":"`+pol.Subject+`","predicate":"governs","object":"process:orders/Approve"}`)
	sink := captureAuditLog(t)
	for name, body := range map[string]string{
		"undeclared":     `{"subject":"` + pol.Subject + `","predicate":"owns","object":"process:orders/Approve"}`,
		"system":         `{"subject":"assertion:` + pol.ID + `","predicate":"supersedes","object":"assertion:` + pol.ID + `"}`,
		"forbidden pair": `{"subject":"` + pol.Subject + `","predicate":"governs","object":"application:orders"}`,
		"literal type":   `{"subject":"` + pol.Subject + `","predicate":"document","literal":{"type":"string","content":"x"}}`,
		"cardinality":    `{"subject":"` + pol.Subject + `","predicate":"label","literal":{"type":"string","content":"Two"}}`,
	} {
		rec, _ := kwPost(t, srv, srv.handleKnowledgeAssert, kwAlice, body)
		if rec.Code != http.StatusUnprocessableEntity || kwCode(t, rec) != "invalid_statement" {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if lines := auditLines(t, sink, "knowledge.refused"); len(lines) != 5 || lines[0]["reason"] != "ontology" {
		t.Fatalf("audit: %v", lines)
	}
	next := kwMust(t, srv, srv.handleKnowledgeAssert, kwAlice,
		`{"subject":"`+pol.Subject+`","predicate":"label","literal":{"type":"string","content":"Four eyes, revised"},"supersedes":"`+pol.ID+`"}`)
	old, _ := native.ParseID(pol.ID)
	if succ, ok, err := srv.knowledge.Store().Successor(old); err != nil || !ok || succ.String() != next.ID {
		t.Fatalf("successor: %v %v %v", succ, ok, err)
	}
	// Replaced already: the store's conflict.
	rec, _ := kwPost(t, srv, srv.handleKnowledgeAssert, kwAlice,
		`{"subject":"`+pol.Subject+`","predicate":"label","literal":{"type":"string","content":"Third"},"supersedes":"`+pol.ID+`"}`)
	if rec.Code != http.StatusConflict || kwCode(t, rec) != "write_conflict" {
		t.Fatalf("replaced twice: %d %s", rec.Code, rec.Body.String())
	}
	// A replacement keeps the subject and the predicate.
	other := kwPolicy(t, srv, "Other", "application:orders")
	rec, _ = kwPost(t, srv, srv.handleKnowledgeAssert, kwAlice,
		`{"subject":"`+other.Subject+`","predicate":"label","literal":{"type":"string","content":"x"},"supersedes":"`+next.ID+`"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a replacement about something else: %d %s", rec.Code, rec.Body.String())
	}
}

// Both ends must be visible to the writer, and a hidden end answers exactly as an
// unknown one, so a write cannot probe what exists (T2).
func TestKnowledgeWriteNeedsSightOfBothEnds(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	pol := kwPolicy(t, srv, "Four eyes", "application:orders")
	sink := captureAuditLog(t)
	var bodies []string
	for _, object := range []string{"process:billing/Pay", "process:nosuch/Pay"} {
		rec, _ := kwPost(t, srv, srv.handleKnowledgeAssert, kwAlice,
			`{"subject":"`+pol.Subject+`","predicate":"governs","object":"`+object+`"}`)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d %s", object, rec.Code, rec.Body.String())
		}
		bodies = append(bodies, rec.Body.String())
	}
	if bodies[0] != bodies[1] {
		t.Fatalf("hidden and unknown differ: %q %q", bodies[0], bodies[1])
	}
	// carol may not see alice's policy, so she cannot say anything about it.
	rec, _ := kwPost(t, srv, srv.handleKnowledgeAssert, kwCarol,
		`{"subject":"`+pol.Subject+`","predicate":"governs","object":"process:orders/Approve"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("carol: %d", rec.Code)
	}
	// Nor replace a statement she may not see.
	rec, _ = kwPost(t, srv, srv.handleKnowledgeAssert, kwCarol,
		`{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"},"supersedes":"`+pol.ID+`"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("carol replaces: %d", rec.Code)
	}
	if lines := auditLines(t, sink, "knowledge.refused"); len(lines) != 4 || lines[0]["reason"] != "hidden" {
		t.Fatalf("audit: %v", lines)
	}
}

// Asserting needs write access to the container (editor, ADR-0071); proposing
// needs sight of it. A container the writer may not see answers 404.
func TestKnowledgeWriteFilesIntoAContainerTheWriterMayUse(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	label := func(container string) string {
		return `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"},"container":"` + container + `"}`
	}
	for _, c := range []struct {
		name string
		h    http.HandlerFunc
		p    *httpapi.Principal
		body string
		want int
	}{
		{"a viewer asserts", srv.handleKnowledgeAssert, kwDave, label("application:orders"), http.StatusForbidden},
		{"a viewer proposes", srv.handleKnowledgeProposal, kwDave, label("application:orders"), http.StatusCreated},
		{"someone else's application", srv.handleKnowledgeAssert, kwAlice, label("application:billing"), http.StatusNotFound},
		{"an unknown application", srv.handleKnowledgeAssert, kwAlice, label("application:nosuch"), http.StatusNotFound},
		{"not an application", srv.handleKnowledgeAssert, kwAlice, label("process:orders/Approve"), http.StatusNotFound},
		{"its owner", srv.handleKnowledgeAssert, kwBob, label("application:billing"), http.StatusCreated},
	} {
		rec, _ := kwPost(t, srv, c.h, c.p, c.body)
		if rec.Code != c.want {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body.String())
		}
		if c.want >= 400 && kwCode(t, rec) != "container_not_writable" && c.want != http.StatusNotFound {
			t.Fatalf("%s: %s", c.name, rec.Body.String())
		}
	}
	// Ungrouped: the writer's own, like a draft, and nobody else's.
	own := kwPolicy(t, srv, "Mine", "ungrouped")
	if own.Container != "" {
		t.Fatalf("ungrouped: %+v", own)
	}
	if kwRead(srv, kwAlice, own.ID) != http.StatusOK || kwRead(srv, kwDave, own.ID) != http.StatusNotFound {
		t.Fatal("an ungrouped statement is its writer's alone")
	}
	// Default: with nothing to go by, ungrouped too.
	if got := kwMust(t, srv, srv.handleKnowledgeAssert, kwAlice, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"y"}}`); got.Container != "" {
		t.Fatalf("default: %+v", got)
	}
}

// An agent proposes and never asserts. Its proposal is hypothesized, written by the
// agent for the person it acts for, and that person's: an unfiled one is theirs.
func TestKnowledgeAgentsProposeForTheirPerson(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	rec, _ := kwPost(t, srv, srv.handleKnowledgeAssert, kwAgent,
		`{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"}}`)
	if rec.Code != http.StatusForbidden || kwCode(t, rec) != "agents_only_propose" {
		t.Fatalf("an agent asserts: %d %s", rec.Code, rec.Body.String())
	}
	got := kwMust(t, srv, srv.handleKnowledgeProposal, kwAgent,
		`{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"}}`)
	if got.Provenance != "hypothesized" || got.Verification != "unverified" {
		t.Fatalf("proposal: %+v", got)
	}
	id, _ := native.ParseID(got.ID)
	a, _, _ := srv.knowledge.Store().Get(id)
	if a.By != "client:agent-7" || a.ActingFor != "usr_alice" {
		t.Fatalf("by %q for %q", a.By, a.ActingFor)
	}
	if kwRead(srv, kwAlice, got.ID) != http.StatusOK || kwRead(srv, kwDave, got.ID) != http.StatusNotFound {
		t.Fatal("an agent's unfiled proposal is its person's")
	}
	// A credential that names no person writes nothing.
	for _, p := range []*httpapi.Principal{nil, {ClientID: "machine", Roles: []string{RoleAdmin}}} {
		rec, _ := kwPost(t, srv, srv.handleKnowledgeProposal, p, `{}`)
		if rec.Code != http.StatusForbidden || kwCode(t, rec) != "no_person" {
			t.Fatalf("no person: %d %s", rec.Code, rec.Body.String())
		}
	}
}

// T14: proposals count against the person's quota, whoever writes them for them,
// within a sliding hour; an exhausted quota answers 429 with Retry-After.
func TestKnowledgeProposalQuota(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	WithKnowledgeProposalQuota(2)(srv)
	srv.knowledgeNow = func() time.Time { return now }
	body := `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"}}`
	kwMust(t, srv, srv.handleKnowledgeProposal, kwAlice, body)
	kwMust(t, srv, srv.handleKnowledgeProposal, kwAgent, body)
	sink := captureAuditLog(t)
	now = now.Add(20 * time.Minute)
	rec, _ := kwPost(t, srv, srv.handleKnowledgeProposal, kwAgent, body)
	if rec.Code != http.StatusTooManyRequests || kwCode(t, rec) != "proposal_quota" || rec.Header().Get("Retry-After") != "2400" {
		t.Fatalf("over quota: %d %s %q", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if lines := auditLines(t, sink, "knowledge.refused"); len(lines) != 1 || lines[0]["reason"] != "quota" {
		t.Fatalf("audit: %v", lines)
	}
	kwMust(t, srv, srv.handleKnowledgeProposal, kwDave, body) // dave's own quota
	kwMust(t, srv, srv.handleKnowledgeAssert, kwAlice, body)  // assertions do not count
	now = now.Add(40 * time.Minute)
	kwMust(t, srv, srv.handleKnowledgeProposal, kwAgent, body)

	off := knowledgeWriteFixture(t)
	WithKnowledgeProposalQuota(0)(off)
	if rec, _ := kwPost(t, off, off.handleKnowledgeProposal, kwAlice, body); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("quota 0: %d", rec.Code)
	}
	if q := knowledgeWriteFixture(t).knowledgeQuota(); q == nil {
		t.Fatal("the default quota")
	}
}

// Revoking a person's role over a container takes their sight of its statements
// with it, on the next request (§6, "revoked permission on native objects").
func TestKnowledgeRevokedPermissionHidesNativeObjects(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	pol := kwPolicy(t, srv, "Four eyes", "application:orders")
	if kwRead(srv, kwDave, pol.ID) != http.StatusOK {
		t.Fatal("dave views orders")
	}
	p, _, _ := srv.projects.Get("p-orders")
	p.Members = p.Members[:1]
	if err := srv.projects.Save(p); err != nil {
		t.Fatal(err)
	}
	if code := kwRead(srv, kwDave, pol.ID); code != http.StatusNotFound {
		t.Fatalf("after the revocation: %d", code)
	}
}

// What is not a statement is refused before anything is read.
func TestKnowledgeWriteRefusesWhatIsNotAStatement(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	for name, body := range map[string]string{
		"not json":           `{`,
		"not an object":      `[]`,
		"unknown field":      `{"predicate":"label","colour":"red"}`,
		"wrong type":         `{"predicate":7}`,
		"object and literal": `{"mint":"policy","predicate":"label","object":"process:orders/Approve","literal":{"type":"string","content":"x"}}`,
		"mint something":     `{"mint":"process","predicate":"label","literal":{"type":"string","content":"x"}}`,
		"mint and subject":   `{"mint":"policy","subject":"policy:x","predicate":"label","literal":{"type":"string","content":"x"}}`,
		"non-canonical":      `{"subject":"Policy:x","predicate":"governs","object":"process:orders/Approve"}`,
		"no object":          `{"mint":"policy","predicate":"governs"}`,
		"empty interval":     `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"},"validFrom":"2026-01-02T00:00:00Z","validTo":"2026-01-01T00:00:00Z"}`,
		"supersedes garbage": `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"},"supersedes":"nope"}`,
	} {
		rec, _ := kwPost(t, srv, srv.handleKnowledgeAssert, kwAlice, body)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// A bounded interval is kept.
	got := kwMust(t, srv, srv.handleKnowledgeAssert, kwAlice,
		`{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"},"validFrom":"2026-01-01T00:00:00Z","validTo":"2027-01-01T00:00:00Z"}`)
	id, _ := native.ParseID(got.ID)
	a, _, _ := srv.knowledge.Store().Get(id)
	if a.ValidFrom != time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano() || a.ValidTo != time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC).UnixNano() {
		t.Fatalf("interval: %d %d", a.ValidFrom, a.ValidTo)
	}
}

func TestKnowledgeWriteAnswers503WhileBuildingOrWhenAuthorizationFails(t *testing.T) {
	f := knowledgeReadFixture(t, false)
	rec, _ := kwPost(t, f.srv, f.srv.handleKnowledgeAssert, kwAlice, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"}}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "knowledge_index_building") {
		t.Fatalf("building: %d %s", rec.Code, rec.Body.String())
	}
	srv := knowledgeWriteFixture(t)
	srv.knowledgeAuthzOverride = &krRule{failAt: 1}
	rec, _ = kwPost(t, srv, srv.handleKnowledgeAssert, kwAlice, `{"mint":"policy","predicate":"governs","object":"process:orders/Approve"}`)
	if rec.Code != http.StatusServiceUnavailable || rec.Body.Len() != 0 {
		t.Fatalf("failed closed: %d %s", rec.Code, rec.Body.String())
	}
}

// kwStore fails the reads and the write it is told to, and otherwise is the store.
type kwStore struct {
	*native.Store
	get, bySubject, successor, write error
}

func (s kwStore) Get(id native.ID) (native.Assertion, bool, error) {
	if s.get != nil {
		return native.Assertion{}, false, s.get
	}
	return s.Store.Get(id)
}

func (s kwStore) BySubject(subject string) ([]native.ID, error) {
	if s.bySubject != nil {
		return nil, s.bySubject
	}
	return s.Store.BySubject(subject)
}

func (s kwStore) Successor(id native.ID) (native.ID, bool, error) {
	if s.successor != nil {
		return native.ID{}, false, s.successor
	}
	return s.Store.Successor(id)
}

func (s kwStore) Write(ctx context.Context, a native.Assertion, opts ...native.WriteOption) (native.WriteResult, error) {
	if s.write != nil {
		return native.WriteResult{}, s.write
	}
	return s.Store.Write(ctx, a, opts...)
}

// A store that cannot be read or written answers 500, never a refusal: a failing
// store is not "not allowed".
func TestKnowledgeWriteSurfacesEveryStoreError(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	pol := kwPolicy(t, srv, "Four eyes", "application:orders")
	boom := errors.New("disk on fire")
	write := func(st kwStore, body string) int {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/assertions", strings.NewReader(body))
		r = r.WithContext(httpapi.WithPrincipal(r.Context(), kwAlice))
		rec := httptest.NewRecorder()
		req, ok := decodeWriteRequest(rec, r, 1<<20)
		if !ok {
			t.Fatalf("decode: %s", rec.Body.String())
		}
		a, ok := srv.statementOf(rec, r, req)
		if !ok {
			t.Fatalf("statement: %s", rec.Body.String())
		}
		st.Store = srv.knowledge.Store()
		srv.writeStatement(rec, r, kwAlice, st, req, a, knowledgeAssert)
		return rec.Code
	}
	governs := `{"subject":"` + pol.Subject + `","predicate":"governs","object":"process:orders/Approve"}`
	relabel := `{"subject":"` + pol.Subject + `","predicate":"label","literal":{"type":"string","content":"y"},"supersedes":"` + pol.ID + `"}`
	label := `{"subject":"` + pol.Subject + `","predicate":"label","literal":{"type":"string","content":"z"}}`
	for name, c := range map[string]struct {
		st   kwStore
		body string
	}{
		"replaced statement":   {kwStore{get: boom}, relabel},
		"live count, subject":  {kwStore{bySubject: boom}, label},
		"live count, record":   {kwStore{get: boom}, label},
		"live count, replaced": {kwStore{successor: boom}, label},
		"default container":    {kwStore{bySubject: boom}, governs},
		"write":                {kwStore{write: boom}, governs},
		"replaced already":     {kwStore{successor: boom}, relabel},
	} {
		if code := write(c.st, c.body); code != http.StatusInternalServerError {
			t.Fatalf("%s: %d", name, code)
		}
	}
	if code := write(kwStore{write: native.ErrInvalidInput}, governs); code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid at the store: %d", code)
	}
	// Replaced by another writer between the check and the write.
	if code := write(kwStore{write: native.ErrConflict}, governs); code != http.StatusConflict {
		t.Fatalf("conflict at the store: %d", code)
	}
	// The projects cannot be read: the container cannot be judged.
	srv.projects = brokenStore(newProjectStore(filepath.Join(t.TempDir(), "gone")))
	if code := write(kwStore{}, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"}}`); code != http.StatusInternalServerError {
		t.Fatalf("projects: %d", code)
	}
}

// defaultContainer: an application's for what lives in one, the minting
// statement's for a native subject, else ungrouped.
func TestKnowledgeDefaultContainer(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	pol := kwPolicy(t, srv, "Four eyes", "application:orders")
	byKey := map[string]project{"orders": {ID: "p-orders", Key: "orders"}}
	st := srv.knowledge.Store()
	for subject, want := range map[string]string{
		"process:orders/Approve":         "application:orders",
		"application:orders":             "application:orders",
		"process:nosuch/Approve":         "",
		"capability:cap-a":               "",
		pol.Subject:                      "application:orders",
		"assertion:" + pol.ID:            "application:orders",
		"policy:" + native.ID{}.String(): "",
		"not an id":                      "",
	} {
		if got, err := defaultContainer(st, subject, byKey); err != nil || got != want {
			t.Fatalf("%s: %q %v, want %q", subject, got, err, want)
		}
	}
}

// The native adapter's own edges: auth off, no engine, the recursion bound, an
// unreadable store or project list, and ends that cannot be judged.
func TestKnowledgeNativeAuthFailsClosed(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	pol := kwPolicy(t, srv, "Four eyes", "application:orders")
	gov := kwMust(t, srv, srv.handleKnowledgeAssert, kwAlice,
		`{"subject":"`+pol.Subject+`","predicate":"governs","object":"process:orders/Approve"}`)
	objs := []objectauth.Object{obj("assertion", gov.ID), endObject(pol.Subject)}
	decide := func(ctx context.Context, k knowledgeNativeAuth) ([]objectauth.Decision, error) {
		out := make([]objectauth.Decision, len(objs))
		err := k.Decide(ctx, kwAlice, objectauth.See, objs, out)
		return out, err
	}
	ctx := context.Background()
	if out, err := decide(ctx, knowledgeNativeAuth{s: srv}); err != nil || !out[0].Allowed() || !out[1].Allowed() {
		t.Fatalf("visible: %v %v", out, err)
	}
	if out, err := decide(context.WithValue(ctx, knowledgeDepthKey{}, knowledgeAuthDepth), knowledgeNativeAuth{s: srv}); err != nil || out[0].Allowed() || out[1].Allowed() {
		t.Fatalf("too deep: %v %v", out, err)
	}
	if out, err := decide(ctx, knowledgeNativeAuth{s: &Server{authEnabled: true}}); err != nil || out[0].Allowed() {
		t.Fatalf("no engine: %v %v", out, err)
	}
	if _, err := decide(ctx, knowledgeNativeAuth{s: srv, st: kwStore{Store: srv.knowledge.Store(), get: errors.New("x")}}); err == nil {
		t.Fatal("an unreadable store")
	}
	srv.knowledgeAuthzOverride = &krRule{failAt: 1}
	if _, err := decide(ctx, knowledgeNativeAuth{s: srv}); err == nil {
		t.Fatal("ends that cannot be judged")
	}
	srv.knowledgeAuthzOverride = nil
	srv.authEnabled = false
	if out, err := decide(ctx, knowledgeNativeAuth{s: srv}); err != nil || out[0].Allowed() {
		t.Fatalf("auth off: %v %v", out, err)
	}
	srv.authEnabled = true
	srv.projects = brokenStore(newProjectStore(filepath.Join(t.TempDir(), "gone")))
	if _, err := decide(ctx, knowledgeNativeAuth{s: srv}); err == nil {
		t.Fatal("an unreadable project list")
	}
	// Unknown and malformed objects, and kinds it does not hold, are denied.
	k := knowledgeNativeAuth{s: srv}
	for _, o := range []objectauth.Object{obj("assertion", "nope"), obj("assertion", native.ID{}.String()), obj("process", "orders/Approve")} {
		n, err := nativeNeedOf(k.s.knowledge.Store(), o)
		if err != nil || n.known {
			t.Fatalf("%v: %+v %v", o, n, err)
		}
	}
}

// containerRole: an ungrouped statement without an owner grants nothing.
func TestKnowledgeContainerRoleWithoutAnOwner(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	if role := srv.containerRole(kaAdmin, "", "", nil); role != "" {
		t.Fatalf("ownerless: %q", role)
	}
	if role := srv.containerRole(kaAdmin, "", "usr_x", nil); role != ScopeRoleOwner {
		t.Fatalf("admin over an ungrouped statement: %q", role)
	}
}

func TestKnowledgeWriteCannotMintAnID(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	mint := knowledgeMintID
	t.Cleanup(func() { knowledgeMintID = mint })
	knowledgeMintID = func() (native.ID, error) { return native.ID{}, errors.New("no entropy") }
	if rec, _ := kwPost(t, srv, srv.handleKnowledgeAssert, kwAlice, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"x"}}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("mint: %d", rec.Code)
	}
}

// A retry with the same Idempotency-Key answers the first write and writes nothing
// again; the same key for other content is a conflict; another person's same key is
// theirs alone.
func TestKnowledgeWriteIsIdempotentByKey(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	about := `"subject":"policy:01890a5d-ac96-774b-bcce-b302099a8057"`
	post := func(p *httpapi.Principal, key, content string) (*httptest.ResponseRecorder, kwWritten) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/proposals",
			strings.NewReader(`{`+about+`,"predicate":"label","literal":{"type":"string","content":"`+content+`"},"container":"ungrouped"}`))
		r.Header.Set("Idempotency-Key", key)
		r = r.WithContext(httpapi.WithPrincipal(r.Context(), p))
		rec := httptest.NewRecorder()
		req, _ := decodeWriteRequest(rec, r, 1<<20)
		a, _ := srv.statementOf(rec, r, req)
		srv.writeStatement(rec, r, p, srv.knowledge.Store(), req, a, knowledgePropose)
		var got kwWritten
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		return rec, got
	}
	// The policy is unknown to the store, so its sight is the stand-in's to give.
	srv.knowledgeAuthzOverride = &krRule{}
	first, a := post(kwAlice, "k1", "x")
	again, b := post(kwAlice, "k1", "x")
	if first.Code != http.StatusCreated || again.Code != http.StatusOK || a.ID != b.ID || b.Created {
		t.Fatalf("retry: %d %d %+v %+v", first.Code, again.Code, a, b)
	}
	if rec, _ := post(kwAlice, "k1", "y"); rec.Code != http.StatusConflict || kwCode(t, rec) != "write_conflict" {
		t.Fatalf("same key, other content: %d %s", rec.Code, rec.Body.String())
	}
	srv.knowledgeAuthzOverride = nil
	about = `"mint":"policy"`
	if rec, _ := post(kwBob, "k1", "z"); rec.Code != http.StatusCreated {
		t.Fatalf("bob's k1: %d %s", rec.Code, rec.Body.String())
	}
}

// A batch that names an object more than once (AKE10 PR 14a) looks it up once and
// answers each place for its own object: dave sees the statement filed in orders,
// and not alice's ungrouped one, however they are interleaved.
func TestKnowledgeNativeAuthAnswersRepeatedObjectsInPlace(t *testing.T) {
	srv := knowledgeWriteFixture(t)
	shared := kwPolicy(t, srv, "Four eyes", "application:orders")
	own := kwPolicy(t, srv, "Mine", "ungrouped")
	a, b := obj("assertion", shared.ID), obj("assertion", own.ID)
	objs := []objectauth.Object{a, b, a, endObject(own.Subject), b, endObject(shared.Subject), a}
	out := make([]objectauth.Decision, len(objs))
	if err := objectauth.Check(context.Background(), srv.knowledgeAuthorizer(), kwDave, objectauth.See, objs, out); err != nil {
		t.Fatal(err)
	}
	for i, want := range []bool{true, false, true, false, false, true, true} {
		if out[i].Allowed() != want {
			t.Errorf("place %d (%s): %v, want %v", i, objs[i].ID, out[i], want)
		}
	}
}
