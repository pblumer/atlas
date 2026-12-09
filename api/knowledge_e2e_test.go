package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api"
	"github.com/pblumer/atlas/mcp"
)

// The demonstration of AKE10's first slice (ake10-first-slice.md §4), steps 1 to
// 6, against one real server with the knowledge engine on: everything goes
// through HTTP, every person signs in, and the agent speaks MCP with a token its
// person approved. No store, handler or principal is reached around the server.
//
// The cast: root is the administrator, and the person the agent acts for; alice
// is a modeler and edits the orders application; carol verifies (she is in the
// group knowledge-verifiers) and views orders; dave views orders until he is
// removed from it.
func TestKnowledgeDemonstrationEndToEnd(t *testing.T) {
	ts := newMCPServerWith(t, []mcp.ServerOption{mcp.WithKnowledge()},
		api.WithKnowledge(), api.WithSystemProcesses(), api.WithJobRetryBackoff(nil))
	admin := signedInClient(t, ts.URL)
	e := &e2e{t: t, ts: ts}
	e.waitReady(admin)

	ids := map[string]string{}
	for _, u := range []struct{ name, roles string }{{"alice", `["modeler"]`}, {"carol", `["user"]`}, {"dave", `["user"]`}} {
		ids[u.name] = e.created(admin, "POST", "/api/v1/users", `{"username":"`+u.name+`","password":"password1","roles":`+u.roles+`}`)
	}
	verifiers := e.created(admin, "POST", "/api/v1/groups", `{"name":"knowledge-verifiers"}`)
	e.ok(admin, "PUT", "/api/v1/groups/"+verifiers+"/members/"+ids["carol"], "")
	var app struct{ ID, Key string }
	e.decode(e.must(admin, http.StatusOK, "POST", "/api/v1/projects", `{"name":"Orders"}`), &app)
	for name, role := range map[string]string{"alice": "editor", "carol": "viewer", "dave": "viewer"} {
		e.ok(admin, "PUT", "/api/v1/projects/"+app.ID+"/members/"+ids[name], `{"role":"`+role+`"}`)
	}
	if code, body := cReqTyped(t, admin, ts, "POST", "/api/v1/deployments?projectId="+app.ID, "application/xml", e2eProcess); code != http.StatusOK {
		t.Fatalf("deploy Approve into orders: %d %s", code, body)
	}
	container := "application:" + app.Key
	process := "process:" + app.Key + "/Approve"
	alice, carol, dave := e.signIn("alice"), e.signIn("carol"), e.signIn("dave")

	// Step 1: import a policy and its provenance. The file is its source, its text
	// goes to the document store, and the same file again writes nothing.
	file := `{"item":"label","subject":"new:retention","predicate":"label","literal":{"type":"string","content":"Retention of orders"}}
{"item":"governs","subject":"new:retention","predicate":"governs","object":"` + process + `"}
{"item":"text","subject":"new:retention","predicate":"document","text":"Keep order records for seven years."}
`
	var imported struct {
		Source              string
		Written, Duplicates int
		Refused             []json.RawMessage
	}
	e.decode(e.mustTyped(admin, http.StatusCreated, "POST", "/api/v1/knowledge/imports?container="+container+"&name=retention.jsonl", "application/x-ndjson", file), &imported)
	if imported.Written != 3 || len(imported.Refused) != 0 || !strings.HasPrefix(imported.Source, "source:file/") {
		t.Fatalf("import: %+v", imported)
	}
	e.decode(e.mustTyped(admin, http.StatusOK, "POST", "/api/v1/knowledge/imports?container="+container, "application/x-ndjson", file), &imported)
	if imported.Written != 0 || imported.Duplicates != 3 {
		t.Fatalf("duplicate ingestion wrote again: %+v", imported)
	}

	// Step 2: associate. alice asserts a policy of her own governing the deployed
	// process; an undeclared pair and forged provenance are refused.
	var four e2eWritten
	e.decode(e.must(alice, http.StatusCreated, "POST", "/api/v1/knowledge/assertions",
		`{"mint":"policy","predicate":"label","literal":{"type":"string","content":"Four eyes"},"container":"`+container+`"}`), &four)
	e.must(alice, http.StatusCreated, "POST", "/api/v1/knowledge/assertions", `{"subject":"`+four.Subject+`","predicate":"governs","object":"`+process+`"}`)
	e.must(alice, http.StatusUnprocessableEntity, "POST", "/api/v1/knowledge/assertions", `{"subject":"`+process+`","predicate":"governs","object":"`+four.Subject+`"}`)
	if b := e.must(alice, http.StatusUnprocessableEntity, "POST", "/api/v1/knowledge/assertions",
		`{"subject":"`+four.Subject+`","predicate":"governs","object":"`+process+`","provenance":"verified"}`); !strings.Contains(string(b), "forged_provenance") {
		t.Fatalf("forged provenance: %s", b)
	}

	// Step 3: traverse, from the process to what governs it, as dave sees it.
	governing := e.walk(dave, process, "in", "")
	if len(governing) != 2 || !slices.Contains(governing, four.Subject) {
		t.Fatalf("policies governing the process: %v", governing)
	}
	retention := governing[0]
	if retention == four.Subject {
		retention = governing[1]
	}

	// Step 4: the agent proposes, as root's agent over MCP: hypothesized, and
	// unverified. A second proposal will be rejected.
	access := mcpScopedToken(t, ts.URL)
	propose := func(label string) e2eWritten {
		text, isErr := knowledgeCall(t, ts.URL, access, "atlas_knowledge_propose", map[string]any{
			"mint": "policy", "predicate": "governs", "object": process, "container": container,
		})
		var w e2eWritten
		if err := json.Unmarshal([]byte(text), &w); isErr || err != nil || w.Provenance != "hypothesized" || w.Verification != "unverified" || w.VerificationInstance == 0 {
			t.Fatalf("%s proposal: %s (isErr=%v)", label, text, isErr)
		}
		return w
	}
	good, bad, doubt := propose("good"), propose("bad"), propose("doubtful")
	if slices.Contains(e.walk(dave, process, "in", "verifiedOnly"), good.Subject) {
		t.Fatal("an unverified proposal is a verified fact")
	}

	// Step 5: carol decides through the task. dave, outside the group, has no
	// task to complete.
	goodTask, badTask, doubtTask := e.task(carol, good.VerificationInstance), e.task(carol, bad.VerificationInstance), e.task(carol, doubt.VerificationInstance)
	if code, _ := cReq(t, dave, ts, "POST", fmt.Sprintf("/api/v1/tasks/%d/complete", goodTask), e2eDecision("verified")); code == http.StatusOK || code == http.StatusNoContent {
		t.Fatalf("dave, outside the group, completed the task: %d", code)
	}
	e.complete(carol, goodTask, "verified")
	e.complete(carol, badTask, "rejected")
	e.complete(carol, doubtTask, "disputed")

	// Step 6: observe the fact: verified, by carol, in the instance that decided
	// it, with its source and chain; a verifiedOnly walk now includes it, and the
	// rejected proposal stays in history and never becomes a fact.
	v := e.awaitVerdict(alice, good.ID, "verified")
	if len(v.Verifications) != 1 || !strings.Contains(v.Verifications[0].By, ids["carol"]) ||
		v.Verifications[0].ProcessInstance != fmt.Sprint(good.VerificationInstance) || v.Provenance != "hypothesized" || v.ActingFor == "" {
		t.Fatalf("the verified statement: %+v", v)
	}
	e.awaitVerdict(alice, bad.ID, "rejected")

	// Conflicting claims. A disputed claim stays and is walked, marked disputed, and
	// never as a fact. A second value for a single-valued predicate is refused unless
	// it replaces the first, which then stays in the chain.
	e.awaitVerdict(alice, doubt.ID, "disputed")
	if marks := e.marks(dave, process); marks[doubt.Subject] != "disputed" || marks[good.Subject] != "verified" {
		t.Fatalf("the walk's marks: %v", marks)
	}
	if slices.Contains(e.walk(dave, process, "in", "verifiedOnly"), doubt.Subject) {
		t.Fatal("a disputed claim is a verified fact")
	}
	if b := e.must(alice, http.StatusUnprocessableEntity, "POST", "/api/v1/knowledge/assertions",
		`{"subject":"`+four.Subject+`","predicate":"label","literal":{"type":"string","content":"Two eyes"}}`); !strings.Contains(string(b), "cardinality") {
		t.Fatalf("a second label: %s", b)
	}
	var two e2eWritten
	e.decode(e.must(alice, http.StatusCreated, "POST", "/api/v1/knowledge/assertions",
		`{"subject":"`+four.Subject+`","predicate":"label","literal":{"type":"string","content":"Two eyes"},"supersedes":"`+four.ID+`"}`), &two)
	var label e2eStatement
	e.decode(e.must(alice, http.StatusOK, "GET", "/api/v1/knowledge/assertions/"+four.ID, ""), &label)
	if label.SupersededBy != two.ID {
		t.Fatalf("the replaced label: %+v", label)
	}
	facts := e.walk(dave, process, "in", "verifiedOnly")
	if !slices.Contains(facts, good.Subject) || slices.Contains(facts, bad.Subject) {
		t.Fatalf("verifiedOnly from the process: %v (good %s, bad %s)", facts, good.Subject, bad.Subject)
	}
	var src e2eStatement
	e.decode(e.must(dave, http.StatusOK, "GET", "/api/v1/knowledge/assertions/"+e.statementOf(dave, process, retention), ""), &src)
	if src.Source != imported.Source || src.Provenance != "imported" {
		t.Fatalf("the imported statement's source: %+v", src)
	}

	// Revoked permission: dave leaves orders, and his next walk stops there. The
	// process is hidden now, and a hidden start reads as an unknown one.
	e.ok(admin, "DELETE", "/api/v1/projects/"+app.ID+"/members/"+ids["dave"], "")
	e.must(dave, http.StatusNotFound, "POST", "/api/v1/knowledge/query", e2eQuery(process, "in", ""))
	e.must(dave, http.StatusNotFound, "POST", "/api/v1/knowledge/query", e2eQuery("process:nowhere/Nothing", "in", ""))
	// alice, still in orders, walks on: to the imported policy, her own, the
	// verified and the disputed proposal. The rejected one is not an edge in any
	// mode.
	if got := e.walk(alice, process, "in", ""); len(got) != 4 || !slices.Contains(got, good.Subject) || slices.Contains(got, bad.Subject) {
		t.Fatalf("alice, still in orders, walks to %v", got)
	}
}

