package query

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

// chunkRows is how many rows one operator hands the next at a time. Rows flow through
// the plan a chunk at a time, so an expansion decides the nodes and statements of a
// whole chunk in one batch, and a bound that ends the query keeps every row that was
// already complete.
const chunkRows = 256

// op is one operator of the physical plan: it reads a chunk of rows and adds what it
// makes to its outbox, which hands them to the next operator.
type op func(in [][]any, o *outbox) error

// pipe is a physical plan: its operators, and where the last one's rows go. The main
// pipe ends in the answer; an OPTIONAL MATCH or an EXISTS runs a pipe of its own.
type pipe struct {
	ops  []op
	sink func([][]any) error
	// cut: the operators before it need no more rows, because a LIMIT is met or an
	// EXISTS has its answer.
	cut int
	// barriers are the operators that need all their rows before they make any:
	// aggregation and ORDER BY. They run, in order, once the rows before them are
	// all made.
	barriers []barrier
}

type barrier struct {
	at     int
	finish func() [][]any
}

// matcher is one pattern query's scratch.
type matcher struct {
	ctx      context.Context
	pin      *index.Pin
	who      *httpapi.Principal
	az       objectauth.Authorizer
	q        PatternQuery
	p        plan
	lim      Limits
	now      func() time.Time
	deadline time.Time

	node  map[index.Ref]uint8 // allowed or denied, once decided
	stmt  map[native.ID]uint8
	objs  []objectauth.Object
	asked []target

	observe Observer
	obsNode map[index.Ref]ObservedNode
	obsRel  map[relKey]any

	main  *pipe
	subs  map[*PatternClause]*pipe // the EXISTS pipes, built when first needed
	sub   func(Exists, []any) bool // decides an EXISTS: exists, or a test's evaluator
	width int                      // a row's slots: the query's, and one tag per OPTIONAL MATCH

	visits  int
	scanned int
	rows    int
	partial string
	strict  bool   // the query aggregates, orders, negates or matches optionally
	refused string // the bound a strict query reached
	err     error  // the first error of an EXISTS, which an expression cannot return
	full    bool   // the row cap is reached: no more rows are made, and those made go on
	stop    bool   // the plan ends: nothing more reaches the result
	results [][]any
}

// Match answers q for who over pin, over the graph as who may see it. It returns
// ErrInvalid or ErrAuthorization (wrapped), or the context's error. A bound that ends
// a plain match is not an error but a partial answer; a query that aggregates,
// orders, negates or matches optionally is refused with ErrTooLarge at any bound but
// the result cap, since its answer would be wrong rather than short.
func (e *Engine) Match(ctx context.Context, pin *index.Pin, who *httpapi.Principal, q PatternQuery) (PatternAnswer, error) {
	start := e.now()
	if err := validatePattern(q); err != nil {
		return PatternAnswer{}, err
	}
	if e.observe == nil && readsObserved(q) {
		return PatternAnswer{}, invalid("the query reads an observed property, and this engine has no observed numbers")
	}
	m := &matcher{
		observe: e.observe, obsNode: map[index.Ref]ObservedNode{}, obsRel: map[relKey]any{},
		ctx: ctx, pin: pin, who: who, az: e.az, q: q, lim: e.limits, now: e.now,
		p:        plan{validAt: start.UnixNano(), mode: Default},
		deadline: start.Add(e.limits.Deadline),
		node:     map[index.Ref]uint8{}, stmt: map[native.ID]uint8{},
		subs: map[*PatternClause]*pipe{},
	}
	m.sub = m.exists
	if err := m.p.filters(q.Time, q.Verification, start); err != nil {
		return PatternAnswer{}, err
	}
	m.build()
	if err := m.run(m.main, [][]any{make([]any, m.width)}); err != nil {
		return PatternAnswer{}, err
	}
	if m.err != nil {
		return PatternAnswer{}, m.err
	}
	if m.refused != "" {
		return PatternAnswer{}, fmt.Errorf("%w: the query reached its %s before it could aggregate, order, negate or match optionally; start it from fewer nodes", ErrTooLarge, m.refused)
	}
	return m.answer(), nil
}

