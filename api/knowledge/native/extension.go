package native

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/cockroachdb/pebble"
)

// Ontology extensions (ADR-0586 §3, ADR-0587 §4). An installation's additions to
// the vocabulary are records of this store, beside the statements they govern, so
// that a statement and the version of the vocabulary it was written against share
// one journal and one backup.
//
// The store keeps a declaration as opaque bytes: what it may declare is the
// ontology package's business, not the store's. The store keeps only what makes
// an extension trustworthy: who proposed it, that a second person decided it, once,
// and the order in which verified extensions apply. Each verified extension takes
// the next installation number, so replaying the verified ones in that order
// rebuilds the vocabulary exactly.

// ExtensionStatus is where an extension is in its review.
type ExtensionStatus uint8

const (
	// ExtensionProposed waits for a second administrator.
	ExtensionProposed ExtensionStatus = 1
	// ExtensionVerified applies, under its installation number.
	ExtensionVerified ExtensionStatus = 2
	// ExtensionRejected never applies.
	ExtensionRejected ExtensionStatus = 3
)

// String names the status as the API spells it.
func (s ExtensionStatus) String() string {
	switch s {
	case ExtensionProposed:
		return "proposed"
	case ExtensionVerified:
		return "verified"
	case ExtensionRejected:
		return "rejected"
	default:
		return "unknown"
	}
}

// ExtensionRecord is one proposed ontology extension and its decision.
type ExtensionRecord struct {
	ID          ID
	Declaration []byte
	ProposedBy  string
	ProposedAt  int64
	Status      ExtensionStatus
	// Installation is the extension's place in the vocabulary, from 1, once
	// verified; 0 otherwise.
	Installation       uint64
	DecidedBy          string
	DecidedAt          int64
	Reason             string
	ProcessInstanceKey string
	JobKey             string
	IdempotencyKey     string
}

// ExtensionProposal proposes an extension.
type ExtensionProposal struct {
	Declaration []byte
	ProposedBy  string
	// IdempotencyKey, when set, makes a repeated proposal answer the first: the
	// same declaration by the same person returns its record, another is
	// ErrConflict.
	IdempotencyKey string
}

// ExtensionDecision decides a proposed extension: verified or rejected, by
// someone other than its proposer. JobKey, when set, makes the decision
// idempotent: a repeat with the same content returns the first record.
type ExtensionDecision struct {
	ID                 ID
	Verdict            ExtensionStatus
	By                 string
	Reason             string
	ProcessInstanceKey string
	JobKey             string
}

// ExtensionResult is the outcome of a proposal or a decision.
type ExtensionResult struct {
	Record  ExtensionRecord
	Created bool
}

// ErrSameReviewer refuses a decision by the extension's own proposer.
var ErrSameReviewer = errors.New("native: an extension is decided by someone other than its proposer")

// ProposeExtension durably records a proposed extension.
func (s *Store) ProposeExtension(ctx context.Context, p ExtensionProposal) (ExtensionResult, error) {
	reply, err := s.writer.submit(ctx, writeRequest{kind: opProposeExtension, proposal: p, reply: make(chan writeReply, 1)})
	if err != nil {
		return ExtensionResult{}, err
	}
	return reply.ext, nil
}

// DecideExtension durably records the decision on a proposed extension. A
// verified one takes the next installation number.
func (s *Store) DecideExtension(ctx context.Context, d ExtensionDecision) (ExtensionResult, error) {
	reply, err := s.writer.submit(ctx, writeRequest{kind: opDecideExtension, decision: d, reply: make(chan writeReply, 1)})
	if err != nil {
		return ExtensionResult{}, err
	}
	return reply.ext, nil
}

// Extension returns the extension with id.
func (s *Store) Extension(id ID) (ExtensionRecord, bool, error) {
	raw, closer, err := s.db.Get(keyExtension(id))
	if errors.Is(err, pebble.ErrNotFound) {
		return ExtensionRecord{}, false, nil
	}
	if err != nil {
		return ExtensionRecord{}, false, err
	}
	defer func() { _ = closer.Close() }()
	rec, err := decodeExtension(raw)
	if err != nil {
		return ExtensionRecord{}, false, err
	}
	return rec, true, nil
}

