---
name: atlas-mcp
description: >-
  Drive a running Atlas BPMN workflow engine over MCP. Use for atlas_* tools
  that manage design-time projects, deploy BPMN, start and inspect instances,
  paginate user tasks, complete human tasks, and clean up test resources.
---

# Working with Atlas over MCP

Atlas is a durable BPMN 2.x workflow engine. Its MCP server is a thin adapter
around the public Atlas HTTP API (ADR-0016): it owns no processor or partition
state and never bypasses the API run loop.

## Transports

The same tool registry and dispatch path serve both transports:

- Streamable HTTP: `atlas serve --addr :8080` mounts `/mcp`.
- stdio: `atlas mcp --server http://localhost:8080 [--token TOKEN]` (or `ATLAS_TOKEN`).

`/mcp` is behind the server's own access boundary: with `--auth` on, a request
without a credential gets `401`, and a tool call acts as the caller with exactly
their permissions. Over HTTP, send the session cookie or an `Authorization:
Bearer` header.

## Runtime tools

| Tool | Arguments | Result |
|---|---|---|
| `atlas_info` | none | product and build metadata |
| `atlas_deploy` | `xml`, `projectId?` | deployed definitions and keys — filed under `projectId`, else the draft's or earlier versions' application; refused with none |
| `atlas_list_processes` | none | deployed definitions |
| `atlas_get_process_xml` | `key` | deployed BPMN XML |
| `atlas_create_instance` | `key`, `variables?` | starts an instance (optionally seeded with start variables) and returns stats |
| `atlas_process_runtime` | `key` | per-element token and visit counts |
| `atlas_process_versions` | `key` | every deployed version of that process, newest first: running, finished and incident counts and the active flag — which versions still hold work |
| `atlas_compare_versions` | `key`, `with?` | what changed from the version `with` names (default: the one before) to `key`: every element added, removed or changed, and for a changed one each field before and after — the diagram and formatting are not compared |
| `atlas_process_statistics` | `key`, `from?`, `to?` | over a period: runs per element and per sequence flow (zeroes included), and per element duration, waiting and working time as count, mean, median, p90, max and total (ADR-0496) |
| `atlas_call_activities` | none | every call activity across deployed processes, with its called process id, binding, propagation, any per-server target override (redirect/pin/disable, ADR-0105), and how it currently resolves here |
| `atlas_collaboration_runtime` | `key` | a collaboration's live pools, tokens, and message flows |
| `atlas_list_instances` | `process?`, `element?`, `state?`, `limit?`, `before?` | a page of instances; `element` narrows to the ones whose token is sitting on that BPMN element right now (ADR-0261) |
| `atlas_instances_summary` | none | per-definition active/completed counts |
| `atlas_search_instances` | `q` | instances matching a variable query (`name=value` or free text) |
| `atlas_instance_variables` | `key` | one instance's variables as a typed object |
| `atlas_variable_audit` | `key` | one instance's operator-override audit trail (who changed what) |
| `atlas_instance_data_objects` | `key` | one instance's BPMN data objects (name, state, value) |
| `atlas_instance_jobs` | `key` | one instance's activatable jobs (key, element, type) |
| `atlas_instance_timeline` | `key` | one instance's step-by-step replay timeline |
| `atlas_instance_decisions` | `key` | one instance's DMN decision evaluations (inputs, outputs, trace) |
| `atlas_instance_agent_runs` | `key` | one instance's calls to a language model: element, round, model, tokens read and written, running totals, the tools called, and the bound it reached if any |
| `atlas_cancel_instance` | `key` | terminates one active instance |
| `atlas_cancel_instances` | `key`, `limit?` | bounded bulk termination (by definition key) |
| `atlas_terminate_instances` | `keys?` \| `processDefKey?`, `q?`, `limit?` | terminate an explicit key set, or a definition's matching instances |
| `atlas_delete_process` | `key`, `force?` | deletes one deployed definition; `force` cancels its running instances and overrides the order and catalogue guards |
| `atlas_finished_instances_deletion` | `key`, `before?` | what deleting a version's finished instances would consider: the count before the cut-off, the running ones that stay, the export gate, whether the server allows it, and what `confirm` must repeat |
| `atlas_delete_finished_instances` | `key`, `confirm`, `before?`, `limit?`, `after?` | deletes one batch of a version's finished instances for good; repeat with `after` = `nextCursor` while `remaining` is true |
| `atlas_stats` | none | engine-wide active counts |
| `atlas_runtime_health` | `seconds?` | admin: over a window (default 5 s, at most 20; 0 = since the start), the run loop's wait and held latencies, the writer's throughput and fsync/commit latencies, scheduler latency, goroutines, GC and heap — read it first when the server is slow |
| `atlas_runtime_profile` | `kind`, `seconds?`, `top?`, `gc?` | admin: a summarized runtime profile — `profile` (CPU over up to 20 s), `heap`, `allocs` as top functions by flat and cum; `goroutine` as the largest groups sharing a stack, leaf first |
| `atlas_publish_message` | `name`, `correlationKey?`, `variables?`, `timeToLiveMs?`, `messageId?` | correlates a message to waiting instances; with `timeToLiveMs` keeps an unmatched one for an instance that waits later (ADR-0370); returns stats |
| `atlas_environment_values` | — | the environment values the installation holds and every process-level conditional start with whether its condition is met |
| `atlas_set_environment_value` | `name`, `value` | sets an environment value (any JSON); a conditional start whose condition becomes true starts its process — returns the instances started. Operator. |
| `atlas_remove_environment_value` | `name` | removes an environment value; a condition reading it sees null. Operator. |
| `atlas_buffered_messages` | `name?`, `correlationKey?`, `limit?`, `after?` | lists the messages waiting in the buffer, with payload and expiry; returns `{messages, total, nextCursor}` |
| `atlas_complete_job` | `key`, `variables?` | completes a job by hand (operator counterpart to a worker) |
| `atlas_fail_job` | `key`, `retries?`, `message?` | fails a job; `retries` 0 (default) raises an incident, positive re-activates |
| `atlas_throw_job_error` | `key`, `errorCode`, `reason`, `errorMessage?` | throws a BPMN error from a job by hand; a matching error boundary or event subprocess catches it, otherwise the job is kept under an incident whose resolve retries it |
| `atlas_list_incidents` | `limit?` | `{incidents, truncated}` — the operator "what's stuck" view |
| `atlas_resolve_incident` | `key`, `retries?` | resolves an incident by elementInstanceKey and retries its job |

