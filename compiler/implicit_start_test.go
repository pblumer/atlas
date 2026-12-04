package compiler

import (
	"errors"
	"strings"
	"testing"
)

// ADR-draft-implicit-start: a process or sub-process without a start event starts at
// its activities without an incoming sequence flow (BPMN 2.0.2 clauses 10.5.2 and
// 13.3.4). The compiler finds those entries, decides which start-less process is one
// to run at all, and refuses the two shapes that cannot be run.

const implicitNS = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">`

func entryIDs(cp *CompiledProcess, ids []int32) string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, cp.ElementBpmnId(id))
	}
	return strings.Join(out, ",")
}

func deployProblems(t *testing.T, err error) []Problem {
	t.Helper()
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error is %v, want a validation error", err)
	}
	return ve.Problems
}

// TestImplicitStartEntries: the entries of a process without a start event are its
// activities nothing leads to — not an activity with an incoming flow, a compensation
// handler, a boundary event or an event sub-process.
func TestImplicitStartEntries(t *testing.T) {
	xml := implicitNS + `<message id="M" name="m"/><process id="p" isExecutable="true">` +
		`<task id="z"/><task id="y"/><task id="w"/>` +
		`<task id="undo" isForCompensation="true"/>` +
		`<boundaryEvent id="comp" attachedToRef="z"><compensateEventDefinition/></boundaryEvent>` +
		`<association id="as" associationDirection="One" sourceRef="comp" targetRef="undo"/>` +
		`<boundaryEvent id="tm" attachedToRef="w"><timerEventDefinition><timeDuration>PT1H</timeDuration></timerEventDefinition></boundaryEvent>` +
		`<task id="late"/>` +
		`<subProcess id="es" triggeredByEvent="true"><startEvent id="ess"><messageEventDefinition messageRef="M"/></startEvent><task id="est"/>` +
		`<sequenceFlow id="esf" sourceRef="ess" targetRef="est"/></subProcess>` +
		`<sequenceFlow id="f1" sourceRef="z" targetRef="y"/><sequenceFlow id="f2" sourceRef="tm" targetRef="late"/>` +
		`</process></definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !cp.ImplicitStart() {
		t.Fatal("ImplicitStart = false for a process without a start event")
	}
	if got := entryIDs(cp, cp.StartEvents()); got != "z,w" {
		t.Errorf("entries = %q, want %q", got, "z,w")
	}
	if cp.UntriggeredStartAmbiguous() {
		t.Error("two entry activities read as two triggers")
	}
	for _, p := range Validate(cp) {
		if p.Rule == RuleReachability {
			t.Errorf("unreachable: %s (%s); entries are reachability roots", p.Element, p.Message)
		}
	}
}

// TestSubProcessImplicitStartEntries: a sub-process without a start event starts at
// its own entries, one with a start event at that event and nowhere else.
func TestSubProcessImplicitStartEntries(t *testing.T) {
	xml := implicitNS + `<process id="p" isExecutable="true"><startEvent id="s"/>` +
		`<subProcess id="bare"><task id="t1"/><task id="t2"/><task id="t3"/><sequenceFlow id="i1" sourceRef="t1" targetRef="t2"/></subProcess>` +
		`<subProcess id="evented"><startEvent id="is"/><task id="u1"/><task id="stray"/><endEvent id="ie"/>` +
		`<sequenceFlow id="j1" sourceRef="is" targetRef="u1"/><sequenceFlow id="j2" sourceRef="u1" targetRef="ie"/></subProcess>` +
		`<endEvent id="e"/>` +
		`<sequenceFlow id="f1" sourceRef="s" targetRef="bare"/><sequenceFlow id="f2" sourceRef="bare" targetRef="evented"/>` +
		`<sequenceFlow id="f3" sourceRef="evented" targetRef="e"/></process></definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cp.ImplicitStart() {
		t.Error("ImplicitStart = true for a process with a start event")
	}
	bare, _ := cp.ElementIndexOf("bare")
	if got := entryIDs(cp, cp.ScopeStartEvents(bare)); got != "t1,t3" {
		t.Errorf("entries of the sub-process without a start event = %q, want %q", got, "t1,t3")
	}
	// Reachability enters a sub-process where a token does: t1, t2 and t3 are reached,
	// the activity nothing leads to beside a start event is not.
	unreachable := map[string]bool{}
	for _, p := range Validate(cp) {
		if p.Rule == RuleReachability {
			unreachable[p.Element] = true
		}
	}
	if len(unreachable) != 1 || !unreachable["stray"] {
		t.Errorf("unreachable = %v, want only stray", unreachable)
	}
	evented, _ := cp.ElementIndexOf("evented")
	if got := entryIDs(cp, cp.ScopeStartEvents(evented)); got != "is" {
		t.Errorf("entries of the sub-process with a start event = %q, want %q", got, "is")
	}
}

