# event-gateway-parallel-start-payment-first

Conformance micro-fixture: a Parallel event-based gateway that starts the process.

The gateway "await" has no incoming flow and is marked instantiate="true" eventGatewayType="Parallel" (BPMN 2.0.2 clauses 10.6.6 and 13.4.4). It leads to two message catches, "order-received" and "payment-received", which read the conversation's key from their payload (orderId). Both have to arrive: the first creates the instance and passes its event, the instance waits for the other, and the other is delivered into it rather than creating a second instance. One model, two scenarios, one per order of arrival; both end at "end" after the two tokens met in "both". There is no CreateInstance call in either.

![event-gateway-parallel-start-payment-first diagram](../diagrams/event-gateway-parallel-start.png)

- **Model:** [`event-gateway-parallel-start.bpmn`](../../models/event-gateway-parallel-start.bpmn)
- **Features:** `event-gateway-parallel-start` (Parallel event-based gateway that starts the process (every message of one conversation))

## How it is driven

**Start:** message start — publishing `payment-received` (key `A-1`) births the instance.

**Steps:**

1. Publish message `order-received` (key `A-1`) with `orderId = A-1`.

## Expected outcome

- **Completed:** yes
- **Path:** `on_payment` → `on_order` → `both` → `both` → `release` → `end`
- **Variables:** `orderId = A-1`, `released = `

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

- **Locally:** `go test ./conformance -run 'TestScenarios/event-gateway-parallel-start-payment-first'`
- **Portable case:** the language-neutral form lives in [`../../tck/cases/event-gateway-parallel-start-payment-first`](../../tck/cases/event-gateway-parallel-start-payment-first) (`model.bpmn` + `case.json` + `expected.json`), so another engine can replay it without reading Go.

---
_Generated from `conformance/scenario.go` by `go test ./conformance -update`. Do not edit by hand._
