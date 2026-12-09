// Package native implements the knowledge engine's dedicated Pebble-backed
// assertion store (ADR-0584, ADR-0586, ADR-0588 §1–§2).
//
// Its Pebble WAL is the store's own journal; it never touches the BPMN
// engine's WAL, state store, or applyToState. Writes pass through one
// group-commit writer that commits with Sync so readers observe only durable
// facts, with store-assigned monotonic recorded timestamps (invariant I6).
package native

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/google/uuid"

	"github.com/pblumer/atlas/api/graphmodel"
)

const (
	// OpenValidTo marks an unbounded upper end on a valid-time interval [from, to).
	OpenValidTo int64 = math.MaxInt64

	recordFormatVersion byte = 1
)

var (
	// ErrClosed is returned when an operation targets a closed store.
	ErrClosed = errors.New("native: store closed")
	// ErrNotFound is returned when a referenced assertion does not exist.
	ErrNotFound = errors.New("native: assertion not found")
	// ErrConflict is returned when an idempotency key or source item collides
	// with different content, or when superseding an already superseded assertion.
	ErrConflict = errors.New("native: conflict")
	// ErrInvalidInput is returned when an assertion or verification fails
	// structural or semantic validation.
	ErrInvalidInput = errors.New("native: invalid input")
	// ErrCorrupt is returned when stored bytes cannot be decoded safely.
	ErrCorrupt = errors.New("native: corrupt record")
)

// ID is a time-ordered 16-byte UUIDv7 minted by the native store.
type ID [16]byte

// NewID mints a new UUIDv7 identifier.
func NewID() (ID, error) {
	u, err := uuid.NewV7()
	if err != nil {
		return ID{}, err
	}
	return ID(u), nil
}

// ParseID parses a canonical UUID string into an ID.
func ParseID(s string) (ID, error) {
	u, err := uuid.Parse(s)
	if err != nil {
		return ID{}, err
	}
	return ID(u), nil
}

// String formats the ID in canonical hyphenated UUID form.
func (id ID) String() string {
	return uuid.UUID(id).String()
}

// Assertion returns the id as the canonical graph id of an assertion,
// assertion:<uuid> (ADR-0586 §1).
func (id ID) Assertion() (graphmodel.ID, error) {
	return graphmodel.New("assertion", id.String())
}

// IsZero reports whether id is the zero value.
func (id ID) IsZero() bool {
	return id == ID{}
}

// Provenance identifies where a statement originated (ADR-0586 §5).
type Provenance uint8

const (
	ProvenanceAsserted     Provenance = 1
	ProvenanceImported     Provenance = 2
	ProvenanceHypothesized Provenance = 3
	ProvenanceInferred     Provenance = 4 // reserved
)

// Valid reports whether p is a defined provenance value.
func (p Provenance) Valid() bool {
	return p >= ProvenanceAsserted && p <= ProvenanceInferred
}

func (p Provenance) String() string {
	switch p {
	case ProvenanceAsserted:
		return "asserted"
	case ProvenanceImported:
		return "imported"
	case ProvenanceHypothesized:
		return "hypothesized"
	case ProvenanceInferred:
		return "inferred"
	default:
		return fmt.Sprintf("provenance(%d)", uint8(p))
	}
}

// Verification records the human-confirmation state of an assertion (ADR-0586 §5).
type Verification uint8

const (
	VerificationUnverified Verification = 1
	VerificationVerified   Verification = 2
	VerificationDisputed   Verification = 3
	VerificationRejected   Verification = 4
	VerificationSuperseded Verification = 5
)

// Valid reports whether v is a defined verification state.
func (v Verification) Valid() bool {
	return v >= VerificationUnverified && v <= VerificationSuperseded
}

func (v Verification) String() string {
	switch v {
	case VerificationUnverified:
		return "unverified"
	case VerificationVerified:
		return "verified"
	case VerificationDisputed:
		return "disputed"
	case VerificationRejected:
		return "rejected"
	case VerificationSuperseded:
		return "superseded"
	default:
		return fmt.Sprintf("verification(%d)", uint8(v))
	}
}

// Assertion is one stored statement in the native-assertion store (ADR-0586 §2).
type Assertion struct {
	ID              ID
	Subject         string
	Predicate       string
	Object          string
	Literal         bool
	LiteralType     string
	Container       string
	Qualifiers      map[string]string
	ValidFrom       int64
	ValidTo         int64
	RecordedAt      int64
	Supersedes      ID
	By              string
	ActingFor       string
	Provenance      Provenance
	Verification    Verification
	OntologyVersion string
	Source          string
	SourceItem      string
	ContentDigest   string
	IdempotencyKey  string
}

// VerificationRecord records a task-driven or human verification decision for an
// assertion, keyed idempotently by JobKey when driven from a BPMN job.
type VerificationRecord struct {
	ID                 ID
	AssertionID        ID
	Verdict            Verification
	By                 string
	ProcessInstanceKey string
	JobKey             string
	Reason             string
	RecordedAt         int64
}

func (a *Assertion) computeDigest() string {
	h := sha256.New()
	writeDigestStr(h, a.Subject)
	writeDigestStr(h, a.Predicate)
	writeDigestStr(h, a.Object)
	if a.Literal {
		_, _ = h.Write([]byte{1})
	} else {
		_, _ = h.Write([]byte{0})
	}
	writeDigestStr(h, a.LiteralType)
	writeDigestStr(h, a.Container)
	keys := make([]string, 0, len(a.Qualifiers))
	for k := range a.Qualifiers {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(len(keys)))
	_, _ = h.Write(buf[:])
	for _, k := range keys {
		writeDigestStr(h, k)
		writeDigestStr(h, a.Qualifiers[k])
	}
	binary.BigEndian.PutUint64(buf[:], uint64(a.ValidFrom))
	_, _ = h.Write(buf[:])
	binary.BigEndian.PutUint64(buf[:], uint64(a.ValidTo))
	_, _ = h.Write(buf[:])
	_, _ = h.Write(a.Supersedes[:])
	writeDigestStr(h, a.OntologyVersion)
	return hex.EncodeToString(h.Sum(nil))
}

