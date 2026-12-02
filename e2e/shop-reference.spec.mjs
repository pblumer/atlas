// e2e for a reference (ADR-0569): an entry obtained in another portal, which the
// shop lists where a person looks and opens instead of putting in a basket
// (api/web/shop.js isReference, referenceTarget, referenceLink, referenceMark).
//
// What has to hold, in both layouts: the row or tile says it leads to another
// portal and to which host; there is no basket control for it; the way there is a
// link that opens a new window without an opener or a referrer; and an address the
// shop may not open — anything but https — is never put into an href.
import { test, expect } from "@playwright/test";

function installShop(layout) {
  const work = { category: "Kommunikation", categoryTexts: { de: "Kommunikation", en: "Communication" },
    productGroup: "Telefonie", productGroupTexts: { de: "Telefonie", en: "Telephony" } };
  const RELEASE = {
    id: "rel_r", catalogId: "cat_r",
    items: [
      Object.assign({
        id: "iphone", homeCatalog: "cat_r", state: "active", texts: { de: "Apple iPhone", en: "Apple iPhone" },
        approval: { kind: "none" }, provisionProcess: "p", deprovisionProcess: "d",
      }, work),
      Object.assign({
        id: "abo", homeCatalog: "cat_r", state: "active", kind: "reference",
        texts: { de: "Mobilabo", en: "Mobile subscription" },
        descriptions: { de: "Abos bestellt man im Portal des Anbieters.", en: "Subscriptions are ordered in the provider's portal." },
        approval: { kind: "none" },
        reference: { url: "https://portal.example.org/abo", urls: { en: "https://portal.example.org/en/abo" } },
      }, work),
      Object.assign({
        id: "kaputt", homeCatalog: "cat_r", state: "active", kind: "reference",
        texts: { de: "Kaputter Verweis", en: "Broken reference" }, approval: { kind: "none" },
        reference: { url: "javascript:alert(1)" },
      }, work),
    ],
    waves: [["iphone"]], withoutApproval: ["iphone"],
  };
  const catalogue = { id: "cat_r", rank: 1, languages: ["de", "en"], texts: { de: "Katalog", en: "Catalogue" },
    items: ["iphone", "abo", "kaputt"], theme: layout ? { layout } : {} };
  const ROUTES = {
    "/api/v1/auth/me": { user: { id: "usr_1", username: "anja", displayName: "Anja", roles: [] } },
    "/api/v1/shop/catalog": catalogue,
    "/api/v1/shop/catalogs": [catalogue],
    "/api/v1/catalogs/cat_r/releases": [RELEASE],
    "/api/v1/orders": [],
    "/api/v1/shop/tasks": { tasks: [], orders: [], truncated: false },
    "/api/v1/inventory": { items: [] },
    "/api/v1/shop/favourites": { itemIds: [] },
    "/api/v1/principals": [{ id: "usr_1", name: "Anja" }],
  };
  window.fetch = (input) => {
    const path = String(input).replace(/^https?:\/\/[^/]+/, "").split("?")[0];
    const body = Object.prototype.hasOwnProperty.call(ROUTES, path) ? ROUTES[path] : null;
    return Promise.resolve(new Response(body === null ? "not in this fixture" : JSON.stringify(body), {
      status: body === null ? 404 : 200, headers: { "content-type": "application/json" },
    }));
  };
}

async function openShop(page, layout) {
  await page.setViewportSize({ width: 1280, height: 900 });
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page._errors = errors;
  await page.addInitScript(installShop, layout);
  await page.goto("/shop.html");
}

test.afterEach(async ({ page }) => {
  expect(page._errors, "no uncaught page errors").toEqual([]);
});

test("in the cascade a reference is marked and opened, never put in the basket", async ({ page }) => {
  await openShop(page, "");
  const row = page.locator(".cell", { hasText: "Mobile subscription" });
  await expect(row).toBeVisible();
  await expect(row.locator(".ref-mark")).toHaveText("External portal · portal.example.org");

  // The way there is a link, in the language the page is read in, into a new
  // window that cannot reach back.
  const link = row.locator("a.ref-open");
  await expect(link).toHaveAttribute("href", "https://portal.example.org/en/abo");
  await expect(link).toHaveAttribute("target", "_blank");
  await expect(link).toHaveAttribute("rel", "noopener noreferrer");
  await expect(row.locator("[data-icon=cart]")).toHaveCount(0);

  // The orderable product beside it keeps its basket control.
  await expect(page.locator(".cell", { hasText: "Apple iPhone" }).locator("[data-icon=cart]")).toHaveCount(1);
});

