// The server-logs page filters the tail by level and by text in the browser, keeps
// the filter in its address, and copies only the lines it shows.
import { test, expect } from "@playwright/test";

const lines = [
  'time=2026-12-15T09:32:14.230Z level=INFO msg=login event=auth.login username=sven',
  'time=2026-12-15T09:32:19.292Z level=INFO msg="published a recovery checkpoint" event=checkpoint.published',
  'time=2026-12-15T10:02:02.521Z level=WARN msg="connector call slow" worker=billing-rest',
  'time=2026-12-15T10:45:24.795Z level=ERROR+2 msg="job failed" event=job.failed message=boom',
  '{"time":"2026-12-15T11:02:12Z","level":"DEBUG","msg":"poll"}',
  '2026/12/15 11:32:16 WARN generated a vault master key',
];

async function install(page, { extra = [] } = {}) {
  await page.addInitScript(() => {
    window.__copied = [];
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText: (text) => { window.__copied.push(text); return Promise.resolve(); } },
    });
  });
  await page.route("**/api/v1/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/auth/me")) {
      return route.fulfill({ json: { authEnabled: true, user: { id: "u", username: "u", displayName: "U", roles: ["admin"] } } });
    }
    if (path === "/api/v1/logs") return route.fulfill({ json: { lines: [...lines, ...extra] } });
    return route.fulfill({ json: [] });
  });
}

const level = (page, id) => page.locator(`#log-levels [data-level="${id}"]`);
const shownLines = (page) => page.locator("#log-out .log-line");

test("the level buttons count each level and show only the levels pressed", async ({ page }) => {
  await install(page);
  await page.goto("/index.html#/console/logs");

  await expect(shownLines(page)).toHaveCount(6);
  await expect(page.locator("#log-shown")).toHaveText("6 lines");
  for (const [id, label, n] of [["error", "Error", 1], ["warn", "Warn", 2], ["info", "Info", 2], ["debug", "Debug", 1]]) {
    await expect(level(page, id)).toHaveText(`${label} ${n}`);
    await expect(level(page, id)).toHaveAttribute("aria-pressed", "false");
  }
  // Every line names a level, so there is no "Other".
  await expect(level(page, "other")).toHaveCount(0);

  await level(page, "warn").click();
  await level(page, "error").click();
  await expect(level(page, "warn")).toHaveAttribute("aria-pressed", "true");
  await expect(shownLines(page)).toHaveCount(3);
  await expect(page.locator("#log-out .log-line.error")).toContainText("job failed");
  await expect(page.locator("#log-out .log-line.warn")).toHaveCount(2);
  await expect(page.locator("#log-shown")).toHaveText("Showing 3 of 6 lines · Copy copies only the lines shown");
  await expect(page).toHaveURL(/#\/console\/logs\?level=warn,error$/);

  // A second press releases the level; none pressed shows everything.
  await level(page, "warn").click();
  await level(page, "error").click();
  await expect(shownLines(page)).toHaveCount(6);
  await expect(page).toHaveURL(/#\/console\/logs$/);
});

test("the text filter narrows within the levels pressed and says when nothing matches", async ({ page }) => {
  await install(page);
  await page.goto("/index.html#/console/logs");
  await expect(shownLines(page)).toHaveCount(6);

  await page.locator("#log-q").fill("EVENT=");
  await expect(shownLines(page)).toHaveCount(3);
  await level(page, "info").click();
  await expect(shownLines(page)).toHaveCount(2);
  await expect(page).toHaveURL(/\?level=info&q=EVENT%3D$/);

  await page.locator("#log-q").fill("no such thing");
  await expect(shownLines(page)).toHaveCount(0);
  await expect(page.locator("#log-out")).toHaveText("No line matches the filter.");
});

test("a filtered address opens filtered, and Copy copies only the lines shown", async ({ page }) => {
  await install(page);
  await page.goto("/index.html#/console/logs?level=error,warn,bogus&q=vault");

  await expect(level(page, "error")).toHaveAttribute("aria-pressed", "true");
  await expect(level(page, "warn")).toHaveAttribute("aria-pressed", "true");
  await expect(level(page, "info")).toHaveAttribute("aria-pressed", "false");
  await expect(page.locator("#log-q")).toHaveValue("vault");
  await expect(shownLines(page)).toHaveCount(1);
  await expect(shownLines(page)).toHaveText("2026/12/15 11:32:16 WARN generated a vault master key");

  await page.locator("#log-copy").click();
  await expect.poll(() => page.evaluate(() => window.__copied)).toEqual(["2026/12/15 11:32:16 WARN generated a vault master key"]);
  await expect(page.locator("#toast")).toContainText("Copied 1 log line");

  // Nothing shown is nothing to copy.
  await page.locator("#log-q").fill("no such thing");
  await page.locator("#log-copy").click();
  await expect(page.locator("#toast")).toContainText("Nothing to copy yet");
});

test("a line naming no level is counted as Other and can be shown alone", async ({ page }) => {
  await install(page, { extra: ["panic: runtime error: index out of range"] });
  await page.goto("/index.html#/console/logs");

  await expect(level(page, "other")).toHaveText("Other 1");
  await level(page, "other").click();
  await expect(shownLines(page)).toHaveCount(1);
  await expect(shownLines(page)).toHaveText("panic: runtime error: index out of range");
});

test("an empty tail says so and offers nothing to copy", async ({ page }) => {
  await page.route("**/api/v1/**", (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/auth/me")) {
      return route.fulfill({ json: { authEnabled: true, user: { id: "u", username: "u", displayName: "U", roles: ["admin"] } } });
    }
    if (path === "/api/v1/logs") return route.fulfill({ json: { lines: [] } });
    return route.fulfill({ json: [] });
  });
  await page.goto("/index.html#/console/logs");
  await expect(page.locator("#log-out")).toHaveText("(no log lines captured yet)");
  await expect(page.locator("#log-shown")).toHaveText("");
  await expect(level(page, "error")).toHaveText("Error 0");
});