// strictQuery reports whether q aggregates, orders, negates or matches optionally.
func strictQuery(q PatternQuery) bool {
	strict := false
	var expr func(e Expr)
	var clause func(c PatternClause)
	proj := func(p ProjectionStep) {
		strict = strict || p.Distinct || len(p.OrderBy) > 0
		for _, c := range p.Columns {
			_, agg := c.Expr.(Agg)
			strict = strict || agg
			expr(c.Expr)
		}
		for _, k := range p.OrderBy {
			expr(k.Expr)
		}
		for _, w := range p.Where {
			expr(w)
		}
	}
	expr = func(e Expr) {
		switch e := e.(type) {
		case Exists:
			strict = true
		case ListOf:
			for _, x := range e.Items {
				expr(x)
			}
		case Op:
			expr(e.L)
			expr(e.R)
		case Not:
			expr(e.X)
		case Neg:
			expr(e.X)
		case Null:
			expr(e.X)
		case Agg:
			if e.X != nil {
				expr(e.X)
			}
		}
	}
	clause = func(c PatternClause) {
		strict = strict || c.Optional
		if c.With != nil {
			proj(*c.With)
		}
		for _, w := range c.Where {
			expr(w)
		}
	}
	for _, c := range q.Clauses {
		clause(c)
	}
	proj(q.Return)
	return strict
}

// build makes the main pipe: each clause's operators, then RETURN's.
func (m *matcher) build() {
	m.strict = strictQuery(m.q)
	m.main = &pipe{sink: m.collect}
	bound := make([]bool, len(m.q.Slots))
	tag := len(m.q.Slots)
	for i := range m.q.Clauses {
		c := &m.q.Clauses[i]
		switch {
		case c.With != nil:
			m.project(m.main, c.With, bound)
		case c.Optional:
			m.main.ops = append(m.main.ops, m.optional(c, bound, tag))
			tag++
		default:
			m.clause(m.main, c, bound)
		}
	}
	m.project(m.main, &m.q.Return, bound)
	m.width = tag
}

// clause adds one MATCH's operators to p. Each pattern starts at an anchor: a node
// already bound, else one the WHERE names by id, else one with a kind, else its first
// node. It expands from there to the right and then to the left, and each WHERE
// conjunct runs as soon as everything it reads is bound. A node bound before the
// clause that is null (an OPTIONAL MATCH found nothing) matches nothing.
func (m *matcher) clause(p *pipe, c *PatternClause, bound []bool) {
	var present []int
	for _, ch := range c.Chains {
		for _, n := range ch.Nodes {
			if bound[n.Slot] && !slices.Contains(present, n.Slot) {
				present = append(present, n.Slot)
			}
		}
	}
	if len(present) > 0 {
		p.ops = append(p.ops, m.present(present))
	}
	placed := make([]bool, len(c.Where))
	place := func() {
		for i, w := range c.Where {
			ready := true
			w.slots(func(s int) { ready = ready && bound[s] })
			if !placed[i] && ready {
				placed[i] = true
				p.ops = append(p.ops, m.filter(w))
			}
		}
	}
	place()
	var rels []int // the relationship slots this clause bound so far
	for _, ch := range c.Chains {
		a := anchor(ch, c.Where, bound)
		n := ch.Nodes[a]
		switch id, byID := idOf(n.Slot, c.Where); {
		case bound[n.Slot]:
			if len(n.Kinds) > 0 {
				p.ops = append(p.ops, m.kindCheck(n))
			}
		case byID:
			p.ops = append(p.ops, m.lookup(n, id))
		default:
			p.ops = append(p.ops, m.scan(n))
		}
		bound[n.Slot] = true
		place()
		hop := func(i int, leftward bool) {
			from, to := ch.Nodes[i], ch.Nodes[i+1]
			if leftward {
				from, to = to, from
			}
			p.ops = append(p.ops, m.expand(from, ch.Rels[i], to, leftward, slices.Clone(rels)))
			rels = append(rels, ch.Rels[i].Slot)
			bound[ch.Rels[i].Slot], bound[to.Slot] = true, true
			place()
		}
		for i := a; i < len(ch.Rels); i++ {
			hop(i, false)
		}
		for i := a - 1; i >= 0; i-- {
			hop(i, true)
		}
		if ch.Path >= 0 {
			p.ops = append(p.ops, m.path(ch))
			bound[ch.Path] = true
			place()
		}
	}
}

// anchor picks where a pattern starts.
func anchor(ch Chain, where []Expr, bound []bool) int {
	for i, n := range ch.Nodes {
		if bound[n.Slot] {
			return i
		}
	}
	for i, n := range ch.Nodes {
		if _, ok := idOf(n.Slot, where); ok {
			return i
		}
	}
	for i, n := range ch.Nodes {
		if len(n.Kinds) > 0 {
			return i
		}
	}
	return 0
}

