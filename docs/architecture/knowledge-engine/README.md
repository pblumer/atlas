# Knowledge Engine — initial concept (proposed)

AKE combines a generic typed semantic graph with existing atlas projections. It is optional and must not slow the workflow hot path. See [programme](../../planning/knowledge-engine-program.md), [baseline](current-state.md) and [storage research](storage-research.md).

## Logical architecture

Humans, applications and agents use authorized REST/MCP/SDK and bounded graph exploration. A query/ontology layer resolves facts from authoritative atlas and external sources plus native semantic assertions. Capability discovery belongs to CDA; policy and delegated execution belong to IAE; temis evaluates decisions and atlas executes authorized BPMN. Panorama is a consumer/modeling surface, not a mandatory ontology. No new executor or second policy authority.

## State and consistency

Operational data remains owned by its subsystem; external projections carry source identity, cursor and freshness. Native knowledge without another owner may need independent durable state and a dedicated partition log, never the workflow WAL. Derived indexes are disposable and versioned; no silent duplicate source of truth. Stable global identity is separate from local dense ordinals. Define edge ownership, reverse index convergence, deletes, snapshot watermarks and partial-result semantics before implementation. No shared replica files, modulo routing by live node count or global writer. Local standalone path uses the same contracts without compulsory network/consensus.

## Semantics and interfaces

Evaluate typed directed multigraph, RDF assertions or hybrid; entities, edges, properties, n-ary statements, namespaces, ontology versions, source identity and conflicting assertions. Keep valid time and recorded time separate; provenance (authored/observed/imported/derived/hypothesized) differs from verification (unverified/verified/disputed/rejected/superseded). AI proposals are not verified facts. Evaluate RDF/RDFS/OWL/SHACL/JSON-LD/PROV and ArchiMate mappings, and GQL/openCypher/SPARQL front ends over one structured query model; no blanket standards commitment. Exact, full-text, optional vector and graph discovery are replaceable indexes, not truth sources.

## Governance and risks

Enforce source visibility, tenant and principal rules during traversal and indexing, including counts, paths, cached results and embeddings. Fail closed on policy uncertainty; treat ingested content as data, not instructions. Audit identity, policy, derivation and source revisions. Define retention, erasure across backups/indexes and authorized historical reads. Govern actions through CDA/IAE, with approval where required; knowledge alone never authorizes execution.

Primary risks: cross-partition hub fan-out, write/read amplification, inconsistent reverse edges, identity collisions, stale source projections, unauthorized inference, deletion versus temporal retention, resource contention, and dependence on unimplemented cluster primitives. Track mitigation and acceptance evidence in each slice. No production architecture approval implied.
