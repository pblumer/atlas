package panorama

import (
	"encoding/json"
	"strings"
	"testing"
)

// app builds one visible application with the given id and name.
func app(id, name string) Application {
	return Application{ID: id, Name: name, CanView: true}
}

// proc builds one visible deployed process owned by an application.
func proc(key uint64, processID, name, appID string, calls ...Call) Process {
	return Process{
		Key: key, ProcessID: processID, Name: name, Version: 1,
		ApplicationID: appID, CanView: true, Calls: calls,
	}
}

// nodeByID finds a node, failing the test when it is absent.
func nodeByID(t *testing.T, g Graph, id string) Node {
	t.Helper()
	for _, n := range g.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %q in %#v", id, g.Nodes)
	return Node{}
}

// hasEdge reports whether the graph carries exactly this edge.
func hasEdge(g Graph, from, to, kind string) bool {
	for _, e := range g.Edges {
		if e.From == from && e.To == to && e.Kind == kind {
			return true
		}
	}
	return false
}

// kindsOf counts nodes per kind, so a test can assert a shape without pinning ids.
func kindsOf(g Graph) map[string]int {
	out := map[string]int{}
	for _, n := range g.Nodes {
		out[n.Kind]++
	}
	return out
}

// TestDeriveGraphEmptyLandscapeRendersEmptyGraph pins the cold-start case the whole
// slice exists for: a server where nobody has modeled anything still answers, and it
// answers with empty collections rather than nulls — the mesh renderer iterates them.
func TestDeriveGraphEmptyLandscapeRendersEmptyGraph(t *testing.T) {
	g := DeriveGraph(Landscape{}, Options{})

	if len(g.Nodes) != 0 || len(g.Edges) != 0 {
		t.Fatalf("empty landscape produced %d nodes and %d edges", len(g.Nodes), len(g.Edges))
	}
	body, err := json.Marshal(g)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(body), `"nodes":[]`) || !strings.Contains(string(body), `"edges":[]`) {
		t.Errorf("empty graph marshals as %s — nodes and edges must be [], never null", body)
	}
}

// TestDeriveGraphContainsProcessesInTheirApplication covers the structural spine:
// an application node per application, a process node per deployment, and a
// containment edge between them. Everything derived carries derived provenance —
// nothing in this slice is modeled yet (ADR-0211 §2).
func TestDeriveGraphContainsProcessesInTheirApplication(t *testing.T) {
	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes: []Process{
			proc(1, "invoice", "Invoice", "a1"),
			proc(2, "dunning", "Dunning", "a1"),
		},
	}, Options{})

	if got := kindsOf(g); got[KindApplication] != 1 || got[KindProcess] != 2 {
		t.Fatalf("node kinds = %v, want 1 application and 2 processes", got)
	}
	if !hasEdge(g, "application:a1", "process:1", EdgeContains) ||
		!hasEdge(g, "application:a1", "process:2", EdgeContains) {
		t.Errorf("containment edges missing from %#v", g.Edges)
	}
	for _, n := range g.Nodes {
		if n.Provenance != ProvenanceDerived {
			t.Errorf("node %q provenance = %q, want %q", n.ID, n.Provenance, ProvenanceDerived)
		}
	}
}

// TestDeriveGraphCarriesTheApplicationKey: an application node names the portable
// key the knowledge graph knows it by, so a link from there can find it here. A hidden
// application is not drawn at all, so its key goes nowhere.
func TestDeriveGraphCarriesTheApplicationKey(t *testing.T) {
	keyed := app("a1", "Billing")
	keyed.Key = "billing"
	hidden := Application{ID: "a2", Name: "HR", Key: "hr"}
	g := DeriveGraph(Landscape{Applications: []Application{keyed, app("a3", "Unkeyed"), hidden}}, Options{})
	if got := nodeByID(t, g, "application:a1").Key; got != "billing" {
		t.Errorf("key = %q, want billing", got)
	}
	if got := nodeByID(t, g, "application:a3").Key; got != "" {
		t.Errorf("an unkeyed application has key %q", got)
	}
	raw, _ := json.Marshal(g)
	if strings.Contains(string(raw), `"hr"`) {
		t.Errorf("a hidden application's key left the server: %s", raw)
	}
}

// TestDeriveGraphDrawsResolvedCallActivityEdges is the claim that makes the mesh
// worth building: a call activity is a dependency Atlas can point at, so it becomes
// an edge between the two deployments the call actually resolves to.
func TestDeriveGraphDrawsResolvedCallActivityEdges(t *testing.T) {
	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes: []Process{
			proc(1, "invoice", "Invoice", "a1", Call{ElementID: "Call_1", CalledProcessID: "dunning", TargetKey: 2}),
			proc(2, "dunning", "Dunning", "a1"),
		},
	}, Options{})

	if !hasEdge(g, "process:1", "process:2", EdgeCalls) {
		t.Errorf("call edge missing from %#v", g.Edges)
	}
	if got := kindsOf(g); got[KindRestricted] != 0 || got[KindUnresolved] != 0 {
		t.Errorf("a fully resolved, visible call produced placeholders: %v", got)
	}
}

