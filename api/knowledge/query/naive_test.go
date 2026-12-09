package query

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

// generated is a random estate: owned nodes and edges, statements in the snapshot,
// statements and verdicts in the delta, and a rule hiding a random share.
type generated struct {
	ix    *index.Index
	pin   *index.Pin
	rule  *rule
	nodes map[string][]string // by kind
}

var ownedKinds = []string{"application", "process", "worker", "decision", "capability", "valuestream", "stage"}

func generate(t *testing.T, rng *rand.Rand) *generated {
	o := &owner{}
	g := &generated{rule: hiding(), nodes: map[string][]string{}}
	add := func(kind, id string) {
		g.nodes[kind] = append(g.nodes[kind], id)
		if rng.IntN(4) == 0 {
			g.rule.hidden[id] = true
		}
	}
	for _, kind := range ownedKinds {
		for i := range 2 + rng.IntN(8) {
			var id string
			switch kind {
			case "process":
				id = fmt.Sprintf("process:app%d/P%d", rng.IntN(3), i)
			case "stage":
				id = fmt.Sprintf("stage:vs%d/s%d", rng.IntN(3), i)
			default:
				id = fmt.Sprintf("%s:%s%d", kind, kind[:3], i)
			}
			o.node(id, "")
			add(kind, id)
		}
	}
	for i := range 1 + rng.IntN(6) {
		add("policy", fmt.Sprintf("policy:01890a5d-ac96-774b-bcce-%012d", i))
	}
	add("source", "source:file/a")
	pick := func(kinds []string) string {
		for {
			ns := g.nodes[kinds[rng.IntN(len(kinds))]]
			if len(ns) > 0 {
				return ns[rng.IntN(len(ns))]
			}
		}
	}
	var asserted, owned []graphmodel.EdgeKind
	for _, ek := range graphmodel.EdgeKinds() {
		switch {
		case ek.Name == "supersedes" || ek.Name == "about" || ek.Name == "version-of" || ek.Name == "contains":
		case ek.Layer == graphmodel.Asserted:
			asserted = append(asserted, ek)
		default:
			owned = append(owned, ek)
		}
	}
	for range 10 + rng.IntN(40) {
		ek := owned[rng.IntN(len(owned))]
		o.edge(pick(ek.From), ek.Name, pick(ek.To))
	}
	var st statements
	statement := func(i int) native.Assertion {
		ek := asserted[rng.IntN(len(asserted))]
		a := stmt(i, pick(ek.From[:1]), ek.Name, pick(ek.To), native.Verification(1+rng.IntN(5)))
		if rng.IntN(3) == 0 {
			a.ValidFrom = t0.Add(-time.Duration(rng.IntN(100)) * 24 * time.Hour).UnixNano()
			a.ValidTo = t0.Add(time.Duration(rng.IntN(100)-50) * 24 * time.Hour).UnixNano()
		}
		if rng.IntN(5) == 0 {
			g.rule.hidden["assertion:"+a.ID.String()] = true
		}
		return a
	}
	n := 5 + rng.IntN(20)
	for i := range n {
		st = append(st, statement(i+1))
	}
	g.ix, _ = pinOf(t, o, st)
	for i := range rng.IntN(10) {
		a := statement(n + i + 1)
		if rng.IntN(3) == 0 {
			a.Supersedes = uid(1 + rng.IntN(n))
		}
		g.ix.Assert(a)
	}
	for range rng.IntN(6) {
		g.ix.Verify(uid(1+rng.IntN(n)), native.Verification(1+rng.IntN(5)))
	}
	var err error
	if g.pin, err = g.ix.Pin(); err != nil {
		t.Fatal(err)
	}
	return g
}

func (g *generated) query(rng *rand.Rand) Query {
	kinds := append(ownedKinds, "policy", "policy")
	q := Query{Verification: []string{"", VerifiedOnly, IncludeRetired}[rng.IntN(3)]}
	for range 1 + rng.IntN(2) {
		ns := g.nodes[kinds[rng.IntN(len(kinds))]]
		q.Start = append(q.Start, ns[rng.IntN(len(ns))])
	}
	names := []string{}
	for _, ek := range graphmodel.EdgeKinds() {
		names = append(names, ek.Name)
	}
	for range 1 + rng.IntN(3) {
		var s Step
		for range 1 + rng.IntN(4) {
			s.Edges = append(s.Edges, names[rng.IntN(len(names))])
		}
		s.Direction = []string{"out", "in", "both"}[rng.IntN(3)]
		s.Depth = 1 + rng.IntN(4)
		q.Steps = append(q.Steps, s)
	}
	if rng.IntN(3) == 0 {
		at := t0.Add(-time.Duration(rng.IntN(100)) * 24 * time.Hour)
		q.Time = &Time{ValidAt: &at}
	}
	return q
}

