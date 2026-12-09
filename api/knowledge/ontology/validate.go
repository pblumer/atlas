package ontology

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/pblumer/atlas/api/graphmodel"
)

// Errors of [Vocabulary.Validate]. Each refusal names its statement.
var (
	// ErrUndeclared: the predicate or a qualifier is not declared.
	ErrUndeclared = errors.New("ontology: undeclared")
	// ErrSystemPredicate: the predicate is written by the store, not by a statement.
	ErrSystemPredicate = errors.New("ontology: system predicate")
	// ErrMalformed: the subject or a node object is not a canonical id.
	ErrMalformed = errors.New("ontology: not a canonical id")
	// ErrWrongShape: an edge given a literal, or a property given a node.
	ErrWrongShape = errors.New("ontology: edge and property mixed up")
	// ErrForbiddenPair: the predicate does not join these kinds (charter negative
	// case "forbidden edge or property").
	ErrForbiddenPair = errors.New("ontology: forbidden kind pair")
	// ErrLiteral: a value is not of its declared literal type.
	ErrLiteral = errors.New("ontology: literal of the wrong type")
	// ErrCardinality: a 0..1 predicate already has a live statement on the subject.
	ErrCardinality = errors.New("ontology: cardinality exceeded")
	// ErrNoCounter: a 0..1 predicate was validated without a way to count.
	ErrNoCounter = errors.New("ontology: no counter for a 0..1 predicate")
)

// Statement is what Validate judges: the parts of an assertion the vocabulary speaks
// about. Object is a canonical id for an edge and the value for a property.
type Statement struct {
	Subject     string
	Predicate   string
	Object      string
	Literal     bool
	LiteralType string
	Qualifiers  map[string]string
}

// LiveCounter reports how many live (not superseded) statements subject has with
// predicate. The native store answers it.
type LiveCounter func(subject, predicate string) (int, error)

// Validate refuses a statement the vocabulary does not declare, and otherwise
// returns the version it is valid against, which the store records with it
// (semantic model §3). live is asked only for a 0..1 predicate; a supersession, which
// replaces the live statement, is validated with a counter that does not count it.
func (v *Vocabulary) Validate(s Statement, live LiveCounter) (string, error) {
	p, ok := v.preds[s.Predicate]
	switch {
	case !ok:
		return "", fmt.Errorf("%w: predicate %q", ErrUndeclared, s.Predicate)
	case p.System:
		return "", fmt.Errorf("%w: %q", ErrSystemPredicate, s.Predicate)
	case p.Edge == s.Literal:
		return "", fmt.Errorf("%w: %q", ErrWrongShape, s.Predicate)
	}
	subject, err := canonical(s.Subject)
	if err != nil {
		return "", err
	}
	if !slices.Contains(p.Subjects, subject.Kind()) {
		return "", fmt.Errorf("%w: %s %s", ErrForbiddenPair, subject.Kind(), s.Predicate)
	}
	if p.Edge {
		object, err := canonical(s.Object)
		if err != nil {
			return "", err
		}
		if !slices.Contains(p.Objects, object.Kind()) {
			return "", fmt.Errorf("%w: %s %s %s", ErrForbiddenPair, subject.Kind(), s.Predicate, object.Kind())
		}
	} else if s.LiteralType != string(p.Literal) || !p.Literal.admits(s.Object) {
		return "", fmt.Errorf("%w: %q wants %s", ErrLiteral, s.Predicate, p.Literal)
	}
	for q, val := range s.Qualifiers {
		t, ok := p.Qualifiers[q]
		if !ok {
			return "", fmt.Errorf("%w: qualifier %q of %q", ErrUndeclared, q, s.Predicate)
		}
		if !t.admits(val) {
			return "", fmt.Errorf("%w: qualifier %q wants %s", ErrLiteral, q, t)
		}
	}
	if p.Cardinality == graphmodel.AtMostOne {
		if live == nil {
			return "", ErrNoCounter
		}
		n, err := live(s.Subject, s.Predicate)
		if err != nil {
			return "", err
		}
		if n > 0 {
			return "", fmt.Errorf("%w: %s already has a live %q", ErrCardinality, s.Subject, s.Predicate)
		}
	}
	return v.Version(), nil
}

// canonical parses an id that must be spelled exactly as graphmodel formats it.
func canonical(s string) (graphmodel.ID, error) {
	id, err := graphmodel.Parse(s)
	if err != nil || id.String() != s {
		return graphmodel.ID{}, fmt.Errorf("%w: %q", ErrMalformed, s)
	}
	return id, nil
}

var (
	isoDuration = regexp.MustCompile(`^P(?:\d+Y)?(?:\d+M)?(?:\d+W)?(?:\d+D)?(?:T(?:\d+H)?(?:\d+M)?(?:\d+(?:\.\d+)?S)?)?$`)
	sha256Ref   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

func (t LiteralType) valid() bool {
	switch t {
	case String, Number, Boolean, Date, Duration, URI, DocRef:
		return true
	}
	return false
}

// admits reports whether value is a value of type t.
func (t LiteralType) admits(value string) bool {
	switch t {
	case Number:
		f, err := strconv.ParseFloat(value, 64)
		return err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	case Boolean:
		return value == "true" || value == "false"
	case Date:
		_, err := time.Parse(time.DateOnly, value)
		return err == nil
	case Duration:
		// At least one component, and a time part only with a component in it.
		return isoDuration.MatchString(value) && value != "P" && value[len(value)-1] != 'T'
	case URI:
		u, err := url.Parse(value)
		return err == nil && u.Scheme != "" && (u.Host != "" || u.Opaque != "")
	case DocRef:
		return sha256Ref.MatchString(value)
	default: // String
		return value != "" && utf8.ValidString(value)
	}
}
