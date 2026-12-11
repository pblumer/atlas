package query

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

func project(t *testing.T, az objectauth.Authorizer, o *owner, st statements, pr Projection) ProjectionAnswer {
	t.Helper()
	_, pin := pinOf(t, o, st)
	a, err := New(az, Limits{}, clock).Project(context.Background(), pin, bob, pr)
	if err != nil {
		t.Fatalf("Project: %v", err)
	}
	return a
}

func nodeIDs(a ProjectionAnswer) []string {
	out := []string{}
	for _, n := range a.Nodes {
		out = append(out, n.ID)
	}
	return out
}

func edgeKeys(a ProjectionAnswer) []string {
	out := []string{}
	for _, e := range a.Edges {
		k := e.From + " " + e.Edge + " " + e.To
		if e.Verification != "" {
			k += " (" + e.Verification + ")"
		}
		out = append(out, k)
	}
	return out
}

func join(s []string) string { return strings.Join(s, "\n") }

func TestProjectionDrawsTheDerivedLayerByDefault(t *testing.T) {
	a := project(t, hiding(), estate(), assertions(), Projection{})
	if got, want := join(nodeIDs(a)), join([]string{app, proc1, proc3, proc2, worker}); got != want {
		t.Fatalf("nodes:\n%s\nwant:\n%s", got, want)
	}
	want := []string{
		app + " contains " + proc1, app + " contains " + proc3, app + " contains " + proc2,
		proc1 + " calls " + proc2, proc1 + " uses " + worker, proc2 + " calls " + proc3,
	}
	if got := join(edgeKeys(a)); got != join(want) {
		t.Fatalf("edges:\n%s\nwant:\n%s", got, join(want))
	}
	if a.Clustered || len(a.Clusters) != 0 || len(a.ClusterEdges) != 0 || !a.IndexBuiltAt.Equal(t0) {
		t.Fatalf("clustered %v %v %v, built %v", a.Clustered, a.Clusters, a.ClusterEdges, a.IndexBuiltAt)
	}
	n := a.Nodes[0]
	if n.Kind != "application" || n.Layer != "derived" || n.State != "resolved" || n.Label != "Order Desk" || n.Current {
		t.Fatalf("the application node is %+v", n)
	}
}

func TestProjectionDrawsTheLayersAskedFor(t *testing.T) {
	a := project(t, hiding(), estate(), assertions(), Projection{Layers: []string{"modeled", "asserted"}})
	wantNodes := []string{capB, capA, pol, pol2, src, stg, vs}
	if got := join(nodeIDs(a)); got != join(wantNodes) {
		t.Fatalf("nodes:\n%s\nwant:\n%s", got, join(wantNodes))
	}
	// governs reaches processes, which are not drawn: only the edges between drawn
	// nodes are. The rejected statement and the expired one are not drawn either.
	want := []string{
		capA + " requires " + capB, pol + " governs " + capA + " (verified)", pol + " derived-from " + src + " (verified)",
		pol2 + " governs " + capA + " (disputed)", stg + " needs " + capA, vs + " has-stage " + stg,
	}
	if got := join(edgeKeys(a)); got != join(want) {
		t.Fatalf("edges:\n%s\nwant:\n%s", got, join(want))
	}
	e := a.Edges[1]
	if e.Layer != "asserted" || e.Assertion != uid(1).String() || e.ValidFrom == nil || e.ValidTo != nil {
		t.Fatalf("the asserted edge is %+v", e)
	}

	all := project(t, hiding(), estate(), assertions(), Projection{Layers: []string{"derived", "modeled", "asserted"}})
	got := join(edgeKeys(all))
	for _, w := range []string{
		pol + " governs " + proc1 + " (unverified)", proc1 + " realizes " + capA, proc3 + " realizes " + capB,
	} {
		if !strings.Contains(got, w) {
			t.Fatalf("all layers lack %q:\n%s", w, got)
		}
	}
	if strings.Contains(got, proc2+" (") || strings.Contains(got, "rejected") {
		t.Fatalf("a rejected statement is drawn:\n%s", got)
	}

	only := project(t, hiding(), estate(), assertions(), Projection{Layers: []string{"derived", "modeled"}, Kinds: []string{"process", "capability"}})
	if got, want := join(nodeIDs(only)), join([]string{capB, capA, proc1, proc3, proc2}); got != want {
		t.Fatalf("kinds narrow to:\n%s\nwant:\n%s", got, want)
	}
}

