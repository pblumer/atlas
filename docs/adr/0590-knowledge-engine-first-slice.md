# ADR-0590: Knowledge engine first slice — activation, package placement, verification process and file import

- **Status:** Accepted (2026-12-08, by the programme owner's decision after the merge of #1848)
- **Implementation:** Partial
- **Date:** 2026-12-08
- **Deciders:** Atlas maintainers (programme owner: pblumer)
- **Open question:** whether the default visit cap of 10,000 meets its gate (p99 under 50 ms
  on the deep estate) and how long the index rebuild takes at start; PR 14 of
  [ake10-first-slice.md](../architecture/knowledge-engine/ake10-first-slice.md) measures both.
  The owner answered the five questions of §9 on 2026-12-08 as recommended.
- **Question checked:** 2026-12

## Context and problem statement

The knowledge engine's design records are accepted:
- [ADR-0584](0584-knowledge-engine-boundaries.md): boundaries
- [ADR-0586](0586-knowledge-assertion-model.md): assertions
- [ADR-0587](0587-knowledge-engine-security.md): security
- [ADR-0588](0588-knowledge-store-formats.md): storage
- [ADR-0589](0589-knowledge-query-model.md): query
- the amendments of [ADR-0403](0403-the-estate-graph-is-derived-from-the-log.md) and
  [ADR-0420](0420-one-graph-model-several-projections.md)

The programme allows no production code until the owner approves the first vertical slice
(AKE10). The accepted records say *what* the engine does. They leave five things open that
the first implementation cannot start without:
- how the engine is switched on, and where the refusal with authentication off sits
- which packages the code lives in, and which way they depend
- what the "built-in verification service task" is concretely: a job type and a process
- the one file import's format
- how changes in the owned layers reach the derived index

[ake10-first-slice.md](../architecture/knowledge-engine/ake10-first-slice.md) works these out
for the first slice and orders its fourteen pull requests.

## Decision drivers

- **Optional and absent when off** (ADR-0584). An installation that does not enable the engine
  must not carry its directory, routes, tools or handlers.
- **No activation without authentication** (ADR-0587 §6, baseline F4), enforced where an
  embedder cannot get around it.
- **I1–I6 untouched:** no WAL record type, no `applyToState` case, no hot-path change.
- **One rule per object** (ADR-0587). The owners' rules stay where they are.
- **Testable in isolation.** A single maintainer needs the knowledge packages to be testable
  without a server.
- **Scale-out seams kept** (AGENTS.md): the subject-led keys, one CSR segment per partition,
  and the tenant prefix in ids.

## Considered options

1. **Everything in `package api`**, as handlers and helpers beside the existing routes.
2. **A separate knowledge service process** that talks to the server over HTTP.
3. **Per-area packages under `api/knowledge/...` and `api/graphmodel`, behind the
   `graphmodel.Resolver` and `objectauth.Authorizer` interfaces that `package api`
   implements, switched on by one flag** (chosen).

## Decision outcome

Chosen: **option 3.**

1. **Activation.**
   - The flag `--knowledge` (environment `ATLAS_KNOWLEDGE=1`) is off by default and passed
     as `api.WithKnowledge()`.
   - With `--auth=false`, `cmd/atlas` refuses to start, and `api.New` returns an error
     when it gets both options.
   - The engine's data lives in `<data-dir>/knowledge/` and is opened after the server's
     state is up.
   - The routes answer 503 until the index is built.
   - When the flag is off, the directory, routes, MCP tools and job handler are all absent.
2. **Packages and their dependency direction.**
   - `api/graphmodel` holds the catalogue and the identities of ADR-0420 §1, §3 and the
     `Resolver` interface.
   - The `api/knowledge` service sits over four packages:
     - `api/knowledge/native`: the Pebble store
     - `api/knowledge/ontology`
     - `api/knowledge/index`
     - `api/knowledge/query`
   - None of these packages imports `api`, `engine` or `state`.
   - `package api` implements the resolvers and the `objectauth` adapters, because the
     owners' rules live there.
   - MCP tools sit in `mcp/tools_knowledge.go`, over the HTTP routes.
3. **The verification task.**
   - It is a reserved job type, `io.atlas.knowledge.verify`, with a handler registered
     only when the engine is on.
   - It runs in a shipped system process, `atlas-knowledge-verification`, deployed into
     the protected system project (ADR-0122): a user task assigned to the candidate
     groups that the ontology declares for the predicate's namespace, then the service
     task.
   - The handler checks separation of duties, writes the verification to the native
     store idempotently by job key, and only then completes the job.
   - A failed check is a BPMN error.
   - No record type or `applyToState` case is added.
4. **The one file import** is JSON Lines, in the assertion API's shape plus an item id.
   - It is registered as `source:file/<sha256>`.
   - Long text goes to the document store by digest.
   - Each line is written idempotently by `(source, item, digest)`.
5. **Index freshness.**
   - Native writes and verification changes reach the index through its delta, after the
     durable commit.
   - Changes in the owned layers mark the snapshot stale and trigger a debounced
     background rebuild. Answers carry the snapshot's age.
   - The snapshot is always rebuilt at start; it is not persisted in the first slice.

### Consequences

- **Positive:**
  - Nothing changes for installations that do not opt in.
  - The knowledge packages can be tested without a server.
  - The owners' rules are reused rather than copied.
  - The hot path and the log are untouched.
- **Positive:**
  - Separation of duties and candidate groups are enforced in one process that
    installations cannot edit.
  - Imports and API writes share one validation path.
- **Negative:**
  - The adapters in `package api` grow the largest package further.
  - A debounced rebuild means answers can lag owner changes by the debounce plus the
    rebuild time. The answer says how old its snapshot is.
- **Negative:** installations cannot shape the verification workflow in the first slice.
- **Follow-ups:**
  - the fourteen pull requests of
    [ake10-first-slice.md](../architecture/knowledge-engine/ake10-first-slice.md) §7, in
    order
  - the cap measurement on a deep estate (ADR-0589's open question)
  - the index rebuild time on real estates (ADR-0588's open question)

## Pros and cons of the options

### Option 1 — everything in `package api`
- Good: there is no interface to design, and the owners' rules are at hand.
- Bad:
  - `package api` is already the largest package, and under `-race` its tests take over
    twenty minutes.
  - Storage and query code there could only be tested through the server.
  - The scale-out seam, a separate knowledge node later, would have to be dug out again.

### Option 2 — a separate knowledge service process
- Good: hard isolation, and a ready seam for AKE3.
- Bad:
  - Single-binary standalone operation (ADR-0011) is lost.
  - Every authorization becomes a network round trip, against AKE1S F3.
  - It decides AKE3's question before AKE3.

### Option 3 — per-area packages behind two interfaces, one flag (chosen)
- Good:
  - testable in isolation
  - absent when off
  - the owners' rules are reused
  - a separate process can host the packages later without rewriting them
- Bad: two interfaces to keep stable, and one adapter or resolver per owned kind.

## As built

**2026-12-09: activation (AKE10 PR 7).**
- **The flag.** `atlas serve --knowledge`, or `ATLAS_KNOWLEDGE=true`, read strictly like `ATLAS_CATALOGUE`. It reaches the server as `api.WithKnowledge()`. Without it, no directory is created, no store is opened, and `/api/v1/knowledge/` is not mounted.
- **Refused with authentication off.** `cmd/atlas` refuses `--knowledge` with `--auth=false` right after parsing the flags, before anything is opened, in one line that names both. `api.New` repeats the check and returns `ErrKnowledgeWithoutAuth`.
- **The service** is `api/knowledge`. It imports neither `api` nor `engine` nor `state`, and the owners reach it as index sources. Start-up, the 503 while building, shutdown, backups and the disk reserve are recorded in ADR-0588's As built section.
- **The owners' resolver** is registered as the index's only owner source. A `graphmodel.Registry` is not built yet, because nothing reads one before the point reads of PR 8.
- **The verification job type** `io.atlas.knowledge.verify` holds reserved index 43, with no handler. Its row in the release registry classes it as the engine's own work.

**Not built:** the routes (PR 8 onward), governed writes, the verification task and process, the import, the MCP tools, and erasure.

**2026-12-09: the demonstration, the acceptance tests and the measurements (AKE10 PR 14).**
- **The demonstration.** `TestKnowledgeDemonstrationEndToEnd` in `api/knowledge_e2e_test.go` runs §4 steps 1 to 6 against one server started with `--knowledge`, authentication and the system processes. Everything goes through HTTP: users, the verifiers' group, the application and its members are made by the administrator's requests, and the process is deployed into the application.
  - **Step 1, import.** root imports a policy, its `governs` edge and its text. The same file again writes nothing.
  - **Step 2, associate.** alice asserts a policy of her own. An undeclared pair and forged provenance are refused.
  - **Step 3, traverse.** dave walks from the process to what governs it.
  - **Step 4, propose.** root's agent proposes over MCP, with a token root approved.
  - **Step 5, verify.** carol, in `knowledge-verifiers`, decides through the task: one proposal verified, one rejected, one disputed. dave, outside the group, cannot complete it.
  - **Step 6, observe.** The verified statement shows carol and the deciding instance. A `verifiedOnly` walk includes it and leaves out the rejected and disputed ones. The imported statement shows its file source.
  - **Then.** A second label is refused until it supersedes the first. dave is removed from the application, and his next walk answers 404 for the process, exactly as for an unknown one.
- **§6, row by row.**

  | Row | Test |
  | --- | --- |
  | Crash during group commit | `native.TestCrashDuringGroupCommit` (a subprocess killed at random points, reopened and checked) |
  | Replay after erasure | `TestKnowledgePersonalDataIsErasedByTheSubjectsKey` (erase, close, reopen: unreadable, out of the index, the rest intact) |
  | Index rebuild | `index.TestRebuildEqualsIncremental`, `TestAWriteDuringTheBuildIsReplayed` |
  | Verification retry | `TestKnowledgeVerificationRetryWritesOnce` |
  | I1–I6 intact | Not a rerun with the flag: the flag never reaches `engine`, `state` or the WAL. `TestPackageImportsNoServer` and `TestNoForbiddenImports` keep `api/knowledge` from importing them, no WAL record type or `applyToState` case was added, and the only registry change is the reserved job type 43 |
  | Off means absent | `TestKnowledgeIsAbsentWithoutTheFlag`, `TestKnowledgeToolsAreOfferedOnlyWithTheEngine`, `TestKnowledgeVerificationProcessOnlyWithTheEngine` |
  | Forbidden edge or property | `TestKnowledgeWriteValidatesAgainstTheOntology`, `ontology.TestUndeclaredAndMalformedStatementsAreRefused`, the demonstration |
  | Conflicting claims | The demonstration: a disputed claim stays and is walked marked `disputed`, never as a fact. A second value of a single-valued predicate is refused unless it supersedes the first, which stays in the chain. **As cut:** contradictions are held through verification and supersession. A disagreement is not reported as a finding of its own |
  | Stale source | **Not built.** The slice's only source kind is a file, `source:file/<sha256>`, which cannot go stale under its digest. Staleness comes with the first source that refreshes |
  | Duplicate ingestion | `TestKnowledgeImportWritesOnceAndKeepsItsText`, the demonstration |
  | Revoked permission | `TestKnowledgeQueryFollowsTheOwnersRulesPerRequest`, `TestKnowledgeRevokedPermissionHidesNativeObjects`, `TestKnowledgeAuthReadsTheApplicationsOncePerRequest`, the demonstration |
  | Rejected AI proposal | `TestKnowledgeRejectedProposalIsNeverAFact`, the demonstration |
  | An agent cannot verify | `TestKnowledgeAnAgentCannotVerify`, `TestKnowledgeVerifierMustBeSomeoneElseWhoMaySeeIt` |
  | Forged provenance | `TestKnowledgeWriteRefusesForgedProvenance`, `TestAnAgentProposesKnowledgeOverTheTransport`, the demonstration |
  | Quota | `TestKnowledgeProposalQuota`, `TestQuotaIsASlidingWindowPerKey` |
  | Fail closed | `TestKnowledgeAuthFailsClosed`, `TestKnowledgeNativeAuthFailsClosed`, `query.TestAnAuthorizationErrorAnswersNothing`, `TestKnowledgePersonalDataFailsClosed` |
  | Hidden start, counts, estimate | `query.TestAHiddenStartIsNotFound`, `query.TestTheEstimateCountsTheVisibleFrontierOnly`, `query.TestSearchAuthorizesInBatchesAndNeverCountsHiddenHits` |
  | Batched equals naive | `query.TestBatchedEqualsNaive` |
  | F3, F5, F6 | `TestKnowledgeAuthApplicationScopedKinds`, `TestKnowledgeAuthInstancesFollowADR0275`, `TestKnowledgeAuthRegisterKindsAreReadableByAnySignedInIdentity` |
  | Auth off | `TestKnowledgeIsRefusedWithoutAuth`, `TestServeRefusesKnowledgeWithoutAuth`, `TestCheckKnowledgeAuth` |
  | Audit | `TestKnowledgeQueryAnswersAndAuditsWithoutContent` |
  | The default cap | `BenchmarkKnowledgeDeepEstate`. ADR-0589's As built section has the numbers and the gate: met at 10⁵ nodes, at its edge at 10⁶ |
  | Per-principal resolution | `BenchmarkKnowledgeAuthApplications`, in ADR-0587's As built section |
  | Index rebuild at start | `index.BenchmarkBuild`, in ADR-0588's As built section |
  | Group commit throughput | `native.BenchmarkGroupCommit`, in ADR-0588's As built section |

- **User documentation.** [docs/knowledge-engine.md](../knowledge-engine.md).
- **Accepted.** The programme owner accepted AKE10's first slice on 2026-12-09, with the two rows *as cut* above: stale sources, and disagreements as findings. Both stay with the slices that bring a refreshing source and findings.
- **Open:** whether to keep an index of the applications across requests, to remove the floor at 10⁶ nodes (ADR-0589).

**2026-12-10: the index follows its owners.**
- **What was wrong.** Until then only a native statement asked for a rebuild. A change to an owner, such as a deploy, a new worker, capability, value stream, application or class, or a redirected call, reached the graph only with the next statement or the next start. The Atlas Graph view and the projection would have shown an estate that was out of date, and nothing on screen would have said so. That contradicted the consequence above, that answers lag owner changes only by the debounce plus the rebuild time.
- **The fix.** `sidecar.Store` has an `OnChange` hook, called after every successful `Save` and `Delete`. With the engine on, the server registers `knowledgeOwnersChanged` on every store the owned kinds are read from:
  - projects
  - workers
  - call overrides
  - capabilities, and the realizations bundles bring
  - value streams
  - information models
  - deployments and decision deployments

  The starmap's hook for structural changes, `forgetLandscape`, asks too. The index debounces the requests, so a burst of writes costs one rebuild. Runtime writes, such as instances, tasks and jobs, touch none of these stores and ask for nothing.
- **Tested.** `TestTheKnowledgeIndexFollowsItsOwners` deploys a process and creates a capability and a worker after the first build, with no statement. All three reach the projection, and the capability leaves it once it is deleted. `TestStoreOnChangeHearsEveryWrite` covers the hook. The observed-numbers test no longer writes a statement to force a rebuild.

## Links

- [ake10-first-slice.md](../architecture/knowledge-engine/ake10-first-slice.md), issue #1846
- amended by ADR-draft-knowledge-on-by-default (the flag is on by default; with `--auth=false` it stays off unless asked for)
- ADR-0584, ADR-0586, ADR-0587, ADR-0588, ADR-0589; the ADR-0403 and ADR-0420 amendments
- Per-area services: ADR-0147. Protected system project: ADR-0122. User-task candidates:
  ADR-0045. Erasure: ADR-0314. Disk reserve: ADR-0481. Single binary: ADR-0011.
