package graphmodel_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/pblumer/atlas/api/graphmodel"
)

// pendingResolvers is every declared kind that has no resolver yet. The guard below
// holds the catalogue and the registered resolvers to it in both directions; each
// later PR that registers a resolver removes its kind here (ADR-0420 §1, AKE10 PR 1).
var pendingResolvers = []string{
	"application", "process", "definition", "worker", "decision",
	"capability", "valuestream", "stage", "class",
	"policy", "source", "assertion",
}

// TestEveryKindHasAResolverOrIsPending is ADR-0420 §1's guard: every declared kind
// has a resolver, or is named as pending, and nothing is both.
func TestEveryKindHasAResolverOrIsPending(t *testing.T) {
	var reg graphmodel.Registry // the server registers none yet
	missing := reg.Missing()
	if !slices.Equal(missing, sortedCopy(pendingResolvers)) {
		t.Fatalf("kinds without a resolver = %q, pending list = %q", missing, sortedCopy(pendingResolvers))
	}
}

func sortedCopy(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return c
}

type fakeResolver struct{ kinds []string }

func (f fakeResolver) Kinds() []string { return f.kinds }
func (f fakeResolver) Resolve(context.Context, []graphmodel.ID, []graphmodel.Node) error {
	return nil
}
func (f fakeResolver) Neighbours(context.Context, graphmodel.ID, graphmodel.Direction, []string, func(graphmodel.Edge) error) error {
	return nil
}

func TestRegistry(t *testing.T) {
	var reg graphmodel.Registry
	caps := fakeResolver{[]string{"capability", "valuestream", "stage"}}
	if err := reg.Register(caps); err != nil {
		t.Fatal(err)
	}
	if r, ok := reg.For("stage"); !ok || r == nil {
		t.Fatal("For(stage) found no resolver")
	}
	if _, ok := reg.For("process"); ok {
		t.Fatal("For(process) found a resolver")
	}
	if slices.Contains(reg.Missing(), "capability") || !slices.Contains(reg.Missing(), "process") {
		t.Fatalf("Missing = %q", reg.Missing())
	}
	if err := reg.Register(fakeResolver{[]string{"stage"}}); !errors.Is(err, graphmodel.ErrDuplicateResolver) {
		t.Fatalf("second resolver for stage = %v", err)
	}
	if err := reg.Register(fakeResolver{[]string{"worker", "nosuchkind"}}); !errors.Is(err, graphmodel.ErrUnknownKind) {
		t.Fatalf("resolver for an undeclared kind = %v", err)
	}
	// A refused registration registers nothing, not even its valid kinds.
	if _, ok := reg.For("worker"); ok {
		t.Fatal("a refused registration left worker registered")
	}
	if err := reg.Register(fakeResolver{[]string{"process", "process"}}); !errors.Is(err, graphmodel.ErrDuplicateResolver) {
		t.Fatalf("resolver naming a kind twice = %v", err)
	}
	if err := reg.Register(fakeResolver{nil}); !errors.Is(err, graphmodel.ErrNoKinds) {
		t.Fatalf("resolver with no kinds = %v", err)
	}
	if err := reg.Register(nil); !errors.Is(err, graphmodel.ErrNoKinds) {
		t.Fatalf("nil resolver = %v", err)
	}
}

func TestStringsOfEnums(t *testing.T) {
	for v, want := range map[interface{ String() string }]string{
		graphmodel.Resolved:     "resolved",
		graphmodel.Unresolved:   "unresolved",
		graphmodel.Retired:      "retired",
		graphmodel.State(99):    "state(99)",
		graphmodel.Out:          "out",
		graphmodel.In:           "in",
		graphmodel.Both:         "both",
		graphmodel.Direction(0): "direction(0)",
	} {
		if got := v.String(); got != want {
			t.Fatalf("String() = %q, want %q", got, want)
		}
	}
}
