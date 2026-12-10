package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// meshNode and meshGraph mirror the panorama mesh payload. Declared here rather
// than imported so the test pins the wire contract a browser sees, not the Go type.
type meshNode struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Provenance  string `json:"provenance"`
	Application string `json:"application"`
	// Key is an application node's portable key, the knowledge graph's name for it.
	Key        string `json:"key"`
	ProcessID  string `json:"processId"`
	Version    int32  `json:"version"`
	WorkerType string `json:"workerType"`
	Children   int    `json:"children"`
	// RuntimeID and Definition are the ADR-0401 §2 split: which runtime holds this
	// deployment, and the definition node it realises where one is drawn.
	RuntimeID  string `json:"runtimeId"`
	Definition string `json:"definition"`
	// The two catalogue facets a product node carries, and nothing else does.
	ProductState string `json:"productState"`
	ApprovalKind string `json:"approvalKind"`
}

type meshEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
	// Taken and TakenSince are the traversal fact (ADR-0400). A pointer because nil
	// and zero are different answers: unread versus read-and-nothing-happened.
	Taken      *int64 `json:"taken"`
	TakenSince int64  `json:"takenSince"`
}

type meshGraph struct {
	Nodes      []meshNode `json:"nodes"`
	Edges      []meshEdge `json:"edges"`
	Restricted int        `json:"restricted"`
	Clustered  bool       `json:"clustered"`
	RuntimeID  string     `json:"runtimeId"`
}

func getMesh(t *testing.T, ts *httptest.Server) meshGraph {
	t.Helper()
	code, body := doReq(t, ts, http.MethodGet, "/api/v1/panorama/mesh", "", "")
	if code != http.StatusOK {
		t.Fatalf("GET mesh status = %d, body = %s", code, body)
	}
	var g meshGraph
	if err := json.Unmarshal(body, &g); err != nil {
		t.Fatalf("decode mesh: %v (%s)", err, body)
	}
	return g
}

func meshNodeByID(t *testing.T, g meshGraph, id string) meshNode {
	t.Helper()
	for _, n := range g.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no node %q in %+v", id, g.Nodes)
	return meshNode{}
}

func meshHasEdge(g meshGraph, from, to, kind string) bool {
	for _, e := range g.Edges {
		if e.From == from && e.To == to && e.Kind == kind {
			return true
		}
	}
	return false
}

// TestPanoramaMeshOnAFreshServer is the cold-start claim ADR-0211 rests on: a
// server where nobody has modeled anything still answers, and answers with a
// well-formed graph rather than a null, an error, or a blank page.
//
// A fresh server is not empty. It carries the platform-managed "Atlas System"
// application (ADR-0122), so the mesh shows exactly one node and no processes —
// which is the honest picture and is pinned here so a change to the bootstrap does
// not silently change what a first-time user sees.
func TestPanoramaMeshOnAFreshServer(t *testing.T) {
	ts := newTestServer(t)

	code, body := doReq(t, ts, http.MethodGet, "/api/v1/panorama/mesh", "", "")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var g meshGraph
	if err := json.Unmarshal(body, &g); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if g.Nodes == nil || g.Edges == nil {
		t.Errorf("fresh mesh has null collections: %s", body)
	}
	if len(g.Edges) != 0 {
		t.Errorf("fresh server produced %d edges, want none", len(g.Edges))
	}
	for _, n := range g.Nodes {
		if n.Kind != "application" {
			t.Errorf("fresh server produced a %s node (%q); only the bootstrap application should exist", n.Kind, n.ID)
		}
	}
	if n := meshNodeByID(t, g, "application:system"); n.Name != "Atlas System" || n.Key != "system" {
		t.Errorf("bootstrap application node = %+v, want Atlas System keyed system as the knowledge graph names it", n)
	}
}

