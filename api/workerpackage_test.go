package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A package carries the configured Workers its processes name (ADR-draft-package-
// carries-workers): what is configuration travels, the secret never does, a Worker
// the target lacks is created switched off, and one the target holds otherwise is
// replaced only when the caller says so.

type workerPkg struct {
	FormatVersion int `json:"formatVersion"`
	Workers       []struct {
		Name           string `json:"name"`
		Kind           string `json:"kind"`
		Endpoint       string `json:"endpoint"`
		CredentialsRef string `json:"credentialsRef"`
		Provider       string `json:"provider"`
		Sender         string `json:"sender"`
	} `json:"workers"`
	Missing  []string `json:"missing"`
	Withheld []string `json:"withheld"`
}

type workerImport struct {
	DryRun    bool `json:"dryRun"`
	Artifacts []struct {
		Ref     string `json:"ref"`
		Status  string `json:"status"`
		Outcome string `json:"outcome"`
		Detail  string `json:"detail"`
	} `json:"artifacts"`
	Created            []string `json:"created"`
	Updated            []string `json:"updated"`
	MissingCredentials []string `json:"missingCredentials"`
	Undecided          []string `json:"undecided"`
}

func (w workerImport) of(ref string) string {
	for _, a := range w.Artifacts {
		if a.Ref == ref {
			return a.Status + "/" + a.Outcome
		}
	}
	return ""
}

func importWorkers(t *testing.T, ts *httptest.Server, doc, query string) (int, workerImport) {
	t.Helper()
	code, body := doReq(t, ts, http.MethodPost, "/api/v1/configured-workers/import"+query, doc, "application/json")
	var out workerImport
	if code == http.StatusConflict {
		var wrap struct {
			Undecided []string     `json:"undecided"`
			Plan      workerImport `json:"plan"`
		}
		_ = json.Unmarshal(body, &wrap)
		out = wrap.Plan
		out.Undecided = wrap.Undecided
		return code, out
	}
	if err := json.Unmarshal(body, &out); err != nil && code == http.StatusOK {
		t.Fatalf("decode %s: %v", body, err)
	}
	if code != http.StatusOK {
		t.Logf("import answered %d %s", code, body)
	}
	return code, out
}

func workerByName(t *testing.T, ts *httptest.Server, name string) map[string]any {
	t.Helper()
	_, body := doReq(t, ts, http.MethodGet, "/api/v1/configured-workers", "", "")
	var list []map[string]any
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("list workers: %v %s", err, body)
	}
	for _, w := range list {
		if w["name"] == name {
			return w
		}
	}
	return nil
}

