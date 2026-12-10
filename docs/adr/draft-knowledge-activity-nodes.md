# ADR-DRAFT: A node per activity in the knowledge graph

- **Status:** Accepted (2026-12-10, by the programme owner, with the four recommendations below)
- **Implementation:** Partial
- **Date:** 2026-12-10
- **Deciders:** programme owner (pblumer)

## Context and problem statement

The knowledge graph (ADR-0420, ADR-0588 to ADR-0592) is drawn at process level: applications, processes, definitions, workers, decisions and what is modeled and asserted about them. Since ADR-0595 a `calls` or `uses` relationship names the BPMN element it comes from, with `element` and `elementType`, so a query can ask which task evaluates a decision.

That answers questions about tasks that call or use something. Every other activity is still invisible:
- user tasks
- script tasks, send and receive tasks
- subprocesses
- a service task that runs in the engine

Questions like these remain unanswerable:
- "Which processes have user tasks?"
- "How many tasks of which type does each process have?"
- "Where are instances waiting right now?"
- "Which policy applies to this approval step?"

ADR-0595 named the way to answer them, an activity as a node, as its option 1 and left it to its own record. This is that record.

## Decision drivers

- **The question is about the step**, not the process: its type, its name, what it does and what runs through it.
- **Estate size, not population size.** ADR-0403 rule 2 and ADR-0420 §1 allow only kinds that grow with what people author and deploy. Activities do; tokens and instances do not.
- **The graph should stay a landscape**, not a copy of every diagram. A process model is drawn in the Modeler; the graph shows how the estate hangs together.
- **What exists keeps working:**
  - every query written against `calls` and `uses` between processes
  - call chains of up to 16 hops
  - the estate view
- **No new visibility rule** (ADR-0587 §3).
- **The index stays a filter, not a store of facts** (ADR-0589 §5).

## What it means on a real installation

A sample of 40 of the 317 processes on atlas.blumer.cloud (2026-12-10, current versions, read-only) gives these numbers per model:

| element | mean | median | max | extrapolated to 317 processes |
|---|---|---|---|---|
| activities | 10.2 | 2 | 47 | ≈ 3,200 |
| events | 7.2 | 4 | 24 | ≈ 2,300 |
| gateways | 4.05 | 1 | 23 | ≈ 1,300 |
| sequence flows | 20.9 | 6 | 95 | ≈ 6,600 |

- **The graph today** has about 1,350 nodes. That count rests on the installation's listings: 694 definitions, 317 processes, about 120 applications, about 95 decisions, 50 classes, 27 capabilities, 3 value streams with 14 stages, and some dozens of workers.
- **Activities as nodes** add about 3,200 nodes and as many `contains` edges, so the graph has about 3.3 times as many nodes. Events and gateways would add another 3,600. To mean anything, they would also need the 6,600 sequence flows as edges.
- **The sample is lumpy.** A typical hand-built model has seven elements. About half of the growth comes from one generated template ("Software-Lebenszyklus", 81 elements), which recurs in about 45 applications.
- **Activities by type in the sample:**
  - service task 238
  - send task 44
  - script task 39
  - user task 32
  - subprocess 31
  - business rule task 20
  - call activity 2
  - transaction 1
- **Data objects:** none of the 40 models has one, nor any data association. Data moves through process variables and I/O mappings.
- **All versions:** counting activities per definition (694) rather than per process roughly doubles every figure.

## Considered options

1. **A node per activity**: tasks of every kind, subprocesses and call activities of the process's current version, contained by their process.
2. **The diagram in the graph**: activities, events and gateways as nodes, and sequence flows as edges.
3. **Leave it at ADR-0595**: element and type stay on `calls` and `uses` only.
4. **A list on the process**: the process node carries its activities' types and names as properties.

## Decision outcome

Chosen option: **option 1, "A node per activity"**. The owner accepted it on 2026-12-10, with each of the recommendations below: flat containment, the process-level relationships kept, no events or gateways as nodes, and no activities in the estate view by default. It answers the questions that are about steps, it grows the graph by about a factor of three rather than six, and it keeps the graph a landscape. Option 2 copies the Modeler into the graph. Option 3 leaves user tasks and every task that uses nothing unanswerable. Option 4 cannot be walked, governed or counted per type without list functions.

### 1. The kind
- **`activity`:**
  - layer: derived
  - tier: T1
  - cardinality: estate
- **Identity:** `activity:<appKey>/<processId>/<elementId>`.
  - BPMN ids are unique within a definition, so this names one element at every nesting depth.
  - The identity has a three-part shape that the catalogue does not have yet.
- **Source:** the compiled definition of the process's current version. This is the deployment that `process`, `calls` and `uses` already read (`latestDeploymentByProcessID`). Older versions do not get activities; a definition stays a single node.
- **Which elements:**
  - every task type (service, user, script, send, receive, business rule, manual, and the plain task)
  - `subProcess`, `adHocSubProcess`, `transaction` and `callActivity`
  - not events, gateways or sequence flows
- **Label:** the element's name, or its id when it has none.
- **The node property `elementType`:** the BPMN XML name, as ADR-0595 spells it (`userTask`, `serviceTask`, `subProcess` …). Every other kind reads `null`. A type filters, as a kind does, so the index may hold it (ADR-0589 §5).
- **Visibility:** as its application, by the application's sharing scope (`knowledgeAppAuth`), the rule its process already follows. This is no new rule.

### 2. The relationships
- **`contains`** runs from the process to each of its activities.
  - Nesting is flat: an activity inside a subprocess is also contained by the process, not by the subprocess. One hop then reaches every step of a process.
  - Nesting may be added later as its own kind (`part-of`), without changing `contains`.
