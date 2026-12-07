package conformance

import (
	"testing"
	"time"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// TestCON2InterruptingBoundaryTerminatesNestedActivities pins register row ACT-21: an
// interrupting boundary event on a sub-process interrupts the sub-process, and with it
// every activity inside it, at any depth (clause 13.5, boundary events, and the activity lifecycle of
// clause 13.3.2: an interrupted activity is terminated, not completed). Two tasks wait,
// one in the outer sub-process and one in a sub-process nested in it. When the timer on
// the outer sub-process fires, neither task completes, no job is left to work on, the
// sub-processes' own end events are never reached, and the token leaves through the
// boundary event. The conformance runner replays the log and compares it with the live
// run, so the terminated state also holds after a restart.
func TestCON2InterruptingBoundaryTerminatesNestedActivities(t *testing.T) {
	F := con2Flow
	xml := con2Defs("", `<startEvent id="s"/>`+
		`<subProcess id="outer"><startEvent id="os"/><parallelGateway id="fork"/>`+con2Wait("outerWork")+
		`<subProcess id="inner"><startEvent id="is"/>`+con2Wait("innerWork")+`<endEvent id="ie"/>`+
		F("i1", "is", "innerWork")+F("i2", "innerWork", "ie")+`</subProcess>`+
		`<endEvent id="oe1"/><endEvent id="oe2"/>`+
		F("o1", "os", "fork")+F("o2", "fork", "outerWork")+F("o3", "fork", "inner")+
		F("o4", "outerWork", "oe1")+F("o5", "inner", "oe2")+`</subProcess>`+
		`<boundaryEvent id="timeout" attachedToRef="outer"><timerEventDefinition>`+
		`<timeDuration>PT30S</timeDuration></timerEventDefinition></boundaryEvent>`+
		`<endEvent id="done"/><endEvent id="timedOut"/>`+
		F("f0", "s", "outer")+F("f1", "outer", "done")+F("f2", "timeout", "timedOut"))

	steps := []Step{Wait(31 * time.Second)}
	got := con2Run(t, xml, steps...)
	if got.State != model.PICompleted {
		t.Fatalf("state %v, want completed through the boundary event", got.State)
	}
	con2Expect(t, "ACT-21 §13.3.2/§13.5", got, map[string]int{
		"outerWork": 1, "innerWork": 1, "timeout": 1, "timedOut": 1,
		"ie": 0, "oe1": 0, "oe2": 0, "done": 0,
	})
	con2Inspect(t, xml, steps, func(store *state.Store, _ *compiler.CompiledProcess) {
		if n := con2ActiveJobs(t, store); n != 0 {
			t.Errorf("activatable jobs after the interruption = %d, want 0 (both waiting tasks terminated)", n)
		}
	})
}
