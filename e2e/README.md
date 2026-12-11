# Browser end-to-end tests

These tests drive the web UI in a real headless browser (Playwright + Chromium). They
exist because parts of the UI — notably the Design-view **token simulation**
(`api/web/token-simulation.js`) — are plain browser JS running on the vendored bpmn-js, and
their behaviour can only be verified with a DOM and real event/animation timing. The Go
suite can't reach them.

The harness loads the repo's **real** production assets: `server.mjs` serves `../api/web` at
the root, so `harness.html` pulls in the same `bpmn-modeler.js` bundle and
`token-simulation.js` the app ships. Only `harness.html` and `model.bpmn` are test-only —
they live here rather than in `api/web` on purpose, because `api/web` is `go:embed`'d into
the binary and must not carry test fixtures.

## Run locally

```bash
cd e2e
npm ci                                   # first time
npx playwright install chromium          # first time (downloads the browser)
npm test
```

`npm test` starts the static server itself (via the Playwright `webServer` config) and tears
it down afterwards. Use `npx playwright test --headed` to watch it, or
`npx playwright show-trace test-results/**/trace.zip` after a failure.

## What's covered

- **`agent-runs.spec.mjs`** ([ADR-0566](../docs/adr/0566-agent-run-record.md)):
  the instance replay's Agent tab lists an agent's calls to a model with what they add up to;
  a call shows its model, its tokens and how many came from the cache, the tools it called and
  its texts, folded until opened; what a tool returned follows the call that asked for it; a
  reached bound is marked and texts that are gone are said to be gone; and an instance that
  asked no model says so.
- **`agent-modeler.spec.mjs`** also covers the agent's bounds and answer fields
  ([ADR-0567](../docs/adr/0567-agent-transcript-and-answer.md)):
  a model carrying them comes back out of the Modeler as it went in, which is the round trip
  bpmn-js breaks for an extension element its moddle has no type for; a container shows its
  bounds, editing one keeps the others and clearing one removes the attribute; answer fields
  are shown and edited on a container and on an ai task, and offered on no other task.
  And an MCP task ([ADR-0568](../docs/adr/0568-mcp-worker.md)): it survives being
  opened and saved, shows the fields the compiler reads, suggests only MCP Workers, and inside
  an agent-driven container is one of the agent's tools with its declared parameter.
- **`decision-peek.spec.mjs`** ([ADR-0556](../docs/adr/0556-decision-peek.md)):
  the Implement view marks a business rule task that calls a decision, and only there; the mark
  opens the decision over the diagram without saving or leaving it, on the model the task's
  binding resolves to (the server's answer, named with its version), with the called decision
  ringed and its logic shown; a requirement chip, a click on a node and Enter on a focused node
  walk the graph; the stored model is one switch away and read only then; a version that is not
  deployed is said with the versions that are; the editor button warns when the stored model
  it opens differs from the version shown; a decision that exists only as a deployment is
  stored unchanged under its model name and its application, never over a taken name, and can
  then be opened; a deployed version on screen asks for that
  definition's resolution; a decision the server does not hold is said, not drawn; and "Open in
  the decision editor" leaves through the panel's door, with the way back.
- **`environment-values.spec.mjs`**
  ([ADR-0582](../docs/adr/0582-environment-values-conditional-start.md)):
  Operations → Diagnostics → Environment values lists the environment values with who set them and every conditional start
  with its condition, whether it is met or not evaluated yet, and a link to the last instance
  it started; an operator sets a value typed as JSON (a plain word goes as text) and is told
  how many instances it started, and removes one; a user without the operator role sees the
  values and the reason, not a form. An operator who is not an administrator reaches the page
  from Operations → Diagnostics, a user is not offered it, and Admin → Engine no longer carries it.
- **`mi-history.spec.mjs`** ([OHS1](../docs/planning/operations-history-at-scale-program.md)):
  Operations instance replay groups the iterations of one multi-instance body by
  default, expands them on demand and still selects an exact iteration. The grouping
  uses persisted parent-token lineage so repeated bodies and orphaned rounds are not
  accidentally merged. A small instance keeps this classic replay and opens the
  Multi-Instance Explorer from the grouped row. The token row under the diagram names a
  multi-instance activity holding several tokens once, with its count, instead of one chip
  per iteration.
- **`mi-subprocess-replay.spec.mjs`** ([ADR-0517](../docs/adr/0517-scalable-instance-replay.md)):
  a parallel multi-instance subprocess in the classic replay. The token row names the
  subprocess and each inner element its iterations share once, with its count. The instance
  history nests the iterations under the subprocess and each iteration's steps under it, by the
  timeline's `inIteration`, in tree order rather than the interleaved log order; the playhead
  on a folded step marks the outermost row holding it.
- **`mi-explorer.spec.mjs`** ([OHS2](../docs/planning/operations-history-at-scale-program.md),
  [ADR-0517](../docs/adr/0517-scalable-instance-replay.md)): an instance with 50,000
  iterations opens without requesting `/timeline`, shows its loop as one collapsed group
  with the server's counts, and the explorer pages iterations (never more than one page
  of rows in the DOM), jumps to iteration 37,421 by asking the server for that position,
  sends state and incident filters to the server, supports keyboard selection, retries a
  failed page and stays within a narrow screen. The bounded view lists the instance's own steps
  from the outline route around the collapsed loop, and says so when no outline is available. One
  iteration's steps replay on the diagram (visited and active markers, previous/next, play to the end,
  a second page of steps, a fresh start for another iteration) and an unavailable replay window is
  explained. Each step shows the iteration's variables as they stood then, read once per step position,
  and a failed read is shown as an error at its step. The harness computes each page from the
  iteration number, as the server's index does, instead of holding 50,000 rows.

  The line where the replay switches to the bounded view is the server's
  (`fullReplayMaxIterations` in `/api/v1/info`): a lowered line sends a 300-iteration
  instance to the bounded view, zero sends every multi-instance instance there, and an
  answer above the 500 ceiling is held to it.
- **`migration-wiring.spec.mjs`** (ADR-0162): where the Operations surfaces open the
  batch migration, against the real console and a mocked server — the ⋯ menu of a process
  row (also after the list is redrawn), the live view's *Migrate instances…* button for the
  version on screen, and the *Migrate…* button beside each older version the live view's
  heading lists as still running instances, which opens the dialog with that version as the
  source and the newest as the target, uses the per-version counts the heading already holds,
  re-reads them after the migration, and keeps working after the list is redrawn. Counts that
  could not be read are left out rather than shown as none, and a process with a single
  version offers no migration at all.

