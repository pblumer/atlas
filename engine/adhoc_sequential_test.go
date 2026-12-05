package engine_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// sequentialAdHocXML is the book-chapter example: a sequential ad-hoc subprocess whose
// entry activities are, in the order the document states them, research (a service
// task), write (a user task, which a sequence flow leads on to edit) and refs. The
// completion condition holds once a variable "done" is true.
const sequentialAdHocXML = `<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
  <process id="chapter" isExecutable="true">
    <startEvent id="s"/><endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="adhoc"/>
    <sequenceFlow id="f2" sourceRef="adhoc" targetRef="after"/>
    <sequenceFlow id="f3" sourceRef="after" targetRef="e"/>
    <userTask id="after"/>
    <adHocSubProcess id="adhoc" ordering="Sequential">
      <completionCondition>= done = true</completionCondition>
      <serviceTask id="research"><extensionElements><zeebe:taskDefinition type="research"/></extensionElements></serviceTask>
      <userTask id="write"/>
      <serviceTask id="edit"><extensionElements><zeebe:taskDefinition type="edit"/></extensionElements></serviceTask>
      <serviceTask id="refs"><extensionElements><zeebe:taskDefinition type="refs"/></extensionElements></serviceTask>
      <sequenceFlow id="w1" sourceRef="write" targetRef="edit"/>
    </adHocSubProcess>
  </process>
</definitions>`

// sequentialAdHocInterruptXML adds an interrupting message event subprocess to the
// container.
const sequentialAdHocInterruptXML = `<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
  <message id="Msg_stop" name="stop"><extensionElements><zeebe:subscription correlationKey="= caseId"/></extensionElements></message>
  <process id="chapter-stop" isExecutable="true">
    <startEvent id="s"/><endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="adhoc"/>
    <sequenceFlow id="f2" sourceRef="adhoc" targetRef="after"/>
    <sequenceFlow id="f3" sourceRef="after" targetRef="e"/>
    <userTask id="after"/>
    <adHocSubProcess id="adhoc" ordering="Sequential">
      <serviceTask id="research"><extensionElements><zeebe:taskDefinition type="research"/></extensionElements></serviceTask>
      <serviceTask id="refs"><extensionElements><zeebe:taskDefinition type="refs"/></extensionElements></serviceTask>
      <subProcess id="stopped" triggeredByEvent="true">
        <startEvent id="ss"><messageEventDefinition messageRef="Msg_stop"/></startEvent>
        <userTask id="tidy"/>
        <endEvent id="se"/>
        <sequenceFlow id="s1" sourceRef="ss" targetRef="tidy"/>
        <sequenceFlow id="s2" sourceRef="tidy" targetRef="se"/>
      </subProcess>
    </adHocSubProcess>
  </process>
</definitions>`

// workOf lists the BPMN ids of the live activities of an instance that hold a job: the
// work that is under way. Containers and waiting triggers hold none.
func workOf(t *testing.T, s *state.Store, cp *compiler.CompiledProcess, piKey uint64) []string {
	t.Helper()
	var out []string
	if err := s.ElementInstancesOfProcess(piKey, func(elKey uint64) error {
		ei, ok, err := s.GetElementInstance(elKey)
		if err != nil || !ok {
			return err
		}
		if _, has, err := s.JobOfElement(elKey); err != nil {
			return err
		} else if has {
			out = append(out, cp.ElementBpmnId(ei.ElementId))
		}
		return nil
	}); err != nil {
		t.Fatalf("ElementInstancesOfProcess: %v", err)
	}
	return out
}

