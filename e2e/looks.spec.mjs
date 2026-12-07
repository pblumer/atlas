// End-to-end coverage for the ready-made looks (api/web/looks.css, the LOOKS list and
// the cache in api/web/theme.js, the bootstrap in api/web/index.html, the Appearance
// card in api/web/app.js; ADR-draft-ready-made-looks).
//
// A look is a palette an organisation picks in one step: a pair of token blocks,
// light and dark, selected by `data-look` on the document root. The Go tests hold
// the stylesheet itself — tokens only, one list, every pairing measured. What only a
// browser can show is the wiring and the editors: a pick reaches the root and the
// server, the first paint already carries the look, a brand colour stays above it,
// the cockpit takes none — and the Modeler, which is the reason a look may be nothing
// but tokens, draws every shape readably under each look in both appearances.
import { test, expect } from "@playwright/test";

const LOOKS = ["ocean", "forest", "sunset", "berry", "swiss", "capacity"];
const MIRROR = "atlas.prefs";
const CACHE = "atlas.theme";

const COLOR_HELPERS = `
  window.__rgbOf = (css) => {
    const c = document.createElement("canvas"); c.width = c.height = 1;
    const x = c.getContext("2d"); x.fillStyle = "#000"; x.fillStyle = css; x.fillRect(0, 0, 1, 1);
    const d = x.getImageData(0, 0, 1, 1).data; return [d[0], d[1], d[2]];
  };
  window.__lum = (rgb) => {
    const f = (v) => { const c = v / 255; return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4); };
    return 0.2126 * f(rgb[0]) + 0.7152 * f(rgb[1]) + 0.0722 * f(rgb[2]);
  };
  window.__contrast = (a, b) => {
    const la = window.__lum(a), lb = window.__lum(b);
    return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
  };
  // What a token computes to on the root, painted so color-mix() and var() resolve.
  window.__token = (name) => {
    const el = document.createElement("div");
    el.style.cssText = "position:absolute;visibility:hidden;background-color:var(" + name + ")";
    document.body.appendChild(el);
    const rgb = window.__rgbOf(getComputedStyle(el).backgroundColor);
    el.remove();
    return rgb;
  };
`;

// installMock answers the console's start-up calls and models the theme endpoint as
// the server implements it: a PUT changes the fields it names and keeps the others,
// DELETE clears both. It returns the state, so a test can read what was stored.
function installMock(page, { accent = "", look = "" } = {}) {
  const state = { accent, look, puts: [] };
  page.route("**/api/v1/**", (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path.endsWith("/auth/me")) return route.fulfill({ json: { authEnabled: false, user: null } });
    if (path.endsWith("/me/preferences")) return route.fulfill({ status: 404, json: { error: "no signed-in identity on this instance" } });
    if (path.endsWith("/settings/theme")) {
      if (req.method() === "PUT") {
        const body = req.postDataJSON() || {};
        state.puts.push(body);
        if ("accent" in body) state.accent = body.accent;
        if ("look" in body) state.look = body.look;
      }
      if (req.method() === "DELETE") { state.accent = ""; state.look = ""; return route.fulfill({ status: 204 }); }
      return route.fulfill({ json: { accent: state.accent, look: state.look } });
    }
    return route.fulfill({ json: [] });
  });
  return state;
}

// bootApp opens the real console and records, at the moment <body> is inserted, which
// look the document carried — that is what the first paint is drawn with.
async function bootApp(page, { hash = "", accent, look, appearance, cache } = {}) {
  await page.addInitScript(({ MIRROR, CACHE, appearance, cache }) => {
    if (appearance) localStorage.setItem(MIRROR, JSON.stringify({ region: "", timeZone: "", language: "", appearance }));
    if (cache && !sessionStorage.getItem("seeded")) {
      localStorage.setItem(CACHE, typeof cache === "string" ? cache : JSON.stringify(cache));
      sessionStorage.setItem("seeded", "1");
    }
    new MutationObserver((_, obs) => {
      if (!document.body) return;
      window.__lookAtBody = document.documentElement.getAttribute("data-look");
      obs.disconnect();
    }).observe(document, { childList: true, subtree: true });
  }, { MIRROR, CACHE, appearance, cache });
  await page.addInitScript(COLOR_HELPERS);
  const state = installMock(page, { accent, look });
  await page.goto("/index.html" + hash);
  await page.waitForFunction(
    () => document.querySelector("#view") && document.querySelector("#view").children.length > 0,
    null,
    { timeout: 15000 },
  );
  return state;
}