// TestPanoramaMeshDerivesDeployedProcessesAndTheirCalls is the whole point of the
// derived altitude: deploy two processes wired by a call activity and the mesh
// shows them and the dependency between them, with nobody having drawn anything.
func TestPanoramaMeshDerivesDeployedProcessesAndTheirCalls(t *testing.T) {
	ts := newTestServer(t)

	// The caller alone: "child" is not deployed yet, so its call is unresolved and
	// "missing" never will be.
	code, body := doReq(t, ts, http.MethodPost, "/api/v1/deployments", callerBPMN, "application/xml")
	if code != http.StatusOK {
		t.Fatalf("deploy caller status = %d, body = %s", code, body)
	}
	var caller struct {
		Key uint64 `json:"key"`
	}
	if err := json.Unmarshal(body, &caller); err != nil {
		t.Fatalf("decode deploy: %v", err)
	}

	g := getMesh(t, ts)
	callerID := meshProcessID(caller.Key)
	if n := meshNodeByID(t, g, callerID); n.Kind != "process" || n.ProcessID != "caller" || n.Provenance != "derived" {
		t.Errorf("caller node = %+v, want a derived process node for %q", n, "caller")
	}
	for _, pid := range []string{"child", "missing"} {
		if !meshHasEdge(g, callerID, "unresolved:process:"+pid, "calls") {
			t.Errorf("edge to unresolved %q missing from %+v", pid, g.Edges)
		}
	}

	// Deploying the child turns one unresolved call into a real dependency, without
	// anything about the caller changing.
	code, body = doReq(t, ts, http.MethodPost, "/api/v1/deployments", childBPMN, "application/xml")
	if code != http.StatusOK {
		t.Fatalf("deploy child status = %d, body = %s", code, body)
	}
	var child struct {
		Key uint64 `json:"key"`
	}
	if err := json.Unmarshal(body, &child); err != nil {
		t.Fatalf("decode deploy: %v", err)
	}

	g = getMesh(t, ts)
	childID := meshProcessID(child.Key)
	if !meshHasEdge(g, callerID, childID, "calls") {
		t.Errorf("resolved call edge missing from %+v", g.Edges)
	}
	if meshHasEdge(g, callerID, "unresolved:process:child", "calls") {
		t.Errorf("stale unresolved edge to child survived the deploy: %+v", g.Edges)
	}
	// "missing" is still nowhere, and must stay visible as such.
	if !meshHasEdge(g, callerID, "unresolved:process:missing", "calls") {
		t.Errorf("edge to still-undeployed %q missing from %+v", "missing", g.Edges)
	}
}

// meshProcessID spells the node id the mesh gives a deployment, so the tests read
// the same way the payload does.
func meshProcessID(key uint64) string {
	return "process:" + strconv.FormatUint(key, 10)
}

// workerMeshBPMN names a mail worker the way every model names one (ADR-0036/0041):
// by name, with no endpoint and no secret. The attribute is still connector="…" —
// that is the model contract ADR-0203 deliberately leaves alone.
const workerMeshBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:atlas="http://atlas/schema/1.0">
  <process id="notifier" name="Notifier" isExecutable="true">
    <startEvent id="start"/>
    <serviceTask id="notify">
      <extensionElements><atlas:mailConnector connector="ops-mail" to="a@b.ch" subject="hi" body="hi"/></extensionElements>
    </serviceTask>
    <endEvent id="end"/>
    <sequenceFlow id="f1" sourceRef="start" targetRef="notify"/>
    <sequenceFlow id="f2" sourceRef="notify" targetRef="end"/>
  </process>
