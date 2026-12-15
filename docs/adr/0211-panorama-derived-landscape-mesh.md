# ADR-0211: Panorama's derived landscape mesh and notation projections

- **Status:** Accepted (amended 2026-08-31 — §11 splits P2.5c's P4 dependency per
  state instead of holding the whole stage behind it; amended 2026-09-01 — §7 lays
  the graph out in a world of its own size rather than in the viewport, and names
  by magnification rather than by node count; amended 2026-09-02 — §7 lets the
  reader arrange the landscape by hand, and sizes a node by its connectivity as well
  as by its kind; amended 2026-09-02 — a drag moves the neighbourhood rather than
  the landscape, and a filter keeps one hop of context around every match; amended
  2026-09-02 — §7 gains saved views, a findings list, and a heartbeat on the nodes
  that have one, and §4's node carries its incident count; amended 2026-09-02 — a
  node can be drilled into, and a finding names the element the work is parked on;
  amended 2026-09-02 — §7 gives each kind its own outline; amended 2026-09-02 — the
  landscape draws deployment targets, so §4's unreachable and stale are producible
  on it and what a payload declares unproducible is derived from what it drew; amended
  2026-09-02 — §10 gains the landscape's own export, which has only one class, and
  the mesh payload carries the observation time that export has to render; amended
  2026-09-02 — §6's impact answer gains a severity breakdown, the names of the
  nodes in it, and a ranking of every node's radius, and states why "is this the
  only way" is not a question this graph can be asked; amended 2026-09-03 — §7's
  legibility half gains canvas ink, a fit that frames the picture rather than the
  world, and a reachable chrome corner, and §8's projection is extended to the
  derived landscape under the same four constraints; amended 2026-09-03 — §8's
  ArchiMate projection becomes an exportable document under stated conditions,
  replacing the previous amendment's blanket refusal, and the mapping moves to the
  server; amended 2026-09-04 — §6's impact question can be asked about several nodes
  at once, as the maintenance window it is, and states why the union is walked rather
  than the individual answers added; amended 2026-09-04 — the view is called Starmap
  in the product, and this record keeps its own vocabulary; amended 2026-09-04 — a
  process node can carry the engine's instance tally, under four rules that keep an
  unread counter from reading as an idle process; amended 2026-09-04 — the canvas has
  no edges: the world is a budget for the layout rather than a fence around the
  arrangement; amended 2026-09-04 — a drilldown is a path through the estate rather
  than a single place, carried in the header, in a saved view and in the export's
  scope; amended 2026-09-04 — §6's depth is a number somebody types beside an "all",
  rather than a shortlist that answers at two distances; amended 2026-09-04 — §7's
  frame is observed rather than measured once, so a picture laid out before the canvas
  had a box corrects itself; amended 2026-09-07 — framing is measured on every view
  write rather than only on a re-layout, and §4's two channels are drawn in screen
  units so a finding stays visible at the size §7 budgets for; amended 2026-09-07 —
  the pull that gives the graph its shape is aimed at the canvas's shape rather than
  assumed, so the picture fills the frame it is fitted to; amended 2026-09-07 — a name
  is written wherever there is room around its node rather than always under it, and
  left unwritten where there is none; amended 2026-09-07 — the structural greys and
  the kind fills are drawn at a weight and a strength the canvas can carry, measured
  against WCAG 2.1's 3:1 for a graphical object; amended 2026-09-07 — a double-click
  goes inside, and for a process and a decision the inside is their Operations view
  rather than a smaller starmap around them; amended 2026-09-10 — §8's picker offers
  ways of *drawing* rather than only vocabularies: the running tally leaves its
  checkbox for an entry in that list and sizes the nodes by how much is running on
  them, and the incident count and the age of the oldest one are offered beside it as
  the same choice about different quantities; §6's ranking column follows whichever
  weighting is chosen, with the blast radius kept as the second number on a row;
  amended 2026-09-10 — §7's picture states when it was read and re-reads itself on a
  cadence paced by what the derive costs, and the server reads its structure once for
  every reader while reading each one's health and visibility afresh; amended
  2026-09-10 — §7's cache holds nothing a visibility decision reads either, so a
  revocation takes effect on the next request as it does everywhere else)
- **Implementation:** Landed
- **Date:** 2026-08-31
- **Deciders:** Atlas maintainers

## Context and problem statement

[ADR-0189](0189-panorama-architecture-modeling-and-live-overlays.md) established
Panorama as a standards-based architecture workspace: an ArchiMate 3.2 model held in
the Open Group Exchange format, Atlas bindings as namespaced properties, and a
separate observation projection for runtime facts. Its delivery slices run P1
(architecture model, shipped), P2 (ArchiMate editor, read-only canvas shipped), P3
(bindings), P4 (live observations), P5 (landscape intelligence).

Everything ADR-0189 describes is **drawn**. A view exists because a person placed
elements on it. That leaves three questions unanswered, and they are the ones a user
actually arrives with:

1. **What does Panorama show on an instance where nobody has modeled anything?**
   Today: nothing. The value of the whole surface is gated behind a modeling effort
   that has to be paid up front, before any of it pays back. Every standalone
   architecture tool has this same cold-start problem, and Atlas has the one thing
   that could avoid it — it already knows its own process applications, deployed
   processes, call activities, workers, job types, releases, and deployment
   targets. The structure is *present*, not hypothetical.

2. **How does a user get from "the landscape" to "this instance is stuck"?** Atlas
   has a live BPMN overlay (Operations) and a token replay
   ([ADR-0065](0065-multi-token-process-replay.md)), but nothing above them. There
   is no navigational path from a whole-system view down to a running token, and no
   statement of which view owns which altitude — so the next feature that needs a
   process picture is as likely to build a second one inside Panorama as to reuse
   the one that exists.

3. **Can a user see the landscape in a notation other than ArchiMate?** C4 in
   particular is what a large share of the audience reads. ADR-0189 §7 forbids
   treating notations as renderer themes over one model, and is right to: a C4
   Container and an ArchiMate Application Component are not the same concept, and a
   toggle that pretends otherwise exports semantically false diagrams under a
   standard's name. But "forbidden as a theme" was never meant to settle "forbidden
   entirely", and the question has not been answered either way.

A fourth question is created by answering the first. A derived whole-instance graph
crosses the sharing boundary that ADR-0189 deliberately reused: Panorama models are
owned by one process application and inherit its scope
([ADR-0071](0071-sharing-scopes.md), [ADR-0128](0128-process-applications.md)). A
graph "of the whole instance" either shows a viewer resources they may not see, or
shows each viewer a different, silently incomplete graph. An incomplete mesh is
worse than a small one, because nothing in the picture says it is incomplete.

The question this record settles: **does Panorama gain a derived, whole-instance
landscape graph in addition to its drawn views — and if so, where does it get its
structure, its colors, its authorization, and its notations?**

## Decision drivers

- Be useful on an instance where no architecture model exists yet.
- Keep declared intent, Atlas bindings, and runtime observation separate — the
  three-way distinction ADR-0189 exists to protect — while showing them together.
- Never let a viewer's sharing scope silently subtract from a picture that claims to
  be complete.
- Do not weaken the honesty of ADR-0189 §6's seven observation states in order to
  get a simple traffic light.
- Terminate the drilldown in the views Atlas already has, rather than growing a
  second BPMN renderer inside Panorama.
- Stay buildless and CDN-free ([ADR-0012](0012-web-ui-app-shell.md)) at whatever
  graph size we claim to support.
- Preserve the engine invariants: nothing here enters the WAL, `applyToState`, or a
  processor.
- Let a second notation be read without letting it be authored, and without claiming
  a fidelity we have not tested.

## Considered options

### Where the mesh gets its structure

1. **Render the ArchiMate model as a graph.** One source of truth, no new
   derivation. But it inherits the cold-start problem whole: an unmodeled instance
   renders an empty mesh, and the edges are only as true as the last person to draw
   them.
2. **Derive the graph from Atlas's own resources; overlay the model onto it.** The
   graph exists on first boot, and its edges are facts (a call activity *is* a
   dependency) rather than claims. The model becomes an annotation layer that says
   what the resources *mean*.
3. **Two unrelated surfaces — a derived graph and a drawn model, side by side.**
   Avoids all correlation questions, and forfeits the entire point: knowing that a
   modeled component has no deployed implementation is the answer users want.

Option 2 is selected.

### How a second notation is offered

1. **Notation as a renderer theme.** Rejected by ADR-0189 §7, and rightly.
2. **A full second authoring notation** with its own metamodel, palette, validation,
   and interchange — what ADR-0189 §7 reserves for UAF.
3. **Read-only projection from ArchiMate under a declared mapping, with loss
   reported.** Not a theme, because it is one-directional, never authored, never
   round-tripped, and states what it dropped.

Option 3 is selected for C4 only.

### Where the mesh lives in the shell

1. **Replace the app's start page.** Maximum prominence.
2. **Panorama's own entry view, plus a Console tile, plus a per-role start-page
   setting.**
3. **A tab inside the existing model library.** Minimum disruption, minimum
   discoverability.

Option 2 is selected.

## Decision outcome

### 1. The landscape mesh is derived, and the model annotates it

Panorama gains a **landscape mesh**: a force-directed graph of the Atlas instance,
computed from resources Atlas already holds. It is a projection, never a stored
document, and it is never written back to any ArchiMate XML.

The first derivation covers:

| Node kind | Source |
|---|---|
| Process application | the process-application store ([ADR-0128](0128-process-applications.md)) |
| BPMN process | deployed processes, grouped under their application |
| Worker | the configured workers (the connector store, ADR-0203) and their placements |
| Job type / Worker Type | job type registry and Worker Type metadata |
| Deployment target | the target store |
| Release | the release store |
| DMN decision | the DMN registry |

and the following edges, each of which is a **fact Atlas can point at**, not a drawn
assertion:

- process → process, from call activities;
- process → worker / job type, from service-task placements;
- process → decision, from business-rule-task bindings;
- application → release → deployment target, from release and target records;
- application → process / worker / model, from artifact ownership.

The mesh has **no persistence of its own**. It is computed on request from
design-time stores and existing query endpoints, all reached through the API run
loop ([ADR-0147](0147-splitting-the-api-server-object.md)), and held in a bounded,
expiring cache. It does not enter the WAL, `applyToState`, snapshots, or recovery.
Remote calls, when live status is layered on, follow ADR-0189 §6 exactly: server-
side, outside the run loop, bounded concurrency and deadlines, per-target isolation.

An ArchiMate model **annotates** this graph through the P3 bindings. A bound element
contributes its name, layer, documentation, and relationships to the node Atlas
derived. This produces the two comparisons that justify the whole feature:

- a **modeled but not present** element — declared architecture with no
  corresponding Atlas resource; and
- a **present but unmodeled** resource — ADR-0189 §6's *discovered but unmodeled*,
  now with a place to appear.

### 2. Derived and modeled content are visually distinct, always

A node's provenance is part of its rendering — derived, modeled, or both — and is
never inferable only from context. A single legend states the three cases. The mesh
also carries an explicit mode control: *what Atlas found*, *what was declared*, or
*both, compared*. A blended picture with no provenance marking is exactly the
conflation of declared intent and observed fact that ADR-0189 was written to
prevent, and is refused here for the same reason.

### 3. Authorization: a filtered mesh must say that it is filtered

The mesh is computed **per requesting principal** against the existing sharing scopes
(ADR-0071), never once and shared across viewers. Resources the principal may not see
are excluded from node and edge data — no names, no ids, no counts that would let
them be inferred.

Where exclusion breaks a path the viewer *can* otherwise see — a visible process
whose call activity targets a process in an application they cannot see — the mesh
renders an explicit **restricted** placeholder node carrying no identifying
information beyond its kind. The edge is drawn to it. The alternative, dropping the
edge, produces a graph that looks complete and is not; a viewer would read "this
process depends on nothing" from an absence that means "you may not see what it
depends on". The count of restricted nodes is shown in the legend so the incompleteness
is a stated fact rather than a discovery.

### 4. Status: three severity classes over seven states, never instead of them

ADR-0189 §6's seven observation states remain the model and the API contract:
healthy, degraded, not ready, unreachable, stale, unbound/unknown, discovered but
unmodeled. The mesh does not replace them with a traffic light.

For zoom-out legibility the mesh aggregates them into three **severity classes** —
`ok`, `attention`, `critical` — under a mapping fixed in one place and shown in the
legend. Two rules govern it:

- *unreachable* and *stale* map to `attention`, never to `critical`. "I do not know"
  and "it is broken" are different findings, and a picture that renders them alike
  loses its credibility on the first network fault, at exactly the moment it is being
  relied on.
- *unbound/unknown* is its own neutral rendering, not a severity. Most nodes in a
  young landscape are unbound; coloring them as a problem makes the whole mesh a
  problem.

Aggregation to a parent node is **worst-of**, and is never shown without its reason:
a node that inherits severity from a descendant states which descendant and why on
hover and in its detail panel. An unattributed red parent tells a user that something
is wrong somewhere, which is not actionable and trains them to ignore it.

Severity is carried by border, badge, and shape. ArchiMate layer fills are not
recolored (ADR-0189 §6), and color is never the sole channel: every severity is
distinguishable without color perception, and the legend is text.

### 5. Four altitudes, two of which already exist

