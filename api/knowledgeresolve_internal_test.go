package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/capability"
	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/infomodel"
	"github.com/pblumer/atlas/compiler"
)

// pendingKnowledgeResolvers is every declared kind without a resolver in the server:
// ADR-0420 §1's guard, moved here from graphmodel now that the server registers
// resolvers. The native store's resolver (asserted kinds) removes the rest.
var pendingKnowledgeResolvers = []string{"assertion", "policy", "source"}

func TestEveryKindHasAResolverOrIsPending(t *testing.T) {
	var reg graphmodel.Registry
	if err := reg.Register(ownedResolver{newServerForErrors(t)}); err != nil {
		t.Fatal(err)
	}
	if got := reg.Missing(); !slices.Equal(got, pendingKnowledgeResolvers) {
		t.Fatalf("kinds without a resolver = %q, pending = %q", got, pendingKnowledgeResolvers)
	}
	for _, k := range ownedKinds {
		if r, ok := reg.For(k); !ok || !slices.Contains(r.Kinds(), k) {
			t.Fatalf("no resolver for owned kind %s", k)
		}
	}
}

// callerBPMN calls a process of another application (from two call activities), one
// nobody deployed, and one redirected by an override; it uses a configured worker and
// a decision.
const resolveCallerBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
    xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" xmlns:atlas="http://atlas/schema/1.0">
  <process id="Process_Approve" name="Approve order" isExecutable="true">
    <startEvent id="s"/>
    <callActivity id="c1" name="Invoice it"><extensionElements><zeebe:calledElement processId="Process_Invoice"/></extensionElements></callActivity>
    <callActivity id="c2"><extensionElements><zeebe:calledElement processId="Process_Ghost"/></extensionElements></callActivity>
    <callActivity id="c3"><extensionElements><zeebe:calledElement processId="Process_Old"/></extensionElements></callActivity>
    <callActivity id="c4"><extensionElements><zeebe:calledElement processId="Process_Invoice"/></extensionElements></callActivity>
    <serviceTask id="m"><extensionElements><atlas:mailConnector connector="office365" to="a@example.com" subject="s" body="b"/></extensionElements></serviceTask>
    <businessRuleTask id="d"><extensionElements><zeebe:calledDecision decisionId="discount" resultVariable="r"/></extensionElements></businessRuleTask>
    <endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="c1"/>
    <sequenceFlow id="f2" sourceRef="c1" targetRef="c2"/>
    <sequenceFlow id="f3" sourceRef="c2" targetRef="c3"/>
    <sequenceFlow id="f4" sourceRef="c3" targetRef="c4"/>
    <sequenceFlow id="f4b" sourceRef="c4" targetRef="m"/>
    <sequenceFlow id="f5" sourceRef="m" targetRef="d"/>
    <sequenceFlow id="f6" sourceRef="d" targetRef="e"/>
  </process>
