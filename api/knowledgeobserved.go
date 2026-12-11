package api

import (
	"context"
	"slices"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/query"
	"github.com/pblumer/atlas/api/panorama"
)

// Observed numbers on knowledge answers (ADR-0591 §2, AKE7 PR 2).
//
// A query or projection answer carries them only when the request asks with
// "observed": true. They are read from the counters the starmap reads (ADR-0080,
// ADR-0400) in one run-loop turn, after the answer is authorized, and only for what
// the answer holds: every node and edge in an answer is one the caller may see, so
// nothing here is read for a node they may not. No instance becomes a node
// (ADR-0420 §4).

// knowledgeObserved is the observed block of one answer.
type knowledgeObserved struct {
	// ObservedAt is when the numbers were read, in Unix seconds.
	ObservedAt int64 `json:"observedAt"`
	// Partial is true when the incident scan stopped at its bound, as on the
	// starmap: a process's incident count may then be low.
	Partial bool `json:"partial,omitempty"`
	// Nodes are the observed numbers of the answer's process, worker and decision
	// nodes, by id. A node no owner holds has none.
	Nodes map[string]observedNode `json:"nodes"`
	// Edges are the traversal counts of the answer's calls and uses edges.
	Edges []observedEdge `json:"edges"`
	// Clusters are, in a clustered projection, the numbers of each application
	// cluster summed over its visible processes (ADR-draft-atlas-graph-estate-map §1).
	// A cluster none of whose processes has numbers is left out.
	Clusters map[string]observedCluster `json:"clusters,omitempty"`
}

// observedCluster is an application cluster's processes' numbers summed, and the
// worst of their severities.
type observedCluster struct {
	Live      int    `json:"live"`
	Completed int    `json:"completed"`
	Incidents int    `json:"incidents,omitempty"`
	Severity  string `json:"severity"`
}

// clusterObserved sums nodes, the numbers read for processes, into the clusters
// procs names them under.
func clusterObserved(procs map[string][]string, nodes map[string]observedNode) map[string]observedCluster {
	out := map[string]observedCluster{}
	for c, ids := range procs {
		var sum observedCluster
		seen := false
		for _, id := range ids {
			n, ok := nodes[id]
			if !ok {
				continue
			}
			if n.Live != nil {
				sum.Live += *n.Live
			}
			if n.Completed != nil {
				sum.Completed += *n.Completed
			}
			sum.Incidents += n.Incidents
			if !seen || panorama.SeverityRank(n.Severity) > panorama.SeverityRank(sum.Severity) {
				sum.Severity = n.Severity
			}
			seen = true
		}
		if seen {
			out[c] = sum
		}
	}
	return out
}

// observedNode is one node's numbers, as the starmap's node for the same thing
// carries them.
type observedNode struct {
	// Live and Completed are a process's running and finished instances, absent when
	// the counters could not be read, which is not the same as zero.
	Live         *int  `json:"live,omitempty"`
	Completed    *int  `json:"completed,omitempty"`
	LastActivity int64 `json:"lastActivity,omitempty"` // Unix nanoseconds
	Incidents    int   `json:"incidents,omitempty"`
	// State is the observation state (ADR-0189 §6), Severity its class (ADR-0211 §4),
	// and Reason the sentence behind it.
	State    string `json:"state"`
	Severity string `json:"severity"`
	Reason   string `json:"reason,omitempty"`
}

// observedEdge is how often an edge was taken since its process was deployed
// (ADR-0400). An edge whose counter could not be read is left out.
type observedEdge struct {
	Edge       string `json:"edge"`
	From       string `json:"from"`
	To         string `json:"to"`
	Element    string `json:"element,omitempty"` // the element it is read from, when it has one
	Taken      int64  `json:"taken"`
	TakenSince int64  `json:"takenSince"` // Unix seconds, the deployment's
}

// observedNodeKinds are the kinds that carry numbers.
var observedNodeKinds = []string{"process", "worker", "decision"}

// observe reads the numbers for nodes and edges in one run-loop turn. Edges other
// than calls and uses from a process carry none.
func (s *Server) observe(ctx context.Context, nodes []string, edges []query.Via) (*knowledgeObserved, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out *knowledgeObserved
	err := errServerClosed
	s.do(func() { out, err = s.readObserved(nodes, edges, time.Now()) })
	return out, err
}

// readObserved is observe's turn. Run-loop goroutine only.
func (s *Server) readObserved(nodes []string, edges []query.Via, now time.Time) (*knowledgeObserved, error) {
	out := &knowledgeObserved{ObservedAt: now.Unix(), Nodes: map[string]observedNode{}, Edges: []observedEdge{}}
	r, err := s.observedReader()
	if err != nil {
		return nil, err
	}
	for _, raw := range nodes {
		id, err := graphmodel.Parse(raw)
		if err != nil || !slices.Contains(observedNodeKinds, id.Kind()) {
			continue
		}
		if n, ok, err := r.node(id); err != nil {
			return nil, err
		} else if ok {
			out.Nodes[raw] = n
		}
	}
	out.Partial = r.partial
	for _, e := range edges {
		taken, since, ok, err := r.taken(e)
		if err != nil {
			return nil, err
		}
		if ok {
			out.Edges = append(out.Edges, observedEdge{Edge: e.Edge, From: e.From, To: e.To, Element: e.Element, Taken: taken, TakenSince: since})
		}
	}
	return out, nil
}

// observedReader holds what one turn reads once: applications by key, workers by
// name, and, on first need, the incident tally and each definition's visits.
type observedReader struct {
	s         *Server
	appOf     map[string]string // project id -> application key
	workers   map[string]connector
	held      map[string]bool
	polled    bool
	overrides map[string]callOverride
	incidents map[uint64]incidentTally
	partial   bool
	visits    map[uint64]map[int32]int64
}

