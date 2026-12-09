package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/taskfolder"
	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/job"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// The people of the verification tests: alice proposes, carol and erin verify
// (members of knowledge-verifiers), frank verifies but may not see the application.
var (
	kvAlice = &httpapi.Principal{UserID: "usr_alice", Username: "alice", Roles: []string{RoleModeler}}
	kvCarol = &httpapi.Principal{UserID: "usr_carol", Username: "carol", Roles: []string{RoleUser}, GroupIDs: []string{"knowledge-verifiers"}}
	kvErin  = &httpapi.Principal{UserID: "usr_erin", Username: "erin", Roles: []string{RoleUser}, GroupIDs: []string{"knowledge-verifiers"}}
	kvFrank = &httpapi.Principal{UserID: "usr_frank", Username: "frank", Roles: []string{RoleUser}, GroupIDs: []string{"knowledge-verifiers"}}
	// alice's agent, and alice herself in the verifiers' group.
	kvAgent      = &httpapi.Principal{UserID: "usr_alice", Username: "alice", Roles: []string{RoleUser}, GroupIDs: []string{"knowledge-verifiers"}, ClientID: "agent-7"}
	kvAliceGroup = &httpapi.Principal{UserID: "usr_alice", Username: "alice", Roles: []string{RoleModeler}, GroupIDs: []string{"knowledge-verifiers"}}
)

