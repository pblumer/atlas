# ADR-DRAFT: The clustered estate as a map of applications and a list

- **Status:** Accepted (2026-12-11, by the programme owner, choosing the map with the list as a switch)
- **Implementation:** Landed
- **Date:** 2026-12-11
- **Deciders:** programme owner (pblumer)

## Context and problem statement

Above 400 visible nodes the projection answers clusters, and the Atlas Graph draws them as bubbles on a grid (ADR-0591 §1, As built of 2026-12-10). On atlas.blumer.cloud that picture says little:
- **It clusters too little.** 480 nodes fall into 122 clusters of about four nodes each, so nearly every bubble looks the same.
- **The nodes of no application become hubs.** All 71 decisions are one bubble and all 22 workers another. Nearly every application has a line to each, and the fan of lines hides everything else while saying only that most applications use some decision.
- **Place means nothing.** The grid sorts by size, so neighbours are not related and lines cross the whole picture.
- **Names are missing.** The first row's names overlap, and the other rows have none.

The owner judged the overview not meaningful on 2026-12-11 and chose between two mockups.

## Decision drivers

- **Show how applications hang together**, not that they exist.
- **Nothing hidden leaks** (ADR-0591 §1): every number and every line rests on visible nodes and edges only.
- **The answer stays bounded by the estate**, not by its population (ADR-0403 rule 2).
- **One answer, two pictures.** The map and the list read the same projection.

## Considered options

1. **A map of applications, with a list to switch to.**
2. **The bubbles, with the hubs removed.**
3. **A list only.**

## Decision outcome

Chosen option: **1**. Option 2 keeps the grid, where place means nothing. Option 3 loses the picture of what depends on what, which is the reason the view exists.

### 1. The answer

The clustered answer of `POST /api/v1/knowledge/projection` gains two fields; nothing it had changes:
- **`clusters[].kinds`:** the visible nodes of the cluster by kind. They add up to its `size`.
- **`linked`:** every visible node of no application that a drawn edge joins to an application cluster, with its kind, its name and those clusters. A decision used by three applications is one entry naming three clusters.

With `"observed": true` the clustered answer's `observed` block gains **`clusters`**: per application cluster, the sums of its visible processes' live and completed instances and incidents, and the worst of their severities. Before, a clustered answer carried no observed numbers.

### 2. The map

- **Only applications are drawn.** Each is a card with its name, its nodes by kind and what it is linked to by kind ("9 decisions · 4 workers").
- **A line** joins two applications when one calls the other (solid, with an arrow and the count) or when both are linked to the same node of no application that at most six applications share (dashed, with the count).
- **A node shared more widely** draws no lines. It is listed beside the map as used across the estate, since a line to everything says nothing.
- **Groups.** Applications joined by lines form a group, drawn as a box; the largest group comes first. Applications with no line are listed as chips below the map, the largest first.
- **Selecting** an application lists its neighbours and why they are neighbours, and offers to draw it alone or with its neighbours.
- **Severity** colours the card's border, as it rings a node.

### 3. The list

A switch beside the map shows the same applications as a table: one row each, a column per kind and per linked kind, the calls in and out and, with Observed, live instances and incidents. Every column sorts. When the modeled layer is drawn, rows are grouped by the capabilities the application is linked to. A filter narrows both the map and the list.

### Consequences

- **Positive:** the overview shows dependencies, and a reader finds an application by name in either picture.
- **Negative:** the clustered answer grows with the links between applications and shared nodes. It stays bounded by the estate's edges.
- **Unchanged:** the 400-node budget, the drawing of up to 400 nodes, and the refusal above 400 clusters.

## Links

- Amends the clustered state of [ADR-0591](0591-atlas-graph-view.md) (§1 and its As built of 2026-12-10).
- [ADR-0597](0597-knowledge-activity-nodes.md), [ADR-0403](0403-the-estate-graph-is-derived-from-the-log.md)
