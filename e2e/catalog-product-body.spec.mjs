// e2e for what the Console's product form actually posts
// (api/web/catalog-admin.js, productBody and variantLines).
//
// The gap these pin: the form rendered eight of a product's fields and the portal
// read twelve. There was no control for the orderable shapes, the search terms, the
// eligible groups or the ceiling on how long a right may last — so a portal that
// blocks an order until a shape is chosen, a search that reads the keywords, an
// order refused for an ineligible recipient and a right that expires were all
// driven by data no maintainer could see, let alone change. They were settable only
// over REST or MCP.
//
// A save is a full replace, which makes this two properties and not one: a control
// that is rendered must be able to CLEAR its field, and a field that is not
// rendered must survive the save UNTOUCHED. The form used to get the second half
// right by never writing any of them.
import { test, expect } from "@playwright/test";

test.beforeEach(async ({ page }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("/catalog-product-body-harness.html");
  await page.waitForFunction(() => window.__ready === true);
  page._errors = errors;
});

test.afterEach(async ({ page }) => {
  expect(page._errors, "no uncaught page errors").toEqual([]);
});

const build = (page, values, stored, langs) =>
  page.evaluate(([v, s, l]) => { window.set(v); return window.build(s, l); },
    [values, stored, langs]);

test("the four controls the form did not have reach the body", async ({ page }) => {
  const body = await build(page, {
    "t-de": "Notebook",
    keywords: "Laptop, mobiles Gerät , M365",
    "var-0-id": "klein", "var-0-de": "13 Zoll",
    "var-1-id": "gross", "var-1-de": "15 Zoll",
    eligible: ["grp_dev"],
    maxDays: "90",
    state: "active",
  });
  expect(body.keywords, "trimmed, and the empty term dropped")
    .toEqual(["Laptop", "mobiles Gerät", "M365"]);
  expect(body.variants).toEqual([
    { id: "klein", texts: { de: "13 Zoll" } },
    { id: "gross", texts: { de: "15 Zoll" } },
  ]);
  expect(body.eligible).toEqual(["grp_dev"]);
  expect(body.maxDays).toBe(90);
});

test("a control that is rendered can empty its field", async ({ page }) => {
  // What the product carries before the save. Every one of the four is set, and the
  // form is submitted with all four controls empty.
  const stored = {
    keywords: ["Laptop"],
    variants: [{ id: "klein", texts: { de: "13 Zoll" } }],
    eligible: ["grp_dev", "grp_ops"],
    maxDays: 90,
  };
  const body = await build(page, {
    "t-de": "Notebook", keywords: "", "var-0-id": "", "var-1-id": "", eligible: [], maxDays: "",
  }, stored);
  expect(body.keywords).toEqual([]);
  expect(body.variants).toEqual([]);
  expect(body.eligible).toEqual([]);
  // Zero is a statement here and not an absence: the right does not end. It is the
  // ordinary case, which is why an empty field reads as it and not as NaN.
  expect(body.maxDays).toBe(0);
});

test("the fields the form does not render survive the save", async ({ page }) => {
  // The seed-and-overlay rule the body is built on, and the reason a save cannot be
  // assembled from the controls alone. The orderable window used to be the example
  // here, excused because nothing enforced it; it is enforced at placement now and
  // has a control, so what is left is the bookkeeping a person never types.
  const stored = {
    createdAt: 1700000000000000000,
    revision: 7,
    updatedAt: 1700000000000000001,
  };
  const body = await build(page, { "t-de": "Notebook" }, stored);
  expect(body.createdAt, "a replace would reset the creation date to today")
    .toBe(stored.createdAt);
  expect(body.revision, "the precondition that turns a colleague's edit into a refusal")
    .toBe(7);
  expect(body.updatedAt).toBe(stored.updatedAt);
});

test("a bound product's binding is left out of the body", async ({ page }) => {
  // The binding is the server's and a save that leaves it out keeps it. Sent back,
  // it is sent back wrong: its copy times are Unix nanoseconds, which a JavaScript
  // number cannot hold, so the body claimed a binding a few hundred nanoseconds off
  // and the server refused every save of a bound product as a conflict — shown to
  // the maintainer as somebody else having changed it.
  const stored = {
    revision: 3,
    descriptions: { de: "Aus dem Wiki" },
    keywords: ["wiki"],
    contentSource: {
      source: "wiki", primary: "de",
      pages: { de: { ref: "it_de", version: 4, fetchedAt: 1793875220367684543 } },
    },
  };
  await build(page, { "t-de": "Notebook" }, stored);
  // Read off what would be posted, after JSON.stringify, which is what fetch sends.
  const posted = JSON.parse(await page.locator("#out").textContent());
  expect(Object.keys(posted), "the binding is not echoed").not.toContain("contentSource");
  expect(posted.descriptions, "the supplied fields still go back as stored")
    .toEqual(stored.descriptions);
  expect(posted.keywords).toEqual(stored.keywords);
  expect(posted.revision).toBe(3);
});

