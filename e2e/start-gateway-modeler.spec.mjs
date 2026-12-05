// End-to-end coverage for the event-based gateway that starts the process, in the
// Modeler (api/web/editor.js, ADR-0576; BPMN 2.0.2 clause
// 10.6.6). A gateway without an incoming flow at the process level may be marked as the
// process's start; the catch events behind it are then start events. The panel has to
// let the author set the mark, say what the events behind it have become, and the badge
// has to stay on the forms a deploy refuses — and off the one it accepts.
//
// The same gateway may wait for every message instead of one event (eventGatewayType
// Parallel, ADR-draft-parallel-start-gateway; clauses 10.6.6 and
// 13.4.4): the panel offers that on a gateway that starts the process and says on the
// message behind it what it has become.
//
// The harness model: GW has no incoming flow and leads to a message catch (M) and a
// timer catch (T). S → GW2 → M2 is a gateway inside the flow. GW3 → M3 is a second
// gateway without an incoming flow.
import { test, expect } from "@playwright/test";

test.beforeEach(async ({ page }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.__errors = errors;
  await page.goto("/start-gateway-modeler-harness.html");
  await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
  await page.evaluate(() => window.__mount());
  await expect(page.locator("#p-body")).toBeVisible();
});

const body = (page) => page.locator("#p-body");
const box = (page) => page.locator("#f-ebg-instantiate");

// open selects an element on the Implement tab and expands every collapsed group, so
// the assertions read the whole panel.
async function open(page, id) {
  await page.locator('[data-tab="implement"]').click();
  await page.evaluate((el) => window.__select(el), id);
  await expect(page.locator("#f-id")).toHaveValue(id);
  const heads = page.locator("#p-body .pgroup.collapsed > .pgroup-head");
  for (let n = await heads.count(); n > 0; n = await heads.count()) await heads.first().click();
}

const gatewayXML = async (page, id) => {
  const xml = await page.evaluate(() => window.__xml());
  const m = new RegExp(`<bpmn:eventBasedGateway id="${id}"[^>]*>`).exec(xml);
  return m ? m[0] : "";
};

// badges returns the ids of the elements that carry the "atlas does not run this" badge.
const badges = (page) =>
  page.evaluate(() =>
    [...document.querySelectorAll(".djs-overlay .unsup-badge")]
      .map((b) => b.closest("[data-container-id]").getAttribute("data-container-id"))
      .sort());

test("a gateway without an incoming flow offers to start the process; one inside the flow does not", async ({ page }) => {
  await open(page, "GW");
  await expect(box(page)).toBeVisible();
  await expect(box(page)).not.toBeChecked();
  await expect(body(page)).toContainText("verzögerte Wahl");

  await open(page, "GW2");
  await expect(box(page)).toHaveCount(0);
  expect(page.__errors).toEqual([]);
});

test("the setting writes instantiate, and the gateway says what it now does", async ({ page }) => {
  await open(page, "GW");
  await box(page).check();
  expect(await gatewayXML(page, "GW")).toContain('instantiate="true"');
  await expect(box(page)).toBeChecked();
  await expect(body(page)).toContainText("startet den Prozess");
  await expect(body(page)).not.toContainText("verzögerte Wahl");
  // The form a deploy accepts carries no badge.
  await expect.poll(() => badges(page)).toEqual([]);

  await box(page).uncheck();
  expect(await gatewayXML(page, "GW")).not.toContain("instantiate");
  await expect(body(page)).toContainText("verzögerte Wahl");
  expect(page.__errors).toEqual([]);
});

