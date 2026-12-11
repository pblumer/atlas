// The starmap above 400 nodes, drawn on a canvas (ADR-draft-starmap-canvas).
//
// Everything at or under 400 is the SVG and is tested in panorama-mesh.spec.mjs.
// These tests are about the other picture: that it is chosen at the right size,
// that pointing, choosing, drilling and exporting still work without an element per
// node, that narrowing brings the SVG back, and that the layout behind it is
// deterministic, keeps pins and barely moves on a warm start.
import { test, expect } from "@playwright/test";

// estate builds a landscape of `apps` applications with `per` processes each. Every
// process belongs to its application, uses one of two shared workers and calls the
// next process in its application.
function estate(apps = 20, per = 24) {
  const nodes = [
    { id: "worker:w0", kind: "worker", name: "mail", provenance: "derived" },
    { id: "worker:w1", kind: "worker", name: "http", provenance: "derived" },
  ];
  const edges = [];
  for (let a = 0; a < apps; a++) {
    const app = `application:a${a}`;
    nodes.push({ id: app, kind: "application", name: `Domain ${a}`, provenance: "derived" });
    for (let p = 0; p < per; p++) {
      const id = `process:${a}_${p}`;
      const sick = a === 3 && p === 0;
      nodes.push({
        id, kind: "process", name: `Task ${a}.${p}`, provenance: "derived", application: app,
        processId: `t${a}_${p}`, version: 1,
        state: sick ? "incidents" : "ok", severity: sick ? "attention" : "ok", incidents: sick ? 2 : 0,
      });
      edges.push({ from: app, to: id, kind: "contains" });
      edges.push({ from: id, to: `worker:w${p % 2}`, kind: "uses" });
      if (p > 0) edges.push({ from: `process:${a}_${p - 1}`, to: id, kind: "calls" });
    }
  }
  return { nodes, edges, restricted: 0, clustered: false };
}

function install(page, mesh) {
  return page.route("**/api/v1/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/auth/me")) return route.fulfill({ json: { authEnabled: false, user: null } });
    if (path === "/api/v1/panorama/mesh") return route.fulfill({ json: mesh });
    return route.fulfill({ json: [] });
  });
}

const canvas = (page) => page.locator("canvas.mesh-large");
const pointOf = (page, id) => canvas(page).evaluate((c, id) => c.pointOf(id), id);

// steadyPointOf brings the canvas back on screen (clicking a finding scrolls the page
// to the panel), waits out a re-layout the page may still owe — a panel that grew can
// resize the canvas, and the picture is fitted again a moment later — and then says
// where the node is.
async function steadyPointOf(page, id) {
  await canvas(page).scrollIntoViewIfNeeded();
  let last = null;
  for (let i = 0; i < 20; i++) {
    const now = await pointOf(page, id);
    if (last && Math.abs(now.x - last.x) < 0.5 && Math.abs(now.y - last.y) < 0.5) return now;
    last = now;
    await page.waitForTimeout(150);
  }
  return last;
}

async function open(page, mesh) {
  await install(page, mesh);
  await page.goto("/index.html#/panorama/starmap");
  await expect(canvas(page)).toHaveAttribute("data-named", /\d+/, { timeout: 20000 });
}