// TestDeriveGraphKeepsTheEdgeToARestrictedTarget is ADR-0211 §3's rule. Dropping the
// edge would render "this process depends on nothing", which is a false statement
// when it means "you may not see what it depends on" — and unlike a missing edge, a
// placeholder is visible incompleteness.
func TestDeriveGraphKeepsTheEdgeToARestrictedTarget(t *testing.T) {
	hidden := proc(2, "dunning", "Dunning", "a2")
	hidden.CanView = false

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing"), {ID: "a2", Name: "Collections"}},
		Processes: []Process{
			proc(1, "invoice", "Invoice", "a1", Call{ElementID: "Call_1", CalledProcessID: "dunning", TargetKey: 2}),
			hidden,
		},
	}, Options{})

	if got := kindsOf(g); got[KindProcess] != 1 || got[KindRestricted] != 1 {
		t.Fatalf("node kinds = %v, want the caller's own process plus one placeholder", got)
	}
	if g.Restricted != 1 {
		t.Errorf("Restricted = %d, want 1 — the legend states the incompleteness", g.Restricted)
	}
	var placeholder Node
	for _, n := range g.Nodes {
		if n.Kind == KindRestricted {
			placeholder = n
		}
	}
	if !hasEdge(g, "process:1", placeholder.ID, EdgeCalls) {
		t.Errorf("edge to the restricted placeholder missing from %#v", g.Edges)
	}
	// The invisible application must not appear either — it is as hidden as its
	// process, and an application node would name it.
	if got := kindsOf(g); got[KindApplication] != 1 {
		t.Errorf("node kinds = %v, want only the visible application", got)
	}
}

// TestRestrictedPlaceholderDisclosesOnlyItsKind guards the disclosure bound the
// record accepted. Everything that would name the hidden resource — its display
// name, its BPMN process id, its version, its owning application — must be absent
// from the payload, not merely absent from the rendering.
func TestRestrictedPlaceholderDisclosesOnlyItsKind(t *testing.T) {
	hidden := proc(2, "payroll-sensitive", "Payroll", "a2")
	hidden.CanView = false

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing"), {ID: "a2", Name: "HR Confidential"}},
		Processes: []Process{
			proc(1, "invoice", "Invoice", "a1", Call{ElementID: "Call_1", CalledProcessID: "payroll-sensitive", TargetKey: 2}),
			hidden,
		},
	}, Options{})

	body, err := json.Marshal(g)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, leak := range []string{"payroll-sensitive", "Payroll", "HR Confidential", "a2"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("restricted graph leaks %q in %s", leak, body)
		}
	}
}

// TestRestrictedPlaceholdersAreDistinctPerTarget: merging two hidden targets into
// one placeholder would draw a dependency that does not exist, and splitting one
// target across two placeholders would invent a second dependency. Identity is kept
// internally by target key and exposed only as an opaque per-response ordinal.
func TestRestrictedPlaceholdersAreDistinctPerTarget(t *testing.T) {
	hiddenA := proc(2, "alpha", "Alpha", "a2")
	hiddenA.CanView = false
	hiddenB := proc(3, "beta", "Beta", "a2")
	hiddenB.CanView = false

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing"), {ID: "a2", Name: "Hidden"}},
		Processes: []Process{
			proc(1, "caller", "Caller", "a1",
				Call{ElementID: "Call_1", CalledProcessID: "alpha", TargetKey: 2},
				Call{ElementID: "Call_2", CalledProcessID: "beta", TargetKey: 3},
				Call{ElementID: "Call_3", CalledProcessID: "alpha", TargetKey: 2}),
			hiddenA, hiddenB,
		},
	}, Options{})

	if got := kindsOf(g)[KindRestricted]; got != 2 {
		t.Fatalf("restricted placeholders = %d, want 2 — one per distinct hidden target", got)
	}
	if g.Restricted != 2 {
		t.Errorf("Restricted = %d, want 2", g.Restricted)
	}
	// Three call activities, two of them to the same target: two distinct edges.
	calls := 0
	for _, e := range g.Edges {
		if e.Kind == EdgeCalls {
			calls++
		}
	}
	if calls != 2 {
		t.Errorf("call edges = %d, want 2 — repeated calls to one target are one edge", calls)
	}
}

