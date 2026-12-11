# The knowledge engine

The knowledge engine records what people and agents know about an installation that its models do not say, such as:
- which policy governs which process or capability
- where a statement came from, and who wrote it
- whether a person has verified it

It answers questions that walk the processes, applications, capabilities, workers and decisions Atlas already holds, together with those statements. Every answer is filtered by who asks.

It is the first slice of the AKE programme ([ADR-0590](adr/0590-knowledge-engine-first-slice.md)). The design is in:
- [ADR-0586](adr/0586-knowledge-assertion-model.md): statements
- [ADR-0587](adr/0587-knowledge-engine-security.md): security, verification, erasure and retention
- [ADR-0588](adr/0588-knowledge-store-formats.md): storage
- [ADR-0589](adr/0589-knowledge-query-model.md): queries

## Turning it on and off

It is on by default. Start the server with `--knowledge=false`, or set `ATLAS_KNOWLEDGE=false`, to run without it.
- **It needs authentication.** With `--auth=false` it stays off, because every answer depends on who asks. Asking for it then, with `--knowledge` or `ATLAS_KNOWLEDGE=true`, does not start.
- **What it adds:** the store in `<data-dir>/knowledge/`, the routes under `/api/v1/knowledge/` and the MCP tools. Switched off, none of these exist; a store left from before stays in place.
- **At start** the index is built in the background. Until it is ready, the routes answer `503 knowledge_index_building`.

Then an administrator creates a group named **`knowledge-verifiers`** and adds the people who verify statements. Proposals wait for them.

[install.md](install.md) lists every setting: `--knowledge`, `--knowledge-proposal-quota` and `--knowledge-retention`.

## Statements

A statement says one thing about one subject:
- **An edge:** `policy:… governs process:orders/Approve`.
- **A value:** `policy:… label "Four eyes"`.

The vocabulary (`GET /api/v1/knowledge/ontology`) declares:
- which predicates exist
- between which kinds of node
- with which value types
- how many values a subject may have

Anything it does not declare is refused with `422`. An administrator can extend the vocabulary; a second administrator must verify the extension before it applies.

**Where a statement is filed.** Each statement is filed into a container: an application (`application:<key>`), or the writer's own ungrouped space. A person sees a statement only when they may see its container and both of its ends, by the same sharing rules as the rest of Atlas.

**What the server sets.** The server sets who wrote a statement, for whom, and how. A payload that tries to set its own provenance is refused (`422 forged_provenance`) and logged.

## Writing knowledge

| Who | How | The statement is |
| --- | --- | --- |
| A modeler | `POST /api/v1/knowledge/assertions` | *asserted*. They need edit rights on the container |
| An administrator | `POST /api/v1/knowledge/imports`, a JSON Lines file, one statement per line with an `item` id | *imported*, with the file as its source. Importing the same file again writes nothing. Long `text` goes to the document store |
| Any signed-in person, or an agent acting for them | `POST /api/v1/knowledge/proposals`, or the MCP tool `atlas_knowledge_propose` | *hypothesized* and *unverified*. It counts against the person's hourly quota |

**Replacing a statement.** A statement is never edited. To change it, write a new one with `"supersedes": "<id>"`. The old one stays in the chain.

**Single-valued predicates.** A predicate that allows one value, such as `label`, refuses a second value unless the new one supersedes the first.

## Verification

Every proposal starts the system process **`atlas-knowledge-verification`**. Its task goes to the vocabulary's candidate group for the predicate, `knowledge-verifiers` for the built-in ones.

**Deciding.** The person who completes the task decides one of:
- **verified**: the statement becomes a fact
- **rejected**: it stays in history and is never shown as a fact or walked
- **disputed**: it stays and is walked, marked as disputed

**Who may not decide.** The author of a statement may not verify it, and neither may the person an agent proposed it for. Nor may anyone who cannot see it. Such a completion fails the process with a BPMN error instead of passing silently.

**Where it shows.** The decision, the decider and the process instance appear on the statement's read (`GET /api/v1/knowledge/assertions/{id}`, under `verifications`).

## Asking questions

**A query.** `POST /api/v1/knowledge/query` walks from one or more start nodes along typed steps:

```json
{"start": ["process:orders/Approve"],
 "steps": [{"edges": ["governs"], "direction": "in", "depth": 1}],
 "verification": "verifiedOnly"}
```

