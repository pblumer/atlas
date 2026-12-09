package knowledge

import (
	"sync"
	"time"
)

// DefaultProposalQuota is how many proposals one person may make per
// DefaultProposalWindow when the installation sets nothing (ADR-0587 T14).
const (
	DefaultProposalQuota  = 50
	DefaultProposalWindow = time.Hour
)

// Quota is a sliding-window count per key: at most Limit admissions in any Window.
// It is the per-principal proposal quota of ADR-0587 §4. It lives in memory, so a
// restart forgets it; it bounds a burst, it is not an account.
type Quota struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu   sync.Mutex
	hits map[string][]time.Time
}

// NewQuota returns a quota of limit per window, reading the clock from now. A limit
// of zero or less admits nothing.
func NewQuota(limit int, window time.Duration, now func() time.Time) *Quota {
	return &Quota{limit: limit, window: window, now: now, hits: map[string][]time.Time{}}
}

// Admit counts one admission for key if it is within the quota. When it is not, it
// counts nothing and returns how long until the oldest admission leaves the window.
func (q *Quota) Admit(key string) (ok bool, retryAfter time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()
	now := q.now()
	cut := now.Add(-q.window)
	h := q.hits[key]
	i := 0
	for i < len(h) && !h[i].After(cut) {
		i++
	}
	h = h[i:]
	if len(h) >= q.limit {
		q.hits[key] = h
		if len(h) == 0 {
			return false, q.window
		}
		return false, h[0].Sub(cut)
	}
	q.hits[key] = append(h, now)
	return true, 0
}
