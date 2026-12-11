// Moving an application's source to another installation, as the Console asks it
// (ADR-0467, amended 2026-10-21).
//
// A download carries the constant values only when that is ticked, and lists what the
// processes need from the target that no download carries. An import names what the
// target still lacks before anybody publishes. Which URL the dialog downloads, what it
// lists and what it leaves out are things no Go test can see; these drive the real
// module through its own harness. The dialogs read their words from the catalogue
// (ADR-0267), so they speak the default locale, German, here.
import { test, expect } from "@playwright/test";
import zlib from "node:zlib";

test.beforeEach(async ({ page }) => {
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  page.__errors = errors;
  await page.goto("/source-transfer-harness.html");
  await page.waitForFunction(() => window.__ready === true, null, { timeout: 20000 });
});

const result = (page) => page.locator("#result");
const dialog = (page) => page.locator(".source-download");

test("a download lists what the target needs and carries the constants when ticked", async ({ page }) => {
  page.evaluate(() => window.__download(window.NEEDS));
  await expect(dialog(page)).toBeVisible();
  for (const [kind, n] of [["server-constant", 2], ["application-constant", 1], ["worker", 1]]) {
    await expect(dialog(page).locator(`.need-group[data-kind="${kind}"] li`)).toHaveCount(n);
  }
  await expect(dialog(page).locator('[data-need="server-constant/LANGUAGE"]')).toContainText("hat einen Fallback");
  await expect(dialog(page).locator('[data-need="worker/Postausgang"]')).toContainText("mail");
  await expect(dialog(page).locator(".source-unread")).toContainText("halb");

  // Ticked by default when the application holds values: TENANT_ID travels.
  const box = dialog(page).locator('[name="withConstants"]');
  await expect(box).toBeChecked();
  await expect(dialog(page).locator('[data-need="application-constant/TENANT_ID"]')).toContainText("reist mit dem Download");
  await box.uncheck();
  await expect(dialog(page).locator('[data-need="application-constant/TENANT_ID"]')).toContainText("auf dem Ziel setzen");
  await box.check();
  // The worker the process names is configured here: its configuration travels, in a
  // package, and the secret does not.
  await expect(dialog(page).locator('[name="withWorkers"]')).toBeChecked();
  await expect(dialog(page).locator('[data-need="worker/Postausgang"]')).toContainText("Konfiguration reist mit");
  await dialog(page).locator('[name="withWorkers"]').uncheck();
  await expect(dialog(page).locator('[data-need="worker/Postausgang"]')).not.toContainText("Konfiguration reist mit");
  await dialog(page).locator("[data-ok]").click();
  await expect(result(page)).toHaveText("/api/v1/applications/a%201/source?constants=true");
  expect(page.__errors).toEqual([]);
});

test("ticked workers make the download a package that carries them", async ({ page }) => {
  page.evaluate(() => window.__download(window.NEEDS));
  await expect(dialog(page)).toContainText("Den 1 Worker einbeziehen");
  await dialog(page).locator("[data-ok]").click();
  await expect(result(page)).toHaveText("/api/v1/applications/a%201/package?constants=true&workers=true");

  // A worker this server does not configure cannot travel: nothing to tick.
  page.evaluate(() => window.__download({ ...window.NEEDS,
    needs: window.NEEDS.needs.map((n) => (n.kind === "worker" ? { ...n, state: "missing" } : n)) }));
  await expect(dialog(page).locator('[name="withWorkers"]')).toBeDisabled();
  await expect(dialog(page)).toContainText("nennen keinen Worker, der hier konfiguriert ist");
  await dialog(page).locator("[data-ok]").click();
  await expect(result(page)).toHaveText("/api/v1/applications/a%201/source?constants=true");
  expect(page.__errors).toEqual([]);
});

test("a download without the constants asks for the plain tree", async ({ page }) => {
  page.evaluate(() => window.__download(window.NEEDS));
  await dialog(page).locator('[name="withConstants"]').uncheck();
  await dialog(page).locator('[name="withWorkers"]').uncheck();
  await dialog(page).locator("[data-ok]").click();
  await expect(result(page)).toHaveText("/api/v1/applications/a%201/source");
});

test("an application holding no values offers none, and cancelling downloads nothing", async ({ page }) => {
  page.evaluate(() => window.__download({ applicationId: "a1", constants: 0, unread: [], needs: [] }));
  const box = dialog(page).locator('[name="withConstants"]');
  await expect(box).toBeDisabled();
  await expect(dialog(page)).toContainText("hält hier keine Konstantenwerte");
  await expect(dialog(page)).toContainText("lesen nichts aus der Installation");
  await dialog(page).locator("[data-cancel]").click();
  await expect(result(page)).toHaveText("cancelled");
  await expect(dialog(page)).toHaveCount(0);
});

