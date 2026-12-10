package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/api/capability"
	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/compiler"
)

// ownedKinds are the node kinds whose owners live in this package (ADR-0420 §1). The
// asserted kinds are the native store's.
var ownedKinds = []string{
	"application", "process", "definition", "worker", "decision",
	"capability", "valuestream", "stage", "class",
}

// ownedResolver resolves the owned kinds from the stores that own them, as they are
// now (ADR-0420 §1, AKE10 PR 2). It reads every owner in one run-loop turn per call,
// into an [ownedGraph], and answers from that: the walk itself runs on the index
// (PR 5), so a call here is a rebuild or a single lookup, not a step of a walk.
//
// It never decides visibility (ADR-0587 §1): knowledgeAuthorizer does, for what it
// resolved. It also implements index.Source, so the index is built from it. The
// server registers it when the knowledge engine is activated (AKE10 PR 7).
type ownedResolver struct{ s *Server }

func (ownedResolver) Kinds() []string { return slices.Clone(ownedKinds) }

// Resolve writes one node per id. An id of an owned kind that no owner holds is
// Unresolved; an id of another kind is an error, because the registry never routes
// one here.
func (r ownedResolver) Resolve(ctx context.Context, ids []graphmodel.ID, out []graphmodel.Node) error {
	for _, id := range ids {
		if !slices.Contains(ownedKinds, id.Kind()) {
			return fmt.Errorf("%w: %q is not an owned kind", graphmodel.ErrUnknownKind, id.Kind())
		}
	}
	g, err := r.s.ownedGraph(ctx)
	if err != nil {
		return err
	}
	for i, id := range ids {
		if n, ok := g.nodes[id]; ok {
			out[i] = n
		} else {
			out[i] = graphmodel.Node{ID: id, State: graphmodel.Unresolved}
		}
	}
	return nil
}

// Neighbours calls fn with each edge at id of the given kinds in the direction. No
// kinds means every kind.
func (r ownedResolver) Neighbours(ctx context.Context, id graphmodel.ID, dir graphmodel.Direction, edgeKinds []string, fn func(graphmodel.Edge) error) error {
	g, err := r.s.ownedGraph(ctx)
	if err != nil {
		return err
	}
	for _, e := range g.edges {
		if len(edgeKinds) > 0 && !slices.Contains(edgeKinds, e.Kind) {
			continue
		}
		if (dir != graphmodel.In && e.From == id) || (dir != graphmodel.Out && e.To == id) {
			if err := fn(e); err != nil {
				return err
			}
		}
	}
	return nil
}

// Scan enumerates every owned node and edge, for the index's build.
func (r ownedResolver) Scan(ctx context.Context, node func(graphmodel.Node) error, edge func(graphmodel.Edge) error) error {
	g, err := r.s.ownedGraph(ctx)
	if err != nil {
		return err
	}
	for _, id := range g.order {
		if err := node(g.nodes[id]); err != nil {
			return err
		}
	}
	for _, e := range g.edges {
		if err := edge(e); err != nil {
			return err
		}
	}
	return nil
}

// errServerClosed is a read of the owners asked for while the server shuts down: the
// run loop no longer takes turns, so there is nothing to read them with.
var errServerClosed = errors.New("api: the server is shutting down")

// ownedGraph reads the owners in one run-loop turn.
func (s *Server) ownedGraph(ctx context.Context) (*ownedGraph, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var g *ownedGraph
	err := errServerClosed
	s.do(func() {
		var f ownedFacts
		if f, err = s.readOwnedFacts(); err == nil {
			g = f.graph()
		}
	})
	return g, err // s.do returns without running fn once the server is closing
}

// ownedFacts is what the owners hold, already in the vocabulary of canonical ids:
// applications by portable key, processes and classes under their application's key.
type ownedFacts struct {
	apps        []factApp
	definitions []factDefinition
	processes   []factProcess // the current version of each process
	workers     []factNamed
	decisions   []factNamed
	caps        []capability.Capability
	streams     []capability.ValueStream
	classes     []factClass
}

type factApp struct{ key, name string }

type factDefinition struct {
	app, process, name string
	version            int32
}

type factProcess struct {
	app, process, name string
	calls              []factCall
	workers            []factUse // configured worker names (ADR-0203)
	decisions          []factUse // decision ids
}

// factCall is a call activity's target as the override store resolves it: found is
// false for a target nobody deployed, which is then named under the caller's key.
type factCall struct {
	app, process string
	found        bool
	at           factElement
}

// factUse is a worker or decision a process uses, and the element that uses it.
type factUse struct {
	name string
	at   factElement
}

// factElement is the BPMN element an edge is read from: its id and its type.
type factElement struct{ id, typ string }

