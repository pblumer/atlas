# ADR-DRAFT: A non-interrupting conditional boundary event or event subprocess fires once each time its condition becomes true

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-07
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** whether the clause text for boundary events and event subprocesses, which says only that the event is triggered when its condition "becomes true", is meant to require a false phase between two triggers the way Table 10.84 says for the conditional start, or whether another reading (fire on every write while true) is defensible; whether an instance migration should re-evaluate the latch of a conditional whose condition the target version changed; and whether a condition should be re-evaluated on anything but a write of an instance variable.
- **Question checked:** 2026-12

## Context and problem statement

Register rows EVT-27 ("Boundary Conditional interrupting/non, repeatability") and EVT-32
("Event Subprocess Conditional non-interrupting repeat") of the BPMN conformance programme
were `partial`. ADR-0137 shipped conditional events with a deliberate subset: a
non-interrupting conditional boundary event takes its outgoing flow and is consumed, and a
non-interrupting conditional event-subprocess trigger completes and is not re-armed. Both
therefore fire **once per arm**. A second false→true of the condition while the host
activity or the scope still runs does nothing. ADR-0137 named the missing piece itself: a
durable flag on the armed element instance that says what the condition was when last
evaluated.

What the standard says, and what it does not:

- OMG BPMN 2.0.2, clause 10.5.2, Table 10.84, row *Conditional* (top-level start event)
  says the condition "MUST become false and then true before the Event can be triggered
  again". ADR-0582 implements that for the process-level start.
- For the conditional boundary event and the conditional start of an event subprocess, the
  clause describes the trigger as the condition becoming true. I have not found a sentence
  that states the false-then-true rule for these positions as explicitly as Table 10.84
  does. **This record applies the start-event rule to them by analogy.** That is an
  interpretation, not a quotation, and it is the record's open question.
- A non-interrupting boundary event, by its definition, leaves the host running and may be
  triggered again while the host runs (ADR-0236 implements this for message and signal).
  An event subprocess with a non-interrupting start may run several times concurrently
  (ADR-0508).

Taken together, "once per arm" is narrower than the standard's non-interrupting semantics,
and "on every write while true" contradicts the only sentence the standard has on repeated
conditional triggering. Once per false→true is the reading that satisfies both.

## Decision drivers

- **Deterministic replay (I1, I4).** Whether a write fires the event must follow from the
  log, not from in-memory state that a restart loses.
- **Re-check stays transient (I6).** The ADR-0137 re-check is a live-only follow-up and must
  stay one. What it decides has to be written as events in the batch that decided it.
- **No new cleanup path.** Whatever records the latch must disappear when the boundary or
  trigger is disarmed, through the disarm paths that already exist.
- **Existing records unchanged.** No production installation exists, but a record format
  change that rewrites every element instance would still cost replay compatibility in
  tests and archives for no gain.

## Considered options

1. **A latch byte on the element instance** (`ConditionMet`), moved by a new element event
   `ConditionLatched`, with the boundary and the trigger staying armed after a fire.
2. **A separate latch column family**, keyed by element-instance key.
3. **Fire, complete, and re-arm a fresh instance**, evaluating the fresh instance only on the
   next write.
4. **Keep once per arm** and document it as a deviation.

## Decision outcome

Chosen option: **1, a latch byte on the element instance**, because it is the only option
that is correct across a restart without a second cleanup path.

How it works:

- `ElementInstanceValue.ConditionMet` (`model/value.go`) is a `uint8` appended after
  `EventGatewayKey`. It is encoded **only when non-zero**, so every existing record, and every
  element instance that is not a latched conditional, stays byte-identical.
- `recheckConditionals` (`engine/conditional.go`) asks `armedConditionOf` for the condition
  and whether it **repeats**: true for a non-interrupting conditional boundary or event-
  subprocess trigger, false for the interrupting forms and the intermediate catch.
  - Not repeating: unchanged from ADR-0137. If the condition holds, the element is driven to
    `Completing`.
  - Repeating, condition holds and latch clear: append `ConditionLatched` with the latch set,
    then drive the element to `Completing`.
  - Repeating, condition false and latch set: append `ConditionLatched` with the latch clear.
  - Otherwise nothing is written.