func TestProjectionFiltersStatementsByVerificationAndTime(t *testing.T) {
	asserted := Projection{Layers: []string{"derived", "asserted"}}
	verified := asserted
	verified.Verification = VerifiedOnly
	got := join(edgeKeys(project(t, hiding(), estate(), assertions(), verified)))
	if strings.Contains(got, "unverified") || strings.Contains(got, "disputed") || !strings.Contains(got, pol+" derived-from "+src) {
		t.Fatalf("verifiedOnly draws:\n%s", got)
	}

	then := time.Unix(0, (past0+past1)/2).UTC()
	past := asserted
	past.Time = &Time{ValidAt: &then}
	a := project(t, hiding(), estate(), assertions(), past)
	got = join(edgeKeys(a))
	if !strings.Contains(got, pol+" governs "+proc3+" (verified)") {
		t.Fatalf("as of the past:\n%s", got)
	}
	for _, n := range a.Nodes {
		if n.Current != (n.Layer != "asserted") {
			t.Fatalf("as of the past, %s is current=%v", n.ID, n.Current)
		}
	}
	for _, e := range a.Edges {
		if e.Current != (e.Layer != "asserted") {
			t.Fatalf("as of the past, edge %s %s is current=%v", e.Edge, e.To, e.Current)
		}
	}

	retired := asserted
	retired.Verification = IncludeRetired
	if got := join(edgeKeys(project(t, hiding(), estate(), assertions(), retired))); !strings.Contains(got, "(rejected)") {
		t.Fatalf("includeRetired draws no rejected statement:\n%s", got)
	}
}

func TestProjectionLeavesHiddenNodesAndStatementsOut(t *testing.T) {
	az := hiding(proc2, "assertion:"+uid(2).String(), pol2)
	a := project(t, az, estate(), assertions(), Projection{Layers: []string{"derived", "modeled", "asserted"}})
	ids, edges := join(nodeIDs(a)), join(edgeKeys(a))
	for _, hidden := range []string{proc2, pol2, "orders/Approve (unverified)"} {
		if strings.Contains(ids, hidden) || strings.Contains(edges, hidden) {
			t.Fatalf("%s shows:\n%s\n%s", hidden, ids, edges)
		}
	}
	if !strings.Contains(edges, pol+" governs "+capA) {
		t.Fatalf("a visible statement is missing:\n%s", edges)
	}
}

// TestProjectionScopesToApplications: the application's own nodes, and the nodes of
// no application that its visible edges reach, with the edges between them.
func TestProjectionScopesToApplications(t *testing.T) {
	o := estate()
	o.node("application:billing", "Billing")
	o.node("process:billing/Pay", "Pay")
	o.node("worker:io.atlas.mail", "Mail")
	o.edge("application:billing", "contains", "process:billing/Pay")
	o.edge("process:billing/Pay", "uses", "worker:io.atlas.mail")
	o.edge("process:billing/Pay", "realizes", capB)
	a := project(t, hiding(), o, assertions(), Projection{Layers: []string{"derived", "modeled", "asserted"}, Applications: []string{"orders"}})
	ids := join(nodeIDs(a))
	for _, want := range []string{app, proc1, worker, capA, capB, pol} {
		if !strings.Contains(ids, want) {
			t.Fatalf("%s is missing:\n%s", want, ids)
		}
	}
	for _, other := range []string{"application:billing", "process:billing", "io.atlas.mail", vs, stg, src} {
		if strings.Contains(ids, other) {
			t.Fatalf("%s is drawn for orders:\n%s", other, ids)
		}
	}
	edges := join(edgeKeys(a))
	for _, want := range []string{capA + " requires " + capB, pol + " governs " + capA, proc3 + " realizes " + capB} {
		if !strings.Contains(edges, want) {
			t.Fatalf("%q is missing:\n%s", want, edges)
		}
	}
	if strings.Contains(edges, "billing/Pay") {
		t.Fatalf("an edge of another application is drawn:\n%s", edges)
	}
}

// bigEstate is apps applications of per processes each, every process using one
// shared worker, with hidden more processes that also use it.
func bigEstate(apps, per, hidden int) (*owner, []string) {
	o := &owner{}
	o.node("worker:shared", "Shared")
	var secret []string
	for a := range apps {
		ap := fmt.Sprintf("application:a%03d", a)
		o.node(ap, "")
		for p := range per + hidden {
			pr := fmt.Sprintf("process:a%03d/P%04d", a, p)
			o.node(pr, "")
			o.edge(ap, "contains", pr)
			o.edge(pr, "uses", "worker:shared")
			if p >= per {
				secret = append(secret, pr)
			}
		}
	}
	return o, secret
}