// finishAt completes the job of the one live element with this BPMN id.
func finishAt(t *testing.T, p *engine.Processor, s *state.Store, cp *compiler.CompiledProcess, piKey uint64, bpmnID string, outputs ...model.VariableValue) {
	t.Helper()
	var job uint64
	if err := s.ElementInstancesOfProcess(piKey, func(elKey uint64) error {
		ei, ok, err := s.GetElementInstance(elKey)
		if err != nil || !ok || cp.ElementBpmnId(ei.ElementId) != bpmnID {
			return err
		}
		k, has, err := s.JobOfElement(elKey)
		if has {
			job = k
		}
		return err
	}); err != nil {
		t.Fatalf("ElementInstancesOfProcess: %v", err)
	}
	if job == 0 {
		t.Fatalf("no live job at %q; work under way: %v", bpmnID, workOf(t, s, cp, piKey))
	}
	p.CompleteJob(job, outputs...)
	settle(t, p, "finish "+bpmnID)
}

// positionOf reads the adHocPosition variable of the live ad-hoc container, or "" when
// there is none.
func positionOf(t *testing.T, s *state.Store, cp *compiler.CompiledProcess, piKey uint64) string {
	t.Helper()
	var text string
	if err := s.ElementInstancesOfProcess(piKey, func(elKey uint64) error {
		ei, ok, err := s.GetElementInstance(elKey)
		if err != nil || !ok || ei.BpmnElementType != uint8(compiler.TypeAdHocSubProcess) {
			return err
		}
		if v := readVar(t, s, elKey, engine.AdHocPositionVariable); v != nil {
			text = v.Text
		}
		return nil
	}); err != nil {
		t.Fatalf("ElementInstancesOfProcess: %v", err)
	}
	return text
}

func startSequential(t *testing.T, h *harness, xml string, vars ...model.VariableValue) (*engine.Processor, *compiler.CompiledProcess, uint64) {
	t.Helper()
	cp := parseXML(t, 60, xml)
	p := engine.New(1, h.log, h.store, &fixedClock{t: 1_000})
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.Deploy(cp)
	p.CreateInstance(cp.Key, vars...)
	settle(t, p, "create")
	return p, cp, singleActiveInstance(t, h.store)
}

func expectWork(t *testing.T, h *harness, cp *compiler.CompiledProcess, piKey uint64, step string, want ...string) {
	t.Helper()
	if got := workOf(t, h.store, cp, piKey); !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: work under way = %v, want %v", step, got, want)
	}
}

// TestSequentialAdHocRunsOneEntryAtATime: the entry activities start one after the
// other in the order of the document, each when the scope has nothing running. An
// activity a sequence flow leads on to belongs to the turn of the entry it follows.
// The container keeps the position of the entry whose turn it is.
func TestSequentialAdHocRunsOneEntryAtATime(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp, pi := startSequential(t, h, sequentialAdHocXML)

	expectWork(t, h, cp, pi, "on entry", "research")
	if got := positionOf(t, h.store, cp, pi); got != "1" {
		t.Errorf("position on entry = %q, want 1", got)
	}
	finishAt(t, p, h.store, cp, pi, "research")
	expectWork(t, h, cp, pi, "after research", "write")
	finishAt(t, p, h.store, cp, pi, "write")
	expectWork(t, h, cp, pi, "after write", "edit")
	if got := positionOf(t, h.store, cp, pi); got != "2" {
		t.Errorf("position while the second entry's flow runs = %q, want 2", got)
	}
	finishAt(t, p, h.store, cp, pi, "edit")
	expectWork(t, h, cp, pi, "after edit", "refs")
	if got := positionOf(t, h.store, cp, pi); got != "3" {
		t.Errorf("position at the last entry = %q, want 3", got)
	}
	finishAt(t, p, h.store, cp, pi, "refs")
	// Every entry has had its turn: the container completes and its scope is dropped.
	expectWork(t, h, cp, pi, "after refs", "after")
	if got := positionOf(t, h.store, cp, pi); got != "" {
		t.Errorf("position after the container completed = %q, want none", got)
	}
}

