import { test, expect } from "@playwright/test";

// Environment values on Operations → Environment values (ADR-0582).
// The Console speaks German by default. What matters on screen: the values and what each conditional start last decided are
// readable, an operator can set and remove a value and learns what it started, and a
// user without the operator role is told why there is no form.

const listing = {
  values: [
    { name: "stock", value: 12, setBy: "u1", setByName: "Ops Desk", setAt: 1765000000000 },
  ],
  starts: [
    {
      processId: "restock", processName: "Restock", version: 2, definitionKey: 7,
      elementId: "LowStock", condition: "environment.stock < 20", reads: ["stock"],
      active: true, met: true, decided: true, lastInstanceKey: 4242,
    },
    {
      processId: "cooling", processName: "Cooling", version: 1, definitionKey: 9,
      elementId: "Hot", condition: "environment.temperature > 30", reads: ["temperature"],
      active: true, met: false, decided: false,
    },
  ],
};

function installMock(page, { roles = ["operator"], onPut, onDelete } = {}) {
  page.route("**/api/v1/**", async (route) => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path.endsWith("/auth/me")) {
      return route.fulfill({ json: { authEnabled: true, user: { username: "ops", roles } } });
    }
    if (path === "/api/v1/environment/values") return route.fulfill({ json: listing });
    if (path.startsWith("/api/v1/environment/values/") && request.method() === "PUT") {
      const name = decodeURIComponent(path.split("/").pop());
      onPut?.(name, JSON.parse(request.postData() || "{}"));
      return route.fulfill({
        json: { name, changed: true, started: [{ processId: "cooling", elementId: "Hot", definitionKey: 9, instanceKey: 5151 }] },
      });
    }
    if (path.startsWith("/api/v1/environment/values/") && request.method() === "DELETE") {
      const name = decodeURIComponent(path.split("/").pop());
      onDelete?.(name);
      return route.fulfill({ json: { name, changed: true, started: [] } });
    }
    if (path === "/api/v1/node") return route.fulfill({ json: { id: "n1", features: [] } });
    if (path === "/api/v1/info") return route.fulfill({ json: { product: "Atlas", version: "0.1.0" } });
    if (path === "/api/v1/stats") {
      return route.fulfill({ json: { activeProcessInstances: 0, activeElementInstances: 0 } });
    }
    if (path === "/api/v1/server/constants") return route.fulfill({ json: { constants: [], required: [] } });
    return route.fulfill({ json: [] });
  });
}

test("lists the values and what each conditional start last decided", async ({ page }) => {
  installMock(page);
  await page.goto("/index.html#/operations/environment");

  const card = page.locator("#environment-values-card");
  await expect(card).toBeVisible();
  await expect(card.locator("#ev-table")).toContainText("environment.stock");
  await expect(card.locator("#ev-table")).toContainText("12");
  await expect(card.locator("#ev-table")).toContainText("Ops Desk");

  const starts = card.locator("#ev-starts");
  await expect(starts).toContainText("environment.stock < 20");
  await expect(starts.locator("tr", { hasText: "Restock" }).locator(".pill.ok")).toHaveText("erfüllt");
  await expect(starts.locator("tr", { hasText: "Restock" }).locator('a[href="#/operations/i/4242"]')).toBeVisible();
  await expect(starts.locator("tr", { hasText: "Cooling" })).toContainText("nicht ausgewertet");
});

test("an operator sets a value typed as JSON and learns what it started", async ({ page }) => {
  const puts = [];
  installMock(page, { onPut: (name, body) => puts.push({ name, body }) });
  await page.goto("/index.html#/operations/environment");

  await page.locator("#ev-name").fill("temperature");
  await page.locator("#ev-value").fill("31.5");
  await page.locator("#ev-form button[type=submit]").click();
  await expect(page.locator("#toast")).toContainText("1 Instanz gestartet");

  await page.locator("#ev-name").fill("mode");
  await page.locator("#ev-value").fill("eco");
  await page.locator("#ev-form button[type=submit]").click();

  // A number stays a number; a plain word, which is not JSON, is sent as text.
  await expect.poll(() => puts.length).toBe(2);
  expect(puts).toEqual([
    { name: "temperature", body: { value: 31.5 } },
    { name: "mode", body: { value: "eco" } },
  ]);
});

test("an operator removes a value", async ({ page }) => {
  const deletes = [];
  installMock(page, { onDelete: (name) => deletes.push(name) });
  await page.goto("/index.html#/operations/environment");

  await page.locator('#ev-table tr[data-env="stock"] .ev-del').click();
  await expect.poll(() => deletes).toEqual(["stock"]);
});

// Setting a value can start instances, so the server keeps it to operators; a user
// without the role sees the values and the reason, not a form that comes back 403.
test("a user without the operator role sees no form", async ({ page }) => {
  installMock(page, { roles: ["user"] });
  await page.goto("/index.html#/operations/environment");

  const card = page.locator("#environment-values-card");
  await expect(card.locator("#ev-table")).toContainText("environment.stock");
  await expect(card.locator("#ev-form")).toHaveCount(0);
  await expect(card.locator(".ev-del")).toHaveCount(0);
  await expect(card).toContainText("nur ein Operator");
});

// The page is the operator's, as the routes behind it are: an operator who is not an
// administrator reaches it from Operations → Diagnostics, and Admin → Engine no longer
// carries it.
test("an operator reaches the page from Operations", async ({ page }) => {
  installMock(page, { roles: ["operator"] });
  await page.goto("/index.html#/operations");

  await page.locator("#topnav .topnav-group-btn", { hasText: "Diagnostics" }).click();
  await page.locator('#topnav .topnav-group .dropdown-menu a[href="#/operations/environment"]').click();
  await expect(page).toHaveURL(/#\/operations\/environment$/);
  await expect(page.locator("#environment-values-card #ev-form")).toBeVisible();
});

test("a user without the operator role is not offered the page", async ({ page }) => {
  installMock(page, { roles: ["user"] });
  await page.goto("/index.html#/operations");
  // The same address the operator finds the entry on in the test above.
  await expect(page.locator('a[href="#/operations/environment"]')).toHaveCount(0);
});

test("Admin → Engine no longer carries the environment values", async ({ page }) => {
  installMock(page, { roles: ["admin"] });
  await page.goto("/index.html#/console/engine");
  await expect(page.locator("#server-constants-card")).toBeVisible();
  await expect(page.locator("#environment-values-card")).toHaveCount(0);
});
