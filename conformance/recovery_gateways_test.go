package conformance

import (
	"testing"

	"github.com/pblumer/atlas/model"
)

// CON3 restart cases for two gateway rows that hold an instance between steps.
//
// FLOW-13: an exclusive or inclusive gateway without a default flow whose conditions
// are all false keeps its token and raises an incident (DEV-02). The cases restart the
// engine from the log while the gateway is parked there, so con3Restart compares the
// recovered incident and element with the live ones, then set the variable the
// conditions read and resolve the incident on the recovered engine: the decision is
// taken again, exactly once.
//
// FLOW-06: an inclusive join on a cycle. Since ADR-0572 the join waits for a token that
// can still reach an empty incoming flow without passing the join itself. The case
// restarts while the join holds one token and waits for the other, in the first and in
// the second round of the cycle.

// con3UnroutableExclusive: s → x (x = 1) → gw; gw's only flow, to chosen, needs x = 2,
// and there is no default.
func con3UnroutableExclusive() []byte {
	F := con2Flow
	return con2Defs("", `<startEvent id="s"/>`+con2Script("x")+
		`<exclusiveGateway id="gw"/><endEvent id="chosen"/>`+
		F("f1", "s", "x")+F("f2", "x", "gw")+
		con2CondFlow("f_chosen", "gw", "chosen", "= x = 2"))
}

// TestCON3UnroutableExclusiveGatewaySurvivesARestart (FLOW-13): the parked gateway and
// its incident come back after the restart; once x is 2, resolving routes the token to
// chosen, and the gateway is not entered again.
func TestCON3UnroutableExclusiveGatewaySurvivesARestart(t *testing.T) {
	got := con3Restart(t, con3UnroutableExclusive(), 0, SetVariable("x", "2"), Resolve("gw"))
	if got.State != model.PICompleted {
		t.Fatalf("after the restart and the resolve: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-13 restart", got, map[string]int{"x": 1, "gw": 1, "chosen": 1})
}

// TestCON3UnroutableInclusiveGatewaySurvivesARestart (FLOW-13): the same for an
// inclusive split. route is 0, so neither condition holds and the split parks; after
// the restart route is set to 2 and the resolve takes only b's flow.
func TestCON3UnroutableInclusiveGatewaySurvivesARestart(t *testing.T) {
	F, C := con2Flow, con2CondFlow
	xml := con2Defs("", `<startEvent id="s"/>`+
		`<scriptTask id="seed"><extensionElements><zeebe:script expression="= 0" resultVariable="route"/></extensionElements></scriptTask>`+
		`<inclusiveGateway id="split"/>`+con2Script("a")+con2Script("b")+
		`<endEvent id="endA"/><endEvent id="endB"/>`+
		F("f0", "s", "seed")+F("f1", "seed", "split")+
		C("toA", "split", "a", "= route = 1")+C("toB", "split", "b", "= route = 2")+
		F("fa", "a", "endA")+F("fb", "b", "endB"))
	got := con3Restart(t, xml, 0, SetVariable("route", "2"), Resolve("split"))
	if got.State != model.PICompleted {
		t.Fatalf("after the restart and the resolve: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-13 restart", got, map[string]int{"split": 1, "a": 0, "b": 1, "endA": 0, "endB": 1})
}

// con3CyclicJoin: init sets rounds = 0; merge → split, which takes p (a script, on the
// join's flow inP at once) and body (a waiting service task, on inB). join → after
// (rounds + 1) → loop, which goes back to merge while rounds < 2 and otherwise ends. So
// the join lies on the cycle, and body's token can reach inP again only through the
// join; under ADR-0572 that path does not count, body blocks, and the join waits for
// it in each round.
func con3CyclicJoin() []byte {
	F := con2Flow
	return con2Defs("", `<startEvent id="s"/>`+
		`<scriptTask id="init"><extensionElements><zeebe:script expression="= 0" resultVariable="rounds"/></extensionElements></scriptTask>`+
		`<exclusiveGateway id="merge"/><inclusiveGateway id="split"/>`+con2Script("p")+con2Wait("body")+
		`<inclusiveGateway id="join"/>`+
		`<scriptTask id="after"><extensionElements><zeebe:script expression="= rounds + 1" resultVariable="rounds"/></extensionElements></scriptTask>`+
		`<exclusiveGateway id="loop" default="out"/><endEvent id="end"/>`+
		F("f0", "s", "init")+F("f1", "init", "merge")+F("f2", "merge", "split")+
		F("toP", "split", "p")+F("toBody", "split", "body")+
		F("inP", "p", "join")+F("inB", "body", "join")+
		F("f3", "join", "after")+F("f4", "after", "loop")+
		con2CondFlow("again", "loop", "merge", "= rounds &lt; 2")+F("out", "loop", "end"))
}

// TestCON3CyclicInclusiveJoinWaitSurvivesARestart (FLOW-06) restarts in the first round,
// with p's token at the join and body waiting, and drives both rounds on the recovered
// engine: the join fires once per round, after body's token.
func TestCON3CyclicInclusiveJoinWaitSurvivesARestart(t *testing.T) {
	got := con3Restart(t, con3CyclicJoin(), 1, Complete("body"), Complete("body"))
	con3ExpectCyclicJoin(t, got)
}

// TestCON3CyclicInclusiveJoinWaitSurvivesARestartInTheSecondRound (FLOW-06) restarts
// after the first round, when the join waits again on the cycle's second pass.
func TestCON3CyclicInclusiveJoinWaitSurvivesARestartInTheSecondRound(t *testing.T) {
	got := con3RestartAfter(t, con3CyclicJoin(), []Step{Complete("body")}, 1, Complete("body"))
	con3ExpectCyclicJoin(t, got)
}

// con3ExpectCyclicJoin checks that the instance ran two rounds: the join fired once in
// each (after ran twice), and the loop ended after the second.
func con3ExpectCyclicJoin(t *testing.T, got RunResult) {
	t.Helper()
	if got.State != model.PICompleted {
		t.Fatalf("after both rounds: state %v, want completed; path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-06 restart", got, map[string]int{"split": 2, "p": 2, "body": 2, "after": 2, "end": 1})
	if c := got.Variables["rounds"]; c != "2" {
		t.Errorf("rounds = %q, want 2: the join fired once per round", c)
	}
}
