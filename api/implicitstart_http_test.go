package api_test

import (
	"net/http"
	"strings"
	"testing"
)

// ADR-draft-implicit-start over HTTP: a process without a start event deploys when it
// declares itself executable and is started by hand like any other; without the
// declaration the model holds nothing to run and the deploy says how to change that.

func TestProcessWithoutStartEventDeploysAndStarts(t *testing.T) {
	ts := newTestServer(t)
	const model = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="implicit-api" isExecutable="true">
    <userTask id="z"/><userTask id="y"/><userTask id="other"/>
    <sequenceFlow id="f" sourceRef="z" targetRef="y"/>
  </process>
</definitions>`
	defKey := deployXML(t, ts, model)
	// Two entry activities are not two triggers: the create by hand is not refused.
	if key := startInstance(t, ts, defKey); key == 0 {
		t.Fatal("no instance")
	}
}

func TestProcessWithoutStartEventAndWithoutTheDeclarationIsRefused(t *testing.T) {
	ts := newTestServer(t)
	const model = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="sketch"><userTask id="z"/></process>
</definitions>`
	code, body := doReq(t, ts, http.MethodPost, "/api/v1/deployments", model, "application/xml")
	if code == http.StatusOK {
		t.Fatalf("deployed: %s", body)
	}
	if !strings.Contains(string(body), "isExecutable") {
		t.Errorf("the refusal does not name the way out: %s", body)
	}
}
