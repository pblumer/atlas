package query

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/objectauth"
)

// Step is one typed step (ADR-0420 §6): an edge-kind set, a direction and a
// depth. Its output is its input together with everything it reached, so the
// step behaves like Cypher's *0..Depth.
type Step struct {
	Edges uint32 `json:"edges"`
	In    bool   `json:"in,omitempty"`
	Depth int    `json:"depth"`
}

// Query is the structured query, written as data. There is no textual form.
type Query struct {
	Start []int32 `json:"start"`
	Steps []Step  `json:"steps"`
	// Result keeps only nodes of these kinds (bitmask of node kinds); 0 keeps all.
	Result uint32 `json:"result,omitempty"`
	// ValidAt is the valid time asserted edges must hold at; 0 means now.
	ValidAt int64 `json:"validAt,omitempty"`
	// KnownAt is the recorded time ("as known at"); 0 means now.
	KnownAt int64 `json:"knownAt,omitempty"`
	// VerifiedOnly drops unverified and disputed asserted edges. By default they
	// are walked and marked (ADR-0586 §5).
	VerifiedOnly bool `json:"verifiedOnly,omitempty"`
	// IncludeRetired walks rejected and superseded edges as well.
	IncludeRetired bool `json:"includeRetired,omitempty"`
	// Budget refuses the query when the estimate exceeds it; 0 never refuses.
	Budget int `json:"budget,omitempty"`
	// VisitCap stops the walk after this many edge visits and marks the answer
	// partial; 0 means no cap.
	VisitCap int `json:"visitCap,omitempty"`
}

// Hit is one node in the answer, with the edge that first reached it (-1 for a
// start) so the caller can show the edge's layer and verification.
type Hit struct {
	Node  int32
	Via   int32
	Depth int
}

// Stop is a restricted placeholder: the visible node the walk stood on and the
// kind of the edge it did not follow. It names nothing about the hidden node and
// is valid for this answer only (ADR-0420 §8, ADR-0587 T2).
type Stop struct {
	From int32
	Kind uint8
}

// Answer is what a query returns.
type Answer struct {
	Nodes    []Hit
	Stops    []Stop
	Visits   int
	Estimate int  // visits of the first authorized hop plus the statistics' estimate of the rest
	Refused  bool // Estimate > Budget; nothing was returned
	Partial  bool // the visit cap or the deadline ended the walk
	Batches  int  // objectauth.Check calls
	Checked  int  // objects decided
}

// ErrNotFound is the answer when no start node is visible: the same as "no such
// node" (ADR-0587 T1).
var ErrNotFound = errors.New("query: no such start node")

// Walker holds generation-stamped scratch for one goroutine.
type Walker struct {
	ix    *Index
	state []uint32
	gen   uint32
	objs  []objectauth.Object
	dec   []objectauth.Decision
	cand  []int32
	via   []int32
	from  []int32
	level []int32
	next  []int32
	front []int32
}

// NewWalker returns scratch for ix.
func NewWalker(ix *Index) *Walker { return &Walker{ix: ix, state: make([]uint32, len(ix.Nodes))} }

func (q *Query) admits(e *Edge) bool {
	if e.Verif == None {
		return true // a current-only layer: as-of does not apply (see ake5-query.md)
	}
	r := q.KnownAt
	if r == 0 {
		r = Now
	}
	if e.Recorded > r {
		return false
	}
	retired := e.Verif == Rejected || (e.Verif == Superseded && e.SupersededAt <= r)
	if retired && !q.IncludeRetired {
		return false
	}
	if q.VerifiedOnly && !(e.Verif == Verified || (e.Verif == Superseded && !retired)) {
		return false
	}
	t := q.ValidAt
	if t == 0 {
		t = Now
	}
	return e.ValidFrom <= t && t < e.ValidTo
}

