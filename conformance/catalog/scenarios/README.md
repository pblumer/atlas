# Scenario pages

Auto-generated index of the conformance scenarios. Each page carries the model's
description, its diagram, how the instance is driven, and the outcome Atlas must
produce. Regenerate with `go test ./conformance -update`; do not edit by hand.

## Positive scenarios (44)

| Scenario | Features | Patterns |
|---|---|---|
| [sequence](sequence.md) | `start-end-event`, `sequence-flow`, `script-task` | WCP-1 |
| [exclusive-gateway](exclusive-gateway.md) | `exclusive-gateway`, `script-task` | WCP-4, WCP-5 |
| [parallel-independent](parallel-independent.md) | `parallel-gateway`, `script-task` | WCP-2, WCP-3 |
| [linear-independent](linear-independent.md) | `sequence-flow`, `script-task` | WCP-1 |
| [user-task](user-task.md) | `user-task` | — |
| [service-task](service-task.md) | `service-task` | — |
| [message-catch](message-catch.md) | `message-catch` | — |
| [timer-catch](timer-catch.md) | `timer-catch` | — |
| [receive-task](receive-task.md) | `receive-task` | — |
| [boundary-timer-interrupting](boundary-timer-interrupting.md) | `boundary-timer-interrupting` | — |
| [boundary-message-noninterrupting](boundary-message-noninterrupting.md) | `boundary-message-noninterrupting` | — |
| [boundary-conditional-repeating](boundary-conditional-repeating.md) | `boundary-conditional-noninterrupting` | — |
| [event-gateway-message](event-gateway-message.md) | `event-based-gateway` | WCP-16 |
| [event-gateway-timer](event-gateway-timer.md) | `event-based-gateway` | WCP-16 |
| [event-gateway-start-message](event-gateway-start-message.md) | `event-gateway-start` | — |
| [event-gateway-start-timer](event-gateway-start-timer.md) | `event-gateway-start` | — |
| [event-gateway-parallel-start-order-first](event-gateway-parallel-start-order-first.md) | `event-gateway-parallel-start` | — |
| [event-gateway-parallel-start-payment-first](event-gateway-parallel-start-payment-first.md) | `event-gateway-parallel-start` | — |
| [adhoc-sequential-every-entry](adhoc-sequential-every-entry.md) | `adhoc-sequential` | — |
| [adhoc-sequential-condition](adhoc-sequential-condition.md) | `adhoc-sequential` | — |
| [message-start](message-start.md) | `message-start` | — |
| [conditional-start](conditional-start.md) | `conditional-start` | — |
| [conditional-start-latched](conditional-start-latched.md) | `conditional-start` | — |
| [timer-start](timer-start.md) | `timer-start` | — |
| [incident](incident.md) | `incident` | — |
| [boundary-error](boundary-error.md) | `boundary-error` | — |
| [signal-throw-catch](signal-throw-catch.md) | `signal` | — |
| [subprocess](subprocess.md) | `embedded-subprocess` | — |
| [multi-instance](multi-instance.md) | `multi-instance` | — |
| [multi-instance-sequential](multi-instance-sequential.md) | `multi-instance-sequential` | — |
| [standard-loop](standard-loop.md) | `standard-loop` | WCP-21 |
| [call-activity](call-activity.md) | `call-activity` | — |
| [compensation](compensation.md) | `compensation` | — |
| [signal-boundary](signal-boundary.md) | `signal-boundary` | — |
| [inclusive-gateway](inclusive-gateway.md) | `inclusive-gateway` | WCP-6, WCP-7 |
| [signal-start](signal-start.md) | `signal-start` | — |
| [data-object](data-object.md) | `data-object` | — |
| [data-object-fields](data-object-fields.md) | `field-level-data-object` | — |
| [collection-data-object](collection-data-object.md) | `collection-data-object` | — |
| [transaction-cancel](transaction-cancel.md) | `transaction-cancel` | — |
| [event-subprocess-concurrent-runs](event-subprocess-concurrent-runs.md) | `event-subprocess-concurrent-runs` | — |
| [event-subprocess-conditional-repeating](event-subprocess-conditional-repeating.md) | `event-subprocess-conditional-noninterrupting` | — |
| [transaction-cancel-event-subprocess](transaction-cancel-event-subprocess.md) | `transaction-cancel-event-subprocess` | — |
| [compensation-event-subprocess](compensation-event-subprocess.md) | `compensation-event-subprocess` | — |

## Negative models (4)

Models that must be **rejected at compile** — the suite asserts the engine refuses
them rather than executing something ill-defined.

| Model | Why it is rejected |
|---|---|
| [`neg-dangling-flow.bpmn`](../../models/neg-dangling-flow.bpmn) | a sequence flow targets an element that does not exist |
| [`neg-boundary-bad-host.bpmn`](../../models/neg-boundary-bad-host.bpmn) | a boundary event attaches to a host that does not exist |
| [`neg-unknown-message.bpmn`](../../models/neg-unknown-message.bpmn) | a receive task references a message that is not declared |
| [`neg-loop-unbounded.bpmn`](../../models/neg-loop-unbounded.bpmn) | a standard loop has neither a loop condition nor a loop maximum, so it could never end |
