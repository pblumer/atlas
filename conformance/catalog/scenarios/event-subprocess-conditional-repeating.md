# event-subprocess-conditional-repeating

Conformance micro-fixture: a non-interrupting conditional event subprocess that runs once each time its condition becomes true (ADR-draft-repeatable-conditional-events).

Start -&gt; userTask "monitor" -&gt; End "done", with an event subprocess "alarm" whose non-interrupting conditional start "too_warm" (temperature &gt; 8) leads to End "alarmed". The trigger stays armed while the process runs. Driver: temperature 9 (becomes true: a run), 10 (stays true: no run), 6 (false: the latch clears), 12 (true again: a second run), then the main work completes. The path shows two runs of the event subprocess.

![event-subprocess-conditional-repeating diagram](../diagrams/event-subprocess-conditional-repeating.png)

- **Model:** [`event-subprocess-conditional-repeating.bpmn`](../../models/event-subprocess-conditional-repeating.bpmn)
- **Features:** `event-subprocess-conditional-noninterrupting` (Non-interrupting conditional event subprocess that runs once per false→true of its condition)

## How it is driven

**Start:** explicit `CreateInstance` on the root process.

**Steps:**

1. Set the process variable `temperature` to `9`.
2. Set the process variable `temperature` to `10`.
3. Set the process variable `temperature` to `6`.
4. Set the process variable `temperature` to `12`.
5. Complete job `monitor`.

## Expected outcome

- **Completed:** yes
- **Path:** `start` → `alarm` → `monitor` → `alarm` → `too_warm` → `alarmed` → `alarm` → `too_warm` → `alarmed` → `done`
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

- **Locally:** `go test ./conformance -run 'TestScenarios/event-subprocess-conditional-repeating'`
- **Portable case:** the language-neutral form lives in [`../../tck/cases/event-subprocess-conditional-repeating`](../../tck/cases/event-subprocess-conditional-repeating) (`model.bpmn` + `case.json` + `expected.json`), so another engine can replay it without reading Go.

---
_Generated from `conformance/scenario.go` by `go test ./conformance -update`. Do not edit by hand._
