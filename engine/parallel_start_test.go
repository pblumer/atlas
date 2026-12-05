package engine_test

import (
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/wal"
)

// parallelStartXML is a process started through a Parallel event-based gateway (BPMN
// 2.0.2 clause 10.6.6, Figure 10.119): both messages have to arrive, in either order,
// the first one creating the instance. Each is followed by a user task, so a test can
// see which of the two has occurred in an instance
// (ADR-draft-parallel-start-gateway).
const parallelStartXML = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
                  xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" id="defs">
  <bpmn:message id="Msg_order" name="order">
    <bpmn:extensionElements><zeebe:subscription correlationKey="= orderId"/></bpmn:extensionElements>
  </bpmn:message>
  <bpmn:message id="Msg_payment" name="payment">
    <bpmn:extensionElements><zeebe:subscription correlationKey="= orderId"/></bpmn:extensionElements>
  </bpmn:message>
  <bpmn:process id="fulfil" isExecutable="true">
    <bpmn:eventBasedGateway id="gw" instantiate="true" eventGatewayType="Parallel"/>
    <bpmn:intermediateCatchEvent id="onOrder">
      <bpmn:messageEventDefinition messageRef="Msg_order"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:intermediateCatchEvent id="onPayment">
      <bpmn:messageEventDefinition messageRef="Msg_payment"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:userTask id="pick"/>
    <bpmn:userTask id="book"/>
    <bpmn:endEvent id="picked"/>
    <bpmn:endEvent id="booked"/>
    <bpmn:sequenceFlow id="g1" sourceRef="gw" targetRef="onOrder"/>
    <bpmn:sequenceFlow id="g2" sourceRef="gw" targetRef="onPayment"/>
    <bpmn:sequenceFlow id="f1" sourceRef="onOrder" targetRef="pick"/>
    <bpmn:sequenceFlow id="f2" sourceRef="onPayment" targetRef="book"/>
    <bpmn:sequenceFlow id="f3" sourceRef="pick" targetRef="picked"/>
    <bpmn:sequenceFlow id="f4" sourceRef="book" targetRef="booked"/>
  </bpmn:process>
</bpmn:definitions>`

// parallelStartJoinXML is the same start with nothing to do after it: the two events
// meet in a parallel gateway and the instance ends, so it lives exactly as long as it
// takes both messages to arrive.
const parallelStartJoinXML = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
                  xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" id="defs">
  <bpmn:message id="Msg_order" name="order">
    <bpmn:extensionElements><zeebe:subscription correlationKey="= orderId"/></bpmn:extensionElements>
  </bpmn:message>
  <bpmn:message id="Msg_payment" name="payment">
    <bpmn:extensionElements><zeebe:subscription correlationKey="= orderId"/></bpmn:extensionElements>
  </bpmn:message>
  <bpmn:process id="settle" isExecutable="true">
    <bpmn:eventBasedGateway id="gw" instantiate="true" eventGatewayType="Parallel"/>
    <bpmn:intermediateCatchEvent id="onOrder">
      <bpmn:messageEventDefinition messageRef="Msg_order"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:intermediateCatchEvent id="onPayment">
      <bpmn:messageEventDefinition messageRef="Msg_payment"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:parallelGateway id="both"/>
    <bpmn:endEvent id="done"/>
    <bpmn:sequenceFlow id="g1" sourceRef="gw" targetRef="onOrder"/>
    <bpmn:sequenceFlow id="g2" sourceRef="gw" targetRef="onPayment"/>
    <bpmn:sequenceFlow id="f1" sourceRef="onOrder" targetRef="both"/>
    <bpmn:sequenceFlow id="f2" sourceRef="onPayment" targetRef="both"/>
    <bpmn:sequenceFlow id="f3" sourceRef="both" targetRef="done"/>
  </bpmn:process>
</bpmn:definitions>`

// liveElementsOf is where an instance stands: the BPMN ids of its live element
// instances, sorted.
func liveElementsOf(t *testing.T, s *state.Store, cp *compiler.CompiledProcess, piKey uint64) []string {
	t.Helper()
	var out []string
	if err := s.ElementInstancesOfProcess(piKey, func(elKey uint64) error {
		ei, ok, err := s.GetElementInstance(elKey)
		if err != nil || !ok {
			return err
		}
		out = append(out, cp.ElementBpmnId(ei.ElementId))
		return nil
	}); err != nil {
		t.Fatalf("ElementInstancesOfProcess: %v", err)
	}
	sort.Strings(out)
	return out
}

