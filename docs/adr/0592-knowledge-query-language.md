# ADR-0592: A graph query language for the knowledge engine — a read-only openCypher subset over the graph as the caller may see it

- **Status:** Accepted (2026-12-10, by the programme owner's decision; all six recommendations of the plan's §9 taken)
- **Implementation:** Partial
- **Date:** 2026-12-10
- **Deciders:** Atlas maintainers (programme owner: pblumer)
- **Open question:** whether the default bounds hold at 10⁶ nodes, and how much
  shortest paths would cost; PR 6 of
  [ake11-query-language.md](../architecture/knowledge-engine/ake11-query-language.md)
  measures the first, part C the second. The owner answered the six questions of §9 on
  2026-12-10 as recommended.
- **Question checked:** 2026-12

## Context and problem statement

[ADR-0420](0420-one-graph-model-several-projections.md) left one question open: whether the structured traversal of §6 is enough, or whether the graph needs a textual query language, an openCypher subset, on top of it. The record shaped §6 so that a text front end could compile into the same plan later. [ADR-0589](0589-knowledge-query-model.md) kept the structured query as data, "until a use case needs one". Issue #887 asked for the textual form, and the closed draft PR #911 carried a parser for one over the starmap's graph.

On 2026-12-10 the programme owner answered the question. They want to ask the graph concrete questions in a language like Cypher, because it states graph questions simply, where SQL does not.

Those questions need more than a walk:
- patterns with branches and joins
- negation
- aggregation
- filters on properties
- variable-length paths returned as paths
- scans without a start

[ake11-query-language.md](../architecture/knowledge-engine/ake11-query-language.md) plans the slice.

## Decision drivers

- **Simple to state.** The questions must be easy to write, in a syntax people already know.
- **Nothing hidden leaks.** Counts, negations and optional matches can disclose what a caller may not see, unless the semantics rule it out (ADR-0587 T1–T3).
- **Read-only.** Statements are written only through assert and propose, with provenance and verification (ADR-0587 §4).
- **Bounded work.** Every query's work is bounded, whatever the estate, and nothing runs on the engine's hot path (I3).
- **One engine.** No second query engine (ADR-0420 §6).

## Considered options

1. **No language:** keep the structured walk alone.
2. **A read-only openCypher subset compiled into the engine's plan, evaluated over the graph as the caller may see it.**
3. **A graph database beside atlas** (Neo4j or Memgraph) with a synchronized copy of the graph, exposing its full Cypher.
4. **ISO GQL now.**

## Decision outcome

Chosen option: **2**.

### 1. The language

**Atlas Graph Query** follows openCypher's syntax for a read-only subset:
- `MATCH` and `OPTIONAL MATCH` with node and relationship patterns
- bounded variable-length paths (at most 16 hops)
- path variables
- `WHERE` with comparisons, string predicates and `EXISTS` / `NOT EXISTS`
- `WITH`, `RETURN`, `DISTINCT`, `ORDER BY`, `SKIP`, `LIMIT`
- `count`, `collect`, `min`, `max`, `sum` and `avg`
- parameters

What it does not have:
- **Writes.** Every write clause, `CALL`, `LOAD CSV`, `UNWIND` and `UNION` are refused, with the feature named.
- **A conformance claim.** It claims conformance neither to openCypher nor to GQL.

### 2. The graph as the caller may see it

A query is evaluated over the visible subgraph:
- the nodes the caller may see
- the edges whose ends and statement they may see, and that pass the verification mode and `validAt`

There are no placeholders. A pattern through a hidden node does not match, and counts, negations and optional matches answer for the visible subgraph. The executor decides lazily, in batches per expansion, and a differential test against a naive evaluator over the materialized visible subgraph proves the two equal.

### 3. One plan, two syntaxes

The engine's plan becomes a pattern plan:
- scans
- expansions
- filters
- joins, including semi- and anti-joins
- aggregation, sorting and limits

The text compiles into it in `api/knowledge/cypher`. The JSON walk compiles into it too, once a differential test shows equal answers. Its stop placeholders remain a property of the walk syntax.

### 4. Bounds

There is ADR-0589's visit cap, and beside it a scan cap, a row cap, a result cap and the deadline. Each is an installation setting, and a request can only lower it. When a bound ends a query:
- **A plain match** answers partial, and says so.
- **Aggregation, ordering, negation or an optional match** is refused with 422 `query_too_large` instead.

