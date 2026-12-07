package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pblumer/atlas/connector/oauth2"
)

// An agent Worker's credential is one of two things (ADR-draft-agent-worker-oauth-client-credentials):
//
//   - an API key, sent as it is on every call — what Anthropic, OpenAI, OpenRouter and
//     most gateways hand out; or
//   - an OAuth2 client — token endpoint, client id, client secret — which is exchanged
//     for a short-lived access token by the client-credentials grant. That is the shape
//     of a machine-to-machine access behind Keycloak, Entra ID or any other identity
//     provider; KOBY's AI Gateway is the installation that asked for it.
//
// The second cannot be reduced to the first. A token fetched by hand and pasted in as a
// key expires — after five minutes by default at KOBY — and every round after that ends
// in a 401 that no retry cures.

// ClientCredentials is an OAuth2 client an agent Worker exchanges for access tokens.
type ClientCredentials struct {
	TokenURL     string `json:"tokenUrl"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	// Scope is optional: Keycloak grants a client its default scopes without one.
	Scope string `json:"scope,omitempty"`
}

// Validate refuses a client that cannot be exchanged, so the mistake is reported where
// the Worker is configured rather than on the first round of a running process.
func (c ClientCredentials) Validate() error {
	var missing []string
	if strings.TrimSpace(c.TokenURL) == "" {
		missing = append(missing, "tokenUrl")
	}
	if strings.TrimSpace(c.ClientID) == "" {
		missing = append(missing, "clientId")
	}
	if c.ClientSecret == "" {
		missing = append(missing, "clientSecret")
	}
	if len(missing) > 0 {
		return fmt.Errorf("agent: an OAuth2 client needs %s", strings.Join(missing, ", "))
	}
	u, err := url.Parse(strings.TrimSpace(c.TokenURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("agent: tokenUrl %q is not an http(s) URL", c.TokenURL)
	}
	return nil
}

// tokenTimeout bounds one exchange at the token endpoint. A token request is a form
// post answered in milliseconds; one that takes longer than this is an endpoint that is
// down, and the round should fail and be retried rather than wait out its own timeout.
const tokenTimeout = 30 * time.Second

// TokenSource is the client as a cached source of bearer tokens, refreshed shortly
// before each one expires. client nil uses one bounded by a short timeout, which goes
// through the process's proxy settings like every other outbound call.
func (c ClientCredentials) TokenSource(client *http.Client) oauth2.TokenSource {
	if client == nil {
		client = &http.Client{Timeout: tokenTimeout}
	}
	return oauth2.NewCached(oauth2.ClientCredentials(oauth2.Config{
		HTTPClient:   client,
		Kind:         "agent",
		TokenURL:     strings.TrimSpace(c.TokenURL),
		ClientID:     strings.TrimSpace(c.ClientID),
		ClientSecret: c.ClientSecret,
		Scope:        strings.TrimSpace(c.Scope),
	}), nil)
}

// ParseCredential reads what an agent Worker's vault secret holds: a plain API key, or
// a JSON object describing an OAuth2 client. The two are told apart by the first
// character — no provider issues a key that starts with "{" — so a record written
// before OAuth2 existed reads exactly as it always did.
//
// A secret that starts like an object and is not a valid client is an error rather
// than a key: sending a broken bundle as a bearer token would leak the client secret
// to the model endpoint and fail anyway.
func ParseCredential(secret string) (apiKey string, client *ClientCredentials, err error) {
	trimmed := strings.TrimSpace(secret)
	if !strings.HasPrefix(trimmed, "{") {
		return trimmed, nil, nil
	}
	var c ClientCredentials
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return "", nil, fmt.Errorf("agent: the credential looks like an OAuth2 client but is not one: %w", err)
	}
	if err := c.Validate(); err != nil {
		return "", nil, err
	}
	return "", &c, nil
}
