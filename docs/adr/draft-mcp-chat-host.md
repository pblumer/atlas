# ADR-DRAFT: `atlas mcp-chat` — a minimal MCP host for OpenAI-compatible gateways

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-07
- **Deciders:** maintainer review of the pull request that carries this record
- **Open question:** whether Atlas's MCP server should annotate its tools with `readOnlyHint`, so the host need not infer reads from tool names; and whether a model behind KOBY's gateway handles a tool list of the default size reliably.
- **Question checked:** 2026-12

## Context and problem statement

Atlas serves MCP (ADR-0016) at `/mcp` and over stdio. Using it needs an **MCP host**: a
program that holds the conversation, declares the server's tools to a model, runs the
calls the model asks for and returns the results. A model gateway is not a host — KOBY's
AI Gateway, vLLM and llama.cpp serve a model and nothing else.

Off-the-shelf hosts exist, but those that accept an OpenAI-compatible endpoint generally
take a static key. A gateway whose tokens come from an OAuth2 client-credentials grant
and expire in five minutes (ADR-draft-agent-worker-oauth-client-credentials) is outside
what they support.

## Decision drivers

- A person must be able to operate Atlas in natural language through a gateway their
  organisation provides, KOBY in particular.
- One model configuration for processes and for people: the same variables, one secret.
- A model must not be able to change or delete anything the person did not allow.
- No SDK in the binary (ADR-0117); the Chat-Completions wire is a few JSON shapes.

## Considered options

1. A host subcommand in the Atlas binary, reading the agent Worker's variables.
2. Documentation only, pointing at third-party hosts and a token proxy.
3. Running the conversation as an agent container in a process.

## Decision outcome

Chosen option: **1**.

- `internal/mcphost` lists the server's tools with the existing MCP client
  (`connector/mcptool`), declares them as Chat-Completions functions, and loops — model
  call, tool calls, results back under each call's id — until the model answers in words
  or `--max-rounds` is reached. Failures of a tool are told to the model, not returned.
- `atlas mcp-chat --agent <NAME>` reads `ATLAS_AGENT_<NAME>_*`; only
  `PROTOCOL=chat-completions` is accepted. It connects to `<server>/mcp` with `--token`.
- **Offered:** by default only a read-only set (`atlas_list_*`, `atlas_get_*`,
  `atlas_search_*`, `atlas_info`, `atlas_stats`, `atlas_*_summary`,
  `atlas_runtime_health`, `atlas_storage`). `--tools` names others by pattern; a
  pattern that matches nothing is an error. A tool the model names but was not offered
  does not run.
- **Confirmed:** a tool not known to be read-only — by the server's `readOnlyHint`, else
  by its name — is put to the person before it runs, unless `--yes`.

Option 3 was rejected because an agent container is a durable, recorded loop over BPMN
activities, not an interactive session; every question would become an instance.

### Consequences

- **Positive:** a person can query and, when allowed, operate Atlas through KOBY or any
  OpenAI-compatible gateway with the configuration the agent Worker already has.
- **Negative / trade-offs accepted:** a second, smaller Chat-Completions client beside
  the agent adapter, because that adapter is shaped around a process round. The session is
  not recorded anywhere; Atlas's own audit sees only the API calls under the token used.
- **Follow-ups / risks to watch:** the open questions above. The token given with
  `--token` decides what the model can reach; an API token restricted to the `mcp` scope and
  read scopes is the recommended setup.

## As built

`internal/mcphost` (`New`, `Ask`, `ModelFromEnv`) and `cmd/atlas/mcpchat.go`. Setup:
[`docs/integrations/koby-ai-gateway.md`](../integrations/koby-ai-gateway.md).

## Links

- relates to ADR-0016 (MCP server), ADR-0568 (MCP client `connector/mcptool`)
- relates to ADR-draft-agent-worker-oauth-client-credentials