// idOf finds a conjunct "slot.id = 'kind:identity'", either way round.
func idOf(slot int, where []Expr) (string, bool) {
	for _, w := range where {
		o, ok := w.(Op)
		if !ok || o.Op != "=" {
			continue
		}
		for _, pair := range [][2]Expr{{o.L, o.R}, {o.R, o.L}} {
			p, isProp := pair[0].(PropOf)
			c, isConst := pair[1].(Const)
			if s, isString := c.Value.(string); isProp && isConst && isString && p.Slot == slot && p.Key == "id" {
				return s, true
			}
		}
	}
	return "", false
}

// run feeds rows through p, then lets its barriers finish in order.
func (m *matcher) run(p *pipe, rows [][]any) error {
	p.cut = 0
	if err := m.feed(p, 0, rows); err != nil {
		return err
	}
	for _, b := range p.barriers {
		if m.stop {
			return nil
		}
		out := b.finish()
		for len(out) > 0 {
			n := min(chunkRows, len(out))
			if err := m.feed(p, b.at+1, out[:n]); err != nil {
				return err
			}
			out = out[n:]
		}
	}
	return nil
}

// feed hands rows to p's operator i, or to its sink after the last.
func (m *matcher) feed(p *pipe, i int, rows [][]any) error {
	if m.stop || len(rows) == 0 || i < p.cut {
		return nil
	}
	if err := m.tick(); err != nil || m.stop {
		return err
	}
	if i == len(p.ops) {
		return p.sink(rows)
	}
	o := &outbox{m: m, p: p, at: i}
	if err := p.ops[i](rows, o); err != nil {
		return err
	}
	return o.flush()
}

// collect is the main pipe's sink: the answer's rows, up to the result cap.
func (m *matcher) collect(rows [][]any) error {
	for _, r := range rows {
		if len(m.results) == m.lim.ResultCap {
			m.end(PartialResultCap)
			return nil
		}
		m.results = append(m.results, r)
	}
	return nil
}

// tick ends the query on a cancelled context, and the plan at the deadline.
func (m *matcher) tick() error {
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if !m.now().Before(m.deadline) {
		m.end(PartialDeadline)
	}
	return nil
}

// mark records the first bound reached; end also stops the plan. A strict query
// stops and is refused at every bound but the result cap.
func (m *matcher) mark(reason string) {
	if m.strict && reason != PartialResultCap {
		if m.refused == "" {
			m.refused = reason
		}
		m.stop = true
		return
	}
	if m.partial == "" {
		m.partial = reason
	}
}

func (m *matcher) end(reason string) {
	m.mark(reason)
	m.stop = true
}

// fail ends the query with err, from where it cannot be returned.
func (m *matcher) fail(err error) {
	if m.err == nil {
		m.err = err
	}
	m.stop = true
}

// made counts a new intermediate row. At the row cap it makes no more, and the rows
// already made still run to the end of the plan.
func (m *matcher) made() bool {
	if m.rows == m.lim.RowCap {
		m.mark(PartialRowCap)
		m.full = true
		return false
	}
	m.rows++
	return true
}

// outbox collects an operator's rows and hands them on a chunk at a time. The first
// error a later operator returns ends the plan, and flush reports it.
type outbox struct {
	m   *matcher
	p   *pipe
	at  int
	buf [][]any
	err error
}

// done reports whether the operator should make no more rows.
func (o *outbox) done() bool {
	return o.err != nil || o.m.stop || o.m.full || o.p.cut > o.at
}

func (o *outbox) add(row []any) {
	o.buf = append(o.buf, row)
	if len(o.buf) == chunkRows {
		o.send()
	}
}

func (o *outbox) send() {
	buf := o.buf
	o.buf = nil
	if o.err == nil {
		if o.err = o.m.feed(o.p, o.at+1, buf); o.err != nil {
			o.m.stop = true
		}
	}
}

func (o *outbox) flush() error {
	o.send()
	return o.err
}

// extend adds a copy of row with the given slots set, if the row cap allows one
// more row.
func (m *matcher) extend(o *outbox, row []any, sets ...any) {
	if !m.made() {
		return
	}
	nr := slices.Clone(row)
	for i := 0; i < len(sets); i += 2 {
		nr[sets[i].(int)] = sets[i+1]
	}
	o.add(nr)
}

