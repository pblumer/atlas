package mcp_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api"
	"github.com/pblumer/atlas/mcp"
)

// The knowledge engine's half of the tool registry (AKE10 PR 12). Its routes are
// mounted only with --knowledge, so the default server the drift guard reads does
// not document them; this test reads a server with the engine on, and classifies
// what it adds.

// mcpKnowledgeToolRoutes maps each knowledge tool to the route it proxies.
var mcpKnowledgeToolRoutes = map[string]string{
	"atlas_knowledge_query":      "POST /api/v1/knowledge/query",
	"atlas_knowledge_search":     "GET /api/v1/knowledge/search",
	"atlas_knowledge_projection": "POST /api/v1/knowledge/projection",
	"atlas_knowledge_cypher":     "POST /api/v1/knowledge/cypher",
	"atlas_knowledge_schema":     "GET /api/v1/knowledge/schema",
	"atlas_knowledge_read":       "GET /api/v1/knowledge/assertions/{id}",
	"atlas_knowledge_ontology":   "GET /api/v1/knowledge/ontology",
	"atlas_knowledge_propose":    "POST /api/v1/knowledge/proposals",
}

// mcpKnowledgeOmittedRoutes are the engine's routes no tool offers: agents only
// propose (ADR-0587 §4).
var mcpKnowledgeOmittedRoutes = map[string]string{
	"POST /api/v1/knowledge/assertions":          "a person asserts; an agent proposes, and a person verifies",
	"POST /api/v1/knowledge/imports":             "an administrator imports a file of statements; an agent proposes one at a time",
	"POST /api/v1/knowledge/ontology/extensions": "an administrator extends the ontology, and a second verifies it; an agent does neither",
}

