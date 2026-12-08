package conformance

import (
	"bytes"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/wal"
)

// Inclusive-join oracles for registry rows FLOW-05 and FLOW-06. OMG BPMN 2.0.2 Table 13.3
// states the join's activation as a condition on the tokens in the diagram: it fires once
// no token can reach an incoming flow that has none without also being able to reach one
// that has (ADR-0572). Until ADR-0551 part 1 atlas checked that rule only when a token
// arrived at the join, so a join whose remaining branch ended elsewhere waited for an
// arrival that never came and the instance never completed.

// con2JoinModel builds start → inclusive split → a (script, reaches the join) and b (a
// service task) → exclusive "route" whose default goes to end event "elsewhere"; the
// conditional flow from route to the join is false. bExtra is spliced in after b's
// declaration, for a boundary on b; extra adds elements and flows.
func con2JoinModel(decls, bExtra, joinOut, extra string) []byte {
	S, F, W := con2Script, con2Flow, con2Wait
	if joinOut == "" {
		joinOut = F("f5", "join", "after")
	}
	return con2Defs(decls, `<startEvent id="s"/><inclusiveGateway id="split"/>`+S("a")+W("b")+bExtra+
		`<exclusiveGateway id="route" default="toEnd"/><endEvent id="elsewhere"/>`+
		`<inclusiveGateway id="join"/>`+S("after")+`<endEvent id="end"/>`+
		F("f0", "s", "split")+F("f1", "split", "a")+F("f2", "split", "b")+
		F("f3", "a", "join")+F("f4", "b", "route")+F("toEnd", "route", "elsewhere")+
		`<sequenceFlow id="toJoin" sourceRef="route" targetRef="join"><conditionExpression>= false</conditionExpression></sequenceFlow>`+
		joinOut+F("f6", "after", "end")+extra)
}

