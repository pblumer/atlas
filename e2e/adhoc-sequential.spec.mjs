// End-to-end coverage for the order of a sequential ad-hoc subprocess
// (ADR-draft-sequential-adhoc-subprocess).
//
// A sequential ad-hoc subprocess starts its entry activities one after the other, in
// the order the file states them. A diagram does not show that order: the file lists
// elements as they were drawn. So the Modeler writes each turn onto its activity as a
// number and lets the author change it, and the instance view uses the same numbers to
// say how far an instance has come. These tests check the three things an author relies
// on: that the number is the order the deploy will read (asserted against the exported
// XML), that changing a position moves the element in that XML, and that the instance
// view tells done, running, pending and skipped apart.
import { test, expect } from "@playwright/test";

// badge is the number drawn on one element: the overlay container bpmn-js keeps per
// element, and the badge inside it.
const badge = (page, id) => page.locator(`.djs-overlays[data-container-id="${id}"] .adhoc-order`);

async function ready(page) {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.__errors = errors;
  await page.goto("/adhoc-sequential-harness.html");
  await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
}

// The ids of the container's children in the order the exported XML states them.
async function documentOrder(page) {
  const xml = await page.evaluate(() => window.__xml());
  const inner = /<bpmn:adHocSubProcess id="chapter"[\s\S]*?<\/bpmn:adHocSubProcess>/.exec(xml)[0];
  return [...inner.matchAll(/<bpmn:userTask id="(\w+)"/g)].map((m) => m[1]);
}

async function containerXML(page) {
  const xml = await page.evaluate(() => window.__xml());
  return /<bpmn:adHocSubProcess id="chapter"[^>]*>/.exec(xml)[0];
}

