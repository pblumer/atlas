# ADR-0586: The knowledge engine's assertion model — identity, statements, time, provenance and verification

- **Status:** Accepted (2026-12-08, by the programme owner's merge of #1828)
- **Implementation:** Partial
- **Date:** 2026-12-08
- **Deciders:** Atlas maintainers (programme owner: pblumer)
- **Open question:** whether installation-defined predicates need a review workflow of their own,
  or whether the modeler role that writes them is enough. The answer depends on who extends the
  ontology in practice, and nobody does yet.
- **Question checked:** 2026-12

## Context and problem statement

[ADR-0584](0584-knowledge-engine-boundaries.md) gives the knowledge engine a native-assertion
store. [ADR-0403](0403-the-estate-graph-is-derived-from-the-log.md)'s amendment of 2026-12-08
allows that store. [ADR-0420](0420-one-graph-model-several-projections.md), accepted and
amended the same day, is the read model it plugs into, with an asserted layer and normative
identity. None of them says what an assertion *is*: how it names what it talks about, how it
changes over time, how a statement an agent proposed differs from one a person verified, and
how a source's data enters without duplicates. The AKE1S spike
([findings](../architecture/knowledge-engine/ake1s-spike.md)) showed that identity left to each
surface fails silently. The semantic model
([semantic-model.md](../architecture/knowledge-engine/semantic-model.md)) works the answer out
in full. This record takes its decisions.

## Decision drivers

- **Identity must join across surfaces, or answers are silently wrong** (AKE1S F1).
- **AI proposals are not verified facts.** Only a person verifies, through an authorized
  workflow (programme charter).
- **Corrections must be auditable.** Nothing is overwritten.
- **Atlas's invariants apply.** Facts carry their keys and timestamps (ADR-0001); nothing is
  added to the WAL or `applyToState`.
- **Standards are useful for exchange, but no semantics may be imported that Atlas cannot
  enforce.** OWL's open world conflicts with "undeclared is refused".
- **One maintainer.** The model must be small enough to build and test in a first slice.

## Considered options

1. **RDF-native.** Triples with OWL semantics and SHACL validation inside Atlas.
2. **Property graph with free-form labels.** Any node, edge or property, schema optional.
3. **Typed statements against a declared, versioned ontology**, with canonical identity,
   bitemporal validity, separate provenance and verification, and standards as export
   mappings.

## Decision outcome

Chosen: **option 3.** Seven points; [semantic-model.md](../architecture/knowledge-engine/semantic-model.md)
§1–§8 holds the detail.

1. **Canonical identity.** Every kind has one `kind:identity`. Owned kinds reuse their owner's
   portable key, as listed in §1 of the semantic model. Native kinds get UUIDv7 ids minted by the
   store. Resolution state is an attribute, never part of an id. Every resolver has a round-trip
   test.
2. **The statement shape.** An assertion has a subject, a predicate and an object (a node id or a
   typed literal), plus qualifiers, valid time, provenance, verification and the ontology version.
   N-ary roles use qualifiers, or a declared node kind. There is no general reification; an
   assertion about an assertion uses `about`. Owned facts and population-sized subjects cannot be
   asserted.
3. **A versioned ontology, extensible only in the asserted layer.**
   - The ontology is ADR-0420's catalogue, plus asserted kinds, predicates (with allowed
     subject/object pairs and cardinality), literal types and qualifiers.
   - An installation may add asserted predicates as versioned records. It cannot change built-ins.
   - Anything undeclared is refused.
   - The version is `<builtin>.<installation>`. Each assertion keeps the version it was written
     against. Migration is explicit supersession.
4. **Bitemporal, with corrections as supersession.**
   - Recorded time is written into the fact by the store and never edited.
   - Valid time is `[from, to)` as claimed.
   - A correction is a new assertion that supersedes the old one.
   - Only erasure (ADR-0314) removes content.
