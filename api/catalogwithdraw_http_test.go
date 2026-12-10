package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// Withdrawing several products at once through the whole stack
// (ADR-draft-withdraw-several-products): the routes are mounted, a product
// manager reaches them and a customer does not, and an order placed before the
// withdrawal still resolves through the product it names.
func TestWithdrawingSeveralProductsThroughTheAPI(t *testing.T) {
	sh := aShopToPurge(t)
	placed := sh.order(t, "vpn")

	for _, m := range []string{"GET", "POST"} {
		if code, body := cReq(t, sh.alice, sh.ts, m, "/api/v1/catalog-products/withdrawal?ids=vpn,laptop", ""); code != http.StatusForbidden {
			t.Errorf("a customer %s = %d (%s), want 403", m, code, body)
		}
	}
	code, body := cReq(t, sh.admin, sh.ts, "GET", "/api/v1/catalog-products/withdrawal?ids=vpn,laptop", "")
	if code != http.StatusOK || !strings.Contains(string(body), `"done":false`) || !strings.Contains(string(body), sh.rel) {
		t.Fatalf("preview = %d (%s), want the plan naming the published release", code, body)
	}

	code, body = cReq(t, sh.admin, sh.ts, "POST", "/api/v1/catalog-products/withdrawal?ids=vpn,laptop", "")
	if code != http.StatusOK || !strings.Contains(string(body), `"done":true`) {
		t.Fatalf("withdraw = %d (%s)", code, body)
	}
	code, body = cReq(t, sh.admin, sh.ts, "GET", "/api/v1/catalog-products", "")
	var items []struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &items) != nil {
		t.Fatalf("products = %d (%s)", code, body)
	}
	states := map[string]string{}
	for _, it := range items {
		states[it.ID] = it.State
	}
	if states["vpn"] != "withdrawn" || states["laptop"] != "withdrawn" {
		t.Errorf("states = %v, want both withdrawn and kept", states)
	}
	code, body = cReq(t, sh.admin, sh.ts, "GET", "/api/v1/catalogs/"+sh.cat, "")
	var cat struct {
		Items []string `json:"items"`
	}
	if code != http.StatusOK || json.Unmarshal(body, &cat) != nil || slices.Contains(cat.Items, "vpn") || slices.Contains(cat.Items, "laptop") {
		t.Errorf("the catalogue = %d and still offers them: %s", code, body)
	}
	if code, b := cReq(t, sh.admin, sh.ts, "GET", "/api/v1/orders/"+placed, ""); code != http.StatusOK {
		t.Errorf("the order placed before the withdrawal = %d (%s), want it kept", code, b)
	}
}