The drilldown is defined as four levels, and Panorama owns only the first two:

| Level | Content | Owner |
|---|---|---|
| L0 Landscape | the derived mesh across the instance | Panorama (new) |
| L1 Application | one application's processes, workers, data, decisions, releases | Panorama (new) |
| L2 Process | BPMN diagram with live overlay | **Operations, existing** |
| L3 Instance | token replay and causal lineage ([ADR-0065](0065-multi-token-process-replay.md)) | **Operations, existing** |

Panorama **must not** render a BPMN diagram. L1 links into the existing views; it
does not reimplement them. This is stated as a decision and not left to taste,
because the cheapest wrong turn available here is a second, diverging process
renderer that starts as "just a preview".

### 6. Navigation is search-first, not click-only

Filter and full-text search over the mesh (by kind, application, severity, binding
state, name) are acceptance criteria for the first slice, not later polish. A graph
of a few hundred nodes is not navigable by clicking, and the size at which the
feature stops working is not the size at which it stops being shipped.

**Impact analysis is part of the first mesh slice**, moved forward from ADR-0189's
P5: selecting a node reveals its dependents and dependencies to a chosen depth
("what breaks if this worker is down"). This is the capability a graph has and a
diagram does not, and the edges it needs are the ones §1 already derives — deferring
it would ship the cost of the mesh without its distinctive payoff. The remainder of
P5 (desired-versus-observed drift over time, Prometheus/OpenSearch history) is
unaffected.

> **Amendment (2026-09-01): the graph is laid out in a world, not in the window.**
> §7 below asks the mesh not to render "an unusable hairball". It was producing one
> well inside its own budget, and the cause was arithmetic rather than density: the
> layout settled inside the viewport and was then scaled to fill it, and that scale
> moves *positions* while radii stay fixed. Any graph whose settled extent exceeded
> the frame was therefore compressed into it with its circles left at full size —
> which guarantees overlap, and guarantees more of it with every node added.
>
> The graph is now laid out in a world sized from its own content, with each node
> allocated personal space beyond its circle, and the viewport is a window onto that
> world. How much of that world the nodes occupy was settled by measuring rather
> than by taste, and the two goals turn out to be the same one: tightening it until
> the space stops reading as empty is also what shrinks the world enough for the
> names below to be legible at the opening view. The opening view still shows the whole landscape, as it must; reading it
> closely is what the zoom and pan already built for §7 are for. The separation
> guarantee is re-established *after* the fit, in the coordinates the circles are
> actually drawn in, because that is the only place it means anything.
>
> Two consequences follow, and both replace a rule that was standing in for the
> crowding rather than for a real constraint:
>
> - **Names are decided by magnification, not by node count.** The old rule painted
>   every name below about twenty-five nodes and only the applications above it.
>   Names collided because the graph was compressed, so the count was a proxy for
>   the defect above. With room beside every node, the honest question is whether
>   the text is large enough on screen to read — so a name appears when it is, and
>   zooming is what brings the rest out. Applications cross the threshold first,
>   because "where is Billing" has to be answerable before the detail is.
> - **Adjacency is shown on hover.** §6's impact analysis answers what breaks if a
>   node goes down, transitively, and needs a click. "What does this one touch" is
>   asked far more often while reading, so pointing at a node lifts its immediate
>   neighbours and the edges to them and lets the rest fall back. One hop
>   deliberately: the transitive answer is what selecting is for, and a hover that
>   lit half the landscape would be a worse version of it rather than a second tool.
>   Nothing is re-laid-out and nothing is re-rendered, so the picture cannot move
>   under the pointer while it is being read.

> **Amendment (2026-09-02): the arrangement is the reader's, and size says how
> connected a node is.**
> Two more things §7's legibility half was missing, and both of them are about what
> the eye does with a few hundred circles before it reads any of them.
>
> - **Nodes can be picked up.** The layout answers "where does this graph want to
>   sit", which is the right first answer and never the last one: the person reading
>   it knows things the simulation does not — that these four belong together, that
>   this hub should be out of the way — and until now had no way to say so. Dragging
>   a node moves it and the graph rearranges itself around it, which also makes
>   adjacency visible in the motion rather than only in the lines. A dropped node
>   stays dropped: this simulation settles once rather than running continuously, so
>   releasing a node back into it would put it straight back where it started and
>   make the whole gesture pointless. It is *pinned* instead — marked on the node,
>   because a node that is not where the layout put it is a fact about the picture
>   and hiding it would make the arrangement look like the simulation's own answer —
>   and undone one node at a time or wholesale. While anything is pinned the fit is
>   skipped, because fitting rescales every position and would slide the pins off the
>   spots they were dropped on; that is the trade, and the arrangement is worth more
>   than the last few percent of margin. The arrangement survives filtering and
>   selecting, and it is not stored: nothing on this view is (§2). The same step is on
>   the arrow keys for a focused node, because a convenience only some people can have
>   is not one.
>
> - **Size carries connectivity as well as kind.** Kind alone made every process the
>   same size, so the one that half the landscape hangs off looked exactly like a leaf
>   — and finding it meant clicking through until the impact panel said so. A node is
>   now drawn at its kind's floor plus however far its dependency count carries it up
>   that kind's band, logarithmically, because the difference between one dependency
>   and four is the one worth seeing and the difference between forty and fifty is not.
>   The bands are closed: the largest process is smaller than the smallest application,
>   so rank survives connectivity rather than competing with it, and size says two
>   things at once without either overwriting the other. Containment is not counted,
>   for the same reason §6 does not walk it — an application does not depend on the
>   processes it holds, and counting them would make every application a hub by
>   construction and say nothing. The reference degree is fixed rather than taken from
>   the graph on screen, so a node does not change size when a filter removes some
>   other node: its size describes the node, not the current screen.
>
> One consequence, and it was overdue: selecting a node no longer re-lays-out the
> graph. Impact analysis is an answer *about the picture on screen*, so the picture
> must not move while the answer is being given — and re-running a two-hundred-
> iteration simulation to toggle two classes was costing a few hundred milliseconds
> per click at the top of the budget.

> **Amendment (2026-09-02, second): a drag is local, and a filter keeps its
> context.**
> Three corrections to the two changes above, each of them a defect the first
> version shipped rather than a new idea.
>
> - **A drag moves the neighbourhood, not the landscape.** Dragging re-ran the
>   layout's own physics from the picture on screen. That looks reasonable and is
>   not: the picture has been *fitted* since it was simulated, and the fit rescales
>   every distance — so it sits nowhere near the simulation's equilibrium, and
>   restarting it there reorganises the whole landscape the moment a node is touched.
>   The reader lost the arrangement they were reading in order to move one node in
>   it. A drag now pulls only the edges that touch what is held, toward the lengths
>   those edges had at the instant of the grab, and resolves whatever the movement
>   ran into. Nothing else moves at all.
> - **The gesture belongs to the graph, not to the browser.** Three things went to
>   the browser instead: the canvas selected its own labels under a drag, a touch
>   drag was taken for a page scroll, and a drag that crossed the canvas edge dropped
>   the node at the boundary. Selection is off on the canvas, a node takes no
>   `touch-action`, and the pointer is captured — but only once the gesture is a
>   drag rather than a press, because capturing on the press retargets the
>   compatibility mouse events behind it and the click that *selects* a node is one
>   of them. For the same reason the press is never `preventDefault`ed.
> - **A filter keeps one hop of context.** A match on its own is a circle in an empty
>   field: it answers "does this exist" and nothing else, when the question somebody
>   types a name to ask is nearly always "and what is it attached to". The filter now
>   keeps the immediate neighbourhood around every match — one hop, because nearly
>   everything hangs off some hub and reaching through one drags most of the graph
>   back onto the screen. Context is marked as context, drawn more faintly and counted
>   separately in the header: a search that presented things which do not match the
>   search as matches would be a worse answer than the empty field it is fixing.
>
> Adjacency on hover (the 2026-09-01 amendment) also gained colour: a ring in the
> accent on each neighbour, outside the circle rather than a recolouring of it,
> because the body's own stroke is carrying §4's severity and painting over a red
> node to say "connected" would trade a finding for a hint.

> **Amendment (2026-09-02, third): a landscape somebody comes back to.**
> §7 has been about making one look at the landscape readable. These three are about
> the second look, and the tenth.
>
> - **Views can be saved.** Watching one node means filtering to it, zooming in and
>   arranging what is around it — and a reload puts all of that back to the whole
>   landscape. A saved view is that setup with a name on it: the filter, the
>   direction and depth, the node being watched, the magnification and the
>   arrangement. It is stored in **this browser**, where every other piece of
>   remembered UI state in Atlas lives, and the panel says so: these views are not
>   shared and do not follow anybody to another machine. A stored resource with an
>   owner, an access rule and a sharing scope is a decision about the product; this
>   is a way of not re-zooming, and conflating the two would have shipped the first
>   under cover of the second.
>
>   What is *not* saved is the graph. The landscape is derived and changes as things
>   are deployed, so a view is a way of looking rather than a snapshot of what was
>   there — which is why what it stores is fractions of the world rather than
>   coordinates, and why a view watching a node is re-centred on wherever that node
>   is *now*. A view whose node has since gone opens and says so, rather than framing
>   the empty space where it used to be.
>
> - **The findings are a list as well as a picture.** The mesh marks every node with
>   something wrong with it, and on four hundred circles that is not the same as being
>   able to read them: finding three red dots means hunting, and hunting is what
>   somebody does instead of noticing. The same findings are now an index beside the
>   picture, worst first, each with its state, its incident count and the sentence
>   behind it, and clicking one selects and frames it. An empty list says explicitly
>   that it is not a claim that everything is well — most nodes in a young landscape
>   are unobserved, and §4 has always required that distinction of the colours.
>
>   §4's node gains **Incidents**, the count the engine already holds against a
>   definition. It is the number behind the reason rather than a second opinion about
>   it: two degraded processes are not equally degraded, and the count says which to
>   look at first. It rides only on a process — an incident belongs to a token and
>   only a process has tokens — and is absent everywhere else, because "no incidents"
>   and "cannot have incidents" are different facts. A collapsed application sums what
>   is parked behind all of its children rather than reporting the worst one's number.
>
> - **A node with a finding beats.** Motion is the one channel left once colour, size,
>   shape and a glyph are each carrying something, and it is the channel the eye finds
>   without being pointed at it — which is what a view somebody glances at needs. The
>   worse the state, the *less* pulse, which is the metaphor read honestly rather than
>   backwards: a degraded process is still working and beats quickly and twice, like
>   something under strain; one that cannot do work beats once, slowly and heavily. A
>   landscape of quick pulses is busy and coping; a landscape of slow ones is in
>   trouble.
>
>   Each class keeps its own colour instead of both going red, because "it is broken"
>   and "something inside it went wrong" are the two findings this view exists to tell
>   apart. The beat is a ring of its own under the node, so the body's stroke goes on
>   carrying §4's severity and the fill goes on carrying the kind. And it is bounded:
>   past eighty beating nodes, and for anybody whose system asks for less movement,
>   the rings stay and stop moving. A landscape where two hundred things are wrong is
>   a picture of an outage, and two hundred simultaneous animations say less than a
>   still frame while costing far more to paint.

> **Amendment (2026-09-02, fourth): going into a node, and saying where it broke.**
> Two more, and they are the same act at two altitudes: getting from "something is
> wrong in this landscape" to "this task, this message".
>
> - **A node can be drilled into.** Double-clicking one reduces the landscape to it
>   and whatever is within the depth already on screen. The complaint it answers is
>   the one every large graph has: you find the thing you came for and it is still
>   sitting in four hundred circles of everything else. It is the *same cut* a search
>   makes — one walk, one idea of what a neighbour is — because two implementations
>   of "and its neighbours" would eventually disagree, and the difference would show
>   up as a picture that answers a slightly different question depending on how you
>   reached it. Direction is not consulted: "what is this attached to" includes the
>   application it sits in and the worker it calls alike.
>
>   A drilldown and the search box are two ways of asking the same kind of question,
>   so only one is ever in force — entering one clears the other. Two narrowings
>   compounding invisibly is how a picture ends up showing something nobody asked for
>   and nobody can undo. The way out is stated in the header beside the picture it
>   describes, and on Escape.
>
>   The double-click had a previous job — releasing one hand-placed node — and it
>   moved into the panel beside the node it is about. A gesture is something you have
>   to be told; a button on the thing itself is something you can see.
>
> - **A finding names the element the work is parked on.** "Three tokens are parked"
>   says there is a problem. "Three on the service task `charge-card`, and the last
>   one said 502 Bad Gateway" says where to go, and it costs the same read: the engine
>   already knows which element each incident is stuck on, because that is how it
>   resolves one. §4's node therefore carries **sites** beside its count — element id,
>   BPMN type, how many, and the message.
>
>   Four rules keep it honest. The element is named by its id and type rather than by
>   a label, because only user tasks carry a title in a compiled process and an
>   identifier that is sometimes there is worse than one that is always there — and
>   because it is what Operations shows, so the two name the same thing the same way.
>   The message is the first one seen at that element, not a summary of several:
>   inventing a combined sentence would be writing a message nobody produced. The list
>   is the worst few and stops there, because a landscape view is where somebody
>   decides *which* process to open, not where they triage eleven broken tasks. And a
>   collapsed application keeps the summed count but drops the sites: an element id
>   without the process it belongs to is not something anybody can act on, and a list
>   of them from six processes reads as one broken diagram.
>
>   The model overlay gets the same answer in one field — the worst site, on the
>   observation's detail — so a panel that says "degraded" can say where without
>   sending anybody to a second view.

