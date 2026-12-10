package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/httpapi"
)

// Withdrawing several products at once (ADR-draft-withdraw-several-products).

// withdrawShop is alice's catalogue with three products of its own, published, and
// two catalogues that offer one of them: bob's, which alice may read and not change,
// and carol's, which alice may change too.
func withdrawShop(t *testing.T) (*Service, *httpapi.Principal) {
	t.Helper()
	s := serviceWithAdmin(t)
	alice := user("alice")
	for _, c := range []Catalog{
		{ID: "home", OwnerID: "alice", Rank: 1, Languages: []string{"de"}, Items: []string{"vpn", "laptop", "phone"},
			Edges: []Edge{{From: "phone", To: "vpn", Kind: EdgeRequires}, {From: "laptop", To: "phone", Kind: EdgeRequires}}},
		{ID: "bobs", OwnerID: "bob", Rank: 2, Languages: []string{"de"}, Items: []string{"vpn", "tablet"},
			Members: []Member{{Ref: PrincipalRef{Type: "user", ID: "alice"}, Role: RoleViewer}}},
		{ID: "carols", OwnerID: "carol", Rank: 3, Languages: []string{"de"}, Items: []string{"vpn", "laptop"},
			Members: []Member{{Ref: PrincipalRef{Type: "user", ID: "alice"}, Role: RoleEditor}}},
		{ID: "hidden", OwnerID: "dave", Rank: 4, Languages: []string{"de"}, Items: []string{"vpn"}},
	} {
		if err := s.store.SaveCatalog(c); err != nil {
			t.Fatal(err)
		}
	}
	for id, home := range map[string]string{"vpn": "home", "laptop": "home", "phone": "home", "tablet": "bobs"} {
		it := newItem(id)
		it.HomeCatalog, it.Revision = home, 1
		if err := s.store.SaveItem(it); err != nil {
			t.Fatal(err)
		}
	}
	if rec := as(t, s.HandlePublish, alice, "POST", "", "id", "home"); rec.Code != http.StatusCreated {
		t.Fatalf("publish = %d (%s)", rec.Code, rec.Body)
	}
	return s, alice
}

