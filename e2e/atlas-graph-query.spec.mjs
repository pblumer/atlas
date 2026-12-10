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
        nodeKinds: [{ name: "process", layer: "derived" }, { name: "policy", layer: "asserted" }],
        relationshipKinds: [{ name: "uses", layer: "derived", from: ["process"], to: ["worker", "decision"] }],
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
    if (path === "/api/v1/panorama/mesh") return route.fulfill({ json: { nodes: [], edges: [] } });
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
