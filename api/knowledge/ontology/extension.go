package ontology

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/pblumer/atlas/api/graphmodel"
)

// Errors of [Extension.Verify] and [Vocabulary.Extend].
var (
	// ErrSelfVerification: the verifier is missing, unknown, or the proposer.
	ErrSelfVerification = errors.New("ontology: an extension is verified by a second person")
	// ErrUnverified: the extension has not been verified.
	ErrUnverified = errors.New("ontology: extension is not verified")
	// ErrShadows: the extension redeclares a name that exists.
	ErrShadows = errors.New("ontology: extension redeclares an existing name")
	// ErrInvalidDeclaration: the extension declares something the ontology cannot hold.
	ErrInvalidDeclaration = errors.New("ontology: invalid declaration")
)

// Extension is one installation's addition to the vocabulary. It is a versioned
// record: each applied extension moves the installation number by one. It is
// proposed by one administrator and used only once a second has verified it
// (ADR-0587 §4). It may only add namespaces and predicates; new node kinds need the
// compiled catalogue (graphmodel) and so a release.
type Extension struct {
	ProposedBy string
	VerifiedBy string
	Namespaces []Namespace
	Predicates []Predicate
}

// Verify records by as the extension's verifier. by must be a person other than its
// proposer.
func (e *Extension) Verify(by string) error {
	if by == "" || e.ProposedBy == "" || by == e.ProposedBy {
		return ErrSelfVerification
	}
	e.VerifiedBy = by
	return nil
}

// Extend returns the vocabulary with ext applied, one installation version later.
// It refuses an unverified extension, one that redeclares anything that exists, and
// one that declares what the ontology cannot hold. v is unchanged.
func (v *Vocabulary) Extend(ext Extension) (*Vocabulary, error) {
	if ext.VerifiedBy == "" {
		return nil, ErrUnverified
	}
	if len(ext.Namespaces) == 0 && len(ext.Predicates) == 0 {
		return nil, fmt.Errorf("%w: the extension declares nothing", ErrInvalidDeclaration)
	}
	next := &Vocabulary{
		installation: v.installation + 1,
		order:        append([]string(nil), v.order...),
		preds:        maps.Clone(v.preds),
		namespaces:   maps.Clone(v.namespaces),
		builtin:      v.builtin,
	}
	for _, ns := range ext.Namespaces {
		if _, taken := next.namespaces[ns.Name]; taken {
			return nil, fmt.Errorf("%w: namespace %q", ErrShadows, ns.Name)
		}
		if ns.Name == "" || strings.Contains(ns.Name, ".") || len(ns.CandidateGroups) == 0 {
			return nil, fmt.Errorf("%w: namespace %q needs a name without dots and a candidate group", ErrInvalidDeclaration, ns.Name)
		}
		next.namespaces[ns.Name] = Namespace{ns.Name, append([]string(nil), ns.CandidateGroups...)}
	}
	for _, p := range ext.Predicates {
		if err := next.declare(p.clone()); err != nil {
			return nil, err
		}
	}
	return next, nil
}

func (v *Vocabulary) declare(p Predicate) error {
	if _, taken := v.preds[p.Name]; taken {
		return fmt.Errorf("%w: predicate %q", ErrShadows, p.Name)
	}
	if _, isEdgeKind := graphmodel.EdgeKindOf(p.Name); isEdgeKind {
		return fmt.Errorf("%w: %q is an edge kind of the catalogue", ErrShadows, p.Name)
	}
	if v.builtin[p.Namespace] {
		return fmt.Errorf("%w: namespace %q is built in", ErrShadows, p.Namespace)
	}
	if _, ok := v.namespaces[p.Namespace]; !ok {
		return fmt.Errorf("%w: predicate %q names undeclared namespace %q", ErrInvalidDeclaration, p.Name, p.Namespace)
	}
	if local, ok := strings.CutPrefix(p.Name, p.Namespace+"."); !ok || local == "" {
		return fmt.Errorf("%w: predicate %q is not named %s.<name>", ErrInvalidDeclaration, p.Name, p.Namespace)
	}
	if p.System {
		return fmt.Errorf("%w: %q: only the store writes system predicates", ErrInvalidDeclaration, p.Name)
	}
	if p.Cardinality != graphmodel.AtMostOne && p.Cardinality != graphmodel.Many {
		return fmt.Errorf("%w: %q has cardinality %q", ErrInvalidDeclaration, p.Name, p.Cardinality)
	}
	// Only the asserted layer is extensible (ADR-0586 §3): a subject is a kind the
	// native store holds. An object may be any declared kind, as governs points at
	// capabilities and processes.
	if len(p.Subjects) == 0 {
		return fmt.Errorf("%w: %q has no subject kind", ErrInvalidDeclaration, p.Name)
	}
	for _, k := range p.Subjects {
		if kind, ok := graphmodel.KindOf(k); !ok || kind.Layer != graphmodel.Asserted {
			return fmt.Errorf("%w: %q: subject kind %q is not an asserted kind", ErrInvalidDeclaration, p.Name, k)
		}
	}
	switch {
	case p.Edge && (len(p.Objects) == 0 || p.Literal != ""):
		return fmt.Errorf("%w: edge %q needs object kinds and no literal type", ErrInvalidDeclaration, p.Name)
	case !p.Edge && (len(p.Objects) != 0 || !p.Literal.valid()):
		return fmt.Errorf("%w: property %q needs a literal type and no object kinds", ErrInvalidDeclaration, p.Name)
	}
	// Only a property's value is enciphered (ADR-0314): an edge's ends are ids the
	// index walks, a document is enciphered by the docstore or not at all, and a
	// qualifier is stored as it was written.
	if p.PersonalData && (p.Edge || p.Literal == DocRef || len(p.Qualifiers) > 0) {
		return fmt.Errorf("%w: personal-data predicate %q is a property with a value other than a document, and no qualifiers", ErrInvalidDeclaration, p.Name)
	}
	for _, k := range p.Objects {
		if _, ok := graphmodel.KindOf(k); !ok {
			return fmt.Errorf("%w: %q: object kind %q is undeclared", ErrInvalidDeclaration, p.Name, k)
		}
	}
	for q, t := range p.Qualifiers {
		if q == "" || !t.valid() {
			return fmt.Errorf("%w: %q: qualifier %q of type %q", ErrInvalidDeclaration, p.Name, q, t)
		}
	}
	v.add(p)
	return nil
}
