# ADR-DRAFT: Release inclusive joins that hung before the re-check, by operator action

- **Status:** Proposed
- **Implementation:** Not started
- **Date:** 2026-12-02
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** how many running instances on production installations are hung this way.
  The number does not change the mechanism below, but it decides whether the listing is worth a
  Console view in the first increment or whether the API and MCP tools are enough.
- **Question checked:** 2026-12

## Context and problem statement

Before ADR-0551 part 1, atlas checked an inclusive join's firing rule (OMG BPMN 2.0.2 Table 13.3)
only when a token arrived at the join. A join whose remaining branch ended elsewhere, was
interrupted by a boundary event or left on a flow outside the join's reach therefore waited for an
arrival that never came, and its instance never completed.

Part 1 re-checks a parked join whenever a token leaves its instance (`IntentJoinRecheck`). That
fixes every instance in which something still happens. It does not reach an instance that hung
**before** the upgrade with nothing else live: nothing in it leaves, so nothing re-checks it. ADR-0551
records this as a correction to its own consequence ("will move on at the next event in its scope")
and leaves the remedy open. The programme manifest names it as the next decision.

The population is precise. An instance is hung this way when all of the following hold:

- it is active;
- at least one arrival is parked on an inclusive gateway with more than one incoming flow;
- that join carries no open incident (a join parked on a routing incident waits for an operator by
  design, ADR-0273);
- no live or in-flight token in the join's scope can still reach it.

The last condition is exactly the join's own rule, `fireInclusiveJoinIfReady`. A re-check fires such
a join, and fires nothing else.

What atlas does not know is whether firing it is still wanted. A hung instance may be weeks old. The
work after the join can create jobs, call connectors and send mail. The business may have finished
that work by hand, or may need it done now.

## Decision drivers

- **Specification.** A hung join is a defect against Table 13.3; the correct behaviour is to fire.
- **No surprise side effects.** Firing an old instance starts downstream work. Who starts it, and
  when, should be a decision somebody can be asked about afterwards.
- **Findability.** An operator cannot release what they cannot find. Today a hung instance looks
  like any instance that waits.
- **Existing patterns.** Atlas forces a path the engine did not take on its own only by an audited
  operator action: completing or failing a job by hand (ADR-0159, ADR-0089), migration (ADR-0162),
  fork (ADR-0389). The audit record is `OperatorActionEvent`.
- **Invariants.** No allocation on the hot path (I1); one `applyToState` (I4); no model strings in
  the log (I5); commands are not persisted (I6).

## Considered options

1. **Sweep at every start.** After recovery, the processor schedules `IntentJoinRecheck` for every
   active instance of a definition with inclusive joins.
2. **One sweep after the upgrade.** As 1, guarded by a persisted marker so it runs once.
3. **Operator action.** A read-only listing of instances parked on an inclusive join, with whether
   the re-check would fire it, and an action that re-checks one instance or a chosen set. The action
   records an `OperatorActionEvent` when it fires a join.
4. **Do nothing.** Document the case; operators terminate or migrate what they find.

## Decision outcome

Chosen: **option 3, operator action with a read-only listing.** The re-check is the join's own rule,
so the action can fire only joins that the specification says should have fired. Whether and when
that happens to an old instance is left to the operator, and recorded.

### Why not the sweep

The sweep's strongest form is good. Every installation with such an instance restarts to upgrade,
so a sweep at startup reaches the whole population at exactly the moment it becomes fixable.
Operators do not need to know the problem existed. The outcome is the behaviour ADR-0551 already
accepted for instances in which something still happens. Option 1 is also idempotent: on a later
start it finds nothing to fire.

It is rejected for one reason: the side effects. A sweep would start, in one batch after an
upgrade, the downstream work of every hung instance, however old, without anybody having decided
it. Atlas does not do that anywhere else. Every other forced path is an operator action with an
actor and a reason. Option 2 has the same problem, and adds a persisted marker for a one-off.

### Why not do nothing

Terminating or migrating a hung instance does not release it; it abandons it or moves the hang to
another version. And the operator still cannot find it.

### Design

