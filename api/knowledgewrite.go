package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/knowledge/ontology"
	"github.com/pblumer/atlas/api/objectauth"
	"github.com/pblumer/atlas/logging"
)

// The knowledge engine's governed writes (AKE10 PR 9; ADR-0587 §4, AKE6 §5):
//   - POST /api/v1/knowledge/assertions: a person with modeler asserts a statement.
//     It needs write access to the statement's container and sight of both ends.
//   - POST /api/v1/knowledge/proposals: any signed-in caller, an agent through its
//     token, proposes one. It needs sight of the container and both ends, and counts
//     against the caller's quota.
//
// Both start unverified: verified is reachable only through the verification task
// (ADR-0586 §5, PR 10). Who wrote it, for whom, and how, come from the principal,
// never from the payload; a payload that names any of them is refused and audited.
// The statement is validated against the ontology, committed durably, and only then
// added to the index delta, so the writer's next query sees it.

// knowledgeProvenanceFields are what a payload may not set: the store and the
// principal decide them (ADR-0587 T4).
var knowledgeProvenanceFields = []string{
	"id", "by", "actingFor", "provenance", "verification", "recordedAt",
	"ontologyVersion", "contentDigest", "source", "sourceItem", "idempotencyKey",
}

// knowledgeVocabulary is the built-in vocabulary. Writes are validated against
// [Server.vocabulary], which adds the installation's verified extensions.
var knowledgeVocabulary = ontology.Builtin()

// knowledgeMintID mints a new policy's id. Tests replace it.
var knowledgeMintID = native.NewID

// writeRequest is a statement as a caller writes it.
type writeRequest struct {
	// Mint "policy" makes a new policy the subject; Subject stays empty then.
	Mint       string            `json:"mint,omitempty"`
	Subject    string            `json:"subject,omitempty"`
	Predicate  string            `json:"predicate"`
	Object     string            `json:"object,omitempty"`
	Literal    *literalView      `json:"literal,omitempty"`
	Qualifiers map[string]string `json:"qualifiers,omitempty"`
	// ValidFrom and ValidTo bound when the statement holds in the world. Unstated,
	// both ends are open, so a retried write says exactly what the first one did.
	ValidFrom *time.Time `json:"validFrom,omitempty"`
	ValidTo   *time.Time `json:"validTo,omitempty"`
	// Container files the statement: "application:<key>", or "ungrouped" for the
	// writer's own scope. It defaults to the subject's application, else ungrouped.
	Container  string `json:"container,omitempty"`
	Supersedes string `json:"supersedes,omitempty"`
	// DataSubject names whose personal data the value is, for a predicate the
	// ontology declares personal data, and only for one (ADR-0314).
	DataSubject string `json:"dataSubject,omitempty"`
}

// writeResponse is what a write answers.
type writeResponse struct {
	ID              string `json:"id"`
	Subject         string `json:"subject"`
	Container       string `json:"container"`
	Provenance      string `json:"provenance"`
	Verification    string `json:"verification"`
	OntologyVersion string `json:"ontologyVersion"`
	Created         bool   `json:"created"`
	// VerificationInstance is the verification process a proposal started, when it
	// did (AKE10 PR 10).
	VerificationInstance uint64 `json:"verificationInstance,omitempty"`
}

// knowledgeWriteMode is the one difference between asserting and proposing.
type knowledgeWriteMode struct {
	provenance native.Provenance
	minRole    string // over the container
	quota      bool
}

var (
	knowledgeAssert  = knowledgeWriteMode{provenance: native.ProvenanceAsserted, minRole: ScopeRoleEditor}
	knowledgePropose = knowledgeWriteMode{provenance: native.ProvenanceHypothesized, minRole: ScopeRoleViewer, quota: true}
)

func (s *Server) handleKnowledgeAssert(w http.ResponseWriter, r *http.Request) {
	s.knowledgeWrite(w, r, knowledgeAssert)
}

func (s *Server) handleKnowledgeProposal(w http.ResponseWriter, r *http.Request) {
	s.knowledgeWrite(w, r, knowledgePropose)
}

