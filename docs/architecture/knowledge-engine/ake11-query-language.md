# AKE11 — a graph query language: a read-only openCypher subset

Programme [AKE](../../planning/knowledge-engine-program.md), slice AKE11. It depends on AKE5 ([ADR-0589](../../adr/0589-knowledge-query-model.md)) and AKE10 ([ADR-0590](../../adr/0590-knowledge-engine-first-slice.md)), both complete.

**Why now.** ADR-0420 and ADR-0589 left one question open: is the structured query enough, or does the graph need a textual language on top of it? ADR-0420 said the answer depends on the questions people actually bring to the graph. On 2026-12-10 the programme owner brought them. They want to ask the graph concrete questions in a language like Cypher, because it states graph questions simply, where SQL does not. That answers the open question with "yes".

This document was approved by the owner on 2026-12-10, with all six recommendations of §9 accepted. It covers the **server part**: the language, its semantics and its surfaces. The console in the Atlas Graph view is a later part with its own approval, and its mockups come first (§8).

It is a plan, not an implementation:
- **What approval authorizes.** The pull requests in §7, in their order, one at a time.
- **The decisions.** Decisions no accepted record covers yet are recorded in [ADR-0592](../../adr/0592-knowledge-query-language.md).
- **The questions.** §9 lists them for the owner.

**Records this slice implements or amends:**
- **ADR-0420 §6:** the open question, answered. The structured form already is the `MATCH` subset of openCypher written as data, so the text compiles into the same plan, and there is one engine with two syntaxes.
- **ADR-0589:** the query model, extended from a walk to patterns, and its bounds.
- **[ADR-0587](../../adr/0587-knowledge-engine-security.md):** visibility, audit, and literals as content.
- **The closed draft of PR #911**, a Panorama graph query v1 over the starmap's graph. It is prior art for the profile, its limits and the rule that authorization comes before evaluation. It was not merged, and this slice does not reuse its code. It reads the knowledge engine, not the mesh.

## 1. What the structured query cannot ask

The structured query (ADR-0589) walks from start nodes along typed steps. It answers the six use cases of AKE5:
- impact
- dependencies
- governance scope
- governance as of a date
- provenance
- search

The questions people bring to a graph are wider than a walk. For example:

| Question | What it needs that the walk does not have |
| --- | --- |
| Which workers are used by more than three applications? | A pattern with a join, and aggregation (`WITH … count(DISTINCT …)`) |
| Which capabilities does nothing realize? | Negation (`NOT EXISTS`) |
| Which processes does a verified policy govern, that use a critical worker? | A pattern with two branches, filters on edge properties, and observed properties |
| Which policies govern processes in more than one application? | A join over two paths, and aggregation |
| Which call chains are longer than five? | A variable-length path returned as a path |
| Which unverified statements about my applications are oldest? | A scan without a start, filters, and `ORDER BY` with `LIMIT` |

A Cypher pattern states each of these in one or two lines. A walk states none of them.

## 2. The boundary of this slice

**The language: Atlas Graph Query, an openCypher subset, read-only.**
- **Its syntax** follows openCypher, so that what people know from Neo4j works as written.
- **No conformance claim.** It does not claim conformance to openCypher or ISO GQL. A feature outside the subset is refused with a message that names it.