const rootLook = (page) => page.evaluate(() => document.documentElement.getAttribute("data-look"));
const token = (page, name) => page.evaluate((name) => window.__token(name), name);
const hex = (h) => [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16));

const gotoOrg = async (page) => {
  await page.evaluate(() => { location.hash = "#/console/org"; });
  await expect(page.locator("#theme-looks")).toBeVisible();
};

// ---------- The console shell ----------

test("with no look chosen the console is the stock one", async ({ page }) => {
  await bootApp(page);
  expect(await rootLook(page)).toBeNull();
  expect(await token(page, "--bg")).toEqual(hex("#f3f4f6"));
  expect(await token(page, "--accent")).toEqual(hex("#0b5cff"));
});

test("the Appearance card offers every look beside the stock console", async ({ page }) => {
  await bootApp(page);
  await gotoOrg(page);
  const offered = await page.locator("#theme-looks .look-swatch").evaluateAll((els) => els.map((e) => e.dataset.look));
  expect(offered).toEqual(["", ...LOOKS]);
  await expect(page.locator('.look-swatch[data-look=""]')).toHaveClass(/active/);
});

test("picking a look redraws the console at once and persists it for everyone", async ({ page }) => {
  const server = await bootApp(page);
  await gotoOrg(page);

  await page.locator('.look-swatch[data-look="ocean"]').click();

  await expect.poll(() => rootLook(page)).toBe("ocean");
  await expect.poll(() => server.look).toBe("ocean");
  // Only the look is named, so a brand colour somebody set is not dropped with it.
  expect(server.puts).toEqual([{ look: "ocean" }]);
  expect(await token(page, "--bg")).toEqual(hex("#eef6f9"));
  expect(await token(page, "--accent")).toEqual(hex("#0a6c8f"));
  await expect(page.locator('.look-swatch[data-look="ocean"]')).toHaveClass(/active/);
  await expect(page.locator("#toast")).toContainText("everyone");
  // The cache the next first paint reads holds the look.
  expect(await page.evaluate((k) => JSON.parse(localStorage.getItem(k)), CACHE)).toEqual({ look: "ocean" });
});

test("a cached look is on the document before the body is parsed", async ({ page }) => {
  await bootApp(page, { look: "berry", cache: { look: "berry" } });
  expect(await page.evaluate(() => window.__lookAtBody)).toBe("berry");
  expect(await token(page, "--accent")).toEqual(hex("#7e22ce"));
});

test("the server's look drives a fresh load even with no local cache", async ({ page }) => {
  await bootApp(page, { look: "forest" });
  await expect.poll(() => rootLook(page)).toBe("forest");
  expect(await page.evaluate((k) => JSON.parse(localStorage.getItem(k)), CACHE)).toEqual({ look: "forest" });
});

test("a look the server no longer has is taken back, and the cache with it", async ({ page }) => {
  await bootApp(page, { look: "", cache: { look: "ocean" } });
  await expect.poll(() => rootLook(page)).toBeNull();
  expect(await page.evaluate((k) => localStorage.getItem(k), CACHE)).toBeNull();
});

test("a look this version does not ship is drawn as the stock console", async ({ page }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  // A name of the right shape from a later version, and one that is no name at all.
  await bootApp(page, { look: "neon", cache: { look: "neon" } });
  await expect.poll(() => rootLook(page)).toBeNull();
  expect(await token(page, "--bg")).toEqual(hex("#f3f4f6"));
  expect(errors).toEqual([]);
});

test("a cache that is not a record leaves the stock console, without an error", async ({ page }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await bootApp(page, { cache: '{"look":"\\"><script>"}' });
  expect(await page.evaluate(() => window.__lookAtBody)).toBeNull();
  expect(errors).toEqual([]);
});

test("an organisation's brand colour stays above the look's accent", async ({ page }) => {
  await bootApp(page, { look: "ocean", accent: "#d52b1e" });
  await expect.poll(() => rootLook(page)).toBe("ocean");
  expect(await token(page, "--accent")).toEqual(hex("#d52b1e"));
  expect(await token(page, "--bg")).toEqual(hex("#eef6f9")); // the rest is the look's

  // Dropping the brand colour keeps the look and returns to its accent.
  await gotoOrg(page);
  await expect(page.locator("#theme-accent-clear")).toBeVisible();
  await page.locator("#theme-accent-clear").click();
  await expect.poll(() => token(page, "--accent")).toEqual(hex("#0a6c8f"));
  expect(await rootLook(page)).toBe("ocean");
  await expect(page.locator("#theme-accent-clear")).toBeHidden();
});

