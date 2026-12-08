# AKE1 — vision and logical architecture

Programme [AKE](../../planning/knowledge-engine-program.md), slice AKE1, issue [#1822](https://github.com/pblumer/atlas/issues/1822). Reviewed jointly with the [semantic model](semantic-model.md) (AKE4).

**Builds on:**
- [ADR-0584](../../adr/0584-knowledge-engine-boundaries.md) (Accepted): option 3, scoped
- [ADR-0420](../../adr/0420-one-graph-model-several-projections.md) (Accepted, amended 2026-12-08): the read model
- [ADR-0403](../../adr/0403-the-estate-graph-is-derived-from-the-log.md)'s amendment of 2026-12-08: the native-assertion store
- the [AKE0 baseline](current-state.md) and the [AKE1S findings](ake1s-spike.md)

This document describes *what* the knowledge engine is and *who owns what*. It decides nothing about storage format (AKE2), distribution (AKE3), query syntax (AKE5) or enforcement mechanics (AKE6).

## 1. Users and outcomes

| Who | Wants to | Outcome the engine must deliver |
| --- | --- | --- |
| Architect, modeler | ask cross-layer questions ("which stages depend on this worker", "which capabilities have no deployed realization") | one answer across modeled, derived, observed and asserted layers, with each fact's layer and provenance shown |
| Operator | judge the impact of a failing worker or process before acting | bounded, estimated traversal that names every point it could not see past (ADR-0420 §8) |
| Compliance, process owner | attach a policy to the capabilities and processes it governs, and see what it governs | policies with a named source and freshness, linked by catalogue identity, never copied |
| AI agent (via MCP) | discover what Atlas knows, propose a correction, start a governed process | read access under the caller's rights; proposals land **unverified**; execution only through an authorized BPMN process (CDA/IAE) |
| Reviewer | verify or reject a proposal | a human task in a BPMN process whose completion records the verification; history kept |

**Non-users:** no tenant administrator (no tenancy in the first slice, owner decision of 2026-12-08), and no external graph tool as the primary reader (ADR-0420 option 4 refused).

## 2. The target demonstration, mapped to owners

Each step of the charter's demonstration, with who owns the facts it touches:

| Step | Facts | Owner | Layer |
| --- | --- | --- | --- |
| Import a policy and its provenance | policy text and metadata, source identity, cursor, fetched-at | **native-assertion store** | asserted |
| Associate it with a capability and a deployed process | `governs` edge to `capability:<key>` and `process:<appKey>/<processId>` | native store holds the edge; the endpoints are resolved from the capability register and deployment registry | asserted edge, modeled/derived endpoints |
| Traverse dependencies | `realizes`, `requires`, `needs`, `uses`, `calls` | capability register, value streams, deployment registry (via ADR-0420 resolvers) | modeled, derived |
| Propose a correction | an assertion `about` the policy, provenance `hypothesized` (agent) or `asserted` (person), verification `unverified` | native store | asserted |
| Approve it through an authorized human workflow | a BPMN process with a user task; completing it writes the verification | BPMN engine runs the process; the native store records the verification; IAE/CDA authorize the start | observed (the run), asserted (the verdict) |
| Observe the resulting fact | the assertion with verification `verified`, its history, and the process instance that decided it | native store, plus the run graph for the instance | asserted, observed |

Negative cases from the charter, with where they are decided:

| Case | Handled by |
| --- | --- |
| Forbidden edge or property | catalogue declares allowed edge kinds per kind pair; refused at write (semantic model §4) |
| Conflicting claims | both kept; disagreement is a finding (ADR-0420 §2) |
| Stale external source | source freshness attribute; stale facts are marked, not dropped (semantic model §6) |
| Duplicate ingestion | idempotent by `(source, source-item-id, content digest)` (semantic model §6) |
| Failed partition | AKE3; in the standalone path, the native store being unavailable degrades the asserted layer only, and the answer says so |
| Revoked permission | visibility applied at read time, never cached (ADR-0403 amendment, AKE6) |
| Rejected AI proposal | verification `rejected`; kept with history, not shown as a fact |
| Crash and replay | native store's own journal and recovery (AKE2); derived indexes rebuilt from owners |

## 3. Logical components

```
 people · applications · agents
          │  REST · MCP (ADR-0016) · SDK
          ▼
 ┌──────────────────── Knowledge API ────────────────────┐
 │  query (ADR-0420 §6)   assert / propose   verify-hook │
 └───────┬───────────────────────┬───────────────┬───────┘
         ▼                       ▼               │
  ┌──────────────┐      ┌──────────────────┐     │ starts process
  │  Traversal   │◄─────│ Resolution layer │     ▼
  │  (bounded,   │      │ catalogue + one  │  BPMN engine (unchanged)
  │  estimated)  │      │ resolver per kind│  authorized via CDA/IAE
  └──────┬───────┘      └───┬─────────┬────┘
         │ optional          │         │
         ▼                   ▼         ▼
  derived traversal    owning stores   native-assertion store
  index (disposable)   (deployments,   (policies, sources,
                       capabilities,   assertions, verification;
                       mesh facts,     own journal, never WAL)
                       info models…)
                              ▲
              ingestion adapters (sources → assertions, as data)
```

| Component | Responsibility | State owner | Scale-out seam |
| --- | --- | --- | --- |
| Knowledge API | REST and MCP surface; validates against the catalogue; authenticates; passes the principal through | none (stateless) | any node |
| Resolution layer | catalogue (ADR-0420 §1) and one resolver per kind; maps each surface's local ids onto `kind:identity` (§3 amendment) | none; reads owners | per node; reads its own runtime's owners, estate via ADR-0402 |
| Traversal | estimate, refuse, walk, stop at restricted; reads degree statistics | none per request | per node; cross-node is AKE3 |
| Native-assertion store | the four kinds of ADR-0403's amendment; append-only journal; retention and erasure | **itself** (the only new owner) | partition key to be chosen in AKE3; standalone = one partition |
| Derived traversal index | optional above about 10⁴ nodes; rebuilt from owners; versioned | none (disposable) | rebuilt per node |
| Ingestion adapters | fetch sources, record cursor and freshness, turn items into assertions; content is data, never instructions | the native store holds what they produce | independent workers; may run as Worker Types (ADR-0568) |
| Verification hook | a BPMN service or user task completion writes a verification event to the native store | native store | as BPMN |

**What is deliberately not a component:** a second policy engine (IAE's `authz` stays the one PDP), a second executor (BPMN stays the only one), a graph database (ADR-0420 option 4), and a copy of any owned fact.

## 4. Source-of-truth boundaries

| Fact | Owner | AKE's relation |
| --- | --- | --- |
| Deployed processes, definitions, versions | deployment registry, WAL/state | resolves; never stores |
| Workers, decisions | worker configuration, decision registry (temis owns DMN semantics) | resolves |
| Capabilities, value streams, stages, realizations | capability register and bundled realizations (ADR-0305, ADR-0528) | resolves; CDA owns their meaning |
| ArchiMate model and bindings | Panorama (ADR-0189) | resolves; Panorama is a consumer, not the ontology |
| Classes and associations | information models (ADR-0230) | resolves |
| Instance runtime, lineage | WAL/state, run graph (ADR-0404) | entered by number (ADR-0420 §4); never an assertion target |
| Principals, roles, scopes, policy decisions | API auth, IAE `authz` | consults; never owns |
| Policies, sources, assertions, verifications | **native-assertion store** | owns |

**Rule:** if two rows could hold the same fact, the upper row wins, and the native store may only reference it.

## 5. Interfaces (logical, not final)

- **Query.** ADR-0420 §6 JSON (start, steps, filters, result). Answers carry layer, provenance and, for asserted facts, verification on every element, plus `stops` and `estimate`.
- **Assert / propose.** Writes one statement. The caller's identity and the provenance are recorded server-side, never taken from the payload. Agents can only propose (verification `unverified`).
- **Verify.** Not a public write. A verification is recorded only by the completion of a task in a BPMN process the caller was authorized to complete (IAE). That is how "knowledge alone never authorizes execution" and "only a person verifies" hold.
- **Ingest.** An adapter per source type, run as a worker. The cursor, freshness and duplicate key are recorded per source.
- **MCP.** The same operations as tools. ADR-0420 §6 requires the query tool from the start, and the agent proposal tool follows.

## 6. Cross-cutting constraints

- **Invariants.** I1–I6 untouched: no `applyToState` case, nothing in the WAL, nothing on the hot path. Queries run off the run loop (ADR-0239, ADR-0382).
- **Optional activation.** Disabled by default. Disabled means no store, no index, no routes.
- **Standalone first.** One process, pure Go, no CGO, no network dependency. The partition seam is kept for AKE3.
- **Security from day one.** Visibility is applied per node at read time. *Stop* is the only traversal mode. Ingested content is data. Read and traversal decisions are audited (AKE6 decides how; baseline F3–F5, F10).
- **No tenancy in the first slice,** without precluding it: identities and storage keys leave room for a tenant prefix.

## 7. Owner decisions (2026-12-08)

The three open points were answered by the programme owner (pblumer) on 2026-12-08. Each followed the recommendation:

1. **The verification hook is a built-in service task**, not a dedicated Worker Type, because verification writes to Atlas's own store. Who may complete the verification task is authorized through IAE (AKE6).
2. **The first slice takes manual and agent assertions plus one file-based import.** Ingestion adapters for external sources follow in AKE8.
3. **Policy text lives in the document store** (`api/docstore`), referenced by content digest. The native-assertion store holds the reference and the metadata only.
