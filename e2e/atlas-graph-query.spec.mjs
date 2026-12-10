import { test, expect } from "@playwright/test";

// The query console of Atlas Graph (ADR-0592, AKE11 part B). These tests drive the
// real view against a mocked server: POST /api/v1/knowledge/cypher answers from a
// small fixed graph, so exploring a node, its "+n" and every step can be checked
// against what that graph holds.

test.use({ viewport: { width: 1280, height: 800 } });

const N = {
  orders: { id: "application:orders", kind: "application", layer: "derived", state: "resolved", label: "Orders" },
  approve: { id: "process:orders/Approve", kind: "process", layer: "derived", state: "resolved", label: "Approve" },
  ship: { id: "process:orders/Ship", kind: "process", layer: "derived", state: "resolved", label: "Ship" },
  mail: { id: "worker:mail", kind: "worker", layer: "derived", state: "resolved", label: "mail" },
  gdpr: { id: "policy:gdpr", kind: "policy", layer: "asserted", state: "resolved", label: "GDPR art. 7" },
  cap: { id: "capability:order-capture", kind: "capability", layer: "modeled", state: "resolved", label: "Order capture" },
};
const E = [
  { edge: "contains", from: N.orders.id, to: N.approve.id, layer: "derived" },
  { edge: "contains", from: N.orders.id, to: N.ship.id, layer: "derived" },
  { edge: "uses", from: N.approve.id, to: N.mail.id, layer: "derived" },
  { edge: "uses", from: N.ship.id, to: N.mail.id, layer: "derived" },
  { edge: "governs", from: N.gdpr.id, to: N.approve.id, layer: "asserted", assertion: "01HXSTATEMENT", verification: "unverified" },
  { edge: "realizes", from: N.approve.id, to: N.cap.id, layer: "modeled" },
];
const byId = Object.fromEntries(Object.values(N).map((n) => [n.id, n]));

// The starmap names the same things its own way: the application by its project id
// (keyed "orders"), the process by its deployment, the worker as an unresolved one.
const MESH = {
  nodes: [
    { id: "application:p-77", kind: "application", name: "Orders", key: "orders", provenance: "derived", state: "unbound", severity: "unknown" },
    { id: "process:9", kind: "process", name: "Approve", provenance: "derived", application: "application:p-77", processId: "Approve", version: 2, state: "healthy", severity: "ok" },
    { id: "process:10", kind: "process", name: "Ship", provenance: "derived", application: "application:p-77", processId: "Ship", version: 1, state: "healthy", severity: "ok" },
    { id: "unresolved:worker:mail", kind: "unresolved", name: "mail", provenance: "derived", state: "unbound", severity: "unknown" },
  ],
  edges: [
    { from: "application:p-77", to: "process:9", kind: "contains" },
    { from: "application:p-77", to: "process:10", kind: "contains" },
    { from: "process:9", to: "unresolved:worker:mail", kind: "uses" },
  ],
  restricted: 0, clustered: false,
};

const USES = "MATCH (p:process)-[u:uses]->(w:worker)\nRETURN p, u, w";
const usesAnswer = () => ({
  columns: ["p", "u", "w"],
  rows: [[N.approve, E[2], N.mail], [N.ship, E[3], N.mail]],
  graph: { nodes: [N.approve, N.ship, N.mail], edges: [E[2], E[3]] },
  visits: 2, scanned: 2, indexBuiltAt: "2026-12-10T09:00:00Z",
});

// install mocks the server. answer is what a query other than the console's own
// exploring answers: a value, or a function of the request body. It records every
// cypher body asked.
function install(page, { answer = usesAnswer(), knowledge = true } = {}) {
  const asked = [];
  page.route("**/api/v1/**", async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path.endsWith("/auth/me")) return route.fulfill({ json: { authEnabled: false, user: null } });
    if (path === "/api/v1/info") return route.fulfill({ json: { version: "test", catalogue: true, knowledge } });
    if (path === "/api/v1/knowledge/schema") {
      return route.fulfill({ json: {
        nodeKinds: [{ name: "application", layer: "derived" }, { name: "process", layer: "derived" }, { name: "worker", layer: "derived" }, { name: "policy", layer: "asserted" }],
        relationshipKinds: [
          { name: "contains", layer: "derived", from: ["application"], to: ["process", "class"] },
          { name: "uses", layer: "derived", from: ["process"], to: ["worker", "decision"] },
          { name: "requires", layer: "modeled", from: ["capability"], to: ["capability"] },
          { name: "calls", layer: "derived", from: ["process"], to: ["process"] },
        ],
        nodeProperties: ["id", "kind", "name"], relationshipProperties: ["kind", "verification"],
        observed: { nodeProperties: ["live", "severity"], nodeKinds: ["process", "worker"], relationshipProperties: ["taken"], relationshipKinds: ["calls", "uses"] },
        functions: ["count", "collect"], maxHops: 16,
      } });
    }
    if (path === "/api/v1/knowledge/projection") {
      return route.fulfill({ json: { nodes: [N.orders, N.approve, N.ship], edges: [E[0], E[1]], clustered: false, clusters: [], clusterEdges: [], indexBuiltAt: "2026-12-10T09:00:00Z" } });
    }
    if (path === "/api/v1/knowledge/cypher") {
      const body = req.postDataJSON();
      asked.push(body);
      if (body.query.includes("WHERE n.id IN $ids")) {
        const rows = body.parameters.ids.map((id) => [id, E.filter((e) => e.from === id || e.to === id).length]);
        return route.fulfill({ json: { columns: ["id", "degree"], rows, graph: { nodes: [], edges: [] }, visits: 0, scanned: 0, indexBuiltAt: "2026-12-10T09:00:00Z" } });
      }
      if (body.query.startsWith("MATCH (n {id: $id})-[r]-(m)")) {
        const id = body.parameters.id;
        const rels = E.filter((e) => e.from === id || e.to === id);
        const rows = rels.map((e) => [e, byId[e.from === id ? e.to : e.from]]);
        return route.fulfill({ json: { columns: ["r", "m"], rows, graph: { nodes: [], edges: [] }, visits: rows.length, scanned: 1, indexBuiltAt: "2026-12-10T09:00:00Z" } });
      }
      const a = typeof answer === "function" ? answer(body) : answer;
      if (a && a.status) return route.fulfill({ status: a.status, json: a.json });
      return route.fulfill({ json: a });
    }
    if (path === "/api/v1/panorama/mesh") return route.fulfill({ json: MESH });
    if (path === "/api/v1/panorama/notations") return route.fulfill({ json: [{ id: "atlas", label: "Atlas (derived)", short: "Atlas", projection: false, mappingVersion: 2, types: {}, relations: {}, loss: [] }] });
    return route.fulfill({ json: [] });
  });
  return asked;
}