func TestAPackageCarriesTheWorkersAndNeverTheirSecret(t *testing.T) {
	src := newTestServer(t)
	for _, w := range []string{
		`{"name":"post","kind":"mail","endpoint":"dev.example:25","credentialsRef":"post-secret","provider":"smtp","sender":"atlas@dev.example"}`,
		`{"name":"tickets","kind":"jira","endpoint":"https://jira.dev.example","credentialsRef":"jira-bundle"}`,
	} {
		if code, b := doReq(t, src, http.MethodPost, "/api/v1/configured-workers", w, "application/json"); code != http.StatusOK {
			t.Fatalf("create worker: %d %s", code, b)
		}
	}
	if code, b := doReq(t, src, http.MethodPut, "/api/v1/secrets/post-secret", `{"value":"geheim-123"}`, "application/json"); code >= 300 {
		t.Logf("vault put answered %d %s (the test does not need it to succeed)", code, b)
	}

	code, body := doReq(t, src, http.MethodGet, "/api/v1/configured-workers/export?name=post&name=gibts-nicht", "", "")
	if code != http.StatusOK {
		t.Fatalf("export: %d %s", code, body)
	}
	if strings.Contains(string(body), "geheim-123") || strings.Contains(string(body), `"id"`) || strings.Contains(string(body), "ownerId") {
		t.Fatalf("the export carries what is this installation's: %s", body)
	}
	var pkg workerPkg
	if err := json.Unmarshal(body, &pkg); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if pkg.FormatVersion != 1 || len(pkg.Workers) != 1 || pkg.Workers[0].Name != "post" ||
		pkg.Workers[0].CredentialsRef != "post-secret" || pkg.Workers[0].Sender != "atlas@dev.example" {
		t.Fatalf("package = %+v", pkg)
	}
	if len(pkg.Missing) != 1 || pkg.Missing[0] != "gibts-nicht" {
		t.Fatalf("missing = %v", pkg.Missing)
	}

	// On an empty target the Worker is new: created, switched off, and its secret
	// named as one the target still has to store.
	dst := newTestServer(t)
	code, plan := importWorkers(t, dst, string(body), "?dryRun=true")
	if code != http.StatusOK || !plan.DryRun || plan.of("worker:post") != "new/created" || workerByName(t, dst, "post") != nil {
		t.Fatalf("dry run: %d %+v", code, plan)
	}
	code, done := importWorkers(t, dst, string(body), "")
	if code != http.StatusOK || len(done.Created) != 1 {
		t.Fatalf("import: %d %+v", code, done)
	}
	w := workerByName(t, dst, "post")
	if w == nil || w["enabled"] != false || w["endpoint"] != "dev.example:25" || w["credentialsRef"] != "post-secret" {
		t.Fatalf("created worker = %v", w)
	}
	if len(done.MissingCredentials) != 1 || done.MissingCredentials[0] != "post" {
		t.Fatalf("missing credentials = %v", done.MissingCredentials)
	}

	// Run again, nothing changes.
	if code, again := importWorkers(t, dst, string(body), ""); code != http.StatusOK || again.of("worker:post") != "unchanged/unchanged" || len(again.Created)+len(again.Updated) != 0 {
		t.Fatalf("the same import twice: %d %+v", code, again)
	}

	// The target points the Worker at its own system; the package still carries DEV's.
	// That is work done here, kept without a question.
	id, _ := w["id"].(string)
	if code, b := doReq(t, dst, http.MethodPatch, "/api/v1/configured-workers/"+id, `{"endpoint":"int.example:25"}`, "application/json"); code != http.StatusOK {
		t.Fatalf("edit on the target: %d %s", code, b)
	}
	if code, ahead := importWorkers(t, dst, string(body), ""); code != http.StatusOK || ahead.of("worker:post") != "ahead/kept" {
		t.Fatalf("edited here: %d %+v", code, ahead)
	}
	if got := workerByName(t, dst, "post"); got["endpoint"] != "int.example:25" {
		t.Fatalf("the import wrote over the target's endpoint: %v", got)
	}

	// Both moved: the import stops and asks, and writes only what it is told.
	moved := strings.Replace(string(body), "atlas@dev.example", "noreply@dev.example", 1)
	code, asked := importWorkers(t, dst, moved, "")
	if code != http.StatusConflict || len(asked.Undecided) != 1 || asked.Undecided[0] != "worker:post" {
		t.Fatalf("both moved: %d %+v", code, asked)
	}
	if code, kept := importWorkers(t, dst, moved, "?keep=worker:post"); code != http.StatusOK || kept.of("worker:post") != "changed/kept" {
		t.Fatalf("keep: %d %+v", code, kept)
	}
	// Keeping settles it: the kept version is what the next import compares with, so
	// replacing it later is a decision about a Worker edited here.
	code, over := importWorkers(t, dst, moved, "?overwrite=worker:post")
	if code != http.StatusOK || over.of("worker:post") != "ahead/updated" {
		t.Fatalf("overwrite: %d %+v", code, over)
	}
	got := workerByName(t, dst, "post")
	if got["sender"] != "noreply@dev.example" || got["id"] != id || got["enabled"] != false {
		t.Fatalf("overwritten worker = %v", got)
	}
}

