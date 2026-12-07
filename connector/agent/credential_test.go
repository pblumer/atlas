package agent_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pblumer/atlas/connector/agent"
)

// An agent Worker whose gateway hands out short-lived access tokens for a client id and
// secret (ADR-draft-agent-worker-oauth-client-credentials). KOBY's AI Gateway behind
// Keycloak is the installation that asked; these tests stand in for both with httptest.

// tokenEndpoint is a Keycloak stand-in: it counts exchanges, records the last form and
// hands out tok-1, tok-2, … with the lifetime given.
func tokenEndpoint(t *testing.T, ttl int) (*httptest.Server, *atomic.Int64, *map[string]string) {
	t.Helper()
	var calls atomic.Int64
	form := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		_ = r.ParseForm()
		for k := range r.PostForm {
			form[k] = r.PostForm.Get(k)
		}
		_, _ = io.WriteString(w, `{"access_token":"tok-`+strconv.Itoa(int(n))+`","expires_in":`+strconv.Itoa(ttl)+`,"token_type":"Bearer"}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls, &form
}

// chatGateway answers every Chat-Completions call with "ok" and records each
// Authorization header it was sent.
func chatGateway(t *testing.T) (*httptest.Server, *[]string) {
	t.Helper()
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		_, _ = io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":"ok"}}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &auths
}

// The payoff: a Worker configured with an OAuth2 client exchanges it for a token and
// presents that token as a bearer, and keeps using it while it is valid.
func TestAnOAuthClientIsExchangedForABearerToken(t *testing.T) {
	tokens, calls, form := tokenEndpoint(t, 300)
	gw, auths := chatGateway(t)
	cc := agent.ClientCredentials{TokenURL: tokens.URL, ClientID: "atlas", ClientSecret: "s3cr3t"}
	m := &agent.ChatCompletionsModel{Endpoint: gw.URL, Model: "deepseek", Tokens: cc.TokenSource(nil), Client: gw.Client()}

	for i := 0; i < 2; i++ {
		if _, err := m.Decide(context.Background(), chatRound()); err != nil {
			t.Fatalf("Decide: %v", err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("token exchanges = %d, want one: a valid token is reused", got)
	}
	for _, a := range *auths {
		if a != "Bearer tok-1" {
			t.Errorf("Authorization = %q, want the exchanged token as a bearer", a)
		}
	}
	if (*form)["grant_type"] != "client_credentials" || (*form)["client_id"] != "atlas" || (*form)["client_secret"] != "s3cr3t" {
		t.Errorf("token form = %v, want the client-credentials grant", *form)
	}
}

// A token close to its expiry is not used: the next call fetches a fresh one. With a
// lifetime shorter than the refresh margin every call exchanges anew, which is the
// observable form of "never sent a token about to expire".
func TestAnExpiringTokenIsReplacedBeforeItIsSent(t *testing.T) {
	tokens, calls, _ := tokenEndpoint(t, 30)
	gw, auths := chatGateway(t)
	cc := agent.ClientCredentials{TokenURL: tokens.URL, ClientID: "atlas", ClientSecret: "s"}
	m := &agent.ChatCompletionsModel{Endpoint: gw.URL, Model: "deepseek", Tokens: cc.TokenSource(nil), Client: gw.Client()}

	for i := 0; i < 2; i++ {
		if _, err := m.Decide(context.Background(), chatRound()); err != nil {
			t.Fatalf("Decide: %v", err)
		}
	}
	if got := calls.Load(); got != 2 {
		t.Errorf("token exchanges = %d, want a fresh token per call", got)
	}
	if (*auths)[1] != "Bearer tok-2" {
		t.Errorf("second call sent %q, want the refreshed token", (*auths)[1])
	}
}

// The Messages adapter takes the same source, and sends the token as a bearer even
// though its own default scheme is x-api-key: an access token is a bearer token.
func TestTheMessagesAdapterPresentsTheTokenAsABearer(t *testing.T) {
	tokens, _, _ := tokenEndpoint(t, 300)
	srv, _, headers := endpoint(t, http.StatusOK,
		`{"stop_reason":"end_turn","content":[{"type":"text","text":"ok"}]}`)
	cc := agent.ClientCredentials{TokenURL: tokens.URL, ClientID: "atlas", ClientSecret: "s"}
	m := &agent.HTTPModel{Endpoint: srv.URL, Tokens: cc.TokenSource(nil), Client: srv.Client()}

	if _, err := m.Decide(context.Background(), chatRound()); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got := headers.Get("Authorization"); got != "Bearer tok-1" {
		t.Errorf("Authorization = %q, want the token as a bearer", got)
	}
	if got := headers.Get("x-api-key"); got != "" {
		t.Errorf("x-api-key = %q, want none beside the token", got)
	}
}

// A token endpoint that refuses fails the round before anything reaches the model, and
// the message says it was the token, so the operator looks at the client and not at
// the gateway.
func TestARefusedTokenExchangeFailsTheRoundWithoutCallingTheModel(t *testing.T) {
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
	}))
	t.Cleanup(refusing.Close)
	gw, auths := chatGateway(t)
	cc := agent.ClientCredentials{TokenURL: refusing.URL, ClientID: "atlas", ClientSecret: "wrong"}
	m := &agent.ChatCompletionsModel{Endpoint: gw.URL, Model: "deepseek", Tokens: cc.TokenSource(nil), Client: gw.Client()}

	_, err := m.Decide(context.Background(), chatRound())
	if err == nil || !strings.Contains(err.Error(), "access token") || !strings.Contains(err.Error(), "invalid_client") {
		t.Fatalf("err = %v, want a token failure carrying the endpoint's reason", err)
	}
	if len(*auths) != 0 {
		t.Error("the model was called without a token")
	}
}

// A scheme other than bearer cannot carry an access token, and an API key beside a
// client is ambiguous. Both are refused rather than one silently winning.
func TestATokenSourceRefusesAContradictoryConfiguration(t *testing.T) {
	tokens, _, _ := tokenEndpoint(t, 300)
	gw, auths := chatGateway(t)
	src := agent.ClientCredentials{TokenURL: tokens.URL, ClientID: "a", ClientSecret: "s"}.TokenSource(nil)
	for name, m := range map[string]*agent.ChatCompletionsModel{
		"x-api-key scheme": {Endpoint: gw.URL, Model: "m", Tokens: src, Auth: agent.AuthAPIKey, Client: gw.Client()},
		"key and client":   {Endpoint: gw.URL, Model: "m", Tokens: src, APIKey: "sk", Client: gw.Client()},
	} {
		if _, err := m.Decide(context.Background(), chatRound()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if len(*auths) != 0 {
		t.Error("a contradictory configuration still reached the model")
	}
}

// ForModel copies share the token cache: one gateway, one client, one token, however
// many models a process asks for.
func TestModelCopiesShareOneTokenCache(t *testing.T) {
	tokens, calls, _ := tokenEndpoint(t, 300)
	gw, _ := chatGateway(t)
	cc := agent.ClientCredentials{TokenURL: tokens.URL, ClientID: "a", ClientSecret: "s"}
	m := &agent.ChatCompletionsModel{Endpoint: gw.URL, Model: "one", Tokens: cc.TokenSource(nil), Client: gw.Client()}

	for _, id := range []string{"one", "two"} {
		if _, err := m.ForModel(id).Decide(context.Background(), chatRound()); err != nil {
			t.Fatalf("Decide(%s): %v", id, err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("token exchanges = %d, want the copies to share one token", got)
	}
}

// ParseCredential tells a key from a client by its first character, so a record written
// before OAuth2 existed reads exactly as it did.
func TestParseCredential(t *testing.T) {
	bundle, _ := json.Marshal(agent.ClientCredentials{
		TokenURL: "https://auth.example.ch/realms/r/protocol/openid-connect/token", ClientID: "c", ClientSecret: "s", Scope: "openid",
	})
	key, cc, err := agent.ParseCredential("  sk-plain\n")
	if err != nil || key != "sk-plain" || cc != nil {
		t.Errorf("plain key: key=%q cc=%v err=%v", key, cc, err)
	}
	key, cc, err = agent.ParseCredential(string(bundle))
	if err != nil || key != "" || cc == nil || cc.ClientID != "c" || cc.Scope != "openid" {
		t.Errorf("bundle: key=%q cc=%+v err=%v", key, cc, err)
	}
	for name, bad := range map[string]string{
		"not json":       `{tokenUrl`,
		"unknown field":  `{"tokenUrl":"https://a.example/t","clientId":"c","clientSecret":"s","secret":"x"}`,
		"missing secret": `{"tokenUrl":"https://a.example/t","clientId":"c"}`,
		"not a url":      `{"tokenUrl":"auth.example/t","clientId":"c","clientSecret":"s"}`,
	} {
		if _, _, err := agent.ParseCredential(bad); err == nil {
			t.Errorf("%s: accepted", name)
		} else if strings.Contains(err.Error(), `"s"`) {
			t.Errorf("%s: the error repeats the secret: %v", name, err)
		}
	}
}
