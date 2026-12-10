package api

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/knowledge/query"
)

// BenchmarkKnowledgeDeepEstate is AKE10 §6's measurement of the default visit cap
// with the real adapters: the deep estate of api/knowledge/query's benchmark (call
// chains 8 to 12 deep, 20 policies governing 500 capabilities and processes each),
// at 10⁵ and 10⁶ nodes, walked by a principal who is a member of 1, 10 and 100 of
// its applications. Every frontier is decided by knowledgeAuthorizer: the project
// store for applications and processes, the role rule for workers and capabilities,
// and the native store's records for every statement and policy, with one
// authorizer per query as the routes build it. The gate is p99
// under 50 ms for a walk capped at 10,000; the numbers are recorded in ADR-0589
// and ADR-0587.
func BenchmarkKnowledgeDeepEstate(b *testing.B) {
	for _, size := range []int{100_000, 1_000_000} {
		d := buildKnowledgeDeepEstate(b, size)
		shapes := []struct {
			name  string
			start func(i, projects int) string
			q     query.Query
		}{
			{"impact", func(i, _ int) string { return d.workers[i%len(d.workers)] }, query.Query{Steps: []query.Step{
				kbHop("in", 1, "uses"), kbHop("in", 12, "calls"), kbHop("out", 1, "realizes"), kbHop("in", 1, "needs", "governs")}}},
			{"chain", func(i, projects int) string { h := d.heads[i%projects]; return h[i%len(h)] }, query.Query{Steps: []query.Step{
				kbHop("out", 12, "calls"), kbHop("out", 1, "uses", "realizes"), kbHop("in", 1, "governs")}}},
			{"policy", func(i, _ int) string { return d.policies[i%20] }, query.Query{Verification: query.VerifiedOnly, Steps: []query.Step{
				kbHop("out", 1, "governs"), kbHop("in", 1, "realizes"), kbHop("in", 1, "contains")}}},
			{"wide", func(i, _ int) string { return d.policies[i%20] }, query.Query{Steps: []query.Step{
				kbHop("out", 1, "governs"), kbHop("in", 1, "realizes"), kbHop("out", 1, "uses"), kbHop("in", 2, "calls")}}},
		}
		for _, sh := range shapes {
			for _, projects := range []int{1, 10, 100} {
				b.Run(fmt.Sprintf("%s/nodes=%d/projects=%d", sh.name, size, projects), func(b *testing.B) {
					d.member(b, projects)
					lat := make([]time.Duration, 0, b.N)
					visits, found, partial, refused := 0, 0, 0, 0
					runtime.GC()
					b.ResetTimer()
					for i := range b.N {
						q := sh.q
						q.Start = []string{sh.start(i, projects)}
						t := time.Now()
						// As a route does: an authorizer per request.
						e := query.New(d.srv.knowledgeAuthorizer(), query.Limits{VisitCap: 10_000, Deadline: time.Minute}, time.Now)
						a, err := e.Run(context.Background(), d.pin, kbAlice, q)
						lat = append(lat, time.Since(t))
						switch {
						case errors.Is(err, query.ErrTooLarge):
							refused++
						case err != nil:
							b.Fatalf("%s from %s: %v", sh.name, q.Start[0], err)
						default:
							found++
							visits += a.Visits
							if a.Partial != "" {
								partial++
							}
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

// kbAlice walks the estate: an operator, so that workers are hers to see, and a
// member of as many applications as the run asks.
var kbAlice = &httpapi.Principal{UserID: "usr_alice", Username: "alice", Roles: []string{RoleOperator}}

// BenchmarkKnowledgeProjection is AKE7 §6's measurement of the projection with the
// real adapters, on the deep estate of BenchmarkKnowledgeDeepEstate at 10⁵ nodes:
// the derived estate, all three layers, and all three scoped to one application,
// for a principal who is a member of 1, 10 and 100 applications. Every node of the
// drawn kinds is decided, so it is the projection's worst case: what the opening of
// the Atlas Graph view costs on the server.
func BenchmarkKnowledgeProjection(b *testing.B) {
	d := buildKnowledgeDeepEstate(b, 100_000)
	all := []string{"derived", "modeled", "asserted"}
	for _, sh := range []struct {
		name string
		pr   query.Projection
	}{
		{"derived", query.Projection{}},
		{"all-layers", query.Projection{Layers: all}},
		{"one-application", query.Projection{Layers: all, Applications: []string{"app0"}}},
	} {
		for _, projects := range []int{1, 10, 100} {
			b.Run(fmt.Sprintf("%s/projects=%d", sh.name, projects), func(b *testing.B) {
				d.member(b, projects)
				lat := make([]time.Duration, 0, b.N)
				nodes, clusters := 0, 0
				runtime.GC()
				b.ResetTimer()
				for range b.N {
					t := time.Now()
					a, err := query.New(d.srv.knowledgeAuthorizer(), query.DefaultLimits, time.Now).Project(context.Background(), d.pin, kbAlice, sh.pr)
					lat = append(lat, time.Since(t))
					if err != nil {
						b.Fatalf("%s: %v", sh.name, err)
					}
					nodes, clusters = len(a.Nodes), len(a.Clusters)
				}
				b.StopTimer()
				slices.Sort(lat)
				b.ReportMetric(float64(lat[len(lat)/2].Microseconds()), "p50-µs")
				b.ReportMetric(float64(lat[len(lat)*99/100].Microseconds()), "p99-µs")
				b.ReportMetric(float64(nodes), "nodes")
				b.ReportMetric(float64(clusters), "clusters")
			})
		}
	}
}

func kbHop(dir string, depth int, edges ...string) query.Step {
	return query.Step{Edges: edges, Direction: dir, Depth: depth}
}

type kbEstate struct {
	srv      *Server
	pin      *index.Pin
	apps     int
	workers  []string
	heads    [][]string // the call chains' first processes, by application
	policies []string   // the widest first, all filed into app0
}

// member makes alice a viewer of the first n applications and of no other.
func (d *kbEstate) member(b *testing.B, n int) {
	for i := range d.apps {
		p := project{ID: fmt.Sprintf("p%d", i), Key: fmt.Sprintf("app%d", i), Name: fmt.Sprintf("App %d", i), OwnerID: "usr_owner",
			Visibility: VisibilityShared, CreatedAt: 1, UpdatedAt: 1}
		if i < n {
			p.Members = []projectMember{{Ref: principalRef{Type: PrincipalTypeUser, ID: kbAlice.UserID}, Role: ScopeRoleViewer}}
		}
		if err := d.srv.projects.Save(p); err != nil {
			b.Fatal(err)
		}
	}
}

// kbOwner is the owners' graph of the estate.
type kbOwner struct {
	nodes []graphmodel.Node
	edges []graphmodel.Edge
}

func (o *kbOwner) Scan(_ context.Context, node func(graphmodel.Node) error, edge func(graphmodel.Edge) error) error {
	for _, n := range o.nodes {
		if err := node(n); err != nil {
			return err
		}
	}
	for _, e := range o.edges {
		if err := edge(e); err != nil {
			return err
		}
	}
	return nil
}

func (o *kbOwner) node(id string) {
	o.nodes = append(o.nodes, graphmodel.Node{ID: graphmodel.MustParse(id), State: graphmodel.Resolved})
}

func (o *kbOwner) edge(from, kind, to string) {
	o.edges = append(o.edges, graphmodel.Edge{Kind: kind, From: graphmodel.MustParse(from), To: graphmodel.MustParse(to), Provenance: "derived"})
}

// buildKnowledgeDeepEstate builds the estate with the same seed and proportions as
// api/knowledge/query's, writes its statements to a real store, and builds the
// index over both.
func buildKnowledgeDeepEstate(b *testing.B, nodes int) *kbEstate {
	rng := rand.New(rand.NewPCG(42, uint64(nodes)))
	o := &kbOwner{}
	d := &kbEstate{srv: newServerForErrors(b), apps: max(nodes/200, 100)}
	d.srv.authEnabled = true
	d.heads = make([][]string, d.apps)
	for i := range d.apps {
		o.node(fmt.Sprintf("application:app%d", i))
	}
	caps := nodes / 10
	for i := range caps {
		id := fmt.Sprintf("capability:cap%d", i)
		o.node(id)
		for range rng.IntN(3) {
			o.edge(id, "requires", fmt.Sprintf("capability:cap%d", rng.IntN(caps)))
		}
	}
	workers := nodes / 20
	for i := range workers {
		id := fmt.Sprintf("worker:w%d", i)
		o.node(id)
		d.workers = append(d.workers, id)
	}
	procs := nodes * 6 / 10
	var all []string
	for p := 0; p < procs; {
		app := rng.IntN(d.apps)
		chain := 8 + rng.IntN(5)
		prev := ""
		for k := 0; k < chain && p < procs; k++ {
			id := fmt.Sprintf("process:app%d/P%d", app, p)
			p++
			o.node(id)
			all = append(all, id)
			o.edge(fmt.Sprintf("application:app%d", app), "contains", id)
			if prev == "" {
				d.heads[app] = append(d.heads[app], id)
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
	for i, h := range d.heads {
		if len(h) == 0 {
			b.Fatalf("application %d has no call chain", i)
		}
	}

	svc, err := knowledge.Open(knowledge.Config{Dir: filepath.Join(b.TempDir(), knowledgeDir), Sources: []index.Source{o}})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = svc.Close() })
	var stmts []native.Assertion
	for i := range nodes / 50 {
		pol := fmt.Sprintf("policy:01890a5d-ac96-774b-bcce-%012d", i)
		d.policies = append(d.policies, pol)
		fan := 1 + rng.IntN(4)
		container := fmt.Sprintf("application:app%d", rng.IntN(d.apps))
		if i < 20 {
			fan, container = 500, "application:app0"
		}
		for range fan {
			obj := fmt.Sprintf("capability:cap%d", rng.IntN(caps))
			if rng.IntN(2) == 0 {
				obj = all[rng.IntN(len(all))]
			}
			v := native.VerificationVerified
			if rng.IntN(4) == 0 {
				v = native.VerificationUnverified
			}
			stmts = append(stmts, native.Assertion{Subject: pol, Predicate: "governs", Object: obj, Container: container,
				ValidTo: native.OpenValidTo, Provenance: native.ProvenanceAsserted, Verification: v, By: "usr_owner", OntologyVersion: "1"})
		}
	}
	kbWriteAll(b, svc.Store(), stmts)
	svc.Start()
	for deadline := time.Now().Add(10 * time.Minute); !svc.Ready(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			b.Fatal("the index was never built")
		}
	}
	d.srv.knowledge, d.srv.knowledgeOn = svc, true
	if d.pin, err = svc.Index().Pin(); err != nil {
		b.Fatal(err)
	}
	return d
}

// kbWriteAll writes the statements through 64 concurrent writers, as group commit
// is fastest.
func kbWriteAll(b *testing.B, st *native.Store, stmts []native.Assertion) {
	work := make(chan native.Assertion)
	var wg sync.WaitGroup
	for range 64 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for a := range work {
				if _, err := st.Write(context.Background(), a); err != nil {
					b.Error(err)
				}
			}
		}()
	}
	for _, a := range stmts {
		work <- a
	}
	close(work)
	wg.Wait()
	if b.Failed() {
		b.FailNow()
	}
}
