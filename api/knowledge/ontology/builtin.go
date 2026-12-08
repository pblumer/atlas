// Package ontology is the knowledge engine's vocabulary: which predicates a
// statement may use, between which kinds, with which literal types, qualifiers and
// cardinality, and who verifies statements of each namespace (ADR-0586 §3,
// ADR-0587 §4).
//
// The built-in vocabulary is compiled in and guarded by tests; its edge predicates
// are the asserted edge kinds of api/graphmodel's catalogue, so the two cannot
// drift. An installation extends it with verified [Extension]s, which may only add
// predicates and namespaces, never change a built-in. Every validated statement
// records the version it was written against, <builtin>.<installation>.
//
// It imports nothing of package api, engine or state (ADR-0590).
package ontology

import (
	"fmt"
	"maps"
	"slices"

	"github.com/pblumer/atlas/api/graphmodel"
)

// LiteralType is the type of a property's value or of a qualifier (semantic model §2).
type LiteralType string

const (
	String   LiteralType = "string"
	Number   LiteralType = "number"
	Boolean  LiteralType = "boolean"
	Date     LiteralType = "date"     // YYYY-MM-DD
	Duration LiteralType = "duration" // ISO 8601, e.g. P7Y
	URI      LiteralType = "uri"      // absolute
	DocRef   LiteralType = "docref"   // sha256:<hex>, a document in the docstore by digest
)

// Predicate declares one predicate: an edge between nodes, or a property with a
// literal value.
type Predicate struct {
	Name      string
	Namespace string // verification is assigned per namespace
	Edge      bool
	Subjects  []string // kinds the subject may be
	Objects   []string // kinds the object may be; edges only
	Literal   LiteralType
	// Cardinality is per subject: AtMostOne admits one live statement, so another
	// is written as a supersession.
	Cardinality graphmodel.EdgeMultiplicity
	Qualifiers  map[string]LiteralType
	// PersonalData marks statements enciphered under the subject's key (ADR-0314,
	// ADR-0587 §7).
	PersonalData bool
	// SelfVerify lets a person's own assertion start verified (semantic model §5).
	SelfVerify bool
	// System predicates are written by the store itself, never by a statement:
	// supersedes is the native store's supersession (ADR-0586 §4).
	System bool
}

func (p Predicate) clone() Predicate {
	p.Subjects = slices.Clone(p.Subjects)
	p.Objects = slices.Clone(p.Objects)
	p.Qualifiers = maps.Clone(p.Qualifiers)
	return p
}

// Namespace groups predicates for verification: a statement is verified by a member
// of one of its namespace's candidate groups (ADR-0045, ADR-0587 §4).
type Namespace struct {
	Name            string
	CandidateGroups []string
}

const (
	// BuiltinNamespace holds every built-in predicate.
	BuiltinNamespace = "atlas"
	// DefaultVerifiers is the candidate group that verifies built-in statements.
	DefaultVerifiers = "knowledge-verifiers"
	// builtinVersion is the first number of the version; it moves with Atlas
	// releases that change the built-in vocabulary.
	builtinVersion = 1
)

// ExtensionReviewers is who verifies an ontology extension: a second administrator
// (ADR-0587 §4).
func ExtensionReviewers() []string { return []string{"admin"} }

// Builtin returns the built-in vocabulary, version 1.0.
func Builtin() *Vocabulary {
	v := &Vocabulary{
		preds:      map[string]Predicate{},
		namespaces: map[string]Namespace{BuiltinNamespace: {BuiltinNamespace, []string{DefaultVerifiers}}},
		builtin:    map[string]bool{BuiltinNamespace: true},
	}
	// The asserted edge kinds of the catalogue, with their pairs and cardinality.
	qualifiers := map[string]map[string]LiteralType{
		"governs": {"scope": String, "article": String, "severity": String},
	}
	for _, e := range graphmodel.EdgeKinds() {
		if e.Layer != graphmodel.Asserted {
			continue
		}
		v.add(Predicate{
			Name: e.Name, Namespace: BuiltinNamespace, Edge: true,
			Subjects: e.From, Objects: e.To, Cardinality: e.Cardinality,
			Qualifiers: qualifiers[e.Name],
			System:     e.Name == "supersedes",
		})
	}
	// The properties the first slice's demonstration needs (ake10-first-slice.md §4).
	v.add(Predicate{Name: "label", Namespace: BuiltinNamespace, Subjects: []string{"policy", "source"}, Literal: String, Cardinality: graphmodel.AtMostOne})
	v.add(Predicate{Name: "document", Namespace: BuiltinNamespace, Subjects: []string{"policy"}, Literal: DocRef, Cardinality: graphmodel.AtMostOne})
	return v
}

// Vocabulary is one version of the ontology. It is immutable: [Vocabulary.Extend]
// returns a new one.
type Vocabulary struct {
	installation int
	order        []string
	preds        map[string]Predicate
	namespaces   map[string]Namespace
	builtin      map[string]bool // built-in namespaces
}

func (v *Vocabulary) add(p Predicate) {
	v.order = append(v.order, p.Name)
	v.preds[p.Name] = p
}

// Version returns <builtin>.<installation> (semantic model §3).
func (v *Vocabulary) Version() string { return fmt.Sprintf("%d.%d", builtinVersion, v.installation) }

// Predicate returns the declaration of name. The result is a copy.
func (v *Vocabulary) Predicate(name string) (Predicate, bool) {
	p, ok := v.preds[name]
	return p.clone(), ok
}

// Predicates returns every declaration in the order declared. The result is a copy.
func (v *Vocabulary) Predicates() []Predicate {
	out := make([]Predicate, len(v.order))
	for i, n := range v.order {
		out[i] = v.preds[n].clone()
	}
	return out
}

// CandidateGroups returns the groups that verify statements of predicate.
func (v *Vocabulary) CandidateGroups(predicate string) ([]string, error) {
	p, ok := v.preds[predicate]
	if !ok {
		return nil, fmt.Errorf("%w: predicate %q", ErrUndeclared, predicate)
	}
	return slices.Clone(v.namespaces[p.Namespace].CandidateGroups), nil
}
