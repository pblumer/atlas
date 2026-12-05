# ADR-DRAFT: A Parallel event-based gateway starts the process and waits for every message

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-05
- **Deciders:** Patrick Blumer (programme owner, BPMN conformance)
- **Open question:** whether a message that reads no key from its payload should open a conversation of its own instead of starting nothing; whether a message that arrives again while its conversation is live, and its event has already occurred, should be kept for the next conversation of that key (today it is dropped, or buffered when it was published with a time to live, like any message nobody waits for); whether several starting gateways in one process should run, now that a message at a process start can find an instance (clause 10.5.6 reads several exclusive ones as groups of one conversation, clause 13.2 several Parallel ones as alternatives); and whether a receive task behind the gateway should count as a "message-based trigger".
- **Question checked:** 2026-12

## Context and problem statement

Register row FLOW-08 of the BPMN conformance programme is "Parallel event-based
gateway". atlas refused it at deploy with the finding `event-gateway.kind` (#804,
ADR-0576).

OMG BPMN 2.0.2 (formal/2013-12-09) gives the construct in three places.

Clause 13.2 (pp. 425–426):

- "Each occurrence of a Start Event creates a new Process Instance unless the Start
  Event participates in a Conversation that includes other Start Events. In that case,
  a new Process instance is only created if none already exists for the specific
  Conversation (identified through its associated correlation information) of the Event
  occurrence. Subsequent Start Events that share the same correlation information as a
  Start Event that created a Process instance are routed to that Process instance."
- "If the Event-Based Gateway is parallel, also the first matching Event creates a new
  Process instance. However, the Process then waits for the other Events to arrive. As
  stated above, those Events MUST have the same correlation information as the Event
  that arrived first. A Process instance completes only if all Events that succeed a
  Parallel Event-Based Gateway have occurred."
- "Note that there MAY be multiple instantiating Parallel Event-Based Gateways. This
  allows the modeler to express that either all the Events after the first Gateway occur
  or all the Events after the second Gateway and so forth."

Clause 10.6.6 (p. 298):

- "In some situations a modeler might want the Process to be instantiated by one of a
  set of Messages while still requiring all of the Messages for the working of the same
  Process instance. To handle this, there is another variation of the Event Gateway."
- "The Event Gateway's instantiate attribute MUST be set to true in order for the
  eventGatewayType attribute to be set to Parallel (i.e., for Event Gateway's that do
  not instantiate the Process MUST be Exclusive—a standard Parallel Gateway can be used
  to include parallel Events in the middle of a Process)."
- "The Parallel Event Gateway is also a type of race condition. In this case, however,
  when the first Event is triggered and the Process is instantiated, the other Events of
  the Gateway configuration are not disabled. The other Events are still waiting and are
  expected to be triggered before the Process can (normally) complete. In this case, the
  Messages that trigger the Events of the Gateway configuration MUST share the same
  correlation information."

Clause 13.4.4 (p. 437):

- "When used at the Process start as a Parallel Event Gateway, only message-based
  triggers are allowed. The Message triggers that are part of the Gateway configuration
  MUST be part of a Conversation with the same correlation information. After the first
  trigger instantiates the Process, the remaining Message triggers will be a part of the
  Process instance that is already active (rather than creating new Process instances)."

What atlas has since ADR-0576: an event-based gateway marked `instantiate="true"`,
without an incoming flow, at the process level, starts the process; the catch events
behind it are compiled as the start events of their kind. It also has the singleton
message start (ADR-0094): a message start that creates an instance only when no live
instance of the definition began with the same correlation key, kept by a durable
counter per definition and key.

What atlas did not have: a message arriving at a process start that is delivered to an
instance which already exists.

## Decision drivers

- The text is short and leaves little room: first message creates, the others are
  waited for in that instance, the instance is found by correlation.
- A message must not be lost because it came quickly after the first one. Two systems
  that each send their message of one conversation do not wait for each other.
- Invariants: one writer and no I/O while a command is processed (I1, I3); state is a
  fold of the log (I4); what replay applies is what the live run decided (I6).