## Authoring and human-task tools

| Tool | Arguments | Result |
|---|---|---|
| `atlas_create_project` | `name` | project id and metadata |
| `atlas_list_projects` | none | visible projects |
| `atlas_delete_project` | `id` | `{deleted:true,id}` |
| `atlas_save_draft` | `xml`, `projectId` | saved BPMN draft |
| `atlas_list_drafts` | `projectId?` | saved diagram drafts |
| `atlas_get_draft_xml` | `id` | a draft's BPMN XML (by process id) |
| `atlas_compare_draft` | `id`, `key?` | whether the draft is the same model as the newest (or the named) deployed version, where they differ, who saved and who deployed — saving does not deploy and deploying does not save |
| `atlas_delete_draft` | `id` | `{deleted:true,id}` — design-time only, idempotent |
| `atlas_save_form` | `id`, `schema`, `projectId`, `name?` | saved form-js form |
| `atlas_list_forms` | `projectId?` | saved form definitions |
| `atlas_get_form` | `id` | a form's schema |
| `atlas_upload_decision_model` | `handle`, `xml` | stored DMN model |
| `atlas_register_decision` | `name`, `modelRef`, `projectId` | registered rule (decision reference) |
| `atlas_list_unassigned` | none | what belongs to no application (written before every artifact had to) |
| `atlas_adopt_artifacts` | `applicationId`, `processes?`, `drafts?`, `forms?`, `decisionReferences?`, `decisionDrafts?`, `decisionDeployments?` | files unassigned artifacts under one application; all or nothing |
| `atlas_list_decision_refs` | `projectId?` | registered rules (DMN decision references) |
| `atlas_list_decisions` | `projectId?` | DMN decisions (with inputs/outputs) from references |
| `atlas_deployed_decisions` | none | deployed DMN decisions with usage counts |
| `atlas_decision_evaluations` | `id` | one decision's evaluation history across all instances |
| `atlas_dmnref_graph` | `id` | a rule's (decision reference's) DRD (nodes and edges) |
| `atlas_dmnref_logic` | `id` | a rule's logic per decision and knowledge model (table, literal, context, …) |
| `atlas_decision_binding` | `id`, `binding`/`version` or `processKey`/`elementId` | which model a business rule task's binding resolves to, with its graph and logic |
| `atlas_get_decision_model` | `ref` | raw DMN XML stored under a model handle |
| `atlas_deploy_project` | `id` | deployed project definitions |
| `atlas_list_tasks` | `limit?`, `before?`, `processInstance?` | task page envelope |
| `atlas_get_task` | `key` | one open user task (deep-link read) |
| `atlas_complete_task` | `key`, `variables?` | completed user task |
| `atlas_list_completed_tasks` | `limit?`, `cursor?`, `process?`, `from?`, `to?` | `{items, nextCursor}` of the tasks the connected person completed (ADR-0554) |
| `atlas_get_completed_task` | `key` | one task the connected person completed, read-only, in the form revision it was answered through |
| `atlas_claim_task` | `key`, `assignee?` | claims/assigns a task (`assignee` required without auth) |
| `atlas_unclaim_task` | `key` | releases a task's assignment |
| `atlas_assignable_users` | — | usernames a task can be assigned to (feeds `atlas_claim_task`) |

A typical authoring flow is:

`atlas_create_project` -> save forms/decision/draft ->
`atlas_deploy_project` -> `atlas_create_instance` ->
`atlas_list_tasks` -> `atlas_complete_task`.

## Make the diagram readable, not just valid