</definitions>`

// TestPanoramaMeshShowsAnUnconfiguredWorker is the finding a model cannot make
// about itself. It names a worker by name and carries nothing that says whether that
// name exists here, so a process can deploy clean and then park its first token
// (ADR-0158). The landscape is on the outside, next to the configured workers, and
// says so before anything runs.
func TestPanoramaMeshShowsAnUnconfiguredWorker(t *testing.T) {
	ts := newTestServer(t)

	code, body := doReq(t, ts, http.MethodPost, "/api/v1/deployments", workerMeshBPMN, "application/xml")
	if code != http.StatusOK {
		t.Fatalf("deploy status = %d, body = %s", code, body)
	}
	var dep struct {
		Key uint64 `json:"key"`
	}
	if err := json.Unmarshal(body, &dep); err != nil {
		t.Fatalf("decode deploy: %v", err)
	}

	g := getMesh(t, ts)
	if n := meshNodeByID(t, g, "unresolved:worker:ops-mail"); n.Name != "ops-mail" {
		t.Errorf("unresolved worker node = %+v", n)
	}
	if !meshHasEdge(g, meshProcessID(dep.Key), "unresolved:worker:ops-mail", "uses") {
		t.Errorf("uses edge to the unconfigured worker missing from %+v", g.Edges)
	}
}

// TestPanoramaMeshNeverCarriesAWorkerEndpoint is the disclosure bound, asserted
// against a real configured worker on a real server rather than against the
// derivation alone: the endpoint reaches the store, and must not reach the wire.
func TestPanoramaMeshNeverCarriesAWorkerEndpoint(t *testing.T) {
	ts := newTestServer(t)
	const endpoint = "smtp://mesh-secret-canary.invalid:45987"

	code, body := doReq(t, ts, http.MethodPost, "/api/v1/configured-workers",
		`{"name":"ops-mail","kind":"mail","endpoint":"`+endpoint+`","sender":"ops@example.test"}`, "application/json")
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("create worker status = %d, body = %s", code, body)
	}
	if code, body = doReq(t, ts, http.MethodPost, "/api/v1/deployments", workerMeshBPMN, "application/xml"); code != http.StatusOK {
		t.Fatalf("deploy status = %d, body = %s", code, body)
	}

	code, raw := doReq(t, ts, http.MethodGet, "/api/v1/panorama/mesh", "", "")
	if code != http.StatusOK {
		t.Fatalf("mesh status = %d, body = %s", code, raw)
	}
	// Search for a canary tied specifically to the endpoint. A bare port such as
	// "587" can occur in the unrelated observedAt Unix timestamp and made this
	// disclosure test fail depending on the second in which it ran.
	for _, leak := range []string{endpoint, "mesh-secret-canary.invalid"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("mesh payload leaks %q: %s", leak, raw)
		}
	}
	// The dependency is still drawn — the endpoint is what stays out, not the edge.
	var g meshGraph
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatalf("decode: %v", err)
	}
	var found bool
	for _, n := range g.Nodes {
		if n.Kind == "worker" && n.Name == "ops-mail" {
			found = true
			// The Worker Type is what a worker node carries besides its name, and
			// it is named workerType on the wire: this surface is new, so it speaks
			// the vocabulary of ADR-0203 rather than the store's older spelling.
			if n.WorkerType != "mail" {
				t.Errorf("worker node = %+v, want workerType %q", n, "mail")
			}
		}
	}
	if !found {
		t.Errorf("configured worker missing from %+v", g.Nodes)
	}
}

// TestLandscapeDrawsItsPeersAndSaysWhatTheyAre is what makes unreachable and stale
// producible on the landscape at all.
//
// Before this the mesh contacted nothing, so it declared both states unproducible —
// true, and useless: an operator scanning the picture for trouble could not see that
// a whole peer had gone away. A deployment target that does not answer is now a node
// on the landscape with a finding on it.
func TestLandscapeDrawsItsPeersAndSaysWhatTheyAre(t *testing.T) {
	ts := newTestServer(t)

	code, body := doReq(t, ts, http.MethodGet, "/api/v1/panorama/mesh", "", "")
	if code != http.StatusOK {
		t.Fatalf("mesh status = %d, body = %s", code, body)
	}
	var bare struct {
		Nodes  []struct{ ID, Kind string } `json:"nodes"`
		Status struct {
			Unavailable []struct{ State, Reason string } `json:"unavailable"`
		} `json:"status"`
	}
	if err := json.Unmarshal(body, &bare); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	// With no target configured the landscape reaches nothing, and says so — naming
	// what would change that rather than only that it cannot.
	if len(bare.Status.Unavailable) != 2 {
		t.Fatalf("a peerless landscape declares %#v, want unreachable and stale",
			bare.Status.Unavailable)
	}
	for _, u := range bare.Status.Unavailable {
		if !strings.Contains(u.Reason, "deployment target") {
			t.Errorf("%q does not say what would make it producible: %q", u.State, u.Reason)
		}
	}

	// Now configure one. Nothing is listening at that address, so asking it is the
	// case this whole slice is for.
	code, body = doReq(t, ts, http.MethodPost, "/api/v1/targets",
		`{"name":"Production","baseUrl":"https://atlas.example.test"}`, "application/json")
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("create target status = %d, body = %s", code, body)
	}

	code, body = doReq(t, ts, http.MethodGet, "/api/v1/panorama/mesh", "", "")
	if code != http.StatusOK {
		t.Fatalf("mesh status = %d, body = %s", code, body)
	}
	var peered struct {
		Nodes []struct {
			ID       string `json:"id"`
			Kind     string `json:"kind"`
			Name     string `json:"name"`
			State    string `json:"state"`
			Severity string `json:"severity"`
			Reason   string `json:"reason"`
		} `json:"nodes"`
		Status struct {
			Unavailable []struct{ State, Reason string } `json:"unavailable"`
		} `json:"status"`
	}
	if err := json.Unmarshal(body, &peered); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}

	var target *struct {
		ID       string `json:"id"`
		Kind     string `json:"kind"`
		Name     string `json:"name"`
		State    string `json:"state"`
		Severity string `json:"severity"`
		Reason   string `json:"reason"`
	}
	for i := range peered.Nodes {
		if peered.Nodes[i].Kind == "target" {
			target = &peered.Nodes[i]
		}
	}
	if target == nil {
		t.Fatalf("no target node on the landscape: %s", body)
	}
	if target.Name != "Production" {
		t.Errorf("target name = %q, want the operator's name for it", target.Name)
	}
	// Unreachable, not critical: "I could not reach it" and "it is broken" are
	// different findings (ADR-0211 §4).
	if target.State != "unreachable" || target.Severity != "attention" {
		t.Errorf("a peer that does not answer = %q/%q, want unreachable and attention",
			target.State, target.Severity)
	}
	if target.Reason == "" {
		t.Error("the target carries no reason; a finding without one is not actionable")
	}
	// And the payload stops declaring what it can now produce.
	if len(peered.Status.Unavailable) != 0 {
		t.Errorf("Unavailable = %#v on a landscape that drew a peer", peered.Status.Unavailable)
	}

	// The base URL never reaches the payload: it is this operator's map of where
	// their infrastructure lives, and the landscape is opened by anybody with
	// modeler access.
	for _, leak := range []string{"atlas.example.test", "https://", "credentialRef"} {
		if strings.Contains(string(body), leak) {
			t.Errorf("the landscape leaks %q: %s", leak, body)
		}
	}
}

// getMeshWithDrafts asks for the landscape with saved-but-undeployed diagrams on it.
func getMeshWithDrafts(t *testing.T, ts *httptest.Server) meshGraph {
	t.Helper()
	code, body := doReq(t, ts, http.MethodGet, "/api/v1/panorama/mesh?drafts=1", "", "")
	if code != http.StatusOK {
		t.Fatalf("GET mesh?drafts=1 status = %d, body = %s", code, body)
	}
	var g meshGraph
	if err := json.Unmarshal(body, &g); err != nil {
		t.Fatalf("decode mesh: %v (%s)", err, body)
	}
	return g
}

// meshKinds counts nodes per kind.
func meshKinds(g meshGraph) map[string]int {
	out := map[string]int{}
	for _, n := range g.Nodes {
		out[n.Kind]++
	}
	return out
}

// TestPanoramaMeshLeavesDraftsOutUnlessAsked is the default this feature costs
// nothing by: an estate holds several drafts per deployed process, so a landscape
// that always carried them would spend the size budget (ADR-0211 §7) on work the
// engine has never been given. Asking is one query parameter; not asking is the
// picture that was there before.
func TestPanoramaMeshLeavesDraftsOutUnlessAsked(t *testing.T) {
	ts := newTestServer(t)

	code, body := doReq(t, ts, http.MethodPost, draftPath("-"), idBPMN("only-a-plan"), "application/xml")
	if code != http.StatusOK {
		t.Fatalf("save draft status = %d, body = %s", code, body)
	}

	if got := meshKinds(getMesh(t, ts))["draft"]; got != 0 {
		t.Errorf("draft nodes on the default mesh = %d, want none", got)
	}

	g := getMeshWithDrafts(t, ts)
	n := meshNodeByID(t, g, "draft:only-a-plan")
	if n.Kind != "draft" || n.ProcessID != "only-a-plan" {
		t.Errorf("draft node = %+v, want a draft keyed by its process id", n)
	}
	if n.Version != 0 {
		t.Errorf("Version = %d — a draft has no deployed version", n.Version)
	}
}

// TestPanoramaMeshOmitsADraftOfAnAlreadyDeployedProcess: once a diagram is deployed
// it is on the picture as a process, and its draft is the editable copy of that same
// work. Drawing both would put a twin beside every node and say nothing true about
// either.
func TestPanoramaMeshOmitsADraftOfAnAlreadyDeployedProcess(t *testing.T) {
	ts := newTestServer(t)

	code, body := doReq(t, ts, http.MethodPost, draftPath("-"), idBPMN("shipped"), "application/xml")
	if code != http.StatusOK {
		t.Fatalf("save draft status = %d, body = %s", code, body)
	}
	code, body = doReq(t, ts, http.MethodPost, "/api/v1/deployments", idBPMN("shipped"), "application/xml")
	if code != http.StatusOK {
		t.Fatalf("deploy status = %d, body = %s", code, body)
	}

	g := getMeshWithDrafts(t, ts)
	if got := meshKinds(g)["draft"]; got != 0 {
		t.Errorf("draft nodes = %d, want none — %q is deployed and already on the picture", got, "shipped")
	}
	if got := meshKinds(g)["process"]; got != 1 {
		t.Errorf("process nodes = %d, want 1", got)
	}
}

// TestPanoramaMeshDraftNeverCarriesARuntimeClaim guards the one way this node kind
// could mislead. A draft has never run, so every field that reports running — state
// worth colouring, incidents, an instance tally — has to be absent rather than zero,
// and it must not be offered a deployment key it does not have.
func TestPanoramaMeshDraftNeverCarriesARuntimeClaim(t *testing.T) {
	ts := newTestServer(t)

	code, body := doReq(t, ts, http.MethodPost, draftPath("-"), idBPMN("plan"), "application/xml")
	if code != http.StatusOK {
		t.Fatalf("save draft status = %d, body = %s", code, body)
	}

	code, body = doReq(t, ts, http.MethodGet, "/api/v1/panorama/mesh?drafts=1", "", "")
	if code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", code, body)
	}
	var raw struct {
		Nodes []map[string]any `json:"nodes"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	var node map[string]any
	for _, n := range raw.Nodes {
		if n["id"] == "draft:plan" {
			node = n
		}
	}
	if node == nil {
		t.Fatalf("no draft node in %s", body)
	}
	if node["state"] != "unbound" || node["severity"] != "unknown" {
		t.Errorf("state = %v severity = %v, want unbound and the neutral class", node["state"], node["severity"])
	}
	for _, field := range []string{"incidents", "sites", "runtime", "version"} {
		if _, present := node[field]; present {
			t.Errorf("draft node carries %q = %v — a plan reports nothing about running",
				field, node[field])
		}
	}
}