test.describe("in the Modeler", () => {
  test.beforeEach(async ({ page }) => {
    await ready(page);
    await page.evaluate(() => window.__mount());
    await page.locator('[data-tab="implement"]').click();
    await expect(page.locator("#p-body")).toBeVisible();
  });

  async function makeSequential(page) {
    await page.evaluate(() => window.__select("chapter"));
    const head = page.locator('.pgroup[data-group*="Ad-hoc subprocess" i] > .pgroup-head').first();
    if (await head.evaluate((el) => el.closest(".pgroup").classList.contains("collapsed"))) await head.click();
    await page.locator("#f-adhocmode").selectOption("sequential");
  }

  test("a parallel ad-hoc subprocess carries no numbers", async ({ page }) => {
    await page.evaluate(() => window.__select("chapter"));
    await expect(page.locator("#f-adhocmode")).toHaveValue("all");
    await expect(page.locator(".adhoc-order")).toHaveCount(0);
    await page.evaluate(() => window.__select("research"));
    await expect(page.locator("#f-adhocturn")).toHaveCount(0);
    expect(page.__errors).toEqual([]);
  });

  test("one after the other writes the ordering and numbers the entry activities in file order", async ({ page }) => {
    await makeSequential(page);
    expect(await containerXML(page)).toContain('ordering="Sequential"');

    // The file states refs, research, write; the diagram draws research first. The
    // numbers follow the file, because that is what the engine reads.
    await expect(badge(page, "refs")).toHaveText("1");
    await expect(badge(page, "research")).toHaveText("2");
    await expect(badge(page, "write")).toHaveText("3");
    // A sequence flow leads to edit: it is part of write's turn and has none of its own.
    await expect(badge(page, "edit")).toHaveCount(0);

    // The panel says the same order as a list, and what the ordering means.
    await expect(page.locator("#adhoc-order-list li")).toHaveText(["Quellen nachtragen", "Recherchieren", "Schreiben"]);
    await expect(page.locator("#p-body")).toContainText("eine nach der anderen");
    // "Cancel the rest or let it finish" has nothing to mean where one activity runs.
    await expect(page.locator("#f-adhoccancel")).toHaveCount(0);

    // And back: the attribute goes, and so do the numbers.
    await page.locator("#f-adhocmode").selectOption("all");
    expect(await containerXML(page)).not.toContain("ordering");
    await expect(page.locator(".adhoc-order")).toHaveCount(0);
    await expect(page.locator("#f-adhoccancel")).toHaveCount(1);
    expect(page.__errors).toEqual([]);
  });

  test("a position moves the activity in the file, and undo puts it back", async ({ page }) => {
    await makeSequential(page);
    expect(await documentOrder(page)).toEqual(["refs", "research", "write", "edit"]);

    await page.evaluate(() => window.__select("research"));
    await expect(page.locator("#f-adhocturn")).toHaveValue("1"); // the second of three
    await expect(page.locator("#f-adhocturn option")).toHaveCount(3);
    await page.locator("#f-adhocturn").selectOption("0");

    await expect(badge(page, "research")).toHaveText("1");
    await expect(badge(page, "refs")).toHaveText("2");
    await expect(badge(page, "write")).toHaveText("3");
    await expect(page.locator("#f-adhocturn")).toHaveValue("0");
    // Only the entry activities changed places; edit stays where it was written.
    expect(await documentOrder(page)).toEqual(["research", "refs", "write", "edit"]);

    // To the end: refs after write.
    await page.evaluate(() => window.__select("refs"));
    await page.locator("#f-adhocturn").selectOption("2");
    await expect(badge(page, "refs")).toHaveText("3");
    await expect(badge(page, "write")).toHaveText("2");
    expect(await documentOrder(page)).toEqual(["research", "write", "refs", "edit"]);

    // Each move is one step of the undo history.
    await page.evaluate(() => window.__undo());
    await expect(badge(page, "refs")).toHaveText("2");
    expect(await documentOrder(page)).toEqual(["research", "refs", "write", "edit"]);
    expect(page.__errors).toEqual([]);
  });

  test("an activity a flow leads to has no position, and drawing a flow to one takes its number", async ({ page }) => {
    await makeSequential(page);
    await page.evaluate(() => window.__select("edit"));
    await expect(page.locator("#f-adhocturn")).toHaveCount(0);

    // research → refs: refs is now reached by a flow, so it runs in research's turn.
    await page.evaluate(() => window.__connect("research", "refs"));
    await expect(badge(page, "refs")).toHaveCount(0);
    await expect(badge(page, "research")).toHaveText("1");
    await expect(badge(page, "write")).toHaveText("2");
    expect(page.__errors).toEqual([]);
  });
});

test.describe("in the instance view", () => {
  test("a running instance shows which turn is done, which runs and which is still to start", async ({ page }) => {
    await ready(page);
    await page.evaluate(() => window.__mountReplay("running"));
    await expect(badge(page, "refs")).toHaveAttribute("data-state", "done");
    await expect(badge(page, "research")).toHaveAttribute("data-state", "running");
    await expect(badge(page, "write")).toHaveAttribute("data-state", "pending");
    await expect(badge(page, "refs")).toHaveText("1");
    await expect(badge(page, "research")).toHaveAttribute("title", /ist jetzt an der Reihe/);
    await expect(badge(page, "edit")).toHaveCount(0);
    expect(page.__errors).toEqual([]);
  });

  test("an instance whose subprocess ended early shows the turns that never started", async ({ page }) => {
    await ready(page);
    await page.evaluate(() => window.__mountReplay("ended"));
    await expect(badge(page, "refs")).toHaveAttribute("data-state", "done");
    await expect(badge(page, "research")).toHaveAttribute("data-state", "done");
    await expect(badge(page, "write")).toHaveAttribute("data-state", "skipped");
    expect(page.__errors).toEqual([]);
  });

  test("an instance that has not reached the subprocess shows the order and no state", async ({ page }) => {
    await ready(page);
    await page.evaluate(() => window.__mountReplay("early"));
    await expect(badge(page, "refs")).toHaveText("1");
    await expect(badge(page, "write")).toHaveText("3");
    await expect(page.locator(".adhoc-order[data-state]")).toHaveCount(0);
    expect(page.__errors).toEqual([]);
  });
});
