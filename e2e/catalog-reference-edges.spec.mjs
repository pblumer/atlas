// A reference stands alone in the structure (ADR-0569 § 6; api/web/catalog-admin.js
// referenceEdgeRefusal, assembleKit, productRow and the "Relate two products" form).
//
// Publishing refuses every edge that touches a reference — it is never ordered,
// provisioned or held, so it can be part of nothing, precede nothing and conflict
// with nothing. The Console says so at the moment an edge is drawn, while the person
// still knows which choice they just made: the kit does not offer a reference as a
// part, a reference has no kit of its own, and the pairwise form refuses one with the
// reason and writes nothing.
import { test, expect } from "@playwright/test";

const CATALOG = {
  id: "cat_1", revision: 7, rank: 1, languages: ["de"], texts: { de: "Mobile Geräte" },
  groups: ["grp_all"], items: ["paket", "phone", "abo", "alt"],
  edges: [
    { from: "paket", to: "phone", kind: "composition" },
    // Recorded before references existed, and still listed so it can be taken out.
    { from: "paket", to: "alt", kind: "aggregation" },
  ],
};

const ITEMS = [
  { id: "paket", homeCatalog: "cat_1", state: "active", texts: { de: "iPhone Paket" },
    approval: { kind: "none" }, provisionProcess: "p", deprovisionProcess: "d" },
  { id: "phone", homeCatalog: "cat_1", state: "active", texts: { de: "Apple iPhone" },
    approval: { kind: "none" }, provisionProcess: "p", deprovisionProcess: "d" },
  { id: "abo", homeCatalog: "cat_1", state: "active", kind: "reference", texts: { de: "Mobilabo" },
    approval: { kind: "none" }, reference: { url: "https://portal.example.org/abo" } },
  { id: "alt", homeCatalog: "cat_1", state: "active", kind: "reference", texts: { de: "Altes Abo" },
    approval: { kind: "none" }, reference: { url: "https://portal.example.org/alt" } },
];

function installMock(page, sent) {
  page.route("**/api/v1/**", async (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (req.method() !== "GET") {
      let body = null;
      try { body = JSON.parse(req.postData() || "null"); } catch { /* not JSON */ }
      sent.push({ method: req.method(), path, body });
      return route.fulfill({ json: CATALOG });
    }
    if (path.endsWith("/auth/me")) return route.fulfill({ json: { authEnabled: false, user: null } });
    if (path.endsWith("/api/v1/catalogs/cat_1")) return route.fulfill({ json: CATALOG });
    if (path.endsWith("/api/v1/catalog-products")) return route.fulfill({ json: ITEMS });
    if (path.endsWith("/releases")) return route.fulfill({ json: [] });
    return route.fulfill({ json: [] });
  });
}

test.beforeEach(async ({ page }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.__errors = errors;
  page.__sent = [];
  installMock(page, page.__sent);
  await page.goto("/index.html#/catalog/c/cat_1");
  await expect(page.locator("table.table").first()).toBeVisible({ timeout: 15000 });
});

test.afterEach(async ({ page }) => {
  expect(page.__errors, "no uncaught page errors").toEqual([]);
});

test("the kit offers no reference as a part, except one already recorded", async ({ page }) => {
  await page.locator('[data-act="assemble"][data-id="paket"]').click();
  const kit = page.locator(".assemble");
  await expect(kit).toBeVisible();
  await expect(kit.locator('input[name="part-phone"]')).toHaveCount(3);
  await expect(kit.locator('input[name="part-abo"]')).toHaveCount(0);
  // The one recorded before is there, so taking it out is one click.
  await expect(kit.locator('input[name="part-alt"][value="aggregation"]')).toBeChecked();

  // Keeping it is refused with the reason, and nothing is written.
  await page.locator('[data-act="assemble-save"]').click();
  await expect(page.locator("#toast")).toContainText("Altes Abo is a reference to another portal");
  expect(page.__sent).toEqual([]);

  // Taking it out saves.
  await kit.locator('input[name="part-alt"][value="none"]').check();
  await page.locator('[data-act="assemble-save"]').click();
  await expect.poll(() => page.__sent.length).toBe(1);
  expect(page.__sent[0].body.edges.some((e) => e.to === "alt")).toBe(false);
});

test("a reference has no kit of its own", async ({ page }) => {
  await expect(page.locator('[data-act="assemble"][data-id="paket"]')).toHaveCount(1);
  await expect(page.locator('[data-act="assemble"][data-id="abo"]')).toHaveCount(0);
});

test("the pairwise form refuses a reference with the reason and writes nothing", async ({ page }) => {
  await page.locator('.cat-tabs > [data-tab="relations"]').click();
  const form = page.locator("form.edge-new");
  await form.locator('select[name="from"]').selectOption("phone");
  await form.locator('select[name="kind"]').selectOption("requires");
  await form.locator('select[name="to"]').selectOption("abo");
  await form.locator('button[type="submit"]').click();

  await expect(page.locator("#toast")).toContainText(
    "Mobilabo is a reference to another portal and cannot be joined to Apple iPhone");
  await expect(page.locator("#toast")).toContainText("a reference stands alone");
  expect(page.__sent).toEqual([]);
});
