# ADR-0572: Fire the inclusive join by Table 13.3's path rule

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-02
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** how other engines decide the join. Answered on 2026-12-04 for bpmn-engine
  (in CI), Camunda 7, Zeebe, Flowable and jBPM (measured once and read in their sources), see the notes under *Delivery and acceptance*:
  none of the five uses the path rule; bpmn-engine and Flowable agree with each other on all
  models, Camunda 7 and jBPM differ from them in the cyclic model, Zeebe in three. The wording of Table 13.3 was checked against the PDF on 2026-12-04
  (same place); three points where atlas reads more than the text says are recorded there. Also open: whether the "vicious circle" (two joins each waiting for
  the other) should be refused or warned about at deploy; this record leaves it as it is.
- **Question checked:** 2026-12

## Context and problem statement

OMG BPMN 2.0.2 Table 13.3 (p. 436) states when an inclusive gateway with several incoming flows
is activated. **Paraphrase:** this record was written without the PDF open. The wording was
checked against it on 2026-12-04; the quotation and what the check found are in the note *The
wording of Table 13.3* under *Delivery and acceptance*. The gateway is activated when:

- at least one incoming flow has a token; and
- for every path that starts at a sequence flow with a token, does not visit the gateway, and
  ends at an incoming flow **without** a token, there is also a path from the same start that does
  not visit the gateway and ends at an incoming flow **with** a token.

ADR-0551 quotes Table 13.5's verbatim form of the same rule for the complex gateway's reset. It
adds that the paths do not cross the boundary of the gateway's sub-process, which atlas expresses
by looking only at tokens in the gateway's own scope.

A token therefore keeps the join waiting only if it can reach an **empty** incoming flow and
**no occupied** one. A token that could also arrive on a flow that already has a token does not
hold the join back: it belongs to a later activation.

