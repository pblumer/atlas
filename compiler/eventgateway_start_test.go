package compiler

import (
	"errors"
	"strings"
	"testing"
)

// startGatewayBPMN is a process started through an event-based gateway (BPMN 2.0.2
// clause 10.6.6, Figure 10.98): the gateway has no incoming flow and is marked
// instantiate="true"; the three catch events behind it are the events that may start
// the process (ADR-draft-instantiating-event-gateway).
const startGatewayBPMN = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
                  xmlns:zeebe="http://camunda.org/schema/zeebe/1.0" id="defs">
  <bpmn:message id="Msg_mail" name="mail"/>
  <bpmn:signal id="Sig_alarm" name="alarm"/>
  <bpmn:process id="intake" isExecutable="true">
    <bpmn:eventBasedGateway id="gw" instantiate="true"/>
    <bpmn:intermediateCatchEvent id="byMail">
      <bpmn:messageEventDefinition messageRef="Msg_mail"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:intermediateCatchEvent id="byAlarm">
      <bpmn:signalEventDefinition signalRef="Sig_alarm"/>
    </bpmn:intermediateCatchEvent>
    <bpmn:intermediateCatchEvent id="byClock">
      <bpmn:timerEventDefinition><bpmn:timeDuration>PT1H</bpmn:timeDuration></bpmn:timerEventDefinition>
    </bpmn:intermediateCatchEvent>
    <bpmn:userTask id="handle"/>
    <bpmn:endEvent id="done"/>
    <bpmn:sequenceFlow id="g1" sourceRef="gw" targetRef="byMail"/>
    <bpmn:sequenceFlow id="g2" sourceRef="gw" targetRef="byAlarm"/>
    <bpmn:sequenceFlow id="g3" sourceRef="gw" targetRef="byClock"/>
    <bpmn:sequenceFlow id="f1" sourceRef="byMail" targetRef="handle"/>
    <bpmn:sequenceFlow id="f2" sourceRef="byAlarm" targetRef="handle"/>
    <bpmn:sequenceFlow id="f3" sourceRef="byClock" targetRef="handle"/>
    <bpmn:sequenceFlow id="f4" sourceRef="handle" targetRef="done"/>
    <!--EXTRA-->
  </bpmn:process>
