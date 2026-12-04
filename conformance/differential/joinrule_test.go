//go:build differential

package differential

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/pblumer/atlas/conformance"
)

// joinFirings is what the inclusive-join comparison observes on either engine: how
// often the task behind the join has run while the waiting task still waits, how often
// it has run at the end, and whether the instance ended. The task behind the join runs
// once per firing, so its count is the number of firings.
type joinFirings struct {
	WhileWaiting int
	AtEnd        int
	Ended        bool
}

// joinRuleCase is one model of the comparison. atlasModel and the reference model under
// reference/models/ have the same element ids and flows; wait names the task that
// holds a token. The task is completed after the first count, unless boundary is set:
// then it is left alone and its interrupting boundary timer fires. atlas is what OMG
// BPMN 2.0.2 Table 13.3 gives as atlas reads it (ADR-0572), reference is what
// bpmn-engine did when the case was recorded.
type joinRuleCase struct {
	name       string
	atlasModel string
	refModel   string
	wait       string
	boundary   bool
	atlas      joinFirings
	reference  joinFirings
}

func joinDefs(process string) string {
	return `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"` +
		` xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" id="defs" targetNamespace="http://atlas/conformance">` +
		`<process id="proc" isExecutable="true">` + process + `</process></definitions>`
}

func joinScript(id string) string {
	return `<scriptTask id="` + id + `"><extensionElements><zeebe:script expression="= 1" resultVariable="` +
		id + `"/></extensionElements></scriptTask>`
}

func joinWait(id string) string {
	return `<serviceTask id="` + id + `"><extensionElements><zeebe:taskDefinition type="` + id +
		`"/></extensionElements></serviceTask>`
}

func joinFlow(id, from, to string) string {
	return `<sequenceFlow id="` + id + `" sourceRef="` + from + `" targetRef="` + to + `"/>`
}

func joinCond(id, from, to, feel string) string {
	return `<sequenceFlow id="` + id + `" sourceRef="` + from + `" targetRef="` + to +
		`"><conditionExpression>` + feel + `</conditionExpression></sequenceFlow>`
}

// joinPathRuleModel: the split takes a (at the join at once) and x (waiting), not b. x
// routes by default to a, which feeds the occupied flow inA, and by routeB to b, which
// feeds the empty flow inB. It is conformance's con2PathRuleModel.
func joinPathRuleModel(routeB string) string {
	S, F := joinScript, joinFlow
	return joinDefs(`<startEvent id="s"/><inclusiveGateway id="split"/>` + S("a") + S("b") + joinWait("x") +
		`<exclusiveGateway id="route" default="toA"/><inclusiveGateway id="join"/>` + S("after") + `<endEvent id="end"/>` +
		F("f0", "s", "split") + F("toAFromSplit", "split", "a") + F("toX", "split", "x") +
		joinCond("toB", "split", "b", "= false") +
		F("fx", "x", "route") + F("toA", "route", "a") + joinCond("routeB", "route", "b", routeB) +
		F("inA", "a", "join") + F("inB", "b", "join") + F("out", "join", "after") + F("f9", "after", "end"))
}

// joinBoundaryModel is the control model with an interrupting boundary timer bx on x
// that leads to b, which feeds the empty flow inB. Over sequence flows x reaches only
// xEnd; over its boundary event it reaches the empty flow and no occupied one.
func joinBoundaryModel() string {
	S, F := joinScript, joinFlow
	return joinDefs(`<startEvent id="s"/><inclusiveGateway id="split"/>` + S("a") + S("b") + joinWait("x") +
		`<boundaryEvent id="bx" attachedToRef="x"><timerEventDefinition><timeDuration>PT30S</timeDuration>` +
		`</timerEventDefinition></boundaryEvent>` +
		`<inclusiveGateway id="join"/>` + S("after") + `<endEvent id="end"/><endEvent id="xEnd"/>` +
		F("f0", "s", "split") + F("toA", "split", "a") + F("toX", "split", "x") +
		joinCond("toB", "split", "b", "= false") + F("fx", "x", "xEnd") + F("fbx", "bx", "b") +
		F("inA", "a", "join") + F("inB", "b", "join") + F("out", "join", "after") + F("f9", "after", "end"))
}

