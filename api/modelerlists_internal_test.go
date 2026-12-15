package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

// collabBPMN is a collaboration of two pools, the shape that deploys as two sibling
// definitions sharing one body (ADR-0023).
const collabBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <collaboration id="c">
    <participant id="pa" processRef="buyer"/>
    <participant id="pb" processRef="seller"/>
  </collaboration>
  <process id="buyer" isExecutable="true"><startEvent id="s1"/></process>
  <process id="seller" isExecutable="true"><startEvent id="s2"/></process>
</definitions>`

// TestADeploymentCountsItsPoolsOnce: a deployed body only ever changes its diagram,
// so the number of pools is read from it once and kept. The process list asks for it
// on every call, and parsing every deployed model on each one held the run loop.
func TestADeploymentCountsItsPoolsOnce(t *testing.T) {
	d := &deployment{xml: []byte(collabBPMN)}
	if got := d.pools(); got != 2 {
		t.Fatalf("pools = %d, want 2", got)
	}
	d.xml = []byte("no longer a model")
	if got := d.pools(); got != 2 {
		t.Errorf("pools after the body changed = %d, want the 2 counted before", got)
	}
}

// TestAModelWithoutAPoolIsNotParsed: a body that never names a participant has no
// pool, which the count answers without parsing it — even a body that would not
// parse at all.
func TestAModelWithoutAPoolIsNotParsed(t *testing.T) {
	if got := collaborationParticipants([]byte(filingBPMN("plain"))); got != 0 {
		t.Errorf("a plain process has %d pools, want 0", got)
	}
	if got := collaborationParticipants([]byte(collabBPMN)); got != 2 {
		t.Errorf("a collaboration has %d pools, want 2", got)
	}
	// A participant element only inside a collaboration counts.
	if got := collaborationParticipants([]byte(`<definitions><participant id="x"/></definitions>`)); got != 0 {
		t.Errorf("a stray participant counts as %d pools, want 0", got)
	}
}

// TestTheDraftListDoesNotNeedTheRunLoop: the Modeler's draft list reads the drafts and
// the applications that scope them straight from disk (ADR-0265's rule for a reader
// that must not wait for the engine), so a busy run loop does not hold it.
func TestTheDraftListDoesNotNeedTheRunLoop(t *testing.T) {
	srv, _ := newValidateServer(t)
	x := deployTestHarness{t, srv.Handler()}
	if code, b := x.do(http.MethodPost, "/api/v1/drafts", collabBPMN); code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("save draft = %d %s", code, b)
	}

	held, release := make(chan struct{}), make(chan struct{})
	go srv.do(func() { close(held); <-release })
	<-held
	defer close(release)

	type row struct {
		ProcessID    string `json:"processId"`
		Participants int    `json:"participants"`
	}
	done := make(chan []row, 1)
	go func() {
		code, b := x.do(http.MethodGet, "/api/v1/drafts", "")
		var rows []row
		if code != http.StatusOK || json.Unmarshal(b, &rows) != nil {
			rows = nil
		}
		done <- rows
	}()
	select {
	case rows := <-done:
		if len(rows) != 1 || rows[0].ProcessID != "buyer" || rows[0].Participants != 2 {
			t.Fatalf("drafts = %+v, want the one collaboration draft with 2 pools", rows)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the draft list waited for the run loop")
	}
}
