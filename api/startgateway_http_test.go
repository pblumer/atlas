package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// A process started through an event-based gateway (BPMN 2.0.2 clause 10.6.6): the
// gateway has no incoming flow and is marked instantiate="true"; each message behind it
// starts an instance (ADR-draft-instantiating-event-gateway).
const startGatewayHTTPBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <message id="m_mail" name="intake.mail"/>
  <message id="m_fax" name="intake.fax"/>
  <process id="intake-by-gateway" isExecutable="true">
    <eventBasedGateway id="Choice" instantiate="true"/>
    <intermediateCatchEvent id="ByMail"><messageEventDefinition messageRef="m_mail"/></intermediateCatchEvent>
    <intermediateCatchEvent id="ByFax"><messageEventDefinition messageRef="m_fax"/></intermediateCatchEvent>
    <userTask id="Handle"/>
    <endEvent id="End"/>
    <sequenceFlow id="g1" sourceRef="Choice" targetRef="ByMail"/>
    <sequenceFlow id="g2" sourceRef="Choice" targetRef="ByFax"/>
    <sequenceFlow id="f1" sourceRef="ByMail" targetRef="Handle"/>
    <sequenceFlow id="f2" sourceRef="ByFax" targetRef="Handle"/>
    <sequenceFlow id="f3" sourceRef="Handle" targetRef="End"/>
  </process>
</definitions>`

// TestStartGatewayDeploysAndStartsOnItsMessages: the model deploys, a published message
// behind the gateway creates one instance, and a message of the other name creates
// another — over the routes a client uses.
func TestStartGatewayDeploysAndStartsOnItsMessages(t *testing.T) {
	ts := newTestServer(t)
	key := deployXML(t, ts, startGatewayHTTPBPMN)
	if n := len(instanceKeysOf(t, ts, key)); n != 0 {
		t.Fatalf("instances after deploy = %d, want 0", n)
	}
	for i, name := range []string{"intake.mail", "intake.fax"} {
		code, body := doReq(t, ts, http.MethodPost, "/api/v1/messages", `{"name":"`+name+`","correlationKey":""}`, "application/json")
		if code != http.StatusOK {
			t.Fatalf("publish %s: status=%d body=%s", name, code, body)
		}
		if n := len(instanceKeysOf(t, ts, key)); n != i+1 {
			t.Fatalf("instances after %s = %d, want %d", name, n, i+1)
		}
	}
}

// TestStartGatewayIsNotStartedByHand: the gateway's events are triggers and the process
// has no none start, so a create nobody triggered has no answer to which event it
// stands for and is refused, as with several typed start events (ADR-0426).
func TestStartGatewayIsNotStartedByHand(t *testing.T) {
	ts := newTestServer(t)
	key := deployXML(t, ts, startGatewayHTTPBPMN)
	code, body := doReq(t, ts, http.MethodPost, fmt.Sprintf("/api/v1/processes/%d/instances", key), "{}", "application/json")
	if code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body=%s", code, body)
	}
	for _, want := range []string{"ByMail", "ByFax"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("refusal %s does not name %q", body, want)
		}
	}
	if n := len(instanceKeysOf(t, ts, key)); n != 0 {
		t.Fatalf("instances = %d, want 0", n)
	}
}
