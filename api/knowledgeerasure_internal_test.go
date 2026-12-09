package api

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/knowledge/ontology"
	"github.com/pblumer/atlas/api/vault"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/wal"
)

// Erasure of the knowledge engine's personal data (AKE10 PR 13, ADR-0587 §7): a
// value of a personal-data predicate is enciphered under its data subject's key,
// and destroying the key erases it in the store, on reopen and in the index, and
// nothing of anyone else.

var keAdmin = &httpapi.Principal{UserID: "usr_admin", Roles: []string{RoleAdmin}}

// keOpen opens a server with the knowledge engine and the system processes over
// dir, and answers it with a function that stops it as a crash would leave it:
// nothing flushed beyond what the stores made durable.
func keOpen(t *testing.T, dir string, opts ...Option) (*Server, func()) {
	t.Helper()
	t.Setenv("ATLAS_ADMIN_USERNAME", "admin")
	t.Setenv("ATLAS_ADMIN_PASSWORD", "admin-password-1")
	log, err := wal.Open(wal.Options{Dir: filepath.Join(dir, "wal")})
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatal(err)
	}
	proc := engine.New(1, log, store, nil)
	if err := proc.Recover(); err != nil {
		t.Fatal(err)
	}
	srv, err := New(proc, store, dir, append([]Option{WithAuth(), WithKnowledge(), WithSystemProcesses(), WithJobRetryBackoff(nil)}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	waitKnowledgeReady(t, srv)
	var stopped bool
	stop := func() {
		if !stopped {
			stopped = true
			srv.Close()
			_ = store.Close()
			_ = log.Close()
		}
	}
	t.Cleanup(stop)
	return srv, stop
}

// keFixture is a fresh server in dir with alice editing orders, the verifiers'
// group, and a verified extension declaring hr.contact personal data.
func keFixture(t *testing.T, dir string, opts ...Option) (*Server, func()) {
	t.Helper()
	srv, stop := keOpen(t, dir, opts...)
	for _, p := range []*httpapi.Principal{kvAlice, kvCarol} {
		if err := srv.users.Save(User{ID: p.UserID, Username: p.Username, Source: SourceLocal, CreatedAt: 1, UpdatedAt: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := srv.groups.Save(group{ID: "knowledge-verifiers", Name: "Knowledge verifiers", Members: []string{"usr_carol"}, CreatedAt: 1, UpdatedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := srv.projects.Save(project{ID: "p-orders", Key: "orders", Name: "Orders", OwnerID: "usr_owner", Visibility: VisibilityShared, CreatedAt: 1, UpdatedAt: 1,
		Members: []projectMember{{Ref: principalRef{Type: PrincipalTypeUser, ID: "usr_alice"}, Role: ScopeRoleEditor}}}); err != nil {
		t.Fatal(err)
	}
	keInstall(t, srv)
	return srv, stop
}

// keInstall verifies an extension declaring hr.contact, personal data, on policies.
func keInstall(t *testing.T, srv *Server) {
	t.Helper()
	decl, err := ontology.Extension{
		Namespaces: []ontology.Namespace{{Name: "hr", CandidateGroups: []string{"knowledge-verifiers"}}},
		Predicates: []ontology.Predicate{{Name: "hr.contact", Namespace: "hr", Subjects: []string{"policy"},
			Literal: ontology.String, Cardinality: graphmodel.Many, PersonalData: true}},
	}.Declaration()
	if err != nil {
		t.Fatal(err)
	}
	st := srv.knowledge.Store()
	ctx := context.Background()
	res, err := st.ProposeExtension(ctx, native.ExtensionProposal{Declaration: decl, ProposedBy: "usr_admin"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.DecideExtension(ctx, native.ExtensionDecision{ID: res.Record.ID, Verdict: native.ExtensionVerified, By: "usr_admin2"}); err != nil {
		t.Fatal(err)
	}
	if err := srv.loadVocabulary(st); err != nil {
		t.Fatal(err)
	}
}

// keWrite asserts body as alice, with an Idempotency-Key when key is set.
func keWrite(srv *Server, h http.HandlerFunc, body, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/assertions", strings.NewReader(body))
	r = r.WithContext(httpapi.WithPrincipal(r.Context(), kvAlice))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	rec := httptest.NewRecorder()
	h(rec, r)
	return rec
}

func keMust(t *testing.T, srv *Server, body string) writeResponse {
	t.Helper()
	rec := keWrite(srv, srv.handleKnowledgeAssert, body, "")
	var got writeResponse
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
		t.Fatalf("write %s: %d %s", body, rec.Code, rec.Body.String())
	}
	return got
}

// keContact is the statement that subject's contact is name.
func keContact(policy, subject, name, supersedes string) string {
	body := `{"subject":"` + policy + `","predicate":"hr.contact","literal":{"type":"string","content":"` + name + `"}`
	if subject != "" {
		body += `,"dataSubject":"` + subject + `"`
	}
	if supersedes != "" {
		body += `,"supersedes":"` + supersedes + `"`
	}
	return body + "}"
}

// keRead is the point read of id as alice.
func keRead(t *testing.T, srv *Server, id string) (int, statementView) {
	t.Helper()
	rec := krServe(srv, srv.handleKnowledgeAssertion, kvAlice, http.MethodGet, "/api/v1/knowledge/assertions/"+id, "", id)
	var v statementView
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, v
}

// keErase erases subject through the personal-data route.
func keErase(t *testing.T, srv *Server, subject string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodDelete, "/api/v1/personal-data/"+subject, nil)
	r = r.WithContext(httpapi.WithPrincipal(r.Context(), keAdmin))
	r.SetPathValue("subject", subject)
	rec := httptest.NewRecorder()
	srv.handleEraseDataSubject(rec, r)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"erased":true`) {
		t.Fatalf("erase %s: %d %s", subject, rec.Code, rec.Body.String())
	}
}

// keGone reports a read of an erased statement: no value, and marked erased, or
// purged once the purge the erasure asked for has run.
func keGone(v statementView) bool {
	return v.Literal == nil && v.Object == "" && (v.Erased || v.Purged)
}

// keIndexed reports whether the index holds the statement id as a node.
func keIndexed(t *testing.T, srv *Server, id string) bool {
	t.Helper()
	nid, _ := native.ParseID(id)
	gid, _ := nid.Assertion()
	pin, err := srv.knowledge.Index().Pin()
	if err != nil {
		t.Fatal(err)
	}
	_, ok := pin.Lookup(gid)
	return ok
}

// The whole of it, and the §6 recovery row: written enciphered, read deciphered,
// erased by the person's key, unreadable after a crash and reopen, the index
// without the erased statements' edges, and the other person's data untouched.
func TestKnowledgePersonalDataIsErasedByTheSubjectsKey(t *testing.T) {
	dir := t.TempDir()
	srv, stop := keFixture(t, dir)
	label := keMust(t, srv, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"Four eyes"},"container":"application:orders"}`)
	policy := label.Subject

	// A personal value names its data subject, and only a personal value does.
	for body, code := range map[string]string{
		keContact(policy, "", "Ida", ""):     "data_subject_required",
		keContact(policy, " P-1", "Ida", ""): "data_subject_required",
		`{"subject":"` + policy + `","predicate":"governs","object":"process:orders/Approve","dataSubject":"P-1"}`: "invalid_statement",
	} {
		if rec := keWrite(srv, srv.handleKnowledgeAssert, body, ""); rec.Code != http.StatusUnprocessableEntity || kwCode(t, rec) != code ||
			!strings.Contains(rec.Body.String(), "data") {
			t.Errorf("%s: %d %s, want %s", body, rec.Code, rec.Body.String(), code)
		}
	}

	ida := keMust(t, srv, keContact(policy, "P-1", "Ida", ""))
	idaNew := keMust(t, srv, keContact(policy, "P-1", "Ida Muster", ida.ID))
	jon := keMust(t, srv, keContact(policy, "P-2", "Jon", ""))

	// The store holds no plaintext, and no plain digest of it either.
	nid, _ := native.ParseID(ida.ID)
	raw, _, err := srv.knowledge.Store().Get(nid)
	if err != nil || strings.Contains(raw.Object, "Ida") || !vault.IsEnciphered(raw.Object) {
		t.Fatalf("stored %q %v", raw.Object, err)
	}
	plain := raw
	plain.Object, plain.ContentDigest = "Ida", ""
	if raw.ContentDigest == plain.PlainDigest() {
		t.Fatal("the stored digest is a plain hash of the value")
	}

	// A retry with the same key finds the first write by its keyed digest.
	first := keWrite(srv, srv.handleKnowledgeAssert, keContact(policy, "P-3", "Eve", ""), "k1")
	again := keWrite(srv, srv.handleKnowledgeAssert, keContact(policy, "P-3", "Eve", ""), "k1")
	if first.Code != http.StatusCreated || again.Code != http.StatusOK {
		t.Fatalf("idempotent retry: %d, %d %s", first.Code, again.Code, again.Body.String())
	}

	// A value that is not personal reads as it was written, naming nobody.
	if code, v := keRead(t, srv, label.ID); code != http.StatusOK || v.Literal == nil || v.Literal.Content != "Four eyes" || v.DataSubject != "" {
		t.Fatalf("label: %d %+v", code, v)
	}
	// Read deciphered, naming the person.
	if code, v := keRead(t, srv, ida.ID); code != http.StatusOK || v.Literal == nil || v.Literal.Content != "Ida" || v.DataSubject != "P-1" || v.Erased {
		t.Fatalf("read: %d %+v", code, v)
	}
	if err := srv.knowledge.Index().Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !keIndexed(t, srv, idaNew.ID) {
		t.Fatal("the supersedes edge was never indexed")
	}

	keErase(t, srv, "P-1")
	for _, id := range []string{ida.ID, idaNew.ID} {
		if code, v := keRead(t, srv, id); code != http.StatusOK || !keGone(v) || (v.Erased && v.DataSubject != "P-1") {
			t.Fatalf("erased read %s: %d %+v", id, code, v)
		}
	}
	if code, v := keRead(t, srv, jon.ID); code != http.StatusOK || v.Literal == nil || v.Literal.Content != "Jon" {
		t.Fatalf("another person's value: %d %+v", code, v)
	}
	if err := srv.knowledge.Index().Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if keIndexed(t, srv, idaNew.ID) {
		t.Fatal("the index kept the erased statement's edge")
	}

	// Kill and reopen: the store opens, the erased values stay unreadable, the rest
	// reads, and the index is built without the erased statements.
	stop()
	again2, _ := keOpen(t, dir)
	if code, v := keRead(t, again2, idaNew.ID); code != http.StatusOK || !keGone(v) {
		t.Fatalf("after reopen, erased: %d %+v", code, v)
	}
	if code, v := keRead(t, again2, jon.ID); code != http.StatusOK || v.Literal == nil || v.Literal.Content != "Jon" {
		t.Fatalf("after reopen, kept: %d %+v", code, v)
	}
	if keIndexed(t, again2, idaNew.ID) {
		t.Fatal("the rebuilt index holds the erased statement")
	}
}

// A proposal of a personal value starts its verification without the value: the
// task text says to read the statement, where it is deciphered for whom may see it.
func TestKnowledgePersonalProposalKeepsTheValueOutOfTheTask(t *testing.T) {
	srv, _ := keFixture(t, t.TempDir())
	policy := keMust(t, srv, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"Four eyes"},"container":"application:orders"}`).Subject
	rec := keWrite(srv, srv.handleKnowledgeProposal, keContact(policy, "P-1", "Ida", ""), "")
	var got writeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.VerificationInstance == 0 {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body.String())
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
	if strings.Contains(text, "Ida") || !strings.Contains(text, "personal data") {
		t.Fatalf("the task shows %q", text)
	}
}

// What cannot be enciphered or opened is refused, never shown or written plain.
func TestKnowledgePersonalDataFailsClosed(t *testing.T) {
	dir := t.TempDir()
	srv, _ := keFixture(t, dir)
	policy := keMust(t, srv, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"Four eyes"},"container":"application:orders"}`).Subject
	ida := keMust(t, srv, keContact(policy, "P-1", "Ida", ""))

	// A data key the vault cannot use: the write is refused, nothing is stored.
	if _, err := srv.vault.Set(vault.DataKeyName("P-9"), "not-a-key"); err != nil {
		t.Fatal(err)
	}
	if rec := keWrite(srv, srv.handleKnowledgeAssert, keContact(policy, "P-9", "Bad", ""), ""); rec.Code != http.StatusInternalServerError {
		t.Fatalf("corrupt key: %d %s", rec.Code, rec.Body.String())
	}
	if rec := keWrite(srv, srv.handleKnowledgeAssert, keContact(policy, "P-x\u0007", "Bad", ""), ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("control character: %d", rec.Code)
	}
	if rec := keWrite(srv, srv.handleKnowledgeAssert, keContact(policy, strings.Repeat("p", maxDataSubject+1), "Bad", ""), ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("too long: %d", rec.Code)
	}
	// A value that opens under no key here is an error, not plaintext.
	jon := keMust(t, srv, keContact(policy, "P-2", "Jon", ""))
	if _, err := srv.vault.Set(vault.DataKeyName("P-2"), "bm90LWEta2V5"); err != nil {
		t.Fatal(err)
	}
	if code, _ := keRead(t, srv, jon.ID); code != http.StatusInternalServerError {
		t.Fatalf("unopenable: %d", code)
	}
	// A personal statement stored plain, which the server never writes, is refused.
	nid, _ := native.ParseID(ida.ID)
	a, _, _ := srv.knowledge.Store().Get(nid)
	a.ID, a.Object, a.ContentDigest, a.IdempotencyKey = native.ID{}, "Ida", "", ""
	res, err := srv.knowledge.Store().Write(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if code, _ := keRead(t, srv, res.Assertion.ID.String()); code != http.StatusInternalServerError {
		t.Fatalf("plain personal statement: %d", code)
	}
	if gone, err := srv.knowledgeErased(res.Assertion); gone || err != nil {
		t.Fatalf("plain statement erased: %v %v", gone, err)
	}
	// A key file the vault cannot read fails the index build.
	keyFile := filepath.Join(dir, "vault", hex.EncodeToString([]byte(vault.DataKeyName("P-1")))+".json")
	if err := os.WriteFile(keyFile, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := srv.knowledge.Index().Rebuild(context.Background()); err == nil {
		t.Fatal("the index built over an unreadable key")
	}
	if _, err := srv.knowledgeErased(native.Assertion{Literal: true, Predicate: "hr.contact", Object: "{}"}); err != nil {
		t.Fatal(err)
	}

	// Without the vault: a personal value cannot be written, nor read, nor told erased.
	srv.vault = nil
	if rec := keWrite(srv, srv.handleKnowledgeAssert, keContact(policy, "P-1", "Ida", ""), ""); rec.Code != http.StatusUnprocessableEntity || kwCode(t, rec) != "vault_disabled" {
		t.Fatalf("no vault, write: %d %s", rec.Code, rec.Body.String())
	}
	if code, _ := keRead(t, srv, ida.ID); code != http.StatusInternalServerError {
		t.Fatalf("no vault, read: %d", code)
	}
	if gone, err := srv.knowledgeErased(native.Assertion{Literal: true, Predicate: "hr.contact", Object: "x"}); gone || err != nil {
		t.Fatalf("no vault, erased: %v %v", gone, err)
	}
}

// An imported personal value is enciphered and erased as an asserted one: the file
// names each line's data subject, a line without one is refused, and the rest of
// the file is written.
func TestKnowledgeImportedPersonalDataIsErasable(t *testing.T) {
	srv, _ := keFixture(t, t.TempDir())
	policy := keMust(t, srv, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"Four eyes"},"container":"application:orders"}`).Subject
	file := `{"item":"c1","subject":"` + policy + `","predicate":"hr.contact","literal":{"type":"string","content":"Ida"},"dataSubject":"P-5"}` + "\n" +
		`{"item":"c2","subject":"` + policy + `","predicate":"hr.contact","literal":{"type":"string","content":"Jon"}}` + "\n"
	rec, got := kiImport(t, srv, keAdmin, file, "?container=application:orders")
	if rec.Code != http.StatusCreated || got.Written != 1 || len(got.Refused) != 1 || got.Refused[0].Code != "data_subject_required" {
		t.Fatalf("import: %d %s", rec.Code, rec.Body.String())
	}
	id, ok, err := srv.knowledge.Store().SourceItem(got.Source, "c1")
	if err != nil || !ok {
		t.Fatalf("c1: %v %v", ok, err)
	}
	if code, v := keRead(t, srv, id.String()); code != http.StatusOK || v.Literal == nil || v.Literal.Content != "Ida" || v.DataSubject != "P-5" {
		t.Fatalf("read: %d %+v", code, v)
	}
	keErase(t, srv, "P-5")
	if code, v := keRead(t, srv, id.String()); code != http.StatusOK || !keGone(v) {
		t.Fatalf("erased: %d %+v", code, v)
	}
}
