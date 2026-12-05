package api_test

import (
	"fmt"
	"net/http"
	"testing"
)

// A process started through a Parallel event-based gateway (BPMN 2.0.2 clauses 10.6.6
// and 13.4.4): both messages have to arrive, the first of a conversation creating the
// instance (ADR-draft-parallel-start-gateway).
const parallelStartHTTPBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
  <message id="m_order" name="fulfil.order"><extensionElements><zeebe:subscription correlationKey="= orderId"/></extensionElements></message>
  <message id="m_payment" name="fulfil.payment"><extensionElements><zeebe:subscription correlationKey="= orderId"/></extensionElements></message>
  <process id="fulfil-by-gateway" isExecutable="true">
    <eventBasedGateway id="Await" instantiate="true" eventGatewayType="Parallel"/>
    <intermediateCatchEvent id="OnOrder"><messageEventDefinition messageRef="m_order"/></intermediateCatchEvent>
    <intermediateCatchEvent id="OnPayment"><messageEventDefinition messageRef="m_payment"/></intermediateCatchEvent>
    <parallelGateway id="Both"/>
    <userTask id="Ship"/>
    <endEvent id="End"/>
    <sequenceFlow id="g1" sourceRef="Await" targetRef="OnOrder"/>
    <sequenceFlow id="g2" sourceRef="Await" targetRef="OnPayment"/>
    <sequenceFlow id="f1" sourceRef="OnOrder" targetRef="Both"/>
    <sequenceFlow id="f2" sourceRef="OnPayment" targetRef="Both"/>
    <sequenceFlow id="f3" sourceRef="Both" targetRef="Ship"/>
    <sequenceFlow id="f4" sourceRef="Ship" targetRef="End"/>
  </process>
</definitions>`

// TestParallelStartGatewayOverHTTP: the model deploys; the two messages of one
// conversation make one instance, in either order and whether or not the publisher
// names the key; another conversation makes another — over the routes a client uses.
func TestParallelStartGatewayOverHTTP(t *testing.T) {
	ts := newTestServer(t)
	key := deployXML(t, ts, parallelStartHTTPBPMN)
	publish := func(name, correlationKey, orderID string) {
		t.Helper()
		body := fmt.Sprintf(`{"name":%q,"correlationKey":%q,"variables":{"orderId":%q}}`, name, correlationKey, orderID)
		if code, resp := doReq(t, ts, http.MethodPost, "/api/v1/messages", body, "application/json"); code != http.StatusOK {
			t.Fatalf("publish %s: status=%d body=%s", name, code, resp)
		}
	}
	want := func(step string, n int) {
		t.Helper()
		if got := len(instanceKeysOf(t, ts, key)); got != n {
			t.Fatalf("%s: instances = %d, want %d", step, got, n)
		}
	}
	want("after deploy", 0)
	publish("fulfil.order", "A-1", "A-1")
	want("after the order of A-1", 1)
	publish("fulfil.payment", "A-1", "A-1")
	want("after the payment of A-1", 1)
	// The publisher names no key; the events read it from the payload.
	publish("fulfil.payment", "", "B-2")
	want("after the payment of B-2", 2)
	publish("fulfil.order", "", "B-2")
	want("after the order of B-2", 2)
}

// TestParallelStartGatewayIsNotStartedByHand: a create nobody triggered names no
// conversation, and the process has no none start, so it is refused (ADR-0426).
func TestParallelStartGatewayIsNotStartedByHand(t *testing.T) {
	ts := newTestServer(t)
	key := deployXML(t, ts, parallelStartHTTPBPMN)
	code, body := doReq(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/processes/%d/instances", key), "{}", "application/json")
	if code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", code, body)
	}
	if n := len(instanceKeysOf(t, ts, key)); n != 0 {
		t.Fatalf("instances = %d, want 0", n)
	}
}
