# ADR-0591: Atlas Graph — the successor view on the knowledge engine, its projection and its observed numbers

- **Status:** Accepted (2026-12-09, by the programme owner's decision after the merge of #1875)
- **Implementation:** Not started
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

- [ake7-atlas-graph.md](../architecture/knowledge-engine/ake7-atlas-graph.md)
- [ADR-0420](0420-one-graph-model-several-projections.md), [ADR-0589](0589-knowledge-query-model.md), [ADR-0587](0587-knowledge-engine-security.md), [ADR-0211](0211-panorama-derived-landscape-mesh.md), [ADR-0404](0404-the-whole-graph-can-be-walked.md)