</bpmn:definitions>`

func startGatewayWith(old, repl string) string {
	if !strings.Contains(startGatewayBPMN, old) {
		panic("startGatewayBPMN has no " + old)
	}
	return strings.Replace(startGatewayBPMN, old, repl, 1)
}

func startGatewayProblems(t *testing.T, xml string) []Problem {
	t.Helper()
	_, err := Parse(1, 1, strings.NewReader(xml))
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("Parse err = %v, want a ValidationError", err)
	}
	return ve.Problems
}

func wantStartGatewayProblem(t *testing.T, ps []Problem, rule, element, says string) {
	t.Helper()
	for _, p := range ps {
		if p.Rule == rule && p.Element == element && p.Severity == SeverityError {
			if !strings.Contains(p.Message, says) {
				t.Errorf("message = %q, want it to say %q", p.Message, says)
			}
			return
		}
	}
	t.Fatalf("problems = %+v, want %s on %q", ps, rule, element)
}

// TestStartGatewayMakesItsEventsStartEvents: the catch events behind an instantiating
// event-based gateway are the process's start events of their kind, so every index a
// deploy builds from start events holds them, and the model validates without a
// finding — the gateway without an incoming flow included.
func TestStartGatewayMakesItsEventsStartEvents(t *testing.T) {
	cp, err := Parse(1, 1, strings.NewReader(startGatewayBPMN))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for id, want := range map[string]BpmnType{
		"gw":      TypeEventBasedGateway,
		"byMail":  TypeMessageStartEvent,
		"byAlarm": TypeSignalStartEvent,
		"byClock": TypeTimerStartEvent,
	} {
		if got := nodeByBpmnId(t, cp, id).Type; got != want {
			t.Errorf("%s compiled to %v, want %v", id, got, want)
		}
	}
	var gw int32 = -1
	for i := int32(0); cp.ElementBpmnId(i) != ""; i++ {
		if cp.ElementBpmnId(i) == "gw" {
			gw = i
		} else if cp.StartGateway(i) {
			t.Errorf("%s is reported as a start gateway", cp.ElementBpmnId(i))
		}
	}
	if !cp.StartGateway(gw) {
		t.Error("gw is not reported as a start gateway")
	}
	starts := map[string]bool{}
	for _, id := range cp.StartEvents() {
		starts[cp.ElementBpmnId(id)] = true
	}
	if len(starts) != 3 || !starts["byMail"] || !starts["byAlarm"] || !starts["byClock"] {
		t.Errorf("start events = %v, want the three events behind the gateway", starts)
	}
	if ms := cp.MessageStartEvents(); len(ms) != 1 || ms[0].MessageName != "mail" || cp.ElementBpmnId(ms[0].ElementId) != "byMail" {
		t.Errorf("message starts = %+v, want mail at byMail", ms)
	}
	if ss := cp.SignalStartEvents(); len(ss) != 1 || ss[0].SignalName != "alarm" || cp.ElementBpmnId(ss[0].ElementId) != "byAlarm" {
		t.Errorf("signal starts = %+v, want alarm at byAlarm", ss)
	}
	if ts := cp.TimerStartEvents(); len(ts) != 1 || cp.ElementBpmnId(ts[0].ElementId) != "byClock" {
		t.Errorf("timer starts = %+v, want the timer at byClock", ts)
	}
	// Several triggers and no none start: a create nobody triggered has no answer to
	// where the instance begins, exactly as with three typed start events (ADR-0426).
	if !cp.UntriggeredStartAmbiguous() {
		t.Error("an untriggered create is not reported as ambiguous")
	}
	ps, err := ValidateModel(strings.NewReader(startGatewayBPMN))
	if err != nil {
		t.Fatalf("ValidateModel: %v", err)
	}
	if len(ps) != 0 {
		t.Errorf("problems = %+v, want none", ps)
	}
}

// TestStartGatewayBesideANoneStart: BPMN lets ordinary start events and an event-based
// gateway be used together (clause 10.6.6). The none start is where a create by hand
// begins; the gateway's events stay triggers.
func TestStartGatewayBesideANoneStart(t *testing.T) {
	xml := startGatewayWith("<!--EXTRA-->", `<bpmn:startEvent id="byHand"/><bpmn:sequenceFlow id="f0" sourceRef="byHand" targetRef="handle"/>`)
	cp, err := Parse(1, 1, strings.NewReader(xml))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(cp.StartEvents()) != 4 {
		t.Errorf("start events = %d, want 4", len(cp.StartEvents()))
	}
	if cp.UntriggeredStartAmbiguous() {
		t.Error("an untriggered create is ambiguous although the process has a none start")
	}
}

// TestStartGatewayWrittenOutLoud: eventGatewayType="Exclusive" is the default a tool may
// write, and the attribute value is read without regard to case, as before.
func TestStartGatewayWrittenOutLoud(t *testing.T) {
	for _, attrs := range []string{`instantiate="true" eventGatewayType="Exclusive"`, `instantiate="TRUE"`} {
		xml := startGatewayWith(`instantiate="true"`, attrs)
		cp, err := Parse(1, 1, strings.NewReader(xml))
		if err != nil {
			t.Fatalf("%s: Parse: %v", attrs, err)
		}
		if nodeByBpmnId(t, cp, "byMail").Type != TypeMessageStartEvent {
			t.Errorf("%s: byMail is not a message start", attrs)
		}
	}
}

// TestStartGatewayTimerMayRecur: a timer behind the gateway follows the rules of a timer
// start event, so a cycle is accepted — a start may recur, where a catch inside an
// instance fires once and refuses one.
func TestStartGatewayTimerMayRecur(t *testing.T) {
	cycle := startGatewayWith(`<bpmn:timeDuration>PT1H</bpmn:timeDuration>`, `<bpmn:timeCycle>R/PT1H</bpmn:timeCycle>`)
	cp, err := Parse(1, 1, strings.NewReader(cycle))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if ts := cp.TimerStartEvents(); len(ts) != 1 || !ts[0].Schedule.Repeats() {
		t.Errorf("timer starts = %+v, want one repeating schedule", ts)
	}
	// The same event behind a gateway inside the flow is a catch, and a catch refuses it.
	inFlow := strings.Replace(cycle, ` instantiate="true"`, ``, 1)
	inFlow = strings.Replace(inFlow, "<!--EXTRA-->", `<bpmn:startEvent id="s"/><bpmn:sequenceFlow id="f0" sourceRef="s" targetRef="gw"/>`, 1)
	if _, err := Parse(1, 1, strings.NewReader(inFlow)); err == nil || !strings.Contains(err.Error(), "timeCycle is not supported") {
		t.Errorf("Parse err = %v, want the catch event's timeCycle refusal", err)
	}
}

// TestStartGatewayRefusals covers what a gateway marked instantiate="true" may not be
// or lead to. Each refusal is anchored to the element the author has to change.
func TestStartGatewayRefusals(t *testing.T) {
	t.Run("parallel", func(t *testing.T) {
		ps := startGatewayProblems(t, startGatewayWith(`instantiate="true"`, `instantiate="true" eventGatewayType="Parallel"`))
		wantStartGatewayProblem(t, ps, RuleEventGatewayKind, "gw", "Parallel")
	})
	t.Run("a target that is not a catch event", func(t *testing.T) {
		ps := startGatewayProblems(t, startGatewayWith(`sourceRef="gw" targetRef="byClock"`, `sourceRef="gw" targetRef="handle"`))
		wantStartGatewayProblem(t, ps, RuleEventGatewayTarget, "gw", "starts the process")
	})
	t.Run("a conditional catch event as target", func(t *testing.T) {
		ps := startGatewayProblems(t, startGatewayWith(
			`<bpmn:timerEventDefinition><bpmn:timeDuration>PT1H</bpmn:timeDuration></bpmn:timerEventDefinition>`,
			`<bpmn:conditionalEventDefinition><bpmn:condition>= ready</bpmn:condition></bpmn:conditionalEventDefinition>`))
		wantStartGatewayProblem(t, ps, RuleEventGatewayTarget, "gw", "starts the process")
	})
	t.Run("a second flow into a target", func(t *testing.T) {
		ps := startGatewayProblems(t, startGatewayWith("<!--EXTRA-->", `<bpmn:sequenceFlow id="back" sourceRef="handle" targetRef="byMail"/>`))
		wantStartGatewayProblem(t, ps, RuleStartIncomingFlow, "byMail", "event-based gateway")
	})
	t.Run("two such gateways", func(t *testing.T) {
		ps := startGatewayProblems(t, startGatewayWith("<!--EXTRA-->", `<bpmn:eventBasedGateway id="gw2" instantiate="true"/>
    <bpmn:intermediateCatchEvent id="byFax"><bpmn:messageEventDefinition messageRef="Msg_mail"/></bpmn:intermediateCatchEvent>
    <bpmn:sequenceFlow id="g4" sourceRef="gw2" targetRef="byFax"/>
    <bpmn:sequenceFlow id="f5" sourceRef="byFax" targetRef="handle"/>`))
		wantStartGatewayProblem(t, ps, RuleEventGatewayKind, "gw", "several")
		wantStartGatewayProblem(t, ps, RuleEventGatewayKind, "gw2", "several")
	})
	t.Run("inside a sub-process", func(t *testing.T) {
		const nested = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" id="defs">
  <bpmn:message id="Msg_mail" name="mail"/>
  <bpmn:process id="intake" isExecutable="true">
    <bpmn:startEvent id="start"/>
    <bpmn:subProcess id="sub">
      <bpmn:eventBasedGateway id="gw" instantiate="true"/>
      <bpmn:intermediateCatchEvent id="byMail"><bpmn:messageEventDefinition messageRef="Msg_mail"/></bpmn:intermediateCatchEvent>
      <bpmn:endEvent id="subDone"/>
      <bpmn:sequenceFlow id="g1" sourceRef="gw" targetRef="byMail"/>
      <bpmn:sequenceFlow id="g2" sourceRef="byMail" targetRef="subDone"/>
    </bpmn:subProcess>
    <bpmn:endEvent id="done"/>
    <bpmn:sequenceFlow id="f1" sourceRef="start" targetRef="sub"/>
    <bpmn:sequenceFlow id="f2" sourceRef="sub" targetRef="done"/>
  </bpmn:process>
</bpmn:definitions>`
		ps := startGatewayProblems(t, nested)
		wantStartGatewayProblem(t, ps, RuleEventGatewayKind, "gw", "sub-process")
	})
	t.Run("a timer that reads a variable", func(t *testing.T) {
		xml := startGatewayWith(`<bpmn:timeDuration>PT1H</bpmn:timeDuration>`, `<bpmn:timeDuration>= wait</bpmn:timeDuration>`)
		_, err := Parse(1, 1, strings.NewReader(xml))
		if err == nil || !strings.Contains(err.Error(), "must be constant") {
			t.Fatalf("Parse err = %v, want the constant-schedule refusal", err)
		}
	})
}

