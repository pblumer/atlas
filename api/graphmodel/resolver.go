package graphmodel

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// Errors of [Registry.Register].
var (
	// ErrNoKinds: a resolver that resolves no kind, or no resolver at all.
	ErrNoKinds = errors.New("graphmodel: resolver resolves no kind")
	// ErrDuplicateResolver: a kind already has a resolver, or a resolver names it twice.
	ErrDuplicateResolver = errors.New("graphmodel: kind already has a resolver")
)

// State is a node's resolution state. It is an attribute of the node, never part of
// its id (semantic model §1 rule 1). Whether a caller may see the node is not a
// resolution state: that is objectauth's answer, asked separately (ADR-0587).
type State uint8

const (
	// Resolved: the owner holds the node.
	Resolved State = iota + 1
	// Unresolved: something names the node, and no owner holds it, such as a
	// realization naming a process nobody has deployed (ADR-0420 §2: a finding).
	Unresolved
	// Retired: the owner held it once and no longer does.
	Retired
)

func (s State) String() string {
	switch s {
	case Resolved:
		return "resolved"
	case Unresolved:
		return "unresolved"
	case Retired:
		return "retired"
	}
	return fmt.Sprintf("state(%d)", uint8(s))
}

// Direction is the direction a step follows edges in.
type Direction uint8

const (
	// Out follows edges from the node as their subject.
	Out Direction = iota + 1
	// In follows edges to the node as their object.
	In
	// Both follows edges either way.
	Both
)

func (d Direction) String() string {
	switch d {
	case Out:
		return "out"
	case In:
		return "in"
	case Both:
		return "both"
	}
	return fmt.Sprintf("direction(%d)", uint8(d))
}

// Node is one resolved node: what its owner says about it, in its owner's layer.
type Node struct {
	ID    ID
	State State
	Label string // the owner's display name, if any
	// ElementType is an activity's BPMN element type as the XML spells it
	// ("userTask", "subProcess"); empty for every other kind
	// (ADR-draft-knowledge-activity-nodes).
	ElementType string
}

// Edge is one edge between two nodes, in the layer of its kind. Provenance is the
// word ADR-0420 §2 and its amendment use: declared, derived, taken, authored, and
// for the asserted layer asserted, imported or hypothesized.
//
// Element and ElementType are the BPMN element a calls or uses edge is read from,
// by its id and its type as the XML spells it ("callActivity", "serviceTask"); an
// edge is one per element (ADR-0595). Every other edge
// has neither.
type Edge struct {
	Kind        string
	From, To    ID
	Provenance  string
	Element     string
	ElementType string
}

// Resolver resolves the nodes of some kinds from the store that owns them, and the
// edges that store holds. Package api implements one per owning area; the native
// store implements one for the asserted kinds. A resolver never decides visibility:
// the caller asks objectauth about what it resolved (ADR-0587 §1).
type Resolver interface {
	// Kinds returns the kinds this resolver resolves.
	Kinds() []string
	// Resolve resolves a batch of ids of its kinds, writing one node per id into out,
	// which has len(ids). An id no owner holds resolves as Unresolved, not as an error;
	// an error means the owner could not be read, and fails the whole batch.
	Resolve(ctx context.Context, ids []ID, out []Node) error
	// Neighbours calls fn with each edge of the given kinds that the owner holds at id,
	// in the given direction. Kinds it does not hold are skipped. fn's error stops the
	// iteration and is returned.
	Neighbours(ctx context.Context, id ID, dir Direction, edgeKinds []string, fn func(Edge) error) error
}

// Registry maps each declared kind to the one resolver that resolves it. The zero
// Registry is empty and ready to use. It is not safe for concurrent registration;
// a server registers its resolvers once, at start.
type Registry struct {
	byKind map[string]Resolver
}

// Register adds r for each of its kinds. It refuses a resolver for an undeclared
// kind or for a kind that already has one, and then registers none of r's kinds.
func (g *Registry) Register(r Resolver) error {
	if r == nil || len(r.Kinds()) == 0 {
		return ErrNoKinds
	}
	ks := r.Kinds()
	for i, k := range ks {
		if _, ok := KindOf(k); !ok {
			return fmt.Errorf("%w: %q", ErrUnknownKind, k)
		}
		if _, taken := g.byKind[k]; taken || slices.Contains(ks[:i], k) {
			return fmt.Errorf("%w: %q", ErrDuplicateResolver, k)
		}
	}
	if g.byKind == nil {
		g.byKind = map[string]Resolver{}
	}
	for _, k := range ks {
		g.byKind[k] = r
	}
	return nil
}

// For returns the resolver of kind.
func (g *Registry) For(kind string) (Resolver, bool) {
	r, ok := g.byKind[kind]
	return r, ok
}

// Missing returns the declared kinds that have no resolver, sorted. ADR-0420 §1's
// guard holds it to the list of kinds still pending.
func (g *Registry) Missing() []string {
	var out []string
	for _, k := range kinds {
		if _, ok := g.byKind[k.Name]; !ok {
			out = append(out, k.Name)
		}
	}
	slices.Sort(out)
	return out
}
