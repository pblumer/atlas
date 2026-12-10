package query

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

// Engine answers queries and searches over pinned views of the index. It holds no
// state between calls and is safe for concurrent use.
type Engine struct {
	az      objectauth.Authorizer
	limits  Limits
	now     func() time.Time
	observe Observer
}

// New returns an engine that asks az, bounds queries by limits and reads the clock
// from now. A zero field of limits takes DefaultLimits' value.
func New(az objectauth.Authorizer, limits Limits, now func() time.Time) *Engine {
	if limits.VisitCap <= 0 {
		limits.VisitCap = DefaultLimits.VisitCap
	}
	if limits.Deadline <= 0 {
		limits.Deadline = DefaultLimits.Deadline
	}
	if limits.ScanCap <= 0 {
		limits.ScanCap = DefaultLimits.ScanCap
	}
	if limits.RowCap <= 0 {
		limits.RowCap = DefaultLimits.RowCap
	}
	if limits.ResultCap <= 0 {
		limits.ResultCap = DefaultLimits.ResultCap
	}
	return &Engine{az: az, limits: limits, now: now}
}

// Partial reasons.
const (
	PartialVisitCap = "visit-cap"
	PartialDeadline = "deadline"
)

// Answer is what a query returns. It never counts or names what the caller may not
// see past.
type Answer struct {
	// Nodes reached, in the order they were reached. Starts are not among them.
	Nodes []Node `json:"nodes"`
	// Restricted are the places the walk did not see past.
	Restricted []Restricted `json:"restricted"`
	// Visits counts the edges followed whose ends and statement the caller may see.
	Visits int `json:"visits"`
	// Estimate is the visits after the first hop plus the statistics' estimate of the
	// rest (ADR-0589 §3).
	Estimate int `json:"estimate"`
	// Partial is PartialVisitCap or PartialDeadline when a bound ended the walk.
	Partial string `json:"partial,omitempty"`
	// IndexBuiltAt is when the snapshot the query read was built.
	IndexBuiltAt time.Time `json:"indexBuiltAt"`
}

// Node is one reached node, with the edge that first reached it.
type Node struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Layer string `json:"layer"`
	State string `json:"state"`
	Depth int    `json:"depth"` // levels from the starts, over all steps
	Via   Via    `json:"via"`
	// Current marks a node of a layer with no history in an answer as of a past
	// time: it is as of now, not as of validAt (ADR-0589 §4).
	Current bool `json:"current,omitempty"`
}

// Via is an edge as the answer shows it: from its subject to its object.
type Via struct {
	Edge  string `json:"edge"`
	From  string `json:"from"`
	To    string `json:"to"`
	Layer string `json:"layer"`
	// Assertion, Verification and the valid interval are set for an asserted edge.
	Assertion    string     `json:"assertion,omitempty"`
	Verification string     `json:"verification,omitempty"`
	ValidFrom    *time.Time `json:"validFrom,omitempty"`
	ValidTo      *time.Time `json:"validTo,omitempty"` // absent while open
	Current      bool       `json:"current,omitempty"`
	// Element and ElementType are the BPMN element a calls or uses edge is read
	// from (ADR-draft-knowledge-edges-per-element); absent on every other edge.
	Element     string `json:"element,omitempty"`
	ElementType string `json:"elementType,omitempty"`
}

// Restricted is a placeholder: the visible node the walk stood on, and the kind and
// direction of the edges it did not follow there. It is valid for this answer only.
type Restricted struct {
	At        string `json:"at"`
	Edge      string `json:"edge"`
	Direction string `json:"direction"`
}

// A node's or statement's decision in one query. A node also carries reachedBit
// once the answer holds it.
const (
	undecided uint8 = iota
	pending
	allowed
	denied

	reachedBit uint8 = 0x10
	decision         = reachedBit - 1
)

type placeKey struct {
	at   index.Ref
	edge string
	out  bool
}

// target is a node or, when stmt is set, a statement one batch decides.
type target struct {
	node index.Ref
	stmt native.ID
}

type visit struct {
	from  index.Ref
	e     index.Edge
	depth int // set once the visit reached a node
}

// walk is one query's scratch.
type walk struct {
	ctx      context.Context
	pin      *index.Pin
	who      *httpapi.Principal
	az       objectauth.Authorizer
	plan     *plan
	now      func() time.Time
	deadline time.Time

	node   map[index.Ref]uint8
	stmt   map[native.ID]uint8
	placed map[placeKey]bool
	front  []index.Ref // starts and every node reached, in order
	hits   []visit     // the visit that first reached each node, rendered at the end
	ans    Answer

	// per-level scratch, reused
	visits []visit
	objs   []objectauth.Object
	asked  []target // asked[i] is what objs[i] names
}