// ask queues the node and statement of e for the next decision.
func (m *matcher) ask(e index.Edge) {
	if m.node[e.Other] == undecided {
		m.node[e.Other] = pending
		id, _ := m.pin.Node(e.Other)
		m.asked = append(m.asked, target{node: e.Other})
		m.objs = append(m.objs, object(id))
	}
	if !e.Assertion.IsZero() && m.stmt[e.Assertion] == undecided {
		m.stmt[e.Assertion] = pending
		m.asked = append(m.asked, target{stmt: e.Assertion})
		m.objs = append(m.objs, objectauth.Object{Kind: "assertion", ID: e.Assertion.String()})
	}
}

// settle decides everything asked, in one batch.
func (m *matcher) settle() error {
	if len(m.objs) == 0 {
		return nil
	}
	dec := make([]objectauth.Decision, len(m.objs))
	if err := objectauth.Check(m.ctx, m.az, m.who, objectauth.See, m.objs, dec); err != nil {
		return wrapAuth(err)
	}
	for i, t := range m.asked {
		if t.stmt.IsZero() {
			m.node[t.node] = verdict(dec[i])
		} else {
			m.stmt[t.stmt] = verdict(dec[i])
		}
	}
	m.objs, m.asked = m.objs[:0], m.asked[:0]
	return nil
}

// visible reports whether e's other end and its statement may be seen.
func (m *matcher) visible(e index.Edge) bool {
	return m.node[e.Other] == allowed && (e.Assertion.IsZero() || m.stmt[e.Assertion] == allowed)
}

func kindSet(kinds []string) map[string]bool {
	if len(kinds) == 0 {
		return nil
	}
	set := map[string]bool{}
	for _, k := range kinds {
		set[k] = true
	}
	return set
}

func (m *matcher) kindOK(kinds map[string]bool, r index.Ref) bool {
	if kinds == nil {
		return true
	}
	id, _ := m.pin.Node(r)
	return kinds[id.Kind()]
}

// present keeps the rows whose slots are not null.
func (m *matcher) present(slots []int) op {
	return func(in [][]any, o *outbox) error {
		for _, row := range in {
			if !slices.ContainsFunc(slots, func(s int) bool { return row[s] == nil }) {
				o.add(row)
			}
		}
		return nil
	}
}

func (m *matcher) filter(w Expr) op {
	return func(in [][]any, o *outbox) error {
		m.prefetch([]Expr{w}, in)
		for _, row := range in {
			if w.eval(&rowCtx{m: m, row: row}) == true {
				o.add(row)
			}
		}
		return nil
	}
}

func (m *matcher) kindCheck(n NodeStep) op {
	kinds := kindSet(n.Kinds)
	return func(in [][]any, o *outbox) error {
		for _, row := range in {
			if m.kindOK(kinds, row[n.Slot].(index.Ref)) {
				o.add(row)
			}
		}
		return nil
	}
}

// lookup binds n to the node with id, when it exists, is of n's kinds and may be
// seen. An unknown or hidden id matches nothing, like a node that is not there.
func (m *matcher) lookup(n NodeStep, id string) op {
	kinds := kindSet(n.Kinds)
	return func(in [][]any, o *outbox) error {
		gid, err := graphmodel.Parse(id)
		if err != nil {
			return nil
		}
		r, ok := m.pin.Lookup(gid)
		if !ok || !m.kindOK(kinds, r) {
			return nil
		}
		if m.node[r] == undecided {
			m.node[r] = pending
			m.asked = append(m.asked, target{node: r})
			m.objs = append(m.objs, object(gid))
			if err := m.settle(); err != nil {
				return err
			}
		}
		if m.node[r] != allowed {
			return nil
		}
		for _, row := range in {
			m.extend(o, row, n.Slot, r)
		}
		return nil
	}
}

// scan binds n to every visible node of its kinds, in the index's order, deciding
// them in batches the first time it runs. It decides at most the scan cap's visible
// nodes, and marks the answer partial when there were more.
func (m *matcher) scan(n NodeStep) op {
	kinds := kindSet(n.Kinds)
	var found []index.Ref
	done := false
	return func(in [][]any, o *outbox) error {
		if !done {
			done = true
			var err error
			if found, err = m.scanned1(kinds); err != nil {
				return err
			}
		}
		for _, row := range in {
			for _, r := range found {
				if o.done() {
					return nil
				}
				m.extend(o, row, n.Slot, r)
			}
		}
		return nil
	}
}

