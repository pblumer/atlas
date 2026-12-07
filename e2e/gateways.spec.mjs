// End-to-end tests for gateway behaviour in the token simulation
// (api/web/token-simulation.js), driven through the real vendored bpmn-js in a headless
// browser. Covers the exclusive choice (and auto-decide), the parallel fork/join, the
// inclusive subset split (ADR-0096), and the OR-join by Table 13.3's path rule (ADR-0572).
import { test, expect } from "@playwright/test";
import { open, spawn, call, click, stats, waitForStats, hasHere } from "./lib.mjs";

test("exclusive gateway pauses for a choice and routes the token down the picked branch", async ({
  page,
}) => {
  await open(page, "xor.bpmn");
  await spawn(page, "Start");
  await call(page, "step"); // Start -> gateway
  await waitForStats(page, () => window.__sim.stats().deciding === true);

  // Pick branch B; the token must travel to TaskB and rest there, not TaskA.
  await click(page, "fb");
  await page.waitForFunction(
    () => document.querySelector('[data-element-id="TaskB"]')?.classList.contains("atlas-sim-here"),
    null,
    { timeout: 8000 },
  );
  expect(await hasHere(page, "TaskB")).toBe(true);
  expect(await hasHere(page, "TaskA")).toBe(false);
});

test("exclusive gateway: auto-decide runs the model to completion without a click", async ({
  page,
}) => {
  await open(page, "xor.bpmn", { auto: true });
  await spawn(page, "Start");
  await call(page, "play");
  await waitForStats(page, () => {
    const s = window.__sim.stats();
    return s.completed === 1 && s.live === 0;
  });
  expect(await stats(page)).toMatchObject({ completed: 1, live: 0, deciding: false });
});

test("parallel gateway forks both branches and the join merges to one completion", async ({
  page,
}) => {
  await open(page, "parallel.bpmn");
  await spawn(page, "Start");
  await call(page, "step"); // Start -> split
  await page.waitForFunction(
    () => document.querySelector('[data-element-id="Gw_s"]')?.classList.contains("atlas-sim-here"),
    null,
    { timeout: 8000 },
  );

  // Fork: after departing the split, BOTH branches must hold a token at once.
  await call(page, "step");
  await page.waitForFunction(
    () => {
      const here = (id) =>
        document.querySelector(`[data-element-id="${id}"]`)?.classList.contains("atlas-sim-here");
      return here("TaskA") && here("TaskB");
    },
    null,
    { timeout: 8000 },
  );
  expect(await hasHere(page, "TaskA")).toBe(true);
  expect(await hasHere(page, "TaskB")).toBe(true);

  // Join merges the two tokens into one, so the process completes exactly once.
  await call(page, "play");
  await waitForStats(page, () => {
    const s = window.__sim.stats();
    return s.completed === 1 && s.live === 0;
  });
  expect(await stats(page)).toMatchObject({ completed: 1, live: 0 });
});

test("inclusive gateway activates a subset and the OR-join fires once for it", async ({
  page,
}) => {
  await open(page, "inclusive.bpmn");
  await spawn(page, "Start");
  await call(page, "step"); // Start -> split
  await waitForStats(page, () => window.__sim.stats().deciding === true);

  // Arm A and C only (skip B), then confirm by clicking the gateway.
  await click(page, "fa");
  await click(page, "fc");
  await click(page, "Gw_s");

  // The OR-join must fire once no token can still reach it (B never activated). If it wrongly
  // waited for all three incoming branches it would deadlock and this would time out.
  await call(page, "play");
  await waitForStats(
    page,
    () => {
      const s = window.__sim.stats();
      return s.completed === 1 && s.live === 0;
    },
    12000,
  );
  expect(await stats(page)).toMatchObject({ completed: 1, live: 0 });
});