> **Amendment (2026-09-02, fifth): each kind gets its own outline.**
> Colour on this view already carries the kind *and* ADR-0189 §7's layer meaning;
> size already carries rank and connectivity. Form was the one channel left, and a
> landscape of four hundred identical circles was spending it on nothing — so an
> application is a circle, a process a rounded square, a decision a triangle, a
> worker a hexagon.
>
> It is also the channel that survives what the others do not: a printout, a
> projector, and a reader who does not separate the hues. §4 already required that
> colour never be the only channel for *severity*; this extends the same discipline
> to kind, which had been relying on colour and size alone.
>
> Every shape is **inscribed in the circle the layout reserved for it** — no vertex
> further from the centre than the radius the simulation kept clear. That is what
> makes the change free rather than a new source of overlap: the separation guarantee
> is stated in circles, so a shape that never leaves its circle cannot break it. The
> shapes come out slightly smaller than the circles they replace, which is the right
> way round; the application stays the largest thing on screen.
>
> Two placeholders take the rule the other way. A **restricted** node stands for
> something real whose kind we may never learn, so it takes the one shape that is not
> any kind's — drawing it as a process would be a guess wearing the same clothes as a
> fact. An **unresolved** one is drawn in the silhouette of the thing that is
> *missing*: its id names the kind, the dashes already say it is not there, and the
> shape says what should have been.
>
> The legend is rendered by the same function the nodes are, so it cannot come to
> disagree with the picture it explains.

> **Amendment (2026-09-02, sixth): the landscape asks its peers.**
> §4 had two states it could never produce — *unreachable* and *stale* — and the
> reason was structural: everything the mesh drew was read from this server's own
> state while the request was being served, so nothing could fail to be contacted or
> go out of date. That was true and useless. An operator scanning the landscape for
> trouble could not see that a whole peer had gone away.
>
> The landscape draws **deployment targets** now. They are asked off the run loop,
> through the same cache and the same rules ADR-0189 §6's observation projection
> uses, so the two surfaces cannot come to disagree about whether a peer is stale or
> unreachable — they read one answer through one set of rules. A peer that stops
> answering is a node with a finding on it, and it beats like any other finding.
>
> Three things this pins down:
>
> - **The reach happens off the loop, and the shape enforces it.** The collector
>   hands back the landscape *and a closure* holding what it resolved while it was on
>   the loop — the target list, the credential each presents. Holding the single
>   writer across an eight-second timeout would stop every other design-time request
>   on the server (I3), so the test asserts the loop is free while the closure runs
>   rather than merely that it was called.
> - **What a payload declares unproducible is derived from what it drew.** A
>   landscape with a peer on it produces both states and declares neither; one
>   without still declares both, and names the deployment target that would change
>   that rather than only saying it cannot. A response that went on claiming
>   "unreachable cannot happen here" beside a target reporting exactly that would be
>   a contract nobody could rely on again.
> - **No edge is derived to a target.** A promotion is an act, not a stored
>   relationship: this server does not record which of its applications is running
>   over there, so a line from one to a target would be an assertion nobody made. It
>   sits beside the landscape rather than in it, which is what it is.
>
> A target carries its operator's name for it and nothing else — never the base URL
> or the credential reference. Those are this operator's map of where their
> infrastructure lives, and a landscape is opened by anybody with modeler access.

> **Amendment (2026-09-02): the impact answer says how bad and which, and the
> landscape ranks its radii without being asked about a node first.**
> The answer above was a count and a highlight, and both leave out what somebody
> acts on. Three additions, and one deliberate non-addition:
>
> - **How bad.** The radius is broken down by §4's severity classes: "twelve depend
>   on this — one critical, one attention, ten OK" is a different morning from twelve
>   quiet ones, and the count is identical in both. It is stated as triage and never
>   as cause. A node's class is what that node reports about itself; that three of a
>   worker's dependents are critical may be the worker's fault, may be why the worker
>   looks busy, or may be unrelated — and a panel that inferred causation from
>   adjacency would be wrong the first time anybody checked, which is once.
> - **Which.** The impacted nodes are named, worst first, direct before transitive
>   within a class. This is the findings list's argument applied to the impact
>   answer: on four hundred circles, "twelve depend on this" means finding twelve lit
>   dots, and hunting is what somebody does instead of noticing. Direct and
>   transitive are kept apart because they are different facts — the direct
>   dependents are the ones whose owners get told.
> - **Which node, out of all of them.** Impact analysis needed a selection, which
>   assumes the reader already suspects the right node; before a change, or on an
>   instance somebody has just been handed, that assumption is exactly backwards. The
>   walk therefore runs from every node and the results are ranked. It is O(N·E) over
>   the graph already in the browser, which §7's budget bounds — past it the payload
>   arrives collapsed to applications, so N is a few dozen precisely where it would
>   have cost the most. The ranking follows the direction and depth controls rather
>   than fixing its own question: two blast-radius numbers on one page measured
>   differently would be worse than one.
>
> **What is deliberately not built is "is this the only way".** The obvious next
> question — of the twelve, how many would *stop* rather than merely be affected,
> because this node is their only path — has one answer on this graph, for every
> node, always: yes. Every edge §1 derives names exactly one resolved provider. A
> call activity resolves through the deployment overrides to a single process, a
> service task names a single worker, a business-rule task a single decision; where
> the resolution fails the mesh draws *unresolved* rather than a second candidate.
> There is no fan-out to alternatives anywhere in the derivation, so "does this
> dependent have another way" is a label that never varies — and a label that never
> varies teaches a reader that the distinction exists when it does not. It becomes a
> real question the day the landscape derives something with more than one provider,
> and not before.
>
> One correctness fix travels with this, found while ranking every node: asking about
> a **restricted placeholder itself** used to report zero dependents and call the
> answer complete. Arriving at a boundary and standing on one are different — the
> nodes that point at a placeholder are in this caller's own picture, so they are
> walked — and "nothing depends on this" is the single claim §6 says a boundary must
> never be allowed to make. It now reports them, as a floor.

> **Amendment (2026-09-04): the impact question can be asked about several nodes at
> once, because a maintenance window is not one change.**
> Everything above answers "what breaks if *this* goes down". The question somebody
> actually brings to a change window is "what breaks if these three go down together",
> and it is a different question with a different answer: blast radii overlap, so
> three services that break twelve, nine and seven things do not break twenty-eight.
> A reader who has the single answer three times will add them, because that is the
> only arithmetic a page of three numbers offers.
>
> So the selection becomes a set, and the walk is seeded with all of it — the union
> is the thing computed and the individual totals are derived from it, which is the
> direction that cannot produce a number nobody could reach. Three rules follow, and
> each is a way the panel could otherwise lie:
>
> - **The members are not their own collateral.** A node in the window is going down
>   on purpose. Counting it among the things the window breaks inflates the answer
>   with the plan itself, so every total — the union's and each member's — excludes
>   the whole set.
> - **Both numbers are on screen.** "One at a time these come to 28; together 19" is
>   the finding; either number alone invites the other to be guessed, always by
>   adding. The difference is explained by a count of the nodes sitting in more than
>   one radius rather than by subtracting the totals, because past two members a node
>   reached by all of them is double-counted twice and "sum minus union" names a
>   number that is not the size of any set.
> - **A member the rest already takes down says so.** It changes nothing the window
>   does not already do, and somebody is otherwise about to write it into a change
>   request as though it did.
>
> A window naming a node that is not in this picture is refused rather than trimmed:
> planning around two of the three nodes somebody asked about is worse than declining
> to answer. The permission boundary carries through unchanged — one incomplete walk
> makes the whole window a floor — and §10's export carries the window in the stamp,
> because in a file the rings on three nodes are the whole point and there is no panel
> beside it to say so.

> **Amendment (2026-09-04): the frame is watched, not assumed.**
> §7's fit is a function of the canvas's box, and the view measured that box once, at
> the moment the markup entered the document. There are ordinary reasons it has no
> box then — a tab opened in the background does no layout at all, a container
> mid-reflow reports zero — and the measurement then falls back to a floor. The floor
> keeps the world from having zero area; what it cannot do is be *right*, because it
> is nearly square where the canvas is wide and the world takes the frame's aspect.
> The result was a correct graph laid out for a box it never had, letterboxed into a
> column of the canvas, and it stayed that way because nothing measured again:
> changing the notation, or anything else that repainted, "fixed" it.
>
> The surface is observed instead. Any change to the box the picture was laid out for
> — a late box, a late stylesheet, a font that resizes the chrome, a scrollbar, a
> resized window — repaints, debounced and guarded on the frame having actually
> changed so a repaint cannot chase its own tail. It replaces the window resize
> listener, which watched the wrong thing and outlived the view it painted.

> **Amendment (2026-09-07): framing is measured, not scheduled.**
> Watching the surface was necessary and not sufficient, and the report that followed
> said so: the picture still sometimes opened with the nodes huddled together. The
> reason is that the observer only ever asked for one thing — a *re-layout* — and a
> re-layout is the expensive half, so it is debounced. Every further resize reset that
> debounce. A page still settling around the canvas, a panel filling in, a scrollbar
> deciding, a window being dragged: while any of it continues, the re-layout never
> runs, and until it ran nothing recomputed the framing either. The viewBox kept an
> aspect ratio the canvas no longer had, preserveAspectRatio letterboxed the
> difference, and the whole drawing shrank into the middle of its surface with empty
> bands beside it — which is what a reader describes as the nodes being too close
> together.
>
> The two halves are separated. Framing is arithmetic on a bounding box, so it is done
> by *measuring*, on every write of the view and on the frame after every paint — a
> paint changes the page it is drawn on, and a taller page takes a scrollbar, so a
> picture can be settled for a box its own arrival destroyed. Re-settling stays
> debounced, now against the frame the layout actually used and with a ceiling on the
> wait, so a stream of resizes can no longer postpone it indefinitely. A notification
> that never comes now costs the arrangement of the nodes; it can no longer cost the
> shape of the picture.

> **Amendment (2026-09-07): a finding is drawn in screen units.**
> §4 gives a finding three channels — colour, a glyph, and a heartbeat — and two of
> them are strokes: the node's own outline, thickened, and the ring that beats under
> it. Both were drawn in world units, and §7's fit scales world units by whatever it
> takes to get the estate onto the canvas. So the two channels faded out in proportion
> to how much landscape there was to look at. Measured on the fitted view at a 1400px
> window: the red outline is 3.3 device pixels at twelve nodes, 1.0 at a hundred and
> sixty, and 0.73 at three hundred and twenty; the heartbeat ring 2.4, 0.73 and 0.52.
> Three hundred and twenty nodes is inside the four hundred §7 budgets for, so the
> channels were vanishing exactly where the picture stops being scannable by shape and
> a finding has to announce itself.
>
> Both are drawn with a non-scaling stroke now, as the edges and the hover halo
> already were. The rule behind all four is the same one §7 states about the fit:
> positions and radii are the picture and scale with it, and a stroke is a channel —
> it has to carry the same claim at every magnification, or it is a claim the view
> only makes when the estate is small enough not to need it.

> **Amendment (2026-09-07): the pull that shapes the graph is aimed, not assumed.**
> Looking at a real derived starmap once the framing was right showed the rest of the
> report. §7's fit scales both axes by one factor — stretching them independently
> would fill the frame by misreporting distance, and distance is the only thing a
> force layout is trying to say — so whatever shape the settle lands on is the shape
> that gets framed, and any difference from the canvas's own shape is left over as a
> band of empty canvas along one edge.
>
> The centring pull exists to stop that, by settling the graph into the shape of the
> space it has to live in. It was applying the frame's aspect ratio to one axis and
> its reciprocal to the other, which is that ratio *squared* between them. Measured on
> a 36-node estate: the graph settled at 2.8:1 whatever the canvas was — 1.4:1, 1.7:1
> and 2.1:1 all produced the same 2.8 — so at 1400x900 it filled 93% of the width and
> 55% of the height, crowded the nodes into that half, and left eight of their names
> overlapping while a third of the canvas stayed blank.
>
> A ratio cannot simply be corrected to the frame's, because the shape a settle
> reaches depends on the graph too: how much of it is one hub's spokes, how long the
> chains are, and — the common case, since an estate is not a graph anybody drew — how
> much of it is joined to nothing at all and placed by the pull alone. So the pull is
> aimed. Most of the run settles the graph; then the shape it has reached is measured
> against the shape it is for, and the rest of the run is spent under a pull corrected
> by the difference. It costs nothing — those steps were going to run anyway — and the
> correction is bounded, because a graph that genuinely wants to be a line must not be
> crushed into a square to fill a frame. On the same estate the height filled goes
> from 55% to 73% and the average distance between neighbouring nodes from 78 to 91
> device pixels.

