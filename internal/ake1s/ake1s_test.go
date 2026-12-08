package ake1s

import (
	"errors"
	"fmt"
	"runtime"
	"testing"
)

// impactQuery is the cross-layer question "which capabilities and value-stream
// stages are affected if this worker is down", as ADR-0420 §6 data.
func impactQuery(worker string, budget int) Query {
	return Query{
		Start: []string{worker},
		Steps: []Step{
			{Edges: []string{"uses"}, In: true, Depth: 1},
			{Edges: []string{"calls"}, In: true, Depth: 3},
			{Edges: []string{"realizes"}, Depth: 1},
			{Edges: []string{"requires"}, In: true, Depth: 3},
			{Edges: []string{"needs"}, In: true, Depth: 1},
		},
		Kinds:  []string{"capability", "stage"},
		Budget: budget,
	}
}

func tiny() *Graph {
	g := NewGraph()
	w := g.Add(Node{ID: "worker:w", Kind: "worker"})
	p1 := g.Add(Node{ID: "process:a/p1", Kind: "process"})
	p2 := g.Add(Node{ID: "process:a/p2", Kind: "process"})
	hidden := g.Add(Node{ID: "restricted:1", Kind: "restricted", Restricted: true})
	c1 := g.Add(Node{ID: "capability:c1", Kind: "capability"})
	c2 := g.Add(Node{ID: "capability:c2", Kind: "capability"})
	c3 := g.Add(Node{ID: "capability:c3", Kind: "capability"})
	s := g.Add(Node{ID: "stage:v/s", Kind: "stage"})
	g.Link(p1, w, "uses")
	g.Link(p2, p1, "calls")
	g.Link(hidden, w, "uses")
	g.Link(p2, c1, "realizes")
	g.Link(c2, c1, "requires")
	g.Link(s, c2, "needs")
	_ = c3
	return g
}

func TestImpactCrossesLayersAndStopsAtHiddenNodes(t *testing.T) {
	g := tiny()
	res, err := g.Run(impactQuery("worker:w", 0))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"capability:c1", "capability:c2", "stage:v/s"}
	if fmt.Sprint(res.Nodes) != fmt.Sprint(want) {
		t.Fatalf("nodes = %v, want %v", res.Nodes, want)
	}
	if fmt.Sprint(res.Stops) != "[restricted:1]" {
		t.Fatalf("stops = %v, want the hidden process named as a stop", res.Stops)
	}
}

func TestOverBudgetIsRefusedBeforeItRuns(t *testing.T) {
	g := tiny()
	res, err := g.Run(impactQuery("worker:w", 1))
	if !errors.Is(err, ErrOverBudget) || res.Visits != 0 {
		t.Fatalf("err=%v visits=%d, want a refusal with no visits", err, res.Visits)
	}
}

func TestUndeclaredKindIsRefused(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("an undeclared kind was accepted")
		}
	}()
	NewGraph().Add(Node{ID: "gadget:x", Kind: "gadget"})
}

func TestUnrealizedCapabilities(t *testing.T) {
	if got := fmt.Sprint(tiny().UnrealizedCapabilities()); got != "[capability:c2 capability:c3]" {
		t.Fatalf("got %s", got)
	}
}

func TestSyntheticEstateResolves(t *testing.T) {
	g, j := Resolve(Synth{Nodes: 2000, Seed: 1, RestrictedShare: 0.05}.Sources())
	if j.RealizationsMatched == 0 || len(g.Nodes) == 0 {
		t.Fatalf("joins %+v", j)
	}
}

var sizes = []int{1_000, 10_000, 100_000}

func BenchmarkResolve(b *testing.B) {
	for _, n := range sizes {
		src := Synth{Nodes: n, Seed: 42, RestrictedShare: 0.05}.Sources()
		b.Run(fmt.Sprintf("nodes=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			var g *Graph
			for i := 0; i < b.N; i++ {
				g, _ = Resolve(src)
			}
			b.ReportMetric(float64(len(g.Nodes)), "graphNodes")
			b.ReportMetric(float64(len(g.Edges)), "graphEdges")
			var m runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&m)
			b.ReportMetric(float64(m.HeapAlloc)/(1<<20), "heapMiB")
			runtime.KeepAlive(g)
		})
	}
}

func BenchmarkImpactQuery(b *testing.B) {
	for _, n := range sizes {
		g, _ := Resolve(Synth{Nodes: n, Seed: 42, RestrictedShare: 0.05}.Sources())
		q := impactQuery("worker:w0", 0) // w0 is the most-used worker
		b.Run(fmt.Sprintf("nodes=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			var res Result
			for i := 0; i < b.N; i++ {
				res, _ = g.Run(q)
			}
			b.ReportMetric(float64(res.Estimate), "estimate")
			b.ReportMetric(float64(res.Visits), "visits")
			b.ReportMetric(float64(len(res.Nodes)), "results")
			b.ReportMetric(float64(len(res.Stops)), "stops")
		})
	}
}

func BenchmarkUnrealized(b *testing.B) {
	for _, n := range sizes {
		g, _ := Resolve(Synth{Nodes: n, Seed: 42, RestrictedShare: 0.05}.Sources())
		b.Run(fmt.Sprintf("nodes=%d", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				_ = g.UnrealizedCapabilities()
			}
		})
	}
}

func BenchmarkEstimateOnly(b *testing.B) {
	for _, n := range sizes {
		g, _ := Resolve(Synth{Nodes: n, Seed: 42, RestrictedShare: 0.05}.Sources())
		q := impactQuery("worker:w0", 0)
		b.Run(fmt.Sprintf("nodes=%d", n), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				_ = g.Estimate(q)
			}
		})
	}
}
