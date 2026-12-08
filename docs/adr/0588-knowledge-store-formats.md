# ADR-0588: Knowledge-engine storage — Pebble for native assertions, a CSR snapshot for the traversal index

- **Status:** Accepted (2026-12-08, by the programme owner's merge of #1836)
- **Implementation:** Partial
- **Date:** 2026-12-08
- **Deciders:** Atlas maintainers (programme owner: pblumer)
- **Open question:** whether the traversal index should persist its CSR snapshot to shorten
  start-up on large estates (1.3 s rebuild at 1M nodes measured), or always rebuild. The answer
  depends on real estate sizes and on how AKE3 partitions the index; neither is known yet.
- **Question checked:** 2026-12

## Context and problem statement

[ADR-0584](0584-knowledge-engine-boundaries.md) and the amendment of
[ADR-0403](0403-the-estate-graph-is-derived-from-the-log.md) allow the knowledge engine
exactly two stores:
- a **native-assertion store** with its own journal, never the engine WAL
- a **derived traversal index** that is disposable and filters visibility on read

[ADR-0586](0586-knowledge-assertion-model.md) fixes what an assertion is:
- canonical identity
- subject, predicate and object
- bitemporal validity, with corrections as supersession
- provenance and verification

None of these records says how the two stores are built. AKE2 measured the candidates on the
standalone single-node path:
[ake2-storage.md](../architecture/knowledge-engine/ake2-storage.md), spike `spike/ake2`
`017e50ada`.

## Decision drivers

- **Durable before visible (I2), and no change to the engine's WAL or `applyToState`.**
- **Bounded recovery time and memory**, whatever the history length.
- **No new dependency** (ADR-0010/0011).
- **Erasure (ADR-0314)** must reach the journal, backups and indexes.
- **Walks fast enough for authorized, bounded traversal** (AKE5) at 10⁵–10⁶ nodes.
- **A partition seam for AKE3**, named now and built later.

## Considered options

For the native store:
1. **Pebble**, as a separate instance with its own WAL, holding records and secondary indexes
   as key families.
2. **An append-only segment journal**, with every index in memory and rebuilt on open.

For the traversal index:
3. **No index:** resolve from the owners per query (AKE1S).
4. **A mutable adjacency list.**
5. **A CSR/CSC snapshot plus a mutable delta.**

## Decision outcome

Chosen: **option 1 for the native store and option 5 for the traversal index.**

1. **The native-assertion store is a dedicated Pebble instance** in its own directory. Its WAL
   is the store's journal; it shares nothing with the engine's WAL, state store or
   `applyToState`.
   - **Key families.** Each record lives under its id. The secondary indexes are:
     - subject → id
     - predicate + object → id
     - subject + predicate → valid interval
     - superseded → successor
   - **Writes** go through one group-commit writer that commits with `Sync`. Readers see a write
     only after it is durable.
   - **Measured** at 1M assertions:
     - reopen in 34–55 ms
     - 56k assertions/s, fsync-bound in both layouts
     - as-of p99 132–147 µs
     - memory bounded by the block cache
   - **Why not the segment.** It reads faster but needed 1.75 s and about 455 MB to recover at
     1M, growing linearly, and it would need a compaction of its own.
2. **Erasure.** Per-subject keys live in ADR-0314's key store, never in the assertion journal.
   Destroying a key erases a subject's enciphered statements, including in backups. When the
   records must also go, a delete range plus a forced compaction of that range follows.
3. **The traversal index is a CSR/CSC snapshot with degree statistics,** plus a small adjacency
   delta.
   - **Rebuild.** The snapshot is built from the owners and the native store at start-up or on
     activation. Changes go into the delta, and a background rebuild swaps in a new snapshot.
   - **Measured** at 1M nodes:
     - rebuild in 1.3 s
     - 38 MB, against 146 MB for adjacency
     - a depth-4 walk p99 of about 20 µs, against 2.8 s per query without an index
   - **One code path for every size.** Below about 10⁴ nodes a build costs under 10 ms.
   - **Visibility** is filtered per node on read and never baked in. The index is never a source
     of truth.
4. **Estimation and budget (input to AKE5).**
   - The average-degree estimate costs O(steps), but it under-estimates 20–50 % of depth-2
     queries, so it is not a bound.
   - The start-aware estimate (exact first hop, then statistics) under-estimates at most 0.5 %.
   - Refusal uses the start-aware estimate. The guarantee is a hard visit cap during the walk,
     with the result marked truncated.
5. **The partition seam (AKE3) is named, not built.**
   - **Native store.** The partition key is the subject's canonical identity, and every key family
     but predicate + object starts with it.
   - **Index.** There is one CSR segment per partition. A cross-partition edge is a ghost entry
     resolved by the owning partition.

### Consequences

- **Positive:** recovery and memory stay bounded, and nothing is added to the engine's write
  path. Pebble is already operated, tuned and backed up by Atlas.
- **Positive:** microsecond walks make "authorize every step" affordable. The cost then lies in
  the authorization decision (AKE6), not in storage.
- **Negative:** a second Pebble instance needs its own directory, backup inclusion, metrics and
  disk budget (about 144 MB per million assertions as measured).
- **Negative:** rebuilding the index costs start-up time on large estates (the open question).
- **Negative:** reads from Pebble are 30–100× slower than the in-memory alternative; this was
  accepted for bounded memory.
- **Follow-ups:**
  - group commit and a crash (kill -9) test before production
  - Pebble tuning
  - measurements on a real estate with deep call chains
  - the visibility callback's real cost (AKE6)

## Pros and cons of the options

### Option 1 — Pebble (chosen for the store)
- Good: recovery independent of history, bounded memory, an existing dependency, range deletes.
- Bad: its reads are slower than in-memory ones, and it is a second instance to operate.

### Option 2 — append-only segment
- Good: the fastest reads, and the simplest format.
- Bad: recovery time and memory grow linearly. It needs its own compaction for retention and
  erasure.

### Option 3 — no index
- Good: nothing to keep fresh.
- Bad: resolution on every query costs 164 ms at 100k nodes and 2.8 s at 1M.

### Option 4 — mutable adjacency
- Good: incremental updates.
- Bad: 3.8× the memory of CSR and slower to build, with no faster walks.

### Option 5 — CSR snapshot plus delta (chosen for the index)
- Good: the smallest, fastest index; a rebuild is cheap.
- Bad: two structures (snapshot and delta) and a swap protocol.

## As built

**2026-12-08: the native-assertion store (AKE10 PR 3).** Package `api/knowledge/native` builds decision 1 on a dedicated Pebble instance in a directory of its own. It imports `api/graphmodel`, but not `api`, `engine` or `state`, and nothing in the server uses it yet.
- **Key families.** The primary record (`a`) and the secondary families:
  - subject (`s`)
  - predicate + object (`o`)
  - valid interval (`v`)
  - successor (`x`)
  - verification history (`r`)
  - idempotency and job keys (`k`)
  - source items (`i`)
  - metadata (`m`)

  Every scan family except `o` leads with the subject or the assertion id, which keeps the partition seam of §5.
- **Canonical ids.** The subject, an object that names a node, and a container must be canonical `kind:identity` ids, spelled exactly as `graphmodel` formats them. The subject is the partition key, so the store refuses any other spelling.
- **Group commit.** One writer goroutine coalesces concurrent assertion and verification writes into one batch, committed with `pebble.Sync`. Readers see only durable writes. If a request fails after it has staged part of itself into the shared batch, the whole group fails and nothing of it is written.
- **The store sets the recorded time, never the caller.** It is monotonic across restarts. Assertion and verification ids are minted UUIDv7.
- **Supersession** marks the old statement `superseded` and records its successor. A superseded statement takes no further verdict.
- **Idempotency** by `(source, item, digest)` and by `IdempotencyKey`. A verification is idempotent by its `JobKey`.
- **Reads:** by id, by subject, by predicate + object, as of a valid time (`[from, to)`), the supersession chain, and the verification history.
- **Recovery test.** A subprocess is killed at random points during group commit, and the reopened store must hold every acknowledged write with consistent secondary families. It runs on Linux and Windows. Coverage is 100% of statements, with Pebble behind a narrow interface so every error path has a test double.

**Not built:** the traversal index and its delta (PR 5), activation (PR 7), and erasure and retention (PR 13). The open question on persisting the snapshot is untouched.

## Links

- Implements the storage half of [ADR-0584](0584-knowledge-engine-boundaries.md) and of the
  [ADR-0403](0403-the-estate-graph-is-derived-from-the-log.md) amendment.
- Stores what [ADR-0586](0586-knowledge-assertion-model.md) defines.
- Erasure: [ADR-0314](0314-portal-personal-data.md). No new dependency:
  [ADR-0010](0010-go-and-no-cgo.md), [ADR-0011](0011-single-binary-distribution-and-web-ui.md).
  It does not reuse [ADR-0404](0404-the-whole-graph-can-be-walked.md)'s absent pieces (baseline F8).
- Programme AKE, slice AKE2, issue #1832;
  [measurements](../architecture/knowledge-engine/ake2-storage.md).
