package compiler

import (
	"errors"
	"sort"
	"strings"
	"testing"
)

// TestParseConditionalCatch checks that a conditional intermediate catch event compiles to
// TypeConditionalCatchEvent with its FEEL condition, and that the compiled condition knows the
// variable it reads (ADR-0137).
func TestParseConditionalCatch(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
	  <process id="p" isExecutable="true">
	    <startEvent id="s"/>
	    <intermediateCatchEvent id="wait"><conditionalEventDefinition><condition>=ready</condition></conditionalEventDefinition></intermediateCatchEvent>
	    <endEvent id="e"/>
	    <sequenceFlow id="f1" sourceRef="s" targetRef="wait"/>
	    <sequenceFlow id="f2" sourceRef="wait" targetRef="e"/>
	  </process>
	</definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	wait := nodeByBpmnId(t, cp, "wait")
	if wait.Type != TypeConditionalCatchEvent || wait.Type.String() != "ConditionalCatchEvent" {
		t.Fatalf("catch type = %v (%q), want ConditionalCatchEvent", wait.Type, wait.Type.String())
	}
	cond := cp.Conditional(wait.Detail).Condition
	if cond == nil {
		t.Fatal("conditional catch has no compiled condition")
	}
	if ins := cond.Inputs(); len(ins) != 1 || ins[0] != "ready" {
		t.Errorf("condition inputs = %v, want [ready]", ins)
	}
	if !cp.HasConditionalEvents() {
		t.Error("HasConditionalEvents = false, want true")
	}
}

// TestParseConditionalBoundary checks that a conditional boundary event compiles to a
// BoundaryConditional boundary carrying its FEEL condition, and — like an escalation boundary —
// HONORS cancelActivity="false" as non-interrupting (ADR-0137).
func TestParseConditionalBoundary(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
	             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
	  <process id="p" isExecutable="true">
	    <startEvent id="s"/>
	    <userTask id="task"/>
	    <boundaryEvent id="b" attachedToRef="task" cancelActivity="false"><conditionalEventDefinition><condition>=cancelled</condition></conditionalEventDefinition></boundaryEvent>
	    <endEvent id="done"/>
	    <endEvent id="rec"/>
	    <sequenceFlow id="f1" sourceRef="s" targetRef="task"/>
	    <sequenceFlow id="f2" sourceRef="task" targetRef="done"/>
	    <sequenceFlow id="f3" sourceRef="b" targetRef="rec"/>
	  </process>
	</definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	b := nodeByBpmnId(t, cp, "b")
	if b.Type != TypeBoundaryEvent {
		t.Fatalf("boundary type = %v, want BoundaryEvent", b.Type)
	}
	d := cp.BoundaryEvent(b.Detail)
	if d.Kind != BoundaryConditional {
		t.Errorf("boundary kind = %v, want BoundaryConditional", d.Kind)
	}
	if d.Condition == nil {
		t.Fatal("conditional boundary has no compiled condition")
	}
	if ins := d.Condition.Inputs(); len(ins) != 1 || ins[0] != "cancelled" {
		t.Errorf("condition inputs = %v, want [cancelled]", ins)
	}
	// The escalation-like divergence from error/cancel boundaries: cancelActivity="false" is honored.
	if d.Interrupting {
		t.Errorf("conditional boundary interrupting = true, want false (cancelActivity=\"false\" honored)")
	}
}

// TestParseConditionalBoundaryInterruptingDefault checks a conditional boundary with no
// cancelActivity defaults to interrupting (BPMN default), like other honoring boundaries.
func TestParseConditionalBoundaryInterruptingDefault(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
	  <process id="p" isExecutable="true">
	    <startEvent id="s"/>
	    <userTask id="task"/>
	    <boundaryEvent id="b" attachedToRef="task"><conditionalEventDefinition><condition>=x</condition></conditionalEventDefinition></boundaryEvent>
	    <endEvent id="done"/><endEvent id="rec"/>
	    <sequenceFlow id="f1" sourceRef="s" targetRef="task"/>
	    <sequenceFlow id="f2" sourceRef="task" targetRef="done"/>
	    <sequenceFlow id="f3" sourceRef="b" targetRef="rec"/>
	  </process>
	</definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if d := cp.BoundaryEvent(nodeByBpmnId(t, cp, "b").Detail); !d.Interrupting {
		t.Errorf("conditional boundary with no cancelActivity = non-interrupting, want interrupting (BPMN default)")
	}
}

