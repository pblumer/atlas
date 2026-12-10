# ADR-DRAFT: Several applications move as one package set

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-10
- **Deciders:** Atlas maintainers

## Context and problem statement

An application moves between installations as a package
([ADR-0467](0467-application-package-export.md)): `atlas export` and the Console's
*Export application…* write it, `atlas import` and *Import application…* install it. Each takes
exactly one application.

An installation that develops on DEV and integrates on INT moves all of its applications at
once. With ten applications that was ten exports, ten files and ten imports, each with its own
dialog, and every catalogue that sells more than one application was exported with one of them
by convention. Nothing recorded which packages belong together.

Two things are specific to moving several at once:

- **A catalogue is not one application's.** Its products may run on processes of several. In a
  single package, a process the application does not hold travels in `katalog.json` and is
  deployed by the catalogue import; a product whose process is deployed nowhere is warned about.
  Exported with application A, a catalogue bound to A and B carries B's process a second time,
  outside B.
- **An import of one package is not atomic** (ADR-0437), and an import of several is less so.
  What can be refused has to be refused before the first of them is written.

## Decision drivers

- **One file, one command on each side**, in the Console and from a terminal alike.
- **No second package format.** An application in a set is the package it would be alone, so
  everything ADR-0467 decided — the plan, the decisions, the bases, the constants as a
  suggestion — holds for it unchanged.
- **Nothing replaced unasked**, per application, as before.
- **No new way to write a store.** ADR-0467 kept the import on the existing routes, each under
  its own authority.

## Considered options

1. **A set of packages:** a folder per application, each a package, and the shop once beside
   them. The clients install it application by application over the existing routes.
2. **One merged package:** every application's artifacts in one tree with one manifest.
3. **A server route that imports several packages** in one request.
4. **Only a client loop:** the Console and the command export and import one package after
   another, with no format for the whole.

## Decision outcome

Chosen: **option 1.**

### The set

```
atlas-packages.json                         formatVersion, and per application: path, key, name
<folder>/atlas.json, <folder>/…             one application's package (ADR-0467)
katalog.json, fragen.json, antworten.json   the catalogues, once, for all of them
```

- **A folder is named after the application's key**, reduced to what is a file name on every
  system and made unique within the set (`apppkg.Folder`). The key itself stays in the folder's
  `atlas.json`; the folder name carries no meaning an import relies on.
- **The index is checked as data** (`apppkg.ReadSet`): a version this code knows, at least one
  package, every folder directly under the root and named once. A path that leaves the set is
  refused, not followed.
- **The shop is built against all the applications.** A process a product is bound to travels
  in whichever application holds it; only one that none of them holds rides in `katalog.json`.
  A folder carries no shop of its own, and `atlas import` refuses a set whose folder does.
- **Constants travel per application**, the way each surface already carries them: in the
  tree's `constants.json` from the Console (`?constants=true`), in `konstanten.json` beside the
  tree from `atlas export`.

### Writing it

- **`GET /api/v1/applications/packages?application=…&catalog=…&constants=true`** answers the set
  as one gzip tar; `?preview=true` answers what it would hold. Every application needs a
  viewer's access. One the caller may not read refuses the whole set: a set that silently left
  an application out would be imported as if it were complete. A catalogue needs the
  productmanager role and a maintainer's access, through the catalogue export itself, as in a
  single package. Each application is read in its own turn of the run loop, so a turn's cost
  stays one application's however many the set names.
- **The Console** has *Export applications…* on the Modeler's home: the applications the person
  may read, less those the platform manages (ADR-0122), each with a box; the catalogues the
  ticked applications' `needs` offer, each once, ticked while it sells a ticked application; and
  the preview's warnings before a set with catalogues downloads.
- **`atlas export`** takes `--application` more than once, or `--all`, and then writes a set
  into the directory. `--all` leaves out applications the platform manages: every installation
  brings its own. A directory an earlier set was exported into is updated in place, folder by
  folder as a single package is; the folder of an application the set no longer names is
  removed as far as the export wrote it. A directory holding a single package, or anything else,
  is refused before the server is asked for more than the list of applications. Everything is
  read before anything is written.

### Installing it

There is no route for it. Both clients take, per application, exactly the steps a single
package takes, and the shop's once:

