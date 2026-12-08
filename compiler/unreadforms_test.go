package compiler

import (
	"errors"
	"strings"
	"testing"
)

// unreadFormsBPMN is a process with every event position a definition can sit on: a start
// event, a boundary event on a user task, an intermediate catch, an intermediate throw and
// an end event. The placeholders take the definitions and attributes a case puts there; the
// defaults are what atlas runs today.
const unreadFormsBPMN = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:ext="urn:example:ext">
  <message id="M" name="m"/><signal id="S1" name="one"/><signal id="S2" name="two"/>
  <timerEventDefinition id="T0"><timeDuration>PT1M</timeDuration></timerEventDefinition>
  <process id="p" isExecutable="true">
    <startEvent id="s"{SA}>{S}</startEvent>
    {WORK}
    <boundaryEvent id="b" attachedToRef="work"{BA}>{B}</boundaryEvent>
    <intermediateCatchEvent id="c"{CA}>{C}</intermediateCatchEvent>
    <intermediateThrowEvent id="th">{T}</intermediateThrowEvent>
    <endEvent id="e">{E}</endEvent>
    <endEvent id="be"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="work"/>
    <sequenceFlow id="f2" sourceRef="work" targetRef="c"/>
    <sequenceFlow id="f3" sourceRef="c" targetRef="th"/>
    <sequenceFlow id="f4" sourceRef="th" targetRef="e"/>
    <sequenceFlow id="f5" sourceRef="b" targetRef="be"/>
  </process>
