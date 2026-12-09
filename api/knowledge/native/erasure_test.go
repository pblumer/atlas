package native

import "testing"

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
