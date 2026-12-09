package query

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

// The deep-estate benchmark of AKE10 §6 Measurements: call chains 8–12 deep,
// policies governing up to 500 capabilities and processes, 10⁵ and 10⁶ nodes, a
// visit cap of 10,000, principals in 1, 10 and 100 of 100 projects.
//
// The authorizer is a stand-in with the shape of ADR-0071's rule: an application's
// processes are filed under its project, everything else is visible to any
// signed-in identity. The real adapters, which read the owners' records, are
// measured end to end in PR 14.
//
//	go test -run '^$' -bench DeepEstate -benchtime 2000x ./api/knowledge/query/

const benchProjects = 100

type deepEstate struct {
	pin      *index.Pin
	workers  []string
	heads    []string // the first process of each call chain
	policies []string // the widest first
}

func buildDeepEstate(b *testing.B, nodes int) *deepEstate {
	rng := rand.New(rand.NewPCG(42, uint64(nodes)))
	o := &owner{}
	d := &deepEstate{}
	apps := max(nodes/200, 1)
	for i := range apps {
		o.node(fmt.Sprintf("application:app%d", i), "")
	}
	caps := nodes / 10
	for i := range caps {
		id := fmt.Sprintf("capability:cap%d", i)
		o.node(id, "")
		for range rng.IntN(3) {
			o.edge(id, "requires", fmt.Sprintf("capability:cap%d", rng.IntN(caps)))
		}
	}
	workers := nodes / 20
	for i := range workers {
		id := fmt.Sprintf("worker:w%d", i)
		o.node(id, "")
		d.workers = append(d.workers, id)
	}
	procs := nodes * 6 / 10
	var all []string
	for p := 0; p < procs; {
		app := fmt.Sprintf("app%d", rng.IntN(apps))
		chain := 8 + rng.IntN(5)
		prev := ""
		for k := 0; k < chain && p < procs; k++ {
			id := fmt.Sprintf("process:%s/P%d", app, p)
			p++
			o.node(id, "")
			all = append(all, id)
			o.edge("application:"+app, "contains", id)
			if prev == "" {
				d.heads = append(d.heads, id)
			} else {
				o.edge(prev, "calls", id)
			}
			prev = id
			for range 1 + rng.IntN(3) {
				o.edge(id, "uses", d.workers[rng.IntN(workers)])
			}
			o.edge(id, "realizes", fmt.Sprintf("capability:cap%d", rng.IntN(caps)))
		}
	}
	var st statements
	n := 0
	for i := range nodes / 50 {
		pol := fmt.Sprintf("policy:01890a5d-ac96-774b-bcce-%012d", i)
		d.policies = append(d.policies, pol)
		fan := 1 + rng.IntN(4)
		if i < 20 {
			fan = 500
		}
		for range fan {
			n++
			obj := fmt.Sprintf("capability:cap%d", rng.IntN(caps))
			if rng.IntN(2) == 0 {
				obj = all[rng.IntN(len(all))]
			}
			v := native.VerificationVerified
			if rng.IntN(4) == 0 {
				v = native.VerificationUnverified
			}
			st = append(st, stmt(n, pol, "governs", obj, v))
		}
	}
	ix := index.New([]index.Source{o}, st.scan, clock)
	if err := ix.Rebuild(context.Background()); err != nil {
		b.Fatal(err)
	}
	var err error
	if d.pin, err = ix.Pin(); err != nil {
		b.Fatal(err)
	}
	return d
}

// scopeRule files an application's processes under one of benchProjects projects.
type scopeRule struct{ member []bool }

func newScopeRule(projects int) *scopeRule {
	r := &scopeRule{member: make([]bool, benchProjects)}
	for i := range projects {
		r.member[i] = true
	}
	return r
}

func (r *scopeRule) Decide(_ context.Context, _ *httpapi.Principal, _ objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	for i, o := range objs {
		if o.Kind != "process" && o.Kind != "application" {
			out[i] = objectauth.Allow
			continue
		}
		app, _, _ := strings.Cut(o.ID, "/")
		h := fnv.New32a()
		h.Write([]byte(app))
		if r.member[h.Sum32()%benchProjects] {
			out[i] = objectauth.Allow
		}
	}
	return nil
}

func BenchmarkDeepEstate(b *testing.B) {
	for _, size := range benchSizes {
		d := buildDeepEstate(b, size)
		shapes := []struct {
			name  string
			start func(i int) string
			q     Query
		}{
			{"impact", func(i int) string { return d.workers[i%len(d.workers)] }, Query{Steps: []Step{
				hop("in", 1, "uses"), hop("in", 12, "calls"), hop("out", 1, "realizes"), hop("in", 1, "needs", "governs")}}},
			{"chain", func(i int) string { return d.heads[i%len(d.heads)] }, Query{Steps: []Step{
				hop("out", 12, "calls"), hop("out", 1, "uses", "realizes"), hop("in", 1, "governs")}}},
			{"policy", func(i int) string { return d.policies[i%20] }, Query{Verification: VerifiedOnly, Steps: []Step{
				hop("out", 1, "governs"), hop("in", 1, "realizes"), hop("in", 1, "contains")}}},
			// From a wide policy through what realizes its capabilities to their
			// workers and callees: the widest walk that stays under the cap and is
			// estimated under ten times it, so it is walked and not refused.
			{"wide", func(i int) string { return d.policies[i%20] }, Query{Steps: []Step{
				hop("out", 1, "governs"), hop("in", 1, "realizes"), hop("out", 1, "uses"), hop("out", 2, "calls")}}},
			// From a wide policy to every process of every application it touches:
			// estimated far over ten times the cap, so refused after the first hop.
			{"refused", func(i int) string { return d.policies[i%20] }, Query{Steps: []Step{
				hop("out", 1, "governs"), hop("in", 1, "realizes", "contains"), hop("out", 1, "contains"), hop("out", 1, "uses", "calls")}}},
		}
		for _, sh := range shapes {
			for _, projects := range []int{1, 10, 100} {
				b.Run(fmt.Sprintf("%s/nodes=%d/projects=%d", sh.name, size, projects), func(b *testing.B) {
					e := New(newScopeRule(projects), Limits{VisitCap: 10_000, Deadline: time.Minute}, time.Now)
					lat := make([]time.Duration, 0, b.N)
					visits, partial, found, refused := 0, 0, 0, 0
					runtime.GC() // the estate's build garbage is not the query's
					b.ResetTimer()
					for i := range b.N {
						q := sh.q
						q.Start = []string{sh.start(i)}
						t := time.Now()
						a, err := e.Run(context.Background(), d.pin, bob, q)
						lat = append(lat, time.Since(t))
						if errors.Is(err, ErrTooLarge) {
							refused++
						}
						if err != nil {
							continue
						}
						found++
						visits += a.Visits
						if a.Partial != "" {
							partial++
						}
					}
					b.StopTimer()
					slices.Sort(lat)
					b.ReportMetric(float64(lat[len(lat)/2].Microseconds()), "p50-µs")
					b.ReportMetric(float64(lat[len(lat)*99/100].Microseconds()), "p99-µs")
					if found > 0 {
						b.ReportMetric(float64(visits)/float64(found), "visits/query")
					}
					b.ReportMetric(float64(partial), "partial")
					b.ReportMetric(float64(refused), "refused")
				})
			}
		}
	}
}

var benchSizes = []int{100_000, 1_000_000}
