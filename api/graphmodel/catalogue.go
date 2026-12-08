// Package graphmodel is ADR-0420's catalogue: every node kind and edge kind the
// knowledge engine's graph knows, declared once, with its layer, tier, canonical
// identity, owning source, cardinality class and visibility rule.
//
// It is a catalogue, not a store. Nothing here holds a node. A request resolves
// the nodes it needs from their owners through a [Resolver], which package api
// implements per owning area, so every surface that names a process or a
// capability agrees on what that name is (ADR-0420 §1, §3; AKE1S F1).
//
// It imports nothing of package api, engine or state (ADR-0590, the per-area
// pattern of ADR-0147), so the knowledge packages can depend on it and be tested
// on their own.
package graphmodel

import "slices"

// Layer is ADR-0420 §2's layer, with the fourth layer its amendment adds. Layers are
// never merged: where two speak about the same relation, both stay.
type Layer string

const (
	// Modeled is authored by people in an owned record: capabilities, value streams,
	// stages, information-model classes.
	Modeled Layer = "modeled"
	// Derived is read off deployed artifacts and configuration: applications,
	// processes, definitions, workers, decisions.
	Derived Layer = "derived"
	// Observed is what ran. It reaches the graph as properties of T1 nodes, never as
	// nodes (ADR-0403 rule 2), so no kind below is in it.
	Observed Layer = "observed"
	// Asserted is held by the knowledge engine's native store (ADR-0584, ADR-0586).
	Asserted Layer = "asserted"
)

// Tier is ADR-0403's tier. Every node kind is T1 structure.
type Tier string

// T1 is ADR-0403's structure tier: what the estate is.
const T1 Tier = "T1"

// Cardinality is ADR-0420 §1's cardinality class. Only estate-sized kinds may be
// nodes; population-sized facts are properties (ADR-0403 rule 2).
type Cardinality string

const (
	// Estate grows with what people author and deploy.
	Estate Cardinality = "estate"
	// Population grows with traffic. No node kind has it.
	Population Cardinality = "population"
)

// Kind is one node kind of the catalogue (ADR-0420 §1).
type Kind struct {
	Name  string
	Layer Layer
	Tier  Tier
	// Identity is the canonical identity's grammar, as the semantic model §1 writes it.
	Identity    string
	Source      string // the owning store or function that resolves it
	Cardinality Cardinality
	Visibility  string // the existing rule of the owning area; never a new one (ADR-0587 §3)
	shape       shape
}

// EdgeMultiplicity is how many edges of a kind one subject may have (semantic model §3).
type EdgeMultiplicity string

const (
	// AtMostOne is 0..1 per subject.
	AtMostOne EdgeMultiplicity = "0..1"
	// Many is 0..n per subject.
	Many EdgeMultiplicity = "0..n"
)

// EdgeKind is one edge kind of the catalogue, with the kinds it may join.
type EdgeKind struct {
	Name        string
	Layer       Layer
	From, To    []string // the subject kinds and the object kinds it may join
	Cardinality EdgeMultiplicity
	Source      string // where an edge of this kind is read from
}

// Allows reports whether an edge of this kind may run from a node of kind from to a
// node of kind to. A write of any other pair is refused (semantic model §3, the
// charter's negative case "forbidden edge").
func (e EdgeKind) Allows(from, to string) bool {
	return slices.Contains(e.From, from) && slices.Contains(e.To, to)
}

