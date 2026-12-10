// End-to-end coverage for the info button beside every field that configures a Worker
// (api/web/fieldhelp.js): in the Modeler's Implement panel, for every Worker Type and
// every operation it offers, and in the Console's Worker dialog, for every Worker Type
// the Console can create.
//
// The button is the answer to "what goes in here?", so a field without one — or with
// one whose note is still English in the German Console — is the question left open.
// The Modeler half reuses the worker fields harness; the dialog half its own page,
// because app.js boots the whole Console on import and cannot be loaded here.
import { test, expect } from "@playwright/test";

// fieldNotes walks the form as it stands and returns, for every visible field, the text
// of its info note — or why it has none. A field is named by its control's id, so the
// same field can be compared across two languages.
async function fieldNotes(page, fieldSel) {
  return page.evaluate((sel) => {
    const out = {};
    document.querySelectorAll(sel).forEach((field) => {
      if (field.offsetParent === null) return; // hidden by the kind or operation
      const map = field.querySelector(":scope > .st-map");
      const id = field.getAttribute("for") || (map ? "map:" + map.dataset.field : field.textContent.trim().slice(0, 30));
      const btn = field.querySelector(":scope > span .field-info");
      if (!btn) { out[id] = { missing: "no info button" }; return; }
      const pop = document.getElementById(btn.getAttribute("aria-controls"));
      const link = pop.querySelector(".field-info-link");
      const text = pop.textContent.replace(link ? link.textContent : "", "").trim();
      out[id] = text ? { text } : { missing: "empty note" };
    });
    return out;
  }, fieldSel);
}

// compareLanguages states what a German reader is left without: a field with no note,
// and a note German shows in the same words as English, which is a note nobody
// translated.
function compareLanguages(de, en) {
  const problems = [];
  for (const [where, fields] of Object.entries(de)) {
    for (const [id, note] of Object.entries(fields)) {
      if (note.missing) problems.push(`${where} ${id}: ${note.missing}`);
      else if (en[where] && en[where][id] && en[where][id].text === note.text) {
        problems.push(`${where} ${id}: not translated: ${note.text.slice(0, 70)}`);
      }
    }
  }
  return problems;
}

// A Worker Type's fields in the Implement panel: the labelled inputs the catalog
// renders (their ids start f-st-) and its key/value maps.
const MODELER_FIELDS = "label.field[for^='f-st-'], div.field:has(> .st-map)";

test.describe("Modeler", () => {
  test.beforeEach(async ({ page }) => {
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    page.__errors = errors;
    await page.goto("/worker-fields-modeler-harness.html");
    await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
    await page.evaluate(() => window.__mount());
    await page.locator('[data-tab="implement"]').click();
  });

  test("the button opens the field's note and Escape closes it", async ({ page }) => {
    await page.evaluate(() => window.__select("Activity_plain"));
    await page.evaluate(() => document.querySelector(".stkind-row[data-kind='jira']").click());
    await page.locator(".pgroup-all[data-all='expand']").click();
    await page.locator("#f-st-operation").selectOption("search");

    const btn = page.locator("label[for='f-st-jql'] .field-info");
    const note = page.locator("label[for='f-st-jql'] .field-info-pop");
    await expect(note).toBeHidden();
    await btn.click();
    await expect(btn).toHaveAttribute("aria-expanded", "true");
    await expect(note).toBeVisible();
    await expect(note.locator(".field-info-link")).toHaveAttribute("href", /\/handbuch\.html#/);
    // The caption still names the field's own control, not the button inside it.
    await page.locator("label[for='f-st-jql'] > span").click({ position: { x: 2, y: 5 } });
    await expect(note).toBeHidden();
    await btn.click();
    await page.keyboard.press("Escape");
    await expect(note).toBeHidden();
    await expect(btn).toBeFocused();
    expect(page.__errors).toEqual([]);
  });


  test("every field of every Worker Type and operation has a German note", async ({ page }) => {
    test.setTimeout(480000);
    const walk = async (lang) => {
      await page.goto(`/worker-fields-modeler-harness.html?lang=${lang}`);
      await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
      await page.evaluate(() => window.__mount());
      await page.locator('[data-tab="implement"]').click();
      await page.evaluate(() => window.__select("Activity_plain"));
      const kinds = await page.locator(".stkind-row").evaluateAll((rows) => rows.map((r) => r.dataset.kind));
      expect(kinds.length).toBeGreaterThan(20);
      const notes = {};
      for (const kind of kinds) {
        await page.evaluate((k) => document.querySelector(`.stkind-row[data-kind='${k}']`).click(), kind);
        await page.locator(".pgroup-all[data-all='expand']").click();
        const op = page.locator("#f-st-operation");
        const ops = (await op.count()) ? await op.locator("option").evaluateAll((o) => o.map((x) => x.value)) : [""];
        for (const value of ops) {
          if (value) {
            await page.locator("#f-st-operation").selectOption(value);
            await page.locator(".pgroup-all[data-all='expand']").click();
          }
          notes[kind + (value ? "/" + value : "")] = await fieldNotes(page, MODELER_FIELDS);
        }
        // Away and back, so the picker offers every kind again.
        await page.evaluate(() => window.__select("Activity_account"));
        await page.evaluate(() => window.__select("Activity_plain"));
      }
      return notes;
    };
    const de = await walk("de");
    const en = await walk("en");
    expect([...new Set(compareLanguages(de, en))]).toEqual([]);
    expect(page.__errors).toEqual([]);
  });
});

test.describe("Console Worker dialog", () => {
  test.beforeEach(async ({ page }) => {
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    page.__errors = errors;
    await page.goto("/field-info-harness.html");
    await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
  });

  test("a Jira Worker's endpoint and credential say what goes in them", async ({ page }) => {
    await page.evaluate(() => window.__open("jira", ""));
    const endpoint = page.locator("label[for='conn-endpoint']");
    await endpoint.locator(".field-info").click();
    await expect(endpoint.locator(".field-info-pop")).toBeVisible();
    await expect(endpoint.locator(".field-info-pop")).toContainText("atlassian.net");
    // The open note may cover the next field; the keyboard reaches its button anyway.
    const cred = page.locator("label[for='conn-credref']");
    await cred.locator(".field-info").focus();
    await page.keyboard.press("Enter");
    await expect(cred.locator(".field-info-pop")).toContainText("apiToken");
    // Opening one note closes the other.
    await expect(endpoint.locator(".field-info-pop")).toBeHidden();
    await expect(cred.locator(".field-info-link")).toHaveAttribute("href", "/handbuch.html#runbook-jira");
    expect(page.__errors).toEqual([]);
  });

  test("every field of every Worker Type has a German note", async ({ page }) => {
    const walk = async (lang) => {
      await page.goto(`/field-info-harness.html?lang=${lang}`);
      await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
      const kinds = await page.evaluate(() => window.__kinds);
      expect(kinds.length).toBeGreaterThan(20);
      const notes = {};
      for (const [kind, provider] of kinds) {
        await page.evaluate(([k, p]) => window.__open(k, p), [kind, provider]);
        notes[kind + (provider ? "/" + provider : "")] = await fieldNotes(page, ".conn-modal .field");
        await page.evaluate(() => window.__close());
      }
      return notes;
    };
    const de = await walk("de");
    const en = await walk("en");
    expect(compareLanguages(de, en)).toEqual([]);
    expect(page.__errors).toEqual([]);
  });
});
