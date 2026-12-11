# Atlas Roadmap

This roadmap describes the intended evolution of Atlas. It is a direction, not a contract — order and scope will shift as the project learns. Milestones are deliberately vertical: each one should produce something that *runs*, not just a layer that sits unused.

Status legend: 🔲 not started · 🚧 in progress · ✅ done

---

## Milestone 0 — Foundations ✅

The skeleton that proves the three pillars fit together end to end.

- ✅ Project layout, module, CI (build, test, lint, vet, race detector)
- ✅ `model`: record header, `ValueType`/`Intent`, hand-written binary codec + round-trip tests
- ✅ `wal`: segmented append-only log, group commit (one fsync per batch), forward iteration
- ✅ `state`: Pebble-backed store, transactions, column-family/index helpers
- ✅ `engine`: single-writer processor loop, batch cycle, `ProcessingContext`
- ✅ `applyToState` used identically live and on recovery; crash-recovery test
- ✅ Minimal `compiler`: BPMN-XML parse → resolve → linearize to `CompiledProcess` (programmatic builder + `Parse`); deeper validation followed in Milestone 1 (`compiler/validation.go`, ADR-0026)
- ✅ Behaviors: none/start event, end event, sequence flow, **service task**
- ✅ `job`: dedicated `job` package — in-process worker subscription that pulls activatable jobs and feeds completions back (ADR-0007); leases, retries and fencing followed over HTTP — only a gRPC transport is still undecided (Milestone 4)
- ✅ **Goal: execute `Start → ServiceTask → End` and recover it across a restart** (deployment was programmatic then; XML deploy followed)

## Milestone 1 — Core BPMN 🚧

The control-flow basics most real models use.

- 🚧 **BPMN 2.x Conformance (CON) programme — CON2–CON4 test implementation active, acceptance pending**: [programme plan](docs/planning/bpmn-conformance-program.md), [source baseline](docs/planning/bpmn-conformance-baseline.md), [normative inventory seed](docs/planning/bpmn-conformance-feature-inventory.md), [implementation runbook](docs/planning/bpmn-conformance-implementation-runbook.md), and [operational manifest](docs/programs/bpmn-conformance/program.json). CON0 audits OMG BPMN 2.0.2 against the implemented compiler/engine and tests; CON1–CON5 deliver truthful cataloguing, executable/negative/recovery/differential evidence and reporting; CON6 addresses separately approved engine gaps. **Current <!-- con:features -->40<!-- /con --> registered features / <!-- con:patterns -->9<!-- /con --> patterns and "Gaps: None" are registry-local figures, not proof of complete OMG coverage.** The provisional [machine-readable normative candidate register](conformance/registry/registry.json) and [generated separate coverage report](conformance/NORMATIVE_COVERAGE.md) hold <!-- con:candidates -->105<!-- /con --> candidate rows, a 13×8 event legality matrix and <!-- con:wcp -->43<!-- /con --> independent WCP identifiers, **without an approved denominator or any OMG conformance claim**. CON0 (denominator and scope) and CON1 (register and reports) were accepted by the owner on 2026-12-07, without a review of each row; every row stays provisional until it is read against the text. The [CON2 exact execution/negative diagnostics](conformance/normative_oracles_test.go), [CON3 midflight replay and continuation](conformance/recovery_midflight_test.go) and [CON4 independent <!-- con:differential -->5<!-- /con -->-model differential](conformance/differential/differential_test.go) were merged as **subset** candidates in PR #1622, with a mandatory non-skipping reference-engine CI job; a second increment adds [event, end-event and flow execution oracles](conformance/normative_events_oracles_test.go) and grows the restart table to thirteen mid-flight checkpoints. Broader normative semantics, full-state family proof, cross-engine translations and every slice acceptance are still open.

- ✅ `expr`: FEEL compile-once/eval-many with `inputs` analysis — reused from
  `github.com/pblumer/feel` behind an `expr` boundary ([ADR-0015](docs/adr/0015-reuse-feel-engine.md)).
- ✅ **Script tasks**: evaluate FEEL in-engine (reading input variables) and write
  the result variable, so an instance runs to completion with no external worker.
  Recovery-tested (the result is written into the event and re-applied on replay,
  never re-evaluated).
- ✅ Process variables: a variable store with **input binding** — instances start
  with variables (`{"variables": {…}}`), script tasks read them, and Operations
  shows them per instance. Variable scopes, propagation and input/output mappings
  followed ([ADR-0068](docs/adr/0068-task-io-variable-mappings.md)).
- ✅ Exclusive gateway (data-based XOR): takes the first outgoing flow whose
  compiled-FEEL condition is true, else the default flow. Recovery-tested (the
  chosen branch is captured by which element activates, never re-evaluated).
- ✅ **Parallel gateway** (AND): forks a token onto every outgoing flow and joins
  by waiting until a token has arrived on each incoming flow, then fires once.
  Synchronization rides the element-instance lifecycle (arrived branches park on
  the join), so it replays deterministically and a half-arrived join survives a
  restart — recovery-tested. Cyclic joins and inclusive (OR) joins still to come
  (ADR-0024).
- ✅ **Inclusive gateway** (OR): the split takes every outgoing flow whose FEEL
  condition holds (or the default); the join waits until no token could still
  arrive — no live token upstream and none in flight toward it — then fires once
  for exactly the branches the split took. Correct for reconverging splits with
  pass-through branches (no double fire), and recovery-tested. Cyclic inclusive
  joins still to come (ADR-0033).
- ✅ **Input/output variable mappings** ([ADR-0068](docs/adr/0068-task-io-variable-mappings.md)):
  generic `zeebe:ioMapping` on job-backed activities, backed by **activity-local
  variable scopes** and scope-chain FEEL resolution — Camunda-faithful semantics
  (input mappings create locals the activity sees; output mappings promote only
  selected, possibly reshaped values to the parent scope; unmapped names resolve
  up the chain). Built on the existing `FlowScopeKey`/`ScopeKey` model and the
  `DecisionInputMapping` compile path: sources compile at deploy (I5), mapping
  results freeze into variable events so replay re-applies rather than
  re-evaluates (I6), and the activity-local scope is dropped via a deterministic
  scope-drop event on completion. Delivered: scope-chain resolution
  (`ResolveVariable`), compiler parsing (`compiler.IOMapping`), the engine apply
  (activation writes locals, completion promotes, then drops), the inline and
  polyglot script workers reading up the chain, and the **Modeler properties-panel
  I/O-mapping editor** (input/output lists on service, script, and user tasks).
  The **DMN worker now resolves input mappings up the full scope chain**
  ([ADR-0084](docs/adr/0084-csv-batch-validation.md)), and **exclusive/inclusive
  gateway conditions resolve over the scope chain too**
  ([ADR-0086](docs/adr/0086-gateway-conditions-resolve-over-scope-chain.md)), so a
  business rule task or a gateway nested in a subprocess or a multi-instance body
  reads its enclosing scope's variables (e.g. a per-row `inputElement` or a
  per-row `verdict`) rather than only the process root. The two items this entry
  carried as remaining are closed: the connector workers read up the chain because a
  task's input mapping *is* the outbound payload
  ([ADR-0174](docs/adr/0174-connector-payloads-are-the-input-mapping.md)), and embedded
  subprocesses reuse the same local-scope machinery
  ([ADR-0074](docs/adr/0074-embedded-subprocesses.md)). **ADR-0068 is complete.**
- ✅ **Data objects** ([ADR-0053](docs/adr/0053-first-class-data-objects.md)):
  first-class, typed, event-sourced data — not the decoration most engines settle
  for. The foundational slice landed: a modeled `<dataObject>` (its name,
  `isCollection`, and optional `<dataState>`) compiles into the process, and at
  instance creation each is seeded as a distinct `VTDataObject` entity bound to the
  instance scope, carrying its declared initial **data-state**. Its value (a
  `VarJSON`-capable payload, ADR-0037) and every state transition are durable
  events written to a `cfDataObject` current-value family plus a `cfDataObjectSnapshot`
  history family (the ADR-0048 two-write pattern), so the data-state history and
  lineage rebuild identically on replay — recovery-tested. Seeded objects are also
  read over the HTTP API (`GET /api/v1/instances/{key}/data-objects`, name + state +
  typed value). **Data output associations now write them**
  ([ADR-0058](docs/adr/0058-data-output-associations.md)): a
  `<dataOutputAssociation>` on an activity evaluates an `<assignment><from>` FEEL
  expression over the instance's variables when the activity completes and emits a
  `DataObjectStateChanged` — setting the object's value and advancing its data state
  to the one on the target `<dataObjectReference>` (`received → approved`), so the
  state history becomes a real trail; recovery-tested. **Data input associations
  read them back** ([ADR-0059](docs/adr/0059-data-input-associations.md)): a
  `<dataInputAssociation>` on an activity, at activation, reads a source data
  object (bound into the FEEL scope under its name), optionally transforms it with
  an `<assignment><from>` expression, and writes the result into a process variable
  the activity then reads — so an `order` one step wrote flows into the next step's
  FEEL; recovery-tested. Data now flows both ways. **Field-level writes**
  ([ADR-0060](docs/adr/0060-field-level-data-object-writes.md)) let an output
  association target one member of a structured object via its `<assignment><to>`
  (e.g. `name`): the engine reads the object's current JSON, sets that member, and
  writes the merged canonical value back — so a record accrues field by field across
  steps, and writing a member into an unset object creates it. The **Modeler** now
  authors all of this (ADR-0053): a `DataObjectReference` panel (name, data state,
  collection) and an association panel (the FEEL value, the target member/variable),
  with input associations defaulting their target on draw. **The Operations replay
  now has a Data tab** (ADR-0230, slice 1): every data
  object the instance carries, with its declared class (the `itemSubjectRef` BPMN
  leaves opaque), its collection flag, its current data state and typed value — and,
  expandable per object, the **state trail**: every durable write, the state it moved
  the object into, and *which element made it*. That last fact is newly recorded —
  `DataObjectValue` gained a `ProducerKey` stamped at the one point every data-object
  write funnels through, the same answer variables got in
  [ADR-0219](docs/adr/0219-variable-write-attribution.md), because a diff of two
  snapshots credits both branches of a fork with both writes. It is an appended field,
  so instances already on disk still read and simply report their writes as
  unattributed. Next, per that record: the **information model** — a UML class-diagram
  subset owned by a process application, giving `itemSubjectRef` something real to
  resolve against, so a data object has a declared type across processes and the
  Problems panel can check data flow against it; then the instance **object diagram**,
  and **data stores** bound to a class and a Worker (the cross-process channel BPMN
  never specified).
- 🚧 **The process information model** (ADR-0230): the
  answer to the one thing BPMN structurally cannot say. A `<dataObject>` is scoped to
  one process definition and its `itemSubjectRef` points at a type the specification
  deliberately leaves opaque, so two processes that both handle an order share a
  five-letter string and nothing else. **Slice 2 landed**: a **UML class-diagram
  subset** owned by a process application (ADR-0128, inheriting its sharing scope
  like a Panorama model), with its own `api/infomodel` service and sidecar store.
  A class carries typed attributes with multiplicities, and — the part BPMN has no
  equivalent for — a **business key**, the fact that makes `Order#ORD-1` the same
  order in three processes. Three stereotypes (business object, value type,
  enumeration) drive a **relationship matrix served to the browser rather than
  duplicated in it**, so the canvas refuses mid-drag exactly what the server refuses
  on write, in the server's own words; refusals distinguish *out of subset* (UML
  allows it, this build does not) from *the notation says no*. Whole-model validation
  runs on every write and a model that does not validate is not stored, so a deploy
  resolving a type against it never meets a half-model. A **JSON Schema projection**
  (draft 2020-12) derives the runtime contract per class and **reports what it
  dropped** — a JSON document is a tree and a class model is a graph, so composition
  becomes containment and associations are named as loss. The UI is a new top-level
  **Data** area: *Model* is the class canvas (drag, connect, a properties panel, a
  problems bar), *Instances* the same subject one altitude down — every data object
  the running instances carry, grouped by declared type, marking which of those types
  is actually modeled. **Slice 3 landed**: the type slot now *resolves*. A data
  object's `itemSubjectRef` is looked up in the owning application's information
  model at deploy and in the Problems panel's dry run, and three checks follow from
  it — a declared type nothing models, a write targeting a member the class has no
  attribute for (ADR-0060's named follow-up, walked through dotted paths and refused
  where it would cross a primitive or an enumeration), and ADR-0053's headline
  example: *"reads `order`, and nothing upstream produces it"*. That last one needs
  no vocabulary at all — it is reachability over the compiled graph, deliberately
  conservative, so a loop whose writer precedes its reader is not flagged and an
  activity reading what it will only write on completion is. Findings reach the
  Modeler's Problems panel (which now names the application it is asking about) and
  a deploy's warnings; **none of them refuses a deploy** — a model is routinely drawn
  before the vocabulary it names exists. The Modeler gained the **Type** field the
  slot needed, suggesting the application's modeled classes, and with it a fix for a
  silent data-loss bug: `itemSubjectRef` is a *reference* in the bpmn moddle, so a
  model carrying the shorthand `itemSubjectRef="Order"` lost its types on any round
  trip through the Modeler. Declarations are now repaired on import and written as
  proper `<itemDefinition>`s, which the compiler resolves through — so a class name
  that is not a valid XML id (`Line item`) is expressible for the first time.
  **Slice 4 landed**: the instance **object diagram**, the run-time twin of the class
  diagram and the reason UML was the right notation — the standard already draws
  types and instances as two diagrams, which is exactly Atlas's design-time/run-time
  line. `GET /api/v1/instances/{key}/object-graph` derives it server-side (the rules
  for what relates to what are model semantics, so the browser gets nodes and lines
  to draw rather than a second copy of the rules): each data object becomes a UML
  object node with its class's attributes in the class's own order, its business key
  marked, and a member the value does not carry shown as *absent* rather than blank.
  Two things become a line, and they are different claims — a **part inside its
  whole's value** (composition, read off the value) and a **business key one object
  holds for another** (an inference from two values agreeing, drawn dashed). A
  reference matching nothing here is **stated, not dropped**: it is the edge of what
  one instance can see, and precisely the boundary slice 5 removes. An application
  that models nothing still gets its objects drawn, and the graph says it is
  degraded. **Slice 5a landed**: the **data-centric index** — `GET /api/v1/data-objects`
  now answers the question BPMN structurally cannot express, *which instances, across
  which processes, are carrying this order*, filtered by class and by **business key**.
  With `?history=true` it sweeps finished instances too, which costs a longer walk and
  nothing on disk: a finished instance keeps its data objects until it is purged, and
  retention is opt-in (ADR-0115). It is deliberately a **sweep and not a durable
  index** — one would have to live in `applyToState`, know what a business key is (the
  engine reads integer indices; the key lives in design-time state it must not read),
  and be swept by a purge that deletes by instance-key prefix and could not reach it.
  That is a decision of its own, worth taking when a sweep starts to hurt. The answer
  says how many instances it examined and whether a bound stopped it, because a
  partial answer read as a whole one is the worst thing an index can do. Data ›
  Instances groups by class and then by key — one datum, several instances — and the
  object diagram's "this customer is not in this instance" note now links straight
  into it. **Slice 5b landed** — the *declarative* half of data stores. A
  `<dataStoreReference>` is parsed for the first time (it compiled to nothing before,
  so a model could say where its data lives and Atlas would not read the sentence),
  resolved through its `<dataStore>` root element to the store's own name, and folded
  per process the way data objects are. A **data store lives in the application's
  information model**, beside the classes rather than inside one — a store is per
  application, declared once and named by every process that reaches it, and keeping
  it out of the classes is what leaves a class storage-agnostic: an Order is an Order
  wherever it is kept, and only the store says where. It names the class it holds and
  the Worker that keeps it, and the class must be a **business object with a business
  key**, because a process reads from a store by naming which thing it wants and
  nothing else names one. The class canvas draws it as a cylinder with an annotation
  line to its class — not an association, because nothing in the model *relates* those
  two. A deploy resolves it: a store the application does not declare, and a store no
  Worker backs, are both warnings, because a diagram is drawn before the store is
  modeled and a store is modeled before somebody wires it. Mode is `read`; writing
  through a store is refused as *out of subset* and stated as such, since it is a
  transaction against something outside the engine whose durability guarantee stops at
  its own log. Next: the **runtime read** — the one remaining piece, and the one that
  needs its own record (an activity reading a store must park on a job, which is
  either a two-phase activation the engine does not have, or a Worker Type that
  delegates to the store's Worker). **Slice 5c landed** — the model can now be
  *brought in*. A data model is normally drawn in a UML tool long before anybody opens
  Atlas, and retyping it by hand loses the one fact BPMN has no equivalent for: the
  business key. `POST /api/v1/infomodel/import` reads two documents — Atlas's own JSON
  (so a model moves between applications and installations through the document the API
  already hands out) and the **XMI 2.5.1** a UML tool exports — and detects which from
  the document itself, because a tool writes `.uml`, `.xmi` and `.xml` for the same
  file. ADR-0230 had left this out ("an export, not an interchange … until it is
  tested"); what makes it safe is that an import goes through the same subset the canvas
  writes through and **states every loss**. An interface, an operation, an n-ary
  association, a `0..5` multiplicity, a generalization that closes a cycle: each comes
  back as a note naming the element, as *dropped*, *adjusted* or *info*. Data › Import
  shows that report before anything is stored, from the same call that stores it. Two
  readings are deliberate rather than literal — an `isID` member whose multiplicity the
  document never states is read as required, because reading it as optional would throw
  the business key away, and a document with no geometry is laid out on a grid, since
  XMI keeps the picture in a file of its own. Next here: an XMI *export*, which ADR-0230
  named and which would make the pair symmetric. Merging an import into an existing
  model is deliberately not done — reconciling two versions of a class is a modeling
  decision, and it belongs to the person. **The vocabulary now has a reading of its own**
  (ADR-0338): every reading until here ran from the process
  outwards, so somebody about to rename `Order.total` or retire an enumeration literal could
  see what an Order *is* and nothing about what would break. **Data › Business objects** lists
  every class of every model the caller may view — business objects, value types and
  enumerations together, in the console's shared table — deliberately **across applications**,
  because two applications modelling the same Order is the failure this area exists to prevent
  one level up, and a per-model view cannot show it. Opening one says **where it is used and
  how**: every deployed process that declares a data object of it, and every element that
  reads it, writes one member of it, moves it into a state or names the store it is kept in,
  with the element, the member and the state named — beside the model's own uses (an attribute
  typed with it, an association, a lifecycle taking its states from it, a store holding it),
  which for an «enumeration» are normally the only uses there are, so a process-only reading
  would have reported the vocabulary's most shared elements as dead. It **guesses nothing** (an
  untyped data object whose name resembles a class is not a use) and reads only what the
  installation runs — the deployed, active, latest version of each process, a Modeler draft
  being uncompiled — which the page states where it makes the claim. Computed on every call and
  stored nowhere, for ADR-0310's reason: the names are already the mechanism. Next here: a link
  from the class canvas into the reading, which waits on what a navigation out of an editor
  holding unsaved state should do.
