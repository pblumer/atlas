package conformance

import (
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/model"
)

// CON2 negative fixtures for the forms ADR-0585 refuses at deploy: an event with more
// than one event definition or marked parallelMultiple="true" (EVT-07, EVT-13, EVT-20,
// EVT-30, EVT-41), a receive task marked instantiate="true" (ACT-22), and an event that
// refers to a definition with eventDefinitionRef (the amendment of 2026-12-08). Before
// the rules each deployed without a word and ran differently from what it states. The
// rows stay unsupported: a refusal is evidence of a truthful diagnostic, never of support.

// con2UnreadDecls declares what the fixtures refer to: two signals, a message and a
// root-level timer definition an eventDefinitionRef can name.
const con2UnreadDecls = `<message id="M" name="m"/><signal id="S1" name="one"/><signal id="S2" name="two"/>` +
	`<timerEventDefinition id="T0"><timeDuration>PT1M</timeDuration></timerEventDefinition>`

const (
	con2Sig1  = `<signalEventDefinition signalRef="S1"/>`
	con2Sig2  = `<signalEventDefinition signalRef="S2"/>`
	con2Timer = `<timerEventDefinition><timeDuration>PT1M</timeDuration></timerEventDefinition>`
	con2Ref   = `<eventDefinitionRef>T0</eventDefinitionRef>`
)

// con2UnreadStart is s → e with the start event carrying attrs and body.
func con2UnreadStart(attrs, body string) []byte {
	return con2Defs(con2UnreadDecls, `<startEvent id="s"`+attrs+`>`+body+`</startEvent><endEvent id="e"/>`+
		con2Flow("f1", "s", "e"))
}

// con2UnreadCatch is s → c → e with the intermediate catch event carrying attrs and body.
func con2UnreadCatch(attrs, body string) []byte {
	return con2Defs(con2UnreadDecls, `<startEvent id="s"/><intermediateCatchEvent id="c"`+attrs+`>`+body+
		`</intermediateCatchEvent><endEvent id="e"/>`+con2Flow("f1", "s", "c")+con2Flow("f2", "c", "e"))
}

// con2UnreadThrow is s → th → e with the intermediate throw event carrying body.
func con2UnreadThrow(body string) []byte {
	return con2Defs(con2UnreadDecls, `<startEvent id="s"/><intermediateThrowEvent id="th">`+body+
		`</intermediateThrowEvent><endEvent id="e"/>`+con2Flow("f1", "s", "th")+con2Flow("f2", "th", "e"))
}

// con2UnreadEnd is s → e with the end event carrying body.
func con2UnreadEnd(body string) []byte {
	return con2Defs(con2UnreadDecls, `<startEvent id="s"/><endEvent id="e">`+body+`</endEvent>`+
		con2Flow("f1", "s", "e"))
}

// con2UnreadBoundary is s → t → e with a boundary event on t carrying body.
func con2UnreadBoundary(body string) []byte {
	return con2Defs(con2UnreadDecls, `<startEvent id="s"/>`+con2Wait("t")+`<boundaryEvent id="b" attachedToRef="t">`+
		body+`</boundaryEvent><endEvent id="e"/><endEvent id="e2"/>`+
		con2Flow("f1", "s", "t")+con2Flow("f2", "t", "e")+con2Flow("f3", "b", "e2"))
}

// con2UnreadReceive is s → r → e with a receive task marked instantiate="true".
func con2UnreadReceive() []byte {
	return con2Defs(con2UnreadDecls, `<startEvent id="s"/><receiveTask id="r" messageRef="M" instantiate="true"/>`+
		`<endEvent id="e"/>`+con2Flow("f1", "s", "r")+con2Flow("f2", "r", "e"))
}

