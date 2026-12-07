# ADR-DRAFT: An agent Worker may hold an OAuth2 client instead of an API key

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-07
- **Deciders:** maintainer review of the pull request that carries this record
- **Open question:** whether a gateway that rejects a token before its stated expiry (revocation, clock skew beyond the 60-second refresh margin) needs a forced refresh on 401 rather than the job retry that follows today; and whether KOBY's deployments of DeepSeek accept the `tools` field, which an agent container needs and an ai task does not.
- **Question checked:** 2026-12

## Context and problem statement

An agent Worker (ADR-0254/0255) authenticates to its model endpoint with one static
credential: `ATLAS_AGENT_<NAME>_API_KEY`, or the Console record's vault secret, sent as
`x-api-key` or `Authorization: Bearer` on every call.

Some gateways do not issue keys. KOBY's AI Gateway (`models.koby.admin.ch`) issues
**API clients** — a client id and secret — which an application exchanges at a Keycloak
token endpoint for an access token by the OAuth2 client-credentials grant. The token
lives five minutes by default and at most 24 hours. A token pasted in as a key works
until it expires and then fails every round with a 401 that no retry cures. The same
shape is common in front of self-hosted models behind Entra ID or any other identity
provider.

## Decision drivers

- A worker must run for months on a credential whose tokens live minutes.
- No second configuration surface and no new Console form: an agent Worker's credential
  stays one vault secret, as ADR-0255 made it.
- Reuse the token machinery `connector/oauth2` already shares between mail, SharePoint,
  Entra and Exchange — one cache, one refresh rule.
- A misconfiguration is found at startup, not on the first round of a running process.

## Considered options

1. **An OAuth2 client as an alternative credential**, carried by the same vault secret as a
   JSON bundle, or by four worker variables.
2. A token-refreshing proxy in front of the gateway, operated beside Atlas.
3. A long token lifetime and a periodic worker restart with a fresh token.

## Decision outcome

Chosen option: **1**, because it is the only one that needs nothing outside Atlas and
nothing an operator has to remember.

- Both adapters (`HTTPModel`, `ChatCompletionsModel`) take an optional
  `Tokens oauth2.TokenSource`. When set, every call presents a token from it as a bearer;
  it is cached and refreshed 60 seconds before expiry (`oauth2.ExpirySkew`). A scheme other
  than bearer, or an API key beside a client, is refused as contradictory.
- An external worker reads `ATLAS_AGENT_<NAME>_TOKEN_URL`, `_CLIENT_ID`, `_CLIENT_SECRET`
  and optional `_SCOPE`. Some but not all of the three is refused at startup.
- A Console record keeps its single vault secret. A secret beginning with `{` is read as
  `{"tokenUrl","clientId","clientSecret","scope"}`; anything else is a key, so every record
  written before this reads as it did. The supervisor renders a bundle as the four
  variables; a bundle that does not parse is not handed over at all, because sending it as
  a key would put the client secret into a bearer header.
- `oauth2.ClientCredentials` no longer sends an empty `scope`: Keycloak grants a client's
  default scopes when none is named.

### Consequences

- **Positive:** KOBY and any other client-credentials gateway work for agent containers,
  ai tasks and form generation, with the credential rotated in one place.
- **Negative / trade-offs accepted:** a token rejected before its stated expiry fails the
  round; the job's retry then reuses the cached token until the refresh margin. Form
  generation dials a new source per request and so exchanges a token per generation.
- **Follow-ups / risks to watch:** the open question above. The Console form still labels
  the secret "API key"; the handbook card should mention the bundle once the setup has been
  walked at KOBY.

## Pros and cons of the options

### Option 2 — proxy
- Good: no change to Atlas.
- Bad: a second service to run, secure and monitor; the client secret leaves Atlas's vault.

### Option 3 — restart
- Good: no change to Atlas.
- Bad: a 24-hour ceiling, rounds failing around each rotation, and a credential in a cron job.

## As built

`connector/agent/credential.go` (`ClientCredentials`, `ParseCredential`),
`connector/agent/provider.go` (`presentCredential`), `worker/agentconnector.go`
(`agentClientFromEnv`), `api/superviseenv.go` (`agentWorkerEnv`) and
`api/formgeneration.go` (`dialAgentWorker`). Setup for KOBY:
[`docs/integrations/koby-ai-gateway.md`](../integrations/koby-ai-gateway.md).

## Links

- extends ADR-0254, ADR-0255 (agent Worker configuration)
- reuses the token cache of ADR-0093 / ADR-0141 (`connector/oauth2`)
- relates to ADR-draft-mcp-chat-host, which reads the same configuration
