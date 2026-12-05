# ADR-DRAFT: A sequential ad-hoc subprocess starts its entry activities one at a time, in document order

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-05
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** whether a form in which a performer selects the next activity should be added, which is what clause 13.3.5 describes and what the engine's own choice stands in for; whether a fork inside the container should run, with the engine holding back all but one of the activities it enables, instead of being refused at deploy; whether the order should also be carried in an attribute, should a modelling tool be found that rewrites the order of the elements in a file; and whether an intermediate event without an incoming flow should be armed for as long as the container runs, as the clause has it, rather than have a turn of its own.
- **Question checked:** 2026-12

## Context and problem statement

Register row ACT-12 of the BPMN conformance programme is "Ad-hoc Subprocess,
sequential ordering". atlas refused `ordering="Sequential"` at deploy (ADR-0138): it ran
an ad-hoc subprocess in the parallel ordering only, every entry activity at once.

OMG BPMN 2.0.2 (formal/2013-12-09) gives the construct in two places.

Clause 10.3.5, "Ad-Hoc Sub-Process" (pp. 179–180), Table 10.22:

- "ordering: AdHocOrdering = Parallel { Parallel | Sequential }: This attribute defines if
  the Activities within the Process can be performed in parallel or MUST be performed
  sequentially. The default setting is parallel and the setting of sequential is a
  restriction on the performance that can be needed due to shared resources. When the
  setting is sequential, then only one Activity can be performed at a time."
- "cancelRemainingInstances: boolean = true: This attribute is used only if ordering is
  parallel. It determines whether running instances are canceled when the
  completionCondition becomes true."
- Under the table: "The performers determine when Activities will start, what the next
  Activity will be, and so on."

Clause 13.3.5, "Ad-Hoc Sub-Process" (pp. 431–432), operational semantics:

- "At any point in time, a subset of the embedded Activities is enabled. Initially, all
  Activities without incoming Sequence Flows are enabled. One of the enabled Activities is
  selected for execution. This is not done by the implementation but usually by a Human
  Performer. If the ordering attribute is set to sequential, another enabled Activity can
  be selected for execution only if the previous one has terminated."
- "After each completion of an inner Activity, a condition specified through the
  completionCondition attribute is evaluated: If false, the set of enabled inner
  Activities is updated and new Activities can be selected for execution. If true, the
  Ad-Hoc Sub-Process completes without executing further inner Activities."
- "When an inner Activity with outgoing Sequence Flows completes, a number of tokens are
  produced on its outgoing Sequence Flows. […] An inner Activity is now enabled if it has
  either no incoming Sequence Flows or there are sufficiently many tokens on its incoming
  Sequence Flows".
- "To have any meaning, Intermediate Events will have outgoing Sequence Flows and they
  can be triggered multiple times while the Ad-Hoc Sub-Process is active."

The text leaves the choice of the next activity to a performer and says the
implementation does not make it. atlas has nothing a performer could choose with: no
interface that offers the enabled activities of a container and records which one was
picked. The parallel ordering never needed one, because there every entry activity is
started (ADR-0138). The sequential ordering needs an order from somewhere.

## Decision drivers

- Only one activity of the container may run at a time. That is the one thing Table
  10.22 requires of the sequential ordering.
- The order has to be something an author can see and change. An order that depends on
  how the compiler happens to sort elements is neither.
- No state outside the log (invariants I2, I4), and nothing new in the record format
  where an existing mechanism does.
- A model that asks for two activities at once inside such a container should be told so
  at deploy, not run with the restriction quietly dropped.

## Considered options

For the order:

1. Leave it refused.
2. The order of the document: the entry activities start in the order the file states
   them (chosen).
3. The position in the diagram: left to right, top to bottom.
4. A performer selects: an interface offers the enabled activities, and a person or a
   caller picks.
5. An explicit attribute on each activity that carries its turn.

For where the container remembers how far it has come:

- a. A variable in the container's scope (chosen).
- b. A field of the element instance record.
- c. Nothing: derive it from which entry activities have run.

## Decision outcome

Options 2 and a.

### The reading

`ordering="Sequential"` restricts how many activities run, not which one comes next.
The text gives the choice of the next one to a performer. atlas makes that choice
itself, by a rule fixed at deploy. An engine that always picks the first enabled activity
in a known order runs one of the executions the text allows: every activity it starts
was enabled, and none starts before the previous one has ended. It does not offer the
other executions the text allows. The register row is therefore `partial`, and the guard
of the register pins it there.

What atlas takes from the text as it stands:

- The activities enabled on entry are those without an incoming sequence flow.
- Sequence flows inside the container order what they connect, as anywhere else.
- The completion condition is weighed after each inner activity, and once it is true no
  further inner activity is executed.
- `cancelRemainingInstances` has no meaning in the sequential ordering.

### What runs

