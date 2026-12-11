import { test, expect } from "@playwright/test";

// The Atlas Graph view (ADR-0591, AKE7 PR 3). These tests drive the real view against
// a mocked server: what /api/v1/info says decides whether it is offered, and what the
// projection answers is what is drawn.

// projection builds a projection answer: apps applications with per processes each,
// a chain of calls inside every application, and one shared worker they all use.
function projection(apps, per, { worker = true } = {}) {
  const nodes = [], edges = [];
  for (let a = 0; a < apps; a++) {
    nodes.push({ id: `application:a${a}`, kind: "application", layer: "derived", state: "current", label: `App ${a}` });
    for (let p = 0; p < per; p++) {
      const id = `process:a${a}/p${p}`;
      nodes.push({ id, kind: "process", layer: "derived", state: "current", label: `P${a}-${p}` });
      edges.push({ edge: "contains", from: `application:a${a}`, to: id, layer: "derived" });
      if (p > 0) edges.push({ edge: "calls", from: `process:a${a}/p${p - 1}`, to: id, layer: "derived" });
      if (worker && p === 0) edges.push({ edge: "uses", from: id, to: "worker:mailer", layer: "derived" });
    }
  }
  if (worker) nodes.push({ id: "worker:mailer", kind: "worker", layer: "derived", state: "current", label: "mailer" });
  return { nodes, edges, clustered: false, clusters: [], clusterEdges: [], indexBuiltAt: "2026-12-10T09:00:00Z" };
}

// install mocks the server. knowledge is what /api/v1/info says; answer is what the
// projection answers, or a function of the request body. It records every projection
// asked for.
function install(page, { knowledge = true, answer = projection(2, 3), mesh } = {}) {
  const asked = [];
  page.route("**/api/v1/**", async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path.endsWith("/auth/me")) return route.fulfill({ json: { authEnabled: false, user: null } });
    if (path === "/api/v1/info") return route.fulfill({ json: { version: "test", catalogue: true, knowledge } });
    if (path === "/api/v1/knowledge/projection") {
      const body = req.postDataJSON();
      asked.push(body);
      const a = typeof answer === "function" ? answer(body) : answer;
      if (a && a.status) return route.fulfill({ status: a.status, json: a.json });
      return route.fulfill({ json: a });
    }
    if (path === "/api/v1/panorama/mesh" && mesh) return route.fulfill({ json: mesh });
    if (path === "/api/v1/projects") return route.fulfill({ json: [{ key: "billing", name: "Billing" }, { key: "hr", name: "HR" }] });
    return route.fulfill({ json: [] });
  });
  return asked;
}

test("switched by the server: offered with knowledge on, absent and explained without", async ({ page }) => {
  const asked = install(page, { knowledge: false });
  await page.goto("/index.html#/panorama/starmap");
  await expect(page.locator(`a[href="#/panorama/starmap"]`).first()).toBeAttached();
  await expect(page.locator(`a[href="#/graph"]`)).toHaveCount(0);

  // A bookmark still lands somewhere that says why, and asks nothing of the engine.
  await page.goto("/index.html#/graph");
  await expect(page.locator("#ag-off")).toContainText("switched off");
  expect(asked).toHaveLength(0);
});

test("switched by the server: knowledge on offers the view and draws the projection", async ({ page }) => {
  const asked = install(page, { knowledge: true });
  await page.goto("/index.html#/panorama/starmap");
  await expect(page.locator(`a[href="#/graph"]`).first()).toBeAttached();

  await page.goto("/index.html#/graph");
  await expect(page.locator(".ag-node")).toHaveCount(7); // 6 processes and the worker
  await expect(page.locator(".ag-region-title")).toHaveCount(3); // two applications, the workers
  await expect(page.locator("#ag-banner")).toContainText("9 nodes"); // applications are nodes, drawn as regions
  expect(asked[0]).toEqual({ layers: ["derived"], kinds: ["application", "process", "worker", "decision"] });
});

