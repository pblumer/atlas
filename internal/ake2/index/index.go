// Package index is AKE2's throwaway comparison of derived traversal indexes
// (ADR-0584: disposable, rebuilt from the owners and the native store,
// visibility filtered on read). Two layouts over the same resolved graph:
// a mutable adjacency list and CSR/CSC arrays. Both carry degree statistics
// so a query is estimated in O(steps) (ADR-0420 amendment, AKE1S F5).
package index

import (
	"math"

	"github.com/pblumer/atlas/internal/ake2/fed"
)

// Step is one typed step: a bitmask of edge kinds, a direction and a depth.
type Step struct {
	Kinds uint32
	In    bool
	Depth int
}

// Kinds maps edge-kind names to bits.
type Kinds map[string]uint8

// Mask returns the bitmask of the named kinds.
func (k Kinds) Mask(names ...string) uint32 {
	var m uint32
	for _, n := range names {
		m |= 1 << k[n]
	}
	return m
}

// Stats are per edge kind and direction: edge count and number of distinct
// nodes on the walked-from side, and distinct nodes on the reached side.
type Stats struct {
	Edges, From, To [2][32]int
	N               int
}

// Estimate bounds a query's visits in O(steps × kinds), with no graph access.
// Capped says whether reach is additionally capped by the number of distinct
// nodes the step's edge kinds can reach (a cheap correction of AKE1S F5).
func (s *Stats) Estimate(start int, steps []Step, capped bool) int {
	n := float64(s.N)
	frontier := float64(start)
	total := 0.0
	for _, st := range steps {
		dir := 0
		if st.In {
			dir = 1
		}
		edges, from, to := 0, 0, 0
		for k := 0; k < 32; k++ {
			if st.Kinds&(1<<k) != 0 {
				edges += s.Edges[dir][k]
				from += s.From[dir][k]
				to += s.To[dir][k]
			}
		}
		if from == 0 {
			continue
		}
		avg := float64(edges) / float64(from)
		reach, pow := 0.0, 1.0
		for d := 1; d <= st.Depth; d++ {
			pow *= avg
			reach += frontier * pow
		}
		reach = math.Min(reach, n)
		if capped {
			reach = math.Min(reach, float64(to))
		}
		total += reach
		frontier = math.Min(frontier+reach, n)
	}
	return int(math.Ceil(total))
}

// Index is what both layouts answer.
type Index interface {
	// Walk runs the steps from start; it returns edges visited, nodes reached
	// and restricted nodes stopped at. visible is the read-time filter.
	Walk(start []int32, steps []Step, visible func(int32) bool) (visits, reached, stops int)
	Stats() *Stats
}

// walker holds generation-stamped scratch so a walk does not allocate per node.
type walker struct {
	seen  []uint32
	gen   uint32
	level []int32
	next  []int32
	front []int32
}

func newWalker(n int) *walker { return &walker{seen: make([]uint32, n)} }

// walk is shared by both layouts; adj returns v's neighbours and their edge
// kinds as parallel slices, without allocating.
func (w *walker) walk(start []int32, steps []Step, visible func(int32) bool,
	adj func(v int32, in bool) ([]int32, []uint8)) (visits, reached, stops int) {
	w.gen += 2
	inFront, stopped := w.gen, w.gen+1
	w.front = w.front[:0]
	for _, s := range start {
		w.seen[s] = inFront
		w.front = append(w.front, s)
	}
	for _, st := range steps {
		w.level = append(w.level[:0], w.front...)
		for d := 0; d < st.Depth && len(w.level) > 0; d++ {
			w.next = w.next[:0]
			for _, v := range w.level {
				tos, kinds := adj(v, st.In)
				for i, to := range tos {
					if st.Kinds&(1<<kinds[i]) == 0 {
						continue
					}
					visits++
					if w.seen[to] == inFront || w.seen[to] == stopped {
						continue
					}
					if !visible(to) {
						w.seen[to] = stopped
						stops++
						continue
					}
					w.seen[to] = inFront
					w.next = append(w.next, to)
				}
			}
			w.front = append(w.front, w.next...)
			w.level, w.next = w.next, w.level
		}
	}
	return visits, len(w.front) - len(start), stops
}

func kindsOf(g *fed.Graph) Kinds {
	k := Kinds{}
	for i, e := range fed.Edges {
		k[e.Name] = uint8(i)
	}
	return k
}

func statsOf(g *fed.Graph, k Kinds) *Stats {
	s := &Stats{N: len(g.Nodes)}
	seen := [2][2]map[[2]int32]bool{}
	for d := range seen {
		for e := range seen[d] {
			seen[d][e] = map[[2]int32]bool{}
		}
	}
	for _, e := range g.Edges {
		kind := int32(k[e.Kind])
		s.Edges[0][kind]++
		s.Edges[1][kind]++
		for d, ends := range [2][2]int32{{e.From, e.To}, {e.To, e.From}} {
			if !seen[d][0][[2]int32{kind, ends[0]}] {
				seen[d][0][[2]int32{kind, ends[0]}] = true
				s.From[d][kind]++
			}
			if !seen[d][1][[2]int32{kind, ends[1]}] {
				seen[d][1][[2]int32{kind, ends[1]}] = true
				s.To[d][kind]++
			}
		}
	}
	return s
}
