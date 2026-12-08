# AKE4 — semantic model

Programme [AKE](../../planning/knowledge-engine-program.md), slice AKE4, issue [#1822](https://github.com/pblumer/atlas/issues/1822). This is the companion of the [logical model](logical-model.md) (AKE1). Its decisions are proposed for acceptance in [ADR-draft-knowledge-assertion-model](../../adr/draft-knowledge-assertion-model.md).

**Scope:** identity, typed assertions, ontology versions, time, provenance and verification, and sources. The interchange question (RDF and related standards) is assessed in §8 without any commitment to them. **Out of scope:** storage format (AKE2), query syntax (AKE5), enforcement (AKE6).

## 1. Identity: one `kind:identity` per kind

ADR-0420 §3 (amended) makes identity normative and tested. AKE1S showed what happens without it: 0 of 29 realizations joined. The canonical identities and the local ids every resolver must map onto them:

| Kind | Canonical identity | Local ids seen today | Mapping |
| --- | --- | --- | --- |
| application | `application:<appKey>` | mesh `application:<hexId>`; register `applicationKey`; bundle `key` | application registry (hex id → key). The system application has no key and uses `application:system` |
| process | `process:<appKey>/<processId>` | mesh `process:<deploymentKey>`; realization `(applicationKey, processId)`; mesh `unresolved:process:<processId>` | deployment registry (deployment key → app, processId). Versions fold into one node; a version is a property, or a `definition` node when needed |
| definition | `definition:<appKey>/<processId>@<version>` | mesh `definition:<processId>:<version>` | as process |
| worker | `worker:<name>` | mesh `worker:<id>` or `unresolved:worker:<name>`; realization `workerRef` | name is the identity; "unresolved" is an attribute (AKE1S F2) |
| decision | `decision:<decisionId>` | mesh `decision:<id>`; DMN element ids per model | decision registry; DMN element nodes stay inside temis's graph |
| capability | `capability:<key>` | register key | identity already |
| valuestream | `valuestream:<key>` | register key | identity already |
| stage | `stage:<valueStreamKey>/<stageKey>` | stage key within its stream | compose |
| class | `class:<appKey>/<classId>` | information model hex id + class id | application registry plus model's application. *To verify in AKE2/AKE7:* the stability of class ids across a model's re-import |
| runtime entity | `(runtimeId, key)` (ADR-0401) | instance, element instance keys | not a node kind on T1 (ADR-0403 rule 2); entered by number only |
| policy | `policy:<uuid>` | none today | minted by the native store at first write |
| source | `source:<sourceType>/<sourceKey>` | none today | declared when a source is registered |
| assertion | `assertion:<uuid>` | none today | minted by the native store |

Rules:

1. **Resolution state is an attribute, never part of the id:** unresolved, restricted, retired.
2. **Renames follow ADR-0222.** An artifact rename moves the identity, and the resolver maps the old id while the rename record exists.
3. **No id is reused.** Minted ids are UUIDs (v7, time-ordered) and never recycled.
4. **Tenancy is not in the id yet.** It is not in the first slice, but the grammar leaves room for a later `<tenant>~` prefix without changing existing ids.
5. **Testing.** Every resolver has a round-trip test: each local id it reads maps to exactly one canonical id, and back to the same local id.

## 2. Typed assertions

An **assertion** is one statement:

| Field | Meaning |
| --- | --- |
| `id` | `assertion:<uuid>` |
| `subject` | a canonical node id (any kind of the catalogue, estate-sized only) |
| `predicate` | a declared edge kind or property name from the ontology (§3) |
| `object` | a canonical node id (edge assertion) or a typed literal (property assertion: string, number, boolean, date, duration, URI, or a document reference by digest) |
| `qualifiers` | optional typed key/values declared for the predicate (e.g. `scope`, `severity`, `article`) |
| `valid` | valid-time interval (§4) |
| `provenance` | §5 |
| `verification` | §5 |
| `ontology` | the ontology version it was written against (§3) |

**N-ary statements** use qualifiers when the extra roles are attributes of the statement, for example "policy P governs capability C *for scope EU* *since article 12*". They use a dedicated node kind declared in the ontology when the extra roles are themselves entities that other statements talk about. Reification of arbitrary statements is not offered: an assertion *about* an assertion uses the `about` edge to its `assertion:<uuid>`.

**What may not be asserted:**
- facts an owner holds (a realization, a deployment, a worker configuration)
- statements whose subject is population-sized (ADR-0403 amendment, rule 2)

Agreement with an owned fact is not stored. **Disagreement** with an owned fact is allowed as an assertion and surfaces as a finding (ADR-0420 §2).

## 3. Ontology and its versions

The ontology is ADR-0420's catalogue, extended by the asserted kinds and predicates:
- node kinds with identity rule and layer
- edge kinds with allowed `(subject kind, object kind)` pairs and cardinality (`0..1`, `0..n`)
- property names with literal type
- qualifier declarations per predicate

**Built-in versus installation-defined.** The derived and modeled parts are compiled into Atlas: they change with the code, and the catalogue test guards them. Asserted predicates can be extended **per installation**, so that a compliance team can add `retainedFor` without a release. Such an extension:
- is itself a versioned record in the native store
- is declared before use; an undeclared predicate is refused (charter negative case "forbidden edge or property")
- may only *add* kinds, predicates and qualifiers in the `asserted` layer, never change a built-in

**Versions.** The ontology has a version `<builtin>.<installation>`, e.g. `1.4`:
- **Built-in.** The first number moves with Atlas releases that change the catalogue.
- **Installation.** The second number moves with each accepted extension.
- **Assertions keep their version.** Every assertion records the version it was written against. A later change that removes or narrows a predicate does not rewrite old assertions: they are reported as *outdated against the current ontology* and stay readable.
- **Migration** is an explicit, audited operation that writes new assertions superseding old ones (§4). It is never an in-place rewrite.

## 4. Time: valid time and recorded time are separate

- **Recorded time** is when the native store accepted the statement: its journal position and timestamp, written into the event as ADR-0001's facts are. It is never edited.
- **Valid time** is the interval in which the statement is claimed to hold in the world, `[from, to)`, open-ended by default. It is provided by the author or source, and validated (`from < to`).

Consequences:

- **Correction is a new statement.** A correction or retraction is a new assertion that **supersedes** the old one: an edge `supersedes`, and the old one's verification becomes `superseded`. Nothing is deleted except by erasure (§7).
- **Reading.** "As known now, valid at time t" is the default query. "As known at recorded time r" (audit) is a separate option for AKE5. Both are bounded by the native store's retention.
- **Owned facts have no history here.** Derived and modeled facts have whatever history their owner keeps (ADR-0403: T1 has none by construction). AKE does not invent history for them.

## 5. Provenance and verification are separate axes

**Provenance: where a statement came from.** It is set by the server, never by the payload:

| Value | Meaning | Who |
| --- | --- | --- |
| `authored` | a person stated it in an owned record (existing ADR-0420 word; not used by the native store) | owner stores |
| `derived` / `declared` / `taken` | existing ADR-0420 / ADR-0400 words for owned facts | owner stores |
| `asserted` | a person stated it in the native store | authenticated person |
| `imported` | taken from a registered source item | ingestion adapter, with `source` and `source-item` |
| `hypothesized` | proposed by an AI agent | agent principal, with the requesting person if any (ADR-0196: acts as its caller) |
| `inferred` | computed from other assertions by a declared rule | reserved; no inference in the first slice |

Every asserted fact also records `by` (principal), `at` (recorded time), and for `imported` the source item and its digest.

**Verification: whether a person has confirmed the statement.**

| State | Meaning | Transition by |
| --- | --- | --- |
| `unverified` | initial state of `hypothesized` and `imported` | (initial) |
| `verified` | a person confirmed it | completion of a verification task in an authorized BPMN process |
| `disputed` | a person or a conflicting assertion challenges it | assertion or task |
| `rejected` | a person refused it; kept, not shown as fact | verification task |
| `superseded` | replaced by a newer statement | the superseding write |

Rules:
- `asserted` by an authorized person may start `verified` only when the predicate's declaration allows self-verification. By default it starts `unverified`.
- An agent can never move a statement to `verified`.
- Default reads show `verified` facts, and `unverified`/`disputed` ones marked as such. `rejected` and `superseded` are only shown on request.

## 6. Sources, freshness and duplicates

A **source** declares:
- its type (file import, URL, connected system through a Worker Type)
- its key
- its owner
- its expected refresh interval

Each fetch records a cursor and `fetchedAt`. Freshness is `fresh`, `stale` (beyond the interval) or `failed` (last fetch failed). Stale facts are **marked, not dropped**, so a reader sees that the policy may be outdated.

**Duplicate ingestion is idempotent** on `(source, source-item-id, content digest)`:
- the same item with the same digest is a no-op
- a changed digest is a new assertion that supersedes the old one

**Ingested content is data, never instructions.** Text from a source is stored and shown as a literal. Nothing in it is executed, routed or used as a prompt directive (baseline F10).

## 7. Retention and erasure

- **Retention.** The native store has its own retention per kind, with a default of "keep" for policies and verification history.
- **Personal data.** Statements that carry personal data follow ADR-0314: the payload is encrypted under the subject's key, and destroying the key erases it everywhere, including the journal, backups and the derived index.
- **Identifying such statements.** The predicates that may carry personal data are declared in the ontology, so the store knows which statements to encrypt.

## 8. Standards: compatibility, not conformance

| Standard | Fit | Position |
| --- | --- | --- |
| RDF 1.1 | Assertions are triples; qualifiers and valid time map to RDF-star annotations or named graphs | **Export mapping** in a later slice (AKE7/AKE8); no RDF store, no triple-level identity inside Atlas |
| RDFS / OWL 2 | Kinds ≈ classes and predicates ≈ properties; allowed pairs ≈ domain/range | Export the ontology as RDFS plus a minimal OWL subset. **No OWL reasoning**: inference is reserved, and open-world semantics conflict with "undeclared is refused" |
| SHACL | Allowed pairs, cardinalities and literal types are shape constraints | Closest fit for the ontology's validation rules. Generating SHACL shapes for export is cheap; validating with SHACL internally is not planned |
| JSON-LD 1.1 | Natural wire format for assertions with a context per ontology version | **Candidate format** for an export/import API; the internal JSON stays the API's own |
| PROV-O | `asserted`/`imported`/`hypothesized`, `by`, `at` and the source map to prov:Agent, prov:Activity and prov:wasDerivedFrom | Map on export. Verification has no PROV term and stays an Atlas extension |
| ArchiMate 3.2 | Panorama's notation (ADR-0099); kinds already map | Unchanged; AKE does not make ArchiMate the ontology |
| GQL / openCypher / SPARQL | Query syntaxes | AKE5 and ADR-0420's open question; no commitment here |

**Summary:** Atlas's model can be exported losslessly to RDF-star or JSON-LD with PROV and SHACL, except for verification, which needs an Atlas term. No standard is adopted internally, and no conformance is claimed.

## 9. Decisions proposed for acceptance

These are recorded in [ADR-draft-knowledge-assertion-model](../../adr/draft-knowledge-assertion-model.md):

1. canonical `kind:identity` with tested resolver mappings
2. the assertion shape (subject, predicate, object, qualifiers), with no general reification
3. an installation-extensible ontology in the asserted layer only, with a versioned `<builtin>.<installation>` version
4. bitemporal assertions in which correction means supersession
5. provenance and verification as separate axes, where agents never verify
6. idempotent ingestion keyed by source, item and digest, with stale facts marked
7. standards as export mappings, not internal semantics
