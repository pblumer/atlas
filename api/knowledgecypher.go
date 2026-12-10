package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/cypher"
	"github.com/pblumer/atlas/api/knowledge/query"
	"github.com/pblumer/atlas/logging"
)

// Atlas Graph Query over HTTP (AKE11 PR 4, ADR-0592 §5): the text is parsed and
// compiled before anything is read, so a write clause or another refused feature
// reads nothing; the plan then runs off the run loop, on one pinned view of the
// index, over the graph as the caller may see it. Each request writes one line to
// the security audit log with the digest of the text and parameters, the clause
// shape and the counts, never the text: its literals and parameters can carry
// content.
//
// Errors use the envelope with a stable code beside the message:
//   - 422 invalid_query, with the line, the column and the refused feature by name
//   - 422 query_too_large: text beyond its bounds, or a query that aggregates,
//     orders, negates or matches optionally and reached a bound
//   - 503 knowledge_index_building while the index is built, and 503 with no body
//     when an authorization or the observed numbers fail

// cypherRequest is the body of POST /api/v1/knowledge/cypher.
type cypherRequest struct {
	Query        string         `json:"query"`
	Parameters   map[string]any `json:"parameters"`
	ValidAt      *time.Time     `json:"validAt"`
	Verification string         `json:"verification"`
	Observed     bool           `json:"observed"` // ADR-0591 §2
}

// cypherRefusal is the body of a 422 for a text that does not compile.
type cypherRefusal struct {
	Error   string `json:"error"`
	Code    string `json:"code"`
	Line    int    `json:"line,omitempty"`
	Column  int    `json:"column,omitempty"`
	Feature string `json:"feature,omitempty"`
}

// handleKnowledgeCypher answers POST /api/v1/knowledge/cypher.
func (s *Server) handleKnowledgeCypher(w http.ResponseWriter, r *http.Request) {
	var req cypherRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, s.budgets().Request))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		audit(r, logging.KnowledgeCypher, "knowledge cypher", knowledgeAuditActor(r, slog.Int("status", http.StatusUnprocessableEntity))...)
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_query", "the request is not valid JSON of the query's shape: "+err.Error())
		return
	}
	attrs := []slog.Attr{slog.String("digest", cypher.Digest(req.Query, req.Parameters)), slog.Bool("observed", req.Observed)}
	done := func(status int, more ...slog.Attr) {
		audit(r, logging.KnowledgeCypher, "knowledge cypher", knowledgeAuditActor(r, append(append(attrs, more...), slog.Int("status", status))...)...)
	}
	ast, err := cypher.Parse(req.Query)
	var plan query.PatternQuery
	if err == nil {
		attrs = append(attrs, slog.String("shape", ast.Shape()))
		plan, err = cypher.Compile(ast, cypher.Options{Params: req.Parameters, Observed: req.Observed})
	}
	if err != nil {
		status, feature := cypherRefused(w, err)
		done(status, slog.String("feature", feature))
		return
	}
	if req.ValidAt != nil {
		plan.Time = &query.Time{ValidAt: req.ValidAt}
	}
	plan.Verification = req.Verification
	pin, ok := s.knowledgePin(w)
	if !ok {
		done(http.StatusServiceUnavailable)
		return
	}
	eng := query.New(s.knowledgeAuthz(), query.DefaultLimits, time.Now)
	if req.Observed {
		eng = eng.WithObserver(s.cypherObserver)
	}
	ans, err := eng.Match(r.Context(), pin, httpapi.PrincipalFrom(r.Context()), plan)
	var observed *knowledgeObserved
	if err == nil && req.Observed {
		ids := make([]string, len(ans.Graph.Nodes))
		for i, n := range ans.Graph.Nodes {
			ids[i] = n.ID
		}
		observed, err = s.observe(r.Context(), ids, ans.Graph.Edges)
	}
	if err != nil {
		done(knowledgeCypherFailed(w, err))
		return
	}
	httpapi.JSON(w, http.StatusOK, struct {
		query.PatternAnswer
		Observed *knowledgeObserved `json:"observed,omitempty"`
	}{ans, observed})
	done(http.StatusOK, slog.Int("rows", len(ans.Rows)), slog.Int("visits", ans.Visits),
		slog.Int("scanned", ans.Scanned), slog.String("partial", ans.Partial))
}

