package native

import "encoding/binary"

// Key-family prefix bytes (ADR-0588 §1, §5).
//
// All secondary scan families except predicate+object ('o') start with the
// subject's canonical identity (or the assertion id for verification history),
// preserving the partition seam for AKE3. String components are separated by
// 0x00 and validated not to contain embedded NUL bytes on write.
const (
	familyRecord          byte = 'a' // a\x00<id>                        -> encoded Assertion
	familySubject         byte = 's' // s\x00<subject>\x00<id>           -> empty
	familyPredicateObject byte = 'o' // o\x00<pred>\x00<obj>\x00<id>     -> empty
	familyValid           byte = 'v' // v\x00<subject>\x00<pred>\x00<id> -> validFrom(8)+validTo(8)
	familySuperseded      byte = 'x' // x\x00<supersededID>              -> successorID(16)
	familyVerification    byte = 'r' // r\x00<assertionID><verifID>      -> encoded VerificationRecord
	familyIdempotency     byte = 'k' // k\x00<scope>\x00<key>            -> digestLen(2)+digest+id(16)
	familySourceItem      byte = 'i' // i\x00<source>\x00<item>          -> digestLen(2)+digest+id(16)
	familyMeta            byte = 'm' // m\x00<name>                      -> bytes
	familyExtension       byte = 'e' // e\x00<id>                        -> encoded ExtensionRecord

	idempScopeAssertion    byte = 'a'
	idempScopeVerification byte = 'v'
	// The scopes of an extension's proposal and decision keys.
	idempScopeExtension         byte = 'e'
	idempScopeExtensionDecision byte = 'd'

	metaLastRecordedAt = "last_recorded_at"
	// metaInstallation counts the verified extensions.
	metaInstallation = "installation"
)

func buildKey(family byte, parts ...[]byte) []byte {
	size := 1
	for _, p := range parts {
		size += 1 + len(p)
	}
	k := make([]byte, 0, size)
	k = append(k, family)
	for _, p := range parts {
		k = append(k, 0)
		k = append(k, p...)
	}
	return k
}

func keyRecord(id ID) []byte {
	return buildKey(familyRecord, id[:])
}

func prefixAllRecords() []byte {
	return []byte{familyRecord, 0}
}

func keySubject(subject string, id ID) []byte {
	return buildKey(familySubject, []byte(subject), id[:])
}

func prefixSubject(subject string) []byte {
	return buildKey(familySubject, []byte(subject), nil)
}

func keyPredicateObject(pred, obj string, id ID) []byte {
	return buildKey(familyPredicateObject, []byte(pred), []byte(obj), id[:])
}

func prefixPredicateObject(pred, obj string) []byte {
	return buildKey(familyPredicateObject, []byte(pred), []byte(obj), nil)
}

func keyValid(subject, pred string, id ID) []byte {
	return buildKey(familyValid, []byte(subject), []byte(pred), id[:])
}

func prefixValid(subject, pred string) []byte {
	return buildKey(familyValid, []byte(subject), []byte(pred), nil)
}

func keySuperseded(id ID) []byte {
	return buildKey(familySuperseded, id[:])
}

func keyVerification(assertionID, verifID ID) []byte {
	k := make([]byte, 2+32)
	k[0] = familyVerification
	k[1] = 0
	copy(k[2:18], assertionID[:])
	copy(k[18:34], verifID[:])
	return k
}

func prefixVerifications(assertionID ID) []byte {
	k := make([]byte, 2+16)
	k[0] = familyVerification
	k[1] = 0
	copy(k[2:18], assertionID[:])
	return k
}

func keyIdempotency(scope byte, key string) []byte {
	return buildKey(familyIdempotency, []byte{scope}, []byte(key))
}

func keySourceItem(source, item string) []byte {
	return buildKey(familySourceItem, []byte(source), []byte(item))
}

func keyMeta(name string) []byte {
	return buildKey(familyMeta, []byte(name))
}

func prefixUpperBound(prefix []byte) []byte {
	u := append([]byte(nil), prefix...)
	for i := len(u) - 1; i >= 0; i-- {
		u[i]++
		if u[i] != 0 {
			return u
		}
	}
	return nil
}

func extractTrailingID(k []byte) ID {
	var id ID
	copy(id[:], k[len(k)-16:])
	return id
}

func encodeValidInterval(from, to int64) [16]byte {
	var buf [16]byte
	binary.BigEndian.PutUint64(buf[:8], uint64(from))
	binary.BigEndian.PutUint64(buf[8:], uint64(to))
	return buf
}

func decodeValidInterval(b []byte) (int64, int64, error) {
	if len(b) != 16 {
		return 0, 0, ErrCorrupt
	}
	from := int64(binary.BigEndian.Uint64(b[:8]))
	to := int64(binary.BigEndian.Uint64(b[8:]))
	return from, to, nil
}

func encodeIdempotencyValue(digest string, id ID) []byte {
	out := make([]byte, 2+len(digest)+16)
	binary.BigEndian.PutUint16(out[:2], uint16(len(digest)))
	copy(out[2:], digest)
	copy(out[2+len(digest):], id[:])
	return out
}

func decodeIdempotencyValue(b []byte) (string, ID, error) {
	if len(b) < 2+16 {
		return "", ID{}, ErrCorrupt
	}
	n := int(binary.BigEndian.Uint16(b[:2]))
	if len(b) != 2+n+16 {
		return "", ID{}, ErrCorrupt
	}
	var id ID
	copy(id[:], b[2+n:])
	return string(b[2 : 2+n]), id, nil
}
