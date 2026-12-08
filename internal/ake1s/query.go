package ake1s

import (
	"errors"
	"math"
	"sort"
)

// Step is one typed step of ADR-0420 §6: an edge-kind set, a direction and a depth.
// A step's output is its input together with everything reached, so a later step
// can start from any node an earlier one passed.
type Step struct {
	Edges []string
	In    bool // follow edges against their direction
	Depth int
}

// Query is the structured traversal of ADR-0420 §6, written as data.
type Query struct {
	Start  []string // node ids
	Steps  []Step
	Kinds  []string // result filter; empty keeps every kind
	Budget int      // maximum estimated visits; 0 means unlimited
}

// Result is a traversal's answer. Stops lists every restricted node the walk did
// not pass (ADR-0420 §8, mode Stop), so an incomplete answer never reads as
// "no impact".
type Result struct {
	Nodes    []string
	Stops    []string
	Visits   int
	Estimate int
}

// ErrOverBudget is the refusal of ADR-0420 §6.
var ErrOverBudget = errors.New("ake1s: estimated cost exceeds the budget")

// Estimate bounds a query's visits from per-kind average degrees, before it runs.
func (g *Graph) Estimate(q Query) int {
	n := float64(len(g.Nodes))
	frontier := float64(len(q.Start))
	total := 0.0
	for _, s := range q.Steps {
		avg := g.avgDegree(s)
		reach, pow := 0.0, 1.0
		for d := 1; d <= s.Depth; d++ {
			pow *= avg
			reach += frontier * pow
		}
		reach = math.Min(reach, n)
		total += reach
		frontier = math.Min(frontier+reach, n)
	}
	return int(math.Ceil(total))
}

// avgDegree is the mean number of edges of the step's kinds per node that has any.
func (g *Graph) avgDegree(s Step) float64 {
	kinds := set(s.Edges)
	ends := map[int32]bool{}
	count := 0
	for _, e := range g.Edges {
		if !kinds[e.Kind] {
			continue
		}
		count++
		if s.In {
			ends[e.To] = true
		} else {
			ends[e.From] = true
		}
	}
	if len(ends) == 0 {
		return 0
	}
	return float64(count) / float64(len(ends))
}

// Run estimates the query, refuses it above its budget, and walks it.
func (g *Graph) Run(q Query) (Result, error) {
	res := Result{Estimate: g.Estimate(q)}
	if q.Budget > 0 && res.Estimate > q.Budget {
		return res, ErrOverBudget
	}
	frontier := map[int32]bool{}
	for _, id := range q.Start {
		if i, ok := g.index[id]; ok {
			frontier[i] = true
		}
	}
	stops := map[int32]bool{}
	for _, s := range q.Steps {
		kinds := set(s.Edges)
		reached := map[int32]bool{}
		level := keys(frontier)
		for d := 0; d < s.Depth && len(level) > 0; d++ {
			var next []int32
			for _, v := range level {
				adj := g.out[v]
				if s.In {
					adj = g.in[v]
				}
				for _, ei := range adj {
					e := g.Edges[ei]
					if !kinds[e.Kind] {
						continue
					}
					res.Visits++
					w := e.To
					if s.In {
						w = e.From
					}
					if g.Nodes[w].Restricted {
						stops[w] = true
						continue
					}
					if frontier[w] || reached[w] {
						continue
					}
					reached[w] = true
					next = append(next, w)
				}
			}
			level = next
		}
		for w := range reached {
			frontier[w] = true
		}
	}
	want := set(q.Kinds)
	start := set(q.Start)
	for v := range frontier {
		n := g.Nodes[v]
		if start[n.ID] || (len(want) > 0 && !want[n.Kind]) {
			continue
		}
		res.Nodes = append(res.Nodes, n.ID)
	}
	for v := range stops {
		res.Stops = append(res.Stops, g.Nodes[v].ID)
	}
	sort.Strings(res.Nodes)
	sort.Strings(res.Stops)
	return res, nil
}

// UnrealizedCapabilities answers "which capabilities have no deployed realization".
func (g *Graph) UnrealizedCapabilities() []string {
	var out []string
	for i, n := range g.Nodes {
		if n.Kind != "capability" {
			continue
		}
		deployed := false
		for _, ei := range g.in[i] {
			e := g.Edges[ei]
			if e.Kind == "realizes" && !g.Nodes[e.From].Unresolved {
				deployed = true
				break
			}
		}
		if !deployed {
			out = append(out, n.ID)
		}
	}
	sort.Strings(out)
	return out
}

func set(xs []string) map[string]bool {
	m := make(map[string]bool, len(xs))
	for _, x := range xs {
		m[x] = true
	}
	return m
}

func keys(m map[int32]bool) []int32 {
	out := make([]int32, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
