// End-to-end coverage for the condition and the default of a sequence flow that leaves
// an activity, in the Modeler panel (api/web/editor.js, ADR-0574). The engine routes
// such flows like an inclusive split when the activity completes: every flow without a
// condition and every flow whose condition holds gets a token, the default flow only
// when no other does. The panel has to let the author write what the engine reads, so
// the assertions are about the exported XML, and about the text that tells the author
// which of the three rules (exclusive, inclusive, activity) applies to this flow.
//
// The harness model: A has three outgoing flows (a_b plain, a_c conditional, a_d its
// default); B has one plain flow (b_e); C has one flow that carries a condition (c_e);
// X is an exclusive and O an inclusive gateway.
import { test, expect } from "@playwright/test";

test.beforeEach(async ({ page }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.__errors = errors;
  await page.goto("/activity-flow-modeler-harness.html");
  await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
  await page.evaluate(() => window.__mount());
  await expect(page.locator("#p-body")).toBeVisible();
});

const group = (page) => page.locator('.pgroup[data-group="Condition (FEEL)"]');

// open selects a flow on the Implement tab and, when the flow has a condition group,
// expands it (the group starts collapsed).
async function open(page, id) {
  await page.locator('[data-tab="implement"]').click();
  await page.evaluate((el) => window.__select(el), id);
  await expect(page.locator("#f-id")).toHaveValue(id);
  if ((await group(page).count()) && !(await group(page).locator("p.muted").first().isVisible())) {
    await group(page).locator("> .pgroup-head").click();
  }
}

// setCond types a condition and commits it (the panel saves on change).
async function setCond(page, text) {
  await page.locator("#f-cond").fill(text);
  await page.locator("#f-cond").blur();
}

// flowXML returns the exported XML of one sequence flow. A flow without children is
// written self-closing, so both forms are matched.
async function flowXML(page, id) {
  const xml = await page.evaluate(() => window.__xml());
  const m = new RegExp(`<bpmn:sequenceFlow id="${id}"(?:[^>]*/>|[\\s\\S]*?</bpmn:sequenceFlow>)`).exec(xml);
  return m ? m[0] : "";
}