`atlas_save_draft` / `atlas_deploy` accept a model with no `<bpmndi:BPMNDiagram>`
and auto-generate a layout. It always deploys, but the auto-layout routinely
stacks branch and bypass edges on top of the main-axis nodes — fine for a
throwaway probe, not for anything a human opens in Operations or the Modeler.

For any model someone will look at, **author the BPMN-DI by hand**: one straight
horizontal main axis at a constant `y`, even node pitch (≈150px; 100×80 tasks,
50×50 gateways, 36×36 events), every branch/bypass on its own lane with clean
orthogonal waypoints, and gateway-flow labels placed so they don't collide.
Verify the render (Operations view or a preview), not just that the deploy
succeeded. See `AGENTS.md` → "Authoring BPMN models" and
`examples/onboarding/onboarding.bpmn` for a worked layout.

## Paging a list

`atlas_list_tasks` and `atlas_list_instances` answer with the same envelope:

```json
{
  "items": [],
  "truncated": true,
  "nextCursor": 281474976710744
}
```

Both lists are newest-first. When `truncated` is true and `nextCursor` is
present, pass that value **back verbatim** as `before` to fetch the next older
page. Do not parse it: a task cursor is a job key (a number), an instance
cursor may be a `<completedAt>.<key>` pair (a string), and which you get is the
server's business, not yours.

`truncated` without a `nextCursor` means there is more but this particular
listing has no position to resume from. Narrow it instead of inventing a
cursor: for tasks that means `processInstance`, for instances `process` plus a
single `state` (the active and finished halves are ordered differently, so one
cursor cannot address both).

For tasks, `limit` defaults to 500 and is capped by the HTTP API at 5000; for
instances, 1000 and 10000.

To reach one *particular* instance, do not page at all — `atlas_search_instances`
answers a bare instance key with a point read, whatever the population.

## Three things can be deleted, and they are not each other

`atlas_delete_project {id}` deletes only the design-time grouping folder. It is
idempotent. Drafts and rules (decision references) remain and become ungrouped.
Deployed definitions and process instances are unaffected. With API
authentication enabled, the caller must satisfy the project owner rule.

`atlas_delete_draft {id}` deletes one saved diagram, by **process id** — not by
project. It is idempotent, and design-time only: a definition already deployed
from that draft keeps running. Drafts are not versioned, so the diagram is gone;
read it back with `atlas_get_draft_xml` first if it may be wanted again. Use this
to clear away a scratch or throwaway diagram rather than leaving it for a human.

Deleting a *project* or *application* plainly does not get rid of its drafts — the
folder goes, every draft in it stays. Delete the drafts you mean, by id. To remove
an application together with everything it owns (deployed versions and their running
instances, decision deployments, drafts, forms, references, models), read
`atlas_application_deletion_preview {id}` first, show the person you work for what it
lists — above all what outside the application stops working — and only on their
decision call `atlas_delete_application {id, purge: true}`. It is irreversible.

To delete a deployed process definition, call `atlas_delete_process`. The API
refuses while instances run, while an order line could still start the process, or
while the current catalogue release binds it, and the error says which. Terminate
the instances you mean to end and delete again; `force: true` does both at once and
overrides the order and catalogue guards — use it only when the person you work for
has decided the process is to go.

## Clearing the runs of a test

A test that runs a temporary process over many records leaves its finished instances
behind. Cancel the ones still running with `atlas_cancel_instances`, then read
`atlas_finished_instances_deletion {key}` and tell the person you work for how many
would go. Only on their decision call `atlas_delete_finished_instances {key, confirm:
<process id>, before: <the preview's before>}` and repeat with `after` set to
`nextCursor` while `remaining` is true. It is irreversible, refused on a server
started with `--instance-purge=false`, and an instance the OpenSearch exporter does
not have yet is passed over and counted in `held`. It frees no disk by itself: the
log keeps every event until an administrator compacts it. For a test process you
will run again, put `atlas:historyTtl` on its `<process>` instead, so its finished
instances go on their own.

## Keys and execution behaviour

- Definition keys identify deployed process versions.
- Instance keys identify one process execution and are usually much larger.
- Task keys identify user-task jobs and are accepted by `atlas_complete_task`.
- A token parked on a service task is normal when no worker completes its job.
- Deploy-time compilation rejects unsupported or malformed BPMN rather than
  interpreting it dynamically at runtime.
- Each tool call is independent. Re-list state instead of relying on cached
  results.

## Boundaries

Use these tools to operate a running Atlas server. Do not use them to modify
processor, WAL, state, compiler, FEEL, DMN, or recovery internals. Source-code
changes must follow `AGENTS.md`, the architecture documents, and the repository
Definition of Done.

## References

- `mcp/tools.go` and `mcp/tools_authoring.go`: authoritative tool schemas
- `mcp/doc.go`: package and transport overview
- `docs/adr/0016-mcp-server-over-http-api.md`: MCP adapter decision
- `docs/ARCHITECTURE.md` and `AGENTS.md`: engine invariants and development rules
