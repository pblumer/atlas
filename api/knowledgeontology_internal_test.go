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

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/knowledge/ontology"
	"github.com/pblumer/atlas/job"
)

// Two administrators: one proposes an extension, the other verifies it.
var (
	koAdmin1 = &httpapi.Principal{UserID: "usr_admin1", Username: "admin1", Roles: []string{RoleAdmin}}
	koAdmin2 = &httpapi.Principal{UserID: "usr_admin2", Username: "admin2", Roles: []string{RoleAdmin}}
	koAgent  = &httpapi.Principal{UserID: "usr_admin1", Username: "admin1", Roles: []string{RoleAdmin}, ClientID: "agent-9"}
)

// koExtension declares the namespace acme, verified by compliance, with one
// property of policies.
const koExtension = `{"namespaces":[{"name":"acme","candidateGroups":["compliance"]}],
	"predicates":[{"name":"acme.owner","namespace":"acme","subjects":["policy"],"literal":"string","cardinality":"0..1"}]}`

func knowledgeOntologyFixture(t *testing.T, opts ...Option) *Server {
	t.Helper()
	srv := knowledgeVerifyFixture(t, opts...)
	for _, p := range []*httpapi.Principal{koAdmin1, koAdmin2} {
		if err := srv.users.Save(User{ID: p.UserID, Username: p.Username, Roles: p.Roles, Source: SourceLocal, CreatedAt: 1, UpdatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	return srv
}

// koPropose proposes body as p and answers the response.
func koPropose(t *testing.T, srv *Server, p *httpapi.Principal, body string, header ...string) (*httptest.ResponseRecorder, extensionView) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/ontology/extensions", strings.NewReader(body))
	if p != nil {
		r = r.WithContext(httpapi.WithPrincipal(r.Context(), p))
	}
	if len(header) == 2 {
		r.Header.Set(header[0], header[1])
	}
	rec := httptest.NewRecorder()
	srv.handleKnowledgeExtension(rec, r)
	var got extensionView
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	return rec, got
}

func koOntology(t *testing.T, srv *Server) ontologyView {
	t.Helper()
	rec := krServe(srv, srv.handleKnowledgeOntology, kvCarol, http.MethodGet, "/api/v1/knowledge/ontology", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("ontology: %d %s", rec.Code, rec.Body.String())
	}
	var got ontologyView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func koOwner(srv *Server, p *httpapi.Principal) *httptest.ResponseRecorder {
	return krServe(srv, srv.handleKnowledgeProposal, p, http.MethodPost, "/api/v1/knowledge/proposals",
		`{"mint":"policy","predicate":"acme.owner","literal":{"type":"string","content":"Team A"},"container":"application:orders"}`)
}

// §6 "an extension needs a second administrator": proposed by one, it is not
// usable; its proposer's verification is refused and the task comes back; a second
// administrator's applies it as the next version, and statements may use it.
func TestKnowledgeExtensionNeedsASecondAdministrator(t *testing.T) {
	srv := knowledgeOntologyFixture(t)
	rec, ext := koPropose(t, srv, koAdmin1, koExtension)
	if rec.Code != http.StatusCreated || ext.Status != "proposed" || ext.VerificationInstance == 0 || ext.ProposedBy != "usr_admin1" ||
		ext.Created == nil || !*ext.Created {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body.String())
	}
	got := koOntology(t, srv)
	if got.Version != "1.0" || len(got.Extensions) != 1 || got.Extensions[0].Status != "proposed" {
		t.Fatalf("while proposed: %+v", got)
	}
	if rec := koOwner(srv, kvAlice); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a proposed extension's predicate was usable: %d %s", rec.Code, rec.Body.String())
	}

	// The proposer verifies: refused, and the task is offered again.
	task := kvTask(t, srv, ext.VerificationInstance)
	if code := kvComplete(t, srv, koAdmin1, task, "verified"); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("complete as proposer: %d", code)
	}
	if err := srv.drive(); err != nil {
		t.Fatal(err)
	}
	again := kvTask(t, srv, ext.VerificationInstance)
	if again == 0 || again == task {
		t.Fatalf("the task did not come back: %d after %d", again, task)
	}
	if v := srv.vocabulary().Version(); v != "1.0" {
		t.Fatalf("after the proposer's verification: %s", v)
	}

	// A second administrator verifies it.
	if code := kvComplete(t, srv, koAdmin2, again, "verified"); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("complete as second admin: %d", code)
	}
	if err := srv.drive(); err != nil {
		t.Fatal(err)
	}
	got = koOntology(t, srv)
	e := got.Extensions[0]
	if got.Version != "1.1" || e.Status != "verified" || e.Installation != 1 || e.DecidedBy != "usr_admin2" || e.DecidedAt == nil {
		t.Fatalf("after verification: %+v", got)
	}
	var owner *predicateView
	for i := range got.Predicates {
		if got.Predicates[i].Name == "acme.owner" {
			owner = &got.Predicates[i]
		}
	}
	if owner == nil || owner.Namespace != "acme" || owner.Cardinality != "0..1" {
		t.Fatalf("acme.owner: %+v", got.Predicates)
	}
	if ns := got.Namespaces; len(ns) != 2 || !ns[0].Builtin || ns[1].Name != "acme" || ns[1].Builtin {
		t.Fatalf("namespaces: %+v", ns)
	}

	// Statements may use it now, written under 1.1 and verified by its namespace's group.
	rec = koOwner(srv, kvAlice)
	var w writeResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &w)
	if rec.Code != http.StatusCreated || w.OntologyVersion != "1.1" || w.VerificationInstance == 0 {
		t.Fatalf("statement under the extension: %d %s", rec.Code, rec.Body.String())
	}
	var groups string
	ownerTask := kvTask(t, srv, w.VerificationInstance)
	srv.do(func() {
		if jv, ok, err := srv.store.GetJob(ownerTask); err == nil && ok {
			groups = jv.CandidateGroups
		}
	})
	if groups != "compliance" {
		t.Fatalf("its verification goes to %q", groups)
	}

	// Rebuilt from the store, the vocabulary is the same version.
	v, err := buildVocabulary(mustExtensions(t, srv.knowledge.Store()))
	if err != nil || v.Version() != "1.1" {
		t.Fatalf("rebuilt: %v %v", v, err)
	}
}