> **Amendment (2026-09-07): the names move, not the nodes.**
> With the picture filling its frame, what was left of "the nodes are too close
> together" was the names: measured on a 36-node estate at 1400x900, nine pairs of
> them written across each other.
>
> The obvious repair is to teach the layout about them — give every node personal
> space as wide as its own name — and the numbers rule it out. Names here run to about
> 250 world units against node radii of 6 to 18, so the world would grow by roughly an
> order of magnitude in area; and because §7's opening view fits the whole world onto
> the canvas, every node and every name would then be drawn that much smaller. It
> answers "the names overlap" with "the names are too small to read", which is the
> same complaint one step further on.
>
> So the graph stays exactly where it settled and the names move instead. Each is
> offered four places around its own node — under it, over it, beside it either way —
> and takes the first that is free, biggest node first, because a hub's name is the
> one a reader navigates by. It costs no space at all.
>
> Two things decide whether this reads well rather than merely measuring well. The
> first is that a name moves only when *another name* is in the way. A name across a
> circle is still readable — the ink is painted with a halo behind it for exactly that
> reason — while a name across a name destroys both; ranking the two alike moved 31 of
> 36 names off their nodes and left six unwritten, for a picture where every
> association has to be worked out, instead of moving eight and leaving one. The
> second is that a name with nowhere to go is not written. Two names on top of each
> other cost both, and look like a rendering fault rather than a full canvas.
>
> An unwritten name is not a lost one: it comes back on hover, on focus, on selection,
> and whenever the filter or a drilldown gives it room. It does *not* come back by
> zooming in, and that is a consequence rather than an oversight — the placement is in
> world units, as a caption's size is, so two names that clear each other clear each
> other at every magnification, and two that cannot, cannot at any. That is also what
> makes it worth doing once per layout: panning and zooming need no re-placement, and
> at 400 nodes the whole pass costs under a millisecond to measure and a few to place,
> against the 266 the simulation itself takes.

> **Amendment (2026-09-07): the structure is drawn at a weight a canvas can carry.**
> Reported from use as too little contrast. It was measurable rather than a matter of
> taste. WCAG 2.1 asks 3:1 of a graphical object against what it is drawn on, and this
> canvas is white: the edges were #adb2ba at **2.13** — under the floor, on the
> thinnest mark in the picture — and the process outline #8b9099 at **3.21**, the bare
> minimum, on the most numerous node there is. Both were also drawn in world units, so
> they thinned as the estate grew: 2.2 units came to 1.4 device pixels at 36 nodes and
> 0.64 at 160, which is the same defect §4's two channels had.
>
> Each of the two greys moves one step down — the edges take the value the outlines
> had (3.21, the floor, where the thinnest thing on the canvas belongs) and the
> outlines take #6e747d (4.71, with room above it) — every node's outline joins the
> edges, the halo and the severity ring in being drawn in screen pixels, and the
> amber mark deepens with them so it keeps its lead over the structure it is drawn
> against.
>
> The kind fills stop borrowing the page's soft tokens. Those are tuned to sit behind
> text in a panel, where they must not compete with the words on them; a node is a
> shape at a distance, seen against white at a fifth of its drawn size, and
> --accent-soft is 1.06 against this canvas — so the kinds had stopped being told
> apart by colour at all and shape was carrying it alone. A step of tint each, and the
> strongest is 1.35 where the amber badge is 3.59 and the red 5.44: enough to separate
> the kinds, nowhere near enough to compete with a finding.
>
> Quiet is still the intent (§4 is why), and none of this changes which channel says
> what. It was simply quieter than legible.

> **Amendment (2026-09-07): a double-click goes inside, and a process's inside is
> Operations.**
> §5 gave the double-click one meaning — go into this node, which reduces the
> landscape to it and what it touches. For a process that is the wrong place to
> arrive. This record's own division of altitudes says why: Panorama owns the
> landscape and application altitudes and *links into* the process and instance ones
> rather than reimplementing them. A process's inside is therefore not on this canvas
> at all — it is the live view, with its instances, its tokens and its incidents — and
> a reader who double-clicks the process they came for is asking for that, not for a
> smaller starmap around it.
>
> So the gesture keeps its single meaning and the answer follows the kind. Two kinds
> have an elsewhere: a process opens on its live view, and a decision on its evaluation
> history — the same question one altitude down, what has this actually done and with
> what. Every other kind, having no elsewhere to be opened in, still becomes the centre
> of the picture.
>
> The two placeholder kinds are the case this must not get wrong (§3). A decision the
> caller may not see is a *restricted* node and one nothing provides is an *unresolved*
> node; neither is a `decision`, so neither is offered a link to a page that would not
> have it. An absence must never read as a fact, and a door onto nothing is exactly
> that.
>
> Nothing is lost from the landscape. Either can still be drilled into from the
> header's "→", which is the control the drilldown was given when it became a path
> (amended above) and the discoverable half of the pair — a gesture you have to be
> told about is one most readers never find. The panel's "Open in Operations" link
> stays exactly where it was, for the same reason: the gesture is the shortcut, the
> link is the sentence.

> **Amendment (2026-09-04): depth is a number, not a shortlist.**
> The depth control offered 1 hop, 2 hops and all — which answers the question at
> exactly two distances and refuses every other one. "And one further?" is the
> commonest follow-up a blast radius provokes, and there was nothing to press. It is
> now what it always was: a distance somebody names, beside the one answer that is
> not a distance.
>
> Two inputs and no more, because there are two kinds of answer. The field goes inert
> under *all* rather than disappearing, so the number a reader had is still there when
> they come back to it; it is read through a floor of one hop, because a walk of zero
> is a picture of one node with nothing drawn around it — a broken answer rather than
> a narrow one — and through a ceiling, because the walk is bounded by the graph long
> before ninety-nine and a larger number is a typo rather than a question.
>
> The stored spelling does not change: "all", or a count as a string. Saved views, the
> export stamp and the header count all carry it, and a view written last week has to
> keep meaning what it meant.

> **Amendment (2026-09-04): a drilldown is a path, not a flag.**
> Going into a node was one step deep in practice: the state was a single id, so
> going in again replaced where you were, and leaving went all the way back to the
> whole starmap. On a graph the point of which is following dependencies, that is the
> wrong shape — the ordinary act is to go into a node, then into one of *its*
> dependencies, and then to want the second node back.
>
> The state is therefore the path: every node gone into, in order, with the last one
> the place you are standing. Only that last one cuts the picture, so a walk of six
> costs exactly what a drilldown of one did; the rest is history, and history is what
> makes stepping back one node possible at all. The header carries it as stations,
> each a way back to itself, with the whole starmap as the first — so leaving is a
> step like any other rather than a separate escape hatch, and Escape retraces rather
> than abandons.
>
> Two rules keep it readable. Going into a node already on the path **truncates back
> to it** rather than listing it twice: a trail that can hold one station at two
> depths makes "back to where I was" ambiguous. And a node undeployed while somebody
> stands on it steps them back one station rather than throwing the walk away — the
> way they came is still a real path.
>
> A saved view carries the path, and §10's export names it: a picture cropped to one
> node with no account of how that node was arrived at is a narrowing its reader
> cannot check.

> **Amendment (2026-09-04): the canvas has no edges.**
> A node dragged toward the top of the picture used to stop at the world's edge, and
> a drag that stops reads as the view being broken rather than as a boundary being
> enforced. The clamp was argued from the fit: the fitted view showed the *world*, so
> a node outside it would be invisible at the very view somebody would use to go
> looking for it. That argument died when Fit began framing the **content** — the fit
> follows whatever has been arranged, so a node past the old edge is one press away.
>
> So the world is what it always was underneath: an area budget for the layout to
> settle in, not a fence around the arrangement. A node goes where the hand puts it, a
> pin is restored where it was put, panning works at every magnification rather than
> only when something is off-screen, and the zoom-out bound moves from 1.6× to 4× so
> the arrangement can be found by pulling back instead of only by giving it up to Fit.
>
> Bounded zoom stays, and is the one limit worth keeping: past a few multiples of the
> fitted frame the picture is a dot in a void, which is not a view of anything.

> **Amendment (2026-09-04): a process node can carry how much is running on it.**
> §4's observation says whether a process is in trouble. It does not say whether it
> is doing anything, and "twelve instances are live in here" is the other half of
> what somebody about to touch a node wants to know — particularly beside the
> maintenance window, where the question is what taking it down would interrupt.
>
> The node therefore carries the engine's own tally: live now, finished ever, and
> when it last did anything. Three point reads of counters ADR-0083 already
> maintains, not a scan — which is the whole reason it can be on every node of a
> four-hundred-node picture, and the same argument the parked-work tally makes for
> being collected once.
>
> Four rules it is drawn under:
>
> - **It is asked for.** Off by default, behind a switch. A structural picture that
>   always carried a second number under every name would be a status board with
>   arrows, and this view's job is the shape of the estate.
> - **The canvas shows only the counts there are.** A process with nothing running
>   carries no number: on four hundred nodes, "0 running" four hundred times hides
>   the eleven numbers somebody switched this on to find. The legend says so, because
>   an absence that is not explained reads as "not measured".
> - **The panel says the zero.** For the selected node the whole tally is stated,
>   idle included — that is where "nothing is running here" is an answer rather than
>   clutter.
> - **A tally that could not be read is absent, not zero.** A definition nobody has
>   started and a counter that failed to answer are different facts, and a picture
>   that drew the second as the first would report a quiet estate on no evidence.
>   The same rule §3 applies to restricted nodes, applied to a number.
>
> A collapsed application sums the tallies it stands for, as it already sums their
> incidents; a restricted placeholder carries none, because how busy a resource is
> is a fact about the resource and this reader may not see it.

> **Amendment (2026-09-04): the view is called Starmap.**
> Everything a reader sees now says Starmap — the nav, the page, the exported file's
> name and its provenance stamp, the generated ArchiMate model's name — and
> `#/panorama/landscape` rewrites to `#/panorama/starmap`, so every bookmark and
> pasted link from before the rename lands on the page under its current name. That
> is the same rewrite the Workers page carries for its pre-ADR-0203 spelling, for the
> same reason: one page, one name.
>
> This record and the code that draws the picture go on saying *landscape* and
> *mesh*. They are describing a derived graph of an estate, which is what it is; the
> rename is of the view, not of the thing it draws, and rewriting a decision record
> to match a later product name would make it a worse record of the decision.

### 7. A stated size budget, and a server-side fallback

The mesh declares a **supported node/edge budget**, verified by a browser performance
test at that size, and degrades honestly beyond it: it clusters by application and
says it has done so, rather than rendering an unusable hairball or freezing the tab.

Layout runs in the browser within the budget, subject to ADR-0012's buildless,
CDN-free, no-Node-toolchain rule. If the measured budget falls short of realistic
instances, the fallback is server-side layout — the pipeline in `api/layout`
([ADR-0124](0124-server-side-diagram-auto-layout.md),
[ADR-0127](0127-layered-layout-pipeline-and-invariants.md)) already exists for BPMN
— not a bundler and not a CDN dependency.

> **Amendment (2026-09-07): a node with no edge is held by the pull alone, so the
> pull has to be enough on its own.**
> The third report of the same symptom — an opening picture with single nodes far
> away from everything else — and the first two amendments above had both missed it,
> because both were about *framing* and this is about the settle.
>
> The centring pull is anisotropic (see the aiming amendment) so the graph takes the
> shape of the frame it is drawn in. That shape was decided for a node the springs are
> also holding, and springs are ten times the pull. A node with **no edge** has no
> springs: the pull is the whole of what keeps it near the picture, balanced against a
> repulsion that falls off as 1/d² — and along the wide axis, where the pull is
> deliberately weakest, that balance sits far outside the sprung cluster. Measured on a
> thirty-four-node estate with ten unattached processes at 1400x900: two of them ended
> hard against the left and right edges, with the rest of the picture squeezed into the
> middle and the bottom third of the canvas empty.
>
> This is not a rare shape. A process deployed through the API, or before its
> application existed, belongs to no application and is drawn with no edge of any kind;
> on a real instance that was most of the estate.
>
> The pull is therefore stronger on a node with no edge — measured at twice, across
> five estate shapes from six nodes to a hundred and nineteen. Higher is not better,
> and the measurement says why: past that the loose nodes stop being spread through
> the picture and collapse into a lump of their own in the middle, with the
> applications pushed out around it. The pull that holds a straggler in is not the
> pull that packs a crowd.
>
> The §7 fill test could not have caught this and no adjustment of it would: an outlier
> makes the bounding box *wider*, so a picture filled by two stragglers scores better
> than a good one. What is measured instead is every node's distance to its nearest
> neighbour against the median of those — the gap a reader actually sees. The defect
> measures 3.1 with two nodes past the threshold; the corrected layout measures 1.1.