test("in the cascade a reference's name opens the portal in a new tab", async ({ page, context }) => {
  await openShop(page, "");
  const name = page.locator(".cell", { hasText: "Mobile subscription" }).locator("a.ref-label");
  await expect(name).toHaveText("Mobile subscription");
  await expect(name).toHaveAttribute("href", "https://portal.example.org/en/abo");
  await expect(name).toHaveAttribute("target", "_blank");
  await expect(name).toHaveAttribute("rel", "noopener noreferrer");

  await context.route("https://portal.example.org/**", (route) => route.fulfill({ body: "portal" }));
  const [tab] = await Promise.all([context.waitForEvent("page"), name.click()]);
  await tab.waitForLoadState();
  expect(tab.url()).toBe("https://portal.example.org/en/abo");
  // The cascade stays as it was: the name did not open a column.
  await expect(page.locator("button.label.on", { hasText: "Mobile subscription" })).toHaveCount(0);

  // An orderable product's name still opens its column.
  await expect(page.locator(".cell", { hasText: "Apple iPhone" }).locator("button.label")).toHaveCount(1);
  // And a reference the shop may not open keeps a name that is no link.
  await expect(page.locator(".cell", { hasText: "Broken reference" }).locator("a.ref-label")).toHaveCount(0);
});

test("a search hit for a reference is the link to its portal", async ({ page }) => {
  await openShop(page, "");
  await page.locator("#find").fill("subscription");
  const hit = page.locator(".cascade .cell", { hasText: "Mobile subscription" }).locator("a.ref-label");
  await expect(hit).toHaveAttribute("href", "https://portal.example.org/en/abo");
  await expect(hit).toHaveAttribute("target", "_blank");
});

test("an address the shop may not open is never put into an href", async ({ page }) => {
  await openShop(page, "");
  const row = page.locator(".cell", { hasText: "Broken reference" });
  await expect(row).toBeVisible();
  await expect(row.locator("a")).toHaveCount(0);
  await expect(row.locator("[data-icon=cart]")).toHaveCount(0);
  // Said once, by the row's mark, and not again by a control that leads nowhere.
  await expect(row.getByText("External portal")).toHaveCount(1);
});

test("the info panel of a reference says where it leads and nothing about ordering", async ({ page }) => {
  await openShop(page, "");
  await page.locator(".cell", { hasText: "Mobile subscription" }).locator("button.info").click();
  const dialog = page.locator(".info-dialog");
  await expect(dialog).toContainText("Subscriptions are ordered in the provider's portal.");
  await expect(dialog).toContainText("Obtained in another portal and not ordered here.");
  await expect(dialog).not.toContainText("Approval");
  await expect(dialog.locator("a.ref-button")).toHaveAttribute("href", "https://portal.example.org/en/abo");
  await expect(dialog.locator("a.ref-button .ref-host")).toHaveText("portal.example.org");
});

test("a reference's tile is the link: a click opens the portal in a new tab", async ({ page, context }) => {
  await openShop(page, "tiles");
  const tile = page.locator("a.tile", { hasText: "Mobile subscription" });
  await expect(tile.locator(".tile-kind")).toHaveText("External portal");
  await expect(tile.locator(".tile-parts")).toHaveText("portal.example.org ↗");
  await expect(tile).toHaveAttribute("href", "https://portal.example.org/en/abo");
  await expect(tile).toHaveAttribute("target", "_blank");
  await expect(tile).toHaveAttribute("rel", "noopener noreferrer");
  await expect(tile).toHaveAttribute("aria-label", /Mobile subscription: Go to portal \(portal\.example\.org\), opens in a new tab/);

  // The click opens a new tab and leaves the shop where it was: no product page.
  // The portal itself is not fetched — the test only needs the tab to open.
  await context.route("https://portal.example.org/**", (route) => route.fulfill({ body: "portal" }));
  const [tab] = await Promise.all([context.waitForEvent("page"), tile.click()]);
  await tab.waitForLoadState();
  expect(tab.url()).toBe("https://portal.example.org/en/abo");
  await expect(page.locator(".product-page")).toHaveCount(0);
  await expect(page.locator("a.tile", { hasText: "Mobile subscription" })).toBeVisible();
});

test("a reference whose address the shop may not open keeps its page, with no link", async ({ page }) => {
  await openShop(page, "tiles");
  await expect(page.locator("a.tile", { hasText: "Broken reference" })).toHaveCount(0);
  const tile = page.locator("button.tile", { hasText: "Broken reference" });
  await expect(tile.locator(".tile-kind")).toHaveText("External portal");
  await tile.click();
  await expect(page.locator(".product-page h2")).toHaveText("Broken reference");
  await expect(page.locator(".product-page a.ref-button")).toHaveCount(0);
  await expect(page.locator(".product-page")).not.toContainText("Approval");
  // With an empty basket there is nothing for the row's button to do: it does not
  // put a reference in.
  await expect(page.locator(".actions button.primary")).toBeDisabled();
});
