package engine_test

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// Resolving an incident raised because a write was past its budget (ADR-0294) cannot
// write the value again yet (#1123). Until it can, resolving must leave the instance
// exactly where it was and raise the same incident again. These cases pin that at every
// site where a model's or a worker's value is refused for its size.
//
// Before, the incident was deleted and the resume went by the element's type. For most
// types nothing ran, which left the element standing with no incident at all. For two
// it ran something that did harm: a user task whose input mapping was refused was
// created without that input, one whose output mapping was refused asked its question a
// second time, and a call activity whose output was refused started its child again.

const refusedLimit = 64

// refusedBig is forty characters; doubled by `big + big` it is past refusedLimit, alone
// it is not.
var refusedBig = `"` + strings.Repeat("x", 40) + `"`

func refusedXML(t *testing.T, key uint64, body string) *compiler.CompiledProcess {
	t.Helper()
	cp, err := compiler.Parse(key, 1, strings.NewReader(`<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
  xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" id="defs">`+body+`
</bpmn:definitions>`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return cp
}

// refusedLinear is start → t → end, with task the XML of an element whose id is t.
func refusedLinear(pid, extra, task string) string {
	return extra + `<bpmn:process id="` + pid + `" isExecutable="true">
<bpmn:startEvent id="start"/>` + task + `<bpmn:endEvent id="end"/>
<bpmn:sequenceFlow id="f1" sourceRef="start" targetRef="t"/>
<bpmn:sequenceFlow id="f2" sourceRef="t" targetRef="end"/></bpmn:process>`
}

// refusedWorld is everything resolving must leave alone: the incidents by element, the
// live element instances, the open jobs, the finished instances and the root's variable
// history.
type refusedWorld struct {
	Incidents []string
	Elements  []string
	OpenJobs  int64
	Finished  int
	RootVars  []string
}

func refusedSnapshot(t *testing.T, st *state.Store, cps map[uint64]*compiler.CompiledProcess) refusedWorld {
	t.Helper()
	var w refusedWorld
	for k, v := range incidents(t, st) {
		w.Incidents = append(w.Incidents, fmt.Sprintf("%d reason=%d element=%d", k, v.Reason, v.ElementId))
	}
	sort.Strings(w.Incidents)
	if err := st.ActiveProcessInstances(func(key uint64, v *model.ProcessInstanceValue) error {
		return st.ElementInstancesOfProcess(key, func(elKey uint64) error {
			ei, ok, err := st.GetElementInstance(elKey)
			if err != nil || !ok {
				return err
			}
			w.Elements = append(w.Elements, fmt.Sprintf("%d %s mi=%d", elKey, cps[v.ProcessDefKey].ElementBpmnId(ei.ElementId), ei.MultiInstance))
			return nil
		})
	}); err != nil {
		t.Fatalf("ActiveProcessInstances: %v", err)
	}
	sort.Strings(w.Elements)
	var err error
	if w.OpenJobs, err = st.OpenJobs(); err != nil {
		t.Fatalf("OpenJobs: %v", err)
	}
	w.Finished = len(completedInstances(t, st))
	w.RootVars = variableSnapshots(t, st, model.NewKey(1, 1))
	return w
}

type refusedCase struct {
	name  string
	procs func(t *testing.T) []*compiler.CompiledProcess
	// drive brings the instance to the refusal after it started; nil when starting it
	// is enough.
	drive func(t *testing.T, p *engine.Processor, st *state.Store)
}

func completeEveryJob(t *testing.T, p *engine.Processor, st *state.Store, outs ...model.VariableValue) {
	t.Helper()
	var keys []uint64
	if err := st.AllActivatableJobs(func(k uint64) error { keys = append(keys, k); return nil }); err != nil {
		t.Fatalf("AllActivatableJobs: %v", err)
	}
	if len(keys) == 0 {
		t.Fatal("no job to complete")
	}
	for _, k := range keys {
		p.CompleteJob(k, outs...)
	}
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
}

func publishLarge(t *testing.T, p *engine.Processor, _ *state.Store) {
	t.Helper()
	p.PublishMessage("go", "k", model.VariableValue{Name: "payload", Kind: model.VarString, Text: `"` + strings.Repeat("y", 80) + `"`})
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
}

func refusedCases() []refusedCase {
	one := func(pid, extra, task string) func(t *testing.T) []*compiler.CompiledProcess {
		return func(t *testing.T) []*compiler.CompiledProcess {
			return []*compiler.CompiledProcess{refusedXML(t, 7, refusedLinear(pid, extra, task))}
		}
	}
	service := func(ext string) string {
		return `<bpmn:serviceTask id="t"><bpmn:extensionElements><zeebe:taskDefinition type="w" retries="3"/>` + ext + `</bpmn:extensionElements></bpmn:serviceTask>`
	}
	user := func(ext string) string {
		return `<bpmn:userTask id="t"><bpmn:extensionElements>` + ext + `</bpmn:extensionElements></bpmn:userTask>`
	}
	loop := func(sequential string) string {
		return `<bpmn:scriptTask id="t"><bpmn:extensionElements><zeebe:script expression="= item" resultVariable="r"/></bpmn:extensionElements>
<bpmn:multiInstanceLoopCharacteristics isSequential="` + sequential + `"><bpmn:extensionElements><zeebe:loopCharacteristics inputCollection="= [1, 2]" inputElement="item" outputCollection="results" outputElement="= big + big"/></bpmn:extensionElements></bpmn:multiInstanceLoopCharacteristics></bpmn:scriptTask>`
	}
	const message = `<bpmn:message id="m" name="go"><bpmn:extensionElements><zeebe:subscription correlationKey="= &quot;k&quot;"/></bpmn:extensionElements></bpmn:message>`
	const inputBig = `<zeebe:ioMapping><zeebe:input source="= big + big" target="local"/></zeebe:ioMapping>`
	const outputBig = `<zeebe:ioMapping><zeebe:output source="= big + big" target="out"/></zeebe:ioMapping>`

	return []refusedCase{
		{name: "a job's result", procs: one("job", "", service("")),
			drive: func(t *testing.T, p *engine.Processor, st *state.Store) {
				completeEveryJob(t, p, st, model.VariableValue{Name: "result", Kind: model.VarString, Text: `"` + strings.Repeat("y", 80) + `"`})
			}},
		{name: "a script's result", procs: one("script", "",
			`<bpmn:scriptTask id="t"><bpmn:extensionElements><zeebe:script expression="= big + big" resultVariable="r"/></bpmn:extensionElements></bpmn:scriptTask>`)},
		{name: "a service task's input mapping", procs: one("service-in", "", service(inputBig))},
		{name: "a service task's output mapping", procs: one("service-out", "", service(outputBig)),
			drive: func(t *testing.T, p *engine.Processor, st *state.Store) { completeEveryJob(t, p, st) }},
		{name: "a user task's input mapping", procs: one("user-in", "", user(inputBig))},
		{name: "a user task's output mapping", procs: one("user-out", "", user(outputBig)),
			drive: func(t *testing.T, p *engine.Processor, st *state.Store) { completeEveryJob(t, p, st) }},
		{name: "a message catch's payload", procs: one("catch", message,
			`<bpmn:intermediateCatchEvent id="t"><bpmn:messageEventDefinition messageRef="m"/></bpmn:intermediateCatchEvent>`),
			drive: publishLarge},
		{name: "a receive task's payload", procs: one("receive", message, `<bpmn:receiveTask id="t" messageRef="m"/>`),
			drive: publishLarge},
		{name: "a call activity's output", procs: func(t *testing.T) []*compiler.CompiledProcess {
			return []*compiler.CompiledProcess{
				refusedXML(t, 7, refusedLinear("caller", "",
					`<bpmn:callActivity id="t"><bpmn:extensionElements><zeebe:calledElement processId="callee" propagateAllChildVariables="false"/>`+outputBig+`</bpmn:extensionElements></bpmn:callActivity>`)),
				refusedXML(t, 8, `<bpmn:process id="callee" isExecutable="true">
<bpmn:startEvent id="cs"/><bpmn:endEvent id="ce"/><bpmn:sequenceFlow id="cf" sourceRef="cs" targetRef="ce"/></bpmn:process>`),
			}
		}},
		{name: "a parallel loop's round", procs: one("parallel", "", loop("false"))},
		{name: "a sequential loop's round", procs: one("sequential", "", loop("true"))},
	}
}

// refusedStart deploys procs on a fresh processor over h at the refused budget and
// recovers it.
func refusedStart(t *testing.T, h *harness, clk *fixedClock, procs []*compiler.CompiledProcess) *engine.Processor {
	t.Helper()
	p := engine.New(1, h.log, h.store, clk)
	p.SetJobNotifier(func(int32) {})
	p.SetMaxVariable(refusedLimit)
	for _, cp := range procs {
		p.Deploy(cp)
	}
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	return p
}

// TestResolvingARefusedWriteRaisesItAgain: at every site, raising the limit and
// resolving leaves the instance as it was — no element moves, no job is created, no
// instance starts or ends, no variable is written — and the same incident is there
// again, on the same element, raised at the resolve and saying why. Resolving a second
// time does the same and does not grow the message. A replay of the log from nothing
// reaches the same incident.
func TestResolvingARefusedWriteRaisesItAgain(t *testing.T) {
	for _, tc := range refusedCases() {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h := openHarness(t, dir)
			clk := &fixedClock{t: 1_000}
			procs := tc.procs(t)
			byKey := map[uint64]*compiler.CompiledProcess{}
			for _, cp := range procs {
				byKey[cp.Key] = cp
			}
			p := refusedStart(t, h, clk, procs)
			p.CreateInstance(procs[0].Key, model.VariableValue{Name: "big", Kind: model.VarString, Text: refusedBig})
			if err := p.RunUntilIdle(); err != nil {
				t.Fatalf("RunUntilIdle: %v", err)
			}
			if tc.drive != nil {
				tc.drive(t, p, h.store)
			}

			before := refusedSnapshot(t, h.store, byKey)
			refused := incidents(t, h.store)
			if len(refused) != 1 {
				t.Fatalf("incidents before resolving = %d, want the one refusal", len(refused))
			}
			var elKey uint64
			var original model.IncidentValue
			for k, v := range refused {
				elKey, original = k, v
			}
			if original.Reason != model.IncidentVariableTooLarge {
				t.Fatalf("reason = %v, want VariableTooLarge — the case does not reach the refusal", original.Reason)
			}

			// The operator does what the message says: raises the limit, then resolves.
			p.SetMaxVariable(1 << 20)
			p.SetMaxCollection(1 << 20)
			for round := 1; round <= 2; round++ {
				clk.t = 1_000 + int64(round)*1_000
				p.ResolveIncident(elKey, 1)
				if err := p.RunUntilIdle(); err != nil {
					t.Fatalf("RunUntilIdle after resolve %d: %v", round, err)
				}
				if after := refusedSnapshot(t, h.store, byKey); !reflect.DeepEqual(after, before) {
					t.Fatalf("resolve %d changed the instance:\nbefore %+v\nafter  %+v", round, before, after)
				}
				again := incidents(t, h.store)[elKey]
				if again.RaisedAt != clk.t {
					t.Errorf("resolve %d: raised at %d, want %d — the incident is raised again at the resolve", round, again.RaisedAt, clk.t)
				}
				if again.ElementId != original.ElementId || again.ProcessInstanceKey != original.ProcessInstanceKey || again.JobKey != original.JobKey {
					t.Errorf("resolve %d: incident %+v, want it on the same element as %+v", round, again, original)
				}
				if !strings.HasPrefix(again.Message, "Resolving cannot write this value again") ||
					strings.Count(again.Message, "Resolving cannot write this value again") != 1 {
					t.Errorf("resolve %d: message = %q, want it to say once that resolving cannot write the value", round, again.Message)
				}
				if !strings.HasSuffix(again.Message, original.Message) {
					t.Errorf("resolve %d: message = %q, want it to keep the refusal %q, which names the variable and both sizes", round, again.Message, original.Message)
				}
			}
			want := incidents(t, h.store)[elKey]
			h.close(t)

			h = openHarness(t, dir)
			defer h.close(t)
			p = refusedStart(t, h, clk, procs)
			if err := p.RunUntilIdle(); err != nil {
				t.Fatalf("RunUntilIdle after the restart: %v", err)
			}
			if got := incidents(t, h.store); len(got) != 1 || !reflect.DeepEqual(got[elKey], want) {
				t.Errorf("after the restart: incidents = %+v, want only %+v", got, want)
			}
			if after := refusedSnapshot(t, h.store, byKey); !reflect.DeepEqual(after, before) {
				t.Errorf("after the restart:\nbefore %+v\nafter  %+v", before, after)
			}
		})
	}
}