// TestDeriveGraphMarksAnUndeployedCallTargetUnresolved separates "you may not see
// it" from "it is not here". Both are honest answers and they are different ones;
// collapsing them would tell an operator a missing deployment is a permission
// problem. The called process id is safe to carry: it is in the caller's own model.
func TestDeriveGraphMarksAnUndeployedCallTargetUnresolved(t *testing.T) {
	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes: []Process{
			proc(1, "invoice", "Invoice", "a1", Call{ElementID: "Call_1", CalledProcessID: "nowhere"}),
		},
	}, Options{})

	if got := kindsOf(g); got[KindUnresolved] != 1 {
		t.Fatalf("node kinds = %v, want one unresolved node", got)
	}
	n := nodeByID(t, g, "unresolved:process:nowhere")
	if n.Name != "nowhere" {
		t.Errorf("unresolved node name = %q, want the called process id", n.Name)
	}
	if !hasEdge(g, "process:1", "unresolved:process:nowhere", EdgeCalls) {
		t.Errorf("edge to the unresolved target missing from %#v", g.Edges)
	}
}

// TestDeriveGraphIsDeterministic: the same landscape must produce byte-identical
// JSON however the inputs are ordered, or a polling UI redraws on noise and two
// responses cannot be diffed.
func TestDeriveGraphIsDeterministic(t *testing.T) {
	forward := Landscape{
		Applications: []Application{app("a1", "Billing"), app("a2", "Sales")},
		Processes: []Process{
			proc(1, "invoice", "Invoice", "a1", Call{ElementID: "Call_1", CalledProcessID: "order", TargetKey: 2}),
			proc(2, "order", "Order", "a2"),
		},
	}
	reversed := Landscape{
		Applications: []Application{forward.Applications[1], forward.Applications[0]},
		Processes:    []Process{forward.Processes[1], forward.Processes[0]},
	}

	a, err := json.Marshal(DeriveGraph(forward, Options{}))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	b, err := json.Marshal(DeriveGraph(reversed, Options{}))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(a) != string(b) {
		t.Errorf("input order changed the graph:\n %s\n %s", a, b)
	}
}

// TestDeriveGraphClustersOverTheSizeBudget is ADR-0211 §7's honest degrade: over
// budget the mesh collapses to applications and says so, rather than returning a
// hairball the browser cannot lay out or silently truncating to a graph that looks
// complete.
func TestDeriveGraphClustersOverTheSizeBudget(t *testing.T) {
	land := Landscape{Applications: []Application{app("a1", "Billing")}}
	for i := 1; i <= 10; i++ {
		land.Processes = append(land.Processes, proc(uint64(i), "p", "P", "a1"))
	}

	g := DeriveGraph(land, Options{MaxNodes: 5})

	if !g.Clustered {
		t.Error("Clustered = false — over budget the response must say it collapsed")
	}
	if got := kindsOf(g); got[KindProcess] != 0 || got[KindApplication] != 1 {
		t.Fatalf("node kinds = %v, want applications only", got)
	}
	if n := nodeByID(t, g, "application:a1"); n.Children != 10 {
		t.Errorf("Children = %d, want 10 — a collapsed node states what it stands for", n.Children)
	}
	if len(g.Edges) != 0 {
		t.Errorf("collapsed graph carries %d edges, want none between applications yet", len(g.Edges))
	}
}

// TestDeriveGraphKeepsTheApplicationKeyWhenClustered: a collapsed application is still
// the node a link from Atlas Graph has to find, so it names its portable key just as
// the uncollapsed one does. Without it, Open in Starmap found nothing on any estate
// over budget.
func TestDeriveGraphKeepsTheApplicationKeyWhenClustered(t *testing.T) {
	keyed := app("a1", "Billing")
	keyed.Key = "billing"
	land := Landscape{Applications: []Application{keyed, app("a2", "Unkeyed")}}
	for i := 1; i <= 10; i++ {
		land.Processes = append(land.Processes, proc(uint64(i), "p", "P", "a1"))
	}

	g := DeriveGraph(land, Options{MaxNodes: 5})

	if !g.Clustered {
		t.Fatal("Clustered = false, want the collapsed graph")
	}
	if got := nodeByID(t, g, "application:a1").Key; got != "billing" {
		t.Errorf("collapsed key = %q, want billing", got)
	}
	if got := nodeByID(t, g, "application:a2").Key; got != "" {
		t.Errorf("an unkeyed collapsed application has key %q", got)
	}
}

// TestDeriveGraphWithinBudgetIsNotClustered pins the other side of the boundary, so
// the degrade cannot quietly become the normal path.
func TestDeriveGraphWithinBudgetIsNotClustered(t *testing.T) {
	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{proc(1, "invoice", "Invoice", "a1")},
	}, Options{MaxNodes: 5})

	if g.Clustered {
		t.Error("Clustered = true for a graph inside its budget")
	}
	if got := kindsOf(g)[KindProcess]; got != 1 {
		t.Errorf("process nodes = %d, want 1", got)
	}
}