test("picking a brand colour under a look keeps the look", async ({ page }) => {
  const server = await bootApp(page, { look: "swiss" });
  await gotoOrg(page);
  // Under a look that brings its own accent no preset reads as chosen.
  await expect(page.locator("#theme-presets .theme-swatch.active")).toHaveCount(0);

  await page.locator('.theme-swatch[data-color="#4f46e5"]').click();
  await expect.poll(() => server.accent).toBe("#4f46e5");
  expect(server.look).toBe("swiss");
  expect(await rootLook(page)).toBe("swiss");
  await expect(page.locator('.theme-swatch[data-color="#4f46e5"]')).toHaveClass(/active/);
});

test("a refused look is taken back", async ({ page }) => {
  await bootApp(page);
  await page.route("**/api/v1/settings/theme", (route) => route.request().method() === "PUT"
    ? route.fulfill({ status: 403, json: { error: "admin role required" } })
    : route.fulfill({ json: { accent: "", look: "" } }));
  await gotoOrg(page);
  await page.locator('.look-swatch[data-look="sunset"]').click();
  await expect(page.locator("#toast")).toContainText("admin role required");
  expect(await rootLook(page)).toBeNull();
  await expect(page.locator('.look-swatch[data-look=""]')).toHaveClass(/active/);
});

test("Reset clears the look and the brand colour", async ({ page }) => {
  const server = await bootApp(page, { look: "capacity", accent: "#be123c" });
  await gotoOrg(page);
  await page.locator("#theme-reset").click();
  await expect.poll(() => rootLook(page)).toBeNull();
  expect(server.look).toBe("");
  expect(server.accent).toBe("");
  expect(await token(page, "--accent")).toEqual(hex("#0b5cff"));
});

test("dark is the person's choice and the look answers it", async ({ page }) => {
  await bootApp(page, { look: "ocean", appearance: "dark", cache: { look: "ocean" } });
  expect(await page.evaluate(() => document.documentElement.getAttribute("data-appearance"))).toBe("dark");
  expect(await token(page, "--surface")).toEqual(hex("#0c202d"));
  // No light value shines through: every ground is dark, the text light.
  for (const name of ["--bg", "--surface", "--diagram-bg", "--diagram-shape-fill", "--border"]) {
    expect(await page.evaluate((n) => window.__lum(window.__token(n)), name), name).toBeLessThan(0.1);
  }
  expect(await page.evaluate(() => window.__contrast(window.__token("--text"), window.__token("--surface")))).toBeGreaterThanOrEqual(7);
  expect(await page.evaluate(() => window.__contrast(window.__token("--accent-text"), window.__token("--surface")))).toBeGreaterThanOrEqual(4.5);
});

test("the cockpit takes no look", async ({ page }) => {
  await bootApp(page, { look: "sunset", appearance: "cockpit", cache: { look: "sunset" } });
  expect(await rootLook(page)).toBe("sunset"); // chosen for the organisation …
  expect(await token(page, "--bg")).toEqual(hex("#060a12")); // … and the skin stays the skin
  expect(await token(page, "--surface")).toEqual(hex("#0c1622"));
});

// ---------- The Modeler ----------
//
// The same harness appearance.spec.mjs drives: the real editor.js with a diagram that
// carries one of most things bpmn-js draws.

async function mountModeler(page, { look, appearance }) {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.addInitScript(({ MIRROR, appearance }) => {
    if (appearance) localStorage.setItem(MIRROR, JSON.stringify({ region: "", timeZone: "", language: "", appearance }));
  }, { MIRROR, appearance });
  await page.addInitScript(COLOR_HELPERS);
  await page.goto("/appearance-harness.html");
  await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
  // The harness has no bootstrap of its own, so the look is named the way the
  // console's does it: the attribute on the root, before the editor mounts.
  if (look) await page.evaluate((look) => document.documentElement.setAttribute("data-look", look), look);
  await page.evaluate(() => window.__mount());
  await expect(page.locator('[data-element-id="Task_1"]')).toBeVisible({ timeout: 20000 });
  if (look) expect(await page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue("--radius").trim())).not.toBe("8px");
  return errors;
}