- `applyToState` (`engine/apply.go`) handles `ConditionLatched` by storing the element
  instance. It is neither a visit nor a step, so element statistics and the step history do
  not move.
- `boundaryEventBehavior.OnCompleting` (`engine/behavior.go`) takes the outgoing flows of a
  non-interrupting conditional boundary and returns without completing it, as ADR-0236 does
  for message and signal. `eventSubProcessStartBehavior.OnCompleting` activates a handler
  run for a non-interrupting conditional trigger and returns without completing the trigger.
  Both stay armed and are disarmed by the existing paths when the host or the scope ends.

Example (conformance scenario `boundary-conditional-repeating`): a user task "Store goods"
with a non-interrupting boundary "Above 8 °C" (`temperature > 8`). The writes 9, 10, 6, 12
give: fire (latch set), nothing (still true), latch cleared (false), fire (latch set). The
path shows "Alarm raised" twice. Scenario `event-subprocess-conditional-repeating` shows the
same for an event subprocess: two runs.

### Why the latch must be an event and not a field computed on the fly

If the latch were held only in memory, a restart between the write of 9 and the write of 10
would rebuild the armed boundary with no latch, and the write of 10 would fire a second time
although the condition never became false. If the latch were not written when the condition
becomes false, a restart between the writes of 6 and 12 would keep the latch set, and the
write of 12 would be missed. `TestConditionalBoundaryLatchSurvivesRecovery` and
`TestConditionalBoundaryLatchClearedBeforeRestartFiresAfter` cover both cases.

### Consequences

- **Positive:** EVT-27 and EVT-32 match the standard's non-interrupting semantics under the
  reading above. Interrupting forms and the intermediate catch behave exactly as before. No
  existing record changes. The latch disappears with the element instance.
- **Negative / trade-offs accepted:** every write that crosses the condition in either
  direction costs one extra element event. A write that does not cross it costs nothing.
  Conditions are still re-evaluated only when an instance variable is written, as ADR-0137
  decided ("never on a wall-clock tick"). A condition that reads `now()` or `today()` can
  become true while no variable changes; it fires at the next write, not at the moment it
  became true. That holds for every conditional event, interrupting or not, and is not
  changed here. The latch itself stays deterministic on replay because what the condition
  was is written as an event, not recomputed.
- **Follow-ups / risks to watch:**
  - Migration (`state/tx.go` `MigrateInstance`) copies the element instance and with it the
    latch. If the target version changes the condition, the latch may describe the old
    condition until the next write re-evaluates it. That delays at most one fire by one
    write; it is listed as an open question rather than fixed here.
  - If conditions inside an instance should ever react to time or to environment values
    without a variable write, "re-evaluate on variable write" is no longer enough, and this
    record must be revisited together with ADR-0137.

## Pros and cons of the options

### Option 1 — latch byte on the element instance
- Good: correct across a restart; cleanup comes free with the element instance; no existing
  record changes; one new intent.
- Bad: one extra event per crossing.

### Option 2 — separate latch column family
- Good: the element-instance record stays untouched.
- Bad: every disarm path (host completion, interruption, scope termination, cancellation,
  migration) would need to delete the latch, or latches would leak. That is several new
  places to get right for no behavioural gain.

### Option 3 — complete and re-arm a fresh instance
- Good: no new state.
- Bad: the fresh instance does not know the condition was already true. It either fires at
  once while the condition still holds (wrong), or needs to wait for the next write and then
  fires on any write while true (wrong). ADR-0236 also shows that a replacement instance
  queued as a command leaves a window in which a completing host disarms the old instance
  and misses the new one.

### Option 4 — keep once per arm
- Good: no work.
- Bad: leaves EVT-27 and EVT-32 `partial` and contradicts the meaning of non-interrupting.

## Links

- amends ADR-0137 (conditional events): the non-interrupting forms now repeat.
- follows ADR-0236 (non-interrupting message and signal boundaries stay armed).
- relates to ADR-0582 (the process-level conditional start and its latch).
- relates to ADR-0508 (concurrent runs of a non-interrupting event subprocess).
- relates to ADR-0429 (product actions; its note that repeated crossings need a loop is
  amended).
