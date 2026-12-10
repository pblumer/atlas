package api_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api"
	"github.com/pblumer/atlas/mcp"
)

// The knowledge index follows its owners: what is deployed, configured or modelled
// after the first build reaches the graph on its own, after the debounce, without a
// statement or a restart to rebuild it. And what is removed leaves it.
func TestTheKnowledgeIndexFollowsItsOwners(t *testing.T) {
	ts := newMCPServerWith(t, []mcp.ServerOption{mcp.WithKnowledge()}, api.WithKnowledge())
	admin := signedInClient(t, ts.URL)
	e := &e2e{t: t, ts: ts}
	e.waitReady(admin)
	var app struct{ ID, Key string }
	e.decode(e.must(admin, http.StatusOK, "POST", "/api/v1/projects", `{"name":"Follows"}`), &app)
	if code, body := cReqTyped(t, admin, ts, "POST", "/api/v1/deployments?projectId="+app.ID, "application/xml", childBPMN); code != http.StatusOK {
		t.Fatalf("deploy: %d %s", code, body)
	}
	e.must(admin, http.StatusCreated, "POST", "/api/v1/capabilities", `{"key":"follow-me","name":"Follow me"}`)
	e.must(admin, http.StatusOK, "POST", "/api/v1/connectors", connectorPayload("follower"))

	drawn := func() string {
		return string(e.must(admin, http.StatusOK, "POST", "/api/v1/knowledge/projection", `{"layers":["derived","modeled"]}`))
	}
	want := []string{`"application:` + app.Key + `"`, `"process:` + app.Key + `/child"`, `"capability:follow-me"`, `"worker:follower"`}
	deadline := time.Now().Add(15 * time.Second)
	for {
		body := drawn()
		missing := ""
		for _, w := range want {
			if !strings.Contains(body, w) {
				missing = w
			}
		}
		if missing == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never reached the graph: %s", missing, body)
		}
		time.Sleep(100 * time.Millisecond)
	}

	e.must(admin, http.StatusOK, "DELETE", "/api/v1/capabilities/follow-me", "")
	for strings.Contains(drawn(), `"capability:follow-me"`) {
		if time.Now().After(deadline.Add(10 * time.Second)) {
			t.Fatal("a deleted capability stays in the graph")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