func TestProjectionClustersAboveTheBudget(t *testing.T) {
	// 1 worker + 1 application + 398 processes = 400: drawn whole.
	o, _ := bigEstate(1, 398, 0)
	if a := project(t, hiding(), o, nil, Projection{}); a.Clustered || len(a.Nodes) != ProjectionBudget {
		t.Fatalf("400 nodes: clustered %v, %d nodes", a.Clustered, len(a.Nodes))
	}
	// 401: clustered by application, then by kind.
	o, _ = bigEstate(2, 199, 0)
	a := project(t, hiding(), o, nil, Projection{})
	if !a.Clustered || len(a.Nodes) != 0 || len(a.Edges) != 0 {
		t.Fatalf("401 nodes: clustered %v, %d nodes, %d edges", a.Clustered, len(a.Nodes), len(a.Edges))
	}
	want := []Cluster{
		{ID: "cluster:application/a000", By: "application", Key: "a000", Size: 200, Kinds: map[string]int{"application": 1, "process": 199}},
		{ID: "cluster:application/a001", By: "application", Key: "a001", Size: 200, Kinds: map[string]int{"application": 1, "process": 199}},
		{ID: "cluster:kind/worker", By: "kind", Key: "worker", Size: 1, Kinds: map[string]int{"worker": 1}},
	}
	if !reflect.DeepEqual(a.Clusters, want) {
		t.Fatalf("clusters %+v", a.Clusters)
	}
	wantEdges := []ClusterEdge{
		{From: "cluster:application/a000", To: "cluster:kind/worker", Edges: 199},
		{From: "cluster:application/a001", To: "cluster:kind/worker", Edges: 199},
	}
	if !reflect.DeepEqual(a.ClusterEdges, wantEdges) {
		t.Fatalf("cluster edges %+v", a.ClusterEdges)
	}
}

// TestAClusteredProjectionNamesWhatLinksApplications: a clustered answer counts each
// cluster's nodes by kind, and names every node of no application that a drawn edge
// joins to an application, with the applications it joins (ADR-draft-atlas-graph-estate-map §1).
func TestAClusteredProjectionNamesWhatLinksApplications(t *testing.T) {
	o, _ := bigEstate(2, 199, 0)
	o.node("decision:limit", "Limit")
	o.node("decision:solo", "")
	o.edge("process:a000/P0000", "uses", "decision:limit")
	o.edge("process:a001/P0000", "uses", "decision:limit")
	o.edge("process:a001/P0001", "uses", "decision:solo")
	o.edge("process:a001/P0002", "uses", "decision:solo")
	o.node("application:a002", "")
	o.node("process:a002/Call", "")
	o.edge("application:a002", "contains", "process:a002/Call")
	o.edge("process:a002/Call", "calls", "process:a000/P0000")
	a := project(t, hiding(), o, nil, Projection{})
	if !a.Clustered {
		t.Fatalf("not clustered: %d nodes", len(a.Nodes))
	}
	kinds := map[string]map[string]int{}
	for _, c := range a.Clusters {
		kinds[c.ID] = c.Kinds
	}
	wantKinds := map[string]map[string]int{
		"cluster:application/a000": {"application": 1, "process": 199},
		"cluster:application/a001": {"application": 1, "process": 199},
		"cluster:application/a002": {"application": 1, "process": 1},
		"cluster:kind/decision":    {"decision": 2},
		"cluster:kind/worker":      {"worker": 1},
	}
	if !reflect.DeepEqual(kinds, wantKinds) {
		t.Fatalf("kinds %v", kinds)
	}
	wantLinked := []LinkedNode{
		{ID: "decision:limit", Kind: "decision", Label: "Limit", Clusters: []string{"cluster:application/a000", "cluster:application/a001"}},
		{ID: "decision:solo", Kind: "decision", Clusters: []string{"cluster:application/a001"}},
		{ID: "worker:shared", Kind: "worker", Label: "Shared", Clusters: []string{"cluster:application/a000", "cluster:application/a001"}},
	}
	if !reflect.DeepEqual(a.Linked, wantLinked) {
		t.Fatalf("linked %+v", a.Linked)
	}
	if !slices.Contains(a.ClusterEdges, ClusterEdge{From: "cluster:application/a002", To: "cluster:application/a000", Edges: 1}) {
		t.Fatalf("the call between applications is not counted: %+v", a.ClusterEdges)
	}
	procs := a.ClusterProcesses()
	if got := procs["cluster:application/a002"]; !reflect.DeepEqual(got, []string{"process:a002/Call"}) {
		t.Fatalf("a002's processes %v", got)
	}
	if got := procs["cluster:application/a000"]; len(got) != 199 || got[0] != "process:a000/P0000" {
		t.Fatalf("a000's processes: %d, first %v", len(got), got[:1])
	}
	if _, has := procs["cluster:kind/worker"]; has {
		t.Fatal("a cluster of no application has processes")
	}
}

