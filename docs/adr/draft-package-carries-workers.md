# ADR-DRAFT: A package carries the Workers its processes name, without their secrets

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-10
- **Deciders:** Atlas maintainers

## Context and problem statement

[ADR-0467](0467-application-package-export.md) moves an application and its shop between
installations as a package, and set aside carrying configured Workers: "A worker's endpoint
differs between INT and PROD almost always, and a carried one would quietly point production
at a test system. Its secret cannot travel at all … The names travel, the values do not."
Since 2026-10-21 a package names, under `needs`, every Worker its processes call, and the
target reports which of them it lacks.

In practice moving an installation's applications from DEV to INT, now several at once
([ADR-0593](0593-application-package-set.md)), leaves the operator to re-create every Worker
by hand from that list: Worker Type, endpoint, provider, sender, model, mailbox, scanner,
permitted MCP tools. That is the slow and error-prone part of the move, and none of it is
secret. The question is whether a package may carry a Worker's configuration, and on what
terms, without reopening the two risks ADR-0467 named.

The same request asked for information models. Those already travel: since
[ADR-0528](0528-application-bundle-architecture.md) a format-4 tree carries
`architecture/<name>.model.json`, planned as `infomodel:<name>`. What did not work was an
information model filed but not yet drawn: the export wrote it and the import refused it
("contains no classes"). That is a defect, fixed here, not a decision.

## Decision drivers

- The secret never leaves the vault it is sealed in (ADR-0069, invariant I6 as the Workers'
  records state it): a package is a file people keep in git.
- An import must not quietly point INT or PROD at a DEV system.
- ADR-0467's rule holds for everything an import writes: new is created, unchanged is left,
  work done on the target is replaced only when somebody decided so, and the same import
  twice changes nothing.
- One package, the same from the Console, from `atlas export` and over HTTP.

## Considered options

1. **Keep naming Workers only** (ADR-0467 as it stands).
2. **Carry the configuration and the name of the vault entry, never the secret; create a
   missing Worker switched off; decide an existing one like a constant.**
3. **Carry the secret too, in the clear, behind an explicit switch.**
4. **Carry every Worker of the installation**, used or not.

## Decision outcome

Chosen option: **2**, because it removes the manual work without carrying anything secret,
and the switched-off creation answers the endpoint risk at the moment it would bite.

- **What travels, in `worker.json`:** for each Worker a process of the package names (the
  `needs` list's Workers, and no other), its name, Worker Type, endpoint, credential
  reference, provider, sender, mailbox endpoint, scanner, model, form-lookup switch and
  permitted tools. In a package set the file lies once at the root, as the shop does: a
  Worker is the installation's, and two applications naming it name the same one.
- **What does not:** the secret behind the credential reference, the record's id, its
  owner, members and visibility (ADR-0205), its identity policy (ADR-0475), and whether it
  is switched on. A SQL Worker's own connection-string entry is named after its record's id
  (`sql/<id>/dsn`); the package names it `sql/{id}/dsn`, and the import names it after the
  record it creates.
- **A Worker the target lacks** is created **switched off**, owned by the importing person,
  private. Somebody checks the endpoint and stores the secret, then switches it on.
- **A Worker the target holds** is planned as `worker:NAME` with the vocabulary of
  `api/importplan`: unchanged is left; behind (still as the last import left it) is
  updated; ahead (edited here) is kept; changed is decided with `?overwrite=` or `?keep=`.
  An update keeps what is the target's: id, owner, sharing, identity policy, switched on or
  off. Updating needs the editor role on that Worker; without it the Worker is listed under
  `notWritten`.
- **A Worker of the package's name configured here as another Worker Type** is kept,
  whatever was decided: changing a Worker's type would break every model that names it as
  the type it is.
- **A missing secret is said, not refused:** `missingCredentials` names every Worker whose
  credential reference resolves to nothing on the target, so a dry run tells the operator
  which secrets to store.
- **Routes:** `GET /api/v1/configured-workers/export?name=…` answers `worker.json`;
  `POST /api/v1/configured-workers/import` takes it, with `?dryRun=true` and the decisions.
  `GET …/applications/{id}/package` and `GET …/applications/packages` take `?workers=true`.
  `atlas export` writes `worker.json` whenever a process names a configured Worker, as it
  always writes `konstanten.json`; `atlas import` plans it with the applications, asks before
  the first write, and writes the Workers before the applications, so a publish warns only
  about what is still missing. Both routes are omitted from MCP: the export rides in a bulk
  download, and the import rewrites the installation's Workers from a file.

### Consequences

- **Positive:** a move from DEV to INT re-creates the Workers it needs in one step, and says
  which secrets the target still has to store. A package kept in git carries the Workers'
  configuration as reviewable text.
- **Negative / trade-offs accepted:** a Worker created by an import does nothing until a
  person switches it on; that step is the point, not a defect. The source's endpoint is
  visible in the package, as it is to anybody who may read the Worker on the source.
- **Follow-ups / risks to watch:** whether operators want a "switched on as on the source"
  option once DEV and INT share the same systems; a per-environment rewrite of endpoints
  would be its own decision.

## Pros and cons of the options

### Option 1, names only
- Good: nothing about another installation's systems enters the target.
- Bad: every Worker is re-typed by hand on every move; typos are found at run time.

### Option 3, the secret in the clear
- Good: the target works at once.
- Bad: the package becomes a secret itself and may not go into a repository; it contradicts
  ADR-0069 and the Workers' own rule that a record holds a reference, never a value.

### Option 4, every Worker
- Good: suits cloning a whole environment.
- Bad: an application's package would carry what none of its processes uses, and a set
  exported for one team would carry another team's Workers.

## Links

- amends [ADR-0467](0467-application-package-export.md) ("Carrying server constants and
  workers as suggestions", set aside there, is reversed for Workers; server constants stay as
  they were)
- relates to [ADR-0593](0593-application-package-set.md), [ADR-0528](0528-application-bundle-architecture.md),
  [ADR-0203](0203-worker-execution-model.md), [ADR-0205](0205-connector-ownership-and-event-delivery.md),
  [ADR-0069](0069-engine-internal-encrypted-secret-vault.md)