// meshEdgeOf finds exactly one edge by its identity triple. Distinct from
// meshHasEdge: this needs the edge, and needs to know the deduplication left one.
func meshEdgeOf(t *testing.T, g meshGraph, from, to, kind string) meshEdge {
	t.Helper()
	var found []meshEdge
	for _, e := range g.Edges {
		if e.From == from && e.To == to && e.Kind == kind {
			found = append(found, e)
		}
	}
	if len(found) != 1 {
		t.Fatalf("edges %s -%s-> %s = %d, want exactly 1: %+v", from, kind, to, len(found), g.Edges)
	}
	return found[0]
}

// TestPanoramaMeshCountsWhatActuallyTookTheEdge is the join of ADR-0400 asserted
// against a real server rather than against the derivation alone, which is the only
// place it can be asserted at all.
//
// The derivation tests build a Landscape by hand and so agree with whatever element
// index they are handed. What they cannot catch is the collector attributing one
// element's traffic to another — and that is the failure that matters, because the
// count would look plausible and name the wrong edge. Here the engine picks the index
// when it compiles the model, the engine increments the counter when a token arrives,
// and the only thing under test is whether the picture joins the two correctly.
func TestPanoramaMeshCountsWhatActuallyTookTheEdge(t *testing.T) {
	ts := newTestServer(t)

	code, body := doReq(t, ts, http.MethodPost, "/api/v1/deployments", workerMeshBPMN, "application/xml")
	if code != http.StatusOK {
		t.Fatalf("deploy status = %d, body = %s", code, body)
	}
	var dep struct {
		Key uint64 `json:"key"`
	}
	if err := json.Unmarshal(body, &dep); err != nil {
		t.Fatalf("decode deploy: %v", err)
	}
	edge := func() meshEdge {
		return meshEdgeOf(t, getMesh(t, ts), meshProcessID(dep.Key), "unresolved:worker:ops-mail", "uses")
	}

	// Nothing has run. The counter has been read and holds nothing for this element,
	// which is zero rather than absent — and it arrives with the window that qualifies
	// it, because a bare zero is what gets misread as "dead" (ADR-0400).
	before := edge()
	if before.Taken == nil {
		t.Fatalf("edge carries no count on a server whose counters read fine: %+v", before)
	}
	if *before.Taken != 0 {
		t.Errorf("Taken = %d before anything ran, want 0", *before.Taken)
	}
	if before.TakenSince == 0 {
		t.Error("TakenSince = 0, want the deployment stamp: a count without its window says nothing")
	}

	// Two instances, so the assertion is a count and not a boolean. The service task
	// names a worker nobody configured, so each token parks on it — activation is what
	// the counter folds, and it does not wait for anybody to serve the job.
	for i := 0; i < 2; i++ {
		if code, b := doReq(t, ts, http.MethodPost, "/api/v1/instances", `{"processId":"notifier"}`, "application/json"); code != http.StatusOK {
			t.Fatalf("start instance %d: status = %d, body = %s", i, code, b)
		}
	}

	after := edge()
	if after.Taken == nil {
		t.Fatalf("edge lost its count after two instances ran: %+v", after)
	}
	if *after.Taken != 2 {
		t.Errorf("Taken = %d after two instances, want 2 — the element the edge is anchored on was activated twice", *after.Taken)
	}
	if after.TakenSince != before.TakenSince {
		t.Errorf("TakenSince moved from %d to %d; the window is the deployment and does not change under traffic",
			before.TakenSince, after.TakenSince)
	}
}