- ✅ Compiler validation: reachability, gateway coverage, scope consistency (`compiler/validation.go`), and the same checks as a dry run over `POST /api/v1/validate` ([ADR-0026](docs/adr/0026-problems-panel-and-versioned-validation.md))
- 🚧 **Conformance tests against a curated BPMN model set** — the
  [`conformance/`](conformance/) package scaffolds the suite: a register of BPMN
  execution features mapped onto the workflow control-flow patterns (so gaps are
  visible in `conformance/COVERAGE.md`), plus four layered correctness oracles per
  model — golden token traces, replay equivalence (I4, free on every model),
  structural invariants (no orphan tokens), and metamorphic equivalence
  (behaviorally equal models must agree despite different shapes). Self-completing
  scenarios landed (sequence, exclusive gateway, parallel fork/join, a metamorphic
  pair), plus a **deterministic driver for parking features** — declarative steps
  that complete a job (user/service task), deliver a message, or advance the clock
  past a timer, driving the parked instance to completion while replay stays
  log-only, reaching parked jobs, messages and timers, **receive tasks**,
  interrupting/non-interrupting **boundary events**, the **event-based gateway**
  (deferred choice, WCP-16), **message/timer start events** (where the instance is
  born from a trigger, not CreateInstance), and the **incident lifecycle**
  (`FailJob` raises, `ResolveIncident` resumes) — 16 scenarios. It also has an
  **adversarial half**: negative models that are well-formed but structurally
  invalid and must be rejected at compile (dangling flow, bad boundary host,
  unknown message), asserted by `TestNegativeModels`. Now also covering the
  **interrupting boundary error** event (a job throws a business error the
  boundary catches) and **signal** throw/catch (a 1:n broadcast within an
  instance), **embedded subprocess**, **parallel and sequential multi-instance**
  (the sequential one driven one job at a time), and **call activity** (a
  two-process model where the runner deploys both, instantiates the named root,
  and filters the spawned child instance out of the captured trace), **interrupting
  signal boundary**, **compensation** (a compensable activity's boundary links to a
  handler that a compensation throw runs), and the **inclusive (OR) gateway**
  (multi-choice split + synchronizing merge, WCP-6/7), and the **signal start
  event** (a trigger process's broadcast births the root instance, captured while
  the trigger instance is filtered out by definition key), and a **first-class data
  object** written by an output association and read back by an input one (the
  trace now surfaces data objects with their advancing data state, e.g.
  `order[approved]=100`), and **field-level data-object writes** (members accrued
  across steps into one structured object, `order={"id":"ORD-1","total":100}`), and
  a **collection data object** (an `isCollection` list-valued object round-tripped,
  the trace marking it `items[collection]=[10,20,30]` — collection-ness is
  compile-time metadata surfaced from the process, not the runtime value), and a
  **transaction subprocess with cancel** (a cancel end event rolls the transaction
  back — compensating a completed compensable activity — and the transaction's
  cancel boundary routes to a handler instead of the normal end, ADR-0108) — 30
  scenarios, plus a fourth negative model pinning that a **terminate end event** is
  rejected at compile rather than silently degraded. A **fifth oracle** now
  landed: a **differential** against an independent engine (Node's `bpmn-engine`) —
  the same process run on both, comparing a normalized control-flow projection
  (did it complete, which activities ran), so a bug where Atlas is consistently
  wrong shows up as disagreement with a second implementation. It covers the pure
  control-flow subset (sequence, exclusive/parallel/inclusive gateways) and is
  opt-in behind a build tag (needs Node), out of the default test/coverage path.
  Next: grow the differential's reference translations, plus data-object lineage
  and error/message end events.
- ✅ **Business rule tasks** (DMN via the embedded [temis](https://github.com/pblumer/temis)
  engine, [ADR-0014](docs/adr/0014-dmn-business-rule-tasks-via-temis.md)): the
  element, its behavior, and evaluation through the job path landed as a vertical
  slice. **The single-binary server now executes them end to end**: a project
  bundle-deploy ([ADR-0034](docs/adr/0034-projects-and-artifacts.md)) resolves the
  DMN reference, snapshots and registers the model with the deployed process, and
  an in-process DMN worker evaluates the decision when a token reaches the task —
  so a deployed instance runs to completion instead of parking, and the model
  re-registers from its snapshot on restart. The DMN job type is pinned to a
  reserved global index so one worker serves every process without colliding with
  service-task types. **Input/output variable mappings are now wired**
  ([ADR-0039](docs/adr/0039-dmn-io-variable-mappings.md)): a decision reads its
  inputs from process variables via Zeebe io-mapping inputs
  (`<zeebe:input source="=…" target="…">`, FEEL evaluated over the instance off the
  hot path, overriding constant `<atlas:decisionInput>` values), and its result is
  written back into the `resultVariable` process variable through an output-carrying
  job completion — so a downstream gateway routes on the decision. **A second
  evaluation mode landed** ([ADR-0050](docs/adr/0050-temis-decision-connector.md)):
  a business rule task marked `<atlas:temisConnector connector="…">` is a *central*
  decision, evaluated by a remote temis service through the worker/job path
  (ADR-0036/0041) instead of the embedded library — same authoring and I/O mappings,
  only the evaluation locus differs, and a central decision needs no local model at
  deploy. The `temis` trio (registry/client/worker) and the shared
  `dmn.DecisionHandler` core landed, and **its worker is now wired into
  the single-binary server run loop**, and **workers are now operator-managed in
  the Console** ([ADR-0041](docs/adr/0041-connector-management-and-secret-store.md)):
  durable worker records (`{name, endpoint, credentialsRef, enabled}`) live in
  a sidecar store with CRUD on Organization → Workers, the endpoint token is a
  reference resolved from `ATLAS_CONNECTOR_<REF>_TOKEN` at runtime (never stored),
  and a change rebuilds the live registry — so a central decision runs against the
  configured temis service without a restart (server end-to-end tested). Environment
  config (`ATLAS_TEMIS_CONNECTORS` + `ATLAS_TEMIS_<NAME>_URL`/`_TOKEN`) still works
  as the base. Wiring the clio/REST workers the same way, health probes, and
  external vendor workers remain ADR-0041 follow-ups.
  **A decision can now be authored in Atlas** ([ADR-0062](docs/adr/0062-embedded-dmn-editor.md)):
  the business rule task panel has "＋ New decision" / "Edit" buttons that reach an
  embedded **dmn-js** editor (vendored, same family as the bpmn-js modeler) — a
  DRD + decision-table authoring surface. On save the model is stored (new reference,
  or overwritten in place when editing) and the decision's inputs and output are
  adopted into the task automatically through the existing picker path, so the
  empty-dropdown round trip (author elsewhere → export → upload → pick) is gone. This
  reverses ADR-0014's "no DMN authoring" non-goal for the decision-table case;
  authoring the FEEL/logic and model versioning still live in temis.
  **That editor is now a page rather than a window over one**
  ([ADR-0320](docs/adr/0320-the-decision-editor-is-a-page.md)):
  a decision is edited at `#/modeler/dmn/new` or `#/modeler/dmn/e/{ref}`, in the
  chrome the BPMN and form editors wear — breadcrumb, `.etabs` tab strip, Save — so it
  can be bookmarked, linked and reloaded, and the browser's back button means what it
  means everywhere else. The overlay fitted ADR-0062's picker-shaped entry point; it
  stopped fitting when ADR-0319 made a decision a deployable, versioned artifact of
  its own. Authoring one *for* a business rule task now leaves the diagram (saving it
  as a draft first) and adopts what was authored on the way back, so the one-button
  flow survives the move.
  **And a decision now has a draft**
  ([ADR-0321](docs/adr/0321-decision-drafts.md)): **Save** keeps work
  in progress in a `dmn-drafts/` store of its own, and **Save to model** is what writes
  the handle every reference, every picker and the next Publish resolve. A decision has
  one layer more than a diagram — draft, model, deployment — and until now the editor
  had no name for the first of them, so an unfinished decision could refuse a
  colleague's publish of the same application. A publish ships the model, never the
  draft; a decision that has only a draft is listed as such and says it will not travel.
  Writing a model onto a handle another decision holds is refused and offered as a
  deliberate replacement ([ADR-0222](docs/adr/0222-artifact-id-renames.md)) rather than
  silently forking `eligibility-2`.
  **The third verb landed too**
  ([ADR-0322](docs/adr/0322-deploying-one-decision.md)):
  **Deploy** ships the decision on screen on its own, through
  `POST /api/v1/decision-deployments` — the same `deployDecisions` an application
  publish calls, so the record, the key, the per-decision version and the recovery
  are identical, and the deployment takes the `latest` pointer a process deployed
  afterwards binds to. Until then the only door to the engine was Publish on the
  application, which ships everything it holds. The bar also carries the version and
  key the decision is currently deployed under, as a diagram opened from a deployment
  carries its key. A decision that is not in the model can be deployed — the record
  carries its own source — and the editor says that no business rule task can name it
  until it is.
  **And the decision can now be tried before anything runs it**
  ([ADR-0326](docs/adr/0326-trying-a-decision-before-it-runs.md)):
  **Test** posts the model on screen to `POST /api/v1/decisions/evaluate`, which compiles
  it for that one call and throws it away — no key, no record, no registry entry — and
  answers with the outputs and the temis trace (ADR-0066). The rule matrix is the one
  Operations draws, extracted so both read from the same renderer. A decision stored
  nowhere yet can be tried like any other, and `atlas_try_decision` exposes the same act
  over MCP. **A DMN model with no diagram also renders now**
  ([ADR-0325](docs/adr/0325-dmn-diagram-is-completed-on-read.md)):
  almost every model reaching Atlas carries no `DMNDI`, and dmn-js drew a single box and
  silently dropped the input data and the arrows — then a save wrote back a diagram
  covering only what had been drawn, leaving the model worse than it was found. Atlas
  completes the diagram on the way to the editor, as [ADR-0124](docs/adr/0124-server-side-diagram-auto-layout.md)
  has always done for BPMN, and **Auto-layout** re-flows the whole graph on request; the
  DRG viewer reads the same generated bounds, so both surfaces draw one picture.
  **Export XML** joins them in the bar's `⋯` menu.
  **The last two arrived with them.** A decision is published as its own document
  ([ADR-0324](docs/adr/0324-decision-documentation.md)):
  ADR-0143's design for a second artifact kind — the requirements graph, then every
  decision's prose, inputs and rule table set as a real table — as an immutable
  numbered version with a revocable public link, in a `decision-docs/` store that is a
  deliberate sibling of `process-docs/`. Its version line is about sign-off rather than
  about what is running, which is why it exists alongside ADR-0319's and not instead of
  it. And a decision draft holds a live session
  ([ADR-0323](docs/adr/0323-co-editing-a-decision.md)):
  ADR-0140's registry, transport and semantics over a decision, with the lock scoped to
  the **decision** — in the requirements graph that is ADR-0140's per-element rule
  exactly, and opening a decision's table claims that decision, because a table row has
  no stable identity to lock. The session handlers now take a subject rather than
  assuming the BPMN draft store, so a third artifact with a draft is a binding rather
  than a copy. With that, #919's parity list is complete.
  **Two things it surfaced were fixed with it.** The deploy preflight refused a
  process whose business rule task named a decision that existed only as a
  deployment, telling the author to create what they had just deployed; it is now
  binding-aware
  ([ADR-0327](docs/adr/0327-a-deployed-decision-satisfies-a-latest-bound-task.md)),
  because a `latest`-bound task resolves to that deployment and never consults the
  bundle, while a `deployment`-bound one still needs it and now says so. And a
  process document names a business rule task without showing the decision behind
  it; it now carries the call the diagram holds and the decision's own rule table,
  drawn by the renderer the decision document already uses
  ([ADR-0328](docs/adr/0328-the-process-document-shows-the-decision-a-task-runs.md)).
  **And what deletion costs is now said out loud.** Deleting a DMN reference names
  the deployed definitions and drafts that could then not be deployed — the deploy
  preflight's own condition, read forwards
  ([ADR-0331](docs/adr/0331-deleting-a-dmn-reference-says-what-it-breaks.md));
  a model nothing points at is listed under Not assigned instead of vanishing from
  the product while staying on disk
  ([ADR-0330](docs/adr/0330-a-model-with-no-reference-stays-findable.md));
  and the rule that a decision deployment may not be deleted while a definition is
  pinned to it is written down before any route can break it
  ([ADR-0329](docs/adr/0329-a-decision-deployment-is-not-deletable.md)).
  **The stores stopped growing.** A deployed decision version and an unreferenced
  model file can both be removed, under that rule plus one it did not foresee — the
  current version of a decision cannot go while older ones remain, because the
  version counter is derived from what survives
  ([ADR-0336](docs/adr/0336-cleaning-up-the-decision-store.md)).
  Operations' decision page is where that happens, and it answers "what is pinned to
  this version" for the first time.
  **And the key space underneath both got a floor.** Deleting the highest-keyed
  definition and restarting used to hand its key back, and the next definition
  inherited the instance history filed under it — measured, on a process that had
  never run. The highest key ever issued is now durable, written before the keys it
  covers are used
  ([ADR-0339](docs/adr/0339-the-definition-key-space-never-goes-backwards.md)).
  **Decision binding landed** ([ADR-0063](docs/adr/0063-dmn-decision-binding.md)):
  a business rule task's `zeebe:calledDecision` now honors `bindingType` — `latest`
  and `deployment` — surfaced as a "Binding" dropdown on the task.
  **A decision is now a durable, versioned deployment artifact in its own right**
  ([ADR-0319](docs/adr/0319-durable-versioned-decision-deployments.md)),
  which is what that binding now resolves against. Publishing an application
  deploys its DMN models as *decision deployments*: durable records in a
  `decisions/` sidecar store, keyed from the same definition key space process
  definitions come from, versioned per decision id, holding the validated DMN
  source and its checksum — never a compiled temis structure, so the registry is
  rebuilt by compiling the stored source again at startup. An application can
  therefore consist of decisions with **no BPMN in it at all**, and it still
  publishes something the engine runs and recovers. And `latest` is now resolved
  **when the process is deployed**, not when a token reaches the task: a deployment
  pins each reference to an exact decision deployment and stores it, so publishing a
  newer decision no longer changes an already-deployed process, and neither the
  runtime nor a replay chooses a version (I5/I6). `deployment` binding is unchanged,
  and deployments written before this keep resolving `latest` at activation, exactly
  as they were deployed to. Served over `GET /api/v1/decision-deployments` (+
  `/{key}/xml` for the deployed source), reported in the application release
  manifest beside its processes. A fixed version is chosen with `atlas:version`, resolved
  at deploy, and a `versionTag` binding is refused rather than read as `latest` until a
  decision version can carry a tag
  ([ADR-0423](docs/adr/0423-a-business-rule-task-chooses-its-decision-version.md)).
  **A decision is now debuggable end to end**
  ([ADR-0066](docs/adr/0066-decision-evaluation-records.md)): the DMN worker
  requests temis's rules-fired **trace** during its off-path evaluation and rides
  the inputs, outputs, and trace back on the job completion (the ADR-0039
  output-carrying completion, widened again), which the processor freezes into a
  durable `VTDecisionEvaluation` history record — append-only, keyed under the
  instance in the ADR-0048 `(scope, ts, pos)` shape, so it rebuilds from the log on
  replay without re-running the decision. Served over
  `GET /api/v1/instances/{key}/decisions` and surfaced in Operations: the live
  viewer badges each decided business rule task and shows the inputs it saw, the
  outputs it produced, and a rules-fired view of the trace — live and long after
  the instance finished (remote ADR-0050 decisions record an empty trace).
  Recovery-tested. Retention/compaction for the new family remains future work.
  Outputs map through the task I/O mappings (`zeebe:ioMapping`, ADR-0068), and a
  decision's numbers cross the temis boundary as exact decimals (`dmn/numbers.go`).
  A business rule task can also call a **decision service**
  ([ADR-0398](docs/adr/0398-a-business-rule-task-can-call-a-decision-service.md)):
  one addressing vocabulary for decisions and services, an ambiguous name refused at
  deploy.
- 🚧 **Worker Types** ([ADR-0036](docs/adr/0036-clio-connector.md)): a service task
  bearing an `<atlas:clioConnector>` extension is a worker task that appends an
  event to a **server-registered** clio event store through the job path (like the
  DMN worker) — endpoint and credentials live in the server config, the model
  refers to a worker by name. The `clio:write-events` slice (registry, client,
  worker, recovery) landed; each write is idempotency-keyed by the job key so
  at-least-once delivery is safe against clio's append-only log. Wiring the worker
  into the server run loop, a `clio:query` operation, and a WAL→clio event mirror
  are follow-ups. **A service-task catalog now makes a Worker Type a
  data entry, not a bespoke panel** ([ADR-0067](docs/adr/0067-service-task-connector-catalog.md)):
  the modeler carries an array of kind entries `{id, name, description, icon,
  extension, fields[]}` and renders a searchable "Implement" picker over them —
  approximating the bpmn.io element-templates popup within the buildless panel
  (ADR-0012/0027) — while the compiler keeps discriminating by extension/job type
  and one worker serves each kind; the plain job-worker task, clio, and REST are
  its first three entries, and the next kind is additive at every layer. The same
  ADR gives the **REST worker a model-authored endpoint**: the model carries the
  method, the full URL, and a result variable the JSON response is written into on
  completion (the ADR-0066 output-mapping path), and **the REST worker is wired into
  the run loop** so a REST task is authored and executed end to end. This revises
  ADR-0036's "endpoint by registry name only" rule **for REST alone** (clio stays
  registry-only); credentials are still never authored in a model — an auth type
  plus a server-registered credential reference is a follow-up, alongside
  headers/query maps and FEEL-in-fields.
  For trying such a task out before the API it calls exists — or without pointing a
  draft at the real one — `atlas mock-openapi --spec petstore.yaml` serves a mock REST
  API from an OpenAPI 3 document ([ADR-0217](docs/adr/0217-openapi-mock-server.md),
  package `connector/rest/openapimock`): it compiles every operation at startup, answers
  with the document's own examples where it states them and deterministic values
  generated from its schemas where it does not, lets a caller ask for a stated error
  path with `Prefer: code=404`, and refuses a status or example the document does not
  describe rather than substituting one. Only the URL's host changes in the model.
  `GET /__mock/calls` is the journal of what a run actually did and `GET /__mock/report`
  is that journal in the Mockups envelope
  ([ADR-0216](docs/adr/0216-mockups-are-one-view.md)). Request
  validation against the schemas, stateful collections, and posting the report once the
  Mockups route exists are follow-ups.
  **BMC Remedy is another Worker Type in the catalog**
  ([ADR-0106](docs/adr/0106-bmc-remedy-connector.md)): a service task marked
  `<atlas:remedyConnector connector form>` creates an entry (e.g. an incident on
  `HPD:IncidentInterface_Create`) in a Remedy form through the BMC AR System REST API on
  the job path — the form and its field values are model-authored (literal-or-FEEL), the
  created entry's id is written into a result variable, and the AR System base URL plus
  the `{username,password}` credential bundle are server-registered and vault-resolved
  like mail/clio, never in the model. The `remedy` trio (registry/client/worker)
  is wired into the single-binary server run loop under the reserved Remedy job type and
  authored via a first-class **BMC Remedy** Worker Type in the modeler.
  Create-entry is the first operation; update/query, JWT caching, typed field values, and
  a Remedy-side dedup field are follow-ups.
  Since the 2026-08-26 amendment the work also **runs on a worker** (ADR-0164/0168): the
  engine resolves the task into plain values and `atlas worker --connector remedy` creates
  the entry, holding the AR System base URL and the service account in its own environment
  (`ATLAS_REMEDY_CONNECTORS` plus per name `_ENDPOINT`, `_USERNAME`, `_PASSWORD`) — handed
  to a supervised worker out of the worker store and the vault at spawn, exactly as mail
  is. A Helix instance reachable only from the worker's network is thereby serviceable.
  Atlas supervises that worker **by default** (ADR-0192), so a
  ticket create leaves the loop with nothing to configure; the in-process handler remains
  as the fallback `--in-process-connectors` returns to. For local development without a real
  Remedy instance, `atlas mock-remedy` serves an in-memory AR System REST mock
  (login → create-entry → logout, plus a `GET /mock/entries` inspection endpoint) the
  worker runs against unmodified (package `connector/remedy/mock`).
  **SharePoint is another Worker Type in the catalog**
  ([ADR-0141](docs/adr/0141-sharepoint-connector.md), amended 2026-10-22): a service task
  marked `<atlas:sharepointConnector connector operation site …>` performs one step in a
  site through Microsoft Graph — create, read, update, delete and find (OData filter,
  paged) the items of a list, and upload, download, check, list, create and delete files
  and folders in a document library — with every authored value literal-or-FEEL, column
  values keeping the type of their FEEL value, and what Graph answered written into a
  result variable. The site is named by its URL, `host:/sites/name` or Graph's id; the
  Graph base and the OAuth bundle (client secret, certificate or refresh token) are
  server-registered and vault-resolved, never in the model. Create-item keeps its job
  type and every other operation rides `io.atlas.sharepoint`, so a worker built before
  the operations never performs one as a create. Sharing links, an idempotency column
  against a duplicated create, and a `select` on file reads are follow-ups.
  A SharePoint Worker with the provider **Mockup**
  ([ADR-0484](docs/adr/0484-sharepoint-mock-mode.md)) needs no
  tenant: its operations run against a site in the server's memory — a supervised worker
  forwards them there — answering in Graph's shapes, refusing what SharePoint refuses, and
  filtering in a stated OData subset. Operations › Diagnostics › Mockups shows its lists,
  libraries and journal through `GET /api/v1/mocks`, the first piece of the one mockup view
  ([ADR-0216](docs/adr/0216-mockups-are-one-view.md)); moving the AD and SQL mockups into
  that view is a follow-up.
  **Jira is another Worker Type in the catalog**
  ([ADR-0201](docs/adr/0201-jira-connector.md)): a service task marked
  `<atlas:jiraConnector connector operation …>` performs one Atlassian Jira operation
  through the REST API on the job path. Eight operations cover the loop a process runs
  against an issue tracker — `create-issue`, `get-issue`, `update-issue`,
  `transition-issue`, `add-comment`, `assign-issue`, `search` (JQL) and `search-users`
  (the account lookup that produces what an assign takes,
  [ADR-0223](docs/adr/0223-jira-account-lookup.md)) — with every
  authored value literal-or-FEEL, and what Jira returned written into a result variable
  for the five operations that return anything. The site URL and the credential bundle
  (`{email, apiToken}` for Jira Cloud, `{token}` for a Data Center personal access token)
  are server-registered and vault-resolved like mail/clio/Remedy, never in the model; the
  same fact decides both the authentication scheme and how an account is addressed when
  assigning, so a model does not know which product it is talking to. The `jira` trio
  (registry/client/worker) is wired into the single-binary run loop under the
  reserved Jira job type and authored via a first-class **Jira** Worker Type
  in the modeler. A transition may be named by the button a person reads in Jira (its
  id is resolved first), and an extra issue field keeps the JSON shape its FEEL value had.
  A search follows the paging of whichever endpoint the product serves: Jira Cloud removed
  the offset-paged `/rest/api/{2,3}/search` over 2025, so a Cloud search uses
  `/rest/api/3/search/jql` and its opaque `nextPageToken` — the one call that leaves v2,
  affordable because a search reads and ADF only governs writing — while Data Center keeps
  the offset-paged endpoint the deprecation does not touch.
  Like Remedy, the work also **runs on a worker** (ADR-0164/0168): the engine resolves the
  task into plain values and `atlas worker --connector jira` performs it, holding the site
  URL and the Atlassian credential in its own environment (`ATLAS_JIRA_CONNECTORS` plus per
  name `_URL` and either `_EMAIL`/`_API_TOKEN` or `_TOKEN`) — handed to a supervised worker
  out of the worker store and the vault at spawn, in exactly the one shape the engine
  itself would have used. A worker can therefore operate as an Atlassian account the engine
  has never held. Atlas does not supervise it by default; `--offload-connectors jira` opts
  in, and the in-process handler remains as the fallback `--in-process-connectors` returns
  to. Attachments and inbound events are follow-ups — for the inbound half see
  [the Jira issue-watch draft](docs/adr/0214-jira-inbound-issue-watch.md).
  **Exchange is another Worker Type in the catalog**
  ([ADR-0462](docs/adr/0462-exchange-worker.md)): a service task marked
  `<atlas:exchangeConnector connector operation parameters …>` runs one Exchange
  administration cmdlet as a named operation — fifty-one of them across mailboxes,
  permissions (full access, send as, send on behalf, folders), distribution groups, room lists
  and mail contacts, and mailbox settings including a room's Places metadata for Outlook's Room
  Finder ([ADR-0532](docs/adr/0532-exchange-room-lists-and-places.md)),
  plus `run-get-cmdlet` for any read-only `Get-` cmdlet. One
  operation table (`connector/exchange/catalog`) is read by the compiler and the worker
  alike. Worker-only and supervised by default like Entra: Exchange Online over the REST
  endpoint the Exchange Online PowerShell module uses (app-only, certificate or secret),
  Exchange Server over Remote PowerShell from a pwsh on the worker host. Still open: the
  transport has not been exercised against a live tenant (the record's open question), and
  idempotent retries of grants and membership adds wait on confirmed error identities.
  **Teams Phone is another Worker Type in the catalog**
  ([ADR-0463](docs/adr/0463-teams-phone-worker.md)): a service task marked
  `<atlas:teamsPhoneConnector connector operation …>` resolves users, ensures the resource
  accounts, a call queue and the auto attendant in front of it, lists the free phone
  numbers, gives a person or a resource account one, and removes all of it again, a
  whole hotline in one task if need be — fixed PowerShell shipped with Atlas, run by
  `pwsh` and the MicrosoftTeams module on the worker host with the app's certificate from
  the vault.
  Every ensure looks before it creates, and
  `ensure-call-queue` brings an existing queue to the agents, authorized users and routing
  settings a model names, without ever emptying a list. Eight refusals carry
  `TEAMSPHONE_…` codes an error boundary can catch, and the handbook's reference card
  explains every operation. Still open: a run against a live tenant, business hours and
  menus, an existing queue's language and an existing auto attendant's settings, and a
  warm `pwsh` session per tenant.
  **Google Contacts is another Worker Type in the catalog**
  ([ADR-0476](docs/adr/0476-google-contacts-worker.md)): a service
  task marked `<atlas:googleContactsConnector connector operation …>` finds a contact by
  e-mail address, phone number or a custom field such as a customer number, reads, lists,
  searches, creates, updates and deletes contacts, puts a label on one or takes it off, and
  searches the Workspace directory — ten operations in one table
  (`connector/googlecontacts/catalog`) that the compiler and the worker both read. A contact
  is one flat object; null leaves a value as it is, `""` clears it, and an update writes
  under the etag it read. `find-contacts` reads the address book rather than Google's search
  cache, so a process deciding whether a customer is known is not told "no" about one
  created a minute ago. Worker-only and supervised by default; the credential is the Google
  Sheets bundle with the Workspace user it acts as. Still open: a run against a real
  account (the record's open question), and a form-lookup provider so a person picks a
  customer in a task form ([ADR-0473](docs/adr/0473-form-remote-data-sources.md)).
  **CardDAV address books are a Worker Type too**
  ([ADR-0490](docs/adr/0490-carddav-worker.md)): a service task marked
  `<atlas:carddavConnector connector operation …>` runs Google Contacts' operations and
  contact — less the directory search — against iCloud, Nextcloud, ownCloud, mailbox.org,
  Posteo, Infomaniak, Fastmail, Synology, Radicale and Baïkal, nine operations in one table
  (`connector/carddav/catalog`). The address book is found from the server's URL
  (RFC 6764 well-known, principal, home); groups are `CATEGORIES` or Apple's group cards,
  one form per Worker; an update rewrites only the properties a contact key maps to, so a
  photo and every other client's properties survive; and `create-contact` is safe to
  repeat, because the contact's name is derived from the job and written with
  `If-None-Match: *`. Worker-only and supervised by default. Walked against Radicale and
  Xandikos; still open: a run against iCloud, Nextcloud and the hosted mail providers (the
  record's open question), Exchange mailbox contacts through Microsoft Graph, and no
  capability claim yet — the two contact Worker Types are not declared interchangeable
  ([ADR-0480](docs/adr/0480-technical-capability-contract.md)).
  **SharePoint Server farms are a Worker Type too**
  (ADR-0540): a service task marked
  `<atlas:sharepointServerConnector>` creates and administers site collections on an
  on-premises farm through a worker on that farm; not yet walked on a real farm.
  **wikiwikibangbang wikis are a Worker Type too**
  ([ADR-0498](docs/adr/0498-wikiwikibangbang-worker.md)): a
  service task marked `<atlas:wikiwikibangbangConnector connector operation …>` opens,
  reads, changes and moves tasks, comments on them and queries items, and creates, reads (as
  Markdown) and extends pages — eight operations in one table
  (`connector/wikiwikibangbang/catalog`), spelled like Jira's where the meaning is the same.
  The account is a technical one with no system role; `matchField` makes a create find the
  item an earlier round made, a transition already made counts as made, and a redelivered
  append or comment does not write twice. Worker-only and supervised by default. Walked
  against wikiwikibangbang at commit 928fec0; still open: as whom a task writes (one
  account, not the person behind the process — ADR-0475's question), a precondition on the
  wiki's body commit to close the append window, waiting on a task by a message instead of
  polling, and no capability claim — the work-item contract ADR-0480 anticipates has two
  implementations now, not a contract.
  **Proposed: Paperless-ngx Worker** ([ADR draft](docs/adr/0479-paperless-ngx-worker.md)):
  reference-only document search, authenticated presentation, safe metadata operations
  and retry-safe `add-correspondent` (lookup/create with conflict recovery) before a
  separately designed streamed upload path. OCR text and document bytes must
  not enter process variables/WAL by default. Slice A is an executable search →
  human-review workflow; Slice C depends on an explicitly authorized external
  document source and retry/duplicate reconciliation. A preliminary external-only
  `paperless.v1` job handler and metadata-safe API client now exist (see
  [planning](docs/planning/paperless-worker-v1.md)); the first-class compiler,
  Modeler/Console, Repository package, supervised vault setup and end-to-end
  recovery verification are still outstanding.
  **On Windows, the Go Workers take the route PowerShell takes**
  ([ADR-0464](docs/adr/0464-windows-system-proxy.md)): outbound
  HTTP follows a proxy variable when one is set and otherwise the account's PAC, WPAD or
  Internet Options settings, by .NET's rules, so a group-policy proxy needs no
  configuration; and the Entra Worker signs with a certificate from the Windows
  certificate store by thumbprint, its key never read
  ([ADR-0172](docs/adr/0172-entra-id-connector.md), amended), as does the SharePoint
  Worker, which also takes a certificate as PEM
  ([ADR-0141](docs/adr/0141-sharepoint-connector.md), amended). Still open: both are
  exercised on the CI's Windows runner, not yet behind a real group-policy proxy.
  **The mail Worker reads its mailbox** ([ADR-0438](docs/adr/0438-mailbox-worker.md)):
  an inbound watch on a mail Worker publishes the new mail of one folder as an Atlas
  message — over IMAP for an SMTP Worker that names a `mailboxEndpoint`, through the Gmail
  history and the Microsoft Graph messages API for those providers — and a mail task's
  `operation` lists, reads, moves, marks, deletes (to the trash) or answers mail by the
  `messageId` a watch or a list answered. A process receives the envelope by default and
  the text only on request; attachment content only through the operations below. A watch admits `allowedSenders` and,
  optionally, only a DMARC pass, and never changes the mailbox. A task that reads a mail
  Worker's mailbox deploys only for a viewer of it and one that changes it for an editor,
  at every deploy door — the application import included, which also gained ADR-0205's
  message-name claim it had skipped. Still open: instance reads by relationship rather
  than by role (ADR-0275), so what a process receives is not yet hidden from the
  installation's other operators; IMAP `XOAUTH2`; push instead of polling (IMAP `IDLE`,
  Graph change notifications).
  **A mail's documents leave the mailbox, inspected**
  ([ADR-0478](docs/adr/0478-mail-documents-leave-the-mailbox.md)):
  `forward` sends a mail with its attachments to new recipients, `get-attachment` reads one
  attachment into a variable under the variable budget, and `export-attachment` carries one
  from the mailbox straight into a named S3 Worker, so a user task can open it through a
  presigned link — for IMAP, Gmail and Graph alike. Every document they hand on is judged
  from its content first (programs, scripts, macros, encrypted archives, PDFs that run code,
  disguised names are refused; `allowedTypes` narrows further), and a mail Worker that
  names a ClamAV `scanner` has every document scanned, failing closed when the scanner does
  not answer. A refusal is the BPMN error `MAIL_ATTACHMENT_REJECTED` where the process
  catches it. Still open: an ICAP client for antivirus gateways that do not speak clamd;
  the Graph and Gmail calls walked at a live tenant; re-checking a stored object's verdict
  before presenting it long after its export.
  **Mail texts are templates, previewed as they are written**
  ([ADR-0487](docs/adr/0487-mail-templates.md)): with `templating="true"`
  a mail task's subject and bodies use the template language form text views already
  speak — `{{ FEEL }}` placeholders, `{{#if}}` and `{{#loop}}` sections — compiled at deploy
  and rendered by the worker, the HTML body escaping what a placeholder inserts; F2 opens
  each field with a preview rendered by `POST /api/v1/feel/template`.
  **A received mail's HTML is shown in a task form**
  ([ADR-0489](docs/adr/0489-mail-html-view.md)): a get with
  `includeBody="html"` reads the HTML body as well, cleaned on the server of what runs and
  cut to fit the variable, and the form component *E-mail view* (`mailview`) shows it in a
  sandboxed frame with remote images blocked until the reader loads them; the view never
  submits the mail back. Still open: the HTML body on an inbound mail watch, inline `cid:`
  images, the Graph and Gmail HTML reads walked at a live mailbox.
  The same reader also runs the other way: `atlas openapi-template --spec x.yaml --out
  dir` writes one element-template package per operation, in the repository catalog's
  own shape ([ADR-0300](docs/adr/0300-openapi-element-templates.md)) —
  method fixed, URL filled in (a FEEL expression where the path has parameters), and
  everything the document cannot decide left empty. Applying one to a task waits on the
  applier ([ADR-0212](docs/adr/0212-element-template-applier.md)), so today the output is
  a file to commit or to keep rather than to install.

## Milestone 2 — Events and timers 🚧

Making processes wait, react, and time out.

- ✅ Timer events + due-date index scanning: **intermediate timer catch events**
  (`<timeDuration>` or `<timeDate>`, literal **or a FEEL expression** over the
  instance's variables — e.g. `=orderTimeout`, or FEEL date arithmetic like
  `=deadline + duration("P2D")` read as an exact first-class temporal, ADR-0057)
  execute: the token waits, a server-side scheduler fires due timers on the
  partition goroutine, and the event continues. Recovery-tested (a pending timer
  is restored from the log and fires afterward). A cycle on a plain catch is a
  compile error (a catch fires once). A FEEL timer that cannot resolve raises an
  incident instead of firing ([ADR-0064](docs/adr/0064-timer-feel-failure-incidents.md)).
- ✅ **Timer start events** (duration, date, cycle, cron): a `<startEvent>` with a
  `<timerEventDefinition>` starts a fresh instance on its schedule —
  `<timeDuration>` (once, after a delay), `<timeDate>` (once, at an absolute
  instant), or `<timeCycle>` as an ISO-8601 repeating interval (`R3/PT1H`) or a
  5-field **cron** expression (`0 * * * *`, wall-clock-aligned "every full hour").
  A schedule may also be a **constant FEEL** expression (ADR-0056; a start event
  has no instance, so it may not read variables). The schedule is armed as a
  durable timer at deploy, fired by the existing scheduler through the same
  create-instance path an API create uses, and a cycle re-arms its next
  occurrence. A new version supersedes the prior version's schedule. Recovery-
  tested (an armed timer survives a restart and fires; a fired date timer does not
  re-fire).
- ✅ **Message events + subscriptions + correlation** (single-partition):
  intermediate **message catch** events subscribe on a FEEL correlation key and
  wait; intermediate **message throw** events, **message end** events, and an HTTP
  `POST /api/v1/messages` publish, correlating against open subscriptions through
  one shared path and carrying an optional variable payload into the woken
  instance. Recovery-tested (an open subscription is restored from the log and
  correlates afterward). Message boundary events are built (below), and a message
  published with a time to live waits for its subscriber (below); cross-partition
  correlation is Milestone 5 (ADR-0020). A **message end event**
  publishes its message, then ends the instance — the send-and-stop counterpart of
  the throw event (ADR-0052).
- ✅ **Message start events** (single-partition): a `<startEvent>` with a
  `messageEventDefinition` is instantiated by a correlating message (throw or API
  publish), seeded with the message payload, so a two-pool request/response runs
  end to end. Matching is by message name; a throw event carries its instance's
  variables as the payload, and the reserved FEEL identifier `processInstanceKey`
  exposes an instance's own key so a reply can correlate back to the requester.
  Recovery-tested. A message start may carry a correlation key and be a **singleton
  start**: while an instance started with a key is live, another message with that key
  starts no duplicate ([ADR-0094](docs/adr/0094-singleton-message-start.md)). With
  several start events, only the one that fired is seeded, and an untriggered create
  seeds the none start ([ADR-0226](docs/adr/0226-start-events-are-triggers.md)).
  A buffered message feeds subscriptions, not start events (ADR-0370).
- ✅ **Signal events (broadcast)**: a `signalEventDefinition` is a **named broadcast**
  — no correlation key, delivered 1:n to **every** waiting catch of the same name across
  all instances (ADR-0088). A signal throw or signal end event broadcasts the throwing
  instance's variables as payload to every intermediate catch, signal boundary
  (interrupting and non-interrupting), and signal event subprocess (interrupting and
  re-arming) of that name, and instantiates every deployed process with a matching signal
  start event. Built on the message delivery machinery over a parallel, name-keyed
  subscription family, so cross-instance reach and recovery are inherited; all phases
  recovery-tested. Authored in the Modeler's Implement panel (a signal picker on every
  signal event, plus a central signals manager on the diagram root).
- ✅ **Error events and error propagation**: an `errorEventDefinition` is a **named, coded
  failure** propagated **structurally** to the **nearest enclosing** matching handler — not
  broadcast (ADR-0089). An error end event (or a worker ending its job with a code over
  `POST /jobs/{key}/error`, the Go worker's `BPMNError`, a script task whose error carries a code
  the process catches — PowerShell's ErrorId, a Python or JavaScript error's `code`
  ([ADR-0461](docs/adr/0461-script-bpmn-errors.md)) — or an operator by hand with a reason
  through the same route or `atlas_throw_job_error`) throws; it walks up the live scope chain to the first error boundary or
  error event subprocess whose code matches (a code-less catch is a catch-all), always
  interrupting: the caught scope is torn down and the handler's recovery flow runs. Uncaught,
  it propagates to a call-activity caller (ADR-0076) or, at the top, raises an incident
  (ADR-0061) whose resolve retries the throw: an uncaught worker error keeps its job for
  that retry, and an error end throws again. Built on the scope chain, `interruptHost`/`terminateScope`, and the
  boundary/event-subprocess lifecycle — no subscription, value type, or recovery path;
  propagation is a pure function of committed scope state. Recovery-tested; authored in the
  Modeler's Implement panel (an error-code picker on error end/boundary/event-subprocess
  events, plus a central errors manager).
- ✅ **Escalation events** ([ADR-0125](docs/adr/0125-escalation-events.md)): an
  `escalationEventDefinition` is a **named, coded signal** raised up the scope chain to the
  **nearest enclosing** matching handler — the non-interrupting, benign sibling of error events.
  An **escalation intermediate throw** (which raises it and then **continues on its outgoing
  flow**) or an **escalation end event** raises it; the nearest **escalation boundary** or
  **escalation event subprocess** whose code matches (a code-less catch is a catch-all) catches
  it. Two things set it apart from an error: the catch may be **non-interrupting** — the handler
  runs alongside the still-running activity (reusing the ADR-0040/0082 non-interrupting fire
  path) — and an **uncaught escalation is benign** (no incident; the throw's own flow semantics
  apply and the instance runs on). An escalation unhandled in a call-activity child propagates to
  the caller without aborting the child (ADR-0076). Reuses `propagateError`'s scope walk and the
  scope-teardown primitives — no subscription, value type, or recovery path; propagation is a
  pure function of committed scope state. Recovery-tested; authored in the Modeler's Implement
  panel (an escalation-code picker on escalation throw/end/boundary/event-subprocess events —
  keeping the interrupting toggle, unlike errors — plus a central escalations manager). Completes
  the throw/catch event family (message, error, signal, escalation).
- ✅ **Link events** ([ADR-0132](docs/adr/0132-link-events.md)): BPMN's **off-page connector** — a
  **link intermediate throw** ("go to X") and a **link intermediate catch** ("arrive at X"), paired
  by **name within one flow scope**, that stand in for a sequence flow so a long or crossing diagram
  stays readable. Reaching the throw is a **goto** to the matching catch, which flows straight on.
  Atlas resolves the pair **entirely at compile time**: the throw→catch link compiles to a
  **synthetic sequence flow** (`b.Connect`) and both events reuse the existing `passThroughBehavior`,
  so a token flows throw ⇢ catch ⇢ the catch's outgoing flow exactly as through a none event — **no
  new runtime behavior, value type, event, or recovery path**, just two identity types for the
  Operations overlay. One catch per name (the destination) and one-or-more throws; a deploy rejects
  an unmatched throw or a duplicate catch name. Recovery-tested; authored in the Modeler (a link-name
  field on the throw/catch). The last common intermediate throw/catch event type.
- ✅ **Conditional events** ([ADR-0137](docs/adr/0137-conditional-events.md)): the one BPMN event
  family triggered by **process data** rather than a message, timer, signal, or throw — a
  **conditional intermediate catch** (wait until a boolean condition holds), a **conditional boundary
  event** (fire while the host activity runs), and a **conditional event subprocess** (fire while the
  scope runs), each carrying a boolean **FEEL condition over the instance's variables**. The condition
  compiles to FEEL at deploy (the same machinery as a gateway condition) and is **re-evaluated when a
  variable it reads changes**: every committed write funnels through the one `AppendVariableEvent`
  chokepoint, which marks the instance dirty and schedules a transient command-path `ConditionRecheck`
  follow-up that fires the armed conditionals now true — reusing the **inert-armed catch** +
  `AppendElementCommand(IntentCompleting)` pattern that error (ADR-0089) and escalation (ADR-0125)
  boundaries established. It also self-evaluates at arm (firing at once if already true), opens **no
  subscription**, and reacts correctly to an **external `SetVariables`** with no activity completing.
  The re-check runs **live only** and its fire is an ordinary persisted event, so recovery replays it
  identically (I6); a process with no conditional pays nothing on a variable write. Interrupting forms
  and the intermediate catch fire once; non-interrupting forms stay armed and fire once each time their
  condition becomes true after it was false in between, with a latch on the armed element instance
  ([ADR-0583](docs/adr/0583-repeatable-conditional-events.md), 2026-12-07). Recovery-tested; authored in the Modeler (a
  FEEL condition field on the catch/boundary/event-subprocess start). The last unimplemented BPMN
  intermediate-event trigger, and the first that reacts to variable state.
- ✅ **Ad-hoc subprocesses** ([ADR-0138](docs/adr/0138-adhoc-subprocesses.md)): the last major
  **structural** BPMN element — a container whose contained activities are **not driven by sequence
  flow**. Entering it activates every **entry activity** (a contained node with no incoming flow)
  **at once**, each an independent token in the ad-hoc's scope; contained activities may still be
  wired to each other, and a token then flows on inside the scope like anywhere else. It finishes
  either when its scope **drains** — the ordinary embedded-subprocess rule — or, if it carries an
  optional boolean **FEEL completion condition**, the first time that condition holds at the
  checkpoint run **after each contained activity completes**: the still-running activities are then
  cancelled (`cancelRemainingInstances`, the BPMN default) or, with `"false"`, left to finish. It is
  built on the **existing scope machinery** (ADR-0074) and the multi-instance **completion-condition
  eval + `terminateScope` cancel** (ADR-0077), so it adds **no value type, event, or recovery path** —
  boundary events on it, interrupts, and recovery come for free (all recovery-tested). This is what
  BPMN offers for **flexible / case-management** work: "do any of these, in whatever order, until
  we're done." Authored in the Modeler (completion condition + cancel-remaining). **Sequential
  ordering** (`ordering="Sequential"`) starts the entry activities one at a time, in the order
  the file states them, the next when the one before it and what its flows led to has ended; the
  position is a variable of the container's scope (`adHocPosition`), so it needs no new state.
  The Modeler numbers the turns and lets a position be changed, and the instance view shows
  which are done, running, pending or skipped. What would run two activities at once inside
  such a container is refused at deploy (`adhoc.sequential-concurrency`). The order is the
  engine's choice where BPMN leaves it to a performer
  (ADR-0578).
- ✅ **Agent-driven ad-hoc subprocesses** ([ADR-0253](docs/adr/0253-agent-tool-calls-drive-adhoc-activation.md),
  [ADR-0254](docs/adr/0254-agent-rounds-on-a-worker.md)): the same container with a second entry
  semantics. With an `<atlas:agentConnector>` on it, entry activates **nothing** — each round, a model
  is offered the container's entry activities as its **tools** and either calls some of them or answers
  and finishes. A tool's name is its element id, its description the modeller's own
  `<bpmn:documentation>`, its parameters `<atlas:agentParam>`: **what an agent may reach is the
  diagram**, versioned and reviewable like any other model change, which is the whole argument for
  putting an agent here rather than behind a service task. A round is one **job**, a tool call one
  **activity**, and the round boundary the scope **drain** — so the loop is durable, replayable and
  interruptible at every step, with **no new command and no new recovery path**; a replay
  re-activates what the agent chose without asking the model again. It runs **only on a worker**
  (ADR-0164 — a round is one model call, minutes long and able to hang), reached over the worker
  protocol that already existed: one more `Resolve` outbound, one more report inbound. Two provider
  wire formats ship (Anthropic Messages, OpenAI Chat Completions, so also OpenRouter and anything
  OpenAI-compatible) with **no provider SDK in the binary** (ADR-0117) — a third is a file, not a
  dependency. Authored in the Modeler (the mode switch, the Worker and result collection, and a
  parameter editor per tool), and an undocumented tool is warned about at deploy and where it is
  written.
- ✅ Boundary events: timer and message, interrupting and non-interrupting,
  attached to waiting activities. An interrupting boundary cancels the host (and
  its job) and routes out its flow; a non-interrupting one spawns a parallel
  token. Timer boundaries take a `<timeDuration>`, a `<timeDate>`, or — on a
  non-interrupting boundary — a `<timeCycle>` (interval or cron) that **recurs**,
  a repeating reminder that fires while the host runs (ADR-0054); each field may be
  a literal or a **FEEL expression** over the instance's variables, including a
  FEEL cycle re-evaluated each occurrence (ADR-0055/0056). Recovery-tested
  (ADR-0040, ADR-0054). **Signal boundaries** are delivered (ADR-0088) and **error
  boundaries** via error propagation to the nearest handler (ADR-0089). **Boundaries
  on subprocesses** work for every kind — timer, message, and signal: a boundary
  attached to an embedded subprocess arms when the subprocess activates, and an
  interrupting one tears the whole subprocess scope down (every inner token
  terminated, its jobs canceled) before routing out its flow, because a subprocess
  is a first-class activity (ADR-0074) and boundaries are generic over activities.
  Recovery-tested.
- ✅ **Receive tasks** ([ADR-0102](docs/adr/0102-receive-tasks.md)): a `<receiveTask
  messageRef="…">` is the message intermediate catch event's wait-for-a-message semantics in
  **task** form — so, unlike the catch event, it is an *activity* that accepts **boundary
  events** (the "wait for a reply, else time out" pattern), I/O and data mappings, and
  multi-instance. It opens a message subscription on activation and continues when a
  correlating publish/throw arrives, reusing the ADR-0020 subscription/correlate path
  wholesale — no new subscription, value type, or recovery path. Recovery-tested; authored in
  the Modeler's Implement panel via the shared message picker.
- ✅ **Send tasks** ([ADR-0112](docs/adr/0112-send-tasks.md)): a `<sendTask>` is the **single
  outbound element**, its kind chosen in the Implement panel. A **job/worker** kind
  (`zeebe:taskDefinition` or an `atlas:*Connector`) is a job-creating *activity* identical in
  execution to a service task — it reuses `serviceTaskBehavior`, so worker tasks (e-mail, REST, …),
  boundary timeouts, I/O/data/multi-instance, retry backoff, and incidents all apply. A **message**
  kind (`messageRef`, or an `operationRef` naming a `<bpmn:operation>` whose `inMessageRef` is
  resolved to that message) is a correlating throw in task form: it compiles to the message throw
  path (`TypeMessageThrowEvent`) and flows straight on, with no new runtime. `operationRef` is a
  deploy-time compatibility path for imported WSDL-style models (its `outMessageRef` response is
  not supported). Recovery-tested; the Modeler offers the Worker Type catalog plus a
  Message entry on the send task.
- ✅ **Event-based gateways** (deferred choice): an `<eventBasedGateway>` arms **every**
  target catch event at once — each outgoing flow leads to a message/timer/signal
  intermediate catch — and takes the branch whose event fires **first**, cancelling the rest
  (the classic request-with-timeout: a message catch raced against a timer catch). It reuses
  the catch-event, subscription, timer, and correlate/fire machinery wholesale; the gateway
  labels its armed catches with a **race group** (a new `EventGatewayKey` on the element
  instance), and the winner runs an `interruptHost`-shaped sibling loop to terminate the
  losers (their subscriptions/timers self-retire). The compiler validates every target is a
  catch event; recovery rebuilds the armed race and its group from the log, so the first fire
  after a restart still wins — no new recovery path. Authored in the Modeler (bpmn-js draws
  it natively) ([ADR-0110](docs/adr/0110-event-based-gateways.md)). A gateway without an
  incoming flow marked `instantiate="true"` starts the process: the catch events behind it are
  compiled as the start events of their kind, so the event that occurs creates the instance at
  that event (ADR-0576). Such a gateway marked
  `eventGatewayType="Parallel"` waits for every message behind it: the first message of a
  conversation creates the instance, in the batch that processes it, and the others are
  delivered into that instance, found by the correlation key each reads from its payload
  (ADR-0577). A gateway marked
  `eventGatewayType="Parallel"` that does not start the process, or marked `instantiate="true"`
  in any other form, is refused at deploy (stage-5 rule `event-gateway.kind`, #804) instead of
  running as the exclusive choice, and the Modeler flags it while it is drawn; a definition
  already deployed with one still loads.
- ✅ **Terminate end events** ([ADR-0116](docs/adr/0116-terminate-end-events.md)): an
  `<endEvent><terminateEventDefinition/>` — the "abort" end — ends its **enclosing flow scope** at
  once, terminating every other live token in the scope (cancelling their jobs). At the process
  root the instance ends; inside an embedded subprocess only that subprocess ends and the parent
  continues on its outgoing flow (scoped BPMN semantics). It reuses `terminateScopeExcept` +
  `completeScope` — `cancelEndEventBehavior` minus compensation and the cancel boundary — so no new
  recovery path; recovery-tested. The last unimplemented standard end-event type (none/message/
  signal/error/cancel already run). bpmn-js draws it natively.
- ✅ **Lanes** (organizational metadata — Layer A) ([ADR-0121](docs/adr/0121-bpmn-lanes.md)): a
  `<laneSet>`/`<lane>` with `<flowNodeRef>` children (and nested `<childLaneSet>`) partitions a
  process's flow nodes into named lanes. Faithful to BPMN 2.x and Camunda 8, a lane is **metadata
  with no execution semantics** — the compiler records each node's leaf lane (and its outermost→leaf
  path) and the task API exposes it (`lane`, `lanePath`), which the Tasks app surfaces as a lane
  chip and detail row; the engine, `applyToState`, and token flow are untouched. A deploy rejects a
  `flowNodeRef` naming no flow node or a node claimed by two lanes. **Layer B** (a lane referencing
  an Atlas group as a compile-time `candidateGroups` default) and **Layer C** (instance-level access
  control) are designed in the ADR and deferred to their own PRs.
- ✅ **Incident model**: a job whose retries a worker exhausts raises a durable
  **incident** on its element instead of hanging or retrying forever; the token
  parks off the activatable index until an operator resolves the incident, which
  re-activates the job with fresh retries (raise / resolve / resume). Keyed by
  element instance, so cancelling an instance clears its incidents. Recovery-
  tested; exposed over HTTP (`POST /jobs/{key}/fail`, `GET /incidents`,
  `POST /incidents/{key}/resolve`) (ADR-0061). Its completion mirror
  `POST /jobs/{key}/complete` lets an operator finish a parked service-task job by
  hand (outputs as `{"variables": …}`) — a synchronous affordance, not the leased
  gRPC worker protocol (still Milestone 4, ADR-0007). **Timer FEEL failures now raise
  incidents too** ([ADR-0064](docs/adr/0064-timer-feel-failure-incidents.md)): a
  catch or boundary timer whose FEEL schedule can't be evaluated parks its token
  and raises a job-less incident (the failing field in its message) instead of
  firing immediately; resolving re-arms the timer against the instance's current
  variables (re-raising if it still fails). Recovery-tested. **Retry backoff and the
  remaining FEEL-failure gaps now closed** ([ADR-0111](docs/adr/0111-incident-model-completion.md)):
  a worker can fail a job with a **backoff** — the job is held off the activatable
  index until a retry timer re-activates it (durable across a crash), instead of
  hammering immediately; a **recurring** boundary or event-subprocess timer whose
  FEEL cadence stops resolving mid-cycle raises the same job-less incident and parks
  rather than silently ceasing to recur; and a **timer start** event's constant FEEL
  schedule that can't resolve is now a deploy-time validation error
  (`timer.start-schedule`) instead of a start timer that silently never arms. **The
  operator surface is now wherever the operator already is**: the live diagram marks a
  parked element red, badges it with the failure's own message and resolves it beside
  the diagram ([ADR-0150](docs/adr/0150-preview-mail-provider-and-visible-incidents.md)),
  and the **replay**, the **Instances list** and the variable search say it too
  ([ADR-0151](docs/adr/0151-incidents-beyond-the-live-diagram.md)) — the replay keeping
  the stuck element outlined at every position of the playhead and flagging its history
  row, the overview linking to the *version* that holds the incidents, and the
  **Operations nav** carrying a live count of the parked tokens so "something is stuck"
  reaches an operator who has not opened anything. `GET /incidents`
  carries the diagram context that needs (`processDefKey`, `processId`, the BPMN
  `elementId`, `type`) and is scopable with `?instance=` / `?process=`; nothing new is
  written into the durable record.
- ✅ **Operator variable override**: an operator can set or overwrite a variable on a
  running instance from outside the model — the correction path for a stuck or
  mis-seeded instance — via `POST /api/v1/instances/{key}/variables`
  ([ADR-0095](docs/adr/0095-external-variable-modification.md)), admin-gated under auth
  and targeting the instance root or a named subprocess-local scope. The write is an
  ordinary variable event (recovery-tested; gateways a token has already passed are
  **not** re-evaluated). Every override is attributed in an append-only **audit trail**
  — who set which variable, on which scope, to what value —
  ([ADR-0098](docs/adr/0098-external-variable-modification-audit.md)), read via
  `GET /api/v1/instances/{key}/variable-audit` and surfaced inline in the instance
  timeline so a corrected value carries its actor.
- ✅ **An agent's run on the record, and bounded** ([ADR-0566](docs/adr/0566-agent-run-record.md),
  completing [ADR-0117](docs/adr/0117-ai-agent-task.md)): every call to a language model — an ai
  task's one call, a round of an agent-driven container — leaves an `AgentRun` fact beside its
  job's completion: element, round, the model that answered, the tokens it read and wrote, the
  element's running sums. The worker accounts for the call, the **engine** numbers the round and
  keeps the sums, so a worker cannot hide a round. `<atlas:agentConnector>` reads
  `maxIterations`, `tokenBudget` and `timeout`; a container that states no bound gets 25 rounds.
  At a bound the container **parks on an incident** and resolving it grants the same allowance
  again — the standard loop's runaway rule (ADR-0133) applied to a loop whose every turn is paid
  for. A process that declares personal data keeps a call's texts under the data subject's key
  (ADR-0314). Read over `GET /api/v1/instances/{key}/agent-runs` and MCP
  `atlas_instance_agent_runs`, and in Operations on the **Agent** tab of the instance replay:
  per agent what its calls add up to, each call with its model, tokens and texts, and each
  tool's result under the call that asked for it. The bounds are fields in the Modeler.
- ✅ **An agent is shown its own run again, and its answer has a shape**
  ([ADR-0567](docs/adr/0567-agent-transcript-and-answer.md)): from
  its second round on, a round is put to the model as the run happened — the first prompt, each
  of the model's own turns unchanged, and the result of every call answering that call — instead
  of a fresh prompt retelling the results. The turn is kept on the run's record, opaque to the
  engine, with a fact for what each tool returned; a turn in another provider's format, or one
  that can no longer be read, falls back to the results in words. Rounds are sent cacheable, the
  round number is the record's, and the context is put in name order and told again only where
  it changed. `<atlas:agentOutput>` declares the fields an answer must carry (string, number,
  boolean, a set of values): both formats are asked for the object, the **worker checks it**,
  and it lands as one JSON variable a gateway can route on; the Modeler edits the fields on
  both hosts. A conversation that outgrows `maxContextTokens` (150,000 unless stated) is
  **begun again**: the next round restates the run in words and later rounds are replayed from
  there — appended to or started over, never edited.
- ✅ **A tool of any MCP server as a task** ([ADR-0568](docs/adr/0568-mcp-worker.md)):
  the Worker Type `mcp` makes a Model Context Protocol server a Worker and one of its tools a
  service task (`<atlas:mcpConnector connector tool input resultVariable timeout>`). At the root
  of an agent-driven container the task is one of the agent's tools — so an agent reaches an
  MCP server through the diagram, one modelled activity per tool, and reads the modeller's
  description of it rather than the server's. **A Worker lists the tools a process may call**,
  each with ADR-0538's idempotency and effect, stated by whoever configures it; the server
  checks the list where a job is resolved, and a tool that is not on it is not called. The
  client is written by hand, speaks the 2026-07-28 revision first and falls back to the older
  handshake. 🔲 Not built: reading a server's tool list at design time, the client-credentials
  grant, documents as results, a server started as a local process.
- ✅ **An agent Worker authenticates with an OAuth2 client**
  ([ADR-0579](docs/adr/0579-agent-worker-oauth-client-credentials.md)):
  `ATLAS_AGENT_<NAME>_TOKEN_URL`, `_CLIENT_ID`, `_CLIENT_SECRET` (or a JSON vault secret in the
  Console) in place of an API key, exchanged by the client-credentials grant and renewed before
  expiry — what KOBY's AI Gateway behind Keycloak requires. 🔲 Not built: a forced refresh on a 401
  before the stated expiry.
- ✅ **`atlas mcp-chat`** ([ADR-0580](docs/adr/0580-mcp-chat-host.md)): a minimal
  MCP host in the binary — a model behind an OpenAI-compatible gateway, configured as an agent
  Worker, is offered Atlas's MCP tools; read tools by default, writes confirmed on the terminal.
  🔲 Not built: `readOnlyHint` annotations on Atlas's own tools.

- ✅ **Message buffer** ([ADR-0370](docs/adr/0370-durable-message-buffer.md)): a message
  published with `timeToLiveMs` that correlates nothing is kept, durably, and delivered
  to the first subscription that opens on its name and key — a catch, a receive task, a
  boundary or an event subprocess. A `messageId` makes a retry a no-op while the message
  lives; the timer sweep drops it when its time is up; `--message-ttl-max` bounds the
  lifetime, and a message that may be kept carries no personal data. An operator reads
  what waits through `GET /api/v1/messages/buffered`, the MCP tool and the Console, and
  `atlas_buffered_messages` counts it on `/metrics`. Built as the local slice; delivery
  from a peer (ADR-0372) and a time to live on a throw event are not.
- ✅ **Overviews of the messages and signals deployed models exchange**
  ([ADR-0446](docs/adr/0446-the-messages-deployed-models-send-and-receive.md),
  [ADR-0447](docs/adr/0447-the-signals-deployed-models-throw-and-receive.md)): the Console's
  *Events* page has a second section, *Signals and messages of this installation*, derived on
  request from the deployed definitions (`GET /api/v1/signals`, `GET /api/v1/message-names`,
  `modeler`): for each name who throws or sends it and who receives it, every version listed,
  and the findings of the newest versions — a throw nobody receives, a receiver nothing throws,
  a name that crosses projects, a model that speaks for atlas. Message-sources names a model's
  own sends and message event subprocesses, the Modeler's pickers offer what deployed models
  throw and send and tell a sending element who receives it, and MCP has `atlas_signals` and
  `atlas_message_names`.
- ✅ **The event log** ([ADR-0472](docs/adr/0472-event-log.md)): every signal
  thrown and message sent, with its sender and how far it reached, every reception, start,
  keeping and expiry, folded from the log into a table kept for `--event-log-ttl` (30 days).
  *Operations → Diagnostics → Event log*, `GET /api/v1/event-log` and `atlas_event_log`; a row
  is read as its instance is (ADR-0275). Counters per name are not built.
- 🚧 **Collaborations over processes that already exist**
  ([ADR-0559](docs/adr/0559-local-collaboration-views.md), programme
  [LCV](docs/programs/lcv/program.json)): who a process talks to, derived from the definitions
  and the event log rather than drawn in one file. ✅ LCV1, the interaction graph around one
  process — possible and observed exchanges, sends that reached nobody, its message ports —
  `GET /api/v1/process-interactions` and `atlas_process_interactions`. ✅ LCV2, the Operations
  page *Interactions* with every process collapsed and a replay of only the messages, singly or
  bundled, live — `GET /api/v1/process-interactions/replay` and
  `atlas_process_interaction_replay`. 🚧 LCV3, the kind of a pool — modelled here, a reference to a deployed process or an external
  party, read from its content — with `POST /api/v1/collaboration-check` and
  `atlas_collaboration_check`, a message picker on a message flow, the findings shown in the
  Modeler as hints, and a reference pool that shows its deployed process as a picture with the
  elements that send or wait for a message;
  🔲 LCV4, composing one step by step in the Modeler.

**Still open in this milestone:**
- ✅ **Repeatable non-interrupting conditional events** ([ADR-0583](docs/adr/0583-repeatable-conditional-events.md)):
  a non-interrupting conditional boundary or event subprocess fires once per false→true of its
  condition while its host or scope runs; a latch on the armed element instance carries what the
  condition was across a restart.
- 🔲 **Lanes, layers B and C** ([ADR-0121](docs/adr/0121-bpmn-lanes.md)): a lane naming
  an Atlas group as a compile-time `candidateGroups` default, and instance-level access
  control.

## Milestone 3 — Structure ✅

Composition and reuse.

- ✅ **Collaborations & pools** (participants): a `<collaboration>` deploys one
  runnable definition per pool (each executable `<process>`), keyed and versioned
  independently and reloadable after a restart; a black-box pool (no process) is
  allowed. The pools' runtime link is message correlation (Milestone 2) — a
  message flow is the diagram's depiction of a message catch/throw pair. The
  viewer auto-lays-out DI-less collaborations as stacked pools; the editor
  authors pools, message flows, and pool names (ADR-0023). Atomic multi-pool
  deploy and message-flow validation still to come.
- ✅ **Embedded subprocesses** (scope lifecycle via child counters): a `<subProcess>` runs its inner start→…→end in a child scope keyed by its element instance, completes when that scope drains, supports interrupting/non-interrupting boundary events (with scope-recursive termination), nests, and passes variables in/out via I/O mappings — including the Modeler's I/O-mapping editor for a subprocess ([ADR-0074](docs/adr/0074-embedded-subprocesses.md)).
- ✅ **Event subprocesses** (interrupting and non-interrupting): a `<subProcess
  triggeredByEvent="true">` arms its start event's trigger while its enclosing scope
  runs; firing interrupts the scope (or runs alongside and re-arms, non-interrupting)
  and runs the handler. Message and timer triggers ([ADR-0082](docs/adr/0082-event-subprocesses.md)),
  plus **signal** ([ADR-0088](docs/adr/0088-signal-events.md)) and **error**
  ([ADR-0089](docs/adr/0089-error-events.md)) triggers; nests in embedded subprocesses
  and at the process root; recovery-tested; authored in the Modeler. Concurrent runs of a
  non-interrupting event subprocess each correlate on their own local key and read the
  message that started them, and a message right behind a fired trigger is no longer lost
  ([ADR-0508](docs/adr/0508-scope-aware-messaging-and-compensation.md)).
- ✅ **Call activities** (single-partition): a `<callActivity>` starts a separate process
  as a child instance in the caller's partition, passes variables in/out (isolated or
  propagate-all), resumes the caller on completion, and tears the child down when the
  caller is cancelled or interrupted (recursively, through a call chain) — including an
  error unhandled in a child propagating to the caller's error boundary ([ADR-0089](docs/adr/0089-error-events.md)).
  Recovery-tested; authored in the Modeler's Implement panel (called process id, binding,
  propagation toggles, I/O mappings, and multi-instance) ([ADR-0076](docs/adr/0076-call-activities.md)).
