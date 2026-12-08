# ADR-0584: Knowledge Engine boundaries and sources of truth

- **Status:** Accepted (2026-12-08; option 3, scoped by the AKE1S findings, with ADR-0403's amendment and ADR-0420's acceptance of the same day)
- **Implementation:** Not started
- **Date:** 2026-12-07
- **Deciders:** atlas maintainers
- **Open question:** the native-assertion store's format, durability, partitioning and
  authorization during traversal. ADR-0403's amendment decides that the store exists and
  what it may hold; how it is built is for the records of AKE2 (storage), AKE3
  (distribution) and AKE6 (security).
- **Question checked:** 2026-12

## Context and problem statement

ADR-0403 (Accepted, Landed) derives the estate graph from the log and rejected both a materialized graph store and a graph database; "no new store" is one of its deliberate consequences. ADR-0420 (Proposed, Not started) would keep that rule for a unified graph model, and ADR-0404, ADR-0179, ADR-0409 and ADR-0480 refuse second stores in their own scopes. AKE proposes arbitrary semantic knowledge, some of which has no existing owner. How can it coexist without weakening workflow invariants?

## Decision drivers

Preserve source ownership, workflow WAL contract, visibility, optional standalone operation and horizontal scalability. Avoid competing CDA/IAE contracts and unverified AI assertions.

## Considered options

1. Only federated projections; no native assertions.
2. Persist everything in the workflow WAL or copy into a central graph database.
3. Federated logical model with separate ownership for native semantic assertions and disposable, provenance-bearing projections.

## Decision outcome

Chosen: **option 3**, scoped by the AKE1S spike ([findings](../architecture/knowledge-engine/ake1s-spike.md)).

- **Read side: federation.** Every fact an existing store owns stays there and is
  resolved at read time through [ADR-0420](0420-one-graph-model-several-projections.md)'s
  catalogue, accepted as AKE's read model on 2026-12-08. The spike answered every read-side
  question over existing facts this way (F7).
- **Native assertions: their own store.** Policies, sources (with cursor and freshness),
  assertions with provenance, and their verification history are the only facts no store
  owns. They get the native-assertion store that
  [ADR-0403](0403-the-estate-graph-is-derived-from-the-log.md)'s amendment of 2026-12-08
  allows. It has its own journal, never the workflow WAL. It copies nothing owned
  elsewhere. It holds no assertion about population-sized kinds.
- **Indexes are disposable.** A derived traversal index, needed above about 10⁴ nodes
  (F4), is versioned, rebuilt from the owners, and never a source of truth.
- **Optional activation.** An installation without the knowledge engine has neither the
  store nor the index.

Storage format, replication, transactions and authorization during traversal are for later
records (see the open question).

### Consequences

- Positive: new knowledge without copying authority or coupling to execution.
- Negative: extra ownership and operational complexity, distributed freshness and consistency challenges.
- Follow-ups: AKE2/AKE3 storage/partition experiments; AKE4 semantic model; AKE6 security and lifecycle review.

## Pros and cons of the options

Option 1 minimizes state but cannot own new knowledge. Option 2 simplifies some queries but violates separation, introduces duplicate truth or execution coupling. Option 3 preserves boundaries but requires explicit durable ownership and consistency contracts.

## Links

- ADR-0401, ADR-0403, ADR-0404, ADR-0420, ADR-0175, ADR-0475
- [AKE programme](../planning/knowledge-engine-program.md)
