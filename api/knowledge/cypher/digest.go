package cypher

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// Digest is the SHA-256 of a query's text and its parameters, in hex: what the audit
// records instead of either (ADR-0592 §5). JSON writes a map's keys in order, so the
// same parameters give the same digest.
func Digest(text string, params map[string]any) string {
	h := sha256.New()
	h.Write([]byte(text))
	h.Write([]byte{0})
	b, err := json.Marshal(params)
	if err != nil {
		b = []byte(err.Error()) // a value JSON cannot write; it is refused anyway
	}
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}
