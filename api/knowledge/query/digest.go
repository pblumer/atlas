package query

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

// Digest is what the security audit log records for a query (ADR-0587 §6): the
// SHA-256 of its canonical JSON, never the answer. Two queries that mean the same
// get the same digest: start ids, edge kinds and result kinds are sets and are
// sorted and made distinct, times are written in UTC, and the deadline is written
// as Go formats the duration it parses to. A deadline that does not parse is kept
// as given; such a query is refused anyway.
func Digest(q Query) string {
	c := Query{Start: set(q.Start), Verification: q.Verification}
	if c.Verification == "" {
		c.Verification = Default
	}
	for _, s := range q.Steps {
		c.Steps = append(c.Steps, Step{Edges: set(s.Edges), Direction: s.Direction, Depth: s.Depth})
	}
	if q.Result != nil {
		c.Result = &Result{Kinds: set(q.Result.Kinds)}
	}
	if q.Time != nil {
		c.Time = &Time{ValidAt: utc(q.Time.ValidAt), KnownAt: utc(q.Time.KnownAt)}
	}
	if q.Bounds != nil {
		b := *q.Bounds
		if d, err := time.ParseDuration(b.Deadline); err == nil {
			b.Deadline = d.String()
		}
		c.Bounds = &b
	}
	raw, _ := json.Marshal(c) // a Query of strings, ints and times always marshals
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// ProjectionDigest is the audit digest of a projection, made canonical as Digest
// makes a query: layers, kinds and applications are sets, and times are in UTC.
func ProjectionDigest(pr Projection) string {
	c := Projection{Layers: set(pr.Layers), Kinds: set(pr.Kinds), Applications: set(pr.Applications), Verification: pr.Verification}
	if c.Verification == "" {
		c.Verification = Default
	}
	if pr.Time != nil {
		c.Time = &Time{ValidAt: utc(pr.Time.ValidAt), KnownAt: utc(pr.Time.KnownAt)}
	}
	raw, _ := json.Marshal(c) // a Projection of strings and times always marshals
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// SearchDigest is the audit digest of a search.
func SearchDigest(q, kind string, limit int) string {
	raw, _ := json.Marshal(struct {
		Q     string `json:"q"`
		Kind  string `json:"kind,omitempty"`
		Limit int    `json:"limit"`
	}{q, kind, limit})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func set(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return slices.Compact(out)
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
