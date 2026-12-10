package query

import (
	"context"
	"slices"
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

// op is one operator of the physical plan: it reads a chunk of rows and pushes what
// it makes to the next operator.
type op func(in [][]any, push func([][]any) error) error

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

	ops     []op
	visits  int
	scanned int
	rows    int
	partial string
	full    bool // the row cap is reached: no more rows are made, and those made go on
	stop    bool // the plan ends: nothing more reaches the result
	results [][]any
}

// Match answers q for who over pin, over the graph as who may see it. It returns
// ErrInvalid or ErrAuthorization (wrapped), or the context's error. A bound that
// ends it is not an error but a partial answer.
func (e *Engine) Match(ctx context.Context, pin *index.Pin, who *httpapi.Principal, q PatternQuery) (PatternAnswer, error) {
	start := e.now()
	if err := validatePattern(q); err != nil {
		return PatternAnswer{}, err
	}
	m := &matcher{
		ctx: ctx, pin: pin, who: who, az: e.az, q: q, lim: e.limits, now: e.now,
		p:        plan{validAt: start.UnixNano(), mode: Default},
		deadline: start.Add(e.limits.Deadline),
		node:     map[index.Ref]uint8{}, stmt: map[native.ID]uint8{},
	}
	if err := m.p.filters(q.Time, q.Verification, start); err != nil {
		return PatternAnswer{}, err
	}
	m.build()
	if err := m.feed(0, [][]any{make([]any, len(q.Slots))}); err != nil {
		return PatternAnswer{}, err
	}
	return m.answer(), nil
}

// build makes the physical plan. Each pattern starts at an anchor: a node already
// bound, else one the WHERE names by id, else one with a kind, else its first node.
// It expands from there to the right and then to the left, and each WHERE conjunct
// runs as soon as everything it reads is bound.
func (m *matcher) build() {
	bound := make([]bool, len(m.q.Slots))
	for _, c := range m.q.Clauses {
		placed := make([]bool, len(c.Where))
		place := func() {
			for i, w := range c.Where {
				ready := true
				w.slots(func(s int) { ready = ready && bound[s] })
				if !placed[i] && ready {
					placed[i] = true
					m.ops = append(m.ops, m.filter(w))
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
					m.ops = append(m.ops, m.kindCheck(n))
				}
			case byID:
				m.ops = append(m.ops, m.lookup(n, id))
			default:
				m.ops = append(m.ops, m.scan(n))
			}
			bound[n.Slot] = true
			place()
			hop := func(i int, leftward bool) {
				from, to := ch.Nodes[i], ch.Nodes[i+1]
				if leftward {
					from, to = to, from
				}
				m.ops = append(m.ops, m.expand(from, ch.Rels[i], to, leftward, slices.Clone(rels)))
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
				m.ops = append(m.ops, m.path(ch))
				bound[ch.Path] = true
				place()
			}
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

// feed hands rows to operator i, or to the result after the last.
func (m *matcher) feed(i int, rows [][]any) error {
	if m.stop || len(rows) == 0 {
		return nil
	}
	if err := m.tick(); err != nil || m.stop {
		return err
	}
	if i == len(m.ops) {
		for _, r := range rows {
			if len(m.results) == m.lim.ResultCap {
				m.end(PartialResultCap)
				return nil
			}
			m.results = append(m.results, r)
		}
		return nil
	}
	return m.ops[i](rows, func(out [][]any) error { return m.feed(i+1, out) })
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

// mark records the first bound reached; end also stops the plan.
func (m *matcher) mark(reason string) {
	if m.partial == "" {
		m.partial = reason
	}
}

func (m *matcher) end(reason string) {
	m.mark(reason)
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

// outbox collects an operator's rows and pushes them a chunk at a time. The first
// error a later operator returns ends the plan, and flush reports it.
type outbox struct {
	m    *matcher
	buf  [][]any
	push func([][]any) error
	err  error
}

func (m *matcher) outbox(push func([][]any) error) *outbox { return &outbox{m: m, push: push} }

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
		if o.err = o.push(buf); o.err != nil {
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

func (m *matcher) filter(w Expr) op {
	return func(in [][]any, push func([][]any) error) error {
		o := m.outbox(push)
		for _, row := range in {
			if w.eval(&rowCtx{m: m, row: row}) == true {
				o.add(row)
			}
		}
		return o.flush()
	}
}

func (m *matcher) kindCheck(n NodeStep) op {
	kinds := kindSet(n.Kinds)
	return func(in [][]any, push func([][]any) error) error {
		o := m.outbox(push)
		for _, row := range in {
			if m.kindOK(kinds, row[n.Slot].(index.Ref)) {
				o.add(row)
			}
		}
		return o.flush()
	}
}

// lookup binds n to the node with id, when it exists, is of n's kinds and may be
// seen. An unknown or hidden id matches nothing, like a node that is not there.
func (m *matcher) lookup(n NodeStep, id string) op {
	kinds := kindSet(n.Kinds)
	return func(in [][]any, push func([][]any) error) error {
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
		o := m.outbox(push)
		for _, row := range in {
			m.extend(o, row, n.Slot, r)
		}
		return o.flush()
	}
}

// scan binds n to every visible node of its kinds, in the index's order, deciding
// them in batches the first time it runs. It decides at most the scan cap's visible
// nodes, and marks the answer partial when there were more.
func (m *matcher) scan(n NodeStep) op {
	kinds := kindSet(n.Kinds)
	var found []index.Ref
	done := false
	return func(in [][]any, push func([][]any) error) error {
		if !done {
			done = true
			var err error
			if found, err = m.scanned1(kinds); err != nil {
				return err
			}
		}
		o := m.outbox(push)
		for _, row := range in {
			for _, r := range found {
				if m.full || m.stop {
					break
				}
				m.extend(o, row, n.Slot, r)
			}
		}
		return o.flush()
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
	return func(in [][]any, push func([][]any) error) error {
		o := m.outbox(push)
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
		for d := 1; d <= r.Max && len(front) > 0 && !m.full && !m.stop; d++ {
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
		return o.flush()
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
	return func(in [][]any, push func([][]any) error) error {
		o := m.outbox(push)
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
		return o.flush()
	}
}

// answer renders the rows and the graph they hold.
func (m *matcher) answer() PatternAnswer {
	ans := PatternAnswer{
		Columns: make([]string, len(m.q.Return)), Rows: make([][]any, 0, len(m.results)),
		Graph:   PatternGraph{Nodes: []ProjectedNode{}, Edges: []Via{}},
		Partial: m.partial, Visits: m.visits, Scanned: m.scanned, IndexBuiltAt: m.pin.BuiltAt(),
	}
	for i, c := range m.q.Return {
		ans.Columns[i] = c.Name
	}
	g := &graphOf{m: m, nodes: map[index.Ref]bool{}, edges: map[relKey]bool{}, out: &ans.Graph}
	for _, row := range m.results {
		out := make([]any, len(m.q.Return))
		for i, c := range m.q.Return {
			out[i] = g.render(c.Expr.eval(&rowCtx{m: m, row: row}))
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
	n := ProjectedNode{ID: id.String(), Kind: id.Kind(), Layer: string(layers[id.Kind()]), State: state.String(),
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
