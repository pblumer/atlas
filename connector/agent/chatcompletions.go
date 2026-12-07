package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pblumer/atlas/connector/oauth2"
	"github.com/pblumer/atlas/model"
)

// The second adapter: the Chat Completions format, which is OpenAI's and, through it,
// most of the ecosystem's — OpenRouter, vLLM, llama.cpp, Together and anything else
// that advertises itself as "OpenAI-compatible".
//
// It exists because a wire format is the only real difference between providers, and
// ADR-0117's decision — no provider SDK in the binary — means the way to add one is a
// file like this rather than a dependency. Everything above it is unchanged: the same
// one-call [Model] interface, the same toolbox built from the compiled process, the
// same typed arguments coming back.
//
// Three things differ from the Messages format, and they are the whole of this file:
// tools are declared under a "function" wrapper, the answer arrives in choices rather
// than content blocks, and a tool call's arguments come back as a JSON *string* rather
// than an object.

const (
	// DefaultChatCompletionsEndpoint is OpenAI's own. An operator overrides it for
	// OpenRouter, a gateway or a self-hosted deployment.
	DefaultChatCompletionsEndpoint = "https://api.openai.com/v1/chat/completions"
)

// ChatCompletionsModel satisfies [Model] against a Chat-Completions endpoint.
//
// Unlike [HTTPModel] it has **no default model**. Which model an installation may use
// is a question about that account's access, not something Atlas can know, and a
// default that turns out not to exist would surface as a 404 on the first round of a
// running process rather than as a configuration error at startup.
type ChatCompletionsModel struct {
	Endpoint       string // "" uses DefaultChatCompletionsEndpoint
	APIKey         string // resolved from the vault by the caller
	Model          string // required; there is no sensible default
	MaxTokens      int    // 0 sends no cap at all
	AnswerVariable string // "" uses DefaultAnswerVariable
	Auth           string // "" uses AuthBearer
	// Tokens, when set, supplies a fresh bearer token for every call in place of
	// APIKey: an OAuth2 client-credentials grant against a gateway whose tokens
	// expire (ADR-draft-agent-worker-oauth-client-credentials). It is shared by the
	// copies ForModel makes, so one cache serves every model the gateway offers.
	Tokens  oauth2.TokenSource
	Timeout time.Duration // 0 uses 2 minutes
	Client  *http.Client  // nil uses a client with Timeout
}

// Decide asks the model for one round. Like [HTTPModel.Decide] every round is a fresh
// request — the worker holds nothing between rounds, because the process is the loop.
func (m *ChatCompletionsModel) Decide(ctx context.Context, req Request) (Decision, error) {
	if strings.TrimSpace(m.Model) == "" {
		return Decision{}, fmt.Errorf("agent: no model configured for this endpoint; name one")
	}
	endpoint := m.Endpoint
	if endpoint == "" {
		endpoint = DefaultChatCompletionsEndpoint
	}
	auth := m.Auth
	if auth == "" {
		auth = AuthBearer
	}
	body := m.request(req)
	payload, err := postJSON(ctx, m.Client, callTimeout(m.Timeout, req), endpoint, func(h http.Header) error {
		return presentCredential(ctx, h, auth, m.APIKey, m.Tokens)
	}, body)
	if err != nil {
		return Decision{}, err
	}
	d, err := m.decode(payload)
	if err != nil {
		return Decision{}, err
	}
	d.Call.System, d.Call.Prompt = systemFor(req), chatSaid(req)
	d.Call.Wire, d.Call.Turn, d.Call.Fresh = WireChatCompletions, chatStoredTurn(payload), !chatContinues(req)
	if err := applyOutputs(req, &d); err != nil {
		return Decision{}, err
	}
	return d, nil
}

// --- request ---------------------------------------------------------------