// TestAnAnswerDrawnWholeHasNoLinks: links and processes belong to clusters only.
func TestAnAnswerDrawnWholeHasNoLinks(t *testing.T) {
	o, _ := bigEstate(1, 3, 0)
	a := project(t, hiding(), o, nil, Projection{})
	if a.Clustered || len(a.Linked) != 0 || a.Linked == nil || a.ClusterProcesses() != nil {
		t.Fatalf("clustered %v, linked %v, processes %v", a.Clustered, a.Linked, a.ClusterProcesses())
	}
}

// TestProjectionHiddenNodesLeaveNoTrace is the property of ADR-0591 §1: the answer,
// the clusters and their sizes are the same whether the estate holds no hidden node
// or a thousand.
func TestProjectionHiddenNodesLeaveNoTrace(t *testing.T) {
	for _, per := range []int{3, 250} { // drawn whole, and clustered
		var answers []ProjectionAnswer
		for _, hidden := range []int{0, 1, 500} {
			o, secret := bigEstate(2, per, hidden)
			answers = append(answers, project(t, hiding(secret...), o, nil, Projection{}))
		}
		for i := 1; i < len(answers); i++ {
			if !reflect.DeepEqual(answers[0], answers[i]) {
				t.Fatalf("%d per application: the answer changes with hidden nodes:\n%+v\n%+v", per, answers[0], answers[i])
			}
		}
	}
}

func TestProjectionRefusesWhatCannotFitEvenClustered(t *testing.T) {
	o, _ := bigEstate(ProjectionBudget+1, 1, 0)
	_, pin := pinOf(t, o, nil)
	_, err := New(hiding(), Limits{}, clock).Project(context.Background(), pin, bob, Projection{})
	if !errors.Is(err, ErrProjectionTooLarge) || !strings.Contains(err.Error(), "applications") {
		t.Fatalf("Project = %v, want ErrProjectionTooLarge naming the applications filter", err)
	}
	if a, err := New(hiding(), Limits{}, clock).Project(context.Background(), pin, bob, Projection{Applications: []string{"a007"}}); err != nil || len(a.Nodes) != 3 {
		t.Fatalf("narrowed to one application: %v, %v", err, nodeIDs(a))
	}
}

func TestProjectionRefusesWhatTheCatalogueDoesNotDeclare(t *testing.T) {
	past := t0.Add(-time.Hour)
	many := make([]string, MaxStarts+1)
	for i := range many {
		many[i] = fmt.Sprintf("a%d", i)
	}
	for name, pr := range map[string]Projection{
		"observed is no layer of nodes": {Layers: []string{"observed"}},
		"unknown layer":                 {Layers: []string{"imagined"}},
		"undeclared kind":               {Kinds: []string{"employee"}},
		"kind of another layer":         {Kinds: []string{"capability"}},
		"malformed application":         {Applications: []string{"no/slash"}},
		"empty application":             {Applications: []string{""}},
		"too many applications":         {Applications: many},
		"bad verification":              {Verification: "mostly"},
		"knownAt is reserved":           {Time: &Time{KnownAt: &past}},
	} {
		t.Run(name, func(t *testing.T) {
			_, pin := pinOf(t, estate(), nil)
			r := hiding()
			if _, err := New(r, Limits{}, clock).Project(context.Background(), pin, bob, pr); !errors.Is(err, ErrInvalid) || r.calls != 0 {
				t.Fatalf("Project = %v after %d batches, want ErrInvalid before any", err, r.calls)
			}
		})
	}
}

