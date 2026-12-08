package index

import "github.com/pblumer/atlas/internal/ake2/fed"

// Adjacency is the mutable layout: per-node neighbour slices that an
// incremental update can append to (AddEdge), at the cost of one slice header
// pair per node and per direction plus slack capacity.
type Adjacency struct {
	outTo, inTo     [][]int32
	outKind, inKind [][]uint8
	stats           *Stats
	w               *walker
}

// BuildAdjacency builds the mutable layout from a resolved graph.
func BuildAdjacency(g *fed.Graph) (*Adjacency, Kinds) {
	k := kindsOf(g)
	n := len(g.Nodes)
	a := &Adjacency{
		outTo: make([][]int32, n), inTo: make([][]int32, n),
		outKind: make([][]uint8, n), inKind: make([][]uint8, n),
		w: newWalker(n),
	}
	for _, e := range g.Edges {
		a.AddEdge(e.From, e.To, k[e.Kind])
	}
	a.stats = statsOf(g, k)
	return a, k
}

// AddEdge is the incremental update a mutable layout allows.
func (a *Adjacency) AddEdge(from, to int32, kind uint8) {
	a.outTo[from] = append(a.outTo[from], to)
	a.outKind[from] = append(a.outKind[from], kind)
	a.inTo[to] = append(a.inTo[to], from)
	a.inKind[to] = append(a.inKind[to], kind)
}

func (a *Adjacency) adj(v int32, in bool) ([]int32, []uint8) {
	if in {
		return a.inTo[v], a.inKind[v]
	}
	return a.outTo[v], a.outKind[v]
}

func (a *Adjacency) Walk(start []int32, steps []Step, visible func(int32) bool) (int, int, int) {
	return a.w.walk(start, steps, visible, a.adj)
}

func (a *Adjacency) Stats() *Stats { return a.stats }

// CSR is the immutable layout: offsets and flat neighbour arrays per
// direction. It is rebuilt, never updated in place; a change means a new
// segment (or a delta overlay, not measured here).
type CSR struct {
	outOff, inOff   []uint32
	outTo, inTo     []int32
	outKind, inKind []uint8
	stats           *Stats
	w               *walker
}

// BuildCSR builds the compressed layout by counting sort.
func BuildCSR(g *fed.Graph) (*CSR, Kinds) {
	k := kindsOf(g)
	n, m := len(g.Nodes), len(g.Edges)
	c := &CSR{
		outOff: make([]uint32, n+1), inOff: make([]uint32, n+1),
		outTo: make([]int32, m), inTo: make([]int32, m),
		outKind: make([]uint8, m), inKind: make([]uint8, m),
		w: newWalker(n),
	}
	for _, e := range g.Edges {
		c.outOff[e.From+1]++
		c.inOff[e.To+1]++
	}
	for i := 0; i < n; i++ {
		c.outOff[i+1] += c.outOff[i]
		c.inOff[i+1] += c.inOff[i]
	}
	op := append([]uint32(nil), c.outOff[:n]...)
	ip := append([]uint32(nil), c.inOff[:n]...)
	for _, e := range g.Edges {
		kind := k[e.Kind]
		c.outTo[op[e.From]], c.outKind[op[e.From]] = e.To, kind
		op[e.From]++
		c.inTo[ip[e.To]], c.inKind[ip[e.To]] = e.From, kind
		ip[e.To]++
	}
	c.stats = statsOf(g, k)
	return c, k
}

func (c *CSR) adj(v int32, in bool) ([]int32, []uint8) {
	if in {
		lo, hi := c.inOff[v], c.inOff[v+1]
		return c.inTo[lo:hi], c.inKind[lo:hi]
	}
	lo, hi := c.outOff[v], c.outOff[v+1]
	return c.outTo[lo:hi], c.outKind[lo:hi]
}

func (c *CSR) Walk(start []int32, steps []Step, visible func(int32) bool) (int, int, int) {
	return c.w.walk(start, steps, visible, c.adj)
}

func (c *CSR) Stats() *Stats { return c.stats }
