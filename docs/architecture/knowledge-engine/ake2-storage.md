# AKE2 — storage measurements

Programme [AKE](../../planning/knowledge-engine-program.md), slice AKE2, issue [#1832](https://github.com/pblumer/atlas/issues/1832).

[ADR-0584](../../adr/0584-knowledge-engine-boundaries.md) and the amendment of [ADR-0403](../../adr/0403-the-estate-graph-is-derived-from-the-log.md) allow two things to be stored. This document measures how each is built on the **standalone single-node** path:

1. the **native-assertion store**, which keeps its own journal and never touches the engine WAL
2. the **derived traversal index**, which is disposable and filters visibility on read

The decisions are accepted in [ADR-draft-knowledge-store-formats](../../adr/draft-knowledge-store-formats.md).

## Setup and reproduction

The spike code is on branch `spike/ake2`, commit `017e50ada`. It is not for merge (AGENTS.md spike exception).
- `internal/ake2/store` holds the two store layouts. Its test checks that both give the same answers and that a torn tail is dropped on replay.
- `internal/ake2/index` holds the two index layouts. Its test checks them against the AKE1S walk.
- `internal/ake2/fed` is a copy of the AKE1S resolution and walk; it is the no-index baseline.

```sh
git switch spike/ake2
go test ./internal/ake2/...
go run ./internal/ake2/cmd/ake2 -what index -sizes 1000,10000,100000,1000000
go run ./internal/ake2/cmd/ake2 -what store -sizes 1000,10000,100000,1000000 -dir <dir on a real disk>
```

**Environment:**
- Intel Core i7-13700H (20 threads), 62 GB RAM
- Crucial P3 Plus NVMe under btrfs
- go1.27.4-X:nodwarf5 linux/amd64
- `CGO_ENABLED=1`. Atlas itself builds without cgo (ADR-0010), so the 1M store run was repeated with `CGO_ENABLED=0`. It matched within noise (Pebble: 56k/s, reopen 55 ms, as-of p99 147 µs, heap after reopen 4.9 MB), with Pebble's cache in the Go heap.
- seed 42 throughout

**Workloads:**
- **Index.** Estates come from the AKE1S generator (5 % of processes restricted).
- **Store.** One assertion per estate node:
  - subjects drawn from half as many nodes as there are assertions
  - eight predicates, 30 % literal objects, 30 % bounded valid time
  - 15 % of writes supersede an earlier live statement on the same subject and predicate

**Caveats:**
- **tmpfs.** A first store run on tmpfs measured no fsync cost at all, so the store numbers below come from the NVMe run. Use a real disk to reproduce them.
- **fsync times depend on the filesystem.** About 3.5 ms is btrfs's cost; ext4 or XFS would be lower.

## Q1 — the native-assertion store

**Layouts compared:**
- **Pebble.** Its own instance, so its WAL is the store's journal. Records and every secondary index are keys:
  - subject → id
  - predicate+object → id
  - subject+predicate → valid interval
  - superseded id → successor

  Pebble is already a dependency, so nothing new is added (ADR-0010/0011).
- **Segment.** An append-only file of CRC-framed records. Every index is kept in memory (with interned strings) and rebuilt by replaying the file on open.

**Writes and recovery:**

| Assertions | Layout | Durable append, batch 1 p50 / p99 | Bulk, batch 256 | Disk | Reopen (recovery) | Memory after reopen (heap) |
| --- | --- | --- | --- | --- | --- | --- |
| 10k | Pebble | 3.5 / 4.7 ms | 51k/s | 2.4 MB | 40 ms | 0.3 MB (+ block cache) |
| 10k | segment | 3.4 / 4.7 ms | 57k/s | 1.1 MB | 21 ms | 4.9 MB |
| 100k | Pebble | 3.5 / 4.8 ms | 58k/s | 21.6 MB | 55 ms | 0.3 MB (+ block cache) |
| 100k | segment | 3.4 / 4.6 ms | 57k/s | 10.8 MB | 164 ms | 47.8 MB |
| 1M | Pebble | 3.6 / 5.1 ms | 56k/s | 143.8 MB | 34 ms | 0.5 MB (+ block cache) |
| 1M | segment | 3.4 / 4.7 ms | 55k/s | 109.5 MB | 1.75 s | 455 MB |

**Reads** (2,000 random each, warm; p50 / p99):

| Assertions | Layout | Get | By subject | By predicate+object | As of (valid time) | Supersession chain (mean length 2.2) |
| --- | --- | --- | --- | --- | --- | --- |
| 100k | Pebble | 7 / 26 µs | 6 / 28 µs | 5 / 23 µs | 14 / 58 µs | 16 / 56 µs |
| 100k | segment | 0.3 / 0.6 µs | 0.5 / 1.9 µs | 0.2 / 0.8 µs | 0.4 / 1.2 µs | 0.5 / 2.8 µs |
| 1M | Pebble | 13 / 40 µs | 21 / 69 µs | 19 / 66 µs | 34 / 132 µs | 28 / 95 µs |
| 1M | segment | 0.3 / 1 µs | 0.6 / 1.8 µs | 0.2 / 1.3 µs | 0.5 / 4.2 µs | 0.7 / 4.6 µs |

Findings:

- **S1. Writes are fsync-bound.** Both layouts do about 3.5 ms per durable commit and 55–58k assertions/s with 256-statement batches. Throughput comes from **group commit** (batching concurrent writers into one fsync), not from the layout. Durable-before-visible (I2) holds in both, since indexes are updated after the sync.
- **S2. Recovery and memory decide.**
  - The segment rebuilds every index on open: 1.75 s and about 455 MB of heap at 1M assertions, growing linearly at roughly 470 bytes per assertion.
  - Pebble reopens in 34–55 ms whatever the size, and its memory is bounded by the block cache.
- **S3. Pebble reads are fast enough.** They are 30–100× slower than the in-memory segment, but well inside a traversal budget: the as-of p99 is 132 µs at 1M. A query touches assertions only at the frontier the index has already found.
- **S4. Erasure (ADR-0314)** works the same way for both layouts:
  - The per-subject key must live **outside** the assertion journal (in ADR-0314's key store), because neither an append-only segment nor Pebble's WAL and SSTables erase bytes in place.
  - Pebble can also remove a subject's records (delete range plus a forced compaction of that range). A segment needs a compaction pass of its own.
  - **Backups** are covered by key destruction alone.

## Q2 — the derived traversal index

**Layouts compared,** both over the same resolved graph:
- a mutable **adjacency** list, which supports incremental `AddEdge`
- immutable **CSR/CSC** arrays: offsets plus flat neighbour and kind arrays in each direction, rebuilt rather than updated
- **no index**, the AKE1S baseline: resolve per query, then a map-based walk

The read-time visibility filter is a per-node callback in every layout.

**Build and memory:**

| Nodes (edges) | Resolve, which is the per-query cost without an index | Adjacency build / heap | CSR build / heap |
| --- | --- | --- | --- |
| 1k (2.8k) | 2 ms | 2 ms / 0.1 MB | 2 ms / <0.1 MB |
| 10k (28k) | 23 ms | 15 ms / 1.5 MB | 8 ms / 0.4 MB |
| 100k (279k) | 164 ms | 106 ms / 14.6 MB | 90 ms / 3.9 MB |
| 1M (2.8M) | 2.84 s | 1.78 s / 146 MB | 1.33 s / 38 MB |

**Walk latency, p50 / p99.** Each row is 2,000 random starts per query; the federated column used 100 starts at 100k and above.

| Nodes | Query, depth | Mean visits | Adjacency | CSR | Federated walk (AKE1S, incl. its O(E) estimate) |
| --- | --- | --- | --- | --- | --- |
| 100k | impact, 4 | 32 | 1.9 / 17 µs | 1.1 / 13 µs | 11 / 20 ms |
| 100k | upstream, 4 | 12 | 0.6 / 5.9 µs | 0.3 / 3.9 µs | 7.2 / 15 ms |
| 1M | impact, 2 | 28 | 1.8 / 14 µs | 1.4 / 11 µs | 126 / 171 ms |
| 1M | impact, 4 | 35 | 2.7 / 20 µs | 2.5 / 19 µs | 147 / 409 ms |
| 1M | upstream, 4 | 12 | 1.0 / 7.7 µs | 0.8 / 5.2 µs | 165 / 364 ms |

The query shapes:
- **impact:** worker ← uses, then ← calls for (depth − 2) steps, then → realizes
- **upstream:** every edge kind, inbound, from a capability

Full tables for every size and depth come from the command above.

**Estimation.** These are the degree statistics built with the index. Every estimate takes O(steps) at 40–110 ns, with no graph access. Ratios are estimate ÷ actual visits.

| Nodes | Query, depth | Average-degree estimate: median, p90 | Under-estimates | Start-aware estimate: median, p90 | Under-estimates |
| --- | --- | --- | --- | --- | --- |
| 1M | impact, 2 | 2.1, 21.5 | 21.8 % | 1.4, 2.0 | 0.4 % |
| 1M | impact, 4 | 6.9, 76 | 1.6 % | 4.3, 8.0 | 0 % |
| 1M | upstream, 2 | 1.0, 1.3 | 49.4 % | 1.9, 2.2 | 0.4 % |
| 1M | upstream, 4 | 6.5, 8.7 | 0.8 % | 12.7, 14.5 | 0 % |

Findings:

- **X1. An index is needed above about 10⁴ nodes,** which confirms ADR-0584. Without one, every query pays resolution: 164 ms at 100k and 2.8 s at 1M. With either index a depth-4 walk takes microseconds at 1M.
- **X2. CSR beats adjacency.** It uses 3.8× less memory (38 vs 146 MB at 1M), builds 25 % faster, and walks as fast or faster. A rebuild takes about 1.3 s at 1M and 90 ms at 100k, cheap enough to rebuild in the background and swap.
- **X3. The average-degree estimate is not a bound.** AKE1S's method moved from O(E) per query to O(steps) here (AKE1S F5 fixed on cost). It still **under-estimates 20–50 % of depth-2 queries**, because hubs (popular workers) sit far above the mean. Capping reach by the number of distinct reachable nodes changed nothing measurable.
- **X4. A start-aware estimate is close to a bound.** It walks the first hop exactly and estimates the rest from the statistics. It under-estimates in at most 0.5 % of queries and over-estimates by a median of 1.4–13×. Even so, only a **hard visit cap during the walk** guarantees the budget; the estimate decides refusal up front. Both are AKE5's to adopt.

## Recommendation

1. **Native-assertion store: Pebble**, as a **separate instance** in its own directory.
   - **Journal.** Its WAL is the store's journal (ADR-0403 amendment); it never shares the engine's WAL or `applyToState`.
   - **Keys.** Records and secondary indexes use the key families above.
   - **Writes.** Commit with `Sync` through a group-commit writer, and update readers only after the sync.
   - **Erasure.** Per-subject keys live in ADR-0314's key store. Erasure is key destruction, plus a delete range and compaction where the subject's records must also go.
   - **Why not the segment.** It reads faster, but its recovery time and memory grow linearly with history, and it needs its own compaction for retention and erasure.
2. **Derived traversal index: CSR snapshot plus a small mutable delta.**
   - **Building.** The index is built from the owners and the native store at start-up (or on activation). Changes accumulate in an adjacency delta that the walk consults, and a background rebuild swaps in a new CSR.
   - **Size threshold.** Use one code path for every estate size: below about 10⁴ nodes the build costs under 10 ms, so a "no index" branch buys nothing.
   - **Statistics.** Degree statistics per edge kind and direction are kept with every snapshot.
   - **Visibility** is filtered per node on read and never baked into the index.
   - **Durability.** The index is never persisted as a source of truth. Persisting a snapshot to shorten start-up is an optimisation for later, not part of the format.
3. **For AKE5:**
   - Use the start-aware estimate for refusal and a hard visit cap for the guarantee.
   - Return a truncated result rather than a silent partial one.

## The partition seam (named for AKE3, not built)

- **Native store.** The partition key is the subject's canonical `kind:identity` (ADR-0586 §1). Every key family except predicate+object starts with the subject, so assertions about one subject stay together. The predicate+object family becomes a scatter-gather across partitions. Assertion ids are UUIDv7, so they need no global sequence.
- **Index.** There is one CSR segment per partition, with ordinals local to the segment. A cross-partition edge points to a ghost entry `(partition, canonical id)`, which the walk resolves by asking the owning partition.

## Residuals

- **Shallow synthetic estate.** Mean visits are 10–35. The p99 column carries the hub cases, but a real estate with deep `calls` chains may differ. The AKE1S local example is too small to test this.
- **Group commit** was not built; the bulk column batches in the caller. Concurrent readers during writes, and a kill -9 crash test of Pebble, were not measured; the segment's torn-tail handling is unit-tested only.
- **The resolved graph's own heap** could not be isolated reliably here, because it shares strings with its sources. AKE1S F4 has the allocation figure (177 MB at 100k).
- **The cost of the visibility callback** with a real authorization decision belongs to AKE6 (#1833). Here it is a field read.
- **Pebble used default options** with a 64 MB block cache. Tuning is not done.
