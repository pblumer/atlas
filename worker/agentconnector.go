package worker

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pblumer/atlas/connector/agent"
	"github.com/pblumer/atlas/connector/oauth2"
)

// agentEnvPrefix is where an agent worker's models live. It is the convention every
// credentialed kind uses (ADR-0050), and it is read here rather than in the engine for
// the reason ADR-0164 gives: a round is one model call, minutes long and able to hang,
// so it must never happen on the core loop. There is no in-process handler to offload —
// this kind only ever runs out here.
const agentEnvPrefix = "ATLAS_AGENT_"

// Protocol names for ATLAS_AGENT_<NAME>_PROTOCOL. A provider is a wire format and an
// endpoint, not a code path: which one a name speaks is deployment configuration.
const (
	agentProtocolMessages        = "messages"
	agentProtocolChatCompletions = "chat-completions"
)

// agentModelsFromEnv builds the models this worker can ask.
// ATLAS_AGENT_CONNECTORS lists the names; each name contributes its own configuration
// under ATLAS_AGENT_<NAME>_, and the name is what <atlas:agentConnector connector="…">
// in the process model refers to — so a container reaches the model it was modelled
// against, exactly as a business rule task reaches its named decision service.
//
//	ATLAS_AGENT_CONNECTORS=anthropic_pb,openai_pb
//	ATLAS_AGENT_ANTHROPIC_PB_API_KEY=…                       # required unless _ENDPOINT is set
//	ATLAS_AGENT_ANTHROPIC_PB_MODEL=claude-opus-5             # optional for messages
//	ATLAS_AGENT_OPENAI_PB_PROTOCOL=chat-completions
//	ATLAS_AGENT_OPENAI_PB_MODEL=gpt-4o                       # required for chat-completions
//	ATLAS_AGENT_OPENAI_PB_API_KEY=…
//
// and, for a gateway that does not behave quite like the provider it imitates:
// _ENDPOINT, _AUTH (x-api-key or bearer), _THINKING (off), _MAX_TOKENS,
// _ANSWER_VARIABLE.
//
// A gateway that issues short-lived access tokens for a client id and secret — an
// OAuth2 client-credentials grant, as KOBY's AI Gateway behind Keycloak does — takes
// the client in place of a key (ADR-draft-agent-worker-oauth-client-credentials):
//
//	ATLAS_AGENT_KOBY_PROTOCOL=chat-completions
//	ATLAS_AGENT_KOBY_ENDPOINT=https://models.koby.admin.ch/ai-model/deepseek-v4-1-flash-1017/v1/chat/completions
//	ATLAS_AGENT_KOBY_MODEL=<model id from GET …/v1/models>
//	ATLAS_AGENT_KOBY_TOKEN_URL=https://auth.koby.admin.ch/realms/…/protocol/openid-connect/token
//	ATLAS_AGENT_KOBY_CLIENT_ID=…
//	ATLAS_AGENT_KOBY_CLIENT_SECRET=…
//	ATLAS_AGENT_KOBY_SCOPE=…                                 # optional
//
// The token is fetched when first needed and refreshed shortly before it expires, so a
// worker runs for months on a client whose tokens live five minutes.
//
// A key is required unless an endpoint is named, and the asymmetry is deliberate:
// pointing at a provider's public endpoint with no credential is certainly a
// misconfiguration, while a self-hosted or in-cluster endpoint may legitimately be
// open. That is temis's reasoning about its optional token, applied the other way
// round.
func agentModelsFromEnv(env func(string) string) (map[string]agent.Model, []string, error) {
	names := splitAndTrim(env(agentEnvPrefix + "CONNECTORS"))
	if len(names) == 0 {
		// Unconfigured, not misconfigured: no models and no error, which the caller
		// reports as a kind this worker does not serve. A worker told to serve agents
		// and holding no model would otherwise poll a queue it can never drain.
		return nil, nil, nil
	}
	models := make(map[string]agent.Model, len(names))
	for _, name := range names {
		key := agentEnvPrefix + envFold(name) + "_"
		var (
			protocol = strings.TrimSpace(env(key + "PROTOCOL"))
			endpoint = strings.TrimSpace(env(key + "ENDPOINT"))
			apiKey   = env(key + "API_KEY")
			modelID  = strings.TrimSpace(env(key + "MODEL"))
			auth     = strings.TrimSpace(env(key + "AUTH"))
			answer   = strings.TrimSpace(env(key + "ANSWER_VARIABLE"))
		)
		client, err := agentClientFromEnv(env, key)
		if err != nil {
			return nil, nil, fmt.Errorf("worker: agent model %q: %v", name, err)
		}
		if client != nil && apiKey != "" {
			return nil, nil, fmt.Errorf("worker: agent model %q has both %sAPI_KEY and an OAuth2 client (%sTOKEN_URL); name one",
				name, key, key)
		}
		if client != nil && auth != "" && auth != agent.AuthBearer {
			return nil, nil, fmt.Errorf("worker: agent model %q: an OAuth2 access token is a bearer token; %sAUTH=%q cannot carry it",
				name, key, auth)
		}
		if apiKey == "" && endpoint == "" && client == nil {
			return nil, nil, fmt.Errorf("worker: agent model %q has no credential: set %sAPI_KEY, "+
				"an OAuth2 client (%sTOKEN_URL, %sCLIENT_ID, %sCLIENT_SECRET), "+
				"or %sENDPOINT if that endpoint needs none", name, key, key, key, key, key)
		}
		var tokens oauth2.TokenSource
		if client != nil {
			tokens = client.TokenSource(nil)
		}
		maxTokens, err := agentMaxTokens(env(key + "MAX_TOKENS"))
		if err != nil {
			return nil, nil, fmt.Errorf("worker: agent model %q: %s%v", name, key, err)
		}
		if err := agentAuthScheme(auth); err != nil {
			return nil, nil, fmt.Errorf("worker: agent model %q: %s%v", name, key, err)
		}
		switch protocol {
		case "", agentProtocolMessages:
			models[name] = &agent.HTTPModel{
				Endpoint: endpoint, APIKey: apiKey, Model: modelID,
				MaxTokens: maxTokens, AnswerVariable: answer, Auth: auth,
				Thinking: strings.TrimSpace(env(key + "THINKING")), Tokens: tokens,
			}
		case agentProtocolChatCompletions:
			if modelID == "" {
				// There is no default here on purpose: which model an account may use
				// is not something Atlas can know, and a guess would surface as a 404
				// on the first round of a running process rather than at startup.
				return nil, nil, fmt.Errorf("worker: agent model %q speaks %s and names no model: set %sMODEL",
					name, agentProtocolChatCompletions, key)
			}
			models[name] = &agent.ChatCompletionsModel{
				Endpoint: endpoint, APIKey: apiKey, Model: modelID,
				MaxTokens: maxTokens, AnswerVariable: answer, Auth: auth, Tokens: tokens,
			}
		default:
			return nil, nil, fmt.Errorf("worker: agent model %q speaks unknown protocol %q: use %q or %q",
				name, protocol, agentProtocolMessages, agentProtocolChatCompletions)
		}
	}
	return models, names, nil
}