func TestAWorkerImportThatCannotHoldIsRefused(t *testing.T) {
	ts := newTestServer(t)
	for name, doc := range map[string]string{
		"not json":       `{`,
		"other version":  `{"formatVersion":9,"workers":[]}`,
		"no name":        `{"formatVersion":1,"workers":[{"kind":"mail"}]}`,
		"twice":          `{"formatVersion":1,"workers":[{"name":"a","kind":"jira","endpoint":"https://a","credentialsRef":"j"},{"name":"A","kind":"jira","endpoint":"https://a","credentialsRef":"j"}]}`,
		"invalid worker": `{"formatVersion":1,"workers":[{"name":"a","kind":"jira","endpoint":"https://a"}]}`,
		"unknown kind":   `{"formatVersion":1,"workers":[{"name":"a","kind":"telepathie"}]}`,
		"reserved ref":   `{"formatVersion":1,"workers":[{"name":"a","kind":"jira","endpoint":"https://a","credentialsRef":"atlas:connection-credential:x"}]}`,
		"unknown fields": `{"formatVersion":1,"workers":[{"name":"a","kind":"jira","endpoint":"https://a","secret":"x"}]}`,
	} {
		if code, _ := doReq(t, ts, http.MethodPost, "/api/v1/configured-workers/import", doc, "application/json"); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	// A Worker of the same name and another type is never turned into the other type.
	if code, b := doReq(t, ts, http.MethodPost, "/api/v1/configured-workers", `{"name":"x","kind":"jira","endpoint":"https://j","credentialsRef":"j"}`, "application/json"); code != http.StatusOK {
		t.Fatalf("create: %d %s", code, b)
	}
	code, plan := importWorkers(t, ts, `{"formatVersion":1,"workers":[{"name":"x","kind":"mail","provider":"preview","sender":"a@b.ch"}]}`, "?overwrite=*")
	if code != http.StatusOK || plan.of("worker:x") != "changed/kept" {
		t.Fatalf("other type: %d %+v", code, plan)
	}
	if w := workerByName(t, ts, "x"); w["kind"] != "jira" {
		t.Fatalf("worker = %v", w)
	}
}

// TestADatabaseWorkerTravelsWithoutItsConnectionString: a SQL Worker's credential is
// its whole connection string, kept under a vault entry named after the record. The
// package names that entry by role, and the target names it after the Worker it
// creates there and says the string has to be stored.
func TestADatabaseWorkerTravelsWithoutItsConnectionString(t *testing.T) {
	src := newTestServer(t)
	if code, b := doReq(t, src, http.MethodPost, "/api/v1/configured-workers",
		`{"name":"warehouse","kind":"postgres","connectionString":"postgres://u:secret@db.example/w"}`, "application/json"); code != http.StatusOK {
		t.Fatalf("create: %d %s", code, b)
	}
	code, body := doReq(t, src, http.MethodGet, "/api/v1/configured-workers/export?name=warehouse", "", "")
	if code != http.StatusOK || strings.Contains(string(body), "secret") || !strings.Contains(string(body), `"credentialsRef":"sql/{id}/dsn"`) {
		t.Fatalf("export: %d %s", code, body)
	}
	dst := newTestServer(t)
	code, done := importWorkers(t, dst, string(body), "")
	if code != http.StatusOK || len(done.Created) != 1 || len(done.MissingCredentials) != 1 {
		t.Fatalf("import: %d %+v", code, done)
	}
	w := workerByName(t, dst, "warehouse")
	if w == nil || w["credentialsRef"] != "sql/"+w["id"].(string)+"/dsn" {
		t.Fatalf("worker = %v", w)
	}
	if code, again := importWorkers(t, dst, string(body), ""); code != http.StatusOK || again.of("worker:warehouse") != "unchanged/unchanged" {
		t.Fatalf("again: %d %+v", code, again)
	}
}

// TestThePackageDownloadCarriesTheWorkersItsProcessesName: with ?workers=true a
// package, alone or as a set, carries worker.json at its root, holding the Workers its
// processes name and no other.
func TestThePackageDownloadCarriesTheWorkersItsProcessesName(t *testing.T) {
	ts := newTestServer(t)
	for _, w := range []string{
		`{"name":"Postausgang","kind":"mail","provider":"preview","sender":"atlas@dev.example"}`,
		`{"name":"unbenutzt","kind":"mail","provider":"preview","sender":"x@dev.example"}`,
	} {
		if code, b := doReq(t, ts, http.MethodPost, "/api/v1/configured-workers", w, "application/json"); code != http.StatusOK {
			t.Fatalf("create worker: %d %s", code, b)
		}
	}
	app := mkApp(t, ts, "Bedarf")
	if code, b := doReq(t, ts, http.MethodPost, "/api/v1/drafts?projectId="+app, needyBPMN, "application/xml"); code != http.StatusOK {
		t.Fatalf("save draft: %d %s", code, b)
	}
	other := mkApp(t, ts, "Leer")
	saveDraftIn(t, ts, other, "leer", "Leer")

	code, body := doReq(t, ts, http.MethodGet, "/api/v1/applications/"+app+"/package?workers=true&preview=true", "", "")
	if code != http.StatusOK || !strings.Contains(string(body), `"worker.json"`) || !strings.Contains(string(body), `"workers":["Postausgang"]`) {
		t.Fatalf("preview: %d %s", code, body)
	}
	_, archive := doReq(t, ts, http.MethodGet, "/api/v1/applications/"+app+"/package?workers=true", "", "")
	files := archiveFiles(t, archive)
	if !strings.Contains(files["worker.json"], `"Postausgang"`) || strings.Contains(files["worker.json"], "unbenutzt") {
		t.Fatalf("worker.json = %s", files["worker.json"])
	}
	if _, archive := doReq(t, ts, http.MethodGet, "/api/v1/applications/"+app+"/package", "", ""); archiveFiles(t, archive)["worker.json"] != "" {
		t.Fatalf("worker.json without ?workers=true")
	}
	// The Console uploads the whole archive to the source import, worker.json in it,
	// and sends worker.json to the Worker import beside it: the source import takes
	// the archive as it is.
	if code, b := doReqBytes(t, newTestServer(t), http.MethodPost, "/api/v1/applications/source?dryRun=true", archive, "application/gzip"); code != http.StatusOK {
		t.Fatalf("the source import refuses a package carrying worker.json: %d %s", code, b)
	}

	_, archive = doReq(t, ts, http.MethodGet, "/api/v1/applications/packages?application="+app+","+other+"&workers=true", "", "")
	set := archiveFiles(t, archive)
	if !strings.Contains(set["worker.json"], `"Postausgang"`) {
		t.Fatalf("the set's worker.json = %q; files %v", set["worker.json"], mapKeys(set))
	}
	for p := range set {
		if strings.HasSuffix(p, "/worker.json") {
			t.Fatalf("a folder carries %s: workers are the set's, once at its root", p)
		}
	}
	// An application whose processes name no Worker carries no worker.json.
	if _, archive := doReq(t, ts, http.MethodGet, "/api/v1/applications/"+other+"/package?workers=true", "", ""); archiveFiles(t, archive)["worker.json"] != "" {
		t.Fatalf("worker.json for an application that names no worker")
	}
}