func startParallel(t *testing.T, h *harness, xml string) (*engine.Processor, *compiler.CompiledProcess) {
	t.Helper()
	cp := parseXML(t, 50, xml)
	p := engine.New(1, h.log, h.store, &fixedClock{t: 1_000})
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.Deploy(cp)
	return p, cp
}

func settle(t *testing.T, p *engine.Processor, step string) {
	t.Helper()
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (%s): %v", step, err)
	}
}

// TestParallelStartFirstMessageCreatesAndTheOtherJoins: the first message of a
// conversation creates the instance and passes its event; the instance waits at the
// other event, and the other message of the same conversation is delivered there
// instead of creating a second instance. Another conversation has its own instance,
// and either message may be the first.
func TestParallelStartFirstMessageCreatesAndTheOtherJoins(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp := startParallel(t, h, parallelStartXML)

	// Deploying starts nothing and waits nowhere: no instance exists.
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("after deploy: process=%d element=%d, want 0 and 0", pi, ei)
	}

	p.PublishMessage("order", "7", numVar("orderId", "7"), numVar("items", "3"))
	settle(t, p, "order 7")
	insts := activeInstancesOf(t, h.store, cp.Key)
	if len(insts) != 1 {
		t.Fatalf("after order 7: instances = %d, want 1", len(insts))
	}
	first := insts[0]
	if pi, _, _ := h.store.ProcessInstance(first); pi == nil || pi.CorrelationKey != "7" {
		t.Errorf("instance = %+v, want the conversation's key 7", pi)
	}
	if got, want := stepNames(t, h.store, cp, first), []string{"onOrder", "onPayment", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("steps after order 7 = %v, want %v", got, want)
	}
	if got, want := liveElementsOf(t, h.store, cp, first), []string{"onPayment", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after order 7 = %v, want %v: the order passed, the payment is waited for", got, want)
	}

	// The other message of the conversation is part of the instance that is active.
	p.PublishMessage("payment", "7", numVar("orderId", "7"), numVar("amount", "120"))
	settle(t, p, "payment 7")
	if got := activeInstancesOf(t, h.store, cp.Key); !reflect.DeepEqual(got, insts) {
		t.Fatalf("after payment 7: instances = %v, want the one instance %v", got, insts)
	}
	if got, want := liveElementsOf(t, h.store, cp, first), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after payment 7 = %v, want %v", got, want)
	}
	if got := readVar(t, h.store, first, "amount"); got == nil || got.Text != "120" {
		t.Errorf("amount = %+v, want 120 (the second message's payload)", got)
	}
	if got := readVar(t, h.store, first, "items"); got == nil || got.Text != "3" {
		t.Errorf("items = %+v, want 3 (the first message's payload)", got)
	}

	// Either message again, while the conversation is live, creates nothing and reaches
	// nobody: both events have occurred.
	p.PublishMessage("order", "7", numVar("orderId", "7"))
	p.PublishMessage("payment", "7", numVar("orderId", "7"))
	settle(t, p, "repeats for 7")
	if pi, ei := counts(t, h.store); pi != 1 || ei != 2 {
		t.Errorf("after the repeats: process=%d element=%d, want 1 and 2", pi, ei)
	}

	// Another conversation, opened by the other message.
	p.PublishMessage("payment", "8", numVar("orderId", "8"))
	settle(t, p, "payment 8")
	insts = activeInstancesOf(t, h.store, cp.Key)
	if len(insts) != 2 {
		t.Fatalf("after payment 8: instances = %d, want 2", len(insts))
	}
	second := insts[1]
	if got, want := liveElementsOf(t, h.store, cp, second), []string{"book", "onOrder"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after payment 8 = %v, want %v", got, want)
	}
	p.PublishMessage("order", "8", numVar("orderId", "8"))
	settle(t, p, "order 8")
	if got, want := liveElementsOf(t, h.store, cp, second), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after order 8 = %v, want %v", got, want)
	}
	if got, want := liveElementsOf(t, h.store, cp, first), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("the first conversation moved to %v, want it untouched at %v", got, want)
	}

	// No token ever stood on the gateway.
	var gw int32 = -1
	for i := int32(0); cp.ElementBpmnId(i) != ""; i++ {
		if cp.ElementBpmnId(i) == "gw" {
			gw = i
		}
	}
	if v := elementVisits(t, h.store, cp.Key); v[gw] != 0 {
		t.Errorf("gateway visits = %d, want 0", v[gw])
	}
}