test("a landscape over 400 nodes is drawn on a canvas that lights, selects and drills", async ({ page }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const mesh = estate();
  await open(page, mesh);

  // The canvas, not the SVG, and the page says why.
  await expect(page.locator(".mesh-node")).toHaveCount(0);
  await expect(page.locator("#mesh-count")).toHaveText("502 node(s), 1420 edge(s)");
  await expect(page.locator(".mesh-large-note")).toContainText("502 nodes are more than the 400");
  await expect(canvas(page)).toHaveAttribute("aria-label", /of 502 nodes, drawn on a canvas/);
  await expect(canvas(page)).toHaveAttribute("role", "img");

  // Pointing at a node lights it; leaving the picture puts it out.
  const mail = await pointOf(page, "worker:w0");
  await page.mouse.move(mail.x, mail.y);
  await expect(canvas(page)).toHaveAttribute("data-lit", "worker:w0");
  await page.mouse.move(2, 2);
  await expect(canvas(page)).toHaveAttribute("data-lit", "");

  // A click selects, and the panel reads the node; a second click lets it go.
  const task = await pointOf(page, "process:5_3");
  await page.mouse.click(task.x, task.y);
  await expect(page.locator("#mesh-panel-slot")).toContainText("Task 5.3");
  const again = await pointOf(page, "process:5_3");
  await page.mouse.click(again.x, again.y);
  await expect(page.locator("#mesh-panel-slot")).not.toContainText("Task 5.3");

  // A click on nothing selects nothing.
  const box = await canvas(page).boundingBox();
  await page.mouse.click(box.x + 3, box.y + box.height - 3);
  await expect(page.locator("#mesh-panel-slot")).not.toContainText("Task");

  // A finding goes to its node: selected, and the canvas zoomed onto it.
  await page.locator('#mesh-findings-slot [data-finding="process:3_0"], [data-finding="process:3_0"]').first().click();
  await expect(page.locator("#mesh-panel-slot")).toContainText("Task 3.0");
  await expect(canvas(page)).toHaveClass(/mesh-zoomed/);
  await page.locator("#mesh-zoom-fit").click();
  await page.mouse.click(box.x + 3, box.y + box.height - 3);

  // A double-click drills in. One application within two hops is small enough for
  // the SVG again, with everything that comes with it.
  const domain = await steadyPointOf(page, "application:a7");
  await page.mouse.dblclick(domain.x, domain.y);
  await expect(page.locator(".mesh-crumb-here")).toHaveText("Domain 7");
  await expect(canvas(page)).toHaveCount(0);
  await expect(page.locator('.mesh-node[data-node-id="process:7_0"]')).toHaveCount(1);
  await expect(page.locator(".mesh-large-note")).toHaveCount(0);

  // And back to the whole landscape, on the canvas.
  await page.locator('.mesh-crumb[data-crumb="-1"]').click();
  await expect(canvas(page)).toHaveAttribute("data-named", /\d+/);
  expect(errors).toEqual([]);
});

test("the canvas zooms, pans and drags a node like the SVG", async ({ page }) => {
  await open(page, estate());
  const before = await pointOf(page, "process:2_2");

  // The wheel zooms about the pointer: the node under it stays under it.
  await page.mouse.move(before.x, before.y);
  for (let i = 0; i < 12; i++) await page.mouse.wheel(0, -120);
  await expect(canvas(page)).toHaveClass(/mesh-zoomed/);
  const zoomed = await pointOf(page, "process:2_2");
  expect(Math.abs(zoomed.x - before.x)).toBeLessThan(3);
  expect(Math.abs(zoomed.y - before.y)).toBeLessThan(3);
  // Zoomed in, the names come.
  await expect.poll(async () => Number(await canvas(page).getAttribute("data-named"))).toBeGreaterThan(3);

  // Dragging the background pans.
  const box = await canvas(page).boundingBox();
  const emptyAt = { x: box.x + 6, y: box.y + 6 };
  await page.mouse.move(emptyAt.x, emptyAt.y);
  await page.mouse.down();
  await page.mouse.move(emptyAt.x + 80, emptyAt.y + 40, { steps: 4 });
  await page.mouse.up();
  const panned = await pointOf(page, "process:2_2");
  expect(panned.x - zoomed.x).toBeGreaterThan(60);
  expect(panned.y - zoomed.y).toBeGreaterThan(25);

  // Dragging a node moves it and pins it; Release lets it go.
  await expect(page.locator("#mesh-release")).toBeDisabled();
  await page.mouse.move(panned.x, panned.y);
  await page.mouse.down();
  await page.mouse.move(panned.x + 50, panned.y + 30, { steps: 5 });
  await page.mouse.up();
  const dropped = await pointOf(page, "process:2_2");
  expect(Math.abs(dropped.x - (panned.x + 50))).toBeLessThan(4);
  expect(Math.abs(dropped.y - (panned.y + 30))).toBeLessThan(4);
  await expect(page.locator("#mesh-release")).toBeEnabled();
  // The drop did not also select.
  await expect(page.locator("#mesh-panel-slot")).not.toContainText("Task 2.2");

  // Fit goes back to the whole picture.
  await page.locator("#mesh-zoom-fit").click();
  await expect(canvas(page)).not.toHaveClass(/mesh-zoomed/);
});

