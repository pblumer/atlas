# Differential oracle

The conformance suite's four other oracles — golden traces, replay equivalence,
structural invariants, metamorphic equivalence — all trust Atlas alone: they prove
Atlas is *self-consistent*, not that it is *right*. This one runs the same process
on an **independent** BPMN engine and asserts the outcomes agree, which is the only
check that can catch a bug where Atlas is confidently, consistently wrong.

## What it compares

The reference engine is [`bpmn-engine`](https://github.com/paed01/bpmn-engine), a
mature, independent JavaScript BPMN 2.0 executor. For each scenario the suite runs
Atlas and the reference and compares a **normalized projection**:

- **did the instance complete**, and
- **the set of activities that ran** (deduplicated, sorted).

Variables are deliberately excluded — engines format values differently (Atlas
FEEL vs. the reference's JavaScript), so the reliable cross-engine signal is the
control-flow set, not the data. The activity set is what proves the interesting
semantics: which gateway branch was taken, that a parallel join synchronized, that
an inclusive split opened exactly the right branches and suppressed the default.

## Why only a subset

BPMN portability stops at the executable extensions. Atlas speaks the `zeebe:`
dialect and FEEL; no other engine does. So each reference model under
[`reference/models/`](reference/models/) is a **hand-translation** that keeps the
same element ids and control flow but expresses scripts and conditions in the
reference's dialect (JavaScript). Five pure control-flow scenarios are independently translated and run under an
explicit **non-skipping CI gate**:

| Scenario | Semantics cross-checked |
|----------|-------------------------|
| `sequence` | plain token flow |
| `linear-independent` | serial independent scripts (metamorphic partner of parallel split) |
| `exclusive-gateway` | data-based XOR + default flow |
| `parallel-independent` | AND fork and synchronizing join |
| `inclusive-gateway` | OR multi-choice split + synchronizing merge |

Translating the parking, boundary, and structural scenarios (jobs, timers,
messages, subprocess, …) is the way to grow this list — each needs a faithful
reference encoding and a driver the reference can replay.

The control-flow independence holds even though the inline scripts are ours: the
reference evaluates our value-computing scripts in a `vm` sandbox, but **its own
engine decides every routing, fork, and join** — that is the independence the
oracle rests on.

## Running it

The live comparison is behind the `differential` build tag, so the default
`go test ./...` and the repo-wide coverage gate never need Node.

```bash
cd conformance/differential/reference && npm ci && cd -
go test -tags differential ./conformance/differential/
```

CI installs the pinned `bpmn-engine` dependency and runs the tagged test with
`ATLAS_DIFFERENTIAL_REQUIRED=1`; missing Node/npm dependencies then **fail**
instead of skipping. Each outcome is compared with both atlas and the
checked-in portable `conformance/tck/cases/<scenario>/expected.json` projection.
The <!-- con:differential -->5<!-- /con --> translated cases cover a **small control-flow subset only**, not
independent conformance of the other task/event families.

Without the tag, `go test ./conformance/differential/` runs only the pure
projection unit tests (no Node required) — those are what the coverage gate sees.

## Sequential ad-hoc subprocess

`TestDifferentialSequentialAdHoc` (`adhoc_sequential_test.go`) runs the conformance
model `adhoc-sequential` on both engines, with the reference driven by signalling each
user task as it waits, and compares what ran. Both end with all four activities run
once (ADR-draft-sequential-adhoc-subprocess, register row ACT-12).

The projection is a set and does not show the order. The order was looked at once,
by hand, on 2026-12-05 with `bpmn-engine` 26.0.6 (`bpmn-elements` 18.1.2,
`AdHocSubProcess`), and is not in a test:

| Model (user tasks) | atlas | bpmn-engine | |
|---|---|---|---|
| entries `zeta`, `alpha`, `mid` in that document order | `zeta`, `alpha`, `mid`, one waiting at a time | the same | agree |
| `research`, `write` → `edit`, `refs` | `research`, `write`, `edit`, `refs` | the same | agree |
| the same, completion condition true as `write` completes | `edit` and `refs` do not start | `edit` has been entered and waits; `refs` does not start | differ |

So the reference also starts the entry activities one at a time, in document order,
and the next one when what the last one led to has ended. Where they differ is the cut:
the reference enters what a sequence flow leads to before the activity it leaves has
left, and atlas weighs the condition before that element starts.

With script tasks, which the reference runs to their end as they are entered, it did
not start the third of three entries (`zeta`, `alpha` ran, `mid` did not). That was
seen and not looked into; it is a statement about the reference with tasks that do not
wait, and the comparison above uses tasks that do.

## Recorded divergence: when an inclusive join fires

`TestDifferentialInclusiveJoinRule` (`joinrule_test.go`) is not an agreement test. It
answers ADR-0572's open question for this reference: atlas and `bpmn-engine` decide an
inclusive join by different rules, and the test pins both sides.

- **atlas** follows the path rule of OMG BPMN 2.0.2 Table 13.3 as ADR-0572 reads it: a
  token holds the join only if it can reach an incoming flow without a token and none
  with one.
- **bpmn-engine** 26.0.6 (`bpmn-elements` 18.1.2, `ConvergingGateway`) watches the
  activities upstream of the join and fires once none of them is running. That is the
  rule atlas had before ADR-0572 (ADR-0033). It also joins every token that arrived
  meanwhile in one firing, where atlas takes one token per flow per firing (ADR-0290).

The test counts how often the task behind the join has run while another task still
waits, and at the end:

| Case | atlas (waiting / end) | bpmn-engine (waiting / end) | |
|------|-----------------------|-----------------------------|---|
| `unreachable` — the waiting token cannot reach the join | 1 / 1 | 1 / 1 | agree |
| `path-rule-occupied` — it can reach an occupied and an empty flow, and takes the occupied one | 1 / 2 | 0 / 1 | differ |
| `path-rule-empty` — the same, and it takes the empty one | 1 / 2 | 0 / 1 | differ |
| `cycle` — it sits on a loop that returns only to an occupied flow | 1 / 1 | 0 / 1 | differ in time only |
| `boundary-not-taken` — it reaches no flow of the join, but its boundary timer leads to the empty one; the task completes | 0 / 1 | 1 / 1 | differ in time only |
| `boundary-taken` — the same, and the timer fires | 0 / 1 | 1 / 2 | differ |

What this does and does not show:

- The reference is **no independent oracle for Table 13.3** in these cases. Its agreement
  on `inclusive-gateway` covers a structured split and join only.
- It does not decide which reading of the text is right. The atlas column is ADR-0572's
  reading. Its wording was checked against the PDF on 2026-12-04 (note in ADR-0572): the
  rule and "a token is consumed from each incoming Sequence Flow that has a token" are
  as atlas applies them; how a token inside a running activity counts is an
  interpretation. So is the boundary case: atlas counts a boundary event armed on a
  waiting task as a token on the boundary event, and the text names no such token.
- The reference column is a record of one pinned version. If it fails, `bpmn-engine`
  changed or its version was raised: re-read the comparison and update ADR-0572 and the
  register rows FLOW-05 and FLOW-06.

Camunda 7.24.0, Zeebe 8.9.31, Flowable 8.0.0 and jBPM 7.74.1 were run once on the same
models on 2026-12-04. None uses the path rule. Flowable gives the counts of
`bpmn-engine` in every model; Camunda 7, jBPM and Zeebe each leave at least one model
without an end. The rule of each of the four was also read in its source. The table is
in ADR-0572; nothing in this suite repeats that measurement. The engine survey in
[`../survey/`](../survey/) does: it is run by hand, from time to time, and writes a dated
comparison of six engines against the text. It is no CI gate.

The runner drives these models with `--signal <task>`: when the named user task waits
and the engine has nothing left to do, it records the counts, then signals the task.
With `--hold <task>` it records the counts and leaves the task alone, so that the
boundary timer on it fires. That timer runs in real time in the reference and is
0.2 seconds there; the atlas model uses 30 seconds on a driven clock.

## Adding a reference scenario

1. Hand-translate the Atlas model under [`reference/models/`](reference/models/),
   keeping every element id identical and expressing scripts/conditions as
   JavaScript (`environment.variables.x = …; next();`, conditions
   `next(null, <bool>);`).
2. Add the Atlas-scenario-name → reference-file entry to `subset` in
   `differential_test.go`.
3. `go test -tags differential ./conformance/differential/` and confirm agreement.
   A mismatch is either a translation bug or a real divergence worth investigating.
