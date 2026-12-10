package graphmodel_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/graphmodel"
)

// One canonical id per kind of the semantic model §1, each as the grammar spells it.
var canonical = map[string]string{
	"application": "application:order-desk",
	"process":     "process:order-desk/Process_Approve",
	"definition":  "definition:order-desk/Process_Approve@3",
	"worker":      "worker:io.atlas.http",
	"decision":    "decision:Decision_Discount",
	"capability":  "capability:order-capture",
	"valuestream": "valuestream:order-to-cash",
	"stage":       "stage:order-to-cash/capture",
	"class":       "class:order-desk/Order",
	"activity":    "activity:order-desk/Process_Approve/Task_Review",
	"policy":      "policy:01890a5d-ac96-774b-bcce-b302099a8057",
	"source":      "source:file/policies-2026.jsonl",
	"assertion":   "assertion:01890a5d-ac96-7b4b-8cce-b302099a8057",
}

// TestEveryKindRoundTrips: every kind of the semantic model §1 parses and formats
// back to the same text, and New builds the same id from its parts.
func TestEveryKindRoundTrips(t *testing.T) {
	for _, k := range graphmodel.Kinds() {
		text, ok := canonical[k.Name]
		if !ok {
			t.Fatalf("kind %q has no canonical example in this test", k.Name)
		}
		id, err := graphmodel.Parse(text)
		if err != nil {
			t.Fatalf("Parse(%q): %v", text, err)
		}
		if id.Kind() != k.Name || id.String() != text {
			t.Fatalf("Parse(%q) = %q of kind %q", text, id.String(), id.Kind())
		}
		again, err := graphmodel.New(k.Name, id.Parts()...)
		if err != nil || again != id {
			t.Fatalf("New(%q, %q) = %v, %v; want %v", k.Name, id.Parts(), again, err, id)
		}
		if id.IsZero() {
			t.Fatalf("%q is zero", text)
		}
	}
	if len(canonical) != len(graphmodel.Kinds()) {
		t.Fatalf("the test names %d kinds, the catalogue declares %d", len(canonical), len(graphmodel.Kinds()))
	}
}

func TestPartsOfComposedIdentities(t *testing.T) {
	for text, want := range map[string][]string{
		"process:order-desk/Process_Approve":              {"order-desk", "Process_Approve"},
		"definition:order-desk/Process_Approve@3":         {"order-desk", "Process_Approve", "3"},
		"activity:order-desk/Process_Approve/Task_Review": {"order-desk", "Process_Approve", "Task_Review"},
		"application:system":                              {"system"},
	} {
		id, err := graphmodel.Parse(text)
		if err != nil {
			t.Fatal(err)
		}
		if got := id.Parts(); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("Parts(%q) = %q, want %q", text, got, want)
		}
	}
	if got := (graphmodel.ID{}).Parts(); got != nil {
		t.Fatalf("zero id has parts %q", got)
	}
	if !(graphmodel.ID{}).IsZero() || (graphmodel.ID{}).String() != "" {
		t.Fatal("the zero id is not empty")
	}
}

// TestResolutionStateIsNeverPartOfAnID: unresolved, restricted and retired are
// attributes (semantic model §1 rule 1, AKE1S F2), so an id spelled with one is refused.
func TestResolutionStateIsNeverPartOfAnID(t *testing.T) {
	for _, text := range []string{"unresolved:worker:x", "restricted:process:a/b", "retired:capability:c", "unresolved:x"} {
		if _, err := graphmodel.Parse(text); !errors.Is(err, graphmodel.ErrResolutionState) {
			t.Fatalf("Parse(%q) = %v, want ErrResolutionState", text, err)
		}
	}
	if _, err := graphmodel.New("unresolved", "worker:x"); !errors.Is(err, graphmodel.ErrResolutionState) {
		t.Fatalf("New(unresolved) = %v", err)
	}
}

// TestTenantPrefixIsReservedAndRefused: the grammar leaves room for <tenant>~, which
// is not in the first slice (semantic model §1 rule 4).
func TestTenantPrefixIsReservedAndRefused(t *testing.T) {
	for _, text := range []string{"acme~capability:order-capture", "~capability:x"} {
		if _, err := graphmodel.Parse(text); !errors.Is(err, graphmodel.ErrTenantPrefix) {
			t.Fatalf("Parse(%q) = %v, want ErrTenantPrefix", text, err)
		}
	}
}

