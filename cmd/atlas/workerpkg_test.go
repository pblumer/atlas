package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mailBPMN sends a mail through the Worker named Postausgang.
const mailBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:atlas="http://atlas/schema/1.0">
  <process id="PROCESS" name="Melden" isExecutable="true">
    <startEvent id="s"/>
    <serviceTask id="notify">
      <extensionElements><atlas:mailConnector connector="Postausgang" to="a@b.ch" subject="hi" body="hi"/></extensionElements>
    </serviceTask>
    <endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="notify"/>
    <sequenceFlow id="f2" sourceRef="notify" targetRef="e"/>
  </process>
</definitions>`

// mailApplication creates an application whose one process sends through Postausgang.
func mailApplication(t *testing.T, ts *httptest.Server, name, processID string) {
	t.Helper()
	id := createdApp(t, ts, name)
	xml := strings.Replace(mailBPMN, "PROCESS", processID, 1)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/drafts?projectId="+id, strings.NewReader(xml))
	req.Header.Set("Content-Type", "application/xml")
	resp, err := ts.Client().Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("save draft: %v %v", resp, err)
	}
	_ = resp.Body.Close()
}

// configuredWorker reads the Worker of a name on a server, nil when there is none.
func configuredWorker(t *testing.T, ts *httptest.Server, name string) map[string]any {
	t.Helper()
	_, raw := apiCall(t, ts, http.MethodGet, "/api/v1/configured-workers", "")
	var list []map[string]any
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("list workers: %v %s", err, raw)
	}
	for _, w := range list {
		if w["name"] == name {
			return w
		}
	}
	return nil
}

// TestThePackageCarriesTheWorkersItsProcessesName: the export writes worker.json with
// the Worker the process names, the import creates it switched off on a target that
// lacks it, and a second import that finds it edited there in a way the package also
// moved stops before the first write and names the ref that decides it.
func TestThePackageCarriesTheWorkersItsProcessesName(t *testing.T) {
	src, _ := liveServer(t)
	mailApplication(t, src, "Melden", "melden")
	if code, raw := apiCall(t, src, http.MethodPost, "/api/v1/configured-workers",
		`{"name":"Postausgang","kind":"mail","provider":"preview","sender":"atlas@dev.example"}`); code != http.StatusOK {
		t.Fatalf("create worker = %d %s", code, raw)
	}
	dir := filepath.Join(t.TempDir(), "paket")
	var out bytes.Buffer
	if err := runExport([]string{"--server", src.URL, "--application", "Melden", dir}, &out); err != nil {
		t.Fatalf("export: %v\n%s", err, out.String())
	}
	got := readPackage(t, dir)
	if !strings.Contains(got[packageWorkers], `"Postausgang"`) || strings.Contains(got[packageWorkers], `"id"`) {
		t.Fatalf("%s = %s", packageWorkers, got[packageWorkers])
	}
	if !strings.Contains(out.String(), "workers: Postausgang in worker.json") || strings.Contains(out.String(), `worker "Postausgang" (mail)`) {
		t.Errorf("export output:\n%s", out.String())
	}

	dst, _ := liveServer(t)
	out.Reset()
	if err := runImport([]string{"--server", dst.URL, "--dry-run", dir}, &out); err != nil {
		t.Fatalf("dry run: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "workers:\nplan: 1 new") || configuredWorker(t, dst, "Postausgang") != nil {
		t.Fatalf("dry run output:\n%s", out.String())
	}
	out.Reset()
	if err := runImport([]string{"--server", dst.URL, dir}, &out); err != nil {
		t.Fatalf("import: %v\n%s", err, out.String())
	}
	w := configuredWorker(t, dst, "Postausgang")
	if w == nil || w["enabled"] != false || w["sender"] != "atlas@dev.example" {
		t.Fatalf("worker on the target = %v", w)
	}
	if !strings.Contains(out.String(), "workers created, switched off: Postausgang") {
		t.Errorf("import output:\n%s", out.String())
	}

	// Edited on the target, moved in the package: decided, or nothing is written.
	if code, raw := apiCall(t, dst, http.MethodPatch, "/api/v1/configured-workers/"+w["id"].(string), `{"sender":"atlas@int.example"}`); code != http.StatusOK {
		t.Fatalf("edit = %d %s", code, raw)
	}
	moved := strings.Replace(got[packageWorkers], "atlas@dev.example", "noreply@dev.example", 1)
	if err := os.WriteFile(filepath.Join(dir, packageWorkers), []byte(moved), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	err := runImport([]string{"--server", dst.URL, dir}, &out)
	if err == nil || !strings.Contains(err.Error(), "worker:Postausgang") {
		t.Fatalf("undecided import: %v\n%s", err, out.String())
	}
	if w := configuredWorker(t, dst, "Postausgang"); w["sender"] != "atlas@int.example" {
		t.Fatalf("an undecided import wrote the worker: %v", w)
	}
	out.Reset()
	if err := runImport([]string{"--server", dst.URL, "--overwrite", "worker:Postausgang", dir}, &out); err != nil {
		t.Fatalf("decided import: %v\n%s", err, out.String())
	}
	if w := configuredWorker(t, dst, "Postausgang"); w["sender"] != "noreply@dev.example" || w["enabled"] != false {
		t.Fatalf("the overwritten worker = %v", w)
	}
}

// TestASetCarriesItsWorkersOnceAtTheRoot: two applications naming the same Worker
// carry it once, beside the folders, and a folder that carries one itself is refused
// before anything is written.
func TestASetCarriesItsWorkersOnceAtTheRoot(t *testing.T) {
	src, _ := liveServer(t)
	mailApplication(t, src, "Melden", "melden")
	mailApplication(t, src, "Erinnern", "erinnern")
	if code, raw := apiCall(t, src, http.MethodPost, "/api/v1/configured-workers",
		`{"name":"Postausgang","kind":"mail","provider":"preview","sender":"atlas@dev.example"}`); code != http.StatusOK {
		t.Fatalf("create worker = %d %s", code, raw)
	}
	dir := filepath.Join(t.TempDir(), "satz")
	var out bytes.Buffer
	if err := runExport([]string{"--server", src.URL, "--application", "Melden", "--application", "Erinnern", dir}, &out); err != nil {
		t.Fatalf("export: %v\n%s", err, out.String())
	}
	got := readPackage(t, dir)
	if strings.Count(got[packageWorkers], `"Postausgang"`) != 1 {
		t.Fatalf("root %s = %s", packageWorkers, got[packageWorkers])
	}
	for p := range got {
		if strings.HasSuffix(p, "/"+packageWorkers) {
			t.Fatalf("a folder carries %s", p)
		}
	}
	dst, _ := liveServer(t)
	out.Reset()
	if err := runImport([]string{"--server", dst.URL, dir}, &out); err != nil {
		t.Fatalf("import: %v\n%s", err, out.String())
	}
	if w := configuredWorker(t, dst, "Postausgang"); w == nil || w["enabled"] != false {
		t.Fatalf("worker on the target = %v", w)
	}

	// A folder with its own worker.json is not how a set is written.
	var folder string
	for p := range got {
		if strings.HasSuffix(p, "/atlas.json") {
			folder = filepath.Dir(filepath.Join(dir, filepath.FromSlash(p)))
			break
		}
	}
	writeFile(t, folder, packageWorkers, got[packageWorkers])
	third, _ := liveServer(t)
	out.Reset()
	if err := runImport([]string{"--server", third.URL, dir}, &out); err == nil || !strings.Contains(err.Error(), "in a set the workers lie beside the folders") {
		t.Fatalf("a folder with workers: %v", err)
	}
	if configuredWorker(t, third, "Postausgang") != nil {
		t.Fatal("a refused set wrote a worker")
	}
}
