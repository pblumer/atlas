# BPMN 2.x Conformance (CON) delivery programme

**Programme ID:** bpmn-conformance (CON delivery slices; Windows-safe manifest ID)  
**Baseline:** `pblumer/atlas` main, reviewed 2026-11-08.  
**Status:** CON0–CON4 implementation active (PR #1618 and PR #1622 merged), based on an explicitly provisional CON0 candidate interface; denominator review and every slice acceptance gate remain pending.  
**Accountable programme owner:** pblumer (initiating repository maintainer); a coordinating owner is assigned explicitly when each slice starts.  
**Strategic track:** [Milestone 1 — Core BPMN](../../ROADMAP.md#milestone-1--core-bpmn-), with dependencies on Milestone 2 (events/data), Milestone 3 (structure), and Milestone 4 (operability).  
**Operational status:** [programme manifest](../programs/bpmn-conformance/program.json).  
**Delivery protocol:** [Programme Delivery Protocol](../development/program-delivery.md).

## Purpose and user-visible outcome

Build a trustworthy, reproducible explanation of **which normative BPMN 2.0.2 features atlas supports, with which semantic variants, and how independently that claim has been tested**. An architect, modeller or operator can open one generated report and distinguish proven support, documented partial support, a deliberately unsupported element, an untested implementation, and a consciously excluded conformance class. No feature disappears just because the engine cannot execute it.

**End-to-end proof:** Take a model using a supported interrupting boundary event, a still-unsupported complex gateway, and a separately supported but not-yet-in-suite escalation variant. The registry shows all three; the report links the first to a specification-derived expected outcome and executable recovery test, the second to a diagnostic-code assertion, and the third to an explicit untested gap rather than a green check. Regenerating the report cannot turn an unsupported/unknown row into a pass merely by omitting it.

A successful programme does **not** itself establish OMG certification or permit a general “BPMN compliant” marketing claim. Any conformance claim requires an explicit, separately reviewed assessment of the relevant OMG §2 requirements, not a percentage.

## Normative authority and scope

- Primary authority: [OMG BPMN 2.0.2](https://www.omg.org/spec/BPMN/2.0.2/PDF/), including §2.2 Process Modeling, §2.3 Process Execution, §2.4 BPEL Process Execution and §2.5 Choreography Modeling conformance; §13 is the execution-semantics authority. Validate exact clause citations during CON0.
- Machine-readable references: [OMG BPMN schema and metamodel index](https://www.omg.org/spec/BPMN/) (BPMN20.xsd, Semantic.xsd, BPMNDI.xsd, BPMN20.cmof).
- Secondary taxonomy: [Workflow Patterns Initiative](https://workflowpatterns.com/) control-flow patterns (WCP) are a **separate descriptive axis**, not a substitute for BPMN normative clauses. Explicitly inventory the 43 classic WCP control-flow entries, mapping any not directly representable in BPMN to `not-applicable` with a reason; never divide BPMN compliance by 43.
- The normative target for this engine is **Process Execution Conformance** (§2.3), including import of process diagrams and their defining collaboration. Process Modeling, Choreography Modeling and BPEL mapping remain independently reported lanes; there is no implication that all four are required for §2.3.
- Extensions (e.g. `zeebe:`, `atlas:`, FEEL task scripts, worker protocol, Incidents, replay, deployment) have separate rows and evidence, never counted as normative BPMN capabilities.

### Coverage taxonomy

Every relevant construct has rows for **element**, **position**, **behavioural variant**, and **meaningful interaction**:

1. Process and control flow: start/end, sequence flow, conditions/defaults, XOR/AND/OR/complex/event gateways, multiple incoming/outgoing paths, cyclic/unstructured topology, token completion.
2. Activities: abstract, service, send, receive, user, manual, script, business rule; subprocess, event subprocess, transaction, ad-hoc, call activity, loop, multi-instance, error and compensation lifecycle.
3. Events: none, message, timer (date/duration/cycle), signal, error, escalation, conditional, link, cancel, compensate, terminate and multiple/parallel-multiple definitions, as applicable by start/intermediate/boundary/end position, interrupting/repeating and scoped propagation.
4. Collaboration: participants, pools, lanes, message flows, correlation, black-box participants, collaboration import, cross-participant exchange.
5. Data and artifacts: data objects/references/states/collections, data inputs/outputs, stores, associations, mappings, expression languages, documentation, groups and text annotations.
6. Non-execution BPMN conformance: BPMN-DI/layout, XML import/export, Choreography and Conversation elements, BPEL mapping where applicable.

The [initial inventory](bpmn-conformance-feature-inventory.md) is a **seed for normative line-by-line review**, not a completed BPMN compliance catalogue. No metric may claim 100% of normative features until CON0 reconciles it against the OMG spec, schemas and variant matrix.

## Evidence and status model

Store the eventually authoritative feature register in `conformance/registry/`, using stable IDs independent of Go type names. Suggested fields: `id`, `name`, `conformanceClass`, `specClause`, `category`, `variants`, `applicability`, `engineStatus`, `limitations`, `codeRefs`, `testRefs`, `scenarioIds`, `negativeIds`, `recoveryIds`, `referenceIds`, `adrRefs`, `reviewedOn`, `reviewer`. Choose JSON/YAML and validate schema/links in CON1; do not build runtime parsing into the engine.

Three orthogonal fields must not be collapsed:
- **Applicability:** `required-in-target` / `optional` / `out-of-scope` / `not-applicable`, with a normative reason.
- **Implementation:** `implemented` / `partial` / `unsupported` / `unknown` (with code evidence for positive claims).
- **Verification:** `spec-reviewed-and-tested` / `suite-tested` / `tested-elsewhere` / `untested` / `blocked` (with runnable evidence).
- Record feature restrictions and accepted deviations explicitly, and distinguish normative BPMN, atlas-specific extensions and Zeebe compatibility.

A failure to execute an unsupported feature is **not a pass** for positive execution conformance. A separately registered expected compile/validation rejection is evidence only for a truthful diagnostic, not evidence that the feature is supported. A model merely being recognized/rendered likewise does not prove executable semantics.

### Reporting measures (distinct denominators)

- **Inventory completeness:** reviewed normative candidates / all candidates enumerated in the chosen spec corpus; report unreviewed count and corpus revision.
- **Executable semantic coverage:** verified executable variants / applicable normative executable variants; separate implemented-but-untested, unsupported and unknown.
- **Implementation coverage:** implemented applicable variants / applicable normative variants; do not confuse with Go statement coverage.
- **Evidence strength:** test suite / spec-reviewed oracle / restart-in-flight recovery / independent reference-engine translation, displayed separately.
- **Pattern inventory:** WCP rows with realized / partial / unsupported / not-representable. No OMG compliance claim from this ratio.
- **Modeling/interchange and choreography** have separate denominators and cannot inflate execution coverage.

Targets: 100% enumerated-and-classified applicable BPMN 2.0.2 inventory; 100% transparent limitations; a meaningful conformance case for each supported executable variant; restart-in-flight tests for stateful variants; and eventually >=95% *supported applicable execution variants*, subject to a reviewed denominator and legitimate exclusions. The percentage is a **programme objective**, not a current result or certification threshold.

## Baseline and current evidence (as of 2026-11-08)

- `conformance/scenario.go` registers **34 Features** and **9 WCP patterns**. `conformance/COVERAGE.md` reports “Gaps: None” solely because **all registered** features/patterns have a scenario; it does not have a normative inventory denominator.
- `conformance/catalog/scenarios/README.md` shows **34 positive scenarios**; `scenario.go` registers **4 negative models**. The opt-in differential runner in `conformance/differential/differential_test.go` maps **4 control-flow scenarios** to `bpmn-engine`.
- `conformance/runner.go` checks golden traces, replay-derived **root-instance outcome** (`State`, `Path`, `Variables`, `DataObjects`), and the no-orphan-tokens invariant after a completed root. It does **not** compare every persisted state family nor guarantee a restart while the process is still waiting.
- Existing compiler/engine tests already cover multiple absent registry features; see the [baseline findings](bpmn-conformance-baseline.md). Reuse those tests or add linked cases, rather than reimplementing working BPMN behaviours.
- Documentation drift: `README.md` currently reports **31** features while the register holds **34**; `ROADMAP.md` and `conformance/tck/README.md` retain older scenario totals; `conformance/README.md` still describes terminate end as rejected though `compiler/parse_test.go` and the roadmap show it implemented. These statements must be reconciled based on source and tests.
- Known explicit engine restrictions include `eventBasedGateway` with `eventGatewayType="Parallel"` or `instantiate="true"`, process-level conditional start, sequential ad-hoc ordering, and repeatable non-interrupting conditional triggers. See source in the baseline inventory; more gaps may be discovered.

## Architecture invariants, ADR gates and non-goals

Follow [AGENTS.md](../../AGENTS.md) and [invariants](../architecture/invariants.md): I1 no per-command hot-path allocations; I2 durable before visible; I3 single writer; I4 one deterministic `applyToState`; I5 compile don't interpret; I6 event facts and frozen routing/timestamps. Report generation, schema review, WCP mapping, and differential model translation stay off the processor hot path.

- Existing ADRs: [ADR-0033](../adr/0033-inclusive-gateway-join.md) (cyclic inclusive joins limited), [ADR-0110](../adr/0110-event-based-gateways.md), [ADR-0116](../adr/0116-terminate-end-events.md), [ADR-0125](../adr/0125-escalation-events.md), [ADR-0137](../adr/0137-conditional-events.md), [ADR-0138](../adr/0138-adhoc-subprocesses.md), [ADR-0508](../adr/0508-scope-aware-messaging-and-compensation.md).
- CON0–CON5 are cataloguing/test-contract work. No new engine ADR is needed merely to document a gap. **CON6 cannot change behaviour, persistence formats, routing or architecture without its own reviewed ADR(s)**, each with constraints and recovery proof.
- Non-goals for the planning PR: implementing missing BPMN semantics; marking any partly supported feature as complete; adding a bespoke BPMN renderer; claiming official OMG certification; counting arbitrary custom Worker behaviour as normative execution.

## Delivery order and acceptance

### CON0 — Normative inventory and source-to-evidence audit (first executable slice)

**Depends on:** none. **Review gate:** a maintainer accepts this charter and the owner/coordinator.  
- Reconcile `bpmn-conformance-feature-inventory.md` against the OMG §2 and §§8–13 inventory and XSD/CMOF, enumerating all applicable positions, flags, interactions and normative exclusions with clause anchors.
- Audit compiler parse/validation, compiled types, engine behaviors, modeler restrictions, existing tests, ADRs and roadmap; use repeatable searches and record paths (ideally test names) per row.
- Count and label all 43 WCP patterns as independent taxonomy. No guessed support from a similar element.
- **Acceptance:** no normative class or element family silently omitted; every row classified or explicitly `unknown`; unsupported/unreviewed examples visible; reviewer sign-off on denominator and scoping; signed baseline numbers in report. Deliver a reviewer-ready complete inventory with traceability.

### CON1 — Machine-readable catalogue and truthful coverage generator

**Depends on:** CON0.  
- Select JSON/YAML schema and stable IDs, allow normative hierarchy + test-level variants, validate unique IDs, normative anchors, references, statuses and reason-required omissions.
- Generate `conformance/COVERAGE.md` (or split normative matrix from existing scenario report), exposing **unregistered, unsupported, partial and untested**. Preserve the current scenario coverage generator as backward-compatible input or explicitly migrate it in one reviewed PR.
- Write tests that fail if an applicable normative row disappears, if a claimed pass lacks runnable evidence, if a known unsupported row becomes green, or if generated artifacts drift.
- **Acceptance:** a known `complexGateway` row appears unsupported and an unregistered escalation variant appears untested; generator/test gate detect omissions; summary denominators never rely solely on `Scenarios`; docs and gallery counts are aligned.

### CON2 — Supported feature execution scenarios and negative diagnostics

**Depends on:** CON1.  
- Add deterministic minimal positive fixtures for *supported* but missing event, task, data, lane/collaboration and structure variants; reuse other package tests as secondary evidence, not as substitutes for incomplete semantic oracles.
- Expand negative catalogue: unsupported elements/modes, malformed scope, dangling references, ambiguous defaults, illegal event positions, invalid combinations. Assert **diagnostic codes and locations**, not only non-nil errors.
- Extend drivers for multiple roots/subscriptions, instance selection, repeated tokens and event races without wall-clock sleeps or random scheduling. Upgrade reviewed expected outcome fixtures; never blindly regenerate baselines.
- **Acceptance:** each supported applicable variant either has a passing normative outcome fixture or is labelled `untested` with an issue; unsupported modes have explicit negative fixtures and no “supported” KPI credit.

### CON3 — Recovery, failure-injection and invariant oracles

**Depends on:** CON1; coordinates with CON2.  
- Separate finished-run live/replay *projection* from **full persisted-state equivalence**; compare relevant state families (instances and child scopes, element tokens, jobs, timers, subscriptions, incidents, variables, data objects, compensation and message facts) using deterministic canonical projections.
- Restart **before completion** at meaningful checkpoints (half-arrived joins, armed event races, active boundary/event subprocess, in-flight MI, cancellation, compensation); then drive live/recovered runs identically.
- Include crash ordering across WAL append/fsync/commit/side-effects where existing test seams permit; do not inject network effects into `applyToState`.
- **Acceptance:** at least one deterministic mid-flight/restart case per applicable stateful family; no orphan waits or externally visible side effects before fsync; exact recovery equivalence documented.

### CON4 — Independent semantic validation and portable TCK

**Depends on:** CON1, CON2.  
- Extend the opt-in `bpmn-engine` reference corpus beyond the current four cases where faithful translations are possible; clearly distinguish reference subset and extension dialect (Zeebe/FEEL versus JS).
- Curate explicit, spec-reviewed expected outcomes for complex boundary/cancellation/event cases; mark cases the independent engine cannot execute. Do not let independently translated cases inherit an atlas-generated expected value unreviewed.
- Ensure a dedicated CI job runs the differential tests and **fails** if prerequisites are absent in that job; retain deterministic local skip in non-differential jobs.
- **Engine survey (since 2026-12-04, [`conformance/survey/`](../../conformance/survey/README.md)):** a comparison of atlas, bpmn-engine, Camunda 7, Zeebe, Flowable and jBPM against the text, run by hand from time to time and not in CI. Each case names its register rows, quotes the clause and derives its expectation; a verdict is computed, never typed. The report ([`ENGINE_COMPARISON.md`](../../conformance/survey/ENGINE_COMPARISON.md)) is an internal working paper and no conformance claim for any engine. It grows by register row; the aim is a case for every row the neutral model subset can express, and a stated reason for every row it cannot. Every row is classified by reach in [`reach.json`](../../conformance/survey/reach.json) (2026-12-04, an estimate, nothing tried on an engine): reachable today, reachable after a named extension of the subset or the harnesses, or out of the method's reach; the report prints the classification and what each extension touches. The sentences of the specification that the rows within reach rest on are listed in [`clauses.json`](../../conformance/survey/clauses.json) (2026-12-04; 220 sentences of clause 13's passages on these rows, clause 8.4.13 and Table 10.124, recorded by place and digest, not reproduced): a sentence that can be tested today is cut into the situations its own words tell apart (2026-12-04: 76 situations of 39 sentences, 63 of them within today's reach; the cut is a reading by one reader). Each case names the situations it shows, and [`CLAUSE_SENTENCES.md`](../../conformance/survey/CLAUSE_SENTENCES.md) lists per row the situations with their cases and the open ones. A row is tested as far as its situations are. Since 2026-12-04 every one of the 63 situations has a case under each of its rows (40 cases, 16 rows; a guard fails when a situation within reach is left without one). A situation with a case is shown in one model, not proved. What the 27 cases added that day showed about atlas: a condition on a sequence flow leaving an activity has no effect (the flow gets a token although its condition is false; three cases, FLOW-02, FLOW-11, FLOW-15; no ADR or deviation records it), and a process without a start event is refused although clause 13.3.1 lets an activity without incoming flows start with the process (FLOW-01). Neither was changed with the cases; the owner asked for both to be fixed, each as an engine change with its own ADR. The first is fixed (2026-12-04, [ADR-draft-activity-conditional-flows](../adr/draft-activity-conditional-flows.md)): an activity whose outgoing flows carry a condition or a default routes when it completes, as an inclusive split does, and parks with an incident when no flow can be taken (DEV-02 now names the activity too). atlas conforms in two of the three cases since; the third, `activity-cond-none-true`, expects an exception and gets the incident. Conditions on flows leaving an event, a parallel gateway or an event-based gateway are still not read; a deploy warning says so. The second finding is open. Kogito is open (it did not run the models through its programmatic API); the terms of the Zeebe licences have to be read before the paper is published.
- **Acceptance:** published reference coverage counts, per-case provenance and reproducible CI; no misleading statement of external certification.

### CON5 — Public conformance report and documentation reconciliation

**Depends on:** CON1, CON2, CON3, CON4.  
- Generate one audit-ready report with conformance class, normative anchors, support, semantic evidence, restrictions, test confidence, known deviations and concrete implementation roadmap.
- Update main README, ROADMAP, `conformance/README.md`, `tck/README.md` and optional UI gallery **from truthful numbers**, without hand-maintained conflicting statistics.
- **Acceptance:** a reader can distinguish proven, partially proven, unsupported, out-of-scope and unknown; generated docs agree with registry; report references code/CI evidence, limitations and current revision.

### CON6 — Close genuine engine semantic gaps in separate, approved slices

**Depends on:** CON0, CON1; each implementation requires explicit ADR gate and CON2/CON3 test protocol.  
- Triage candidate gaps first (Complex Gateway, parallel/instantiating event gateways, repeatable conditional triggers, cyclic inclusive joins, sequential ad-hoc, conditional process start); confirm real scope and spec semantics individually.
- Prioritize correctness and Recovery over raw percentage. Each approved gap becomes a separate roadmap item/issue/ADR and **vertical** PR with compiler, engine, tests, modeler validity and replay, not a batch of unrelated semantic changes.
- **Acceptance:** only after accepted ADR, deterministic tests, full race/build/vet checks, reviewed standard semantics, recovery and documentation; programme must not mark supported merely because a negative rejection was added.

## Delivery rules and next action

Keep at most two active integration slices; today all slices are **planned**. Start **CON0** first after owner/coordinator confirmation. A finished planning PR is not completion of CON0. At each merge: update `docs/programs/bpmn-conformance/program.json` with actual status, issue/PR evidence, blockers and next step; regenerate `docs/programs/README.md` with `python3 scripts/programs.py`. For code, use red/green tests and run `go build ./...`, `go test ./...`, `go test -race -timeout=45m ./...`, `go vet ./...` and `gofmt -l .`.

**CON0 working evidence:** [normative crosswalk and source audit](bpmn-conformance-con0-audit.md), [OMG event legal-position matrix](bpmn-conformance-con0-event-matrix.md), and [all 43 Workflow Control-Flow Patterns](bpmn-conformance-con0-workflow-patterns.md). The unresolved per-attribute normative review, explicit denominator and maintainer acceptance are tracked in [Issue #1615](https://github.com/pblumer/atlas/issues/1615). Only an approved CON0 can unlock a conformance percentage; these documents do not assert a completed implementation.

**CON1 implementation evidence:** [candidate register](../../conformance/registry/registry.json), [generated normative candidate report](../../conformance/NORMATIVE_COVERAGE.md), [validator](../../scripts/conformance_registry.py) and [regression tests](../../scripts/test_conformance_registry.py). The two-step implementation was authorized together; CON1 output must not be accepted or treated as normative compliance until the CON0 reviewer and CI gates pass.

**CON2–CON4 working evidence (not yet accepted):** [exact diagnostic and execution oracles](../../conformance/normative_oracles_test.go), [event, end-event and flow execution oracles](../../conformance/normative_events_oracles_test.go), [exact negative diagnostics](../../conformance/normative_diagnostics_test.go), [midflight recovery and continuation](../../conformance/recovery_midflight_test.go), [independent differential test](../../conformance/differential/differential_test.go) and [reference translation](../../conformance/differential/reference/models/linear-independent.bpmn). These extend the reviewed **subset** of behavior and are not a completed statement-by-statement OMG assessment; consult [CON2 issue #1619](https://github.com/pblumer/atlas/issues/1619), [CON3 issue #1620](https://github.com/pblumer/atlas/issues/1620) and [CON4 issue #1621](https://github.com/pblumer/atlas/issues/1621).

**Second CON2/CON3 increment (2026-11-09, not yet accepted):** inline execution oracles now cover terminate end at root and subprocess scope, link throw/catch, an error end interrupting a concurrent sibling, escalation end (interrupting) and intermediate throw (non-interrupting), signal end, message end and intermediate message throw, exclusive-gateway default flow and the no-route incident, and uncontrolled flow without gateways. The mid-flight restart table grows from six to thirteen checkpoints (in-flight sequential multi-instance, compensation and transaction cancellation awaiting a handler, concurrent and half-answered event-subprocess runs, cancellation and compensation from an event subprocess). The register links these tests to 27 rows; ten rows move from `unverified` to `package-tested`. Implementation status is unchanged wherever the evidence covers only part of a row (FLOW-11, FLOW-13, FLOW-15, EVT-44); promoting it is a reviewer decision, not a consequence of a green test.

**Third CON2 increment (2026-11-09, not yet accepted): negative diagnostics.** `TestNegativeModels` only asserted that a model is refused; the new tests pin *which* diagnostic is given. Eight graph-wide faults (cross-scope flow, gateway without outgoing or incoming flow, boundary with incoming flow, cancel end outside a transaction, cancel boundary on a non-transaction, event gateway targeting a task, unresolvable timer-start schedule) are refused with a stable rule slug and the element id on both the deploy and the modeler path. Ten element-local faults (duplicate id, unknown error/escalation/signal/message reference, link throw without catch, unparsable condition, dangling flow, boundary on an unknown host, loop without bound) are refused, but under the generic `compile` rule with **no element field**; the id appears only in the message text. Three shapes the specification forbids are **deployed without error**: a start event with an incoming flow, an end event with an outgoing flow (the flow is silently never taken) and a gateway default that names a non-outgoing flow (ignored; the gateway parks with an incident and the modeler shows only the generic missing-default warning). These are characterised, not fixed: refusing them changes deploy acceptance and belongs in an ADR-gated slice (CON6 triage). Registry row FLOW-14 moves from `implemented` to `partial`.

**First CON6 proposal (2026-11-09, Proposed, not accepted):** [ADR-0547](../adr/0547-refuse-forbidden-sequence-flow-shapes.md). A further CON2 characterisation case shows that a gateway `default` naming *another* gateway's flow makes that flow the other gateway's default, which then routes there although the flow's condition is false. The ADR proposes three stage-5 rules (`start.incoming-flow`, `end.outgoing-flow`, `gateway.default-not-outgoing`) refused at deploy and tolerated on reload per ADR-0177/ADR-0393, keeping the compiled routing of stored definitions unchanged, and a typed `ElementError` so element-local compile diagnostics carry their element. No implementation until the owner accepts the record.

**CON6 first slice (2026-11-09): ADR-0547 accepted; part 1 delivered.** The three stage-5 rules refuse the four forbidden shapes at deploy and in the modeler; a stored definition with one of them reloads with the problem logged and routes exactly as before (compiler, conformance and API reload tests). Part 2, element locations for element-local compile diagnostics, is the next CON6 PR.

**ADR-0547 part 2 (2026-11-10): element locations.** `compiler.ElementError` anchors 103 structural compile-error sites; the ten element-local faults CON2 pinned now carry their element in the modeler, with message and rule unchanged and reload behaviour untouched. ADR-0547 is `Landed`; registry row FLOW-14 returns to `implemented` with its remaining limits stated.

**CON5 first increment (2026-11-10, not yet accepted):** [the provisional conformance report](../../conformance/CONFORMANCE_REPORT.md) is generated by `scripts/conformance_report.py` from the register, this programme's manifest and the test sources. It keeps each conformance class as its own denominator, separates the evidence axes, lists unsupported, partial, unverified and unknown rows, and records four deliberate deviations with their ADRs (`deviations` in the register). The counts the README, ROADMAP, conformance, TCK and differential documents state are written between `<!-- con:… -->` markers by the same script, and `--check` in CI fails on drift. No percentage appears while the denominator is unapproved. The optional UI gallery is not yet aligned.

**Second CON6 proposal (2026-11-10, Proposed, not accepted):** [ADR-0551](../adr/0551-complex-gateway.md), written against the verbatim OMG text of §10.6.5 and Tables 13.3 and 13.5. Researching it surfaced a hang in the existing inclusive join, characterised in `TestCON2InclusiveJoinWhoseUpstreamTokenEndsElsewhere`: a parked join is re-checked only when a token arrives, so it never fires when an upstream branch ends elsewhere. The ADR fixes that first (part 1) and then runs the Complex Gateway with reset markers in the element-instance lifecycle (part 2).

**ADR-0551 part 1 (2026-11-25): inclusive-join re-check.** A parked inclusive join is re-checked whenever a token leaves its instance, with the same rule an arrival uses, so a branch that ends elsewhere or is interrupted no longer hangs the instance. The CON2 characterisation became four oracles in `conformance/normative_joins_test.go`, among them a restart from the WAL with one branch parked. An instance that already hangs with nothing else live is not released automatically; that is an open follow-up.

**ADR-0551 part 2 (2026-12-02): Complex Gateway.** `<complexGateway>` runs both phases of Table 13.5 on reset markers in the element-instance lifecycle; ADR-0551 is `Landed`. Oracles in `conformance/normative_complex_test.go` cover WCP-9, -28, -30 and -31, a reset without a token, the no-route incident and a CON3 restart in waiting for reset. FLOW-10 moves from unsupported to partial; the WCP rows stay unverified until independent pattern verification. Open: the token simulation, migration of instances waiting on a complex gateway (refused for now), and instances hung before part 1.

**ADR-0551 follow-up closed (2026-12-02).** Releasing inclusive joins hung before part 1 needs no mechanism: there is no production installation besides the owner's own, and a new hang of this kind cannot arise since part 1. A drafted operator action was withdrawn.

**Third CON6 slice (ADR-0572, Accepted, Landed 2026-12-03):** [ADR-0572](../adr/0572-inclusive-join-path-rule.md). The inclusive join fires by Table 13.3's per-flow path rule: a token blocks only if it can reach an incoming flow without a token and none with one. The rule is shared with the complex gateway's reset (`IncomingReach`, `TokenBlocksJoin`), and the firing loop re-tests it before each firing. The former characterisation test is the Table 13.3 oracle in both variants; a cyclic oracle and a CON3 restart were added. FLOW-06 is `partial`: the rule is defined on cycles, and two joins that wait only for each other still stop the instance, as the text leaves them. A join can now fire earlier and sometimes more often (CHANGELOG *Changed*). The Design view's token simulation follows the same rule since 2026-12-04 (ADR-0096 note, e2e tests). CON4 compared the rule with bpmn-engine 26.0.6 on 2026-12-04 (`conformance/differential/joinrule_test.go`): the reference waits until no activity upstream of the join is running and joins all tokens in one firing, so it differs from atlas in three of four models and is no independent oracle for Table 13.3 there. The test pins both sides. The wording of Table 13.3 was checked against formal/2013-12-09 on 2026-12-04 (note in ADR-0572): the paraphrase the decision used agrees with the text, the consumption sentence is one token per flow, and no second statement of the rule exists; the text gives no path through a boundary event ("paths formed by sequence flow"), and atlas waits for an armed one all the same (see the end of this paragraph). Two readings go beyond the text: a live element instance counts as a token, and the condition is tested on arrival and whenever an element instance completes or is terminated. The table's sentences on the outgoing flows were checked the same day and have CON2 oracles (`conformance/normative_inclusive_split_test.go`); the one difference is the known incident instead of an exception, and DEV-02 now names the inclusive gateway too. Camunda 7.24.0, Zeebe 8.9.31, Flowable 8.0.0 and jBPM 7.74.1 were measured once on the same models on 2026-12-04 (table in ADR-0572): none uses the path rule, Flowable gives bpmn-engine's counts in every model, and Camunda 7, jBPM and Zeebe each leave at least one model without an end. The rule of each of the four was also read in its source and is as measured. A fifth model with a boundary event showed that the record was wrong on one point: atlas waits for a boundary event armed on a waiting activity, because the armed event is an element instance of its own. That is a third reading beyond the text, now recorded and pinned by two CON2 oracles; the token simulation follows it. The programme owner decided on 2026-12-04 that atlas keeps waiting. Open: rows FLOW-05 and FLOW-06 stay provisional until the owner's per-clause review.

**Row review (2026-12-04).** A requirement row can now be `reviewed`: a reviewer listed in the register reads it against the cited text and accepts it as it stands, recorded with name, date, the text it was read against and a fingerprint of the row ([register README](../../conformance/registry/README.md)). A row that changes afterwards fails the check until it is reviewed again or set back to `provisional`. A review is not a pass and does not approve the denominator; `denominatorApproved` stays false. No row is reviewed yet.