func mustExtensions(t *testing.T, st *native.Store) []native.ExtensionRecord {
	t.Helper()
	recs, err := st.Extensions()
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

// A rejected extension never applies.
func TestKnowledgeExtensionRejected(t *testing.T) {
	srv := knowledgeOntologyFixture(t)
	_, ext := koPropose(t, srv, koAdmin1, koExtension)
	kvComplete(t, srv, koAdmin2, kvTask(t, srv, ext.VerificationInstance), "rejected")
	if err := srv.drive(); err != nil {
		t.Fatal(err)
	}
	got := koOntology(t, srv)
	if got.Version != "1.0" || got.Extensions[0].Status != "rejected" || got.Extensions[0].Installation != 0 {
		t.Fatalf("after rejection: %+v", got)
	}
}

// What a proposal refuses, and how it answers a retry.
func TestKnowledgeExtensionProposalRefusals(t *testing.T) {
	srv := knowledgeOntologyFixture(t)
	for name, c := range map[string]struct {
		p    *httpapi.Principal
		body string
		code int
		want string
	}{
		"nobody":      {nil, koExtension, http.StatusForbidden, "no_person"},
		"agent":       {koAgent, koExtension, http.StatusForbidden, "agents_do_not_extend"},
		"not JSON":    {koAdmin1, `{`, http.StatusUnprocessableEntity, "invalid_extension"},
		"unknown":     {koAdmin1, `{"predicates":[{"name":"acme.x","personalData":true}]}`, http.StatusUnprocessableEntity, "invalid_extension"},
		"builtin":     {koAdmin1, `{"predicates":[{"name":"label","namespace":"atlas","subjects":["policy"],"literal":"string","cardinality":"0..1"}]}`, http.StatusUnprocessableEntity, "invalid_extension"},
		"nothing":     {koAdmin1, `{}`, http.StatusUnprocessableEntity, "invalid_extension"},
		"no grouping": {koAdmin1, `{"namespaces":[{"name":"x","candidateGroups":[]}]}`, http.StatusUnprocessableEntity, "invalid_extension"},
	} {
		rec, _ := koPropose(t, srv, c.p, c.body)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}

	// The same proposal under the same key answers the first, spelt differently or not.
	rec, first := koPropose(t, srv, koAdmin1, koExtension, "Idempotency-Key", "k1")
	if rec.Code != http.StatusCreated {
		t.Fatalf("first: %d %s", rec.Code, rec.Body.String())
	}
	rec, again := koPropose(t, srv, koAdmin1, strings.ReplaceAll(koExtension, "\n\t", " "), "Idempotency-Key", "k1")
	if rec.Code != http.StatusOK || again.ID != first.ID || again.Created == nil || *again.Created || again.VerificationInstance != 0 {
		t.Fatalf("retry: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = koPropose(t, srv, koAdmin1, `{"namespaces":[{"name":"other","candidateGroups":["g"]}]}`, "Idempotency-Key", "k1")
	if rec.Code != http.StatusConflict {
		t.Fatalf("other content under the key: %d %s", rec.Code, rec.Body.String())
	}
	rec, _ = koPropose(t, srv, koAdmin1, koExtension, "Idempotency-Key", "a\x00b")
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("a key the store refuses: %d %s", rec.Code, rec.Body.String())
	}

	// An unreadable body.
	r := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/ontology/extensions", errBody{})
	r = r.WithContext(httpapi.WithPrincipal(r.Context(), koAdmin1))
	w := httptest.NewRecorder()
	srv.handleKnowledgeExtension(w, r)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unreadable body: %d", w.Code)
	}

	// The store fails.
	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodPost, "/", nil)
	srv.proposeExtension(w, r, koAdmin1, koStore{Store: srv.knowledge.Store(), propose: errors.New("disk")}, []byte(koExtension))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("store: %d", w.Code)
	}
	w = httptest.NewRecorder()
	srv.writeOntology(w, koStore{Store: srv.knowledge.Store(), list: errors.New("disk")})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("ontology store: %d", w.Code)
	}
}

