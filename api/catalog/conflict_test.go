package catalog

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/runloop"
)

// Saving a product is a full replace: the record that arrives is the record that
// is stored. That is the right shape for a form, which renders every field and
// sends every field back, and the wrong shape for anything that edits one field
// of a record it read earlier — a second maintainer's change is overwritten with
// no sign that it existed.
//
// The precondition below is what makes the replace safe to hand to a caller that
// is not a form. Stating the revision you read is optional, so the Console — which
// builds its body from form fields and knows no revision — keeps working exactly
// as it did.
//
// The guard counts revisions and does not compare timestamps, and that is not a
// style choice: updatedAt is Unix nanoseconds, past the 2^53 where a float64
// stops representing integers exactly, so every client that decodes JSON numbers
// as doubles would hand back a value a few hundred nanoseconds off and be told
// its own read was stale.

// saveItem posts a product and returns the recorder, so each test reads as the
// sequence of writes it is about.
func saveItem(t *testing.T, s *Service, body string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, s.HandleSaveItem, "POST", "/api/v1/catalog-products", body)
}

// homeCatalog creates a catalogue for the products a test writes.
func homeCatalog(t *testing.T, s *Service) string {
	t.Helper()
	rec := do(t, s.HandleCreateCatalog, "POST", "/api/v1/catalogs",
		`{"rank":1,"languages":["de"],"texts":{"de":"Standard"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create catalogue = %d (%s), want 201", rec.Code, rec.Body)
	}
	return decode[Catalog](t, rec).ID
}

// TestSavingAProductStatingTheRevisionItReadSucceeds is the ordinary
// read-modify-write: the version matches, so the write goes through.
func TestSavingAProductStatingTheRevisionItReadSucceeds(t *testing.T) {
	s := newService(t)
	home := homeCatalog(t, s)

	first := saveItem(t, s, `{"id":"vpn","homeCatalog":"`+home+`","state":"draft",`+
		`"texts":{"de":"VPN"},"keywords":["fernzugriff"]}`)
	if first.Code != http.StatusOK {
		t.Fatalf("first save = %d (%s), want 200", first.Code, first.Body)
	}
	stored := decode[Item](t, first)
	if stored.Revision != 1 {
		t.Fatalf("a newly stored product is revision %d, want 1", stored.Revision)
	}

	second := saveItem(t, s, `{"id":"vpn","homeCatalog":"`+home+`","state":"active",`+
		`"texts":{"de":"VPN"},"keywords":["fernzugriff"],"revision":1}`)
	if second.Code != http.StatusOK {
		t.Fatalf("save stating the revision read = %d (%s), want 200", second.Code, second.Body)
	}
	if got := decode[Item](t, second); got.State != StateActive {
		t.Errorf("state = %q, want active", got.State)
	}
}

// TestSavingAProductWithAStaleRevisionIsRefused is the defect this exists to stop:
// two maintainers read the same product, both write, and the second silently
// discards the first one's change.
func TestSavingAProductWithAStaleRevisionIsRefused(t *testing.T) {
	s := newService(t)
	home := homeCatalog(t, s)

	first := saveItem(t, s, `{"id":"vpn","homeCatalog":"`+home+`","texts":{"de":"VPN"}}`)
	if first.Code != http.StatusOK {
		t.Fatalf("first save = %d (%s), want 200", first.Code, first.Body)
	}
	if read := decode[Item](t, first).Revision; read != 1 {
		t.Fatalf("first save is revision %d, want 1", read)
	}

	// Somebody else writes in between, stating the same revision this caller read.
	between := saveItem(t, s, `{"id":"vpn","homeCatalog":"`+home+`","texts":{"de":"VPN"},`+
		`"keywords":["fernzugriff"],"revision":1}`)
	if between.Code != http.StatusOK {
		t.Fatalf("intervening save = %d (%s), want 200", between.Code, between.Body)
	}

	stale := saveItem(t, s, `{"id":"vpn","homeCatalog":"`+home+`","texts":{"de":"VPN neu"},`+
		`"revision":1}`)
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale save = %d (%s), want 409", stale.Code, stale.Body)
	}

	// The refusal wrote nothing: the intervening keywords are still there, and the
	// stale name never landed.
	list := do(t, s.HandleListItems, "GET", "/api/v1/catalog-products", "")
	items := decode[[]Item](t, list)
	if len(items) != 1 {
		t.Fatalf("stored %d products, want 1", len(items))
	}
	if len(items[0].Keywords) != 1 {
		t.Errorf("keywords = %v, want the intervening write's to survive", items[0].Keywords)
	}
	if items[0].Texts["de"] == "VPN neu" {
		t.Error("the refused write landed anyway")
	}
}

// TestSavingAProductWithoutARevisionReplacesUnconditionally keeps the Console
// working: it builds its body from form fields and states no version.
func TestSavingAProductWithoutARevisionReplacesUnconditionally(t *testing.T) {
	s := newService(t)
	home := homeCatalog(t, s)

	if rec := saveItem(t, s, `{"id":"vpn","homeCatalog":"`+home+`","texts":{"de":"VPN"}}`); rec.Code != http.StatusOK {
		t.Fatalf("create = %d (%s), want 200", rec.Code, rec.Body)
	}
	rec := saveItem(t, s, `{"id":"vpn","homeCatalog":"`+home+`","texts":{"de":"VPN neu"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("replace without a revision = %d (%s), want 200", rec.Code, rec.Body)
	}
	if got := decode[Item](t, rec); got.Texts["de"] != "VPN neu" {
		t.Errorf("texts = %v, want the unconditional write to land", got.Texts)
	}
}

// TestStatingARevisionOfAProductThatDoesNotExistIsRefused: a caller that states a
// revision means "replace what I read". There is nothing to replace, so the write
// is refused rather than quietly turned into a creation — a product appearing
// under an id whose history the caller misremembered is worse than a refusal.
func TestStatingARevisionOfAProductThatDoesNotExistIsRefused(t *testing.T) {
	s := newService(t)
	home := homeCatalog(t, s)

	rec := saveItem(t, s, `{"id":"ghost","homeCatalog":"`+home+`","texts":{"de":"X"},"revision":1}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stating a revision of a missing product = %d (%s), want 409", rec.Code, rec.Body)
	}
}

// TestAStrangerLearnsNothingFromTheRevisionCheck: the precondition is answered
// only for a caller who may write the product. Answering it earlier would turn
// the check into an oracle — a stranger guessing revisions would learn that a
// product they may not see exists, and which revision it is on.
func TestAStrangerLearnsNothingFromTheRevisionCheck(t *testing.T) {
	s := serviceWithAdmin(t)
	cat := makeCatalog(t, s, user("usr_a"))

	if rec := as(t, s.HandleSaveItem, user("usr_a"), "POST", productBody("vpn", cat.ID)); rec.Code != http.StatusOK {
		t.Fatalf("owner save = %d (%s), want 200", rec.Code, rec.Body)
	}

	// A revision that is certainly wrong. The stranger is still told only that the
	// catalogue is not theirs, in the same words as for any other write.
	body := `{"id":"vpn","homeCatalog":"` + cat.ID + `","texts":{"de":"X"},"revision":99}`
	rec := as(t, s.HandleSaveItem, user("usr_stranger"), "POST", body)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("stranger save = %d (%s), want 404", rec.Code, rec.Body)
	}
}

// TestAnImportedProductCarriesARevision: the import files a product directly
// rather than through the save handler, and an imported product at revision zero
// would leave the very next write — filling in the bindings the import
// deliberately leaves empty — unable to state a precondition.
func TestAnImportedProductCarriesARevision(t *testing.T) {
	s := newService(t)
	home := homeCatalog(t, s)

	model, err := os.ReadFile("testdata/arbeitsplatz.archimate.xml")
	if err != nil {
		t.Fatalf("read the import fixture: %v", err)
	}
	rec := do(t, s.HandleImport, "POST", "/api/v1/catalogs/x/import", string(model), "id", home)
	if rec.Code != http.StatusOK {
		t.Fatalf("import = %d (%s), want 200", rec.Code, rec.Body)
	}

	items := decode[[]Item](t, do(t, s.HandleListItems, "GET", "/api/v1/catalog-products", ""))
	if len(items) == 0 {
		t.Fatalf("the import stored no products: %s", rec.Body)
	}
	for _, it := range items {
		if it.Revision == 0 {
			t.Errorf("imported product %q is at revision 0, so its first change cannot be guarded", it.ID)
		}
	}
}

// TestSavingAProductKeepsTheStoredCreationTime: a save replaces what a product
// says, not when it came to exist. The creation time is the server's, as the import
// already has it: stamped from its clock when the product is created, whatever the
// body says, and kept from then on — a body cannot move it, not by stating another
// one, not by leaving it out, and not by echoing it back the way a JavaScript
// client does.
//
// The last is how this was found. The Console's form sends the stored record back,
// and createdAt is Unix nanoseconds, past the 2^53 a double holds exactly, so the
// browser returned it a few hundred nanoseconds off and every save from the Console
// rewrote the product's creation time with the rounded copy.
func TestSavingAProductKeepsTheStoredCreationTime(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	quit := make(chan struct{})
	loop := runloop.New(quit)
	go loop.Run()
	t.Cleanup(func() { close(quit) })
	// A real clock: past 2^53, and not a value a double holds.
	n := int64(1_793_875_220_367_684_543)
	s := New(loop, store, func() int64 { n++; return n },
		func(p *httpapi.Principal) bool { return p != nil && p.HasRole("admin") })
	home := homeCatalog(t, s)

	// Creating the product: the creation time is the server's clock, even when the
	// body states one — here a date long past, as a caller recreating a product
	// might send.
	first := saveItem(t, s, `{"id":"vpn","homeCatalog":"`+home+`","state":"draft","texts":{"de":"VPN"},"createdAt":42}`)
	if first.Code != http.StatusOK {
		t.Fatalf("first save = %d (%s)", first.Code, first.Body)
	}
	created := decode[Item](t, first).CreatedAt
	if created == 42 || created < 1_793_875_220_367_684_543 {
		t.Fatalf("a new product's createdAt = %d: taken from the body, not the server's clock", created)
	}
	if int64(float64(created)) == created {
		t.Fatalf("createdAt %d is one a double holds; the test proves nothing", created)
	}

	// What a browser sends back: the stored record with every number through a
	// float64, the way the Console's form builds its body.
	raw, _ := json.Marshal(decode[Item](t, first))
	var echoed map[string]any
	if err := json.Unmarshal(raw, &echoed); err != nil {
		t.Fatal(err)
	}
	echoed["state"] = "active"
	// The revision would make the later saves stale ones; this is about the
	// creation time, so each save replaces unconditionally.
	delete(echoed, "revision")
	body, _ := json.Marshal(echoed)

	for _, c := range []struct{ name, body string }{
		{"echoed through a double", string(body)},
		{"left out", `{"id":"vpn","homeCatalog":"` + home + `","state":"active","texts":{"de":"VPN"}}`},
		{"stated as another time", `{"id":"vpn","homeCatalog":"` + home + `","state":"active","texts":{"de":"VPN"},"createdAt":42}`},
	} {
		name, b := c.name, c.body
		rec := saveItem(t, s, b)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: save = %d (%s)", name, rec.Code, rec.Body)
		}
		if got := decode[Item](t, rec).CreatedAt; got != created {
			t.Errorf("%s: createdAt answered %d, want %d", name, got, created)
		}
		var stored Item
		var ok bool
		loop.Do(func() { stored, ok, err = store.Item("vpn") })
		if err != nil || !ok || stored.CreatedAt != created {
			t.Errorf("%s: stored createdAt %d (ok=%v, err=%v), want %d", name, stored.CreatedAt, ok, err, created)
		}
	}
}
