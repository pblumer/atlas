package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// clashDMNModel answers "Clash" from two rules that both match, which a UNIQUE hit
// policy refuses, so every evaluation fails and parks the business rule task.
const clashDMNModel = `<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="https://www.omg.org/spec/DMN/20191111/MODEL/" id="clashdefs" name="clash" namespace="http://atlas/dmn">
  <inputData id="id_season" name="Season"/>
  <decision id="d_clash" name="Clash">
    <informationRequirement><requiredInput href="#id_season"/></informationRequirement>
    <decisionTable id="t" hitPolicy="UNIQUE">
      <input id="i"><inputExpression id="ie" typeRef="string"><text>Season</text></inputExpression></input>
      <output id="o" name="out" typeRef="string"/>
      <rule id="r1"><inputEntry id="e1"><text>-</text></inputEntry><outputEntry id="x1"><text>"a"</text></outputEntry></rule>
      <rule id="r2"><inputEntry id="e2"><text>-</text></inputEntry><outputEntry id="x2"><text>"b"</text></outputEntry></rule>
    </decisionTable>
  </decision>
</definitions>`

// meshDecisionNode reads one decision node off the starmap.
func meshDecisionNode(t *testing.T, x deployTestHarness, name string) (state, reason string) {
	t.Helper()
	code, b := x.do(http.MethodGet, "/api/v1/panorama/mesh", "")
	if code != http.StatusOK {
		t.Fatalf("mesh status=%d body=%s", code, b)
	}
	var g struct {
		Nodes []struct {
			ID, State, Reason string
		} `json:"nodes"`
	}
	if err := json.Unmarshal(b, &g); err != nil {
		t.Fatalf("decode mesh: %v", err)
	}
	for _, n := range g.Nodes {
		if n.ID == "decision:"+name {
			return n.State, n.Reason
		}
	}
	t.Fatalf("no decision %q on the starmap: %s", name, b)
	return "", ""
}

// TestMeshObservesTheDecisionsThisEngineEvaluates: the engine evaluates a deployed
// decision itself, so the starmap calls it healthy rather than unbound, and work
// parked at the business rule task calling it makes it degraded.
func TestMeshObservesTheDecisionsThisEngineEvaluates(t *testing.T) {
	srv, dir := newValidateServer(t)
	x := deployTestHarness{t, srv.Handler()}
	for name, model := range map[string]string{"menu": menuDMNModel, "clash": clashDMNModel} {
		if err := os.WriteFile(filepath.Join(dir, "dmn-models", name+".dmn"), []byte(model), 0o644); err != nil {
			t.Fatalf("write %s model: %v", name, err)
		}
		if code, b := x.do(http.MethodPost, "/api/v1/dmnrefs",
			fmt.Sprintf(`{"name":%q,"modelRef":%q}`, name, name)); code != http.StatusOK {
			t.Fatalf("add %s ref: %d %s", name, code, b)
		}
	}
	deployProc(t, x, brtBPMN("lunch", "Menu"))
	key := deployProc(t, x, brtBPMN("quarrel", "Clash"))

	for _, name := range []string{"Menu", "Clash"} {
		if state, reason := meshDecisionNode(t, x, name); state != "healthy" || !strings.Contains(reason, "evaluates") {
			t.Errorf("%s before any work = %q (%q), want healthy because this engine evaluates it", name, state, reason)
		}
	}

	if code, b := x.do(http.MethodPost, fmt.Sprintf("/api/v1/processes/%d/instances", key), "{}"); code != http.StatusOK {
		t.Fatalf("create instance status=%d body=%s", code, b)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		state, reason := meshDecisionNode(t, x, "Clash")
		if state == "degraded" {
			if !strings.Contains(reason, "1 token(s)") {
				t.Errorf("Clash reason = %q, want the one parked token", reason)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Clash = %q (%q) after its task parked, want degraded", state, reason)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if state, _ := meshDecisionNode(t, x, "Menu"); state != "healthy" {
		t.Errorf("Menu = %q, want healthy: nothing calling it is parked", state)
	}
}
