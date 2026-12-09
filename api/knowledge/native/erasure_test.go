package native

import (
	"context"
	"errors"
	"testing"
)

// TestPlainDigestIsTheStoresDigest: what a writer digests before enciphering is what
// the store would have computed for the plaintext statement.
func TestPlainDigestIsTheStoresDigest(t *testing.T) {
	a := Assertion{Subject: "policy:p", Predicate: "hr.contact", Literal: true, LiteralType: "string", Object: "Ida", ValidTo: OpenValidTo}
	if a.PlainDigest() != a.computeDigest() || a.PlainDigest() == "" {
		t.Fatal("PlainDigest is not the store's digest")
	}
	b := a
	b.Object = "Jon"
	if b.PlainDigest() == a.PlainDigest() {
		t.Fatal("two values digest the same")
	}
}

const (
	pPolicy  = "policy:01a25acc-37fa-7498-88b4-6ce91c2deb54"
	pProcess = "process:orders/Approve"
)

func pEdge(supersedes ID, key string) Assertion {
	return Assertion{Subject: pPolicy, Predicate: "governs", Object: pProcess, Qualifiers: map[string]string{"article": "7"},
		ValidTo: OpenValidTo, Supersedes: supersedes, By: "u", Provenance: ProvenanceAsserted, IdempotencyKey: key}
}

func pMust(t *testing.T, s *Store, a Assertion) Assertion {
	t.Helper()
	res, err := s.Write(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	return res.Assertion
}

// A purged statement is a tombstone: its content is gone, from its record and from
// the object index, and everything that points at it still resolves.
func TestPurgeLeavesATombstoneThatStillResolves(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := pMust(t, s, pEdge(ID{}, "k-old"))
	cur := pMust(t, s, pEdge(old.ID, ""))
	lit := pMust(t, s, Assertion{Subject: pPolicy, Predicate: "label", Literal: true, LiteralType: "string", Object: "Four eyes", ValidTo: OpenValidTo, By: "u", Provenance: ProvenanceAsserted})
	rej := pMust(t, s, Assertion{Subject: pPolicy, Predicate: "label", Literal: true, LiteralType: "string", Object: "Two eyes", ValidTo: OpenValidTo, By: "u", Provenance: ProvenanceHypothesized})
	verdict, err := s.RecordVerification(ctx, VerificationWrite{AssertionID: rej.ID, Verdict: VerificationRejected, By: "v"})
	if err != nil {
		t.Fatal(err)
	}

	// When each left the live statements.
	old, _, _ = s.Get(old.ID)
	if at, ok, err := s.RetiredAt(old); err != nil || !ok || at != cur.RecordedAt {
		t.Fatalf("superseded: %d %v %v, want %d", at, ok, err, cur.RecordedAt)
	}
	rej, _, _ = s.Get(rej.ID)
	if at, ok, err := s.RetiredAt(rej); err != nil || !ok || at != verdict.Record.RecordedAt {
		t.Fatalf("rejected: %d %v %v", at, ok, err)
	}
	for _, live := range []Assertion{cur, lit} {
		if _, ok, err := s.RetiredAt(live); ok || err != nil {
			t.Fatalf("live %s retired: %v %v", live.Object, ok, err)
		}
	}

	n, err := s.Purge(ctx, []ID{old.ID, rej.ID, {9}, old.ID})
	if err != nil || n != 2 {
		t.Fatalf("purge: %d %v", n, err)
	}
	got, _, _ := s.Get(old.ID)
	if !got.Purged() || got.Qualifiers != nil || got.ContentDigest != "" || got.Subject != pPolicy || got.Predicate != "governs" ||
		got.Verification != VerificationSuperseded || got.By != "u" {
		t.Fatalf("tombstone: %+v", got)
	}
	if ids, _ := s.ByPredicateObject("governs", pProcess); len(ids) != 1 || ids[0] != cur.ID {
		t.Fatalf("object index: %v", ids)
	}
	if chain, err := s.Chain(cur.ID); err != nil || len(chain) != 2 {
		t.Fatalf("chain: %v %v", chain, err)
	}
	if h, _ := s.Verifications(rej.ID); len(h) != 1 {
		t.Fatalf("verification history: %v", h)
	}
	// The first write's key still answers it.
	again, err := s.Write(ctx, pEdge(ID{}, "k-old"))
	if err != nil || again.Created || again.Assertion.ID != old.ID {
		t.Fatalf("retry: %+v %v", again, err)
	}
	if n, err := s.Purge(ctx, []ID{old.ID}); n != 0 || err != nil {
		t.Fatalf("purge twice: %d %v", n, err)
	}
	if n, err := s.Purge(ctx, nil); n != 0 || err != nil {
		t.Fatalf("purge nothing: %d %v", n, err)
	}
}

// What the store fails to read or write during a purge is an error, and nothing of
// that purge is written.
func TestPurgeFailsWhole(t *testing.T) {
	ctx := context.Background()
	s, db := openFakeStore(t)
	a := pMust(t, s, pEdge(ID{}, ""))

	db.batchDeleteErr = errors.New("delete refused")
	if _, err := s.Purge(ctx, []ID{a.ID}); err == nil {
		t.Fatal("a failed delete purged")
	}
	db.batchDeleteErr = nil
	db.batchSetOnKey = string(keyRecord(a.ID))
	if _, err := s.Purge(ctx, []ID{a.ID}); err == nil {
		t.Fatal("a failed record write purged")
	}
	db.batchSetOnKey = ""
	if got, _, _ := s.Get(a.ID); got.Purged() {
		t.Fatal("a failed purge left a tombstone")
	}
	db.getErrFamily = familyRecord
	if _, err := s.Purge(ctx, []ID{a.ID}); err == nil {
		t.Fatal("an unreadable record purged")
	}
	db.getErrFamily = 0
	db.compactErr = errors.New("compact refused")
	if n, err := s.Purge(ctx, []ID{a.ID}); n != 1 || err == nil {
		t.Fatalf("compaction: %d %v", n, err)
	}
	if db.compactions.Load() == 0 {
		t.Fatal("no compaction")
	}
}

// RetiredAt answers an error it reads, and nothing for a superseded statement whose
// successor it cannot find.
func TestRetiredAtReadErrors(t *testing.T) {
	s, db := openFakeStore(t)
	sup := Assertion{ID: ID{1}, Verification: VerificationSuperseded}
	if _, ok, err := s.RetiredAt(sup); ok || err != nil {
		t.Fatalf("no successor: %v %v", ok, err)
	}
	db.data[string(keySuperseded(sup.ID))] = make([]byte, 16)
	if _, ok, err := s.RetiredAt(sup); ok || err != nil {
		t.Fatalf("successor unknown: %v %v", ok, err)
	}
	db.getErrFamily = familySuperseded
	if _, _, err := s.RetiredAt(sup); err == nil {
		t.Fatal("successor read error")
	}
	db.getErrFamily = 0
	db.iterErr = errors.New("iter refused")
	if _, _, err := s.RetiredAt(Assertion{Verification: VerificationRejected}); err == nil {
		t.Fatal("history read error")
	}
	db.iterErr = nil
	if _, ok, err := s.RetiredAt(Assertion{Verification: VerificationRejected}); ok || err != nil {
		t.Fatalf("rejected without a rejection: %v %v", ok, err)
	}
}
