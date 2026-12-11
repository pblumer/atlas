# ADR-DRAFT: The starmap draws a large landscape on a canvas

- **Status:** Accepted (2026-12-11, by the programme owner, approving the mockup and the starmap as the first view)
- **Implementation:** Landed
- **Date:** 2026-12-11
- **Deciders:** programme owner (pblumer)

## Context and problem statement

The starmap draws up to 400 nodes and collapses to applications above that (ADR-0211 §7). The 400 is measured: the SVG layout compares every node with every other one, so 400 nodes paint in about a second and 800 in more than two.

On atlas.blumer.cloud the estate passed 400 on 2026-12-03, when about 55 applications arrived with three artifacts each. Since then the starmap shows only 126 application circles and no edges, because a collapsed picture has none. The owner asked for more than 400 nodes, pointing at Obsidian's graph view: thousands of nodes, quick to zoom, a hover that lights a node's neighbours. The owner approved a canvas mockup and chose the starmap as the first view to get it.

ADR-0211 §7 names server-side layout as the fallback if the browser budget falls short. The budget fell short, but the cause was the algorithm and the DOM, not the browser.

## Decision drivers

- **Show the whole estate**, not a count per application.
- **No toolchain and no CDN** (ADR-0012). The layout and the drawing are plain modules in `api/web`.
- **Everything at or under 400 stays as it is.** The SVG carries shapes, notation marks, keyboard focus and export, and its tests stay valid.
- **One starmap.** Selection, impact, search, drilldown, pins, saved views and export behave the same on both pictures.
- **The budget stays measured** (ADR-0211 §7).

## Considered options

1. **A canvas above 400, laid out by Barnes-Hut in the browser.**
2. **Server-side layout** (ADR-0124/0127), with the browser drawing given positions.
3. **WebGL.**
4. **Keep 400 and improve the collapsed picture.**

## Decision outcome

Chosen option: **1**.
- Option 2 moves the cost onto the run loop's neighbour and still leaves thousands of SVG elements to restyle on every hover.
- Option 3 is not needed at this size: a canvas draws 10,000 nodes in about 5 ms.
- Option 4 keeps a picture with no edges, which the owner rejected.

### 1. Two renderers, one starmap

- **Up to 400 visible nodes:** the SVG, unchanged.
- **Above 400:** a `<canvas>` (`api/web/starmap-canvas.js`). The count is taken after the search, the types and the drilldown have narrowed the picture, so narrowing to 400 or fewer brings the SVG back.
- **The note.** Under the legend a note says that the picture is on a canvas and how to get the SVG back.

### 2. The canvas layout

- **The algorithm.** The model is d3-force's: many-body repulsion by Barnes-Hut (θ 1.2), springs along the edges and a pull to the centre. It runs in about 220 steps.
- **Hubs.** A spring to a node with more than 24 links is long and weak, so shared workers do not pull every process into the middle.
- **The starting placement.** Applications start on a sunflower and their nodes beside them.
- **The frame's shape.** The pull is weaker along the frame's long side, so the picture fills the frame.
- **Loose nodes.** A node with no spring gets twice the pull, as on the SVG.
- **Re-reads.** The positions of the last canvas picture are kept by node id. When at least 80% of the nodes already have a place, the layout starts from there and settles in 40 steps, so a live re-read barely moves anything.
- **Pins.** A pinned node stays where it was put.
- **Determinism.** The layout is seeded, so the same landscape gives the same picture.

### 3. The canvas drawing

- **Shared state.** Selection, impact, hover, search context and pins are the starmap's own; the canvas only draws them.
- **Batching.** Every edge is one path, and nodes are batched by colour.
- **Node size.** Nodes keep the SVG's radius and colours, read from the stylesheet so the theme applies. A node keeps a minimum on-screen size that grows with its radius, so an application stays visible zoomed out. Its shape (square, triangle, hexagon …) appears once it is 6 px or larger on screen.
- **Severity.** Critical and attention show as a coloured ring.
- **Hover.** Pointing at a node lights it, its edges and its neighbours.
- **Selection.** Selecting a node lights its impact.
- **Names.** Names are drawn in screen pixels, the most important first, and a name that would overlap another is left out.
- **Interaction.** The node under the pointer is found by distance. Click, Ctrl-click, double-click to drill in, dragging a node to pin it, panning and the wheel all work as on the SVG.
- **Export.** The SVG and PNG exports draw the canvas picture as SVG, every node where the canvas put it.

### 4. The budget

`meshMaxNodes` rises from 400 to **3000**. Measured in Chromium on estates shaped like a real one:

| Nodes | Edges | Layout | First paint |
|---|---|---|---|
| 618 | 1,984 | 277 ms | 756 ms |
| 2,256 | 8,048 | 1,111 ms | 1,707 ms |
| 2,802 | 10,040 | 1,173 ms (Node) | — |
| 4,440 | 16,108 | 1,864 ms (Node) | — |

Above 3,000 the starmap still collapses to applications and says so.

### Consequences

- **Positive:** the estate on atlas.blumer.cloud is drawn whole again, with its edges. Hover and zoom stay fast at thousands of nodes, and a re-read keeps the map in place.
- **Negative:**
  - On the canvas a single node cannot take keyboard focus. The search, the findings and the ranking reach any node, and the canvas's label says so.
  - The canvas does not draw the notation's relationship marks, nor the heartbeat of a critical node; it draws a ring instead.
  - A pin made on the SVG keeps its coordinates on the canvas, whose world is a different size.
- **Unchanged:** the SVG and everything it does at or under 400 nodes, the collapsed answer above the budget, and the server's derivation.

## Links

- Amends [ADR-0211](0211-panorama-derived-landscape-mesh.md) §7: the budget, and the renderer above 400.
- Respects [ADR-0012](0012-web-ui-app-shell.md): buildless, CDN-free.
- [ADR-0402](0402-one-estate-several-nodes.md) and [ADR-0404](0404-the-whole-graph-can-be-walked.md) reason from the 400-node budget; their arithmetic now has 3000 to work with.