</definitions>`

const (
	defTimer   = `<timerEventDefinition><timeDuration>PT1H</timeDuration></timerEventDefinition>`
	defSignal1 = `<signalEventDefinition signalRef="S1"/>`
	defSignal2 = `<signalEventDefinition signalRef="S2"/>`
	defMessage = `<messageEventDefinition messageRef="M"/>`
	defRef     = `<eventDefinitionRef>T0</eventDefinitionRef>`
)

// unreadFormsModel fills unreadFormsBPMN: slots maps a placeholder to its content, and the
// ones a case leaves out keep the defaults.
func unreadFormsModel(slots map[string]string) string {
	fill := map[string]string{
		"{SA}": "", "{S}": "",
		"{WORK}": `<userTask id="work"/>`,
		"{BA}":   "", "{B}": defTimer,
		"{CA}": "", "{C}": `<timerEventDefinition><timeDuration>PT1M</timeDuration></timerEventDefinition>`,
		"{T}": "", "{E}": "",
	}
	for k, v := range slots {
		fill[k] = v
	}
	out := unreadFormsBPMN
	for k, v := range fill {
		out = strings.ReplaceAll(out, k, v)
	}
	return out
}

type unreadCase struct {
	name    string
	slots   map[string]string
	rule    string
	element string
	says    string
}

// unreadFormCases are the forms ADR-0585 refuses, one per event position and form.
var unreadFormCases = []unreadCase{
	{"start two kinds", map[string]string{"{S}": defMessage + defSignal1}, RuleEventMultipleDefinitions, "s", "carries 2 event definitions"},
	{"start two of one kind", map[string]string{"{S}": defSignal1 + defSignal2}, RuleEventMultipleDefinitions, "s", "carries 2 event definitions"},
	{"start parallelMultiple", map[string]string{"{SA}": ` parallelMultiple="true"`, "{S}": defSignal1}, RuleEventMultipleDefinitions, "s", `parallelMultiple="true"`},
	{"start parallelMultiple and two kinds", map[string]string{"{SA}": ` parallelMultiple="true"`, "{S}": defMessage + defSignal1}, RuleEventMultipleDefinitions, "s", `parallelMultiple="true"`},
	{"boundary two kinds", map[string]string{"{B}": defTimer + defSignal1}, RuleEventMultipleDefinitions, "b", "one boundary event per trigger"},
	{"boundary parallelMultiple", map[string]string{"{BA}": ` parallelMultiple="TRUE"`}, RuleEventMultipleDefinitions, "b", `parallelMultiple="true"`},
	{"catch two kinds", map[string]string{"{C}": defTimer + defSignal1}, RuleEventMultipleDefinitions, "c", "any one of them triggers"},
	{"catch parallelMultiple", map[string]string{"{CA}": ` parallelMultiple="true"`}, RuleEventMultipleDefinitions, "c", "parallel gateway"},
	{"throw two of one kind", map[string]string{"{T}": defSignal1 + defSignal2}, RuleEventMultipleDefinitions, "th", "one throw event per result"},
	{"end two of one kind", map[string]string{"{E}": defSignal1 + defSignal2}, RuleEventMultipleDefinitions, "e", "produces every one of its results"},
	{"start definition ref", map[string]string{"{S}": defRef}, RuleEventDefinitionRef, "s", "eventDefinitionRef"},
	{"boundary definition ref beside a definition", map[string]string{"{B}": defTimer + defRef}, RuleEventDefinitionRef, "b", "ignores the reference"},
	{"receive task instantiate", map[string]string{"{WORK}": `<receiveTask id="work" messageRef="M" instantiate="true"/>`}, RuleReceiveTaskInstantiate, "work", "message start event"},
}

// TestParseRefusesWhatAtlasWouldPassOver: each form deploys today without a word and runs
// differently from what it states. A deploy refuses it, anchored to the element, with a
// message that names what to model instead (ADR-0585).
func TestParseRefusesWhatAtlasWouldPassOver(t *testing.T) {
	for _, tc := range unreadFormCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(1, 1, strings.NewReader(unreadFormsModel(tc.slots)))
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("Parse err = %v, want a ValidationError", err)
			}
			var found bool
			for _, p := range ve.Problems {
				if p.Rule != tc.rule {
					continue
				}
				found = true
				if p.Severity != SeverityError || p.Element != tc.element {
					t.Errorf("problem = %+v, want an error anchored to %q", p, tc.element)
				}
				if !strings.Contains(p.Message, tc.says) {
					t.Errorf("message = %q, want it to say %q", p.Message, tc.says)
				}
			}
			if !found {
				t.Fatalf("problems = %+v, want %s", ve.Problems, tc.rule)
			}
		})
	}
}

// TestParseAcceptsWhatAtlasRuns: one definition, the defaults written out loud, and a child
// in a foreign namespace whose name happens to end in EventDefinition all deploy as before.
func TestParseAcceptsWhatAtlasRuns(t *testing.T) {
	for name, slots := range map[string]map[string]string{
		"the defaults":                  nil,
		"one definition each":           {"{S}": defMessage, "{T}": defSignal1, "{E}": defSignal2},
		"parallelMultiple false":        {"{SA}": ` parallelMultiple="false"`, "{S}": defSignal1, "{CA}": ` parallelMultiple="false"`},
		"instantiate false":             {"{WORK}": `<receiveTask id="work" messageRef="M" instantiate="false"/>`},
		"a foreign definition-like tag": {"{S}": defSignal1 + `<extensionElements><ext:fooEventDefinition/></extensionElements>`, "{E}": `<ext:barEventDefinition/>`},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(1, 1, strings.NewReader(unreadFormsModel(slots))); err != nil {
				t.Fatalf("Parse: %v", err)
			}
		})
	}
}

// TestValidateModelReportsWhatAtlasWouldPassOver keeps the Modeler's Problems panel
// telling the same truth as a deploy, for every case.
func TestValidateModelReportsWhatAtlasWouldPassOver(t *testing.T) {
	for _, tc := range unreadFormCases {
		t.Run(tc.name, func(t *testing.T) {
			ps, err := ValidateModel(strings.NewReader(unreadFormsModel(tc.slots)))
			if err != nil {
				t.Fatalf("ValidateModel: %v", err)
			}
			for _, p := range ps {
				if p.Rule == tc.rule && p.Element == tc.element && p.Severity == SeverityError {
					return
				}
			}
			t.Fatalf("problems = %+v, want %s on %q", ps, tc.rule, tc.element)
		})
	}
}

// TestReloadKeepsWhatAtlasWouldPassOver draws the ADR-0177 line: a definition stored before
// the rules existed comes back on reload with the finding beside it, and its compiled
// process is the one an unrefused compile of the same document gives, node for node: the
// rules decide only whether a model may be deployed (ADR-0393, I5).
func TestReloadKeepsWhatAtlasWouldPassOver(t *testing.T) {
	for _, tc := range unreadFormCases {
		t.Run(tc.name, func(t *testing.T) {
			model := unreadFormsModel(tc.slots)
			cp, problems, err := ReloadNamed(1, 1, strings.NewReader(model), "p")
			if err != nil {
				t.Fatalf("ReloadNamed: %v", err)
			}
			if cp == nil {
				t.Fatal("ReloadNamed returned no compiled process")
			}
			var found bool
			for _, p := range problems {
				found = found || p.Rule == tc.rule
			}
			if !found {
				t.Fatalf("problems = %+v, want %s reported", problems, tc.rule)
			}
			if len(cp.unreadForms) == 0 {
				t.Fatal("the reloaded process carries no record of the form")
			}
			// The same document with the records dropped validates to what it did before the
			// rules: the graph itself carries nothing of them.
			saved := cp.unreadForms
			cp.unreadForms = nil
			for _, p := range Validate(cp) {
				if p.Rule == RuleEventMultipleDefinitions || p.Rule == RuleEventDefinitionRef || p.Rule == RuleReceiveTaskInstantiate {
					t.Errorf("without the record, Validate still reports %+v", p)
				}
			}
			cp.unreadForms = saved
		})
	}
}

// TestUnreadFormsDoNotChangeTheCompiledGraph: the walk only records. A model with a second
// definition on its start event compiles to the same node types as the model with the
// definition atlas keeps, which is what every stored definition has been running as.
func TestUnreadFormsDoNotChangeTheCompiledGraph(t *testing.T) {
	two, _, err := ReloadNamed(1, 1, strings.NewReader(unreadFormsModel(map[string]string{"{S}": defSignal1 + defSignal2})), "p")
	if err != nil {
		t.Fatalf("ReloadNamed (two): %v", err)
	}
	one, err := Parse(1, 1, strings.NewReader(unreadFormsModel(map[string]string{"{S}": defSignal2})))
	if err != nil {
		t.Fatalf("Parse (one): %v", err)
	}
	if len(two.nodes) != len(one.nodes) {
		t.Fatalf("nodes = %d, want %d", len(two.nodes), len(one.nodes))
	}
	for i := range one.nodes {
		if two.nodes[i].Type != one.nodes[i].Type {
			t.Errorf("node %d type = %v, want %v", i, two.nodes[i].Type, one.nodes[i].Type)
		}
	}
	if got, want := two.SignalStart(nodeByBpmnId(t, two, "s").Detail).SignalName, one.SignalStart(nodeByBpmnId(t, one, "s").Detail).SignalName; got != want {
		t.Errorf("signal of the start event = %q, want %q (the later definition's attributes win, as before)", got, want)
	}
}

// TestParseRefusesWhatAtlasWouldPassOverInsideASubprocess: the record covers every scope,
// not only the root. An end event inside an embedded subprocess with two results, and the
// start event of an event subprocess with two triggers, are refused like their root-level
// counterparts.
func TestParseRefusesWhatAtlasWouldPassOverInsideASubprocess(t *testing.T) {
	const model = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL">
  <signal id="S1" name="one"/><signal id="S2" name="two"/>
  <process id="p" isExecutable="true">
    <startEvent id="s"/>
    <subProcess id="sub">
      <startEvent id="ss"/>
      <endEvent id="se">` + defSignal1 + defSignal2 + `</endEvent>
      <sequenceFlow id="i1" sourceRef="ss" targetRef="se"/>
    </subProcess>
    <subProcess id="esp" triggeredByEvent="true">
      <startEvent id="es" isInterrupting="false">` + defSignal1 + defSignal2 + `</startEvent>
      <endEvent id="ee"/>
      <sequenceFlow id="i2" sourceRef="es" targetRef="ee"/>
    </subProcess>
    <endEvent id="e"/>
    <sequenceFlow id="f1" sourceRef="s" targetRef="sub"/>
    <sequenceFlow id="f2" sourceRef="sub" targetRef="e"/>
  </process>
</definitions>`
	_, err := Parse(1, 1, strings.NewReader(model))
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("Parse err = %v, want a ValidationError", err)
	}
	for _, id := range []string{"se", "es"} {
		var found bool
		for _, p := range ve.Problems {
			found = found || (p.Rule == RuleEventMultipleDefinitions && p.Element == id && p.Severity == SeverityError)
		}
		if !found {
			t.Errorf("problems = %+v, want %s on %q", ve.Problems, RuleEventMultipleDefinitions, id)
		}
	}
}
