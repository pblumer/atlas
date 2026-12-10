# AKE7 — atlas integration: the first part, the Atlas Graph view

Programme [AKE](../../planning/knowledge-engine-program.md), slice AKE7. It depends on AKE10, whose first slice the owner accepted on 2026-12-09 ([ADR-0590](../../adr/0590-knowledge-engine-first-slice.md), As built).

AKE7 reconciles Panorama, the run graph, BPMN, DMN, CDA and IAE with the knowledge engine (programme plan, ake10-first-slice.md §8). That is several slices with different gates. This document asks for approval of the **first part only**: the successor view of [ADR-0420](../../adr/0420-one-graph-model-several-projections.md) §7, working title **Atlas Graph**, built beside the starmap (ADR-0420 build step 4).

It is a plan, not an implementation:
- **What approval authorizes.** Approving it authorizes the pull requests in §7, in their order, one at a time.
- **Where the user interface starts.** No user-interface code is written before the owner has approved the mockups (§7, PR 0).
- **What approval does not authorize.** The later parts of AKE7 in §8.
- **The decisions.** Decisions no earlier record covered are in [ADR-0591](../../adr/0591-atlas-graph-view.md). §9 records the owner's answers.

**Records this part implements:**
- **ADR-0420:** §2 layers and provenance, §4 numbers as properties, §5 traversal on the server, §7 the successor view and its bar, §8 authorization (stop, no opaque passage, as amended).
- **[ADR-0589](../../adr/0589-knowledge-query-model.md):** the query, search and the cap.
- **[ADR-0587](../../adr/0587-knowledge-engine-security.md):** visibility, audit, and literals as content.
- **[ADR-0211](../../adr/0211-panorama-derived-landscape-mesh.md):** the starmap whose behaviour the view must reach.
- **[ADR-0402](../../adr/0402-one-estate-several-nodes.md):** the estate view.
- **[ADR-0400](../../adr/0400-an-edge-that-was-taken-is-not-an-edge-that-was-declared.md):** the traversal counts.

## 1. What exists, and what is missing

**What exists.**
- **The knowledge engine.** It holds every kind the view draws: the owned kinds resolved from their owners, and policies, sources and statements in the native store. It has three entry points:
  - a query that walks from start nodes (`POST /api/v1/knowledge/query`)
  - a search by name (`GET /api/v1/knowledge/search`)
  - a read of one statement (`GET /api/v1/knowledge/assertions/{id}`)
- **The starmap** (`api/web/panorama-mesh.js` and its neighbours, about 7,900 lines of hand-written SVG with no framework).
  - **Its data** comes from `GET /api/v1/panorama/mesh`, which derives the graph, applies the 400-node budget and clusters on the server (`api/panorama/mesh.go`). It computes severity and the traversal counts from the existing counters (`meshstatus.go`, ADR-0400).
  - **What it does in the browser.** Impact, search, filters, hover adjacency, exports and saved views run in the browser.
  - **Its tests.** Its Playwright specs include the paint-time test with 400 nodes (`e2e/panorama-mesh.spec.mjs`, "stays inside its size budget").
- **The UI learns the server's features** from `GET /api/v1/info`. That answer already has `knowledge`, but the UI does not read it yet. The catalogue area is the one example of a view switched by a server feature (`FEATURES`, `offered()`, `viewSwitchedOff()` in `app.js`).

**What is missing for the view:**
1. **A projection.** The query walks from start nodes, but a view opens on the whole estate at one altitude. Nothing answers "the graph at this altitude, within 400 nodes, as this person may see it" from the knowledge engine.
2. **Numbers on nodes.** ADR-0420 §4 puts the live and completed counts, `taken` on edges and the incident severity on the nodes. The index holds names and states, not numbers. The mesh computes them, but for its own graph.
3. **The view itself.** No page calls `/api/v1/knowledge` today.

## 2. The boundary of this part