- ✅ **Multi-instance activities** (sequential and parallel): a `<multiInstanceLoopCharacteristics>` runs an activity — task, subprocess, or call activity — once per element of a FEEL input collection (or a fixed cardinality) as inner iterations scoped under a body, binding each iteration's `inputElement` and the standard `loopCounter`; parallel seeds all at once, sequential one at a time. It assembles an ordered `outputCollection` from each iteration's `outputElement`, honours a `completionCondition` (early exit, cancelling the rest), is interruptible (the body is a scope, so an interrupting boundary terminates every iteration and, for call-activity iterations, each child), and is authored in the Modeler's Implement panel. Reuses the ADR-0074 scope lifecycle wholesale — no new value type, counter, or recovery path; recovery-tested ([ADR-0077](docs/adr/0077-multi-instance-activities.md)).
- ✅ **Standard loop activities** (the ↻ marker): a `<standardLoopCharacteristics>` repeats an activity while its FEEL `<loopCondition>` holds — one run at a time, each bound the 1-based `loopCounter` — with `testBefore` choosing the while form (checked before the first run, so the activity may be skipped) or BPMN's default repeat-until (always at least one run), and an optional `loopMaximum` as a hard cap; a loop with neither, an invalid maximum, or both loop markers on one activity is refused at deploy. It runs on the ADR-0077 body/iteration machinery as a sequential loop whose iteration set is a condition rather than a collection, so it adds no value type, counter, or recovery path; a run's result stays visible to the next run and to the loop condition and is promoted to the enclosing scope when the loop ends. Recovery-tested, covered by the conformance suite (WCP-21 Structured Loop), and authored in the Modeler's Implement panel, where the Mode property and the marker drawn on the shape are the same fact. Both loop markers run on **every activity kind** Atlas executes — including business rule, manual and undefined tasks, which used to drop them silently ([ADR-0133](docs/adr/0133-standard-loop-activities.md)).
- ✅ **Compensation and compensation handlers**: a compensable activity carries a
  compensation boundary event (`<compensateEventDefinition/>`) linked by a BPMN
  `<association>` to an off-flow `isForCompensation` handler; the boundary is inert
  (never armed), just marking the activity compensable. On successful completion the
  activity is recorded in a durable per-scope index (`cfCompensable`), keyed by the
  completion event's log position so a reverse scan is reverse completion order. A
  compensation **throw** (intermediate) or **end** event triggers compensation — of one
  named activity (`activityRef`) or, broadcast, every completed compensable activity in
  its scope — running each handler newest-first (reverse completion order) and consuming
  the record so it compensates at most once. Compensation is scope-confined, the index is
  cleaned when a scope or instance tears down (no leak), and it survives recovery (the
  index rebuilds from the log — no new recovery path; the throw is a command-path scope
  walk, the twin of error propagation). bpmn-js already authors it, so no Modeler change
  was needed. Recovery-tested ([ADR-0103](docs/adr/0103-compensation.md)). A throw honours
  BPMN's `waitForCompletion` (default true), and one directly in an event subprocess
  compensates the scope it handles
  ([ADR-0508](docs/adr/0508-scope-aware-messaging-and-compensation.md)).