// e2eProcess is the deployed process the policies govern.
const e2eProcess = `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL" targetNamespace="e2e">
  <process id="Approve" name="Approve an order" isExecutable="true">
    <startEvent id="s"/><endEvent id="e"/><sequenceFlow id="f" sourceRef="s" targetRef="e"/>
  </process>
</definitions>`

func e2eDecision(verdict string) string {
	return `{"variables":{"entscheidung":"` + verdict + `","begruendung":"read it"}}`
}

func e2eQuery(start, dir, verification string) string {
	q := `{"start":["` + start + `"],"steps":[{"edges":["governs"],"direction":"` + dir + `","depth":1}]`
	if verification != "" {
		q += `,"verification":"` + verification + `"`
	}
	return q + "}"
}

type e2eWritten struct {
	ID, Subject, Provenance, Verification string
	VerificationInstance                  uint64
}

type e2eStatement struct {
	ID, Subject, Object, Provenance, Verification, Source, ActingFor, SupersededBy string
	Verifications                                                                  []struct{ Verdict, By, ProcessInstance string }
}

type e2e struct {
	t  *testing.T
	ts *httptest.Server
}

func (e *e2e) signIn(user string) *http.Client {
	e.t.Helper()
	c := newClient(e.t)
	if code := login(e.t, c, e.ts, user, "password1"); code != http.StatusOK {
		e.t.Fatalf("%s signs in: %d", user, code)
	}
	return c
}