type seen struct {
	ID, Edge, From, To, Assertion string
	Depth                         int
}

// naive answers q deciding one object at a time, with no batching and no cap.
func naive(t *testing.T, pin *index.Pin, az objectauth.Authorizer, q Query) ([]seen, []Restricted, int, error) {
	pl, err := compile(q, Limits{VisitCap: 1 << 30, Deadline: time.Hour}, t0)
	if err != nil {
		t.Fatal(err)
	}
	see := func(o objectauth.Object) bool {
		d := []objectauth.Decision{objectauth.Deny}
		if err := objectauth.Check(context.Background(), az, bob, objectauth.See, []objectauth.Object{o}, d); err != nil {
			t.Fatal(err)
		}
		return d[0].Allowed()
	}
	reached := map[index.Ref]bool{}
	var front []index.Ref
	for _, id := range pl.starts {
		r, ok := pin.Lookup(id)
		if !ok || !see(object(id)) {
			return nil, nil, 0, ErrNotFound
		}
		reached[r] = true
		front = append(front, r)
	}
	var nodes []seen
	restricted := []Restricted{}
	placed := map[Restricted]bool{}
	visits, depth := 0, 0
	for _, st := range pl.steps {
		level := append([]index.Ref(nil), front...)
		for d := 1; d <= st.depth && len(level) > 0; d++ {
			depth++
			var next []index.Ref
			for _, v := range level {
				vid, _ := pin.Node(v)
				pin.Neighbours(v, st.dir, st.mask, func(e index.Edge) bool {
					if !pl.admits(e) {
						return true
					}
					oid, _ := pin.Node(e.Other)
					if !see(object(oid)) || (!e.Assertion.IsZero() && !see(objectauth.Object{Kind: "assertion", ID: e.Assertion.String()})) {
						r := Restricted{At: vid.String(), Edge: e.Kind, Direction: direction(e.Out)}
						if !placed[r] {
							placed[r] = true
							restricted = append(restricted, r)
						}
						return true
					}
					visits++
					if reached[e.Other] {
						return true
					}
					reached[e.Other] = true
					front = append(front, e.Other)
					next = append(next, e.Other)
					s := seen{ID: oid.String(), Edge: e.Kind, From: vid.String(), To: oid.String(), Depth: depth}
					if !e.Out {
						s.From, s.To = s.To, s.From
					}
					if !e.Assertion.IsZero() {
						s.Assertion = e.Assertion.String()
					}
					nodes = append(nodes, s)
					return true
				})
			}
			level = next
		}
	}
	return nodes, restricted, visits, nil
}

func TestBatchedEqualsNaive(t *testing.T) {
	queries, found := 0, 0
	for seed := range 60 {
		rng := rand.New(rand.NewPCG(uint64(seed), 1))
		g := generate(t, rng)
		e := New(g.rule, Limits{VisitCap: 1 << 30, Deadline: time.Hour}, clock)
		for qi := range 25 {
			q := g.query(rng)
			got, err := e.Run(context.Background(), g.pin, bob, q)
			wantNodes, wantRestricted, wantVisits, wantErr := naive(t, g.pin, g.rule, q)
			if !errors.Is(err, wantErr) && err != wantErr {
				t.Fatalf("seed %d query %d: err %v, naive %v", seed, qi, err, wantErr)
			}
			queries++
			if err != nil {
				continue
			}
			found++
			var gotNodes []seen
			for _, n := range got.Nodes {
				gotNodes = append(gotNodes, seen{ID: n.ID, Edge: n.Via.Edge, From: n.Via.From, To: n.Via.To, Assertion: n.Via.Assertion, Depth: n.Depth})
			}
			if !reflect.DeepEqual(gotNodes, wantNodes) || !reflect.DeepEqual(got.Restricted, wantRestricted) || got.Visits != wantVisits {
				t.Fatalf("seed %d query %d %+v:\nbatched %+v %+v %d\nnaive   %+v %+v %d",
					seed, qi, q, gotNodes, got.Restricted, got.Visits, wantNodes, wantRestricted, wantVisits)
			}
		}
	}
	if found < queries/3 {
		t.Fatalf("only %d of %d generated queries had a visible start", found, queries)
	}
}