5. **Provenance and verification are separate axes.**
   - Provenance (`asserted`, `imported`, `hypothesized`, `inferred` reserved) is set by the
     server from the authenticated principal, never from the payload.
   - Verification is one of `unverified`, `verified`, `disputed`, `rejected`, `superseded`.
     `verified` is reachable only by completing a task in an authorized BPMN process.
   - An agent can never verify.
6. **Idempotent ingestion.**
   - Sources are declared with an expected refresh interval.
   - Items are keyed by `(source, source-item-id, content digest)`.
   - Stale and failed sources mark their facts rather than dropping them.
   - Ingested content is stored and shown as data, never interpreted as instructions.
7. **Standards are export mappings.** Atlas maps to RDF(-star), JSON-LD, PROV-O, and SHACL shapes
   generated from the ontology. Verification is an Atlas term. Nothing is adopted internally, no
   reasoning is performed, and no conformance is claimed.

### Consequences

- **Positive:** every answer can say what each fact is, where it came from, whether a person
  confirmed it and when it held. Agents can contribute without being able to establish facts.
- **Positive:** the identity table makes the CDA programme's graph slices and AKE use the same
  names.
- **Negative:** installation-defined predicates are a schema-management surface, with the open
  question above.
- **Negative:** export to RDF needs RDF-star or named graphs to keep qualifiers and valid time,
  and not every consumer supports them.
- **Negative:** bitemporal reads add a dimension to every query that AKE5 has to bound.
- **Follow-ups:**
  - AKE2: how the journal, supersession chains and valid-time indexes are stored
  - AKE5: the "as known at" query
  - AKE6: who may extend the ontology and verify, and where in IAE the verification task is
    authorized
  - AKE8: the source adapters

## Pros and cons of the options

### Option 1 — RDF-native
- Good: standard model, query language and validation on day one.
- Bad: open-world OWL semantics contradict "undeclared is refused". Triple-level identity does not
  match Atlas's owned portable keys. An RDF store or library is a new dependency against
  ADR-0010/0011. And verification still needs an extension.

