package catalog

import (
	"net/http"
	"strings"
	"testing"
)

// A reference (ADR-0569) is an entry the shop lists so that something obtained in
// another portal is found where a person looks, and opens instead of ordering.
// These tests hold the two halves of what that means: it is held to its address,
// which reaches every reader of the shop, and it promises nothing Atlas would have
// to keep — while every orderable item still owes its lifecycle exactly as before.

// verweis builds a publishable reference.
func verweis(id string) Item {
	return Item{
		ID: id, HomeCatalog: "cat", State: StateActive, Kind: ItemReference,
		Texts:     map[string]string{"de": id},
		Approval:  Approval{Kind: KindNone},
		Reference: &Reference{URL: "https://portal.example.org/" + id},
	}
}

// oneCatalogue builds the input of one ordinary catalogue offering every item.
func oneCatalogue(items []Item, edges ...Edge) Input {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ID
	}
	return Input{
		CatalogID: "cat",
		Catalogs:  []Catalog{{ID: "cat", Rank: 1, Languages: []string{"de", "fr"}, Items: ids}},
		Items:     items,
		Edges:     edges,
	}
}

func TestReferenceAddressAcceptsAnAbsoluteHTTPSAddressAndNormalisesIt(t *testing.T) {
	for raw, want := range map[string]string{
		"https://portal.example.org/":              "https://portal.example.org/",
		"  https://portal.example.org/a?b=c#d  ":   "https://portal.example.org/a?b=c#d",
		"HTTPS://Portal.example.org/x":             "https://Portal.example.org/x",
		"https://portal.example.org:8443/de/start": "https://portal.example.org:8443/de/start",
	} {
		got, err := ReferenceAddress(raw)
		if err != nil {
			t.Errorf("ReferenceAddress(%q) refused: %v", raw, err)
			continue
		}
		if got != want {
			t.Errorf("ReferenceAddress(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestReferenceAddressRefusesWhatShouldNotReachAReader(t *testing.T) {
	for raw, why := range map[string]string{
		"":                                       "no address",
		"   ":                                    "no address",
		"http://portal.example.org/":             "not an https address",
		"javascript:alert(1)":                    "not an https address",
		"data:text/html,<script>":                "not an https address",
		"file:///etc/passwd":                     "not an https address",
		"mailto:a@example.org":                   "not an https address",
		"//portal.example.org/":                  "not an https address",
		"/relative/path":                         "not an https address",
		"https:portal.example.org":               "names no host",
		"https:///path-only":                     "names no host",
		"https://user:pw@attacker.example/":      "user information",
		"https://portal.example.org@evil.test/":  "user information",
		"https://portal.example.org/a b":         "whitespace",
		"https://portal.example.org/\x00":        "control character",
		"https://portal.example.org\\@evil.test": "backslash",
		"https://portal.example.org/" + strings.Repeat("a", 2048): "longer than 2048",
	} {
		_, err := ReferenceAddress(raw)
		if err == nil {
			t.Errorf("ReferenceAddress(%q) accepted an address it should refuse (%s)", raw, why)
			continue
		}
		if !strings.Contains(err.Error(), why) {
			t.Errorf("ReferenceAddress(%q) = %q, want a reason mentioning %q", raw, err, why)
		}
	}
}

func TestAReferencePublishesWithoutALifecycle(t *testing.T) {
	rel := mustPublish(t, oneCatalogue([]Item{item("laptop"), verweis("handy")}))

	var frozen *Item
	for i := range rel.Items {
		if rel.Items[i].ID == "handy" {
			frozen = &rel.Items[i]
		}
	}
	if frozen == nil {
		t.Fatal("the release does not carry the reference; the shop could not show it")
	}
	if frozen.Reference == nil || frozen.Reference.URL != "https://portal.example.org/handy" {
		t.Fatalf("the release carries reference %+v, want the address it was published with", frozen.Reference)
	}
	// Never ordered, so in no schedule and on no list of what is handed out
	// unchecked: the approver report would otherwise name something nobody hands out.
	if n := scheduled(rel, "handy"); n != 0 {
		t.Errorf("the reference is scheduled %d times; an order never provisions it", n)
	}
	for _, id := range rel.WithoutApproval {
		if id == "handy" {
			t.Error("the reference is listed as orderable without approval; nobody orders it at all")
		}
	}
	if waveOf(rel, "laptop") < 0 {
		t.Error("the orderable product left the schedule beside the reference")
	}
}

// TestAReleaseCopiesTheReferenceAddress: the address is frozen like every other
// field, so an edit to the catalogue cannot change what an existing release opens.
func TestAReleaseCopiesTheReferenceAddress(t *testing.T) {
	v := verweis("handy")
	v.Reference.URLs = map[string]string{"fr": "https://portal.example.org/fr"}
	in := oneCatalogue([]Item{v})
	rel := mustPublish(t, in)

	v.Reference.URL = "https://elsewhere.example/"
	v.Reference.URLs["fr"] = "https://elsewhere.example/fr"
	got := rel.Items[0].Reference
	if got.URL != "https://portal.example.org/handy" || got.URLs["fr"] != "https://portal.example.org/fr" {
		t.Fatalf("the release follows an edit to the catalogue: %+v", got)
	}
}

func TestAReferenceWithoutAnAddressIsRefused(t *testing.T) {
	v := verweis("handy")
	v.Reference = nil
	_, problems := Publish(oneCatalogue([]Item{v}))
	contains(t, problems, "is a reference and names no address")

	v.Reference = &Reference{URL: "  "}
	_, problems = Publish(oneCatalogue([]Item{v}))
	contains(t, problems, "is a reference and names no address")
}

// TestPublishingProvesTheAddressAgain: a document import or the API writes drafts
// without the save's check, so publishing is where the rule is certain.
func TestPublishingProvesTheAddressAgain(t *testing.T) {
	v := verweis("handy")
	v.Reference = &Reference{URL: "javascript:alert(1)",
		URLs: map[string]string{"fr": "http://portal.example.org/fr"}}
	_, problems := Publish(oneCatalogue([]Item{v}))
	contains(t, problems, "is a reference whose address is not an https address")
	contains(t, problems, "is a reference whose address for fr is not an https address")
}

func TestAnAddressForALanguageTheCatalogueDoesNotDeclareIsRefused(t *testing.T) {
	v := verweis("handy")
	v.Reference.URLs = map[string]string{"it": "https://portal.example.org/it"}
	_, problems := Publish(oneCatalogue([]Item{v}))
	contains(t, problems, "address for it, which the catalogue does not declare")
}

func TestAnAddressOnAnItemThatIsNotAReferenceIsRefused(t *testing.T) {
	it := item("laptop")
	it.Reference = &Reference{URL: "https://portal.example.org/"}
	_, problems := Publish(oneCatalogue([]Item{it}))
	contains(t, problems, "carries a reference address and is not a reference")
}

// TestAReferencePromisesNothingAtlasWouldHaveToKeep names every field the record
// refuses on a reference, one problem each, so the editor learns all of them at once.
func TestAReferencePromisesNothingAtlasWouldHaveToKeep(t *testing.T) {
	v := verweis("handy")
	v.ProvisionProcess = "p"
	v.DeprovisionProcess = "d"
	v.LifecycleProcess = "l"
	v.Operations = map[string]string{OpProvision: "go"}
	v.LifecycleForm = FormPerPosition
	v.Variants = []Variant{{ID: "blau", Texts: map[string]string{"de": "Blau"}}}
	v.Approval = Approval{Kind: KindFixed, Ref: "usr_boss"}
	v.ConfigForm = "form"
	v.Targets = []TargetRef{{System: "ad", Ref: "grp"}}
	v.MaxDays = 30
	v.MultipleAllowed = true
	v.CommandedBy = []string{"hr"}
	v.OrderableBy = []string{"hr"}
	v.Eligible = []string{"grp_staff"}
	v.Price = "CHF 30.– / Monat"
	v.ServiceLevel = &ServiceLevel{Name: "Standard", DeliveryDays: 3}

	_, problems := Publish(oneCatalogue([]Item{v}))
	for _, want := range []string{
		"binds a provision process", "binds a deprovision process", "binds a lifecycle process",
		"names operations", "names a lifecycle form", "offers variants", "carries an approval rule",
		"asks a configuration form", "names target references", "limits how long it is held",
		"may be held more than once", "names applications that may command it",
		"names applications that may order it", "narrows who may receive it", "names a price",
		"names a service level",
	} {
		contains(t, problems, "is a reference and "+want)
	}
}

func TestAReferenceWithActionsIsRefused(t *testing.T) {
	v := verweis("handy")
	v.Actions = []Action{{Key: "go", Message: "go"}}
	_, problems := Publish(oneCatalogue([]Item{v}))
	contains(t, problems, "is a reference and names actions")
}

// TestAnOrderableItemStillOwesItsLifecycle: the reference's rule is a different
// rule, not a loosened one.
func TestAnOrderableItemStillOwesItsLifecycle(t *testing.T) {
	it := item("laptop")
	it.ProvisionProcess = ""
	_, problems := Publish(oneCatalogue([]Item{it, verweis("handy")}))
	contains(t, problems, "no provision process bound")
}

func TestAReferenceStandsAloneInTheGraph(t *testing.T) {
	for _, e := range []Edge{
		{From: "laptop", To: "handy", Kind: EdgeComposition},
		{From: "laptop", To: "handy", Kind: EdgeAggregation},
		{From: "handy", To: "laptop", Kind: EdgeRequires},
		{From: "laptop", To: "handy", Kind: EdgeExcludes},
	} {
		_, problems := Publish(oneCatalogue([]Item{item("laptop"), verweis("handy")}, e))
		contains(t, problems, "is a reference and is joined to laptop by a "+string(e.Kind)+" edge")
	}
}

func TestAStructuredCatalogueFilesAReferenceLikeAMarktleistung(t *testing.T) {
	v := verweis("handy")
	in := structured([]Item{marktleistung("laptop"), brick("laptop-hw"), v},
		compositionEdge("laptop", "laptop-hw"))
	_, problems := Publish(in)
	contains(t, problems, "is a reference that names no category")
	contains(t, problems, "is a reference that names no product group")

	v.Category = "mobile-kommunikation-ermoeglichen"
	v.ProductGroup = "endgeraet-bereitstellen"
	in = structured([]Item{marktleistung("laptop"), brick("laptop-hw"), v},
		compositionEdge("laptop", "laptop-hw"))
	if rel := mustPublish(t, in); !rel.Structured {
		t.Fatal("a structured catalogue with a reference did not publish as structured")
	}
}

// TestTheHeadingsOfAReferenceAreCapabilities: in a structured catalogue the shop
// files a reference beside the Marktleistungen, so its headings are held to the
// register the same way.
func TestTheHeadingsOfAReferenceAreCapabilities(t *testing.T) {
	v := verweis("handy")
	v.Category = "Mobile"
	v.ProductGroup = "endgeraet-bereitstellen"
	contains(t, HeadingProblems(structuredRelease(v), workRegister()), "category Mobile, which is no capability")

	v.Category = "arbeitsalltag-bewaeltigen"
	items := []Item{v}
	WordHeadings(items, []string{"de"}, workRegister())
	if got := items[0].CategoryTexts["de"]; got != "Arbeitsalltag bewältigen" {
		t.Fatalf("the reference's heading is worded %q, want the capability's name", got)
	}
}

func TestAnUnknownKindNamesTheReferenceAmongTheKinds(t *testing.T) {
	it := item("laptop")
	it.Kind = "link"
	_, problems := Publish(oneCatalogue([]Item{it}))
	contains(t, problems, "or a reference to another portal (\"reference\")")
}

// TestASaveRefusesAMalformedAddressAndStoresAValidOneNormalised: the Console never
// holds an address it would have to draw and the shop would refuse.
func TestASaveRefusesAMalformedAddressAndStoresAValidOneNormalised(t *testing.T) {
	s := serviceWithAdmin(t)
	home := makeCatalog(t, s, user("usr_a"))
	body := func(addr string) string {
		return `{"id":"handy","homeCatalog":"` + home.ID + `","state":"active","kind":"reference",` +
			`"texts":{"de":"Mobiltelefon"},"approval":{"kind":"none"},` +
			`"reference":{"url":` + jsonString(addr) + `,"urls":{"fr":" https://portal.example.org/fr "}}}`
	}

	rec := as(t, s.HandleSaveItem, user("usr_a"), "POST", body("javascript:alert(1)"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a javascript: address was answered %d (%s), want 400", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "not an https address") {
		t.Errorf("the refusal %q does not say why", rec.Body)
	}

	rec = as(t, s.HandleSaveItem, user("usr_a"), "POST", body("  https://portal.example.org/handy  "))
	if rec.Code != http.StatusOK {
		t.Fatalf("a valid reference was answered %d (%s), want 200", rec.Code, rec.Body)
	}
	got := decode[Item](t, rec)
	if got.Reference == nil || got.Reference.URL != "https://portal.example.org/handy" ||
		got.Reference.URLs["fr"] != "https://portal.example.org/fr" {
		t.Fatalf("stored reference %+v, want both addresses normalised", got.Reference)
	}
}
