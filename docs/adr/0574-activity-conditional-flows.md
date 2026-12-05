# ADR-0574: An activity evaluates the conditions on its outgoing flows

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-04
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** whether a condition on a sequence flow that leaves an event should gate that flow, as the general sentence of clause 8.4.13 says, and whether a condition on a flow leaving a parallel or an event-based gateway should be refused at deploy, as the clause forbids it. This record leaves both as they were and warns.
- **Question checked:** 2026-12

## Context and problem statement

The engine survey of the BPMN conformance programme (2026-12-04, `conformance/survey/`)
ran three cases in which a sequence flow leaving an activity carries the condition
`false`: `activity-cond-one-true`, `activity-cond-none-true` and `activity-mixed-false`.
In all three atlas put a token on that flow.

The cause is one function. An activity that completed took its outgoing flows with
`takeOutgoingFlows`, which activates the target of every flow and reads neither the
flow's condition nor its default mark. The compiler did compile the condition (every
`<conditionExpression>` is compiled, whatever the flow leaves), so the model deployed
and the condition was dropped without a word. The `default` attribute of an activity
was not read at all.

OMG BPMN 2.0.2 (formal/2013-12-09) says otherwise:

- Clause 13.3.1 (p. 427): "If an Activity has multiple outgoing Sequence Flows, all of
  them will receive a token when the Activity transitions to the Completed state." and
  then "Multiple outgoing Sequence Flows with conditions behaves as an inclusive
  split." and "A mix of multiple outgoing Sequence Flows with and without conditions is
  considered as a combination of a parallel and an inclusive split".
- Clause 8.4.13 (p. 95): "A Sequence Flow can optionally define a condition Expression,
  indicating that the token will be passed down the Sequence Flow only if the
  Expression evaluates to true."
- Clause 8.4.13 (p. 96): "A Sequence Flow that has an Exclusive, Inclusive, or Complex
  Gateway or an Activity as its source can also be defined with as default." and "The
  default Sequence Flow is taken (a token is passed) only if all the other outgoing
  Sequence Flows from the Activity or Gateway are not valid (i.e., their condition
  Expressions are false)."
- Clause 8.4.13 (p. 95): "If a conditional Sequence Flow is used from a source Activity,
  then there MUST be at least one other outgoing Sequence Flow from that Activity."

No ADR and no entry of the deviation register recorded the behaviour. The register rows
FLOW-11 and FLOW-15 said "conditional flows leaving an activity are not covered.
Implementation status left for reviewer."

Of the five other engines the survey measures, bpmn-engine 26.0.6, Camunda 7.24.0 and
Flowable 8.0.0 follow the condition; Zeebe 8.9.31 takes every flow, as atlas did; jBPM
7.74.1 follows the condition where every flow has one, and on a mix does not take the
flow without a condition or fails.

The question: what does an activity do with the conditions and the default mark of its
outgoing flows, and what does it do when they leave it no flow to take?

## Decision drivers

- The text is plain for activities, and the model already says what the author meant.
  A condition that is compiled and then ignored is the worst of the possible answers.
- An activity without such a flow is the common case by far and sits on the hot path;
  it must not pay for the rule (I1, I5).
- A token must not vanish. ADR-0273 decided that for gateways, and the reasons hold
  here unchanged.
- An activity has done work when it completes: a job finished, output mappings ran, a
  local scope was dropped. Whatever happens when it cannot route must not repeat any of
  that.
- A stored definition must load (ADR-0177, ADR-0393).

## Considered options

1. Leave it and record a deviation.
2. Refuse a condition on a flow leaving an activity at deploy.
3. Have the compiler insert a hidden inclusive gateway behind the activity.
4. Let the activity decide when it completes; when no flow can be taken, complete and
   produce no token.
5. Let the activity decide when it completes; when it cannot decide, park it with an
   incident before it completes.

## Decision outcome

Chosen option: **5, "decide at completion, park when there is no route"**.

### The rule

An activity that has an outgoing flow with a condition, or a default flow, decides
when it completes which of its flows get a token:

- a flow without a condition always does;
- a flow with a condition does if and only if the condition evaluates to true;
- the default flow does if and only if no other flow does. A condition on the default
  flow is not read, as on a gateway (Table 10.124).

