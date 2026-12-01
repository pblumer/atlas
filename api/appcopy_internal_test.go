package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/capability"
)

// The pure halves of copying an application (ADR-draft-application-copy): which ids
// the copy takes, and how its processes and its tree are rewritten to them.

func TestRewriteCopyBPMN(t *testing.T) {
	in := `<?xml version="1.0"?>
<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" xmlns:bpmndi="http://www.omg.org/spec/BPMN/20100524/DI">
  <collaboration id="c">
    <participant id="pool_a" processRef='a'/>
    <participant id="pool_ext" processRef="external"/>
  </collaboration>
  <process id="a" isExecutable="true">
    <userTask id="t"><extensionElements><zeebe:formDefinition formId="f1"/></extensionElements></userTask>
    <userTask id="u"><extensionElements><zeebe:formDefinition formId="other-form"/></extensionElements></userTask>
    <callActivity id="b"><extensionElements><zeebe:calledElement processId="b"/></extensionElements></callActivity>
    <callActivity id="x"><extensionElements><zeebe:calledElement processId="elsewhere"/></extensionElements></callActivity>
    <callActivity id="dyn"><extensionElements><zeebe:calledElement processId="= target"/></extensionElements></callActivity>
    <sequenceFlow id="s" sourceRef="t" targetRef="b">
      <conditionExpression>= n &gt; 1</conditionExpression>
    </sequenceFlow>
    <scriptTask id="sc"><script><![CDATA[ if (a<b) { x = '<process id="a">' } ]]></script></scriptTask>
    <!-- <process id="a"> in a comment stays -->
    <serviceTask id="io"><extensionElements><zeebe:ioMapping><zeebe:input source="= a > b" target="a"/></zeebe:ioMapping></extensionElements></serviceTask>
  </process>
  <bpmndi:BPMNDiagram id="d"><bpmndi:BPMNPlane id="p" bpmnElement="a"><bpmndi:BPMNShape id="sh" bpmnElement="b"/></bpmndi:BPMNPlane></bpmndi:BPMNDiagram>
</definitions>`
	procs := map[string]string{"a": "a_copy", "b": "b_copy"}
	forms := map[string]string{"f1": "f1_copy"}
	out, err := rewriteCopyBPMN([]byte(in), procs, forms)
	if err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	got := string(out)
	for _, s := range []string{
		`<process id="a_copy" isExecutable="true">`,
		`processRef='a_copy'`,
		`processRef="external"`,
		`formId="f1_copy"`,
		`formId="other-form"`,
		`processId="b_copy"`,
		`processId="elsewhere"`,
		`processId="= target"`,
		`<bpmndi:BPMNPlane id="p" bpmnElement="a_copy">`,
		// An element whose id equals a process id of another document is an element,
		// not that process: it, and what points at it, stay.
		`<callActivity id="b">`,
		`targetRef="b"`,
		`bpmnElement="b"/>`,
		`x = '<process id="a">'`,
		`<!-- <process id="a"> in a comment stays -->`,
		`source="= a > b"`,
		`= n &gt; 1`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("rewritten document lacks %s:\n%s", s, got)
		}
	}
	// Nothing but the rewritten values changed.
	undo := strings.NewReplacer(`"a_copy"`, `"a"`, `'a_copy'`, `'a'`, `"b_copy"`, `"b"`, `"f1_copy"`, `"f1"`).Replace(got)
	if undo != in {
		t.Errorf("the rewrite changed more than the mapped values:\n%s", got)
	}

	if _, err := rewriteCopyBPMN([]byte(`<definitions><process id="a">`), procs, forms); err == nil {
		t.Error("a document that is not well-formed was rewritten")
	}
}

func TestProcessIDsOf(t *testing.T) {
	ids, err := processIDsOf([]byte(`<bpmn:definitions xmlns:bpmn="x"><bpmn:process id="p1"/><bpmn:process id='p2'><bpmn:subProcess id="s"/></bpmn:process></bpmn:definitions>`))
	if err != nil {
		t.Fatalf("processIDsOf: %v", err)
	}
	if strings.Join(ids, ",") != "p1,p2" {
		t.Errorf("ids = %v, want p1,p2", ids)
	}
	if _, err := processIDsOf([]byte(`<definitions>`)); err == nil {
		t.Error("a document that is not well-formed yielded ids")
	}
}

