# atlas Knowledge Engine: delivery programme

**Programme:** AKE. **Baseline:** 2026-12-07, main `41af0caed219eaa50f711f6397b4898da48b98d5`.
**Owner:** pblumer (accepted 2026-12-07). **Status authority:** [manifest](../programs/ake/program.json). Follow the [Programme Delivery Protocol](../development/program-delivery.md). Issue [#1815](https://github.com/pblumer/atlas/issues/1815).

## Outcome and boundaries

Enable people, applications and AI agents to discover and maintain authorized semantic knowledge, resolve capabilities, request deterministic DMN decisions and initiate governed BPMN workflows. Knowledge is a proposed product-level pillar, not a replacement for the three existing internal engine pillars in the architecture reference.

A target demonstration: import a policy and its provenance, associate it with a business capability and a deployed process, traverse dependencies across partitions, propose a correction as unverified, approve it through an authorized human workflow, and observe the resulting fact. Negative cases: forbidden edge or property, conflicting claims, stale external source, duplicate ingestion, failed partition, revoked permission, rejected AI proposal and crash/replay. No production code is authorized until the owner approves AKE10's first vertical slice. Research code (spikes, benchmarks) is allowed outside the shipped binary and never wired into the server.

Non-goals: rebuild BPMN/DMN, replace Panorama or rungraph, duplicate CDA/IAE authority, require an external graph database, introduce an autonomous execution bypass, or claim full standards conformance. AgentOS is inspiration only; no dependency on its inaccessible core.

## Architecture contract

Read the [initial baseline](../architecture/knowledge-engine/current-state.md), [concept](../architecture/knowledge-engine/README.md), [storage research plan](../architecture/knowledge-engine/storage-research.md) and [proposed boundary ADR](../adr/draft-knowledge-engine-boundaries.md). Preserve I1–I6, pure Go/no mandatory CGO, standalone single-binary operation and optional activation. Every service has an explicit scale-out seam, independent budgets and a state owner. ADR-0175 is Proposed/Not started, not a shipped consensus substrate. All new decisions are Proposed until accepted.

## Delivery gates

The manifest is the operational status authority. The following describes acceptance, not completion. Default WIP limit two. Security requirements apply from day one.

**Streamlined order (2026-12-07).** The charter originally ran eleven gates strictly in sequence and allowed code only after enterprise validation. For a programme with one maintainer that defers all executable evidence by months. The order is now:

1. AKE0 baseline.
2. One joint design review of AKE1 and AKE4 (one WIP slot), beside the AKE1S projection spike (second WIP slot).
3. AKE2 storage and AKE6 security for the **standalone single-node** path, then AKE5 bounded query.
4. AKE10: the owner approves the first optional, standalone vertical slice and the roadmap.
5. AKE3 distributed architecture runs beside the standalone path once AKE2 has measurements. It does not gate the first slice, but every distributed or scale-out claim and AKE9 wait for it. Standalone formats and contracts must keep the partition seam AKE3 needs.
6. AKE7, AKE8 and AKE9 follow as integration, agent and enterprise-validation work.

No storage commitment before evidence; no production code before AKE10.

### AKE0 — Discovery and architecture baseline

Dependencies: none. Inventory code, tests, ADR statuses and ownership; owner accepts evidence and unresolved questions before further slices.

### AKE1 — Vision and logical architecture

Dependencies: AKE0. Review scope, user outcomes, source-of-truth boundaries and initial logical model. Reviewed together with AKE4 in one design review.

### AKE1S — Read-only federated projection spike

Dependencies: AKE0. Throwaway research code outside the shipped binary: bounded traversal across the existing owned graphs (Panorama mesh, information model, run graph, capabilities) without a new store. Measures whether ADR-0420's federated model carries the target demonstration's read side, and gives AKE1/AKE4 and the ADR-0420 review evidence. Not integrated into the server.

### AKE2 — Physical Graph Storage Engine

Dependencies: AKE1, AKE4. Compare mutable adjacency, CSR/CSC segments and alternatives with reproducible experiments; approve the standalone single-node format only after measurements. The format must keep a partition seam.

### AKE3 — Distributed architecture

Dependencies: AKE2. Approve partition ownership, routing, edge consistency, replication and recovery; revisit storage assumptions jointly with AKE2. Gates distributed and scale-out claims and AKE9, not AKE10.

### AKE4 — Ontology and semantic model

Dependencies: AKE0. Approve identity, typed assertions, ontology versions, temporal semantics and provenance; assess RDF/OWL/SHACL compatibility. Reviewed together with AKE1.

### AKE5 — Graph Query Engine

Dependencies: AKE2, AKE4, AKE6. Approve the bounded structured query model and single-node traversal, authorized at every step, and search; distributed traversal follows AKE3. Decide a textual language only with use cases.

### AKE6 — Security and governance

Dependencies: AKE1, AKE4. Approve threat model, authorization during traversal, tenant isolation, retention and agent trust for the standalone path; extend to partitions with AKE3. Security is a cross-cutting requirement from AKE0.

### AKE7 — atlas integration

Dependencies: AKE10. Reconcile Panorama, run graph, BPMN, DMN, CDA and IAE boundaries as implementation slices; read-only compatible projections first.

### AKE8 — AI agents and knowledge sources

Dependencies: AKE6, AKE7. Design authorized MCP, ingestion, source freshness, human verification and governed process invocation.

### AKE9 — Enterprise validation

Dependencies: AKE3, AKE7, AKE8. Define and review scale, recovery, failure, security and end-to-end acceptance evidence, including distributed operation; no unmeasured claims.

### AKE10 — First vertical slice and implementation roadmap

Dependencies: AKE2, AKE5, AKE6. Owner approves the first optional, standalone vertical slice (native assertions with provenance, read-only projections, bounded authorized traversal, human verification through BPMN) with recovery and security tests, plus dependency-ordered later slices and implementation prompts; no automatic production authorization.

## Decision backlog

Prepare separate draft ADRs, using merge-time numbering, for scope/ownership; graph identity and projections; binary storage and mutation durability; partitioning and edge consistency; logical assertions and ontology; temporal/provenance semantics; query model; authorization; integration and ingestion; agent governance; benchmarks. AKE0 proposes the boundary record only; later records must cite measured evidence and alternatives, not pre-decide the answer. Existing ADRs remain in force.

## Review and handoff

Review current main and related programmes before each slice. AKE0 acceptance requires a complete baseline (including deeper code/test and ADR review), reviewed scope, named owner, registered dependencies, risk/decision backlog, and validated index. AKE10 must establish the first vertical implementation slice and later slices with recovery/security tests and explicit owner approval. No slice is complete solely because a PR merges. Report exact checks, unresolved findings and next action in the linked issue/PR. No production implementation until the relevant architecture decisions and delivery gate are accepted.