test("an import names only what the target still lacks", async ({ page }) => {
  const answer = {
    name: "Bedarf",
    needs: [
      { kind: "server-constant", name: "LANGUAGE", type: "string", fallback: true, state: "fallback" },
      { kind: "server-constant", name: "MAIL_DOMAIN", type: "string", state: "missing" },
      { kind: "application-constant", name: "TENANT_ID", type: "string", state: "type-mismatch", detail: "number" },
      { kind: "worker", name: "Postausgang", type: "mail", state: "missing" },
      { kind: "worker", name: "Archiv", type: "s3", state: "configured" },
    ],
    constantsNotSet: ["REGION"],
    needsUnread: [],
  };
  expect(await page.evaluate((a) => window.__report(a), answer)).toBe(true);
  page.evaluate((a) => window.__importNeeds(a), answer);
  const report = page.locator(".import-needs");
  await expect(report).toBeVisible();
  await expect(report.locator("h2")).toHaveText("Bevor Bedarf hier läuft");
  // A need the target answers, or a fallback covers, is not listed.
  await expect(report.locator("[data-need]")).toHaveCount(3);
  await expect(report.locator('[data-need="server-constant/MAIL_DOMAIN"]')).toContainText("fehlt");
  await expect(report.locator('[data-need="application-constant/TENANT_ID"]')).toContainText("mit einem anderen Typ gehalten: number");
  await expect(report.locator('[data-need="worker/Archiv"]')).toHaveCount(0);
  await expect(report.locator('.need-group[data-kind="not-set"]')).toContainText("REGION");
  await report.locator("[data-done]").click();
  await expect(result(page)).toHaveText("closed");

  // Nothing missing, nothing unset: nothing to report.
  expect(await page.evaluate(() => window.__report({ needs: [{ kind: "worker", name: "x", state: "configured" }] }))).toBe(false);
  expect(page.__errors).toEqual([]);
});

test("ticked catalogues make it a package, and its warnings are shown before it downloads", async ({ page }) => {
  page.evaluate(() => window.__download({
    ...window.NEEDS,
    catalogs: [{ id: "cat-a", texts: { de: "Amt" }, bound: true }, { id: "cat-b", texts: { en: "Office" }, bound: false }],
  }, { warnings: ["form f1 is asked by product p1 and is not in the application"] }));
  const boxes = dialog(page).locator('[name="catalog"]');
  await expect(boxes).toHaveCount(2);
  // The catalogue that sells the application starts ticked; another does not.
  await expect(boxes.nth(0)).toBeChecked();
  await expect(boxes.nth(1)).not.toBeChecked();
  await expect(dialog(page).locator(".package-catalogs li").first()).toContainText("verkauft diese Anwendung");

  await dialog(page).locator("[data-ok]").click();
  await expect(dialog(page).locator(".package-warnings")).toContainText("form f1 is asked by product p1");
  await expect(dialog(page).locator("[data-ok]")).toHaveText("Trotzdem herunterladen");
  expect(await page.evaluate(() => window.__previews)).toEqual(
    ["/api/v1/applications/a%201/package?constants=true&workers=true&catalog=cat-a&preview=true"]);
  await dialog(page).locator("[data-ok]").click();
  await expect(result(page)).toHaveText("/api/v1/applications/a%201/package?constants=true&workers=true&catalog=cat-a");
});

test("a package without warnings downloads at once, and no catalogue ticked is the source tree", async ({ page }) => {
  page.evaluate(() => window.__download({ ...window.NEEDS, catalogs: [{ id: "cat-a", bound: true }] }));
  await dialog(page).locator('[name="catalog"]').uncheck();
  await dialog(page).locator('[name="withWorkers"]').uncheck();
  await dialog(page).locator("[data-ok]").click();
  await expect(result(page)).toHaveText("/api/v1/applications/a%201/source?constants=true");
  expect(await page.evaluate(() => window.__previews)).toEqual([]);

  page.evaluate(() => window.__download({ ...window.NEEDS, constants: 0, catalogs: [{ id: "cat-a", bound: true }] }));
  await dialog(page).locator("[data-ok]").click();
  await expect(result(page)).toHaveText("/api/v1/applications/a%201/package?workers=true&catalog=cat-a");
});

// tarGz writes the files as the gzip tar a package is.
function tarGz(files) {
  const blocks = [];
  for (const [name, content] of files) {
    const data = Buffer.from(content);
    const h = Buffer.alloc(512);
    h.write(name, 0, 100);
    h.write("0000644\0", 100);
    h.write(data.length.toString(8).padStart(11, "0") + "\0", 124);
    h.write("0", 156);
    h.write("ustar\0", 257);
    blocks.push(h, data, Buffer.alloc((512 - (data.length % 512)) % 512));
  }
  blocks.push(Buffer.alloc(1024));
  return zlib.gzipSync(Buffer.concat(blocks)).toString("base64");
}

