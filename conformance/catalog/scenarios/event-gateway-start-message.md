# event-gateway-start-message

Conformance micro-fixture: an event-based gateway that starts the process.

The gateway "choose" has no incoming flow and is marked instantiate="true" (BPMN 2.0.2 clause 10.6.6). It leads to a message catch ("request-arrived", keyless) and a timer catch (PT30S). Whichever event occurs creates the instance at that event; nothing in the instance waits for the other. One model, two scenarios: the message-born run reaches "end_request", the timer-born run reaches "end_schedule". There is no CreateInstance call in either.

![event-gateway-start-message diagram](../diagrams/event-gateway-start.png)

- **Model:** [`event-gateway-start.bpmn`](../../models/event-gateway-start.bpmn)
- **Features:** `event-gateway-start` (Event-based gateway that starts the process (instantiate))

## How it is driven

**Start:** message start — publishing `request-arrived` births the instance.

**Steps:** _self-completing — the model runs to completion on its own (in-engine scripts, no parked token)._

## Expected outcome

- **Completed:** yes
- **Path:** `by_request` → `note_request` → `end_request`
- **Variables:** `startedBy = request`

## What is verified

The outcome above is not asserted once — it is cross-checked by several
independent oracles that must all agree, so a wrong result cannot slip through:

- **Golden trace** — the exact path, variables, and data objects above are
  compared byte-for-byte against a committed golden file; any drift fails the suite.
- **Replay equivalence (invariant I4)** — the scenario runs live, then replays
  from its event log; both must reach an identical state, proving recovery is
  deterministic and loses nothing.
- **Structural invariants** — the finished run must leave no orphan tokens and
  honor the engine's six state invariants (see `docs/architecture/invariants.md`).

## Run it yourself

- **Locally:** `go test ./conformance -run 'TestScenarios/event-gateway-start-message'`
- **Portable case:** the language-neutral form lives in [`../../tck/cases/event-gateway-start-message`](../../tck/cases/event-gateway-start-message) (`model.bpmn` + `case.json` + `expected.json`), so another engine can replay it without reading Go.

---
_Generated from `conformance/scenario.go` by `go test ./conformance -update`. Do not edit by hand._