| In the subset | Notes |
| --- | --- |
| `MATCH`, several comma-separated patterns, several `MATCH` clauses | Node patterns `(v:kind {prop: value})`. Relationships `-[r:kind]->`, `<-[…]-` and `-[…]-`, with alternatives `:a\|b` |
| Variable-length relationships `*min..max` | `max` at most 16 (ADR-0589's `MaxDepth`). An unbounded `*` is refused |
| Path variables `p = (…)-[…]->(…)`, `length(p)`, `nodes(p)`, `relationships(p)` | |
| `WHERE` | `=`, `<>`, `<`, `<=`, `>`, `>=`, `IN`, `STARTS WITH`, `ENDS WITH`, `CONTAINS`, `IS [NOT] NULL`, `AND`, `OR`, `NOT`, and pattern predicates `EXISTS { … }` / `NOT EXISTS { … }` |
| `OPTIONAL MATCH` | |
| `WITH`, `RETURN`, `DISTINCT`, `ORDER BY`, `SKIP`, `LIMIT` | |
| Aggregation | `count`, `count(DISTINCT …)`, `collect` (bounded), `min`, `max`, `sum`, `avg` |
| Parameters `$name` | Values travel beside the text, never spliced into it |
| Properties | Nodes: `id`, `kind`, `name`, `state`, `layer`, `application`. Relationships: `kind`, `layer`, `verification`, `provenance`, `validFrom`, `validTo`, `statement`, and since ADR-draft-knowledge-edges-per-element `element` and `elementType` on `calls` and `uses`. Observed properties: `live`, `completed`, `severity` on nodes and `taken` on relationships, once AKE7 PR 2 has them and the request asks for them |

**Out of this slice:**
- **Every write:** `CREATE`, `MERGE`, `SET`, `DELETE`, `REMOVE`, `FOREACH`. Statements are written through assert and propose, with provenance and verification (ADR-0587 §4). A language that wrote would bypass both.
- **`CALL` and procedures, `LOAD CSV`, `UNWIND`, `UNION`, subqueries beyond `EXISTS`, list comprehensions, map projections, user functions.**
- **Shortest paths** (`shortestPath`, `allShortestPaths`). A later part may add them, once the bounded executor shows what they cost (§8).
- **Queries across installations.** That is the estate of ADR-0402, and AKE3.
- **The console in the Atlas Graph view** (§8, part B).

## 3. The semantics: the graph as you may see it

This is the decision the slice stands on. It is the same rule the projection follows (ADR-0591 §1), and the rule PR #911's draft put first: **authorization comes before evaluation.**

- **What a query is evaluated over.** The subgraph the caller may see: the nodes they may see, and the edges whose ends and statement they may see and that pass the verification mode and `validAt`. Nothing else exists for the query.
- **No placeholders.**
  - Unlike a walk, a pattern answer has no `restricted` placeholders.
  - A pattern that would continue through a hidden node does not match, exactly as if the node were not there.
- **Why counts and negations are safe.** `count`, `NOT EXISTS` and `OPTIONAL MATCH` therefore answer for the visible subgraph, and cannot be used to infer what is hidden. A capability realized only by a hidden process shows up as unrealized. That is true of the caller's view, and it reveals nothing.
- **How it runs.** The executor does not build the visible subgraph first. It decides lazily, in batches per expansion like the walk, every node and statement it is about to use. A test proves the two give the same answer (§6).
- **Literals are content.** A literal value in an answer is marked as content, as in every knowledge read (ADR-0587 T7).

**Residual: timing.** The time a query takes depends on the whole graph, hidden parts included. Its answers do not. The same residual holds for the walk and the projection, and §10 records it.

## 4. The engine: one plan, two syntaxes

ADR-0420 §6 asks for one engine with two syntaxes. ADR-0589's walk is a special case of a pattern: a start, then typed steps with direction and depth. This slice therefore makes the **pattern plan** the engine's plan.

- **The operators.** A logical plan of:
  - node scans: by id, by name through the postings, or by kind
  - expansion: one hop or variable length, over the CSR with edge-kind masks
  - filters
  - hash joins on shared variables, and semi- and anti-joins for `EXISTS` and `NOT EXISTS`
  - aggregation, sorting, `SKIP` and `LIMIT`
- **Where the text goes.** The text compiles into this plan in `api/knowledge/cypher`:
  - a lexer and a parser (recursive descent, by hand, with no generated code and no new dependency)
  - an AST
  - name resolution against the catalogue, which refuses an undeclared kind or property
- **Where the plan runs.** `api/knowledge/query` executes it on one pinned view of the index.
- **The JSON walk** compiles into the same plan, in a later PR of this slice (§7, PR 5), once a differential test shows the two give the same answers on random estates. Until then the walk keeps its own executor, which is measured and accepted. Its stop placeholders stay a property of the walk syntax: the walk shows where it stopped, and a pattern does not.

**Bounds** (ADR-0589 §3, extended):
- **The visit cap.** It counts every node a scan decides and every edge an expansion follows. The installation's ceiling applies, 10,000 by default.
- **A scan cap** for scans without a start (`MATCH (c:capability)`). It is a separate ceiling, 100,000 decided nodes by default, because a scan decides a whole kind, as a projection does.
- **A row cap** on intermediate rows (100,000), and a result cap on returned rows (1,000).
- **The deadline:** 1 s by default, as for the walk.
- **The answer at a bound.**
  - A plain `MATCH … RETURN` answers what it has and marks it partial.
  - A query with aggregation, `ORDER BY`, `NOT EXISTS` or `OPTIONAL MATCH` is refused instead, with 422 `query_too_large` naming the bound. A partial count or a partial "nothing" would read as a fact (§9 Q4).

**Package plan, with a scale-out assessment.**
- **Imports.** `api/knowledge/cypher` imports `api/graphmodel` and `api/knowledge/query`, and nothing of `api`, `engine` or `state` (ADR-0590).
- **Off the run loop.** Execution runs off the run loop, on a pin, and never touches the hot path (I3).
- **Distribution (AKE3).** The plan's operators are partitionable: scans and expansions per partition, joins and aggregations at the coordinator. Nothing in this slice assumes one node beyond the pin it reads.

## 5. The surfaces

- **`POST /api/v1/knowledge/cypher`.**
  - **Request:** `{"query": "…", "parameters": {…}, "validAt": …, "verification": …, "observed": false}`.
  - **Answer:** `columns`, `rows`, `partial` with the bound that ended it, and `indexBuiltAt`. When the rows hold nodes, relationships or paths, a `graph` with the distinct nodes and edges, in the projection's shapes, so the view can draw them.
  - **Errors:**
    - 422 `invalid_query`, with the position and the unsupported feature by name
    - 422 `query_too_large`
    - 503 with no body when an authorization fails
- **`GET /api/v1/knowledge/schema`.** The node kinds and relationship kinds with their properties, as the language reads them. It is derived from the catalogue and the ontology, so help, completion and agents read it instead of guessing.
- **MCP: `atlas_knowledge_cypher`.** Its description carries the subset, the semantics in one sentence ("you query the graph as you may see it"), and three examples. Agents know Cypher well, so this is likely their most-used knowledge tool.
- **Audit.** One `knowledge.cypher` line per request: who asked, the SHA-256 of the query text and its parameters, the clause shape (for example `MATCH,WHERE,WITH,RETURN`), the counts and the status. Never the text, because parameters and literals can carry content.
- **Activation.** It is offered with `--knowledge`, with no flag of its own, to every signed-in person and to agents acting for one. Everyone reads only what they may see (§9 Q5).

## 6. Acceptance tests

| Case | Test |
| --- | --- |
| The parser | Golden tests for every clause of the subset. Every refused feature is named in the error. A fuzz test: no input panics, and the size and token limits hold |
| The semantics of visibility | A differential property test on random estates with random hidden sets. The lazy, batched executor answers exactly what a naive evaluator answers over the materialized visible subgraph. This includes `count`, `NOT EXISTS` and `OPTIONAL MATCH` |
| Hidden nodes leave no trace | Answers, counts and `partial` are the same with 0 and with 1,000 hidden nodes |
| One engine | The JSON walk compiled to the pattern plan equals the walk's own executor on random estates and queries (PR 5) |
| The bounds | Every bound ends a plain match with a partial answer, and refuses an aggregation, ordering or negation. A scan without a start respects the scan cap |
| Fail closed | An authorizer error answers 503 with no partial content |
| Read-only | `CREATE`, `MERGE`, `SET`, `DELETE`, `REMOVE` and `CALL` are refused before anything is read, and audited |
| Audit | One line per request, without the text |
| Off means absent | Without `--knowledge`, the routes are 404 and the tool is not listed |
| The target questions | The questions of §1, and U1–U4 written in Cypher, each answer the same as the structured query or a hand-computed result on the demonstration estate |
| Measurement | On the 10⁵ and 10⁶ deep estates with the real adapters: p50 and p99 of the target questions, the scans without a start, and the parse time. The gate is the walk's: p99 under 50 ms for anchored questions at 10⁵. Scans are recorded and judged like the projection |

## 7. The pull requests, in order

Every PR:
- is small and mergeable alone
- is based on `main` (never stacked) and test-first
- passes the full check sequence of `AGENTS.md`
- states its scale-out assessment

New Go code needs about 100% statement coverage.

### PR 1 — The language: lexer, parser, AST, refusals

- **What.** `api/knowledge/cypher`: the grammar of §2, positions in errors, named refusals, size and token limits. The grammar is written down in a doc comment and in `docs/knowledge-query-language.md`.
- **Done:** the parser's golden and fuzz tests. Nothing executes yet.
- **As done (2026-12-10).** ADR-0592's As built section records it.

### PR 2 — The pattern plan and its executor

- **What.** Name resolution against the catalogue, the logical plan of §4, and the executor for scans, expansion (including variable length), filters and joins. Authorization happens per expansion in batches.
- **Done:** the differential visibility test, the no-trace property, fail closed, and the bounds for plain matches.
- **As done (2026-12-10).** ADR-0592's As built section records it. Scans by name through the postings are left to PR 6's measurement, and the observed properties to the route in PR 4.

### PR 3 — Aggregation, ordering, negation, optional matches

- **What.** `WITH`, the aggregates, `DISTINCT`, `ORDER BY`, `SKIP`, `LIMIT`, `EXISTS` and `NOT EXISTS`, and `OPTIONAL MATCH`. These refuse at a bound instead of answering partial.
- **Done:** the differential test extended to them, and the refusal at bounds.
- **As done (2026-12-10).** ADR-0592's As built section records it. An aggregate is a whole column of `WITH` or `RETURN`; an aggregate inside an expression is refused by name, as arithmetic is.

### PR 4 — The route, the schema, the MCP tool, the audit

- **What.** `POST /api/v1/knowledge/cypher`, `GET /api/v1/knowledge/schema`, `atlas_knowledge_cypher` and `knowledge.cypher`, with the docs: the user page and install.md.
- **Done:** the surface rows of §6, and the target questions end to end.
- **As done (2026-12-10).** ADR-0592's As built section records it. The schema has an MCP tool of its own, `atlas_knowledge_schema`, so that an agent reads the vocabulary instead of guessing it.

### PR 5 — One engine: the walk compiled to the pattern plan

- **What.** The JSON walk becomes a front end of the pattern plan. Its stop placeholders are produced by the expansion operator, in walk mode only. The walk's old executor is removed in the same change.
- **Done:** the one-engine differential test, the walk's existing tests unchanged and green, and its benchmarks no slower than ADR-0589 records.

### PR 6 — Measurements and As built

- **What.** The measurement row of §6, the As built entries of ADR-0589, ADR-0420 (the open question closed) and the draft, and a section in `docs/knowledge-engine.md`.
- **Done:** the owner reviews the numbers and accepts the slice.

## 8. Later parts

Each needs its own approval.

- **Part B, the console in the Atlas Graph view.**
  - What:
    - an editor with highlighting and completion from the schema route
    - a library of example questions
    - results drawn in the view (the `graph`), and a table for rows
    - saved queries beside saved views
  - Gate: AKE7 PR 3 (the view's frame) and this slice's PR 4. **The mockups come first and need the owner's approval.**
  - **Approved (2026-12-10).** The owner approved five mockups without changes: the answer as a graph, as a table, exploring by click, double-click and a context menu with a trail of steps, an answer of values with a refused query, and exploring from the estate. Exploring was the owner's own wish: click a node, show its relationships and move through the graph that way.
  - **As done (2026-12-10).** ADR-0592's As built section records the console. It deviated from the list above in two points, both closed by the second PR on the same day: completion from the schema route and saved queries beside saved views were not built yet, and the context menu had no "Open in Starmap", because the starmap could not be opened on one node.
  - **Approved and done (2026-12-10, second PR).** The owner approved mockups m6 to m8 without changes, and saved queries in the browser rather than on the server. Completion, saved queries and "Open in Starmap" with the starmap's `?node=` address are built; ADR-0592's As built section records them.
- **Part C, shortest paths.**
  - What: `shortestPath` and `allShortestPaths`, bounded.
  - Gate: PR 6's measurements.
- **Part D, queries over time.**
  - What: `validAt` inside the text, for example a clause or a function, if parameters prove awkward.
  - Gate: use.

## 9. Owner decisions (2026-12-10)

The owner approved this plan on 2026-12-10 and accepted all six recommendations. That authorizes the pull requests of §7 in their order, one at a time. The console of part B needs its own approval, with its mockups first.

- **Q1. What is it called, and what does it claim?**
  - **Decision (as recommended):** "Atlas Graph Query", with openCypher's syntax for the subset in §2 and no conformance claim. ISO GQL is the direction where it agrees with openCypher.
  - Alternative: call it Cypher, which promises more than the subset holds.
- **Q2. One engine?**
  - **Decision (as recommended):** the pattern plan becomes the engine's plan, and the JSON walk compiles into it (PR 5), as ADR-0420 §6 asks.
  - Alternative: keep the walk's executor beside the pattern executor, which means two engines to keep correct and secure.
- **Q3. Is the semantics "the graph as you may see it", with no placeholders?**
  - **Decision (as recommended):** yes. It is the projection's rule, and it keeps counts and negations from leaking.
  - Alternative: placeholders as in the walk. They would make `count` and `NOT EXISTS` ambiguous, or would have to count hidden nodes.
- **Q4. What happens at a bound?**
  - **Decision (as recommended):** plain matches answer partial and marked. Aggregation, ordering, negation and optional matches are refused, because a partial count or a partial "none" would be read as a fact.
  - Alternative: answer partial everywhere, and mark it.
- **Q5. Who may use it?**
  - **Decision (as recommended):** every signed-in person and agents acting for one, like the other reads. Everyone sees only what they may see.
  - Alternative: only `modeler` and above.
- **Q6. The default bounds.**
  - **Decision (as recommended):**
    - visit cap 10,000, as the walk's
    - scan cap 100,000
    - row cap 100,000
    - result cap 1,000
    - deadline 1 s

    PR 6 measures them. Each is an installation setting, and a request can only lower it.

## 10. Residuals and risks

- **Timing.** How long a query takes depends on hidden parts of the graph, although its answers do not. The walk and the projection have the same residual. The deadline and the caps bound it, but they do not remove it.
- **Expectations.** People who know Neo4j will try what the subset does not have. Every refusal names the feature, and the docs page lists the subset. Part C and later requests show what to add.
- **Scans.** A scan without a start decides a whole kind, which at 10⁶ nodes costs what the projection costs. The scan cap and the deadline bound it, and PR 6 measures it.
- **Parser safety.** Hand-written, fuzzed, and limited in size and tokens. Parameters are never spliced into the text.
- **The walk's migration (PR 5).** It touches an accepted, measured executor. Its tests and benchmarks are the gate, and the old executor goes only in the same change that passes them.
