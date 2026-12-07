# ADR-0582: A conditional start event reads the environment values the installation holds, and starts once each time its condition becomes true

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-06
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** whether a condition should also read the constants of the installation and of the application (`server.*`, `application.*`) and the process's own constants, which the clause counts as "static Process attributes"; whether a deploy whose condition is already true should start an instance rather than only record that it is; whether a running instance should be able to read the environment values as they are now, not as they were when it started; whether the history of an environment value should get a view of its own; and whether a value should expire when nobody reports it any more.
- **Question checked:** 2026-12

## Context and problem statement

Register row EVT-05 of the BPMN conformance programme is "Process-root Conditional Start".
atlas refused a conditional start event at the root of a process at deploy (rule
`start.conditional`): a condition reads variables, and before an instance exists there are
none. Conditions ran only inside an instance: a conditional intermediate catch, boundary
event or event subprocess (ADR-0137). It was the last row still `unsupported`; the owner
asked for it after ACT-12 (ADR-0578).

OMG BPMN 2.0.2 (formal/2013-12-09), clause 10.5.2, Table 10.84 "Top-Level Process Start
Event Types" (pp. 239–240), row *Conditional*:

> This type of event is triggered when a condition such as "S&P 500 changes by more than
> 10% since opening," or "Temperature above 300C" become true. The condition Expression for
> the Event MUST become false and then true before the Event can be triggered again.
> The Condition Expression of a Conditional Start Event MUST NOT refer to the data context
> or instance attribute of the Process (as the Process instance has not yet been created).
> Instead, it MAY refer to static Process attributes and states of entities in the
> environment. The specification of mechanisms to access such states is out of scope of
> the standard.

Table 10.95: for an executable process the condition is a `FormalExpression`. Clause 10.4.1:
"Timer and Conditional triggers are implicitly thrown. When they are activated they wait
for a time based or status based condition respectively to trigger the catch Event."
Clause 13.2: "A Process is instantiated when one of its Start Events occurs. Each
occurrence of a Start Event creates a new Process Instance".

Three things follow, and the third is left to the implementation:

1. The condition reads no instance data.
2. It is edge-triggered: false, then true, then it may start again. A condition that stays
   true starts one instance, not one per evaluation.
3. *What* it reads, "states of entities in the environment", and how those states reach
   the engine, is not specified.

atlas had nothing that could serve as the state of an entity in the environment. The
constants of the installation and of an application (ADR-0454, ADR-0456) are configuration:
read-only to a run, the server's replaced as a whole list by an administrator. Messages and
signals are occurrences, not states; nothing remembers them.

The question: **where does the state a conditional start reads live, what makes the engine
look at it again, and where does it remember that a condition is already true?**

## Decision drivers

- **Edge-triggered and durable.** "False and then true" is a fact about the past. It has to
  survive a restart, or a crash between two reports starts a second instance for one
  episode, or none.
- **One batch.** The report of a state, the evaluation, the record that the condition is
  now true and the creation of the instance must be written together (I2). Anything else
  can lose the start or double it.
- **Nothing reads the state that the run can write.** The clause rules out instance data;
  the state must come from outside.
- **Data-driven, not polled.** As for the conditional events inside an instance (ADR-0137):
  the engine evaluates because something changed, never on a clock.
- **Visible.** A person must be able to see what the installation holds, who reported it,
  and why a process did or did not start.
- **The invariants.** The value and the latch are events, folded by the one `applyToState`
  (I4, I6); the condition is compiled at deploy (I5).

## Considered options

The owner chose among three on 2026-12-06, with the example of a stock level `bestand`
that starts a reorder process when it drops below 20:

1. **An evaluation call** (what Camunda 7 offers as
   `RuntimeService.createConditionEvaluation().setVariables(…).evaluateStartConditions()`):
   a caller sends variables; every conditional start whose condition is true for them
   starts an instance with them. Nothing is held.
2. **Environment values the installation holds (chosen):** named values that external
   systems set through the API, MCP or the Console; a conditional start reads them as
   `environment.NAME`; every change evaluates the conditional starts again.
3. **The constants of the installation and the application** as the environment
   (`server.*`, `application.*`), evaluated again whenever they change.

## Decision outcome

Chosen: **option 2.** The installation holds *environment values*. A conditional start
event reads them under the namespace `environment`. A change of a value evaluates the
conditional starts in the batch of the change, and one that has become true starts an
instance in the same batch. The engine remembers, per process and start event, whether its
condition is met, so it starts again only after the condition was false in between.

### An environment value

- A **name** of letters, digits and underscores, starting with a letter, at most 64
  characters, case-sensitive: `bestand`, `temperatur`, `SP500_CHANGE`.
- A **value** in JSON: a number, a string, a boolean, an object or a list, at most 16 KiB
  as text. `null` is not a value; removing the value is.
