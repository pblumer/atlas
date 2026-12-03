// The share of references on the catalogue screen (ADR-0569 § Consequences;
// api/web/catalog-admin.js referenceShare, referenceShareText, productRow).
//
// Nothing refuses a catalogue made mostly of references, and nothing should: what
// belongs in it is the owner's call. What the screen owes them is that the drift is
// visible — a catalogue that slowly turns into a list of links says so in the line
// the products tab shows, and each reference is marked in the list
// with the host it leads to instead of a process it does not have.
import { test, expect } from "@playwright/test";

// The line the products tab carries under its title.
const SUM = '.cat-tabs > [data-tab="products"] .cat-tab-sum';

const open = async (page, references) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.__errors = errors;
  await page.setViewportSize({ width: 1600, height: 900 });
  await page.goto("/catalog-editor-harness.html");
  await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
  await page.evaluate((ids) => {
    window.__patchItems = (items) => items.map((i) => (ids.includes(i.id)
      ? { ...i, kind: "reference", provisionProcess: "", reference: { url: `https://portal.example.org/${i.id}` } }
      : i));
  }, references);
  await page.evaluate(() => window.__mount());
  await page.waitForSelector(".product-list tbody tr");
};

test.afterEach(async ({ page }) => {
  expect(page.__errors, "no uncaught page errors").toEqual([]);
});

test("the products section says how many of its products are references", async ({ page }) => {
  // Six of the harness's twenty-four products: a quarter.
  await open(page, ["p2", "p3", "p5", "p7", "p11", "p13"]);
  const section = page.locator('section[data-section="products"]');
  await expect(page.locator(SUM)).toContainText("6 references to other portals (25 %)");
  await expect(section.locator("[data-reference-share]")).toContainText("6 references to other portals (25 %)");

  // Each is marked in the list, with where it leads in place of a process.
  const row = page.locator(".product-list tbody tr.reference-row").filter({ hasText: "p5" });
  await expect(row.locator(".pill", { hasText: "Reference" })).toBeVisible();
  await expect(row).toContainText("leads to portal.example.org");
  await expect(page.locator(".product-list tbody tr.reference-row")).toHaveCount(6);
});

test("a catalogue without references says nothing about them", async ({ page }) => {
  await open(page, []);
  const section = page.locator('section[data-section="products"]');
  await expect(page.locator(SUM)).not.toContainText("reference");
  await expect(section.locator("[data-reference-share]")).toHaveCount(0);
  await expect(page.locator(".product-list tbody tr.reference-row")).toHaveCount(0);
});

test("one reference is said in the singular", async ({ page }) => {
  await open(page, ["p2"]);
  await expect(page.locator(SUM))
    .toContainText("1 reference to other portals (4 %)");
});