> **Amendment (2026-09-07): what is not deployed can be drawn, and is switched on
> rather than carried.**
> §1 derives the landscape from what this server *runs*, and the picture was read as
> a claim about the whole estate. It is not one: a saved diagram nobody has deployed
> is invisible on it, so the reader who asks "is this deployed?" gets no answer from
> the picture at all — the process is simply absent, which reads the same as not
> existing.
>
> Drafts therefore become a node kind, on three conditions.
>
> - **They are asked for.** `GET /api/v1/panorama/mesh?drafts=1`, off by default. An
>   estate holds several drafts per deployed process, and carrying them always would
>   spend most of §7's budget on work the engine has never been given — a landscape
>   that collapses to applications because of diagrams nobody deployed is a worse
>   picture than one that leaves them out. Off by default is also the honest default
>   for a view whose subject is what runs.
> - **They carry no runtime claim.** A draft has no deployment key, no version, no
>   instances, no incidents and no observation, and it is drawn with none of them.
>   Its severity is the neutral class and it can never make its application look
>   worse, because colour on this canvas is a finding (§4) and a plan is not one.
>   Its only edge is the containment edge that says which application holds it:
>   reading its call activities and drawing them would put an intention on the canvas
>   in the same ink as the facts around it, which is what §3 forbids.
> - **They are told apart by more than colour.** A draft keeps the process square —
>   it is a process, and giving it its own shape would say the two are different
>   kinds of thing — and is separated by the two channels a *state* may use here: a
>   lighter fill and the dashed outline the placeholder kinds already carry, meaning
>   on all three what it means here, that what is drawn is not running. On a printout
>   and to a reader who does not separate the hues, the dash is what survives (§4).
>
>   The fill is measured, and the first attempt at it failed that measurement. It was
>   a warm tone at the same *luminance* as the process fill — a contrast ratio of 1.00
>   between the two — so the pair differed in hue alone and the dash was carrying the
>   whole distinction on its own, which is the state §4 exists to prevent in the other
>   direction. It is now 1.09 against the process fill and 1.08 against the canvas: the
>   colour channel does measurable work, the deployed process is the more substantial
>   mark of the two — the way round it has to be, since what runs is what this view is
>   about — and it stays nowhere near a finding, the amber badge being 3.59 against the
>   canvas and the red 5.44.
>
> Two consequences follow from the same rule. A draft whose process id is already
> deployed is not drawn: it is the editable copy of a node already on the picture,
> and a twin beside every process says nothing true about either. And a draft opens
> in the Modeler rather than in Operations (§5) — it has never run, so there is
> nothing at the operational altitude to link into, and offering the link anyway
> would be an absence reading as a fact.
>
> Neither export carries drafts. The ArchiMate and C4 mappings have no type for them
> and each says so in its declared loss (§8): those documents describe a system that
> exists, and a diagram nobody has deployed is not part of one.

> **Amendment (2026-09-03): the picture is legible, it fills the sheet, and every
> node on it can be reached.**
> Three defects in §7's legibility half, and all three had the same shape: a rule
> that was right about one thing measured against the wrong thing.
>
> - **The canvas has its own ink.** The unremarkable outlines and every edge were
>   drawn in the token used for a hairline between two panels — correct at a hand's
>   width, invisible on a canvas — so a landscape showed its findings sharply and
>   its structure barely at all. Two canvas tokens now carry them, on the same
>   argument the amber status mark already rests on: a border is read, a mark is
>   noticed, and the two want different values. Context nodes and the nodes outside
>   an impact set were also faded past the point of being seen at all; an impact set
>   is a part of a whole, and the whole has to stay legible for the part to mean
>   anything.
> - **"Fit" frames the picture, not the world.** The world is an area budget the
>   layout settles in, and the layout normally spreads the content across it — so
>   the two coincided and framing the world framed the picture. They stop coinciding
>   the moment a node is pinned, because the fit is skipped then to keep pins under
>   the spots they were dropped on. From the first drag onward, "Fit" showed the
>   picture in a corner of a mostly empty sheet. It now frames what is drawn.
> - **A node under the zoom controls could not be picked up.** The panel floats over
>   the canvas, so it is also in front of it: the press landed on chrome. That is not
>   a coincidence but a consequence of fitting — the fit pushes content to the edges
>   by construction — and it bit hardest in a filtered or drilled picture, where
>   there are few enough nodes for one of them to be the one being reached for. The
>   fitted view now holds that corner clear, and the panel passes pointers through
>   except on its own buttons. Reserving it costs one dimension rather than two: the
>   largest rectangle avoiding a corner gives up either its width or its height, and
>   subtracting both would hand a quarter of a wide canvas to a panel a few hundred
>   pixels across.
>
> The framing is a pure function of the drawn box, the viewport and the chrome's
> footprint, and it is *stored* rather than recomputed on demand. Every screen-to-
> world conversion goes through it and a drag moves the content it is computed from,
> so a view derived per call would shift the coordinate system under the pointer as
> the node crossed it.

> **Amendment (2026-09-11, seventh): the lines are drawn in ArchiMate's notation too,
> and the relationship table is served rather than kept twice.**
> The sixth amendment drew the elements in ArchiMate's own symbols and left the lines
> between them as Atlas's: one solid, one dashed, one dotted. That is half an alphabet.
> ArchiMate distinguishes Assignment, Triggering and Serving by what sits at the ends
> of an otherwise identical **solid** line — a ball and a filled arrowhead, a filled
> arrowhead, an open one — and a reader who works in the notation reads the ends
> before they read anything else.
>
> Keeping the derived dash would not have been a missing statement but a wrong one.
> In ArchiMate a dashed line with an open arrowhead is a **Flow** and a dotted line
> with a hollow triangle is a **Realization**. Drawing `uses` dashed with an open head
> would have said Flow where the data says Serving. So in this projection all three
> lines are solid and the ends carry the whole distinction; Atlas's own picture is
> untouched, where the dash is a free channel because the vocabulary has no opinion
> about it.
>
> **The mapping moved to where the vocabulary already lives.** §8 requires the
> projection's mapping to be explicit, and `api/panorama/notation.go` states the reason
> it is Go rather than JavaScript: a table both sides keep a copy of is a table that
> eventually disagrees with itself. That risk was theoretical while the relationship
> types were only written into an exported file. It stopped being theoretical the
> moment the canvas drew them, because a picture with Triggering's filled arrowhead on
> an edge the file calls Serving is two answers to one question with nothing on either
> surface saying which is true. The `Notation` rows therefore gained `Relations`, built
> from the exporter's own table, and a test holds the two to being the same rows.
>
> `Flip` travels in that table rather than in the drawing code. ArchiMate's Serving
> runs from the provider to the consumer and the derived `uses` edge runs from the
> process to the worker it names; the reversal is a fact about the vocabulary, so the
> export and the canvas each read it instead of each deciding it. On the picture the
> arrowhead moves and the line does not: the geometry stays the landscape's, so the
> hover, the impact walk and the exported document are all still looking at the edge
> they always were.
>
> A marked line stops at the two reserved circles rather than running centre to
> centre, because a mark at the centre of a node is a mark underneath it. The trim is
> recomputed while a node is dragged, for the same reason.
>
> **The mapping version did not move, and that is a decision.** No row changed
> meaning: those three relationship types are what the exporter wrote at version 1, and
> a document generated then is what one generated now would be. What changed is who
> reads the table. A version that moved for that would tell a reader their file might
> differ when it cannot.
>
> One thing this amendment did not add and deliberately does not: the eight other
> ArchiMate relationships. The landscape holds two facts about how things connect, and
> three relationships is all two facts can honestly support. An absent Flow means
> Atlas cannot see one, never that there is none, and the loss list says so.

> **Amendment (2026-09-11, sixth): the ArchiMate projection is drawn in ArchiMate's
> notation, not only in its vocabulary.**
> §8 mapped each kind to an ArchiMate element type and wrote that type under the
> node's name — and then drew Atlas's own circle, square, hexagon, triangle and
> pentagon. The record listed that as loss ("the type is written out rather than drawn
> as ArchiMate's corner icon"), which understated it: a reader who works in ArchiMate
> recognises the notation by its silhouettes, so a projection that keeps Atlas's
> shapes is a translation of the vocabulary without the script, and the one reader it
> is for does not recognise it.
>
> The standard defines two ways to draw an element: a rectangle carrying the name with
> a small type icon in its corner, or **the icon itself at full size** with the name
> beneath. Both are the notation. This canvas takes the second, and the reason is
> arithmetic: a process is drawn at a radius of 17, a corner icon is about a tenth of
> the element it sits in, and one or two pixels of icon is a rectangle with a smudge
> in the corner — every node on the picture being the same rectangle. Drawn as the
> icon, the silhouette carries the type at a glance, which is the altitude this view is
> read at. The written type stays beside it: the silhouette is for the reader who
> knows ArchiMate, the word for the one who does not.
>
> Five elements, one per mapped kind — Application Component, Application Process,
> Application Service, Application Function, Node. The geometry is ArchiMate's
> proportions taken from Archi's own drawing routines, centred and then normalised so
> the furthest corner lands *on* the reserved circle: the separation guarantee is about
> that circle, and a notation that drew outside it could make two nodes overlap that
> the layout had kept apart. That normalisation is computed rather than hand-fitted,
> and the property is checked over every shape the picture can draw.
>
> **The colours are convention and the record says so.** ArchiMate 3.2 states that
> colour carries no formal semantics and defines none. What is recognised as the
> ArchiMate palette is two things at once: the convention the specification's own
> figures are drawn in, and the default fills of Archi, where most of these models are
> made. The values used here are Archi's, read off its source rather than sampled from
> a picture — Application `#B5FFFF`, Technology `#C9E7B7`. They are pale by design,
> which is what makes them safe under §4: a layer fill is a ground for black text, not
> a signal, and the amber and red a finding is marked with stay the loudest things on
> the canvas. The outline is the canvas's own ink rather than a literal, so an
> ArchiMate node carries the same line weight as every edge and every other outline.
>
> The three kinds ArchiMate has no element for — a draft, a restricted placeholder, an
> unresolved dependency — keep Atlas's shape *and* its colour. The rule §8 already
> stated for shape extends to paint for the same reason: painting a placeholder in the
> Application layer's fill would claim a layer for something the notation has no word
> for at all.

> **Amendment (2026-09-11, fifth): the scale is also the control.**
> A scale a reader can measure by is one they will want to point at. "Show me the
> ones running a hundred or more" is the question the row of reference circles makes
> askable, and it is a question a landscape is opened with — so each mark is a button,
> and clicking it narrows the picture to the band that mark stands for.
>
> A mark owns everything from itself up to the next mark, and the last one owns
> everything above it: the only reading under which the marks partition the landscape
> without overlapping. The nothing-at-all mark is its own case and means a tally of
> zero, not "below the smallest thing that counts", because the picture keeps those
> two apart everywhere else.
>
> It narrows through the same walk the search box uses, with the same one hop of
> context and the same matched/context distinction in the counter, because they are
> two ways of asking the same kind of question and answering them differently would be
> two filters a reader has to hold apart. Both at once is an **intersection** through
> *one* walk: narrowing twice would take the context of the context, and the picture
> would grow as the question got narrower. Clicking the chosen mark again widens —
> a filter you can only turn on is a trap, and the mark is the only obvious place to
> look for the way out.
>
> The band is held as the mark's own **tally**, not as its position on the row. The
> marks are derived from the landscape and the landscape moves, so a tally is still
> the same question after a re-read where an index is a different one; and when the
> tally is no longer a mark at all — the peak moved, or the notation changed to one
> with no scale — it is let go of rather than quietly filtered by, because a picture
> narrowed by a criterion with no control showing it is a picture nobody can widen
> again. A saved view carries it for the reason it carries the term: a view is the
> whole question somebody saved.

> **Amendment (2026-09-11, fourth): the key carries the scale, not only a sentence
> about it.**
> The amendment below states the sizing law in the key and in the export stamp, in
> words. Words are not a scale. A reader looking at a node cannot tell from a sentence
> whether it is running ten or a thousand — they can tell it by holding the node
> against a circle with a number under it, which is what a bubble chart has always
> done and what this was missing.
>
> So the key gains a row of reference circles: the nothing-at-all one first, then the
> tallies the scale is marked at, each drawn at the radius the law gives it. The marks
> are powers of ten from the weighting's `least` upward and then the peak, because the
> law is logarithmic and the marks a reader interpolates between on a logarithmic
> scale are the decades; a linear set would be four of them crowded at one end. When
> there are more decades than the row has places the rungs are thinned by a *constant*
> stride rather than by picking evenly, because a ladder of ten, then a hundredfold,
> then fourfold is three rules on one line and a reader carries none of them. Both
> ends always survive: the smallest tally that counts, and the largest there is.
>
> What makes it a scale rather than a decoration is that the circles come out of the
> same function the nodes did (`radiusForTally`, which `radiusForHeat` now calls). One
> law, one implementation, so the key cannot drift from the canvas — and the e2e test
> states exactly that, by measuring a node and its reference circle off the rendered
> picture and requiring the same ratio.
>
> It travels into the file too, for the reason §10 gives for the stamp: beside the
> canvas the key is one scroll away, and in a file pasted into a ticket there is
> nothing to scroll to. In the artifact the marks are drawn inside the same 16-unit
> box the export's key scales every swatch from, so what the file carries is the
> ratios rather than the screen's pixels — which is what a ratio scale is read by.

> **Amendment (2026-09-11, third): the heat weightings are a ratio scale.**
> §8 sized a node by the square root of its share of the peak, which makes a circle's
> *area* proportional to the tally — the textbook encoding for a quantity drawn as a
> disc, and arithmetically what it claimed to be. It answers "how much". That is not
> the question a heatmap is opened with, and the numbers say why. On a span of thirty
> units, a node at a hundredth of the peak was drawn three units above a node carrying
> nothing at all, and one at a thousandth was drawn one unit above it. An estate's
> instance counts run from one to several thousand, so the quiet majority of a real
> landscape collapsed onto the floor and a process running one could not be told from
> a process running none — which is the first thing a reader wants from this picture,
> and it was reported as missing.
>
> So the law is now:
>
>     value 0      →  r = floor
>     value least  →  r = floor + step
>     value peak   →  r = floor + span
>
>     r = floor + step + (span − step) · ln(value ÷ least) ÷ ln(peak ÷ least)
>
> Equal steps of radius are equal *multiples* of the tally: a process running ten
> stands as far above one running one as one running a hundred stands above it. The
> scale answers "how many times".
>
> Two things it needs that the old law did not, and both are stated to the reader
> rather than left implicit:
>
> - **A step.** On a ratio scale the smallest tally is the origin, so "one" and "none"
>   would be drawn alike. The step is what "this one is doing something" costs, before
>   the weighting has said how much. Six units, which puts the smallest node carrying
>   anything at 17 against a floor of 11 — two and a third times the area, and exactly
>   the gap between a worker and a process on the structural picture, so it reads at
>   the same glance as a change of kind.
> - **A least.** The bottom of the scale, declared by the weighting rather than read
>   off the landscape: one running instance, one incident, one minute of age. Declared,
>   because a reading taken off the landscape would rescale every node the moment one
>   quiet process appeared, and because the raw number for a duration is nanoseconds,
>   where "one of them" means nothing.
>
> What it gives up is stated in the key and in the export stamp beside what it gains:
> the area is no longer the tally. A landscape with no range at all — every process
> running one, every node holding its only incident — has a peak equal to its least,
> and everything carrying anything is drawn at the top, because being the worst is
> what it is. That is the one case where the scale is louder than the difference it is
> reporting, and the ranking column beside the picture carries the actual numbers.

> **Amendment (2026-09-11, second): the ceiling is on pieces of the picture, not on
> nodes.**
> The ceiling the amendment below introduced measured each node against its own
> nearest neighbour, which catches a lone node and nothing else. Two processes that
> call each other and nothing else are each other's nearest neighbour at a spring's
> rest length, so by that measure neither is far from anything — the pair sails past
> the ceiling together and goes on deciding the scale for the whole canvas. That was
> reported from a real landscape, and it is not a rare shape: an estate is full of
> conformance samples, test flows and one-off processes that touch nothing else.
>
> So the unit is the connected component. Everything the edges tie together is one
> piece; a piece is measured against everything outside it; a piece over the ceiling
> is translated *rigidly* toward whatever is nearest to it until the gap is exactly
> the ceiling. Rigidly, because every distance inside a component is something the
> springs are saying, where the gap between two components is an artifact of where
> the repulsion and the pull happened to balance — nothing was being said, so nothing
> is being overruled. The largest component never moves; something has to hold still.
>
> Both halves run, and neither replaces the other. A piece is measured against what
> is outside it, so a node stretched away from its own neighbours *inside* a large
> component is invisible to the piece half; a node is measured against its nearest
> neighbour, so a pair adrift together is invisible to the node half. Measured on a
> 120-node estate with six small islands, dropping the node half took the worst
> node's distance from 1.5 times the median to 1.9. Across eight estate shapes at two
> window sizes the piece ceiling takes the furthest piece from 2.0–3.1 times the
> median to 1.5, leaves the median spacing the picture is drawn at unchanged or
> slightly larger, and moves nothing at all on an estate whose pieces were already
> within it.
>
> The layout is one function for every notation, so this reaches the heatmap
> projections and the ArchiMate and C4 views by construction rather than by being
> repeated. Measured on one 212-node estate across all four: coverage 0.165 / 0.163 /
> 0.163 / 0.171 and an identical furthest-piece figure. There is no per-view layout
> to fix, and a report that one view is worse than another is a report about the
> estate or about the build, not about the projection.

> **Amendment (2026-09-11): the opening view uses the window, whatever the estate's
> size.**
> §7 sizes the world from the content and then shows the whole of it, so the world's
> size is what decides the magnification. Two rules were quietly working against
> that, and both were reported as one symptom: on first opening "Atlas (derived)",
> the landscape sat in a fraction of the window with a single node stranded at the
> far edge of it.
>
> - **The world had a floor of a frame's worth of area.** It was put there so a
>   handful of nodes would not be changed by the switch to a content-sized world, on
>   the reasoning that the small case was comfortable already. It was not. With the
>   cells a node needs at about 98 units square, the floor stopped binding only past
>   roughly twenty-five nodes, so every smaller landscape was laid out in a world
>   several times larger than its content and drawn at the scale that fits that world
>   into the canvas. Measured on the rendered page at 1400x900, as the share of the
>   window the nodes' own footprints cover: five nodes 7%, eight nodes 11%, fourteen
>   nodes 16%, and forty or a hundred and twenty-five nodes 17%. The floor is gone.
>   One density law now applies at every size, and the same measurements read 18%,
>   18%, 18%, 17%, 17%.
> - **Nothing bounded how far one node could be drawn from the rest.** A node the
>   springs do not hold sits where the centring pull balances a repulsion falling off
>   as 1/d², which is a cube root of the constants: it lands far out, and tuning the
>   pull (which is what LOOSE_PULL is) moves it very little. The cost is not the node
>   — it is that the fit scales the *bounding box* onto the world, so one straggler
>   decides the scale and everything else is squeezed into the fraction of the canvas
>   it leaves. On the reported shape, one application with its processes around it
>   and one process attached to nothing, the straggler settled at 2.07 times the
>   picture's own median spacing. A pass named `gather` now bounds it at 1.5, moving
>   an offender along the line toward its nearest neighbour until it is exactly that
>   far and no further, so it stays the outlying thing it is without setting the
>   scale for the rest. It is the dual of the separation pass and sits in the same
>   place for the same reason: a guarantee the simulation cannot make is made
>   afterwards, by arithmetic, and it is skipped while anything is pinned because it
>   would slide a hand-made arrangement out from under the hand that made it.
>
> One correction was tried and rejected on the measurements. The pull's aim at the
> frame's aspect ratio is applied once and demonstrably undershoots (a graph asked
> for 1.71:1 went 0.93 → 1.21). Closing it into a loop of repeated corrections fixes
> that case and overshoots others — the simulation answers with a lag, so the loop
> rings — and on the 36-node estate §7's own fill test uses it took the span from
> 0.80 of the canvas to 0.68. The single correction stands.

