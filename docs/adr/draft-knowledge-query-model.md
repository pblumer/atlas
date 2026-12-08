# ADR-DRAFT: Knowledge query — a structured, capped walk authorized once per frontier

- **Status:** Accepted (2026-12-08, by the programme owner's merge of #1843)
- **Implementation:** Not started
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

## Links

- [ake5-query.md](../architecture/knowledge-engine/ake5-query.md), issue #1841, spike
  `spike/ake5` `db46b350d`
- [ADR-0420](0420-one-graph-model-several-projections.md),
  [ADR-0586](0586-knowledge-assertion-model.md),
  [ADR-0587](0587-knowledge-engine-security.md),
  [ADR-0588](0588-knowledge-store-formats.md)