func (m *matcher) scanned1(kinds map[string]bool) ([]index.Ref, error) {
	var found, batch []index.Ref
	flush := func() (bool, error) {
		if err := m.settle(); err != nil {
			return false, err
		}
		for _, r := range batch {
			if m.node[r] != allowed {
				continue
			}
			if m.scanned == m.lim.ScanCap {
				m.mark(PartialScanCap)
				return false, nil
			}
			m.scanned++
			found = append(found, r)
		}
		batch = batch[:0]
		return true, m.tick()
	}
	for i := range m.pin.Len() {
		r := index.Ref(i)
		if !m.kindOK(kinds, r) {
			continue
		}
		batch = append(batch, r)
		if m.node[r] == undecided {
			m.node[r] = pending
			id, _ := m.pin.Node(r)
			m.asked = append(m.asked, target{node: r})
			m.objs = append(m.objs, object(id))
		}
		if len(batch) == projectionBatch {
			more, err := flush()
			if err != nil || !more || m.stop {
				return found, err
			}
		}
	}
	_, err := flush()
	return found, err
}

// partway is one partial binding of an expansion: the row, the node it stands on, and
// the relationships and nodes walked so far, in walking order.
type partway struct {
	row   []any
	at    index.Ref
	rels  []relVal
	nodes []index.Ref
}

// expand follows r from the bound node from to to, one level of every row of a chunk
// at a time, deciding each level's nodes and statements in one batch. A relationship
// is used once per row in a clause (prior holds the clause's relationship slots
// bound before this one). Every visible relationship followed is a visit, and at the
// visit cap no more are followed.
func (m *matcher) expand(from NodeStep, r RelStep, to NodeStep, leftward bool, prior []int) op {
	mask := index.AllKinds
	if len(r.Kinds) > 0 {
		mask, _ = index.MaskOf(r.Kinds...) // validated
	}
	dir := r.Dir
	if leftward && dir != graphmodel.Both {
		dir = graphmodel.Out + graphmodel.In - dir
	}
	kinds := kindSet(to.Kinds)
	return func(in [][]any, o *outbox) error {
		front := make([]partway, 0, len(in))
		for _, row := range in {
			front = append(front, partway{row: row, at: row[from.Slot].(index.Ref)})
		}
		if r.Min == 0 {
			for _, s := range front {
				m.bind(o, s, r, to, kinds, leftward)
			}
		}
		type cand struct {
			at int
			e  index.Edge
		}
		var cands []cand
		for d := 1; d <= r.Max && len(front) > 0 && !o.done(); d++ {
			if err := m.tick(); err != nil {
				return err
			}
			cands = cands[:0]
			for i, s := range front {
				m.pin.Neighbours(s.at, dir, mask, func(e index.Edge) bool {
					if m.p.admits(e) {
						cands = append(cands, cand{i, e})
						m.ask(e)
					}
					return true
				})
			}
			if err := m.settle(); err != nil {
				return err
			}
			var next []partway
			for _, c := range cands {
				s := front[c.at]
				rv := relVal{from: s.at, e: c.e}
				if !m.visible(c.e) || !m.relOK(r, rv) || !unique(rv, s, prior) {
					continue
				}
				if m.visits == m.lim.VisitCap {
					m.mark(PartialVisitCap)
					continue
				}
				m.visits++
				nx := partway{row: s.row, at: c.e.Other, rels: append(slices.Clip(s.rels), rv), nodes: append(slices.Clip(s.nodes), c.e.Other)}
				if d >= r.Min {
					m.bind(o, nx, r, to, kinds, leftward)
				}
				if d < r.Max {
					next = append(next, nx)
				}
			}
			front = next
		}
		return nil
	}
}

// relOK applies a relationship's property map.
func (m *matcher) relOK(r RelStep, rv relVal) bool {
	for _, p := range r.Props {
		if equal3(relProp(rv, p.Key), p.Value.eval(&rowCtx{m: m})) != true {
			return false
		}
	}
	return true
}

// unique reports whether rv is used neither earlier on this path nor by another
// relationship the clause bound in the row.
func unique(rv relVal, s partway, prior []int) bool {
	k := rv.key()
	for _, x := range s.rels {
		if x.key() == k {
			return false
		}
	}
	for _, slot := range prior {
		switch v := s.row[slot].(type) {
		case relVal:
			if v.key() == k {
				return false
			}
		case hopsVal:
			for _, x := range v.rels {
				if x.key() == k {
					return false
				}
			}
		}
	}
	return true
}

