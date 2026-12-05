# adhoc-sequential-every-entry

Conformance micro-fixture: an ad-hoc subprocess with ordering="Sequential".

The container "chapter" holds four user tasks. Three have no incoming flow and are its entry activities, in the order this document states them: "research", "write", "refs". A sequence flow leads from "write" on to "edit". Sequential ordering starts one entry activity at a time (BPMN 2.0.2 Table 10.22, clause 13.3.5): "research" first, "write" when it has ended, "refs" when "write" and the "edit" that follows it have ended. The completion condition is weighed after each activity; once "done" is "yes" the container completes without starting a further activity.

One model, two scenarios: every entry has its turn, and the condition ends the sequence as "write" completes into its flow.

![adhoc-sequential-every-entry diagram](../diagrams/adhoc-sequential.png)

- **Model:** [`adhoc-sequential.bpmn`](../../models/adhoc-sequential.bpmn)
- **Features:** `adhoc-sequential` (Ad-hoc subprocess with sequential ordering (one entry activity at a time))

## How it is driven

**Start:** explicit `CreateInstance` on the root process.

**Steps:**

1. Complete job `research`.
2. Complete job `write`.
3. Complete job `edit`.
4. Complete job `refs`.

## Expected outcome

- **Completed:** yes
- **Path:** `start` → `chapter` → `research` → `write` → `edit` → `refs` → `end`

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

- **Locally:** `go test ./conformance -run 'TestScenarios/adhoc-sequential-every-entry'`
- **Portable case:** the language-neutral form lives in [`../../tck/cases/adhoc-sequential-every-entry`](../../tck/cases/adhoc-sequential-every-entry) (`model.bpmn` + `case.json` + `expected.json`), so another engine can replay it without reading Go.

---
_Generated from `conformance/scenario.go` by `go test ./conformance -update`. Do not edit by hand._
