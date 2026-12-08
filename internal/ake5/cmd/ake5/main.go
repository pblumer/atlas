// Command ake5 runs AKE5's query measurements and prints markdown tables.
// Throwaway spike code (AGENTS.md spike exception), never part of the binary.
//
//	go run ./internal/ake5/cmd/ake5 -sizes 1000,10000,100000,1000000
package main

import (
	"context"
	"flag"
	"fmt"
	"math/rand"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/objectauth"
	"github.com/pblumer/atlas/internal/ake5/query"
)

// timed wraps an authorizer and sums the time spent deciding.
type timed struct {
	az objectauth.Authorizer
	d  time.Duration
}

func (t *timed) Decide(ctx context.Context, p *httpapi.Principal, a objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	s := time.Now()
	err := t.az.Decide(ctx, p, a, objs, out)
	t.d += time.Since(s)
	return err
}

type useCase struct {
	id, name string
	start    string
	build    func(e *query.Estate, r *rand.Rand, s int32) query.Query
}

var useCases = []useCase{
	{"U1", "impact of a worker", "worker", func(e *query.Estate, _ *rand.Rand, s int32) query.Query {
		return query.Query{Start: []int32{s}, Result: e.KindMask("process", "capability", "stage", "policy"), Steps: []query.Step{
			{Edges: e.Mask("uses"), In: true, Depth: 1},
			{Edges: e.Mask("calls"), In: true, Depth: 2},
			{Edges: e.Mask("realizes"), Depth: 1},
			{Edges: e.Mask("needs", "governs"), In: true, Depth: 1}}}
	}},
	{"U2", "what a capability depends on", "capability", func(e *query.Estate, _ *rand.Rand, s int32) query.Query {
		return query.Query{Start: []int32{s}, Steps: []query.Step{
			{Edges: e.Mask("requires"), Depth: 3},
			{Edges: e.Mask("realizes"), In: true, Depth: 1},
			{Edges: e.Mask("calls", "uses"), Depth: 1}}}
	}},
	{"U3", "what a policy governs (verified only)", "policy", func(e *query.Estate, _ *rand.Rand, s int32) query.Query {
		return query.Query{Start: []int32{s}, VerifiedOnly: true, Steps: []query.Step{
			{Edges: e.Mask("governs"), Depth: 1},
			{Edges: e.Mask("realizes"), In: true, Depth: 1},
			{Edges: e.Mask("contains"), In: true, Depth: 1}}}
	}},
	{"U4", "policies governing a process, as of a past time", "process", func(e *query.Estate, r *rand.Rand, s int32) query.Query {
		return query.Query{Start: []int32{s}, ValidAt: r.Int63n(query.Now), Result: e.KindMask("policy"), Steps: []query.Step{
			{Edges: e.Mask("realizes"), Depth: 1},
			{Edges: e.Mask("governs"), In: true, Depth: 1}}}
	}},
}

func pct(ds []time.Duration, p float64) time.Duration {
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return ds[min(len(ds)-1, int(float64(len(ds))*p))]
}

func lat(ds []time.Duration) string {
	return fmt.Sprintf("%v / %v", pct(ds, 0.5).Round(time.Microsecond/10), pct(ds, 0.99).Round(time.Microsecond/10))
}

func heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

type sample struct{ est, raw, act int }

func main() {
	sizes := flag.String("sizes", "1000,10000,100000", "estate sizes")
	seed := flag.Int64("seed", 42, "seed")
	q := flag.Int("queries", 2000, "queries per use case and principal")
	flag.Parse()
	for _, s := range strings.Split(*sizes, ",") {
		n, err := strconv.Atoi(s)
		if err != nil {
			panic(err)
		}
		run(n, *seed, *q)
	}
}

func visibleStarts(e *query.Estate, sc *query.Scope, p *httpapi.Principal, kind string) []int32 {
	var out []int32
	for _, v := range e.ByKind[kind] {
		nd := e.Nodes[v]
		pr := sc.ProjectOf[nd.ID]
		ok := sc.Public[pr] || sc.Owner[pr] == p.UserID
		for _, g := range p.GroupIDs {
			ok = ok || sc.Members[pr][g]
		}
		if ok {
			out = append(out, v)
		}
	}
	return out
}