func (e *e2e) must(c *http.Client, want int, method, path, body string) []byte {
	e.t.Helper()
	code, b := cReq(e.t, c, e.ts, method, path, body)
	if code != want {
		e.t.Fatalf("%s %s: %d %s, want %d", method, path, code, b, want)
	}
	return b
}

func (e *e2e) mustTyped(c *http.Client, want int, method, path, contentType, body string) []byte {
	e.t.Helper()
	code, b := cReqTyped(e.t, c, e.ts, method, path, contentType, body)
	if code != want {
		e.t.Fatalf("%s %s: %d %s, want %d", method, path, code, b, want)
	}
	return b
}

func (e *e2e) ok(c *http.Client, method, path, body string) {
	e.t.Helper()
	if code, b := cReq(e.t, c, e.ts, method, path, body); code != http.StatusOK && code != http.StatusNoContent {
		e.t.Fatalf("%s %s: %d %s", method, path, code, b)
	}
}

func (e *e2e) created(c *http.Client, method, path, body string) string {
	e.t.Helper()
	var got struct{ ID string }
	e.decode(e.must(c, http.StatusCreated, method, path, body), &got)
	return got.ID
}

func (e *e2e) decode(b []byte, v any) {
	e.t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		e.t.Fatalf("decode %s: %v", b, err)
	}
}

