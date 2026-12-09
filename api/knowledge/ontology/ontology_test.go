package ontology_test

import (
	"errors"
	"go/build"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/ontology"
)

var (
	policy = "policy:01890a5d-ac96-774b-bcce-b302099a8057"
	other  = "policy:01890a5d-ac96-774b-bcce-b302099a8058"
	stmtID = "assertion:01890a5d-ac96-7b4b-8cce-b302099a8057"
	cap1   = "capability:order-capture"
	proc   = "process:order-desk/Process_Approve"
	src    = "source:file/policies.jsonl"
	worker = "worker:io.atlas.http"
)

func none(string, string) (int, error) { return 0, nil }

func edge(s, p, o string) ontology.Statement {
	return ontology.Statement{Subject: s, Predicate: p, Object: o}
}

func prop(s, p, typ, v string) ontology.Statement {
	return ontology.Statement{Subject: s, Predicate: p, Literal: true, LiteralType: typ, Object: v}
}

// TestBuiltinEdgesMirrorTheCatalogue: every asserted edge kind of the catalogue is a
// built-in predicate with exactly the catalogue's pairs, so the two cannot drift.
func TestBuiltinEdgesMirrorTheCatalogue(t *testing.T) {
	v := ontology.Builtin()
	for _, e := range graphmodel.EdgeKinds() {
		p, ok := v.Predicate(e.Name)
		if e.Layer != graphmodel.Asserted {
			if ok {
				t.Fatalf("%s is in layer %s but declared as a predicate", e.Name, e.Layer)
			}
			continue
		}
		if !ok || !p.Edge {
			t.Fatalf("asserted edge kind %s is not a built-in edge predicate", e.Name)
		}
		if !slices.Equal(p.Subjects, e.From) || !slices.Equal(p.Objects, e.To) || p.Cardinality != e.Cardinality {
			t.Fatalf("%s: predicate %v/%v/%s, catalogue %v/%v/%s", e.Name, p.Subjects, p.Objects, p.Cardinality, e.From, e.To, e.Cardinality)
		}
	}
}

// TestEveryBuiltinPairIsAcceptedAndItsMirrorRefused (charter negative case
// "forbidden edge").
func TestEveryBuiltinPairIsAcceptedAndItsMirrorRefused(t *testing.T) {
	v := ontology.Builtin()
	examples := map[string]string{
		"policy": policy, "capability": cap1, "process": proc, "source": src, "assertion": stmtID,
	}
	for _, p := range v.Predicates() {
		if !p.Edge || p.System {
			continue
		}
		for _, sk := range p.Subjects {
			for _, ok := range p.Objects {
				s, o := examples[sk], examples[ok]
				if s == "" || o == "" {
					t.Fatalf("%s: no example for %s or %s", p.Name, sk, ok)
				}
				if _, err := v.Validate(edge(s, p.Name, o), none); err != nil {
					t.Fatalf("%s %s %s refused: %v", s, p.Name, o, err)
				}
				if slices.Contains(p.Subjects, ok) && slices.Contains(p.Objects, sk) {
					continue // the mirror is itself declared, e.g. about between assertions
				}
				if _, err := v.Validate(edge(o, p.Name, s), none); !errors.Is(err, ontology.ErrForbiddenPair) {
					t.Fatalf("mirror %s %s %s = %v, want ErrForbiddenPair", o, p.Name, s, err)
				}
			}
		}
	}
}

