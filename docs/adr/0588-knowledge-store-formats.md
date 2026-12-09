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

**Not built then:** the traversal index and its delta (PR 5), activation (PR 7), and erasure and retention (PR 13). The open question on persisting the snapshot is untouched.

**2026-12-09: the traversal index (AKE10 PR 5).** Package `api/knowledge/index` builds decision 3 and ADR-0589 §5–§7. It imports `api/graphmodel` and `api/knowledge/native`, but not `api`, `engine` or `state`, and nothing in the server uses it yet.
- **Sources.** A snapshot is built from the owners and the native store.
  - The owners enter through a small `Source` interface that enumerates nodes and edges. The resolvers in package `api` implement it next to `graphmodel.Resolver`, which has no enumeration.
  - The native store enters through `ScanAll`.
  - An owner's edge of an undeclared kind or a forbidden pair fails the build.
- **Statements the index cannot hold are counted, not fatal.** These are a statement whose predicate is no asserted edge kind (an extension's edge), one with an unparsable id, and one with a pair its predicate does not join. They appear in the statistics as `Skipped`. A literal is not an edge.
- **Nodes and edges.**
  - A node something names and no owner reported is `unresolved`. For an asserted kind it is `resolved`, because the native store holds it by being named.
  - A superseding statement also gets a `supersedes` edge between the two assertions.
  - Nodes are numbered in the order of their canonical ids. Edges are ordered by node, kind, target and statement, and exact duplicates are dropped, so two builds of one estate are equal.
- **Filter attributes** of an asserted edge: verification, valid interval, recorded time and superseded-at. An owner's edge carries none.
- **Delta.**
  - Native writes and verdicts are recorded after their durable commit, through `Assert` and `Verify`. They append to an append-only delta.
  - A pin captures the delta's slices and reads them without a lock. It takes the read lock only to find the newest element of a chain.
  - A rebuild notes the change log's length before it reads, and replays every later change onto the new snapshot. A replay of a change the snapshot already holds changes nothing.
  - One rebuild runs at a time. A failed rebuild leaves the old snapshot and its pins in place.
- **Statistics** per edge kind and direction: nodes, edges, mean and p99 degree, plus nodes per kind. They are never per node (ADR-0587 T3), and they describe the snapshot only.
- **Search.**
  - Postings hold lower-cased tokens of the owners' labels and of the identity parts. They are the only text in the index; no label is kept whole.
  - A prefix with a colon is matched exactly against the sorted canonical ids instead.
  - Nodes the delta added are found after the next rebuild.
- **Background rebuild.** `Run` rebuilds on request, after a debounce, and folds a burst of writes into one rebuild. Every native change requests one.
- **Tests:**
  - A property test over 40 seeds: an index fed through its delta equals one rebuilt from the same store.
  - A `-race` test runs pins, writes, verdicts and rebuilds together, and checks that no pinned view changes while it is read.
  - Coverage is 100% of statements.
- **Measured:** a build of 107k nodes, 350k owner edges and 50k statements takes about 0.45 s (i7-13700H). That is roughly three times the cost per node of AKE2's spike, which built over bare integers without ids, labels and postings. It is a background rebuild; PR 14 measures it end to end.

**Not built:** wiring the index to the store and the owners (PR 7), and the walk itself (PR 6).

**2026-12-09: activation (AKE10 PR 7).** Package `api/knowledge` holds the service: it opens the store and runs the index. `--knowledge` (`ATLAS_KNOWLEDGE`, `api.WithKnowledge`) turns it on.
- **Start-up.** `api.New` opens the store in `<data-dir>/knowledge/` once the options are applied, after the engine's recovery. A store that cannot be opened fails the start, and the error names the path. The first build starts once the run loop serves, on a goroutine of its own: the owners' resolver reads them in one loop turn per build. Until the first build succeeds, every path under `/api/v1/knowledge/` answers 503 `knowledge_index_building` with `Retry-After`, and a failed first build is logged and retried. After it, the paths answer 404 until their routes land.
- **Shutdown.** `Server.Close` closes the store after the run loop has stopped, which in `cmd/atlas` is after the HTTP server drained. A build waiting on the loop then gives up, because a read of the owners on a stopped loop is an error, and the store closes after the build has returned.
- **Backups.** The store is registered in the store inventory (ADR-0282) as an instance store carried by its own mechanism. A whole-instance snapshot (ADR-0109) takes a Pebble checkpoint of the running store and archives it under `knowledge/`. Walking the files of an open Pebble store is not safe, because a compaction can delete a file the walk has not reached yet. A restore moves the directory into place like any other. A store left by an earlier run with the engine on is closed, and is archived as it is, so turning the engine off does not drop its data from the backups. The portable design-time export does not carry it.
- **Disk.** The storage guard (ADR-0481) reads `knowledge/` beside `wal/` and `state/`, so a volume mounted for it is watched on its own.
- **Not done:** a persisted index snapshot. The open question above stands.

**2026-12-09: erasure (AKE10 PR 13), decision 2.**
- **Keys stay out of the store.** The store never holds a key. A personal-data value arrives already enciphered, with a digest keyed by the subject's key (`Assertion.PlainDigest` is what the writer keys). No record format, key family or WAL record changes.
- **Replay is unchanged.** Destroying the key in ADR-0314's vault erases the value in the journal, in checkpoints and in backups, and replay reads the same bytes as before.
- **Not built.** The optional delete range with a forced compaction is not built. It moves to PR 13b with retention (ADR-0587, As built of PR 13).

**2026-12-09: purging (AKE10 PR 13b), decision 2.**
- **Tombstones instead of removed records.** Records are rewritten in place, as a verification already rewrites them. An empty object marks a tombstone, which no write can produce, so the record format is unchanged.
- **Purge.** `Store.Purge(ids)` rewrites the records through the single writer and deletes their object-index keys. The batch interface gained `Delete` for that.
- **Compaction.** `Purge` then runs `Compact` over the record family (`a`) and the object family (`o`). The removed bytes leave the SSTables, not only the view. That is the forced compaction this decision names, applied to the purged families.
- **Keys left alone.** The subject, valid-time, supersession, idempotency, source-item and verification families keep their keys, so nothing that points at a purged statement dangles.
- **Retirement time.** `Store.RetiredAt` says when a statement retired: its successor's recording time, or the rejection's.

**2026-12-09: the measurements of AKE10 §6 (PR 14).**
- **Index rebuild at start.** `index.BenchmarkBuild` builds from owners held in memory and a statement scan, on an i7-13700H.
  - 10⁵ processes with 50,000 statements: 0.45 s.
  - 10⁶ processes (about 1.08 million nodes and 3.5 million edges) with 500,000 statements: 6.7 s and 4.7 GB allocated.
  - The spike's 1.3 s was for a smaller graph, with fewer edges and statements. A real start adds the owners' own reads.
  - This is the number the open question waited for. At 10⁶ nodes, start-up takes seconds, not minutes, and the routes answer 503 until then. Persisting the snapshot is still not needed for the slice. The question stays open for AKE3's partitioning.
- **Group commit throughput.** `native.BenchmarkGroupCommit`: a real Pebble store with `Sync`, on NVMe under btrfs.

  | Concurrent writers | Writes per second |
  | --- | --- |
  | 1 | 280 |
  | 8 | 1,049 |
  | 64 | 7,188 |

  - On tmpfs, where an fsync costs nothing, the same benchmark reaches 52,840 to 83,062 writes per second, like the spike's 56k.
  - The commit is bound by fsync, and the group commit spreads one fsync over the writers waiting. There is no gate in the slice.

## Links

- Implements the storage half of [ADR-0584](0584-knowledge-engine-boundaries.md) and of the
  [ADR-0403](0403-the-estate-graph-is-derived-from-the-log.md) amendment.
- Stores what [ADR-0586](0586-knowledge-assertion-model.md) defines.
- Erasure: [ADR-0314](0314-portal-personal-data.md). No new dependency:
  [ADR-0010](0010-go-and-no-cgo.md), [ADR-0011](0011-single-binary-distribution-and-web-ui.md).
  It does not reuse [ADR-0404](0404-the-whole-graph-can-be-walked.md)'s absent pieces (baseline F8).
- Programme AKE, slice AKE2, issue #1832;
  [measurements](../architecture/knowledge-engine/ake2-storage.md).