func run(n int, seed int64, nq int) {
	ctx := context.Background()
	fmt.Printf("\n### Estate of %d nodes (seed %d)\n\n", n, seed)
	t := time.Now()
	e := query.Generate(n, seed)
	gen := time.Since(t)
	h0 := heap()
	t = time.Now()
	ix := query.Build(e.Nodes, e.Edges, e.Kinds, e.EKind, len(e.Edges))
	build := time.Since(t)
	ixHeap := heap() - min(h0, heap())
	sc := query.NewScope(e)
	asserted := 0
	for _, ed := range e.Edges {
		if ed.Verif != query.None {
			asserted++
		}
	}
	fmt.Printf("%d nodes, %d edges (%d asserted: %d policies, %d sources). Generate %v; index build (CSR, stats, name postings) %v, heap %.1f MB.\n\n",
		len(e.Nodes), len(e.Edges), asserted, len(e.ByKind["policy"]), len(e.ByKind["source"]), gen.Round(time.Millisecond), build.Round(time.Millisecond), float64(ixHeap)/(1<<20))

	w := query.NewWalker(ix)
	var samples []sample
	fmt.Println("| Use case | Principal | p50 / p99 (incl. authorization) | authorization share | mean / max visits | mean batches | mean objects decided | mean result | mean stops |")
	fmt.Println("| --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	for _, uc := range useCases {
		for _, pr := range []struct {
			name string
			p    *httpapi.Principal
		}{{"Ops (95 %)", query.Ops}, {"Bob (35 %)", query.Bob}} {
			starts := visibleStarts(e, sc, pr.p, uc.start)
			r := rand.New(rand.NewSource(seed))
			tz := &timed{az: sc}
			var ds []time.Duration
			var visits, maxV, batches, checked, result, stops int
			for i := 0; i < nq; i++ {
				qq := uc.build(e, r, starts[r.Intn(len(starts))])
				t := time.Now()
				a, err := w.Run(ctx, tz, pr.p, &qq)
				ds = append(ds, time.Since(t))
				if err != nil {
					panic(err)
				}
				visits += a.Visits
				maxV = max(maxV, a.Visits)
				batches += a.Batches
				checked += a.Checked
				result += len(a.Nodes)
				stops += len(a.Stops)
				samples = append(samples, sample{a.Estimate, w.EstimateRaw(&qq), a.Visits})
			}
			var total time.Duration
			for _, d := range ds {
				total += d
			}
			f := float64(nq)
			fmt.Printf("| %s %s | %s | %s | %.0f %% | %.1f / %d | %.1f | %.1f | %.1f | %.1f |\n", uc.id, uc.name, pr.name, lat(ds),
				100*float64(tz.d)/float64(total), float64(visits)/f, maxV, float64(batches)/f, float64(checked)/f, float64(result)/f, float64(stops)/f)
		}
	}

	fmt.Printf("\nRefusal on the estimate, over all %d walks above (estimate vs actual visits):\n\n", len(samples))
	fmt.Println("| Budget | Estimator | queries over budget | refused correctly | refused falsely | missed (cap would end it) |")
	fmt.Println("| --- | --- | --- | --- | --- | --- |")
	for _, b := range []int{25, 100, 1000} {
		for _, k := range []string{"authorized first hop", "raw first hop (AKE2)"} {
			over, ok, falseR, missed := 0, 0, 0, 0
			for _, s := range samples {
				est := s.est
				if k != "authorized first hop" {
					est = s.raw
				}
				if s.act > b {
					over++
				}
				switch {
				case est > b && s.act > b:
					ok++
				case est > b:
					falseR++
				case s.act > b:
					missed++
				}
			}
			p := func(x int) string { return fmt.Sprintf("%d (%.2f %%)", x, 100*float64(x)/float64(len(samples))) }
			fmt.Printf("| %d | %s | %s | %s | %s | %s |\n", b, k, p(over), p(ok), p(falseR), p(missed))
		}
	}

	// The cap: the widest U1 starts (the most-used workers), uncapped and capped.
	ws := append([]int32(nil), e.ByKind["worker"]...)
	sort.Slice(ws, func(i, j int) bool {
		return w.EstimateRaw(&query.Query{Start: ws[i : i+1], Steps: []query.Step{{Edges: e.Mask("uses"), In: true, Depth: 1}}}) >
			w.EstimateRaw(&query.Query{Start: ws[j : j+1], Steps: []query.Step{{Edges: e.Mask("uses"), In: true, Depth: 1}}})
	})
	hubs := ws[:min(20, len(ws))]
	fmt.Print("\nThe 20 most-used workers as U1 starts (Ops):\n\n")
	fmt.Println("| Visit cap | p50 / max latency | mean / max visits | partial answers |")
	fmt.Println("| --- | --- | --- | --- |")
	for _, cap := range []int{0, 1000, 100} {
		var ds []time.Duration
		vis, maxV, partial := 0, 0, 0
		for _, h := range hubs {
			qq := useCases[0].build(e, nil, h)
			qq.VisitCap = cap
			t := time.Now()
			a, err := w.Run(ctx, sc, query.Ops, &qq)
			ds = append(ds, time.Since(t))
			if err != nil && err != query.ErrNotFound {
				panic(err)
			}
			vis += a.Visits
			maxV = max(maxV, a.Visits)
			if a.Partial {
				partial++
			}
		}
		c := "none"
		if cap > 0 {
			c = strconv.Itoa(cap)
		}
		fmt.Printf("| %s | %v / %v | %.0f / %d | %d of %d |\n", c, pct(ds, 0.5).Round(time.Microsecond/10), pct(ds, 1).Round(time.Microsecond/10), float64(vis)/float64(len(hubs)), maxV, partial, len(hubs))
	}

	// Snapshot plus delta: the same U1 walks with 1 % and 10 % of edges in the delta.
	fmt.Print("\nU1 (Ops) with part of the edges in the delta instead of the CSR:\n\n")
	fmt.Println("| Delta share | p50 / p99 |")
	fmt.Println("| --- | --- |")
	starts := visibleStarts(e, sc, query.Ops, "worker")
	for _, share := range []float64{0, 0.01, 0.10} {
		ixd := query.Build(e.Nodes, e.Edges, e.Kinds, e.EKind, int(float64(len(e.Edges))*(1-share)))
		wd := query.NewWalker(ixd)
		r := rand.New(rand.NewSource(seed))
		var ds []time.Duration
		for i := 0; i < nq; i++ {
			qq := useCases[0].build(e, r, starts[r.Intn(len(starts))])
			t := time.Now()
			if _, err := wd.Run(ctx, sc, query.Ops, &qq); err != nil {
				panic(err)
			}
			ds = append(ds, time.Since(t))
		}
		fmt.Printf("| %.0f %% | %s |\n", share*100, lat(ds))
	}

	// Search: a three-letter prefix of a name word, top 20 visible hits.
	fmt.Print("\nSearch by name-token prefix (3 letters), top 20 visible:\n\n")
	fmt.Println("| Principal | p50 / p99 | mean objects decided | mean hits |")
	fmt.Println("| --- | --- | --- | --- |")
	for _, pr := range []struct {
		name string
		p    *httpapi.Principal
	}{{"Ops", query.Ops}, {"Bob", query.Bob}} {
		r := rand.New(rand.NewSource(seed))
		var ds []time.Duration
		checked, hits := 0, 0
		for i := 0; i < nq; i++ {
			prefix := query.Words[r.Intn(len(query.Words))][:3]
			t := time.Now()
			out, c, err := w.Search(ctx, sc, pr.p, prefix, 20)
			ds = append(ds, time.Since(t))
			if err != nil {
				panic(err)
			}
			checked += c
			hits += len(out)
		}
		fmt.Printf("| %s | %s | %.0f | %.1f |\n", pr.name, lat(ds), float64(checked)/float64(nq), float64(hits)/float64(nq))
	}

	qq := useCases[0].build(e, rand.New(rand.NewSource(1)), e.ByKind["worker"][0])
	t = time.Now()
	for i := 0; i < 10000; i++ {
		query.Digest(&qq)
	}
	fmt.Printf("\nAudit digest of a U1 query (SHA-256 over its canonical JSON): %v each.\n", (time.Since(t) / 10000).Round(time.Microsecond/100))
	runtime.KeepAlive(ix)
}