test("a shape keeps the name it carries in a language this catalogue does not declare",
  async ({ page }) => {
    // The rule the product's own texts follow, one level down. A product is shared
    // between catalogues; this form renders one box per language THIS catalogue
    // declares, and a name in a language it does not declare belongs to a catalogue
    // that does. Rebuilding the variants from the textarea alone would delete it.
    const stored = { variants: [{ id: "gross", texts: { de: "15 Zoll", fr: "15 pouces" } }] };
    const body = await build(page, { "var-0-id": "gross", "var-0-de": "15 Zoll" },
      stored, ["de"]);
    expect(body.variants).toEqual([
      { id: "gross", texts: { de: "15 Zoll", fr: "15 pouces" } },
    ]);
  });

test("a name removed from a declared language is removed from the shape", async ({ page }) => {
  // The other direction of the same rule: emptying what is rendered clears it, or a
  // name could be added and never taken away.
  const stored = { variants: [{ id: "gross", texts: { de: "15 Zoll", en: "15 inch" } }] };
  const body = await build(page,
    { "var-0-id": "gross", "var-0-de": "15 Zoll", "var-0-en": "" }, stored, ["de", "en"]);
  expect(body.variants).toEqual([{ id: "gross", texts: { de: "15 Zoll" } }]);
});

test("the shapes round-trip through the grid", async ({ page }) => {
  // Drawn, read back, and drawn again: the property that makes editing one row
  // safe. A round trip that lost a name would lose it on the save of an unrelated
  // field, which is the failure nobody notices until an order shows an id where a
  // name belongs.
  for (const langs of [["de"], ["de", "en"]]) {
    const variants = langs.length === 1
      ? [{ id: "klein", texts: { de: "13 Zoll" } }, { id: "gross", texts: { de: "15 Zoll" } }]
      : [{ id: "klein", texts: { de: "13 Zoll", en: "13 inch" } },
        { id: "gross", texts: { de: "15 Zoll", en: "15 inch" } }];

    const grid = await page.evaluate(([v, l]) => window.shapeGrid(v, l, 0), [variants, langs]);
    // Every name is in the markup, on the row carrying its own id — which is what
    // the grid has to get right and what a values-only helper could not show.
    for (const v of variants) {
      expect(grid, `the id ${v.id} is drawn`).toContain(`value="${v.id}"`);
      for (const l of langs) {
        expect(grid, `${v.id} in ${l}`).toContain(`value="${v.texts[l]}"`);
      }
    }

    const filled = {};
    variants.forEach((v, n) => {
      filled[`var-${n}-id`] = v.id;
      for (const l of langs) filled[`var-${n}-${l}`] = v.texts[l];
    });
    const body = await build(page, filled, { variants }, langs);
    expect(body.variants, `round trip for ${langs.join("+")}`).toEqual(variants);

    const again = await page.evaluate(([v, l]) => window.shapeGrid(v, l, 0), [body.variants, langs]);
    expect(again, `drawing is stable for ${langs.join("+")}`).toBe(grid);
  }
});

test("a shape with an id and no name is kept rather than swallowed", async ({ page }) => {
  // The rule parseTargets follows for a line with no colon: a shape this form
  // swallowed would be one somebody believes they entered. The portal falls back
  // to the id, so the omission is visible instead of silent.
  const body = await build(page, { "var-0-id": "gross", "var-1-id": "klein" });
  expect(body.variants).toEqual([
    { id: "gross", texts: {} },
    { id: "klein", texts: {} },
  ]);
});

test("a row with no id is not a shape", async ({ page }) => {
  // How one is removed, and why the blank rows at the bottom of the grid cost
  // nothing. A name typed beside an empty id is not half a shape — there is
  // nothing to file it under, and the portal would show a row with no identity.
  const body = await build(page,
    { "var-0-id": "gross", "var-0-de": "15 Zoll", "var-1-id": "", "var-1-de": "13 Zoll" },
    { variants: [{ id: "gross", texts: { de: "15 Zoll" } }] });
  expect(body.variants).toEqual([{ id: "gross", texts: { de: "15 Zoll" } }]);
});