// kinds is the declared node catalogue. Names reuse the vocabulary the landscape mesh
// and the capability register already use (ADR-0420 §1).
var kinds = []Kind{
	{"application", Derived, T1, "application:<appKey>", "application registry; the system application is application:system", Estate, "application sharing scope (ADR-0071, ADR-0278)", shapeOne},
	{"process", Derived, T1, "process:<appKey>/<processId>", "deployment registry; versions fold into one node", Estate, "definitionReadable (ADR-0447 §5)", shapeTwo},
	{"definition", Derived, T1, "definition:<appKey>/<processId>@<version>", "deployment registry", Estate, "definitionReadable (ADR-0447 §5)", shapeVersioned},
	{"worker", Derived, T1, "worker:<name>", "worker configuration", Estate, "the worker registry's rule", shapeOne},
	{"decision", Derived, T1, "decision:<decisionId>", "decision registry", Estate, "the decision registry's rule", shapeOne},
	{"capability", Modeled, T1, "capability:<key>", "capability register (ADR-0305)", Estate, "the register's rule: any signed-in identity (ADR-0308)", shapeOne},
	{"valuestream", Modeled, T1, "valuestream:<key>", "capability register (ADR-0305)", Estate, "the register's rule: any signed-in identity (ADR-0308)", shapeOne},
	{"stage", Modeled, T1, "stage:<valueStreamKey>/<stageKey>", "the value stream's stages", Estate, "as its value stream", shapeTwo},
	{"class", Modeled, T1, "class:<appKey>/<classId>", "information model of the application (ADR-0230)", Estate, "as its application", shapeTwo},
	{"policy", Asserted, T1, "policy:<uuid>", "native store; minted at first write", Estate, "its container's sharing scope (ADR-0587 §4)", shapeUUID},
	{"source", Asserted, T1, "source:<sourceType>/<sourceKey>", "native store; declared when a source is registered", Estate, "its container's sharing scope (ADR-0587 §4)", shapeTwo},
	{"assertion", Asserted, T1, "assertion:<uuid>", "native store; minted at write", Estate, "its container, subject and object all visible (ADR-0587 §4)", shapeUUID},
}

// edgeKinds is the declared edge catalogue: the edges the landscape and the register
// already hold, and the asserted edges of ADR-0420's amendment §2.
var edgeKinds = []EdgeKind{
	{"contains", Derived, []string{"application"}, []string{"process", "class"}, Many, "application registry, deployment registry, information model"},
	{"version-of", Derived, []string{"definition"}, []string{"process"}, AtMostOne, "deployment registry"},
	{"calls", Derived, []string{"process"}, []string{"process"}, Many, "compiled definitions (call activities)"},
	{"uses", Derived, []string{"process"}, []string{"worker", "decision"}, Many, "compiled definitions (job types, business rule tasks)"},
	{"realizes", Modeled, []string{"process", "worker"}, []string{"capability"}, Many, "capability realizations (record or bundle)"},
	{"requires", Modeled, []string{"capability"}, []string{"capability"}, Many, "capability requires"},
	{"has-stage", Modeled, []string{"valuestream"}, []string{"stage"}, Many, "value stream stages"},
	{"needs", Modeled, []string{"stage"}, []string{"capability"}, Many, "stage capabilities"},
	{"governs", Asserted, []string{"policy"}, []string{"capability", "process"}, Many, "native store"},
	{"derived-from", Asserted, []string{"policy", "assertion"}, []string{"source"}, AtMostOne, "native store"},
	{"about", Asserted, []string{"assertion"}, []string{"assertion", "policy", "capability", "process"}, AtMostOne, "native store"},
	{"supersedes", Asserted, []string{"assertion"}, []string{"assertion"}, Many, "native store"},
}

// Kinds returns the declared node kinds, in declaration order. The slice is a copy.
func Kinds() []Kind { return slices.Clone(kinds) }

// KindOf returns the declared kind called name.
func KindOf(name string) (Kind, bool) {
	for _, k := range kinds {
		if k.Name == name {
			return k, true
		}
	}
	return Kind{}, false
}

// EdgeKinds returns the declared edge kinds, in declaration order. The slice and its
// endpoint lists are copies.
func EdgeKinds() []EdgeKind {
	out := make([]EdgeKind, len(edgeKinds))
	for i, e := range edgeKinds {
		out[i] = e.clone()
	}
	return out
}

// EdgeKindOf returns the declared edge kind called name.
func EdgeKindOf(name string) (EdgeKind, bool) {
	for _, e := range edgeKinds {
		if e.Name == name {
			return e.clone(), true
		}
	}
	return EdgeKind{}, false
}

func (e EdgeKind) clone() EdgeKind {
	e.From = slices.Clone(e.From)
	e.To = slices.Clone(e.To)
	return e
}