// elementOf is the element at index i of cp, its type spelled as the BPMN XML does.
func elementOf(cp *compiler.CompiledProcess, i int32) factElement {
	return factElement{cp.ElementBpmnId(i), bpmnElementType(cp.Node(i).Type)}
}

// bpmnElementType is the BPMN XML's name for the element types that call or use
// something. The compiler's own names for a service task run by a worker are not the
// modeller's, so they are spelled as the modeller wrote them.
func bpmnElementType(t compiler.BpmnType) string {
	switch t {
	case compiler.TypeCallActivity:
		return "callActivity"
	case compiler.TypeConnectorTask:
		return "serviceTask"
	case compiler.TypeBusinessRuleTask:
		return "businessRuleTask"
	case compiler.TypeAdHocSubProcess:
		return "adHocSubProcess"
	}
	s := t.String()
	return strings.ToLower(s[:1]) + s[1:]
}

type factNamed struct{ id, name string }

type factClass struct{ app, id, name string }

// readOwnedFacts reads every owner. Run-loop goroutine only. An application without
// a portable key cannot be named by a canonical id, and a read must not mint one
// (applicationKeyFor would save it), so it and what lives in it are left out, as
// knowledgeAuthorizer denies them.
func (s *Server) readOwnedFacts() (ownedFacts, error) {
	var f ownedFacts
	byKey, err := s.projectsByKey()
	if err != nil {
		return f, err
	}
	keyOf := make(map[string]string, len(byKey)) // project id -> key
	for key, p := range byKey {
		keyOf[p.ID] = key
		f.apps = append(f.apps, factApp{key, p.Name})
	}
	overrides, err := s.callOverrides.LoadAll()
	if err != nil {
		return f, err
	}
	ovByPID := make(map[string]callOverride, len(overrides))
	for _, ov := range overrides {
		ovByPID[ov.CalledProcessID] = ov
	}
	for _, k := range s.order {
		d := s.deployments[k]
		if app, ok := keyOf[d.ProjectID]; ok {
			f.definitions = append(f.definitions, factDefinition{app, d.ProcessID, d.Name, d.Version})
		}
	}
	// One node per process at its current version, as the landscape has it. A
	// deactivated process (ADR-0119) is still held, so it stays resolved.
	for _, pid := range slices.Sorted(maps.Keys(s.versions)) {
		d := s.latestDeploymentByProcessID(pid)
		if d == nil || d.cp == nil {
			continue
		}
		app, ok := keyOf[d.ProjectID]
		if !ok {
			continue
		}
		p := factProcess{app: app, process: pid, name: d.Name}
		for _, ca := range d.cp.CallActivities() {
			call := factCall{app: app, process: ca.CalledProcessId, at: elementOf(d.cp, ca.ElementIndex)}
			var ov *callOverride
			if o, ok := ovByPID[ca.CalledProcessId]; ok {
				ov = &o
			}
			if t := s.resolveEffectiveTarget(ca.CalledProcessId, ov); t != nil {
				if tapp, ok := keyOf[t.ProjectID]; ok {
					call = factCall{app: tapp, process: t.ProcessID, found: true, at: call.at}
				}
			}
			p.calls = append(p.calls, call)
		}
		for _, w := range workerRefs(d.cp) {
			p.workers = append(p.workers, factUse{w.Name, elementOf(d.cp, w.ElementIndex)})
		}
		for _, dr := range decisionRefs(d.cp) {
			p.decisions = append(p.decisions, factUse{dr.DecisionID, elementOf(d.cp, dr.ElementIndex)})
		}
		f.processes = append(f.processes, p)
	}
	workers, err := s.connectors.LoadAll()
	if err != nil {
		return f, err
	}
	for _, w := range workers {
		f.workers = append(f.workers, factNamed{w.Name, w.Name})
	}
	for _, d := range s.dmnRegistry.DeployedDecisions() {
		f.decisions = append(f.decisions, factNamed{d.ID, d.Name})
	}
	caps, err := s.capabilityRecords.LoadAll()
	if err != nil {
		return f, err
	}
	overlay, err := s.bundledRealizations.Overlay()
	if err != nil {
		return f, err
	}
	f.caps = capability.WithBundled(caps, overlay)
	if f.streams, err = s.valueStreamRecords.LoadAll(); err != nil {
		return f, err
	}
	models, err := s.infomodel.ModelsOnLoop()
	if err != nil {
		return f, err
	}
	for _, m := range models {
		if app, ok := keyOf[m.ApplicationID]; ok {
			for _, c := range m.Classes {
				f.classes = append(f.classes, factClass{app, c.ID, c.Name})
			}
		}
	}
	return f, nil
}