// TestDeriveGraphOmitsAnApplicationTheCallerCannotView keeps the listing filter and
// the graph filter the same one: an application absent from a list must not reappear
// as a node here, and its processes go with it.
func TestDeriveGraphOmitsAnApplicationTheCallerCannotView(t *testing.T) {
	hiddenProc := proc(2, "secret", "Secret", "a2")
	hiddenProc.CanView = false

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing"), {ID: "a2", Name: "Hidden"}},
		Processes:    []Process{proc(1, "invoice", "Invoice", "a1"), hiddenProc},
	}, Options{})

	if got := kindsOf(g); got[KindApplication] != 1 || got[KindProcess] != 1 {
		t.Fatalf("node kinds = %v, want one application and one process", got)
	}
	// Nothing references the hidden pair, so no placeholder is warranted either.
	if g.Restricted != 0 {
		t.Errorf("Restricted = %d, want 0 — an unreferenced hidden resource is simply absent", g.Restricted)
	}
}

// --- Part 2: workers and decisions as dependency nodes ---

// TestDeriveGraphDrawsWorkerDependencies: a model names a worker by name only and
// cannot tell whether that name is configured anywhere (ADR-0036/0041). The mesh is
// on the outside, where the configured workers are, so it can answer — which is the
// whole reason the references are enumerable (ADR-0158).
func TestDeriveGraphDrawsWorkerDependencies(t *testing.T) {
	p := proc(1, "invoice", "Invoice", "a1")
	p.Workers = []WorkerUse{{ElementID: "Task_1", Name: "billing-rest", TargetID: "c1"}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{p},
		Workers:      []Worker{{ID: "c1", Name: "billing-rest", Type: "rest", CanView: true}},
	}, Options{})

	if n := nodeByID(t, g, "worker:c1"); n.Kind != KindWorker || n.Name != "billing-rest" {
		t.Errorf("worker node = %+v", n)
	}
	if !hasEdge(g, "process:1", "worker:c1", EdgeUses) {
		t.Errorf("worker edge missing from %#v", g.Edges)
	}
}

// TestWorkerNodeCarriesNoEndpointOrCredential is the disclosure bound. A worker
// record holds an endpoint and a credential reference; neither belongs in a
// landscape picture that anyone with modeler access can open, and an internal
// hostname is exactly what ADR-0211 §10 keeps out of an export. The assertion is on
// the marshalled payload, not on the rendering.
func TestWorkerNodeCarriesNoEndpointOrCredential(t *testing.T) {
	p := proc(1, "invoice", "Invoice", "a1")
	p.Workers = []WorkerUse{{ElementID: "Task_1", Name: "billing-rest", TargetID: "c1"}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{p},
		Workers: []Worker{{
			ID: "c1", Name: "billing-rest", Type: "rest", CanView: true,
			Endpoint: "https://internal-billing.corp.example/api", CredentialsRef: "vault://billing",
		}},
	}, Options{})

	body, err := json.Marshal(g)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, leak := range []string{"internal-billing", "corp.example", "vault://billing", "CredentialsRef", "endpoint"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("worker node leaks %q in %s", leak, body)
		}
	}
}

// TestDeriveGraphMarksAnUnconfiguredWorkerUnresolved is the operational answer
// the model cannot give: this process asks for a worker nobody configured, so it
// would fail at run time. The name is safe to show — it is in the caller's own model.
func TestDeriveGraphMarksAnUnconfiguredWorkerUnresolved(t *testing.T) {
	p := proc(1, "invoice", "Invoice", "a1")
	p.Workers = []WorkerUse{{ElementID: "Task_1", Name: "nowhere-rest"}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{p},
	}, Options{})

	n := nodeByID(t, g, "unresolved:worker:nowhere-rest")
	if n.Kind != KindUnresolved || n.Name != "nowhere-rest" {
		t.Errorf("unresolved worker node = %+v", n)
	}
	if !hasEdge(g, "process:1", n.ID, EdgeUses) {
		t.Errorf("edge to the unconfigured worker missing from %#v", g.Edges)
	}
}

// TestDeriveGraphKeepsTheEdgeToARestrictedWorker applies §3's rule to the second
// resource kind that has a sharing scope of its own (ADR-0205). Same rule, same
// placeholder, and a worker must not merge with a hidden process.
func TestDeriveGraphKeepsTheEdgeToARestrictedWorker(t *testing.T) {
	p := proc(1, "invoice", "Invoice", "a1")
	p.Workers = []WorkerUse{{ElementID: "Task_1", Name: "secret-rest", TargetID: "c1"}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{p},
		Workers:      []Worker{{ID: "c1", Name: "secret-rest", Type: "rest"}},
	}, Options{})

	if got := kindsOf(g); got[KindWorker] != 0 || got[KindRestricted] != 1 {
		t.Fatalf("node kinds = %v, want the worker replaced by a placeholder", got)
	}
	if g.Restricted != 1 {
		t.Errorf("Restricted = %d, want 1", g.Restricted)
	}
	body, err := json.Marshal(g)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(body), "secret-rest") {
		t.Errorf("restricted worker leaks its name in %s", body)
	}
}