### Option 2 — free-form property graph
- Good: the least design up front.
- Bad: it is exactly how each surface came to invent its own vocabulary (ADR-0420's context).
  Forbidden edges cannot be refused, and identity is left to whoever writes first.

### Option 3 — typed statements against a declared ontology (chosen)
- Good: enforceable, testable, small, and exportable to the standards where they fit.
- Bad: Atlas maintains its own ontology mechanism and export mappings.

## As built

**2026-12-09: the vocabulary (AKE10 PR 4).** Package `api/knowledge/ontology` builds §3. It imports `api/graphmodel`, but not `api`, `engine` or `state`, and nothing in the server uses it yet.
- **Built-in vocabulary, version 1.0.**
  - The edge predicates are the asserted edge kinds of the catalogue (`governs`, `derived-from`, `about`, `supersedes`), with the catalogue's own pairs and cardinality, so the two cannot drift. A test holds them together.
  - `governs` takes the qualifiers `scope`, `article` and `severity`.
  - `supersedes` is a system predicate: the native store writes it as a supersession (§4), and no statement may.
  - The properties are `label` (string, on policies and sources) and `document` (a docstore reference by digest, on policies).
  - Built-in statements are verified by the candidate group `knowledge-verifiers`.
- **`Validate`** refuses:
  - an undeclared predicate or qualifier
  - an id that is not canonical
  - an edge given a literal, or a property given a node
  - a kind pair the predicate does not join, which covers the charter's "forbidden edge or property"
  - a value that is not of its literal type (string, number, boolean, date, ISO 8601 duration, absolute URI, `sha256:` document reference)
  - a second live statement under a 0..1 predicate

  A valid statement returns the version it is written against.
- **Extensions** (ADR-0587 §4 answers this record's open question):
  - An extension is proposed by one administrator. It is used only once a second administrator has verified it.
  - It may only add namespaces with candidate groups, and predicates named `<namespace>.<name>` whose subjects are asserted kinds.
  - It can neither redeclare a built-in or a catalogue edge kind, nor add to a built-in namespace. Each applied extension moves the installation version by one.
  - A predicate may be flagged as personal data (ADR-0314) or as self-verifying.

**Not yet:** an extension record is a value here. Storing it in the native store comes with the governed writes (PR 9), and the HTTP surface with the read and write routes.

**2026-12-09: extensions stored, verified and applied (AKE10, follow-up to PR 10).** The "not yet" above is done:
- **In the native store.** An extension is a record of its own key family (`e`), beside the statements. The store keeps its declaration as opaque bytes, who proposed it, and its decision: verified or rejected, once, by someone other than the proposer (`ErrSameReviewer`), idempotent by the job's key. Each verified extension takes the next installation number from a counter in the same batch, so replaying the verified ones in that order rebuilds the vocabulary.
- **The declaration's JSON form** (`ontology.ParseExtension`, `Extension.Declaration`) carries namespaces with candidate groups and predicates with kinds, literal type, cardinality and qualifiers. Unknown fields are refused. Personal-data and self-verifying predicates are not offered yet: the first needs the enciphering of PR 13, and the second would let a write skip the verification task.
- **The server's vocabulary** is the built-in one with the verified extensions applied in installation order. It is rebuilt when the engine opens, and a store whose extensions do not rebuild it (a gap, or one that no longer applies) stops the start, rather than leave statements under a vocabulary that cannot read them. A newly verified extension replaces the vocabulary whole, so a write validates against one version.

**2026-12-09: the file import (AKE10 PR 11).** `POST /api/v1/knowledge/imports` (`admin`) reads one JSON Lines file (§9 Q2 of the first-slice plan):
- **One statement per line** in the shape of an assertion, plus `item`, its id unique in the file, and optionally `text`. Each line goes through the same decoding and checks as `POST /api/v1/knowledge/assertions`, and is written as `imported` and `unverified`.
- **The source.** The file is registered as `source:file/<sha256>` with a `label` (`?name=`). It has no refresh interval, so it is never stale: a file does not change under its digest. Every line's statement names it as its source, keyed by `(source, item)`. Importing the same file again writes nothing and counts the lines as duplicates. A line already in the store is not checked again.
- **New policies** are named `new:<name>`. The same name in the same file is the same policy, with an id derived from the file's digest and the name, shaped as a UUIDv7, so a second import meets the first one's statements. `mint` is not offered in a file. A policy or source that no statement is about yet is brought into being by its first statement and is visible with that statement's container.
- **Long text** (`text`) is kept in the document store, marked as kept by the knowledge engine (`KeptFor`), so the document sweep leaves it (ADR-0543). The statement holds the text's digest as a `docref` literal. The text is stored only once its statement has passed its checks.
- **A bad line does not stop the good ones.** The answer counts the lines written and the duplicates, and lists every refused line with its number and code. The owners' rules or the store failing stops the import, and the error is answered as the write routes answer it. The import is idempotent, so importing again completes it.
- The content is data and is never interpreted. A literal that reads like an instruction is stored verbatim and read back as content.

**2026-12-09: personal-data predicates (AKE10 PR 13).**
- **Extensions may now declare personal-data predicates.** An extension may declare `personalData: true` on a predicate, which removes the "not offered yet" above for personal data. Self-verifying predicates are still refused.
- **Shape.** A personal-data predicate must be a property whose literal type is not `docref`, and it may declare no qualifiers. Only the value is enciphered, so an edge, a document reference or a qualifier would carry personal data in the clear.
- **Writing and erasing.** Each statement names its data subject, and its value is enciphered under that subject's key (ADR-0587, As built of PR 13).

## Links

- Builds on ADR-0584, ADR-0403 (amendment of 2026-12-08) and ADR-0420 (accepted and amended
  2026-12-08).
- Identity: ADR-0401 for runtime entities, ADR-0222 for renames.
- Facts carry their keys and times: ADR-0001. Erasure: ADR-0314. Agents act as their caller:
  ADR-0196.
- Programme AKE, slices AKE1/AKE4, issue #1822; [logical model](../architecture/knowledge-engine/logical-model.md).
