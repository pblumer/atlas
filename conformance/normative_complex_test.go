package conformance

import (
	"bytes"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/wal"
)

// Complex-gateway oracles for registry row FLOW-10 and the workflow control patterns it
// realises (ADR-0551 part 2). OMG BPMN 2.0.2 Table 13.5: the gateway waits for start until
// its activation condition holds over the tokens on its incoming flows, consumes one token
// from each flow that has one and routes with waitingForStart = true; it then waits for
// reset until no token can still reach an incoming flow it received nothing on, consumes
// one token from each flow that has one and gave none, and routes with
// waitingForStart = false.

// con2ComplexModel builds start → parallel split → the waiting service tasks in branches →
// complex gateway "cg" with the given activation. Branch names listed in merged meet in an
// exclusive merge whose single flow "m" enters cg, so two tokens arrive on one flow; the
// other branches enter cg on a flow named after the branch ("in_<id>"). cg's flow "toAfter"
// to script "after" holds while waiting for start; withReset adds flow "toReset" to end
// event "resetEnd" guarded by not(waitingForStart). out replaces toAfter's condition.
func con2ComplexModel(activation string, branches, merged []string, out string, withReset bool) []byte {
	S, F, W := con2Script, con2Flow, con2Wait
	if out == "" {
		out = "waitingForStart"
	}
	body := `<startEvent id="s"/><parallelGateway id="split"/>` +
		`<complexGateway id="cg"><activationCondition>= ` + activation + `</activationCondition></complexGateway>` +
		S("after") + `<endEvent id="end"/>` + F("f0", "s", "split")
	for _, b := range branches {
		body += W(b) + F("to_"+b, "split", b) + F("in_"+b, b, "cg")
	}
	for _, group := range merged {
		body += W(group+"1") + W(group+"2") + `<exclusiveGateway id="merge_` + group + `"/>` +
			F("to_"+group+"1", "split", group+"1") + F("to_"+group+"2", "split", group+"2") +
			F("j_"+group+"1", group+"1", "merge_"+group) + F("j_"+group+"2", group+"2", "merge_"+group) +
			F(group, "merge_"+group, "cg")
	}
	body += `<sequenceFlow id="toAfter" sourceRef="cg" targetRef="after"><conditionExpression>= ` + out +
		`</conditionExpression></sequenceFlow>` + F("f9", "after", "end")
	if withReset {
		body += `<endEvent id="resetEnd"/><sequenceFlow id="toReset" sourceRef="cg" targetRef="resetEnd">` +
			`<conditionExpression>= not(waitingForStart)</conditionExpression></sequenceFlow>`
	}
	return con2Defs("", body)
}

// con2Order returns the positions of id on the token path, in order.
func con2Order(path []string, id string) []int {
	var at []int
	for i, p := range path {
		if p == id {
			at = append(at, i)
		}
	}
	return at
}