func joinRuleCases() []joinRuleCase {
	S, F := joinScript, joinFlow
	return []joinRuleCase{
		{
			// Control: x cannot reach the join. Every rule in question fires at once.
			name:     "unreachable",
			refModel: "join-unreachable.bpmn",
			wait:     "x",
			atlasModel: joinDefs(`<startEvent id="s"/><inclusiveGateway id="split"/>` + S("a") + S("b") + joinWait("x") +
				`<inclusiveGateway id="join"/>` + S("after") + `<endEvent id="end"/><endEvent id="xEnd"/>` +
				F("f0", "s", "split") + F("toA", "split", "a") + F("toX", "split", "x") +
				joinCond("toB", "split", "b", "= false") + F("fx", "x", "xEnd") +
				F("inA", "a", "join") + F("inB", "b", "join") + F("out", "join", "after") + F("f9", "after", "end")),
			atlas:     joinFirings{WhileWaiting: 1, AtEnd: 1, Ended: true},
			reference: joinFirings{WhileWaiting: 1, AtEnd: 1, Ended: true},
		},
		{
			// x can reach an occupied flow, so it does not block: one firing for a, and a
			// second for the token x sends to the same flow. The reference waits for x
			// and joins both tokens of inA in one firing.
			name:       "path-rule-occupied",
			refModel:   "join-pathrule-occupied.bpmn",
			wait:       "x",
			atlasModel: joinPathRuleModel("= false"),
			atlas:      joinFirings{WhileWaiting: 1, AtEnd: 2, Ended: true},
			reference:  joinFirings{WhileWaiting: 0, AtEnd: 1, Ended: true},
		},
		{
			// The same model with x's token going to b: a second firing on the flow the
			// first fired without. The reference waits for x and fires once for both.
			name:       "path-rule-empty",
			refModel:   "join-pathrule-empty.bpmn",
			wait:       "x",
			atlasModel: joinPathRuleModel("= true"),
			atlas:      joinFirings{WhileWaiting: 1, AtEnd: 2, Ended: true},
			reference:  joinFirings{WhileWaiting: 0, AtEnd: 1, Ended: true},
		},
		{
			// body lies on a loop back to p, whose flow inP is occupied; the loop is not
			// taken. Both engines fire once; the reference only after body has ended.
			name:     "cycle",
			refModel: "join-cycle.bpmn",
			wait:     "body",
			atlasModel: joinDefs(`<startEvent id="s"/><inclusiveGateway id="split"/>` + S("p") + S("q") + joinWait("body") +
				`<exclusiveGateway id="check" default="done"/><inclusiveGateway id="join"/>` + S("after") +
				`<endEvent id="end"/><endEvent id="loopEnd"/>` +
				F("f0", "s", "split") + F("toP", "split", "p") + F("toBody", "split", "body") +
				joinCond("toQ", "split", "q", "= false") +
				F("inP", "p", "join") + F("inQ", "q", "join") + F("out", "join", "after") + F("f9", "after", "end") +
				F("fb", "body", "check") + F("done", "check", "loopEnd") + joinCond("again", "check", "p", "= false")),
			atlas:     joinFirings{WhileWaiting: 1, AtEnd: 1, Ended: true},
			reference: joinFirings{WhileWaiting: 0, AtEnd: 1, Ended: true},
		},
		{
			// x cannot reach the join over sequence flows; its boundary timer bx leads to
			// the empty flow inB. Atlas counts the armed boundary event as a token of its
			// own and waits; completing x disarms it, and the join fires. The reference
			// does not wait for a boundary event.
			name:       "boundary-not-taken",
			refModel:   "join-boundary.bpmn",
			wait:       "x",
			atlasModel: joinBoundaryModel(),
			atlas:      joinFirings{WhileWaiting: 0, AtEnd: 1, Ended: true},
			reference:  joinFirings{WhileWaiting: 1, AtEnd: 1, Ended: true},
		},
		{
			// The same model with the boundary timer firing: its token arrives on inB.
			// Atlas fires once for both flows. The reference fired for a before and
			// fires a second time.
			name:       "boundary-taken",
			refModel:   "join-boundary.bpmn",
			wait:       "x",
			boundary:   true,
			atlasModel: joinBoundaryModel(),
			atlas:      joinFirings{WhileWaiting: 0, AtEnd: 1, Ended: true},
			reference:  joinFirings{WhileWaiting: 1, AtEnd: 2, Ended: true},
		},
	}
}

