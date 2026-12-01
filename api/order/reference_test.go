package order

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/catalog"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/runloop"
)

// A reference (ADR-0569) is obtained in another portal and is never ordered here.
// The shop opens it instead of offering a basket, and the order holds the same rule,
// so a caller of the API cannot place what the shop would never put in a basket.

// serviceWithAReference builds an order service whose release carries, beside the
// ordinary test products, the reference "handy".
func serviceWithAReference(t *testing.T) *Service {
	t.Helper()
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	quit := make(chan struct{})
	loop := runloop.New(quit)
	go loop.Run()
	t.Cleanup(func() { close(quit) })

	rel := testRelease(t)
	rel.Items = append(rel.Items, catalog.Item{
		ID: "handy", Kind: catalog.ItemReference, State: catalog.StateActive,
		Texts:     map[string]string{"de": "Mobiltelefon"},
		Approval:  catalog.Approval{Kind: catalog.KindNone},
		Reference: &catalog.Reference{URL: "https://portal.example.org/handy"},
	})
	return New(loop, store, func() int64 { return at("2026-12-01T08:00:00Z") },
		func(id string) (catalog.Release, bool, error) {
			if id != rel.ID {
				return catalog.Release{}, false, nil
			}
			return rel, true, nil
		},
		func(p *httpapi.Principal, catalogID string) (bool, error) { return true, nil },
		inAnyGroup, mayOrderForAnyone,
		func(message, orderID string, vars map[string]string) error { return nil },
		func() string { return "https://atlas.example.ch" },
		func() string { return "http://atlas.test" },
		ignoreGrant, ignoreRevoke, holdsNothing)
}

func TestAReferenceIsNeverOrdered(t *testing.T) {
	s := serviceWithAReference(t)
	for _, body := range []string{
		`{"releaseId":"rel_1","items":["handy"]}`,
		// Beside an orderable product it is still refused, and the order is refused
		// whole: a basket that silently dropped a line would not be what was asked.
		`{"releaseId":"rel_1","items":["account","handy"]}`,
	} {
		refused := do(t, s.HandlePlace, someone("usr_1"), "POST", body)
		if refused.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d (%s), want 400", body, refused.Code, refused.Body)
		}
		if got := refused.Body.String(); !strings.Contains(got, "handy is a reference to another portal") {
			t.Errorf("the refusal does not say what the item is: %s", got)
		}
	}
	listed := do(t, s.HandleList, someone("usr_1"), "GET", "")
	if strings.Contains(listed.Body.String(), "\"releaseId\"") {
		t.Errorf("a refused order was stored: %s", listed.Body)
	}
}

func TestAReleaseWithAReferenceStillOrdersItsProducts(t *testing.T) {
	s := serviceWithAReference(t)
	placed := do(t, s.HandlePlace, someone("usr_1"), "POST", `{"releaseId":"rel_1","items":["account"]}`)
	if placed.Code != http.StatusCreated {
		t.Fatalf("ordering a product beside a reference = %d (%s), want 201", placed.Code, placed.Body)
	}
}

func TestReferenceInNamesOnlyAReference(t *testing.T) {
	rel := catalog.Release{Items: []catalog.Item{
		{ID: "laptop"}, {ID: "handy", Kind: catalog.ItemReference},
	}}
	if got := referenceIn(rel, []string{"laptop"}); got != "" {
		t.Errorf("an orderable product was refused as a reference: %s", got)
	}
	if got := referenceIn(rel, []string{"laptop", "handy"}); !strings.HasPrefix(got, "handy ") {
		t.Errorf("referenceIn = %q, want a refusal naming handy", got)
	}
}
