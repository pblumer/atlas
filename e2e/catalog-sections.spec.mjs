// The catalogue page in tabs (catalog-admin.js catalogTabs,
// ADR-draft-catalogue-page-in-tabs): one tab per step in the order a catalogue is
// filled, then, set apart, one for the catalogue's settings and maintenance with its
// topics as a second row of tabs. Each step's tab says what it holds. The tab open is
// part of the address: a click writes it, Back returns to the tab before, and what
// was typed in one tab is still there in the next. On a wide screen the explanation
// sits in a column beside the controls rather than above them.
import { test, expect } from "@playwright/test";

async function open(page, focus, tab) {
  await page.goto("/catalog-editor-harness.html");
  await page.waitForFunction(() => window.__ready === true);
  await page.evaluate(([f, t]) => window.__mount(f, t), [focus, tab]);
  await expect(page.locator(".cat-tabs [role=tab]").first()).toBeAttached();
}

const tab = (page, key) => page.locator(`.cat-tabs > [role=tab][data-tab="${key}"]`);
const subtab = (page, key) => page.locator(`.cat-subtabs > [role=tab][data-tab="${key}"]`);
const panel = (page, key) => page.locator(`section.cat-section[data-section="${key}"]`);
const group = (page) => page.locator('.cat-tabs > [role=tab][data-group="upkeep"]');

test("the steps are tabs in the order a catalogue is filled, the settings one more, set apart", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await open(page);
  const keys = await page.locator(".cat-tabs > [role=tab]:not([data-group])")
    .evaluateAll((as) => as.map((a) => a.dataset.tab));
  expect(keys).toEqual(["products", "content", "relations", "publish"]);
  await expect(group(page)).toHaveText(/Settings and maintenance|Einstellungen und Wartung/);
  // Set apart: the settings tab sits at the far end of the row.
  const last = await tab(page, "publish").boundingBox();
  const up = await group(page).boundingBox();
  expect(up.x).toBeGreaterThan(last.x + last.width + 40);

  // The first step is open; every tab says which step it is and what it holds.
  await expect(tab(page, "products")).toHaveAttribute("aria-selected", "true");
  await expect(panel(page, "products")).toBeVisible();
  await expect(panel(page, "publish")).toBeHidden();
  await expect(tab(page, "products").locator(".cat-sec-step")).toHaveText("1");
  await expect(tab(page, "products").locator(".cat-tab-sum")).toContainText("offered");
  await expect(page.locator(".cat-meta")).toBeHidden();

  // The settings hold their topics as a second row, in the page's order.
  await group(page).click();
  const topics = await page.locator(".cat-subtabs > [role=tab]").evaluateAll((as) => as.map((a) => a.dataset.tab));
  expect(topics.slice(0, 3)).toEqual(["settings", "appearance", "sharing"]);
  expect(topics).toContain("transfer");
  await expect(page.locator(".cat-meta")).toBeVisible();
  await expect(panel(page, "products")).toBeHidden();
});

test("a click writes the tab into the address, and Back returns to the tab before", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await open(page);
  await tab(page, "publish").click();
  await expect(panel(page, "publish")).toBeVisible();
  expect(await page.evaluate(() => location.hash)).toBe("#/catalog/c/c1/publish");

  await group(page).click();
  await subtab(page, "transfer").click();
  await expect(panel(page, "transfer")).toBeVisible();
  expect(await page.evaluate(() => location.hash)).toBe("#/catalog/c/c1/transfer");

  // The harness has no router, so Back changes only the address here; the router draws
  // the page again for it (the route test below). What it proves is one entry per tab.
  await page.goBack();
  expect(await page.evaluate(() => location.hash)).toBe("#/catalog/c/c1/settings");
  await page.goBack();
  expect(await page.evaluate(() => location.hash)).toBe("#/catalog/c/c1/publish");
});

test("the settings tab opens again on the topic last open in it", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await open(page);
  await group(page).click();
  await subtab(page, "transfer").click();
  await tab(page, "products").click();
  await group(page).click();
  await expect(subtab(page, "transfer")).toHaveAttribute("aria-selected", "true");
  await expect(panel(page, "transfer")).toBeVisible();
});