// Extensions returns every extension in the order proposed.
func (s *Store) Extensions() ([]ExtensionRecord, error) {
	prefix := []byte{familyExtension, 0}
	it, err := s.db.NewIter(&pebble.IterOptions{LowerBound: prefix, UpperBound: prefixUpperBound(prefix)})
	if err != nil {
		return nil, err
	}
	var out []ExtensionRecord
	for it.First(); it.Valid(); it.Next() {
		rec, err := decodeExtension(it.Value())
		if err != nil {
			_ = it.Close()
			return nil, err
		}
		out = append(out, rec)
	}
	if err := finishIter(it); err != nil {
		return nil, err
	}
	return out, nil
}

func (w *groupWriter) prepareProposal(batch pebbleBatch, overlay *batchOverlay, in ExtensionProposal) (ExtensionResult, bool, error) {
	if len(in.Declaration) == 0 || in.ProposedBy == "" || strings.ContainsRune(in.IdempotencyKey, 0) {
		return ExtensionResult{}, false, ErrInvalidInput
	}
	digest := proposalDigest(in)
	if in.IdempotencyKey != "" {
		rec, found, err := w.idempotentExtension(overlay, keyIdempotency(idempScopeExtension, in.IdempotencyKey), digest)
		if err != nil || found {
			return ExtensionResult{Record: rec}, false, err
		}
	}
	id, err := w.store.mintID()
	if err != nil {
		return ExtensionResult{}, false, err
	}
	rec := ExtensionRecord{
		ID:             id,
		Declaration:    append([]byte(nil), in.Declaration...),
		ProposedBy:     in.ProposedBy,
		ProposedAt:     w.nextRecordedAt(),
		Status:         ExtensionProposed,
		IdempotencyKey: in.IdempotencyKey,
	}
	if err := w.putExtension(batch, overlay, &rec); err != nil {
		return ExtensionResult{}, false, err
	}
	if in.IdempotencyKey != "" {
		if err := w.putIdempotency(batch, overlay, keyIdempotency(idempScopeExtension, in.IdempotencyKey), digest, id); err != nil {
			return ExtensionResult{}, false, err
		}
	}
	return ExtensionResult{Record: rec, Created: true}, true, nil
}

func (w *groupWriter) prepareDecision(batch pebbleBatch, overlay *batchOverlay, in ExtensionDecision) (ExtensionResult, bool, error) {
	if in.ID.IsZero() || in.By == "" || (in.Verdict != ExtensionVerified && in.Verdict != ExtensionRejected) ||
		strings.ContainsRune(in.JobKey, 0) {
		return ExtensionResult{}, false, ErrInvalidInput
	}
	digest := decisionDigest(in)
	if in.JobKey != "" {
		rec, found, err := w.idempotentExtension(overlay, keyIdempotency(idempScopeExtensionDecision, in.JobKey), digest)
		if err != nil || found {
			return ExtensionResult{Record: rec}, false, err
		}
	}
	raw, ok, err := w.lookupKeyVal(overlay, keyExtension(in.ID))
	if err != nil {
		return ExtensionResult{}, false, err
	}
	if !ok {
		return ExtensionResult{}, false, ErrNotFound
	}
	rec, err := decodeExtension(raw)
	if err != nil {
		return ExtensionResult{}, false, err
	}
	switch {
	case rec.Status != ExtensionProposed:
		return ExtensionResult{}, false, ErrConflict
	case rec.ProposedBy == in.By:
		return ExtensionResult{}, false, ErrSameReviewer
	}
	if in.Verdict == ExtensionVerified {
		n, err := w.installation(overlay)
		if err != nil {
			return ExtensionResult{}, false, err
		}
		rec.Installation = n + 1
		var buf [8]byte
		binary.BigEndian.PutUint64(buf[:], rec.Installation)
		if err := batch.Set(keyMeta(metaInstallation), buf[:], nil); err != nil {
			return ExtensionResult{}, false, err
		}
		overlay.idempKeys[string(keyMeta(metaInstallation))] = buf[:]
	}
	rec.Status = in.Verdict
	rec.DecidedBy = in.By
	rec.DecidedAt = w.nextRecordedAt()
	rec.Reason = in.Reason
	rec.ProcessInstanceKey = in.ProcessInstanceKey
	rec.JobKey = in.JobKey
	if err := w.putExtension(batch, overlay, &rec); err != nil {
		return ExtensionResult{}, false, err
	}
	if in.JobKey != "" {
		if err := w.putIdempotency(batch, overlay, keyIdempotency(idempScopeExtensionDecision, in.JobKey), digest, rec.ID); err != nil {
			return ExtensionResult{}, false, err
		}
	}
	return ExtensionResult{Record: rec, Created: true}, true, nil
}

