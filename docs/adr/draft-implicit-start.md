# ADR-DRAFT: A process or sub-process without a start event starts at its activities without an incoming flow

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-04
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** whether a process without a start event should run without declaring `isExecutable="true"`; whether an activity without an incoming flow should also start beside a start event, as two sentences of the text read literally; and whether a gateway without an incoming flow should be an entry. This record answers no, no and no, and says why.
- **Question checked:** 2026-12

## Context and problem statement

The engine survey of the BPMN conformance programme has a case
`activity-without-incoming`: two tasks `z → y`, no start event, no end event. atlas
refused the model: "no executable <process> (a process needs a start event)".

OMG BPMN 2.0.2 (formal/2013-12-09) does not need one:

- Clause 10.5.2 (p. 238): "A Start Event is OPTIONAL: a Process level—a top-level
  Process, a Sub-Process (embedded), or a Global Process (called Process)—MAY (is NOT
  REQUIRED to) have a Start Event."
- Clause 10.5.2 (p. 238): "If a Start Event is not used, then the implicit Start Event
  for the Process SHALL NOT have a trigger."
- Clause 10.5.2 (p. 245): "When a Start Event is not used, then all Flow Objects that do
  not have an incoming Sequence Flow SHALL be the start of a separate parallel path."
  and "Each path will have a separate unique token that will traverse the Sequence
  Flow."
- Clause 13.3.4 (p. 430): "The Sub-Process has either a unique empty Start Event, which
  gets a token upon instantiation, or it has no Start Event but Activities and Gateways
  without incoming Sequence Flows. In the latter case all such Activities and Gateways
  get a token."
- Clause 10.5.2 (p. 238): "If there is an End Event, then there MUST be at least one
  Start Event."

Reading the code for the case showed a second defect of the same kind, one level down.
A sub-process without a start event did deploy, and when a token reached it, it found
no entry, treated its scope as empty and completed at once. Its content never ran and
nothing said so.

Three places held the rule "a process is what has a start event":

- `ParseAll` and the dry run skipped a `<process>` without a start event as a black-box
  pool, and refused the model when no process was left.
- `compileProcess` refused a process without a root start event.
- The builder grouped a sub-process's entries from its start events only.

## Decision drivers

- The text, where it is clear.
- **A pool that is only drawn must stay a drawing.** In a collaboration the partner's
  pool is often sketched as a few tasks without events. Today it is skipped. If every
  start-less process with a task became executable, such a sketch would deploy as a
  second process the next time its model is deployed, and any element atlas cannot
  compile in it would fail the whole deploy.
- No behaviour change for a model that has a start event.
- A rule added later gates a deploy, never a reload (ADR-0177, ADR-0393).
- I1, I4, I5: the entries are found once by the compiler; the runtime reads a slice.

## Considered options

1. Leave it; record a deviation.
2. Implicit start for every process without a start event.
3. Implicit start for a process that declares `isExecutable="true"`; always for a
   sub-process.
4. As 3, and also start every activity without an incoming flow beside a start event.

## Decision outcome

Chosen option: **3**.

### What starts

A level without a start event starts at its **entry activities**: the activities of
that level that are the target of no sequence flow. Each gets its own token when the
level is instantiated. A level is the process root or an embedded sub-process.

Not an entry:

- a compensation handler and an event sub-process: the text excepts both (p. 238);
- a boundary event: it belongs to its host;
- an activity that has an incoming flow;
- **a gateway.** A gateway without an incoming flow stays the deploy error it is
  (`gateway.no-incoming`). The text gives it a role here (pp. 288 and 430) and says
  elsewhere that an event-based gateway starting a process "is the only scenario where
  a Gateway can exist without incoming Sequence Flows" (p. 440). The join side of every
  gateway in atlas counts tokens per incoming flow; a gateway with none has not been
  thought through and is not needed to start a level. A limit, recorded on FLOW-01;
- **an event.** An intermediate event "MUST be a target of a Sequence Flow" (p. 258),
  and a catching link event is reached by its throw.

The compiler stores the entries where the start events would be: `StartEvents()` for
the root, `ScopeStartEvents(id)` for a sub-process. Every reader of them — the create,
a call activity, reachability — finds entries without knowing which kind they are.
`ImplicitStart()` tells the two apart for the three readers that care:

- the create seeds every entry (`startElementsFor` does not filter for none starts);
- several entries are not several triggers, so a create by hand and a call activity
  are not refused as ambiguous (`UntriggeredStartAmbiguous`, ADR-0426);
- the catalogue's entry-point lookup answers "can be started by hand" (ADR-0425).

An entry that is multi-instance starts as its body, as it does when a flow reaches it.
The same is now true for the first element of a sub-process, which until now could
only be a start event.

### Which process without a start event is one to run

A process with a start event is compiled, as before, whatever `isExecutable` says or
omits. **A process without a start event is compiled only when it declares
`isExecutable="true"`.** Otherwise it is what it was: a black-box pool, skipped, and a
model that holds nothing else is refused with the message it always got, extended by
the way out.