// knowledgeRefuse answers a refusal and writes its knowledge.refused audit line.
func knowledgeRefuse(w http.ResponseWriter, r *http.Request, status int, code, reason, msg string, attrs ...slog.Attr) {
	auditRefusal(r, logging.KnowledgeRefused, "knowledge write refused",
		knowledgeAuditActor(r, append([]slog.Attr{slog.String("reason", reason), slog.Int("status", status)}, attrs...)...)...)
	if status == http.StatusNotFound {
		httpapi.Error(w, status, "not found")
		return
	}
	knowledgeError(w, status, code, msg)
}

func (s *Server) knowledgeWrite(w http.ResponseWriter, r *http.Request, mode knowledgeWriteMode) {
	p := httpapi.PrincipalFrom(r.Context())
	if p == nil || p.UserID == "" {
		knowledgeRefuse(w, r, http.StatusForbidden, "no_person", "no_person",
			"a statement is written by or for a person; this credential names none")
		return
	}
	if mode == knowledgeAssert && p.ClientID != "" {
		knowledgeRefuse(w, r, http.StatusForbidden, "agents_only_propose", "agent",
			"an agent proposes; asserting is for people (POST /api/v1/knowledge/proposals)")
		return
	}
	req, ok := decodeWriteRequest(w, r, s.budgets().Request)
	if !ok {
		return
	}
	a, ok := s.statementOf(w, r, req)
	if !ok {
		return
	}
	if _, ok := s.knowledgePin(w); !ok {
		return
	}
	s.writeStatement(w, r, p, s.knowledge.Store(), req, a, mode)
}

// knowledgeStatementStore is what a write reads and writes of the native store.
type knowledgeStatementStore interface {
	nativeLive
	Write(ctx context.Context, a native.Assertion, opts ...native.WriteOption) (native.WriteResult, error)
}

// writeStatement checks a and, when every check passes, writes it to st.
func (s *Server) writeStatement(w http.ResponseWriter, r *http.Request, p *httpapi.Principal, st knowledgeStatementStore, req writeRequest, a native.Assertion, mode knowledgeWriteMode) {
	// A retry with the same Idempotency-Key answers the first write; the key is the
	// person's own, so two people's keys never meet.
	if key := r.Header.Get("Idempotency-Key"); key != "" {
		a.IdempotencyKey = strconv.Itoa(len(p.UserID)) + ":" + p.UserID + ":" + key
	}
	a, refusal := s.checkStatement(r.Context(), p, st, req, a, mode, req.Mint != "")
	if refusal != nil {
		refusal.answer(w, r)
		return
	}
	res, err := st.Write(r.Context(), a)
	if refusal := storeRefusal(err, a.IdempotencyKey != ""); refusal != nil {
		refusal.answer(w, r)
		return
	}
	// Durable first, then visible (I2, ADR-0589 §6).
	if res.Created {
		s.knowledge.Index().Assert(res.Assertion)
	}
	// A proposal goes to people for verification. Starting it is after the write: a
	// proposal whose process could not start stays unverified, which is never a fact.
	var inst uint64
	if res.Created && mode.provenance == native.ProvenanceHypothesized {
		if inst, err = s.startKnowledgeVerification(res.Assertion); err != nil {
			logging.Warn(logging.KnowledgeVerificationNotStarted, "a knowledge proposal's verification did not start",
				slog.String("assertion", res.Assertion.ID.String()), slog.String("error", err.Error()))
		}
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	httpapi.JSON(w, status, writeResponse{
		ID: res.Assertion.ID.String(), Subject: res.Assertion.Subject, Container: res.Assertion.Container,
		Provenance: res.Assertion.Provenance.String(), Verification: res.Assertion.Verification.String(),
		OntologyVersion: res.Assertion.OntologyVersion, Created: res.Created, VerificationInstance: inst,
	})
}

// writeRefusal is a write the checks or the store refused: what to answer, and
// for a reason worth a trail, the knowledge.refused audit line.
type writeRefusal struct {
	status            int
	code, reason, msg string
	attrs             []slog.Attr
	retryAfter        time.Duration
}

// answer writes the refusal as the write routes answer it.
func (f *writeRefusal) answer(w http.ResponseWriter, r *http.Request) {
	switch {
	case f.status == http.StatusServiceUnavailable:
		knowledgeFailedClosed(w)
	case f.status == http.StatusInternalServerError:
		httpapi.Error(w, f.status, f.msg)
	case f.reason != "":
		if f.retryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(f.retryAfter.Seconds()))))
		}
		knowledgeRefuse(w, r, f.status, f.code, f.reason, f.msg, f.attrs...)
	default:
		knowledgeError(w, f.status, f.code, f.msg)
	}
}