This is the decision of the inclusive split, which clause 13.3.1 names, and the engine
uses one function for both (`inclusiveRoute`). The conditions are evaluated over the
scope the flows are in, after the activity's output mappings were applied and its local
scope dropped, so they see what the activity produced and nothing it kept to itself.

An activity all of whose flows are without a condition and which has no default is
untouched: it takes every flow, on the code path it always took. The compiler decides
which activity is which once (`CompiledNode.ConditionalOut`); the runtime reads one flag.
The flag fills the last free byte of the node's padding, so the node does not grow.

### When it cannot decide

If no flow can be taken (every condition is false and there is neither a default nor a
flow without a condition) or a condition cannot be evaluated, the activity does **not**
complete. No `Completed` event is written, nothing downstream runs, its boundary events
stay armed, and an incident with the reason `IncidentNoFlowTaken` names the activity.
An unevaluable condition is not a false one: treating it as false would take the
default, which nobody chose (ADR-0273).

Resolving the incident decides again, against the variables as they are then, and does
nothing else: the completion behaviour, the output mappings and the scope drop are not
run a second time. That is why the incident carries its own reason; the resume cannot
be inferred from the node type, which already means something else for a user task and
a call activity. If the activity still cannot route it parks again on a fresh incident.

The flows of a multi-instance activity belong to its body: they are decided once, when
the last iteration has drained, and an iteration never routes. A sub-process decides
when its scope has drained, over the scope its flows are in, and resolving does not run
its content again. An interrupting boundary event on a parked activity still fires and
takes the activity and its incident with it. Each of the three has a test. An activity
inside an ad-hoc sub-process that parks does not give the ad-hoc its completion
checkpoint until it is resolved; that follows from the code and has no test of its own.

Where the text says an inclusive split without a route throws an exception, atlas
raises an incident. That is the deviation DEV-02 already records for gateways; it now
covers activities.

### The `default` attribute

The compiler reads `default` on every activity element. A default that names a flow
which does not leave the declaring element is refused at deploy by the existing rule
`gateway.default-not-outgoing`, for an activity as for a gateway (ADR-0547).

On a reload a foreign default marks nothing where an activity is involved: an activity
did not read the mark before, so a gateway naming an activity's flow had no effect and
an activity's own attribute had none, and marking the flow now would start to re-route
a stored definition. A gateway naming another gateway's flow keeps the mark it always
got (ADR-0547).

### Two warnings

- `activity.missing-default`: every outgoing flow of the activity has a condition and
  there is no default. With a single outgoing flow the message also says that BPMN
  requires at least one other outgoing flow beside a conditional one. A warning and not
  an error, like `gateway.missing-default`: whether a condition holds is data.
- `flow.condition-ignored`: a flow with a condition leaves an event, a parallel gateway
  or an event-based gateway. atlas takes it whenever its source completes. See the open
  question.

### Consequences

- **Positive:** the three survey cases behave as the text says, two of them fully and
  `activity-cond-none-true` up to DEV-02. A condition on an activity's flow means what it
  says. An activity can have a default flow.
