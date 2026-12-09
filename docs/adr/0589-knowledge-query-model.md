# ADR-0589: Knowledge query — a structured, capped walk authorized once per frontier

- **Status:** Accepted (2026-12-08, by the programme owner's merge of #1843)
- **Implementation:** Partial
- **Date:** 2026-12-08
- **Deciders:** Atlas maintainers (programme owner: pblumer)
- **Open question:** whether the default visit cap of 10,000 holds. It is extrapolated from
  the ≈0.5 µs per visit measured on hubs of a shallow synthetic estate, not measured; AKE10
  measures it on a real estate with deep `calls` chains. The owner answered the three
  questions of [ake5-query.md](../architecture/knowledge-engine/ake5-query.md) §8 on
  2026-12-08 as recommended.
- **Question checked:** 2026-12

## Context and problem statement

[ADR-0420](0420-one-graph-model-several-projections.md) §6 makes queries structured
traversals, estimated before they run. Its amendment of 2026-12-08 withdraws opaque
passage, so *Stop* is the only mode. The other three records the query must satisfy:

- [ADR-0586](0586-knowledge-assertion-model.md) gives asserted facts valid time, recorded
  time, provenance and verification.
- [ADR-0587](0587-knowledge-engine-security.md) requires:
  - one batched, fail-closed object decision per frontier (`api/objectauth`)
  - no counts over hidden objects
  - estimates from per-kind statistics only
  - audit by digest
- [ADR-0588](0588-knowledge-store-formats.md) puts the walk on a CSR snapshot plus a
  delta, and hands AKE5 the start-aware estimate and a hard visit cap.

What none of these says is what a query contains, how its bounds behave, how the walk
and the authorization meet, and what the index must carry for the filters. AKE5 derived
the first slice's use cases and measured a spike on seeded 1k–1M estates:
[ake5-query.md](../architecture/knowledge-engine/ake5-query.md), spike `spike/ake5`
`db46b350d`.

## Decision drivers

- **The first slice's questions must be answerable** (U1–U6): impact, dependencies,
  governance scope, governance as of a date, provenance, and search.
- **No disclosure of what the caller may not see** (ADR-0587 T1–T3), including through
  refusals and estimates.
- **Bounded work per query, whatever the estate**, and the engine first (I3).
- **No second query engine** if a textual language is added later (ADR-0420 §6).

## Considered options

1. **A textual language from the start** (an openCypher subset, as PR #911 began)
2. **A structured query as data, with the estimate as the only bound** (ADR-0420 §6 as
   written)
3. **A structured query as data, with a hard cap as the guarantee and the estimate
   refusing only what cannot fit** (chosen)

## Decision outcome

Chosen option: **3**, because every use case fits a start, typed steps and filters, and
because the measurements show that the estimate is safe but pessimistic, while a capped
walk is cheap.

1. **The query is data.**
   - It holds:
     - start ids
     - steps (edge kinds, direction, depth; `*0..depth` semantics)
     - result kinds
     - `validAt`
     - a verification mode: default per ADR-0586 §5, `verifiedOnly`, or `includeRetired`
     - bounds
   - Undeclared edge kinds are refused.
   - There is no textual language until a use case needs one.
2. **Authorization once per level.**
   - Each level's undecided nodes go to `objectauth.Check(See)` in one batch.
   - Denied nodes become per-answer `restricted` placeholders that name only the visible
     node and the edge kind. The walk never passes them.
   - A hidden start is "not found".
   - An authorization error ends the query with no answer.
   - Counts, result sizes and estimates cover only what the caller may see past.
3. **Bounds.**
   - The **hard visit cap** and a **deadline** are the guarantee. When either is hit, the
     answer is partial and says why.
   - The **estimate** is taken after the first authorized hop. It reads per-kind
     statistics and the visible frontier, never the raw first hop, which could disclose a
     hidden degree. It refuses only above a ceiling well over the cap (owner decision 1).
   - The installation sets the cap's and the deadline's ceilings, and a query can only
     lower them.
4. **Time.**
   - `validAt` filters asserted edges.
   - Modeled and derived elements are current facts and are marked as such in a past-time
     answer (owner decision 2).
   - `knownAt` is reserved (owner decision 3).
5. **The index carries the filters, not the facts.**
   - For asserted edges the derived index keeps verification, valid interval, recorded
     time and superseded-at. A verification change is a delta record.
   - No literals or text go into the index.
   - Full records are read from the native store for returned elements only.
6. **One consistent read.**
   - A query pins the snapshot and the delta length when it starts.
   - A write becomes visible only after its durable commit (I2).
   - The knowledge routes answer 503 until the index is built after a start.
7. **Search** covers names and canonical identities, by token prefix.
   - It is authorized in batches.
   - Hidden hits are never counted.
   - There is no full-text search over policy text or literals in the first slice
     (ADR-0587 T7; AKE8).
8. **Audit and surfaces.**
   - Every query and search is audited by digest (ADR-0587 §6).
   - HTTP: `POST /api/v1/knowledge/query` and `GET /api/v1/knowledge/search`.
   - The same two operations are offered as MCP tools with the same JSON.
   - Queries run off the run loop and exist only when the knowledge engine is enabled.

### Consequences

- **Good.** Every first-slice question is answerable in microseconds at 1M nodes,
  including authorization. Measured p99 values range from 6.6 µs (U4) to 118 µs (U1)
  with the in-memory stand-in rule.
- **Good.** A large query degrades into a marked partial answer, not a refusal or an
  unbounded walk. The disclosure rules of ADR-0587 hold through placeholders, counts and
  the estimate alike.
- **Good.** A textual front-end can still compile into the same plan later.
- **Bad.** Answers to past-time questions mix asserted history with present structure.
  The marking has to make that visible, or the answer reads as history it is not.
- **Bad.** The estimate stays conservative. At tight budgets most of its refusals would
  have fitted, which is why it is demoted to a coarse ceiling.
- **Neutral.** The derived index grows by one attribute record per asserted edge, about
  3.4 MB at 1M nodes (computed).

### Confirmation

- The spike's test compares the batched walk with a naive walk that makes one decision
  per node.
- AKE10's implementation must carry the same test, plus tests for:
  - fail-closed authorization
  - the hidden start
  - the cap
  - the refusal
  - the pinned read
  - search visibility
- Recovery tests come with the index rebuild of ADR-0588.

## Pros and cons of the options

### Option 1 — a textual language from the start

- Good: familiar to people who know Cypher.
- Bad: none of U1–U6 needs one. It adds a parser and a second surface to estimate and
  authorize, and ADR-0420 leaves it open until a use case asks for it.

### Option 2 — the estimate as the only bound

- Good: no partial answers.
- Bad: measured on 64,000 walks, it never under-estimated but refused falsely in 87–90 %
  of its refusals at a 100-visit budget. Even a perfect estimate does not bound the work
  of a walk that has been admitted; only a cap does (ADR-0588).

### Option 3 — cap as guarantee, estimate as ceiling (chosen)

- Good: bounded work, informative partial answers, few refusals.
- Bad: callers have to handle `partial`.

## As built

**2026-12-09: the walk and the search (AKE10 PR 6).** Package `api/knowledge/query` builds decisions 1–4 and 7, and the digest of decision 8, over a pinned view of the index of ADR-0588. It imports `api/graphmodel`, `api/knowledge/index`, `api/knowledge/native` and `api/objectauth`, but not `api`, `engine` or `state`. Nothing in the server uses it yet: the routes and their audit lines are PR 8.
- **The query** is the JSON of [ake5-query.md](../architecture/knowledge-engine/ake5-query.md) §2.
  - Shape limits: 1–64 start ids, 1–8 steps, depth 1–16.
  - Edge and result kinds are checked against the catalogue. Directions are `out`, `in` and `both`.
  - `knownAt` is refused as reserved.
  - The bounds can only lower the installation's ceilings: a higher value is lowered to the ceiling, not refused. The defaults are a visit cap of 10,000 and a deadline of one second.
- **One batch per level.** Each level collects the edges the time and verification filters admit, then asks `objectauth.Check(See)` once for every node and **statement** among them that is not yet decided. An asserted edge is walked only when its statement is visible as well as its far end (ADR-0587 §3). Without an authorizer for `assertion`, which arrives with native-object visibility in PR 9, every asserted edge stops.
- **Stop-only placeholders.**
  - A placeholder names the visible node, the edge kind and the direction. It is one per such triple, however many hidden nodes stand behind it.
  - A test checks that adding hidden nodes leaves nodes, placeholders and visits unchanged. The estimate does change, because the statistics describe the whole estate, per kind (ADR-0587 T3).
- **Starts.** One unknown or hidden start makes the whole query "not found", decided in one batch before the walk.
- **What is counted.** `visits` counts only edges whose both ends and statement the caller may see, and the visit cap counts the same thing. A walk's work beyond visible edges, which is placeholders and hidden candidates, is bounded by the deadline. It is checked once per level, with an injected clock.
- **The estimate** is taken after the first level. It is that level's visible visits, plus the statistics' estimate of the rest from the visible frontier. That estimate is the sum of the mean degrees of the step's kinds in its directions, applied per level and never above the estate's size. Above ten times the cap the query is refused, unless the first level already hit the cap.
- **Time and verification.**
  - `validAt` filters asserted edges only.
  - With a `validAt` before now, nodes and edges of the other layers carry `current: true`.
  - `default` walks verified, unverified and disputed statements. `verifiedOnly` walks only verified ones. `includeRetired` adds rejected and superseded ones.
- **Search** prefix-matches name and identity tokens, or a canonical id when the query has a colon.
  - It decides candidates in batches of 64 until the limit, which defaults to 20 and is at most 100.
  - Hidden hits are neither returned nor counted.
- **Digests.** `Digest` hashes a canonical form of the query: start, edge and result kinds sorted and made distinct, times in UTC, and the deadline as Go formats it. `SearchDigest` does the same for a search.
- **Tests:**
  - every refusal of the plan
  - the cap, the deadline and the refusal
  - hidden starts, nodes and statements
  - fail-closed on every batch
  - the modes and `validAt`
  - a pinned read across a write and a verdict
  - search batching
  - digest stability
  - the property test *batched equals naive*: 60 random estates with delta writes and verdicts, 25 queries each, compared with a walk that decides one object at a time
  - 100 % statement coverage
- **First numbers (deep-estate benchmark).** These are p50 / p99 in µs. The estate:
  - call chains 8–12 deep
  - 20 policies governing 500 capabilities and processes each
  - the visit cap at 10,000
  - the stand-in authorizer of ADR-0071's shape, with the principal in 1 or 100 of 100 projects
  - an i7-13700H, one run of 2,000 queries per row

  | Shape | 10⁵, 1 project | 10⁵, 100 projects | 10⁶, 1 project | 10⁶, 100 projects | Visible visits at 10⁶, 100 projects |
  | --- | --- | --- | --- | --- | --- |
  | impact: worker ← uses ← calls×12 → realizes ← needs/governs | 23 / 146 | 330 / 1,272 | 21 / 65 | 333 / 995 | 316 |
  | chain: process → calls×12 → uses/realizes ← governs | 1 / 59 | 57 / 201 | 1 / 74 | 59 / 191 | 42 |
  | policy: governs (verified) ← realizes ← contains | 1,045 / 3,424 | 2,111 / 6,440 | 1,284 / 3,999 | 3,061 / 8,459 | 2,813 |
  | wide: governs ← realizes → uses → calls×2 | 1,408 / 4,334 | 7,689 / 17,710 | 1,721 / 4,273 | 9,365 / 21,544 | 8,435 |
  | refused after the first hop | 357 / 1,414 | 369 / 1,307 | 433 / 1,553 | 421 / 1,511 | — |

  - **The widest walk.** It reaches 8,435 visible visits with p99 21.5 ms at 10⁶ nodes. By extrapolation that is under AKE10 §6's gate of 50 ms for a walk capped at 10,000, because no shape of this estate is both above the cap and under the refusal. The refusal turns the wider shapes away after their first hop, in under 2 ms.
  - **Per visit,** the cost is about 1.1 µs, twice the spike's 0.5 µs. The owners' ids are materialised for the authorizer and the answer, and pins read the delta. With few visible projects, most of a walk's work is spent on hidden candidates, which `visits` does not count.
  - **Real adapters.** These numbers use the stand-in authorizer. PR 14 measures with the real adapters.
- **Not built then:** the routes, the audit lines and the reading of full records for returned statements (PR 8), and the authorizer for `assertion` (PR 9).

**2026-12-09: the default cap with the real adapters (AKE10 PR 14a, §6 measurement).**
- **The benchmark.** `BenchmarkKnowledgeDeepEstate` in `api/knowledgebench_internal_test.go`.
  - It uses the deep estate of the first numbers: the same seed and shapes, at 10⁵ and 10⁶ nodes, with 500 and 5,000 applications.
  - Its statements are in a real native store. Its applications are in the project store, with the walker a member of 1, 10 or 100 of them.
  - Every frontier is decided by `knowledgeAuthorizer`, with one authorizer per query as the routes build it.
  - The machine is an i7-13700H, idle, with 300 queries per row. Numbers are p50 / p99 in ms.
- **What the first measurement found.** The gate failed, and not because of the cap: a walk of about 40 visits took 250 ms at 10⁶ nodes.
  - Every frontier batch read the whole project store again, which is one file per application.
  - Every policy in a batch of its statements was looked up once per statement, each time scanning every statement about it.
  - Lowering the cap would have changed neither.
- **The fix.** It is recorded in ADR-0587's As built section.
  - An authorizer reads the applications once, for the request it serves.
  - A batch looks each object up once.

  | Shape | 10⁵, before | 10⁵, after | 10⁶, before | 10⁶, after | Visible visits at 10⁶, 100 projects |
  | --- | --- | --- | --- | --- | --- |
  | impact, 1 project | 1.7 / 28.7 | 1.7 / 4.8 | 18.6 / 200.6 | 18.2 / 48.3 | 0.2 |
  | impact, 100 projects | 24.3 / 38.4 | 2.9 / 7.8 | 19.1 / 294.3 | 18.0 / 44.4 | 5 |
  | chain, 1 project | 25.1 / 38.5 | 2.3 / 7.6 | 251.5 / 340.9 | 18.2 / 51.6 | 41 |
  | chain, 100 projects | 24.7 / 39.1 | 2.3 / 6.8 | 237.8 / 332.7 | 18.3 / 46.4 | 39 |
  | policy (verified), 1 project | 28.9 / 43.8 | 4.7 / 10.7 | 137.3 / 193.4 | 21.5 / 38.8 | 188 |
  | policy (verified), 100 projects | 30.0 / 43.7 | 4.9 / 11.6 | 142.7 / 190.9 | 21.5 / 45.9 | 241 |
  | wide, 1 project | 36.4 / 51.2 | 5.7 / 11.8 | 154.3 / 220.1 | 22.6 / 53.0 | 252 |
  | wide, 100 projects | 38.7 / 58.0 | 6.7 / 16.0 | 162.9 / 222.0 | 23.1 / 51.7 | 417 |

- **The gate.**
  - At 10⁵ nodes it is met with room to spare: every p99 is at most 16 ms.
  - At 10⁶ nodes it is at the edge: p99 is 38.5 to 54.4 ms, and five of the twelve rows are over 50 ms.
  - The floor there is the request's one read of the 5,000 application files, about 18 ms of every p50, not the walk.
  - The default cap of 10,000 stays, because lowering it does not touch that floor. No walk in this estate came near the cap with the real adapters.
- **What would close the gap at 10⁶ nodes** is a read of the applications that does not open every file per request: a projects index kept current with every write. That is a cache across requests, which §6's "nothing is cached" rules out today.

**2026-12-09: the projects index, deferred by the owner's decision.** It is not built now.
- **Why not now.**
  - The floor depends on the number of applications, not on the size of the graph. It is about 2 ms at 500 applications, and about 18 ms only at 5,000.
  - The gate is met at 10⁵ nodes, and only the p99 at 10⁶ nodes touches it.
  - A stale index would show a person what was revoked from them. That security risk outweighs the gain.
  - The cost is not the knowledge engine's alone: ten routes call `LoadAll` on the project store.
- **If it is built, then:**
  - **Where.** In the project store (`sidecar.Store`), for every route, not as a cache of the knowledge engine.
  - **How it stays current.** It is updated by every write of the store's own, checks cheaply for changes from outside (such as the directory's modification time), and is emptied by a restore.
  - **What it changes.** "Nothing is cached" then reads "nothing is cached past the visibility check".
  - **The decision.** It needs an ADR of its own, and tests of revocation over every write path.
- **When.** When a real installation passes about 1,000 applications, or with AKE3, when several nodes check visibility and how they read it has to be designed anyway.

## Links

- [ake5-query.md](../architecture/knowledge-engine/ake5-query.md), issue #1841, spike
  `spike/ake5` `db46b350d`
- [ADR-0420](0420-one-graph-model-several-projections.md),
  [ADR-0586](0586-knowledge-assertion-model.md),
  [ADR-0587](0587-knowledge-engine-security.md),
  [ADR-0588](0588-knowledge-store-formats.md)
