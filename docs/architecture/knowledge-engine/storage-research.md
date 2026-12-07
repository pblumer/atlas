# Physical graph storage — research brief (AKE2, proposed)

The current rungraph CSR is read-optimized and specialized. A general directed typed graph with ongoing writes needs different semantics. Compare these candidates with identical workloads:

- Indexed relational adjacency (SQLite baseline).
- Pure Go embedded KV/LSM adjacency with forward/reverse keys (Pebble candidate).
- Immutable CSR/CSC plus mutable adjacency deltas and tombstones.
- Native segmented adjacency, columnar properties and compressed identifiers.
- External property graph and RDF stores as reference baselines (Neo4j, JanusGraph, NebulaGraph, RDF triple/quad stores); optional Arrow/Parquet for analytical properties. Verify licenses and current technical documentation before selection.

Candidate hybrid: partition-owned durable event log -> deterministic fold into mutable deltas -> asynchronous immutable segments with dictionaries, forward/reverse adjacency, properties and temporal indexes. Atomic versioned manifest publication, checksums, pinned readers and crash-safe reclamation; recovery must tolerate interrupted compaction. This is a hypothesis, not a selected format. Compare against simpler LSM-only design.

## Workloads and sizing

| Nodes | Edges (directed) |
| ---: | ---: |
| 10,000 | 100,000 |
| 1,000,000 | 10,000,000 |
| 10,000,000 | 100,000,000 |
| 100,000,000 | 1,000,000,000 |
| 1,000,000,000 | 10,000,000,000 |

Multi-billion nodes/tens of billions of edges are stretch targets, not results. For two directed adjacency indexes with 32-bit local targets, 64-bit offsets and 64-bit local identity mapping, a rough topology floor is 8E + 16(N+1) + 8N bytes before edge IDs, remote references, properties, temporal/provenance/security data, replicas or build buffers. Partition or widen offsets; 32-bit counters cannot represent arbitrary billion-edge adjacency arrays.

Benchmark fixed seeded sparse, power-law, clustered, cyclic, long-chain, high-degree and cross-partition graphs; report hardware, Go/compiler version, dataset digest, distribution, cold/warm runs, read/write mix, p50/p95/p99 latency, throughput, RAM, disk, amplification, recovery time and compaction cost. Test mutations during traversal, tombstone propagation, interrupted compaction, stale replicas, denied paths and hot partitions. Quantify standalone vs distributed overhead and concurrent BPMN latency impact. Establish budgets based on measured evidence; publish scripts and raw results. No benchmarks have been run here.
