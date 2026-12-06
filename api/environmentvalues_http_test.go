package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A process a falling stock level starts (ADR-draft-environment-values-conditional-start).
const restockBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="restock" isExecutable="true">
    <startEvent id="LowStock">
      <conditionalEventDefinition><condition>= environment.stock &lt; 20</condition></conditionalEventDefinition>
    </startEvent>
    <userTask id="Order"/>
    <endEvent id="End"/>
    <sequenceFlow id="f1" sourceRef="LowStock" targetRef="Order"/>
    <sequenceFlow id="f2" sourceRef="Order" targetRef="End"/>
  </process>
</definitions>`

type envChange struct {
	Name    string `json:"name"`
	Changed bool   `json:"changed"`
	Started []struct {
		ProcessID   string `json:"processId"`
		ElementID   string `json:"elementId"`
		InstanceKey uint64 `json:"instanceKey"`
	} `json:"started"`
}

func putEnv(t *testing.T, ts *httptest.Server, name, body string) envChange {
	t.Helper()
	code, raw := doReq(t, ts, http.MethodPut, "/api/v1/environment/values/"+name, body, "application/json")
	if code != http.StatusOK {
		t.Fatalf("PUT %s = %d; body=%s", name, code, raw)
	}
	var out envChange
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return out
}

// TestEnvironmentValueStartsAProcessWhenItsConditionBecomesTrue drives the whole
// path over HTTP: a value above the threshold starts nothing, one below starts one
// instance, a second value below starts no second one, and the listing shows the
// value and the met latch.
func TestEnvironmentValueStartsAProcessWhenItsConditionBecomesTrue(t *testing.T) {
	ts := newTestServer(t)
	key := deployXML(t, ts, restockBPMN)

	if got := putEnv(t, ts, "stock", `{"value": 50}`); !got.Changed || len(got.Started) != 0 {
		t.Fatalf("stock 50: %+v, want changed and nothing started", got)
	}
	got := putEnv(t, ts, "stock", `{"value": 12}`)
	if len(got.Started) != 1 || got.Started[0].ProcessID != "restock" || got.Started[0].ElementID != "LowStock" {
		t.Fatalf("stock 12: %+v, want one start of restock/LowStock", got)
	}
	if again := putEnv(t, ts, "stock", `{"value": 8}`); len(again.Started) != 0 {
		t.Fatalf("stock 8 while still below: %+v, want nothing started", again)
	}
	if same := putEnv(t, ts, "stock", `{"value": 8}`); same.Changed {
		t.Fatalf("the same value again: %+v, want unchanged", same)
	}
	if n := len(instanceKeysOf(t, ts, key)); n != 1 {
		t.Fatalf("instances = %d, want 1", n)
	}

	code, raw := doReq(t, ts, http.MethodGet, "/api/v1/environment/values", "", "")
	if code != http.StatusOK {
		t.Fatalf("GET = %d; body=%s", code, raw)
	}
	var list struct {
		Values []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"values"`
		Starts []struct {
			ProcessID       string   `json:"processId"`
			ElementID       string   `json:"elementId"`
			Reads           []string `json:"reads"`
			Met             bool     `json:"met"`
			Decided         bool     `json:"decided"`
			LastInstanceKey uint64   `json:"lastInstanceKey"`
		} `json:"starts"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Values) != 1 || list.Values[0].Name != "stock" || string(list.Values[0].Value) != "8" {
		t.Fatalf("values = %s, want stock = 8", raw)
	}
	if len(list.Starts) != 1 || !list.Starts[0].Met || !list.Starts[0].Decided ||
		list.Starts[0].LastInstanceKey != got.Started[0].InstanceKey ||
		strings.Join(list.Starts[0].Reads, ",") != "stock" {
		t.Fatalf("starts = %s, want restock/LowStock met, reading stock, last instance %d", raw, got.Started[0].InstanceKey)
	}

	code, raw = doReq(t, ts, http.MethodDelete, "/api/v1/environment/values/stock", "", "")
	if code != http.StatusOK || !strings.Contains(string(raw), `"changed":true`) {
		t.Fatalf("DELETE = %d; body=%s", code, raw)
	}
	if got := putEnv(t, ts, "stock", `{"value": 5}`); len(got.Started) != 1 {
		t.Fatalf("after removal, stock 5: %+v, want a second start", got)
	}
}

// TestEnvironmentValueRefusesBadInput: a name FEEL cannot read unquoted and a missing
// value are refused before anything reaches the engine.
func TestEnvironmentValueRefusesBadInput(t *testing.T) {
	ts := newTestServer(t)
	for _, tc := range []struct{ path, body string }{
		{"/api/v1/environment/values/1stock", `{"value": 1}`},
		{"/api/v1/environment/values/stock-level", `{"value": 1}`},
		{"/api/v1/environment/values/stock", `{}`},
		{"/api/v1/environment/values/stock", `{"value": null}`},
		{"/api/v1/environment/values/stock", `not json`},
	} {
		if code, raw := doReq(t, ts, http.MethodPut, tc.path, tc.body, "application/json"); code != http.StatusBadRequest {
			t.Errorf("PUT %s %s = %d, want 400; body=%s", tc.path, tc.body, code, raw)
		}
	}
}
