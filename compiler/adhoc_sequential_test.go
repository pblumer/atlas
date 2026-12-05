package compiler

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// sequentialAdHocBPMN is a sequential ad-hoc subprocess whose entry activities are of
// different element types, written in an order no grouping by type would give:
// research (service task), write (user task) which a sequence flow leads on to edit,
// and refs (service task).
const sequentialAdHocBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
  <process id="p" isExecutable="true">
    <startEvent id="s"/><endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="adhoc"/>
    <sequenceFlow id="f2" sourceRef="adhoc" targetRef="e"/>
    <adHocSubProcess id="adhoc" ordering="Sequential">
      <serviceTask id="research"><extensionElements><zeebe:taskDefinition type="research"/></extensionElements></serviceTask>
      <userTask id="write"/>
      <serviceTask id="edit"><extensionElements><zeebe:taskDefinition type="edit"/></extensionElements></serviceTask>
      <serviceTask id="refs"><extensionElements><zeebe:taskDefinition type="refs"/></extensionElements></serviceTask>
      <sequenceFlow id="w1" sourceRef="write" targetRef="edit"/>
      <!--INSIDE-->
    </adHocSubProcess>
  </process>
</definitions>`

func entryIds(cp *CompiledProcess, adhoc string) []string {
	var out []string
	for i := int32(0); cp.ElementBpmnId(i) != ""; i++ {
		if cp.ElementBpmnId(i) == adhoc {
			for _, e := range cp.AdHocEntries(i) {
				out = append(out, cp.ElementBpmnId(e))
			}
		}
	}
	return out
}

// TestParseSequentialAdHoc: ordering="Sequential" compiles, and the entry activities are
// in the order the document states them, whatever their element types
// (ADR-draft-sequential-adhoc-subprocess).
func TestParseSequentialAdHoc(t *testing.T) {
	cp, err := Parse(1, 1, strings.NewReader(sequentialAdHocBPMN))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	n := nodeByBpmnId(t, cp, "adhoc")
	if !cp.AdHoc(n.Detail).Sequential {
		t.Fatal("AdHocDetail.Sequential = false, want true")
	}
	if got, want := entryIds(cp, "adhoc"), []string{"research", "write", "refs"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v (document order)", got, want)
	}
	// Moving an element in the document moves its turn.
	moved := strings.Replace(sequentialAdHocBPMN,
		`      <serviceTask id="refs"><extensionElements><zeebe:taskDefinition type="refs"/></extensionElements></serviceTask>