> **Amendment (2026-09-10): the picture says when it was read, and keeps itself
> true.**
> §10 argues that an undated "all green" picture circulates inside an organization
> long after it stopped being true, and is believed because it looks like evidence —
> which is why the observation time is rendered *into* the exported image. The same
> argument applies to the screen that export is taken from, and it was not being made
> there. Everything on this canvas has a shelf life: §4's severity is an observation,
> the incident counts move as an operator works through them, and §8's three
> weightings are live quantities, one of them measured against a clock, so its labels
> go wrong while nothing on the page changes at all. A landscape opened at nine and
> still open at eleven showed two-hour-old numbers with nothing saying so.
>
> Two answers, and the split is the point, because they cost different amounts:
>
> - **The freshness is stated, always, and cheaply.** The landscape's observation time
>   is on the page beside the node count, rewritten every ten seconds. Writing a
>   sentence costs nothing, and this sentence is the one that must never be wrong.
> - **The landscape re-reads itself while it is being looked at**, on a cadence paced
>   by what it costs. That is the part §7 is about: the mesh is derived on the run loop,
>   which is why the size budget exists at all, so the interval is a **multiple of what
>   the last derive actually cost** (a twentieth of it) rather than a constant somebody
>   guessed — floored at thirty seconds, ceilinged at five minutes. A landscape that
>   derives in 40 ms is re-read on the floor; one that takes four seconds backs off to
>   well over a minute by itself. A fixed interval would be exactly wrong on the
>   estates where the cost mattered most.
>
> The floor is not arbitrary either: it is inside the granularity of every number on
> the picture — the age weighting's finest bucket is "under 2 min" — so asking faster
> would buy nothing a reader could see.
>
> Four rules keep the re-read from being worse than the staleness it fixes:
>
> - **Nothing is asked behind a hidden tab**, and nothing under the reader's hand: a
>   re-layout in the middle of a drag or a pan takes the picture out from under the
>   gesture moving it.
> - **A refusal keeps the picture and says so.** A landscape that blanked itself
>   because one request failed would throw away a true answer for an error. The
>   freshness line gains "could not re-read", because "four minutes old" and "four
>   minutes old and no longer being kept up" are different facts and only the second is
>   a reason to stop believing the drawing. The cadence goes straight to the ceiling: a
>   server that is down does not want thirty requests a minute from every open tab.
> - **Everything the reader arranged survives it** — the filter, the drilldown, the
>   selection, the pins, the zoom — because it goes through the same path the drafts
>   switch does.
> - **It can be turned off**, and it is the *default that needs the argument*, not the
>   switch. On, because a status view that looks live and is not is worse than a
>   picture that moves; off exists because reading one picture carefully is a thing
>   people do, and a canvas that re-lays-out mid-thought is its own kind of wrong.
>   Turning it back on asks at once rather than waiting out another interval.
>
> The timer ends itself when the card it painted leaves the document. Unlike the
> resize observer beside it, an interval outlives its view: left running it would ask
> the server for a picture nobody is looking at for as long as the tab is open. What it
> checks is the card, not the element the router handed the view — that one is the
> router's and outlives every route it holds.

> **Amendment (2026-09-10): the structure is read once for everybody; the health is
> read for each of them.**
> The amendment above made every open Starmap a reader that comes back. That turns a
> cost this section was already careful about into one that scales with the audience:
> a landscape is derived on the run loop — the single writer (I3) — and reading one
> costs a directory listing and a JSON decode per record across four sidecar stores,
> plus a walk of every compiled process. One reader paid it; twenty tabs paid it
> twenty times, and twenty tabs is one operations team with the view open, competing
> for the loop that executes process instances.
>
> The answer is a cache, and the whole of its design is **what it is allowed to
> hold**. It holds structure — the applications, the deployed processes and what each
> calls, the workers, the drafts, the peers — for thirty seconds. It holds nothing
> else, and the two exclusions are the load-bearing part:
>
> - **Health is never cached.** Which processes have work parked, how much, how long
>   it has been standing, how many instances are live, which workers have polled: all
>   read fresh on every request. They are the answer an operator opens this view for,
>   and they are engine point reads rather than disk — bounded by design
>   (`maxStatusIncidentScan`) and cheap beside a directory listing. A status view that
>   made trouble wait out a timer would be saving the wrong cost, and a reload that
>   could not tell the truth is worse than a slow one.
> - **Visibility is never cached.** Every `CanView` is decided on the request, from
>   the request. A cache holding a *filtered* landscape would be one principal's view
>   served to another the moment a key collided or a scope changed, and there is no
>   cache key that makes that safe — so the shape removes the question rather than
>   answering it. The reading carries the *inputs* a decision is made from, and never
>   a decision.
>
> Thirty seconds is the view's own re-read floor, and that is not a coincidence: a TTL
> shorter than the poll bounds nothing, because readers do not poll in step — twenty of
> them at random phases would miss a five-second entry almost every time. At the floor,
> the cost of the structure stops depending on how many people are looking, which is
> the property worth having.
>
> The cache is loop-owned state, like the deployment registry, so it needs no lock —
> and the loop is also the single-flight: two readers arriving together are two turns,
> and the second finds what the first left.
>
> Its only key is whether drafts were asked for, because that is the only thing that
> changes what is *read* rather than who may see it.
>
> **Invalidation is narrow on purpose.** A deployment arriving or being removed, a call
> override written or dropped, a deployment target created or deleted: those are the
> changes a person makes and then immediately goes looking for *on this picture*, and
> they drop the reading at once. Everything else — a new application, a new worker —
> appears within the TTL. That is a deliberate refusal of a general invalidation
> protocol: a protocol every future writer has to remember is one that a future writer
> forgets, and the landscape it produces is silently wrong, where a TTL everybody is
> subject to cannot be forgotten.
>
> And the staleness that remains is *stated*. The landscape carries the moment its
> structure was read, and the answer is dated by it — the oldest fact in it, not the
> youngest — so the freshness line the amendment above put on the picture tells the
> truth about a cached answer as much as a fresh one. A reader is never told a picture
> is current when it is not, which is the condition under which caching a view like
> this is honest at all.

