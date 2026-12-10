package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/knowledge/query"
	"github.com/pblumer/atlas/api/panorama"
)

func via(edge, from, to string) query.Via { return query.Via{Edge: edge, From: from, To: to} }

// The observed numbers are read for what the answer holds, by the owners' rules:
// processes by their current deployment in the named application, workers by name,
// decisions as deployed. A node no owner holds, of a kind without numbers, or not
// an id at all gets none; an edge gets a count only for calls and uses from a
// deployed process, resolved as the knowledge graph resolves it.
func TestObservedNumbersAreReadForWhatTheAnswerHolds(t *testing.T) {
	srv := resolveFixture(t)
	nodes := []string{
		"process:orders/Process_Approve", "process:billing/Process_Invoice", "worker:office365", "decision:discount",
		"application:orders", "capability:order-capture", "process:orders/Process_Ghost", "process:billing/Process_Approve",
		"worker:nobody", "decision:nothing", "not an id",
	}
	edges := []query.Via{
		via("calls", "process:orders/Process_Approve", "process:billing/Process_Invoice"),
		via("calls", "process:orders/Process_Approve", "process:orders/Process_Ghost"),
		via("calls", "process:orders/Process_Approve", "process:billing/Process_New"), // redirected from Process_Old
		via("uses", "process:orders/Process_Approve", "worker:office365"),
		via("uses", "process:orders/Process_Approve", "decision:discount"),
		via("calls", "process:orders/Process_Approve", "process:billing/Process_Other"), // no call reaches it: zero
		via("contains", "application:orders", "process:orders/Process_Approve"),
		via("uses", "worker:office365", "decision:discount"),
		via("calls", "process:orders/Process_Gone", "process:orders/Process_Approve"),
		via("calls", "not an id", "process:orders/Process_Approve"),
		via("realizes", "process:orders/Process_Approve", "capability:order-capture"),
	}
	obs, err := srv.observe(context.Background(), nodes, edges)
	if err != nil {
		t.Fatal(err)
	}
	if len(obs.Nodes) != 4 || obs.ObservedAt == 0 || obs.Partial {
		t.Fatalf("observed nodes %v", obs.Nodes)
	}
	p := obs.Nodes["process:orders/Process_Approve"]
	if p.Live == nil || *p.Live != 0 || p.Completed == nil || *p.Completed != 0 || p.State != panorama.StateHealthy || p.Severity != panorama.SeverityOK {
		t.Fatalf("process %+v", p)
	}
	held, polled := srv.workerHoldings()
	state, _ := srv.workerStatus("mail", "office365", polled, held)
	if w := obs.Nodes["worker:office365"]; w.State != state || w.Severity != panorama.SeverityOf(state) || w.Live != nil {
		t.Fatalf("worker %+v, want state %s", w, state)
	}
	if d := obs.Nodes["decision:discount"]; d.State != panorama.StateUnbound || d.Severity != panorama.SeverityUnknown {
		t.Fatalf("decision %+v", d)
	}
	var got []string
	for _, e := range obs.Edges {
		if e.Taken != 0 {
			t.Fatalf("an edge nothing ran was taken: %+v", e)
		}
		got = append(got, e.Edge+" "+e.To)
	}
	want := "calls process:billing/Process_Invoice,calls process:orders/Process_Ghost,calls process:billing/Process_New," +
		"uses worker:office365,uses decision:discount,calls process:billing/Process_Other"
	if strings.Join(got, ",") != want {
		t.Fatalf("observed edges\n%s\nwant\n%s", strings.Join(got, ","), want)
	}
}