// TestPanoramaMeshNamesTheRuntimeItDerivedFrom is ADR-0401 §1 against a real server.
//
// The derivation tests are handed a runtime id and check that it travels. What they
// cannot check is the half that matters here: that the id on the payload is *this
// installation's own* — the one the node descriptor publishes and a peer would use to
// address it. A graph carrying a runtime id nobody else would recognise is worse than
// one carrying none, because a consumer would join on it.
//
// So this asserts the two ends agree: GET /api/v1/node and GET /api/v1/panorama/mesh.
func TestPanoramaMeshNamesTheRuntimeItDerivedFrom(t *testing.T) {
	ts := newTestServer(t)

	code, body := doReq(t, ts, http.MethodGet, "/api/v1/node", "", "")
	if code != http.StatusOK {
		t.Fatalf("GET node status = %d, body = %s", code, body)
	}
	var descriptor struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &descriptor); err != nil {
		t.Fatalf("decode descriptor: %v", err)
	}
	if descriptor.ID == "" {
		t.Fatal("the node descriptor has no id; this server cannot name itself at all")
	}

	g := getMesh(t, ts)
	if g.RuntimeID != descriptor.ID {
		t.Errorf("mesh runtimeId = %q, descriptor id = %q — the keys in this document must be attributable to the runtime a peer would address (ADR-0401 §1)",
			g.RuntimeID, descriptor.ID)
	}
}