test("a row appended after the form was drawn is read like any other",
  async ({ page }) => {
    // The grid is drawn with two blank rows and grows by a button, so the rows a
    // save reads are not the rows the form started with. Read by counting instead
    // of by name, an appended row would be dropped — silently, on the press that
    // was meant to add it.
    await page.evaluate(() => {
      const form = document.getElementById("f");
      for (const [n, name] of [["9", "id"], ["9", "de"]]) {
        const el = document.createElement("input");
        el.name = `var-${n}-${name}`;
        form.appendChild(el);
      }
    });
    const body = await build(page,
      { "var-0-id": "gross", "var-0-de": "15 Zoll", "var-9-id": "klein", "var-9-de": "13 Zoll" },
      {}, ["de"]);
    expect(body.variants).toEqual([
      { id: "gross", texts: { de: "15 Zoll" } },
      { id: "klein", texts: { de: "13 Zoll" } },
    ]);
  });

test("the ceiling reads a whole number of days and nothing else", async ({ page }) => {
  for (const [typed, want] of [["90", 90], ["", 0], ["0", 0], ["90.6", 90], ["-5", 0]]) {
    const body = await build(page, { maxDays: typed });
    expect(body.maxDays, `maxDays from ${JSON.stringify(typed)}`).toBe(want);
    expect(Number.isInteger(body.maxDays), "always a whole number").toBe(true);
  }
});

test("the eligibility picker and the id field it degrades to are both read",
  async ({ page }) => {
    const picked = await build(page, { eligible: ["grp_dev", "grp_ops"] });
    expect(picked.eligible).toEqual(["grp_dev", "grp_ops"]);

    // No directory: the real form falls back to a comma-separated id field, because a
    // picker with no options and no explanation reads as "there are no groups" — an
    // answer to a question it never asked.
    await page.evaluate(() => window.degrade());
    const typed = await build(page, { "eligible-raw": " grp_dev , , grp_ops " });
    expect(typed.eligible, "trimmed, and the empty entry dropped")
      .toEqual(["grp_dev", "grp_ops"]);
  });

test("the two headings and the price still reach the body", async ({ page }) => {
  // The fields the form already had, kept under test because the body they are
  // assembled in was moved out of the submit handler to be testable at all.
  const body = await build(page, {
    "t-de": "Notebook", "cat-de": " Arbeitsplatz ", "grp-de": " Mobile Geräte ",
    price: " CHF 1'200.– ", multipleAllowed: true, state: "active",
    akind: "role", "aref-role": "grp_it",
  });
  expect(body.category).toBe("Arbeitsplatz");
  expect(body.productGroup).toBe("Mobile Geräte");
  expect(body.price).toBe("CHF 1'200.–");
  expect(body.multipleAllowed).toBe(true);
  expect(body.state).toBe("active");
  expect(body.approval).toEqual({ kind: "role", ref: "grp_it" });
});

test("an approval process of the installation's own survives a save", async ({ page }) => {
  // A kind outside the four built-in ones names an approval process directly
  // (order.Line.ApprovalProcess). The select used to know only the four, so it
  // showed "No approval" for such a product and every save — of the price, of a
  // binding — stored kind "none" and dropped the approver. The order then went
  // through unapproved, and nothing said so.
  const body = await build(page, {
    "t-de": "Funktionsaccount", akind: "genehmigung_ohne_mail", "aref-process": " IntMgr ",
    "aref-fixed": "someone", "aref-role": "grp_it",
  });
  expect(body.approval, "the kind and its approver, and not a built-in field's leftover")
    .toEqual({ kind: "genehmigung_ohne_mail", ref: "IntMgr" });
});

// The orderable window, whose boundary is the part that would go wrong quietly.
//
// The record keeps nanoseconds and the form asks for days, so the form decides
// what time of day each end means. Get the end wrong and a product whose window
// runs "until the 31st" closes when the 30th ends — a day early, every time, and
// nothing about it looks like a defect.

test("the window is stored as nanoseconds, and the last day is included whole",
  async ({ page }) => {
    const body = await build(page, {
      orderableFrom: "2026-10-01", orderableUntil: "2026-10-31",
    });
    expect(body.lifecycle.from).toBe(Date.parse("2026-10-01T00:00:00Z") * 1e6);
    // The end of the last day, not its start: somebody who writes 31.10. means the
    // product is orderable on the 31st.
    expect(body.lifecycle.until).toBe(Date.parse("2026-10-31T23:59:59.999Z") * 1e6);
    expect(body.lifecycle.until).toBeGreaterThan(Date.parse("2026-10-31T12:00:00Z") * 1e6);
  });