- No second mechanism where an existing one does the work: the start indexes, the
  singleton counter and the message subscription exist.

## Considered options

1. Leave it refused.
2. The events are message start events of one conversation; the instance is created in
   the batch of the first message and opens a wait for each of the others in that same
   batch (chosen).
3. As 2, but with the instance and its waits created by follow-up commands, as every
   other message start creates its instance.
4. Seed the instance at the gateway and let the gateway arm its events, as it does
   inside an instance.

## Decision outcome

Option 2.

### The reading

Before an instance exists, the deployed definition is what waits (ADR-0576). The
Parallel kind differs in one point: the events are not alternatives. Each has to occur
once per conversation, and a conversation is told from another by its correlation
information. So the first message of a conversation creates the instance, and from then
on the conversation waits inside that instance, at the events that have not occurred.
A message of a conversation that has no instance yet is the first one, whichever of the
events it belongs to.

This is not the Parallel Multiple Start Event of clause 10.5.6 (Figure 10.99). That one
creates the instance once all its events have occurred. The gateway creates it at the
first, and what follows the first event runs while the others are still waited for.

"A Process instance completes only if all Events that succeed a Parallel Event-Based
Gateway have occurred" (clause 13.2) is taken as what follows from tokens: each event that has not occurred holds a token, and an instance
with a token is not complete. Nothing more is enforced. A terminate end event, or a
cancellation, ends the instance with events outstanding; clause 10.6.6 says the events
are expected "before the Process can (normally) complete", which leaves room for that.

### What runs

**Compile.** A gateway is the Parallel starting gateway when it is marked
`instantiate="true"` and `eventGatewayType="Parallel"`, sits at the process level, has
no incoming flow and is the only starting gateway of the process. Each message catch
event it leads to is compiled as a message start event that is a singleton for its
correlation key, and the events are recorded as one group
(`CompiledProcess.ParallelStartEvents`). The gateway itself is never entered by a
token, as in the exclusive form.

**The conversation's key** is what the event's correlation-key expression reads from
the message's payload, as for every message start (ADR-0020). A payload from which the
expression reads nothing, or null, names no conversation, and the message starts
nothing.

**The first message.** When a message arrives for an event of the group and no live
instance of the definition has its key, an instance is created with that key. It is
created in the batch that processes the message, not by a follow-up command. In the
same batch the event that fired is activated as the start event it is compiled as and
flows on, and every other event of the group is activated as a waiting message catch
event with a subscription under the conversation's key.

**The other messages.** A message for an event of the group whose key has a live
instance creates nothing. It is delivered to that instance's wait at its event, and
the token there moves on with the payload written to the instance, as for any message
catch event. The wait is found by the key the publisher named, as every subscription
is, and also by the key the event reads from the payload when the two differ. A
publish to a message start names no key by habit, because the start reads it from the
payload; the second way keeps such a publisher working for the second message.

**The element instance's type.** An event of the group is one compiled node, a message
start event, and has two roles at run time. The element instance carries the type the
engine dispatches on: the start event's for the event that created the instance, a
message catch event's for one that waits. An armed event-subprocess trigger and a
boundary event are dispatched the same way, by the instance's type and not the node's.
`CompiledProcess.MessageWait` answers "which message does this element wait for" for
both an intermediate catch event and a waiting event of the group.

**The wait's key is the instance's.** A waiting event subscribes under the correlation
key its instance recorded, not under its expression evaluated over the instance's
variables. The expression is written for the payload of that event's message, which
has not arrived. Two messages of one conversation may carry the key under different
names; evaluated over the variables the first message left, the second event's
expression could read nothing.

### Why the same batch

Every other message start creates its instance by a follow-up command, and an element
is activated by one more. With that, the wait of the second event would exist two
batches after the first message was processed. A second message processed in between,
which includes one that is the very next command, would find its conversation taken
and no subscription: it would create nothing and reach nobody. Without a time to live
it would be dropped.