| In this part | Source |
| --- | --- |
| A new view, Atlas Graph, at `#/graph`, beside the starmap. The starmap is not changed beyond fixes | ADR-0420 §7, §9 |
| Offered only when the server runs the knowledge engine (`info.knowledge`). Without it there is no menu entry, and the route says the view is switched off | §9 Q1 |
| A projection route: the estate at a chosen altitude and with chosen layers, within the 400-node budget, clustered on the server, every node decided by `knowledgeAuthorizer` | new, ADR-0591 §1 |
| Observed numbers on the nodes and edges of an answer: live and completed counts, `taken`, severity. They are read from the counters the mesh already reads, and only for nodes the caller may see | ADR-0420 §4, ADR-0591 §2 |
| Layers with their own visual grammar: derived, modeled, observed, asserted. Provenance and verification are drawn, never merged | ADR-0420 §2 |
| Search and filters, through the knowledge search and the projection's filters | ADR-0211 §6 |
| Impact to a chosen depth as a server query, with stops drawn where the walk stopped, and the partial marker | ADR-0420 §5, §8 |
| The asserted layer: policies, `governs`, the verification marks, a `verifiedOnly` switch and `validAt` | ADR-0586, ADR-0589 |
| A statement panel: the point read with its source, chain and verification history, and literals shown as content | ADR-0587 T7 |
| Hover adjacency, exports (SVG, PNG), saved views in the browser as the starmap keeps them | ADR-0420 §7 bar |
| The paint-time test at 400 nodes, the same test shape as the starmap's | ADR-0420 §7 bar |

**Out of this part:**
- **Writing from the view** (assert, propose, import, verify). The view links to the verification task in the Tasks app. Writing is §8 part B.
- **The drill into the run graph** (ADR-0420 build step 6). ADR-0404 has the `rungraph` package, but no route, no budget setting and no surface. A number links to the instance list that already exists for an element (ADR-0261), which is the entry ADR-0420 §4 names.
- **The CDA nodes.** They wait for CDA4's amendment of ADR-0420 (CDA open decision 3).
- **IAE's PDP behind `objectauth.Intersect`.** It waits for IAE3.
- **Replacing the starmap** (build step 7). That is a separate decision, made at the bar's review (§8 part F).
- **The estate view across installations** (ADR-0402). The projection covers this installation. Several installations stay in the starmap's estate view until part F.

## 3. Activation

- **The menu entry.** Atlas Graph is offered when `GET /api/v1/info` says `knowledge: true`. The client reads that field as it reads `catalogue` today.
- **Without the engine** there is no menu entry. `#/graph` shows the switched-off page, and the starmap stays the only landscape view.
- **No second flag.** `--knowledge` is already off by default, so it is the feature flag ADR-0420 §7 asks for. If the owner wants the view off even with the engine on, §9 Q1 offers a separate switch.

## 4. The server additions

**The projection route: `POST /api/v1/knowledge/projection`** (ADR-0591 §1).
- **The request:**
  - layers: derived, modeled, asserted
  - kinds
  - an application filter
  - `verification` (the modes of ADR-0589)
  - `validAt`
- **The answer.** It has the shape of a query answer: nodes, edges with their statements, and the snapshot's age. It adds:
  - `clustered`: set when the budget forced clusters
  - the clusters, each with its kind and how many visible nodes it stands for
- **Authorization.** Every node is decided by `knowledgeAuthorizer`, once per request (PR 14a).
  - A node the caller may not see is left out, and **is not counted**: not in a cluster's size, not in a total. This follows ADR-0589's rule for search.
  - An edge is shown only when the caller may see both of its ends and its statement.
- **The budget is ADR-0211 §7's.**
  - **Over 400 visible nodes** it clusters on the server, by application, then by kind, as the mesh does.
  - **Too large even clustered.** A projection that cannot fit after clustering is refused with `422 projection_too_large`, which names the filter that would make it fit.
- **Audit.** The projection is audited like a query: one line in the security audit log, with no content.
- **MCP.** It is offered as `atlas_knowledge_projection`, because ADR-0420 §6 serves every structural read to agents too.

**Observed numbers** (ADR-0591 §2).
- **Where they appear.** Every answer of the query and the projection gets, for the process, worker and decision nodes in it, an `observed` block with live and completed counts and severity. Edges get `taken` and `takenSince`.
- **Where they come from.** They are read from the counters `meshstatus.go` and ADR-0400 already read, in one run-loop turn per request. The numbers come only after authorization, for the visible nodes alone.
- **Opt-in.** `"observed": true` in the request asks for them, so the MCP tools and the existing tests keep their answers unchanged.

**Impact.**
- **No new route.** It is a query, with a preset of steps per kind: the starmap's impact directions, written as typed steps.
- **What the browser does.** It stops computing impact and draws what the server answered, including the stops (`restricted`) and the partial marker (ADR-0420 §5, §8).

## 5. The view

