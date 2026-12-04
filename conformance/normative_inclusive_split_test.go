package conformance

import (
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// Inclusive-split oracles for registry row FLOW-05. They cover the sentences of OMG
// BPMN 2.0.2 Table 13.3 (p. 436) that follow the activation rule, read from
// formal/2013-12-09 on 2026-12-04:
//
//   - "For every condition which evaluates to true, a token MUST be passed on the
//     respective Sequence Flow."
//   - "If and only if none of the conditions evaluates to true, the token is passed on
//     the default Sequence Flow."
//   - "In case all conditions evaluate to false and a default flow has not been
//     specified, the Inclusive Gateway throws an exception."
//
// Two sentences from elsewhere decide cases the table leaves open. Table 10.124 (p. 292)
// says of the default flow that it "should not have a conditionExpression. Any such
// Expression SHALL be ignored." §8.4.13 (p. 96) says the default flow is taken "only if
// all the other outgoing Sequence Flows from the Activity or Gateway are not valid (i.e.,
// their condition Expressions are false)", so a flow without a condition, which is
// always valid, keeps the default from being taken.

// con2SplitModel builds start → inclusive split → script tasks a, b and d, each to its
// own end event. flows are the split's outgoing flows; defaultFlow, if not empty, is the
// split's default.
func con2SplitModel(defaultFlow, flows string) []byte {
	S, F := con2Script, con2Flow
	def := ""
	if defaultFlow != "" {
		def = ` default="` + defaultFlow + `"`
	}
	return con2Defs("", `<startEvent id="s"/><inclusiveGateway id="split"`+def+`/>`+S("a")+S("b")+S("d")+
		`<endEvent id="endA"/><endEvent id="endB"/><endEvent id="endD"/>`+
		F("f0", "s", "split")+flows+F("fa", "a", "endA")+F("fb", "b", "endB")+F("fd", "d", "endD"))
}

func con2CondFlow(id, from, to, feel string) string {
	return `<sequenceFlow id="` + id + `" sourceRef="` + from + `" targetRef="` + to +
		`"><conditionExpression>` + feel + `</conditionExpression></sequenceFlow>`
}

func TestCON2InclusiveSplitFollowsTable13_3(t *testing.T) {
	C, F := con2CondFlow, con2Flow
	cases := []struct {
		name        string
		defaultFlow string
		flows       string
		want        map[string]int
	}{
		{
			// Every true condition gets a token; the default gets none.
			name:        "every true condition, not the default",
			defaultFlow: "toD",
			flows:       C("toA", "split", "a", "= true") + C("toB", "split", "b", "= true") + F("toD", "split", "d"),
			want:        map[string]int{"a": 1, "b": 1, "d": 0},
		},
		{
			// One true and one false condition: only the true one.
			name:        "only the true condition",
			defaultFlow: "toD",
			flows:       C("toA", "split", "a", "= true") + C("toB", "split", "b", "= false") + F("toD", "split", "d"),
			want:        map[string]int{"a": 1, "b": 0, "d": 0},
		},
		{
			// No condition is true: the default, and only the default.
			name:        "the default if and only if none is true",
			defaultFlow: "toD",
			flows:       C("toA", "split", "a", "= false") + C("toB", "split", "b", "= false") + F("toD", "split", "d"),
			want:        map[string]int{"a": 0, "b": 0, "d": 1},
		},
		{
			// Table 10.124: a condition on the default flow is ignored. It is false here,
			// and the default is taken all the same.
			name:        "a condition on the default is ignored when it is false",
			defaultFlow: "toD",
			flows:       C("toA", "split", "a", "= false") + C("toD", "split", "d", "= false"),
			want:        map[string]int{"a": 0, "d": 1},
		},
		{
			// The same condition, true: it does not make the default a taken flow while
			// another condition holds.
			name:        "a condition on the default is ignored when it is true",
			defaultFlow: "toD",
			flows:       C("toA", "split", "a", "= true") + C("toD", "split", "d", "= true"),
			want:        map[string]int{"a": 1, "d": 0},
		},
		{
			// §8.4.13: a flow without a condition is always valid, so the default is not
			// taken although no condition evaluates to true.
			name:        "a flow without a condition keeps the default out",
			defaultFlow: "toD",
			flows:       F("toA", "split", "a") + C("toB", "split", "b", "= false") + F("toD", "split", "d"),
			want:        map[string]int{"a": 1, "b": 0, "d": 0},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := con2Run(t, con2SplitModel(c.defaultFlow, c.flows))
			if got.State != model.PICompleted {
				t.Fatalf("state %v, want completed; path=%v", got.State, got.Path)
			}
			con2Expect(t, "FLOW-05 split", got, c.want)
		})
	}
}

// TestCON2InclusiveSplitWithoutARouteRaisesAnIncident: all conditions false and no
// default. The table says the gateway "throws an exception". Atlas raises an incident on
// the gateway and keeps its token there (ADR-0273); no flow is taken and the instance
// stays active. That is deviation DEV-02, recorded for the exclusive gateway and holding
// for the inclusive one in the same way.
func TestCON2InclusiveSplitWithoutARouteRaisesAnIncident(t *testing.T) {
	C := con2CondFlow
	xml := con2SplitModel("", C("toA", "split", "a", "= false")+C("toB", "split", "b", "= false")+C("toD", "split", "d", "= false"))
	got := con2Run(t, xml)
	if got.State != model.PIActive {
		t.Fatalf("state %v, want active (parked on the routing incident); path=%v", got.State, got.Path)
	}
	con2Expect(t, "FLOW-05 no route", got, map[string]int{"a": 0, "b": 0, "d": 0})
	con2Inspect(t, xml, nil, func(store *state.Store, cp *compiler.CompiledProcess) {
		var on []string
		if err := store.Incidents(func(_ uint64, incident *model.IncidentValue) error {
			on = append(on, cp.ElementBpmnId(incident.ElementId))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(on) != 1 || on[0] != "split" {
			t.Fatalf("incidents on %v, want exactly one on split", on)
		}
	})
}
