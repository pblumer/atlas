package engine_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/wal"
)

// startGatewayXML is a process started through an event-based gateway (BPMN 2.0.2
// clause 10.6.6, Figure 10.98): the gateway has no incoming flow and is marked
// instantiate="true". Whichever of the three events occurs creates an instance, which
// then waits at the user task so the test can look at it
// (ADR-draft-instantiating-event-gateway).
const startGatewayXML = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" id="defs">
  <bpmn:message id="Msg_mail" name="mail"/>
  <bpmn:signal id="Sig_alarm" name="alarm"/>
  <bpmn:process id="intake" isExecutable="true">
    <bpmn:eventBasedGateway id="gw" instantiate="true"/>
    <bpmn:intermediateCatchEvent id="byMail">
      <bpmn:messageEventDefinition messageRef="Msg_mail"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:intermediateCatchEvent id="byAlarm">
      <bpmn:signalEventDefinition signalRef="Sig_alarm"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:intermediateCatchEvent id="byClock">
      <bpmn:timerEventDefinition><bpmn:timeDuration>PT1H</bpmn:timeDuration></bpmn:timerEventDefinition>
    </bpmn:intermediateCatchEvent>
    <bpmn:userTask id="handle"/>
    <bpmn:endEvent id="done"/>
    <bpmn:sequenceFlow id="g1" sourceRef="gw" targetRef="byMail"/>
    <bpmn:sequenceFlow id="g2" sourceRef="gw" targetRef="byAlarm"/>
    <bpmn:sequenceFlow id="g3" sourceRef="gw" targetRef="byClock"/>
    <bpmn:sequenceFlow id="f1" sourceRef="byMail" targetRef="handle"/>
    <bpmn:sequenceFlow id="f2" sourceRef="byAlarm" targetRef="handle"/>
    <bpmn:sequenceFlow id="f3" sourceRef="byClock" targetRef="handle"/>
    <bpmn:sequenceFlow id="f4" sourceRef="handle" targetRef="done"/>
  </bpmn:process>
</bpmn:definitions>`

// alarmThrowerXML broadcasts the signal the gateway listens for and ends.
const alarmThrowerXML = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" id="defs">
  <bpmn:signal id="Sig_alarm" name="alarm"/>
  <bpmn:process id="raise" isExecutable="true">
    <bpmn:startEvent id="s"/>
    <bpmn:endEvent id="e"><bpmn:signalEventDefinition signalRef="Sig_alarm"/></bpmn:endEvent>
    <bpmn:sequenceFlow id="f" sourceRef="s" targetRef="e"/>
  </bpmn:process>
</bpmn:definitions>`

// stepNames is an instance's element-step timeline as BPMN ids, oldest first.
func stepNames(t *testing.T, s *state.Store, cp *compiler.CompiledProcess, piKey uint64) []string {
	t.Helper()
	var out []string
	for _, id := range elementSteps(t, s, piKey) {
		out = append(out, cp.ElementBpmnId(id))
	}
	return out
}

// activeInstancesOf returns the keys of a definition's active instances, oldest first.
func activeInstancesOf(t *testing.T, s *state.Store, defKey uint64) []uint64 {
	t.Helper()
	var keys []uint64
	if err := s.ActiveProcessInstances(func(k uint64, v *model.ProcessInstanceValue) error {
		if v.ProcessDefKey == defKey {
			keys = append(keys, k)
		}
		return nil
	}); err != nil {
		t.Fatalf("ActiveProcessInstances: %v", err)
	}
	return keys
}

