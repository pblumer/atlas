package ontology_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/ontology"
)

func TestAnExtensionRoundTripsThroughItsDeclaration(t *testing.T) {
	ext := ontology.Extension{
		Namespaces: []ontology.Namespace{{Name: "acme", CandidateGroups: []string{"compliance"}}},
		Predicates: []ontology.Predicate{
			{Name: "acme.owner", Namespace: "acme", Subjects: []string{"policy"}, Literal: ontology.String, Cardinality: graphmodel.AtMostOne},
			{Name: "acme.covers", Namespace: "acme", Edge: true, Subjects: []string{"policy"}, Objects: []string{"capability"},
				Cardinality: graphmodel.Many, Qualifiers: map[string]ontology.LiteralType{"since": ontology.Date}},
		},
	}
	raw, err := ext.Declaration()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ontology.ParseExtension(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back, ext) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", back, ext)
	}
	empty, err := ontology.Extension{}.Declaration()
	if err != nil || string(empty) != "{}" {
		t.Fatalf("empty = %s %v", empty, err)
	}
}

func TestADeclarationSaysOnlyWhatAnExtensionMay(t *testing.T) {
	for name, raw := range map[string]string{
		"not JSON":         `{`,
		"unknown field":    `{"predicates":[{"name":"a.b","personalData":true}]}`,
		"two objects":      `{} {}`,
		"trailing garbage": `{} x`,
		"array":            `[]`,
	} {
		if _, err := ontology.ParseExtension([]byte(raw)); !errors.Is(err, ontology.ErrInvalidDeclaration) {
			t.Errorf("%s: %v, want ErrInvalidDeclaration", name, err)
		}
	}
	for name, p := range map[string]ontology.Predicate{
		"personal data": {Name: "a.b", PersonalData: true},
		"self verify":   {Name: "a.b", SelfVerify: true},
		"system":        {Name: "a.b", System: true},
	} {
		if _, err := (ontology.Extension{Predicates: []ontology.Predicate{p}}).Declaration(); !errors.Is(err, ontology.ErrInvalidDeclaration) {
			t.Errorf("%s: %v, want ErrInvalidDeclaration", name, err)
		}
	}
}

func TestTheVocabularyListsItsNamespaces(t *testing.T) {
	v := ontology.Builtin()
	ext := ontology.Extension{ProposedBy: "a", VerifiedBy: "b", Namespaces: []ontology.Namespace{
		{Name: "zeta", CandidateGroups: []string{"z"}}, {Name: "acme", CandidateGroups: []string{"c"}},
	}}
	next, err := v.Extend(ext)
	if err != nil {
		t.Fatal(err)
	}
	if v.Installation() != 0 || next.Installation() != 1 {
		t.Fatalf("installations %d, %d", v.Installation(), next.Installation())
	}
	var names []string
	for _, ns := range next.Namespaces() {
		names = append(names, ns.Name)
	}
	if !reflect.DeepEqual(names, []string{ontology.BuiltinNamespace, "acme", "zeta"}) {
		t.Fatalf("namespaces %v", names)
	}
	if !next.Builtin(ontology.BuiltinNamespace) || next.Builtin("acme") {
		t.Fatal("Builtin")
	}
	ns := next.Namespaces()
	ns[1].CandidateGroups[0] = "changed"
	if next.Namespaces()[1].CandidateGroups[0] != "c" {
		t.Fatal("Namespaces is not a copy")
	}
}
