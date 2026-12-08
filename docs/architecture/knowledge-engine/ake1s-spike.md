# AKE1S — read-only federated projection spike: findings

Programme [AKE](../../planning/knowledge-engine-program.md), slice AKE1S, issue [#1823](https://github.com/pblumer/atlas/issues/1823); feeds the joint AKE1/AKE4 review ([#1822](https://github.com/pblumer/atlas/issues/1822)).

**Spike code:** branch `spike/ake1s`, commit `23e7320a1a92ba8444dc0ab0b87dfda4c227b7af`, package `internal/ake1s`. It is a throwaway design spike under the AGENTS.md exception. Nothing in the server imports it, and it is not merged; this document is the merged result.

## Question

How much of the target demonstration's **read side** does a purely federated graph carry, without a new store? This is ADR-0584 option 1, in the shape of [ADR-0420](../../adr/0420-one-graph-model-several-projections.md): a declared catalogue, resolution at read time from the owning surfaces, and a structured traversal that is estimated first and stops at hidden nodes. And what can only a native-assertion store hold?

## What was built

- **Catalogue** of 11 node kinds and 10 edge kinds. Each declares layer, tier, `kind:identity`, source, cardinality class and visibility rule (ADR-0420 §1–3). It includes the **asserted** layer (policy, source, assertion), declared with `Federated: false`. A node or edge of an undeclared kind is refused (the §1 guard).
- **Resolver** over four existing HTTP surfaces: `GET /api/v1/panorama/mesh`, `GET /api/v1/applications`, `GET /api/v1/capabilities` plus `/{key}`, and `GET /api/v1/value-streams` plus `/{key}`. It produces one per-request graph with dense ordinals and forward and reverse adjacency, never stored. Disagreements are kept as findings, not resolved (§2).
- **Traversal** (§6): start, typed steps (edge kinds, direction, depth), a result-kind filter and a budget. The cost is estimated from average degrees before the walk, the query is refused above the budget, and the walk stops at `restricted` nodes and names every stop (§8, mode *Stop*).
- **Cross-layer questions:** the impact of a worker on capabilities and value-stream stages (worker ←uses← process ←calls*← process →realizes→ capability ←requires*← capability ←needs← stage), and capabilities without a deployed realization.
- **Seeded generator** with the local estate's kind mix, plus benchmarks at 1k, 10k and 100k nodes.

## Run 1 — real data on a local server

Local `atlas` built from main `c430e97f5`, `--auth=false`, empty data directory. The example application `examples/m365-dienste` was imported through `POST /api/v1/applications/source`, adopting its 11 capabilities and 2 value streams, then deployed. No production data was used.

    go run ./internal/ake1s/cmd/ake1s -server http://127.0.0.1:18080 -worker ucc_entra

| Measure | Result |
| --- | --- |
| HTTP requests per resolution | **17**: mesh, applications, capability list plus 11 records, value-stream list plus 2 records. 49 KB, 20 ms locally |
| Resolution | 172 µs; 56 mesh nodes become 78 catalogue nodes, 171 edges |
| Realizations joined to a deployed process | **29 of 29**, but only with the application registry (see F1) |
| Stage → capability and `requires` references | 16 of 16 and 6 of 6 |
| Impact of worker `ucc_entra` | 64 µs; 9 of 11 capabilities and 9 of 9 stages affected; estimate 229, visits 50 |
| Capabilities without a deployed realization | none |
| Findings kept | 50 `declared-target-missing`: `uses`/`calls` to 7 unconfigured workers and 2 missing called processes |

The same run with `-no-apps` (mesh ids only) joins **0 of 29** realizations. It reports **all 11 capabilities as unrealized**, and the impact answer shrinks to the stages alone. Nothing in the answer says it is wrong.

## Run 2 — synthetic estates

Seeded generator (`Synth{Seed: 42, RestrictedShare: 0.05}`), `go test -run '^$' -bench . -count 3 -benchtime 2s ./internal/ake1s/`. Go `go1.27.4-X:nodwarf5`, Intel i7-13700H, 20 threads, 62 GB RAM. Medians of three runs:

| Nodes (catalogue / edges) | Resolve | Heap after resolve | Alloc per resolve | Impact query | of which estimation | Visits / estimate | Unrealized scan |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1,023 / 2,769 | 2.1 ms | 1.2 MiB | 1.3 MB | 0.30 ms | 0.19 ms | 288 / 2,100 | 2 µs |
| 10,193 / 27,897 | 22 ms | 7.1 MiB | 16 MB | 2.3 ms | 2.1 ms | 606 / 3,176 | 24 µs |
| 101,840 / 279,247 | 184 ms | 68 MiB | 177 MB | 20 ms | 19.7 ms | 666 / 3,336 | 0.35 ms |

## Findings

**F1 — Identity is the first blocker, and it fails silently.** The mesh names applications by hex id (`application:181f8bf9decd2d3f`) and processes by deployment key (`process:17`). The capability register names them by portable key and `processId` (`beispiel-m365-dienste`, `proc_m365_konto_in_cloud`). Only a third surface, the application registry, joins the two. Without it, every realization looks undeployed and the answer is wrong without saying so. The catalogue's identity column must be **normative and enforced**: one `kind:identity` per kind with a resolver-side mapping from every surface's local id, tested in both directions. This is ADR-0420 §3, and it is where AKE4 should start (baseline F9).

**F2 — The mesh encodes resolution state in the id.** A configured worker is `worker:<id>`, an unconfigured one `unresolved:worker:<name>`. An id that changes when a worker is configured cannot be an estate-wide identity. The spike normalizes both to `worker:<name>` and keeps "unresolved" as an attribute. The catalogue must do the same.

**F3 — Federation through today's HTTP surfaces does not scale past the mesh budget.** The mesh collapses to application clusters above 400 nodes (`api/panorama/mesh.go:1518`, `cluster`), and process nodes disappear from the response. The list routes for capabilities and value streams carry no realizations or stages, so resolution needs N+1 requests. ADR-0420 §5 already puts resolution **inside the server against the owning stores**. The spike confirms that this is a requirement, not an optimisation: an external federator over HTTP is unusable at estate scale.

**F4 — Per-request resolution is fine at estate size and too costly beyond it.** At about 10k nodes, resolution takes 22 ms and 16 MB per request, which fits ADR-0420's "small enough to traverse whole on every request". At about 100k it takes 184 ms and 177 MB per request, which is not acceptable per query beside the engine (I3, ADR-0239). Beyond roughly 10⁴–10⁵ nodes, a **derived, disposable, versioned index** is needed. That is still federation (rebuildable from the owners), not a native store. AKE2 should size it.

**F5 — Estimation must be cheaper than the walk.** The estimator in the spike scans all edges per step. It took 97–99 % of query time (19.7 of 20 ms at 100k), while the walk itself visited only 666 edges. Per-kind degree statistics must be maintained with the resolved graph, so that an estimate costs O(steps). The average-degree estimate overstated visits 5–7× on power-law data. ADR-0420 §6's warn/refuse thresholds need an estimator that accounts for skew (maximum or percentile degree per kind), or they will refuse answerable queries.

**F6 — *Stop* at hidden nodes works and is visible.** With 5 % of processes hidden, the impact query named 4–12 stops per answer, so an incomplete answer never read as "no impact". *Opaque passage* (§8) was not prototyped. The run on real data used `--auth=false`, so per-principal filtering was exercised only synthetically. That is a limitation of this spike, and AKE6 has to test it.

**F7 — What federation cannot carry.** Every read-side question over existing facts was answerable: impact across processes, capabilities and stages, unrealized capabilities, and transitive `requires`. The target demonstration also needs facts **no surface owns**:
- a policy and its provenance
- the source it came from, with cursor and freshness
- the association of a policy with a capability or process
- a proposed correction with verification state (unverified → verified, by a human workflow)
- the history of that state

The catalogue declares these as the asserted layer with `Federated: false`. None has an owner to resolve from. This is the measured scope of the native-assertion store and of the ADR-0403 amendment (owner decision 2026-12-08). It covers statements, provenance, verification and source freshness. It covers **no** copy of any existing fact; those stay federated.

## Recommendations for AKE1/AKE4 (#1822)

1. **Accept ADR-0420 as AKE's read model** with three amendments:
   - identity is normative and tested per kind (F1, F2)
   - resolution runs in the server against owning stores, never through the mesh's view-budgeted response (F3)
   - a fourth, *asserted* layer exists (F7)
2. **Scope the ADR-0403 amendment narrowly** to F7's list: native assertions, provenance, verification state and source freshness, in their own log, never the workflow WAL. Every existing fact stays federated.
3. **Give AKE2 two storage questions, not one:**
   - the native-assertion store
   - a derived, disposable traversal index for estates above about 10⁴ nodes (F4)
4. **Carry into AKE5:**
   - degree statistics for estimation
   - a skew-aware estimator (F5)
5. **Carry into AKE6:**
   - per-principal resolution tested with auth on
   - the *opaque passage* decision (F6)

## Reproduce

    git fetch origin spike/ake1s && git switch spike/ake1s
    go test -race ./internal/ake1s/...
    go test -run '^$' -bench . -count 3 -benchtime 2s ./internal/ake1s/
    # local server with the example (no auth, empty data dir):
    go build -o /tmp/atlas ./cmd/atlas && /tmp/atlas --auth=false --addr 127.0.0.1:18080 --data-dir /tmp/ake1s-data &
    tar -C examples/m365-dienste -czf /tmp/m365.tgz .
    curl -X POST -H 'Content-Type: application/gzip' --data-binary @/tmp/m365.tgz \
      "http://127.0.0.1:18080/api/v1/applications/source?adopt=capability:m365-aufbewahrung&…"   # every key the 409 names
    curl -X POST -d '{}' http://127.0.0.1:18080/api/v1/applications/<id>/deploy
    go run ./internal/ake1s/cmd/ake1s -server http://127.0.0.1:18080 -worker ucc_entra
    go run ./internal/ake1s/cmd/ake1s -server http://127.0.0.1:18080 -no-apps
