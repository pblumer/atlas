package ontology

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/pblumer/atlas/api/graphmodel"
)

// The JSON form of an extension: what an administrator proposes and what the
// native store keeps. It says only what an extension may declare. A personal-data
// predicate is offered: its statements' values are enciphered under their data
// subject's key (ADR-0314, AKE10 PR 13). A self-verifying one is not, as it would
// let a write skip the verification task.

type declaration struct {
	Namespaces []namespaceJSON `json:"namespaces,omitempty"`
	Predicates []predicateJSON `json:"predicates,omitempty"`
}

type namespaceJSON struct {
	Name            string   `json:"name"`
	CandidateGroups []string `json:"candidateGroups"`
}

type predicateJSON struct {
	Name        string                      `json:"name"`
	Namespace   string                      `json:"namespace"`
	Edge        bool                        `json:"edge,omitempty"`
	Subjects    []string                    `json:"subjects"`
	Objects     []string                    `json:"objects,omitempty"`
	Literal     LiteralType                 `json:"literal,omitempty"`
	Cardinality graphmodel.EdgeMultiplicity `json:"cardinality"`
	Qualifiers  map[string]LiteralType      `json:"qualifiers,omitempty"`
	// PersonalData declares that the predicate's values are personal data.
	PersonalData bool `json:"personalData,omitempty"`
}

// ParseExtension reads an extension's JSON form. It refuses unknown fields and
// anything after the one object; whether the declarations fit the vocabulary is
// [Vocabulary.Extend]'s to say.
func ParseExtension(raw []byte) (Extension, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var d declaration
	if err := dec.Decode(&d); err != nil {
		return Extension{}, fmt.Errorf("%w: %w", ErrInvalidDeclaration, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Extension{}, fmt.Errorf("%w: one JSON object, and nothing after it", ErrInvalidDeclaration)
	}
	var ext Extension
	for _, ns := range d.Namespaces {
		ext.Namespaces = append(ext.Namespaces, Namespace{Name: ns.Name, CandidateGroups: ns.CandidateGroups})
	}
	for _, p := range d.Predicates {
		ext.Predicates = append(ext.Predicates, Predicate{
			Name: p.Name, Namespace: p.Namespace, Edge: p.Edge,
			Subjects: p.Subjects, Objects: p.Objects, Literal: p.Literal,
			Cardinality: p.Cardinality, Qualifiers: p.Qualifiers, PersonalData: p.PersonalData,
		})
	}
	return ext, nil
}

// Declaration returns the extension's JSON form, which [ParseExtension] reads
// back. It refuses what the form cannot say: self-verifying and system
// predicates.
func (e Extension) Declaration() ([]byte, error) {
	var d declaration
	for _, ns := range e.Namespaces {
		d.Namespaces = append(d.Namespaces, namespaceJSON{ns.Name, slices.Clone(ns.CandidateGroups)})
	}
	for _, p := range e.Predicates {
		if p.SelfVerify || p.System {
			return nil, fmt.Errorf("%w: %q: an extension declares no self-verifying or system predicate", ErrInvalidDeclaration, p.Name)
		}
		d.Predicates = append(d.Predicates, predicateJSON{
			Name: p.Name, Namespace: p.Namespace, Edge: p.Edge,
			Subjects: p.Subjects, Objects: p.Objects, Literal: p.Literal,
			Cardinality: p.Cardinality, Qualifiers: p.Qualifiers, PersonalData: p.PersonalData,
		})
	}
	return json.Marshal(d)
}

// Installation is the number of extensions the vocabulary holds.
func (v *Vocabulary) Installation() int { return v.installation }

// Namespaces returns every namespace in name order, built-in ones first. The
// result is a copy.
func (v *Vocabulary) Namespaces() []Namespace {
	out := make([]Namespace, 0, len(v.namespaces))
	for _, ns := range v.namespaces {
		out = append(out, Namespace{ns.Name, slices.Clone(ns.CandidateGroups)})
	}
	slices.SortFunc(out, func(a, b Namespace) int {
		if v.builtin[a.Name] != v.builtin[b.Name] {
			if v.builtin[a.Name] {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// Builtin reports whether namespace is built in.
func (v *Vocabulary) Builtin(namespace string) bool { return v.builtin[namespace] }