// con2UnreadFormCases are the located-diagnostic cases TestCON2InvalidModelsHaveLocatedDiagnostics
// runs on the deploy and the Modeler path: one per event position and form.
func con2UnreadFormCases() []struct {
	name, rule, element string
	xml                 []byte
} {
	multi, ref := compiler.RuleEventMultipleDefinitions, compiler.RuleEventDefinitionRef
	return []struct {
		name, rule, element string
		xml                 []byte
	}{
		{"start-event-two-definitions", multi, "s", con2UnreadStart("", `<messageEventDefinition messageRef="M"/>`+con2Sig1)},
		{"start-event-parallel-multiple", multi, "s", con2UnreadStart(` parallelMultiple="true"`, con2Sig1)},
		{"catch-event-two-definitions-of-one-kind", multi, "c", con2UnreadCatch("", con2Sig1+con2Sig2)},
		{"catch-event-parallel-multiple", multi, "c", con2UnreadCatch(` parallelMultiple="true"`, con2Timer+con2Sig1)},
		{"boundary-event-two-definitions", multi, "b", con2UnreadBoundary(con2Timer + con2Sig1)},
		{"throw-event-two-definitions", multi, "th", con2UnreadThrow(con2Sig1 + con2Sig2)},
		{"end-event-two-definitions", multi, "e", con2UnreadEnd(con2Sig1 + con2Sig2)},
		{"receive-task-instantiate", compiler.RuleReceiveTaskInstantiate, "r", con2UnreadReceive()},
		{"start-event-definition-ref", ref, "s", con2UnreadStart("", con2Ref)},
		// A catch or boundary event with a reference and no definition of its own was
		// refused before ADR-0585 (it has no trigger atlas runs); beside a definition the
		// reference is passed over, and that is the form the rule refuses.
		{"catch-event-definition-ref-beside-a-definition", ref, "c", con2UnreadCatch("", con2Timer+con2Ref)},
		{"throw-event-definition-ref", ref, "th", con2UnreadThrow(con2Ref)},
		{"end-event-definition-ref", ref, "e", con2UnreadEnd(con2Ref)},
	}
}

// TestCON2UnreadFormsReloadUnchanged draws the ADR-0177 line for ADR-0585: a stored
// definition with one of the forms reloads, reports the rule beside the process, and runs
// exactly as it always has, including the deviation that made the form worth refusing.
func TestCON2UnreadFormsReloadUnchanged(t *testing.T) {
	cases := []struct {
		name, rule, element string
		xml                 []byte
		state               model.ProcessInstanceState
		visits              map[string]int
	}{
		// A start event that states a timer by reference runs as a none start: the
		// instance starts at once and completes.
		{"start-event-definition-ref", compiler.RuleEventDefinitionRef, "s", con2UnreadStart("", con2Ref),
			model.PICompleted, map[string]int{"s": 1, "e": 1}},
		// An end event with two signal results completes the instance as one end event.
		{"end-event-two-definitions", compiler.RuleEventMultipleDefinitions, "e", con2UnreadEnd(con2Sig1 + con2Sig2),
			model.PICompleted, map[string]int{"s": 1, "e": 1}},
		// A receive task marked instantiate="true" is an ordinary receive task: the
		// instance waits at it for its message.
		{"receive-task-instantiate", compiler.RuleReceiveTaskInstantiate, "r", con2UnreadReceive(),
			model.PIActive, map[string]int{"r": 1, "e": 0}},
		// A catch event marked parallelMultiple="true" waits like the catch event it
		// compiles to; nothing has fired, so the instance waits there.
		{"catch-event-parallel-multiple", compiler.RuleEventMultipleDefinitions, "c",
			con2UnreadCatch(` parallelMultiple="true"`, con2Sig1+con2Sig2),
			model.PIActive, map[string]int{"c": 1, "e": 0}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, problems := con2RunReloaded(t, tc.xml)
			if !con2HasProblem(problems, tc.rule, tc.element, compiler.SeverityError) {
				t.Fatalf("reload problems %+v lack %s on %q", problems, tc.rule, tc.element)
			}
			if got.State != tc.state {
				t.Fatalf("state %v, want %v; path=%v", got.State, tc.state, got.Path)
			}
			con2Expect(t, "ADR-0585 reload", got, tc.visits)
		})
	}
}
