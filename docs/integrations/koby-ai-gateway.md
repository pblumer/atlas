# KOBY AI Gateway

How to use a model on KOBY's AI Gateway (`models.koby.admin.ch`) from Atlas:

- **A — inside processes:** agent containers, ai tasks and form generation ask the model
  through an agent Worker ([ADR-draft-agent-worker-oauth-client-credentials](../adr/draft-agent-worker-oauth-client-credentials.md)).
- **B — operating Atlas:** `atlas mcp-chat` lets the model answer questions about, and
  when allowed act on, an Atlas server through its MCP tools
  ([ADR-draft-mcp-chat-host](../adr/draft-mcp-chat-host.md)).

Both read the same configuration. Not verified against KOBY itself: the steps follow
KOBY's published API-client guide; whether a given model deployment accepts the `tools`
field is not known (see the ADRs' open questions) and must be checked first.

## What KOBY provides

- An **API client** created in KOBY Manager for an API project: client id and client
  secret. The secret is shown once.
- A Keycloak token endpoint:
  `https://auth.koby.admin.ch/realms/<realm>/protocol/openid-connect/token`.
- One base URL per model, e.g.
  `https://models.koby.admin.ch/ai-model/deepseek-v4-1-flash-1017`. Atlas needs the
  Chat-Completions URL: base URL + `/v1/chat/completions`.
- An API client is valid for one KOBY environment only.

## Step 1 — check the model

Run from a host that can reach KOBY. The secret is read from the environment, never typed
on the command line:

```bash
TOKEN=$(curl -s -X POST "$KOBY_TOKEN_URL" \
  --data-urlencode grant_type=client_credentials \
  --data-urlencode client_id="$KOBY_CLIENT_ID" \
  --data-urlencode client_secret="$KOBY_CLIENT_SECRET" | jq -r .access_token)
```

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  https://models.koby.admin.ch/ai-model/deepseek-v4-1-flash-1017/v1/models | jq -r '.data[].id'
```

The second command prints the **model id**. It can differ from the path. Then check
tool calling, which both A (agent containers) and B need:

```bash
curl -s -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  https://models.koby.admin.ch/ai-model/deepseek-v4-1-flash-1017/v1/chat/completions \
  -d '{"model":"<model-id>","messages":[{"role":"user","content":"What time is it in Bern?"}],
       "tools":[{"type":"function","function":{"name":"clock","description":"current time",
       "parameters":{"type":"object","properties":{}}}}]}' | jq '.choices[0].message'
```

An answer with `tool_calls` means tool calling works. A 400 that mentions tools means it
is not enabled for that deployment: ai tasks (no tools) still work, while agent
containers and `atlas mcp-chat` do not.

## Step 2 — configure the agent Worker

### In the Console (supervised worker)

1. Store the client as one vault secret, as JSON:

   ```json
   {"tokenUrl":"https://auth.koby.admin.ch/realms/<realm>/protocol/openid-connect/token",
    "clientId":"<client-id>","clientSecret":"<client-secret>"}
   ```

   `scope` may be added; KOBY needs none.
2. Create an AI Worker: protocol **chat-completions**, endpoint
   `https://models.koby.admin.ch/ai-model/deepseek-v4-1-flash-1017/v1/chat/completions`,
   the model id from step 1, and the vault secret as credential.

A secret starting with `{` is read as an OAuth2 client. A bundle that cannot be read is
not handed to the worker at all, and the server log says why.

### As environment variables (external worker, and `atlas mcp-chat`)

```bash
export ATLAS_AGENT_CONNECTORS=koby
export ATLAS_AGENT_KOBY_PROTOCOL=chat-completions
export ATLAS_AGENT_KOBY_ENDPOINT=https://models.koby.admin.ch/ai-model/deepseek-v4-1-flash-1017/v1/chat/completions
export ATLAS_AGENT_KOBY_MODEL=<model-id>
export ATLAS_AGENT_KOBY_TOKEN_URL=https://auth.koby.admin.ch/realms/<realm>/protocol/openid-connect/token
export ATLAS_AGENT_KOBY_CLIENT_ID=<client-id>
export ATLAS_AGENT_KOBY_CLIENT_SECRET=<client-secret>
```

Read the secret from a vault or secret manager rather than writing it into a shell
profile. Tokens are fetched when first needed and renewed 60 seconds before they expire.
A process model then names the Worker with `connector="koby"`.

## Step 3 — operate Atlas through the model (`atlas mcp-chat`)

With the variables above set, and an Atlas API token in `ATLAS_TOKEN`:

```bash
atlas mcp-chat --server https://atlas.example.ch --agent koby
```

```bash
atlas mcp-chat --agent koby --prompt "Which processes have open incidents?"
```

- By default only read tools are offered (`atlas_list_*`, `atlas_get_*`,
  `atlas_search_*`, `atlas_info`, `atlas_stats`, `atlas_*_summary`,
  `atlas_runtime_health`, `atlas_storage`).
- `--tools atlas_list_*,atlas_cancel_instance` offers more. Each call of a tool that may
  write is confirmed on the terminal (`[y/N]`) unless `--yes` is given.
- The Atlas token decides what the model can reach at all. Use an API token with the
  `mcp` scope plus read scopes, not an administrator's session.
- `--tls-ca` adds an internal CA for the Atlas server and the gateway.

## Errors

| Message | Cause |
|---|---|
| `obtain an access token: … returned HTTP 401` | wrong client id/secret, or a client from another KOBY environment |
| `model endpoint returned 401` | token not accepted by the gateway; check the environment |
| `model endpoint returned 403` | the model is not enabled for this API client |
| `model endpoint returned 404` | wrong path or model id; check `GET …/v1/models` |
| `model endpoint returned 400 … tools` | tool calling not enabled for the deployment |
| `PROTOCOL is ""; this host speaks only chat-completions` | `atlas mcp-chat` needs `ATLAS_AGENT_<NAME>_PROTOCOL=chat-completions` |

## Data protection

Every round sends the process variables and tool results it involves to the gateway, and
`atlas mcp-chat` sends whatever the offered tools return. Decide which data
classification may go to the gateway before connecting productive processes.