// TestSequentialAdHocCompletionConditionEndsTheSequence: the condition is weighed after
// each activity. When it holds, the container completes without starting a further
// entry.
func TestSequentialAdHocCompletionConditionEndsTheSequence(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp, pi := startSequential(t, h, sequentialAdHocXML)
	finishAt(t, p, h.store, cp, pi, "research", boolVar("done", true))
	expectWork(t, h, cp, pi, "after research said done", "after")
}

// TestSequentialAdHocCompletionConditionStopsAFlow: an activity that completes into a
// sequence flow while the condition holds does not set off what the flow leads to —
// "completes without executing further inner Activities" (clause 13.3.5). The container
// completes once.
func TestSequentialAdHocCompletionConditionStopsAFlow(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp, pi := startSequential(t, h, sequentialAdHocXML)
	finishAt(t, p, h.store, cp, pi, "research")
	finishAt(t, p, h.store, cp, pi, "write", boolVar("done", true))
	expectWork(t, h, cp, pi, "after write said done", "after")
	if got, want := liveElementsOf(t, h.store, cp, pi), []string{"after"}; !reflect.DeepEqual(got, want) {
		t.Errorf("live elements = %v, want %v", got, want)
	}
	finishAt(t, p, h.store, cp, pi, "after")
	if n := len(completedInstances(t, h.store)); n != 1 {
		t.Errorf("completed instances = %d, want 1", n)
	}
}

// TestSequentialAdHocConditionReadsThePosition: the position is a variable of the
// container's scope, so a completion condition can say "after the second entry".
func TestSequentialAdHocConditionReadsThePosition(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	xml := strings.Replace(sequentialAdHocXML, "= done = true", "= adHocPosition &gt;= 2", 1)
	p, cp, pi := startSequential(t, h, xml)
	finishAt(t, p, h.store, cp, pi, "research")
	expectWork(t, h, cp, pi, "after the first entry", "write")
	finishAt(t, p, h.store, cp, pi, "write")
	// The second entry has completed: the condition holds, so neither edit, which the
	// flow leads to, nor refs starts.
	expectWork(t, h, cp, pi, "after the second entry", "after")
}

// TestSequentialAdHocRecovers: the position is an event in the log. A second processor
// that replays the log goes on with the entry whose turn it is.
func TestSequentialAdHocRecovers(t *testing.T) {
	dir := t.TempDir()
	h := openHarness(t, dir)
	p, cp, pi := startSequential(t, h, sequentialAdHocXML)
	finishAt(t, p, h.store, cp, pi, "research")
	expectWork(t, h, cp, pi, "before the restart", "write")
	h.close(t)

	h2 := openHarness(t, dir)
	defer h2.close(t)
	p2 := engine.New(1, h2.log, h2.store, &fixedClock{t: 2_000})
	p2.Deploy(cp)
	if err := p2.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	settle(t, p2, "recover")
	expectWork(t, h2, cp, pi, "after the restart", "write")
	if got := positionOf(t, h2.store, cp, pi); got != "2" {
		t.Errorf("position after the restart = %q, want 2", got)
	}
	finishAt(t, p2, h2.store, cp, pi, "write")
	finishAt(t, p2, h2.store, cp, pi, "edit")
	expectWork(t, h2, cp, pi, "after edit", "refs")
	finishAt(t, p2, h2.store, cp, pi, "refs")
	expectWork(t, h2, cp, pi, "after refs", "after")
}

// TestSequentialAdHocInterruptedDoesNotGoOn: an interrupting event subprocess inside the
// container takes its scope over. When the handler ends, the container completes; the
// entry that had not had its turn does not start.
func TestSequentialAdHocInterruptedDoesNotGoOn(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp, pi := startSequential(t, h, sequentialAdHocInterruptXML, numVar("caseId", "7"))
	expectWork(t, h, cp, pi, "on entry", "research")
	p.PublishMessage("stop", "7")
	settle(t, p, "stop")
	expectWork(t, h, cp, pi, "after the interrupt", "tidy")
	finishAt(t, p, h.store, cp, pi, "tidy")
	expectWork(t, h, cp, pi, "after the handler", "after")
}

