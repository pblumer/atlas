# conditional-start-latched

Conformance micro-fixture: a process-level conditional start event.

The start event "low" carries the condition environment.stock &lt; 20 over the environment values the installation holds (ADR-draft-environment-values-conditional-start). The deploy arms its latch without starting anything; the change that makes the condition true starts one instance: conditionalStart "low" -&gt; service task "reorder" -&gt; End. A further change while the condition stays true starts nothing (BPMN 2.0.2 Table 10.84: the condition must become false and then true again). The suite's Start hook is EnvironmentStart("stock", ...); the runner insists on exactly one root instance, so a second start would fail the scenario.

![conditional-start-latched diagram](../diagrams/conditional-start.png)

- **Model:** [`conditional-start.bpmn`](../../models/conditional-start.bpmn)
- **Features:** `conditional-start` (Conditional start event at the process level (environment values))

## How it is driven

**Start:** conditional start — setting the environment value `stock` to `12` in turn births the instance when the condition becomes true.

**Steps:**

1. Set the environment value `stock` to `8`.
2. Complete job `reorder`.

## Expected outcome

- **Completed:** yes
- **Path:** `low` → `reorder` → `end`
- **Variables:** `environment = {"stock":12}`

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

- **Locally:** `go test ./conformance -run 'TestScenarios/conditional-start-latched'`
- **Portable case:** the language-neutral form lives in [`../../tck/cases/conditional-start-latched`](../../tck/cases/conditional-start-latched) (`model.bpmn` + `case.json` + `expected.json`), so another engine can replay it without reading Go.

---
_Generated from `conformance/scenario.go` by `go test ./conformance -update`. Do not edit by hand._