// TestRestrictedProcessesAndWorkersDoNotShareAPlaceholder: placeholders are
// keyed per resource, and a hidden process is not a hidden worker. Merging them
// would draw one dependency where there are two, on different things.
func TestRestrictedProcessesAndWorkersDoNotShareAPlaceholder(t *testing.T) {
	hidden := proc(2, "dunning", "Dunning", "a2")
	hidden.CanView = false
	p := proc(1, "invoice", "Invoice", "a1", Call{ElementID: "Call_1", CalledProcessID: "dunning", TargetKey: 2})
	p.Workers = []WorkerUse{{ElementID: "Task_1", Name: "secret-rest", TargetID: "c1"}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing"), {ID: "a2", Name: "Hidden"}},
		Processes:    []Process{p, hidden},
		Workers:      []Worker{{ID: "c1", Name: "secret-rest", Type: "rest"}},
	}, Options{})

	if got := kindsOf(g)[KindRestricted]; got != 2 {
		t.Errorf("restricted placeholders = %d, want one per hidden resource", got)
	}
	if g.Restricted != 2 {
		t.Errorf("Restricted = %d, want 2", g.Restricted)
	}
}

// TestDeriveGraphDrawsDecisionDependencies covers the third edge the compiler
// already enumerates. A remote decision, evaluated by a worker rather than in this
// engine, is deliberately not here: it arrives as a worker reference instead, which
// is where its dependency actually points.
func TestDeriveGraphDrawsDecisionDependencies(t *testing.T) {
	p := proc(1, "invoice", "Invoice", "a1")
	p.Decisions = []DecisionUse{{DecisionID: "credit-score"}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{p},
		Decisions:    []Decision{{ID: "credit-score", Name: "Credit score", CanView: true}},
	}, Options{})

	if n := nodeByID(t, g, "decision:credit-score"); n.Kind != KindDecision || n.Name != "Credit score" {
		t.Errorf("decision node = %+v", n)
	}
	if !hasEdge(g, "process:1", "decision:credit-score", EdgeUses) {
		t.Errorf("decision edge missing from %#v", g.Edges)
	}
}

// TestDeriveGraphResolvesADecisionCalledByItsIdentifier: a DMN decision has a
// label and a FEEL identifier, and a business rule task may name either
// (ADR-0385). A task naming the identifier reaches the decision the label
// publishes — one node, the deployed one — not an "unresolved" placeholder that
// says nothing provides what the engine is evaluating.
func TestDeriveGraphResolvesADecisionCalledByItsIdentifier(t *testing.T) {
	byLabel := proc(1, "invoice", "Invoice", "a1")
	byLabel.Decisions = []DecisionUse{{DecisionID: "Software-Richtlinie (GF-008)"}}
	byIdentifier := proc(2, "dunning", "Dunning", "a1")
	byIdentifier.Decisions = []DecisionUse{{DecisionID: "SwSoftwareRichtlinie"}}
	hidden := proc(3, "payroll", "Payroll", "a1")
	hidden.Decisions = []DecisionUse{{DecisionID: "band"}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{byLabel, byIdentifier, hidden},
		Decisions: []Decision{
			{ID: "Software-Richtlinie (GF-008)", Name: "Software-Richtlinie (GF-008)", Aliases: []string{"SwSoftwareRichtlinie"}, CanView: true},
			{ID: "Payroll band", Name: "Payroll band", Aliases: []string{"band"}},
		},
	}, Options{})

	if got := kindsOf(g); got[KindDecision] != 1 || got[KindUnresolved] != 0 || got[KindRestricted] != 1 {
		t.Fatalf("node kinds = %v, want one decision, one placeholder and nothing unresolved", got)
	}
	id := "decision:Software-Richtlinie (GF-008)"
	nodeByID(t, g, id)
	for _, from := range []string{"process:1", "process:2"} {
		if !hasEdge(g, from, id, EdgeUses) {
			t.Errorf("%s does not use %s in %#v", from, id, g.Edges)
		}
	}
	body, err := json.Marshal(g)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(body), "Payroll band") {
		t.Errorf("a restricted decision reached by its identifier leaks its name in %s", body)
	}
}

// TestDeriveGraphDeduplicatesRepeatedDependencies: three service tasks on one
// worker are one dependency, not three. The mesh answers "what does this depend
// on", and repeating an edge would make a busy process look more coupled than it is.
func TestDeriveGraphDeduplicatesRepeatedDependencies(t *testing.T) {
	p := proc(1, "invoice", "Invoice", "a1")
	p.Workers = []WorkerUse{
		{ElementID: "Task_1", Name: "billing-rest", TargetID: "c1"},
		{ElementID: "Task_2", Name: "billing-rest", TargetID: "c1"},
		{ElementID: "Task_3", Name: "billing-rest", TargetID: "c1"},
	}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{p},
		Workers:      []Worker{{ID: "c1", Name: "billing-rest", Type: "rest", CanView: true}},
	}, Options{})

	uses := 0
	for _, e := range g.Edges {
		if e.Kind == EdgeUses {
			uses++
		}
	}
	if uses != 1 {
		t.Errorf("uses edges = %d, want 1", uses)
	}
}