The attribute left out is therefore read in two ways: as true for a process that has a
start event, and as no statement for one that has not. That is not elegant. The reason
is the second decision driver: the start event has been atlas's sign of intent, and
where it is missing something else has to carry the intent. The text does not settle
what the missing attribute means: the schema gives it no default, and clause 10.9
(p. 308) speaks in one sentence of a value that "defaults to false" and in the next of
one that "defaults to true". Camunda 7 and Zeebe are known to leave aside or refuse a
process that is not declared executable; that was not measured here, because the
survey's dialects all write the attribute.

A sub-process has no such attribute and no such doubt: it starts at its entries.

### What is refused at deploy

- `scope.end-without-start` (error): an end event on a level that has no start event.
  Clause 10.5.2 forbids it. Without the rule the model would run — entries start, the
  end event ends a path — so the rule is not there to prevent a hang; it is there
  because the text says MUST and ADR-0547 set the line that atlas refuses the shapes
  the text forbids. For a sub-process this refuses a model that deployed before (and
  whose sub-process never ran its content).
- `process.no-entry` (error): no start event and no entry activity. An instance would
  hold no token and never end.

Both gate a deploy. A reload compiles without the gate, so a stored definition loads;
one whose sub-process has no start event starts running that sub-process's content
from the reload on.

### What is not changed

**An activity without an incoming flow beside a start event is still not started.**
Two sentences read literally say it should be: "If the Activity does not have an
incoming Sequence Flow, then the Activity MUST be instantiated when the Process is
instantiated" (clause 10.3, p. 151) and "All Flow Objects that do not have an incoming
Sequence Flow ... SHALL be instantiated when the Process is instantiated" (clause
10.5.2, p. 238). Neither is conditioned on the absence of a start event. Two others
are: p. 245 ("When a Start Event is not used, then ...") and p. 430 ("either a unique
empty Start Event ... or it has no Start Event but ..."). atlas follows the second
pair. A task left unconnected in a diagram that has a start event is, in practice, a
task somebody has not wired up yet; starting it with every instance would run work
nobody asked for, and the model would change its meaning with this release. atlas
reports it as unreachable, as before. Recorded as deviation DEV-05, because the
literal reading exists and a careful reader may hold it.

### Consequences

- **Positive:** the survey case runs: z, then y, then the instance ends. A sub-process
  without a start event runs its content.
- **Positive:** nothing changes for a process with a start event; the create reads one
  flag more. Seeding is part of the create command and recorded as events, so a
  restart finds the tokens and seeds nothing again (I4); a restart test covers the
  root and the sub-process.
- **Negative / trade-offs accepted:** a sub-process without a start event behaves
  differently from the next reload on: it runs what it skipped. That is the
  correction. A model that has such a sub-process *and* an end event in it no longer
  deploys. The owner stated on 2026-12-04 that there are no production installations
  to consider.
- **Negative / trade-offs accepted:** `isExecutable` left out means two things. The
  modeler's panel shows "executable" as ticked when the attribute is missing; for a
  process without a start event the author has to tick it again to write `true`. Not
  changed here.
- **Negative / trade-offs accepted:** a process without a start event has no trigger,
  so no message, timer or signal starts it; that is what the text says of the implicit
  start event.
- **Follow-ups / risks to watch:** the three open questions above. Views that draw an
  instance's path from its start event were not looked at; an instance of such a
  process has no start-event entry in its history. atlas accepts a level with a start
  event and no end event, which clause 10.5.3 (p. 246) forbids ("If there is a Start
  Event, then there MUST be at least one End Event"); not touched here, because
  refusing it would refuse a great many models and deserves its own decision.

## Pros and cons of the options

### 1. Leave it; record a deviation
- Good: no change.
- Bad: the text is plain, and the sub-process half is not a deviation but a silent
  loss of work.

### 2. Implicit start for every process without a start event
- Good: one meaning for the missing attribute; closest to the text.
- Bad: every sketched pool becomes a deployed process, and a sketch atlas cannot
  compile fails the deploy of the process beside it.

### 3. Only when declared executable (chosen)
- Good: no existing model changes its meaning at the process level; the author says
  what is meant with the attribute the text provides for it.
- Bad: two readings of a missing attribute; one step more for the author.

### 4. Also beside a start event
- Good: the literal reading of pp. 151 and 238.
- Bad: contradicts pp. 245 and 430, and starts every unconnected task in every
  existing model.

## Links

- relates to [ADR-0074](0074-embedded-subprocesses.md): the sub-process scope and its entries
- relates to [ADR-0138](0138-adhoc-subprocesses.md): entry activities, the same notion for the ad-hoc sub-process
- relates to [ADR-0426](0426-an-untriggered-create-never-seeds-several-start-events.md): the ambiguous create that an implicit start is not
- relates to [ADR-0547](0547-refuse-forbidden-sequence-flow-shapes.md): refusing what the text forbids
- relates to [ADR-0177](0177-reload-skips-the-deploy-gate.md) and [ADR-0393](0393-a-rule-added-later-is-a-gate-on-deploy.md): a rule gates a deploy, not a reload
- evidence: `conformance/survey/` case `activity-without-incoming`
