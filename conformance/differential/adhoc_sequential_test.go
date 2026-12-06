//go:build differential

package differential

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pblumer/atlas/conformance"
)

// TestDifferentialSequentialAdHoc runs the sequential ad-hoc subprocess of the
// conformance suite on atlas and on the reference engine and compares what ran
// (ADR-draft-sequential-adhoc-subprocess). The tasks wait, so the reference is driven:
// each task is signalled when it waits. Both engines start the entry activities one
// after the other and end with every activity run.
//
// What the projection does not show is the order, since it is a set. The order was
// looked at once, outside this test, and is recorded in the ADR: the reference starts
// the entries in document order too. Nor is the run with the completion condition
// compared: when the condition holds as "write" completes into its flow, the reference
// has already entered "edit", and atlas has not and does not.
func TestDifferentialSequentialAdHoc(t *testing.T) {
	requireReference(t)
	var sc conformance.Scenario
	for _, s := range conformance.Scenarios {
		if s.Name == "adhoc-sequential-every-entry" {
			sc = s
		}
	}
	if sc.Name == "" {
		t.Fatal("scenario adhoc-sequential-every-entry is not registered")
	}
	atlas := runAtlas(t, sc)

	cmd := exec.Command("node", "runner.js", filepath.Join("models", "adhoc-sequential.bpmn"),
		"--signal", "research", "--signal", "write", "--signal", "edit", "--signal", "refs")
	cmd.Dir = "reference"
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("reference run: %v, output: %s", err, out)
	}
	var o struct {
		Completed []string       `json:"completed"`
		Ended     bool           `json:"ended"`
		Counts    map[string]int `json:"counts"`
	}
	if err := json.Unmarshal(out, &o); err != nil {
		t.Fatalf("parse reference output: %v (%s)", err, out)
	}
	reference := Project(o.Ended, o.Completed)
	if !atlas.Equal(reference) {
		t.Errorf("differential mismatch:\n atlas     = %+v\n reference = %+v", atlas, reference)
	}
	for _, id := range []string{"research", "write", "edit", "refs"} {
		if o.Counts[id] != 1 {
			t.Errorf("reference ran %s %d times, want once", id, o.Counts[id])
		}
	}
}