- **The default mode** walks verified statements, and marks unverified and disputed ones.
- **`verifiedOnly`** walks facts only.
- **`validAt`** asks about another time.

**What you cannot see.** Nodes you may not see become placeholders, or stop the walk. A start you may not see reads as unknown (`404`), so its existence is not revealed. Counts never include what is hidden.

**Size limits.** A walk that reaches the visit cap or the deadline answers with what it has, and marks it partial. A query that is too large from the start is refused with `422 query_too_large`.

**Other reads.**
- `GET /api/v1/knowledge/search?q=` finds nodes by name.
- `POST /api/v1/knowledge/projection` draws the whole estate at one altitude: every node of the `layers` you ask for (`derived`, `modeled`, `asserted`), optionally narrowed to some `kinds` or `applications`, with the edges between them. Nodes you may not see are left out and not counted. Above 400 nodes it answers clusters instead: one per application with its nodes by kind, the edges between them counted, and `linked`, every worker, decision, capability or policy with the applications it is joined to. With `"observed": true` each application's live and completed instances and incidents are summed over its processes. Narrow it by applications or kinds to see the nodes.
- Add `"observed": true` to a query or a projection, and the answer carries the starmap's numbers for what it holds. For each process: how many instances are live and completed, its incidents and severity. For each worker: whether it can do work. For each calls and uses edge: how often it was taken since its process was deployed.
- `GET /api/v1/knowledge/assertions/{id}` shows a statement with its source, its chain and its verification history.

**Atlas Graph.** With the engine on, Panorama has an "Atlas Graph" entry (`#/graph`) that draws this projection: each application a region, the layers switched on and off above it, and the observed numbers on request. Point at a node to light its neighbours, click it for its details. Above 400 nodes it draws a map of the applications and how they hang together, with a list to switch to; open one to draw it. Switch it from **Estate** to **Query** to ask in [Atlas Graph Query](knowledge-query-language.md#asking-in-the-console): the answer is drawn as a graph you explore one node at a time, or shown as a table.

**Atlas Graph Query.** `POST /api/v1/knowledge/cypher` answers questions in a read-only, Cypher-like language: patterns, `OPTIONAL MATCH`, `EXISTS`, `WITH`, aggregation, `ORDER BY` and `LIMIT`, over the graph as you may see it. `GET /api/v1/knowledge/schema` lists its vocabulary. The language, its answers and its limits are on [knowledge-query-language.md](knowledge-query-language.md).

**Agents** use the same routes through the MCP tools `atlas_knowledge_query`, `atlas_knowledge_projection`, `atlas_knowledge_cypher`, `atlas_knowledge_schema`, `atlas_knowledge_search`, `atlas_knowledge_read`, `atlas_knowledge_ontology` and `atlas_knowledge_propose`. An agent reads as its person, and it can only propose.

## Personal data, erasure and retention

**Personal data.** A predicate declared as personal data in a vocabulary extension is enciphered under the person's key in the vault. Each statement of it names the person in `dataSubject`.

**Erasure.** `DELETE /api/v1/personal-data/{subject}` destroys that key. The statement then reads `erased: true`, leaves the index, and is purged from the store's files.

**Retention.**
- **Default:** every statement is kept.
- **What `--knowledge-retention` does:** it sets, per kind (`policy`, `source`, `assertion`), how long a superseded or rejected statement is kept, for example `source=8760h`.
- **After that time,** its content is purged and a tombstone stays. The tombstone keeps who wrote it, when, about what, what replaced it and its verification history. It reads `purged: true`.
- **Live statements** are never purged.

## Audit

Every query, search and read writes one line to the security audit log, and so does every refusal. A refusal is forged provenance, a quota hit, an undeclared predicate or a failed separation of duties. The line says who asked and how large the answer was; it never contains what the statements say.

## Measured

These measurements are from an i7-13700H, as recorded in the ADRs:

| What | Result |
| --- | --- |
| A query at 10⁵ nodes, with the real authorization adapters | p99 at most 16 ms |
| A query at 10⁶ nodes and 5,000 applications | p99 38–54 ms |
| An index rebuild at start | 0.45 s at 10⁵ nodes, 6.7 s at 10⁶ |
| Writes, with fsync, on NVMe | 280/s with one writer, 7,188/s with 64 concurrent writers |
