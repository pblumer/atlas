package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

var (
	t0  = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	bob = &httpapi.Principal{UserID: "u-bob", Username: "bob"}
)

func clock() time.Time { return t0 }

// owner is an index source with fixed nodes and edges.
type owner struct {
	nodes []graphmodel.Node
	edges []graphmodel.Edge
}

func (o *owner) Scan(_ context.Context, node func(graphmodel.Node) error, edge func(graphmodel.Edge) error) error {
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

func (o *owner) node(id, label string) {
	o.nodes = append(o.nodes, graphmodel.Node{ID: graphmodel.MustParse(id), State: graphmodel.Resolved, Label: label})
}

func (o *owner) edge(from, kind, to string) {
	o.edges = append(o.edges, graphmodel.Edge{Kind: kind, From: graphmodel.MustParse(from), To: graphmodel.MustParse(to), Provenance: "derived"})
}

func uid(i int) native.ID {
	var x native.ID
	x[6], x[8] = 0x70, 0x80 // version 7, RFC 4122 variant
	x[13], x[14], x[15] = byte(i>>16), byte(i>>8), byte(i)
	return x
}

func stmt(i int, s, p, o string, v native.Verification) native.Assertion {
	return native.Assertion{ID: uid(i), Subject: s, Predicate: p, Object: o, ValidTo: native.OpenValidTo,
		RecordedAt: int64(i), Verification: v}
}

type statements []native.Assertion

func (s statements) scan(fn func(native.Assertion) error) error {
	for _, a := range s {
		if err := fn(a); err != nil {
			return err
		}
	}
	return nil
}

// rule is the stand-in authorizer: everything is visible except what it hides. It
// counts its batches and can fail at a given call.
type rule struct {
	mu      sync.Mutex
	hidden  map[string]bool // "kind:identity"
	failAt  int
	calls   int
	decided int
}

var errOwner = errors.New("owner store unavailable")

func hiding(ids ...string) *rule {
	r := &rule{hidden: map[string]bool{}}
	for _, id := range ids {
		r.hidden[id] = true
	}
	return r
}

func (r *rule) Decide(_ context.Context, _ *httpapi.Principal, a objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.decided += len(objs)
	if r.calls == r.failAt {
		out[0] = objectauth.Allow // written, and still denied by Check
		return errOwner
	}
	if a != objectauth.See {
		return fmt.Errorf("unexpected action %v", a)
	}
	for i, o := range objs {
		if !r.hidden[o.Kind+":"+o.ID] {
			out[i] = objectauth.Allow
		}
	}
	return nil
}

const (
	app    = "application:orders"
	proc1  = "process:orders/Approve"
	proc2  = "process:orders/Ship"
	proc3  = "process:orders/Invoice"
	worker = "worker:io.atlas.http"
	capA   = "capability:order-capture"
	capB   = "capability:billing"
	vs     = "valuestream:order-to-cash"
	stg    = "stage:order-to-cash/capture"
	pol    = "policy:01890a5d-ac96-774b-bcce-b302099a8057"
	pol2   = "policy:01890a5d-ac96-774b-bcce-b302099a8058"
	src    = "source:file/policies.jsonl"
)

func estate() *owner {
	o := &owner{}
	o.node(app, "Order Desk")
	o.node(proc1, "Approve order")
	o.node(proc2, "Ship order")
	o.node(proc3, "Invoice order")
	o.node(worker, "HTTP")
	o.node(capA, "Order capture")
	o.node(capB, "Billing")
	o.node(vs, "Order to cash")
	o.node(stg, "Capture")
	o.edge(app, "contains", proc1)
	o.edge(app, "contains", proc2)
	o.edge(app, "contains", proc3)
	o.edge(proc1, "calls", proc2)
	o.edge(proc2, "calls", proc3)
	o.edge(proc1, "uses", worker)
	o.edge(proc1, "realizes", capA)
	o.edge(proc3, "realizes", capB)
	o.edge(capA, "requires", capB)
	o.edge(vs, "has-stage", stg)
	o.edge(stg, "needs", capA)
	return o
}

var (
	past0 = t0.Add(-100 * 24 * time.Hour).UnixNano()
	past1 = t0.Add(-10 * 24 * time.Hour).UnixNano()
)

func assertions() statements {
	old := stmt(4, pol, "governs", proc3, native.VerificationVerified)
	old.ValidFrom, old.ValidTo = past0, past1
	return statements{
		stmt(1, pol, "governs", capA, native.VerificationVerified),
		stmt(2, pol, "governs", proc1, native.VerificationUnverified),
		stmt(3, pol, "governs", proc2, native.VerificationRejected),
		old,
		stmt(5, pol2, "governs", capA, native.VerificationDisputed),
		stmt(6, pol, "derived-from", src, native.VerificationVerified),
	}
}

func pinOf(t testing.TB, o *owner, st statements) (*index.Index, *index.Pin) {
	t.Helper()
	ix := index.New([]index.Source{o}, st.scan, clock)
	if err := ix.Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	p, err := ix.Pin()
	if err != nil {
		t.Fatal(err)
	}
	return ix, p
}

func run(t *testing.T, az objectauth.Authorizer, pin *index.Pin, q Query) Answer {
	t.Helper()
	a, err := New(az, Limits{}, clock).Run(context.Background(), pin, bob, q)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return a
}

func ids(a Answer) []string {
	out := []string{}
	for _, n := range a.Nodes {
		out = append(out, n.ID)
	}
	return out
}

func hop(dir string, depth int, edges ...string) Step {
	return Step{Edges: edges, Direction: dir, Depth: depth}
}

func TestCompileRefusesWhatTheCatalogueDoesNotDeclare(t *testing.T) {
	ok := Query{Start: []string{proc1}, Steps: []Step{hop("out", 1, "calls")}}
	past := t0.Add(-time.Hour)
	many := func(n int) []string {
		s := make([]string, n)
		for i := range s {
			s[i] = fmt.Sprintf("worker:w%d", i)
		}
		return s
	}
	cases := map[string]func(q *Query){
		"no start":            func(q *Query) { q.Start = nil },
		"too many starts":     func(q *Query) { q.Start = many(MaxStarts + 1) },
		"malformed start":     func(q *Query) { q.Start = []string{"unresolved:x"} },
		"no steps":            func(q *Query) { q.Steps = nil },
		"too many steps":      func(q *Query) { q.Steps = make([]Step, MaxSteps+1) },
		"no edge kinds":       func(q *Query) { q.Steps = []Step{hop("out", 1)} },
		"undeclared edge":     func(q *Query) { q.Steps = []Step{hop("out", 1, "employs")} },
		"bad direction":       func(q *Query) { q.Steps = []Step{hop("sideways", 1, "calls")} },
		"depth zero":          func(q *Query) { q.Steps = []Step{hop("out", 0, "calls")} },
		"depth too deep":      func(q *Query) { q.Steps = []Step{hop("out", MaxDepth+1, "calls")} },
		"undeclared result":   func(q *Query) { q.Result = &Result{Kinds: []string{"employee"}} },
		"knownAt is reserved": func(q *Query) { q.Time = &Time{KnownAt: &past} },
		"bad verification":    func(q *Query) { q.Verification = "mostly" },
		"negative visit cap":  func(q *Query) { q.Bounds = &Bounds{VisitCap: -1} },
		"bad deadline":        func(q *Query) { q.Bounds = &Bounds{Deadline: "soon"} },
		"negative deadline":   func(q *Query) { q.Bounds = &Bounds{Deadline: "-1s"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			q := ok
			mutate(&q)
			if _, err := compile(q, DefaultLimits, t0); !errors.Is(err, ErrInvalid) {
				t.Fatalf("compile = %v, want ErrInvalid", err)
			}
		})
	}
	if _, err := compile(ok, DefaultLimits, t0); err != nil {
		t.Fatalf("the valid query: %v", err)
	}
	_, pin := pinOf(t, estate(), nil)
	r := hiding()
	if _, err := New(r, Limits{}, clock).Run(context.Background(), pin, bob, Query{Start: ok.Start}); !errors.Is(err, ErrInvalid) || r.calls != 0 {
		t.Fatalf("Run of an invalid query = %v after %d batches, want ErrInvalid before any", err, r.calls)
	}
	_, err := compile(Query{Start: ok.Start, Time: &Time{KnownAt: &past}, Steps: ok.Steps}, DefaultLimits, t0)
	if !strings.Contains(err.Error(), "knownAt is reserved") {
		t.Fatalf("the knownAt refusal says %q", err)
	}
}

func TestBoundsOnlyLowerTheCeilings(t *testing.T) {
	lim := Limits{VisitCap: 100, Deadline: time.Second}
	base := Query{Start: []string{proc1, proc1}, Steps: []Step{hop("both", 2, "calls", "uses")}}
	for _, c := range []struct {
		bounds   *Bounds
		visitCap int
		deadline time.Duration
	}{
		{nil, 100, time.Second},
		{&Bounds{}, 100, time.Second},
		{&Bounds{VisitCap: 10, Deadline: "250ms"}, 10, 250 * time.Millisecond},
		{&Bounds{VisitCap: 1000, Deadline: "1h"}, 100, time.Second},
		{&Bounds{Deadline: "0s"}, 100, time.Second},
	} {
		q := base
		q.Bounds = c.bounds
		p, err := compile(q, lim, t0)
		if err != nil {
			t.Fatal(err)
		}
		if p.visitCap != c.visitCap || p.deadline != c.deadline {
			t.Errorf("bounds %+v: cap %d deadline %v, want %d %v", c.bounds, p.visitCap, p.deadline, c.visitCap, c.deadline)
		}
		if len(p.starts) != 1 || p.steps[0].dir != graphmodel.Both || p.mode != Default {
			t.Errorf("plan %+v", p)
		}
	}
	e := New(nil, Limits{}, clock)
	if e.limits != DefaultLimits {
		t.Fatalf("zero limits = %+v, want the defaults", e.limits)
	}
}

func TestAWalkFollowsTypedStepsAndCumulates(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	// U1: what is affected if the worker fails?
	a := run(t, hiding(), pin, Query{
		Start: []string{worker},
		Steps: []Step{
			hop("in", 1, "uses"),
			hop("in", 2, "calls"),
			hop("out", 1, "realizes"),
			hop("in", 1, "needs", "governs"),
		},
	})
	want := []string{proc1, capA, pol, pol2, stg}
	if got := ids(a); !reflect.DeepEqual(got, want) {
		t.Fatalf("nodes = %v, want %v", got, want)
	}
	if len(a.Restricted) != 0 || a.Partial != "" || !a.IndexBuiltAt.Equal(t0) {
		t.Fatalf("answer %+v", a)
	}
	// uses, realizes, then governs at proc1, governs twice and needs at capA
	if a.Visits != 6 {
		t.Fatalf("visits = %d, want 6", a.Visits)
	}
	first := a.Nodes[0]
	if first.Depth != 1 || first.Kind != "process" || first.Layer != "derived" || first.State != "resolved" ||
		first.Via != (Via{Edge: "uses", From: proc1, To: worker, Layer: "derived"}) || first.Current {
		t.Fatalf("first node %+v", first)
	}
	gov := a.Nodes[2]
	if gov.Depth != 4 || gov.Via.Edge != "governs" || gov.Via.From != pol || gov.Via.To != proc1 ||
		gov.Via.Verification != "unverified" || gov.Via.Assertion != uid(2).String() ||
		gov.Via.ValidFrom == nil || !gov.Via.ValidFrom.Equal(time.Unix(0, 0)) || gov.Via.ValidTo != nil {
		t.Fatalf("governs node %+v", gov)
	}
	if a.Nodes[3].Via.Verification != "disputed" {
		t.Fatalf("a disputed link is walked and marked by default: %+v", a.Nodes[3])
	}
}

func TestEveryLevelIsOneBatch(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	az := hiding()
	a := run(t, az, pin, Query{Start: []string{app}, Steps: []Step{hop("out", 3, "contains", "calls", "realizes")}})
	if got := ids(a); !reflect.DeepEqual(got, []string{proc1, proc3, proc2, capA, capB}) {
		t.Fatalf("nodes = %v", got)
	}
	// the starts, then levels 1 and 2; level 3 has nothing left to decide.
	if az.calls != 3 || az.decided != 6 {
		t.Fatalf("calls %d decided %d, want 3 batches deciding 6 objects", az.calls, az.decided)
	}
}

func TestAHiddenStartIsNotFound(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	q := func(start ...string) Query { return Query{Start: start, Steps: []Step{hop("out", 1, "calls")}} }
	e := New(hiding(proc1), Limits{}, clock)
	for _, start := range [][]string{{proc1}, {"process:orders/Nope"}, {proc2, proc1}} {
		a, err := e.Run(context.Background(), pin, bob, q(start...))
		if !errors.Is(err, ErrNotFound) || !reflect.DeepEqual(a, Answer{}) {
			t.Fatalf("start %v: %v %+v, want ErrNotFound and nothing", start, err, a)
		}
	}
	var noone *httpapi.Principal
	if _, err := e.Run(context.Background(), pin, noone, q(proc2)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("nobody: %v", err)
	}
}

func TestAHiddenNodeIsOnePlaceholderWhateverStandsBehindIt(t *testing.T) {
	q := Query{Start: []string{app}, Steps: []Step{hop("out", 1, "contains"), hop("out", 1, "calls")}}
	answer := func(hiddenProcs int) Answer {
		o := estate()
		r := hiding(proc2)
		for i := range hiddenProcs {
			id := fmt.Sprintf("process:orders/Hidden%d", i)
			o.node(id, "")
			o.edge(app, "contains", id)
			o.edge(proc1, "calls", id)
			r.hidden[id] = true
		}
		_, pin := pinOf(t, o, nil)
		return run(t, r, pin, q)
	}
	one := answer(0)
	want := []Restricted{{At: app, Edge: "contains", Direction: "out"}, {At: proc1, Edge: "calls", Direction: "out"}}
	if !reflect.DeepEqual(one.Restricted, want) {
		t.Fatalf("restricted = %+v, want %+v", one.Restricted, want)
	}
	if got := ids(one); !reflect.DeepEqual(got, []string{proc1, proc3}) {
		t.Fatalf("nodes = %v", got)
	}
	// The statistics are of the whole estate, per kind (ADR-0587 T3), so the estimate
	// moves with the estate itself; it is compared in its own test.
	one.Estimate = 0
	for _, n := range []int{1, 7, 40} {
		many := answer(n)
		many.Estimate = 0
		if !reflect.DeepEqual(one, many) {
			t.Fatalf("with %d more hidden processes the answer changed:\n%+v\n%+v", n, one, many)
		}
	}
}

func TestAHiddenStatementIsNotWalked(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	r := hiding("assertion:" + uid(1).String())
	a := run(t, r, pin, Query{Start: []string{capA}, Steps: []Step{hop("in", 1, "governs"), hop("out", 1, "derived-from")}})
	// pol is only reachable from capA through the hidden statement; pol2 is not.
	if got := ids(a); !reflect.DeepEqual(got, []string{pol2}) {
		t.Fatalf("nodes = %v", got)
	}
	if want := []Restricted{{At: capA, Edge: "governs", Direction: "in"}}; !reflect.DeepEqual(a.Restricted, want) {
		t.Fatalf("restricted = %+v", a.Restricted)
	}
}

func TestAnAuthorizationErrorAnswersNothing(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	q := Query{Start: []string{app}, Steps: []Step{hop("out", 3, "contains", "calls")}}
	for _, at := range []int{1, 2} {
		r := hiding()
		r.failAt = at
		a, err := New(r, Limits{}, clock).Run(context.Background(), pin, bob, q)
		if !errors.Is(err, ErrAuthorization) || !errors.Is(err, errOwner) || !reflect.DeepEqual(a, Answer{}) {
			t.Fatalf("failing batch %d: %v %+v", at, err, a)
		}
	}
	if _, err := New(nil, Limits{}, clock).Run(context.Background(), pin, bob, q); !errors.Is(err, ErrAuthorization) {
		t.Fatalf("no authorizer: %v", err)
	}
}

func TestACancelledQueryStops(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	ctx, cancel := context.WithCancel(context.Background())
	r := &cancelling{rule: hiding(), cancel: cancel}
	_, err := New(r, Limits{}, clock).Run(ctx, pin, bob, Query{Start: []string{app}, Steps: []Step{hop("out", 2, "contains", "calls")}})
	if !errors.Is(err, context.Canceled) || errors.Is(err, ErrAuthorization) {
		t.Fatalf("err = %v, want the context's", err)
	}
}

// cancelling cancels the query once the starts are decided.
type cancelling struct {
	*rule
	cancel func()
}

func (c *cancelling) Decide(ctx context.Context, p *httpapi.Principal, a objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	err := c.rule.Decide(ctx, p, a, objs, out)
	c.cancel()
	return err
}

func TestTheVisitCapMakesAMarkedPartialAnswer(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	q := Query{Start: []string{app}, Steps: []Step{hop("out", 2, "contains", "calls")}, Bounds: &Bounds{VisitCap: 2}}
	a := run(t, hiding(), pin, q)
	if a.Partial != PartialVisitCap || a.Visits != 2 || !reflect.DeepEqual(ids(a), []string{proc1, proc3}) {
		t.Fatalf("answer %+v", a)
	}
	// Exactly at the cap with nothing left is complete.
	q.Bounds.VisitCap = 5
	if a := run(t, hiding(), pin, q); a.Partial != "" || a.Visits != 5 {
		t.Fatalf("at the cap: %+v", a)
	}
	// Hidden edges do not count against the cap.
	q.Bounds.VisitCap = 3
	if a := run(t, hiding(), pin, q); a.Partial != PartialVisitCap {
		t.Fatalf("all visible: %+v", a)
	}
	if a := run(t, hiding(proc1), pin, q); a.Partial != "" || a.Visits != 3 || len(a.Restricted) != 1 {
		t.Fatalf("with proc1 hidden: %+v", a)
	}
}

func TestTheDeadlineMakesAMarkedPartialAnswer(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	now := t0
	tick := func() time.Time { now = now.Add(100 * time.Millisecond); return now }
	q := Query{Start: []string{proc1}, Steps: []Step{hop("out", 3, "calls", "realizes")}, Bounds: &Bounds{Deadline: "250ms"}}
	a, err := New(hiding(), Limits{}, tick).Run(context.Background(), pin, bob, q)
	if err != nil {
		t.Fatal(err)
	}
	// The query starts at 100ms, so its deadline is 350ms: levels 1 and 2 run at 200
	// and 300ms, level 3 would at 400ms.
	if a.Partial != PartialDeadline || !reflect.DeepEqual(ids(a), []string{proc2, capA, proc3}) {
		t.Fatalf("answer %+v", a)
	}
}

func TestAQueryThatCannotFitIsRefused(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	q := Query{Start: []string{app}, Steps: []Step{hop("out", 1, "contains"), hop("both", 16, "calls", "contains", "realizes", "requires")},
		Bounds: &Bounds{VisitCap: 4}}
	e := New(hiding(), Limits{}, clock)
	_, err := e.Run(context.Background(), pin, bob, q)
	if !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), "above 40") {
		t.Fatalf("err = %v, want ErrTooLarge naming the budget", err)
	}
	// Capped within the first hop, it is a partial answer, not a refusal.
	q.Bounds.VisitCap = 2
	a, err := e.Run(context.Background(), pin, bob, q)
	if err != nil || a.Partial != PartialVisitCap || a.Estimate <= 20 {
		t.Fatalf("capped first hop: %v %+v", err, a)
	}
}