The compiler sorts the entry activities of a sequential container by the order in which
their elements open in the document. Before, the order was that of the compiled nodes,
which is grouped by element type and says nothing an author wrote. The parallel ordering
keeps its order: there it is not observable in what runs.

On entry the container starts the first entry activity and records position 1. A turn
is the entry activity and everything its sequence flows lead on to. When the scope has
nothing running and no token on its way, the turn has ended: the container starts the
next entry activity and records the next position. After the last turn it completes.

So in

```
research        write ──▶ edit        refs
```

written in that order, the activities run as research, write, edit, refs: edit belongs
to the turn of write. This is a choice among enabled activities. When write has
completed, edit is enabled by the token on its incoming flow and refs is enabled as an
activity without one. atlas takes the one the flow leads to.

The completion condition is weighed after each inner activity, as in the parallel
ordering. When it is true the container completes and nothing further starts. That
includes what a sequence flow would have started next: if the condition is true as write
completes, the flow to edit has been taken but edit is not activated. The engine drops
the pending activation and completes the container. Without this the successor started
inside a container that had already completed.

An interrupting event subprocess inside the container ends the sequence. Its handler
runs, the turns that had not come are left out, and the container completes when the
handler has ended.

An activity of the container runs once for each time the container is entered. The text
allows an activity to be performed several times; atlas does not, in either ordering
(ADR-0138).

### The position

The container keeps the position of the entry activity whose turn it is in a variable of
its own scope, `adHocPosition`, counted from 1. It is written by the container, in the
batch that starts the activity, and is dropped with the scope when the container
completes. A multi-instance loop keeps `loopCounter` the same way.

Being a variable it is folded back on recovery like any other, it can be read by the
completion condition, and it shows in the instance's variables. It can also be written:
an activity inside the container that hands back a value under this name sets the
position. A value that is no position among the entries ends the sequence. A value that
is one is taken, so a write can repeat or skip turns. The compiler warns about a model
that declares such a write in a process with a sequential container
(`adhoc.position-written`). It cannot see what a worker hands back with a job.

### What is refused at deploy

| Model | Finding |
|---|---|
| a parallel, inclusive or complex gateway with more than one outgoing flow inside the container | `adhoc.sequential-concurrency` |
| an activity or event inside it with more than one outgoing flow | `adhoc.sequential-concurrency` |
| a non-interrupting boundary event on an activity inside it | `adhoc.sequential-concurrency` |
| a non-interrupting event subprocess inside it | `adhoc.sequential-concurrency` |
| an agent-driven container (ADR-0253) with `ordering="Sequential"` | compile error on the container |

Each of the first four would put a second activity beside a running one. atlas starts
the next entry activity when the scope is empty. It does not hold back a token that a
fork inside the scope has produced. The text does not forbid these models: under clause
13.3.5 a fork enables two activities and a performer takes them one after the other. An
engine that queued enabled activities could run them. atlas refuses them instead, which
is the second reason the row is `partial`.

The rule looks at the container's own children. What is nested in an embedded
subprocess inside the container is one activity of the container and may fork inside
itself.

An exclusive gateway, an interrupting boundary event, an interrupting event subprocess
and a compensation boundary event are accepted.

### Events without an incoming flow

An intermediate catch event without an incoming flow is an entry of the container, as in
the parallel ordering (ADR-0138). In the sequential ordering it has a turn: the
container waits for the event, and the next entry activity starts when what the event
led to has ended. The text has such events triggered any number of times while the
container is active, beside whichever activity runs. atlas does not do that in either
ordering.

### Recovery, fork and migration

- Recovery: the position is a variable event in the log; `applyToState` folds it as it
  folds any variable. The decision to start the next activity is made while processing
  and appended as events (I2).
- Fork (ADR-0389): a forked instance cannot resume inside a subprocess. It resumes at the
  container, which is entered anew and starts at position 1.
- Migration (ADR-0162): the position is a number, and after a migration it counts in the
  order of the target version. If that version has fewer entry activities than the
  position says, the sequence has ended. A migration between versions that order the
  entry activities differently can therefore skip or repeat a turn. Nothing checks this.

### The modeler

The order is in the file and not in the picture: a file lists its elements in the order
they were drawn. So:

- The panel of an ad-hoc subprocess offers three ways its activities start: all at once,
  one after the other, or an agent decides. The second writes `ordering="Sequential"`.
  The setting for `cancelRemainingInstances` is not offered with it.
- Each entry activity of a sequential container carries its turn as a number on the
  middle of its left edge, where a flow would arrive if one led to it. The panel of the
  container lists the same order.
- An entry activity has a field "Position in the order". Choosing another position moves
  the element in the document, among the places the entry activities hold; the other
  elements stay where they were written. It is one step of the undo history.
- The instance view shows the same numbers with a state: done, running, pending, or
  skipped for a turn that never started because the container ended first. The state is
  read from the instance's history: the latest run of the container and the entry
  activities started since. With several runs of one container in an instance it shows
  the latest.