// knowledgeCypherFailed answers a query's error and returns the status: an
// authorization failure, the observed numbers failing, or a request the client
// abandoned, is 503 with no body.
func knowledgeCypherFailed(w http.ResponseWriter, err error) int {
	switch {
	case errors.Is(err, query.ErrTooLarge):
		knowledgeError(w, http.StatusUnprocessableEntity, "query_too_large", err.Error())
		return http.StatusUnprocessableEntity
	case errors.Is(err, query.ErrInvalid):
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_query", err.Error())
		return http.StatusUnprocessableEntity
	}
	knowledgeFailedClosed(w)
	return http.StatusServiceUnavailable
}

// cypherRefused answers a text that does not parse or compile, with its place and
// the feature it lacks, and returns the status and the feature.
func cypherRefused(w http.ResponseWriter, err error) (int, string) {
	body := cypherRefusal{Error: err.Error(), Code: "invalid_query"}
	var e *cypher.Error
	if errors.As(err, &e) {
		body.Line, body.Column, body.Feature = e.Pos.Line, e.Pos.Column, e.Feature
		if errors.Is(err, cypher.ErrTooLarge) {
			body.Code = "query_too_large"
		}
	}
	httpapi.JSON(w, http.StatusUnprocessableEntity, body)
	return http.StatusUnprocessableEntity, body.Feature
}

// cypherObserver reads the observed numbers a query's conditions and columns read,
// for nodes and relationships it has already bound, so for what the caller may see.
func (s *Server) cypherObserver(ctx context.Context, nodes []string, edges []query.Via) (query.Observed, error) {
	ob, err := s.observe(ctx, nodes, edges)
	if err != nil {
		return query.Observed{}, err
	}
	out := query.Observed{Nodes: map[string]query.ObservedNode{}, Taken: map[query.EdgeKey]int64{}}
	for id, n := range ob.Nodes {
		out.Nodes[id] = query.ObservedNode{Live: widen(n.Live), Completed: widen(n.Completed), Severity: n.Severity}
	}
	for _, e := range ob.Edges {
		out.Taken[query.EdgeKey{Edge: e.Edge, From: e.From, To: e.To}] = e.Taken
	}
	return out, nil
}

func widen(p *int) *int64 {
	if p == nil {
		return nil
	}
	n := int64(*p)
	return &n
}

// knowledgeSchema is what GET /api/v1/knowledge/schema answers: the language's
// vocabulary, derived from the catalogue, so that help, completion and agents read
// it instead of guessing.
type knowledgeSchema struct {
	NodeKinds              []schemaNodeKind `json:"nodeKinds"`
	RelationshipKinds      []schemaRelKind  `json:"relationshipKinds"`
	NodeProperties         []string         `json:"nodeProperties"`
	RelationshipProperties []string         `json:"relationshipProperties"`
	Observed               schemaObserved   `json:"observed"`
	Functions              []string         `json:"functions"`
	MaxHops                int              `json:"maxHops"`
}

type schemaNodeKind struct {
	Name  string `json:"name"`
	Layer string `json:"layer"`
}

type schemaRelKind struct {
	Name  string   `json:"name"`
	Layer string   `json:"layer"`
	From  []string `json:"from"`
	To    []string `json:"to"`
}

// schemaObserved names the observed properties and what carries them. They are read
// only when a request asks with "observed": true.
type schemaObserved struct {
	NodeProperties         []string `json:"nodeProperties"`
	NodeKinds              []string `json:"nodeKinds"`
	RelationshipProperties []string `json:"relationshipProperties"`
	RelationshipKinds      []string `json:"relationshipKinds"`
}

// handleKnowledgeSchema answers GET /api/v1/knowledge/schema. It reads no node, so
// it needs neither the index nor an audit line.
func (s *Server) handleKnowledgeSchema(w http.ResponseWriter, _ *http.Request) {
	out := knowledgeSchema{
		NodeProperties:         query.NodeProperties,
		RelationshipProperties: query.RelationshipProperties,
		Observed: schemaObserved{
			NodeProperties: query.ObservedNodeProperties, NodeKinds: observedNodeKinds,
			RelationshipProperties: query.ObservedRelationshipProperties, RelationshipKinds: []string{"calls", "uses"},
		},
		Functions: []string{"count", "collect", "min", "max", "sum", "avg", "length", "nodes", "relationships"},
		MaxHops:   cypher.MaxHops,
	}
	for _, k := range graphmodel.Kinds() {
		out.NodeKinds = append(out.NodeKinds, schemaNodeKind{Name: k.Name, Layer: string(k.Layer)})
	}
	for _, k := range graphmodel.EdgeKinds() {
		out.RelationshipKinds = append(out.RelationshipKinds, schemaRelKind{Name: k.Name, Layer: string(k.Layer), From: k.From, To: k.To})
	}
	httpapi.JSON(w, http.StatusOK, out)
}