- **`long-values-tables.spec.mjs`**: a value that is one unbroken line — a Graph delta
  link — keeps every list it appears in inside its box: the replay's Variables tab (closed,
  the preview is cut and the type column stays in view; opened, the line scrolls inside the
  structure's box), a decision's evaluations (input and result in full, the way to "How this
  was decided" in view), a buffered message and the event log. Each test fails without the
  fix.

- **`long-values.spec.mjs`**: a variable value longer than its place in Operations — a
  whole CSV upload in one string, a list of every record read — is shown as its beginning
  and its size and opened whole in one value window that copies and saves it. Covered on
  the overview card (one line, no value in the markup, at most five values with the
  declared searchable ones first, the rest behind "+ N more" across the poll), in the
  single-instance view and in the replay's Variables tab. The harness cuts values the way
  `?values=preview` does, so the spec also holds that the overview asks for previews, that
  opening a cut value reads the instance whole by its key, and that the single-instance
  view copies whole values. A variable that names a document
  (ADR-0543) is a download link on the card, in the
  single view and in the replay. `tasks-logo-upload.spec.mjs` holds that a file field
  without a catalogue uploads its file as a document first and completes with the
  reference under its own key, and that a failed upload leaves the task open.

- **`building-blocks.spec.mjs`**
  ([ADR-0515](../docs/adr/0515-service-reporting-and-customer-views.md)):
  the catalogue app's Building blocks page offers the sources the server names, shows each wiki
  page with the products using it, turns an unused page into a draft product bound to it, says
  when no source is configured, and writes product ids as product ids are written.

- **`shop-reports.spec.mjs`**
  ([ADR-0515](../docs/adr/0515-service-reporting-and-customer-views.md)):
  the shop draws a My team tab only for a line manager and an Organisation tab only for a customer
  responsible; each reads its report, names the people with what they hold and their positions,
  says that every reading is recorded, and asks for and exports a chosen period.

- **`delivery-report.spec.mjs`** and **`service-level-body.spec.mjs`**
  ([ADR-0515](../docs/adr/0515-service-reporting-and-customer-views.md)):
  the product manager's Delivery and SLA card draws four tiles and a row per product from the
  delivery report, fills the period the server chose, asks for and exports a chosen period, and
  says when the report cannot be read; the product editor sends no service level for empty boxes,
  a typed one as typed (a half-filled one for the publish to refuse), and keeps names in languages
  the catalogue does not declare.

- **`blueprint-marketplace.spec.mjs`** ([ADR-0499](../docs/adr/0499-blueprint-registry-and-distribution.md)):
  the atlas hub Console displays only an operator-pinned signed index, safely escapes remote text,
  previews the application's included product catalogues and their offered products,
  performs no write on preview or cancellation, sends the reviewed `If-Match` digest
  on download, and installs the application through the server's hub import — dry run
  first, then the import, both carrying the previewed digest and no package bytes, so the
  server records where the application came from (ADR-0499 amendment g); mismatched digests
  and an absent registry fail closed. An installed release is marked in the listing with its
  version and status, and its preview lists each component as the server holds it, the
  missing ones marked (amendment h).

- **`application-delete.spec.mjs`**
  ([ADR-0468](../docs/adr/0468-deleting-an-application-with-its-contents.md)):
  the application delete dialog against previews of its own — the default keeps the contents and
  reads no preview; deleting everything lists what goes (the running instances it cancels
  included) and what outside the application stops working, and is armed only once the
  application's name is typed; a refusal in the preview, or a caller who may not cancel
  instances, keeps it disarmed; Escape cancels.
- **`modeler-home-applications.spec.mjs`**, **`application-deployments-processes.spec.mjs`** and
  **`application-deployments-frozen.spec.mjs`**
  ([ADR-0541](../docs/adr/0541-the-application-holds-its-deployments.md)):
  the Modeler home is one folding table of applications with no deployed list of its own, and
  its *Deployed* column counts each application's processes and paused ones and opens its
  Deployments tab; that tab lists one row per process with the older versions folded under it,
  pauses, resumes and deletes from the row's menu, marks a definition frozen on a decision version,
  and has a counterpart under *Not assigned*. `live-process-heading.spec.mjs` covers the pause
  switch in the Operations live view.
- **`appearance.spec.mjs`**
  ([ADR-0507](../docs/adr/0507-ui-appearance-modes.md)):
  the light, dark and system appearance, a display preference kept with the account and
  mirrored in the browser — nothing stored keeps today's light console even on a dark
  system; a dark choice is on the document before the body is parsed; `system` follows the
  operating system live while an explicit choice ignores it; an invalid value, a mirror that
  is not a record, or unreadable storage stays light without an error; a cached brand colour
  stays the brand, with a soft tint derived for the dark surface; five brand colours read
  as text at 4.5:1 on the dark surface and on their soft tint, and as the brand itself in
  light. The switch beside the favourites is there signed in or not, turns the console at
  once, sends the whole record back with only the appearance changed, keeps the choice in
  the browser without an account, and makes an explicit choice out of `system`; a choice
  from another device arrives with the account's record; the sign-in screen is drawn from
  the mirror, and signing in applies the account's appearance before the first screen. In
  the Modeler, against `appearance-harness.html`: light draws exactly bpmn-js's own colours;
  dark draws every shape of a diagram carrying most of what bpmn-js draws dark, with label,
  outline and arrow above WCAG's 4.5:1 and 3:1; the bpmn.io watermark stays visible as
  drawn; a switch re-colours an open diagram without importing it again; the exported
  picture stays light and the model carries no colour; the code-editor and JSON tokens are
  readable in both palettes; and the DMN requirements graph is drawn from the same palette.
  The cockpit skin (ADR-0509) is drawn from the record before the body is parsed, and the
  switch takes it back to light; the Display screen offers it (`display-settings.spec.mjs`).
- **`capabilities.spec.mjs`** ([ADR-0305](../docs/adr/0305-business-capabilities-and-value-streams.md),
  roadmap B8): the business-architecture screens against a stubbed API — the landing view
  is the gap report, one card per finding kind in the server's order, each sentence composed
  from the finding's coordinates in the catalogue's words and never the report's English
  detail; the capability list is the shared table, with the unrealized backlog, the due
  confirmations and a tag as filters; a capability's page reads its measurement over the
  window picked and sends a confirmation with who was asked and what was found; a value
  stream flags a stage naming a capability the map does not have; and English is the same
  screen in other words.
- **`diagram-shortcuts.spec.mjs`** ([ADR-0460](../docs/adr/0460-diagram-shortcuts.md)):
  favourite and recent diagrams against a stubbed API — a star in a list sends one diagram and
  adopts the list the server answers, the top-bar menu lists it and stays open when a star
  inside it is pressed, opening a canvas reports a visit by the id its route names (by
  deployment key for a deployed version, and not at all for a route that opens nothing
  stored), every diagram row of an application's list — process, decision reference and
  decision draft — carries its star beside a working link, and with nobody signed in neither
  the stars nor the menu are drawn.
- **`feel-assistant.spec.mjs`** ([ADR-0445](../docs/adr/0445-feel-assistant.md)):
  the **FEEL assistant** against a stubbed API — Ctrl+Shift+E opens and closes it from anywhere;
  a message sends the whole conversation, the model's earlier turn as the reply it came with and
  what the editor holds now, and the checked proposal lands in the editor with the engine's verdict;
  a failed request leaves the message where it was typed; invalid test variables are refused
  before anything is sent; Copy, the history and the favourites survive closing and reloading;
  the mini spark on a FEEL field opens it on that field and Apply writes back through the field's
  change event, keeping an fx field's `=`; a focused dmn-js output cell gets a spark and Apply types
  into it, while an input cell (a unary test) is not written to; and without an AI Worker the chat
  is absent and the rest still works.
- **`heatmap-overlay.spec.mjs`** ([ADR-0496](../docs/adr/0496-operations-heatmap.md)):
  the heatmap over the Operations live view, against a stubbed API — Live stays the default and
  shades nothing; Runs glows under shapes and arrows alike and draws the branch nobody took
  dashed with a zero, in both styles; Outline draws the same values as the five shaded strokes;
  the time modes read the statistics endpoint, a period asks it with `from=`, and the panel ranks
  the tasks by what the diagram shows; picking one instance goes back to Live; and the choice
  survives a reload.
- **`history-purge.spec.mjs`** ([ADR-0486](../docs/adr/0486-operator-history-purge-and-compaction.md)):
  deleting a process's finished instances and the storage card's reclaim section against a
  stubbed API — the preview counts every version with one cut-off and writes nothing, and says
  that deleting frees no disk until the WAL is compacted and that the Finished column does not go
  down; only the process id typed exactly arms the delete; the batches run newest version first,
  each repeating the cut-off and passing the cursor, until nothing remains; a server that switched
  the purge off keeps it disarmed; a failure part-way says how many already went; a purge can be
  stopped between two batches and cannot be closed while one runs; and the card reads the
  checkpoints without verifying them, says when compaction is off, asks before compacting once,
  and reports what the pass removed.
- **`instance-samples.spec.mjs`** ([ADR-0145](../docs/adr/0145-developer-view-for-code-fields.md),
  amended): the **live values** the Developer View and the Variables panel show, against a
  mock API — the picker lists the newest instances of every version of the process, running
  ones first, at one page request per version and once per session until a forced reload; a
  version that cannot be read leaves the others offered; a search asks every version, a hit
  from a content search is read whole by its key before its values are shown, an
  instance-key hit needs no second read, an archived hit is skipped, and a search the server
  or the picker cut short says so; a failed search is an error rather than "no match"; and a
  dotted name such as `application.TENANT_ID` is read as a path into its JSON variable.
  `dev-view.spec.mjs` drives the search field itself: Enter searches, a pick stays inside the
  search, a search that finds nothing or fails keeps the instance on screen, and emptying the
  field returns to the recent instances.
- **`mail-view.spec.mjs`** ([ADR-0489](../docs/adr/0489-mail-html-view.md)):
  the **E-mail view** form component, on the real vendored viewer (`mail-view-harness.html`)
  and in the form editor — the envelope is text, never markup; the HTML is in an
  `<iframe sandbox="allow-popups allow-popups-to-escape-sandbox">` whose own policy blocks
  remote images (no request reaches the image host) until *Bilder laden*, which loads them;
  a script the server might have missed does not run; the text version is a tab away;
  submitting the form never carries the mail; a mail without HTML, without content or
  without a value says so; the view speaks the page's `atlasLocale` and reads a group's
  path; and in the editor the view is in the palette, and its Label and Variable entries
  edit what is saved. `mail-template.spec.mjs` covers the Modeler's *Include the text and
  the HTML* on Read message and its removal when a get becomes a list.
- **`mail-template.spec.mjs`** ([ADR-0487](../docs/adr/0487-mail-templates.md)):
  **mail templates** in the Modeler, on `mail-html-harness.html` with a mock renderer behind
  `POST /api/v1/feel/template` — the **Placeholders** select writes `templating="true"` and turns
  the subject and bodies into template fields that colour their `{{ }}` tags; F2 opens a body
  with a **Preview** that renders it with the sample variables, again on every edit, points out
  a placeholder that rendered as nothing and sends `html: false`; an HTML template is previewed
  in an `<iframe sandbox="">` with its values escaped and `html: true`; a template that does not
  compile shows its line and column and dims the last rendering; an HTML body without
  placeholders previews itself without a request; and an operation that sends no text drops
  the switch from the XML.
- **`token-simulation.spec.mjs`** — message semantics across two pools (ADR-0101): a thrown
  message **delivers to a waiting catch** (both pools complete), a message with **nothing
  waiting is not buffered** (the later catch still parks), and a parked catch **still fires
  manually** (the ⚡ / `step()` path).
- **`terminate.spec.mjs`** ([ADR-0116](../docs/adr/0116-terminate-end-events.md)): a
  terminate end **ends its enclosing scope** — inside a subprocess it takes the message
  catch waiting beside it along and completes the subprocess, so the outer token continues
  while a branch outside the subprocess keeps waiting; at the process level it leaves no
  token behind.
- **`playground.spec.mjs`** ([ADR-0215](../docs/adr/0215-modeler-playground.md)):
  the **Playground tab** — a mode rather than a level of detail, so it takes the control
  strip and a side panel and gives the properties panel's width back to the diagram;
  starting a sandbox sends the diagram *on screen* rather than a stored copy; a job waiting
  for a person becomes a Complete button, and completing it repaints the run onto the canvas
  with the runtime view's own markers; malformed start variables are reported instead of
  posted; editing the diagram says the run no longer matches it, and so do an applied XML source and
  an auto-layout, which replace the canvas by an import and have the run painted back onto it, while a
  refused source that the editor puts back is not reported as a change; and leaving the editor
  releases the server-side sandbox rather than leaving it to its TTL.

  And the **batch half**: the pool setup is read off the diagram (a row per task the
  author drew) and travels with the sandbox as a stub policy; a run is started, polled
  until it stops, and *stops being polled* once it has; the report ranks bottlenecks by
  queueing time and draws the run over simulated time; the heat map shades both shapes
  and sequence flows and names the paths the data never reached — resolving a flow the
  server named by its two ends against the client's own registry; a CSV dataset is
  uploaded as a file rather than parsed in the browser (the one call that cannot go
  through the `api()` helper, so the harness intercepts `fetch` to see it); a dataset
  is **described** rather than listed — a field's kind decides which parameters it
  shows, the preview is asked for before the run, and what travels is the twenty-line
  description rather than five hundred rows built in the browser; the mode lays the
  editor out in three columns and a strip, with the strip absent until there are cases
  to put in it and the cases read a page at a time from the server rather than held in
  the browser; the **overlay switcher** shades the diagram by one measure at a time,
  changing the badges with it, keeping the flows out of the three measures an edge has
  no value for, and leaving a zero alone except where zero means "never reached"; a
  **results row opens its case** on the diagram, numbered in the order it went through
  and standing where an unfinished one stopped, with the strip naming it and the way
  back putting the run back; the **timing draws the stream it describes** before the
  run — from the server, so the picture is the planner's own arithmetic — redrawing on
  the count, the mode and the calendar alike, saying so rather than drawing a line for
  a sequential plan or a CSV whose size the browser does not know, and doing it without
  a render, so the box being typed in keeps its caret; the report's **numbers carry
  their own magnitude**, with the four duration tiles on one scale, waiting scaled to
  the worst element, utilisation to a full hundred, and each case's duration to the
  slowest on its page; the run is **broken down by the outcome each case reached**,
  ordered by size, keeping the row of an end event nothing reached and marking it as
  such — and offering each outcome *once*, which is the regression guard for a
  registry scan that used to see an element's external label as a second copy of it;
  the setup is **three numbered steps that say where they stand** — each readout
  following its boxes as they are typed in without moving the caret out of them,
  naming a dataset the run cannot use by the generator's own rules, distinguishing
  "not filled in" from "wrong", and disabling Run while the first two are unsatisfied;
  the strip **counts what is worth looking at over the whole run** beside the page
  it is showing — distinct cases rather than a sum over the rules, a floor when the
  server's sample of a rule's offenders was cut, and incidents counted as incidents
  rather than as cases; and stopping a batch leaves what it did readable.

  And the **scenario half**: the checkboxes an author ticks become the expectations a
  build exits on, resolved against the run that happened rather than the dataset in
  the box; a failed check is marked and the verdict is a badge before it is a table;
  a saved scenario is offered before a sandbox exists and *replaces* it when opened,
  because the stub policy travels with it; saving one stores the three requests
  themselves, seed included, so re-running it gives the same figures; a run is set
  beside the stored baseline with only what moved shown, and only where moving has a
  direction; a failing run cannot be kept as the baseline; a described dataset *is*
  saved as a scenario, which is what a CSV-driven run cannot do and what it says
  instead; and a **per-case rule** is written against the diagram (its end events are
  offered off the canvas, the way the pool rows are), travels in the same body the
  run-wide bounds do, comes back as a held/broke-it split rather than one number, and
  marks the offending rows in the results strip. Drives the real `mountEditor` and `playground.js`
  against a mock Playground API.
- **`gateways.spec.mjs`** (ADR-0096): the **exclusive** gateway pauses for a choice and routes
  down the picked branch (and **auto-decide** runs it hands-free); the **parallel** gateway
  forks both branches and the join merges to one completion; the **inclusive** gateway
  activates a chosen subset and the OR-join converges to one completion; the **OR-join by the
  path rule** (ADR-0572) fires for a token that can also reach an occupied flow, and waits for a
  **boundary event** that leads only to its empty flow.
- **`multi-instance.spec.mjs`** (ADR-0097 / ADR-0100): a modelled **loop cardinality** drives
  the instance count and ticks down; a **data-driven** activity falls back to the
  toolbar-configurable default.
- **`backup.spec.mjs`** (ADR-0107 / ADR-0109): the **Console → Administration → Backup** view — the nav entry
  opens it, both the design-time backup and the whole-instance **full snapshot** expose their
  `.tar.gz` download links and restore controls, and each restore flow validates an empty
  selection, then reports the file count and restart note on a (mocked) successful upload.
  Drives the real app shell against a mocked `/api/v1` (backup/restore hit the Go API, which
  the static harness doesn't run).
- **`call-activity-replay.spec.mjs`** (ADR-0076, ADR-0245): the
  **call-activity drill-down** in the Operations instance replay — a call activity whose
  timeline step carries a `childInstanceKey` carries an always-visible badge (click → the
  child's replay, same window) and a "Called process" link in its Details panel, and a
  **double-click on its "+" marker** goes to the same place; a call activity that started no
  child falls back to the called process, and a double-click anywhere else on the shape
  navigates nowhere. Drives the real `mountInstanceReplay` against a mock `api`.
- **`call-activity-live.spec.mjs`** (ADR-0245): the same gesture in
  the Operations **live** view, where what it means depends on what is in view — with one
  instance selected the "+" opens the **child instance** this caller started (on its own live
  view), under "All instances" the called process's live view. The hover cue names the callee
  before the pointer is near the marker. Drives the real `mountLive` against a mock `api`.
- **`tasks-call-activity.spec.mjs`** (ADR-0246): the same
  gesture in the **Tasks app's Process tab**, where it must *not* navigate — the diagram
  sits beside a form somebody is filling in, and Operations is a role the assignee may not
  hold. The "+" descends into the child instance in place (the task detail stays on screen
  and the hash does not change), the variables under the diagram follow the descent, the
  back control returns to the caller with its "you are here" marker restored, and a call
  activity no token has reached says so instead of doing nothing. Drives the real app
  shell against a mocked `/api/v1`.
- **`call-activity-modeler.spec.mjs`** (ADR-0076, ADR-0245): the
  **Process ID picker + create-new** in the Modeler's call-activity Implement panel — selecting
  the call activity offers a datalist of existing callees (deployed processes and drafts), and
  "＋ Create new process" saves the caller, POSTs a starter draft keyed by the entered id, and
  navigates to it — plus the **drill-down**: the hover cue, the "+" double-click (the callee's
  draft where one holds the id, else its newest deployed version), the panel's Open button, the
  save-first / confirm-first guard on the caller's unsaved edits (and neither on an untouched
  diagram), and the double-click on the shape *body* still being bpmn-js's rename. Drives the
  real `mountEditor` against a mock `api`.
- **`standard-loop-modeler.spec.mjs`** (ADR-0133): the **Loop section** in the Modeler's
  Implement panel — the panel reads the ↻ standard loop an imported activity carries,
  choosing a mode draws (or clears) the marker on the shape and exports the matching
  `<standardLoopCharacteristics>`, and switching to a multi-instance replaces one marker
  with the other. This is the icon-and-property sync check: both directions, in a real
  browser, against the vendored bpmn-js.
- **`field-info.spec.mjs`** (ADR-0289): the **info button beside every field that configures a
  Worker** (`api/web/fieldhelp.js`) — it opens the field's note and Escape closes it, the
  caption still names the field's own control, a Jira Worker's endpoint and credential say
  what goes in them, and every field — of every Worker Type and operation in the Modeler's
  Implement panel, and of the Console's Worker dialog for every Worker Type it can create —
  has a note that German does not show in English words.
- **`worker-fields-modeler.spec.mjs`** (ADR-0067): a **Worker task's extension carries only
  what its operation uses** — choosing Teams Phone writes no `accountType` for the Resolve
  users it starts on, switching an operation drops the previous one's fields and writes the
  select the new one shows, and the next edit clears a value an earlier Modeler left hidden.
  Entra's inline attributes and attributes variable, two alternatives that hide each other,
  are both kept, and so are CSV's columns, one attribute the catalog describes twice (names,
  or name:width) with one description always hidden. Assertions are on the exported XML,
  because a hidden attribute is what the compiler refuses and the panel cannot show.
- **`googlecontacts-modeler.spec.mjs`** (ADR-0476): the **Google
  Contacts Worker Type in the Implement panel** — choosing it starts on Find contacts and
  shows the query, custom field, label and bound a find takes; switching a find to an update
  drops what only a find takes; a delete offers and writes no result variable; and a
  contact given by a variable hides the inline values and keeps the variable across an
  unrelated edit. Assertions are on the exported XML, which is what the compiler checks.
- **`carddav-modeler.spec.mjs`** (ADR-0490): the **CardDAV Worker Type
  in the Implement panel**, held to the same four checks as Google Contacts — choosing it
  starts on Find contacts and shows the query, custom field, group and bound a find takes;
  switching a find to an update drops what only a find takes; a delete offers and writes
  no result variable; and a contact given by a variable hides the inline values and keeps
  the variable across an unrelated edit. Assertions are on the exported XML.
- **`wikiwikibangbang-modeler.spec.mjs`** (ADR-0498): the
  **wikiwikibangbang Worker Type in the Implement panel** — choosing it starts on Create
  item and shows the space, type, title, parent, properties, matching field and body a
  create takes; switching a create to a transition drops what only a create takes; a query
  shows its bound and keeps its result variable; and properties given by a variable hide
  the inline values and keep the variable across an unrelated edit. Assertions are on the
  exported XML.
- **`documentation-modeler.spec.mjs`** (ADR-0025): the **Documentation** property — every
  element (task, gateway, event, sequence flow, data object) shows the `<bpmn:documentation>`
  its model carries and writes an edit back onto that element, blanking it drops the child
  entirely, and the edit is undoable; the process (nothing selected), a pool *and* the process
  it executes, a black-box pool and the collaboration each take their own. Assertions are on
  the exported XML, because passthrough is the whole contract.
- **`activity-flow-modeler.spec.mjs`** ([ADR-0574](../docs/adr/0574-activity-conditional-flows.md)):
  the **condition and the default of a sequence flow that leaves an activity**. Such a flow
  offers the Condition (FEEL) field once its activity has more than one outgoing flow, and a
  typed condition lands as a `<bpmn:conditionExpression>` on that flow, with the label mirroring
  it and the canvas drawing the conditional marker; a condition the model carries is shown and
  can be cleared; an activity's only plain flow, and a flow leaving an event, offer nothing; a
  lone flow that already carries a condition can be read and cleared; the default flow says
  what it is and takes no condition, and the replace menu's "Default flow" moves the default
  with the panel following; a second outgoing flow brings the field to the first. The gateway
  texts are pinned beside it (exclusive: the first branch; inclusive: every branch), and the
  Design tab points to Implement only for an activity flow that carries a condition.
- **`adhoc-sequential.spec.mjs`** (ADR-0578): the **order of a
  sequential ad-hoc subprocess**. In the Modeler: a parallel ad-hoc subprocess carries no
  numbers; choosing *one after the other* writes `ordering="Sequential"`, numbers the entry
  activities in the order of the file (which the harness makes differ from the order in the
  diagram), lists them in the panel and no longer offers "cancel the rest or let it finish";
  switching back removes attribute and numbers. An entry activity's *Position* moves it in
  the exported XML among the places the entries hold, the other elements stay where they
  were written, and each move is one undo step. An activity a flow leads to has no position,
  and drawing a flow to an entry takes its number away. In the instance view the same
  numbers carry a state read from the instance's timeline: done, running and pending while
  the subprocess runs, skipped for a turn that never started because the subprocess ended
  first, and no state for an instance that has not reached it.
- **`start-gateway-modeler.spec.mjs`** (ADR-0576): the
  **event-based gateway that starts the process**. A gateway without an incoming flow at the
  process level offers the setting *Starts the process*, one inside the flow does not; ticking
  it writes `instantiate="true"`, unticking removes the attribute, and the gateway's text says
  which of the two it is. The events behind a starting gateway read as starts: the message
  text says every message of the name creates an instance, and the timer offers the cycle a
  catch does not. The "atlas does not run this" badge is absent from the accepted form and
  present on a marked gateway with an incoming flow (where the panel lets the mark be taken
  off) and on each of two starting gateways. A gateway that starts the process also offers
  *Wait for every message* (ADR-0577):
  ticking it writes `eventGatewayType="Parallel"`, the gateway and the message behind it say
  what they have become, unticking removes the attribute, and the Parallel type on a gateway
  inside the flow is badged and can be taken off there.
- **`markdown.spec.mjs`** ([ADR-0250](../docs/adr/0250-documentation-is-markdown.md)):
  the **documentation Markdown renderer** (`api/web/markdown.js`). Two claims, both of
  which need a browser. That prose written before the renderer existed still reads the way
  its author left it — paragraphs, line breaks, a variable name that is not italics. And
  that the output is safe to hand to `innerHTML`: the harness inserts it into the live DOM
  and the spec asks the parser what was built, so raw HTML in a documentation text is text,
  a `javascript:` or `data:` destination loses its href and keeps its words, and nothing
  the payloads try to run ever runs.
- **`tasks-documentation.spec.mjs`** (ADR-0025 amended): a user task's documentation in the
  **Tasks app** — the detail pane leads with the modeler's instruction (above the metadata
  rows and the form), renders the author's Markdown as structure (a checklist arrives as a
  list, and the modeler's own heading is not dressed as the block's label), keeps prose
  written before Markdown reading the way it was written, and shows no block at all for a
  task whose element carries none. Drives the real app shell against a mocked `/api/v1`.