type errBody struct{}

func (errBody) Read([]byte) (int, error) { return 0, errors.New("broken") }

// koStore fails what it is told to and otherwise is the store.
type koStore struct {
	*native.Store
	propose, list, get, decide error
	missing                    bool
}

func (s koStore) ProposeExtension(ctx context.Context, p native.ExtensionProposal) (native.ExtensionResult, error) {
	if s.propose != nil {
		return native.ExtensionResult{}, s.propose
	}
	return s.Store.ProposeExtension(ctx, p)
}

func (s koStore) Extensions() ([]native.ExtensionRecord, error) {
	if s.list != nil {
		return nil, s.list
	}
	return s.Store.Extensions()
}

func (s koStore) Extension(id native.ID) (native.ExtensionRecord, bool, error) {
	if s.get != nil || s.missing {
		return native.ExtensionRecord{}, false, s.get
	}
	return s.Store.Extension(id)
}

func (s koStore) DecideExtension(ctx context.Context, d native.ExtensionDecision) (native.ExtensionResult, error) {
	if s.decide != nil {
		return native.ExtensionResult{}, s.decide
	}
	return s.Store.DecideExtension(ctx, d)
}

// Without the system process an extension is still proposed; nothing starts.
// While the index builds, both routes answer 503.
func TestKnowledgeExtensionWithoutTheProcessAndWhileBuilding(t *testing.T) {
	srv, _, err := knowledgeServer(t, nil, WithAuth(), WithKnowledge())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	waitKnowledgeReady(t, srv)
	rec, ext := koPropose(t, srv, koAdmin1, koExtension)
	if rec.Code != http.StatusCreated || ext.VerificationInstance != 0 {
		t.Fatalf("without the process: %d %s", rec.Code, rec.Body.String())
	}

	f := knowledgeReadFixture(t, false)
	if rec, _ := koPropose(t, f.srv, koAdmin1, koExtension); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("propose while building: %d", rec.Code)
	}
	if rec := krServe(f.srv, f.srv.handleKnowledgeOntology, kvCarol, http.MethodGet, "/", ""); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ontology while building: %d", rec.Code)
	}
}