// startMarker reports whether the flow's line carries a marker at its source end: the
// mini-diamond of a conditional flow or the slash of a default flow.
async function startMarker(page, id) {
  return page.evaluate((el) => {
    const path = document.querySelector(`.djs-connection[data-element-id="${el}"] .djs-visual > path`);
    return /url\(/.test(getComputedStyle(path).markerStart || "");
  }, id);
}

test("a flow leaving an activity with several outgoing flows takes a condition", async ({ page }) => {
  await open(page, "a_b");
  await expect(page.locator("#f-cond")).toHaveValue("");
  await expect(group(page)).toContainText("wenn die Aktivität abschliesst");
  expect(await startMarker(page, "a_b")).toBe(false);

  await setCond(page, "betrag <= 100");
  const xml = await flowXML(page, "a_b");
  expect(xml).toContain("<bpmn:conditionExpression");
  expect(xml).toContain("= betrag &lt;= 100</bpmn:conditionExpression>");
  // The flow's label mirrors the condition while the author has set none of their own.
  expect(await page.evaluate(() => window.__name("a_b"))).toBe("betrag <= 100");
  // The canvas marks the flow as conditional (the mini-diamond at the activity).
  expect(await startMarker(page, "a_b")).toBe(true);
  expect(page.__errors).toEqual([]);
});

test("a condition the model carries is shown, and clearing it removes the expression", async ({ page }) => {
  await open(page, "a_c");
  await expect(page.locator("#f-cond")).toHaveValue("betrag > 100");
  expect(await startMarker(page, "a_c")).toBe(true);

  await setCond(page, "");
  const xml = await flowXML(page, "a_c");
  expect(xml).not.toContain("conditionExpression");
  expect(await startMarker(page, "a_c")).toBe(false);
  // A still has other outgoing flows, so the field stays on offer.
  await open(page, "a_c");
  await expect(page.locator("#f-cond")).toHaveValue("");
  expect(page.__errors).toEqual([]);
});

test("the only outgoing flow of an activity offers no condition", async ({ page }) => {
  await open(page, "b_e");
  await expect(group(page)).toHaveCount(0);
  await expect(page.locator("#f-cond")).toHaveCount(0);
  // Neither does a flow that leaves an event.
  await open(page, "s_a");
  await expect(group(page)).toHaveCount(0);
  expect(page.__errors).toEqual([]);
});

test("a lone flow that already carries a condition can be read and cleared", async ({ page }) => {
  // Another tool can write this shape. The engine evaluates it, so the panel must not
  // hide it; once cleared, the flow is a plain one and the field goes.
  await open(page, "c_e");
  await expect(page.locator("#f-cond")).toHaveValue("geklaert");
  await expect(group(page)).toContainText("mindestens einen weiteren ausgehenden Fluss");

  await setCond(page, "");
  expect(await flowXML(page, "c_e")).not.toContain("conditionExpression");
  await open(page, "c_e");
  await expect(group(page)).toHaveCount(0);
  expect(page.__errors).toEqual([]);
});

test("an activity's default flow shows what it is and takes no condition", async ({ page }) => {
  await open(page, "a_d");
  await expect(page.locator("#f-cond")).toHaveCount(0);
  await expect(group(page)).toContainText("Standardfluss der Aktivität");
  expect(await startMarker(page, "a_d")).toBe(true);
  expect(page.__errors).toEqual([]);
});

test("the replace menu makes a flow the activity's default, and the panel follows", async ({ page }) => {
  // The panel has no control of its own for the default: as for a gateway, the
  // wrench menu on the flow sets it. What the panel owes the author is to follow.
  await open(page, "a_b");
  await expect(page.locator("#f-cond")).toBeVisible();
  await page.locator('.djs-context-pad .entry[data-action="replace"]').first().click();
  await page.locator('.djs-popup .entry[data-id="replace-with-default-flow"]').click();

  const xml = await page.evaluate(() => window.__xml());
  expect(xml).toMatch(/<bpmn:userTask id="A"[^>]* default="a_b"/);
  await open(page, "a_b");
  await expect(page.locator("#f-cond")).toHaveCount(0);
  await expect(group(page)).toContainText("Standardfluss der Aktivität");
  // The flow that was the default is an ordinary one again and takes a condition.
  await open(page, "a_d");
  await expect(page.locator("#f-cond")).toBeVisible();
  expect(page.__errors).toEqual([]);
});

test("a second outgoing flow brings the condition field to the first", async ({ page }) => {
  await open(page, "b_e");
  await expect(group(page)).toHaveCount(0);
  await page.evaluate(() => {
    const m = window.__atlasModeler;
    const r = m.get("elementRegistry");
    m.get("modeling").connect(r.get("B"), r.get("C"));
  });
  await open(page, "b_e");
  await expect(page.locator("#f-cond")).toBeVisible();
  expect(page.__errors).toEqual([]);
});

test("gateway flows keep their own rule: exclusive, inclusive", async ({ page }) => {
  await open(page, "x_o");
  await expect(page.locator("#f-cond")).toBeVisible();
  await expect(group(page)).toContainText("der erste Zweig");

  await open(page, "o_e");
  await expect(page.locator("#f-cond")).toBeVisible();
  await expect(group(page)).toContainText("jeder Zweig, dessen Bedingung zutrifft");
  await expect(group(page)).not.toContainText("der erste Zweig");
  expect(page.__errors).toEqual([]);
});

test("the Design tab points to Implement only for a flow that carries a condition", async ({ page }) => {
  const body = page.locator("#p-body");
  await page.locator('[data-tab="design"]').click();

  await page.evaluate(() => window.__select("a_c"));
  await expect(page.locator("#f-id")).toHaveValue("a_c");
  await expect(body).toContainText("FEEL-Bedingung gesetzt");

  // A plain flow leaving an activity says nothing: most such flows never get a condition.
  await page.evaluate(() => window.__select("a_b"));
  await expect(page.locator("#f-id")).toHaveValue("a_b");
  await expect(body).not.toContainText("FEEL-Bedingung");

  // A gateway branch is told either way, as before.
  await page.evaluate(() => window.__select("x_o"));
  await expect(page.locator("#f-id")).toHaveValue("x_o");
  await expect(body).toContainText("FEEL-Bedingung");
  expect(page.__errors).toEqual([]);
});