- **`ops-documentation.spec.mjs`** (ADR-0025 amended): element documentation in the
  **Operations instance replay** — the Details tab shows what the modeler wrote about the
  selected element (paragraph breaks intact, Markdown rendered as structure), the
  process's own when nothing is selected, nothing at all for an undocumented element,
  and — for a branch this instance never took — the element's identity plus its
  documentation instead of the old silent fallback to the process panel. Reads it off the
  rendered model; no server call involved.
- **`variables-refs.spec.mjs`** (ADR-0314): what an id in the **Operations instance
  replay**'s Variables tab stands for (`api/web/varrefs.js`), against a mock `api`. A
  principal id is named beside its unchanged value, and the copy button still copies the
  id. Hovering or focusing a chip opens a card naming the kind, the id and that the name
  is today's. A user id no enabled account answers to is marked *no account*, with
  deleted and disabled both named; a group nobody lists is *no group*, and only deleted
  is named, since a group cannot be disabled. A process links to its newest deployment's live view and a
  product or position to the product in its home catalogue
  (`#/catalog/c/<catalogue>/p/<product>`), and neither links without the role. A
  filter containing an id, a sentence, an unknown word and a number get no chip. Each
  directory is read once however often the rows are redrawn. A directory that fails
  leaves its ids unclaimed. The value column's filter finds a row by the resolved name.

- **`user-line-manager.spec.mjs`**
  ([ADR-0470](../docs/adr/0470-the-line-manager-is-on-the-account.md)):
  an account's line manager in Console → Organization, against a mock of the users
  endpoints. The edit form offers every other account and "none", with the current manager
  chosen. A save sends `managerId` only when it changed, and an empty id to clear it. A
  manager the directory reports is shown disabled with a note naming the directory, and is
  left out of the save.

- **`user-picture.spec.mjs`**
  ([ADR-0368](../docs/adr/0368-user-avatar.md), amended): a person's picture as it is
  uploaded from Console → Organization, against a mock of the users endpoints. A photograph
  over the server's limit is scaled before the upload, to a shorter side of 256 pixels and
  well under the limit; an Exif orientation is applied and the Exif data is not carried on;
  a small picture is not enlarged; a picture with transparency and a logo stay a PNG while a
  photograph saved as one becomes a JPEG; a server that refuses every size gets four smaller
  ones and then its own refusal is shown; and a file the browser cannot read is refused with
  nothing sent. The helpers that draw and measure the pictures are in `pictures.mjs`.

- **`catalog-product-picture.spec.mjs`**
  ([ADR-0391](../docs/adr/0391-product-picture.md), amended): a product's picture as the
  catalogue's product editor uploads it, in `catalog-editor-harness.html`. A photograph over
  the server's limit is sent at 600 pixels on its shorter side; an SVG is sent byte for byte
  as picked; a logo stays a PNG and a banner is held to 1200 pixels on its longer side; a
  cut-out with transparency the server still finds too large is sent again at three
  quarters of the size until it is taken, a PNG each time; and a file the browser cannot read
  is reported with the product saved and nothing uploaded.

