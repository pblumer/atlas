package native

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"sync"

	"github.com/cockroachdb/pebble"

	"github.com/pblumer/atlas/api/graphmodel"
)

// pebbleDB wraps the subset of *pebble.DB used by Store so every storage error
// path can be exercised deterministically with a test double.
type pebbleDB interface {
	Get(key []byte) ([]byte, io.Closer, error)
	NewBatch() pebbleBatch
	NewIter(o *pebble.IterOptions) (pebbleIter, error)
	Metrics() *pebble.Metrics
	Checkpoint(dir string) error
	Compact(start, end []byte, parallelize bool) error
	Close() error
}

type pebbleBatch interface {
	Set(key, value []byte, opts *pebble.WriteOptions) error
	Delete(key []byte, opts *pebble.WriteOptions) error
	Commit(opts *pebble.WriteOptions) error
	Close() error
}

type pebbleIter interface {
	First() bool
	Last() bool
	Next() bool
	Prev() bool
	Valid() bool
	Key() []byte
	Value() []byte
	Error() error
	Close() error
}

type writeOpKind uint8

const (
	opAssertions writeOpKind = iota + 1
	opVerification
	opProposeExtension
	opDecideExtension
	opPurge
)

type writeRequest struct {
	kind       writeOpKind
	assertions []Assertion
	supersede  bool
	verif      VerificationWrite
	proposal   ExtensionProposal
	decision   ExtensionDecision
	purge      []ID
	reply      chan writeReply
}

type writeReply struct {
	assertions []WriteResult
	verif      VerificationResult
	ext        ExtensionResult
	purged     int
	err        error
}

// groupWriter serializes all writes onto a single goroutine and coalesces
// concurrent callers into one Sync commit per group.
type groupWriter struct {
	store *Store

	mu     sync.Mutex
	closed bool
	ch     chan writeRequest
	done   chan struct{}
}

func newGroupWriter(store *Store, queueCap int) *groupWriter {
	w := &groupWriter{
		store: store,
		ch:    make(chan writeRequest, queueCap),
		done:  make(chan struct{}),
	}
	go w.run()
	return w
}

func (w *groupWriter) submit(ctx context.Context, req writeRequest) (writeReply, error) {
	if err := ctx.Err(); err != nil {
		return writeReply{}, err
	}
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return writeReply{}, ErrClosed
	}
	w.ch <- req
	w.mu.Unlock()

	res := <-req.reply
	return res, res.err
}

func (w *groupWriter) close() {
	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.ch)
	}
	w.mu.Unlock()
	<-w.done
}

func (w *groupWriter) run() {
	defer close(w.done)
	maxGroup := w.store.maxGroupSize
	group := make([]writeRequest, 0, maxGroup)

	for first, ok := <-w.ch; ok; first, ok = <-w.ch {
		group = append(group[:0], first)
		// Take what is already queued, up to the group size. This goroutine is the
		// only receiver, so a positive length means a value is there, even after
		// close() has closed the channel.
		for len(group) < maxGroup && len(w.ch) > 0 {
			group = append(group, <-w.ch)
		}
		w.applyGroup(group)
	}
}

// batchOverlay lets later requests within the same coalesced group observe
// assertions and idempotency keys added by earlier requests in the same batch.
type batchOverlay struct {
	assertions map[ID]Assertion
	superseded map[ID]ID
	idempKeys  map[string][]byte
	rawBuf     []byte
}