- ✅ **BPMN transactions** (with cancel/compensation): a `<transaction>` is an
  embedded subprocess with one added outcome — it can be **cancelled**. A **cancel
  end event** (`<endEvent><cancelEventDefinition/>`) inside it rolls the transaction
  back: it terminates the transaction's other running work, **compensates** every
  completed compensable activity in the transaction scope (ADR-0103, reverse
  completion order), then — once compensation drains the scope — routes the token out
  an always-interrupting **cancel boundary** (`<boundaryEvent><cancelEventDefinition/>`,
  valid only on a transaction). A committing transaction takes its normal flow and does
  not compensate. Built on the subprocess scope (ADR-0074), the `compensate` walk, and
  `interruptHost`, reusing `TypeSubProcess` (marked `IsTransaction`) so every scope
  site is inherited; the compensate-then-continue ordering rides the existing
  scope-drain through a small event-derived canceling marker, so recovery rebuilds it
  with no new recovery path. Recovery-tested; authored in the Modeler (bpmn-js draws
  transactions and cancel events; the cancel boundary/end panels are wired)
  ([ADR-0108](docs/adr/0108-bpmn-transactions.md)). **Closes Milestone 3.** A cancel end
  may also sit in an event subprocess directly inside the transaction, so a cancellation
  that arrives at any point is modelled where BPMN puts it
  ([ADR-0508](docs/adr/0508-scope-aware-messaging-and-compensation.md)).

## Milestone 4 — Operability 🚧

What it takes to run this for real.