- **`pdf-writer.spec.mjs`** (ADR-0143): the dependency-free **PDF writer** behind the process
  documentation export (`api/web/pdf.js`). A PDF is only valid if its cross-reference table
  points at the exact byte offset of every object, so these build documents in the browser
  and parse the bytes back: the xref lands on each object header, German text is encoded as
  WinAnsi (not mojibake), `(`/`)`/`\` are escaped, long content flows onto numbered pages,
  and a canvas JPEG is embedded untranscoded (`DCTDecode`) with a `/Length` that matches
  what was written. Only a real browser can settle these — string encoding, `btoa`, and the
  canvas JPEG encoder all behave differently outside one.

- **`process-doc.spec.mjs`** (ADR-0143): the **documentation collector and layout**
  (`api/web/process-doc.js`) against the real vendored bpmn-js — per-element
  `<documentation>` and the `<textAnnotation>` notes associated with an element reach the
  document, an annotation attached to nothing becomes a general note, lanes and unnamed
  flows are left out, and the rasterized diagram is cropped to what is actually drawn.
- **`doc-export-modeler.spec.mjs`** (ADR-0143): the **Documentation panel** in the Modeler
  toolbar — publishing a numbered version with the model's prose and a real PDF, the
  history reading newest first, and the per-version public link being minted and revoked.
  Drives the real `mountEditor` against a mock `api` that keeps the versions in memory.
- **`instances-by-application.spec.mjs`** (ADR-0034 / ADR-0128): the **Instances overview
  grouped by application** — the one list stays the default (one table, one row per process),
  the "Nach Applikation" switch puts every process under its application in name order with
  the not-assigned group last (a process filed nowhere and one whose application name the
  server withholds both land there), each heading sums processes, running, incidents and
  finished over every version and links to the application, the choice and a folded group
  survive a reload and a Refresh, switching back restores the enhanced list, and a grouped
  row's overflow menu still reaches its terminate confirmation. Drives the real app shell
  against a routed mock of the processes, instance summary and incident summary.
- **`incidents-ops.spec.mjs`** (ADR-0150 / ADR-0151): **incidents where the operator is**
  — the **live view** outlines and badges the element two parked tokens sit on, counts them
  in its toolbar, leads its variables panel with both instances' incidents, and resolves one
  in place (one click, one attempt); a single selected instance sees only its own. The
  **instance replay** flags the stuck history row, badges the element, keeps it outlined
  wherever the playhead sits, scopes the Details panel to the selected element instance, and
  resolves from there. Both drive the real `mountLive` / `mountInstanceReplay` against a mock
  `api` whose runtime overlay carries the incidents and which actually serves the resolve
  POST, so a resolved incident really does disappear on the next poll. The **Instances
  overview** tests in the same file drive the real app shell against a routed mock instead:
  the per-process Incidents column links to the version holding them (not the latest), a
  capped incident page says its counts are a lower bound, and a variable-search hit that is
  parked is flagged apart from an equally "active" one. The **Incidents view's layout** is
  measured on a fixture shaped like a production screen (long process ids, a URL inside a
  message, a worker chip): at 1600px and 1280px both tables fit their cards with every
  action control inside, the view drops the centred column while its explanation keeps its
  measure, the other Operations views keep the column, and a timestamp stays on one line.

- **`io-card.spec.mjs`** (ADR-0161 / [ADR-0219](../docs/adr/0219-variable-write-attribution.md)):
  the **in/out card on the diagram**, on the shape that made it lie — a parallel fork whose
  two branches each write one variable, so each branch's *snapshot* holds both. Each branch
  must claim only what it wrote, a gateway that produced nothing must get no card at all,
  and an instance recorded before the engine attributed writes must fall back to the old
  difference *and say so* on the section rather than presenting it as the element's own
  work. Drives the real `mountInstanceReplay` against a mock `api` serving both shapes of
  timeline (`?legacy=1` for the unattributed one).

  The second half is about **where the card hangs**, on the geometry that made the case —
  the identity lifecycle's event hub, at its deployed coordinates (`io-card-hub-harness.html`).
  A 36px event with eight input values carries a card nearly six times its own height, so
  hung underneath it covered the whole mutation branch. The branch must stay readable, no
  single element may lose half of itself to the card, and the badge that *is* under it —
  badges are not what the placement dodges — must stay behind it, which the browser's own
  hit-testing answers. Only a browser knows any of this geometry: the card's height comes
  from its content through the CSS that lays it out.

- **`variables-sections.spec.mjs`** ([ADR-0542](../docs/adr/0542-variables-by-provenance.md)):
  the **Variables tab of a selected element**, on one round of a multi-instance task inside a
  subprocess, beside a second subprocess (`variables-sections-harness.html`). The round's
  variables must fall into *Input* (its counter and item, nothing else), *Output* (what it
  wrote — including its answer, kept in the round's own scope — a rewritten value saying
  what it was, a new one marked new) and a folded
  *Environment*, grouped body → subprocess → process → constants, without the variable of the
  subprocess running beside it, and — on an instance recorded before each round's
  element was kept — with the body's collection saying that it reads unfilled until the
  loop is done; with `?recorded=1` the collection fills round by round and says nothing
  ([ADR-0549](../docs/adr/0549-collection-by-round.md)). A round still running must say it has no output yet; a name
  the filter finds in the folded environment must show; sorting the table must keep every row
  in its own section, which is the shared sort/filter helper's `data-dt-group`; and with
  nothing selected the tab must stay one list whose scope chip names the kind of scope.

- **`vars-scope.spec.mjs`**: the **Modeler's Variables panel** — what it lists, and what it
  narrows to with an element selected (`vars-scope-harness.html`, a diagram with a
  multi-instance task, input mappings, a collapsed subprocess and two call activities on a
  deployed child process). The whole list must hold the variables that arrive through a
  construct: a multi-instance's output collection, its item and `loopCounter`, an input
  mapping's local, and what the called process writes when its variables propagate — not the
  child's own locals, and nothing from a call activity that propagates nothing. Drilled into
  the collapsed subprocess, the process's start variables and constants must stay, and
  declaring a namespace member there must land on the process, not on the subprocess. With
  a task selected the list falls into *Reads* (the names its FEEL names, not a word in a
  string literal, with a name nothing writes marked as such), *Writes* and *Local*; a gateway
  reads its branches' conditions; "Show all" lifts the narrowing until the next selection.

- **`vars-unwritten.spec.mjs`**: the **warning about a variable the model reads and nothing in
  it writes**, on the same diagram as `vars-scope.spec.mjs` with an agent-driven ad-hoc
  subprocess added. Exactly one Problems-bar warning (`variable.unwritten`), on the task that
  reads `betrag`; none for what the compiler cannot see is written — the called process's
  variables, a round's item, an input mapping's local, an agent tool's parameter and
  `toolCallId`. The warning goes when the expression stops reading the name, and the deploy
  panel lists it while both deploy buttons stay enabled. A file with pools imported over the
  diagram gets its own findings, and in it a pool's start variables and constants are not
  unwritten: one warning for the name nothing declares, none for the three that are.

- **`id-check.spec.mjs`** ([ADR-0222](../docs/adr/0222-artifact-id-renames.md)):
  the **live id-availability check** on an artifact's ID field. A draft is stored under
  its process id and a form under the id a user task binds to, so saving onto an id
  something else already holds is refused — and a refusal at Save is too late, because
  the author has typed the id and moved on. Drives the real `idcheck.js` against a mock
  `api`: an id another draft holds turns the field red, names the holder and sets
  `aria-invalid`; a collision the author may not see is reported without naming it; a
  free id clears the mark; the artifact's own id is never *asked* about, so a panel that
  re-renders on every selection does not pepper the server; and a burst of keystrokes
  asks exactly one question.

- **`element-ids.spec.mjs`** ([ADR-0474](../docs/adr/0474-readable-element-ids.md)):
  **readable ids for new BPMN elements**, `<type>_<yyyymmdd>_<researcher>`. Drives the real
  `elementids.js` and the real `mountEditor` against a mock `api`, on a fixed clock: a new
  diagram's process and start event, and every task, event, gateway, flow and message
  drawn afterwards, carry the form; four hundred tasks in one diagram never repeat an id,
  and once every researcher is taken a counter follows the name; an id the opened diagram
  already holds is never minted; and a process id held by a draft, by a deployment, or
  only by the server's availability check is not chosen — for the new diagram nor for a
  pool added to it.

- **`element-name-ids.spec.mjs`** ([ADR-0474](../docs/adr/0474-readable-element-ids.md), amended):
  **an element's id follows its name**, on the same harness. The name segment spells
  umlauts out, drops accents and symbols and stays within 60 characters; naming a task,
  gateway, event or flow in the panel or on the canvas renames its id; a second and a
  third element of a type with the same name get `_01` and `_02`; a renamed element's id
  follows and frees the old one; an empty or letterless name, an id the author typed, an
  id a deployed version carries and the process's own id are kept; and one undo takes
  back name and id together.

- **`shop-icons.spec.mjs`**: the shop's **icon buttons** — a heart for a favourite,
  filled once marked, a shopping cart for the basket, a struck-through cart to take a
  chosen product out again and on an always-included part, and an info sign for a
  product's information, each an inline SVG with no glyph beside it and a name for screen
  readers; their stroke is the shop's accent and follows a catalogue theme's.

- **`catalog-product-search.spec.mjs`** ([ADR-0286](../docs/adr/0286-a-list-carries-its-own-search.md)):
  **finding a product from the list of catalogues**. The Products column's filter keeps the
  catalogues offering a product found by any of its names or its id, and each row names the
  products that matched — with the matching name in another language beside the one shown, a
  product nobody here may read found by its id, eight named and the rest counted. Emptying the
  box by its cross or by Escape takes the matches away, a filter on another column names none,
  and the count still sorts as a number. A match leads to the product: the address
  `#/catalog/c/<catalogue>/p/<product>` opens the products tab and the product's editor under
  its row, and puts the products tab's address back; a product offered
  but not readable is marked instead, and one no longer offered is said.

- **`catalog-sections.spec.mjs`** (ADR-0573): a catalogue's page
  in **tabs** — the four steps in the order a catalogue is filled, each saying its number and
  what it holds, then the settings and maintenance set apart with their topics as a second row.
  A click writes the tab into the address and Back returns to the tab before, through the router
  too; an address names the tab the page opens on, and one it does not draw opens the first; the
  settings' tab opens again on the topic last open in it; what was typed survives a switch; a
  link in an explanation switches tabs; the arrow keys move along a row; and the explanation sits
  beside the controls on a wide screen, above them on a narrow one.

- **`catalog-reference-share.spec.mjs`** ([ADR-0569](../docs/adr/0569-catalogue-reference-to-another-portal.md)):
  the **share of references** on the catalogue screen. The products section says how many
  of its products are references and what share that is, in its summary and beside the
  list, in the singular for one; each reference is marked in the list with the host it
  leads to; and a catalogue without references says nothing about them.

- **`catalog-reference-edges.spec.mjs`** ([ADR-0569](../docs/adr/0569-catalogue-reference-to-another-portal.md)):
  a **reference stands alone** in the structure. The construction kit offers no reference
  as a part, lists one recorded earlier so it can be taken out and refuses to keep it, a
  reference has no kit of its own, and the form *Relate two products* refuses a reference
  with the reason and writes nothing.

- **`catalog-reference-form.spec.mjs`** ([ADR-0569](../docs/adr/0569-catalogue-reference-to-another-portal.md)):
  the product editor while the kind is a **reference**. The order fields and the
  *How it is fulfilled* section are hidden, state, window, picture and address stay, and
  the list of what publishing needs asks for an address instead of two processes;
  choosing another kind shows them again with nothing cleared; a hidden field that still
  holds a value is named, and *Clear these fields* empties them.

- **`shop-reference.spec.mjs`** ([ADR-0569](../docs/adr/0569-catalogue-reference-to-another-portal.md)):
  a **reference to another portal** in the shop. In the cascade its row is marked
  *External portal* with the target host, its name opens the portal in a new tab (in the
  search too) and it carries a link instead of a basket control,
  in the page's language, into a new window without an opener or a referrer; an address
  that is not https is never put into an href; its info panel says where it leads and
  nothing about ordering; its tile is the link, marked with the host, and a click opens the
  portal in a new tab without a product page; a reference whose address may not be opened
  keeps its page, with no link, and the bottom row puts nothing in the basket.

- **`shop-loading.spec.mjs`**: the shop **while it loads**, against a catalogue route
  that answers only when the test lets it. It says "Loading the shop …", and not that
  no catalogue is assigned, until the first load has finished, on the catalogue and on
  *My services*; "No catalogue is assigned to you" appears only after a 404; a 500 is a
  failure with a retry. And the reads that do not need the catalogue — orders, open
  tasks, inventory, favourites, directory — are all asked for while it is still
  unanswered; only its releases wait for it.