// authorize decides w.cand in one batch, marks each allowed or denied, and
// returns the allowed ones in w.next together with their edge.
func (w *Walker) authorize(ctx context.Context, az objectauth.Authorizer, p *httpapi.Principal, allowed, denied uint32, a *Answer, depth int) error {
	if len(w.cand) == 0 {
		return nil
	}
	w.objs = w.objs[:0]
	for _, v := range w.cand {
		n := &w.ix.Nodes[v]
		w.objs = append(w.objs, objectauth.Object{Kind: w.ix.Kinds[n.Kind], ID: n.ID})
	}
	if cap(w.dec) < len(w.objs) {
		w.dec = make([]objectauth.Decision, len(w.objs))
	}
	w.dec = w.dec[:len(w.objs)]
	a.Batches++
	a.Checked += len(w.objs)
	if err := objectauth.Check(ctx, az, p, objectauth.See, w.objs, w.dec); err != nil {
		return err
	}
	for i, v := range w.cand {
		if w.dec[i].Allowed() {
			w.state[v] = allowed
			w.next = append(w.next, v)
			a.Nodes = append(a.Nodes, Hit{Node: v, Via: w.via[i], Depth: depth})
		} else {
			w.state[v] = denied
			a.Stops = append(a.Stops, Stop{From: w.from[i], Kind: w.ix.Edges[w.via[i]].Kind})
		}
	}
	return nil
}

// Run answers q for principal p. An authorization error fails the whole query
// (fail closed); a partial answer is only ever one the cap or the deadline cut.
func (w *Walker) Run(ctx context.Context, az objectauth.Authorizer, p *httpapi.Principal, q *Query) (Answer, error) {
	return w.runAt(ctx, az, p, q, w.ix.Version())
}

// runAt answers q over the edges [0, version): the pinned read.
func (w *Walker) runAt(ctx context.Context, az objectauth.Authorizer, p *httpapi.Principal, q *Query, version int32) (Answer, error) {
	var a Answer
	ix := w.ix
	w.gen += 3
	allowed, denied, pending := w.gen, w.gen+1, w.gen+2

	// Starts are authorized like any other node; a hidden start is "not found".
	w.cand, w.via, w.from, w.next = w.cand[:0], w.via[:0], w.from[:0], w.next[:0]
	for _, s := range q.Start {
		if w.state[s] != pending {
			w.state[s] = pending
			w.cand = append(w.cand, s)
			w.via = append(w.via, -1)
			w.from = append(w.from, -1)
		}
	}
	if err := w.authorizeStarts(ctx, az, p, allowed, denied, &a); err != nil {
		return Answer{}, err
	}
	if len(w.next) == 0 {
		return Answer{}, ErrNotFound
	}
	w.front = append(w.front[:0], w.next...)

	firstHop := true
	for si, st := range q.Steps {
		w.level = append(w.level[:0], w.front...)
		for d := 1; d <= st.Depth && len(w.level) > 0; d++ {
			if ctx.Err() != nil {
				a.Partial = true
				return w.finish(a, q), nil
			}
			w.cand, w.via, w.from, w.next = w.cand[:0], w.via[:0], w.from[:0], w.next[:0]
			capped := false
		scan:
			for _, v := range w.level {
				snap, delta := ix.adj(v, st.In)
				for pass, list := range [2][]int32{snap, delta} {
					for _, e := range list {
						if pass == 1 && e >= version {
							break // appended after this query pinned its version
						}
						ed := &ix.Edges[e]
						if st.Edges&(1<<ed.Kind) == 0 {
							continue
						}
						if q.VisitCap > 0 && a.Visits >= q.VisitCap {
							capped = true
							break scan
						}
						a.Visits++
						if !q.admits(ed) {
							continue
						}
						to := ed.To
						if st.In {
							to = ed.From
						}
						switch w.state[to] {
						case allowed, pending:
							continue
						case denied:
							continue // already a placeholder in this answer
						}
						w.state[to] = pending
						w.cand = append(w.cand, to)
						w.via = append(w.via, e)
						w.from = append(w.from, v)
					}
				}
			}
			if err := w.authorize(ctx, az, p, allowed, denied, &a, d); err != nil {
				return Answer{}, err
			}
			w.front = append(w.front, w.next...)
			w.level, w.next = w.next, w.level
			if capped {
				a.Partial = true
				return w.finish(a, q), nil
			}
			if firstHop {
				firstHop = false
				rest := append([]Step{}, q.Steps[si:]...)
				rest[0].Depth -= d
				if rest[0].Depth <= 0 {
					rest = rest[1:]
				}
				a.Estimate = a.Visits + ix.stats.estimate(len(w.front), rest)
				if q.Budget > 0 && a.Estimate > q.Budget {
					return Answer{Refused: true, Estimate: a.Estimate, Visits: a.Visits, Batches: a.Batches, Checked: a.Checked}, nil
				}
			}
		}
	}
	return w.finish(a, q), nil
}

