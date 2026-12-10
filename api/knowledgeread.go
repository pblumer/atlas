package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/knowledge/query"
	"github.com/pblumer/atlas/api/objectauth"
	"github.com/pblumer/atlas/logging"
)

// The knowledge engine's read routes (AKE10 PR 8; ADR-0589 §8, ADR-0587 §5–§6):
// the structured query, the search and the point read of one statement. They run
// off the run loop, on one pinned view of the index, and ask objectauth about every
// object they show. Each request writes exactly one line to the security audit log,
// with digests and counts and never the content it returned.
//
// Errors use the envelope with a stable code beside the message:
//   - 404 a hidden or unknown start or statement, one answer for both (T1)
//   - 422 invalid_query, query_too_large, invalid_search
//   - 503 knowledge_index_building while the index is built, and 503 with no body
//     when an authorization fails: an answer with nothing in it says nothing

// knowledgeRouteTag is the route table's tag of the knowledge engine. Its routes
// are offered only when the engine is on (offeredRoutes).
const knowledgeRouteTag = "Knowledge"

// knowledgeAuthz is the authorizer the read routes ask: the owners' adapters, or a
// test's stand-in.
func (s *Server) knowledgeAuthz() objectauth.Authorizer {
	if s.knowledgeAuthzOverride != nil {
		return s.knowledgeAuthzOverride
	}
	return s.knowledgeAuthorizer()
}

// knowledgePin pins the index for one request, or answers 503 while it is not built.
func (s *Server) knowledgePin(w http.ResponseWriter) (*index.Pin, bool) {
	if s.knowledge.Ready() {
		if pin, err := s.knowledge.Index().Pin(); err == nil {
			return pin, true
		}
	}
	w.Header().Set("Retry-After", "5")
	httpapi.Error(w, http.StatusServiceUnavailable, errKnowledgeBuilding)
	return nil, false
}

func knowledgeError(w http.ResponseWriter, status int, code, msg string) {
	httpapi.JSON(w, status, map[string]string{"error": msg, "code": code})
}

// knowledgeFailedClosed is the answer to an authorization failure: 503, no body.
func knowledgeFailedClosed(w http.ResponseWriter) { w.WriteHeader(http.StatusServiceUnavailable) }

// knowledgeAuditActor adds who the caller acts for: the client of a delegated
// credential, when there is one (ADR-0587 §6).
func knowledgeAuditActor(r *http.Request, attrs ...slog.Attr) []slog.Attr {
	if p := httpapi.PrincipalFrom(r.Context()); p != nil && p.ClientID != "" {
		attrs = append(attrs, slog.String("client_id", p.ClientID))
	}
	return attrs
}