func TestMalformedIDsAreRefused(t *testing.T) {
	for _, tc := range []struct {
		text string
		want error
	}{
		{"", graphmodel.ErrMalformed},
		{"capability", graphmodel.ErrMalformed},
		{":x", graphmodel.ErrMalformed},
		{"capability:", graphmodel.ErrMalformed},
		{"nosuchkind:x", graphmodel.ErrUnknownKind},
		{"Capability:x", graphmodel.ErrUnknownKind},
		{"capability:a/b", graphmodel.ErrMalformed},
		{"capability:a b", graphmodel.ErrMalformed},
		{"capability:a\tb", graphmodel.ErrMalformed},
		{"capability:a:b", graphmodel.ErrMalformed},
		{"capability:a@b", graphmodel.ErrMalformed},
		{"capability:a~b", graphmodel.ErrMalformed},
		{"capability:a\x00", graphmodel.ErrMalformed},
		{"capability:\xff", graphmodel.ErrMalformed},
		{"process:onlyapp", graphmodel.ErrMalformed},
		{"process:a/b/c", graphmodel.ErrMalformed},
		{"process:/b", graphmodel.ErrMalformed},
		{"process:a/", graphmodel.ErrMalformed},
		{"definition:a/b", graphmodel.ErrMalformed},
		{"activity:a/b", graphmodel.ErrMalformed},
		{"activity:a/b/c/d", graphmodel.ErrMalformed},
		{"activity:a//c", graphmodel.ErrMalformed},
		{"definition:a/b@", graphmodel.ErrMalformed},
		{"definition:a/b@0", graphmodel.ErrMalformed},
		{"definition:a/b@03", graphmodel.ErrMalformed},
		{"definition:a/b@-1", graphmodel.ErrMalformed},
		{"definition:a/b@x", graphmodel.ErrMalformed},
		{"definition:a/b@2147483648", graphmodel.ErrMalformed},
		{"definition:a@3", graphmodel.ErrMalformed},
		{"definition:a/b@3@4", graphmodel.ErrMalformed},
		// Minted ids are lowercase UUIDv7 (semantic model §1 rule 3).
		{"policy:not-a-uuid", graphmodel.ErrMalformed},
		{"policy:01890A5D-AC96-774B-BCCE-B302099A8057", graphmodel.ErrMalformed},
		{"policy:01890a5d-ac96-474b-bcce-b302099a8057", graphmodel.ErrMalformed},
		{"policy:01890a5d-ac96-774b-7cce-b302099a8057", graphmodel.ErrMalformed},
		{"policy:01890a5d-ac96-774b-bcce-b302099a805g", graphmodel.ErrMalformed},
		{"policy:01890a5d_ac96-774b-bcce-b302099a8057", graphmodel.ErrMalformed},
		{"assertion:01890a5d-ac96-774b-bcce-b302099a80571", graphmodel.ErrMalformed},
	} {
		if _, err := graphmodel.Parse(tc.text); !errors.Is(err, tc.want) {
			t.Fatalf("Parse(%q) = %v, want %v", tc.text, err, tc.want)
		}
	}
}

func TestNewRefusesWhatParseRefuses(t *testing.T) {
	for _, tc := range []struct {
		kind  string
		parts []string
		want  error
	}{
		{"nosuchkind", []string{"x"}, graphmodel.ErrUnknownKind},
		{"capability", nil, graphmodel.ErrMalformed},
		{"capability", []string{"a", "b"}, graphmodel.ErrMalformed},
		{"capability", []string{"a/b"}, graphmodel.ErrMalformed},
		{"process", []string{"a"}, graphmodel.ErrMalformed},
		{"definition", []string{"a", "b", "0"}, graphmodel.ErrMalformed},
		{"activity", []string{"a", "b"}, graphmodel.ErrMalformed},
		{"activity", []string{"a", "b/c", "d"}, graphmodel.ErrMalformed},
		{"policy", []string{"x"}, graphmodel.ErrMalformed},
	} {
		if _, err := graphmodel.New(tc.kind, tc.parts...); !errors.Is(err, tc.want) {
			t.Fatalf("New(%q, %q) = %v, want %v", tc.kind, tc.parts, err, tc.want)
		}
	}
}

// TestIDsAreComparable: ids are map keys in every resolver and in the index.
func TestIDsAreComparable(t *testing.T) {
	a, _ := graphmodel.Parse("capability:x")
	b, _ := graphmodel.New("capability", "x")
	seen := map[graphmodel.ID]bool{a: true}
	if !seen[b] {
		t.Fatal("equal ids are not equal map keys")
	}
}

func TestMustParse(t *testing.T) {
	if got := graphmodel.MustParse("capability:x").String(); got != "capability:x" {
		t.Fatalf("MustParse = %q", got)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("MustParse of a malformed id did not panic")
		}
	}()
	graphmodel.MustParse("unresolved:worker:x")
}