// TestStartGatewayWithoutTheMarkIsStillRefused: a gateway without an incoming flow that
// is not marked instantiate="true" starts nothing and cannot be reached; it keeps the
// finding it has always had.
func TestStartGatewayWithoutTheMarkIsStillRefused(t *testing.T) {
	ps := startGatewayProblems(t, startGatewayWith(` instantiate="true"`, ``))
	wantStartGatewayProblem(t, ps, RuleGatewayNoIncoming, "gw", "no incoming")
}

// TestReloadKeepsAStartGatewayThatIsRefused: a stored definition whose marked gateway
// is not the form that starts the process comes back as the in-instance choice it
// compiled to before, with the finding beside it (ADR-0177, ADR-0393).
func TestReloadKeepsAStartGatewayThatIsRefused(t *testing.T) {
	xml := startGatewayWith(`instantiate="true"`, `instantiate="true" eventGatewayType="Parallel"`)
	cp, problems, err := ReloadNamed(1, 1, strings.NewReader(xml), "intake")
	if err != nil || cp == nil {
		t.Fatalf("ReloadNamed: cp=%v err=%v", cp, err)
	}
	if got := nodeByBpmnId(t, cp, "byMail").Type; got != TypeMessageCatchEvent {
		t.Errorf("byMail reloaded as %v, want the catch event it has always compiled to", got)
	}
	var found bool
	for _, p := range problems {
		found = found || p.Rule == RuleEventGatewayKind
	}
	if !found {
		t.Errorf("problems = %+v, want %s reported", problems, RuleEventGatewayKind)
	}
}
