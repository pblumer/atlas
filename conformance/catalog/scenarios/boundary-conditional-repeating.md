# boundary-conditional-repeating

Conformance micro-fixture: a non-interrupting conditional boundary that fires once each time its condition becomes true (ADR-draft-repeatable-conditional-events).

Start -&gt; userTask "store" -&gt; End "done", with a non-interrupting conditional boundary "too_warm" (temperature &gt; 8) on "store" routing to End "alarmed". The boundary stays armed while "store" runs. Driver: temperature 9 (becomes true: fires), 10 (stays true: no fire), 6 (false: the latch clears), 12 (true again: fires a second time), then the task completes. The path shows "alarmed" twice; a boundary that fires once per arm shows it once, one that fires on every write while true shows it three times.

![boundary-conditional-repeating diagram](../diagrams/boundary-conditional-repeating.png)

- **Model:** [`boundary-conditional-repeating.bpmn`](../../models/boundary-conditional-repeating.bpmn)
- **Features:** `boundary-conditional-noninterrupting` (Non-interrupting conditional boundary event that fires once per false→true of its condition)

## How it is driven

**Start:** explicit `CreateInstance` on the root process.

**Steps:**

1. Set the process variable `temperature` to `9`.
2. Set the process variable `temperature` to `10`.
3. Set the process variable `temperature` to `6`.
4. Set the process variable `temperature` to `12`.
5. Complete job `store`.

## Expected outcome

- **Completed:** yes
- **Path:** `start` → `store` → `too_warm` → `alarmed` → `alarmed` → `done`
- **Variables:** `temperature = 12`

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

- **Locally:** `go test ./conformance -run 'TestScenarios/boundary-conditional-repeating'`
- **Portable case:** the language-neutral form lives in [`../../tck/cases/boundary-conditional-repeating`](../../tck/cases/boundary-conditional-repeating) (`model.bpmn` + `case.json` + `expected.json`), so another engine can replay it without reading Go.

---
_Generated from `conformance/scenario.go` by `go test ./conformance -update`. Do not edit by hand._