### 5. Surfaces

- `POST /api/v1/knowledge/cypher` answers rows, plus a graph when the rows hold graph elements.
- `GET /api/v1/knowledge/schema` lists the kinds and properties.
- The MCP tool is `atlas_knowledge_cypher`.
- Audit is one `knowledge.cypher` line per request, with the digest of the text and parameters, the clause shape and the counts. Never the text.
- It is offered with `--knowledge`, to every signed-in person and to agents acting for one.

### Consequences

- **Positive:**
  - The owner's questions can be asked in one or two lines.
  - Agents get a language they already know.
  - ADR-0420's open question is closed with one engine.
- **Negative:**
  - A parser and a pattern executor to maintain.
  - The walk's accepted executor is migrated.
  - People who know Neo4j will meet features the subset does not have.
- **Neutral:** the answer differs from the walk's on hidden nodes. A walk shows where it stopped, and a pattern does not.
- **Risks to watch:**
  - timing as a side channel, as for the walk and the projection
  - the cost of scans without a start

## Pros and cons of the options

### 1. No language

- **Good:** nothing to build.
- **Bad:** the owner's questions stay unanswerable, or each needs its own route.

### 2. A read-only subset over the visible graph

- **Good:** familiar syntax, one engine, and one rule for what is hidden.
- **Good:** bounded, read-only, and testable against a naive evaluator.
- **Bad:** it is a subset, and every feature beyond it is work.

### 3. A graph database beside atlas

- **Good:** full Cypher on day one.
- **Bad:** a second copy of the graph to keep in sync, and a second store to secure and operate.
- **Bad:** authorization after the fact, which leaks through counts, paths and timing.
- **Bad:** it breaks ADR-0584's boundary that owned kinds are never copied.

### 4. ISO GQL now

- **Good:** the standard.
- **Bad:** few people write it yet, and openCypher's syntax is what they know. The subset stays close to where the two agree, so it can move towards GQL later.

## As built

**2026-12-10: the language (AKE11 PR 1).**
- **Where.** `api/knowledge/cypher` parses Atlas Graph Query into a syntax tree. It has a hand-written lexer and a recursive-descent parser, with no generated code and no new dependency. It reads nothing and executes nothing; name resolution and the pattern plan come with PR 2.
- **The grammar** of §1 is written down in the package documentation and on the user page [knowledge-query-language.md](../knowledge-query-language.md). The page is marked as being built until the route arrives in PR 4.
- **Refusals.** Every feature outside the subset is refused with its name (`Error.Feature`) and its line and column:
  - a writing clause anywhere refuses the whole query before anything else is said about it, as read-only
  - a variable-length relationship needs an upper bound of at most 16 hops
  - a node has one kind, and alternatives are written `:a|b`
  - a pattern used as a condition is refused in favour of `EXISTS { MATCH … }`
- **Bounds on the text:**
  - 16 KiB
  - 4,096 tokens
  - nesting 64 deep

  Each is refused as `ErrTooLarge`, never by exhausting the parser.
- **Canonical form.** `Query.String` writes a canonical form that parses back to the same tree. The audit digest and the tests rely on it.
- **Tested.**
  - Golden tests cover every clause and the questions of the plan's §1, the refusal of every unsupported feature by name and place, the syntax errors, and the bounds.
  - A fuzz test checks that no input panics, that every error has a kind and a place, and that the canonical form is stable. It ran 1.37 million inputs locally without a failure.
  - Statement coverage is 100 %.

**2026-12-10: the pattern plan and its executor (AKE11 PR 2).**
- **Two halves.**
  - `cypher.Compile` resolves names against the catalogue and makes a `query.PatternQuery`. It resolves node and relationship kinds, properties, variables and parameters.
  - `query.Engine.Match` runs the plan on one pin. Package `cypher` imports `graphmodel` and `query`, and nothing of `api`, `engine` or `state`.
- **Refused at compile time, with the position:**
  - an undeclared kind or property, listing what is declared
  - an unbound variable, or a variable bound twice or as another type
  - a missing parameter, or one that is a map
  - a property of a path or of a variable-length list
  - a relationship property map that names a variable
  - `length`, `nodes` and `relationships` of anything but a path variable