func (w *groupWriter) applyGroup(group []writeRequest) {
	replies := make([]writeReply, len(group))
	overlay := &batchOverlay{
		assertions: make(map[ID]Assertion),
		superseded: make(map[ID]ID),
		idempKeys:  make(map[string][]byte),
	}
	batch := w.store.db.NewBatch()
	defer func() { _ = batch.Close() }()

	pendingWrites := false
	var commitErr error
	for i := range group {
		req := &group[i]
		var changed bool
		staged := &stagingBatch{pebbleBatch: batch}
		switch req.kind {
		case opAssertions:
			replies[i].assertions, changed, replies[i].err = w.prepareAssertions(staged, overlay, req.assertions, req.supersede)
		case opVerification:
			replies[i].verif, changed, replies[i].err = w.prepareVerification(staged, overlay, req.verif)
		case opProposeExtension:
			replies[i].ext, changed, replies[i].err = w.prepareProposal(staged, overlay, req.proposal)
		case opDecideExtension:
			replies[i].ext, changed, replies[i].err = w.prepareDecision(staged, overlay, req.decision)
		case opPurge:
			replies[i].purged, replies[i].err = w.preparePurge(staged, overlay, req.purge)
			changed = replies[i].purged > 0
		}
		if replies[i].err == nil && changed {
			pendingWrites = true
		}
		// A request that failed after it had staged writes leaves part of itself in
		// the shared batch. Committing the rest would make that part durable, so the
		// whole group fails instead and nothing of it is written.
		if replies[i].err != nil && staged.sets > 0 {
			commitErr = replies[i].err
		}
	}

	if commitErr == nil && pendingWrites {
		var metaBuf [8]byte
		binary.BigEndian.PutUint64(metaBuf[:], uint64(w.store.lastRecordedAt.Load()))
		if err := batch.Set(keyMeta(metaLastRecordedAt), metaBuf[:], nil); err != nil {
			commitErr = err
		} else {
			commitErr = batch.Commit(pebble.Sync)
		}
	}

	for i := range group {
		if replies[i].err == nil && commitErr != nil {
			replies[i] = writeReply{err: commitErr}
		}
		group[i].reply <- replies[i]
	}
}

// stagingBatch counts the writes one request stages into the group's batch.
type stagingBatch struct {
	pebbleBatch
	sets int
}

func (b *stagingBatch) Set(key, value []byte, opts *pebble.WriteOptions) error {
	b.sets++
	return b.pebbleBatch.Set(key, value, opts)
}

func (b *stagingBatch) Delete(key []byte, opts *pebble.WriteOptions) error {
	b.sets++
	return b.pebbleBatch.Delete(key, opts)
}

func (w *groupWriter) nextRecordedAt() int64 {
	now := w.store.now()
	prev := w.store.lastRecordedAt.Load()
	if now <= prev {
		now = prev + 1
	}
	w.store.lastRecordedAt.Store(now)
	return now
}

func (w *groupWriter) lookupAssertion(overlay *batchOverlay, id ID) (Assertion, bool, error) {
	if a, ok := overlay.assertions[id]; ok {
		return a, true, nil
	}
	return w.store.Get(id)
}

func (w *groupWriter) lookupSuperseded(overlay *batchOverlay, id ID) (bool, error) {
	if _, ok := overlay.superseded[id]; ok {
		return true, nil
	}
	_, ok, err := w.store.Successor(id)
	return ok, err
}

func (w *groupWriter) lookupKeyVal(overlay *batchOverlay, k []byte) ([]byte, bool, error) {
	if v, ok := overlay.idempKeys[string(k)]; ok {
		return v, true, nil
	}
	raw, c, err := w.store.db.Get(k)
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	cp := append([]byte(nil), raw...)
	if err := c.Close(); err != nil {
		return nil, false, err
	}
	return cp, true, nil
}