// knowledgeVerifyFixture is a server with authentication, the knowledge engine and
// the system processes, failed jobs retried at once, the people above, and the
// orders application: alice edits it, carol and erin view it.
func knowledgeVerifyFixture(t *testing.T, opts ...Option) *Server {
	t.Helper()
	srv, _, err := knowledgeServer(t, nil, append([]Option{WithAuth(), WithKnowledge(), WithSystemProcesses(), WithJobRetryBackoff(nil)}, opts...)...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(srv.Close)
	waitKnowledgeReady(t, srv)
	for _, p := range []*httpapi.Principal{kvAlice, kvCarol, kvErin, kvFrank} {
		if err := srv.users.Save(User{ID: p.UserID, Username: p.Username, Source: SourceLocal, CreatedAt: 1, UpdatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.groups.Save(group{ID: "knowledge-verifiers", Name: "Knowledge verifiers", Members: []string{"usr_carol", "usr_erin", "usr_frank", "usr_alice"}, CreatedAt: 1, UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := srv.projects.Save(project{ID: "p-orders", Key: "orders", Name: "Orders", OwnerID: "usr_owner", Visibility: VisibilityShared, CreatedAt: 1, UpdatedAt: 1,
		Members: []projectMember{
			{Ref: principalRef{Type: PrincipalTypeUser, ID: "usr_alice"}, Role: ScopeRoleEditor},
			{Ref: principalRef{Type: PrincipalTypeUser, ID: "usr_carol"}, Role: ScopeRoleViewer},
			{Ref: principalRef{Type: PrincipalTypeUser, ID: "usr_erin"}, Role: ScopeRoleViewer},
		}}); err != nil {
		t.Fatal(err)
	}
	return srv
}

// kvPropose proposes a label for a new policy in orders as p, and answers the
// statement's id and its verification instance.
func kvPropose(t *testing.T, srv *Server, p *httpapi.Principal) (native.ID, uint64) {
	t.Helper()
	rec := krServe(srv, srv.handleKnowledgeProposal, p, http.MethodPost, "/api/v1/knowledge/proposals",
		`{"mint":"policy","predicate":"governs","object":"process:orders/Approve","container":"application:orders"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body.String())
	}
	var got writeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.VerificationInstance == 0 {
		t.Fatalf("no verification started: %s", rec.Body.String())
	}
	id, _ := native.ParseID(got.ID)
	return id, got.VerificationInstance
}

// kvTask is the open verification task of instance inst, or 0.
func kvTask(t *testing.T, srv *Server, inst uint64) uint64 {
	t.Helper()
	var key uint64
	if _, err := srv.visitOpenTasks(0, false, func(jobKey uint64, tr taskResp, _ taskfolder.Task) bool {
		if tr.ProcessInstanceKey == inst {
			key = jobKey
			return false
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	return key
}

// kvComplete completes the task as p with decision, and answers the status.
func kvComplete(t *testing.T, srv *Server, p *httpapi.Principal, task uint64, decision string) int {
	t.Helper()
	r := kvRequest(p, task, `{"variables":{"entscheidung":"`+decision+`","begruendung":"looked at it"}}`)
	rec := httptest.NewRecorder()
	srv.handleCompleteTask(rec, r)
	return rec.Code
}

// kvRequest is a task completion request for task as p.
func kvRequest(p *httpapi.Principal, task uint64, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/"+strconv.FormatUint(task, 10)+"/complete", strings.NewReader(body))
	r = r.WithContext(httpapi.WithPrincipal(r.Context(), p))
	r.SetPathValue("key", strconv.FormatUint(task, 10))
	return r
}

// kvVerifiedOnly reports whether a verifiedOnly walk from policy along governs
// reaches anything for p.
func kvVerifiedOnly(t *testing.T, srv *Server, p *httpapi.Principal, policy string) bool {
	t.Helper()
	rec := krServe(srv, srv.handleKnowledgeQuery, p, http.MethodPost, "/api/v1/knowledge/query",
		`{"start":["`+policy+`"],"steps":[{"edges":["governs"],"direction":"out","depth":1}],"verification":"verifiedOnly"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("query: %d %s", rec.Code, rec.Body.String())
	}
	ids, _ := krNodes(t, rec)
	return len(ids) > 0
}

// The §6 path: a proposal starts the verification, a person in the predicate's
// group decides it, the decision is recorded with who and which instance decided,
// and a verifiedOnly query now includes it.
func TestKnowledgeProposalIsVerifiedThroughTheTask(t *testing.T) {
	srv := knowledgeVerifyFixture(t)
	id, inst := kvPropose(t, srv, kvAlice)
	task := kvTask(t, srv, inst)
	if task == 0 {
		t.Fatal("no verification task")
	}
	if code := kvComplete(t, srv, kvCarol, task, "verified"); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("complete: %d", code)
	}
	a, _, _ := srv.knowledge.Store().Get(id)
	if a.Verification != native.VerificationVerified {
		t.Fatalf("verification %v", a.Verification)
	}
	recs, err := srv.knowledge.Store().Verifications(id)
	if err != nil || len(recs) != 1 || recs[0].By != "usr_carol" || recs[0].ProcessInstanceKey != strconv.FormatUint(inst, 10) || recs[0].Reason != "looked at it" {
		t.Fatalf("records: %+v %v", recs, err)
	}
	if kvTask(t, srv, inst) != 0 {
		t.Fatal("the task is still open")
	}
	if !kvVerifiedOnly(t, srv, kvCarol, a.Subject) {
		t.Fatal("a verified statement is missing from a verifiedOnly query")
	}
}

// A rejected proposal stays in history and is never in a verifiedOnly answer.
func TestKnowledgeRejectedProposalIsNeverAFact(t *testing.T) {
	srv := knowledgeVerifyFixture(t)
	id, inst := kvPropose(t, srv, kvAlice)
	kvComplete(t, srv, kvCarol, kvTask(t, srv, inst), "rejected")
	a, found, _ := srv.knowledge.Store().Get(id)
	if !found || a.Verification != native.VerificationRejected {
		t.Fatalf("rejected: %v %v", found, a.Verification)
	}
	if kvVerifiedOnly(t, srv, kvCarol, a.Subject) {
		t.Fatal("a rejected statement is in a verifiedOnly answer")
	}
	if code := kwRead(srv, kvCarol, id.String()); code != http.StatusOK {
		t.Fatalf("the history: %d", code)
	}
}

// Separation of duties: the author, the person an agent acted for, and someone who
// may not see the statement do not decide it. Each raises the BPMN error, the task
// comes back, and nothing is recorded until a permitted person decides.
func TestKnowledgeVerifierMustBeSomeoneElseWhoMaySeeIt(t *testing.T) {
	srv := knowledgeVerifyFixture(t)
	id, inst := kvPropose(t, srv, kvAliceGroup)
	for _, p := range []*httpapi.Principal{kvAliceGroup, kvFrank} {
		task := kvTask(t, srv, inst)
		if code := kvComplete(t, srv, p, task, "verified"); code >= 300 {
			t.Fatalf("%s completes: %d", p.UserID, code)
		}
		if next := kvTask(t, srv, inst); next == 0 || next == task {
			t.Fatalf("%s: the task did not come back (%d, was %d)", p.UserID, next, task)
		}
		if recs, _ := srv.knowledge.Store().Verifications(id); len(recs) != 0 {
			t.Fatalf("%s's decision was recorded: %+v", p.UserID, recs)
		}
	}
	kvComplete(t, srv, kvErin, kvTask(t, srv, inst), "disputed")
	a, _, _ := srv.knowledge.Store().Get(id)
	if a.Verification != native.VerificationDisputed {
		t.Fatalf("after erin: %v", a.Verification)
	}

	// An agent's proposal: the person it acted for may not verify it either.
	id, inst = kvPropose(t, srv, kvAgent)
	kvComplete(t, srv, kvAliceGroup, kvTask(t, srv, inst), "verified")
	if recs, _ := srv.knowledge.Store().Verifications(id); len(recs) != 0 {
		t.Fatalf("the person acted for verified: %+v", recs)
	}
}

// An agent never verifies: its completion of a verification task is refused before
// anything happens, and audited.
func TestKnowledgeAnAgentCannotVerify(t *testing.T) {
	srv := knowledgeVerifyFixture(t)
	_, inst := kvPropose(t, srv, kvAlice)
	sink := captureAuditLog(t)
	agent := &httpapi.Principal{UserID: "usr_carol", Username: "carol", Roles: []string{RoleUser}, GroupIDs: []string{"knowledge-verifiers"}, ClientID: "agent-9"}
	task := kvTask(t, srv, inst)
	if code := kvComplete(t, srv, agent, task, "verified"); code != http.StatusForbidden {
		t.Fatalf("an agent completes: %d", code)
	}
	if kvTask(t, srv, inst) != task {
		t.Fatal("the task moved")
	}
	if lines := auditLines(t, sink, "knowledge.refused"); len(lines) != 1 || lines[0]["reason"] != "agent_verifies" {
		t.Fatalf("audit: %v", lines)
	}
	// An agent completing any other task is not this guard's business.
	if srv.refuseAgentVerification(httptest.NewRecorder(), kvRequest(agent, 1, ""), 1) {
		t.Fatal("a task that is not a verification was refused")
	}
}

// kvFlaky records the verification and then fails once, as a crash between the
// store write and the job completion would.
type kvFlaky struct {
	*native.Store
	mu     sync.Mutex
	failed bool
}

func (f *kvFlaky) RecordVerification(ctx context.Context, w native.VerificationWrite) (native.VerificationResult, error) {
	res, err := f.Store.RecordVerification(ctx, w)
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil && !f.failed {
		f.failed = true
		return native.VerificationResult{}, errors.New("killed after the write")
	}
	return res, err
}

// §6 "verification retry": a run that dies after the write is run again, finds its
// record by the job's key, and completes. There is exactly one record.
func TestKnowledgeVerificationRetryWritesOnce(t *testing.T) {
	srv := knowledgeVerifyFixture(t)
	flaky := &kvFlaky{Store: srv.knowledge.Store()}
	srv.jobRunner.HandleOffLoop(compiler.KnowledgeVerifyJobTypeIndex, func(rd state.Reader) job.CompletingHandler {
		return func(j job.Job) (job.Completion, error) {
			return job.Completion{}, srv.knowledgeVerify(context.Background(), rd, j, flaky)
		}
	})
	id, inst := kvPropose(t, srv, kvAlice)
	kvComplete(t, srv, kvCarol, kvTask(t, srv, inst), "verified")
	if err := srv.drive(); err != nil {
		t.Fatal(err)
	}
	recs, _ := srv.knowledge.Store().Verifications(id)
	if !flaky.failed || len(recs) != 1 {
		t.Fatalf("failed once %v, records %+v", flaky.failed, recs)
	}
	a, _, _ := srv.knowledge.Store().Get(id)
	if a.Verification != native.VerificationVerified {
		t.Fatalf("after the retry: %v", a.Verification)
	}
}

// What cannot be decided at all fails the job, so an operator sees an incident.
func TestKnowledgeVerifyFailsWhatItCannotDecide(t *testing.T) {
	srv := knowledgeVerifyFixture(t)
	_, inst := kvPropose(t, srv, kvAlice)
	task := kvTask(t, srv, inst)
	var ei uint64
	srv.do(func() {
		if jv, ok, err := srv.store.GetJob(task); err == nil && ok {
			ei = jv.ElementInstanceKey
		}
	})
	rd := srv.store
	j := job.Job{Key: 1, ProcessInstanceKey: inst, ElementInstanceKey: ei}
	if err := srv.knowledgeVerify(context.Background(), rd, j, nil); !errors.Is(err, errKnowledgeVerify) {
		t.Fatalf("engine off: %v", err)
	}
	if err := srv.knowledgeVerify(context.Background(), rd, job.Job{ElementInstanceKey: 999999}, srv.knowledge.Store()); !errors.Is(err, errKnowledgeVerify) {
		t.Fatalf("no element: %v", err)
	}
	// The user task's own scope has no decision yet: refused, not failed.
	err := srv.knowledgeVerify(context.Background(), rd, j, srv.knowledge.Store())
	var be *job.BPMNError
	if !errors.As(err, &be) || be.Code != knowledgeVerifierRefused {
		t.Fatalf("no decision: %v", err)
	}
	if srv.knowledgeStore() == nil || (&Server{}).knowledgeStore() != nil {
		t.Fatal("knowledgeStore")
	}
}

// The process exists only with the engine.
func TestKnowledgeVerificationProcessOnlyWithTheEngine(t *testing.T) {
	off, _, err := knowledgeServer(t, nil, WithAuth(), WithSystemProcesses())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(off.Close)
	var deployed bool
	off.do(func() { deployed = off.latestDeploymentOf(knowledgeVerifyProcess) != nil })
	if deployed {
		t.Fatal("deployed without --knowledge")
	}
	if _, err := off.startKnowledgeVerification(native.Assertion{Predicate: "label"}); err == nil {
		t.Fatal("started without the process")
	}
	if _, err := off.startKnowledgeVerification(native.Assertion{Predicate: "nope"}); err == nil {
		t.Fatal("an undeclared predicate has no verifiers")
	}
}

// kvReader fails what it is told to and otherwise reads the store.
type kvReader struct {
	state.Reader
	elementErr, varsErr error
	foreign             bool
}

func (r kvReader) GetElementInstance(key uint64) (*model.ElementInstanceValue, bool, error) {
	if r.elementErr != nil {
		return nil, false, r.elementErr
	}
	ei, ok, err := r.Reader.GetElementInstance(key)
	if r.foreign && ok {
		c := *ei
		c.ProcessDefKey = 0
		return &c, ok, err
	}
	return ei, ok, err
}

func (r kvReader) VariablesOfScope(scope uint64, fn func(*model.VariableValue) error) error {
	if r.varsErr != nil {
		return r.varsErr
	}
	return r.Reader.VariablesOfScope(scope, fn)
}

// kvRecords is a store double for the decision.
type kvRecords struct {
	a        native.Assertion
	found    bool
	get, rec error
}

func (k kvRecords) Get(native.ID) (native.Assertion, bool, error) { return k.a, k.found, k.get }

func (k kvRecords) RecordVerification(context.Context, native.VerificationWrite) (native.VerificationResult, error) {
	return native.VerificationResult{}, k.rec
}

// Reading the job: an unreadable element or scope, and a process that is not the
// system's, fail the job.
func TestKnowledgeVerifyReadsOnlyTheSystemProcess(t *testing.T) {
	srv := knowledgeVerifyFixture(t)
	_, inst := kvPropose(t, srv, kvAlice)
	task := kvTask(t, srv, inst)
	var ei uint64
	srv.do(func() {
		if jv, ok, err := srv.store.GetJob(task); err == nil && ok {
			ei = jv.ElementInstanceKey
		}
	})
	j := job.Job{Key: task, ProcessInstanceKey: inst, ElementInstanceKey: ei}
	boom := errors.New("disk")
	for name, rd := range map[string]kvReader{
		"element":   {Reader: srv.store, elementErr: boom},
		"variables": {Reader: srv.store, varsErr: boom},
		"foreign":   {Reader: srv.store, foreign: true},
	} {
		if err := srv.knowledgeVerify(context.Background(), rd, j, srv.knowledge.Store()); !errors.Is(err, errKnowledgeVerify) {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// The decision: every refusal is the BPMN error, every failure fails the job.
func TestKnowledgeDecideVerification(t *testing.T) {
	srv := knowledgeVerifyFixture(t)
	id, _ := kvPropose(t, srv, kvAlice)
	stored, _, _ := srv.knowledge.Store().Get(id)
	boom := errors.New("disk")
	ok := kvRecords{a: stored, found: true}
	vars := func(kv ...string) map[string]string {
		m := map[string]string{kvAssertion: id.String(), kvDecision: "verified", taskCompleterVar: "usr_carol"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	refused := func(err error) bool {
		var be *job.BPMNError
		return errors.As(err, &be) && be.Code == knowledgeVerifierRefused
	}
	for name, c := range map[string]struct {
		vars    map[string]string
		st      kvRecords
		refused bool
	}{
		"not an id":    {vars(kvAssertion, "nope"), ok, false},
		"no decision":  {vars(kvDecision, "maybe"), ok, true},
		"store":        {vars(), kvRecords{get: boom}, false},
		"gone":         {vars(), kvRecords{}, false},
		"nobody":       {vars(taskCompleterVar, ""), ok, true},
		"author":       {vars(taskCompleterVar, "usr_alice"), ok, true},
		"no account":   {vars(taskCompleterVar, "usr_nobody"), ok, true},
		"record fails": {vars(), kvRecords{a: stored, found: true, rec: boom}, false},
	} {
		err := srv.decideVerification(context.Background(), c.vars, job.Job{Key: 7}, c.st)
		if refused(err) != c.refused || (!c.refused && !errors.Is(err, errKnowledgeVerify)) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// The verifier cannot be judged: the owners' rules or the account store fail.
	srv.knowledgeAuthzOverride = &krRule{failAt: 1}
	if err := srv.decideVerification(context.Background(), vars(), job.Job{Key: 7}, ok); !errors.Is(err, errKnowledgeVerify) || refused(err) {
		t.Fatalf("owners' rules: %v", err)
	}
	srv.knowledgeAuthzOverride = nil
	srv.users = brokenStore(newUserStore(filepath.Join(t.TempDir(), "users")))
	if err := srv.decideVerification(context.Background(), vars(), job.Job{Key: 7}, ok); !errors.Is(err, errKnowledgeVerify) || refused(err) {
		t.Fatalf("accounts: %v", err)
	}
}

// A proposed literal starts its verification too, the text quoted in the task.
func TestKnowledgeLiteralProposalIsVerifiedToo(t *testing.T) {
	srv := knowledgeVerifyFixture(t)
	rec := krServe(srv, srv.handleKnowledgeProposal, kvAlice, http.MethodPost, "/api/v1/knowledge/proposals",
		`{"mint":"policy","predicate":"label","literal":{"type":"string","content":"Four eyes"},"container":"application:orders"}`)
	var got writeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.VerificationInstance == 0 {
		t.Fatalf("literal: %d %s", rec.Code, rec.Body.String())
	}
	var text string
	srv.do(func() {
		_ = srv.store.VariablesOfScope(got.VerificationInstance, func(v *model.VariableValue) error {
			if v.Name == kvStatement {
				text = v.Text
			}
			return nil
		})
	})
	if !strings.HasSuffix(text, ` label "Four eyes"`) {
		t.Fatalf("the task shows %q", text)
	}
}
