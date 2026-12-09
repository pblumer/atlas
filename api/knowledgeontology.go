package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/knowledge/ontology"
	"github.com/pblumer/atlas/job"
	"github.com/pblumer/atlas/logging"
)

// The ontology's installation extensions (ADR-0586 §3, ADR-0587 §4, AKE10 §5):
//   - GET /api/v1/knowledge/ontology: the vocabulary, built-in and extended, with
//     its version, and every extension with its review. Any signed-in caller: the
//     vocabulary is not secret (AKE6 §4).
//   - POST /api/v1/knowledge/ontology/extensions: an administrator proposes an
//     extension. It is checked against the vocabulary as it stands, kept in the
//     native store as proposed, and starts the verification process for the admin
//     group. It applies only once a second administrator has verified it there.
//
// The vocabulary writes are validated against is the built-in one with the
// verified extensions applied in the order they were verified. It is rebuilt from
// the store when the engine opens, and replaced, never changed, when another is
// verified, so a write validates against one whole version.

// knowledgeExtensionStore is what the extensions read and write of the native store.
type knowledgeExtensionStore interface {
	Extension(id native.ID) (native.ExtensionRecord, bool, error)
	Extensions() ([]native.ExtensionRecord, error)
	ProposeExtension(ctx context.Context, p native.ExtensionProposal) (native.ExtensionResult, error)
	DecideExtension(ctx context.Context, d native.ExtensionDecision) (native.ExtensionResult, error)
}

// vocabulary is the ontology as it stands: the built-in one until extensions have
// been loaded.
func (s *Server) vocabulary() *ontology.Vocabulary {
	if v := s.knowledgeVocab.Load(); v != nil {
		return v
	}
	return knowledgeVocabulary
}

// loadVocabulary rebuilds the vocabulary from the verified extensions in st.
func (s *Server) loadVocabulary(st knowledgeExtensionStore) error {
	recs, err := st.Extensions()
	if err != nil {
		return err
	}
	v, err := buildVocabulary(recs)
	if err != nil {
		return err
	}
	s.knowledgeVocab.Store(v)
	return nil
}

// buildVocabulary applies the verified extensions among recs to the built-in
// vocabulary, in the order of their installation numbers. A gap in the numbers, or
// one that no longer applies, is an error: a vocabulary short of one extension
// would refuse, or worse misread, the statements written under it.
func buildVocabulary(recs []native.ExtensionRecord) (*ontology.Vocabulary, error) {
	var verified []native.ExtensionRecord
	for _, rec := range recs {
		if rec.Status == native.ExtensionVerified {
			verified = append(verified, rec)
		}
	}
	slices.SortFunc(verified, func(a, b native.ExtensionRecord) int {
		return int(a.Installation) - int(b.Installation)
	})
	v := knowledgeVocabulary
	for _, rec := range verified {
		if rec.Installation != uint64(v.Installation())+1 {
			return nil, fmt.Errorf("ontology extension %s is number %d, after %d", rec.ID, rec.Installation, v.Installation())
		}
		next, err := applyExtension(v, rec)
		if err != nil {
			return nil, fmt.Errorf("ontology extension %s: %w", rec.ID, err)
		}
		v = next
	}
	return v, nil
}

// applyExtension applies rec, as verified by its decider, to v.
func applyExtension(v *ontology.Vocabulary, rec native.ExtensionRecord) (*ontology.Vocabulary, error) {
	ext, err := ontology.ParseExtension(rec.Declaration)
	if err != nil {
		return nil, err
	}
	ext.ProposedBy = rec.ProposedBy
	if err := ext.Verify(rec.DecidedBy); err != nil {
		return nil, err
	}
	return v.Extend(ext)
}

// ontologyView is GET /api/v1/knowledge/ontology's answer.
type ontologyView struct {
	Version    string          `json:"version"`
	Namespaces []namespaceView `json:"namespaces"`
	Predicates []predicateView `json:"predicates"`
	Extensions []extensionView `json:"extensions"`
}

type namespaceView struct {
	Name            string   `json:"name"`
	CandidateGroups []string `json:"candidateGroups"`
	Builtin         bool     `json:"builtin"`
}

type predicateView struct {
	Name         string                          `json:"name"`
	Namespace    string                          `json:"namespace"`
	Edge         bool                            `json:"edge"`
	Subjects     []string                        `json:"subjects"`
	Objects      []string                        `json:"objects,omitempty"`
	Literal      ontology.LiteralType            `json:"literal,omitempty"`
	Cardinality  string                          `json:"cardinality"`
	Qualifiers   map[string]ontology.LiteralType `json:"qualifiers,omitempty"`
	PersonalData bool                            `json:"personalData,omitempty"`
	SelfVerify   bool                            `json:"selfVerify,omitempty"`
	System       bool                            `json:"system,omitempty"`
}