// The decision on an extension: every refusal is the BPMN error, every failure
// fails the job.
func TestKnowledgeDecideExtension(t *testing.T) {
	srv := knowledgeOntologyFixture(t)
	st := srv.knowledge.Store()
	_, ext := koPropose(t, srv, koAdmin1, koExtension)
	vars := func(kv ...string) map[string]string {
		m := map[string]string{kvExtension: ext.ID, kvDecision: "verified", taskCompleterVar: "usr_admin2"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	refused := func(err error) bool {
		var be *job.BPMNError
		return errors.As(err, &be) && be.Code == knowledgeVerifierRefused
	}
	boom := errors.New("disk")
	for name, c := range map[string]struct {
		vars    map[string]string
		st      koStore
		refused bool
	}{
		"not an id":    {vars(kvExtension, "nope"), koStore{Store: st}, false},
		"disputed":     {vars(kvDecision, "disputed"), koStore{Store: st}, true},
		"store":        {vars(), koStore{Store: st, get: boom}, false},
		"gone":         {vars(), koStore{Store: st, missing: true}, false},
		"nobody":       {vars(taskCompleterVar, ""), koStore{Store: st}, true},
		"proposer":     {vars(taskCompleterVar, "usr_admin1"), koStore{Store: st}, true},
		"no account":   {vars(taskCompleterVar, "usr_nobody"), koStore{Store: st}, true},
		"no admin":     {vars(taskCompleterVar, "usr_carol"), koStore{Store: st}, true},
		"record fails": {vars(), koStore{Store: st, decide: boom}, false},
	} {
		err := srv.decideExtension(context.Background(), c.vars, job.Job{Key: 7}, c.st)
		if refused(err) != c.refused || (!c.refused && !errors.Is(err, errKnowledgeVerify)) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if srv.vocabulary().Version() != "1.0" {
		t.Fatal("a failed decision applied the extension")
	}

	// A run that recorded the decision but died before applying it: the retry
	// finds the record by the job's key and applies it.
	id, _ := native.ParseID(ext.ID)
	if _, err := st.DecideExtension(context.Background(), native.ExtensionDecision{
		ID: id, Verdict: native.ExtensionVerified, By: "usr_admin2", ProcessInstanceKey: "0", JobKey: "8",
	}); err != nil {
		t.Fatal(err)
	}
	if err := srv.decideExtension(context.Background(), vars(), job.Job{Key: 8}, koStore{Store: st}); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if srv.vocabulary().Version() != "1.1" {
		t.Fatalf("after the retry: %s", srv.vocabulary().Version())
	}
	// Run once more, it changes nothing.
	if err := srv.decideExtension(context.Background(), vars(), job.Job{Key: 8}, koStore{Store: st}); err != nil || srv.vocabulary().Version() != "1.1" {
		t.Fatalf("second retry: %v %s", err, srv.vocabulary().Version())
	}

	// A second proposal of the same namespace no longer applies once the first is in.
	_, dup := koPropose(t, srv, koAdmin1, `{"namespaces":[{"name":"beta","candidateGroups":["g"]}]}`)
	_, dup2 := koPropose(t, srv, koAdmin1, `{"namespaces":[{"name":"beta","candidateGroups":["h"]}]}`)
	if err := srv.decideExtension(context.Background(), vars(kvExtension, dup.ID), job.Job{Key: 9}, koStore{Store: st}); err != nil {
		t.Fatalf("beta: %v", err)
	}
	if err := srv.decideExtension(context.Background(), vars(kvExtension, dup2.ID), job.Job{Key: 10}, koStore{Store: st}); !refused(err) {
		t.Fatalf("beta again: %v", err)
	}

	// The accounts cannot be read.
	srv.users = brokenStore(newUserStore(filepath.Join(t.TempDir(), "users")))
	if err := srv.decideExtension(context.Background(), vars(kvExtension, dup2.ID), job.Job{Key: 11}, koStore{Store: st}); !errors.Is(err, errKnowledgeVerify) || refused(err) {
		t.Fatalf("accounts: %v", err)
	}
}

// A recorded verification whose declaration does not apply fails the job.
func TestKnowledgeDecideExtensionThatCannotApply(t *testing.T) {
	srv := knowledgeOntologyFixture(t)
	st := srv.knowledge.Store()
	prop, err := st.ProposeExtension(context.Background(), native.ExtensionProposal{Declaration: []byte(`{`), ProposedBy: "usr_admin1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DecideExtension(context.Background(), native.ExtensionDecision{ID: prop.Record.ID, Verdict: native.ExtensionVerified, By: "usr_admin2", ProcessInstanceKey: "0", JobKey: "5"}); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{kvExtension: prop.Record.ID.String(), kvDecision: "verified", taskCompleterVar: "usr_admin2"}
	if err := srv.decideExtension(context.Background(), vars, job.Job{Key: 5}, koStore{Store: st}); !errors.Is(err, errKnowledgeVerify) {
		t.Fatalf("apply: %v", err)
	}
}

// The job handler sends an extension's job to the extension's decision.
func TestKnowledgeVerifyDispatchesExtensions(t *testing.T) {
	srv := knowledgeOntologyFixture(t)
	_, ext := koPropose(t, srv, koAdmin1, koExtension)
	task := kvTask(t, srv, ext.VerificationInstance)
	var ei uint64
	srv.do(func() {
		if jv, ok, err := srv.store.GetJob(task); err == nil && ok {
			ei = jv.ElementInstanceKey
		}
	})
	// The user task's scope has the extension's id and no decision yet.
	err := srv.knowledgeVerify(context.Background(), srv.store, job.Job{Key: 1, ProcessInstanceKey: ext.VerificationInstance, ElementInstanceKey: ei}, srv.knowledge.Store())
	var be *job.BPMNError
	if !errors.As(err, &be) || !strings.Contains(be.Message, "verified or rejected") {
		t.Fatalf("dispatch: %v", err)
	}
}

// The vocabulary is rebuilt from the verified extensions in order, and a store
// whose extensions do not rebuild one stops the engine's start.
func TestKnowledgeVocabularyRebuild(t *testing.T) {
	decl, err := ontology.Extension{Namespaces: []ontology.Namespace{{Name: "acme", CandidateGroups: []string{"g"}}}}.Declaration()
	if err != nil {
		t.Fatal(err)
	}
	decl2, _ := ontology.Extension{Namespaces: []ontology.Namespace{{Name: "beta", CandidateGroups: []string{"g"}}}}.Declaration()
	ok := native.ExtensionRecord{Declaration: decl, ProposedBy: "a", DecidedBy: "b", Status: native.ExtensionVerified, Installation: 1}
	two := native.ExtensionRecord{Declaration: decl2, ProposedBy: "a", DecidedBy: "b", Status: native.ExtensionVerified, Installation: 2}
	rejected := native.ExtensionRecord{Declaration: []byte("{"), Status: native.ExtensionRejected}
	if v, err := buildVocabulary([]native.ExtensionRecord{two, rejected, ok}); err != nil || v.Version() != "1.2" {
		t.Fatalf("in order: %v %v", v, err)
	}
	if _, err := buildVocabulary([]native.ExtensionRecord{two}); err == nil {
		t.Fatal("a gap was accepted")
	}
	self := ok
	self.DecidedBy = "a"
	if _, err := buildVocabulary([]native.ExtensionRecord{self}); err == nil {
		t.Fatal("a self-verified extension was applied")
	}
	broken := ok
	broken.Declaration = []byte("{")
	if _, err := buildVocabulary([]native.ExtensionRecord{broken}); err == nil {
		t.Fatal("an unreadable declaration was applied")
	}
	srv := &Server{}
	if err := srv.loadVocabulary(koStore{list: errors.New("disk")}); err == nil {
		t.Fatal("an unreadable store loaded")
	}

	// A store holding a verified extension that does not apply.
	_, _, err = knowledgeServer(t, func(dir string) {
		st, err := native.Open(filepath.Join(dir, knowledgeDir))
		if err != nil {
			t.Fatal(err)
		}
		defer st.Close()
		p, err := st.ProposeExtension(context.Background(), native.ExtensionProposal{Declaration: []byte("{"), ProposedBy: "a"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.DecideExtension(context.Background(), native.ExtensionDecision{ID: p.Record.ID, Verdict: native.ExtensionVerified, By: "b"}); err != nil {
			t.Fatal(err)
		}
	}, WithAuth(), WithKnowledge())
	if err == nil || !strings.Contains(err.Error(), "ontology's extensions") {
		t.Fatalf("start with a broken extension: %v", err)
	}
}
