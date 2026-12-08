package fed

import (
	"fmt"
	"sort"
)

// Node is one resolved node. ID is `kind:identity` (ADR-0420 §3).
type Node struct {
	ID         string
	Kind       string
	Layer      Layer
	Name       string
	Restricted bool
	// Unresolved marks a node another surface names but its owner does not hold
	// (a realization naming an undeployed process, a call to a missing process).
	Unresolved bool
}

// Edge is one resolved, directed edge.
type Edge struct {
	From, To   int32
	Kind       string
	Provenance string
}

// Finding is a disagreement between layers, kept rather than resolved (ADR-0420 §2).
type Finding struct {
	Kind   string
	Detail string
}

// Graph is the resolved model for one request: dense ordinals, forward and reverse
// adjacency. It is built per request and never stored (ADR-0420 §1, §9).
type Graph struct {
	Nodes    []Node
	index    map[string]int32
	out, in  [][]int32 // edge indexes per node
	Edges    []Edge
	Findings []Finding
}

// NewGraph returns an empty graph.
func NewGraph() *Graph { return &Graph{index: map[string]int32{}} }

// Add adds a node or returns the existing ordinal. It panics on an undeclared kind:
// the catalogue guard of ADR-0420 §1.
func (g *Graph) Add(n Node) int32 {
	if i, ok := g.index[n.ID]; ok {
		return i
	}
	k, ok := kindByName(n.Kind)
	if !ok {
		panic(fmt.Sprintf("fed: undeclared kind %q (node %s)", n.Kind, n.ID))
	}
	if n.Layer == "" {
		n.Layer = k.Layer
	}
	i := int32(len(g.Nodes))
	g.Nodes = append(g.Nodes, n)
	g.out = append(g.out, nil)
	g.in = append(g.in, nil)
	g.index[n.ID] = i
	return i
}

// Link adds a directed edge of a declared kind.
func (g *Graph) Link(from, to int32, kind string) {
	e, ok := edgeByName(kind)
	if !ok {
		panic(fmt.Sprintf("fed: undeclared edge kind %q", kind))
	}
	idx := int32(len(g.Edges))
	g.Edges = append(g.Edges, Edge{From: from, To: to, Kind: kind, Provenance: e.Provenance})
	g.out[from] = append(g.out[from], idx)
	g.in[to] = append(g.in[to], idx)
}

// Lookup returns the ordinal of an id.
func (g *Graph) Lookup(id string) (int32, bool) {
	i, ok := g.index[id]
	return i, ok
}

// Stats counts nodes per kind and edges per kind.
func (g *Graph) Stats() (nodes, edges map[string]int) {
	nodes, edges = map[string]int{}, map[string]int{}
	for _, n := range g.Nodes {
		nodes[n.Kind]++
	}
	for _, e := range g.Edges {
		edges[e.Kind]++
	}
	return nodes, edges
}

// FindingCounts groups findings by kind, sorted.
func (g *Graph) FindingCounts() []string {
	c := map[string]int{}
	for _, f := range g.Findings {
		c[f.Kind]++
	}
	var out []string
	for k, v := range c {
		out = append(out, fmt.Sprintf("%s=%d", k, v))
	}
	sort.Strings(out)
	return out
}

// Out and In expose the adjacency (edge indexes) to AKE2's index builders.
func (g *Graph) Out(v int32) []int32 { return g.out[v] }

// In is the reverse adjacency.
func (g *Graph) In(v int32) []int32 { return g.in[v] }