type extensionView struct {
	ID           string          `json:"id"`
	Status       string          `json:"status"`
	Installation uint64          `json:"installation,omitempty"`
	ProposedBy   string          `json:"proposedBy"`
	ProposedAt   time.Time       `json:"proposedAt"`
	DecidedBy    string          `json:"decidedBy,omitempty"`
	DecidedAt    *time.Time      `json:"decidedAt,omitempty"`
	Reason       string          `json:"reason,omitempty"`
	Declaration  json.RawMessage `json:"declaration"`
	// Created and VerificationInstance answer a proposal.
	Created              *bool  `json:"created,omitempty"`
	VerificationInstance uint64 `json:"verificationInstance,omitempty"`
}

func extensionViewOf(rec native.ExtensionRecord) extensionView {
	v := extensionView{
		ID: rec.ID.String(), Status: rec.Status.String(), Installation: rec.Installation,
		ProposedBy: rec.ProposedBy, ProposedAt: time.Unix(0, rec.ProposedAt).UTC(),
		DecidedBy: rec.DecidedBy, Reason: rec.Reason, Declaration: rec.Declaration,
	}
	if rec.DecidedAt != 0 {
		at := time.Unix(0, rec.DecidedAt).UTC()
		v.DecidedAt = &at
	}
	return v
}

// handleKnowledgeOntology answers GET /api/v1/knowledge/ontology.
func (s *Server) handleKnowledgeOntology(w http.ResponseWriter, _ *http.Request) {
	if _, ok := s.knowledgePin(w); !ok {
		return
	}
	s.writeOntology(w, s.knowledge.Store())
}

func (s *Server) writeOntology(w http.ResponseWriter, st knowledgeExtensionStore) {
	recs, err := st.Extensions()
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "the knowledge store could not be read")
		return
	}
	v := s.vocabulary()
	out := ontologyView{Version: v.Version(), Namespaces: []namespaceView{}, Predicates: []predicateView{}, Extensions: []extensionView{}}
	for _, ns := range v.Namespaces() {
		out.Namespaces = append(out.Namespaces, namespaceView{ns.Name, ns.CandidateGroups, v.Builtin(ns.Name)})
	}
	for _, p := range v.Predicates() {
		out.Predicates = append(out.Predicates, predicateView{
			Name: p.Name, Namespace: p.Namespace, Edge: p.Edge, Subjects: p.Subjects, Objects: p.Objects,
			Literal: p.Literal, Cardinality: string(p.Cardinality), Qualifiers: p.Qualifiers,
			PersonalData: p.PersonalData, SelfVerify: p.SelfVerify, System: p.System,
		})
	}
	for _, rec := range recs {
		out.Extensions = append(out.Extensions, extensionViewOf(rec))
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// handleKnowledgeExtension answers POST /api/v1/knowledge/ontology/extensions.
func (s *Server) handleKnowledgeExtension(w http.ResponseWriter, r *http.Request) {
	p := httpapi.PrincipalFrom(r.Context())
	switch {
	case p == nil || p.UserID == "":
		knowledgeRefuse(w, r, http.StatusForbidden, "no_person", "no_person",
			"an extension is proposed by a person; this credential names none")
		return
	case p.ClientID != "":
		knowledgeRefuse(w, r, http.StatusForbidden, "agents_do_not_extend", "agent_extends",
			"an agent does not extend the ontology; an administrator does")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.budgets().Request))
	if err != nil {
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_extension", "the extension could not be read")
		return
	}
	if _, ok := s.knowledgePin(w); !ok {
		return
	}
	s.proposeExtension(w, r, p, s.knowledge.Store(), body)
}