// orJoinFiresEarly drives inclusive-pathrule.bpmn up to the point where the two rules part:
// A's token reaches the join while X's token waits at the choice Gw_r. Gw_r can still reach
// the join's occupied flow (via A), so under Table 13.3 it does not block and the join fires
// for A at once. Under the old quiescence rule it waited, and nothing completed here.
async function orJoinFiresEarly(page) {
  await open(page, "inclusive-pathrule.bpmn");
  await spawn(page, "Start");
  await call(page, "step"); // Start -> split
  await waitForStats(page, () => window.__sim.stats().deciding === true);
  await click(page, "fa");
  await click(page, "fx");
  await click(page, "Gw_s");
  await call(page, "play");
  await waitForStats(
    page,
    () => {
      const s = window.__sim.stats();
      return s.completed === 1 && s.deciding === true;
    },
    12000,
  );
  expect(await hasHere(page, "Gw_r")).toBe(true);
}

test("OR-join fires for a token that can also reach its occupied flow, then again for it", async ({
  page,
}) => {
  await orJoinFiresEarly(page);
  // X's token goes to A, the flow the join already fired for: a second firing of its own.
  await click(page, "ta");
  await call(page, "play");
  await waitForStats(page, () => {
    const s = window.__sim.stats();
    return s.completed === 2 && s.live === 0;
  });
  expect(await stats(page)).toMatchObject({ completed: 2, live: 0, deciding: false });
});

test("OR-join fires again when the waiting token takes the empty flow", async ({ page }) => {
  await orJoinFiresEarly(page);
  // X's token goes to B: under the old rule the join merged it with A's into one completion.
  await click(page, "tb");
  await call(page, "play");
  await waitForStats(page, () => {
    const s = window.__sim.stats();
    return s.completed === 2 && s.live === 0;
  });
  expect(await stats(page)).toMatchObject({ completed: 2, live: 0, deciding: false });
});

// orJoinWaitsForBoundary drives inclusive-boundary.bpmn to the point where one token is
// parked on the join and one rests on TaskX. TaskX's own flow reaches no flow of the join,
// but its boundary event Bx leads to the join's empty flow. The engine counts the armed
// boundary event as a token of its own, so the join waits: one resting token, not two.
async function orJoinWaitsForBoundary(page) {
  await open(page, "inclusive-boundary.bpmn");
  await spawn(page, "Start");
  await call(page, "step"); // Start -> split
  await waitForStats(page, () => window.__sim.stats().deciding === true);
  await click(page, "fa");
  await click(page, "fx");
  await click(page, "Gw_s");
  // Settled: nothing travels, TaskX holds one token and the join holds the other.
  await waitForStats(page, () => {
    const s = window.__sim.stats();
    return s.flying === 0 && s.live === 1 && s.parked === 1;
  });
  expect(await hasHere(page, "TaskX")).toBe(true);
  expect(await hasHere(page, "Gw_j")).toBe(false);
  expect(await stats(page)).toMatchObject({ completed: 0, live: 1, parked: 1 });
}

// settled waits until no token travels, rests or is parked, so the completion count read
// afterwards is final.
const settled = (page) =>
  waitForStats(page, () => {
    const s = window.__sim.stats();
    return s.flying === 0 && s.live === 0 && s.parked === 0;
  });

test("OR-join waits for a boundary event that leads to its empty flow, and joins its token", async ({
  page,
}) => {
  await orJoinWaitsForBoundary(page);
  // The boundary event fires: its token arrives on the empty flow and the join fires once
  // for both flows.
  await click(page, "Bx");
  await call(page, "play");
  await settled(page);
  expect(await stats(page)).toMatchObject({ completed: 1, live: 0, deciding: false });
});

test("OR-join fires once the activity with the boundary event has completed", async ({ page }) => {
  await orJoinWaitsForBoundary(page);
  // TaskX completes without its boundary event: nothing can reach the empty flow any
  // more, so the join fires for the token it holds. One completion at EndX, one at End.
  await call(page, "play");
  await settled(page);
  expect(await stats(page)).toMatchObject({ completed: 2, live: 0, deciding: false });
});