const paint = (page) => page.evaluate(() => {
  const rgb = window.__rgbOf;
  const fills = {};
  for (const g of document.querySelectorAll("#canvas .djs-shape")) {
    const id = g.getAttribute("data-element-id");
    const first = g.querySelector(".djs-visual > :first-child");
    if (first && first.tagName !== "text") fills[id] = rgb(getComputedStyle(first).fill);
  }
  const task = document.querySelector('#canvas [data-element-id="Task_1"] .djs-visual');
  const palette = document.querySelector("#canvas .djs-palette");
  const entry = palette.querySelector(".entry");
  const box = (el) => { const r = el.getBoundingClientRect(); return [r.width, r.height]; };
  return {
    fills,
    taskFill: rgb(getComputedStyle(task.querySelector("rect")).fill),
    taskStroke: rgb(getComputedStyle(task.querySelector("rect")).stroke),
    label: rgb(getComputedStyle(task.querySelector("text")).fill),
    arrow: rgb(getComputedStyle(document.querySelector("#canvas marker path")).fill),
    canvas: rgb(getComputedStyle(document.querySelector("#canvas")).backgroundColor),
    palette: rgb(getComputedStyle(palette).backgroundColor),
    entry: rgb(getComputedStyle(entry).color),
    // What a look must never change: the size of anything the editor lays out.
    geometry: { palette: box(palette), entry: box(entry), task: box(task.querySelector("rect")),
      labelFont: getComputedStyle(task.querySelector("text")).fontFamily },
  };
});

const contrast = (page, a, b) => page.evaluate(([a, b]) => window.__contrast(a, b), [a, b]);

test("no look moves or resizes anything the Modeler lays out", async ({ page }) => {
  await mountModeler(page, {});
  const stock = (await paint(page)).geometry;
  for (const look of LOOKS) {
    await page.evaluate((look) => document.documentElement.setAttribute("data-look", look), look);
    expect((await paint(page)).geometry, look).toEqual(stock);
  }
});

for (const look of LOOKS) {
  test(`${look}, light: the diagram keeps bpmn-js's own shapes on the look's canvas`, async ({ page }) => {
    const errors = await mountModeler(page, { look });
    const p = await paint(page);
    for (const [id, fill] of Object.entries(p.fills)) {
      if (id === "Pool_1" || id === "Note_1") continue; // a pool and an annotation are not filled boxes
      expect(fill, id).toEqual([255, 255, 255]);
    }
    expect(await page.evaluate((c) => window.__lum(c), p.canvas)).toBeGreaterThan(0.8);
    expect(await contrast(page, p.label, p.taskFill)).toBeGreaterThanOrEqual(4.5);
    expect(await contrast(page, p.taskStroke, p.canvas)).toBeGreaterThanOrEqual(3);
    expect(await contrast(page, p.arrow, p.canvas)).toBeGreaterThanOrEqual(3);
    expect(await contrast(page, p.entry, p.palette)).toBeGreaterThanOrEqual(4.5);
    expect(errors).toEqual([]);
  });

  test(`${look}, dark: every shape, its label and its arrows are drawn from the look's dark palette`, async ({ page }) => {
    const errors = await mountModeler(page, { look, appearance: "dark" });
    const p = await paint(page);
    // One light box among dark ones is the failure this exists for.
    for (const [id, fill] of Object.entries(p.fills)) {
      expect(await page.evaluate((c) => window.__lum(c), fill), `${id} is drawn light`).toBeLessThan(0.05);
    }
    expect(await page.evaluate((c) => window.__lum(c), p.canvas)).toBeLessThan(0.02);
    expect(await page.evaluate((c) => window.__lum(c), p.palette)).toBeLessThan(0.05);
    expect(await contrast(page, p.label, p.taskFill)).toBeGreaterThanOrEqual(4.5);
    expect(await contrast(page, p.taskStroke, p.taskFill)).toBeGreaterThanOrEqual(3);
    expect(await contrast(page, p.taskStroke, p.canvas)).toBeGreaterThanOrEqual(3);
    expect(await contrast(page, p.arrow, p.canvas)).toBeGreaterThanOrEqual(3);
    expect(await contrast(page, p.entry, p.palette)).toBeGreaterThanOrEqual(4.5);
    expect(errors).toEqual([]);
  });
}