const shopPackage = tarGz([
  ["atlas.json", JSON.stringify({ formatVersion: 1, key: "k", name: "K", processes: [{ id: "p", name: "P", path: "processes/p.bpmn" }] })],
  ["processes/p.bpmn", "<definitions/>"],
  ["katalog.json", JSON.stringify({ catalogs: [{ id: "c", groups: ["{{alle}}"] }], products: [{ id: "badge", approval: { kind: "fixed", ref: "{{fm}}" } }] })],
  ["fragen.json", JSON.stringify({ alle: { kind: "group" }, fm: { kind: "account", label: { en: "approves Badge" } } })],
  ["antworten.json", JSON.stringify({ alle: "Alle", fm: "Fabienne Meier" })],
]);

test("a package asks what the directory cannot answer, plans everything at once, then installs in order", async ({ page }) => {
  const routes = {
    "POST /api/v1/applications/source?dryRun=true": { status: 200, data: { created: true, applicationId: "",
      artifacts: [{ ref: "application:k", status: "new", outcome: "created" }, { ref: "process:p", status: "new", outcome: "created" }] } },
    "POST /api/v1/catalogs/import/answers": [
      { status: 422, data: { problems: [{ name: "fm", kind: "account", question: "approves Badge", answer: "Fabienne Meier",
        reason: "unknown", detail: 'no account with the id or name "Fabienne Meier" on this server' }] } },
      { status: 200, data: { document: { catalogs: [{ id: "c", groups: ["g1"] }], products: [{ id: "badge", approval: { kind: "fixed", ref: "fmm" } }] },
        learned: [{ kind: "account", answer: "Fabienne Meier", id: "fmm", name: "Fabienne Meier-Muster" }], remembered: ["alle"] } },
    ],
    "GET /api/v1/users/assignable": { status: 200, data: [{ username: "otto" }, { username: "fmm", displayName: "Fabienne Meier-Muster" }] },
    "GET /api/v1/principals": { status: 200, data: [{ type: "user", id: "u1", name: "Otto" }, { type: "user", id: "u2", name: "Fabienne Meier-Muster" }, { type: "group", id: "g1", name: "Alle" }] },
    "POST /api/v1/catalogs/import?dryRun=true": { status: 200, data: { artifacts: [{ ref: "catalog:c", name: "c", status: "changed", outcome: "undecided" }] } },
    "POST /api/v1/applications/source?keep=catalog%3Ac": { status: 200, data: { created: true, applicationId: "a1", name: "K",
      artifacts: [{ ref: "application:k", status: "new", outcome: "created" }] } },
    "GET /api/v1/applications/a1/releases": { status: 200, data: [] },
    "POST /api/v1/applications/a1/publish": { status: 200, data: { deployed: true, release: { version: 1 }, warnings: ["worker x is not configured"] } },
    "POST /api/v1/catalogs/import?keep=catalog%3Ac": { status: 200, data: { created: ["catalog:c"], updated: [], releases: [],
      warnings: [{ subject: "badge", problem: "an answer reaches a process in the clear" }] } },
    "POST /api/v1/catalogs/import/mappings": { status: 200, data: [] },
  };
  page.evaluate(([b, r]) => window.__importPackage(b, r), [shopPackage, routes]);

  // The question the directory could not answer, with a choice among the people here.
  const answers = page.locator(".package-answers");
  await expect(answers).toContainText("approves Badge");
  // A fixed approver is an account: the choice is among usernames, not user ids.
  await expect(answers.locator('select[data-name="fm"] option')).toHaveCount(3);
  await answers.locator('select[data-name="fm"]').selectOption("fmm");
  await answers.locator("[data-ok]").click();

  // One plan for the application and the catalogues: the changed catalogue is asked.
  const choices = page.locator(".import-choices");
  await expect(choices.locator('.import-pick[value="catalog:c"]')).not.toBeChecked();
  await choices.locator("[data-ok]").click();
  await expect(result(page)).toHaveText("done: als Release 1 veröffentlicht · Shop: 1 neu, 0 aktualisiert, 0 veröffentlicht · 1 beantwortet, wie dieser Server sie kennt · 1 für den nächsten Import gemerkt");

  const calls = await page.evaluate(() => window.__calls);
  expect(calls.map((c) => c.key)).toEqual([
    "POST /api/v1/applications/source?dryRun=true",
    "POST /api/v1/catalogs/import/answers",
    "GET /api/v1/users/assignable",
    "GET /api/v1/principals",
    "POST /api/v1/catalogs/import/answers",
    "POST /api/v1/catalogs/import?dryRun=true",
    "POST /api/v1/applications/source?keep=catalog%3Ac",
    "GET /api/v1/applications/a1/releases",
    "POST /api/v1/applications/a1/publish",
    "POST /api/v1/catalogs/import?keep=catalog%3Ac",
    "POST /api/v1/catalogs/import/mappings",
  ]);
  // The answers go as the package has them, and the person's choice beside them: the
  // server remembers it against the name the package gave, once the catalogues are in.
  expect(calls[1].body.answers).toEqual({ alle: "Alle", fm: "Fabienne Meier" });
  expect(calls[1].body.chosen).toEqual({});
  expect(calls[4].body.answers).toEqual({ alle: "Alle", fm: "Fabienne Meier" });
  expect(calls[4].body.chosen).toEqual({ fm: "fmm" });
  expect(calls[10].body).toEqual({ mappings: [{ kind: "account", answer: "Fabienne Meier", id: "fmm", name: "Fabienne Meier-Muster" }] });
  expect(calls[5].body).toEqual({ catalogs: [{ id: "c", groups: ["g1"] }], products: [{ id: "badge", approval: { kind: "fixed", ref: "fmm" } }] });
  expect(await page.evaluate(() => window.__out.warnings)).toEqual(
    ["worker x is not configured", "badge: an answer reaches a process in the clear"]);
  expect(page.__errors).toEqual([]);
});

