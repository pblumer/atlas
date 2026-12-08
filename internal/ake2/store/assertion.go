// Package store is AKE2's throwaway comparison of two layouts for the
// native-assertion store (ADR-0584, ADR-0403 amendment, ADR-0586): Pebble with
// secondary-index keys, and an append-only segment file with in-memory indexes.
// Both keep their own journal; neither touches the engine WAL.
package store

import (
	"encoding/binary"
	"errors"
	"math"
)

// ID is an assertion id: a time-ordered 16-byte value (UUIDv7-shaped).
type ID [16]byte

// Open is the open end of a valid-time interval.
const Open = math.MaxInt64

// Assertion is ADR-0586's statement shape, reduced to what the storage
// comparison needs. Qualifiers are an opaque blob.
type Assertion struct {
	ID         ID
	Subject    string
	Predicate  string
	Object     string
	Literal    bool
	Qualifiers []byte
	ValidFrom  int64
	ValidTo    int64 // exclusive; Open when unbounded
	RecordedAt int64
	Supersedes ID // zero when it supersedes nothing
	By         string
	Prov       uint8
	Verif      uint8
	Ontology   uint16
}

// Store is what both layouts implement.
type Store interface {
	// Append makes a batch durable (fsync) before it returns.
	Append(batch []Assertion) error
	Get(id ID) (Assertion, bool, error)
	// BySubject returns the ids of every assertion with that subject.
	BySubject(subject string) ([]ID, error)
	// ByPredicateObject returns ids with that predicate and object.
	ByPredicateObject(pred, obj string) ([]ID, error)
	// AsOf returns the assertion on (subject, predicate) that is not superseded
	// and whose valid time contains t.
	AsOf(subject, pred string, t int64) (Assertion, bool, error)
	// Chain walks Supersedes from id back to the first statement.
	Chain(id ID) ([]ID, error)
	Close() error
}

var errCorrupt = errors.New("store: corrupt record")

func putStr(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

func encode(b []byte, a *Assertion) []byte {
	b = append(b, a.ID[:]...)
	b = putStr(b, a.Subject)
	b = putStr(b, a.Predicate)
	b = putStr(b, a.Object)
	lit := byte(0)
	if a.Literal {
		lit = 1
	}
	b = append(b, lit, a.Prov, a.Verif)
	b = binary.AppendUvarint(b, uint64(a.Ontology))
	b = binary.AppendUvarint(b, uint64(len(a.Qualifiers)))
	b = append(b, a.Qualifiers...)
	b = binary.AppendVarint(b, a.ValidFrom)
	b = binary.AppendVarint(b, a.ValidTo)
	b = binary.AppendVarint(b, a.RecordedAt)
	b = append(b, a.Supersedes[:]...)
	return putStr(b, a.By)
}

type reader struct {
	b   []byte
	err error
}

func (r *reader) bytes(n int) []byte {
	if r.err != nil || n < 0 || n > len(r.b) {
		r.err = errCorrupt
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) uvarint() uint64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.err = errCorrupt
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) varint() int64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Varint(r.b)
	if n <= 0 {
		r.err = errCorrupt
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *reader) str(intern func([]byte) string) string {
	n := int(r.uvarint())
	b := r.bytes(n)
	if intern != nil {
		return intern(b)
	}
	return string(b)
}

func decode(b []byte, intern func([]byte) string) (Assertion, error) {
	var a Assertion
	r := &reader{b: b}
	copy(a.ID[:], r.bytes(16))
	a.Subject = r.str(intern)
	a.Predicate = r.str(intern)
	a.Object = r.str(intern)
	flags := r.bytes(3)
	if r.err == nil {
		a.Literal, a.Prov, a.Verif = flags[0] == 1, flags[1], flags[2]
	}
	a.Ontology = uint16(r.uvarint())
	if q := r.bytes(int(r.uvarint())); len(q) > 0 {
		a.Qualifiers = append([]byte(nil), q...)
	}
	a.ValidFrom = r.varint()
	a.ValidTo = r.varint()
	a.RecordedAt = r.varint()
	copy(a.Supersedes[:], r.bytes(16))
	a.By = r.str(intern)
	return a, r.err
}
