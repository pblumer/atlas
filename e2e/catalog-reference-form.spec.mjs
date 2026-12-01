// The product editor while the kind is a reference (ADR-0569 § 6;
// api/web/catalog-admin.js showReference, clearOrderFields, referenceNeeds).
//
// A reference is never ordered, so the fields that say how an order is priced,
// approved and fulfilled are hidden while the kind is one, and the list of what
// publishing needs asks for an address instead of two processes. What has to hold
// besides: hiding clears nothing — a kind chosen by mistake and chosen back finds the
// product as it was — and a value an order field still holds is named, with a button
// that empties it, because publishing refuses it on a reference.
import { test, expect } from "@playwright/test";

const open = async (page) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.__errors = errors;
  await page.setViewportSize({ width: 1600, height: 900 });
  await page.goto("/catalog-editor-harness.html");
  await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
  await page.evaluate(() => window.__mount());
  await page.waitForSelector(".product-list tbody tr");
  // p6: an ordinary product with a provisioning process and nothing else.
  await page.click('.product-list tbody tr:nth-child(6) button[data-act="edit"]');
  await expect(page.locator(".product-editor input[name=id]")).toHaveValue("p6");
};

const form = (page) => page.locator(".product-editor .product-form");

test.afterEach(async ({ page }) => {
  expect(page.__errors, "no uncaught page errors").toEqual([]);
});

test("choosing a reference hides the order fields and keeps the rest", async ({ page }) => {
  await open(page);
  const f = form(page);
  await expect(f.locator('details[data-sec="fulfil"]')).toBeVisible();

  await f.locator('select[name="kind"]').selectOption("reference");
  await expect(f.locator('details[data-sec="fulfil"]')).toBeHidden();
  for (const name of ["price", "slName", "multipleAllowed", "akind", "configForm"]) {
    await expect(f.locator(`[name="${name}"]`), name).toBeHidden();
  }
  // What a reference does have stays: its state, its window, its picture, its address.
  for (const name of ["state", "orderableFrom", "picture", "ref-url"]) {
    await expect(f.locator(`[name="${name}"]`), name).toBeVisible();
  }

  // Publishing asks for an address, not for two processes.
  const needs = f.locator(".publish-needs");
  await expect(needs).toContainText("an https address for the portal it leads to");
  await expect(needs).not.toContainText("a process that provisions it");

  // And back: nothing was cleared by hiding it.
  await f.locator('select[name="kind"]').selectOption("");
  await expect(f.locator('details[data-sec="fulfil"]')).toBeVisible();
  await expect(f.locator('select[name="provisionProcess"]')).toHaveValue("proc_demo_6");
});

test("an order field still filled is named, and cleared only on request", async ({ page }) => {
  await open(page);
  const f = form(page);
  await f.locator('input[name="price"]').fill("CHF 30.–");
  await f.locator('select[name="kind"]').selectOption("reference");

  const note = f.locator(".reference-leftovers");
  await expect(note).toBeVisible();
  await expect(note).toContainText("Provisioned by");
  await expect(note).toContainText("Cost");
  await expect(f.locator(".publish-needs")).toContainText("no order field left from an earlier kind");

  await note.locator("button[data-clear-order-fields]").click();
  await expect(note).toBeHidden();
  await expect(f.locator('input[name="price"]')).toHaveValue("");
  await expect(f.locator('select[name="provisionProcess"]')).toHaveValue("");

  await f.locator('input[name="ref-url"]').fill("https://portal.example.org/");
  // p6 is active already, so with an address and no leftovers nothing is missing.
  await expect(f.locator(".publish-needs li.missing")).toHaveCount(0);
  await expect(f.locator(".publish-needs")).toContainText("Everything this product needs to be published is filled in.");
});