test("layers and observed numbers are asked of the server and kept in the route", async ({ page }) => {
  const asked = install(page, {
    answer: (body) => {
      const a = projection(1, 2);
      if (body.observed) a.observed = { observedAt: "2026-12-10T09:00:00Z", nodes: { "process:a0/p0": { live: 12, completed: 340, incidents: 2, severity: "critical", state: "failing" } }, edges: [] };
      return a;
    },
  });
  await page.goto("/index.html#/graph");
  await expect(page.locator(".ag-node")).toHaveCount(3);

  await page.locator('[data-layer="modeled"]').click();
  await expect.poll(() => asked.length).toBe(2);
  expect(asked[1].layers).toEqual(["derived", "modeled"]);
  expect(asked[1].kinds).toContain("capability");
  await expect(page).toHaveURL(/#\/graph\?layers=derived,modeled$/);

  await page.locator("[data-observed]").click();
  await expect(page.locator(".ag-sev")).toHaveCount(1);
  expect(asked[2].observed).toBe(true);
  await expect(page).toHaveURL(/observed=1/);

  await page.locator('[data-node-id="process:a0/p0"]').click();
  await expect(page.locator("#ag-side")).toContainText("Live");
  await expect(page.locator("#ag-side")).toContainText("12");

  // The last layer cannot be switched off: an empty picture answers nothing.
  await page.locator('[data-layer="modeled"]').click();
  await page.locator('[data-layer="derived"]').click();
  await expect(page.locator('[data-layer="derived"]')).toHaveAttribute("aria-pressed", "true");
});

test("hover lights a node's neighbours and dims the rest", async ({ page }) => {
  install(page);
  await page.goto("/index.html#/graph");
  await page.locator('[data-node-id="process:a0/p1"]').hover();
  await expect(page.locator("#ag-canvas")).toHaveClass(/ag-hovering/);
  await expect(page.locator(".ag-node.ag-lit")).toHaveCount(3); // itself, p0 and p2
});

test("a dense estate draws small shapes whose names appear on zoom", async ({ page }) => {
  install(page, { answer: projection(10, 19) });
  await page.goto("/index.html#/graph");
  await expect(page.locator(".ag-node")).toHaveCount(191);
  await expect(page.locator("#ag-canvas")).toHaveClass(/ag-dense/);
  await expect(page.locator("#ag-canvas")).not.toHaveClass(/ag-named/);
  for (let i = 0; i < 3; i++) await page.locator('[data-zoom="in"]').click();
  await expect(page.locator("#ag-canvas")).toHaveClass(/ag-named/);
});

// clustered builds a clustered answer: billing calls hr, billing and orders share a
// decision, a mail worker is shared by more applications than draw lines, and solo
// and six small applications stand on their own.
function clustered({ observed = false } = {}) {
  const app = (key, processes, more = {}) => ({ id: `cluster:application/${key}`, by: "application", key,
    size: 1 + processes + Object.values(more).reduce((s, n) => s + n, 0), kinds: { application: 1, process: processes, ...more } });
  const smalls = ["s1", "s2", "s3", "s4", "s5", "s6"];
  const a = {
    nodes: [], edges: [], clustered: true,
    clusters: [
      app("billing", 899), app("hr", 119), app("orders", 50, { class: 9 }), app("solo", 4),
      ...smalls.map((k) => app(k, 2)),
      { id: "cluster:kind/worker", by: "kind", key: "worker", size: 40, kinds: { worker: 40 } },
      { id: "cluster:kind/decision", by: "kind", key: "decision", size: 3, kinds: { decision: 3 } },
    ],
    clusterEdges: [
      { from: "cluster:application/billing", to: "cluster:application/hr", edges: 3 },
      { from: "cluster:application/billing", to: "cluster:kind/worker", edges: 30 },
    ],
    linked: [
      { id: "decision:limit", kind: "decision", label: "Credit limit", clusters: ["cluster:application/billing", "cluster:application/orders"] },
      { id: "worker:mail", kind: "worker", label: "mail", clusters: ["billing", "hr", ...smalls].map((k) => `cluster:application/${k}`) },
    ],
    indexBuiltAt: "2026-12-10T09:00:00Z",
  };
  if (observed) {
    a.observed = { observedAt: 1, nodes: {}, edges: [], clusters: {
      "cluster:application/billing": { live: 412, completed: 5, incidents: 2, severity: "critical" },
      "cluster:application/hr": { live: 17, completed: 0, severity: "ok" },
    } };
  }
  return a;
}

test("a clustered answer is drawn as a map of applications, and drawing one scopes the view", async ({ page }) => {
  const asked = install(page, { answer: (body) => body.applications ? projection(1, 3) : clustered() });
  await page.goto("/index.html#/graph");
  // billing, hr and orders hang together; the rest stand on their own.
  await expect(page.locator(".ag-card")).toHaveCount(3);
  await expect(page.locator(".ag-chip-app")).toHaveCount(7);
  await expect(page.locator(".ag-link")).toHaveCount(2);
  await expect(page.locator('.ag-link[data-pair="billing hr"] .ag-link-label')).toHaveText("calls 3");
  await expect(page.locator('.ag-link[data-pair="billing orders"]')).toHaveClass(/ag-shared/);
  await expect(page.locator("#ag-banner")).toContainText(/1\D?146 nodes/); // grouped as the reader chose
  // mail is shared by eight applications: listed, not drawn.
  await expect(page.locator("#ag-side")).toContainText("Used across the estate");
  await expect(page.locator("#ag-side")).toContainText("8 apps");
  await expect(page.locator('.ag-card[data-app="billing"]')).toContainText("899 processes");
  await expect(page.locator('.ag-card[data-app="billing"]')).toContainText("1 decision · 1 worker");

  await page.locator('.ag-card[data-app="billing"]').click();
  await expect(page.locator("#ag-canvas")).toHaveClass(/ag-focus/);
  await expect(page.locator('.ag-card[data-app="solo"]')).toHaveCount(0);
  await expect(page.locator("#ag-side")).toContainText("Neighbours · 2");
  await expect(page.locator("#ag-side")).toContainText("shares Credit limit");
  await page.locator("#ag-draw-nb").click();
  await expect.poll(() => asked.at(-1).applications).toEqual(["billing", "hr", "orders"]);
  await expect(page.locator("#ag-estate")).toBeHidden();
  await expect(page.locator("#ag-lone")).toBeHidden();
  await expect(page.locator("#ag-scope")).toContainText("billing");
});

test("a clustered estate switches to a list that sorts, filters and draws", async ({ page }) => {
  const asked = install(page, { answer: (body) => body.applications ? projection(1, 3) : clustered({ observed: body.observed }) });
  await page.goto("/index.html#/graph?observed=1");
  await expect(page.locator('.ag-card[data-app="billing"]')).toHaveClass(/ag-sev-critical/);
  await expect(page.locator('.ag-card[data-app="billing"]')).toContainText("412 live");
  await page.locator('[data-view="list"]').click();
  await expect(page).toHaveURL(/view=list/);
  await expect(page.locator(".ag-list tr[data-app]")).toHaveCount(10);
  await expect(page.locator("#ag-canvas")).toBeHidden();
  const heads = await page.locator(".ag-list thead th").allTextContents();
  expect(heads.slice(0, 7)).toEqual(["Application ▴", "Classes", "Processes", "Decisions", "Workers", "Calls / called", "Live"]);
  await expect(page.locator(".ag-list tr[data-app]").first()).toHaveAttribute("data-app", "billing");
  await page.locator('[data-sort="k:process"]').click();
  await expect(page.locator(".ag-list tr[data-app]").first()).toHaveAttribute("data-app", "billing");
  await page.locator('[data-sort="k:process"]').click();
  await expect(page.locator(".ag-list tr[data-app]").first()).not.toHaveAttribute("data-app", "billing");
  await expect(page.locator('tr[data-app="billing"]')).toHaveClass(/ag-sev-critical/);
  await expect(page.locator('tr[data-app="billing"]')).toContainText("3 / 0");
  await expect(page.locator('tr[data-app="solo"]')).toContainText("–");
  await page.locator("#ag-filter").fill("hr");
  await expect(page.locator(".ag-list tr[data-app]:visible")).toHaveCount(1);
  await page.locator('[data-draw="hr"]').click();
  await expect.poll(() => asked.at(-1).applications).toEqual(["hr"]);
  await expect(page).not.toHaveURL(/view=list/);
});

test("a clustered estate with capabilities groups its list by them", async ({ page }) => {
  install(page, { answer: () => {
    const a = clustered();
    a.linked.push({ id: "capability:pay", kind: "capability", label: "Payments", clusters: ["cluster:application/billing", "cluster:application/hr"] });
    return a;
  } });
  await page.goto("/index.html#/graph?layers=derived,modeled&view=list");
  await expect(page.locator(".ag-list-group")).toHaveText(["Payments · 2", "No capability · 8"]);
});

test("too large to draw asks which applications to draw", async ({ page }) => {
  const asked = install(page, {
    answer: (body) => body.applications ? projection(1, 2)
      : { status: 422, json: { code: "projection_too_large", error: "more than 400 clusters; narrow by applications or kinds" } },
  });
  await page.goto("/index.html#/graph");
  await expect(page.locator("#ag-chooser")).toBeVisible();
  await expect(page.locator("#ag-draw")).toBeDisabled();
  await page.locator("#ag-find").fill("bil");
  await expect(page.locator(".ag-pick-row:visible")).toHaveCount(1);
  await page.locator('#ag-pick input[value="billing"]').check();
  await expect(page.locator("#ag-draw")).toHaveText("Draw 1 application");
  await page.locator("#ag-draw").click();
  await expect(page.locator(".ag-node")).toHaveCount(3);
  expect(asked.at(-1).applications).toEqual(["billing"]);
});

test("a building index is waited for, not reported as a failure", async ({ page }) => {
  let calls = 0;
  install(page, {
    answer: () => (++calls === 1 ? { status: 503, json: { code: "knowledge_index_building", error: "building" } } : projection(1, 1)),
  });
  await page.goto("/index.html#/graph");
  await expect(page.locator("#ag-banner")).toContainText("Building");
  await expect(page.locator(".ag-node")).toHaveCount(2, { timeout: 8000 });
});

test("a refused projection says why", async ({ page }) => {
  install(page, { answer: { status: 422, json: { code: "invalid_projection", error: "unknown kind" } } });
  await page.goto("/index.html#/graph");
  await expect(page.locator("#ag-message")).toContainText("unknown kind");
});

// Paint time (ADR-0591, plan row "paint time"): 400 nodes, opened, every node drawn,
// measured in the same run as the starmap's test shape with the same estate. The
// bar is the starmap's wall time, not only the 15 s ceiling.
test("paints 400 nodes as fast as the starmap paints the same estate", async ({ page }) => {
  const graph = projection(20, 19, { worker: false });
  expect(graph.nodes.length).toBe(400);
  const mesh = {
    nodes: graph.nodes.map((n) => n.kind === "application"
      ? { id: n.id, kind: "application", name: n.label, provenance: "derived" }
      : { id: n.id, kind: "process", name: n.label, provenance: "derived", application: "application:" + n.id.split(":")[1].split("/")[0], processId: n.id, version: 1 }),
    edges: graph.edges.map((e) => ({ from: e.from, to: e.to, kind: e.edge })),
    restricted: 0, clustered: false,
  };
  install(page, { answer: graph, mesh });

  // Warm the shared assets once, so neither side pays for the first load alone.
  await page.goto("/index.html#/console");
  await page.waitForLoadState("networkidle");

  // Three runs each, alternating, compared by their medians: one run on a busy machine
  // measures the machine as much as the view.
  // Readiness is checked on every animation frame: expect's polling steps would
  // round both times up to its intervals and hide the difference.
  const drawn = (selector, count) => page.waitForFunction(
    ([sel, n]) => document.querySelectorAll(sel).length === n, [selector, count], { polling: "raf", timeout: 15000 });
  const timed = async (hash, selector, count) => {
    await page.goto("/index.html#/console");
    await drawn(".mesh-node, .ag-node", 0);
    const started = Date.now();
    await page.goto("/index.html" + hash);
    await drawn(selector, count);
    return Date.now() - started;
  };
  const runs = { starmap: [], atlasGraph: [] };
  for (let i = 0; i < 3; i++) {
    runs.starmap.push(await timed("#/panorama/starmap", ".mesh-node", 400));
    runs.atlasGraph.push(await timed("#/graph", ".ag-node", 380)); // applications are regions
  }
  await expect(page.locator(".ag-region-title")).toHaveCount(20);
  const median = (xs) => [...xs].sort((x, y) => x - y)[1];
  const starmap = median(runs.starmap), atlasGraph = median(runs.atlasGraph);
  console.log(`paint at 400 nodes, median of 3: starmap ${starmap} ms (${runs.starmap.join(", ")}), atlas graph ${atlasGraph} ms (${runs.atlasGraph.join(", ")})`);
  expect(atlasGraph).toBeLessThan(15000);
  expect(atlasGraph).toBeLessThanOrEqual(starmap);
});