// TestParallelStartMessagesInOneBatch: the second message of a conversation may be the
// very next command. The instance and its wait are written in the batch of the first,
// so the second finds them; were they written by follow-up commands, it would find the
// conversation taken and nobody waiting, and be lost.
func TestParallelStartMessagesInOneBatch(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp := startParallel(t, h, parallelStartXML)

	p.PublishMessage("payment", "7", numVar("orderId", "7"))
	p.PublishMessage("order", "7", numVar("orderId", "7"))
	settle(t, p, "both")
	insts := activeInstancesOf(t, h.store, cp.Key)
	if len(insts) != 1 {
		t.Fatalf("instances = %d, want 1", len(insts))
	}
	if got, want := liveElementsOf(t, h.store, cp, insts[0]), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live = %v, want %v: both messages arrived", got, want)
	}
}

// TestParallelStartFindsTheInstanceByThePayloadKey: a publish to a message start names
// no correlation key — the start reads it from the payload. The second message of the
// conversation is found the same way.
func TestParallelStartFindsTheInstanceByThePayloadKey(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp := startParallel(t, h, parallelStartXML)

	p.PublishMessage("order", "", numVar("orderId", "7"))
	settle(t, p, "order")
	p.PublishMessage("payment", "", numVar("orderId", "7"))
	settle(t, p, "payment")
	insts := activeInstancesOf(t, h.store, cp.Key)
	if len(insts) != 1 {
		t.Fatalf("instances = %d, want 1", len(insts))
	}
	if got, want := liveElementsOf(t, h.store, cp, insts[0]), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live = %v, want %v", got, want)
	}
	// A payment for an order nobody opened opens it; it is not delivered into 7.
	p.PublishMessage("payment", "", numVar("orderId", "9"))
	settle(t, p, "payment 9")
	if got := len(activeInstancesOf(t, h.store, cp.Key)); got != 2 {
		t.Errorf("instances = %d, want 2", got)
	}
}

// TestParallelStartWithoutAKeyStartsNothing: the key is what tells one conversation
// from another. A message whose payload gives it no value belongs to none that could be
// found again, so it starts nothing — by publish or by a directed trigger, which says
// why.
func TestParallelStartWithoutAKeyStartsNothing(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp := startParallel(t, h, parallelStartXML)

	p.PublishMessage("order", "7", numVar("items", "3"))
	settle(t, p, "order without orderId")
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("process=%d element=%d, want nothing started", pi, ei)
	}
	var res engine.TriggerResult
	p.TriggerStart(cp.Key, "order", "", "", &res, numVar("items", "3"))
	settle(t, p, "trigger without orderId")
	if res.Outcome != engine.TriggerNoCorrelationKey {
		t.Errorf("trigger outcome = %v, want TriggerNoCorrelationKey", res.Outcome)
	}
	// With the key, the directed trigger opens the conversation like a publish, and a
	// second one for the same key is told it is taken.
	p.TriggerStart(cp.Key, "order", "", "", &res, numVar("orderId", "7"))
	settle(t, p, "trigger 7")
	if res.Outcome != engine.TriggerCreated {
		t.Fatalf("trigger outcome = %v, want TriggerCreated", res.Outcome)
	}
	if got, want := liveElementsOf(t, h.store, cp, res.InstanceKey), []string{"onPayment", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after the trigger = %v, want %v", got, want)
	}
	p.TriggerStart(cp.Key, "order", "", "", &res, numVar("orderId", "7"))
	settle(t, p, "trigger 7 again")
	if res.Outcome != engine.TriggerSingletonTaken {
		t.Errorf("second trigger outcome = %v, want TriggerSingletonTaken", res.Outcome)
	}
}

