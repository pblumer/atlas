# ADR-DRAFT: The starmap observes the decisions this engine evaluates

- **Status:** Accepted (2026-12-15, by the programme owner, answering "should deployed decisions read healthy instead of unbound" with yes)
- **Implementation:** Landed
- **Date:** 2026-12-15
- **Deciders:** programme owner (pblumer)

## Context and problem statement

ADR-0211 §4 gives every starmap node one of ADR-0189 §6's observation states. A process is healthy or degraded from the incidents the engine holds against it, and a worker from what the engine knows about serving it (ADR-0189 §6's job-type mapping). A decision node was given no state at all, so it was always "unbound — nothing observes it".

On atlas.blumer.cloud, after ADR-0385's identifiers began to resolve, "Software-Richtlinie (GF-008)" showed 54 processes depending on it and the panel still said "Unwatched". The owner asked why. Nothing observes the decision because nothing was ever asked to, not because there is nothing to know: this engine evaluates every deployed decision itself, in its in-process DMN worker.

## Decision drivers

- **Say what the engine knows.** A state the engine can derive from its own records is not unbound.
- **The same evidence as elsewhere.** A process and a worker are already judged; a decision should be judged by the same kind of evidence, not a new one.
- **No new source.** Nothing here reads anything a starmap read does not already read.

## Considered options

1. **Healthy on knowledge, degraded by parked work at its callers.**
2. **Healthy only once it has been evaluated since startup.**
3. **Leave it unbound.**

## Decision outcome

Chosen option: **1**.
- Option 2 copies the worker rule for a worker-only kind, whose evidence is a poll from outside. A decision has no outside: the engine compiled it when it was deployed and evaluates it in-process, which is the "healthy on knowledge" row of ADR-0189 §6's mapping for kinds the engine serves itself.
- Option 3 is what the owner questioned.

### 1. The rule

- A **deployed decision** the caller sees is **healthy**: "This engine evaluates it, and no business rule task calling it is parked."
- It is **degraded** where tokens are parked behind an unresolved incident at a business rule task calling it, counted over every such task in the processes the caller can see. The reason names the count.
- **Unresolved and restricted** decision nodes keep no state, as before (ADR-0211 §3).

The count is read per element from the same incident scan that judges processes, and it is not cut to the five worst sites a process reports: a calling task left off that list would read as one with nothing parked on it. A partial scan is already declared on the payload (`status.partial`), and it covers decisions as it covers processes.

### Consequences

- **Positive:** a decision node says what the engine knows about it, and a failing decision shows up on the starmap and in its findings with a count.
- **Negative:** an incident at a business rule task may have a cause outside the decision, such as a missing input. The reason says where the work is parked, not that the decision is wrong.