type chatRequest struct {
	Model string `json:"model"`
	// Messages are chatTurns for plain text, and the stored assistant and tool
	// messages of a replayed run.
	Messages []any      `json:"messages"`
	Tools    []chatTool `json:"tools,omitempty"`
	// MaxCompletionTokens is the current name for the cap; "max_tokens" is the older
	// one and newer models refuse it. Omitted entirely when no cap is configured,
	// which is the portable answer: an agent round's answer is short, and every
	// endpoint has a default of its own.
	MaxCompletionTokens int `json:"max_completion_tokens,omitempty"`
	// ResponseFormat asks for the answer as an object of the declared fields; omitted
	// when the element declares none.
	ResponseFormat map[string]any `json:"response_format,omitempty"`
}

type chatTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatTool struct {
	Type     string       `json:"type"`
	Function chatFunction `json:"function"`
}

type chatFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

func (m *ChatCompletionsModel) request(req Request) chatRequest {
	return chatRequest{
		Model:               m.Model,
		Messages:            chatTurns(req),
		Tools:               chatToolSchemas(req.Tools),
		MaxCompletionTokens: m.MaxTokens,
		ResponseFormat:      chatResponseFormat(req.Outputs),
	}
}

// chatTurns is the conversation this round is put as: the run as it happened when its
// earlier rounds are on the record in this format, one message stating the results in
// words otherwise. See [HTTPModel.turns]; the reasoning is the same and only the shape
// differs — here every tool result is a message of its own, named by the call's id.
func chatTurns(req Request) []any {
	plain := []any{
		chatTurn{Role: "system", Content: systemFor(req)},
		chatTurn{Role: "user", Content: promptFor(req)},
	}
	if !replayable(req.History, WireChatCompletions) {
		return plain
	}
	turns := []any{
		chatTurn{Role: "system", Content: systemFor(req)},
		chatTurn{Role: "user", Content: req.History[0].Said},
	}
	for i, past := range req.History {
		ids, ok := chatCallIds(past.Turn)
		if !ok {
			return plain
		}
		turns = append(turns, json.RawMessage(past.Turn))
		for _, id := range ids {
			text, _ := resultOf(past, id)
			turns = append(turns, map[string]any{"role": "tool", "tool_call_id": id, "content": text})
		}
		if said := saidAfter(req, i); said != "" {
			turns = append(turns, chatTurn{Role: "user", Content: said})
		}
	}
	return turns
}

// chatCallIds reads the ids of the calls a stored assistant message made.
func chatCallIds(turn string) ([]string, bool) {
	var msg struct {
		ToolCalls []struct {
			ID string `json:"id"`
		} `json:"tool_calls"`
	}
	if err := json.Unmarshal([]byte(turn), &msg); err != nil || len(msg.ToolCalls) == 0 {
		return nil, false
	}
	ids := make([]string, 0, len(msg.ToolCalls))
	for _, c := range msg.ToolCalls {
		ids = append(ids, c.ID)
	}
	return ids, true
}

// chatContinues reports whether this round is put as a continuation of the run's
// earlier rounds: a new conversation is the system prompt and one message.
func chatContinues(req Request) bool {
	return len(chatTurns(req)) > 2
}

// chatSaid is what this call adds to the conversation, which is what its record keeps.
func chatSaid(req Request) string {
	if chatContinues(req) {
		return changedText(req.Changed)
	}
	return promptFor(req)
}