var (
	refusedUnreadable = &writeRefusal{status: http.StatusInternalServerError, msg: "the knowledge store could not be read"}
	refusedReplaced   = &writeRefusal{status: http.StatusConflict, code: "write_conflict", msg: "the statement it replaces was replaced already"}
)

// checkStatement runs every check of a write on a, in the order that keeps a
// refusal from telling what the writer may not see, and answers the statement
// ready to write: its version, container and provenance set. A new subject, one
// this statement brings into being, has nothing to see yet: it is visible with the
// container this statement is filed into.
func (s *Server) checkStatement(ctx context.Context, p *httpapi.Principal, st knowledgeStatementStore, req writeRequest, a native.Assertion, mode knowledgeWriteMode, newSubject bool) (native.Assertion, *writeRefusal) {
	// Both ends, and the statement replaced, must be visible to the writer.
	var objs []objectauth.Object
	if !newSubject {
		objs = append(objs, endObject(a.Subject))
	}
	if !a.Literal {
		objs = append(objs, endObject(a.Object))
	}
	if !a.Supersedes.IsZero() {
		objs = append(objs, objectauth.Object{Kind: "assertion", ID: a.Supersedes.String()})
	}
	visible, err := see(ctx, s.knowledgeAuthz(), p, objs...)
	if err != nil {
		return a, &writeRefusal{status: http.StatusServiceUnavailable}
	}
	if slices.Contains(visible, false) {
		return a, &writeRefusal{status: http.StatusNotFound, reason: "hidden"}
	}
	if !a.Supersedes.IsZero() {
		old, found, err := st.Get(a.Supersedes)
		switch {
		case err != nil:
			return a, refusedUnreadable
		case !found || old.Subject != a.Subject || old.Predicate != a.Predicate:
			return a, &writeRefusal{status: http.StatusUnprocessableEntity, code: "invalid_statement", msg: "a statement replaces one with the same subject and predicate"}
		}
		_, replaced, err := st.Successor(a.Supersedes)
		switch {
		case err != nil:
			return a, refusedUnreadable
		case replaced:
			return a, refusedReplaced
		}
	}

	// Validated only now: a cardinality refusal tells whether the subject already has
	// such a statement, which is for those who may see it.
	version, err := s.vocabulary().Validate(ontology.Statement{
		Subject: a.Subject, Predicate: a.Predicate, Object: a.Object,
		Literal: a.Literal, LiteralType: a.LiteralType, Qualifiers: a.Qualifiers,
	}, liveCounter(st, a.Supersedes, a.IdempotencyKey))
	if err != nil {
		if errors.Is(err, errKnowledgeStore) {
			return a, refusedUnreadable
		}
		return a, &writeRefusal{status: http.StatusUnprocessableEntity, code: "invalid_statement", reason: "ontology", msg: err.Error(),
			attrs: []slog.Attr{slog.String("predicate", a.Predicate)}}
	}
	a.OntologyVersion = version
	if refusal := s.checkDataSubject(req, a); refusal != nil {
		return a, refusal
	}

	container, status := s.knowledgeContainer(p, st, req, a, mode)
	switch status {
	case 0:
	case http.StatusInternalServerError:
		return a, refusedUnreadable
	default:
		return a, &writeRefusal{status: status, code: "container_not_writable", reason: "container",
			msg: "you may not file a statement into that container", attrs: []slog.Attr{slog.String("container", container)}}
	}
	a.Container = container

	if mode.quota {
		if ok, retry := s.knowledgeQuota().Admit(p.UserID); !ok {
			return a, &writeRefusal{status: http.StatusTooManyRequests, code: "proposal_quota", reason: "quota",
				msg: "the proposal quota is used up; try again later", retryAfter: retry}
		}
	}

	a.Provenance, a.Verification = mode.provenance, native.VerificationUnverified
	a.By, a.ActingFor = p.UserID, ""
	if p.ClientID != "" {
		a.By, a.ActingFor = "client:"+p.ClientID, p.UserID
	}
	// Enciphered last, when the statement is as it will be stored (ADR-0587 §7).
	if req.DataSubject != "" {
		sealed, err := s.sealPersonal(req.DataSubject, a)
		if err != nil {
			return a, &writeRefusal{status: http.StatusInternalServerError, msg: "the personal value could not be enciphered"}
		}
		a = sealed
	}
	return a, nil
}

