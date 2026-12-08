package compiler

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"slices"
	"strings"
)

// This file holds the three stage-5 rules for model forms atlas would otherwise pass over
// without a word: an event with more than one event definition (or marked
// parallelMultiple="true"), an event that refers to an event definition with
// eventDefinitionRef, and a receive task marked instantiate="true" (ADR-0585, with its
// amendment of 2026-12-08).
//
// The typed decode cannot see either. It decodes each kind of definition into one field of
// the event's struct, so a second definition of another kind is simply never compiled, and
// a second one of the same kind is merged into the first, attribute by attribute; neither
// attribute has a field at all. So a token walk over the document reads what the model
// states, the compile records it beside the graph for stage 5, and the compiled process
// stays exactly what it has always been: a stored definition with one of these forms
// reloads and runs as before, with the problem reported (ADR-0177, ADR-0393).

// unreadForm is a form the model states and atlas does not run, recorded at compile time
// for stage 5 only. Kind is the element's local name.
type unreadForm struct {
	Node             int32
	Kind             string
	Definitions      int  // event-definition children of an event
	DefinitionRefs   int  // eventDefinitionRef children of an event
	ParallelMultiple bool // parallelMultiple="true" on an event
	Instantiate      bool // instantiate="true" on a receive task
}

// formShape is what the token walk found on one element, keyed by its id.
type formShape struct {
	Kind             string
	Definitions      int
	DefinitionRefs   int
	ParallelMultiple bool
	Instantiate      bool
}

// unread reports whether the shape is one of the refused forms.
func (s formShape) unread() bool {
	return s.Definitions > 1 || s.DefinitionRefs > 0 || s.ParallelMultiple || s.Instantiate
}

// eventElements are the BPMN events that may carry event definitions.
var eventElements = map[string]bool{
	"startEvent":             true,
	"intermediateCatchEvent": true,
	"intermediateThrowEvent": true,
	"boundaryEvent":          true,
	"endEvent":               true,
}

// isBPMNElement reports whether a name is in the BPMN model namespace, or in none, as
// minimal hand-written models are written. An element in a foreign namespace belongs to
// whatever extension declared it.
func isBPMNElement(n xml.Name) bool {
	return n.Space == nsBPMN || n.Space == ""
}

// elementUnreadForms walks the document and returns, by element id, every event that
// carries more than one event definition, an eventDefinitionRef or parallelMultiple="true",
// and every receive task that carries instantiate="true". A definition counts when it is a
// direct child of the event whose local name ends in "EventDefinition", in the BPMN
// namespace; an eventDefinitionRef, which names a definition declared elsewhere in the
// document, is counted apart, because atlas reads none at all. Best-effort like
// elementDocumentation: the strict decode has already refused malformed XML, so a token
// error ends the walk with what was found so far.
func elementUnreadForms(data []byte) map[string]formShape {
	found := map[string]formShape{}
	type open struct {
		id    string
		shape formShape
		event bool
	}
	var stack []open
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if len(stack) > 0 && stack[len(stack)-1].event && isBPMNElement(t.Name) {
				switch {
				case strings.HasSuffix(t.Name.Local, "EventDefinition"):
					stack[len(stack)-1].shape.Definitions++
				case t.Name.Local == "eventDefinitionRef":
					stack[len(stack)-1].shape.DefinitionRefs++
				}
			}
			o := open{id: attrValue(t, "id")}
			if isBPMNElement(t.Name) {
				switch {
				case eventElements[t.Name.Local]:
					o.event = true
					o.shape.Kind = t.Name.Local
					o.shape.ParallelMultiple = strings.EqualFold(strings.TrimSpace(attrValue(t, "parallelMultiple")), "true")
				case t.Name.Local == "receiveTask":
					o.shape.Kind = t.Name.Local
					o.shape.Instantiate = strings.EqualFold(strings.TrimSpace(attrValue(t, "instantiate")), "true")
				}
			}
			stack = append(stack, o)
		case xml.EndElement:
			if len(stack) == 0 {
				continue
			}
			o := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if o.id != "" && o.shape.unread() {
				if _, seen := found[o.id]; !seen {
					found[o.id] = o.shape
				}
			}
		}
	}
	return found
}