func TestUndeclaredAndMalformedStatementsAreRefused(t *testing.T) {
	v := ontology.Builtin()
	for _, tc := range []struct {
		name string
		s    ontology.Statement
		want error
	}{
		{"undeclared predicate", edge(policy, "owns", cap1), ontology.ErrUndeclared},
		{"owned edge kind", edge(proc, "calls", proc), ontology.ErrUndeclared},
		{"forbidden pair", edge(policy, "governs", worker), ontology.ErrForbiddenPair},
		{"system predicate", edge(stmtID, "supersedes", stmtID), ontology.ErrSystemPredicate},
		{"subject not canonical", edge("policy:p1", "governs", cap1), ontology.ErrMalformed},
		{"object not canonical", edge(policy, "governs", "cap:x"), ontology.ErrMalformed},
		{"edge given a literal", prop(policy, "governs", "string", "x"), ontology.ErrWrongShape},
		{"property given a node", edge(policy, "label", cap1), ontology.ErrWrongShape},
		{"property on an undeclared subject", prop(cap1, "label", "string", "x"), ontology.ErrForbiddenPair},
		{"undeclared qualifier", ontology.Statement{Subject: policy, Predicate: "governs", Object: cap1, Qualifiers: map[string]string{"colour": "red"}}, ontology.ErrUndeclared},
		{"qualifier of the wrong type", ontology.Statement{Subject: policy, Predicate: "governs", Object: cap1, Qualifiers: map[string]string{"article": ""}}, ontology.ErrLiteral},
	} {
		if _, err := v.Validate(tc.s, none); !errors.Is(err, tc.want) {
			t.Fatalf("%s: Validate = %v, want %v", tc.name, err, tc.want)
		}
	}
}

// TestWrongLiteralTypesAreRefused: a property carries its declared literal type and
// a value of that type.
func TestWrongLiteralTypesAreRefused(t *testing.T) {
	ext := ontology.Extension{Predicates: []ontology.Predicate{
		{Name: "acme.reviewDue", Namespace: "acme", Subjects: []string{"policy"}, Literal: ontology.Date, Cardinality: graphmodel.AtMostOne},
		{Name: "acme.score", Namespace: "acme", Subjects: []string{"policy"}, Literal: ontology.Number, Cardinality: graphmodel.Many},
		{Name: "acme.binding", Namespace: "acme", Subjects: []string{"policy"}, Literal: ontology.Boolean, Cardinality: graphmodel.AtMostOne},
		{Name: "acme.retainedFor", Namespace: "acme", Subjects: []string{"policy"}, Literal: ontology.Duration, Cardinality: graphmodel.AtMostOne},
		{Name: "acme.link", Namespace: "acme", Subjects: []string{"policy"}, Literal: ontology.URI, Cardinality: graphmodel.Many},
	}, Namespaces: []ontology.Namespace{{Name: "acme", CandidateGroups: []string{"acme-reviewers"}}}}
	v := extended(t, ext)
	for _, tc := range []struct {
		pred, typ, value string
		ok               bool
	}{
		{"label", "string", "Data retention", true},
		{"label", "string", "", false},
		{"label", "string", "\xff", false},
		{"label", "number", "1", false},
		{"document", "docref", "sha256:" + strings.Repeat("ab", 32), true},
		{"document", "docref", "sha256:" + strings.Repeat("AB", 32), false},
		{"document", "docref", "md5:abc", false},
		{"acme.reviewDue", "date", "2027-01-31", true},
		{"acme.reviewDue", "date", "2027-02-30", false},
		{"acme.score", "number", "-12.5e3", true},
		{"acme.score", "number", "NaN", false},
		{"acme.score", "number", "twelve", false},
		{"acme.binding", "boolean", "true", true},
		{"acme.binding", "boolean", "yes", false},
		{"acme.retainedFor", "duration", "P7Y", true},
		{"acme.retainedFor", "duration", "P1Y2M3W4DT5H6M7.5S", true},
		{"acme.retainedFor", "duration", "P", false},
		{"acme.retainedFor", "duration", "PT", false},
		{"acme.retainedFor", "duration", "7 years", false},
		{"acme.link", "uri", "https://example.org/policy/7", true},
		{"acme.link", "uri", "not a uri", false},
		{"acme.link", "uri", "/relative", false},
	} {
		_, err := v.Validate(prop(policy, tc.pred, tc.typ, tc.value), none)
		if tc.ok != (err == nil) {
			t.Fatalf("%s %s %q: Validate = %v", tc.pred, tc.typ, tc.value, err)
		}
		if !tc.ok && !errors.Is(err, ontology.ErrLiteral) {
			t.Fatalf("%s %s %q: Validate = %v, want ErrLiteral", tc.pred, tc.typ, tc.value, err)
		}
	}
}