// ownedGraph is the owners' nodes and edges at one moment.
type ownedGraph struct {
	nodes map[graphmodel.ID]graphmodel.Node
	order []graphmodel.ID // nodes in canonical order
	edges []graphmodel.Edge
}

// graph turns the facts into nodes and edges. A thing whose name its kind's grammar
// cannot carry, such as a worker named with a space, cannot be addressed and is left
// out; an edge to it is dropped with it. A node something names and no owner holds
// is not made up here: the index keeps it as Unresolved.
func (f ownedFacts) graph() *ownedGraph {
	g := &ownedGraph{nodes: map[graphmodel.ID]graphmodel.Node{}}
	node := func(kind, label string, state graphmodel.State, parts ...string) {
		if id, err := graphmodel.New(kind, parts...); err == nil {
			g.nodes[id] = graphmodel.Node{ID: id, State: state, Label: label}
		}
	}
	edge := func(kind, provenance string, from, to graphmodel.ID, err1, err2 error, at ...factElement) {
		if err1 == nil && err2 == nil {
			e := graphmodel.Edge{Kind: kind, From: from, To: to, Provenance: provenance}
			if len(at) > 0 {
				e.Element, e.ElementType = at[0].id, at[0].typ
			}
			g.edges = append(g.edges, e)
		}
	}
	for _, a := range f.apps {
		node("application", a.name, graphmodel.Resolved, a.key)
	}
	for _, d := range f.definitions {
		v := strconv.FormatInt(int64(d.version), 10)
		node("definition", d.name, graphmodel.Resolved, d.app, d.process, v)
		def, err1 := graphmodel.New("definition", d.app, d.process, v)
		proc, err2 := graphmodel.New("process", d.app, d.process)
		edge("version-of", "derived", def, proc, err1, err2)
	}
	for _, p := range f.processes {
		node("process", p.name, graphmodel.Resolved, p.app, p.process)
		proc, err1 := graphmodel.New("process", p.app, p.process)
		app, err2 := graphmodel.New("application", p.app)
		edge("contains", "derived", app, proc, err2, err1)
		for _, c := range p.calls {
			to, err := graphmodel.New("process", c.app, c.process)
			edge("calls", "derived", proc, to, err1, err, c.at)
		}
		for _, w := range p.workers {
			to, err := graphmodel.New("worker", w.name)
			edge("uses", "derived", proc, to, err1, err, w.at)
		}
		for _, d := range p.decisions {
			to, err := graphmodel.New("decision", d.name)
			edge("uses", "derived", proc, to, err1, err, d.at)
		}
	}
	for _, w := range f.workers {
		node("worker", w.name, graphmodel.Resolved, w.id)
	}
	for _, d := range f.decisions {
		node("decision", d.name, graphmodel.Resolved, d.id)
	}
	for _, c := range f.caps {
		node("capability", c.Name, graphmodel.Resolved, c.Key)
		capID, err1 := graphmodel.New("capability", c.Key)
		for _, req := range c.Requires {
			to, err := graphmodel.New("capability", req)
			edge("requires", "authored", capID, to, err1, err)
		}
		for _, r := range c.Realizations {
			provenance := "authored"
			if r.BundledBy != "" {
				provenance = "taken"
			}
			switch r.Kind {
			case capability.RealizationProcess:
				from, err := graphmodel.New("process", r.ApplicationKey, r.ProcessID)
				edge("realizes", provenance, from, capID, err, err1)
			case capability.RealizationWorker:
				from, err := graphmodel.New("worker", r.WorkerRef)
				edge("realizes", provenance, from, capID, err, err1)
			}
		}
	}
	for _, vs := range f.streams {
		node("valuestream", vs.Name, graphmodel.Resolved, vs.Key)
		vsID, err1 := graphmodel.New("valuestream", vs.Key)
		for _, st := range vs.Stages {
			node("stage", st.Name, graphmodel.Resolved, vs.Key, st.Key)
			stID, err2 := graphmodel.New("stage", vs.Key, st.Key)
			edge("has-stage", "authored", vsID, stID, err1, err2)
			for _, c := range st.Capabilities {
				to, err := graphmodel.New("capability", c)
				edge("needs", "authored", stID, to, err2, err)
			}
		}
	}
	for _, c := range f.classes {
		node("class", c.name, graphmodel.Resolved, c.app, c.id)
		app, err1 := graphmodel.New("application", c.app)
		to, err2 := graphmodel.New("class", c.app, c.id)
		edge("contains", "derived", app, to, err1, err2)
	}
	for id := range g.nodes {
		g.order = append(g.order, id)
	}
	slices.SortFunc(g.order, func(a, b graphmodel.ID) int { return cmp.Compare(a.String(), b.String()) })
	return g
}