// TestParseConditionalEmptyIsError rejects a conditional event with no condition — a predicate
// that can never fire (ADR-0137).
func TestParseConditionalEmptyIsError(t *testing.T) {
	cases := map[string]string{
		"catch": `<startEvent id="s"/><intermediateCatchEvent id="w"><conditionalEventDefinition><condition></condition></conditionalEventDefinition></intermediateCatchEvent>
		          <sequenceFlow id="f" sourceRef="s" targetRef="w"/>`,
		"boundary": `<startEvent id="s"/><userTask id="t"/>
		          <boundaryEvent id="b" attachedToRef="t"><conditionalEventDefinition><condition>  </condition></conditionalEventDefinition></boundaryEvent>
		          <endEvent id="e"/><endEvent id="r"/>
		          <sequenceFlow id="f1" sourceRef="s" targetRef="t"/><sequenceFlow id="f2" sourceRef="t" targetRef="e"/><sequenceFlow id="f3" sourceRef="b" targetRef="r"/>`,
	}
	for name, body := range cases {
		xml := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p" isExecutable="true">` + body + `</process></definitions>`
		_, err := Parse(1, 1, strings.NewReader(xml))
		if err == nil {
			t.Errorf("%s: Parse succeeded, want an error for an empty condition", name)
			continue
		}
		if !strings.Contains(err.Error(), "no condition") {
			t.Errorf("%s: error %q should mention %q", name, err.Error(), "no condition")
		}
	}
}

// TestParseConditionalEventSubprocess checks that a conditional event subprocess compiles to a
// BoundaryConditional-kind event-sub carrying its FEEL condition and — like escalation, unlike
// error — honors isInterrupting="false" as non-interrupting (ADR-0137).
func TestParseConditionalEventSubprocess(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
	  <process id="p" isExecutable="true">
	    <startEvent id="s"/><userTask id="t"/><endEvent id="e"/>
	    <sequenceFlow id="f1" sourceRef="s" targetRef="t"/>
	    <sequenceFlow id="f2" sourceRef="t" targetRef="e"/>
	    <subProcess id="handler" triggeredByEvent="true">
	      <startEvent id="hs" isInterrupting="false"><conditionalEventDefinition><condition>=alert</condition></conditionalEventDefinition></startEvent>
	      <endEvent id="he"/>
	      <sequenceFlow id="hf" sourceRef="hs" targetRef="he"/>
	    </subProcess>
	  </process>
	</definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	handler := nodeByBpmnId(t, cp, "handler")
	if !cp.IsEventSubProcess(handler.ElementId) {
		t.Fatalf("handler is not an event subprocess (EventSub=%d)", handler.EventSub)
	}
	d := cp.EventSubProcess(handler.EventSub)
	if d.Kind != BoundaryConditional {
		t.Errorf("Kind = %v, want BoundaryConditional", d.Kind)
	}
	if d.Condition == nil {
		t.Fatal("conditional event subprocess has no compiled condition")
	}
	if ins := d.Condition.Inputs(); len(ins) != 1 || ins[0] != "alert" {
		t.Errorf("condition inputs = %v, want [alert]", ins)
	}
	if d.Interrupting {
		t.Errorf("Interrupting = true, want false (isInterrupting=\"false\" honored)")
	}
	if !cp.HasConditionalEvents() {
		t.Error("HasConditionalEvents = false, want true")
	}
}

// TestParseNoConditional: a process without a conditional event has HasConditionalEvents false
// (ADR-0137) — so the runtime pays nothing on a variable write.
func TestParseNoConditional(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
	  <process id="p" isExecutable="true">
	    <startEvent id="s"/><endEvent id="e"/>
	    <sequenceFlow id="f" sourceRef="s" targetRef="e"/>
	  </process>
	</definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cp.HasConditionalEvents() {
		t.Error("HasConditionalEvents = true, want false (no conditional events)")
	}
}