func (w *groupWriter) prepareAssertions(batch pebbleBatch, overlay *batchOverlay, in []Assertion, supersede bool) ([]WriteResult, bool, error) {
	out := make([]WriteResult, len(in))
	wroteAny := false

	// Validate all items before staging any into the shared Pebble batch so a
	// failed batch request never leaves partial mutations in the group batch.
	type stagedItem struct {
		assertion Assertion
		reuse     bool
		old       Assertion
		hasOld    bool
	}
	staged := make([]stagedItem, len(in))

	// Local scratch maps handle duplicates/supersessions within this single call.
	localIdemp := make(map[string]Assertion)
	localByID := make(map[ID]Assertion)
	localSup := make(map[ID]bool)

	for i, a := range in {
		if err := validateAssertion(&a); err != nil {
			return nil, false, err
		}
		if a.ContentDigest == "" {
			a.ContentDigest = a.computeDigest()
		}

		// 1) Check caller IdempotencyKey.
		if a.IdempotencyKey != "" {
			kk := keyIdempotency(idempScopeAssertion, a.IdempotencyKey)
			if prev, ok := localIdemp[string(kk)]; ok {
				if prev.ContentDigest != a.ContentDigest {
					return nil, false, ErrConflict
				}
				staged[i] = stagedItem{assertion: prev, reuse: true}
				continue
			}
			if raw, ok, err := w.lookupKeyVal(overlay, kk); err != nil {
				return nil, false, err
			} else if ok {
				dig, existingID, err := decodeIdempotencyValue(raw)
				if err != nil {
					return nil, false, err
				}
				if dig != a.ContentDigest {
					return nil, false, ErrConflict
				}
				existing, found, err := w.lookupAssertion(overlay, existingID)
				if err != nil {
					return nil, false, err
				}
				if !found {
					return nil, false, ErrCorrupt
				}
				staged[i] = stagedItem{assertion: existing, reuse: true}
				continue
			}
		}

		// 2) Check (source, sourceItem, contentDigest) idempotency.
		if a.Source != "" {
			ki := keySourceItem(a.Source, a.SourceItem)
			if prev, ok := localIdemp[string(ki)]; ok {
				if prev.ContentDigest == a.ContentDigest {
					staged[i] = stagedItem{assertion: prev, reuse: true}
					continue
				}
				if !supersede {
					return nil, false, ErrConflict
				}
				a.Supersedes = prev.ID
			} else if raw, ok, err := w.lookupKeyVal(overlay, ki); err != nil {
				return nil, false, err
			} else if ok {
				dig, existingID, err := decodeIdempotencyValue(raw)
				if err != nil {
					return nil, false, err
				}
				if dig == a.ContentDigest {
					existing, found, err := w.lookupAssertion(overlay, existingID)
					if err != nil {
						return nil, false, err
					}
					if !found {
						return nil, false, ErrCorrupt
					}
					staged[i] = stagedItem{assertion: existing, reuse: true}
					continue
				}
				if !supersede {
					return nil, false, ErrConflict
				}
				a.Supersedes = existingID
			}
		}

		// 3) Validate Supersedes target if present.
		var old Assertion
		var hasOld bool
		if !a.Supersedes.IsZero() {
			if localSup[a.Supersedes] {
				return nil, false, ErrConflict
			}
			alreadySup, err := w.lookupSuperseded(overlay, a.Supersedes)
			if err != nil {
				return nil, false, err
			}
			if alreadySup {
				return nil, false, ErrConflict
			}
			var found bool
			if prev, ok := localByID[a.Supersedes]; ok {
				old, found = prev, true
			} else {
				old, found, err = w.lookupAssertion(overlay, a.Supersedes)
				if err != nil {
					return nil, false, err
				}
			}
			if !found {
				return nil, false, ErrNotFound
			}
			hasOld = true
			localSup[a.Supersedes] = true
		}

		id, err := w.store.mintID()
		if err != nil {
			return nil, false, err
		}
		a.ID = id
		a.RecordedAt = w.nextRecordedAt()
		if a.Verification == 0 {
			a.Verification = VerificationUnverified
		}

		staged[i] = stagedItem{assertion: a, old: old, hasOld: hasOld}
		localByID[a.ID] = a
		if a.IdempotencyKey != "" {
			localIdemp[string(keyIdempotency(idempScopeAssertion, a.IdempotencyKey))] = a
		}
		if a.Source != "" {
			localIdemp[string(keySourceItem(a.Source, a.SourceItem))] = a
		}
	}

	for i := range staged {
		st := &staged[i]
		if st.reuse {
			out[i] = WriteResult{Assertion: st.assertion, Created: false}
			continue
		}
		a := st.assertion
		if err := writeAssertionToBatch(batch, overlay, &a, st.hasOld, &st.old); err != nil {
			return nil, false, err
		}
		out[i] = WriteResult{Assertion: a, Created: true}
		wroteAny = true
	}

	return out, wroteAny, nil
}