- **Executed later, refused by name until then.** Some parts of the subset compile and are not executed yet; each is refused by name as "part of Atlas Graph Query, but not executed yet":
  - `WITH`, `OPTIONAL MATCH`, `DISTINCT`, `ORDER BY`, `SKIP`, `LIMIT`, aggregation and `EXISTS`, which PR 3 brings
  - the observed properties, which the route brings in PR 4
- **The physical plan.**
  - **The anchor.** Each pattern starts at an anchor: a node already bound, else one the `WHERE` names by `id` (a lookup), else one with a kind (a scan of that kind), else its first node (a scan of everything).
  - **Expansion and conditions.** It expands to the right of the anchor, then to the left. Each `WHERE` conjunct, and each node property map, runs as soon as everything it reads is bound.
  - **Joins.** A shared variable is joined by expanding from it, and two unconnected patterns are a cartesian product.
  - **Relationship uniqueness.** A relationship is used once per row in a clause, as openCypher requires.
  - **Name scans not used.** Scans by name through the postings are not used yet. A name condition filters a kind scan, which gives the same answer. PR 6 measures whether the postings are worth it.
- **Batches and chunks.**
  - Rows flow through the plan 256 at a time.
  - An expansion decides the nodes and statements of a whole chunk's level in one batch.
  - A scan decides its kind in batches of 512.
  - Decisions are kept for the whole query.
- **Bounds.** At each bound the answer is partial and keeps every row already complete:
  - the visit cap counts visible relationships followed
  - the scan cap counts visible nodes scans decided
  - the row cap counts intermediate rows
  - the result cap counts returned rows
  - the deadline

  Hidden nodes and statements count toward none of them.
- **The answer.**
  - `columns` and `rows`. A node is a projection node, a relationship is the walk's edge shape, and a path is its nodes and relationships.
  - a `graph` with the distinct nodes and relationships of the rows
  - `partial`, `visits`, `scanned` and `indexBuiltAt`
  - **Properties.**
    - Relationship times are RFC 3339 in UTC, so they compare as strings.
    - `provenance` is `owner` or `statement`.
    - An owner's relationship has no `verification`, `validFrom`, `validTo` or `statement`.
- **Tested.**
  - **The differential test.** 2,500 random patterns on 100 random estates with random hidden sets. They cover:
    - shared variables, variable lengths with a minimum of 0, paths
    - lookups by known, unknown and malformed ids
    - verification modes and past times

    The executor answers exactly what a naive evaluator answers over the materialized visible subgraph, which binds in pattern order with no anchors, batches or caps.
  - **No trace.** With 1,000 hidden processes and hidden policies wired into the estate, answers, counts and `partial` are identical, whole and at every bound.
  - **Also covered:**
    - failing closed at a scan, a lookup and an expansion
    - the context cancelled between two levels
    - every bound
    - the three-valued logic
    - the target questions of the plan's §1 that need no aggregation, ordering or negation, against hand-computed answers
  - **Fuzz and coverage.** The fuzz test also compiles whatever parses; it ran 320,000 inputs locally without a failure. Statement coverage of both packages is 100 %.

**2026-12-10: aggregation, ordering, negation and optional matches (AKE11 PR 3).**
- **The plan.**
  - **Projections.** `PatternQuery` ends in a `ProjectionStep` for `RETURN`, and a clause is a `MATCH`, an optional one, or a `WITH`'s `ProjectionStep`. A projection's columns bind slots of their own, and after a `WITH` only its columns are in scope.
  - **Aggregates and EXISTS.** An aggregate (`query.Agg`) is a whole column. `EXISTS` is an expression (`query.Exists`) holding its pattern clause and the outer slots it reads.
- **The executor.** The physical plan is a pipe of operators.
  - **Barriers.** Aggregation and `ORDER BY` are barriers: they take all their rows, then hand on what they make. Everything else streams in chunks, `DISTINCT`, `SKIP` and `LIMIT` included.
  - **LIMIT.** A met `LIMIT` cuts the operators before it, so the query stops early with a whole answer.
  - **EXISTS** is a semi-join, and `NOT EXISTS` an anti-join. The pattern runs from the row in a pipe of its own and stops at the first match. Its pipe is built once per query, so a scan in it decides its kind once.
  - **OPTIONAL MATCH** runs its patterns from a whole chunk in a pipe of its own, so the chunk's decisions are still batched. A tag slot tells which row each match grew from, and a row nothing extends is kept once with nulls. A later pattern from a null node matches nothing.
  - **Values.** Grouping and `DISTINCT` use a value key under which equal numbers are equal. `ORDER BY`, `min` and `max` share one total order: nodes by id, then relationships, lists, paths, strings, booleans, numbers and null last.