test("a publish the target refuses names its reason, not a bare status, and imports no catalogue", async ({ page }) => {
  const reason = 'draft "p" does not compile: compiler: entra task "t" has an unknown operation "list-user-groups"';
  const routes = {
    "POST /api/v1/applications/source?dryRun=true": { status: 200, data: { created: true, applicationId: "", artifacts: [] } },
    "POST /api/v1/catalogs/import/answers": { status: 200, data: { document: { catalogs: [{ id: "c" }], products: [] } } },
    "POST /api/v1/catalogs/import?dryRun=true": { status: 200, data: { artifacts: [] } },
    "POST /api/v1/applications/source": { status: 200, data: { created: true, applicationId: "a1", name: "K", artifacts: [] } },
    "GET /api/v1/applications/a1/releases": { status: 200, data: [] },
    // As handlePublishApplication answers a bundle that does not compile.
    "POST /api/v1/applications/a1/publish": { status: 409, data: { id: "a1", name: "K", deployed: false, reason } },
  };
  page.evaluate(([b, r]) => window.__importPackage(b, r), [shopPackage, routes]);
  await expect(result(page)).toHaveText("failed: die Veröffentlichung: " + reason);
  expect((await page.evaluate(() => window.__calls)).map((c) => c.key)).not.toContain("POST /api/v1/catalogs/import");
});

test("a source tree is a package without a shop: nothing is asked, nothing published", async ({ page }) => {
  const tree = tarGz([["atlas.json", JSON.stringify({ formatVersion: 1, key: "k", name: "K" })]]);
  const routes = {
    "POST /api/v1/applications/source?dryRun=true": { status: 200, data: { applicationId: "a1", artifacts: [{ ref: "application:k", status: "unchanged", outcome: "unchanged" }] } },
    "POST /api/v1/applications/source": { status: 200, data: { applicationId: "a1", name: "K", artifacts: [] } },
  };
  page.evaluate(([b, r]) => window.__importPackage(b, r), [tree, routes]);
  await expect(result(page)).toHaveText("done: ");
  expect((await page.evaluate(() => window.__calls)).map((c) => c.key)).toEqual(
    ["POST /api/v1/applications/source?dryRun=true", "POST /api/v1/applications/source"]);
});

test("cancelling a question installs nothing", async ({ page }) => {
  const routes = {
    "POST /api/v1/applications/source?dryRun=true": { status: 200, data: { created: true, applicationId: "", artifacts: [] } },
    "POST /api/v1/catalogs/import/answers": { status: 422, data: { problems: [{ name: "alle", kind: "group", reason: "unknown", detail: "no group" }] } },
    "GET /api/v1/users/assignable": { status: 200, data: [] },
    "GET /api/v1/principals": { status: 200, data: [] },
  };
  page.evaluate(([b, r]) => window.__importPackage(b, r), [shopPackage, routes]);
  await page.locator(".package-answers [data-cancel]").click();
  await expect(result(page)).toHaveText("cancelled");
  expect((await page.evaluate(() => window.__calls)).every((c) => !c.key.includes("source?") || c.key.includes("dryRun"))).toBe(true);
});