// agentClientFromEnv reads an OAuth2 client from _TOKEN_URL, _CLIENT_ID, _CLIENT_SECRET
// and _SCOPE. None of them set is no client; some of them set is a client half
// configured, which is refused here rather than discovered as a 401 mid-run.
func agentClientFromEnv(env func(string) string, key string) (*agent.ClientCredentials, error) {
	c := agent.ClientCredentials{
		TokenURL:     strings.TrimSpace(env(key + "TOKEN_URL")),
		ClientID:     strings.TrimSpace(env(key + "CLIENT_ID")),
		ClientSecret: strings.TrimSpace(env(key + "CLIENT_SECRET")),
		Scope:        strings.TrimSpace(env(key + "SCOPE")),
	}
	if c.TokenURL == "" && c.ClientID == "" && c.ClientSecret == "" {
		if c.Scope != "" {
			return nil, fmt.Errorf("%sSCOPE is set without an OAuth2 client; set %sTOKEN_URL, %sCLIENT_ID and %sCLIENT_SECRET",
				key, key, key, key)
		}
		return nil, nil
	}
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s (set %sTOKEN_URL, %sCLIENT_ID and %sCLIENT_SECRET)", err, key, key, key)
	}
	return &c, nil
}

func agentMaxTokens(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("MAX_TOKENS is %q, want a positive whole number", raw)
	}
	return n, nil
}