// storeRefusal is the answer to a write the store refused, or nil when it did not.
func storeRefusal(err error, keyed bool) *writeRefusal {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, native.ErrConflict) && keyed:
		return &writeRefusal{status: http.StatusConflict, code: "write_conflict", msg: "that Idempotency-Key was used for a different statement, or the statement it replaces was replaced already"}
	case errors.Is(err, native.ErrConflict), errors.Is(err, native.ErrNotFound):
		return refusedReplaced
	case errors.Is(err, native.ErrInvalidInput):
		return &writeRefusal{status: http.StatusUnprocessableEntity, code: "invalid_statement", msg: "the store refused the statement's shape"}
	}
	return &writeRefusal{status: http.StatusInternalServerError, msg: "the knowledge store could not be written"}
}

// decodeWriteRequest reads the payload. A provenance field is refused and audited;
// anything else that is not a statement is refused.
func decodeWriteRequest(w http.ResponseWriter, r *http.Request, limit int64) (writeRequest, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_statement", "the statement is not a JSON object")
		return writeRequest{}, false
	}
	req, refusal := decodeStatement(body)
	if refusal != nil {
		refusal.answer(w, r)
		return writeRequest{}, false
	}
	return req, true
}

// decodeStatement reads one statement: a JSON object in the shape of a write,
// without any field the server decides.
func decodeStatement(body []byte) (writeRequest, *writeRefusal) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return writeRequest{}, &writeRefusal{status: http.StatusUnprocessableEntity, code: "invalid_statement", msg: "the statement is not a JSON object"}
	}
	var forged []string
	for _, f := range knowledgeProvenanceFields {
		if _, ok := fields[f]; ok {
			forged = append(forged, f)
		}
	}
	if len(forged) > 0 {
		return writeRequest{}, &writeRefusal{status: http.StatusUnprocessableEntity, code: "forged_provenance", reason: "provenance",
			msg:   "who wrote a statement, for whom and how is decided by the server, not the payload: drop " + strings.Join(forged, ", "),
			attrs: []slog.Attr{slog.String("fields", strings.Join(forged, ","))}}
	}
	var req writeRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return writeRequest{}, &writeRefusal{status: http.StatusUnprocessableEntity, code: "invalid_statement", msg: "the statement does not have the statement's shape: " + err.Error()}
	}
	return req, nil
}

// statementOf builds the statement the request describes, minting a policy when
// asked to. It answers itself for a request that cannot be one.
func (s *Server) statementOf(w http.ResponseWriter, r *http.Request, req writeRequest) (native.Assertion, bool) {
	a, refusal := buildStatement(req)
	if refusal != nil {
		refusal.answer(w, r)
		return native.Assertion{}, false
	}
	return a, true
}

// buildStatement builds the statement the request describes, minting a policy
// when asked to.
func buildStatement(req writeRequest) (native.Assertion, *writeRefusal) {
	bad := func(msg string) (native.Assertion, *writeRefusal) {
		return native.Assertion{}, &writeRefusal{status: http.StatusUnprocessableEntity, code: "invalid_statement", msg: msg}
	}
	a := native.Assertion{Subject: req.Subject, Predicate: req.Predicate, Object: req.Object, Qualifiers: req.Qualifiers}
	switch {
	case req.Mint == "":
	case req.Mint != "policy" || req.Subject != "":
		return bad(`mint takes "policy", and then no subject`)
	default:
		id, err := knowledgeMintID()
		if err != nil {
			return native.Assertion{}, &writeRefusal{status: http.StatusInternalServerError, msg: "could not mint a policy id"}
		}
		a.Subject = "policy:" + id.String()
	}
	if !canonicalID(a.Subject) || (req.Literal == nil && !canonicalID(a.Object)) {
		return bad("subject and object are canonical kind:identity ids")
	}
	if req.Literal != nil {
		if req.Object != "" {
			return bad("a statement has an object or a literal, not both")
		}
		a.Literal, a.LiteralType, a.Object = true, req.Literal.Type, req.Literal.Content
	}
	a.ValidFrom, a.ValidTo = 0, native.OpenValidTo
	if req.ValidFrom != nil {
		a.ValidFrom = req.ValidFrom.UnixNano()
	}
	if req.ValidTo != nil {
		a.ValidTo = req.ValidTo.UnixNano()
	}
	if a.ValidTo <= a.ValidFrom {
		return bad("validTo must be after validFrom")
	}
	if req.Supersedes != "" {
		id, err := native.ParseID(req.Supersedes)
		if err != nil {
			return bad("supersedes is not a statement id")
		}
		a.Supersedes = id
	}
	return a, nil
}

