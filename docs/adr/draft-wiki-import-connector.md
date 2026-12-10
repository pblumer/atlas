# ADR-DRAFT: The wikiwikibangbang Worker steers the wiki's import connectors, through an administrator's Worker of its own

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-10
- **Deciders:** Atlas maintainers (asked by the maintainer on 2026-12-10: a Confluence
  migration as an Atlas process driving the wiki's connector, one connector per space)
- **Open question:** whether the wiki should offer a connector route that a non-administrator
  account may call for one named connector, so the Worker that steers an import need not
  hold the system role admin; and whether a run's history should survive a restart of the
  wiki, which today keeps it in memory only.
- **Question checked:** 2026-12

## Context and problem statement

An organisation that replaces Confluence with wikiwikibangbang (orbithek) moves space by
space, over weeks. The wiki already has the import for that: a connector of the kind
`atlassian` per source (its ADR-0128), with a dry run, a report, a schedule and a cut-over
(`POST /api/connectors/{id}/run` with `dryRun`, `POST /api/connectors/{id}/release`). What
it does not have is the procedure around it — who approves a space, who reads the dry
run's problems, when the teams are told, when the cut-over happens. That is a process,
and processes are what Atlas runs.

The wikiwikibangbang Worker Type ([ADR-0498](0498-wikiwikibangbang-worker.md)) knows items
and pages, and nothing of the wiki's administration. It also refuses an account with the
system role admin, because an administrator is not bound by the wiki's restrictions. The
wiki's connector routes, however, are for administrators only.

How does a process start a dry run, wait for it, read its outcome, run for real and cut
over — without giving the account that writes items the power to bypass the wiki's
restrictions?

## Decision drivers

- A Confluence space moves in a process with human approvals and a visible state, not in
  a script on someone's laptop.
- The account a process writes items with never holds the wiki's system role admin
  (ADR-0498's reason holds unchanged).
- The wiki stays the owner of the import: source, mapping, credential, provenance,
  re-runs, cut-over. Atlas does not re-implement any of it.
- Deploy-time checks as for every other operation: a value is required where it is needed
  and refused where it is not (I5, ADR-0498).
- A job delivered twice does no harm.

## Considered options

1. Four operations on the wikiwikibangbang Worker Type — preview, run, read, cut over —
   whose account must be a wiki administrator for exactly these four, and must not be one
   for every other operation.
2. The generic REST Worker Type calling the wiki's routes.
3. A separate Worker Type for the wiki's administration.
4. The import re-built as an Atlas process: read Confluence with the REST Worker, convert,
   write items with create-item.

## Decision outcome

Chosen option: **1**.

- **Operations.** `preview-import` and `run-import` start a run — a dry run that writes
  nothing, or a real one — and return nothing, because the wiki starts it in the
  background and answers 202 at once. `get-connector` reads one connector: id, name, kind,
  enabled, running, and `lastRun` and `lastPreview`, each with dryRun, started, seconds,
  new, changed, unchanged, problems, problemCount and error, or null while there has been
  none. `release-import` cuts over and returns the spaces it released. A process waits for
  a run with a timer and `get-connector` until `running` is false.
- **One value.** Each needs `importConnector`, the connector's id as the wiki's
  administration shows it, and takes nothing else: the connector's source, spaces and
  credential stay the wiki administrator's to set up, because the credential lives in the
  wiki's environment and a process cannot create it. A literal id is checked at deploy
  against the wiki's id shape; a FEEL value at call time, before the wiki is reached.
- **The account, by operation area.** The Worker's standing check now depends on the
  operation's area. An item or page operation refuses an administrator, as before; an
  import connector operation refuses an account that is *not* one, because the wiki would
  answer 403 anyway and the message should say why first. Erasure is refused for every
  operation. One account therefore never does both: a migration process goes through two
  Workers — one with an editor account for its tasks and pages, one with an administrator
  account for the connector — and the administrator's Worker writes no item itself.
- **Repetition.** A redelivered run whose earlier round may have started the run finds the
  connector running (409) and takes that as its own run; on a first delivery a running
  connector is a failure, or the code `WIKIWIKIBANGBANG_CONNECTOR_BUSY` where the process
  catches it. A cut-over is safe to repeat: a second one releases nothing more.
  `WIKIWIKIBANGBANG_CONNECTOR_NOT_FOUND` marks an id the wiki does not show.
- **One connector per space.** The wiki's cut-over applies to a whole connector. A process
  that moves space by space therefore uses one connector per space; the record does not
  ask the wiki for a cut-over per space.

### Consequences

- **Positive:** a migration is a BPMN process: approvals, waiting, decisions on a dry
  run's problems and the cut-over are modelled and visible, and the import itself is the
  wiki's, with its provenance and re-runs.
- **Positive:** the account that writes items still cannot bypass the wiki's restrictions.
- **Negative / trade-offs accepted:** an Atlas Worker now holds a token of a wiki
  administrator. It can do in the wiki whatever that account can, through any route, if
  the token leaks; the Worker uses it for four routes only. The token lives in the vault
  like every other (I6). Narrowing it needs the wiki's open question above.
- **Negative / trade-offs accepted:** `get-connector` reads the wiki's whole connector list
  and picks one, because the wiki has no route for one connector.
- **Negative / trade-offs accepted:** the wiki keeps a connector's run history in memory;
  after a restart of the wiki `lastRun` and `lastPreview` are null until the next run. A
  process must treat null as "not run yet", not as "succeeded".
- **Follow-ups / risks to watch:** the wiki's Atlassian import reads Atlassian Cloud; a
  reader for Confluence Data Center is the wiki's to add. Its routes and answers here
  follow the wiki at commit 543e5425 and were exercised against a stand-in, not a live
  wiki.

## Pros and cons of the options

### Option 2: the REST Worker Type

Strongest form: nothing to build in Atlas; the REST Worker already calls any route with a
token from the vault, and a migration is rare.

- Good: no code.
- Bad: nothing is checked at deploy — a misspelt id or route fails on the first run; the
  wait-and-read loop needs a hand-written projection of the wiki's answer, and a
  redelivered start fails on the 409 instead of recognising its own run.
- Bad: the administrator's token sits in a REST Worker that may call any route a model
  names.

### Option 3: a separate Worker Type for the wiki's administration

Strongest form: the separation of accounts is then a separation of types; nobody can
configure one Worker for both.

- Good: the boundary is visible in the Worker list.
- Bad: a second Worker Type for the same wiki duplicates the client, the configuration, the
  supervision and the documentation for four operations. Option 1 reaches the same
  boundary — one account never does both — with the check that already exists.

### Option 4: the import as an Atlas process

Strongest form: everything in one BPMN model, any transformation a team wants, and no
dependency on the wiki's reader.

- Good: full control over the conversion.
- Bad: provenance, idempotent re-runs, the page tree, restrictions, attachments and
  history — all decided and built in the wiki's import — would be rebuilt in a model,
  where a repeated run makes duplicates and a lost macro goes unnoticed.
- Bad: the wikiwikibangbang Worker cannot upload files.

## Links

- amends [ADR-0498](0498-wikiwikibangbang-worker.md) — four more operations, and the
  account check by operation area
- relates to orbithek's ADR-0023 and ADR-0128 (the import and the import as a connector,
  in the wiki's repository)