func TestTheEstimateCountsTheVisibleFrontierOnly(t *testing.T) {
	q := Query{Start: []string{app}, Steps: []Step{hop("out", 1, "contains"), hop("out", 2, "calls")}}
	_, pin := pinOf(t, estate(), nil)
	seen := run(t, hiding(), pin, q)
	hidden := run(t, hiding(proc2, proc3), pin, q)
	st := pin.Stats()
	mean := st.Out["calls"].Mean
	if want := 3 + int(math.Ceil(4*mean+4*mean*mean)); seen.Estimate != want {
		t.Fatalf("estimate = %d, want %d", seen.Estimate, want)
	}
	if hidden.Estimate >= seen.Estimate {
		t.Fatalf("hidden nodes must not raise the estimate: %d vs %d", hidden.Estimate, seen.Estimate)
	}
	if got := estimate(st, 1, []step{{mask: 1, dir: graphmodel.Out, depth: 16}}); got > 16*st.Nodes {
		t.Fatalf("a level reaches at most the estate: %d", got)
	}
}

func TestValidAtFiltersAssertedEdgesAndMarksTheRest(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	q := Query{Start: []string{proc3}, Steps: []Step{hop("in", 1, "governs", "contains")}}
	now := run(t, hiding(), pin, q)
	if got := ids(now); !reflect.DeepEqual(got, []string{app}) || now.Nodes[0].Current {
		t.Fatalf("now: %+v", now)
	}
	at := t0.Add(-50 * 24 * time.Hour)
	q.Time = &Time{ValidAt: &at}
	then := run(t, hiding(), pin, q)
	if got := ids(then); !reflect.DeepEqual(got, []string{app, pol}) {
		t.Fatalf("as of %v: %v", at, got)
	}
	a, p := then.Nodes[0], then.Nodes[1]
	if !a.Current || !a.Via.Current || p.Current || p.Via.Current {
		t.Fatalf("current marks: %+v / %+v", a, p)
	}
	if p.Via.ValidFrom == nil || p.Via.ValidTo == nil || !p.Via.ValidTo.Equal(time.Unix(0, past1)) {
		t.Fatalf("interval %+v", p.Via)
	}
	future := t0.Add(time.Hour)
	q.Time = &Time{ValidAt: &future}
	if fut := run(t, hiding(), pin, q); fut.Nodes[0].Current {
		t.Fatalf("a future validAt is not a past answer: %+v", fut.Nodes[0])
	}
}