test("a process another application holds is taken only when ticked, its content kept unless replaced", async ({ page }) => {
  const tree = tarGz([["atlas.json", JSON.stringify({ formatVersion: 1, key: "k", name: "K" })]]);
  const routes = {
    "POST /api/v1/applications/source?dryRun=true": { status: 200, data: { created: true, applicationId: "", artifacts: [
      { ref: "application:k", status: "new", outcome: "created" },
      { ref: "process:p1", name: "P1", status: "elsewhere", outcome: "undecided", compared: "changed",
        heldBy: { id: "h1", name: "Patrick's <Stuff>" } },
      { ref: "process:p2", status: "elsewhere", outcome: "undecided", compared: "unchanged" },
    ] } },
    "POST /api/v1/applications/source?keep=process%3Ap1&adopt=process%3Ap1%2Cprocess%3Ap2": { status: 200,
      data: { applicationId: "a1", name: "K", artifacts: [] } },
  };
  page.evaluate(([b, r]) => window.__importPackage(b, r), [tree, routes]);

  const choices = page.locator(".import-choices");
  // The holder is named, escaped; one it may not see is named as such.
  await expect(choices.locator('[data-status="elsewhere"]')).toContainText("Patrick's <Stuff>");
  await expect(choices.locator('[data-status="elsewhere"]')).toContainText("eine Applikation, die du nicht sehen kannst");
  await expect(choices.locator('.import-adopt[value="process:p1"]')).not.toBeChecked();
  // Only a changed one asks about its content too.
  await expect(choices.locator(".import-adopt-content")).toHaveCount(1);
  // Untaken, the server would refuse the package: the import waits, and says why.
  await expect(choices.locator("[data-ok]")).toBeDisabled();
  await expect(choices.locator(".import-blocked")).toBeVisible();
  await expect(choices.locator(".import-adopt-content")).toBeDisabled();
  await choices.locator('.import-adopt[value="process:p1"]').check();
  await expect(choices.locator('.import-adopt[value="process:p1"]').locator("xpath=ancestor::li"))
    .toContainText("mit dem Inhalt dieses Servers");
  await expect(choices.locator("[data-ok]")).toBeDisabled();
  await choices.locator('.import-adopt[value="process:p2"]').check();
  await expect(choices.locator("[data-ok]")).toBeEnabled();
  await choices.locator("[data-ok]").click();
  await expect(result(page)).toHaveText("done: ");
  expect((await page.evaluate(() => window.__calls)).map((c) => c.key)).toEqual([
    "POST /api/v1/applications/source?dryRun=true",
    "POST /api/v1/applications/source?keep=process%3Ap1&adopt=process%3Ap1%2Cprocess%3Ap2",
  ]);
  expect(page.__errors).toEqual([]);
});

test("tick all takes what another application holds, but never a model other applications use", async ({ page }) => {
  const tree = tarGz([["atlas.json", JSON.stringify({ formatVersion: 1, key: "k", name: "K" })]]);
  const routes = {
    "POST /api/v1/applications/source?dryRun=true": { status: 200, data: { created: true, applicationId: "", name: "Beispiele: Personal", artifacts: [
      { ref: "application:k", status: "new", outcome: "created" },
      { ref: "process:p1", name: "P1", status: "elsewhere", outcome: "undecided", compared: "changed",
        heldBy: { id: "h1", name: "Archiv" } },
      { ref: "form:f1", name: "F1", status: "changed", outcome: "undecided" },
      { ref: "model:noten", name: "noten", status: "changed", outcome: "undecided",
        sharedWith: [{ decision: "d9", name: "Notenschluessel", application: { id: "x", name: "Pruefung" } }] },
    ] } },
    "POST /api/v1/applications/source?overwrite=form%3Af1%2Cprocess%3Ap1&keep=model%3Anoten&adopt=process%3Ap1": { status: 200,
      data: { applicationId: "a1", name: "K", artifacts: [] } },
  };
  page.evaluate(([b, r]) => window.__importPackage(b, r), [tree, routes]);

  const choices = page.locator(".import-choices");
  await expect(choices).toContainText("Beispiele: Personal");
  // The shared model names the decision that changes with it, and starts unticked.
  const sharedRow = choices.locator(".import-shared");
  await expect(sharedRow).toContainText("Entscheidung «Notenschluessel» in «Pruefung»");
  await choices.locator("[data-all]").click();
  await expect(choices.locator('.import-pick[value="form:f1"]')).toBeChecked();
  await expect(choices.locator('.import-adopt[value="process:p1"]')).toBeChecked();
  await expect(choices.locator('.import-adopt-content[value="process:p1"]')).toBeChecked();
  await expect(choices.locator('.import-pick[value="model:noten"]')).not.toBeChecked();
  await expect(choices.locator('.import-pick[value="form:f1"]').locator("xpath=ancestor::li"))
    .toContainText("wird durch die Fassung des Pakets ersetzt");
  await choices.locator("[data-ok]").click();
  await expect(result(page)).toHaveText("done: ");
  expect((await page.evaluate(() => window.__calls)).map((c) => c.key)).toEqual([
    "POST /api/v1/applications/source?dryRun=true",
    "POST /api/v1/applications/source?overwrite=form%3Af1%2Cprocess%3Ap1&keep=model%3Anoten&adopt=process%3Ap1",
  ]);
  expect(page.__errors).toEqual([]);
});

// Several applications as one set (ADR-0593).

const setApplications = [{ id: "a1", name: "Bestellung", key: "bestellung" }, { id: "a2", name: "Rückgabe", key: "rueckgabe" },
  { id: "a3", name: "Archiv" }];
const setNeeds = {
  a1: { catalogs: [{ id: "cat-a", texts: { de: "Amt" }, bound: true }, { id: "cat-b", texts: { de: "Bau" }, bound: false }] },
  a2: { catalogs: [{ id: "cat-a", texts: { de: "Amt" }, bound: false }, { id: "cat-b", texts: { de: "Bau" }, bound: true }] },
  a3: { catalogs: [] },
};