The mockups come first (§7, PR 0). Until the owner has approved them, the points below are requirements, not a design:
- **Altitude and layers.** The view opens at the altitude the starmap opens at today. Layer switches add the modeled layer, the observed numbers and the asserted layer. Each layer keeps its own visual grammar, so a reader always sees which layer a node or an edge belongs to (ADR-0420 §2, ADR-0211 §2).
- **Verification marks.** An asserted edge shows whether it is verified, unverified or disputed. A rejected statement is never drawn. `verifiedOnly` hides everything that is not a fact.
- **Hidden nodes in a walk.** Where an impact walk stopped at something hidden, a stop mark appears in place. It says that the answer is incomplete, never how much is missing (ADR-0420 §8, stop).
- **The statement panel.** A selected statement opens the read: who, for whom, how, when, the source, the chain and the verifications with the deciding instance. A literal is shown as content, never interpreted (ADR-0587 T7).
- **The renderer.** It is a new module, `api/web/graph-view.js`, written against the projection answer (§9 Q2). The starmap's code is not refactored for it while the starmap is the default view (ADR-0420 §9).

## 6. Acceptance tests

**Server.**

| Case | Test |
| --- | --- |
| The projection answers within the budget | 400 visible nodes are drawn whole, and 401 are clustered. The cluster sizes count visible nodes only |
| Hidden nodes leave no trace | Properties: the answer, the cluster sizes and `clustered` are the same with 0 or with 1,000 hidden nodes in the estate |
| A projection too large even clustered | 422 `projection_too_large`, naming a filter |
| Observed numbers | They equal the mesh's values for the same process, worker and decision. They are absent without `observed`, and never present for a node the caller may not see |
| Fail closed | An authorizer error answers 503 with no partial content, as the query does |
| Audit | One line per projection, without content |
| Off means absent | Without `--knowledge`, the route is 404 and the MCP tool is not listed |
| Measurement | The projection at 10⁵ nodes with the real adapters (the deep estate of `BenchmarkKnowledgeDeepEstate`): p99 recorded, with the gate of the opening paint below |

**Browser** (Playwright, in `e2e/`).

| Case | Test |
| --- | --- |
| Switched by the server | The view is offered with `knowledge: true` and absent without it |
| Paint time | The same test shape as the starmap's: 400 nodes, opened, every node drawn. The gate is the same wall time as the starmap's test measures in the same run, not only its 15 s ceiling |
| Search and filter, hover adjacency, impact to a depth with stops, exports, saved views | One spec each, mirroring the starmap's specs |
| The asserted layer | Verified, unverified and disputed are drawn apart, a rejected statement never appears, and `verifiedOnly` hides the rest |
| The statement panel | It shows source, chain and verifications. A literal that contains HTML or instructions is shown as text |
| Authorization | A hidden node is not drawn and not counted. A walk that stopped at one shows the stop |

**The visual review.** After the last UI PR, screenshots of every state go to the owner. That is a judgment, recorded as one (ADR-0420 §7).

## 7. The pull requests, in order

Every PR:
- is small and mergeable alone
- is based on `main` (never stacked) and test-first
- passes the full check sequence of `AGENTS.md` and, for UI PRs, the Playwright suite
- states its scale-out assessment

New Go code needs about 100% statement coverage, because the repository's floor is tight.

### PR 0 — Mockups, for the owner's approval

- **What.** Mockups of every state of the view:
  - opening at the starmap's altitude
  - each layer switched on
  - a clustered estate
  - search
  - an impact walk with a stop
  - the asserted layer with the three verification marks
  - the statement panel
  - the switched-off page
- **How they are shown.** As a page the owner can open, with screenshots in the PR.
- **Done:** the owner approves them, or asks for changes. No UI code is written before that.
- **As done (2026-12-10).** The mockups were shown as a design canvas with one artboard per state, and the owner approved them without changes. ADR-0591's As built section lists the states.

### PR 1 — The projection route and its MCP tool