// TestCardinalityIsEnforced: a 0..1 predicate takes a second live statement on the
// same subject only as a supersession, which the caller says by passing count 0.
func TestCardinalityIsEnforced(t *testing.T) {
	v := ontology.Builtin()
	one := func(subject, predicate string) (int, error) { return 1, nil }
	if _, err := v.Validate(prop(policy, "label", "string", "x"), one); !errors.Is(err, ontology.ErrCardinality) {
		t.Fatalf("second label = %v, want ErrCardinality", err)
	}
	if _, err := v.Validate(edge(policy, "governs", cap1), one); err != nil {
		t.Fatalf("second governs (0..n) = %v", err)
	}
	boom := errors.New("store")
	if _, err := v.Validate(prop(policy, "label", "string", "x"), func(string, string) (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Fatalf("count error = %v, want it surfaced", err)
	}
	if _, err := v.Validate(prop(policy, "label", "string", "x"), nil); !errors.Is(err, ontology.ErrNoCounter) {
		t.Fatalf("nil counter on a 0..1 predicate = %v, want ErrNoCounter", err)
	}
}

// TestTheVersionIsRecordedOnEachValidatedStatement: Validate answers with the version
// the statement is written against (semantic model §3).
func TestTheVersionIsRecordedOnEachValidatedStatement(t *testing.T) {
	v := ontology.Builtin()
	got, err := v.Validate(edge(policy, "governs", cap1), none)
	if err != nil || got != v.Version() || got != "1.0" {
		t.Fatalf("Validate = %q, %v; want %q", got, err, v.Version())
	}
	v2 := extended(t, ontology.Extension{Predicates: []ontology.Predicate{
		{Name: "acme.owner", Namespace: "acme", Subjects: []string{"policy"}, Literal: ontology.String, Cardinality: graphmodel.AtMostOne},
	}, Namespaces: []ontology.Namespace{{Name: "acme", CandidateGroups: []string{"g"}}}})
	if v2.Version() != "1.1" {
		t.Fatalf("version after one extension = %q, want 1.1", v2.Version())
	}
	if got, _ := v2.Validate(prop(policy, "acme.owner", "string", "x"), none); got != "1.1" {
		t.Fatalf("Validate under 1.1 = %q", got)
	}
	if v.Version() != "1.0" {
		t.Fatal("extending changed the vocabulary it extended")
	}
}

// extended proposes ext by one administrator, verifies it by another, and applies it.
func extended(t *testing.T, ext ontology.Extension) *ontology.Vocabulary {
	t.Helper()
	ext.ProposedBy = "usr_admin1"
	if err := ext.Verify("usr_admin2"); err != nil {
		t.Fatal(err)
	}
	v, err := ontology.Builtin().Extend(ext)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestExtensionsNeedASecondAdministrator: an extension is used only once a second
// person has verified it (ADR-0587 §4, answering ADR-0586's open question).
func TestExtensionsNeedASecondAdministrator(t *testing.T) {
	ext := ontology.Extension{ProposedBy: "usr_admin1", Predicates: []ontology.Predicate{
		{Name: "acme.owner", Namespace: "acme", Subjects: []string{"policy"}, Literal: ontology.String, Cardinality: graphmodel.AtMostOne},
	}, Namespaces: []ontology.Namespace{{Name: "acme", CandidateGroups: []string{"g"}}}}
	if _, err := ontology.Builtin().Extend(ext); !errors.Is(err, ontology.ErrUnverified) {
		t.Fatalf("Extend of a proposed extension = %v, want ErrUnverified", err)
	}
	if err := ext.Verify("usr_admin1"); !errors.Is(err, ontology.ErrSelfVerification) {
		t.Fatalf("verification by the proposer = %v, want ErrSelfVerification", err)
	}
	if err := ext.Verify(""); !errors.Is(err, ontology.ErrSelfVerification) {
		t.Fatalf("verification by nobody = %v, want ErrSelfVerification", err)
	}
	anon := ext
	anon.ProposedBy = ""
	if err := anon.Verify("usr_admin2"); !errors.Is(err, ontology.ErrSelfVerification) {
		t.Fatalf("verification of an unattributed proposal = %v, want ErrSelfVerification", err)
	}
	if err := ext.Verify("usr_admin2"); err != nil || ext.VerifiedBy != "usr_admin2" {
		t.Fatalf("Verify = %v, VerifiedBy %q", err, ext.VerifiedBy)
	}
	if _, err := ontology.Builtin().Extend(ext); err != nil {
		t.Fatal(err)
	}
}

// TestAnExtensionCannotShadowOrChangeABuiltin: it may only add, in the asserted layer
// (ADR-0586 §3).
func TestAnExtensionCannotShadowOrChangeABuiltin(t *testing.T) {
	ok := ontology.Predicate{Name: "acme.owner", Namespace: "acme", Subjects: []string{"policy"}, Literal: ontology.String, Cardinality: graphmodel.AtMostOne}
	acme := []ontology.Namespace{{Name: "acme", CandidateGroups: []string{"g"}}}
	for _, tc := range []struct {
		name string
		ext  ontology.Extension
		want error
	}{
		{"shadows a built-in predicate", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Name = "governs"; return p }()}, Namespaces: acme}, ontology.ErrShadows},
		{"shadows a catalogue edge kind", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Name = "realizes"; return p }()}, Namespaces: acme}, ontology.ErrShadows},
		{"redeclares a built-in namespace", ontology.Extension{Predicates: []ontology.Predicate{ok}, Namespaces: append(acme, ontology.Namespace{Name: "atlas", CandidateGroups: []string{"g"}})}, ontology.ErrShadows},
		{"adds to a built-in namespace", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Namespace = "atlas"; return p }()}}, ontology.ErrShadows},
		{"declares a predicate twice", ontology.Extension{Predicates: []ontology.Predicate{ok, ok}, Namespaces: acme}, ontology.ErrShadows},
		{"names an undeclared namespace", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Namespace = "nope"; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"name outside its namespace", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Name = "owner"; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"namespace without candidates", ontology.Extension{Predicates: []ontology.Predicate{ok}, Namespaces: []ontology.Namespace{{Name: "acme"}}}, ontology.ErrInvalidDeclaration},
		{"subject is an owned kind", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Subjects = []string{"capability"}; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"subject is undeclared", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Subjects = []string{"widget"}; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"object is undeclared", ontology.Extension{Predicates: []ontology.Predicate{{Name: "acme.rel", Namespace: "acme", Edge: true, Subjects: []string{"policy"}, Objects: []string{"widget"}, Cardinality: graphmodel.Many}}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"edge without objects", ontology.Extension{Predicates: []ontology.Predicate{{Name: "acme.rel", Namespace: "acme", Edge: true, Subjects: []string{"policy"}, Cardinality: graphmodel.Many}}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"property with objects", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Objects = []string{"policy"}; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"property without a literal type", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Literal = ""; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"personal-data edge", ontology.Extension{Predicates: []ontology.Predicate{{Name: "acme.rel", Namespace: "acme", Edge: true, Subjects: []string{"policy"}, Objects: []string{"policy"}, Cardinality: graphmodel.Many, PersonalData: true}}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"personal-data document", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Literal, p.PersonalData = ontology.DocRef, true; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"personal data with qualifiers", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate {
			p := ok
			p.PersonalData, p.Qualifiers = true, map[string]ontology.LiteralType{"since": ontology.Date}
			return p
		}()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"unknown cardinality", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Cardinality = "1..1"; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"system predicate", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.System = true; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"qualifier of no type", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate {
			p := ok
			p.Qualifiers = map[string]ontology.LiteralType{"x": "colour"}
			return p
		}()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"no subject kind", ontology.Extension{Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Subjects = nil; return p }()}, Namespaces: acme}, ontology.ErrInvalidDeclaration},
		{"empty", ontology.Extension{}, ontology.ErrInvalidDeclaration},
	} {
		ext := tc.ext
		ext.ProposedBy = "usr_admin1"
		if err := ext.Verify("usr_admin2"); err != nil {
			t.Fatal(err)
		}
		if _, err := ontology.Builtin().Extend(ext); !errors.Is(err, tc.want) {
			t.Fatalf("%s: Extend = %v, want %v", tc.name, err, tc.want)
		}
	}
	// Two extensions may not declare the same name either.
	first := extended(t, ontology.Extension{Predicates: []ontology.Predicate{ok}, Namespaces: acme})
	again := ontology.Extension{ProposedBy: "a", Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Name = "acme.other"; return p }()}, Namespaces: acme}
	_ = again.Verify("b")
	if _, err := first.Extend(again); !errors.Is(err, ontology.ErrShadows) {
		t.Fatalf("redeclaring an installation namespace = %v, want ErrShadows", err)
	}
	more := ontology.Extension{ProposedBy: "a", Predicates: []ontology.Predicate{func() ontology.Predicate { p := ok; p.Name = "acme.other"; return p }()}}
	_ = more.Verify("b")
	v, err := first.Extend(more)
	if err != nil || v.Version() != "1.2" {
		t.Fatalf("adding to an installation namespace = %v, %v", v, err)
	}
}

