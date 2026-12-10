# ADR-DRAFT: The knowledge engine is on by default

- **Status:** Accepted (2026-12-10, by the programme owner)
- **Implementation:** Landed
- **Date:** 2026-12-10
- **Deciders:** programme owner (pblumer)
- **Amends:** ADR-0590 §1 (activation): the flag's default, and what `--auth=false` does to it

## Context and problem statement

ADR-0590 made the knowledge engine opt-in: `--knowledge` (`ATLAS_KNOWLEDGE`) was off by default, and `--knowledge --auth=false` refused to start. That suited a first slice nobody had run yet. Since then the engine has carried Atlas Graph (ADR-0591), Atlas Graph Query (ADR-0592) and the relationships per element and per activity. An installation that does not know the flag gets none of it.

The owner wants it the other way round: on unless switched off, as `--auth`, `--vault`, `--metrics` and `--catalogue` are.

## Decision drivers

- An installation gets the graph without knowing a flag.
- A development or demo server with `--auth=false` must keep starting without a second flag.
- The engine still never answers without someone to filter for (ADR-0587 §6, baseline F4).
- Switching it off stays one flag, and leaves the store in place.

## Considered options

1. **On by default; with `--auth=false` it stays off unless asked for.** The default gives way to the switch it needs. A server that asks for it explicitly with `--auth=false` is refused, as today.
2. **On by default, and `--auth=false` refuses to start unless `--knowledge=false` is passed too.** Every `--auth=false` start would need a second flag.
3. **Leave it opt-in.**

## Decision outcome

Chosen: **option 1.**

- `--knowledge` and `ATLAS_KNOWLEDGE` default to true; `--knowledge=false` or `ATLAS_KNOWLEDGE=false` switches the engine off. The environment value is still read strictly.
- **With `--auth=false`:**
  - if the switch was left at its default, the engine is off and the server starts;
  - if somebody chose it, on the command line or in `ATLAS_KNOWLEDGE`, and chose on, the start is refused with the one-line message ADR-0590 gave it.
- `api.New` is unchanged: `WithKnowledge` stays an option an embedder passes, and with authentication off it still returns `ErrKnowledgeWithoutAuth`.
- The stdio MCP adapter still reads a server that does not say `knowledge` as one without the engine: such a server is older than it.

### Consequences

- **Positive:** every installation with authentication gets Atlas Graph and the query language; no flag to learn.
- **Negative / trade-offs accepted:**
  - On the first start after the upgrade a server creates `<data-dir>/knowledge/`, deploys the verification system process and builds the index in the background. At about 1,000 nodes that build is milliseconds; at a million nodes it was measured at seconds (ADR-0588 As built).
  - A server with `--auth=false` silently runs without the engine. The Atlas Graph page names both switches.

## Links

- amends ADR-0590 §1; relates to ADR-0587 §6 (no answers without authentication), ADR-0591, ADR-0592
