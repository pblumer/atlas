package engine_test

import (
	"testing"

	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// One hold per position, through the log (ADR-draft-entitlement-per-position).
//
// The state package holds the key; these hold the fold to it: a revocation that
// names a position ends that position and no other, one that names none ends the
// product as every revocation written before positions did, and both rebuild
// identically from the log.

func liveHolds(t *testing.T, store *state.Store, principal string) []model.EntitlementValue {
	t.Helper()
	var out []model.EntitlementValue
	if err := store.EntitlementsOf(principal, func(v *model.EntitlementValue) error {
		out = append(out, *v)
		return nil
	}); err != nil {
		t.Fatalf("EntitlementsOf: %v", err)
	}
	return out
}

func grantTwoEnvironments(p *engine.Processor) {
	for i, ord := range []string{"ord_1", "ord_2"} {
		p.GrantEntitlement(model.EntitlementValue{
			Principal: "usr_ada", ItemID: "pp-env", OrderID: ord,
			Since: int64(1000 * (i + 1)), Origin: model.OriginOrdered,
		})
	}
}

// TestGivingBackOnePositionLeavesTheOtherAcrossRecovery is the user's case: two
// environments, one given back, one still in use — live and after replay.
func TestGivingBackOnePositionLeavesTheOtherAcrossRecovery(t *testing.T) {
	dir := t.TempDir()
	h1 := openHarness(t, dir)
	p1 := engine.New(1, h1.log, h1.store, &manualClock{})
	if err := p1.Recover(); err != nil {
		t.Fatalf("Recover 1: %v", err)
	}
	grantTwoEnvironments(p1)
	p1.RevokeHold("usr_ada", "pp-env", "ord_1", "", 9000, model.EndReturned, "usr_ada")
	if err := p1.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	check := func(store *state.Store, when string) {
		t.Helper()
		live := liveHolds(t, store, "usr_ada")
		if len(live) != 1 || live[0].OrderID != "ord_2" {
			t.Errorf("%s: ada holds %+v, want only the environment of ord_2", when, live)
		}
		ended := endedBy(t, store, "usr_ada")
		if len(ended) != 1 || ended[0].OrderID != "ord_1" || ended[0].Since != 1000 {
			t.Errorf("%s: history = %+v, want the hold of ord_1", when, ended)
		}
		if len(ended) == 1 && ended[0].Exact {
			t.Errorf("%s: a stored row carries the revocation's marker", when)
		}
	}
	check(h1.store, "live")
	h1.close(t)

	h2 := openHarness(t, dir)
	defer h2.close(t)
	p2 := engine.New(1, h2.log, h2.store, &manualClock{})
	if err := p2.Recover(); err != nil {
		t.Fatalf("Recover 2: %v", err)
	}
	check(h2.store, "after replay")
}

// TestARevocationNamingNoPositionEndsTheWholeProduct: what every revocation meant
// before positions were keyed, and what a replay of one must still do.
func TestARevocationNamingNoPositionEndsTheWholeProduct(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p := engine.New(1, h.log, h.store, &manualClock{})
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	grantTwoEnvironments(p)
	p.GrantEntitlement(model.EntitlementValue{Principal: "usr_ada", ItemID: "pp-env-admin", Since: 1})
	p.RevokeEntitlement("usr_ada", "pp-env", 9000, model.EndCorrected, "usr_ops")
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	live := liveHolds(t, h.store, "usr_ada")
	if len(live) != 1 || live[0].ItemID != "pp-env-admin" {
		t.Errorf("ada holds %+v, want only pp-env-admin", live)
	}
	if ended := endedBy(t, h.store, "usr_ada"); len(ended) != 2 {
		t.Errorf("history = %+v, want a row per position ended", ended)
	}
}

// TestGivingBackAPositionNobodyHoldsChangesNothing keeps the documented no-op: a
// return of ord_1 after the record of it is gone must not end ord_2.
func TestGivingBackAPositionNobodyHoldsChangesNothing(t *testing.T) {
	h := openHarness(t, t.TempDir())
	defer h.close(t)
	p := engine.New(1, h.log, h.store, &manualClock{})
	if err := p.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	p.GrantEntitlement(model.EntitlementValue{
		Principal: "usr_ada", ItemID: "pp-env", OrderID: "ord_2", Since: 2000,
	})
	p.RevokeHold("usr_ada", "pp-env", "ord_1", "", 9000, model.EndReturned, "usr_ada")
	if err := p.RunUntilIdle(); err != nil {
		t.Fatalf("RunUntilIdle: %v", err)
	}
	if live := liveHolds(t, h.store, "usr_ada"); len(live) != 1 {
		t.Errorf("ada holds %+v, want ord_2 untouched", live)
	}
	if ended := endedBy(t, h.store, "usr_ada"); len(ended) != 0 {
		t.Errorf("history = %+v, want nothing for a position nobody held", ended)
	}
}