So the instance and the group's element instances are written in the batch of the
first message: the instance through the same function every creation uses
(`activateInstance`), as the directed trigger already does (ADR-0425); the element
instances by an `Activated` event followed by the element's behaviour, as a re-armed
event-subprocess trigger is (`rearmFiredTrigger`). The second message then finds the
subscription whether it is the next command or the next day's.

### Rules

- Only message catch events behind the gateway (clause 13.4.4). A timer, a signal, a
  conditional event, a receive task or anything else is refused.
- Every message needs a correlation key. Without one the conversation cannot be told
  from another and the later messages could not find the instance.
- At least two events. With one there is nothing to wait for.
- `eventGatewayType="Parallel"` without `instantiate="true"` is refused, as the text
  requires; the finding names the parallel gateway with a catch event on each branch
  as the form for the middle of a process.
- A create by hand, or a call activity, is refused for a process whose only entries
  are the events of such a gateway, by the rule for several typed start events
  (ADR-0426): a create nobody triggered names no conversation. With a none start event
  beside the gateway, a create by hand begins there and the gateway's events are not
  part of that instance.
- A directed trigger (ADR-0425) at one of the events opens the conversation like a
  publish. Without a key it answers `TriggerNoCorrelationKey`.

### What is refused at deploy

| Model | Rule |
|---|---|
| `eventGatewayType="Parallel"` without `instantiate="true"` | `event-gateway.kind` |
| Parallel starting gateway that leads to fewer than two events | `event-gateway.kind` |
| marked gateway with an incoming flow, inside a sub-process, or one of several | `event-gateway.kind` |
| Parallel starting gateway that leads to something other than a message catch event | `event-gateway.invalid-target` |
| a message behind it without a correlation key | `event-gateway.invalid-target` |
| an event behind it with a second incoming flow | `start.incoming-flow` |