// bind completes an expansion: the node reached must be of to's kinds, and the node
// already bound to to's variable when there is one.
func (m *matcher) bind(o *outbox, s partway, r RelStep, to NodeStep, kinds map[string]bool, leftward bool) {
	if at, ok := s.row[to.Slot].(index.Ref); ok && at != s.at {
		return
	}
	if !m.kindOK(kinds, s.at) {
		return
	}
	if !r.Hops {
		m.extend(o, s.row, r.Slot, s.rels[0], to.Slot, s.at)
		return
	}
	h := hopsVal{rels: slices.Clone(s.rels)}
	if len(s.nodes) > 1 {
		h.nodes = slices.Clone(s.nodes[:len(s.nodes)-1])
	}
	if leftward {
		slices.Reverse(h.rels)
		slices.Reverse(h.nodes)
	}
	m.extend(o, s.row, r.Slot, h, to.Slot, s.at)
}

// path binds a pattern's path variable from its slots.
func (m *matcher) path(ch Chain) op {
	return func(in [][]any, o *outbox) error {
		for _, row := range in {
			p := pathVal{nodes: []index.Ref{row[ch.Nodes[0].Slot].(index.Ref)}}
			for i, r := range ch.Rels {
				next := row[ch.Nodes[i+1].Slot].(index.Ref)
				switch v := row[r.Slot].(type) {
				case relVal:
					p.rels = append(p.rels, v)
					p.nodes = append(p.nodes, next)
				case hopsVal:
					p.rels = append(p.rels, v.rels...)
					p.nodes = append(p.nodes, v.nodes...)
					if len(v.rels) > 0 {
						p.nodes = append(p.nodes, next)
					}
				}
			}
			nr := slices.Clone(row)
			nr[ch.Path] = p
			o.add(nr)
		}
		return nil
	}
}

// optional runs an OPTIONAL MATCH: its patterns from each row of a chunk, in one
// pipe of their own, and each row they do not extend once more, with the clause's new
// variables null. The tag slot tells which row a match grew from.
func (m *matcher) optional(c *PatternClause, bound []bool, tag int) op {
	sub := &pipe{}
	m.clause(sub, c, bound)
	return func(in [][]any, o *outbox) error {
		seen := make([]bool, len(in))
		seeds := make([][]any, len(in))
		for i, row := range in {
			seeds[i] = slices.Clone(row)
			seeds[i][tag] = i
		}
		sub.sink = func(rows [][]any) error {
			for _, r := range rows {
				seen[r[tag].(int)] = true
				o.add(r)
			}
			if o.done() {
				sub.cut = len(sub.ops) + 1
			}
			return nil
		}
		if err := m.run(sub, seeds); err != nil {
			return err
		}
		for i, row := range in {
			if !seen[i] && !o.done() {
				o.add(row)
			}
		}
		return nil
	}
}

// exists decides an EXISTS for row: its pattern runs from the row in a pipe of its
// own, built the first time, and stops at the first match.
func (m *matcher) exists(x Exists, row []any) bool {
	p := m.subs[x.Clause]
	if p == nil {
		bound := make([]bool, len(m.q.Slots))
		for _, s := range x.Outer {
			bound[s] = true
		}
		p = &pipe{}
		m.clause(p, x.Clause, bound)
		m.subs[x.Clause] = p
	}
	found := false
	p.sink = func([][]any) error {
		found = true
		p.cut = len(p.ops) + 1
		return nil
	}
	if err := m.run(p, [][]any{slices.Clone(row)}); err != nil {
		m.fail(err)
	}
	return found
}

// project adds a WITH's or RETURN's operators to p: one that streams when nothing
// needs all the rows first, else a barrier.
func (m *matcher) project(p *pipe, pr *ProjectionStep, bound []bool) {
	agg := slices.ContainsFunc(pr.Columns, func(c Column) bool { _, ok := c.Expr.(Agg); return ok })
	if !agg && len(pr.OrderBy) == 0 {
		p.ops = append(p.ops, m.stream(pr))
	} else {
		var buf [][]any
		at := len(p.ops)
		p.ops = append(p.ops, func(in [][]any, _ *outbox) error {
			buf = append(buf, in...)
			return nil
		})
		p.barriers = append(p.barriers, barrier{at: at, finish: func() [][]any { return m.finish(pr, buf, agg) }})
	}
	for _, c := range pr.Columns {
		bound[c.Slot] = true
	}
}

