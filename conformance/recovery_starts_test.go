package conformance

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/wal"
)

// CON3 restart cases for start events that wait to be triggered.
//
// EVT-04: a deployed signal start event waits for a broadcast before any instance of
// its process exists. The case restarts before the broadcast and sends it on the
// recovered engine; exactly one instance must be born, so a subscription that came
// back twice, or not at all, fails.
//
// EVT-06 and EVT-32: a conditional start of an event subprocess is armed while its
// scope runs. The cases restart while it is armed and make the condition true only on
// the recovered engine. For the non-interrupting form (EVT-32) they also restart after
// a run, while the condition still holds: a further write that leaves it true must not
// start another run, and only a change to false and back does (ADR-0583).

// TestCON3SignalStartSurvivesARestart (EVT-04): the signal-start model of the
// signal-start scenario, restarted after deployment and before the broadcast.
func TestCON3SignalStartSurvivesARestart(t *testing.T) {
	xml, err := os.ReadFile(filepath.Join("models", "signal-start.bpmn"))
	if err != nil {
		t.Fatal(err)
	}
	got := con3RestartBeforeStart(t, xml, "on-signal", SignalStart("thrower"))
	if got.State != model.PICompleted {
		t.Fatalf("after the broadcast: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "EVT-04 restart", got, map[string]int{"on_launch": 1, "handle": 1, "end": 1})
}

// con3RestartBeforeStart deploys the model, restarts from the log into a fresh store
// before any instance exists (the recovered state must equal the live one), then
// births the root on the recovered engine with start. capture fails unless exactly
// one root instance exists.
func con3RestartBeforeStart(t *testing.T, xml []byte, rootID string, start Start) RunResult {
	t.Helper()
	defs, err := compiler.ParseAll(defKey, 1, bytes.NewReader(xml))
	if err != nil {
		t.Fatal(err)
	}
	root, err := pickRoot(defs, rootID)
	if err != nil {
		t.Fatal(err)
	}
	liveDir := filepath.Join(t.TempDir(), "live")
	log, store, err := openStores(liveDir)
	if err != nil {
		t.Fatal(err)
	}
	clock := &driverClock{}
	p := engine.New(1, log, store, clock)
	deployAll(p, defs, root)
	if err := p.Recover(); err != nil {
		t.Fatal(err)
	}
	if err := p.RunUntilIdle(); err != nil {
		t.Fatal(err)
	}
	waiting, err := con3CaptureWait(store)
	if err != nil {
		t.Fatal(err)
	}
	closeStores(log, store)

	replayLog, err := wal.Open(wal.Options{Dir: filepath.Join(liveDir, "wal")})
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := state.Open(filepath.Join(t.TempDir(), "replayed"))
	if err != nil {
		_ = replayLog.Close()
		t.Fatal(err)
	}
	defer closeStores(replayLog, recovered)
	restartClock := &driverClock{t: clock.t}
	restarted := engine.New(1, replayLog, recovered, restartClock)
	deployAll(restarted, defs, root)
	if err := restarted.Recover(); err != nil {
		t.Fatal(err)
	}
	after, err := con3CaptureWait(recovered)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, waiting) {
		t.Fatalf("replay diverged\nlive=%+v\nreplay=%+v", waiting, after)
	}
	continued := &driver{p: restarted, store: recovered, cp: root, clock: restartClock, deployables: defs}
	if err := continued.begin(start); err != nil {
		t.Fatal(err)
	}
	got, err := capture(recovered, root)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// con3ConditionalSubprocess: seed sets alarm = false; main waits; the event subprocess
// starts when alarm = true and runs the script handled.
func con3ConditionalSubprocess(interrupting string) []byte {
	F := con2Flow
	return con2Defs("", `<startEvent id="s"/>`+
		`<scriptTask id="seed"><extensionElements><zeebe:script expression="= false" resultVariable="alarm"/></extensionElements></scriptTask>`+
		con2Wait("main")+`<endEvent id="end"/>`+
		`<subProcess id="handler" triggeredByEvent="true">`+
		`<startEvent id="raised"`+interrupting+`><conditionalEventDefinition>`+
		`<condition>= alarm = true</condition></conditionalEventDefinition></startEvent>`+
		con2Script("handled")+`<endEvent id="done"/>`+
		F("h1", "raised", "handled")+F("h2", "handled", "done")+
		`</subProcess>`+
		F("f0", "s", "seed")+F("f1", "seed", "main")+F("f2", "main", "end"))
}

// TestCON3InterruptingConditionalEventSubprocessSurvivesARestart (EVT-06): after the
// restart alarm becomes true; the handler interrupts main and ends the instance.
func TestCON3InterruptingConditionalEventSubprocessSurvivesARestart(t *testing.T) {
	got := con3Restart(t, con3ConditionalSubprocess(""), 1, SetVariable("alarm", "true"))
	if got.State != model.PICompleted {
		t.Fatalf("after alarm: state %v, want completed (main interrupted); path=%v", got.State, got.Path)
	}
	con2Expect(t, "EVT-06 restart", got, map[string]int{"main": 1, "raised": 1, "handled": 1, "end": 0})
}

// TestCON3RepeatingConditionalEventSubprocessSurvivesARestart (EVT-32): after the
// restart the condition becomes true, false and true again: two runs, and main still
// ends the instance.
func TestCON3RepeatingConditionalEventSubprocessSurvivesARestart(t *testing.T) {
	got := con3Restart(t, con3ConditionalSubprocess(` isInterrupting="false"`), 1,
		SetVariable("alarm", "true"), SetVariable("alarm", "false"), SetVariable("alarm", "true"), Complete("main"))
	con3ExpectRuns(t, got, 2)
}

// TestCON3RepeatingConditionalEventSubprocessLatchSurvivesARestart (EVT-32) restarts
// after one run, with alarm still true. Writing true again after the restart starts no
// run; false and then true starts the second.
func TestCON3RepeatingConditionalEventSubprocessLatchSurvivesARestart(t *testing.T) {
	xml := con3ConditionalSubprocess(` isInterrupting="false"`)
	before := []Step{SetVariable("alarm", "true")}

	latched := con3RestartAfter(t, xml, before, 1, SetVariable("alarm", "true"), Complete("main"))
	con3ExpectRuns(t, latched, 1)

	got := con3RestartAfter(t, xml, before, 1,
		SetVariable("alarm", "true"), SetVariable("alarm", "false"), SetVariable("alarm", "true"), Complete("main"))
	con3ExpectRuns(t, got, 2)
}

// con3ExpectRuns checks that the instance completed through main and that the
// non-interrupting handler ran exactly runs times.
func con3ExpectRuns(t *testing.T, got RunResult, runs int) {
	t.Helper()
	if got.State != model.PICompleted {
		t.Fatalf("after main: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "EVT-32 restart", got, map[string]int{"main": 1, "end": 1, "raised": runs, "handled": runs})
}