- **Who set it and when.** The actor is the account id of the caller, which the Console
  resolves to a name, so the log carries no name; the time is the command's, frozen into
  the event (I6).
- At most 1000 values per installation.

A value is an **engine fact**, not a sidecar record: value type `EnvironmentValue`,
`IntentEnvironmentValueSet` and `IntentEnvironmentValueRemoved`, folded into a column
family of its own. The reason is the second driver: the latch and the creation of the
instance are engine events, and the value that decided them must be in the same log and
the same batch. A sidecar file would put the cause outside the log that holds its
consequence.

**A report of the value a name already holds writes nothing.** A sensor that reports every
minute would otherwise grow the log by a record a minute while nothing changes, and no
condition can change its answer on an unchanged value. The API answers such a report like
any other.

### What reads them

- A **conditional start event** at the root of an executable process. Its condition is
  compiled at deploy (FEEL, as every condition) and may read **only** `environment`
  (`environment.bestand < 20`). Any other free name is refused at deploy with the rule
  `start.conditional`, which until now refused every process-level conditional start: it
  would be instance data, which the clause rules out, and in atlas there is none at that
  moment. The message names what the condition reads.
- A conditional start event inside an embedded subprocess, which starts with a none start
  event, is not evaluated by anything; the Modeler marks it as not running.
- A missing value reads as null. `null < 20` is null, which is not true, so a condition over
  a value nobody has reported is not met.
- An evaluation that fails is not met, and the failure is recorded with the latch (below),
  so the Console can show it. There is no instance to put an incident on.
- Nothing inside an instance reads the environment as it is now. The instance a conditional
  start creates carries the values its condition reads as they were (below); everything
  else reads instance data as before.

### The latch

Value type `ConditionalStart`: `IntentConditionalStartMet` (the condition became true),
`IntentConditionalStartUnmet` (it became false, or its evaluation failed) and
`IntentConditionalStartCleared` (the newest version no longer has the start event). It
carries the key of the definition that evaluated it and, on `Met`, the key of the instance
it created. It is keyed
by the **process id and the start event's id**, not by the definition key, so a new version
of the process keeps the latch of the old one: redeploying a model while the stock is low
does not order a second time.

The evaluation of one start event:

| Condition now | Latch | What is written |
|---|---|---|
| true | not met | `Met`, and the instance is created in the same batch |
| true | met | nothing |
| not true | met | `Unmet` |
| not true | not met | nothing, unless the failure differs from the recorded one: then `Unmet` with the failure |

`Met` carries whether an instance was created. It is not created when the definition is
deactivated (ADR-0119): the latch is still set, so reactivating the definition while the
condition holds does not start the episode it slept through.

### When it is evaluated

- **On a change of an environment value**, every conditional start of the newest version
  of every deployed process is evaluated, in the batch that writes the value. There are
  few conditional starts and the change is rare compared with the instance traffic, so the
  set is not narrowed to the conditions that read the name; a condition that does not
  read it gives the answer it gave before and writes nothing.
- **On a deploy**, the new version's conditional starts are evaluated and the latch is
  brought in line, **without starting anything**. A deploy is not a change of the
  environment; a condition that is already true has not *become* true. A latch for a
  start event the new version no longer has is cleared. This is a command after the deploy,
  like the arming of timer starts (ADR-0051), and a reload does not repeat it: the log
  already holds what it decided.
- **On an undeploy** of the newest version, the process's latches stay; the next deploy
  brings them in line.
- Never on a clock.

### The instance it starts

- It starts **at the conditional start event** that became true (ADR-0226), like a message
  or signal start.
- It is seeded with one variable, `environment`: an object with the members its condition
  names (`environment.bestand` → `{"bestand": 15}`), as they were when it became true. The
  members are found at deploy by reading the condition's syntax tree for paths under
  `environment`; a condition that reads `environment` as a whole seeds every value.
- The creation is recorded by its definition and start element, as a signal start's is.

### The surfaces

- **REST:** `GET /api/v1/environment/values` lists the values, who set each and when, and
  for each conditional start: its process, the members it reads, whether it is met, and the
  last failure. `PUT /api/v1/environment/values/{name}` with `{"value": …}` sets a value;
  `DELETE` removes it. Reading is open to every signed-in caller, as the server constants
  are; writing requires the operator role, as publishing a message does, because a write
  can start instances of any process. That is no reach an operator lacks: starting an
  instance of any process by its id (`POST /api/v1/instances`) is the operator's already,
  and a self-service start grant (ADR-0516) is a person's way to a start form, not a
  ceiling on the operator. atlas has no route that broadcasts a signal from
  outside, which was the first comparison. A report of the value held answers
  `changed: false`; every answer lists the instances it started.
- **MCP:** `atlas_environment_values` reads, `atlas_set_environment_value` sets and
  `atlas_remove_environment_value` removes.
