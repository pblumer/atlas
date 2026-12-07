// Package mcphost is a minimal MCP host: it puts a person's question to a language model
// behind an OpenAI-compatible Chat-Completions endpoint, offers that model the tools of
// one MCP server, runs the calls it asks for and hands the results back, until the model
// answers in words (ADR-draft-mcp-chat-host).
//
// It exists because a model gateway is not an MCP client. KOBY's AI Gateway, vLLM, a
// self-hosted llama.cpp — each serves a model and nothing else; something has to hold
// the conversation, translate MCP tools into the gateway's function declarations, and
// execute the calls. Off-the-shelf hosts do that, but rarely against a gateway whose
// access tokens come from an OAuth2 client-credentials grant and expire in minutes.
// `atlas mcp-chat` is that host, pointed at Atlas's own MCP endpoint.
//
// # What it is not
//
// It is not the agent Worker. An agent container (ADR-0253) is a durable, replayable
// loop owned by the engine, whose tools are BPMN activities; this is an interactive
// session in one process whose tools are another server's MCP tools, and nothing in it
// is recorded. The two share the credential (agent.ClientCredentials) and nothing else.
//
// # Writes are confirmed
//
// The model decides which tools to call, and a tool may deploy, cancel or delete. So a
// tool the host does not know to be read-only is put to the person before it runs,
// unless they started the host with confirmation turned off. Read-only is what the
// server's readOnlyHint annotation says, or — for a server that annotates nothing, which
// Atlas's does not yet — a name of the shape list/get/search/describe.
package mcphost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/pblumer/atlas/connector/mcptool"
	"github.com/pblumer/atlas/connector/oauth2"
	"github.com/pblumer/atlas/limits"
)

// Toolbox is the MCP server the host offers the model. *mcptool.Client satisfies it.
type Toolbox interface {
	ListTools(ctx context.Context) ([]mcptool.Tool, error)
	CallTool(ctx context.Context, tool string, arguments map[string]any) (mcptool.Result, error)
}

// Model is the Chat-Completions endpoint the host asks.
type Model struct {
	Endpoint  string             // the full …/v1/chat/completions URL
	Model     string             // the model id the endpoint expects
	APIKey    string             // sent as a bearer when Tokens is nil
	Tokens    oauth2.TokenSource // an OAuth2 client's tokens, refreshed before expiry
	MaxTokens int                // 0 sends no cap
	Client    *http.Client       // nil uses one with a two-minute timeout
}

// Confirm asks the person whether a tool call may run. It returns false to refuse it;
// the model is then told the call was refused and may carry on without it.
type Confirm func(tool string, arguments map[string]any) bool

// Config is everything a host needs.
type Config struct {
	Model Model
	Tools Toolbox
	// Allow is the set of tool-name patterns (path.Match syntax, e.g. "atlas_list_*")
	// the model is offered. Empty offers the read-only default, [DefaultAllow]: a host
	// that offers every tool by default would hand a model the power to delete before
	// anyone decided it should have it.
	Allow []string
	// Confirm is asked before a tool that is not known to be read-only runs. nil runs
	// such tools without asking, which is what --yes chooses.
	Confirm Confirm
	// MaxRounds bounds the model calls one question may take; 0 uses 20. A model that
	// keeps calling tools without answering is stopped rather than left to spend.
	MaxRounds int
	// System is the system prompt; empty uses [DefaultSystem].
	System string
	// Trace, when set, is told of each tool call and its outcome, one line each.
	Trace io.Writer
}

// DefaultAllow is the read-only tool set offered when the person names none.
var DefaultAllow = []string{
	"atlas_list_*", "atlas_get_*", "atlas_search_*", "atlas_info", "atlas_stats",
	"atlas_*_summary", "atlas_runtime_health", "atlas_storage",
}

// readOnlyShapes are the names a tool that writes nothing has on a server that does not
// annotate. They decide only whether a call is confirmed, never whether it is offered.
var readOnlyShapes = []string{
	"*_list_*", "*_get_*", "*_search_*", "*_info", "*_stats", "*_summary", "*_health", "*_storage",
}

// DefaultSystem tells the model what it is doing. Short on purpose: what each tool does
// is the tool's own description.
const DefaultSystem = `You are an assistant operating an Atlas BPMN workflow engine through the tools you are given. Use the tools to look things up rather than guessing. A tool call runs for real. When you have the answer, reply in plain words, and say what you could not find out. Answer in the language of the question.`

// Host is one conversation. It is not safe for concurrent use: a conversation is one
// person asking one question after another.
type Host struct {
	cfg      Config
	offered  []chatTool
	readOnly map[string]bool
	messages []any
}

