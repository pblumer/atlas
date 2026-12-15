# Architecture Decision Records

This directory records the significant architectural decisions made on Atlas, using the [MADR](https://adr.github.io/madr/)-influenced format described in [`template.md`](template.md).

An ADR captures a decision, the context that forced it, the options considered, and the consequences accepted. ADRs are immutable once accepted: if a decision changes, a new ADR supersedes the old one rather than editing it.

A number belongs to exactly one decision, and it is assigned **when the record lands on `main`** — never on a branch. `go test ./docs/adr` enforces unique, gapless numbers, keeps the index below in step with the directory, and checks that every `ADR-NNNN` citation anywhere in the repository still resolves. The index is a table of contents: one row per record, carrying that record's own `# ADR-NNNN:` heading, so what the decision *says* belongs in the record, not in the cell.

## Writing a record

**Do not pick a number.** A record in flight carries none:

1. Copy [`template.md`](template.md) to `docs/adr/draft-<slug>.md` — a kebab-case slug, no number.
2. Keep the heading as `# ADR-DRAFT: Your title`, and fill in the record.
3. Add **no** row to the index below.
4. Cite it as `ADR-draft-<slug>` from code comments and docs, or link `draft-<slug>.md`.

When the PR merges, a workflow on `main` runs `make adr-number`. That renames the
file to `NNNN-<slug>.md`, rewrites the heading, appends the index row, and rewrites
every citation of the draft to the number it just got, then regenerates the example
catalogue and records a new atlas hub version for any bundle that changed
(`make hub-lock`). Nothing for you to remember; you can also run `make adr-number` by
hand on `main`.

Why the ceremony: the number used to be taken when the record was written, which is
the earliest possible moment and the one with the least information. Two open
branches both saw the same "next free" number and both took it — that is how 0090,
0103 and 0105 came to be shared by unrelated ADRs (the later record of each pair now
lives at 0139, 0140 and 0141). Once a test caught the collision, the cost became a
renumber on every merge instead: one record walked 0164 → 0169 across six of them
without a word of its content changing. Assigning the number where the question has
one answer removes both. The full argument is in
[the record on merge-time numbering](0170-adr-numbers-assigned-at-merge.md).

A number, once assigned, is never reassigned — that is what makes `(ADR-0168)` in a
comment safe to write.

### When the record rests on a question you could not answer

Some decisions are right *while* something we do not know stays unknown. ADR-0292 is
the case that prompted this rule: it renders a MIMWAL table's cells by position
because the meaning of the columns is established by no reference anyone could find,
and it would be re-argued the day one turns up. Written like any other record, that
reads a year later as settled — nothing in it separates "we decided this" from "we
decided this for now, on a gap in what we know".

So say both, in the front matter:

```
- **Open question:** MIMWAL's grid column semantics are not established from its own
  source. The positional cells rest on that gap.
- **Question checked:** 2026-09
```

The two come as a pair, and `go test ./docs/adr` insists on it: a question with no
date cannot go stale, and a date with no question says a thing was checked without
saying what. The question may wrap onto indented lines. The date is the month
somebody last **looked at the question**, not the month the record was written, and
the guard fails once it has stood for a year — the same interval, for the same
reason, as the Worker Type setup steps of [ADR-0289](0289-worker-type-setup-in-the-panel.md).

The reasoning behind the pair — including why it states a month somebody *looked*
rather than a deadline somebody *set* — is in ADR-0293.

When the check fires, the fix is never to bump the date. Go and look: if the question
now has an answer, delete both lines and check whether the decision that rested on the
gap still holds — that is the case this exists for. If it is still open, write down
what you learned and date the month you looked.

## Reading the older records: "connector"

Records written before [ADR-0203](0203-worker-execution-model.md) say *connector*
where the rest of the documentation now says **Worker Type** (an execution
capability), **Worker** (one configured target and identity of that type) or
**Worker Instance** (a process leasing its jobs) — the word meant all three
depending on where it stood, which is why it was replaced.

Those records are **not rewritten**: an ADR is immutable once accepted, and
ADR-0203 says so explicitly — older connector wording is reconciled through links,
not by editing history. So read ADR-0036, [ADR-0041](0041-connector-management-and-secret-store.md),
[ADR-0067](0067-service-task-connector-catalog.md), ADR-0154/0166/0172/0173/0201 and
their neighbours in their own vocabulary; ADR-0203 carries the mapping. The
persisted contracts kept the old spelling too, on purpose: the `connector/` package
paths, the `connector="…"` BPMN attribute, `atlas worker --connector`, the
`ATLAS_*_CONNECTORS` variables and the `/api/v1/connectors` routes.

## Index

| ADR | Title | Status | Implementation |
|-----|-------|--------|----------------|
| [0001](0001-event-sourcing-and-log-structured-state.md) | Event sourcing and log-structured state | Accepted | Landed |
| [0002](0002-single-writer-partition-model.md) | Single-writer partition model | Accepted | Landed |
| [0003](0003-pebble-as-state-store.md) | Pebble as embedded state store | Accepted | Landed |
| [0004](0004-compile-bpmn-to-indexed-graph.md) | Compile BPMN to an integer-indexed graph | Accepted | Landed |
| [0005](0005-group-commit-and-fsync-strategy.md) | Group commit and fsync strategy | Accepted | Landed |
| [0006](0006-partition-routing-and-cross-partition.md) | Partition routing and cross-partition communication | Accepted | Partial |
| [0007](0007-job-worker-protocol.md) | Job worker protocol | Accepted | Landed |
| [0008](0008-feel-expression-strategy.md) | FEEL expression compilation strategy | Accepted | Landed |
| [0009](0009-record-serialization-format.md) | Record serialization format | Accepted | Landed |
| [0010](0010-go-and-no-cgo.md) | Go as implementation language, no CGO | Accepted | Landed |
| [0011](0011-single-binary-distribution-and-web-ui.md) | Single-binary distribution with an embedded web viewer and editor | Accepted | Landed |
| [0012](0012-web-ui-app-shell.md) | A buildless, self-contained web UI app shell | Accepted | Landed |
| [0013](0013-embed-bpmn-js-modeler.md) | Embed the bpmn-js modeler as a vendored asset | Accepted | Landed |
| [0014](0014-dmn-business-rule-tasks-via-temis.md) | DMN business rule tasks via the temis engine | Accepted | Landed |
| [0015](0015-reuse-feel-engine.md) | Reuse the external FEEL engine behind an `expr` boundary | Accepted | Landed |
| [0016](0016-mcp-server-over-http-api.md) | Model Context Protocol server as a stdio adapter over the HTTP API | Accepted | Landed |
| [0017](0017-process-instance-history.md) | Retain finished process instances in a history index | Accepted | Landed |
| [0018](0018-test-driven-development.md) | Test-driven development as the default workflow | Accepted (amended) | Landed |
| [0019](0019-durable-deployments.md) | Durable deployments via an on-disk sidecar store | Accepted | Landed |
| [0020](0020-message-correlation.md) | Message events and correlation | Accepted | Landed |
| [0021](0021-diagram-drafts.md) | Diagram drafts, separate from deployments | Accepted | Landed |
| [0022](0022-element-visit-history.md) | Retain a per-element token-visit history for the Operations overlay | Accepted | Landed |
| [0023](0023-collaborations-and-pools.md) | Collaborations and pools as multi-process deployments | Accepted | Landed |
| [0024](0024-parallel-gateway-join.md) | Parallel gateway join synchronization | Accepted | Landed |
| [0025](0025-full-properties-panel.md) | Extend the hand-written properties panel instead of vendoring bpmn-js-properties-panel | Proposed (amended) | Partial |
| [0026](0026-problems-panel-and-versioned-validation.md) | A Problems panel with validation targeted at an engine version | Accepted | Landed |
| [0027](0027-element-templates.md) | Element templates for pre-configured, reusable elements | Proposed | Partial |
| [0028](0028-forms-and-the-tasks-app.md) | User tasks, forms, and the Tasks app | Accepted | Landed |
| [0029](0029-public-process-start-links.md) | Public process start via a published form link | Accepted | Landed |
| [0030](0030-play-mode-simulation.md) | Play mode — ephemeral in-Modeler process simulation | Accepted | Landed |
| [0031](0031-diagram-version-history.md) | Diagram version history in the Modeler | Proposed | Not started |
| [0032](0032-modeler-ai-copilot.md) | In-Modeler AI copilot over the MCP/HTTP surface | Proposed | Partial |
| [0033](0033-inclusive-gateway-join.md) | Inclusive gateway join synchronization | Accepted | Landed |
| [0034](0034-projects-and-artifacts.md) | Projects as containers for heterogeneous artifacts | Accepted | Landed |
| [0035](0035-message-start-events.md) | Message start events and the processInstanceKey built-in | Accepted | Landed |
| [0036](0036-clio-connector.md) | A clio connector — server-registered event-store integration | Accepted | Landed |
| [0037](0037-structured-json-variables.md) | Structured JSON variables | Accepted | Landed |
| [0038](0038-collaboration-message-flow-replay.md) | Collaboration message-flow replay | Accepted | Landed |
| [0039](0039-dmn-io-variable-mappings.md) | Input/output variable mappings for business rule tasks | Accepted | Landed |
| [0040](0040-boundary-events.md) | Boundary events — timer and message, interrupting and non-interrupting | Accepted | Landed |
| [0041](0041-connector-management-and-secret-store.md) | Connector management and the secret store | Accepted | Partial |
| [0042](0042-user-task-assignment-and-claim.md) | User-task runtime assignment and claim/unclaim | Accepted | Landed |
| [0043](0043-openapi-spec-and-embedded-api-explorer.md) | An OpenAPI spec and an embedded API explorer for the HTTP API | Accepted | Landed |
| [0044](0044-user-management-and-authentication-boundary.md) | User management and the authentication boundary | Accepted | Landed |
| [0045](0045-user-task-assignment-bound-to-identity.md) | Binding user-task assignment to real identities | Accepted | Landed |
| [0046](0046-single-process-step-replay.md) | Single-process step-by-step replay | Accepted | Landed |
| [0047](0047-polyglot-script-tasks-via-job-workers.md) | Polyglot script tasks (PowerShell, …) via job workers | Accepted | Landed |
| [0048](0048-per-step-variable-snapshots.md) | Per-step variable snapshots in the single-process replay | Accepted | Landed |
| [0049](0049-internal-service-auth-for-mcp.md) | Internal service authentication for the in-process MCP adapter | Accepted | Landed |
| [0050](0050-temis-decision-connector.md) | Central DMN decisions via a temis decision connector | Accepted | Landed |
| [0051](0051-timer-start-events.md) | Timer start events (duration, date, cycle) | Accepted | Landed |
| [0052](0052-message-end-events.md) | Message end events | Accepted | Landed |
| [0053](0053-first-class-data-objects.md) | First-class data objects — typed, event-sourced state, and lineage | Accepted | Landed |
| [0054](0054-date-cycle-timers-for-catch-and-boundary.md) | Date and cycle timers for catch and boundary events | Accepted | Landed |
| [0055](0055-feel-expression-timer-schedules.md) | FEEL-expression timer schedules for catch and boundary events | Accepted | Landed |
| [0056](0056-feel-cycles-and-feel-start-timers.md) | FEEL cycles, and FEEL on timer start events | Accepted | Landed |
| [0057](0057-first-class-feel-temporals.md) | First-class FEEL temporals for timer schedules | Accepted | Landed |
| [0058](0058-data-output-associations.md) | Data output associations — write a value and transition a data object's state | Accepted | Landed |
| [0059](0059-data-input-associations.md) | Data input associations — read a data object into an activity | Accepted | Landed |
| [0060](0060-field-level-data-object-writes.md) | Field-level data object writes — set one member of a structured object | Accepted | Landed |
| [0061](0061-incident-model.md) | Incident model — job-failure incidents, raise, resolve, resume | Accepted | Landed |
| [0062](0062-embedded-dmn-editor.md) | An embedded DMN editor (dmn-js) | Accepted | Landed |
| [0063](0063-dmn-decision-binding.md) | DMN decision binding (latest vs deployment) | Accepted | Landed |
| [0064](0064-timer-feel-failure-incidents.md) | Timer FEEL-failure incidents — park and raise instead of firing immediately | Accepted | Landed |
| [0065](0065-multi-token-process-replay.md) | Multi-token process replay and causal token lineage | Accepted | Landed |
| [0066](0066-decision-evaluation-records.md) | Durable decision-evaluation records for debugging | Accepted | Landed |
| [0067](0067-service-task-connector-catalog.md) | A service-task connector catalog, and REST with a model-authored endpoint | Accepted | Landed |
| [0068](0068-task-io-variable-mappings.md) | Task input/output variable mappings with activity-local scopes | Accepted | Landed |
| [0069](0069-engine-internal-encrypted-secret-vault.md) | An engine-internal encrypted secret vault (ADR-0041 option A3) | Accepted | Landed |
| [0070](0070-vault-on-by-default-with-generated-key.md) | The secret vault is on by default, with a generated key | Accepted | Landed |
| [0071](0071-sharing-scopes.md) | Sharing scopes — private and shared access boundaries for design-time work | Accepted | Landed |
| [0072](0072-multiple-dmn-models-per-process.md) | Multiple DMN models per process deployment | Accepted | Landed |
| [0073](0073-principals-directory.md) | A principals directory for member and assignee pickers | Accepted | Landed |
| [0074](0074-embedded-subprocesses.md) | Embedded subprocesses (scope lifecycle via child counters) | Accepted | Landed |
| [0075](0075-clio-inbound-event-bridge.md) | A clio inbound event bridge — at-least-once ingestion with engine-side idempotent delivery | Accepted | Landed |
| [0076](0076-call-activities.md) | Call activities (single-partition) | Accepted | Landed |
| [0077](0077-multi-instance-activities.md) | Multi-instance activities (parallel and sequential) | Accepted (amended) | Landed |
| [0078](0078-design-view-token-simulation.md) | Design-view token simulation — a client-side control-flow walkthrough | Accepted | Landed |
| [0079](0079-outbound-mail-connector.md) | An outbound mail connector (SMTP first) | Accepted (amended) | Landed |
| [0080](0080-runtime-aggregate-counters.md) | Sublinear runtime views via maintained aggregate counters | Accepted | Landed |
| [0081](0081-community-marketplace-for-connectors-and-tasks.md) | A community marketplace for connectors, service tasks, and script tasks | Proposed | Partial |
| [0082](0082-event-subprocesses.md) | Event subprocesses (message- and timer-triggered, interrupting and non-interrupting) | Accepted | Landed |
| [0083](0083-o1-instance-summary.md) | An O(1) instances summary — per-definition finished-count and last-activity counters | Accepted | Landed |
| [0084](0084-csv-batch-validation.md) | CSV batch validation — upload a file, validate every row against business rules, correct the failures | Accepted | Landed |
| [0085](0085-process-instance-ttl.md) | Process-instance TTL — self-cleaning via the due-timer index | Accepted | Landed |
| [0086](0086-gateway-conditions-resolve-over-scope-chain.md) | Gateway conditions resolve over the scope chain | Accepted | Landed |
| [0087](0087-in-process-csv-ingestion.md) | In-process CSV ingestion — upload in a user task, parse in the process | Accepted | Landed |
| [0088](0088-signal-events.md) | Signal events (broadcast throw/catch) | Accepted | Landed |
| [0089](0089-error-events.md) | Error events (scoped propagation to the nearest handler) | Accepted (amended) | Landed |
| [0090](0090-bulk-terminate-instances.md) | Bulk-terminate running instances — an explicit selection and a filtered scope | Accepted | Landed |
| [0091](0091-user-task-scheduling.md) | User-task scheduling — priority and due date | Accepted | Landed |
| [0092](0092-clio-key-provisioning.md) | One-click clio credential provisioning | Accepted | Landed |
| [0093](0093-native-mail-providers.md) | Native Gmail and Microsoft Graph mail providers | Accepted | Landed |
| [0094](0094-singleton-message-start.md) | Singleton message start — at most one live instance per correlation key | Accepted | Landed |
| [0095](0095-external-variable-modification.md) | External variable modification on a running instance | Accepted | Landed |
| [0096](0096-token-simulation-events-and-inclusive-gateways.md) | Token simulation — event triggers, inclusive gateways, and an auto-decide mode | Accepted | Landed |
| [0097](0097-token-simulation-message-starts-event-subprocesses-multi-instance.md) | Token simulation — message starts, event-subprocess triggers, and multi-instance | Accepted | Landed |
| [0098](0098-external-variable-modification-audit.md) | Audit trail for external variable modifications | Accepted | Landed |
| [0099](0099-archimate-enterprise-architecture-view.md) | An ArchiMate 3.2 enterprise-architecture view | Accepted | Landed |
| [0100](0100-token-simulation-configurable-multi-instance-count.md) | Token simulation — configurable multi-instance count, modelled cardinality wins | Accepted | Landed |
| [0101](0101-token-simulation-throw-delivers-to-waiting-catch.md) | Token simulation — a thrown message/signal delivers to a waiting catch | Accepted | Landed |
| [0102](0102-receive-tasks.md) | Receive tasks | Accepted | Landed |
| [0103](0103-compensation.md) | Compensation and compensation handlers | Accepted | Landed |
| [0104](0104-token-simulation-embedded-subprocesses.md) | Token simulation — entering embedded subprocesses | Accepted | Landed |
| [0105](0105-per-server-call-activity-target-overrides.md) | Per-server call-activity target overrides | Accepted | Landed |
| [0106](0106-bmc-remedy-connector.md) | A BMC Remedy connector — server-registered ITSM entry creation | Accepted (amended) | Landed |
| [0107](0107-backup-and-restore.md) | Backup and restore — a one-file download of the design-time data directory | Accepted | Landed |
| [0108](0108-bpmn-transactions.md) | BPMN transactions (cancel end event, cancel boundary, transactional compensation) | Accepted | Landed |
| [0109](0109-full-instance-snapshot.md) | Whole-instance snapshot — a full backup that includes running instances | Accepted (amended) | Landed |
| [0110](0110-event-based-gateways.md) | Event-based gateways (deferred choice) | Accepted | Landed |
| [0111](0111-incident-model-completion.md) | Completing the incident model — retry backoff and timer-FEEL failure incidents | Accepted (amended) | Landed |
| [0112](0112-send-tasks.md) | Send tasks | Accepted | Landed |
| [0113](0113-org-wide-ui-theme.md) | Org-wide UI brand theme | Accepted | Landed |
| [0114](0114-opensearch-event-exporter.md) | OpenSearch event exporter — a WAL-tailing sink, off the hot path | Accepted | Landed |
| [0115](0115-history-retention-hard-delete.md) | History retention — an export-gated, age-based hard delete of finished instances | Accepted | Landed |
| [0116](0116-terminate-end-events.md) | Terminate end events | Accepted | Landed |
| [0117](0117-ai-agent-task.md) | An AI agent task — an LLM agent as a managed connector on the job path | Accepted | Partial |
| [0118](0118-web-scraping-connector.md) | A web-scraping connector — model-authored URL + CSS selector extraction | Accepted | Landed |
| [0119](0119-deactivate-deployed-process.md) | Deactivating a deployed process | Accepted | Landed |
| [0120](0120-mockup-service-task.md) | Mockup (engine-simulated) service tasks | Accepted | Landed |
| [0121](0121-bpmn-lanes.md) | BPMN lanes | Accepted (Layer A) | Landed |
| [0122](0122-protected-system-project-and-bootstrap-deployment.md) | A protected system project and bootstrap-deployed platform processes | Accepted | Landed |
| [0123](0123-sanctioned-user-provisioning-for-system-processes.md) | A sanctioned automated user-provisioning path for system processes | Accepted (amended) | Landed |
| [0124](0124-server-side-diagram-auto-layout.md) | Server-side BPMN diagram auto-layout in Go | Accepted | Landed |
| [0125](0125-escalation-events.md) | Escalation events (non-interrupting, propagating throw/catch) | Accepted | Landed |
| [0126](0126-self-service-registration-link.md) | Self-service registration link on the login screen | Accepted | Landed |
| [0127](0127-layered-layout-pipeline-and-invariants.md) | A layered layout pipeline and executable layout invariants | Accepted (amended) | Landed |
| [0128](0128-process-applications.md) | Process applications — the project, elevated into a deployable, versioned, portable unit | Accepted | Partial |
| [0129](0129-remote-deployment-targets.md) | Remote deployment targets — publish an application to another Atlas server | Accepted | Landed |
| [0130](0130-deprecating-a-process-version.md) | Deprecating a process version — a drain state distinct from pausing | Proposed | Not started |
| [0131](0131-engine-recovery-checkpoints-and-wal-compaction.md) | Engine recovery checkpoints and WAL compaction | Accepted | Landed |
| [0132](0132-link-events.md) | Link events (intra-scope goto — a compile-time synthetic flow) | Accepted | Landed |
| [0133](0133-standard-loop-activities.md) | Standard loop activities (the ↻ marker) | Accepted (amended) | Landed |
| [0134](0134-git-backed-applications.md) | Git-backed applications — a repository as an application's source of truth | Accepted | Partial |
| [0135](0135-retries-as-a-task-property.md) | Retries as a property of every job-backed task | Accepted | Landed |
| [0136](0136-terminated-tokens-in-the-replay.md) | Terminated tokens in the step-by-step replay | Accepted | Landed |
| [0137](0137-conditional-events.md) | Conditional events (data-triggered catch/boundary) | Accepted | Landed |
| [0138](0138-adhoc-subprocesses.md) | Ad-hoc subprocesses (on-demand, unordered contained activities) | Accepted | Landed |
| [0139](0139-csv-to-json-connector.md) | A first-class "CSV to JSON" connector kind with model-authored layout | Accepted (amended) | Landed |
| [0140](0140-live-collaborative-modeling-sessions.md) | Live collaborative modeling sessions — real-time co-editing of drafts by people and AI agents | Accepted | Landed |
| [0141](0141-sharepoint-connector.md) | A SharePoint connector (create list item, via Microsoft Graph) | Accepted (amended) | Landed |
| [0142](0142-prometheus-metrics.md) | Operational metrics over a Prometheus endpoint | Accepted | Landed |
| [0143](0143-process-documentation-export.md) | Process documentation export | Accepted | Landed |
| [0144](0144-per-definition-history-ttl.md) | Per-definition history TTL — retention the model declares | Accepted | Landed |
| [0145](0145-developer-view-for-code-fields.md) | A Developer View for code-bearing fields | Accepted (amended) | Landed |
| [0146](0146-history-expiry-due-date-index.md) | History expiry as a due-date index — retention that scales with what is due | Accepted | Landed |
| [0147](0147-splitting-the-api-server-object.md) | Splitting the api Server object, without weakening the single writer | Accepted (amended) | Landed |
| [0148](0148-org-wide-brand-logo.md) | Org-wide brand logo | Accepted | Landed |
| [0149](0149-bounded-connector-call-budget.md) | A bounded outbound-call budget for every connector | Accepted (amended) | Landed |
| [0150](0150-preview-mail-provider-and-visible-incidents.md) | A preview mail provider, and incidents on the live diagram | Accepted (amended) | Landed |
| [0151](0151-incidents-beyond-the-live-diagram.md) | Incidents beyond the live diagram — the replay, the lists, and one shared action | Accepted | Landed |
| [0152](0152-rest-connector-oauth2.md) | OAuth2 client-credentials for the REST connector | Accepted | Landed |
| [0153](0153-scim-connector.md) | SCIM 2.0 provisioning connector | Accepted | Landed |
| [0154](0154-ldap-connector.md) | Generic LDAP connector | Accepted (amended) | Landed |
| [0155](0155-secret-shape-hints.md) | The Secrets panel says what a value has to be | Accepted | Landed |
| [0156](0156-in-process-vs-out-of-process-service-tasks.md) | In-process vs. out-of-process service tasks — where a step's work runs, and what we recommend | Superseded by ADR-0164 | Superseded |
| [0157](0157-worker-processes-supervision-and-console.md) | Every side-effecting task on a worker process — `atlas worker`, optional supervision, and a Workers console | Accepted | Landed |
| [0158](0158-a-connector-reference-that-explains-itself.md) | A connector reference that explains itself — and an incident you can actually resolve | Accepted | Landed |
| [0159](0159-manual-task-completion-audit.md) | Auditable manual task completion | Accepted | Landed |
| [0160](0160-fix-the-connector-from-the-incident.md) | Fix the connector from the incident | Accepted | Landed |
| [0161](0161-element-io-on-the-diagram.md) | What an element was handed, on the diagram | Accepted | Landed |
| [0162](0162-process-instance-migration.md) | Process instance migration | Accepted | Landed |
| [0163](0163-deleting-a-referenced-connector.md) | Deleting a connector deployed models still reference — and keeping a table inside its card | Accepted | Landed |
| [0164](0164-no-in-process-service-tasks.md) | No in-process service tasks — the core loop must never be able to get stuck | Accepted | Landed |
| [0165](0165-soap-connector.md) | SOAP / Web Services (WSDL) connector | Accepted | Landed |
| [0166](0166-active-directory-connector.md) | Active Directory connector | Accepted (amended) | Landed |
| [0167](0167-released-connectors-ship-in-the-marketplace.md) | A released connector ships in the marketplace | Accepted | Partial |
| [0168](0168-connector-work-on-a-worker.md) | Moving a connector onto a worker — where the task detail travels, and where the credential lives | Accepted | Landed |
| [0169](0169-incident-repair-forms.md) | A form on the incident — repairing an instance with named fields instead of raw JSON | Accepted | Landed |
| [0170](0170-adr-numbers-assigned-at-merge.md) | ADR numbers are assigned at merge, not on a branch | Accepted (amended) | Landed |
| [0171](0171-directory-file-connector.md) | A directory-file connector — LDIF and DSML | Accepted | Landed |
| [0172](0172-entra-id-connector.md) | A Microsoft Entra ID connector | Accepted (amended) | Landed |
| [0173](0173-generic-sql-connector.md) | Three SQL connectors, and the first kinds born on a worker | Accepted | Landed |
| [0174](0174-connector-payloads-are-the-input-mapping.md) | A connector task's input mappings are its outbound payload | Accepted | Landed |
| [0175](0175-replicated-partition-cells.md) | Replicated partition cells for horizontal scale-out | Proposed | Not started |
| [0176](0176-standards-boundary-and-runtime-contract.md) | Standards boundary and the Atlas runtime contract | Accepted | Landed |
| [0177](0177-reload-skips-the-deploy-gate.md) | Reload skips the deploy-time validation gate | Accepted | Landed |
| [0178](0178-responsibility-metadata-raci.md) | Responsibility metadata — RACI on the element, with R derived from the assignment | Proposed | Not started |
| [0179](0179-worker-job-history-in-clio.md) | A worker's job history lives in clio, not in Atlas | Accepted | Landed |
| [0180](0180-groups-as-members.md) | Groups as scope members | Accepted | Landed |
| [0181](0181-ad-connector-mock-mode.md) | Mock mode for the Active Directory connector | Accepted | Landed |
| [0182](0182-ad-default-offload.md) | Active Directory runs on a worker by default | Accepted | Landed |
| [0183](0183-the-modeler-asks-where-a-kind-runs.md) | The Modeler asks the server where an authored kind runs | Accepted | Landed |
| [0184](0184-grant-audit-log.md) | Grant audit log | Accepted (amended) | Landed |
| [0185](0185-live-group-membership.md) | Live group membership | Accepted | Landed |
| [0186](0186-embed-public-forms-cross-origin.md) | Embedding a public start form cross-origin (scoped CORS) | Accepted | Landed |
| [0187](0187-postgres-change-events.md) | Database change events — captured in the database, read on a worker, deduplicated in the engine | Proposed | Not started |
| [0188](0188-console-managed-sql-connectors.md) | A database is a Console entry, not a start parameter — and a worker is never a thing you create | Accepted | Landed |
| [0189](0189-panorama-architecture-modeling-and-live-overlays.md) | Panorama architecture modeling and live operational overlays | Accepted (amended) | Landed |
| [0190](0190-webscrape-feed-extraction.md) | Add explicit RSS and Atom extraction to the web-scraping connector | Accepted | Landed |
| [0191](0191-built-in-tls-listener.md) | TLS 1.3 in the binary — an optional listener with operator-supplied certificates | Accepted | Landed |
| [0192](0192-remedy-default-offload.md) | BMC Remedy runs on a worker by default | Accepted | Landed |
| [0193](0193-ad-mock-in-the-console.md) | The Active Directory mockup switch belongs in the Console | Accepted | Landed |
| [0194](0194-api-tokens.md) | API tokens — a credential a machine can actually be given | Accepted | Landed |
| [0195](0195-auth-on-by-default.md) | Requiring a login is the default | Accepted | Landed |
| [0196](0196-authenticated-mcp-transport.md) | The MCP transport is authenticated, and acts as its caller | Accepted | Landed |
| [0197](0197-login-throttle-and-audit-log.md) | A throttle on the login, and a security audit trail | Accepted | Landed |
| [0198](0198-metrics-behind-the-boundary.md) | The Prometheus exposition moves behind the boundary | Accepted | Landed |
| [0199](0199-route-access-classes.md) | Every mounted route declares its access class | Accepted | Landed |
| [0200](0200-mcp-oauth-resource-server.md) | Atlas as an OAuth resource server, so a hosted MCP client can connect | Accepted | Landed |
| [0201](0201-jira-connector.md) | Atlas Jira connector | Accepted | Landed |
| [0202](0202-atlas-manages-the-ad-mock-seed.md) | Atlas holds the AD mockup's starting entries | Accepted | Landed |
| [0203](0203-worker-execution-model.md) | Worker execution model and integration terminology | Accepted | Landed |
| [0204](0204-hosted-apps-on-an-isolated-origin.md) | Hosted apps — user HTML/JS served from an isolated origin | Proposed | Not started |
| [0205](0205-connector-ownership-and-event-delivery.md) | Who owns a connector, and who may use the events it brings in | Accepted | Landed |
| [0206](0206-ad-as-a-console-connector.md) | Active Directory is a connector you configure, not one you write into a model | Accepted | Landed |
| [0207](0207-worker-type-packaging.md) | Package Worker Types as signed external runtime artifacts | Accepted | Partial |
| [0208](0208-worker-type-packages.md) | Worker Type package contract, trust, and distribution | Accepted | Partial |
| [0209](0209-roles-per-endpoint-group.md) | Roles per endpoint group | Accepted | Landed |
| [0210](0210-federated-authentication.md) | Federated authentication | Accepted | Landed |
| [0211](0211-panorama-derived-landscape-mesh.md) | Panorama's derived landscape mesh and notation projections | Accepted (amended) | Landed |
| [0212](0212-element-template-applier.md) | The element-template applier, and what a template binding means in Atlas | Proposed | Not started |
| [0213](0213-ad-mock-directory-in-the-console.md) | The mock Active Directory is visible in the Console | Accepted | Landed |
| [0214](0214-jira-inbound-issue-watch.md) | Jira as an inbound event source — a polled issue watch, deduplicated per issue | Accepted | Landed |
| [0215](0215-modeler-playground.md) | The Modeler Playground — batch simulation and analysis of a draft | Accepted | Landed |
| [0216](0216-mockups-are-one-view.md) | Mockups are one view, not one per kind | Accepted | Partial |
| [0217](0217-openapi-mock-server.md) | A mock REST API served from an OpenAPI document | Accepted (amended) | Landed |
| [0218](0218-jira-default-offload.md) | Jira runs on a worker by default | Accepted | Landed |
| [0219](0219-variable-write-attribution.md) | Variable write attribution | Accepted | Landed |
| [0220](0220-checking-a-database-connector.md) | The Console may dial a database, and the engine still links no driver | Accepted | Landed |
| [0221](0221-sql-mock-mode.md) | A database task runs against seeded answers, not against a SQL engine | Accepted (amended) | Landed |
| [0222](0222-artifact-id-renames.md) | An artifact's id is its identity — renaming moves it, collisions are refused | Accepted | Landed |
| [0223](0223-jira-account-lookup.md) | Jira account lookup | Accepted | Landed |
| [0224](0224-sql-mock-journal.md) | A mockup run is visible, and it carries what the process bound | Accepted | Landed |
| [0225](0225-inbound-watch-budget.md) | An inbound watch has an hourly budget | Accepted | Landed |
| [0226](0226-start-events-are-triggers.md) | A start event is a trigger, and the one that fires is the one that starts | Accepted | Landed |
| [0227](0227-jira-read-bounds-and-progress.md) | A Jira read is bounded and moves forward | Accepted | Landed |
| [0228](0228-user-presence.md) | User presence in the Console | Accepted | Landed |
| [0229](0229-modeler-bar-hierarchy.md) | The Modeler's editor bar carries two acts and a menu | Accepted | Landed |
| [0230](0230-process-information-model.md) | The process information model — UML classes above BPMN's data objects | Accepted | Landed |
| [0231](0231-webscrape-structured-extraction.md) | Structured HTML extraction, richer feed entries, and a fetch that survives the real web | Accepted | Landed |
| [0232](0232-uml-model-import.md) | Importing a UML class diagram — reading what somebody else drew | Accepted | Landed |
| [0233](0233-in-process-connectors-refused.md) | Finish ADR-0164 — in-process connector work becomes a finite list, then nothing | Accepted | Landed |
| [0234](0234-google-inbound-watch.md) | Google Sheets and Drive as inbound event sources — a polled row watch and a polled folder watch | Accepted | Landed |
| [0235](0235-google-sheets-worker.md) | Google Sheets as a Worker Type — a spreadsheet is a process data source | Accepted | Landed |
| [0236](0236-repeating-non-interrupting-boundary-events.md) | A non-interrupting message or signal boundary event stays armed | Accepted | Landed |
| [0237](0237-class-canvas-on-diagram-js.md) | The class canvas on diagram-js | Accepted (amended) | Landed |
| [0238](0238-child-instance-index.md) | A reverse index from call activity to child instance | Accepted | Landed |
| [0239](0239-off-loop-queries.md) | Read-only queries run off the run loop, on a consistent view | Accepted | Landed |
| [0240](0240-modeler-variables-on-the-bar.md) | Variables stays on the Modeler's bar, as a pressed button with a shortcut | Accepted | Landed |
| [0241](0241-finding-an-instance.md) | Finding an instance — a key lookup and a per-definition index | Accepted | Landed |
| [0242](0242-one-route-table-for-the-shell.md) | One route table describes the shell | Proposed | Not started |
| [0243](0243-shared-ui-primitives.md) | The views are built from shared parts | Proposed | Not started |
| [0244](0244-searchable-variables.md) | Searchable variables — a declared value index | Accepted | Landed |
| [0245](0245-call-activity-drilldown.md) | The call activity's "+" is the way into the process it calls | Accepted | Landed |
| [0246](0246-tasks-call-activity-descent.md) | The Tasks app descends into a called process instead of navigating to it | Accepted | Landed |
| [0247](0247-instance-archive-search.md) | An instance that is gone is still findable | Accepted | Landed |
| [0248](0248-search-terms-are-literal.md) | A search term is literal, and widening is asked for | Accepted | Landed |
| [0249](0249-overlay-cancelled-tokens.md) | Cancelled tokens on the runtime overlay, and a deferred choice drawn once | Accepted | Landed |
| [0250](0250-documentation-is-markdown.md) | Documentation prose is Markdown, rendered by one closed renderer | Accepted | Landed |
| [0251](0251-adjust-a-deployed-diagram.md) | Adjusting a deployed definition's diagram without redeploying it | Accepted (amended) | Landed |
| [0252](0252-runtime-badges-clear-of-labels.md) | Runtime badges hang outside the shape, clear of its caption | Accepted | Landed |
| [0253](0253-agent-tool-calls-drive-adhoc-activation.md) | Agent tool calls drive ad-hoc activation — the toolbox is the model | Accepted | Landed |
| [0254](0254-agent-rounds-on-a-worker.md) | An agent round on a worker — the toolbox travels out, the tool calls travel back | Accepted | Landed |
| [0255](0255-agent-models-are-console-workers.md) | An agent model is a Console Worker — the one field that is not a secret | Accepted (amended) | Landed |
| [0256](0256-the-model-is-authored-the-provider-is-configured.md) | The model is authored, the provider is configured — and one call is a task | Accepted | Landed |
| [0257](0257-what-an-agent-may-read.md) | What an agent may read is authored, the way its reach already is | Accepted | Landed |
| [0258](0258-discord-worker.md) | Discord as a Worker Type — a process speaks in the channel the team already reads | Accepted | Landed |
| [0259](0259-data-object-lifecycle.md) | The data object lifecycle — what the BPMN data state resolves against | Accepted | Landed |
| [0260](0260-ai-form-generation.md) | A form is generated at design time, by the Worker an operator already configured | Accepted | Landed |
| [0261](0261-instances-on-an-element.md) | The diagram is the query — filtering instances by the element they sit on | Accepted | Landed |
| [0262](0262-discord-inbound-watch.md) | Discord as an inbound event source — a channel is a log, and a snowflake is its sequence | Accepted (amended) | Landed |
| [0263](0263-form-runtime-brand-theming.md) | The brand palette reaches the form runtime | Accepted | Landed |
| [0264](0264-row-watch-mark-per-watch.md) | A row watch's idempotency mark is its own, and the cursor is why that needs no migration | Accepted | Landed |
| [0265](0265-login-off-the-run-loop.md) | Signing in does not wait for the run loop | Accepted | Landed |
| [0266](0266-stats-and-incidents-off-the-loop.md) | The runtime counts leave the run loop, and take the write paths with them | Accepted | Landed |
| [0267](0267-console-speaks-german-first.md) | The console speaks German first, through a catalogue rather than a rewrite | Accepted | Landed |
| [0268](0268-task-folders-are-saved-filters.md) | Task folders are saved filters, stored as rules and generated into FEEL | Accepted | Landed |
| [0269](0269-atlas-namespace-deploy-warning.md) | The engine stays namespace-blind, and the deploy says so | Accepted | Landed |
| [0270](0270-bounded-job-polling.md) | A poll costs a page, not a backlog | Accepted | Landed |
| [0271](0271-durable-continuation.md) | A batch persists the work it still owes | Accepted | Landed |
| [0272](0272-execution-budget.md) | One token may not hold the writer forever | Accepted | Landed |
| [0273](0273-gateway-routing-incident.md) | A gateway that cannot route parks, it does not complete | Accepted | Landed |
| [0274](0274-in-process-job-leases.md) | The in-process runner claims what it works | Accepted | Landed |
| [0275](0275-instance-visibility.md) | Reading a running instance is an object question | Accepted | Landed |
| [0276](0276-iteration-budget.md) | A loop's size is checked before it is built | Accepted | Landed |
| [0277](0277-join-scope-identity.md) | A join synchronizes within its own execution scope | Accepted | Landed |
| [0278](0278-object-authorization.md) | Filing a deployment into a project is a write on that project | Accepted | Landed |
| [0279](0279-precomputed-join-reachability.md) | Topology is compiled, including the join's ancestors | Accepted | Landed |
| [0280](0280-prove-the-prefix.md) | Recovery proves its prefix or refuses to start | Accepted | Landed |
| [0281](0281-session-role-revocation.md) | A role change takes effect on the next request, not the next login | Accepted | Landed |
| [0282](0282-store-registry.md) | One inventory of what is on disk, and what a backup owes it | Accepted | Landed |
| [0283](0283-strict-log-corruption.md) | Only the end of the active segment may be torn | Accepted | Landed |
| [0284](0284-transactional-child-view.md) | A cancellation sees the children created in its own batch | Accepted (amended) | Landed |
| [0285](0285-wal-batch-envelope.md) | A batch is one framed unit in the log | Accepted | Landed |
| [0286](0286-a-list-carries-its-own-search.md) | A list carries its own search | Accepted | Landed |
| [0287](0287-create-the-worker-from-the-incident.md) | Create the worker from the incident, and run the deploy preflight on every deploy path | Accepted | Landed |
| [0288](0288-agent-commit-attribution.md) | An agent's commit is authored by the person who asked for it | Deprecated | Not started |
| [0289](0289-worker-type-setup-in-the-panel.md) | A Worker Type carries its own setup, in the panel where it is chosen | Accepted | Landed |
| [0290](0290-per-flow-join-counting.md) | A join counts tokens per incoming flow | Accepted | Landed |
| [0291](0291-one-place-for-budgets.md) | One place names every resource budget, and one way sets them | Accepted | Landed |
| [0292](0292-mim-import-worksheet.md) | A MIM import hands over its rows as data, and counts them as work | Accepted | Landed |
| [0293](0293-open-questions-in-records-expire.md) | A record that rests on an open question says so, and the question expires | Accepted | Landed |
| [0294](0294-a-variable-is-a-record.md) | A variable is a record, a collection is a loop's harvest — two budgets | Accepted (amended) | Landed |
| [0295](0295-migration-reindexes-searchable-variables.md) | A migration re-indexes what its target declares | Accepted | Landed |
| [0296](0296-a-loop-records-its-element.md) | A loop records the element it produced, not the collection so far | Accepted (amended) | Landed |
| [0297](0297-confine-internal-worker-token.md) | Confine the internal worker token to the worker protocol | Accepted | Landed |
| [0298](0298-two-states-for-a-record.md) | A record has two states — whether the decision holds, and whether it is built | Accepted | Landed |
| [0299](0299-worker-type-admission-criteria.md) | What earns a Worker Type — admission criteria for a new kind | Proposed | Not started |
| [0300](0300-openapi-element-templates.md) | An OpenAPI document as element templates | Accepted | Landed |
| [0301](0301-derive-the-model-from-the-processes.md) | Derive the information model from the processes that use it | Accepted | Landed |
| [0302](0302-withdrawing-commit-attribution.md) | The repository stops rewriting who authored an agent's commit | Accepted | Landed |
| [0303](0303-script-sandbox-isolation.md) | Isolate general-purpose script tasks inside a restrictive OS sandbox | Accepted | Landed |
| [0304](0304-a-capability-says-when-it-was-last-confirmed.md) | A capability record says when somebody last confirmed it | Accepted | Landed |
| [0305](0305-business-capabilities-and-value-streams.md) | Business capabilities and value streams as design-time records | Accepted | Partial |
| [0306](0306-a-lifecycle-may-take-its-states-from-an-enumeration.md) | A lifecycle may take its states from an «enumeration» | Accepted | Landed |
| [0307](0307-the-milestone-event-compiles.md) | The milestone event compiles | Accepted | Landed |
| [0308](0308-panorama-binds-the-capability-register.md) | Panorama binds the capability register | Accepted | Landed |
| [0309](0309-measuring-a-capability.md) | Measuring a capability | Accepted | Landed |
| [0310](0310-read-the-difference-between-what-is-built-and-what-is-planned.md) | Read the difference between what is built and what is planned | Accepted | Landed |
| [0311](0311-portal-approval-page.md) | The approver decides on a page of their own, in the customer's colours | Accepted | Landed |
| [0312](0312-portal-catalogue-order-inventory.md) | Catalogue, order, inventory — three models, not one | Accepted (amended) | Partial |
| [0313](0313-portal-language-follows-the-browser.md) | The portal follows the browser's language; the console still does not | Accepted | Partial |
| [0314](0314-portal-personal-data.md) | Personal data in the portal — a reference by default, a destroyable key for the rest | Accepted (amended) | Partial |
| [0315](0315-portal-roles-and-responsibilities.md) | Who runs the portal — a role for the operation, a catalogue for the object | Accepted | Partial |
| [0316](0316-portal-theme-per-catalogue.md) | A theme belongs to a catalogue, the sign-in screen belongs to the operator | Accepted | Landed |
| [0317](0317-task-commands-are-an-object-question.md) | Acting on a user task is an object question | Accepted | Landed |
| [0318](0318-user-task-assignment-expressions.md) | A user task's assignment may be an expression | Accepted | Landed |
| [0319](0319-durable-versioned-decision-deployments.md) | Durable, versioned decision deployments — and `latest` resolved when a process is deployed | Accepted | Landed |
| [0320](0320-the-decision-editor-is-a-page.md) | The decision editor is a page, not an overlay | Accepted | Landed |
| [0321](0321-decision-drafts.md) | A decision has a draft, and Save stops writing the model | Accepted | Landed |
| [0322](0322-deploying-one-decision.md) | One decision can be deployed on its own, from the editor | Accepted | Landed |
| [0323](0323-co-editing-a-decision.md) | Two people can edit one decision together, and the lock is the decision | Accepted | Landed |
| [0324](0324-decision-documentation.md) | A decision is published as its own document | Accepted | Landed |
| [0325](0325-dmn-diagram-is-completed-on-read.md) | A DMN model's diagram is completed on read, and can be re-laid on request | Accepted | Landed |
| [0326](0326-trying-a-decision-before-it-runs.md) | A decision can be tried against sample inputs before anything is deployed | Accepted | Landed |
| [0327](0327-a-deployed-decision-satisfies-a-latest-bound-task.md) | A deployed decision satisfies a latest-bound business rule task | Accepted | Landed |
| [0328](0328-the-process-document-shows-the-decision-a-task-runs.md) | The process document shows the decision a business rule task runs | Accepted | Landed |
| [0329](0329-a-decision-deployment-is-not-deletable.md) | A decision deployment is not deletable, and what has to be true before it is | Accepted | Landed |
| [0330](0330-a-model-with-no-reference-stays-findable.md) | A model with no reference stays findable | Accepted | Landed |
| [0331](0331-deleting-a-dmn-reference-says-what-it-breaks.md) | Deleting a DMN reference says what it would break | Accepted | Landed |
| [0332](0332-entra-directory-provisioning.md) | Accounts and groups are pulled from Entra by delta query, and the first run writes nothing | Accepted (amended) | Landed |
| [0333](0333-inventory-commissioning-load.md) | The inventory is taken before it is enforced, and what it records says Atlas did not grant it | Accepted | Landed |
| [0334](0334-reconciliation.md) | Reconciliation reads absence as a finding, and only inside a scope somebody promised was complete | Accepted | Landed |
| [0335](0335-starting-an-instance-returns-its-key.md) | Starting an instance returns its key | Accepted | Partial |
| [0336](0336-cleaning-up-the-decision-store.md) | Cleaning up the decision store | Accepted (amended) | Landed |
| [0337](0337-incident-floods.md) | An incident flood is read by cause and resolved in bulk | Accepted | Landed |
| [0338](0338-where-a-business-object-is-used.md) | Where a business object is used | Accepted | Landed |
| [0339](0339-the-definition-key-space-never-goes-backwards.md) | The definition key space never goes backwards | Accepted | Landed |
| [0340](0340-worker-circuit-breaker.md) | An outage stops at the worker, not at every token | Accepted (amended) | Landed |
| [0341](0341-access-recertification.md) | Recertification asks whether a right is still justified, and refuses to let silence answer | Accepted | Landed |
| [0342](0342-conflicting-rights.md) | A conflict is a fact about a pair, and no rule can say which half is wrong | Accepted | Landed |
| [0343](0343-pending-work.md) | A reminder has to be able to ask about somebody else, and a person must not | Accepted | Landed |
| [0344](0344-time-bounded-entitlements.md) | A right may carry an end, and an end that has passed is a debt rather than a fact | Accepted | Landed |
| [0345](0345-the-job-type-index-space-never-goes-backwards.md) | The job-type index space never goes backwards | Accepted | Landed |
| [0346](0346-entitlement-history.md) | The remedy must not destroy the evidence, so a hold that ends leaves a row | Accepted | Landed |
| [0347](0347-product-eligibility.md) | A product may narrow its catalogue's audience, because a person only ever sees one catalogue | Accepted | Landed |
| [0348](0348-favourites.md) | A favourite is a bookmark, so it stores an id and resolves nothing | Accepted | Landed |
| [0349](0349-ordering-for-others.md) | Whose name an order may carry is a question Atlas must ask, and a hierarchy it must not invent | Accepted (amended) | Landed |
| [0350](0350-a-write-arrow-may-set-several-members.md) | A write arrow may set several members at once | Accepted | Landed |
| [0351](0351-an-enumeration-says-which-values-a-member-may-take.md) | An «enumeration» says which values a member may take | Accepted | Landed |
| [0352](0352-draw-a-relationship-from-the-class-it-starts-at.md) | Draw a relationship from the class it starts at | Accepted | Landed |
| [0353](0353-product-usage.md) | The catalogue answers forwards, and the person who maintains a service asks backwards | Accepted | Landed |
| [0354](0354-approval-list-order.md) | An approval list is a work list, so it starts where nobody has looked | Accepted | Landed |
| [0355](0355-catalogue-search.md) | A catalogue is searched over words it carries, in the browser, and a hit says where it lives | Accepted | Landed |
| [0356](0356-person-picker.md) | The recipient is picked from the directory Atlas already publishes, and a name nobody holds is the caller's mistake | Accepted | Landed |
| [0357](0357-a-portable-backup-does-not-overwrite-another-installations-identity.md) | A portable backup does not overwrite another installation's identity | Accepted | Landed |
| [0358](0358-order-line-configuration.md) | A product names one Atlas form, and the order line carries the answers | Accepted | Landed |
| [0359](0359-amending-an-order-line.md) | A position can be withdrawn on its own and its details corrected; what is held is never changed in place | Accepted | Landed |
| [0360](0360-product-category.md) | A category is a heading a product writes on itself, not a thing the catalogue owns | Accepted (amended) | Landed |
| [0361](0361-product-price.md) | A price is a sentence the catalogue writes, frozen like a rule and computed by nothing | Accepted | Landed |
| [0362](0362-collective-approval.md) | One decision covers a request; the engine still completes one task per line | Accepted | Landed |
| [0363](0363-the-drawing-says-which-members-are-used.md) | The drawing says which members are used | Accepted | Landed |
| [0364](0364-the-verdict-is-served-not-duplicated.md) | The verdict is served, not duplicated | Accepted | Landed |
| [0365](0365-a-number-is-a-counter-or-a-walk.md) | A number an operations view states is a counter or a walk, never the length of a page | Accepted | Landed |
| [0366](0366-the-live-diagram-counts-every-parked-token.md) | The live diagram counts every parked token, not the ones a bounded scan reached | Accepted | Landed |
| [0367](0367-directory-photo.md) | A directory photo arrives the way every other directory fact does | Accepted | Landed |
| [0368](0368-user-avatar.md) | A picture of a person belongs to the account, in two provenances and one place | Accepted (amended) | Landed |
| [0369](0369-cross-instance-message-addressing.md) | Addressing and the envelope for a message that leaves the node | Accepted | Not started |
| [0370](0370-durable-message-buffer.md) | A published message waits for its subscriber | Accepted (amended) | Partial |
| [0371](0371-participant-binds-a-published-interface.md) | A participant names an interface; the server says which node | Proposed | Not started |
| [0372](0372-peer-message-delivery-worker.md) | Delivering a message to another node is a worker's job | Accepted | Not started |
| [0373](0373-published-process-interface.md) | A process publishes an interface, not its model | Accepted (amended) | Partial |
| [0374](0374-white-box-participant.md) | The white box is a cached contract, not a live look inside | Proposed | Not started |
| [0375](0375-whats-new-in-go.md) | The feed generator is Go, so the Go checks stop needing Node | Superseded by ADR-0444 | Superseded |
| [0376](0376-catalogue-maintenance-over-mcp.md) | A product manager maintains the catalogue over MCP | Accepted | Landed |
| [0377](0377-portal-without-identity.md) | With nobody to be, the portal shows a catalogue and refuses an order | Accepted | Landed |
| [0378](0378-a-capped-listing-answers-with-a-page.md) | A capped listing answers with a page, not with an array | Accepted | Landed |
| [0379](0379-dmn-version-follows-the-document.md) | A DMN document's own namespace decides which DMN version reads and writes it | Accepted | Landed |
| [0380](0380-a-commitment-is-checked-against-what-the-process-does.md) | A commitment is checked against what the process actually does | Proposed | Not started |
| [0381](0381-a-problem-aggregates-incidents.md) | A problem is an aggregation over incidents, not a BPMN element | Proposed | Not started |
| [0382](0382-whole-store-reads-leave-the-writer.md) | Whole-store reads leave the writer, and the store is sized for what it holds | Accepted | Landed |
| [0383](0383-portal-level-names.md) | A position's level is read from the graph once, and a root with no parts is not a bundle | Accepted (amended) | Landed |
| [0384](0384-order-position-key.md) | A position is a product and the shape of it, and it says so in its own key | Accepted | Landed |
| [0385](0385-a-decision-is-addressed-by-both-of-its-names.md) | A decision is addressed by both of its names | Accepted | Landed |
| [0386](0386-a-decision-result-keeps-its-declared-type.md) | A decision result keeps the type the model declares for it | Accepted | Landed |
| [0387](0387-the-catalogue-against-the-standards-boundary.md) | The catalogue keeps its own model, and answers to TMF620 at the boundary | Proposed | Not started |
| [0388](0388-a-call-that-can-only-be-null-is-refused-at-deploy.md) | A call that can only be null is refused at deploy | Accepted (amended) | Landed |
| [0389](0389-forked-instance-migration.md) | Forked instance migration | Accepted | Landed |
| [0390](0390-position-progress.md) | The orderer is told where their position stands, from a route of their own | Accepted | Landed |
| [0391](0391-product-picture.md) | A product is shown, and its picture is not part of what was promised | Accepted (amended) | Landed |
| [0392](0392-the-same-refusal-at-every-door-that-already-refuses.md) | The same refusal at every door that already refuses | Accepted | Landed |
| [0393](0393-a-rule-added-later-is-a-gate-on-deploy.md) | A rule the compiler gains later is a gate on deploy, whatever stage it lives in | Accepted | Landed |
| [0394](0394-approval-in-the-inbox.md) | An approval is read and decided where the work already is | Accepted | Landed |
| [0395](0395-product-construction-kit.md) | A product's structure is assembled per product, not related pairwise | Accepted | Landed |
| [0396](0396-catalogue-on-the-starmap.md) | The service catalogue is drawn on the starmap, as derived fact | Accepted (amended) | Landed |
| [0397](0397-enforce-the-orderable-window.md) | The orderable window is enforced when an order is placed | Accepted | Landed |
| [0398](0398-a-business-rule-task-can-call-a-decision-service.md) | A business rule task can call a decision service | Accepted | Landed |
| [0399](0399-portal-carries-its-own-sign-in.md) | The service portal carries its own sign-in | Accepted | Landed |
| [0400](0400-an-edge-that-was-taken-is-not-an-edge-that-was-declared.md) | An edge that was taken is not an edge that was declared | Accepted | Partial |
| [0401](0401-graph-identity-across-several-logs.md) | What a node is called when there is more than one log | Accepted | Partial |
| [0402](0402-one-estate-several-nodes.md) | One estate, several nodes — a starmap stitched from subgraphs | Accepted (amended) | Landed |
| [0403](0403-the-estate-graph-is-derived-from-the-log.md) | The estate graph is derived from the log, never the log from the graph | Accepted (amended) | Landed |
| [0404](0404-the-whole-graph-can-be-walked.md) | The whole graph can be walked, in a projection with a stated scope | Accepted | Partial |
| [0405](0405-a-decision-is-shown-rather-than-described.md) | A decision is shown, not described | Accepted | Landed |
| [0406](0406-decision-service-is-drawn-around-its-members.md) | A decision service is drawn, and drawn around its members | Accepted | Landed |
| [0407](0407-requirements-as-design-time-records.md) | Requirements as design-time records, attached by a declared edge | Proposed | Not started |
| [0408](0408-portal-shows-no-process-links-per-position.md) | The portal's order rows carry one link into a process, not three | Accepted | Landed |
| [0409](0409-the-archive-substrate-waits-its-schema-does-not.md) | The archive substrate waits, its schema does not | Accepted | Landed |
| [0410](0410-a-peer-credential-carries-the-reach-a-membership-cannot-give-it.md) | A peer credential carries the reach a membership cannot give it | Accepted | Landed |
| [0411](0411-system-processes-call-atlas-directly.md) | The shipped system processes call Atlas as REST connector tasks, told their own address | Accepted | Landed |
| [0412](0412-translatable-catalogue-headings.md) | A catalogue heading is a key that groups and a wording per language that shows | Accepted (amended) | Landed |
| [0413](0413-a-language-tag-is-checked-where-it-is-written.md) | A language tag is checked where it is written, and nowhere else | Accepted (amended) | Landed |
| [0414](0414-a-missing-translation-is-reported-not-refused.md) | A missing translation is reported, not refused | Accepted | Landed |
| [0415](0415-the-portal-offers-the-catalogues-languages.md) | The portal offers the languages its catalogue is kept in | Accepted | Landed |
| [0416](0416-the-shop-shows-an-orders-open-tasks.md) | The shop shows an order's open tasks, and the order records the instances that work it | Accepted | Landed |
| [0417](0417-the-shop-and-tasks-are-one-column-wide-on-a-narrow-screen.md) | The shop and Tasks are one column wide on a narrow screen | Accepted | Landed |
| [0418](0418-a-withdrawn-ordered-right-goes-back-through-its-order.md) | A withdrawn ordered right goes back through its order | Accepted | Landed |
| [0419](0419-a-declared-type-is-honoured-at-the-decision-boundary.md) | A declared type is honoured at the decision boundary | Accepted | Landed |
| [0420](0420-one-graph-model-several-projections.md) | One graph model, several projections, and a successor view built beside the starmap | Accepted (amended) | Partial |
| [0421](0421-a-task-is-listed-to-whoever-it-was-addressed-to.md) | A task is listed to whoever it was addressed to | Accepted | Landed |
| [0422](0422-who-decided-is-recorded.md) | Who decided is recorded, on the task, the order and the right | Accepted | Landed |
| [0423](0423-a-business-rule-task-chooses-its-decision-version.md) | A business rule task follows the newest decision when it runs, or the version it names | Accepted | Landed |
| [0424](0424-a-playground-rule-can-demand-the-cases-it-speaks-about.md) | A Playground rule can demand the cases it speaks about | Proposed | Not started |
| [0425](0425-a-product-lifecycle-is-one-process-with-message-triggers.md) | A product's lifecycle is one process, and each operation is a message start it is triggered at | Accepted | Landed |
| [0426](0426-an-untriggered-create-never-seeds-several-start-events.md) | An untriggered create never seeds several start events | Accepted | Landed |
| [0427](0427-converting-a-product-to-a-lifecycle-process.md) | Converting a product to a lifecycle process keeps the old processes alive until nothing needs them | Accepted (amended) | Landed |
| [0428](0428-a-product-lifecycle-may-run-as-one-instance-per-position.md) | A product lifecycle may run as one instance per position, and its later operations are delivered to that instance | Accepted (amended) | Landed |
| [0429](0429-product-actions-are-commands-with-published-outcomes.md) | A product declares its actions, each a command whose outcome is a fact published beyond Atlas | Accepted (amended) | Partial |
| [0430](0430-the-event-feed-has-its-own-role-and-token-scope.md) | The event feed has its own role and its own token scope | Accepted | Landed |
| [0431](0431-system-processes-announce-their-facts-as-signals.md) | A system process announces its facts as signals | Accepted | Landed |
| [0432](0432-the-event-feed-is-narrowed-by-the-catalogue-that-maintains-the-product.md) | The event feed is narrowed by the catalogue that maintains the product | Accepted | Landed |
| [0433](0433-the-event-feed-is-pushed-to-a-cloudevents-endpoint.md) | The event feed is pushed to a CloudEvents endpoint | Accepted | Landed |
| [0434](0434-the-catalogue-can-be-switched-off.md) | The catalogue can be switched off, and switching it off removes a surface, not a semantics | Accepted | Landed |
| [0435](0435-one-catalogue-of-the-events-atlas-emits.md) | Atlas keeps one catalogue of the events it emits | Accepted | Partial |
| [0436](0436-a-catalogue-is-imported-as-one-document.md) | A catalogue is imported as one document | Accepted | Landed |
| [0437](0437-a-package-is-imported-from-the-command-line.md) | A package is imported from the command line | Accepted | Landed |
| [0438](0438-mailbox-worker.md) | The mail Worker reads its mailbox — an inbound watch, mailbox operations, and who may use them | Accepted | Landed |
| [0439](0439-supervised-workers-end-with-the-server.md) | On Windows, a supervised worker ends with the server, however the server ends | Accepted | Landed |
| [0440](0440-worker-runs-jobs-concurrently.md) | A worker runs the jobs of one type concurrently, up to the places it has free | Accepted (amended) | Landed |
| [0441](0441-a-position-s-answers-reach-its-processes.md) | A position's answers reach its processes | Accepted | Landed |
| [0442](0442-s3-object-store-worker.md) | An S3 Worker Type — a process puts a file down, finds it again, and hands it out | Accepted | Landed |
| [0443](0443-publishing-warns-about-answers-in-the-clear.md) | Publishing warns about answers in the clear | Accepted | Landed |
| [0444](0444-release-notes-from-the-changelog.md) | The Console shows the CHANGELOG as release notes, read while the server runs | Accepted | Landed |
| [0445](0445-feel-assistant.md) | A FEEL expression is written in a conversation, and checked by the engine before anybody reads it | Accepted | Landed |
| [0446](0446-the-messages-deployed-models-send-and-receive.md) | Atlas shows the messages its deployed models send and receive | Accepted | Landed |
| [0447](0447-the-signals-deployed-models-throw-and-receive.md) | Atlas shows the signals its deployed models throw and receive | Accepted | Landed |
| [0448](0448-trusted-proxies.md) | Trusted proxies — the client's address behind a load balancer, and the health check that is not news | Accepted | Landed |
| [0449](0449-a-wizard-is-a-subprocess-one-filler-walks-through.md) | A wizard is a subprocess one filler walks through | Accepted (amended) | Landed |
| [0450](0450-a-scope-drains-only-when-no-token-is-in-transit.md) | A scope drains only when no token is in transit into it | Accepted | Landed |
| [0451](0451-catalogue-export.md) | A catalogue is exported as the document it is imported as | Accepted | Landed |
| [0452](0452-modeler-shows-its-version.md) | The Modeler says which version it shows, and Deploy saves the draft | Accepted | Landed |
| [0453](0453-application-values-per-installation.md) | An application holds its values per installation, and a constant binds to one by name | Accepted (amended) | Landed |
| [0454](0454-process-constants.md) | Process constants are seeded with every instance and written by nothing else | Accepted (amended) | Landed |
| [0455](0455-start-variable-defaults.md) | A start variable's default is what an instance starts with when its start did not supply it | Accepted | Landed |
| [0456](0456-constant-namespaces.md) | Constants the installation holds are read under the namespace that holds them, and the installation holds its own | Accepted | Landed |
| [0457](0457-modeler-xml-source.md) | The Modeler shows a model's source and applies a correction to it | Accepted | Landed |
| [0458](0458-powershell-param-block.md) | A PowerShell script runs unchanged in Atlas and at a prompt | Accepted | Landed |
| [0459](0459-display-preferences-per-user.md) | How a person reads — number format, time zone and language, per user | Proposed | Not started |
| [0460](0460-diagram-shortcuts.md) | Favourite and recent diagrams are one record per account, resolved at read time | Accepted | Landed |
| [0461](0461-script-bpmn-errors.md) | A script throws a BPMN error by giving its error a code the process catches | Accepted | Landed |
| [0462](0462-exchange-worker.md) | A Microsoft Exchange Worker Type — mailbox administration as named operations, online and on-premises | Accepted (amended) | Landed |
| [0463](0463-teams-phone-worker.md) | A Microsoft Teams Phone Worker Type for voice apps and their resource accounts | Accepted (amended) | Landed |
| [0464](0464-windows-system-proxy.md) | Outbound HTTP follows the Windows proxy settings, the way .NET does | Accepted | Landed |
| [0465](0465-form-doors.md) | A step's form is opened from the step, and the way back links it | Accepted (amended) | Landed |
| [0466](0466-start-view-groups-and-favourites.md) | The Start view groups by application and keeps favourites per person | Accepted | Landed |
| [0467](0467-application-package-export.md) | An application and its shop move as a package, and an import asks before it replaces | Accepted (amended) | Landed |
| [0468](0468-deleting-an-application-with-its-contents.md) | Deleting an application with everything it owns | Accepted | Landed |
| [0469](0469-catalogue-purge.md) | An administrator can delete a catalogue for good, unless the server opts out | Accepted | Landed |
| [0470](0470-the-line-manager-is-on-the-account.md) | The line manager is a reference on the account | Accepted | Landed |
| [0471](0471-release-architecture-sketch.md) | A release carries its architecture sketch, and a worker publishes it to Confluence | Accepted (amended) | Partial |
| [0472](0472-event-log.md) | Atlas keeps a log of the signals and messages that were sent | Accepted (2026-10-22) | Landed |
| [0473](0473-form-remote-data-sources.md) | A form looks remote data up through an ephemeral worker query | Accepted (amended) | Landed |
| [0474](0474-readable-element-ids.md) | Readable ids for new BPMN elements | Accepted (amended) | Landed |
| [0475](0475-identity-aware-worker-execution.md) | Identity-aware Worker execution and policy-based authorization | Proposed | Partial |
| [0476](0476-google-contacts-worker.md) | A Google Contacts Worker Type — a process finds, keeps and labels the people it works with | Accepted | Landed |
| [0477](0477-last-login-day.md) | The roster says on which day an account last signed in | Accepted | Landed |
| [0478](0478-mail-documents-leave-the-mailbox.md) | A mail's documents leave the mailbox — forward, get-attachment, export-attachment, and what inspects them first | Accepted | Landed |
| [0479](0479-paperless-ngx-worker.md) | Paperless-ngx Worker with reference-only document handling | Proposed | Not started |
| [0480](0480-technical-capability-contract.md) | Technical capability claims on Worker Type operations | Accepted | Partial |
| [0481](0481-storage-guard.md) | A storage reserve, and an engine that halts on a failed write | Accepted | Landed |
| [0482](0482-capability-aware-binding-and-routing.md) | Capability-aware BPMN binding and deterministic authorized Worker selection | Proposed | Not started |
| [0483](0483-technical-capability-conformance-governance.md) | Technical capability contract publication and conformance governance | Accepted | Partial |
| [0484](0484-sharepoint-mock-mode.md) | A mockup provider for the SharePoint Worker Type | Accepted | Landed |
| [0485](0485-technical-capability-semantics.md) | Versioned semantic contracts for technical capabilities | Accepted | Partial |
| [0486](0486-operator-history-purge-and-compaction.md) | Deleting finished instances and compacting the WAL on an operator's request | Accepted | Landed |
| [0487](0487-mail-templates.md) | A mail text is a template in the language form text views already speak | Accepted | Landed |
| [0488](0488-checkpoint-verdicts-are-remembered.md) | A checkpoint's verdict is remembered, not re-read on every scrape | Accepted | Landed |
| [0489](0489-mail-html-view.md) | A received mail's HTML body, read on request and shown in a task form | Accepted | Landed |
| [0490](0490-carddav-worker.md) | A CardDAV Worker Type — a process finds, keeps and labels contacts in any CardDAV address book | Accepted | Landed |
| [0491](0491-service-content-from-an-external-source.md) | A service's content may come from an external source, copied into the draft and frozen with the release | Accepted (amended) | Partial |
| [0492](0492-controlled-worker-rebinding.md) | Controlled configured-Worker rebinding without process redeployment | Proposed | Not started |
| [0493](0493-diagrams-scope.md) | A diagrams scope for systems that show processes elsewhere | Proposed (amended) | Partial |
| [0494](0494-delegated-form-lookups.md) | A form looks up the asking person's own address book through their linked account | Proposed | Not started |
| [0495](0495-layered-release-architecture.md) | A release's architecture is drawn in layers, from what Atlas already holds | Accepted (amended) | Partial |
| [0496](0496-operations-heatmap.md) | The Operations heatmap counts arrows and splits a task's time | Accepted | Landed |
| [0497](0497-console-locales-one-file-each.md) | The console's languages are one file each, and none ships incomplete | Accepted | Landed |
| [0498](0498-wikiwikibangbang-worker.md) | A wikiwikibangbang Worker Type — a process opens and moves tasks, and creates, reads and extends pages in a wikiwikibangbang wiki | Accepted | Landed |
| [0499](0499-blueprint-registry-and-distribution.md) | atlas hub — open Blueprint registries for process applications | Accepted | Partial |
| [0500](0500-playground-data-from-history-and-model.md) | Playground data is profiled from history and proposed from the model, and the sandbox checks both | Proposed | Not started |
| [0501](0501-playground-data-run.md) | A data run checks a whole file against a model in throwaway sandboxes, and hands the file back | Proposed | Partial |
| [0502](0502-admin-profiling.md) | An administrator profiles the running server through the API | Accepted | Landed |
| [0503](0503-mail-reply-routing.md) | A customer's reply finds the process that wrote to them | Proposed | Not started |
| [0504](0504-what-a-mail-reply-proves.md) | What a mail reply proves, and what a decision may rest on | Proposed | Not started |
| [0505](0505-every-topic-folds.md) | Every topic of a Console page folds, the same way, and the browser remembers | Accepted (amended) | Landed |
| [0506](0506-marketplace-catalogue-bundles-and-updates.md) | atlas hub catalogue bundles and opt-in updates | Proposed | Not started |
| [0507](0507-ui-appearance-modes.md) | Appearance mode is a personal preference, not an organisation brand | Proposed | Partial |
| [0508](0508-scope-aware-messaging-and-compensation.md) | Scope-aware messaging, event-subprocess runs and compensation from an event subprocess | Accepted | Landed |
| [0509](0509-cockpit-appearance-skin.md) | A gamified cockpit skin as an opt-in appearance | Proposed | Partial |
| [0510](0510-tasks-for-a-connected-system.md) | Tasks for a connected system — facts on the feed, a scope to list them, a grant to work them, and one's own groups | Proposed | Partial |
| [0511](0511-form-options-from-a-decision.md) | A form field takes its options from a decision | Accepted | Landed |
| [0512](0512-connected-systems.md) | Connected systems — an administrator connects another system with one approval, chooses what it may read, and its people follow without a consent screen of their own | Accepted | Landed |
| [0513](0513-native-model-dialect-and-vendor-compatibility.md) | Native atlas authoring with versioned vendor-format compatibility | Proposed | Not started |
| [0514](0514-mobile-first-tasks-start-and-incident-triage.md) | Mobile-first Tasks, Process Start and incident triage share one adaptive experience | Accepted | Partial |
| [0515](0515-service-reporting-and-customer-views.md) | A product promises a delivery time, and three people may read how it was kept | Accepted | Partial |
| [0516](0516-scoped-authenticated-process-start.md) | Scoped authenticated process starts for task users | Accepted | Landed |
| [0517](0517-scalable-instance-replay.md) | Bounded instance history and causal detail replay | Accepted | Partial |
| [0518](0518-mi-history-legacy-rebuild.md) | Rebuilding the multi-instance history index for stores that predate it | Accepted | Landed |
| [0519](0519-name-availability-check.md) | A name field checks live whether a name is still free | Accepted (amended) | Landed |
| [0520](0520-process-places-an-order.md) | A process places an order in the name of its application | Accepted | Landed |
| [0521](0521-command-by-recipient.md) | A process commands what a person holds, without reading what they hold | Accepted | Landed |
| [0522](0522-several-catalogues-per-person.md) | A person sees every catalogue they are the audience for | Proposed | Partial |
| [0523](0523-user-task-answered-by-link.md) | A user task can be answered through a link a mail carries | Accepted | Landed |
| [0524](0524-marktleistung-and-service.md) | A structured catalogue declares Marktleistung and service, and files them under capabilities | Accepted | Landed |
| [0525](0525-shop-tile-layout.md) | A catalogue chooses the shop's layout, and a product names its icon | Proposed | Partial |
| [0526](0526-password-set-by-its-owner.md) | A password is set by its owner, through a one-time link | Accepted | Landed |
| [0527](0527-business-object-capability-vocabulary.md) | A capability vocabulary for CRM, ERP and finance, with idempotent writes as its admission rule | Proposed | Not started |
| [0528](0528-application-bundle-architecture.md) | What an application bundle carries of the architecture, and where the capability map lives | Accepted | Landed |
| [0529](0529-datatrans-payment-worker.md) | Card payments through a Datatrans Worker Type | Proposed | Not started |
| [0530](0530-compare-process-versions.md) | Comparing two versions of a process, element by element | Accepted | Landed |
| [0531](0531-entra-subscribed-skus.md) | The Entra Worker reads the tenant's licence subscriptions and the last sign-in | Accepted | Landed |
| [0532](0532-exchange-room-lists-and-places.md) | Rooms Outlook can find — room lists and Places metadata in the Exchange Worker | Accepted | Landed |
| [0533](0533-modeler-walks-and-restores-versions.md) | The Modeler walks a process's versions and restores one as the draft | Accepted | Landed |
| [0534](0534-informationstransfer-operations.md) | Worker operations for transferring resources between two accounts | Accepted | Landed |
| [0535](0535-worker-types-as-distributed-artifacts.md) | Worker Types are signed artifacts that atlas launches and atlas hub distributes | Accepted | Partial |
| [0536](0536-worker-sdk-licence-and-hub-curation.md) | The Worker SDK is Apache-2.0, and atlas hub lists executable Worker Types in two curated tiers | Proposed | Not started |
| [0537](0537-at-most-once-delivery-for-irreversible-operations.md) | At most once for irreversible operations — a lease that runs out raises «outcome unknown» instead of redelivering | Proposed | Not started |
| [0538](0538-operations-declare-idempotency-and-effect.md) | Every operation declares its idempotency and effect, jobs carry an idempotency key, and atlas warns where a duplicate can do harm | Accepted | Partial |
| [0539](0539-blueprint-architecture-preview.md) | An atlas hub release shows its architecture sketch and its process models before it is installed | Accepted | Landed |
| [0540](0540-sharepoint-server-worker.md) | SharePoint Server is a Worker Type of its own | Accepted | Landed |
| [0541](0541-the-application-holds-its-deployments.md) | An application's deployed processes are listed in the application, not on the Modeler home | Accepted | Landed |
| [0542](0542-variables-by-provenance.md) | A selected element's variables are shown by how it came by them | Accepted | Landed |
| [0543](0543-a-file-is-a-document-not-a-variable.md) | A file is a document, and a variable holds a reference to it | Accepted | Landed |
| [0544](0544-artifacts-belong-to-an-application.md) | Every process, decision and form belongs to an application | Accepted | Landed |
| [0545](0545-installed-worker-instances-hold-their-own-credential.md) | An installed Worker Type's instance holds its own credential, confined to the job types its manifest declares | Proposed | Partial |
| [0546](0546-new-built-in-worker-types-ship-a-manifest.md) | Every new built-in Worker Type ships a manifest that declares its operations' idempotency and effect | Accepted | Landed |
| [0547](0547-refuse-forbidden-sequence-flow-shapes.md) | Refuse the sequence-flow shapes BPMN forbids, and locate element-local compile errors | Accepted | Landed |
| [0548](0548-bulk-validation-evaluates-a-decision-per-row-in-one-job.md) | Bulk validation evaluates a decision per row inside one job, not one token per row | Proposed | Partial |
| [0549](0549-collection-by-round.md) | A loop's collection is retained one element per round | Accepted | Landed |
| [0550](0550-mcp-shop-customer-side.md) | The shop's customer side is offered over MCP, as the connected person, unless the server switches it off | Accepted | Landed |
| [0551](0551-complex-gateway.md) | Run the Complex Gateway, on an inclusive join that re-checks when a token leaves | Accepted | Landed |
| [0552](0552-calendar-worker-type.md) | A calendar Worker Type finds free slots and books them on Microsoft 365, Google, CalDAV and Exchange Server | Accepted | Partial |
| [0553](0553-entra-delta-keep.md) | A delta query's keep is applied by the Entra Worker, before it answers | Accepted | Landed |
| [0554](0554-completed-tasks-stay-readable.md) | A completed task stays readable to the person who completed it, in the form they answered | Accepted | Partial |
| [0555](0555-report-tasks-with-charts.md) | A task form shows a report: charts over a snapshot Atlas computed, acknowledged by completing the task | Accepted | Partial |
| [0556](0556-decision-peek.md) | A business rule task's decision is one click from the task, and its graph can be walked there | Accepted | Landed |
| [0557](0557-runloop-reference-probe.md) | A reference probe measures the single writer independent of traffic | Accepted | Landed |
| [0558](0558-a-cancelled-line-instance-settles-its-line.md) | An order line whose instance an operator ended settles as a failed report | Accepted | Landed |
| [0559](0559-local-collaboration-views.md) | A collaboration is a view over processes that already exist | Accepted (amended) | Partial |
| [0560](0560-https-redirect-and-hsts.md) | A redirect from plain HTTP and a transport policy, on request | Accepted | Landed |
| [0561](0561-tls-ca-reaches-the-wiki.md) | The operator's CA bundle also counts for the wiki | Accepted | Landed |
| [0562](0562-tls-certificates-by-name.md) | Several certificates, chosen by the name a client asks for | Accepted | Landed |
| [0563](0563-cross-origin-protection.md) | A browser's request that changes something comes from Atlas's own origin | Accepted | Landed |
| [0564](0564-script-execution-defaults.md) | What a script task may reach when nobody said | Proposed | Not started |
| [0565](0565-a-shop-and-its-catalogues-from-another-system.md) | A shop and its catalogues from another system — a person's grant for `…/shop`, and a catalogue maintained where it is published from | Proposed | Partial |
| [0566](0566-agent-run-record.md) | An agent's run is on the record, and its bounds are the engine's | Accepted | Landed |
| [0567](0567-agent-transcript-and-answer.md) | An agent is shown its own run again, and its answer can be held to a shape | Accepted | Landed |
| [0568](0568-mcp-worker.md) | An MCP server is a Worker, and one of its tools is a task | Accepted | Landed |
| [0569](0569-catalogue-reference-to-another-portal.md) | A catalogue may carry a reference, an entry that sends the reader to another portal and is never ordered in Atlas | Accepted | Landed |
| [0570](0570-entitlement-per-position.md) | A hold is a position, not a product | Accepted | Landed |
| [0571](0571-application-copy.md) | Copying an application on the same server | Accepted | Landed |
| [0572](0572-inclusive-join-path-rule.md) | Fire the inclusive join by Table 13.3's path rule | Accepted | Landed |
| [0573](0573-catalogue-page-in-tabs.md) | A catalogue's own page is a row of tabs, and the tab open is in its address | Accepted | Landed |
| [0574](0574-activity-conditional-flows.md) | An activity evaluates the conditions on its outgoing flows | Accepted | Landed |
| [0575](0575-implicit-start.md) | A process or sub-process without a start event starts at its activities without an incoming flow | Accepted | Landed |
| [0576](0576-instantiating-event-gateway.md) | An event-based gateway without an incoming flow starts the process | Accepted | Landed |
| [0577](0577-parallel-start-gateway.md) | A Parallel event-based gateway starts the process and waits for every message | Accepted | Landed |
| [0578](0578-sequential-adhoc-subprocess.md) | A sequential ad-hoc subprocess starts its entry activities one at a time, in document order | Accepted | Landed |
| [0579](0579-agent-worker-oauth-client-credentials.md) | An agent Worker may hold an OAuth2 client instead of an API key | Accepted | Landed |
| [0580](0580-mcp-chat-host.md) | `atlas mcp-chat` — a minimal MCP host for OpenAI-compatible gateways | Accepted | Landed |
| [0581](0581-ready-made-looks.md) | Ready-made looks are token-only palettes, chosen for the organisation | Proposed | Partial |
| [0582](0582-environment-values-conditional-start.md) | A conditional start event reads the environment values the installation holds, and starts once each time its condition becomes true | Accepted | Landed |
| [0583](0583-repeatable-conditional-events.md) | A non-interrupting conditional boundary event or event subprocess fires once each time its condition becomes true | Accepted | Landed |
| [0584](0584-knowledge-engine-boundaries.md) | Knowledge Engine boundaries and sources of truth | Accepted | Not started |
| [0585](0585-refuse-unread-event-forms.md) | Refuse what atlas would pass over: several event definitions on one event, and a receive task that instantiates | Accepted (amended) | Landed |
| [0586](0586-knowledge-assertion-model.md) | The knowledge engine's assertion model — identity, statements, time, provenance and verification | Accepted | Partial |
| [0587](0587-knowledge-engine-security.md) | Knowledge engine security — one object-authorization interface, stop-only walks, governed writes | Accepted (2026-12-08, by the programme owner's merge of #1835) | Partial |
| [0588](0588-knowledge-store-formats.md) | Knowledge-engine storage — Pebble for native assertions, a CSR snapshot for the traversal index | Accepted (2026-12-08, by the programme owner's merge of #1836) | Partial |
| [0589](0589-knowledge-query-model.md) | Knowledge query — a structured, capped walk authorized once per frontier | Accepted (2026-12-08, by the programme owner's merge of #1843) | Partial |
| [0590](0590-knowledge-engine-first-slice.md) | Knowledge engine first slice — activation, package placement, verification process and file import | Accepted | Partial |
| [0591](0591-atlas-graph-view.md) | Atlas Graph — the successor view on the knowledge engine, its projection and its observed numbers | Accepted | Partial |
| [0592](0592-knowledge-query-language.md) | A graph query language for the knowledge engine — a read-only openCypher subset over the graph as the caller may see it | Accepted (2026-12-10, by the programme owner's decision; all six recommendations of the plan's §9 taken) | Partial |
| [0593](0593-application-package-set.md) | Several applications move as one package set | Accepted | Landed |
| [0594](0594-withdraw-several-products.md) | Several products are withdrawn at once and taken out of the offer | Accepted | Landed |
| [0595](0595-knowledge-edges-per-element.md) | A calls or uses relationship per BPMN element, with its id and type | Accepted (2026-12-10, by the programme owner's decision: one relationship per element, the smaller of the two options offered) | Landed |
| [0596](0596-wiki-import-connector.md) | The wikiwikibangbang Worker steers the wiki's import connectors, through an administrator's Worker of its own | Accepted | Landed |
| [0597](0597-knowledge-activity-nodes.md) | A node per activity in the knowledge graph | Accepted | Partial |
| [0598](0598-knowledge-on-by-default.md) | The knowledge engine is on by default | Accepted (2026-12-10, by the programme owner) | Landed |
| [0599](0599-package-carries-workers.md) | A package carries the Workers its processes name, without their secrets | Accepted | Landed |
| [0600](0600-atlas-graph-estate-map.md) | The clustered estate as a map of applications and a list | Accepted (2026-12-11, by the programme owner, choosing the map with the list as a switch) | Landed |
| [0601](0601-starmap-canvas.md) | The starmap draws a large landscape on a canvas | Accepted (2026-12-11, by the programme owner, approving the mockup and the starmap as the first view) | Landed |
| [0602](0602-starmap-decision-state.md) | The starmap observes the decisions this engine evaluates | Accepted (2026-12-15, by the programme owner, answering "should deployed decisions read healthy instead of unbound" with yes) | Landed |

## The two states of a record

A record answers two questions, and they are not the same question. **Status** says
whether the decision holds. **Implementation** says whether it is built. `go test
./docs/adr` checks both against their word lists and against each other, and the index
above carries both.

### Status

- **Proposed** — under discussion
- **Accepted** — decided and in effect
- **Superseded by ADR-XXXX** — replaced by a later decision
- **Deprecated** — no longer relevant

A parenthetical after the word is fine and common: `Accepted (amended 2026-08-17: the
marker runs on every activity kind)`. A different word is not — the guard rejects it.

### Implementation

- **Not started** — none of the chosen option is in the tree
- **Partial** — part of what the record decided is built and part is not
- **Landed** — the chosen option is in production code, with tests
- **Superseded** — a later record replaced the decision; nothing here left to measure

This field carries no parenthetical, because the index is rendered from it. What is
built and what is not belongs in the record, where a reader is.

**Partial** is the word that needs care. An extension the record itself defers is not
what makes a record partial — ADR-0154 decided an LDAP connector and listed a delta
cookie as a follow-up, and that record is `Landed`. A piece of the decision that is
missing is what makes it partial — ADR-0027 decided that an author selects and applies
an element template, and only the store behind it exists.

### Why they are two fields

They were one until 2026-09. `Status` was asked to carry both, readers used it for the
more useful question, and the two meanings drifted apart the only way they could: 115
records whose code had shipped, with tests, still read `Proposed`, because nothing in
the process ever went back to change the line. [An audit](../audits/adr-implementation-audit-2026-08-25.md)
said so in August and named 28 of them; two weeks later not one had moved. That is a
missing mechanism, not a missing afternoon.

So there is a rule with a test behind it: **`Implementation: Landed` requires `Status:
Accepted`.** Nobody merges code against a decision that has not been made, so a record
with landed code is a record whose decision was taken — whatever the front matter
still says. The reconciliation that applied this to all 295 records, and the evidence
behind each classification, is in
[the status reconciliation](../audits/adr-status-reconciliation-2026-09-09.md).