**Listing (read-only, off the loop).**
- `GET /api/v1/processes/{key}/parked-joins` returns, for one deployed definition, the active
  instances with an arrival parked on an inclusive join: instance key, join element id, the
  incoming flows that have arrived, whether the join carries an incident, and `wouldFire`.
- It reads the existing instances-on-element index for each inclusive join of the definition
  (`InstancesOnElementDesc`), so it does not scan every active instance. It is paged like the other
  instance listings.
- `wouldFire` applies the join's rule to the stored tokens. It cannot see commands still queued on
  the run loop, so it is advisory: it can say `true` for an instance whose next batch is about to
  move anyway. The action, which runs on the loop, is authoritative.
- A definition without inclusive joins (`HasInclusiveJoins`) answers with an empty list at once.

**Action (on the loop).**
- `POST /api/v1/instances/{key}/join-recheck` and `POST /api/v1/instances/join-recheck` with a
  bounded list of keys, each with a reason; the bulk form follows ADR-0090 (explicit selection,
  bounded turn).
- Each schedules the existing `IntentJoinRecheck` for the instance, carrying actor and reason on the
  command. The handler is the one part 1 added; it fires a join if and only if an arrival at that
  moment would have, skips a join parked on an incident, and also advances complex gateways
  (ADR-0551 part 2).
- When an operator-scheduled re-check fires at least one join, the handler appends an
  `OperatorActionEvent` of a new kind, `OperatorActionJoinRecheck`, with actor and reason. The firing
  itself is the existing `Completed`/`Activating` chain. A re-check that fires nothing writes nothing,
  and the response says so.
- MCP tools mirror both endpoints, with the same names in the tool-registry drift test.

**Not in this record.** A Console view or button; a startup report (log line or metric) of how many
instances would fire. Both are cheap follow-ups once the open question has an answer.

### Consequences

- **Positive:** hung instances can be found and released, one at a time or as a chosen set, with
  the release on record. Nothing moves without a decision. The mechanism is the part-1 re-check, so
  there is one firing rule, not two.
- **Negative / trade-offs accepted:**
  - An operator has to act. An installation whose operators never look keeps its hung instances.
  - `wouldFire` can be stale by the time the action runs; the action is the authority.
  - A new `OperatorActionKind` value: a binary older than this change cannot replay a log that
    contains one. Downgrading past it is not supported, as for any new kind.
- **Follow-ups / risks to watch:**
  - a Console view on the instances page, if the open question shows it is needed;
  - the same listing for complex gateways waiting for reset is not needed: they did not exist
    before the re-check, so none can be hung this way.

### Delivery and acceptance

One PR:
- engine: actor and reason on `IntentJoinRecheck`, `OperatorActionJoinRecheck`, the audit append
  in `handleJoinRecheck`, a `Processor.RecheckJoins(keys, actor, reason)` entry point;
- api: the listing and both actions, OpenAPI, authorization like the other instance operations;
- mcp: two tools, registry drift test;
- tests: a hung instance built by writing the pre-part-1 state (an arrival parked at a join with
  nothing else live) is listed with `wouldFire = true`, released by the action, recorded with actor
  and reason, and replays to the same state; a join parked on an incident is listed and not fired;
  a re-check that fires nothing writes no audit record;
- docs: CHANGELOG, runtime contract for the endpoints, registry row FLOW-05 limitations.

The full check sequence in `AGENTS.md` must be green.

## Pros and cons of the options

### Option 1 — sweep at every start
- Good: reaches every hung instance without anybody knowing; idempotent; small.
- Bad: starts old downstream work unasked and unrecorded; scans every active instance of every
  definition with inclusive joins at each start.

### Option 2 — one sweep after the upgrade
- Good: as 1, without the repeated scan.
- Bad: as 1 on side effects; a persisted marker for a one-off.

### Option 3 — operator action with a listing
- Good: decided and recorded; the same rule as part 1; findable; no restart needed.
- Bad: needs an operator; three endpoints and two tools to build.

### Option 4 — do nothing
- Good: no code.
- Bad: the defect stays in place for exactly the instances it already hit, and nobody can find them.

## Links

- completes ADR-0551 (part 1 correction)
- relates to ADR-0033 (inclusive join), ADR-0090 (bulk selection), ADR-0159 and ADR-0162
  (operator actions on record), ADR-0273 (routing incident)