- **`shop-reorder-parts.spec.mjs`** ([ADR-0312](../docs/adr/0312-portal-catalogue-order-inventory.md), amended 2026-10-28):
  **what a held bundle lacks is offered again**, against a stubbed API in which the
  iPhone is held, its hardware given back and its case never taken. In the catalogue the
  hardware gets an enabled "+" and is ordered alone; a part held whole, or carried by a
  bundle in the basket, stays included and disabled; *My services* lists the hardware
  and the case under *Not held* and the basket takes both; a bundle held whole offers
  nothing extra; and a part an open order is already bringing is offered nowhere.

- **`form-doors.spec.mjs`** ([ADR-0465](../docs/adr/0465-form-doors.md)):
  the **way from a step to its form and back**, through the real app (`index.html` →
  `app.js`) against a mocked `/api/v1`, because the routing is half of it. The start
  event's, the user task's and the repair form's pickers carry **Open form** and
  **＋ New form**; Open follows the picker before anything is saved and is shut, with the
  reason, while nothing is picked or the form is missing. A plain click saves a diagram
  with edits (and only then), opens the form editor at an address with a
  `/from/{draft}/{element}` tail, and the editor's back link names the draft; coming back
  selects the element, and a form created for it — or the one it opened, renamed — arrives
  linked, while a link changed since the trip began is left alone. The way back asks
  before it drops a form's unsaved edits and does not ask for an untouched one; a
  Ctrl-click opens the form's plain address in a new tab and leaves the diagram unsaved
  and in place; a repair form's new form stays the plain one; and a deployed version
  opens the form without a way back. On the canvas (ADR-0465, amended): the context pad
  offers **Open form** only where a form is named, reaches a repair form too, reports a
  form the server does not hold instead of saving or leaving, and a Ctrl-click opens a new
  tab; the Implement view marks start events and user tasks that name a form (not repair
  forms, and nothing in the Design view), redraws the mark as the picker changes, and the
  mark is the same door. A diagram filed under an application (amendment 2026-10-20) names
  it on every "＋ New form" door — a user task's, a start event's, a repair form's, and a
  deployed version's — and the form is saved under it, with the way back unchanged.

- **`form-identity.spec.mjs`** ([ADR-0222](../docs/adr/0222-artifact-id-renames.md)):
  the **form editor's single identity**, on the state that reported the bug — a form
  stored as `form-mtjs4` whose schema had drifted to `frm_jira_ticket_new`, so the
  toolbar chip and the properties panel showed different ids and the rename had never
  happened. Both must open on the stored id; retyping the panel's **ID** must move the
  chip with it and mark the rename unsaved; and Save must ask before renaming (a user
  task binds to that id) and send the record it is editing, so the save moves the form
  instead of leaving a second one behind. Drives the real `mountFormEditor` — the actual
  vendored form-js properties panel — against a mock `api` that captures the save.

- **`form-side-columns.spec.mjs`** ([ADR-0028](../docs/adr/0028-forms-and-the-tasks-app.md)):
  the form editor's **resizable side columns**. The drag sets the width of the *column*,
  but the vendored form-js Playground pins the properties panel inside it to a fixed
  250px, so a column pulled wider grew white space beside the panel and a column pulled
  narrower clipped it. The panel must be exactly as wide as its column — at the default
  width, after a real pointer drag, for a width a previous session left in
  `localStorage`, and collapsed to its rail, where the editor must take the freed width
  rather than leave a gap at the right edge. The Components palette had the same defect
  on the left (form-js pins it to 270px): it must fill its column too, so no empty band
  opens between it and the canvas, and its tiles must reflow rather than be clipped —
  three to a row at the default 270px, even beside a classic 17px scrollbar (simulated
  with padding, since headless Chromium hides scrollbars). A double-click on either
  divider restores the column's default width.

- **`remote-select.spec.mjs`** ([ADR-0473](../docs/adr/0473-form-remote-data-sources.md)):
  the **directory field** (`api/web/remote-select.js`, `vendor/form-js/src/atlas/viewer.jsx`)
  on the real vendored form-js viewer, with a transport the test answers itself, each property
  shown for the select the editor writes and for a directory field saved as a textfield —
  nothing is asked before somebody types; a search
  waits for the department it is bound to and for the field's minimum length; loading, results,
  an empty answer and a failure each say so; keystrokes are debounced into one request; a newer
  term aborts the older request and a late answer is ignored; the keyboard moves through the
  results and Enter chooses without submitting; the form submits the chosen id, not its label,
  and refuses a missing choice; changing the department clears a choice it no longer admits;
  Load more continues through the server's cursor; a reopened task shows who its value stands
  for, or that the directory no longer holds it; and the preview searches made-up people.
- **`tasks-remote-select.spec.mjs`** ([ADR-0473](../docs/adr/0473-form-remote-data-sources.md)):
  the same field, as a select and as a textfield, in the **real Tasks app** against a stubbed
  API — the search goes to the
  task's own lookup route, Complete sends `{abteilung, user}` with the object id, Complete
  without a choice sends nothing, and "Back to the list" completes nothing.
- **`form-directory-field.spec.mjs`** ([ADR-0473](../docs/adr/0473-form-remote-data-sources.md)):
  the **form editor's** directory field (`vendor/form-js/src/atlas/editor.jsx`) — the palette's
  **Directory picker** adds a select searching through the Worker open to forms; a static
  select gets its options from the remote source under Options source ▸ Type, bound to the
  department it is filtered by; the source is offered on a select only; a Worker that does not
  let forms search it is named as such; an unfinished filter is pointed out and a fixed value
  completes it; back to static options drops the block; both the Validate tab and the Design
  preview search made-up people and ask no directory, while the canvas shows the field without
  searching; and a directory field saved as a textfield is converted into a select on request.
  `worker-test.spec.mjs` covers the Worker dialog's **Forms may search** switch.
- **`decision-popover.spec.mjs`**: the hover card that shows a decision table's trace
  (`.dec-pop`, drawn by `api/web/dmn-trace.js` in Operations → Decisions, the live view and
  the instance replay). The card takes no pointer events, so nothing in it can be scrolled
  to: a wide table — a long list of literals in one cell, a long input expression — stays
  inside the card at 1536 and 800 px, a table too tall for either side of its row is kept
  inside the window, and a card that fits above its row is still drawn above it.
- **`form-decision-options.spec.mjs`**
  ([ADR-0511](../docs/adr/0511-form-options-from-a-decision.md)):
  a field whose options come from a deployed decision. In the form editor, Decision (DMN) is an
  Options source ▸ Type of the select, radio group, checklist and tag list; choosing it names the
  first decision the server offers, the panel picks another and shows what it answers now, the
  canvas shows the list, and Save sends the block instead of options; a stored decision the
  server does not offer is named as such with the reason it cannot answer; back to static
  options drops the block. Rendered through the console's own loader, each field shows its
  decision's list — each decision asked once per form — and submits the value chosen; a
  prefilled value stays while the list offers it and goes when it does not; a decision that
  cannot answer says the choices could not be loaded, in the form's language; and the field
  says it is loading while the list is on its way. A decision's input is bound to the field
  of the same name or fixed in the panel, which says what a bound field waits for; rendered,
  a choice in one field decides what the next one offers, a change clears what no longer
  fits, and the request names only the bound field's value. The options routes are answered
  by `page.route`.
- **`dmn-list-editor.spec.mjs`**
  ([ADR-0511](../docs/adr/0511-form-options-from-a-decision.md)):
  the decision editor's boxed list (`vendor/dmn/src/atlas/`) against the real DMN bundle — a list
  decision opens in its own tab as its entries, under a hint that says what a list is and a
  header without the fork's "Expression type"; entries are added, moved and removed, Ctrl+Z and
  Ctrl+Y take a removal back and forth, and the model saved holds the list as shown; the replace
  menu turns a decision table into a list, keeping its id and its requirements and the overlay
  that opens it, and does not offer List to a list; and a decision's tab opens it as it now is
  after the replace menu changed its kind.
- **`dmn-table-rows.spec.mjs`**:
  the height of a decision table's rules against the real DMN bundle — a rule is as tall as its
  longest entry, annotated or not, because the Console's `.empty` placeholder and its `tbody td`
  padding are held off the dmn-js table (dmn-js flags an unset annotation `empty` itself); the
  rule number keeps dmn-js's own padding; and the Console's own placeholders and tables keep
  theirs.

- **`user-presence.spec.mjs`** ([ADR-0228](../docs/adr/0228-user-presence.md)):
  **who is signed in**, in the Users card under Organization. The column must render the
  three states from what the roster carries, and keep itself current *without* reloading
  the page — an administrator half-way through a user form must still have it, and what
  they typed in it, thirty seconds later. The other half is the tab's own report: the
  activity flag may be set by a keystroke and never by the app's own polling, and with
  enforcement off there is no session to be present in, so nothing is reported and the
  column is absent. Drives the real app shell against a routed mock, with Playwright's
  clock driving both intervals — the timing is part of what is being tested.

- **`user-last-login.spec.mjs`** ([ADR-0477](../docs/adr/0477-last-login-day.md)):
  **when each account last signed in**, in the same Users card. The column turns the
  stored UTC day into "today" / "yesterday" / "N days ago" with the date beneath, says
  "no login recorded" rather than inventing a date, sorts the accounts nobody uses to the
  top, and is absent with enforcement off. The browser sits in Zurich with the clock
  fixed half an hour after local midnight, when the local and the UTC calendar disagree:
  the age must be counted in UTC, as the day was.

- **`user-row-actions.spec.mjs`** ([ADR-0163](../docs/adr/0163-deleting-a-referenced-connector.md)):
  **the Users card fits the content column**. With a roster as it looks in use — an id,
  an address that cannot wrap, four roles, a last login and a presence pill on a row —
  the table must be no wider than its card at the column's 1120px, so the card does not
  scroll it and no control is drawn past its edge. Edit stays a button on the row; set
  password, disable and delete are in the row's ⋯ menu and must send the same requests
  the buttons did, delete only after it was confirmed. Drives the real app shell against
  a routed mock at a 1280px window.

- **`catalog-actions.spec.mjs`** ([ADR-0429](../docs/adr/0429-product-actions-are-commands-with-published-outcomes.md)):
  the **product's actions** in the catalogue editor. A product that still carries the
  operation map opens as the actions it means — the order's provision and return first, key
  and effect fixed — and is saved as actions; an added action carries its effect, its
  triggers and a label per language; clearing a row's key and message removes it; and
  choosing a lifecycle process pre-fills `<product>.provision` and `<product>.deprovision`.
  Drives the real `viewCatalogDetail` through the editor harness, which lets a spec reshape
  a product before it mounts (`window.__patchItems`).

- **`catalog-transfer.spec.mjs`** ([ADR-0451](../docs/adr/0451-catalogue-export.md)):
  **exporting and importing a catalogue** from the Console. The catalogue exports as
  `catalogue-<id>.json`, with `?processes=true` when that is ticked; the ticked products
  export as one document, and none ticked asks for some rather than calling the server; a
  products file is posted with `?into=` the catalogue shown; a refused import lists every
  problem with its subject and names the processes deployed before the refusal; and the
  catalogue list posts a whole file, with `publish` when asked. Every import asks for the plan
  first ([ADR-0467](../docs/adr/0467-application-package-export.md)):
  with nothing to replace or keep it imports straight away; otherwise it shows one box per
  product, in three groups — changed on both sides (unticked), newer in the file (ticked) and
  changed here only (unticked) — and posts every changed one by name, behind and ahead only
  where a box was moved; cancelling imports nothing. Drives the real `viewCatalogDetail` and
  `viewCatalogs` (and `api/web/importchoices.js` through them) via the editor harness, whose mock
  refuses an import when a spec sets `window.__importRefusal` and answers a dry run with
  `window.__importPlan`. A failure the server did not write — a proxy's page — is reported with
  its text (`api/web/apifailure.js`) and a line saying it is not in the server's format, and a
  refusal the server wrote carries no such line. The catalogue list also shows the **table of names** package imports
  keep: each entry with what it means here, one whose principal is gone marked as such, a
  remove button that sends `DELETE …/import/mappings?kind=&answer=`, and a form that adds an
  approver among the accounts by username (`window.__mappings` sets the entries).

