package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api"
	"github.com/pblumer/atlas/mcp"
)

// The observed numbers of a knowledge answer are the starmap's (ADR-0591 §2): for the
// same process, worker and decision, the same live and completed counts, incidents,
// state and severity, and for the same edge the same taken count and window. This is
// checked on one real server with instances that ran, parked and failed.
func TestKnowledgeObservedNumbersAreTheStarmaps(t *testing.T) {
	ts := newMCPServerWith(t, []mcp.ServerOption{mcp.WithKnowledge()},
		api.WithKnowledge(), api.WithJobRetryBackoff(nil))
	admin := signedInClient(t, ts.URL)
	e := &e2e{t: t, ts: ts}
	e.waitReady(admin)
	var app struct{ ID, Key string }
	e.decode(e.must(admin, http.StatusOK, "POST", "/api/v1/projects", `{"name":"Observed"}`), &app)
	for _, bpmn := range []string{childBPMN, callerBPMN, workerMeshBPMN} {
		if code, body := cReqTyped(t, admin, ts, "POST", "/api/v1/deployments?projectId="+app.ID, "application/xml", bpmn); code != http.StatusOK {
			t.Fatalf("deploy: %d %s", code, body)
		}
	}
	// The index is rebuilt when a statement is written, so one is, to draw what was
	// just deployed.
	e.must(admin, http.StatusCreated, "POST", "/api/v1/knowledge/assertions",
		`{"mint":"policy","predicate":"label","literal":{"type":"string","content":"Watched"},"container":"application:`+app.Key+`"}`)
	// The caller runs the child and then waits on the call nobody deployed; the
	// notifier parks on a worker nobody configured, behind an incident.
	for _, pid := range []string{"caller", "caller", "notifier"} {
		e.must(admin, http.StatusOK, "POST", "/api/v1/instances", `{"processId":"`+pid+`"}`)
	}

	type numbers struct {
		Live, Completed, Incidents int
		State, Severity            string
	}
	proc := func(pid string) string { return "process:" + app.Key + "/" + pid }
	starmap := func() (map[string]numbers, map[string]int64) {
		var g struct {
			Nodes []struct {
				ID, Kind, ProcessID, State, Severity string
				Incidents                            int
				Runtime                              *struct{ Running, Finished int }
			}
			Edges []struct {
				From, To, Kind string
				Taken          *int64
				TakenSince     int64
			}
		}
		e.decode(e.must(admin, http.StatusOK, "GET", "/api/v1/panorama/mesh", ""), &g)
		nodes, byMeshID := map[string]numbers{}, map[string]string{}
		for _, n := range g.Nodes {
			if n.Kind != "process" || n.Runtime == nil {
				continue
			}
			byMeshID[n.ID] = proc(n.ProcessID)
			nodes[proc(n.ProcessID)] = numbers{n.Runtime.Running, n.Runtime.Finished, n.Incidents, n.State, n.Severity}
		}
		edges := map[string]int64{}
		for _, ed := range g.Edges {
			to := byMeshID[ed.To]
			if after, ok := strings.CutPrefix(ed.To, "unresolved:worker:"); ok {
				to = "worker:" + after
			}
			if after, ok := strings.CutPrefix(ed.To, "unresolved:process:"); ok {
				to = proc(after)
			}
			if ed.Taken != nil && to != "" {
				edges[fmt.Sprintf("%s %s %s @%d", byMeshID[ed.From], ed.Kind, to, ed.TakenSince)] = *ed.Taken
			}
		}
		return nodes, edges
	}
	knowledge := func() (map[string]numbers, map[string]int64, string) {
		body := e.must(admin, http.StatusOK, "POST", "/api/v1/knowledge/projection", `{"applications":["`+app.Key+`"],"observed":true}`)
		var a struct {
			Observed struct {
				Nodes map[string]struct {
					Live, Completed *int
					Incidents       int
					State, Severity string
				}
				Edges []struct {
					Edge, From, To    string
					Taken, TakenSince int64
				}
			}
		}
		e.decode(body, &a)
		nodes, edges := map[string]numbers{}, map[string]int64{}
		for id, n := range a.Observed.Nodes {
			if strings.HasPrefix(id, "process:") && n.Live != nil {
				nodes[id] = numbers{*n.Live, *n.Completed, n.Incidents, n.State, n.Severity}
			}
		}
		for _, ed := range a.Observed.Edges {
			edges[fmt.Sprintf("%s %s %s @%d", ed.From, ed.Edge, ed.To, ed.TakenSince)] = ed.Taken
		}
		return nodes, edges, string(body)
	}

	// The instances run on their own, so the two pictures are compared when the
	// starmap stood still around the knowledge answer.
	deadline := time.Now().Add(20 * time.Second)
	for {
		sn, se := starmap()
		kn, ke, body := knowledge()
		sn2, se2 := starmap()
		settled := reflect.DeepEqual(sn, sn2) && reflect.DeepEqual(se, se2) &&
			sn[proc("notifier")].Incidents == 1 && sn[proc("child")].Completed == 2 && len(kn) == 3
		if settled && reflect.DeepEqual(sn, kn) && reflect.DeepEqual(se, ke) {
			if !hasTaken(se, proc("caller")+" calls "+proc("child"), 2) || !hasTaken(se, proc("caller")+" calls "+proc("missing"), 2) {
				t.Fatalf("the picture did not run as planned: nodes %v, edges %v", sn, se)
			}
			if !hasTaken(ke, proc("notifier")+" uses worker:ops-mail", 1) {
				t.Fatalf("the parked worker edge: %v", ke)
			}
			// Someone who may not see the application gets no number of it.
			e.created(admin, "POST", "/api/v1/users", `{"username":"eve","password":"password1","roles":["modeler"]}`)
			if b := e.must(e.signIn("eve"), http.StatusOK, "POST", "/api/v1/knowledge/projection", `{"observed":true}`); strings.Contains(string(b), app.Key+"/") {
				t.Fatalf("eve, outside the application, sees its numbers: %s", b)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("knowledge observed numbers never matched the starmap:\nstarmap   %v %v\nknowledge %v %v\n%s", sn, se, kn, ke, body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func hasTaken(edges map[string]int64, prefix string, want int64) bool {
	for k, v := range edges {
		if strings.HasPrefix(k, prefix+" @") && v == want {
			return true
		}
	}
	return false
}

// Without "observed" an answer carries no observed block, and is byte for byte what
// it was before the numbers existed.
func TestKnowledgeAnswersCarryNoObservedNumbersUnlessAsked(t *testing.T) {
	ts := newMCPServerWith(t, []mcp.ServerOption{mcp.WithKnowledge()}, api.WithKnowledge())
	admin := signedInClient(t, ts.URL)
	e := &e2e{t: t, ts: ts}
	e.waitReady(admin)
	for _, c := range []struct{ path, body string }{
		{"/api/v1/knowledge/projection", `{}`},
		{"/api/v1/knowledge/query", `{"start":["application:system"],"steps":[{"edges":["contains"],"direction":"out","depth":1}]}`},
	} {
		code, body := cReq(t, admin, ts, "POST", c.path, c.body)
		if code != http.StatusOK && code != http.StatusNotFound {
			t.Fatalf("%s: %d %s", c.path, code, body)
		}
		var raw map[string]json.RawMessage
		_ = json.Unmarshal(body, &raw)
		if _, ok := raw["observed"]; ok {
			t.Fatalf("%s carries observed numbers nobody asked for: %s", c.path, body)
		}
	}
}
