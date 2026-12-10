package graphmodel_test

import (
	"regexp"
	"slices"
	"testing"

	"github.com/pblumer/atlas/api/graphmodel"
)

var nameShape = regexp.MustCompile(`^[a-z][a-z-]*[a-z]$`)

// TestEveryKindIsFullyDeclared: ADR-0420 §1 — every kind carries its layer, tier,
// identity, source, cardinality class and visibility rule, and names are unique.
func TestEveryKindIsFullyDeclared(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range graphmodel.Kinds() {
		if !nameShape.MatchString(k.Name) || seen[k.Name] {
			t.Fatalf("kind name %q is malformed or declared twice", k.Name)
		}
		seen[k.Name] = true
		if k.Identity == "" || k.Source == "" || k.Visibility == "" {
			t.Fatalf("kind %q leaves identity, source or visibility empty", k.Name)
		}
		switch k.Layer {
		case graphmodel.Modeled, graphmodel.Derived, graphmodel.Asserted:
		default:
			// Observed facts reach the graph as properties, never as nodes
			// (ADR-0403 rule 2), so no node kind is in the observed layer.
			t.Fatalf("kind %q is in layer %q", k.Name, k.Layer)
		}
		// Every node kind is T1 structure: runtime facts are properties (ADR-0403 rule 2).
		if k.Tier != graphmodel.T1 {
			t.Fatalf("kind %q is on tier %q", k.Name, k.Tier)
		}
		// No population-sized kind may be a node (ADR-0403 rule 2, ADR-0586 §2).
		if k.Cardinality != graphmodel.Estate {
			t.Fatalf("kind %q is %q", k.Name, k.Cardinality)
		}
		got, ok := graphmodel.KindOf(k.Name)
		if !ok || got.Name != k.Name {
			t.Fatalf("KindOf(%q) = %v, %v", k.Name, got, ok)
		}
	}
	if _, ok := graphmodel.KindOf("unresolved"); ok {
		t.Fatal("KindOf(unresolved) found a kind")
	}
	// The kinds that only the native store holds (ADR-0420 amendment §2).
	for _, name := range []string{"policy", "source", "assertion"} {
		if k, _ := graphmodel.KindOf(name); k.Layer != graphmodel.Asserted {
			t.Fatalf("kind %q is in layer %q, want asserted", name, k.Layer)
		}
	}
}

// TestEveryEdgeKindNamesDeclaredEndpoints: an edge kind may only join declared kinds,
// so a walk or a write can never name an endpoint the catalogue does not know.
func TestEveryEdgeKindNamesDeclaredEndpoints(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range graphmodel.EdgeKinds() {
		if !nameShape.MatchString(e.Name) || seen[e.Name] {
			t.Fatalf("edge kind name %q is malformed or declared twice", e.Name)
		}
		seen[e.Name] = true
		if _, clash := graphmodel.KindOf(e.Name); clash {
			t.Fatalf("edge kind %q shares its name with a node kind", e.Name)
		}
		if len(e.From) == 0 || len(e.To) == 0 || e.Source == "" {
			t.Fatalf("edge kind %q leaves endpoints or source empty", e.Name)
		}
		for _, end := range append(append([]string{}, e.From...), e.To...) {
			if _, ok := graphmodel.KindOf(end); !ok {
				t.Fatalf("edge kind %q names undeclared kind %q", e.Name, end)
			}
		}
		switch e.Cardinality {
		case graphmodel.AtMostOne, graphmodel.Many:
		default:
			t.Fatalf("edge kind %q has cardinality %q", e.Name, e.Cardinality)
		}
		switch e.Layer {
		case graphmodel.Modeled, graphmodel.Derived, graphmodel.Asserted:
		default:
			t.Fatalf("edge kind %q is in layer %q", e.Name, e.Layer)
		}
		got, ok := graphmodel.EdgeKindOf(e.Name)
		if !ok || got.Name != e.Name {
			t.Fatalf("EdgeKindOf(%q) = %v, %v", e.Name, got, ok)
		}
	}
	if _, ok := graphmodel.EdgeKindOf("nosuchedge"); ok {
		t.Fatal("EdgeKindOf(nosuchedge) found an edge kind")
	}
	// The edges the native store holds (ADR-0420 amendment §2).
	for _, name := range []string{"governs", "derived-from", "about", "supersedes"} {
		if e, _ := graphmodel.EdgeKindOf(name); e.Layer != graphmodel.Asserted {
			t.Fatalf("edge kind %q is in layer %q, want asserted", name, e.Layer)
		}
	}
}

// TestContainsJoinsOnlyItsPairs: contains runs from an application to its processes
// and classes and from a process to its activities, and not across, though its
// endpoint lists name all four kinds.
func TestContainsJoinsOnlyItsPairs(t *testing.T) {
	contains, _ := graphmodel.EdgeKindOf("contains")
	for _, tc := range []struct {
		from, to string
		want     bool
	}{
		{"application", "process", true},
		{"application", "class", true},
		{"process", "activity", true},
		{"application", "activity", false},
		{"process", "process", false},
		{"process", "class", false},
	} {
		if got := contains.Allows(tc.from, tc.to); got != tc.want {
			t.Errorf("contains.Allows(%s, %s) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
	for _, name := range []string{"calls", "uses"} {
		e, _ := graphmodel.EdgeKindOf(name)
		if !slices.Contains(e.From, "activity") || !slices.Contains(e.From, "process") {
			t.Errorf("%s runs from %v, want from processes and activities", name, e.From)
		}
	}
}

func TestAllows(t *testing.T) {
	governs, _ := graphmodel.EdgeKindOf("governs")
	for _, tc := range []struct {
		from, to string
		want     bool
	}{
		{"policy", "capability", true},
		{"policy", "process", true},
		{"capability", "policy", false},
		{"policy", "worker", false},
	} {
		if got := governs.Allows(tc.from, tc.to); got != tc.want {
			t.Fatalf("governs.Allows(%s, %s) = %v", tc.from, tc.to, got)
		}
	}
}

// TestCatalogueIsACopy: callers cannot change the declared model through what they
// are handed.
func TestCatalogueIsACopy(t *testing.T) {
	ks := graphmodel.Kinds()
	ks[0].Name = "changed"
	if graphmodel.Kinds()[0].Name == "changed" {
		t.Fatal("Kinds returns the catalogue itself")
	}
	es := graphmodel.EdgeKinds()
	es[0].From[0] = "changed"
	if graphmodel.EdgeKinds()[0].From[0] == "changed" {
		t.Fatal("EdgeKinds shares its endpoint slices")
	}
	e, _ := graphmodel.EdgeKindOf(graphmodel.EdgeKinds()[0].Name)
	e.To[0] = "changed"
	if graphmodel.EdgeKinds()[0].To[0] == "changed" {
		t.Fatal("EdgeKindOf shares its endpoint slices")
	}
}