// canonicalID reports whether s is a node id spelled as graphmodel spells it.
func canonicalID(s string) bool {
	id, err := graphmodel.Parse(s)
	return err == nil && id.String() == s
}

// errKnowledgeStore wraps a store read failing under a validation.
var errKnowledgeStore = errors.New("knowledge store")

// liveCounter counts subject's live statements with predicate, leaving out the one
// a supersession replaces and the one a retry of this write already wrote, which
// the store answers by its key (ontology.LiveCounter).
func liveCounter(st nativeLive, replaced native.ID, key string) ontology.LiveCounter {
	return func(subject, predicate string) (int, error) {
		ids, err := st.BySubject(subject)
		if err != nil {
			return 0, errors.Join(errKnowledgeStore, err)
		}
		n := 0
		for _, id := range ids {
			if id == replaced {
				continue
			}
			a, found, err := st.Get(id)
			if err != nil {
				return 0, errors.Join(errKnowledgeStore, err)
			}
			if !found || a.Predicate != predicate || a.Verification == native.VerificationRejected ||
				(key != "" && a.IdempotencyKey == key) {
				continue
			}
			_, superseded, err := st.Successor(id)
			if err != nil {
				return 0, errors.Join(errKnowledgeStore, err)
			}
			if !superseded {
				n++
			}
		}
		return n, nil
	}
}

// nativeLive is what liveCounter reads.
type nativeLive interface {
	nativeRecords
	Successor(id native.ID) (native.ID, bool, error)
}

// knowledgeUngrouped asks for the writer's own ungrouped scope even when the
// subject has an application.
const knowledgeUngrouped = "ungrouped"

// knowledgeContainer picks the statement's container and checks the writer may
// file into it, answering a non-zero status when not: 404 for a container they may
// not see, 403 for one they may see but not write.
func (s *Server) knowledgeContainer(p *httpapi.Principal, st nativeRecords, req writeRequest, a native.Assertion, mode knowledgeWriteMode) (string, int) {
	var (
		byKey map[string]project
		err   error
	)
	s.do(func() { byKey, err = s.projectsByKey() })
	if err != nil {
		return "", http.StatusInternalServerError
	}
	container := req.Container
	switch container {
	case "":
		container, err = defaultContainer(st, a.Subject, byKey)
		if err != nil {
			return "", http.StatusInternalServerError
		}
	case knowledgeUngrouped:
		container = ""
	}
	role := s.containerRole(p, container, p.UserID, byKey)
	switch {
	case role == "":
		return container, http.StatusNotFound
	case scopeRank(role) < scopeRank(mode.minRole):
		return container, http.StatusForbidden
	}
	return container, 0
}

// defaultContainer is the application of the subject when it lives in one, the
// container of the statement that brought a policy, source or statement subject
// into being, and otherwise the writer's own ungrouped scope, "" (AKE6 §4).
func defaultContainer(st nativeRecords, subject string, byKey map[string]project) (string, error) {
	id, err := graphmodel.Parse(subject)
	if err != nil {
		return "", nil
	}
	switch id.Kind() {
	case "application", "process", "definition", "class":
		if _, ok := byKey[id.Parts()[0]]; ok {
			return "application:" + id.Parts()[0], nil
		}
	case "policy", "assertion", "source":
		n, err := nativeNeedOf(st, endObject(subject))
		return n.container, err
	}
	return "", nil
}

// knowledgeQuota is the installation's proposal quota.
func (s *Server) knowledgeQuota() *knowledge.Quota {
	s.knowledgeQuotaOnce.Do(func() {
		limit, now := knowledge.DefaultProposalQuota, s.knowledgeNow
		if s.knowledgeProposalQuota != nil {
			limit = *s.knowledgeProposalQuota
		}
		if now == nil {
			now = time.Now
		}
		s.knowledgeProposals = knowledge.NewQuota(limit, knowledge.DefaultProposalWindow, now)
	})
	return s.knowledgeProposals
}
