package conformance

import (
	"testing"

	"github.com/pblumer/atlas/model"
)

// CON3 restart cases for the two rows whose loops end on a completion condition.
//
// ACT-13: an ad-hoc sub-process whose completion condition is read after each inner
// activity completes; when it holds, no further inner activity starts, the running ones
// are cancelled unless cancelRemainingInstances is false, and the container completes
// once (ADR-0138).
//
// ACT-18: a sequential multi-instance activity with a completion condition and an
// output collection (ADR-0077); when the condition holds, no further iteration starts.
//
// Each case restarts from the log into a fresh store while the loop has work running,
// and the condition becomes true only after the restart, on the recovered engine.

// con3AdHoc: seed sets done to "no"; the ad-hoc sub-process holds the waiting tasks a
// and b and completes when done is "yes" (the driver writes job outputs as strings);
// after runs once it has completed.
func con3AdHoc(cancelRemaining string) []byte {
	F := con2Flow
	return con2Defs("", `<startEvent id="s"/>`+
		`<scriptTask id="seed"><extensionElements><zeebe:script expression="= &quot;no&quot;" resultVariable="done"/></extensionElements></scriptTask>`+
		`<adHocSubProcess id="adhoc"`+cancelRemaining+`><completionCondition>= done = &quot;yes&quot;</completionCondition>`+
		con2Wait("a")+con2Wait("b")+`</adHocSubProcess>`+
		con2Script("after")+`<endEvent id="end"/>`+
		F("f0", "s", "seed")+F("f1", "seed", "adhoc")+F("f2", "adhoc", "after")+F("f3", "after", "end"))
}

// TestCON3AdHocCompletionConditionAfterARestart (ACT-13) restarts while a and b both
// run. After the restart a completes with done = "yes": b is cancelled, and the
// sub-process completes once.
func TestCON3AdHocCompletionConditionAfterARestart(t *testing.T) {
	got := con3Restart(t, con3AdHoc(""), 2, Complete("a", Str("done", "yes")))
	if got.State != model.PICompleted {
		t.Fatalf("after a: state %v, want completed (b cancelled); path=%v", got.State, got.Path)
	}
	con2Expect(t, "ACT-13 restart", got, map[string]int{"adhoc": 1, "a": 1, "b": 1, "after": 1, "end": 1})
}

// TestCON3AdHocCompletionConditionWithoutCancelAfterARestart (ACT-13) is the same with
// cancelRemainingInstances="false": b keeps running after the condition holds, and the
// sub-process completes, once, only when b has.
func TestCON3AdHocCompletionConditionWithoutCancelAfterARestart(t *testing.T) {
	xml := con3AdHoc(` cancelRemainingInstances="false"`)
	held := con3Restart(t, xml, 2, Complete("a", Str("done", "yes")))
	if held.State != model.PIActive {
		t.Fatalf("after a: state %v, want active while b runs; path=%v", held.State, held.Path)
	}
	con2Expect(t, "ACT-13 restart", held, map[string]int{"a": 1, "b": 1, "after": 0})

	got := con3Restart(t, xml, 2, Complete("a", Str("done", "yes")), Complete("b"))
	if got.State != model.PICompleted {
		t.Fatalf("after b: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "ACT-13 restart", got, map[string]int{"adhoc": 1, "a": 1, "b": 1, "after": 1, "end": 1})
}

// con3LoopWithCondition: work is a sequential multi-instance service task over
// [1, 2, 3] that collects item * 10 into results and ends once loopCounter >= 2.
func con3LoopWithCondition() []byte {
	F := con2Flow
	return con2Defs("", `<startEvent id="s"/>`+
		`<serviceTask id="work"><extensionElements><zeebe:taskDefinition type="work"/></extensionElements>`+
		`<multiInstanceLoopCharacteristics isSequential="true"><extensionElements>`+
		`<zeebe:loopCharacteristics inputCollection="= [1, 2, 3]" inputElement="item" outputCollection="results" outputElement="= item * 10"/>`+
		`</extensionElements><completionCondition>= loopCounter &gt;= 2</completionCondition></multiInstanceLoopCharacteristics></serviceTask>`+
		`<endEvent id="end"/>`+
		F("f0", "s", "work")+F("f1", "work", "end"))
}

// TestCON3LoopCompletionConditionAfterARestart (ACT-18) restarts in the first
// iteration and completes two on the recovered engine: the condition holds after the
// second, the third never starts, and results holds the two outputs in input order.
func TestCON3LoopCompletionConditionAfterARestart(t *testing.T) {
	got := con3Restart(t, con3LoopWithCondition(), 1, Complete("work"), Complete("work"))
	con3ExpectLoop(t, got)
}

// TestCON3LoopCompletionConditionAcrossARestart (ACT-18) restarts after the first
// iteration has written its output: the second iteration's output joins it in order.
func TestCON3LoopCompletionConditionAcrossARestart(t *testing.T) {
	got := con3RestartAfter(t, con3LoopWithCondition(), []Step{Complete("work")}, 1, Complete("work"))
	con3ExpectLoop(t, got)
}

// con3ExpectLoop checks that the loop ran two iterations (work is entered once for the
// body and once per iteration) and kept their outputs in input order.
func con3ExpectLoop(t *testing.T, got RunResult) {
	t.Helper()
	if got.State != model.PICompleted {
		t.Fatalf("after two iterations: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "ACT-18 restart", got, map[string]int{"work": 3, "end": 1})
	// The third slot stays null: the loop seeds one slot per item and fills a slot as its
	// iteration completes, and the third iteration never ran (observed; see the PR).
	if r := got.Variables["results"]; r != "[10,20,null]" {
		t.Errorf("results = %q, want [10,20,null]: both outputs in input order", r)
	}
}