// An owner that cannot be read fails the numbers, and the request with them.
func TestObservedNumbersFailOnAnOwnerTheyCannotRead(t *testing.T) {
	for _, c := range []struct {
		store string
		nodes []string
		edges []query.Via
	}{
		{"projects", nil, nil},
		{"connectors", []string{"worker:office365"}, nil},
		{"call-overrides", nil, []query.Via{via("calls", "process:orders/Process_Approve", "process:billing/Process_Invoice")}},
	} {
		t.Run(c.store, func(t *testing.T) {
			srv := resolveFixture(t)
			breakStore(t, srv.dataDir, c.store)
			if _, err := srv.observe(context.Background(), c.nodes, c.edges); err == nil {
				t.Fatal("observed numbers from a store that cannot be read")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resolveFixture(t).observe(ctx, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled = %v", err)
	}
}

// Asked for, an answer carries the block; a failure reading it answers 503 with no
// body, as an authorization failure does; the audit line says it was asked.
func TestKnowledgeAnswersCarryObservedNumbersWhenAsked(t *testing.T) {
	f := knowledgeReadFixture(t, true)
	sink := captureAuditLog(t)
	for _, c := range []struct{ path, body string }{
		{"/api/v1/knowledge/projection", `{"observed":true}`},
		{"/api/v1/knowledge/query", `{"start":["application:orders"],"steps":[{"edges":["contains"],"direction":"out","depth":1}],"observed":true}`},
	} {
		h := f.srv.handleKnowledgeProjection
		if strings.HasSuffix(c.path, "query") {
			h = f.srv.handleKnowledgeQuery
		}
		rec := krServe(f.srv, h, kaAdmin, http.MethodPost, c.path, c.body)
		var a struct{ Observed *knowledgeObserved }
		if err := json.Unmarshal(rec.Body.Bytes(), &a); rec.Code != http.StatusOK || err != nil || a.Observed == nil || a.Observed.Nodes == nil || a.Observed.Edges == nil {
			t.Fatalf("%s: %d %s", c.path, rec.Code, rec.Body.String())
		}
	}
	if lines := auditLines(t, sink, "knowledge.projection"); len(lines) != 1 || lines[0]["observed"] != true {
		t.Fatalf("audit %v", lines)
	}
	if lines := auditLines(t, sink, "knowledge.query"); len(lines) != 1 || lines[0]["observed"] != true {
		t.Fatalf("audit %v", lines)
	}
	breakStore(t, f.srv.dataDir, "projects")
	for _, c := range []struct {
		h    http.HandlerFunc
		body string
	}{
		{f.srv.handleKnowledgeProjection, `{"observed":true}`},
		{f.srv.handleKnowledgeQuery, `{"start":["application:orders"],"steps":[{"edges":["contains"],"direction":"out","depth":1}],"observed":true}`},
	} {
		f.srv.knowledgeAuthzOverride = &krRule{}
		if rec := krServe(f.srv, c.h, kaAdmin, http.MethodPost, "/", c.body); rec.Code != http.StatusServiceUnavailable || rec.Body.Len() != 0 {
			t.Fatalf("a failed read of the numbers: %d %q", rec.Code, rec.Body.String())
		}
	}
}

// TestTakenCountsTheEdgesElement: an edge read from one element counts that element's
// activations alone; an edge without one sums every element behind it, as the
// starmap's line does.
func TestTakenCountsTheEdgesElement(t *testing.T) {
	srv := resolveFixture(t)
	type result struct {
		taken int64
		ok    bool
		err   error
	}
	var got []result
	var setupErr error
	srv.do(func() {
		r, err := srv.observedReader()
		if err != nil {
			setupErr = err
			return
		}
		cp := srv.deployments[102].cp
		visits := map[int32]int64{}
		for i, ca := range cp.CallActivities() {
			visits[ca.ElementIndex] = int64(10 * (i + 1)) // c1 10, c2 20, c3 30, c4 40
		}
		for _, w := range workerRefs(cp) {
			visits[w.ElementIndex] = 7
		}
		r.visits[102] = visits
		at := func(v query.Via, el string) query.Via { v.Element = el; return v }
		for _, v := range []query.Via{
			at(via("calls", "process:orders/Process_Approve", "process:billing/Process_Invoice"), "c1"),
			at(via("calls", "process:orders/Process_Approve", "process:billing/Process_Invoice"), "c4"),
			via("calls", "process:orders/Process_Approve", "process:billing/Process_Invoice"),
			at(via("calls", "process:orders/Process_Approve", "process:billing/Process_Invoice"), "c2"), // c2 calls elsewhere
			at(via("uses", "process:orders/Process_Approve", "worker:office365"), "m"),
		} {
			taken, _, ok, err := r.taken(v)
			got = append(got, result{taken, ok, err})
		}
	})
	if setupErr != nil {
		t.Fatal(setupErr)
	}
	if want := []result{{10, true, nil}, {40, true, nil}, {50, true, nil}, {0, true, nil}, {7, true, nil}}; !slices.Equal(got, want) {
		t.Fatalf("taken = %v, want %v", got, want)
	}
}