func TestVerificationModes(t *testing.T) {
	st := append(assertions(), func() native.Assertion {
		a := stmt(7, pol2, "governs", proc3, native.VerificationVerified)
		a.Supersedes = uid(8)
		return a
	}(), stmt(8, pol2, "governs", proc2, native.VerificationVerified))
	ix, pin := pinOf(t, estate(), st)
	q := Query{Start: []string{pol, pol2}, Steps: []Step{hop("out", 1, "governs")}}
	for mode, want := range map[string][]string{
		"":             {capA, proc1, proc3},
		Default:        {capA, proc1, proc3},
		VerifiedOnly:   {capA, proc3},
		IncludeRetired: {capA, proc1, proc2, proc3},
	} {
		q.Verification = mode
		if got := ids(run(t, hiding(), pin, q)); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", mode, got, want)
		}
	}
	// A verification change in the delta applies to pins taken after it.
	ix.Verify(uid(2), native.VerificationVerified)
	ix.Verify(uid(5), native.VerificationRejected)
	later, err := ix.Pin()
	if err != nil {
		t.Fatal(err)
	}
	q.Verification = VerifiedOnly
	if got := ids(run(t, hiding(), later, q)); !reflect.DeepEqual(got, []string{capA, proc1, proc3}) {
		t.Fatalf("after verifying: %v", got)
	}
	if got := ids(run(t, hiding(), pin, q)); !reflect.DeepEqual(got, []string{capA, proc3}) {
		t.Fatalf("the earlier pin changed: %v", got)
	}
}

