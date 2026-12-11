# Atlas Graph Query — asking the knowledge graph in a Cypher-like language

> Atlas Graph Query is offered on a server that runs the knowledge engine (on by default, off with `--knowledge=false`), over `POST /api/v1/knowledge/cypher` and the MCP tool `atlas_knowledge_cypher`. The decisions behind it are in [ADR-0592](adr/0592-knowledge-query-language.md).

Atlas Graph Query asks the [knowledge engine](knowledge-engine.md) questions about its graph. That graph holds applications, processes and their activities, workers, decisions, capabilities, value streams, policies and the statements between them.

It uses the syntax of openCypher, the language of Neo4j, for a read-only subset. It does not claim to conform to openCypher or ISO GQL. Anything outside the subset is refused with a message that names the missing feature and says where in the text it is.

## Examples

Workers that more than three applications use:

```cypher
MATCH (a:application)-[:contains]->(:process)-[:uses]->(w:worker)
WITH w, count(DISTINCT a) AS apps WHERE apps > 3
RETURN w, apps ORDER BY apps DESC
```

Capabilities that nothing realizes:

```cypher
MATCH (c:capability)
WHERE NOT EXISTS { MATCH ()-[:realizes]->(c) }
RETURN c
```

Processes governed by a verified policy that use a worker in trouble (with `"observed": true`):

```cypher
MATCH (pol:policy)-[g:governs]->(p:process)-[:uses]->(w:worker)
WHERE g.verification = 'verified' AND w.severity = 'critical'
RETURN pol, p, w
```

Call chains longer than five:

```cypher
MATCH path = (a:process)-[:calls*1..16]->(b:process)
WHERE length(path) > 5
RETURN path LIMIT 20
```

Which business rule task of which process evaluates a decision:

```cypher
MATCH (p:process)-[u:uses]->(d:decision)
WHERE u.elementType = 'businessRuleTask'
RETURN p, u.element AS task, d ORDER BY task
```

The user tasks of a process:

```cypher
MATCH (p:process {name: 'Approve order'})-[:contains]->(a:activity)
WHERE a.elementType = 'userTask'
RETURN a.name AS task ORDER BY task
```

## One relationship per element

A `calls` or `uses` relationship comes from one BPMN element of the process: a call activity, or a task that runs a worker or evaluates a decision. Each element is its own relationship, with two properties:
- **`element`**: the element's BPMN id, such as `Call_Invoice`.
- **`elementType`**: its type as BPMN spells it: `callActivity`, `serviceTask`, `businessRuleTask`, or `adHocSubProcess` for an agent's ad-hoc subprocess.

Every other relationship reads `null` for both.

So a process that calls another from two call activities has two `calls` relationships to it. `count(c)` counts elements. To count the processes it reaches, write `count(DISTINCT q)`. With Observed on, `taken` counts that one element.

The estate view still draws one line per process and target.

## Activities

Every task, subprocess and call activity of a process's current version is a node of kind `activity`, with the id `activity:<application>/<process>/<element>`. Its process `contains` it, also an activity nested in a subprocess. Events and gateways are not nodes.

- **`name`** is the element's name in the model, or its id where it has none.
- **`elementType`** is its type as BPMN spells it: `userTask`, `serviceTask`, `scriptTask`, `businessRuleTask`, `sendTask`, `receiveTask`, `task`, `subProcess`, `adHocSubProcess`, `transaction` or `callActivity`. A manual task reads `task`. Every other node reads `null`.

An activity that calls or uses something has the same `calls` or `uses` relationship its process has, with the same `element` and `elementType`. So `(p:process)-[:uses]->(w)` and `(p:process)-[:contains]->(:activity)-[:uses]->(w)` find the same workers.

An activity is visible to whoever may see its application. The estate view leaves activities out, as there are several for each process. Its route, `POST /api/v1/knowledge/projection`, draws them when `kinds` names `activity`.

## Asking in the Console

In Panorama, open **Atlas Graph** and switch from **Estate** to **Query**.