test("several applications are chosen at once, and their catalogues are offered once for all", async ({ page }) => {
  page.evaluate(([a, n]) => window.__downloadSet(a, n, { warnings: ["process x is deployed nowhere"] }), [setApplications, setNeeds]);
  const dlg = page.locator(".package-set-download");
  await expect(dlg).toBeVisible();
  await expect(dlg.locator('[name="application"]')).toHaveCount(3);
  // Nothing ticked: nothing to download, and no catalogue offered yet.
  await expect(dlg.locator("[data-ok]")).toBeDisabled();
  await expect(dlg.locator('[name="catalog"]')).toHaveCount(0);

  await dlg.locator('[name="application"][value="a1"]').check();
  // cat-a sells the ticked application and is ticked; cat-b does not, and is offered.
  await expect(dlg.locator('[name="catalog"][value="cat-a"]')).toBeChecked();
  await expect(dlg.locator('[name="catalog"][value="cat-b"]')).not.toBeChecked();
  await dlg.locator('[name="catalog"][value="cat-a"]').uncheck();

  await dlg.locator('[name="all"]').check();
  await expect(dlg.locator('[name="application"][value="a3"]')).toBeChecked();
  // Each catalogue once, however many applications offer it; what the person
  // unticked stays unticked, and cat-b now sells a ticked application.
  await expect(dlg.locator('[name="catalog"]')).toHaveCount(2);
  await expect(dlg.locator('[name="catalog"][value="cat-a"]')).not.toBeChecked();
  await expect(dlg.locator('[name="catalog"][value="cat-b"]')).toBeChecked();
  await expect(dlg.locator(".package-catalogs")).toContainText("verkauft eine dieser Anwendungen");
  expect(await page.evaluate(() => window.__needsAsked.slice().sort())).toEqual(["a1", "a2", "a3"]);

  await dlg.locator('[name="application"][value="a3"]').uncheck();
  await expect(dlg.locator('[name="all"]')).not.toBeChecked();
  // With a catalogue the set is previewed first, and its warning read before it downloads.
  await dlg.locator("[data-ok]").click();
  await expect(dlg.locator(".package-warnings")).toContainText("process x is deployed nowhere");
  await expect(dlg.locator("[data-ok]")).toHaveText("Trotzdem herunterladen");
  await dlg.locator("[data-ok]").click();
  const url = "/api/v1/applications/packages?application=a1&application=a2&constants=true&workers=true&catalog=cat-b";
  await expect(result(page)).toHaveText(url);
  expect(await page.evaluate(() => window.__previews)).toEqual([url + "&preview=true"]);
  expect(page.__errors).toEqual([]);
});

test("a set without catalogues or constants downloads at once, and cancelling downloads nothing", async ({ page }) => {
  page.evaluate(([a, n]) => window.__downloadSet(a, n), [setApplications, setNeeds]);
  const dlg = page.locator(".package-set-download");
  await dlg.locator('[name="application"][value="a3"]').check();
  await expect(dlg).toContainText("Kein Katalog zur Auswahl");
  await dlg.locator('[name="withConstants"]').uncheck();
  await dlg.locator('[name="withWorkers"]').uncheck();
  await dlg.locator("[data-ok]").click();
  await expect(result(page)).toHaveText("/api/v1/applications/packages?application=a3");
  expect(await page.evaluate(() => window.__previews)).toEqual([]);

  page.evaluate(() => window.__downloadSet([], {}));
  await expect(dlg).toContainText("Keine Anwendung zur Auswahl");
  await dlg.locator("[data-cancel]").click();
  await expect(result(page)).toHaveText("cancelled");
});

const setIndex = (...paths) => JSON.stringify({ formatVersion: 1, packages: paths.map((path) => ({ path, key: path, name: path })) });
const packageSet = tarGz([
  ["atlas-packages.json", setIndex("eins", "zwei")],
  ["eins/atlas.json", JSON.stringify({ formatVersion: 1, key: "eins", name: "Eins", processes: [{ id: "p1", path: "processes/p1.bpmn" }] })],
  ["eins/processes/p1.bpmn", "<definitions/>"],
  ["eins/konstanten.json", JSON.stringify({ constants: [{ name: "TENANT", type: "string", value: "int" }] })],
  ["zwei/atlas.json", JSON.stringify({ formatVersion: 1, key: "zwei", name: "Zwei", processes: [{ id: "p2", path: "processes/p2.bpmn" }] })],
  ["zwei/processes/p2.bpmn", "<definitions/>"],
  ["katalog.json", JSON.stringify({ catalogs: [{ id: "c" }], products: [] })],
]);