func withdraw(t *testing.T, s *Service, p *httpapi.Principal, method, ids string) (int, WithdrawPlan, string) {
	t.Helper()
	h := s.HandleWithdrawal
	if method == "POST" {
		h = s.HandleWithdraw
	}
	req := httptest.NewRequest(method, "/x?ids="+ids, nil)
	if p != nil {
		req = req.WithContext(httpapi.WithPrincipal(context.Background(), p))
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	var plan WithdrawPlan
	if rec.Code == http.StatusOK {
		plan = decode[WithdrawPlan](t, rec)
	}
	return rec.Code, plan, rec.Body.String()
}

// TestThePreviewSaysWhatWithdrawingWouldChangeAndChangesNothing.
func TestThePreviewSaysWhatWithdrawingWouldChangeAndChangesNothing(t *testing.T) {
	s, alice := withdrawShop(t)
	code, plan, body := withdraw(t, s, alice, "GET", "vpn,laptop,vpn")
	if code != http.StatusOK {
		t.Fatalf("preview = %d (%s)", code, body)
	}
	if plan.Done || !slices.Equal(plan.Products, []string{"laptop", "vpn"}) || len(plan.Already) != 0 {
		t.Errorf("done %v, products %v, already %v", plan.Done, plan.Products, plan.Already)
	}
	// The two catalogues alice may change lose them, with the relations that name
	// them; bob's, which she only reads, goes on offering the VPN; dave's, which
	// she cannot see, is not mentioned at all.
	if len(plan.RemovedFrom) != 2 || plan.RemovedFrom[0].Catalog != "carols" || plan.RemovedFrom[1].Catalog != "home" ||
		!slices.Equal(plan.RemovedFrom[1].Products, []string{"laptop", "vpn"}) || plan.RemovedFrom[1].Relations != 2 {
		t.Errorf("removedFrom = %+v", plan.RemovedFrom)
	}
	if len(plan.LeftIn) != 1 || plan.LeftIn[0].Catalog != "bobs" || !slices.Equal(plan.LeftIn[0].Products, []string{"vpn"}) {
		t.Errorf("leftIn = %+v", plan.LeftIn)
	}
	if len(plan.StillOffered) != 1 || plan.StillOffered[0].Catalog != "home" || plan.StillOffered[0].Release == "" ||
		!slices.Equal(plan.StillOffered[0].Products, []string{"laptop", "vpn"}) {
		t.Errorf("stillOffered = %+v", plan.StillOffered)
	}
	if strings.Contains(body, "hidden") {
		t.Errorf("the plan names a catalogue alice may not see: %s", body)
	}
	all := strings.Join(plan.Warnings, "\n")
	for _, want := range []string{"published again", "bobs", "relation"} {
		if !strings.Contains(all, want) {
			t.Errorf("the warnings do not mention %q:\n%s", want, all)
		}
	}
	if it, _, _ := s.store.Item("vpn"); it.State != StateActive || it.Revision != 1 {
		t.Errorf("the preview changed the VPN: %+v", it)
	}
	if c, _, _ := s.store.Catalog("home"); len(c.Items) != 3 || len(c.Edges) != 2 {
		t.Errorf("the preview changed the catalogue: %+v", c)
	}
}

// TestWithdrawingSeveralProductsTakesThemOffSaleAndOutOfTheOffer: the products are
// withdrawn and kept, the catalogues the caller may change stop offering them, and
// the catalogue can be published again — which a product withdrawn and still
// offered refuses.
func TestWithdrawingSeveralProductsTakesThemOffSaleAndOutOfTheOffer(t *testing.T) {
	s, alice := withdrawShop(t)
	code, plan, body := withdraw(t, s, alice, "POST", "vpn,laptop")
	if code != http.StatusOK || !plan.Done {
		t.Fatalf("withdraw = %d (%s)", code, body)
	}
	for _, id := range []string{"vpn", "laptop"} {
		it, ok, _ := s.store.Item(id)
		if !ok || it.State != StateWithdrawn || it.Revision != 2 || it.UpdatedAt != 1700 {
			t.Errorf("%s = %+v (found %v), want withdrawn at revision 2", id, it, ok)
		}
	}
	if it, _, _ := s.store.Item("phone"); it.State != StateActive || it.Revision != 1 {
		t.Errorf("the phone, which nobody named, = %+v", it)
	}
	home, _, _ := s.store.Catalog("home")
	if !slices.Equal(home.Items, []string{"phone"}) || len(home.Edges) != 0 || home.Revision != 1 || home.UpdatedAt != 1700 {
		t.Errorf("home = %+v", home)
	}
	if c, _, _ := s.store.Catalog("carols"); len(c.Items) != 0 {
		t.Errorf("carol's catalogue still offers %v", c.Items)
	}
	for _, id := range []string{"bobs", "hidden"} {
		if c, _, _ := s.store.Catalog(id); !slices.Contains(c.Items, "vpn") || c.Revision != 0 {
			t.Errorf("%s, which alice may not change, was changed: %+v", id, c)
		}
	}
	if rec := as(t, s.HandlePublish, alice, "POST", "", "id", "home"); rec.Code != http.StatusCreated {
		t.Errorf("publishing after the withdrawal = %d (%s)", rec.Code, rec.Body)
	}

	// Again: nothing is left to do, and nothing is written.
	code, again, body := withdraw(t, s, alice, "POST", "vpn,laptop")
	if code != http.StatusOK || len(again.Products) != 0 || !slices.Equal(again.Already, []string{"laptop", "vpn"}) ||
		len(again.RemovedFrom) != 0 {
		t.Fatalf("second withdrawal = %d, %+v (%s)", code, again, body)
	}
	if it, _, _ := s.store.Item("vpn"); it.Revision != 2 {
		t.Errorf("withdrawing a withdrawn product advanced its revision to %d", it.Revision)
	}
}

// TestAWithdrawalIsRefusedWholeWhenOneProductIsNotTheCallers: all or nothing, so
// a list with one wrong entry withdraws none of the right ones.
func TestAWithdrawalIsRefusedWholeWhenOneProductIsNotTheCallers(t *testing.T) {
	s, alice := withdrawShop(t)
	for _, tc := range []struct {
		name, ids string
		by        *httpapi.Principal
		want      int
	}{
		{"no product named", "", alice, http.StatusBadRequest},
		{"only commas", ",,", alice, http.StatusBadRequest},
		{"an unknown product", "vpn,nirgends", alice, http.StatusNotFound},
		{"a product of a catalogue she only reads", "vpn,tablet", alice, http.StatusForbidden},
		{"a stranger, to whom it does not exist", "vpn", user("mallory"), http.StatusNotFound},
		{"nobody", "vpn", nil, http.StatusNotFound},
	} {
		for _, m := range []string{"GET", "POST"} {
			if code, _, body := withdraw(t, s, tc.by, m, tc.ids); code != tc.want {
				t.Errorf("%s %s = %d (%s), want %d", m, tc.name, code, body, tc.want)
			}
		}
	}
	if it, _, _ := s.store.Item("vpn"); it.State != StateActive {
		t.Errorf("a refused withdrawal withdrew the VPN")
	}
	if c, _, _ := s.store.Catalog("home"); len(c.Items) != 3 {
		t.Errorf("a refused withdrawal changed the catalogue: %v", c.Items)
	}
}

// TestAWithdrawalReportsAStoreItCannotRead.
func TestAWithdrawalReportsAStoreItCannotRead(t *testing.T) {
	s := brokenService(t)
	for _, m := range []string{"GET", "POST"} {
		if code, _, body := withdraw(t, s, nil, m, "vpn"); code != http.StatusInternalServerError {
			t.Errorf("%s = %d (%s), want 500", m, code, body)
		}
	}
}

// TestSavingAProductAsWithdrawnTakesItOutOfTheOffer: the single save is the other
// door to the same state, and it used to leave every catalogue that offered the
// product unable to publish. Withdrawn through the save, the product is taken out
// of the catalogues the caller may change, as the withdrawal of several does; a
// catalogue the caller may only read, or not see, is left alone.
func TestSavingAProductAsWithdrawnTakesItOutOfTheOffer(t *testing.T) {
	s, alice := withdrawShop(t)
	body := `{"id":"vpn","homeCatalog":"home","state":"withdrawn","texts":{"de":"vpn"},` +
		`"approval":{"kind":"none"},"provisionProcess":"prov","deprovisionProcess":"deprov"}`
	if rec := as(t, s.HandleSaveItem, alice, "POST", body); rec.Code != http.StatusOK {
		t.Fatalf("save = %d (%s)", rec.Code, rec.Body)
	}
	if it, _, _ := s.store.Item("vpn"); it.State != StateWithdrawn {
		t.Fatalf("the VPN = %+v, want withdrawn", it)
	}
	home, _, _ := s.store.Catalog("home")
	if slices.Contains(home.Items, "vpn") || len(home.Edges) != 1 || home.Revision != 1 {
		t.Errorf("home = items %v, edges %v, revision %d; want the VPN and its relation gone", home.Items, home.Edges, home.Revision)
	}
	if c, _, _ := s.store.Catalog("carols"); slices.Contains(c.Items, "vpn") {
		t.Errorf("carol's catalogue, which alice may change, still offers the VPN")
	}
	for _, id := range []string{"bobs", "hidden"} {
		if c, _, _ := s.store.Catalog(id); !slices.Contains(c.Items, "vpn") || c.Revision != 0 {
			t.Errorf("%s, which alice may not change, was changed: %+v", id, c)
		}
	}
	if rec := as(t, s.HandlePublish, alice, "POST", "", "id", "home"); rec.Code != http.StatusCreated {
		t.Errorf("publishing after the save = %d (%s)", rec.Code, rec.Body)
	}

	// Saving it again as withdrawn finds nothing to take out and changes no
	// catalogue; saving it active does not put it back.
	before, _, _ := s.store.Catalog("home")
	if rec := as(t, s.HandleSaveItem, alice, "POST", body); rec.Code != http.StatusOK {
		t.Fatalf("second save = %d (%s)", rec.Code, rec.Body)
	}
	if after, _, _ := s.store.Catalog("home"); after.Revision != before.Revision {
		t.Errorf("saving a withdrawn product again advanced the catalogue to revision %d", after.Revision)
	}
	active := strings.Replace(body, `"withdrawn"`, `"active"`, 1)
	if rec := as(t, s.HandleSaveItem, alice, "POST", active); rec.Code != http.StatusOK {
		t.Fatalf("reactivate = %d (%s)", rec.Code, rec.Body)
	}
	if c, _, _ := s.store.Catalog("home"); slices.Contains(c.Items, "vpn") {
		t.Errorf("reactivating the VPN offered it again; that is the maintainer's choice")
	}
}

// A draft saved for the first time as withdrawn is offered nowhere yet, and the
// save must not fail looking for offers.
func TestCreatingAProductAsWithdrawnChangesNoCatalogue(t *testing.T) {
	s, alice := withdrawShop(t)
	body := `{"id":"new","homeCatalog":"home","state":"withdrawn","texts":{"de":"neu"},"approval":{"kind":"none"}}`
	if rec := as(t, s.HandleSaveItem, alice, "POST", body); rec.Code != http.StatusOK {
		t.Fatalf("save = %d (%s)", rec.Code, rec.Body)
	}
	if c, _, _ := s.store.Catalog("home"); c.Revision != 0 {
		t.Errorf("creating a withdrawn product changed its home: %+v", c)
	}
}