- **Write** the query in the editor and press **Run** or Ctrl+Enter. **Examples** has questions that read any estate, **History** the queries you ran in this browser, and **Schema** the kinds and properties; a click on one puts it into the query. **Observed** allows the observed properties, and **Parameters** takes their values as JSON.
- **Proposals while you type.** After a colon in a node, the editor lists the node kinds; in a relationship, the relationship kinds, with those that may leave or enter the node beside it first and the others greyed. After a variable and a dot, it lists the properties of what the variable stands for; the observed ones are greyed until **Observed** is on. After `$` come your parameters, and in an expression keywords, functions and variables. Ctrl+Space opens the list anywhere, ↑ and ↓ choose, Tab or Enter inserts, Escape closes. The proposals come from the schema, never from the graph's contents.
- **Saved queries.** **Save…** beside **Run** keeps the query under a name, with Observed and its parameters. **Saved** lists them: pick one to run it, rename or delete it. While a saved query is in the editor, its name stands above it, and a change is marked with **Save** and **Save as new…**. Saved queries are kept in this browser, as the starmap's saved views are; share one by its link.
- **The answer** comes as a **Graph**, a **Table** or **JSON**. An answer of values only, such as counts, has no graph and opens as the table. A refused query underlines its place in the editor and says why above the answer.
- **Explore from the graph.** Click a node to list its relationships beside it, grouped by kind and direction, and show a group or all of them. Double-click a node to show all its relationships at once. Right-click for more: show only one kind, hide its relationships, hide the node, pin it in place, or start a query from it. A small **+n** on a node says how many relationships it has that the graph does not show yet. Each step is kept in the trail above the graph: step back one at a time, to any earlier step, or reset to the answer.
- **From the estate.** Click a node there and choose **Explore from here** to open the console on that node alone.
- **To the starmap.** **Open in Starmap**, in a node's panel and its right-click menu, opens the starmap on that node, gone into as its own arrow would, with a way back to the query. It is offered on applications, processes, definitions, workers and decisions, which the starmap draws; capabilities, value streams, classes and the asserted layer are not on it. The starmap's address `#/panorama/starmap?node=<id>` takes any knowledge graph id; a node it does not draw, or one you may not see, is said so.
- **Share** a query by its address: the text, Observed and the parameters are kept in it.

Exploring is a query like any other: it lists only what you may see, a relationship to something hidden is not counted in **+n**, and each step writes its audit line. A node lists at most its first 200 relationships; query from it to see them all.

## Sending a query

`POST /api/v1/knowledge/cypher` takes the text and, beside it, the values of its parameters:

```json
{
  "query": "MATCH (a:application {id: $app})-[:contains]->(p:process) RETURN p.name ORDER BY p.name",
  "parameters": {"app": "application:orders"},
  "validAt": "2026-06-30T00:00:00Z",
  "verification": "verifiedOnly",
  "observed": false
}
```

Only `query` is required:
- **`parameters`** are never spliced into the text, so a value cannot change the query.
- **`validAt`** asks about the statements that held at that time.
- **`verification`** is `verifiedOnly` or `includeRetired`. By default, unverified statements count too.

**The answer:**
- **`columns`, and `rows`** with one value per column. A node comes as the projection draws it, with its id, kind, label and layer. A relationship comes with its kind, its ends and, for a statement, its id and verification. A path comes with its nodes and relationships.
- **`graph`**: the distinct nodes and relationships the rows hold, so they can be drawn.
- **`partial`**: the limit that ended a plain match early, if one did.
- **`visits`, `scanned` and `indexBuiltAt`**.

**Errors:**
- **422 `invalid_query`** for a query outside the language, or one that names an undeclared kind, an unbound variable or a missing parameter. The body has the `line`, the `column` and, for a missing feature, its name in `feature`.
- **422 `query_too_large`** for a text beyond its limits, or a query refused at a limit (see below).
- **503 with no body** when deciding what you may see fails.

**Observed properties.** With `"observed": true`, a query can read the starmap's numbers, and the answer adds them for the nodes and edges of its graph:
- `live`, `completed` and `severity` on processes, workers and decisions
- `taken` on `calls` and `uses` relationships: how often its element ran

They are read only for what the query has already matched, so only for what you may see. Without `observed`, using them is an error that says so.

**The vocabulary.** `GET /api/v1/knowledge/schema` lists the node and relationship kinds, the kinds each relationship joins, the properties, the observed properties and the functions.

**Agents** use the MCP tools `atlas_knowledge_cypher` and `atlas_knowledge_schema`. They read as their person.

**Audit.** Each query writes one `knowledge.cypher` line to the audit log: who asked, the SHA-256 of the text and parameters, the clauses it used, the counts and the status. Never the text.

## You query the graph as you may see it

A query runs over the part of the graph you may see. That means the nodes you may see, and the statements whose ends you may see and that pass the verification mode and the time you ask about. Nothing else exists for the query.

A pattern that would pass through a node hidden from you does not match. Counts, `NOT EXISTS` and `OPTIONAL MATCH` answer for your view, so they tell you nothing about what is hidden.

For example, a capability realized only by a process you may not see shows up as unrealized. That is true of your view, and it reveals nothing about the hidden process.

## What the language has