- **Refusal at bounds.** A query that aggregates, orders, uses `DISTINCT`, `EXISTS` or `OPTIONAL MATCH` stops at the first bound it reaches, and is refused with `query.ErrTooLarge`, which names the bound. PR 4 maps it to 422 `query_too_large`. The result cap is the exception: it only shortens an answer that is otherwise whole, which is then marked partial as for a plain match.
- **The compiler.**
  - **Columns.** A column of `WITH` that is not a variable needs a name. `ORDER BY` finds a column by name or by the same text, and reads the variables before the projection unless it aggregates or is `DISTINCT`.
  - **SKIP and LIMIT** take a whole number of at least 0, written or a parameter's.
  - **Refused:** an aggregate inside an expression, or in `WHERE`, is refused as unsupported, with its feature named; `count(DISTINCT *)` is invalid.
  - **EXISTS.** Its new variables are its own.
- **Tested.**
  - **The differential test** now generates:
    - optional clauses
    - `EXISTS` and `NOT EXISTS`, with conditions of their own
    - `WITH`s that carry, count, filter, order and limit
    - `RETURN`s that aggregate (`count`, `count(DISTINCT)`, `min`, `max`, `sum`, `avg`, `collect`), are `DISTINCT`, or are ordered with `SKIP` and `LIMIT`

    Each feature occurs in hundreds of the 2,500 random queries, and many of those have rows. The executor answers what the naive evaluator answers, which runs each `OPTIONAL MATCH` and `EXISTS` row by row and each projection over all rows at once. Unordered `SKIP` and `LIMIT` keep the right number of rows, each of them in the whole answer.
  - **Mutations.** Mutants of the executor (an optional match that drops its unmatched rows, a lost empty group, `SKIP` off by one or halved, an `EXISTS` that never matches, `DESC` ignored) each fail the differential test.
  - **Refusal at bounds.** Strict queries are refused at the scan, row and visit caps and the deadline. An ordered answer at the result cap is the first rows of the whole one.
  - **Hand-computed answers** on the fixture estate cover:
    - optional matches and a later match from a null
    - semi- and anti-joins, the aggregates of a group and of no rows
    - a `WITH` that aggregates and goes on matching, and a `LIMIT` in `WITH` that cuts the plan
    - `DESC` with null first
    - failing closed inside `EXISTS`, `OPTIONAL MATCH` and after a barrier
  - **The target questions.** All of §1 runs as Cypher on the demo estate, except the one that needs observed properties. That includes a hidden realizer leaving its capability unrealized.
  - **The fuzz target** now also runs every compiled plan on a small estate. It ran 1.5 million inputs locally without a failure.
  - **Coverage.** Statement coverage of both packages is 100 %.

**2026-12-10: the route, the schema, the MCP tools, the audit (AKE11 PR 4).**
- **`POST /api/v1/knowledge/cypher`** (`api/knowledgecypher.go`).
  - **The request:** `{query, parameters, validAt, verification, observed}`. Unknown fields are refused.
  - **Before anything is read.** The text is parsed and compiled first, so a write clause, `CALL` or any other refused feature reads nothing. It answers 422 `invalid_query` with `line`, `column` and `feature`, or `query_too_large` for a text beyond its bounds.
  - **The run.** The plan runs on one pin with `query.DefaultLimits`. A strict query refused at a bound answers 422 `query_too_large`. An authorization failure, a failure of the observed numbers, or an abandoned request answers 503 with no body.
  - **The answer:** `query.PatternAnswer`, plus the `observed` block for its graph when asked.
