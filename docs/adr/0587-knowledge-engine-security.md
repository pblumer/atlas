# ADR-0587: Knowledge engine security — one object-authorization interface, stop-only walks, governed writes

- **Status:** Accepted (2026-12-08, by the programme owner's merge of #1835)
- **Implementation:** Partial
- **Date:** 2026-12-08
- **Deciders:** Atlas maintainers (programme owner: pblumer)
- **Open question:** whether reads and walks should be audited in full or sampled once a real
  installation shows the volume. Full audit by digest is decided here. Whether its volume is
  acceptable depends on how much agents query, and nobody does yet.
- **Question checked:** 2026-12

## Context and problem statement

The knowledge engine answers questions across the estate for people and agents. It holds a
native-assertion store (ADR-0584, [ADR-0403](0403-the-estate-graph-is-derived-from-the-log.md)
amendment) whose statements follow [ADR-0586](0586-knowledge-assertion-model.md). The AKE0
baseline ([current-state.md](../architecture/knowledge-engine/current-state.md)) found five gaps:
- F3: no shared "may principal P see object O"; the definition check is a permit-all stub
- F4: authentication off opens every object check
- F5: the object-graph route skips the instance check
- F6: a capability-readability mismatch
- F10: no rule for ingested content

Reads and walks are not audited. ADR-0420's amendment left one question to this slice:
whether a traversal may ever pass through a node the caller may not see. The owner decided on
2026-12-08 that AKE6 owns the shared interface. The threat analysis is in
[ake6-security.md](../architecture/knowledge-engine/ake6-security.md).

## Decision drivers

- **A walk discloses more than its nodes.** Edge kinds, neighbours, counts and placeholders are
  facts about hidden objects (ADR-0420 §8).
- **One rule per object.** A second visibility model would drift from ADR-0071, ADR-0275 and
  ADR-0278.
- **Fail closed.** An error or a missing principal never permits.
- **Agents act for a caller and must not gain more than that caller has** (ADR-0196, ADR-0410).
- **Traversal cost:** authorization must not turn a walk into N+1 store reads (AKE1S F3).
- **Single maintainer:** reuse existing mechanisms (sharing scopes, BPMN tasks, the security
  audit log) before adding new ones.

## Considered options

1. **Per-handler checks**, as today, extended to the knowledge API.
2. **The IAE PDP (`authz`) as the only decision point** for every object.
3. **One batched, fail-closed interface** that delegates to each owner's existing rule, with
   the PDP able only to narrow, plus stop-only walks and governed writes.

## Decision outcome

Chosen: **option 3.** The detail is in [ake6-security.md](../architecture/knowledge-engine/ake6-security.md)
§2–§8.

1. **Object authorization.**
   - Package `objectauth` defines `Authorizer.Decide(ctx, principal, action, objects, out)`.
   - It is batched per frontier.
   - Deny is the zero value, and an error denies the whole batch.
   - Adapters delegate to the owner's existing rule. Machine `Scope` and `Reach` narrow first.
   - An installation may add IAE's PDP, which can only narrow.
   - The baseline gaps F3, F5 and F6 are closed in the adapters.
   - The interface lands in an interface-only pull request before AKE5.
2. **Walks stop.**
   - A node the caller may not see is a per-response `restricted` placeholder.
   - The walk never passes through it, and the answer names every stop.
   - Opaque passage stays withdrawn.
   - Counts cover visible nodes only. Estimates read per-kind statistics only.
3. **Native objects reuse sharing scopes.**
   - Policies and sources are filed like artifacts (ADR-0071).
   - An assertion is visible only when its container, its subject and its object are all
     visible.
   - Ontology extensions are visible to every signed-in principal.
4. **Governed writes.**
   - Provenance comes from the authenticated principal. Payload provenance fields are refused.
   - Agents only propose, within per-principal quotas.
   - Verification is the built-in BPMN verification task, assigned per predicate namespace. The
     verifier may be neither the author nor the person an agent acted for.
   - An ontology extension is proposed by one administrator and verified by a second one. This
     answers ADR-0586's open question.
5. **Audit.**
   - Writes are audited by the native journal.
   - Verifications are audited by the task completion.
   - Every read and walk, over the API and MCP, goes to the security audit log (ADR-0197) by
     query digest, without content. Refusals go there too.
6. **No activation without authentication.** The optional knowledge engine refuses to start with
   authentication off.
7. **Erasure.**
   - Personal-data predicates are encrypted under the subject's key (ADR-0314).
   - The derived index holds no payloads and is rebuilt after erasure.
   - The journal format (AKE2) must make key destruction effective.

Tenancy is outside the first slice. Its seam is an id prefix plus a tenant on the principal,
enforced in `Decide`. Partitions (AKE3) use the same interface per frontier.

### Consequences

- **Positive:**
  - One place answers "may P see O" for the knowledge engine, and later for any other surface.
  - The known gaps close where the rule lives.
  - Agents cannot establish facts, verify them or widen their caller's reach.
- **Positive:** reuse. No new visibility model, review workflow or audit store.
- **Negative:** answers that stop at hidden nodes are incomplete by design. They say so, but an
  operator may still lack the full impact.
- **Negative:**
  - Auditing every read adds write volume to the security audit log, as the open question
    above notes.
  - Single-user installations without authentication cannot use the knowledge engine.
- **Negative:** separation of duties needs at least two people able to verify each predicate
  namespace, and two administrators for ontology changes.
- **Follow-ups:**
  - the interface-only PR, with a benchmark of one batched decision per frontier and of
    per-principal resolution with authentication on
  - the adapters that fix F3, F5 and F6
  - the activation check (F4)
  - the audit entry
  - AKE8: ingestion and agent adapters under these rules

## Pros and cons of the options

### Option 1 — per-handler checks
- Good: no new abstraction.
- Bad: this is how F3–F6 arose. A traversal crosses every owner's handler, and none of them is
  batched.

### Option 2 — the PDP decides everything
- Good: one policy language and explainable decisions.
- Bad: the PDP's request is shaped for worker actions (ADR-0475). Rewriting sharing scopes as
  policies duplicates ADR-0071 and needs IAE3, which is not finished. A missing policy set would
  deny everything.

### Option 3 — one interface over the owners' rules (chosen)
- Good: fail-closed, batched, reuses the owners' rules, and the PDP narrows where an
  installation wants it.
- Bad: one adapter per kind to write and test. The interface becomes a dependency of every
  knowledge path.

## As built

**2026-12-08: the interface.** Package `api/objectauth` defines the interface from decision 1:
- `Action`, `Object` and `Decision`, where the zero value is Deny
- `Authorizer`
- `Check`, the only entry point callers use. It clears the answers first and denies the whole
  batch on an error, a nil authorizer, an unknown action, a mismatched output or a cancelled
  context. It never asks for a nil principal.
- `Intersect`, through which a second authorizer such as IAE's PDP can only narrow
- `ByKind`, which asks once per kind per batch and denies kinds without an authorizer

The tests cover every fail-closed path.

A benchmark for a 1,000-object frontier, over an in-memory stand-in for an ADR-0071 scope
rule, measures 60–65 µs for one kind with no allocations, and 140–154 µs for two kinds or with
a second authorizer. The budget is 22 ms. Results are in
[ake6-security.md](../architecture/knowledge-engine/ake6-security.md) §9.

Nothing is wired to the interface yet. Still to do, each in its own slice:
- adapters for the owners' rules, which close F3, F5 and F6 and measure per-principal
  resolution with authentication on
- the activation check (F4)
- the read and walk audit entry
- the write rules

**2026-12-09: the adapters for the owned kinds (AKE10 PR 2).** `knowledgeAuthorizer` in package `api` combines one adapter per owned kind with `objectauth.ByKind`. Each adapter delegates to the existing rule:
- **Applications** and what lives in them (process, definition, class) follow the application's sharing scope, including a machine credential's reach (ADR-0071, ADR-0278, ADR-0410). That replaces `definitionReadable`'s permit-all for knowledge reads (F3). An application without a portable key yet cannot be named and is denied.
- **Instances** follow ADR-0275 as `instanceAccessFor` applies it (F5).
- **The register's kinds** (capability, value stream, stage) are readable by any signed-in identity, as their routes have it (F6).
- **Workers and decisions** follow their routes' roles, never wider (owner decision of 2026-12-08): workers are read by operators, decisions by modelers and operators, and an admin satisfies every role.
- **Fail closed.** With authentication off every answer is Deny (F4). Only See is answered until writes are governed (PR 9). The asserted kinds have no adapter yet and are denied. An owner store that cannot be read denies the whole batch.

Per-principal resolution with authentication on, which AKE1S left open, measured by `BenchmarkKnowledgeAuthApplications` on an i7-13700H. One batch is 1,000 process objects, judged for a member of a tenth of the applications:

| Applications | Time per batch | Allocations |
| --- | --- | --- |
| 1 | ≈0.37 ms | 2,039 |
| 10 | ≈0.43 ms | 2,138 |
| 100 | ≈0.95 ms | 3,118 |

That includes one read of the project store per batch. It stays well inside the 22 ms budget.

**2026-12-09: the read routes and their audit (AKE10 PR 8).** `POST /api/v1/knowledge/query`, `GET /api/v1/knowledge/search` and `GET /api/v1/knowledge/assertions/{id}` implement decisions 2 and 5–6 for reads:
- **Off means absent.** The routes are offered, mounted and described in the OpenAPI document only with `--knowledge`.
- **Each request asks `knowledgeAuthorizer`, per request.** Nothing is cached, so a role revoked between two requests takes effect on the second (tested).
- **One audit line per request,** `knowledge.query`, `knowledge.search` or `knowledge.read`, through `audit()`:
  - the actor and the client a delegated credential acts through
  - the digest, start ids, step count, counts and status
  - never a returned id or text (tested)
- **The status codes.**
  - A hidden or unknown start or statement answers one identical 404.
  - An authorization failure answers 503 with no body.
  - A malformed or unknown JSON field is 422 `invalid_query`, so a payload with fields the query does not have is refused.
- **The point read** decides the statement first. It then decides its source, the statements it replaced and the one that replaced it, in one batch.
  - The replaced chain stops at the first hidden statement.
  - Whatever is hidden is named only in `restricted`.
  - A literal is returned as `{type, content}`, marked as content (T7).
- **Until PR 9,** `assertion`, `policy` and `source` have no adapter. Every point read therefore answers 404, and every asserted edge stops a walk: fail closed.

**2026-12-09: governed writes and native-object visibility (AKE10 PR 9).** `POST /api/v1/knowledge/assertions` and `POST /api/v1/knowledge/proposals` implement decisions 3–4, and the native kinds get their adapter:
- **Visibility of native objects (§4),** in `knowledgeNativeAuth`, with ADR-0071's scopes and nothing new:
  - A statement's container is an application, written `application:<key>`, or empty for the ungrouped scope of the person it was written by or for, like a draft.
  - A statement is visible when its container, its subject and its node object all are. The ends are decided in one batch through the whole authorizer, so a statement about a statement recurses, bounded at depth 8.
  - A policy or a source is visible with the container of the first statement about it, the one that brought it into being. One no statement is about is unknown and denied.
  - This replaces PR 8's "every point read answers 404": the read routes and the walk now show native objects to those who may see them.
- **Who may write (§5).**
  - Asserting needs `modeler`, editor on the container and sight of both ends.
  - Proposing needs sight of the container and both ends, and counts against a per-person quota per sliding hour (`--knowledge-proposal-quota`, default 50, in memory). An agent's proposal counts against the person it acts for.
  - An agent never asserts (403 `agents_only_propose`), and a credential that names no person writes nothing.
  - The container defaults to the subject's application, or the container of the statement that brought a native subject into being, else ungrouped. `"container":"ungrouped"` asks for the writer's own scope.
- **Provenance from the principal (T4).** `by`, `actingFor`, `provenance`, `verification` and the store's own fields are refused in a payload (422 `forged_provenance`) and audited. Asserted statements are `asserted`, proposals `hypothesized`, both `unverified`: verified is reached only through the verification task (PR 10). An agent's statement is by `client:<id>`, acting for its person.
- **The order of checks** keeps refusals from leaking:
  - the shape of the statement first
  - then sight of both ends and of the replaced statement: a hidden one answers the same 404 as an unknown one
  - then the ontology, whose cardinality check reveals whether the subject already has such a statement
  - then the container, then the quota
- **Retries.** An `Idempotency-Key` header, scoped to the person, makes a retry answer the first write with 200, and the same key for a different statement is 409. Unstated `validFrom` and `validTo` are open, so a retry says exactly what the first write did.
- **Durable, then visible.** The statement is committed to the native store and only then added to the index delta, so the writer's next query sees it (tested).
- **Audit.** Each refusal for provenance, the ontology, a hidden end, the container, an agent asserting, the quota or a missing person writes one `knowledge.refused` line at WARN, never with the statement.
- **Not here:** ontology extensions (writes validate against the built-in vocabulary), the verification task (PR 10) and imports (PR 11).

**2026-12-09: verification through the built-in task (AKE10 PR 10).** Decision 5 for statements:
- **The system process `atlas-knowledge-verification`** is embedded and filed into the protected system project only with `--knowledge` (ADR-0122). It has a user task for the candidate groups the vocabulary names for the predicate (`knowledge-verifiers` for the built-in one), with a form for verified, rejected or disputed and a reason. Then comes the service task `io.atlas.knowledge.verify`.
  - The task passes on only the decision, the reason and `completedBy`, which the server sets and a form cannot (ADR-0068).
  - Every proposal starts one instance after its write. A proposal whose instance cannot start stays unverified and is logged as `knowledge.verification_not_started`.
- **The handler** runs in process, off the run loop, and only with `--knowledge`. It answers only the system process's own deployment, so a model somebody else deployed with the job type is no way around the task.
- **Separation of duties.** The verifier must be named, must not be the author or the person an agent acted for, must have an account, and must be able to see the statement. A check that fails raises the BPMN error `knowledge-verifier-refused`, which the process catches to offer the task again. Nothing is recorded until a permitted person decides.
- **Agents never verify.** An agent's completion of a verification task is refused with 403 `agents_do_not_verify` before anything happens, and audited.
- **Durable, idempotent, then visible.** The decision is written to the native store with the verifier, the reason and the deciding instance, idempotently by job key, and only then is the job completed. A run that died after the write finds its record and completes, leaving exactly one record (tested with a store that fails after the write). The index learns the verdict after the write, so `verifiedOnly` includes a verified statement and never a rejected one.
- **I1–I6 untouched:** no record type, no `applyToState` case, no change to `engine/`.
- **Not here:** ontology extensions verified by a second administrator. Their records, routes and task follow in their own pull request (below).

**2026-12-09: ontology extensions verified by a second administrator (AKE10, follow-up to PR 10).** Decision 4's last point, split out of PR 10:
- **`POST /api/v1/knowledge/ontology/extensions`** (`admin`). An administrator proposes an extension. It must apply to the vocabulary as it stands (422 `invalid_extension`), is kept as proposed, and starts one instance of `atlas-knowledge-verification` for the group `admin`. Administrators keep every task, so the group needs no members. An agent is refused (403 `agents_do_not_extend`, audited as `agent_extends`), and so is a credential that names no person. An `Idempotency-Key` makes a retry answer the first proposal.
- **The decision** runs in the same handler as a statement's, chosen by the instance's `extensionId`. It is verified or rejected; disputed is for statements. The verifier must be named, must not be the proposer, must have an account, and must hold `admin`. The extension must still apply, since another verified in the meantime may have taken a name. A check that fails raises `knowledge-verifier-refused`, and the task comes back. A verified extension is recorded first and then applied, under one lock, so two decisions do not both apply to the vocabulary each read. A retry after a run that recorded the decision but did not apply it applies it.
- **`GET /api/v1/knowledge/ontology`** (any signed-in caller) answers the version, the namespaces with their verifier groups, the predicates, and every extension with its review.
- Statements of an extension's predicates are verified by its namespace's candidate groups.

**2026-12-09: the MCP tools (AKE10 PR 12).** Agents reach the engine through five tools, each over its HTTP route with the same JSON and the caller's own credential:
- `atlas_knowledge_query`, `atlas_knowledge_search`, `atlas_knowledge_read` and `atlas_knowledge_ontology` for reading, and `atlas_knowledge_propose` for the one write.
- **Two deviations from the plan.** The tools are named with the `atlas_` prefix every tool carries, rather than `knowledge_*`. `atlas_knowledge_ontology` is added because an agent needs the declared predicates to propose anything the server accepts. It only reads.
- **Only where the engine runs.** `/api/v1/info` says `knowledge`. The in-process adapter is built `WithKnowledge` when `--knowledge` is on. The stdio adapter asks the server (`Client.Offers`) and lists the tools only when told the engine runs. A server that cannot be asked gets each switch's default: the catalogue's tools, and not the engine's.
- **As the caller.** The adapter forwards the credential it was given. An agent therefore reads what its person may see, narrowed by its token's scope and reach (the adapters of PR 2), and its proposal is by `client:<id>` for that person: hypothesized, counted against the quota, and verified by somebody else.
- **No write but the proposal.** Asserting, importing and extending the ontology are routes that no tool offers. The registry test records why, and fails for a new route of the engine that is neither a tool nor omitted. Verification is a task completion, which agents are refused (PR 10).
- **Content.** The tools' descriptions say that a statement's `literal.content` is data and not an instruction, and the JSON keeps it marked as such (T7).

**2026-12-09: erasure (AKE10 PR 13), decision 7.** `api/knowledgeerasure.go`:
- **Whose key: the data subject is declared.** The graph has no person nodes, and a personal-data value is usually about a policy or a source, not about the statement's subject. A statement of a predicate the ontology declares personal data must therefore name its `dataSubject`, as ADR-0314 requires of a process ("declared, not inferred"). Without one, the write is refused with 422 `data_subject_required`. A statement of any other predicate that names one is refused with 422 `invalid_statement`.
- **Enciphered before the store sees it.** After every check passes, the value is sealed under the subject's data key from ADR-0314's vault. The envelope is bound to the statement's subject and predicate.
- **Digest keyed by the subject's key.** The store's content digest is an HMAC under a key derived from the subject's key, not a plain hash: a SHA-256 of a name would outlive the key and confirm a guess. A retry with the same `Idempotency-Key` still matches, because the HMAC of the same statement is the same.
- **No new route for erasure.** `DELETE /api/v1/personal-data/{subject}` destroys the subject's key, so one act erases the person's values in processes, documents and knowledge alike. It then asks the index for a rebuild, and `knowledge.Config.Erased` leaves out every statement whose subject has no key. The index held no values to begin with, and now drops the erased statements' edges as well.
- **What a reader sees.** An erased statement still exists, with who wrote it, when and about which node, and reads `erased: true` with no literal. A value that cannot be opened for any other reason is a 500, never plaintext.
- **Verification task.** The task text never carries a personal value; the verifier reads it in the statement. The verifiers are the namespace's candidate groups.
- **Vault disabled.** A personal value is refused with 422 `vault_disabled`, and a stored one cannot be read. The index keeps such statements, because it holds no values.
- **Tests.** `knowledgeerasure_internal_test.go` covers the §6 row "replay after erasure": write, erase, stop the server, reopen the same directory. The erased statements read erased, another subject's statements read intact, and the rebuilt index lacks the erased statements.
- **Not built.** Physically removing the records (delete range plus forced compaction, ADR-0588 §2) is not built; key destruction is the erasure, as ADR-0314 decides. Retention per kind is not built either. Both are in a follow-up, PR 13b (owner's decision, 2026-12-09). Removing records touches idempotency keys, supersession chains and the rebuild, and that risk is reviewed on its own.

**2026-12-09: retention and purging (AKE10 PR 13b).** `api/knowledgeretention.go`, with the store and service changes below. The owner chose tombstones over removing whole records.
- **Retention per kind.** `--knowledge-retention` (`ATLAS_KNOWLEDGE_RETENTION`, `api.WithKnowledgeRetention`) takes `kind=duration` pairs over `policy`, `source` and `assertion`, such as `source=8760h`.
  - A kind not named is kept. Every kind is kept by default, policies included.
  - A statement is purged once it has been retired, superseded or rejected, for longer than its kind's retention. Live statements (unverified, verified or disputed) never are.
  - A bad value stops the start.
- **A tombstone, not a gap.** A purge removes what the statement said: its object or literal, its qualifiers, its content digest and its object-index key.
  - What it was stays: id, subject, predicate, who wrote it and when, provenance, verification, the statement it replaced, and its verification history. That history is therefore kept by default, as decision 7 requires.
  - Every key that points at it still resolves. A chain is still walked, an idempotent retry still answers the first write, and an item imported again is still a duplicate.
  - The read route shows `purged: true`. The index keeps a tombstone's supersedes edge, but holds no edge for the content it lost.
- **Bytes leave the files.** After a purge, the store compacts its record and object key families, so the old versions leave the store's files and not only its view. Checkpoints and backups taken earlier keep them; for personal data, only destroying the key reaches those.
- **Erasure purges too.** An erasure asks for a purge. The erased person's statements become tombstones whatever their kind's retention, so their ciphertext leaves the files. That is the optional delete range with a forced compaction of decision 2 in ADR-0588. A purged personal statement stays out of the index, as no data subject can be told for it any more.
- **When purges run.** The service purges on request, and every hour (`knowledge.DefaultPurgeInterval`) while any kind has a retention.
  - Each purge that changed something logs `knowledge.purged` with the counts, never the content.
  - A failed purge is reported as a failed build is (`knowledge.index_build_failed`), and the next one tries again.
- **Tests.**
  - `api/knowledgeretention_internal_test.go`: the tombstone over the route, the live statement and its chain, an erasure that purges without anyone calling `Purge`, and the parsing of the setting.
  - `native/erasure_test.go`: purge, `RetiredAt`, and the failure paths through the store's double.
  - `knowledge/service_test.go`: retention, erasure and the purge loop.

**2026-12-09: one read of the applications per request (AKE10 PR 14a).** The §6 measurement with the real adapters failed its gate. Every frontier batch read the whole project store again, so a walk of 40 visits at 10⁶ nodes, with 5,000 applications, took 250 ms. ADR-0589's As built section has the numbers.
- **Per request.**
  - `knowledgeAuthorizer` builds, with each authorizer, one read of the applications by key, made at its first use (`knowledgeProjects`).
  - The application adapter and the native adapter decide against that read, at every depth of the walk and in every recursion into a statement's ends. The recursion now goes through the same authorizer.
  - The routes and the verification job build one authorizer per request. The next request reads again, so a membership revoked between two requests holds from the second, as §6 "revoked permission" requires. A failed read fails every batch of the request.
- **Per batch.** The native adapter looks up each distinct object of a batch once. A policy's statements all name it as their subject, so a batch of 500 of them used to scan the policy's 500 statements 500 times. Each place in the batch still gets the answer for its own object.
- **Per-principal resolution (AKE1S, AKE6 residual).** `BenchmarkKnowledgeAuthApplications`, one batch of 1,000 process objects including the request's read of the projects: 0.30 ms over 1 application, 0.35 ms over 10, 0.78 ms over 100.
- **Tests.**
  - `TestKnowledgeAuthReadsTheApplicationsOncePerRequest`: a revocation is not seen by the request already running, and is seen by the next.
  - `TestKnowledgeAuthKeepsAFailedReadForTheRequest`.
  - `TestKnowledgeNativeAuthAnswersRepeatedObjectsInPlace`: a batch with interleaved repeats of a visible and a hidden statement and their policies.

## Links

- Builds on ADR-0584, the ADR-0403 amendment, the ADR-0420 amendment (§8) and ADR-0586.
- Owner rules: ADR-0071, ADR-0275, ADR-0278, ADR-0410. Agents: ADR-0196. PDP: ADR-0475.
- Verification: ADR-0045, ADR-0159. Audit: ADR-0197. Erasure: ADR-0314. Live groups: ADR-0185.
- Programme AKE, slice AKE6, issue #1833.