test("a set asks about each application in turn before it writes, then installs them in order and the shop last", async ({ page }) => {
  const routes = {
    "POST /api/v1/catalogs/import/answers": { status: 200, data: { document: { catalogs: [{ id: "c" }], products: [] } } },
    "POST /api/v1/catalogs/import?dryRun=true": { status: 200, data: { artifacts: [{ ref: "catalog:c", status: "new", outcome: "created" }] } },
    "POST /api/v1/applications/source?dryRun=true": [
      { status: 200, data: { applicationId: "a1", name: "Eins", artifacts: [{ ref: "process:p1", name: "P1", status: "changed", outcome: "undecided" }] } },
      { status: 200, data: { applicationId: "a2", name: "Zwei", artifacts: [{ ref: "process:p2", name: "P2", status: "changed", outcome: "undecided" }] } },
    ],
    "POST /api/v1/applications/a1/constants/import?dryRun=true": { status: 200, data: { artifacts: [{ ref: "constant:TENANT", name: "TENANT", status: "unchanged", outcome: "unchanged" }] } },
    "POST /api/v1/applications/source?overwrite=process%3Ap1": { status: 200, data: { applicationId: "a1", name: "Eins",
      artifacts: [{ ref: "process:p1", status: "changed", outcome: "updated" }] } },
    "POST /api/v1/applications/a1/constants/import?overwrite=process%3Ap1": { status: 200, data: { set: [], notSet: [] } },
    "GET /api/v1/applications/a1/releases": { status: 200, data: [{ version: 1 }] },
    "POST /api/v1/applications/a1/publish": { status: 200, data: { deployed: true, release: { version: 2 }, warnings: ["worker x is not configured"] } },
    "POST /api/v1/applications/source?keep=process%3Ap2": { status: 200, data: { applicationId: "a2", name: "Zwei",
      artifacts: [{ ref: "process:p2", status: "changed", outcome: "kept" }] } },
    "GET /api/v1/applications/a2/releases": { status: 200, data: [{ version: 4 }] },
    "POST /api/v1/catalogs/import": { status: 200, data: { created: ["catalog:c"], updated: [], releases: [] } },
  };
  page.evaluate(([b, r]) => window.__importPackage(b, r), [packageSet, routes]);

  // The first application's dialog names it and where it stands in the set.
  const choices = page.locator(".import-choices");
  await expect(choices).toContainText("1 von 2");
  await expect(choices).toContainText("Eins");
  await choices.locator('.import-pick[value="process:p1"]').check();
  // Nothing was written while a question is still open.
  expect((await page.evaluate(() => window.__calls)).filter((c) => /^POST .*\/source/.test(c.key) && !c.key.includes("dryRun"))).toEqual([]);
  await choices.locator("[data-ok]").click();
  await expect(choices).toContainText("2 von 2");
  await expect(choices).toContainText("Zwei");
  await choices.locator("[data-ok]").click();
  await expect(result(page)).toHaveText("done: 2 Anwendungen importiert · 1 veröffentlicht · Shop: 1 neu, 0 aktualisiert, 0 veröffentlicht");

  const calls = await page.evaluate(() => window.__calls);
  expect(calls.map((c) => c.key)).toEqual([
    "POST /api/v1/catalogs/import/answers",
    "POST /api/v1/catalogs/import?dryRun=true",
    "POST /api/v1/applications/source?dryRun=true",
    "POST /api/v1/applications/a1/constants/import?dryRun=true",
    "POST /api/v1/applications/source?dryRun=true",
    "POST /api/v1/applications/source?overwrite=process%3Ap1",
    "POST /api/v1/applications/a1/constants/import?overwrite=process%3Ap1",
    "GET /api/v1/applications/a1/releases",
    "POST /api/v1/applications/a1/publish",
    "POST /api/v1/applications/source?keep=process%3Ap2",
    "GET /api/v1/applications/a2/releases",
    "POST /api/v1/catalogs/import",
  ]);
  // Each application goes as a package of its own, cut out of its folder.
  expect(calls[2].files).toEqual(["atlas.json", "processes/p1.bpmn", "konstanten.json"]);
  expect(calls[9].files).toEqual(["atlas.json", "processes/p2.bpmn"]);
  const out = await page.evaluate(() => window.__out);
  expect(out.set).toBe(true);
  expect(out.packages.map((p) => p.source.name)).toEqual(["Eins", "Zwei"]);
  expect(out.packages[0].warnings).toEqual(["worker x is not configured"]);
  expect(page.__errors).toEqual([]);
});

test("cancelling the second application's question installs none of the set", async ({ page }) => {
  const routes = {
    "POST /api/v1/catalogs/import/answers": { status: 200, data: { document: {} } },
    "POST /api/v1/catalogs/import?dryRun=true": { status: 200, data: { artifacts: [] } },
    "POST /api/v1/applications/source?dryRun=true": [
      { status: 200, data: { created: true, applicationId: "", name: "Eins", artifacts: [] } },
      { status: 200, data: { applicationId: "a2", name: "Zwei", artifacts: [{ ref: "process:p2", status: "changed", outcome: "undecided" }] } },
    ],
  };
  page.evaluate(([b, r]) => window.__importPackage(b, r), [packageSet, routes]);
  await page.locator(".import-choices [data-cancel]").click();
  await expect(result(page)).toHaveText("cancelled");
  expect((await page.evaluate(() => window.__calls)).filter((c) => !c.key.includes("dryRun") && !c.key.endsWith("/answers"))).toEqual([]);
});

