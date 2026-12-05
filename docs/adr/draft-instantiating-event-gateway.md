# ADR-DRAFT: An event-based gateway without an incoming flow starts the process

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-05
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** whether a timer behind such a gateway should accept a cycle, which this record allows by treating the event as a start event; whether a receive task behind it should start the process (the text allows receive tasks in the gateway's configuration, and atlas runs none there); and whether several such gateways in one process should run once atlas correlates a message to an existing instance at a process start. The Parallel form (register row FLOW-08) is the same question from the other side and stays refused.
- **Question checked:** 2026-12

## Context and problem statement

Register row FLOW-09 of the BPMN conformance programme is "Instantiating event-based
gateway". atlas refused it at deploy: a gateway marked `instantiate="true"` got the
finding `event-gateway.kind` (#804). Before that rule the model deployed and the gateway
ran as the choice inside an instance, which is not what the diagram says.

OMG BPMN 2.0.2 (formal/2013-12-09) gives the construct in two places.

Clause 10.6.6 (pp. 297–299):

- "Event Gateways can be used to instantiate a Process. By default the Gateway's
  instantiate attribute is false, but if set to true, then the Process is instantiated
  when the first Event of the Gateway's configuration is triggered."
- "If the Event Gateway's instantiate attribute is set to true, then the marker for the
  Event Gateway looks like a Multiple Start Event (see Figure 10.118)."
- "In order for an Event Gateway to instantiate a Process, it MUST not have any incoming
  Sequence Flows."
- "There can be multiple such Event-Based Gateways at the start of a Process. Ordinary
  Start Events and Event-Based Gateways can be used together."
- On the configuration (p. 297): the targets are intermediate events or receive tasks,
  and "MUST NOT have any additional incoming Sequence Flows".

Clause 10.5.6, "Handling Start Events" (pp. 274–275):

- "Exclusive start: the most common scenario for starting a Process is its
  instantiation by exactly one out of many possible Start Events. Each occurrence of one
  of these Events will lead to the creation of a new Process instance. … Note that a
  single Multiple Start Event that contains the Message Event Definitions would behave
  in the same way."
- "A Process can also be started via an Event-Based Gateway … In that case, the first
  matching Event will create a new instance of the Process, and waiting for the other
  Events originating from the same decision stops, following the usual semantics of the
  Event-Based Exclusive Gateway. Note that this is the only scenario where a Gateway can
  exist without an incoming Sequence Flows."
- "It is possible to have multiple groups of Event-Based Gateways starting a Process,
  provided they participate in the same Conversation and hence share the same
  correlation information. In that case, one Event out of each group needs to arrive;
  the first one creates a new Process instance, while the subsequent ones are routed to
  the existing instance, which is identified through its correlation information."

What atlas has: message, timer and signal start events, each indexed at deploy so that
the event creates an instance at that start event (ADR-0035, ADR-0051, ADR-0088); the
event-based gateway inside an instance, where the gateway arms every catch event behind
it and the first to fire withdraws the others (ADR-0110); and a rule that a create
nobody triggered is refused when a process has several typed start events and no none
start (ADR-0426).

What atlas does not have: a message delivered at a process start that is routed to an
instance which already exists. A message start always creates.

## Decision drivers

- The diagram and the run say the same thing. A construct atlas cannot run as drawn is
  refused at deploy with the element named, never run as something else.
- The log decides. An instance is rebuilt from the events it emitted (I4), and
  processing is deterministic (I1).
- No new state for a construct that can be expressed in state atlas already keeps.
- A stored definition reloads as it compiled before (ADR-0177, ADR-0393).

## Considered options

1. Leave it refused; the register row stays unsupported.
2. Compile the catch events behind the gateway as the start events of their kind. The
   gateway is the head of that set and no token enters it.
3. Seed the instance at the gateway: the triggering event creates the instance with a
   token on the gateway, the gateway arms every catch event behind it as it does inside
   an instance, and the triggering event is then delivered to its catch, which
   withdraws the others.

## Decision outcome

Chosen option: **2**.

### The reading

Before an instance exists there is nothing in which a token could wait. What waits is
the deployed definition: for a message name, a signal name, a due time. When one of
them occurs, the text creates an instance and stops "waiting for the other Events
originating from the same decision". The decision is the one that produced this
instance. The definition goes on waiting for the next occurrence, as it does behind a
start event: clause 10.5.6 says each occurrence creates a new instance, the gateway's
marker is that of a Multiple Start Event, and the same clause says a Multiple Start
Event behaves like several alternative start events.

So an instantiating event-based gateway that leads to events E1 … En is, in what an
engine does, n alternative start events of the kinds of E1 … En. The gateway adds
notation: it says the events are alternatives of one decision, and it is the form the
Parallel variant builds on.

The opposite reading deserves its strongest form. "The first Event … is triggered" and
"waiting for the other Events … stops" could mean a choice made once for the deployed
process: after the first event, the others never start it again. That makes a process
that can run once per deployment, contradicts "each occurrence of one of these Events
will lead to the creation of a new Process instance", and gives the Multiple Start
marker a meaning a Multiple Start Event does not have. This record does not take it.

### What runs

A gateway starts the process when all of these hold:

- it is marked `instantiate="true"` (case is not significant, as before) and its
  `eventGatewayType` is absent or `Exclusive`;
- no sequence flow leads to it;
- it stands at the process level, not inside a sub-process;
- it is the only such gateway of the process.

Each message, timer or signal intermediate catch event it leads to is then compiled as
the message, timer or signal start event it stands for (`compiler/scope_compile.go`,
`startGatewayTargets`, `registerStartGatewayTarget`). Everything a start event of that
kind gets, the event gets: the deploy-time message and signal start indexes, the armed
start timer, supersession by a newer version, deactivation, the published interface,
the trigger route with its receipts. The engine is not changed.

At run time:

- the event that occurs creates an instance; the instance's first step is that event,
  and its token goes down the event's outgoing flows;
- nothing in the instance waits for the gateway's other events: there is no
  subscription, timer or element instance for them;
- a later occurrence of any of the events creates a further instance;
- no token enters the gateway. It has no visit, no step and no element instance. In an
  instance's history the path begins at the event.

A none start event beside the gateway is another entry point, as the text allows; it is
where a create by hand begins. Without one, a create nobody triggered is refused when
the gateway leads to more than one event and seeds the one event when it leads to one,
which is what ADR-0426 and ADR-0035 say for typed start events.

### Rules for the events behind the gateway

- **Message:** matched by name, as at a message start event. A correlation key the
  message declares is evaluated over the payload and recorded on the instance; it does
  not decide whether the message matches.
- **Signal:** every broadcast of the name creates an instance.
- **Timer:** the rules of a timer start event, not those of a catch. A FEEL schedule
  must be constant, because there is no instance to read variables from; a duration and
  a date fire once per deployment; a cycle is accepted and recurs. A catch inside an
  instance still refuses a cycle. This is the one place where the same XML element is
  held to a different rule depending on where it stands, and it follows from what the
  element is there: a start.

### What is refused at deploy

| Model | Rule | Why |
|---|---|---|
| `eventGatewayType="Parallel"`, with or without `instantiate` | `event-gateway.kind` | FLOW-08; needs a message at a process start to find an existing instance |
| marked gateway with an incoming flow | `event-gateway.kind` | the text gives an instantiating gateway none; inside the flow it starts nothing |
| marked gateway inside a sub-process | `event-gateway.kind` | only a process is instantiated |
| more than one marked gateway without an incoming flow | `event-gateway.kind`, on each | clause 10.5.6: one event of each group, found by correlation; running them as independent entries would be another process |
| the gateway leads to something other than a message, timer or signal catch event | `event-gateway.invalid-target` | atlas starts a process on those three; a receive task and a conditional event are not among them |
| an event behind the gateway has a second incoming flow | `start.incoming-flow` | the event creates the instance and cannot be waited at again; the text forbids the additional flow |
| timer behind the gateway with a FEEL schedule that reads a variable | compile error | no instance to read from |

A gateway without an incoming flow that is not marked keeps `gateway.no-incoming`.

A definition stored with a marked gateway that is not of the starting form reloads as
the in-instance choice it compiled to, with the finding beside it. One of the starting
form could not have been deployed before (`gateway.no-incoming` and
`event-gateway.kind` both refused it), and its gateway could not be reached, so
compiling it as a start changes nothing that ever ran.

### The modeler

The event-based gateway's panel has one setting, **Starts the process**, on offer for a
gateway without an incoming flow at the process level and shown wherever the model
already carries the mark, so it can be taken off. The canvas draws the marker natively.
The panel of an event behind a starting gateway says it starts the process; its timer
offers the cycle. The "atlas does not run this" badge stays on the refused forms and is
gone from the accepted one.

The Design view's token simulation is not changed. Read from its code, not tried: it
begins where the author clicks a start event, so a process whose only entry is such a
gateway offers it nothing to begin at, and the events behind the gateway are treated as
catches.

### What is not changed

- The gateway inside an instance (ADR-0110).
- Start events, their indexes and the trigger route.
- The Parallel form, a process-level conditional start, the sequential ad-hoc
  sub-process: still refused.
- A receive task with `instantiate="true"` (register row ACT-22): not looked at.

### Consequences

- Good: FLOW-09 moves from unsupported to partial with a conformance scenario; a model
  drawn as in Figure 10.98 deploys and runs.
- Good: no engine change, no new state, no new recovery path. Recovery of such an
  instance is recovery of an instance born at a start event.
- Neutral: the gateway does not appear in an instance's path. An operator reading the
  diagram sees a gateway no instance passed. That is what happened: no instance existed
  while the choice was open.
- Neutral: findings and the element type shown for an event behind the gateway call it
  a start event ("MessageStartEvent"), while the diagram draws an intermediate event.
- Bad: the same catch-event XML compiles to two node types depending on a gateway's
  attribute and on the absence of an incoming flow. Drawing a flow into the gateway
  turns start events back into catches, and a cycle timer behind it then stops the
  compile with the catch's message rather than with a word about the gateway.
- Bad: with several marked gateways none is taken as a start, so the model's other
  findings are those of unreachable catch events until the author removes one mark.

### What was not measured

- No other engine was run on this construct. The engine survey has no case for FLOW-09;
  its reach for the row is `event-gateway` plus `message-events`, which the shared
  harness does not drive at a process start. What Camunda 7, Zeebe, Flowable or
  bpmn-engine do with `instantiate="true"` is not known here.
- The reading in "The reading" is this record's. No interpretation by the OMG or by a
  test suite was found for it.

## Pros and cons of the options

### 1. Leave it refused

- Good: nothing to get wrong.
- Bad: a construct the text defines, with a figure, stays unsupported although atlas
  has every part it needs.

### 2. The events are start events (chosen)

- Good: one mechanism for one meaning; every property of a typed start event holds
  without being rebuilt.
- Good: deterministic and recoverable by construction, since no code runs that did not
  run before.
- Bad: the gateway is not in the instance's path; the node type depends on context.

### 3. Seed at the gateway and race inside the instance

- Good: the path shows the gateway and the flow taken.
- Bad: every start writes arm and withdraw records for events that were never waited
  for in that instance, and a timer behind the gateway would be armed twice, once for
  the definition and once per instance.
- Bad: the engine needs a way to deliver the triggering event to a catch that is armed
  in the same batch; a second path for something start events already do.
- Bad: it shows a wait inside the instance that did not happen there.

## Links

- OMG BPMN 2.0.2, clauses 10.5.6 (Handling Start Events, Figures 10.97–10.99), 10.6.6
  (Figures 10.118, 10.119), 13.4.4.
- ADR-0035 (message start), ADR-0051 (timer start), ADR-0088 (signal start), ADR-0110
  (event-based gateway), ADR-0177 and ADR-0393 (a stored definition reloads), ADR-0426
  (a create nobody triggered), ADR-0575 (a process without a start event).
- Register: `conformance/registry/registry.json`, row FLOW-09; scenarios
  `event-gateway-start-message`, `event-gateway-start-timer`.
- Tests: `compiler/eventgateway_start_test.go`, `engine/start_gateway_test.go`,
  `api/startgateway_http_test.go`, `e2e/start-gateway-modeler.spec.mjs`.