- **Files.** `api/knowledgeprojection.go` with its tests, plus the clustering, re-expressed over index nodes (the mesh's rules, not its types).
- **Done:** every server row of §6 except the observed numbers.

### PR 2 — Observed numbers on query and projection answers

- **Files.** `api/knowledgeobserved.go` with its tests.
- **Done:** the observed rows of §6. Answers without `observed` are unchanged.
- **As done (2026-12-10).** ADR-0591's As built section records what was built, and the end-to-end test compares the numbers with the starmap's.

### PR 3 — The view's frame

- **What.** The route `#/graph`, the menu entry switched by `info.knowledge`, the switched-off page, and the projection drawn at the opening altitude with layers and clusters.
- **Done:** the browser rows "switched by the server" and "paint time".
- **As done (2026-12-10).** The owner approved screenshots of the real view first. Both rows pass: the view paints 400 nodes in a median of 95–106 ms, against the starmap's 606–621 ms in the same run. ADR-0591's As built section records it.

### PR 4 — Search, filters, hover adjacency

- **Done:** the browser specs for these features.

### PR 5 — Impact as a server query

- **What.** Presets of steps per kind, stops and the partial marker drawn.
- **Done:** the impact spec and the authorization spec.

### PR 6 — The asserted layer and the statement panel

- **What.** Verification marks, `verifiedOnly`, `validAt`, and the panel with its link to the verification task.
- **Done:** the asserted-layer and statement-panel specs.

### PR 7 — Exports and saved views

- **Done:** the export and saved-views specs.

### PR 8 — Measurements, the visual review, As built

- **What.**
  - The projection benchmark with the real adapters.
  - The paint-time comparison with the starmap in the same run.
  - Screenshots of every state for the owner's review.
  - The As built entries of ADR-0420 and the draft.
  - A section in `docs/knowledge-engine.md`.
- **Done:** the owner reviews the screenshots and the numbers, and accepts this part.

## 8. The later parts of AKE7

Each needs its own approval. None is authorized by approving this part.

- **Part B, knowledge in the view.**
  - What: asserting, proposing and importing from the view, and the verification decision in the statement panel. It reuses the routes of AKE10 and their rules.
  - Gate: part A accepted, and mockups first.
- **Part C, the drill into the run graph** (ADR-0420 step 6).
  - What: a route over `rungraph` with ADR-0404 §9's memory budget, its refusal and narrowing, then a number in the view opening the run graph scoped to that node.
  - Gate: part A accepted, and ADR-0404's budget decided as a setting.
- **Part D, the CDA nodes.**
  - What: `technical-capability`, `worker-type-operation` and their edges.
  - Gate: CDA4 amends ADR-0420 (CDA open decision 3).
- **Part E, IAE's PDP.**
  - What: `objectauth.Intersect` with IAE's decisions.
  - Gate: IAE3 lands.
- **Part F, the parity review and the starmap's replacement** (ADR-0420 step 7).
  - What: the whole §7 bar, including the estate view across installations, then the starmap's route pointing at the new view and its code retired in the same change.
  - Gate: parts A and C, and a decision on whether the knowledge engine is on by default. Until it is, the starmap cannot be replaced, because the view exists only with the engine.

## 9. Owner decisions (2026-12-09)

The owner approved this part on 2026-12-09 and accepted all four recommendations. That authorizes the pull requests of §7 in their order, one at a time, beginning with the mockups of PR 0. No UI code is written before the owner has approved them.

- **Q1. Is the view switched by `--knowledge` alone?**
  - **Decision (as recommended):** yes. The engine is off by default, so it already is the flag ADR-0420 §7 asks for.
  - Alternative: a second switch `--graph-view`, so that an installation can run the engine without offering the view.
- **Q2. A new renderer, or the starmap's code reused?**
  - **Decision (as recommended):** a new module written against the projection answer, with the starmap untouched. ADR-0420 §9 allows only fixes to the starmap until the bar is met, and extracting shared code from 6,700 lines would change it.
  - Cost: some duplication of layout and drawing, until part F retires the starmap.
  - Alternative: extract the layout and the SVG primitives into shared modules first, at the risk of changing the starmap.
- **Q3. Hidden nodes in the projection: left out, or greyed?**
  - **Decision (as recommended):** left out and not counted, as the knowledge search does (ADR-0589).
  - How it differs from the starmap: the starmap draws a restricted node as a grey placeholder, and that also shows how many hidden nodes there are.
  - In a walk, a stop mark still says where the walk stopped (ADR-0420 §8).
  - Alternative: grey placeholders as in the starmap, which ADR-0589 would then have to allow for projections.
- **Q4. Observed numbers only on request (`"observed": true`)?**
  - **Decision (as recommended):** yes, so the knowledge routes stay as fast as measured and agents get numbers only when they ask.
  - Alternative: always on in the projection, and on request in the query.

## 10. Residuals and risks

- **The bar's paint time.** The view draws from a server answer that also authorizes every node. The opening may take longer than the starmap's, which reads the mesh. PR 3 measures it in the same run as the starmap test. If it misses, the bar is not met, and the view stays beside the starmap.
- **Two landscape views.** Until part F there are two views, with two renderers and two code paths for the same estate. The starmap gets only fixes, so the duplication does not grow on its side.
- **The engine off by default.** As long as the engine is opt-in, so is the view. Replacing the starmap needs the decision in §8 part F.