- **Observed properties.**
  - **Where they are read.** `query.Engine.WithObserver` gives the engine an observer, which the route builds over the starmap's counters (`observe`, ADR-0591 §2). The executor asks it a chunk at a time, only for nodes and relationships a row has already bound, so only for what the caller may see, and remembers the answers.
  - **The properties.** Nodes have `live`, `completed` and `severity`, and relationships have `taken`. Each is null where there is no number.
  - **Asking for them.** Compiling them needs `"observed": true` (`cypher.Options.Observed`), and running them needs an observer. Each refusal says which is missing.
- **`GET /api/v1/knowledge/schema`** lists the catalogue's node and relationship kinds (with layers and the kinds each joins), the properties, the observed properties and what carries them, the functions and `maxHops`. It reads no node, so it has no audit line.
- **MCP.** `atlas_knowledge_cypher` carries the subset, the semantics in one sentence and three examples. `atlas_knowledge_schema` is added beside it, so an agent reads the vocabulary instead of guessing. Both are offered only with `--knowledge`.
- **Audit.** One `knowledge.cypher` line per request. It records the caller and client, `cypher.Digest` (the SHA-256 of the text and the parameters' JSON), `Query.Shape` (the clauses in order), `observed`, the rows, visits and scanned nodes, `partial`, the refused feature and the status. Never the text.
- **Tested.**
  - **The route:**
    - the answer over a hidden process
    - an anti-join that a hidden realizer turns
    - the verification mode and `validAt`
    - observed numbers on request
    - every refusal, with its feature and place, each audited once with its status, and the 503 while the index is built
    - an audit line without the text or what was answered
  - **The observer:** it reads what `observe` reads.
  - **The executor:** observed values come null where absent, a hidden worker is never asked about, the observer is called a chunk at a time, and its failure fails the query.
  - **§1's observed question** runs with a stand-in observer.
  - **MCP:** both tools reach their routes over the transport, and a write is refused there with its place.
  - **Off means absent:** the knowledge routes are offered only with the engine, now eleven.

**2026-12-10: the console in Atlas Graph (AKE11 part B, first PR).**
- **Where.** Atlas Graph has an **Estate | Query** switch, kept in the route (`#/graph?mode=query&q=…&observed=1&p=…`), so a query is shared by its address. `api/web/atlas-graph-query.js` is the console; what it shares with the estate view (kinds, shapes, panning and zooming) moved to `api/web/atlas-graph-shared.js`.
- **The editor.** A textarea over a coloured copy of its text: keywords, kinds after a colon, strings, numbers, parameters, functions and comments. A refusal's `line`, `column` and `feature` underline its place. Examples, a history of the last 20 queries kept in the browser only (its text can carry content, as the audit log's digest assumes), the schema route as a panel, Observed, and parameters as JSON.
- **The answer.** Graph, Table and JSON. The graph draws `graph` in the estate's shapes and colours, with arrows, the relationship's kind and, with Observed, how often it was taken. An answer with no nodes opens as the table, its graph tab disabled. `partial` is a banner.
- **Exploring.**
  - **How it asks.** Exploring a node asks the same route, `MATCH (n {id: $id})-[r]-(m) RETURN r, m LIMIT 201`. It starts at the node's id rather than a scan, shows at most 200 relationships, and says when there are more. So exploring lists only what the reader may see, and each step is audited like any query.
  - **The "+n" badges** come from one aggregate query over the drawn nodes. If it is refused at a bound, the badges are left out.
  - **The layout** is a force simulation with no randomness. A step moves only the nodes it adds, starting them beside the node they joined. A dragged node is pinned.
  - **Steps** are kept as what they added and removed, so the trail undoes any number of them.
- **From the estate.** A node's panel has "Explore from here", which opens the console on that node alone.
- **Tested** (`e2e/atlas-graph-query.spec.mjs`, against a mocked server):
  - the mode switch and the route
  - the answer as graph, table and JSON
  - the click panel, double-click, group by group, hide all and the trail
  - the context menu: one kind, hide, pin, Escape, query from here
  - values only and partial
  - a refusal underlined in the editor, and too large
  - observed numbers
  - parameters
  - examples, history and the schema panel
  - exploring from the estate
  - the pure parts: tokens, marks, CSV, the route state, and a layout that is the same each time, has no overlaps and moves only what a step adds
  - The estate's own tests pass unchanged.