- 🚧 **Operations History at Scale (OHS programme)** ([plan](docs/planning/operations-history-at-scale-program.md),
  [issue #1481](https://github.com/pblumer/atlas/issues/1481)): default-collapsed
  Multi-Instance bodies in Operations Instance History are being delivered in OHS1
  (PR #1483), using durable parent-token lineage. OHS1 still receives the complete
  timeline and is **not** a 50,000-iteration performance solution. OHS2's bounded
  server-side iteration discovery is built as an API: `GET /api/v1/instances/{key}/multi-instances`
  and its body/iteration routes (MCP tools alike) page iterations by signed cursor, jump to an
  iteration number, filter by lifecycle state and incident through event-derived indexes, and
  read off the single writer; a 50,000-iteration end-to-end test holds every read to its page
  ([ADR-0517](docs/adr/0517-scalable-instance-replay.md)). Operations shows a large instance
  without the full timeline and browses its iterations in the Multi-Instance Explorer, which
  replays one iteration's steps on the diagram with the variables of its own scopes at each step (OHS3). Not yet
  built: per-instance readiness for compacted logs (stores written before the index are rebuilt
  from the log at startup; a compacted log stays "history unavailable"),
  job/user-task history per iteration (OHS3), and a
  50,000-iteration acceptance through the HTTP server for a multi-instance *subprocess* (completing its
  iterations is no longer quadratic, [issue #1494](https://github.com/pblumer/atlas/issues/1494)).

- 🚧 Public API surface (deploy, create instance, publish message, complete job, queries): every route is in the served OpenAPI document with its role (`api/openapi.go`), with scoped API tokens ([ADR-0194](docs/adr/0194-api-tokens.md)) and a stated runtime contract ([ADR-0176](docs/adr/0176-standards-boundary-and-runtime-contract.md)). Deploy is still a sidecar store, not an event-sourced command ([ADR-0019](docs/adr/0019-durable-deployments.md))
- ✅ API tokens are minted, listed and revoked in the Console (**Console → Administration → API tokens**, admin
  only): the roles a token will carry are shown before it is minted, the secret once, and an
  expired token stays listed and marked; one with less than 30 days left is flagged there and
  on the dashboard, and counted on `/metrics` for an alert rule (amendment 2026-10-22). A
  token can be sealed straight into the vault
  (`vaultSecret`), so the one the shop's system processes present never leaves the server
  ([ADR-0194](docs/adr/0194-api-tokens.md), amendment 2026-10-21)
- 🚧 Job-worker protocol — ADR-0007: built over HTTP, with the type-keyed pull, long-poll, leases, `leaseToken` fencing, complete, fail and BPMN errors, and the activation and lease-timeout counters. A gRPC transport is not built, and whether it should be is open
- 🚧 Authorize step in the job-worker protocol ([ADR-0475](docs/adr/0475-identity-aware-worker-execution.md)): a Worker governed by an identity policy asks `POST /api/v1/jobs/{key}/authorize` for the lease it holds before it acts, and a completion without a recorded Permit for that lease is refused (409). The shipped SharePoint Worker asks; other Worker Types and externally built Workers do not yet. A per-Worker-Instance credential, which would let the server tell instances apart beyond the shared internal token, is not built
- 🚧 Worker SDK (Go first): the `worker` package is usable from Go — handlers, concurrency, `BPMNError` — but is not yet packaged and documented as an SDK
- ✅ A worker runs the jobs of one type concurrently: `--max-jobs` places, a poll asking only
  for the free ones, and supervised built-in workers at the engine's in-process bound
  (`--worker-max-jobs`, default 16)
  ([ADR-0440](docs/adr/0440-worker-runs-jobs-concurrently.md)).
  On Windows a kill-on-close job object ends every supervised worker, and what it started,
  with the server however the server ends
  ([ADR-0439](docs/adr/0439-supervised-workers-end-with-the-server.md)).
- ✅ Metrics (throughput, batch size, fsync latency, queue depth), structured logs, OTel traces
  ([ADR-0142](docs/adr/0142-prometheus-metrics.md), v0.2.0 programme E): a Prometheus
  exposition at `/metrics` on Atlas's own registry. The **durability** metrics landed —
  applied log position, checkpoints and the position/age of the newest that still
  verifies, the last pass's outcome, WAL segments and bytes, exporter position and lag —
  all collected at scrape time from durable state, so they cannot over-report and cost
  the engine nothing. The **engine batch metrics** landed too: batches, commands and
  events processed, events per batch, fsync and state-commit duration and failures, and
  command queue depth, reported after each batch is durable and proven allocation-free by
  two tests and a paired benchmark. The **runtime population gauges** landed
  too — active process instances and live element tokens, summed from ADR-0080's
  per-definition counters rather than by scanning the runtime set, with a benchmark
  showing the sum is flat in the number of running instances once Pebble has compacted
  its merge operands. Durable counters for **open jobs, pending timers and
  message subscriptions** followed, with the **job lifecycle counters** beside them and
  **what a restart cost** (recovery seconds and records replayed) — the number the
  checkpoint cadence exists to shrink. Remaining: an incident counter, which first needs
  an explicit resolution event for the path where an incident is dropped with an element;
  the lease/timeout counters, which wait on ADR-0007; readiness distinct from liveness;
  then structured log event names and OTel traces.
- ✅ **Running behind a load balancer**
  ([ADR-0448](docs/adr/0448-trusted-proxies.md)): `--trusted-proxies`
  names the balancers whose word about a client's address is taken — a PROXY protocol
  header (v1/v2) from one that forwards TCP to a TLS-terminating Atlas, `X-Forwarded-For`
  read from the right from one that speaks HTTP, and neither from anybody else — so the
  login throttle and the audit trail see the person rather than the balancer, with the
  balancer kept as `via`. A balancer's TCP health check is a DEBUG line, and
  `--log-level` sets the floor.
- ✅ Log compaction / snapshotting so recovery doesn't replay from genesis
  ([ADR-0131](docs/adr/0131-engine-recovery-checkpoints-and-wal-compaction.md), v0.2.0
  programme D): the mechanism is complete. A checkpoint is a Pebble snapshot of the state
  store at a known applied log position plus a versioned, self-checksummed manifest,
  taken on the run loop at a batch boundary and published atomically by rename;
  `RecoverFrom` restores the newest usable one and replays only the WAL suffix past it
  (falling back to an older checkpoint or genesis on anything untrustworthy); and
  `CompactLog` deletes the segments that become redundant, gated on a fully verified
  checkpoint **and** every consumer watermark (ADR-0114 exporter, ADR-0115 retention).
  Both halves now run in the server. `atlas serve` checkpoints every
  `--checkpoint-interval` (default 5m, keeping 3) and recovers through
  `<data-dir>/checkpoints` at startup, so restart time follows the cadence rather than
  the log's length; `--compact-wal` (opt-in, because deletion is irreversible) then
  deletes the segments that checkpoint and every consumer watermark make redundant, so
  the log's disk is bounded too. The whole-instance snapshot (ADR-0109, amended) carries
  a verified checkpoint and installs it on restore, so backup/restore survives a
  compacted log. `GET`/`POST /api/v1/checkpoints` expose the status — published
  checkpoints and whether they still verify, the last pass, the WAL's footprint — and a
  checkpoint-now control for a planned restart. **ADR-0131 is complete.**
- ✅ A full disk neither loses data nor stops the server from restarting
  ([ADR-0481](docs/adr/0481-storage-guard.md)). The dashboard shows an
  administrator each file system the server writes to, the reserve, what the WAL and the
  state store hold, and a forecast smoothed over about six hours; `GET /api/v1/storage`,
  the `atlas_storage` MCP tool and `atlas_storage_*` on `/metrics` report the same reading.
  Below the reserve (`--storage-reserve-mb`, default 1 GiB) writes are refused with 507
  before they reach the engine and background work pauses, resuming by itself once space is
  back. Underneath, a WAL write cut short is cut off again, and the engine halts after a
  batch it could not make durable instead of running refused commands later. Open: whether
  1 GiB covers a large store's compaction output (the record's open question)
- ✅ An administrator gives disk back where the disk is shown
  ([ADR-0486](docs/adr/0486-operator-history-purge-and-compaction.md)),
  the "purge now" follow-up ADR-0115, ADR-0144 and ADR-0146 named. Operations deletes a
  version's finished instances up to a cut-off — the history no `atlas:historyTtl` reaches —
  in bounded batches through the retention purge event and behind its export gate
  (`GET`/`POST /api/v1/processes/{key}/history-purge`, two MCP tools, `--instance-purge=false`
  to refuse it on production). The storage card says whether the WAL is compacted, what the
  last pass did, and compacts once on request (`POST /api/v1/checkpoints?compact=true`, also
  on a frozen server); `ATLAS_COMPACT_WAL` switches compaction on from the environment. Open:
  whether the retention sweep should purge records without a terminal position when no
  exporter runs, as the manual purge does
- ✅ Exported-log stream for downstream analytics: the OpenSearch exporter ([ADR-0114](docs/adr/0114-opensearch-event-exporter.md)) and the CloudEvents feed, pushed to a receiver ([ADR-0433](docs/adr/0433-the-event-feed-is-pushed-to-a-cloudevents-endpoint.md))
- ✅ **Instance migration**
  ([ADR-0162](docs/adr/0162-process-instance-migration.md)): move running
  instances from one deployed version to the next. A deployment is immutable and
  `applyToState` must replay identically live and on recovery (ADR-0019, I4/I6), so a
  model fix reaches instances that are already running only by cancelling and restarting
  them today — which discards work already done and re-runs side effects already
  committed, and which
  [ADR-0160](docs/adr/0160-fix-the-connector-from-the-incident.md) named as the missing
  piece behind "adjust this service task and try again": the *worker* behind a task
  is operator-managed runtime state and is now editable from the incident, but what the
  model says is not. The record decides the shape — a durable per-instance event
  carrying a **frozen** element mapping (never one recomputed during the fold, which
  would make replay depend on the matching algorithm's code), element instance keys
  preserved so variables, jobs and the scope tree ride through untouched, validation
  that refuses rather than guesses, and history left unrewritten with the replay
  switching definitions at the migration's log position. That sequence is delivered:
  record encoding and the fold, validation that refuses rather than guesses, the
  plan/migrate endpoints and their MCP twins, recovery tests across the boundary, the
  timeline's two-definition reader, and the Operations UI. A migration also re-indexes
  the searchable variables its target declares
  ([ADR-0295](docs/adr/0295-migration-reindexes-searchable-variables.md)).
  **ADR-0162 is complete.**
- ✅ **Forked instance migration**
  ([ADR-0389](docs/adr/0389-forked-instance-migration.md)):
  the answer to the refusal ADR-0162's validator is designed to give. Where a token
  cannot be rebound — its element is gone from the target version, or is a different kind
  of element there — the instance is ended where it is and its work **continues in a new
  instance** of that version, seeded at resume points an operator names (proposed from
  where the tokens are now), carrying the root-scope variables and data objects, with
  each record naming the other. It emits no new durable fact: an instance created and
  another terminated, plus two appended link fields, so replay needed nothing new.
  Delivered with the validator that refuses a resume point which cannot seed an execution,
  `POST /api/v1/instances/{key}/migrate/fork`, the `atlas_fork_instance` MCP tool, the
  plan endpoint answering both readings at once, the Operations dialog showing the fork
  below the rebinding, and the two-way link on the replay and the instance card.
- ✅ Operator tooling: list/inspect instances, incidents, jobs. **Finding one instance
  among a few hundred thousand** landed
  ([ADR-0241](docs/adr/0241-finding-an-instance.md)): the
  variable search used to walk every instance in the engine *on the run loop*, so a
  search stopped the processor for as long as it took, and `?process=` filtered after
  that walk rather than before it. Now a bare instance key is a **point read** (live
  or finished, whatever the instance count); the search and the instances list take a
  `state.ReadView` on the loop in microseconds and read **beside** it (ADR-0157); and
  two new column families — `piByDef:<procDefKey>:<piKey>` and
  `piDoneByDef:<procDefKey>:<completedAt>:<piKey>`, folded in `applyToState` and
  backfilled once at open like the ADR-0080/0083 counters — make a version's
  instances a **bounded range scan**, newest first, with history already in
  completion order. `GET /api/v1/instances` gained `?state=active|finished` and a
  `?before=` cursor (`nextCursor` in the response, the task inbox's paging), the search
  gained `?process=`, and the live view's instance panel stops loading every instance
  of a version: one page per half, an honest "80 of 150", **Load more**, and a search
  box beside the list. The **variable value index** followed
  ([ADR-0244](docs/adr/0244-searchable-variables.md)): a process
  declares `atlas:searchable="identityId,item"`, resolved at deploy time (I5), and for a
  declared name `identityId=MT-1998` is a seek whose cost is the number of matches — a
  trailing `*` asks for a prefix. A process that declares nothing pays one length check
  per variable write and holds no entries. The decision to index a write is stamped onto
  the event at command time, because `applyToState` cannot ask a compiled process
  anything; no backfill is needed *within* a version, since the attribute postdates every
  definition that could lack it. The declaration is authored in the Modeler's process
  properties (**Searchable variables**), which also marks a declared name the model never
  writes, or writes as JSON — a declaration that indexes nothing while looking like it
  works. The one case the "no backfill" reasoning missed is **migration**, which moves an
  instance to another version's declaration: the migration now emits the membership
  corrections its target implies, and
  `POST /api/v1/processes/{key}/reindex-instances` repairs the instances migrated before
  it did ([ADR-0295](docs/adr/0295-migration-reindexes-searchable-variables.md)).
  Remaining, and deliberately so: substring and free text stay in the
  OpenSearch export (ADR-0114) rather than becoming a second engine index.
  The **third way in is the diagram itself**
  ([ADR-0261](docs/adr/0261-instances-on-an-element.md)): a
  live view badged "25 205 here now" beside a page of fifty was a dead end — the count
  said how many were waiting and nothing said *which*. Clicking an element in
  Operations now filters the instance list to the instances whose token is sitting on
  it, clicking another switches, and clicking the process (or a collaboration's pool)
  lists them all again. It is answered from a fourth column family,
  `piByEl:<procDefKey>:<elementId>:<piKey>:<elKey>`, written and dropped by the same
  two calls that move the ADR-0080 live-token counter — so the number on the shape and
  the rows in the panel are two readings of one fact — and backfilled once at open like
  its predecessors. `GET /api/v1/instances` gained `?element=`, scoped to `?process=`
  and live-only, since a finished instance holds no token. The click it takes over is
  the decision inspection's (ADR-0066), which keeps the ⚖ badge it already had.
  The same question asked of **incidents** landed next
  ([ADR-0337](docs/adr/0337-incident-floods.md)): one broken worker
  parks every instance that reaches its task, and the only reading on offer was rows —
  a megabyte of near-identical JSON per refresh, thousands of DOM rows, and a resolve
  dialog per incident. `GET /api/v1/incidents/summary` answers in one line per *cause*
  (definition, element, kind) with its count, its raised-at window, a representative
  message and the worker behind it, so the size of the reading is the number of causes;
  `POST /api/v1/incidents/resolve` clears a ticked set or a whole matching scope in
  bounded batches, in the shape ADR-0090 settled for bulk termination. The listing's new
  `?element=` / `?elementIndex=` / `?type=` / `?message=` filters are the *same* selector that action
  evaluates, so a preview and the act cannot disagree, and Operations → Incidents opens
  on the causes with the worker fix and a Resolve all beside each.
- ✅ **Shipping it**: a container image (`Dockerfile`, built per release tag by
  `.github/workflows/docker.yml`) and a Helm chart (`deploy/helm/atlas`, released by
  `.github/workflows/chart-release.yml`); an optional **TLS 1.3 listener** with
  operator-supplied certificates, off by default
  ([ADR-0191](docs/adr/0191-built-in-tls-listener.md)), which presents each name the
  certificate made for it (ADR-0562), can redirect plain HTTP
  to HTTPS and send a transport policy on request (ADR-0560),
  and whose CA bundle also counts for the wiki an installation works with
  (ADR-0561).
- ✅ **Deactivating a version** ([ADR-0119](docs/adr/0119-deactivate-deployed-process.md)):
  an inactive definition is no longer started by its timer, message or signal start
  events; an explicit create and the running instances are untouched.
- ✅ **Instance TTL** ([ADR-0085](docs/adr/0085-process-instance-ttl.md)): a definition
  may declare `instanceTtl`, with an optional server default; an instance still running
  when it expires is terminated by a durable timer created at its activation, so a
  replay recreates it.
- ✅ **A circuit breaker per Worker** ([ADR-0340](docs/adr/0340-worker-circuit-breaker.md)):
  an outage stops at the Worker, not at every token — the dispatch of a failing Worker's
  jobs is held in runtime state, deliberately not durable, instead of each instance
  running into its own incident.

## Milestone 5 — Scale-out 🔲

Beyond a single node. The target topology is described in
[ADR-0175](docs/adr/0175-replicated-partition-cells.md)
(**Proposed / Not started**). Until clustering lands, **all new milestone work
must pass the [scale-out readiness review](docs/architecture/scale-out-readiness.md)**.
This is a forward-compatibility design gate, not evidence that multi-node
execution or HA is available. Existing standalone operation remains supported.

- 🔲 Networked inter-partition message transport (ADR-0006)
- 🔲 Cross-partition message correlation and call activities
- 🔲 Multi-node deployment, partition placement
- 🔲 Replication of the WAL for high availability
- 🔲 Partition rebalancing / failover
- 🔲 Idempotency/dedupe for delivered cross-partition messages

## Milestone 6 — Ecosystem 🚧

Adoption and polish.

- 🚧 **atlas hub (legacy delivery ID BMP):** trusted discovery and distribution for solutions: process applications and their product catalogues now, with standalone catalogues, reusable components and public, internal or commercial offers as separately governed extensions. Signed Blueprint Registry v1 retains its existing versioned application package, safety checks and native import baselines. **Proposed extension:** application-plus-product-catalogue solution bundles by default, standalone catalogue offers, free/paid/internal access and explicitly governed update policies; unattended publication requires a separate ADR/recovery gate. The free engine does not depend on payments or runtime licence checks. Before installing, the preview shows the application's architecture sketch, derived by the server from the verified package's process models, and draws each BPMN model read-only ([ADR draft](docs/adr/0539-blueprint-architecture-preview.md)). The server-side import records where an installed application came from — registry, signing key, release and digest — and the Console installs the application through it; each installation lists its components — application, constants, release, catalogues, products — as the server holds them when read, complete, incomplete, interrupted or removed ([ADR-0499 amendments g and h](docs/adr/0499-blueprint-registry-and-distribution.md)). [Programme](docs/planning/blueprint-marketplace-program.md) · [Accepted ADR-0499](docs/adr/0499-blueprint-registry-and-distribution.md) · [Catalogue extension plan](docs/planning/blueprint-catalogue-bundles.md) · [Proposed ADR](docs/adr/0506-marketplace-catalogue-bundles-and-updates.md).

- 🚧 **Worker Types as distributed artifacts (delivery ID WTD):** a Worker Type ships as a signed artifact that atlas installs, verifies and launches, and atlas hub distributes, for atlas, commercial, third-party and organisation-internal publishers ([Accepted ADR-0535](docs/adr/0535-worker-types-as-distributed-artifacts.md)). On main: `workersdk` free of atlas, the Worker protocol contract v1 and its handshake, the worker-only `atlas-workers` executable, a content-addressed store of installed releases verified before every launch, configuration from the manifest's own schema, and the required idempotency declaration with a stable `idempotencyKey` per job ([ADR-0538](docs/adr/0538-operations-declare-idempotency-and-effect.md)), and a credential per installed release confined to the job types its manifest declares ([ADR draft](docs/adr/0545-installed-worker-instances-hold-their-own-credential.md)). Every new built-in Worker Type ships a manifest with the same declaration; SharePoint Server is the first, and the earlier kinds are listed and owe theirs ([ADR draft](docs/adr/0546-new-built-in-worker-types-ship-a-manifest.md)). Not yet: process confinement for installed artifacts, the generic worker queries, publisher signatures and revocation (gated by the Proposed [ADR-0536](docs/adr/0536-worker-sdk-licence-and-hub-curation.md)), the container and Kubernetes launchers, and the migration of the built-in Worker Types. [Programme manifest](docs/programs/wtd/program.json).

- 🚧 **Technical capability semantics (T1a).** A strict, independent, versioned
  descriptor for a Worker Type operation's claimed semantics: resource kind and
  identity scope, JSON Schema roots, error taxonomy, idempotency, consistency and
  pagination ([ADR-0485](docs/adr/0485-technical-capability-semantics.md)).
  T1a validates the contract envelope without publishing a canonical production
  corpus or certifying providers. **T1b** adds full JSON Schema verification and
  provider conformance evidence; **T2** projects verified built-in operation claims
  without copying operation tables (see
  [implementation plan](docs/planning/technical-capability-contract.md)).
- ✅ **Connected systems** ([ADR-0512](docs/adr/0512-connected-systems.md)): another
  system — first Orbithek, formerly wikiwikibangbang — is connected with one
  administrator's approval, naming itself by a client ID metadata document and signing
  its token requests (`private_key_jwt`), with the capabilities `diagrams`, `tasklist` and
  `events` narrowed to projects on the consent screen, pre-consent for its people's own
  task grants, `prompt=none`, and Console → Administration → Connected systems. What a
  system implements is in [`docs/integrations/connected-systems.md`](docs/integrations/connected-systems.md).
  Still open: the draft the document follows may change (the record's open question), and
  the other direction — a credential for a process writing into the system (§6).
- 🚧 **A shop and its catalogues from another system**
  ([ADR draft](docs/adr/0565-a-shop-and-its-catalogues-from-another-system.md)): a person's
  grant for the resource `…/shop` lets a connected system show them the shop — order, follow
  and change orders, decide approvals, work tasks — as themselves, and lets a product manager
  publish catalogues kept as the system's pages through the document import. A catalogue so
  published is maintained there: every other write is refused with 409 until an administrator
  takes it back. Built; the record awaits acceptance, and what Atlas holds that the system does
  not map is lost on its next publish (the record's open question).
- 🔲 Worker SDKs in more languages
- 🚧 BPMN modeler interoperability (import from common tools): the Zeebe dialect round-trips, and a MIM worksheet imports ([ADR-0292](docs/adr/0292-mim-import-worksheet.md)); importing from Camunda 7 or Signavio is not built
- 🚧 **Model independence and third-party provenance (MIP):** verify licence/origin of vendored BPMN/DMN assets and implementation references; propose native `atlas:` authoring while preserving existing Zeebe BPMN import, stored-definition reload and deterministic recovery. Current stage MIP0 is **documentation/provenance and architecture review only**; native authoring and Camunda-specific DMN removal are not implemented. [Programme](docs/planning/model-independence-and-provenance-program.md) · [Proposed ADR](docs/adr/0513-native-model-dialect-and-vendor-compatibility.md) · [Initial audit](docs/legal/PROVENANCE_AUDIT.md). Milestone A owns the Modeler slice; Milestone 1 owns compiler compatibility; Milestone 6 owns interoperability and release evidence.
- 🚧 **Benchmark suite and published performance numbers** (v0.2.0 programme B):
  a reproducible harness landed in [`benchmarks/`](benchmarks/) — durable-profile
  (real WAL `fsync` per batch) steady-state benchmarks for the minimal
  self-completing, service-task-lifecycle, and variable+gateway workloads, across
  **three profiles**: the pure engine, the end-to-end HTTP/API path through
  `api.Server` (so the difference reads off the API-layer overhead), and a RAM-backed
  in-memory profile (so the difference from durable reads off the disk-`fsync`
  latency, ~95% of the durable per-op time on the CI machine). It also covers the
  **startup/recovery axis** — recovery benchmarks that replay a `b.N`-instance WAL
  from genesis into a fresh state store, measuring the per-instance recovery cost —
  and **P50/P95/P99 latency** benchmarks that sample each operation so the `fsync`
  tail the mean hides is visible. They report `ns/op` (→ instances/sec), `events/op`,
  `walB/op`, allocations, and (for the latency benchmarks) the percentile
  distribution, with a Markdown-summary script and a CI smoke run. A first
  **published, reproducible baseline** — machine-labelled raw capture plus a
  `benchstat` summary — is committed under
  [`benchmarks/results/`](benchmarks/results/). Still to come: a loopback-socket HTTP
  variant and a large parked-workload profile
  ([`benchmarks/README.md`](benchmarks/README.md)).
- 🚧 Documentation site, tutorials, examples: the handbooks in the Console, the API explorer and the models under `examples/` exist; a documentation site of its own does not
- 🔲 1.0 API stability commitment

## Milestone S — Single-binary server & web UI 🚧

A parallel track (not strictly sequential with the engine milestones): make Atlas
something you *start*, not only something you *import*. Everything ships in one
self-contained binary. See [ADR-0011](docs/adr/0011-single-binary-distribution-and-web-ui.md).

**Mobile & Field Experience (MFE) programme — active (MFE0 architecture and device baseline)** ([programme plan](docs/planning/mobile-field-experience-program.md), [manifest](docs/programs/mfe/program.json)). Mobile is a **Tasks and Process Start first** surface, not a miniature admin Console. After an architecture and real-device baseline (MFE0), deliver accessible adaptive Tasks/Start (MFE1), operator-scoped mobile incident triage (MFE2), and modelled, deduplicated alerting and human acknowledgement/escalation from the existing incident CloudEvents feed (MFE3). Follow with field capture/evidence outside WAL variables (MFE4), safe offline drafts and idempotent completion reconciliation (MFE5), and optional bpmn-js authoring on large tablets (MFE6). **Proposed adaptive-workplace extension (MFE7):** Make atlas a coherent, role-aware personal workplace from desktop through tablet and phone, with an optional later watchOS/Wear OS companion limited to privacy-safe urgent status and authenticated phone handoff. This [cross-device product target](docs/planning/mfe-cross-device-workplace.md) is not shipped, does not imply full Watch/phone Modeler or administration, and requires a separate security/notification ADR after MFE1/MFE3 (unsent draft continuity requires MFE5). MFE0 must review the existing narrow-screen ADR-0417, incident ADR-0061/0169/0337, notification ADR-0343/0433/0435, security/roles and loss-of-response durability semantics. **MFE0's source audit and Chromium Tasks/Start/form-js regression checks are merged (PRs #1449, #1453, #1454), and ADR-0514 is Accepted (PR #1452). Real-device iOS/Android, complex-form/accessibility and handoff evidence remain open in issue #1451; MFE0 stays active. MFE1 navigation (#1468), server-confirmed completion (#1469), safety-inspection example (#1470) and compact mobile work shell (#1472) are merged. MFE0 iOS/Android hardware, accessibility and zoom acceptance remain open (#1451); no mobile release is claimed. Ordinary task users still cannot start processes under ADR-0209's operator-only rule; the [scoped authenticated process-start ADR](docs/adr/0516-scoped-authenticated-process-start.md) was accepted by the MFE owner on 2026-10-31 (PR #1471 / issue #1467). The deny-by-default grant evaluator (#1486) and the audited, fsync-durable grant store with restart recovery (#1489) are merged, and an admin-only grant/revoke/history/preview API follows them; none of these lets a task user start anything yet. The self-service list of startable processes and the self-service start, with server-side start-form checks and replay tests, follow them, and the Tasks Start view offers granted processes to task users; real-device acceptance of that flow stays open in MFE0 #1451. A Console administration page for start grants is planned as slice MFE1A ([plan](docs/planning/mfe1a-start-grant-administration.md), issue #1639); until it lands, grants are managed through the API. MFE2 implementation contract PR #1477 is merged; the operator-only mobile incident cause triage UI is under review (draft PR #1479), preserving the existing desktop Operations remediation. The programme owner approved a limited three-slice parallel MFE0/MFE1/MFE2 exception; physical device/security acceptance and MFE3 alerting remain open.**

- ✅ `api` + `cmd/atlas`: single binary embedding the engine over an HTTP surface,
  serving an embedded web UI (`go:embed`). Deploy XML, create instance, stats,
  health, process list/XML, info.
- ✅ **App shell** (ADR-0012): top bar, app switcher, Atlas app naming
  (Console, Modeler, Tasks, Operations, Panorama), hash router; Console dashboard
  and Modeler home wired to real engine data.
- ✅ **BPMN editor** (ADR-0013): embedded `bpmn-js` modeler (canvas, palette,
  context pad), a hand-written Details panel, and **Deploy & run** (deploy the
  drawn XML, then start an instance). The panel authors executable tasks — pick a
  task type (script/service) and set a **script task's FEEL expression + result
  variable** or a **service task's job type**, written as the `zeebe:script` /
  `zeebe:taskDefinition` extensions the engine runs (the zeebe moddle is vendored
  alongside bpmn-js). Authoring is gated by the compiler.
- ✅ **Live overlay** of runtime state on the diagram (Operations → a process's
  live view): active elements highlighted with token counts, polled from a
  `/processes/{key}/runtime` endpoint — the differentiator a standalone modeler
  can't offer. Incidents/history overlays still to come.
- ✅ **Heatmap overlay** ([ADR-0496](docs/adr/0496-operations-heatmap.md)):
  the live view's diagram shaded by how many tokens passed each element *and* sequence
  flow, or by the median waiting, working and total time of each task, as a glow under
  the diagram or as shaded outlines, since deployment or over a period, with the figures
  in the side panel. The engine counts sequence flows per definition and keeps when a
  task was claimed or leased; `GET /api/v1/processes/{key}/statistics` folds a window off
  the loop. Closes statusbericht item 803.
- 🚧 **Light, dark and system appearance for the shipped web UI**
  ([ADR-0507](docs/adr/0507-ui-appearance-modes.md), proposed):
  a semantic palette with a dark answer for every colour, a per-person preference,
  bpmn-js/dmn-js/form-js token bridges, an accessible Operations heatmap and
  screenshot validation in both appearances. Landed: the switch in the top bar beside
  the favourites and the Display screen's fourth setting (dark as a preview), stored
  with the account like the other display preferences; the first-paint bootstrap; the
  dark palette with the accent as text and the status inks; the Console, Operations and
  Tasks shell; the BPMN and DMN editors with their palette, menus, properties panel and
  code editors — exports stay light. Still open: the canvas overlays and heatmap,
  form-js, the ArchiMate/UML/Panorama canvases and the screenshot contract. The
  company/catalogue accent theme is not a dark mode.
- ✅ **Instance management** view: Operations lists running process instances
  (process, version, tokens, status) and links each to its live diagram. Beside the
  one list of processes, the overview can group the same rows by the application each
  process is filed in, one folding section per application with its summed counts;
  the list stays the default and the browser remembers the choice.
- ✅ **Multi-token replay & causal token lineage**
  ([ADR-0065](docs/adr/0065-multi-token-process-replay.md)): element-instance
  events now carry a durable token id, an optional parent token id, and the
  sequence-flow index that activated them — a fork mints a new id per target and
  records the parent, a parallel join retains every arrival and consumes them into
  one continuation, an exclusive gateway never synchronizes. `applyToState` derives
  a per-instance lifecycle history from these facts, and the timeline endpoint folds
  it by log position into **frames** carrying the complete active token set, so a
  replay shows genuinely parallel tokens instead of guessing concurrency from
  timestamps. Recovery rebuilds the same ids, relationships, and frames; old
  payloads stay decodable and the legacy linear `steps` response remains as a
  fallback (supersedes the single-token visualization assumption of ADR-0046).
- ✅ Auto-layout for deployed models that carry no BPMN-DI: a generated
  left-to-right layered layout is injected when serving XML, so API-deployed
  semantic-only models render in the editor and the live overlay.
- ✅ **MCP server** ([ADR-0016](docs/adr/0016-mcp-server-over-http-api.md)): the
  Model Context Protocol over two transports — an `atlas mcp` subcommand on
  **stdio** for a local client (Claude Desktop, Claude Code), and a **Streamable
  HTTP** endpoint mounted at `/mcp` in `atlas serve` for a remote connector (e.g.
  a claude.ai custom connector). Both proxy tool calls to the Atlas HTTP API, so
  an AI agent can deploy a model, start an instance, and read live runtime state.
  Hand-written, no new dependency; the engine invariants stay behind the HTTP API.
  `/mcp` is mounted inside the API server's own access boundary, so `--auth` gates
  it like every other route, and a tool call carries the caller's credential rather
  than one the adapter supplies
  ([ADR-0196](docs/adr/0196-authenticated-mcp-transport.md)).
- 🚧 Full properties panel — the hand-written Details panel grows group by group
  ([ADR-0025](docs/adr/0025-full-properties-panel.md)) rather than vendoring the
  ES-module-only `bpmn-js-properties-panel`. Enumerated in **Milestone A** below.
- ✅ Durable deployments ([ADR-0019](docs/adr/0019-durable-deployments.md)): the
  server persists each deployment (XML + metadata) to an on-disk sidecar store and
  reloads it on startup, re-registering definitions with the processor — so
  diagrams, versions, and recovered instances survive a restart. An interim
  mechanism until the Milestone 4 public API makes deploy a first-class event.
- ✅ Diagram drafts ([ADR-0021](docs/adr/0021-diagram-drafts.md)): a **Save**
  action in the Modeler persists work-in-progress (raw, uncompiled XML) to a
  durable draft store keyed by process id, so incomplete models survive and can be
  reopened — distinct from deploying, which compiles, versions, and runs.
- 🚧 **Projects & artifacts** ([ADR-0034](docs/adr/0034-projects-and-artifacts.md)):
  the Modeler groups work into named **projects** that hold **artifacts**.
  Phases 1–2 landed. Projects are a durable sidecar store
  (create/list/rename/delete); artifacts carry an optional `projectId`, and the
  Modeler home lists each project's artifacts plus an **Ungrouped** bucket, moving
  one between projects from a per-row dropdown. Two artifact types so far:
  **BPMN drafts** (Phase 1) and **DMN references** — a DMN artifact is a *pointer*
  to a model (display name + model handle) rather than a copy of its XML, so the
  model has one home and every reference to it sees the same edit (Phase 2). The
  model behind a reference is authored either in temis or, since
  [ADR-0062](docs/adr/0062-embedded-dmn-editor.md), in Atlas's own embedded dmn-js
  editor; publishing the application deploys it as a durable, versioned decision
  deployment (see Milestone 1). A DMN reference is
  **resolved and validated at deploy time**: a pluggable `dmn.Resolver` (default:
  a `<data-dir>/dmn-models/` folder of temis-exported models; a temis git/service
  source — `dmn.ServiceResolver`, an HTTP model source selected by
  `ATLAS_DMN_RESOLVER_URL` with an optional bearer token — replaces it behind the
  interface) fetches the model XML and the
  embedded temis engine compiles it — the Modeler shows each reference as
  valid / invalid / unresolved, and a project preflight
  (`POST /api/v1/projects/{id}/validate`) gates on all references being valid.
  **Project bundle-deploy** (`POST /api/v1/projects/{id}/deploy`) ties it together:
  it runs the DMN preflight and then deploys every BPMN draft as a runnable
  definition, "validate all then deploy all" so a non-compiling draft or an
  invalid reference refuses the whole bundle before anything is registered; the
  Modeler's per-project **Deploy** button drives it, and a deployed process's
  business rule tasks now **execute** the resolved decision in-process (see
  Milestone 1). A project is a design-time grouping layer only (below the HTTP
  API, no engine impact). The Modeler presents this as a **two-level view**: a
  clean project landscape (one row per project + an *Ungrouped* bucket) and a
  per-project detail page with a single unified artifact table, a **Create new ▾**
  dropdown (BPMN diagram / Decision (DMN) / uploaded DMN model / Form, filing new
  artifacts into the project), a filter, and per-row action menus. Next: further artifact types
  (element templates, READMEs, nested folders), and — later — **importing or
  backing up a whole project from/to a git repository** (a natural fit for the
  same `Resolver`/sidecar seam that already externalizes DMN models).
- 🔲 **Hosted apps — an application's public face**
  ([ADR-0204](docs/adr/0204-hosted-apps-on-an-isolated-origin.md)):
  today the only way to get a custom HTML/JS page *from Atlas* is to put the file
  in `api/web/` and rebuild — that is how `order-to-cash-live.html` and
  `reisebuchung-kunde.html` exist, and it is a product-release path, not a customer
  one. A **hosted app** makes that page an artifact of a process application
  ([ADR-0034](docs/adr/0034-projects-and-artifacts.md) /
  [ADR-0128](docs/adr/0128-process-applications.md)) — authored in the Console,
  versioned, exported and released with the process it fronts, so it is the
  "further artifact type" the projects entry above leaves open. What the record
  really turns on is *where such a page may be served from*: the session cookie is
  `Path=/`, `HttpOnly`, `SameSite=Lax` with no `Domain`, so a page on the Atlas
  origin rides the visitor's session whatever its CSP says — `connect-src 'self'`
  *is* the API — which is the case
  [ADR-0186](docs/adr/0186-embed-public-forms-cross-origin.md) refused and
  deferred to "a sandboxed-origin static-artifact host". A second port does not
  help (cookies are not port-scoped), and the CSP-`sandbox` trick rests on browser
  semantics too subtle to review. So Atlas serves hosted apps **only** from a
  separate, operator-configured origin, off by default.
  - 🔲 **H1 — The artifact:** a hosted-app sidecar store, the file set filed beside
    the record under `Store.Dir()`, with the bounds part of the format (extension
    allow-list, per-file and per-app size and count caps) and every path held to
    the same predicate that already stops a request-supplied key addressing a file
    outside its store.
  - 🔲 **H2 — Authoring & import:** `/api/v1/hosted-apps` CRUD, a single-file write
    path the Console's existing code editor drives, an all-or-nothing zip import,
    and a publish flag so editing a draft is never editing the live page.
  - 🔲 **H3 — The apps origin:** `--apps-origin`, unset by default. The host is a
    wall in both directions — no Console, no `/api/v1`, no `/public/*` and no
    `/mcp` on it, and no `/apps/…` on the Atlas origin — with the serving host
    declared at each mount site and held to a written-out allowlist by a test, the
    shape [ADR-0199](docs/adr/0199-route-access-classes.md) already uses for access
    classes. A hosted app reaches Atlas through the cookieless public surface, with
    the apps origin named in `--public-forms-cors` (ADR-0186).
  - 🔲 **H4 — Travel:** `apps/<slug>/…` and an `apps` index in `atlas.json` in the
    curated source tree ([ADR-0134](docs/adr/0134-git-backed-applications.md)), a
    `"hostedApp"` artifact kind in the release bundle
    ([ADR-0129](docs/adr/0129-remote-deployment-targets.md)), and design-time
    backup for free ([ADR-0107](docs/adr/0107-backup-and-restore.md)).
  - 🔲 **Deferred, and said out loud:** authenticated hosted apps — a page that
    needs `/api/v1/tasks` — require a per-app credential and a record of their own;
    until then such a page stays a product page in `api/web/` or lives on an origin
    the operator runs. A multi-step customer page needs no credential any more:
    `reisebuchung-kunde.html` walks a public wizard
    ([ADR-0449](docs/adr/0449-a-wizard-is-a-subprocess-one-filler-walks-through.md))
    through the public routes alone.
    Per-app subdomain isolation needs wildcard DNS and a wildcard certificate.
- 🚧 **User management & the authentication boundary**
  ([ADR-0044](docs/adr/0044-user-management-and-authentication-boundary.md)):
  accounts are a durable sidecar store with an enterprise-ready `User` model — a
  stable opaque id, a **role list** (RBAC-ready, only `admin` enforced today),
  `Disabled` for deactivation, and `Source`/`ExternalID` hooks for external
  identity providers. Passwords are bcrypt-hashed and never leave the server.
  Enforcement is **on by default** for `atlas serve` — `--auth=false` runs the
  server open and says so loudly at startup
  ([ADR-0195](docs/adr/0195-auth-on-by-default.md); it was
  opt-in under ADR-0044, mirroring `--docs`). With it on, `/api/v1`, `/mcp` and the
  API explorer require a session (opaque HttpOnly cookie),
  managing users requires `admin`, and a fresh instance seeds an admin from
  `ATLAS_ADMIN_USERNAME`/`ATLAS_ADMIN_PASSWORD` (a generated password is logged
  once — no hardcoded credential). The Console's **Organization** page is now a
  real user-management surface (create/edit/roles/deactivate/delete), with a login
  gate and an account menu. A last-admin lockout guard prevents an instance from
  locking every operator out. **User-task assignment is now bound to this
  identity** ([ADR-0045](docs/adr/0045-user-task-assignment-bound-to-identity.md)):
  claim is authoritative (an empty body claims for the signed-in user; a named
  assignee must be a real, enabled account), the Tasks inbox uses the signed-in
  user as its identity, and an "Assign to…" picker is sourced from a non-admin
  `GET /api/v1/users/assignable`. Next: external identity (OIDC/SAML/LDAP) via the
  `Source`/`ExternalID` hooks, per-endpoint RBAC beyond `admin`, groups, durable
  sessions, multi-tenancy, and audit logging. **Which routes the boundary gates** is
  now a class declared at each mount site, resolved fail-closed, and held to a
  written-out allowlist by a test — replacing a path-prefix rule under which a route
  was public by omission
  ([ADR-0199](docs/adr/0199-route-access-classes.md)). That is
  what makes **`/mcp` an ordinary gated route**, carrying its caller's own credential
  instead of the adapter's
  ([ADR-0196](docs/adr/0196-authenticated-mcp-transport.md));
  the internal service token of
  [ADR-0049](docs/adr/0049-internal-service-auth-for-mcp.md) stays as what a
  supervised worker authenticates with. The roster now also says **who is signed in
  right now** — `online` / `idle` / `offline` per account, admin-only, read from the
  live sessions and stored nowhere, so it is presence and never an attendance history
  ([ADR-0228](docs/adr/0228-user-presence.md)) — and **the day each account last
  signed in**, kept beside the account as a UTC calendar day and nothing finer, so an
  account nobody uses any more stands out without the roster learning when anybody
  starts work ([ADR-0477](docs/adr/0477-last-login-day.md)).
- 🚧 **Identity-aware Worker execution & policy-based authorization**
  ([ADR-0475](docs/adr/0475-identity-aware-worker-execution.md),
  proposed): a person links their Microsoft account (authorization code with PKCE; no
  password ever reaches Atlas) and chooses which Workers may act as them; the refresh
  token stays in the vault, and a supervised SharePoint Worker receives a short-lived
  access token only after a recorded Permit for that exact action. Versioned, immutable
  policies (JSON matchers, FEEL conditions, DMN decisions) are evaluated fail-closed —
  default deny, deny-overrides, Indeterminate refuses — with approval obligations bound to
  the action's digest and separation of duties by stable ids. Every decision and approval
  is an engine fact fenced on the job's lease, replayed without re-evaluation. The Console
  has **Connected accounts**, **Approvals** (a person's open action approvals across
  instances) and **Administration → Security** (readiness, policies, simulator, evidence).
  Built for the SharePoint Worker Type only, with brokering to Atlas-supervised Worker
  Instances only. Next: Google, further Worker Types, the evidence in the Operations
  instance view, and the open question of brokering to external Worker Instances (an
  amendment of ADR-0168).
- ✅ **Engine-internal encrypted secret vault**
  ([ADR-0069](docs/adr/0069-engine-internal-encrypted-secret-vault.md),
  [ADR-0070](docs/adr/0070-vault-on-by-default-with-generated-key.md)): closes
  ADR-0041's deferred **A3** so an operator can set a worker's credential from the
  Console/API on a single node without provisioning env vars or an external secret
  manager. Secrets are sealed with **AES-256-GCM** (standard-library crypto, no
  CGO) into a sidecar store mirroring the worker store — one record
  `{name, keyId, nonce, ciphertext, …}` per secret, atomic write + fsync — and
  resolved through the same `credentialsRef` indirection: the vault is consulted
  first, falling through to the ADR-0041 A2 environment lookup on a miss. The
  admin-guarded HTTP surface (`GET`/`PUT`/`DELETE /api/v1/secrets`) takes secrets in
  and lists names + metadata but **never hands a value back**. It is entirely a
  side-effect-phase concern: no new value type, no `applyToState` change, and the
  event log/WAL/variables still never see a secret (I6). The vault is **on by
  default with a generated key** (ADR-0070): an operator `ATLAS_VAULT_KEY` /
  `_FILE` wins and is never persisted; absent one, Atlas generates a 32-byte key at
  `<data-dir>/vault.key` (`0600`) and logs how to harden it; `--vault=false`
  disables it entirely — one flag, three postures. Follow-ups: key rotation/re-seal
  tooling via `keyId`, a KMS/envelope (A4) backend, extending the vault to the DMN
  resolver and other `ATLAS_*_TOKEN` references, and a Console Organization →
  Secrets panel over the CRUD endpoints.
- ✅ **A file a process receives is a document, not a variable**
  ([ADR-0543](docs/adr/0543-a-file-is-a-document-not-a-variable.md),
  [plan](docs/planning/documents-instead-of-variables.md)). ✅ A document store (local by
  default, S3 selectable), upload/download routes with per-document access, binding to the
  instance a reference enters, a sweep for unused uploads and released documents, the Tasks
  app uploading files as documents, Operations and the replay showing a reference as a link,
  and the CSV import reading a referenced file; Worker Instances reading documents under
  their job's lease, S3 and mail Workers moving documents, MCP tools, and personal documents
  enciphered under the data subject's key. 🔲 Quality checks over files of many thousands of
  rows, whose parsed result does not fit one variable.
- 🔲 Later: a polished "workbench" experience on top.

## Milestone P — Panorama architecture & live landscape ✅

A parallel track alongside Milestone S: turn Panorama from a placeholder into a
standards-based architecture workspace that relates declared ArchiMate 3.2 models
to current Atlas resources without mixing runtime observations into the model.

All six slices below have shipped, which is what this marker says and no more: the
milestone's scope is done, not Panorama. What that scope deliberately left out is
recorded in the slices themselves rather than as an open box here. See
[ADR-0189: Panorama architecture modeling and live operational overlays](docs/adr/0189-panorama-architecture-modeling-and-live-overlays.md)
for the drawn model, its bindings, and the observation projection, and
[ADR-0211](docs/adr/0211-panorama-derived-landscape-mesh.md)
for the derived whole-instance mesh above them.

- ✅ **P1 — Architecture model:** add application-owned Panorama artifacts in a
  design-time sidecar store; import, validate, preserve, and export Open Group
  ArchiMate Model Exchange XML; keep reusable elements/relationships separate from
  their views; use optimistic revisions, bounded XML parsing, backup/restore, and
  interoperability fixtures.
- ✅ **P2 — ArchiMate editor:** ship a separate, reproducibly vendored
  `diagram-js` bundle with an Atlas-owned ArchiMate palette, semantic connection
  rules, property panel, multi-view canvas, undo/redo, save/reload, and browser E2E
  coverage. Start with Capability, Business Process, the core Application layer,
  and the Technology elements needed to model artifacts, nodes, services, and
  networks; state the supported subset explicitly. The read-only, multi-view
  `diagram-js` canvas, ArchiMate renderer, selection properties, and zoom/pan
  controls are complete. Authoring ships in stages:
  **a)** arranging a view — moving and resizing the shapes already on it, undo and
  redo over those edits, and a save that writes the new geometry back. Complete.
  The document is *spliced*, never re-serialised: §2 requires that
  unsupported-but-standard content round-trips without loss, so the server writes
  four numbers per moved shape and reads nothing else. That is also why the browser
  does not write it — `XMLSerializer` normalises, so serialising the parsed copy
  would quietly rewrite somebody's model every time a box was nudged. The canvas
  sends what it knows, which is a list of moved shapes. An explicit rules provider
  permits exactly those two edits and refuses the rest, because a canvas offering an
  operation that cannot yet be saved is worse than one that never offered it; and
  **b)** creating elements and relationships from a stated subset, with ArchiMate's
  semantic connection rules. Complete. The subset is *one* table: the canvas has to
  refuse a connection while it is being dragged and the server has to refuse it on
  write, so the table is served to the browser rather than duplicated in it — a
  palette or a menu offering what the write path rejects is a promise the server
  breaks. The rules are predicates over the standard's own layer and aspect rather
  than a matrix of type pairs, so a reader can check them against ArchiMate by
  reading them. Refusals are told apart: *out of subset* is this build's limit,
  *not in ArchiMate* is a fact about the notation, and the message teaches the rule
  rather than only refusing. The canvas creates nothing locally — the server writes
  the element or relationship and the view is re-read, so there is never a shape on
  screen the document does not have.
- ✅ **P2.5 — Landscape mesh:** derive a whole-instance graph from resources
  Atlas already holds — process applications, deployed processes, call activities,
  workers, Worker Types, releases, deployment targets, DMN decisions — so
  Panorama is useful before anyone models anything, and treat the ArchiMate model as
  an annotation over it rather than its source. Compute the graph per requesting
  principal against the existing sharing scopes, and where a scope cuts a path,
  render an explicit restricted placeholder instead of dropping the edge. Search,
  filter, and dependency/impact analysis are acceptance criteria, not follow-ups; so
  is a measured node/edge budget, with `api/layout` as the fallback if browser layout
  falls short of it. Panorama owns the landscape and application altitudes only —
  process and instance drilldown links into the existing Operations overlay and token
  replay and must not reimplement them. Ships in three stages:
  **a)** the derived mesh, which depends on neither P3 nor P4;
  **b)** the model overlay — modeled-but-absent and present-but-unmodeled in both
  directions — plus the read-only C4 projection with its versioned mapping and
  reported loss, both of which need P3 bindings; and
  **c)** severity on the mesh, aggregating P4's seven observation states into three
  classes for zoom-out without replacing them, keeping unreachable and stale out of
  critical and always attributing a worst-of parent to the descendant that caused it.
  All three stages are complete. Stage **c** ships the mapping, the worst-of
  aggregation with attribution, and the two states this engine can already observe
  about itself without asking anything outside it — parked work on a process and a
  worker that cannot serve work. **unreachable** and **stale** were unavailable on
  the mesh for as long as it contacted nothing; it draws **deployment targets** now,
  asked off the run loop through the same cache and the same rules the observation
  projection uses, so a peer that stops answering is a node on the landscape with a
  finding on it rather than a gap nobody can see. What a payload declares
  unproducible is therefore derived from what that response actually drew: a
  landscape with no peer on it still declares both, and names the deployment target
  that would change it, rather than letting an unwatched instance render as
  uniformly healthy. No edge is derived to a target — a promotion is an act, not a
  stored relationship, and this server does not record which of its applications is
  running over there — so it sits beside the landscape rather than in it, which is
  what it is. The landscape is **exportable** as SVG or PNG, and by ADR-0211 §10
  there is only one class of it: nothing on this picture was drawn and every node
  carries a state, so every export is a live export and none of them is a safe
  "structure only" variant. Redaction is inherited rather than re-applied — the file
  is the picture the server already built for this principal, serialized in the
  browser — and in exchange the artifact has to stand alone: the server's
  observation time and the source instance, which landscape this is and how much of
  it was drawn, what is hidden by the reader's access, and which states this build
  cannot produce at all are all rendered *into* the image, beside the same key the
  canvas uses. A file has no legend beside it, and an undated "all green" picture is
  believed long after it stopped being true. **Impact analysis answers more than
  "how many":** the radius is broken down by severity class — stated as triage and
  never as cause, since a dependent's state is its own — the nodes in it are named
  worst-first with direct told apart from transitive, and the walk runs from *every*
  node so the landscape can be asked where the risk is with nothing selected. What
  is deliberately absent is "is this the only way": every derived edge names exactly
  one resolved provider, so that distinction would be a label with one answer, and a
  label that never varies teaches a reader it exists when it does not.
  **The landscape can also be read in ArchiMate 3.2's or C4's vocabulary** — a
  read-only projection under ADR-0211 §8's four constraints, extended there from a
  projection of a model to one of the derived landscape: nothing becomes authorable,
  the mapping is one versioned table per notation, a kind the notation has no element
  for keeps its derived shape rather than being dressed as one, and the loss is
  listed beside the picture *and* inside the export. What travels with every
  projected file is the sentence that makes it honest — Atlas's own resources in
  somebody else's vocabulary, and nothing here was modelled. The ArchiMate half is
  also a **document**: `GET /api/v1/panorama/mesh/archimate` generates an Open
  Exchange model from the same derived landscape, filtered for the same principal —
  structure only, so it stays a model export in §10's sense rather than a live one;
  carrying ADR-0189 §4's own binding keys, so importing it back into Panorama arrives
  with the bindings already resolving; deterministic, so it can be committed and
  diffed; and opening with the sentence that it was generated and not drawn. The
  mapping behind all of it is served from the server rather than duplicated in the
  browser, because three surfaces now read it and copies drift.
- ✅ **P3 — Atlas bindings:** carry non-secret, namespaced binding properties from
  ArchiMate elements to Atlas process applications, BPMN process ids,
  workers and job types, releases, local runtimes, and deployment targets. Preserve
  the distinction between an ArchiMate Application Component and an Atlas process
  application, including many-to-many mappings. The `atlas.*` key contract,
  extraction, validation, a writer that edits the document in place rather than
  reserialising it, per-principal resolution, the three HTTP routes and the binding
  panel in the model viewer are complete; a runtime id resolves against this
  server's own node descriptor (P4a); and a job type resolves against the
  engine-wide job-type table (ADR-0007). That last one closed a gap whose stated
  reason was wrong rather than provisional: this line used to say a job type is
  authored in a model rather than registered as a resource, and the engine has kept
  a table of them since a job's index on disk had to mean the same thing to every
  definition — the Workers view has listed the whole table for as long as it has
  existed. So every binding kind now resolves, and an id nothing here has is
  **missing**, which is a finding a model can act on, rather than **unsupported**,
  which was an admission that the resolver never looked. The *observation* of a job
  type is a separate question and deliberately still unanswered: a job type is a
  kind of work rather than a thing that can be well or unwell, and what "healthy"
  would mean for one — where no worker having polled this run is not evidence that
  none exists — is a mapping nobody has chosen. The observation document therefore
  reports "nothing on this server observes atlas.jobType", which is true.
- ✅ **P4 — Live Panorama:** add a stable, authenticated Atlas node descriptor and
  a separate observation projection for readiness, health, version, deployments,
  instances, jobs, and incidents. Resolve remote target status server-side with
  bounded concurrency/timeouts and honest healthy/degraded/not-ready/unreachable/
  stale/unbound states; show status as borders and badges without overwriting
  ArchiMate layer colors. Ships in stages:
  **a)** the node descriptor — a runtime id minted once and persisted, an
  operator-owned name, environment and labels, build and partition facts, and a
  feature list derived from the routes actually mounted, behind a least-privilege
  `status` token scope. Complete; it also makes `atlas.runtimeId` resolve instead
  of reporting unsupported (P3);
  **b)** the local observation projection: a model's Atlas bindings resolved into
  what this server currently sees of them — applications, processes, workers, this
  runtime, and the desired-versus-observed comparison of a release against what is
  deployed — each observation naming its source, state and `observedAt`, and the
  document declaring what it cannot produce. Complete. It does **not** make *stale*
  producible, and an earlier line here said it would: every fact is read while the
  request is served, so nothing in it has a freshness contract to exceed. Staleness
  and unreachability are both properties of a source outside this process, and both
  arrive with (c);
  **c)** remote node descriptors through deployment-target bindings, resolved
  server-side off the run loop with bounded concurrency, a deadline, a
  response-size limit, TLS verified by the same client the promotion path uses,
  and per-target error isolation. Complete. It is what first makes **unreachable**
  and **stale** producible, and keeps them apart: unreachable is *nothing is
  known*, stale is *something is known and may be wrong*. The observation document
  therefore declares nothing unavailable; the landscape mesh still declares those
  two, because it draws no deployment targets and so contacts nothing. A peer that
  answers also identifies its runtime, so a model binding another node's
  `atlas.runtimeId` observes it too. The landscape mesh reaches peers now as well:
  it draws deployment targets, so those two states are producible there too, and
  what the payload declares unproducible is derived from what each response actually
  drew rather than fixed for the build; and
  **d)** observations on the ArchiMate canvas as borders and badges with a text
  legend, layer colors intact. Complete: an element's worst finding is drawn as a
  border *around* it and a badge beside it, never as a fill — a layer colour says
  what kind of element it is, and overwriting it with health would destroy one
  meaning to show another. "Observed and fine" carries a quiet dot rather than
  nothing, so it stays distinguishable from "not observed at all"; an element that
  binds nothing carries no mark, because most elements of a young model are unbound
  and a badge on each would make the diagram a wall of marks. The legend lists only
  the classes on that diagram and states what an unmarked element means.
- ✅ **P5 — Landscape intelligence:** compare desired and observed deployments
  over time and optionally query Prometheus/OpenSearch for historical context.
  Dependency/impact analysis and discovered-but-unmodeled resources move forward
  into P2.5, which derives the edges they need. P4 unblocked the two observation
  states P2.5c had declared unavailable (unreachable, stale), and the landscape now
  produces them itself by drawing deployment targets. Panorama remains a
  correlation surface, not a time-series or log database. Ships in stages:
  **a)** the drift journal — what has been seen to change, and when. Complete. The
  constraint above is the whole design: a store of samples is exactly what "not a
  time-series database" forbids, so none is kept. What is kept are **transitions**.
  A hundred identical readings produce nothing; one release going stale produces
  one entry, with both states, the reason, and the moment it was noticed. A
  finding therefore carries its own age — "degraded" and "degraded since nine this
  morning" are different findings, and the second is the one somebody acts on. It
  is recorded when somebody reads the observations rather than by a sweeper,
  because nothing polls; it is runtime state that a restart empties, never written
  to the log (I4/I6); and it is bounded per model and across models. All three of
  those are *published* with every answer rather than documented here, because
  without them "nothing changed" and "nobody looked" read alike; and
  **b)** the adapters for historical context — the stores where continuous history
  actually belongs, which is why (a) does not pretend to it. They *query* those
  stores and keep nothing: ADR-0189 rejected copying remote metrics and logs into a
  Panorama database by name, and a cache of somebody else's history is that database
  with a shorter retention and no owner. Ships in two:
  **b-i)** the event-log adapter, over the OpenSearch index Atlas already exports to
  (ADR-0114). Complete. It answers about a process and about the application whose
  processes those are, because every exported record carries its definition key —
  and it answers about nothing else, because the log stores a job's type as an
  interned index and names no node. Each of those is reported as its own state
  rather than as an absence of data: a source's answer is one of six —
  not-configured, unidentifiable, unreachable, refused, empty, available — and only
  *empty* is a statement about the architecture rather than about the lookup. Every
  source answers for every bound value, including the ones it cannot help with, so
  the metrics store already says what it is before its adapter exists. Scoped to one
  element and to an allowlist of windows, because each bound value costs a query
  against a system that did not agree to be browsed; and
  **b-ii)** the metrics adapter, over a Prometheus-compatible store. Complete. It
  answers about a *node* through the runtime and deployment-target bindings and
  never about one process, because ADR-0142 forbids labelling a metric by anything
  the data can invent — which is why (b-i) did not wait for it. A node is
  identified the only way a metrics store knows one, by the scrape target its
  series came from: derived from a deployment target's base URL, and for this
  server configured with `--metrics-instance`, because how this process appears in
  somebody's Prometheus is their scrape configuration and guessing it would answer
  about a different process while looking exactly like an answer about this one.
  Counters are asked with `increase()` so a bucket is a count and the window total
  is their sum; the queue-depth gauge is asked with `max_over_time()` and its total
  is the peak, because adding two readings of a queue depth measures nothing.