// New lists the server's tools, keeps those the person allowed, and opens a
// conversation. A pattern that matches no tool is an error: it is a typo, and a typo
// in an allowlist is a tool the person thinks they offered and did not.
func New(ctx context.Context, cfg Config) (*Host, error) {
	if strings.TrimSpace(cfg.Model.Endpoint) == "" || strings.TrimSpace(cfg.Model.Model) == "" {
		return nil, errors.New("mcphost: a model endpoint and a model id are required")
	}
	if cfg.Tools == nil {
		return nil, errors.New("mcphost: no MCP server to offer")
	}
	allow := cfg.Allow
	if len(allow) == 0 {
		allow = DefaultAllow
	}
	for _, p := range allow {
		if _, err := path.Match(p, ""); err != nil {
			return nil, fmt.Errorf("mcphost: tool pattern %q: %w", p, err)
		}
	}
	tools, err := cfg.Tools.ListTools(ctx)
	if err != nil {
		return nil, fmt.Errorf("mcphost: list the MCP server's tools: %w", err)
	}
	h := &Host{cfg: cfg, readOnly: map[string]bool{}}
	used := make([]bool, len(allow))
	for _, t := range tools {
		offered := false
		for i, p := range allow {
			if ok, _ := path.Match(p, t.Name); ok {
				used[i], offered = true, true
			}
		}
		if !offered {
			continue
		}
		h.offered = append(h.offered, chatTool{Type: "function", Function: chatFunction{
			Name: t.Name, Description: describe(t), Parameters: parameters(t.InputSchema),
		}})
		h.readOnly[t.Name] = isReadOnly(t)
	}
	if len(cfg.Allow) > 0 {
		for i, p := range allow {
			if !used[i] {
				return nil, fmt.Errorf("mcphost: tool pattern %q matches no tool of the server", p)
			}
		}
	}
	if len(h.offered) == 0 {
		return nil, errors.New("mcphost: the server offers none of the allowed tools")
	}
	system := cfg.System
	if system == "" {
		system = DefaultSystem
	}
	h.messages = []any{textMessage{Role: "system", Content: system}}
	return h, nil
}

// Offered names the tools the model is offered, in the server's order.
func (h *Host) Offered() []string {
	out := make([]string, len(h.offered))
	for i, t := range h.offered {
		out[i] = t.Function.Name
	}
	return out
}

// Ask puts one question and returns the model's answer, after running whatever tools it
// called on the way. The conversation is kept, so a follow-up question sees the earlier
// answers and tool results.
func (h *Host) Ask(ctx context.Context, question string) (string, error) {
	h.messages = append(h.messages, textMessage{Role: "user", Content: question})
	rounds := h.cfg.MaxRounds
	if rounds <= 0 {
		rounds = 20
	}
	for round := 0; round < rounds; round++ {
		msg, finish, err := h.complete(ctx)
		if err != nil {
			return "", err
		}
		h.messages = append(h.messages, msg.stored())
		if len(msg.ToolCalls) == 0 {
			answer := strings.TrimSpace(msg.Content)
			if answer == "" {
				return "", fmt.Errorf("mcphost: the model answered with neither a tool call nor text (finish reason %q)", finish)
			}
			return answer, nil
		}
		for _, call := range msg.ToolCalls {
			h.messages = append(h.messages, toolMessage{
				Role: "tool", ToolCallID: call.ID, Content: h.run(ctx, call),
			})
		}
	}
	return "", fmt.Errorf("mcphost: no answer after %d model calls; the model kept calling tools", rounds)
}

// run executes one tool call and returns what the model is told about it. A failure is
// told to the model rather than returned: a model can often recover from a wrong
// argument, and ending the whole question for one bad call would waste the rest.
func (h *Host) run(ctx context.Context, call toolCall) string {
	name := call.Function.Name
	args := map[string]any{}
	if raw := strings.TrimSpace(call.Function.Arguments); raw != "" {
		if err := json.Unmarshal([]byte(raw), &args); err != nil {
			h.trace("x %s: arguments are not a JSON object", name)
			return "error: the arguments are not a JSON object: " + err.Error()
		}
	}
	readOnly, offered := h.readOnly[name]
	if !offered {
		// Only offered tools may run, whatever the model asks for: the allowlist is
		// the person's decision, and a model naming a tool it was not given is not.
		h.trace("x %s: not offered", name)
		return "error: tool " + name + " is not available in this session"
	}
	if !readOnly && h.cfg.Confirm != nil && !h.cfg.Confirm(name, args) {
		h.trace("x %s: refused by the user", name)
		return "error: the user refused this call; do not repeat it, continue without it or ask the user"
	}
	res, err := h.cfg.Tools.CallTool(ctx, name, args)
	if err != nil {
		h.trace("x %s: %v", name, err)
		return "error: " + err.Error()
	}
	text := res.Text
	if text == "" && len(res.Structured) > 0 {
		text = string(res.Structured)
	}
	if res.IsError {
		h.trace("x %s: the tool reported an error", name)
		return "error: " + text
	}
	h.trace("> %s", name)
	if text == "" {
		return "(the tool returned no content)"
	}
	return text
}

