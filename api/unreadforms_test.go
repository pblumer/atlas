package api_test

import (
	"encoding/json"
	"strings"
	"testing"
)

// refStartBPMN is a model an older build deployed: its start event refers to a timer
// definition with eventDefinitionRef. atlas reads only definitions written inside the
// event, so that build compiled the event as a none start, and an instance created
// through the API ran at once instead of waiting for the timer. ADR-0585 (amendment of
// 2026-12-08) refuses the form at deploy (event.definition-ref) and keeps the stored
// definition exactly as it ran.
const refStartBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <timerEventDefinition id="T0"><timeDuration>PT1H</timeDuration></timerEventDefinition>
  <process id="ref-start" isExecutable="true">
    <startEvent id="s"><eventDefinitionRef>T0</eventDefinitionRef></startEvent>
    <endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="e"/>
  </process>
</definitions>`

// TestStoredUnreadFormReloadsAndRunsAsBefore: a server holding a definition with a form
// ADR-0585 now refuses still starts, lists it, and runs it the way the build that stored
// it did: the instance completes at once, as a none start would.
func TestStoredUnreadFormReloadsAndRunsAsBefore(t *testing.T) {
	dir := t.TempDir()
	seedDeployment(t, dir, 1, "ref-start", refStartBPMN)

	s := boot(t, dir) // must not fail: the rule is a deploy gate, not a load condition
	defer s.shutdown()

	code, body := doReq(t, s.ts, "GET", "/api/v1/processes", "", "")
	if code != 200 || !strings.Contains(string(body), `"processId":"ref-start"`) {
		t.Fatalf("processes after reload: status=%d body=%s", code, body)
	}
	code, body = doReq(t, s.ts, "POST", "/api/v1/processes/1/instances", "", "application/json")
	if code != 200 {
		t.Fatalf("create instance: status=%d body=%s", code, body)
	}
	var insts []struct {
		ProcessID string `json:"processId"`
		State     string `json:"state"`
	}
	code, body = doReq(t, s.ts, "GET", "/api/v1/instances", "", "")
	if code != 200 {
		t.Fatalf("list instances: status=%d body=%s", code, body)
	}
	if err := json.Unmarshal(listRows(t, body), &insts); err != nil {
		t.Fatalf("decode instances: %v (%s)", err, body)
	}
	if len(insts) != 1 || insts[0].ProcessID != "ref-start" || insts[0].State != "completed" {
		t.Fatalf("instance = %+v, want one completed ref-start instance run as before (%s)", insts, body)
	}
}

// TestDeployRefusesUnreadForms is the deploy half: each form is refused through the API
// with its rule named.
func TestDeployRefusesUnreadForms(t *testing.T) {
	const head = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">` +
		`<message id="M" name="m"/><signal id="S1" name="one"/><signal id="S2" name="two"/>` +
		`<process id="p" isExecutable="true">`
	const tail = `</process></definitions>`
	cases := []struct{ rule, xml string }{
		{"event.definition-ref", refStartBPMN},
		{"event.multiple-definitions", head + `<startEvent id="s"/><endEvent id="e">` +
			`<signalEventDefinition signalRef="S1"/><signalEventDefinition signalRef="S2"/></endEvent>` +
			`<sequenceFlow id="f1" sourceRef="s" targetRef="e"/>` + tail},
		{"event.multiple-definitions", head + `<startEvent id="s" parallelMultiple="true">` +
			`<signalEventDefinition signalRef="S1"/></startEvent><endEvent id="e"/>` +
			`<sequenceFlow id="f1" sourceRef="s" targetRef="e"/>` + tail},
		{"receive-task.instantiate", head + `<startEvent id="s"/><receiveTask id="r" messageRef="M" instantiate="true"/>` +
			`<endEvent id="e"/><sequenceFlow id="f1" sourceRef="s" targetRef="r"/>` +
			`<sequenceFlow id="f2" sourceRef="r" targetRef="e"/>` + tail},
	}
	ts := newTestServer(t)
	for _, tc := range cases {
		code, body := doReq(t, ts, "POST", "/api/v1/deployments", tc.xml, "application/xml")
		if code == 200 {
			t.Fatalf("deploy of a %s form succeeded: %s", tc.rule, body)
		}
		if !strings.Contains(string(body), tc.rule) {
			t.Fatalf("deploy rejection does not name %s: status=%d body=%s", tc.rule, code, body)
		}
	}
}