func writeAssertionToBatch(batch pebbleBatch, overlay *batchOverlay, a *Assertion, hasOld bool, old *Assertion) error {
	overlay.rawBuf = encodeAssertion(overlay.rawBuf[:0], a)
	if err := batch.Set(keyRecord(a.ID), overlay.rawBuf, nil); err != nil {
		return err
	}
	if err := batch.Set(keySubject(a.Subject, a.ID), nil, nil); err != nil {
		return err
	}
	if !a.Literal {
		if err := batch.Set(keyPredicateObject(a.Predicate, a.Object, a.ID), nil, nil); err != nil {
			return err
		}
	}
	interval := encodeValidInterval(a.ValidFrom, a.ValidTo)
	if err := batch.Set(keyValid(a.Subject, a.Predicate, a.ID), interval[:], nil); err != nil {
		return err
	}
	if hasOld {
		old.Verification = VerificationSuperseded
		overlay.rawBuf = encodeAssertion(overlay.rawBuf[:0], old)
		if err := batch.Set(keyRecord(old.ID), overlay.rawBuf, nil); err != nil {
			return err
		}
		if err := batch.Set(keySuperseded(old.ID), a.ID[:], nil); err != nil {
			return err
		}
		overlay.assertions[old.ID] = *old
		overlay.superseded[old.ID] = a.ID
	}
	if a.IdempotencyKey != "" {
		val := encodeIdempotencyValue(a.ContentDigest, a.ID)
		kk := keyIdempotency(idempScopeAssertion, a.IdempotencyKey)
		if err := batch.Set(kk, val, nil); err != nil {
			return err
		}
		overlay.idempKeys[string(kk)] = val
	}
	if a.Source != "" {
		val := encodeIdempotencyValue(a.ContentDigest, a.ID)
		ki := keySourceItem(a.Source, a.SourceItem)
		if err := batch.Set(ki, val, nil); err != nil {
			return err
		}
		overlay.idempKeys[string(ki)] = val
	}
	overlay.assertions[a.ID] = *a
	return nil
}