// TestParallelStartConversationEndsAndMayBeginAgain: once both messages have arrived
// and the instance has ended, its key is free and the next message for it opens a new
// conversation. The two events' tokens meet in a parallel gateway like any two tokens.
func TestParallelStartConversationEndsAndMayBeginAgain(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp := startParallel(t, h, parallelStartJoinXML)

	p.PublishMessage("order", "7", numVar("orderId", "7"))
	settle(t, p, "order")
	if got := len(activeInstancesOf(t, h.store, cp.Key)); got != 1 {
		t.Fatalf("after the order: instances = %d, want 1 waiting for the payment", got)
	}
	p.PublishMessage("payment", "7", numVar("orderId", "7"))
	settle(t, p, "payment")
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("after both: process=%d element=%d, want the instance ended", pi, ei)
	}
	p.PublishMessage("payment", "7", numVar("orderId", "7"))
	settle(t, p, "payment again")
	if got := len(activeInstancesOf(t, h.store, cp.Key)); got != 1 {
		t.Errorf("after a payment for the ended conversation: instances = %d, want 1 new one", got)
	}
}

// TestParallelStartInstanceRecovers: an instance waiting for the rest of its
// conversation is rebuilt from the log into an empty store, wait included, and the
// message it waits for is delivered into it afterwards rather than opening a second
// conversation (invariant I4).
func TestParallelStartInstanceRecovers(t *testing.T) {
	dir := t.TempDir()
	cp := parseXML(t, 50, parallelStartXML)
	clk := &fixedClock{t: 1_000}

	h1 := openHarness(t, dir)
	p1 := engine.New(1, h1.log, h1.store, clk)
	if err := p1.Recover(); err != nil {
		t.Fatalf("Recover 1: %v", err)
	}
	p1.Deploy(cp)
	p1.PublishMessage("order", "7", numVar("orderId", "7"))
	settle(t, p1, "order")
	created := singleActiveInstance(t, h1.store)
	before := stepNames(t, h1.store, cp, created)
	h1.close(t)

	log2, err := wal.Open(wal.Options{Dir: filepath.Join(dir, "wal")})
	if err != nil {
		t.Fatalf("wal.Open 2: %v", err)
	}
	store2, err := state.Open(filepath.Join(dir, "state2"))
	if err != nil {
		t.Fatalf("state.Open 2: %v", err)
	}
	defer func() { _ = store2.Close(); _ = log2.Close() }()
	p2 := engine.New(1, log2, store2, clk)
	p2.Deploy(cp)
	if err := p2.Recover(); err != nil {
		t.Fatalf("Recover 2 (replay): %v", err)
	}
	if pi, ei := counts(t, store2); pi != 1 || ei != 2 {
		t.Fatalf("after replay: process=%d element=%d, want 1 and 2", pi, ei)
	}
	if got := stepNames(t, store2, cp, created); !reflect.DeepEqual(got, before) {
		t.Errorf("steps after replay = %v, want %v", got, before)
	}
	if got, want := liveElementsOf(t, store2, cp, created), []string{"onPayment", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after replay = %v, want %v", got, want)
	}
	p2.PublishMessage("payment", "7", numVar("orderId", "7"))
	settle(t, p2, "payment after replay")
	if got := activeInstancesOf(t, store2, cp.Key); len(got) != 1 || got[0] != created {
		t.Fatalf("instances after the payment = %v, want the one instance %d", got, created)
	}
	if got, want := liveElementsOf(t, store2, cp, created), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after the payment = %v, want %v", got, want)
	}
	// The wait's element instance is a message catch event's: that is what it does here.
	var kinds []compiler.BpmnType
	_ = store2.ElementInstancesOfProcess(created, func(elKey uint64) error {
		ei, ok, err := store2.GetElementInstance(elKey)
		if err == nil && ok {
			kinds = append(kinds, compiler.BpmnType(ei.BpmnElementType))
		}
		return err
	})
	for _, k := range kinds {
		if k != compiler.TypeUserTask {
			t.Errorf("live element kinds = %v, want the two user tasks", kinds)
		}
	}
}

