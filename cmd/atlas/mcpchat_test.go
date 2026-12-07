package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/pblumer/atlas/mcp"
)

// `atlas mcp-chat` end to end: a Keycloak stand-in issues the token, a gateway stand-in
// plays the model, and the real MCP server of this repository — in front of an API
// stand-in — serves the tools (ADR-draft-mcp-chat-host).

type chatHarness struct {
	env      map[string]string
	mu       sync.Mutex
	answers  []string
	auths    []string
	apiPaths []string
	apiAuths []string
}

func newChatHarness(t *testing.T, answers ...string) *chatHarness {
	t.Helper()
	h := &chatHarness{answers: answers}
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"access_token":"tok-1","expires_in":300,"token_type":"Bearer"}`)
	}))
	t.Cleanup(tokens.Close)
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.auths = append(h.auths, r.Header.Get("Authorization"))
		if len(h.answers) == 0 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		a := h.answers[0]
		h.answers = h.answers[1:]
		_, _ = io.WriteString(w, a)
	}))
	t.Cleanup(gateway.Close)
	apiStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.apiPaths = append(h.apiPaths, r.Method+" "+r.URL.Path)
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"product":"atlas","version":"test"}`)
	}))
	t.Cleanup(apiStub.Close)
	// The MCP server forwards each request's own caller to the API; the stub records
	// what arrived there, which is what proves the token travelled.
	mcpSrv := mcp.NewServer(mcp.NewClient(apiStub.URL))
	atlasSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.apiAuths = append(h.apiAuths, r.Header.Get("Authorization"))
		h.mu.Unlock()
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		mcpSrv.ServeHTTP(w, r)
	}))
	t.Cleanup(atlasSrv.Close)
	h.env = map[string]string{
		"ATLAS_SERVER":                   atlasSrv.URL,
		"ATLAS_TOKEN":                    "atlas-token",
		"ATLAS_AGENT_KOBY_PROTOCOL":      "chat-completions",
		"ATLAS_AGENT_KOBY_ENDPOINT":      gateway.URL,
		"ATLAS_AGENT_KOBY_MODEL":         "deepseek-v4",
		"ATLAS_AGENT_KOBY_TOKEN_URL":     tokens.URL,
		"ATLAS_AGENT_KOBY_CLIENT_ID":     "atlas",
		"ATLAS_AGENT_KOBY_CLIENT_SECRET": "s3cr3t",
	}
	return h
}

func (h *chatHarness) getenv(k string) string { return h.env[k] }

func chatToolCall(name string) string {
	return `{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","content":null,` +
		`"tool_calls":[{"id":"c1","type":"function","function":{"name":"` + name + `","arguments":"{}"}}]}}]}`
}

func chatText(text string) string {
	b, _ := json.Marshal(text)
	return `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":` + string(b) + `}}]}`
}

// The payoff: one question, one tool call through Atlas's MCP endpoint, one answer —
// with the exchanged token at the gateway and the Atlas token at the server.
func TestMCPChatAnswersAQuestionThroughAtlasTools(t *testing.T) {
	h := newChatHarness(t, chatToolCall("atlas_info"), chatText("Atlas, Version test."))
	var out, errOut strings.Builder

	err := runMCPChatOn(context.Background(), []string{"--agent", "koby", "--prompt", "Welche Version?"},
		h.getenv, strings.NewReader(""), &out, &errOut)
	if err != nil {
		t.Fatalf("runMCPChatOn: %v (stderr: %s)", err, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "Atlas, Version test." {
		t.Errorf("stdout = %q, want the model's answer", out.String())
	}
	if !strings.Contains(strings.Join(h.apiPaths, ","), "GET /api/v1/info") {
		t.Errorf("API calls = %v, want the tool to have reached the API", h.apiPaths)
	}
	for _, a := range h.auths {
		if a != "Bearer tok-1" {
			t.Errorf("gateway Authorization = %q, want the exchanged token", a)
		}
	}
	for _, a := range h.apiAuths {
		if a != "Bearer atlas-token" {
			t.Errorf("atlas Authorization = %q, want the Atlas token", a)
		}
	}
	if !strings.Contains(errOut.String(), "> atlas_info") {
		t.Errorf("stderr = %q, want the tool call traced", errOut.String())
	}
}

// An interactive session: a write the person allowed is put to them, refused on "n",
// and the session ends on an empty line.
func TestMCPChatConfirmsAWriteInteractively(t *testing.T) {
	h := newChatHarness(t, chatToolCall("atlas_delete_process"), chatText("Nicht gelöscht."))
	var out, errOut strings.Builder
	in := strings.NewReader("Lösche onboarding\nn\n\n")

	err := runMCPChatOn(context.Background(), []string{"--agent", "koby", "--tools", "atlas_delete_process,atlas_info"},
		h.getenv, in, &out, &errOut)
	if err != nil {
		t.Fatalf("runMCPChatOn: %v", err)
	}
	if !strings.Contains(errOut.String(), "? run atlas_delete_process") {
		t.Errorf("stderr = %q, want the write put to the person", errOut.String())
	}
	if strings.Contains(strings.Join(h.apiPaths, ","), "DELETE") {
		t.Errorf("API calls = %v, want no delete: the person refused", h.apiPaths)
	}
	if strings.TrimSpace(out.String()) != "Nicht gelöscht." {
		t.Errorf("stdout = %q", out.String())
	}
}

// The configuration errors a person can make are reported before anything is asked.
func TestMCPChatRefusesAnIncompleteConfiguration(t *testing.T) {
	h := newChatHarness(t)
	for name, tc := range map[string]struct {
		args []string
		mut  func(map[string]string)
		want string
	}{
		"no agent":  {nil, nil, "--agent"},
		"no model":  {[]string{"--agent", "koby"}, func(e map[string]string) { delete(e, "ATLAS_AGENT_KOBY_MODEL") }, "MODEL"},
		"bad ca":    {[]string{"--agent", "koby", "--tls-ca", "/nonexistent/ca.pem"}, nil, "ca.pem"},
		"tool typo": {[]string{"--agent", "koby", "--tools", "atlas_lsit_*"}, nil, "matches no tool"},
		"bad flag":  {[]string{"--nope"}, nil, "nope"},
	} {
		env := map[string]string{}
		for k, v := range h.env {
			env[k] = v
		}
		if tc.mut != nil {
			tc.mut(env)
		}
		var out, errOut strings.Builder
		err := runMCPChatOn(context.Background(), tc.args, func(k string) string { return env[k] },
			strings.NewReader(""), &out, &errOut)
		if err == nil || !strings.Contains(err.Error()+errOut.String(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.want)
		}
	}
}