// idempotentExtension looks up an idempotency key that names an extension: the
// record it named, found, when the digest matches; ErrConflict when it does not.
func (w *groupWriter) idempotentExtension(overlay *batchOverlay, key []byte, digest string) (ExtensionRecord, bool, error) {
	raw, ok, err := w.lookupKeyVal(overlay, key)
	if err != nil || !ok {
		return ExtensionRecord{}, false, err
	}
	stored, id, err := decodeIdempotencyValue(raw)
	if err != nil {
		return ExtensionRecord{}, false, err
	}
	if stored != digest {
		return ExtensionRecord{}, false, ErrConflict
	}
	recRaw, found, err := w.lookupKeyVal(overlay, keyExtension(id))
	if err != nil {
		return ExtensionRecord{}, false, err
	}
	if !found {
		return ExtensionRecord{}, false, ErrCorrupt
	}
	rec, err := decodeExtension(recRaw)
	if err != nil {
		return ExtensionRecord{}, false, err
	}
	return rec, true, nil
}

func (w *groupWriter) putExtension(batch pebbleBatch, overlay *batchOverlay, rec *ExtensionRecord) error {
	raw := encodeExtension(nil, rec)
	k := keyExtension(rec.ID)
	if err := batch.Set(k, raw, nil); err != nil {
		return err
	}
	overlay.idempKeys[string(k)] = raw
	return nil
}

func (w *groupWriter) putIdempotency(batch pebbleBatch, overlay *batchOverlay, key []byte, digest string, id ID) error {
	val := encodeIdempotencyValue(digest, id)
	if err := batch.Set(key, val, nil); err != nil {
		return err
	}
	overlay.idempKeys[string(key)] = val
	return nil
}

// installation is the number of extensions verified so far.
func (w *groupWriter) installation(overlay *batchOverlay) (uint64, error) {
	raw, ok, err := w.lookupKeyVal(overlay, keyMeta(metaInstallation))
	switch {
	case err != nil:
		return 0, err
	case !ok:
		return 0, nil
	case len(raw) != 8:
		return 0, ErrCorrupt
	}
	return binary.BigEndian.Uint64(raw), nil
}

func proposalDigest(p ExtensionProposal) string {
	h := sha256.New()
	writeDigestStr(h, p.ProposedBy)
	writeDigestStr(h, string(p.Declaration))
	return hex.EncodeToString(h.Sum(nil))
}

func decisionDigest(d ExtensionDecision) string {
	h := sha256.New()
	_, _ = h.Write(d.ID[:])
	_, _ = h.Write([]byte{byte(d.Verdict)})
	writeDigestStr(h, d.By)
	writeDigestStr(h, d.Reason)
	writeDigestStr(h, d.ProcessInstanceKey)
	return hex.EncodeToString(h.Sum(nil))
}

func keyExtension(id ID) []byte { return buildKey(familyExtension, id[:]) }

func encodeExtension(dst []byte, e *ExtensionRecord) []byte {
	dst = append(dst, recordFormatVersion)
	dst = append(dst, e.ID[:]...)
	dst = appendStr(dst, string(e.Declaration))
	dst = appendStr(dst, e.ProposedBy)
	dst = binary.AppendVarint(dst, e.ProposedAt)
	dst = append(dst, byte(e.Status))
	dst = binary.AppendUvarint(dst, e.Installation)
	dst = appendStr(dst, e.DecidedBy)
	dst = binary.AppendVarint(dst, e.DecidedAt)
	dst = appendStr(dst, e.Reason)
	dst = appendStr(dst, e.ProcessInstanceKey)
	dst = appendStr(dst, e.JobKey)
	return appendStr(dst, e.IdempotencyKey)
}

func decodeExtension(raw []byte) (ExtensionRecord, error) {
	r := binReader{b: raw}
	if r.byte() != recordFormatVersion {
		return ExtensionRecord{}, ErrCorrupt
	}
	var e ExtensionRecord
	copy(e.ID[:], r.bytes(16))
	e.Declaration = []byte(r.str())
	e.ProposedBy = r.str()
	e.ProposedAt = r.varint()
	e.Status = ExtensionStatus(r.byte())
	e.Installation = r.uvarint()
	e.DecidedBy = r.str()
	e.DecidedAt = r.varint()
	e.Reason = r.str()
	e.ProcessInstanceKey = r.str()
	e.JobKey = r.str()
	e.IdempotencyKey = r.str()
	if err := r.finish(); err != nil {
		return ExtensionRecord{}, err
	}
	if e.Status < ExtensionProposed || e.Status > ExtensionRejected {
		return ExtensionRecord{}, ErrCorrupt
	}
	return e, nil
}