func (s *Server) observedReader() (*observedReader, error) {
	byKey, err := s.projectsByKey()
	if err != nil {
		return nil, err
	}
	r := &observedReader{s: s, appOf: make(map[string]string, len(byKey)), visits: map[uint64]map[int32]int64{}}
	for key, p := range byKey {
		r.appOf[p.ID] = key
	}
	return r, nil
}

// deployment is the current deployment of process:<app>/<pid>, as the knowledge
// graph names one, or nil.
func (r *observedReader) deployment(id graphmodel.ID) *deployment {
	parts := id.Parts()
	d := r.s.latestDeploymentByProcessID(parts[1])
	if d == nil || d.cp == nil || r.appOf[d.ProjectID] != parts[0] {
		return nil
	}
	return d
}

func (r *observedReader) node(id graphmodel.ID) (observedNode, bool, error) {
	switch id.Kind() {
	case "process":
		d := r.deployment(id)
		if d == nil {
			return observedNode{}, false, nil
		}
		if r.incidents == nil {
			var err error
			if r.incidents, r.partial, err = r.s.incidentsByDefinition(); err != nil {
				return observedNode{}, false, err
			}
		}
		tally := r.incidents[d.Key]
		state, reason := processStatus(tally.Count)
		n := observedNode{Incidents: tally.Count, State: state, Severity: panorama.SeverityOf(state), Reason: reason}
		if rt := r.s.processRuntime(d.Key); rt != nil {
			n.Live, n.Completed, n.LastActivity = &rt.Running, &rt.Finished, rt.LastActivity
		}
		return n, true, nil
	case "worker":
		if r.workers == nil {
			all, err := r.s.connectors.LoadAll()
			if err != nil {
				return observedNode{}, false, err
			}
			r.workers = make(map[string]connector, len(all))
			for _, w := range all {
				r.workers[w.Name] = w
			}
			r.held, r.polled = r.s.workerHoldings()
		}
		w, ok := r.workers[id.Parts()[0]]
		if !ok {
			return observedNode{}, false, nil
		}
		state, reason := r.s.workerStatus(w.Kind, w.Name, r.polled, r.held)
		return observedNode{State: state, Severity: panorama.SeverityOf(state), Reason: reason}, true, nil
	default: // decision: deployed decisions have no observation here, as on the starmap
		for _, d := range r.s.dmnRegistry.DeployedDecisions() {
			if d.ID == id.Parts()[0] {
				return observedNode{State: panorama.StateUnbound, Severity: panorama.SeverityOf(panorama.StateUnbound)}, true, nil
			}
		}
		return observedNode{}, false, nil
	}
}

// taken sums the activations of the elements behind a calls or uses edge from a
// process, over its current deployment, as the starmap's edge does (ADR-0400). An
// edge read from one element counts that element alone
// (ADR-0595).
func (r *observedReader) taken(e query.Via) (taken, since int64, ok bool, err error) {
	if e.Edge != "calls" && e.Edge != "uses" {
		return 0, 0, false, nil
	}
	from, err1 := graphmodel.Parse(e.From)
	to, err2 := graphmodel.Parse(e.To)
	if err1 != nil || err2 != nil || from.Kind() != "process" {
		return 0, 0, false, nil
	}
	d := r.deployment(from)
	if d == nil {
		return 0, 0, false, nil
	}
	visits, read := r.visits[d.Key]
	if !read {
		visits = r.s.elementVisits(d.Key)
		r.visits[d.Key] = visits
	}
	if visits == nil {
		return 0, 0, false, nil
	}
	var elements []int32
	switch to.Kind() {
	case "process":
		if elements, err = r.callsTo(d, from.Parts()[0], to); err != nil {
			return 0, 0, false, err
		}
	case "worker":
		for _, w := range workerRefs(d.cp) {
			if w.Name == to.Parts()[0] {
				elements = append(elements, w.ElementIndex)
			}
		}
	case "decision":
		for _, ref := range decisionRefs(d.cp) {
			if ref.DecisionID == to.Parts()[0] {
				elements = append(elements, ref.ElementIndex)
			}
		}
	}
	for _, el := range elements {
		if e.Element == "" || d.cp.ElementBpmnId(el) == e.Element {
			taken += visits[el]
		}
	}
	return taken, d.DeployedAt, true, nil
}

// callsTo is the call activities of d that reach to, resolved as the knowledge graph
// resolves them: through the call overrides to the deployment they reach, and to
// the caller's own application when nothing is deployed.
func (r *observedReader) callsTo(d *deployment, app string, to graphmodel.ID) ([]int32, error) {
	if r.overrides == nil {
		all, err := r.s.callOverrides.LoadAll()
		if err != nil {
			return nil, err
		}
		r.overrides = make(map[string]callOverride, len(all))
		for _, ov := range all {
			r.overrides[ov.CalledProcessID] = ov
		}
	}
	var out []int32
	for _, ca := range d.cp.CallActivities() {
		tapp, tpid := app, ca.CalledProcessId
		var ov *callOverride
		if o, ok := r.overrides[ca.CalledProcessId]; ok {
			ov = &o
		}
		if t := r.s.resolveEffectiveTarget(ca.CalledProcessId, ov); t != nil {
			if key, ok := r.appOf[t.ProjectID]; ok {
				tapp, tpid = key, t.ProcessID
			}
		}
		if to.Parts()[0] == tapp && to.Parts()[1] == tpid {
			out = append(out, ca.ElementIndex)
		}
	}
	return out, nil
}