func (w *Walker) authorizeStarts(ctx context.Context, az objectauth.Authorizer, p *httpapi.Principal, allowed, denied uint32, a *Answer) error {
	w.objs = w.objs[:0]
	for _, v := range w.cand {
		n := &w.ix.Nodes[v]
		w.objs = append(w.objs, objectauth.Object{Kind: w.ix.Kinds[n.Kind], ID: n.ID})
	}
	w.dec = append(w.dec[:0], make([]objectauth.Decision, len(w.objs))...)
	a.Batches++
	a.Checked += len(w.objs)
	if err := objectauth.Check(ctx, az, p, objectauth.See, w.objs, w.dec); err != nil {
		return err
	}
	for i, v := range w.cand {
		if w.dec[i].Allowed() {
			w.state[v] = allowed
			w.next = append(w.next, v)
		} else {
			w.state[v] = 0 // a hidden start is "not found"; if the walk reaches it, it is decided again and becomes a placeholder
		}
	}
	return nil
}

// finish applies the result-kind filter. Starts are not part of the result.
func (w *Walker) finish(a Answer, q *Query) Answer {
	if q.Result == 0 {
		return a
	}
	kept := a.Nodes[:0]
	for _, h := range a.Nodes {
		if q.Result&(1<<w.ix.Nodes[h.Node].Kind) != 0 {
			kept = append(kept, h)
		}
	}
	a.Nodes = kept
	return a
}

// EstimateRaw is AKE2's start-aware estimate: the first hop counted on the raw
// index, hidden neighbours included, and the rest from the statistics. It needs
// no authorization, which is exactly why it can disclose a hidden degree.
func (w *Walker) EstimateRaw(q *Query) int {
	if len(q.Steps) == 0 {
		return 0
	}
	st := q.Steps[0]
	visits, reached := 0, 0
	for _, s := range q.Start {
		snap, delta := w.ix.adj(s, st.In)
		for _, list := range [2][]int32{snap, delta} {
			for _, e := range list {
				if st.Edges&(1<<w.ix.Edges[e].Kind) != 0 {
					visits++
					reached++
				}
			}
		}
	}
	rest := append([]Step{}, q.Steps...)
	rest[0].Depth--
	if rest[0].Depth <= 0 {
		rest = rest[1:]
	}
	return visits + w.ix.stats.estimate(len(q.Start)+reached, rest)
}

// Search finds nodes whose name has a token starting with prefix, authorizes
// them in batches of 64, and stops at limit visible hits. Hidden hits are not
// counted or mentioned.
func (w *Walker) Search(ctx context.Context, az objectauth.Authorizer, p *httpapi.Principal, prefix string, limit int) ([]int32, int, error) {
	w.gen += 3
	seen := w.gen
	var out []int32
	checked := 0
	w.cand = w.cand[:0]
	flush := func() error {
		if len(w.cand) == 0 {
			return nil
		}
		w.objs = w.objs[:0]
		for _, v := range w.cand {
			n := &w.ix.Nodes[v]
			w.objs = append(w.objs, objectauth.Object{Kind: w.ix.Kinds[n.Kind], ID: n.ID})
		}
		w.dec = append(w.dec[:0], make([]objectauth.Decision, len(w.objs))...)
		checked += len(w.objs)
		if err := objectauth.Check(ctx, az, p, objectauth.See, w.objs, w.dec); err != nil {
			return err
		}
		for i, v := range w.cand {
			if w.dec[i].Allowed() && len(out) < limit {
				out = append(out, v)
			}
		}
		w.cand = w.cand[:0]
		return nil
	}
	for _, t := range w.ix.tokensWithPrefix(prefix) {
		for _, v := range w.ix.post[t] {
			if w.state[v] == seen {
				continue
			}
			w.state[v] = seen
			w.cand = append(w.cand, v)
			if len(w.cand) == 64 {
				if err := flush(); err != nil {
					return nil, checked, err
				}
				if len(out) >= limit {
					return out, checked, nil
				}
			}
		}
	}
	if err := flush(); err != nil {
		return nil, checked, err
	}
	return out, checked, nil
}

// Digest is what the security audit log records for a query (ADR-0587 §6): a
// hash of its canonical JSON, never the answer.
func Digest(q *Query) string {
	b, _ := json.Marshal(q)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