func TestAPinnedQueryDoesNotSeeLaterWrites(t *testing.T) {
	ix, pin := pinOf(t, estate(), assertions())
	ix.Assert(stmt(9, pol2, "governs", proc1, native.VerificationVerified))
	later, err := ix.Pin()
	if err != nil {
		t.Fatal(err)
	}
	q := Query{Start: []string{proc1}, Steps: []Step{hop("in", 1, "governs")}}
	if got := ids(run(t, hiding(), pin, q)); !reflect.DeepEqual(got, []string{pol}) {
		t.Fatalf("pinned before: %v", got)
	}
	if got := ids(run(t, hiding(), later, q)); !reflect.DeepEqual(got, []string{pol, pol2}) {
		t.Fatalf("pinned after: %v", got)
	}
}

func TestResultKindsKeepOnlyThoseKinds(t *testing.T) {
	_, pin := pinOf(t, estate(), assertions())
	q := Query{Start: []string{app}, Steps: []Step{hop("out", 2, "contains", "realizes")}, Result: &Result{Kinds: []string{"capability"}}}
	a := run(t, hiding(), pin, q)
	if got := ids(a); !reflect.DeepEqual(got, []string{capA, capB}) {
		t.Fatalf("nodes = %v", got)
	}
	q.Result.Kinds = nil
	a = run(t, hiding(), pin, q)
	if a.Nodes == nil || len(a.Nodes) != 0 || a.Restricted == nil {
		t.Fatalf("an empty result is empty lists, not null: %+v", a)
	}
	raw, _ := json.Marshal(a)
	if !strings.Contains(string(raw), `"nodes":[]`) || !strings.Contains(string(raw), `"restricted":[]`) {
		t.Fatalf("json %s", raw)
	}
}