- **`source-transfer.spec.mjs`** ([ADR-0467](../docs/adr/0467-application-package-export.md)):
  **moving an application and its catalogues** from the Console. The export dialog lists what the
  processes need from the target and no download carries — server constants, application
  constants, workers, each with the processes that read it, and the drafts it could not read —
  carries the application's constant values (`?constants=true`) only while that box is ticked,
  and offers the catalogues the person maintains, those selling the application ticked; with one
  ticked it asks `…/package` for a preview first and shows its warnings before "Download anyway",
  with none it downloads the source tree. The import reads a package archive in the browser,
  answers its questions through `/api/v1/catalogs/import/answers` — the package's answers and
  the person's choices sent apart — asks the person for any the directory cannot answer (a fixed
  approver among usernames), shows one plan for the application and the catalogues, then imports
  the application, publishes it, imports the catalogues and only then keeps the choices the server
  calls learned in the target's table of names, in that order; a source tree without a shop asks nothing and publishes nothing; cancelling a
  question installs nothing. After an import the report names only what the target still lacks
  and the constants it did not set. Drives the real `api/web/sourceneeds.js` and
  `api/web/packageimport.js` through their own harness, whose mock answers each route as the spec
  gives it.

  Several applications move as one set
  ([ADR-0593](../docs/adr/0593-application-package-set.md)): the
  dialog offers each catalogue once however many ticked applications it sells, keeps what the
  person unticked, and previews a set with catalogues before it downloads; the import asks about
  each application in a dialog of its own before anything is written, sends each folder as an
  archive of its own, installs them in the set's order with the catalogues last, installs
  nothing when a dialog is cancelled, and refuses an index naming a folder outside the set.

  Workers travel without their secrets
  ([ADR-draft-package-carries-workers](../docs/adr/draft-package-carries-workers.md)): the
  export dialog offers the configured workers the processes name, ticked, which makes the
  download a package with `?workers=true`, and offers nothing when none is configured here; the
  import plans `worker.json` first, asks about a changed worker in the application's own dialog,
  leaves out a worker of another Worker Type that is kept anyway, writes the workers before the
  application, and says which it created switched off and which have no secret here. A set whose
  folder carries its own `worker.json` is refused before anything is asked.
- **`catalog-commanded-by.spec.mjs`** ([ADR-0429](../docs/adr/0429-product-actions-are-commands-with-published-outcomes.md) §10):
  **which process applications may command a product** in the catalogue editor. The
  applications are offered by name and stored by their portable key, the stored ones
  ticked; ticking and unticking is what the save sends, and unticking the last sends an
  empty list rather than keeping the stored one, because a save replaces the product; a
  key no application here carries keeps a ticked box and survives the save; a typed key
  is sent without a blank or a repeat; a product without the field saves an empty list;
  and when the applications cannot be read the field falls back to typed keys instead of
  breaking the form. Drives the real `viewCatalogDetail` through the editor harness, which
  serves the applications a spec sets (`window.__applications`, `null` for a failed read).

- **`shop-actions.spec.mjs`** ([ADR-0429](../docs/adr/0429-product-actions-are-commands-with-published-outcomes.md)):
  the **actions on a held position** in the shop. A held position shows a button per action
  the server offers the reader, labelled in the reader's language, and one the position does
  not take now is greyed out with the server's reason as its title; an action without a form
  asks first and sends a command id, one with a form opens it under the position, refuses
  to send it empty and sends its answers; and a product whose return only an operator gives
  is not offered for return. Loads the real `shop.html` with only the network replaced.

- **`shop-position-return.spec.mjs`** ([ADR-0570](../docs/adr/0570-entitlement-per-position.md)):
  **giving back one of two positions** of a product. Somebody holding two environments of one
  product sees "2×" in "My services", no row X (it would have to pick one), and under the
  entry's events one row per position, each with its own "Return"; two positions whose order
  forms gave them the same name are told apart by their order. Returning one posts to that
  order's line and no other. Loads the real `shop.html` with only the network replaced.

- **`shop-config-answers.spec.mjs`** ([ADR-0358](../docs/adr/0358-order-line-configuration.md)):
  the **answers an order carries**. An order form asks one question of each kind the form
  editor offers — text, number, checkbox, one choice, several choices — and the order the
  page sends carries every answer as text, saying what was entered (`"5"`, `"true"`, the
  choices joined by a comma), because `POST /api/v1/orders` takes them as a map of strings
  and refused the whole basket with 400 over a number. A correction of a held position
  opens its form on the stored answers in each field's own kind — the number, the unticked
  box, the earlier choices still chosen — and saves them as text again. Loads the real
  `shop.html` and form runtime with only the network replaced.

- **`worker-events-modeler.spec.mjs`** ([ADR-0429](../docs/adr/0429-product-actions-are-commands-with-published-outcomes.md)):
  the **Worker events in the message picker**. An element that waits for a message — a
  message start, a catch, a boundary event, a receive task — is offered the names the
  server's inbound watches publish, one choice per name with every publishing worker
  named and a watch that is off marked; picking one declares a message of that name and
  links it, and a name the diagram already declares is not offered twice. An element that
  throws a message is offered none. The name field suggests the same names, one render
  asks the server once, and a listing that fails leaves the picker as it was. Drives the
  real `mountEditor` against a mock `api` serving `GET /api/v1/message-sources`.

- **`modeler-shop-send-task.spec.mjs`** ([ADR-0429](../docs/adr/0429-product-actions-are-commands-with-published-outcomes.md)):
  the **Shop kind of a send task**. Choosing it writes
  `<atlas:shopTask mode="outcome" action="…" outcome="…"/>` and nothing else — a message
  send loses its `messageRef`, a job-worker send its task definition — because that element
  is the whole contract the compiler parses; a send task drawn fresh in a model that
  declared no atlas namespace exports with it declared. A shop task read from the model
  shows its action and outcome, offers both modes and no loop, and survives the
  round trip unchanged; choosing the message kind or a Worker Type takes it off again. An
  action key no catalogue could declare is flagged while it is typed and again when the
  task is reopened, and is saved as typed rather than reverted. The **command mode**
  writes `product`, `action`, `order`, `position` and `resultVariable` and no `outcome`,
  which the compiler refuses on a command, and offers the loop an outcome does not;
  switching back to an outcome clears those and starts the outcome on its first choice; an
  `=` expression in the order is written verbatim and opens with fx on, and the fx switch
  turns a literal position into one. A send task naming both a message and a shop task
  shows as the message send the compiler runs it as. Drives the real `mountEditor`
  against a mock `api`, asserting on the exported XML.

- **`message-sources-modeler.spec.mjs`** ([ADR-0429](../docs/adr/0429-product-actions-are-commands-with-published-outcomes.md)):
  the **message picker grouped by source**. `GET /api/v1/message-sources` answers inbound
  watches, product actions and the deployed processes waiting for a name; an element that
  waits for a message is offered «Events from Workers» then «Product actions» (product, key
  and effect, a declared name left out), an element that throws is offered «Processes
  waiting for it» and never a product action, and picking any of them declares the
  message. A row without a `sourceKind` is an inbound watch, and only watches are Worker
  events. In a process a catalogue product binds, every Worker event is marked as not for a
  product action, and stays selectable. The name field suggests the same names; the line
  under it names the watches, the product action that owns the name and the processes
  waiting for it, and stops suggesting a watch for a name a product owns. A listing that
  fails leaves a throw's picker as it was. A newer server's rows
  ([ADR-0446](../docs/adr/0446-the-messages-deployed-models-send-and-receive.md)): a waiting
  element is offered «Messages deployed models send», newest versions only, and a name a model
  sends no longer reads as unfed; a sending element is told who waits for it, or that nobody
  does, with a link to the Events page. Shares `message-sources-harness.html` with the
  next spec.

- **`shop-badges-modeler.spec.mjs`** ([ADR-0429](../docs/adr/0429-product-actions-are-commands-with-published-outcomes.md)):
  the **shop badge on the canvas**. A send task declaring `<atlas:shopTask>` and a receive
  task whose message a product action owns carry a small shop badge, with a tooltip saying
  which, on the Implement tab and in the live view and never in the Design view. It sits
  beside the task's envelope — measured: no overlap, same band, inside the task — and the
  envelope stays drawn with no implementation badge over it. A listing that fails marks no
  receive task while the shop send task keeps its badge; one that arrives late marks the
  receive task when it does, and the canvas asks for it once. The badge is derived: the
  exported XML is unchanged by it, and choosing the Message kind takes it off.
- **`feed-subscriptions.spec.mjs`** ([ADR-0433](../docs/adr/0433-the-event-feed-is-pushed-to-a-cloudevents-endpoint.md)):
  the **Feed… panel** of a CloudEvents endpoint Worker. A subscription whose endpoint is
  failing shows as held, with the endpoint's last answer and the position it waits at;
  subscribing sends the catalogues picked and where to start; a subscription is paused,
  rewound to the oldest event held and ended from its row, each one request. The New worker
  form explains the type and links its runbook.
- **`shop-handbuch.spec.mjs`** ([ADR-0436](../docs/adr/0436-a-catalogue-is-imported-as-one-document.md)):
  the **shop handbook** and its installer. The page switches language like the handbook;
  the installer asks for the two audiences and the two approvers the example's catalogue
  document leaves open, then creates the application, its ten forms and five processes,
  publishes them and imports the catalogue last, with every placeholder replaced; a refused
  import lists each problem by its catalogue or product.
- **`handbook-search.spec.mjs`**: the **search field** in the top bar of both handbooks
  (`api/web/handbook-search.js`). A passage folded away in a `<details>` is found, and
  choosing it opens the fold and brings it on screen; only the language on screen is
  searched; `/`, the arrow keys, Enter and Escape are enough, also Enter pressed before the
  list caught up with the last keystroke; accents and ß need not be typed; `?q=` opens the
  page with a search; on a phone the field takes a row of its own under the bar.
- **`console-events.spec.mjs`** ([ADR-0435](../docs/adr/0435-one-catalogue-of-the-events-atlas-emits.md)):
  the Console's **Events** page. A modeler reads every entry, with the shape and an
  experimental entry marked, and opens one to its payload, personal data marked. The
  listeners route refuses a modeler, so the page has no "listening now" column at all. An
  administrator's page:
  - counts the listeners per event;
  - names each listener with its version, project and the personal data it receives;
  - warns about a model waiting for an `atlas.*` name atlas never emits;
  - lists for a feed entry the subscriptions it reaches: a subscription narrowed to catalogues
    is not sent an incident, which belongs to none;
  - says, with the shop switched off, that the feed passes over the catalogue's events while
    the engine's still reach every subscription.

  Its second section ([ADR-0447](../docs/adr/0447-the-signals-deployed-models-throw-and-receive.md),
  [ADR-0446](../docs/adr/0446-the-messages-deployed-models-send-and-receive.md)) lists the
  installation's own signals and messages beside the catalogue, never in it: each name with who
  sends and receives it, an older version named by its number, and its findings; a channel
  filter and a filter for names with a finding; a detail with the interrupting receivers, a
  link to each deployed version and the watches that send a message. A link naming a name and a
  channel opens it, unfolding its section, and a server without the routes leaves the catalogue
  standing.

  A row's detail opens in a dialog in view, by click, Enter or the space bar; Escape, the close
  button and a click beside it close it back onto the row, and a navigation closes it. Each
  section folds away, is still folded on the next visit, and says while folded how many entries
  it holds and what it warns about. A hyphenated name stays on one line beside a long column.
  The page reads in the Console's language: German for a viewer who chose none, with German words
  for the server's ids and no raw message key left on screen, and English when chosen; an event's
  meaning and a payload field's follow it, and the server's own English sentences are marked
  `lang="en"`. The other cases check the wiring in English.
- **`operations-eventlog.spec.mjs`** ([ADR-0472](../docs/adr/0472-event-log.md)):
  the Operations page **Event log**. A send heads its group with the receptions and starts it
  caused under it; a send nobody received is marked unless the buffer kept it, and an expiry is
  marked; instances and definitions link to their pages; the filters travel as query parameters,
  *Older* pages back with `before`, and Live puts what came `after` the newest row on top.
