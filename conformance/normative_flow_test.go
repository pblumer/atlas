package conformance

import (
	"testing"

	"github.com/pblumer/atlas/model"
)

// CON2 oracles for register rows FLOW-12 (unstructured cycles) and FLOW-16 (process
// completion). The expected counts follow from the clause text, not from a run of the
// engine: a token traverses the cycle until the condition sends it out, and an instance
// completes when no token is left in it and no activity is active (clause 13.2).

// con2CycleModel is a cycle with two entry points, A and B: an exclusive gateway after
// "init" sends the token to A when the variable entry is "a" and to B otherwise. A
// increments n, B passes, and the gateway "again" after B returns the token to A while
// n < 3 and to the end otherwise. A has two incoming flows (from "enter" and from
// "again"), B has two (from "enter" and from A), and none of them is joined by a gateway:
// the cycle is not a structured loop (WCP-10, Arbitrary Cycles).
func con2CycleModel(entry string) []byte {
	F := con2Flow
	script := func(id, expression, result string) string {
		return `<scriptTask id="` + id + `"><extensionElements><zeebe:script expression="` + expression +
			`" resultVariable="` + result + `"/></extensionElements></scriptTask>`
	}
	return con2Defs("", `<startEvent id="s"/>`+
		script("init", `= &quot;`+entry+`&quot;`, "entry")+
		script("zero", "= 0", "n")+
		`<exclusiveGateway id="enter" default="toB"/>`+
		script("A", "= n + 1", "n")+
		script("B", "= n", "seen")+
		`<exclusiveGateway id="again" default="out"/><endEvent id="end"/>`+
		F("f0", "s", "init")+F("f1", "init", "zero")+F("f2", "zero", "enter")+
		con2CondFlow("toA", "enter", "A", `= entry = "a"`)+F("toB", "enter", "B")+
		F("ab", "A", "B")+F("bg", "B", "again")+
		con2CondFlow("back", "again", "A", "= n &lt; 3")+F("out", "again", "end"))
}

// TestCON2UnstructuredCycleRunsUntilItsConditionSendsTheTokenOut: entered at A the token
// runs A, B, "again" three times (n = 1, 2, 3) and leaves; entered at B it first passes
// B and "again" with n = 0, goes back to A, and then runs the same three rounds. Either
// way the instance completes with n = 3 and one end.
func TestCON2UnstructuredCycleRunsUntilItsConditionSendsTheTokenOut(t *testing.T) {
	for _, tc := range []struct {
		entry    string
		visits   map[string]int
		lastSeen string
	}{
		{entry: "a", visits: map[string]int{"A": 3, "B": 3, "again": 3, "end": 1}, lastSeen: "3"},
		{entry: "b", visits: map[string]int{"A": 3, "B": 4, "again": 4, "end": 1}, lastSeen: "3"},
	} {
		t.Run("entry-"+tc.entry, func(t *testing.T) {
			got := con2Run(t, con2CycleModel(tc.entry))
			if got.State != model.PICompleted {
				t.Fatalf("state %v, want completed", got.State)
			}
			con2Expect(t, "FLOW-12 §13.2 / WCP-10", got, tc.visits)
			if got.Variables["n"] != "3" || got.Variables["seen"] != tc.lastSeen {
				t.Errorf("variables n=%q seen=%q, want n=3 seen=%s", got.Variables["n"], got.Variables["seen"], tc.lastSeen)
			}
		})
	}
}

// TestCON2InstanceCompletesOnlyWhenNoTokenIsLeft: a parallel split sends one token to an
// end event at once and the other to a task that waits. The first end event consumes only
// its own token; the instance stays active while the task waits and completes when the
// task completes and its token reaches the second end event (clause 13.2; WCP-11,
// Implicit Termination).
func TestCON2InstanceCompletesOnlyWhenNoTokenIsLeft(t *testing.T) {
	xml := con2Defs("", `<startEvent id="s"/><parallelGateway id="fork"/>`+con2Wait("wait")+
		`<endEvent id="early"/><endEvent id="late"/>`+
		con2Flow("f0", "s", "fork")+con2Flow("f1", "fork", "early")+con2Flow("f2", "fork", "wait")+
		con2Flow("f3", "wait", "late"))

	waiting := con2Run(t, xml)
	if waiting.State != model.PIActive {
		t.Fatalf("after the first end event: state %v, want active (a task still waits)", waiting.State)
	}
	con2Expect(t, "FLOW-16 §13.2", waiting, map[string]int{"early": 1, "late": 0})

	done := con2Run(t, xml, Complete("wait"))
	if done.State != model.PICompleted {
		t.Fatalf("after the task completed: state %v, want completed", done.State)
	}
	con2Expect(t, "FLOW-16 §13.2", done, map[string]int{"early": 1, "wait": 1, "late": 1})
}

// TestCON2InstanceWaitsForARunningEventSubprocess: a non-interrupting event subprocess
// started while the main flow runs is part of the instance. When the main flow reaches its
// end event while the handler's task still waits, the instance stays active, and it
// completes when the handler ends (clause 13.2: no token and no active activity left).
func TestCON2InstanceWaitsForARunningEventSubprocess(t *testing.T) {
	xml := con2Defs("", `<startEvent id="s"/>`+con2Wait("main")+`<endEvent id="end"/>`+
		`<subProcess id="handler" triggeredByEvent="true">`+
		`<startEvent id="raised" isInterrupting="false"><conditionalEventDefinition>`+
		`<condition>= alarm = true</condition></conditionalEventDefinition></startEvent>`+
		con2Wait("handle")+`<endEvent id="handled"/>`+
		con2Flow("h1", "raised", "handle")+con2Flow("h2", "handle", "handled")+
		`</subProcess>`+
		con2Flow("f0", "s", "main")+con2Flow("f1", "main", "end"))

	open := con2Run(t, xml, SetVariable("alarm", "true"), Complete("main"))
	if open.State != model.PIActive {
		t.Fatalf("main flow ended, handler waiting: state %v, want active", open.State)
	}
	con2Expect(t, "FLOW-16 §13.2", open, map[string]int{"end": 1, "raised": 1, "handled": 0})

	done := con2Run(t, xml, SetVariable("alarm", "true"), Complete("main"), Complete("handle"))
	if done.State != model.PICompleted {
		t.Fatalf("handler ended too: state %v, want completed", done.State)
	}
	con2Expect(t, "FLOW-16 §13.2", done, map[string]int{"end": 1, "handled": 1})
}
