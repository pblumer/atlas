package engine_test

import (
	"strings"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
)

// TestParkedScriptTaskSurvivesARestartAndLeavesByItsBoundary is the CON3 restart case
// for ACT-04. An inline FEEL script runs within one step; the one thing that holds an
// instance at it is the variable budget (ADR-0294): a result past the budget is not
// written, and the script task stays activated with a VariableTooLarge incident. (A
// script that fails to evaluate does not park: its result is null.)
//
// The case restarts the engine from the log while the task is parked there, checks that
// the task, its incident and its armed boundary timer come back, and then drives the
// instance on by the way the model offers: the interrupting timer fires on the
// recovered engine, terminates the task, clears its incident, and the instance ends
// through the rescue path.
//
// It does not resolve the incident to move on. Resolving a VariableTooLarge incident
// cannot retry the write yet (#1123, open): it raises the same incident again and the
// task stays where it is (TestResolvingARefusedWriteRaisesItAgain).
func TestParkedScriptTaskSurvivesARestartAndLeavesByItsBoundary(t *testing.T) {
	const dur = int64(30e9)
	const limit = 64
	build := func() (*compiler.CompiledProcess, int32, int32) {
		b := compiler.NewBuilder(1, "script-parked", 1)
		start := b.AddStartEvent()
		script := b.AddScriptTask(mustCompile(t, `payload + payload`), "doubled")
		timeout := b.AddBoundaryTimerEvent(script, true, dur)
		rescue := b.AddScriptTask(mustCompile(t, `"rescued"`), "outcome")
		end := b.AddEndEvent()
		b.Connect(start, script)
		b.Connect(script, end)
		b.Connect(timeout, rescue)
		b.Connect(rescue, end)
		cp, err := b.Build()
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return cp, script, timeout
	}
	start := func(h *harness, clk *fixedClock) (*engine.Processor, *compiler.CompiledProcess, int32, int32) {
		cp, script, timeout := build()
		p := engine.New(1, h.log, h.store, clk)
		p.SetJobNotifier(func(int32) {})
		p.SetMaxVariable(limit)
		p.Deploy(cp)
		if err := p.Recover(); err != nil {
			t.Fatalf("Recover: %v", err)
		}
		return p, cp, script, timeout
	}

	dir := t.TempDir()
	h := openHarness(t, dir)
	clk := &fixedClock{t: 1_000}
	p, cp, script, _ := start(h, clk)
	// Forty characters doubled is eighty, past the budget of sixty-four.
	p.CreateInstance(cp.Key, model.VariableValue{Name: "payload", Kind: model.VarString, Text: `"` + strings.Repeat("x", 40) + `"`})
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	elKey, inc := oneIncident(t, h)
	if inc.Reason != model.IncidentVariableTooLarge || inc.ElementId != script {
		t.Fatalf("before the restart: incident reason %v on element %d, want VariableTooLarge on the script task (%d)", inc.Reason, inc.ElementId, script)
	}
	if pi, ei := counts(t, h.store); pi != 1 || ei != 2 {
		t.Fatalf("before the restart: process=%d element=%d, want 1 and 2 (the parked task and its armed boundary)", pi, ei)
	}
	h.close(t)

	h = openHarness(t, dir)
	defer h.close(t)
	p, _, _, _ = start(h, clk)
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle after the restart: %v", err)
	}
	if k, again := oneIncident(t, h); k != elKey || again.Reason != model.IncidentVariableTooLarge {
		t.Fatalf("after the restart: incident %d reason %v, want %d reason VariableTooLarge", k, again.Reason, elKey)
	}
	if pi, ei := counts(t, h.store); pi != 1 || ei != 2 {
		t.Fatalf("after the restart: process=%d element=%d, want 1 and 2", pi, ei)
	}
	if got := varText(t, h.store, inc.ProcessInstanceKey, "doubled"); got != "" {
		t.Errorf("after the restart: doubled = %q, want it never written", got)
	}

	clk.t = 1_000 + dur + 1
	if err := p.TickTimers(); err != nil {
		t.Fatalf("TickTimers: %v", err)
	}
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if all := incidents(t, h.store); len(all) != 0 {
		t.Errorf("incidents after the boundary fired = %d, want 0: the task is gone", len(all))
	}
	if pi, ei := counts(t, h.store); pi != 0 || ei != 0 {
		t.Fatalf("after the boundary fired: process=%d element=%d, want the instance ended", pi, ei)
	}
}
