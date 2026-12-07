package mcphost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/pblumer/atlas/connector/mcptool"
)

// fakeTools is an MCP server stand-in: a fixed tool list and a record of the calls.
type fakeTools struct {
	tools   []mcptool.Tool
	results map[string]mcptool.Result
	calls   []string
	args    []map[string]any
	listErr error
}

func (f *fakeTools) ListTools(context.Context) ([]mcptool.Tool, error) { return f.tools, f.listErr }

func (f *fakeTools) CallTool(_ context.Context, name string, args map[string]any) (mcptool.Result, error) {
	f.calls = append(f.calls, name)
	f.args = append(f.args, args)
	if r, ok := f.results[name]; ok {
		return r, nil
	}
	return mcptool.Result{}, errors.New("no such tool")
}

func tool(name string) mcptool.Tool {
	return mcptool.Tool{Name: name, Description: "does " + name,
		InputSchema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)}
}

func atlasTools() *fakeTools {
	return &fakeTools{
		tools: []mcptool.Tool{tool("atlas_info"), tool("atlas_list_processes"), tool("atlas_get_task"),
			tool("atlas_delete_process"), tool("atlas_cancel_instance")},
		results: map[string]mcptool.Result{
			"atlas_list_processes": {Text: `[{"id":"onboarding"}]`},
			"atlas_info":           {Text: "Atlas 1.0"},
			"atlas_delete_process": {Text: "deleted"},
		},
	}
}

// scriptedModel answers a Chat-Completions call with the next answer of a script and
// records every request body.
type scriptedModel struct {
	mu       sync.Mutex
	answers  []string
	requests []map[string]any
	auths    []string
}

func (s *scriptedModel) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.requests = append(s.requests, body)
		s.auths = append(s.auths, r.Header.Get("Authorization"))
		if len(s.answers) == 0 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		a := s.answers[0]
		s.answers = s.answers[1:]
		_, _ = io.WriteString(w, a)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func callAnswer(id, name, args string) string {
	b, _ := json.Marshal(args)
	return `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,` +
		`"tool_calls":[{"id":"` + id + `","type":"function","function":{"name":"` + name + `","arguments":` + string(b) + `}}]}}]}`
}

func textAnswer(text string) string {
	b, _ := json.Marshal(text)
	return `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":` + string(b) + `}}]}`
}

