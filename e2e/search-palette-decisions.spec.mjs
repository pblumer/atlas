// The search palette finds decisions as well as processes: a deployed decision once,
// under its label and also under the identifier processes call it by (ADR-0385), and
// the DMN rule each application holds, with the application it belongs to.
import { test, expect } from "@playwright/test";

const processes = [
  { key: 1186, processId: "proc_sw_software_s2-sap-gui", name: "S2 - SAP GUI: Software-Lebenszyklus", version: 2 },
  { key: 1187, processId: "proc_sw_ml_s2-sap-gui", name: "S2 - SAP GUI: Marktleistung (Strang)", version: 1 },
];
const deployed = [
  { decisionId: "Software-Richtlinie (GF-008)", aliases: ["SwSoftwareRichtlinie"], local: true, evaluations: 1,
    processes: Array.from({ length: 54 }, (_, i) => ({ processId: `p${i}`, name: `P${i}`, key: i + 1, version: 1 })) },
  { decisionId: "Client-Richtlinie (GF-007)", aliases: ["ClientRichtlinie"], local: true, evaluations: 0,
    processes: [{ processId: "c", name: "C", key: 900, version: 1 }] },
];
const apps = [
  { id: "app-sap", name: "PoC PvN GF-008 S2 - SAP GUI" },
  { id: "app-acro", name: "PoC PvN GF-008 S2 - Acrobat Professional" },
];
const refs = [
  { id: "ref-sap", name: "SwSoftwareRichtlinie", modelRef: "sw-software-richtlinie", projectId: "app-sap" },
  { id: "ref-acro", name: "SwSoftwareRichtlinie", modelRef: "sw-software-richtlinie", projectId: "app-acro" },
  { id: "ref-loose", name: "Ungrouped rule", modelRef: "loose-model" },
];

function install(page, { role = "admin", refused = [] } = {}) {
  return page.route("**/api/v1/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (refused.includes(path)) return route.fulfill({ status: 403, json: { error: "forbidden" } });
    if (path.endsWith("/auth/me")) {
      return route.fulfill({ json: { authEnabled: true, user: { id: "u", username: "u", displayName: "U", roles: [role] } } });
    }
    if (path === "/api/v1/processes") return route.fulfill({ json: processes });
    if (path === "/api/v1/decisions/deployed") return route.fulfill({ json: deployed });
    if (path === "/api/v1/dmnrefs") return route.fulfill({ json: refs });
    if (path === "/api/v1/applications") return route.fulfill({ json: apps });
    return route.fulfill({ json: [] });
  });
}

async function open(page) {
  await page.goto("/index.html#/console");
  await page.keyboard.press("Control+K");
  await expect(page.locator("#sp-input")).toBeVisible();
}

const rows = (page) => page.locator("#sp-results .sp-item");

test("a decision is found by the identifier its processes call it by and opens in Operations", async ({ page }) => {
  await install(page);
  await open(page);
  await expect(page.locator("#sp-input")).toHaveAttribute("placeholder", /process or decision/);
  await page.locator("#sp-input").fill("SwSoftwareRichtlinie");

  // The deployed decision first, once, under its label; then the rule of each application.
  await expect(rows(page)).toHaveCount(3);
  const first = rows(page).nth(0);
  await expect(first.locator(".sp-kind")).toHaveText("Decision");
  await expect(first.locator(".sp-name")).toHaveText("Software-Richtlinie (GF-008)");
  await expect(first.locator(".sp-id")).toHaveText("SwSoftwareRichtlinie");
  await expect(first.locator(".sp-meta")).toHaveText("54 processes");
  await expect(first.locator(".sp-go")).toHaveText("Operations →");
  await expect(first).toHaveClass(/\bon\b/);
  for (const [i, app] of [[1, "PoC PvN GF-008 S2 - Acrobat Professional"], [2, "PoC PvN GF-008 S2 - SAP GUI"]]) {
    await expect(rows(page).nth(i).locator(".sp-kind")).toHaveText("DMN");
    await expect(rows(page).nth(i).locator(".sp-name")).toHaveText("SwSoftwareRichtlinie");
    await expect(rows(page).nth(i).locator(".sp-id")).toHaveText(app);
    await expect(rows(page).nth(i).locator(".sp-go")).toHaveText("Modeler →");
  }

  // ←/→ belong to processes; on a decision they change nothing.
  await page.keyboard.press("ArrowRight");
  await expect(rows(page).nth(0).locator(".sp-go")).toHaveText("Operations →");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#\/operations\/decisions\/Software-Richtlinie%20\(GF-008\)$/);
  await expect(page.locator("#sp-input")).toHaveCount(0);
});

test("a DMN rule is found by its application and opens in the Modeler", async ({ page }) => {
  await install(page);
  await open(page);
  await page.locator("#sp-input").fill("sap gui");
  await expect(rows(page)).toHaveCount(3);
  await expect(rows(page).nth(0).locator(".sp-kind")).toHaveText("Process");
  await expect(rows(page).nth(1).locator(".sp-kind")).toHaveText("Process");
  await expect(rows(page).nth(2).locator(".sp-kind")).toHaveText("DMN");
  await rows(page).nth(2).click();
  await expect(page).toHaveURL(/#\/modeler\/dmn\/ref-sap$/);
});

test("a rule in no application says which model it reads, and the label finds its decision", async ({ page }) => {
  await install(page);
  await open(page);
  await page.locator("#sp-input").fill("ungrouped");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).nth(0).locator(".sp-id")).toHaveText("loose-model");

  await page.locator("#sp-input").fill("client-richt");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).nth(0).locator(".sp-meta")).toHaveText("1 process");
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#\/operations\/decisions\/Client-Richtlinie%20\(GF-007\)$/);
});

test("what a role may not read is left out, and nothing found says so", async ({ page }) => {
  await install(page, { role: "viewer" });
  const asked = [];
  page.on("request", (r) => asked.push(new URL(r.url()).pathname));
  await open(page);
  await page.locator("#sp-input").fill("Richtlinie");
  await expect(page.locator("#sp-results .sp-empty")).toHaveText("Nothing matches.");
  expect(asked).not.toContain("/api/v1/decisions/deployed");
  expect(asked).not.toContain("/api/v1/dmnrefs");
});

test("a list the server refuses leaves the others", async ({ page }) => {
  await install(page, { refused: ["/api/v1/dmnrefs", "/api/v1/applications"] });
  await open(page);
  await page.locator("#sp-input").fill("SwSoftwareRichtlinie");
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).nth(0).locator(".sp-kind")).toHaveText("Decision");
});

test("a long list says how many more there are", async ({ page }) => {
  for (let i = 0; i < 60; i++) refs.push({ id: `many-${i}`, name: `Bulk rule ${i}`, modelRef: "bulk" });
  try {
    await install(page);
    await open(page);
    await page.locator("#sp-input").fill("bulk rule");
    await expect(rows(page)).toHaveCount(50);
    await expect(page.locator("#sp-results .sp-more")).toHaveText("+ 10 more — type more of the name");
  } finally {
    refs.splice(3);
  }
});