func TestPlanCopyIDs(t *testing.T) {
	n := 0
	mint := func() (string, error) { n++; return fmt.Sprintf("new%d", n), nil }
	taken := copyTaken{
		processes: map[string]bool{"a": true, "b": true, "a_copy": true},
		forms:     map[string]bool{"f": true},
		decisions: map[string]bool{"d": true},
	}

	ids, err := planCopyIDs([]string{"a", "b"}, []string{"f"}, []string{"d"}, taken, "", mint)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	// _copy is taken for a, so every id moves to the first suffix free for all of them.
	if ids.processes["a"] != "a_copy2" || ids.processes["b"] != "b_copy2" || ids.forms["f"] != "f_copy2" {
		t.Errorf("ids = %+v, want the _copy2 suffix throughout", ids)
	}
	if ids.decisions["d"] != "new1" {
		t.Errorf("decision ids = %v, want a minted one", ids.decisions)
	}

	// A chosen suffix is the suffix: taken, it is refused rather than changed.
	_, err = planCopyIDs([]string{"a"}, nil, nil, taken, "_copy", mint)
	var refusal sourceRefusal
	if !errors.As(err, &refusal) || refusal.status != http.StatusConflict || !strings.Contains(refusal.msg, "process:a_copy") {
		t.Errorf("err = %v, want a 409 naming process:a_copy", err)
	}

	// A minted decision id that is taken is minted again.
	seq := []string{"d", "fresh"}
	again := func() (string, error) { s := seq[0]; seq = seq[1:]; return s, nil }
	ids, err = planCopyIDs(nil, nil, []string{"d"}, taken, "", again)
	if err != nil || ids.decisions["d"] != "fresh" {
		t.Errorf("decision ids = %v, err = %v, want a second mint", ids.decisions, err)
	}

	// Nothing free within the bound is a refusal, not a loop.
	full := copyTaken{processes: map[string]bool{"a_copy": true}}
	for i := 2; i <= maxCopySuffix; i++ {
		full.processes[fmt.Sprintf("a_copy%d", i)] = true
	}
	if _, err := planCopyIDs([]string{"a"}, nil, nil, full, "", mint); !errors.As(err, &refusal) || refusal.status != http.StatusConflict {
		t.Errorf("err = %v, want a 409 when no suffix is free", err)
	}
	if _, err := planCopyIDs(nil, nil, []string{"d"}, taken, "", func() (string, error) { return "", errors.New("no entropy") }); err == nil {
		t.Error("a failing mint was not reported")
	}
}

