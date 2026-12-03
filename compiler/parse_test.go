package compiler

import (
	"encoding/json"
	"strings"
	"testing"
)

const linearBPMN = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
                  xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" id="defs">
  <bpmn:process id="order" isExecutable="true">
    <bpmn:startEvent id="start"/>
    <bpmn:serviceTask id="task" name="Charge">
      <bpmn:extensionElements>
        <zeebe:taskDefinition type="payment" retries="5"/>
      </bpmn:extensionElements>
    </bpmn:serviceTask>
    <bpmn:endEvent id="end"/>
    <bpmn:sequenceFlow id="f1" sourceRef="start" targetRef="task"/>
    <bpmn:sequenceFlow id="f2" sourceRef="task" targetRef="end"/>
  </bpmn:process>
</bpmn:definitions>`

func TestParseLinearProcess(t *testing.T) {
	cp, err := Parse(99, 1, strings.NewReader(linearBPMN))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cp.Key != 99 || cp.Version != 1 {
		t.Errorf("key/version = %d/%d, want 99/1", cp.Key, cp.Version)
	}
	if got := cp.Intern(cp.BpmnProcessId); got != "order" {
		t.Errorf("BpmnProcessId = %q, want \"order\"", got)
	}

	starts := cp.StartEvents()
	if len(starts) != 1 {
		t.Fatalf("start events = %d, want 1", len(starts))
	}
	start := starts[0]
	if cp.Node(start).Type != TypeStartEvent {
		t.Fatalf("start node type = %v", cp.Node(start).Type)
	}

	// start → task → end
	out := cp.Outgoing(start)
	if len(out) != 1 {
		t.Fatalf("start outgoing = %d, want 1", len(out))
	}
	task := cp.Flow(out[0]).Target
	if cp.Node(task).Type != TypeServiceTask {
		t.Fatalf("expected service task after start, got %v", cp.Node(task).Type)
	}
	detail := cp.ServiceTask(cp.Node(task).Detail)
	if cp.Intern(detail.JobType) != "payment" || detail.Retries != 5 {
		t.Errorf("task detail jobType=%q retries=%d, want payment/5", cp.Intern(detail.JobType), detail.Retries)
	}

	out = cp.Outgoing(task)
	if len(out) != 1 || cp.Node(cp.Flow(out[0]).Target).Type != TypeEndEvent {
		t.Errorf("expected end event after task")
	}
}

func TestParseDefaultRetries(t *testing.T) {
	const noRetries = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="p">
    <startEvent id="s"/>
    <serviceTask id="t">
      <extensionElements><taskDefinition type="work"/></extensionElements>
    </serviceTask>
    <sequenceFlow id="f" sourceRef="s" targetRef="t"/>
  </process>
</definitions>`
	cp, err := Parse(1, 1, strings.NewReader(noRetries))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// the service task is element 1 (after the start event)
	var task int32 = -1
	for _, fid := range cp.Outgoing(cp.StartEvents()[0]) {
		task = cp.Flow(fid).Target
	}
	if detail := cp.ServiceTask(cp.Node(task).Detail); detail.Retries != defaultRetries {
		t.Errorf("retries = %d, want default %d", detail.Retries, defaultRetries)
	}
}

const businessRuleBPMN = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
                  xmlns:zeebe="http://camunda.org/schema/zeebe/1.0"
                  xmlns:atlas="http://atlas/schema/1.0" id="defs">
  <bpmn:process id="dinner" isExecutable="true">
    <bpmn:startEvent id="start"/>
    <bpmn:businessRuleTask id="decide" name="Pick dish">
      <bpmn:extensionElements>
        <zeebe:calledDecision decisionId="Dish" retries="5"/>
        <atlas:decisionInput name="Season" value="Winter"/>
        <atlas:decisionInput name="Guests" value="8"/>
      </bpmn:extensionElements>
    </bpmn:businessRuleTask>
    <bpmn:endEvent id="end"/>
    <bpmn:sequenceFlow id="f1" sourceRef="start" targetRef="decide"/>
    <bpmn:sequenceFlow id="f2" sourceRef="decide" targetRef="end"/>
  </bpmn:process>
