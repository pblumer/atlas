package native

import (
	"bytes"
	"errors"
	"testing"

	"github.com/google/uuid"
)

func TestNewIDMonotonicAndRoundTrip(t *testing.T) {
	var prev ID
	for i := 0; i < 64; i++ {
		id, err := NewID()
		if err != nil {
			t.Fatalf("NewID(%d): %v", i, err)
		}
		if id.IsZero() {
			t.Fatalf("NewID(%d) returned zero ID", i)
		}
		// UUIDv7 version nibble is 7.
		if got := id[6] >> 4; got != 7 {
			t.Fatalf("NewID(%d) version = %d, want 7", i, got)
		}
		if i > 0 && bytes.Compare(prev[:], id[:]) >= 0 {
			t.Fatalf("NewID not strictly increasing at %d: %s >= %s", i, prev, id)
		}
		parsed, err := ParseID(id.String())
		if err != nil {
			t.Fatalf("ParseID(%q): %v", id.String(), err)
		}
		if parsed != id {
			t.Fatalf("ParseID round-trip = %s, want %s", parsed, id)
		}
		prev = id
	}

	if !(ID{}).IsZero() {
		t.Fatal("zero ID reported IsZero() == false")
	}
	if _, err := ParseID("not-a-uuid"); err == nil {
		t.Fatal("ParseID accepted invalid UUID")
	}

	uuid.SetRand(errReader{})
	defer uuid.SetRand(nil)
	if _, err := NewID(); err == nil {
		t.Fatal("NewID with failing rand reader succeeded, want error")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("rand failure") }

func TestEnumsStringAndValid(t *testing.T) {
	provs := []struct {
		p    Provenance
		want string
		ok   bool
	}{
		{ProvenanceAsserted, "asserted", true},
		{ProvenanceImported, "imported", true},
		{ProvenanceHypothesized, "hypothesized", true},
		{ProvenanceInferred, "inferred", true},
		{Provenance(0), "provenance(0)", false},
		{Provenance(99), "provenance(99)", false},
	}
	for _, tc := range provs {
		if got := tc.p.String(); got != tc.want {
			t.Errorf("Provenance(%d).String() = %q, want %q", tc.p, got, tc.want)
		}
		if got := tc.p.Valid(); got != tc.ok {
			t.Errorf("Provenance(%d).Valid() = %v, want %v", tc.p, got, tc.ok)
		}
	}

	verifs := []struct {
		v    Verification
		want string
		ok   bool
	}{
		{VerificationUnverified, "unverified", true},
		{VerificationVerified, "verified", true},
		{VerificationDisputed, "disputed", true},
		{VerificationRejected, "rejected", true},
		{VerificationSuperseded, "superseded", true},
		{Verification(0), "verification(0)", false},
		{Verification(77), "verification(77)", false},
	}
	for _, tc := range verifs {
		if got := tc.v.String(); got != tc.want {
			t.Errorf("Verification(%d).String() = %q, want %q", tc.v, got, tc.want)
		}
		if got := tc.v.Valid(); got != tc.ok {
			t.Errorf("Verification(%d).Valid() = %v, want %v", tc.v, got, tc.ok)
		}
	}
}

func TestAssertionDigestDeterministic(t *testing.T) {
	a := Assertion{
		Subject:         "capability:pol-01900000-0000-7000-8000-000000000001",
		Predicate:       "governs",
		Object:          "capability:cap-1",
		Container:       "project:p1",
		Qualifiers:      map[string]string{"scope": "EU", "article": "12"},
		ValidFrom:       100,
		ValidTo:         OpenValidTo,
		OntologyVersion: "1.0",
	}
	b := a
	b.Qualifiers = map[string]string{"article": "12", "scope": "EU"}
	// Store-assigned metadata must not alter statement content digest.
	b.RecordedAt = 999999
	b.By = "alice"
	b.Verification = VerificationVerified

	da := a.computeDigest()
	db := b.computeDigest()
	if da == "" || da != db {
		t.Fatalf("digests differ across qualifier insertion order: %q vs %q", da, db)
	}

	c := a
	c.Object = "capability:cap-2"
	if dc := c.computeDigest(); dc == da {
		t.Fatal("different object produced identical digest")
	}
}

func TestEncodeDecodeAssertionRoundTripAndCorrupt(t *testing.T) {
	id, err := NewID()
	if err != nil {
		t.Fatalf("NewID: %v", err)
	}
	supID, err := NewID()
	if err != nil {
		t.Fatalf("NewID: %v", err)
	}
	in := Assertion{
		ID:              id,
		Subject:         "capability:pol-p1",
		Predicate:       "governs",
		Object:          "process:app/proc",
		Literal:         true,
		LiteralType:     "docstore",
		Container:       "project:sec",
		Qualifiers:      map[string]string{"article": "5", "scope": "CH"},
		ValidFrom:       10,
		ValidTo:         200,
		RecordedAt:      123456789,
		Supersedes:      supID,
		By:              "alice",
		ActingFor:       "bob",
		Provenance:      ProvenanceHypothesized,
		Verification:    VerificationDisputed,
		OntologyVersion: "1.2",
		Source:          "source:file/abc",
		SourceItem:      "line-1",
		ContentDigest:   "deadbeef",
		IdempotencyKey:  "idem-1",
	}

	raw := encodeAssertion(nil, &in)
	got, err := decodeAssertion(raw)
	if err != nil {
		t.Fatalf("decodeAssertion: %v", err)
	}
	if got.ID != in.ID || got.Subject != in.Subject || got.Predicate != in.Predicate ||
		got.Object != in.Object || got.Literal != in.Literal || got.LiteralType != in.LiteralType ||
		got.Container != in.Container || got.ValidFrom != in.ValidFrom || got.ValidTo != in.ValidTo ||
		got.RecordedAt != in.RecordedAt || got.Supersedes != in.Supersedes || got.By != in.By ||
		got.ActingFor != in.ActingFor || got.Provenance != in.Provenance || got.Verification != in.Verification ||
		got.OntologyVersion != in.OntologyVersion || got.Source != in.Source || got.SourceItem != in.SourceItem ||
		got.ContentDigest != in.ContentDigest || got.IdempotencyKey != in.IdempotencyKey {
		t.Fatalf("decoded assertion mismatch:\ngot:  %+v\nwant: %+v", got, in)
	}
	if len(got.Qualifiers) != 2 || got.Qualifiers["article"] != "5" || got.Qualifiers["scope"] != "CH" {
		t.Fatalf("decoded qualifiers = %v, want %v", got.Qualifiers, in.Qualifiers)
	}

	// Empty qualifiers round-trip cleanly as nil/empty map.
	in.Qualifiers = nil
	in.Literal = false
	rawNoQ := encodeAssertion(nil, &in)
	gotNoQ, err := decodeAssertion(rawNoQ)
	if err != nil {
		t.Fatalf("decodeAssertion without qualifiers: %v", err)
	}
	if len(gotNoQ.Qualifiers) != 0 || gotNoQ.Literal {
		t.Fatalf("unexpected qualifiers/literal: %+v", gotNoQ)
	}

	// Corrupt cases: empty, wrong version, truncated at every boundary, trailing bytes.
	if _, err := decodeAssertion(nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("empty decode err = %v, want ErrCorrupt", err)
	}
	badVer := append([]byte(nil), raw...)
	badVer[0] = 99
	if _, err := decodeAssertion(badVer); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("bad version decode err = %v, want ErrCorrupt", err)
	}
	for cut := 1; cut < len(raw); cut++ {
		if _, err := decodeAssertion(raw[:cut]); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("truncated(%d/%d) decode err = %v, want ErrCorrupt", cut, len(raw), err)
		}
	}
	withExtra := append(append([]byte(nil), raw...), 0x01)
	if _, err := decodeAssertion(withExtra); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("trailing bytes decode err = %v, want ErrCorrupt", err)
	}
	// Varint overflow corrupt case.
	badVar := []byte{recordFormatVersion}
	badVar = append(badVar, make([]byte, 16)...)
	for i := 0; i < 12; i++ {
		badVar = append(badVar, 0x80)
	}
	if _, err := decodeAssertion(badVar); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("bad uvarint err = %v, want ErrCorrupt", err)
	}
	// Invalid short ID after version byte.
	if _, err := decodeAssertion(append([]byte{recordFormatVersion}, make([]byte, 15)...)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("short id err = %v, want ErrCorrupt", err)
	}
}