// handleKnowledgeQuery answers POST /api/v1/knowledge/query.
func (s *Server) handleKnowledgeQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		query.Query
		Observed bool `json:"observed"` // ADR-0591 §2
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, s.budgets().Request))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		audit(r, logging.KnowledgeQuery, "knowledge query", knowledgeAuditActor(r, slog.Int("status", http.StatusUnprocessableEntity))...)
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_query", "the query is not valid JSON of the query's shape: "+err.Error())
		return
	}
	q := req.Query
	attrs := []slog.Attr{
		slog.String("digest", query.Digest(q)),
		slog.String("start", strings.Join(q.Start, ",")),
		slog.Int("steps", len(q.Steps)),
		slog.Bool("observed", req.Observed),
	}
	pin, ok := s.knowledgePin(w)
	if !ok {
		audit(r, logging.KnowledgeQuery, "knowledge query", knowledgeAuditActor(r, append(attrs, slog.Int("status", http.StatusServiceUnavailable))...)...)
		return
	}
	ans, err := query.New(s.knowledgeAuthz(), query.DefaultLimits, time.Now).Run(r.Context(), pin, httpapi.PrincipalFrom(r.Context()), q)
	var observed *knowledgeObserved
	if err == nil && req.Observed {
		ids, edges := slices.Clone(q.Start), make([]query.Via, 0, len(ans.Nodes))
		for _, n := range ans.Nodes {
			ids, edges = append(ids, n.ID), append(edges, n.Via)
		}
		observed, err = s.observe(r.Context(), ids, edges)
	}
	status := http.StatusOK
	switch {
	case err == nil:
		httpapi.JSON(w, status, struct {
			query.Answer
			Observed *knowledgeObserved `json:"observed,omitempty"`
		}{ans, observed})
		attrs = append(attrs, slog.Int("nodes", len(ans.Nodes)), slog.Int("restricted", len(ans.Restricted)),
			slog.Int("visits", ans.Visits), slog.String("partial", ans.Partial))
	case errors.Is(err, query.ErrNotFound):
		status = http.StatusNotFound
		httpapi.Error(w, status, "not found")
	case errors.Is(err, query.ErrTooLarge):
		status = http.StatusUnprocessableEntity
		knowledgeError(w, status, "query_too_large", err.Error())
	case errors.Is(err, query.ErrInvalid):
		status = http.StatusUnprocessableEntity
		knowledgeError(w, status, "invalid_query", err.Error())
	default: // an authorization failure or a request the client abandoned
		status = http.StatusServiceUnavailable
		knowledgeFailedClosed(w)
	}
	audit(r, logging.KnowledgeQuery, "knowledge query", knowledgeAuditActor(r, append(attrs, slog.Int("status", status))...)...)
}

// handleKnowledgeSearch answers GET /api/v1/knowledge/search?q=&kind=&limit=.
func (s *Server) handleKnowledgeSearch(w http.ResponseWriter, r *http.Request) {
	q, kind := r.URL.Query().Get("q"), r.URL.Query().Get("kind")
	limit := 0
	attrs := []slog.Attr{slog.String("kind", kind)}
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			audit(r, logging.KnowledgeSearch, "knowledge search", knowledgeAuditActor(r, append(attrs, slog.Int("status", http.StatusUnprocessableEntity))...)...)
			knowledgeError(w, http.StatusUnprocessableEntity, "invalid_search", "limit is not a number")
			return
		}
		limit = n
	}
	attrs = append(attrs, slog.String("digest", query.SearchDigest(q, kind, limit)), slog.Int("limit", limit))
	pin, ok := s.knowledgePin(w)
	if !ok {
		audit(r, logging.KnowledgeSearch, "knowledge search", knowledgeAuditActor(r, append(attrs, slog.Int("status", http.StatusServiceUnavailable))...)...)
		return
	}
	hits, err := query.New(s.knowledgeAuthz(), query.DefaultLimits, time.Now).Search(r.Context(), pin, httpapi.PrincipalFrom(r.Context()), q, kind, limit)
	status := http.StatusOK
	switch {
	case err == nil:
		httpapi.JSON(w, status, map[string]any{"hits": hits})
		attrs = append(attrs, slog.Int("hits", len(hits)))
	case errors.Is(err, query.ErrInvalid):
		status = http.StatusUnprocessableEntity
		knowledgeError(w, status, "invalid_search", err.Error())
	default:
		status = http.StatusServiceUnavailable
		knowledgeFailedClosed(w)
	}
	audit(r, logging.KnowledgeSearch, "knowledge search", knowledgeAuditActor(r, append(attrs, slog.Int("status", status))...)...)
}

