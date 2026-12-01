// e2e for giving back one of two positions of a product in "My services"
// (api/web/shop.js entryActions, renderServicesList).
//
// What was reported (2026-12-01): somebody holding two Power Platform environments,
// both answered «Developer» on the first field of their order form, saw "1×", two
// rows of events that read the same, and only one X that gave back "the product".
// Every position is a hold of its own now (ADR-draft-entitlement-per-position):
// the count is two, each row says which order it is, each can be given back on its
// own, and the row's X — which would have to pick one — is not offered.
//
// It loads the REAL shop.html with only the network replaced.
import { test, expect } from "@playwright/test";

function installShop() {
  const FORM = {
    type: "default", schemaVersion: 4, id: "env-form",
    components: [{ type: "select", key: "kind", label: "Type",
      values: [{ value: "dev", label: "Developer" }] }],
  };
  const env = {
    id: "pp-env", homeCatalog: "cat_p", state: "active", icon: "server",
    texts: { de: "Power Platform Environment", en: "Power Platform Environment" },
    category: "PowerPlatform", categoryTexts: { de: "Power Platform", en: "Power Platform" },
    approval: { kind: "none" }, provisionProcess: "p", deprovisionProcess: "d", multipleAllowed: true,
  };
  const RELEASE = { id: "rel_p", catalogId: "cat_p", items: [env], waves: [["pp-env"]], withoutApproval: ["pp-env"] };
  const catalogue = { id: "cat_p", rank: 1, languages: ["de", "en"], texts: { de: "Katalog", en: "Catalogue" },
    items: ["pp-env"], theme: { layout: "tiles" } };
  const line = () => ({
    itemId: "pp-env", status: "done", approval: { kind: "none" }, configForm: "env-form",
    config: { kind: "dev" },
    actions: [{ key: "deprovision", message: "env.deprovision", effect: "deprovision", triggers: ["customer"] }],
  });
  window.__returned = [];
  const ROUTES = {
    "/api/v1/auth/me": { user: { id: "usr_1", username: "anja", displayName: "Anja", roles: [] } },
    "/api/v1/shop/catalog": catalogue,
    "/api/v1/shop/catalogs": [catalogue],
    "/api/v1/catalogs/cat_p/releases": [RELEASE],
    "/api/v1/orders": [
      { id: "ord_2", recipient: "usr_1", orderer: "usr_1", createdAt: 2e18, releaseId: "rel_p", lines: [line()] },
      { id: "ord_1", recipient: "usr_1", orderer: "usr_1", createdAt: 1e18, releaseId: "rel_p", lines: [line()] },
    ],
    "/api/v1/shop/tasks": { tasks: [], orders: [], truncated: false },
    "/api/v1/inventory": { items: [
      { itemId: "pp-env", since: 2e18, origin: "ordered", orderId: "ord_2" },
      { itemId: "pp-env", since: 1e18, origin: "ordered", orderId: "ord_1" },
    ] },
    "/api/v1/shop/favourites": { itemIds: [] },
    "/api/v1/shop/reports": { team: 0, organisations: [] },
    "/api/v1/principals": [{ id: "usr_1", name: "Anja" }],
    "/api/v1/forms/env-form": { id: "env-form", schema: FORM },
  };
  window.fetch = (input, init) => {
    const path = String(input).replace(/^https?:\/\/[^/]+/, "").split("?")[0];
    if (init && init.method === "POST" && /\/return$/.test(path)) {
      window.__returned.push(path);
      return Promise.resolve(new Response("{}", { status: 200, headers: { "content-type": "application/json" } }));
    }
    const body = Object.prototype.hasOwnProperty.call(ROUTES, path) ? ROUTES[path] : null;
    return Promise.resolve(new Response(body === null ? "not in this fixture" : JSON.stringify(body), {
      status: body === null ? 404 : 200, headers: { "content-type": "application/json" },
    }));
  };
}

test("two positions of one product count as two and are given back one at a time", async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("dialog", (d) => d.accept());
  await page.addInitScript(installShop);
  await page.goto("/shop.html");
  await page.getByRole("button", { name: "My services", exact: true }).click();

  const row = page.locator(".svc-entry", { hasText: "Power Platform Environment" });
  await expect(row.locator(".svc-qty")).toHaveText("2×");
  // The row's X would have to choose between the two, so it is not there.
  await expect(row.locator(".svc-act button.sq:not(.info)")).toHaveCount(0);

  await row.locator(".svc-open").click();
  const rows = row.locator(".svc-actions .svc-action-row");
  await expect(rows).toHaveCount(2);
  // Both answered «Developer»: the order is what tells them apart.
  await expect(rows.nth(0)).toContainText("“Developer” · ord_2:", { timeout: 10000 });
  await expect(rows.nth(1)).toContainText("“Developer” · ord_1:");

  await rows.nth(1).getByRole("button", { name: "Return" }).click();
  await expect.poll(() => page.evaluate(() => window.__returned)).toEqual(["/api/v1/orders/ord_1/lines/pp-env/return"]);
  expect(errors).toEqual([]);
});