// TestParseConditionalInvalidFeel rejects a conditional event whose condition is not a valid FEEL
// expression (ADR-0137): the predicate is compiled at deploy, so a malformed one is a deploy error
// naming the event, on both a conditional catch and a conditional event subprocess.
func TestParseConditionalInvalidFeel(t *testing.T) {
	cases := map[string]string{
		"catch": `<startEvent id="s"/><intermediateCatchEvent id="w"><conditionalEventDefinition><condition>= 1 +</condition></conditionalEventDefinition></intermediateCatchEvent>
		          <sequenceFlow id="f" sourceRef="s" targetRef="w"/>`,
		"eventsub": `<startEvent id="s"/><userTask id="t"/><endEvent id="e"/>
		          <sequenceFlow id="f1" sourceRef="s" targetRef="t"/><sequenceFlow id="f2" sourceRef="t" targetRef="e"/>
		          <subProcess id="handler" triggeredByEvent="true">
		            <startEvent id="hs"><conditionalEventDefinition><condition>= 1 +</condition></conditionalEventDefinition></startEvent>
		            <endEvent id="he"/><sequenceFlow id="hf" sourceRef="hs" targetRef="he"/>
		          </subProcess>`,
	}
	for name, body := range cases {
		xml := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p" isExecutable="true">` + body + `</process></definitions>`
		_, err := Parse(1, 1, strings.NewReader(xml))
		if err == nil {
			t.Errorf("%s: Parse succeeded, want an error for a malformed FEEL condition", name)
			continue
		}
		if !strings.Contains(err.Error(), "condition") {
			t.Errorf("%s: error %q should mention the condition", name, err.Error())
		}
	}
}

// conditionalStartModel starts its process at a conditional start event whose condition
// reads a process variable. Before an instance exists there are none; a start condition
// may read only the environment values (ADR-draft-environment-values-conditional-start),
// so stage 5 refuses it (RuleConditionalStart).
const conditionalStartModel = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="p" isExecutable="true">
    <startEvent id="full">
      <conditionalEventDefinition><condition>= mailboxStorageGB &gt; 100</condition></conditionalEventDefinition>
    </startEvent>
    <endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="full" targetRef="e"/>
  </process>
</definitions>`

// TestParseRefusesAConditionalStartThatReadsInstanceData is the point of the rule: a
// start condition is evaluated before the instance exists, so a name it reads that is
// not an environment value would always read null and the start would never fire. A
// deploy refuses it, anchored to the start event.
func TestParseRefusesAConditionalStartThatReadsInstanceData(t *testing.T) {
	_, err := Parse(1, 1, strings.NewReader(conditionalStartModel))
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("Parse err = %v, want a ValidationError", err)
	}
	var found bool
	for _, p := range ve.Problems {
		if p.Rule == RuleConditionalStart {
			found = true
			if p.Severity != SeverityError || p.Element != "full" {
				t.Errorf("problem = %+v, want an error anchored to %q", p, "full")
			}
			if !strings.Contains(p.Message, "conditional start event") || !strings.Contains(p.Message, `"mailboxStorageGB"`) {
				t.Errorf("message = %q, want it to name the conditional start event and what it reads", p.Message)
			}
		}
	}
	if !found {
		t.Fatalf("problems = %+v, want %s", ve.Problems, RuleConditionalStart)
	}
}

// TestValidateModelReportsAConditionalStartThatReadsInstanceData keeps the Modeler's Problems
// panel telling the same truth as a deploy: the dry run raises the same finding on the
// same element.
func TestValidateModelReportsAConditionalStartThatReadsInstanceData(t *testing.T) {
	ps, err := ValidateModel(strings.NewReader(conditionalStartModel))
	if err != nil {
		t.Fatalf("ValidateModel: %v", err)
	}
	for _, p := range ps {
		if p.Rule == RuleConditionalStart && p.Element == "full" && p.Severity == SeverityError {
			return
		}
	}
	t.Fatalf("problems = %+v, want %s on %q", ps, RuleConditionalStart, "full")
}

// TestReloadKeepsAProcessLevelConditionalStart draws the ADR-0177 line: a definition
// deployed before the rule existed comes back on reload as the conditional start it is,
// with the finding reported beside it rather than in place of it. Its condition reads a
// name that is no environment value, which reads null, so it is never met.
func TestReloadKeepsAProcessLevelConditionalStart(t *testing.T) {
	cp, problems, err := ReloadNamed(1, 1, strings.NewReader(conditionalStartModel), "p")
	if err != nil {
		t.Fatalf("ReloadNamed: %v", err)
	}
	if cp == nil {
		t.Fatal("ReloadNamed returned no compiled process")
	}
	if n := nodeByBpmnId(t, cp, "full"); n.Type != TypeConditionalStartEvent {
		t.Fatalf("start type = %v, want ConditionalStartEvent", n.Type)
	}
	var found bool
	for _, p := range problems {
		found = found || p.Rule == RuleConditionalStart
	}
	if !found {
		t.Fatalf("problems = %+v, want %s reported", problems, RuleConditionalStart)
	}
}

// TestParseCompilesAConditionalStartOverEnvironmentValues: a condition that reads only
// environment values deploys, and the compiled start says which members it reads — the
// members an instance it starts is seeded with.
func TestParseCompilesAConditionalStartOverEnvironmentValues(t *testing.T) {
	for _, tc := range []struct {
		cond     string
		members  []string
		readsAll bool
	}{
		{"= environment.stock &lt; 20", []string{"stock"}, false},
		{"= environment.stock &lt; environment.minimum and environment.open", []string{"minimum", "open", "stock"}, false},
		{"= count(get entries(environment)) &gt; 3", nil, true},
	} {
		xml := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p" isExecutable="true">
		  <startEvent id="low"><conditionalEventDefinition><condition>` + tc.cond + `</condition></conditionalEventDefinition></startEvent>
		  <endEvent id="e"/><sequenceFlow id="f1" sourceRef="low" targetRef="e"/></process></definitions>`
		cp, err := Parse(1, 1, strings.NewReader(xml))
		if err != nil {
			t.Fatalf("%s: Parse: %v", tc.cond, err)
		}
		starts := cp.ConditionalStartEvents()
		if len(starts) != 1 || cp.ElementBpmnId(starts[0]) != "low" {
			t.Fatalf("%s: conditional starts = %v, want the one at low", tc.cond, starts)
		}
		if !cp.HasConditionalStarts() {
			t.Errorf("%s: HasConditionalStarts = false, want true", tc.cond)
		}
		d := cp.ConditionalStart(cp.Node(starts[0]).Detail)
		got := append([]string{}, d.Members...)
		sort.Strings(got)
		if strings.Join(got, ",") != strings.Join(tc.members, ",") || d.ReadsAll != tc.readsAll {
			t.Errorf("%s: members = %v readsAll = %v, want %v and %v", tc.cond, got, d.ReadsAll, tc.members, tc.readsAll)
		}
	}
}