func TestKnowledgeToolSurfaceMatchesTheEngineRoutes(t *testing.T) {
	t.Setenv("ATLAS_ADMIN_USERNAME", "root")
	t.Setenv("ATLAS_ADMIN_PASSWORD", "rootpassword")
	base := httpOperations(t, newAtlas(t).URL)
	withEngine := signedInOperations(t, newAtlasWith(t, api.WithAuth(), api.WithKnowledge()).URL)

	added := map[string]bool{}
	for route := range withEngine {
		if !base[route] {
			added[route] = true
		}
	}
	if len(added) == 0 {
		t.Fatal("the engine documents no route of its own; the server this test reads has gone stale")
	}
	covered := map[string]bool{}
	for tool, route := range mcpKnowledgeToolRoutes {
		if !added[route] {
			t.Errorf("%s maps to %q, which is not a route of the engine", tool, route)
		}
		covered[route] = true
	}
	for route := range mcpKnowledgeOmittedRoutes {
		if !added[route] || covered[route] {
			t.Errorf("omitted %q: a route of the engine %v, covered %v", route, added[route], covered[route])
		}
	}
	var unclassified []string
	for route := range added {
		if _, omitted := mcpKnowledgeOmittedRoutes[route]; !covered[route] && !omitted {
			unclassified = append(unclassified, route)
		}
	}
	sort.Strings(unclassified)
	if len(unclassified) > 0 {
		t.Fatalf("routes of the engine neither a tool nor omitted:\n\t%s", strings.Join(unclassified, "\n\t"))
	}

	// The adapter built for the engine lists exactly these on top of the rest, and
	// one built without it none of them.
	list := func(opts ...mcp.ServerOption) map[string]bool {
		resps := serveWith(t, mcp.NewServer(mcp.NewClient("http://127.0.0.1:1"), opts...), `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
		names := map[string]bool{}
		for _, n := range listedToolNames(t, resps[0]) {
			names[n] = true
		}
		return names
	}
	without, with := list(), list(mcp.WithKnowledge())
	for name := range with {
		_, isKnowledge := mcpKnowledgeToolRoutes[name]
		switch {
		case isKnowledge && without[name]:
			t.Errorf("%s is offered without the engine", name)
		case !isKnowledge && !without[name]:
			t.Errorf("%s is offered only with the engine but is not classified as its tool", name)
		}
	}
	for name := range mcpKnowledgeToolRoutes {
		if !with[name] {
			t.Errorf("%s is not offered with the engine", name)
		}
	}
}

// Each tool calls its route with the arguments as the route takes them.
func TestKnowledgeToolsCallTheirRoutes(t *testing.T) {
	var got []string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(backend.Close)
	srv := mcp.NewServer(mcp.NewClient(backend.URL), mcp.WithKnowledge())
	call := func(tool string, args map[string]any) string {
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args}})
		resps := serveWith(t, srv, string(raw))
		text, _ := toolText(t, result(t, resps[0]))
		return text
	}
	call("atlas_knowledge_query", map[string]any{"start": []any{"process:a/b"}, "steps": []any{}})
	call("atlas_knowledge_projection", map[string]any{"layers": []any{"derived", "asserted"}, "applications": []any{"orders"}})
	call("atlas_knowledge_cypher", map[string]any{"query": "MATCH (n) RETURN n", "parameters": map[string]any{"a": 1}})
	call("atlas_knowledge_schema", map[string]any{})
	call("atlas_knowledge_search", map[string]any{"q": "ord ers", "kind": "process", "limit": 3})
	call("atlas_knowledge_search", map[string]any{"q": "x"})
	call("atlas_knowledge_read", map[string]any{"id": "a/b"})
	call("atlas_knowledge_ontology", map[string]any{})
	call("atlas_knowledge_propose", map[string]any{"mint": "policy", "predicate": "label"})
	want := []string{
		`POST /api/v1/knowledge/query {"start":["process:a/b"],"steps":[]}`,
		`POST /api/v1/knowledge/projection {"applications":["orders"],"layers":["derived","asserted"]}`,
		`POST /api/v1/knowledge/cypher {"parameters":{"a":1},"query":"MATCH (n) RETURN n"}`,
		`GET /api/v1/knowledge/schema `,
		`GET /api/v1/knowledge/search?kind=process&limit=3&q=ord+ers `,
		`GET /api/v1/knowledge/search?q=x `,
		`GET /api/v1/knowledge/assertions/a%2Fb `,
		`GET /api/v1/knowledge/ontology `,
		`POST /api/v1/knowledge/proposals {"mint":"policy","predicate":"label"}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// What a tool refuses before it calls.
	for _, c := range []struct {
		tool string
		args map[string]any
	}{
		{"atlas_knowledge_search", map[string]any{"q": "x", "limit": "many"}},
		{"atlas_knowledge_search", map[string]any{}},
		{"atlas_knowledge_read", map[string]any{}},
	} {
		raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": c.tool, "arguments": c.args}})
		res := result(t, serveWith(t, srv, string(raw))[0])
		if isErr, _ := res["isError"].(bool); !isErr {
			t.Errorf("%s %v: not refused", c.tool, c.args)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("a refused call reached the server: %v", got[len(want):])
	}
}

// The adapter asks what the server serves: the knowledge engine only where it
// says so, the catalogue unless it says not.
func TestTheAdapterAsksWhetherTheEngineRuns(t *testing.T) {
	for _, tc := range []struct {
		info string
		want mcp.Offered
	}{
		{`{"catalogue":true,"knowledge":true}`, mcp.Offered{Catalogue: true, Knowledge: true}},
		{`{"catalogue":false,"knowledge":false}`, mcp.Offered{}},
		{`{}`, mcp.Offered{Catalogue: true}},
	} {
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(tc.info))
		}))
		got, err := mcp.NewClient(backend.URL).Offers()
		backend.Close()
		if err != nil || got != tc.want {
			t.Errorf("%s: %+v %v, want %+v", tc.info, got, err, tc.want)
		}
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`[`)) }))
	defer bad.Close()
	if _, err := mcp.NewClient(bad.URL).Offers(); err == nil {
		t.Error("an unreadable answer was read")
	}
	if _, err := mcp.NewClient("http://127.0.0.1:1").Offers(); err == nil {
		t.Error("a server that is down answered")
	}
}

// signedInOperations is httpOperations for a server with authentication on: it
// signs in as the bootstrap administrator first.
func signedInOperations(t *testing.T, base string) map[string]bool {
	t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, err := c.Post(base+"/api/v1/auth/login", "application/json", strings.NewReader(`{"username":"root","password":"rootpassword"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	resp, err = c.Get(base + "/api/v1/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("openapi.json: %d %v", resp.StatusCode, err)
	}
	ops := map[string]bool{}
	for pattern, methods := range doc.Paths {
		for method := range methods {
			ops[strings.ToUpper(method)+" "+pattern] = true
		}
	}
	return ops
}
