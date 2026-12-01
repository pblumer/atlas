package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api"
)

// Copying an application inside one server (ADR-draft-application-copy): the copy is
// a new application with its own key, and every process and form gets an id of its
// own, with the references between them rewritten, so the copy and its source can
// be changed, published and deleted independently. Decision references are new
// records that point at the same models.

// copyResult mirrors the copy response.
type copyResult struct {
	sourceImportResult
	SourceID     string            `json:"sourceId"`
	IDs          map[string]string `json:"ids"`
	SharedModels []string          `json:"sharedModels"`
}

// copyApp posts a copy request and decodes a 200 answer.
func copyApp(t *testing.T, ts *httptest.Server, appID, body string) (int, copyResult, []byte) {
	t.Helper()
	code, raw := doReq(t, ts, http.MethodPost, "/api/v1/applications/"+appID+"/copy", body, "application/json")
	var res copyResult
	if code == http.StatusOK {
		if err := json.Unmarshal(raw, &res); err != nil {
			t.Fatalf("decode copy result: %v (body=%s)", err, raw)
		}
	}
	return code, res, raw
}

// saveRawDraftIn saves a BPMN document as a draft of an application.
func saveRawDraftIn(t *testing.T, ts *httptest.Server, appID, xml string) {
	t.Helper()
	code, body := doReq(t, ts, http.MethodPost, "/api/v1/drafts?projectId="+appID, xml, "application/xml")
	if code != http.StatusOK {
		t.Fatalf("save draft status=%d body=%s", code, body)
	}
}

// antragXML is a parent process that opens a form and calls a second process of the
// same application, with a diagram that names the process.
const antragXML = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
    xmlns:bpmndi="http://www.omg.org/spec/BPMN/20100524/DI"
    xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" id="Definitions_antrag">
  <bpmn:process id="antrag" name="Antrag" isExecutable="true">
    <bpmn:startEvent id="start"/>
    <bpmn:userTask id="erfassen" name="Erfassen">
      <bpmn:extensionElements>
        <zeebe:formDefinition formId="antrag-form"/>
      </bpmn:extensionElements>
    </bpmn:userTask>
    <bpmn:callActivity id="pruefen" name="Prüfen">
      <bpmn:extensionElements>
        <zeebe:calledElement processId="pruefung" propagateAllChildVariables="false"/>
      </bpmn:extensionElements>
    </bpmn:callActivity>
    <bpmn:endEvent id="ende"/>
    <bpmn:sequenceFlow id="f1" sourceRef="start" targetRef="erfassen"/>
    <bpmn:sequenceFlow id="f2" sourceRef="erfassen" targetRef="pruefen"/>
    <bpmn:sequenceFlow id="f3" sourceRef="pruefen" targetRef="ende"/>
  </bpmn:process>
  <bpmndi:BPMNDiagram id="Diagram_antrag">
    <bpmndi:BPMNPlane id="Plane_antrag" bpmnElement="antrag"/>
  </bpmndi:BPMNDiagram>
