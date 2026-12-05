package compiler

import (
	"strings"
	"testing"
)

// parallelStartBPMN is a process started through a Parallel event-based gateway (BPMN
// 2.0.2 clause 10.6.6, Figure 10.119): the gateway has no incoming flow and is marked
// instantiate="true" eventGatewayType="Parallel"; both messages behind it have to
// arrive, the first one creating the instance, and they find each other by the order
// id each carries (ADR-draft-parallel-start-gateway).
const parallelStartBPMN = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
                  xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" id="defs">
  <bpmn:message id="Msg_order" name="order">
    <bpmn:extensionElements><zeebe:subscription correlationKey="= orderId"/></bpmn:extensionElements>
  </bpmn:message>
  <bpmn:message id="Msg_payment" name="payment">
    <bpmn:extensionElements><zeebe:subscription correlationKey="= orderId"/></bpmn:extensionElements>
  </bpmn:message>
  <bpmn:message id="Msg_keyless" name="keyless"/>
  <bpmn:signal id="Sig_alarm" name="alarm"/>
  <bpmn:process id="fulfil" isExecutable="true">
    <bpmn:eventBasedGateway id="gw" instantiate="true" eventGatewayType="Parallel"/>
    <bpmn:intermediateCatchEvent id="onOrder">
      <bpmn:messageEventDefinition messageRef="Msg_order"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:intermediateCatchEvent id="onPayment">
      <bpmn:messageEventDefinition messageRef="Msg_payment"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:parallelGateway id="both"/>
    <bpmn:userTask id="ship"/>
    <bpmn:endEvent id="done"/>
    <bpmn:sequenceFlow id="g1" sourceRef="gw" targetRef="onOrder"/>
    <bpmn:sequenceFlow id="g2" sourceRef="gw" targetRef="onPayment"/>
    <bpmn:sequenceFlow id="f1" sourceRef="onOrder" targetRef="both"/>
    <bpmn:sequenceFlow id="f2" sourceRef="onPayment" targetRef="both"/>
    <bpmn:sequenceFlow id="f3" sourceRef="both" targetRef="ship"/>
    <bpmn:sequenceFlow id="f4" sourceRef="ship" targetRef="done"/>
    <!--EXTRA-->
  </bpmn:process>