// TestCON2ComplexGatewayStructuredDiscriminator (WCP-9): the first of three branches
// activates the gateway; the other two complete its reset, which routes once.
func TestCON2ComplexGatewayStructuredDiscriminator(t *testing.T) {
	xml := con2ComplexModel("activatedFlows >= 1", []string{"a", "b", "c"}, nil, "", true)
	got := con2Run(t, xml, Complete("a"), Complete("b"), Complete("c"))
	if got.State != model.PICompleted {
		t.Fatalf("state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-10 WCP-9", got, map[string]int{"cg": 3, "after": 1, "end": 1, "resetEnd": 1})
	if after, reset := con2Order(got.Path, "after"), con2Order(got.Path, "resetEnd"); after[0] > reset[0] {
		t.Fatalf("the reset routed before the activation; path=%v", got.Path)
	}
}

// TestCON2ComplexGatewayStructuredPartialJoin (WCP-30): two of three branches activate
// the gateway; the third completes the reset.
func TestCON2ComplexGatewayStructuredPartialJoin(t *testing.T) {
	xml := con2ComplexModel("activatedFlows >= 2", []string{"a", "b", "c"}, nil, "", true)
	one := con2Run(t, xml, Complete("a"))
	con2Expect(t, "FLOW-10 WCP-30 one of three", one, map[string]int{"after": 0, "resetEnd": 0})
	got := con2Run(t, xml, Complete("a"), Complete("b"), Complete("c"))
	if got.State != model.PICompleted {
		t.Fatalf("state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-10 WCP-30", got, map[string]int{"cg": 3, "after": 1, "end": 1, "resetEnd": 1})
}

// TestCON2ComplexGatewayBlockingDiscriminator (WCP-28): a second token on the flow the
// gateway already consumed from is held while it waits for reset; once b resets it, the
// held token activates it again.
func TestCON2ComplexGatewayBlockingDiscriminator(t *testing.T) {
	xml := con2ComplexModel("activatedFlows >= 1", []string{"b"}, []string{"a"}, "", true)
	held := con2Run(t, xml, Complete("a1"), Complete("a2"))
	con2Expect(t, "FLOW-10 WCP-28 held", held, map[string]int{"after": 1, "resetEnd": 0})
	got := con2Run(t, xml, Complete("a1"), Complete("a2"), Complete("b"))
	if got.State != model.PICompleted {
		t.Fatalf("state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-10 WCP-28", got, map[string]int{"after": 2, "resetEnd": 2, "end": 2})
	after, reset := con2Order(got.Path, "after"), con2Order(got.Path, "resetEnd")
	if !(after[0] < reset[0] && reset[0] < after[1]) {
		t.Fatalf("the held token activated before the reset; path=%v", got.Path)
	}
}

// TestCON2ComplexGatewayBlockingPartialJoin (WCP-31): two of three flows activate; the
// second tokens on both are held until the third flow resets the gateway, and then
// activate it again.
func TestCON2ComplexGatewayBlockingPartialJoin(t *testing.T) {
	xml := con2ComplexModel("activatedFlows >= 2", []string{"c"}, []string{"a", "b"}, "", true)
	held := con2Run(t, xml, Complete("a1"), Complete("b1"), Complete("a2"), Complete("b2"))
	con2Expect(t, "FLOW-10 WCP-31 held", held, map[string]int{"after": 1, "resetEnd": 0})
	got := con2Run(t, xml, Complete("a1"), Complete("b1"), Complete("a2"), Complete("b2"), Complete("c"))
	if got.State != model.PICompleted {
		t.Fatalf("state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-10 WCP-31", got, map[string]int{"after": 2, "resetEnd": 2, "end": 2})
}

// TestCON2ComplexGatewayResetWithoutAToken: no outgoing flow holds on reset, so the reset
// produces no token and raises no incident (Table 13.5); the instance completes.
func TestCON2ComplexGatewayResetWithoutAToken(t *testing.T) {
	xml := con2ComplexModel("activatedFlows >= 1", []string{"a", "b"}, nil, "", false)
	steps := []Step{Complete("a"), Complete("b")}
	got := con2Run(t, xml, steps...)
	if got.State != model.PICompleted {
		t.Fatalf("state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-10 reset without token", got, map[string]int{"cg": 2, "after": 1, "end": 1})
	con2Inspect(t, xml, steps, func(store *state.Store, _ *compiler.CompiledProcess) {
		n := 0
		if err := store.Incidents(func(uint64, *model.IncidentValue) error { n++; return nil }); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%d incidents, want 0", n)
		}
	})
}

// TestCON2ComplexGatewayActivationThatCannotRoute: the activation holds but no outgoing
// flow does and there is no default; the gateway parks on an incident (ADR-0273).
func TestCON2ComplexGatewayActivationThatCannotRoute(t *testing.T) {
	xml := con2ComplexModel("activatedFlows >= 1", []string{"a", "b"}, nil, "false", false)
	steps := []Step{Complete("a")}
	got := con2Run(t, xml, steps...)
	if got.State != model.PIActive {
		t.Fatalf("state %v, want active (parked on the routing incident)", got.State)
	}
	con2Expect(t, "FLOW-10 no route", got, map[string]int{"after": 0})
	con2Inspect(t, xml, steps, func(store *state.Store, cp *compiler.CompiledProcess) {
		var on []string
		if err := store.Incidents(func(_ uint64, incident *model.IncidentValue) error {
			on = append(on, cp.ElementBpmnId(incident.ElementId))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(on) != 1 || on[0] != "cg" {
			t.Fatalf("incidents on %v, want exactly one on cg", on)
		}
	})
}

// TestCON2ComplexGatewayWithoutActivationConditionIsRefused: a complex gateway without an
// activation condition has no defined behaviour in atlas, so it is refused at deploy,
// anchored on the gateway, rather than run as another gateway kind (ADR-0551).
func TestCON2ComplexGatewayWithoutActivationConditionIsRefused(t *testing.T) {
	xml := con2Defs("", `<startEvent id="s"/><complexGateway id="cg"/><endEvent id="end"/>`+
		con2Flow("f1", "s", "cg")+con2Flow("f2", "cg", "end"))
	if _, err := compiler.Parse(defKey, 1, bytes.NewReader(xml)); err == nil {
		t.Fatal("a complex gateway without an activation condition was accepted")
	}
	if !con2HasProblem(con2Problems(t, xml), compiler.RuleComplexActivation, "cg", compiler.SeverityError) {
		t.Fatalf("problems lack %s on cg", compiler.RuleComplexActivation)
	}
}

// TestCON3ComplexGatewayRecoversWaitingForReset restarts while the gateway waits for
// reset: a activated it, b is still at its task. The recovered store must hold the same
// durable state, reset markers included, and completing b on the recovered engine must
// reset the gateway exactly once.
func TestCON3ComplexGatewayRecoversWaitingForReset(t *testing.T) {
	xml := con2ComplexModel("activatedFlows >= 1", []string{"a", "b"}, nil, "", true)
	defs, err := compiler.ParseAll(defKey, 1, bytes.NewReader(xml))
	if err != nil {
		t.Fatal(err)
	}
	root, err := pickRoot(defs, "")
	if err != nil {
		t.Fatal(err)
	}
	liveDir := filepath.Join(t.TempDir(), "live")
	log, store, err := openStores(liveDir)
	if err != nil {
		t.Fatal(err)
	}
	clock := &driverClock{}
	p := engine.New(1, log, store, clock)
	deployAll(p, defs, root)
	if err := p.Recover(); err != nil {
		t.Fatal(err)
	}
	d := &driver{p: p, store: store, cp: root, clock: clock, deployables: defs}
	if err := d.begin(Start{}); err != nil {
		t.Fatal(err)
	}
	if err := d.apply(Complete("a")); err != nil {
		t.Fatal(err)
	}
	waiting, err := con3CaptureWait(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting.jobs) != 1 {
		t.Fatalf("checkpoint: want b's job pending, got %+v", waiting)
	}
	closeStores(log, store)

	replayLog, err := wal.Open(wal.Options{Dir: filepath.Join(liveDir, "wal")})
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := state.Open(filepath.Join(t.TempDir(), "replayed"))
	if err != nil {
		_ = replayLog.Close()
		t.Fatal(err)
	}
	defer closeStores(replayLog, recovered)
	restartClock := &driverClock{t: clock.t}
	restarted := engine.New(1, replayLog, recovered, restartClock)
	deployAll(restarted, defs, root)
	if err := restarted.Recover(); err != nil {
		t.Fatal(err)
	}
	after, err := con3CaptureWait(recovered)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, waiting) {
		t.Fatalf("replay diverged\nlive=%+v\nreplay=%+v", waiting, after)
	}
	continued := &driver{p: restarted, store: recovered, cp: root, clock: restartClock, deployables: defs}
	if err := continued.apply(Complete("b")); err != nil {
		t.Fatal(err)
	}
	got, err := capture(recovered, root)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.PICompleted {
		t.Fatalf("after restart: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-10 restart", got, map[string]int{"after": 1, "resetEnd": 1, "end": 1})
}