- **`operations-interactions.spec.mjs`** ([ADR-0559](../docs/adr/0559-local-collaboration-views.md)):
  the Operations page **Interactions** (who a process talks to), on the real vendored bpmn-js.
  The graph opens as a BPMN collaboration with every pool collapsed, senders above the process
  and receivers below; every connection is a message flow, and observed, possible-only and
  no-longer-possible flows carry their own colour; the pool outside the reader's view has no
  name, a black box no expander. A process expands to its deployed diagram, two models sharing
  an element id are both drawn, a flow then leaves the sending element, and a pool collapses
  again and opens as the center of its own graph. The Operations list offers the page from a
  row's ⋯ menu, not beside the process name.
- **`pool-kind.spec.mjs`** ([ADR-0559](../docs/adr/0559-local-collaboration-views.md), amendment
  of 2026-11-25): what the Modeler says a **pool** is, on the real vendored bpmn-js. The panel
  reads the kind from the pool's content — modelled here, a reference, an external party, the
  last also for the empty process bpmn-js gives a new pool; a pool without content offers one
  entry per deployed process; choosing one writes `atlas:processId` on the participant, which
  survives the export, and taking it away makes the pool an external party again; a pool with an
  empty process loses that process and takes the deployed process's name; a reference to a
  process the server does not hold says so. An application's artifact list calls a draft with
  two or more pools a *Collaboration*. A message flow between two pools without content is given
  its message in the panel — the names its source sends and its target waits for are offered, a
  new name declares a message, an old one is reused, an empty field takes it away — while a
  flow docked on a message event carries that event's and is not asked. The hints of the
  collaboration check mark the elements they are about, are worded in the reader's language in
  the element's panel and listed in the collaboration's, lead to their element, and never appear
  in the Problems bar. A reference the check resolved shows its deployed process in the pool: a
  picture none of whose elements answers as an element of the diagram or is written to the
  file, with the pool grown and the pool below moved, the sending and waiting elements named,
  and the flows at the pool's edge led on to them; showing is one step to undo, hiding gives
  the room back, a saved drawing opens the way it was left, a pool made smaller shows the
  picture smaller, and a reference nothing deploys is not offered it. The pool's wrench menu
  shows and hides the process as the panel's button does, never gives a reference a process of
  its own, and leaves the other pools bpmn-js's own entries. A double click on a resolved
  reference shows the process, one on the shown process opens that process's model in the
  Modeler after asking about unsaved changes, one on the name's band edits the name, and every
  other pool keeps the label editor; the panel's button opens the model too and says when the
  server holds none. The replay reads its history
  backwards page by page until it begins, says so, plays one message at a time or bundled per
  step, and Live appends what came `after` the newest event.
- **`signal-events-modeler.spec.mjs`** ([ADR-0435](../docs/adr/0435-one-catalogue-of-the-events-atlas-emits.md)):
  the **events atlas emits in the Modeler's signal picker**, driven through the real
  vendored bpmn-js.
  - An element that waits for a signal is offered only the events a model may listen to.
  - Picking one declares a signal of that name, or reuses the diagram's. The note under it
    names the personal data the listener receives, and a rename redraws the note.
  - An `atlas.*` name that is no event, and a throw on an `atlas.*` name, are warned about.
  - The catalogue is asked for once. A catalogue that cannot be read leaves the picker as it
    was.
  - The signals the newest versions of deployed models throw are offered in a group of their
    own, without `atlas.*` names; a throw says how many deployed processes receive its name, or
    that none does, with a link to the Events page
    ([ADR-0447](../docs/adr/0447-the-signals-deployed-models-throw-and-receive.md)).
- **`timer-fx-modeler.spec.mjs`** ([ADR-0055](../docs/adr/0055-feel-expression-timer-schedules.md)):
  the **fx switch on a timer's schedule field**, driven through the real vendored bpmn-js.
  - A literal duration opens as a literal and an `=` value as an expression; the switch flips
    between the two, and the exported XML carries exactly what the field shows.
  - An expression typed after the locked `=` is written into `timeDuration`, or into
    `timeDate` once the type is switched, and the engine is asked about the bare expression.
  - A boundary timer and a timer start carry the switch too, and a timer start's note says its
    expression may read no variables.

Each spec loads its own model via `harness.html?model=…`; the `.bpmn` fixtures live here.
- **`catalog-publish-warnings.spec.mjs`** (ADR-0443): a
  publish that warns says the release stands and lists which order-form answers reach a process in
  the clear; the warnings survive the reload every publish does, and a publish without warnings
  shows none.
- **`catalog-wiki-content.spec.mjs`**
  ([ADR-draft](../docs/adr/0491-service-content-from-an-external-source.md)): a catalogue
  without a content source looks as it did; a wiki page's title and text arrive as text even when
  they look like markup; a preview and a refused link show every refusal, dropped passage and
  `boundTo`; a bound product shows its pages, quarantine and read-only fields, its wiki link opens
  a new tab without an opener and only over https, and an unlink asks for its audited reason; the
  catalogue's refresh lists every product's outcome; the administrator's check lists every
  problem and a refused delete names the bound products; the shop links to the wiki only when the
  release carries the binding.
- **`shown-version.spec.mjs`** ([ADR-0452](../docs/adr/0452-modeler-shows-its-version.md)):
  the editor bar's chip names what is open and how it stands against the other record — a draft
  missing a newer deployed change is a warning (`Draft ≠ v2`) whose panel names who created the
  draft, who last saved it and who deployed v2, the first difference and a link to v2; a draft that
  is the deployed model reads `Draft = v1`; one with undeployed work is not a warning; a version says
  which of how many, who deployed it and who adjusted its layout, and compares the draft with *that*
  version. The bar stays one row with the chip on it. Deploy from a draft saves it first and only
  once; a new diagram's first deploy saves it; a version opened read-only is deployed without a
  save, and the Deploy panel says the draft is left alone. The arrows beside the chip
  ([ADR-0533](../docs/adr/0533-modeler-walks-and-restores-versions.md))
  open the version before and after the one shown and, from the newest, the draft; the panel lists
  every record; a draft never deployed or a lone version has no arrows; an edited version is left
  only on a yes. **Restore as draft** warns, with the differences, when the draft is not the newest
  version's model, answers the save's 409 without a second dialog and opens the draft; with no
  draft it makes the version one without a warning, and Cancel writes nothing; a version the draft
  already is offers no restore.
- **`xml-source.spec.mjs`** ([ADR-0457](../docs/adr/0457-modeler-xml-source.md)):
  the **XML source** view in the process and decision editors (`xml-source-harness.html` mounts the
  real `editor.js`; the decision editor runs in the Console against a stubbed server). The menu
  offers it right after Export XML, and the text is the canvas as it is now, unsaved edits included,
  highlighted and numbered; a three-thousand-line document draws only the lines in view, each on
  the text area's line vertically and after a sideways scroll (`code-editor.js`'s `virtual` mode);
  Apply puts a correction on the canvas; malformed XML is marked on its
  line while typing and refused on Apply with the diagram untouched; a well-formed document the
  modeler cannot read is rolled back rather than leaving an empty canvas; closing with an unapplied
  edit asks first and closing an untouched one does not; F4 and F8 typed into the dialog do not
  toggle Variables or run Auto-layout behind it, and do again once it is closed; an applied source
  counts as an edit, so
  leaving a deployment asks, Save writes it, and a collaborator's change arriving over the live
  session (a fake `EventSource`) is deferred rather than pulled over it; Copy copies it. A document
  that is BPMN but has nothing to draw — which bpmn-js refuses only after clearing the canvas — is
  rolled back too. **Auto-layout** imports the same way and is held to the same: it counts as an
  edit for leaving a deployment, a collaborator's change waits for it, and a re-flowed document that
  cannot be drawn puts the diagram back. In the decision editor the views are rebuilt from the
  applied document and Save keeps it, a document of another DMN version is refused naming both
  versions, and a collaborator's change waits for an applied source and for an auto-layout. The form editor's schema tab says
  **Source**, and an edit there is what Save writes.
- **`start-groups.spec.mjs`**: the Tasks app's **Start** view against a stubbed API — the
  startable processes sit under one heading per application, named by the listing's
  `applicationName`, sorted by name, with a process under no application or under one the
  viewer may not see in **Other** at the end; a closed heading stays closed across a reload;
  the filter matches a process's name, its id and its application's name, every word has to
  match, and while it is in use every group with a match is open; with nothing filed under a
  visible application the list has no headings; a star puts a process into **Favourites** at the
  top without opening it and without taking it out of its application, and the mark follows the
  process id across a new version. Signed in, the stars are read from and written to
  `/api/v1/me/start-favourites` and nothing is kept in the browser; a write the server refuses
  puts the star back and shows the reason. With authentication off (404) they are the browser's.
- **`console-api-tokens.spec.mjs`** ([ADR-0194](../docs/adr/0194-api-tokens.md), amendment
  2026-10-21): the Console's **API tokens** page against a stubbed `fetch`, in the manner of
  `shop-config-answers.spec.mjs`; the stub keeps the tokens as the server would.
  - **Minting:** the form shows the scope's sentence and the roles the token will carry before
    it is sent — feedreader alone for `events`, modeler, operator and user otherwise. A
    `landscape` token is not sent without an application, a `diagrams` token may name
    applications under its own words and is sent without one too, an `events` token may name
    catalogues, and no other scope asks for a reach. More than 1825 days is refused, and 0 needs a
    confirmation beside its warning.
  - **The secret:** shown once, in the document once, and copied from the panel. It never
    reaches storage, the URL or the console. Done removes it, and leaving the view empties the
    node it was in. Sealed in the vault, it is never sent to the page.
  - **Revoking:** asks first, saying it is immediate and that callers fail from their next
    request on; a dismissed dialog sends nothing.
  - **The listing:** an expired token stays listed and is marked expired. A token with less than
    30 days left — and not one with thirty days and an hour — is marked with its days left and
    named above the list, a token minted for less than that at once, and revoking it clears the
    notice.
  - **The dashboard:** names those tokens to an administrator, with the vault secret each was
    sealed as and a link to the page; says nothing when none is about to expire; and a
    non-administrator's dashboard does not ask for the tokens at all.
  - **Who sees it:** a non-administrator is not offered the page, and reaching it anyway shows
    a refusal instead of the form. It reads in English when the reader chose English.

- **`console-menu.spec.mjs`**: the **bar of view names** under the top bar, against a stubbed
  API. It measures, not eyeballs, at 1440, 1280 and 1024 pixels — the Console's and the
  Operations bar for an administrator, the Operations bar for an operator:
  - no name takes two lines;
  - every button on the top bar lies wholly inside the window;
  - the entries need no sideways scroll.

  At 900 and 700 pixels and on a phone, names still never wrap and no button is clipped;
  the bar scrolls within itself. The administrator's Console pages sit behind
  **Administration**: the menu opens unclipped, marks the open page, and the group is the
  entry marked while one of its pages is open. A modeller and a task worker see no group;
  with enforcement off it is offered. Operations keeps its working pages and the incident
  count on the bar and puts the rest behind **Diagnostics**, whose mock tools only an
  administrator sees.
- **`card-fold.spec.mjs`**
  ([ADR-0505](../docs/adr/0505-every-topic-folds.md)): every topic of a
  Console page folds, the same way, against `card-fold-harness.html`, which drives the real
  `api/web/fold.js` and `app.css`:
  - **Which cards:** a card headed by an `<h2>`, alone or in a row with its actions, gets the
    caret toggle; a page title, a form, a card that opted out, a heading with nothing under
    it and a section with its own toggle get none.
  - **Folded:** the body is hidden and the heading row stays, buttons included; a card with
    no padding pads its folded heading; pressing a heading's button opens the card first.
  - **Remembered:** per page and topic across a reload, and a card redrawn in place keeps
    its toggle and state; redrawn into something that is no topic, nothing stays hidden.
  - **In the Console:** Security, which says nothing about folding, gets a toggle on each of
    its five topics, and one folded topic stays folded after a reload while the others stay
    open.
