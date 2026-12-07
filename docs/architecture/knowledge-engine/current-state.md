# AKE0 — initial repository baseline

Revision: `41af0caed219eaa50f711f6397b4898da48b98d5` (main, 2026-12-07). This is an initial source/ADR inventory, not a completed audit or test run.

| Surface | Evidence | Finding / follow-up |
| --- | --- | --- |
| Runtime graph | [rungraph.go](../../../rungraph/rungraph.go), [ADR-0404](../../adr/0404-the-whole-graph-can-be-walked.md) | Implemented specialized CSR projection. Sorted uint64 keys, uint32 ordinals/offsets/targets, undirected adjacency, consistent snapshot, all-or-nothing build. Not a durable semantic store. Inspect remaining package and tests before claiming API, mmap or incremental update support. |
| Architecture | [Panorama](../../../api/panorama/mesh.go), ADR-0189/0211/0308 | Authored ArchiMate, derived mesh and bindings remain separately owned. Inventory visibility and drift contracts. |
| Information model | [objectgraph.go](../../../api/infomodel/objectgraph.go), ADR-0230 | Read-only per-instance derived objects; containment and business-key relationships, unresolved references, bounded depth/nodes. Not an estate-wide entity store. |
| Decision graph | [graph.go](../../../dmn/graph.go) | Existing DMN graph code; inspect tests and owner semantics. |
| BPMN | ADR-0004, ADR-0065 | Compiled immutable execution graph and causal lineage are separate from arbitrary semantic facts. |
| Capabilities | [CDA](../../planning/capability-driven-automation-program.md), ADR-0305/0308 | CDA4/5 own technical-to-business discovery outcomes; coordinate common model and avoid competing graph contracts. |
| Identity/policy | [IAE](../../planning/identity-aware-execution-program.md), ADR-0475 | Reuse principal/policy seams; do not presume universal enforcement. |
| Unified model | [ADR-0420](../../adr/0420-one-graph-model-several-projections.md) | Proposed/Not started; catalog of kinds, layers, identities, bounded server traversal, no new store for projections. Text query remains open. |
| Graph tiers | [ADR-0403](../../adr/0403-the-estate-graph-is-derived-from-the-log.md), ADR-0401/0402 | Structural graph, runtime weight, causal lineage, history have different cardinality/retention. Preserve rules; no native knowledge in workflow WAL. |
| Scale-out | [ADR-0175](../../adr/0175-replicated-partition-cells.md), [constraint](../scale-out-readiness.md) | Proposed/Not started; accepted single-writer/async boundaries still bind. |

## Remaining baseline work

Inspect all relevant package tests, actual ADR status/dependencies, WAL/Pebble snapshot and replay, routing, authorization, MCP, Worker Types, search, benchmarks and observability. Pin revision for each evidence item; distinguish landed, partial, proposed and absent. Record reproducible commands and results, not inferred support. No benchmark or runtime tests have been executed by this initial documentation change.