| | |
| --- | --- |
| Clauses | `MATCH`, `OPTIONAL MATCH`, `WHERE`, `WITH`, `RETURN`; a query ends with `RETURN` |
| Nodes | `(v)`, `(v:kind)`, `(v:kind\|kind)` for one of several kinds, `(v {name: 'x'})` |
| Relationships | `-[r:kind]->`, `<-[r]-`, `-[r]-`, `-->`, `<--`, `--`, alternatives `:calls\|uses` |
| Paths | `*n` for exactly n hops, `*m..n` and `*..n`, at most 16 hops; a path variable `p = (…)-[…]->(…)` |
| Conditions | `=`, `<>`, `<`, `<=`, `>`, `>=`, `IN [ … ]`, `STARTS WITH`, `ENDS WITH`, `CONTAINS`, `IS NULL`, `IS NOT NULL`, `AND`, `OR`, `NOT`, `EXISTS { MATCH … WHERE … }` |
| Results | `DISTINCT`, `AS`, `ORDER BY … ASC/DESC`, `SKIP`, `LIMIT`, `RETURN *` |
| Functions | `count` (also `count(*)` and `count(DISTINCT …)`), `collect`, `min`, `max`, `sum`, `avg`, `length`, `nodes`, `relationships` |
| Values | strings in `'…'` or `"…"`, numbers, `true`, `false`, `null`, lists `[ … ]`, parameters `$name` |

Keywords are case-insensitive. A name with spaces or other characters goes in backticks, for example `` `order lines` ``. Comments are `// …` and `/* … */`.

## How results are shaped

- **Aggregates group.** In `WITH` or `RETURN`, the columns that are not aggregates are the grouping keys. Without them, the whole result is one group, and `count(*)` of nothing is `0`.
- **An aggregate is a whole column**, as in `count(DISTINCT a) AS apps`. To filter or sort on it, name it and use the name: `WITH w, count(*) AS n WHERE n > 3`.
- **Aggregates skip null.** `count(*)` counts rows, and the others skip null values:
  - `sum` and `avg` are null when they meet something that is not a number
  - `avg` of nothing is null
  - `collect` of nothing is `[]`
- **`WITH` starts a new scope.** Only its columns are in scope after it, and a column that is not a variable needs a name: `WITH n.name AS name`. Its `WHERE` filters after its `ORDER BY`, `SKIP` and `LIMIT`.
- **`ORDER BY`** reads the columns by name or by the same text, as in `RETURN n.name ORDER BY n.name`. Unless the projection aggregates or is `DISTINCT`, it also reads the variables before it.
- **The sort order.** Values sort in this order:
  1. nodes, by id
  2. relationships
  3. lists
  4. paths
  5. strings
  6. booleans
  7. numbers
  8. null

  `DESC` reverses it, so null comes first.
- **`DISTINCT` and grouping.** Numbers that are equal are the same value, as `1` and `1.0` are.
- **`OPTIONAL MATCH`.** A row its pattern does not extend is kept once, with its new variables null. A later `MATCH` from a null variable matches nothing.

## What it does not have

The message for each of these names the feature:

- **Writing:** `CREATE`, `MERGE`, `SET`, `DELETE`, `REMOVE`, `FOREACH`. Statements are written with assert and propose, which record who stated them and let them be verified.
- **Procedures and other clauses:** `CALL`, `LOAD CSV`, `UNWIND`, `UNION`, `USE`.
- **Paths:** `shortestPath` and `allShortestPaths` (perhaps later), and a path without an upper bound (`*`, `*2..`).
- **Expressions:**
  - `CASE`, `XOR`, arithmetic, list indexing, list comprehensions, map literals
  - a pattern used as a condition: write `EXISTS { MATCH … }`
  - an aggregate inside an expression, such as `[count(*)]`: name it in `WITH` and use the name
  - `exists(…)`
  - functions other than those above
- **Several labels on one node:** `(n:a:b)`, because a node has one kind. Write alternatives as `:a|b`.

## Limits

These bounds on the text keep every query cheap to read:
- 16 KiB of text
- 4,096 tokens
- nesting 64 deep

Limits on the work a query may do:
- 10,000 visits
- 100,000 nodes in a scan without a start
- 100,000 intermediate rows
- 1,000 returned rows
- 1 second

Each of these is an installation setting, and a request can only lower it.

When a plain match reaches a limit, it answers what it found and says which limit it reached. A query that aggregates, sorts, uses `DISTINCT`, `EXISTS` or `OPTIONAL MATCH` is refused at a limit instead, because a part of the graph left out would make its answer wrong, not just short. The one exception is the limit on returned rows, which only shortens such an answer.

The grammar in full is in the package documentation of `api/knowledge/cypher`.
