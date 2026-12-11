# ADR-0591: Atlas Graph — the successor view on the knowledge engine, its projection and its observed numbers

- **Status:** Accepted (2026-12-09, by the programme owner's decision after the merge of #1875)
- **Implementation:** Partial
- **Date:** 2026-12-09
- **Deciders:** Atlas maintainers (programme owner: pblumer)
- **Open question:** whether the view's opening paint time meets the starmap's in the same
  browser run (the bar of ADR-0420 §7); PR 3 and PR 8 of
  [ake7-atlas-graph.md](../architecture/knowledge-engine/ake7-atlas-graph.md) measure it.
  The owner answered the four questions of §9 on 2026-12-09 as recommended.
- **Question checked:** 2026-12

## Context and problem statement

[ADR-0420](0420-one-graph-model-several-projections.md) §7 decides that a successor to the starmap is built beside it, renders projections of the one graph model, and replaces the starmap only once it meets a stated bar. The amendment of 2026-12-08 makes the knowledge engine the read model that view reads. AKE10 built the engine, and the owner accepted it on 2026-12-09 ([ADR-0590](0590-knowledge-engine-first-slice.md)).

The engine's routes answer walks from start nodes, searches and point reads ([ADR-0589](0589-knowledge-query-model.md)). A view needs three things they do not give:
- **A projection:** the estate at an altitude, within the starmap's 400-node budget ([ADR-0211](0211-panorama-derived-landscape-mesh.md) §7), as one person may see it.
- **The observed numbers** ADR-0420 §4 puts on nodes and edges: live and completed counts, `taken`, severity. The engine's index holds names and states, not numbers.
- **A rule for switching it on.** The engine is off by default and needs authentication. The starmap runs everywhere.

[ake7-atlas-graph.md](../architecture/knowledge-engine/ake7-atlas-graph.md) plans the view and orders its pull requests.

## Decision drivers

- **One read model.** The view must read the engine, not the mesh. Otherwise the two answer the same question differently, and the asserted layer cannot be drawn at all.
- **Nothing hidden leaks.** ADR-0589 does not count hidden hits in a search. A projection is a larger answer than a search, and must not count them either.
- **The engine's speed stays measured.** The knowledge routes were measured without observed numbers (ADR-0589, As built). Adding run-loop reads to every answer would change what was measured.
- **The starmap is not touched** until the bar is met (ADR-0420 §9).
- **The owner sees every surface before it is built:** mockups first.

## Considered options

1. **A projection route on the knowledge engine, with observed numbers on request, and a new view switched by the engine.**
2. **The new view reads the existing mesh** (`GET /api/v1/panorama/mesh`) and adds the asserted layer from the knowledge routes.
3. **Extend the starmap in place** with the asserted layer.

## Decision outcome

Chosen option: **1**.
- **Against option 2.** It gives two read models in one picture, with no single answer to what is visible: the mesh greys hidden nodes out, and the engine leaves them out.
- **Against option 3.** ADR-0420 §7 and §9 ruled it out.

### 1. The projection

`POST /api/v1/knowledge/projection`, with the MCP tool `atlas_knowledge_projection`.
- **The request:** layers, kinds, an application filter, the verification mode and `validAt`.
- **The answer:** the visible nodes and edges, clustered on the server above 400 visible nodes, by the starmap's rules of application, then kind.
- **What is hidden.** A hidden node is left out and is not counted, not even in a cluster's size. An edge is shown only when its ends and its statement are visible.
- **Too large.** A projection that cannot fit even clustered is refused with 422 `projection_too_large`, naming a filter that would make it fit.
- **Audit.** It is audited like a query.

### 2. Observed numbers

Query and projection answers carry an `observed` block only on request (`"observed": true`):
- **On nodes:** live and completed counts and severity, for process, worker and decision nodes.
- **On edges:** `taken` and `takenSince`.

They are read from the counters the mesh reads ([ADR-0080](0080-runtime-aggregate-counters.md), [ADR-0400](0400-an-edge-that-was-taken-is-not-an-edge-that-was-declared.md)), in one run-loop turn per request, after authorization and only for visible nodes. No instance becomes a node (ADR-0420 §4, [ADR-0403](0403-the-estate-graph-is-derived-from-the-log.md) rule 2).

### 3. The view

- **Where.** `#/graph`, offered when `GET /api/v1/info` says `knowledge: true`. Without the engine the route shows the switched-off page, as a catalogue route does without the catalogue.
- **The renderer.** It is a new module. The starmap keeps its code and gets fixes only.
- **What is drawn.** Impact is a server query, and the view draws its stops and its partial marker. The asserted layer shows the verification marks, and never a rejected statement.
- **Mockups first.** Mockups of every state are approved by the owner before any of the view's code is written.

### Consequences

- **Positive:**
  - The view draws what the engine answers, under one authorization rule, with the asserted layer included.
  - The starmap is untouched.
  - Agents get the same projection over MCP.
- **Negative:**
  - Two landscape views and two renderers until the starmap is replaced.
  - The view exists only with the engine. Replacing the starmap needs the engine on by default, which is a separate decision.
  - Leaving hidden nodes out differs from the starmap's grey placeholders. A reader moving between the views sees the same estate drawn with fewer nodes.
- **Follow-ups / risks to watch:** the opening paint time against the starmap's in the same browser run. The bar is not met while it is slower, and the view then stays beside the starmap.

## Pros and cons of the options

### 1. A projection on the engine, a new view

- **Good:** one read model, one rule for what is hidden, and the asserted layer included.
- **Good:** the engine's measured routes stay as they are, because observed numbers come only on request.
- **Bad:** a new route and a new renderer to build and test, and duplication with the starmap until it is retired.

### 2. The new view reads the mesh

- **Good:** no new route; the mesh's budget, clusters and numbers exist.
- **Bad:** two read models in one picture, with grey placeholders from one and absent nodes from the other. The asserted layer's edges would point at nodes the mesh names its own way.

### 3. Extend the starmap

- **Good:** one view, and no duplication.
- **Bad:** ruled out by ADR-0420 §7 and §9. It changes the view everyone uses while the asserted layer is opt-in.

## Links

- amended by ADR-draft-atlas-graph-estate-map (a clustered estate is drawn as a map of applications and a list)
- [ake7-atlas-graph.md](../architecture/knowledge-engine/ake7-atlas-graph.md)
- [ADR-0420](0420-one-graph-model-several-projections.md), [ADR-0589](0589-knowledge-query-model.md), [ADR-0587](0587-knowledge-engine-security.md), [ADR-0211](0211-panorama-derived-landscape-mesh.md), [ADR-0404](0404-the-whole-graph-can-be-walked.md)

## As built

**2026-12-10: the mockups (AKE7 PR 0).** The owner approved the mockups of every state of the view on 2026-12-10 without changes:
- opening on the derived layer
- the modeled and observed layers
- a clustered estate
- search
- an impact walk with its stops
- the asserted layer
- the statement panel
- the switched-off page

The same day the owner approved three more states, for large estates:
- **Up to 400 nodes**, all drawn: each application is a named region, its nodes are small shapes by kind, and a node's name appears on zoom, on pointing or as a search hit. Severity stays visible as a ring at every zoom.
- **Above 400**, clusters: one bubble per application, its area the node count, with links drawn thicker for more. The largest are named, and a list opens any one.
- **More than 400 clusters:** the server refuses, and the view asks which applications to draw, the caller's own first, keeping the choice as a saved view.

They are the design the view's pull requests build.

**2026-12-10: the projection (AKE7 PR 1).**
- **The route.** `POST /api/v1/knowledge/projection` takes `layers` (`derived`, `modeled`, `asserted`; derived when none), `kinds`, `applications` (at most 64), `time` and `verification`. Unknown fields are refused, and `observed` is refused as a layer, because numbers are properties of nodes. It is offered only with `--knowledge`, and over MCP as `atlas_knowledge_projection`.
- **Where it lives.** `query.Engine.Project` in `api/knowledge/query`, beside the walk and the search. It shares their time and verification filters and the way an edge is rendered.
- **What it draws.** Every node of the chosen kinds is decided by `knowledgeAuthorizer` in batches of 512, and each statement once.
  - A hidden node is left out and counted nowhere.
  - An edge is drawn only when both of its ends and its statement are visible, and the statement passes the filters.
  - Statements of kind `assertion` are drawn as edges, not as nodes, unless `kinds` asks for them.
- **Scoped to applications.** The answer holds:
  - the nodes of those applications
  - the nodes of no application (workers, decisions, capabilities, policies, …) that a drawn edge joins to them
  - the edges among all of these
- **Names.** Nodes carry the name their owner reported. To make that possible, the index now keeps owners' labels in its snapshot.
- **The budget.** Above 400 visible nodes, the answer has no nodes and is `clustered`:
  - one cluster per application (`cluster:application/<key>`)
  - one cluster per kind for the nodes of no application (`cluster:kind/<kind>`)
  - each cluster's size, which counts visible nodes only
  - the visible edges between two clusters, counted

  If even the clusters are more than 400, the answer is 422 `projection_too_large`, naming applications and kinds as the filters that narrow it.
- **Audit.** One `knowledge.projection` line per request, with the digest, the layers, the number of applications, how many nodes, edges and clusters were drawn, and the status. It never says what was drawn.
- **Tested.** A property test shows that the answer, including the clusters and their sizes, is identical with 0, 1 and 500 hidden processes per application, both drawn whole and clustered. Other tests cover:
  - the budget's edge at 400 and 401 nodes
  - the refusal
  - the scoping
  - the filters
  - failing closed at every authorization batch
- **Measured.** `BenchmarkKnowledgeProjection` ran on the deep estate of `BenchmarkKnowledgeDeepEstate` at 10⁵ nodes, with the real adapters and one authorizer per request, on an idle machine. Times are p50 / p99 for a member of 1, 10 and 100 applications.

  | Projection | p50 | p99 |
  | --- | --- | --- |
  | The derived layer | 29 / 29 / 42 ms | 36 / 36 / 88 ms |
  | All three layers | 106 / 106 / 133 ms | 126 / 128 / 149 ms |
  | All three, scoped to one application | 29 ms | 39–43 ms |

  - **Why the scoped projection still clusters.** In this estate it clustered into 4, because the application's processes reach more than 400 workers, capabilities and policies.
  - **The cost.** It is linear in the drawn kinds' nodes, because each one is decided, and the walk's visit cap does not apply.
  - **Not yet checked.** Whether these times fit the opening paint is measured against the starmap in the browser, in PR 3.

**2026-12-10: the observed numbers (AKE7 PR 2).**
- **On request.** `"observed": true` on the query or the projection adds an `observed` block. Without it the answer is unchanged, and so are the MCP tools' answers.
- **The block:**
  - `nodes`, by id:
    - a process's `live`, `completed` and `lastActivity`, its `incidents`, `state`, `severity` and `reason`
    - a worker's `state`, `severity` and `reason`
    - a deployed decision as `unbound` and `unknown`, as on the starmap
  - `edges`: `taken` and `takenSince` for each `calls` and `uses` edge from a process. Its call activities are resolved through the call overrides, as the knowledge graph resolves them.
  - `observedAt`, and `partial` when the incident scan stopped at its bound.
- **Where they come from.** `api/knowledgeobserved.go` reads them in one run-loop turn, from the readers the starmap uses:
  - `processRuntime`
  - `incidentsByDefinition` with `processStatus`
  - `workerStatus`
  - `elementVisits`
  - the one severity mapping, now exported as `panorama.SeverityOf`

  It reads them only for the nodes and edges in the answer, which are the ones the caller may see. A counter that cannot be read leaves its number out, as on the starmap, and an owner that cannot be read fails the request with 503.
- **Audit.** The query and projection audit lines say whether `observed` was asked for.
- **Tested.**
  - End to end on a real server, with instances that ran, waited on an undeployed call and parked behind an incident: every process's numbers and every edge's count equal the starmap's, and someone outside the application gets none of them.
  - Also covered: the owners' rules for each kind, the edges that carry no count, the failures, and that answers without the flag carry no block.
- **Not measured.** The cost is the starmap's for the same nodes: one turn, an incident scan bounded at 2,000, constant-time counters per process, and the per-element visits of each process an edge leaves. The benchmark estate has no deployments behind its processes, so it cannot measure that. PR 3 measures it in the browser with the opening paint.

**2026-12-10: the view's frame (AKE7 PR 3).**
- **The route.** `#/graph`, in `api/web/atlas-graph.js`. The starmap is a separate module and is not touched.
- **Switched by the server.** The Panorama menu offers "Atlas Graph" only when `/api/v1/info` answers `knowledge: true`; a field an older server does not send reads as off. A bookmark on a server without the engine lands on the switched-off page, which names `--knowledge` and links the starmap, and asks the engine nothing.
- **What it draws.** The projection at the opening altitude, the derived layer, with chips for the modeled and asserted layers and for the observed numbers. The layers and the observed switch are kept in the route (`#/graph?layers=derived,modeled&observed=1`), so a link opens the same picture.
  - **Up to 400 nodes.** Each application is a named region with its nodes on a grid; the nodes of no application are grouped by kind. The layout is deterministic: the same answer lands in the same place. Above 120 nodes a node is a small shape by kind, and its name appears on zoom, on pointing or as the selection.
  - **Colour, shape and rings.** Colour tells the layer, shape the kind. A severity is a ring, never a fill. An unverified statement is a dashed line, and with the observed numbers an edge is thicker the more often it was taken.
  - **Clustered.** One bubble per cluster, its area the node count, with links thicker for more edges. The largest are named, a side list opens any application, and opening one scopes the view to it.
  - **Too large.** On `projection_too_large` the view asks which applications to draw (at most 64), with a filter over the list.
  - **Building.** While the index is built (503 `knowledge_index_building`) the view says so and asks again.
- **Hover and selection.** Pointing at a node lights its neighbours and dims the rest. Clicking it shows its kind, layer, id, observed numbers and edges in the side panel. Search and filters are PR 4.
- **Paint time.** The plan's row is measured in the same browser run as the starmap: the same 400-node estate (20 applications of 19 processes), opened and every node drawn, checked on every animation frame. Each is opened three times, alternating, and the medians are compared. On an idle machine Atlas Graph drew it in 95–106 ms, the starmap in 606–621 ms. With the race suite running beside it, a single run measured 1,795 ms against 2,046 ms. The test fails if the view's median is slower than the starmap's. This measures the browser against a mocked answer; the server's share is the projection's p99 above.
- **Tested.** `e2e/atlas-graph.spec.mjs`:
  - the switch both ways
  - layers and observed numbers asked of the server and kept in the route
  - hover adjacency, the dense state, clusters and opening one, the chooser, the building index and a refusal
  - the paint time
- **Look.** The owner approved screenshots of the real view on 2026-12-10, noting it is still plain; its look is to be revisited with real data.

