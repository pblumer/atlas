package compiler

import (
	"strings"
	"testing"
)

// ADR-draft-activity-conditional-flows: the compiler reads an activity's
// default attribute, marks the activity that has to route when it completes, warns
// about the two shapes that leave a condition without a way out or without effect,
// and changes nothing about how a stored definition routes its gateways.

func flowByID(t *testing.T, cp *CompiledProcess, id string) *CompiledFlow {
	t.Helper()
	for i := int32(0); i < int32(cp.FlowCount()); i++ {
		if cp.FlowBpmnId(i) == id {
			return cp.Flow(i)
		}
	}
	t.Fatalf("no flow %q", id)
	return nil
}

func nodeByID(t *testing.T, cp *CompiledProcess, id string) *CompiledNode {
	t.Helper()
	idx, ok := cp.ElementIndexOf(id)
	if !ok {
		t.Fatalf("no element %q", id)
	}
	return cp.Node(idx)
}

func hasWarning(ps []Problem, rule, element string) bool {
	for _, p := range ps {
		if p.Rule == rule && p.Element == element && p.Severity == SeverityWarning {
			return true
		}
	}
	return false
}

const activityFlowTargets = `<endEvent id="e1"/><endEvent id="e2"/>`

// TestActivityDefaultAndConditionsCompile: every activity element type carries the
// default attribute, a flow it names becomes its default, and an activity is marked
// for routing exactly when one of its flows has a condition or is its default.
func TestActivityDefaultAndConditionsCompile(t *testing.T) {
	activities := map[string]string{
		"task":             `<task id="a" default="d"/>`,
		"manualTask":       `<manualTask id="a" default="d"/>`,
		"userTask":         `<userTask id="a" default="d"/>`,
		"serviceTask":      `<serviceTask id="a" default="d"><extensionElements><taskDefinition xmlns="http://camunda.org/schema/zeebe/1.0" type="w"/></extensionElements></serviceTask>`,
		"scriptTask":       `<scriptTask id="a" default="d"><extensionElements><script xmlns="http://camunda.org/schema/zeebe/1.0" expression="= 1" resultVariable="r"/></extensionElements></scriptTask>`,
		"receiveTask":      `<receiveTask id="a" default="d" messageRef="M"/>`,
		"subProcess":       `<subProcess id="a" default="d"><startEvent id="is"/><endEvent id="ie"/><sequenceFlow id="if" sourceRef="is" targetRef="ie"/></subProcess>`,
		"callActivity":     `<callActivity id="a" default="d"><extensionElements><calledElement xmlns="http://camunda.org/schema/zeebe/1.0" processId="other"/></extensionElements></callActivity>`,
		"adHocSubProcess":  `<adHocSubProcess id="a" default="d"><task id="it"/></adHocSubProcess>`,
		"businessRuleTask": `<businessRuleTask id="a" default="d"><extensionElements><calledDecision xmlns="http://camunda.org/schema/zeebe/1.0" decisionId="dec" resultVariable="r"/></extensionElements></businessRuleTask>`,
	}
	for kind, activity := range activities {
		t.Run(kind, func(t *testing.T) {
			xml := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><message id="M" name="m"/>` +
				`<process id="p" isExecutable="true"><startEvent id="s"/>` + activity + activityFlowTargets +
				`<sequenceFlow id="f1" sourceRef="s" targetRef="a"/>` +
				`<sequenceFlow id="c" sourceRef="a" targetRef="e1"><conditionExpression>= x &gt; 1</conditionExpression></sequenceFlow>` +
				`<sequenceFlow id="d" sourceRef="a" targetRef="e2"/></process></definitions>`
			cp, err := Parse(1, 1, strings.NewReader(xml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if !flowByID(t, cp, "d").Default {
				t.Errorf("flow d is not marked the default of %s a", kind)
			}
			if flowByID(t, cp, "c").Default {
				t.Errorf("flow c is marked a default")
			}
			if !nodeByID(t, cp, "a").ConditionalOut {
				t.Errorf("%s a is not marked as routing on completion", kind)
			}
		})
	}
}

// TestOnlyAnActivityThatAsksRoutes: the mark is what keeps every other activity on the
// path it always took, so it must be set for a condition alone and for a default alone,
// and for nothing else — not an activity with plain flows, not an event, not a gateway.
func TestOnlyAnActivityThatAsksRoutes(t *testing.T) {
	head := `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process id="p" isExecutable="true">`
	tail := `</process></definitions>`
	xml := head + `<startEvent id="s"/><task id="plain"/><task id="cond"/><task id="dflt" default="d2"/>` +
		`<exclusiveGateway id="g" default="g2"/><endEvent id="e"/>` +
		`<sequenceFlow id="s1" sourceRef="s" targetRef="plain"><conditionExpression>= true</conditionExpression></sequenceFlow>` +
		`<sequenceFlow id="p1" sourceRef="plain" targetRef="cond"/><sequenceFlow id="p2" sourceRef="plain" targetRef="e"/>` +
		`<sequenceFlow id="c1" sourceRef="cond" targetRef="dflt"><conditionExpression>= true</conditionExpression></sequenceFlow>` +
		`<sequenceFlow id="c2" sourceRef="cond" targetRef="e"/>` +
		`<sequenceFlow id="d1" sourceRef="dflt" targetRef="g"/><sequenceFlow id="d2" sourceRef="dflt" targetRef="e"/>` +
		`<sequenceFlow id="g1" sourceRef="g" targetRef="e"><conditionExpression>= true</conditionExpression></sequenceFlow>` +
		`<sequenceFlow id="g2" sourceRef="g" targetRef="e"/>` + tail
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	want := map[string]bool{"s": false, "plain": false, "cond": true, "dflt": true, "g": false, "e": false}
	for id, w := range want {
		if got := nodeByID(t, cp, id).ConditionalOut; got != w {
			t.Errorf("ConditionalOut of %s = %v, want %v", id, got, w)
		}
	}
}

// TestActivityDefaultMustBeItsOwnOutgoingFlow: an activity's default that names
// another element's flow is refused at deploy like a gateway's (ADR-0547), and an
// unknown flow id is a compile error.
func TestActivityDefaultMustBeItsOwnOutgoingFlow(t *testing.T) {
	xml := forbiddenHead + `<startEvent id="s"/><task id="a" default="other"/><task id="b"/><endEvent id="e1"/><endEvent id="e2"/>` +
		`<sequenceFlow id="f1" sourceRef="s" targetRef="a"/><sequenceFlow id="a1" sourceRef="a" targetRef="b"/>` +
		`<sequenceFlow id="other" sourceRef="b" targetRef="e1"/><sequenceFlow id="b2" sourceRef="b" targetRef="e2"/>` + forbiddenTail
	ps := forbiddenProblems(t, xml)
	if !hasForbidden(ps, RuleGatewayDefaultNotOutgoing, "a") {
		t.Fatalf("problems %+v lack %s on a", ps, RuleGatewayDefaultNotOutgoing)
	}
	for _, p := range ps {
		if p.Rule == RuleGatewayDefaultNotOutgoing && !strings.Contains(p.Message, "activity") {
			t.Errorf("the message speaks of a gateway where an activity declared the default: %s", p.Message)
		}
	}
	unknown := forbiddenHead + `<startEvent id="s"/><task id="a" default="nowhere"/><endEvent id="e"/>` +
		`<sequenceFlow id="f1" sourceRef="s" targetRef="a"/><sequenceFlow id="f2" sourceRef="a" targetRef="e"/>` + forbiddenTail
	if _, err := Parse(1, 1, strings.NewReader(unknown)); err == nil || !strings.Contains(err.Error(), "nowhere") {
		t.Fatalf("Parse = %v, want an error naming the unknown flow", err)
	}
}

// TestReloadDoesNotStartRoutingOnAForeignDefault pins what a stored definition keeps:
// a default attribute that named another element's flow never made an activity route
// — an activity did not read the mark — so on reload it marks nothing, in either
// direction, and the activities stay on the unconditional path.
func TestReloadDoesNotStartRoutingOnAForeignDefault(t *testing.T) {
	t.Run("a gateway names an activity's flow", func(t *testing.T) {
		xml := forbiddenHead + `<startEvent id="s"/><exclusiveGateway id="g" default="leak"/><task id="a"/><endEvent id="e1"/><endEvent id="e2"/>` +
			`<sequenceFlow id="f1" sourceRef="s" targetRef="g"/><sequenceFlow id="g1" sourceRef="g" targetRef="a"/>` +
			`<sequenceFlow id="leak" sourceRef="a" targetRef="e1"/><sequenceFlow id="a2" sourceRef="a" targetRef="e2"/>` + forbiddenTail
		cp, problems, err := ReloadNamed(1, 1, strings.NewReader(xml), "p")
		if err != nil || cp == nil {
			t.Fatalf("ReloadNamed: cp=%v err=%v", cp, err)
		}
		if !hasForbidden(problems, RuleGatewayDefaultNotOutgoing, "g") {
			t.Fatalf("reload problems %+v lack %s", problems, RuleGatewayDefaultNotOutgoing)
		}
		if flowByID(t, cp, "leak").Default || nodeByID(t, cp, "a").ConditionalOut {
			t.Fatalf("the activity started to route on a default a gateway declared")
		}
	})
	t.Run("an activity names a gateway's flow", func(t *testing.T) {
		xml := forbiddenHead + `<startEvent id="s"/><task id="a" default="leak"/><exclusiveGateway id="g"/><endEvent id="e1"/><endEvent id="e2"/>` +
			`<sequenceFlow id="f1" sourceRef="s" targetRef="a"/><sequenceFlow id="a1" sourceRef="a" targetRef="g"/>` +
			`<sequenceFlow id="leak" sourceRef="g" targetRef="e1"><conditionExpression>= false</conditionExpression></sequenceFlow>` +
			`<sequenceFlow id="g2" sourceRef="g" targetRef="e2"><conditionExpression>= true</conditionExpression></sequenceFlow>` + forbiddenTail
		cp, problems, err := ReloadNamed(1, 1, strings.NewReader(xml), "p")
		if err != nil || cp == nil {
			t.Fatalf("ReloadNamed: cp=%v err=%v", cp, err)
		}
		if !hasForbidden(problems, RuleGatewayDefaultNotOutgoing, "a") {
			t.Fatalf("reload problems %+v lack %s", problems, RuleGatewayDefaultNotOutgoing)
		}
		if flowByID(t, cp, "leak").Default {
			t.Fatalf("the gateway's flow became its default because an activity named it")
		}
	})
}

// TestConditionalFlowWarnings: an activity with nothing to fall back on is warned
// about, with the wording of clause 8.4.13 when the conditional flow is its only one;
// a condition on a flow that leaves an event or a parallel gateway is reported as
// having no effect. Neither stops a deploy.
func TestConditionalFlowWarnings(t *testing.T) {
	cond := `<conditionExpression>= x &gt; 1</conditionExpression>`
	t.Run("only conditional flows", func(t *testing.T) {
		xml := forbiddenHead + `<startEvent id="s"/><task id="a"/>` + activityFlowTargets +
			`<sequenceFlow id="f1" sourceRef="s" targetRef="a"/>` +
			`<sequenceFlow id="c1" sourceRef="a" targetRef="e1">` + cond + `</sequenceFlow>` +
			`<sequenceFlow id="c2" sourceRef="a" targetRef="e2">` + cond + `</sequenceFlow>` + forbiddenTail
		if ps := forbiddenProblems(t, xml); !hasWarning(ps, RuleActivityMissingDefault, "a") {
			t.Fatalf("problems %+v lack %s on a", ps, RuleActivityMissingDefault)
		}
		if _, err := Parse(1, 1, strings.NewReader(xml)); err != nil {
			t.Fatalf("a warning stopped the deploy: %v", err)
		}
	})
	t.Run("a single conditional flow", func(t *testing.T) {
		xml := forbiddenHead + `<startEvent id="s"/><task id="a"/><endEvent id="e1"/>` +
			`<sequenceFlow id="f1" sourceRef="s" targetRef="a"/>` +
			`<sequenceFlow id="c1" sourceRef="a" targetRef="e1">` + cond + `</sequenceFlow>` + forbiddenTail
		found := false
		for _, p := range forbiddenProblems(t, xml) {
			if p.Rule == RuleActivityMissingDefault && p.Element == "a" {
				found = strings.Contains(p.Message, "at least one other outgoing flow")
			}
		}
		if !found {
			t.Fatalf("no %s naming the rule of clause 8.4.13", RuleActivityMissingDefault)
		}
	})
	t.Run("with a way out", func(t *testing.T) {
		for name, flows := range map[string]string{
			"a flow without a condition": `<task id="a"/>` + activityFlowTargets + `<sequenceFlow id="c1" sourceRef="a" targetRef="e1">` + cond + `</sequenceFlow><sequenceFlow id="u" sourceRef="a" targetRef="e2"/>`,
			"a default":                  `<task id="a" default="u"/>` + activityFlowTargets + `<sequenceFlow id="c1" sourceRef="a" targetRef="e1">` + cond + `</sequenceFlow><sequenceFlow id="u" sourceRef="a" targetRef="e2"/>`,
			"no condition at all":        `<task id="a"/>` + activityFlowTargets + `<sequenceFlow id="u1" sourceRef="a" targetRef="e1"/><sequenceFlow id="u" sourceRef="a" targetRef="e2"/>`,
		} {
			xml := forbiddenHead + `<startEvent id="s"/>` + flows + `<sequenceFlow id="f1" sourceRef="s" targetRef="a"/>` + forbiddenTail
			if ps := forbiddenProblems(t, xml); hasWarning(ps, RuleActivityMissingDefault, "a") {
				t.Errorf("%s: warned although the activity always has a flow to take", name)
			}
		}
	})
	t.Run("a condition without effect", func(t *testing.T) {
		xml := forbiddenHead + `<startEvent id="s"/><parallelGateway id="pg"/><task id="a"/>` + activityFlowTargets +
			`<sequenceFlow id="f1" sourceRef="s" targetRef="pg">` + cond + `</sequenceFlow>` +
			`<sequenceFlow id="p1" sourceRef="pg" targetRef="a">` + cond + `</sequenceFlow>` +
			`<sequenceFlow id="p2" sourceRef="pg" targetRef="e1"/>` +
			`<sequenceFlow id="a1" sourceRef="a" targetRef="e2"/>` + forbiddenTail
		ps := forbiddenProblems(t, xml)
		for _, el := range []string{"s", "pg"} {
			if !hasWarning(ps, RuleFlowConditionIgnored, el) {
				t.Errorf("problems %+v lack %s on %s", ps, RuleFlowConditionIgnored, el)
			}
		}
		if hasWarning(ps, RuleFlowConditionIgnored, "a") {
			t.Errorf("an activity's flow is reported as ignoring its condition")
		}
		if _, err := Parse(1, 1, strings.NewReader(xml)); err != nil {
			t.Fatalf("a warning stopped the deploy: %v", err)
		}
	})
}