func agentAuthScheme(auth string) error {
	switch auth {
	case "", agent.AuthAPIKey, agent.AuthBearer:
		return nil
	}
	return fmt.Errorf("AUTH is %q, want %q or %q", auth, agent.AuthAPIKey, agent.AuthBearer)
}

// RunAgentRound decides one round of an agent-driven ad-hoc subprocess and reports the
// choice back as an [Outcome] (ADR-0253/ADR-0254).
//
// It is the second runner that completes with more than variables, and for a reason of
// the same shape as the first: a round's answer is usually a *choice of activities*,
// which variables cannot express. What it reports is an account, not a decision the
// engine takes on trust — the container is read from the lease, and every tool name is
// resolved against that container's compiled index before anything is activated. A
// worker cannot widen an agent's reach.
//
// It is exported for the same reason RunMailJob is: the environment is only the default
// place a worker's models come from, and a caller embedding this package may build them
// its own way.
func RunAgentRound(ctx context.Context, j Job, models map[string]agent.Model) (Outcome, error) {
	if j.Connector == nil {
		return Outcome{}, fmt.Errorf("agent: the job carried no resolved round; is this server resolving agent containers?")
	}
	round, err := agent.RoundFromPayload(j.Connector.Fields)
	if err != nil {
		return Outcome{}, err
	}
	m, err := agentModelFor(round.Connector, round.Model, models)
	if err != nil {
		return Outcome{}, err
	}
	decision, took, err := decideWithin(ctx, m, round.Request)
	if err != nil {
		return Outcome{}, err
	}
	out := Outcome{AgentRun: agentRunReport(decision.Call, took)}
	// What this round was told of the process, said back so the next one is told only
	// what has changed since.
	out.AgentRun.Context = round.Context
	for _, call := range decision.ToolCalls {
		rep := ToolCallReport{Tool: call.Tool, CallId: call.CallId}
		if len(call.Arguments) > 0 {
			rep.Arguments = make(map[string]any, len(call.Arguments))
			for _, v := range call.Arguments {
				rep.Arguments[v.Name] = variableValue(v)
			}
		}
		out.ToolCalls = append(out.ToolCalls, rep)
	}
	if len(decision.Outputs) > 0 {
		out.Variables = make(map[string]any, len(decision.Outputs))
		for _, v := range decision.Outputs {
			out.Variables[v.Name] = variableValue(v)
		}
	}
	return out, nil
}

// agentModelFor picks the provider a round or task was modelled against, and then the
// language model it named.
//
// A model that names no provider is served by the only one this worker holds, because
// that is unambiguous and it is what a single-provider deployment looks like. With more
// than one it is not, and guessing would send an agent to an endpoint whose reach and
// cost the modeller never chose — so the job fails, naming what this worker actually
// holds.
//
// The language model is the second, finer choice (ADR-0256): naming none runs whatever
// the provider is configured for, which is how a deployment sets a house default. Naming
// one asks an adapter that cannot honour it to say so rather than answer from a model
// nobody chose — a wrong model is a wrong answer, and a wrong answer that looks right is
// the worst thing this package can produce.
func agentModelFor(provider, modelID string, models map[string]agent.Model) (agent.Model, error) {
	if len(models) == 0 {
		return nil, fmt.Errorf("agent: this worker holds no model")
	}
	m, err := agentProviderFor(provider, models)
	if err != nil {
		return nil, err
	}
	if modelID == "" {
		return m, nil
	}
	chooser, ok := m.(agent.ModelChooser)
	if !ok {
		return nil, fmt.Errorf("agent: the model asks for %q, but this worker's %s serves only the model it is configured for",
			modelID, agentProviderName(provider))
	}
	return chooser.ForModel(modelID), nil
}