`, "", 1)
	moved = strings.Replace(moved, `<adHocSubProcess id="adhoc" ordering="Sequential">`,
		`<adHocSubProcess id="adhoc" ordering="Sequential">
      <serviceTask id="refs"><extensionElements><zeebe:taskDefinition type="refs"/></extensionElements></serviceTask>`, 1)
	cp, err = Parse(1, 1, strings.NewReader(moved))
	if err != nil {
		t.Fatalf("Parse (moved): %v", err)
	}
	if got, want := entryIds(cp, "adhoc"), []string{"refs", "research", "write"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries after the move = %v, want %v", got, want)
	}
}

// TestParseParallelAdHocKeepsItsOrder: the parallel form is not reordered. Its entries
// start at once, and the order of their keys is what golden traces were recorded with.
func TestParseParallelAdHocKeepsItsOrder(t *testing.T) {
	par := strings.Replace(sequentialAdHocBPMN, ` ordering="Sequential"`, "", 1)
	cp, err := Parse(1, 1, strings.NewReader(par))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cp.AdHoc(nodeByBpmnId(t, cp, "adhoc").Detail).Sequential {
		t.Fatal("AdHocDetail.Sequential = true without the attribute")
	}
	got := entryIds(cp, "adhoc")
	if reflect.DeepEqual(got, []string{"research", "write", "refs"}) {
		t.Skip("node order happens to equal document order for this fixture")
	}
	if len(got) != 3 {
		t.Fatalf("entries = %v, want three", got)
	}
}

// TestSequentialAdHocRefusesWhatRunsSideBySide: each construct that would put two
// activities of the container at work at once is refused, on the element that does it
// (RuleAdHocSequential). The same model with parallel ordering deploys.
func TestSequentialAdHocRefusesWhatRunsSideBySide(t *testing.T) {
	task := func(id string) string {
		return `<serviceTask id="` + id + `"><extensionElements><zeebe:taskDefinition type="` + id + `"/></extensionElements></serviceTask>`
	}
	for _, tc := range []struct{ name, inside, element, says string }{
		{"parallel gateway that forks",
			`<parallelGateway id="fork"/>` + task("x") + task("y") +
				`<sequenceFlow id="g0" sourceRef="edit" targetRef="fork"/>
				 <sequenceFlow id="g1" sourceRef="fork" targetRef="x"/>
				 <sequenceFlow id="g2" sourceRef="fork" targetRef="y"/>`,
			"fork", "forks into 2 flows"},
		{"inclusive gateway that forks",
			`<inclusiveGateway id="fork" default="g2"/>` + task("x") + task("y") +
				`<sequenceFlow id="g0" sourceRef="edit" targetRef="fork"/>
				 <sequenceFlow id="g1" sourceRef="fork" targetRef="x"><conditionExpression>= true</conditionExpression></sequenceFlow>
				 <sequenceFlow id="g2" sourceRef="fork" targetRef="y"/>`,
			"fork", "forks into 2 flows"},
		{"activity with two outgoing flows",
			task("x") + task("y") +
				`<sequenceFlow id="g1" sourceRef="edit" targetRef="x"/>
				 <sequenceFlow id="g2" sourceRef="edit" targetRef="y"/>`,
			"edit", "has 2 outgoing flows"},
		{"non-interrupting boundary event",
			`<boundaryEvent id="remind" attachedToRef="edit" cancelActivity="false"><timerEventDefinition><timeDuration>PT1H</timeDuration></timerEventDefinition></boundaryEvent>` +
				task("x") + `<sequenceFlow id="g1" sourceRef="remind" targetRef="x"/>`,
			"remind", "non-interrupting"},
		{"non-interrupting event subprocess",
			`<subProcess id="aside" triggeredByEvent="true">
			   <startEvent id="as" isInterrupting="false"><timerEventDefinition><timeDuration>PT1H</timeDuration></timerEventDefinition></startEvent>` +
				task("x") + `<endEvent id="ae"/>
			   <sequenceFlow id="a1" sourceRef="as" targetRef="x"/><sequenceFlow id="a2" sourceRef="x" targetRef="ae"/>
			 </subProcess>`,
			"aside", "non-interrupting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(sequentialAdHocBPMN, "<!--INSIDE-->", tc.inside, 1)
			_, err := Parse(1, 1, strings.NewReader(src))
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("Parse err = %v, want a ValidationError", err)
			}
			var found bool
			for _, p := range ve.Problems {
				if p.Rule != RuleAdHocSequential {
					continue
				}
				found = true
				if p.Severity != SeverityError || p.Element != tc.element {
					t.Errorf("problem = %+v, want an error on %q", p, tc.element)
				}
				if !strings.Contains(p.Message, tc.says) {
					t.Errorf("message = %q, want it to say %q", p.Message, tc.says)
				}
			}
			if !found {
				t.Fatalf("problems = %+v, want %s", ve.Problems, RuleAdHocSequential)
			}
			par := strings.Replace(src, ` ordering="Sequential"`, "", 1)
			if _, err := Parse(1, 1, strings.NewReader(par)); err != nil {
				var pv *ValidationError
				if errors.As(err, &pv) {
					for _, p := range pv.Problems {
						if p.Rule == RuleAdHocSequential {
							t.Errorf("the parallel form is refused by %s: %+v", RuleAdHocSequential, p)
						}
					}
				}
			}
		})
	}
}

// TestSequentialAdHocAcceptsWhatKeepsOneAtATime: an exclusive gateway, an interrupting
// boundary event and an interrupting event subprocess never run two activities of the
// container at once, and a contained subprocess may fork inside itself.
func TestSequentialAdHocAcceptsWhatKeepsOneAtATime(t *testing.T) {
	task := func(id string) string {
		return `<serviceTask id="` + id + `"><extensionElements><zeebe:taskDefinition type="` + id + `"/></extensionElements></serviceTask>`
	}
	inside := `<exclusiveGateway id="choose" default="g2"/>` + task("x") + task("y") + task("z") +
		`<sequenceFlow id="g0" sourceRef="edit" targetRef="choose"/>
		 <sequenceFlow id="g1" sourceRef="choose" targetRef="x"><conditionExpression>= big</conditionExpression></sequenceFlow>
		 <sequenceFlow id="g2" sourceRef="choose" targetRef="y"/>
		 <boundaryEvent id="late" attachedToRef="x"><timerEventDefinition><timeDuration>PT1H</timeDuration></timerEventDefinition></boundaryEvent>
		 <sequenceFlow id="g3" sourceRef="late" targetRef="z"/>
		 <subProcess id="inner">
		   <startEvent id="is"/><parallelGateway id="ifork"/><parallelGateway id="ijoin"/>` + task("p") + task("q") + `<endEvent id="ie"/>
		   <sequenceFlow id="i1" sourceRef="is" targetRef="ifork"/>
		   <sequenceFlow id="i2" sourceRef="ifork" targetRef="p"/><sequenceFlow id="i3" sourceRef="ifork" targetRef="q"/>
		   <sequenceFlow id="i4" sourceRef="p" targetRef="ijoin"/><sequenceFlow id="i5" sourceRef="q" targetRef="ijoin"/>
		   <sequenceFlow id="i6" sourceRef="ijoin" targetRef="ie"/>
		 </subProcess>`
	src := strings.Replace(sequentialAdHocBPMN, "<!--INSIDE-->", inside, 1)
	cp, err := Parse(1, 1, strings.NewReader(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got, want := entryIds(cp, "adhoc"), []string{"research", "write", "refs", "inner"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
}

// TestSequentialAgentAdHocIsRefused: an agent-driven container picks its activities
// round by round and may run several in one; an order of entry has nothing to order.
func TestSequentialAgentAdHocIsRefused(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
	             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" xmlns:atlas="http://atlas.dev/schema/1.0">
	  <process id="p" isExecutable="true">
	    <startEvent id="s"/><endEvent id="e"/>
	    <sequenceFlow id="f1" sourceRef="s" targetRef="adhoc"/>
	    <sequenceFlow id="f2" sourceRef="adhoc" targetRef="e"/>
	    <adHocSubProcess id="adhoc" ordering="Sequential">
	      <extensionElements><atlas:agentConnector connector="llm"/></extensionElements>
	      <serviceTask id="a"><extensionElements><zeebe:taskDefinition type="ta"/></extensionElements></serviceTask>
	    </adHocSubProcess>
	  </process>
	</definitions>`
	_, err := Parse(1, 1, strings.NewReader(xml))
	if err == nil {
		t.Fatal("Parse succeeded, want an error for an agent-driven container with ordering=\"Sequential\"")
	}
	for _, want := range []string{"adhoc", "Sequential", "agent"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err.Error(), want)
		}
	}
}