// TestUnreferencedResourcesStayOutOfTheGraph: the mesh is the dependency picture,
// not an inventory. A configured worker nothing uses is not a landscape edge, and
// putting it on screen would bury the ones that are.
func TestUnreferencedResourcesStayOutOfTheGraph(t *testing.T) {
	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{proc(1, "invoice", "Invoice", "a1")},
		Workers:      []Worker{{ID: "c1", Name: "unused-rest", Type: "rest", CanView: true}},
		Decisions:    []Decision{{ID: "unused", Name: "Unused", CanView: true}},
	}, Options{})

	if got := kindsOf(g); got[KindWorker] != 0 || got[KindDecision] != 0 {
		t.Errorf("node kinds = %v, want no unreferenced worker or decision", got)
	}
}

// TestUnresolvedProcessAndWorkerIdsDoNotCollide pins the namespaced id scheme: a
// process id and a worker name can be the same string, and they are different
// findings about different things.
func TestUnresolvedProcessAndWorkerIdsDoNotCollide(t *testing.T) {
	p := proc(1, "invoice", "Invoice", "a1", Call{ElementID: "Call_1", CalledProcessID: "billing"})
	p.Workers = []WorkerUse{{ElementID: "Task_1", Name: "billing"}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{p},
	}, Options{})

	if got := kindsOf(g)[KindUnresolved]; got != 2 {
		t.Fatalf("unresolved nodes = %d, want 2 — one process target and one worker", got)
	}
	nodeByID(t, g, "unresolved:process:billing")
	nodeByID(t, g, "unresolved:worker:billing")
}

// TestDeriveGraphHandlesHiddenAndMissingDecisions completes the decision edge for
// the same two cases the worker edge already covers. A decision reached through
// a business-rule task is a dependency like any other: it can sit behind a scope,
// and it can simply not be registered — and those stay two findings here too.
func TestDeriveGraphHandlesHiddenAndMissingDecisions(t *testing.T) {
	hidden := proc(1, "invoice", "Invoice", "a1")
	hidden.Decisions = []DecisionUse{{DecisionID: "payroll-band"}}
	missing := proc(2, "dunning", "Dunning", "a1")
	missing.Decisions = []DecisionUse{{DecisionID: "never-registered"}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{hidden, missing},
		Decisions:    []Decision{{ID: "payroll-band", Name: "Payroll band"}},
	}, Options{})

	if got := kindsOf(g); got[KindDecision] != 0 || got[KindRestricted] != 1 || got[KindUnresolved] != 1 {
		t.Fatalf("node kinds = %v, want one placeholder and one unresolved decision", got)
	}
	if n := nodeByID(t, g, "unresolved:decision:never-registered"); n.Name != "never-registered" {
		t.Errorf("unresolved decision node = %+v", n)
	}
	body, err := json.Marshal(g)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(body), "Payroll band") {
		t.Errorf("restricted decision leaks its name in %s", body)
	}
}