> **Amendment (2026-09-10): "visibility is never cached" was half a rule, and the
> missing half was the one that mattered.**
> The amendment above claimed the split made a leak impossible because every `CanView`
> is decided on the request. That is true and it was not enough, which a security
> review of the merged change established. Deciding per request buys nothing if the
> record the decision *reads* is half a minute old: `project.effectiveRole` answers
> from the project's own `Members`, `Visibility` and `OwnerID`, so re-running the
> function against a held record returns the answer from before a revocation. The
> reading held `projs` and the worker records — the inputs to every decision — and so
> a member removed from an application kept receiving its processes, their call graph,
> their instance counts and their incident sites, including raw worker error text, for
> the remainder of the TTL. The auto-refresh made that window reach itself: an open
> tab re-polls on its own.
>
> That was a real deviation, not a trade-off. Every other listing on this server reads
> the project store inside its own request turn, and the auth layer states the property
> in as many words: a change takes effect "on their next request without a re-login".
> This view is not the place to make an exception, and the previous amendment named
> "a scope changed" as the thing the split was supposed to make impossible.
>
> **The rule is now the whole rule: nothing a visibility decision reads is cached
> either.** The project store and the worker store are read per request, in
> `collectLandscape`, exactly as every other listing reads them. What stays cached is
> structure that carries no scope: the deployed processes and what each calls, the
> drafts, the overrides, the peers, the targets.
>
> Two consequences worth stating, because they are improvements rather than costs:
>
> - **An application or a worker created or deleted now appears on the next request**,
>   not within the TTL. The earlier amendment listed that lag as an accepted cost; it
>   was a symptom of the same defect and it is gone.
> - **Which configured worker a task's `connector="…"` name resolves to is decided per
>   request too.** The *reference* is structure and stays cached; the *resolution*
>   reads a store that carries a sharing scope, so an id resolved half a minute ago
>   could name a worker since deleted or re-scoped.
>
> The alternative — a `forgetLandscape()` hook on all eight scope-writing handlers —
> was rejected on this section's own argument, turned around: a protocol every future
> writer has to remember is one a future writer forgets, and while forgetting a
> *correctness* hook draws a stale picture, forgetting an *authorization* hook is a
> hole. It would also still miss a record changed outside those handlers. Reading the
> two stores per request removes the class rather than one instance of it, and they are
> the two cheapest of the five — the draft store with its XML and the walk of every
> compiled process, which are what the cache exists for, are untouched.
>
> The lesson for the test, which is the part most worth carrying: the original test
> proved two *concurrent* principals were filtered apart, and that is a property a
> cache of decision inputs satisfies perfectly while leaking. What catches this is a
> revocation — warm the reading as a member, change the record, and require the very
> next request to refuse — and it is asserted against a record written directly rather
> than through a handler, because that also covers the handler nobody has written yet.

### 8. C4 is a read-only projection, not a theme

Panorama may render a **C4 projection** of an ArchiMate model. It is constrained so
that it cannot become a theme:

- **ArchiMate remains the only authored notation.** The projection is never editable
  and never imported back. There is no C4 source document.
- **The mapping is explicit and versioned**, published alongside the notation ids
  ADR-0189 §7 requires (`archimate-3.2`, and a projection id such as `c4-projection`
  that is not a peer notation).
- **Loss is reported, not hidden.** Every element and relationship the projection
  cannot express is listed in the UI and in the export. A projection that silently
  drops what it cannot map is the failure mode the theme ban exists to prevent.
- **Exports are labeled** as a projection of the named source model at a named
  revision.

C4 is chosen because it is notation-poor — person, system, container, component,
relationship — so a subset of ArchiMate maps onto it with describable loss. The
inverse does not hold, which is precisely why the projection is one-directional.

Any *authorable* second notation, UAF included, remains what ADR-0189 §7 says it is:
a separate profile with its own metamodel and its own record. This decision does not
open that door.

> **Amendment (2026-09-03): the derived landscape may be projected too, and it is
> the smaller case rather than a wider one.**
> This section was written for a projection *of an ArchiMate model*. The landscape
> asks the same question of something with no model behind it at all, and the answer
> is yes under the same four constraints — which bind more tightly here, not less.
>
> A projection of a model has a source document whose fidelity can be argued about.
> A projection of the derived landscape has none, so the only thing that can be
> misread is the vocabulary itself: a reader handed a C4-looking picture of Atlas's
> own resources may take it for a C4 model of the system. That is the whole risk, and
> it is what the constraints are pointed at:
>
> - **Nothing becomes authorable.** There is no ArchiMate and no C4 document behind a
>   projected landscape, none can be exported from one, and the projection is not
>   editable — as it never was, since nothing on this landscape was drawn to begin
>   with.
> - **The mapping is one table per notation, versioned**, and a mesh kind the
>   notation has no element for is simply *absent from it*: the node keeps its
>   derived shape rather than being dressed as something it is not. Inventing a row
>   would be the silent drop the theme ban exists to prevent. Restricted and
>   unresolved placeholders are the two — they are findings about the picture rather
>   than architecture, and no notation should have a word for them.
> - **The loss is listed beside the picture and inside the export**, in the
>   notation's own terms: untyped relationships, a worker's Application Service with
>   no Technology Service behind it, C4's levels shown on one canvas, C4's external
>   systems absent because Atlas holds no model of what is behind a worker.
> - **The vocabulary is stated wherever the picture goes.** The legend says "Atlas's
>   own resources, drawn in ArchiMate's vocabulary; nothing here was modelled", and
>   the export's stamp carries the same sentence with the mapping version — the file
>   travels, and there is nobody beside it to ask.
>
> Each notation's own idiom is honoured as far as a landscape can: ArchiMate's
> structure/behaviour rectangle split, C4's uniform box told apart by the annotation
> under the name. Two deviations are stated rather than papered over — ArchiMate's
> corner icon is written out, because an icon at this magnification is a smudge, and
> every shape stays inscribed in the circle the layout reserved, so a change of
> vocabulary can never make two nodes overlap that did not overlap before.

> **Amendment (2026-09-03): the ArchiMate projection is also a document, and the
> mapping is served rather than duplicated.**
> The amendment above said no document can be exported from a projected landscape.
> That was the safe answer and it was the wrong one, and this replaces it. What it
> was protecting against is real — a generated file taken for one somebody drew —
> but a picture that cannot leave the browser is a picture an architect cannot use,
> and the objection is answerable rather than fatal.
>
> The landscape can be exported as an **ArchiMate Open Exchange document**, under
> these conditions, which are what make the generated file honest rather than merely
> permitted:
>
> - **It says what it is, three times over.** The model's documentation opens with
>   `DERIVED, NOT AUTHORED: nothing in this model was drawn by a person`, names the
>   instance and the moment it was generated, states the mapping version, and says
>   that editing it changes nothing in Atlas. Every element carries `atlas.*`
>   provenance. The model identifier is derived rather than random.
> - **It carries no observation state.** No severity, no incidents, no reachability.
>   This is what settles §10's question about it: structure only makes it a *model*
>   export, the safe class, and not a live one. An architecture document that froze
>   this morning's health would go on asserting it — the undated green picture in
>   another wrapper. Health belongs on the image export, dated.
> - **The loss is in the file.** The same list the legend shows, written into the
>   model's documentation, plus what this particular export dropped: how many
>   dependencies point at resources the exporting reader may not see, and how many
>   relationships went with them. A model missing a third of the estate that did not
>   say so would be worse than no model.
> - **Nothing becomes authorable.** There is no round trip: the document is generated
>   from resources, never read back as one, and re-generating it reproduces it. It is
>   deterministic for that reason — the same landscape produces the same bytes, so it
>   can be committed and diffed and a change in it means a change in the estate.
> - **The bindings are ADR-0189 §4's own keys**, so a model exported here and
>   imported back into Panorama arrives with its bindings already resolving. That is
>   the one direction that *is* a round trip, and it is a useful one: it turns the
>   generated file into a starting point somebody can then model on top of.
> - **No diagram.** The landscape's arrangement is computed in the browser and
>   belongs to whoever arranged it; a server-side grid would be worse than the
>   importing tool's own layout.
>
> Two mapping decisions are worth naming because a reader would otherwise find them
> surprising. An application is **assigned to** the processes it holds rather than
> composing them — composition is for elements of one kind, and a component and a
> behaviour are not. And a `uses` edge is **reversed** on export: ArchiMate's Serving
> runs from provider to consumer while the landscape's edge points from the process
> to the worker it needs, so the document says "the mail worker serves the invoice
> process", which is the true statement in ArchiMate's terms.
>
> **The mapping moves to the server and is served to the browser.** It now has three
> readers — the picture's labels, the stamp on its image export, and this document —
> and a table each of them kept a copy of would end with the picture calling a node
> an Application Process beside a file that called it something else. This is
> ADR-0189's rule for the connection subset, applied for the same reason: a surface
> that offers what another surface contradicts is a promise the server breaks. Each
> row carries both what a person is shown and the notation's own machine token, since
> the two readers need different halves of one fact.

> **Amendment (2026-09-10): the picker offers ways of drawing, not only vocabularies
> — and two of them size the landscape by a quantity.**
> The instance counts were a checkbox beside the picker — an overlay ticked onto
> whatever was being drawn. That is this section's own failure mode approached from
> the other side. Not a renderer toggle wearing a notation's clothes, but a rendering
> decision left *outside* the one control that owns rendering decisions, and offering
> a combination with no reading: size on this landscape is a single channel and it
> already carried connectivity (§7), so a picture with the box ticked had radii
> meaning structure while its labels meant load. The one question somebody turns the
> counts on to ask — *where is the work* — was the one the picture could not answer.
>
> So the tally becomes an entry in the picker, and the picker becomes what it had
> already grown into: **how this landscape is drawn**, of which "in whose vocabulary"
> is one case. Choosing such an entry is choosing what size means, which is why these
> **heat weightings** exclude the projections and each other rather than combining
> with them.
>
> There are two, because they are different questions and the second is asked more
> often:
>
> - `instances` — **where is the work.** The engine's running tally: capacity, reading
>   a load test, finding the process actually carrying the estate.
> - `incidents` — **where is it stuck.** The unresolved incidents the engine holds
>   against a node. §4's severity badges already say *which* nodes have a finding;
>   what they cannot say is how much is parked behind each, and a process holding four
>   hundred stuck tokens wears the same badge as one holding a single retry. The badge
>   stays the classification and the size becomes the magnitude — two channels saying
>   different things about one node, which is the arrangement §4 asks for rather than
>   a second encoding of the same fact.
> - `incident-age` — **how long has it been stuck**, and this is the one that changes a
>   decision. Four hundred incidents raised in the last five minutes is a worker that
>   has just fallen over and will drain itself once somebody restarts it; three
>   standing since Friday is a process nobody is coming back to. The count ranks those
>   the wrong way round, every time — which is why the age is a weighting of its own
>   rather than a tie-break inside the count.
>
> The third one needs a fact the payload did not carry, and §4's node gains it:
> **`oldestIncident`, the moment the earliest unresolved incident on this node was
> raised**, as Unix nanoseconds. Four decisions in it are worth stating, because each
> has a wrong answer that looks reasonable:
>
> - **The oldest, not the newest and not an average.** The newest says only that
>   something happened lately, which the runtime tally's `lastActivity` already says
>   better; an average is not a fact about any incident, so nothing can be pointed at.
>   The oldest is the age of the *problem* — a process where one token parked on Friday
>   and three hundred piled up behind it has been stuck since Friday.
> - **A moment, not an age.** An age computed on the server is stale by the time it is
>   drawn, and a moment is the same fact for every reader wherever their clock is.
> - **Absent rather than zero where there is nothing to date**, which includes an
>   incident raised before the engine recorded the moment. "Not known" and "raised at
>   the epoch" are different facts, and only one of them is drawable — a zero would
>   date the process to 1970 and draw it as the oldest trouble on the estate.
> - **A collapsed application carries the earliest of its processes**, by the same
>   argument its summed count makes, read the other way round: it stands for them, so
>   how long it has been in trouble is how long the longest-parked of them has been.
>
> It costs nothing to collect. The incident scan §4 already pays for reads every
> record, and the raise time is a field on the record it is already reading.
>
> All three obey the same rules, and they are one implementation rather than three, so
> that a reader cannot be shown pictures that mean subtly different things:
>
> - **Size is the quantity, and nothing else.** A node's radius rises from the floor
>   with the **square root** of its share of the largest node on the landscape —
>   `r = floor + span · √(value ÷ peak)`. The root, because a circle's area goes up
>   with the square of its radius: a radius taken straight from the count reads as four
>   times the quantity at twice the number. Kind is unaffected — it was never carried
>   by size alone, and shape and colour still carry it (§4).
>
>   Stated that way rather than as "the area above the floor is the share", which is
>   what this record and the key first said and which does not survive arithmetic: the
>   floor offsets the relation, so at a quarter of the peak's tally the ring above the
>   floor is about 0.36 of the ring at the peak, not 0.25. What is exactly proportional
>   to the share is `((r − floor) ÷ span)²`. The rule below is where the discrepancy
>   comes from and it is deliberate; the claim about it was not.
> - **There is a floor, and it is load-bearing.** Every node keeps a minimum radius,
>   whatever its tally. A size that were purely the count would draw the quiet half of
>   an estate at nothing, and a picture with its context deleted cannot distinguish
>   "nothing here" from "not on this server". Exact proportionality and a visible
>   minimum cannot both hold at zero; the minimum wins, and the key states the encoding
>   it wins against rather than implying one that is not there. On the incident
>   weighting the floor also makes the healthy case legible: a flat picture is the
>   answer, and the key says so rather than leaving a reader to wonder whether anything
>   was measured at all.
> - **The reference is the whole landscape, and it is named.** The largest node is the
>   reference, taken before the filter and the drilldown, so narrowing to two nodes
>   cannot swell the smaller of them into the worst thing on the estate. A constant
>   would not do here as `DEGREE_FULL` does for connectivity: twelve dependencies is a
>   lot on every Atlas ever deployed, while "a lot of running instances" is three on one
>   server and forty thousand on the next, and "a lot of incidents" is one on an estate
>   that has never had any. A constant would draw one server as uniformly quiet and the
>   next as uniformly saturated. The price is that a radius means something only against
>   a stated reference, so the legend and the export stamp both state it — an area with
>   no unit is a decoration.
> - **A duration is measured against one moment per repaint.** The age weighting is the
>   only one read against a clock rather than off the node, and the canvas, the key and
>   the ranking beside them have to be three readings of one instant. Taken per node,
>   the reference would be a few milliseconds older than the node that set it, and the
>   largest node would come out larger than the whole it is a share of.
> - **They claim nothing about vocabulary.** None is a projection: no mapping, no
>   loss list, and every node keeps Atlas's own name for itself. The ArchiMate document
>   is untouched — an element's type does not change because the picture was sized by
>   load — so these entries export no document, and the constraints above about
>   authoring and round trips have nothing to bind.
>
> **The ranking beside the picture follows the weighting.** §6's ranking answers "where
> is the risk" by blast radius, with nothing selected. With a weighting on, the canvas
> ranks the estate by a tally while that column ranked it by radius, so the largest
> circle and the first row were routinely different nodes — two orderings on one
> screen, with nothing on it to say they answer different questions. The column now
> ranks by the tally the picture is drawn with, and it is not a re-listing of the
> picture: a circle gives neither the exact number (nobody reads 41 against 38 off two
> areas) nor the name, which at a zoomed-out magnification is not painted at all.
>
> §6's radius survives as the *second* number on each row, measured by the same
> direction and depth controls as everything else in this column, and that is the part
> that turns a count into a priority: forty incidents on a leaf process is a contained
> problem, twelve on something two hundred things need is an outage. Rows with nothing
> to count are absent rather than listed as zeroes, and a landscape with none of them
> says so as an answer — on the incident weighting that sentence is the good news, and
> an empty column would have buried it.
>
> The entries are defined in the browser, beside the shapes, rather than in the served
> table. That is the same split the amendment above draws and not an exception to it:
> what a node is **called** is the server's fact, and how large it is **drawn** is the
> renderer's.