test("narrowing the canvas to 400 or fewer brings the SVG back", async ({ page }) => {
  await open(page, estate());
  // One application and its context is far under the SVG's budget.
  await page.getByLabel("Filter the starmap").fill("Domain 3");
  await expect(canvas(page)).toHaveCount(0);
  await expect(page.locator('.mesh-node[data-node-id="application:a3"]')).not.toHaveClass(/mesh-context/);
  await expect(page.locator('.mesh-node[data-node-id="process:3_0"]')).toHaveClass(/mesh-context/);

  // A search that still leaves more than 400 stays on the canvas, and draws what is
  // only context more faintly — which the canvas knows from the same `matched` set.
  await page.getByLabel("Filter the starmap").fill("Task");
  await expect(canvas(page)).toHaveAttribute("data-named", /\d+/);
  await expect(page.locator("#mesh-count")).toContainText("480 of 502 node(s) match");

  await page.getByLabel("Filter the starmap").fill("");
  await expect(canvas(page)).toHaveAttribute("data-named", /\d+/);
  await expect(page.locator("#mesh-count")).toHaveText("502 node(s), 1420 edge(s)");
});

test("the canvas exports every node where it drew it, as SVG", async ({ page }) => {
  const mesh = estate();
  await open(page, mesh);
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    page.locator("#mesh-export-svg").click(),
  ]);
  const stream = await download.createReadStream();
  const svg = await new Promise((resolve, reject) => {
    let out = "";
    stream.on("data", (chunk) => (out += chunk));
    stream.on("end", () => resolve(out));
    stream.on("error", reject);
  });
  expect([...svg.matchAll(/class="mesh-node/g)]).toHaveLength(mesh.nodes.length);
  expect(svg).toContain("Domain 19");

  // And as a picture.
  const [png] = await Promise.all([
    page.waitForEvent("download"),
    page.locator("#mesh-export-png").click(),
  ]);
  expect(png.suggestedFilename()).toMatch(/\.png$/);
});

// The budget is an acceptance criterion (ADR-0211 §7): at the size the server will
// send, the canvas must paint. The ceiling is loose — measured at about two seconds
// on a developer's machine — and is here to catch a layout that stopped scaling.
test("stays inside its size budget on the canvas", async ({ page }) => {
  test.setTimeout(60000);
  const mesh = estate(120, 24);
  // 3002 nodes; the last application gives up two processes to land on the budget.
  const gone = new Set(["process:119_22", "process:119_23"]);
  mesh.nodes = mesh.nodes.filter((n) => !gone.has(n.id));
  mesh.edges = mesh.edges.filter((e) => !gone.has(e.from) && !gone.has(e.to));
  expect(mesh.nodes.length).toBe(3000); // the budget in api/panoramamesh.go
  const started = Date.now();
  await open(page, mesh);
  await expect(page.locator(".mesh-rank-go").first()).toBeVisible();
  expect(Date.now() - started).toBeLessThan(20000);
});

test("the canvas layout is seeded, keeps pins and barely moves when it starts warm", async ({ page }) => {
  await page.goto("/harness.html");
  const r = await page.evaluate(async () => {
    const c = await import("/starmap-canvas.js");
    const graph = () => {
      const nodes = [{ id: "w", kind: "worker", r: 12 }], edges = [];
      for (let a = 0; a < 12; a++) {
        nodes.push({ id: `a${a}`, kind: "application", r: 36 });
        for (let p = 0; p < 10; p++) {
          nodes.push({ id: `p${a}_${p}`, kind: "process", r: 17, application: `a${a}` });
          edges.push({ from: `a${a}`, to: `p${a}_${p}` }, { from: `p${a}_${p}`, to: "w" });
        }
      }
      nodes.push({ id: "loose", kind: "decision", r: 12 }, { id: "twin", kind: "decision", r: 12 });
      edges.push({ from: "nowhere", to: "w" }, { from: "w", to: "w" });
      return { nodes, edges };
    };
    const at = (nodes) => new Map(nodes.map((n) => [n.id, { x: n.x, y: n.y }]));
    const one = graph(), two = graph();
    c.settleLarge(one.nodes, one.edges, { aspect: 1.6 });
    c.settleLarge(two.nodes, two.edges, { aspect: 1.6 });
    const same = one.nodes.every((n, i) => n.x === two.nodes[i].x && n.y === two.nodes[i].y);
    const finite = one.nodes.every((n) => Number.isFinite(n.x) && Number.isFinite(n.y));
    const extent = Math.max(...one.nodes.map((n) => Math.hypot(n.x, n.y)));

    // Warm: from where the last picture put them, the nodes barely move.
    const warm = graph();
    const ms = c.settleLarge(warm.nodes, warm.edges, { aspect: 1.6, from: at(one.nodes) });
    const moved = Math.max(...warm.nodes.map((n, i) => Math.hypot(n.x - one.nodes[i].x, n.y - one.nodes[i].y)));

    // A newcomer to a warm picture is placed beside its application.
    const grown = graph();
    grown.nodes.push({ id: "p0_new", kind: "process", r: 17, application: "a0" });
    grown.edges.push({ from: "a0", to: "p0_new" });
    c.settleLarge(grown.nodes, grown.edges, { aspect: 1.6, from: at(one.nodes) });
    const a0 = grown.nodes.find((n) => n.id === "a0"), fresh = grown.nodes.find((n) => n.id === "p0_new");

    // Pinned: exactly where it was put, and held.
    const pinnedG = graph();
    c.settleLarge(pinnedG.nodes, pinnedG.edges, { pinned: new Map([["p3_3", { x: 5000, y: -4000 }]]) });
    const pin = pinnedG.nodes.find((n) => n.id === "p3_3");

    // One node, and none, are no trouble.
    const lone = [{ id: "x", kind: "process", r: 17 }];
    c.settleLarge(lone, []);
    c.settleLarge([], []);

    return {
      same, finite, extent, moved, warmMs: ms, near: Math.hypot(fresh.x - a0.x, fresh.y - a0.y),
      pin: [pin.x, pin.y, pin.held], lone: [lone[0].x, lone[0].y],
      leftovers: Object.keys(one.nodes[1]).filter((k) => ["vx", "vy", "fx", "fy"].includes(k)),
    };
  });
  expect(r.same).toBe(true);
  expect(r.finite).toBe(true);
  expect(r.extent).toBeGreaterThan(300);
  expect(r.moved).toBeLessThan(r.extent * 0.1);
  expect(r.near).toBeLessThan(r.extent * 0.5);
  expect(r.pin).toEqual([5000, -4000, true]);
  expect(r.lone.every(Number.isFinite)).toBe(true);
  expect(r.leftovers).toEqual([]);
});

test("the canvas finds the node under the pointer and draws what it is told", async ({ page }) => {
  await page.goto("/harness.html");
  const r = await page.evaluate(async () => {
    const c = await import("/starmap-canvas.js");
    const m = await import("/panorama-mesh.js");
    const nodes = [
      { id: "big", kind: "application", name: "Big", r: 40, x: 0, y: 0 },
      { id: "small", kind: "worker", name: "Small", r: 12, x: 60, y: 0, severity: "critical" },
      { id: "far", kind: "process", name: "A name long enough to be cut short on the canvas at all", r: 17, x: 400, y: 300 },
      { id: "off", kind: "process", name: "Off", r: 17, x: 99999, y: 0 },
      { id: "nameless", kind: "restricted", name: "", r: 11, x: -200, y: 0 },
    ];
    const edges = [{ from: "big", to: "small" }, { from: "small", to: "far" }, { from: "big", to: "gone" }];
    const hits = {
      centre: c.nodeAt(nodes, 2, 1, 1)?.id,
      small: c.nodeAt(nodes, 60, 4, 1)?.id,
      slack: c.nodeAt(nodes, 60 + 12 + 4, 0, 1)?.id,
      miss: c.nodeAt(nodes, 200, 200, 1),
      tiny: c.nodeAt(nodes, 60 + 12 / 9 + 1.2, 0, 0.01)?.id,
    };
    const radius = [c.shownRadius(40, 1), c.shownRadius(40, 0.01), c.shownRadius(12, 0.01)];
    const canvas = document.createElement("canvas");
    canvas.width = 800; canvas.height = 600;
    document.body.append(canvas);
    const ctx = canvas.getContext("2d");
    const scene = (extra) => ({
      nodes, edges, width: 800, height: 600, view: { x: -300, y: -300, w: 800, h: 600 },
      paint: (n) => ({ fill: "#dbe6ff", stroke: "#334", ring: n.severity === "critical" ? "#c00" : null }),
      vertices: (n, r) => (n.kind === "worker" ? m.shapeVertices("hexagon", r) : []),
      label: (n) => n.name, colours: { edge: "#888", accent: "#36f", ink: "#111", halo: "#fff", text: "#111" },
      ...extra,
    });
    const plain = c.drawLarge(ctx, scene({}));
    const lit = c.drawLarge(ctx, scene({ lit: "small" }));
    const impact = c.drawLarge(ctx, scene({ impact: new Set(["big", "small"]), picked: new Set(["big"]) }));
    const context = c.drawLarge(ctx, scene({ context: new Set(["far"]), dpr: 2 }));
    const out = c.drawLarge(ctx, scene({ view: { x: -300, y: -300, w: 80000, h: 60000 } }));
    const css = { getPropertyValue: (name) => ({ "--accent": " #3355ff " })[name] || "" };
    const colours = [
      m.resolveColour("var(--accent)", css), m.resolveColour("var(--missing, #abc)", css),
      m.resolveColour("var(--missing)", css), m.resolveColour("#123456", css), m.resolveColour("", css),
      m.resolveColour("var(--missing, var(--accent))", css),
    ];
    return { hits, radius, named: [plain.named, lit.named, impact.named, context.named, out.named], colours, scale: c.scaleOf({ w: 400 }, 800), above: c.CANVAS_ABOVE };
  });
  expect(r.hits).toEqual({ centre: "big", small: "small", slack: "small", miss: null, tiny: "small" });
  expect(r.radius[0]).toBe(40);
  expect(r.radius[1]).toBeCloseTo(1.2 + 40 / 9);
  expect(r.radius[2]).toBeCloseTo(1.2 + 12 / 9);
  // Unemphasised at full size, every named node on screen is named; lit, only the
  // node and its neighbours; the restricted node never; zoomed far out, none.
  expect(r.named).toEqual([3, 3, 2, 3, 0]);
  expect(r.colours).toEqual(["#3355ff", "#abc", "#888888", "#123456", "#888888", "#3355ff"]);
  expect(r.scale).toBe(2);
  expect(r.above).toBe(400);
});