func (h *Host) trace(format string, args ...any) {
	if h.cfg.Trace != nil {
		fmt.Fprintf(h.cfg.Trace, format+"\n", args...)
	}
}

// --- the Chat-Completions wire ---------------------------------------------

type chatTool struct {
	Type     string       `json:"type"`
	Function chatFunction `json:"function"`
}

type chatFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters"`
}

type textMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type toolMessage struct {
	Role       string `json:"role"`
	ToolCallID string `json:"tool_call_id"`
	Content    string `json:"content"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type assistantMessage struct {
	Role      string     `json:"role"`
	Content   string     `json:"content"`
	ToolCalls []toolCall `json:"tool_calls,omitempty"`
}

// stored is the message as it is sent back on the next call. Some endpoints refuse an
// assistant turn with tool calls whose type is unset, so it is filled in.
func (m assistantMessage) stored() assistantMessage {
	m.Role = "assistant"
	for i := range m.ToolCalls {
		if m.ToolCalls[i].Type == "" {
			m.ToolCalls[i].Type = "function"
		}
	}
	return m
}

type chatRequest struct {
	Model               string     `json:"model"`
	Messages            []any      `json:"messages"`
	Tools               []chatTool `json:"tools,omitempty"`
	MaxCompletionTokens int        `json:"max_completion_tokens,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		FinishReason string           `json:"finish_reason"`
		Message      assistantMessage `json:"message"`
	} `json:"choices"`
}

func (h *Host) complete(ctx context.Context) (assistantMessage, string, error) {
	m := h.cfg.Model
	body, err := json.Marshal(chatRequest{
		Model: m.Model, Messages: h.messages, Tools: h.offered, MaxCompletionTokens: m.MaxTokens,
	})
	if err != nil {
		return assistantMessage{}, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Endpoint, bytes.NewReader(body))
	if err != nil {
		return assistantMessage{}, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	switch {
	case m.Tokens != nil:
		tok, err := m.Tokens.Token(ctx)
		if err != nil {
			return assistantMessage{}, "", fmt.Errorf("mcphost: obtain an access token: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	case m.APIKey != "":
		req.Header.Set("Authorization", "Bearer "+m.APIKey)
	}
	client := m.Client
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return assistantMessage{}, "", fmt.Errorf("mcphost: model endpoint: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limits.Default().Payload))
	if err != nil {
		return assistantMessage{}, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return assistantMessage{}, "", fmt.Errorf("mcphost: model endpoint returned %d: %s", resp.StatusCode, snippet(raw))
	}
	var cr chatResponse
	if err := json.Unmarshal(raw, &cr); err != nil {
		return assistantMessage{}, "", fmt.Errorf("mcphost: decode the model's answer: %w", err)
	}
	if len(cr.Choices) == 0 {
		return assistantMessage{}, "", fmt.Errorf("mcphost: the model endpoint answered with no choices: %s", snippet(raw))
	}
	return cr.Choices[0].Message, cr.Choices[0].FinishReason, nil
}

// describe is the tool's description, falling back to its title: a function the model
// is told nothing about is one it calls blind.
func describe(t mcptool.Tool) string {
	if d := strings.TrimSpace(t.Description); d != "" {
		return d
	}
	return strings.TrimSpace(t.Title)
}

// parameters is the tool's input schema, or an empty object schema when it has none:
// Chat-Completions endpoints refuse a function without parameters.
func parameters(schema json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(schema)) == 0 || string(bytes.TrimSpace(schema)) == "null" {
		return json.RawMessage(`{"type":"object","properties":{}}`)
	}
	return schema
}

func isReadOnly(t mcptool.Tool) bool {
	if t.Annotations.ReadOnlyHint != nil {
		return *t.Annotations.ReadOnlyHint
	}
	for _, p := range readOnlyShapes {
		if ok, _ := path.Match(p, t.Name); ok {
			return true
		}
	}
	return false
}

func snippet(b []byte) string {
	const max = 400
	s := strings.TrimSpace(string(b))
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}