func writeDigestStr(h interface{ Write([]byte) (int, error) }, s string) {
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(s)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(s))
}

func appendStr(dst []byte, s string) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(s)))
	return append(dst, s...)
}

func encodeAssertion(dst []byte, a *Assertion) []byte {
	dst = append(dst, recordFormatVersion)
	dst = append(dst, a.ID[:]...)
	dst = appendStr(dst, a.Subject)
	dst = appendStr(dst, a.Predicate)
	dst = appendStr(dst, a.Object)
	lit := byte(0)
	if a.Literal {
		lit = 1
	}
	dst = append(dst, lit, byte(a.Provenance), byte(a.Verification))
	dst = appendStr(dst, a.LiteralType)
	dst = appendStr(dst, a.Container)

	keys := make([]string, 0, len(a.Qualifiers))
	for k := range a.Qualifiers {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	dst = binary.AppendUvarint(dst, uint64(len(keys)))
	for _, k := range keys {
		dst = appendStr(dst, k)
		dst = appendStr(dst, a.Qualifiers[k])
	}

	dst = binary.AppendVarint(dst, a.ValidFrom)
	dst = binary.AppendVarint(dst, a.ValidTo)
	dst = binary.AppendVarint(dst, a.RecordedAt)
	dst = append(dst, a.Supersedes[:]...)
	dst = appendStr(dst, a.By)
	dst = appendStr(dst, a.ActingFor)
	dst = appendStr(dst, a.OntologyVersion)
	dst = appendStr(dst, a.Source)
	dst = appendStr(dst, a.SourceItem)
	dst = appendStr(dst, a.ContentDigest)
	return appendStr(dst, a.IdempotencyKey)
}

func decodeAssertion(raw []byte) (Assertion, error) {
	r := binReader{b: raw}
	if r.byte() != recordFormatVersion {
		return Assertion{}, ErrCorrupt
	}
	var a Assertion
	copy(a.ID[:], r.bytes(16))
	a.Subject = r.str()
	a.Predicate = r.str()
	a.Object = r.str()
	flags := r.bytes(3)
	if r.err == nil {
		a.Literal = flags[0] == 1
		a.Provenance = Provenance(flags[1])
		a.Verification = Verification(flags[2])
	}
	a.LiteralType = r.str()
	a.Container = r.str()
	qCount := int(r.uvarint())
	if r.err == nil && qCount > 0 {
		a.Qualifiers = make(map[string]string, qCount)
		for i := 0; i < qCount && r.err == nil; i++ {
			k := r.str()
			v := r.str()
			if r.err == nil {
				a.Qualifiers[k] = v
			}
		}
	}
	a.ValidFrom = r.varint()
	a.ValidTo = r.varint()
	a.RecordedAt = r.varint()
	copy(a.Supersedes[:], r.bytes(16))
	a.By = r.str()
	a.ActingFor = r.str()
	a.OntologyVersion = r.str()
	a.Source = r.str()
	a.SourceItem = r.str()
	a.ContentDigest = r.str()
	a.IdempotencyKey = r.str()
	if err := r.finish(); err != nil {
		return Assertion{}, err
	}
	return a, nil
}

func encodeVerification(dst []byte, v *VerificationRecord) []byte {
	dst = append(dst, recordFormatVersion)
	dst = append(dst, v.ID[:]...)
	dst = append(dst, v.AssertionID[:]...)
	dst = append(dst, byte(v.Verdict))
	dst = appendStr(dst, v.By)
	dst = appendStr(dst, v.ProcessInstanceKey)
	dst = appendStr(dst, v.JobKey)
	dst = appendStr(dst, v.Reason)
	return binary.AppendVarint(dst, v.RecordedAt)
}

func decodeVerification(raw []byte) (VerificationRecord, error) {
	r := binReader{b: raw}
	if r.byte() != recordFormatVersion {
		return VerificationRecord{}, ErrCorrupt
	}
	var v VerificationRecord
	copy(v.ID[:], r.bytes(16))
	copy(v.AssertionID[:], r.bytes(16))
	v.Verdict = Verification(r.byte())
	v.By = r.str()
	v.ProcessInstanceKey = r.str()
	v.JobKey = r.str()
	v.Reason = r.str()
	v.RecordedAt = r.varint()
	if err := r.finish(); err != nil {
		return VerificationRecord{}, err
	}
	return v, nil
}

type binReader struct {
	b   []byte
	err error
}

func (r *binReader) byte() byte {
	bs := r.bytes(1)
	if len(bs) == 0 {
		return 0
	}
	return bs[0]
}

func (r *binReader) bytes(n int) []byte {
	if r.err != nil || n < 0 || n > len(r.b) {
		r.err = ErrCorrupt
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *binReader) uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.err = ErrCorrupt
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *binReader) varint() int64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Varint(r.b)
	if n <= 0 {
		r.err = ErrCorrupt
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *binReader) str() string {
	n := r.uvarint()
	if r.err != nil || n > uint64(len(r.b)) {
		r.err = ErrCorrupt
		return ""
	}
	return string(r.bytes(int(n)))
}

func (r *binReader) finish() error {
	if r.err != nil || len(r.b) != 0 {
		return ErrCorrupt
	}
	return nil
}
