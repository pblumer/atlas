# ADR-DRAFT: Copying an application on the same server

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-01
- **Deciders:** Atlas maintainers
- **Open question:** whether a copy should also copy its decision models under handles of its own, with the decision ids inside them and the business rule tasks naming them rewritten, so that a copy's decisions can change without changing the source's
- **Question checked:** 2026-12

## Context and problem statement

People want a second application that starts as an exact copy of one they have — a
training variant, a test of a larger change, a template for a similar process — on the
same server. Nothing offered it. Export and import look like a way, and are not:

- An import finds its application by the portable key in `atlas.json`
  ([ADR-0134](0134-git-backed-applications.md)). A tree brought back to the server it
  came from updates the application it came from.
- A process, a form and a decision reference are one record per id on the whole server.
  A tree with a new key but the old ids stops at artifacts another application holds,
  and `?adopt=` *moves* them out of the source instead of copying them
  ([ADR-0467](0467-application-package-export.md) amendment 2026-11-03).
- A process id is also the engine's identity of a deployed process: a copy deployed
  under the source's id is the source's next version.

A person can do the copy by hand today — export, rename the key and every id, follow
every reference, import — and gets it wrong in the places nobody remembers: the diagram
plane's `bpmnElement`, a participant's `processRef`, a call activity inside the
application.

## Decision drivers

- The copy must be independent: changing, publishing or deleting it leaves the source as
  it was, and the other way round.
- One writer for design-time trees: whatever a copy writes, it writes the way an import
  writes, so ownership, constants and the plan follow the rules that already hold.
- No new reach: a copy must grant nothing that export and import together do not.
- The BPMN a person drew is not re-serialized; only the ids that must change change.

## Considered options

1. **Document the manual steps** (export, edit, import).
2. **Copy the records directly**: load each draft, form and reference, save it under a new
   id into a new project.
3. **Copy through the source tree**: render the export's tree, give it a new key, new ids
   and rewritten references, and let the import's writer (`applySourceTree`) file it.

## Decision outcome

Chosen option: **3, copy through the source tree**, as
`POST /api/v1/applications/{id}/copy` with `{"name", "idSuffix"?, "constants"?, "dryRun"?}`,
the MCP tool `atlas_copy_application` and *Copy application…* in the application's menu.

- **Ids.** Every process and every form takes its id plus one suffix, the same for all:
  `idSuffix` when given — refused with 409 when an id it gives is taken, never silently
  changed — else the first of `_copy`, `_copy2` … `_copy99` that leaves every id free.
  "Taken" for a process includes every process id ever deployed, with or without a draft.
  A suffix holds letters, digits, `_`, `-` and `.` only, so it cannot turn a valid BPMN
  id into an invalid one.
- **References.** Inside the copy's processes exactly these attribute values are
  rewritten, and only where they name an artifact of the source: `id` on `<process>`,
  `processRef`, `processId` on `<calledElement>`, `bpmnElement` where it names a process
  the document declares, and `formId` on `<formDefinition>`. The document is read with the
  XML decoder, so markup in a comment or CDATA is never touched, and the bytes are spliced
  rather than re-encoded, so formatting and namespaces stay as drawn. A FEEL expression
  that computes a process id at runtime is not rewritten; it cannot be.
- **Decisions.** Each decision reference becomes a new record that points at the **same
  model**. A process names a decision by the decision's id inside the DMN, and the engine
  resolves it by that id alone: a copy of the model would need new decision ids inside
  it and in every business rule task, and two deployed models with the same decision ids
  would make the decision one either way. The answer names the shared models
  (`sharedModels`), and the Console says that a change to such a model changes both
  applications.
- **Architecture.** Information models are per application and travel as they are.
  Realizations follow the processes. The copy proposes nothing to the capability map
  (ADR-0305): it realizes what the map has, and a realization whose capability the map
  no longer has is left out.
- **Constants** travel by default (`constants: false` leaves them) and are set only for an
  administrator, as an import sets them; anyone else is told which were not set.
- **Not copied:** releases, deployments, instances, members, start grants, decision
  drafts and Panorama models — none of them is part of the tree.
- **Access.** Viewer on the source, because a viewer may export it and anybody with the
  modeler role may create an application from a tree. The copy is private and the
  caller's, like any application an import creates. The protected system application
  ([ADR-0122](0122-protected-system-project-and-bootstrap-deployment.md)) is refused: its processes run Worker Types only
  it may run, so a copy could never be published.
- **The single writer.** The records and the ids in use are read in one run-loop turn,
  the tree is rendered and rewritten off the loop (rendering compiles the drafts), and the
  copy is written in a second turn that checks again that every id it takes is still free
  and derives the key there. A clash in between is a 409 asking to copy again.

### Consequences

- **Positive:** a copy is one request and is independent of its source in everything but
  its decision models. It is written by the import's code, so a later import of the copy's
  own export finds it by its key and compares as for any imported application.
- **Negative / trade-offs accepted:** decisions are shared, not copied. A copy that needs
  its own decision logic has to register a model of its own and point its references at it.
  The copy records import baselines as an import does; that is what a later import of the
  copy's own tree compares with.
- **Negative / what a copy does not change:** names that are not ids stay as they are —
  message names, signal names, timers, job types, Worker names. A copy published beside its
  source therefore starts on the same message, signal or timer as the source, and its
  service tasks reach the same Workers. That is a copy's nature, not a defect, but it is
  the first thing to change in a copy meant for training or testing on a live server. A
  call activity that names a process the source only has deployed, without a draft, keeps
  calling that process: the tree carries drafts, not deployments.
- **Follow-ups / risks to watch:** the open question above. A future artifact kind in the
  tree (hosted apps, ROADMAP H4) needs its own id rule here before it travels in a copy.

### Scale-out readiness

Design-time state only: sidecar records written on the run loop that owns them, nothing in
the event log, no partition touched (I2–I4, I6 unaffected). The two-turn shape keeps the
cost that grows with the application — rendering and compiling its drafts — off the
single writer. Ids are chosen against a snapshot and re-checked under the writer, so a
second node writing the same stores would meet a 409, never a silent overwrite. Standalone
behaviour is the only behaviour; nothing here assumes a cluster.

## Pros and cons of the options

### Option 1 — document the manual steps
- Good: no code.
- Bad: the error-prone part — finding every reference — stays with the person.

### Option 2 — copy the records directly
- Good: no tree round trip.
- Bad: a second writer for drafts, forms, references, constants, information models and
  realizations beside the import's, with its own ownership and constant rules to keep in
  step.

### Option 3 — copy through the source tree
- Good: one writer; the copy's tree is a tree like any other and is checked as one.
- Bad: the tree is rendered once more than strictly needed, which is the export's cost.

## Links

- relates to [ADR-0128](0128-process-applications.md), [ADR-0134](0134-git-backed-applications.md),
  [ADR-0467](0467-application-package-export.md), [ADR-0528](0528-application-bundle-architecture.md),
  [ADR-0122](0122-protected-system-project-and-bootstrap-deployment.md)
