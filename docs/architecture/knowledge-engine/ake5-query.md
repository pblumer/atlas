# AKE5 — the bounded, authorized query

Programme [AKE](../../planning/knowledge-engine-program.md), slice AKE5, issue [#1841](https://github.com/pblumer/atlas/issues/1841).

**Builds on:**
- [ADR-0420](../../adr/0420-one-graph-model-several-projections.md) §6 and §8, with its amendment of 2026-12-08: structured traversals, estimated before they run, and *Stop* as the only mode
- [ADR-0586](../../adr/0586-knowledge-assertion-model.md): bitemporal assertions, with provenance and verification
- [ADR-0587](../../adr/0587-knowledge-engine-security.md) and `api/objectauth`: one batched, fail-closed decision per frontier, and audit by digest
- [ADR-0588](../../adr/0588-knowledge-store-formats.md): a CSR snapshot plus a delta as the derived index, the start-aware estimate and a hard visit cap

It decides the query model for the **standalone, single-node** path. Distributed traversal follows AKE3. The decisions are proposed in [ADR-draft-knowledge-query-model](../../adr/draft-knowledge-query-model.md).

## 1. Use cases for AKE10's first slice

The first slice is native assertions with provenance, read-only projections, bounded authorized traversal and human verification (programme plan, AKE10). Its target demonstration and the users in the [logical model](logical-model.md) §1–§2 need these questions:

| # | Who | Question | Shape |
| --- | --- | --- | --- |
| U1 | operator | What is affected if this worker fails: processes, capabilities, value-stream stages, and the policies that govern them? | worker ← `uses` ← `calls`×2 → `realizes`, then ← `needs` / ← `governs` |
| U2 | architect | What must work for this capability? | capability → `requires`×3, ← `realizes`, → `calls` / `uses` |
| U3 | compliance | What does this policy govern, counting only verified links, and in which applications? | policy → `governs` (verified only) ← `realizes` ← `contains` |
| U4 | compliance, audit | Which policies governed this process, directly or through its capabilities, on a past date? | process → `realizes`, ← `governs`, valid at *t* |
| U5 | reviewer, agent | Where does this fact come from, who stated and who verified it, and what did it replace? | point read of one assertion, its `derived-from` source and its supersession chain |
| U6 | everyone | Find the node to start from by its name | name-token search |

Every one of these is a start, typed steps and filters. **None needs a textual query language.** By ADR-0420's open question, the language is decided only once a use case needs it, so the first slice ships without one.

U5 is a point read rather than a walk. AKE2 measured its parts in the Pebble store at 1M assertions: a get takes 13 / 40 µs (p50 / p99), and a supersession chain 28 / 95 µs ([ake2-storage.md](ake2-storage.md) Q1). Those numbers are not repeated here.

## 2. The query, written as data

```json
{
  "start":  ["worker:w17"],
  "steps":  [
    {"edges": ["uses"],     "direction": "in",  "depth": 1},
    {"edges": ["calls"],    "direction": "in",  "depth": 2},
    {"edges": ["realizes"], "direction": "out", "depth": 1},
    {"edges": ["needs", "governs"], "direction": "in", "depth": 1}
  ],
  "result":       {"kinds": ["process", "capability", "stage", "policy"]},
  "time":         {"validAt": "2026-06-30T00:00:00Z"},
  "verification": "default",
  "bounds":       {"visitCap": 10000, "deadline": "250ms"}
}
```

- **start.** The canonical `kind:identity` of one or more nodes (ADR-0586 §1). To start from a name, search first (U6).
- **steps.** Each step is a set of edge kinds, a direction and a depth. A step's output is its input together with everything it reached, which is Cypher's `*0..depth`. Edge kinds are checked against the catalogue, and an undeclared kind is refused (ADR-0420 §1).
- **result.** Which node kinds to return. The walk still passes through the others.
- **time.**
  - `validAt` is the valid time, and defaults to now.
  - `knownAt` is the recorded time, "as known at" (semantic model §4). See owner decision 3.
  - Time applies to **asserted** edges only. Modeled and derived edges are current facts, because their owners keep no history the index could read. An answer to a query with a past `validAt` therefore says that structure is as of now (owner decision 2).
- **verification.**
  - `default` follows ADR-0586 §5: verified edges, plus unverified and disputed ones marked as such.
  - `verifiedOnly` keeps verified edges only.
  - `includeRetired` adds rejected and superseded edges.
- **bounds.** These are a hard visit cap and a deadline. The installation sets their ceilings, and a query can only lower them. See §4.

**The answer:**
- **Nodes.** Each node comes with its kind, layer and depth, and the edge that first reached it. That edge carries its layer, provenance, verification and valid interval.
- **Placeholders.** A `restricted` placeholder appears for every node the walk did not see past, stating only the visible node it stood on and the edge kind it did not follow.
- **Counters.** `visits` and `estimate`.
- **`partial`.** This is present with a reason (`visit-cap`, `deadline`) when a bound ended the walk.

Full assertion records (author, qualifiers, the text reference by digest) are read from the native store for the returned elements only, never for the walk.

## 3. Authorization at every step

- **One batch per level.** Each level of each step first collects the nodes not yet decided. It then asks `objectauth.Check(See)` **once** for all of them. Allowed nodes form the next frontier; denied ones become placeholders. A node is decided at most once per query.
- **A hidden start is "not found",** the same answer as an unknown id (ADR-0587 T1).
- **Fail closed.** An authorization error ends the query with an error and no answer. A partial answer only ever comes from the cap or the deadline.
- **Nothing is counted over hidden nodes** (ADR-0587 T2/T3). Placeholders are per answer. A placeholder edge carries no counts. Result sizes, `visits` and the estimate only count what the caller may see past.
- **The estimate is taken after the first authorized hop.** That hop is walked and authorized like every other. The rest is estimated from per-kind statistics and the size of the **visible** frontier. AKE2's start-aware estimate counted the first hop on the raw index, hidden neighbours included, so a refusal could disclose a hidden degree. Measured, the authorized variant is also more accurate (§7, E3).

## 4. Bounds

| Bound | What it guarantees | Answer when hit |
| --- | --- | --- |
| **Hard visit cap** | the work of one query, whatever the estimate said | `partial: visit-cap`, with everything found until then, authorized |
| **Deadline** | wall-clock time, checked once per level | `partial: deadline` |
| **Refusal on the estimate** | nothing beyond the cap; it only saves the work of a query that cannot fit | refused, naming the budget and never what is hidden |

The measurements (§7, E3) show that the estimate never under-estimated in 64,000 walks, but it over-estimates often: at a budget of 100 visits, 87–90 % of its refusals were of queries that would have fitted. Because a capped walk is cheap (E4), **the cap is the guarantee and the normal answer to a large query is a partial one.** Refusal on the estimate is for queries that cannot fit by a wide margin (owner decision 1).

Queries run off the run loop on the derived index (ADR-0239, ADR-0382), so they never delay the engine (I3).

## 5. Consistency between the index and the store

- **Durable before visible (I2).** A write commits to the native store first (Pebble with `Sync`, ADR-0588). Only then is its edge appended to the index delta. The writer's next query sees it.
- **One consistent read per query.** A query pins the snapshot and the delta's length when it starts. Edges appended while it runs are invisible to it, so the walk needs no lock. A background rebuild swaps in a new snapshot, and queries holding the old one finish on it.
- **The index carries what the filters need** for asserted edges: verification, valid interval, recorded time and superseded-at. It carries no literals or text (ADR-0587 T13). A change of verification is a delta record over the edge, so the snapshot stays immutable.
- **The index behind the store** is the normal case between a commit and its delta append, which takes microseconds. After a restart, the index is rebuilt from the owners and the native store before the knowledge routes open (ADR-0588). Until then they answer 503, so they never serve from an empty index as if it were complete.

## 6. Search, audit and the surfaces

- **Search (U6)** finds names and canonical identities by token prefix, from postings kept with the index. Hits are authorized in batches of 64 until the limit is reached. Hidden hits are neither returned nor counted. Policy text and literals are **not** searched in the first slice: they live in the docstore by digest (logical model §7), and full-text search over ingested text belongs with AKE8 (ADR-0587 T7).
- **Audit.** Every query and search is recorded in the security audit log (ADR-0197), as ADR-0587 §6 lists, never with the returned content:
  - principal and acting-for
  - the SHA-256 digest of the query's canonical JSON
  - start ids, step count, number of placeholders and result size
- **HTTP.**
  - `POST /api/v1/knowledge/query` takes the JSON above. A hidden or unknown start answers 404, a refusal 422 (`query_too_large`), and an authorization failure 503 with no body.
  - `GET /api/v1/knowledge/search?q=&kind=&limit=` is the search.
  - Both exist only when the knowledge engine is enabled, which it never is with authentication off (ADR-0587 T12).
- **MCP** (ADR-0016) offers the same two operations as tools, with the same JSON. An agent reads as its caller, narrowed by its credential's `Scope`/`Reach` (ADR-0410). Literal text in answers is marked as content (ADR-0587 T7).

## 7. Evidence

The spike code is on branch `spike/ake5`, commit `db46b350d`, built on `spike/ake2` with `api/objectauth` merged in. It is not for merge (AGENTS.md spike exception).
- `internal/ake5/query` holds the index and the walk:
  - a CSR snapshot plus an append-only delta, with asserted-edge attributes
  - one `objectauth.Check` per level, placeholders, the cap and the refusal
  - the two estimators, and the name search
- Its test compares every walk against a naive walk that makes one decision per node, over 600 queries in three shapes for both principals with 10 % of the edges in the delta. It also checks the filters, the hidden start, a failing authorizer, the cap, the refusal, the pinned version and the search.
- `RESULTS.md` holds the full run.

```sh
git switch spike/ake5
go test -race ./internal/ake5/...
go run ./internal/ake5/cmd/ake5 -sizes 1000,10000,100000,1000000
```

**Setup:**
- **Estate.** AKE1S/AKE2's generator (seed 42), plus an asserted layer:
  - policies at 2 % of the nodes, each derived from one of n/1,000 sources
  - each policy governs 1–4 capabilities or processes
  - the `governs` edges carry valid time (30 % bounded) and recorded time
  - their verification is 55 % verified, 25 % unverified, 5 % disputed, 5 % rejected and 10 % superseded
- **Authorizer.** The `scopeRule` stand-in of `api/objectauth/bench_test.go`: 100 ADR-0071-style projects, with processes filed under their application's project.
- **Principals.** *Ops* sees 95 % of the estate, and *Bob* about 35 %.
- **Queries.** 2,000 random visible starts per use case and principal.
- **Environment.** The same as AKE2: an i7-13700H, go1.27.4, one run per size.

**E1. Latency including authorization,** in µs as p50 / p99:

| Use case | Principal | 1k | 10k | 100k | 1M | Mean visits at 1M | Objects decided at 1M |
| --- | --- | --- | --- | --- | --- | --- | --- |
| U1 impact | Ops | 9.7 / 58 | 5.1 / 36 | 8.2 / 54 | 18.9 / 118 | 50 | 50 |
| U1 impact | Bob | 4.4 / 22 | 2.9 / 16 | 3.8 / 24 | 8.1 / 53 | 22 | 23 |
| U2 depends on | Ops | 2.7 / 6.7 | 2.6 / 11 | 2.2 / 9.9 | 5.1 / 21 | 13 | 14 |
| U3 policy governs | Ops | 1.6 / 4.5 | 1.4 / 4.8 | 1.4 / 5.8 | 3.3 / 12 | 6.7 | 6.3 |
| U4 governed by, as of | Ops | 0.6 / 2.0 | 0.7 / 4.5 | 0.7 / 1.6 | 1.7 / 6.6 | 1.2 | 2.0 |

- **Batches.** A query made 1.7–4.6 authorization batches on average, one per level that had candidates.
- **Share of time.** Authorization took 32–63 % of query time with the in-memory stand-in rule. The real adapters' cost of loading the owners' records is not in it (ADR-0587 §9).
- **Bob.** His walks are shorter and stop more often: 14 placeholders per U1 answer at 1M, against 2.4 for Ops.

**E2. Search (U6).** A 3-letter prefix of a name token, top 20 visible hits:
- p99 4.4–14.5 µs at every size
- 64–73 objects decided per search

**E3. Refusal on the estimate.** Over all 16,000 walks per size, the estimate is compared with the actual visits. The rates were nearly the same at every size; these are 1M:

| Budget | Estimator | Over budget | Refused correctly | Refused falsely | Missed |
| --- | --- | --- | --- | --- | --- |
| 25 | authorized first hop | 12.4 % | 12.4 % | 35.9 % | 0 |
| 25 | raw first hop (AKE2) | 12.4 % | 12.4 % | 48.6 % | 0 |
| 100 | authorized first hop | 2.0 % | 2.0 % | 13.5 % | 0 |
| 100 | raw first hop (AKE2) | 2.0 % | 2.0 % | 17.3 % | 0 |
| 1000 | authorized first hop | 0 | 0 | 0.47 % | 0 |
| 1000 | raw first hop (AKE2) | 0 | 0 | 1.02 % | 0 |

- **No under-estimate.** The estimate never under-estimated: no query ran past a budget it had been admitted under, at any size (64,000 walks).
- **False refusals are high at tight budgets.** At a budget of 100, 87–90 % of the refusals were false (across sizes).
- **Authorizing the first hop helps.** It cut the false refusals by 22–62 % (across sizes and budgets) compared with counting it on the raw index.

**E4. The cap on hub starts.** U1 from the 20 most-used workers, as Ops:

| Size | Uncapped: p50 / max latency, max visits | Cap 1,000 | Cap 100: p50 / max, partial answers |
| --- | --- | --- | --- |
| 100k | 119 / 186 µs, 524 | 73 / 147 µs, none partial | 11 / 18 µs, 18 of 20 |
| 1M | 226 / 402 µs, 615 | 160 / 250 µs, none partial | 17 / 23 µs, 18 of 20 |

The cap bounds the work exactly; a capped answer arrives in tens of microseconds and says it is partial. The uncapped hub walks cost about 0.4–0.65 µs per visit at 1M.

**E5. Snapshot plus delta.** U1 as Ops, with 0 %, 1 % or 10 % of the edges in the delta instead of the CSR:
- **At 100k and 1M,** p50 and p99 stayed within 10 % of each other (1M: 18.5 / 120, 20.2 / 129 and 20.1 / 122 µs).
- **At 1k and 10k,** p50 rose from about 4 to 5–8 µs. The order was not monotonic, which in a single run is noise at that scale.

A delta of the size a rebuild interval collects costs nothing measurable.

**E6. Audit digest.** The SHA-256 of a U1 query's canonical JSON takes 0.9–1.0 µs.

**E7. Memory.**
- **Measured.** The index (CSR, statistics and name postings) is 37.7 MB at 1M nodes and 2.86M edges, which matches AKE2's CSR.
- **Computed, not measured.** The spike keeps a 48-byte attribute record for **every** edge, about 137 MB at 1M by that size. A real layout keeps attributes for the asserted edges only: 70k at 1M, about 3.4 MB.

## 8. Owner decisions (2026-12-08)

The owner accepted all three recommendations on 2026-12-08.

1. **Refusal or cap as the normal bound for a large query?** The estimate is safe (it never under-estimated) but pessimistic (E3), and a capped walk is cheap (E4).
   **Decision (as recommended):**
   - The **hard visit cap** is the guarantee, an installation setting with a default of 10,000 visits. Above it, the answer is partial and says so.
   - **Refuse on the estimate only above ten times the cap.** A refusal then means "this cannot fit", not "this might not".
   - The default of 10,000 is extrapolated from the ≈0.5 µs per visit measured on hubs (about 5 ms); it is not measured.
2. **`validAt` across layers.** The asserted layer has valid time; the modeled and derived layers are current only.
   **Decision (as recommended):** answer such queries, and mark every non-asserted element as "current, not as of *t*". Refusing would make U4 impossible whenever a capability lies on the path.
3. **`knownAt` (as known at a recorded time) in the first slice?** The spike filters edges by recorded and superseded-at time. It does not reconstruct an edge's verification state at that time, which would need the verification history in the index or a store read per edge.
   **Decision (as recommended):** keep `knownAt` out of AKE10's first slice and reserve the field. None of U1–U6 needs it, and the target demonstration only reads "now".

## 9. Residuals

- **Shallow synthetic estate** (as in AKE2): mean visits are 1–50, and the busiest hub reached 615 visits. A real estate with deep `calls` chains or large policy fan-out may differ, and E3's rates with it.
- **The authorizer** is the in-memory stand-in. The real adapters and per-principal resolution with authentication on belong to AKE10 (ADR-0587, residual of AKE6).
- **Not measured:**
  - the deadline path
  - a verification change as a delta record (only appends were measured)
  - concurrent writers during queries
  - the store reads for returned elements; AKE2's p99 of 40 µs per get at 1M bounds them, but that bound is computed here, not measured
- **HTTP and MCP shapes** are designs, not built.