// TestStartGatewayEachEventCreatesAnInstanceAtThatEvent: the event that occurs creates
// the instance, the token starts at that event, and nothing in the instance waits for
// the other two — one element instance, the user task. Each further occurrence creates
// a further instance; the gateway's choice is made anew for each.
func TestStartGatewayEachEventCreatesAnInstanceAtThatEvent(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	cp := parseXML(t, 40, startGatewayXML)
	thrower := parseXML(t, 41, alarmThrowerXML)
	clk := &fixedClock{t: 1_000}

	p := engine.New(1, h.log, h.store, clk)
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	armDeployed(t, p, cp)
	p.Deploy(thrower)

	// Deploying starts nothing: the gateway waits for the definition, not in an instance.
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("after deploy: process=%d element=%d, want 0 and 0", pi, ei)
	}
	if got := countStartTimers(t, h.store); got != 1 {
		t.Fatalf("armed start timers = %d, want 1 (the timer behind the gateway)", got)
	}

	// The message.
	p.PublishMessage("mail", "", numVar("ticket", "7"))
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (mail): %v", err)
	}
	insts := activeInstancesOf(t, h.store, cp.Key)
	if len(insts) != 1 {
		t.Fatalf("after mail: instances = %d, want 1", len(insts))
	}
	if got, want := stepNames(t, h.store, cp, insts[0]), []string{"byMail", "handle"}; !reflect.DeepEqual(got, want) {
		t.Errorf("steps after mail = %v, want %v", got, want)
	}
	if got := readVar(t, h.store, insts[0], "ticket"); got == nil || got.Text != "7" {
		t.Errorf("ticket = %+v, want 7 (the message's payload)", got)
	}
	if _, ei := counts(t, h.store); ei != 1 {
		t.Errorf("element instances = %d, want 1: nothing waits for the other events", ei)
	}

	// The signal, broadcast by another process.
	p.CreateInstance(thrower.Key)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (alarm): %v", err)
	}
	insts = activeInstancesOf(t, h.store, cp.Key)
	if len(insts) != 2 {
		t.Fatalf("after alarm: instances = %d, want 2", len(insts))
	}
	if got, want := stepNames(t, h.store, cp, insts[1]), []string{"byAlarm", "handle"}; !reflect.DeepEqual(got, want) {
		t.Errorf("steps after alarm = %v, want %v", got, want)
	}

	// The timer.
	clk.t += int64(3600e9) + 1
	if err := p.TickTimers(); err != nil {
		t.Fatalf("TickTimers: %v", err)
	}
	insts = activeInstancesOf(t, h.store, cp.Key)
	if len(insts) != 3 {
		t.Fatalf("after the timer: instances = %d, want 3", len(insts))
	}
	if got, want := stepNames(t, h.store, cp, insts[2]), []string{"byClock", "handle"}; !reflect.DeepEqual(got, want) {
		t.Errorf("steps after the timer = %v, want %v", got, want)
	}

	// A second message is a second decision: another instance, not a delivery into the first.
	p.PublishMessage("mail", "")
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle (second mail): %v", err)
	}
	if got := len(activeInstancesOf(t, h.store, cp.Key)); got != 4 {
		t.Fatalf("after the second mail: instances = %d, want 4", got)
	}
	if pi, ei := counts(t, h.store); pi != 4 || ei != 4 {
		t.Errorf("process=%d element=%d, want 4 and 4 (each instance at its user task)", pi, ei)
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

// TestStartGatewayInstanceRecovers: an instance the gateway's event created is rebuilt
// from the log into an empty store, and the redeployed definition starts on the next
// event as before (invariant I4).
func TestStartGatewayInstanceRecovers(t *testing.T) {
	dir := t.TempDir()
	cp := parseXML(t, 40, startGatewayXML)
	clk := &fixedClock{t: 1_000}

	h1 := openHarness(t, dir)
	p1 := engine.New(1, h1.log, h1.store, clk)
	if err := p1.Recover(); err != nil {
		t.Fatalf("Recover 1: %v", err)
	}
	armDeployed(t, p1, cp)
	p1.PublishMessage("mail", "", numVar("ticket", "7"))
	if err := p1.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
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
	if pi, ei := counts(t, store2); pi != 1 || ei != 1 {
		t.Fatalf("after replay: process=%d element=%d, want 1 and 1", pi, ei)
	}
	if got := stepNames(t, store2, cp, created); !reflect.DeepEqual(got, before) {
		t.Errorf("steps after replay = %v, want %v", got, before)
	}
	if got := readVar(t, store2, created, "ticket"); got == nil || got.Text != "7" {
		t.Errorf("ticket after replay = %+v, want 7", got)
	}
	if got := countStartTimers(t, store2); got != 1 {
		t.Errorf("armed start timers after replay = %d, want 1", got)
	}
	p2.PublishMessage("mail", "")
	if err := p2.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle after replay: %v", err)
	}
	if got := len(activeInstancesOf(t, store2, cp.Key)); got != 2 {
		t.Errorf("instances after a message following the replay = %d, want 2", got)
	}
}