// TestPanoramaMeshDeploymentNamesItsRuntimeAndDrawsNoDefinition pins both halves of
// what ADR-0401 §2 does on a server that holds one of everything — which is every
// installation today.
//
// A deployment says which runtime holds it, so the pair `(runtimeId, key)` is complete
// without a second lookup. And no definition node is drawn, because the collector reads
// the latest deployment per process id: the definition has exactly one deployment, the
// two would stand in a permanent 1:1 relation, and a node per process against a measured
// 400-node budget is what the rule exists to avoid.
func TestPanoramaMeshDeploymentNamesItsRuntimeAndDrawsNoDefinition(t *testing.T) {
	ts := newTestServer(t)

	code, body := doReq(t, ts, http.MethodPost, "/api/v1/deployments", workerMeshBPMN, "application/xml")
	if code != http.StatusOK {
		t.Fatalf("deploy status = %d, body = %s", code, body)
	}
	var dep struct {
		Key uint64 `json:"key"`
	}
	if err := json.Unmarshal(body, &dep); err != nil {
		t.Fatalf("decode deploy: %v", err)
	}

	g := getMesh(t, ts)
	node := meshNodeByID(t, g, meshProcessID(dep.Key))
	if node.RuntimeID == "" {
		t.Error("the deployment carries no runtime id, so its key cannot be placed (ADR-0401 §1)")
	}
	if node.RuntimeID != g.RuntimeID {
		t.Errorf("deployment runtimeId = %q, graph runtimeId = %q — a locally read deployment belongs to the deriving runtime",
			node.RuntimeID, g.RuntimeID)
	}
	if node.Definition != "" {
		t.Errorf("deployment names definition %q; nothing draws one here, so nothing should point at one", node.Definition)
	}
	for _, n := range g.Nodes {
		if n.Kind == "definition" {
			t.Errorf("drew a definition node on a single-runtime server: %+v", n)
		}
	}
	for _, e := range g.Edges {
		if e.Kind == "deploys" {
			t.Errorf("drew a %q edge with no definition node to carry it: %+v", e.Kind, e)
		}
	}
}