func TestValidCopySuffix(t *testing.T) {
	for s, want := range map[string]bool{
		"_copy": true, "-v2": true, ".x": true, "_Schulung_2": true,
		"": false, "_a b": false, `_a"`: false, "_ä": false, "/x": false, strings.Repeat("x", 41): false,
	} {
		if got := validCopySuffix(s); got != want {
			t.Errorf("validCopySuffix(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestCopySourceTree(t *testing.T) {
	app := project{ID: "app1", Name: "Antrag", Key: "antrag"}
	files, err := buildSourceTree(app,
		[]draft{{ProcessID: "antrag", Name: "Antrag", XML: `<definitions><process id="antrag"><userTask id="t"><extensionElements><formDefinition formId="f"/></extensionElements></userTask></process></definitions>`}},
		[]form{{ID: "f", Name: "Formular", Schema: `{"components":[]}`}},
		[]dmnRef{{ID: "d1", Name: "Freigabe", ModelRef: "freigabe"}},
		map[string][]byte{"freigabe": []byte("<definitions/>")},
		[]heldConstant{{Name: "LIMIT", Type: "number", Value: "5"}},
	)
	if err != nil {
		t.Fatalf("buildSourceTree: %v", err)
	}
	files, err = addSourceArchitecture(files, sourceArchitectureRecords{
		realizations: &capability.ApplicationRealizations{ApplicationID: "app1", ApplicationKey: "antrag", Realizations: []capability.BundledRealization{
			{Capability: "antragswesen", Kind: "process", ProcessID: "antrag"},
			{Capability: "antragswesen", Kind: "worker", WorkerRef: "mail"},
		}},
		capabilities: []capability.Capability{{Key: "antragswesen", Name: "Antragswesen"}},
	})
	if err != nil {
		t.Fatalf("addSourceArchitecture: %v", err)
	}

	ids := copyIDs{
		processes: map[string]string{"antrag": "antrag_copy"},
		forms:     map[string]string{"f": "f_copy"},
		decisions: map[string]string{"d1": "d9"},
	}
	out, shared, err := copySourceTree(files, "Antrag Test", ids)
	if err != nil {
		t.Fatalf("copySourceTree: %v", err)
	}
	man, byPath, err := parseSourceTree(out)
	if err != nil {
		t.Fatalf("parseSourceTree: %v", err)
	}
	if man.Name != "Antrag Test" {
		t.Errorf("name = %q", man.Name)
	}
	if len(man.Processes) != 1 || man.Processes[0].ID != "antrag_copy" ||
		!strings.Contains(string(byPath[man.Processes[0].Path]), `<process id="antrag_copy">`) ||
		!strings.Contains(string(byPath[man.Processes[0].Path]), `formId="f_copy"`) {
		t.Errorf("processes = %+v, %s", man.Processes, byPath[man.Processes[0].Path])
	}
	if len(man.Forms) != 1 || man.Forms[0].ID != "f_copy" {
		t.Errorf("forms = %+v", man.Forms)
	}
	// The decision is a reference alone: the model stays where it is, shared.
	if len(man.Decisions) != 1 || man.Decisions[0].ID != "d9" || man.Decisions[0].ModelRef != "freigabe" || man.Decisions[0].Path != "" {
		t.Errorf("decisions = %+v", man.Decisions)
	}
	for p := range byPath {
		if strings.HasSuffix(p, ".dmn") {
			t.Errorf("the copy's tree still carries the model file %s", p)
		}
	}
	if len(shared) != 1 || shared[0] != "freigabe" {
		t.Errorf("shared models = %v", shared)
	}
	if consts, err := treeConstants(man, byPath); err != nil || len(consts) != 1 || consts[0].Name != "LIMIT" {
		t.Errorf("constants = %v, %v", consts, err)
	}
	// Realizations follow the processes; the copy proposes nothing to the map.
	parsed, err := treeArchitecture(man, byPath)
	if err != nil || parsed.arch == nil {
		t.Fatalf("architecture = %+v, %v", parsed, err)
	}
	if len(parsed.arch.Capabilities) != 0 || len(parsed.arch.ValueStreams) != 0 {
		t.Errorf("the copy proposes %v / %v", parsed.arch.Capabilities, parsed.arch.ValueStreams)
	}
	got := map[string]bool{}
	for _, r := range parsed.arch.Realizations {
		got[r.Kind+":"+r.ProcessID+r.WorkerRef] = true
	}
	if !got["process:antrag_copy"] || !got["worker:mail"] || len(got) != 2 {
		t.Errorf("realizations = %+v", parsed.arch.Realizations)
	}

	if _, _, err := copySourceTree(nil, "x", ids); err == nil {
		t.Error("a tree without a manifest was copied")
	}
}

// TestCopySourceTreeRefusesWhatItCannotMap: a tree whose manifest is unreadable, or
// names an artifact the mapping has no id for, is refused rather than half copied.
func TestCopySourceTreeRefusesWhatItCannotMap(t *testing.T) {
	manifest := func(m sourceManifest) []sourceFile {
		m.FormatVersion, m.Key, m.Name = sourceFormatVersionReferencesOnly, "k", "n"
		data, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return []sourceFile{{Path: manifestPath, Data: data}, {Path: "p.bpmn", Data: []byte(`<definitions><process id="p"/></definitions>`)},
			{Path: "bad.bpmn", Data: []byte(`<definitions>`)}, {Path: "arch.json", Data: []byte(`{`)}}
	}
	ids := copyIDs{processes: map[string]string{"p": "p_copy", "bad": "bad_copy"}, forms: map[string]string{}, decisions: map[string]string{}}
	for name, files := range map[string][]sourceFile{
		"unreadable manifest":     {{Path: manifestPath, Data: []byte(`{`)}},
		"unmapped process":        manifest(sourceManifest{Processes: []sourceProcess{{ID: "q", Path: "p.bpmn"}}}),
		"malformed process":       manifest(sourceManifest{Processes: []sourceProcess{{ID: "bad", Path: "bad.bpmn"}}}),
		"unmapped form":           manifest(sourceManifest{Forms: []sourceForm{{ID: "f", Path: "p.bpmn"}}}),
		"unmapped decision":       manifest(sourceManifest{Decisions: []sourceDecision{{ID: "d", ModelRef: "m"}}}),
		"unreadable architecture": manifest(sourceManifest{Architecture: "arch.json"}),
	} {
		if _, _, err := copySourceTree(files, "Kopie", ids); err == nil {
			t.Errorf("%s: copied", name)
		}
	}
}

// TestCopyIDsClashNamesEveryKind: the re-check under the writer names a taken
// decision id as it names a process or a form.
func TestCopyIDsClashNamesEveryKind(t *testing.T) {
	ids := copyIDs{processes: map[string]string{"a": "a1"}, forms: map[string]string{"f": "f1"}, decisions: map[string]string{"d": "d1"}}
	got := ids.clashes(copyTaken{processes: map[string]bool{"a1": true}, forms: map[string]bool{"f1": true}, decisions: map[string]bool{"d1": true}})
	if strings.Join(got, ",") != "decision:d1,form:f1,process:a1" {
		t.Errorf("clashes = %v", got)
	}
	// A mint that only ever yields taken ids gives up instead of looping.
	if _, err := planCopyIDs(nil, nil, []string{"d"}, copyTaken{decisions: map[string]bool{"d1": true}}, "", func() (string, error) { return "d1", nil }); err == nil {
		t.Error("a mint that never finds a free id was not reported")
	}
}

func TestWriteCopyError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
		body string
	}{
		{sourceRefusal{http.StatusConflict, "taken"}, http.StatusConflict, "taken"},
		{sourceUndecided{refs: []string{"process:x"}}, http.StatusConflict, `"undecided":["process:x"]`},
		{errors.New("disk full"), http.StatusInternalServerError, "copy application: disk full"},
	} {
		rec := httptest.NewRecorder()
		writeCopyError(rec, tc.err)
		if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%v: status=%d body=%s, want %d with %s", tc.err, rec.Code, rec.Body.String(), tc.want, tc.body)
		}
	}
}