Atlas's join (ADR-0033) uses a coarser rule. It compiles one set per join, all nodes from which
the join can be reached, and waits while any live or in-flight token sits on one of them. That
is stricter than Table 13.3. Register row FLOW-05 says so ("stricter than the Table 13.3 path
rule, to be classified"), and ADR-0033 declares cycles unmodelled (row FLOW-06, unknown).

Two characterisation tests in `conformance/normative_joins_test.go` pin today's behaviour:

- **`TestCON2InclusiveJoinWaitsForATokenThatCanAlsoReachAnOccupiedFlow`.**
  - The split takes `a` and `x`, not `b`.
  - `a` reaches the join at once. `x` waits, and can later go either to `a`, which feeds the
    occupied flow, or to `b`, which feeds the empty one.
  - Table 13.3 fires the join for `a` now. Atlas waits for `x`.
  - Once `x` has gone to `a`, both rules have fired twice. They differ in when the first firing
    happens. Had `x` gone to `b`, Table 13.3 would fire twice and atlas once.
- **`TestCON2InclusiveJoinsThatWaitForEachOtherDeadlock`.**
  - Two joins each lie on the other's only path to one of their own empty flows. Each waits for
    the other, and the instance stops.
  - The literal Table 13.3 formula blocks both joins in the same way. This is therefore not a
    deviation; it is the case the text leaves without progress.

Atlas already implements the per-flow rule once. The complex gateway's reset (ADR-0551 part 2)
is Table 13.5's wording of the same clause. It runs on per-flow reach sets that do not pass the
gateway (`ComplexIncomingReach`) and on `TokenBlocksComplexReset`. Atlas's two gateways thus
answer the specification's one question in two ways.

## Decision drivers

- **Conformance.** The programme's goal is clause-13 execution semantics; FLOW-05 and FLOW-06 are
  the rows in question.
- **One rule.** The inclusive join and the complex gateway's reset should not disagree on a
  clause they share.
- **Cycles.** A rule over paths that "do not visit the gateway" is defined on a cyclic graph.
  ADR-0033's ancestor set is defined too, but is documented as unmodelled there.
- **No surprise without a record.** A join that fires earlier, and sometimes more often, is a
  behaviour change. There is no production installation to protect (owner, 2026-12-02), but the
  change must be visible in the CHANGELOG and the register.
- **Invariants.** Deterministic, decision captured by events (I4, I6); no work on the per-command
  path for processes without joins (I1).

## Considered options

1. **Adopt Table 13.3.** Per incoming flow, compile the nodes that reach it without passing the
   gateway. The join fires when no live or in-flight token blocks, where a token blocks if it
   reaches an empty flow and no occupied one. This is the rule the complex gateway's reset
   already uses.
2. **Keep today's rule as a recorded deviation.** Add a `deviations` entry for FLOW-05 with this
   ADR as its reason. Classify FLOW-06 as covered by the same deviation.
3. **Adopt Table 13.3 and resolve the vicious circle as well,** by firing joins that only wait for
   each other.

## Decision outcome

Chosen: **option 1.** The join decides by the clause the specification gives. It shares its rule
with the complex gateway's reset, and the vicious circle stays as the text leaves it.

### Why not keep today's rule

The strongest case for option 2 is that it is what many authors expect. They read "the join waits
for every branch that can still come" and draw `x` in the first model expecting one firing with
both tokens. It never fires more often than the text, and sometimes less. That means fewer
duplicated runs of whatever follows the join. A deviation entry would make the difference honest.

It is not chosen for three reasons:

- The register exists to move rows towards the text, and here the text is precise.
- Keeping it means keeping two answers to one clause inside atlas.
- The cases where the two rules differ are exactly those where a token could still arrive on a
  flow that already has one. There, BPMN's own model is that the second token belongs to the
  next activation. Waiting for it merges two activations into one, which is also a surprise, only
  a quieter one.

### Why not resolve the vicious circle

Releasing joins that wait only for each other needs a rule the text does not give. Option 3
would be a deviation of its own, in the permissive direction. The case is rare and visible: the
instance stops with every token parked on a join. A deploy-time warning is the cheaper follow-up
if it turns up.

### Design

**Compile.**
- For each inclusive gateway with more than one incoming flow, compute one reach set per incoming
  flow: a reverse walk from the flow's source that does not expand the gateway. This is
  `computeComplexReach`, generalised to both gateway kinds.
- `InclusiveJoinReach` (the union set) is kept only where something else reads it. It is removed
  if nothing does.

**Run.**
- `fireInclusiveJoinIfReady` replaces `TokenCanStillReach` with the per-flow test.
  - The occupied flows are those with an arrival parked on the join in this scope.
  - Every other incoming flow is empty.
  - A live token blocks if its node is in an empty flow's set and in no occupied flow's set.
  - An in-flight activation blocks under the same test on its target node. An in-flight
    activation of the join itself blocks if it comes on an empty flow.
- `TokenBlocksComplexReset` becomes that shared test. The complex gateway passes marked or
  occupied flows as satisfied, as today.
- **The firing loop re-tests before each firing.** Today the join fires repeatedly until its
  arrivals are used up, because "nothing more can arrive". Under the per-flow rule that no longer
  holds. After a firing consumes one token per occupied flow, a flow can become empty, and a
  token that did not block before may block now. The loop therefore re-evaluates the rule each
  round and stops when it blocks.
- Part 1's re-check (`IntentJoinRecheck`) calls the same function and needs no change.

**Replay and recovery.** Unchanged in kind. A firing is the existing `Completed`/`Activating`
chain, and replay applies events without deciding. A log written under the old rule replays to
the state it recorded. A join parked under the old rule is re-decided under the new one at its
next arrival or re-check. That is intended: it is the same as part 1's behaviour change, and no
production installation exists.

### Consequences

- **Positive:**
  - FLOW-05 loses its "stricter than Table 13.3" limitation.
  - FLOW-06 gets a defined rule on cycles, with the vicious circle stated as the text's own gap.
  - The inclusive join and the complex gateway share one rule and one implementation.
- **Negative / trade-offs accepted:**
  - A join can fire earlier, and in some models more often, than today. Authors who relied on the
    stricter synchronisation must model it otherwise, for example with a parallel join or a
    complex gateway whose activation condition counts flows.
  - The CHANGELOG entry goes under *Changed*, not *Fixed*.
  - The per-flow test does one set lookup per incoming flow per token in the scope. That is more
    than one lookup per token, and stays off the per-command path: it runs only on a join arrival
    or re-check.
- **Follow-ups / risks to watch:**
  - a deploy-time warning for joins that can only wait for each other;
  - the open question on other engines, answerable through CON4 (answered for bpmn-engine on
    2026-12-04, see the note below);
  - the token simulation in the Design view joins by quiescence (ADR-0033's rule), and should
    follow (done 2026-12-04, see the note below).

### Delivery and acceptance

One PR:
- **compiler:** per-flow reach for inclusive joins (shared with the complex gateway); compiler
  tests for a structured, a cyclic and a nested model;
- **engine:** the shared blocking test, the re-tested firing loop, `TokenCanStillReach` removed or
  reduced to what still needs it; unit tests for the earlier firing, the extra firing (`x` to `b`),
  the re-test between firings, and pass-through branches firing once (ADR-0033's reason for the
  in-flight scan);
- **conformance:**
  - the first characterisation test becomes an oracle for Table 13.3, in both variants (`x` to `a`,
    `x` to `b`);
  - a cyclic oracle: a join inside a loop, with a token on the loop;
  - the vicious-circle test stays and becomes FLOW-06's stated limit;
  - a CON3 restart with a join parked and a token that could also reach its occupied flow;
- **docs:** CHANGELOG under *Changed*; register FLOW-05 and FLOW-06; ADR-0033 gains a note
  pointing here.

The full check sequence in `AGENTS.md` must be green.

> **Implementation status (2026-12-03).** Accepted by the programme owner and landed in one PR.
>
> - **Compiler.** `IncomingReach(node)` gives the per-flow reach sets of every inclusive join and
>   every complex gateway (`computeIncomingReach`, formerly the complex gateway's
>   `computeComplexReach`). `InclusiveJoinReach` and its union set are removed: nothing else read
>   them. Compiler tests cover a structured join, a join on a cycle (the loop's nodes are in the
>   back flow's set only) and a nested subprocess (inner nodes are in no set).
> - **Engine.** `TokenBlocksJoin` is the shared test; it replaces `TokenCanStillReach` and
>   `TokenBlocksComplexReset`. A complex gateway's reset passes its marked and occupied flows as
>   satisfied, an inclusive join the flows with an arrival parked on it. `fireInclusiveJoinIfReady`
>   tests the rule before every firing and routes once, before the first. The satisfied flags live
>   in a processor-owned buffer.
> - **Tests.** Engine: the earlier firing, the extra firing (x to b), the re-test between firings,
>   and the per-flow test on in-flight tokens, including the join's own activation;
>   ADR-0033's pass-through test still passes unchanged. Conformance: the first characterisation
>   test is now the Table 13.3 oracle in both variants, a cyclic oracle (a loop token that can
>   return only to an occupied flow does not hold the join), the vicious circle as FLOW-06's stated
>   limit, and a CON3 restart with the join parked, a blocking token and a token that can also
>   reach the occupied flow. Mutation checks: testing the rule only before the first firing,
>   ignoring satisfied flows, and ignoring the join's own in-flight activation each make tests fail.
> - **Unchanged.** A boundary event is not an edge from its host in the reach sets,
>   under the old rule and the new one: the host is in the reach set of what its outgoing flows
>   reach, not of what its boundary events reach. **Corrected on 2026-12-04:** this sentence went
>   on to say that a token on a host therefore does not hold a join its boundary events lead to.
>   That is wrong. A boundary event armed on the host is an element instance of its own, on the
>   boundary event's node, and the token test counts it; see *A boundary event at the join*
>   below. The open question on other engines stands.
>
> **Token simulation (2026-12-04).** The Design view's token simulation (ADR-0096) joins by the
> same rule. Its join waits while a resting token, an in-flight token or a token parked on another
> join can reach an incoming flow without a token and none with one; paths do not pass the join.
> A firing consumes one token per occupied flow, and the rule is re-tested before each firing.
> End-to-end tests
> (`e2e/gateways.spec.mjs`, `e2e/inclusive-pathrule.bpmn`) show the join firing for the first
> branch while a token that can still reach the occupied flow waits upstream, and a second firing
> when that token takes the other flow. **Corrected on 2026-12-04:** the simulation was written to
> treat a boundary event as no edge from its host, "as in the engine", and so fired a join the
> engine holds. It now counts a boundary event on an activity that holds a token as a token of
> its own (`e2e/inclusive-boundary.bpmn`, two tests that fail without it); see *A boundary event
> at the join* below.
>
> **Comparison with bpmn-engine (CON4, 2026-12-04).** `TestDifferentialInclusiveJoinRule` in
> `conformance/differential/joinrule_test.go` runs this record's models on atlas and on
> bpmn-engine 26.0.6 (`bpmn-elements` 18.1.2) and pins both.
>
> - bpmn-engine does **not** use the path rule. Its converging gateway watches the activities
>   upstream of the join and fires once none of them is running. In when it fires, that is
>   option 2, the rule atlas had before this record.
> - It also joins every token that arrived meanwhile in one firing. In the first model, with
>   `x` going to `a`, it fires once for both tokens of the same flow; atlas fired twice under the
>   old rule and fires twice under the new one (ADR-0290).
> - Counts of the task behind the join, while the other task waits and at the end: first model,
>   `x` to `a`: atlas 1 and 2, bpmn-engine 0 and 1. `x` to `b`: atlas 1 and 2, bpmn-engine 0 and 1.
>   Cyclic model: atlas 1 and 1, bpmn-engine 0 and 1. A control whose waiting token cannot reach
>   the join: both 1 and 1.
> - The boundary model (added 2026-12-04, see *A boundary event at the join* below): atlas 0 and
>   1 whether the waiting task completes or its boundary timer fires; bpmn-engine 1 and 1 when
>   the task completes, 1 and 2 when the timer fires. bpmn-engine does not wait for a boundary
>   event.
>
> What follows from it: bpmn-engine is no independent oracle for Table 13.3 in these cases, and
> the decision above rests on the text alone. The comparison does not show which reading is
> right. Camunda 7, Zeebe, Flowable and jBPM follow in the next note.
>
> **Camunda 7, Zeebe, Flowable and jBPM (measured once, 2026-12-04).** The same models were run
> once on Camunda 7.24.0 (`org.camunda.bpm:camunda-engine`, in-memory H2), on Zeebe 8.9.31
> (`io.camunda:zeebe-process-test-engine`, the embedded engine), on Flowable 8.0.0
> (`org.flowable:flowable-engine`, in-memory H2) and on jBPM 7.74.1.Final (`org.jbpm:jbpm-bpmn2`,
> a session without persistence), all from Maven Central. The first three ran on Java 21. jBPM
> did not start on Java 21 and ran on Java 17. This is a
> record, not a test: nothing in the repository or in CI repeats it. The models have the element
> ids and flows of the reference models under `conformance/differential/reference/models/`. The
> tasks are plain tasks (script tasks on jBPM), the waiting task is a user task on Camunda 7,
> Flowable and jBPM and a job on Zeebe, and the conditions are constants. Flowable ran the files
> Camunda 7 ran, unchanged. On Zeebe and on jBPM the split's flows without a condition got a
> condition that is true (see the last point). jBPM refused a task with more than one incoming
> flow until the system property `jbpm.enable.multi.con` was set; without it jBPM built only
> the control model.
>
> Runs of the task behind the join, while the other task waits and at the end:
>
> | Model | atlas | bpmn-engine 26.0.6 | Camunda 7.24.0 | Zeebe 8.9.31 | Flowable 8.0.0 | jBPM 7.74.1 |
> |-------|-------|--------------------|----------------|--------------|----------------|-------------|
> | waiting token cannot reach the join | 1, 1 | 1, 1 | 1, 1 | 1, 1 | 1, 1 | 1, 1 |
> | first model, `x` to `a` | 1, 2 | 0, 1 | 0, 1 | 0, 1; does not end | 0, 1 | 0, 1 |
> | first model, `x` to `b` | 1, 2 | 0, 1 | 0, 1 | 0, 1 | 0, 1 | 0, 1 |
> | cyclic model | 1, 1 | 0, 1 | 0, 0; does not end | 1, 1 | 0, 1 | 0, 0; does not end |
> | boundary model, the task completes | 0, 1 | 1, 1 | 1, 1 | 0, 0; does not end | 1, 1 | 1, 1 |
> | boundary model, the timer fires | 0, 1 | 1, 2 | 1, 2 | 0, 1 | 1, 2 | 1, 2 |
>
> "Does not end" means the process instance was still active when the measurement stopped. The
> boundary model is described in *A boundary event at the join* below.
>
> - **Camunda 7** waits while the other token can reach the join at all, and joins every token
>   that arrived in one firing, like bpmn-engine. In the cyclic model the waiting token then ends
>   elsewhere and the join is not tested again: the token on the join stays, and the instance
>   does not end. That is the hang ADR-0551 part 1 removed from atlas. Its source states this
>   rule (`InclusiveGatewayActivityBehavior.activatesGateway`): the join fires if as many
>   executions wait in it as it has incoming flows, and otherwise only if no other execution of
>   the scope can reach the gateway. The test has one caller, the arrival of an execution at the
>   gateway, which is why nothing tests the join again in the cyclic model.
> - **Zeebe** fires in the cyclic model while the other task still waits, and waits in the first
>   model: a token holds the join if it can reach an incoming flow without a token, whether or
>   not it can also reach one with a token. Its source states this rule
>   (`ProcessInstanceStateTransitionGuard.canActivateInclusiveGateway`,
>   `BpmnInclusiveGatewayBehavior`): the join fires if every incoming flow was taken, and
>   otherwise only if no active element and no active flow of the scope has a path to the
>   gateway; the search leaves out "paths ending on an incoming sequence flow of the gateway
>   that was already taken". That is the first half of the table's rule without its second half.
>   A firing takes one token per incoming flow and keeps the rest "for the next activation",
>   as atlas does (ADR-0290). In the first model with `x` going to `a`, Zeebe fires once when
>   the second token arrives on the same flow and leaves the other token on that flow: the
>   instance does not end. In the source the join's activation is requested where a sequence
>   flow into it is taken; no other place that tests a waiting join was found.
> - **Flowable** gives the counts of bpmn-engine in all four models, and every instance ends. It
>   waits while the other token can reach the join at all and joins every token that arrived in
>   one firing. Unlike Camunda 7 it tests the join again in the cyclic model once the waiting
>   token has ended elsewhere. Its source states this rule: `InclusiveGatewayActivityBehavior`
>   (sources of `flowable-engine` 8.0.0) keeps the arrived executions "until ALL executions that
>   CAN reach the inclusive gateway have reached it" and repeats the check "on execution
>   changes". It tests whether an execution can reach the gateway, not which incoming flow it
>   can reach, and on firing it removes every other execution waiting in the gateway.
> - **jBPM** gives the counts of Camunda 7 in every model, the cyclic model that does not end
>   included. Its source states the rule (`JoinInstance.existsActiveDirectFlow` in `jbpm-flow`):
>   the join fires unless an active node instance of the same level has a path to the join over
>   its outgoing connections. In the source the test runs where the join is triggered by an
>   arriving token.
> - **No engine agrees with atlas** on the two variants of the first model. Among the five,
>   bpmn-engine and Flowable agree with each other on all models; Camunda 7 and jBPM differ from
>   them in the cyclic model only; Zeebe differs in the cyclic model, in the first model with
>   `x` going to `a` and in the boundary model. Four of the five wait while the other token can
>   reach the join at all, which is the rule atlas had before this record. The comparison counts
>   engines; it does not show which reading of the table is right, and the table's text stays
>   the only authority for this record.
> - **Boundary events.** bpmn-engine, Camunda 7, Flowable and jBPM do not wait for a boundary
>   event: the join fires while the task with the boundary event waits, and fires a second time
>   when the timer's token arrives. Zeebe waits, and its search visits an activity's boundary
>   events in the source. When the task then completes without the timer, Zeebe does not test
>   the join again and the instance does not end. Atlas waits too, tests again when the boundary
>   event is disarmed, and ends in both cases. An earlier version of this note said that atlas,
>   like Camunda 7 and Flowable, does not follow boundary events; that was read from the reach
>   sets and not measured, and it is wrong.
> - **A difference at the split.** Zeebe did not take a flow without a condition out of an
>   inclusive gateway: with no condition true and no default it raised an incident. Its source
>   evaluates only the flows that have a condition, unless the gateway has a single outgoing
>   flow (`InclusiveGatewayProcessor`). Atlas takes such a flow (§8.4.13, see *The table's other
>   sentences* below). Camunda 7, Flowable and bpmn-engine took it. jBPM refused to build a
>   model whose inclusive split has a flow without a condition.
>
> The versions are the ones named; other versions were not run. The harnesses were small Java
> programs written for this measurement and are not part of the repository. (Since 2026-12-04 the
> measurement can be repeated by hand with the engine survey in `conformance/survey/`, which runs
> the same engines on these models, each split flow given an explicit condition; its first run
> gave the counts of the table above.) The sources read are
> the `sources` jars of the same versions on Maven Central (`camunda-engine` 7.24.0,
> `zeebe-workflow-engine` 8.9.31, `flowable-engine` 8.0.0, `jbpm-flow` 7.74.1.Final), read on
> 2026-12-04. Only the classes
> named were read; that no other code changes the result is not shown by the reading, only by
> the four measurements.
>
> **The wording of Table 13.3 (checked 2026-12-04).** Verbatim from formal/2013-12-09, the PDF at
> the register's `standardUrl`, read on 2026-12-04. §13.4.3 starts on p. 435; Table 13.3 is on
> p. 436. The bullets and dashes of the table are written out as a sentence here:
>
> "The Inclusive Gateway is activated if • At least one incoming Sequence Flow has at least one
> token and • For every directed path formed by sequence flow that - starts with a Sequence Flow f
> of the diagram that has a token, - ends with an incoming Sequence Flow of the inclusive gateway
> that has no token, and - does not visit the Inclusive Gateway. • There is also a directed path
> formed by Sequence Flow that - starts with f, - ends with an incoming Sequence Flow of the
> inclusive gateway that has a token, and - does not visit the Inclusive Gateway. Upon execution,
> a token is consumed from each incoming Sequence Flow that has a token."
>
> What the check found:
>
> - **The paraphrase above agrees with the text.** The rule is stated per sequence flow `f` that
>   has a token: if `f` reaches an incoming flow without a token, it must also reach one with a
>   token, both over paths that do not visit the gateway. That is the test this record decided.
> - **One token per flow.** "A token is consumed from each incoming Sequence Flow that has a
>   token" is ADR-0290's one token per flow per firing. Joining two tokens of the same flow in
>   one firing, as bpmn-engine does in the first model, is not what this sentence says.
> - **It is the only statement of the rule.** §10.6.3 (p. 291) describes the converging gateway in
>   prose only: a token "MAY be synchronized with some other tokens that arrive later at this
>   Gateway", with a reference to the precise behaviour. No second formulation was found in the
>   document.
> - **No sub-process sentence.** Table 13.5 ends its rule with "If the Complex Gateway is
>   contained in a Sub-Process, then no paths are considered that cross the boundary of that
>   Sub-Process." Table 13.3 has no such sentence. Atlas looks only at the gateway's own scope for
>   both gateways. For Table 13.3 that follows from the paths being formed by sequence flow:
>   §7.6.1 (p. 40) says the objects within a Sub-Process cannot be connected to objects outside
>   of it.
>
> Where atlas reads more than the text says:
>
> 1. **A token inside an element.** The text counts tokens on sequence flows. It does not say how
>    a token counts that a running activity or a waiting event holds. Atlas treats a live element
>    instance as a token that can go wherever its node's outgoing flows lead. Without that, a
>    join would not wait for a running task, and the Structured Synchronizing Merge the table
>    lists (WCP-7) would not hold. It is still an interpretation.
> 2. **A condition, not a moment.** "Is activated if" states a condition on the tokens and no
>    instant at which it is tested. Atlas tests it when a token arrives at the join and whenever
>    an element instance of the process instance completes or is terminated (ADR-0551 part 1).
>    Those are the moments at which the positions of the tokens change.
> 3. **An armed boundary event is a token.** Added on 2026-12-04, see *A boundary event at the
>    join* below. The text names no boundary events. Atlas arms a boundary event as an element
>    instance next to its host, and reading 1 then makes it a token on the boundary event's
>    node. A join waits for it like for any other token. The programme owner decided on
>    2026-12-04 to keep this.
>
> Where the text settles something this record listed as open:
>
> - **Boundary events.** The paths are "formed by sequence flow", and a boundary event's
>   attachment to its host is not a sequence flow. So the wording gives no path from a host
>   through its boundary event. **Corrected on 2026-12-04:** this point went on to say that atlas
>   therefore fires a join while the host runs and fires again when a token leaves through the
>   boundary event. Atlas does not; reading 3 above keeps the join waiting. What the wording
>   alone gives is what bpmn-engine, Camunda 7, Flowable and jBPM do.
> - **The vicious circle.** The text has no clause for two joins that wait for each other. The
>   formula leaves both waiting, as this record says.
>
> **A boundary event at the join (measured 2026-12-04).** The comparison had no model with a
> boundary event, and this record said in three places that a boundary event is no edge from its
> host and that a join therefore does not wait for one. The reach sets are as described, the
> conclusion was not measured, and it is wrong.
>
> - **The model.** The control model with an interrupting boundary timer `bx` on the waiting
>   task `x`. `x` leads to an end event and reaches no incoming flow of the join. `bx` leads to
>   `b`, which feeds the join's empty flow.
> - **What atlas does.** The join waits while `x` waits. If `x` completes, `bx` is disarmed and
>   the join fires for the one token it holds. If the timer fires, its token arrives on the
>   empty flow and the join fires once for both flows. One firing in both cases.
> - **Why.** A boundary event is armed as an element instance of its own, in the scope of its
>   host and on the boundary event's node (ADR-0040). The token test counts live element
>   instances, and the boundary event's node is in the reach set of the flow its outgoing flows
>   lead to. Disarming terminates the instance, which is one of the moments the join is tested
>   again (ADR-0551 part 1). No code decides this for boundary events; it follows from reading 1
>   of the wording note.
> - **A token of its own, not a way out of its host.** The armed boundary event is tested apart
>   from its host. In the same model with `x` leading to `a`, `x` reaches the occupied flow and
>   does not block, but `bx` reaches only the empty flow and does: the join waits. Read as one
>   more way out of `x`, the boundary event would not block there, because `x` could also reach
>   an occupied flow. Atlas waits in more cases than that reading would.
> - **Against the text.** Table 13.3 speaks of tokens on sequence flows and of paths formed by
>   sequence flow. It gives no path from an activity through its boundary event, and it does not
>   name a token for a boundary event that has not fired. Atlas's waiting is therefore a third
>   reading beyond the text, recorded under *Where atlas reads more than the text says*. The
>   case for it: the join does not fire twice for what a modeller draws as one merge. The case
>   against: four of the five other engines fire at once, and the text does not ask for the
>   wait. **Decided by the programme owner on 2026-12-04: atlas keeps waiting.** It stays a
>   reading beyond the text and is recorded as one; the oracles below pin it.
> - **Tests.** `TestCON2InclusiveJoinWaitsForAnArmedBoundaryEvent` and
>   `TestCON2ArmedBoundaryEventIsATokenOfItsOwn` in `conformance/normative_joins_test.go`; the
>   cases `boundary-not-taken` and `boundary-taken` of `TestDifferentialInclusiveJoinRule` with
>   `join-boundary.bpmn`. Mutation check: leaving boundary events out of the token test fails
>   both oracles.
> - **Not looked at.** A non-interrupting boundary event, a boundary event on a sub-process, and
>   the complex gateway's reset, which uses the same token test.
>
> **The table's other sentences.** They govern the outgoing flows, and this record does not change
> them. Checked against the engine on 2026-12-04, with CON2 oracles in
> `conformance/normative_inclusive_split_test.go`:
>
> - "For every condition which evaluates to true, a token MUST be passed on the respective
>   Sequence Flow." Atlas does so.
> - "If and only if none of the conditions evaluates to true, the token is passed on the default
>   Sequence Flow." Atlas does so. A condition on the default flow is ignored, as Table 10.124
>   (p. 292) requires: "Any such Expression SHALL be ignored."
> - A flow without a condition is not named by the table. §8.4.13 (p. 96) takes the default "only
>   if all the other outgoing Sequence Flows from the Activity or Gateway are not valid (i.e.,
>   their condition Expressions are false)". Atlas takes a flow without a condition always, and
>   then not the default. That follows §8.4.13; read alone, the table's sentence would also give
>   the default a token. (Citation corrected 2026-12-04: earlier "§8.3.13 (p. 95)", which is the
>   numbering of BPMN 2.0; in formal/2013-12-09 the clause is 8.4.13 and the sentence is on p. 96.)
> - "In case all conditions evaluate to false and a default flow has not been specified, the
>   Inclusive Gateway throws an exception." **Atlas deviates:** it raises an incident on the
>   gateway and keeps the token there (ADR-0273). The register had this as DEV-02 for the
>   exclusive gateway only; it now names the inclusive gateway too.
> - The text says nothing about a condition that cannot be evaluated. Atlas raises the same
>   incident.
>
> Not covered by this check: earlier editions of the specification and ISO/IEC 19510, and the
> owner's per-clause review of rows FLOW-05 and FLOW-06, which stay `provisional`. WCP-37 and
> WCP-38, which the table lists, are unverified in the register.

## Pros and cons of the options

### Option 1 — Table 13.3
- Good: the text's rule; one rule for both gateways; defined on cycles.
- Bad: earlier and sometimes extra firings compared with today; a little more work per decision.

### Option 2 — recorded deviation
- Good: no behaviour change; matches a common intuition; never fires more often than the text.
- Bad: keeps two answers to one clause in atlas; merges what BPMN treats as two activations; the
  register row stays partial for a reason atlas chose.

### Option 3 — Table 13.3 plus vicious-circle release
- Good: no instance stops in that pattern.
- Bad: a rule the text does not contain; a permissive deviation; rare case.

## Links

- refines ADR-0033 (inclusive gateway join synchronization)
- relates to ADR-0551 (re-check, complex gateway reset), ADR-0290 (one token per flow per firing)
