package state

import (
	"testing"

	"github.com/cockroachdb/pebble"

	"github.com/pblumer/atlas/model"
)

// One hold per position (ADR-draft-entitlement-per-position).
//
// The inventory used to key a hold by (principal, item), so the second of two
// Power Platform environments ordered on two orders replaced the first, and
// giving one of them back deleted the record of both. These tests state the
// shape that replaces it: a hold is (principal, item, order, variant), and ending
// one position leaves every other position of the same product standing.

func positionRow(principal, itemID, orderID, variantID string, since int64) *model.EntitlementValue {
	return &model.EntitlementValue{
		Principal: principal, ItemID: itemID, VariantID: variantID, OrderID: orderID,
		Since: since, Origin: model.OriginOrdered,
	}
}

func holdsOf(t *testing.T, s *Store, principal string) []model.EntitlementValue {
	t.Helper()
	var out []model.EntitlementValue
	if err := s.EntitlementsOf(principal, func(v *model.EntitlementValue) error {
		out = append(out, *v)
		return nil
	}); err != nil {
		t.Fatalf("EntitlementsOf: %v", err)
	}
	return out
}

// TestTheSameProductOnTwoOrdersIsTwoHolds is the defect this record fixes: the
// second grant must not replace the first.
func TestTheSameProductOnTwoOrdersIsTwoHolds(t *testing.T) {
	s := openStore(t)
	putHolds(t, s,
		positionRow("usr_ada", "pp-env", "ord_1", "", 1000),
		positionRow("usr_ada", "pp-env", "ord_2", "", 2000),
	)

	got := holdsOf(t, s, "usr_ada")
	if len(got) != 2 {
		t.Fatalf("ada holds %d positions of pp-env, want 2 — the second order replaced the first", len(got))
	}
	if got[0].OrderID != "ord_1" || got[1].OrderID != "ord_2" {
		t.Errorf("holds = %+v, want ord_1 then ord_2", got)
	}
	if n, err := s.EntitlementCount(); err != nil || n != 2 {
		t.Errorf("EntitlementCount = %d (err %v), want 2", n, err)
	}
}

// TestTwoVariantsOnOneOrderAreTwoHolds: within one order a position is told apart
// by its variant (ADR-0384), so a black and a silver phone on one order are two.
func TestTwoVariantsOnOneOrderAreTwoHolds(t *testing.T) {
	s := openStore(t)
	putHolds(t, s,
		positionRow("usr_ada", "phone", "ord_1", "black", 1000),
		positionRow("usr_ada", "phone", "ord_1", "silver", 1000),
	)
	if got := holdsOf(t, s, "usr_ada"); len(got) != 2 {
		t.Fatalf("ada holds %+v, want both phones", got)
	}
}

// TestGrantingThePositionAgainReplacesIt: a re-grant of the same position is still
// one hold with a new start, as it always was.
func TestGrantingThePositionAgainReplacesIt(t *testing.T) {
	s := openStore(t)
	putHolds(t, s, positionRow("usr_ada", "pp-env", "ord_1", "", 1000))
	putHolds(t, s, positionRow("usr_ada", "pp-env", "ord_1", "", 5000))
	got := holdsOf(t, s, "usr_ada")
	if len(got) != 1 || got[0].Since != 5000 {
		t.Errorf("holds = %+v, want one with the new start", got)
	}
}

