package query

import (
	"context"
	"errors"
	"math/rand"
	"sort"
	"testing"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/objectauth"
)

// reference is a naive walk with one decision per node, no batching, no CSR:
// what Run must agree with.
func reference(t *testing.T, ix *Index, az objectauth.Authorizer, p *httpapi.Principal, q *Query) (nodes []int32, stops, visits int) {
	t.Helper()
	see := func(v int32) bool {
		out := make([]objectauth.Decision, 1)
		n := ix.Nodes[v]
		if err := objectauth.Check(context.Background(), az, p, objectauth.See, []objectauth.Object{{Kind: ix.Kinds[n.Kind], ID: n.ID}}, out); err != nil {
			t.Fatal(err)
		}
		return out[0].Allowed()
	}
	in := map[int32]bool{}
	denied := map[int32]bool{}
	var front []int32
	for _, s := range q.Start {
		if see(s) && !in[s] {
			in[s] = true
			front = append(front, s)
		}
	}
	for _, st := range q.Steps {
		level := append([]int32(nil), front...)
		for d := 0; d < st.Depth && len(level) > 0; d++ {
			var next []int32
			for _, v := range level {
				for i := range ix.Edges {
					e := &ix.Edges[i]
					if st.Edges&(1<<e.Kind) == 0 {
						continue
					}
					from, to := e.From, e.To
					if st.In {
						from, to = e.To, e.From
					}
					if from != v {
						continue
					}
					visits++
					if !q.admits(e) || in[to] || denied[to] {
						continue
					}
					if see(to) {
						in[to] = true
						next = append(next, to)
						nodes = append(nodes, to)
					} else {
						denied[to] = true
						stops++
					}
				}
			}
			front = append(front, next...)
			level = next
		}
	}
	return nodes, stops, visits
}