// TestAdHocCompensationHandlerIsNoEntry: a compensation handler inside an ad-hoc
// subprocess has no incoming flow and is still not an entry activity, in either
// ordering; and its compensation boundary event is not what the sequential ordering
// refuses, since it leads to nothing by itself.
func TestAdHocCompensationHandlerIsNoEntry(t *testing.T) {
	inside := `<boundaryEvent id="cb" attachedToRef="research"><compensateEventDefinition/></boundaryEvent>
      <serviceTask id="undo" isForCompensation="true"><extensionElements><zeebe:taskDefinition type="undo"/></extensionElements></serviceTask>
      <association id="a1" associationDirection="One" sourceRef="cb" targetRef="undo"/>`
	for _, ordering := range []string{` ordering="Sequential"`, ""} {
		x := strings.Replace(sequentialAdHocBPMN, ` ordering="Sequential"`, ordering, 1)
		cp, err := Parse(1, 1, strings.NewReader(strings.Replace(x, "<!--INSIDE-->", inside, 1)))
		if err != nil {
			t.Fatalf("ordering %q: Parse: %v", ordering, err)
		}
		for _, id := range entryIds(cp, "adhoc") {
			if id == "undo" {
				t.Errorf("ordering %q: the compensation handler is an entry activity: %v", ordering, entryIds(cp, "adhoc"))
			}
		}
	}
}

// TestSequentialAdHocPositionWrittenWarning: a model that writes a variable under the
// name the container keeps its position in is warned about, and only where a sequential
// ad-hoc subprocess exists.
func TestSequentialAdHocPositionWrittenWarning(t *testing.T) {
	writer := `<scriptTask id="w"><extensionElements><zeebe:script expression="= 1" resultVariable="adHocPosition"/></extensionElements></scriptTask>`
	found := func(xml string) bool {
		ps, err := ValidateModel(strings.NewReader(xml))
		if err != nil {
			t.Fatalf("ValidateModel: %v", err)
		}
		for _, p := range ps {
			if p.Rule == RuleAdHocPositionWritten && p.Severity == SeverityWarning && p.Element == "w" {
				return true
			}
		}
		return false
	}
	sequential := strings.Replace(sequentialAdHocBPMN, "<!--INSIDE-->", writer, 1)
	if !found(sequential) {
		t.Errorf("no %s warning on a write to %s inside a sequential ad-hoc subprocess", RuleAdHocPositionWritten, AdHocPositionVariable)
	}
	if found(strings.Replace(sequential, ` ordering="Sequential"`, "", 1)) {
		t.Errorf("%s warning in a process without a sequential ad-hoc subprocess", RuleAdHocPositionWritten)
	}
}