test("a set naming a folder that is not a package directly under it is refused before anything is asked", async ({ page }) => {
  for (const index of [setIndex("../eins"), setIndex("fehlt"), setIndex("eins", "eins"), JSON.stringify({ formatVersion: 1, packages: [] })]) {
    const bad = tarGz([["atlas-packages.json", index], ["eins/atlas.json", "{}"]]);
    await page.evaluate(() => { window.__calls.length = 0; document.getElementById("result").textContent = "—"; });
    page.evaluate(([b]) => window.__importPackage(b, {}), [bad]);
    await expect(result(page)).toContainText("Nichts wurde importiert");
    expect(await page.evaluate(() => window.__calls)).toEqual([]);
  }
});

const workerPackage = tarGz([
  ["atlas.json", JSON.stringify({ formatVersion: 1, key: "k", name: "K", processes: [{ id: "p", name: "P", path: "processes/p.bpmn" }] })],
  ["processes/p.bpmn", "<definitions/>"],
  ["worker.json", JSON.stringify({ formatVersion: 1, workers: [
    { name: "Postausgang", kind: "mail", provider: "smtp", endpoint: "dev.example:25", credentialsRef: "post" },
    { name: "Tickets", kind: "jira", endpoint: "https://jira.dev.example", credentialsRef: "jira" },
    { name: "Fremd", kind: "mail", provider: "preview", sender: "a@b.ch" },
  ] })],
]);

test("a package's workers are planned with the application, asked in the same dialog, and written first", async ({ page }) => {
  const routes = {
    "POST /api/v1/configured-workers/import?dryRun=true": { status: 200, data: { dryRun: true, artifacts: [
      { ref: "worker:Postausgang", name: "Postausgang", status: "new", outcome: "created" },
      { ref: "worker:Tickets", name: "Tickets", status: "changed", outcome: "undecided" },
      { ref: "worker:Fremd", name: "Fremd", status: "changed", outcome: "kept", detail: "configured here as Worker Type jira; an import does not change a Worker's type" },
    ], missingCredentials: ["Postausgang"] } },
    "POST /api/v1/applications/source?dryRun=true": { status: 200, data: { applicationId: "a1", name: "K", artifacts: [] } },
    "POST /api/v1/configured-workers/import?overwrite=worker%3ATickets": { status: 200, data: {
      artifacts: [], created: ["Postausgang"], updated: ["Tickets"], missingCredentials: ["Postausgang"] } },
    "POST /api/v1/applications/source?overwrite=worker%3ATickets": { status: 200, data: { applicationId: "a1", name: "K", artifacts: [] } },
  };
  page.evaluate(([b, r]) => window.__importPackage(b, r), [workerPackage, routes]);
  const choices = page.locator(".import-choices");
  await expect(choices).toBeVisible();
  // The worker of another type is kept whatever is chosen, so it is not offered.
  await expect(choices.locator('.import-pick[value="worker:Fremd"]')).toHaveCount(0);
  await choices.locator('.import-pick[value="worker:Tickets"]').check();
  expect((await page.evaluate(() => window.__calls)).filter((c) => !c.key.includes("dryRun"))).toEqual([]);
  await choices.locator("[data-ok]").click();
  await expect(result(page)).toHaveText("done: Worker: 1 angelegt, 1 aktualisiert");

  const calls = await page.evaluate(() => window.__calls);
  expect(calls.map((c) => c.key)).toEqual([
    "POST /api/v1/configured-workers/import?dryRun=true",
    "POST /api/v1/applications/source?dryRun=true",
    "POST /api/v1/configured-workers/import?overwrite=worker%3ATickets",
    "POST /api/v1/applications/source?overwrite=worker%3ATickets",
  ]);
  // worker.json goes as it came, and stays out of nothing: the server ignores it in the tree.
  expect(calls[0].body.workers.map((w) => w.name)).toEqual(["Postausgang", "Tickets", "Fremd"]);
  const out = await page.evaluate(() => window.__out);
  expect(out.warnings.join(" | ")).toContain("Fremd: configured here as Worker Type jira");
  expect(out.warnings.join(" | ")).toContain("ausgeschaltet angelegt: Postausgang");
  expect(out.warnings.join(" | ")).toContain("kein Secret: Postausgang");
  expect(page.__errors).toEqual([]);
});

test("a set whose folder carries its own workers is refused before anything is asked", async ({ page }) => {
  const bad = tarGz([
    ["atlas-packages.json", setIndex("eins")],
    ["eins/atlas.json", JSON.stringify({ formatVersion: 1, key: "eins", name: "Eins", processes: [] })],
    ["eins/worker.json", JSON.stringify({ formatVersion: 1, workers: [] })],
  ]);
  page.evaluate(([b]) => window.__importPackage(b, {}), [bad]);
  await expect(result(page)).toContainText("trägt eine eigene worker.json");
  expect(await page.evaluate(() => window.__calls)).toEqual([]);
});
