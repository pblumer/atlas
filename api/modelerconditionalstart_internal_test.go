package api

import (
	"strings"
	"testing"

	"github.com/pblumer/atlas/compiler"
)

// A conditional start event runs in two places: as the trigger of an event subprocess
// (ADR-0137) and at the level of a process, where its condition reads environment
// values (ADR-draft-environment-values-conditional-start). Inside an embedded
// subprocess, which starts with a none start event, nothing evaluates it. The Modeler
// says so while the author is still drawing: unsupportedReason puts the ⚠ badge on the
// element and a warning in the Problems bar. A process-level conditional start that
// reads more than environment values is the compiler's finding (start.conditional),
// which the server reports on the element.
//
// The two halves live in different languages and nothing links them, so the pairing is
// checked here.

// TestModelerWarnsOfAConditionalStartTheCompilerRefuses keeps the Modeler's warning in
// step with what runs: the check exists, unsupportedReason reaches it, and it spares an
// event subprocess's start and a process-level start, both of which run.
func TestModelerWarnsOfAConditionalStartTheCompilerRefuses(t *testing.T) {
	if compiler.RuleConditionalStart == "" {
		t.Fatal("compiler.RuleConditionalStart is empty; the rule this test pairs with is gone")
	}
	src := modelerSource(t)

	const decl = "function conditionalStartReason(bo) {"
	start := strings.Index(src, decl)
	if start < 0 {
		t.Fatal("editor.js has no conditionalStartReason; a process-level conditional start would draw without a warning again")
	}
	end := strings.Index(src[start:], "\n}\n")
	if end < 0 {
		t.Fatal("conditionalStartReason has no end in editor.js")
	}
	body := src[start : start+end]
	for _, want := range []string{`"bpmn:StartEvent"`, `"bpmn:ConditionalEventDefinition"`, "triggeredByEvent", "processConditionalStart(bo)"} {
		if !strings.Contains(body, want) {
			t.Errorf("conditionalStartReason does not mention %s; it must flag a conditional start inside an embedded subprocess and only that", want)
		}
	}
	const pdecl = "function processConditionalStart(bo) {"
	ps := strings.Index(src, pdecl)
	if ps < 0 {
		t.Fatal("editor.js has no processConditionalStart; a process-level conditional start would be flagged as not running")
	}
	pe := strings.Index(src[ps:], "\n}\n")
	if pe < 0 || !strings.Contains(src[ps:ps+pe], `"bpmn:Process"`) {
		t.Error("processConditionalStart does not check for a process parent; it must spare only the process-level start")
	}

	const reason = "function unsupportedReason(bo) {"
	rs := strings.Index(src, reason)
	if rs < 0 {
		t.Fatal("editor.js has no unsupportedReason")
	}
	re := strings.Index(src[rs:], "\n}\n")
	if re < 0 || !strings.Contains(src[rs:rs+re], "conditionalStartReason(bo)") {
		t.Error("unsupportedReason does not call conditionalStartReason; the badge and the Problems warning would never show")
	}
}