func newHost(t *testing.T, srv *httptest.Server, tools Toolbox, mut func(*Config)) *Host {
	t.Helper()
	cfg := Config{Model: Model{Endpoint: srv.URL, Model: "deepseek", APIKey: "sk", Client: srv.Client()}, Tools: tools}
	if mut != nil {
		mut(&cfg)
	}
	h, err := New(context.Background(), cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return h
}

// The payoff: the model calls a tool, the host runs it on the MCP server, hands the
// result back under the call's id, and returns the model's answer in words.
func TestAQuestionRunsTheToolsTheModelCallsAndReturnsItsAnswer(t *testing.T) {
	model := &scriptedModel{answers: []string{
		callAnswer("c1", "atlas_list_processes", `{}`),
		textAnswer("Es ist ein Prozess deployt: onboarding."),
	}}
	tools := atlasTools()
	h := newHost(t, model.server(t), tools, nil)

	answer, err := h.Ask(context.Background(), "Welche Prozesse gibt es?")
	if err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if answer != "Es ist ein Prozess deployt: onboarding." {
		t.Errorf("answer = %q", answer)
	}
	if len(tools.calls) != 1 || tools.calls[0] != "atlas_list_processes" {
		t.Errorf("calls = %v, want the tool the model named", tools.calls)
	}
	second := model.requests[1]["messages"].([]any)
	last := second[len(second)-1].(map[string]any)
	if last["role"] != "tool" || last["tool_call_id"] != "c1" || !strings.Contains(last["content"].(string), "onboarding") {
		t.Errorf("last message of the second call = %v, want the tool result under the call's id", last)
	}
	if model.auths[0] != "Bearer sk" {
		t.Errorf("Authorization = %q, want the key as a bearer", model.auths[0])
	}
}

// By default only the read-only set is offered: a model is not handed the power to
// delete before anyone decided it should have it.
func TestOnlyReadOnlyToolsAreOfferedByDefault(t *testing.T) {
	model := &scriptedModel{answers: []string{textAnswer("ok")}}
	h := newHost(t, model.server(t), atlasTools(), nil)

	got := strings.Join(h.Offered(), ",")
	if got != "atlas_info,atlas_list_processes,atlas_get_task" {
		t.Errorf("offered = %s, want the read-only default only", got)
	}
	if _, err := h.Ask(context.Background(), "hi"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	sent := model.requests[0]["tools"].([]any)
	if len(sent) != 3 {
		t.Errorf("tools sent = %d, want the three offered", len(sent))
	}
}

// A write tool the person allowed is confirmed before it runs, and a refusal is told to
// the model instead of being executed.
func TestAWriteIsConfirmedAndARefusalIsToldToTheModel(t *testing.T) {
	model := &scriptedModel{answers: []string{
		callAnswer("c1", "atlas_delete_process", `{"id":"onboarding"}`),
		textAnswer("Abgebrochen."),
	}}
	tools := atlasTools()
	var asked []string
	h := newHost(t, model.server(t), tools, func(c *Config) {
		c.Allow = []string{"atlas_delete_*", "atlas_list_*"}
		c.Confirm = func(name string, args map[string]any) bool {
			asked = append(asked, name+":"+args["id"].(string))
			return false
		}
	})

	if _, err := h.Ask(context.Background(), "Lösche onboarding"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if len(asked) != 1 || asked[0] != "atlas_delete_process:onboarding" {
		t.Errorf("asked = %v, want the write put to the person with its arguments", asked)
	}
	if len(tools.calls) != 0 {
		t.Errorf("calls = %v, want none: the person refused", tools.calls)
	}
	msgs := model.requests[1]["messages"].([]any)
	if c := msgs[len(msgs)-1].(map[string]any)["content"].(string); !strings.Contains(c, "refused") {
		t.Errorf("tool message = %q, want the model told of the refusal", c)
	}
}

// A read is never put to the person, and a write runs without asking when confirmation
// was turned off.
func TestReadsAreNotConfirmedAndNoConfirmerRunsWrites(t *testing.T) {
	model := &scriptedModel{answers: []string{
		callAnswer("c1", "atlas_info", `{}`),
		callAnswer("c2", "atlas_delete_process", `{"id":"x"}`),
		textAnswer("erledigt"),
	}}
	tools := atlasTools()
	h := newHost(t, model.server(t), tools, func(c *Config) {
		c.Allow = []string{"atlas_info", "atlas_delete_process"}
	})
	if _, err := h.Ask(context.Background(), "go"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if strings.Join(tools.calls, ",") != "atlas_info,atlas_delete_process" {
		t.Errorf("calls = %v", tools.calls)
	}

	asked := 0
	model2 := &scriptedModel{answers: []string{callAnswer("c1", "atlas_info", `{}`), textAnswer("ok")}}
	h2 := newHost(t, model2.server(t), atlasTools(), func(c *Config) {
		c.Confirm = func(string, map[string]any) bool { asked++; return true }
	})
	if _, err := h2.Ask(context.Background(), "go"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if asked != 0 {
		t.Errorf("a read-only tool was confirmed %d time(s)", asked)
	}
}

// A server's readOnlyHint wins over the name: a tool named like a read that says it
// writes is confirmed.
func TestTheServersReadOnlyHintWinsOverTheName(t *testing.T) {
	no := false
	tools := atlasTools()
	tools.tools[1].Annotations.ReadOnlyHint = &no // atlas_list_processes claims to write
	model := &scriptedModel{answers: []string{callAnswer("c1", "atlas_list_processes", `{}`), textAnswer("ok")}}
	asked := 0
	h := newHost(t, model.server(t), tools, func(c *Config) {
		c.Confirm = func(string, map[string]any) bool { asked++; return true }
	})
	if _, err := h.Ask(context.Background(), "go"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if asked != 1 {
		t.Errorf("confirmations = %d, want the annotated write confirmed", asked)
	}
}

// A tool the model names but was not offered does not run, whatever it is.
func TestATooltheModelWasNotOfferedDoesNotRun(t *testing.T) {
	model := &scriptedModel{answers: []string{callAnswer("c1", "atlas_delete_process", `{}`), textAnswer("ok")}}
	tools := atlasTools()
	h := newHost(t, model.server(t), tools, nil)
	if _, err := h.Ask(context.Background(), "go"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if len(tools.calls) != 0 {
		t.Errorf("calls = %v, want none", tools.calls)
	}
}

// Tool failures, bad arguments and error results are told to the model, not returned:
// the model can often recover, and the question goes on.
func TestToolFailuresAreToldToTheModel(t *testing.T) {
	tools := atlasTools()
	tools.results["atlas_get_task"] = mcptool.Result{Text: "task 7 not found", IsError: true}
	model := &scriptedModel{answers: []string{
		callAnswer("c1", "atlas_get_task", `{"id":"7"}`),
		callAnswer("c2", "atlas_list_processes", `not json`),
		callAnswer("c3", "atlas_info", `{}`),
		textAnswer("fertig"),
	}}
	tools.results["atlas_info"] = mcptool.Result{Structured: json.RawMessage(`{"version":"1"}`)}
	var trace strings.Builder
	h := newHost(t, model.server(t), tools, func(c *Config) { c.Trace = &trace })
	if _, err := h.Ask(context.Background(), "go"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	contents := func(i int) string {
		msgs := model.requests[i]["messages"].([]any)
		return msgs[len(msgs)-1].(map[string]any)["content"].(string)
	}
	if c := contents(1); !strings.HasPrefix(c, "error: task 7 not found") {
		t.Errorf("error result told as %q", c)
	}
	if c := contents(2); !strings.Contains(c, "not a JSON object") {
		t.Errorf("bad arguments told as %q", c)
	}
	if c := contents(3); c != `{"version":"1"}` {
		t.Errorf("structured result told as %q, want the structured content", c)
	}
	if !strings.Contains(trace.String(), "x atlas_get_task") || !strings.Contains(trace.String(), "> atlas_info") {
		t.Errorf("trace = %q, want a line per call", trace.String())
	}
}

// A follow-up question sees the earlier conversation.
func TestAFollowUpKeepsTheConversation(t *testing.T) {
	model := &scriptedModel{answers: []string{textAnswer("eins"), textAnswer("zwei")}}
	h := newHost(t, model.server(t), atlasTools(), nil)
	for _, q := range []string{"erste", "zweite"} {
		if _, err := h.Ask(context.Background(), q); err != nil {
			t.Fatalf("Ask: %v", err)
		}
	}
	if n := len(model.requests[1]["messages"].([]any)); n != 4 {
		t.Errorf("messages on the follow-up = %d, want system, question, answer, question", n)
	}
}

// The ways a question ends without an answer, each saying why.
func TestAQuestionWithoutAnAnswerFails(t *testing.T) {
	for name, tc := range map[string]struct {
		answers []string
		rounds  int
		want    string
	}{
		"endless tools": {[]string{callAnswer("a", "atlas_info", `{}`), callAnswer("b", "atlas_info", `{}`)}, 2, "kept calling"},
		"empty answer":  {[]string{textAnswer("  ")}, 0, "neither"},
		"no choices":    {[]string{`{"choices":[]}`}, 0, "no choices"},
		"not json":      {[]string{`<html>`}, 0, "decode"},
		"refusal":       {nil, 0, "returned 500"},
	} {
		model := &scriptedModel{answers: tc.answers}
		h := newHost(t, model.server(t), atlasTools(), func(c *Config) { c.MaxRounds = tc.rounds })
		if _, err := h.Ask(context.Background(), "go"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.want)
		}
	}
}

// A host that cannot work says so when it is opened, not on the first question.
func TestNewRefusesWhatCannotWork(t *testing.T) {
	model := &scriptedModel{}
	srv := model.server(t)
	base := Config{Model: Model{Endpoint: srv.URL, Model: "m"}, Tools: atlasTools()}
	for name, tc := range map[string]struct {
		mut  func(*Config)
		want string
	}{
		"no model":        {func(c *Config) { c.Model.Model = "" }, "model id"},
		"no server":       {func(c *Config) { c.Tools = nil }, "no MCP server"},
		"typo in pattern": {func(c *Config) { c.Allow = []string{"atlas_lsit_*"} }, "matches no tool"},
		"bad pattern":     {func(c *Config) { c.Allow = []string{"["} }, "pattern"},
		"list fails":      {func(c *Config) { c.Tools = &fakeTools{listErr: errors.New("401")} }, "401"},
		"nothing offered": {func(c *Config) { c.Tools = &fakeTools{tools: []mcptool.Tool{tool("other")}} }, "none of the allowed"},
	} {
		cfg := base
		tc.mut(&cfg)
		if _, err := New(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.want)
		}
	}
}

// A tool without a schema is declared with an empty object schema, and one without a
// description with its title.
func TestAToolWithoutSchemaOrDescriptionIsStillDeclarable(t *testing.T) {
	tools := &fakeTools{tools: []mcptool.Tool{{Name: "atlas_info", Title: "Server info"}}}
	model := &scriptedModel{answers: []string{textAnswer("ok")}}
	h := newHost(t, model.server(t), tools, nil)
	if _, err := h.Ask(context.Background(), "go"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	fn := model.requests[0]["tools"].([]any)[0].(map[string]any)["function"].(map[string]any)
	if fn["description"] != "Server info" {
		t.Errorf("description = %v, want the title", fn["description"])
	}
	if p, _ := json.Marshal(fn["parameters"]); string(p) != `{"properties":{},"type":"object"}` {
		t.Errorf("parameters = %s, want an empty object schema", p)
	}
}