- **From the activity:**
  - a call activity `calls` the process it reaches
  - a task that runs a worker or evaluates a decision `uses` it
  - each relationship carries the same `element` and `elementType` as its process-level twin
- **The process-level `calls` and `uses` of ADR-0595 stay** as the process's summary. Queries between processes, call chains and the estate view are unchanged. The price is that a call or use exists twice, once from the process and once from the activity.

### 3. Observed
With `"observed": true`, an activity carries the ADR-0080 counters of its element in the current deployment:
- `live`: tokens at the element now
- `completed`: its visits

Both are maintained counters, read in O(elements), as the process statistics route reads them. Severity follows when the incident tally is kept per element. Until then the activity has none.

### 4. The views
- **The estate view** does not draw activities unless they are asked for by kind. An application's landscape stays the size it is.
- **Atlas Graph Query:**
  - an activity is drawn like any derived node; its caption names the element type
  - the panel shows the element id, its process and the observed numbers
  - a process's **+n** grows by its activities
- **Open in Starmap** on an activity opens its process, with a note saying so, because the starmap draws no activities.
- **The schema route, completion and the MCP tools** learn the kind and the property from the catalogue, as they learn every kind.

### 5. What comes later, in their own records
- **The data map:**
  - `reads` and `writes` from an activity to the class its data object is typed with (itemSubjectRef, ADR-0053, ADR-0230)
  - the state a write sets (ADR-0259) as a property
  - all read off the compiled data associations
  - it waits until models carry data objects; none of the sampled ones does
- **Statements about an activity:** `governs` and `about` may then name an activity. An activity removed from the model leaves such a statement unresolved, as a removed process does today.
- **Events, gateways and flows** (option 2), if a question needs them.

### Consequences
- **Positive:**
  - Questions about steps get answers: user tasks per process, tasks by type, where work waits, which step calls what.
  - The graph stays a landscape. The process-level relationships and every query on them are unchanged.
- **Negative / trade-offs accepted:**
  - About 3.3 times as many nodes on atlas.blumer.cloud, and as many more `contains` edges.
  - A call or use exists twice, from the process and from the activity.
  - `MATCH (n)` and `count` over all nodes mean something else.
  - A process's **+n** grows.
  - Nesting is not shown in the first step.
- **Size is not the risk.** The index was measured at about a million nodes: 6.7 s to build 1.08 million nodes and 3.5 million edges with 500,000 statements, 38 MB, and a depth-4 walk p99 of about 20 µs (ADR-0588 As built, AKE5 E7). About 4,600 nodes is half a percent of that. The first PR confirms it with the index bench and does not wait on it.
- **Follow-ups / risks to watch:**
  - The views are where size shows: a process's **+n**, an unfiltered `MATCH (n)`, and the estate view, which is why it leaves activities out by default.
  - Generated templates dominate the growth. If a view suffers, a per-application switch is the lever, not a cut in what an activity is.

### Delivery
1. The kind, derivation, index (node type table), authorization, the estate view's default, and the bench confirmed.
2. Query and schema (`elementType` as a node property), the observed counters, docs and the MCP description.
3. The console (kind, caption, panel, Open in Starmap to the process) and the estate view's default.

### As built
**Step 1 (2026-12-10)** also took the query side of step 2, because the property costs a line once the index holds the type:
- **Catalogue:** the kind `activity` with a three-part identity shape. `contains` now names `process → activity` beside `application → process` and `application → class`, and checks the exact pair, so no application contains an activity and no process a class. `calls` and `uses` may start at an activity.
- **Derivation:** `readOwnedFacts` lists the activities of each process's current version. A transaction reads `transaction`; the compiler's split types read as the modeller wrote them (a worker's, a script job's or a simulated service task reads `serviceTask`, a script job `scriptTask`), and a manual task reads `task`, because the compiler keeps no difference. Names come from the deployed document, through the element name cache the portal's progress view already keeps, since the compiled process keeps names only for user tasks.
- **Index:** a node carries a type number into a table of the snapshot's element types (`Pin.ElementType`).
- **Query:** `elementType` is a node property; answers carry it on the node. `applicationOf` scopes an activity by its application, and the estate view's default kinds leave it out.
- **Visibility:** `activity` maps to the application rule in `objectauth.ByKind`.
- **Console:** only the kind's name and colour, so a query's answer draws it; caption, panel and Open in Starmap are step 3.
- **Bench:** `BenchmarkBuildWithActivities` builds 250,000 processes with 750,000 activities (1 million nodes) in 3.1 s; `BenchmarkBuild` at 1 million nodes takes 5.9 s against 5.7 s on main, within its noise.

## Pros and cons of the options

### A node per activity
- Good: every step and its type can be asked about, walked to, counted and later governed.
- Good: it grows the graph by about a factor of three and leaves the process level as it is.
- Bad: one more kind to resolve, authorize and draw; calls and uses exist twice.

### The diagram in the graph
- Good: everything the model holds is in the graph.
- Bad: about six times as many nodes, plus as many flow edges, for a copy of what the Modeler already draws.

### Leave it at ADR-0595
- Good: nothing grows.
- Bad: user tasks, script tasks and subprocesses stay unanswerable.

### A list on the process
- Good: no new kind.
- Bad: lists cannot be walked or governed, and counting by type needs list functions the language does not have.

## Links

- relates to ADR-0595 (the element behind a call or use, whose option 1 this is), ADR-0420 (one graph model), ADR-0403 (estate, not population), ADR-0589 §5 (what the index holds), ADR-0587 §3 (no new visibility rule), ADR-0080 (per-element counters), ADR-0591 and ADR-0592 (Atlas Graph and its query language)
- later: ADR-0053 and ADR-0230 (data objects and their classes), ADR-0259 (data object lifecycle states)
