package index

import (
	"maps"
	"math"
	"slices"
)

// Degree summarises one edge kind in one direction over the nodes that have at
// least one such edge.
type Degree struct {
	Nodes int     // nodes with at least one edge of the kind
	Edges int     // edges of the kind
	Mean  float64 // Edges / Nodes
	P99   int     // the 99th percentile degree, nearest rank
}

// Stats are the snapshot's statistics. They are per kind, never per node, so an
// estimate cannot disclose one node's hidden degree (ADR-0587 T3). They describe the
// snapshot; the delta is counted from the next one.
type Stats struct {
	Nodes   int
	PerKind map[string]int    // nodes per node kind
	Out, In map[string]Degree // per edge kind
	Skipped int               // statements the index could not hold
}

func (s Stats) clone() Stats {
	s.PerKind, s.Out, s.In = maps.Clone(s.PerKind), maps.Clone(s.Out), maps.Clone(s.In)
	return s
}

func statsOf(s *Snapshot, skipped int) Stats {
	st := Stats{Nodes: len(s.nodes), PerKind: map[string]int{}, Out: map[string]Degree{}, In: map[string]Degree{}, Skipped: skipped}
	for _, n := range s.nodes {
		st.PerKind[n.id.Kind()]++
	}
	for d, into := range []map[string]Degree{st.Out, st.In} {
		degrees := make([][]int, len(edgeKinds))
		count := make([]int, len(edgeKinds))
		for v := range s.nodes {
			clear(count)
			for _, e := range s.adjacent(Ref(v), d == 1) {
				count[s.edges[e].kind]++
			}
			for k, c := range count {
				if c > 0 {
					degrees[k] = append(degrees[k], c)
				}
			}
		}
		for k, ds := range degrees {
			if len(ds) == 0 {
				continue
			}
			slices.Sort(ds)
			total := 0
			for _, c := range ds {
				total += c
			}
			into[edgeKinds[k].Name] = Degree{
				Nodes: len(ds), Edges: total,
				Mean: float64(total) / float64(len(ds)),
				P99:  ds[int(math.Ceil(0.99*float64(len(ds))))-1],
			}
		}
	}
	return st
}