func (w *groupWriter) prepareVerification(batch pebbleBatch, overlay *batchOverlay, in VerificationWrite) (VerificationResult, bool, error) {
	if in.AssertionID.IsZero() || in.By == "" || !validVerificationVerdict(in.Verdict) ||
		strings.ContainsRune(in.JobKey, 0) {
		return VerificationResult{}, false, ErrInvalidInput
	}

	digest := verificationDigest(in)
	if in.JobKey != "" {
		jk := keyIdempotency(idempScopeVerification, in.JobKey)
		if raw, ok, err := w.lookupKeyVal(overlay, jk); err != nil {
			return VerificationResult{}, false, err
		} else if ok {
			storedDig, verifID, err := decodeIdempotencyValue(raw)
			if err != nil {
				return VerificationResult{}, false, err
			}
			if storedDig != digest {
				return VerificationResult{}, false, ErrConflict
			}
			vRaw, found, err := w.lookupKeyVal(overlay, keyVerification(in.AssertionID, verifID))
			if err != nil {
				return VerificationResult{}, false, err
			}
			if !found {
				return VerificationResult{}, false, ErrCorrupt
			}
			rec, err := decodeVerification(vRaw)
			if err != nil {
				return VerificationResult{}, false, err
			}
			return VerificationResult{Record: rec, Created: false}, false, nil
		}
	}

	a, ok, err := w.lookupAssertion(overlay, in.AssertionID)
	if err != nil {
		return VerificationResult{}, false, err
	}
	if !ok {
		return VerificationResult{}, false, ErrNotFound
	}
	// A superseded statement is history: a later verdict on it would undo its
	// supersession in the record while the successor stays live (ADR-0586 §4).
	if a.Verification == VerificationSuperseded {
		return VerificationResult{}, false, ErrConflict
	}

	vid, err := w.store.mintID()
	if err != nil {
		return VerificationResult{}, false, err
	}
	rec := VerificationRecord{
		ID:                 vid,
		AssertionID:        in.AssertionID,
		Verdict:            in.Verdict,
		By:                 in.By,
		ProcessInstanceKey: in.ProcessInstanceKey,
		JobKey:             in.JobKey,
		Reason:             in.Reason,
		RecordedAt:         w.nextRecordedAt(),
	}

	overlay.rawBuf = encodeVerification(overlay.rawBuf[:0], &rec)
	vk := keyVerification(in.AssertionID, vid)
	if err := batch.Set(vk, overlay.rawBuf, nil); err != nil {
		return VerificationResult{}, false, err
	}
	overlay.idempKeys[string(vk)] = append([]byte(nil), overlay.rawBuf...)

	a.Verification = in.Verdict
	overlay.rawBuf = encodeAssertion(overlay.rawBuf[:0], &a)
	if err := batch.Set(keyRecord(a.ID), overlay.rawBuf, nil); err != nil {
		return VerificationResult{}, false, err
	}
	overlay.assertions[a.ID] = a

	if in.JobKey != "" {
		jk := keyIdempotency(idempScopeVerification, in.JobKey)
		val := encodeIdempotencyValue(digest, vid)
		if err := batch.Set(jk, val, nil); err != nil {
			return VerificationResult{}, false, err
		}
		overlay.idempKeys[string(jk)] = val
	}

	return VerificationResult{Record: rec, Created: true}, true, nil
}

func validateAssertion(a *Assertion) error {
	if a.Subject == "" || a.Predicate == "" || a.Object == "" {
		return ErrInvalidInput
	}
	// The subject, an object that names a node, and a container are canonical
	// kind:identity ids (ADR-0586 §1). The subject is also the partition key
	// (ADR-0588 §5), so a store that accepted any spelling would split one node's
	// statements across keys that never meet.
	if !canonical(a.Subject) || (!a.Literal && !canonical(a.Object)) ||
		(a.Container != "" && !canonical(a.Container)) {
		return ErrInvalidInput
	}
	if strings.ContainsRune(a.Subject, 0) || strings.ContainsRune(a.Predicate, 0) ||
		(!a.Literal && strings.ContainsRune(a.Object, 0)) ||
		strings.ContainsRune(a.IdempotencyKey, 0) ||
		strings.ContainsRune(a.Source, 0) || strings.ContainsRune(a.SourceItem, 0) {
		return ErrInvalidInput
	}
	if (a.Source != "") != (a.SourceItem != "") {
		return ErrInvalidInput
	}
	if a.ValidFrom >= a.ValidTo {
		return ErrInvalidInput
	}
	if !a.Provenance.Valid() {
		return ErrInvalidInput
	}
	if a.Verification != 0 && !a.Verification.Valid() {
		return ErrInvalidInput
	}
	return nil
}

// canonical reports whether s is a canonical graph id, spelled exactly as
// graphmodel formats it.
func canonical(s string) bool {
	id, err := graphmodel.Parse(s)
	return err == nil && id.String() == s
}

func validVerificationVerdict(v Verification) bool {
	return v == VerificationVerified || v == VerificationRejected || v == VerificationDisputed
}

func verificationDigest(w VerificationWrite) string {
	return w.AssertionID.String() + "|" + w.Verdict.String() + "|" + w.By + "|" + w.ProcessInstanceKey + "|" + w.Reason
}