### 9. Placement in the shell

The mesh becomes Panorama's landing view, reached from the app switcher. The Console
start page gains a mesh summary tile. The application start page becomes a per-role
setting rather than a global change.

Panorama does not become the product's start page. Most Atlas users are task workers
and operators for whom a landscape is not the first question of the day, and a
start page whose content depends on a modeling effort and a sharing scope is a
start page that is empty or partial for a large share of the people who see it.

### 10. Export: model exports are safe, live exports are a disclosure surface

Two export classes, and they are not interchangeable:

- **Model export** — Open Exchange XML, and rendered SVG/PNG/PDF of a view or the
  mesh's structure. Governed by ADR-0189 §4: no secrets, ids only.
- **Live export** — anything carrying observation data. This is a new disclosure
  surface that the drawn views did not have: deployment-target hostnames, incident
  detail, version and topology facts. Live exports are **redacted** to the same rules
  the observation API already applies to the requesting principal, and they carry a
  visible **observation timestamp and source instance** rendered into the artifact
  itself.

The timestamp is not decoration. An undated "all green" picture circulates inside an
organization long after it stopped being true, and is believed because it looks like
evidence.

> **Amendment (2026-09-02): the derived landscape has one export class, and the
> artifact carries its own provenance.**
> The two classes above were written for the drawn views, where the distinction is
> real: an ArchiMate view exists because somebody placed elements on it, and a
> picture of that structure discloses only what they authored. The derived landscape
> has no such half. Its structure is *read off this server's resources* rather than
> drawn, and every node on it carries an observation state — so there is no version
> of this picture that is a model export, and offering a "structure only" variant
> would only produce a landscape that hides what it knows. **Every export of the
> mesh is a live export.**
>
> What that costs is nothing, because the redaction is *inherited rather than
> re-applied*: what is written to the file is the picture the server already built
> for this principal — scope-filtered, with §3's restricted placeholders where a
> scope cut a path — serialized in the browser from the SVG on screen. There is no
> export endpoint to authorize, no second walk over an unfiltered graph, and
> therefore nothing that could disclose more than the screen it came from. That is
> the argument §6's impact analysis already makes for running on the delivered
> graph, applied to the artifact rather than to the answer.
>
> What §10 demands in exchange is that the file stand alone, and that is the whole
> of the design:
>
> - **The observation time comes from the server**, on the mesh payload, and is
>   rendered into the image. The browser's clock dates the *save*, not the reading,
>   and the two are the same number only if nobody left the tab open. A payload
>   without one says so in the artifact rather than substituting a plausible time —
>   "old" and "unknown" are different, and only the second one is true there.
> - **Everything the picture is not showing travels inside it**: which landscape
>   this is (the whole of it, filtered by a term, drilled into a node), how many of
>   its nodes were drawn, how many are hidden by the reader's access, whether it is
>   collapsed over the size budget, whether counting parked work stopped at its
>   bound, and which of §4's states this build cannot produce at all. Beside the
>   canvas all of that is in the legend; a file pasted into a ticket has no beside.
> - **The key travels too.** A hexagon nobody can name is a shape rather than a
>   worker. It is drawn from the same list the on-screen legend renders, which is
>   drawn by the functions that drew the nodes, so a third rendering cannot come to
>   explain a picture it no longer matches.
> - **The artifact is the whole landscape at full extent, not the viewport.** Pan and
>   zoom are reading aids; a file cropped to where somebody had scrolled would drop
>   nodes and say nothing about having dropped them.
> - **It is inert and self-contained.** The theme's custom properties are resolved to
>   literals so the file renders where nobody has Atlas's stylesheet; the styling is
>   harvested from the live stylesheet rather than restated for exports, because a
>   second copy would drift and a drifted export is wrong in a way only its recipient
>   can see; and every script and event handler is stripped, because an exported file
>   is opened by people who did not make it. The heartbeat is stilled — an animation
>   rasterizes at whatever phase the encoder caught, and severity is carried by the
>   ring, the badge and its glyph regardless.

### 11. Delivery position

This work sits between ADR-0189's P2 and P4, as **P2.5**, with staged dependencies:

1. **P2.5a — derived mesh.** Structure, provenance rendering, scope filtering with
   restricted placeholders, search/filter, impact analysis, size budget, L0/L1
   navigation into the existing L2/L3 views. Depends on nothing from P3 or P4: it
   ships value on an instance with no architecture model at all.
2. **P2.5b — model overlay.** Modeled-versus-present comparison. Requires P3
   bindings.
3. **P2.5c — severity on the mesh.** The three-class aggregation over live
   observations. Requires P4 — *amended*: it requires P4 for two of the seven states,
   not for the stage.

   > **Amendment (2026-08-31).** Stating the dependency at the stage was too coarse.
   > Three of §4's seven states are things the engine already knows about itself
   > without contacting anything: work parked behind an unresolved incident
   > (*degraded*), a configured worker that cannot serve work (*not ready*), and the
   > absence of either (*healthy*). Only *unreachable* and *stale* need what P4
   > brings — a source outside the process, and a freshness contract to exceed —
   > and synthesizing them from a timeout invented here would make the mesh cry wolf
   > on a schedule nobody chose. Holding the whole stage for them would withhold the
   > answer an operator opens this view for, in exchange for two states that are
   > *reported as unavailable* either way.
   >
   > So P2.5c ships the mapping, the aggregation and the states this build can
   > observe, and **every mesh payload declares the states it cannot produce, with
   > the reason**. That declaration is load-bearing, not a footnote: without it an
   > instance nothing is watching renders as uniformly healthy, and a green picture
   > that has no way to go red is worse than no picture — which is the same failure
   > §4's neutral rendering of *unbound* exists to prevent, arriving one level up.
   > It is the same discipline P3 applies to a binding it cannot resolve, where
   > *unsupported*, *missing* and *forbidden* stay three different answers.
   >
   > Aggregation is also fixed here to **containment only**. Propagating severity
   > along `calls` and `uses` would make a node's class a function of transitive
   > reachability, so one unserved worker would repaint most of a few-hundred-node
   > landscape — and a mesh that turns mostly red on a single fault is the mesh
   > nobody believes on the second one. §6's impact analysis already answers the
   > dependency question exactly, on demand and with its path.
4. **C4 projection** rides with P2.5b, since it projects a model.

Each stage ships end to end — API, embedded UI, authorization, tests, documentation,
OpenAPI — per ADR-0189's slice rule.

### Consequences

- **Positive:**
  - Panorama is useful on first boot, on an instance nobody has modeled. The
    cold-start problem that limits every standalone architecture tool does not apply.
  - The mesh's edges are derived from Atlas's own records, so they cannot drift from
    reality the way a drawn dependency does.
  - Modeled-versus-present becomes visible in both directions, which is the
    correlation ADR-0189 named as the differentiator and left without a surface.
  - Impact analysis arrives with the graph rather than three slices later.
  - The three-way separation of declared, bound, and observed data survives, because
    provenance is rendered rather than assumed.
  - C4 readers are served without a semantically dishonest notation toggle.
  - Nothing here touches the WAL, `applyToState`, or a processor.
- **Negative / trade-offs accepted:**
  - Per-principal graph computation is more expensive than one cached graph, and
    caching is per-scope. Accepted: a shared graph cannot be made correct here.
  - Restricted placeholder nodes disclose that *something* exists. Accepted as
    strictly better than an edge silently dropped, and bounded to kind alone.
  - A derived graph must be extended whenever a new resource kind is added, or it
    quietly under-reports. The derivation needs a test that fails when a store gains
    a kind the mesh does not know.
  - The C4 mapping is a public contract with its own maintenance and loss-reporting
    burden, for a projection nobody can author in.
  - A worst-of severity rule makes a large landscape red easily. Attribution is what
    keeps that actionable, and attribution is not optional.
- **Follow-ups / risks to watch:**
  - The browser size budget is a real risk against ADR-0012's buildless rule. Measure
    it before publishing a supported size, not after.
  - Pressure to make the mesh editable ("just drag this node") will arrive. It is
    derived; edits belong in the ArchiMate model or in the Atlas resource itself.
  - Pressure to make the C4 projection round-trip will arrive from the same place.
    §8 is the answer, and changing it needs a new record.
  - The mesh makes an unmodeled instance look sparse, which may push users toward
    modeling for coverage rather than for meaning. Worth watching in the UI's framing.

## Pros and cons of the options

### Structure: render the ArchiMate model as a graph
- Good: one source of truth; no derivation to keep current; no new authorization
  surface beyond the model's own.
- Bad: empty on an unmodeled instance, which is every instance on day one; edges are
  only as accurate as the last modeling session; cannot show what Atlas has and the
  model does not.

### Structure: derive from Atlas resources, overlay the model (chosen)
- Good: works with zero modeling effort; edges are facts; enables comparison in both
  directions; uses data Atlas already holds and already authorizes.
- Bad: derivation must track every new resource kind; per-principal computation;
  needs explicit provenance rendering to avoid conflating declared and observed.

### Structure: two unrelated surfaces
- Good: no correlation semantics to design; each surface stays simple.
- Bad: forfeits the comparison that motivates the feature; two navigations for one
  question; users perform the correlation by eye, badly.

### Notation: renderer theme
- Good: cheap; one model, many pictures.
- Bad: rejected by ADR-0189 §7; produces diagrams that are semantically wrong under a
  standard's name, and those diagrams get exported and believed.

### Notation: full second authoring notation
- Good: honest and complete; what UAF would require.
- Bad: a metamodel, palette, rules, and interchange per notation — far beyond the
  payoff for C4, whose audience wants to *read* a diagram.

### Notation: read-only projection with declared mapping and loss (chosen)
- Good: serves C4 readers; one-directional so no round-trip fidelity claim; loss is
  stated rather than hidden; no second source of truth.
- Bad: a mapping contract to maintain; users will ask to edit the projection and be
  told no.

## Links

- amended by [ADR-draft-starmap-decision-state](draft-starmap-decision-state.md) — §4: a
  deployed decision is healthy on knowledge, and degraded by work parked where it is called
- amended by [ADR-0601](0601-starmap-canvas.md) — §7: a landscape over
  400 nodes is drawn on a canvas laid out by Barnes-Hut, and the budget is 3000
- extends [ADR-0189](0189-panorama-architecture-modeling-and-live-overlays.md) —
  adds a derived landscape altitude above its drawn views, and answers the C4
  question its §7 left open without reopening the notation-as-theme ban
- respects the observation states and overlay rules of ADR-0189 §6, the ownership and
  sharing boundary of [ADR-0071](0071-sharing-scopes.md) and
  [ADR-0128](0128-process-applications.md), and the API service shape of
  [ADR-0147](0147-splitting-the-api-server-object.md)
- constrained by [ADR-0012](0012-web-ui-app-shell.md) (buildless, CDN-free shell)
- reuses [ADR-0124](0124-server-side-diagram-auto-layout.md) /
  [ADR-0127](0127-layered-layout-pipeline-and-invariants.md) as the layout fallback
- terminates its drilldown in the live overlay and the replay of
  [ADR-0065](0065-multi-token-process-replay.md)
- leaves [ADR-0099](0099-archimate-enterprise-architecture-view.md) untouched: Atlas's
  own architecture documentation keeps Markdown as its source of truth
- historical context may later come from
  [ADR-0142](0142-prometheus-metrics.md) and
  [ADR-0114](0114-opensearch-event-exporter.md), as ADR-0189's P5 already provides