// Run answers q for who over pin. It returns ErrInvalid, ErrNotFound, ErrTooLarge
// or ErrAuthorization (wrapped), or the context's error; a bound that ends the walk
// is not an error but a partial answer.
func (e *Engine) Run(ctx context.Context, pin *index.Pin, who *httpapi.Principal, q Query) (Answer, error) {
	start := e.now()
	pl, err := compile(q, e.limits, start)
	if err != nil {
		return Answer{}, err
	}
	w := &walk{
		ctx: ctx, pin: pin, who: who, az: e.az, plan: pl, now: e.now,
		deadline: start.Add(pl.deadline),
		node:     map[index.Ref]uint8{}, stmt: map[native.ID]uint8{}, placed: map[placeKey]bool{},
	}
	w.ans.IndexBuiltAt = pin.BuiltAt()
	if err := w.starts(); err != nil {
		return Answer{}, err
	}
	if err := w.steps(); err != nil {
		return Answer{}, err
	}
	w.finish()
	return w.ans, nil
}

// starts decides the start nodes in one batch. One unknown or hidden start makes
// the whole query "not found".
func (w *walk) starts() error {
	refs := make([]index.Ref, 0, len(w.plan.starts))
	objs := make([]objectauth.Object, 0, len(w.plan.starts))
	for _, id := range w.plan.starts {
		r, ok := w.pin.Lookup(id)
		if !ok {
			return ErrNotFound
		}
		refs = append(refs, r)
		objs = append(objs, object(id))
	}
	dec, err := w.check(objs)
	if err != nil {
		return err
	}
	for i, r := range refs {
		if !dec[i].Allowed() {
			return ErrNotFound
		}
		w.node[r] = allowed | reachedBit
		w.front = append(w.front, r)
	}
	return nil
}

func (w *walk) steps() error {
	depth := 0
	estimated := false
	for si, st := range w.plan.steps {
		level := append([]index.Ref(nil), w.front...)
		for d := 1; d <= st.depth && len(level) > 0; d++ {
			if err := w.ctx.Err(); err != nil {
				return err
			}
			if !w.now().Before(w.deadline) {
				w.ans.Partial = PartialDeadline
				return nil
			}
			depth++
			next, capped, err := w.level(st, level, depth)
			if err != nil {
				return err
			}
			level = next
			if !estimated {
				estimated = true
				w.ans.Estimate = w.ans.Visits + estimate(w.pin.Stats(), len(w.front), w.plan.rest(si, d))
				if !capped && w.ans.Estimate > RefuseFactor*w.plan.visitCap {
					return fmt.Errorf("%w: the estimate of %d visits is above %d, ten times the visit cap of %d",
						ErrTooLarge, w.ans.Estimate, RefuseFactor*w.plan.visitCap, w.plan.visitCap)
				}
			}
			if capped {
				w.ans.Partial = PartialVisitCap
				return nil
			}
		}
	}
	return nil
}

// level walks one level of a step: it collects the edges the filters admit, decides
// every undecided node and statement among them in one batch, and then follows the
// visible edges in order until the visit cap.
func (w *walk) level(st step, level []index.Ref, depth int) (next []index.Ref, capped bool, err error) {
	w.visits, w.objs, w.asked = w.visits[:0], w.objs[:0], w.asked[:0]
	for _, v := range level {
		w.pin.Neighbours(v, st.dir, st.mask, func(e index.Edge) bool {
			if !w.plan.admits(e) {
				return true
			}
			w.visits = append(w.visits, visit{from: v, e: e})
			if _, ok := w.node[e.Other]; !ok {
				w.node[e.Other] = pending
				id, _ := w.pin.Node(e.Other)
				w.asked = append(w.asked, target{node: e.Other})
				w.objs = append(w.objs, object(id))
			}
			if !e.Assertion.IsZero() && w.stmt[e.Assertion] == undecided {
				w.stmt[e.Assertion] = pending
				w.asked = append(w.asked, target{stmt: e.Assertion})
				w.objs = append(w.objs, objectauth.Object{Kind: "assertion", ID: e.Assertion.String()})
			}
			return true
		})
	}
	dec, err := w.check(w.objs)
	if err != nil {
		return nil, false, err
	}
	for i, t := range w.asked {
		if t.stmt.IsZero() {
			w.node[t.node] = verdict(dec[i])
		} else {
			w.stmt[t.stmt] = verdict(dec[i])
		}
	}
	for _, vi := range w.visits {
		state := w.node[vi.e.Other]
		if state&decision != allowed || (!vi.e.Assertion.IsZero() && w.stmt[vi.e.Assertion] != allowed) {
			w.restrict(vi.from, vi.e)
			continue
		}
		if w.ans.Visits >= w.plan.visitCap {
			return next, true, nil
		}
		w.ans.Visits++
		if state&reachedBit == 0 {
			w.node[vi.e.Other] = state | reachedBit
			w.front = append(w.front, vi.e.Other)
			next = append(next, vi.e.Other)
			vi.depth = depth
			w.hits = append(w.hits, vi)
		}
	}
	return next, false, nil
}