func ids(a Answer) []int32 {
	var out []int32
	for _, h := range a.Nodes {
		out = append(out, h.Node)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func small(t *testing.T) (*Estate, *Index, *Scope) {
	t.Helper()
	e := Generate(3000, 5)
	// 90 % of the edges in the snapshot, the rest in the delta.
	return e, Build(e.Nodes, e.Edges, e.Kinds, e.EKind, len(e.Edges)*9/10), NewScope(e)
}

func TestRunAgreesWithTheNaiveWalk(t *testing.T) {
	e, ix, sc := small(t)
	w := NewWalker(ix)
	r := rand.New(rand.NewSource(1))
	shapes := []func() Query{
		func() Query { // impact of a worker
			ws := e.ByKind["worker"]
			return Query{Start: []int32{ws[r.Intn(len(ws))]}, Steps: []Step{
				{Edges: e.Mask("uses"), In: true, Depth: 1}, {Edges: e.Mask("calls"), In: true, Depth: 2},
				{Edges: e.Mask("realizes"), Depth: 1}, {Edges: e.Mask("needs", "governs"), In: true, Depth: 1}}}
		},
		func() Query { // policies governing a process, as of a past time, verified only
			ps := e.ByKind["process"]
			return Query{Start: []int32{ps[r.Intn(len(ps))]}, ValidAt: r.Int63n(Now), VerifiedOnly: true, Steps: []Step{
				{Edges: e.Mask("realizes"), Depth: 1}, {Edges: e.Mask("governs"), In: true, Depth: 1}}}
		},
		func() Query { // governance scope of a policy, as known at a past time, with retired edges
			ps := e.ByKind["policy"]
			return Query{Start: []int32{ps[r.Intn(len(ps))]}, KnownAt: r.Int63n(Now), IncludeRetired: true, Steps: []Step{
				{Edges: e.Mask("governs"), Depth: 1}, {Edges: e.Mask("realizes"), In: true, Depth: 1}, {Edges: e.Mask("contains"), In: true, Depth: 1}}}
		},
	}
	totalNodes, totalStops := 0, 0
	defer func() {
		if totalNodes == 0 || totalStops == 0 {
			t.Fatalf("vacuous: %d nodes, %d stops over all queries", totalNodes, totalStops)
		}
	}()
	for _, p := range []*httpapi.Principal{Ops, Bob} {
		for i := 0; i < 300; i++ {
			q := shapes[i%len(shapes)]()
			a, err := w.Run(context.Background(), sc, p, &q)
			wantNodes, wantStops, wantVisits := reference(t, ix, sc, p, &q)
			if errors.Is(err, ErrNotFound) {
				if wantNodes != nil || wantVisits != 0 {
					t.Fatalf("start hidden for Run but not for the reference")
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			totalNodes += len(wantNodes)
			totalStops += wantStops
			sort.Slice(wantNodes, func(i, j int) bool { return wantNodes[i] < wantNodes[j] })
			got := ids(a)
			if a.Visits != wantVisits || len(a.Stops) != wantStops || len(got) != len(wantNodes) {
				t.Fatalf("%s query %d: visits %d/%d stops %d/%d nodes %d/%d", p.UserID, i, a.Visits, wantVisits, len(a.Stops), wantStops, len(got), len(wantNodes))
			}
			for k := range got {
				if got[k] != wantNodes[k] {
					t.Fatalf("%s query %d: node sets differ", p.UserID, i)
				}
			}
		}
	}
}

// tiny is a hand-made index: a policy governing two capabilities, one edge
// verified and valid only in [100, 200), the other unverified and open.
func tiny() (*Index, *Scope, uint32) {
	kinds := []string{"policy", "capability"}
	ekinds := []string{"governs"}
	nodes := []Node{{ID: "policy:1", Kind: 0, Name: "privacy rule", Project: "a"}, {ID: "capability:x", Kind: 1, Name: "billing", Project: "a"},
		{ID: "capability:y", Kind: 1, Name: "privacy desk", Project: "hidden"}, {ID: "capability:z", Kind: 1, Name: "payroll", Project: "a"}}
	edges := []Edge{
		{From: 0, To: 1, Kind: 0, Verif: Verified, ValidFrom: 100, ValidTo: 200, Recorded: 10},
		{From: 0, To: 3, Kind: 0, Verif: Unverified, ValidFrom: 0, ValidTo: Open, Recorded: 50},
		{From: 0, To: 2, Kind: 0, Verif: Verified, ValidFrom: 0, ValidTo: Open, Recorded: 10},
	}
	sc := &Scope{ProjectOf: map[string]string{}, Public: map[string]bool{"a": true}, Owner: map[string]string{}, Members: map[string]map[string]bool{}}
	for _, n := range nodes {
		sc.ProjectOf[n.ID] = n.Project
	}
	return Build(nodes, edges, kinds, ekinds, 3), sc, 1
}

func TestFiltersAndStops(t *testing.T) {
	ix, sc, governs := tiny()
	w := NewWalker(ix)
	ctx := context.Background()
	run := func(q Query) Answer {
		t.Helper()
		q.Start = []int32{0}
		q.Steps = []Step{{Edges: governs, Depth: 1}}
		a, err := w.Run(ctx, sc, Bob, &q)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	if a := run(Query{}); len(a.Nodes) != 1 || a.Nodes[0].Node != 3 || len(a.Stops) != 1 {
		t.Fatalf("now: want z plus one placeholder, got %+v", a)
	}
	if a := run(Query{ValidAt: 150}); len(a.Nodes) != 2 {
		t.Fatalf("valid at 150: want x and z, got %+v", a)
	}
	if a := run(Query{ValidAt: 150, VerifiedOnly: true}); len(a.Nodes) != 1 || a.Nodes[0].Node != 1 {
		t.Fatalf("verified only at 150: want x, got %+v", a)
	}
	if a := run(Query{ValidAt: 150, KnownAt: 20}); len(a.Nodes) != 1 || a.Nodes[0].Node != 1 {
		t.Fatalf("known at 20: z was not recorded yet, got %+v", a)
	}
}

func TestHiddenStartIsNotFound(t *testing.T) {
	ix, sc, governs := tiny()
	_, err := NewWalker(ix).Run(context.Background(), sc, Bob, &Query{Start: []int32{2}, Steps: []Step{{Edges: governs, In: true, Depth: 1}}})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

type failing struct{}

func (failing) Decide(context.Context, *httpapi.Principal, objectauth.Action, []objectauth.Object, []objectauth.Decision) error {
	return errors.New("pdp down")
}

func TestAuthorizationErrorFailsTheWholeQuery(t *testing.T) {
	ix, _, governs := tiny()
	a, err := NewWalker(ix).Run(context.Background(), failing{}, Bob, &Query{Start: []int32{0}, Steps: []Step{{Edges: governs, Depth: 1}}})
	if err == nil || len(a.Nodes) != 0 {
		t.Fatalf("want an error and no nodes, got %+v, %v", a, err)
	}
}

func TestCapAndBudget(t *testing.T) {
	e, ix, sc := small(t)
	w := NewWalker(ix)
	q := Query{Start: e.ByKind["worker"][:1], Steps: []Step{{Edges: e.Mask("uses"), In: true, Depth: 1}, {Edges: e.Mask("calls", "realizes"), Depth: 3}}}
	full, err := w.Run(context.Background(), sc, Ops, &q)
	if err != nil || full.Visits < 3 {
		t.Fatalf("setup: %v, %+v", err, full)
	}
	q.VisitCap = 2
	a, _ := w.Run(context.Background(), sc, Ops, &q)
	if !a.Partial || a.Visits != 2 {
		t.Fatalf("cap 2: want partial with 2 visits, got %+v", a)
	}
	q.VisitCap, q.Budget = 0, 1
	a, _ = w.Run(context.Background(), sc, Ops, &q)
	if !a.Refused || len(a.Nodes) != 0 {
		t.Fatalf("budget 1: want a refusal with no nodes, got %+v", a)
	}
}

func TestPinnedVersionIgnoresLaterEdges(t *testing.T) {
	ix, sc, governs := tiny()
	v := ix.Version()
	ix.Nodes = append(ix.Nodes, Node{ID: "capability:new", Kind: 1, Name: "new", Project: "a"})
	sc.ProjectOf["capability:new"] = "a"
	w := NewWalker(ix)
	ix.Append(Edge{From: 0, To: 4, Kind: 0, Verif: Verified, ValidTo: Open, Recorded: 60})
	q := Query{Start: []int32{0}, Steps: []Step{{Edges: governs, Depth: 1}}}
	old, _ := w.runAt(context.Background(), sc, Bob, &q, v)
	now, _ := w.Run(context.Background(), sc, Bob, &q)
	if len(now.Nodes) != len(old.Nodes)+1 {
		t.Fatalf("pinned read saw the later edge or the delta was not walked: old %d now %d", len(old.Nodes), len(now.Nodes))
	}
}

func TestSearchReturnsVisibleOnly(t *testing.T) {
	ix, sc, _ := tiny()
	got, _, err := NewWalker(ix).Search(context.Background(), sc, Bob, "priv", 10)
	if err != nil || len(got) != 1 || got[0] != 0 {
		t.Fatalf("want only the policy, got %v %v", got, err)
	}
}
