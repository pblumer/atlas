// Command ake2 runs AKE2's storage measurements and prints markdown tables.
// Throwaway spike code (AGENTS.md spike exception), never part of the binary.
//
//	go run ./internal/ake2/cmd/ake2 -what index -sizes 1000,10000,100000,1000000
//	go run ./internal/ake2/cmd/ake2 -what store -sizes 1000,10000,100000,1000000 -dir /tmp/ake2
package main

import (
	"flag"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pblumer/atlas/internal/ake2/fed"
	"github.com/pblumer/atlas/internal/ake2/index"
	"github.com/pblumer/atlas/internal/ake2/store"
)

func main() {
	what := flag.String("what", "index", "index | store")
	sizes := flag.String("sizes", "1000,10000,100000", "estate sizes (nodes; for store: assertions)")
	seed := flag.Int64("seed", 42, "seed")
	queries := flag.Int("queries", 2000, "queries per measurement")
	dir := flag.String("dir", os.TempDir(), "scratch directory for store runs")
	flag.Parse()
	for _, s := range strings.Split(*sizes, ",") {
		n, err := strconv.Atoi(s)
		if err != nil {
			panic(err)
		}
		switch *what {
		case "index":
			runIndex(n, *seed, *queries)
		case "store":
			runStore(n, *seed, *queries, *dir)
		}
	}
}

func heap() uint64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// rss is the resident set size: Pebble keeps its block cache and memtables
// outside the Go heap, so heap alone undercounts it.
func rss() uint64 {
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	pages, _ := strconv.ParseUint(f[1], 10, 64)
	return pages * uint64(os.Getpagesize())
}

func delta(a, b uint64) uint64 {
	if a > b {
		return a - b
	}
	return 0
}

func mb(b uint64) string { return fmt.Sprintf("%.1f MB", float64(b)/(1<<20)) }

func pct(ds []time.Duration, p float64) time.Duration {
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return ds[min(len(ds)-1, int(float64(len(ds))*p))]
}

func pf(xs []float64, p float64) float64 {
	sort.Float64s(xs)
	return xs[min(len(xs)-1, int(float64(len(xs))*p))]
}

func lat(ds []time.Duration) string {
	return fmt.Sprintf("%v / %v", pct(ds, 0.5).Round(time.Microsecond/10), pct(ds, 0.99).Round(time.Microsecond/10))
}

type family struct {
	name  string
	start string // kind of the start node
	steps func(k index.Kinds, d int) []index.Step
	fed   func(d int) []fed.Step
}

var families = []family{
	{"impact (worker→uses←calls*←realizes)", "worker",
		func(k index.Kinds, d int) []index.Step {
			return []index.Step{{Kinds: k.Mask("uses"), In: true, Depth: 1}, {Kinds: k.Mask("calls"), In: true, Depth: d - 2}, {Kinds: k.Mask("realizes"), Depth: 1}}
		},
		func(d int) []fed.Step {
			return []fed.Step{{Edges: []string{"uses"}, In: true, Depth: 1}, {Edges: []string{"calls"}, In: true, Depth: d - 2}, {Edges: []string{"realizes"}, Depth: 1}}
		}},
	{"upstream (capability, all kinds, in)", "capability",
		func(k index.Kinds, d int) []index.Step {
			var all uint32
			for _, b := range k {
				all |= 1 << b
			}
			return []index.Step{{Kinds: all, In: true, Depth: d}}
		},
		func(d int) []fed.Step {
			var names []string
			for _, e := range fed.Edges {
				names = append(names, e.Name)
			}
			return []fed.Step{{Edges: names, In: true, Depth: d}}
		}},
}

