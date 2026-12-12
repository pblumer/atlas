package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/pblumer/atlas/api/capability"
	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/compiler"
)

// ownedKinds are the node kinds whose owners live in this package (ADR-0420 §1). The
// asserted kinds are the native store's.
var ownedKinds = []string{
	"application", "process", "definition", "worker", "decision",
	"capability", "valuestream", "stage", "class", "activity",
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
	activities         []factActivity
	calls              []factCall
	workers            []factUse // configured worker names (ADR-0203)
	decisions          []factUse // decision ids
}

// factActivity is a task, subprocess or call activity of the process's current
// version (ADR-0597), named as the model names it.
type factActivity struct {
	at   factElement
	name string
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
	typ, _ := bpmnElementType(cp.Node(i).Type)
	if typ == "subProcess" && cp.IsTransaction(i) {
		typ = "transaction"
	}
	return factElement{cp.ElementBpmnId(i), typ}
}

// bpmnElementType is the BPMN XML's name for an activity's type, and whether the
// type is an activity at all: a task of any kind, a subprocess or a call activity
// (ADR-0597). The compiler splits some of the modeller's
// types by how they run (a service task run by a worker, by a script job, or
// simulated), so those are spelled as the modeller wrote them. A manual task
// compiles to a plain task and reads "task".
func bpmnElementType(t compiler.BpmnType) (string, bool) {
	switch t {
	case compiler.TypeServiceTask, compiler.TypeConnectorTask, compiler.TypeMockupTask:
		return "serviceTask", true
	case compiler.TypeScriptTask, compiler.TypeScriptJobTask:
		return "scriptTask", true
	case compiler.TypeBusinessRuleTask:
		return "businessRuleTask", true
	case compiler.TypeUserTask:
		return "userTask", true
	case compiler.TypeSendTask:
		return "sendTask", true
	case compiler.TypeReceiveTask:
		return "receiveTask", true
	case compiler.TypeTask:
		return "task", true
	case compiler.TypeSubProcess:
		return "subProcess", true
	case compiler.TypeAdHocSubProcess:
		return "adHocSubProcess", true
	case compiler.TypeCallActivity:
		return "callActivity", true
	}
	return "", false
}

// activitiesOf lists the activities of d's compiled process, named from its
// document (elementNamesOnLoop), or by their id where the model names none.
func (s *Server) activitiesOf(d *deployment) []factActivity {
	names := s.elementNamesOnLoop(d)
	var out []factActivity
	for i := range int32(d.cp.NodeCount()) {
		if _, ok := bpmnElementType(d.cp.Node(i).Type); !ok {
			continue
		}
		// An id the identity grammar cannot carry is left out by graph(), with its edges.
		at := elementOf(d.cp, i)
		name := names[at.id]
		if name == "" {
			name = at.id
		}
		out = append(out, factActivity{at, name})
	}
	return out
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
		p := factProcess{app: app, process: pid, name: d.Name, activities: s.activitiesOf(d)}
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
	// A task may name a decision by its FEEL identifier rather than the label it is
	// published under (ADR-0385); its use is drawn against the label, the one node
	// the decision has, as the starmap draws it.
	published := map[string]string{}
	for _, d := range s.dmnRegistry.DeployedDecisions() {
		f.decisions = append(f.decisions, factNamed{d.ID, d.Name})
		for _, alias := range d.Aliases {
			published[alias] = d.ID
		}
	}
	for _, d := range f.decisions {
		published[d.id] = d.id // a label is never read as another decision's identifier
	}
	for i := range f.processes {
		for j, u := range f.processes[i].decisions {
			if label, ok := published[u.name]; ok {
				f.processes[i].decisions[j].name = label
			}
		}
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
	activity := func(p factProcess, at factElement) (graphmodel.ID, error) {
		return graphmodel.New("activity", p.app, p.process, at.id)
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
		// The activities, and what they call and use: the same relationships the
		// process has, read once more from the element itself, so the process-level
		// ones stay the process's summary (ADR-0597 §2).
		for _, a := range p.activities {
			id, err := activity(p, a.at)
			if err == nil && err1 == nil {
				g.nodes[id] = graphmodel.Node{ID: id, State: graphmodel.Resolved, Label: a.name, ElementType: a.at.typ}
			}
			edge("contains", "derived", proc, id, err1, err)
		}
		for _, c := range p.calls {
			to, err := graphmodel.New("process", c.app, c.process)
			edge("calls", "derived", proc, to, err1, err, c.at)
			from, errA := activity(p, c.at)
			edge("calls", "derived", from, to, errA, err, c.at)
		}
		for _, w := range p.workers {
			to, err := graphmodel.New("worker", w.name)
			edge("uses", "derived", proc, to, err1, err, w.at)
			from, errA := activity(p, w.at)
			edge("uses", "derived", from, to, errA, err, w.at)
		}
		for _, d := range p.decisions {
			to, err := graphmodel.New("decision", d.name)
			edge("uses", "derived", proc, to, err1, err, d.at)
			from, errA := activity(p, d.at)
			edge("uses", "derived", from, to, errA, err, d.at)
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
