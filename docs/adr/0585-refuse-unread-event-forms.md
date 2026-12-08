# ADR-0585: Refuse what atlas would pass over: several event definitions on one event, and a receive task that instantiates

- **Status:** Accepted (amended 2026-12-08: a third rule for `eventDefinitionRef`, see the amendment below)
- **Implementation:** Landed
- **Date:** 2026-12-08
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** how many definitions stored on running servers (atlas.blumer.cloud) carry one of the refused forms. The repository's own corpus (331 `.bpmn` files, scanned 2026-12-08) carries none, and nothing in the Modeler offers them, so the expected number is zero; it decides only the wording of the release note, not the decision, because a reload stays tolerant either way. The question whether `eventDefinitionRef` belongs to the same family is decided in the amendment.
- **Question checked:** 2026-12

## Context and problem statement

The classification of the conformance register on 2026-12-07 (#1811, #1812) left six
process-execution rows `unsupported`. None of them is refused. A model that uses one deploys
without an error and without a warning, on the deploy path and in the Modeler's validation, and
then runs differently from what it states:

1. **Several event definitions on one event** (rows EVT-07 start, EVT-13 intermediate catch,
   EVT-20 intermediate throw, EVT-30 boundary, EVT-41 end). In BPMN an event with more than one
   definition is a *Multiple* event: a catching one is triggered by any one of its triggers, a
   throwing one produces all of its results; with `parallelMultiple="true"` a catching one waits
   for all of them. atlas decodes each kind of definition into one field of the element's XML
   struct and compiles one of them by a fixed order of kinds; the others are dropped.
   `parallelMultiple` is never read. Two definitions of the same kind are decoded into the same
   field, attribute by attribute, so the later one's attributes overwrite the earlier one's
   (`encoding/xml` behaviour, checked with a probe on 2026-12-08). A message-or-timer start
   therefore starts only on one of the two; a message-and-signal end throws only one of the two.
2. **A receive task with `instantiate="true"`** (row ACT-22). In BPMN such a task creates the
   process instance when its message arrives. `xmlReceiveTask` has no field for the attribute;
   the task compiles as an ordinary receive task that waits once an instance has reached it, and
   a matching message creates nothing.

The register states all six as unsupported, and since #1814 the conformance report says that a
row on that list may be passed over silently. That is now truthful, but it is not a condition
anyone would choose: the author of such a model learns about the difference only from its
behaviour, if at all. It also blocks the CON2 acceptance criterion in the programme plan:
"unsupported modes have explicit negative fixtures". There is nothing for a negative fixture to
assert while the model is accepted.

What already exists and constrains the answer:

- **A rule added later must be a gate on deploy, not on load** (ADR-0177, ADR-0393). A stored
  definition that carries one of these forms must reload, with the problem logged, and run as it
  ran before.
- **The pattern exists.** ADR-0547 refused four sequence-flow shapes as stage-5 rules, with what
  stage 5 needed recorded at compile time beside the compiled graph and never read by the engine.
  The event-gateway kinds atlas does not run (`event-gateway.kind`, #804) work the same way: the
  compile keeps the gateway as what it has always run as and records what it was marked as, so
  stage 5 can refuse at deploy while a reload brings the definition back unchanged.
- **The Modeler shares stage 5.** `compiler.ValidateModel` and the deploy path run the same
  checks, so a stage-5 rule is shown in the Problems panel and enforced at deploy by one
  implementation.
- **Nothing in atlas produces these forms.** The Modeler's replace menu (bpmn-js, vendored) has
  no entry that creates a Multiple or Parallel Multiple event, as far as the strings in the bundle
  show, and the Modeler's panel offers `instantiate` only on event-based gateways. Such a model
  arrives by import or by hand.

The question: should atlas refuse these forms at deploy, and how, without changing what a stored
definition does on its next restart?

## Decision drivers

- **A model must not run differently from what it states without anyone being told.** A refusal
  is seen by the author who can change the model; a dropped trigger is seen by nobody until an
  instance fails to start or a result is missing.
- **An upgrade must not be an outage, and the definition that comes back must be the one that
  ran** (ADR-0177, ADR-0393). No repair of stored definitions.
- **Compile, don't interpret** (I5): checks at deploy time only; no change to `applyToState`, the
  WAL, any record format or the engine.
- **Truthful register.** An `unsupported` row should be refused with a located diagnostic, so
  that the CON2 negative fixture can pin it.
- **Small and reversible.** Implementing Multiple events can come later as its own CON6 slice; a
  refusal must not stand in its way.

## Considered options

1. **Leave and document.** Keep the six rows as `unsupported`, passed over silently, as the
   register and the report now say.
2. **Stage-5 errors, recorded at compile time.** Two rules, refused at deploy and in the Modeler,
   reported on reload through the existing ADR-0177 path; the compiled process is unchanged.
3. **Stage-5 warnings.** The same rules at warning severity: the deploy goes through, the author
   is told.
4. **Implement the Multiple and Parallel Multiple events, and the instantiating receive task.**
5. **Refuse at parse** (a plain compile error where the XML is read).

## Decision outcome

Chosen: **option 2**.

### The two rules

| Rule slug | Element | Fires when |
| --- | --- | --- |
| `event.multiple-definitions` | the event | a start, intermediate catch, intermediate throw, boundary or end event carries more than one event definition (any kind, including two of the same kind), or carries `parallelMultiple="true"` |
| `receive-task.instantiate` | the receive task | a receive task carries `instantiate="true"` |

Both are `SeverityError`, raised in `compiler.Validate`, so they arrive as a `ValidationError`
with a process. `Parse`, `ParseAll`, `ParseNamed` and `ValidateModel` refuse; `ReloadNamed`
returns the process and the problem, and `api.restoreDeployment` logs it under
`deployment.reloaded_with_problems`, as for every stage-5 rule (ADR-0177, ADR-0393).

`parallelMultiple="true"` is refused even on an event with one definition: the attribute states
that the event waits for several triggers, which atlas does not do, and on one definition it has
no meaning the author can have intended. `parallelMultiple="false"` and `instantiate="false"` are
the defaults and are accepted.

The messages name what the author can do instead:

- several definitions on a catching event: one event per trigger, behind an event-based gateway
  where the first one wins (within the flow), or several start events (at the start); for "all of
  them", a parallel gateway with one catch event per branch;
- several definitions on a throwing event: one throw event per result, in sequence;
- a receive task that instantiates: a message start event, followed by the task's work.

### What the compile records

Stage 5 sees the compiled graph, where only one definition is left. The parse therefore records,
per event, the number of event-definition children it found and whether `parallelMultiple` was
`"true"`, and, per receive task, whether `instantiate` was `"true"`. The record is deploy-time
data on the `CompiledProcess`, read by stage 5 only, like `defaultDeclaration` (ADR-0547) and
`eventGatewayKind`. Because `encoding/xml` decodes two definitions of one kind into one field,
the count cannot be read off the decoded structs; the parse counts the definition children of
each event element itself. How it counts (a capture of all child names next to the typed fields,
or a pass over the element's tokens) is an implementation choice, held to one condition: the
count must not change what is compiled.

The compiled process stays exactly as it is today: the same kind of definition is kept, by the
same order, with the same merged attributes. A stored definition that carries one of these forms
therefore reloads and runs on the next restart as it ran before; the log entry is what tells the
operator to change it.

### Conformance register and evidence

The six rows stay `unsupported`: a refusal is evidence of a truthful diagnostic, never of support.
Their limitations change from "deploys without a diagnostic" to "refused at deploy (rule …)".
The negative fixtures go into `conformance/normative_diagnostics_test.go`'s located table: one
model per event position for `event.multiple-definitions` (start, intermediate catch,
intermediate throw, boundary, end; two kinds and two of one kind; `parallelMultiple` alone), one
for `receive-task.instantiate`, each asserting rule, severity and element on the deploy and the
Modeler path. Reload tests in `compiler`, `conformance` and `api` show that a stored definition
with each form comes back with the problem and runs as before.

### Why not the other options

- **Option 1** keeps a model running differently from what it states, with no one told, and
  leaves CON2's acceptance criterion unmet. Its strongest form: nothing in atlas produces these
  forms, the corpus has none, so the gap is theoretical. But a model imported from another tool is
  exactly the case the conformance programme is for, and a refusal costs one rule each.
- **Option 3.** Its strongest form: no author is refused, so no import that worked yesterday
  fails today, and the author is still told. But the warning would accompany a deploy whose
  instances then lose a trigger; a warning that the author can deploy past turns the silent
  difference into an announced one and leaves the instances wrong. ADR-0547 rejected the same
  option for the same reason. It remains the fallback if the open question turns up stored models
  whose authors need warning before a refusal.
- **Option 4** is the real fix and is not ruled out. It is larger than it looks: a Multiple catch
  arms several subscriptions of different kinds as one waiting element, withdraws the others when
  one fires, and must recover from the WAL in between; a Parallel Multiple catch waits for all of
  them and needs a state for the ones already seen; an instantiating receive task needs message
  correlation onto an instance that does not exist yet (which ADR-0577 solved only for one gateway
  form). Each is a CON6 slice with its own ADR. The refusal is needed until then in any case, and
  it does not make any of them harder.
- **Option 5** has no process to bring back, so it is fatal on reload: the crash loop of
  ADR-0393, created on purpose.

### Consequences

- **Positive:** the six forms are refused where the author is watching, with an element and a
  rule; the register's six `unsupported` rows become truthful refusals with negative fixtures, and
  CON2's acceptance criterion holds for them.
- **Positive:** no engine, state, WAL or record-format change; the compiled process is identical.
- **Negative / trade-offs accepted:** a model that deployed yesterday is refused today on its
  next deploy. The release note must say so and name both slugs. A stored definition keeps
  running as before until it is redeployed; the reload log is the only signal (the ADR-0393
  asymmetry, accepted as in ADR-0547).
- **Negative:** a model with two definitions of the same kind, written deliberately as a
  redundancy, is refused although atlas could in principle run it as one. Such a model has no
  meaning in BPMN beyond the Multiple semantics, so the refusal is the honest answer.
- **Follow-ups / risks to watch:** `eventDefinitionRef` (open question above) is the same family:
  an event whose definition is only referenced runs today as a none event. It needs its own
  decision, because counting it changes which models count as "one definition". The wider
  question of a deploy warning for every element or attribute atlas does not read (the 37
  `partial` rows, mostly for that reason) is not decided here either.

### Delivery

One vertical PR after acceptance: the record in the compile, the two rules in
`compiler/validation.go`, compiler tests per position and form, the conformance fixtures and
register rows, reload tests in `compiler`, `conformance` and `api`, a sentence in the handbook where it
describes receive tasks and events, and a CHANGELOG entry under *Changed*. No Modeler code change is expected: the
Problems panel renders server problems generically, and both slugs are anchored to an element.

## Amendment (2026-12-08): a third rule for `eventDefinitionRef`

Decided by the programme owner on 2026-12-08, before the implementation, as the follow-up above
proposed.

**Context.** BPMN lets an event name an event definition declared at the root of the document
with an `eventDefinitionRef` child instead of writing it inside the event. atlas has no field for
it; the reference is never read. Checked on the implementation branch with the compiler on
2026-12-08, the effect depends on where the reference stands:

- a start, intermediate throw or end event with a reference and no definition of its own compiles
  as a *none* event and deploys without a word: a start event that states a timer starts at once,
  an end event that states a signal throws nothing;
- any event with a reference beside a definition of its own compiles with its own definition and
  ignores the referenced one, again without a word;
- an intermediate catch or boundary event with a reference alone is already refused, by the
  element-local check that it carries no trigger atlas runs. That message does not mention the
  reference; this amendment leaves it as it is. (The follow-up above said "runs today as a none
  event" for every event; for these two positions that was not accurate.)

**Decision.** A third stage-5 rule, on the same terms as the other two:

| Rule slug | Element | Fires when |
| --- | --- | --- |
| `event.definition-ref` | the event | a start, intermediate catch, intermediate throw, boundary or end event carries one or more `eventDefinitionRef` children |

It is `SeverityError`, raised in `compiler.Validate`, recorded at compile time by the same token
walk that counts the definitions, and reported on reload like the other two. The message tells the
author to write the definition inside the event. A reference is counted apart from the
definitions written inside the event, so it does not change which models count as "one
definition" for `event.multiple-definitions`: an event with one definition and one reference
gets `event.definition-ref` only. An event with two definitions and a reference gets both rules.

**Register.** No row names this form. It is recorded in the limitations and evidence of FLOW-14
(model validation), as a validation fact, not as a new row: the CON0 row set is frozen.

## Implementation notes (2026-12-08)

- `compiler/unreadforms.go`: the token walk (`elementUnreadForms`), the compile-time record
  (`recordUnreadForms`, read by stage 5 only) and the three checks (`checkUnreadForms`).
  The walk counts direct children in the BPMN namespace (or none) whose local name ends in
  `EventDefinition`, and `eventDefinitionRef` children apart; a child in a foreign namespace, or
  inside `extensionElements`, is not counted. `parallelMultiple` and `instantiate` are read
  case-insensitively, as `true` with surrounding space trimmed.
- The compiled process is unchanged; `TestUnreadFormsDoNotChangeTheCompiledGraph` and the reload
  tests in `compiler`, `conformance` and `api` pin that a stored definition runs as before.

## Links

- relates to ADR-0547 (stage-5 rules for forbidden shapes, recorded at compile time)
- relates to ADR-0177 and ADR-0393 (a rule added later is a gate on deploy, not on load)
- relates to ADR-0102 (receive tasks), ADR-0576 and ADR-0577 (instantiating and parallel
  event-based gateways)
- conformance register rows ACT-22, EVT-07, EVT-13, EVT-20, EVT-30, EVT-41
