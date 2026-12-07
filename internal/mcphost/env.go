package mcphost

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/connector/agent"
	"github.com/pblumer/atlas/connector/envname"
)

// ModelFromEnv reads the model a host asks from an agent Worker's own variables,
// ATLAS_AGENT_<NAME>_*. One configuration then serves both doors: the agent Worker that
// runs model calls inside processes, and the person asking Atlas questions through
// `atlas mcp-chat` — and there is one client secret to rotate, not two.
//
// Only the Chat-Completions wire format is spoken here, so a model configured for the
// Messages format is refused rather than sent requests it does not understand.
func ModelFromEnv(env func(string) string, name string) (Model, error) {
	fold := envname.Key(name)
	if fold == "" {
		return Model{}, fmt.Errorf("mcphost: %q is not a usable model name", name)
	}
	key := "ATLAS_AGENT_" + fold + "_"
	get := func(s string) string { return strings.TrimSpace(env(key + s)) }

	if p := get("PROTOCOL"); p != "chat-completions" {
		return Model{}, fmt.Errorf("mcphost: %sPROTOCOL is %q; this host speaks only chat-completions", key, p)
	}
	m := Model{Endpoint: get("ENDPOINT"), Model: get("MODEL"), APIKey: get("API_KEY")}
	if m.Endpoint == "" || m.Model == "" {
		return Model{}, fmt.Errorf("mcphost: set %sENDPOINT and %sMODEL", key, key)
	}
	if raw := get("MAX_TOKENS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return Model{}, fmt.Errorf("mcphost: %sMAX_TOKENS is %q, want a positive whole number", key, raw)
		}
		m.MaxTokens = n
	}
	cc := agent.ClientCredentials{
		TokenURL: get("TOKEN_URL"), ClientID: get("CLIENT_ID"), ClientSecret: get("CLIENT_SECRET"), Scope: get("SCOPE"),
	}
	if cc.TokenURL == "" && cc.ClientID == "" && cc.ClientSecret == "" {
		return m, nil
	}
	if err := cc.Validate(); err != nil {
		return Model{}, fmt.Errorf("mcphost: %v (set %sTOKEN_URL, %sCLIENT_ID and %sCLIENT_SECRET)", err, key, key, key)
	}
	if m.APIKey != "" {
		return Model{}, fmt.Errorf("mcphost: both %sAPI_KEY and an OAuth2 client are set; name one", key)
	}
	m.Tokens = cc.TokenSource(nil)
	return m, nil
}