A definition with such a gateway could not be deployed before (#804), and before that
rule a gateway without an incoming flow could not be reached by a token. So no stored
definition changes what it does.

### Other paths that seed an instance

- **Fork** (ADR-0389). A fork names the elements the successor resumes at. An event of
  the group among them is one the predecessor was waiting at, so it is seeded as a
  wait, under the key the fork carries over. No event is treated as the one that
  fired.
- **Migration** (ADR-0162). The waiting element instance is rebound like any other. A
  mapping that would move a wait onto an event that waits for another message is
  refused, as for catch events. The conversation's wait is identified by its element
  instance, which a migration rebinds, and not by the label the subscription was
  written with.
- **Recovery.** The instance, its element instances and its subscriptions are events in
  the log and are folded back like any others. Nothing new is kept outside the log.

### Versions of the process, and deactivation

A redeployment makes the new version the one that starts (the rule for every start
event). A conversation that began before it goes on in the version it began in:

- A message it waits for is delivered into it, by the key in the payload as by the key
  the publisher names, and opens no conversation in the new version.
- While it lives, no conversation with its key begins in another version of the
  process. The singleton rule of ADR-0094 counts per definition; for an event behind a
  Parallel starting gateway the count is read for every version of the process. Read
  per definition, the second message of a conversation that began before a redeployment
  would open a second instance in the new version, and both would wait for a message
  that never comes.
- Delivering into a live conversation is not a start, so a deactivated definition
  (ADR-0119) still receives the messages its instances wait for. It opens no new
  conversation.

The lookup by the payload's key goes through the start events deployed for the message
name. If the newest version of the process no longer has an event for that message
behind a Parallel starting gateway, an instance of an earlier version that waits for it
is reached only by a publish that names the key, like any message catch event.

Reading the count for every version walks the deployed definitions once for each
message that would open a conversation. It is not indexed by process.

### More than one partition

Today one partition holds everything, and nothing here adds a record type, an index or
a lock. What the rules assume, and a partitioned design has to keep: the messages of a
conversation arrive where its instance lives. The instance is created, and the count
of live conversations is read, in the batch and on the partition of the message.
ADR-0006 leaves the rules for partitioning by correlation key to a follow-up and names
routing a message by its key as the likely one. The conversation's key is the natural
routing key here. A publish that names no key is found by the key in its payload, so it
would have to be routed by that key, which only the start event's expression gives; a
router that sees the published key alone would send it elsewhere. That is not solved
here.

### The modeler

The gateway panel has, below "Starts the process", the setting "Wait for every
message" on a gateway that starts the process. It writes `eventGatewayType="Parallel"`.
The panel of an event behind such a gateway says that the first message creates the
instance and the others are waited for in it, and that the message needs a correlation
key. The badge "atlas does not run this" is gone from the accepted form.

### What is not changed

- The exclusive starting gateway (ADR-0576), the event-based gateway inside an instance
  (ADR-0110), and message start events outside such a group, including the singleton
  start (ADR-0094) and what it records for a null key.
- How messages are buffered (ADR-0370). A message of a live conversation whose event
  has already occurred reaches nobody. Published with a time to live it is buffered,
  and a wait for that message and key that opens later takes it; that can be the next
  conversation of the same key.
- One message is delivered to every subscription that matches it, as before. Two
  events of one gateway that wait for the same message name are both satisfied by one
  message when both are waiting; when that message is the one that creates the
  instance, it is one event and the other waits for a second message.

### Consequences

- A conversation is one live instance per process and key, across the versions of the
  process. A second "first" message for a key while its instance lives is not a second
  conversation.
- The instance's history shows the event that created it first and then the events it
  waits for, in the batch it was created in. The gateway does not appear.
- Findings and type names call an event behind the gateway a start event, while the
  diagram draws an intermediate event (as in ADR-0576).
- A message without the key in its payload starts nothing and says so nowhere but in
  the dispatch record (reached 0, started 0). The directed trigger says why.
- The instance of a parallel start is created by a second code path beside the
  follow-up create. Both go through `activateInstance`; what differs is the batch.

### What was not measured

No other engine was run on this construct, and the engine survey has no case for the
row. Nothing here says what Camunda 7, Zeebe, Flowable or another engine does with a
Parallel event-based gateway.

## Pros and cons of the options

### 1. Leave it refused

- Good: nothing to get wrong.
- Bad: the row stays unsupported although the pieces exist.

### 2. Start events of one conversation, created in the batch of the first message (chosen)

- Good: uses the start indexes, the singleton counter and the message subscription as
  they are; no new record type, no new index, no state outside the log.
- Good: no message is lost for arriving right after the first.
- Bad: a second place that creates an instance in the batch of its trigger, and an
  element instance whose type differs from its node's.

### 3. The same with follow-up commands

- Good: one creation path for every message start.
- Bad: a message that follows the first within two batches finds no subscription and
  is lost unless it was published with a time to live. The construct exists for
  messages that come independently of each other, so this is its ordinary case.
  A publisher could be told to always set a time to live. That makes a correct
  model depend on something outside the model.

### 4. Seed at the gateway

- Good: the gateway appears in the history.
- Bad: the gateway inside an instance withdraws the other events when the first fires
  (ADR-0110); the Parallel kind must not. It would need a second gateway behaviour
  and still the creation in the batch of the message, and the event that fired would
  have to be told apart from the ones that wait in any case.

## Links

- OMG BPMN 2.0.2, clauses 13.2 (pp. 425–426), 10.6.6 (pp. 297–299, Figure 10.119,
  Table 10.127), 13.4.4 (pp. 436–437) and 10.5.6 (pp. 274–275)
- ADR-0576 (the exclusive starting gateway), ADR-0094 (singleton message start),
  ADR-0020 and ADR-0035 (messages and message start), ADR-0425 (directed trigger),
  ADR-0426 (create by hand with several typed starts), ADR-0370 (message buffer),
  ADR-0389 (fork), ADR-0162 (migration), ADR-0177 (stage-5 rules and reload)
- Register row FLOW-08; conformance scenarios
  `event-gateway-parallel-start-order-first` and
  `event-gateway-parallel-start-payment-first`
