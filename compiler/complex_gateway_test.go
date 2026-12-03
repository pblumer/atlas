package compiler

import (
	"strings"
	"testing"
)

// ADR-0551 part 2: the compiler half of the complex gateway.

const complexHead = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"` +
	` xmlns:zeebe="http://camunda.org/schema/zeebe/1.0"><process id="p" isExecutable="true">`

// complexXML is start → parallel split → tasks a and b → complex gateway cg → end e, with
// the given activation, cg's outgoing flows and any extra elements.
func complexXML(activation, out, extra string) string {
	act := ""
	if activation != "" {
		act = `<activationCondition>` + activation + `</activationCondition>`
	}
	return complexHead + `<startEvent id="s"/><parallelGateway id="split"/><task id="a"/><task id="b"/>` +
		`<complexGateway id="cg" default="d">` + act + `</complexGateway><endEvent id="e"/><endEvent id="e2"/>` +
		`<sequenceFlow id="f0" sourceRef="s" targetRef="split"/>` +
		`<sequenceFlow id="f1" sourceRef="split" targetRef="a"/><sequenceFlow id="f2" sourceRef="split" targetRef="b"/>` +
		`<sequenceFlow id="in_a" sourceRef="a" targetRef="cg"/><sequenceFlow id="in_b" sourceRef="b" targetRef="cg"/>` +
		out + extra + `</process></definitions>`
}

const complexGoodOut = `<sequenceFlow id="go" sourceRef="cg" targetRef="e"><conditionExpression>= waitingForStart</conditionExpression></sequenceFlow>` +
	`<sequenceFlow id="d" sourceRef="cg" targetRef="e2"><conditionExpression>= false</conditionExpression></sequenceFlow>`

func TestComplexGatewayCompilesWithPerFlowReach(t *testing.T) {
	cp, err := Parse(1, 1, strings.NewReader(complexXML("= activatedFlows >= 1", complexGoodOut, "")))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !cp.HasComplexGateways() {
		t.Fatal("HasComplexGateways = false")
	}
	cg := nodeByBpmnId(t, cp, "cg")
	if cg.Type != TypeComplexGateway || cg.Type.String() != "ComplexGateway" {
		t.Fatalf("type %v (%q), want ComplexGateway", cg.Type, cg.Type.String())
	}
	if TypeComplexGatewayReset.String() != "ComplexGatewayReset" {
		t.Fatalf("marker type name %q", TypeComplexGatewayReset.String())
	}
	if cp.ComplexGateway(cg.Detail).Activation == nil {
		t.Fatal("activation condition not compiled")
	}
	var gID int32 = -1
	for id := int32(0); id < int32(len(cp.nodes)); id++ {
		if cp.ElementBpmnId(id) == "cg" {
			gID = id
		}
	}
	reach := cp.ComplexIncomingReach(gID)
	if len(reach) != 2 {
		t.Fatalf("%d incoming reach sets, want 2", len(reach))
	}
	id := func(bpmn string) int32 {
		for i := int32(0); i < int32(len(cp.nodes)); i++ {
			if cp.ElementBpmnId(i) == bpmn {
				return i
			}
		}
		t.Fatalf("no node %q", bpmn)
		return -1
	}
	for _, fr := range reach {
		own, other := "a", "b"
		if cp.FlowBpmnId(fr.Flow) == "in_b" {
			own, other = "b", "a"
		}
		if !fr.Reach.Has(id(own)) || !fr.Reach.Has(id("split")) || !fr.Reach.Has(id("s")) {
			t.Errorf("flow %s: reach lacks its own upstream", cp.FlowBpmnId(fr.Flow))
		}
		if fr.Reach.Has(id(other)) || fr.Reach.Has(gID) {
			t.Errorf("flow %s: reach holds the other branch or the gateway", cp.FlowBpmnId(fr.Flow))
		}
	}
}

func TestComplexGatewayActivationThatDoesNotCompileIsRefused(t *testing.T) {
	_, err := Parse(1, 1, strings.NewReader(complexXML("= activatedFlows >=", complexGoodOut, "")))
	if err == nil || !strings.Contains(err.Error(), "cg") || !strings.Contains(err.Error(), "activation condition") {
		t.Fatalf("Parse = %v, want a refusal naming cg's activation condition", err)
	}
}

func complexHas(ps []Problem, rule string, sev Severity) int {
	n := 0
	for _, p := range ps {
		if p.Rule == rule && p.Severity == sev {
			n++
		}
	}
	return n
}

func TestComplexGatewayResetTokenWarning(t *testing.T) {
	good, err := ValidateModel(strings.NewReader(complexXML("= activatedFlows >= 1", complexGoodOut, "")))
	if err != nil {
		t.Fatal(err)
	}
	// The default d still warns: it fires on reset too when nothing else holds.
	if n := complexHas(good, RuleComplexResetToken, SeverityWarning); n != 1 {
		t.Fatalf("%d reset-token warnings with a guarded flow and a default, want 1 (the default): %+v", n, good)
	}
	bare := `<sequenceFlow id="go" sourceRef="cg" targetRef="e"/>` +
		`<sequenceFlow id="d" sourceRef="cg" targetRef="e2"/>`
	ps, err := ValidateModel(strings.NewReader(complexXML("= activatedFlows >= 1", bare, "")))
	if err != nil {
		t.Fatal(err)
	}
	if n := complexHas(ps, RuleComplexResetToken, SeverityWarning); n != 2 {
		t.Fatalf("%d reset-token warnings with an unguarded flow and a default, want 2: %+v", n, ps)
	}
	if n := complexHas(ps, RuleComplexActivation, SeverityError); n != 0 {
		t.Fatalf("an activation condition is present, yet %d activation errors", n)
	}
}

func TestComplexGatewayBindingShadowedWarning(t *testing.T) {
	writer := `<scriptTask id="w"><extensionElements><zeebe:script expression="= 1" resultVariable="waitingForStart"/>` +
		`</extensionElements></scriptTask><endEvent id="e3"/>` +
		`<sequenceFlow id="f9" sourceRef="split" targetRef="w"/><sequenceFlow id="f10" sourceRef="w" targetRef="e3"/>`
	ps, err := ValidateModel(strings.NewReader(complexXML("= activatedFlows >= 1", complexGoodOut, writer)))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range ps {
		if p.Rule == RuleComplexBindingShadowed && p.Severity == SeverityWarning && p.Element == "w" &&
			strings.Contains(p.Message, "waitingForStart") {
			found = true
		}
	}
	if !found {
		t.Fatalf("problems %+v lack %s on w", ps, RuleComplexBindingShadowed)
	}
	// The same write in a process without a complex gateway binds nothing, so no warning.
	plain := complexHead + `<startEvent id="s"/>` + strings.ReplaceAll(writer, `sourceRef="split"`, `sourceRef="s"`) + `</process></definitions>`
	ps, err = ValidateModel(strings.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	if n := complexHas(ps, RuleComplexBindingShadowed, SeverityWarning); n != 0 {
		t.Fatalf("%d shadowing warnings without a complex gateway, want 0", n)
	}
}