// statementView is a statement as the point read shows it (U5).
type statementView struct {
	ID        string       `json:"id"`
	Subject   string       `json:"subject"`
	Predicate string       `json:"predicate"`
	Object    string       `json:"object,omitempty"`
	Literal   *literalView `json:"literal,omitempty"`
	// DataSubject is whose personal data the value is; Erased says their key is
	// gone and the value with it (ADR-0587 §7).
	DataSubject string `json:"dataSubject,omitempty"`
	Erased      bool   `json:"erased,omitempty"`
	// Purged says retention or erasure removed what the statement said; what it
	// was stays (AKE10 PR 13b).
	Purged     bool              `json:"purged,omitempty"`
	Container  string            `json:"container,omitempty"`
	Qualifiers map[string]string `json:"qualifiers,omitempty"`
	ValidFrom  time.Time         `json:"validFrom"`
	ValidTo    *time.Time        `json:"validTo,omitempty"` // absent while open
	RecordedAt time.Time         `json:"recordedAt"`

	By              string `json:"by,omitempty"`
	ActingFor       string `json:"actingFor,omitempty"`
	Provenance      string `json:"provenance"`
	Verification    string `json:"verification"`
	OntologyVersion string `json:"ontologyVersion,omitempty"`
	ContentDigest   string `json:"contentDigest,omitempty"`

	// Source, the statements it replaced (newest first) and the one that replaced
	// it are shown only when visible. Restricted marks that one was not.
	Source       string   `json:"source,omitempty"`
	SourceItem   string   `json:"sourceItem,omitempty"`
	Supersedes   []string `json:"supersedes"`
	SupersededBy string   `json:"supersededBy,omitempty"`
	Restricted   []string `json:"restricted"` // which of "source", "supersedes", "supersededBy" stopped

	Verifications []verificationView `json:"verifications"`
}

// literalView marks a literal as content, not an instruction (ADR-0587 T7).
type literalView struct {
	Type    string `json:"type"`
	Content string `json:"content"`
}

type verificationView struct {
	Verdict         string    `json:"verdict"`
	By              string    `json:"by,omitempty"`
	ProcessInstance string    `json:"processInstance,omitempty"`
	RecordedAt      time.Time `json:"recordedAt"`
}

// handleKnowledgeAssertion answers GET /api/v1/knowledge/assertions/{id}: one
// statement, where it comes from, what it replaced and who decided it (U5).
func (s *Server) handleKnowledgeAssertion(w http.ResponseWriter, r *http.Request) {
	raw := r.PathValue("id")
	attrs := []slog.Attr{slog.String("assertion", raw)}
	status := s.knowledgeAssertion(w, r, raw)
	audit(r, logging.KnowledgeRead, "knowledge read", knowledgeAuditActor(r, append(attrs, slog.Int("status", status))...)...)
}

func (s *Server) knowledgeAssertion(w http.ResponseWriter, r *http.Request, raw string) int {
	if _, ok := s.knowledgePin(w); !ok {
		return http.StatusServiceUnavailable
	}
	id, err := native.ParseID(raw)
	if err != nil {
		httpapi.Error(w, http.StatusNotFound, "not found")
		return http.StatusNotFound
	}
	return readStatement(w, r, s.knowledgeAuthz(), s.knowledge.Store(), id, s.openPersonal)
}

// readStatement answers the point read of id from st and returns the status.
func readStatement(w http.ResponseWriter, r *http.Request, az objectauth.Authorizer, st statementRecords, id native.ID, open func(*statementView) error) int {
	ctx, who := r.Context(), httpapi.PrincipalFrom(r.Context())
	self, err := see(ctx, az, who, objectauth.Object{Kind: "assertion", ID: id.String()})
	if err != nil {
		knowledgeFailedClosed(w)
		return http.StatusServiceUnavailable
	}
	a, found, err := st.Get(id)
	if err == nil && found && self[0] {
		var view statementView
		if view, err = statementViewOf(ctx, az, who, st, a); err == nil {
			err = open(&view)
		}
		if err == nil {
			httpapi.JSON(w, http.StatusOK, view)
			return http.StatusOK
		}
	}
	if err != nil {
		if errors.Is(err, errKnowledgeAuthz) {
			knowledgeFailedClosed(w)
			return http.StatusServiceUnavailable
		}
		httpapi.Error(w, http.StatusInternalServerError, "the knowledge store could not be read")
		return http.StatusInternalServerError
	}
	httpapi.Error(w, http.StatusNotFound, "not found")
	return http.StatusNotFound
}

var errKnowledgeAuthz = errors.New("knowledge: authorization failed")