// TestConditionalStartRefusalNamesEveryNameItReads: the finding lists what the
// condition reads besides environment, so the author sees what to remove; a process
// without a conditional start says it has none.
func TestConditionalStartRefusalNamesEveryNameItReads(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p" isExecutable="true">
	  <startEvent id="s"><conditionalEventDefinition><condition>= usedGB &gt; quotaGB and environment.open</condition></conditionalEventDefinition></startEvent>
	  <endEvent id="e"/><sequenceFlow id="f1" sourceRef="s" targetRef="e"/></process></definitions>`
	ps, err := ValidateModel(strings.NewReader(xml))
	if err != nil {
		t.Fatalf("ValidateModel: %v", err)
	}
	var msg string
	for _, p := range ps {
		if p.Rule == RuleConditionalStart {
			msg = p.Message
		}
	}
	if !strings.Contains(msg, `"quotaGB"`) || !strings.Contains(msg, `"usedGB"`) || strings.Contains(msg, `"environment"`) {
		t.Fatalf("message = %q, want it to name quotaGB and usedGB and not environment", msg)
	}
	plain, err := Parse(1, 1, strings.NewReader(`<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="q" isExecutable="true"><startEvent id="s"/><endEvent id="e"/><sequenceFlow id="f1" sourceRef="s" targetRef="e"/></process></definitions>`))
	if err != nil {
		t.Fatal(err)
	}
	if plain.HasConditionalStarts() || len(plain.ConditionalStartEvents()) != 0 {
		t.Fatal("a process with a none start reports a conditional start")
	}
}

// TestConditionalStartRuleLeavesEventSubprocessesAlone guards the one place a
// conditional start is correct: an event subprocess's start is its trigger, armed
// while its parent scope runs, and must not be refused.
func TestConditionalStartRuleLeavesEventSubprocessesAlone(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
	  <process id="p" isExecutable="true">
	    <startEvent id="s"/>
	    <userTask id="work"/>
	    <endEvent id="e"/>
	    <sequenceFlow id="f1" sourceRef="s" targetRef="work"/>
	    <sequenceFlow id="f2" sourceRef="work" targetRef="e"/>
	    <subProcess id="es" triggeredByEvent="true">
	      <startEvent id="es_start" isInterrupting="false">
	        <conditionalEventDefinition><condition>= usedGB &gt; quotaGB * 0.9</condition></conditionalEventDefinition>
	      </startEvent>
	      <endEvent id="es_end"/>
	      <sequenceFlow id="ef1" sourceRef="es_start" targetRef="es_end"/>
	    </subProcess>
	  </process>
	</definitions>`
	if _, err := Parse(1, 1, strings.NewReader(xml)); err != nil {
		t.Fatalf("Parse: %v", err)
	}
}