func TestProjectionFailsClosed(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	// The first batch decides the nodes, the second the statements.
	for _, at := range []int{1, 2} {
		r := hiding()
		r.failAt = at
		a, err := New(r, Limits{}, clock).Project(context.Background(), pin, bob, Projection{Layers: []string{"derived", "asserted"}})
		if !errors.Is(err, ErrAuthorization) || !errors.Is(err, errOwner) || a.Nodes != nil {
			t.Fatalf("failing at batch %d: %v, %+v", at, err, a)
		}
	}
	// A scoped projection decides its second round of statements in a third batch.
	r := hiding()
	r.failAt = 3
	if _, err := New(r, Limits{}, clock).Project(context.Background(), pin, bob, Projection{Layers: []string{"derived", "modeled", "asserted"}, Applications: []string{"orders"}}); !errors.Is(err, ErrAuthorization) {
		t.Fatalf("failing at batch 3: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(hiding(), Limits{}, clock).Project(ctx, pin, bob, Projection{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled projection: %v", err)
	}
}

// TestProjectionDecidesInBatches: a large estate is decided in batches of
// projectionBatch, each node and each statement once.
func TestProjectionDecidesInBatches(t *testing.T) {
	o, _ := bigEstate(3, 400, 0)
	var st statements
	for i := range 700 {
		st = append(st, stmt(100+i, pol, "governs", fmt.Sprintf("process:a%03d/P%04d", i%3, i%400), native.VerificationVerified))
	}
	r := hiding()
	project(t, r, o, st, Projection{Layers: []string{"derived", "asserted"}})
	nodes := 1 + 3 + 3*400 + 1 // the worker, applications, processes, the policy
	if r.decided != nodes+700 || r.calls != (nodes+projectionBatch-1)/projectionBatch+(700+projectionBatch-1)/projectionBatch {
		t.Fatalf("%d decisions in %d batches", r.decided, r.calls)
	}
}

// TestAScopedProjectionClustersWithEdgesTheRightWayRound: an edge that joins a node
// of no application to the scoped one is counted from its subject's cluster.
func TestAScopedProjectionClustersWithEdgesTheRightWayRound(t *testing.T) {
	o, _ := bigEstate(1, ProjectionBudget+1, 0)
	var st statements
	for i := range ProjectionBudget + 1 {
		st = append(st, stmt(100+i, pol, "governs", fmt.Sprintf("process:a000/P%04d", i), native.VerificationVerified))
	}
	a := project(t, hiding(), o, st, Projection{Layers: []string{"derived", "asserted"}, Applications: []string{"a000"}})
	want := []ClusterEdge{
		{From: "cluster:application/a000", To: "cluster:kind/worker", Edges: ProjectionBudget + 1},
		{From: "cluster:kind/policy", To: "cluster:application/a000", Edges: ProjectionBudget + 1},
	}
	if !a.Clustered || !reflect.DeepEqual(a.ClusterEdges, want) {
		t.Fatalf("clustered %v, cluster edges %+v", a.Clustered, a.ClusterEdges)
	}
}

func TestAProjectionFailsClosedInAFullBatch(t *testing.T) {
	o, _ := bigEstate(1, projectionBatch, 0)
	_, pin := pinOf(t, o, nil)
	r := hiding()
	r.failAt = 1
	if _, err := New(r, Limits{}, clock).Project(context.Background(), pin, bob, Projection{}); !errors.Is(err, ErrAuthorization) || r.calls != 1 {
		t.Fatalf("failing in the first full batch: %v after %d batches", err, r.calls)
	}
}

func TestTheProjectionDigestIsStableAndCanonical(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.FixedZone("CET", 3600))
	a := Projection{Layers: []string{"asserted", "derived", "derived"}, Applications: []string{"b", "a"}, Time: &Time{ValidAt: &at}}
	utcAt := at.UTC()
	b := Projection{Layers: []string{"derived", "asserted"}, Applications: []string{"a", "b"}, Time: &Time{ValidAt: &utcAt}, Verification: Default}
	if ProjectionDigest(a) != ProjectionDigest(b) || len(ProjectionDigest(a)) != 64 {
		t.Fatalf("the same projection in two spellings digests %s and %s", ProjectionDigest(a), ProjectionDigest(b))
	}
	for _, c := range []Projection{{}, {Kinds: []string{"process"}}, {Verification: VerifiedOnly}, {Time: &Time{KnownAt: &at}}} {
		if ProjectionDigest(c) == ProjectionDigest(a) {
			t.Fatalf("%+v shares a digest", c)
		}
	}
	if ProjectionDigest(Projection{Kinds: []string{"process"}}) == ProjectionDigest(Projection{}) {
		t.Fatal("the kinds are not part of the digest")
	}
}