</bpmn:definitions>`

// seedAntrag builds the source application of the copy tests: two processes, the
// form one of them opens and a decision reference.
func seedAntrag(t *testing.T, ts *httptest.Server) string {
	t.Helper()
	appID := mkApp(t, ts, "Antrag")
	saveRawDraftIn(t, ts, appID, antragXML)
	saveDraftIn(t, ts, appID, "pruefung", "Prüfung")
	saveFormIn(t, ts, appID, "antrag-form", "Antragsformular")
	addDecisionIn(t, ts, appID, "Freigabestufe", "temis://models/freigabe")
	return appID
}

// draftXML reads a draft's BPMN.
func draftXML(t *testing.T, ts *httptest.Server, processID string) string {
	t.Helper()
	code, body := doReq(t, ts, http.MethodGet, "/api/v1/drafts/"+processID+"/xml", "", "")
	if code != http.StatusOK {
		t.Fatalf("read draft %s status=%d body=%s", processID, code, body)
	}
	return string(body)
}

func TestCopyApplicationIsIndependentOfItsSource(t *testing.T) {
	ts := newTestServer(t)
	src := seedAntrag(t, ts)
	before := exportSource(t, ts, src)

	code, res, raw := copyApp(t, ts, src, `{"name":"Antrag Test"}`)
	if code != http.StatusOK {
		t.Fatalf("copy status=%d body=%s", code, raw)
	}
	if !res.Created || res.ApplicationID == "" || res.ApplicationID == src || res.SourceID != src {
		t.Fatalf("copy identity = %+v", res)
	}
	if res.Key != "antrag-test" || res.Name != "Antrag Test" {
		t.Errorf("copy key/name = %q/%q, want antrag-test/Antrag Test", res.Key, res.Name)
	}
	if res.Processes != 2 || res.Forms != 1 || res.Decisions != 1 {
		t.Errorf("copy counts = %d processes, %d forms, %d decisions", res.Processes, res.Forms, res.Decisions)
	}
	want := map[string]string{
		"process:antrag":   "antrag_copy",
		"process:pruefung": "pruefung_copy",
		"form:antrag-form": "antrag-form_copy",
	}
	for ref, id := range want {
		if res.IDs[ref] != id {
			t.Errorf("ids[%s] = %q, want %q (all: %v)", ref, res.IDs[ref], id, res.IDs)
		}
	}
	if len(res.SharedModels) != 1 || res.SharedModels[0] != "temis://models/freigabe" {
		t.Errorf("sharedModels = %v, want the decision's model", res.SharedModels)
	}

	// The references inside the copied process follow the copy.
	xml := draftXML(t, ts, "antrag_copy")
	for _, s := range []string{`<bpmn:process id="antrag_copy"`, `processId="pruefung_copy"`, `formId="antrag-form_copy"`, `bpmnElement="antrag_copy"`} {
		if !strings.Contains(xml, s) {
			t.Errorf("copied draft lacks %s:\n%s", s, xml)
		}
	}
	for _, s := range []string{`processId="pruefung"`, `formId="antrag-form"`, `bpmnElement="antrag"`} {
		if strings.Contains(xml, s) {
			t.Errorf("copied draft still names the source with %s", s)
		}
	}
	// Element ids other than the process's stay as they were.
	if !strings.Contains(xml, `sourceRef="erfassen" targetRef="pruefen"`) {
		t.Errorf("copied draft changed its element ids:\n%s", xml)
	}

	// The decision reference is a record of its own, pointing at the same model.
	var refs []struct {
		ID        string `json:"id"`
		ModelRef  string `json:"modelRef"`
		ProjectID string `json:"projectId"`
	}
	_, body := doReq(t, ts, http.MethodGet, "/api/v1/dmnrefs", "", "")
	if err := json.Unmarshal(body, &refs); err != nil {
		t.Fatalf("decode dmnrefs: %v (%s)", err, body)
	}
	byApp := map[string]string{}
	for _, r := range refs {
		if r.ModelRef == "temis://models/freigabe" {
			byApp[r.ProjectID] = r.ID
		}
	}
	if byApp[src] == "" || byApp[res.ApplicationID] == "" || byApp[src] == byApp[res.ApplicationID] {
		t.Errorf("decision references by application = %v, want one each with distinct ids", byApp)
	}
	if res.IDs["decision:"+byApp[src]] != byApp[res.ApplicationID] {
		t.Errorf("ids does not map the source reference to the copy's: %v", res.IDs)
	}

	// The source is exactly as it was.
	if after := exportSource(t, ts, src); !bytes.Equal(before, after) {
		t.Error("copying changed the source application's export")
	}
}

// TestCopyApplicationDeploysBesideItsSource publishes source and copy one after the
// other: the copy's processes are processes of their own, not new versions of the
// source's. (No decision here: the test server has no model to resolve one by.)
func TestCopyApplicationDeploysBesideItsSource(t *testing.T) {
	ts := newTestServer(t)
	src := mkApp(t, ts, "Antrag")
	saveRawDraftIn(t, ts, src, antragXML)
	saveDraftIn(t, ts, src, "pruefung", "Prüfung")
	saveFormIn(t, ts, src, "antrag-form", "Antragsformular")
	code, res, raw := copyApp(t, ts, src, `{"name":"Antrag Test"}`)
	if code != http.StatusOK {
		t.Fatalf("copy status=%d body=%s", code, raw)
	}
	for _, app := range []string{src, res.ApplicationID} {
		if code, body := doReq(t, ts, http.MethodPost, "/api/v1/applications/"+app+"/deploy", "", "application/json"); code != http.StatusOK {
			t.Fatalf("deploy %s status=%d body=%s", app, code, body)
		}
	}
	_, body := doReq(t, ts, http.MethodGet, "/api/v1/processes", "", "")
	for _, id := range []string{`"antrag"`, `"antrag_copy"`, `"pruefung"`, `"pruefung_copy"`} {
		if !strings.Contains(string(body), id) {
			t.Errorf("deployed processes lack %s: %s", id, body)
		}
	}
	// A deployed id is taken even without its draft: the next copy moves on.
	if code, _ := doReq(t, ts, http.MethodDelete, "/api/v1/drafts/antrag_copy", "", ""); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("delete draft status=%d", code)
	}
	code, res, raw = copyApp(t, ts, src, `{"name":"Antrag Test 2"}`)
	if code != http.StatusOK || res.IDs["process:antrag"] != "antrag_copy2" {
		t.Errorf("copy after the draft was deleted: status=%d ids=%v body=%s", code, res.IDs, raw)
	}
}

func TestCopyApplicationChoosesAFreeSuffix(t *testing.T) {
	ts := newTestServer(t)
	src := seedAntrag(t, ts)
	if code, _, raw := copyApp(t, ts, src, `{"name":"Antrag 2"}`); code != http.StatusOK {
		t.Fatalf("first copy status=%d body=%s", code, raw)
	}
	code, res, raw := copyApp(t, ts, src, `{"name":"Antrag 3"}`)
	if code != http.StatusOK {
		t.Fatalf("second copy status=%d body=%s", code, raw)
	}
	if res.IDs["process:antrag"] != "antrag_copy2" || res.IDs["form:antrag-form"] != "antrag-form_copy2" {
		t.Errorf("second copy ids = %v, want the _copy2 suffix", res.IDs)
	}
}

func TestCopyApplicationWithAChosenSuffix(t *testing.T) {
	ts := newTestServer(t)
	src := seedAntrag(t, ts)
	code, res, raw := copyApp(t, ts, src, `{"name":"Antrag Schulung","idSuffix":"_schulung"}`)
	if code != http.StatusOK {
		t.Fatalf("copy status=%d body=%s", code, raw)
	}
	if res.IDs["process:pruefung"] != "pruefung_schulung" {
		t.Errorf("ids = %v, want the chosen suffix", res.IDs)
	}
	// The same suffix again is taken: a chosen suffix is never silently changed.
	code, _, raw = copyApp(t, ts, src, `{"name":"Antrag Schulung 2","idSuffix":"_schulung"}`)
	if code != http.StatusConflict || !strings.Contains(string(raw), "pruefung_schulung") {
		t.Errorf("repeat with a taken suffix status=%d body=%s, want 409 naming the id", code, raw)
	}
}

func TestCopyApplicationDryRunWritesNothing(t *testing.T) {
	ts := newTestServer(t)
	src := seedAntrag(t, ts)
	code, res, raw := copyApp(t, ts, src, `{"name":"Antrag Probe","dryRun":true}`)
	if code != http.StatusOK {
		t.Fatalf("dry run status=%d body=%s", code, raw)
	}
	if !res.DryRun || res.ApplicationID != "" || res.IDs["process:antrag"] != "antrag_copy" {
		t.Errorf("dry run = %+v", res)
	}
	_, body := doReq(t, ts, http.MethodGet, "/api/v1/applications", "", "")
	if strings.Contains(string(body), "Antrag Probe") {
		t.Error("a dry run created the application")
	}
	if code, _ := doReq(t, ts, http.MethodGet, "/api/v1/drafts/antrag_copy/xml", "", ""); code != http.StatusNotFound {
		t.Errorf("a dry run wrote a draft: status=%d", code)
	}
}

func TestCopyApplicationRefusals(t *testing.T) {
	ts := newTestServer(t)
	src := seedAntrag(t, ts)
	for _, tc := range []struct {
		name, app, body string
		want            int
	}{
		{"no name", src, `{}`, http.StatusBadRequest},
		{"blank name", src, `{"name":"  "}`, http.StatusBadRequest},
		{"not JSON", src, `name=x`, http.StatusBadRequest},
		{"suffix with a space", src, `{"name":"X","idSuffix":"_a b"}`, http.StatusBadRequest},
		{"suffix with a quote", src, `{"name":"X","idSuffix":"_a\""}`, http.StatusBadRequest},
		{"unknown application", "nope", `{"name":"X"}`, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if code, _, raw := copyApp(t, ts, tc.app, tc.body); code != tc.want {
				t.Errorf("status=%d body=%s, want %d", code, raw, tc.want)
			}
		})
	}
}

func TestCopyApplicationRefusesTheSystemApplication(t *testing.T) {
	ts := newTestServerWith(t, api.WithSystemProcesses())
	_, body := doReq(t, ts, http.MethodGet, "/api/v1/applications", "", "")
	var apps []struct {
		ID        string `json:"id"`
		Protected bool   `json:"protected"`
	}
	if err := json.Unmarshal(body, &apps); err != nil {
		t.Fatalf("decode applications: %v (%s)", err, body)
	}
	sys := ""
	for _, a := range apps {
		if a.Protected {
			sys = a.ID
		}
	}
	if sys == "" {
		t.Fatalf("no protected system application in %s", body)
	}
	if code, _, raw := copyApp(t, ts, sys, `{"name":"System Kopie"}`); code != http.StatusForbidden {
		t.Errorf("copy of the system application status=%d body=%s, want 403", code, raw)
	}
}

func TestCopyApplicationNeedsToSeeTheSource(t *testing.T) {
	ts, _ := newAuthServer(t, "admin", "password1")
	admin := newClient(t)
	if login(t, admin, ts, "admin", "password1") != http.StatusOK {
		t.Fatal("admin login failed")
	}
	for _, u := range []string{"alice", "bob"} {
		if code, b := cReq(t, admin, ts, "POST", "/api/v1/users", `{"username":"`+u+`","password":"password1","roles":["modeler"]}`); code != http.StatusCreated {
			t.Fatalf("create %s: %d (%s)", u, code, b)
		}
	}
	alice, bob := newClient(t), newClient(t)
	if login(t, alice, ts, "alice", "password1") != http.StatusOK || login(t, bob, ts, "bob", "password1") != http.StatusOK {
		t.Fatal("login failed")
	}
	_, body := cReq(t, alice, ts, "POST", "/api/v1/applications", `{"name":"Geheim"}`)
	src := idOf(t, body)

	// Bob has no role on Alice's private application: it does not exist for him.
	if code, b := cReq(t, bob, ts, "POST", "/api/v1/applications/"+src+"/copy", `{"name":"Meins"}`); code != http.StatusNotFound {
		t.Fatalf("bob's copy status=%d body=%s, want 404", code, b)
	}
	// Alice copies her own; the copy is hers and private, like any new application.
	code, b := cReq(t, alice, ts, "POST", "/api/v1/applications/"+src+"/copy", `{"name":"Geheim Kopie"}`)
	if code != http.StatusOK {
		t.Fatalf("alice's copy status=%d body=%s", code, b)
	}
	var res copyResult
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatalf("decode: %v (%s)", err, b)
	}
	_, list := cReq(t, bob, ts, "GET", "/api/v1/applications", "")
	if strings.Contains(string(list), res.ApplicationID) {
		t.Error("the copy is visible to somebody without a role on it")
	}
	_, list = cReq(t, alice, ts, "GET", "/api/v1/applications", "")
	if !strings.Contains(string(list), `"name":"Geheim Kopie"`) {
		t.Errorf("alice does not see her copy: %s", list)
	}
}