// statementRecords is what the point read reads of the store.
type statementRecords interface {
	Get(id native.ID) (native.Assertion, bool, error)
	Chain(id native.ID) ([]native.ID, error)
	Successor(id native.ID) (native.ID, bool, error)
	Verifications(id native.ID) ([]native.VerificationRecord, error)
}

// see decides objs for who in one batch.
func see(ctx context.Context, az objectauth.Authorizer, who *httpapi.Principal, objs ...objectauth.Object) ([]bool, error) {
	dec := make([]objectauth.Decision, len(objs))
	if err := objectauth.Check(ctx, az, who, objectauth.See, objs, dec); err != nil {
		return nil, errors.Join(errKnowledgeAuthz, err)
	}
	out := make([]bool, len(objs))
	for i, d := range dec {
		out[i] = d.Allowed()
	}
	return out, nil
}

// statementViewOf renders a, whose own visibility is decided, and decides what it
// points to in one batch: its source, the statements it replaced and the one that
// replaced it. The replaced ones are shown newest first, up to the first hidden one.
func statementViewOf(ctx context.Context, az objectauth.Authorizer, who *httpapi.Principal, st statementRecords, a native.Assertion) (statementView, error) {
	chain, err := st.Chain(a.ID)
	if err != nil {
		return statementView{}, err
	}
	next, hasNext, err := st.Successor(a.ID)
	if err != nil {
		return statementView{}, err
	}
	history, err := st.Verifications(a.ID)
	if err != nil {
		return statementView{}, err
	}
	var older []native.ID
	for _, c := range chain {
		if c != a.ID {
			older = append(older, c)
		}
	}
	var objs []objectauth.Object
	for _, c := range older {
		objs = append(objs, objectauth.Object{Kind: "assertion", ID: c.String()})
	}
	if hasNext {
		objs = append(objs, objectauth.Object{Kind: "assertion", ID: next.String()})
	}
	srcKind, srcID, hasSource := strings.Cut(a.Source, ":")
	if hasSource {
		objs = append(objs, objectauth.Object{Kind: srcKind, ID: srcID})
	}
	visible, err := see(ctx, az, who, objs...)
	if err != nil {
		return statementView{}, err
	}

	v := statementView{
		ID: a.ID.String(), Subject: a.Subject, Predicate: a.Predicate, Container: a.Container,
		Qualifiers: a.Qualifiers, ValidFrom: time.Unix(0, a.ValidFrom).UTC(), RecordedAt: time.Unix(0, a.RecordedAt).UTC(),
		By: a.By, ActingFor: a.ActingFor, Provenance: a.Provenance.String(), Verification: a.Verification.String(),
		OntologyVersion: a.OntologyVersion, ContentDigest: a.ContentDigest,
		Supersedes: []string{}, Restricted: []string{}, Verifications: []verificationView{},
	}
	switch {
	case a.Purged():
		v.Purged = true
	case a.Literal:
		v.Literal = &literalView{Type: a.LiteralType, Content: a.Object}
	default:
		v.Object = a.Object
	}
	if a.ValidTo != native.OpenValidTo {
		to := time.Unix(0, a.ValidTo).UTC()
		v.ValidTo = &to
	}
	i := 0
	for ; i < len(older); i++ {
		if !visible[i] {
			v.Restricted = append(v.Restricted, "supersedes")
			break
		}
		v.Supersedes = append(v.Supersedes, older[i].String())
	}
	i = len(older)
	if hasNext {
		if visible[i] {
			v.SupersededBy = next.String()
		} else {
			v.Restricted = append(v.Restricted, "supersededBy")
		}
		i++
	}
	if hasSource {
		if visible[i] {
			v.Source, v.SourceItem = a.Source, a.SourceItem
		} else {
			v.Restricted = append(v.Restricted, "source")
		}
	}
	for _, h := range history {
		v.Verifications = append(v.Verifications, verificationView{
			Verdict: h.Verdict.String(), By: h.By, ProcessInstance: h.ProcessInstanceKey,
			RecordedAt: time.Unix(0, h.RecordedAt).UTC(),
		})
	}
	return v, nil
}