func TestSearchAuthorizesInBatchesAndNeverCountsHiddenHits(t *testing.T) {
	o := estate()
	r := hiding()
	for i := range 200 {
		id := fmt.Sprintf("worker:mailer-%03d", i)
		o.node(id, fmt.Sprintf("Mailer %d", i))
		if i%2 == 1 {
			r.hidden[id] = true
		}
	}
	_, pin := pinOf(t, o, nil)
	e := New(r, Limits{}, clock)
	ctx := context.Background()

	hits, err := e.Search(ctx, pin, bob, "mail", "", 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 40 || hits[0] != (Hit{ID: "worker:mailer-000", Kind: "worker", State: "resolved"}) || hits[39].ID != "worker:mailer-078" {
		t.Fatalf("hits %d: %+v … %+v", len(hits), hits[0], hits[len(hits)-1])
	}
	if r.calls != 2 || r.decided != 2*SearchBatch {
		t.Fatalf("calls %d decided %d, want two batches of %d", r.calls, r.decided, SearchBatch)
	}

	all, err := e.Search(ctx, pin, bob, "  Mailer ", "worker", 1000)
	if err != nil || len(all) != MaxSearchLimit {
		t.Fatalf("clamped: %d %v", len(all), err)
	}
	def, err := e.Search(ctx, pin, bob, "mailer", "", 0)
	if err != nil || len(def) != DefaultSearchLimit {
		t.Fatalf("default limit: %d %v", len(def), err)
	}
	none, err := e.Search(ctx, pin, bob, "mailer", "capability", 10)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("another kind: %v %v", none, err)
	}
	tail, err := e.Search(ctx, pin, bob, "bill", "", 10)
	if err != nil || len(tail) != 1 || tail[0].ID != capB {
		t.Fatalf("a short last batch: %+v %v", tail, err)
	}
	exact, err := e.Search(ctx, pin, bob, "process:orders/", "", 10)
	if err != nil || len(exact) != 3 {
		t.Fatalf("canonical prefix: %+v %v", exact, err)
	}

	for _, bad := range []struct {
		q, kind string
		limit   int
	}{{"", "", 1}, {"   ", "", 1}, {"mail", "", -1}, {"mail", "employee", 1}} {
		if _, err := e.Search(ctx, pin, bob, bad.q, bad.kind, bad.limit); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v, want ErrInvalid", bad, err)
		}
	}
	for _, at := range []int{1, 2, 4} { // 4 is the short last batch
		f := hiding()
		for i := 1; i < 200; i += 2 {
			f.hidden[fmt.Sprintf("worker:mailer-%03d", i)] = true
		}
		f.failAt = at
		if h, err := New(f, Limits{}, clock).Search(ctx, pin, bob, "mail", "", 100); !errors.Is(err, ErrAuthorization) || h != nil {
			t.Fatalf("failing batch %d: %v %v", at, h, err)
		}
	}
}

