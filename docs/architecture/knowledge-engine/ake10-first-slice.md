# AKE10 — the first vertical slice and the implementation roadmap

Programme [AKE](../../planning/knowledge-engine-program.md), slice AKE10, issue [#1846](https://github.com/pblumer/atlas/issues/1846). Depends on AKE2 ([ADR-0588](../../adr/0588-knowledge-store-formats.md)), AKE5 ([ADR-0589](../../adr/0589-knowledge-query-model.md)) and AKE6 ([ADR-0587](../../adr/0587-knowledge-engine-security.md)), all complete.

The programme plan says that **no production code is written until the owner approves this slice**. This document asks for that approval. It is a plan, not an implementation. Approving it authorizes the pull requests in §7, in their order, one at a time. It does not authorize anything after the first slice (§8). Decisions that no accepted record covers yet are proposed in [ADR-0590](../../adr/0590-knowledge-engine-first-slice.md).

**Records this slice implements:**
- [ADR-0584](../../adr/0584-knowledge-engine-boundaries.md): boundaries
- [ADR-0403](../../adr/0403-the-estate-graph-is-derived-from-the-log.md)'s amendment: the native store is allowed
- [ADR-0420](../../adr/0420-one-graph-model-several-projections.md) with its amendment: the read model, build steps 1–2
- [ADR-0586](../../adr/0586-knowledge-assertion-model.md): assertions
- ADR-0587: security
- ADR-0588: storage
- ADR-0589: query

The design documents behind them:
- [logical model](logical-model.md)
- [semantic model](semantic-model.md)
- [AKE2 storage](ake2-storage.md)
- [AKE6 security](ake6-security.md)
- [AKE5 query](ake5-query.md)

## 1. The slice boundary

**In the first slice:**

| Capability | Source of the decision |
| --- | --- |
| Native assertions with provenance and verification, bitemporal, corrections as supersession, idempotent by `(source, source-item-id, content digest)` | ADR-0586 |
| A dedicated Pebble store with group commit, its own directory, its own WAL | ADR-0588 §1 |
| Policy text in the document store by digest; the native store keeps the reference and the metadata | logical model §7.3 |
| The catalogue of kinds and edges, with one `kind:identity` per kind and round-trip-tested resolvers | ADR-0420 §1, §3 (amended); semantic model §1 |
| Read-only projections of the owned kinds: application, process, definition, worker, decision, capability, value stream, stage. These kinds are resolved from their owners and never copied | ADR-0420 §5 (amended), ADR-0584 |
| A derived CSR index plus delta, with degree statistics, the filter attributes of asserted edges, and name postings | ADR-0588 §3, ADR-0589 §5, §7 |
| A structured query as data: the visit cap and a deadline as the guarantee, one batched `objectauth.Check` per frontier, stop-only `restricted` placeholders, `validAt`, verification modes | ADR-0589 |
| Search by name and canonical identity, authorized in batches | ADR-0589 §7 |
| Adapters behind `api/objectauth` for every kind above. They delegate to the existing rules and close baseline F3, F5 and F6 | ADR-0587 §1 |
| Native-object visibility through ADR-0071 scopes; an assertion is visible only when its container, subject and object all are | ADR-0587 §3 |
| Governed writes: provenance from the principal, agents only propose, per-principal quotas | ADR-0587 §4 |
| Verification through the built-in verification task, with separation of duties. Ontology extensions are verified by a second administrator | ADR-0587 §4, logical model §7.1 |
| Sources: manual assertions, agent proposals, one file import | logical model §7.2 |
| Audit: the journal for writes, the task completion for verifications, the security audit log by digest for reads, walks and refusals | ADR-0587 §5 |
| Erasure of personal-data predicates by key destruction; index rebuild after erasure | ADR-0587 §7, ADR-0588 §2 |
| HTTP and MCP: query, search, point read, assert, propose | ADR-0589 §8, logical model §5 |
| Optional and off by default. The engine refuses to start with authentication off | ADR-0584, ADR-0587 §6 (F4) |

**Explicitly out of the first slice:**
- **Distribution and partitions** (AKE3). One node, one partition. The partition seam stays named, as ADR-0588 §5 describes, and is not built.
- **Tenancy.** The id grammar and `Authorizer.Decide` keep the seam (ADR-0587, AKE6 §8).
- **A textual query language** (ADR-0589 §1, ADR-0420's open question).
- **`knownAt`.** The field is reserved, and a query that sets it is refused (ADR-0589 §4).
- **External sources and their adapters** (AKE8). Full-text search over policy text and literals (AKE8, ADR-0587 T7). Inferred provenance (reserved, ADR-0586 §5).
- **The successor view** (ADR-0420 build step 4) and **the drill into the run graph** (step 6). Runtime entities stay "entered by number", and are never an assertion target.
- **The CDA extension** (`technical-capability`, `worker-type-operation`), which ADR-0420's amendment keeps proposed.
- **RDF, JSON-LD and PROV-O export** (ADR-0586 §7). The mapping is decided, the export is a later slice.
- **IAE's PDP behind `objectauth`.** The interface allows it (`objectauth.Intersect`), but the first slice uses the owners' rules alone.
- **A persisted index snapshot.** The index is rebuilt at start (ADR-0588's open question; see §9 Q4).

## 2. Activation

- **A flag, off by default:** `--knowledge` (environment `ATLAS_KNOWLEDGE=1`), passed to the server as `api.WithKnowledge()`. Without it, nothing of the knowledge engine exists: no directory, no Pebble instance, no index, no routes, no MCP tools, no reserved job handler. That is ADR-0584's "disabled means no store, no index, no routes".
- **Refused with authentication off** (ADR-0587 §6, baseline F4). `atlas serve --knowledge --auth=false` does not start. It exits non-zero before it opens any store, with one line naming both flags. This check lives in `cmd/atlas`, because that is where both flags are known. `api.New` repeats it, so an embedder cannot get around it: `WithKnowledge` together with authentication off returns an error.
- **Its own directory:** `<data-dir>/knowledge/`. It holds the Pebble instance and nothing else, since policy text lives in the existing document store. The directory must be included in backups and in the disk-reserve accounting (ADR-0481). How backups pick it up is settled in PR 7.
- **Start-up order.** The engine opens and replays first (I2, I4), then loads the deployments. The knowledge store opens after the server's own state is up. It does not hold the run loop while it builds the index, and its routes answer 503 `knowledge_index_building` until the build finishes (ADR-0589 §6).
- **Turning it off again** leaves `<data-dir>/knowledge/` untouched. The data comes back when the engine is turned on again, and an operator deletes the directory to get rid of it.

## 3. The package plan

Dependencies point downward only. No new third-party dependency is added (ADR-0010/0011): the native store uses the Pebble version the state store already uses.

```
cmd/atlas            --knowledge, refusal with --auth=false
   │
api (package api)    Server wiring · HTTP routes · objectauth adapters per kind ·
   │                 resolvers per owned kind · audit lines · verification job handler
   │
   ├── api/knowledge         service: assert/propose/verify rules, quotas, import,
   │      │                  index lifecycle (build, delta, swap), audit digests
   │      ├── api/knowledge/query    plan, estimate, capped walk, placeholders, search
   │      ├── api/knowledge/index    CSR snapshot + delta, degree stats, edge attrs, postings
   │      ├── api/knowledge/native   Pebble store: records, key families, group commit,
   │      │                          supersession, idempotency, erasure
   │      └── api/knowledge/ontology built-in vocabulary, installation extensions, validation
   ├── api/graphmodel        the catalogue: kinds, edge kinds, layers, identities, the
   │                         Resolver interface (ADR-0420 §1) — imports nothing of api
   └── api/objectauth        (landed, #1838)
mcp                  tools_knowledge.go: query, search, read, propose — over the HTTP API
```

**Rules for the packages:**
- `api/graphmodel` and every `api/knowledge/...` package import neither `api` nor `engine` nor `state`. They reach the owners only through the `graphmodel.Resolver` interface and the `objectauth.Authorizer` interface, and `package api` implements both. That is the per-area pattern of ADR-0147, which `api/capability` and `api/infomodel` already follow. It also keeps the knowledge packages testable on their own.
- **The adapters and resolvers live in `package api`.** The rules they delegate to live there too: `artifactRole`, `checkProjectRole`, `instanceAccessOnLoop`, the deployment registry and the capability service. Moving those rules out is not part of this slice.
- **Nothing touches the hot path.** There is no `applyToState` case, no WAL record type and no change to `engine/` (I1, I4, I6). A verification is a job completion like any other. Its effect on the native store is a side effect after the commit (I2, §4).
- **The verification job type** is a reserved index in `compiler` (`io.atlas.knowledge.verify`, the next free index after 42). It is registered in the job runner only when the knowledge engine is on.

### Scale-out assessment (AGENTS.md)

| Concern | First slice |
| --- | --- |
| State ownership | The native store is the only new owner (ADR-0584). The index is disposable. Owned kinds stay with their owners. |
| Partition routing | None. The partition key is named, not built: the subject's canonical id (ADR-0588 §5). No key family that the seam needs is dropped. |
| Service boundary | The `api/knowledge` packages are behind interfaces, so a later knowledge node can host them. |
| Durability and failover | Pebble with `Sync`. Recovery is Pebble's own replay plus an index rebuild. There is no failover in the slice. |
| Idempotency | Assertions are idempotent by `(source, item, digest)`. A verification is idempotent by job key (§4). |
| Cross-partition | None. A walk on one node asks the authorizer per frontier, as AKE3 will on several (ADR-0587). |
| Query consistency | One pinned snapshot plus delta length per query (ADR-0589 §6). |
| Standalone migration seam | Standalone is the only mode. The ids leave room for a `<tenant>~` prefix. |

## 4. The target demonstration on one node

The charter's demonstration, without "across partitions" (that is AKE3):

1. **Import a policy and its provenance.** An administrator uploads a JSON Lines file (§9 Q2) through `POST /api/v1/knowledge/imports`. The policy text goes into `api/docstore`, and the store keeps its digest. The native store registers `source:file/<sha256>`. It mints `policy:<uuid>` and writes one `imported` assertion per line, keyed by `(source, line id, digest)`. Uploading the same file again writes nothing (duplicate ingestion).
2. **Associate it with a capability and a deployed process.** The file's lines, or a modeler through `POST /api/v1/knowledge/assertions`, assert `policy:<uuid> governs capability:<key>` and `governs process:<appKey>/<processId>`. Writes are checked as follows:
   - The ontology declares `governs` for these kind pairs. Anything undeclared is refused, which covers forbidden edges and properties.
   - The caller must be able to write the container and see both ends (AKE6 §5).
   - The provenance comes from the principal. A payload that carries provenance fields is refused and audited.
3. **Traverse dependencies.** A query from the policy (U3) or from the process (U4) runs over the index. Each frontier is authorized in one batch, hidden nodes become placeholders, and a walk that hits the cap returns a marked partial answer.
4. **Propose a correction as unverified.** An agent calls the MCP tool `knowledge_propose` as its caller. The proposal is an assertion `about` the policy link, with provenance `hypothesized` and verification `unverified`, and it counts against the caller's quota. The quota is checked before the write.
5. **Approve it through an authorized human workflow.** Every proposal starts an instance of the system process `atlas-knowledge-verification` (§9 Q3). That process is a user task followed by the built-in service task `io.atlas.knowledge.verify`:
   - **The user task** is assigned through ADR-0045's candidate groups, which the ontology declares per predicate namespace.
   - **On completion**, the job handler checks separation of duties: the verifier is neither the author nor the person the agent acted for, and the verifier may see the statement. A failed check is a BPMN error, not a silent pass.
   - **If the check passes**, the handler writes `verified` or `rejected` to the native store and only then completes the job.
   - **If the process crashes** after the store write and before the completion, the job is retried. The write is keyed by the job key, so the retry finds it and completes.
6. **Observe the resulting fact.** `GET /api/v1/knowledge/assertions/{id}` (U5) shows the assertion with `verified`, its supersession chain, its source, and the process instance that decided it. A query with `verifiedOnly` now includes it. A rejected proposal stays in history and is never shown as a fact.

**Negative cases on one node**, each with an acceptance test in §6:
- forbidden edge or property
- conflicting claims
- stale source
- duplicate ingestion
- revoked permission
- rejected AI proposal
- crash and replay

"Failed partition" becomes "the native store is unavailable". The answer then degrades the asserted layer only, and says so.

## 5. The HTTP and MCP surface

All routes exist only with `--knowledge`, sit behind authentication, and answer 503 while the index is being built. Errors use the existing envelope (`api/httpapi`).

| Method and path | Role gate | Object check | Notes |
| --- | --- | --- | --- |
| `POST /api/v1/knowledge/query` | any signed-in | `See` per frontier | ADR-0589. 404 hidden or unknown start, 422 `query_too_large`, 503 on an authorization failure, without a body |
| `GET /api/v1/knowledge/search?q=&kind=&limit=` | any signed-in | `See` per batch of 64 | hidden hits are neither returned nor counted |
| `GET /api/v1/knowledge/assertions/{id}` | any signed-in | `See` on the assertion (container, subject and object) | U5: record, chain, source, verification history, deciding instance |
| `POST /api/v1/knowledge/assertions` | `modeler` | `Assert`: write on the container, `See` on both ends | provenance `asserted`; 409 on a duplicate key with different content |
| `POST /api/v1/knowledge/proposals` | any signed-in; agents through their token | `Propose`: `See` on both ends | provenance `hypothesized`, `unverified`, quota; starts the verification process |
| `POST /api/v1/knowledge/imports` | `admin` | `Assert` on the container | one file import; the text goes to the docstore |
| `POST /api/v1/knowledge/ontology/extensions` | `admin` | `ExtendOntology` | proposed. A second administrator verifies it through the same task |
| `GET /api/v1/knowledge/ontology` | any signed-in | none: the vocabulary is not secret (AKE6 §4) | built-in plus extensions, with versions |

**MCP** (ADR-0016) offers `knowledge_query`, `knowledge_search`, `knowledge_read` and `knowledge_propose` over the same routes and with the same JSON. They are registered only when the server says the engine is on. An agent reads as its caller, narrowed by its credential's `Scope`/`Reach` (ADR-0410). Literal text in answers is marked as content (ADR-0587 T7). There is no MCP tool for asserting, verifying, importing or extending: agents only propose.

**Audit** (ADR-0587 §5–§6, `api/audit.go`). These go to the security audit log:
- `knowledge.query`, `knowledge.search` and `knowledge.read`, with principal, acting-for, query digest, start ids, steps, stops and result size
- `knowledge.refused`, for forged provenance, quota hits, undeclared predicates and failed separation of duties

Content never goes there. Writes are audited by the journal. Verifications are audited by the task completion and by the verification history.

## 6. Acceptance tests of the slice

The slice is complete when every test below exists and passes in CI under `-race`, and the owner accepts the evidence.

### Recovery

| Test | How |
| --- | --- |
| Crash during group commit | A test binary writes in a loop, a parent kills it with SIGKILL at random points (many iterations), reopens and checks: every acknowledged write is readable; nothing unacknowledged is half-visible; secondary indexes agree with records. On Windows the kill is the platform's process termination; PR 3 checks how the existing recovery tests do it and follows them |
| Replay after erasure | Destroy a subject's key, kill, reopen: the store opens, the subject's statements are unreadable, the rest intact (ADR-0587 §7) |
| Index rebuild | Build, mutate through the delta, kill, restart: the rebuilt index answers every query in a fixed set exactly as the live one did |
| Verification retry | Kill between the store write and the job completion: on restart the job reruns, finds the write by job key, and completes. There is exactly one verification record |
| I1–I6 intact | The engine's existing recovery and determinism suites run unchanged with `--knowledge` on. No WAL record type, `applyToState` case or hot-path allocation is added, and the existing guards (the allocation benchmarks and the record-type registry) show no change |
| Off means absent | Without the flag, the knowledge directory is never created, `/api/v1/knowledge/*` answers 404, and the MCP tools list has no knowledge tool |

### Security

| Negative case | How it is tested |
| --- | --- |
| Forbidden edge or property | A write with an undeclared predicate, a wrong kind pair or a literal of the wrong type is refused with 422 and leaves no record |
| Conflicting claims | Two assertions with contradictory objects both stay. A query returns both, and the disagreement is a finding |
| Stale source | A source past its refresh interval marks its facts `stale` in answers. They are not dropped |
| Duplicate ingestion | Importing the same file twice writes once, and the second import reports zero new items |
| Revoked permission | Revoke a project role between two queries: the second query stops at the nodes that just became hidden. Nothing is cached |
| Rejected AI proposal | Reject through the task: the proposal is never in a `verifiedOnly` answer, and it stays in the history |
| An agent cannot verify | A token with the agent flag is never a candidate, and a completion by the author or by the person acted for raises the BPMN error |
| Forged provenance | A payload with provenance fields is refused and audited |
| Quota | The (n+1)-th proposal in the window is refused and audited |
| Fail closed | Fault injection into each adapter: an error denies the whole batch and the query answers 503 with no partial content |
| Hidden start, counts, estimate | A hidden start answers 404 exactly as an unknown id does. Result sizes, stops and the estimate never change with the number of hidden nodes (ADR-0589 §2–§3) |
| Batched equals naive | The batched walk equals the naive walk that decides one node at a time, as a property test over generated estates (ADR-0589 Confirmation) |
| F3, F5, F6 | One adapter test per gap: the definition rule is the real ADR-0071 rule, not the stub; an instance is decided by `instanceAccessOnLoop`; capabilities follow their register's rule |
| Auth off | `--knowledge --auth=false` does not start, and `api.New` with both returns an error |
| Audit | Every query, search, read and refusal writes exactly one audit line, and that line contains no content |

### Measurements

| What | How | Gate |
| --- | --- | --- |
| The default cap of 10,000 (ADR-0589's open question) | A benchmark in `api/knowledge/query` over a generated deep estate, with call chains 8–12 deep, policy fan-out up to 500, and 10⁵ and 10⁶ nodes, using the real adapters | p99 of a walk that is capped at 10,000 stays under 50 ms. If it does not, the default is lowered to what fits, and ADR-0589 is amended |
| Per-principal resolution with authentication on (AKE1S and AKE6 residual) | The same benchmark, with principals in 1, 10 and 100 projects | recorded in ADR-0587's As built section |
| Index rebuild at start | 10⁵ and 10⁶ nodes | recorded. The number answers ADR-0588's open question |
| Group commit throughput | concurrent writers | recorded. There is no gate in the slice |

## 7. The pull requests of the first slice, in order

Every PR:
- is small and mergeable alone
- is based on `main` (never stacked)
- is test-first (ADR-0018)
- passes `go test -race -timeout=45m ./...`, `go vet ./...`, `gofmt -l .` and the Windows vet line
- states its scale-out assessment

**Coverage.** The repository's statement floor is 95% and the total sits right at it, so **new code needs about 100% statement coverage**, including error paths. Hard-to-reach error paths use the existing fault-injection hooks, or are restructured so they can be reached.

Until PR 7, nothing is reachable from the binary. Until PR 14, the feature is incomplete, but it is off by default.

| # | Title | Depends on |
| --- | --- | --- |
| 1 | `api/graphmodel`: the catalogue and canonical identities | — |
| 2 | `objectauth` adapters for the owned kinds (closes F3, F5, F6) | 1 |
| 3 | `api/knowledge/native`: the Pebble assertion store | — |
| 4 | `api/knowledge/ontology`: vocabulary, extensions, validation | 1 |
| 5 | `api/knowledge/index`: CSR snapshot, delta, statistics, postings | 1, 3 |
| 6 | `api/knowledge/query`: the capped, authorized walk and search | 2, 5 |
| 7 | Activation: `--knowledge`, refusal with auth off, start-up and 503 | 3, 5 |
| 8 | Read routes and audit: query, search, point read | 6, 7 |
| 9 | Governed writes: assert, propose, quotas, native-object visibility | 4, 8 |
| 10 | The verification task and system process | 9 |
| 11 | The file import | 9 |
| 12 | MCP tools | 8, 9 |
| 13 | Erasure and retention | 3, 9 |
| 14 | The demonstration as an end-to-end test, the measurements, As built | all |

Implementation prompts follow. Each is meant to be handed to one agent or contributor as is.

### PR 1 — `api/graphmodel`: the catalogue and canonical identities

- **Goal.** Build step 1 of ADR-0420. Declare every kind and edge kind the first slice touches once, with its layer, tier, cardinality class, canonical identity grammar and visibility rule. Define the `Resolver` interface. No behaviour changes.
- **Files:**
  - `api/graphmodel/catalogue.go`: kinds, edges, layers
  - `api/graphmodel/identity.go`: parse and format `kind:identity`, with room for a `<tenant>~` prefix that is rejected for now
  - `api/graphmodel/resolver.go`: an interface with a batched `Resolve(ctx, ids)` and `Neighbours(ctx, id, edgeKinds)`
  - tests for all three
- **Tests first:**
  - every kind of semantic model §1 parses and formats round-trip
  - resolution state is never part of an id (`unresolved:` is refused)
  - every edge kind names declared endpoint kinds
  - a guard test lists the declared kinds against the set of resolvers registered in a table. The table is empty here, so the guard is written to accept a pending list, which later PRs empty
- **Done:**
  - the package imports nothing of `api`
  - 100% statement coverage
  - ADR-0420's Implementation moves to Partial, with an As built note
- **Coverage note:** pure code. 100% is expected.

### PR 2 — `objectauth` adapters for the owned kinds

- **Goal.** One `objectauth.Authorizer` per owned kind in `package api`, combined with `objectauth.ByKind`. Each delegates to the existing rule:
  - application and project: `artifactRole` and `checkProjectRole` (ADR-0071, ADR-0278)
  - process and definition: the deployment's project scope, replacing the `definitionReadable` stub **for knowledge reads only** (F3; the existing listings keep their ADR-0447 §5 behaviour, and the comment says so)
  - instance: `instanceAccessOnLoop` (ADR-0275, F5)
  - capability, value stream and stage: the register's rule, which is any signed-in identity, as the routes do, with the comment fixed (F6)
  - worker and decision: any signed-in identity, as their routes do today. If that is not the case, stop and record it

  Machine `Scope` and `Reach` narrow first (ADR-0410). Also add one resolver per owned kind that implements `graphmodel.Resolver` over the owners' read paths, so PR 1's pending list empties.
- **Files:**
  - `api/knowledgeauth.go` and `api/knowledgeauth_internal_test.go`
  - `api/knowledgeresolve.go` and its test
  - `api/bindingresolve` comment fix, if F6 is only the comment
- **Tests first:**
  - per kind: allow, deny, unknown id, owner-store error (fail closed), nil principal
  - a mixed-kind batch answers in input order
  - one batch makes one owner read per kind (count the reads)
  - per resolver: a round-trip of every local id
  - the per-principal resolution benchmark with authentication on (1, 10 and 100 projects)
- **Done:**
  - the guard of PR 1 has no pending kinds
  - F3, F5 and F6 each have a named test
  - ADR-0587's As built section gets the benchmark
- **Coverage note:** every owner-error branch needs a fault-injection test. The `InjectCorrupt*` hooks of `state` and the existing failing-store doubles cover most of them.

### PR 3 — `api/knowledge/native`: the Pebble assertion store

- **Goal.** ADR-0588 §1–§2:
  - a dedicated Pebble instance in a given directory
  - records under their id, and the four secondary key families, all but predicate + object led by the subject's canonical id (the partition seam)
  - one group-commit writer that commits with `Sync`; readers see only durable writes
  - UUIDv7 minting
  - supersession chains
  - idempotency by `(source, item, digest)`
  - an `idempotencyKey` for job-driven writes
  - recorded time set by the store, never by the caller (I6)
- **Files:**
  - `api/knowledge/native/{store,keys,commit,record}.go`
  - tests
  - `api/knowledge/native/crash_test.go`, a subprocess helper killed at random points
- **Tests first:**
  - write → read
  - supersede → chain
  - the same item twice → one record
  - same key, different content → conflict error
  - an as-of read at a valid time
  - recorded time is monotonic and stored
  - close and reopen
  - the SIGKILL loop (§6 Recovery)
  - Pebble errors on open, write and iterate are surfaced, never swallowed
- **Done:**
  - no import of `api`, `engine` or `state`
  - the crash test runs in CI on Linux and Windows
  - 100% coverage
- **Coverage note:** wrap Pebble behind a narrow internal interface, so each error path has a test double.

### PR 4 — `api/knowledge/ontology`: vocabulary, extensions, validation

- **Goal.** ADR-0586 §3:
  - the built-in predicates (`governs`, `derived-from`, `about`, plus what the demonstration needs), with allowed subject/object kind pairs, cardinality, literal types, qualifiers, and the personal-data flag
  - installation extensions as versioned records in the native store, `proposed` until verified
  - the version string `<builtin>.<installation>`
  - `Validate(statement)`, which refuses anything undeclared
  - the candidate groups for verification per predicate namespace
- **Files:** `api/knowledge/ontology/{builtin,extension,validate}.go` and tests.
- **Tests first:**
  - every built-in pair is accepted and its mirror refused
  - wrong literal types are refused
  - cardinality is enforced
  - an extension cannot shadow a built-in
  - an unverified extension cannot be used
  - the version string is recorded on each validated statement
- **Done:** 100% coverage, and no import of `api`.
- **Coverage note:** table-driven tests reach every branch.

### PR 5 — `api/knowledge/index`: CSR snapshot, delta, statistics, postings

- **Goal.** ADR-0588 §3 and ADR-0589 §5–§7:
  - build a CSR/CSC snapshot from `graphmodel.Resolver`s and the native store
  - degree statistics per kind (mean and p99)
  - per-asserted-edge filter attributes: verification, valid interval, recorded time, superseded-at
  - name and identity token postings
  - an append-only delta for native writes and verification changes
  - a background rebuild and an atomic swap
  - `Pin()` returns a snapshot and a delta length for one query
  - no literals or text in the index
- **Files:** `api/knowledge/index/{csr,delta,stats,postings,build,pin}.go` and tests.
- **Tests first:**
  - build from fixed resolvers, then neighbours in both directions
  - delta appends are visible only to pins taken after them
  - a swap never changes a pinned reader's view
  - statistics on a skewed estate
  - postings are prefix-matched
  - a build error leaves the old snapshot in place
  - the rebuild equals the incremental result (property test)
- **Done:** 100% coverage, with a `-race` test of concurrent pins, appends and swaps.
- **Coverage note:** pure in-memory code. The race test is the one that matters.

### PR 6 — `api/knowledge/query`: the capped, authorized walk and search

- **Goal.** ADR-0589 §1–§4 and §7:
  - the query JSON (start, steps, result kinds, `validAt`, verification mode, bounds; `knownAt` refused)
  - validation against the catalogue
  - one `objectauth.Check(See)` per level
  - `restricted` placeholders
  - a hidden start is "not found"
  - the visit cap and deadline produce `partial` with a reason
  - the estimate after the first authorized hop, refusing above ten times the cap
  - the past-time marking of non-asserted elements
  - search in batches of 64
  - a canonical-JSON digest for audit
- **Files:** `api/knowledge/query/{plan,walk,estimate,search,digest}.go`, tests, and `bench_test.go` for the deep estate.
- **Tests first:** every row of the §6 security table that concerns reads, plus:
  - batched equals naive (property)
  - the cap
  - the deadline (a fake clock)
  - the refusal
  - `validAt` on asserted edges only
  - the `verifiedOnly` and `includeRetired` modes
  - digest stability
- **Done:** 100% coverage. The deep-estate benchmark exists, and its first numbers are in the PR description.
- **Coverage note:** inject the authorizer and the clock.

### PR 7 — Activation: `--knowledge`, refusal with auth off, start-up and 503

- **Goal.**
  - The `--knowledge` flag and `ATLAS_KNOWLEDGE`, passed through `api.WithKnowledge()`.
  - The refusal with `--auth=false`, in `cmd/atlas` and again in `api.New`.
  - Open `<data-dir>/knowledge/` after the server's state is up. Build the index off the run loop. Until it is built, `/api/v1/knowledge/*` answers 503 `knowledge_index_building`.
  - Close the store on shutdown, after the HTTP server drains.
  - Include the directory in backups and in the disk reserve, following how the state store is included today.
  - Add the reserved job type index for `io.atlas.knowledge.verify` in `compiler`. No handler yet.
- **Files:**
  - `cmd/atlas/main.go` and its test
  - `api/server.go` (option and wiring)
  - `api/knowledge/service.go` (lifecycle)
  - `compiler/builder.go` and its index test
  - `api/knowledgeroutes.go`, which holds only the 503 stub for now
- **Tests first:** every row of the "Off means absent" and "Auth off" tests, plus:
  - start with the flag, then 503 until built, then 404 for a route that does not exist yet
  - an open error fails the start with the path named
  - a shutdown during the build does not leak or block
- **Done:** the full check sequence passes, including the Windows vet line. The flag is documented in `--help` and `docs/`.
- **Coverage note:** the `cmd/atlas` tests that run the server are slow. Keep the new tests to the flag-parsing and `api.New` levels where possible.

### PR 8 — Read routes and audit: query, search, point read

- **Goal.**
  - `POST /api/v1/knowledge/query`, `GET /api/v1/knowledge/search` and `GET /api/v1/knowledge/assertions/{id}`, all off the run loop.
  - The OpenAPI entries (`api/openapi.go`).
  - The audit lines `knowledge.query`, `knowledge.search` and `knowledge.read` through `audit()`.
  - Error mapping: 404, 422 and 503 as in §5.
- **Files:** `api/knowledgeroutes.go`, `api/openapi.go`, `logging` event names, and HTTP and internal tests.
- **Tests first:**
  - each status code
  - an audit line per request, with no content
  - the same answer through two principals with different scopes
  - a revoked role between two requests
- **Done:** the OpenAPI drift and registry tests pass, and the routes are absent without the flag.
- **Coverage note:** use the `newServerForErrors` and `deployTestHarness` patterns of `api`.

### PR 9 — Governed writes: assert, propose, quotas, native-object visibility

- **Goal.**
  - `POST /api/v1/knowledge/assertions` (modeler) and `POST /api/v1/knowledge/proposals` (signed-in callers, agents through their token).
  - Provenance and acting-for come from the principal, and a payload with provenance fields is refused and audited.
  - Ontology validation (PR 4).
  - The write permission on the container. The default container is the project of the subject, otherwise the author's ungrouped scope.
  - A per-principal quota for proposals, with an installation setting.
  - Writes reach the index through the delta, after the durable commit.
  - The `objectauth` adapter for native kinds (policy, source, assertion), following AKE6 §4: an assertion needs its container, its subject and its object to be visible.
  - The `knowledge.refused` audit line.
- **Files:** `api/knowledgewrite.go`, `api/knowledge/service.go` (rules), the native-kind adapter in `api/knowledgeauth.go`, and tests.
- **Tests first:** the §6 rows for forbidden edges, conflicting claims, forged provenance, quota and revoked permission on native objects, plus a write that becomes visible to the writer's next query.
- **Done:** 100% coverage of the new rules.
- **Coverage note:** quota windows need an injected clock.

### PR 10 — The verification task and system process

- **Goal.**
  - The handler for `io.atlas.knowledge.verify`, registered only with `--knowledge`. It reads the task's outcome (`verified`, `rejected` or `disputed`) and checks separation of duties:
    - the verifier is not the author
    - the verifier is not the person acted for
    - the verifier is not an agent
    - the verifier can see the statement

    A failed check raises a BPMN error. If the checks pass, it writes the verification to the native store, idempotently by job key, and only then completes the job.
  - The embedded system process `atlas-knowledge-verification`: a user task with candidate groups from the ontology's namespace, then the service task. It is deployed into the protected system project when the engine is on (ADR-0122).
  - A proposal (PR 9) starts one instance of it.
  - Ontology extensions use the same process with the `admin` group, and require a second administrator.
- **Files:**
  - `api/knowledgeverify.go` and its tests
  - the embedded BPMN under the system processes' directory
  - `compiler` tests for the job type
- **Tests first:** the §6 rows for a rejected AI proposal, an agent that cannot verify, and the verification retry (a kill between the write and the completion), plus an extension that needs a second administrator.
- **Done:** I1–I6 untouched, so no record type and no `applyToState` case is added. The handler's write happens after the job activation is durable.
- **Coverage note:** the retry path needs a store double that fails after the write.

### PR 11 — The file import

- **Goal.** `POST /api/v1/knowledge/imports` (admin):
  - a JSON Lines file, one statement per line, in the assertion API's shape plus an `item` id (§9 Q2)
  - the file is registered as `source:file/<sha256>` with a refresh interval of "never", so it is never stale
  - long text fields go to `api/docstore` and are referenced by digest
  - each line is validated, written idempotently and counted
  - the response reports written, skipped as duplicates, and refused with line numbers
  - the content is data and never interpreted
- **Files:** `api/knowledgeimport.go`, `api/knowledge/importer.go`, and tests with fixtures under `testdata/`.
- **Tests first:** the §6 row for duplicate ingestion, plus:
  - one bad line does not stop the good ones and is reported
  - a too-large file is refused (size limit)
  - text that looks like instructions is stored verbatim and marked as content
- **Done:** 100% coverage, including docstore errors.
- **Coverage note:** use the docstore's in-memory backend.

### PR 12 — MCP tools

- **Goal.**
  - Add `knowledge_query`, `knowledge_search`, `knowledge_read` and `knowledge_propose` in `mcp/tools_knowledge.go`, over the HTTP routes and with the same JSON.
  - List them only when the server reports the engine as enabled.
  - Mark literal text as content.
  - Add no tool to assert, verify, import or extend.
- **Files:** `mcp/tools_knowledge.go`, the tool registry and its contract and drift tests, and tests.
- **Tests first:**
  - the tools are listed only with the engine on
  - an agent token reads as its caller, narrowed by `Scope`/`Reach`
  - a proposal through MCP is `hypothesized`
  - no write tool exists
- **Done:** `tool_registry_contract_test` and `tool_registry_drift_test` pass.
- **Coverage note:** follow `mcp/http_coverage_test.go`.

### PR 13 — Erasure and retention

- **Goal.**
  - Statements whose predicate is marked as personal data are enciphered under the subject's key from ADR-0314's key store.
  - Erasure destroys the key, optionally followed by a delete range and a forced compaction of that subject's range, and then triggers an index rebuild.
  - Retention is set per kind, and by default it keeps policies and verification history.
- **Files:** `api/knowledge/native/erasure.go`, the key-store wiring in `package api`, and tests.
- **Tests first:**
  - the §6 recovery row for replay after erasure
  - the erased statements are unreadable over every route
  - other subjects are untouched
  - the index no longer has the edges
- **Done:** ADR-0314's erasure tests cover the knowledge store.
- **Coverage note:** the key-store error paths need doubles.
- **As cut (owner's decision, 2026-12-09):** PR 13 builds erasure by key destruction. Retention per kind and the optional delete range with a forced compaction move to PR 13b, because removing records touches idempotency keys, supersession chains and the rebuild. PR 13b purges to tombstones instead, which keep every key that points at a statement valid (ADR-0587, As built).

### PR 14 — The demonstration as an end-to-end test, the measurements, As built

- **Goal.**
  - One internal test runs §4 steps 1–6 against a real server with `--knowledge`, and every §6 negative case.
  - Run the deep-estate measurements of §6 and record them.
  - Update the "As built" sections and Implementation states of ADR-0420, ADR-0586, ADR-0587, ADR-0588 and ADR-0589, and of the ADR drafted with this document.
  - Add a page to the user documentation.
- **Files:** `api/knowledge_e2e_internal_test.go`, `docs/` pages, and the ADRs.
- **Done:** every §6 row maps to a named test, the owner reviews the evidence, and AKE10's first slice is accepted.
- **Coverage note:** this PR adds tests and docs only.
- **As cut (2026-12-09):**
  - **Fix first.** The measurement with the real adapters failed the gate, because every frontier batch read the project store again, not because of the cap. The owner chose to fix that first, in PR 14a (#1872): one read per request, and one lookup per object in a batch. PR 14 then added the demonstration and the remaining measurements. The demonstration is an external test, `api/knowledge_e2e_test.go`, so that it reaches the server only over HTTP and MCP.
  - **Rows not met as planned.** "Stale source" is not built, because the slice has no source that refreshes. "Conflicting claims" is held through verification and supersession, not reported as a finding. ADR-0590's As built section maps every row to its test.
  - **Accepted** by the programme owner on 2026-12-09.

## 8. After the first slice

Each later slice needs its own approval. None is authorized by approving this one.

- **AKE7, atlas integration.** It reconciles Panorama, the run graph, BPMN, DMN, CDA and IAE with the knowledge engine:
  - the successor view (ADR-0420 build step 4)
  - the drill from a number into the run graph (step 6)
  - CDA's technical-capability nodes, once CDA's open decision 3 is settled
  - IAE's PDP behind `objectauth.Intersect`, when IAE3 lands

  **Gate:** the first slice is accepted, and each integration keeps read-only compatible projections first.
- **AKE8, agents and knowledge sources.** It adds ingestion adapters for external sources as Worker Types, with cursors, freshness and failure marking, and full-text search over ingested text, with injection-safe rendering (ADR-0587 T7). It also adds MCP tools for governed process invocation through CDA and IAE.

  **Gate:** AKE6 (done) and AKE7, the agent-trust rules of ADR-0587 measured on real proposals, and the audit-volume question answered (ADR-0587's open question).
- **AKE3, distribution.** It decides partition ownership, routing, edge consistency, replication and recovery, on the seams this slice keeps: subject-led keys and one CSR segment per partition with ghost entries. It can run in parallel with AKE7 and AKE8.

  **Gate:** AKE2 (done), plus the measurements of this slice on real estates. It gates every distributed or scale-out claim.
- **AKE9, enterprise validation.** It defines and runs scale, recovery, failure, security and end-to-end evidence, including distributed operation.

  **Gate:** AKE3, AKE7 and AKE8. It gates enterprise claims, not the first slice.

## 9. Owner decisions (2026-12-08)

The owner accepted all five recommendations on 2026-12-08 and approved AKE10, which authorizes the production code of the first slice, PR by PR as §7 orders it.

1. **The activation flag.** The options are a dedicated `--knowledge` flag, which is off by default and refused with `--auth=false`, or an entry in a general feature list.

   **Decision (as recommended):** `--knowledge` with `ATLAS_KNOWLEDGE=1`. It matches `--vault` and `--user-provisioning`, it can be checked by itself against `--auth`, and turning it off is one flag.
2. **The format of the one file import.** The options are JSON Lines in the assertion API's shape, CSV, or ArchiMate exchange.

   **Decision (as recommended):** JSON Lines. It is the same shape as `POST /assertions`, so there is a single validation path, and it carries typed literals and qualifiers, which CSV cannot do without a schema. CSV and ArchiMate can follow as AKE8 adapters.
3. **Who owns the verification process.** It can be one shipped system process in the protected system project, or installations can model their own processes around the built-in task.

   **Decision (as recommended):** ship one system process in the first slice, so that separation of duties and the candidate groups are enforced in one place that installations cannot edit. Installation-authored processes that use the task can come later, once there is a need.
4. **How owner changes reach the index, and ADR-0588's open question.** Native writes go into the delta. For changes in the owned layers (deployments, the capability register), the options are a delta feed per owner, or marking the snapshot stale and rebuilding it in the background, debounced. Separately, the snapshot can be persisted or always rebuilt.

   **Decision (as recommended):** a debounced background rebuild on owner change, with answers that carry the snapshot's age, and always rebuilding at start. A rebuild takes 1.3 s at 10⁶ nodes, and owner changes are rare compared with queries. PR 14 measures the real numbers, and a per-owner delta or a persisted snapshot follows only if they require it.
5. **The cap gate.** PR 14 tests whether the default cap of 10,000 holds a p99 under 50 ms on the deep estate.

   **Decision (as recommended):** use that gate. If it fails, lower the default to the largest cap that meets 50 ms, and amend ADR-0589. The cap is an installation setting either way.

## 10. Residuals and risks

- **The adapters are as good as the owners' rules.** If an owner's rule is wrong, the knowledge engine is wrong in the same way. That is ADR-0587's deliberate choice ("one rule per object"), and the adapters' tests make it visible.
- **The first real estate will be shallow** for some time, like the synthetic ones. The deep-estate benchmark is generated. PR 14 records what it does not cover.
- **One maintainer.** Fourteen PRs, each small, form a long sequence. The order lets the work stop after PR 8 with a read-only engine that is useful on its own, if the owner wants that, but only if it stays off by default.