// TestParallelStartWaitSurvivesAFork: an instance forked onto another version while it
// waits for the rest of its conversation goes on waiting there. The event it resumes at
// is compiled as a start event, and resuming at it must not make it one that occurred:
// it is seeded as the wait it was, under the conversation's key, which the fork
// carries.
func TestParallelStartWaitSurvivesAFork(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	v1 := parseXML(t, 50, parallelStartXML)
	v2 := parseXML(t, 51, parallelStartXML)
	p := engine.New(1, h.log, h.store, &fixedClock{t: 1_000})
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.Deploy(v1)
	p.PublishMessage("order", "7", numVar("orderId", "7"))
	settle(t, p, "order")
	old := singleActiveInstance(t, h.store)
	p.Deploy(v2)

	var resume []int32
	for i := int32(0); v2.ElementBpmnId(i) != ""; i++ {
		if id := v2.ElementBpmnId(i); id == "onPayment" || id == "pick" {
			resume = append(resume, i)
		}
	}
	if problems := engine.ValidateFork(v1, v2, 0, resume); len(problems) > 0 {
		t.Fatalf("ValidateFork: %+v", problems)
	}
	p.ForkInstance(old, v2.Key, resume, "admin", "v2")
	settle(t, p, "fork")
	forked := singleActiveInstance(t, h.store)
	if forked == old {
		t.Fatalf("the instance was not forked")
	}
	if got, want := liveElementsOf(t, h.store, v2, forked), []string{"onPayment", "pick"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("live after the fork = %v, want %v: the payment is still waited for", got, want)
	}
	p.PublishMessage("payment", "7", numVar("orderId", "7"))
	settle(t, p, "payment")
	if got := singleActiveInstance(t, h.store); got != forked {
		t.Fatalf("the payment opened instance %d, want it delivered into %d", got, forked)
	}
	if got, want := liveElementsOf(t, h.store, v2, forked), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after the payment = %v, want %v", got, want)
	}
}

// TestParallelStartWaitSurvivesAMigration: an instance migrated to another version
// while it waits for the rest of its conversation is still the instance the other
// message finds, by the key in its payload as by the one a publisher names. And a
// mapping that would move the wait onto the other message's event is refused: the
// armed subscription is for the message it was opened for.
func TestParallelStartWaitSurvivesAMigration(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	v1 := parseXML(t, 50, parallelStartXML)
	v2 := parseXML(t, 51, parallelStartXML)
	p := engine.New(1, h.log, h.store, &fixedClock{t: 1_000})
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.Deploy(v1)
	p.PublishMessage("order", "", numVar("orderId", "7"))
	settle(t, p, "order")
	piKey := singleActiveInstance(t, h.store)
	p.Deploy(v2)

	identity := map[int32]int32{}
	ids := map[string]int32{}
	for i := int32(0); v1.ElementBpmnId(i) != ""; i++ {
		identity[i] = i
		ids[v1.ElementBpmnId(i)] = i
	}
	var live []engine.MigrationElement
	if err := h.store.ElementInstancesOfProcess(piKey, func(elKey uint64) error {
		ei, ok, err := h.store.GetElementInstance(elKey)
		if err == nil && ok {
			live = append(live, engine.MigrationElementOf(elKey, ei))
		}
		return err
	}); err != nil {
		t.Fatalf("ElementInstancesOfProcess: %v", err)
	}
	swapped := map[int32]int32{}
	for k, v := range identity {
		swapped[k] = v
	}
	swapped[ids["onPayment"]] = ids["onOrder"]
	if problems := engine.ValidateMigration(v1, v2, live, swapped); len(problems) == 0 {
		t.Errorf("a mapping that moves the wait for the payment onto the order's event was accepted")
	}
	if problems := engine.ValidateMigration(v1, v2, live, identity); len(problems) > 0 {
		t.Fatalf("ValidateMigration: %+v", problems)
	}
	p.MigrateInstance(model.NewProcessMigration(piKey, v1.Key, v2.Key, identity), "admin", "v2")
	settle(t, p, "migrate")
	if pi, _, _ := h.store.ProcessInstance(piKey); pi == nil || pi.ProcessDefKey != v2.Key {
		t.Fatalf("instance = %+v, want it bound to v2", pi)
	}

	p.PublishMessage("payment", "", numVar("orderId", "7"))
	settle(t, p, "payment")
	if got := singleActiveInstance(t, h.store); got != piKey {
		t.Fatalf("the payment opened instance %d, want it delivered into %d", got, piKey)
	}
	if got, want := liveElementsOf(t, h.store, v2, piKey), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after the payment = %v, want %v", got, want)
	}
}