func TestTheDigestIsStableAndCanonical(t *testing.T) {
	parse := func(s string) Query {
		var q Query
		if err := json.Unmarshal([]byte(s), &q); err != nil {
			t.Fatal(err)
		}
		return q
	}
	a := parse(`{"start":["worker:w","process:a/p"],"steps":[{"edges":["uses","calls","uses"],"direction":"in","depth":2}],
		"result":{"kinds":["policy","process"]},"time":{"validAt":"2026-06-30T02:00:00+02:00"},"bounds":{"visitCap":5,"deadline":"1000ms"}}`)
	b := parse(`{ "bounds":{"deadline":"1s","visitCap":5}, "verification":"default", "time":{"validAt":"2026-06-30T00:00:00Z"},
		"result":{"kinds":["process","policy"]}, "steps":[{"depth":2,"direction":"in","edges":["calls","uses"]}], "start":["process:a/p","worker:w"] }`)
	if Digest(a) != Digest(b) {
		t.Fatal("the same query in two spellings digests differently")
	}
	if len(Digest(a)) != 64 {
		t.Fatalf("digest %q", Digest(a))
	}
	c := a
	c.Steps = []Step{hop("out", 2, "calls", "uses")}
	if Digest(a) == Digest(c) {
		t.Fatal("different queries share a digest")
	}
	kn := parse(`{"start":["worker:w"],"time":{"knownAt":"2026-06-30T00:00:00Z"},"bounds":{"deadline":"soon"}}`)
	if Digest(kn) == Digest(Query{Start: []string{"worker:w"}}) {
		t.Fatal("knownAt and the bounds are part of the digest")
	}
	if SearchDigest("mail", "", 20) == SearchDigest("mail", "worker", 20) || len(SearchDigest("x", "", 0)) != 64 {
		t.Fatal("search digest")
	}
}

func TestQueryImportsNothingOfTheServer(t *testing.T) {
	pkg, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range pkg.Imports {
		if imp == "github.com/pblumer/atlas/api" ||
			strings.HasPrefix(imp, "github.com/pblumer/atlas/engine") || strings.HasPrefix(imp, "github.com/pblumer/atlas/state") {
			t.Errorf("query imports %s", imp)
		}
	}
}
