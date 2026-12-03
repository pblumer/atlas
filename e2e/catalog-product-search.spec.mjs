// Finding a product from the list of catalogues (api/web/catalog-admin.js
// catalogOffers, productFilterText, wireProductSearch; api/web/table.js dt-apply).
//
// The list said how many products a catalogue offers and nothing about which, so
// somebody looking for a product had to open catalogues until they found it. The
// Products column's own filter (ADR-0286) now searches the products — every name in
// every language, and the id — and a row it keeps names the products that matched,
// each leading to the product: #/catalog/c/<catalogue>/p/<product> opens the catalogue
// with that product's editor open (catalog-admin.js focusProduct).
import { test, expect } from "@playwright/test";

const open = async (page) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.__errors = errors;
  await page.setViewportSize({ width: 1600, height: 900 });
  await page.goto("/catalog-editor-harness.html");
  await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
  await page.evaluate(async () => {
    // Two catalogues over the harness's products: the first offers all of them, the
    // second three — one of them an id no product defines, as a product whose home
    // somebody else maintains reads to this maintainer. The second speaks English
    // only, so a product found by its German name there has to say so.
    window.__catalogs = [
      { id: "c1", texts: { de: "Katalog" }, languages: ["de", "en"], rank: 1, groups: [],
        items: Array.from({ length: 23 }, (_, i) => `p${i + 2}`).concat(["2027-benutzeraccount-intern"]) },
      { id: "c2", texts: { en: "Extern" }, languages: ["en"], rank: 2, groups: [],
        items: ["p3", "p4", "foreign-laptop"] },
    ];
    await window.__mountList();
    // app.js enhances every list after the route renders; the harness does it here.
    const { enhanceTable } = await import("/table.js");
    enhanceTable(document.querySelector("table.cat-list"));
  });
  await page.waitForSelector("table.cat-list .dt-filter-row");
};

const productFilter = (page) => page.locator("table.cat-list .dt-filter-row th").nth(3).locator("input");
const row = (page, id) => page.locator(`table.cat-list tbody tr[data-cat="${id}"]`);

test.afterEach(async ({ page }) => {
  expect(page.__errors, "no uncaught page errors").toEqual([]);
});

test("the page says where a product is searched", async ({ page }) => {
  await open(page);
  await expect(page.locator(".cat-prod-search-hint")).toContainText("Products");
});

test("a product's name keeps the catalogues offering it and names it in each", async ({ page }) => {
  await open(page);
  await productFilter(page).fill("Produkt 3");
  await expect(row(page, "c1")).toBeVisible();
  await expect(row(page, "c2")).toBeVisible();
  await expect(row(page, "c1").locator(".cat-prod-hits li")).toHaveCount(1);
  await expect(row(page, "c1").locator(".cat-prod-hits")).toContainText("Produkt 3");
  // c2 shows its products in English; the German name that matched is said beside it.
  await expect(row(page, "c2").locator(".cat-prod-hits li")).toHaveText(/Product 3\s*\(Produkt 3\)\s*p3/);
  // Each match leads to the product itself, in the catalogue that offers it.
  await expect(row(page, "c2").locator(".cat-prod-hits a")).toHaveAttribute("href", "#/catalog/c/c2/p/p3");
});

test("a product only one catalogue offers leaves that one alone", async ({ page }) => {
  await open(page);
  await productFilter(page).fill("benutzerkonto");
  await expect(row(page, "c1")).toBeVisible();
  await expect(row(page, "c2")).toBeHidden();
  await expect(row(page, "c1").locator(".cat-prod-hits")).toContainText("2027-benutzeraccount-intern");
});

test("a product the maintainer cannot read is still found by its id", async ({ page }) => {
  await open(page);
  await productFilter(page).fill("laptop");
  await expect(row(page, "c1")).toBeHidden();
  await expect(row(page, "c2").locator(".cat-prod-hits li")).toHaveCount(1);
  await expect(row(page, "c2").locator(".cat-prod-hits")).toContainText("foreign-laptop");
});