</bpmn:definitions>`

func TestParseBusinessRuleTask(t *testing.T) {
	cp, err := Parse(7, 1, strings.NewReader(businessRuleBPMN))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	task := cp.Flow(cp.Outgoing(cp.StartEvents()[0])[0]).Target
	if cp.Node(task).Type != TypeBusinessRuleTask {
		t.Fatalf("expected business rule task after start, got %v", cp.Node(task).Type)
	}
	detail := cp.BusinessRuleTask(cp.Node(task).Detail)
	if got := cp.Intern(detail.DecisionId); got != "Dish" {
		t.Errorf("decisionId = %q, want Dish", got)
	}
	if cp.Intern(detail.JobType) != DMNJobType {
		t.Errorf("jobType = %q, want %q", cp.Intern(detail.JobType), DMNJobType)
	}
	if detail.Retries != 5 {
		t.Errorf("retries = %d, want 5", detail.Retries)
	}
	// Inputs are stored as a JSON object; the string value stays a string and the
	// numeric value keeps its JSON number type.
	var inputs map[string]any
	if err := json.Unmarshal([]byte(cp.Intern(detail.Inputs)), &inputs); err != nil {
		t.Fatalf("inputs not valid JSON: %v", err)
	}
	if inputs["Season"] != "Winter" {
		t.Errorf("Season = %#v, want \"Winter\"", inputs["Season"])
	}
	if inputs["Guests"] != float64(8) {
		t.Errorf("Guests = %#v, want 8", inputs["Guests"])
	}
	if out := cp.Outgoing(task); len(out) != 1 || cp.Node(cp.Flow(out[0]).Target).Type != TypeEndEvent {
		t.Errorf("expected end event after business rule task")
	}
}

func TestParseBusinessRuleTaskDefaults(t *testing.T) {
	const noRetries = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="p">
    <startEvent id="s"/>
    <businessRuleTask id="t"><extensionElements><calledDecision decisionId="D"/></extensionElements></businessRuleTask>
    <sequenceFlow id="f" sourceRef="s" targetRef="t"/>
  </process>
</definitions>`
	cp, err := Parse(1, 1, strings.NewReader(noRetries))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	task := cp.Flow(cp.Outgoing(cp.StartEvents()[0])[0]).Target
	detail := cp.BusinessRuleTask(cp.Node(task).Detail)
	if detail.Retries != defaultRetries {
		t.Errorf("retries = %d, want default %d", detail.Retries, defaultRetries)
	}
	if detail.Inputs != -1 {
		t.Errorf("Inputs index = %d, want -1 (no inputs)", detail.Inputs)
	}
}

func TestParseBusinessRuleTaskWithoutDecision(t *testing.T) {
	const missing = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <process id="p"><startEvent id="s"/><businessRuleTask id="t"/></process></definitions>`
	if _, err := Parse(1, 1, strings.NewReader(missing)); err == nil {
		t.Fatal("Parse of business rule task without decisionId = nil error, want error")
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name string
		xml  string
	}{
		{
			name: "no process",
			xml:  `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"></definitions>`,
		},
		{
			name: "no start event",
			xml: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
				<endEvent id="e"/></process></definitions>`,
		},
		{
			name: "service task without type",
			xml: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
				<startEvent id="s"/><serviceTask id="t"/></process></definitions>`,
		},
		{
			name: "dangling flow",
			xml: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
				<startEvent id="s"/><sequenceFlow id="f" sourceRef="s" targetRef="missing"/></process></definitions>`,
		},
		{
			name: "duplicate id",
			xml: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
				<startEvent id="s"/><endEvent id="s"/></process></definitions>`,
		},
		{
			// A receive task is executable (ADR-0102), but one with no messageRef cannot
			// resolve a message and is a deploy error, like a message catch with no ref.
			name: "receive task without messageRef",
			xml: `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
				<startEvent id="s"/><receiveTask id="g"/></process></definitions>`,
		},
		{
			name: "malformed xml",
			xml:  `<definitions><process`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse(1, 1, strings.NewReader(tt.xml)); err == nil {
				t.Errorf("Parse(%s) = nil error, want error", tt.name)
			}
		})
	}
}