- **Positive:** nothing on the hot path changes for an activity without such a flow.
  The decision allocates nothing (the processor's `routeBuf`). The decision is made
  while a command is processed and what follows from it is recorded as events, so replay
  reads it and does not make it again (I4, I6).
- **Negative / trade-offs accepted:** a deployed definition that has a condition on an
  activity's flow, or a `default` on an activity naming one of its own flows, routes
  differently after the upgrade: the flow that always got a token gets one only when
  the rule gives it one. That is the correction. The owner stated on 2026-12-04 that
  there are no production installations to consider.
- **Negative / trade-offs accepted:** an activity can now stop with an incident after
  its work is done. An operator sees a finished job and a parked activity. The message
  names the cause, and the warning `activity.missing-default` names the shape at deploy.
- **Negative / trade-offs accepted:** the incident API classifies incidents by a closed
  list of types; the new one reads `timer`, as a gateway's routing incident and every
  other job-less one does. Not changed here.
- **Follow-ups / risks to watch:** the modeler was half way when this record was
  written: its replace menu (bpmn-js) offers "Default flow" and "Conditional flow" on a
  flow leaving an activity and draws both markers, but the panel showed the FEEL
  condition field only for a flow leaving an exclusive, inclusive or complex gateway.
  Closed on 2026-12-05, see "As built: the modeler's panel" below. The open question above. Whether a token count per branch (`fork`) should follow
  the decision instead of the model: an activity with several outgoing flows mints a
  token per taken flow even when one flow is taken, which is what it did before.

### As built: the modeler's panel (2026-12-05)

The properties panel (`api/web/editor.js`) offers the condition of a flow leaving an
activity, with these rules:

- **Where the field appears.** On a sequence flow whose source is a task of any kind, a
  sub-process, a transaction, an ad-hoc sub-process or a call activity, when that
  activity has more than one outgoing flow, or when the flow already carries a
  `conditionExpression`. A lone plain flow between two activities shows no condition
  group: clause 8.4.13 requires another outgoing flow beside a conditional one, and
  most flows never get a condition. A lone flow that carries one (another tool can
  write it, and so can the replace menu) shows the field, because the engine evaluates
  it and the author has to be able to read and clear it.
- **The default flow** shows a text saying what it is and no field, as a gateway's
  default does. The panel has no control of its own for setting the default; the
  replace menu on the flow sets it, the same way as for a gateway.
- **The Design tab** points to the Implement tab only when such a flow carries a
  condition. A gateway branch is told either way, as before.
- **The text under the field** names the activity rule. With it the inclusive gateway
  got its own text; it had shown the exclusive gateway's ("the first branch whose
  condition holds is taken").

Not changed: the replace menu's "Conditional flow" writes an empty expression, which
the canvas draws as a conditional flow and the compiler reads as no condition. The
panel then shows an empty field. Flows leaving an event or a parallel or event-based
gateway get no field; their conditions are still not evaluated (the open question).

Verified in Chromium by `e2e/activity-flow-modeler.spec.mjs` (nine tests; they fail
without the change, apart from the one that asserts the absence of the field).

## Pros and cons of the options

### 1. Leave it and record a deviation
- Good: no change, no risk.
- Bad: the text is unambiguous for activities, three of five other engines follow it,
  and the model silently means something else than it says. A deviation is for a
  decision; this was an omission.

### 2. Refuse a condition on a flow leaving an activity at deploy
- Good: nothing is ignored silently; small.
- Bad: refuses what the specification defines. Models from other tools that use the
  construct would not deploy.

### 3. A hidden inclusive gateway inserted by the compiler
- Good: reuses the gateway's behaviour whole, parking and resume included.
- Bad: an element nobody drew appears in every per-element view (history, visit counts,
  the instance diagram), element ids are indices and shift, and the incident names a
  node that is not in the diagram. The activity's default would become the hidden
  gateway's. The inclusive gateway's own join rule would have to be kept away from it.

### 4. Decide at completion; no route completes without a token
- Good: no new incident; matches a literal reading in which a false condition simply
  passes no token.
- Bad: the token vanishes and the scope may drain around it or hang, with nothing to
  show why: the defect ADR-0273 removed from gateways. Clause 13.3.1 gives the
  construct the behaviour of an inclusive split, and that one throws without a route.

### 5. Decide at completion; park when there is no route (chosen)
- Good: follows the text, keeps the token visible, shares the decision with the
  inclusive gateway, costs one flag read elsewhere.
- Bad: a second place that parks, with its own resume path; an activity can stop after
  its work is done.

## Links

- relates to [ADR-0273](0273-gateway-routing-incident.md): the gateway that cannot route; the same reasons, and DEV-02
- relates to [ADR-0547](0547-refuse-forbidden-sequence-flow-shapes.md): default declarations and the reload rule
- relates to [ADR-0177](0177-reload-skips-the-deploy-gate.md) and [ADR-0393](0393-a-rule-added-later-is-a-gate-on-deploy.md): a rule gates a deploy, not a reload
- relates to [ADR-0572](0572-inclusive-join-path-rule.md): the inclusive gateway whose split rule is shared
- evidence: `conformance/survey/` cases `activity-cond-both-true`, `activity-cond-one-true`, `activity-cond-none-true`, `activity-mixed-true`, `activity-mixed-false`