test("either side of the window may be left open", async ({ page }) => {
  const launch = await build(page, { orderableFrom: "2026-10-01", orderableUntil: "" });
  expect(launch.lifecycle.from).toBeGreaterThan(0);
  expect(launch.lifecycle.until, "unbounded is zero, not a date").toBe(0);

  const sunset = await build(page, { orderableFrom: "", orderableUntil: "2026-10-31" });
  expect(sunset.lifecycle.from).toBe(0);
  expect(sunset.lifecycle.until).toBeGreaterThan(0);
});

test("clearing both boxes clears the window", async ({ page }) => {
  // The control is rendered, so it has to be able to empty its field — the rule
  // every other control on this form follows.
  const stored = {
    lifecycle: {
      from: Date.parse("2026-10-01T00:00:00Z") * 1e6,
      until: Date.parse("2026-10-31T23:59:59.999Z") * 1e6,
    },
  };
  const body = await build(page, { orderableFrom: "", orderableUntil: "" }, stored);
  expect(body.lifecycle).toEqual({});
});

test("the window round-trips through the two date boxes", async ({ page }) => {
  // Rendered, read back, rendered again. A round trip that moved the end by a day
  // each time would walk a window backwards over a few edits of unrelated fields.
  const first = { orderableFrom: "2026-10-01", orderableUntil: "2026-10-31" };
  const body = await build(page, first);
  const boxes = await page.evaluate(
    ([f, u]) => [window.dateBox(f), window.dateBox(u)],
    [body.lifecycle.from, body.lifecycle.until]);
  expect(boxes).toEqual([first.orderableFrom, first.orderableUntil]);

  const again = await build(page, { orderableFrom: boxes[0], orderableUntil: boxes[1] });
  expect(again.lifecycle).toEqual(body.lifecycle);
});

// The description (#1069). It follows the name exactly — one box per language the
// catalogue declares, merged over what is stored — and that is the same two-sided
// rule every rendered control on this form owes: a box somebody can empty must be
// able to empty its field, and a language this catalogue does not declare must
// survive a save made here untouched.
test("a description is written per language, like the name", async ({ page }) => {
  const body = await build(page, {
    "t-de": "VPN-Zugang",
    "d-de": "Verschl\u00fcsselter Zugang ins Firmennetz.",
    "d-en": "Encrypted access to the company network.",
  }, {}, ["de", "en"]);

  expect(body.descriptions).toEqual({
    de: "Verschl\u00fcsselter Zugang ins Firmennetz.",
    en: "Encrypted access to the company network.",
  });
});

test("emptying the box clears that language and leaves the others alone", async ({ page }) => {
  const body = await build(page, { "d-de": "", "d-en": "Still here." }, {
    // A description this catalogue's form never rendered, because it does not
    // declare Italian. It belongs to a catalogue that does, and a save made here
    // must not be how it disappears.
    descriptions: { de: "Weg damit.", en: "Old.", it: "Accesso VPN." },
  }, ["de", "en"]);

  expect(body.descriptions).toEqual({ en: "Still here.", it: "Accesso VPN." });
});

// A box holding spaces is a box somebody cleared. Carried through as a value it
// would make the release demand a translation of nothing in every other language.
test("a product nobody described carries nothing", async ({ page }) => {
  const body = await build(page, { "d-de": "", "d-en": "   " }, {}, ["de", "en"]);

  expect(body.descriptions).toEqual({});
});

test("a reference carries its address, and every other kind drops it", async ({ page }) => {
  // ADR-0569: only a product of kind "reference" opens an address, and publishing
  // refuses one anywhere else — so the form sends it for a reference alone.
  const stored = { kind: "reference",
    reference: { url: "https://old.example.org/", urls: { it: "https://portal.example.org/it" } } };
  const body = await build(page, {
    kind: "reference", "ref-url": " https://portal.example.org/ ",
    "ref-url-de": "", "ref-url-fr": "https://portal.example.org/fr", state: "active",
  }, stored, ["de", "fr"]);
  expect(body.kind).toBe("reference");
  expect(body.reference, "trimmed; an address for a language this catalogue does not declare survives")
    .toEqual({ url: "https://portal.example.org/", urls: { it: "https://portal.example.org/it", fr: "https://portal.example.org/fr" } });

  const changed = await build(page, { kind: "offering", "ref-url": "https://portal.example.org/" }, stored, ["de", "fr"]);
  expect(changed.kind).toBe("offering");
  expect(changed.reference, "dropped once the product is no longer a reference").toBeUndefined();
});