// TestParseScriptTask compiles a Zeebe script task and checks its detail: a
// compiled FEEL expression and a result variable.
func TestParseScriptTask(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
	             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
	  <process id="p" isExecutable="true">
	    <startEvent id="s"/>
	    <scriptTask id="calc">
	      <extensionElements><zeebe:script expression="= 6 * 7" resultVariable="answer"/></extensionElements>
	    </scriptTask>
	    <endEvent id="e"/>
	    <sequenceFlow id="f1" sourceRef="s" targetRef="calc"/>
	    <sequenceFlow id="f2" sourceRef="calc" targetRef="e"/>
	  </process>
	</definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// Registration order: start(0), scriptTask(1), end(2).
	node := cp.Node(1)
	if node.Type != TypeScriptTask {
		t.Fatalf("node 1 type = %v, want ScriptTask", node.Type)
	}
	detail := cp.ScriptTask(node.Detail)
	if detail.ResultVar != "answer" {
		t.Errorf("result var = %q, want answer", detail.ResultVar)
	}
	if detail.Expr == nil {
		t.Error("script task has no compiled expression")
	}
}

// TestParseScriptTaskRejectsBadExpression fails deploy when the FEEL is invalid.
func TestParseScriptTaskRejectsBadExpression(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
	             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0">
	  <process id="p"><startEvent id="s"/>
	    <scriptTask id="calc"><extensionElements>
	      <zeebe:script expression="= 6 * " resultVariable="answer"/></extensionElements>
	    </scriptTask></process></definitions>`
	if _, err := Parse(1, 1, strings.NewReader(xml)); err == nil {
		t.Fatal("want a compile error for a malformed FEEL expression")
	}
}

// TestParseExclusiveGateway checks a gateway parses with a conditional flow and a
// marked default flow.
func TestParseExclusiveGateway(t *testing.T) {
	const gwBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
	  <process id="router" isExecutable="true">
	    <startEvent id="s"/>
	    <exclusiveGateway id="gw" default="toLow"/>
	    <endEvent id="high"/>
	    <endEvent id="low"/>
	    <sequenceFlow id="s2gw" sourceRef="s" targetRef="gw"/>
	    <sequenceFlow id="toHigh" sourceRef="gw" targetRef="high">
	      <conditionExpression>= amount &gt; 100</conditionExpression>
	    </sequenceFlow>
	    <sequenceFlow id="toLow" sourceRef="gw" targetRef="low"/>
	  </process>
	</definitions>`
	cp, err := Parse(1, 1, strings.NewReader(gwBPMN))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// start(0) → gateway(1)
	gw := cp.Flow(cp.Outgoing(cp.StartEvents()[0])[0]).Target
	if cp.Node(gw).Type != TypeExclusiveGateway {
		t.Fatalf("expected exclusive gateway, got %v", cp.Node(gw).Type)
	}
	var conditional, deflt int
	for _, fid := range cp.Outgoing(gw) {
		f := cp.Flow(fid)
		if f.Condition != nil {
			conditional++
		}
		if f.Default {
			deflt++
		}
	}
	if conditional != 1 {
		t.Errorf("conditional flows = %d, want 1", conditional)
	}
	if deflt != 1 {
		t.Errorf("default flows = %d, want 1", deflt)
	}
}