func runIndex(n int, seed int64, q int) {
	fmt.Printf("\n### Index, %d nodes (seed %d)\n\n", n, seed)
	src := fed.Synth{Nodes: n, Seed: seed, RestrictedShare: 0.05}.Sources()
	base := heap()
	reps := 3
	if n >= 1_000_000 {
		reps = 1
	}
	var resolve []time.Duration
	var g *fed.Graph
	for i := 0; i < reps; i++ {
		g = nil
		t := time.Now()
		g, _ = fed.Resolve(src)
		resolve = append(resolve, time.Since(t))
	}
	fedHeap := delta(heap(), base)
	fmt.Printf("Resolved graph: %d nodes, %d edges. Resolve (= per-query cost without an index): median %v; resolved graph heap %s.\n\n",
		len(g.Nodes), len(g.Edges), pct(resolve, 0.5).Round(time.Millisecond), mb(fedHeap))

	h0 := heap()
	t := time.Now()
	adj, k := index.BuildAdjacency(g)
	adjBuild := time.Since(t)
	adjHeap := delta(heap(), h0)
	h0 = heap()
	t = time.Now()
	csr, _ := index.BuildCSR(g)
	csrBuild := time.Since(t)
	csrHeap := delta(heap(), h0)
	fmt.Println("| Layout | Build (incl. degree stats) | Heap |")
	fmt.Println("| --- | --- | --- |")
	fmt.Printf("| adjacency | %v | %s |\n| CSR | %v | %s |\n\n", adjBuild.Round(time.Millisecond), mb(adjHeap), csrBuild.Round(time.Millisecond), mb(csrHeap))

	byKind := map[string][]int32{}
	for i, nd := range g.Nodes {
		byKind[nd.Kind] = append(byKind[nd.Kind], int32(i))
	}
	visible := func(v int32) bool { return !g.Nodes[v].Restricted }
	r := rand.New(rand.NewSource(seed))
	fmt.Println("| Query | Depth | adjacency p50 / p99 | CSR p50 / p99 | federated walk p50 / p99 (AKE1S, incl. its O(E) estimate) | mean visits | estimate cost | est/actual median, p90 (plain) | (capped) | under-estimates (capped) | start-aware est/actual median, p90 | under-estimates (start-aware) |")
	fmt.Println("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |")
	for _, f := range families {
		for d := 2; d <= 4; d++ {
			steps := f.steps(k, d)
			fsteps := f.fed(d)
			var ta, tc, tf, te []time.Duration
			var rp, rc, rs []float64
			under, unders, visits := 0, 0, 0
			fq := q
			if n >= 100_000 {
				fq = min(q, 100)
			}
			for i := 0; i < q; i++ {
				s := byKind[f.start][r.Intn(len(byKind[f.start]))]
				t := time.Now()
				v, _, _ := adj.Walk([]int32{s}, steps, visible)
				ta = append(ta, time.Since(t))
				t = time.Now()
				v2, _, _ := csr.Walk([]int32{s}, steps, visible)
				tc = append(tc, time.Since(t))
				if v != v2 {
					panic("layouts disagree")
				}
				visits += v
				t = time.Now()
				ep := csr.Stats().Estimate(1, steps, false)
				te = append(te, time.Since(t))
				ec := csr.Stats().Estimate(1, steps, true)
				// start-aware: the first hop is walked exactly (bounded by the
				// start's own degree), the rest estimated from the statistics.
				first := []index.Step{steps[0]}
				first[0].Depth = 1
				v1, r1, _ := csr.Walk([]int32{s}, first, visible)
				rest := append([]index.Step(nil), steps...)
				rest[0].Depth--
				es := v1 + csr.Stats().Estimate(1+r1, rest, true)
				act := float64(max(v, 1))
				rs = append(rs, float64(es)/act)
				if es < v {
					unders++
				}
				rp = append(rp, float64(ep)/act)
				rc = append(rc, float64(ec)/act)
				if ec < v {
					under++
				}
				if i < fq {
					t = time.Now()
					if _, err := g.Run(fed.Query{Start: []string{g.Nodes[s].ID}, Steps: fsteps}); err != nil {
						panic(err)
					}
					tf = append(tf, time.Since(t))
				}
			}
			fmt.Printf("| %s | %d | %s | %s | %s | %.0f | %v | %.1f, %.1f | %.1f, %.1f | %.1f %% | %.1f, %.1f | %.1f %% |\n",
				f.name, d, lat(ta), lat(tc), lat(tf), float64(visits)/float64(q), pct(te, 0.5),
				pf(rp, 0.5), pf(rp, 0.9), pf(rc, 0.5), pf(rc, 0.9), 100*float64(under)/float64(q),
				pf(rs, 0.5), pf(rs, 0.9), 100*float64(unders)/float64(q))
		}
	}
	runtime.KeepAlive(adj)
	runtime.KeepAlive(csr)
	runtime.KeepAlive(g)
}

func dirSize(p string) uint64 {
	var total uint64
	filepath.Walk(p, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			total += uint64(fi.Size())
		}
		return nil
	})
	return total
}

type layout struct {
	name string
	open func(dir string) (store.Store, error)
}

var layouts = []layout{
	{"pebble", func(d string) (store.Store, error) { return store.OpenPebble(d, 64<<20) }},
	{"segment", func(d string) (store.Store, error) { return store.OpenSegment(d) }},
}

