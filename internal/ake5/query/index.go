// Package query is AKE5's throwaway spike of the bounded, structured knowledge
// query (issue #1841): a CSR snapshot plus an append-only delta (ADR-0588), edge
// attributes for the asserted layer (ADR-0586: valid time, recorded time,
// verification), and a walk that asks objectauth once per frontier and stops at
// what the caller may not see (ADR-0587).
//
// Research code under AGENTS.md's spike exception: nothing in the server imports
// it, and it is never merged. Findings: docs/architecture/knowledge-engine/ake5-query.md.
package query

import (
	"math"
	"sort"
	"strings"
)

// Verification is ADR-0586 §5's axis. None marks an edge of a layer that has no
// verification (modeled, derived).
type Verification uint8

const (
	None Verification = iota
	Unverified
	Verified
	Disputed
	Rejected
	Superseded
)

// Now is the spike's "now" on the synthetic clock; valid and recorded times are
// drawn below it.
const Now int64 = 1_000_000

// Open is the open end of a valid-time interval.
const Open int64 = math.MaxInt64

// Edge carries what a filter needs. Modeled and derived edges are current facts:
// open validity, recorded at 0, Verification None.
type Edge struct {
	From, To     int32
	Kind         uint8
	Verif        Verification
	ValidFrom    int64
	ValidTo      int64 // exclusive
	Recorded     int64
	SupersededAt int64 // recorded time of the superseding statement; 0 if none
}

// Node is one node of the index. Project is what the stand-in authorizer files it
// under; the index itself never decides visibility (ADR-0403 amendment).
type Node struct {
	ID      string
	Kind    uint8
	Name    string
	Project string
}

// Index is one CSR snapshot plus an append-only delta. A query pins the number of
// edges it may see when it starts, so edges appended while it runs are invisible
// to it: one consistent read without a lock on the walk path.
type Index struct {
	Nodes []Node
	Edges []Edge
	Kinds []string // node kind names, by ordinal
	EKind []string // edge kind names, by ordinal

	snapEdges       int32 // edges[0:snapEdges] are in the CSR
	outOff, inOff   []uint32
	outEdge, inEdge []int32
	deltaOut        map[int32][]int32
	deltaIn         map[int32][]int32

	stats  Stats
	tokens []string           // sorted name tokens
	post   map[string][]int32 // token -> nodes
}

// Build makes a snapshot over edges[:snap] and puts the rest into the delta.
func Build(nodes []Node, edges []Edge, kinds, ekinds []string, snap int) *Index {
	ix := &Index{Nodes: nodes, Edges: edges, Kinds: kinds, EKind: ekinds, snapEdges: int32(snap),
		deltaOut: map[int32][]int32{}, deltaIn: map[int32][]int32{}}
	n := len(nodes)
	ix.outOff, ix.inOff = make([]uint32, n+1), make([]uint32, n+1)
	ix.outEdge, ix.inEdge = make([]int32, snap), make([]int32, snap)
	for _, e := range edges[:snap] {
		ix.outOff[e.From+1]++
		ix.inOff[e.To+1]++
	}
	for i := 0; i < n; i++ {
		ix.outOff[i+1] += ix.outOff[i]
		ix.inOff[i+1] += ix.inOff[i]
	}
	op := append([]uint32(nil), ix.outOff[:n]...)
	ip := append([]uint32(nil), ix.inOff[:n]...)
	for i, e := range edges[:snap] {
		ix.outEdge[op[e.From]] = int32(i)
		op[e.From]++
		ix.inEdge[ip[e.To]] = int32(i)
		ip[e.To]++
	}
	for i := snap; i < len(edges); i++ {
		ix.addDelta(int32(i))
	}
	ix.stats = statsOf(ix)
	ix.post = map[string][]int32{}
	for i, nd := range nodes {
		for _, t := range strings.Fields(strings.ToLower(nd.Name)) {
			ix.post[t] = append(ix.post[t], int32(i))
		}
	}
	for t := range ix.post {
		ix.tokens = append(ix.tokens, t)
	}
	sort.Strings(ix.tokens)
	return ix
}

func (ix *Index) addDelta(e int32) {
	ed := ix.Edges[e]
	ix.deltaOut[ed.From] = append(ix.deltaOut[ed.From], e)
	ix.deltaIn[ed.To] = append(ix.deltaIn[ed.To], e)
}

// Append adds an edge to the delta (the write path after a durable native-store
// commit). Statistics are refreshed by the next snapshot, not here.
func (ix *Index) Append(e Edge) {
	ix.Edges = append(ix.Edges, e)
	ix.addDelta(int32(len(ix.Edges) - 1))
}

// Version is what a query pins: the number of edges it may see.
func (ix *Index) Version() int32 { return int32(len(ix.Edges)) }

// adj returns v's snapshot edges and its delta edges in one direction.
func (ix *Index) adj(v int32, in bool) ([]int32, []int32) {
	if in {
		return ix.inEdge[ix.inOff[v]:ix.inOff[v+1]], ix.deltaIn[v]
	}
	return ix.outEdge[ix.outOff[v]:ix.outOff[v+1]], ix.deltaOut[v]
}

// Stats are per edge kind and direction: edges, and distinct nodes they leave
// from. They are per kind, never per node (ADR-0587 T3).
type Stats struct {
	Edges, From [2][32]int
	N           int
}

func statsOf(ix *Index) Stats {
	s := Stats{N: len(ix.Nodes)}
	seen := [2]map[[2]int32]bool{{}, {}}
	for _, e := range ix.Edges[:ix.snapEdges] {
		for d, from := range [2]int32{e.From, e.To} {
			s.Edges[d][e.Kind]++
			k := [2]int32{int32(e.Kind), from}
			if !seen[d][k] {
				seen[d][k] = true
				s.From[d][e.Kind]++
			}
		}
	}
	return s
}

// estimate bounds the visits of steps from a frontier of the given size, from
// the statistics alone: O(steps × kinds).
func (s *Stats) estimate(frontier int, steps []Step) int {
	n := float64(s.N)
	f := float64(frontier)
	total := 0.0
	for _, st := range steps {
		dir := 0
		if st.In {
			dir = 1
		}
		edges, from := 0, 0
		for k := 0; k < 32; k++ {
			if st.Edges&(1<<k) != 0 {
				edges += s.Edges[dir][k]
				from += s.From[dir][k]
			}
		}
		if from == 0 {
			continue
		}
		avg := float64(edges) / float64(from)
		reach, pow := 0.0, 1.0
		for d := 1; d <= st.Depth; d++ {
			pow *= avg
			reach += f * pow
		}
		reach = math.Min(reach, n)
		total += reach
		f = math.Min(f+reach, n)
	}
	return int(math.Ceil(total))
}

// Search returns nodes with a name token starting with prefix, in node order,
// at most limit after authorization is applied by the caller.
func (ix *Index) tokensWithPrefix(prefix string) []string {
	prefix = strings.ToLower(prefix)
	i := sort.SearchStrings(ix.tokens, prefix)
	j := i
	for j < len(ix.tokens) && strings.HasPrefix(ix.tokens[j], prefix) {
		j++
	}
	return ix.tokens[i:j]
}
