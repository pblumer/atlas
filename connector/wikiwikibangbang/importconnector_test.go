package wikiwikibangbang

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/pblumer/atlas/job"
)

func withImporter(t *testing.T) (*fakeWiki, *fakeImporter) {
	t.Helper()
	f := newFakeWiki(t)
	f.me.Admin = true
	c := &fakeImporter{ID: "confluence-ops", Name: "Confluence OPS", Kind: "atlassian", Enabled: true, Released: []string{"OPS"}}
	f.importers = append(f.importers, c)
	return f, c
}

// A preview is a dry run and a run is not; both start in the background and return
// nothing, and get-connector then tells a process whether it is still running and how
// the last run and the last preview went (ADR-draft-wiki-import-connector).
func TestPreviewRunAndReadAnImportConnector(t *testing.T) {
	f, c := withImporter(t)
	if out, err := run(t, f, Job{Operation: "preview-import", ImportConnector: "confluence-ops"}); err != nil || out != nil {
		t.Fatalf("preview-import = %v, %v", out, err)
	}
	got := asItem(t, mustRun(t, f, Job{Operation: "get-connector", ImportConnector: "confluence-ops"}))
	if got["running"] != true || got["lastRun"] != nil || got["lastPreview"] != nil {
		t.Errorf("while the preview runs: %v", got)
	}
	f.finishRun("confluence-ops", map[string]any{"dryRun": true, "started": "2026-12-10T15:00:00Z", "seconds": 4.2,
		"new": 12, "changed": 0, "unchanged": 0, "problems": []any{"page 77: unsupported macro gliffy"}, "examples": []any{}})
	got = asItem(t, mustRun(t, f, Job{Operation: "get-connector", ImportConnector: "confluence-ops"}))
	preview := asItem(t, got["lastPreview"])
	if got["running"] != false || preview["dryRun"] != true || preview["problemCount"] != 1 || preview["error"] != "" {
		t.Errorf("after the preview: %v", got)
	}
	if !reflect.DeepEqual(keys(got), keys(map[string]any{"id": 0, "name": 0, "kind": 0, "enabled": 0, "running": 0, "lastRun": 0, "lastPreview": 0})) {
		t.Errorf("connector keys = %v", keys(got))
	}
	if _, err := run(t, f, Job{Operation: "run-import", ImportConnector: "confluence-ops"}); err != nil {
		t.Fatalf("run-import: %v", err)
	}
	if !reflect.DeepEqual(c.Runs, []bool{true, false}) {
		t.Errorf("runs asked for (dryRun) = %v, want a preview then a run", c.Runs)
	}
	f.finishRun("confluence-ops", map[string]any{"dryRun": false, "new": 12, "problems": []any{}})
	got = asItem(t, mustRun(t, f, Job{Operation: "get-connector", ImportConnector: "confluence-ops"}))
	if asItem(t, got["lastRun"])["dryRun"] != false || asItem(t, got["lastPreview"])["dryRun"] != true {
		t.Errorf("lastRun is the newest run and lastPreview the newest dry run: %v", got)
	}
}

// A connector that is running is not started again. On a first delivery that is a
// failure — or the busy code, where the process catches it; on a redelivery it is the
// earlier round's own run.
func TestARunningImportConnectorIsNotStartedTwice(t *testing.T) {
	f, c := withImporter(t)
	c.Running = true
	_, err := run(t, f, Job{Operation: "run-import", ImportConnector: "confluence-ops"})
	if err == nil || !strings.Contains(err.Error(), "is running") {
		t.Fatalf("run-import on a running connector = %v", err)
	}
	_, err = run(t, f, Job{Operation: "run-import", ImportConnector: "confluence-ops", ErrorCodes: []string{CodeConnectorBusy}})
	var be *job.BPMNError
	if !errors.As(err, &be) || be.Code != CodeConnectorBusy {
		t.Errorf("caught busy = %v, want %s", err, CodeConnectorBusy)
	}
	if _, err := run(t, f, Job{Operation: "run-import", ImportConnector: "confluence-ops", Redelivered: true}); err != nil {
		t.Errorf("a redelivered run-import finding its run going = %v, want success", err)
	}
	if len(c.Runs) != 0 {
		t.Errorf("a run was started on a running connector: %v", c.Runs)
	}
}

// A cut-over returns the spaces it released, and a second one releases nothing more.
func TestReleaseAnImportConnector(t *testing.T) {
	f, c := withImporter(t)
	got := asItem(t, mustRun(t, f, Job{Operation: "release-import", ImportConnector: "confluence-ops"}))
	if !reflect.DeepEqual(got["released"], []any{"OPS"}) || c.Enabled {
		t.Errorf("release-import = %v (enabled %v)", got, c.Enabled)
	}
	got = asItem(t, mustRun(t, f, Job{Operation: "release-import", ImportConnector: "confluence-ops"}))
	if !reflect.DeepEqual(got["released"], []any{}) {
		t.Errorf("a second release-import = %v, want nothing released", got)
	}
}

// An unknown connector, and an account that is not a wiki administrator, are told
// apart from a busy one; the not-found code is thrown where the process catches it.
func TestAnImportConnectorTheWikiDoesNotShow(t *testing.T) {
	f, _ := withImporter(t)
	for _, op := range []string{"run-import", "get-connector", "release-import"} {
		_, err := run(t, f, Job{Operation: op, ImportConnector: "nope", ResultVariable: resultFor(op), ErrorCodes: []string{CodeConnectorNotFound}})
		var be *job.BPMNError
		if !errors.As(err, &be) || be.Code != CodeConnectorNotFound {
			t.Errorf("%s on an unknown connector = %v, want %s", op, err, CodeConnectorNotFound)
		}
	}
	f.me.Admin = false
	_, err := run(t, f, Job{Operation: "run-import", ImportConnector: "confluence-ops"})
	if err == nil || !strings.Contains(err.Error(), "403") && !strings.Contains(err.Error(), "administrators") {
		t.Errorf("run-import without administrator rights = %v", err)
	}
}

// The id is checked before the wiki is reached, so a value that would address another
// route is never sent.
func TestAnImportConnectorIDIsCheckedFirst(t *testing.T) {
	f, _ := withImporter(t)
	for _, id := range []string{"", "../items", "a/b"} {
		if _, err := run(t, f, Job{Operation: "run-import", ImportConnector: id}); err == nil {
			t.Errorf("run-import with id %q was accepted", id)
		}
	}
	if n := f.count("POST /api/connectors/../items/run") + f.count("POST /api/items/run"); n != 0 {
		t.Errorf("a bad id reached the wiki %d times", n)
	}
}

func resultFor(op string) string {
	if op == "run-import" {
		return ""
	}
	return "out"
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