test("the page opens on the tab it is asked for, and on the first one for a tab it does not draw", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await open(page, "", "appearance");
  await expect(group(page)).toHaveAttribute("aria-selected", "true");
  await expect(subtab(page, "appearance")).toHaveAttribute("aria-selected", "true");
  await expect(panel(page, "appearance")).toBeVisible();

  await open(page, "", "nonsense");
  await expect(tab(page, "products")).toHaveAttribute("aria-selected", "true");
});

test("what was typed in one tab is still there in the next", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await open(page);
  await group(page).click();
  const rank = page.locator(".cat-meta input[name=rank]");
  await rank.fill("42");
  await tab(page, "products").click();
  await group(page).click();
  await expect(rank).toHaveValue("42");
});

test("a link in an explanation switches to the tab it names", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await open(page);
  await panel(page, "products").locator('a[data-tab="transfer"]').click();
  await expect(panel(page, "transfer")).toBeVisible();
  expect(await page.evaluate(() => location.hash)).toBe("#/catalog/c/c1/transfer");
});

test("the arrow keys move along a row of tabs", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await open(page);
  await tab(page, "products").focus();
  await page.keyboard.press("ArrowRight");
  await expect(tab(page, "content")).toBeFocused();
  await expect(panel(page, "content")).toBeVisible();
  await page.keyboard.press("ArrowLeft");
  await expect(panel(page, "products")).toBeVisible();
  // Only the selected tab is reached with the Tab key.
  await expect(tab(page, "products")).toHaveAttribute("tabindex", "0");
  await expect(tab(page, "content")).toHaveAttribute("tabindex", "-1");
});

test("on a wide screen the explanation is beside the controls, stacked above them on a narrow one", async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 900 });
  await open(page, "", "settings");
  const main = await panel(page, "settings").locator(".cat-sec-main").boundingBox();
  const about = await panel(page, "settings").locator(".cat-sec-about").boundingBox();
  expect(about.x).toBeGreaterThan(main.x + main.width - 1);
  expect(Math.abs(about.y - main.y)).toBeLessThan(4);

  await page.setViewportSize({ width: 800, height: 900 });
  const main2 = await panel(page, "settings").locator(".cat-sec-main").boundingBox();
  const about2 = await panel(page, "settings").locator(".cat-sec-about").boundingBox();
  expect(about2.y + about2.height).toBeLessThanOrEqual(main2.y + 1);
});

// Through the router: an address naming a tab opens the page on it, an address naming
// none is completed with the first, and Back after a click draws the tab before again.
test("the router opens the tab an address names, and Back returns to the tab before", async ({ page }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  const CATALOG = {
    id: "cat_1", revision: 1, rank: 1, languages: ["de"], texts: { de: "Verwaltung" },
    groups: ["grp_all"], items: [], edges: [],
  };
  await page.route("**/api/v1/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/auth/me")) return route.fulfill({ json: { authEnabled: false, user: null } });
    if (path.endsWith("/api/v1/catalogs/cat_1")) return route.fulfill({ json: CATALOG });
    return route.fulfill({ json: [] });
  });
  await page.setViewportSize({ width: 1600, height: 900 });

  await page.goto("/index.html#/catalog/c/cat_1/publish");
  await expect(panel(page, "publish")).toBeVisible({ timeout: 15000 });
  await expect(tab(page, "publish")).toHaveAttribute("aria-selected", "true");

  await tab(page, "relations").click();
  await expect(panel(page, "relations")).toBeVisible();
  expect(await page.evaluate(() => location.hash)).toBe("#/catalog/c/cat_1/relations");
  await page.goBack();
  await expect(tab(page, "publish")).toHaveAttribute("aria-selected", "true");
  await expect(panel(page, "publish")).toBeVisible();

  await page.goto("/index.html#/catalog/c/cat_1");
  await expect(panel(page, "products")).toBeVisible({ timeout: 15000 });
  await expect.poll(() => page.evaluate(() => location.hash)).toBe("#/catalog/c/cat_1/products");
  expect(errors).toEqual([]);
});