1. **The shop's questions are answered first** (`POST /api/v1/catalogs/import/answers` in the
   Console, `apppkg.Resolve` in the command), because an unanswered one refuses the import.
2. **Every application is planned, and what differs is asked, application by application** —
   in the Console one dialog per application that has something to decide, titled with its
   place in the set; at a terminal one question per artifact under the application's name; in a
   pipeline a refusal that names the application and each artifact. Then the catalogues' plan.
3. **Only then is anything written:** the applications in the set's order — source, constants,
   publish — and the catalogues last, since their products are bound to processes the publishes
   deployed.

`--overwrite`, `--keep`, `--adopt`, `--omit` and `--map` apply to every application of the set:
a ref names one artifact, and artifact ids are the server's, not an application's.

The Console cuts each folder out of the file and sends it as an archive of its own, so the
source import route reads what it always read.

### Consequences

- **Positive:**
  - All applications of an installation, and the shop that sells them, move as one file with
    one export and one import.
  - A catalogue bound to several applications is exported once, and none of their processes is
    carried twice or warned about.
  - An application in a set is a package: a folder can be imported alone with `atlas import`,
    and a set is reviewable in git folder by folder.
  - A set refused for an undecided artifact, an unanswered question or a malformed index leaves
    the target as it was.
- **Negative / trade-offs accepted:**
  - **Not atomic across applications.** If the third application's import is refused by the
    server after the plans — a draft edited in between, a publish that does not compile — the
    first two stay imported. The command says how many went in; running the set again
    completes it, because each step is idempotent.
  - **A plan can be stale by the time its application is written**, when an earlier
    application of the same set changed what it compares with (a decision model both carry).
    The server takes the decisions again where it writes, so the worst case is a refusal, never
    an unasked replacement.
  - **One dialog per application** rather than one for the set. An installation moving twenty
    changed applications answers up to twenty dialogs; unchanged, behind and ahead artifacts ask
    nothing, so a routine promotion asks about what both sides moved.
  - **The Console publishes the applications of a set only when the set brings a shop**, as it
    does for a single package; `atlas import` publishes whatever the import changed. The two
    surfaces differed before this record and still do.
  - **The whole set is read into the browser** to be cut into folders. The route's body budget
    for one application bounds each upload, not the file.
- **Follow-ups / risks to watch:**
  - A hub release is a single package; a set is not published to the atlas hub.
  - If sets grow large, the Console's import could stream folders instead of holding the file.

## Scale-out readiness

The set is design-time transport and owns no state. The export reads design-time stores through
the run loop, one application per turn, and the catalogue export it already used; it introduces
no host-local singleton, no partition routing and no cross-partition access. The import adds no
route: it is the existing source, constants, publish and catalogue routes called in order, each
already idempotent, so a multi-node deployment routes them as it routes a single package's. The
migration seam is unchanged from ADR-0467: design-time stores become a replicated service
behind the same routes.

## Pros and cons of the options

### A set of packages
- Good: reuses the package, its plan and its routes; a folder is importable alone.
- Bad: a second manifest, and the clients carry the order of the steps.

### One merged package
- Good: one manifest, one source import.
- Bad: an artifact would have to say which application it belongs to, which the source tree's
  format has no place for; the bases, kept per application, could not tell the applications
  apart; and a merged tree could not be imported as the single packages it came from.

### A server route that imports several packages
- Good: one request, and the server could check everything before it writes.
- Bad: ADR-0437 and ADR-0467 both set this aside for one package, and the reasons are stronger
  for several: it would call the publish and the catalogue import from inside another handler,
  past the role each route demands, and promise an atomicity a deployment in the event log does
  not have.

### Only a client loop
- Good: no format at all.
- Bad: it leaves ten files, nothing that says they belong together, and the catalogue question
  unanswered — each export would still build the shop against one application.

## Links

- [ADR-0467](0467-application-package-export.md): the package, its plan and decisions, which a
  set's applications keep unchanged.
- [ADR-0437](0437-a-package-is-imported-from-the-command-line.md): `atlas import`, and why an
  import is the routes in order.
- [ADR-0134](0134-git-backed-applications.md): the source tree and the portable key.
- [ADR-0122](0122-protected-system-project-and-bootstrap-deployment.md): applications the platform manages, which `--all` and the
  Console's list leave out.