func (s *Server) proposeExtension(w http.ResponseWriter, r *http.Request, p *httpapi.Principal, st knowledgeExtensionStore, body []byte) {
	// The canonical form is kept, so a retry that spells the same declaration
	// differently is the same proposal. It must apply to the vocabulary as it
	// stands; whether it still does when it is verified is checked again then.
	ext, err := ontology.ParseExtension(body)
	var decl []byte
	if err == nil {
		decl, err = ext.Declaration()
	}
	if err == nil {
		trial := ext
		trial.ProposedBy, trial.VerifiedBy = p.UserID, "trial"
		_, err = s.vocabulary().Extend(trial)
	}
	if err != nil {
		knowledgeRefuse(w, r, http.StatusUnprocessableEntity, "invalid_extension", "ontology", err.Error())
		return
	}
	prop := native.ExtensionProposal{Declaration: decl, ProposedBy: p.UserID}
	if key := r.Header.Get("Idempotency-Key"); key != "" {
		prop.IdempotencyKey = strconv.Itoa(len(p.UserID)) + ":" + p.UserID + ":" + key
	}
	res, err := st.ProposeExtension(r.Context(), prop)
	switch {
	case errors.Is(err, native.ErrConflict):
		knowledgeError(w, http.StatusConflict, "write_conflict", "that Idempotency-Key was used for a different extension")
		return
	case errors.Is(err, native.ErrInvalidInput):
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_extension", "the store refused the extension's shape")
		return
	case err != nil:
		httpapi.Error(w, http.StatusInternalServerError, "the knowledge store could not be written")
		return
	}
	out := extensionViewOf(res.Record)
	out.Created = &res.Created
	if res.Created {
		if out.VerificationInstance, err = s.startExtensionVerification(res.Record, ext); err != nil {
			logging.Warn(logging.KnowledgeVerificationNotStarted, "an ontology extension's verification did not start",
				slog.String("extension", res.Record.ID.String()), slog.String("error", err.Error()))
		}
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	httpapi.JSON(w, status, out)
}

// startExtensionVerification starts the verification of a proposed extension,
// addressed to the administrators.
func (s *Server) startExtensionVerification(rec native.ExtensionRecord, ext ontology.Extension) (uint64, error) {
	var names []string
	for _, ns := range ext.Namespaces {
		names = append(names, "namespace "+ns.Name)
	}
	for _, p := range ext.Predicates {
		names = append(names, "predicate "+p.Name)
	}
	return s.startVerificationProcess(kvExtension, rec.ID.String(), ontology.ExtensionReviewers(),
		"ontology extension: "+strings.Join(names, ", "))
}

// knowledgeExtensionVerdicts are the decisions an extension takes: disputed is for
// statements, which can stand while they are disputed; an extension applies or not.
var knowledgeExtensionVerdicts = map[string]native.ExtensionStatus{
	"verified": native.ExtensionVerified,
	"rejected": native.ExtensionRejected,
}

// decideExtension decides one extension's verification from the job's variables:
// by an administrator other than its proposer. A verified extension is recorded
// and then applied, under the server's lock on extensions, so two decisions do
// not both apply to the vocabulary they each read.
func (s *Server) decideExtension(ctx context.Context, vars map[string]string, j job.Job, st knowledgeExtensionStore) error {
	id, err := native.ParseID(vars[kvExtension])
	if err != nil {
		return fmt.Errorf("%w: %s is not an extension id", errKnowledgeVerify, kvExtension)
	}
	verdict, ok := knowledgeExtensionVerdicts[vars[kvDecision]]
	if !ok {
		return knowledgeRefuseVerifier("an extension is verified or rejected")
	}
	s.knowledgeExtMu.Lock()
	defer s.knowledgeExtMu.Unlock()
	rec, found, err := st.Extension(id)
	switch {
	case err != nil:
		return fmt.Errorf("%w: read the extension: %w", errKnowledgeVerify, err)
	case !found:
		return fmt.Errorf("%w: extension %s is not in the store", errKnowledgeVerify, id)
	}
	verifier := vars[taskCompleterVar]
	switch {
	case verifier == "":
		return knowledgeRefuseVerifier("nobody is named as having decided")
	case verifier == rec.ProposedBy:
		return knowledgeRefuseVerifier("who proposed an extension does not verify it: a second administrator does")
	}
	admin, err := s.isAdministrator(verifier)
	switch {
	case errors.Is(err, httpapi.ErrNoSuchPrincipal):
		return knowledgeRefuseVerifier("the person who decided has no account")
	case err != nil:
		return fmt.Errorf("%w: resolve the verifier: %w", errKnowledgeVerify, err)
	case !admin:
		return knowledgeRefuseVerifier("an extension is decided by an administrator")
	}
	// It must still apply: another extension verified since it was proposed may
	// have taken one of its names. Not checked again for a retry of this very job,
	// whose extension the vocabulary may already hold.
	var next *ontology.Vocabulary
	if verdict == native.ExtensionVerified && rec.Status == native.ExtensionProposed {
		applied := rec
		applied.DecidedBy = verifier
		if next, err = applyExtension(s.vocabulary(), applied); err != nil {
			return knowledgeRefuseVerifier("the extension no longer applies: " + err.Error())
		}
	}
	res, err := st.DecideExtension(ctx, native.ExtensionDecision{
		ID: id, Verdict: verdict, By: verifier, Reason: vars[kvReason],
		ProcessInstanceKey: strconv.FormatUint(j.ProcessInstanceKey, 10),
		JobKey:             strconv.FormatUint(j.Key, 10),
	})
	if err != nil {
		return fmt.Errorf("%w: record the decision: %w", errKnowledgeVerify, err)
	}
	// Applied once its record is durable (I2), and once only: a retry after a run
	// that recorded it but died before applying it applies it now.
	if res.Record.Status == native.ExtensionVerified && uint64(s.vocabulary().Installation()) < res.Record.Installation {
		if next == nil {
			if next, err = applyExtension(s.vocabulary(), res.Record); err != nil {
				return fmt.Errorf("%w: apply the extension: %w", errKnowledgeVerify, err)
			}
		}
		s.knowledgeVocab.Store(next)
	}
	return nil
}

// isAdministrator reports whether the account who names holds the admin role.
func (s *Server) isAdministrator(who string) (bool, error) {
	p, err := s.principalOf(who)
	if err != nil {
		return false, err
	}
	var (
		admin bool
		opErr error
	)
	s.do(func() {
		u, ok, err := s.users.Get(p.UserID)
		admin, opErr = ok && u.hasRole(RoleAdmin), err
	})
	return admin, opErr
}
