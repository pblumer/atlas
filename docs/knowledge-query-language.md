# Atlas Graph Query — asking the knowledge graph in a Cypher-like language

> **Status: being built.** Atlas parses the language and runs all of it inside the engine (AKE11 PR 1 to PR 3), except the observed properties. You can send it queries once the route `POST /api/v1/knowledge/cypher` and the MCP tool `atlas_knowledge_cypher` arrive (AKE11 PR 4). This page describes the language that PR settles. The decisions behind it are in [ADR-0592](adr/0592-knowledge-query-language.md).

Atlas Graph Query asks the [knowledge engine](knowledge-engine.md) questions about its graph. That graph holds applications, processes, workers, decisions, capabilities, value streams, policies and the statements between them.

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

Processes governed by a verified policy that use a worker in trouble:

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