// TestDifferentialInclusiveJoinRule compares when and how often an inclusive join fires
// on atlas and on bpmn-engine (ADR-0572's open question). It is not an agreement test:
// the engines decide the join by different rules, and the test pins both.
//
//   - atlas follows Table 13.3's path rule: a token holds the join only if it can reach
//     an incoming flow without a token and none with one.
//   - bpmn-engine (bpmn-elements' ConvergingGateway) watches the activities upstream of
//     the join and fires once none of them is running. That is the rule atlas had
//     before ADR-0572 (ADR-0033), and it joins every token that arrived meanwhile in one
//     firing, where atlas takes one token per flow per firing (ADR-0290).
//   - A boundary event armed on a waiting task is a live element instance in atlas and
//     counts as a token on the boundary event's node. bpmn-engine does not wait for it.
//
// A failure on the reference side means the pinned bpmn-engine version changed its
// behaviour, or the version was raised: re-read the comparison and update the record in
// ADR-0572 and the register. A failure on the atlas side is a regression of ADR-0572.
func TestDifferentialInclusiveJoinRule(t *testing.T) {
	requireReference(t)
	for _, c := range joinRuleCases() {
		t.Run(c.name, func(t *testing.T) {
			atlas := atlasJoinFirings(t, c)
			reference := referenceJoinFirings(t, c)
			if atlas != c.atlas {
				t.Errorf("atlas = %+v, want %+v (Table 13.3 as ADR-0572 reads it)", atlas, c.atlas)
			}
			if reference != c.reference {
				t.Errorf("reference = %+v, recorded %+v: bpmn-engine no longer behaves as recorded", reference, c.reference)
			}
		})
	}
}

func atlasJoinFirings(t *testing.T, c joinRuleCase) joinFirings {
	t.Helper()
	run := func(steps ...conformance.Step) conformance.RunResult {
		res, err := conformance.Run(t.TempDir(), []byte(c.atlasModel), "", conformance.Start{}, steps)
		if err != nil {
			t.Fatalf("atlas run: %v", err)
		}
		return res
	}
	count := func(path []string) int {
		n := 0
		for _, id := range path {
			if id == "after" {
				n++
			}
		}
		return n
	}
	waiting := run()
	if waiting.State.String() == "completed" {
		t.Fatalf("atlas completed without %s being completed; path=%v", c.wait, waiting.Path)
	}
	step := conformance.Complete(c.wait)
	if c.boundary {
		step = conformance.Wait(31 * time.Second)
	}
	done := run(step)
	return joinFirings{
		WhileWaiting: count(waiting.Path),
		AtEnd:        count(done.Path),
		Ended:        done.State.String() == "completed",
	}
}

func referenceJoinFirings(t *testing.T, c joinRuleCase) joinFirings {
	t.Helper()
	mode := "--signal"
	if c.boundary {
		mode = "--hold"
	}
	cmd := exec.Command("node", "runner.js", filepath.Join("models", c.refModel), mode, c.wait)
	cmd.Dir = "reference"
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("reference run %s: %v, output: %s", c.refModel, err, out)
	}
	var o struct {
		Ended   bool           `json:"ended"`
		Waiting map[string]int `json:"waiting"`
		Counts  map[string]int `json:"counts"`
	}
	if err := json.Unmarshal(out, &o); err != nil {
		t.Fatalf("parse reference output: %v (%s)", err, out)
	}
	if o.Waiting == nil {
		t.Fatalf("reference never waited at %s: %s", c.wait, out)
	}
	return joinFirings{WhileWaiting: o.Waiting["after"], AtEnd: o.Counts["after"], Ended: o.Ended}
}