// waitReady waits for the index's first build.
func (e *e2e) waitReady(c *http.Client) {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		code, b := cReq(e.t, c, e.ts, "GET", "/api/v1/knowledge/ontology", "")
		if code == http.StatusOK {
			return
		}
		if code != http.StatusServiceUnavailable || time.Now().After(deadline) {
			e.t.Fatalf("the knowledge engine never got ready: %d %s", code, b)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// marks answers, for each policy governing process, how the walk marks the
// statement it came by.
func (e *e2e) marks(c *http.Client, process string) map[string]string {
	e.t.Helper()
	var a struct {
		Nodes []struct {
			ID  string
			Via struct{ Verification string }
		}
	}
	e.decode(e.must(c, http.StatusOK, "POST", "/api/v1/knowledge/query", e2eQuery(process, "in", "")), &a)
	m := map[string]string{}
	for _, n := range a.Nodes {
		m[n.ID] = n.Via.Verification
	}
	return m
}

// walk answers the nodes one governs-step from start reaches, as c sees them; a
// walk the index has not caught up with yet is asked again.
func (e *e2e) walk(c *http.Client, start, dir, verification string) []string {
	e.t.Helper()
	var a struct{ Nodes []struct{ ID string } }
	e.decode(e.must(c, http.StatusOK, "POST", "/api/v1/knowledge/query", e2eQuery(start, dir, verification)), &a)
	var ids []string
	for _, n := range a.Nodes {
		ids = append(ids, n.ID)
	}
	slices.Sort(ids)
	return ids
}

// statementOf answers the id of the statement that policy governs process: the
// walk names, for each node, the statement of the edge it came by.
func (e *e2e) statementOf(c *http.Client, process, policy string) string {
	e.t.Helper()
	var a struct {
		Nodes []struct {
			ID  string
			Via struct{ Assertion string }
		}
	}
	e.decode(e.must(c, http.StatusOK, "POST", "/api/v1/knowledge/query", e2eQuery(process, "in", "")), &a)
	for _, n := range a.Nodes {
		if n.ID == policy && n.Via.Assertion != "" {
			return n.Via.Assertion
		}
	}
	e.t.Fatalf("no statement of %s in the walk", policy)
	return ""
}

// task waits for the verification task of instance inst that c holds.
func (e *e2e) task(c *http.Client, inst uint64) uint64 {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		code, b := cReq(e.t, c, e.ts, "GET", fmt.Sprintf("/api/v1/tasks?processInstance=%d", inst), "")
		if code != http.StatusOK {
			e.t.Fatalf("tasks: %d %s", code, b)
		}
		var rows []struct{ Key uint64 }
		e.decode(listRows(e.t, b), &rows)
		if len(rows) == 1 {
			return rows[0].Key
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("no verification task of instance %d: %s", inst, b)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *e2e) complete(c *http.Client, task uint64, verdict string) {
	e.t.Helper()
	e.ok(c, "POST", fmt.Sprintf("/api/v1/tasks/%d/complete", task), e2eDecision(verdict))
}

// awaitVerdict waits for the verification job to record verdict on statement id.
func (e *e2e) awaitVerdict(c *http.Client, id, verdict string) e2eStatement {
	e.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		var v e2eStatement
		e.decode(e.must(c, http.StatusOK, "GET", "/api/v1/knowledge/assertions/"+id, ""), &v)
		if v.Verification == verdict {
			return v
		}
		if time.Now().After(deadline) {
			e.t.Fatalf("statement %s stays %s, want %s", id, v.Verification, verdict)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