// stream projects row by row: DISTINCT, SKIP and LIMIT as the rows come, and a met
// LIMIT cuts the operators before it.
func (m *matcher) stream(pr *ProjectionStep) op {
	seen := map[string]bool{}
	skipped, kept := 0, 0
	return func(in [][]any, o *outbox) error {
		m.prefetch(columnExprs(pr), in)
		for _, row := range in {
			if pr.Limit != nil && kept == *pr.Limit {
				break
			}
			nr := m.projected(pr, row)
			if pr.Distinct {
				k := m.columnsKey(pr, nr)
				if seen[k] {
					continue
				}
				seen[k] = true
			}
			if skipped < pr.Skip {
				skipped++
				continue
			}
			kept++
			if m.where(pr.Where, nr) {
				o.add(nr)
			}
		}
		if pr.Limit != nil && kept == *pr.Limit {
			o.p.cut = o.at + 1
		}
		return nil
	}
}

// finish projects all of a barrier's rows: groups and aggregates, DISTINCT, a
// stable ORDER BY, SKIP, LIMIT, then WITH's WHERE.
func (m *matcher) finish(pr *ProjectionStep, rows [][]any, agg bool) [][]any {
	m.prefetch(columnExprs(pr), rows)
	var out [][]any
	if agg {
		out = m.aggregate(pr, rows)
	} else {
		out = make([][]any, len(rows))
		for i, r := range rows {
			out[i] = m.projected(pr, r)
		}
	}
	if pr.Distinct {
		seen := map[string]bool{}
		kept := out[:0]
		for _, r := range out {
			if k := m.columnsKey(pr, r); !seen[k] {
				seen[k] = true
				kept = append(kept, r)
			}
		}
		out = kept
	}
	if len(pr.OrderBy) > 0 {
		keys := make([][]any, len(out))
		for i, r := range out {
			keys[i] = make([]any, len(pr.OrderBy))
			for j, k := range pr.OrderBy {
				keys[i][j] = k.Expr.eval(&rowCtx{m: m, row: r})
			}
		}
		idx := make([]int, len(out))
		for i := range idx {
			idx[i] = i
		}
		sort.SliceStable(idx, func(a, b int) bool {
			for j, k := range pr.OrderBy {
				c := order(keys[idx[a]][j], keys[idx[b]][j])
				if k.Desc {
					c = -c
				}
				if c != 0 {
					return c < 0
				}
			}
			return false
		})
		sorted := make([][]any, len(out))
		for i, x := range idx {
			sorted[i] = out[x]
		}
		out = sorted
	}
	out = out[min(pr.Skip, len(out)):]
	if pr.Limit != nil {
		out = out[:min(*pr.Limit, len(out))]
	}
	kept := out[:0]
	for _, r := range out {
		if m.where(pr.Where, r) {
			kept = append(kept, r)
		}
	}
	return kept
}

// columnExprs are what a projection's columns read.
func columnExprs(pr *ProjectionStep) []Expr {
	out := make([]Expr, len(pr.Columns))
	for i, c := range pr.Columns {
		out[i] = c.Expr
	}
	return out
}

// projected is row with the projection's columns set, each read from row as it
// came. The row keeps the variables before, which ORDER BY may read.
func (m *matcher) projected(pr *ProjectionStep, row []any) []any {
	vals := make([]any, len(pr.Columns))
	for i, c := range pr.Columns {
		vals[i] = c.Expr.eval(&rowCtx{m: m, row: row})
	}
	nr := slices.Clone(row)
	for i, c := range pr.Columns {
		nr[c.Slot] = vals[i]
	}
	return nr
}

func (m *matcher) columnsKey(pr *ProjectionStep, row []any) string {
	vals := make([]any, len(pr.Columns))
	for i, c := range pr.Columns {
		vals[i] = row[c.Slot]
	}
	return keyOf(vals)
}