// TestCON2InclusiveJoinFiresWhenItsUpstreamTokenEndsElsewhere: branch a parks at the
// join while b is at its task; b then ends at "elsewhere". No token can reach the join
// any more, so it fires and the instance completes.
func TestCON2InclusiveJoinFiresWhenItsUpstreamTokenEndsElsewhere(t *testing.T) {
	got := con2Run(t, con2JoinModel("", "", "", ""), Complete("b"))
	if got.State != model.PICompleted {
		t.Fatalf("state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-05 §13.4", got, map[string]int{
		"join": 1, "elsewhere": 1, "after": 1, "end": 1, "toJoin": 0,
	})
}

// TestCON2InclusiveJoinFiresWhenItsUpstreamTokenIsInterrupted: b never completes; an
// interrupting boundary timer terminates it and routes to an end event. The terminated
// token can no longer reach the join, so the join fires.
func TestCON2InclusiveJoinFiresWhenItsUpstreamTokenIsInterrupted(t *testing.T) {
	boundary := `<boundaryEvent id="timeout" attachedToRef="b"><timerEventDefinition>` +
		`<timeDuration>PT30S</timeDuration></timerEventDefinition></boundaryEvent><endEvent id="timedOut"/>`
	xml := con2JoinModel("", boundary, "", con2Flow("f7", "timeout", "timedOut"))
	got := con2Run(t, xml, Wait(31*time.Second))
	if got.State != model.PICompleted {
		t.Fatalf("state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-05 §13.4", got, map[string]int{
		"timeout": 1, "timedOut": 1, "join": 1, "after": 1, "end": 1, "route": 0,
	})
}

// TestCON2InclusiveJoinRecheckRaisesNoSecondIncident: a join that cannot route parks on
// an incident (ADR-0273). A later token leaving the instance re-checks the join, and the
// re-check must leave the incident as it is rather than raise another one.
func TestCON2InclusiveJoinRecheckRaisesNoSecondIncident(t *testing.T) {
	// a parks at the join; b can still reach it through route, so the join waits. When b
	// ends elsewhere the re-check fires the join, whose only outgoing flow is false: an
	// incident. c then leaves too, which re-checks the join again.
	noRoute := `<sequenceFlow id="f5" sourceRef="join" targetRef="after"><conditionExpression>= false</conditionExpression></sequenceFlow>`
	extra := con2Wait("c") + `<endEvent id="endC"/>` + con2Flow("f8", "split", "c") + con2Flow("f9", "c", "endC")
	xml := con2JoinModel("", "", noRoute, extra)
	steps := []Step{Complete("b"), Complete("c")}
	got := con2Run(t, xml, steps...)
	if got.State != model.PIActive {
		t.Fatalf("state %v, want active (parked on the routing incident)", got.State)
	}
	// The incident is raised when b leaves. c leaving afterwards re-checks the join; a
	// re-check that raised again would overwrite the incident with a later RaisedAt, so the
	// timestamp after both steps must be the one after the first.
	raised := func(steps []Step) int64 {
		var at int64
		con2Inspect(t, xml, steps, func(store *state.Store, cp *compiler.CompiledProcess) {
			var on []string
			if err := store.Incidents(func(_ uint64, incident *model.IncidentValue) error {
				on = append(on, cp.ElementBpmnId(incident.ElementId))
				at = incident.RaisedAt
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if len(on) != 1 || on[0] != "join" {
				t.Fatalf("incidents on %v, want exactly one on join", on)
			}
		})
		return at
	}
	if first, after := raised(steps[:1]), raised(steps); first != after {
		t.Fatalf("the re-check raised the incident again: RaisedAt %d after b, %d after c", first, after)
	}
}

// TestCON3InclusiveJoinRecoversWithABranchParked restarts at the interesting moment: a
// parked at the join, b waiting at its task. The recovered store must hold the same
// durable state, and completing b on the recovered engine must let the join fire, which
// shows the re-check is driven by live facts after a restart, not by memory of the run.
func TestCON3InclusiveJoinRecoversWithABranchParked(t *testing.T) {
	got := con3Restart(t, con2JoinModel("", "", "", ""), 1, Complete("b"))
	if got.State != model.PICompleted {
		t.Fatalf("after restart: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-05 restart", got, map[string]int{"join": 1, "elsewhere": 1, "after": 1, "end": 1})
}

// con3Restart runs xml to its first wait, which must leave wantJobs jobs pending,
// restarts the engine from the log into a fresh store, checks that the recovered durable
// state equals the live one, then applies steps on the recovered engine and returns the
// result.
func con3Restart(t *testing.T, xml []byte, wantJobs int, steps ...Step) RunResult {
	t.Helper()
	return con3RestartAfter(t, xml, nil, wantJobs, steps...)
}

// con3RestartAfter is con3Restart with steps applied before the restart, so the restart
// can fall at a later wait than the first one.
func con3RestartAfter(t *testing.T, xml []byte, before []Step, wantJobs int, steps ...Step) RunResult {
	t.Helper()
	defs, err := compiler.ParseAll(defKey, 1, bytes.NewReader(xml))
	if err != nil {
		t.Fatal(err)
	}
	root, err := pickRoot(defs, "")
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
	d := &driver{p: p, store: store, cp: root, clock: clock, deployables: defs}
	if err := d.begin(Start{}); err != nil {
		t.Fatal(err)
	}
	for _, step := range before {
		if err := d.apply(step); err != nil {
			t.Fatal(err)
		}
	}
	waiting, err := con3CaptureWait(store)
	if err != nil {
		t.Fatal(err)
	}
	if len(waiting.jobs) != wantJobs {
		t.Fatalf("checkpoint: want %d jobs pending, got %+v", wantJobs, waiting)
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
	for _, step := range steps {
		if err := continued.apply(step); err != nil {
			t.Fatal(err)
		}
	}
	got, err := capture(recovered, root)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// con2PathRuleModel: the split takes a (a script, at the join at once) and x (a waiting
// service task), not b. x routes by default to a, which feeds the join's flow inA, and by
// routeB to b, which feeds inB; routeB is the given condition. So while x waits it can
// reach the occupied flow inA as well as the empty flow inB.
func con2PathRuleModel(routeB string) []byte {
	S, F, W := con2Script, con2Flow, con2Wait
	return con2Defs("", `<startEvent id="s"/><inclusiveGateway id="split"/>`+S("a")+S("b")+W("x")+
		`<exclusiveGateway id="route" default="toA"/><inclusiveGateway id="join"/>`+S("after")+`<endEvent id="end"/>`+
		F("f0", "s", "split")+F("toAFromSplit", "split", "a")+F("toX", "split", "x")+
		`<sequenceFlow id="toB" sourceRef="split" targetRef="b"><conditionExpression>= false</conditionExpression></sequenceFlow>`+
		F("fx", "x", "route")+F("toA", "route", "a")+
		`<sequenceFlow id="routeB" sourceRef="route" targetRef="b"><conditionExpression>`+routeB+`</conditionExpression></sequenceFlow>`+
		F("inA", "a", "join")+F("inB", "b", "join")+F("out", "join", "after")+F("f9", "after", "end"))
}

// TestCON2InclusiveJoinFiresForATokenThatCanAlsoReachAnOccupiedFlow is the Table 13.3
// oracle for FLOW-05 (ADR-0572). A token keeps the join waiting only if it can reach an
// empty incoming flow and no occupied one. x can reach the occupied flow inA, so it does
// not block: the join fires for a at once. x's token later arrives on inA and is a second
// activation. Before ADR-0572 atlas waited for x, because x could reach the join at all.
func TestCON2InclusiveJoinFiresForATokenThatCanAlsoReachAnOccupiedFlow(t *testing.T) {
	xml := con2PathRuleModel("= false")
	waiting := con2Run(t, xml)
	if waiting.State != model.PIActive {
		t.Fatalf("state %v, want active while x waits; path=%v", waiting.State, waiting.Path)
	}
	con2Expect(t, "FLOW-05 path rule", waiting, map[string]int{"a": 1, "join": 1, "after": 1})
	done := con2Run(t, xml, Complete("x"))
	if done.State != model.PICompleted {
		t.Fatalf("state %v, want completed after x; path=%v", done.State, done.Path)
	}
	con2Expect(t, "FLOW-05 path rule", done, map[string]int{"a": 2, "after": 2, "b": 0})
}

// TestCON2InclusiveJoinFiresAgainWhenTheTokenTakesTheEmptyFlow: the same model, with x's
// token going to b. The join already fired for a, so b's token on the empty flow inB is a
// second activation and fires the join again: two firings where atlas fired once before
// ADR-0572.
func TestCON2InclusiveJoinFiresAgainWhenTheTokenTakesTheEmptyFlow(t *testing.T) {
	xml := con2PathRuleModel("= true")
	waiting := con2Run(t, xml)
	con2Expect(t, "FLOW-05 path rule (x to b)", waiting, map[string]int{"a": 1, "join": 1, "after": 1, "b": 0})
	done := con2Run(t, xml, Complete("x"))
	if done.State != model.PICompleted {
		t.Fatalf("state %v, want completed after x; path=%v", done.State, done.Path)
	}
	con2Expect(t, "FLOW-05 path rule (x to b)", done, map[string]int{"a": 1, "b": 1, "after": 2})
}

// con2BoundaryJoinModel: the split takes a (a script, at the join's flow inA at once) and
// x (a waiting service task), not b. x carries an interrupting boundary timer bx that
// leads to b, which feeds the empty flow inB. x's own flow goes to xTo: an end event
// when xTo is "xEnd", or a, which feeds the occupied flow inA.
func con2BoundaryJoinModel(xTo string) []byte {
	S, F, W := con2Script, con2Flow, con2Wait
	return con2Defs("", `<startEvent id="s"/><inclusiveGateway id="split"/>`+S("a")+S("b")+W("x")+
		`<boundaryEvent id="bx" attachedToRef="x"><timerEventDefinition><timeDuration>PT30S</timeDuration>`+
		`</timerEventDefinition></boundaryEvent>`+
		`<inclusiveGateway id="join"/>`+S("after")+`<endEvent id="end"/><endEvent id="xEnd"/>`+
		F("f0", "s", "split")+F("toA", "split", "a")+F("toX", "split", "x")+
		`<sequenceFlow id="toB" sourceRef="split" targetRef="b"><conditionExpression>= false</conditionExpression></sequenceFlow>`+
		F("fx", "x", xTo)+F("fbx", "bx", "b")+
		F("inA", "a", "join")+F("inB", "b", "join")+F("out", "join", "after")+F("f9", "after", "end"))
}

// TestCON2InclusiveJoinWaitsForAnArmedBoundaryEvent pins how atlas reads Table 13.3 where
// a boundary event is involved (FLOW-05, ADR-0572). The table speaks of tokens on
// sequence flows and of paths "formed by sequence flow"; a boundary event's attachment
// to its host is not one. Atlas counts every live element instance as a token, and a
// boundary event armed on a waiting host is one: it sits on the boundary event's node,
// from which sequence flows lead on. Here bx reaches the empty flow inB and no occupied
// one, so the join waits although x itself reaches no incoming flow.
//
// The two ways it ends: x completes, bx is disarmed, and the join fires for a alone; or
// the timer fires, its token arrives on inB, and the join fires once for both flows.
// The task behind the join counts the firings; the path also lists the join for each
// arrival parked on it and bx for being armed.
func TestCON2InclusiveJoinWaitsForAnArmedBoundaryEvent(t *testing.T) {
	xml := con2BoundaryJoinModel("xEnd")
	waiting := con2Run(t, xml)
	if waiting.State != model.PIActive {
		t.Fatalf("state %v, want active while x waits; path=%v", waiting.State, waiting.Path)
	}
	con2Expect(t, "FLOW-05 boundary", waiting, map[string]int{"a": 1, "after": 0})

	completed := con2Run(t, xml, Complete("x"))
	if completed.State != model.PICompleted {
		t.Fatalf("state %v, want completed after x; path=%v", completed.State, completed.Path)
	}
	con2Expect(t, "FLOW-05 boundary (x completes)", completed, map[string]int{
		"x": 1, "xEnd": 1, "b": 0, "after": 1,
	})

	fired := con2Run(t, xml, Wait(31*time.Second))
	if fired.State != model.PICompleted {
		t.Fatalf("state %v, want completed after the timer; path=%v", fired.State, fired.Path)
	}
	con2Expect(t, "FLOW-05 boundary (timer fires)", fired, map[string]int{
		"b": 1, "xEnd": 0, "after": 1,
	})
}

// TestCON2ArmedBoundaryEventIsATokenOfItsOwn: the same model with x's own flow leading
// to a, so x reaches the occupied flow inA and does not block. The armed boundary event
// still does: it is tested as a token on bx, which reaches only the empty flow inB. So
// the join waits here, where it would fire at once if the boundary event were read as
// one more way out of x. When x completes, its token arrives on inA, which then holds
// two, and the join fires twice.
func TestCON2ArmedBoundaryEventIsATokenOfItsOwn(t *testing.T) {
	xml := con2BoundaryJoinModel("a")
	waiting := con2Run(t, xml)
	if waiting.State != model.PIActive {
		t.Fatalf("state %v, want active while x waits; path=%v", waiting.State, waiting.Path)
	}
	con2Expect(t, "FLOW-05 boundary as a token", waiting, map[string]int{"a": 1, "after": 0})

	done := con2Run(t, xml, Complete("x"))
	if done.State != model.PICompleted {
		t.Fatalf("state %v, want completed after x; path=%v", done.State, done.Path)
	}
	con2Expect(t, "FLOW-05 boundary as a token", done, map[string]int{"a": 2, "b": 0, "after": 2})
}

// TestCON2InclusiveJoinOnACycleIsNotHeldByALoopTokenThatReturnsToAnOccupiedFlow is the
// cyclic oracle for FLOW-06 (ADR-0572). The split takes p (a script, at the join's flow
// inP at once) and body (a waiting service task), not q. body lies on a loop: body →
// check → p → join, a back flow the model never takes here. body can reach the join only
// through inP, which is occupied, so it does not block, and the join fires for p while
// body still waits. Before ADR-0572 the join's ancestor set held body, and it waited.
func TestCON2InclusiveJoinOnACycleIsNotHeldByALoopTokenThatReturnsToAnOccupiedFlow(t *testing.T) {
	S, F, W := con2Script, con2Flow, con2Wait
	xml := con2Defs("", `<startEvent id="s"/><inclusiveGateway id="split"/>`+S("p")+S("q")+W("body")+
		`<exclusiveGateway id="check" default="done"/><inclusiveGateway id="join"/>`+S("after")+
		`<endEvent id="end"/><endEvent id="loopEnd"/>`+
		F("f0", "s", "split")+F("toP", "split", "p")+F("toBody", "split", "body")+
		`<sequenceFlow id="toQ" sourceRef="split" targetRef="q"><conditionExpression>= false</conditionExpression></sequenceFlow>`+
		F("inP", "p", "join")+F("inQ", "q", "join")+F("out", "join", "after")+F("f9", "after", "end")+
		F("fb", "body", "check")+F("done", "check", "loopEnd")+
		`<sequenceFlow id="again" sourceRef="check" targetRef="p"><conditionExpression>= false</conditionExpression></sequenceFlow>`)
	waiting := con2Run(t, xml)
	if waiting.State != model.PIActive {
		t.Fatalf("state %v, want active while body waits; path=%v", waiting.State, waiting.Path)
	}
	con2Expect(t, "FLOW-06 cycle", waiting, map[string]int{"p": 1, "join": 1, "after": 1, "end": 1})
	done := con2Run(t, xml, Complete("body"))
	if done.State != model.PICompleted {
		t.Fatalf("state %v, want completed after body; path=%v", done.State, done.Path)
	}
	con2Expect(t, "FLOW-06 cycle", done, map[string]int{"after": 1, "loopEnd": 1, "q": 0})
}

// TestCON3InclusiveJoinRecoversUnderThePathRule restarts with the join parked on a's
// token, b waiting at its task (it can reach only the empty flow, so it blocks) and x
// waiting at its task (it can also reach the occupied flow, so it does not). After the
// restart x sends a second token to the occupied flow, which still waits for b; b's token
// then fires the join, and the re-test before the second firing finds nothing left to wait
// for, so it fires again (ADR-0572).
func TestCON3InclusiveJoinRecoversUnderThePathRule(t *testing.T) {
	S, F, W := con2Script, con2Flow, con2Wait
	xml := con2Defs("", `<startEvent id="s"/><inclusiveGateway id="split"/>`+S("a")+W("b")+W("x")+
		`<exclusiveGateway id="route" default="toA"/><inclusiveGateway id="join"/>`+S("after")+`<endEvent id="end"/>`+
		F("f0", "s", "split")+F("f1", "split", "a")+F("f2", "split", "b")+F("f3", "split", "x")+
		F("fx", "x", "route")+F("toA", "route", "a")+
		`<sequenceFlow id="routeB" sourceRef="route" targetRef="b"><conditionExpression>= false</conditionExpression></sequenceFlow>`+
		F("inA", "a", "join")+F("inB", "b", "join")+F("out", "join", "after")+F("f9", "after", "end"))
	got := con3Restart(t, xml, 2, Complete("x"), Complete("b"))
	if got.State != model.PICompleted {
		t.Fatalf("after restart: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-05 restart (path rule)", got, map[string]int{"a": 2, "b": 1, "join": 3, "after": 2})
}

// TestCON2InclusiveJoinsThatWaitForEachOtherDeadlock pins FLOW-06's stated limit, the
// "vicious circle": two inclusive joins, each on the other's only path to one of its own
// empty incoming flows. a parks at j1 and b at j2; each waits for the other's token, so
// the instance stops with both parked and nothing else to do. Table 13.3's formula, which
// atlas follows since ADR-0572, blocks both joins in the same way: this is not a deviation
// from the text, it is the case the text leaves without progress.
func TestCON2InclusiveJoinsThatWaitForEachOtherDeadlock(t *testing.T) {
	S, F := con2Script, con2Flow
	xml := con2Defs("", `<startEvent id="s"/><parallelGateway id="split"/>`+S("a")+S("b")+
		`<inclusiveGateway id="j1"/><inclusiveGateway id="j2"/><endEvent id="e1"/><endEvent id="e2"/>`+
		F("f0", "s", "split")+F("f1", "split", "a")+F("f2", "split", "b")+
		F("inA", "a", "j1")+F("inB", "b", "j2")+F("j1j2", "j1", "j2")+F("j2j1", "j2", "j1")+
		F("out1", "j1", "e1")+F("out2", "j2", "e2"))
	got := con2Run(t, xml)
	if got.State != model.PIActive {
		t.Fatalf("state %v, want active (both joins parked); path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-06 vicious circle", got, map[string]int{"j1": 1, "j2": 1, "e1": 0, "e2": 0})
}