// TestEndingOnePositionLeavesTheOther is the user-facing half: giving back one of
// two environments must not end the record of the one still in use.
func TestEndingOnePositionLeavesTheOther(t *testing.T) {
	s := openStore(t)
	putHolds(t, s,
		positionRow("usr_ada", "pp-env", "ord_1", "", 1000),
		positionRow("usr_ada", "pp-env", "ord_2", "", 2000),
	)

	tx := s.NewTransaction()
	row, err := tx.EndHoldRow("usr_ada", "pp-env", "ord_1", "", 9000, model.EndReturned, "usr_ada")
	if err != nil {
		t.Fatalf("EndHoldRow: %v", err)
	}
	if row == nil || row.OrderID != "ord_1" || row.Since != 1000 {
		t.Fatalf("row = %+v, want the hold of ord_1", row)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	_ = tx.Close()

	got := holdsOf(t, s, "usr_ada")
	if len(got) != 1 || got[0].OrderID != "ord_2" {
		t.Errorf("after returning ord_1, ada holds %+v, want only ord_2", got)
	}
	if ended := endedOf(t, s, "usr_ada"); len(ended) != 1 || ended[0].OrderID != "ord_1" {
		t.Errorf("history = %+v, want one row for ord_1", ended)
	}
}

// TestEndingAPositionNobodyHeldWritesNothing keeps the documented no-op.
func TestEndingAPositionNobodyHeldWritesNothing(t *testing.T) {
	s := openStore(t)
	putHolds(t, s, positionRow("usr_ada", "pp-env", "ord_2", "", 2000))

	tx := s.NewTransaction()
	row, err := tx.EndHoldRow("usr_ada", "pp-env", "ord_1", "", 9000, model.EndReturned, "")
	if err != nil || row != nil {
		t.Fatalf("EndHoldRow of an absent position = %+v, %v; want nil, nil", row, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	_ = tx.Close()
	if got := holdsOf(t, s, "usr_ada"); len(got) != 1 {
		t.Errorf("an absent position's end touched another: %+v", got)
	}
}

// TestEndingTheWholeProductEndsEveryPositionAndNoOtherProduct is what a revocation
// that names no position means — the only kind written before this record — and
// two rows ending in the same nanosecond must both survive in the history.
func TestEndingTheWholeProductEndsEveryPositionAndNoOtherProduct(t *testing.T) {
	s := openStore(t)
	putHolds(t, s,
		positionRow("usr_ada", "vpn", "ord_1", "", 1000),
		positionRow("usr_ada", "vpn", "ord_2", "", 2000),
		positionRow("usr_ada", "vpn-admin", "ord_3", "", 3000),
	)

	tx := s.NewTransaction()
	rows, err := tx.EndEntitlementRows("usr_ada", "vpn", 9000, model.EndCorrected, "usr_ops")
	if err != nil {
		t.Fatalf("EndEntitlementRows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("ended %d rows, want both positions of vpn", len(rows))
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	_ = tx.Close()

	got := holdsOf(t, s, "usr_ada")
	if len(got) != 1 || got[0].ItemID != "vpn-admin" {
		t.Errorf("after ending vpn, ada holds %+v, want only vpn-admin — an item id that "+
			"prefixes another must not take the other with it", got)
	}
	if ended := endedOf(t, s, "usr_ada"); len(ended) != 2 {
		t.Errorf("history = %+v, want two rows: two holds ending in one nanosecond are two facts", ended)
	}
}

// TestEntitlementAnswersTheBestKnowledgeOfAProduct: "does this person hold this"
// is still asked per product, and where several positions answer it, the one
// Atlas watched happen outranks a legacy load's.
func TestEntitlementAnswersTheBestKnowledgeOfAProduct(t *testing.T) {
	s := openStore(t)
	legacy := positionRow("usr_ada", "vpn", "", "", 500)
	legacy.Origin = model.OriginLegacy
	putHolds(t, s, legacy, positionRow("usr_ada", "vpn", "ord_9", "", 1000),
		positionRow("usr_ada", "vpn-admin", "ord_3", "", 3000))

	v, ok, err := s.Entitlement("usr_ada", "vpn")
	if err != nil || !ok {
		t.Fatalf("Entitlement = %v, %v; want a hold", ok, err)
	}
	if v.Origin != model.OriginOrdered || v.OrderID != "ord_9" {
		t.Errorf("Entitlement = %+v, want the ordered hold over the legacy one", v)
	}
	if _, ok, err := s.Entitlement("usr_ada", "vp"); err != nil || ok {
		t.Errorf("a prefix of an item id answered as held (ok=%v err=%v)", ok, err)
	}
}

// TestAStoreKeyedByProductIsMigratedOnOpen: a store written before this record
// holds keys without a position. Opening it rewrites each to its position key
// once, from the value it carries, and a second open changes nothing.
func TestAStoreKeyedByProductIsMigratedOnOpen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	old := positionRow("usr_ada", "pp-env", "ord_2", "dev", 2000)
	other := positionRow("usr_bob", "vpn", "", "", 100)
	other.Origin = model.OriginLegacy
	b := s.db.NewBatch()
	for _, v := range []*model.EntitlementValue{old, other} {
		raw := model.AppendValue(nil, v)
		legacyKey := append(entitlementPrefix(v.Principal), v.ItemID...)
		if err := b.Set(legacyKey, raw, nil); err != nil {
			t.Fatalf("Set: %v", err)
		}
	}
	// As a store written before this record: no marker.
	if err := b.Delete(keyMeta(metaEntitlementPositionsV1), nil); err != nil {
		t.Fatalf("Delete marker: %v", err)
	}
	if err := b.Commit(pebble.Sync); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	_ = s.Close()

	for round := 1; round <= 2; round++ {
		s, err = Open(dir)
		if err != nil {
			t.Fatalf("Open (round %d): %v", round, err)
		}
		if n, err := s.EntitlementCount(); err != nil || n != 2 {
			t.Errorf("round %d: %d holds (err %v), want 2 — the migration lost or duplicated one", round, n, err)
		}
		if _, ok, err := getCopy(s.db, append(entitlementPrefix("usr_ada"), "pp-env"...)); err != nil || ok {
			t.Errorf("round %d: the product-keyed row is still there (ok=%v err=%v)", round, ok, err)
		}
		tx := s.NewTransaction()
		row, err := tx.EndHoldRow("usr_ada", "pp-env", "ord_2", "dev", 9000, model.EndReturned, "")
		if err != nil {
			t.Fatalf("EndHoldRow: %v", err)
		}
		_ = tx.Close() // not committed: the next round reads the migrated store again
		if row == nil || row.Since != 2000 {
			t.Errorf("round %d: the migrated hold is not addressable by its position (row %+v)", round, row)
		}
		if v, ok, err := s.Entitlement("usr_bob", "vpn"); err != nil || !ok || v.Origin != model.OriginLegacy {
			t.Errorf("round %d: bob's legacy hold = %+v, %v, %v", round, v, ok, err)
		}
		_ = s.Close()
	}
}

// TestADamagedHoldIsAnErrorNotAnAbsence: a hold whose value cannot be decoded is
// damage, and every read and end of that item's positions says so rather than
// answering "nothing held" — which would let a weaker source write beside it, or
// leave a return reporting success over a record it never closed. Opening a store
// whose product-keyed rows include one is refused for the same reason: the
// migration cannot compute a position for what it cannot read.
func TestADamagedHoldIsAnErrorNotAnAbsence(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := s.db.Set(keyEntitlement("usr_ada", "vpn", "ord_1", ""), []byte{0x01}, pebble.Sync); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, _, err := s.Entitlement("usr_ada", "vpn"); err == nil {
		t.Error("Entitlement over a damaged hold: err = nil, want a decode error")
	}
	tx := s.NewTransaction()
	if _, err := tx.EndEntitlementRows("usr_ada", "vpn", 9000, model.EndCorrected, ""); err == nil {
		t.Error("EndEntitlementRows over a damaged hold: err = nil, want a decode error")
	}
	if _, err := tx.EndHoldRow("usr_ada", "vpn", "ord_1", "", 9000, model.EndReturned, ""); err == nil {
		t.Error("EndHoldRow over a damaged hold: err = nil, want a decode error")
	}
	_ = tx.Close()

	// As a store written before positions: no marker, and the damaged row among
	// the ones the migration has to read.
	if err := s.db.Delete(keyMeta(metaEntitlementPositionsV1), pebble.Sync); err != nil {
		t.Fatalf("Delete marker: %v", err)
	}
	_ = s.Close()
	if s, err := Open(dir); err == nil {
		_ = s.Close()
		t.Error("a store with a damaged hold opened as though it had migrated")
	}
}