- **Console:** Operations → Diagnostics → *Environment values*: the list, a form to set and remove,
  and the conditional starts with their state. It is offered to the operator, the role
  the routes behind it ask for.

  > **Amended (2026-12-07).** The page first landed as a card on Admin → Engine, which only
  > an administrator is offered; an operator who is not one could set a value over the API
  > but not in the Console. It moved to Operations → Diagnostics, beside the buffered
  > messages, where the operator's other acts on the server are.
- **Modeler:** the conditional start event is offered at the root of a process; its panel
  edits the condition, and completion offers the names the installation holds under
  `environment.` and nothing else.
- **Handbook:** a recipe sets a value across the threshold and back, and the recipe test
  replays it on a real server.
- **Started by hand:** a process whose only start event is a conditional start can still be
  started by hand, like a message-only process (ADR-0035, ADR-0426); the instance then has
  no `environment` variable.

### Recovery

The value and the latch are events. Replay folds them through `applyToState` into their
column families; nothing is evaluated on replay (I4, I6). The created instance is the
ordinary creation chain. A restart between two reports changes nothing: the latch says
what the last evaluation decided.

### Scale-out

Environment values and latches are installation-wide state, like the index of signal
starts. In the standalone engine they live in the one partition's log. In a partitioned
deployment they have one owner partition, reached by a fixed routing key: every write is
sent there, every evaluation runs there, and every instance a conditional start creates is
created there. A condition can read two values only because both live on that owner; that
is the reason for one owner rather than routing by name. What this costs is that the
instances started by conditions begin on one partition, bounded by the rate of changes.
Nothing in this record reads another partition's state.

### Consequences

- **Positive:**
  - A process starts on a state of its environment, as the clause describes, and starts once
    per episode, across restarts and redeploys.
  - The cause of each start is in the log beside its consequence: who set which value,
    which condition became true, which instance it created.
  - The Console says why a process did not start: the value it reads, whether its condition
    is met, and the last failure.
- **Negative / trade-offs accepted:**
  - **A new kind of state.** Environment values are neither variables nor constants. They
    can be confused with the server's constants; the Console names the difference.
  - **Every change evaluates every conditional start.** Bounded by the number of conditional
    starts, which is small; if it is not, the members found at deploy narrow it.
  - **A deploy never starts.** A process deployed while its condition is already true waits
    for the next episode. The alternative is an open question.
  - **The log grows with the changes**, not with the reports; a value that changes every
    second grows it every second.
- **Follow-ups / risks to watch:**
  - Reading `server.*`, `application.*` and the process's own constants in a condition.
  - Expiry of a value nobody reports any more.
  - A history view of one value.

## Pros and cons of the options

### 1. An evaluation call
- Good: smallest; mirrors the only engine of the four surveyed that has the construct.
- Bad: atlas holds no state, so "false and then true" can only be judged on what a caller
  sends; a caller that reports the stock and another that reports the temperature reset
  each other's latch unless each condition is evaluated only on calls that carry all its
  inputs. A condition over two sources needs one caller that knows both.

### 2. Environment values the installation holds (chosen)
- Good: the state is visible, auditable and durable; conditions over values from different
  sources work; the evaluation is in the batch of the change.
- Bad: a new store, endpoints, Console page and Modeler support; a new concept beside the
  constants.

### 3. The constants as the environment
- Good: no new interface.
- Bad: constants are configuration, read-only to a run and, for the server's, replaced as a
  whole list by an administrator; they would become triggers. Nothing that measures a stock
  level or a temperature would report through them.

## What was measured

- Camunda 7 (7.x source, `DefaultConditionHandler`): conditional starts are evaluated only on
  an explicit call with variables; each call is evaluated on its own, without a latch.
- Flowable (6.x source, `EvaluateConditionalEventsOperation`): conditional events inside an
  instance only; no top-level conditional start was found.
- Zeebe and jBPM were not looked at for this construct; the survey has no case for the row.

## Links

- relates to [ADR-0137](0137-conditional-events.md) (conditional events inside an instance; the evaluation and its FEEL)
- relates to [ADR-0226](0226-start-events-are-triggers.md) (the start event that fires is the one that starts)
- relates to [ADR-0088](0088-signal-events.md) (signal start: an installation-wide index of start events)
- relates to [ADR-0051](0051-timer-start-events.md) (arming after a deploy, not on reload)
- relates to [ADR-0119](0119-deactivate-deployed-process.md) (a deactivated definition does not start)
- relates to [ADR-0456](0456-constant-namespaces.md) (namespaces read as `name.MEMBER`)
- amends [ADR-0429](0429-product-actions-are-commands-with-published-outcomes.md) §9 (a process-level conditional start was refused at deploy; now refused only when its condition reads anything but `environment`)