const own = (asked) => asked.filter((b) => !b.query.includes("$ids") && !b.query.startsWith("MATCH (n {id: $id})-[r]-(m)"));
const open = (page, q, extra = "") => page.goto("/index.html#/graph?mode=query" + (q ? "&q=" + encodeURIComponent(q) : "") + extra);
const ready = (page) => expect(page.locator("#ag-root")).toHaveAttribute("data-agq-ready", "1");

test("the mode switch opens the console, and a query in the route runs and is kept there", async ({ page }) => {
  const asked = install(page);
  await page.goto("/index.html#/graph");
  await expect(page.locator(".ag-node")).toHaveCount(2);
  await page.locator('[data-mode="query"]').click();
  await expect(page).toHaveURL(/#\/graph\?mode=query$/);
  await expect(page.locator("#ag-side")).toContainText("Atlas Graph Query");
  await expect(page.locator("#ag-message")).toContainText("Write a query");

  await page.locator("#agq-text").fill(USES);
  await page.locator("#agq-text").press("Control+Enter");
  await ready(page);
  await expect(page.locator(".agq-node")).toHaveCount(3);
  await expect(page.locator(".agq-rel")).toHaveCount(2);
  await expect(page.locator("#agq-meta")).toContainText("2 rows");
  await expect(page.locator("#ag-side")).toContainText("3 nodes · 2 relationships");
  expect(own(asked)).toEqual([{ query: USES }]);
  await expect(page).toHaveURL(/mode=query&q=MATCH/);
  // The editor colours what it reads: a keyword, a kind after a colon.
  await expect(page.locator("#agq-hl .agq-t-keyword").first()).toHaveText("MATCH");
  await expect(page.locator("#agq-hl .agq-t-label").first()).toHaveText("process");

  await page.locator('[data-tab="table"]').click();
  await expect(page.locator(".agq-table tbody tr")).toHaveCount(2);
  await expect(page.locator(".agq-table tbody tr").first().locator(".agq-nc")).toHaveCount(2);
  await page.locator('[data-tab="json"]').click();
  await expect(page.locator("#agq-jsontext")).toContainText('"columns"');

  // Back in the estate, and to the console again: the query is still there.
  await page.locator('[data-mode="estate"]').click();
  await expect(page.locator(".ag-node")).toHaveCount(2);
  await page.goBack();
  await expect(page.locator("#agq-text")).toHaveValue(USES);
});

test("exploring: a click lists a node's relationships, a double-click shows them, the trail steps back", async ({ page }) => {
  const asked = install(page);
  await open(page, USES);
  await ready(page);
  // Approve has four relationships, one drawn.
  const approve = page.locator('.agq-node[data-node-id="process:orders/Approve"]');
  await expect(approve.locator(".agq-more")).toContainText("+3");

  await approve.click();
  await expect(page.locator("#ag-side h2")).toHaveText("Approve");
  await expect(page.locator("#ag-side")).toContainText("Relationships · 4");
  await expect(page.locator(".agq-relrow")).toHaveCount(4);
  await expect(page.locator(".agq-relrow", { hasText: "uses" })).toContainText("shown");
  expect(asked.some((b) => b.query.startsWith("MATCH (n {id: $id})-[r]-(m)") && b.parameters.id === "process:orders/Approve")).toBe(true);

  await approve.dblclick();
  await expect(page.locator(".agq-node")).toHaveCount(6);
  await expect(page.locator("#agq-trail")).toBeVisible();
  await expect(page.locator("#agq-trail")).toContainText("Approve +3");
  await expect(approve.locator(".agq-more")).toBeEmpty();
  await expect(page.locator(".agq-rel")).toHaveCount(5);
  await expect(page.locator("#agq-meta")).toHaveText("6 nodes · 5 relationships · 2 rows from the query, 1 step explored");
  // An asserted, unverified statement is drawn dashed, as in the estate.
  await expect(page.locator(".agq-edge.ag-unverified")).toHaveCount(1);

  await page.locator("[data-undo]").click();
  await expect(page.locator(".agq-node")).toHaveCount(3);
  await expect(page.locator("#agq-trail")).toBeHidden();

  // The side panel shows one group at a time.
  await approve.click();
  await page.locator(".agq-relrow", { hasText: "realizes" }).locator("button").click();
  await expect(page.locator(".agq-node")).toHaveCount(4);
  await expect(page.locator('.agq-node[data-node-id="capability:order-capture"]')).toHaveClass(/ag-modeled/);
  await page.locator("#agq-hideall").click();
  await expect(page.locator(".agq-node")).toHaveCount(3);
  await expect(page.locator("#agq-trail .agq-crumb")).toHaveCount(3);
  await page.locator(".agq-reset").click();
  await expect(page.locator("#agq-trail")).toBeHidden();
});

test("the context menu shows one kind, hides a node, pins it and starts a query from it", async ({ page }) => {
  install(page);
  await open(page, USES);
  await ready(page);
  const approve = page.locator('.agq-node[data-node-id="process:orders/Approve"]');
  await approve.click({ button: "right" });
  await expect(page.locator("#agq-menu")).toBeVisible();
  await expect(page.locator("#agq-menu")).toContainText("Show only ← governs");
  await page.locator("#agq-menu button", { hasText: "Show only ← governs" }).click();
  await expect(page.locator(".agq-node")).toHaveCount(4);
  await expect(page.locator('.agq-node[data-node-id="policy:gdpr"]')).toHaveClass(/ag-asserted/);

  await page.locator('.agq-node[data-node-id="worker:mail"]').click({ button: "right" });
  await page.locator("#agq-menu button", { hasText: "Hide this node" }).click();
  await expect(page.locator(".agq-node")).toHaveCount(3);
  await expect(page.locator(".agq-rel")).toHaveCount(1);

  await approve.click({ button: "right" });
  await page.locator("#agq-menu button", { hasText: "Pin in place" }).click();
  await expect(approve).toHaveClass(/agq-pinned/);
  await approve.click({ button: "right" });
  await page.keyboard.press("Escape");
  await expect(page.locator("#agq-menu")).toBeHidden();

  await approve.click({ button: "right" });
  await page.locator("#agq-menu button", { hasText: "Query from here" }).click();
  await expect(page.locator("#agq-text")).toHaveValue('MATCH (n {id: "process:orders/Approve"})-[r]-(m)\nRETURN n, r, m');
});

test("an answer of values has no graph, and a partial one says so", async ({ page }) => {
  install(page, {
    answer: { columns: ["kind", "nodes"], rows: [["process", 9], ["worker", 2], [null, 0]], graph: { nodes: [], edges: [] }, partial: "visitCap", visits: 1, scanned: 3, indexBuiltAt: "2026-12-10T09:00:00Z" },
  });
  await open(page, "MATCH (n) RETURN n.kind AS kind, count(*) AS nodes");
  await ready(page);
  await expect(page.locator('[data-tab="graph"]')).toBeDisabled();
  await expect(page.locator('[data-tab="table"]')).toHaveAttribute("aria-selected", "true");
  await expect(page.locator(".agq-table tbody tr")).toHaveCount(3);
  await expect(page.locator(".agq-table")).toContainText('"process"');
  await expect(page.locator(".agq-table")).toContainText("null");
  await expect(page.locator("#ag-banner")).toContainText("Partial");
  await expect(page.locator("#ag-side")).toContainText("nothing to draw");
});

test("a refusal underlines its place and says why; a too large query says so", async ({ page }) => {
  let n = 0;
  install(page, {
    answer: () => (++n === 1
      ? { status: 422, json: { error: "line 1, column 11: DETACH DELETE writes, and Atlas Graph Query only reads", code: "invalid_query", line: 1, column: 11, feature: "DETACH DELETE" } }
      : { status: 422, json: { error: "too large: the row cap", code: "query_too_large" } }),
  });
  await open(page, "MATCH (n) DETACH DELETE n");
  await ready(page);
  await expect(page.locator("#agq-hl .agq-err")).toHaveText("DETACH DELETE");
  await expect(page.locator("#ag-banner")).toContainText("only reads");
  await page.locator("#agq-text").fill("MATCH (n) RETURN count(n) AS n");
  await expect(page.locator("#agq-hl .agq-err")).toHaveCount(0); // typing clears it
  await page.locator("#agq-run").click();
  await expect(page.locator("#ag-banner")).toContainText("Too large");
});

test("observed numbers are asked for, ring what is in trouble and are kept in the route", async ({ page }) => {
  const asked = install(page, {
    answer: () => ({ ...usesAnswer(), observed: { observedAt: 1, nodes: { "worker:mail": { severity: "critical", incidents: 3 } }, edges: [{ edge: "uses", from: N.approve.id, to: N.mail.id, taken: 41 }] } }),
  });
  await open(page);
  await page.locator("#agq-text").fill(USES);
  await page.locator("#agq-observed").click();
  await page.locator("#agq-run").click();
  await ready(page);
  expect(own(asked)[0]).toEqual({ query: USES, observed: true });
  await expect(page.locator(".ag-sev")).toHaveCount(1);
  await expect(page.locator(".agq-elabel", { hasText: "uses · 41×" })).toHaveCount(1);
  await expect(page.locator("#ag-side")).toContainText("mail · critical, 3 incidents");
  await expect(page).toHaveURL(/observed=1/);
});

test("parameters travel beside the text, and text that is not JSON is not sent", async ({ page }) => {
  const asked = install(page);
  await open(page);
  await page.locator("#agq-text").fill("MATCH (w:worker {name: $w}) RETURN w");
  await page.locator("#agq-params-toggle").click();
  await page.locator("#agq-params").fill("{nope");
  await expect(page.locator("#agq-params-n")).toHaveText("not JSON");
  await page.locator("#agq-run").click();
  await expect(page.locator("#ag-banner")).toContainText("not a JSON object");
  expect(own(asked)).toHaveLength(0);
  await page.locator("#agq-params").fill('{"w": "mail"}');
  await expect(page.locator("#agq-params-n")).toHaveText("1");
  await page.locator("#agq-run").click();
  await ready(page);
  expect(own(asked)[0].parameters).toEqual({ w: "mail" });
});

test("examples run, history remembers in this browser, and the schema puts names into the query", async ({ page }) => {
  const asked = install(page);
  await open(page);
  await page.locator("#agq-history").click();
  await expect(page.locator("#agq-pop")).toContainText("Queries you run in this browser");
  await page.locator("#agq-examples").click();
  await page.locator("#agq-pop button", { hasText: "Policies and what they govern" }).click();
  await ready(page);
  expect(own(asked)[0].query).toContain("MATCH (pol:policy)-[g:governs]->(x)");

  await page.locator("#agq-history").click();
  await expect(page.locator("#agq-pop button")).toHaveCount(1);
  await expect(page.locator("#agq-pop")).toContainText("MATCH (pol:policy)");

  await page.locator("#agq-text").fill("MATCH (p");
  await page.locator("#agq-schema").click();
  await expect(page.locator("#ag-side")).toContainText("A variable-length relationship goes at most 16 hops");
  await page.locator('#ag-side [data-ins=":process"]').click();
  await expect(page.locator("#agq-text")).toHaveValue("MATCH (p:process");
});

test("the estate's node panel explores from that node in the console", async ({ page }) => {
  const asked = install(page, { answer: { columns: ["n"], rows: [[N.approve]], graph: { nodes: [N.approve], edges: [] }, visits: 0, scanned: 1, indexBuiltAt: "2026-12-10T09:00:00Z" } });
  await page.goto("/index.html#/graph");
  await page.locator('.ag-node[data-node-id="process:orders/Approve"]').click();
  await page.locator("#ag-explore").click();
  await expect(page).toHaveURL(/mode=query/);
  await ready(page);
  expect(own(asked)[0].query).toBe('MATCH (n {id: "process:orders/Approve"})\nRETURN n');
  await expect(page.locator(".agq-node")).toHaveCount(1);
  await page.locator('.agq-node[data-node-id="process:orders/Approve"]').dblclick();
  await expect(page.locator(".agq-node")).toHaveCount(5);
  await expect(page.locator("#agq-meta")).toContainText("1 row from the query");
});

// The console's pure parts, read in the browser as the view reads them.
test("the text, the answer and the layout: tokens, marks, CSV, the route and a stable layout", async ({ page }) => {
  install(page);
  await page.goto("/index.html#/console");
  const r = await page.evaluate(async () => {
    const m = await import("/atlas-graph-query.js");
    const kinds = (q) => m.tokens(q).filter((t) => t.type !== "space").map((t) => t.type + ":" + t.text);
    const text = "MATCH (n)\nDETACH DELETE n";
    const range = m.refusalRange(text, { line: 2, column: 1, feature: "DETACH DELETE" });
    const word = m.refusalRange("MATCH (n:robot) RETURN n", { line: 1, column: 10 });
    const ids = ["a", "b", "c", "d", "e", "f"];
    const edges = [["a", "b"], ["a", "c"], ["a", "d"], ["d", "e"], ["e", "f"]].map(([from, to]) => ({ edge: "calls", from, to }));
    const lay = () => [...m.settle(ids, edges, new Map())].map(([id, p]) => `${id}:${p.x.toFixed(3)},${p.y.toFixed(3)}`).join(" ");
    const pos = m.settle(ids, edges, new Map());
    let overlap = 0;
    for (const a of ids) for (const b of ids) {
      if (a < b && Math.abs(pos.get(a).x - pos.get(b).x) < m.NODE_W && Math.abs(pos.get(a).y - pos.get(b).y) < m.NODE_H) overlap++;
    }
    // Growing moves only what is added.
    const before = JSON.stringify([...pos].filter(([id]) => id !== "g"));
    m.settle([...ids, "g"], [...edges, { edge: "uses", from: "f", to: "g" }], pos, { moving: new Set(["g"]) });
    const after = JSON.stringify([...pos].filter(([id]) => id !== "g"));
    const st = m.readQueryState(m.writeQueryState({ q: "MATCH (n) RETURN n", observed: true, params: { a: 1 } }));
    return {
      kinds: kinds("MATCH (p:process {name: $n})-[:uses*1..2]->(w) WHERE count(w) > 2.5 // note\nRETURN 'x'"),
      marked: m.highlight(text, range).match(/<span class="agq-err">(.*?)<\/span><\/span>/)[0].replace(/<[^>]+>/g, ""),
      atEnd: m.highlight("MATCH (n", { start: 8, end: 9 }).includes('<span class="agq-err"> </span>'),
      offset: m.offsetOf("ab\ncd\nef", 3, 2), beyond: m.offsetOf("ab", 5, 1),
      word, same: lay() === lay(), overlap, grown: before === after, near: Math.hypot(pos.get("g").x - pos.get("f").x, pos.get("g").y - pos.get("f").y) < 600,
      csv: m.csv({ columns: ["n", "v"], rows: [[{ id: "process:a/b", kind: "process", label: "B, the one" }, 'say "hi"'], [null, [1, "x"]]] }),
      values: [null, true, 3, "s", [1], { id: "x:y", kind: "x" }, { edge: "e", from: "a", to: "b" }, { nodes: [], relationships: [] }, { a: 1 }].map(m.valueKind),
      st, explore: m.exploreHash('policy:a"b'), literal: m.literal('a\\"b'),
    };
  });
  expect(r.kinds).toEqual([
    "keyword:MATCH", "punct:(", "name:p", "punct::", "label:process", "punct:{", "name:name", "punct::", "param:$n", "punct:}", "punct:)",
    "punct:-", "punct:[", "punct::", "label:uses", "punct:*", "number:1", "punct:.", "punct:.", "number:2", "punct:]", "punct:-", "punct:>",
    "punct:(", "name:w", "punct:)", "keyword:WHERE", "fn:count", "punct:(", "name:w", "punct:)", "punct:>", "number:2.5", "comment:// note",
    "keyword:RETURN", "string:'x'",
  ]);
  expect(r.marked).toBe("DETACH DELETE");
  expect(r.atEnd).toBe(true);
  expect([r.offset, r.beyond]).toEqual([7, 2]);
  expect(r.word).toEqual({ start: 9, end: 14 });
  expect(r.same).toBe(true);
  expect(r.overlap).toBe(0);
  expect(r.grown).toBe(true);
  expect(r.near).toBe(true);
  expect(r.csv).toBe('n,v\n"B, the one","say ""hi"""\nnull,"[1, x]"\n');
  expect(r.values).toEqual(["null", "boolean", "number", "string", "list", "node", "rel", "path", "map"]);
  expect(r.st).toEqual({ q: "MATCH (n) RETURN n", observed: true, params: { a: 1 } });
  expect(decodeURIComponent(r.explore.replace(/\+/g, " "))).toContain('MATCH (n {id: "policy:a\\"b"})');
  expect(r.literal).toBe('"a\\\\\\"b"');
});

// ---- completion ----

const cmp = (page) => page.locator("#agq-cmp .agq-cmp-r b");

test("completion proposes what fits where the caret stands, and inserts it", async ({ page }) => {
  install(page);
  await open(page);
  const t = page.locator("#agq-text");
  await t.pressSequentially("MATCH (p:pro");
  await expect(page.locator("#agq-cmp")).toBeVisible();
  await expect(page.locator("#agq-cmp .agq-cmp-h")).toHaveText("Node kinds");
  await expect(cmp(page)).toHaveText(["process"]);
  await expect(t).toHaveAttribute("aria-expanded", "true");
  await page.keyboard.press("Tab");
  await expect(t).toHaveValue("MATCH (p:process");
  await expect(page.locator("#agq-cmp")).toBeHidden();

  // A relationship leaving a process: those that may leave one first, the rest greyed.
  await t.pressSequentially(")-[u:");
  await expect(page.locator("#agq-cmp .agq-cmp-h")).toHaveText("Relationships from a process");
  await expect(cmp(page)).toHaveText(["uses", "calls", "contains", "requires"]);
  await expect(page.locator("#agq-cmp .agq-off")).toHaveCount(2);
  await expect(page.locator("#agq-cmp .agq-cmp-r", { hasText: "contains" })).toContainText("the other way round");
  await expect(page.locator("#agq-cmp .agq-cmp-r", { hasText: "requires" })).toContainText("not from a process");
  await page.keyboard.press("ArrowDown");
  await expect(page.locator("#agq-cmp .agq-on b")).toHaveText("calls");
  await page.keyboard.press("ArrowUp");
  await page.keyboard.press("Enter");
  await expect(t).toHaveValue("MATCH (p:process)-[u:uses");

  // Into a process, the other way round fits.
  await t.pressSequentially("]->(w:worker)<-[x:");
  await expect(page.locator("#agq-cmp .agq-cmp-h")).toHaveText("Relationships into a worker");
  await expect(cmp(page).first()).toHaveText("uses");
  await page.keyboard.press("Escape");
  await expect(page.locator("#agq-cmp")).toBeHidden();
  await expect(t).toBeFocused();

  // Properties of what a variable stands for; the observed ones need Observed.
  await t.fill("MATCH (p:process)-[u:uses]->(w:worker)\nWHERE w.");
  await page.keyboard.press("Control+Space");
  await expect(page.locator("#agq-cmp .agq-cmp-h")).toHaveText("Properties of w · a worker");
  await expect(page.locator("#agq-cmp .agq-cmp-r", { hasText: "severity" })).toHaveClass(/agq-off/);
  await expect(page.locator("#agq-cmp .agq-cmp-r", { hasText: "severity" })).toContainText("switch on Observed");
  await page.keyboard.press("Escape");
  await page.locator("#agq-observed").click();
  await t.focus();
  await page.keyboard.press("Control+Space");
  await expect(page.locator("#agq-cmp .agq-cmp-r", { hasText: "severity" })).not.toHaveClass(/agq-off/);
  await t.pressSequentially("na");
  await expect(cmp(page)).toHaveText(["name"]);
  await page.locator("#agq-cmp .agq-cmp-r").first().click();
  await expect(t).toHaveValue("MATCH (p:process)-[u:uses]->(w:worker)\nWHERE w.name");

  // Keywords and functions in an expression, parameters after a dollar.
  await t.pressSequentially(" = $");
  await expect(page.locator("#agq-cmp")).toBeHidden(); // no parameters yet
  await page.locator("#agq-params-toggle").click();
  await page.locator("#agq-params").fill('{"who": "mail"}');
  await t.focus();
  await page.keyboard.press("End");
  await page.keyboard.press("Control+Space");
  await expect(cmp(page)).toHaveText(["$who"]);
  await page.keyboard.press("Tab");
  await t.pressSequentially("\nRE");
  await expect(cmp(page).first()).toHaveText("RETURN");
  await page.keyboard.press("Tab");
  await t.pressSequentially(" co");
  await expect(page.locator("#agq-cmp .agq-cmp-r", { hasText: "count" })).toContainText("function");
  await page.locator("#agq-cmp .agq-cmp-r", { hasText: "count" }).click();
  await expect(t).toHaveValue('MATCH (p:process)-[u:uses]->(w:worker)\nWHERE w.name = $who\nRETURN count(');
  // Nothing is proposed inside a string, and Ctrl+Enter still runs.
  await t.fill('MATCH (n) WHERE n.name = "pro');
  await page.keyboard.press("Control+Space");
  await expect(page.locator("#agq-cmp")).toBeHidden();
});

// ---- saved queries ----

test("a query is saved with its Observed and parameters, opened, changed, renamed and deleted", async ({ page }) => {
  const asked = install(page);
  await open(page, USES);
  await ready(page);
  await page.locator("#agq-saved").click();
  await expect(page.locator("#agq-pop")).toContainText("Save a query with Save…");
  await page.keyboard.press("Escape");

  await page.locator("#agq-observed").click();
  await page.locator("#agq-params-toggle").click();
  await page.locator("#agq-params").fill('{"w": "mail"}');
  await page.locator("#agq-save").click();
  await expect(page.locator("#agq-pop")).toHaveAttribute("role", "dialog");
  await expect(page.locator("#agq-pop")).toContainText("with Observed, 1 parameter");
  await page.locator("#agq-save-name").fill("   ");
  await page.keyboard.press("Enter");
  await expect(page.locator("#agq-save-err")).toHaveText("Give it a name.");
  await page.locator("#agq-save-name").fill("Mail users");
  await page.keyboard.press("Enter");
  await expect(page.locator("#agq-pop")).toBeHidden();
  await expect(page.locator("#ag-banner")).toContainText("Saved as Mail users");
  await expect(page.locator("#agq-what")).toHaveText("Saved query: Mail users");
  const kept = await page.evaluate(() => JSON.parse(localStorage.getItem("atlas.graph.saved")));
  expect(kept.version).toBe(1);
  expect(kept.queries).toMatchObject([{ name: "Mail users", q: USES, observed: true, params: { w: "mail" } }]);

  // A change is marked, and saved over or as a new one.
  await page.locator("#agq-text").fill(USES + "\nLIMIT 1");
  await expect(page.locator("#agq-what")).toContainText("● changed");
  await page.locator("#agq-saveas").click();
  await page.locator("#agq-save-name").fill("Mail users, one");
  await page.keyboard.press("Enter");
  await expect(page.locator("#agq-what")).toHaveText("Saved query: Mail users, one");
  await page.locator("#agq-text").fill(USES + "\nLIMIT 2");
  await page.locator("#agq-resave").click();
  await expect(page.locator("#agq-what")).toHaveText("Saved query: Mail users, one");
  await page.locator("#agq-observed").click();
  await expect(page.locator("#agq-what")).toContainText("● changed");
  await page.locator("#agq-observed").click();
  await expect(page.locator("#agq-what")).not.toContainText("changed");

  // Another browser state: the list opens a saved query and runs it.
  await page.locator("#agq-text").fill("MATCH (n) RETURN n");
  await page.locator("#agq-params").fill("");
  await page.locator("#agq-saved").click();
  await expect(page.locator("#agq-pop .agq-saved-r")).toHaveCount(2);
  await expect(page.locator("#agq-pop .agq-saved-r").nth(1)).toContainText("observed");
  await expect(page.locator("#agq-pop .agq-saved-r").nth(1)).toContainText("$w");
  const before = own(asked).length;
  await page.locator("#agq-pop .agq-saved-pick", { hasText: "Mail users" }).last().click();
  await ready(page);
  await expect(page.locator("#agq-text")).toHaveValue(USES);
  await expect(page.locator("#agq-observed")).toHaveAttribute("aria-pressed", "true");
  expect(own(asked).slice(before)).toEqual([{ query: USES, parameters: { w: "mail" }, observed: true }]);

  // Rename: a name another one has is refused; then it is renamed, also in the bar.
  await page.locator("#agq-saved").click();
  await page.locator("#agq-pop [data-rename]").nth(1).click();
  await page.locator("#agq-pop .agq-rename input").fill("mail users, ONE");
  await page.keyboard.press("Enter");
  await expect(page.locator("#agq-pop .agq-save-err")).toContainText("is the name of another saved query");
  await page.locator("#agq-pop .agq-rename input").fill("Who uses mail");
  await page.keyboard.press("Enter");
  await expect(page.locator("#agq-pop .agq-saved-r").nth(1)).toContainText("Who uses mail");
  await expect(page.locator("#agq-what")).toHaveText("Saved query: Who uses mail");

  // Delete asks once more, and the bar lets go of it.
  await page.locator("#agq-pop [data-del]").nth(1).click();
  await expect(page.locator("#agq-pop [data-del]").nth(1)).toHaveText("Really delete?");
  await page.locator("#agq-pop [data-del]").nth(1).click();
  await expect(page.locator("#agq-pop .agq-saved-r")).toHaveCount(1);
  await expect(page.locator("#agq-what")).toHaveText("Atlas Graph Query, a read-only Cypher subset");

  // An example is not a saved query.
  await page.keyboard.press("Escape");
  await page.locator("#agq-saved").click();
  await page.locator("#agq-pop .agq-saved-pick").click();
  await ready(page);
  await expect(page.locator("#agq-what")).toContainText("Mail users, one");
  await page.locator("#agq-examples").click();
  await page.locator("#agq-pop button", { hasText: "Policies and what they govern" }).click();
  await expect(page.locator("#agq-what")).toHaveText("Atlas Graph Query, a read-only Cypher subset");
});

test("a save the parameters do not allow, or the browser does not keep, says so", async ({ page }) => {
  install(page);
  await open(page, USES);
  await ready(page);
  await page.locator("#agq-params-toggle").click();
  await page.locator("#agq-params").fill("{nope");
  await page.locator("#agq-save").click();
  await page.locator("#agq-save-name").fill("Broken");
  await page.keyboard.press("Enter");
  await expect(page.locator("#agq-save-err")).toHaveText("The parameters are not a JSON object.");
  await page.locator("#agq-pop [data-cancel]").click();
  await expect(page.locator("#agq-pop")).toBeHidden();
  await page.locator("#agq-params").fill("");
  await page.evaluate(() => { Storage.prototype.setItem = () => { throw new Error("full"); }; });
  await page.locator("#agq-save").click();
  await page.locator("#agq-save-name").fill("Kept?");
  await page.keyboard.press("Enter");
  await expect(page.locator("#agq-save-err")).toContainText("did not keep it");
  await page.locator("#agq-pop [data-cancel]").click();
  await expect(page.locator("#agq-pop")).toBeHidden();
  await page.locator("#agq-text").fill("");
  await page.locator("#agq-save").click();
  await page.locator("#agq-save-name").fill("Empty");
  await page.keyboard.press("Enter");
  await expect(page.locator("#agq-save-err")).toHaveText("There is no query to save.");
});

// ---- the starmap ----

test("Open in Starmap goes to the node there, and back to the query", async ({ page }) => {
  install(page);
  await open(page, USES);
  await ready(page);
  const approve = page.locator('.agq-node[data-node-id="process:orders/Approve"]');
  await approve.click();
  await expect(page.locator("#ag-side .agq-starmap")).toHaveAttribute("href", "#/panorama/starmap?node=process%3Aorders%2FApprove");
  await approve.click({ button: "right" });
  await page.locator("#agq-menu button", { hasText: "Open in Starmap" }).click();
  await expect(page).toHaveURL(/#\/panorama\/starmap\?node=process%3Aorders%2FApprove$/);
  await expect(page.locator("#mesh-focus")).toContainText("Opened from Atlas Graph on Approve.");
  await expect(page.locator("#mesh-drill-trail")).toContainText("Approve");
  await expect(page.locator('[data-node-id="process:9"]')).toHaveCount(1);
  await page.locator("#mesh-focus-back").click();
  await expect(page).toHaveURL(/mode=query&q=MATCH/);
  await ready(page);

  // A policy is not on the starmap, so it is not offered.
  install(page, { answer: { columns: ["p"], rows: [[N.gdpr]], graph: { nodes: [N.gdpr], edges: [] }, visits: 0, scanned: 1, indexBuiltAt: "2026-12-10T09:00:00Z" } });
  await page.locator("#agq-run").click();
  await ready(page);
  const gdpr = page.locator('.agq-node[data-node-id="policy:gdpr"]');
  await gdpr.click();
  await expect(page.locator("#ag-side .agq-starmap")).toHaveCount(0);
  await gdpr.click({ button: "right" });
  await expect(page.locator("#agq-menu")).not.toContainText("Open in Starmap");
});

test("the starmap opened on a node it does not draw says so, and closes the note", async ({ page }) => {
  install(page);
  await page.goto("/index.html#/panorama/starmap?node=" + encodeURIComponent("process:orders/Gone"));
  await expect(page.locator("#mesh-focus")).toContainText("The starmap does not show process:orders/Gone");
  await expect(page.locator("#mesh-focus-back")).toHaveCount(0); // nobody came from a query
  await expect(page.locator("#mesh-drill-trail")).toBeHidden();
  await page.locator(".mesh-focus-x").click();
  await expect(page.locator("#mesh-focus")).toBeHidden();
  // The application, by its key, and the worker, unresolved on the starmap.
  await page.goto("/index.html#/panorama/starmap?node=" + encodeURIComponent("application:orders"));
  await expect(page.locator("#mesh-focus")).toContainText("on Orders.");
  await page.goto("/index.html#/panorama/starmap?node=" + encodeURIComponent("worker:mail"));
  await expect(page.locator("#mesh-focus")).toContainText("on mail.");
  await page.goto("/index.html#/panorama/starmap?node=" + encodeURIComponent("definition:orders/Approve@1"));
  await expect(page.locator("#mesh-focus")).toContainText("The starmap draws another version of this process.");
});

// ---- the pure parts ----

// A call or use is one relationship per BPMN element
// (ADR-0595): two call activities to one process draw two
// lines, each with its element, its type and its own taken count.
test("two elements calling one process are two relationships, each with its element", async ({ page }) => {
  const c1 = { edge: "calls", from: N.approve.id, to: N.ship.id, layer: "derived", element: "Call_Ship", elementType: "callActivity" };
  const c2 = { ...c1, element: "Call_Reship" };
  const CALLS = "MATCH (p:process)-[c:calls]->(q)\nRETURN p, c, q";
  install(page, {
    answer: () => ({
      columns: ["p", "c", "q"], rows: [[N.approve, c1, N.ship], [N.approve, c2, N.ship]],
      graph: { nodes: [N.approve, N.ship], edges: [c1, c2] }, visits: 2, scanned: 2, indexBuiltAt: "2026-12-10T09:00:00Z",
      observed: { observedAt: 1, nodes: {}, edges: [
        { edge: "calls", from: N.approve.id, to: N.ship.id, element: "Call_Ship", taken: 5 },
        { edge: "calls", from: N.approve.id, to: N.ship.id, element: "Call_Reship", taken: 2 },
      ] },
    }),
  });
  await open(page, CALLS);
  await ready(page);
  await expect(page.locator(".agq-rel")).toHaveCount(2);
  await expect(page.locator(".agq-elabel", { hasText: "calls · Call_Ship · 5×" })).toHaveCount(1);
  await expect(page.locator(".agq-elabel", { hasText: "calls · Call_Reship · 2×" })).toHaveCount(1);
  await page.locator(".agq-rel", { hasText: "Call_Reship" }).locator(".agq-hit").dispatchEvent("click");
  await expect(page.locator("#ag-side dl")).toContainText("elementCall_Reship");
  await expect(page.locator("#ag-side dl")).toContainText("element typecallActivity");
  await expect(page.locator("#ag-side dl")).toContainText("taken2");
  await page.locator('[data-tab="table"]').click();
  await expect(page.locator(".agq-relc")).toHaveText(["calls · Call_Ship · 5×", "calls · Call_Reship · 2×"]);
  // The completion knows the two properties.
  const r = await page.evaluate(async () => {
    const c = await import("/atlas-graph-complete.js");
    const schema = { relationshipProperties: ["kind", "element", "elementType"], observed: {} };
    const at = c.completionAt("MATCH ()-[c:calls]->() RETURN c.el", 33, schema, {});
    return at.items.map((i) => i.label + ": " + i.hint);
  });
  expect(r).toEqual(['element: the BPMN element it comes from, e.g. "Call_Invoice"', "elementType: its BPMN type, e.g. userTask, serviceTask, callActivity or subProcess"]);
});

// A task is a node of kind activity (ADR-draft-knowledge-activity-nodes): the
// console names its kind and draws it in the derived layer's colour.
test("an activity is drawn as a derived node and named by its kind", async ({ page }) => {
  const review = { id: "activity:orders/Approve/Task_Review", kind: "activity", layer: "derived", state: "resolved", label: "Review order", elementType: "userTask" };
  const has = { edge: "contains", from: N.approve.id, to: review.id, layer: "derived" };
  install(page, {
    answer: { columns: ["p", "a"], rows: [[N.approve, review]], graph: { nodes: [N.approve, review], edges: [has] },
      visits: 1, scanned: 1, indexBuiltAt: "2026-12-10T09:00:00Z" },
  });
  await open(page, "MATCH (p:process)-[:contains]->(a:activity)\nRETURN p, a");
  await ready(page);
  await expect(page.locator('.agq-node[data-node-id="activity:orders/Approve/Task_Review"]')).toHaveClass(/ag-derived/);
  await expect(page.locator(".agq-kc", { hasText: "Activity" })).toHaveText("Activity 1");
});

test("the next steps' pure parts: completion, saved queries and starmap ids", async ({ page }) => {
  install(page);
  await page.goto("/index.html#/console");
  const r = await page.evaluate(async () => {
    const c = await import("/atlas-graph-complete.js");
    const s = await import("/atlas-graph-saved.js");
    const m = await import("/atlas-graph-starmap.js");
    const schema = {
      nodeKinds: [{ name: "process", layer: "derived" }, { name: "worker", layer: "derived" }],
      relationshipKinds: [{ name: "uses", layer: "derived", from: ["process"], to: ["worker"] }, { name: "calls", layer: "derived", from: ["process"], to: ["process"] }],
      nodeProperties: ["id", "name"], relationshipProperties: ["kind"],
      observed: { nodeProperties: ["live"], nodeKinds: ["process"], relationshipProperties: ["taken"], relationshipKinds: ["uses"] },
      functions: ["count"], maxHops: 16,
    };
    const at = (text, opts = {}) => {
      const x = c.completionAt(text, text.length, schema, opts);
      return x && { from: x.from, title: x.title, items: x.items.map((i) => (i.off ? "~" : "") + i.insert) };
    };
    const store = new Map();
    const storage = { getItem: (k) => store.get(k) ?? null, setItem: (k, v) => store.set(k, v) };
    let n = 0;
    const id = () => "id" + ++n;
    let list = [];
    const a = s.saveQuery(list, { name: " Mail ", q: "MATCH (n) RETURN n" }, id);
    list = a.queries;
    const b = s.saveQuery(list, { name: "mail", q: "MATCH (m) RETURN m", observed: true, params: {} }, id);
    list = b.queries;
    const c2 = s.saveQuery(list, { name: "Other", q: "x" }, id);
    list = c2.queries;
    const onto = s.saveQuery(list, { id: c2.saved.id, name: "MAIL", q: "y" }, id);
    const full = s.saveQuery(Array.from({ length: s.MAX_SAVED }, (_, i) => ({ id: "f" + i, name: "q" + i, q: "" })), { name: "one more", q: "z" }, id);
    s.writeSaved(storage, list);
    store.set("bad", "1");
    const mesh = {
      nodes: [
        { id: "application:p1", kind: "application", key: "orders" },
        { id: "application:system", kind: "application" },
        { id: "application:p2", kind: "application", key: "billing" },
        { id: "process:1", kind: "process", processId: "Approve", version: 1, application: "application:p2" },
        { id: "process:2", kind: "process", processId: "Approve", version: 3, application: "application:p1" },
        { id: "definition:Ship:2", kind: "definition" },
        { id: "worker:c9", kind: "worker", name: "mail" },
        { id: "decision:risk", kind: "decision" },
      ],
    };
    return {
      kinds: at("MATCH (n:"),
      rels: at("MATCH (a:process)-[r:"),
      relsIn: at("MATCH (a:worker)<-[r:"),
      relsVar: at("MATCH (a:worker) MATCH (a)-[r:"),
      relsAlt: at("MATCH (a:process)-[r:uses|"),
      relsBare: at("MATCH ()-[r:"),
      inMap: at("MATCH (n {name:"),
      props: at("MATCH (p:process) WHERE p."),
      propsObs: at("MATCH (p:process) WHERE p.", { observed: true }),
      relProps: at("MATCH ()-[u:uses]->() RETURN u."),
      unbound: at("RETURN q."),
      noSchema: c.completionAt("MATCH (n:", 9, null, {}),
      params: at("RETURN $", { params: { app: "x", n: 2 } }),
      word: at("MATCH (p:process) RETURN p, co"),
      wordAuto: at("MATCH (p) RETURN c", { auto: true }),
      exact: at("RETURN"),
      comment: at("MATCH (n) // n:"),
      string: at("MATCH (n) WHERE n.name = 'a:"),
      vars: [...c.bindings("MATCH (a:process)-[r:uses]->(b), (a)-[*1..2]->(c:worker) WITH a")].map(([k, v]) => `${k}:${v.rel ? "rel" : "node"}:${v.kind}`),
      saved: { a: a.saved, bReplaced: b.replaced, bParams: b.saved.params, names: list.map((x) => x.name), onto: onto.queries.map((x) => x.name + "=" + x.q), full: full.error },
      read: s.readSaved(storage).map((x) => x.name), readNone: s.readSaved(null), readBad: s.readSaved({ getItem: () => "{" }), readOld: s.readSaved({ getItem: () => '{"version":2,"queries":[]}' }),
      write: s.writeSaved({ setItem: () => { throw new Error("full"); } }, []),
      rename: s.renameSaved(list, list[0].id, "MAIL").error, renameSelf: s.renameSaved(list, list[0].id, "other").error, renamed: s.renameSaved(list, list[0].id, " New ").queries[0].name, renameEmpty: s.renameSaved(list, "x", "").error,
      long: s.nameProblem("x".repeat(61)),
      changed: [s.changedFrom({ q: "a", observed: false, params: null }, { q: "a", observed: false, params: {} }), s.changedFrom({ q: "a", params: { x: 1 } }, { q: "a", params: { x: 2 } }), s.changedFrom({ q: "a", observed: true }, { q: "a", observed: false })],
      ids: ["application:orders", "application:system", "application:gone", "process:orders/Approve", "process:billing/Approve", "process:nope/Approve", "process:bad",
        "definition:orders/Approve@3", "definition:orders/Approve@2", "definition:x/Ship@2", "definition:x/Nope@1", "definition:bad", "worker:mail", "worker:none", "decision:risk", "capability:c", "nonsense"]
        .map((k) => JSON.stringify(m.meshNodeFor(mesh, k))),
      on: ["process:a/b", "capability:x", "policy:p", "decision:d"].map(m.onStarmap),
      hash: m.starmapHash("worker:a b"),
    };
  });
  expect(r.kinds).toEqual({ from: 9, title: "Node kinds", items: ["process", "worker"] });
  expect(r.rels).toEqual({ from: 21, title: "Relationships from a process", items: ["uses", "calls"] });
  expect(r.relsIn).toEqual({ from: 21, title: "Relationships into a worker", items: ["uses", "~calls"] });
  expect(r.relsVar.title).toBe("Relationships from a worker");
  expect(r.relsVar.items).toEqual(["~uses", "~calls"]);
  expect(r.relsAlt.items).toEqual(["uses", "calls"]);
  expect(r.relsBare.title).toBe("Relationship kinds");
  expect(r.inMap).toBeNull();
  expect(r.props).toEqual({ from: 26, title: "Properties of p · a process", items: ["id", "name", "~live"] });
  expect(r.propsObs.items).toEqual(["id", "name", "live"]);
  expect(r.relProps).toEqual({ from: 31, title: "Properties of u · a uses", items: ["kind", "~taken"] });
  expect(r.unbound).toBeNull();
  expect(r.noSchema).toBeNull();
  expect(r.params).toEqual({ from: 7, title: "Parameters", items: ["$app", "$n"] });
  expect(r.word.items).toEqual(["CONTAINS", "count("]);
  expect(r.wordAuto).toBeNull();
  expect(r.exact).toBeNull();
  expect(r.comment).toBeNull();
  expect(r.string).toBeNull();
  expect(r.vars).toEqual(["a:node:process", "b:node:", "c:node:worker", "r:rel:uses"]);
  expect(r.saved.a).toEqual({ id: "id1", name: "Mail", q: "MATCH (n) RETURN n", observed: false, params: null });
  expect(r.saved.bReplaced).toBe(true);
  expect(r.saved.bParams).toBeNull();
  expect(r.saved.names).toEqual(["Other", "mail"]);
  expect(r.saved.onto).toEqual(["MAIL=y"]);
  expect(r.saved.full).toContain("Delete one first");
  expect(r.read).toEqual(["Other", "mail"]);
  expect([r.readNone, r.readBad, r.readOld]).toEqual([[], [], []]);
  expect(r.write).toBe(false);
  expect(r.rename).toContain("another saved query");
  expect(r.renameSelf).toBeUndefined();
  expect(r.renamed).toBe("New");
  expect(r.renameEmpty).toBe("Give it a name.");
  expect(r.long).toContain("at most 60");
  expect(r.changed).toEqual([false, true, true]);
  expect(r.ids).toEqual([
    '{"id":"application:p1"}', '{"id":"application:system"}', "null", '{"id":"process:2"}', '{"id":"process:1"}', '{"id":"process:1"}', "null",
    '{"id":"process:2"}', '{"id":"process:2","near":true}', '{"id":"definition:Ship:2"}', "null", "null", '{"id":"worker:c9"}', "null", '{"id":"decision:risk"}', "null", "null",
  ]);
  expect(r.on).toEqual([true, false, false, true]);
  expect(r.hash).toBe("#/panorama/starmap?node=worker%3Aa%20b");
});