</bpmn:definitions>`

func parallelStartWith(old, repl string) string {
	if !strings.Contains(parallelStartBPMN, old) {
		panic("parallelStartBPMN has no " + old)
	}
	return strings.Replace(parallelStartBPMN, old, repl, 1)
}

// TestParallelStartGatewayCompiles: each message behind the gateway is a message start
// event that starts one instance per correlation key, and the two are recorded as the
// group an instance waits for.
func TestParallelStartGatewayCompiles(t *testing.T) {
	cp, err := Parse(1, 1, strings.NewReader(parallelStartBPMN))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	ids := map[string]int32{}
	for i := int32(0); cp.ElementBpmnId(i) != ""; i++ {
		ids[cp.ElementBpmnId(i)] = i
	}
	if !cp.StartGateway(ids["gw"]) || !cp.ParallelStartGateway(ids["gw"]) {
		t.Errorf("gw: StartGateway=%v ParallelStartGateway=%v, want both", cp.StartGateway(ids["gw"]), cp.ParallelStartGateway(ids["gw"]))
	}
	group := cp.ParallelStartEvents()
	if len(group) != 2 {
		t.Fatalf("ParallelStartEvents = %v, want the two messages", group)
	}
	for _, id := range []string{"onOrder", "onPayment"} {
		if got := cp.Node(ids[id]).Type; got != TypeMessageStartEvent {
			t.Errorf("%s is %v, want a message start event", id, got)
		}
		if !cp.ParallelStart(ids[id]) {
			t.Errorf("%s is not in the group", id)
		}
		if d := cp.MessageWait(ids[id]); d == nil || d.CorrelationKey == nil {
			t.Errorf("%s: MessageWait = %+v, want its message with the key", id, d)
		}
	}
	if cp.ParallelStart(ids["ship"]) || cp.MessageWait(ids["ship"]) != nil {
		t.Errorf("ship is no event of the gateway and waits for no message")
	}
	starts := cp.MessageStartEvents()
	if len(starts) != 2 {
		t.Fatalf("message starts = %+v, want two", starts)
	}
	for _, ms := range starts {
		if !ms.SingletonStart || !ms.Parallel {
			t.Errorf("%s: singleton=%v parallel=%v, want both: one instance per conversation", ms.MessageName, ms.SingletonStart, ms.Parallel)
		}
	}
	// A create by hand fired none of the messages and names no conversation.
	if !cp.UntriggeredStartAmbiguous() {
		t.Errorf("UntriggeredStartAmbiguous = false, want a create by hand refused")
	}
}

// TestExclusiveStartGatewayIsNotParallel: the exclusive form keeps what it compiled to
// (ADR-0576) — alternative start events, each message a new instance.
func TestExclusiveStartGatewayIsNotParallel(t *testing.T) {
	cp, err := Parse(1, 1, strings.NewReader(parallelStartWith(` eventGatewayType="Parallel"`, ``)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(cp.ParallelStartEvents()) != 0 {
		t.Errorf("ParallelStartEvents = %v, want none", cp.ParallelStartEvents())
	}
	for _, ms := range cp.MessageStartEvents() {
		if ms.SingletonStart || ms.Parallel {
			t.Errorf("%s: singleton=%v parallel=%v, want neither", ms.MessageName, ms.SingletonStart, ms.Parallel)
		}
	}
}

// TestParallelStartGatewayRefusals covers what a Parallel starting gateway may not be
// or lead to (clause 13.4.4: "only message-based triggers are allowed", and the
// messages "MUST be part of a Conversation with the same correlation information").
func TestParallelStartGatewayRefusals(t *testing.T) {
	t.Run("a signal as target", func(t *testing.T) {
		ps := startGatewayProblems(t, parallelStartWith(`<bpmn:messageEventDefinition messageRef="Msg_payment"/>`, `<bpmn:signalEventDefinition signalRef="Sig_alarm"/>`))
		wantStartGatewayProblem(t, ps, RuleEventGatewayTarget, "gw", "not a message")
	})
	t.Run("a timer as target", func(t *testing.T) {
		ps := startGatewayProblems(t, parallelStartWith(`<bpmn:messageEventDefinition messageRef="Msg_payment"/>`,
			`<bpmn:timerEventDefinition><bpmn:timeDuration>PT1H</bpmn:timeDuration></bpmn:timerEventDefinition>`))
		wantStartGatewayProblem(t, ps, RuleEventGatewayTarget, "gw", "not a message")
	})
	t.Run("a task as target", func(t *testing.T) {
		ps := startGatewayProblems(t, parallelStartWith(`sourceRef="gw" targetRef="onPayment"`, `sourceRef="gw" targetRef="ship"`))
		wantStartGatewayProblem(t, ps, RuleEventGatewayTarget, "gw", "not a message")
	})
	t.Run("a message without a correlation key", func(t *testing.T) {
		ps := startGatewayProblems(t, parallelStartWith(`<bpmn:messageEventDefinition messageRef="Msg_payment"/>`, `<bpmn:messageEventDefinition messageRef="Msg_keyless"/>`))
		wantStartGatewayProblem(t, ps, RuleEventGatewayTarget, "gw", "correlation key")
	})
	t.Run("one event only", func(t *testing.T) {
		xml := parallelStartWith(`<bpmn:sequenceFlow id="g2" sourceRef="gw" targetRef="onPayment"/>`, ``)
		xml = strings.Replace(xml, `<bpmn:sequenceFlow id="f2" sourceRef="onPayment" targetRef="both"/>`, ``, 1)
		xml = strings.Replace(xml, `<bpmn:intermediateCatchEvent id="onPayment">
      <bpmn:messageEventDefinition messageRef="Msg_payment"/>
    </bpmn:intermediateCatchEvent>`, ``, 1)
		ps := startGatewayProblems(t, xml)
		wantStartGatewayProblem(t, ps, RuleEventGatewayKind, "gw", "fewer than two")
	})
	t.Run("with an incoming flow", func(t *testing.T) {
		ps := startGatewayProblems(t, parallelStartWith("<!--EXTRA-->", `<bpmn:startEvent id="s"/><bpmn:sequenceFlow id="f0" sourceRef="s" targetRef="gw"/>`))
		wantStartGatewayProblem(t, ps, RuleEventGatewayKind, "gw", "incoming sequence flow")
	})
	t.Run("without the instantiate mark", func(t *testing.T) {
		xml := parallelStartWith(` instantiate="true"`, ``)
		xml = strings.Replace(xml, "<!--EXTRA-->", `<bpmn:startEvent id="s"/><bpmn:sequenceFlow id="f0" sourceRef="s" targetRef="gw"/>`, 1)
		ps := startGatewayProblems(t, xml)
		wantStartGatewayProblem(t, ps, RuleEventGatewayKind, "gw", `without instantiate="true"`)
	})
	t.Run("a second flow into an event", func(t *testing.T) {
		ps := startGatewayProblems(t, parallelStartWith("<!--EXTRA-->", `<bpmn:sequenceFlow id="back" sourceRef="ship" targetRef="onOrder"/>`))
		wantStartGatewayProblem(t, ps, RuleStartIncomingFlow, "onOrder", "event-based gateway")
	})
}

// TestParallelStartGatewayBesideANoneStart: a none start event beside the gateway is
// where a create by hand begins; the gateway's messages are not part of that instance.
func TestParallelStartGatewayBesideANoneStart(t *testing.T) {
	cp, err := Parse(1, 1, strings.NewReader(parallelStartWith("<!--EXTRA-->", `<bpmn:startEvent id="byHand"/><bpmn:sequenceFlow id="f0" sourceRef="byHand" targetRef="ship"/>`)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cp.UntriggeredStartAmbiguous() {
		t.Errorf("UntriggeredStartAmbiguous = true, want a create by hand to begin at the none start")
	}
}
