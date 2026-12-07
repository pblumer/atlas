# atlas Knowledge Engine: delivery programme

**Programme:** AKE. **Baseline:** 2026-12-07, main `41af0caed219eaa50f711f6397b4898da48b98d5`.
**Owner:** unassigned pending explicit human acceptance. **Status authority:** [manifest](../programs/ake/program.json). Follow the [Programme Delivery Protocol](../development/program-delivery.md). Issue [#1815](https://github.com/pblumer/atlas/issues/1815).

## Outcome and boundaries

Enable people, applications and AI agents to discover and maintain authorized semantic knowledge, resolve capabilities, request deterministic DMN decisions and initiate governed BPMN workflows. Knowledge is a proposed product-level pillar, not a replacement for the three existing internal engine pillars in the architecture reference.

A target demonstration: import a policy and its provenance, associate it with a business capability and a deployed process, traverse dependencies across partitions, propose a correction as unverified, approve it through an authorized human workflow, and observe the resulting fact. Negative cases: forbidden edge or property, conflicting claims, stale external source, duplicate ingestion, failed partition, revoked permission, rejected AI proposal and crash/replay. No production code is authorized by this charter.

Non-goals: rebuild BPMN/DMN, replace Panorama or rungraph, duplicate CDA/IAE authority, require an external graph database, introduce an autonomous execution bypass, or claim full standards conformance. AgentOS is inspiration only; no dependency on its inaccessible core.

## Architecture contract

Read the [initial baseline](../architecture/knowledge-engine/current-state.md), [concept](../architecture/knowledge-engine/README.md), [storage research plan](../architecture/knowledge-engine/storage-research.md) and [proposed boundary ADR](../adr/draft-knowledge-engine-boundaries.md). Preserve I1–I6, pure Go/no mandatory CGO, standalone single-binary operation and optional activation. Every service has an explicit scale-out seam, independent budgets and a state owner. ADR-0175 is Proposed/Not started, not a shipped consensus substrate. All new decisions are Proposed until accepted.

## Delivery gates

The manifest is the operational status authority. The following describes acceptance, not completion. AKE0 is active for documentation only; no parallel delivery until the human owner accepts accountability. Default WIP limit two. AKE2/AKE3 require joint design review; no storage commitment before evidence. Security requirements apply from day one.

### AKE0 — Discovery and architecture baseline

Dependencies: none. Inventory code, tests, ADR statuses and ownership; owner accepts evidence and unresolved questions before further slices.

### AKE1 — Vision and logical architecture

Dependencies: AKE0. Review scope, user outcomes, source-of-truth boundaries and initial logical model.

### AKE2 — Physical Graph Storage Engine

Dependencies: AKE1. Compare mutable adjacency, CSR/CSC segments and alternatives with reproducible experiments; approve format only after measurements.

### AKE3 — Distributed architecture

Dependencies: AKE1, AKE2. Approve partition ownership, routing, edge consistency, replication and recovery; revisit storage assumptions jointly with AKE2.

### AKE4 — Ontology and semantic model

Dependencies: AKE1. Approve identity, typed assertions, ontology versions, temporal semantics and provenance; assess RDF/OWL/SHACL compatibility.

### AKE5 — Graph Query Engine

Dependencies: AKE2, AKE3, AKE4. Approve bounded structured query model, distributed traversal and search; decide textual language only with use cases.

### AKE6 — Security and governance

Dependencies: AKE1, AKE3, AKE4. Approve threat model, authorization during traversal, tenant isolation, retention and agent trust; security is a cross-cutting requirement from AKE0.

### AKE7 — atlas integration

Dependencies: AKE5, AKE6. Reconcile Panorama, run graph, BPMN, DMN, CDA and IAE boundaries; demonstrate read-only compatible projections.

### AKE8 — AI agents and knowledge sources

Dependencies: AKE6, AKE7. Design authorized MCP, ingestion, source freshness, human verification and governed process invocation.

### AKE9 — Enterprise validation

Dependencies: AKE7, AKE8. Define and review scale, recovery, failure, security and end-to-end acceptance evidence; no unmeasured claims.

### AKE10 — Implementation roadmap

Dependencies: AKE9. Owner approves dependency-ordered vertical delivery slices and implementation prompts; no automatic production authorization.

## Decision backlog

Prepare separate draft ADRs, using merge-time numbering, for scope/ownership; graph identity and projections; binary storage and mutation durability; partitioning and edge consistency; logical assertions and ontology; temporal/provenance semantics; query model; authorization; integration and ingestion; agent governance; benchmarks. AKE0 proposes the boundary record only; later records must cite measured evidence and alternatives, not pre-decide the answer. Existing ADRs remain in force.

## Review and handoff

Review current main and related programmes before each slice. AKE0 acceptance requires a complete baseline (including deeper code/test and ADR review), reviewed scope, named owner, registered dependencies, risk/decision backlog, and validated index. AKE10 must establish vertical implementation slices with recovery/security tests and explicit owner approval. No slice is complete solely because a PR merges. Report exact checks, unresolved findings and next action in the linked issue/PR. No production implementation until the relevant architecture decisions and delivery gate are accepted.
