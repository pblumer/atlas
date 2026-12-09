package api

// Retention of the knowledge engine's statements (AKE10 PR 13b, ADR-0587 §7).
//
// A statement retired for longer than its kind keeps, superseded or rejected, has
// its content purged and leaves a tombstone: what it said goes, what it was stays
// (who wrote it, when, about which node, its chain and its verification history).
// Every kind is kept by default, policies and verification history included; an
// operator opts a kind in. A live statement, unverified, verified or disputed, is
// never purged by retention. An erasure purges the erased person's statements
// whatever their kind's retention, so their ciphertext leaves the store's files too.

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/logging"
)

// ParseKnowledgeRetention reads --knowledge-retention: comma-separated
// kind=duration pairs, such as "source=8760h,assertion=2160h". A kind is one the
// native store holds (policy, source, assertion), named once; a duration is
// positive, or "keep", every kind's default. Empty keeps everything.
func ParseKnowledgeRetention(spec string) (map[string]time.Duration, error) {
	out := map[string]time.Duration{}
	seen := map[string]bool{}
	for _, pair := range strings.Split(spec, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		kind, value, ok := strings.Cut(pair, "=")
		kind, value = strings.TrimSpace(kind), strings.TrimSpace(value)
		k, known := graphmodel.KindOf(kind)
		switch {
		case !ok:
			return nil, fmt.Errorf("knowledge retention %q: want kind=duration", pair)
		case !known || k.Layer != graphmodel.Asserted:
			return nil, fmt.Errorf("knowledge retention %q: %q is not a kind the knowledge store holds (policy, source, assertion)", pair, kind)
		case seen[kind]:
			return nil, fmt.Errorf("knowledge retention %q: %s is named twice", pair, kind)
		}
		seen[kind] = true
		if value == "keep" {
			continue
		}
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("knowledge retention %q: want a positive duration such as 8760h, or keep", pair)
		}
		out[kind] = d
	}
	return out, nil
}

// WithKnowledgeRetention sets how long a retired statement is kept, by the kind of
// its subject; a kind not named is kept. See ParseKnowledgeRetention.
func WithKnowledgeRetention(r map[string]time.Duration) Option {
	return func(s *Server) { s.knowledgeRetention = r }
}

// knowledgePurged logs a purge that turned statements into tombstones.
func knowledgePurged(r knowledge.PurgeResult) {
	logging.Info(logging.KnowledgePurged, "knowledge statements purged to tombstones",
		slog.Int("retired", r.Retired), slog.Int("erased", r.Erased))
}