// chatStoredTurn is the assistant message as the next round hands it back: its role, its
// words and its calls, and nothing else an endpoint may have decorated it with — a
// field one gateway adds is a field another refuses.
func chatStoredTurn(payload []byte) string {
	var resp struct {
		Choices []struct {
			Message struct {
				Content   json.RawMessage `json:"content"`
				ToolCalls json.RawMessage `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(payload, &resp) != nil || len(resp.Choices) == 0 {
		return ""
	}
	msg := map[string]any{"role": "assistant"}
	if c := resp.Choices[0].Message.Content; len(c) > 0 {
		msg["content"] = c
	}
	if tc := resp.Choices[0].Message.ToolCalls; len(tc) > 0 && string(tc) != "null" {
		msg["tool_calls"] = tc
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return ""
	}
	return string(raw)
}

// chatResponseFormat asks for the answer as an object of the declared fields. This
// format enforces a schema exactly only when every field is required; with an optional
// one the schema is sent as guidance, and the answer is checked here either way.
func chatResponseFormat(outputs []Output) map[string]any {
	if len(outputs) == 0 {
		return nil
	}
	schema, strict := answerSchema(outputs)
	return map[string]any{
		"type":        "json_schema",
		"json_schema": map[string]any{"name": "answer", "strict": strict, "schema": schema},
	}
}

// chatToolSchemas is [toolSchemas] in this format's wrapper. The schema itself is the
// same object — one function builds it, so the two providers cannot come to disagree
// about what a container's tools accept.
func chatToolSchemas(tools []Tool) []chatTool {
	out := make([]chatTool, 0, len(tools))
	for _, t := range toolSchemas(tools) {
		out = append(out, chatTool{
			Type: "function",
			Function: chatFunction{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.InputSchema,
			},
		})
	}
	return out
}

// --- response --------------------------------------------------------------

type chatResponse struct {
	Model string `json:"model"`
	// Usage as this format reports it: prompt_tokens already includes the cached part.
	Usage struct {
		PromptTokens        uint64 `json:"prompt_tokens"`
		CompletionTokens    uint64 `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens uint64 `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content   string `json:"content"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Function struct {
					Name string `json:"name"`
					// Arguments is a JSON *string* in this format, not an object.
					// Some gateways send the object anyway, which is why it is read
					// as raw JSON and unwrapped rather than decoded as a string.
					Arguments json.RawMessage `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
}

func (m *ChatCompletionsModel) decode(payload []byte) (Decision, error) {
	var resp chatResponse
	if err := json.Unmarshal(payload, &resp); err != nil {
		return Decision{}, fmt.Errorf("decode response: %w", err)
	}
	if len(resp.Choices) == 0 {
		return Decision{}, fmt.Errorf("the model returned no choices")
	}
	choice := resp.Choices[0]
	var calls []model.ToolCall
	for _, c := range choice.Message.ToolCalls {
		args, err := arguments(unwrapJSONString(c.Function.Arguments))
		if err != nil {
			return Decision{}, fmt.Errorf("tool call %q: %w", c.Function.Name, err)
		}
		calls = append(calls, model.ToolCall{Tool: c.Function.Name, CallId: c.ID, Arguments: args})
	}
	call := Call{
		Model:      resp.Model,
		StopReason: choice.FinishReason,
		Usage: Usage{
			InputTokens:     resp.Usage.PromptTokens,
			OutputTokens:    resp.Usage.CompletionTokens,
			CacheReadTokens: resp.Usage.PromptTokensDetails.CachedTokens,
		},
		Answer: strings.TrimSpace(choice.Message.Content),
	}
	if len(calls) > 0 {
		// Tool calls are the answer for this round; any text alongside them is the
		// model thinking out loud on its way there. The process has no use for it as a
		// variable, but it is part of what the model said, so it stays on the record.
		return Decision{ToolCalls: calls, Call: call}, nil
	}
	d, err := answerDecision(m.AnswerVariable, choice.Message.Content, choice.FinishReason)
	d.Call = call
	return d, err
}

// unwrapJSONString takes the arguments as they actually arrive. The format says a JSON
// string carrying JSON, so the usual case is one unquote; an endpoint that sends the
// object directly is passed through untouched rather than refused, because refusing it
// would fail a round over an encoding detail the model had no part in.
func unwrapJSONString(raw json.RawMessage) json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, `"`) {
		return raw
	}
	var inner string
	if err := json.Unmarshal([]byte(trimmed), &inner); err != nil {
		return raw
	}
	return json.RawMessage(inner)
}

// ForModel implements [ModelChooser]. See [HTTPModel.ForModel]: same reasoning, same
// copy — one adapter serves many concurrent jobs, so the model id cannot be written in
// place.
func (m *ChatCompletionsModel) ForModel(id string) Model {
	if id == "" || id == m.Model {
		return m
	}
	c := *m
	c.Model = id
	return &c
}