// corruptRecord files an undecodable record in a store, so its next LoadAll fails.
func corruptRecord(t *testing.T, store interface{ FileFor(string) string }) {
	t.Helper()
	if err := os.WriteFile(store.FileFor("corrupt"), []byte("{"), 0o600); err != nil {
		t.Fatalf("write corrupt record: %v", err)
	}
}

func TestCopyTakenOnLoopReportsAnUnreadableStore(t *testing.T) {
	for name, corrupt := range map[string]func(s *Server){
		"drafts":  func(s *Server) { corruptRecord(t, s.drafts) },
		"forms":   func(s *Server) { corruptRecord(t, s.forms) },
		"dmnrefs": func(s *Server) { corruptRecord(t, s.dmnrefs) },
	} {
		s := storesFor(t)
		corrupt(s)
		if _, err := s.copyTakenOnLoop(); err == nil {
			t.Errorf("%s: an unreadable store was not reported", name)
		}
	}
}

// TestCopyApplicationHandlerFailures drives the handler's refusals that only a
// white-box test can provoke: a body that cannot be read, a draft that is not
// well-formed BPMN, a store that cannot be read.
func TestCopyApplicationHandlerFailures(t *testing.T) {
	srv := newServerForErrors(t)
	h := srv.Handler()
	serve := func(body io.Reader, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, body))
		return rec
	}
	if rec := serve(errReader{}, "/api/v1/applications/app/copy"); rec.Code != http.StatusBadRequest {
		t.Errorf("unreadable body: status=%d, want 400", rec.Code)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/applications", strings.NewReader(`{"name":"Kaputt"}`)))
	var app struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &app); err != nil || app.ID == "" {
		t.Fatalf("create application: %d %s", rec.Code, rec.Body.String())
	}
	copyPath := "/api/v1/applications/" + app.ID + "/copy"

	var saveErr error
	srv.do(func() {
		saveErr = srv.drafts.Save(draft{ProcessID: "kaputt", Name: "Kaputt", ProjectID: app.ID, XML: `<definitions><process id="kaputt">`})
	})
	if saveErr != nil {
		t.Fatalf("save draft: %v", saveErr)
	}
	if rec := serve(strings.NewReader(`{"name":"Kopie"}`), copyPath); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "kaputt") {
		t.Errorf("malformed draft: status=%d body=%s, want 422 naming it", rec.Code, rec.Body.String())
	}

	corruptRecord(t, srv.drafts)
	if rec := serve(strings.NewReader(`{"name":"Kopie"}`), copyPath); rec.Code != http.StatusInternalServerError {
		t.Errorf("unreadable drafts: status=%d body=%s, want 500", rec.Code, rec.Body.String())
	}
}

// TestPrepareCopyTreeHoldsTheCopyToTheImportsChecks: a rewritten tree that an import
// would refuse is refused here too, before anything is written.
func TestPrepareCopyTreeHoldsTheCopyToTheImportsChecks(t *testing.T) {
	ids := copyIDs{processes: map[string]string{"p": "p_copy"}, forms: map[string]string{}, decisions: map[string]string{}}
	if _, err := prepareCopyTree(nil, "Kopie", ids); err == nil {
		t.Error("a tree without a manifest was prepared")
	}
	// The manifest names a process file the tree does not carry.
	data, err := json.Marshal(sourceManifest{FormatVersion: sourceFormatVersionReferencesOnly, Key: "k", Name: "n",
		Processes: []sourceProcess{{ID: "p", Path: "missing.bpmn"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prepareCopyTree([]sourceFile{{Path: manifestPath, Data: data}}, "Kopie", ids); err == nil {
		t.Error("a tree naming a file it does not carry was prepared")
	}
}
