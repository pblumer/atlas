package api

import (
	"errors"
	"testing"

	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// One hold per position, at the callers that end or address holds
// (ADR-draft-entitlement-per-position). Each of them used to name a product, which
// was right while a person could hold a product once and is wrong now that two
// orders give two holds.

func twoEnvironments(t *testing.T, srv *Server) {
	t.Helper()
	conflictsPathsGrant(t, srv,
		model.EntitlementValue{Principal: "usr_ada", ItemID: "pp-env", OrderID: "ord_1",
			Since: 1000, Origin: model.OriginOrdered},
		model.EntitlementValue{Principal: "usr_ada", ItemID: "pp-env", OrderID: "ord_2",
			Since: 2000, Origin: model.OriginOrdered},
		model.EntitlementValue{Principal: "usr_ada", ItemID: "mail", OrderID: "ord_3",
			Since: 3000, Origin: model.OriginOrdered},
	)
}

func adaHolds(t *testing.T, srv *Server) []model.EntitlementValue {
	t.Helper()
	var out []model.EntitlementValue
	if err := srv.readOffLoop(func(rv *state.ReadView, _ defIndex) error {
		return rv.EntitlementsOf("usr_ada", func(v *model.EntitlementValue) error {
			out = append(out, *v)
			return nil
		})
	}); err != nil {
		t.Fatalf("read: %v", err)
	}
	return out
}

func adaEnded(t *testing.T, srv *Server) []model.EntitlementHistoryValue {
	t.Helper()
	var out []model.EntitlementHistoryValue
	if err := srv.readOffLoop(func(rv *state.ReadView, _ defIndex) error {
		return rv.EntitlementHistoryOf("usr_ada", func(v *model.EntitlementHistoryValue) error {
			out = append(out, *v)
			return nil
		})
	}); err != nil {
		t.Fatalf("read history: %v", err)
	}
	return out
}

// TestACorrectionEndsEveryPositionOfTheProduct: reconciliation found the target
// system has no such right at all, so every position Atlas claims of it ends —
// each as its own row, and nothing of another product.
func TestACorrectionEndsEveryPositionOfTheProduct(t *testing.T) {
	srv := newServerWithOptions(t)
	twoEnvironments(t, srv)

	if err := srv.correctHolds("usr_ada", "pp-env", 9000, "usr_ops"); err != nil {
		t.Fatalf("correctHolds: %v", err)
	}
	if held := adaHolds(t, srv); len(held) != 1 || held[0].ItemID != "mail" {
		t.Errorf("ada holds %+v after the correction, want only mail", held)
	}
	ended := adaEnded(t, srv)
	if len(ended) != 2 {
		t.Fatalf("history = %+v, want a row per position", ended)
	}
	for _, r := range ended {
		if r.EndedReason != model.EndCorrected || r.EndedBy != "usr_ops" {
			t.Errorf("row %+v, want corrected by usr_ops", r)
		}
	}
}

// TestPurgingAnOrderEndsOnlyItsPositions: a catalogue purge that takes an order
// with it ends the holds that order granted, and not the same product held
// through another order.
func TestPurgingAnOrderEndsOnlyItsPositions(t *testing.T) {
	srv := newServerWithOptions(t)
	twoEnvironments(t, srv)

	w := purgeWork{holds: []purgeHold{{principal: "usr_ada", item: "pp-env", order: "ord_1"}}}
	if err := srv.stopPurgedWork(w, "usr_ops", 9000); err != nil {
		t.Fatalf("stopPurgedWork: %v", err)
	}
	held := adaHolds(t, srv)
	if len(held) != 2 {
		t.Fatalf("ada holds %+v, want ord_2's environment and mail", held)
	}
	for _, v := range held {
		if v.OrderID == "ord_1" {
			t.Errorf("the purged order's hold is still live: %+v", v)
		}
	}
}

// TestARecertificationRowIsOnePosition: two environments are two questions, with
// two row ids, and the right a decision acts on is the row's own position.
func TestARecertificationRowIsOnePosition(t *testing.T) {
	if rowID("cmp", "usr_ada", "pp-env", "", "ord_1") == rowID("cmp", "usr_ada", "pp-env", "", "ord_2") {
		t.Fatal("two positions of one product share a recertification row id")
	}
	srv := newServerWithOptions(t)
	twoEnvironments(t, srv)

	held, ok, err := srv.heldRight("usr_ada", "pp-env", "ord_1", "")
	if err != nil || !ok || held.OrderID != "ord_1" || held.Since != 1000 {
		t.Errorf("heldRight(ord_1) = %+v, %v, %v; want the hold of ord_1", held, ok, err)
	}
	if _, ok, err := srv.heldRight("usr_ada", "pp-env", "ord_9", ""); err != nil || ok {
		t.Errorf("heldRight of a position nobody holds = %v, %v; want not held", ok, err)
	}
}

// TestACommandByPersonRefusesAnAmbiguousProduct: a process that addresses what a
// person holds by product cannot tell two environments apart, and must not pick
// one — the refusal ResolveLine gives an order carrying two positions of a
// product (ADR-0384).
func TestACommandByPersonRefusesAnAmbiguousProduct(t *testing.T) {
	srv := newServerWithOptions(t)
	twoEnvironments(t, srv)

	_, _, _, err := srv.heldPosition("usr_ada", "pp-env")
	var refused *commandRefused
	if !errors.As(err, &refused) {
		t.Fatalf("heldPosition of a product held twice = %v, want a refusal", err)
	}
	orderID, position, held, err := srv.heldPosition("usr_ada", "mail")
	if err != nil || !held || orderID != "ord_3" || position != "mail" {
		t.Errorf("heldPosition(mail) = %q %q %v %v, want ord_3/mail", orderID, position, held, err)
	}
}