func TestEncodeDecodeVerificationRoundTripAndCorrupt(t *testing.T) {
	id, _ := NewID()
	aid, _ := NewID()
	in := VerificationRecord{
		ID:                 id,
		AssertionID:        aid,
		Verdict:            VerificationVerified,
		By:                 "reviewer",
		ProcessInstanceKey: "10023",
		JobKey:             "job-99",
		Reason:             "checked against policy",
		RecordedAt:         445566,
	}
	raw := encodeVerification(nil, &in)
	got, err := decodeVerification(raw)
	if err != nil {
		t.Fatalf("decodeVerification: %v", err)
	}
	if got != in {
		t.Fatalf("decoded verification = %+v, want %+v", got, in)
	}

	if _, err := decodeVerification(nil); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("empty verification err = %v, want ErrCorrupt", err)
	}
	badVer := append([]byte(nil), raw...)
	badVer[0] = 2
	if _, err := decodeVerification(badVer); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("bad version verification err = %v, want ErrCorrupt", err)
	}
	for cut := 1; cut < len(raw); cut++ {
		if _, err := decodeVerification(raw[:cut]); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("truncated(%d) verification err = %v, want ErrCorrupt", cut, err)
		}
	}
	if _, err := decodeVerification(append(append([]byte(nil), raw...), 0x00)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("trailing bytes verification err = %v, want ErrCorrupt", err)
	}
}
