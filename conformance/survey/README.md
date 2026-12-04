# Engine survey

What several BPMN engines do on the same models, held against the text of OMG BPMN 2.0.2.
The result is [`ENGINE_COMPARISON.md`](ENGINE_COMPARISON.md).

**The survey is run by hand, from time to time.** It is not a CI gate, it pins no engine's
behaviour, and no release waits for it. CI only checks that the cases are sound and that the
report matches the stored results; it starts no engine. (The differential suite in
[`../differential/`](../differential/) is the other thing: it runs bpmn-engine in CI and fails
when atlas or the reference changes.)

It is an internal working paper. It is no conformance claim for any engine, atlas included.

## Engines

| Column | What runs | From | Licence, as its POM or package.json states it |
|---|---|---|---|
| atlas | this repository's engine, in process | the working tree | see [`LICENSE`](../../LICENSE) |
| bpmn-engine | `bpmn-engine` 26.0.6 | npm, the differential suite's install | MIT |
| Camunda 7 | `org.camunda.bpm:camunda-engine` 7.24.0 | Maven Central | Apache 2.0 |
| Zeebe | `io.camunda:zeebe-process-test-engine` 8.9.31 | Maven Central | Zeebe Community License 1.1; the engine it embeds: Camunda License 1.0 |
| Flowable | `org.flowable:flowable-engine` 8.0.0 | Maven Central | Apache 2.0 |
| jBPM | `org.jbpm:jbpm-bpmn2` 7.74.1.Final | Maven Central | Apache 2.0 |

- Nothing of any engine is in this repository. A harness names a version; the build tool fetches it
  when the survey is run.
- **The terms of the two Camunda licences were not read.** Whether they allow publishing results
  measured with Zeebe has to be settled before this paper leaves the project.
- **Kogito is not measured.** Kogito 10.1.0 (`org.kie.kogito:jbpm-bpmn2`) loaded the models through
  its programmatic API, but every inclusive split ended in an error ("OR split could not find at
  least one valid outgoing connection") with Java, MVEL and FEEL conditions. The cause was not
  found; the suspicion that Kogito needs its build-time code generation is unproven. Until that is
  settled, jBPM 7 stands in the jBPM column and nothing is said about Kogito.

## Parts

| Path | What it is |
|---|---|
| [`cases.json`](cases.json) | The cases: register rows, model, steps, the clause, the expectation and how it is derived |
| [`models/`](models/) | The models, in a neutral subset of BPMN |
| [`harness/`](harness/) | One harness per engine; `harness/common/` is shared by the four JVM harnesses |
| [`../survey_atlas_test.go`](../survey_atlas_test.go) | atlas's harness (build tag `survey`) |
| [`results/`](results/) | What each engine did when it was last measured, with version and date |
| [`reach.json`](reach.json) | Which register rows the method can reach, and what the others need |
| [`ENGINE_COMPARISON.md`](ENGINE_COMPARISON.md) | The report, generated |
| [`../../scripts/engine_survey.py`](../../scripts/engine_survey.py) | Validates, generates the dialects, runs the harnesses, writes the report |

## Running it

Needs: Go, Node.js with `npm ci` done in `conformance/differential/reference`, Maven with access to
Maven Central, a JDK 21, and a JDK 17 for jBPM (jBPM 7 does not start on Java 21).

```bash
export ATLAS_SURVEY_JAVA_HOME_JBPM=/usr/lib/jvm/java-17-openjdk-amd64
python3 scripts/engine_survey.py --run all
```

- `--run ENGINE...` measures the engines named (`atlas`, `bpmn-engine`, `camunda7`, `zeebe`,
  `flowable`, `jbpm`), stores `results/<engine>.json` with today's date and regenerates the report.
- Without arguments the script regenerates the report from the stored results. `--check` fails if
  the cases are invalid or the report is stale. Neither starts an engine.
- `--dialect ENGINE DIR` writes the models and the plan one engine would get, and runs nothing.
- `ATLAS_SURVEY_JAVA_HOME_<ENGINE>` selects the JDK of one JVM harness.

Engines can be measured on different days; the report shows each engine's date. A stored result
carries a fingerprint of what the engine was given for the case. When a case, its model or the
engine's dialect changes, the old result is shown as `not measured` until the engine is run again.

## What a case is

A case is one model, a few steps, and what the text gives for them.

- **Model.** Written once, in a neutral subset: none start and end events, tasks that run by
  themselves (`task`), tasks that wait (`userTask`), exclusive, inclusive and parallel gateways,
  sequence flows with the condition `true` or `false`, and an interrupting or non-interrupting
  boundary timer on a waiting task. Anything else is refused by the validator.
- **Dialect.** Each engine gets the model in its own writing, generated: ids, nodes, flows and
  conditions are kept one for one. A dialect never adds or drops a condition. Where an engine needs
  one that the model does not have, the engine's answer is the result.
- **Steps.** `observe <label>`, `complete <task>`, `timer`.
- **Observation.** How often each watched task or end event was entered, whether the instance has
  ended, and the number of open incidents where an engine has such a thing.
- **Expectation.** Derived from a quoted clause, in the case. Its **basis** is `text` when the
  clause decides the case as it stands, `reading` when it decides only under a reading the case
  names, and `none` when the text does not decide; then the report shows what each engine did and
  passes no verdict.

A verdict (`conforms`, `deviates`, `refused`, `observed`, `no result`, `not measured`) is computed
from the stored observation and the expectation. Nobody types a verdict.

## Reach

[`reach.json`](reach.json) classifies every register row once: `today` (a case can be written in the
present subset), `extension` (it names every capability a first case needs) or `no` (the method cannot
measure the row, with the reason). The report prints the classification, what each capability
touches, and an order of capabilities computed from it.

- It is an **estimate made by reading the register rows**. No capability was tried on any engine.
  Change it when a capability is built or a row turns out differently.
- That an engine cannot express an element does not change a row's reach. The engine's cell then
  reads `refused`, which is a result.
- A row that has a case must be `today`; the check enforces it. When a capability is built, its
  rows move to `today` in the same change.

## Adding a case

1. Read the clause in the specification and quote it. Do not derive an expectation from what atlas
   or any other engine does.
2. Write the model in `models/`, in the neutral subset. Give every outgoing flow of a split an
   explicit condition unless the missing condition is what the case is about.
3. Add the case to `cases.json` with the register rows it belongs to, the basis and the derivation.
   Where atlas is known to differ, name the record (`atlasRecord`: an ADR or a deviation).
4. `python3 scripts/engine_survey.py --run all`, then read the detail of the new case for every
   engine: a `refused` or a failed step can be the dialect's fault and not the engine's.

A case that needs an element outside the subset needs the subset, every dialect and every harness
extended first, with tests in `scripts/test_engine_survey.py`.

## Limits

- The observable is narrow: counts of entered tasks and end events at named points. Data, events
  other than a boundary timer, sub-processes, compensation and transactions are outside the subset
  today, and so are most register rows.
- bpmn-engine and jBPM run timers in real time, with a shortened duration.
- The engines run embedded and in their default configuration, except for what a harness states in
  its source: Camunda 7 without the history-time-to-live check, jBPM with `jbpm.enable.multi.con`.
- One version per engine.
- The expectations are atlas's reading of the text. A case with basis `reading` says so; under
  another reading its verdicts can turn around.