**2026-12-10: completion, saved queries and the starmap (AKE11 part B, second PR).**
- **Approval.** The owner approved mockups m6 to m8 without changes. Saved queries are kept in the browser, as the starmap's saved views are (ADR-0211 §7), not on the server; a stored resource with an owner and a sharing scope would be its own decision.
- **Completion** (`api/web/atlas-graph-complete.js`).
  - A pure `completionAt(text, caret, schema, …)` decides what fits; the editor draws its list under the caret.
  - After `:` in a node it offers the node kinds. In a relationship it offers the relationship kinds, those whose `from` (or, after `<-`, whose `to`) holds the node's kind first; the node's kind comes from the pattern or from where its variable was bound. The rest are greyed and say why: "the other way round", or "not from a …".
  - After `var.` it offers the properties of what `var` is bound to. The observed ones are greyed until Observed is on, and offered only for the kinds the schema says carry them.
  - After `$` it offers the parameters' names. In an expression it offers keywords, the variables and the schema's functions, while typing only from two letters on. Nothing is offered in a string or a comment.
  - It reads the schema route only, never the graph, so it discloses nothing a reader could not already read there.
- **Saved queries** (`api/web/atlas-graph-saved.js`).
  - `localStorage` under `atlas.graph.saved`, versioned. At most 50 queries, names of at most 60 characters, one name once (case aside).
  - Each keeps its text, Observed and its parameters.
  - The bar names the saved query in the editor and marks a change, with Save and Save as new. A save the browser refuses is said so.
- **Open in Starmap** (`api/web/atlas-graph-starmap.js`).
  - **The address.** The starmap takes `#/panorama/starmap?node=<knowledge id>` and finds the node from its own payload, because the two graphs name things differently:
    - an application by its portable key, which the starmap's application nodes now carry as `key` (system as `system`, as the knowledge graph names it; a hidden application is not drawn, so its key goes nowhere)
    - a process by its process id, preferring the one in the named application
    - a definition by its own node where one is drawn, else by the process of that version, else by the process with a note that the starmap draws another version
    - a worker by its name, also where the starmap draws it unresolved
    - a decision by the same id
  - **What it does.** It goes into the node as the drill-in arrow does. A note says where the reader came from and leads back to the query, kept for the tab in `sessionStorage`. A node it does not draw, or one the reader may not see, is said so.
  - **Where it is offered.** Only on the kinds the starmap draws.
- **Tested** (`e2e/atlas-graph-query.spec.mjs`):
  - completion of kinds in both directions, properties with and without Observed, parameters, keywords and functions, keyboard and mouse, nothing in a string
  - saving with Observed and parameters, the change marker, Save and Save as new, renaming onto a taken name, deleting with a second click, a refused save
  - Open in Starmap there and back, not offered for a policy, the starmap on a node it does not draw, on an application by its key, a worker and a definition of another version
  - the pure parts on their own
  - Go: `TestDeriveGraphCarriesTheApplicationKey`, and the system key on the mesh route.

**2026-12-10: the element behind a call or use (ADR-draft-knowledge-edges-per-element).**
- **What.** `calls` and `uses` are one relationship per BPMN element, with the relationship properties `element` and `elementType`. The record says why it is one relationship per element and not a list, and not an activity node.
- **Where:**
  - `graphmodel.Edge` carries the element
  - `api/knowledgeresolve.go` reads it from the compiled definition
  - the index keeps it in a table of the snapshot, and an edge refers to it by number
  - `relProp` reads it, and a relationship's identity includes it, for DISTINCT and for a path's once-only rule
- **Observed.** `taken` counts that element alone.
- **The estate view** folds the elements of one process and target into one line without an element, as before.
- **The console** keys a relationship by its element too, so two to one target draw as two lines, labelled with the element. The panel shows the element and its type, and completion explains both properties.
- **Tested:**
  - `TestOwnedResolverReadsEveryOwner`: two call activities to one process
  - `TestAnEdgePerElement` (index)
  - `TestARelationshipPerElement` (query, with DISTINCT and the estate view)
  - `TestTakenCountsTheEdgesElement`
  - e2e: two elements calling one process

## Links

- [ake11-query-language.md](../architecture/knowledge-engine/ake11-query-language.md)
- [ADR-0420](0420-one-graph-model-several-projections.md), [ADR-0589](0589-knowledge-query-model.md), [ADR-0587](0587-knowledge-engine-security.md), [ADR-0591](0591-atlas-graph-view.md)