test("a short term names a few matches and counts the rest", async ({ page }) => {
  await open(page);
  // Every product of c1 but the account is "Produkt n": 23 matches, 8 named.
  await productFilter(page).fill("produkt");
  await expect(row(page, "c1").locator(".cat-prod-hits li")).toHaveCount(8);
  // The console speaks German unless told otherwise; either language counts the same.
  await expect(row(page, "c1").locator(".cat-prod-hits")).toContainText(/\+15 (weitere|more)/);
});

test("emptying the box takes the matches away, whichever way it is emptied", async ({ page }) => {
  await open(page);
  const box = productFilter(page);
  await box.fill("Produkt 4");
  await expect(row(page, "c1").locator(".cat-prod-hits")).toBeVisible();
  // The cross fires no input event; the matches must go all the same.
  await page.locator("table.cat-list .dt-filter-row th").nth(3).locator(".dt-filter-clear").click();
  await expect(row(page, "c1").locator(".cat-prod-hits")).toBeHidden();
  await expect(row(page, "c2").locator(".cat-prod-hits")).toBeHidden();
  await box.fill("Produkt 4");
  await box.press("Escape");
  await expect(row(page, "c1").locator(".cat-prod-hits")).toBeHidden();
});

test("a filter on another column names no products", async ({ page }) => {
  await open(page);
  await page.locator("table.cat-list .dt-filter-row th").nth(0).locator("input").fill("Extern");
  await expect(row(page, "c1")).toBeHidden();
  await expect(row(page, "c2").locator(".cat-prod-hits")).toBeHidden();
});

test("the count still sorts as a number", async ({ page }) => {
  await open(page);
  const products = page.locator("table.cat-list thead tr").first().locator("th").nth(3);
  // Ascending first. As text "24" would sort before "3"; as a number 3 comes first.
  await products.click();
  await expect(page.locator("table.cat-list tbody tr").first()).toHaveAttribute("data-cat", "c2");
  await products.click();
  await expect(page.locator("table.cat-list tbody tr").first()).toHaveAttribute("data-cat", "c1");
});

// ---------- Where a match leads ----------

const openProduct = async (page, focus, before) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.__errors = errors;
  await page.setViewportSize({ width: 1600, height: 900 });
  await page.goto("/catalog-editor-harness.html");
  await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
  if (before) await page.evaluate(before);
  await page.evaluate((f) => window.__mount(f), focus);
  await page.waitForSelector(".product-list tbody tr");
};

test("the product an address names opens with its editor, in a section that was folded", async ({ page }) => {
  // Folded by this browser earlier: the address has to open it all the same.
  await openProduct(page, "p13", () => localStorage.setItem("atlas.sec.console/products", "0"));
  const section = page.locator('section[data-section="products"]');
  await expect(section).not.toHaveAttribute("data-folded", /.*/);
  const editRow = page.locator(".product-list tr.product-edit-row");
  await expect(editRow.locator(".product-editor")).toBeVisible();
  // The editor sits under the product's own row, and is that product's.
  await expect(page.locator(".product-list tr.editing")).toContainText("p13");
  await expect(editRow.locator('input[name="id"]')).toHaveValue("p13");
  await expect(page.locator(".product-list tr.editing")).toBeInViewport();
  // The address is the catalogue's again, so redrawing after a save does not reopen it.
  expect(await page.evaluate(() => location.hash)).toBe("#/catalog/c/c1");
});

test("a product offered but defined nowhere readable is marked rather than opened", async ({ page }) => {
  await openProduct(page, "p5", () => { window.__patchItems = (items) => items.filter((i) => i.id !== "p5"); });
  await expect(page.locator(".product-list tr.product-focus")).toContainText("p5");
  await expect(page.locator(".product-list tr.product-edit-row")).toHaveCount(0);
});

test("a product the catalogue no longer offers is said, and nothing is opened", async ({ page }) => {
  await openProduct(page, "gone");
  await expect.poll(() => page.evaluate(() => window.__toasts.map((x) => x.msg).join("|"))).toContain("gone");
  await expect(page.locator(".product-list tr.product-edit-row")).toHaveCount(0);
});