- **`console-secrets.spec.mjs`**
  ([ADR-0069](../docs/adr/0069-engine-internal-encrypted-secret-vault.md)): Console ›
  Administration › Secrets against a stubbed API. The menu leads there, the handbook's
  `#/console/secrets` lands there instead of on the dashboard, each secret names the
  workers that use it, a new secret is saved and the page stays the vault, and a refused
  or unconfigured vault says so.
- **`release-architecture-layers.spec.mjs`**
  ([ADR-0495](../docs/adr/0495-layered-release-architecture.md)):
  **Applications → Deployments → Release history → Architecture** against a stubbed API.
  Every layer the release records is a checkbox, ticked when the server shows it by
  default; switching one off redraws the picture for the remaining layers and points both
  downloads at the same selection. The last ticked layer cannot be switched off, a
  release that records one layer offers no choice, and a recorded data layer is offered
  unticked and adds itself to the selection when ticked.
- **`release-lens.spec.mjs`**
  ([ADR-0495](../docs/adr/0495-layered-release-architecture.md) §4): the **release lens**,
  Panorama's starmap opened on one release (`#/panorama/starmap?release=<app>/<version>`)
  against a stubbed lens answer with one node of every kind the lens adds. The header names
  the release and when it was recorded and never says Starmap; the type filter is grouped
  by layer, a layer's box puts its whole band down (unticking Data takes the data and
  business objects off) and is half-ticked when only part of it is shown, and the layers
  a release did not record are named under it. A capability and a value stream open their
  records, the ArchiMate button downloads the release with every recorded layer, and the
  Live overlay switch asks for the record alone (every node recorded, no badge, no
  re-read, no heat weightings) and for the overlay again (asked at once, then re-read). An
  overlay the server withholds from a non-operator leaves the switch off and disabled with
  a note, and nothing is re-read. Saved views belong to the picture they were saved on: a
  release's views carry its source, the live landscape's carry none, and a name is per
  picture. An exported picture is stamped with the release and when it was recorded (with
  the live state's moment only when the overlay was on), never "Observed", and its file is
  named after the release. The architecture dialog's **In Panorama öffnen** opens the lens
  and closes itself, and a reader without the modeler role opens it too, because the
  router gates no route by role. No test throws a page error.
- **`workers-endpoints.spec.mjs`**
  ([ADR-0471](../docs/adr/0471-release-architecture-sketch.md)): **Operations → Workers**
  against a stubbed API. A worker name a Worker Instance holds shows the endpoint the
  instance reported for it beside the name. A name without a report shows the name alone,
  including one that is also an inherited object property. A reported value is drawn as
  text, never as markup.

## Rendering a conformance gallery diagram

`render-diagram.mjs` + `render-diagram-harness.html` turn a conformance fixture into its
catalog image (`api/web/conformance-diagrams/<name>.png`), rendered by the same vendored
bpmn-js the Modeler uses so the picture shows the real markers. It is a hand-run asset
tool, not part of the suite:

```bash
node server.mjs &
node render-diagram.mjs ../conformance/models/standard-loop.bpmn \
     ../api/web/conformance-diagrams/standard-loop.png
```

The fixture needs hand-authored BPMN-DI — bpmn-js renders nothing without it.

## Waiting for a mount: poll, do not await

Do not write `await page.evaluate(() => window.__mountX())` for a mount that loads an
editor. Playwright then awaits the mount's promise over the DevTools protocol for as long
as the editor takes to load, and on the CI runner that promise was garbage-collected
before it settled. The protocol answered "Promise was collected", and Playwright reported
it as "Execution context was destroyed, most likely because of a navigation", although
nothing navigated and the editor finished mounting. It never happened on a workstation,
and it failed `formgen-editor-open` and `shown-version` in most CI runs.

Start the mount and poll for it instead. `form-editor-harness.html` and
`shown-version-harness.html` offer `window.__start(name, ...args)`, which begins a
`__mount*` call and records its outcome in `window.__mountState`. The `mount(page, name,
...args)` helper in `formgen-editor-open.spec.mjs` and `shown-version.spec.mjs` waits for
that state with `waitForFunction` and rethrows a failed mount.

Two diagnostics help when a test fails only on the runner. The e2e job uploads
`e2e/test-results` as the `e2e-test-results` artifact whenever a test failed, including a
first attempt that passed on retry: it holds the Playwright trace. And Playwright's
`rewriteError` (`playwright-core/lib/server/chromium/crExecutionContext.js`) turns every
protocol error that is not a page exception into "Execution context was destroyed".
Logging `error.message` there names the real one.

## CI

The `e2e` job in `.github/workflows/ci.yml` runs this suite on every push and PR, in
parallel with the Go `check` job.

## MFE0 mobile browser matrix

`tasks-responsive.spec.mjs` now includes a Chromium regression matrix for
Tasks and Process Start at **320, 360, 390, 600, 768, 1024 and 1280 CSS px**,
including initial list, selected task/start detail, the ADR-0417 860px pane
contract and horizontal page overflow. One additional scenario resizes a
selected Tasks detail from portrait (390×844) to landscape (844×390) and
back. The same test mocks the API but renders the production web assets.

The additional `form-refusal.spec.mjs` MFE0 browser scenarios exercise **real
vendored form-js fields**, not placeholder cards: a required-field refusal at
320px without sending a command, preservation of typed data while crossing the
ADR-0417 breakpoint, and preservation of a Process Start form across
portrait/landscape resizing. They also assert the document does not overflow
horizontally at the measured small sizes.

Further MFE0 regressions exercise a grouped, several-field form-js schema
(with a required text field, select, date field and a long-label text area)
inside the actual Tasks and Process Start screens at narrow phone widths.
The checks cover visible, labelled controls, required-field refusal without
an outgoing completion command, no document overflow, and preservation of
select/text values across phone-to-tablet resizing. This covers a **grouped**
layout, not a proof that any form-js multi-column renderer fits small screens.

Two-column form-js regression tests exercise a full 8+8 row on the
16-unit Carbon grid in Tasks and Process Start. At 320px the inputs stack without page overflow; at 1024px
the vendored form-js <=66rem grid breakpoint also stacks the task inputs. At
1600px the authored row is retained, but it stacks when the Tasks detail pane
itself is narrowed below 560px (without shrinking the viewport). Typed values
survive a 320px → 1024px → 1600px → narrow pane → 320px resize without
remounting the form.

These tests **do not** validate every complex multi-column form-js schema, text zoom,
iOS Safari/Android Chrome, physical touch, camera selection, virtual-keyboard
focus or foldable hinges. They are a *browser regression baseline*, not
evidence that MFE0's real-device exit gate is complete. Record the remaining
checks and actual device runs in [MFE0's evidence plan](../docs/planning/mfe0-device-and-contract-baseline.md)
and [issue #1451](https://github.com/pblumer/atlas/issues/1451).

## MFE1 mobile work destinations (ADR-0514)

`mfe1-mobile-entry.spec.mjs` covers the first bounded MFE1 navigation slice on
the real Console/Tasks production DOM: a 320px operator can switch between
My tasks and Start process via equally sized, 44px-minimum direct destinations,
with the correct current-page semantics; a `user`-only worker is **not**
offered operator-only Start (ADR-0209); an `operator` without the `user` role is not offered a task inbox shortcut; a selected phone task hides the
list-level navigation to avoid losing a partially entered form; desktop retains
the existing top bar without duplicated controls; auth-disabled mode follows
existing open-server navigation. The normal HTTP task/start routes remain the
server-side authority.

This is **not** proof that ordinary `user` principals can start processes:
they cannot under ADR-0209. Scoped self-service process starts need a separate
decision ([MFE1 issue #1467](https://github.com/pblumer/atlas/issues/1467)).
Real-device MFE0 checks, screen-reader/zoom evidence, field inspection BPMN,
and final MFE1 task completion/confirmation journeys are still outstanding.

## MFE1 mobile task completion receipt

`mfe1-mobile-completion.spec.mjs` adds five browser regressions against the
**real Tasks DOM and vendored form-js**, using a **mocked** safety inspection
task. At 320–390 CSS px, the UI keeps the editing form in place on validation
refusal, a server-side 403 and while an HTTP completion command is pending;
a second Ctrl/Enter during the pending command does not duplicate the POST.
Only a successful HTTP response provides a dismissible, accessible
`role=status` receipt naming the completed task. On mobile, completion
returns to the inbox rather than instantly selecting another task; desktop
retains the existing auto-advance behaviour. Any wizard continuation still
takes precedence.

These are **not** real-device tests, a persistently queryable receipt, an
offline retry protocol, or an end-to-end deployed BPMN safety-inspection
process. Unknown/lost responses remain failures to confirm and must not be
reported as successful. Recording those outcomes safely is an MFE5 design
gate. Device/zoom/accessibility acceptance stays open under MFE0 issue #1451.

## MFE1 compact phone work menu and foreground polling

`mfe1-mobile-work-shell.spec.mjs` is a regression for the first real iPhone
Safari feedback: a phone shows the app identity and a single **More** menu,
not a clipped desktop navigation bar with six utility controls. The menu
reuses role-filtered app destinations; a task-only user never gains the
operator's Start or Incidents links. One permitted mobile destination no
longer duplicates the page name in a 44px-tall strip. Desktop navigation is
unchanged (also covered by `console-menu.spec.mjs`).

While the tab is visible, read-only task and (for operators) incident status
queries run every ten seconds. Changing task snapshots refresh the inbox only
when no task, form or bulk selection is active, and the menu shows counts
without interpreting them as alarm acknowledgements. Polling pauses in hidden
tabs and refreshes on return; API failures are not an empty inbox. Tests
include new tasks, incident counts and open-task preservation using a
controlled clock, on the production DOM with mocked HTTP responses.

The 1024x768 landscape-tablet regression checks that the inbox uses a full-width folder strip plus a readable list/detail split (not the old fixed three-column 180/300/remaining squeeze); rotating to portrait and back retains the selected task. Start remains a real two-pane grid. This is Chromium geometry evidence, **not** real Android tablet acceptance.

`mfe1-self-start.spec.mjs` ([ADR-0516](../docs/adr/0516-scoped-authenticated-process-start.md))
holds the task user's Start view against a mocked server: Start is offered only when
`GET /api/v1/me/startable-processes` lists something, a process is picked by name and
application, its start form is filled and sent once (the POST body is checked), and the
answer is said — started with its reference, refused values with the data kept, a grant
revoked while the form is open, a replaced version, an expired session, a double tap that
sends one start, and a broken connection whose outcome is unknown. It runs at 320, 390 and
768px and on desktop, and checks that an operator keeps the operator Start view. What the
server allows is the Go tests' (`api/selfstart_http_test.go`); this is not device
acceptance either.

`mfe1a-start-grants.spec.mjs` ([MFE1A](../docs/planning/mfe1a-start-grant-administration.md))
holds the administrator's Start grants page against a mocked server with revisions,
conflicts and blockers: grants by name with the PUT body checked (ids and the revision
read), offered or not with the reason in words, a lost race (409) shown with nothing sent
twice, revocation only after a confirmation, the check of a person or group, the history,
grants whose process left the application and removed accounts, untrusted grants after a
failed save, nothing for non-administrators or an open server, 768px without sideways
scrolling, and the read-only mark in an application's Deployments tab for administrators
alone.

This is neither Web Push nor MFE3 alarm delivery/escalation. Playwright's
Chromium viewport checks cannot validate Safari, Android, real-keyboard/zoom
or field conditions. Record those separately under MFE0 issue #1451.

## MFE2 read-only mobile incident triage (ADR-0514)

`mfe2-mobile-triage.spec.mjs` verifies the first actual MFE2 UI slice at
320/390/768 CSS pixels and unchanged desktop Operations at 1280 px. It
mocks the real operator-only summary and bounded incident-list contracts;
non-operators and 401/403/expired sessions must show no incident metadata.
Cause selection may request only a specifically scoped `limit=10` read-only
sample. Long incident messages render as text, not HTML. Truncated summaries
must disclose ungrouped counts. No incident POST, repair, retry or alarm
acknowledgement may occur. Physical iOS/Android/screen-reader and foldable
acceptance remains open in MFE0 #1451; these Chromium tests do not replace it.
