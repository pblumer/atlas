// Package ake1s is the AKE1S design spike (issue #1823): a read-only, federated
// prototype of ADR-0420's graph model — a declared catalogue of kinds, resolution
// from the surfaces that own the facts, and a structured traversal that is estimated
// before it runs and stops at nodes the caller may not see.
//
// It is throwaway research code under AGENTS.md's design-spike exception. Nothing in
// the server imports it; the findings live in
// docs/architecture/knowledge-engine/ake1s-spike.md.
package ake1s

// Layer is ADR-0420 §2's layer. Asserted is the fourth layer the owner decided on
// 2026-12-08 (native assertions); the spike declares it so the catalogue can say
// which kinds federation cannot resolve from any existing owner.
type Layer string

const (
	Modeled  Layer = "modeled"
	Derived  Layer = "derived"
	Observed Layer = "observed"
	Asserted Layer = "asserted"
)

// Cardinality is ADR-0420 §1's cardinality class.
type Cardinality string

const (
	Estate     Cardinality = "estate"
	Population Cardinality = "population"
)

// Kind is one catalogue entry (ADR-0420 §1).
type Kind struct {
	Name        string
	Layer       Layer
	Tier        string // ADR-0403
	Identity    string // how one instance is named estate-wide
	Source      string // the owning store or function
	Cardinality Cardinality
	Visibility  string // the existing rule of the owning area
	// Federated is false for kinds no existing surface owns: they exist only as
	// native assertions, which is what the spike is measuring.
	Federated bool
}

// EdgeKind is one declared edge kind with its provenance word (ADR-0420 §2).
type EdgeKind struct {
	Name       string
	From, To   []string
	Provenance string // declared, derived, taken, authored, asserted
	Source     string
}

// Catalogue is the declared model. Kind names reuse the mesh's vocabulary.
var Catalogue = []Kind{
	{"application", Derived, "T1", "application key (portable); mesh uses the hex id", "application registry", Estate, "application scope (ADR-0071)", true},
	{"process", Derived, "T1", "(applicationKey, processId); mesh uses deployment key", "deployment registry via mesh", Estate, "definitionReadable (stub)", true},
	{"worker", Derived, "T1", "worker name", "worker configuration via mesh", Estate, "worker CanView", true},
	{"decision", Derived, "T1", "decision id", "decision registry via mesh", Estate, "decision CanView", true},
	{"capability", Modeled, "T1", "capability key", "capability.Store + bundled realizations", Estate, "RoleModeler, no per-record filter", true},
	{"valuestream", Modeled, "T1", "value stream key", "capability value streams", Estate, "RoleModeler, no per-record filter", true},
	{"stage", Modeled, "T1", "(valueStreamKey, stageKey)", "value stream stages", Estate, "as its value stream", true},
	{"restricted", Derived, "T1", "opaque ordinal, one response only", "mesh placeholder", Estate, "the hidden node's own rule", true},
	// Kinds of the target demonstration that no surface owns today.
	{"policy", Asserted, "-", "none exists", "none", Estate, "none", false},
	{"source", Asserted, "-", "none exists (source identity, cursor, freshness)", "none", Estate, "none", false},
	{"assertion", Asserted, "-", "none exists (statement with provenance and verification)", "none", Population, "none", false},
}

// Edges is the declared edge catalogue.
var Edges = []EdgeKind{
	{"contains", []string{"application"}, []string{"process"}, "derived", "mesh"},
	{"calls", []string{"process"}, []string{"process"}, "declared", "mesh"},
	{"uses", []string{"process"}, []string{"worker", "decision"}, "declared", "mesh"},
	{"realizes", []string{"process", "worker"}, []string{"capability"}, "authored", "capability realizations (record or bundle)"},
	{"requires", []string{"capability"}, []string{"capability"}, "authored", "capability requires"},
	{"has-stage", []string{"valuestream"}, []string{"stage"}, "authored", "value stream stages"},
	{"needs", []string{"stage"}, []string{"capability"}, "authored", "stage capabilities"},
	// Target-demonstration edges with no owner today.
	{"governs", []string{"policy"}, []string{"capability", "process"}, "asserted", "none"},
	{"derived-from", []string{"policy", "assertion"}, []string{"source"}, "asserted", "none"},
	{"about", []string{"assertion"}, []string{"capability", "process", "policy"}, "asserted", "none"},
}

func kindByName(name string) (Kind, bool) {
	for _, k := range Catalogue {
		if k.Name == name {
			return k, true
		}
	}
	return Kind{}, false
}

func edgeByName(name string) (EdgeKind, bool) {
	for _, e := range Edges {
		if e.Name == name {
			return e, true
		}
	}
	return EdgeKind{}, false
}