// aggregate groups rows by the projection's other columns, in the order the groups
// are first met. Without other columns there is one group, also of no rows. A new row
// holds the projection's columns only.
func (m *matcher) aggregate(pr *ProjectionStep, rows [][]any) [][]any {
	type group struct {
		row  []any
		accs []*acc
	}
	var groups []*group
	byKey := map[string]*group{}
	open := func() *group {
		g := &group{row: make([]any, m.width), accs: make([]*acc, len(pr.Columns))}
		for i, c := range pr.Columns {
			if a, ok := c.Expr.(Agg); ok {
				g.accs[i] = newAcc(a)
			}
		}
		groups = append(groups, g)
		return g
	}
	keyed := slices.ContainsFunc(pr.Columns, func(c Column) bool { _, ok := c.Expr.(Agg); return !ok })
	for _, row := range rows {
		r := &rowCtx{m: m, row: row}
		var vals []any
		for _, c := range pr.Columns {
			if _, ok := c.Expr.(Agg); !ok {
				vals = append(vals, c.Expr.eval(r))
			}
		}
		k := keyOf(vals)
		g := byKey[k]
		if g == nil {
			g = open()
			byKey[k] = g
			j := 0
			for _, c := range pr.Columns {
				if _, ok := c.Expr.(Agg); !ok {
					g.row[c.Slot] = vals[j]
					j++
				}
			}
		}
		for _, a := range g.accs {
			if a != nil {
				a.add(r)
			}
		}
	}
	if !keyed && len(groups) == 0 {
		open()
	}
	out := make([][]any, len(groups))
	for i, g := range groups {
		for j, c := range pr.Columns {
			if g.accs[j] != nil {
				g.row[c.Slot] = g.accs[j].result()
			}
		}
		out[i] = g.row
	}
	return out
}

func (m *matcher) where(ws []Expr, row []any) bool {
	for _, w := range ws {
		if w.eval(&rowCtx{m: m, row: row}) != true {
			return false
		}
	}
	return true
}

// answer renders the rows and the graph they hold.
func (m *matcher) answer() PatternAnswer {
	ans := PatternAnswer{
		Columns: make([]string, len(m.q.Return.Columns)), Rows: make([][]any, 0, len(m.results)),
		Graph:   PatternGraph{Nodes: []ProjectedNode{}, Edges: []Via{}},
		Partial: m.partial, Visits: m.visits, Scanned: m.scanned, IndexBuiltAt: m.pin.BuiltAt(),
	}
	for i, c := range m.q.Return.Columns {
		ans.Columns[i] = c.Name
	}
	g := &graphOf{m: m, nodes: map[index.Ref]bool{}, edges: map[relKey]bool{}, out: &ans.Graph}
	for _, row := range m.results {
		out := make([]any, len(m.q.Return.Columns))
		for i, c := range m.q.Return.Columns {
			out[i] = g.render(row[c.Slot])
		}
		ans.Rows = append(ans.Rows, out)
	}
	return ans
}

// graphOf renders values and gathers the distinct nodes and relationships they hold.
type graphOf struct {
	m     *matcher
	nodes map[index.Ref]bool
	edges map[relKey]bool
	out   *PatternGraph
}

func (g *graphOf) render(v any) any {
	switch v := v.(type) {
	case index.Ref:
		return g.node(v)
	case relVal:
		return g.rel(v)
	case hopsVal:
		out := make([]any, len(v.rels))
		for i, r := range v.rels {
			out[i] = g.rel(r)
		}
		return out
	case pathVal:
		p := PathValue{Nodes: make([]ProjectedNode, len(v.nodes)), Relationships: make([]Via, len(v.rels))}
		for i, n := range v.nodes {
			p.Nodes[i] = g.node(n)
		}
		for i, r := range v.rels {
			p.Relationships[i] = g.rel(r)
		}
		return p
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = g.render(x)
		}
		return out
	}
	return v
}

func (g *graphOf) node(r index.Ref) ProjectedNode {
	id, state := g.m.pin.Node(r)
	n := ProjectedNode{ID: id.String(), Kind: id.Kind(), Layer: string(layers[id.Kind()]), State: state.String(), ElementType: g.m.pin.ElementType(r),
		Label: g.m.pin.Label(r), Current: g.m.p.past && layers[id.Kind()] != graphmodel.Asserted}
	if !g.nodes[r] {
		g.nodes[r] = true
		g.out.Nodes = append(g.out.Nodes, n)
	}
	return n
}

func (g *graphOf) rel(r relVal) Via {
	g.node(r.from)
	g.node(r.e.Other)
	v := viaOf(g.m.pin, r.from, r.e, g.m.p.past)
	if k := r.key(); !g.edges[k] {
		g.edges[k] = true
		g.out.Edges = append(g.out.Edges, v)
	}
	return v
}
