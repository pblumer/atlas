package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/query"
	"github.com/pblumer/atlas/logging"
)

// The knowledge engine's projection (AKE7 PR 1, ADR-0591 §1): the estate at one
// altitude, as the caller may see it, which the Atlas Graph view opens on. It runs
// off the run loop, on one pinned view of the index, and asks objectauth about
// every node and statement it draws. A hidden node is left out and counted nowhere.
// Each request writes one line to the security audit log, with a digest and counts
// and never what it drew.
//
// Errors use the envelope with a stable code beside the message:
//   - 422 invalid_projection, projection_too_large (naming the filters that narrow it)
//   - 503 knowledge_index_building while the index is built, and 503 with no body
//     when an authorization fails

// handleKnowledgeProjection answers POST /api/v1/knowledge/projection.
func (s *Server) handleKnowledgeProjection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		query.Projection
		Observed bool `json:"observed"` // ADR-0591 §2
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, s.budgets().Request))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		audit(r, logging.KnowledgeProjection, "knowledge projection", knowledgeAuditActor(r, slog.Int("status", http.StatusUnprocessableEntity))...)
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_projection", "the projection is not valid JSON of the projection's shape: "+err.Error())
		return
	}
	pr := req.Projection
	attrs := []slog.Attr{
		slog.String("digest", query.ProjectionDigest(pr)),
		slog.String("layers", strings.Join(pr.Layers, ",")),
		slog.Int("applications", len(pr.Applications)),
		slog.Bool("observed", req.Observed),
	}
	pin, ok := s.knowledgePin(w)
	if !ok {
		audit(r, logging.KnowledgeProjection, "knowledge projection", knowledgeAuditActor(r, append(attrs, slog.Int("status", http.StatusServiceUnavailable))...)...)
		return
	}
	ans, err := query.New(s.knowledgeAuthz(), query.DefaultLimits, time.Now).Project(r.Context(), pin, httpapi.PrincipalFrom(r.Context()), pr)
	var observed *knowledgeObserved
	if err == nil && req.Observed {
		observed, err = s.projectionObserved(r.Context(), ans)
	}
	status := http.StatusOK
	if err == nil {
		httpapi.JSON(w, status, struct {
			query.ProjectionAnswer
			Observed *knowledgeObserved `json:"observed,omitempty"`
		}{ans, observed})
		attrs = append(attrs, slog.Int("nodes", len(ans.Nodes)), slog.Int("edges", len(ans.Edges)),
			slog.Bool("clustered", ans.Clustered), slog.Int("clusters", len(ans.Clusters)))
	} else {
		status = knowledgeProjectionFailed(w, err)
	}
	audit(r, logging.KnowledgeProjection, "knowledge projection", knowledgeAuditActor(r, append(attrs, slog.Int("status", status))...)...)
}

// projectionObserved reads the observed numbers of a projection's answer: of its
// nodes and edges when it is drawn whole, and of each application cluster, summed
// over its visible processes, when it is clustered.
func (s *Server) projectionObserved(ctx context.Context, ans query.ProjectionAnswer) (*knowledgeObserved, error) {
	if !ans.Clustered {
		ids := make([]string, 0, len(ans.Nodes))
		for _, n := range ans.Nodes {
			ids = append(ids, n.ID)
		}
		return s.observe(ctx, ids, ans.Edges)
	}
	procs := ans.ClusterProcesses()
	var ids []string
	for _, ps := range procs {
		ids = append(ids, ps...)
	}
	o, err := s.observe(ctx, ids, nil)
	if err != nil {
		return nil, err
	}
	o.Clusters = clusterObserved(procs, o.Nodes)
	o.Nodes = map[string]observedNode{}
	return o, nil
}

// knowledgeProjectionFailed answers a projection's error and returns the status: an
// authorization failure, or a request the client abandoned, is 503 with no body.
func knowledgeProjectionFailed(w http.ResponseWriter, err error) int {
	switch {
	case errors.Is(err, query.ErrProjectionTooLarge):
		knowledgeError(w, http.StatusUnprocessableEntity, "projection_too_large", err.Error())
		return http.StatusUnprocessableEntity
	case errors.Is(err, query.ErrInvalid):
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_projection", err.Error())
		return http.StatusUnprocessableEntity
	default:
		knowledgeFailedClosed(w)
		return http.StatusServiceUnavailable
	}
}