// TestParallelStartConversationOutlivesARedeployment: a conversation that began in one
// version of the process goes on in it after the next version is deployed. The message
// it waits for is delivered into it, by the key in the payload and by the key the
// publisher names, and opens no conversation in the new version. A message whose event
// has already occurred in it opens none either.
func TestParallelStartConversationOutlivesARedeployment(t *testing.T) {
	for _, tc := range []struct{ name, publishedKey string }{
		{"key in the payload only", ""},
		{"key named by the publisher", "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := openHarness(t, t.TempDir())
			defer h.close(t)
			v1 := parseXML(t, 50, parallelStartXML)
			v2 := parseXML(t, 51, parallelStartXML)
			p := engine.New(1, h.log, h.store, &fixedClock{t: 1_000})
			if err := p.Recover(); err != nil {
				t.Fatalf("Recover: %v", err)
			}
			p.Deploy(v1)
			p.PublishMessage("order", tc.publishedKey, numVar("orderId", "7"))
			settle(t, p, "order")
			piKey := singleActiveInstance(t, h.store)
			p.Deploy(v2)

			// The order has occurred in this conversation: a second one starts nothing.
			p.PublishMessage("order", tc.publishedKey, numVar("orderId", "7"))
			settle(t, p, "second order")
			if got := singleActiveInstance(t, h.store); got != piKey {
				t.Fatalf("a second order opened instance %d beside %d", got, piKey)
			}

			p.PublishMessage("payment", tc.publishedKey, numVar("orderId", "7"))
			settle(t, p, "payment")
			if got := singleActiveInstance(t, h.store); got != piKey {
				t.Fatalf("the payment opened instance %d, want it delivered into %d", got, piKey)
			}
			if pi, _, _ := h.store.ProcessInstance(piKey); pi == nil || pi.ProcessDefKey != v1.Key {
				t.Fatalf("instance = %+v, want it still of v1", pi)
			}
			if got, want := liveElementsOf(t, h.store, v1, piKey), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
				t.Errorf("live after the payment = %v, want %v", got, want)
			}

			// Another key is another conversation, and it begins in the new version.
			p.PublishMessage("payment", "", numVar("orderId", "8"))
			settle(t, p, "payment of another order")
			var defs []uint64
			if err := h.store.ActiveProcessInstances(func(k uint64, pi *model.ProcessInstanceValue) error {
				if k != piKey {
					defs = append(defs, pi.ProcessDefKey)
				}
				return nil
			}); err != nil {
				t.Fatalf("ActiveProcessInstances: %v", err)
			}
			if !reflect.DeepEqual(defs, []uint64{v2.Key}) {
				t.Errorf("instances beside the first are of %v, want one of v2 (%d)", defs, v2.Key)
			}
		})
	}
}

// TestParallelStartDeliversWhileDeactivated: deactivating a definition stops it from
// starting (ADR-0119). A message a live conversation waits for is a delivery, and
// arrives.
func TestParallelStartDeliversWhileDeactivated(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp := startParallel(t, h, parallelStartXML)
	p.PublishMessage("order", "", numVar("orderId", "7"))
	settle(t, p, "order")
	piKey := singleActiveInstance(t, h.store)
	p.SetProcessActive(cp.Key, false)
	settle(t, p, "deactivate")

	p.PublishMessage("payment", "", numVar("orderId", "7"))
	settle(t, p, "payment")
	if got, want := liveElementsOf(t, h.store, cp, piKey), []string{"book", "pick"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live after the payment = %v, want %v", got, want)
	}
	p.PublishMessage("order", "", numVar("orderId", "8"))
	settle(t, p, "order of another conversation")
	if got := singleActiveInstance(t, h.store); got != piKey {
		t.Errorf("a deactivated definition started instance %d", got)
	}
}