### A defect found on the way

A compensation handler inside an ad-hoc subprocess has no incoming flow and was taken
for an entry activity. In the parallel ordering it was started on entry and again when
its activity was compensated. It is no entry activity now, in either ordering, and runs
when its activity is compensated (ADR-0103).

### What is not changed

- The parallel ordering, apart from the compensation handler above.
- The agent-driven container (ADR-0253).
- When a container without a completion condition completes: when every entry activity
  has had its turn and the scope is empty.

### Consequences

- Good: the order is deterministic, it is in the model, and it is visible and editable
  where the model is edited.
- Good: no new record type, no new field in a stored record, no state outside the log.
- Bad: the order depends on where an element stands in the file. A tool that rewrote
  that order on save would change what runs. The modeler of atlas keeps it (the end-to-end
  test moves an element and reads the exported file). Other tools were not looked at.
- Bad: one more name a model must not write, guarded by a warning that sees declared
  writes only.
- Bad: a turn cannot be told from the picture without the numbers.

### What was measured

The reference engine of the differential suite, `bpmn-engine` 26.0.6 (`bpmn-elements`
18.1.2), was run once by hand on 2026-12-05, with user tasks:

| Model | atlas | bpmn-engine | |
|---|---|---|---|
| entries `zeta`, `alpha`, `mid` in that document order | `zeta`, `alpha`, `mid`, one waiting at a time | the same | agree |
| `research`, `write` → `edit`, `refs` | `research`, `write`, `edit`, `refs` | the same | agree |
| the same, completion condition true as `write` completes | `edit` and `refs` do not start | `edit` has been entered and waits; `refs` does not start | differ |

So that engine also takes the document order and one activity at a time. In the third
row atlas follows "completes without executing further inner Activities"; the reference
has entered the successor before the condition is weighed. A test of the differential
suite compares which activities ran in the second row. The order is not in a test: the
suite's projection is a set.

With script tasks, which the reference runs to their end as they are entered, it did not
start the third of three entries. That was seen and not looked into.

### What was not measured

Camunda 7, Zeebe, Flowable and jBPM were not run on this construct, and the engine survey
has no case for the row. Nothing here says what they do with `ordering="Sequential"`.
Whether modelling tools other than the modeler of atlas keep the order of the elements in
a file on save was not looked at either.

## Pros and cons of the options

### 1. Leave it refused

- Good: nothing to get wrong, and no order to explain.
- Bad: the row stays unsupported, although one activity at a time is easy to keep.

### 2. Document order (chosen)

- Good: deterministic, needs no new interface, and is in every BPMN file.
- Good: the independent reference engine does the same.
- Bad: not visible in the diagram without help, and dependent on a property of the file
  that the standard gives no meaning.

### 3. Position in the diagram

- Good: what a reader sees is what runs.
- Bad: the diagram interchange is optional and is not read by the compiler. Moving a
  shape to tidy a picture would change the execution, and "left to right, top to bottom"
  needs a tie-break that no reader would predict.

### 4. A performer selects

- Good: it is what the text says. Every execution the text allows could happen.
- Bad: it needs an interface that offers the enabled activities, a record of each
  selection, permissions for it, and an answer to who selects when nobody does. None of
  that exists. The agent-driven container (ADR-0253) is the one place where something
  selects, and there a model does.
- It is not ruled out: the engine's fixed order could later become what runs when no
  selection is made. It is an open question of this record.

### 5. An explicit attribute per activity

- Good: independent of the order in the file, and explicit in the XML.
- Bad: an extension other tools neither show nor keep in step. With the document order
  beside it there would be two orders, and a rule for gaps, duplicates and activities
  without the attribute.
- It would be the answer if a tool were found that reorders elements. It is an open
  question of this record.

### a. A variable in the scope (chosen)

- Good: uses the variable events, their recovery and their display as they are. The
  precedent is `loopCounter`.
- Bad: writable from inside the container.

### b. A field of the element instance record

- Good: not writable by a model.
- Bad: a change to a stored record and its codec for one construct, and nothing would
  show the position without further work.

### c. Derive it

- Good: nothing to store.
- Bad: the state keeps no list of which elements of a scope have run. It would have to be
  read from history, which the engine does not consult while processing.

## Links

- OMG BPMN 2.0.2, clause 10.3.5 "Ad-Hoc Sub-Process" (pp. 179–181, Table 10.22) and
  clause 13.3.5 (pp. 431–432)
- ADR-0138 (ad-hoc subprocesses), ADR-0253 (agent-driven container), ADR-0103
  (compensation), ADR-0074 (subprocess scopes), ADR-0389 (fork), ADR-0162 (migration),
  ADR-0177 (stage-5 rules)
- Register row ACT-12; conformance scenarios `adhoc-sequential-every-entry` and
  `adhoc-sequential-condition`; `conformance/differential/README.md`, section
  "Sequential ad-hoc subprocess"
