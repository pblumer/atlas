# ADR-DRAFT: A calls or uses relationship per BPMN element, with its id and type

- **Status:** Accepted (2026-12-10, by the programme owner's decision: one relationship per element, the smaller of the two options offered)
- **Implementation:** Landed
- **Date:** 2026-12-10
- **Deciders:** programme owner (pblumer)

## Context and problem statement

The knowledge graph (ADR-0420, ADR-0588 to ADR-0592) is drawn at the altitude of processes. A call activity becomes `calls` from its process to the process it reaches, and a task that runs a worker or a decision becomes `uses`. But the relationship does not say which element of the model it came from, and the index dropped a second element with the same target as an exact duplicate (`api/knowledge/index/build.go`, "a call made from two activities").

So a reader of Atlas Graph Query could ask which processes call which, but not which call activity does it, and not whether a worker is reached from a service task, a business rule task or an agent's ad-hoc subprocess. The owner asked for the element and its type to be queryable.

## Decision drivers

- **The question is about an element.** "Which send tasks use the mail worker" names a task, not a process.
- **Natural Cypher.** A relationship's property should be one value, so `WHERE u.elementType = "businessRuleTask"` and `RETURN u.element` read as they do anywhere else.
- **The index stays small and keeps no facts beyond filters** (ADR-0589 §5). An element id identifies; it is not content.
- **No new altitude.** Making every BPMN element a node multiplies the graph several times over and is its own decision.

## Considered options

1. **Activities as nodes:** `activity:<app>/<process>/<element>` with its type, joined to the process and to what it calls or uses.
2. **One relationship per element:** `calls` and `uses` are read once per element, each with the scalar properties `element` and `elementType`.
3. **One relationship per target, with lists:** the relationship stays one per process and target and carries `elements` and `elementTypes` as lists.

## Decision outcome

Chosen option: **"One relationship per element"**. The owner chose it among the two smaller options. It keeps the graph at process altitude, gives the question one natural property per relationship, and lets the observed `taken` count be the count of that element rather than the sum of all of them.

- **The properties.** `element` is the BPMN id of the element (`Task_SendMail`). `elementType` is the BPMN element's name in camel case, as the XML spells it:
  - `callActivity` for `calls`
  - `serviceTask` for a worker's service task
  - `businessRuleTask` for a decision, or for a worker a business rule task runs
  - `adHocSubProcess` for an agent-driven ad-hoc subprocess's worker

  Every other relationship has neither, and reads `null`.
- **Identity.** A relationship is identified by its kind, its ends and its element, so two elements with the same target are two relationships, and a path may use each once.
- **The index** keeps each relationship's element and type in a table of the snapshot, referenced by a small integer, so an owner's edge with no element costs what it did.
- **The estate view** (`/knowledge/projection`) still draws one line per process and target. It is a landscape, and a line per element would only thicken it.

### Consequences

- **Positive:**
  - A query can ask by element and by element type.
  - `taken` is per element.
  - The answer's graph draws parallel relationships, one per element.
- **Negative / trade-offs accepted:**
  - `count(r)` over `calls` and `uses`, and the console's **+n**, count elements rather than targets. A query that wants targets writes `count(DISTINCT m)`.
  - User tasks, script tasks, events and gateways still do not appear, because they call and use nothing. Their types cannot be asked; that would be option 1.
- **Follow-ups / risks to watch:**
  - If tasks themselves become the question, option 1 is the next record.
  - `elementType` names only the types that make these relationships today. A new BPMN element that calls or uses something adds its name here.

## Pros and cons of the options

### Activities as nodes
- Good: every task and its type is in the graph, whatever it touches.
- Bad: the node count grows several times over, and the projection, the clustering budget and every count change with it.

### One relationship per element
- Good: natural Cypher, small, and `taken` per element.
- Bad: counts of relationships change meaning.

### One relationship per target, with lists
- Good: counts stay as they were.
- Bad: asking by type needs list expressions, and which type belongs to which element is known only by position.

## Links

- relates to ADR-0420 (one graph model), ADR-0589 §5 (the index's attributes), ADR-0592 (Atlas Graph Query), ADR-0400 (traversal counts per element)