// TestProcessWithoutStartEventNeedsIsExecutable: a start event has always been what
// tells a process to run from a pool that is only drawn. Without one, the process
// says so itself or stays a black box, as it always was.
func TestProcessWithoutStartEventNeedsIsExecutable(t *testing.T) {
	body := `<task id="z"/><task id="y"/><sequenceFlow id="f" sourceRef="z" targetRef="y"/>`
	other := `<process id="main"><startEvent id="s"/><endEvent id="e"/><sequenceFlow id="m" sourceRef="s" targetRef="e"/></process>`
	for _, tc := range []struct {
		name, attr string
		alone      bool // the start-less process is deployed when it stands alone
	}{
		{"declared executable", ` isExecutable="true"`, true},
		{"attribute left out", ``, false},
		{"declared not executable", ` isExecutable="false"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sketch := `<process id="sketch"` + tc.attr + `>` + body + `</process>`
			got, err := ParseAll(1, 1, strings.NewReader(implicitNS+sketch+`</definitions>`))
			if tc.alone {
				if err != nil || len(got) != 1 || !got[0].Process.ImplicitStart() {
					t.Fatalf("alone: %d processes, err %v; want the one process, started implicitly", len(got), err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "no executable <process>") {
				t.Fatalf("alone: err = %v, want the model refused as holding no executable process", err)
			}
			ps, err := ValidateModel(strings.NewReader(implicitNS + sketch + `</definitions>`))
			if err != nil {
				t.Fatalf("ValidateModel: %v", err)
			}
			if refused := hasError(ps, RuleParse); refused == tc.alone {
				t.Errorf("dry run refuses = %v, deploy accepts = %v; the two must agree", refused, tc.alone)
			}

			// Beside a process with a start event it is a second process or a black box.
			got, err = ParseAll(1, 1, strings.NewReader(implicitNS+other+sketch+`</definitions>`))
			if err != nil {
				t.Fatalf("beside another: %v", err)
			}
			want := 1
			if tc.alone {
				want = 2
			}
			if len(got) != want {
				t.Errorf("beside another: %d processes, want %d", len(got), want)
			}
		})
	}
}

func hasError(ps []Problem, rule string) bool {
	for _, p := range ps {
		if p.Rule == rule && p.Severity == SeverityError {
			return true
		}
	}
	return false
}

// TestEndEventWithoutStartEventIsRefused: clause 10.5.2 forbids an end event on a
// level without a start event. Refused at deploy, for the process and for a
// sub-process; a stored definition still reloads and starts at its entries.
func TestEndEventWithoutStartEventIsRefused(t *testing.T) {
	for name, tc := range map[string]struct{ xml, end string }{
		"process": {implicitNS + `<process id="p" isExecutable="true"><task id="z"/><endEvent id="e"/>` +
			`<sequenceFlow id="f" sourceRef="z" targetRef="e"/></process></definitions>`, "e"},
		"sub-process": {implicitNS + `<process id="p" isExecutable="true"><startEvent id="s"/>` +
			`<subProcess id="sub"><task id="z"/><endEvent id="ie"/><sequenceFlow id="i" sourceRef="z" targetRef="ie"/></subProcess>` +
			`<endEvent id="e"/><sequenceFlow id="f1" sourceRef="s" targetRef="sub"/><sequenceFlow id="f2" sourceRef="sub" targetRef="e"/>` +
			`</process></definitions>`, "ie"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseNamed(1, 1, strings.NewReader(tc.xml), "p")
			if err == nil {
				t.Fatal("deployed; want it refused")
			}
			found := false
			for _, p := range deployProblems(t, err) {
				if p.Rule == RuleEndWithoutStart && p.Element == tc.end && p.Severity == SeverityError {
					found = true
				}
			}
			if !found {
				t.Errorf("no %s error on %s: %v", RuleEndWithoutStart, tc.end, err)
			}
			cp, _, err := ReloadNamed(1, 1, strings.NewReader(tc.xml), "p")
			if err != nil || cp == nil {
				t.Fatalf("ReloadNamed: %v; a stored definition must load", err)
			}
		})
	}
}

// TestLevelWithStartEventKeepsItsEndEvent: the rule is about a level that could
// have a start event and has none. A level with one may end as it likes.
func TestLevelWithStartEventKeepsItsEndEvent(t *testing.T) {
	xml := implicitNS + `<process id="p" isExecutable="true"><startEvent id="s"/>` +
		`<subProcess id="sub"><startEvent id="is"/><endEvent id="ie"/><sequenceFlow id="i" sourceRef="is" targetRef="ie"/></subProcess>` +
		`<endEvent id="e"/><sequenceFlow id="f1" sourceRef="s" targetRef="sub"/><sequenceFlow id="f2" sourceRef="sub" targetRef="e"/>` +
		`</process></definitions>`
	if _, err := Parse(1, 1, strings.NewReader(xml)); err != nil {
		t.Fatalf("Parse: %v", err)
	}
}

// TestProcessWithNothingToStartAtIsRefused: no start event and every activity has an
// incoming flow. An instance would hold no token and never end.
func TestProcessWithNothingToStartAtIsRefused(t *testing.T) {
	xml := implicitNS + `<process id="p" isExecutable="true"><task id="a"/><task id="b"/>` +
		`<sequenceFlow id="f1" sourceRef="a" targetRef="b"/><sequenceFlow id="f2" sourceRef="b" targetRef="a"/></process></definitions>`
	_, err := ParseNamed(1, 1, strings.NewReader(xml), "p")
	if err == nil {
		t.Fatal("deployed; want it refused")
	}
	if !hasError(deployProblems(t, err), RuleProcessNoEntry) {
		t.Errorf("no %s error: %v", RuleProcessNoEntry, err)
	}
}
