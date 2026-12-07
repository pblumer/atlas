package worker

import (
	"strings"
	"testing"

	"github.com/pblumer/atlas/connector/agent"
)

// An agent Worker configured with an OAuth2 client rather than a key
// (ADR-draft-agent-worker-oauth-client-credentials) — KOBY's AI Gateway is the shape.

func kobyEnv(extra map[string]string) func(string) string {
	m := map[string]string{
		"ATLAS_AGENT_CONNECTORS":         "koby",
		"ATLAS_AGENT_KOBY_PROTOCOL":      "chat-completions",
		"ATLAS_AGENT_KOBY_ENDPOINT":      "https://models.koby.example/ai-model/deepseek/v1/chat/completions",
		"ATLAS_AGENT_KOBY_MODEL":         "deepseek-v4",
		"ATLAS_AGENT_KOBY_TOKEN_URL":     "https://auth.koby.example/realms/r/protocol/openid-connect/token",
		"ATLAS_AGENT_KOBY_CLIENT_ID":     "atlas",
		"ATLAS_AGENT_KOBY_CLIENT_SECRET": "s3cr3t",
	}
	for k, v := range extra {
		if v == "" {
			delete(m, k)
			continue
		}
		m[k] = v
	}
	return envMap(m)
}

// The payoff: the client becomes a token source on the adapter, on both wire formats.
func TestAnAgentModelTakesAnOAuthClient(t *testing.T) {
	models, _, err := agentModelsFromEnv(kobyEnv(nil))
	if err != nil {
		t.Fatalf("agentModelsFromEnv: %v", err)
	}
	m, ok := models["koby"].(*agent.ChatCompletionsModel)
	if !ok {
		t.Fatalf("koby = %T, want the Chat-Completions adapter", models["koby"])
	}
	if m.Tokens == nil || m.APIKey != "" {
		t.Errorf("Tokens = %v, APIKey = %q; want a token source and no key", m.Tokens, m.APIKey)
	}

	models, _, err = agentModelsFromEnv(kobyEnv(map[string]string{
		"ATLAS_AGENT_KOBY_PROTOCOL": "messages",
		"ATLAS_AGENT_KOBY_ENDPOINT": "https://models.koby.example/ai-model/deepseek/v1/messages",
		"ATLAS_AGENT_KOBY_THINKING": "off",
	}))
	if err != nil {
		t.Fatalf("agentModelsFromEnv (messages): %v", err)
	}
	if hm, ok := models["koby"].(*agent.HTTPModel); !ok || hm.Tokens == nil {
		t.Errorf("koby = %#v, want the Messages adapter holding a token source", models["koby"])
	}
}

// A misconfigured client is found at startup, while an operator is still watching —
// not as a 401 on the first round of a running process.
func TestAMisconfiguredOAuthClientIsRefusedAtStartup(t *testing.T) {
	for name, tc := range map[string]struct {
		env  map[string]string
		want string
	}{
		"half a client":       {map[string]string{"ATLAS_AGENT_KOBY_CLIENT_SECRET": ""}, "clientSecret"},
		"key beside a client": {map[string]string{"ATLAS_AGENT_KOBY_API_KEY": "sk"}, "name one"},
		"non-bearer scheme":   {map[string]string{"ATLAS_AGENT_KOBY_AUTH": "x-api-key"}, "bearer"},
		"token url not a url": {map[string]string{"ATLAS_AGENT_KOBY_TOKEN_URL": "auth.koby.example/token"}, "tokenUrl"},
		"scope alone": {map[string]string{
			"ATLAS_AGENT_KOBY_TOKEN_URL": "", "ATLAS_AGENT_KOBY_CLIENT_ID": "", "ATLAS_AGENT_KOBY_CLIENT_SECRET": "",
			"ATLAS_AGENT_KOBY_SCOPE": "openid",
		}, "SCOPE"},
	} {
		_, _, err := agentModelsFromEnv(kobyEnv(tc.env))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, tc.want)
		}
		if strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("%s: the error repeats the client secret: %v", name, err)
		}
	}
}
