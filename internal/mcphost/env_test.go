package mcphost

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func kobyVars() map[string]string {
	return map[string]string{
		"ATLAS_AGENT_KOBY_PROTOCOL":      "chat-completions",
		"ATLAS_AGENT_KOBY_ENDPOINT":      "https://models.koby.example/ai-model/deepseek/v1/chat/completions",
		"ATLAS_AGENT_KOBY_MODEL":         "deepseek-v4",
		"ATLAS_AGENT_KOBY_TOKEN_URL":     "https://auth.koby.example/token",
		"ATLAS_AGENT_KOBY_CLIENT_ID":     "atlas",
		"ATLAS_AGENT_KOBY_CLIENT_SECRET": "s3cr3t",
		"ATLAS_AGENT_KOBY_MAX_TOKENS":    "2048",
	}
}

// The host reads the agent Worker's own variables, so one configuration serves both.
func TestModelFromEnvReadsTheAgentWorkersVariables(t *testing.T) {
	m, err := ModelFromEnv(envOf(kobyVars()), "koby")
	if err != nil {
		t.Fatalf("ModelFromEnv: %v", err)
	}
	if m.Model != "deepseek-v4" || m.Tokens == nil || m.APIKey != "" || m.MaxTokens != 2048 {
		t.Errorf("model = %+v, want the endpoint's model, a token source and the cap", m)
	}

	vars := kobyVars()
	delete(vars, "ATLAS_AGENT_KOBY_TOKEN_URL")
	delete(vars, "ATLAS_AGENT_KOBY_CLIENT_ID")
	delete(vars, "ATLAS_AGENT_KOBY_CLIENT_SECRET")
	vars["ATLAS_AGENT_KOBY_API_KEY"] = "sk"
	m, err = ModelFromEnv(envOf(vars), "koby")
	if err != nil || m.APIKey != "sk" || m.Tokens != nil {
		t.Errorf("key model = %+v, err = %v", m, err)
	}
}

func TestModelFromEnvRefusesWhatCannotWork(t *testing.T) {
	for name, tc := range map[string]struct {
		name string
		set  map[string]string
		want string
	}{
		"messages":       {"koby", map[string]string{"ATLAS_AGENT_KOBY_PROTOCOL": "messages"}, "chat-completions"},
		"no model":       {"koby", map[string]string{"ATLAS_AGENT_KOBY_MODEL": ""}, "MODEL"},
		"bad cap":        {"koby", map[string]string{"ATLAS_AGENT_KOBY_MAX_TOKENS": "viel"}, "MAX_TOKENS"},
		"half client":    {"koby", map[string]string{"ATLAS_AGENT_KOBY_CLIENT_ID": ""}, "clientId"},
		"key and client": {"koby", map[string]string{"ATLAS_AGENT_KOBY_API_KEY": "sk"}, "name one"},
		"unusable name":  {"---", nil, "usable"},
	} {
		vars := kobyVars()
		for k, v := range tc.set {
			vars[k] = v
		}
		if _, err := ModelFromEnv(envOf(vars), tc.name); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.want)
		} else if strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%s: the error repeats the secret", name)
		}
	}
}

// End to end against a Keycloak stand-in: the host exchanges the client for a token and
// sends it as a bearer.
func TestTheHostSendsTheExchangedToken(t *testing.T) {
	tokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"access_token":"tok-1","expires_in":300}`)
	}))
	t.Cleanup(tokens.Close)
	model := &scriptedModel{answers: []string{textAnswer("ok")}}
	srv := model.server(t)
	vars := kobyVars()
	vars["ATLAS_AGENT_KOBY_TOKEN_URL"] = tokens.URL
	vars["ATLAS_AGENT_KOBY_ENDPOINT"] = srv.URL
	m, err := ModelFromEnv(envOf(vars), "koby")
	if err != nil {
		t.Fatalf("ModelFromEnv: %v", err)
	}
	h, err := New(context.Background(), Config{Model: m, Tools: atlasTools()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := h.Ask(context.Background(), "go"); err != nil {
		t.Fatalf("Ask: %v", err)
	}
	if model.auths[0] != "Bearer tok-1" {
		t.Errorf("Authorization = %q, want the exchanged token", model.auths[0])
	}
	if model.requests[0]["max_completion_tokens"] != float64(2048) {
		t.Errorf("max_completion_tokens = %v, want the configured cap", model.requests[0]["max_completion_tokens"])
	}

	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(broken.Close)
	vars["ATLAS_AGENT_KOBY_TOKEN_URL"] = broken.URL
	m, _ = ModelFromEnv(envOf(vars), "koby")
	h, _ = New(context.Background(), Config{Model: m, Tools: atlasTools()})
	if _, err := h.Ask(context.Background(), "go"); err == nil || !strings.Contains(err.Error(), "access token") {
		t.Errorf("err = %v, want a token failure", err)
	}
}