// recordUnreadForms records, for the elements of this process, the forms the walk found.
// ids maps the BPMN ids of this process's registered nodes to their indices; an id from
// another process of the same document is not in it. The records are sorted by node so
// stage 5 reports them in a stable order.
func (b *Builder) recordUnreadForms(forms map[string]formShape, ids map[string]int32) {
	for id, s := range forms {
		n, ok := ids[id]
		if !ok {
			continue
		}
		b.unreadForms = append(b.unreadForms, unreadForm{
			Node: n, Kind: s.Kind, Definitions: s.Definitions, DefinitionRefs: s.DefinitionRefs,
			ParallelMultiple: s.ParallelMultiple, Instantiate: s.Instantiate,
		})
	}
	slices.SortFunc(b.unreadForms, func(a, c unreadForm) int { return int(a.Node) - int(c.Node) })
}

// checkUnreadForms refuses the forms recorded by recordUnreadForms
// (RuleEventMultipleDefinitions, RuleEventDefinitionRef, RuleReceiveTaskInstantiate). The
// compile kept one inline definition of such an event, ignored its references, and
// compiled such a receive task as an ordinary one, as it always has; this check is what
// tells the author at deploy, while a reload brings the definition back unchanged. An
// event that both refers to a definition and carries several is reported once per rule.
func checkUnreadForms(cp *CompiledProcess) []Problem {
	var ps []Problem
	for _, f := range cp.unreadForms {
		what := describeNode(cp, f.Node)
		if f.DefinitionRefs > 0 {
			ps = append(ps, problem(cp, f.Node, SeverityError, RuleEventDefinitionRef,
				fmt.Sprintf(`%s refers to an event definition with eventDefinitionRef; atlas reads only event definitions written inside the event and ignores the reference, so the event would run without the trigger or result it names. Write the definition inside the event instead`,
					what)))
		}
		switch {
		case f.Instantiate:
			ps = append(ps, problem(cp, f.Node, SeverityError, RuleReceiveTaskInstantiate,
				fmt.Sprintf(`%s is marked instantiate="true"; BPMN then lets the arriving message create the process instance, and atlas runs a receive task only in an instance that has reached it, so a matching message would create nothing. Remove the attribute and start the process with a message start event in front of the task's work`,
					what)))
		case f.ParallelMultiple:
			ps = append(ps, problem(cp, f.Node, SeverityError, RuleEventMultipleDefinitions,
				fmt.Sprintf(`%s is marked parallelMultiple="true"; BPMN then waits for every one of its triggers, and atlas does not run that form. Remove the attribute, give the event one event definition, and model the wait for all triggers with a parallel gateway and one catch event per branch`,
					what)))
		case f.Definitions <= 1:
			// Nothing else to report: the reference alone was the finding.
		case f.Kind == "intermediateThrowEvent" || f.Kind == "endEvent":
			ps = append(ps, problem(cp, f.Node, SeverityError, RuleEventMultipleDefinitions,
				fmt.Sprintf(`%s carries %d event definitions; BPMN reads that as a Multiple event, which produces every one of its results, and atlas would produce only one of them. Model one throw event per result, one after the other`,
					what, f.Definitions)))
		default:
			ps = append(ps, problem(cp, f.Node, SeverityError, RuleEventMultipleDefinitions,
				fmt.Sprintf(`%s carries %d event definitions; BPMN reads that as a Multiple event, which any one of them triggers, and atlas would wait for only one of them. Model one event per trigger: several start events at the start, one boundary event per trigger on an activity, or an event-based gateway with one catch event per trigger inside the flow`,
					what, f.Definitions)))
		}
	}
	return ps
}
