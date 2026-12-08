package conformance

import (
	"strings"
	"testing"

	"github.com/pblumer/atlas/model"
)

// CON3 restart cases for EVT-40: a compensation end event waits for the handlers it
// started, and that wait must survive a restart. The model is con2CompensationEnd:
// s → a → b → ce, with a and b compensable by the job handlers undoA and undoB.
// Completing a and b brings the instance to ce, which activates undoB and undoA and
// waits. The cases restart at that wait from the log into a fresh store
// (con3RestartAfter checks the recovered state against the live one), then finish the
// handlers on the recovered engine.
//
// What they pin is that each handler runs exactly once across the restart: none is
// started again, none is lost, and the end event still ends the scope only when the
// last one finishes. They do not pin whether the handlers run one after the other or
// side by side; that question on clause 13.5 is open (EVT-40), and the cases hold
// either way, because each completes one handler at a time.

var con3BothActivities = []Step{Complete("a"), Complete("b")}

// TestCON3CompensationEndEventWaitSurvivesARestart restarts while both handlers are
// pending and completes them on the recovered engine, the older activity's first.
func TestCON3CompensationEndEventWaitSurvivesARestart(t *testing.T) {
	got := con3RestartAfter(t, con2CompensationEnd(""), con3BothActivities, 2, Complete("undoA"), Complete("undoB"))
	con3ExpectCompensated(t, got, map[string]int{"ce": 1, "undoA": 1, "undoB": 1})
}

// TestCON3CompensationEndEventRestartBetweenHandlers restarts after one handler has
// finished and the other still runs: the finished one must not run again, and the
// instance must stay active until the other finishes.
func TestCON3CompensationEndEventRestartBetweenHandlers(t *testing.T) {
	before := append(append([]Step{}, con3BothActivities...), Complete("undoB"))

	waiting := con3RestartAfter(t, con2CompensationEnd(""), before, 1)
	if waiting.State != model.PIActive {
		t.Fatalf("after the restart, undoA still running: state %v, want active; path=%v", waiting.State, waiting.Path)
	}

	got := con3RestartAfter(t, con2CompensationEnd(""), before, 1, Complete("undoA"))
	con3ExpectCompensated(t, got, map[string]int{"ce": 1, "undoA": 1, "undoB": 1})
}

// TestCON3CompensationEndEventWithActivityRefSurvivesARestart restarts while the one
// handler named by activityRef runs; the other activity is still not compensated.
func TestCON3CompensationEndEventWithActivityRefSurvivesARestart(t *testing.T) {
	got := con3RestartAfter(t, con2CompensationEnd(` activityRef="a"`), con3BothActivities, 1, Complete("undoA"))
	con3ExpectCompensated(t, got, map[string]int{"ce": 1, "undoA": 1, "undoB": 0})
}

// con3ExpectCompensated checks that the instance completed and that each element on
// want was entered exactly as often as given, so no handler ran twice.
func con3ExpectCompensated(t *testing.T, got RunResult, want map[string]int) {
	t.Helper()
	if got.State != model.PICompleted {
		t.Fatalf("after the handlers: state %v, want completed; path=%s", got.State, strings.Join(got.Path, " "))
	}
	con2Expect(t, "EVT-40 restart", got, want)
}
