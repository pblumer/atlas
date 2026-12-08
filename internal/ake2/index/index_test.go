package index

import (
	"testing"

	"github.com/pblumer/atlas/internal/ake2/fed"
)

func TestLayoutsAgreeWithTheFederatedWalk(t *testing.T) {
	g, _ := fed.Resolve(fed.Synth{Nodes: 5000, Seed: 3, RestrictedShare: 0.05}.Sources())
	adj, k := BuildAdjacency(g)
	csr, _ := BuildCSR(g)
	visible := func(v int32) bool { return !g.Nodes[v].Restricted }
	for _, start := range []string{"worker:w0", "worker:w3", "capability:cap-1"} {
		s, ok := g.Lookup(start)
		if !ok {
			t.Fatalf("no %s", start)
		}
		fq := fed.Query{Start: []string{start}, Steps: []fed.Step{
			{Edges: []string{"uses"}, In: true, Depth: 1},
			{Edges: []string{"calls"}, In: true, Depth: 2},
			{Edges: []string{"realizes"}, Depth: 1},
		}}
		want, err := g.Run(fq)
		if err != nil {
			t.Fatal(err)
		}
		steps := []Step{{k.Mask("uses"), true, 1}, {k.Mask("calls"), true, 2}, {k.Mask("realizes"), false, 1}}
		for name, ix := range map[string]Index{"adjacency": adj, "csr": csr} {
			v, r, st := ix.Walk([]int32{s}, steps, visible)
			if v != want.Visits || r != len(want.Nodes) || st != len(want.Stops) {
				t.Fatalf("%s from %s: visits %d/%d reached %d/%d stops %d/%d", name, start, v, want.Visits, r, len(want.Nodes), st, len(want.Stops))
			}
		}
	}
}