// TestProcessCarriesItsInstanceTally: how much is running is a fact about a process
// definition, and the picture can only show it if the node carries it.
func TestProcessCarriesItsInstanceTally(t *testing.T) {
	busy := proc(1, "invoice", "Invoice", "a1")
	busy.Runtime = &Runtime{Running: 12, Finished: 431, LastActivity: 1_700_000_000_000_000_000}
	quiet := proc(2, "dunning", "Dunning", "a1")
	quiet.Runtime = &Runtime{Running: 0, Finished: 0}
	// A definition whose counters could not be read carries nothing at all: "nothing
	// has ever run here" and "the counter did not answer" are different facts, and
	// only one of them is a zero.
	unknown := proc(3, "archive", "Archive", "a1")

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{busy, quiet, unknown},
	}, Options{})

	if rt := nodeByID(t, g, "process:1").Runtime; rt == nil || rt.Running != 12 || rt.Finished != 431 {
		t.Errorf("a busy process reports %#v", rt)
	}
	// The zero survives: it is what says the process is idle rather than unmeasured.
	if rt := nodeByID(t, g, "process:2").Runtime; rt == nil || rt.Running != 0 || rt.Finished != 0 {
		t.Errorf("an idle process reports %#v", rt)
	}
	if rt := nodeByID(t, g, "process:3").Runtime; rt != nil {
		t.Errorf("a process with no reading reports %#v rather than nothing", rt)
	}
	// And the tally is a process's own: nothing else on this landscape can have
	// instances, so nothing else may claim a count.
	if rt := nodeByID(t, g, "application:a1").Runtime; rt != nil {
		t.Errorf("an uncollapsed application reports a tally of its own: %#v", rt)
	}

	// It survives the JSON the browser reads, zero included — omitempty on the count
	// would publish an idle process as an unmeasured one.
	raw, err := json.Marshal(nodeByID(t, g, "process:2"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"running":0`) {
		t.Errorf("an idle process serialises without its zero: %s", raw)
	}
}

// TestCollapsedApplicationSumsItsInstanceTally: a collapsed application stands for
// the processes behind it, so it reports what they add up to. Reporting one child's
// number against the whole would understate it — the same rule the summed incident
// count already follows.
func TestCollapsedApplicationSumsItsInstanceTally(t *testing.T) {
	one := proc(1, "invoice", "Invoice", "a1")
	one.Runtime = &Runtime{Running: 3, Finished: 100, LastActivity: 500}
	two := proc(2, "dunning", "Dunning", "a1")
	two.Runtime = &Runtime{Running: 4, Finished: 7, LastActivity: 900}
	three := proc(3, "archive", "Archive", "a1") // no reading at all

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{one, two, three},
	}, Options{MaxNodes: 1})

	if !g.Clustered {
		t.Fatalf("the landscape did not collapse: %#v", g)
	}
	rt := nodeByID(t, g, "application:a1").Runtime
	if rt == nil || rt.Running != 7 || rt.Finished != 107 {
		t.Fatalf("a collapsed application reports %#v", rt)
	}
	// The latest of theirs rather than a sum: a timestamp is not a quantity, and the
	// question is whether anything behind this node has moved lately.
	if rt.LastActivity != 900 {
		t.Errorf("last activity is %d, not the most recent child's", rt.LastActivity)
	}
}

// A process this caller may not see becomes a placeholder, and a placeholder
// discloses nothing — least of all how busy the thing behind it is.
func TestRestrictedProcessDisclosesNoInstanceTally(t *testing.T) {
	hidden := proc(2, "ledger", "Ledger", "a1")
	hidden.CanView = false
	hidden.Runtime = &Runtime{Running: 99, Finished: 5000}
	caller := proc(1, "invoice", "Invoice", "a1", Call{ElementID: "c1", CalledProcessID: "ledger", TargetKey: 2})

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{caller, hidden},
	}, Options{})

	raw, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "99") || strings.Contains(string(raw), "5000") {
		t.Errorf("a hidden process's instance counts are in the payload: %s", raw)
	}
	for _, n := range g.Nodes {
		if n.Kind == KindRestricted && n.Runtime != nil {
			t.Errorf("a restricted placeholder carries %#v", n.Runtime)
		}
	}
}

// draftOf builds one visible draft owned by an application.
func draftOf(processID, name, appID string) Draft {
	return Draft{ProcessID: processID, Name: name, ApplicationID: appID, CanView: true}
}

// TestDeriveGraphContainsDraftsInTheirApplication is the switched-on picture: a
// saved-but-undeployed diagram sits beside the processes of the application that
// holds it, keyed by its BPMN process id because that is the only identity it has.
func TestDeriveGraphContainsDraftsInTheirApplication(t *testing.T) {
	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{proc(1, "invoice", "Invoice", "a1")},
		Drafts:       []Draft{draftOf("refund", "Refund", "a1")},
	}, Options{})

	n := nodeByID(t, g, "draft:refund")
	if n.Kind != KindDraft {
		t.Errorf("Kind = %q, want %q", n.Kind, KindDraft)
	}
	if n.Name != "Refund" || n.ProcessID != "refund" {
		t.Errorf("draft node = %+v, want the name and process id it was saved under", n)
	}
	if n.Version != 0 {
		t.Errorf("Version = %d — a draft has no deployed version to report", n.Version)
	}
	if !hasEdge(g, "application:a1", "draft:refund", EdgeContains) {
		t.Error("no containment edge — a draft belongs to the application that holds it")
	}
}

// TestDeriveGraphDrawsNoDependenciesFromADraft is ADR-0211 §3 applied to a plan: a
// draft is not deployed, so nothing the engine would take runs through it, and
// drawing its call activities would put an intention on the canvas in the same ink
// as the facts around it.
func TestDeriveGraphDrawsNoDependenciesFromADraft(t *testing.T) {
	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Drafts:       []Draft{draftOf("refund", "Refund", "a1")},
	}, Options{})

	for _, e := range g.Edges {
		if e.From == "draft:refund" || (e.To == "draft:refund" && e.Kind != EdgeContains) {
			t.Errorf("edge %+v — a draft's only edge is the one that says who holds it", e)
		}
	}
	if got := kindsOf(g)[KindUnresolved]; got != 0 {
		t.Errorf("unresolved nodes = %d — a draft must not mint placeholders", got)
	}
}

// TestDeriveGraphOmitsADraftTheCallerCannotView keeps the draft filter the same one
// the draft *listing* applies: a diagram absent from a list must not reappear here.
func TestDeriveGraphOmitsADraftTheCallerCannotView(t *testing.T) {
	hidden := draftOf("secret", "Secret", "a1")
	hidden.CanView = false

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Drafts:       []Draft{draftOf("refund", "Refund", "a1"), hidden},
	}, Options{})

	if got := kindsOf(g)[KindDraft]; got != 1 {
		t.Fatalf("draft nodes = %d, want 1 — the hidden one must not be drawn", got)
	}
	for _, n := range g.Nodes {
		if strings.Contains(n.ID, "secret") || n.Name == "Secret" {
			t.Errorf("node %+v names a draft this caller may not see", n)
		}
	}
}

// TestDeriveGraphGivesADraftNoSeverity: a draft has never run, so it has nothing to
// report and cannot make its application look worse than its processes do. Colour on
// this canvas is a finding (ADR-0211 §4), and a plan is not one.
func TestDeriveGraphGivesADraftNoSeverity(t *testing.T) {
	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{proc(1, "invoice", "Invoice", "a1")},
		Drafts:       []Draft{draftOf("refund", "Refund", "a1")},
	}, Options{})

	if n := nodeByID(t, g, "draft:refund"); n.Severity != SeverityUnknown || n.State != StateUnbound {
		t.Errorf("draft severity = %q state = %q, want the neutral class and unbound", n.Severity, n.State)
	}
	if n := nodeByID(t, g, "application:a1"); n.SeverityFrom == "draft:refund" {
		t.Error("the application inherited its severity from a draft")
	}
}

// TestDeriveGraphCountsDraftsAmongCollapsedChildren: over budget the application
// stands for its drafts too, so the count has to include them — while the sentence
// about the worst of them still names processes, which is all it looked at.
func TestDeriveGraphCountsDraftsAmongCollapsedChildren(t *testing.T) {
	land := Landscape{Applications: []Application{app("a1", "Billing")}}
	for i := 1; i <= 3; i++ {
		land.Processes = append(land.Processes, proc(uint64(i), "p", "P", "a1"))
	}
	for _, id := range []string{"d1", "d2"} {
		land.Drafts = append(land.Drafts, draftOf(id, id, "a1"))
	}

	g := DeriveGraph(land, Options{MaxNodes: 4})

	if !g.Clustered {
		t.Fatal("Clustered = false — six nodes against a budget of four must collapse")
	}
	if n := nodeByID(t, g, "application:a1"); n.Children != 5 {
		t.Errorf("Children = %d, want 5 — three processes and two drafts", n.Children)
	}
}

// TestDeriveGraphObservesADecisionThisEngineEvaluates: a deployed decision is
// evaluated by this engine, so it is healthy on knowledge, as an in-process worker
// is. Work parked at a business rule task calling it degrades it, summed over every
// task the caller can see, and a task that is not parked adds nothing.
func TestDeriveGraphObservesADecisionThisEngineEvaluates(t *testing.T) {
	calm := proc(1, "invoice", "Invoice", "a1")
	calm.Decisions = []DecisionUse{{DecisionID: "risk", ElementIndex: 4}}
	calm.IncidentsAt = map[int32]int{9: 5}
	parked := proc(2, "dunning", "Dunning", "a1")
	parked.Decisions = []DecisionUse{{DecisionID: "risk", ElementIndex: 3}, {DecisionID: "Kunden-Risiko", ElementIndex: 7}}
	parked.IncidentsAt = map[int32]int{3: 2, 7: 1}
	quiet := proc(3, "payroll", "Payroll", "a1")
	quiet.Decisions = []DecisionUse{{DecisionID: "band", ElementIndex: 1}}

	g := DeriveGraph(Landscape{
		Applications: []Application{app("a1", "Billing")},
		Processes:    []Process{calm, parked, quiet},
		Decisions: []Decision{
			{ID: "Kunden-Risiko", Name: "Kunden-Risiko", Aliases: []string{"risk"}, CanView: true},
			{ID: "Band", Name: "Band", Aliases: []string{"band"}, CanView: true},
		},
	}, Options{})

	risk := nodeByID(t, g, "decision:Kunden-Risiko")
	if risk.State != StateDegraded || risk.Severity != SeverityAttention {
		t.Errorf("risk state = %q/%q, want degraded/attention", risk.State, risk.Severity)
	}
	if !strings.Contains(risk.Reason, "3 token(s)") {
		t.Errorf("risk reason = %q, want the three parked tokens", risk.Reason)
	}
	band := nodeByID(t, g, "decision:Band")
	if band.State != StateHealthy || band.Severity != SeverityOK {
		t.Errorf("band state = %q/%q, want healthy/ok", band.State, band.Severity)
	}
	if !strings.Contains(band.Reason, "evaluates") {
		t.Errorf("band reason = %q, want it to say this engine evaluates it", band.Reason)
	}
}