test("the events behind a starting gateway read as starts: message by name, timer with a cycle", async ({ page }) => {
  // Before the mark they are catches: a timer catch fires once and offers no cycle.
  await open(page, "T");
  await expect(page.locator('#f-timerkind option[value="cycle"]')).toHaveCount(0);
  await open(page, "M");
  await expect(body(page)).not.toContainText("startet den Prozess");

  await page.evaluate(() => window.__mark("GW", true));
  await open(page, "T");
  await expect(page.locator('#f-timerkind option[value="cycle"]')).toHaveCount(1);
  await expect(body(page)).toContainText("startet den Prozess");
  await open(page, "M");
  await expect(body(page)).toContainText("erzeugt eine neue Instanz");

  // A catch behind the gateway inside the flow stays a catch.
  await open(page, "M2");
  await expect(body(page)).not.toContainText("startet den Prozess");
  expect(page.__errors).toEqual([]);
});

test("a marked gateway with an incoming flow is badged, and the panel lets the mark be taken off", async ({ page }) => {
  await page.evaluate(() => window.__mark("GW2", true));
  await expect.poll(() => badges(page)).toEqual(["GW2"]);
  await open(page, "GW2");
  await expect(box(page)).toBeChecked();
  // Taking the mark off a gateway that cannot start the process also takes the
  // setting away: there is nothing left to offer.
  await box(page).click();
  await expect(box(page)).toHaveCount(0);
  expect(await gatewayXML(page, "GW2")).not.toContain("instantiate");
  await expect.poll(() => badges(page)).toEqual([]);
  expect(page.__errors).toEqual([]);
});

test("two starting gateways are both badged: a process has one", async ({ page }) => {
  await page.evaluate(() => { window.__mark("GW", true); window.__mark("GW3", true); });
  await expect.poll(() => badges(page)).toEqual(["GW", "GW3"]);
  // With two, neither starts the process, so the events behind them stay catches.
  await open(page, "M");
  await expect(body(page)).not.toContainText("startet den Prozess");

  await page.evaluate(() => window.__mark("GW3", false));
  await expect.poll(() => badges(page)).toEqual([]);
  expect(page.__errors).toEqual([]);
});

const every = (page) => page.locator("#f-ebg-parallel");

test("a starting gateway offers to wait for every message; the setting writes the Parallel type", async ({ page }) => {
  // Not on offer before the gateway starts the process.
  await open(page, "GW");
  await expect(every(page)).toHaveCount(0);

  await box(page).check();
  await expect(every(page)).toBeVisible();
  await expect(every(page)).not.toBeChecked();
  await every(page).check();
  const xml = await gatewayXML(page, "GW");
  expect(xml).toContain('instantiate="true"');
  expect(xml).toContain('eventGatewayType="Parallel"');
  await expect(every(page)).toBeChecked();
  await expect(body(page)).toContainText("wartet auf jede Nachricht");
  // The form a deploy accepts carries no badge.
  await expect.poll(() => badges(page)).toEqual([]);

  // The message behind it says what it has become, and that it needs its key.
  await open(page, "M");
  await expect(body(page)).toContainText("erste ihrer Konversation");
  await expect(body(page)).toContainText("Korrelationsschlüssel");

  // Taken off again, the gateway is the exclusive start and the type is not written.
  await open(page, "GW");
  await every(page).uncheck();
  expect(await gatewayXML(page, "GW")).not.toContain("eventGatewayType");
  await expect(body(page)).not.toContainText("wartet auf jede Nachricht");
  await open(page, "M");
  await expect(body(page)).toContainText("erzeugt eine neue Instanz");
  expect(page.__errors).toEqual([]);
});

test("the Parallel type on a gateway that does not start the process is badged and can be taken off", async ({ page }) => {
  await page.evaluate(() => window.__type("GW2", "Parallel"));
  await expect.poll(() => badges(page)).toEqual(["GW2"]);
  await open(page, "GW2");
  await expect(every(page)).toBeChecked();
  // Taking it off a gateway inside the flow also takes the setting away.
  await every(page).click();
  await expect(every(page)).toHaveCount(0);
  expect(await gatewayXML(page, "GW2")).not.toContain("eventGatewayType");
  await expect.poll(() => badges(page)).toEqual([]);
  expect(page.__errors).toEqual([]);
});