**After the six slices** — the estate and the run graph, outside the milestone's marker:
- ✅ **One estate, several nodes** ([ADR-0402](docs/adr/0402-one-estate-several-nodes.md)):
  every node keeps deriving its own subgraph and the reader's node stitches them into one
  starmap; no node is the master and nothing new is stored.
- ✅ **A peer credential carries its reach**
  ([ADR-0410](docs/adr/0410-a-peer-credential-carries-the-reach-a-membership-cannot-give-it.md)):
  an API token carries, beside its scope, the subjects it may see, applied by the same
  per-item filter a person's membership uses.
- 🚧 **Taken edges**
  ([ADR-0400](docs/adr/0400-an-edge-that-was-taken-is-not-an-edge-that-was-declared.md)):
  a derived edge carries how often it was traversed and the window that was counted; the
  drift axis — taken but not declared — is not built.
- 🚧 **The run graph** ([ADR-0404](docs/adr/0404-the-whole-graph-can-be-walked.md)): a
  rebuildable in-memory projection of the whole graph (`rungraph/`), named apart from the
  starmap and with a stated scope; the record is partly built.
- 🔲 **One graph model, several projections**
  ([ADR-0420](docs/adr/0420-one-graph-model-several-projections.md), accepted 2026-12-08 as the knowledge engine's read model; not started).

## Milestone A — Modeler & authoring experience 🚧

A parallel track alongside Milestone S: bring the Modeler's *authoring* surface up
to what a real BPMN "Implement" workspace offers, captured feature-by-feature from
a reference modeler and translated into Atlas decisions. Every item respects the
buildless, self-contained UI rule ([ADR-0012](docs/adr/0012-web-ui-app-shell.md))
and the compiler gate ([ADR-0013](docs/adr/0013-embed-bpmn-js-modeler.md)) — the
panel only ever authors what the engine actually runs. Most of the records below have
been decided and built since this track was opened; the markers say which.

**Properties panel** ([ADR-0025](docs/adr/0025-full-properties-panel.md)) — extend
the hand-written Details panel one vertical slice at a time:
- ✅ General: element id, name.
- ✅ Documentation: `<bpmn:documentation>` — a Documentation field beside every
  element's name and id, on the process, each pool and the process it executes, and
  the collaboration itself. The compiler carries it as metadata but never acts on it
  ([ADR-0025](docs/adr/0025-full-properties-panel.md) amended), so the Tasks app can
  show a **user task's** documentation to the assignee as the work instruction.
- ✅ Input/output variable mappings (`zeebe:ioMapping`) — the properties-panel
  editor (input/output lists on service, script, and user tasks) landed with the
  Milestone 1 variable subsystem ([ADR-0068](docs/adr/0068-task-io-variable-mappings.md)).
- 🔲 Execution listeners (`zeebe:executionListeners`) mapped to engine hooks.
- 🔲 Extension properties (`zeebe:properties`) — generic name/value pairs, stored
  and round-tripped even when Atlas assigns them no meaning.
- 🔲 Example data — editor-only mock data used by Play mode, never by the runtime.

**Validation & problems** ([ADR-0026](docs/adr/0026-problems-panel-and-versioned-validation.md)):
- ✅ A `POST /api/v1/validate` dry-run compile (no register, no version, no run)
  returning structured problems (element ref, severity, rule, message).
- ✅ A Problems panel that calls it debounced on edit, links each problem to its
  element, and shows a version selector ("check problems against Atlas <version>").

**Element & connector templates** ([ADR-0027](docs/adr/0027-element-templates.md)):
- 🚧 Adopt the bpmn.io element-templates JSON schema; a server-served catalog. The Repository serves and installs templates (`api/repository.go`, ADR-0081, ADR-0300); nothing applies one yet (below, [ADR-0212](docs/adr/0212-element-template-applier.md)).
- 🔲 "Template → Select" applies a template's bound properties through the
  ADR-0025 write path, rendering only the template's declared fields.

**Human tasks & forms** ([ADR-0028](docs/adr/0028-forms-and-the-tasks-app.md)):
- ✅ `<bpmn:userTask>` that parks a token and creates an activatable human task
  via the existing job/task lifecycle (ADR-0007).
- ✅ Form model (adopt the bpmn.io form-js schema) + a server-side form store.
- ✅ The **Tasks** app (reserved in ADR-0012) as the human "worker": task inbox,
  form rendering, submit-completes-task.
- ✅ Form binding + a **Test** tab that previews a form against example data.
- ✅ Assignee and candidate groups as **FEEL expressions**, evaluated at activation and
  frozen ([ADR-0318](docs/adr/0318-user-task-assignment-expressions.md)).
- ✅ **Task folders** in the Tasks app: saved filters stored as structured rules and
  generated into FEEL, evaluated on the server off the run loop
  ([ADR-0268](docs/adr/0268-task-folders-are-saved-filters.md)).
- ✅ The Tasks app's **Start** list grouped by application, with a filter and favourites
  kept per person on the server; the process listing names each row's application where
  the caller may see it
  ([ADR-0466](docs/adr/0466-start-view-groups-and-favourites.md)).
- ✅ **Remote data sources in task forms**: a select whose options source is a remote data
  source (an `atlasDataSource` block)
  searches a directory through the Worker the stored form names — Microsoft Entra ID users
  first — and submits only the chosen object id. One bounded page per request, filters
  bound to another field or fixed, a sealed cursor for the next page, a per-person rate
  limit, and a check of the value before the task completes. The search is a **worker
  query**, the protocol's non-durable message kind beside the job, so nothing about it
  reaches the log; a Worker's editors open it with **Forms may search**. The form editor
  configures it under the select's own Options source, without JSON, and previews it with
  made-up people ([ADR-0473](docs/adr/0473-form-remote-data-sources.md), amended).
- ✅ **Options from a decision**: a select, radio group, checklist or tag list names a
  deployed decision — typically a DMN boxed list its owners keep in the decision editor,
  which now edits lists — whose inputs are bound to other fields of the form or fixed, so
  a choice decides what the next field offers (a group, then its members); the newest
  version answers when the form is shown and as the choice changes, and the submitted
  value is checked against the list its own choices give before a task completes or a
  public form starts or continues an instance
  ([ADR-0511](docs/adr/0511-form-options-from-a-decision.md)).
- 🔲 Forms that name a decision counted in its deletion impact check, and inputs bound to
  a process variable directly.
- 🔲 A tag list whose options come from a remote data source: several entries, and a
  submission check over a list of ids.
- 🔲 Further remote data sources: Entra groups and administrative units, a `$search` mode
  for word matching, and departments discovered rather than configured — each needs a
  provider row and a query handler in its Worker Type.

**Publication** ([ADR-0029](docs/adr/0029-public-process-start-links.md)):
- ✅ Opt-in, revocable public start links: a scoped, unauthenticated
  `POST /public/forms/{token}/start` bound to one process + start form, reusing the
  single-writer start path, rate-limited, checked against its form, and embeddable
  cross-origin ([ADR-0186](docs/adr/0186-embed-public-forms-cross-origin.md)).
- ✅ A user task answered through the link a mail carries: `atlas:answeredBy="link"` on
  the task, `answerTask` on the mail task that sends `answerLink`; a static page at
  `/public/answer` shows the task's form and completes it, a signed token in the
  fragment opens that one open task, and opening the link answers nothing
  ([ADR-0523](docs/adr/0523-user-task-answered-by-link.md)).

**Play mode** ([ADR-0030](docs/adr/0030-play-mode-simulation.md)):
- ✅ An ephemeral engine sandbox: the real compiler + processor over an in-memory,
  non-durable partition seeded from the draft, external effects mocked, driven
  from the Modeler and overlaid with the existing runtime overlay. No JS token
  simulator — identical semantics to production by construction.

**Playground** — a third Modeler tab beside Design and Implement
([ADR-0215](docs/adr/0215-modeler-playground.md)), building on
the Play-mode sandbox above and extending it from "step one instance" to "run a
dataset of up to 50 000 cases":
- ✅ **Sandbox session**: a sandbox over a draft *or* a deployed version — own
  partition (from a reserved range), own single-writer goroutine, non-durable log,
  virtual clock — driven as a session (free-run, pause, step, resume, TTL, owned by
  the principal that opened it) rather than inside one request.
  [`playground/`](playground/), [`api/playground/`](api/playground/).
- ✅ **Laid out as three columns and a strip**: what decides the run on the left,
  what it did on the right, and the cases themselves in a band under the diagram —
  read a page at a time from the paging endpoint, so the strip costs the same on the
  fifty-thousandth case as on the fiftieth. The editor body is a grid for this, so
  `#canvas` keeps its place in the DOM and is only placed differently; the palette
  and context pad are hidden as they are in the token simulation, because the
  sandbox runs the model as it stood when it started.
- ✅ **Interactive play**: a third Modeler tab beside Design and Implement, with two
  ways of driving one sandbox. **Step**: start a case with start variables, step one
  occurrence at a time or run it to rest, jump the clock, and answer the jobs waiting
  for a person yourself — the run drawn onto the canvas in the runtime view's own
  markers. **Batch**: a dataset, an arrival profile, a live progress bar, and the
  report. Pools are configured against the tasks the author drew, read off the canvas
  rather than retyped. [`api/web/playground.js`](api/web/playground.js).
- ✅ **Data in**, three ways: a case list typed into the panel, a CSV uploaded and
  parsed by the ADR-0084/0139 row parsing against the file's own header, or the
  dataset **described** instead of listed — a count plus, per start variable, how it
  is drawn (a number in a range, a weighted choice, a boolean with a probability, a
  constant, a sequence numbering the cases, a date in a window around the run's
  start). Twenty lines produce three hundred cases, drawn from the run's seed and the
  case's position so the same description always produces the same dataset — and,
  unlike an uploaded file, one a scenario can store. The panel previews the first
  rows, which are the run's own first rows because no case's draw depends on the ones
  after it. [`playground/generate.go`](playground/generate.go).
- ✅ **Timing profile**: all at once, sequential, a fixed takt or a Poisson stream,
  each confined to business hours — realized as an arrival plan over the sandbox's
  **virtual clock**, computed up front from the seed so the stream is reproducible
  input rather than something the run improvises.
- ✅ **Stub and resource policy as run config, not model content**: per element a
  duration band, an optional result, an optional failure probability with an incident
  or a business error code — the ADR-0120 mockup vocabulary applied to an untouched
  draft — plus named **resource pools** with a capacity and a calendar. Work started
  before closing time carries on when the pool opens again, and elapsed time splits
  into queue time and work time, which is what makes a bottleneck ranking more than
  a restatement of the durations somebody typed in.
- ✅ **Analysis aggregated in one pass** (the 50 000-case ceiling rules out one
  object per case): outcome counts, the duration distribution, per-element run/wait/
  work times, per-pool seat time, longest queue and calendar utilisation, and the
  **timeline** — sixty slices of simulated time with arrivals, completions and work
  in flight, folded out of the cases' own instants in the pass the report already
  makes.
- ✅ **Four overlays, one at a time**: the diagram shaded by token counts, work time,
  queueing time or incidents, chosen over the canvas with the scale beside it — a
  shade means nothing until it is read against one. Only the counts exist for a
  sequence flow, so the other three leave the flows alone rather than colouring them
  from a different quantity; and only for the counts does zero get its own shade,
  because only there does it mean "never reached" rather than "none here".
- ✅ **Heat map and coverage**: per-element *and* per-sequence-flow token counts,
  shaded onto the diagram, with the parts the data never reached drawn cold and
  listed by name. Element counts come from the ADR-0080 visit counters; flows have
  no counter of their own, so they are folded out of the ADR-0136 causal token
  history in a single scan (24 ms over ten thousand cases).
  [`playground/heatmap.go`](playground/heatmap.go).
- ✅ **Bottleneck ranking**: elements ordered by the time cases spent *queueing* at
  them, with work time beside it — the split is what makes it more than a
  restatement of the durations somebody typed in.
- ✅ **Results as data**: the per-case rows are read a page at a time out of the
  sandbox's own store (inputs, end event, outputs, duration, incidents), shown in
  the strip under the diagram, and downloaded whole as streamed CSV. The click from
  a case into the replay view is not there yet.
- ✅ **Expectations and a verdict**: what a run has to show — completions, incidents,
  the three duration bounds, per-element visit bounds (coverage and outcome in one
  statement), and a queue bound per pool. A verdict is what a Playground somebody
  looks at cannot give: a number on a screen needs a reader to judge it.
  [`playground/expect.go`](playground/expect.go).
- ✅ **Rules, judged case by case**: a `when` that selects cases and a `then` they
  have to show, both in FEEL over the case's own variables plus the end event it
  reached and how long it took. It is the statement a run-wide bound cannot make —
  "an application under 50 000 from a grade-A customer is approved" is true of a
  *case*, and a run that holds it nine times in ten is wrong for the tenth. The
  offending cases are named and marked in the results table, the counts split into
  held / broke it / unfinished, and the outcomes join the verdict as checks so one
  thing decides whether a build goes red.
  [`playground/rules.go`](playground/rules.go).
- ✅ **Saved scenarios**: stored against the diagram as literally the three requests
  that make a run — open a session, start the batch, judge the report — so nothing
  has to be kept in step with the endpoints, because it *is* them. The seed the
  sandbox used is pinned into the stored request, which is what makes re-running one
  give the same figures. [`api/playgroundscenarios.go`](api/playgroundscenarios.go).
- ✅ **Baseline and comparison**: a run kept as the scenario's baseline, and the next
  one set beside it — per-element waiting, queues, durations and outcomes, each with
  the direction that counts as good. Utilisation is shown and deliberately left
  unjudged. Kept only from a run that passed, since a failing baseline would hide the
  failure from every run after it. [`playground/compare.go`](playground/compare.go).
- ✅ **Runnable from CI**: `atlas playground --scenario <id>` replays the scenario's
  own requests against a running Atlas, prints every check, and leaves exit status 3
  on a missed expectation — distinct from a generic failure, so a build can tell "the
  process no longer holds up" from "the server was unreachable". `--compare` and
  `--keep-baseline` do the same against the stored baseline; `--file` runs one from a
  JSON file being reviewed in a pull request.
  [`cmd/atlas/playgroundrun.go`](cmd/atlas/playgroundrun.go).
- ✅ **A results row opens its case**: the diagram drops the run's aggregate and
  draws that one case's path, numbered in the order it went through — the step number
  is what makes it a replay rather than a second heat map, and an element a case
  looped through carries every step it was. An unfinished case is drawn standing
  where it stopped. It reads rather than drives: Step's controls act on the whole
  sandbox, and offering them over a finished run would invite stepping it.
- ✅ **Nothing left open from ADR-0215.** Saving a scenario from a CSV-driven run stays impossible
  on purpose — its rows are parsed on the server, so the browser has nothing to store
  — and the described dataset is the answer to what that was wanted for.
- 🔲 A rule that demands the cases it speaks about: `minMatched`, the fewest cases its
  `when` has to select, and the variables it reads that no case carried
  ([ADR-0424](docs/adr/0424-a-playground-rule-can-demand-the-cases-it-speaks-about.md),
  proposed).
- ✅ **Decisions are evaluated in the sandbox.** A business rule task used to be answered by
  the default stub, so its decision never ran. Now it runs the way production's DMN worker
  runs it, against the server's deployed decisions:
  - a fixed version is resolved as a deploy resolves it;
  - a decision that is not there is an incident;
  - a stub named for the task still wins.

  [`playground/decisions.go`](playground/decisions.go), the prerequisite of
  [ADR-0501](docs/adr/0501-playground-data-run.md).
- 🔲 **A data run**: a CSV or XLSX file of any length, checked row by row in a sequence of
  throwaway sandboxes and handed back with each row's state, end event and corrections
  ([ADR-0501](docs/adr/0501-playground-data-run.md), proposed).
- 🔲 **Data from history and from the model** ([ADR-0500](docs/adr/0500-playground-data-from-history-and-model.md),
  proposed):
  - a dataset description profiled from finished instances;
  - a report of the flows no case reached;
  - edge cases proposed by the agent Worker and checked by running them;
  - a one-shot trial, offered over MCP, so an agent can run what it wrote without
    deploying it.

**Working on a diagram:**
- ✅ **Token simulation** in the Design view: a client-side walkthrough of the control
  flow, a hand-written bpmn-js module
  ([ADR-0078](docs/adr/0078-design-view-token-simulation.md)).
- ✅ **Live co-editing**: several authors in one session on a draft, with presence and a
  lock per element, reachable from MCP as well
  ([ADR-0140](docs/adr/0140-live-collaborative-modeling-sessions.md)).
- ✅ **Adjusting a deployed diagram** without redeploying it: only the diagram blocks are
  replaced, every other byte of the stored model is kept
  ([ADR-0251](docs/adr/0251-adjust-a-deployed-diagram.md)).
- ✅ **What an element was handed**, on the replayed diagram: the evaluated inputs and
  outputs of a task, read from the log, with nothing new persisted
  ([ADR-0161](docs/adr/0161-element-io-on-the-diagram.md)).
- ✅ **Into a call activity**: double-clicking its "+" opens the process it calls, on
  every surface that draws one, with a hover cue
  ([ADR-0245](docs/adr/0245-call-activity-drilldown.md)).
- ✅ **Into a step's form and back**: **Open form** and **＋ New form** under the form
  picker of a start event, a user task and a repair form save the diagram, open the form
  editor with a way back, file a new form under the process's application, and link a
  form created or renamed on the way when the author returns ([ADR-0465](docs/adr/0465-form-doors.md)). The canvas has the same door:
  **Open form** in the context pad, and in the Implement view a form mark that is a link.

**Version history** ([ADR-0031](docs/adr/0031-diagram-version-history.md)):
- 🔲 A **Versions** control: explicit named checkpoints (immutable snapshots)
  beside the overwrite-in-place draft (ADR-0021) — history without autosave spam,
  distinct from deployment versions. Browse, label, restore.

**In-Modeler AI copilot** ([ADR-0032](docs/adr/0032-modeler-ai-copilot.md)):
- 🚧 Extend the MCP/HTTP surface (ADR-0016) with model-authoring tools (return
  XML, validate candidate XML, accept generated XML into a draft). The draft tools
  exist; a validation tool does not.
- 🔲 A copilot panel over a user-configured agent endpoint that drops generated
  models into a reviewable draft — no LLM or provider SDK in the binary, every
  result passes the compiler + Problems gate before deploy.
- ✅ The **seam** this needs is delivered, for forms first
  ([ADR-0260](docs/adr/0260-ai-form-generation.md)): a design-time
  authoring call to the agent Worker an operator already configured (ADR-0255), whose
  result is an unsaved draft. The copilot is the same shape with a diagram where the
  form is — and ADR-0032's "a user-configured agent endpoint" is now answered by the
  Console record rather than by a second place to put a key.
- ✅ **Forms written by the AI Worker** ([ADR-0260](docs/adr/0260-ai-form-generation.md)):
  the same Worker an operator configured for the runtime also writes forms at **design time**.
  **"Create a new form" on a user task or a start event carries that step into the editor**, which
  opens with the generator already on it — pressing that link was the author saying what the form is
  for, so the dialog does not ask again (a repair form's link stays plain: a different kind of form).
  The form editor's **✨ Generate** button asks for a brief in prose and, optionally, the process the
  form belongs to and the step it is for — and the process's *own words* do the rest of the talking:
  its documentation, each step's `<bpmn:documentation>`, the sequence-flow conditions, and the
  variable names its mappings and data objects already use, read tolerantly from the **draft** the
  author is looking at (or the deployed version) rather than from a compile. Regenerating over an
  open form is a refinement, not a fresh start. **Nothing is stored**: what comes back opens unsaved
  in the editor, under the id the editor was already holding, and the author reads it and saves it
  through the ordinary path — ADR-0032's stance about generated diagrams, applied to forms. One
  configuration and one credential for runtime and authoring alike (ADR-0255), no key in the browser,
  and the call runs on the request's own goroutine, never on the run loop: it is authoring, not a
  service task, so ADR-0164 is untouched. What comes back is gated before it is shown — form-js's
  one root type, a curated component vocabulary (an `iframe` is refused **by name**, not dropped),
  a unique key on every input, and a bound on the document — and an answer that is not a form is a
  422 with the reason rather than a broken editor.
- ✅ **The FEEL assistant** ([ADR-0445](docs/adr/0445-feel-assistant.md)): a
  conversation with the same AI Worker that writes a **FEEL expression**, opened from anywhere with
  **Ctrl/⌘+Shift+E**, the spark in the top bar, a **mini spark on every FEEL field** of the Modeler,
  or a spark beside a focused output cell, literal expression or input expression in the DMN editor.
  **Every answer is run before anybody reads it**: compiled, its calls refused as a deploy refuses
  them (ADR-0388), evaluated against the example the model gave and held against the result it
  claimed — and an answer that fails goes back to the model with the engine's own words, at most
  twice, so a small free model behind OpenRouter is usable. The prompt's function list is the
  engine's registry and every rule it teaches is a tested expression. Beside the chat: a FEEL editor,
  a test pane, Copy, and **Apply to the field it was opened from** (an fx field keeps its `=`; a
  decision table's input cell, which takes a unary test, is not written to), a **history** of the
  last thirty expressions and **favourites**, kept in the browser. Nothing is stored on the server.

**Canvas polish** (bpmn-js affordances; mostly no ADR needed, toolkit features):
- 🚧 Minimap, align/distribute, element color/appearance: align and distribute are on the bpmn-js context menu; a minimap and element colour are not built.
- 🔲 Element comments / annotations.
- 🚧 Projects/folders to organize diagrams (draft/deployment listing grows a tree): projects exist ([ADR-0034](docs/adr/0034-projects-and-artifacts.md), [ADR-0128](docs/adr/0128-process-applications.md)); nested folders do not.
- ✅ **Copying an application on the same server**
  ([ADR-0571](docs/adr/0571-application-copy.md)):
  `POST /api/v1/applications/{id}/copy`, `atlas_copy_application` and *Copy application…* create
  an independent copy — processes and forms under suffixed ids with their references rewritten,
  decision references pointing at the same models.
- ✅ **Deleting an application with everything it owns**
  ([ADR-0468](docs/adr/0468-deleting-an-application-with-its-contents.md)):
  the delete dialog offers to keep the contents (Not assigned) or to remove every deployed version
  with its running instances, the decision deployments, drafts, forms, references, models and
  scenarios, after a preview of what goes and what outside the application stops working
  (`?purge=true`, `GET .../deletion-preview`). A single version can be deleted with `?force=true`
  over running instances and the ADR-0427 guard, and a refused delete shows the server's reason.
- ✅ **The editor says which version it shows** ([ADR-0452](docs/adr/0452-modeler-shows-its-version.md)):
  a chip beside the breadcrumbs names the open record — the draft, or version N of M — and how it
  stands against the other (`Draft = v7`, `Draft · v7 + changes`, `Draft ≠ v7` when a newer
  deployed version differs from the draft), with who created and who last changed each. A draft
  records who saved it, and `GET /api/v1/drafts/{id}/comparison` (MCP `atlas_compare_draft`)
  compares it with a deployed version, ignoring the diagram. Deploy from a draft or a new diagram
  saves it first, so the draft stays what runs; a version opened read-only is deployed without
  touching the draft, and the Deploy panel says so.
- ✅ **Stepping between versions, and restoring one as the draft**
  ([ADR-0533](docs/adr/0533-modeler-walks-and-restores-versions.md)):
  arrows on the version chip open the version before or after the one shown (the draft after the
  newest), and its panel lists every version. **Restore as draft** on a version warns when the draft
  holds something the newest version does not, then saves the version as the draft and opens it, so
  Deploy runs it as a new version. The restore cannot be undone; a checkpoint before it is
  [ADR-0031](docs/adr/0031-diagram-version-history.md)'s.
- ✅ **A model's source, in place** ([ADR-0457](docs/adr/0457-modeler-xml-source.md)):
  **XML source** in the process and decision editors' `⋯` menu shows the BPMN or DMN document as
  the canvas holds it, in the Modeler's code editor, and **Apply** rebuilds the canvas from a
  corrected one. A malformed document is refused with its line, an unreadable one leaves the canvas
  as it was, and an applied correction counts as an unsaved edit for leaving, saving and the live
  session. The form editor's JSON schema tab is labelled **Source**.

---

## Milestone B — Business architecture: capabilities & value streams 🚧

A parallel track: give Atlas a place for what an organisation must be able to do,
above the processes that do it. The method is the business architecture of *Enterprise
Process Orchestration* (Ruecker/Strauch, Wiley 2025) — value streams, strategic
end-to-end processes, and business capabilities as a flat, tagged list stated
independently of their implementation. Atlas holds every process and none of that, so
a deployed process can be found by its name and by nothing else: not by the capability
it realises, not by who owns that capability in the business, and not by what would
stall without it.

The whole milestone is **design-time**. It emits no events, participates in no replay,
and `applyToState` never sees it. The reasoning, the options weighed and what is
deliberately refused are in
[ADR-0305](docs/adr/0305-business-capabilities-and-value-streams.md);
the method and how to work it with Atlas as it stands are in
[`docs/architecture/business-architecture.md`](docs/architecture/business-architecture.md).

- ✅ **B0 — The method, written down.** The five levels mapped onto what Atlas has and
  has not, the conventions the method needs from a modeller whatever the registry holds
  (an application per capability, a required capability as a service task rather than a
  call activity, an end event named for its outcome), and the measurement patterns with
  the Atlas fact each one actually produces.
- ✅ **B1 — The capability record.** A new `api/capability` area service
  ([ADR-0147](docs/adr/0147-splitting-the-api-server-object.md)) over its own
  `sidecar.NewStore`, holding scope, inputs, outputs, business owner, resources,
  realisations, required capabilities, KPIs, SLAs, tags and a lifecycle state — with
  **no parent field**, because the flat list is the method rather than a preference,
  and a test asserts the absence rather than a comment describing it. The business
  owner is free text with an optional principal: the person accountable for a
  capability frequently has no account. One identity, the key, which is also the
  filename — so the map reads as `capabilities/loan-underwriting.json` and diffs like
  source; the price is that a key cannot be renamed in place, and the refusal says so.
  Registered in [`api/storeregistry.go`](api/storeregistry.go) as design-time, so the
  existing export already carries the map between installations. Exposed as MCP tools
  alongside the HTTP surface: an agent that deploys a process otherwise has no way to
  say what part of the business it is for.
- ✅ **B2 — The value stream record.** Ordered stages, each naming the capabilities
  that perform it, with the stream's own KPIs. The method's own inconsistency is
  accepted rather than engineered away: an end-to-end process spans several stages
  *and* is itself a capability, so a stage names capabilities and an end-to-end
  capability is named by every stage it spans.
- ✅ **B3 — Realisation, resolved at read time.** A capability's realisations point
  outward by portable key ([ADR-0134](docs/adr/0134-git-backed-applications.md)) in one
  of four kinds — `process`, `worker`, `system`, `manual` — because the two that are
  not Atlas resources are the normal state of a capability before the work starts.
  Everything mutable (does the application exist, is it deployed, at which version, how
  many instances are live) is resolved when the record is read and stored nowhere:
  [ADR-0189](docs/adr/0189-panorama-architecture-modeling-and-live-overlays.md) §4's
  discipline, for its reason.
- ✅ **B4 — The gap report.** The reverse direction, computed rather than stored, the
  way [ADR-0211](docs/adr/0211-panorama-derived-landscape-mesh.md) computes its overlay:
  capabilities realised by nothing (the manual work, made visible), realisations
  pointing at what no longer exists, deployed processes no capability claims, stages
  with no capability, `requires` naming no capability, one process two capabilities both
  claim, and a call activity crossing into another capability's process that the caller
  never declared. A comparison, never
  a merge — a declared dependency with no call is the normal case, since the method's
  black box is usually a REST call. It runs *on* the run loop, and only because nothing
  in it grows with the instance population: the map and the deployment registry are
  design-time size, and the running-instance count is the maintained O(1) per-definition
  counter ([ADR-0080](docs/adr/0080-runtime-aggregate-counters.md)) rather than a scan.
  [ADR-0239](docs/adr/0239-off-loop-queries.md) is the rule that makes that a check
  somebody had to pass rather than an assumption. Alongside it, a per-capability
  **coverage** read: the resolved
  realisations, what the capability depends on and what each has promised, who depends
  on it, and the value-stream stages it performs.
- ✅ **B5 — The milestone event compiles.** A **none intermediate throw event** — an
  event whose only job is to leave a trace in the engine's history — is the method's
  milestone marker, and the compiler refused it. It is now `TypeNoneThrowEvent`, a
  pass-through node like the link throw event, and its product is not its execution but
  its record: the visit counters count it, the step trail carries it in order, the
  Operations overlay lights it up. That is what makes "identity verification started" a
  readable business state where no task sits.

  A type of its own rather than a reused task or link throw, because everything that
  reads a compiled node back reads its type, and a milestone stored as a task would be
  drawn and described as one. The change also splits a state that used to be single: an
  intermediate throw event carrying a definition this compiler does not implement is now
  refused by name, so making the empty case compile did not quietly make the wrong case
  compile too ([ADR-0307](docs/adr/0307-the-milestone-event-compiles.md)).
- ✅ **B6 — Panorama meets the registry.** `atlas.capabilityKey` on an ArchiMate
  `Capability` and `atlas.valueStreamKey` on a `ValueStream`, so the drawing and the
  registry are the same architecture seen twice rather than two architectures. Each key
  is allowed on its own element and refused on the other's: both are strategy-layer
  behaviour elements binding a key from the same register, which makes them the pair a
  later edit is likeliest to treat as interchangeable and the pair where doing so would
  be least visible.

  The key travels, not an opaque id, because a capability's key *is* its identity — the
  filename on disk, not renameable in place, what an export carries — so ADR-0189 §4's
  rule points at it. The name is resolved on every read, as for every other binding.

  `ValueStream` became authorable, which it was not: the validator accepted one in a
  document it read and the palette offered no way to create one, so a model containing
  value streams could be opened and edited around but never added to. One palette line,
  because the relationship matrix is predicates over layer and aspect rather than a
  table of type pairs, and a test asserts it is treated exactly as `Capability` is
  across every relationship and partner in both directions.

  Three surfaces are deliberately untouched, each for a stated reason: the mesh overlay
  draws the runtime landscape and a capability is a different altitude; observations
  are runtime health and a capability has none; the event-log context now says in its
  own words that it can be asked about the processes realising a capability and not
  about the capability itself
  ([ADR-0308](docs/adr/0308-panorama-binds-the-capability-register.md)).
- ✅ **B7 — Measurement.** A capability's declared SLAs are now checked against what
  ran: `GET /api/v1/capabilities/{key}/measurement?windowDays=N` returns, per realising
  process, the outcome distribution and cancellation counts from the maintained
  per-element counters, the cycle time over the window, and each declared SLA's
  attainment.

  **The record's open question is answered, by measurement rather than by argument as
  it required.** The counters are flat at any volume — a thousandfold population leaves
  them in microseconds — and the instance walk is linear, costing 1.24 s over 100 000
  finished instances. So: yes, computable without the OpenSearch exporter, provided the
  readings that walk instances carry a **required** window. The exporter is an
  optimisation for unbounded historical analysis, not a prerequisite
  ([`benchmarks/results/measurement-381825f.md`](benchmarks/results/measurement-381825f.md)).

  Two findings changed the shape of the slice. Per-phase duration went in as the
  candidate for omission, on the reasoning that its cost scales with process length; a
  second benchmark axis refuted that — the ratio is a constant near 2× and *falls* as
  processes grow — so it is not dropped for cost. It is out of the response for a
  different reason: a phase is a span between two points a reader names, and the
  register has no field naming them. And the response mixes two kinds of number on
  purpose, all-time counters and windowed walks, so every figure says which basis it
  rests on in the body itself.

  A declared figure Atlas cannot compute stays visible as a declaration: an SLA is
  measured only where it carries the new optional `thresholdSeconds`, and every KPI is
  listed as not measured with the reason, because guessing which recorded figure a goal
  in the business's words refers to would put a number somebody acts on under a name
  nobody authored. This is the one read in the area that runs off the run loop
  ([ADR-0239](docs/adr/0239-off-loop-queries.md))
  ([ADR-0309](docs/adr/0309-measuring-a-capability.md)).
- ✅ **B8 — The Console surface.** A capability list that is worth opening: filter by
  tag, sort by realisation state, and the gap report as the landing view rather than a
  report somebody has to find. German first ([ADR-0267](docs/adr/0267-console-speaks-german-first.md)).
  Built under Panorama → Capabilities and Value streams (`api/web/capabilities.js`): the
  gap report grouped by kind and never ranked, the shared table with "nothing realizes
  it" and "due for confirmation" as one click each, a capability's page with its
  realizations, measurement over a chosen window, requirements and stages, and the
  confirmation as the one write. Creating and editing records stays with the API and MCP.
- 🔲 **B9 — Document-level exchange.** One JSON document holding the whole map, and an
  import that reports what it would do before doing it: reconciled by key rather than by
  position, with a `dryRun` naming what it would add, change and leave alone. The
  installation-level half already works — both stores are design-time, so the existing
  export and restore ([ADR-0107](docs/adr/0107-backup-and-restore.md)) carry them — and
  this is the half that makes a map reviewable in a pull request and importable into a
  second server without moving everything else with it. Cheap by construction: there are
  no local ids to remap and no positional identity to preserve, so the document is the
  records as they stand. Importing *another tool's* model — ArchiMate Open Exchange, or a
  BIAN/eTOM reference model onto tags — is a separate slice again.
- ✅ **B10 — A record says when somebody last confirmed it.** Every finding the gap
  report raises today is a fact Atlas checked. The half of a capability it cannot check
  is the half anybody acts on: who owns it, what it is and is not responsible for, and
  what it has promised. Those decay silently, and a map whose realisations are green
  and whose owners left two years ago is worse than no map.
  [ADR-0304](docs/adr/0304-a-capability-says-when-it-was-last-confirmed.md)
  is the third instance in this tree of the shape ADR-0289 and
  [ADR-0293](docs/adr/0293-open-questions-in-records-expire.md) already use — a
  backward-looking date saying somebody *looked*, never a forward promise somebody
  *made* — with the one difference that forces its own record: both of those are
  build-time tests over content here, and this is runtime data in a customer's
  installation that no test will ever fail over.
  `confirmedAt` / `confirmedBy` / `confirmedWith` / `confirmationNote` on both records,
  set by an explicit confirmation and by **no** edit, because a save that refreshed the
  date would let a typo fix assert that every SLA had been re-read. No bulk confirm, for
  the same reason. `confirmedWith` is there because the confirmer is almost never the
  owner — the owner is free text precisely because they often have no account — so
  without it the map confirms itself and a reader cannot tell that from a review the
  owner sat in. Optional, and its absence is the information; neither a self-confirmation
  nor a name that differs from the recorded owner is a finding, because in a small
  installation the first is the only confirmation possible and the second would be a
  finding about spelling. The horizon is one installation setting defaulting to twelve months —
  configurable, unlike its two precedents, because the reviewers are somebody else's
  business architects rather than this repository's contributors. It surfaces as a
  ninth finding, as `?stale=true` beside `?realized=false` (the review backlog beside
  the automation one), and on the coverage read — and it never withholds a stale
  record, which would make the map least useful exactly when it needs attention.

- ✅ **B11 — Technical capability contract, first slice.** Optional, versioned
  operation-level capability claims in the existing Worker Type manifest
  ([ADR-0480](docs/adr/0480-technical-capability-contract.md)).
  This is metadata validated at admission, **not** a new integration-capability
  register or capability-based job routing. The first slice includes negative
  validation tests and legacy-manifest compatibility; built-in Worker Type
  projections, canonical semantic contracts, conformance tests and graph
  relationships are subsequent slices described in
  [the implementation plan](docs/planning/technical-capability-contract.md).
  Completed 2026-10-26 as CDA0: [PR #1343](https://github.com/pblumer/atlas/pull/1343)
  merged, ADR-0480 accepted, and the full Go checks pass on a tree that contains it.

Deliberately out of scope: business areas (Level 1) and integration capabilities
(Level 5) as record kinds of their own — the first is a tag, and the second is what a
Worker Type already is ([ADR-0203](docs/adr/0203-worker-execution-model.md)). Importing
an industry reference model (BIAN, ACORD, eTOM) maps its levels onto tags and is a
later slice; doing it inside B1 would drag the hierarchy question into the record that
exists to settle it. No approval workflow: `state` is a field somebody sets, and Atlas
is the engine an organisation would model such a workflow *in*.

---

## Milestone IAE — Identity-aware Execution 🚧

A dedicated cross-milestone [delivery programme](docs/planning/identity-aware-execution-program.md) for linked external user identities, managed Connections, delegated OAuth, enforceable per-action authorization, DMN/FEEL-backed business policy, trusted approval obligations, separation of duties and durable attribution. [ADR-0475](docs/adr/0475-identity-aware-worker-execution.md) is **Proposed / Partial**: a supervised delegated SharePoint example does **not** establish enforcement for every Worker Type or externally hosted Worker Instance.

- 🚧 **IAE0 — Architecture, threat model and decision gates.** Review ADR-0475, current code, trust boundaries, revocation, retention and compatibility before treating this as a universal security guarantee.
- 🚧 **IAE1–IAE2 — External identities, Connections and delegated OAuth.** Build on existing Atlas principals, vault and OAuth mechanics; finish secure connection ownership, token rotation and provider consent lifecycle. Existing app-only and certificate Workers remain compatible.
- 🚧 **IAE3–IAE4 — Policy decisions and enforced external execution.** Versioned fail-closed PDP, trusted PIP and an enforceable pre-effect PEP with durable action-bound decisions, lease fencing and recovery. Existing supervised SharePoint coverage is only a partial baseline; validate every supported execution mode.
- 🚧 **IAE5 — Approval obligations and separation of duties.** Bind real, distinct approving principals to the exact action and policy revision; do not trust process variables as authorization evidence. A partial foundation exists for the supervised SharePoint Worker (ADR-0475, *As built*); it is not verified against this slice's gate.
- 🚧 **IAE6 — Console, API and Operations.** Linked identities, Connection management, policy publication/simulation, worker binding, readable audit and correctly scoped visibility. Connected accounts, the Security page and the Approvals worklist exist (ADR-0475, *As built*); the evidence view is not in the Operations instance view.
- 🔲 **IAE7 — Provider-by-provider adoption.** Microsoft Mail, selected Entra/Google/Jira/REST paths only after compatibility and enforceable credential boundaries are proven; no blanket claims.
- 🔲 **IAE8 — Controlled SharePoint PoC and readiness review.** Test a real consented site and delegated user under applicable tenant policy, separately from simulated tests.

**Programme boundary:** [CDA](docs/planning/capability-driven-automation-program.md) establishes *what* technical operation a Worker supports and how an opt-in BPMN task binds it; IAE establishes *who* may perform the particular external action, *as whom* and with which durable decision evidence. **CDA7 requires IAE4 enforcement for its chosen provider, but technical conformance is never authorization.** Follow the detailed [IAE gates and evidence register](docs/planning/identity-aware-execution-program.md).

---

## Milestone CDA — Capability-driven Automation 🚧

A separate cross-milestone programme joining the existing Business Capability
register, BPMN service tasks, versioned technical operation contracts, Worker
Types, configured Workers, and identity-aware policy enforcement. Its
[delivery programme](docs/planning/capability-driven-automation-program.md)
is the status/dependency authority; the original [T0–T5 plan](docs/planning/technical-capability-contract.md)
retains the technical task detail. This track **does not reopen completed
Milestone P** or duplicate Level-5 integration capabilities in `api/capability`.
**A descriptive claim is not proof of conformance, and conformance is not authorization.**

- ✅ **CDA0 — Declarative Worker Type operation claims (T0 / B11).**
  [PR #1343](https://github.com/pblumer/atlas/pull/1343) merged the
  manifest fields and validation on `main`. [ADR-0480](docs/adr/0480-technical-capability-contract.md)
  is **Accepted / Partial**; the claims remain advisory and no capability
  routing exists.
- ✅ **CDA1 — Canonical semantic contract envelope (T1a / Milestone 6).**
  [PR #1346](https://github.com/pblumer/atlas/pull/1346) merged the strict
  envelope on `main`: exact ID/version/profile, resource kind, identity
  scope and schema roots. [ADR-0485](docs/adr/0485-technical-capability-semantics.md)
  is **Accepted / Partial**: the contract identity is binding, the `v1alpha1`
  fields may change until the first published contract. No proof of
  provider behavior.
- 🚧 **CDA2 — Contract governance and conformance (T1b / Milestone 6).**
  [ADR-0483](docs/adr/0483-technical-capability-conformance-governance.md)
  is **Accepted**: immutable source-controlled contracts, independent
  digest-bound evidence, explicit reviewer approval and withdrawal.
  [PR #1357](https://github.com/pblumer/atlas/pull/1357) merged offline,
  schema-only validation and [PR #1360](https://github.com/pblumer/atlas/pull/1360)
  contract digests over the file's bytes, [PR #1388](https://github.com/pblumer/atlas/pull/1388)
  the implementation digest of built-in Worker Types; evidence records with
  a CI gate that fails on stale evidence are merged ([PR #1401](https://github.com/pblumer/atlas/pull/1401)). No contract is
  published, no record exists, and revocation is not yet implemented. No Worker Type
  can certify its own claims or obtain runtime routing from JSON validation.
- 🚧 **CDA3 — Verifiable built-in operation mappings (T2 / Milestone 6).**
  Derive from existing provider operation catalogues, first distinguishing
  an Entra account from a Google contact and an LDAP entry. Mark unknown,
  candidate, verified and withdrawn truthfully, prevent catalogue drift;
  no implicit provider substitution. Depends on CDA2 and ADR-0208's
  relevant trust/pinning prerequisites.
  *Started with the candidate half:* the operation rows of the Entra and
  Teams Phone Worker Types carry their claims — Entra's Team operations under
  the neutral `io.atlas.collaboration.*` identifiers with the `microsoft-teams`
  profile, Teams Phone's under `io.atlas.telephony.*` with
  `microsoft-teams-phone` — and `GET /api/v1/worker-types` projects them per
  operation as `candidate`. Tests pin the reviewed set, hold each row to the
  manifest's rule, require a profile and refuse one contract identity on two
  operations. The first contract, `io.atlas.collaboration.channel.create@1.0.0`
  (profile `microsoft-teams`), is drafted with its conformance suite
  `entra-create-channel` and a derived record: 4 cases pass, 2 fail because
  `create-channel` ends an unknown team and a name in use with a plain
  failure instead of a code, 1 needs a live tenant. It is published once
  branch protection with the code owner's review is in force (ADR-0483).
  Still open: that publication, the two codes, verified and withdrawn states,
  and the account/contact/entry claims.
- 🔲 **CDA4 — Cross-layer technical capability graph (T3).**
  Amend accepted [ADR-0420](docs/adr/0420-one-graph-model-several-projections.md)
  with stable technical capability and Worker operation nodes, authored
  versus derived provenance, a bounded off-loop query and source-specific
  authorization. Depends on CDA2/CDA3 and acceptance of the graph model;
  the previous Milestone P scope stays marked done.
- 🔲 **CDA5 — Panorama, API and MCP discovery and impact (T4).**
  Explain the path Value Stream → authored Business Capability realization →
  BPMN task → exact technical operation → configured Worker, including
  verified evidence, unknown links, gaps and restricted traversal.
  Prove a Worker outage impact query without exposing hidden resources.
  Depends on CDA4; do not display runtime execution support not yet built.
- 🔲 **CDA6 — Capability-aware BPMN deployment binding (T5a).**
  An opt-in service task declares one exact verified contract and freezes
  one explicitly chosen Worker at deployment; reject missing, ambiguous,
  withdrawn or mismatched bindings. Reserve a **stable logical binding slot**
  for future explicitly approved revisions without changing BPMN models;
  this design constraint does **not** enable runtime rebinding in CDA6.
  Preserve existing BPMN and job types. Governed by [ADR-0482](docs/adr/0482-capability-aware-binding-and-routing.md);
  depends on CDA2/CDA3 and the accepted binding decision. **No new
  execution behavior in this slice.**
- 🔲 **CDA7 — Governed execution and recovery (T5b).**
  Enable one narrow provider path through [ADR-0475](docs/adr/0475-identity-aware-worker-execution.md)
  authorization only when that Worker's enforcement exists: pin target,
  deny without fallback, durable decisions before `fsync`-gated effects,
  live/replay equality, deterministic retries, no hot-path allocations,
  and a legacy-BPMN compatibility test. Depends on CDA6 and an accepted
  routing decision. **Dynamic choice among multiple Workers is not
  authorized by this milestone**; it needs its own approved event/policy
  and recovery design.
- 🔲 **CDA8 — Controlled Worker replacement without BPMN redeployment (T5c).**
  For a capability-bound, opted-in deployed Service Task, enable an operator
  to replace the configured Worker **for future jobs** without redeploying the
  BPMN process. A versioned logical binding slot keeps the exact semantic
  contract stable while a new binding revision records the explicitly
  reviewed, policy-authorized Worker target. Existing queued/leased jobs are
  never silently reassigned. The cutover is durable before visibility and
  independently acknowledged per partition; incomplete rollouts, old-target
  incidents and rollback revisions must remain observable. See
  [ADR-0492](docs/adr/0492-controlled-worker-rebinding.md).
  **Depends on CDA6/CDA7**, acceptance of this ADR and reviewed event/recovery,
  policy/identity, package and target compatibility semantics. This is not
  autonomous failover or selecting a different Worker on every job.

**Milestone gates:** CDA2 requires independent semantic conformance, CDA4
requires accepted provenance/visibility semantics, CDA6 requires an approved
BPMN binding, CDA7 requires an approved replay-safe execution policy
with provider enforcement, and CDA8 additionally requires an accepted
controlled-rebinding event/rollout design and tested no-redeploy cutover. The full [ADR decision matrix and acceptance
tests](docs/planning/capability-driven-automation-program.md) are the
review checklist. Treat `Proposed`, `Partial`, `Merged`, and `Landed`
as distinct states.

## Milestone K — Service catalogue, orders & the portal 🚧

A parallel track: what a person may order, and a record of what they already hold. Three
models, not one ([ADR-0312](docs/adr/0312-portal-catalogue-order-inventory.md)): a
design-time catalogue published as frozen releases, an order that is an ordinary process
instance, and an inventory of held rights in engine state — its own column family, folded
by the one `applyToState` and exempt from retention. People order in the **shop**
(`/shop.html`, formerly the portal). The code is `api/catalog` and `api/order`, and the
shipped approval and fulfilment models are in `api/systemprocesses/`.

- ✅ **The whole area is optional.** `--catalogue=false` switches off its routes, the shop
  page, its Console menus, its MCP tools, its starmap picture and its system processes,
  keeps every store and leaves the engine untouched; on is the default, tests hold the
  switch to routes added later, and a start with orders still in fulfilment warns rather
  than refuses ([ADR-0434](docs/adr/0434-the-catalogue-can-be-switched-off.md)).

**Catalogue & releases**
- ✅ **Products, structure and releases.** Products nest by composition and aggregation,
  `requires` orders fulfilment and `excludes` marks a conflicting pair; an ArchiMate model
  imports as drafts. Publishing freezes a release an order then names, checks both graphs
  for cycles, resolves precedence into fulfilment **waves** and resolves every process
  binding; nothing is deleted, only withdrawn
  ([ADR-0312](docs/adr/0312-portal-catalogue-order-inventory.md)).
- ✅ **What a product carries.** Eligible groups, a configuration form whose answers ride
  on the order line, a category, a price, keywords and a picture; its structure is
  assembled per product in one form ([ADR-0347](docs/adr/0347-product-eligibility.md),
  [ADR-0358](docs/adr/0358-order-line-configuration.md), [ADR-0360](docs/adr/0360-product-category.md),
  [ADR-0361](docs/adr/0361-product-price.md), [ADR-0391](docs/adr/0391-product-picture.md),
  [ADR-0395](docs/adr/0395-product-construction-kit.md)).
- ✅ **Marktleistung and service, filed under capabilities.** A catalogue switched to
  `structured` declares every product a Marktleistung or a service; publishing proves a
  Marktleistung is built from services only and a service is part of one, holds category
  and product group to the capability register, and an order cannot ask for a service on
  its own ([ADR-0524](docs/adr/0524-marktleistung-and-service.md)).
- 🚧 **A tile layout for the shop.** A catalogue chooses `tiles` in its appearance; the
  shop then draws a category menu, search and one tile row per catalogue, and a product
  page, with an icon per product from a shipped symbol set. Still open: an
  **accessibility audit against eCH-0059 / WCAG 2.1 AA** (keyboard order in the tile track,
  names for the scroll button and icons, banner contrast, reflow at 200 %), resource tiles
  (FAQ, guides), a shareable product link, and a favourite that persists
  ([ADR-0525](docs/adr/0525-shop-tile-layout.md)).
- ✅ **The answers reach the approver and the processes.** The approver reads a position's
  configuration answers on the approval, labelled as the form labels them; the processes the
  product binds receive each answer as a variable of its own, sealed where the model declares
  it personal, never in place of a variable the order sets; Atlas's own approval models and
  the orchestration no longer receive them
  ([ADR-0441](docs/adr/0441-a-position-s-answers-reach-its-processes.md)).
- ✅ **Publishing warns about answers in the clear.** A publish names each order-form answer that
  reaches a process without being declared personal data there, and still makes the release; a
  field marked `personal = false` in the form is not warned about
  ([ADR-0443](docs/adr/0443-publishing-warns-about-answers-in-the-clear.md)).
- ✅ **Maintaining a catalogue.** A grantable `productmanager` role creates catalogues, and
  each catalogue is the scope its members work in
  ([ADR-0315](docs/adr/0315-portal-roles-and-responsibilities.md)). The Console screen and
  the MCP tools edit, publish and report on approvers, fulfilment, translations and what is
  unpublished ([ADR-0376](docs/adr/0376-catalogue-maintenance-over-mcp.md)); a product's
  usage is answered across catalogues ([ADR-0353](docs/adr/0353-product-usage.md)), and the
  starmap draws catalogues and products ([ADR-0396](docs/adr/0396-catalogue-on-the-starmap.md)).
- ✅ **A shop as one document.** `POST /api/v1/catalogs/import` (MCP `atlas_import_catalog`)
  writes catalogues, their products and edges, and optionally their releases, all or nothing,
  under the authority the single writes need; ids are the document's own, so importing again
  updates
  ([ADR-0436](docs/adr/0436-a-catalogue-is-imported-as-one-document.md)).
- ✅ **A catalogue exported as that document.** A whole catalogue, or chosen products to import
  into another catalogue (`?into=`), optionally with the processes the products are bound to,
  which the import deploys first; over HTTP, MCP and the Console
  ([ADR-0451](docs/adr/0451-catalogue-export.md)).
- ✅ **A shop handbook with an example to install.** `shop-handbuch.html` (DE/EN) on building
  catalogues, several catalogues, products and services and their processes, with the
  administration-services example (`examples/verwaltung-dienstleistungen/`, both process
  forms, bilingual) and an installer that asks for audiences and approvers and imports the
  shop as one document.
- ✅ **A package installs from the command line.** `atlas import DIR` installs a package — an
  application in the source layout (`atlas.json`), and optionally its shop (`katalog.json`)
  with the questions its placeholders ask (`fragen.json`) — through the source import, a
  publish and the catalogue import; answers come from a file or `--set`, groups and people by
  id or by name, and every open answer is refused before the first write
  ([ADR-0437](docs/adr/0437-a-package-is-imported-from-the-command-line.md)).
  An `atlas.json` for the other examples is a follow-up.
- ✅ **A package is written from a server.** `atlas export` writes the package `atlas import`
  installs elsewhere: the application's source with the decision models the server keeps, its
  constants as a suggestion, and the chosen catalogues, whose groups and people become questions
  answered by name; exporting again updates the directory in place, for git
  ([ADR-0467](docs/adr/0467-application-package-export.md)).
- ✅ **Imports ask before they replace, and repeat without effect.** The source and catalogue
  imports answer a plan (`?dryRun=true`) and replace a changed artifact only when
  `?overwrite=`/`?keep=` decides it; `atlas import` asks per artifact at a terminal and stops in
  a pipeline, and the Console asks with one box each. Unchanged artifacts are not written, and
  nothing is published again that the import did not change
  ([ADR-0467](docs/adr/0467-application-package-export.md)).
  Each import remembers what it brought, so only what both sides moved is asked about: an
  artifact the package moved on is taken, one edited here is kept, constants included
  (ADR-0467, amended).
  Information models, Playground scenarios and Panorama models do not travel yet, and the shop
  handbook's browser installer does not use the plan.
- ✅ **A download says what the target needs.** The Console's source download carries the
  application's constants when that is ticked, and the source import offers them with the same
  plan; the tree names the server constants, application constants and workers its processes
  need, and the import, `atlas export` and `atlas import` say what the target still lacks before
  anything is published (ADR-0467, amended 2026-10-21).
- ✅ **The Console moves an application with its catalogues.** Export application… downloads
  the package `atlas export` writes, catalogues and their questions included; Import
  application… answers the questions from the target's directory, asks for the rest, and installs
  the application, its constants and its catalogues in `atlas import`'s order. A fixed approver
  travels as an account by username (ADR-0467, amended 2026-10-21).
- ✅ **Several applications move as one set.** Export applications… in the Console, and
  `atlas export` with several `--application` or `--all`, write a package set: a folder per
  application and the catalogues once, built against all of them. Import application… and
  `atlas import` install it application by application, asking about each before the first is
  written, then the catalogues (ADR-0593).
- ✅ **A package carries its Workers, without their secrets.** `worker.json` holds the configured
  Workers the processes name; the import creates a missing one switched off, names the secrets
  the target still has to store, and decides an existing one like a constant
  (ADR-draft-package-carries-workers).
- ✅ **A target remembers what a package's names mean.** A name chosen once on import — in the
  Console or with `atlas import --set` — is kept in the target's table of names, shown and
  corrected on the catalogue list, and answers the same question on every later import
  (ADR-0467, amended 2026-10-21).
- ✅ **A catalogue can be deleted for good.** An administrator deletes a catalogue or a product
  with its releases, own products, orders, the instances working them and the holds they
  granted, after a preview and a confirmation by id — in the Console, over HTTP and over MCP.
  On by default for development and test installations; a production installation opts out
  with `--catalogue-purge=false`, and there a product is withdrawn and a catalogue kept
  ([ADR-0469](docs/adr/0469-catalogue-purge.md)). The inventory's history of
  the removed holds is kept; erasing it would need an engine event of its own. Several
  products go in one purge, ticked in the Console or named in one call, with one preview and
  one confirmation (amendment of 2026-12-10).
- ✅ **Several products are withdrawn at once.** The production way to take products off sale:
  ticked in the Console or named in one call, they are set to withdrawn and taken out of every
  catalogue the caller may change, so those catalogues publish again; nothing is deleted or
  published ([ADR-0594](docs/adr/0594-withdraw-several-products.md)).

**The shop & ordering**
- ✅ **The shop over MCP, as the connected person.** An agent connected as a person — OAuth
  over `/mcp` or that person's API token over stdio — browses the catalogues they may order
  from, orders, follows, withdraws, corrects, returns and changes orders, decides their own
  approvals and asks a customer's action, with exactly that person's rights and under their
  name: sixteen tools, one route each. On by default for repeatable agent-driven catalogue
  tests; `--mcp-shop=false` refuses them to MCP requests while the portal keeps them
  ([ADR-0550](docs/adr/0550-mcp-shop-customer-side.md), reversing
  ADR-0428's and ADR-0429 §2's exclusion).
- ✅ **Browsing.** A person sees the one catalogue their groups reach, by rank, narrowed per
  product by eligibility: levels read from the graph once ([ADR-0383](docs/adr/0383-portal-level-names.md)),
  keyword search ([ADR-0355](docs/adr/0355-catalogue-search.md)), favourites
  ([ADR-0348](docs/adr/0348-favourites.md)), the catalogue's own theme and mark
  ([ADR-0316](docs/adr/0316-portal-theme-per-catalogue.md)), one column below 860px
  ([ADR-0417](docs/adr/0417-the-shop-and-tasks-are-one-column-wide-on-a-narrow-screen.md)).
  It carries its own sign-in ([ADR-0399](docs/adr/0399-portal-carries-its-own-sign-in.md)),
  and with nobody to be it shows a catalogue and refuses an order ([ADR-0377](docs/adr/0377-portal-without-identity.md)).
- ✅ **Ordering.** A position is a product and its variant, in its own key
  ([ADR-0384](docs/adr/0384-order-position-key.md)); an item already held becomes a skipped
  line. Placement refuses a closed orderable window ([ADR-0397](docs/adr/0397-enforce-the-orderable-window.md))
  and a conflicting pair, which is also reported across the estate ([ADR-0342](docs/adr/0342-conflicting-rights.md)).
  Ordering for somebody else needs the operator role and picks the recipient from the
  directory ([ADR-0349](docs/adr/0349-ordering-for-others.md), [ADR-0356](docs/adr/0356-person-picker.md)).
- ✅ **After placing.** An order or one position is withdrawn and a position's details are
  corrected, never what is held ([ADR-0359](docs/adr/0359-amending-an-order-line.md)); each
  position says where it stands ([ADR-0390](docs/adr/0390-position-progress.md)), and an
  order lists its open tasks ([ADR-0416](docs/adr/0416-the-shop-shows-an-orders-open-tasks.md))
  with one link into a process per row ([ADR-0408](docs/adr/0408-portal-shows-no-process-links-per-position.md)).

**Approvals & escalation**
- ✅ **Approvals in the inbox.** The shipped fixed, role and line-manager approvals reach
  their approver by assignment expression ([ADR-0318](docs/adr/0318-user-task-assignment-expressions.md))
  and are decided in Tasks ([ADR-0394](docs/adr/0394-approval-in-the-inbox.md)), one
  decision covering an order's open approvals ([ADR-0362](docs/adr/0362-collective-approval.md));
  the separate page and its list ordering are withdrawn ([ADR-0311](docs/adr/0311-portal-approval-page.md),
  [ADR-0354](docs/adr/0354-approval-list-order.md)). A group's task is listed to that group
  ([ADR-0421](docs/adr/0421-a-task-is-listed-to-whoever-it-was-addressed-to.md)), and who
  decided is recorded on the task, the order and the right ([ADR-0422](docs/adr/0422-who-decided-is-recorded.md)).
- ✅ **An approval nobody answers.** Non-interrupting deadlines remind, move a line
  manager's approval one hop up, and otherwise stall it visibly at
  `GET /api/v1/approvals/stalled` for a person to reassign
  ([ADR-0312](docs/adr/0312-portal-catalogue-order-inventory.md)); reminder processes read
  `GET /api/v1/pending-work` ([ADR-0343](docs/adr/0343-pending-work.md)).
- ✅ **The line manager is on the account.** A `superior` approval starts with the orderer's
  line manager as the account records it, and its escalation follows the line from whoever
  holds it now. The Entra mirror fills the reference from `manager`, and an administrator
  sets it where there is no mirror
  ([ADR-0470](docs/adr/0470-the-line-manager-is-on-the-account.md)).
  Still open: whether an order placed for somebody else should go to the recipient's line
  manager, and an automatic feed from on-premises Active Directory.

**Fulfilment & product lifecycle**
- ✅ **Fulfilment.** The shipped orchestrator starts lines wave by wave, calling Atlas as
  REST connector tasks told the server's own address
  ([ADR-0411](docs/adr/0411-system-processes-call-atlas-directly.md)).
- ✅ **A lifecycle is one process.** A product may bind one process with a message start per
  operation, reached by a directed, idempotent trigger, and a start act decides between
  approval and provisioning ([ADR-0425](docs/adr/0425-a-product-lifecycle-is-one-process-with-message-triggers.md)).
  An ambiguous untriggered create is refused ([ADR-0426](docs/adr/0426-an-untriggered-create-never-seeds-several-start-events.md));
  converting keeps the old processes alive until an explicit rebind
  ([ADR-0427](docs/adr/0427-converting-a-product-to-a-lifecycle-process.md)); a lifecycle may
  run as one instance per position, its later operations delivered to it by key
  ([ADR-0428](docs/adr/0428-a-product-lifecycle-may-run-as-one-instance-per-position.md)).

**The inventory of held rights**
- ✅ **Grants, returns and history.** A line reaching `done` grants to the recipient, a
  confirmed return revokes, and `GET /api/v1/inventory` reads it off the loop; a return runs
  the deprovisioning process the order froze and is refused while something held requires
  it ([ADR-0312](docs/adr/0312-portal-catalogue-order-inventory.md)). An ended hold leaves a
  history row ([ADR-0346](docs/adr/0346-entitlement-history.md)), the commissioning load
  reports before it writes ([ADR-0333](docs/adr/0333-inventory-commissioning-load.md)), and a
  recertification revoke goes back through its order ([ADR-0418](docs/adr/0418-a-withdrawn-ordered-right-goes-back-through-its-order.md)).
- ✅ **Reconciliation, recertification, expiry.** Absence is a finding only inside a scope
  somebody promised was complete, acted on one finding at a time
  ([ADR-0334](docs/adr/0334-reconciliation.md)); recertification never lets silence answer
  ([ADR-0341](docs/adr/0341-access-recertification.md)); a right may carry an end, and a
  daily model returns what is overdue ([ADR-0344](docs/adr/0344-time-bounded-entitlements.md)).

**Languages & personal data**
- ✅ **Translations.** A heading is a key plus a wording per language
  ([ADR-0412](docs/adr/0412-translatable-catalogue-headings.md)), a language tag is checked
  where it is written ([ADR-0413](docs/adr/0413-a-language-tag-is-checked-where-it-is-written.md)),
  and a missing translation is reported, not refused ([ADR-0414](docs/adr/0414-a-missing-translation-is-reported-not-refused.md)).
  The shop follows the browser and offers the catalogue's languages it can render — German,
  English, French, Italian ([ADR-0415](docs/adr/0415-the-portal-offers-the-catalogues-languages.md)).
- 🚧 **The chosen language belongs to the account**, and the shop keeps it in the browser
  until that endpoint exists ([ADR-0313](docs/adr/0313-portal-language-follows-the-browser.md)).
- 🚧 **Personal data.** A reference by default, and a per-subject key in the vault for the
  rest, so erasure destroys one key; whether erasure waits for running instances and held
  rights is still open ([ADR-0314](docs/adr/0314-portal-personal-data.md)). The Operations
  replay's Variables tab resolves those references when it is drawn, naming the person,
  process or product beside the id and storing nothing.

**Not built yet**
- 🔲 The aggregate figures a product manager may see and the integration-manager relation
  ([ADR-0315](docs/adr/0315-portal-roles-and-responsibilities.md)). (The screen for a
  catalogue's theme and mark is built, in the catalogue administration —
  [ADR-0316](docs/adr/0316-portal-theme-per-catalogue.md).)
- 🔲 The TMF620 boundary, still Proposed
  ([ADR-0387](docs/adr/0387-the-catalogue-against-the-standards-boundary.md)). A
  per-operation product's `change`, which
  [ADR-0425](docs/adr/0425-a-product-lifecycle-is-one-process-with-message-triggers.md) bound
  but nothing started, is started by the action act of slice B below — built.

**Product actions** ([ADR-0429](docs/adr/0429-product-actions-are-commands-with-published-outcomes.md),
[plan](docs/planning/0429-product-actions-plan.md)) — a product declares an open list of
actions with closed effects, each a command whose outcome is a fact published beyond Atlas:
- ✅ **§9 — a process-level conditional start is refused at deploy** (stage-5 rule
  `start.conditional`); it used to compile to a plain start and drop its condition.
- ✅ **§6 — Worker events in the Modeler's message picker**, read from
  `GET /api/v1/message-sources` for every element that waits for a message.
- ✅ **Slice A — actions on the product.** `catalog.Action`, frozen on order lines; legacy
  `operations` are read as the actions they mean; publishing checks each action against
  the process, and an inbound watch may not claim a product's message.
- ✅ **Follow-up — the name-correlated publish refuses a product's message**:
  `POST /api/v1/messages` no longer starts a lifecycle process around its order.
- ✅ **Slice B — the action act, availability and portal buttons.**
  `POST /api/v1/orders/{id}/lines/{item}/actions/{action}` with a required `commandId`,
  delivered to the strand or started at the action's start event; `GET …/actions` reads from
  the strand's live elements whether each action is possible now; MCP reads it
  (`atlas_order_line_actions`) and asks operator and system actions
  (`atlas_ask_order_line_action`) — since 2026-11-10 a customer's too, as the connected
  person, unless `--mcp-shop=false` (ADR-0550); a shop button per offered customer action, with its form or a
  confirmation. `/change` is the act for the key `change`; the recipient may return and act
  (§10, decision 4); a directed delivery to a catch that lost an event-based gateway's race
  is now refused instead of reported delivered.
- 🔲 **The Console's surface for operator actions** — waits for an order view the Console
  does not have; operators use the route until then.
- ✅ **Slice C — the outcome fact and the shop send task.**
  - ✅ C1: `VTActionOutcome`, idempotent per command and written in one command with the
    grant or revocation it accompanies; every act seeds `commandId`; the outcome route
    (`POST …/actions/{commandId}/outcome`) and the read route (`GET …/outcomes`, MCP
    `atlas_order_line_outcomes`).
  - ✅ C2: the `shop` send task in mode `outcome` (`<atlas:shopTask>`, the in-process job
    type `io.atlas.shop`), which states how the command its instance carries ended in the
    command that completes its job; the publish check that every change and service action
    is answered `completed`; the **Shop** kind in the modeler's send-task picker.
  - ✅ C3: mode `command` (`io.atlas.shop.command`): a process asks a held position for an
    operator or system action, or its return, in the name of an application the product's
    `commandedBy` lists — read from the newest release, so removing one stops it for every
    right already held; the list on the product in the Console, HTTP and MCP; the command
    mode in the modeler's Shop kind.
- ✅ **Slice D — product actions and shop badges in the modeler.** `GET /api/v1/message-sources`
  tags each row `inbound-watch`, `product-action` (for the catalogues the caller maintains)
  or `process` (where a deployed process waits); the message picker groups by source —
  Worker events and product actions for an element that receives, waiting processes for one
  that throws — and marks a Worker event in a product-bound process; a Shop task suggests the
  declared action keys; the shop badge sits beside the envelope in the Implement and runtime
  views.
- ✅ **Slice E — the CloudEvents feed.** Every action outcome, grant and revocation is a
  row of the feed, folded by `applyToState` and keyed by its log position, pruned by a fact
  of its own (`--event-feed-ttl`, 30 days); `GET /api/v1/events?after=&limit=` (operator)
  serves CloudEvents 1.0 in log order, 410 with the oldest cursor for one that fell behind;
  the envelope is version 1 of the runtime contract. Push delivery is built below.
- ✅ **The feed's own role and token scope**
  ([ADR-0430](docs/adr/0430-the-event-feed-has-its-own-role-and-token-scope.md)).
  The route requires `feedreader`; an API token minted with the `events` scope reaches that
  route only and carries that role only, so a CMDB's credential reads the feed and nothing
  else.
- ✅ **The feed narrowed by catalogue**
  ([ADR-0432](docs/adr/0432-the-event-feed-is-narrowed-by-the-catalogue-that-maintains-the-product.md)).
  An `events` token's reach names catalogues, and it reads only the events about the
  products they maintain; every event names that catalogue as `homeCatalog`. Narrowing by
  the shop an order was placed in is a possible second dimension, not built.
- ✅ **Push delivery of the feed**
  ([ADR-0433](docs/adr/0433-the-event-feed-is-pushed-to-a-cloudevents-endpoint.md)).
  A `cloudevents` Worker holds a receiver's https address and bearer token; a feed
  subscription on it (admin, HTTP and the Worker's Feed… panel, read over MCP) is sent the
  feed after its server-held cursor as CloudEvents batches, narrowed by catalogue like a
  token. A refusal holds the subscription on the breaker's ladder and skips nothing; one the
  retention passed is switched off with the reason. Signatures and `Retry-After` are
  follow-ups.
- 🚧 **One catalogue of the events atlas emits**
  ([ADR-0435](docs/adr/0435-one-catalogue-of-the-events-atlas-emits.md)).
  - ✅ The catalogue and its two views. The Go package `eventcatalog` holds every signal,
    message and feed event atlas emits, with its meaning, moment, payload (personal data
    marked, never by default), version, stability and access. Tests hold it to the system
    processes and the feed in both directions, and a stable entry never loses a field. The
    handbook chapter *Ereignisse* and the runtime contract's feed table are generated from it.
    The Console page *Events* reads it (`modeler`); who listens now is a route of its own
    (`admin`). The Modeler's signal picker offers the events a model may listen to.
    `atlas.user.requested` carries `atlasInstance`.
  - ✅ A signal start or catch on a catalogued event whose payload carries personal data
    requires `admin`. It is refused at the deploy, the bundle deploy and the application import,
    and the same finding, from the same check, is in the Problems panel.
  - ✅ `atlas.approval.requested` from the three shop approval processes, thrown before the
    approval task waits, with the rule, who decides and the approval instance.
  - ✅ Incidents in the feed. The feed leaves the service-catalogue area: it is served and
    pushed with the shop off, without the catalogue's events. `atlas.incident.raised` and
    `atlas.incident.resolved` carry the cause (definition, element, type) and never the
    message.
  - 🔲 The remaining entries: user created and rejected, offboarding, access review,
    deployments.
**tshopper — phase A** ([programme TSH](docs/planning/tshopper-program.md),
[ADR-0515](docs/adr/0515-service-reporting-and-customer-views.md))
- ✅ **A delivery promise on every product.** A service level and its delivery time in working days, frozen
  into the release, copied onto the order line and measured from approval to the start of the right.
- ✅ **Delivery and consumption report for product managers.** Lead time, met, missed and overdue per
  product and period, CSV, no names.
- ✅ **A line manager's team view and a customer responsible's organisation dashboard.** Names, CSV, every
  read audited.
- ✅ **The tshopper shell.** The shop page as an application of its own in the same binary, with its
  dashboards and the wiki's building blocks.
- 🚧 **One contract between shop and engine,** mapped to TMF620/622/637. `api/shopcontract` exists and
  the report service uses only it; 37 server files still import the shop's packages directly, a count a
  test lets only fall.

- 🔲 **Not in any slice yet:** an operator action for every held position of a product.
- 🔲 **Not in any slice yet:** a suspended entitlement state.
- 🔲 **Not in any slice yet:** measuring the run loop before a per-position product goes
  beyond a pilot.

---

## Milestone AKE — Knowledge Engine

🔲 Proposed product-level knowledge pillar: generic semantic knowledge, distributed graph storage and governed AI discovery. Evidence first; production code only after the owner approves a first optional, standalone vertical slice (AKE10). See [programme AKE](docs/planning/knowledge-engine-program.md) and [delivery register](docs/programs/ake/program.json). AKE0 baseline is complete (accepted 2026-12-08); a joint logical/semantic design review and a read-only projection spike, both active, precede standalone storage, security and query; distributed architecture runs beside them and gates scale-out claims.

---

## Explicit non-goals (for now)

- **A *bespoke* graphical BPMN modeler.** Atlas ships a viewer/editor by embedding
  the standard `bpmn-js` toolkit (see Milestone S / ADR-0011); it does not
  reimplement BPMN rendering or modeling from scratch.
- A batteries-included application server beyond the single-binary server above —
  the engine core stays a library first, with the server embedding it.
- A standalone DMN **product**. Atlas executes the DMN decisions a model
  references, via business rule tasks that delegate to the embedded temis engine
  ([ADR-0014](docs/adr/0014-dmn-business-rule-tasks-via-temis.md)), it embeds the
  standard `dmn-js` editor so a decision can be authored and versioned in place
  ([ADR-0062](docs/adr/0062-embedded-dmn-editor.md),
  [ADR-0319](docs/adr/0319-durable-versioned-decision-deployments.md)),
  and it offers a read-only decision-requirements-graph view and a decision picker
  that auto-reads inputs/outputs. What it does not do is reimplement DMN rendering
  or become a decision-management product beside the workflow engine: the editor is
  `dmn-js`, the engine is temis, and the FEEL and decision logic stay temis's job.
  FEEL is also used internally for expressions.

## Guiding constraints

Every milestone must respect the six invariants in
[`docs/architecture/invariants.md`](docs/architecture/invariants.md):

- **I1** No allocation on the hot path; immutable compiled graphs; value tokens.
- **I2** Durable before visible (fsync → commit → side effects).
- **I3** Single writer per partition; cross-partition only via async messaging.
- **I4** One `applyToState`, live and on recovery, deterministic and side-effect-free.
- **I5** Compile, don't interpret: what can be done once at deploy time is not done on
  the hot path.
- **I6** Events are facts, commands are intentions: only events are persisted, and the
  keys and timestamps they carry are read back on replay, never generated again.
