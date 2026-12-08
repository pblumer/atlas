# AKE0 — repository baseline

Revision: `fadc9f332` (main, 2026-12-07); code references below were read at `89cb1b4fe`, and the commits between them change only ADR numbering. Programme: [AKE](../../planning/knowledge-engine-program.md), issue [#1815](https://github.com/pblumer/atlas/issues/1815).

Each finding is tagged **[code]** (read in source, with a file reference), **[test]** (a command run, with its result below) or **[doc]** (stated in an ADR or plan only). Status words: *landed*, *partial*, *proposed* (decision open), *absent*.

## Summary for the owner

1. **The ADR question is the main blocker, not storage.** Native assertions in their own durable store conflict with [ADR-0403](../../adr/0403-the-estate-graph-is-derived-from-the-log.md) (Accepted, Landed). That record rejected a graph database and a materialized graph store and chose "no new store" deliberately (options 2 and 3, consequences). ADR-0404, ADR-0179, ADR-0409 and ADR-0480 refuse second stores in their own scopes. [ADR-0584](../../adr/0584-knowledge-engine-boundaries.md) option 3 therefore needs an explicit amendment of ADR-0403, not only "explicit review". AKE1/AKE4 must decide that, and AKE1S should measure how far option 1 (federation only) carries first.
2. **The read side can be federated today without a new store.** Four owned graphs exist (Panorama mesh, information-model object graph, DMN graph, capability register). All are design-time sidecars or derived on read, bounded, and state when they stop (`Clustered`, `Truncated`, `Unresolved`). None is in the WAL. They use five different identity schemes.
3. **rungraph is a tested library with no production caller.** It has no persistence, no incremental update and no walk. It is untyped and undirected. It is not a basis for a semantic store, but its construction patterns are reusable.
4. **A second log owner is technically possible.** `wal/` is generic and opaque. `state/`, `checkpoint.Manifest` and `engine` are wired to workflow records. No production precedent for a second event-sourced owner exists.
5. **Authorization is the largest gap for "authorize every traversal step".** There is no shared object-authorization interface. The definition check is a permit-all stub. Search is filtered by role only, `--auth=false` opens every object check, and the `authz` PDP serves only the job path. There is no multi-tenancy. Read and traversal decisions are not audited, and prompt injection / ingested content as data is not addressed anywhere.
6. **Scale-out is undecided.** ADR-0175 is Proposed/Not started. The server constructs only partition 1, and no cross-partition transport exists. Proposed ADR-0175 says the Raft log is the cluster WAL and forbids two authoritative logs. A separate knowledge log must be designed against that.

## Inventory

### Graphs that exist

| Surface | State | Evidence | Relevance to AKE |
| --- | --- | --- | --- |
| Run graph ([ADR-0404](../../adr/0404-the-whole-graph-can-be-walked.md), Accepted/Partial) | landed as library, unused | [code] no non-test importer outside `rungraph/`. `uint64` keys, `uint32` ordinals/offsets/targets, refuses more than `MaxUint32` adjacency entries (`rungraph/rungraph.go:217-219`). Undirected and untyped, element instances only. All-or-nothing build, not incremental; `Follower` only counts drift (`follow.go:64-82`). In-memory only: no file I/O, no mmap, ordinals not persisted. No walk/BFS, no route. [test] 46 tests in 7 files, no benchmarks. | Patterns reusable (narrow `Source` over a positioned snapshot, sorted-key ordinals, count-then-fill CSR, stable union-find labels, drift threshold). Not a store. ADR-0404 §3/§6/§9/§10 are absent. |
| Panorama ([ADR-0189](../../adr/0189-panorama-architecture-modeling-and-live-overlays.md)/[0211](../../adr/0211-panorama-derived-landscape-mesh.md)/[0308](../../adr/0308-panorama-binds-the-capability-register.md), all Accepted/Landed) | landed | [code] Authored ArchiMate XML in a sidecar store, hex ids (`api/panorama/store.go:19-34`). Bindings are `atlas.*` properties inside the XML (`bindings.go:40-87`). The mesh is derived by a pure function and never stored (`mesh.go:8-18`), with ids `kind:id` (`:810-858`), edge identity (From, To, Kind) (`:725-731`), provenance `derived`/`modeled`/`both` (`:151-160`) and `RuntimeID` (`:760-780`). 400-node budget (`api/panoramamesh.go:32`), restricted placeholders (`mesh.go:61-70`). The drift journal is in memory and lost on restart (`drift.go:31-34`). 21 routes, all `RoleModeler`; no MCP tool. | Closest existing model of typed, provenance-bearing edges. ADR-0211 forbids caching visibility decisions (2026-09-10 amendment). |
| Estate ([ADR-0401](../../adr/0401-graph-identity-across-several-logs.md) Accepted/Partial, [ADR-0402](../../adr/0402-one-estate-several-nodes.md) Accepted/Landed) | landed | [code] `GET /api/v1/panorama/estate` federates per-node subgraphs (`api/panoramaestate.go`); identity `(runtimeId, key)`. | Existing federation precedent across nodes. |
| Information model object graph ([ADR-0230](../../adr/0230-process-information-model.md), Accepted/Landed) | landed | [code] Derived per instance, never stored; depth 5 / 200 nodes (`api/infomodel/objectgraph.go:41-44`); `Truncated`, `Unresolved`, `Degraded`. Edges only by containment or business key. Route `RoleOperator`; the handler does not call `instanceAccessFor` (`api/handlers.go:3991-4039`). MCP `atlas_instance_object_graph`. | ADR-0230: "no new model, no new store". |
| DMN graph | landed | [code] `dmn/graph.go:112-127` maps temis's graph shape; semantics stay with temis. Frozen in memory at registration (`dmn/registry.go:196`). Project-scope check (`api/decisions.go:185`). MCP `atlas_dmnref_graph`. | Projection only; temis owns meaning. |
| Capabilities and value streams ([ADR-0305](../../adr/0305-business-capabilities-and-value-streams.md) Accepted/Partial) | partial | [code] Sidecar stores; identity is the human key, which is also the file name. `Requires` is declared, never derived; realizations and resources are on the record; status is resolved at read time. 16 routes `RoleModeler`, 15 MCP tools. The comment in `api/panorama/bindingresolve.go:57-63` says "readable by any signed-in identity", but the routes require `RoleModeler`. | CDA4/CDA5 (graph, discovery) are not started and wait for ADR-0420. |
| Unified model ([ADR-0420](../../adr/0420-one-graph-model-several-projections.md), Proposed/Not started) | absent | [code] `api/graphmodel` does not exist. [doc] Catalogue of kinds, layers modeled/derived/observed, `kind:identity`, estimated bounded traversal over HTTP and MCP, no store, graph DB only as an optional exporter. | The natural target for AKE1S. |
| Graph tiers ([ADR-0403](../../adr/0403-the-estate-graph-is-derived-from-the-log.md), Accepted/Landed) | landed | [doc] T1 structure, T2 counters, T3 causal lineage from the log, T4 export sink. Three rules, "held by review, not by a test". | Binding constraint; see summary 1. |

### Durability and scale-out

| Surface | State | Evidence |
| --- | --- | --- |
| WAL | landed, generic | [code] Opaque entries (`wal/wal.go:11-12`), group commit, CRC32C, 64 MiB segments. Replay takes a caller-supplied `positionOf` (`wal/reader.go`). Already opened outside the server by the playground (`playground/sandbox.go:324`) and conformance (`conformance/runner.go:156`). Single goroutine owner. |
| State store | landed, workflow-bound | [code] Pebble, imports `model` and runs workflow backfills in `Open` (`state/store.go:27-28, 55-168`). Pebble is used only inside `state/`. |
| `applyToState`, recovery | landed | [code] One switch in `engine/apply.go`. `Processor.RecoverFrom` (`engine/processor.go:1445-1557`). `engine.New` takes concrete `*wal.Log` and `*state.Store` (`processor.go:226`). |
| Checkpoints ([ADR-0131](../../adr/0131-engine-recovery-checkpoints-and-wal-compaction.md), Accepted/Landed) | landed | [code] `checkpoint.Stage/Publish` are generic over a snapshot callback (`checkpoint/publish.go:98,199`); the `Manifest` is engine-shaped (`manifest.go:60-84`). Stale comment at `manifest.go:6-10`. |
| Other durable stores | landed | [code] JSON sidecars (`api/sidecar`), vault, docstore (content-addressed blobs, local or S3). None is event-sourced; no second log+state owner in production. |
| Partitions ([ADR-0002](../../adr/0002-single-writer-partition-model.md) Accepted/Landed, [ADR-0006](../../adr/0006-partition-routing-and-cross-partition.md) Accepted/Partial) | partial | [code] Key = 16-bit partition + 48-bit counter (`model/record.go:861-875`). The server builds only partition 1 (`cmd/atlas/main.go:788,795`). No cross-partition transport. ADR-0369/0372 (envelope, peer delivery) are Accepted/Not started. |
| Scale-out ([ADR-0175](../../adr/0175-replicated-partition-cells.md), Proposed/Not started) | proposed | [doc] Multi-Raft cells, stable partition ids, Raft log as cluster WAL, no two authoritative logs, outbox/inbox. [scale-out readiness](../scale-out-readiness.md) is binding today. |
| Dependencies, CGO | landed | [code] `pebble v1.1.5` is the only embedded KV; no SQLite, bbolt or badger. `CGO_ENABLED=0` for shipped builds (`Dockerfile:31,33`, `.github/workflows/release.yml:57`). A SQLite baseline must be pure Go. |
| Benchmarks | landed | [code] `benchmarks/` harness with recovery benchmarks; results in `benchmarks/results/baseline-<commit>`. CI smoke-runs with `-benchtime=1x`, no threshold. No graph benchmarks exist. |

### Security, agents and search

| Surface | State | Evidence |
| --- | --- | --- |
| Principal, routes | landed | [code] `api/httpapi/httpapi.go:80-135` (roles, groups, scope, reach). Undeclared routes are gated (`api/access.go:37-47`); roles per route (`api/routeroles.go`). |
| Object authorization | partial, scattered | [code] Separate checks per handler (`api/scopes.go`, `api/instancescope.go:74`, `api/documents.go:306`, `api/eventlog.go:271`, catalog, tasks). `definitionReadable` admits every caller (`api/modelevents.go:58`). `--auth=false` makes every object check full access (`instancescope.go:75`). |
| Policy decision point | partial | [code] `authz/` is deny-overrides and returns Indeterminate on missing attributes. It is used only on the job path (`api/authorize.go:86`). [ADR-0475](../../adr/0475-identity-aware-worker-execution.md) is Proposed/Partial; the IAE programme has had no commit since 2026-10-26. |
| Tenancy | absent | [doc] Follow-up in ADR-0044; nothing in code. |
| Search | partial | [code] Instance search is gated by the operator role only, with no per-principal filter, and it merges archive rows (`api/instancesearch.go:311, 351-355`). There is a derived value index for searchable variables. No full-text, BM25 or vector index. |
| MCP ([ADR-0016](../../adr/0016-mcp-server-over-http-api.md), Accepted/Landed) | landed | [code] 223 `atlas_*` tools, a proxy over the HTTP API that forwards the caller's credentials (`mcp/http.go:76-84`). No authorization of its own. Graph-like tools return whole bounded subgraphs. The MCP client ([ADR-0568](../../adr/0568-mcp-worker.md)) does not trust server hints (`api/mcpworker.go:20-43`). |
| Audit, retention, erasure | partial | [code] Security audit log (ADR-0197), grant audit (ADR-0184); reads and traversals are not audited. TTL purge gated on export. Crypto-shredding of personal data (`api/personaldata.go:348`); [doc] ADR-0314 Partial, never exercised on a real installation. |
| Ingested content | absent | No code, ADR or doc treats prompt injection or ingested content as data. |

## Tests run

Go `go1.27.4-X:nodwarf5` linux/amd64 (local toolchain), revision `fadc9f332`:

    go test -race -count=1 -timeout=45m ./rungraph/... ./dmn/... ./api/infomodel/... ./api/panorama/... ./checkpoint/... ./mcp/...

All six package sets passed under the race detector (exit code 0):

| Package | Result |
| --- | --- |
| `rungraph` | ok, 6.9s |
| `dmn` | ok, 2.8s |
| `api/infomodel` | ok, 1.3s |
| `api/panorama` | ok, 2.4s |
| `checkpoint` | ok, 1.1s |
| `mcp` | ok, 63.2s |

`go test -count=1 ./api/capability` passed (0.045s) in a separate run at `89cb1b4fe`. `go test -run '^$' -bench . -benchtime 1x ./rungraph/...` runs no benchmark, because the package has none. No graph, storage or recovery benchmark has been run for AKE.

## Findings for follow-up

| # | Finding | Proposed owner/slice |
| --- | --- | --- |
| F1 | ADR-0584 says ADR-0403 *and* ADR-0420 prohibit a second store; only ADR-0403 is accepted. Option 3 needs an ADR-0403 amendment. Corrected in ADR-0584 by this change. | AKE1 |
| F2 | ADR-0584 had no open-question pair, although storage, replication, transactions and authorization are deferred. Added by this change. | AKE1 |
| F3 | No shared "may principal P see object O" interface; `definitionReadable` is a stub. Traversal authorization needs one. | AKE6 (owner decision 2026-12-08); IAE's PDP plugs in later |
| F4 | `--auth=false` is not fail-closed for object checks. | AKE6 |
| F5 | The object-graph route does not call `instanceAccessFor`; it relies on the operator role. | AKE6 (record, no change in AKE0) |
| F6 | Comment/route mismatch on capability readability (`bindingresolve.go:57-63`). | AKE6 |
| F7 | Stale comments: `checkpoint/manifest.go:6-10`, `benchmarks/recovery_test.go:13-23`. | Maintenance, outside AKE |
| F8 | ADR-0404 records absent pieces (persisted ordinals, memory estimator, mmap, walk). Any AKE reuse must not assume them. | AKE2 |
| F9 | Five identity schemes (hex ids, human keys, `kind:id` with RuntimeID, instance-local names, DMN element ids). | AKE4 |
| F10 | No guidance on ingested content as data or on prompt injection. | AKE6/AKE8 |

## Questions for the owner (all answered 2026-12-08)

1. ~~Is amending ADR-0403 for native assertions acceptable in principle?~~ **Answered by the owner on 2026-12-08: yes, in principle.** The amendment itself is still a separate record. It is drafted in AKE1/AKE4, informed by AKE1S's measurement of what federation alone carries, and needs its own review and acceptance. Nothing is built on option 3 before then.
2. ~~Should AKE adopt ADR-0420 as its read model?~~ **Answered by the owner on 2026-12-08: yes.** AKE builds its read side on ADR-0420's catalogue of kinds, layers, `kind:identity` ids and estimated bounded traversal, so AKE and CDA4/CDA5 share one graph contract. In AKE1 an amendment of ADR-0420 is drafted that adds native assertions as a fourth layer, matching the ADR-0403 amendment. It is put to the owner for acceptance. AKE1S prototypes the catalogue and traversal.
3. ~~Is tenant isolation a real requirement for the first standalone slice?~~ **Answered by the owner on 2026-12-08: no.** The first slice relies on the existing principal, role and scope model. Tenant isolation stays an AKE6 requirement for later slices, and the first slice's identity and storage design must not preclude it.
4. ~~Who owns the shared object-authorization interface (F3)?~~ **Answered by the owner on 2026-12-08: AKE6.** AKE6 defines one "may principal P see object O" interface for every object kind a traversal touches, in a small interface-only PR before AKE5. It is shaped so that IAE's `authz` policy decision point can be plugged in behind it later. IAE does not change this contract in parallel.