// TestParseExclusiveGatewayBadCondition fails deploy on invalid FEEL in a guard.
func TestParseExclusiveGatewayBadCondition(t *testing.T) {
	const bad = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
	  <process id="p"><startEvent id="s"/><exclusiveGateway id="gw"/><endEvent id="e"/>
	    <sequenceFlow id="a" sourceRef="s" targetRef="gw"/>
	    <sequenceFlow id="b" sourceRef="gw" targetRef="e"><conditionExpression>= amount &gt;</conditionExpression></sequenceFlow>
	  </process></definitions>`
	if _, err := Parse(1, 1, strings.NewReader(bad)); err == nil {
		t.Fatal("want a compile error for a malformed flow condition")
	}
}

// TestParseTimerCatchEvent parses an intermediate timer catch event.
func TestParseTimerCatchEvent(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
	  <process id="p" isExecutable="true">
	    <startEvent id="s"/>
	    <intermediateCatchEvent id="wait">
	      <timerEventDefinition><timeDuration>PT30S</timeDuration></timerEventDefinition>
	    </intermediateCatchEvent>
	    <endEvent id="e"/>
	    <sequenceFlow id="f1" sourceRef="s" targetRef="wait"/>
	    <sequenceFlow id="f2" sourceRef="wait" targetRef="e"/>
	  </process></definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	node := cp.Flow(cp.Outgoing(cp.StartEvents()[0])[0]).Target
	if cp.Node(node).Type != TypeTimerCatchEvent {
		t.Fatalf("node type = %v, want TimerCatchEvent", cp.Node(node).Type)
	}
	if d := cp.TimerCatch(cp.Node(node).Detail); d.Schedule.Kind != TimerDuration || d.Schedule.BaseNanos != 30e9 {
		t.Errorf("schedule = %+v, want duration %d", d.Schedule, int64(30e9))
	}
}

// TestParseTimerCatchEventErrors rejects a non-timer catch event and a bad duration.
func TestParseTimerCatchEventErrors(t *testing.T) {
	for _, xml := range []string{
		`<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
			<startEvent id="s"/><intermediateCatchEvent id="w"/></process></definitions>`,
		`<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
			<startEvent id="s"/><intermediateCatchEvent id="w"><timerEventDefinition><timeDuration>soon</timeDuration></timerEventDefinition></intermediateCatchEvent></process></definitions>`,
	} {
		if _, err := Parse(1, 1, strings.NewReader(xml)); err == nil {
			t.Errorf("want error for %.60s", xml)
		}
	}
}

// TestParseComplexGatewayNeedsAnActivationCondition: a complex gateway runs since
// ADR-0551, but one without an activation condition is refused with its rule and element,
// since BPMN says nothing about what an absent condition means. (This test used to pin the
// message for an element atlas could not run; the complex gateway was the last of those.)
func TestParseComplexGatewayNeedsAnActivationCondition(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
		<startEvent id="s"/><complexGateway id="Activity_1"/><endEvent id="e"/>
		<sequenceFlow id="f1" sourceRef="s" targetRef="Activity_1"/>
		<sequenceFlow id="f2" sourceRef="Activity_1" targetRef="e"/></process></definitions>`
	_, err := Parse(1, 1, strings.NewReader(xml))
	if err == nil {
		t.Fatal("want a refusal for a complex gateway without an activation condition")
	}
	for _, want := range []string{"Activity_1", RuleComplexActivation} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q should mention %q", err.Error(), want)
		}
	}
}

// TestParseTerminateEndCompiles: a <terminateEventDefinition> on an end event compiles to a
// TypeTerminateEndEvent — the "abort" end that ends its enclosing flow scope (ADR-0116). It used
// to be a deploy error (Atlas couldn't run it); it now runs.
func TestParseTerminateEndCompiles(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
		<startEvent id="s"/>
		<endEvent id="stop"><terminateEventDefinition/></endEvent>
		<sequenceFlow id="f" sourceRef="s" targetRef="stop"/></process></definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if n := nodeByBpmnId(t, cp, "stop"); n.Type != TypeTerminateEndEvent || n.Type.String() != "TerminateEndEvent" {
		t.Fatalf("terminate end type = %v (%q), want TerminateEndEvent", n.Type, n.Type.String())
	}
}