// agentProviderFor is the first half of that choice: the named provider, or the only one.
func agentProviderFor(name string, models map[string]agent.Model) (agent.Model, error) {
	if name == "" {
		if len(models) == 1 {
			for _, m := range models {
				return m, nil
			}
		}
		return nil, fmt.Errorf("agent: the model names no connector and this worker holds %s",
			agentModelNames(models))
	}
	m, ok := models[name]
	if !ok {
		return nil, fmt.Errorf("agent: this worker holds no model named %q; it holds %s",
			name, agentModelNames(models))
	}
	return m, nil
}

// agentProviderName names the provider in a diagnostic, including the case where the
// model named none and the worker's single one was used.
func agentProviderName(name string) string {
	if name == "" {
		return "only configured connector"
	}
	return "connector " + strconv.Quote(name)
}

// RunAiTask works one ai task: one call to a language model, the answer into the variable
// the model named (ADR-0256).
//
// It shares everything below the question with RunAgentRound — the same provider map, the
// same adapters, the same wire — because a one-shot call is a round offered no tools, and
// an adapter with nothing to call answers in words.
//
// The one thing it does not share is where the answer goes. A round answers into whatever
// variable this worker is configured for; a task answers into the variable the *model*
// named, which is the point of the task. So the single output is renamed here, and a
// decision that came back as a tool call is refused: an ai task offered no tools, and a
// model that called one anyway has answered a question nobody asked.
func RunAiTask(ctx context.Context, j Job, models map[string]agent.Model) (Outcome, error) {
	if j.Connector == nil {
		return Outcome{}, fmt.Errorf("agent: the job carried no resolved ai task; is this server resolving ai tasks?")
	}
	task, err := agent.TaskFromPayload(j.Connector.Fields)
	if err != nil {
		return Outcome{}, err
	}
	m, err := agentModelFor(task.Connector, task.Model, models)
	if err != nil {
		return Outcome{}, err
	}
	decision, took, err := decideWithin(ctx, m, agent.TaskRequest(task))
	if err != nil {
		return Outcome{}, err
	}
	if len(decision.ToolCalls) > 0 {
		return Outcome{}, fmt.Errorf("agent: the model called %d tool(s) for an ai task, which offers none",
			len(decision.ToolCalls))
	}
	if len(decision.Outputs) != 1 {
		// The adapters answer with exactly one output or fail (answerDecision), so this
		// is a broken adapter rather than a bad answer — and renaming the wrong one of
		// several would put text under a name that promises something else.
		return Outcome{}, fmt.Errorf("agent: the model answered with %d values, want exactly one", len(decision.Outputs))
	}
	return Outcome{
		Variables: map[string]any{task.ResultVariable: variableValue(decision.Outputs[0])},
		AgentRun:  agentRunReport(decision.Call, took),
	}, nil
}

// decideWithin puts one request to the model inside the bound its element states, and
// says how long the call took (ADR-0566).
//
// The bound is applied twice on purpose. The adapter gives it to its HTTP client, which
// is what ends a call that has stopped sending; the context carries it too, so an
// adapter that was handed a client of its own — or one that is not HTTP at all — is
// bounded just the same. A call that runs out fails the job like any unreachable model:
// retried while retries remain, then an incident.
func decideWithin(ctx context.Context, m agent.Model, req agent.Request) (agent.Decision, time.Duration, error) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}
	started := time.Now()
	decision, err := m.Decide(ctx, req)
	return decision, time.Since(started), err
}

// agentRunReport is the adapter's account of a call in the shape a completion carries.
func agentRunReport(call agent.Call, took time.Duration) *AgentRunReport {
	return &AgentRunReport{
		Model:            call.Model,
		StopReason:       call.StopReason,
		InputTokens:      call.Usage.InputTokens,
		OutputTokens:     call.Usage.OutputTokens,
		CacheReadTokens:  call.Usage.CacheReadTokens,
		CacheWriteTokens: call.Usage.CacheWriteTokens,
		DurationMs:       uint64(took.Milliseconds()),
		System:           call.System,
		Prompt:           call.Prompt,
		Answer:           call.Answer,
		Wire:             call.Wire,
		Turn:             call.Turn,
		Fresh:            call.Fresh,
	}
}

func agentModelNames(models map[string]agent.Model) string {
	names := make([]string, 0, len(models))
	for name := range models {
		names = append(names, strconv.Quote(name))
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}