</definitions>`

func resolveSimpleBPMN(id string) string {
	return fmt.Sprintf(`<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id=%q isExecutable="true"><startEvent id="s"/><endEvent id="e"/>
    <sequenceFlow id="f" sourceRef="s" targetRef="e"/></process></definitions>`, id)
}

// seedDeployment puts a compiled definition into the registry as a deploy does.
func seedDeployment(t *testing.T, srv *Server, key uint64, version int32, project, name, bpmn string) {
	t.Helper()
	cp, err := compiler.Parse(key, version, strings.NewReader(bpmn))
	if err != nil {
		t.Fatalf("compile %d: %v", key, err)
	}
	srv.do(func() {
		d := &deployment{Key: key, ProcessID: cp.ProcessId(), Name: name, Version: version, ProjectID: project, cp: cp, xml: []byte(bpmn)}
		srv.deployments[key] = d
		srv.order = append(srv.order, key)
		if version > srv.versions[d.ProcessID] {
			srv.versions[d.ProcessID] = version
		}
	})
}

// resolveFixture is knowledgeAuthFixture's applications with an estate in every
// owning store.
func resolveFixture(t *testing.T) *Server {
	t.Helper()
	srv := knowledgeAuthFixture(t)
	seedDeployment(t, srv, 101, 1, "p-orders", "Approve order", resolveCallerBPMN)
	seedDeployment(t, srv, 102, 2, "p-orders", "Approve order", resolveCallerBPMN)
	seedDeployment(t, srv, 201, 1, "p-billing", "Invoice", resolveSimpleBPMN("Process_Invoice"))
	seedDeployment(t, srv, 202, 1, "p-billing", "New", resolveSimpleBPMN("Process_New"))
	seedDeployment(t, srv, 301, 1, "p-legacy", "Legacy", resolveSimpleBPMN("Process_Legacy")) // keyless: left out
	// Never t.Fatal on the loop goroutine: it would end the loop, and every later
	// s.do would wait forever. Collect, and fail after the turn.
	var errs []error
	must := func(err error) { errs = append(errs, err) }
	srv.do(func() {
		srv.versions["Process_Vanished"] = 1 // a version with no definition behind it
		must(srv.callOverrides.Save(callOverride{CalledProcessID: "Process_Old", Action: overrideRedirect, TargetProcessID: "Process_New"}))
		must(srv.connectors.Save(configuredWorker{ID: "w1", Name: "office365", Kind: "mail"}))
		must(srv.connectors.Save(configuredWorker{ID: "w2", Name: "has space", Kind: "mail"}))
		must(srv.dmnRegistry.DeployDecision(901, []byte(discountDMN)))
		must(srv.capabilityRecords.Save(capability.Capability{Key: "order-capture", Name: "Order capture", Requires: []string{"billing"},
			Realizations: []capability.Realization{
				{Kind: capability.RealizationProcess, ApplicationKey: "orders", ProcessID: "Process_Approve"},
				{Kind: capability.RealizationWorker, WorkerRef: "office365"},
				{Kind: capability.RealizationManual, Note: "by hand"},
			}}))
		must(srv.capabilityRecords.Save(capability.Capability{Key: "billing", Name: "Billing"}))
		must(srv.bundledRealizations.Save(capability.ApplicationRealizations{ApplicationID: "p-billing", ApplicationKey: "billing",
			Realizations: []capability.BundledRealization{{Capability: "billing", Kind: capability.RealizationProcess, ProcessID: "Process_Invoice"}}}))
		must(srv.valueStreamRecords.Save(capability.ValueStream{Key: "order-to-cash", Name: "Order to cash",
			Stages: []capability.Stage{{Key: "capture", Name: "Capture", Capabilities: []string{"order-capture"}}}}))
		must(srv.infomodelModels.Save(infomodel.Model{ID: "a1", ApplicationID: "p-orders", Name: "Orders",
			Classes: []infomodel.Class{{ID: "Order", Name: "Order"}}}))
		must(srv.infomodelModels.Save(infomodel.Model{ID: "a2", ApplicationID: "p-legacy", Name: "Legacy",
			Classes: []infomodel.Class{{ID: "Thing", Name: "Thing"}}}))
	})
	if err := errors.Join(errs...); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return srv
}

type scanned struct {
	nodes map[string]graphmodel.Node
	edges []string
}

func scanOwned(t *testing.T, srv *Server) scanned {
	t.Helper()
	got := scanned{nodes: map[string]graphmodel.Node{}}
	err := ownedResolver{srv}.Scan(context.Background(),
		func(n graphmodel.Node) error { got.nodes[n.ID.String()] = n; return nil },
		func(e graphmodel.Edge) error {
			line := fmt.Sprintf("%s %s %s (%s)", e.From, e.Kind, e.To, e.Provenance)
			if e.Element != "" || e.ElementType != "" {
				line += fmt.Sprintf(" [%s %s]", e.Element, e.ElementType)
			}
			got.edges = append(got.edges, line)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got.edges)
	return got
}

// TestOwnedResolverReadsEveryOwner: each owned kind comes from the store that owns it,
// under its canonical id, and each edge kind from where the catalogue says.
func TestOwnedResolverReadsEveryOwner(t *testing.T) {
	got := scanOwned(t, resolveFixture(t))
	wantNodes := map[string]string{
		"application:orders":                   "Orders",
		"application:billing":                  "Billing",
		"application:system":                   "System",
		"process:orders/Process_Approve":       "Approve order",
		"definition:orders/Process_Approve@1":  "Approve order",
		"definition:orders/Process_Approve@2":  "Approve order",
		"process:billing/Process_Invoice":      "Invoice",
		"definition:billing/Process_Invoice@1": "Invoice",
		"process:billing/Process_New":          "New",
		"definition:billing/Process_New@1":     "New",
		"worker:office365":                     "office365",
		"decision:discount":                    "discount",
		"capability:order-capture":             "Order capture",
		"capability:billing":                   "Billing",
		"valuestream:order-to-cash":            "Order to cash",
		"stage:order-to-cash/capture":          "Capture",
		"class:orders/Order":                   "Order",
		// The activities of the current version, by the model's name or else their id.
		"activity:orders/Process_Approve/c1": "Invoice it",
		"activity:orders/Process_Approve/c2": "c2",
		"activity:orders/Process_Approve/c3": "c3",
		"activity:orders/Process_Approve/c4": "c4",
		"activity:orders/Process_Approve/m":  "m",
		"activity:orders/Process_Approve/d":  "d",
	}
	for id, label := range wantNodes {
		if n, ok := got.nodes[id]; !ok || n.Label != label || n.State != graphmodel.Resolved {
			t.Errorf("node %s = %+v, want label %q resolved", id, n, label)
		}
	}
	for id, typ := range map[string]string{"activity:orders/Process_Approve/c1": "callActivity", "activity:orders/Process_Approve/m": "serviceTask",
		"activity:orders/Process_Approve/d": "businessRuleTask", "process:orders/Process_Approve": ""} {
		if got.nodes[id].ElementType != typ {
			t.Errorf("node %s has element type %q, want %q", id, got.nodes[id].ElementType, typ)
		}
	}
	if len(got.nodes) != len(wantNodes) {
		t.Errorf("nodes = %d, want %d (keyless applications and unnameable workers are left out): %v", len(got.nodes), len(wantNodes), got.nodes)
	}
	wantEdges := []string{
		// what an activity calls and uses, as its process does
		"activity:orders/Process_Approve/c1 calls process:billing/Process_Invoice (derived) [c1 callActivity]",
		"activity:orders/Process_Approve/c2 calls process:orders/Process_Ghost (derived) [c2 callActivity]",
		"activity:orders/Process_Approve/c3 calls process:billing/Process_New (derived) [c3 callActivity]",
		"activity:orders/Process_Approve/c4 calls process:billing/Process_Invoice (derived) [c4 callActivity]",
		"activity:orders/Process_Approve/d uses decision:discount (derived) [d businessRuleTask]",
		"activity:orders/Process_Approve/m uses worker:office365 (derived) [m serviceTask]",
		"application:billing contains process:billing/Process_Invoice (derived)",
		"application:billing contains process:billing/Process_New (derived)",
		"application:orders contains class:orders/Order (derived)",
		"application:orders contains process:orders/Process_Approve (derived)",
		"capability:order-capture requires capability:billing (authored)",
		"definition:billing/Process_Invoice@1 version-of process:billing/Process_Invoice (derived)",
		"definition:billing/Process_New@1 version-of process:billing/Process_New (derived)",
		"definition:orders/Process_Approve@1 version-of process:orders/Process_Approve (derived)",
		"definition:orders/Process_Approve@2 version-of process:orders/Process_Approve (derived)",
		"process:billing/Process_Invoice realizes capability:billing (taken)",
		// across applications from two call activities, unresolved under the caller's
		// key, and through an override: one relationship per element, with its id and type
		"process:orders/Process_Approve calls process:billing/Process_Invoice (derived) [c1 callActivity]",
		"process:orders/Process_Approve calls process:billing/Process_Invoice (derived) [c4 callActivity]",
		"process:orders/Process_Approve calls process:billing/Process_New (derived) [c3 callActivity]",
		"process:orders/Process_Approve calls process:orders/Process_Ghost (derived) [c2 callActivity]",
		"process:orders/Process_Approve contains activity:orders/Process_Approve/c1 (derived)",
		"process:orders/Process_Approve contains activity:orders/Process_Approve/c2 (derived)",
		"process:orders/Process_Approve contains activity:orders/Process_Approve/c3 (derived)",
		"process:orders/Process_Approve contains activity:orders/Process_Approve/c4 (derived)",
		"process:orders/Process_Approve contains activity:orders/Process_Approve/d (derived)",
		"process:orders/Process_Approve contains activity:orders/Process_Approve/m (derived)",
		"process:orders/Process_Approve realizes capability:order-capture (authored)",
		"process:orders/Process_Approve uses decision:discount (derived) [d businessRuleTask]",
		"process:orders/Process_Approve uses worker:office365 (derived) [m serviceTask]",
		"stage:order-to-cash/capture needs capability:order-capture (authored)",
		"valuestream:order-to-cash has-stage stage:order-to-cash/capture (authored)",
		"worker:office365 realizes capability:order-capture (authored)",
	}
	if !slices.Equal(got.edges, wantEdges) {
		t.Fatalf("edges:\n%s\nwant:\n%s", strings.Join(got.edges, "\n"), strings.Join(wantEdges, "\n"))
	}
	for _, e := range got.edges {
		parts := strings.Fields(e)
		ek, _ := graphmodel.EdgeKindOf(parts[1])
		if !ek.Allows(graphmodel.MustParse(parts[0]).Kind(), graphmodel.MustParse(parts[2]).Kind()) {
			t.Fatalf("edge outside the catalogue: %s", e)
		}
	}
}

func TestOwnedResolverResolveAndNeighbours(t *testing.T) {
	srv := resolveFixture(t)
	r := ownedResolver{srv}
	ids := []graphmodel.ID{graphmodel.MustParse("process:orders/Process_Approve"), graphmodel.MustParse("process:orders/Process_Ghost")}
	out := make([]graphmodel.Node, len(ids))
	if err := r.Resolve(context.Background(), ids, out); err != nil {
		t.Fatal(err)
	}
	if out[0].State != graphmodel.Resolved || out[0].Label != "Approve order" || out[1].State != graphmodel.Unresolved || out[1].ID != ids[1] {
		t.Fatalf("Resolve = %+v", out)
	}
	if err := r.Resolve(context.Background(), []graphmodel.ID{graphmodel.MustParse("policy:01890a5d-ac96-774b-bcce-b302099a8057")}, out[:1]); !errors.Is(err, graphmodel.ErrUnknownKind) {
		t.Fatalf("Resolve of an asserted kind = %v", err)
	}
	collect := func(id string, dir graphmodel.Direction, kinds ...string) []string {
		var es []string
		if err := r.Neighbours(context.Background(), graphmodel.MustParse(id), dir, kinds, func(e graphmodel.Edge) error {
			es = append(es, e.Kind+" "+e.From.String()+">"+e.To.String())
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		slices.Sort(es)
		return es
	}
	if got := collect("capability:order-capture", graphmodel.In); len(got) != 3 {
		t.Fatalf("in = %v", got) // realized by a process and a worker, needed by a stage
	}
	if got := collect("capability:order-capture", graphmodel.Out); !slices.Equal(got, []string{"requires capability:order-capture>capability:billing"}) {
		t.Fatalf("out = %v", got)
	}
	if got := collect("capability:order-capture", graphmodel.Both, "realizes"); len(got) != 2 {
		t.Fatalf("both, realizes = %v", got)
	}
	boom := errors.New("stop")
	if err := r.Neighbours(context.Background(), graphmodel.MustParse("capability:order-capture"), graphmodel.Both, nil, func(graphmodel.Edge) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("fn's error = %v", err)
	}
	if !slices.Equal(r.Kinds(), ownedKinds) {
		t.Fatalf("Kinds = %v", r.Kinds())
	}
}

func TestOwnedResolverScanStopsOnTheCallersError(t *testing.T) {
	r := ownedResolver{resolveFixture(t)}
	boom := errors.New("stop")
	if err := r.Scan(context.Background(), func(graphmodel.Node) error { return boom }, nil); !errors.Is(err, boom) {
		t.Fatalf("node error = %v", err)
	}
	if err := r.Scan(context.Background(), func(graphmodel.Node) error { return nil }, func(graphmodel.Edge) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("edge error = %v", err)
	}
}

// TestOwnedResolverFailsOnAnOwnerItCannotRead: an owner that cannot be read fails the
// whole call. An estate with a store missing is not an estate without its things.
func TestOwnedResolverFailsOnAnOwnerItCannotRead(t *testing.T) {
	for _, store := range []string{"projects", "call-overrides", "connectors", "capabilities", "capability-realizations", "value-streams", "information-models"} {
		t.Run(store, func(t *testing.T) {
			srv := resolveFixture(t)
			breakStore(t, srv.dataDir, store)
			r := ownedResolver{srv}
			out := make([]graphmodel.Node, 1)
			if err := r.Resolve(context.Background(), []graphmodel.ID{graphmodel.MustParse("application:orders")}, out); err == nil {
				t.Error("Resolve succeeded")
			}
			if err := r.Neighbours(context.Background(), graphmodel.MustParse("application:orders"), graphmodel.Out, nil, nil); err == nil {
				t.Error("Neighbours succeeded")
			}
			if err := r.Scan(context.Background(), nil, nil); err == nil {
				t.Error("Scan succeeded")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (ownedResolver{newServerForErrors(t)}).Scan(ctx, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Scan = %v", err)
	}
}

// TestOwnedGraphLeavesOutWhatCannotBeNamed: an id its kind's grammar refuses is no
// node, and an edge to or from it is dropped with it, whichever side it is on.
func TestOwnedGraphLeavesOutWhatCannotBeNamed(t *testing.T) {
	f := ownedFacts{
		apps:        []factApp{{"ok", "OK"}, {"bad key", "Bad"}},
		definitions: []factDefinition{{"ok", "P/x", "slash", 1}},
		processes: []factProcess{
			{app: "ok", process: "P", calls: []factCall{{app: "ok", process: "bad id"}}, workers: []factUse{{name: "a b"}}, decisions: []factUse{{name: "d:x"}}},
			{app: "bad key", process: "P"},
		},
		caps: []capability.Capability{
			{Key: "c", Requires: []string{"x y"}, Realizations: []capability.Realization{
				{Kind: capability.RealizationProcess, ApplicationKey: "ok", ProcessID: "x/y"},
				{Kind: capability.RealizationWorker, WorkerRef: "x y"},
			}},
		},
		streams: []capability.ValueStream{{Key: "v", Stages: []capability.Stage{{Key: "s t", Capabilities: []string{"c"}}, {Key: "s", Capabilities: []string{"x y"}}}}},
		classes: []factClass{{"bad key", "C", "C"}},
	}
	g := f.graph()
	var ids []string
	for _, id := range g.order {
		ids = append(ids, id.String())
	}
	if want := []string{"application:ok", "capability:c", "process:ok/P", "stage:v/s", "valuestream:v"}; !slices.Equal(ids, want) {
		t.Fatalf("nodes = %v, want %v", ids, want)
	}
	var es []string
	for _, e := range g.edges {
		es = append(es, e.From.String()+" "+e.Kind+" "+e.To.String())
	}
	if want := []string{"application:ok contains process:ok/P", "valuestream:v has-stage stage:v/s"}; !slices.Equal(es, want) {
		t.Fatalf("edges = %v, want %v", es, want)
	}
}

// TestBpmnElementTypeIsTheXMLsName: an activity's type is spelled as the BPMN XML
// spells it, also where the compiler splits one type by how it runs; an event or a
// gateway is no activity.
func TestBpmnElementTypeIsTheXMLsName(t *testing.T) {
	for typ, want := range map[compiler.BpmnType]string{
		compiler.TypeServiceTask:      "serviceTask",
		compiler.TypeConnectorTask:    "serviceTask",
		compiler.TypeMockupTask:       "serviceTask",
		compiler.TypeScriptTask:       "scriptTask",
		compiler.TypeScriptJobTask:    "scriptTask",
		compiler.TypeBusinessRuleTask: "businessRuleTask",
		compiler.TypeUserTask:         "userTask",
		compiler.TypeSendTask:         "sendTask",
		compiler.TypeReceiveTask:      "receiveTask",
		compiler.TypeTask:             "task",
		compiler.TypeSubProcess:       "subProcess",
		compiler.TypeAdHocSubProcess:  "adHocSubProcess",
		compiler.TypeCallActivity:     "callActivity",
	} {
		if got, ok := bpmnElementType(typ); got != want || !ok {
			t.Errorf("bpmnElementType(%v) = %q, %v, want %q", typ, got, ok, want)
		}
	}
	for _, typ := range []compiler.BpmnType{compiler.TypeStartEvent, compiler.TypeEndEvent, compiler.TypeExclusiveGateway, compiler.TypeBoundaryEvent} {
		if got, ok := bpmnElementType(typ); ok || got != "" {
			t.Errorf("bpmnElementType(%v) = %q, %v, want no activity", typ, got, ok)
		}
	}
}

// TestActivitiesOfAModelWithEveryKind: every activity of a model becomes a node with
// its type, a transaction reads as one, a nested task is listed with the rest, and
// events and gateways are left out.
func TestActivitiesOfAModelWithEveryKind(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	const bpmn = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="Process_Kinds" isExecutable="true">
    <startEvent id="s"/>
    <userTask id="u" name="Approve"/>
    <manualTask id="h"/>
    <exclusiveGateway id="g"/>
    <subProcess id="sp"><startEvent id="s2"/><task id="inner" name="Inner"/><endEvent id="e2"/>
      <sequenceFlow id="i1" sourceRef="s2" targetRef="inner"/><sequenceFlow id="i2" sourceRef="inner" targetRef="e2"/></subProcess>
    <transaction id="tx"><startEvent id="s3"/><endEvent id="e3"/><sequenceFlow id="t1" sourceRef="s3" targetRef="e3"/></transaction>
    <endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="u"/>
    <sequenceFlow id="f2" sourceRef="u" targetRef="h"/>
    <sequenceFlow id="f3" sourceRef="h" targetRef="g"/>
    <sequenceFlow id="f4" sourceRef="g" targetRef="sp"/>
    <sequenceFlow id="f5" sourceRef="sp" targetRef="tx"/>
    <sequenceFlow id="f6" sourceRef="tx" targetRef="e"/>
  </process>
</definitions>`
	cp, err := compiler.Parse(7, 1, strings.NewReader(bpmn))
	if err != nil {
		t.Fatal(err)
	}
	d := &deployment{Key: 7, ProcessID: "Process_Kinds", Version: 1, cp: cp, xml: []byte(bpmn)}
	var got []string
	srv.do(func() {
		for _, a := range srv.activitiesOf(d) {
			got = append(got, a.at.id+" "+a.at.typ+" "+a.name)
		}
	})
	slices.Sort(got)
	want := []string{"h task h", "inner task Inner", "sp subProcess sp", "tx transaction tx", "u userTask Approve"}
	if !slices.Equal(got, want) {
		t.Fatalf("activities = %q, want %q", got, want)
	}
}