// A plain end event (no definition) still compiles — the guard is specific to the
// terminate definition, not end events in general.
func TestParsePlainEndStillCompiles(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
		<startEvent id="s"/><endEvent id="e"/>
		<sequenceFlow id="f" sourceRef="s" targetRef="e"/></process></definitions>`
	if _, err := Parse(1, 1, strings.NewReader(xml)); err != nil {
		t.Fatalf("plain end event should compile: %v", err)
	}
}

// TestParseParallelGateway parses a fork/join and checks the join's incoming
// count (what a parallel join waits on) is compiled correctly.
func TestParseParallelGateway(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
		<startEvent id="s"/>
		<parallelGateway id="fork"/>
		<task id="a"/><task id="b"/>
		<parallelGateway id="join"/>
		<endEvent id="e"/>
		<sequenceFlow id="f0" sourceRef="s" targetRef="fork"/>
		<sequenceFlow id="f1" sourceRef="fork" targetRef="a"/>
		<sequenceFlow id="f2" sourceRef="fork" targetRef="b"/>
		<sequenceFlow id="f3" sourceRef="a" targetRef="join"/>
		<sequenceFlow id="f4" sourceRef="b" targetRef="join"/>
		<sequenceFlow id="f5" sourceRef="join" targetRef="e"/></process></definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	fork := cp.Flow(cp.Outgoing(cp.StartEvents()[0])[0]).Target
	if cp.Node(fork).Type != TypeParallelGateway {
		t.Fatalf("node after start = %v, want ParallelGateway", cp.Node(fork).Type)
	}
	if got := cp.Node(fork).OutgoingCount; got != 2 {
		t.Errorf("fork OutgoingCount = %d, want 2", got)
	}
	// The join is the fork's outgoing tasks' shared target; it has two incoming.
	join := cp.Flow(cp.Outgoing(cp.Flow(cp.Outgoing(fork)[0]).Target)[0]).Target
	if cp.Node(join).Type != TypeParallelGateway || cp.Node(join).IncomingCount != 2 {
		t.Errorf("join type=%v incoming=%d, want ParallelGateway and 2", cp.Node(join).Type, cp.Node(join).IncomingCount)
	}
}

// reachOf returns the reach set IncomingReach gives for the flow from source into gateway.
func reachOf(t *testing.T, cp *CompiledProcess, gateway, source int32) NodeSet {
	t.Helper()
	for _, fr := range cp.IncomingReach(gateway) {
		if cp.Flow(fr.Flow).Source == source {
			return fr.Reach
		}
	}
	t.Fatalf("gateway %d has no reach set for its flow from %d", gateway, source)
	return NodeSet{}
}

// TestInclusiveJoinIncomingReach checks the per-flow reach an inclusive join relies on
// (ADR-0572): each incoming flow's set holds the nodes on its own branch and the shared
// upstream, not the other branch, the join or its downstream; and a node that is not a
// join has no sets at all.
//
// That last part is the contract worth pinning. The sets are computed at compile time
// for exactly the nodes that need them, so an empty answer means "not a join" — and a
// join whose sets went missing would look like a join with nothing upstream and fire
// early, which is the failure this precomputation must never introduce.
func TestInclusiveJoinIncomingReach(t *testing.T) {
	b := NewBuilder(1, "reach", 1)
	s := b.AddStartEvent()
	g := b.AddInclusiveGateway()
	a := b.AddTask()
	bb := b.AddTask()
	j := b.AddInclusiveGateway()
	e := b.AddEndEvent()
	b.Connect(s, g)
	b.Connect(g, a)
	b.Connect(g, bb)
	b.Connect(a, j)
	b.Connect(bb, j)
	b.Connect(j, e)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !cp.HasInclusiveJoins() {
		t.Fatal("HasInclusiveJoins = false")
	}
	if got := len(cp.IncomingReach(j)); got != 2 {
		t.Fatalf("%d reach sets for a join with two incoming flows, want 2", got)
	}
	for _, c := range []struct{ own, other int32 }{{a, bb}, {bb, a}} {
		reach := reachOf(t, cp, j, c.own)
		for _, anc := range []int32{s, g, c.own} {
			if !reach.Has(anc) {
				t.Errorf("flow from %d: reach lacks %d", c.own, anc)
			}
		}
		for _, not := range []int32{c.other, j, e} {
			if reach.Has(not) {
				t.Errorf("flow from %d: reach holds %d", c.own, not)
			}
		}
		if got := reach.Count(); got != 3 {
			t.Errorf("flow from %d: reach.Count() = %d, want 3", c.own, got)
		}
	}
	// The split has one incoming flow, so it is not a join and has no sets.
	if got := cp.IncomingReach(g); got != nil {
		t.Errorf("IncomingReach(split) = %v, want nil", got)
	}
	// Neither does a node of another kind, and querying one is safe.
	if got := cp.IncomingReach(s); got != nil {
		t.Error("a start event has reach sets")
	}
}

// TestInclusiveJoinIncomingReachOnACycle pins the part of Table 13.3 that makes the rule
// defined on cycles: a path counts only if it does not visit the join. A join inside a
// loop has the loop's nodes in its back flow's set only, and the entry's upstream in the
// entry flow's set only; nothing reaches the entry flow by going round the loop.
func TestInclusiveJoinIncomingReachOnACycle(t *testing.T) {
	b := NewBuilder(1, "reach-cycle", 1)
	s := b.AddStartEvent()
	before := b.AddTask()
	j := b.AddInclusiveGateway()
	body := b.AddTask()
	x := b.AddExclusiveGateway()
	e := b.AddEndEvent()
	b.Connect(s, before)
	b.Connect(before, j)
	b.Connect(j, body)
	b.Connect(body, x)
	b.Connect(x, j)
	b.Connect(x, e)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	entry, back := reachOf(t, cp, j, before), reachOf(t, cp, j, x)
	if !entry.Has(s) || !entry.Has(before) || entry.Count() != 2 {
		t.Errorf("entry reach count %d, want exactly {start, before}", entry.Count())
	}
	if !back.Has(x) || !back.Has(body) || back.Count() != 2 {
		t.Errorf("back reach count %d, want exactly {body, x}", back.Count())
	}
	if entry.Has(j) || back.Has(j) {
		t.Error("a reach set holds the join itself")
	}
}

// TestInclusiveJoinIncomingReachStopsAtTheScope pins what a nested subprocess contributes:
// its own node, on the flow it feeds, and nothing inside it. Sequence flows do not cross a
// scope boundary, so a token inside holds the join only through the subprocess's own
// element instance, which sits in the join's scope.
func TestInclusiveJoinIncomingReachStopsAtTheScope(t *testing.T) {
	b := NewBuilder(1, "reach-nested", 1)
	s := b.AddStartEvent()
	split := b.AddInclusiveGateway()
	a := b.AddTask()
	sub := b.AddSubProcess()
	b.PushScope(sub)
	is := b.AddStartEvent()
	it := b.AddTask()
	ie := b.AddEndEvent()
	b.Connect(is, it)
	b.Connect(it, ie)
	b.PopScope()
	j := b.AddInclusiveGateway()
	e := b.AddEndEvent()
	b.Connect(s, split)
	b.Connect(split, a)
	b.Connect(split, sub)
	b.Connect(a, j)
	b.Connect(sub, j)
	b.Connect(j, e)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	viaSub := reachOf(t, cp, j, sub)
	if !viaSub.Has(sub) || viaSub.Has(a) {
		t.Error("the subprocess's flow does not hold exactly its own branch")
	}
	for _, inner := range []int32{is, it, ie} {
		if viaSub.Has(inner) || reachOf(t, cp, j, a).Has(inner) {
			t.Errorf("a reach set holds inner node %d", inner)
		}
	}
}

// TestEveryInclusiveJoinHasItsReachSets is the completeness half: the engine reads the
// sets for whatever inclusive join a token arrives at, and there is no fallback if they
// are absent. So every such node in a built process must have one per incoming flow.
func TestEveryInclusiveJoinHasItsReachSets(t *testing.T) {
	b := NewBuilder(2, "many-joins", 1)
	start := b.AddStartEvent()
	split := b.AddInclusiveGateway()
	one, two := b.AddTask(), b.AddTask()
	first := b.AddInclusiveGateway()
	after := b.AddTask()
	split2 := b.AddInclusiveGateway()
	three, four := b.AddTask(), b.AddTask()
	second := b.AddInclusiveGateway()
	end := b.AddEndEvent()
	b.Connect(start, split)
	b.Connect(split, one)
	b.Connect(split, two)
	b.Connect(one, first)
	b.Connect(two, first)
	b.Connect(first, after)
	b.Connect(after, split2)
	b.Connect(split2, three)
	b.Connect(split2, four)
	b.Connect(three, second)
	b.Connect(four, second)
	b.Connect(second, end)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, join := range []int32{first, second} {
		if len(cp.IncomingReach(join)) != 2 {
			t.Errorf("inclusive join %d lacks a reach set per incoming flow; a join without one fires early", join)
		}
	}
	if !reachOf(t, cp, second, three).Has(first) || !reachOf(t, cp, second, four).Has(first) {
		t.Error("the second join does not see the first upstream of both its flows")
	}
}

// TestParseInclusiveGateway parses an inclusive split with a default flow and
// checks the node type, incoming count on the join, and default marking.
func TestParseInclusiveGateway(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
		<startEvent id="s"/>
		<inclusiveGateway id="split" default="fdef"/>
		<task id="a"/><task id="b"/>
		<inclusiveGateway id="join"/>
		<endEvent id="e"/>
		<sequenceFlow id="f0" sourceRef="s" targetRef="split"/>
		<sequenceFlow id="fa" sourceRef="split" targetRef="a"><conditionExpression>= x &gt; 0</conditionExpression></sequenceFlow>
		<sequenceFlow id="fdef" sourceRef="split" targetRef="b"/>
		<sequenceFlow id="f3" sourceRef="a" targetRef="join"/>
		<sequenceFlow id="f4" sourceRef="b" targetRef="join"/>
		<sequenceFlow id="f5" sourceRef="join" targetRef="e"/></process></definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	split := cp.Flow(cp.Outgoing(cp.StartEvents()[0])[0]).Target
	if cp.Node(split).Type != TypeInclusiveGateway {
		t.Fatalf("node after start = %v, want InclusiveGateway", cp.Node(split).Type)
	}
	// The default flow (fdef) is marked; the conditional one (fa) is not.
	var sawDefault, sawCond bool
	for _, fid := range cp.Outgoing(split) {
		f := cp.Flow(fid)
		if f.Default {
			sawDefault = true
		}
		if f.Condition != nil {
			sawCond = true
		}
	}
	if !sawDefault || !sawCond {
		t.Errorf("split flows: default=%v cond=%v, want both true", sawDefault, sawCond)
	}
	join := cp.Flow(cp.Outgoing(cp.Flow(cp.Outgoing(split)[0]).Target)[0]).Target
	if cp.Node(join).Type != TypeInclusiveGateway || cp.Node(join).IncomingCount != 2 {
		t.Errorf("join type=%v incoming=%d, want InclusiveGateway and 2", cp.Node(join).Type, cp.Node(join).IncomingCount)
	}
}

// TestParsePlainTaskPassThrough confirms an undefined <task> and a <manualTask>
// now compile (as pass-through nodes) rather than being rejected.
func TestParsePlainTaskPassThrough(t *testing.T) {
	const xml = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p">
		<startEvent id="s"/><task id="t1"/><manualTask id="t2"/><endEvent id="e"/>
		<sequenceFlow id="f1" sourceRef="s" targetRef="t1"/>
		<sequenceFlow id="f2" sourceRef="t1" targetRef="t2"/>
		<sequenceFlow id="f3" sourceRef="t2" targetRef="e"/></process></definitions>`
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	task := cp.Flow(cp.Outgoing(cp.StartEvents()[0])[0]).Target
	if cp.Node(task).Type != TypeTask {
		t.Fatalf("node after start = %v, want Task (pass-through)", cp.Node(task).Type)
	}
}

