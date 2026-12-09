package native

import (
	"context"
	"fmt"
)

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

// Purging (AKE10 PR 13b). Retention and erasure leave a tombstone rather than a
// gap: what a statement said goes (its object or literal, its qualifiers and its
// digest), and what it was stays (its id, subject, predicate, who wrote it and
// when, provenance, verification, the statement it replaced and its verification
// history). Every key that points at it therefore still resolves: a chain is
// still walked, an idempotent retry still answers the first write, and a
// re-imported item is still a duplicate. An empty object is the mark, which no
// write can produce.

// Purged reports a tombstone: a statement whose content retention or erasure
// removed.
func (a Assertion) Purged() bool { return a.Object == "" }

// RetiredAt answers when a left the live statements, and false while it has not:
// a superseded statement when its successor was recorded, a rejected one when the
// rejection was. Unverified, verified and disputed statements are live.
func (s *Store) RetiredAt(a Assertion) (int64, bool, error) {
	switch a.Verification {
	case VerificationSuperseded:
		succ, ok, err := s.Successor(a.ID)
		if err != nil || !ok {
			return 0, false, err
		}
		next, ok, err := s.Get(succ)
		if err != nil || !ok {
			return 0, false, err
		}
		return next.RecordedAt, true, nil
	case VerificationRejected:
		history, err := s.Verifications(a.ID)
		if err != nil {
			return 0, false, err
		}
		for i := len(history) - 1; i >= 0; i-- {
			if history[i].Verdict == VerificationRejected {
				return history[i].RecordedAt, true, nil
			}
		}
	}
	return 0, false, nil
}

// Purge turns the statements ids into tombstones and answers how many it changed:
// an unknown id or a tombstone already is skipped. It then compacts the record and
// object key families, so the removed bytes leave the store's files and not only
// its view. Checkpoints and backups taken before keep them: only destroying a key
// reaches those (ADR-0314).
func (s *Store) Purge(ctx context.Context, ids []ID) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	reply, err := s.writer.submit(ctx, writeRequest{kind: opPurge, purge: ids, reply: make(chan writeReply, 1)})
	if err != nil || reply.purged == 0 {
		return 0, err
	}
	for _, prefix := range [][]byte{prefixAllRecords(), {familyPredicateObject, 0}} {
		if err := s.db.Compact(prefix, prefixUpperBound(prefix), true); err != nil {
			return reply.purged, fmt.Errorf("native: compact after purge: %w", err)
		}
	}
	return reply.purged, nil
}

func (w *groupWriter) preparePurge(batch pebbleBatch, overlay *batchOverlay, ids []ID) (int, error) {
	n := 0
	for _, id := range ids {
		a, found, err := w.lookupAssertion(overlay, id)
		if err != nil {
			return n, err
		}
		if !found || a.Purged() {
			continue
		}
		if !a.Literal {
			if err := batch.Delete(keyPredicateObject(a.Predicate, a.Object, a.ID), nil); err != nil {
				return n, err
			}
		}
		a.Object, a.Qualifiers, a.ContentDigest = "", nil, ""
		overlay.rawBuf = encodeAssertion(overlay.rawBuf[:0], &a)
		if err := batch.Set(keyRecord(a.ID), overlay.rawBuf, nil); err != nil {
			return n, err
		}
		overlay.assertions[id] = a
		n++
	}
	return n, nil
}
