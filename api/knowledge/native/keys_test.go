package native

import (
	"bytes"
	"errors"
	"testing"
)

func TestKeyFamiliesAndPartitionSeam(t *testing.T) {
	id, err := NewID()
	if err != nil {
		t.Fatalf("NewID: %v", err)
	}
	aid, err := NewID()
	if err != nil {
		t.Fatalf("NewID: %v", err)
	}

	// ADR-0588 §5: subject-led secondary families except predicate+object.
	ks := keySubject("capability:pol-p1", id)
	if !bytes.HasPrefix(ks, prefixSubject("capability:pol-p1")) {
		t.Fatalf("keySubject %x does not start with prefixSubject", ks)
	}
	if got := extractTrailingID(ks); got != id {
		t.Fatalf("extractTrailingID(keySubject) = %s, want %s", got, id)
	}

	kv := keyValid("capability:pol-p1", "governs", id)
	if !bytes.HasPrefix(kv, prefixValid("capability:pol-p1", "governs")) {
		t.Fatalf("keyValid %x does not start with prefixValid", kv)
	}
	if got := extractTrailingID(kv); got != id {
		t.Fatalf("extractTrailingID(keyValid) = %s, want %s", got, id)
	}

	ko := keyPredicateObject("governs", "capability:c1", id)
	if !bytes.HasPrefix(ko, prefixPredicateObject("governs", "capability:c1")) {
		t.Fatalf("keyPredicateObject %x does not start with prefixPredicateObject", ko)
	}
	if got := extractTrailingID(ko); got != id {
		t.Fatalf("extractTrailingID(keyPredicateObject) = %s, want %s", got, id)
	}

	ka := keyRecord(id)
	if !bytes.HasPrefix(ka, prefixAllRecords()) {
		t.Fatalf("keyRecord %x does not start with prefixAllRecords", ka)
	}

	kx := keySuperseded(id)
	if kx[0] != familySuperseded || len(kx) != 18 {
		t.Fatalf("unexpected keySuperseded: %x", kx)
	}

	kr := keyVerification(aid, id)
	if !bytes.HasPrefix(kr, prefixVerifications(aid)) {
		t.Fatalf("keyVerification %x does not start with prefixVerifications", kr)
	}

	kk := keyIdempotency(idempScopeAssertion, "req-1")
	if kk[0] != familyIdempotency || kk[2] != idempScopeAssertion {
		t.Fatalf("unexpected keyIdempotency: %x", kk)
	}

	ki := keySourceItem("source:file/123", "row-1")
	if ki[0] != familySourceItem {
		t.Fatalf("unexpected keySourceItem: %x", ki)
	}

	km := keyMeta(metaLastRecordedAt)
	if km[0] != familyMeta {
		t.Fatalf("unexpected keyMeta: %x", km)
	}
}

func TestPrefixUpperBound(t *testing.T) {
	if got := prefixUpperBound([]byte{'s', 0x00, 'a'}); !bytes.Equal(got, []byte{'s', 0x00, 'b'}) {
		t.Fatalf("prefixUpperBound simple = %x", got)
	}
	if got := prefixUpperBound([]byte{'s', 0xff}); !bytes.Equal(got, []byte{'t', 0x00}) {
		t.Fatalf("prefixUpperBound carry = %x", got)
	}
	if got := prefixUpperBound([]byte{0xff, 0xff}); got != nil {
		t.Fatalf("prefixUpperBound all 0xff = %x, want nil", got)
	}
}

func TestValidIntervalEncoding(t *testing.T) {
	enc := encodeValidInterval(-100, OpenValidTo)
	from, to, err := decodeValidInterval(enc[:])
	if err != nil {
		t.Fatalf("decodeValidInterval: %v", err)
	}
	if from != -100 || to != OpenValidTo {
		t.Fatalf("decoded interval = [%d, %d), want [-100, %d)", from, to, OpenValidTo)
	}
	if _, _, err := decodeValidInterval([]byte{1, 2, 3}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("short interval err = %v, want ErrCorrupt", err)
	}
}

func TestIdempotencyValueRoundTripAndCorrupt(t *testing.T) {
	id, _ := NewID()
	val := encodeIdempotencyValue("abc123", id)
	dig, gotID, err := decodeIdempotencyValue(val)
	if err != nil {
		t.Fatalf("decodeIdempotencyValue: %v", err)
	}
	if dig != "abc123" || gotID != id {
		t.Fatalf("got (%q, %s), want (abc123, %s)", dig, gotID, id)
	}
	if _, _, err := decodeIdempotencyValue([]byte{0x01}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("short idemp value err = %v, want ErrCorrupt", err)
	}
	// Claimed length exceeds slice length (short and >=18 bytes).
	bad := []byte{0x00, 0x20, 'a', 'b'}
	if _, _, err := decodeIdempotencyValue(bad); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("mismatched idemp value err = %v, want ErrCorrupt", err)
	}
	bad18 := make([]byte, 18)
	bad18[1] = 5
	if _, _, err := decodeIdempotencyValue(bad18); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("mismatched 18-byte idemp value err = %v, want ErrCorrupt", err)
	}
}
