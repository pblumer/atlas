// The dialogs around moving an application's source to another installation
// (ADR-0467, amended 2026-10-21), and several applications as one set
// (ADR-0593).
//
// A download carries the application's processes, forms and decisions, and its
// constant values only when that is ticked: they belong to this installation, and a
// tree kept in a repository should not carry INT's values. What the processes read
// from the installation and no download carries — server constants, application
// constants without a value here, configured workers unless ticked (their
// configuration then travels, never their secret) — is listed before the download,
// so whoever moves the application knows what the target has to have. The import
// answers the same list as the target stands, and names what is still missing there
// before anybody publishes.
//
// It lives in its own module for the reason the pick dialog does: app.js boots the
// whole console on import, so anything left inside it is only ever exercised by hand.

import { t, plural } from "./i18n.js";

const esc = (s) => String(s == null ? "" : s).replace(/[&<>"']/g, (c) =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

// KINDS are the kinds of need, in the order the dialogs list them, with where an
// installation sets each up — both as catalogue keys.
const KINDS = [
  { kind: "server-constant", title: "transfer.kind.serverConstant", where: "transfer.kind.serverConstantWhere" },
  { kind: "application-constant", title: "transfer.kind.applicationConstant", where: "transfer.kind.applicationConstantWhere" },
  { kind: "worker", title: "transfer.kind.worker", where: "transfer.kind.workerWhere" },
];

// STATES says what each state means where it is reported, as a catalogue key.
const STATES = {
  set: "transfer.state.set",
  missing: "transfer.state.missing",
  fallback: "transfer.state.fallback",
  "type-mismatch": "transfer.state.typeMismatch",
  configured: "transfer.state.configured",
  "other-type": "transfer.state.otherType",
  unusable: "transfer.state.unusable",
};

// OPEN are the states that leave a need unanswered: an instance would run without
// the value, with another type, or park at a worker that is not there.
const OPEN = new Set(["missing", "type-mismatch", "other-type", "unusable"]);

// openNeeds lists the needs an import left unanswered.
export function openNeeds(needs) {
  return (needs || []).filter((n) => OPEN.has(n.state));
}

// needLine renders one need: its name and type, which processes read it, and, when
// state is given, how the installation in question answers it.
function needLine(n, { state = true, note = "" } = {}) {
  const type = n.type ? ` <span class="muted">${esc(n.type)}</span>` : "";
  const fallback = n.fallback && n.kind !== "worker" ? ` <span class="muted">${esc(t("transfer.hasFallback"))}</span>` : "";
  const processes = (n.processes || []).length
    ? ` <span class="muted small">— ${esc(n.processes.join(", "))}</span>` : "";
  const st = state && n.state
    ? ` <span class="need-state" data-state="${esc(n.state)}">${esc(STATES[n.state] ? t(STATES[n.state]) : n.state)}${n.detail ? `: ${esc(n.detail)}` : ""}</span>`
    : "";
  return `<li data-need="${esc(n.kind)}/${esc(n.name)}"><code>${esc(n.name)}</code>${type}${fallback}${processes}${st}${note}</li>`;
}

// needGroups renders the needs grouped by kind; line renders each.
function needGroups(needs, line) {
  return KINDS.map((k) => {
    const items = needs.filter((n) => n.kind === k.kind);
    if (!items.length) return "";
    return `<section class="need-group" data-kind="${k.kind}">
        <h3>${esc(t(k.title))} <span class="muted">(${items.length})</span></h3>
        <p class="muted small">${esc(t("transfer.setUpUnder", { where: t(k.where) }))}</p>
        <ul>${items.map(line).join("")}</ul>
      </section>`;
  }).join("");
}

// mountModal shows a dialog and wires closing it: the close button, Escape, a click
// outside and any [data-cancel] finish it with null. finish(result) removes it, and
// done resolves to the result.
function mountModal(className, title, body, foot) {
  const ov = document.createElement("div");
  ov.className = "modal-ov";
  ov.innerHTML = `
    <div class="modal ${className}" role="dialog" aria-modal="true" aria-label="${esc(title)}">
      <div class="modal-head">
        <h2>${esc(title)}</h2>
        <button type="button" class="icon-btn" data-x aria-label="${esc(t("common.close"))}" title="${esc(t("common.close"))}">✕</button>
      </div>
      <div class="modal-body">${body}</div>
      <div class="modal-foot"><span></span><span class="modal-actions">${foot}</span></div>
    </div>`;
  let resolveDone;
  const done = new Promise((resolve) => { resolveDone = resolve; });
  let settled = false;
  const onKey = (e) => { if (e.key === "Escape") finish(null); };
  const finish = (result) => {
    if (settled) return;
    settled = true;
    ov.remove();
    document.removeEventListener("keydown", onKey);
    resolveDone(result);
  };
  document.body.appendChild(ov);
  document.addEventListener("keydown", onKey);
  ov.addEventListener("mousedown", (e) => { if (e.target === ov) finish(null); });
  ov.querySelector("[data-x]").addEventListener("click", () => finish(null));
  ov.querySelectorAll("[data-cancel]").forEach((b) => b.addEventListener("click", () => finish(null)));
  return { ov, done, finish };
}

// catalogueLabel is a catalogue as a person reads it: its name, else its id.
const catalogueLabel = (c) => (c.texts && (c.texts.en || c.texts.de || Object.values(c.texts)[0])) || c.id;

// openSourceDownload asks what the application's package carries — its constant
// values, and the catalogues that sell it — and shows what the target needs. info is
// GET /api/v1/applications/{id}/needs. With catalogues ticked the download is the
// package (GET …/package), asked first for a preview whose warnings are shown before
// anything is downloaded; preview(url) answers it. Resolves to the download's URL, or
// null on cancel.
export function openSourceDownload({ id, info, preview }) {
  const held = (info && info.constants) || 0;
  const needs = (info && info.needs) || [];
  const unread = (info && info.unread) || [];
  const catalogs = (info && info.catalogs) || [];
  const app = encodeURIComponent(id);
  // The workers the processes name and this server configures: those a package can
  // carry (ADR-draft-package-carries-workers).
  const workers = needs.filter((n) => n.kind === "worker" && n.state && n.state !== "missing").length;
  const carriedNote = (n, carried) => {
    if (n.kind === "application-constant") {
      return n.state === "set" && carried.constants
        ? ` <span class="need-carried">${esc(t("transfer.valueTravels"))}</span>`
        : ` <span class="need-carried">${esc(t("transfer.setOnTarget"))}</span>`;
    }
    if (n.kind === "worker" && carried.workers && n.state && n.state !== "missing") {
      return ` <span class="need-carried">${esc(t("transfer.workerTravels"))}</span>`;
    }
    return "";
  };
  const list = (carried) => needs.length
    ? needGroups(needs, (n) => needLine(n, { state: false, note: carriedNote(n, carried) }))
    : `<p class="muted">${esc(t("transfer.readsNothing"))}</p>`;
  const catalogList = catalogs.length
    ? `<ul class="package-catalogs">${catalogs.map((c) => `
        <li><label><input type="checkbox" name="catalog" value="${esc(c.id)}"${c.bound ? " checked" : ""}>
          ${esc(catalogueLabel(c))} <code>${esc(c.id)}</code>${c.bound
            ? ` <span class="need-carried">${esc(t("transfer.sellsThis"))}</span>` : ""}</label></li>`).join("")}</ul>`
    : `<p class="muted small">${esc(t("transfer.noCatalogue"))}</p>`;
  const body = `
    <p>${esc(t("transfer.carries"))}</p>
    <label class="source-constants"><input type="checkbox" name="withConstants"${held ? " checked" : " disabled"}>
      ${esc(held ? plural("transfer.withConstants", held) : t("transfer.noConstants"))}</label>
    <p class="muted small">${esc(t("transfer.constantsHint"))}</p>
    <label class="source-workers"><input type="checkbox" name="withWorkers"${workers ? " checked" : " disabled"}>
      ${esc(workers ? plural("transfer.withWorkers", workers) : t("transfer.noWorkers"))}</label>
    <p class="muted small">${esc(t("transfer.workersHint"))}</p>
    <h3 class="needs-title">${esc(t("transfer.catalogues"))}</h3>
    <p class="muted small">${esc(t("transfer.cataloguesHint"))}</p>
    ${catalogList}
    <div class="package-warnings" hidden></div>
    <h3 class="needs-title">${esc(t("transfer.needsTitle"))}</h3>
    <div class="source-needs">${list({ constants: held > 0, workers: workers > 0 })}</div>
    ${unread.length ? `<p class="muted small source-unread">${esc(plural("transfer.unread", unread.length))}
      ${unread.map((u) => `<code>${esc(u)}</code>`).join(", ")}.</p>` : ""}`;
  const foot = `<button type="button" class="btn ghost" data-cancel>${esc(t("common.cancel"))}</button>
    <button type="button" class="btn" data-ok>${esc(t("transfer.download"))}</button>`;
  const { ov, done, finish } = mountModal("source-download", t("transfer.exportTitle"), body, foot);
  const box = ov.querySelector('[name="withConstants"]');
  const workerBox = ov.querySelector('[name="withWorkers"]');
  const ok = ov.querySelector("[data-ok]");
  const warnings = ov.querySelector(".package-warnings");
  // A selection the warnings were shown for; downloading it again needs no second look.
  let warned = null;
  const url = () => {
    const ticked = [...ov.querySelectorAll('[name="catalog"]:checked')].map((b) => b.value);
    const q = new URLSearchParams();
    if (box.checked) q.set("constants", "true");
    // Workers ride in a package; a plain source tree carries none.
    const withWorkers = workerBox.checked && !workerBox.disabled;
    if (withWorkers) q.set("workers", "true");
    ticked.forEach((c) => q.append("catalog", c));
    const query = q.toString();
    return `/api/v1/applications/${app}/${ticked.length || withWorkers ? "package" : "source"}${query ? "?" + query : ""}`;
  };
  const reset = () => {
    warned = null;
    warnings.hidden = true;
    ok.textContent = t("transfer.download");
  };
  const relist = () => {
    ov.querySelector(".source-needs").innerHTML = list({ constants: box.checked, workers: workerBox.checked && !workerBox.disabled });
  };
  box.addEventListener("change", relist);
  workerBox.addEventListener("change", () => { reset(); relist(); });
  ov.querySelectorAll('[name="catalog"]').forEach((b) => b.addEventListener("change", reset));
  ok.addEventListener("click", async () => {
    const target = url();
    if (!target.includes("/package") || !preview || warned === target) return finish(target);
    ok.disabled = true;
    let p;
    try {
      p = await preview(target + "&preview=true");
    } catch (e) {
      warnings.hidden = false;
      warnings.innerHTML = `<div class="deploy-warnings"><b>&#9888; ${esc(t("transfer.cannotWrite"))}</b>
        <ul><li>${esc((e && e.message) || e)}</li></ul></div>`;
      ok.disabled = false;
      return;
    }
    ok.disabled = false;
    if (!(p.warnings || []).length) return finish(target);
    warned = target;
    warnings.hidden = false;
    warnings.innerHTML = `<div class="deploy-warnings"><b>&#9888; ${esc(t("transfer.notAsHere"))}</b>
      <ul>${p.warnings.map((w) => `<li>${esc(w)}</li>`).join("")}</ul></div>`;
    ok.textContent = t("transfer.downloadAnyway");
  });
  ok.focus();
  return done;
}

// openPackageSetDownload asks which applications move together, and what their set
// carries (ADR-0593): their constant values, and the
// catalogues that sell them, once for all. applications are those the person may
// read, as GET /api/v1/applications lists them; needs(id) answers GET
// /api/v1/applications/{id}/needs for one of them, asked when it is ticked, because
// that is where the catalogues on offer come from; preview(url) answers the set's
// preview, asked before a set with catalogues downloads, so its warnings are read
// first. Resolves to the download's URL, or null on cancel.
export function openPackageSetDownload({ applications, needs, preview }) {
  const rows = applications.length
    ? `<ul class="package-applications">${applications.map((a) => `
        <li><label><input type="checkbox" name="application" value="${esc(a.id)}">
          ${esc(a.name)}${a.key ? ` <code>${esc(a.key)}</code>` : ""}</label></li>`).join("")}</ul>`
    : `<p class="muted">${esc(t("transfer.set.none"))}</p>`;
  const body = `
    <p>${esc(t("transfer.set.intro"))}</p>
    <label class="package-all"><input type="checkbox" name="all"${applications.length ? "" : " disabled"}>
      ${esc(t("transfer.set.all"))}</label>
    ${rows}
    <label class="source-constants"><input type="checkbox" name="withConstants" checked>
      ${esc(t("transfer.set.withConstants"))}</label>
    <p class="muted small">${esc(t("transfer.constantsHint"))}</p>
    <label class="source-workers"><input type="checkbox" name="withWorkers" checked>
      ${esc(t("transfer.set.withWorkers"))}</label>
    <p class="muted small">${esc(t("transfer.workersHint"))}</p>
    <h3 class="needs-title">${esc(t("transfer.catalogues"))}</h3>
    <p class="muted small">${esc(t("transfer.set.cataloguesHint"))}</p>
    <div class="package-set-catalogs"><p class="muted small">${esc(t("transfer.set.pick"))}</p></div>
    <div class="package-warnings" hidden></div>`;
  const foot = `<button type="button" class="btn ghost" data-cancel>${esc(t("common.cancel"))}</button>
    <button type="button" class="btn" data-ok disabled>${esc(t("transfer.download"))}</button>`;
  const { ov, done, finish } = mountModal("source-download package-set-download", t("transfer.set.title"), body, foot);
  const ok = ov.querySelector("[data-ok]");
  const all = ov.querySelector('[name="all"]');
  const constants = ov.querySelector('[name="withConstants"]');
  const workersBox = ov.querySelector('[name="withWorkers"]');
  const catalogBox = ov.querySelector(".package-set-catalogs");
  const warnings = ov.querySelector(".package-warnings");
  const boxes = [...ov.querySelectorAll('[name="application"]')];
  const ticked = () => boxes.filter((b) => b.checked).map((b) => b.value);
  // What each application's needs answered, and what the person decided about each
  // catalogue; a catalogue nobody decided is ticked while it sells a ticked
  // application.
  const known = new Map();
  const decided = new Map();
  let warned = null;
  let round = 0;
  const reset = () => {
    warned = null;
    warnings.hidden = true;
    ok.textContent = t("transfer.download");
  };
  const fail = (title, e) => {
    warnings.hidden = false;
    warnings.innerHTML = `<div class="deploy-warnings"><b>&#9888; ${esc(title)}</b>
      <ul><li>${esc((e && e.message) || e)}</li></ul></div>`;
  };
  const renderCatalogs = () => {
    const offered = new Map();
    for (const id of ticked()) {
      for (const c of (known.get(id) || {}).catalogs || []) {
        const seen = offered.get(c.id);
        offered.set(c.id, { ...c, bound: !!c.bound || !!(seen && seen.bound) });
      }
    }
    if (!ticked().length) {
      catalogBox.innerHTML = `<p class="muted small">${esc(t("transfer.set.pick"))}</p>`;
      return;
    }
    catalogBox.innerHTML = offered.size
      ? `<ul class="package-catalogs">${[...offered.values()].map((c) => `
          <li><label><input type="checkbox" name="catalog" value="${esc(c.id)}"${(decided.has(c.id) ? decided.get(c.id) : c.bound) ? " checked" : ""}>
            ${esc(catalogueLabel(c))} <code>${esc(c.id)}</code>${c.bound
              ? ` <span class="need-carried">${esc(t("transfer.set.sells"))}</span>` : ""}</label></li>`).join("")}</ul>`
      : `<p class="muted small">${esc(t("transfer.noCatalogue"))}</p>`;
    catalogBox.querySelectorAll('[name="catalog"]').forEach((b) => b.addEventListener("change", () => {
      decided.set(b.value, b.checked);
      reset();
    }));
  };
  const changed = async () => {
    reset();
    const ids = ticked();
    all.checked = ids.length > 0 && ids.length === boxes.length;
    ok.disabled = true;
    // A slower answer to an earlier selection must not overwrite a later one.
    const mine = ++round;
    try {
      await Promise.all(ids.filter((id) => !known.has(id)).map(async (id) => known.set(id, await needs(id))));
    } catch (e) {
      if (mine === round) fail(t("transfer.set.loadFailed"), e);
      return;
    }
    if (mine !== round) return;
    renderCatalogs();
    ok.disabled = ids.length === 0;
  };
  boxes.forEach((b) => b.addEventListener("change", changed));
  all.addEventListener("change", () => {
    boxes.forEach((b) => { b.checked = all.checked; });
    changed();
  });
  constants.addEventListener("change", reset);
  workersBox.addEventListener("change", reset);
  const url = () => {
    const q = new URLSearchParams();
    ticked().forEach((id) => q.append("application", id));
    if (constants.checked) q.set("constants", "true");
    if (workersBox.checked) q.set("workers", "true");
    [...catalogBox.querySelectorAll('[name="catalog"]:checked')].forEach((b) => q.append("catalog", b.value));
    return "/api/v1/applications/packages?" + q.toString();
  };
  ok.addEventListener("click", async () => {
    const target = url();
    if (!target.includes("catalog=") || !preview || warned === target) return finish(target);
    ok.disabled = true;
    let p;
    try {
      p = await preview(target + "&preview=true");
    } catch (e) {
      fail(t("transfer.cannotWrite"), e);
      ok.disabled = false;
      return;
    }
    ok.disabled = false;
    if (!(p.warnings || []).length) return finish(target);
    warned = target;
    warnings.hidden = false;
    warnings.innerHTML = `<div class="deploy-warnings"><b>&#9888; ${esc(t("transfer.notAsHere"))}</b>
      <ul>${p.warnings.map((w) => `<li>${esc(w)}</li>`).join("")}</ul></div>`;
    ok.textContent = t("transfer.downloadAnyway");
  });
  (boxes[0] || ov.querySelector("[data-cancel]")).focus();
  return done;
}

// needsReport says whether an import answer has anything for showImportNeeds.
export function needsReport(result) {
  return !!result && (openNeeds(result.needs).length > 0 || (result.constantsNotSet || []).length > 0 ||
    (result.needsUnread || []).length > 0 || (result.warnings || []).length > 0);
}

// showImportNeeds tells what an import left for this installation to set up: the needs
// it does not answer, the constants it did not set because the caller is not an
// administrator, the processes whose needs it could not read, and what the publish
// and the catalogue import warned about (warnings). Resolves when it is closed.
export function showImportNeeds(result) {
  const open = openNeeds(result.needs);
  const notSet = result.constantsNotSet || [];
  const unread = result.needsUnread || [];
  const body = `
    <p>${esc(t("transfer.import.intro"))}</p>
    ${needGroups(open, (n) => needLine(n))}
    ${notSet.length ? `<section class="need-group" data-kind="not-set">
        <h3>${esc(t("transfer.import.notSet"))} <span class="muted">(${notSet.length})</span></h3>
        <p class="muted small">${esc(t("transfer.import.notSetHint"))}</p>
        <ul>${notSet.map((n) => `<li><code>${esc(n)}</code></li>`).join("")}</ul>
      </section>` : ""}
    ${unread.length ? `<p class="muted small source-unread">${esc(plural("transfer.unreadNow", unread.length))}
      ${unread.map((u) => `<code>${esc(u)}</code>`).join(", ")}.</p>` : ""}
    ${(result.warnings || []).length ? `<section class="need-group" data-kind="warnings">
        <h3>${esc(t("transfer.import.warnings"))} <span class="muted">(${result.warnings.length})</span></h3>
        <ul>${result.warnings.map((w) => `<li>${esc(w)}</li>`).join("")}</ul>
      </section>` : ""}
    <p class="muted small">${esc(t("transfer.import.publishHint"))}</p>`;
  const { ov, done, finish } = mountModal("import-needs", t("transfer.import.title", { name: result.name || t("transfer.import.it") }), body,
    `<button type="button" class="btn" data-done>${esc(t("common.close"))}</button>`);
  ov.querySelector("[data-done]").addEventListener("click", () => finish(true));
  ov.querySelector("[data-done]").focus();
  return done;
}