// TestNodeSetIsSafeToAskAboutAnything: the set is indexed by node id, so a query
// outside its range must answer no rather than reach past its bits. The engine only
// ever asks about real nodes, but a set whose safety depends on its caller is a set
// that will be unsafe the day it gets another one.
func TestNodeSetIsSafeToAskAboutAnything(t *testing.T) {
	b := NewBuilder(3, "bounds", 1)
	s := b.AddStartEvent()
	split := b.AddInclusiveGateway()
	one, two := b.AddTask(), b.AddTask()
	join := b.AddInclusiveGateway()
	e := b.AddEndEvent()
	b.Connect(s, split)
	b.Connect(split, one)
	b.Connect(split, two)
	b.Connect(one, join)
	b.Connect(two, join)
	b.Connect(join, e)
	cp, err := b.Build()
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	set := cp.IncomingReach(join)[0].Reach
	for _, id := range []int32{-1, -1000, 1 << 20} {
		if set.Has(id) {
			t.Errorf("Has(%d) = true, want false for an id outside the graph", id)
		}
	}
	// And the zero set answers the same way without a graph behind it at all.
	var empty NodeSet
	if empty.Has(0) || empty.Has(-1) || empty.Count() != 0 {
		t.Error("the zero NodeSet is not empty")
	}
}
