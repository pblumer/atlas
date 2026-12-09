package native

// Erasure (ADR-0587 §7, ADR-0588 §2, AKE10 PR 13).
//
// The store never holds a key and never deciphers. A statement whose predicate the
// ontology declares personal data reaches it with its literal already enciphered
// under the data subject's key (ADR-0314), and with a content digest keyed by that
// key instead of a plain hash of the value. Destroying the key in the vault erases
// the value in every copy of the journal, in every checkpoint and in every backup,
// and no record is rewritten: replay after erasure reads the same bytes as before.

// PlainDigest is the content digest the store would give a, computed over a as it
// is. The writer of a personal statement digests its plaintext with it before
// enciphering, and keys the result under the data subject's key: a retry of the same
// statement then matches by digest, and nothing a guess could be checked against is
// left once the key is gone.
func (a Assertion) PlainDigest() string { return a.computeDigest() }
