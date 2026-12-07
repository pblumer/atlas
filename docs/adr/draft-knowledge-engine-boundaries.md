# ADR-DRAFT: Knowledge Engine boundaries and sources of truth

- **Status:** Proposed
- **Implementation:** Not started
- **Date:** 2026-12-07
- **Deciders:** atlas maintainers

## Context and problem statement

ADR-0403 and ADR-0420 describe derived graphs and prohibit introducing a second store for existing facts. AKE proposes arbitrary semantic knowledge, some of which has no existing owner. How can it coexist without weakening workflow invariants?

## Decision drivers

Preserve source ownership, workflow WAL contract, visibility, optional standalone operation and horizontal scalability. Avoid competing CDA/IAE contracts and unverified AI assertions.

## Considered options

1. Only federated projections; no native assertions.
2. Persist everything in the workflow WAL or copy into a central graph database.
3. Federated logical model with separate ownership for native semantic assertions and disposable, provenance-bearing projections.

## Decision outcome

Propose option 3 for maintainer review. Existing authoritative stores and graph tiers remain unchanged. Native assertions require a separately designed durable partition boundary; no workflow WAL mutations. Storage format, replication, transactions and authorization details require later ADRs. AKE does not implement or supersede ADR-0403/0420 by this proposal; any necessary amendment requires explicit review.

### Consequences

- Positive: new knowledge without copying authority or coupling to execution.
- Negative: extra ownership and operational complexity, distributed freshness and consistency challenges.
- Follow-ups: AKE2/AKE3 storage/partition experiments; AKE4 semantic model; AKE6 security and lifecycle review.

## Pros and cons of the options

Option 1 minimizes state but cannot own new knowledge. Option 2 simplifies some queries but violates separation, introduces duplicate truth or execution coupling. Option 3 preserves boundaries but requires explicit durable ownership and consistency contracts.

## Links

- ADR-0401, ADR-0403, ADR-0404, ADR-0420, ADR-0175, ADR-0475
- [AKE programme](../planning/knowledge-engine-program.md)
