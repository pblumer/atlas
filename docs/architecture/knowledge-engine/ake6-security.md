# AKE6 — security and governance (standalone path)

Programme [AKE](../../planning/knowledge-engine-program.md), slice AKE6, issue [#1833](https://github.com/pblumer/atlas/issues/1833). This document builds on the [logical model](logical-model.md) (AKE1), the [semantic model](semantic-model.md) (AKE4) and [ADR-0586](../../adr/0586-knowledge-assertion-model.md). Its decisions are accepted in [ADR-0587](../../adr/0587-knowledge-engine-security.md).

**Scope:** a single node with one installation and no tenancy, which was the owner's decision of 2026-12-08. **Out of scope:**
- partitions and replication (AKE3)
- the storage format (AKE2)
- the query language (AKE5)
- the agent and source adapters (AKE8)

## 1. What is protected, and where the boundaries are

**Assets:**
- facts that owners hold (projects, deployments, instances, workers, decisions, capabilities), each under its owner's visibility rule
- native objects: policies, sources, assertions, verification history and ontology extensions
- the *shape* of the estate, which is what a walk reveals beyond single facts
- audit records

**Trust boundaries:**

| Boundary | Who is on the outside | Today's control |
| --- | --- | --- |
| HTTP / MCP API | people, machine credentials, agents acting for a caller (ADR-0196) | route roles (ADR-0209), machine `Scope` and `Reach` (ADR-0410), object checks spread across handlers |
| Ingestion | the content of external sources | none yet; AKE8 |
| BPMN verification task | the person completing the task | task assignment (ADR-0045) and completion audit (ADR-0159) |
| Ontology extension | the installation's modelers or administrators | none yet |

## 2. Threats and mitigations

| # | Threat | Mitigation (decided here unless noted) |
| --- | --- | --- |
| T1 | **Reading a hidden object directly** by id through the knowledge API or MCP | The object-authorization interface (§3) is asked for every object. Denied means 404, the same as "no such object" (ADR-0275, ADR-0278) |
| T2 | **Shape inference across a walk:** edge kinds, neighbours, counts and the number of placeholders reveal hidden nodes (ADR-0420 §8) | *Stop* is the only mode. A restricted node is a placeholder that is never passed through. Edges into it show no counts. Placeholders are per response, not stable. **Opaque passage stays withdrawn**; reviving it needs a record of its own |
| T3 | **Inference from aggregates and estimates:** counts, degree statistics, budget refusals | Counts are over visible nodes only. The estimate reads **per-kind** statistics, never per-node ones (ADR-0420 amendment). A refusal says the query is too large, not how much is hidden |
| T4 | **Stale or revoked permission:** a cached decision or a derived index that kept a grant | Decisions are made per request and never cached across requests. Group changes reach live sessions (ADR-0185). The derived traversal index holds no visibility and is filtered on read (ADR-0403 amendment) |
| T5 | **Hypothesized facts presented as verified** | Provenance and verification are set by the server (ADR-0586 §5). Answers always carry both fields, and only a BPMN verification task moves a statement to `verified` (§5) |
| T6 | **Forged provenance:** a payload claims `asserted` by someone else, or `imported` from a source | Provenance is derived from the authenticated principal and the ingestion path only. Payload fields with those names are refused, not ignored |
| T7 | **Prompt injection through ingested or asserted text** (baseline F10) | Literals are data. Answers mark literal text as content with its provenance. Nothing Atlas runs (agent runs, mail, FEEL) reads assertion text as instructions. Agents get the same marking over MCP |
| T8 | **Agent escalation:** an agent verifies, extends the ontology, or acts beyond its caller | An agent acts as its caller, intersected with its credential's `Scope`/`Reach` (ADR-0196, ADR-0410). An agent can only *propose* (`hypothesized`). It can never verify and never extend the ontology |
| T9 | **Self-verification:** the person who proposed or asked for a statement verifies it alone | Separation of duties by default: the verifier may not be the author or the person an agent acted for (§5), like IAE's `excludeRequester` (ADR-0475) |
| T10 | **Ontology extension abuse:** a predicate added to smuggle data or bypass constraints | Extensions are asserted-layer only (ADR-0586). An extension is itself a proposal that a second person verifies (§5). Personal-data predicates must be declared as such (ADR-0586 §7) |
| T11 | **Audit gaps:** reads and walks leave no trace (baseline F3–F5) | Every knowledge read, walk, write and verification is audited (§6) |
| T12 | **Authentication off** opens every object check (baseline F4) | The knowledge engine **does not activate with authentication off**. It is optional (ADR-0403 amendment), so this costs a single-user installation nothing it has today |
| T13 | **Erasure misses copies** in the journal, backups or the derived index | Personal-data payloads are encrypted under the subject's key (ADR-0314). The derived index holds no payloads. The journal format is AKE2's, with this as a requirement |
| T14 | **Volume abuse:** an agent floods the store with proposals | Per-principal write quotas for `hypothesized` statements, with refusals audited |

## 3. The object-authorization interface

The owner decided on 2026-12-08 that AKE6 owns the shared interface "may principal P see object O" (baseline F3). It will be published as an **interface-only pull request before AKE5**, after this record is accepted.

**Shape (proposed, Go):**

```go
// Package objectauth answers whether a principal may act on objects.
// It is the only place the knowledge engine asks, and it fails closed.
package objectauth

type Action uint8 // See, Assert, Propose, Verify, ExtendOntology

type Object struct {
    Kind string // ADR-0586 §1 kind, e.g. "process", "assertion"
    ID   string // canonical identity without the kind prefix
}

type Decision uint8 // Deny (zero value), Allow

type Authorizer interface {
    // Decide answers one action for a batch of objects. out has len(objs).
    // An error means every answer is Deny.
    Decide(ctx context.Context, p *httpapi.Principal, a Action, objs []Object, out []Decision) error
}
```

**Rules:**
1. **Fail closed.**
   - The zero `Decision` is `Deny`.
   - An unknown kind is `Deny`.
   - An error denies the whole batch.
   - No principal means `Deny`.
2. **Batched.** A traversal asks once per frontier, not once per node, so the cost is O(steps × frontier) without N+1 store reads (AKE1S F3).
3. **The owner's rule, never a new one** (ADR-0420). An adapter per kind delegates to the existing rule:

   | Kinds | Existing rule |
   | --- | --- |
   | projects, artifacts, deployments | ADR-0071, ADR-0278 |
   | instances | ADR-0275 |
   | capabilities and value streams | their register's rule |
   | native objects | §4 |

   The baseline gaps are fixed in the adapters, not around them:
   - `definitionReadable` is a permit-all stub (F3)
   - the object-graph route does not call `instanceAccessFor` (F5)
   - the capability readability mismatch (F6)
4. **Machine credentials narrow and never widen.** `Scope` and `Reach` are applied before the owner's rule (ADR-0410).
5. **IAE's PDP can be plugged in behind it.** An installation may add a policy-based check through `authz` (ADR-0475, IAE3). The result is the owner rule **and** the PDP, so a PDP can only take away. `NotApplicable` and `Indeterminate` from the PDP count as Deny only when a policy set for knowledge objects is configured. Without one, the owner rule decides alone. The adapter builds the PDP request, and the interface does not depend on `authz` types.
6. **How a denial is rendered is the caller's job.**
   - An object addressed directly answers 404.
   - An object reached by an edge becomes a `restricted` placeholder, and the walk stops there (§2 T2).

## 4. Visibility of native objects

Native objects reuse ADR-0071's sharing scopes; no new visibility model is introduced:

- **Policies and sources** are artifacts. Each is filed into a project, or left ungrouped with an owner, like a draft, and is visible to those who could see such a draft.
- **An assertion** is visible only if the caller may see **all** of:
  - its container: the project it is filed into, which defaults to the project of its subject when the subject has one, otherwise the author's ungrouped scope
  - its subject
  - its object, when the object is a node
- **Verification history** is visible exactly when its assertion is.
- **Ontology extensions** are visible to every signed-in principal, because the vocabulary is not secret. Statements that use the vocabulary are.

## 5. Who may write, propose, verify and extend

| Action | Who | Rule |
| --- | --- | --- |
| Assert (`asserted`) | a person with `modeler` | must be allowed to write the container (editor, ADR-0071), and see the subject and object |
| Propose (`hypothesized`) | an agent, acting for its caller | the caller's visibility; the statement starts `unverified`; quota applies (T14) |
| Import (`imported`) | the ingestion adapter of a registered source | the source's owner must be allowed to write the container; AKE8 |
| Verify, reject, dispute | a person completing the **built-in verification task** (owner decision on AKE1 §7) | assigned through ADR-0045's candidate users and groups, which are declared per predicate namespace. The verifier must be able to see the statement, and must be neither its author nor the person an agent acted for. Agents are never assigned |
| Extend the ontology | a person with `admin` proposes; a **second** person with `admin` verifies through the same verification task | answers ADR-0586's open question: extensions are reviewed with the mechanism that already exists, so no separate review workflow is needed |

**Self-verification.** ADR-0586 allows self-verification where a predicate's declaration permits it. That permission is itself part of an extension, so a second person has approved it.

## 6. Audit

| Event | Where | Content |
| --- | --- | --- |
| knowledge write (assert, propose, import, supersede) | the native store's journal: these *are* the facts (ADR-0001) | principal, acting-for, provenance, recorded time |
| verification | the BPMN task completion (ADR-0159) and the verification history | task, verifier, outcome |
| ontology extension | the native store's journal and the verification task | as above |
| read and walk, over the API and MCP | security audit log (ADR-0197) | principal, acting-for, query digest, start objects, step count, number of stops, result size. **Not** the returned content |
| refused write, quota hit, payload with forged provenance fields | security audit log | principal and reason |

Reads are audited by digest, so the audit log does not become a second copy of the knowledge. Retention follows the security audit log's.

## 7. Retention and erasure

- **Personal data.** Statements whose predicates are declared as personal data (ADR-0586 §7) are encrypted under the subject's key (ADR-0314). Destroying the key erases them in the journal, in backups and wherever they were derived.
- **Derived index.** It holds structure only, never literal payloads, so erasure does not have to reach it. It is rebuilt after erasure so that edges whose statements became unreadable disappear.
- **Retention.** Retention per kind is a setting. The default keeps policies and verification history.
- **Requirements on AKE2:** the journal format must make key destruction effective without rewriting other subjects' records, and replay after erasure must succeed.

## 8. Tenancy and partitions

- **Tenancy** is not in the first slice. Its seam:
  - the canonical id leaves room for a `<tenant>~` prefix (semantic model §1)
  - the principal gains a tenant
  - `Authorizer.Decide` is the single place that enforces isolation

  Nothing else needs to change.
- **Partitions** (AKE3) inherit the same interface. A walk that crosses partitions asks the authorizer per frontier as on one node. Remote frontiers are its own problem, recorded for AKE3.

## 9. Evidence and follow-ups

**The interface has landed** as `api/objectauth` (`Check`, `Intersect`, `ByKind`). Its tests cover every fail-closed path. Nothing is wired to it yet.

**Cost of one batched decision.** `go test -run '^$' -bench . -count=3 ./api/objectauth/`, measured on an i7-13700H with go1.27.4. The rule stands in for an ADR-0071 scope adapter over in-memory maps, with 100 projects:

| Frontier of 1,000 objects | Time per decision | Allocations |
| --- | --- | --- |
| one kind | 60–65 µs | none |
| two kinds (`ByKind` groups and scatters) | 148–154 µs | 25 (57 KB) |
| two kinds plus a second authorizer (`Intersect`, as with IAE's PDP) | 140–152 µs | 26 (58 KB) |

That is two orders of magnitude below the 22 ms budget. What this does **not** measure is the cost of loading the owners' records for a request: the projects, the instance's project, the task holders. That belongs to the adapters.

**Still open:** per-principal resolution with authentication on, which AKE1S left open. It needs the real adapters, so it is measured in their slice.

- **Code follow-ups.** None of these has a caller until the engine exists: the routes that F5 and F6 name are already behind the operator role or readable by any signed-in identity by design, and `definitionReadable` (F3) admits every signed-in caller on purpose (ADR-0447 §5). So they are built with their first caller in AKE10's first slice, not ahead of it (owner acceptance of AKE6, 2026-12-08):
  - adapters for the existing rules, fixing F3, F5 and F6
  - refusing to activate the knowledge engine with authentication off (F4)
  - the read and walk audit entry

## 10. Decisions accepted

These are recorded in [ADR-0587](../../adr/0587-knowledge-engine-security.md):

1. **One fail-closed, batched object-authorization interface**, owned by AKE6. It delegates to each owner's existing rule, and IAE's PDP can only narrow.
2. **Stop is the only traversal mode.** Opaque passage stays withdrawn. Estimates use per-kind statistics only.
3. **Native objects reuse ADR-0071's scopes.** An assertion needs its container, its subject and its object to be visible.
4. **Write roles:**
   - agents only propose, within quotas
   - verification is a separation-of-duties BPMN task
   - ontology extensions are verified by a second administrator
5. **Every knowledge read and walk is audited by digest.** Writes are audited by the journal itself.
6. **The knowledge engine does not activate with authentication off.**
7. **Erasure is through ADR-0314 keys.** The derived index holds no payloads.