func runStore(n int, seed int64, q int, root string) {
	fmt.Printf("\n### Native-assertion store, %d assertions (seed %d, 15 %% supersessions)\n\n", n, seed)
	all := store.Gen{N: n, Nodes: max(100, n/2), Seed: seed, SupersedeShare: 0.15}.All()
	var chained []store.Assertion
	for _, a := range all {
		if a.Supersedes != (store.ID{}) {
			chained = append(chained, a)
		}
	}
	fmt.Println("| Layout | Sync append, batch 1 p50 / p99 | Bulk write, batch 256 | Heap / RSS growth after load | Disk | Reopen (recovery) | Heap / RSS growth after reopen |")
	fmt.Println("| --- | --- | --- | --- | --- | --- | --- |")
	type reads struct{ get, subj, po, asof, chain []time.Duration }
	res := map[string]*reads{}
	var chainLen float64
	for _, l := range layouts {
		d, err := os.MkdirTemp(root, "ake2-"+l.name+"-")
		if err != nil {
			panic(err)
		}
		// sync latency on a separate store
		s1, err := l.open(filepath.Join(d, "single"))
		if err != nil {
			panic(err)
		}
		var single []time.Duration
		for i := 0; i < min(1000, len(all)); i++ {
			t := time.Now()
			if err := s1.Append(all[i : i+1]); err != nil {
				panic(err)
			}
			single = append(single, time.Since(t))
		}
		s1.Close()

		base, rbase := heap(), rss()
		s, err := l.open(filepath.Join(d, "bulk"))
		if err != nil {
			panic(err)
		}
		t := time.Now()
		for i := 0; i < len(all); i += 256 {
			if err := s.Append(all[i:min(len(all), i+256)]); err != nil {
				panic(err)
			}
		}
		bulk := time.Since(t)
		loadHeap, loadRSS := delta(heap(), base), delta(rss(), rbase)
		s.Close()
		disk := dirSize(filepath.Join(d, "bulk"))
		base, rbase = heap(), rss()
		t = time.Now()
		s, err = l.open(filepath.Join(d, "bulk"))
		if err != nil {
			panic(err)
		}
		reopen := time.Since(t)
		reopenHeap, reopenRSS := delta(heap(), base), delta(rss(), rbase)
		fmt.Printf("| %s | %s | %v (%.0f/s) | %s / %s | %s | %v | %s / %s |\n", l.name, lat(single), bulk.Round(time.Millisecond),
			float64(len(all))/bulk.Seconds(), mb(loadHeap), mb(loadRSS), mb(disk), reopen.Round(time.Millisecond), mb(reopenHeap), mb(reopenRSS))

		rd := &reads{}
		res[l.name] = rd
		rr := rand.New(rand.NewSource(seed + 1))
		total := 0
		for i := 0; i < q; i++ {
			a := all[rr.Intn(len(all))]
			t := time.Now()
			if _, ok, err := s.Get(a.ID); err != nil || !ok {
				panic("get")
			}
			rd.get = append(rd.get, time.Since(t))
			t = time.Now()
			s.BySubject(a.Subject)
			rd.subj = append(rd.subj, time.Since(t))
			obj := store.Subject(rr.Intn(max(100, n/2)))
			t = time.Now()
			s.ByPredicateObject(store.Predicates[rr.Intn(len(store.Predicates))], obj)
			rd.po = append(rd.po, time.Since(t))
			t = time.Now()
			s.AsOf(a.Subject, a.Predicate, rr.Int63n(1_000_000))
			rd.asof = append(rd.asof, time.Since(t))
			if len(chained) > 0 {
				c := chained[rr.Intn(len(chained))]
				t = time.Now()
				ids, err := s.Chain(c.ID)
				if err != nil {
					panic(err)
				}
				rd.chain = append(rd.chain, time.Since(t))
				total += len(ids)
			}
		}
		chainLen = float64(total) / float64(q)
		s.Close()
		os.RemoveAll(d)
	}
	fmt.Printf("\nReads (%d random each; mean chain length walked %.1f):\n\n", q, chainLen)
	fmt.Println("| Layout | Get p50 / p99 | by subject | by predicate+object | as-of (valid time) | supersession chain |")
	fmt.Println("| --- | --- | --- | --- | --- | --- |")
	for _, l := range layouts {
		rd := res[l.name]
		fmt.Printf("| %s | %s | %s | %s | %s | %s |\n", l.name, lat(rd.get), lat(rd.subj), lat(rd.po), lat(rd.asof), lat(rd.chain))
	}
}