// TestSequentialAdHocPositionThatIsNoPositionEndsTheSequence: the position is a
// variable, so something may overwrite it. A value that is not a position among the
// entries reads as "every entry has started": the container completes when its scope
// drains, and starts nothing twice.
func TestSequentialAdHocPositionThatIsNoPositionEndsTheSequence(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p, cp, pi := startSequential(t, h, sequentialAdHocXML)
	finishAt(t, p, h.store, cp, pi, "research", model.VariableValue{Name: engine.AdHocPositionVariable, Kind: model.VarString, Text: "soon"})
	expectWork(t, h, cp, pi, "after the position was overwritten", "after")
}

// adHocCompensationXML is an ad-hoc subprocess whose activity research has a
// compensation handler, undo; a flow leads from research to an event that compensates
// it. ORDERING is replaced by the ordering attribute.
const adHocCompensationXML = `<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
  <process id="comp" isExecutable="true">
    <startEvent id="s"/><endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="adhoc"/>
    <sequenceFlow id="f2" sourceRef="adhoc" targetRef="e"/>
    <adHocSubProcess id="adhoc"ORDERING>
      <serviceTask id="research"><extensionElements><zeebe:taskDefinition type="research"/></extensionElements></serviceTask>
      <boundaryEvent id="cb" attachedToRef="research"><compensateEventDefinition/></boundaryEvent>
      <serviceTask id="undo" isForCompensation="true"><extensionElements><zeebe:taskDefinition type="undo"/></extensionElements></serviceTask>
      <association id="a1" associationDirection="One" sourceRef="cb" targetRef="undo"/>
      <intermediateThrowEvent id="throw"><compensateEventDefinition activityRef="research"/></intermediateThrowEvent>
      <sequenceFlow id="w1" sourceRef="research" targetRef="throw"/>
      <serviceTask id="refs"><extensionElements><zeebe:taskDefinition type="refs"/></extensionElements></serviceTask>
    </adHocSubProcess>
  </process>
</definitions>`

// TestAdHocCompensationHandlerRunsOnlyWhenCompensated: a compensation handler inside an
// ad-hoc subprocess is not one of its entry activities. It used to be started on entry
// and again by the compensation, in the parallel ordering. In the sequential ordering
// it has no turn of its own and runs within the turn of the activity it compensates.
func TestAdHocCompensationHandlerRunsOnlyWhenCompensated(t *testing.T) {
	for _, tc := range []struct {
		name, ordering string
		steps          [][]string // work under way on entry, after research, after undo
	}{
		{"parallel", "", [][]string{{"research", "refs"}, {"refs", "undo"}, {"refs"}}},
		{"sequential", ` ordering="Sequential"`, [][]string{{"research"}, {"undo"}, {"refs"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := openHarness(t, t.TempDir())
			defer h.close(t)
			p, cp, pi := startSequential(t, h, strings.Replace(adHocCompensationXML, "ORDERING", tc.ordering, 1))
			expectWork(t, h, cp, pi, "on entry", tc.steps[0]...)
			finishAt(t, p, h.store, cp, pi, "research")
			expectWork(t, h, cp, pi, "after research", tc.steps[1]...)
			finishAt(t, p, h.store, cp, pi, "undo")
			expectWork(t, h, cp, pi, "after undo", tc.steps[2]...)
			finishAt(t, p, h.store, cp, pi, "refs")
			live := 0
			if err := h.store.ActiveProcessInstances(func(uint64, *model.ProcessInstanceValue) error { live++; return nil }); err != nil {
				t.Fatalf("ActiveProcessInstances: %v", err)
			}
			if live != 0 {
				t.Fatalf("live instances = %d, want 0: the container did not complete", live)
			}
		})
	}
}