// TestOwnedResolverResolvesADecisionCalledByItsIdentifier: a business rule task may
// name a decision by its FEEL identifier rather than its label (ADR-0385), and the
// engine runs it either way. The knowledge graph draws that use against the deployed
// decision, under the label it is published by, not against an id nothing defines.
func TestOwnedResolverResolvesADecisionCalledByItsIdentifier(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	seedDeployment(t, srv, 101, 1, "p-orders", "Risk", `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
    xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
  <process id="Process_Risk" isExecutable="true">
    <startEvent id="s"/>
    <businessRuleTask id="d"><extensionElements><zeebe:calledDecision decisionId="risiko" resultVariable="r"/></extensionElements></businessRuleTask>
    <endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="d"/>
    <sequenceFlow id="f2" sourceRef="d" targetRef="e"/>
  </process>
</definitions>`)
	var err error
	srv.do(func() {
		err = srv.dmnRegistry.DeployDecision(901, []byte(`<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="https://www.omg.org/spec/DMN/20230324/MODEL/" id="leaf" name="leaf" namespace="http://atlas/dmn">
  <inputData id="in_k" name="alter"><variable name="alter" typeRef="number"/></inputData>
  <decision id="d_k" name="Kunden-Risiko">
    <variable name="risiko" typeRef="number"/>
    <informationRequirement id="ir_k"><requiredInput href="#in_k"/></informationRequirement>
    <literalExpression id="le_k"><text>alter * 2</text></literalExpression>
  </decision>
</definitions>`))
	})
	if err != nil {
		t.Fatalf("deploy decision: %v", err)
	}

	got := scanOwned(t, srv)
	if n, ok := got.nodes["decision:Kunden-Risiko"]; !ok || n.Label != "Kunden-Risiko" {
		t.Errorf("decision node = %+v, %v", n, ok)
	}
	for _, want := range []string{
		"process:orders/Process_Risk uses decision:Kunden-Risiko (derived) [d businessRuleTask]",
		"activity:orders/Process_Risk/d uses decision:Kunden-Risiko (derived) [d businessRuleTask]",
	} {
		if !slices.Contains(got.edges, want) {
			t.Errorf("missing edge %q in %v", want, got.edges)
		}
	}
	for _, e := range got.edges {
		if strings.Contains(e, "decision:risiko") {
			t.Errorf("an edge still names the identifier: %s", e)
		}
	}
}