// check asks the authorizer once for objs.
func (w *walk) check(objs []objectauth.Object) ([]objectauth.Decision, error) {
	dec := make([]objectauth.Decision, len(objs))
	if err := objectauth.Check(w.ctx, w.az, w.who, objectauth.See, objs, dec); err != nil {
		return nil, wrapAuth(err)
	}
	return dec, nil
}

func wrapAuth(err error) error { return fmt.Errorf("%w: %w", ErrAuthorization, err) }

func verdict(d objectauth.Decision) uint8 {
	if d.Allowed() {
		return allowed
	}
	return denied
}

func (w *walk) restrict(at index.Ref, e index.Edge) {
	k := placeKey{at: at, edge: e.Kind, out: e.Out}
	if w.placed[k] {
		return
	}
	w.placed[k] = true
	id, _ := w.pin.Node(at)
	w.ans.Restricted = append(w.ans.Restricted, Restricted{At: id.String(), Edge: e.Kind, Direction: direction(e.Out)})
}

func direction(out bool) string {
	if out {
		return "out"
	}
	return "in"
}

func (w *walk) render(vi visit) Node {
	id, state := w.pin.Node(vi.e.Other)
	kind := id.Kind()
	n := Node{ID: id.String(), Kind: kind, Layer: string(layers[kind]), State: state.String(), Depth: vi.depth,
		Via: viaOf(w.pin, vi.from, vi.e, w.plan.past)}
	if w.plan.past {
		n.Current = layers[kind] != graphmodel.Asserted
	}
	return n
}

// viaOf renders e, an edge at from, from its subject to its object. past marks an
// owner's edge as current in an answer as of a past time (ADR-0589 §4).
func viaOf(pin *index.Pin, from index.Ref, e index.Edge, past bool) Via {
	at, _ := pin.Node(from)
	other, _ := pin.Node(e.Other)
	edgeLayer := layers[e.Kind]
	via := Via{Edge: e.Kind, From: at.String(), To: other.String(), Layer: string(edgeLayer), Current: past && edgeLayer != graphmodel.Asserted,
		Element: e.Element, ElementType: e.ElementType}
	if !e.Out {
		via.From, via.To = via.To, via.From
	}
	if !e.Assertion.IsZero() {
		a := e.Attrs
		via.Assertion = e.Assertion.String()
		via.Verification = a.Verification.String()
		vf := time.Unix(0, a.ValidFrom).UTC()
		via.ValidFrom = &vf
		if a.ValidTo != native.OpenValidTo {
			vt := time.Unix(0, a.ValidTo).UTC()
			via.ValidTo = &vt
		}
	}
	return via
}

// layers holds the layer of every declared node and edge kind; the two share no name.
var layers = func() map[string]graphmodel.Layer {
	m := map[string]graphmodel.Layer{}
	for _, k := range graphmodel.Kinds() {
		m[k.Name] = k.Layer
	}
	for _, e := range catalogue {
		m[e.Name] = e.Layer
	}
	return m
}()

// finish renders the nodes of the result kinds and makes the lists non-nil for JSON.
func (w *walk) finish() {
	w.ans.Nodes = make([]Node, 0, len(w.hits))
	for _, vi := range w.hits {
		if w.plan.kinds != nil {
			if id, _ := w.pin.Node(vi.e.Other); !w.plan.kinds[id.Kind()] {
				continue
			}
		}
		w.ans.Nodes = append(w.ans.Nodes, w.render(vi))
	}
	if w.ans.Restricted == nil {
		w.ans.Restricted = []Restricted{}
	}
}

// admits reports whether the time and verification filters let an edge through.
// An owner's edge is a current fact and always passes (ADR-0589 §4).
func (p *plan) admits(e index.Edge) bool {
	if e.Assertion.IsZero() {
		return true
	}
	a := e.Attrs
	switch {
	case a.Verification == native.VerificationRejected,
		a.Verification == native.VerificationSuperseded,
		a.SupersededAt != 0:
		if p.mode != IncludeRetired {
			return false
		}
	case a.Verification != native.VerificationVerified:
		if p.mode == VerifiedOnly {
			return false
		}
	}
	return a.ValidFrom <= p.validAt && p.validAt < a.ValidTo
}

// rest is what remains of the plan after depth d of step si.
func (p *plan) rest(si, d int) []step {
	rest := append([]step(nil), p.steps[si:]...)
	rest[0].depth -= d
	if rest[0].depth == 0 {
		rest = rest[1:]
	}
	return rest
}

// object names id for objectauth: its kind, and its identity without the kind.
func object(id graphmodel.ID) objectauth.Object {
	return objectauth.Object{Kind: id.Kind(), ID: strings.TrimPrefix(id.String(), id.Kind()+":")}
}