// TestCandidateGroupsAndFlags: verification is assigned per predicate namespace, an
// extension's review goes to administrators, and the personal-data and
// self-verification flags are read from the declaration.
func TestCandidateGroupsAndFlags(t *testing.T) {
	v := extended(t, ontology.Extension{Predicates: []ontology.Predicate{
		{Name: "hr.contact", Namespace: "hr", Subjects: []string{"policy"}, Literal: ontology.String, Cardinality: graphmodel.AtMostOne, PersonalData: true, SelfVerify: true},
	}, Namespaces: []ontology.Namespace{{Name: "hr", CandidateGroups: []string{"hr-reviewers"}}}})
	if got, err := v.CandidateGroups("governs"); err != nil || !slices.Equal(got, []string{ontology.DefaultVerifiers}) {
		t.Fatalf("CandidateGroups(governs) = %v, %v", got, err)
	}
	got, err := v.CandidateGroups("hr.contact")
	if err != nil || !slices.Equal(got, []string{"hr-reviewers"}) {
		t.Fatalf("CandidateGroups(hr.contact) = %v, %v", got, err)
	}
	got[0] = "changed"
	if again, _ := v.CandidateGroups("hr.contact"); again[0] != "hr-reviewers" {
		t.Fatal("CandidateGroups hands out its own slice")
	}
	if _, err := v.CandidateGroups("nope"); !errors.Is(err, ontology.ErrUndeclared) {
		t.Fatalf("CandidateGroups(nope) = %v", err)
	}
	if !slices.Equal(ontology.ExtensionReviewers(), []string{"admin"}) {
		t.Fatalf("ExtensionReviewers = %v", ontology.ExtensionReviewers())
	}
	p, _ := v.Predicate("hr.contact")
	if !p.PersonalData || !p.SelfVerify {
		t.Fatalf("flags lost: %+v", p)
	}
	if g, _ := v.Predicate("governs"); g.PersonalData || g.SelfVerify {
		t.Fatalf("a built-in predicate is personal data or self-verifying: %+v", g)
	}
	// What callers are handed is theirs to keep.
	p.Subjects[0] = "changed"
	if again, _ := v.Predicate("hr.contact"); again.Subjects[0] != "policy" {
		t.Fatal("Predicate hands out its own slices")
	}
	ps := v.Predicates()
	ps[0].Name = "changed"
	if v.Predicates()[0].Name == "changed" {
		t.Fatal("Predicates hands out its own records")
	}
}

// TestPackageImportsNoServer: the knowledge packages reach owners only through
// interfaces (ADR-0590).
func TestPackageImportsNoServer(t *testing.T) {
	pkg, err := build.Import("github.com/pblumer/atlas/api/knowledge/ontology", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range pkg.Imports {
		switch imp {
		case "github.com/pblumer/atlas/api", "github.com/pblumer/atlas/engine", "github.com/pblumer/atlas/state":
			t.Fatalf("imports %s", imp)
		}
	}
}
