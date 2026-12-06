package engine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// The conditional start event and the environment values it reads
// (ADR-draft-environment-values-conditional-start).

func reorderXML(id, condition string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="` + id + `" isExecutable="true">
    <startEvent id="low">
      <conditionalEventDefinition><condition>` + condition + `</condition></conditionalEventDefinition>
    </startEvent>
    <userTask id="check"/>
    <endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="low" targetRef="check"/>
    <sequenceFlow id="f2" sourceRef="check" targetRef="e"/>
  </process>
</definitions>`
}

const reorderCondition = "= environment.bestand &lt; 20"

type envRig struct {
	t *testing.T
	h *harness
	p *engine.Processor
}

func newEnvRig(t *testing.T, h *harness) *envRig {
	t.Helper()
	p := engine.New(1, h.log, h.store, &fixedClock{t: 1_000})
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	return &envRig{t: t, h: h, p: p}
}

// deploy deploys a definition and arms its conditional starts, as a fresh deploy does.
func (r *envRig) deploy(key uint64, xml string) *compiler.CompiledProcess {
	r.t.Helper()
	cp := parseXML(r.t, key, xml)
	r.p.Deploy(cp)
	r.p.ArmConditionalStarts(cp.Key)
	settle(r.t, r.p, "arm")
	return cp
}

func (r *envRig) set(name, number string) engine.EnvironmentResult {
	r.t.Helper()
	var res engine.EnvironmentResult
	r.p.SetEnvironmentValue(name, model.VarNumber, false, number, "user:test", &res)
	settle(r.t, r.p, "set "+name+"="+number)
	return res
}

func (r *envRig) remove(name string) engine.EnvironmentResult {
	r.t.Helper()
	var res engine.EnvironmentResult
	r.p.RemoveEnvironmentValue(name, "user:test", &res)
	settle(r.t, r.p, "remove "+name)
	return res
}

func latchOf(t *testing.T, s *state.Store, pid, el string) (state.ConditionalStartLatch, bool) {
	t.Helper()
	var out state.ConditionalStartLatch
	found := false
	if err := s.ConditionalStarts(func(l *state.ConditionalStartLatch) error {
		if l.ProcessId == pid && l.ElementId == el {
			out, found = *l, true
		}
		return nil
	}); err != nil {
		t.Fatalf("ConditionalStarts: %v", err)
	}
	return out, found
}

func expectStarted(t *testing.T, step string, res engine.EnvironmentResult, want int) {
	t.Helper()
	if len(res.Started) != want {
		t.Fatalf("%s: started %d instance(s) %+v, want %d", step, len(res.Started), res.Started, want)
	}
}

// TestConditionalStartStartsOnceEachTimeItBecomesTrue is the clause's sentence: the
// condition "MUST become false and then true before the Event can be triggered again".
// A value that keeps it true starts nothing more; one that makes it false and then
// true again starts the next instance.
func TestConditionalStartStartsOnceEachTimeItBecomesTrue(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	r := newEnvRig(t, h)
	cp := r.deploy(70, reorderXML("reorder", reorderCondition))

	expectStarted(t, "bestand=50", r.set("bestand", "50"), 0)
	res := r.set("bestand", "15")
	expectStarted(t, "bestand=15", res, 1)
	if got := res.Started[0]; got.ProcessId != "reorder" || got.ElementId != "low" || got.DefKey != cp.Key {
		t.Fatalf("started = %+v, want reorder/low of %d", got, cp.Key)
	}
	first := res.Started[0].InstanceKey
	if _, ok := activeInstances(t, h.store)[first]; !ok {
		t.Fatalf("instance %d is not active", first)
	}
	if v := readVar(t, h.store, first, "environment"); v == nil || v.Kind != model.VarJSON || v.Text != `{"bestand":15}` {
		t.Fatalf("environment variable = %+v, want {\"bestand\":15}", v)
	}
	if steps := elementSteps(t, h.store, first); len(steps) == 0 || cp.ElementBpmnId(steps[0]) != "low" {
		t.Fatalf("first step = %v, want the conditional start event", steps)
	}

	expectStarted(t, "bestand=12 (still true)", r.set("bestand", "12"), 0)
	expectStarted(t, "bestand=30 (false)", r.set("bestand", "30"), 0)
	if l, ok := latchOf(t, h.store, "reorder", "low"); !ok || l.Met {
		t.Fatalf("latch after false = %+v (held %v), want not met", l, ok)
	}
	expectStarted(t, "bestand=10 (true again)", r.set("bestand", "10"), 1)
	if n := len(activeInstances(t, h.store)); n != 2 {
		t.Fatalf("active instances = %d, want 2", n)
	}
}

// TestAnUnchangedValueWritesNothing: a report of the value already held changes
// nothing, so it writes no event and evaluates nothing.
func TestAnUnchangedValueWritesNothing(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	r := newEnvRig(t, h)
	r.deploy(71, reorderXML("reorder", reorderCondition))
	if res := r.set("bestand", "15"); !res.Changed || len(res.Started) != 1 {
		t.Fatalf("first report = %+v", res)
	}
	before := logRecords(t, h)
	res := r.set("bestand", "15")
	if res.Changed || len(res.Started) != 0 {
		t.Fatalf("second report = %+v, want nothing changed", res)
	}
	if after := logRecords(t, h); after != before {
		t.Fatalf("log grew from %d to %d on an unchanged value", before, after)
	}
}

// TestADeployDoesNotStart: a condition that is already true when the process is
// deployed has not become true. The deploy records it as met and starts nothing; the
// next episode starts.
func TestADeployDoesNotStart(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	r := newEnvRig(t, h)
	r.set("bestand", "5")
	r.deploy(72, reorderXML("reorder", reorderCondition))
	if n := len(activeInstances(t, h.store)); n != 0 {
		t.Fatalf("active instances after deploy = %d, want 0", n)
	}
	if l, ok := latchOf(t, h.store, "reorder", "low"); !ok || !l.Met || l.Started {
		t.Fatalf("latch after deploy = %+v (held %v), want met without a start", l, ok)
	}
	expectStarted(t, "bestand=6 (still true)", r.set("bestand", "6"), 0)
	expectStarted(t, "bestand=25", r.set("bestand", "25"), 0)
	expectStarted(t, "bestand=4", r.set("bestand", "4"), 1)
}

// TestANewVersionKeepsTheLatch: redeploying while the stock is low does not order a
// second time, and the next episode starts the new version.
func TestANewVersionKeepsTheLatch(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	r := newEnvRig(t, h)
	r.deploy(73, reorderXML("reorder", reorderCondition))
	expectStarted(t, "v1 bestand=15", r.set("bestand", "15"), 1)
	v2 := r.deploy(74, reorderXML("reorder", reorderCondition))
	if n := len(activeInstances(t, h.store)); n != 1 {
		t.Fatalf("active instances after the redeploy = %d, want 1", n)
	}
	r.set("bestand", "40")
	res := r.set("bestand", "1")
	expectStarted(t, "v2 bestand=1", res, 1)
	if res.Started[0].DefKey != v2.Key {
		t.Fatalf("started definition %d, want the new version %d", res.Started[0].DefKey, v2.Key)
	}
}

// TestARemovedStartEventLosesItsLatch: a version without the start event clears the
// latch the prior version left.
func TestARemovedStartEventLosesItsLatch(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	r := newEnvRig(t, h)
	r.deploy(75, reorderXML("reorder", reorderCondition))
	r.set("bestand", "15")
	r.deploy(76, `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="reorder" isExecutable="true"><startEvent id="s"/><endEvent id="e"/>
  <sequenceFlow id="f" sourceRef="s" targetRef="e"/></process></definitions>`)
	if l, ok := latchOf(t, h.store, "reorder", "low"); ok {
		t.Fatalf("latch = %+v, want it cleared", l)
	}
}

// TestADeactivatedDefinitionSetsTheLatchWithoutStarting (ADR-0119): reactivating it
// while the condition holds does not start the episode it slept through.
func TestADeactivatedDefinitionSetsTheLatchWithoutStarting(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	r := newEnvRig(t, h)
	cp := r.deploy(77, reorderXML("reorder", reorderCondition))
	r.p.SetProcessActive(cp.Key, false)
	expectStarted(t, "inactive bestand=15", r.set("bestand", "15"), 0)
	if l, ok := latchOf(t, h.store, "reorder", "low"); !ok || !l.Met || l.Started {
		t.Fatalf("latch = %+v (held %v), want met, not started", l, ok)
	}
	r.p.SetProcessActive(cp.Key, true)
	expectStarted(t, "active bestand=12", r.set("bestand", "12"), 0)
	r.set("bestand", "30")
	expectStarted(t, "active bestand=10", r.set("bestand", "10"), 1)
}

// TestRemovingAValueMakesTheConditionFalse: a missing value reads as null, and null
// is not less than anything.
func TestRemovingAValueMakesTheConditionFalse(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	r := newEnvRig(t, h)
	r.deploy(78, reorderXML("reorder", reorderCondition))
	r.set("bestand", "15")
	if res := r.remove("bestand"); !res.Changed {
		t.Fatalf("remove = %+v, want a change", res)
	}
	if l, _ := latchOf(t, h.store, "reorder", "low"); l.Met {
		t.Fatal("latch still met after the value was removed")
	}
	if res := r.remove("bestand"); res.Changed {
		t.Fatalf("removing a value not held = %+v, want no change", res)
	}
	expectStarted(t, "bestand=3", r.set("bestand", "3"), 1)
}

// TestOneChangeStartsEveryProcessWhoseConditionBecameTrue, in process-id order, and a
// condition over two values sees both.
func TestOneChangeStartsEveryProcessWhoseConditionBecameTrue(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	r := newEnvRig(t, h)
	r.deploy(79, reorderXML("zeta", reorderCondition))
	r.deploy(80, reorderXML("alpha", "= environment.bestand &lt; 20 and environment.offen = 1"))
	expectStarted(t, "bestand=10", r.set("bestand", "10"), 1)
	res := r.set("offen", "1")
	expectStarted(t, "offen=1", res, 1)
	if res.Started[0].ProcessId != "alpha" {
		t.Fatalf("started %+v, want alpha", res.Started)
	}
	r.set("bestand", "50")
	res = r.set("bestand", "2")
	expectStarted(t, "bestand=2", res, 2)
	if res.Started[0].ProcessId != "alpha" || res.Started[1].ProcessId != "zeta" {
		t.Fatalf("started %+v, want alpha before zeta", res.Started)
	}
	if v := readVar(t, h.store, res.Started[0].InstanceKey, "environment"); v == nil || v.Text != `{"bestand":2,"offen":1}` {
		t.Fatalf("alpha's environment = %+v", v)
	}
}

// TestEnvironmentValuesAndLatchesSurviveARestart (I4, I6): the values and the latch are
// folded from the log, so a restart neither starts the episode again nor forgets it.
func TestEnvironmentValuesAndLatchesSurviveARestart(t *testing.T) {
	dir := t.TempDir()
	xml := reorderXML("reorder", reorderCondition)
	h := openHarness(t, dir)
	r := newEnvRig(t, h)
	r.deploy(81, xml)
	expectStarted(t, "before restart", r.set("bestand", "15"), 1)
	h.close(t)

	// Throw the state away: everything is rebuilt by replaying the log.
	if err := os.RemoveAll(filepath.Join(dir, "state")); err != nil {
		t.Fatal(err)
	}
	h2 := openHarness(t, dir)
	defer h2.close(t)
	r2 := newEnvRig(t, h2)
	r2.p.Deploy(parseXML(t, 81, xml)) // a reload: no arming
	var held []string
	if err := h2.store.EnvironmentValues(func(v *model.EnvironmentValue) error {
		held = append(held, v.Name+"="+v.Text+" by "+v.Actor)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(held, ",") != "bestand=15 by user:test" {
		t.Fatalf("values after replay = %v", held)
	}
	if l, ok := latchOf(t, h2.store, "reorder", "low"); !ok || !l.Met || !l.Started || l.InstanceKey == 0 {
		t.Fatalf("latch after replay = %+v (held %v)", l, ok)
	}
	expectStarted(t, "after restart, still true", r2.set("bestand", "14"), 0)
	r2.set("bestand", "40")
	expectStarted(t, "after restart, true again", r2.set("bestand", "13"), 1)
}

// TestAConditionReadingInstanceDataIsRefused: before an instance exists there is none.
func TestAConditionReadingInstanceDataIsRefused(t *testing.T) {
	_, err := compiler.Parse(1, 1, strings.NewReader(reorderXML("p", "= environment.bestand &lt; limit")))
	if err == nil || !strings.Contains(err.Error(), compiler.RuleConditionalStart) && !strings.Contains(err.Error(), `"limit"`) {
		t.Fatalf("Parse err = %v, want the start.conditional refusal naming limit", err)
	}
}

// TestArmingASupersededVersionDoesNothing: the arming of a deploy that is no longer the
// newest of its process by the time it runs leaves the latches to the newer one's.
func TestArmingASupersededVersionDoesNothing(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	r := newEnvRig(t, h)
	r.set("bestand", "5")
	v1 := parseXML(t, 80, reorderXML("reorder", reorderCondition))
	r.p.Deploy(v1)
	r.deploy(81, reorderXML("reorder", reorderCondition))
	before, _ := latchOf(t, h.store, "reorder", "low")
	r.p.ArmConditionalStarts(v1.Key)
	settle(t, r.p, "arm the superseded version")
	after, ok := latchOf(t, h.store, "reorder", "low")
	if !ok || after != before || after.ProcessDefKey == v1.Key {
		t.Fatalf("latch after arming v1 = %+v, want the newer version's %+v unchanged", after, before)
	}
}
