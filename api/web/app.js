// Atlas web UI — buildless app shell (ADR-0012). A tiny hash router swaps views
// into #view; heavy widgets (the BPMN modeler) are loaded on demand by editor.js.

import {
  PRESETS, LOOKS, normalizeHex, applyAccent, applyLook, applyCurrent,
  effectiveAccent, hasCustomAccent, currentLook,
  setServerAccent, clearServerAccent, setServerLook, resetServerAccent, syncFromServer,
} from "./theme.js";
import { watchSystemAppearance, currentAppearance, APPEARANCE_EVENT } from "./appearance.js";
import {
  LOGO_URL, BUILTIN_MARK, hasLogoCached, applyLogo, syncLogoFromServer,
  setServerLogo, deleteServerLogo,
} from "./logo.js";
import { enhanceTable } from "./table.js";
import { foldCards, pageOf } from "./fold.js";
import { renderTraceTable, placeTracePop, tablesOf as traceTablesOf, matchedRuleNumbers, fmtVal as traceValue } from "./dmn-trace.js";
import { renderDrgSvg, openDecisionGraph } from "./decision-graph.js";
import { copyText } from "./clipboard.js";
import { failureMessage } from "./apifailure.js";
import { outcomeSummary } from "./importchoices.js";
import { openSourceDownload, openPackageSetDownload, needsReport, showImportNeeds } from "./sourceneeds.js";
import { importPackage, packageSummary } from "./packageimport.js";
import { openBlueprintMarketplace } from "./blueprint-marketplace.js";
import { installFeelAssistant } from "./feel-assistant.js";
import { moduleSymbol } from "./module-icons.js";
import { restoreSummary } from "./restore-report.js";
// Documentation prose is Markdown (ADR-0250). The renderer
// is a module of its own because every surface that shows an element's documentation
// has to agree on what the markup means — and on the escaping that keeps it inert.
import { renderMarkdown, markdownToPlain } from "./markdown.js";
import {
  incidentPill, fmtRaised, resolveIncidentFlow, fixVariablesFlow, fixWorkerFlow, addWorkerFlow,
  incidentWorkerChip, resolveCauseFlow, resolveCauseQuick, resolveSelectionFlow,
  repairFormFlow,
} from "./incidents.js";
import { editWorkerFlow, workerShape, workerCreateBody, workerUsageHTML, openWorkerUsage, deleteWorkerFlow, testWorkerFlow, fillWorkerFieldInfo } from "./workerdialog.js";
// What a Worker Type needs at the provider before any of these fields mean anything,
// plus the deep link into this server's own handbook
// (ADR-0289). The create form is where someone who has
// just installed Atlas stands, so it is the surface that must not assume the reader has
// already read the handbook.
import { workerKindDocHTML } from "./workertypedocs.js";
import { migrateProcessFlow, runningByDefinition } from "./migrationdialog.js";
import { compareVersionsFlow } from "./version-comparison.js";
import { purgeFinishedFlow } from "./historypurge.js";
import { openPickModal } from "./pickmodal.js";
import { openAdoptDialog } from "./adoptdialog.js";
import { openApplicationDeleteDialog, forceReason } from "./deletedialog.js";
import { refDeleteWarning } from "./dmnref-impact.js";
import { versionDeleteState, holderNote } from "./decision-cleanup.js";
import { frozenMark } from "./frozen-decisions.js";
import { t as tr, plural as trPlural, locale as trLocale } from "./i18n.js";
import { loadFolders, loadCounts, openFolderEditor, forgetCatalogue } from "./taskfolders.js";
import { createCompletedView } from "./completedtasks.js";
import { numberMarks } from "./numfmt.js";
import { printTaskDetail } from "./printtask.js";
import { runImport } from "./infomodel-import.js";
import { uploadPicture, PERSON } from "./picturescale.js";
// The form-js viewer is shared with the incident's repair form (ADR-0169), so its lazy
// import and one-time stylesheet injection live in one module rather than here.
import { decisionOptions, formRefusalNames, loadFormViewer, scrollToFirstInvalidField } from "./formviewer.js";
import { attachRemoteSelects, remoteAdapter, taskTransport } from "./remote-select.js";
// A start form does not replace the start variables declared on the process: the ones
// it does not ask for are asked beneath it, with the Modeler's typed fields.
import { uncoveredStartVariables, extraStartFieldsHTML, wireStartJSONEditors, readTypedDeployBody, keepConstantNameInCapitals } from "./startvars.js";
import { secretShapeFor, checkSecretValue, secretHintHTML, secretValueFieldHTML } from "./secret-shapes.js";
// Giving an AI assistant access, as a screen (ADR-0200). Its own module because it
// is a self-contained page and this file is long enough; it takes its dependencies
// as arguments so the import stays one-directional, like every other module here.
import { viewAIAccess } from "./aiaccess.js";
// Favourite and recent diagrams (ADR-0460): the top-bar menu and the
// star beside a diagram in the lists. Its own module for the reason aiaccess.js is.
import { installDiagramShortcuts, setShortcutsEnabled, starButton, noteDiagramOpened } from "./diagram-shortcuts.js";
import { renderKeyFeatures, paintKeyFeatures } from "./key-features.js";
import { fmtDate, fmtDateTime } from "./datefmt.js";
import { mockupsHTML } from "./mockups.js";
import { prefs, loadPrefs, savePrefs } from "./prefs.js";
import { renderDisplaySettings } from "./displaysettings.js";

const view = document.getElementById("view");
// Every topic folds (fold.js). route() gives a view's cards their toggles once the view
// has rendered; this gives them to a page that later redraws itself by replacing the
// view's contents, which is how most pages save, reload and refresh. Only the view's
// own children are watched, never its subtree: the modeler's canvas mutates by the
// thousand, and none of that is a card.
new MutationObserver(() => foldCards(view, pageOf(location.hash))).observe(view, { childList: true });

// navGen guards the async router against re-entrancy. route() is async and
// re-fires on every hashchange, so two navigations can be in flight at once. Each
// bumps navGen; a view handler that renders (or installs a poll timer, or claims
// window.__atlasCleanup) only *after* an await captures navGen at entry and bails
// if a newer navigation has since landed — otherwise its late write clobbers the
// newer view or leaks a timer. editor.js has its own equivalent guard for the
// mounts it owns; this covers the plain view* handlers and the pre-mount awaits in
// their app.js wrappers, which that guard can't see.
let navGen = 0;
const superseded = (gen) => gen !== navGen;

// ---------- API ----------
// apiRaw is the fetch wrapper that also returns the response headers, for the few
// endpoints that say something in one. Pagination is no longer among them: a capped
// listing carries its cap, its total and its cursor in the body
// (ADR-0378), so the
// remaining header readers are about other things — X-Archive-State, which says the
// rows describe instances history retention has deleted. Most callers want just the
// body — see api().
export async function apiRaw(method, path, body, isXML) {
  const opts = { method };
  if (body !== undefined) {
    opts.body = isXML ? body : JSON.stringify(body);
    opts.headers = { "Content-Type": isXML ? "application/xml" : "application/json" };
  }
  const res = await fetch(path, opts);
  const text = await res.text();
  let data = text;
  try { data = text ? JSON.parse(text) : null; } catch { /* keep text */ }
  if (!res.ok) {
    // The message is the readable half; the status and the decoded body ride along for
    // the few callers that need to *act* on the failure rather than report it — a 409
    // that names what is in the way, say (ADR-0163).
    // The message is failureMessage's (apifailure.js): the server's reason, else the
    // status with the text of an answer something in front of the server wrote, and
    // the bare status only for an empty answer — never "", which statusText is over
    // HTTP/2 and which every caller reporting err.message showed as a blank box.
    const err = new Error(failureMessage(res, data));
    err.status = res.status;
    err.body = data;
    throw err;
  }
  return { data, headers: res.headers };
}

export async function api(method, path, body, isXML) {
  return (await apiRaw(method, path, body, isXML)).data;
}

// apiBytes sends a file as the request body, under its own media type.
//
// Separate from api() rather than a fifth parameter on it: what api() takes is a
// value to encode, and what this takes is bytes that are already what they are. The
// server reads the type from the header and validates the bytes against it — an
// upload mislabelled by a browser is refused there, not here.
//
// The failure shape is api()'s, so a caller reports an upload the way it reports
// everything else. It answers the decoded body, or null for none — a document upload
// answers the reference it stored.
export async function apiBytes(method, path, file) {
  const res = await fetch(path, {
    method,
    body: file,
    headers: { "Content-Type": file.type || "application/octet-stream" },
  });
  const text = await res.text();
  let data = text;
  try { data = text ? JSON.parse(text) : null; } catch { /* keep text */ }
  if (!res.ok) {
    const err = new Error(failureMessage(res, data));
    err.status = res.status;
    err.body = data;
    throw err;
  }
  return data;
}

// takeFormDocuments removes from a task's variables the document references its file
// fields hold, and answers them by key: form-js is handed the rest.
function takeFormDocuments(schema, data) {
  const docs = {};
  if (!data || typeof data !== "object") return docs;
  for (const key of fileFieldKeys(schema)) {
    const v = data[key];
    if (v && typeof v === "object" && typeof v.$document === "string") {
      docs[key] = v;
      delete data[key];
    }
  }
  return docs;
}

// offerFormDocuments draws a download link under each file field whose variable names a
// document, and takes the picker away where the field is read-only: such a field only
// hands a file out (ADR-0548, S2). The server lets whoever holds the task read a
// document a variable its form shows names (mayReadDocument), so the link works for
// the person the task is assigned to and not only for an operator. The fields are
// matched to the file inputs by their order, the order the completion matches them in.
function offerFormDocuments(host, schema, docs) {
  const keys = fileFieldKeys(schema);
  const comps = {};
  const walk = (cs) => {
    for (const c of cs || []) {
      if (!c || typeof c !== "object") continue;
      if (c.type === "filepicker" && c.key) comps[c.key] = c;
      if (Array.isArray(c.components)) walk(c.components);
    }
  };
  walk(schema && schema.components);
  const inputs = [...host.querySelectorAll("input[type=file]")];
  keys.forEach((key, i) => {
    const input = inputs[i];
    const ref = docs[key];
    if (!input) return;
    const c = comps[key] || {};
    if (c.readonly || c.disabled) {
      input.disabled = true;
      const field = input.closest(".fjs-form-field") || input.parentElement;
      for (const b of field ? field.querySelectorAll("button") : []) b.style.display = "none";
    }
    if (!ref) return;
    const p = document.createElement("p");
    p.className = "task-doc";
    const a = document.createElement("a");
    a.href = "/api/v1/documents/" + encodeURIComponent(ref.$document);
    a.setAttribute("download", ref.name || "");
    a.dataset.document = ref.$document;
    a.textContent = "⬇ " + tr("tasks.form.download", { name: ref.name || ref.$document });
    p.appendChild(a);
    if (typeof ref.size === "number") {
      const size = document.createElement("span");
      size.className = "muted";
      size.textContent = " (" + (ref.size < 1024 ? ref.size + " B" : Math.ceil(ref.size / 1024) + " KB") + ")";
      p.appendChild(size);
    }
    const field = input.closest(".fjs-form-field") || input.parentElement;
    (field || host).appendChild(p);
  });
}

// fileFieldKeys lists the keys of a form schema's file pickers, in the order form-js
// renders them, which is the order of the file inputs on the page.
function fileFieldKeys(schema) {
  const keys = [];
  const walk = (comps) => {
    for (const c of comps || []) {
      if (!c || typeof c !== "object") continue;
      if (c.type === "filepicker" && c.key) keys.push(c.key);
      if (Array.isArray(c.components)) walk(c.components);
    }
  };
  walk(schema && schema.components);
  return keys;
}

export function toast(msg, kind) {
  const t = document.getElementById("toast");
  t.textContent = msg; t.className = kind || ""; t.hidden = false;
  clearTimeout(toast._t);
  toast._t = setTimeout(() => { t.hidden = true; }, 3200);
}

const esc = (s) => String(s).replace(/[&<>"']/g, (c) =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const fmtTime = (unix) => unix ? fmtDateTime(unix * 1000) : "—";

// ---------- Auth ----------
// AUTH mirrors GET /api/v1/auth/me: whether login is enforced and, if so, who is
// signed in. It gates the whole app in route() and drives the account menu. When
// enforcement is off (the default single-binary build) enabled is false and the
// app behaves exactly as before.
let AUTH = { enabled: false, user: null, loaded: false };

async function loadAuth() {
  try {
    const m = await api("GET", "/api/v1/auth/me");
    AUTH = { enabled: !!(m && m.authEnabled), user: (m && m.user) || null, loaded: true };
    SELF_START = { checked: false, available: false }; // a new identity asks again
  } catch {
    // A 401 from /auth/me means enforcement is on and nobody is signed in.
    AUTH = { enabled: true, user: null, loaded: true };
  }
}

// mayUse reports whether the signed-in person holds a role, which is what the
// server asks of every route they are about to reach
// (ADR-0209). It drives the navigation only: the API is
// the authority, and this keeps the Console from offering a screen whose every
// call would come back 403.
//
// With enforcement off there is nobody to hold a role and nothing is enforced, so
// everything is offered — the same answer the server gives.
const mayUse = (role) => {
  if (!role || role === "any" || !AUTH.enabled) return true;
  const roles = (AUTH.user && AUTH.user.roles) || [];
  return roles.includes("admin") || roles.includes(role);
};

// FEATURES is what this server serves of its optional parts, as /api/v1/info says.
// Today that is one switch: the shop, the catalogue, the orders and the inventory,
// which an operator turns off with --catalogue=false
// (ADR-0434). Until the server has answered,
// everything is offered — the stance the drawer already takes before /auth/me
// answers — and a field an older server does not send reads as on, so a Console in
// front of one keeps the menu it had.
const FEATURES = { catalogue: true, knowledge: undefined, loaded: false };

// loadFeatures asks once — boot and the first navigation share one request — and
// remembers only an answer: signed out, or the server mid-restart, leaves the menu as
// it is and asks again on the next navigation rather than deciding it on a failure.
// It resolves to the info document, or null.
let featuresAsked = null;
function loadFeatures() {
  if (!featuresAsked) {
    featuresAsked = api("GET", "/api/v1/info").then((i) => {
      FEATURES.catalogue = !(i && i.catalogue === false);
      // The knowledge engine is on by default (--knowledge, AKE10), but an answer
      // without the field reads as off: an older server has no engine.
      FEATURES.knowledge = !!(i && i.knowledge === true);
      FEATURES.loaded = true;
      return i;
    }, () => {
      featuresAsked = null;
      return null;
    });
  }
  return featuresAsked;
}

// LINKING is whether the account menu offers "Connected accounts". The page earns
// its place when the server can link an account, or when the person already has an
// account linked or a connection on record — then it is where they withdraw it, even
// after an administrator switched linking off. Everybody else would find a page that
// only says there is nothing to do. Until the server has answered, the entry is
// offered, the stance FEATURES takes; a server without the vault answers 503 and has
// nothing to link and nothing linked. It is asked once per signed-in person, and
// again when an administrator changes the setup (security.js).
const LINKING = { offered: true, user: null };
let linkingAsked = null;
function loadLinking(force) {
  const who = AUTH.user && AUTH.user.id;
  if (!who) return Promise.resolve();
  if (!force && LINKING.user === who && linkingAsked) return linkingAsked;
  LINKING.user = who;
  // A connected system pre-approved for the person, or one they are connected to,
  // is on the same page (ADR-0512 §4), so it offers the entry too — vault or not.
  const systems = api("GET", "/api/v1/me/connected-systems")
    .then((l) => Array.isArray(l) && l.length > 0, () => false);
  linkingAsked = api("GET", "/api/v1/me/connections").then((m) => {
    LINKING.offered = !!(m && ((m.linkable || []).length || (m.identities || []).length || (m.connections || []).length));
  }, (e) => {
    // Anything but 503 is no answer: keep the entry and ask on the next navigation.
    if (e && e.status === 503) LINKING.offered = false;
    else LINKING.user = null;
  }).then(() => systems).then((any) => {
    if (any) LINKING.offered = true;
  }).then(() => updateAccount());
  return linkingAsked;
}

// offered is the one predicate both menus filter by: the person holds the role, and
// the server serves the part of Atlas the entry opens. One predicate and not a second
// condition beside each role check, because the next menu would be the one that
// forgot it.
const offered = (entry) => (mayUse(entry.role) || (entry.selfStart && selfStartOffered()))
  && !(entry.feature && FEATURES[entry.feature] === false);

// SELF_START is what GET /api/v1/me/startable-processes said for a signed-in person
// who does not hold the operator role (ADR-0516): whether an administrator granted
// them at least one process they may start now. It decides one thing only — whether
// the Start destination is offered to them. The server checks every list and every
// start again; a stale answer here can show a link, never a right.
let SELF_START = { checked: false, available: false };

// selfStartOffered: the self-service Start view is for a signed-in person without the
// operator role whose list is not empty. Operators (and admins) keep their own Start
// view, and a server without authentication has no self-service at all.
const selfStartOffered = () => SELF_START.available && AUTH.enabled && !!AUTH.user && !mayUse("operator");

async function loadSelfStart(force) {
  if (!AUTH.enabled || !AUTH.user || mayUse("operator") || !mayUse("user")) {
    SELF_START = { checked: true, available: false };
    return SELF_START;
  }
  if (SELF_START.checked && !force) return SELF_START;
  try {
    const page = await api("GET", "/api/v1/me/startable-processes");
    SELF_START = { checked: true, available: !!(page && Array.isArray(page.items) && page.items.length) };
  } catch {
    SELF_START = { checked: true, available: false };
  }
  return SELF_START;
}

// isCatalogueRoute names the Console views of the area the switch removes — the same
// four the menus mark with feature: "catalogue".
const isCatalogueRoute = (path) =>
  path.startsWith("#/catalog") || path === "#/operations/reconciliation" || path === "#/tasks/recertification"
  || path === "#/console/content-sources";

const initials = (name) => {
  const s = String(name || "").trim();
  if (!s) return "?";
  const p = s.split(/\s+/);
  return (p.length > 1 ? p[0][0] + p[1][0] : s.slice(0, 2)).toUpperCase();
};

// signedInName is how the Console names the person signed in — their display name
// where they have one, else their username, as the account menu shows them — or ""
// when nobody is (sign-in off, or not signed in yet).
function signedInName() {
  return AUTH.enabled && AUTH.user ? (AUTH.user.displayName || AUTH.user.username || "") : "";
}

// updateAccount reflects the signed-in user in the top-bar avatar and its menu.
function updateAccount() {
  const btn = document.querySelector(".topbar .avatar");
  const menu = window.__acctMenu;
  if (!btn) return;
  if (AUTH.enabled && AUTH.user) {
    const label = AUTH.user.displayName || AUTH.user.username;
    btn.textContent = initials(label);
    btn.title = label;
    if (menu) menu.innerHTML =
      `<div class="mlabel">Signed in as <b>${esc(AUTH.user.username)}</b></div>` +
      `<a href="#/console/settings" title="Number format, time zone and language — yours, not this server's">Display settings</a>` +
      (LINKING.offered ? `<a href="#/console/connections" title="The external accounts you linked, and which Workers may act as you">Connected accounts</a>` : "") +
      `<a href="#/console/approvals" title="The actions waiting for your approval, and the ones asked on your behalf">Approvals</a>` +
      // Only an account that signs in with a password here can change one here; one that
      // signs in through its identity provider changes it there.
      (!AUTH.user.source || AUTH.user.source === "local"
        ? `<button type="button" data-act="password" title="Change the password you sign in with">Change password…</button>` : "") +
      `<button type="button" data-act="logout" title="Sign out of atlas">Log out</button>`;
  } else {
    // Nobody is signed in — which is two different things. With enforcement off the
    // server is open and there is nothing to sign in to; with it on, this is the
    // login screen, and calling that "single-user mode" tells an operator their
    // server has no login when it is refusing them one. The title told them apart
    // already; the menu did not.
    const label = AUTH.enabled ? "Not signed in" : "Single-user mode";
    btn.textContent = "A";
    btn.title = AUTH.enabled ? "Account" : "Single-user mode";
    // Single-user mode has a console to configure and nobody to store a preference
    // for, so the entry stays and the setting lives in this browser. The login
    // screen has neither: an entry there would point into a console the viewer
    // cannot reach yet.
    if (menu) menu.innerHTML = `<div class="mlabel">${label}</div>` +
      (AUTH.enabled ? "" : `<a href="#/console/settings" title="Number format, time zone and language">Display settings</a>`);
  }
}

// openChangePassword lets the signed-in person change their own password
// (ADR-0526). It asks for the current one — an open session
// on a shared screen must not be enough to take the account — and the server ends every
// other session of the account once it is changed.
function openChangePassword(returnTo = document.activeElement) {
  const ov = document.createElement("div");
  ov.className = "modal-ov";
  ov.innerHTML = `
    <div class="modal" role="dialog" aria-modal="true" aria-label="Change password" style="max-width:420px">
      <div class="modal-head">
        <h2>Change password</h2>
        <button type="button" class="icon-btn" data-x aria-label="Close" title="Close">✕</button>
      </div>
      <form class="modal-body" id="pw-change" autocomplete="on">
        <input type="text" name="username" autocomplete="username" value="${esc((AUTH.user && AUTH.user.username) || "")}" hidden style="display:none">
        <label class="field">Current password
          <input name="current" type="password" autocomplete="current-password" required></label>
        <label class="field">New password
          <input name="next" type="password" autocomplete="new-password" minlength="8" maxlength="72" required></label>
        <label class="field">Repeat the new password
          <input name="again" type="password" autocomplete="new-password" minlength="8" maxlength="72" required></label>
        <p class="muted" style="font-size:12px; margin:4px 0 0">At least 8 characters. Every other session of your account is signed out.</p>
        <p id="pw-change-err" style="color:var(--danger)" hidden></p>
        <div class="modal-actions" style="margin-top:12px">
          <button type="button" class="btn ghost" data-x title="Close without changing anything">Cancel</button>
          <button type="submit" class="btn" title="Change your password">Change password</button>
        </div>
      </form>
    </div>`;
  document.body.appendChild(ov);
  const close = () => {
    ov.remove();
    document.removeEventListener("keydown", onKey);
    if (returnTo && returnTo.isConnected && typeof returnTo.focus === "function") returnTo.focus();
  };
  const onKey = (e) => { if (e.key === "Escape") close(); };
  document.addEventListener("keydown", onKey);
  ov.addEventListener("mousedown", (e) => { if (e.target === ov) close(); });
  ov.querySelectorAll("[data-x]").forEach((b) => b.addEventListener("click", close));
  const form = ov.querySelector("#pw-change");
  const err = ov.querySelector("#pw-change-err");
  form.querySelector("[name=current]").focus();
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const fd = new FormData(form);
    err.hidden = true;
    if (fd.get("next") !== fd.get("again")) {
      err.textContent = "The two new passwords differ.";
      err.hidden = false;
      return;
    }
    try {
      await api("POST", "/api/v1/auth/password", { currentPassword: fd.get("current"), newPassword: fd.get("next") });
      close();
      toast("Password changed", "ok");
    } catch (ex) {
      err.textContent = ex.status === 429
        ? "Too many attempts — wait a few minutes and try again."
        : (ex.message || "The password could not be changed.");
      err.hidden = false;
    }
  });
}

async function logout() {
  try { await api("POST", "/api/v1/auth/logout"); } catch { /* already gone */ }
  await loadAuth();
  location.hash = "#/console";
  route();
}

// ---------- Presence (ADR-0228) ----------
// The browser tells the server two different things, and keeping them apart is the
// whole feature. The beacon itself says "this tab is still open"; its `active` flag
// says "somebody is using it". So the interval keeps running when the tab moves to
// the background — a window behind another one is still signed in — while the flag
// is only ever set by a real pointer, key, scroll or touch. That is what lets the
// Organization page tell somebody at their desk from a tab left open overnight from
// a laptop that was closed.
//
// Nothing here reports what the person is doing: no route, no click target, no
// count. One boolean per minute, and the server keeps neither it nor a history of
// it (presence.go).
const PRESENCE_INTERVAL = 60000;
let presenceTimer = null;
let presenceWired = false;
let presenceActive = false;

const noteActivity = () => { presenceActive = true; };

async function sendPresence() {
  const active = presenceActive;
  presenceActive = false;
  try { await api("POST", "/api/v1/auth/presence", { active }); }
  catch { /* one missed heartbeat; the next one carries the same story */ }
}

// startPresence begins reporting, once, for a signed-in session. With enforcement
// off there is no session to be present in, so it does nothing at all.
function startPresence() {
  if (presenceTimer || !AUTH.enabled || !AUTH.user) return;
  if (!presenceWired) {
    for (const ev of ["pointerdown", "keydown", "wheel", "touchstart"]) {
      window.addEventListener(ev, noteActivity, { passive: true, capture: true });
    }
    // Coming back to the tab is itself somebody doing something.
    document.addEventListener("visibilitychange", () => { if (!document.hidden) noteActivity(); });
    presenceWired = true;
  }
  presenceActive = true; // opening the app is an act
  sendPresence();
  presenceTimer = setInterval(sendPresence, PRESENCE_INTERVAL);
}

// stopPresence silences the tab: on the login screen there is nobody to be present.
function stopPresence() {
  if (!presenceTimer) return;
  clearInterval(presenceTimer);
  presenceTimer = null;
}

// viewLogin is the sign-in screen shown whenever enforcement is on and no session
// is active. A successful login re-reads auth and drops the user on the Console.
function viewLogin() {
  view.innerHTML = `
    <div class="card" style="max-width:380px; margin:8vh auto">
      <h1>Sign in</h1>
      <p class="muted">This atlas instance requires you to sign in.</p>
      <p id="sso-error" class="muted err" hidden>Signing in with your identity provider did not work. Try again, or ask an administrator to check the server log.</p>
      <div id="sso-providers" hidden></div>
      <form id="login-form">
        <label class="field">Username
          <input name="username" autocomplete="username" autofocus required></label>
        <label class="field">Password
          <input name="password" type="password" autocomplete="current-password" required></label>
        <div class="row" style="margin-top:6px"><button class="btn" type="submit" title="Sign in with the username and password above">Sign in</button></div>
        <p id="login-error" class="muted" hidden></p>
      </form>
      <div style="margin-top:10px">
        <button type="button" id="forgot-password" class="linklike" title="Get a link to set a new password">Forgot password?</button>
        <p id="forgot-help" class="muted" style="margin-top:6px" hidden>
          This instance cannot send you a link itself. Ask an administrator to send
          you one: they never choose or see your password &mdash; you set it through
          the link.
        </p>
      </div>
      <p id="register-line" class="muted" style="margin-top:10px" hidden>
        Noch kein Konto? <a id="register-link" href="#">Registrieren</a>
      </p>
    </div>`;
  // A federated login, when an operator configured one
  // (ADR-0210). The endpoint is public and answers an
  // empty list on an instance with no provider, which is the ordinary case — so
  // nothing appears unless there is somewhere to go, and a server that cannot
  // answer leaves the password form exactly as it is.
  //
  // The callback sends a failed attempt back here with ?sso=failed and no reason.
  // The reason is in the server's audit log, where an operator can read it, rather
  // than in a URL anybody could send somebody.
  if (new URLSearchParams(location.search).get("sso") === "failed") {
    document.getElementById("sso-error").hidden = false;
  }
  (async () => {
    try {
      const providers = await api("GET", "/api/v1/auth/providers");
      if (!Array.isArray(providers) || providers.length === 0) return;
      const host = document.getElementById("sso-providers");
      host.innerHTML = providers.map((p) =>
        `<a class="btn" style="display:block; text-align:center; margin-bottom:8px" href="${esc(p.start)}"` +
        ` title="Sign in with ${esc(p.name)}">Sign in with ${esc(p.name)}</a>`).join("") +
        `<p class="muted" style="text-align:center; margin:0 0 10px">or sign in with a password</p>`;
      host.hidden = false;
    } catch { /* no provider, or the server could not say — the password form stands */ }
  })();
  // Self-service registration (ADR-0126): the login screen asks the server whether
  // registration is enabled and, if so, reveals a link to the public start form of
  // the configured intake process. The endpoint is public (served before login),
  // and a failure or a disabled instance simply leaves the link hidden.
  (async () => {
    try {
      const cfg = await api("GET", "/api/v1/settings/registration");
      if (cfg && cfg.enabled && cfg.url) {
        const line = document.getElementById("register-line");
        document.getElementById("register-link").setAttribute("href", cfg.url);
        line.hidden = false;
      }
    } catch { /* registration off or unreachable — leave the link hidden */ }
  })();
  const f = document.getElementById("login-form");
  // A forgotten password is recovered by its owner through a one-time link mailed to
  // the account's address (ADR-0526) — where the instance
  // can mail one: it needs the vault, an external URL and the system process. Where it
  // cannot, the affordance says the path that exists instead: an administrator sends
  // the link, and still never learns the password.
  const forgot = document.getElementById("forgot-password");
  let recovery = false;
  (async () => {
    try { recovery = !!(await api("GET", "/api/v1/auth/password-recovery"))?.enabled; } catch { /* stays off */ }
  })();
  forgot.addEventListener("click", () => {
    if (recovery) {
      // What was typed travels in this tab's storage, not in the address, so it is in
      // no access log.
      const who = (new FormData(f).get("username") || "").trim();
      try { if (who) sessionStorage.setItem("atlas.forgot.login", who); } catch { /* no storage */ }
      location.href = "/public/password";
      return;
    }
    const help = document.getElementById("forgot-help");
    help.hidden = !help.hidden;
    forgot.setAttribute("aria-expanded", String(!help.hidden));
  });
  f.addEventListener("submit", async (e) => {
    e.preventDefault();
    const fd = new FormData(f);
    const err = document.getElementById("login-error");
    err.hidden = true;
    try {
      await api("POST", "/api/v1/auth/login", {
        username: fd.get("username"), password: fd.get("password"),
      });
      await loadAuth();
      // The display preferences belong to the person who just signed in, not to
      // whoever this browser last remembered: their appearance, number format and
      // zone apply before the first screen is drawn (ADR-0459, ADR-0507).
      await loadPrefs(api);
      location.hash = "#/console";
      route();
    } catch (ex) {
      err.textContent = loginFailureText(ex);
      err.style.color = "var(--danger)";
      err.hidden = false;
    }
  });
}

// loginFailureText names what refused a sign-in, which is not always the password.
//
// A 401 is the only answer that is about the credentials, and it stays deliberately
// vague — the server refuses an unknown account and a wrong password identically so
// the login cannot be read as a directory, and the screen must not undo that.
//
// A 429 is the throttle (ADR-0197), and it is a different failure entirely: it
// refuses the *attempt*, before the password is looked at, for a quarter of an hour
// after five wrong guesses. Reporting it as a credential failure is how somebody
// spends that quarter of an hour hunting a password that is already correct, and how
// they land on restarting the server — the one action that clears the throttle's
// in-memory buckets, and the only workaround the screen leaves them. Saying so leaks
// nothing: the throttle counts attempts against names that do not exist too.
//
// Anything else — the store could not be read, the network went away — is not a
// credential failure either, and it does not carry the server's wording onto a
// pre-auth screen: what broke inside the instance belongs in its log, which is where
// this points, the same way the federated-login error above does.
function loginFailureText(e) {
  switch (e?.status) {
    case 401: return "Invalid username or password.";
    case 429: return "Too many sign-in attempts — the password was not checked. Wait a few minutes and try again.";
    default: return "The sign-in could not be completed. Try again, or ask an administrator to check the server log.";
  }
}

// ---------- Dropdown menus ----------
// One delegated document click drives every dropdown: clicking a .dropdown-toggle
// opens its menu (closing others); clicking anywhere else closes them all.
function closeAllMenus() {
  for (const m of document.querySelectorAll(".dropdown-menu:not([hidden]):not(.submenu-menu)")) m.hidden = true;
  // Its flyouts go with it, and now rather than after the grace period: a menu that has
  // been dismissed must not leave one standing on screen.
  clearTimeout(submenuTimer);
  submenuTimer = null;
  closeSubmenus();
  document.getElementById("mobile-more-btn")?.setAttribute("aria-expanded", "false");
  openMenu = openTrigger = null;
}
// placeMenu puts an open menu under its trigger, or above it when there is no room
// below. Menus are position:fixed so no ancestor's overflow can clip them, which means
// CSS cannot place them — these are viewport coordinates. Right-aligned to the trigger,
// as the absolute rule used to be, and held inside the viewport.
function placeMenu(menu, trigger, preferAbove) {
  menu.style.left = menu.style.top = "";
  const t = trigger.getBoundingClientRect(), w = menu.offsetWidth, h = menu.offsetHeight;
  const fitsBelow = t.bottom + 4 + h <= window.innerHeight - 8, fitsAbove = t.top - 4 - h >= 8;
  // A menu that opened above its trigger stays above while that side still has room, so
  // scrolling moves it with the row rather than flipping it across the row.
  const above = preferAbove ? fitsAbove || !fitsBelow : !fitsBelow && fitsAbove;
  menu.style.left = `${Math.round(Math.max(8, Math.min(t.right - w, window.innerWidth - w - 8)))}px`;
  menu.style.top = `${Math.round(above ? Math.max(8, t.top - h - 4) : Math.min(t.bottom + 4, window.innerHeight - h - 8))}px`;
  return above;
}

// A fixed menu does not travel with the page, so it is re-placed when the page moves
// under it — not dismissed. Dismissing looked reasonable until the obvious case: the
// click that opens a row's menu near the bottom of a list first scrolls that row into
// view, and that scroll then closed the menu the same click had just opened. The menu
// is only given up once its trigger has left the viewport entirely. Scrolling *inside*
// a menu — a long flyout — moves nothing and is ignored.
let openMenu = null, openTrigger = null, openAbove = false;

function repositionMenus() {
  if (!openMenu || openMenu.hidden || !openTrigger || !openTrigger.isConnected) return;
  const t = openTrigger.getBoundingClientRect();
  if (t.bottom < 0 || t.top > window.innerHeight) { closeAllMenus(); return; }
  openAbove = placeMenu(openMenu, openTrigger, openAbove);
  for (const sm of openMenu.querySelectorAll(".submenu")) {
    const fly = sm.querySelector(".submenu-menu");
    if (fly && getComputedStyle(fly).display !== "none") placeSubmenu(sm);
  }
}
window.addEventListener("scroll", (e) => {
  if (e.target instanceof Element && e.target.closest(".dropdown-menu")) return;
  repositionMenus();
}, true);
window.addEventListener("resize", () => repositionMenus());

// placeSubmenu puts an open flyout beside its row. It is position:fixed so the card's
// overflow cannot clip it, which means CSS cannot place it — these are viewport
// coordinates. It opens to the *right*, which is where a submenu opens everywhere else
// and therefore where the hand goes, and flips to the left only when the right would
// run off screen (a row's action menu does sit at the right edge of a table). It is held
// inside the viewport vertically so a row near the bottom of a long list still shows a
// full list rather than a sliver.
//
// It is placed flush against the parent menu, with no gap. The flyout is shown by
// `.submenu:hover`, and hover follows the DOM — the flyout is a child of .submenu, so
// being over it keeps the pair open however far from its row it is painted. A gap
// between the two is the one thing that breaks that: crossing it, the pointer is over
// neither, and the flyout closed before the hand arrived.
function placeSubmenu(sm) {
  const menu = sm.querySelector(".submenu-menu"), parent = sm.closest(".dropdown-menu");
  if (!menu || !parent) return;
  const row = sm.getBoundingClientRect(), box = parent.getBoundingClientRect();
  const w = menu.offsetWidth, h = menu.offsetHeight;
  if (!w || !h) return; // not displayed yet — the hover rule has not applied
  const toLeft = box.right + w + 8 > window.innerWidth && box.left - w - 8 >= 0;
  const x = toLeft ? Math.max(8, box.left - w) : Math.min(box.right, window.innerWidth - w - 8);
  const top = Math.max(8, Math.min(row.top - 7, window.innerHeight - h - 8));
  // Which side it took drives the hover bridge — the few pixels of slack that keep a
  // diagonal reach for the flyout from falling between the two boxes.
  menu.classList.toggle("sm-left", toLeft);
  menu.style.left = `${Math.round(x)}px`;
  menu.style.top = `${Math.round(top)}px`;
}
// Which flyout is open is driven here rather than by `.submenu:hover`, because a hand
// moving from the row to the flyout cuts the corner: it crosses the rows in between, and
// every one of those is outside the pair. Under :hover the flyout closed under the hand
// before it arrived — reliably enough that reaching it was a knack. So it is held open
// for a moment after the pointer leaves, and the moment is cancelled the instant the
// pointer is back on the pair: the reach across is forgiven, and settling anywhere else
// still closes it, only a fraction of a second later.
const SUBMENU_GRACE_MS = 260;
let submenuTimer = null;

function closeSubmenus() {
  for (const sm of document.querySelectorAll(".submenu.sm-open")) sm.classList.remove("sm-open");
}

function openSubmenu(sm) {
  clearTimeout(submenuTimer);
  submenuTimer = null;
  for (const other of document.querySelectorAll(".submenu.sm-open")) {
    if (other !== sm) other.classList.remove("sm-open");
  }
  sm.classList.add("sm-open");
  placeSubmenu(sm);
}

// Starts the grace period, or leaves a running one alone — the pointer sweeping across
// a dozen elements must not keep pushing the deadline back for as long as it moves.
function closeSubmenusSoon() {
  if (submenuTimer || !document.querySelector(".submenu.sm-open")) return;
  submenuTimer = setTimeout(() => { submenuTimer = null; closeSubmenus(); }, SUBMENU_GRACE_MS);
}

for (const ev of ["mouseover", "focusin"]) {
  document.addEventListener(ev, (e) => {
    const el = e.target instanceof Element ? e.target : null;
    if (!el) return;
    const sm = el.closest(".submenu");
    if (sm) openSubmenu(sm); else closeSubmenusSoon();
  });
}

document.addEventListener("click", (e) => {
  // A flyout's own row is not an action and must not count as "clicked outside": it
  // opens on hover and on keyboard focus, and a click on it should leave the menu
  // standing rather than dismiss the lot.
  if (e.target.closest(".submenu-toggle")) { e.preventDefault(); e.stopPropagation(); return; }
  const mobileAction = e.target.closest("[data-mobile-action]");
  if (mobileAction) {
    e.preventDefault();
    closeAllMenus();
    if (mobileAction.dataset.mobileAction === "search") openSearchPalette();
    if (mobileAction.dataset.mobileAction === "appearance") {
      document.getElementById("appearance-toggle")?.click();
    }
    return;
  }
  const toggle = e.target.closest(".dropdown-toggle");
  if (toggle) {
    e.preventDefault(); e.stopPropagation();
    const menu = toggle.nextElementSibling, wasOpen = menu && !menu.hidden;
    closeAllMenus();
    if (menu) {
      menu.hidden = wasOpen;
      if (!menu.hidden) {
        toggle.setAttribute("aria-expanded", "true");
        openMenu = menu; openTrigger = toggle; openAbove = placeMenu(menu, toggle, false);
      }
    }
    return;
  }
  closeAllMenus();
});

// dropdown renders a trigger button + its menu. items entries are:
//   { label, icon?, href? } — a link; or { label, icon?, act, data?, danger? } — a
//   JS action dispatched by onMenuAction; or { sep:true } | { header:"…" } |
//   { label, icon?, items:[…] } — a nested list, which opens as a flyout.
function menuItemsHTML(items) {
  return items.map((it) => {
    if (it.sep) return `<div class="sep"></div>`;
    if (it.header) return `<div class="mlabel">${esc(it.header)}</div>`;
    const icon = `<span class="mi-icon">${it.icon || ""}</span>`;
    // A nested list: one row that reveals its own menu beside it, so a long set of
    // choices does not stretch the parent menu down the page.
    if (it.items) {
      return `<div class="submenu"><button type="button" class="submenu-toggle" aria-haspopup="true">` +
        `${icon}${esc(it.label)}<span class="submenu-caret" aria-hidden="true">&#8250;</span></button>` +
        `<div class="dropdown-menu submenu-menu">${menuItemsHTML(it.items)}</div></div>`;
    }
    if (it.href) return `<a href="${it.href}">${icon}${esc(it.label)}</a>`;
    const data = it.data ? Object.entries(it.data).map(([k, v]) => `data-${k}="${esc(v)}"`).join(" ") : "";
    return `<button type="button" data-act="${esc(it.act)}" ${data}${it.danger ? ' class="danger"' : ""}>${icon}${esc(it.label)}</button>`;
  }).join("");
}

function dropdown(label, triggerClass, items) {
  return `<div class="dropdown"><button type="button" class="${triggerClass} dropdown-toggle">${esc(label)}</button>` +
    `<div class="dropdown-menu" hidden>${menuItemsHTML(items)}</div></div>`;
}

// onMenuAction dispatches menu-item clicks in container to fn(act, buttonEl).
function onMenuAction(container, fn) {
  for (const b of container.querySelectorAll(".dropdown-menu button[data-act]"))
    b.addEventListener("click", () => fn(b.dataset.act, b));
}

// A ready-to-run demo process. Its "Review order" service task creates a job
// that no worker completes, so a token parks there and the instance stays active
// — giving the Operations views (and the live token total) something to show
// without hand-modelling a wait point first. The server auto-lays-out models
// that carry no BPMN diagram interchange, so no DI is needed here.
const DEMO_BPMN = `<?xml version="1.0" encoding="UTF-8"?>
<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"
             xmlns:zeebe="http://camunda.org/schema/zeebe/1.0"
             targetNamespace="http://atlas/demo">
  <process id="order-review" isExecutable="true">
    <startEvent id="start" name="Order received"/>
    <serviceTask id="review" name="Review order">
      <extensionElements><zeebe:taskDefinition type="review" retries="3"/></extensionElements>
    </serviceTask>
    <serviceTask id="charge" name="Charge payment">
      <extensionElements><zeebe:taskDefinition type="charge" retries="3"/></extensionElements>
    </serviceTask>
    <endEvent id="end" name="Done"/>
    <sequenceFlow id="f1" sourceRef="start" targetRef="review"/>
    <sequenceFlow id="f2" sourceRef="review" targetRef="charge"/>
    <sequenceFlow id="f3" sourceRef="charge" targetRef="end"/>
  </process>
</definitions>`;

// deployDemo deploys DEMO_BPMN, starts one instance, and opens its live view so
// the parked token (and the token total) is visible immediately.
async function deployDemo() {
  const dep = await api("POST", "/api/v1/deployments", DEMO_BPMN, true);
  await api("POST", `/api/v1/processes/${dep.key}/instances`, {});
  toast(`Started ${dep.processId} v${dep.version} — a token is parked on “Review order”`, "ok");
  location.hash = `#/operations/p/${dep.key}`;
}

// ---------- Apps (Atlas naming; reference product names removed) ----------
// Each app names the role its screens need, and the drawer offers only the ones
// this person holds. The Console itself is "any": its dashboard, workers and AI
// access are everybody's, and the admin screens inside it say so individually
// below.
//
// `separate: true` marks an entry that is a page of its own rather than a view of
// this application, and it opens in its own window. The two shop surfaces are
// the only ones: they carry the catalogue's brand instead of the console's, they
// are written for people who never open the modeller, and they load their own
// message catalogue — so routing to one is leaving Atlas's shell, not moving inside
// it. Replacing the console with them in the same tab put whoever followed the
// entry on a page whose only way back was one small link, and asked somebody who
// was in the middle of something to lose it to look at an order.
//
// The back link on those pages stays regardless. It is not for this drawer — it is
// for whoever arrives from the link in an approval notification, who has no console
// tab behind them at all.
const APPS = [
  { id: "console", name: "Console", route: "#/console", on: true, role: "any" },
  { id: "modeler", name: "Modeler", route: "#/modeler", on: true, role: "modeler" },
  { id: "data", name: "Data", route: "#/data", on: true, role: "modeler" },
  { id: "operations", name: "Operations", route: "#/operations", on: true, role: "operator" },
  { id: "tasks", name: "Tasks", route: "#/tasks", on: true, role: "user" },
  { id: "panorama", name: "Panorama", route: "#/panorama/starmap", on: true, role: "modeler" },
  // Where a catalogue is filled. Gated at productmanager (ADR-0315): maintaining a
  // catalogue means choosing from processes already deployed, never deploying one,
  // so it is deliberately not the modeller's role — deploy is code execution.
  { id: "catalog", name: "Catalogue", route: "#/catalog", on: true, role: "productmanager", feature: "catalogue", suite: "Marketplace" },
  // The shop is a page of its own, not a view of this app, so its route
  // is a path and not a hash — written without a leading slash, because a route in
  // this table is what the handbook appends to the site root (href="/" + route),
  // and "//shop.html" would be a protocol-relative URL to a host of that name.
  // It is written for people who never open the modeler
  // — ordering a laptop and seeing where the order stands — and it carries the
  // brand of the catalogue the visitor belongs to rather than this console's.
  //
  // Without this line the page existed and nothing led to it: it was built, served
  // and reachable only by somebody who already knew the URL. Held by
  // TestBothPortalSurfacesAreReachableFromTheMenu.
  { id: "portal", name: "Shop", route: "shop.html", on: true, role: "user", separate: true, feature: "catalogue", suite: "Marketplace" },
];

// Secondary (in-app) navigation.
const TOPNAV = {
  console: [
    { name: "Dashboard", route: "#/console", role: "any" },
    { name: "Workers", route: "#/console/workers", role: "any" },
    // What atlas emits (ADR-0435): a modeler chooses an event to listen to here; an
    // administrator also sees who listens now.
    { name: "Events", route: "#/console/events", role: "modeler" },
    { name: "AI access", route: "#/console/ai-access", role: "any" },
    // How this person reads: number format, time zone, language. Role "any",
    // because it configures the reader rather than the server
    // (ADR-0459).
    { name: "Display", route: "#/console/settings", role: "any" },
    // The administrator's pages, behind one entry. Eleven side by side no longer fitted
    // a laptop's window: the bar wrapped two-word names onto two lines and cut off the
    // account button. These six are what only an administrator opens, and seldom, so
    // they cost one click more and the bar holds its place for everybody else. A group
    // rather than an overflow menu that fills with whatever does not fit, because then
    // where a page is would depend on the width of the window, and "Console →
    // Administration → API tokens" has to be true on every screen.
    { name: "Administration", role: "admin", items: [
      { name: "Engine", route: "#/console/engine", role: "admin" },
      { name: "Logs", route: "#/console/logs", role: "admin" },
      { name: "Backup", route: "#/console/backup", role: "admin" },
      { name: "Organization", route: "#/console/org", role: "admin" },
      // The credentials machines sign in with (ADR-0194). Admin, like the three routes
      // behind it: issuing one is the same class of act as creating an account.
      { name: "API tokens", route: "#/console/api-tokens", role: "admin" },
      // The systems an administrator connected, what they read, and their people
      // (ADR-0512 §4): beside the tokens they replace.
      { name: "Connected systems", route: "#/console/connected-systems", role: "admin" },
      // Who besides an operator may start which process themselves (ADR-0516, MFE1A).
      // Admin, like every start-grant route: an application's owner does not decide it.
      { name: "Start grants", route: "#/console/start-grants", role: "admin" },
      // The vault (ADR-0069): the credentials atlas signs in elsewhere with, where API
      // tokens are the ones machines sign in to atlas with. Admin, like every vault route.
      { name: "Secrets", route: "#/console/secrets", role: "admin" },
      // Which Workers act as whom, by which policy: readiness, policies, the simulator
      // and the recorded decisions (ADR-0475).
      { name: "Security", route: "#/console/security", role: "admin" },
      { name: "Audit log", route: "#/console/audit", role: "admin" },
      // Where a product's description may come from outside Atlas
      // (ADR-0491 § 3): installation
      // configuration naming a vault secret, so it is the administrator's, beside the
      // other installation settings. The catalogue's, so it goes with the switch.
      { name: "Content sources", route: "#/console/content-sources", role: "admin", feature: "catalogue" },
    ] },
  ],
  modeler: [
    { name: "Home", route: "#/modeler", role: "modeler" },
    { name: "Repository", route: "#/modeler/repository", role: "modeler" },
  ],
  operations: [
    { name: "Instances", route: "#/operations", role: "operator" },
    { name: "Incidents", route: "#/operations/incidents", badge: "incidents", role: "operator" },
    { name: "Workers", route: "#/operations/workers", role: "operator" },
    { name: "Decisions", route: "#/operations/decisions", role: "operator" },
    // Where Atlas and the target systems disagree about who holds what
    // (ADR-0334). Operations rather than Catalogue: maintaining a
    // catalogue is authoring, and acting on a finding is repair — the three acts
    // are the operator's role on the server too.
    { name: "Reconciliation", route: "#/operations/reconciliation", role: "operator", feature: "catalogue" },
    // The pages an operator opens to look into something rather than to work a case:
    // what waits, what was sent, who calls whom, and — for an administrator — what the
    // mock workers recorded. Behind one entry for the reason Console › Administration
    // is: ten side by side did not fit a laptop's window. The group is offered to
    // anybody and shows each page to whoever its own role admits, so Call activities
    // stays where it was for everybody who could reach it before.
    { name: "Diagnostics", role: "any", items: [
      // What waits in the message buffer for a subscription that has not opened yet
      // (ADR-0370): the one place a message "from the past" can be seen before it arrives.
      { name: "Messages", route: "#/operations/messages", role: "operator" },
      // The values the installation holds about its environment, which a process-level
      // conditional start reads as environment.NAME (ADR-0582). Operations, not
      // Administration: setting one is the operator's act on the server, as publishing a
      // message is. Beside Messages, the other input from outside that starts or reaches
      // an instance; in the group because the bar has no room for a seventh name at
      // 1024px (console-menu.spec.mjs).
      { name: "Environment values", route: "#/operations/environment", role: "operator" },
      // What was actually sent and where it arrived (ADR-0472). Open to
      // anybody: the route reads each row as its instance is read, so a project member
      // sees the rows of their projects and an operator every row.
      { name: "Event log", route: "#/operations/event-log", role: "any" },
      { name: "Outbox", route: "#/operations/outbox", role: "operator" },
      { name: "Call activities", route: "#/operations/call-activities", role: "any" },
      { name: "Mock directory", route: "#/operations/ad-mock", role: "admin" },
      { name: "Mock database", route: "#/operations/sql-mock", role: "admin" },
      // The one view ADR-0216 settles on, where every mockup
      // is to land; SharePoint's is the first, and the two above move in later.
      { name: "Mockups", route: "#/operations/mockups", role: "admin" },
    ] },
  ],
  tasks: [
    { name: "Inbox", route: "#/tasks", role: "user" },
    // No Approvals entry any more, and no page behind one: an approval is read and
    // decided in the inbox above (ADR-0394).
    // It was a second place for one decision, and the two had already begun to
    // differ — one of them enforced a reason on a rejection and the other did not.
    // The second kind of thing addressed to a person
    // (ADR-0341). Not Operations, where reconciliation
    // sits: a finding is repair and the operator's, while this asks a line manager
    // whether somebody on their team still needs something — and a line manager has
    // never opened Operations. Not one of the two shop pages either: those carry
    // the catalogue's brand and are written for people outside the tooling.
    { name: "Access review", route: "#/tasks/recertification", role: "user", feature: "catalogue" },
    // Operators start any deployed process; a task user is offered Start only when an
    // administrator granted them one (ADR-0516, selfStartOffered).
    { name: "Start", route: "#/tasks/start", role: "operator", selfStart: true },
  ],
  panorama: [
    { name: "Starmap", route: "#/panorama/starmap", role: "modeler" },
    // The successor view on the knowledge engine (ADR-0591): offered only where the
    // server runs the engine. The Starmap stays beside it until it is retired.
    { name: "Atlas Graph", route: "#/graph", role: "modeler", feature: "knowledge" },
    // The altitude above the Starmap (ADR-0402): the estate rather
    // than one domain of it. Its own entry rather than a subject inside the Starmap while
    // the altitude is new — the shipped landscape is not touched until this has been read
    // against a real estate, and folding it in is a change of its own.
    { name: "Estate", route: "#/panorama/estate", role: "modeler" },
    { name: "Models", route: "#/panorama", role: "modeler" },
    // The capability register and its value streams (ADR-0305, roadmap B8): what the
    // organisation must be able to do, read against what this server runs. Beside the
    // drawings because a drawn Capability binds a record here (ADR-0308); the gap
    // report is the first thing the entry shows.
    { name: "Capabilities", route: "#/panorama/capabilities", role: "modeler" },
    { name: "Value streams", route: "#/panorama/value-streams", role: "modeler" },
  ],
  // The two altitudes of process data, and the reason the UML class diagram was the
  // right notation: Model is the type level — what an Order *is*, shared across
  // processes — and Instances is the instance level, the actual objects running
  // processes carry. UML draws those as two different diagrams, and Atlas already
  // splits design time from run time the same way.
  // Between the two altitudes sits the vocabulary read as a vocabulary: every class of
  // every model together, and where each is used. Model is per document, Business
  // objects is across them, and only the second can say that two applications model an
  // Order twice (ADR-0338).
  data: [
    { name: "Model", route: "#/data", role: "modeler" },
    { name: "Business objects", route: "#/data/objects", role: "modeler" },
    { name: "Instances", route: "#/data/instances", role: "operator" },
  ],
  // The catalogue app is the product manager's half of tshopper (phase A,
  // ADR-0515): the catalogues, the wiki's
  // services to compose them from, and how what they offer is delivered.
  catalog: [
    { name: "Catalogues", route: "#/catalog", role: "productmanager", feature: "catalogue" },
    { name: "Building blocks", route: "#/catalog/building-blocks", role: "productmanager", feature: "catalogue" },
    { name: "Reporting", route: "#/catalog/reporting", role: "productmanager", feature: "catalogue" },
  ],
};

// The Worker Type catalog: the capabilities Atlas can hand work off to. They live
// under the Console because they're an org-wide integration, not per-process wiring.
// "status" is honest about what this single-binary build actually talks to:
//   active — embedded and used at runtime/deploy time;
//   planned — a supported integration that this build isn't wired to yet.

// The three database Worker Types are one capability with three drivers (ADR-0173), so
// the card that describes them says the same things about all three. Written out three
// times they had already drifted: only SQL Server's mentioned that Atlas supervises the
// worker, only PostgreSQL's mentioned the row cap, and none of them mentioned that a
// database task can be tried without a database (ADR-0221) — so which facts an operator
// learned depended on which of the three they happened to click.
//
// What genuinely differs is the product's name, its environment prefix and its
// placeholder syntax, plus the one sentence about binding by name. Everything else is
// shared, and a fact added here reaches all three.
function sqlWorkerTypeDesc(product, envPrefix, placeholder, binding) {
  return `Runs one statement against a ${product} database \u2014 query for many rows, query one for a single row, execute for an insert, update or delete \u2014 on a worker, off the processor loop. ` +
    `The statement is literal by construction: it is the one field with no fx toggle, because a statement assembled from process data would be an injection that needs no quoting bug. ` +
    `Values reach it as bound parameters (${placeholder}). ${binding} ` +
    `A query carries a row cap (1000 by default) and exceeding it fails the task rather than truncating, because a short result set is a wrong business answer and a process that branches on the row count would branch on it confidently. ` +
    `Configure each database below: the whole connection string is the credential, sealed into the vault. ` +
    `Worker-only \u2014 the engine never holds a database credential \u2014 so a SQL task needs a worker, which atlas supervises for you. ` +
    `Or a mockup: the Databases switch on Console \u203a Workers makes every database worker answer from prepared answers in its own memory, and a worker you run yourself reads the same decision from ATLAS_${envPrefix}_MOCK — either way a model that reads or writes a database runs end to end before anyone has a connection string.`;
}

const WORKER_TYPES = [
  {
    id: "temis", name: "temis", kind: "Decision engine",
    desc: "DMN 1.5 / FEEL. Evaluates business-rule tasks off the processor loop and validates a project's rules (DMN references) at deploy time.",
    refs: "ADR-0014 · ADR-0034", status: "active", statusLabel: "embedded",
  },
  {
    id: "clio", name: "clio", kind: "Event store",
    desc: "Durable event log with registered schemas and reduce specs. A clio task sends, queries, or reads events off the processor loop; the endpoint and token are managed below and resolved from the vault. Authored on a service task with the clio Event Store Worker Type.",
    refs: "ADR-0036 · ADR-0041", status: "active", statusLabel: "configurable",
  },
  {
    id: "rest", name: "HTTP REST", kind: "REST API",
    desc: "Calls a model-authored REST endpoint from a service task off the processor loop — method, URL, headers, query parameters, and basic/bearer/apiKey auth (secrets resolved server-side) — writing the JSON response into a result variable. Authored on a service task with the REST Outbound Worker Type.",
    refs: "ADR-0036 · ADR-0041 · ADR-0067", status: "active", statusLabel: "embedded",
  },
  {
    id: "mail", name: "Mail", kind: "Outbound e-mail",
    desc: "Sends an e-mail from a service task off the processor loop via a managed provider — SMTP (any server, incl. Google/Microsoft 365 submission) or the native Gmail and Microsoft Graph APIs (OAuth2 app-only or refresh-token) — or the “preview” provider, which needs neither and delivers to the in-app Outbox so a mail task can be tried before a real provider exists. Recipients, subject, and body are model-authored (FEEL-capable); the provider, default sender, and credentials are managed below and resolved from the vault. With an IMAP endpoint (SMTP) or read access (Gmail, Graph) the same Worker reads its mailbox: an inbound watch publishes new mail as messages, and a mail task lists, reads, files, marks, deletes or answers mail. Authored on a service task with the E-Mail Worker Type.",
    refs: "ADR-0041 · ADR-0079 · ADR-0093", status: "active", statusLabel: "configurable",
  },
  {
    id: "sharepoint", name: "SharePoint", kind: "Lists & documents",
    desc: "Creates, reads, updates, deletes and finds the items of a Microsoft SharePoint list, and uploads, downloads, checks, lists, creates and deletes files and folders in a document library — from a service task off the processor loop via the Graph API (OAuth2 app-only with a client secret or a certificate, or refresh-token). The operation, site, list or library and values are model-authored (FEEL-capable) and what Graph answered is written into a result variable; the Graph base and credentials are managed below and resolved from the vault. Authored on a service task with the SharePoint Worker Type.",
    refs: "ADR-0041 · ADR-0093 · ADR-0141", status: "active", statusLabel: "configurable",
  },
  {
    id: "jira", name: "Jira", kind: "Issue tracker",
    desc: "Performs one Atlassian Jira operation from a service task off the processor loop via the REST API: create an issue, read one, update it, move it through its workflow, comment on it, assign it, or search with JQL. The operation and its values are model-authored (FEEL-capable) and what Jira returned is written into a result variable; the site URL and the credential bundle — {email, apiToken} for Jira Cloud or {token} for a Data Center personal access token — are managed below and resolved from the vault. Authored on a service task with the Jira Worker Type.",
    refs: "ADR-0041 · ADR-0201", status: "active", statusLabel: "configurable",
  },
  {
    id: "googlesheets", name: "Google Sheets", kind: "Spreadsheet",
    desc: "Performs one Google Sheets operation from a service task off the processor loop: read a range, write one, append rows, clear a range, create a spreadsheet, add or delete a sheet, or move the whole file to the trash. The operation, the spreadsheet, the range and the values are model-authored (FEEL-capable) and what Google returned is written into a result variable; the credential — a service account's {clientEmail, privateKey} or a consumer account's {clientId, clientSecret, refreshToken} — is managed below and resolved from the vault. Creating and deleting a spreadsheet are Drive operations on the same credential, so the scopes an operator grants decide which half works. Authored on a service task with the Google Sheets Worker Type.",
    refs: "ADR-0041", status: "active", statusLabel: "configurable",
  },
  {
    id: "discord", name: "Discord", kind: "Chat",
    desc: "Sends, edits, deletes and reads messages in a Discord channel from a service task off the processor loop, and opens a thread for one case. The operation, the channel and the message body are model-authored (FEEL-capable) and what Discord returned is written into a result variable; the bot token — a {botToken} bundle — is managed below and resolved from the vault. Replying in a thread is a Send message naming the thread\u0027s id, because in Discord a thread is itself a channel. Outbound only: a message that starts a process is not this Worker Type. Authored on a service task with the Discord Worker Type.",
    refs: "ADR-0041", status: "active", statusLabel: "configurable",
  },
  {
    id: "s3", name: "S3 object storage", kind: "Files",
    desc: "Puts an object into an S3-compatible bucket from a service task off the processor loop, reads a small one back, says whether one is there, lists what is under a prefix, copies one, deletes one, and mints a time-limited URL somebody can open or upload with. The operation, the bucket and the key are model-authored (FEEL-capable) and what the store returned is written into a result variable; the access key \u2014 an {accessKeyId, secretAccessKey, region} bundle \u2014 is managed below and resolved from the vault. The two link operations are why this reaches documents at their real size: they compute a signature and make no call, so the bytes go straight between the store and whoever opens them, while a read into a process variable stays bounded at 1 MiB. The endpoint is empty for AWS and names the host for MinIO, Ceph, Garage, R2 or Wasabi. Authored on a service task with the S3 Worker Type.",
    refs: "ADR-0041 \u00b7 ADR-0069", status: "active", statusLabel: "configurable",
  },
  {
    id: "remedy", name: "BMC Remedy", kind: "ITSM",
    desc: "Creates an entry (e.g. an incident) in a BMC Remedy / Helix ITSM form from a service task off the processor loop via the AR System REST API. The form and its field values are model-authored (FEEL-capable) and the created entry's id is written into a result variable; the base URL and the {username,password} credential bundle are managed below and resolved from the vault. Authored on a service task with the BMC Remedy Worker Type.",
    refs: "ADR-0041 · ADR-0106", status: "active", statusLabel: "configurable",
  },
  {
    id: "ad", name: "Active Directory", kind: "Directory",
    desc: "Creates a user, group or contact, sets a password, enables or disables an account, moves or deletes an entry, manages group membership and reads a DirSync delta \u2014 on a worker, off the processor loop. Configure each directory below: its LDAP URL and a vault bundle holding the service account. A model then names the worker and says nothing else about the directory. Tasks written before this that carry their own url and bindDN keep working.",
    refs: "ADR-0166 \u00b7 ADR-0181", status: "active", statusLabel: "configured below",
  },
  {
    id: "agent", name: "AI agent model", kind: "AI",
    desc: "The model an agent-driven ad-hoc subprocess asks which of its tools to run next. What an agent may reach is the diagram: the contained activities no sequence flow leads to are its tools, named by their element ids, described by the modeller\u0027s own documentation. A round is one job and a tool call one activity, so the loop is durable and replayable \u2014 and it never runs in the engine, because one model call can take minutes and hang. Two wire formats: Messages (Anthropic, and OpenRouter\u0027s Messages-compatible endpoint) and Chat Completions (OpenAI, and anything OpenAI-compatible). Configure each model below: its API key lives in the vault and never enters a model, and the model named here is the default \u2014 a task or a container may name its own, so one Worker serves a cheap classification and a strong piece of advice. The same configuration also serves the AI Task: a service task that asks a model once and puts the answer in a variable, with no tools, because a step with tools is the container. Worker-only, and atlas supervises the worker for it.",
    refs: "ADR-0117 \u00b7 ADR-0253 \u00b7 ADR-0254 \u00b7 ADR-0256", status: "active", statusLabel: "configured below",
  },
  {
    id: "cloudevents", name: "CloudEvents endpoint", kind: "Event feed",
    desc: "Where the event feed is pushed: a system beyond atlas \u2014 billing, a CMDB \u2014 is sent how each action asked of a held position ended, every right granted and revoked, and every incident raised and resolved, as CloudEvents batches over https, instead of pulling the feed itself. No task names this Worker; its Feed\u2026 panel subscribes it to the feed, narrowed to some catalogues if you like. atlas delivers from the feed it already holds, off the processor loop, and moves its cursor only when the endpoint accepted a batch: a refusal is held and tried again, never skipped. Administrator configuration.",
    refs: "ADR-0429 \u00b7 ADR-0430", status: "active", statusLabel: "configured below",
  },
  {
    id: "entra", name: "Entra ID", kind: "Cloud directory",
    desc: "Creates, licenses, disables, lists or delta-syncs accounts and groups in a Microsoft Entra ID tenant via the Graph API \u2014 on a worker, off the processor loop. A Graph collection arrives page by page and the worker follows the pages itself, so a list operation writes a whole list into a result variable rather than a continuation token. Configure each tenant below: its {tenantId, clientId} bundle with a client secret or a certificate lives in the vault and never enters a model. Worker-only, so the tenant credential never reaches the engine.",
    refs: "ADR-0172", status: "active", statusLabel: "configured below",
  },
  {
    id: "sharepointserver", name: "SharePoint Server", kind: "Site administration",
    desc: "Administers site collections on a SharePoint Server farm (Subscription Edition, on-premises) from a process: create a team site, set owners, site administrators and the default groups, delete to the recycle bin, restore, and set the storage quota. Runs fixed PowerShell on a server of the farm, as the account the worker runs under, one process per job; no credential reaches Atlas.",
    refs: "ADR-0540", status: "active", statusLabel: "configured below",
  },
  {
    id: "exchange", name: "Microsoft Exchange", kind: "Mailbox administration",
    desc: "Administers Exchange Online or an Exchange Server from a process: shared, room and equipment mailboxes, full access, send as, send on behalf and folder permissions, distribution groups and mail contacts with their members, automatic replies, forwarding, litigation hold, calendar processing and quotas \u2014 plus a read-only run of any Get- cmdlet. Online is reached over the REST endpoint the Exchange Online PowerShell module uses, an Exchange Server over Remote PowerShell from the worker host. Configure each organization below: its bundle lives in the vault and never enters a model. Worker-only, so the credential never reaches the engine.",
    refs: "ADR-0462", status: "active", statusLabel: "configured below",
  },
  {
    id: "teamsphone", name: "Microsoft Teams Phone", kind: "Telephony",
    desc: "Provisions a Teams Phone call queue and the auto attendant in front of it, with the resource accounts that answer their calls, and removes them again \u2014 without a model authoring PowerShell. The work is fixed PowerShell shipped with atlas, run by the worker on a host with PowerShell 7 and the MicrosoftTeams module, one process per job. Every ensure looks before it creates, so a retried task converges, and an account Entra already holds but Teams does not show yet is adopted instead of failing. Configure each tenant below: its {tenantId, clientId} bundle with a certificate or a certificate thumbprint lives in the vault and never enters a model. Worker-only, and atlas supervises the worker for it.",
    refs: "ADR-0463 \u00b7 ADR-0172", status: "active", statusLabel: "configured below",
  },
  {
    id: "googlecontacts", name: "Google Contacts", kind: "Contacts",
    desc: "Uses a Google address book from a process: finds a contact by e-mail address, phone number or a custom field such as a customer number, reads, lists, creates, updates and deletes contacts, puts a label such as Kunden on one or takes it off, and searches the organization\u0027s Workspace directory for a colleague. A contact arrives as one flat object (email, phone, organization, address, fields, groups) rather than as Google\u0027s lists of entries. Find reads the address book itself, exact and current, so a process asking whether a customer is known does not get the stale answer Google\u0027s search cache can give. Configure each address book below: a service account acting as a Workspace user, or a person\u0027s refresh token, lives in the vault and never enters a model. Worker-only, and atlas supervises the worker for it.",
    refs: "ADR-0476", status: "active", statusLabel: "configured below",
  },
  {
    id: "carddav", name: "CardDAV contacts", kind: "Contacts",
    desc: "Uses a CardDAV address book from a process \u2014 iCloud, Nextcloud, ownCloud, mailbox.org, Posteo, Infomaniak, Fastmail, Synology, Radicale and most mail providers\u0027 \u2014 with the operations and the contact of Google Contacts: finds a contact by e-mail address, phone number or a custom field, reads, searches, lists, creates, updates and deletes contacts, and puts a group such as Kunden on one or takes it off. An update keeps every property it does not change, a photo included, and a repeated create finds the contact the first round made instead of making a second. Configure each address book below: its URL, and the account\u0027s username and app-specific password in the vault, which never enter a model. Worker-only, and atlas supervises the worker for it.",
    refs: "ADR-0490", status: "active", statusLabel: "configured below",
  },
  {
    id: "calendar", name: "Calendar booking", kind: "Calendar",
    desc: "Finds free slots in, and books into, the calendars an organisation keeps its time in \u2014 Microsoft 365 / Exchange Online through Microsoft Graph, Google Workspace through the Google Calendar API, any CalDAV server, Exchange Server through EWS, or an in-memory mock to try a process out: lays a grid over opening hours, offers the slots no appointment touches in one calendar, any of several or all of them together, reserves one so that two customers never get the same slot, confirms it with subject, body and attendees, cancels and reads it. It reads only the times and availability of other people\u0027s appointments, never their subjects.",
    refs: "ADR-0552", status: "active", statusLabel: "configured below",
  },
  {
    id: "atlasreport", name: "Atlas report", kind: "Report",
    desc: "Reads Atlas\u0027s own figures for a report a task form\u0027s chart draws: the instances per process, one process measured over a period or bucket by bucket (day, week, month), the open incidents per process and step, and the catalogue\u0027s delivery promises kept per product. The report is a snapshot taken when the task runs, in the contract atlas.report/1, and it is an ordinary instance variable, so a completed task still shows what its recipient saw. It reads through Atlas\u0027s public read routes with the API token of a technical account, which lives in the vault and never enters a model: operator for the first three, product manager of the catalogues for the delivery report. Worker-only, and atlas supervises the worker for it.",
    refs: "ADR-0555", status: "active", statusLabel: "configured below",
  },
  {
    id: "mcp", name: "MCP tool", kind: "Protocol",
    desc: "Calls one tool of a Model Context Protocol server. A Worker is one server: its endpoint, the credential it asks for, and the list of tools a process may call on it — a tool that is not on the list is not called. A task names the Worker, the tool and its arguments; in an agent-driven ad-hoc subprocess it is one of the agent\u0027s tools, described by the modeller\u0027s own documentation and never by the server\u0027s.",
    refs: "ADR-0568", status: "active", statusLabel: "configured below",
  },
  {
    id: "wikiwikibangbang", name: "wikiwikibangbang", kind: "Wiki",
    desc: "Uses a wikiwikibangbang wiki from a process: opens a task for a person, reads it, changes its properties and labels, moves it through its workflow, comments on it and finds tasks by a query; creates a page, reads it as Markdown and appends to it. A repeated create finds the item an earlier round made when a matching field identifies it, a transition already made counts as made, and an append carries every block of the page back unchanged. Configure each wiki below: its base URL, and the API token of a technical account that is an editor in the spaces processes write to, in the vault, which never enters a model. An account with a system role is refused. Worker-only, and atlas supervises the worker for it.",
    refs: "ADR-0498", status: "active", statusLabel: "configured below",
  },
  {
    id: "mssql", name: "Microsoft SQL Server", kind: "Database",
    desc: sqlWorkerTypeDesc("Microsoft SQL Server", "MSSQL", "@p1", "SQL Server is the one product of the three that also binds them by name (@id), which is why an object-shaped parameters variable is accepted here and refused by the other two."),
    refs: "ADR-0173 \u00b7 ADR-0188 \u00b7 ADR-0221", status: "active", statusLabel: "configured below",
  },
  {
    id: "mariadb", name: "MariaDB", kind: "Database",
    desc: sqlWorkerTypeDesc("MariaDB", "MARIADB", "?", "MariaDB binds only positionally, so an object-shaped parameters variable is refused rather than flattened into an order nobody wrote \u2014 which is why the three database products are three Worker Types and not one with a dialect field."),
    refs: "ADR-0173 \u00b7 ADR-0188 \u00b7 ADR-0221", status: "active", statusLabel: "configured below",
  },
  {
    id: "postgres", name: "PostgreSQL", kind: "Database",
    desc: sqlWorkerTypeDesc("PostgreSQL", "POSTGRES", "$1", "PostgreSQL binds only positionally, so an object-shaped parameters variable is refused rather than flattened into an order nobody wrote \u2014 which is why the three database products are three Worker Types and not one with a dialect field."),
    refs: "ADR-0173 \u00b7 ADR-0188 \u00b7 ADR-0221", status: "active", statusLabel: "configured below",
  },
];

// ---------- Shell ----------
// openSearchPalette is the global "jump to a process or decision" command palette
// behind the topbar search icon (and Ctrl/⌘-K, and "/"). It loads the deployed
// processes, the design drafts, the deployed decisions and the DMN rules once, filters
// them by id or name as you type, and navigates to the picked one. A deployed process
// offers two destinations — the Modeler diagram or the live Operations view —
// pickable per row (click a pill, or ←/→ then Enter); the last choice is remembered. A
// draft only has the Modeler editor.
//
// A deployed decision is listed once, under its label, and is found by the identifier
// a business rule task may call it by too (ADR-0385): searching for the name a process
// uses lands on the decision, which opens in Operations. A DMN rule is listed per
// application that holds it, named with that application, and opens in the Modeler.
// What the signed-in person may not read is not asked for, and a list the server
// refuses leaves the others. Typing an exact id and pressing Enter jumps straight
// there, since an exact id match ranks first.
let __searchOpen = false;
async function openSearchPalette() {
  if (__searchOpen) { const i = document.getElementById("sp-input"); if (i) i.focus(); return; }
  __searchOpen = true;
  // Remembered destination for deployed processes ("modeler" | "operations").
  let target = localStorage.getItem("atlas.search.target") === "operations" ? "operations" : "modeler";
  const setTarget = (t) => { target = t; try { localStorage.setItem("atlas.search.target", t); } catch { /* ignore */ } };

  const ov = document.createElement("div");
  ov.className = "sp-ov";
  ov.innerHTML = `
    <div class="sp" role="dialog" aria-modal="true" aria-label="Search processes and decisions">
      <div class="sp-head">
        <svg class="sp-icon" viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2"><circle cx="11" cy="11" r="7"/><path d="M21 21l-4.3-4.3"/></svg>
        <input id="sp-input" type="text" placeholder="Jump to a process or decision by id or name…" autocomplete="off" spellcheck="false" />
        <kbd class="sp-esc">Esc</kbd>
      </div>
      <div class="sp-results" id="sp-results"></div>
      <div class="sp-foot"><span><kbd>↵</kbd> open</span><span><kbd>←</kbd><kbd>→</kbd> Modeler / Operations</span><span><kbd>↑</kbd><kbd>↓</kbd> move</span></div>
    </div>`;
  document.body.appendChild(ov);
  const input = ov.querySelector("#sp-input");
  const list = ov.querySelector("#sp-results");
  let items = []; // {name, id, kind, version, count, hrefModeler, hrefOps, href, hay}
  let more = 0;   // matches past the shown slice
  let view = [];  // current filtered slice
  let sel = 0;

  const close = () => { __searchOpen = false; document.removeEventListener("keydown", onKey, true); ov.remove(); };
  // Destination href for an item under the current (or an explicit) target.
  const hrefFor = (it, t) => it.kind === "deployed" ? ((t || target) === "operations" ? it.hrefOps : it.hrefModeler) : it.href;
  const go = (it, t) => { if (!it) return; const h = hrefFor(it, t); if (!h) return; close(); location.hash = h; };

  list.innerHTML = `<div class="sp-empty">Loading…</div>`;
  const none = () => [];
  const [procs, drafts, decisions, refs, apps] = await Promise.all([
    api("GET", "/api/v1/processes").catch(none),
    api("GET", "/api/v1/drafts").catch(none),
    mayUse("operator") ? api("GET", "/api/v1/decisions/deployed").catch(none) : [],
    mayUse("modeler") ? api("GET", "/api/v1/dmnrefs").catch(none) : [],
    mayUse("modeler") ? api("GET", "/api/v1/applications").catch(none) : [],
  ]);
  if (!__searchOpen) return; // closed while loading
  for (const g of groupByProcess(procs || [])) {
    const l = g.latest;
    items.push({ name: l.name || l.processId, id: l.processId, kind: "deployed", version: l.version,
      hrefModeler: `#/modeler/d/${l.key}`, hrefOps: `#/operations/p/${l.key}` });
  }
  for (const d of (drafts || [])) {
    items.push({ name: d.name || d.processId, id: d.processId, kind: "draft", href: `#/modeler/draft/${encodeURIComponent(d.processId)}` });
  }
  for (const d of (decisions || [])) {
    const aliases = d.aliases || [];
    items.push({ name: d.decisionId, id: aliases[0] || "", kind: "decision", count: (d.processes || []).length,
      href: `#/operations/decisions/${encodeURIComponent(d.decisionId)}`, also: aliases.join(" ") });
  }
  const appName = new Map((apps || []).map((a) => [a.id, a.name]));
  for (const r of (refs || [])) {
    // The application tells apart the rule every application of a family holds under
    // one name; a rule in none says which model it reads.
    items.push({ name: r.name, id: appName.get(r.projectId) || r.modelRef || "", kind: "dmn",
      href: `#/modeler/dmn/${encodeURIComponent(r.id)}`, also: r.modelRef || "" });
  }
  for (const it of items) it.hay = `${it.id} ${it.name} ${it.also || ""}`.toLowerCase();

  const rank = (it, q) => {
    const id = it.id.toLowerCase(), name = it.name.toLowerCase();
    if (id === q || name === q) return 0;
    if (id.startsWith(q)) return 1;
    if (name.startsWith(q)) return 2;
    return 3;
  };
  // Among equal matches a decision leads, then processes, then the rules: the one
  // decision before the many copies of the rule that make it up.
  const ORDER = { decision: 0, deployed: 1, draft: 1, dmn: 2 };
  const KIND = { decision: "Decision", deployed: "Process", draft: "Process", dmn: "DMN" };
  const rowHTML = (it, i) => {
    const tail = it.kind === "deployed"
      ? `<span class="sp-meta">v${it.version}</span>
         <span class="sp-targets">
           <span class="sp-tgt${target === "modeler" ? " on" : ""}" data-tgt="modeler" title="Open the diagram in the Modeler">Modeler</span>
           <span class="sp-tgt${target === "operations" ? " on" : ""}" data-tgt="operations" title="Open the live Operations view">Operations</span>
         </span>`
      : it.kind === "decision"
        ? `<span class="sp-meta">${it.count} ${it.count === 1 ? "process" : "processes"}</span>
           <span class="sp-go" title="Open the decision in Operations">Operations →</span>`
        : it.kind === "dmn"
          ? `<span class="sp-go" title="Open the rule in the Modeler">Modeler →</span>`
          : `<span class="sp-badge draft">draft</span>`;
    return `<div class="sp-item${i === sel ? " on" : ""}" role="option" data-i="${i}">
      <span class="sp-kind ${it.kind}">${KIND[it.kind]}</span>
      <span class="sp-name">${esc(it.name)}</span>
      <span class="sp-id${it.kind === "dmn" ? " sp-app" : ""}">${esc(it.id)}</span>
      ${tail}
    </div>`;
  };
  const render = () => {
    const q = input.value.trim().toLowerCase();
    const found = (q ? items.filter((it) => it.hay.includes(q)) : items.slice())
      .sort((a, b) => (q ? rank(a, q) - rank(b, q) : 0) || ORDER[a.kind] - ORDER[b.kind]
        || a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
    view = found.slice(0, 50);
    more = found.length - view.length;
    if (sel >= view.length) sel = view.length ? view.length - 1 : 0;
    if (!view.length) {
      list.innerHTML = `<div class="sp-empty">${items.length ? "Nothing matches." : "No processes, drafts or decisions yet."}</div>`;
      return;
    }
    list.innerHTML = view.map(rowHTML).join("")
      + (more ? `<div class="sp-more">+ ${more} more — type more of the name</div>` : "");
    const on = list.querySelector(".sp-item.on");
    if (on) on.scrollIntoView({ block: "nearest" });
  };
  render();
  input.focus();

  input.addEventListener("input", () => { sel = 0; render(); });
  list.addEventListener("click", (e) => {
    const row = e.target.closest(".sp-item"); if (!row) return;
    const it = view[Number(row.dataset.i)]; if (!it) return;
    // A target pill jumps to exactly that destination and remembers the choice; a
    // click anywhere else on the row uses the current default.
    const pill = e.target.closest("[data-tgt]");
    if (pill && it.kind === "deployed") { setTarget(pill.dataset.tgt); go(it, pill.dataset.tgt); return; }
    go(it);
  });
  list.addEventListener("mousemove", (e) => {
    const row = e.target.closest(".sp-item"); if (!row) return;
    const i = Number(row.dataset.i);
    if (i !== sel) { sel = i; list.querySelectorAll(".sp-item").forEach((el, j) => el.classList.toggle("on", j === sel)); }
  });
  ov.addEventListener("mousedown", (e) => { if (e.target === ov) close(); });
  function onKey(e) {
    if (e.key === "Escape") { e.preventDefault(); close(); return; }
    if (e.key === "ArrowDown") { e.preventDefault(); if (view.length) { sel = (sel + 1) % view.length; render(); } return; }
    if (e.key === "ArrowUp") { e.preventDefault(); if (view.length) { sel = (sel - 1 + view.length) % view.length; render(); } return; }
    // ←/→ flip the deployed destination (Modeler ↔ Operations) that Enter will use.
    if (e.key === "ArrowRight" || e.key === "ArrowLeft") {
      if (view[sel] && view[sel].kind === "deployed") { e.preventDefault(); setTarget(target === "modeler" ? "operations" : "modeler"); render(); }
      return;
    }
    if (e.key === "Enter") { e.preventDefault(); if (view[sel]) go(view[sel]); return; }
  }
  document.addEventListener("keydown", onKey, true);
}

// installAppearanceToggle wires the top bar's light/dark switch (ADR-0507). It flips
// between light and a dark surface — somebody following the system who presses it
// has made a choice, and gets the one they asked for; from the cockpit skin
// (ADR-0509), which is dark-surfaced, a press goes to light — and saves it with the
// rest of the display preferences, so it follows them to the next browser; `system`
// and the cockpit stay choices on the Display screen. The label is the state (aria-pressed says whether
// the console is dark) and the title says what a press does; both follow a change
// made anywhere else — the Display screen, another device's record arriving, the
// system turning dark.
function installAppearanceToggle() {
  const btn = document.getElementById("appearance-toggle");
  if (!btn) return;
  const paint = () => {
    const dark = currentAppearance() !== "light";
    btn.setAttribute("aria-pressed", dark ? "true" : "false");
    btn.setAttribute("aria-label", tr("appearance.toggle.label"));
    btn.title = tr(dark ? "appearance.toggle.toLight" : "appearance.toggle.toDark");
  };
  paint();
  document.addEventListener(APPEARANCE_EVENT, paint);
  btn.addEventListener("click", async () => {
    const next = currentAppearance() !== "light" ? "light" : "dark";
    try {
      // savePrefs applies and mirrors first, so the console turns at once; the
      // request only decides whether the account keeps it.
      await savePrefs(api, { ...prefs(), appearance: next });
    } catch (err) {
      toast(tr("appearance.toggle.notSaved", { reason: err.message }), "err");
    }
  });
}

function initShell() {
  const drawer = document.getElementById("drawer");
  const scrim = document.getElementById("scrim");
  const openDrawer = () => { drawer.hidden = false; scrim.hidden = false; };
  const closeDrawer = () => { drawer.hidden = true; scrim.hidden = true; };
  document.getElementById("app-switcher").addEventListener("click", openDrawer);
  document.getElementById("drawer-close").addEventListener("click", closeDrawer);
  scrim.addEventListener("click", closeDrawer);

  // Global "jump to a process" search: the topbar icon, Ctrl/⌘-K anywhere, and "/"
  // when not already typing in a field.
  installDiagramShortcuts({ api, esc, toast });

  const searchBtn = document.getElementById("global-search");
  if (searchBtn) searchBtn.addEventListener("click", openSearchPalette);
  document.addEventListener("keydown", (e) => {
    if ((e.metaKey || e.ctrlKey) && (e.key === "k" || e.key === "K")) { e.preventDefault(); openSearchPalette(); return; }
    if (e.key === "/" && !__searchOpen) {
      const el = document.activeElement;
      if (el && (el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.isContentEditable)) return;
      e.preventDefault(); openSearchPalette();
    }
  });

  // The FEEL assistant (ADR-0445): Ctrl/⌘+Shift+E anywhere, the spark
  // in the top bar, the mini spark on every FEEL field and beside a focused dmn-js
  // cell. Its routes are the modeler's, so the role is asked at the moment it opens —
  // the principal is known only once /auth/me has answered.
  installFeelAssistant({
    api, copy: copyText, toast,
    allowed: () => mayUse("modeler"),
    button: document.getElementById("feel-assistant-btn"),
  });

  installAppearanceToggle();

  const nav = document.getElementById("drawer-apps");
  paintApps();
  nav.addEventListener("click", closeDrawer);

  // Turn the static avatar into an account dropdown (reusing the delegated
  // dropdown machinery): its menu shows who is signed in and offers Log out.
  const acct = document.querySelector(".topbar .avatar");
  if (acct && !acct.classList.contains("dropdown-toggle")) {
    const wrap = document.createElement("div");
    wrap.className = "dropdown";
    acct.parentNode.insertBefore(wrap, acct);
    acct.classList.add("dropdown-toggle");
    wrap.appendChild(acct);
    const menu = document.createElement("div");
    menu.className = "dropdown-menu";
    menu.hidden = true;
    wrap.appendChild(menu);
    window.__acctMenu = menu;
    menu.addEventListener("click", (e) => {
      if (e.target.closest("[data-act=logout]")) { closeAllMenus(); logout(); }
      if (e.target.closest("[data-act=password]")) { closeAllMenus(); openChangePassword(); }
    });
  }

  // The same answer tells the drawer what this server switched off, so it is painted
  // again once it is known.
  loadFeatures().then((i) => {
    document.querySelectorAll(".org").forEach((e) => { e.textContent = "Atlas Org"; });
    paintApps();
    initHelpMenu(!!(i && i.docs));
  });
}

// handbookHelp maps the current route to the most relevant handbook chapter, so
// the "?" menu can offer help *for the view you're looking at* rather than only a
// generic link. The checks mirror the router's order (most specific first); the
// anchor is a section id in handbuch.html and the label is the (English, matching
// the chrome) menu text. Adding a route here is all it takes to give it contextual
// help — the handbook page and the menu wiring are unchanged.
function handbookHelp(path) {
  const H = (anchor, label) => ({ anchor, label });
  // The shop has a handbook of its own (shop-handbuch.html): building catalogues,
  // modelling products and designing their processes. shop() points into it, and the
  // help-context spec holds its anchors to that page as it holds H()'s to the handbook.
  const shop = (anchor, label) => ({ anchor, label, page: "shop-handbuch.html" });
  if (path === "#/console/content-sources") return shop("wiki-inhalt", "Content from the wiki");
  if (path.startsWith("#/catalog")) return shop("katalog-aufbauen", "Building a catalogue");
  if (/^#\/modeler\/dmn\//.test(path)) return H("dmn", "Learn DMN");
  if (/^#\/modeler\/form\b/.test(path)) return H("formulare", "Forms & workers");
  // An application's detail view is where its artifacts are gathered and published —
  // the workshop chapter is the one that builds exactly that, end to end.
  if (/^#\/modeler\/p\//.test(path)) return H("werkstatt", "Building an application");
  if (path.startsWith("#/modeler")) return H("designen", "Designing processes");
  // Before the Tasks rule below, and it has to be: a prefix match on "#/tasks"
  // would swallow it. An access review is not a user task — it is not in the engine
  // at all — so the forms chapter would answer a question nobody asked here.
  if (path.startsWith("#/tasks/recertification")) return H("beispiele", "Rezertifizierung");
  if (path.startsWith("#/tasks")) return H("formulare", "Tasks & forms");
  if (path.startsWith("#/operations/decisions")) return H("dmn", "Learn DMN");
  if (path.startsWith("#/operations/call-activities")) return H("elemente", "BPMN elements");
  // Reconciliation sits in Operations and is not an operations topic. A discrepancy
  // is a disagreement about who holds what, and the operations chapter is about
  // incidents — a token that is stuck. Pointing there would tell a reader that a
  // finding is a malfunction, which is the one thing this whole slice takes pains to
  // say it is not: nothing is broken, two records disagree, and a person decides.
  // The examples chapter is where that is actually explained.
  if (path.startsWith("#/operations/reconciliation")) return H("beispiele", "Reconciliation");
  if (path.startsWith("#/operations")) return H("betrieb", "Operations & incidents");
  // Panorama and Data each have a chapter of their own, and both are places a
  // person arrives at without having read anything: the landscape because it is
  // the one view that says something before you have modelled, the information
  // model because a data object's Type field links straight into it.
  if (path.startsWith("#/panorama") || path === "#/graph") return H("panorama", "Panorama: the landscape");
  if (path.startsWith("#/data")) return H("infomodell", "The information model");
  // The two Console screens whose chapter is not the Console's own: connecting an
  // assistant and reading the grant history are both access control, and that is
  // where the accounts chapter puts them.
  // Before the "#/console" catch-all below, like every other console screen with a
  // chapter of its own: how a person reads the console is not a quick-start topic.
  if (path.startsWith("#/console/settings")) return H("darstellung", "Display settings");
  if (path.startsWith("#/console/ai-access")) return H("konten", "Connecting an AI assistant");
  if (path.startsWith("#/console/api-tokens")) return H("konten", "API tokens for machines");
  if (path.startsWith("#/console/connections")) return H("konten", "Connected accounts");
  if (path.startsWith("#/console/connected-systems")) return H("konten", "Connected systems");
  if (path.startsWith("#/console/start-grants")) return H("konten", "Start grants");
  if (path.startsWith("#/console/approvals")) return H("konten", "Approving an action");
  if (path.startsWith("#/console/security")) return H("konten", "Security: identities and policies");
  if (path.startsWith("#/console/audit")) return H("konten", "The audit log");
  if (path.startsWith("#/console/events")) return H("ereignisse", "Events");
  if (path.startsWith("#/operations/event-log")) return H("ereignisse", "The event log");
  if (path.startsWith("#/operations/interactions/")) return H("ereignisse", "Who a process talks to");
  if (path.startsWith("#/console/engine")) return H("konzepte", "Core concepts");
  // Organization pointed at the worker chapter only because the worker cards used to
  // sit on it; with those on their own page it points there instead, and Organization
  // falls through to the Console's own chapter.
  if (path.startsWith("#/console/workers")) return H("formulare", "Forms & workers");
  // A secret is stored for a worker to resolve, and the worker chapter is where the
  // handbook says how.
  if (path.startsWith("#/console/secrets")) return H("formulare", "Forms & workers");
  if (path.startsWith("#/console")) return H("schnellstart", "Quick start");
  return H("willkommen", "Welcome to atlas");
}

// The help menu is built once (async, after /info resolves) but its contextual
// entry has to follow navigation, which happens independently. We stash the docs
// flag and the current route so either event can (re)render correctly regardless
// of which lands first: initHelpMenu renders using the last route setChrome saw,
// and setHelpContext refreshes the entry in place on every later navigation.
let helpDocsEnabled = false;
let helpRoutePath = "#/console";

// setHelpContext points the "On this page" entry at the chapter for `path`. Safe
// to call before the menu exists (early navigations) — it just records the route.
function setHelpContext(path) {
  helpRoutePath = path;
  const ctx = document.getElementById("help-ctx");
  if (!ctx) return;
  const { anchor, label, page } = handbookHelp(path);
  ctx.href = `/${page || "handbuch.html"}#${anchor}`;
  ctx.innerHTML = `${esc(label)} <span class="ext" aria-hidden="true">↗</span>`;
}

// initHelpMenu fills the top-bar "?" dropdown. It leads with a contextual
// "On this page" link into the handbook chapter for the current view (see
// handbookHelp), then the general references: the Handbook (a self-contained
// bilingual page served regardless of the --docs flag), the Scalar API Explorer
// (/api/docs) when docs are enabled — otherwise an inert hint about --docs=false
// so the missing link is self-explanatory rather than a dead button (ADR-0043) —
// and the Conformance Gallery (always shown; a static asset). Open/close is
// handled by the shared delegated .dropdown-toggle machinery above.
function initHelpMenu(docsEnabled) {
  helpDocsEnabled = docsEnabled;
  const menu = document.getElementById("help-menu");
  if (!menu) return;
  const explorer = docsEnabled
    ? `<a role="menuitem" href="/api/docs" target="_blank" rel="noopener">API Explorer <span class="ext" aria-hidden="true">↗</span></a>`
    : `<span class="help-note">API Explorer is disabled<br><span class="muted">start the server without <code>--docs=false</code></span></span>`;
  const gallery = `<a role="menuitem" href="/conformance-gallery.html" target="_blank" rel="noopener">Conformance Gallery <span class="ext" aria-hidden="true">↗</span></a>`;
  // The shop handbook is the catalogue's, so it leaves the menu with the rest of the
  // area when the server switched that off (ADR-0434).
  const shopHandbook = `<a role="menuitem" href="/shop-handbuch.html" target="_blank" rel="noopener">Shop handbook <span class="ext" aria-hidden="true">↗</span></a>`;
  const handbook = `<a role="menuitem" href="/handbuch.html" target="_blank" rel="noopener">Handbook <span class="ext" aria-hidden="true">↗</span></a>` +
    (FEATURES.catalogue ? shopHandbook : "");
  // Not a link like its neighbours: it opens the overview dialog over the current view
  // rather than leaving it, so it carries no "opens elsewhere" mark.
  const overview = `<button type="button" role="menuitem" data-system-overview>System Overview</button>`;
  const context = `<div class="mlabel">On this page</div>` +
    `<a id="help-ctx" role="menuitem" target="_blank" rel="noopener" href="/handbuch.html"></a>` +
    `<div class="sep"></div>`;
  menu.innerHTML = context + handbook + overview + explorer + gallery;
  // The shared document click closes the menu after this runs, as for any entry.
  // Focus goes back to the "?" button on close — the entry itself is gone with the menu.
  menu.querySelector("[data-system-overview]").addEventListener("click", () =>
    openSystemOverview(document.getElementById("help-btn")));
  setHelpContext(helpRoutePath); // fill the contextual entry for the current view
}

// SYSTEM_OVERVIEW_URL is the architecture diagram as the Console serves it: a copy of
// docs/architecture/system-overview.svg, held to that file by
// TestTheConsoleShowsTheCurrentSystemOverview, because `//go:embed web` cannot reach
// docs/.
const SYSTEM_OVERVIEW_URL = "/system-overview.svg";

// openSystemOverview shows the architecture diagram — apps, interfaces, the engine, its
// embedded persistence and the worker model — in a dialog over whatever is on screen.
// The welcome card and the help menu both open it. The diagram is sized to fit the
// viewport whole, since what it is for is the overview; its labels are small at that
// size, so the dialog also offers it on its own, where the browser can zoom it.
function openSystemOverview(returnTo = document.activeElement) {
  const ov = document.createElement("div");
  ov.className = "modal-ov";
  ov.innerHTML = `
    <div class="modal sysov-modal" role="dialog" aria-modal="true" aria-label="System overview">
      <div class="modal-head">
        <h2>System Overview</h2>
        <button type="button" class="icon-btn" data-x aria-label="Close" title="Close">✕</button>
      </div>
      <div class="modal-body sysov-body">
        <img src="${SYSTEM_OVERVIEW_URL}" alt="Atlas system overview: users and clients, the apps and interfaces, the workflow engine, its embedded persistence (write-ahead log and Pebble state store) and the worker model." />
      </div>
      <div class="modal-foot">
        <div class="modal-actions">
          <a class="btn ghost" href="${SYSTEM_OVERVIEW_URL}" target="_blank" rel="noopener" title="Open the diagram on its own, where it can be zoomed">Full size ↗</a>
          <button type="button" class="btn" data-done title="Close this dialog">Close</button>
        </div>
      </div>
    </div>`;
  document.body.appendChild(ov);
  const close = () => {
    ov.remove();
    document.removeEventListener("keydown", onKey);
    // Back to where the person was, so a keyboard user is not dropped at the top of the page.
    if (returnTo && returnTo.isConnected && typeof returnTo.focus === "function") returnTo.focus();
  };
  const onKey = (e) => { if (e.key === "Escape") close(); };
  document.addEventListener("keydown", onKey);
  ov.addEventListener("mousedown", (e) => { if (e.target === ov) close(); });
  ov.querySelector("[data-x]").addEventListener("click", close);
  const done = ov.querySelector("[data-done]");
  done.addEventListener("click", close);
  done.focus();
}

// ---------- Foreground work awareness (MFE1 / ADR-0514) ----------
// Poll only while this tab is visible and a relevant role/view exists. An incident
// count is a read-side hint, not a push notification, delivery receipt or human
// acknowledgement. Task snapshots never mutate an open form or process instance.
const WORK_POLL_INTERVAL = 10000;
const LEGACY_OPERATIONS_POLL_INTERVAL = 5000;
let incidentCount = 0;
let taskCount = null;
let taskCountExact = true;
let taskFingerprint = null;
let workPollTimer = null;
let workPollPeriod = 0;
let workPollIdentity = "";
let workPollBusy = false;
let watchTasks = false;
let watchIncidents = false;

function paintMobileWorkBadge() {
  const button = document.getElementById("mobile-more-btn");
  const badge = document.getElementById("mobile-more-count");
  if (!button || !badge) return;
  const incident = watchIncidents && incidentCount > 0;
  const task = watchTasks && taskCount !== null && taskCount > 0;
  badge.hidden = !incident && !task;
  badge.classList.toggle("incident", incident);
  badge.textContent = incident ? (incidentCount > 99 ? "99+" : String(incidentCount)) :
    task ? (taskCount > 99 ? "99+" : String(taskCount)) : "";
  button.setAttribute("aria-label", incident
    ? "More navigation: " + incidentCount + " unresolved incidents"
    : task ? "More navigation: " + taskCount + (taskCountExact ? "" : " or more") + " open tasks"
      : "More navigation");
}

function paintIncidentBadge() {
  for (const slot of document.querySelectorAll('.nav-badge[data-badge="incidents"]')) {
    slot.hidden = incidentCount === 0;
    slot.textContent = incidentCount > 999 ? "999+" : String(incidentCount);
    slot.title = incidentCount === 1
      ? "1 token is parked behind an unresolved incident"
      : String(incidentCount) + " tokens are parked behind unresolved incidents";
  }
  paintMobileWorkBadge();
}

function paintTaskBadge() {
  for (const slot of document.querySelectorAll('.nav-badge[data-badge="tasks"]')) {
    slot.hidden = taskCount === null || taskCount === 0;
    slot.textContent = taskCount > 999 ? "999+" : String(taskCount) + (taskCountExact ? "" : "+");
    slot.title = taskCountExact ? String(taskCount) + " open tasks" : "At least " + taskCount + " open tasks";
  }
  paintMobileWorkBadge();
}

// An operator may see incident statistics, while a task user may see the inbox.
// Never request either solely because another role could see it.
async function refreshIncidentBadge() {
  if (!watchIncidents || document.hidden) return;
  const generation = navGen;
  try {
    const stats = await api("GET", "/api/v1/stats");
    if (generation !== navGen || !watchIncidents || document.hidden) return;
    incidentCount = (stats && stats.unresolvedIncidents) || 0;
    paintIncidentBadge();
  } catch { /* preserve the last confirmed value across transient errors */ }
}

async function refreshWorkStatus() {
  if (document.hidden || workPollBusy || (!watchTasks && !watchIncidents)) return;
  workPollBusy = true;
  const generation = navGen;
  try {
    const checks = [];
    if (watchTasks) checks.push(api("GET", "/api/v1/tasks?limit=50").then((page) => {
      if (generation !== navGen || !watchTasks || document.hidden) return;
      const items = (page && page.items) || [];
      const exact = !!(page && page.totalExact);
      taskCount = exact && Number.isFinite(page.total) ? page.total : items.length;
      taskCountExact = exact;
      paintTaskBadge();
      const fingerprint = JSON.stringify([page && page.total, page && page.truncated,
        items.map((t) => [t.key, t.assignee, t.candidateGroups, t.name, t.dueDate, t.priority])]);
      if (taskFingerprint !== null && fingerprint !== taskFingerprint) {
        document.dispatchEvent(new Event("atlas:tasks-changed"));
      }
      taskFingerprint = fingerprint;
    }).catch(() => { /* a failed read is not proof that tasks disappeared */ }));
    if (watchIncidents) checks.push(refreshIncidentBadge());
    await Promise.all(checks);
  } finally {
    workPollBusy = false;
  }
}

// Called on every route change. A single interval follows the authenticated,
// role-filtered shell; the foreground event catches tasks arriving while Safari
// suspended a background tab. On leaving a work surface, stop its reads.
function syncIncidentBadge(appId) {
  const phone = window.matchMedia("(max-width: 860px)").matches;
  const identity = AUTH.enabled ? String(AUTH.user?.id || AUTH.user?.username || "") : "auth-off";
  if (identity !== workPollIdentity) {
    workPollIdentity = identity;
    taskCount = null;
    incidentCount = 0;
    taskFingerprint = null;
  }
  watchTasks = mayUse("user") && (appId === "tasks" || phone);
  watchIncidents = mayUse("operator") && (appId === "operations" || phone);
  if (AUTH.enabled && !AUTH.user) { watchTasks = false; watchIncidents = false; }
  paintIncidentBadge();
  paintTaskBadge();
  if (!watchTasks && !watchIncidents) {
    if (workPollTimer) clearInterval(workPollTimer);
    workPollTimer = null;
    workPollPeriod = 0;
    return;
  }
  const period = phone ? WORK_POLL_INTERVAL :
    appId === "operations" ? LEGACY_OPERATIONS_POLL_INTERVAL : WORK_POLL_INTERVAL;
  if (workPollTimer && workPollPeriod !== period) {
    clearInterval(workPollTimer);
    workPollTimer = null;
  }
  workPollPeriod = period;
  refreshWorkStatus();
  if (!workPollTimer) workPollTimer = setInterval(refreshWorkStatus, period);
}

document.addEventListener("visibilitychange", () => {
  if (!document.hidden) refreshWorkStatus();
});
window.addEventListener("focus", () => { if (!document.hidden) refreshWorkStatus(); });

// paintApps fills the drawer with the apps this person may use. It runs at boot,
// before /auth/me has answered — when nothing is known and everything is offered —
// and again on every navigation, which is the first paint that knows the roles.
// The click handler lives on the container, so repainting never loses it.
function paintApps() {
  const nav = document.getElementById("drawer-apps");
  if (!nav) return;
  // The "opens elsewhere" mark is a CSS ::after on the target attribute rather than
  // a span here: it is presentation, it must not join the link's accessible name,
  // and a glyph inside the text would change what every test reading this menu
  // sees for a reason that has nothing to do with them.
  // Apps of one suite sit under its name, once, above the first of them: the
  // catalogue and the shop are the Marketplace (tshopper phase A,
  // ADR-0515), and saying so in the drawer is
  // what tells a person the two belong together. The caption is not a link and not
  // part of any link's name. Each entry leads with its module's symbol
  // (module-icons.js), hidden from assistive technology so the name alone is what
  // the link says.
  let suite = "";
  nav.innerHTML = APPS.filter((a) => offered(a)).map((a) => {
    const head = a.suite && a.suite !== suite ? `<div class="app-suite" aria-hidden="true">${a.suite}</div>` : "";
    suite = a.suite || "";
    return head +
      `<a href="${a.route}" data-app="${a.id}"${a.separate ? ' target="_blank" rel="noopener"' : ""}>` +
      `${moduleSymbol(a.id)}${a.name}${a.on ? "" : '<span class="soon">soon</span>'}</a>`;
  }).join("");
}

// Phone navigation uses the same role-filtered TOPNAV, not a mobile-only access
// policy. The work links remain available on every app, and nonessential chrome
// actions live behind a single thumb-sized control.
function paintMobileMenu(appId, route) {
  const wrap = document.getElementById("mobile-more");
  const menu = document.getElementById("mobile-more-menu");
  if (!wrap || !menu) return;
  wrap.hidden = false;
  menu.hidden = true;
  document.getElementById("mobile-more-btn")?.setAttribute("aria-expanded", "false");
  menu.replaceChildren();
  const seen = new Set();
  const addLink = (entry) => {
    if (!entry.route || seen.has(entry.route) || !offered(entry)) return;
    seen.add(entry.route);
    const link = document.createElement("a");
    link.href = entry.route;
    link.setAttribute("role", "menuitem");
    if (entry.separate) { link.target = "_blank"; link.rel = "noopener"; }
    if (route === entry.route) link.setAttribute("aria-current", "page");
    link.textContent = entry.name;
    if (entry.badge) {
      const count = document.createElement("span");
      count.className = "nav-badge";
      count.dataset.badge = entry.badge;
      count.hidden = true;
      link.append(count);
    }
    menu.append(link);
  };
  if (mayUse("user")) addLink({ name: "My tasks", route: "#/tasks", badge: "tasks" });
  if (mayUse("operator") || selfStartOffered()) addLink({ name: "Start process", route: "#/tasks/start" });
  if (mayUse("operator")) addLink({ name: "Incidents", route: "#/operations/incidents", badge: "incidents" });
  for (const entry of (TOPNAV[appId] || [])) {
    if (entry.items) entry.items.forEach(addLink);
    else addLink(entry);
  }
  const separator = document.createElement("div");
  separator.className = "sep";
  separator.setAttribute("role", "separator");
  menu.append(separator);
  for (const [name, action] of [["Search processes", "search"], ["Switch appearance", "appearance"]]) {
    const button = document.createElement("button");
    button.type = "button";
    button.setAttribute("role", "menuitem");
    button.dataset.mobileAction = action;
    button.textContent = name;
    menu.append(button);
  }
  addLink({ name: "Display settings", route: "#/console/settings" });
  addLink({ name: "Help", route: "/handbuch.html" });
}

function setChrome(appId, route) {
  document.getElementById("app-name").textContent =
    (APPS.find((a) => a.id === appId) || {}).name || "atlas";
  // Beside the name, the app's symbol — the one its drawer entry leads with — so the
  // bar says where one is at a glance, and on a phone, where the name gives way, too.
  // It joins the mark (or an organisation's logo); it never replaces it.
  document.getElementById("app-symbol").innerHTML = moduleSymbol(appId, 22);
  paintApps();
  const topnav = document.getElementById("topnav");
  topnav.innerHTML = (TOPNAV[appId] || []).filter((t) => offered(t)).map((t) => {
    // A group is one entry that opens its pages in a menu (the shared dropdown, which
    // is position:fixed, so the bar scrolling sideways cannot clip it). It is marked
    // active while one of its pages is open, so the bar still says where one is.
    if (t.items) {
      const pages = t.items.filter((i) => offered(i));
      if (!pages.length) return "";
      const here = pages.some((i) => i.route === route);
      return `<div class="dropdown topnav-group" data-group="${t.name}">` +
        `<button type="button" class="topnav-group-btn dropdown-toggle${here ? " active" : ""}" aria-haspopup="menu">` +
        `${t.name}<span class="topnav-caret" aria-hidden="true">▾</span></button>` +
        `<div class="dropdown-menu" role="menu" hidden>` +
        pages.map((i) => `<a href="${i.route}" role="menuitem"${i.route === route ? ` class="active" aria-current="page"` : ""}>${i.name}</a>`).join("") +
        `</div></div>`;
    }
    // A `separate` entry is a page of its own and opens in one, exactly as the
    // drawer opens it. Rendered as a plain link it would replace the console in the
    // same tab, which is the behaviour the note above APPS argues against: the only
    // way back is one small link, and somebody in the middle of something loses it.
    return `<a href="${t.route}"${t.separate ? ` target="_blank" rel="noopener"` : ""} ` +
      `class="${t.route === route ? "active" : ""}">${t.name}` +
      (t.badge ? `<span class="nav-badge" data-badge="${t.badge}" hidden></span>` : "") + `</a>`;
  }).join("");
  // When the view names do not fit they scroll sideways within the bar, and the one
  // open may be past its edge; bring it into view so the bar says where one is.
  const current = topnav.querySelector(":scope > a.active, .topnav-group-btn.active");
  if (current && topnav.scrollWidth > topnav.clientWidth) {
    const bar = topnav.getBoundingClientRect(), link = current.getBoundingClientRect();
    topnav.scrollLeft += link.left - bar.left - (bar.width - link.width) / 2;
  }
  paintMobileMenu(appId, route);
  syncIncidentBadge(appId); // the nav says how many tokens are stuck, before anything is opened
  document.querySelectorAll("#drawer-apps a").forEach((a) =>
    a.classList.toggle("active", a.dataset.app === appId));
  setHelpContext(route); // keep the "?" menu's contextual help pointed at this view
  const fullBleed = route.includes("/modeler/d/") || route.includes("/modeler/draft/") || route.includes("/modeler/form/") || route.includes("/modeler/new") || route.includes("/operations/p/") ||
    route.includes("/modeler/dmn/new") || route.includes("/modeler/dmn/e/") || route.includes("/modeler/dmn/d/");
  document.body.classList.toggle("editor-mode", fullBleed);
  // The Tasks inbox is a wide three-pane layout, so it drops the centered
  // max-width the default content column uses while keeping normal padding.
  document.body.classList.toggle("tasks-mode", appId === "tasks");
  // The Starmap is a picture of a whole estate, and its legibility is a function of
  // the pixels it gets: the world is fitted to the canvas, so every pixel of width
  // the column withholds comes back off every node and every gap between them. It
  // drops the centred column for the same reason the Tasks inbox does, and keeps the
  // padding.
  document.body.classList.toggle("starmap-mode", route === "#/panorama/starmap" || route === "#/graph");
  // A class diagram is a picture of a model for the same reason, and it is read the
  // same way: the canvas fits the whole model into what it is given, so every pixel
  // the centred column keeps is one taken off every box and every line between them.
  // It is the drawing that wants the room, so this is the diagram's route and not the
  // list of models beside it, which is a list and reads better in a column.
  document.body.classList.toggle("infomodel-mode", route.startsWith("#/data/m/"));
  // A catalogue is maintained in two columns — a list on the left, the thing being
  // created or edited beside it on the right — and that is a working surface rather
  // than a page to read: the centred column would divide 1120px between a table and a
  // form, leaving both narrower than what they hold. It drops the column exactly as
  // the Tasks inbox does, and keeps the padding. Both of its routes, because both are
  // that shape: the catalogues and the one being created, then the products, the
  // relations and the maintainers of one catalogue.
  document.body.classList.toggle("catalog-mode", route.startsWith("#/catalog"));
  // The Incidents view is two tables an operator works in, and the cause table's
  // cells that cannot wrap — the process id, the timestamp, the controls on the action
  // line — add up to more than the centred column holds: it scrolled inside its card,
  // with the actions cut off at the card's edge, while a wide screen stayed empty
  // beside it. It drops the column like the Tasks inbox does, and keeps the padding;
  // the message column is the one that takes what the window adds.
  document.body.classList.toggle("incidents-mode", route === "#/operations/incidents");
}

// ---------- Release notes ----------
// The Console landing page shows the release notes: CHANGELOG.md as this binary was
// built from it, read by the server at /api/v1/release-notes
// (ADR-0444). They replace the curated What's New
// feed, whose per-entry translation and regeneration cost more on every change than
// the feed gave back. The notes are English, as the CHANGELOG is; the section's own
// labels follow the landing page's language.
//
// Every layer is collapsible so the section stays compact: the section, each release
// (the newest is open; an older one loads its changes when opened) and each change.
const RN_STRINGS = {
  en: {
    title: "Release notes", unreleased: "Unreleased",
    changes: (n) => `${n} change${n === 1 ? "" : "s"}`,
    all: "Show all changes", older: "Show older releases", changelog: "Read in the changelog",
    loading: "Loading…", failed: "These notes could not be loaded.",
    categories: {},
  },
  de: {
    title: "Release Notes", unreleased: "Unveröffentlicht",
    changes: (n) => `${n} Änderung${n === 1 ? "" : "en"}`,
    all: "Alle Änderungen anzeigen", older: "Ältere Releases anzeigen", changelog: "Im Changelog lesen",
    loading: "Wird geladen…", failed: "Diese Notes konnten nicht geladen werden.",
    categories: {
      Added: "Neu", Changed: "Geändert", Fixed: "Behoben", Removed: "Entfernt",
      Deprecated: "Veraltet", Security: "Sicherheit", Notes: "Hinweise",
    },
  },
};
const RN_INITIAL_RELEASES = 3;
const RN_INITIAL_CHANGES = 8;

// The landing page carries two bilingual sections — the release notes and the
// key-features tile — and they share one language: switching the tile's toggle
// repaints both, so the page is never half English and half German. The storage key
// keeps the name it had under What's New, so a reader's earlier choice still holds.
const CONSOLE_LANG_KEY = "atlas.whatsnew.lang";
function consoleLang() {
  try {
    const s = localStorage.getItem(CONSOLE_LANG_KEY);
    if (s === "de" || s === "en") return s;
  } catch { /* ignore */ }
  return /^de/i.test(navigator.language || "") ? "de" : "en";
}
function setConsoleLang(l) {
  try { localStorage.setItem(CONSOLE_LANG_KEY, l); } catch { /* ignore */ }
  paintReleaseNotes(document.getElementById("release-notes-slot"), l);
  paintKeyFeatures(document.getElementById("key-features-slot"), l, setConsoleLang);
}

// rn caches what the section has fetched, and what the reader opened, so a language
// switch or a return to the landing page repaints without going back to the network.
// releases maps a version to its notes: null while loading, false when that failed.
const rn = { index: null, releases: new Map(), open: new Set(), all: new Set(), older: false };

// rnInline renders the inline markdown the notes keep — `code`, **bold** and *emphasis*.
// It escapes first, so the tags it adds are the only markup in the result.
function rnInline(s) {
  return esc(s)
    .replace(/`([^`]+)`/g, "<code>$1</code>")
    .replace(/\*\*([^*]+)\*\*/g, "<b>$1</b>")
    .replace(/(^|[\s(])\*([^*\s](?:[^*]*[^*\s])?)\*(?=[\s.,;:!?)]|$)/g, "$1<i>$2</i>");
}

const rnLink = (link, label) => link && /^https?:\/\//.test(link.url)
  ? `<a class="rn-link" href="${esc(link.url)}" target="_blank" rel="noopener">${esc(label)} <span class="ext" aria-hidden="true">↗</span></a>`
  : "";

async function renderReleaseNotes(slot) {
  if (!slot) return;
  let doc;
  try { doc = await api("GET", "/api/v1/release-notes"); } catch { return; } // the landing page works without it
  const releases = doc && Array.isArray(doc.releases) ? doc.releases : [];
  if (!releases.length) return;
  rn.index = releases;
  if (!rn.open.size) rn.open.add(releases[0].version);
  paintReleaseNotes(slot, consoleLang());
}

// rnLoad fetches one release's notes once, and again only after a failure.
function rnLoad(slot, version) {
  const have = rn.releases.get(version);
  if (have || have === null) return;
  rn.releases.set(version, null);
  api("GET", "/api/v1/release-notes/" + encodeURIComponent(version))
    .then((r) => rn.releases.set(version, r))
    .catch(() => rn.releases.set(version, false))
    .finally(() => rnFill(slot, version, consoleLang()));
}

// rnFill repaints one release's body in place, leaving the rest of the section — and
// whatever the reader has opened in it — alone.
function rnFill(slot, version, lang) {
  if (!slot) return;
  const t = RN_STRINGS[lang] || RN_STRINGS.en;
  for (const d of slot.querySelectorAll(".rn-release")) {
    if (d.dataset.version === version) d.querySelector(".rn-body").innerHTML = rnBodyHTML(version, t);
  }
}

function rnChangeHTML(c, t) {
  const cat = t.categories[c.category] || c.category || "";
  return `<details class="rn-change fold-sub"><summary>` +
    (cat ? `<span class="chip rn-cat">${esc(cat)}</span>` : "") +
    `<span class="rn-change-title">${rnInline(c.title || "")}</span></summary>` +
    `<div class="rn-change-body">${c.text ? `<p>${rnInline(c.text)}</p>` : ""}` +
    `${c.link ? rnLink(c.link, c.link.label) : ""}</div></details>`;
}

function rnBodyHTML(version, t) {
  const r = rn.releases.get(version);
  if (r === false) return `<p class="muted">${esc(t.failed)}</p>`;
  if (!r) return `<p class="muted">${esc(t.loading)}</p>`;
  const intro = (r.intro || []).map((b) => b.kind === "list"
    ? `<ul class="rn-intro">${(b.items || []).map((i) => `<li>${rnInline(i)}</li>`).join("")}</ul>`
    : `<p class="rn-intro">${rnInline(b.text || "")}</p>`).join("");
  const changes = r.changes || [];
  const shown = rn.all.has(version) ? changes : changes.slice(0, RN_INITIAL_CHANGES);
  const list = shown.length ? `<div class="rn-changes">${shown.map((c) => rnChangeHTML(c, t)).join("")}</div>` : "";
  const more = shown.length < changes.length
    ? `<button type="button" class="rn-more" data-all="${esc(version)}">${esc(t.all)} (${changes.length})</button>`
    : "";
  return intro + list + `<div class="rn-foot">${more}${rnLink(r.link, t.changelog)}</div>`;
}

function rnReleaseHTML(s, t) {
  const name = s.version === "Unreleased" ? t.unreleased : s.version;
  return `<details class="rn-release fold-sub" data-version="${esc(s.version)}"${rn.open.has(s.version) ? " open" : ""}>` +
    `<summary><span class="rn-version">${esc(name)}</span>` +
    (s.date ? `<span class="rn-date">${esc(s.date)}</span>` : "") +
    `<span class="rn-count">${esc(t.changes(s.changeCount || 0))}</span></summary>` +
    `<div class="rn-body">${rnBodyHTML(s.version, t)}</div></details>`;
}

function paintReleaseNotes(slot, lang) {
  if (!slot || !rn.index) return;
  const t = RN_STRINGS[lang] || RN_STRINGS.en;
  const shown = rn.older ? rn.index : rn.index.slice(0, RN_INITIAL_RELEASES);
  const hidden = rn.index.length - shown.length;
  // The card folds under its heading like every topic (fold.js), remembered as
  // "release-notes" whatever the language; each release inside it is a <details> of
  // its own, opened to load its changes.
  slot.innerHTML =
    `<div class="card release-notes" data-fold="release-notes">` +
    `<div class="rn-head"><h2 class="rn-title">${esc(t.title)}</h2></div>` +
    `<div class="rn-list">${shown.map((s) => rnReleaseHTML(s, t)).join("")}</div>` +
    (hidden > 0 ? `<button type="button" class="rn-more" data-older>${esc(t.older)} (${hidden})</button>` : "") +
    `</div>`;

  // A release loads its changes the first time it is opened.
  slot.querySelectorAll(".rn-release").forEach((d) => d.addEventListener("toggle", () => {
    const v = d.dataset.version;
    if (d.open) { rn.open.add(v); rnLoad(slot, v); } else rn.open.delete(v);
  }));
  // Assigned rather than added: the slot outlives every repaint, and a listener per
  // repaint would answer one click several times.
  slot.onclick = (e) => {
    const btn = e.target instanceof Element && e.target.closest(".rn-more");
    if (!btn) return;
    if (btn.dataset.all) {
      // Appended rather than repainted, so a change the reader has open stays open.
      const v = btn.dataset.all, r = rn.releases.get(v);
      const list = btn.closest(".rn-body")?.querySelector(".rn-changes");
      rn.all.add(v);
      if (!r || !list) { rnFill(slot, v, consoleLang()); return; }
      const t = RN_STRINGS[consoleLang()] || RN_STRINGS.en;
      list.insertAdjacentHTML("beforeend", r.changes.slice(RN_INITIAL_CHANGES).map((c) => rnChangeHTML(c, t)).join(""));
      btn.remove();
    } else {
      rn.older = true;
      paintReleaseNotes(slot, consoleLang());
    }
  };
  for (const v of rn.open) rnLoad(slot, v);
}

// ---------- Views ----------
async function viewConsoleDashboard() {
  view.innerHTML = `
    <div id="storage-alert-slot"></div>
    <div id="catalogue-stranded-slot"></div>
    <div id="api-tokens-expiring-slot"></div>
    <div id="approvals-waiting-slot"></div>
    <div class="card welcome-card">
      <div class="welcome-text">
      <div class="welcome-head">
        <span class="mark welcome-mark${hasLogoCached() ? " has-logo" : ""}" aria-hidden="true">${
          hasLogoCached() ? `<img class="mark-img" alt="" src="${esc(LOGO_URL)}" />` : BUILTIN_MARK
        }</span>
        <h1>${signedInName() ? tr("dashboard.welcome.titleNamed", { name: esc(signedInName()) }) : esc(tr("dashboard.welcome.title"))}</h1>
        <span id="welcome-version" class="welcome-version muted"></span>
      </div>
      <p class="muted">${tr("dashboard.welcome.intro")}</p>
      <ol class="steps">
        <li>${tr("dashboard.welcome.step.model")}</li>
        <li>${tr("dashboard.welcome.step.deploy")}</li>
        <li>${tr("dashboard.welcome.step.watch")}</li>
      </ol>
      <div class="row">
        <a class="btn" href="#/modeler">${esc(tr("dashboard.welcome.openModeler"))}</a>
        <a class="btn ghost" href="#/console/engine">${esc(tr("dashboard.welcome.viewEngine"))}</a>
        <a class="btn ghost" href="/handbuch.html" target="_blank" rel="noopener">${esc(tr("dashboard.welcome.handbook"))}</a>
        <button type="button" class="btn ghost" data-system-overview title="${esc(tr("dashboard.welcome.systemOverviewTitle"))}">${esc(tr("dashboard.welcome.systemOverview"))}</button>
      </div>
      </div>
      <img class="welcome-art" src="welcome.svg" alt="" width="480" height="320" />
    </div>
    <div id="release-notes-slot"></div>
    <div class="grid2" style="margin-top:18px">
      <div class="card">
        <div class="between"><h2>${esc(tr("dashboard.deployments.title"))}</h2><a href="#/modeler">${esc(tr("dashboard.deployments.viewAll"))}</a></div>
        <p id="dep-summary" class="muted">${esc(tr("dashboard.deployments.loading"))}</p>
        <a class="btn neutral" href="#/modeler/new">${esc(tr("dashboard.deployments.newDiagram"))}</a>
      </div>
      <div class="card">
        <div class="between"><h2>${esc(tr("dashboard.engine.title"))}</h2><a href="#/operations">${esc(tr("dashboard.engine.instances"))}</a></div>
        <div class="stats" style="margin-top:6px">
          <div class="stat"><b id="s-pi">0</b><span>${esc(tr("dashboard.engine.activeProcessInstances"))}</span></div>
          <div class="stat"><b id="s-ei">0</b><span>${esc(tr("dashboard.engine.activeElementInstances"))}</span></div>
        </div>
      </div>
    </div>
    <div id="storage-card-slot"></div>
    <div id="key-features-slot"></div>`;
  view.querySelector("[data-system-overview]").addEventListener("click", () => openSystemOverview());
  // These slots are filled after the route has folded the view, each when its module's
  // answer arrives, and the storage card, the release notes and the key features are
  // redrawn in place (a checkpoint, a language, older releases); a watch on each slot's
  // own children folds what lands in it (fold.js), whenever it lands.
  for (const id of ["storage-alert-slot", "catalogue-stranded-slot", "api-tokens-expiring-slot",
    "approvals-waiting-slot", "storage-card-slot", "release-notes-slot", "key-features-slot"]) {
    const slot = document.getElementById(id);
    new MutationObserver(() => foldCards(slot, pageOf(location.hash))).observe(slot, { childList: true });
  }
  // What switching the catalogue off strands (ADR-0434): asked only where it can have
  // an answer — the catalogue off, and an administrator looking — so nobody else pays a
  // request for it. Fills its own slot, and is silent when nothing is stranded.
  if (!FEATURES.catalogue && mayUse("admin")) renderCatalogueStranded(document.getElementById("catalogue-stranded-slot"));
  // API tokens about to expire (ADR-0194): asked only by an administrator, the one
  // person who may read the list and mint the replacement. Silent otherwise.
  if (mayUse("admin")) {
    import("./apitokens.js").then((m) => m.renderExpiringTokens(document.getElementById("api-tokens-expiring-slot"), { api }))
      .catch(() => {});
  }
  // The disk under the data directory (ADR-0481): asked only by an
  // administrator, the one person the route answers and the one who can free space.
  // The card is always shown to them; the alert above the dashboard only when the room
  // runs low, the server is frozen below its reserve, or the engine has halted.
  if (mayUse("admin")) {
    import("./storage.js").then((m) => m.renderStorage({
      alertSlot: document.getElementById("storage-alert-slot"),
      cardSlot: document.getElementById("storage-card-slot"),
      api,
    })).catch(() => {});
  }
  // Action approvals waiting for this person's answer (ADR-0475 §9): asked only when
  // somebody is signed in, because only a person answers one. Silent otherwise.
  if (AUTH.enabled && AUTH.user) {
    import("./approvals.js").then((m) => m.renderWaitingApprovals(document.getElementById("approvals-waiting-slot"), { api }))
      .catch(() => {});
  }
  renderReleaseNotes(document.getElementById("release-notes-slot")); // fills its own slot; safe if it fails
  // The key-features tile sits below the dashboard's own tiles: what Atlas is, for
  // someone who arrived here without having read the README. Fills its own slot,
  // and is silent if the asset is missing.
  renderKeyFeatures(document.getElementById("key-features-slot"), consoleLang(), setConsoleLang);
  // The running version next to the heading, so "which build is this?" is answered
  // on the first screen rather than only on the admin-only Engine view. Loaded on
  // its own and silent on failure: a missing badge must not cost the dashboard.
  api("GET", "/api/v1/info").then((i) => {
    const el = document.getElementById("welcome-version");
    if (el) el.textContent = versionLabel(i);
  }).catch(() => {});
  try {
    const [procs, stats] = await Promise.all([
      api("GET", "/api/v1/processes"),
      api("GET", "/api/v1/stats"),
    ]);
    document.getElementById("dep-summary").textContent = procs.length
      ? trPlural("dashboard.deployments.count", procs.length)
      : tr("dashboard.deployments.none");
    document.getElementById("s-pi").textContent = stats.activeProcessInstances;
    document.getElementById("s-ei").textContent = stats.activeElementInstances;
  } catch (e) { toast(e.message, "err"); }
}

// renderCatalogueStranded tells an administrator, on the dashboard, which processes
// are still working orders on a server that switched the catalogue off. The start
// writes the same as a log line, and a log line is lost wherever nobody reads the
// start. Read live, so the notice goes away once those instances are finished or
// ended. Silent on failure and when nothing is stranded: it is an addition to a page
// that works without it.
async function renderCatalogueStranded(slot) {
  if (!slot) return;
  let s;
  try { s = await api("GET", "/api/v1/catalogue-switch"); } catch { return; }
  const total = s ? (s.shopProcessInstances || 0) + (s.productProcessInstances || 0) : 0;
  if (!s || s.catalogue !== false || total === 0) return;
  const rows = (s.processes || []).map((p) =>
    `<li><code>${esc(p.processId)}</code> — ${esc(String(p.instances))} running</li>`).join("");
  slot.innerHTML = `
    <div class="card catalogue-stranded" role="status">
      <h2>Orders left mid-way by the switched-off catalogue</h2>
      <p>The shop, the catalogue, the orders and the inventory are switched off on this server
      (<code>--catalogue=false</code>), but ${total} process instance${total === 1 ? " is" : "s are"} still working orders.
      Each fails at its next call to the order routes and, its retries spent, raises an incident.</p>
      <ul>${rows}</ul>
      <p class="muted">Switch the catalogue back on and retry those incidents to finish the orders,
      or end the instances deliberately.</p>
      <div class="row">
        <a class="btn ghost" href="#/operations/incidents">Open incidents</a>
        <a class="btn ghost" href="#/operations">Instances</a>
      </div>
    </div>`;
}

async function viewConsoleEngine() {
  view.innerHTML = `
    <div class="card">
      <div class="between"><h1>Engine</h1><span class="pill ok"><span class="dot"></span>running</span></div>
      <p class="muted">Single-node, single partition. State is materialized from an append-only
      write-ahead log; every transition is durable before it becomes visible.</p>
      <div class="stats" style="margin-top:14px">
        <div class="stat"><b id="e-pi">0</b><span>active process instances</span></div>
        <div class="stat"><b id="e-ei">0</b><span>active element instances</span></div>
        <div class="stat"><b id="e-dep">0</b><span>deployed definitions</span></div>
        <div class="stat"><b>1</b><span>partition</span></div>
      </div>
    </div>`;
  view.innerHTML += `
    <div class="card" id="node-card" style="margin-top:14px">
      <h2>This node</h2>
      <p class="muted">The identity this server presents to other atlas servers (ADR-0189). The id is
      minted once and survives restarts — it is what a landscape view correlates against, and what an
      architecture model binds to with <code>atlas.runtimeId</code>. The name is for people; the id is
      for machines, and changing the name never changes the id.</p>
      <div id="node-info" class="muted">loading…</div>
    </div>`;
  // The installation's constants, read by a process as server.NAME
  // (ADR-0456) — beside the node identity, whose name and environment
  // a process can read as server.name and server.environment.
  view.innerHTML += `
    <div class="card" id="server-constants-card" style="margin-top:14px">
      <h2>${esc(tr("constants.server.title"))}</h2>
      <div id="server-constants"><p class="muted">loading…</p></div>
    </div>`;
  view.innerHTML += `
    <div class="card" id="build-card" style="margin-top:14px">
      <h2>Build</h2>
      <p class="muted">Which commit this running server was built from — check it against the merged code to confirm the deployed binary is up to date.</p>
      <div id="build-info" class="muted">loading…</div>
    </div>`;
  try {
    const [procs, stats, info, node] = await Promise.all([
      api("GET", "/api/v1/processes"),
      api("GET", "/api/v1/stats"),
      api("GET", "/api/v1/info"),
      api("GET", "/api/v1/node"),
    ]);
    document.getElementById("e-pi").textContent = stats.activeProcessInstances;
    document.getElementById("e-ei").textContent = stats.activeElementInstances;
    document.getElementById("e-dep").textContent = procs.length;
    document.getElementById("build-info").innerHTML = buildInfoHTML(info);
    mountNodeCard(node);
  } catch (e) { toast(e.message, "err"); }
  renderServerConstants(document.getElementById("server-constants"));
}

// nodeInfoHTML renders the node descriptor. The id is shown in full and
// monospaced: it is a value somebody copies into a model binding, and a truncated
// identifier is one that gets pasted wrong.
//
// The features list is what this node advertises it can be asked for. It is
// derived server-side from the routes actually mounted, so it is worth showing
// verbatim rather than summarising: an operator comparing two servers is looking
// for the difference.
function nodeInfoHTML(n) {
  n = n || {};
  const labels = Object.entries(n.labels || {});
  const rows = [
    ["Runtime id", `<span style="font-family:ui-monospace,monospace">${esc(n.id || "—")}</span>`],
    ["Name", esc(n.name || "—")],
    ["Environment", esc(n.environment || "—")],
    ["Partition", `${esc(String(n.partition ?? "—"))} of ${esc(String(n.partitions ?? "—"))}`],
    ["Labels", labels.length
      ? labels.map(([k, v]) => `<span class="pill">${esc(k)}=${esc(v)}</span>`).join(" ")
      : "<span class=\"muted\">none</span>"],
    ["Features", (n.features || []).length
      ? (n.features || []).map((f) => `<code>${esc(f)}</code>`).join(" ")
      : "<span class=\"muted\">none advertised</span>"],
  ];
  return `<table class="kv-table">${rows.map(([k, v]) =>
    `<tr><td style="padding:2px 16px 2px 0; color:var(--muted); vertical-align:top">${k}</td><td>${v}</td></tr>`).join("")}</table>`;
}

// mountNodeCard renders the descriptor and, for an administrator, the form that
// names it. Naming is admin-only on the server (ADR-0209), so the form is not
// offered to anybody else rather than offered and refused.
function mountNodeCard(node) {
  const slot = document.getElementById("node-info");
  if (!slot) return;
  const editable = mayUse("admin");
  // The form gets a heading of its own: under the descriptor's table it read as more of
  // the table, and was missed. A process reads the name and the environment as server.name
  // and server.environment when its model declares them (ADR-0456).
  slot.innerHTML = nodeInfoHTML(node) + (editable ? `
    <h3 id="node-form-head" style="margin:16px 0 4px">Name this node</h3>
    <p class="muted" style="margin:0 0 4px; font-size:12px">For people, and for processes that read
      <code>server.name</code> and <code>server.environment</code>. Changing them never changes the runtime id.</p>
    <form id="node-form" class="row" style="gap:10px; margin-top:8px; flex-wrap:wrap; align-items:flex-end">
      <label class="field" style="margin:0"><span>Name</span>
        <input id="node-name" type="text" maxlength="200" placeholder="e.g. Zurich primary"
          value="${esc(node.name || "")}" /></label>
      <label class="field" style="margin:0"><span>Environment</span>
        <input id="node-env" type="text" maxlength="200" placeholder="e.g. production"
          value="${esc(node.environment || "")}" /></label>
      <button class="btn" type="submit">Save</button>
    </form>` : "");
  if (!editable) return;
  document.getElementById("node-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    try {
      const saved = await api("PUT", "/api/v1/node", {
        name: document.getElementById("node-name").value,
        environment: document.getElementById("node-env").value,
      });
      mountNodeCard(saved);
      toast("Node identity saved");
    } catch (e) { toast(e.message, "err"); }
  });
}

// buildInfoHTML renders the version/VCS metadata from GET /api/v1/info: the version
// string, the git commit (short) with a dirty marker, the build time, and the Go
// toolchain. A missing revision means the binary was built outside a git checkout.
// versionLabel is the short form of the build metadata for the dashboard heading:
// the product version and, when the binary carries one, the same 12-character
// commit prefix the Engine view's Build card shows, so the two can be compared.
function versionLabel(i) {
  i = i || {};
  const parts = [i.version ? "v" + i.version : ""];
  if (i.revision) parts.push(i.revision.slice(0, 12) + (i.modified ? " (modified)" : ""));
  return parts.filter(Boolean).join(" · ");
}

function buildInfoHTML(i) {
  i = i || {};
  const rev = i.revision ? i.revision.slice(0, 12) + (i.modified ? " (modified)" : "") : "unknown (built outside a git checkout)";
  const rows = [
    ["Version", esc(i.version || "—")],
    ["Commit", esc(rev)],
    ["Built", esc(i.buildTime || "—")],
    ["Go", esc(i.go || "—")],
  ];
  return `<table class="kv-table">${rows.map(([k, v]) =>
    `<tr><td style="padding:2px 16px 2px 0; color:var(--muted)">${k}</td><td style="font-family:ui-monospace,monospace">${v}</td></tr>`).join("")}</table>`;
}

// LOG_LEVELS are the levels the logs page filters by, most severe first. A level
// slog spells with an offset ("ERROR+2", "WARN-4") belongs to the level it starts
// with, and a line that names none is "other".
const LOG_LEVELS = [
  { id: "error", label: "Error" },
  { id: "warn", label: "Warn" },
  { id: "info", label: "Info" },
  { id: "debug", label: "Debug" },
];

// logLevelOf reads the level off one log line, in each of the shapes the server
// writes: text (level=WARN), JSON ("level":"WARN"), and the standard logger's
// "2026/12/15 14:57:16 WARN …" before the handler is set up.
function logLevelOf(line) {
  const m = /\blevel=("?)([A-Za-z]+)/.exec(line) ||
    /"level"\s*:\s*"([A-Za-z]+)/.exec(line) ||
    /^\d{4}\/\d\d\/\d\d \d\d:\d\d:\d\d(?:\.\d+)? ([A-Z]+)\b/.exec(line);
  const word = m ? (m[2] || m[1]).toLowerCase() : "";
  if (word.startsWith("err")) return "error";
  if (word.startsWith("warn")) return "warn";
  if (word.startsWith("info")) return "info";
  if (word.startsWith("debug")) return "debug";
  return "other";
}

// logFilterFromHash reads the filter a logs address carries
// (#/console/logs?level=warn,error&q=auth), so a filtered view survives a reload
// and can be sent to somebody.
function logFilterFromHash(hash) {
  const at = (hash || "").indexOf("?");
  const q = new URLSearchParams(at < 0 ? "" : hash.slice(at + 1));
  const known = new Set([...LOG_LEVELS.map((l) => l.id), "other"]);
  const levels = new Set((q.get("level") || "").split(",").filter((l) => known.has(l)));
  return { levels, text: q.get("q") || "" };
}

// viewConsoleLogs shows the recent server-log tail (GET /api/v1/logs) so an
// operator can diagnose from the browser without shell access — e.g. to read the
// script-worker startup lines. It auto-refreshes; the interval is cleared on route
// change via __atlasCleanup. The level buttons and the text filter narrow what is
// shown in the browser; the server sends the whole tail either way.
async function viewConsoleLogs() {
  const gen = navGen;
  const filter = logFilterFromHash(location.hash);
  view.innerHTML = `
    <div class="card">
      <div class="between">
        <h1>Server logs</h1>
        <div class="row" style="gap:12px; align-items:center">
          <label class="field inline" style="margin:0"><input type="checkbox" id="log-follow" checked> Auto-refresh</label>
          <button class="btn neutral" id="log-copy" title="Copy the lines shown to the clipboard">Copy</button>
          <button class="btn neutral" id="log-refresh" title="Reload the latest log lines now">Refresh</button>
        </div>
      </div>
      <p class="muted">The most recent server log lines (an in-memory tail). Look here for the
      script-worker startup lines, e.g. <code>powershell script worker enabled (pwsh found on PATH)</code>
      or a <code>WARNING: … not found on PATH</code>. With authentication enabled this is admin-only.</p>
      <div class="log-filter" role="group" aria-label="Filter the log">
        <span class="muted">Level</span>
        <span class="log-levels" id="log-levels"></span>
        <input type="search" id="log-q" class="log-q" placeholder="Filter text…" aria-label="Filter text" value="${esc(filter.text)}">
      </div>
      <pre id="log-out" class="log-out">loading…</pre>
      <p class="muted small log-shown" id="log-shown" aria-live="polite"></p>
    </div>`;
  const out = document.getElementById("log-out");
  const follow = document.getElementById("log-follow");
  const levelsEl = document.getElementById("log-levels");
  const shown = document.getElementById("log-shown");
  const qInput = document.getElementById("log-q");
  let all = []; // { text, level } for every line of the last read
  let visible = [];
  let loaded = false;

  const remember = () => {
    const q = new URLSearchParams();
    if (filter.levels.size) q.set("level", [...filter.levels].join(","));
    if (filter.text) q.set("q", filter.text);
    const query = q.toString().replace(/%2C/g, ",");
    try { history.replaceState(null, "", "#/console/logs" + (query ? "?" + query : "")); } catch { /* address stays */ }
  };
  const render = () => {
    const counts = {};
    for (const l of all) counts[l.level] = (counts[l.level] || 0) + 1;
    const levels = counts.other ? [...LOG_LEVELS, { id: "other", label: "Other" }] : LOG_LEVELS;
    levelsEl.innerHTML = levels.map((l) =>
      `<button type="button" class="btn neutral toggle log-lvl ${l.id}" data-level="${l.id}" aria-pressed="${filter.levels.has(l.id)}"` +
      ` title="Show ${l.label.toLowerCase()} lines">${l.label} <span class="log-count">${counts[l.id] || 0}</span></button>`).join("");
    const needle = filter.text.toLowerCase();
    visible = all.filter((l) => (!filter.levels.size || filter.levels.has(l.level)) &&
      (!needle || l.text.toLowerCase().includes(needle)));
    const atBottom = out.scrollHeight - out.scrollTop - out.clientHeight < 40;
    if (!loaded) return;
    if (!all.length) out.textContent = "(no log lines captured yet)";
    else if (!visible.length) out.innerHTML = `<span class="muted">No line matches the filter.</span>`;
    else out.innerHTML = visible.map((l) => `<span class="log-line ${l.level}">${esc(l.text)}</span>`).join("");
    if (atBottom) out.scrollTop = out.scrollHeight;
    const n = (x) => String(x);
    shown.textContent = !all.length ? "" : visible.length === all.length
      ? `${n(all.length)} line${all.length === 1 ? "" : "s"}`
      : `Showing ${n(visible.length)} of ${n(all.length)} lines · Copy copies only the lines shown`;
  };
  const load = async () => {
    try {
      const r = await api("GET", "/api/v1/logs");
      all = ((r && r.lines) || []).map((text) => ({ text, level: logLevelOf(text) }));
      loaded = true;
      render();
    } catch (e) {
      out.textContent = "Failed to load logs: " + (e && e.message || e);
    }
  };
  render();
  await load();
  // Navigated away while the first load was in flight: don't install a poll that
  // now writes into a detached node, and don't overwrite the new view's cleanup.
  if (superseded(gen)) return;
  levelsEl.addEventListener("click", (e) => {
    const b = e.target.closest("[data-level]");
    if (!b) return;
    const id = b.dataset.level;
    if (filter.levels.has(id)) filter.levels.delete(id);
    else filter.levels.add(id);
    remember();
    render();
  });
  qInput.addEventListener("input", () => {
    filter.text = qInput.value;
    remember();
    render();
  });
  document.getElementById("log-refresh").addEventListener("click", load);
  // Copying beats selecting here: the tail repaints every two seconds, so a
  // hand-made selection is gone before it can be dragged to the end. The lines
  // shown go at once — filtered, if a filter is set — which is also what someone
  // pasting into an issue or a chat actually wants.
  document.getElementById("log-copy").addEventListener("click", async () => {
    const text = visible.map((l) => l.text).join("\n");
    if (!text.trim()) {
      toast("Nothing to copy yet", "err");
      return;
    }
    const lines = visible.length;
    if (await copyText(text)) {
      toast(`Copied ${lines} log line${lines === 1 ? "" : "s"}`);
    } else {
      toast("Could not copy \u2014 select the text and copy it by hand", "err");
    }
  });
  const timer = setInterval(() => { if (follow.checked) load(); }, 2000);
  window.__atlasCleanup = () => clearInterval(timer);
}

// constantChangeHTML renders one name a "constants" audit event changed: added with its
// value, removed with the value it had, or changed from one value (and type) to another.
function constantChangeHTML(c) {
  const val = (v, t) => `<code>${esc(v)}</code>${t && t !== "string" ? ` <span class="muted small">${esc(t)}</span>` : ""}`;
  const name = `<b>${esc(c.name)}</b>`;
  switch (c.change) {
    case "added": return `${name} added: ${val(c.to, c.toType)}`;
    case "removed": return `${name} removed (was ${val(c.from, c.fromType)})`;
    default: return `${name} ${val(c.from, c.fromType)} → ${val(c.to, c.toType)}`;
  }
}

// viewConsoleAudit is the global admin audit view (ADR-0184): the access-control
// history across every application in one place — who shared, revoked, changed
// visibility, or transferred ownership, and when — and every change to the constants an
// application or the installation holds (ADR-0184, amended). Admin-only on the server; a
// signed-in non-admin gets a notice rather than an error card. Subject and owner ids
// are resolved to names via the principals directory when it loads.
async function viewConsoleAudit() {
  const gen = navGen;
  view.innerHTML = `
    <div class="card">
      <div class="between">
        <h1>Audit log</h1>
        <div class="row" style="gap:12px; align-items:center">
          <label class="field inline" style="margin:0">Action
            <select id="audit-action">
              <option value="">All</option>
              <option value="share">Share</option>
              <option value="unshare">Revoke</option>
              <option value="visibility">Visibility</option>
              <option value="transfer">Transfer</option>
              <option value="constants">Constants</option>
            </select>
          </label>
          <button class="btn neutral" id="audit-refresh" title="Reload the audit log">Refresh</button>
        </div>
      </div>
      <p class="muted">Access-control changes across every application — shares, revokes, visibility changes, and ownership transfers — and changes to the constants an application or this installation holds, newest first.</p>
      <div id="audit-out">loading…</div>
    </div>`;

  // Resolve subject/owner ids to names when the directory is available; degrade to
  // the raw id otherwise. Admins can always read the principals directory (ADR-0073).
  let byId = new Map();
  try {
    const dir = await api("GET", "/api/v1/principals");
    byId = new Map((dir || []).map((p) => [p.id, p]));
  } catch { /* leave empty — ids show raw */ }
  const nameOf = (id) => { const p = byId.get(id); return p ? p.name : id; };
  const isGroup = (id) => { const p = byId.get(id); return p ? p.type === "group" : false; };

  const detail = (e) => {
    switch (e.action) {
      case "share": return `shared with ${esc(nameOf(e.subjectId))}${isGroup(e.subjectId) ? " (group)" : ""} as ${esc(e.role)}`;
      case "unshare": return `removed ${esc(nameOf(e.subjectId))}${isGroup(e.subjectId) ? " (group)" : ""}`;
      case "visibility": return `visibility ${esc(e.from)} → ${esc(e.to)}`;
      case "transfer": return `ownership ${esc(nameOf(e.from))} → ${esc(nameOf(e.to))}`;
      // What each constant was and became (ADR-0456): the values
      // are identifiers, kept so the log answers what an instance started with.
      case "constants": return (e.constants || []).map(constantChangeHTML).join("<br>");
      default: return esc(e.action);
    }
  };
  const actionPill = (a) => {
    const cls = { share: "ok", unshare: "err", visibility: "warn", transfer: "warn", constants: "warn" }[a] || "";
    return `<span class="pill ${cls}">${esc(a)}</span>`;
  };

  const out = document.getElementById("audit-out");
  const load = async (action) => {
    let page;
    try {
      page = await api("GET", "/api/v1/audit" + (action ? "?action=" + encodeURIComponent(action) : ""));
    } catch (e) {
      if (superseded(gen)) return;
      if (/admin/i.test(e.message)) {
        out.innerHTML = `<p class="muted">The global audit log is available to administrators only.</p>`;
      } else {
        out.innerHTML = `<p class="muted">Failed to load the audit log: ${esc(e.message || String(e))}</p>`;
      }
      return;
    }
    if (superseded(gen)) return;
    const events = (page && page.items) || [];
    if (!events.length) {
      out.innerHTML = `<p class="muted">No changes recorded yet.</p>`;
      return;
    }
    // The endpoint counts every match and then returns a window of it, so this total is
    // the number of changes rather than the number on screen
    // (ADR-0378).
    const cut = page.truncated
      ? `<p class="muted small">Showing the newest ${events.length} of ${page.total}. Narrow by action, or ask for more with ?limit=.</p>`
      : "";
    const rows = events.map((e) => `
      <tr>
        <td class="muted small" style="white-space:nowrap">${esc(fmtTime(e.at))}</td>
        <td>${actionPill(e.action)}</td>
        <td>${e.applicationId ? esc(e.applicationName || e.applicationId) : `<span class="muted">Server (every application)</span>`}</td>
        <td>${detail(e)}</td>
        <td>${esc(e.actorName || e.actorId || "—")}</td>
      </tr>`).join("");
    out.innerHTML = `${cut}
      <table class="table" data-dt-key="audit">
        <thead><tr><th>When</th><th>Action</th><th>Application</th><th>Change</th><th>By</th></tr></thead>
        <tbody>${rows}</tbody>
      </table>`;
    // Refresh and the action picker rebuild the table itself, not just its rows, and
    // the route's one enhancement pass is long past — so the new table needs its sort
    // headers and filter row again.
    enhanceViewTables();
  };

  await load("");
  if (superseded(gen)) return;
  const sel = document.getElementById("audit-action");
  document.getElementById("audit-refresh").addEventListener("click", () => load(sel.value));
  sel.addEventListener("change", () => load(sel.value));
}

// viewConsoleBackup is the one-file backup/restore of design-time data (ADR-0107):
// Download streams GET /api/v1/backup as a .tar.gz (a plain same-origin anchor, so
// the session cookie authenticates it); Restore POSTs the chosen file to
// /api/v1/restore. User accounts and the vault key are never in the archive; with
// authentication enabled both endpoints are admin-only.
async function viewConsoleBackup() {
  const gen = navGen;
  // Two topics under one title, each a card headed by its <h2> so it folds (fold.js):
  // the design-time archive, and the whole-instance snapshot.
  view.innerHTML = `
    <h1>Backup &amp; restore</h1>
    <div class="card" id="backup-design">
      <h2>Design-time data</h2>
      <p class="muted">Download a single archive of your design-time data — projects, drafts,
      deployments, forms, decisions, workers — to keep or move to another instance.
      User accounts and the secret vault key are never included. With authentication enabled this is admin-only.</p>
      <div class="row" style="gap:12px; align-items:center; margin-top:8px">
        <a class="btn" href="/api/v1/backup" download>Download backup (.tar.gz)</a>
      </div>

      <h3 style="margin:22px 0 6px">Restore</h3>
      <p class="muted">Uploading a backup overwrites artifacts that share an id. Restored drafts,
      projects, forms and decisions appear immediately; <strong>deployed processes take effect after the
      next server restart</strong>. Workers keep their configuration but need their secrets re-entered.</p>
      <div class="row" style="gap:12px; align-items:center">
        <input type="file" id="restore-file" accept=".gz,.tgz,application/gzip">
        <button class="btn neutral" id="restore-btn" title="Upload the chosen backup archive and restore its artifacts">Restore from file</button>
      </div>
      <p id="restore-status" class="muted" style="margin-top:10px" hidden></p>
    </div>

    <div class="card" id="backup-full" style="margin-top:16px">
      <h2>Full snapshot</h2>
      <p class="muted">A whole-instance snapshot for disaster recovery or migration: it also captures the
      <strong>WAL — every running instance</strong> — plus user accounts and the vault key, so a restore
      reconstitutes a complete, immediately-usable engine elsewhere. The derivable state store is rebuilt
      from the WAL on restore. The file carries secrets — treat it like the server itself. Admin-only when
      authentication is enabled.</p>
      <div class="row" style="gap:12px; align-items:center; margin-top:8px">
        <a class="btn" href="/api/v1/backup/full" download>Download full snapshot (.tar.gz)</a>
        <a class="btn neutral" href="/api/v1/backup/full?documents=true" download title="${esc(tr("backup.full.withDocumentsTitle"))}">${esc(tr("backup.full.withDocuments"))}</a>
      </div>

      <h3 style="margin:22px 0 6px">Restore full snapshot</h3>
      <p class="muted"><strong>This replaces the entire engine</strong> — running instances, design-time data,
      users and the vault key. It cannot be applied live: the upload is staged and applied on the
      <strong>next server restart</strong>, which then rebuilds state from the restored WAL.</p>
      <div class="row" style="gap:12px; align-items:center">
        <input type="file" id="restore-full-file" accept=".gz,.tgz,application/gzip">
        <button class="btn neutral" id="restore-full-btn" title="Upload a full snapshot; it is applied on the next server restart">Stage full restore</button>
      </div>
      <p id="restore-full-status" class="muted" style="margin-top:10px" hidden></p>
    </div>`;
  if (superseded(gen)) return;

  // wireRestore binds a file picker + button to an upload endpoint, reporting into a
  // status line. onOk builds the success message from the JSON response.
  const wireRestore = (fileId, btnId, statusId, url, confirmMsg, onOk) => {
    const status = document.getElementById(statusId);
    document.getElementById(btnId).addEventListener("click", async () => {
      const file = document.getElementById(fileId).files[0];
      if (!file) { toast("Choose a backup file first", "error"); return; }
      if (!window.confirm(confirmMsg)) return;
      status.hidden = false;
      status.textContent = "Uploading…";
      try {
        const res = await fetch(url, { method: "POST", headers: { "Content-Type": "application/gzip" }, body: file });
        const data = await res.json().catch(() => null);
        if (!res.ok) throw new Error((data && data.error) || res.statusText);
        status.textContent = onOk(data || {});
        // A restore that held records back is not a restore that succeeded quietly:
        // the records it declined are the operator's next decision, so the toast says
        // so rather than going green over a partial result
        // (ADR-0357).
        const held = (data && data.skipped) || 0;
        toast(held ? `Restored, but ${held} deployed definition(s) were not taken` : "Restore complete",
          held ? "warn" : "ok");
      } catch (e) {
        status.textContent = "Restore failed: " + (e && e.message || e);
        toast("Restore failed", "error");
      }
    });
  };

  wireRestore(
    "restore-file", "restore-btn", "restore-status", "/api/v1/restore",
    "Restore from this file? Artifacts sharing an id will be overwritten. Deployed definitions whose key is already in use here are NOT taken — a key belongs to the installation that issued it.",
    (d) => restoreSummary(d),
  );
  wireRestore(
    "restore-full-file", "restore-full-btn", "restore-full-status", "/api/v1/restore/full",
    "Restore a FULL snapshot? This replaces the entire engine — running instances, design-time data, users and the vault key — and is applied on the next server restart.",
    (d) => `Staged ${d.restored || 0} file(s). Restart the server to apply the full restore.`,
  );
}

// userForm renders the create or edit form for a user. In edit mode the username
// is immutable (it identifies existing sessions and references) and the password
// has its own action, so neither appears here.
// GRANTABLE_ROLES is the roles an account can be given, in the order the form
// offers them, each with what it lets the person do. The wording matters more than
// it looks: an administrator picking roles is deciding who may deploy a model,
// which is code execution, and "modeler" alone does not say that.
const GRANTABLE_ROLES = [
  { id: "admin", name: "Administrator", what: "accounts, credentials, secrets, settings, backup and restore" },
  { id: "modeler", name: "Modeller", what: "author drafts, forms and decisions — and deploy them" },
  { id: "operator", name: "Operator", what: "start, cancel and repair instances; read runtime data" },
  { id: "user", name: "User", what: "work on tasks and read what they are given" },
  { id: "productmanager", name: "Product manager", what: "maintain the shop's catalogues and products, and publish releases" },
  { id: "feedreader", name: "Feed reader", what: "read the event feed of action outcomes, granted and revoked rights and incidents, and nothing else" },
];

function userForm(u, people) {
  const isEdit = !!u;
  const held = (isEdit && u.roles) || ["user"];
  const boxes = GRANTABLE_ROLES.map((r) =>
    `<label class="field inline" title="${esc(r.what)}">` +
    `<input type="checkbox" name="role-${r.id}"${held.includes(r.id) ? " checked" : ""}> ` +
    `${r.name} <span class="muted">— ${esc(r.what)}</span></label>`).join("");
  return `<div class="card" style="margin:0 0 14px; background:var(--bg)">
    <h3 style="margin:0 0 8px">${isEdit ? "Edit user" : "New user"}</h3>
    <form class="user-form">
      ${isEdit ? "" : `<label class="field">Username<input name="username" autocomplete="off" required></label>`}
      <label class="field">Display name<input name="displayName" value="${isEdit ? esc(u.displayName || "") : ""}"></label>
      <label class="field">Email<input name="email" type="email" value="${isEdit ? esc(u.email || "") : ""}"></label>
      ${isEdit ? "" : `<p class="muted" style="margin:0 0 10px">The account is created without a password. Its owner sets one through a one-time link — sent to the address above, or handed over by you. Nobody else ever knows it.</p>`}
      <div class="field"><b>Roles</b><div class="muted" style="margin:2px 0 6px">What this account may do. Untick everything and it can only sign in.</div>${boxes}</div>
      ${isEdit ? lineManagerField(u, people) : ""}
      ${isEdit ? `<label class="field inline"><input type="checkbox" name="disabled"${u.disabled ? " checked" : ""}> Disabled</label>` : ""}
      <div class="row" style="margin-top:4px"><button class="btn" type="submit" title="${isEdit ? "Save changes to this user" : "Create the user account"}">${isEdit ? "Save changes" : "Create user"}</button></div>
    </form>
    ${isEdit ? avatarField(u) : ""}</div>`;
}

// lineManagerField is whom a `superior` approval of this person's orders goes to
// (ADR-0470). Every other account is offered; the
// account itself never is. Where the directory mirror reports the manager the field
// is shown and not offered for editing — the server refuses the edit, because a value
// typed here would outlive the directory changing it — and the form leaves it out of
// what it sends.
function lineManagerField(u, people) {
  const fromDirectory = !!u.managerDirectoryId;
  const others = (people || []).filter((p) => p.id !== u.id);
  const label = (p) => `${p.displayName || p.username}${p.displayName ? ` (${p.username})` : ""}`;
  const known = others.some((p) => p.id === u.managerId);
  const options = [`<option value="">— none —</option>`]
    .concat(others.map((p) => `<option value="${esc(p.id)}"${p.id === u.managerId ? " selected" : ""}>${esc(label(p))}</option>`))
    // A manager whose account is gone stays visible as what it is, rather than the
    // select quietly showing "none" and a save then clearing it.
    .concat(u.managerId && !known ? [`<option value="${esc(u.managerId)}" selected>${esc(u.managerId)} — no account</option>`] : [])
    .join("");
  const note = fromDirectory
    ? `The directory reports this person's line manager (${esc(u.managerDirectoryId)}); change it there, and the mirror brings it here.`
    : "Whom an approval of the kind “superior” goes to when this person orders.";
  return `<label class="field">Line manager
    <select name="managerId"${fromDirectory ? " disabled" : ""}>${options}</select>
    <span class="muted manager-note" style="font-size:12px">${note}</span></label>`;
}

// avatarField is the picture, outside the form on purpose.
//
// Everything above it is one PATCH of the record; a picture is bytes on a route of
// its own and lands the moment it is chosen. Inside the form it would sit beside a
// Save button it does not obey — a person would pick a file, press Save, and be
// told the user was updated while the picture they chose went nowhere.
//
// Offered only when editing. A picture belongs to an account, and there is no
// account to hang it on until the create has returned an id.
function avatarField(u) {
  const src = `/api/v1/users/${encodeURIComponent(u.id)}/avatar`;
  return `<div class="avatar-field" data-uid="${esc(u.id)}" style="border-top:1px solid var(--border); margin-top:14px; padding-top:12px">
    <b>Picture</b>
    <p class="muted" style="margin:2px 0 8px">Shown beside this person's name wherever atlas names
      them — a task list, an approval, the shop's recipient picker. PNG or JPEG; a large
      one is scaled down before it is uploaded.
      ${u.avatarSource === "entra"
    ? "This one came from the directory; uploading here replaces it, and the mirror will not put it back."
    : ""}</p>
    <div class="row" style="align-items:center">
      <img class="user-avatar-preview" src="${esc(src)}" alt=""
        style="width:48px; height:48px; border-radius:50%; object-fit:cover; border:1px solid var(--border)" hidden>
      <span class="user-avatar-none muted" style="font-size:12px" hidden>No picture.</span>
      <input type="file" class="avatar-file" accept="image/png,image/jpeg" aria-label="Choose a picture">
      <button class="btn ghost" type="button" data-avact="upload">Upload</button>
      <button class="btn ghost" type="button" data-avact="remove">Remove</button>
    </div>
  </div>`;
}

// wireAvatarField hangs the two buttons off whichever edit form is open.
//
// The upload goes through apiBytes and not api(): that helper sends JSON, and this
// route takes the bytes themselves under their own Content-Type — the same shape
// the catalogue's brand mark uses, and for the same reason.
function wireAvatarField(slot, reload) {
  const box = slot.querySelector(".avatar-field");
  if (!box) return;
  const id = box.dataset.uid;
  const img = box.querySelector(".user-avatar-preview");
  const none = box.querySelector(".user-avatar-none");
  // Whether there is a picture is answered by the image itself: it loads or it
  // 404s. Reading avatarSource instead would believe a record over the bytes.
  const has = () => { img.hidden = false; none.hidden = true; };
  const hasNot = () => { img.hidden = true; none.hidden = false; };
  img.addEventListener("load", has);
  img.addEventListener("error", hasNot);
  if (img.complete) (img.naturalWidth ? has : hasNot)();

  box.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-avact]");
    if (!b) return;
    b.disabled = true;
    try {
      if (b.dataset.avact === "upload") {
        const file = box.querySelector(".avatar-file").files[0];
        if (!file) { toast("Choose a PNG or JPEG first", "err"); return; }
        // Scaled down here, so a photograph straight off a camera is taken rather
        // than refused for its size; picturescale.js says why here and not on the
        // server, and why it carries no number of the server's limit.
        await uploadPicture(file,
          (picture) => apiBytes("PUT", `/api/v1/users/${encodeURIComponent(id)}/avatar`, picture),
          PERSON);
        toast("Picture updated", "ok");
      } else {
        await api("DELETE", `/api/v1/users/${encodeURIComponent(id)}/avatar`);
        toast("Picture removed", "ok");
      }
      reload();
    } catch (err) { toast(err.message, "err"); } finally { b.disabled = false; }
  });
}

// rolesFrom reads the ticked roles back off the form.
//
// It keeps any role the form does not offer. Roles are a free-form list on the
// record — an installation may carry one of its own for its own reporting — and an
// edit dialog that silently dropped it would be an edit nobody made.
const rolesFrom = (fd, u) => {
  const picked = GRANTABLE_ROLES.filter((r) => fd.get("role-" + r.id)).map((r) => r.id);
  const known = new Set(GRANTABLE_ROLES.map((r) => r.id));
  const kept = ((u && u.roles) || []).filter((r) => !known.has(r));
  return picked.concat(kept);
};

// createUser creates the account without a password and then has its owner set one
// (ADR-0526): with an address, by mailing them the
// activation link; without one, by handing the administrator the link to pass on in
// person. The administrator never chooses or sees a password.
async function createUser(fd, reload) {
  let created;
  try {
    created = await api("POST", "/api/v1/users", {
      username: (fd.get("username") || "").trim(),
      displayName: (fd.get("displayName") || "").trim(),
      email: (fd.get("email") || "").trim(),
      roles: rolesFrom(fd),
    });
    toast("User created", "ok");
  } catch (e) { toast("could not create user: " + e.message, "err"); return; }
  if (created && created.email) await sendPasswordLink(created, false);
  else if (created) await copyPasswordLink(created);
  reload();
}

async function saveUser(id, fd, reload, u) {
  try {
    const body = {
      displayName: (fd.get("displayName") || "").trim(),
      email: (fd.get("email") || "").trim(),
      roles: rolesFrom(fd, u),
      disabled: !!fd.get("disabled"),
    };
    // Only a change is sent. A disabled select (the directory's) is not in the form
    // data at all, and re-sending an unchanged manager would fail an unrelated edit
    // once that manager's account is gone.
    const manager = fd.get("managerId");
    if (manager !== null && manager !== ((u && u.managerId) || "")) body.managerId = manager;
    await api("PATCH", `/api/v1/users/${encodeURIComponent(id)}`, body);
    toast("User updated", "ok");
    reload();
  } catch (e) { toast("could not update user: " + e.message, "err"); }
}

// sendPasswordLink mails the account's owner the one-time link through which they set
// their password — an activation for a new account, a reset for one that has a
// password, which stays valid until the new one is set.
async function sendPasswordLink(u, ask = true) {
  if (ask && !window.confirm(`Send "${u.username}" a link to set a new password, to ${u.email}? Their current password stays valid until they use it.`)) return;
  if (!ask && !window.confirm(`Send "${u.username}" the link to set their password, to ${u.email}?`)) return;
  try {
    await api("POST", `/api/v1/users/${encodeURIComponent(u.id)}/password-link`, { send: true });
    toast(`Password link sent to ${u.email}`, "ok");
  } catch (e) { toast("could not send the password link: " + e.message, "err"); }
}

// copyPasswordLink hands the administrator the link to pass on in person — for an
// account without an address, or an instance without mail. It opens once and expires.
async function copyPasswordLink(u) {
  try {
    const r = await api("POST", `/api/v1/users/${encodeURIComponent(u.id)}/password-link`, {});
    const link = r.url || (location.origin + r.path);
    const until = r.expiresAt ? fmtDateTime(r.expiresAt * 1000) : "";
    window.prompt(`Hand this link to "${u.username}" in person — not by an unencrypted channel. It sets their password once${until ? " and expires " + until : ""}.`, link);
  } catch (e) { toast("could not create the password link: " + e.message, "err"); }
}

// revokePassword makes the account's current password stop working and then has its
// owner set a new one (ADR-0526, amendment of 2026-11-04) — for a password somebody
// else knows: one an administrator typed, one that was mailed, one read off a log. A
// link alone would leave it valid until the owner uses the link. The account then awaits
// activation and is signed out everywhere; with an address the link is mailed, without
// one it is handed to the administrator to pass on in person.
async function revokePassword(u, reload) {
  const how = u.email ? `then send them a link to set a new one, to ${u.email}` : "then hand you a link to give them in person";
  if (!window.confirm(`Revoke the password of "${u.username}"? Their current password stops working at once and they are signed out everywhere; ${how}. Until they use the link, nobody can sign in as this account.`)) return;
  try {
    const r = await api("POST", `/api/v1/users/${encodeURIComponent(u.id)}/password-link`, { send: !!u.email, revoke: true });
    if (u.email) toast(`Password revoked; link sent to ${u.email}`, "ok");
    else {
      const link = r.url || (location.origin + r.path);
      const until = r.expiresAt ? fmtDateTime(r.expiresAt * 1000) : "";
      window.prompt(`Password revoked. Hand this link to "${u.username}" in person — not by an unencrypted channel. It sets their password once${until ? " and expires " + until : ""}.`, link);
    }
  } catch (e) { toast("could not revoke the password: " + e.message, "err"); }
  reload();
}

async function toggleUserDisabled(u, reload) {
  try {
    await api("PATCH", `/api/v1/users/${encodeURIComponent(u.id)}`, { disabled: !u.disabled });
    toast(u.disabled ? "User enabled" : "User disabled", "ok");
  } catch (e) { toast("could not update user: " + e.message, "err"); }
  reload();
}

async function deleteUser(u, reload) {
  if (!window.confirm(`Delete user "${u.username}"? This cannot be undone.`)) return;
  try {
    await api("DELETE", `/api/v1/users/${encodeURIComponent(u.id)}`);
    toast(`Deleted "${u.username}"`, "ok");
  } catch (e) { toast("could not delete user: " + e.message, "err"); }
  reload();
}

// ---------- Groups (ADR-0180) ----------
async function createGroup(reload) {
  const name = window.prompt("Group name");
  if (name == null) return;
  const trimmed = name.trim();
  if (!trimmed) { toast("Group name is required", "err"); return; }
  try {
    await api("POST", "/api/v1/groups", { name: trimmed });
    toast(`Created group "${trimmed}"`, "ok");
  } catch (e) { toast("could not create group: " + e.message, "err"); }
  reload();
}

async function renameGroup(g, reload) {
  const name = window.prompt("Rename group", g.name);
  if (name == null) return;
  const trimmed = name.trim();
  if (!trimmed) { toast("Group name is required", "err"); return; }
  try {
    await api("PATCH", `/api/v1/groups/${encodeURIComponent(g.id)}`, { name: trimmed });
    toast("Renamed group", "ok");
  } catch (e) { toast("could not rename group: " + e.message, "err"); }
  reload();
}

async function deleteGroup(g, reload) {
  if (!window.confirm(`Delete group "${g.name}"? Projects shared with it lose that access.`)) return;
  try {
    await api("DELETE", `/api/v1/groups/${encodeURIComponent(g.id)}`);
    toast(`Deleted "${g.name}"`, "ok");
  } catch (e) { toast("could not delete group: " + e.message, "err"); }
  reload();
}

async function addGroupMember(groupId, userId, reload) {
  if (!userId) return;
  try {
    await api("PUT", `/api/v1/groups/${encodeURIComponent(groupId)}/members/${encodeURIComponent(userId)}`);
  } catch (e) { toast("could not add member: " + e.message, "err"); }
  reload();
}

async function removeGroupMember(groupId, userId, reload) {
  try {
    await api("DELETE", `/api/v1/groups/${encodeURIComponent(groupId)}/members/${encodeURIComponent(userId)}`);
  } catch (e) { toast("could not remove member: " + e.message, "err"); }
  reload();
}

// viewConsoleWorkers is the Console's Workers page: what Atlas can delegate to and
// what this instance has actually configured. The two read in that order because that
// is the order an operator works in — pick a Worker Type, point it somewhere.
//
// They were the bottom cards of Organization, under the user roster, the groups and
// the colour picker. That page answers "who uses this instance"; a worker is not a
// person, and the integrations are what an operator comes back to — past everything
// they were filed behind. The vault they resolve their credentials from was the last
// card here too, and has a page of its own now (viewConsoleSecrets).
async function viewConsoleWorkers() {
  const gen = navGen;
  const pill = (c) => c.status === "active"
    ? `<span class="pill ok"><span class="dot"></span>${esc(c.statusLabel)}</span>`
    : `<span class="pill warn"><span class="dot"></span>${esc(c.statusLabel)}</span>`;
  // The cell sorts by the type's name rather than by everything it says about it; the
  // filter still reads the whole cell, description and records included.
  const workerTypeRow = (c) => `<tr>
      <td data-sort="${esc(c.name)}">
        <span class="chip">${esc(c.name)}</span>
        <span class="muted" style="font-size:12px; margin-left:6px">${esc(c.kind)}</span>
        <div class="muted" style="font-size:13px; margin-top:4px">${esc(c.desc)}${
          c.refs ? ` <span style="opacity:.7">(${esc(c.refs)})</span>` : ""}</div>
      </td>
      <td style="text-align:right; white-space:nowrap; vertical-align:top">${pill(c)}</td>
    </tr>`;

  // Configured workers (ADR-0041): operator-configured integrations, secret
  // references only. Today the runtime wires the temis decision worker.
  let workers = [];
  try { workers = (await api("GET", "/api/v1/connectors")) || []; } catch { /* leave empty */ }
  // What a worker's row shows depends on what this caller may do with it
  // (ADR-0205). The server sends the full record with a `role` to anybody at viewer
  // or above, and a catalog entry — name, Worker Type, enabled — to everybody else, so
  // that a modeller can still author against a worker whose configuration is not
  // theirs. `role` is absent exactly in that second case.
  const workerScope = (c) => ({
    role: c.role || "",
    configurable: !!c.role,
    editor: c.role === "editor" || c.role === "owner",
    owner: c.role === "owner",
  });
  const ownershipPill = (c) => {
    const sc = workerScope(c);
    if (!sc.configurable) {
      return `<span class="pill vis" title="Somebody else configures this worker. You can still reference it by name in a model.">not yours</span>`;
    }
    if (!sc.owner) {
      return `<span class="pill vis" title="Shared with you as ${esc(sc.role)}">shared with you</span>`;
    }
    const shared = (c.members || []).length;
    return shared
      ? `<span class="pill vis" title="Shared with ${shared} other ${shared === 1 ? "principal" : "principals"}">shared · ${shared}</span>`
      : `<span class="pill vis" title="Only you (and administrators) can configure this">private</span>`;
  };
  // workerMenu is the row's actions, behind the ⋯ menu every other table in the
  // console puts them behind (ADR-0163). Drawn on the row they were up to seven buttons
  // wide — a wall of identical blue that made every worker look alike, pushed the two
  // that matter (Test, Delete) to the far edge, and grew the table past the width of its
  // card on a laptop. In the menu they cost no width and can be grouped by what they
  // are: what this Worker Type can do, who may configure it, and the two that change or
  // remove it.
  const workerMenu = (c) => {
    const sc = workerScope(c);
    const items = [];
    // Kind-specific first: these are the reasons an operator came to this row rather
    // than to any other, and they exist on no other kind.
    if (c.kind === "clio") items.push({ label: "Provision access…", icon: "🔑", act: "provision" });
    if (c.kind === "clio" || c.kind === "jira" || c.kind === "googlesheets" || c.kind === "discord" || c.kind === "mail") items.push({ label: "Events…", icon: "⇄", act: "subs" });
    // A CloudEvents endpoint is subscribed to the event feed, which is administrator
    // configuration: the panel lists what the worker is sent and how delivery stands.
    // The feed carries the engine's facts too, so it stays when the service catalogue
    // is switched off (ADR-0435 §6).
    if (c.kind === "cloudevents" && mayUse("admin")) items.push({ label: "Feed…", icon: "⇉", act: "feed" });
    // Every Worker Type the check covers: mail connects and authenticates (or sends a
    // test message), a SQL worker dials its connection string. workerShape is the one
    // place that knows, so the menu does not go stale the next type that gains one.
    if (workerShape(c.kind, c.provider).test) items.push({ label: "Test…", icon: "✔", act: "test" });
    if (items.length && (sc.editor || sc.owner)) items.push({ sep: true });
    if (sc.editor) items.push({ label: "Edit…", icon: "✎", act: "edit" });
    if (sc.owner) items.push({ label: "Share…", icon: "👤", act: "share" });
    if (sc.editor) {
      items.push({
        label: c.enabled ? "Disable" : "Enable",
        icon: c.enabled ? "⊘" : "▶",
        act: "toggle",
      });
    }
    if (sc.owner) items.push({ sep: true }, { label: "Delete…", icon: "🗑", act: "delete", danger: true });
    return items;
  };
  // What this worker actually points at, in one line. A native mail provider (Gmail,
  // Microsoft Graph) dials no endpoint at all — it authenticates as the sender — so the
  // line names the provider where the endpoint would be, rather than opening with the
  // stray separator of an empty one.
  const workerTarget = (c) => {
    const where = c.endpoint || (c.kind === "mail" && c.provider ? c.provider : "");
    const cred = c.credentialsRef ? `token: <code>${esc(c.credentialsRef)}</code>` : "no token";
    return where ? `${esc(where)} · ${cred}` : cred;
  };
  // The Worker cell's text is what the table's column filter searches (table.js), and
  // the usage list it used to spell out was most of that text — typing a process name
  // found the workers it runs through. Collapsed to a count, that text is gone from the
  // cell, so the cell states it: the same words, off the same records, where only the
  // filter reads them.
  const workerFilterText = (c) => [
    c.name, c.kind, c.provider, c.endpoint, c.credentialsRef,
    ...(c.usedBy || []).map((u) => `${u.name || u.processId} v${u.version}`),
  ].filter(Boolean).join(" ");
  const statusCell = (c) => `<td class="conn-status-col">${!c.enabled
      ? '<span class="pill warn"><span class="dot"></span>disabled</span>'
      : c.problem
        // Stored and enabled, but the runtime could not build its client — so its
        // tasks park. Saying it here is the difference between finding out now and
        // finding out from an incident that claims the worker does not exist
        // (ADR-0155).
        ? `<span class="pill err"><span class="dot"></span>not usable</span>
           <div class="conn-problem" title="${esc(c.problem)}">${esc(c.problem)}</div>`
        : '<span class="pill ok"><span class="dot"></span>enabled</span>'}</td>`;
  const managedRow = (c) => workerScope(c).configurable
    ? `<tr data-id="${esc(c.id)}">
      <td data-filter="${esc(workerFilterText(c))}"><span class="chip">${esc(c.name)}</span>
        <span class="muted" style="font-size:12px; margin-left:6px">${esc(c.kind)}</span>
        ${ownershipPill(c)}
        <div class="muted" style="font-size:12px; margin-top:3px">${workerTarget(c)}</div>
        ${workerUsageHTML(c.usedBy)}
        <div class="conn-share" id="share-${esc(c.id)}" hidden></div></td>
      ${statusCell(c)}
      <td class="row-actions">${dropdown("⋯", "icon-btn", workerMenu(c))}</td></tr>`
    : `<tr data-id="${esc(c.id)}" class="conn-foreign">
      <td data-filter="${esc(workerFilterText(c))}"><span class="chip">${esc(c.name)}</span>
        <span class="muted" style="font-size:12px; margin-left:6px">${esc(c.kind)}</span>
        ${ownershipPill(c)}
        <div class="muted" style="font-size:12px; margin-top:3px">Configured by somebody else.
        A model can still reference it by name — what it connects to is theirs to see.</div></td>
      ${statusCell(c)}
      <td class="row-actions"></td></tr>`;
  // Both this card and the catalog above it fold away, each remembered on its own
  // (sectionState). New worker stays beside the heading because it unfolds the section
  // the form opens in.
  const managedCard = `
    <div class="card" style="padding:0; margin-top:18px">
      <div class="between" style="padding:16px 18px 12px">
        ${sectionHead("workers-configured", "Configured workers", trPlural("workers.configured.count", workers.length))}
        <button class="btn" id="new-worker" title="Configure a new worker">New worker</button>
      </div>
      ${sectionBody("workers-configured")}
      <p class="muted" style="padding:0 18px; margin:0 0 12px">A configured worker binds a
      <b>Worker Type</b> to one concrete endpoint and identity, and a task references it by name
      (ADR-0036/0041/0050). The endpoint is stored; the token is a <b>reference</b> resolved from
      ${mayUse("admin") ? `<a href="#/console/secrets">the vault</a>` : "the vault"} (or
      <code>ATLAS_CONNECTOR_&lt;REF&gt;_TOKEN</code>) at runtime — never stored here, and never
      in a process model.</p>
      <div id="worker-form-slot" style="padding:0 18px"></div>
      <table data-dt-key="connectors">
        <thead><tr><th>Worker</th><th class="conn-status-col">Status</th><th></th></tr></thead>
        <tbody id="worker-rows">${workers.map(managedRow).join("")
          || `<tr><td colspan="3" class="muted" style="padding:14px 18px">None configured. Business rule tasks marked <i>External (temis worker)</i> resolve by name to these.</td></tr>`}</tbody>
      </table>
      </div>
    </div>`;

  // The Active-Directory mockup switch (ADR-0181). It sits with the workers
  // because that is where an operator goes to decide what an integration talks to —
  // and because a worker that simulates every write looks, from everywhere else in
  // Atlas, exactly like one that works.
  let adMock = null;
  try {
    adMock = await api("GET", "/api/v1/settings/ad-mock");
  } catch (e) {
    adMock = null; // an older server, or unreachable: leave the card out entirely
  }
  const adMockCard = !adMock ? "" : `
    <div class="card" style="margin-top:18px">
      <div class="between"><h2>Active Directory</h2>
        <span class="pill ${adMock.enabled ? "warn" : "ok"}"><span class="dot"></span>${
          adMock.enabled ? "mockup" : "real directory"}</span></div>
      <p class="muted" style="margin:6px 0 12px">In <b>mockup mode</b> the AD worker performs every
      operation against a directory in its own memory: no domain controller is touched, and nothing
      in a model changes. It still refuses what Active Directory refuses — creating the same account
      twice, a password over an unencrypted connection, an account that is not there. Switching
      restarts the worker; atlas keeps running.</p>
      <label style="display:flex; align-items:center; gap:10px; margin-bottom:10px">
        <input type="checkbox" id="admock-on" ${adMock.enabled ? "checked" : ""}>
        <span>Serve Active Directory tasks against a mockup</span>
      </label>
      <div style="margin-bottom:10px">
        <div class="muted" style="font-size:13px; margin-bottom:6px">Starting entries (optional) — the
        accounts and groups a process expects to find. A joiner creates its own account and needs none;
        a leaver has nothing to disable in an empty directory. Atlas keeps this and hands it to the
        worker, so there is no file path to type and nothing to place on the worker's host.
        This is where every forest <i>starts</i> and is never written back: what a mockup run has
        actually put in one is under <a href="#/operations/ad-mock">Operations &rsaquo; Diagnostics &rsaquo; Mock directory</a>.</div>
        <div class="between" style="gap:10px; flex-wrap:wrap">
          <span id="admock-seed-state" data-seed-name="${esc(adMock.seedName || "")}" style="font-size:13px">${
            adMock.hasSeed
              ? `<b>${esc(adMock.seedName || "Starting entries")}</b> — ${
                  adMock.seedEntries || "?"} entries, ${esc((adMock.seedFormat || "ldif").toUpperCase())}`
              : `<span class="muted">No starting entries — the mockup begins with an empty directory.</span>`}</span>
          <span style="white-space:nowrap">
            <input type="file" id="admock-seed-file" accept=".ldif,.dsml,.xml,text/plain" style="display:none">
            <button class="btn ghost" id="admock-seed-pick" title="Read an LDIF or DSML file from this computer">Choose a file…</button>
            <button class="btn ghost" id="admock-seed-edit" title="Paste or edit the entries directly">Paste or edit</button>
            <button class="btn ghost" id="admock-seed-example" title="A small directory to try a leaver against">Example</button>
            <button class="btn ghost danger" id="admock-seed-clear" title="Start from an empty directory">Remove</button>
          </span>
        </div>
        <textarea id="admock-seed" rows="9" spellcheck="false" style="display:none; width:100%; margin-top:8px;
                  font-family:ui-monospace,SFMono-Regular,Menlo,monospace; font-size:12px">${esc(adMock.seed || "")}</textarea>
      </div>
      <div class="between">
        <button class="btn" id="admock-save">Save</button>
        <span class="muted" id="admock-note" style="font-size:13px">${
          adMock.configured
            ? "Decided here."
            : "Not decided here yet — whatever the server was started with (ATLAS_AD_MOCK) applies."}</span>
      </div>
    </div>`;

  // The database mockup switch (ADR-0221). It sits beside the AD one
  // because it answers the same question for the other kind of system nobody can
  // safely try a half-finished process against — and because a worker answering from
  // a seed looks, from everywhere else in Atlas, exactly like one talking to a
  // database.
  let sqlMock = null;
  try {
    sqlMock = await api("GET", "/api/v1/settings/sql-mock");
  } catch (e) {
    sqlMock = null; // an older server, or unreachable: leave the card out entirely
  }
  const sqlMockCard = !sqlMock ? "" : `
    <div class="card" style="margin-top:18px">
      <div class="between"><h2>Databases</h2>
        <span class="pill ${sqlMock.enabled ? "warn" : "ok"}"><span class="dot"></span>${
          sqlMock.enabled ? "mockup" : "real databases"}</span></div>
      <p class="muted" style="margin:6px 0 12px">In <b>mockup mode</b> every SQL Server, MariaDB and
      PostgreSQL worker answers statements from prepared answers in its own memory: no database is
      touched, no connection string is needed, and nothing in a model changes. One switch covers all
      three — simulating one product while really writing to another looks like a full mockup run,
      which is the one thing it must never look like. Switching restarts the workers; atlas keeps
      running.</p>
      <label style="display:flex; align-items:center; gap:10px; margin-bottom:10px">
        <input type="checkbox" id="sqlmock-on" ${sqlMock.enabled ? "checked" : ""}>
        <span>Answer database tasks from a mockup</span>
      </label>
      <div style="margin-bottom:10px">
        <div class="muted" style="font-size:13px; margin-bottom:6px">Prepared answers — what each
        statement returns. A statement with no answer here <b>fails</b> and names itself and the values
        it was given, so you can paste them straight in; it never comes back as an empty result,
        because "no rows" is a real business answer and a mockup that invents one would hand your
        process a fact. An answer may also carry an <code>error</code>, which is how you try the case
        a real database hands you sooner or later.</div>
        <div class="between" style="gap:10px; flex-wrap:wrap">
          <span id="sqlmock-seed-state" data-seed-name="${esc(sqlMock.seedName || "")}" style="font-size:13px">${
            sqlMock.hasSeed
              ? `<b>${esc(sqlMock.seedName || "Prepared answers")}</b> — ${
                  sqlMock.seedAnswers ? `${sqlMock.seedAnswers} answer${sqlMock.seedAnswers === 1 ? "" : "s"}` : "? answers"}`
              : `<span class="muted">No prepared answers — every statement will fail, naming itself.</span>`}</span>
          <span style="white-space:nowrap">
            <input type="file" id="sqlmock-seed-file" accept=".json,application/json,text/plain" style="display:none">
            <button class="btn ghost" id="sqlmock-seed-pick" title="Read a seed file from this computer">Choose a file…</button>
            <button class="btn ghost" id="sqlmock-seed-edit" title="Paste or edit the answers directly">Paste or edit</button>
            <button class="btn ghost" id="sqlmock-seed-example" title="A small seed to try a lookup and an update against">Example</button>
            <button class="btn ghost danger" id="sqlmock-seed-clear" title="Start from a mockup with no answers">Remove</button>
          </span>
        </div>
        <textarea id="sqlmock-seed" rows="12" spellcheck="false" style="display:none; width:100%; margin-top:8px;
                  font-family:ui-monospace,SFMono-Regular,Menlo,monospace; font-size:12px">${esc(sqlMock.seed || "")}</textarea>
      </div>
      <div class="between">
        <button class="btn" id="sqlmock-save">Save</button>
        <span class="muted" id="sqlmock-note" style="font-size:13px">${
          sqlMock.configured
            ? "Decided here."
            : "Not decided here yet — whatever the server was started with (ATLAS_MSSQL_MOCK and friends) applies."}</span>
      </div>
    </div>`;

  if (superseded(gen)) return; // navigated away while the workers loaded
  view.innerHTML = `
    <div class="card" style="padding:0">
      <div class="between" style="padding:16px 18px 0"><h1 style="margin:0">Workers</h1></div>
      <div style="padding:12px 18px">
        ${sectionHead("workers-catalog", "Worker catalog", trPlural("workers.catalog.count", WORKER_TYPES.length))}
      </div>
      ${sectionBody("workers-catalog")}
      <p class="muted" style="padding:0 18px; margin:0 0 12px">The Worker Types available to
      this atlas instance. A <b>Worker Type</b> is a capability; a configured worker below binds
      that capability to one concrete target and identity, org-wide and shared across every
      process.</p>
      <table data-dt-key="worker-types">
        <thead><tr><th>${esc(tr("workers.catalog.th.type"))}</th><th style="text-align:right">${esc(tr("workers.catalog.th.status"))}</th></tr></thead>
        <tbody>${WORKER_TYPES.map(workerTypeRow).join("")}</tbody>
      </table>
      </div>
    </div>
    ${managedCard}
    ${adMockCard}
    ${sqlMockCard}`;
  wireSections(view);
  wireWorkerManagement(workers);
  wireADMock();
  wireSQLMock();
  // Editing, enabling or deleting a worker re-renders this page without going through
  // route(), whose enhanceViewTables would otherwise be the only one to give the new
  // tables their sorting and filter row back.
  enhanceViewTables();
}

// viewConsoleSecrets is Console › Administration › Secrets: the encrypted vault
// (ADR-0069), credentials sealed at rest that a reference resolves to.
//
// It was the last card of the Workers page, on the grounds that a worker's token
// reference and the secret it names are one setting entered in two places. Three
// things outgrew that. The vault is the administrator's alone while the Workers page
// is everybody's, so everybody else who opened it met a card saying they may not use
// it. Workers are no longer its only readers: a content source names a vault
// secret (ADR-0491), and the client secret of Microsoft account linking is kept in it
// (Console › Administration › Security). And the handbook has sent people to
// "Console → Secrets" all along, a route that did not exist and landed them on the
// dashboard. What still ties a secret to its workers travels with the page: each row
// says which workers use it, and the form says what shape their value has to have.
async function viewConsoleSecrets() {
  const gen = navGen;
  // The workers are read only for what the list says about each secret; a caller who
  // may not read them still gets the vault.
  let workers = [];
  try { workers = (await api("GET", "/api/v1/connectors")) || []; } catch { /* leave empty */ }
  // Every op is admin-gated and the vault may be unconfigured (no master key), so
  // distinguish those states from a populated list.
  let secrets = [];
  let secretsState = "ok"; // "ok" | "denied" | "unconfigured"
  try {
    secrets = (await api("GET", "/api/v1/secrets")) || [];
  } catch (e) {
    secretsState = /admin/i.test(e.message) ? "denied" : "unconfigured";
  }
  // A secret's value is write-only, so the one thing the list can still say about it
  // is what it is *for* — which worker resolves this reference, and therefore what
  // shape the value has to have. Without that a rotation is done blind (ADR-0155).
  // The key line names the *vault master key* — ADR-0069's keyId, a fingerprint of the
  // one active key that seals every secret — not a per-secret key. The same value on
  // every row is therefore the healthy state; a row that differs was sealed under a key
  // that has since been rotated and no longer opens, which is why the line is shown.
  const secretRow = (c) => {
    const users = (workers || []).filter((k) => k.credentialsRef === c.name);
    const usedBy = users.length
      ? users.map((k) => `<span class="chip">${esc(k.name)}</span> <span class="muted">${esc(k.kind)}${k.provider ? " · " + esc(k.provider) : ""}</span>`).join(", ")
      : `<span class="muted">not referenced by any worker</span>`;
    return `<tr data-name="${esc(c.name)}">
      <td><span class="chip">${esc(c.name)}</span>
        <div class="muted" style="font-size:12px; margin-top:3px">used by ${usedBy}</div>
        <div class="muted" style="font-size:12px; margin-top:3px" title="Fingerprint of the vault master key this secret is sealed under. One key seals them all, so it reads the same on every secret until the key is rotated.">sealed under vault key <code>${esc(c.keyId)}</code> · updated ${esc(fmtTime(c.updatedAt))}</div></td>
      <td style="text-align:right; white-space:nowrap">
        <button class="btn ghost" data-sact="set" title="Set or rotate this secret’s value">Set value</button>
        <button class="btn ghost danger" data-sact="delete" title="Delete this secret from the vault">Delete</button>
      </td></tr>`;
  };
  const secretsCard = secretsState === "denied"
    ? `<div class="card"><h1>Secrets</h1><p class="muted">Managing secrets requires the admin role.</p></div>`
    : secretsState === "unconfigured"
    ? `<div class="card"><h1>Secrets</h1><p class="muted">The encrypted
        secret vault is not configured. Start the server with <code>ATLAS_VAULT_KEY</code> (a
        32-byte key, base64 or hex) or <code>ATLAS_VAULT_KEY_FILE</code> to store worker
        credentials here, encrypted at rest (ADR-0069).</p></div>`
    : `<div class="card" style="padding:0">
        <div class="between" style="padding:16px 18px 0">
          <h1 style="margin:0">Secrets</h1><button class="btn" id="new-secret" title="Store a new secret in the encrypted vault">New secret</button>
        </div>
        <p class="muted" style="padding:0 18px; margin:6px 0 12px">Credentials a worker's
        <b>token reference</b> resolves to, sealed at rest with AES-256-GCM (ADR-0069). The value
        is <b>never</b> shown after it is set — only its name and metadata. A reference resolves
        from the vault first, then <code>ATLAS_CONNECTOR_&lt;REF&gt;_TOKEN</code>.</p>
        <div id="secret-form-slot" style="padding:0 18px"></div>
        <table data-dt-key="secrets">
          <thead><tr><th>Secret</th><th></th></tr></thead>
          <tbody id="secret-rows">${secrets.map(secretRow).join("")
            || `<tr><td colspan="2" class="muted" style="padding:14px 18px">None stored. Add one, then point a worker's token reference at its name.</td></tr>`}</tbody>
        </table>
      </div>`;

  if (superseded(gen)) return; // navigated away while the vault loaded
  view.innerHTML = secretsCard;
  wireSecretsManagement(secrets, secretsState, workers);
  // Saving, rotating or deleting a secret re-renders this page without going through
  // route(), so the new table asks for its sorting and filter row itself.
  enhanceViewTables();
}

async function viewConsoleOrg() {
  const gen = navGen;

  // Load the user roster. A 403 means a signed-in non-admin — show a notice
  // rather than an error card.
  let users = null;
  let denied = false;
  try {
    users = await api("GET", "/api/v1/users");
  } catch (e) {
    denied = /admin/i.test(e.message);
    // If a newer navigation superseded us, swallow the error rather than let it
    // reach route()'s catch, which would render an error card over the new view.
    if (!denied) { if (superseded(gen)) return; throw e; }
  }

  const me = AUTH.user;

  // Presence (ADR-0228). The Status column says whether the account
  // may be used; this one says whether anybody is using it this minute. It is shown
  // only when login is enforced — with enforcement off there are no sessions, so
  // every row would read "offline" and mean nothing by it.
  const showPresence = AUTH.enabled;
  const ago = (unix) => {
    if (!unix) return "unknown";
    const secs = Math.max(0, Math.round(Date.now() / 1000 - unix));
    if (secs < 60) return "a moment ago";
    if (secs < 3600) return `${Math.round(secs / 60)} min ago`;
    if (secs < 86400) return `${Math.round(secs / 3600)} h ago`;
    return fmtTime(unix);
  };
  // Three states, and the title says what each one is actually claiming — including
  // the one that is easy to over-read: a session whose browser stopped reporting is
  // offline, not signed in, even though the session itself has not expired yet.
  const presencePill = (p) => {
    const state = (p && p.state) || "offline";
    if (state === "online") {
      return `<span class="pill ok" title="Signed in and using atlas — last action ${esc(ago(p.lastActiveAt))}"><span class="dot"></span>online</span>`;
    }
    if (state === "idle") {
      return `<span class="pill warn" title="Signed in, but nothing done since ${esc(ago(p.lastActiveAt))}"><span class="dot"></span>idle</span>`;
    }
    const closed = p && p.sessions
      ? `Last signed in, but the browser stopped reporting ${ago(p.lastSeenAt)}`
      : "Not signed in";
    return `<span class="pill off" title="${esc(closed)}"><span class="dot"></span>offline</span>`;
  };

  // The day each account last signed in (ADR-0477).
  // Presence is this minute and a restart forgets it; this is what tells an account
  // somebody still uses from one nobody has opened since spring. The server keeps a
  // UTC calendar day and nothing finer, so its age is counted against today's UTC day
  // as well — that makes "today" and "3 days ago" right for every reader, whichever
  // time zone they chose. Shown with the same condition as presence: with login not
  // enforced, nobody signs in and every row would say so.
  const showLastLogin = AUTH.enabled;
  const lastLoginCell = (u) => {
    const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(u.lastLoginDate || "");
    if (!m) {
      return `<td class="muted" data-sort="" title="No login recorded for this account. Logins are recorded from this release on, and an account used only through an API token or an AI client never signs in here.">—</td>`;
    }
    const day = Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
    const now = new Date();
    const age = Math.round((Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate()) - day) / 86400000);
    const when = age <= 0 ? "today" : age === 1 ? "yesterday" : `${age} days ago`;
    const date = fmtDate(day, { timeZone: "UTC" });
    return `<td class="nowrap" data-sort="${esc(u.lastLoginDate)}" title="Last signed in on ${esc(date)} (a UTC calendar day — Atlas keeps the day, not the time)">${esc(when)}
        <div class="muted" style="font-size:12px">${esc(date)}</div></td>`;
  };

  const roleChips = (roles) => (roles || []).map((r) => `<span class="chip">${esc(r)}</span>`).join(" ");
  const statusPill = (u) => u.disabled
    ? `<span class="pill warn"><span class="dot"></span>disabled</span>`
    : u.awaitingActivation
      ? `<span class="pill" title="Nobody can sign in as this account until its owner sets a password through the link they were sent"><span class="dot"></span>awaiting activation</span>`
      : `<span class="pill ok"><span class="dot"></span>active</span>`;
  // A face in the roster, and only for the accounts that have one. The record says
  // so (avatarSource), which is why it is on the projection at all: a row per
  // account that mostly 404s would be a request per row for nothing.
  const userFace = (u) => (u.avatarSource
    ? `<img src="/api/v1/users/${encodeURIComponent(u.id)}/avatar" alt=""
         style="width:22px; height:22px; border-radius:50%; object-fit:cover; vertical-align:middle; margin-right:6px">`
    : "");
  // Edit stays a button on the row; the other actions are in its ⋯ menu, as on the
  // Console's other lists (td.row-actions, ADR-0163). Four buttons side by side were
  // 342px of the table's minimum width, which then no longer fitted the content column:
  // the card scrolled it, Delete was cut off at the card's edge, and the roles beside
  // them were squeezed to one per line.
  // A password is set by its owner (ADR-0526): the menu
  // sends them a link, or hands it to the administrator to pass on — and offers
  // neither for an account that signs in through an identity provider.
  const localAccount = (u) => !u.source || u.source === "local";
  const userMenu = (u) => [
    ...(localAccount(u) && !u.disabled && u.email ? [{ label: "Send password link…", icon: "✉", act: "pwsend" }] : []),
    ...(localAccount(u) && !u.disabled ? [{ label: "Copy password link…", icon: "🔑", act: "pwlink" }] : []),
    // For a password somebody else knows. Not offered on your own account, which
    // changes its password under the account menu, nor on one with none to revoke.
    ...(localAccount(u) && !u.disabled && !u.awaitingActivation && !(me && u.id === me.id)
      ? [{ label: "Revoke password…", icon: "⛔", act: "pwrevoke", danger: true }] : []),
    { label: u.disabled ? "Enable account" : "Disable account", icon: u.disabled ? "▶" : "⊘", act: "toggle" },
    { sep: true },
    { label: "Delete…", icon: "🗑", act: "delete", danger: true },
  ];
  const userRow = (u) => `<tr data-id="${esc(u.id)}">
      <td>${userFace(u)}<span class="chip">${esc(u.username)}</span>${
        me && u.id === me.id ? ' <span class="muted" style="font-size:12px">(you)</span>' : ""}
        <div class="muted" style="font-size:12px; margin-top:4px"><code>${esc(u.id)}</code></div></td>
      <td>${esc(u.displayName || "—")}${u.email ? `<div class="muted" style="font-size:12px">${esc(u.email)}</div>` : ""}</td>
      <td>${roleChips(u.roles)}</td>
      <td>${statusPill(u)}</td>
      ${showLastLogin ? lastLoginCell(u) : ""}
      ${showPresence ? `<td class="presence-cell">${presencePill(u.presence)}</td>` : ""}
      <td class="row-actions"><button class="btn ghost" data-act="edit" title="Edit this user’s details and roles">Edit</button>${
        dropdown("⋯", "icon-btn", userMenu(u))}</td></tr>`;

  const usersCard = denied
    ? `<div class="card"><h2>Users</h2><p class="muted">Managing users requires the admin role.</p></div>`
    : `<div class="card" style="padding:0">
        <div class="between" style="padding:16px 18px 0">
          <h2>Users</h2><button class="btn" id="new-user" title="Create a new user account">New user</button>
        </div>
        <p class="muted" style="padding:0 18px; margin:6px 0 12px">${AUTH.enabled
          ? "Login is enforced for this instance."
          : "Login is <b>not</b> enforced — start the server with <code>--auth</code> to require these accounts."}
          Every route names the role that reaches it: <span class="chip">admin</span> for this page and the
          rest of the instance's configuration, <span class="chip">modeler</span> to deploy and to author,
          <span class="chip">operator</span> to run what is deployed, <span class="chip">user</span> for a
          person's own task list, <span class="chip">productmanager</span> to maintain the shop's
          catalogues without administering the instance, <span class="chip">feedreader</span> to read
          the event feed a CMDB or a billing system follows — what an <code>events</code> API token
          carries, and nothing more.${showPresence ? ` <b>Presence</b> is who is signed in this minute, and only
          administrators see it: <b>online</b> means somebody did something in the last five minutes,
          <b>idle</b> that a session is open but untouched, <b>offline</b> that no browser is reporting.
          It is read from the live sessions and never stored — a restart shows nobody.` : ""}${showLastLogin ? ` <b>Last login</b>
          is the day an account last signed in, kept per account so that an account nobody uses any more
          stands out. It is a calendar day (UTC) and nothing finer: it says whether an account is in use, not
          when anybody starts work — the audit log has the exact time of every login.` : ""}</p>
        <div id="user-form-slot" style="padding:0 18px"></div>
        <table data-dt-key="users">
          <thead><tr><th>User</th><th>Name</th><th>Roles</th><th>Status</th>${
            showLastLogin ? "<th>Last login</th>" : ""}${
            showPresence ? "<th>Presence</th>" : ""}<th></th></tr></thead>
          <tbody id="user-rows">${(users || []).map(userRow).join("")
            || `<tr><td colspan="${5 + (showLastLogin ? 1 : 0) + (showPresence ? 1 : 0)}" class="muted" style="padding:14px 18px">No users yet.</td></tr>`}</tbody>
        </table>
      </div>`;

  // Groups (ADR-0180): a named set of users a project can be
  // shared with at once. Admin-gated like users, so only load when not denied.
  let groups = [];
  if (!denied) {
    try { groups = (await api("GET", "/api/v1/groups")) || []; } catch { /* leave empty */ }
  }
  const usersById = new Map((users || []).map((u) => [u.id, u]));
  const memberName = (id) => { const u = usersById.get(id); return u ? (u.displayName || u.username) : id; };
  const groupRow = (g) => {
    const memberIds = new Set(g.members || []);
    const chips = (g.members || []).length
      ? (g.members || []).map((uid) => `<span class="chip">${esc(memberName(uid))}<button type="button" class="chip-x" data-gact="rmmember" data-gid="${esc(g.id)}" data-uid="${esc(uid)}" title="Remove from group">✕</button></span>`).join(" ")
      : `<span class="muted" style="font-size:12px">No members yet.</span>`;
    const eligible = (users || []).filter((u) => !memberIds.has(u.id));
    const addCtl = eligible.length
      ? `<span class="add-row" style="display:inline-flex; gap:6px; margin-top:8px">
           <select class="field" data-add-for="${esc(g.id)}" style="margin:0">
             ${eligible.map((u) => `<option value="${esc(u.id)}">${esc(u.displayName || u.username)}</option>`).join("")}
           </select>
           <button type="button" class="btn ghost" data-gact="addmember" data-gid="${esc(g.id)}">Add</button>
         </span>`
      : `<div class="muted" style="font-size:12px; margin-top:8px">Every user is a member.</div>`;
    return `<tr data-id="${esc(g.id)}">
      <td><span class="chip">${esc(g.name)}</span>
        <div class="muted" style="font-size:12px; margin-top:4px"><code>${esc(g.id)}</code></div>
        <div style="margin-top:6px">${chips}</div>
        ${addCtl}</td>
      <td style="text-align:right; white-space:nowrap; vertical-align:top">
        <button class="btn ghost" data-gact="rename" title="Rename this group">Rename</button>
        <button class="btn ghost danger" data-gact="delete" title="Delete this group">Delete</button>
      </td></tr>`;
  };
  const groupsCard = denied ? "" : `
    <div class="card" style="padding:0; margin-top:18px">
      <div class="between" style="padding:16px 18px 0">
        <h2>Groups</h2><button class="btn" id="new-group" title="Create a new group">New group</button>
      </div>
      <p class="muted" style="padding:0 18px; margin:6px 0 12px">A named set of users. Share a project
      with a group and every member gets that role (ADR-0180). A membership change
      applies from that member's next request — they do not have to sign out and in.</p>
      <table data-dt-key="groups">
        <thead><tr><th>Group</th><th></th></tr></thead>
        <tbody id="group-rows">${groups.map(groupRow).join("")
          || `<tr><td colspan="2" class="muted" style="padding:14px 18px">No groups yet.</td></tr>`}</tbody>
      </table>
    </div>`;

  // Single sign-on: which provider (if any) this instance offers, and what its
  // claims are allowed to decide here. Admin-gated like the roster, so it is only
  // loaded when the roster was not denied.
  let provider = null;
  let mapping = null;
  if (!denied) {
    try { provider = ((await api("GET", "/api/v1/auth/providers")) || [])[0] || null; } catch { /* none */ }
    if (provider) {
      try { mapping = await api("GET", "/api/v1/settings/oidc-mapping"); } catch { mapping = null; }
    }
  }

  if (superseded(gen)) return; // navigated away while the roster loaded
  view.innerHTML = `
    <div class="card">
      <h1>Organization</h1>
      <p class="muted">${AUTH.enabled
        ? `Signed in as <b>${esc((me && me.username) || "")}</b>. This instance has multi-user access enabled.`
        : "Single-user mode: the API and UI are open. Enable login with <code>--auth</code> to enforce the accounts below."}</p>
    </div>
    ${usersCard}
    ${groupsCard}
    ${denied ? "" : ssoCard(provider, mapping, groups)}
    ${appearanceCard()}`;

  // Appearance is wired before the (admin-gated) user handlers so it works even when
  // the user roster is denied to a non-admin.
  wireAppearance();
  wireSSO(groups);

  if (denied) return;
  wireOrgPresence(showPresence, presencePill);
  const reload = () => viewConsoleOrg();
  const slot = document.getElementById("user-form-slot");
  document.getElementById("new-user").addEventListener("click", () => {
    if (slot.dataset.mode === "new") { slot.innerHTML = ""; slot.dataset.mode = ""; return; }
    slot.dataset.mode = "new";
    slot.innerHTML = userForm(null);
    slot.querySelector(".user-form").addEventListener("submit", (e) => {
      e.preventDefault();
      createUser(new FormData(e.target), reload);
    });
  });
  document.getElementById("user-rows").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-act]");
    if (!btn) return;
    const u = (users || []).find((x) => x.id === btn.closest("tr").dataset.id);
    if (!u) return;
    switch (btn.dataset.act) {
      case "edit":
        slot.dataset.mode = "edit";
        slot.innerHTML = userForm(u, users);
        slot.querySelector(".user-form").addEventListener("submit", (ev) => {
          ev.preventDefault();
          saveUser(u.id, new FormData(ev.target), reload, u);
        });
        wireAvatarField(slot, reload);
        slot.scrollIntoView({ block: "nearest" });
        break;
      case "pwsend": sendPasswordLink(u); break;
      case "pwlink": copyPasswordLink(u); break;
      case "pwrevoke": revokePassword(u, reload); break;
      case "toggle": toggleUserDisabled(u, reload); break;
      case "delete": deleteUser(u, reload); break;
    }
  });

  document.getElementById("new-group").addEventListener("click", () => createGroup(reload));
  document.getElementById("group-rows").addEventListener("click", (e) => {
    const btn = e.target.closest("button[data-gact]");
    if (!btn) return;
    const row = btn.closest("tr");
    const g = (groups || []).find((x) => x.id === (row && row.dataset.id));
    switch (btn.dataset.gact) {
      case "rename": if (g) renameGroup(g, reload); break;
      case "delete": if (g) deleteGroup(g, reload); break;
      case "addmember": {
        const sel = row.querySelector(`select[data-add-for="${btn.dataset.gid}"]`);
        if (sel) addGroupMember(btn.dataset.gid, sel.value, reload);
        break;
      }
      case "rmmember": removeGroupMember(btn.dataset.gid, btn.dataset.uid, reload); break;
    }
  });
}

// Presence goes stale while the page sits open, so it repaints itself. The cells
// only — never the page — because an administrator half-way through a user form
// should not have it wiped from under them every half minute (ADR-0228).
//
// Half the beacon's own interval, so a change is on screen inside a minute, and one
// tiny admin-only read either way.
const ORG_PRESENCE_INTERVAL = 30000;
let orgPresenceTimer = null;

function wireOrgPresence(showPresence, presencePill) {
  if (orgPresenceTimer) { clearInterval(orgPresenceTimer); orgPresenceTimer = null; }
  if (!showPresence) return;
  const stop = () => { clearInterval(orgPresenceTimer); orgPresenceTimer = null; };
  const paint = async () => {
    const rows = document.getElementById("user-rows");
    // The view was replaced by another one that sets no cleanup of its own; stop
    // rather than poll on behalf of a page nobody is looking at.
    if (!rows || !rows.isConnected) return stop();
    let live;
    try { live = await api("GET", "/api/v1/users/presence"); } catch { return; }
    const byId = new Map((live || []).map((p) => [p.userId, p]));
    for (const cell of rows.querySelectorAll("td.presence-cell")) {
      const row = cell.closest("tr");
      if (row) cell.innerHTML = presencePill(byId.get(row.dataset.id));
    }
  };
  orgPresenceTimer = setInterval(paint, ORG_PRESENCE_INTERVAL);
  window.__atlasCleanup = stop;
}

// ---------- Single sign-on (ADR-0210) ----------
//
// Two questions are answered here, and only these two: which claim in the
// provider's token to read, and what its values grant. Where the provider is —
// issuer, client id, secret — is start-up configuration and deliberately not
// editable from a browser.
//
// The switch is worth the sentence it carries: from the moment it is on, whoever
// administers the provider's groups administers this instance's roles, and a role
// granted by hand here is replaced at that person's next sign-in.

// SSO_ROLES is what a rule may grant. `user` is missing on purpose — everybody who
// can sign in at all holds it, so offering it as a grant would suggest it could be
// withheld.
//
// `productmanager` belongs here and its absence was a real gap rather than a
// cosmetic one. Where this mapping is on, it *owns* the roles: a role granted by
// hand in the form above is replaced at that person's next sign-in. So in an
// installation whose accounts come from the provider — which is the installation
// this mapping exists for — a role the form offers and this list does not is a role
// that cannot be held for longer than one login, however carefully it was granted.
const SSO_ROLES = ["admin", "modeler", "operator", "productmanager", "feedreader"];

function ssoRuleRow(rule, groups) {
  const roles = new Set(rule.roles || []);
  const inGroups = new Set(rule.groups || []);
  const box = (kind, value, label, on) => `<label class="field inline" style="margin:0 12px 4px 0">
      <input type="checkbox" data-sso="${kind}" value="${esc(value)}"${on ? " checked" : ""} />
      <span>${esc(label)}</span></label>`;
  return `<tr class="sso-rule">
      <td style="vertical-align:top"><input class="field" data-sso="value" style="margin:0"
        value="${esc(rule.value || "")}" placeholder="atlas-modeller" spellcheck="false"
        aria-label="Claim value" /></td>
      <td style="vertical-align:top">${SSO_ROLES.map((r) => box("role", r, r, roles.has(r))).join("")}</td>
      <td style="vertical-align:top">${groups.length
        ? groups.map((g) => box("group", g.id, g.name, inGroups.has(g.id))).join("")
        : `<span class="muted" style="font-size:12px">No groups yet.</span>`}</td>
      <td style="text-align:right; vertical-align:top">
        <button type="button" class="btn ghost danger" data-sso-act="remove"
          title="Delete this rule">Remove</button></td>
    </tr>`;
}

function ssoCard(provider, mapping, groups) {
  if (!provider) {
    return `
      <div class="card" style="margin-top:18px">
        <h2>Single sign-on</h2>
        <p class="muted" style="margin:6px 0 0">No identity provider is configured, so everybody signs in
        with a username and password. Start the server with <code>--oidc-issuer</code>,
        <code>--oidc-client-id</code> and <code>--oidc-client-secret</code> to offer one.</p>
      </div>`;
  }
  const m = mapping || { enabled: false, claim: "", rules: [] };
  const rules = m.rules || [];
  // The rules table is `no-enhance`: it is a grid of inputs rather than a list of data,
  // so its cells carry no text for the shared enhancer to sort or filter on — a filter
  // typed into it would hide every rule — and the order is the order they were written
  // in (ADR-0286).
  return `
    <div class="card" id="sso-card" style="margin-top:18px">
      <div class="between"><h2>Single sign-on</h2>
        <button type="button" class="btn" id="sso-save" title="Store this mapping">Save mapping</button></div>
      <p class="muted" style="margin:6px 0 14px">People can sign in with
      <b>${esc(provider.name || provider.id)}</b>. Below is what that provider's claims decide here.
      A rule matches one claim value exactly and grants what it names; somebody the provider says
      nothing about matches nothing and is granted nothing. Everybody who can sign in holds
      <span class="chip">user</span> either way.</p>
      <label class="field inline" style="margin:0 0 10px">
        <input type="checkbox" id="sso-enabled"${m.enabled ? " checked" : ""} />
        <span>Let the provider's claims decide roles and group membership</span>
      </label>
      <p class="muted" style="margin:0 0 14px; font-size:12px">While this is on, whoever administers the
      provider's groups administers this instance's roles: a role granted by hand is replaced at that
      person's next sign-in, and so is their membership of the groups named below. Groups no rule names
      are left alone.</p>
      <label class="field" style="max-width:420px">
        <span>Claim to read</span>
        <input type="text" id="sso-claim" value="${esc(m.claim || "")}" spellcheck="false"
          placeholder="groups" aria-label="Claim to read" />
      </label>
      <p class="muted" style="margin:6px 0 14px; font-size:12px">A claim name, or a dotted path for the
      providers that nest it — <code>groups</code>, <code>roles</code>,
      <code>realm_access.roles</code>.</p>
      <table class="no-enhance">
        <thead><tr><th style="width:26%">Claim value</th><th style="width:28%">Grants roles</th>
          <th>Adds to groups</th><th></th></tr></thead>
        <tbody id="sso-rules">${rules.map((r) => ssoRuleRow(r, groups)).join("")}</tbody>
      </table>
      <button type="button" class="btn ghost" id="sso-add" style="margin-top:12px"
        title="Add a rule">Add rule</button>
    </div>`;
}

function wireSSO(groups) {
  const card = document.getElementById("sso-card");
  if (!card) return;
  const rows = document.getElementById("sso-rules");
  card.addEventListener("click", async (e) => {
    if (e.target.closest("#sso-add")) {
      rows.insertAdjacentHTML("beforeend", ssoRuleRow({}, groups));
      return;
    }
    const rm = e.target.closest("button[data-sso-act='remove']");
    if (rm) { rm.closest("tr").remove(); return; }
    if (!e.target.closest("#sso-save")) return;
    const body = {
      enabled: document.getElementById("sso-enabled").checked,
      claim: document.getElementById("sso-claim").value.trim(),
      rules: [...rows.querySelectorAll("tr.sso-rule")].map((tr) => ({
        value: tr.querySelector("[data-sso='value']").value.trim(),
        roles: [...tr.querySelectorAll("[data-sso='role']:checked")].map((c) => c.value),
        groups: [...tr.querySelectorAll("[data-sso='group']:checked")].map((c) => c.value),
      })),
    };
    try {
      await api("PUT", "/api/v1/settings/oidc-mapping", body);
      toast(body.enabled ? "Sign-on mapping saved and in effect" : "Sign-on mapping saved (switched off)", "ok");
    } catch (err) {
      // The server refuses a mapping that could not do what it says, and its reason
      // names the rule — so show it rather than a generic failure.
      toast(err.message || "Couldn't save the mapping", "err");
    }
  });
}

// accentSwatchOn reports whether a brand preset reads as the selected one: it is the
// accent in force, and that accent is the organisation's own choice or the stock
// one — under a look that brings its own accent, no preset is selected until one is
// picked over it.
function accentSwatchOn(color) {
  return normalizeHex(color) === effectiveAccent() && (hasCustomAccent() || !currentLook());
}

// appearanceCard renders the "Appearance" panel in Organization: the ready-made
// looks (a whole palette, light and dark, in one step), a row of brand presets plus
// a custom colour picker that re-tints the whole UI to a company colour (theme.js).
// The choices are org-wide — persisted on the server and applied for every user of
// the instance; setting them needs the admin role when auth is on.
function appearanceCard() {
  const active = effectiveAccent();
  const swatch = (p) => {
    const on = accentSwatchOn(p.color);
    return `<button type="button" class="theme-swatch${on ? " active" : ""}" data-color="${esc(p.color)}"
        title="${esc(p.name)}" aria-pressed="${on}">
        <span class="theme-dot" style="background:${esc(p.color)}"></span>${esc(p.name)}</button>`;
  };
  const look = (l) => {
    const on = l.id === currentLook();
    const chips = l.swatch.map((c) => `<span style="background:${esc(c)}"></span>`).join("");
    return `<button type="button" class="theme-swatch look-swatch${on ? " active" : ""}" data-look="${esc(l.id)}"
        title="${esc(l.name)}" aria-pressed="${on}">
        <span class="look-chips" aria-hidden="true">${chips}</span>${esc(l.name)}</button>`;
  };
  const stock = { id: "", name: "Atlas", swatch: ["#f3f4f6", "#ffffff", "#0b5cff"] };
  return `
    <div class="card" style="margin-top:18px">
      <div class="between"><h2>Appearance</h2>
        <button type="button" class="btn ghost sm" id="theme-reset" title="Clear the look and the custom brand colour and restore the built-in console">Reset to default</button></div>
      <h3 style="margin:10px 0 0">Look</h3>
      <p class="muted" style="margin:6px 0 12px">Choose a ready-made look: a palette for the whole
      interface, in its light and its dark appearance. Each person still chooses light or dark for
      themselves — applied for everyone on this instance.</p>
      <div class="theme-swatches" id="theme-looks">${[stock, ...LOOKS].map(look).join("")}</div>
      <div class="between"><h3 style="margin:6px 0 0">Brand colour</h3>
        <button type="button" class="btn ghost sm" id="theme-accent-clear"${hasCustomAccent() ? "" : " hidden"} title="Drop the custom brand colour and use the accent of the chosen look">Use the look's colour</button></div>
      <p class="muted" style="margin:6px 0 14px">Tint the interface with your organisation's brand
      colour. The accent recolours buttons, links, the active navigation and highlights across every
      view, over the accent a look brings — applied for everyone on this instance.</p>
      <div class="theme-swatches" id="theme-presets">${PRESETS.map(swatch).join("")}</div>
      <div class="theme-custom">
        <label class="field inline" style="margin:0">
          <input type="color" id="theme-color" value="${esc(active)}" aria-label="Custom brand colour" />
          <span>Custom colour</span>
        </label>
        <input type="text" id="theme-hex" class="theme-hex" value="${esc(active)}"
          spellcheck="false" aria-label="Brand colour hex" />
        <span class="theme-preview">
          <button type="button" class="btn sm" tabindex="-1">Primary</button>
          <a href="#" onclick="return false" class="theme-link">Link</a>
          <span class="pill">Accent</span>
        </span>
      </div>

      <div class="logo-row">
        <div class="between"><h3 style="margin:0">Logo</h3>
          <button type="button" class="btn ghost sm" id="logo-remove"${hasLogoCached() ? "" : " hidden"} title="Remove the uploaded logo and restore the built-in mark">Remove logo</button></div>
        <p class="muted" style="margin:6px 0 12px">Replace the built-in mark with your organisation's logo —
        a PNG or SVG up to 512&nbsp;KiB, shown in the top bar, on the Console's landing page and on the
        login screen for everyone on this instance.</p>
        <div class="logo-controls">
          <span class="mark logo-sample${hasLogoCached() ? " has-logo" : ""}" aria-hidden="true">${
            hasLogoCached() ? `<img class="mark-img" alt="" src="${esc(LOGO_URL)}" />` : BUILTIN_MARK
          }</span>
          <label class="btn sm" style="cursor:pointer">
            Upload logo…
            <input type="file" id="logo-file" accept="image/png,image/svg+xml" hidden />
          </label>
        </div>
      </div>
    </div>`;
}

// wireAppearance connects the preset swatches, the colour picker and the hex box
// to theme.js. Picking a colour previews it instantly (a local root re-tint), then
// persists it org-wide on the server; a failed write (e.g. a non-admin) is surfaced
// and the preview reverts. Reset clears the org-wide override.
function wireAppearance() {
  const presets = document.getElementById("theme-presets");
  const picker = document.getElementById("theme-color");
  const hex = document.getElementById("theme-hex");
  const reset = document.getElementById("theme-reset");
  if (!presets || !picker || !hex || !reset) return;

  // reflectActive re-syncs the controls to the accent now in effect: the picker,
  // the hex text, and which preset (if any) reads as selected.
  const lookRow = document.getElementById("theme-looks");
  const accentClear = document.getElementById("theme-accent-clear");
  const reflectActive = () => {
    const active = effectiveAccent();
    picker.value = active;
    hex.value = active;
    presets.querySelectorAll(".theme-swatch").forEach((b) => {
      const on = accentSwatchOn(b.dataset.color);
      b.classList.toggle("active", on);
      b.setAttribute("aria-pressed", on ? "true" : "false");
    });
    if (lookRow) lookRow.querySelectorAll(".look-swatch").forEach((b) => {
      const on = b.dataset.look === currentLook();
      b.classList.toggle("active", on);
      b.setAttribute("aria-pressed", on ? "true" : "false");
    });
    if (accentClear) accentClear.hidden = !hasCustomAccent();
  };

  // preview re-tints the UI locally for immediate feedback (e.g. while dragging the
  // picker) without persisting — commit() is what saves.
  const preview = (color) => { const n = normalizeHex(color); if (n) applyAccent(n); };

  // commit persists the chosen colour org-wide, then reflects it; on failure it
  // reverts the preview and the controls to whatever is actually in effect.
  const commit = async (color) => {
    const norm = normalizeHex(color);
    if (!norm) { reflectActive(); applyCurrent(); return; }
    try {
      await setServerAccent(norm);
      reflectActive();
      toast("Theme updated for everyone", "ok");
    } catch (e) {
      applyCurrent();
      reflectActive();
      toast(e.message || "Couldn't save theme", "err");
    }
  };

  presets.addEventListener("click", (e) => {
    const btn = e.target.closest(".theme-swatch");
    if (btn) { preview(btn.dataset.color); commit(btn.dataset.color); }
  });
  // The native picker fires input continuously while dragging — preview live and
  // persist once, on change (drag end).
  picker.addEventListener("input", () => preview(picker.value));
  picker.addEventListener("change", () => commit(picker.value));
  // The hex box commits on Enter or blur, reverting the field if it doesn't parse.
  const commitHex = () => {
    if (normalizeHex(hex.value)) { preview(hex.value); commit(hex.value); }
    else { hex.value = effectiveAccent(); }
  };
  hex.addEventListener("keydown", (e) => { if (e.key === "Enter") { e.preventDefault(); commitHex(); } });
  hex.addEventListener("blur", commitHex);

  // A look is previewed and persisted like a colour: the root attribute first, the
  // server next, and whatever the cache holds again if the server refuses.
  if (lookRow) lookRow.addEventListener("click", async (e) => {
    const btn = e.target.closest(".look-swatch");
    if (!btn) return;
    applyLook(btn.dataset.look);
    try {
      await setServerLook(btn.dataset.look);
      reflectActive();
      toast("Look updated for everyone", "ok");
    } catch (err) {
      applyCurrent();
      reflectActive();
      toast(err.message || "Couldn't save the look", "err");
    }
  });

  if (accentClear) accentClear.addEventListener("click", async () => {
    try {
      await clearServerAccent();
      applyCurrent();
      reflectActive();
      toast("Brand colour cleared for everyone", "ok");
    } catch (err) {
      toast(err.message || "Couldn't clear the brand colour", "err");
    }
  });

  reset.addEventListener("click", async () => {
    try {
      await resetServerAccent();
      applyAccent(null);
      applyLook("");
      reflectActive();
      toast("Theme reset for everyone", "ok");
    } catch (e) {
      toast(e.message || "Couldn't reset theme", "err");
    }
  });

  wireLogo();
}

// wireLogo connects the Appearance panel's logo upload and remove controls to
// logo.js. Uploading previews the new mark instantly (applyLogo runs against the
// whole shell) and persists it org-wide; a failed write (e.g. a non-admin) is
// surfaced. Remove clears it back to the built-in Atlas mark.
function wireLogo() {
  const file = document.getElementById("logo-file");
  const remove = document.getElementById("logo-remove");
  const sample = document.querySelector(".logo-sample");
  if (!file || !remove || !sample) return;

  // reflectLogo re-syncs the panel's own preview and the Remove button to the
  // presence now in effect. The shell marks are repainted by logo.js directly.
  const reflectLogo = (present) => {
    remove.hidden = !present;
    if (present) {
      if (!sample.querySelector("img")) {
        sample.textContent = "";
        const img = document.createElement("img");
        img.className = "mark-img";
        img.alt = "";
        img.src = LOGO_URL + "?t=" + Date.now(); // bypass the cache so a re-upload shows
        sample.appendChild(img);
        sample.classList.add("has-logo");
      } else {
        sample.querySelector("img").src = LOGO_URL + "?t=" + Date.now();
      }
    } else {
      sample.classList.remove("has-logo");
      sample.textContent = "A";
    }
  };

  file.addEventListener("change", async () => {
    const chosen = file.files && file.files[0];
    if (!chosen) return;
    try {
      await setServerLogo(chosen);
      reflectLogo(true);
      toast("Logo updated for everyone", "ok");
    } catch (e) {
      toast(e.message || "Couldn't save logo", "err");
    } finally {
      file.value = ""; // allow re-choosing the same file after a failure
    }
  });

  remove.addEventListener("click", async () => {
    try {
      await deleteServerLogo();
      reflectLogo(false);
      toast("Logo removed for everyone", "ok");
    } catch (e) {
      toast(e.message || "Couldn't remove logo", "err");
    }
  });
}

// groupByProcess collapses deployment versions into one entry per process id,
// newest version first, so the list shows a process — not a row per version.
function groupByProcess(procs) {
  const byId = new Map();
  for (const p of procs) {
    if (!byId.has(p.processId)) byId.set(p.processId, []);
    byId.get(p.processId).push(p);
  }
  const groups = [...byId.entries()].map(([processId, versions]) => {
    versions.sort((a, b) => b.version - a.version);
    return { processId, versions, latest: versions[0] };
  });
  groups.sort((a, b) => b.latest.deployedAt - a.latest.deployedAt);
  return groups;
}

function sectionState(id) {
  try { return localStorage.getItem("atlas.sec." + id) !== "0"; } catch { return true; }
}
function toggleSection(id, btn) {
  const body = document.getElementById("sec-" + id);
  if (!body) return;
  const open = body.hidden;
  body.hidden = !open;
  btn.setAttribute("aria-expanded", String(open));
  try { localStorage.setItem("atlas.sec." + id, open ? "1" : "0"); } catch { /* ignore */ }
}
// openSection unfolds a section that an action is about to put something into: a form
// opened inside a folded section opens where nobody can see it.
function openSection(id) {
  const body = document.getElementById("sec-" + id);
  const btn = document.querySelector(`.section-toggle[data-section="${id}"]`);
  if (body && body.hidden && btn) toggleSection(id, btn);
}
// sectionHead and sectionBody draw a list that folds away under its heading, as
// Console › Workers and an application's Deployments tab do. The heading keeps the
// count beside it, which is what a folded section still says about what it holds.
// title is HTML; the caller escapes it. sectionBody opens the element the caller closes.
function sectionHead(id, title, count) {
  return `<div class="sec-head">
      <h2><button class="section-toggle" aria-expanded="${sectionState(id)}" data-section="${id}"
        title="${esc(tr("section.toggle"))}">${title}</button></h2>
      <span class="muted small">${esc(count)}</span></div>`;
}
function sectionBody(id) {
  return `<div class="section-body" id="sec-${id}"${sectionState(id) ? "" : " hidden"}>`;
}
function wireSections(root) {
  for (const t of root.querySelectorAll(".section-toggle"))
    t.addEventListener("click", () => toggleSection(t.dataset.section, t));
}

// viewModelerHome is the application landscape: one table of process applications
// (each a container of artifacts — the ADR-0034 project reframed by ADR-0128), with
// how many processes each has deployed. What is deployed, and what is done to it —
// pause, delete, open — lives in the application's Deployments tab, the one place a
// deployed process is listed in the Modeler
// (ADR-0541). The table folds under its
// heading like every other list (ADR-0505). "Create new" is a single dropdown.
async function viewModelerHome() {
  view.innerHTML = `
    <div class="between">
      <h1>${esc(tr("home.title"))}</h1>
      ${dropdown(tr("create.button"), "btn", [
        { label: tr("create.newApplication"), icon: "📦", act: "new-project" },
        { sep: true },
        { header: tr("create.blank") },
        { label: tr("create.bpmn"), icon: "⚙", href: "#/modeler/new" },
        { label: tr("create.form"), icon: "▤", href: "#/modeler/form/new" },
        { sep: true },
        { label: tr("create.importFile"), icon: "📥", act: "import" },
        { label: tr("create.importMim"), icon: "🔁", act: "import-mim" },
        { label: tr("create.importApplication"), icon: "🗂", act: "import-source" },
        { label: tr("create.exportApplications"), icon: "📤", act: "export-packages" },
        { label: tr("blueprint.browse"), icon: "📦", act: "browse-atlas-hub" },
      ])}
    </div>
    <div id="home-applications">
    ${sectionHead("home-applications", esc(tr("home.applications")), "")}
    ${sectionBody("home-applications")}
    <div class="card" style="padding:0">
      <table data-dt-key="projects">
        <thead><tr><th>${esc(tr("application.th.name"))}</th><th>${esc(tr("home.th.artifacts"))}</th><th>${esc(tr("home.th.deployed"))}</th><th>${esc(tr("application.th.changed"))}</th><th></th></tr></thead>
        <tbody id="proj-rows"><tr><td colspan="5" class="empty">${esc(tr("application.loading"))}</td></tr></tbody>
      </table>
    </div>
    </div>
    </div>`;
  wireSections(view);
  const projRows = document.getElementById("proj-rows");
  const countEl = view.querySelector("#home-applications .sec-head .muted");

  const renderProjects = async () => {
    let projects = [], drafts = [], refs = [], forms = [], decDrafts = [], procs = [];
    try {
      [projects, drafts, refs, forms, decDrafts, procs] = await Promise.all([
        api("GET", "/api/v1/applications"),
        api("GET", "/api/v1/drafts"),
        api("GET", "/api/v1/dmnrefs"),
        api("GET", "/api/v1/forms"),
        api("GET", "/api/v1/dmn-drafts"),
        api("GET", "/api/v1/processes"),
      ]);
    } catch (e) { projRows.innerHTML = `<tr><td colspan="5" class="empty">${esc(e.message)}</td></tr>`; return; }

    const known = new Set(projects.map((p) => p.id));
    // A decision that exists only as a draft is still one of the application's
    // artifacts, so it counts (ADR-0321); a draft on a decision
    // that is in the model is that decision, already counted as its reference.
    const all = [...drafts, ...refs, ...forms, ...decDrafts.filter((d) => !d.refId)];
    const countIn = (pid) => all.filter((a) => (a.projectId || "") === pid).length;
    const ungrouped = all.filter((a) => !a.projectId || !known.has(a.projectId));

    // What each application has deployed, counted in processes rather than versions:
    // three versions of one process is one process somebody runs. A process counts as
    // paused when its newest version is (ADR-0119), which is the version that would
    // start anything by itself. A process filed under an application this list does
    // not hold is not assigned, as its artifacts are.
    const deployedIn = new Map();
    for (const g of groupByProcess(procs || [])) {
      const pid = g.latest.projectId && known.has(g.latest.projectId) ? g.latest.projectId : "";
      const d = deployedIn.get(pid) || { processes: 0, paused: 0 };
      d.processes++;
      if (g.latest.active === false) d.paused++;
      deployedIn.set(pid, d);
    }
    const deployedCell = (pid, href) => {
      const d = deployedIn.get(pid);
      if (!d) return `<td class="muted" data-sort="0">—</td>`;
      const paused = d.paused
        ? ` <span class="pill warn" title="${esc(tr("home.inactiveTitle"))}">${esc(trPlural("home.paused", d.paused))}</span>`
        : "";
      return `<td data-sort="${d.processes}"><a href="${href}/deployments" title="${esc(tr("home.deployedTitle"))}">${esc(trPlural("home.processes", d.processes))}</a>${paused}</td>`;
    };

    const projectRow = (p) => {
      const n = countIn(p.id);
      const href = `#/modeler/p/${encodeURIComponent(p.id)}`;
      const owner = p.myRole === "owner";
      const items = [
        { label: tr("application.row.open"), icon: "→", href },
        { label: tr("home.openDeployments"), icon: "⚙", href: `${href}/deployments` },
      ];
      if (AUTH.enabled && owner) items.push({ label: tr("application.menu.share"), icon: "👤", act: "share", data: { id: p.id } });
      if (owner) items.push(
        { label: tr("home.rename"), icon: "✎", act: "rename", data: { id: p.id, name: p.name } },
        { sep: true },
        { label: tr("common.delete"), icon: "🗑", act: "del", data: { id: p.id, name: p.name }, danger: true },
      );
      return `<tr>
        <td data-filter="${esc(p.name)}"><div class="artifact-name"><span class="mi-icon">📦</span><a href="${href}"><b>${esc(p.name)}</b></a>${visBadge(p)}</div></td>
        <td class="muted">${n}</td>
        ${deployedCell(p.id, href)}
        <td class="muted" data-sort="${p.updatedAt || 0}">${esc(fmtTime(p.updatedAt))}</td>
        <td class="row-actions">${dropdown("⋯", "icon-btn", items)}</td>
      </tr>`;
    };
    const ungroupedRow = (ungrouped.length || deployedIn.has("")) ? `<tr>
        <td><div class="artifact-name"><span class="mi-icon">🗂</span><a href="#/modeler/p/ungrouped">${esc(tr("application.notAssigned"))}</a>
          <span class="muted" style="font-size:12px">· ${esc(tr("home.notInApplication"))}</span></div></td>
        <td class="muted">${ungrouped.length}</td>
        ${deployedCell("", "#/modeler/p/ungrouped")}
        <td class="muted">—</td><td></td>
      </tr>` : "";

    if (countEl) countEl.textContent = trPlural("home.applications.count", projects.length);
    projRows.innerHTML = (projects.map(projectRow).join("") + ungroupedRow) ||
      `<tr><td colspan="5" class="empty">${tr("home.empty", { create: esc(tr("create.button")) })}</td></tr>`;
    onMenuAction(projRows, (act, b) => {
      if (act === "rename") renameProject(b.dataset.id, b.dataset.name, renderProjects);
      if (act === "del") deleteProject(b.dataset.id, b.dataset.name, renderProjects);
      if (act === "share") { const pr = projects.find((x) => x.id === b.dataset.id); if (pr) shareProject(pr, renderProjects); }
    });
  };
  onMenuAction(view, (act) => {
    if (act === "new-project") createProject(renderProjects);
    // An import files what it brings under an application, so it asks which first
    // (ADR-0544).
    if (act === "import") pickApplication(tr("application.pick.titleImport")).then((pid) => { if (pid) importArtifact(pid, renderProjects); });
    if (act === "import-mim") pickApplication(tr("application.pick.titleImport")).then((pid) => { if (pid) importMIM(pid, renderProjects); });
    if (act === "import-source") importApplicationSource(renderProjects);
    if (act === "export-packages") downloadApplicationPackages();
    if (act === "browse-atlas-hub") openBlueprintMarketplace({ call: packageCall, reload: renderProjects, notify: toast });
  });
  await renderProjects();
}

// viewProjectDetail is one project's workspace: a single unified table of its
// artifacts (BPMN drafts, DMN references, forms) with a "Create new" dropdown and
// per-row action menus, plus Deploy and project-level actions. id === "ungrouped"
// shows artifacts that belong to no project (read-only container: no deploy or
// project actions). This is the tidy, Camunda-style per-project view (ADR-0034).
async function viewProjectDetail(id, pane = "artifacts") {
  const ungrouped = id === "ungrouped";
  view.innerHTML = `<div id="pd"><p class="muted">${esc(tr("application.loading"))}</p></div>`;
  const root = document.getElementById("pd");

  const render = async () => {
    let projects = [], drafts = [], refs = [], forms = [], decDrafts = [];
    try {
      [projects, drafts, refs, forms, decDrafts] = await Promise.all([
        api("GET", "/api/v1/applications"),
        api("GET", "/api/v1/drafts"),
        api("GET", "/api/v1/dmnrefs"),
        api("GET", "/api/v1/forms"),
        api("GET", "/api/v1/dmn-drafts"),
      ]);
    } catch (e) { root.innerHTML = `<div class="card empty">${esc(e.message)}</div>`; return; }
    // A stored DMN model nothing points at belongs to no application, which is what
    // this view is (ADR-0330). It is only
    // asked for here, and a failure costs the section rather than the page — a
    // remote temis resolver has no folder to list and answers 409.
    let orphanModels = [];
    if (ungrouped) {
      try {
        orphanModels = ((await api("GET", "/api/v1/dmn-models")) || []).filter((m) => !m.referenced);
      } catch { orphanModels = []; }
    }

    const known = new Set(projects.map((p) => p.id));
    const proj = ungrouped ? { id: "ungrouped", name: tr("application.notAssigned") } : projects.find((p) => p.id === id);
    if (!proj) {
      root.innerHTML = `<div class="card empty">${esc(tr("application.gone"))} <a href="#/modeler">${esc(tr("application.backToModeler"))}</a></div>`;
      return;
    }
    setTitle(`${proj.name || tr("application.fallbackName")} · Modeler`);
    const mine = (a) => ungrouped ? (!a.projectId || !known.has(a.projectId)) : a.projectId === id;
    const dl = drafts.filter(mine), rl = refs.filter(mine), fl = forms.filter(mine);
    // A decision draft is work that has not been written to the model
    // (ADR-0321). One on a decision that is in the model is a
    // marker on that decision's row; one on a decision that is not is a row of its
    // own, because nothing else in this table represents it.
    const ddl = decDrafts.filter(mine);
    const draftFor = new Set(ddl.filter((d) => d.refId).map((d) => d.refId));
    const looseDecDrafts = ddl.filter((d) => !d.refId);

    // Scope gating (ADR-0071). Ungrouped is the un-scoped personal/legacy bucket,
    // so it stays fully writable; a real project's actions follow the caller's
    // role. With auth off the server reports "owner", so everything shows as before.
    const isOwner = !ungrouped && proj.myRole === "owner";
    const canWrite = ungrouped || roleRank(proj.myRole) >= 2;

    // "Move to" items for a row's action menu: Ungrouped plus every project, with
    // the current one marked. Forms have no move endpoint, so only drafts/refs get it.
    const moveItems = (currentPid, act, key) => [{
      label: tr("application.row.moveTo"), icon: "&#128450;",
      // Not assigned is no destination: everything belongs to an application
      // (ADR-0544).
      items: projects.filter((p) => !p.protected && roleRank(p.myRole) >= 2)
        .map((p) => ({ label: p.name, icon: p.id === currentPid ? "•" : "", act, data: { pid: p.id, key } })),
    }];

    // star is the favourite mark for a stored diagram (diagram-shortcuts.js), empty for
    // a row that is not one.
    const nameCell = (title, sub, href, star = "") => {
      const link = href ? `<a href="${href}"><b>${esc(title)}</b></a>` : `<b>${esc(title)}</b>`;
      return `<td><div class="artifact-name">${link}${star}</div>` +
        `<div class="muted" style="font-size:12px">${sub}</div></td>`;
    };
    // The type column carries the notation pill (BPMN, DMN, FORM) next to the
    // plain-language type, so the name column is left to the name alone. The
    // data-filter/data-sort value keeps a space between the two for the table filter.
    const typeCell = (chip, label) =>
      `<td class="muted" data-filter="${esc(chip + " " + label)}" data-sort="${esc(label)}">` +
      `<div class="artifact-name artifact-type"><span class="chip">${chip}</span>${esc(label)}</div></td>`;

    const draftRow = (d) => {
      const href = `#/modeler/draft/${encodeURIComponent(d.processId)}`;
      const items = [{ label: tr("application.row.open"), icon: "→", href }];
      if (canWrite) items.push(
        ...moveItems(d.projectId, "movedraft", d.processId),
        { sep: true },
        { label: tr("common.delete"), icon: "🗑", act: "deldraft", data: { key: d.processId }, danger: true },
      );
      return `<tr>
        ${nameCell(d.name || d.processId, esc(d.processId), href, starButton("process", d.processId))}
        ${typeCell("BPMN", tr(d.participants >= 2 ? "application.type.collaboration" : "application.type.diagram"))}
        <td class="muted" data-sort="${d.savedAt || 0}">${esc(fmtTime(d.savedAt))}</td>
        <td class="row-actions">${dropdown("⋯", "icon-btn", items)}</td></tr>`;
    };
    const refRow = (r) => {
      const href = `#/modeler/dmn/${encodeURIComponent(r.id)}`;
      const items = [{ label: tr("application.row.view"), icon: "▦", href }, { label: tr("application.row.validate"), icon: "✔", act: "valref", data: { id: r.id } }];
      if (canWrite) items.unshift(
        { label: tr("common.edit"), icon: "✎", act: "editref", data: { id: r.id, ref: r.modelRef, pid: r.projectId || "", name: r.name } });
      if (canWrite) items.push(
        ...moveItems(r.projectId, "moveref", r.id),
        { sep: true },
        { label: tr("common.delete"), icon: "🗑", act: "delref", data: { id: r.id }, danger: true },
      );
      // A decision carrying a draft says so where the author looks for it, because
      // what a publish would ship is the model, not that work.
      const mark = draftFor.has(r.id) ? `<span class="chip draft-chip">${esc(tr("application.chip.draft"))}</span> ` : "";
      return `<tr>
        ${nameCell(r.name, `${mark}${esc(tr("application.ref.model", { model: r.modelRef }))} · <span data-refstatus="${esc(r.id)}">${esc(tr("application.ref.notValidated"))}</span>`, href, starButton("decision", r.id))}
        ${typeCell("DMN", tr("application.type.decisionRef"))}
        <td class="muted" data-sort="${r.createdAt || 0}">${esc(fmtTime(r.createdAt))}</td>
        <td class="row-actions">${dropdown("⋯", "icon-btn", items)}</td></tr>`;
    };
    // A decision that has never been written to the model: its draft is the only
    // copy, so it is listed, marked, and says plainly that a publish will not carry
    // it (ADR-0321).
    const decDraftRow = (d) => {
      const href = `#/modeler/dmn/d/${encodeURIComponent(d.id)}`;
      const items = [{ label: tr("application.row.open"), icon: "→", href }];
      if (canWrite) items.push(
        { sep: true },
        { label: tr("common.delete"), icon: "🗑", act: "deldecdraft", data: { id: d.id }, danger: true },
      );
      return `<tr>
        ${nameCell(d.name || tr("application.type.decision"), `<span class="chip draft-chip">${esc(tr("application.chip.draft"))}</span> ${esc(tr("application.decisionDraft.sub"))}`, href, starButton("decision", d.id))}
        ${typeCell("DMN", tr("application.type.decision"))}
        <td class="muted" data-sort="${d.savedAt || 0}">${esc(fmtTime(d.savedAt))}</td>
        <td class="row-actions">${dropdown("⋯", "icon-btn", items)}</td></tr>`;
    };
    // A model in the store that no reference points at. Nothing else in this table
    // represents it, and nothing anywhere else in the product does either — which is
    // the whole reason it is drawn (ADR-0330).
    const orphanModelRow = (m) => {
      const items = canWrite ? [
        { label: tr("application.row.addReference"), icon: "+", act: "refmodel", data: { handle: m.handle, name: m.modelName || m.handle } },
        { sep: true },
        { label: tr("application.row.deleteModel"), icon: "🗑", act: "delmodel", data: { handle: m.handle }, danger: true },
      ] : [];
      const what = esc(m.valid
        ? trPlural("application.model.decisions", m.decisions.length, { names: m.decisions.join(", ") })
        : tr("application.model.noCompile"));
      return `<tr>
        ${nameCell(m.modelName || m.handle, `<span class="chip draft-chip">${esc(tr("application.chip.noReference"))}</span> ${esc(m.handle)}.dmn · ${what}`, "")}
        ${typeCell("DMN", tr("application.type.decisionModel"))}
        <td class="muted" data-sort="0">—</td>
        <td class="row-actions">${items.length ? dropdown("⋯", "icon-btn", items) : ""}</td></tr>`;
    };
    const formRow = (f) => {
      const href = `#/modeler/form/e/${encodeURIComponent(f.id)}`;
      const items = [{ label: tr("application.row.open"), icon: "→", href }];
      if (canWrite) items.push(
        { sep: true },
        { label: tr("common.delete"), icon: "🗑", act: "delform", data: { id: f.id }, danger: true },
      );
      return `<tr>
        ${nameCell(f.name || f.id, esc(f.id), href)}
        ${typeCell("FORM", tr("application.type.form"))}
        <td class="muted" data-sort="${f.savedAt || 0}">${esc(fmtTime(f.savedAt))}</td>
        <td class="row-actions">${dropdown("⋯", "icon-btn", items)}</td></tr>`;
    };

    const bodyRows = dl.map(draftRow).join("") + rl.map(refRow).join("") +
      looseDecDrafts.map(decDraftRow).join("") + orphanModels.map(orphanModelRow).join("") +
      fl.map(formRow).join("");
    const newDiagramHref = ungrouped ? "#/modeler/new" : `#/modeler/new/p/${encodeURIComponent(id)}`;
    const newFormHref = ungrouped ? "#/modeler/form/new" : `#/modeler/form/new/p/${encodeURIComponent(id)}`;
    // Nothing new is created outside an application
    // (ADR-0544): Not assigned offers to file
    // what is already there instead.
    const createItems = ungrouped ? [] : [
      { header: tr("create.blank") },
      { label: tr("create.bpmn"), icon: "⚙", href: newDiagramHref },
      { label: tr("create.dmn"), icon: "▦", act: "newdec" },
      { label: tr("create.dmnUpload"), icon: "▦", act: "newref" },
      { label: tr("create.form"), icon: "▤", href: newFormHref },
      { sep: true },
      { label: tr("create.importFile"), icon: "📥", act: "import" },
      { label: tr("create.importMim"), icon: "🔁", act: "import-mim" },
    ];

    const projItems = ungrouped ? [] : [
      { label: tr("application.menu.export"), icon: "🗂", act: "srcexport" },
      ...(proj.protected ? [] : [{ label: tr("application.menu.copy"), icon: "⧉", act: "copyproj" }]),
      ...(rl.length ? [{ label: tr("application.menu.validate"), icon: "✔", act: "valproj" }] : []),
      ...(AUTH.enabled && isOwner ? [{ label: tr("application.menu.share"), icon: "👤", act: "shareproj" }] : []),
      ...(isOwner ? [{ label: tr("application.menu.rename"), icon: "✎", act: "renproj" }] : []),
      ...(isOwner ? [{ sep: true }, { label: tr("application.menu.delete"), icon: "🗑", act: "delproj", danger: true }] : []),
    ];
    root.innerHTML = `
      <div class="crumb"><a href="#/modeler">${esc(tr("application.crumbHome"))}</a> › ${esc(proj.name)}</div>
      <div class="between">
        <h1>${esc(proj.name)}${ungrouped ? "" : " " + visBadge(proj)}</h1>
        <div class="row">
          ${(!ungrouped && canWrite) ? `<button class="btn" id="pd-deploy" title="${esc(tr("application.publishTitle"))}">${esc(tr("application.publish"))}</button>` : ""}
          ${ungrouped ? `<button class="btn" id="pd-adopt" title="${esc(tr("adopt.buttonTitle"))}">${esc(tr("adopt.button"))}</button>` : ""}
          ${canWrite && createItems.length ? dropdown(tr("create.button"), "btn neutral", createItems) : ""}
          ${projItems.length ? dropdown("⋯", "icon-btn", projItems) : ""}
        </div>
      </div>
      <div class="tabs" id="pd-tabs">
        <button data-pane="artifacts" class="active" title="${esc(tr("application.tab.artifactsTitle"))}">${esc(tr("application.tab.artifacts"))}</button>
        <button data-pane="deployments" title="${esc(tr(ungrouped ? "application.tab.deploymentsUngroupedTitle" : "application.tab.deploymentsTitle"))}">${esc(tr("application.tab.deployments"))}</button>
        ${ungrouped ? "" : `<button data-pane="constants" title="${esc(tr("application.tab.constantsTitle"))}">${esc(tr("application.tab.constants"))}</button>`}
      </div>
      <div id="pane-artifacts">
        ${ungrouped ? `<p class="muted" style="padding:2px 2px 12px">${esc(tr("adopt.intro"))}</p>` : ""}
        <div class="card" style="padding:0">
          <table data-dt-key="project-artifacts">
            <thead><tr><th>${esc(tr("application.th.name"))}</th><th>${esc(tr("application.th.type"))}</th><th>${esc(tr("application.th.changed"))}</th><th></th></tr></thead>
            <tbody id="pd-rows">${bodyRows ||
              `<tr><td colspan="4" class="empty">${ungrouped ? esc(tr("adopt.nothing"))
                : canWrite ? tr("application.empty.canWrite", { create: esc(tr("create.button")) })
                : esc(tr("application.empty.readOnly"))}</td></tr>`}</tbody>
          </table>
        </div>
      </div>
      <div id="pane-deployments" hidden>
        <p class="muted" style="padding:2px 2px 12px">${esc(tr(ungrouped ? "deployments.introUngrouped" : "deployments.intro"))}</p>
        <div id="pd-deployments"><p class="muted" style="padding:14px 2px">${esc(tr("application.loading"))}</p></div>
      </div>
      ${ungrouped ? "" : `<div id="pane-constants" hidden>
        <div id="pd-constants"><p class="muted" style="padding:14px 2px">${esc(tr("application.loading"))}</p></div>
      </div>`}`;

    // Tabs: Artifacts (design-time), Deployments (what's live for this application,
    // ADR-0128) and Constants. A pane loads lazily on its first open. The open tab is
    // part of the address (#/modeler/p/{id}/deployments), so a link can land on it —
    // the Modeler home's deployed column does — and a reload stays on it.
    const tabs = document.getElementById("pd-tabs");
    if (tabs) {
      let loadedDeployments = false;
      let loadedConstants = false;
      const show = (name) => {
        const b = tabs.querySelector(`button[data-pane="${name}"]`) || tabs.querySelector("button[data-pane]");
        for (const t of tabs.querySelectorAll("button")) t.classList.toggle("active", t === b);
        for (const p of ["artifacts", "deployments", "constants"]) {
          const el = document.getElementById("pane-" + p);
          if (el) el.hidden = b.dataset.pane !== p;
        }
        if (b.dataset.pane === "deployments" && !loadedDeployments) {
          loadedDeployments = true;
          renderAppDeployments(id, { canWrite });
        }
        if (b.dataset.pane === "constants" && !loadedConstants) {
          loadedConstants = true;
          renderAppConstants(id);
        }
        return b.dataset.pane;
      };
      tabs.addEventListener("click", (e) => {
        const b = e.target.closest("button[data-pane]");
        if (!b) return;
        const shown = show(b.dataset.pane);
        // replaceState, not a hash change: the route would re-render the page.
        const base = `#/modeler/p/${encodeURIComponent(id)}`;
        try { history.replaceState(null, "", shown === "artifacts" ? base : `${base}/${shown}`); } catch { /* address stays */ }
      });
      if (pane !== "artifacts") show(pane);
    }

    onMenuAction(root, (act, b) => {
      switch (act) {
        case "import": importArtifact(ungrouped ? "" : id, render); break;
        case "import-mim": importMIM(ungrouped ? "" : id, render); break;
        case "srcexport": downloadApplicationSource(id); break;
        case "copyproj": copyApplication(id, proj.name); break;
        case "newdec": createDecision(ungrouped ? "" : id); break;
        case "newref": createDmnRef(ungrouped ? "" : id, render); break;
        case "shareproj": shareProject(proj, render); break;
        case "renproj": renameProject(id, proj.name, render); break;
        case "delproj": deleteProject(id, proj.name, () => { location.hash = "#/modeler"; }); break;
        case "valproj": validateProject(id); break;
        case "valref": validateDmnRef(b.dataset.id); break;
        case "editref": editDmnRef({ id: b.dataset.id, modelRef: b.dataset.ref, projectId: b.dataset.pid, name: b.dataset.name }); break;
        case "deldraft": deleteDraft(b.dataset.key, render); break;
        case "delref": deleteDmnRef(b.dataset.id, render); break;
        case "refmodel": referenceStoredModel(b.dataset.handle, b.dataset.name, render, ungrouped ? "" : id); break;
        case "delmodel": deleteStoredModel(b.dataset.handle, render); break;
        case "deldecdraft": deleteDecisionDraft(b.dataset.id, render); break;
        case "delform": deleteForm(b.dataset.id, render); break;
        case "movedraft": moveDraft(b.dataset.key, b.dataset.pid, render); break;
        case "moveref": moveDmnRef(b.dataset.key, b.dataset.pid, render); break;
      }
    });
    const deployBtn = document.getElementById("pd-deploy");
    if (deployBtn) deployBtn.addEventListener("click", () => publishApplication(id, render));
    const adoptBtn = document.getElementById("pd-adopt");
    if (adoptBtn) adoptBtn.addEventListener("click", () => adoptUnassigned(projects, render));
  };
  await render();
}

// HELD_CONSTANT_TYPES are the types a constant the installation holds takes — the four a
// constant takes.
const HELD_CONSTANT_TYPES = ["string", "number", "boolean", "json"];

// renderAppConstants fills an application's Constants tab: what it holds on *this*
// installation, read by its processes as application.NAME (ADR-0453). DEV, INT and PROD
// each hold their own; the BPMN is the same on all three and only declares what it reads.
function renderAppConstants(id) {
  return renderHeldConstants(document.getElementById("pd-constants"), {
    url: `/api/v1/applications/${encodeURIComponent(id)}/constants`,
    prefix: "ac",
    ns: "application",
    intro: tr("constants.app.intro"),
    none: tr("constants.app.none"),
    held: tr("constants.app.held"),
    // The tab's two lists fold under their headings, as the Deployments tab's do; on
    // Admin → Engine they are parts of a card that folds as a whole.
    fold: true,
  });
}

// renderServerConstants fills the Server constants section of Admin → Engine: what this
// installation holds for every application, read as server.NAME
// (ADR-0456).
function renderServerConstants(host) {
  return renderHeldConstants(host, {
    url: "/api/v1/server/constants",
    prefix: "sc",
    ns: "server",
    intro: tr("constants.server.intro"),
    none: tr("constants.server.none"),
    held: tr("constants.server.held"),
  });
}

// viewEnvironmentValues is Operations → Environment values: the values this installation
// holds about its environment and the conditional starts that read them (ADR-0582).
async function viewEnvironmentValues() {
  view.innerHTML = `
    <h1>${esc(tr("envvalues.title"))}</h1>
    <div class="card" id="environment-values-card">
      <div id="environment-values"><p class="muted">loading…</p></div>
    </div>`;
  await renderEnvironmentValues(document.getElementById("environment-values"));
}

// renderEnvironmentValues fills the Environment values page: the values this
// installation holds about its environment, which a process-level conditional start
// reads as environment.NAME, and every such start with what it last decided
// (ADR-0582). Setting a value can start instances, so the server keeps it to
// operators, as it does publishing a message and starting an instance; a reader who
// reaches the page by its address without that role is told so rather than offered a
// button that comes back 403.
async function renderEnvironmentValues(host) {
  if (!host) return;
  let view;
  try { view = await api("GET", "/api/v1/environment/values"); }
  catch (e) { host.innerHTML = `<p class="err">${esc(e.message)}</p>`; return; }
  // An answer of another shape (an older server, a proxy's page) draws as empty
  // rather than breaking the page.
  const values = Array.isArray(view && view.values) ? view.values : [];
  const starts = Array.isArray(view && view.starts) ? view.starts : [];
  const canEdit = mayUse("operator");

  const valueRows = values.map((v) => `<tr data-env="${esc(v.name)}">
      <td><b>${esc(v.name)}</b><div class="muted mono" style="font-size:12px">environment.${esc(v.name)}</div></td>
      <td class="mono">${esc(JSON.stringify(v.value))}</td>
      <td class="muted">${esc(fmtDateTime(v.setAt))}${v.setBy ? `<div style="font-size:12px">${esc(v.setByName || v.setBy)}</div>` : ""}</td>
      <td>${canEdit ? `<button type="button" class="icon-btn ev-del" title="${esc(tr("envvalues.removeTitle"))}" aria-label="${esc(tr("envvalues.remove"))}">✕</button>` : ""}</td>
    </tr>`).join("");

  const state = (st) => {
    if (st.error) return `<span class="pill err" title="${esc(st.error)}">${esc(tr("envvalues.state.error"))}</span>`;
    if (!st.decided) return `<span class="pill" title="${esc(tr("envvalues.state.undecidedTitle"))}">${esc(tr("envvalues.state.undecided"))}</span>`;
    return st.met
      ? `<span class="pill ok" title="${esc(tr("envvalues.state.metTitle"))}">${esc(tr("envvalues.state.met"))}</span>`
      : `<span class="pill" title="${esc(tr("envvalues.state.unmetTitle"))}">${esc(tr("envvalues.state.unmet"))}</span>`;
  };
  const startRows = starts.map((st) => `<tr>
      <td><a href="#/operations/p/${encodeURIComponent(st.definitionKey)}">${esc(st.processName || st.processId)}</a>
        <div class="muted" style="font-size:12px">${esc(st.processId)} · v${esc(st.version)} · ${esc(st.elementId)}${st.active ? "" : ` · ${esc(tr("envvalues.inactive"))}`}</div></td>
      <td class="mono">${esc(st.condition)}</td>
      <td>${state(st)}${st.error ? `<div class="err" style="font-size:12px">${esc(st.error)}</div>` : ""}</td>
      <td>${st.lastInstanceKey ? `<a href="#/operations/i/${encodeURIComponent(st.lastInstanceKey)}">${esc(st.lastInstanceKey)}</a>` : "—"}</td>
    </tr>`).join("");

  host.innerHTML = `
    <p class="muted" style="padding:2px 2px 12px">${tr("envvalues.intro")}</p>
    <h3 style="margin:6px 0">${esc(tr("envvalues.held"))}</h3>
    ${values.length ? `<div class="card" style="padding:0"><table id="ev-table">
        <thead><tr><th>${esc(tr("envvalues.th.name"))}</th><th>${esc(tr("envvalues.th.value"))}</th><th>${esc(tr("envvalues.th.set"))}</th><th></th></tr></thead>
        <tbody>${valueRows}</tbody></table></div>`
      : `<p class="muted">${esc(tr("envvalues.none"))}</p>`}
    ${canEdit
      ? `<form class="row" id="ev-form" style="gap:10px; margin-top:10px; flex-wrap:wrap; align-items:flex-end">
          <label class="field" style="margin:0"><span>${esc(tr("envvalues.th.name"))}</span>
            <input type="text" id="ev-name" placeholder="stock" pattern="[A-Za-z][A-Za-z0-9_]{0,63}" maxlength="64" required/></label>
          <label class="field" style="margin:0"><span>${esc(tr("envvalues.th.value"))}</span>
            <input type="text" id="ev-value" placeholder="12" required/></label>
          <button type="submit" class="btn" title="${esc(tr("envvalues.setTitle"))}">${esc(tr("envvalues.set"))}</button>
          <span class="err" id="ev-err"></span></form>
        <p class="muted" style="font-size:12px">${tr("envvalues.valueHint")}</p>`
      : `<p class="muted" style="margin-top:8px">${esc(tr("envvalues.operatorOnly"))}</p>`}
    <h3 style="margin:16px 0 6px">${esc(tr("envvalues.starts"))}</h3>
    ${starts.length ? `<div class="card" style="padding:0"><table id="ev-starts">
        <thead><tr><th>${esc(tr("envvalues.th.process"))}</th><th>${esc(tr("envvalues.th.condition"))}</th><th>${esc(tr("envvalues.th.state"))}</th><th>${esc(tr("envvalues.th.lastInstance"))}</th></tr></thead>
        <tbody>${startRows}</tbody></table></div>`
      : `<p class="muted">${esc(tr("envvalues.noStarts"))}</p>`}`;
  if (!canEdit) return;

  const report = (res) => {
    const n = (res && res.started && res.started.length) || 0;
    if (!res || !res.changed) toast(tr("envvalues.unchanged"), "ok");
    else if (n) toast(trPlural("envvalues.started", n), "ok");
    else toast(tr("envvalues.saved"), "ok");
  };
  host.querySelectorAll(".ev-del").forEach((b) => b.addEventListener("click", async () => {
    const name = b.closest("tr").dataset.env;
    b.disabled = true;
    try {
      report(await api("DELETE", `/api/v1/environment/values/${encodeURIComponent(name)}`));
      await renderEnvironmentValues(host);
    } catch (err) { toast(err.message, "err"); b.disabled = false; }
  }));
  host.querySelector("#ev-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const name = host.querySelector("#ev-name").value.trim();
    const raw = host.querySelector("#ev-value").value.trim();
    // Typed as JSON (12, true, "text", {"a": 1}); what is not JSON is taken as text, so
    // a plain word needs no quotes.
    let value;
    try { value = JSON.parse(raw); } catch { value = raw; }
    const btn = e.submitter || host.querySelector("#ev-form button");
    btn.disabled = true;
    try {
      report(await api("PUT", `/api/v1/environment/values/${encodeURIComponent(name)}`, { value }));
      await renderEnvironmentValues(host);
    } catch (err) {
      host.querySelector("#ev-err").textContent = err.message;
      btn.disabled = false;
    }
  });
}

// renderHeldConstants draws one Constants page — an application's or the installation's:
// what the deployed processes require, with how this installation answers each, and the
// constants held here, editable by an administrator.
//
// A name a process requires and the installation does not hold is offered as an empty
// row, so setting it is typing a value rather than retyping a name. An empty value is
// "not set": the row is left out of the save rather than storing an empty string, which
// would read as set while meaning nothing. A name is written in capitals (ADR-0454,
// amended), applied while it is typed.
async function renderHeldConstants(host, o) {
  if (!host) return;
  const p = o.prefix;
  let view;
  try { view = await api("GET", o.url); }
  catch (e) { host.innerHTML = `<div class="card empty">${esc(e.message)}</div>`; return; }
  view = { ...(view || {}), constants: (view && view.constants) || [], required: (view && view.required) || [] };

  // Changing a constant changes what every new instance reading it starts with, so the
  // server keeps it to administrators (as it does a call override, ADR-0105); the page
  // says so rather than offering a Save that comes back 403.
  const canEdit = mayUse("admin");
  const dis = canEdit ? "" : " disabled";
  const states = {
    set: `<span class="pill ok" title="${esc(tr("constants.state.setTitle"))}">${esc(tr("constants.state.set"))}</span>`,
    missing: `<span class="pill err" title="${esc(tr("constants.state.missingTitle"))}">${esc(tr("constants.state.missing"))}</span>`,
    fallback: `<span class="pill warn" title="${esc(tr("constants.state.fallbackTitle"))}">${esc(tr("constants.state.fallback"))}</span>`,
    "type-mismatch": `<span class="pill warn" title="${esc(tr("constants.state.typeMismatchTitle"))}">${esc(tr("constants.state.typeMismatch"))}</span>`,
  };
  const reqRows = view.required.map((r) => `<tr data-req="${esc(r.name)}">
      <td><b>${esc(r.name)}</b><div class="muted mono" style="font-size:12px">${esc(o.ns)}.${esc(r.name)}</div></td>
      <td><span class="chip">${esc(r.type)}</span></td>
      <td class="muted">${r.processes.map(esc).join(", ")}</td>
      <td>${states[r.state] || esc(r.state)}</td>
    </tr>`).join("");

  const rows = view.constants.map((v) => ({ ...v }));
  for (const r of view.required) {
    if (!rows.some((v) => v.name === r.name)) rows.push({ name: r.name, type: r.type, value: "" });
  }
  const typeOpts = (t) => HELD_CONSTANT_TYPES
    .map((x) => `<option value="${x}"${x === t ? " selected" : ""}>${x}</option>`).join("");
  const rowHTML = (v) => `<tr class="hc-row">
      <td><input type="text" class="hc-name" value="${esc(v.name)}" placeholder="TENANT_ID" aria-label="${esc(tr("constants.th.name"))}"${dis}/></td>
      <td><select class="hc-type" aria-label="${esc(tr("constants.th.type"))}"${dis}>${typeOpts(v.type || "string")}</select></td>
      <td><input type="text" class="hc-value" value="${esc(v.value)}" placeholder="${esc(tr("constants.notSet"))}" aria-label="${esc(tr("constants.th.value"))}"${dis}/></td>
      <td>${canEdit ? `<button type="button" class="icon-btn hc-del" title="${esc(tr("constants.removeTitle"))}" aria-label="${esc(tr("constants.remove"))}">✕</button>` : ""}</td>
    </tr>`;

  // A heading either folds what follows it (sectionHead, closed by the </div> after
  // the part) or is a plain part heading inside a card that folds as a whole.
  const partHead = (key, title, count, style) => o.fold
    ? sectionHead(`${p}-sec-${key}`, esc(title), count) + sectionBody(`${p}-sec-${key}`)
    : `<h3 style="${style}">${esc(title)}</h3>`;
  const partEnd = o.fold ? "</div>" : "";
  host.innerHTML = `
    <p class="muted" style="padding:2px 2px 12px">${o.intro}</p>
    ${partHead("required", tr("constants.required"), trPlural("constants.count", view.required.length), "margin:6px 0")}
    ${view.required.length ? `<div class="card" style="padding:0"><table id="${p}-required">
        <thead><tr><th>${esc(tr("constants.th.name"))}</th><th>${esc(tr("constants.th.type"))}</th><th>${esc(tr("constants.th.processes"))}</th><th>${esc(tr("constants.th.here"))}</th></tr></thead>
        <tbody>${reqRows}</tbody></table></div>`
      : `<p class="muted">${esc(o.none)}</p>`}
    ${partEnd}
    ${partHead("held", o.held, trPlural("constants.count", view.constants.length), "margin:16px 0 6px")}
    <div class="card" style="padding:0"><table id="${p}-table">
      <thead><tr><th>${esc(tr("constants.th.name"))}</th><th>${esc(tr("constants.th.type"))}</th><th>${esc(tr("constants.th.value"))}</th><th></th></tr></thead>
      <tbody id="${p}-rows">${rows.map(rowHTML).join("")}</tbody></table></div>
    ${canEdit
      ? `<div class="row" style="margin-top:10px">
          <button type="button" class="btn neutral" id="${p}-add" title="${esc(tr("constants.addTitle"))}">${esc(tr("constants.add"))}</button>
          <button type="button" class="btn" id="${p}-save" title="${esc(tr("constants.saveTitle"))}">${esc(tr("common.save"))}</button>
          <span class="err" id="${p}-err"></span></div>`
      : `<p class="muted" style="margin-top:8px">${esc(tr("constants.adminOnly"))}</p>`}
    ${view.updatedAt ? `<p class="muted" style="font-size:12px">${esc(view.updatedBy
      ? tr("constants.lastChangedBy", { at: fmtTime(view.updatedAt), who: view.updatedByName || view.updatedBy })
      : tr("constants.lastChanged", { at: fmtTime(view.updatedAt) }))}</p>` : ""}
    ${partEnd}`;
  if (o.fold) wireSections(host);
  if (!canEdit) return;

  const tbody = host.querySelector(`#${p}-rows`);
  tbody.addEventListener("click", (e) => {
    const del = e.target.closest(".hc-del");
    if (del) del.closest("tr").remove();
  });
  keepConstantNameInCapitals(tbody, ".hc-name");
  host.querySelector(`#${p}-add`).addEventListener("click", () => {
    tbody.insertAdjacentHTML("beforeend", rowHTML({ name: "", type: "string", value: "" }));
    tbody.querySelector("tr:last-child .hc-name").focus();
  });
  host.querySelector(`#${p}-save`).addEventListener("click", async (e) => {
    const btn = e.currentTarget;
    const constants = [...tbody.querySelectorAll(".hc-row")]
      .map((tr) => ({
        name: tr.querySelector(".hc-name").value.trim(),
        type: tr.querySelector(".hc-type").value,
        value: tr.querySelector(".hc-value").value,
      }))
      .filter((v) => v.name !== "" && v.value !== "");
    btn.disabled = true;
    try {
      await api("PUT", o.url, { constants });
      toast(tr("constants.saved"), "ok");
      await renderHeldConstants(host, o);
    } catch (err) {
      const errEl = host.querySelector(`#${p}-err`);
      if (errEl) errEl.textContent = err.message;
      btn.disabled = false;
    }
  });
}

// groupDeployedProcesses folds an application's deployed definitions into one entry per
// process: its newest version, the older ones newest first, and the instances all of
// them hold. A process is what somebody pauses, deletes or opens; its versions are
// detail under it (ADR-0541). A count that is
// not known (null) keeps the sum unknown rather than reading as nought.
function groupDeployedProcesses(definitions) {
  const byId = new Map();
  for (const d of definitions || []) {
    if (!byId.has(d.processId)) byId.set(d.processId, []);
    byId.get(d.processId).push(d);
  }
  const sum = (vs, f) => vs.some((v) => v[f] == null) ? null : vs.reduce((n, v) => n + v[f], 0);
  return [...byId.entries()].map(([processId, versions]) => {
    versions.sort((a, b) => b.version - a.version);
    return { processId, versions, latest: versions[0], running: sum(versions, "running"), finished: sum(versions, "finished") };
  }).sort((a, b) => (a.latest.name || a.processId).localeCompare(b.latest.name || b.processId));
}

// ungroupedDeployments answers for the processes filed under no application what
// GET /api/v1/applications/{id}/deployments answers for one: the same shape, built
// from the process listing, so "Not assigned" has a Deployments tab like every
// application. A process filed under an application the caller cannot see counts as
// not assigned, as it did on the Modeler home. The instance counts come from the
// operations summary, which only an operator may read; without it they are unknown
// (null), not nought.
async function ungroupedDeployments() {
  const [procs, projects] = await Promise.all([
    api("GET", "/api/v1/processes"),
    api("GET", "/api/v1/applications"),
  ]);
  let counts = null;
  if (mayUse("operator")) {
    try {
      counts = new Map(((await api("GET", "/api/v1/instances/summary")) || [])
        .map((r) => [String(r.processDefKey), r]));
    } catch { counts = null; }
  }
  const known = new Set((projects || []).map((p) => p.id));
  const mine = (procs || []).filter((p) => !p.projectId || !known.has(p.projectId));
  const newest = new Map();
  for (const p of mine) newest.set(p.processId, Math.max(newest.get(p.processId) || 0, p.version));
  const definitions = mine.map((p) => {
    const c = counts && counts.get(String(p.key));
    return {
      key: p.key, processId: p.processId, name: p.name, version: p.version, deployedAt: p.deployedAt,
      active: p.active !== false, current: p.version === newest.get(p.processId),
      running: counts ? (c ? c.active || 0 : 0) : null,
      finished: counts ? (c ? c.completed || 0 : 0) : null,
      frozenDecisions: p.frozenDecisions,
    };
  });
  const total = (f) => counts ? definitions.reduce((n, d) => n + d[f], 0) : null;
  return {
    id: "ungrouped", name: tr("application.notAssigned"), version: 0,
    processes: newest.size, running: total("running"), finished: total("finished"), definitions,
  };
}

// renderAppDeployments fills the Deployments tab: the application's published
// version, its deployed processes with their versions, instance counts and the
// actions on them, and its release history (ADR-0128). It is the one place a
// deployed process is paused, deleted or opened from its application
// (ADR-0541). "ungrouped" is the processes filed
// under no application: no releases, no targets.
async function renderAppDeployments(id, { canWrite = false } = {}) {
  const host = document.getElementById("pd-deployments");
  if (!host) return;
  const ungrouped = id === "ungrouped";
  const reload = () => renderAppDeployments(id, { canWrite });
  let view, releases = [];
  try {
    if (ungrouped) view = await ungroupedDeployments();
    else {
      [view, releases] = await Promise.all([
        api("GET", `/api/v1/applications/${encodeURIComponent(id)}/deployments`),
        api("GET", `/api/v1/applications/${encodeURIComponent(id)}/releases`),
      ]);
    }
  } catch (e) { host.innerHTML = `<div class="card empty">${esc(e.message)}</div>`; return; }

  // Two independent facts, shown as two pills rather than one merged "state":
  // whether this is the version that still starts instances (current vs
  // superseded — deploying a new version retires the previous one's message,
  // signal, and timer starts), and whether an operator paused it (ADR-0119).
  // A superseded version keeps its running instances and can still be targeted
  // deliberately, e.g. by a pinned call activity (ADR-0105).
  const stateCell = (d) => {
    const life = d.current
      ? `<span class="pill ok" title="${esc(tr("deployments.currentTitle"))}">${esc(tr("deployments.current"))}</span>`
      : `<span class="pill" title="${esc(tr("deployments.supersededTitle"))}">${esc(tr("deployments.superseded"))}</span>`;
    const paused = d.active ? "" :
      ` <span class="pill warn" title="${esc(tr("deployments.pausedTitle"))}">${esc(tr("deployments.paused"))}</span>`;
    return `<td>${life}${paused}</td>`;
  };

  const num = (n) => n == null ? "—" : String(n);
  const pausedPill = (d) => d.active ? "" :
    ` <span class="pill warn" title="${esc(tr("deployments.pausedTitle"))}">${esc(tr("deployments.paused"))}</span>`;
  // An operator opens a version where its instances are; anybody else where its
  // diagram is.
  const operator = mayUse("operator");
  const versionHref = (d) => operator ? `#/operations/p/${d.key}` : `#/modeler/d/${d.key}`;
  const olderVersion = (d) => `<li><a href="${versionHref(d)}">v${d.version}</a>${pausedPill(d)}
      <span class="muted">· ${esc(tr("deployments.version.counts", { running: num(d.running), finished: num(d.finished) }))}
      · ${esc(fmtTime(d.deployedAt))}</span></li>`;
  // The versions a process has had stay under its row: a superseded version keeps its
  // running instances and is still somebody's to drain, but it is not a process of its
  // own, so it does not get a row of its own.
  const versionCell = (g) => {
    const older = g.versions.slice(1);
    const list = older.length
      ? `<details class="fold-sub dep-versions"><summary class="muted">${esc(trPlural("deployments.olderVersions", older.length))}</summary>
          <ul>${older.map(olderVersion).join("")}</ul></details>`
      : "";
    return `<td data-sort="${g.latest.version}" data-filter="v${g.latest.version}"><span class="chip">v${g.latest.version}</span>${list}</td>`;
  };
  const processRow = (g) => {
    const d = g.latest;
    const frozen = frozenMark(d);
    // A definition whose latest-bound decisions were frozen at its deploy does not do
    // what its binding reads (ADR-0423); this row is where its owner redeploys it.
    const frozenPill = frozen
      ? ` <span class="pill${frozen.behind ? " warn" : ""} frozen-mark" title="${esc(frozen.title)}">${esc(frozen.label)}</span>`
      : "";
    const inactive = d.active === false;
    const items = [
      { label: tr("deployments.row.openModeler"), icon: "✎", href: `#/modeler/d/${d.key}` },
      ...(operator ? [
        { label: tr("deployments.row.instances"), icon: "▶", href: `#/operations/p/${d.key}` },
        { label: tr(inactive ? "home.activate" : "home.deactivate"), icon: inactive ? "▶" : "⏸",
          act: "dep-toggle", data: { key: d.key, inactive: inactive ? "1" : "0" } },
      ] : []),
      ...(canWrite && mayUse("modeler") ? [
        { sep: true },
        { label: tr("common.delete"), icon: "🗑", act: "dep-delete", danger: true, data: { pid: g.processId } },
      ] : []),
    ];
    return `<tr data-process="${esc(g.processId)}">
    <td data-filter="${esc((d.name || "") + " " + g.processId)}"><div class="artifact-name"><span class="mi-icon">⚙</span><a href="#/modeler/d/${encodeURIComponent(d.key)}"><b>${esc(d.name || g.processId)}</b></a>${starButton("process", g.processId)}${frozenPill}${grantHint(id, grantsByProcess.get(g.processId))}</div>
      <div class="muted" style="font-size:12px; padding-left:26px">${esc(g.processId)}</div></td>
    ${versionCell(g)}
    ${stateCell(d)}
    <td class="muted" data-sort="${g.running ?? -1}">${num(g.running)}</td>
    <td class="muted" data-sort="${g.finished ?? -1}">${num(g.finished)}</td>
    <td class="muted" data-sort="${d.deployedAt || 0}">${esc(fmtTime(d.deployedAt))}</td>
    <td class="row-actions">${dropdown("⋯", "icon-btn", items)}</td>
  </tr>`;
  };

  const processes = groupDeployedProcesses(view.definitions);

  // Start grants (ADR-0516, MFE1A): an administrator sees, beside a process, that
  // somebody may start it themselves, with a link to the Console page where that is
  // decided. Read-only and for administrators alone — owners and editors work in this
  // view, and a grant is not theirs. Its request failing costs the mark, not the tab.
  let grantsByProcess = new Map(), grantHint = () => "";
  if (!ungrouped && AUTH.enabled && mayUse("admin")) {
    try {
      const [{ grantHint: hint }, grants] = await Promise.all([
        import("./startgrants.js"),
        api("GET", `/api/v1/applications/${encodeURIComponent(id)}/start-grants`),
      ]);
      grantsByProcess = new Map(((grants && grants.items) || []).map((g) => [g.processId, g]));
      grantHint = hint;
    } catch { /* no mark: the deployments still render */ }
  }

  // Deployment targets (ADR-0129): what each peer server runs for this
  // application. Fetched separately from the local view because it makes an
  // outbound call per bound target — a peer being slow or down must not delay or
  // empty the rest of the page, so a failure here renders as an unreachable row.
  let targets = [];
  try {
    if (!ungrouped) targets = await api("GET", `/api/v1/applications/${encodeURIComponent(id)}/targets`);
  } catch { /* best-effort: the local view still renders without the target section */ }

  const targetRow = (t) => {
    // Three distinct states, because they mean different things operationally:
    // never shipped there, shipped and answering, shipped and not answering.
    let state, detail;
    if (!t.bound) {
      state = `<span class="pill">${esc(tr("deployments.target.notDeployed"))}</span>`;
      detail = `<span class="muted">—</span>`;
    } else if (t.reachable) {
      state = `<span class="pill ok">${esc(tr("deployments.target.live"))}</span>`;
      detail = `<span class="chip">v${t.version || "?"}</span>`;
    } else {
      state = `<span class="pill err">${esc(tr("deployments.target.unreachable"))}</span>`;
      detail = `<span class="muted" title="${esc(t.error || "")}">${esc(t.error || tr("deployments.target.noAnswer"))}</span>`;
    }
    return `<tr${t.bound ? "" : ' class="muted-row"'}>
      <td><div class="artifact-name"><span class="mi-icon">🛰</span><b>${esc(t.targetName)}</b></div>
        <div class="muted" style="font-size:12px; padding-left:26px">${esc(t.baseUrl)}</div></td>
      <td>${state}</td>
      <td>${detail}</td>
      <td class="muted">${t.reachable ? t.running : "—"}</td>
      <td class="muted">${t.reachable ? t.finished : "—"}</td>
    </tr>`;
  };

  // Each of the tab's lists folds away under its heading (sectionHead), remembered per
  // browser rather than per application: a long release history is folded once, not
  // once for every application it is opened in.
  const targetsSection = targets.length ? `
    ${sectionHead("appdep-targets", esc(tr("deployments.targets")), trPlural("deployments.targets.count", targets.length))}
    ${sectionBody("appdep-targets")}
    <div class="card" style="padding:0">
      <table>
        <thead><tr><th>${esc(tr("deployments.th.target"))}</th><th>${esc(tr("deployments.th.state"))}</th><th>${esc(tr("deployments.th.version"))}</th><th>${esc(tr("deployments.th.running"))}</th><th>${esc(tr("deployments.th.finished"))}</th></tr></thead>
        <tbody>${targets.map(targetRow).join("")}</tbody>
      </table>
    </div>
    </div>` : "";

  const relRow = (r) => `<tr>
    <td><span class="chip">v${r.version}</span></td>
    <td class="muted" data-sort="${r.publishedAt || 0}">${esc(fmtTime(r.publishedAt))}</td>
    <td class="muted">${(r.members || []).length}</td>
    <td class="muted">${esc(r.note || "—")}</td>
    <td class="row-actions"><button class="btn ghost sm" data-architecture="${r.version}" title="${esc(tr("deployments.architectureTitle"))}">${esc(tr("deployments.architecture"))}</button>${targets.length
      ? ` <button class="btn ghost sm" data-promote="${r.version}" title="${esc(tr("deployments.promoteTitle"))}">${esc(tr("deployments.promote"))}</button>`
      : ""}</td>
  </tr>`;

  host.innerHTML = `
    <div class="card" style="margin-bottom:16px">
      <div class="stats">
        ${ungrouped ? "" : `<div class="stat"><b>${view.version ? "v" + view.version : "—"}</b><span>${esc(tr("deployments.stat.published"))}</span></div>`}
        <div class="stat"><b>${view.processes}</b><span>${esc(trPlural("deployments.stat.processes", view.processes))}</span></div>
        <div class="stat"><b>${num(view.running)}</b><span>${esc(tr("deployments.stat.running"))}</span></div>
        <div class="stat"><b>${num(view.finished)}</b><span>${esc(tr("deployments.stat.finished"))}</span></div>
      </div>
    </div>
    ${sectionHead("appdep-definitions", esc(tr("deployments.processes")), trPlural("deployments.processes.count", processes.length))}
    ${sectionBody("appdep-definitions")}
    <div class="card" style="padding:0" id="pd-processes">
      <table>
        <thead><tr><th>${esc(tr("deployments.th.process"))}</th><th>${esc(tr("deployments.th.version"))}</th><th>${esc(tr("deployments.th.state"))}</th><th>${esc(tr("deployments.th.running"))}</th><th>${esc(tr("deployments.th.finished"))}</th><th>${esc(tr("deployments.th.deployed"))}</th><th></th></tr></thead>
        <tbody>${processes.map(processRow).join("") ||
          `<tr><td colspan="7" class="empty">${ungrouped
            ? esc(tr("deployments.emptyUngrouped"))
            : tr("deployments.empty", { publish: esc(tr("application.publish")) })}</td></tr>`}</tbody>
      </table>
    </div>
    </div>
    ${targetsSection}
    ${ungrouped ? "" : `${sectionHead("appdep-releases", esc(tr("deployments.releases")), trPlural("deployments.releases.count", releases.length))}
    ${sectionBody("appdep-releases")}
    <div class="card" style="padding:0" id="pd-releases">
      <table>
        <thead><tr><th>${esc(tr("deployments.th.version"))}</th><th>${esc(tr("deployments.th.published"))}</th><th>${esc(tr("deployments.th.artifacts"))}</th><th>${esc(tr("deployments.th.note"))}</th><th></th></tr></thead>
        <tbody>${releases.map(relRow).join("") ||
          `<tr><td colspan="5" class="empty">${esc(tr("deployments.releasesEmpty"))}</td></tr>`}</tbody>
      </table>
    </div>
    </div>`}`;

  wireSections(host);
  onMenuAction(host, (act, b) => {
    if (act === "dep-toggle") toggleProcessActive(Number(b.dataset.key), b.dataset.inactive === "1", reload);
    if (act === "dep-delete") deleteProcess(b.dataset.pid, processes, reload);
  });
  for (const b of host.querySelectorAll("button[data-promote]"))
    b.addEventListener("click", () => promoteRelease(id, Number(b.dataset.promote), targets));
  for (const b of host.querySelectorAll("button[data-architecture]"))
    b.addEventListener("click", () => openReleaseArchitecture(id, view.name, Number(b.dataset.architecture)));
  // This pane loads lazily on its first open, long after the route enhanced the view's
  // tables — without this its lists would be the only ones with no sorting or filters.
  enhanceViewTables();
}

// openReleaseArchitecture shows one release's architecture sketch (ADR-0471): the SVG
// the server rendered from the snapshot the release carries, and the two files a
// reader takes away. The picture is the server's rendering, not one drawn here, so the
// dialog shows exactly what a download contains — and it is shown through an <img>,
// where an SVG cannot run anything even if a label in it tried to.
async function openReleaseArchitecture(appID, appName, version) {
  const base = `/api/v1/applications/${encodeURIComponent(appID)}/releases/${version}/architecture`;
  let info;
  try {
    info = await api("GET", base);
  } catch (e) { toast(e.message, "err"); return; }
  // One checkbox per layer the release records (ADR-0495
  // §3); the answer's own default is what is ticked first.
  const recorded = (info.layers && info.layers.recorded) || ["application"];
  let shown = (info.layers && info.layers.shown) || recorded;
  const layerNames = {
    strategy: tr("deployments.architecture.layer.strategy"),
    business: tr("deployments.architecture.layer.business"),
    application: tr("deployments.architecture.layer.application"),
    data: tr("deployments.architecture.layer.data"),
    technology: tr("deployments.architecture.layer.technology"),
  };
  const file = `architecture-${(appName || "application").replace(/[^A-Za-z0-9._-]+/g, "-")}-v${version}`;
  // The same release in Panorama's starmap, every recorded layer to show, hide and drill
  // into (ADR-0495 §4). Offered to whoever can open this dialog, which is whoever may
  // read the release: see viewPanoramaStarmap for why the route lets them in.
  const lensHref = `#/panorama/starmap?release=${encodeURIComponent(appID)}/${encodeURIComponent(version)}`;

  const ov = document.createElement("div");
  ov.className = "modal-ov";
  ov.innerHTML = `
    <div class="modal" role="dialog" aria-modal="true" aria-label="${esc(tr("deployments.architecture.title", { version }))}" style="width:min(1180px, 96vw)">
      <div class="modal-head">
        <h2>${esc(tr("deployments.architecture.title", { version }))}</h2>
        <button type="button" class="icon-btn" data-x aria-label="${esc(tr("common.close"))}" title="${esc(tr("common.close"))}">✕</button>
      </div>
      ${recorded.length > 1 ? `<div class="row" data-layers style="gap:16px; padding:8px 16px 0">
        <span class="muted small">${esc(tr("deployments.architecture.layers"))}</span>
        ${recorded.map((l) => `<label class="field inline" style="margin:0"><input type="checkbox" value="${esc(l)}"${shown.includes(l) ? " checked" : ""}> ${esc(layerNames[l] || l)}</label>`).join("")}
      </div>` : ""}
      <div class="modal-body" style="overflow:auto; background:#fff">
        <img alt="${esc(tr("deployments.architecture.alt", { version }))}" style="display:block; max-width:100%; height:auto">
      </div>
      <div class="modal-foot">
        <span class="muted small">${esc(tr("deployments.architecture.foot"))}</span>
        <a class="btn ghost" data-panorama href="${esc(lensHref)}" title="${esc(tr("deployments.architecture.panoramaTitle"))}">${esc(tr("deployments.architecture.panorama"))}</a>
        <a class="btn ghost" data-xml download="${esc(file)}.xml" title="${esc(tr("deployments.architecture.xmlTitle"))}">ArchiMate (.xml)</a>
        <a class="btn" data-svg download="${esc(file)}.svg" title="${esc(tr("deployments.architecture.svgTitle"))}">${esc(tr("deployments.architecture.svg"))}</a>
      </div>
    </div>`;
  document.body.appendChild(ov);

  const img = ov.querySelector("img");
  let url = null;
  // render draws the picture for the ticked layers, and points both downloads at the
  // same selection, so what is saved is what is on the screen.
  const render = async () => {
    const q = "?layers=" + encodeURIComponent(shown.join(","));
    let svg;
    try {
      svg = await api("GET", base + ".svg" + q);
    } catch (e) { toast(e.message, "err"); return; }
    if (url) URL.revokeObjectURL(url);
    url = URL.createObjectURL(new Blob([svg], { type: "image/svg+xml" }));
    img.src = url;
    ov.querySelector("[data-xml]").href = base + ".xml" + q;
    ov.querySelector("[data-svg]").href = base + ".svg" + q;
  };
  for (const box of ov.querySelectorAll("[data-layers] input")) {
    box.addEventListener("change", () => {
      const picked = [...ov.querySelectorAll("[data-layers] input")].filter((b) => b.checked).map((b) => b.value);
      if (!picked.length) {
        box.checked = true;
        toast(tr("deployments.architecture.needLayer"), "err");
        return;
      }
      shown = picked;
      render();
    });
  }
  await render();

  const close = () => { ov.remove(); if (url) URL.revokeObjectURL(url); document.removeEventListener("keydown", onKey); };
  const onKey = (e) => { if (e.key === "Escape") close(); };
  document.addEventListener("keydown", onKey);
  ov.addEventListener("mousedown", (e) => { if (e.target === ov) close(); });
  ov.querySelector("[data-x]").addEventListener("click", close);
  // The link navigates; the dialog is the page's, not the route's, so it would stay
  // open over the starmap unless it is closed on the way out.
  ov.querySelector("[data-panorama]").addEventListener("click", close);
}

// promoteRelease ships an existing release to a chosen target (ADR-0129). The
// release is already frozen, so this sends exactly what was published — the user
// picks *where*, never *what*. Results come back per target, so a refusal by one
// peer is reported as that peer's, not as a failed action.
async function promoteRelease(appID, version, targets) {
  const picked = await openPickModal({
    title: tr("deployments.promote.title", { version }),
    label: tr("deployments.promote.label"),
    options: targets.map((t) => ({ value: t.targetId, label: t.targetName })),
    okLabel: tr("deployments.promote.ok"),
    hint: tr("deployments.promote.hint"),
  });
  if (!picked) return;
  const pick = targets.find((t) => t.targetId === picked.option.value);
  if (!pick) { toast(tr("deployments.promote.noTarget"), "err"); return; }

  try {
    const res = await api("POST",
      `/api/v1/applications/${encodeURIComponent(appID)}/releases/${version}/promote`,
      { targetIds: [pick.targetId] });
    const r = (res.results || [])[0];
    if (r && r.ok) toast(tr("deployments.promote.done", { version, target: pick.targetName }), "ok");
    else toast(`${pick.targetName}: ${(r && r.error) || tr("deployments.promote.failedHere")}`, "err");
  } catch (e) {
    toast(tr("deployments.promote.failed", { error: e.message }), "err");
  }
  await renderAppDeployments(appID);
}

async function deleteDraft(processId, reload) {
  if (!window.confirm(tr("artifact.draft.confirmDelete", { id: processId }))) return;
  try {
    await api("DELETE", `/api/v1/drafts/${encodeURIComponent(processId)}`);
    toast(tr("artifact.draft.deleted", { id: processId }), "ok");
  } catch (e) {
    toast(tr("artifact.draft.deleteFailed", { error: e.message }), "err");
  }
  await reload();
}

// deleteProcess removes every deployed version of a process. A version the server
// refuses keeps the server's reason — it used to be replaced by a guess ("running
// instances?") that was wrong for a process a catalogue release binds. A 409 is a
// guard the forced delete overrides, so it is offered, with what it does, before
// anything is forced (ADR-0468).
async function deleteProcess(processId, groups, reload) {
  const group = groups.find((g) => g.processId === processId);
  if (!group) return;
  const n = group.versions.length;
  if (!window.confirm(tr(n > 1 ? "home.process.confirmDeleteAll" : "home.process.confirmDelete", { id: processId, n }))) return;
  let refused = [];
  for (const v of group.versions) {
    try { await api("DELETE", `/api/v1/processes/${v.key}`); }
    catch (e) { refused.push({ v, e }); }
  }
  const forcible = refused.filter((r) => r.e.status === 409);
  if (forcible.length) {
    const reasons = [...new Set(forcible.map((r) => forceReason(r.e.message)))].join("\n\n");
    const ask = `${trPlural("home.process.refused", forcible.length, { id: processId })}\n\n${reasons}\n\n` +
      tr("home.process.force");
    if (window.confirm(ask)) {
      const still = [];
      for (const r of forcible) {
        try { await api("DELETE", `/api/v1/processes/${r.v.key}?force=true`); }
        catch (e) { still.push({ v: r.v, e }); }
      }
      refused = refused.filter((r) => r.e.status !== 409).concat(still);
    }
  }
  if (refused.length) {
    toast(trPlural("home.process.deleteFailed", refused.length, { id: processId, error: forceReason(refused[0].e.message) }), "err");
  } else {
    toast(tr("home.process.deleted", { id: processId }), "ok");
  }
  await reload();
}

// toggleProcessActive activates or deactivates a deployed definition (ADR-0119). A
// deactivated process stays deployed and keeps its running instances, but no longer
// auto-starts new ones from its timer/message/signal start events. `key` is the latest
// version's definition key; `inactive` is its current state (true → the click activates).
async function toggleProcessActive(key, inactive, reload) {
  const activate = inactive; // clicking "Activate" on an inactive one activates it
  try {
    await api("PUT", `/api/v1/processes/${key}/active`, { active: activate });
    toast(tr(activate ? "home.process.activated" : "home.process.deactivated"), "ok");
  } catch (e) {
    toast(tr("home.process.toggleFailed", { error: e.message }), "err");
  }
  await reload();
}

// ---------- Applications (ADR-0034 project, reframed by ADR-0128) ----------
// These call the canonical /api/v1/applications endpoints. The pre-rename
// project paths still work as deprecated aliases for external callers, but the
// UI is on the new names. The artifact tag stays `projectId` — ADR-0128 renames
// the API/UI boundary only, not the on-disk shape.
async function createProject(reload) {
  const name = window.prompt(tr("application.namePrompt"));
  if (name == null) return; // cancelled
  const trimmed = name.trim();
  if (!trimmed) { toast(tr("application.nameRequired"), "err"); return; }
  try {
    await api("POST", "/api/v1/applications", { name: trimmed });
    toast(tr("application.created", { name: trimmed }), "ok");
  } catch (e) { toast(tr("application.createFailed", { error: e.message }), "err"); }
  await reload();
}

async function renameProject(id, current, reload) {
  const name = window.prompt(tr("application.menu.rename"), current);
  if (name == null) return;
  const trimmed = name.trim();
  if (!trimmed) { toast(tr("application.nameRequired"), "err"); return; }
  try {
    await api("PATCH", `/api/v1/applications/${encodeURIComponent(id)}`, { name: trimmed });
    toast(tr("application.renamed"), "ok");
  } catch (e) { toast(tr("application.renameFailed", { error: e.message }), "err"); }
  await reload();
}

// copyApplication copies an application into a new one on this server
// (ADR-0571) and opens the copy. The copy's processes and forms
// take ids of their own; its decisions share the source's models, which the toast
// says, because a change to such a model changes both applications.
async function copyApplication(id, current) {
  const name = window.prompt(tr("application.copy.prompt"), tr("application.copy.defaultName", { name: current }));
  if (name == null) return;
  const trimmed = name.trim();
  if (!trimmed) { toast(tr("application.nameRequired"), "err"); return; }
  let res;
  try {
    res = await api("POST", `/api/v1/applications/${encodeURIComponent(id)}/copy`, { name: trimmed });
  } catch (e) { toast(tr("application.copyFailed", { error: e.message }), "err"); return; }
  const shared = (res.sharedModels || []).length;
  toast(shared ? trPlural("application.copiedShared", shared, { name: res.name }) : tr("application.copied", { name: res.name }), "ok");
  location.hash = `#/modeler/p/${encodeURIComponent(res.applicationId)}`;
}

// deleteProject deletes an application either way
// ADR-0468 allows: keeping its contents
// as Not assigned, or with everything it owns after the server's preview of what
// that removes.
async function deleteProject(id, name, reload) {
  const path = `/api/v1/applications/${encodeURIComponent(id)}`;
  const mode = await openApplicationDeleteDialog({
    name,
    loadPreview: () => api("GET", `${path}/deletion-preview`),
  });
  if (!mode) return;
  try {
    await api("DELETE", mode === "purge" ? `${path}?purge=true` : path);
    toast(tr(mode === "purge" ? "application.deletedAll" : "application.deleted", { name }), "ok");
  } catch (e) { toast(tr("application.deleteFailed", { error: e.message }), "err"); }
  await reload();
}

// ---------- Sharing scopes (ADR-0071) ----------
// A sharing scope is a design-time access boundary on a project: private (owner
// only) or shared with named members as viewer/editor. It is only meaningful when
// auth is enforced; in single-user mode the controls are hidden and the server
// reports the caller as owner of every project, so the classic open flow is
// unchanged. Runtime/Operations isolation is out of scope for this slice.
const roleRank = (r) => ({ viewer: 1, editor: 2, owner: 3 }[r] || 0);

// visBadge renders a project's private/shared pill, or "" when auth is off (there
// is nothing to share in single-user mode).
function visBadge(p) {
  if (!AUTH.enabled) return "";
  const n = (p.members || []).length;
  if (p.visibility === "shared")
    return `<span class="pill vis shared" title="${esc(trPlural("application.vis.sharedTitle", n))}">${esc(tr("application.vis.shared"))}${n ? " · " + n : ""}</span>`;
  return `<span class="pill vis" title="${esc(tr("application.vis.privateTitle"))}">${esc(tr("application.vis.private"))}</span>`;
}

// shareProject loads the principals directory (to resolve member names and
// populate the add-picker) and opens the share dialog. The directory is readable
// by any authenticated caller (ADR-0073), so an owner needn't be an admin; if the
// fetch fails for any reason the dialog degrades to adding members by id.
async function shareProject(proj, reload) {
  let users = null, degraded = false;
  try { users = await api("GET", "/api/v1/principals"); }
  catch { degraded = true; }
  openShareModal(proj, users, degraded, reload);
}

// openShareModal renders the share dialog and wires its controls to the project
// scope endpoints. It keeps a local copy of the project, updated from each
// mutation's response so the dialog reflects server truth without a full refetch;
// closing runs reload() once to refresh the underlying page (badges and gating).
// confirmTerminateAll gates a bulk terminate behind a modal whose friction scales
// with the blast radius: a plain confirm for a small count, and a type-the-count gate
// above 50 so draining a flooded process can't be a single click. Resolves true only
// when confirmed (and, when gated, the exact count was typed).
function confirmTerminateAll(name, count) {
  const TYPE_THRESHOLD = 50;
  return new Promise((resolve) => {
    const gated = count > TYPE_THRESHOLD;
    const ov = document.createElement("div");
    ov.className = "modal-ov";
    ov.innerHTML = `
      <div class="modal confirm-modal" role="dialog" aria-modal="true" aria-label="Confirm termination">
        <div class="modal-head"><h2>Terminate ${count} running instance${count === 1 ? "" : "s"}?</h2></div>
        <div class="modal-body">
          <p class="muted" style="margin:0 0 10px">This discards each token and moves every running instance of <b>${esc(name)}</b> (across all its versions) to the finished list as <b>terminated</b>. This can't be undone.</p>
          ${gated ? `<label class="field"><span>Type <b>${count}</b> to confirm</span>
            <input id="term-all-input" type="text" inputmode="numeric" autocomplete="off" spellcheck="false" placeholder="${count}"/></label>` : ""}
        </div>
        <div class="modal-foot">
          <button class="btn neutral" data-cancel title="Cancel without terminating any instances">Cancel</button>
          <button class="btn danger" data-confirm ${gated ? "disabled" : ""} title="Terminate every running instance of this process">Terminate ${count}</button>
        </div>
      </div>`;
    document.body.appendChild(ov);
    const input = ov.querySelector("#term-all-input");
    const confirmBtn = ov.querySelector("[data-confirm]");
    const close = (ok) => { ov.remove(); document.removeEventListener("keydown", onKey); resolve(ok); };
    const onKey = (e) => { if (e.key === "Escape") close(false); };
    document.addEventListener("keydown", onKey);
    if (input) {
      input.addEventListener("input", () => { confirmBtn.disabled = input.value.trim() !== String(count); });
      input.focus();
    } else {
      confirmBtn.focus();
    }
    ov.querySelector("[data-cancel]").addEventListener("click", () => close(false));
    confirmBtn.addEventListener("click", () => { if (!confirmBtn.disabled) close(true); });
    ov.addEventListener("click", (e) => { if (e.target === ov) close(false); });
  });
}

function openShareModal(proj, users, degraded, reload) {
  let p = proj;
  const byId = new Map((users || []).map((u) => [u.id, u]));
  const nameOf = (id) => { const u = byId.get(id); return u ? u.name : id; };
  const me = AUTH.user && AUTH.user.id;

  const ov = document.createElement("div");
  ov.className = "modal-ov";
  ov.innerHTML = `
    <div class="modal share-modal" role="dialog" aria-modal="true" aria-label="${esc(tr("share.aria"))}">
      <div class="modal-head">
        <h2>${esc(tr("share.title", { name: p.name }))}</h2>
        <button type="button" class="icon-btn" data-x aria-label="${esc(tr("common.close"))}" title="${esc(tr("common.close"))}">✕</button>
      </div>
      <div class="modal-body" id="share-body"></div>
      <div class="modal-foot">
        <span class="muted small">${esc(tr("share.foot"))}</span>
        <button type="button" class="btn" data-done title="${esc(tr("share.doneTitle"))}">${esc(tr("share.done"))}</button>
      </div>
    </div>`;
  document.body.appendChild(ov);
  const body = ov.querySelector("#share-body");

  const close = () => { ov.remove(); document.removeEventListener("keydown", onKey); reload(); };
  const onKey = (e) => { if (e.key === "Escape") close(); };
  document.addEventListener("keydown", onKey);
  ov.addEventListener("mousedown", (e) => { if (e.target === ov) close(); });
  ov.querySelector("[data-x]").addEventListener("click", close);
  ov.querySelector("[data-done]").addEventListener("click", close);

  const roleSelect = (value, attrs) =>
    `<select ${attrs} class="role-sel">
       <option value="viewer"${value === "viewer" ? " selected" : ""}>${esc(tr("share.role.viewer"))}</option>
       <option value="editor"${value === "editor" ? " selected" : ""}>${esc(tr("share.role.editor"))}</option>
     </select>`;

  const renderBody = () => {
    const members = p.members || [];
    const memberIds = new Set(members.map((m) => m.ref.id));
    const eligible = (users || []).filter((u) => u.id !== p.ownerId && !memberIds.has(u.id));

    const personRow = (id, right, extra = "", isGroup = false) => `
      <div class="member-row"${extra}>
        <span class="avatar sm">${esc(initials(nameOf(id)))}</span>
        <div class="member-id">${esc(nameOf(id))}${isGroup ? ` <span class="muted">· ${esc(tr("share.group"))}</span>` : (id === me ? ` <span class="muted">(${esc(tr("share.you"))})</span>` : "")}</div>
        ${right}
      </div>`;

    const ownerRow = personRow(p.ownerId, `<span class="muted">${esc(tr("share.owner"))}</span>`);
    const memberRows = members.map((m) => personRow(
      m.ref.id,
      `${roleSelect(m.role, `data-role-for="${esc(m.ref.id)}"`)}
       <button type="button" class="icon-btn danger" data-remove="${esc(m.ref.id)}" title="${esc(tr("share.removeTitle"))}">✕</button>`,
      ` data-uid="${esc(m.ref.id)}"`,
      m.ref.type === "group",
    )).join("");

    const addControl = degraded
      ? `<div class="add-row">
           <input class="field" id="add-uid" placeholder="${esc(tr("share.userIdPlaceholder"))}" autocomplete="off">
           ${roleSelect("viewer", 'id="add-role"')}
           <button type="button" class="btn" id="add-btn" title="${esc(tr("share.addTitle"))}">${esc(tr("share.add"))}</button>
         </div>
         <p class="muted small">${esc(tr("share.directoryFailed"))}</p>`
      : eligible.length
        ? `<div class="add-row">
             <select class="field" id="add-uid">
               ${eligible.map((u) => `<option value="${esc(u.id)}">${esc(u.type === "group" ? tr("share.groupOption", { name: u.name }) : u.name)}</option>`).join("")}
             </select>
             ${roleSelect("viewer", 'id="add-role"')}
             <button type="button" class="btn" id="add-btn" title="${esc(tr("share.addTitleGroup"))}">${esc(tr("share.add"))}</button>
           </div>`
        : `<p class="muted small">${esc(tr("share.everyone"))}</p>`;

    const privateHint = p.visibility !== "shared" && members.length
      ? `<p class="muted small">${esc(tr("share.privateHint"))}</p>`
      : "";

    // Ownership can be handed to any other user (never a group — ownership is a
    // single principal). Only the owner (admin included, who reports as owner) may
    // transfer, and only when the directory loaded so targets carry real names.
    const xferTargets = (users || []).filter((u) => u.type !== "group" && u.id !== p.ownerId);
    const canTransfer = p.myRole === "owner" && !degraded && xferTargets.length > 0;
    const transferSec = canTransfer
      ? `<div class="share-sec">
           <div class="mlabel">${esc(tr("share.transfer.title"))}</div>
           <div class="add-row">
             <select class="field" id="xfer-uid">
               ${xferTargets.map((u) => `<option value="${esc(u.id)}">${esc(u.name)}</option>`).join("")}
             </select>
             <button type="button" class="btn danger" id="xfer-btn" title="${esc(tr("share.transfer.buttonTitle"))}">${esc(tr("share.transfer.button"))}</button>
           </div>
           <p class="muted small">${esc(tr("share.transfer.hint"))}${me === p.ownerId ? " " + esc(tr("share.transfer.hintSelf")) : ""}</p>
         </div>`
      : "";

    body.innerHTML = `
      <div class="share-sec">
        <div class="seg" role="group" aria-label="${esc(tr("share.visibility"))}">
          <button type="button" data-vis="private" class="${p.visibility !== "shared" ? "active" : ""}" title="${esc(tr("share.privateTitle"))}">${esc(tr("application.vis.private"))}</button>
          <button type="button" data-vis="shared" class="${p.visibility === "shared" ? "active" : ""}" title="${esc(tr("share.sharedTitle"))}">${esc(tr("application.vis.shared"))}</button>
        </div>
        ${privateHint}
      </div>
      <div class="share-sec">
        <div class="mlabel">${esc(tr("share.people"))}</div>
        ${ownerRow}${memberRows}
      </div>
      <div class="share-sec">
        <div class="mlabel">${esc(tr("share.addPeople"))}</div>
        ${addControl}
      </div>
      ${transferSec}
      ${p.myRole === "owner" ? `<div class="share-sec" id="share-activity"></div>` : ""}`;
    wire();
    refreshActivity();
  };

  // The Activity section is the grant audit log (ADR-0184): who
  // changed access to this project and when. It is owner-only on the server, so it is
  // fetched and shown only for an owner, and re-fetched after every mutation below so
  // a share/revoke/visibility change appears without reopening the dialog.
  const auditLine = (e) => {
    const who = `<b>${esc(e.actorName || e.actorId || tr("share.audit.someone"))}</b>`;
    const subj = () => esc(nameOf(e.subjectId));
    // The server records ids — a role, a visibility — and these are the words for them.
    const word = (prefix, id) => {
      const key = prefix + id;
      const s = tr(key);
      return esc(s === key ? id : s);
    };
    switch (e.action) {
      case "share": return tr("share.audit.share", { who, subject: subj(), role: word("share.role.", e.role) });
      case "unshare": return tr("share.audit.unshare", { who, subject: subj() });
      case "visibility": return tr("share.audit.visibility", { who, to: word("share.audit.vis.", e.to) });
      case "transfer": return tr("share.audit.transfer", { who, to: esc(nameOf(e.to)) });
      default: return tr("share.audit.changed", { who });
    }
  };
  const refreshActivity = async () => {
    const host = body.querySelector("#share-activity");
    if (!host) return;
    let events;
    try { events = await api("GET", `/api/v1/applications/${encodeURIComponent(p.id)}/audit`); }
    catch { host.innerHTML = ""; return; }
    // The sharing dialog shows who changed access; a change to the application's
    // constants is in the same history but belongs to the audit log, not here.
    events = (events || []).filter((e) => e.action !== "constants");
    if (!events || !events.length) {
      host.innerHTML = `<div class="mlabel">${esc(tr("share.activity"))}</div><p class="muted small">${esc(tr("share.activity.none"))}</p>`;
      return;
    }
    const rows = events.slice(0, 10).map((e) =>
      `<div class="audit-row"><span>${auditLine(e)}</span><span class="muted small">${esc(fmtTime(e.at))}</span></div>`).join("");
    const more = events.length > 10 ? `<p class="muted small">${esc(tr("share.activity.more", { n: events.length }))}</p>` : "";
    host.innerHTML = `<div class="mlabel">${esc(tr("share.activity"))}</div>${rows}${more}`;
  };

  const apply = async (fn) => { try { p = await fn(); renderBody(); } catch (e) { toast(e.message, "err"); } };
  const setVisibility = (v) => apply(() =>
    api("PATCH", `/api/v1/applications/${encodeURIComponent(p.id)}`, { visibility: v }));
  // A member ref is a user by default, or a group; resolve the type from the
  // existing member (role change) or the directory entry (fresh add), so the PUT
  // records the right kind (ADR-0180).
  const memberType = (id) => {
    const m = (p.members || []).find((x) => x.ref.id === id);
    if (m) return m.ref.type;
    const e = byId.get(id);
    return e ? e.type : "user";
  };
  const setMember = (uid, role) => uid && apply(() =>
    api("PUT", `/api/v1/applications/${encodeURIComponent(p.id)}/members/${encodeURIComponent(uid)}`, { role, type: memberType(uid) }));
  const removeMember = (uid) => apply(() =>
    api("DELETE", `/api/v1/applications/${encodeURIComponent(p.id)}/members/${encodeURIComponent(uid)}`));
  // transferOwnership hands the project to another user (ADR-0071). It is a clean
  // handoff — the previous owner keeps no access — and mostly irreversible for the
  // current owner, so it is gated behind a confirm. On success the dialog closes:
  // the caller is no longer the owner (unless admin) and the page re-gates on reload.
  const transferOwnership = async (uid) => {
    if (!uid) return;
    const name = nameOf(uid);
    const iAmOwner = me === p.ownerId;
    const msg = tr("share.transfer.confirm", { app: p.name, name }) + "\n\n" +
      tr(iAmOwner ? "share.transfer.confirmSelf" : "share.transfer.confirmOther");
    if (!window.confirm(msg)) return;
    try {
      await api("PATCH", `/api/v1/applications/${encodeURIComponent(p.id)}`, { ownerId: uid });
      toast(tr("share.transfer.done", { name }), "ok");
      close();
    } catch (e) { toast(e.message, "err"); }
  };

  function wire() {
    for (const b of body.querySelectorAll("[data-vis]"))
      b.addEventListener("click", () => { if (b.dataset.vis !== (p.visibility === "shared" ? "shared" : "private")) setVisibility(b.dataset.vis); });
    for (const s of body.querySelectorAll("[data-role-for]"))
      s.addEventListener("change", () => setMember(s.dataset.roleFor, s.value));
    for (const b of body.querySelectorAll("[data-remove]"))
      b.addEventListener("click", () => removeMember(b.dataset.remove));
    const addBtn = body.querySelector("#add-btn");
    if (addBtn) addBtn.addEventListener("click", () => {
      const uid = (body.querySelector("#add-uid").value || "").trim();
      setMember(uid, body.querySelector("#add-role").value);
    });
    const xferBtn = body.querySelector("#xfer-btn");
    if (xferBtn) xferBtn.addEventListener("click", () =>
      transferOwnership((body.querySelector("#xfer-uid").value || "").trim()));
  }

  renderBody();
}

// moveDraft reassigns a draft to another application.
async function moveDraft(processId, projectId, reload) {
  try {
    await api("PATCH", `/api/v1/drafts/${encodeURIComponent(processId)}`, { projectId });
  } catch (e) { toast(tr("artifact.draft.moveFailed", { error: e.message }), "err"); }
  await reload();
}

// pickFile opens the OS file dialog and resolves with the chosen File, or null if
// the dialog is cancelled. There is no reliable cross-browser "cancel" event, so a
// window-focus fallback resolves null shortly after the dialog closes with no
// selection.
function pickFile(accept) {
  return new Promise((resolve) => {
    const inp = document.createElement("input");
    inp.type = "file";
    if (accept) inp.accept = accept;
    inp.style.display = "none";
    let done = false;
    const finish = (f) => {
      if (done) return;
      done = true;
      window.removeEventListener("focus", onFocus, true);
      inp.remove();
      resolve(f);
    };
    const onFocus = () => setTimeout(() => finish(inp.files && inp.files[0] ? inp.files[0] : null), 300);
    inp.addEventListener("change", () => finish(inp.files && inp.files[0] ? inp.files[0] : null), { once: true });
    window.addEventListener("focus", onFocus, true);
    document.body.appendChild(inp);
    inp.click();
  });
}

// createDecision opens the decision editor on a seed model, filing what it saves
// under the application. It is the decision counterpart of the BPMN diagram entry in
// the same menu — an application can be built out of decisions with no diagram in it at
// all, and publishing it deploys them as runtime artifacts (ADR-0319).
//
// It navigates rather than opening a window over this one: a decision is edited on a
// page of its own, like a diagram and a form
// (ADR-0320).
function createDecision(projectId) {
  location.hash = projectId
    ? "#/modeler/dmn/new/p/" + encodeURIComponent(projectId)
    : "#/modeler/dmn/new";
}

// createDmnRef adds a DMN model to a project by uploading a .dmn file: the model is
// validated and stored in the local model folder, and a reference to it is created
// (ADR-0034/0050). Authoring still lives in temis — this is just "pick the model
// you exported and use it". When models come from a remote temis service (nothing
// local to upload to), it falls back to referencing the model by its handle there.
async function createDmnRef(projectId, reload) {
  const file = await pickFile(".dmn,.xml,application/xml,text/xml");
  if (!file) return;
  let up;
  try {
    const xml = await file.text();
    up = await api("POST", "/api/v1/dmn-models?name=" + encodeURIComponent(file.name), xml, true);
  } catch (e) {
    const modelRef = window.prompt(tr("artifact.model.uploadPrompt"));
    if (!modelRef || !modelRef.trim()) { toast(tr("artifact.model.notAdded", { error: e.message }), "err"); return; }
    const refName = (window.prompt(tr("artifact.ref.namePrompt"), modelRef.trim()) || modelRef).trim();
    try {
      await api("POST", "/api/v1/dmnrefs", { name: refName, modelRef: modelRef.trim(), projectId });
      toast(tr("artifact.ref.added", { name: refName }), "ok");
      await reload();
    } catch (e2) { toast(tr("artifact.ref.addFailed", { error: e2.message }), "err"); }
    return;
  }
  const name = (up.modelName || file.name.replace(/\.(dmn|xml)$/i, "") || "Decision").trim();
  const n = (up.decisions || []).length;
  try {
    await api("POST", "/api/v1/dmnrefs", { name, modelRef: up.modelRef, projectId });
    toast(trPlural("artifact.model.added", n, { name }), "ok");
  } catch (e) { toast(tr("artifact.ref.addFailed", { error: e.message }), "err"); return; }
  await reload();
}

// saveOrConfirmOverwrite runs a save that refuses to land on an id something else
// already holds, and turns that refusal into a question rather than a dead end.
//
// `save(from)` is called twice at most: first with "" — "this is new, so refuse a
// collision" — and, if the author confirms the replacement, with null, which omits the
// parameter entirely and gets the plain overwrite-by-id every non-interactive writer
// uses. Omitting it is what lets the retry work without the caller having to know the
// id inside the file: the server reads it from the document either way.
//
// Importing a file whose id already exists is not by itself a mistake — it is usually a
// corrected export of the same artifact. What it must never be is silent, which is what
// it was: you picked a file and the draft or form you already had was gone
// (ADR-0222).
// Declining the replacement returns null — not an error, since keeping what was there
// is a perfectly good outcome — so the caller reports it as a cancellation rather than
// a failure.
async function saveOrConfirmOverwrite(save, question) {
  try {
    return await save("");
  } catch (e) {
    if (e.status !== 409) throw e;
    if (!window.confirm(`${e.message}\n\n${question}`)) return null;
    return await save(null);
  }
}

// importArtifact imports a BPMN diagram, DMN model, or form from an uploaded file and
// files it into the given project ("" = ungrouped). The kind is detected from the
// extension and, for an ambiguous .xml, from the root element's namespace: a BPMN
// diagram is saved as a draft (the backend derives its process id/name), a DMN model
// is uploaded and referenced (the createDmnRef two-step), and a form-js .form/.json is
// saved as a form. The list is refreshed on success.
async function importArtifact(projectId, reload) {
  const file = await pickFile(".bpmn,.dmn,.form,.xml,.json,application/xml,text/xml,application/json");
  if (!file) return;
  const ext = (file.name.split(".").pop() || "").toLowerCase();
  const base = file.name.replace(/\.[^.]+$/, "");
  let text;
  try { text = await file.text(); } catch (e) { toast(tr("import.failed", { error: e.message }), "err"); return; }
  try {
    // Form — a form-js JSON schema (.form, or a .json whose object carries components).
    if (ext === "form" || ext === "json") {
      let schema;
      try { schema = JSON.parse(text); } catch { throw new Error(tr("import.notJson")); }
      if (!schema || typeof schema !== "object" || Array.isArray(schema)) throw new Error(tr("import.notForm"));
      if (!Array.isArray(schema.components)) throw new Error(tr("import.notFormJs"));
      const id = (typeof schema.id === "string" && schema.id.trim()) || ("form-" + Date.now().toString(36) + Math.random().toString(36).slice(2, 6));
      const name = (typeof schema.name === "string" && schema.name.trim()) || base || id;
      // "from" empty says this is a new form, so an id something already holds comes
      // back 409 instead of quietly replacing that form
      // (ADR-0222). Importing a file over a form you already have
      // is a real intent — a corrected export of the same form — so it is offered by
      // name rather than refused; it is just never the default.
      const savedForm = await saveOrConfirmOverwrite(
        (from) => api("POST", "/api/v1/forms",
          from === null ? { id, name, schema, projectId } : { id, name, schema, projectId, from }),
        tr("import.formExists", { id }));
      if (!savedForm) { toast(tr("import.formKept", { id })); return; }
      toast(tr("import.formDone", { name }), "ok");
      await reload();
      return;
    }
    // DMN — an explicit .dmn, or an .xml in the DMN namespace. Upload the model, then
    // reference it (mirrors createDmnRef; the dedicated DMN item keeps the remote-temis
    // fallback for setups with no local model store).
    if (ext === "dmn" || (ext !== "bpmn" && /spec\/DMN\//i.test(text))) {
      const up = await api("POST", "/api/v1/dmn-models?name=" + encodeURIComponent(file.name), text, true);
      const name = (up.modelName || base || "Decision").trim();
      await api("POST", "/api/v1/dmnrefs", { name, modelRef: up.modelRef, projectId });
      const n = (up.decisions || []).length;
      toast(trPlural("import.dmnDone", n, { name }), "ok");
      await reload();
      return;
    }
    // BPMN — save the diagram as a draft; the backend rejects XML with no <process id>.
    // BPMN-DI is optional in the standard, so a file may carry no layout at all; the
    // backend lays one out on the way in and says so, and the author is told rather than
    // left to assume the arrangement in front of them is the one their file described.
    const draftPath = (from) => {
      const q = [];
      if (from !== null) q.push("from=" + encodeURIComponent(from));
      if (projectId) q.push("projectId=" + encodeURIComponent(projectId));
      return "/api/v1/drafts" + (q.length ? "?" + q.join("&") : "");
    };
    const d = await saveOrConfirmOverwrite(
      (from) => api("POST", draftPath(from), text, true),
      tr("import.draftExists"));
    if (!d) { toast(tr("import.draftKept")); return; }
    toast(tr(d.layoutGenerated ? "import.diagramLaidOut" : "import.diagramDone", { name: d.name || d.processId }), "ok");
    await reload();
  } catch (e) {
    toast(tr("import.failed", { error: e.message }), "err");
  }
}

// importMIM converts a Microsoft Identity Manager (MIM/FIM) XOML workflow — or an
// Export-FIMConfig XML, which may embed several — into BPMN drafts via POST
// /api/v1/imports/mim, then shows the per-node conversion report. The import
// lands as drafts (never a deploy); constructs without a faithful BPMN mapping
// are preserved in atlas:mimSource and flagged for review in the report.
//
// The server refuses with 409 rather than landing on a process id something else
// already holds — a draft it would replace, or a deployed process whose running
// instances a later deploy of this model would strand (ADR-0222: no unwanted
// overwrites, and never silently). What it answers with is the impact, which is
// what the dialog below shows before asking.
async function importMIM(projectId, reload) {
  const file = await pickFile(".xoml,.xml,application/xml,text/xml");
  if (!file) return;
  let text;
  try { text = await file.text(); } catch (e) { toast(tr("import.failed", { error: e.message }), "err"); return; }
  const base = file.name.replace(/\.[^.]+$/, "");
  const path = (overwrite) => "/api/v1/imports/mim?name=" + encodeURIComponent(base) +
    (projectId ? "&projectId=" + encodeURIComponent(projectId) : "") +
    (overwrite ? "&overwrite=true" : "");

  let res;
  try {
    res = await api("POST", path(false), text, true);
  } catch (e) {
    if (e.status !== 409 || !e.body || !Array.isArray(e.body.impacts)) {
      toast(tr("import.mim.failed", { error: e.message }), "err");
      return;
    }
    if (!(await confirmMIMOverwrite(e.body, file.name))) {
      toast(tr("import.mim.cancelled"), "");
      return;
    }
    try { res = await api("POST", path(true), text, true); }
    catch (e2) { toast(tr("import.mim.failed", { error: e2.message }), "err"); return; }
  }

  const drafts = res.drafts || [];
  const totals = drafts.reduce((a, d) => ({
    native: a.native + (d.report ? d.report.native : 0),
    preserved: a.preserved + (d.report ? d.report.preserved : 0),
    manualReview: a.manualReview + (d.report ? d.report.manualReview : 0),
  }), { native: 0, preserved: 0, manualReview: 0 });
  const what = drafts.length > 1
    ? tr("import.mim.workflows", { n: drafts.length })
    : tr("import.mim.one", { name: res.name || res.processId });
  toast(tr("import.mim.done", { what, native: totals.native, preserved: totals.preserved, review: totals.manualReview }), "ok");
  if (reload) await reload();
  showMIMReport(res);
}

// confirmMIMOverwrite shows what the import would land on and asks whether to go
// through with it. It resolves true only on an explicit Overwrite.
//
// It is a modal rather than a window.confirm because the answer is not one line:
// a deployed process with running instances turns "an id is taken" into "these
// instances could not be migrated onto this model", and that is the part somebody
// needs to read before deciding.
function confirmMIMOverwrite(conflict, fileName) {
  return new Promise((resolve) => {
    const ov = document.createElement("div");
    ov.className = "modal-ov";
    ov.innerHTML = `
      <div class="modal" role="dialog" aria-modal="true" aria-label="${esc(tr("import.mim.overwrite.aria"))}" style="max-width:760px">
        <div class="modal-head"><h2>${esc(tr("import.mim.overwrite.title"))}</h2></div>
        <div class="modal-body">
          <p class="muted" style="margin:0 0 10px">${esc(trPlural("import.mim.overwrite.intro", conflict.impacts.length, { file: fileName || tr("import.mim.overwrite.theFile") }))}</p>
          <div style="max-height:52vh; overflow:auto">${conflict.impacts.map(mimImpactCard).join("")}</div>
        </div>
        <div class="modal-foot">
          <button class="btn neutral" data-cancel title="${esc(tr("import.mim.overwrite.cancelTitle"))}">${esc(tr("common.cancel"))}</button>
          <button class="btn danger" data-ok title="${esc(tr("import.mim.overwrite.okTitle"))}">${esc(tr("import.mim.overwrite.ok"))}</button>
        </div>
      </div>`;
    document.body.appendChild(ov);
    const close = (answer) => { ov.remove(); document.removeEventListener("keydown", onKey); resolve(answer); };
    const onKey = (e) => { if (e.key === "Escape") close(false); };
    document.addEventListener("keydown", onKey);
    ov.querySelector("[data-cancel]").addEventListener("click", () => close(false));
    ov.querySelector("[data-ok]").addEventListener("click", () => close(true));
    ov.addEventListener("click", (e) => { if (e.target === ov) close(false); });
  });
}

// mimImpactCard renders one process id's impact: the draft that would be
// replaced, the deployed version sharing the id, and — the part that matters —
// which of that version's elements the imported model no longer has, because a
// running instance can only be migrated onto an element whose id it finds again.
function mimImpactCard(i) {
  const rows = [];
  if (i.draft) {
    const where = i.draft.projectId ? tr("import.mim.impact.inProject", { project: esc(i.draft.projectId) }) : "";
    rows.push(`<li>${tr("import.mim.impact.draft", { name: esc(i.draft.name || i.processId), at: esc(fmtTime(i.draft.savedAt)), where })}</li>`);
  }
  const d = i.deployed;
  if (d) {
    rows.push(`<li>${trPlural("import.mim.impact.deployed", d.activeInstances, { version: d.version, at: esc(fmtTime(d.deployedAt)) })}</li>`);
    const dropped = d.droppedElements || [];
    if (dropped.length) {
      rows.push(`<li>${tr("import.mim.impact.kept", {
        kept: d.keptElements,
        total: d.keptElements + dropped.length,
        list: dropped.slice(0, 12).map((e) => `<code>${esc(e)}</code>`).join(", "),
        more: dropped.length > 12 ? tr("import.mim.impact.more", { n: dropped.length - 12 }) : "",
      })}</li>`);
    }
    if ((d.droppedDataObjects || []).length) {
      rows.push(`<li>${tr("import.mim.impact.dataObjects", { list: d.droppedDataObjects.map((e) => `<code>${esc(e)}</code>`).join(", ") })}</li>`);
    }
  }
  const risk = d && d.activeInstances > 0 && (d.droppedElements || []).length
    ? `<div class="warn-note">${esc(trPlural("import.mim.impact.risk", d.activeInstances, { version: d.version, dropped: (d.droppedElements || []).length }))}</div>`
    : "";
  return `<div style="margin:0 0 14px"><div style="font-weight:600"><code>${esc(i.processId)}</code>${i.name && i.name !== i.processId ? ` — ${esc(i.name)}` : ""}</div>
    <ul class="muted" style="margin:6px 0 0; padding-left:18px">${rows.join("")}</ul>${risk}</div>`;
}

// showMIMReport renders the conversion report as a modal: any document-level
// warning, then one row per worksheet item with a status badge (native /
// preserved / manual-review), the node it belongs to, the source activity and a
// reviewer note, plus a shortcut to open a freshly created draft in the Modeler.
// Items outnumber nodes — a decoded row of a MIMWAL table is its own item,
// because it is its own read or write to re-express.
//
// An Export-FIMConfig export can hold several workflows, so the report is per
// draft: one section each, and one "Open" per section rather than a single
// destination that would be arbitrary.
function showMIMReport(res) {
  const drafts = res.drafts && res.drafts.length
    ? res.drafts
    : [{ processId: res.processId, name: res.name, report: res.report, impact: null }];
  const color = (s) => ({ "native": "#1a7f37", "preserved": "#6a737d", "manual-review": "#9a6700" }[s] || "#6a737d");
  const statusLabel = { "native": "import.mim.status.native", "preserved": "import.mim.status.preserved", "manual-review": "import.mim.status.manualReview" };
  const badge = (s) => `<span style="display:inline-block;padding:1px 8px;border-radius:10px;font-size:11px;color:#fff;white-space:nowrap;background:${color(s)}">${esc(statusLabel[s] ? tr(statusLabel[s]) : s)}</span>`;

  const section = (d) => {
    const r = d.report || { native: 0, preserved: 0, manualReview: 0, notes: [] };
    // Document-level warnings belong to no node — an input the converter had to
    // repair, or workflows it could not read — so they go above the table.
    const warnings = (r.warnings || []).length
      ? `<div class="warn-note">${(r.warnings || []).map((w) => esc(w)).join("<br>")}</div>` : "";
    // What MIM knows about the workflow and the XOML does not say.
    const src = d.source || {};
    const facts = [
      src.requestPhase ? tr("import.mim.report.requestPhase", { value: esc(src.requestPhase) }) : "",
      src.runOnPolicyUpdate ? tr("import.mim.report.policyUpdate", { value: esc(src.runOnPolicyUpdate) }) : "",
      src.description ? esc(src.description) : "",
    ].filter(Boolean).join(" · ");
    const replaced = d.impact && (d.impact.draft || d.impact.deployed)
      ? `<p class="muted" style="margin:0 0 10px">${esc(tr("import.mim.report.replaced"))}</p>` : "";
    const rows = (r.notes || []).map((n) =>
      `<tr><td>${badge(n.status)}</td><td><code>${esc(n.nodeId)}</code></td><td>${esc(n.kind)}</td><td>${esc(n.activity)}</td><td class="muted">${esc(n.detail || "")}</td></tr>`).join("");
    return `<section style="margin:0 0 18px">
      <h3 style="margin:0 0 4px; font-size:14px">${esc(d.name || d.processId)} <code class="muted">${esc(d.processId)}</code></h3>
      ${facts ? `<p class="muted" style="margin:0 0 6px">${facts}</p>` : ""}
      ${replaced}
      <p class="muted" style="margin:0 0 8px">${tr("import.mim.report.counts", { native: r.native, preserved: r.preserved, review: r.manualReview })}</p>
      ${warnings}
      <table><thead><tr><th>${esc(tr("import.mim.report.th.status"))}</th><th>${esc(tr("import.mim.report.th.node"))}</th><th>${esc(tr("import.mim.report.th.kind"))}</th><th>${esc(tr("import.mim.report.th.activity"))}</th><th>${esc(tr("import.mim.report.th.note"))}</th></tr></thead>
        <tbody>${rows || `<tr><td colspan="5" class="muted">${esc(tr("import.mim.report.nothing"))}</td></tr>`}</tbody></table>
      <p style="margin:8px 0 0"><button class="btn neutral" data-open="${esc(d.processId)}" title="${esc(tr("import.mim.report.openTitle"))}">${esc(tr("import.mim.report.open"))}</button></p>
    </section>`;
  };

  const ov = document.createElement("div");
  ov.className = "modal-ov";
  ov.innerHTML = `
    <div class="modal" role="dialog" aria-modal="true" aria-label="${esc(tr("import.mim.report.aria"))}" style="max-width:860px">
      <div class="modal-head"><h2>${esc(tr("import.mim.report.title", { what: drafts.length > 1 ? tr("import.mim.workflows", { n: drafts.length }) : drafts[0].name || drafts[0].processId }))}</h2></div>
      <div class="modal-body"><div style="max-height:62vh; overflow:auto">${drafts.map(section).join("")}</div></div>
      <div class="modal-foot"><button class="btn" data-close title="${esc(tr("import.mim.report.closeTitle"))}">${esc(tr("common.close"))}</button></div>
    </div>`;
  document.body.appendChild(ov);
  const close = () => { ov.remove(); document.removeEventListener("keydown", onKey); };
  const onKey = (e) => { if (e.key === "Escape") close(); };
  document.addEventListener("keydown", onKey);
  ov.querySelector("[data-close]").addEventListener("click", close);
  ov.querySelectorAll("[data-open]").forEach((b) => b.addEventListener("click", () => {
    close();
    location.hash = "#/modeler/draft/" + encodeURIComponent(b.getAttribute("data-open"));
  }));
  ov.addEventListener("click", (e) => { if (e.target === ov) close(); });
}
// a "New worker" inline form and per-row Edit / Enable-Disable / Delete. Each
// change hits the worker API, which rebuilds the runtime registry, then the page
// re-renders. Only a token *reference* is ever entered — never a secret value
// (ADR-0041).
function wireWorkerManagement(workers) {
  const reload = () => viewConsoleWorkers();
  const slot = document.getElementById("worker-form-slot");
  const newBtn = document.getElementById("new-worker");
  if (newBtn && slot) {
    newBtn.addEventListener("click", () => {
      // A form left open in a section folded since is shown again, not closed unseen.
      const folded = document.getElementById("sec-workers-configured")?.hidden;
      openSection("workers-configured");
      if (slot.dataset.open === "1") {
        if (!folded) { slot.innerHTML = ""; slot.dataset.open = ""; }
        return;
      }
      slot.dataset.open = "1";
      slot.innerHTML = `<form class="worker-form" style="display:flex;flex-wrap:wrap;gap:8px;align-items:end;margin:4px 0 14px">
        <label class="field" for="wf-kind" style="margin:0"><span>Worker type<span data-help="kind"></span></span><select name="kind"><option value="temis">temis</option><option value="clio">clio</option><option value="mail">mail</option><option value="sharepoint">sharepoint</option><option value="sharepointserver">sharepointserver</option><option value="remedy">remedy</option><option value="jira">jira</option><option value="googlesheets">Google Sheets</option><option value="discord">Discord</option><option value="s3">S3 object storage</option><option value="entra">entra</option><option value="exchange">Microsoft Exchange</option><option value="teamsphone">Microsoft Teams Phone</option><option value="googlecontacts">Google Contacts</option><option value="calendar">Calendar booking</option><option value="carddav">CardDAV contacts</option><option value="wikiwikibangbang">wikiwikibangbang</option><option value="atlasreport">Atlas report</option><option value="mcp">MCP tool</option><option value="ad">Active Directory</option><option value="agent">AI agent model</option><option value="cloudevents">CloudEvents endpoint</option><option value="postgres">PostgreSQL</option><option value="mariadb">MariaDB</option><option value="mssql">Microsoft SQL Server</option></select></label>
        <label class="field provider-field" for="wf-provider" style="margin:0"><span><span class="provider-label">Provider</span><span data-help="provider"></span></span><select id="wf-provider" name="provider"></select></label>
        <label class="field" for="wf-name" style="margin:0;flex:1 1 160px"><span>Name<span data-help="name"></span></span><input id="wf-name" name="name" placeholder="risk-service" required/></label>
        <label class="field endpoint-field" for="wf-endpoint" style="margin:0;flex:1 1 200px"><span>Endpoint<span data-help="endpoint"></span></span><input id="wf-endpoint" name="endpoint" placeholder="https://temis.internal" required/></label>
        <label class="field mail-only" for="wf-sender" style="margin:0;flex:1 1 180px"><span>Sender<span data-help="sender"></span></span><input id="wf-sender" name="sender" placeholder="bot@example.com"/></label>
        <label class="field mailbox-field" for="wf-mailbox" style="margin:0;flex:1 1 200px"><span>IMAP endpoint (optional)<span data-help="mailboxEndpoint"></span></span><input id="wf-mailbox" name="mailboxEndpoint" placeholder="imaps://imap.example.com:993"/></label>
        <label class="field scanner-field" for="wf-scanner" style="margin:0;flex:1 1 200px"><span>Malware scanner (optional)<span data-help="scanner"></span></span><input id="wf-scanner" name="scanner" placeholder="clamd://clamav.internal:3310"/></label>
        <label class="field model-field" for="wf-model" style="margin:0;flex:1 1 180px"><span>Default model<span data-help="model"></span></span><input id="wf-model" name="model"/></label>
        <label class="field tools-field" for="wf-tools" style="margin:0;flex:1 1 100%;display:none"><span>Permitted tools<span data-help="tools"></span></span><textarea id="wf-tools" name="tools" rows="4" spellcheck="false" placeholder="search_issues natural reversible&#10;create_incident none irreversible"></textarea></label>
        <label class="field sql-only" for="wf-connstr" style="margin:0;flex:1 1 100%"><span>Connection string<span data-help="connectionString"></span></span><input id="wf-connstr" name="connectionString" type="password" autocomplete="new-password"/></label>
        <label class="field credref-field" for="wf-credref" style="margin:0;flex:1 1 180px"><span><span class="credref-label">Token reference (optional)</span><span data-help="credentialsRef"></span></span><input id="wf-credref" name="credentialsRef" placeholder="risk_token"/></label>
        <button class="btn" type="submit" title="Add this configured worker">Add worker</button>
        <button class="btn neutral conn-f-test" type="button" id="conn-test" title="Connect and authenticate with what is typed above — nothing is saved and no message is sent">Test connection</button>
        <p class="conn-test-result" style="flex:1 1 100%;margin:0;font-size:12.5px" hidden></p>
        <p class="muted conn-hint" style="flex:1 1 100%;margin:0;font-size:12.5px"></p>
        <div class="conn-setup" style="flex:1 1 100%;margin:0"></div></form>`;
      // Adapt the form to the kind and mail provider: SMTP needs a host:port endpoint
      // and (optionally) a password reference; a native provider (Gmail/Graph) needs no
      // endpoint but a credentialsRef naming a vault JSON auth bundle, and sends as the
      // sender mailbox. A SharePoint worker likewise defaults its Graph API base
      // (no endpoint) and needs a credentialsRef naming a vault OAuth bundle. The
      // mail-only fields hide for temis/clio/sharepoint.
      const form = slot.querySelector("form");
      const kindSel = form.querySelector('[name="kind"]');
      // The label names its control by id, so the info button inside it does not become
      // the control the caption describes. Set here rather than in the markup above,
      // which TestTheNewWorkerFormOffersEveryConfigurableKind reads as written.
      kindSel.id = "wf-kind";
      const providerSel = form.querySelector('[name="provider"]');
      const endpointIn = form.querySelector('[name="endpoint"]');
      const senderIn = form.querySelector('[name="sender"]');
      const credRefIn = form.querySelector('[name="credentialsRef"]');
      const credRefLabel = form.querySelector(".credref-label");
      const endpointField = form.querySelector(".endpoint-field");
      // Which fields a Worker Type and provider actually use is one description, shared with
      // the edit dialog (ADR-0160) so a rule changed in one place cannot leave the
      // other asking for a credential nobody needs — or worse, not asking for one
      // that is required. A native mail provider and SharePoint default their API base
      // and authenticate with a vault bundle; SMTP, temis, clio and remedy dial an
      // endpoint; preview dials nothing at all, which is the whole point of it
      // (ADR-0150), so a field left standing there would read as if it were used.
      // The provider select's options are the kind's, not mail's: it picks a transport
      // for mail and a wire format for an agent, and one list per kind is what stops the
      // form offering SMTP to an agent (ADR-0255).
      const fillProviders = () => {
        const opts = workerShape(kindSel.value, "").providerOptions || [];
        const keep = providerSel.value;
        providerSel.innerHTML = opts.map(([v, l]) => `<option value="${v}">${l}</option>`).join("");
        if (opts.some(([v]) => v === keep)) providerSel.value = keep;
      };
      const sync = () => {
        const sh = workerShape(kindSel.value, providerSel.value);
        form.querySelectorAll(".mail-only").forEach((el) => { el.style.display = sh.mail ? "" : "none"; });
        form.querySelector(".mailbox-field").style.display = sh.mailbox ? "" : "none";
        form.querySelector(".scanner-field").style.display = sh.scanner ? "" : "none";
        form.querySelector(".provider-field").style.display = sh.provider ? "" : "none";
        form.querySelector(".provider-label").textContent = sh.model ? "Wire format" : "Provider";
        const modelField = form.querySelector(".model-field");
        modelField.style.display = sh.model ? "" : "none";
        const modelIn = modelField.querySelector("input");
        modelIn.placeholder = sh.modelPlaceholder || "";
        // Hidden is not enough: a display:none input is still submitted, so a model
        // typed for a kind picked earlier would ride along into the next create.
        if (!sh.model) modelIn.value = "";
        modelIn.disabled = !sh.model;
        // The list of tools an MCP Worker permits (ADR-0568): shown for that
        // kind alone, and emptied for any other so it cannot ride into another create.
        const toolsField = form.querySelector(".tools-field");
        toolsField.style.display = sh.tools ? "" : "none";
        const toolsIn = toolsField.querySelector("textarea");
        if (!sh.tools) toolsIn.value = "";
        toolsIn.disabled = !sh.tools;
        // The connection string is a SQL worker's whole configuration, so it is the
        // one field that appears for those kinds and for no other. It is not marked
        // required: an operator who already keeps the DSN in the vault names its key in
        // the reference field instead, and the server refuses a record with neither.
        // Hidden is not enough: a display:none input is still in the form, so its value
        // is still submitted — and a type="password" field is exactly what a password
        // manager fills in whether or not anyone can see it. Disabling it takes it out
        // of the FormData entirely, and clearing it means switching kinds cannot carry
        // a DSN typed for a previous one into the next create.
        // The example follows the product. It is the only thing on screen that says
        // which of the three connection-string syntaxes is expected, and they have
        // none in common — a MariaDB DSN is not even a URL.
        const connStrIn = form.querySelector('[name="connectionString"]');
        if (connStrIn) connStrIn.placeholder = sh.dsnPlaceholder;
        form.querySelectorAll(".sql-only").forEach((el) => {
          el.style.display = sh.sql ? "" : "none";
          el.querySelectorAll("input").forEach((inp) => {
            if (!sh.sql) inp.value = "";
            inp.disabled = !sh.sql;
          });
        });
        // The check covers mail and the SQL databases; the other kinds have none yet.
        form.querySelector(".conn-f-test").style.display = sh.test ? "" : "none";
        senderIn.required = sh.sender;
        endpointField.style.display = sh.endpoint ? "" : "none";
        endpointIn.required = sh.endpoint;
        endpointIn.placeholder = sh.endpointPlaceholder;
        form.querySelector(".credref-field").style.display = sh.credRef === "none" ? "none" : "";
        credRefIn.required = sh.credRef === "required";
        credRefIn.placeholder = sh.credRefPlaceholder;
        credRefLabel.textContent = sh.credRefLabel;
        // What this kind needs, said where it is chosen rather than discovered from a
        // failed job hours later. The hint is *not* mail-only: workerShape writes
        // one for Active Directory and for the three databases too, and while it
        // carried the mail-only class the form wrote all of them into an element it had
        // just hidden — so the one sentence saying that a database's whole connection
        // string is the credential, and that Atlas supervises the worker for it, was
        // written for every SQL kind and shown for none. The edit dialog always showed
        // it, which is exactly the kind of disagreement ADR-0160 put the shape in one
        // place to prevent.
        const hintEl = form.querySelector(".conn-hint");
        hintEl.innerHTML = sh.hint;
        hintEl.style.display = sh.hint ? "" : "none";
        // And the part that is not about these fields at all: what has to exist at the
        // provider first, and where the handbook says it at length. Someone adding their
        // first worker is the reader who most needs it and the least likely to know the
        // handbook has a chapter for exactly this.
        form.querySelector(".conn-setup").innerHTML = workerKindDocHTML(kindSel.value);
        // Every field's info button says what it wants for the kind now chosen.
        fillWorkerFieldInfo(form, kindSel.value, sh.provider ? providerSel.value : "");
      };
      kindSel.addEventListener("change", () => { fillProviders(); sync(); });
      providerSel.addEventListener("change", sync);
      fillProviders();
      sync();
      // Check what is typed, before it is stored — the moment a wrong host or a dead
      // credential is cheapest to fix, and the one where somebody is actually looking.
      const testBtn = form.querySelector("#conn-test");
      const testOut = form.querySelector(".conn-test-result");
      testBtn.addEventListener("click", async () => {
        const f = new FormData(form);
        testOut.hidden = false;
        testOut.className = "conn-test-result muted";
        testOut.textContent = "Checking…";
        testBtn.disabled = true;
        try {
          const res = await api("POST", "/api/v1/connectors/test", {
            name: (f.get("name") || "unnamed").trim(),
            kind: (f.get("kind") || "mail").trim(),
            provider: (f.get("provider") || "smtp").trim(),
            endpoint: (f.get("endpoint") || "").trim(),
            sender: (f.get("sender") || "").trim(),
            credentialsRef: (f.get("credentialsRef") || "").trim(),
            // A SQL worker's whole configuration is this string, so checking it
            // before it is sealed is the only moment the operator can still fix it in
            // the field they are looking at. The field is disabled for other kinds, so
            // FormData carries nothing for them.
            connectionString: (f.get("connectionString") || "").trim(),
          });
          testOut.className = "conn-test-result " + (res.ok ? "ok" : "err");
          testOut.textContent = (res.ok ? "✓ " : "✕ ") + (res.detail || (res.ok ? "Works." : "Failed."));
        } catch (err) {
          testOut.className = "conn-test-result err";
          testOut.textContent = "✕ " + err.message;
        } finally { testBtn.disabled = false; }
      });
      form.addEventListener("submit", async (e) => {
        e.preventDefault();
        const body = workerCreateBody(e.target);
        try {
          await api("POST", "/api/v1/connectors", body);
          toast("Worker added", "ok");
          reload();
        } catch (err) { toast("Could not add worker: " + err.message, "err"); }
      });
    });
  }
  const rows = document.getElementById("worker-rows");
  if (rows) {
    rows.addEventListener("click", async (e) => {
      // Two things a row's cell can start: the usage count opens the list behind it,
      // and every action now arrives from the row's ⋯ menu rather than from a button
      // drawn on the row. The menu lives inside the <tr>, so which worker it belongs
      // to is still read off the row.
      const usage = e.target.closest("button[data-usage]");
      const btn = usage || e.target.closest(".dropdown-menu button[data-act]");
      if (!btn) return;
      const row = btn.closest("tr");
      if (!row) return;
      const id = row.dataset.id;
      const c = (workers || []).find((x) => x.id === id);
      if (!c) return;
      if (usage) {
        openWorkerUsage({ worker: c });
        return;
      }
      const act = btn.dataset.act;
      try {
        if (act === "subs") {
          await toggleInboundSubs(row, id, c.kind);
          return;
        } else if (act === "feed") {
          await toggleFeedSubs(row, id);
          return;
        } else if (act === "share") {
          await toggleWorkerShare(c, viewConsoleWorkers);
          return;
        } else if (act === "provision") {
          toggleProvisionClio(row, id, c.name);
          return;
        } else if (act === "test") {
          // The dialog, the two modes and the request are one flow in
          // workerdialog.js: what a check does — probe the door or send a real
          // message to a real person — is a decision, and app.js is the one file a
          // test cannot open to read it.
          btn.disabled = true;
          try { await testWorkerFlow({ api, toast, worker: c }); }
          finally { btn.disabled = false; }
          return;
        } else if (act === "toggle") {
          await api("PATCH", "/api/v1/connectors/" + encodeURIComponent(id), { enabled: !c.enabled });
        } else if (act === "edit") {
          // The same dialog an operator reaches from an incident (ADR-0160) — which is
          // where most worker edits start, and why it is worth more than the two
          // window.prompts that used to stand here: it knows which fields this kind
          // and provider actually use, and it can check the result before saving.
          if (!(await editWorkerFlow({ api, toast, worker: c }))) return;
        } else if (act === "delete") {
          // The server refuses a delete that would park deployed models' tasks
          // (ADR-0163), so this asks only about what it can see and lets the refusal
          // carry the rest — the confirm names the processes instead of a bare count.
          if (!(await deleteWorkerFlow({ api, worker: c }))) return;
        }
        reload();
      } catch (err) { toast("Worker update failed: " + err.message, "err"); }
    });
  }
}

// toggleProvisionClio expands (or collapses) an inline panel under a clio worker
// row that provisions the worker's credential in one step: the operator supplies
// a clio admin token once, and Atlas mints a scoped read key on the clio instance
// and seals it as this worker's token — no copy-pasting a key. The admin token is
// sent once and never stored.
function toggleProvisionClio(row, workerId, workerName) {
  const existing = row.nextElementSibling;
  if (existing && existing.classList.contains("provision-row")) {
    existing.remove();
    return;
  }
  // Collapse a sibling Events panel if open, so only one panel shows at a time.
  if (existing && existing.classList.contains("subs-row")) existing.remove();

  const panel = document.createElement("tr");
  panel.className = "provision-row";
  panel.innerHTML = `<td colspan="3" style="background:var(--surface); padding:12px 18px">
    <div class="muted" style="margin-bottom:8px">Provision access — atlas mints a scoped clio key with your admin token and stores it as this worker's credential. The admin token is used once and never stored.</div>
    <form id="prov-form" style="display:grid;gap:8px;grid-template-columns:1fr 1fr auto;align-items:end">
      <label class="field" style="margin:0"><span>clio admin token</span><input name="adminToken" type="password" autocomplete="off" placeholder="kid.secret (admin)" required/></label>
      <label class="field" style="margin:0"><span>Read subject</span><input name="subject" placeholder="/employees" required/></label>
      <button class="btn" type="submit" title="Mint the scoped key and store it as this worker’s credential">Provision</button>
      <label class="check" style="grid-column:1 / -1;margin:0;display:flex;gap:8px;align-items:center">
        <input type="checkbox" name="recursive" checked/>
        <span>Recursive — grant read on the whole subtree (<code>read:/employees/*</code>), needed to watch child subjects.</span>
      </label>
      <div class="muted" style="grid-column:1 / -1">Requires a clio <b>admin</b> key. The minted key is read-only on the subject above; nothing writes your admin token to disk.</div>
    </form></td>`;
  row.after(panel);
  panel.querySelector("#prov-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    try {
      const res = await api("POST", "/api/v1/connectors/" + encodeURIComponent(workerId) + "/provision-clio-key", {
        adminToken: f.get("adminToken") || "",
        subject: (f.get("subject") || "").trim(),
        recursive: f.get("recursive") === "on",
        keyName: "atlas-" + workerName,
      });
      toast("Provisioned — token " + (res && res.credentialsRef ? res.credentialsRef : "stored") + " (" + (res && res.scope) + ")", "ok");
      panel.remove();
    } catch (err) { toast("Provisioning failed: " + err.message, "err"); }
  });
}

// toggleInboundSubs expands (or collapses) an inline panel under a clio worker row
// listing its inbound event subscriptions (ADR-0075) with an add form and per-row
// delete. A subscription watches a clio subject and republishes each new event as an
// Atlas message that starts/wakes processes; the correlation key is a FEEL expression
// over the event body (blank = keyless).
// toggleWorkerShare opens the panel that decides who else may configure one
// worker (ADR-0205).
//
// It exists because the endpoints alone are not the feature. Ownership landed on
// workers so that a person can own a mailbox and share it with whom they choose;
// "whom they choose" through a curl command is a capability only its author has.
// The same shape as an application's sharing, deliberately: a person who has shared
// one has already learned this one.
async function toggleWorkerShare(c, reload) {
  const slot = document.getElementById("share-" + c.id);
  if (!slot) return;
  if (!slot.hidden) { slot.hidden = true; slot.innerHTML = ""; return; }

  // The directories are admin-only, so a non-admin owner shares by pasting an id
  // rather than picking from a list they may not read. Said out loud in the panel
  // rather than left as an empty dropdown that looks broken.
  let users = [];
  let groups = [];
  try { users = (await api("GET", "/api/v1/users")) || []; } catch { /* not an admin */ }
  try { groups = (await api("GET", "/api/v1/groups")) || []; } catch { /* not an admin */ }
  const byID = new Map([
    ...users.map((u) => [u.id, u.displayName || u.username]),
    ...groups.map((g) => [g.id, g.name]),
  ]);
  const canPick = users.length > 0 || groups.length > 0;

  const memberChip = (m) => `<span class="chip">${esc(m.ref.type === "group" ? "👥 " : "")}${
    esc(byID.get(m.ref.id) || m.ref.id)} · ${esc(m.role)}<button type="button" class="chip-x"
    data-unshare="${esc(m.ref.id)}" title="Withdraw this access">✕</button></span>`;
  const members = (c.members || []).length
    ? (c.members || []).map(memberChip).join(" ")
    : `<span class="muted" style="font-size:12px">Nobody else. Only you and administrators can configure it.</span>`;

  const picker = canPick
    ? `<select class="field" id="share-who-${esc(c.id)}" style="margin:0; min-width:180px">
         ${users.map((u) => `<option value="user:${esc(u.id)}">${esc(u.displayName || u.username)}</option>`).join("")}
         ${groups.map((g) => `<option value="group:${esc(g.id)}">👥 ${esc(g.name)}</option>`).join("")}
       </select>`
    : `<input class="field" id="share-who-${esc(c.id)}" style="margin:0; min-width:180px"
         placeholder="user:usr_… or group:grp_…" />`;

  slot.hidden = false;
  slot.innerHTML = `
    <div class="conn-share-head">Who else may configure <b>${esc(c.name)}</b></div>
    <div style="margin:6px 0">${members}</div>
    <div style="display:flex; gap:6px; align-items:center; flex-wrap:wrap; margin-top:8px">
      ${picker}
      <select class="field" id="share-role-${esc(c.id)}" style="margin:0">
        <option value="viewer">may see it</option>
        <option value="editor">may change it</option>
      </select>
      <button type="button" class="btn ghost" data-share-add="${esc(c.id)}">Share</button>
    </div>
    ${canPick ? "" : `<p class="muted" style="font-size:12px; margin:8px 0 0">Paste the id of the
      person or group. The directory is administrators-only, so it cannot be offered as a list here.</p>`}
    <p class="muted" style="font-size:12px; margin:8px 0 0">Sharing never reaches a running
    process: a deployed model resolves this worker by name whoever started it.</p>`;

  slot.querySelector("[data-share-add]").addEventListener("click", async () => {
    const raw = String(document.getElementById("share-who-" + c.id).value || "").trim();
    const role = document.getElementById("share-role-" + c.id).value;
    const [type, id] = raw.includes(":") ? [raw.slice(0, raw.indexOf(":")), raw.slice(raw.indexOf(":") + 1)] : ["user", raw];
    if (!id) { toast("Name who to share it with", "warn"); return; }
    try {
      await api("PUT", `/api/v1/connectors/${encodeURIComponent(c.id)}/members/${encodeURIComponent(id)}`,
        { role, type });
      toast("Shared");
      reload();
    } catch (e) { toast(e.message, "err"); }
  });
  slot.addEventListener("click", async (e) => {
    const x = e.target.closest("button[data-unshare]");
    if (!x) return;
    try {
      await api("DELETE", `/api/v1/connectors/${encodeURIComponent(c.id)}/members/${encodeURIComponent(x.dataset.unshare)}`);
      toast("Access withdrawn");
      reload();
    } catch (err) { toast(err.message, "err"); }
  });
}

async function toggleInboundSubs(row, workerId, kind) {
  const existing = row.nextElementSibling;
  if (existing && existing.classList.contains("subs-row")) {
    existing.remove();
    return;
  }
  const subs = (await api("GET", "/api/v1/connectors/" + encodeURIComponent(workerId) + "/inbound-subscriptions")) || [];
  const list = subs.map((s) => `<tr data-sid="${esc(s.id)}">
      <td><code>${esc(s.jql || s.spreadsheetId || s.folderId || s.channelId || s.mailFolder || s.watchedSubject)}</code>${s.mailFolder ? ` <span class="muted">(new mail${(s.allowedSenders || []).length ? " from " + esc(s.allowedSenders.join(", ")) : " from anyone"}${s.requireDmarcPass ? ", DMARC pass" : ""}${s.includeBody ? ", with body" : ", metadata only"})</span>` : ""}${s.recursive ? ' <span class="muted">(recursive)</span>' : ""}${s.jql ? ` <span class="muted">(on ${esc(s.cursorField || "created")})</span>` : ""}${s.spreadsheetId ? ` <span class="muted">(rows in ${esc(s.watchRange || "A:Z")})</span>` : ""}${s.folderId ? ` <span class="muted">(files ${esc(s.cursorField || "created")})</span>` : ""}${s.channelId ? ' <span class="muted">(new messages)</span>' : ""}</td>
      <td>→ message <span class="chip">${esc(s.messageName)}</span>${s.correlationKey ? ` on <code>${esc(s.correlationKey)}</code>` : ""}</td>
      <td>${!s.enabled
        ? `<span class="pill warn" title="${esc(s.disabledReason || "Switched off.")}"><span class="dot"></span>off</span>`
          + (s.disabledReason ? ` <span class="muted">${esc(s.disabledReason)}</span>` : "")
        : s.lastError
        ? `<span class="pill err" title="${esc(s.lastError)}"><span class="dot"></span>not reading</span>`
          + ` <span class="muted">since ${esc(fmtTime(s.failingSince))}: ${esc(s.lastError)}</span>`
        : '<span class="pill ok"><span class="dot"></span>on</span>'}</td>
      <td style="text-align:right"><button class="btn ghost danger" data-sdel title="Delete this subscription">Delete</button></td>
    </tr>`).join("") || `<tr><td colspan="4" class="muted" style="padding:10px">No subscriptions. Add one below to have clio events start or wake processes.</td></tr>`;
  const isJira = kind === "jira";
  const isGoogle = kind === "googlesheets";
  const isDiscord = kind === "discord";
  const isMail = kind === "mail";
  const what = isMail
    ? `<div class="muted" style="margin-bottom:8px">Inbound mail watches — the mail arriving in one folder of this Worker's mailbox is published as atlas messages, so a mail starts a process (ADR-0438). Atlas polls once a minute by default and <b>never changes the mailbox</b>: model a task to file or mark a message. <b>Who may start a process</b> is anyone who can write to the address — restrict it with <i>Allowed senders</i>, and since a sender address is a claim anybody can make, require a <b>DMARC pass</b> too. <b>What a process receives</b> is the envelope — sender, recipients, subject, attachment names and sizes — and the text only when you include it; on a shared server every operator can read what a process receives. <b>Max events/hour</b> is the loop guard; an auto-reply ping-pong is exactly the loop it stops. Empty uses 60.</div>`
    : isDiscord
    ? `<div class="muted" style="margin-bottom:8px">Inbound event watches — the messages posted in a Discord channel are published as atlas messages, so a message starts a process. Atlas polls every 15 seconds by default; nothing has to reach this server from the internet. <b>The bot needs the Message Content intent</b> — without it Discord returns every message with an empty <code>content</code>, no error and no warning, and a correlation key over it quietly matches nothing. Enable it under <i>Developer Portal &rsaquo; your application &rsaquo; Bot &rsaquo; Privileged Gateway Intents</i>. <b>Max events/hour</b> is the loop guard: a watch that publishes more than this within an hour switches itself off, because a channel the Worker also posts into has no natural end. Empty uses 60.</div>`
    : isGoogle
    ? `<div class="muted" style="margin-bottom:8px">Inbound event watches — a spreadsheet's new rows, or the files put into a Drive folder, are published as atlas messages so each one starts a process. Atlas polls once a minute by default; nothing has to reach this server from the internet. <b>A row watch follows the sheet's own row numbers</b>, so it sees rows appended at the end — which is what a form response sheet does. Deleting rows from the watched range renumbers the tail, and a later row landing on a number already delivered is not delivered again. <b>Max events/hour</b> is the loop guard: a watch that publishes more than this within an hour switches itself off, because a watch fed by what its own processes write has no natural end. Empty uses 60.</div>`
    : isJira
    ? `<div class="muted" style="margin-bottom:8px">Inbound event watches — the issues a JQL matches are published as atlas messages, so a new ticket starts a process (ADR-0214). Atlas polls; nothing has to reach this server from the internet. <b>Max events/hour</b> is the loop guard: a watch that publishes more than this within an hour switches itself off, because a query that matches what its own processes write has no natural end. Empty uses 60.</div>`
    : `<div class="muted" style="margin-bottom:8px">Inbound event subscriptions — a watched clio subject's events are published as atlas messages (ADR-0075). <b>Max events/hour</b> is the loop guard: a watch that publishes more than this within an hour switches itself off, because a query that matches what its own processes write has no natural end. Empty uses 60.</div>`;
  const source = isMail
    ? `<label class="field" style="margin:0"><span>Folder</span><input name="mailFolder" placeholder="INBOX"/></label>`
    : isDiscord
    ? `<label class="field" style="margin:0"><span>Channel</span><input name="channelId" placeholder="123456789012345678" required/></label>`
    : isGoogle
    ? `<label class="field" style="margin:0"><span>Watch</span><select name="googleTarget" class="input">
        <option value="rows">new rows in a spreadsheet</option>
        <option value="files">new files in a Drive folder</option>
      </select></label>
      <label class="field" style="margin:0"><span>Spreadsheet or folder</span><input name="googleId" placeholder="paste the id or the whole URL" required/></label>`
    : isJira
    ? `<label class="field" style="margin:0"><span>JQL</span><input name="jql" placeholder="project = OPS AND issuetype = Bug" required/></label>`
    : `<label class="field" style="margin:0"><span>Watched subject</span><input name="watchedSubject" placeholder="/employees" required/></label>`;
  const extra = isMail
    ? `<label class="field" style="grid-column:1 / span 2;margin:0"><span>Allowed senders (optional, comma-separated)</span><input name="allowedSenders" placeholder="kunde@example.com, @lieferant.ch"/></label>
      <label class="check" style="margin:0 0 8px;display:flex;gap:8px;align-items:center"><input type="checkbox" name="requireDmarcPass"/><span>Require a DMARC pass</span></label>
      <label class="check" style="margin:0 0 8px;display:flex;gap:8px;align-items:center"><input type="checkbox" name="includeBody"/><span>Include the text</span></label>
      <div class="muted" style="grid-column:1 / -1">The folder is an IMAP folder name, a Gmail label id (<code>INBOX</code>, <code>Label_…</code>) or a Microsoft folder id or well-known name (<code>inbox</code>, <code>archive</code>); empty is the inbox. The correlation key (FEEL) sees <code>messageId</code>, <code>internetMessageId</code>, <code>from</code>, <code>fromName</code>, <code>replyTo</code>, <code>to</code>, <code>cc</code>, <code>subject</code>, <code>receivedAt</code>, <code>unread</code>, <code>hasAttachments</code>, <code>attachments</code>, <code>auth</code> (<code>spf</code>, <code>dkim</code>, <code>dmarc</code>), <code>folder</code>, <code>eventType</code> — and <code>body</code> when the text is included, by these names or under <code>mail</code> (<code>mail.internetMessageId</code>). The process receives them as one variable, <code>mail</code>: <code>mail.from</code>, <code>mail.subject</code>, <code>mail.auth.dmarc</code>; <code>mail.messageId</code> is what a mail task's operation addresses. A new watch is forward-only, so the mail already in the folder is skipped.</div>`
    : isDiscord
    ? `<div class="muted" style="grid-column:1 / -1">In Discord, enable <b>Developer Mode</b> (User Settings &rsaquo; Advanced) and use the channel's <b>Copy Channel ID</b>. A thread is itself a channel, so a thread's id works here too. The correlation key (FEEL) sees <code>messageId</code>, <code>channelId</code>, <code>content</code>, <code>authorId</code>, <code>authorName</code>, <code>authorBot</code>, <code>timestamp</code>, <code>eventType</code>, and <code>message</code> — the whole message, for anything not named here. These are also seeded as process variables on the started instance. <b>Guard against your own bot</b>: if this Worker also posts into this channel, key or condition on <code>authorBot</code>, or the watch will react to what it wrote. A new watch is forward-only, so the messages already in the channel are skipped.</div>`
    : isGoogle
    ? `<div class="google-rows" style="grid-column:1 / -1;display:flex;gap:12px;align-items:end;flex-wrap:wrap">
        <label class="field" style="margin:0;flex:1 1 200px"><span>Range (optional)</span><input name="watchRange" placeholder="Formularantworten 1!A:F"/></label>
        <label class="check" style="margin:0 0 8px;display:flex;gap:8px;align-items:center">
          <input type="checkbox" name="headerRow"/>
          <span>The first row names the columns</span>
        </label>
      </div>
      <div class="google-files" style="grid-column:1 / -1;display:flex;gap:12px;align-items:center" hidden>
        <span>Watch</span>
        <select name="cursorField" class="input" style="width:auto">
          <option value="created">files added to the folder</option>
          <option value="modified">files changed in the folder</option>
        </select>
      </div>
      <div class="muted google-rows" style="grid-column:1 / -1">With <b>the first row names the columns</b>, the correlation key (FEEL) sees each cell under its column name — <code>= Antragsnummer</code> — plus <code>rowNumber</code>, <code>row</code> (the cells as a list), <code>spreadsheetId</code>, <code>range</code> and <code>eventType</code>. Without it, only the envelope: index into <code>row</code>. These are also seeded as process variables on the started instance. A new watch is forward-only, so the rows already in the sheet are skipped.</div>
      <div class="muted google-files" style="grid-column:1 / -1" hidden>The correlation key (FEEL) sees <code>fileId</code>, <code>fileName</code>, <code>mimeType</code>, <code>webViewLink</code>, <code>createdTime</code>, <code>modifiedTime</code>, <code>folderId</code>, <code>eventType</code>, and <code>file</code> — the whole file, for anything not named here. These are also seeded as process variables on the started instance. A new watch is forward-only, so the files already in the folder are skipped. <b>The credential must be able to see the folder</b>: a service account owns nothing by itself, so share the folder with its address.</div>`
    : isJira
    ? `<label class="check" style="grid-column:1 / -1;margin:0;display:flex;gap:12px;align-items:center">
        <span>Watch</span>
        <select name="cursorField" class="input" style="width:auto">
          <option value="created">new issues</option>
          <option value="updated">changed issues</option>
        </select>
        <span class="muted">Write no <code>ORDER BY</code>: the watch orders by this field itself, because that is what makes its resume position mean anything. The query must restrict what it matches — Jira refuses an unbounded one — so name at least a project.</span>
      </label>
      <div class="muted" style="grid-column:1 / -1">The correlation key (FEEL) sees <code>issueKey</code>, <code>issueId</code>, <code>projectKey</code>, <code>issueType</code>, <code>summary</code>, <code>status</code>, <code>reporter</code>, <code>created</code>, <code>updated</code>, <code>eventType</code>, and <code>issue</code> — the whole issue, for anything not named here. These are also seeded as process variables on the started instance. A new watch is forward-only: existing issues are skipped, so adding one to a project with a long history does not start a process per old ticket.</div>`
    : `<label class="check" style="grid-column:1 / -1;margin:0;display:flex;gap:8px;align-items:center">
        <input type="checkbox" name="recursive"/>
        <span>Recursive — also watch the subject's subtree (a watch on <code>/employees</code> catches an event written to <code>/employees/E-123456</code>).</span>
      </label>
      <div class="muted" style="grid-column:1 / -1">The correlation key (FEEL) sees the event body plus <code>subject</code>, <code>subjectTail</code> (the last path segment, e.g. <code>E-123456</code>), <code>eventType</code> and <code>eventId</code>. These are also seeded as process variables on the started/woken instance.</div>`;
  const panel = document.createElement("tr");
  panel.className = "subs-row";
  panel.innerHTML = `<td colspan="3" style="background:var(--surface); padding:12px 18px">
    ${what}
    <table style="width:100%"><tbody id="subs-body">${list}</tbody></table>
    <form id="subs-form" style="display:grid;gap:8px;grid-template-columns:1fr 1fr 1fr auto;align-items:end;margin-top:10px">
      ${source}
      <label class="field" style="margin:0"><span>Message name</span><input name="messageName" placeholder="${isMail ? "mail.eingegangen" : isGoogle ? "antrag.eingegangen" : isJira ? "jira.ticket.created" : "employee.created"}" required/></label>
      <label class="field" style="margin:0"><span>Correlation key (FEEL, optional)</span><input name="correlationKey" placeholder="${isMail ? "= internetMessageId" : isGoogle ? "= Antragsnummer" : isJira ? "= issueKey" : "= subjectTail"}"/></label>
      <label class="field" style="margin:0"><span>Max events/hour</span><input name="maxPerHour" type="number" min="0" placeholder="60"/></label>
      <button class="btn" type="submit" title="Add this inbound event watch">Add</button>
      ${extra}
    </form></td>`;
  row.after(panel);
  // The two Google watches share one form, and the target decides which half of it
  // applies — so the half that does not is hidden rather than left to be filled in and
  // silently ignored. The server refuses a watch carrying the other's fields anyway;
  // this is what keeps an operator from writing one.
  const target = panel.querySelector('select[name="googleTarget"]');
  if (target) {
    const sync = () => {
      const files = target.value === "files";
      panel.querySelectorAll(".google-rows").forEach((el) => { el.hidden = files; });
      panel.querySelectorAll(".google-files").forEach((el) => { el.hidden = !files; });
      panel.querySelector('input[name="googleId"]').placeholder = files
        ? "paste the folder id or the whole URL of the folder page"
        : "paste the spreadsheet id or the whole URL";
    };
    target.addEventListener("change", sync);
    sync();
  }
  panel.querySelector("#subs-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    try {
      const body = {
        messageName: (f.get("messageName") || "").trim(),
        correlationKey: (f.get("correlationKey") || "").trim(),
        maxPerHour: Number(f.get("maxPerHour") || 0) || 0,
      };
      if (isMail) {
        body.mailFolder = (f.get("mailFolder") || "").trim();
        body.allowedSenders = String(f.get("allowedSenders") || "").split(",").map((x) => x.trim()).filter(Boolean);
        body.requireDmarcPass = f.get("requireDmarcPass") === "on";
        body.includeBody = f.get("includeBody") === "on";
      } else if (isDiscord) {
        body.channelId = (f.get("channelId") || "").trim();
      } else if (isGoogle) {
        const id = (f.get("googleId") || "").trim();
        if (f.get("googleTarget") === "files") {
          body.folderId = id;
          body.cursorField = f.get("cursorField") || "created";
        } else {
          body.spreadsheetId = id;
          body.watchRange = (f.get("watchRange") || "").trim();
          body.headerRow = f.get("headerRow") === "on";
        }
      } else if (isJira) {
        body.jql = (f.get("jql") || "").trim();
        body.cursorField = f.get("cursorField") || "created";
      } else {
        body.watchedSubject = (f.get("watchedSubject") || "").trim();
        body.recursive = f.get("recursive") === "on";
      }
      await api("POST", "/api/v1/connectors/" + encodeURIComponent(workerId) + "/inbound-subscriptions", body);
      toast("Subscription added", "ok");
      panel.remove();
      await toggleInboundSubs(row, workerId, kind);
    } catch (err) { toast("Could not add subscription: " + err.message, "err"); }
  });
  panel.querySelector("#subs-body").addEventListener("click", async (e) => {
    const del = e.target.closest("button[data-sdel]");
    if (!del) return;
    const sid = del.closest("tr").dataset.sid;
    try {
      await api("DELETE", "/api/v1/inbound-subscriptions/" + encodeURIComponent(sid));
      panel.remove();
      await toggleInboundSubs(row, workerId, kind);
    } catch (err) { toast("Could not delete subscription: " + err.message, "err"); }
  });
}

// toggleFeedSubs opens, under a CloudEvents endpoint Worker's row, what that worker is
// sent of the event feed (ADR-0433):
// each subscription with its catalogues, whether delivery is moving — and when its
// endpoint is failing, since when, the next attempt and what it last said — with the
// form that adds one. Administrator configuration, like the routes behind it.
async function toggleFeedSubs(row, workerId) {
  const existing = row.nextElementSibling;
  if (existing && existing.classList.contains("subs-row")) {
    existing.remove();
    return;
  }
  const [all, cats] = await Promise.all([
    api("GET", "/api/v1/feed-subscriptions"),
    api("GET", "/api/v1/catalogs").catch(() => []),
  ]);
  const subs = (all || []).filter((s) => s.workerId === workerId);
  const catName = (id) => {
    const c = (cats || []).find((x) => x.id === id);
    const texts = (c && c.texts) || {};
    return Object.values(texts).find((t) => t) || id;
  };
  const state = (s) => {
    if (!s.enabled) {
      return `<span class="pill warn" title="${esc(s.disabledReason || "Switched off.")}"><span class="dot"></span>off</span>`
        + (s.disabledReason ? ` <span class="muted">${esc(s.disabledReason)}</span>` : "");
    }
    if (s.hold) {
      return `<span class="pill err" title="${esc(s.hold.lastError)}"><span class="dot"></span>held</span>`
        + ` <span class="muted">failing since ${esc(fmtDateTime(s.hold.failingSince))},`
        + ` next attempt ${esc(fmtDateTime(s.hold.retryAt))}: ${esc(s.hold.lastError)}</span>`;
    }
    return '<span class="pill ok"><span class="dot"></span>on</span>'
      + ` <span class="muted">${s.deliveredAt ? "last delivered " + esc(fmtTime(s.deliveredAt)) : "nothing delivered yet"}</span>`;
  };
  const list = subs.map((s) => `<tr data-sid="${esc(s.id)}" data-enabled="${s.enabled ? "1" : ""}">
      <td>${(s.reach || []).length
        ? s.reach.map((id) => `<span class="chip" title="${esc(id)}">${esc(catName(id))}</span>`).join(" ")
        : '<span class="muted">the whole feed</span>'}</td>
      <td>${state(s)}</td>
      <td class="muted">position ${esc(String(s.cursor))}</td>
      <td style="text-align:right;white-space:nowrap">
        <button class="btn ghost" data-ftoggle>${s.enabled ? "Disable" : "Enable"}</button>
        <button class="btn ghost" data-ffrom="oldest" title="Deliver again from the oldest event the feed still holds">From oldest</button>
        <button class="btn ghost" data-ffrom="now" title="Skip to the newest event; deliver only what is recorded from now on">From now</button>
        <button class="btn ghost danger" data-fdel title="End this subscription">Delete</button>
      </td>
    </tr>`).join("") || `<tr><td colspan="4" class="muted" style="padding:10px">Not subscribed. Add a subscription below to have this endpoint sent the event feed.</td></tr>`;
  const options = (cats || []).map((c) => `<option value="${esc(c.id)}">${esc(catName(c.id))}</option>`).join("");
  const panel = document.createElement("tr");
  panel.className = "subs-row";
  panel.innerHTML = `<td colspan="3" style="background:var(--surface); padding:12px 18px">
    <div class="muted" style="margin-bottom:8px">The event feed pushed to this endpoint — how each action asked of a held position ended, every right granted and revoked, and every incident raised and resolved — as CloudEvents batches. A batch the endpoint refuses is <b>held and tried again</b>, never skipped; the receiver deduplicates by each event's <code>id</code>. Narrowed to some catalogues, it is sent only the events about the products they maintain. If the feed's retention passes a subscription that fell behind, it is switched off and says so: enable it again from the oldest event held.</div>
    <table style="width:100%"><tbody id="feed-body">${list}</tbody></table>
    <form id="feed-form" style="display:grid;gap:8px;grid-template-columns:2fr 1fr 1fr auto;align-items:end;margin-top:10px">
      <label class="field" style="margin:0"><span>Catalogues (none selected: the whole feed)</span><select name="reach" multiple size="3">${options}</select></label>
      <label class="field" style="margin:0"><span>Start</span><select name="from"><option value="oldest">from the oldest event held</option><option value="now">from now</option></select></label>
      <label class="field" style="margin:0"><span>Events per batch</span><input name="batchSize" type="number" min="0" max="1000" placeholder="100"/></label>
      <button class="btn" type="submit" title="Subscribe this endpoint to the event feed">Subscribe</button>
    </form></td>`;
  row.after(panel);
  const reload = async () => {
    panel.remove();
    await toggleFeedSubs(row, workerId);
  };
  panel.querySelector("#feed-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    try {
      await api("POST", "/api/v1/feed-subscriptions", {
        workerId,
        reach: f.getAll("reach"),
        from: f.get("from") || "oldest",
        batchSize: Number(f.get("batchSize") || 0) || 0,
      });
      toast("Subscribed to the event feed", "ok");
      await reload();
    } catch (err) { toast("Could not subscribe: " + err.message, "err"); }
  });
  panel.querySelector("#feed-body").addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    const tr = btn && btn.closest("tr[data-sid]");
    if (!tr) return;
    const path = "/api/v1/feed-subscriptions/" + encodeURIComponent(tr.dataset.sid);
    try {
      if (btn.hasAttribute("data-fdel")) {
        await api("DELETE", path);
      } else if (btn.hasAttribute("data-ftoggle")) {
        await api("PATCH", path, { enabled: !tr.dataset.enabled });
      } else if (btn.dataset.ffrom) {
        await api("PATCH", path, { from: btn.dataset.ffrom });
      } else {
        return;
      }
      await reload();
    } catch (err) { toast("Could not change the subscription: " + err.message, "err"); }
  });
}

// AD_SEED_EXAMPLE is a directory small enough to read and complete enough to run a
// leaver against: an OU, two accounts, and the group one of them is in. It exists
// because "starting entries" is a question most people cannot answer on the spot —
// the honest answer is "whatever your process expects to find", which is no help when
// you are trying a process out for the first time. One click and a leaver has
// something to disable.
const AD_SEED_EXAMPLE = [
  "dn: ou=Mitarbeitende,dc=example,dc=com",
  "objectClass: organizationalUnit",
  "ou: Mitarbeitende",
  "",
  "dn: cn=Ada Lovelace,ou=Mitarbeitende,dc=example,dc=com",
  "objectClass: user",
  "cn: Ada Lovelace",
  "sAMAccountName: ada.lovelace",
  "userPrincipalName: ada.lovelace@example.com",
  "department: IT",
  "userAccountControl: 512",
  "",
  "dn: cn=Grace Hopper,ou=Mitarbeitende,dc=example,dc=com",
  "objectClass: user",
  "cn: Grace Hopper",
  "sAMAccountName: grace.hopper",
  "userPrincipalName: grace.hopper@example.com",
  "department: IT",
  "userAccountControl: 512",
  "",
  "dn: cn=IT,ou=Gruppen,dc=example,dc=com",
  "objectClass: group",
  "cn: IT",
  "member: cn=Ada Lovelace,ou=Mitarbeitende,dc=example,dc=com",
  "",
].join("\n");

// wireADMock binds the Active-Directory mockup switch: one PUT, and the supervised
// AD worker is restarted holding the new setting (ADR-0181). Writing it is
// admin-gated server-side, so a non-admin gets the refusal as a message rather than
// as a control that silently does nothing.
//
// The starting entries are *content*, not a path
// (ADR-0202). A file chosen here is read in the
// browser and posted as text, so what an operator picks is what Atlas stores — no
// filename that has to mean the same thing on somebody else's disk, and nothing to
// place on the worker's host.
function wireADMock() {
  const save = document.getElementById("admock-save");
  if (!save) return;
  const note = document.getElementById("admock-note");
  const box = document.getElementById("admock-seed");
  const state = document.getElementById("admock-seed-state");
  const file = document.getElementById("admock-seed-file");
  // Seeded from what is stored, so an operator who only flips the switch and saves
  // does not silently strip the name off a seed they never touched.
  let seedName = (state && state.dataset.seedName) || "";

  // describe reports what is loaded without claiming to have parsed it: the entry
  // count comes back from the server, which is the only side that actually parses.
  const describe = (text, name) => {
    if (!state) return;
    state.innerHTML = text.trim()
      ? `<b>${esc(name || "Starting entries")}</b> — <span class="muted">not saved yet</span>`
      : `<span class="muted">No starting entries — the mockup begins with an empty directory.</span>`;
  };

  const pick = document.getElementById("admock-seed-pick");
  if (pick && file) {
    pick.addEventListener("click", () => file.click());
    file.addEventListener("change", async () => {
      const f = file.files && file.files[0];
      if (!f) return;
      try {
        box.value = await f.text();
        seedName = f.name;
        describe(box.value, seedName);
        if (note) note.textContent = "Read from " + f.name + " — press Save to hand it to the worker.";
      } catch (e) {
        if (note) note.textContent = "Could not read that file: " + e.message;
      }
      file.value = ""; // so picking the same file again still fires a change
    });
  }

  const edit = document.getElementById("admock-seed-edit");
  if (edit) {
    edit.addEventListener("click", () => {
      box.style.display = box.style.display === "none" ? "block" : "none";
      if (box.style.display === "block") box.focus();
    });
  }

  const example = document.getElementById("admock-seed-example");
  if (example) {
    example.addEventListener("click", () => {
      box.value = AD_SEED_EXAMPLE;
      seedName = "example-directory.ldif";
      box.style.display = "block";
      describe(box.value, seedName);
      if (note) note.textContent = "An example directory — press Save to hand it to the worker.";
    });
  }

  const clear = document.getElementById("admock-seed-clear");
  if (clear) {
    clear.addEventListener("click", () => {
      box.value = "";
      seedName = "";
      describe("", "");
      if (note) note.textContent = "Removed — press Save to start from an empty directory.";
    });
  }

  save.addEventListener("click", async () => {
    const enabled = document.getElementById("admock-on").checked;
    const seed = box.value.trim();
    save.disabled = true;
    try {
      await api("PUT", "/api/v1/settings/ad-mock", { enabled, seed, seedName });
      toast(enabled
        ? "Mockup on — the AD worker restarts and writes to no directory."
        : "Mockup off — the AD worker restarts and talks to the domain controller again.");
      await viewConsoleWorkers();
    } catch (e) {
      if (note) note.textContent = e.message;
      save.disabled = false;
    }
  });
}

// SQL_SEED_EXAMPLE is a seed small enough to read and complete enough to run a whole
// process against: the lookup examples/mssql-eintrittsmeldung.bpmn makes, the update it
// makes afterwards, and the answer for a person who is not there — which is the branch
// most models get wrong and the one a mockup is most useful for.
const SQL_SEED_EXAMPLE = JSON.stringify({
  answers: [
    {
      statement: "SELECT id, mail, abteilung FROM personen WHERE kuerzel = @p1",
      params: ["abo"],
      columns: ["id", "mail", "abteilung"],
      rows: [[7, "arno.boesch@example.com", "IT"]],
    },
    {
      // No params: the fallback for every other kuerzel. Nobody found, which is a
      // business answer and not a failure — the model's gateway is what reads it.
      statement: "SELECT id, mail, abteilung FROM personen WHERE kuerzel = @p1",
      columns: ["id", "mail", "abteilung"],
      rows: [],
    },
    {
      statement: "UPDATE personen SET aktiv = @aktiv WHERE id = @id",
      named: { id: 7, aktiv: true },
      affected: 1,
    },
    {
      // What a redelivered job meets on a real database, available on demand here.
      statement: "INSERT INTO personen (kuerzel, mail) VALUES (@p1, @p2)",
      error: "Violation of UNIQUE KEY constraint 'UQ_personen_kuerzel'",
    },
  ],
}, null, 2);

// wireSQLMock binds the database mockup switch: one PUT, and the supervised SQL
// workers are restarted holding the new setting. Writing it is admin-gated
// server-side, so a non-admin gets the refusal as a message rather than as a control
// that silently does nothing.
//
// The prepared answers are *content*, not a path, for the reason the AD seed is
// (ADR-0202): the Console is org-wide, and a path typed here belongs to whichever host
// happens to run the worker. A file chosen here is read in the browser and posted as
// text, so what an operator picks is what Atlas stores.
function wireSQLMock() {
  const save = document.getElementById("sqlmock-save");
  if (!save) return;
  const note = document.getElementById("sqlmock-note");
  const box = document.getElementById("sqlmock-seed");
  const state = document.getElementById("sqlmock-seed-state");
  const file = document.getElementById("sqlmock-seed-file");
  // Seeded from what is stored, so an operator who only flips the switch and saves does
  // not silently strip the name off a seed they never touched.
  let seedName = (state && state.dataset.seedName) || "";

  // describe reports what is loaded without claiming to have parsed it: the answer
  // count comes back from the server, which is the only side that actually parses.
  const describe = (text, name) => {
    if (!state) return;
    state.innerHTML = text.trim()
      ? `<b>${esc(name || "Prepared answers")}</b> — <span class="muted">not saved yet</span>`
      : `<span class="muted">No prepared answers — every statement will fail, naming itself.</span>`;
  };

  const pick = document.getElementById("sqlmock-seed-pick");
  if (pick && file) {
    pick.addEventListener("click", () => file.click());
    file.addEventListener("change", async () => {
      const f = file.files && file.files[0];
      if (!f) return;
      try {
        box.value = await f.text();
        seedName = f.name;
        describe(box.value, seedName);
        if (note) note.textContent = "Read from " + f.name + " — press Save to hand it to the workers.";
      } catch (e) {
        if (note) note.textContent = "Could not read that file: " + e.message;
      }
      file.value = ""; // so picking the same file again still fires a change
    });
  }

  const edit = document.getElementById("sqlmock-seed-edit");
  if (edit) {
    edit.addEventListener("click", () => {
      box.style.display = box.style.display === "none" ? "block" : "none";
      if (box.style.display === "block") box.focus();
    });
  }

  const example = document.getElementById("sqlmock-seed-example");
  if (example) {
    example.addEventListener("click", () => {
      box.value = SQL_SEED_EXAMPLE;
      seedName = "example-answers.json";
      box.style.display = "block";
      describe(box.value, seedName);
      if (note) note.textContent = "An example seed — press Save to hand it to the workers.";
    });
  }

  const clear = document.getElementById("sqlmock-seed-clear");
  if (clear) {
    clear.addEventListener("click", () => {
      box.value = "";
      seedName = "";
      describe("", "");
      if (note) note.textContent = "Removed — press Save to start from a mockup with no answers.";
    });
  }

  save.addEventListener("click", async () => {
    const enabled = document.getElementById("sqlmock-on").checked;
    const seed = box.value.trim();
    save.disabled = true;
    try {
      await api("PUT", "/api/v1/settings/sql-mock", { enabled, seed, seedName });
      toast(enabled
        ? "Mockup on — the SQL workers restart and reach no database."
        : "Mockup off — the SQL workers restart and talk to their databases again.");
      await viewConsoleWorkers();
    } catch (e) {
      if (note) note.textContent = e.message;
      save.disabled = false;
    }
  });
}

// wireSecretsManagement binds the encrypted-vault panel (ADR-0069): a "New secret"
// upsert form, per-row "Set value" (rotate) and "Delete". Secrets are keyed by name,
// have no enable/disable, and are write-only — the value is never read back, so a set
// is an idempotent PUT and the UI only ever sends values, never displays them. When
// the vault is denied (non-admin) or unconfigured there is nothing to wire.
function wireSecretsManagement(secrets, state, workers) {
  if (state !== "ok") return;
  const reload = () => viewConsoleSecrets();
  const put = (name, value) => api("PUT", "/api/v1/secrets/" + encodeURIComponent(name), { value });
  const slot = document.getElementById("secret-form-slot");
  const newBtn = document.getElementById("new-secret");
  if (newBtn && slot) {
    newBtn.addEventListener("click", () => {
      if (slot.dataset.open === "1") { slot.innerHTML = ""; slot.dataset.open = ""; return; }
      slot.dataset.open = "1";
      slot.innerHTML = `<form class="secret-form" style="margin:4px 0 14px">
        <div style="display:grid;gap:8px;grid-template-columns:1fr 1fr auto;align-items:end">
          <label class="field" style="margin:0"><span>Name</span><input name="name" placeholder="risk_token" required/></label>
          <div id="secret-value-slot">${secretValueFieldHTML(null)}</div>
          <button class="btn" type="submit" title="Save this secret to the vault">Save</button>
        </div>
        <div id="secret-hint-slot"></div>
        <p class="secret-error" hidden></p></form>`;
      const form = slot.querySelector("form");
      const nameIn = form.querySelector('[name="name"]');
      const valueSlot = form.querySelector("#secret-value-slot");
      const hintSlot = form.querySelector("#secret-hint-slot");
      const err = form.querySelector(".secret-error");
      let shape = null;
      // The name *is* the binding: the moment it matches a worker's token
      // reference, the form knows what the value has to be and says so — before it
      // is typed, rather than after it has failed.
      const syncShape = () => {
        const next = secretShapeFor(workers, nameIn.value.trim());
        const kindChanged = Boolean(next && next.skeleton) !== Boolean(shape && shape.skeleton);
        shape = next;
        hintSlot.innerHTML = nameIn.value.trim() ? secretHintHTML(shape) : "";
        if (kindChanged) valueSlot.innerHTML = secretValueFieldHTML(shape);
      };
      nameIn.addEventListener("input", syncShape);
      form.addEventListener("click", (e) => {
        if (!e.target.closest("[data-fill]") || !shape) return;
        form.querySelector('[name="value"]').value = JSON.stringify(shape.skeleton, null, 2);
      });
      form.addEventListener("submit", async (e) => {
        e.preventDefault();
        const f = new FormData(e.target);
        const name = (f.get("name") || "").trim();
        const value = f.get("value") || "";
        const problem = checkSecretValue(secretShapeFor(workers, name), value);
        err.hidden = !problem;
        err.textContent = problem;
        if (problem) return;
        try {
          await put(name, value);
          toast("Secret saved", "ok");
          reload();
        } catch (e2) { toast("Could not save secret: " + e2.message, "err"); }
      });
    });
  }
  const rows = document.getElementById("secret-rows");
  if (rows) {
    rows.addEventListener("click", async (e) => {
      const btn = e.target.closest("button[data-sact]");
      if (!btn) return;
      const name = btn.closest("tr").dataset.name;
      if (!name) return;
      try {
        if (btn.dataset.sact === "set") {
          toggleSetSecret(btn.closest("tr"), name, workers, put, reload);
          return;
        } else if (btn.dataset.sact === "delete") {
          if (!window.confirm(`Delete secret "${name}"? A worker referencing it will resolve to no token.`)) return;
          await api("DELETE", "/api/v1/secrets/" + encodeURIComponent(name));
        }
        reload();
      } catch (err) { toast("Secret update failed: " + err.message, "err"); }
    });
  }
}

// toggleSetSecret expands (or collapses) an inline panel under a secret's row for
// rotating its value (ADR-0155). It replaced a one-line window.prompt, which was the
// wrong instrument for the job in two ways: a JSON credential bundle is several lines
// that have to be pasted and read back, and a prompt can say nothing about what the
// value is supposed to be — so the field that most needed an explanation was the one
// field in the console that could not carry one.
function toggleSetSecret(row, name, workers, put, reload) {
  const existing = row.nextElementSibling;
  if (existing && existing.classList.contains("secret-set-row")) {
    existing.remove();
    return;
  }
  const shape = secretShapeFor(workers, name);
  const panel = document.createElement("tr");
  panel.className = "secret-set-row";
  panel.innerHTML = `<td colspan="2" style="background:var(--surface); padding:12px 18px">
    <form class="secret-form">
      ${secretHintHTML(shape)}
      ${secretValueFieldHTML(shape)}
      <p class="muted" style="font-size:12px;margin:6px 0 0">Replaces the stored value for
        <span class="chip">${esc(name)}</span>. It is sealed at rest and never shown again.</p>
      <p class="secret-error" hidden></p>
      <div style="display:flex;gap:8px;margin-top:10px">
        <button class="btn" type="submit" title="Save the new value for this secret">Save value</button>
        <button class="btn neutral" type="button" data-cancel title="Cancel without changing the secret">Cancel</button>
      </div>
    </form></td>`;
  row.after(panel);
  const form = panel.querySelector("form");
  const err = form.querySelector(".secret-error");
  form.querySelector("[data-cancel]").addEventListener("click", () => panel.remove());
  const fill = form.querySelector("[data-fill]");
  if (fill) {
    fill.addEventListener("click", () => {
      form.querySelector('[name="value"]').value = JSON.stringify(shape.skeleton, null, 2);
    });
  }
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    const value = new FormData(e.target).get("value") || "";
    const problem = checkSecretValue(shape, value);
    err.hidden = !problem;
    err.textContent = problem;
    if (problem) return;
    try {
      await put(name, value);
      toast("Secret updated", "ok");
      reload();
    } catch (e2) {
      err.hidden = false;
      err.textContent = e2.message;
    }
  });
  form.querySelector('[name="value"]').focus();
}

// editDmnRef opens the decision editor on a reference's model. Editing overwrites
// the model in place under the same handle, so the reference (and any
// business-rule-task selection) stays valid; a rename in the editor is mirrored onto
// the reference by the editor itself. A reference with no locally editable model (a
// remote temis service, or a dangling handle) has nothing to open, and says so here
// rather than navigating to an editor that would only report the same thing.
function editDmnRef(ref) {
  if (!ref.modelRef) {
    toast(tr("artifact.ref.notEditable"), "err");
    return;
  }
  location.hash = "#/modeler/dmn/e/" + encodeURIComponent(ref.id);
}

// pickApplication asks which application something new goes into: every process,
// decision and form belongs to one (ADR-0544).
// Resolves to the application's id, or "" when the dialog is cancelled or there is
// none the caller may write to.
async function pickApplication(title) {
  let apps = [];
  try { apps = (await api("GET", "/api/v1/applications")) || []; } catch (e) { toast(e.message, "err"); return ""; }
  const writable = apps.filter((p) => !p.protected && roleRank(p.myRole) >= 2)
    .sort((a, b) => (a.name || "").localeCompare(b.name || ""));
  if (!writable.length) { toast(tr("application.pick.none"), "err"); return ""; }
  const picked = await openPickModal({
    title, label: tr("application.pick.label"), hint: tr("application.pick.hint"), okLabel: tr("application.pick.ok"),
    options: writable.map((p) => ({ value: p.id, label: p.name })),
  });
  return picked ? picked.option.value : "";
}

// routeIntoApplication sends a "new …" address that names no application to the same
// address inside the one the author picks, or back to the Modeler home. prefix is the
// part of path the application goes after.
async function routeIntoApplication(path, prefix, title) {
  const pid = await pickApplication(title);
  const next = pid ? path.replace(prefix, `${prefix}/p/${encodeURIComponent(pid)}`) : "#/modeler";
  location.replace(location.pathname + location.search + next);
}

// adoptUnassigned files what belongs to no application under one, many at once
// (ADR-0544).
async function adoptUnassigned(projects, reload) {
  let unassigned;
  try { unassigned = await api("GET", "/api/v1/unassigned"); } catch (e) { toast(e.message, "err"); return; }
  const apps = (projects || []).filter((p) => !p.protected && roleRank(p.myRole) >= 2)
    .sort((a, b) => (a.name || "").localeCompare(b.name || ""));
  if (await openAdoptDialog({ api, apps, unassigned, toast })) await reload();
}

// moveDmnRef reassigns a DMN reference to another application.
async function moveDmnRef(id, projectId, reload) {
  try {
    await api("PATCH", `/api/v1/dmnrefs/${encodeURIComponent(id)}`, { projectId });
  } catch (e) { toast(tr("artifact.ref.moveFailed", { error: e.message }), "err"); }
  await reload();
}

// referenceStoredModel puts a reference back on a model in the store that has none,
// which is the recovery from having deleted the last one
// (ADR-0330). It re-uses the existing
// handle rather than re-uploading, so the model is *recovered* rather than copied —
// a re-upload would file a second model under a suffixed handle (ADR-0222).
async function referenceStoredModel(handle, suggested, reload, projectId = "") {
  // The reference is filed under an application like everything else
  // (ADR-0544); from Not assigned, it asks which.
  const pid = projectId || await pickApplication(tr("application.pick.titleDecision"));
  if (!pid) return;
  const name = (window.prompt(tr("artifact.ref.namePrompt"), suggested || handle) || "").trim();
  if (!name) return;
  try {
    await api("POST", "/api/v1/dmnrefs", { name, modelRef: handle, projectId: pid });
    toast(tr("artifact.ref.added", { name }), "ok");
  } catch (e) { toast(tr("artifact.ref.addFailed", { error: e.message }), "err"); return; }
  await reload();
}

// deleteStoredModel removes a model file nothing points at — the end of the road
// ADR-0330 opened by making it visible (ADR-0336).
// It is offered only on an unreferenced row, and the server refuses a referenced
// handle anyway.
//
// The sentence says what survives, because that is what a reader is unsure of: a
// decision already deployed from this model keeps evaluating, since its record
// carries its own copy and never reads the file.
async function deleteStoredModel(handle, reload) {
  if (!window.confirm(tr("artifact.model.confirmDelete", { handle }))) return;
  try {
    await api("DELETE", `/api/v1/dmn-models/${encodeURIComponent(handle)}`);
    toast(tr("artifact.model.deleted", { handle }), "ok");
  } catch (e) { toast(tr("artifact.model.deleteFailed", { error: e.message }), "err"); }
  await reload();
}

async function deleteDmnRef(id, reload) {
  // The impact is a read and may fail; when it does the confirm falls back to the
  // plain sentence rather than blocking a deletion the author is entitled to make.
  let impact = null;
  try { impact = await api("GET", `/api/v1/dmnrefs/${encodeURIComponent(id)}/impact`); } catch { impact = null; }
  if (!window.confirm(refDeleteWarning(impact))) return;
  try {
    await api("DELETE", `/api/v1/dmnrefs/${encodeURIComponent(id)}`);
    toast(tr("artifact.ref.deleted"), "ok");
  } catch (e) { toast(tr("artifact.ref.deleteFailed", { error: e.message }), "err"); }
  await reload();
}

// A decision that exists only as a draft has nothing behind it, so deleting the
// draft is deleting the decision (ADR-0321) — said plainly, because
// the same word on a decision that *is* in the model means only "throw away the
// unsaved work".
async function deleteDecisionDraft(id, reload) {
  if (!window.confirm(tr("artifact.decisionDraft.confirmDelete"))) return;
  try {
    await api("DELETE", `/api/v1/dmn-drafts/${encodeURIComponent(id)}`);
    toast(tr("artifact.decisionDraft.deleted"), "ok");
  } catch (e) { toast(tr("artifact.draft.deleteFailed", { error: e.message }), "err"); }
  await reload();
}

async function deleteForm(id, reload) {
  if (!window.confirm(tr("artifact.form.confirmDelete"))) return;
  try {
    await api("DELETE", `/api/v1/forms/${encodeURIComponent(id)}`);
    toast(tr("artifact.form.deleted"), "ok");
  } catch (e) { toast(tr("artifact.form.deleteFailed", { error: e.message }), "err"); }
  await reload();
}

// refStatusHTML renders a DMN reference's deploy-time validation outcome: valid
// (with decision count), resolved-but-invalid, or unresolved.
function refStatusHTML(res) {
  if (res.valid) {
    const n = (res.decisions || []).length;
    return `<span class="pill ok"><span class="dot"></span>${esc(tr("application.ref.valid"))}</span>${n ? ` <span class="muted" style="font-size:12px">· ${esc(trPlural("application.ref.decisions", n))}</span>` : ""}`;
  }
  if (res.resolved) return `<span class="pill err"><span class="dot"></span>${esc(tr("application.ref.invalid"))}</span>`;
  return `<span class="pill warn"><span class="dot"></span>${esc(tr("application.ref.unresolved"))}</span>`;
}

// applyRefStatus writes a validation result into a reference row's status cell.
function applyRefStatus(id, res) {
  const el = document.querySelector(`[data-refstatus="${id}"]`);
  if (!el) return;
  el.className = "";
  el.style.fontSize = "12px";
  el.innerHTML = refStatusHTML(res);
  el.title = res.message || "";
}

// validateDmnRef resolves one reference's temis model and compiles it — the same
// deploy-time gate the server runs — and shows the outcome inline.
async function validateDmnRef(id) {
  const el = document.querySelector(`[data-refstatus="${id}"]`);
  if (el) { el.className = "muted"; el.textContent = tr("application.ref.validating"); }
  try {
    applyRefStatus(id, await api("POST", `/api/v1/dmnrefs/${encodeURIComponent(id)}/validate`));
  } catch (e) {
    if (el) { el.className = "muted"; el.textContent = tr("application.ref.notValidated"); }
    toast(tr("application.validate.failed", { error: e.message }), "err");
  }
}

// validateProject runs the project preflight — resolve + validate every DMN
// reference — and reflects each result plus an overall verdict.
async function validateProject(projectId) {
  try {
    const rep = await api("POST", `/api/v1/applications/${encodeURIComponent(projectId)}/validate`);
    for (const r of rep.references) applyRefStatus(r.id, r);
    toast(tr(rep.ok ? "application.validate.allValid" : "application.validate.someInvalid"),
      rep.ok ? "ok" : "err");
  } catch (e) { toast(tr("application.validate.appFailed", { error: e.message }), "err"); }
}

// deployProject publishes the whole application: the server validates its DMN
// references (the deploy-time gate) and, only if all pass, deploys its BPMN
// diagrams together as runnable definitions (the ADR-0128 headline "Publish"
// action). A refusal (409) carries the reason and the per-reference results,
// which we surface without a reload; a success reloads so the new definitions
// show under "Deployed". Uses a raw fetch so the refusal body (which is not an
// {error} shape) is read instead of thrown away.
async function deployProject(id, reload) {
  if (!window.confirm("Publish this application? Its rules are validated, then its BPMN diagrams are deployed together as runnable definitions.")) return;
  let rep;
  try {
    const res = await fetch(`/api/v1/applications/${encodeURIComponent(id)}/deploy`, { method: "POST" });
    rep = await res.json();
    if (res.ok && rep.deployed) {
      const n = (rep.definitions || []).length;
      const warnings = rep.warnings || [];
      const what = n ? `Published ${n} definition${n === 1 ? "" : "s"}` : "Nothing to publish in this application";
      toast(warnings.length
        ? `${what} — with ${warnings.length} warning${warnings.length === 1 ? "" : "s"}`
        : what, warnings.length ? "warn" : "ok");
      await reload();
      // After the reload, so the block is not wiped by it. A publish that deployed
      // fine can still name a worker nobody configured; the server does not refuse it
      // (ADR-0158), so this is the moment to say so, while the operator is here.
      if (warnings.length) showDeployWarnings(warnings);
      return;
    }
  } catch (e) {
    toast("publish failed: " + e.message, "err");
    return;
  }
  // Refused (or a server error): show why and reflect any DMN results in place.
  toast(rep.reason || rep.error || "Publish refused", "err");
  for (const r of rep.references || []) applyRefStatus(r.id, r);
}

// showDeployWarnings reports what a publish deployed anyway. It is a dialog rather
// than a block on the page because publishing reloads the view: a banner rendered into
// it would be gone before it was read, and a toast has nowhere to put a list.
//
// The Modeler's own deploy has said this since ADR-0158; the publish route said
// nothing at all, which is how a model reaches production naming a worker nobody
// created (ADR-0287). Same class as the editor's
// panel, so the two read alike.
function showDeployWarnings(warnings) {
  const ov = document.createElement("div");
  ov.className = "modal-ov";
  ov.innerHTML = `
    <div class="modal confirm-modal" role="dialog" aria-modal="true" aria-label="Deploy warnings">
      <div class="modal-head"><h2>Published, with warnings</h2></div>
      <div class="modal-body">
        <div class="deploy-warnings"><b>&#9888; Deployed, but this will not run as written:</b>
          <ul>${warnings.map((w) => `<li>${esc(w)}</li>`).join("")}</ul></div>
      </div>
      <div class="modal-foot"><button type="button" class="btn" data-done title="Close this dialog">Close</button></div>
    </div>`;
  document.body.appendChild(ov);
  const close = () => { ov.remove(); document.removeEventListener("keydown", onKey); };
  const onKey = (e) => { if (e.key === "Escape") close(); };
  document.addEventListener("keydown", onKey);
  ov.addEventListener("mousedown", (e) => { if (e.target === ov) close(); });
  ov.querySelector("[data-done]").addEventListener("click", close);
  ov.querySelector("[data-done]").focus();
}

// downloadApplicationSource downloads the application's package (ADR-0134, ADR-0467):
// its source tree — a manifest plus its drafts and forms as native .bpmn and
// .form.json files — in one .tar.gz, with the catalogues ticked in the dialog and
// their groups and people as questions answered by name. The dialog also asks whether
// the constant values travel, and lists what the processes need from the target that
// no download carries. The download itself is a plain same-origin navigation, so the
// session cookie authenticates it, exactly as the console's backup download does.
async function downloadApplicationSource(id) {
  let info;
  try {
    info = await api("GET", `/api/v1/applications/${encodeURIComponent(id)}/needs`);
  } catch (e) {
    toast(tr("transfer.needsFailed", { error: e && e.message || e }), "err");
    return;
  }
  const url = await openSourceDownload({ id, info, preview: (u) => api("GET", u) });
  if (url) window.location.href = url;
}

// downloadApplicationPackages downloads several applications as one package set
// (ADR-0593): the dialog lists the applications this person
// may read — less those the platform manages, which every installation brings itself
// — and offers the catalogues that sell the ticked ones, once for all of them. The
// download is a plain same-origin navigation, as the single application's is.
async function downloadApplicationPackages() {
  let applications;
  try {
    applications = (await api("GET", "/api/v1/applications")).filter((a) => !a.protected);
  } catch (e) {
    toast(tr("transfer.needsFailed", { error: e && e.message || e }), "err");
    return;
  }
  const url = await openPackageSetDownload({
    applications,
    needs: (id) => api("GET", `/api/v1/applications/${encodeURIComponent(id)}/needs`),
    preview: (u) => api("GET", u),
  });
  if (url) window.location.href = url;
}

// packageCall sends one request of a package import and answers its status and body
// rather than throwing: a 422 with questions is a step of the import, not a failure.
async function packageCall(method, path, body, type) {
  const opts = { method };
  if (body instanceof Uint8Array) {
    opts.body = body;
    opts.headers = { "Content-Type": type };
  } else if (body !== undefined) {
    opts.body = JSON.stringify(body);
    opts.headers = { "Content-Type": "application/json" };
  }
  const res = await fetch(path, opts);
  const data = await res.json().catch(() => null);
  return { status: res.status, data };
}

// importApplicationSource installs an application package, or a source tree, which is
// a package without a shop. Which application it lands in is not this dialog's
// choice: the tree's manifest carries the portable key, so the server updates the
// application that key names or creates it when this server has never seen it
// (ADR-0134). An import never deletes — artifacts the tree omits are reported back and
// left alone — and never replaces unasked: the plan comes first, and whatever differs
// from this server's, constants and catalogues included, is listed to tick or leave
// (ADR-0467). A package with catalogues has their groups and people answered from this
// server's directory, asking for any it cannot find; the application is then
// published, because the products are bound to its processes, and the catalogues
// imported. What the processes need and this server does not have yet is named once
// the import is in.
function importApplicationSource(reload) {
  const picker = document.createElement("input");
  picker.type = "file";
  picker.accept = ".gz,.tgz,application/gzip";
  picker.addEventListener("change", async () => {
    const file = picker.files[0];
    if (!file) return;
    try {
      const out = await importPackage(file, { call: packageCall, title: tr("package.title") });
      if (!out) return;
      if (out.set) {
        // A package set: several applications, reported together, and then what
        // each still lacks here, one after the other.
        toast(packageSummary(out), "ok");
        await reload();
        for (const [i, p] of out.packages.entries()) {
          const warnings = [...p.warnings, ...(i === out.packages.length - 1 ? out.warnings : [])];
          const report = { ...p.source, warnings };
          if (needsReport(report)) await showImportNeeds(report);
        }
        return;
      }
      const data = out.source;
      const shop = packageSummary(out);
      const parts = [tr(data.created ? "home.import.created" : "home.import.imported",
        { name: data.name, summary: outcomeSummary(data.artifacts) })];
      if (data.untracked && data.untracked.length) parts.push(trPlural("home.import.untracked", data.untracked.length));
      if (shop) parts.push(shop);
      toast(parts.join(" · "), "ok");
      await reload();
      const report = { ...data, warnings: out.warnings };
      if (needsReport(report)) await showImportNeeds(report);
    } catch (e) {
      toast(tr("import.failed", { error: e && e.message || e }), "err");
    }
  });
  picker.click();
}

// publishApplication is the ADR-0128 headline action: ship the whole application as
// one bundle and record the release it becomes. It shows the version the publish
// will mint (v(n) → v(n+1)) and takes an optional changelog note. A refused bundle
// deploys nothing and records no release, so the version does not advance.
async function publishApplication(id, reload) {
  let next = 1;
  try {
    const releases = await api("GET", `/api/v1/applications/${encodeURIComponent(id)}/releases`);
    if (releases.length) next = releases[0].version + 1;
  } catch { /* best-effort: fall back to "the next version" without a number */ }

  const note = window.prompt(tr("application.publish.prompt", { next }), "");
  if (note == null) return; // cancelled

  let rep;
  try {
    const res = await fetch(`/api/v1/applications/${encodeURIComponent(id)}/publish`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ note: note.trim() }),
    });
    rep = await res.json();
    if (res.ok && rep.deployed) {
      const n = (rep.definitions || []).length;
      const v = rep.release ? `v${rep.release.version}` : "";
      toast(trPlural("application.publish.done", n, { v }), "ok");
      await reload();
      return;
    }
  } catch (e) {
    toast(tr("application.publish.failed", { error: e.message }), "err");
    return;
  }
  toast(rep.reason || rep.error || tr("application.publish.refused"), "err");
  for (const r of rep.references || []) applyRefStatus(r.id, r);
}

// summarizeFromServer builds the per-process running/finished rollup the Instances
// overview renders from the server's lean instance summary (one row per definition,
// GET /api/v1/instances/summary), so the page never fetches and enriches every
// instance — the shape that made this page unreachable during a large-scale flood.
// Rows share a processId across versions, so counts are summed per processId.
function summarizeFromServer(rows) {
  const byProc = new Map();
  for (const r of rows) {
    if (!r.processId) continue; // orphaned instance (its definition was deleted)
    let s = byProc.get(r.processId);
    if (!s) { s = { running: 0, finished: 0, latestCompletedAt: 0 }; byProc.set(r.processId, s); }
    s.running += r.active;
    s.finished += r.completed;
    if (r.latestCompletedAt > s.latestCompletedAt) s.latestCompletedAt = r.latestCompletedAt;
  }
  return byProc;
}

// procTable is the Instances overview's table of process rows. The list draws one, and
// grouping by application draws one per application (ADR-0034), so both arrangements
// share the columns, the row markup and the shared sort and filter enhancer.
function procTable(dtKey, body, tbodyId) {
  return `<div class="card" style="padding:0">
      <table data-dt-key="${esc(dtKey)}">
        <thead><tr><th>Process</th><th>Versions</th><th>Running</th><th>Incidents</th><th>Finished</th><th>Last activity</th><th></th></tr></thead>
        <tbody${tbodyId ? ` id="${esc(tbodyId)}"` : ""}>${body}</tbody>
      </table>
    </div>`;
}

// The Instances overview's arrangement, remembered per browser: "process" is the one
// list it always had and stays the default; "application" groups the same rows under
// the application each process is filed in.
const OPS_GROUP_KEY = "atlas.ops.groupBy";
function opsGroupMode() {
  try { return localStorage.getItem(OPS_GROUP_KEY) === "application" ? "application" : "process"; } catch { return "process"; }
}

// groupByApplication buckets the overview's process groups by the application their
// latest version is filed in — every version moves together (PATCH /processes/{key}),
// so the latest speaks for them all. The buckets are ordered by name; a process filed
// nowhere, or under an application whose name the server withholds (one deleted, or
// one this person cannot read), goes to the trailing not-assigned bucket, as the
// Modeler's deployed list files it.
function groupByApplication(groups) {
  const byApp = new Map();
  const rest = [];
  for (const g of groups) {
    const id = g.latest.projectId;
    const name = g.latest.applicationName;
    if (!id || !name) { rest.push(g); continue; }
    if (!byApp.has(id)) byApp.set(id, { id, name, groups: [] });
    byApp.get(id).groups.push(g);
  }
  const buckets = [...byApp.values()].sort((a, b) =>
    a.name.localeCompare(b.name, undefined, { sensitivity: "base" }) || a.id.localeCompare(b.id));
  if (rest.length) buckets.push({ id: "", name: tr("application.notAssigned"), groups: rest });
  return buckets;
}

async function viewInstances() {
  view.innerHTML = `
    <div class="between">
      <h1>Instances</h1>
      <div class="row">
        <button class="btn" id="demo" title="Deploy a ready-made demo process with a task that parks a token">Deploy demo</button>
        <button class="btn neutral" id="refresh" title="Reload the instance list now">Refresh</button>
      </div>
    </div>
    <p class="muted">One row per deployed process. Open a process to pick a version, then
    watch all of its instances at once (every token on the diagram) or select a single
    instance to isolate it — with its variables shown below the diagram. Each instance
    listed under the diagram has a <b>&#9654; Replay</b> link to walk it step by step. A
    process with a stuck token is flagged in the <b>Incidents</b> column, which opens the
    version holding it. Start the demo to park a token on a waiting task.</p>
    <div class="ops-toolbar">
      <form class="ops-jump" id="inst-jump" title="Open a specific instance's replay by its key">
        <input id="inst-key" type="text" inputmode="numeric" placeholder="Instance key…" aria-label="Instance key" spellcheck="false"/>
        <button class="btn neutral ops-jump-go" type="submit" title="Open this instance's replay" aria-label="Open replay">&rarr;</button>
      </form>
      <div class="seg" id="inst-group" role="group" aria-label="${esc(tr("ops.group.label"))}">
        <button type="button" data-group="process" title="${esc(tr("ops.group.processTitle"))}">${esc(tr("ops.group.process"))}</button>
        <button type="button" data-group="application" title="${esc(tr("ops.group.applicationTitle"))}">${esc(tr("ops.group.application"))}</button>
      </div>
    </div>
    <form class="ops-varsearch" id="var-search" title="Find instances by the content of their process variables">
      <span class="ops-search">
        <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><circle cx="7" cy="7" r="4.5"/><path d="M11 11l3 3"/></svg>
        <input id="var-q" type="text" placeholder="Search instances by variable or key — e.g. customerType=Business" aria-label="Search instances by variable or key" spellcheck="false" autocomplete="off"/>
      </span>
      <button class="btn" type="submit" title="Find instances whose process variables match">Search variables</button>
      <button class="btn ghost" type="button" id="var-clear" hidden title="Clear the variable search and its results">Clear</button>
    </form>
    <p class="muted var-hint" style="font-size:12px;margin:-4px 2px 12px">A bare instance key is looked up directly — one read, whatever the instance count. Otherwise: contains <code>=</code> → structured <code>name=value</code> (name exact), else the term is matched against variable names and values. A term is matched <b>whole</b>: <code>kdnr=MT-100</code> finds <code>MT-100</code> and not <code>MT-10001</code>. Widen it yourself with <code>*</code> for any run of characters and <code>?</code> for exactly one — <code>*MT-1*</code> for anything containing <code>MT-1</code> — and write <code>\\*</code> or <code>\\?</code> to search for those characters themselves. A variable the model declares <code>atlas:searchable</code> is found by index when the search is narrowed to one version.</p>
    <div id="var-panel" hidden></div>
    <div id="ops-inc-note"></div>
    <div id="proc-card">${procTable("instances", '<tr><td colspan="7" class="empty">Loading…</td></tr>', "rows")}</div>`;
  const procCard = document.getElementById("proc-card");

  let allGroups = [];
  let loaded = false;
  let summary = new Map();
  let runningByDef = new Map();
  // Unresolved incidents per definition, for the per-process rows. Keys are
  // stringified so a JSON number and a string key can't miss each other (ADR-0151).
  // The per-instance bucket that used to sit beside this is gone: a search row now
  // carries its own count (see runVarSearch).
  let incByDef = new Map();
  let incTruncated = false;
  // Short and fixed-width-ish (dd.mm.yyyy hh:mm): an overview column wants the day and
  // the time, not seconds, and it must not wrap onto a second line. completedAt is ns.
  const fmtNano = (ns) => (ns ? fmtDateTime(ns / 1e6, { seconds: false }) : "—");

  // loadIncidents counts the server's unresolved incidents per definition, once per
  // refresh, off the incident *summary* rather than off the list
  // (ADR-0337). One column of this table needs a number, and the row
  // list answered it by transferring every incident on the server — megabytes of
  // near-identical JSON per refresh under the flood this column exists to flag. The
  // summary is one line per cause whatever the population, and a per-definition count is
  // its groups summed. It stays a separate read: the instances summary endpoint is O(1)
  // per definition by design (ADR-0083) and must not grow a scan.
  const loadIncidents = async () => {
    try {
      const sum = await api("GET", "/api/v1/incidents/summary");
      const groups = (sum && sum.groups) || [];
      // A group the cap left out is still counted in `total`, so the column is a lower
      // bound in exactly that case — said out loud below rather than quietly undercounted.
      incTruncated = !!(sum && sum.groupsTruncated);
      incByDef = new Map();
      for (const g of groups) {
        if (!g.processDefKey) continue;
        const d = String(g.processDefKey);
        incByDef.set(d, (incByDef.get(d) || 0) + (g.count || 0));
      }
    } catch { /* best-effort: the lists still render, just without the flags */ }
    const note = document.getElementById("ops-inc-note");
    if (note) {
      note.innerHTML = incTruncated
        ? `<p class="muted" style="font-size:12px;margin:0 2px 8px">More causes than one page holds — the counts below are a lower bound. Work through them in <a href="#/operations/incidents">Incidents</a>.</p>`
        : "";
    }
  };

  // Which search hits are stuck is answered by the server, on the row, and used to be
  // answered here by bucketing GET /api/v1/incidents — the whole list, capped at 5 000
  // — and flagging a key that turned up in the bucket. Past that cap the bucket is a
  // page: an instance beyond it carried no flag and rendered as a plain "active", which
  // is the word an operator reads as healthy. Measured at 5 200 parked instances, 200
  // came back unflagged, and the truncation header saying so was never read. The row's
  // own `incidents` is counted through that instance's element index and is exact
  // (ADR-0365).
  // incidentCell renders one process row's Incidents cell: the total over every
  // version, linking to the version that actually holds them. Linking to the latest
  // version instead would land the operator on an empty diagram whenever the fault
  // sits on an older one — the case where this flag matters most.
  const incidentCell = (g) => {
    let total = 0, top = 0, topVersion = null, versionsWith = 0;
    for (const v of g.versions) {
      const n = incByDef.get(String(v.key)) || 0;
      if (!n) continue;
      total += n;
      versionsWith++;
      if (n > top) { top = n; topVersion = v; }
    }
    if (!total) return { total: 0, html: '<span class="muted">0</span>' };
    const title = versionsWith > 1
      ? `${total} unresolved incidents across ${versionsWith} versions — opens v${topVersion.version}, which holds ${top}; the version picker reaches the rest`
      : `${total} unresolved incident${total === 1 ? "" : "s"} on v${topVersion.version} — open its live view, where the diagram marks every stuck token`;
    return {
      total,
      html: `<a class="pill err" href="#/operations/p/${topVersion.key}" title="${esc(title)}">&#9888; ${total}</a>`,
    };
  };

  // rowHtml draws one process row — the same in the list and in an application's group.
  const rowHtml = (g) => {
    const s = summary.get(g.processId) || { running: 0, finished: 0, latestCompletedAt: 0 };
    const label = g.latest.name || g.processId;
    const sub = g.latest.name
      ? `<div class="muted" style="font-size:12px">${esc(g.processId)}</div>` : "";
    const tag = g.latest.versionTag ? ` <span class="ver-tag" title="Version tag">${esc(g.latest.versionTag)}</span>` : "";
    // A deactivated definition stays deployed and keeps its running instances, but does
    // not auto-start new ones from its timer/message/signal start events (ADR-0119).
    // Flag it here too; the Activate/Deactivate toggle lives in the Modeler's Deployed list.
    const inactiveBadge = g.latest.active === false
      ? ` <span class="pill warn" title="Deployed but paused: no new instances auto-start from its timer, message, or signal start events">Inactive</span>`
      : "";
    // Compact and non-wrapping: the latest version reads at a glance, the count of
    // older ones is a small badge (the full phrasing lives in the tooltip), so the
    // cell can't break mid-phrase in a narrow column.
    const versions = (g.versions.length === 1
      ? `v${g.latest.version}`
      : `v${g.latest.version} <span class="ver-count" title="${g.versions.length} versions deployed · latest v${g.latest.version}">${g.versions.length}</span>`) + tag;
    const running = s.running
      ? `<span class="pill ok"><span class="dot"></span>${s.running}</span>`
      : '<span class="muted">0</span>';
    const collab = g.latest.collaborationKey
      ? `<a class="replay-link" href="#/operations/c/${g.latest.collaborationKey}" title="Replay the message flow between pools">⇄ Replay</a>`
      : "";
    // Row actions: one primary Open plus an overflow menu, so every row is the same
    // height and the destructive bulk-terminate doesn't shout from each row (it is
    // one click deeper, the same ⋯ pattern the Modeler's rows use).
    const openHref = `#/operations/p/${g.latest.key}`;
    const menuItems = [
      { label: "Open", icon: "→", href: openHref },
      // Who the process talks to, whichever files its partners were deployed from
      // (ADR-0559). In the menu, not beside the name: it is offered for every process,
      // since the answer is derived, and a link on every row crowded the column.
      { label: tr("ix.link"), icon: "⇆", href: `#/operations/interactions/${encodeURIComponent(g.processId)}` },
    ];
    // Reading what changed between two versions needs no role beyond seeing them
    // (ADR-0530).
    if (g.versions.length > 1) {
      menuItems.push({ label: tr("cmp.menu"), icon: "≠", act: "compare", data: { proc: g.processId } });
    }
    if (s.running) {
      // Migrating sits above terminating deliberately: both drain a version, but one
      // keeps the work and the other discards it, and the one that keeps it should be
      // the one an operator reaches first (ADR-0162).
      if (g.versions.length > 1) {
        menuItems.push({ sep: true }, { label: "Migrate running instances…", icon: "⇄", act: "migrate", data: { proc: g.processId } });
      }
      menuItems.push(
        { sep: true },
        { label: "Terminate all running", icon: "⛔", act: "term", data: { proc: g.processId }, danger: true },
      );
    }
    // Deleting finished instances for good is an administrator's, and offered only
    // where there are some (ADR-0486). The
    // dialog reads its own counts: the Finished column counts every instance that
    // ever finished, including the ones already deleted.
    if (s.finished && mayUse("admin")) {
      menuItems.push(
        { sep: true },
        { label: tr("purge.menu"), icon: "✕", act: "purge", data: { proc: g.processId }, danger: true },
      );
    }
    // A running count says nothing about a token being *stuck*: an instance parked
    // behind an incident is counted as running like any other (ADR-0151).
    const inc = incidentCell(g);
    return `<tr>
      <td data-filter="${esc(label + " " + g.processId)}"><a href="#/operations/p/${g.latest.key}"><b>${esc(label)}</b></a>${inactiveBadge}${collab}${sub}</td>
      <td data-sort="${g.versions.length}">${versions}</td>
      <td data-sort="${s.running || 0}">${running}</td>
      <td data-sort="${inc.total}">${inc.html}</td>
      <td data-sort="${s.finished || 0}">${s.finished || '<span class="muted">0</span>'}</td>
      <td class="muted nowrap" data-sort="${s.latestCompletedAt || 0}">${esc(fmtNano(s.latestCompletedAt))}</td>
      <td class="row-actions"><a class="btn ghost" href="${openHref}">Open</a>${dropdown("⋯", "icon-btn", menuItems)}</td>
    </tr>`;
  };

  // groupHead is one application's heading in the grouped arrangement: its name, a
  // link to its page, and what its processes hold summed over every version, so a
  // folded group still says whether anything in it runs or is stuck.
  const groupHead = (b, sec) => {
    let running = 0, finished = 0, incidents = 0;
    for (const g of b.groups) {
      const s = summary.get(g.processId);
      if (s) { running += s.running; finished += s.finished; }
      incidents += incidentCell(g).total;
    }
    const parts = [esc(trPlural("ops.group.processes", b.groups.length))];
    if (running) parts.push(`<span class="pill ok"><span class="dot"></span>${esc(trPlural("ops.versions.running", running))}</span>`);
    if (incidents) parts.push(`<span class="pill err">&#9888; ${esc(trPlural("ops.versions.incidents", incidents))}</span>`);
    if (finished) parts.push(esc(trPlural("ops.versions.finished", finished)));
    const open = b.id
      ? `<a class="small" href="#/modeler/p/${encodeURIComponent(b.id)}" title="${esc(tr("ops.group.openAppTitle"))}">${esc(tr("ops.group.openApp"))}</a>`
      : "";
    return `<div class="sec-head">
        <h2><button class="section-toggle" aria-expanded="${sectionState(sec)}" data-section="${esc(sec)}"
          title="${esc(tr("section.toggle"))}"><span class="mi-icon">${b.id ? "📦" : "🗂"}</span>${esc(b.name)}</button></h2>
        <span class="muted small">${parts.join(" · ")}</span>${open}</div>`;
  };

  // renderList draws the one list of processes. Its table is built once and only its
  // body is rewritten on a refresh, so the enhancer's sort and the text in its filter
  // row stay as the operator left them.
  const renderList = (empty) => {
    let tbody = document.getElementById("rows");
    if (!tbody) {
      procCard.innerHTML = procTable("instances", "", "rows");
      tbody = document.getElementById("rows");
      enhanceViewTables();
    }
    tbody.innerHTML = empty || allGroups.map(rowHtml).join("");
  };

  // renderGrouped draws one folding section per application. While the same
  // applications are shown, a refresh rewrites each heading and each table's body in
  // place — for the reason renderList gives; a different set of applications redraws
  // them all.
  const renderGrouped = () => {
    const buckets = groupByApplication(allGroups);
    const secOf = (b) => "ops-app-" + (b.id || "unassigned");
    const ids = buckets.map(secOf).join("\n");
    const root = procCard.querySelector(".ops-app-groups");
    if (root && root.dataset.ids === ids) {
      root.querySelectorAll(":scope > .ops-app-group").forEach((el, i) => {
        const b = buckets[i];
        el.querySelector(":scope > .sec-head").outerHTML = groupHead(b, secOf(b));
        el.querySelector("tbody").innerHTML = b.groups.map(rowHtml).join("");
      });
    } else {
      procCard.innerHTML = `<div class="ops-app-groups">${buckets.map((b) => {
        const sec = secOf(b);
        return `<div class="ops-app-group">${groupHead(b, sec)}${sectionBody(sec)}${procTable("instances-by-app", b.groups.map(rowHtml).join(""))}</div></div>`;
      }).join("")}</div>`;
      procCard.querySelector(".ops-app-groups").dataset.ids = ids;
      enhanceViewTables();
    }
    wireSections(procCard);
  };

  // renderRows draws the process rows in the arrangement the operator chose. Narrowing
  // them is the table's own business: the Process column's filter box searches name
  // *and* process id (the row carries both in its data-filter), which is what the box
  // above this list used to do — so this only builds the rows and their sort keys, and
  // the shared enhancer sorts and filters them.
  function renderRows() {
    if (!allGroups.length) {
      if (procCard.querySelector(".ops-app-groups")) procCard.innerHTML = "";
      renderList(`<tr><td colspan="7" class="empty">
        No processes deployed. Click <b>Deploy demo</b> above, or create one in the
        <a href="#/modeler">Modeler</a>.</td></tr>`);
    } else if (groupMode === "application") {
      if (document.getElementById("rows")) procCard.innerHTML = "";
      renderGrouped();
    } else {
      if (procCard.querySelector(".ops-app-groups")) procCard.innerHTML = "";
      renderList();
    }
    // Bound per render, because onMenuAction binds the buttons that exist *now* and the
    // assignment above just replaced every one of them. Bound once at mount, it found
    // only the "Loading…" row, and every row's migrate and terminate closed the menu
    // and did nothing else.
    onMenuAction(procCard, onRowAction);
  }

  let groupMode = opsGroupMode();
  const groupSeg = document.getElementById("inst-group");
  const reflectGroupMode = () => {
    for (const b of groupSeg.querySelectorAll("button[data-group]")) {
      const on = b.dataset.group === groupMode;
      b.classList.toggle("active", on);
      b.setAttribute("aria-pressed", String(on));
    }
  };
  reflectGroupMode();
  groupSeg.addEventListener("click", (e) => {
    const b = e.target.closest("button[data-group]");
    if (!b || b.dataset.group === groupMode) return;
    groupMode = b.dataset.group;
    try { localStorage.setItem(OPS_GROUP_KEY, groupMode); } catch { /* ignore */ }
    reflectGroupMode();
    // Before anything is loaded there is nothing to arrange: the load draws it.
    if (loaded) renderRows();
  });

  // Bulk-terminate every running instance of a process straight from the overview —
  // the coarse "drain this process" action, no drilling into a version. It drains each
  // deployed version in bounded batches (the server caps per call, reports remaining).
  // Reached from the row's ⋯ menu, so it takes a confirm before it drains anything.
  async function onRowAction(act, b) {
    if (act === "compare") {
      const g = allGroups.find((x) => x.processId === b.dataset.proc);
      if (!g) return;
      await compareVersionsFlow({
        api, processId: g.processId, processName: g.latest.name || g.processId, versions: g.versions,
      });
      return;
    }
    // Move a version's running instances onto another version rather than discarding
    // them — the answer to "the model was wrong" that keeps the work (ADR-0162).
    if (act === "migrate") {
      const g = allGroups.find((x) => x.processId === b.dataset.proc);
      if (!g) return;
      await migrateProcessFlow({
        api, toast,
        processId: g.processId,
        processName: g.latest.name || g.processId,
        versions: g.versions,
        // How many instances a version holds: the per-version running counts the
        // overview already read, so the picker says which one is worth draining.
        runningOf: (v) => runningByDef.get(String(v.key)) || 0,
        onDone: load,
      });
      return;
    }
    // Delete a process's finished instances for good, a version or all of them, up to
    // a cut-off (ADR-0486).
    if (act === "purge") {
      const g = allGroups.find((x) => x.processId === b.dataset.proc);
      if (!g) return;
      await purgeFinishedFlow({
        api, toast,
        processId: g.processId,
        processName: g.latest.name || g.processId,
        versions: g.versions,
        onDone: load,
      });
      return;
    }
    if (act !== "term") return;
    const proc = b.dataset.proc;
    const g = allGroups.find((x) => x.processId === proc);
    const s = summary.get(proc) || { running: 0 };
    if (!g || !s.running) return;
    if (!(await confirmTerminateAll(g.latest.name || g.processId, s.running))) return;
    try {
      let total = 0;
      for (const v of g.versions) {
        for (let guard = 0; guard < 1000; guard++) {
          const res = await api("POST", `/api/v1/processes/${v.key}/cancel-instances`);
          total += res.canceled || 0;
          if (!res.remaining) break;
        }
      }
      toast(`Terminated ${total} instance${total === 1 ? "" : "s"}`, "ok");
      await load();
    } catch (err) {
      toast("terminate failed: " + err.message, "err");
    }
  }

  const load = async () => {
    try {
      const [procs, rows] = await Promise.all([
        api("GET", "/api/v1/processes"),
        api("GET", "/api/v1/instances/summary"),
        loadIncidents(),
      ]);
      allGroups = groupByProcess(procs);
      summary = summarizeFromServer(rows);
      runningByDef = runningByDefinition(rows);
      loaded = true;
      renderRows();
    } catch (e) {
      if (procCard.querySelector(".ops-app-groups")) procCard.innerHTML = "";
      renderList(`<tr><td colspan="7" class="empty">${esc(e.message)}</td></tr>`);
    }
  };
  document.getElementById("refresh").addEventListener("click", load);

  document.getElementById("inst-jump").addEventListener("submit", (e) => {
    e.preventDefault();
    const key = (document.getElementById("inst-key").value || "").trim();
    if (/^\d+$/.test(key)) location.hash = `#/operations/i/${key}`;
    else toast("Enter a numeric instance key", "err");
  });

  // Variable-content search: query the backend for instances whose variables
  // match, then render a per-instance results table (each matched variable
  // highlighted) in place of the per-process list. Clearing restores the list.
  const varPanel = document.getElementById("var-panel");
  const varClear = document.getElementById("var-clear");
  const varInput = document.getElementById("var-q");
  // needleOf mirrors the server's parse: an "=" makes it structured (the value
  // side is the highlight needle); otherwise the whole query is the needle.
  const needleOf = (q) => {
    const i = q.indexOf("=");
    return (i >= 0 && q.slice(0, i).trim() ? q.slice(i + 1) : q).trim().toLowerCase();
  };
  const highlight = (s, needle) => {
    if (!needle) return esc(s);
    const i = s.toLowerCase().indexOf(needle);
    if (i < 0) return esc(s);
    return esc(s.slice(0, i)) + "<mark>" + esc(s.slice(i, i + needle.length)) + "</mark>" + esc(s.slice(i + needle.length));
  };
  const showList = () => {
    varPanel.hidden = true;
    varPanel.innerHTML = "";
    procCard.hidden = false;
    varClear.hidden = true;
  };
  const runVarSearch = async (q) => {
    q = q.trim();
    if (!q) { showList(); return; }
    procCard.hidden = true;
    varClear.hidden = false;
    varPanel.hidden = false;
    varPanel.innerHTML = `<div class="card"><div class="empty">Searching…</div></div>`;
    let rows, page;
    try {
      page = await api("GET", "/api/v1/instances/search?q=" + encodeURIComponent(q));
      rows = (page && page.items) || [];
    } catch (e) {
      varPanel.innerHTML = `<div class="card"><div class="empty">${esc(e.message)}</div></div>`;
      return;
    }
    if (!rows.length) {
      const miss = /^\d+$/.test(q)
        ? `No instance has the key ${esc(q)}, and no variable matches it either.`
        : `No instance has a variable matching “${esc(q)}”.`;
      varPanel.innerHTML = `<div class="card"><div class="empty">${miss}</div></div>`;
      return;
    }
    const needle = needleOf(q);
    const body = rows.map((r) => {
      const label = r.processId || `#${r.processDefKey}`;
      const tag = r.versionTag ? ` <span class="ver-tag" title="Version tag">${esc(r.versionTag)}</span>` : "";
      const state = r.state === "active"
        ? '<span class="pill ok"><span class="dot"></span>active</span>'
        : `<span class="pill">${esc(r.state)}</span>`;
      // A matched instance that is stuck says so here rather than only once opened —
      // "active" alone reads as healthy (ADR-0151). The count is the row's own, so an
      // absent one means the server did not answer the question rather than answering
      // it with a no (ADR-0365).
      const incN = typeof r.incidents === "number" ? r.incidents : 0;
      const incFlag = incN
        ? ` <a class="pill err" href="#/operations/i/${r.key}" title="${esc(`${incN} unresolved incident${incN === 1 ? "" : "s"} — open the replay, where the stuck element is marked and can be resolved`)}">&#9888; ${incN}</a>`
        : "";
      const hits = (r.variables || []).map((v) =>
        `<div class="var-hit"><b>${esc(v.name)}</b> = ${highlight(v.value, needle)} <span class="var-kind">${esc(v.kind)}</span></div>`
      ).join("");
      return `<tr>
        <td><b>${esc(label)}</b>${tag}<div class="muted" style="font-size:12px">${esc(String(r.key))}</div></td>
        <td>v${r.version}</td>
        <td>${state}${incFlag}</td>
        <td class="muted" data-sort="${r.completedAt || r.createdAt || 0}">${esc(fmtNano(r.completedAt || r.createdAt))}</td>
        <td>${hits}</td>
        <td style="text-align:right"><a class="replay-link" href="#/operations/i/${r.key}">&#9654; Replay</a></td>
      </tr>`;
    }).join("");
    // The server says whether it cut the result. This used to be inferred from
    // receiving exactly 200 rows, which cannot tell a search that found 200 from one
    // that found more (ADR-0378) — and the
    // difference matters here, because a cut result means the instance being looked for
    // may be among the ones not shown.
    const cut = !!(page && page.truncated);
    const matched = cut
      ? `the first ${rows.length} of more`
      : `${rows.length} instance${rows.length === 1 ? "" : "s"}`;
    // The server answers a bare instance key as a point read; everything else is
    // still a content scan. Say which, so the cost of what was just run is visible
    // rather than implied.
    const byKey = /^\d+$/.test(q) && rows.length === 1 && String(rows[0].key) === q;
    const how = byKey ? "exact instance key" : "full scan";
    varPanel.innerHTML = `
      <p class="muted" style="font-size:12px;margin:0 2px 8px">${matched} matched${cut ? " — narrow the query to see the rest" : ""} · ${how}</p>
      <div class="card" style="padding:0">
        <table class="var-results" data-dt-key="instance-search">
          <thead><tr><th>Process</th><th>Version</th><th>State</th><th>Started</th><th>Matched variable(s)</th><th></th></tr></thead>
          <tbody>${body}</tbody>
        </table>
      </div>`;
    enhanceViewTables();
  };
  document.getElementById("var-search").addEventListener("submit", (e) => {
    e.preventDefault();
    runVarSearch(varInput.value);
  });
  varClear.addEventListener("click", () => { varInput.value = ""; showList(); varInput.focus(); });
  const demoBtn = document.getElementById("demo");
  demoBtn.addEventListener("click", async () => {
    demoBtn.disabled = true;
    try { await deployDemo(); }
    catch (e) { toast("demo failed: " + e.message, "err"); demoBtn.disabled = false; }
  });
  await load();
}

// viewDecisions is the Operations "Decisions" overview: one row per DMN decision
// that a deployed process references and/or that instances have evaluated — the
// decision counterpart of the one-row-per-process instances list (ADR-0066). It
// shows where each decision is used (its processes) and how heavily (evaluations
// and last-evaluated time), and links each evaluation-bearing process back to its
// live view so an operator can drill from "which decision" to "which instance".
async function viewDecisions() {
  view.innerHTML = `
    <div class="between">
      <h1>Decisions</h1>
      <button class="btn neutral" id="refresh" title="Reload the deployed decisions">Refresh</button>
    </div>
    <p class="muted">One row per deployed DMN decision. A decision appears once any
    deployed process references it — even before it has run — and its usage grows as
    instances evaluate it. Open a decision to inspect each evaluation — the exact
    inputs it saw, the outputs it produced, and the rule trace — or open a process to
    watch the instances that drove it.</p>
    <div class="card" style="padding:0">
      <table data-dt-key="decisions">
        <thead><tr><th>Decision</th><th>Evaluation</th><th>Used by</th><th>Evaluations</th><th>Last evaluated</th></tr></thead>
        <tbody id="rows"><tr><td colspan="5" class="empty">Loading…</td></tr></tbody>
      </table>
    </div>`;
  const tbody = document.getElementById("rows");
  // lastEvaluatedAt is unix nanoseconds; Date wants milliseconds.
  const fmtNano = (ns) => ns ? fmtDateTime(ns / 1e6) : "—";

  const load = async () => {
    try {
      const decisions = await api("GET", "/api/v1/decisions/deployed");
      if (!decisions.length) {
        tbody.innerHTML = `<tr><td colspan="5" class="empty">
          No decisions deployed. Add a business rule task to a process in the
          <a href="#/modeler">Modeler</a> and deploy it.</td></tr>`;
        return;
      }
      tbody.innerHTML = decisions.map((d) => {
        const locus = d.local
          ? '<span class="pill"><span class="dot"></span>local</span>'
          : '<span class="pill muted">central</span>';
        const procs = (d.processes || []).length
          ? (d.processes || []).map((p) =>
              `<a href="#/operations/p/${p.key}">${esc(p.name || p.processId)}</a>`
            ).join(", ")
          : '<span class="muted">—</span>';
        const detail = `#/operations/decisions/${encodeURIComponent(d.decisionId)}`;
        const evals = d.evaluations
          ? `<a href="${detail}"><span class="pill ok"><span class="dot"></span>${d.evaluations}</span></a>`
          : '<span class="muted">0</span>';
        return `<tr>
          <td><a href="${detail}"><b>${esc(d.decisionId)}</b></a></td>
          <td>${locus}</td>
          <td>${procs}</td>
          <td>${evals}</td>
          <td class="muted" data-sort="${d.lastEvaluatedAt || 0}">${esc(fmtNano(d.lastEvaluatedAt))}</td>
        </tr>`;
      }).join("");
    } catch (e) {
      tbody.innerHTML = `<tr><td colspan="5" class="empty">${esc(e.message)}</td></tr>`;
    }
  };
  document.getElementById("refresh").addEventListener("click", load);
  await load();
}

// viewCallActivities is the per-server management view for call activities: one
// row per call activity across every deployed process, showing which process it
// calls, its version binding and variable propagation, whether the target is
// deployed here, and — the active part — a per-server target Override an operator
// edits inline (ADR-0076/0105). A caller may be deployed before its callee, so a
// call activity can sit "not deployed" (it would park at runtime); and an operator
// can redirect the target to another process, pin it to a version, or disable it on
// this server without touching the model. Overrides key on the called process id, so
// editing one affects every caller of that target — the Caller column shows exactly
// who that is.
async function viewCallActivities() {
  view.innerHTML = `
    <div class="between">
      <h1>Call activities</h1>
      <button class="btn neutral" id="refresh" title="Reload the call-activity list">Refresh</button>
    </div>
    <p class="muted">One row per call activity across the processes deployed on this
    server. A call activity starts another deployed process as a child instance; it
    <b>resolves</b> only when a process with the called id is deployed here. The
    <b>Override</b> reshapes resolution <b>on this server only</b>: <b>redirect</b> to
    another process, <b>pin</b> to a version, or <b>disable</b> (the call then waits).
    An override keys on the called process id, so it applies to every caller of that
    target listed here.</p>
    <div class="card" style="padding:0">
      <table data-dt-key="call-activities">
        <thead><tr><th>Caller</th><th>Element</th><th>Calls</th><th>Binding</th><th>Variables</th><th>Resolves to</th><th>Override</th></tr></thead>
        <tbody id="rows"><tr><td colspan="7" class="empty">Loading…</td></tr></tbody>
      </table>
    </div>`;
  const tbody = document.getElementById("rows");

  const load = async () => {
    try {
      const rows = await api("GET", "/api/v1/call-activities");
      if (!rows.length) {
        tbody.innerHTML = `<tr><td colspan="7" class="empty">
          No call activities deployed. Add a call activity to a process in the
          <a href="#/modeler">Modeler</a> and deploy it.</td></tr>`;
        return;
      }
      tbody.innerHTML = rows.map((r) => {
        const caller = `<a href="#/operations/p/${r.callerKey}">${esc(r.callerName || r.callerProcessId)}</a>`
          + ` <span class="muted">v${r.callerVersion}</span>`;
        const binding = `<span class="pill">${esc(r.binding)}</span>`
          + (r.multiInstance ? ' <span class="pill muted">multi-instance</span>' : "")
          + (r.loop ? ' <span class="pill muted">loop</span>' : "");
        // Propagation: "all" both ways is the Zeebe default; call it out only where a
        // direction is isolated (off), since that changes what crosses the boundary.
        const vars = (r.propagateAllParent && r.propagateAllChild)
          ? '<span class="muted">all in · all out</span>'
          : `${r.propagateAllParent ? "all in" : "mapped in"} · ${r.propagateAllChild ? "all out" : "mapped out"}`;
        const target = r.resolved
          ? `<a href="#/operations/p/${r.targetKey}"><span class="pill ok"><span class="dot"></span>${esc(r.targetName || r.calledProcessId)}</span></a>`
            + ` <span class="muted">v${r.targetVersion}</span>`
          : `<span class="pill warn"><span class="dot"></span>not deployed</span>`;
        return `<tr>
          <td>${caller}</td>
          <td style="font-family:ui-monospace,monospace">${esc(r.elementId)}</td>
          <td style="font-family:ui-monospace,monospace">${esc(r.calledProcessId)}</td>
          <td>${binding}</td>
          <td>${vars}</td>
          <td>${target}</td>
          <td>${overrideCell(r)}</td>
        </tr>`;
      }).join("");
    } catch (e) {
      tbody.innerHTML = `<tr><td colspan="7" class="empty">${esc(e.message)}</td></tr>`;
    }
  };

  // One delegated handler for every row's override picker (the tbody persists across
  // reloads; the rows inside it do not, so a per-row listener would leak). Redirect
  // and pin need a value, so they prompt; default clears the override.
  tbody.addEventListener("change", async (e) => {
    const sel = e.target.closest("select.ca-ov");
    if (!sel) return;
    const pid = sel.dataset.pid;
    const path = `/api/v1/call-activities/overrides/${encodeURIComponent(pid)}`;
    try {
      if (sel.value === "default") {
        await api("DELETE", path);
        toast(`Override cleared for ${pid}`, "ok");
      } else if (sel.value === "disable") {
        await api("PUT", path, { action: "disable" });
        toast(`Calls to ${pid} disabled on this server`, "ok");
      } else if (sel.value === "redirect") {
        const t = prompt(`Redirect all calls to “${pid}” to which process id?`, sel.dataset.target || "");
        if (t === null || !t.trim()) { await load(); return; }
        await api("PUT", path, { action: "redirect", targetProcessId: t.trim() });
        toast(`Calls to ${pid} → ${t.trim()}`, "ok");
      } else if (sel.value === "pin") {
        const v = prompt(`Pin calls to “${pid}” to which deployed version number?`, sel.dataset.version || "");
        if (v === null || !v.trim()) { await load(); return; }
        const n = parseInt(v, 10);
        if (!Number.isInteger(n) || n <= 0) { toast("Enter a positive version number", "warn"); await load(); return; }
        await api("PUT", path, { action: "pin", targetVersion: n });
        toast(`Pinned ${pid} to v${n}`, "ok");
      }
    } catch (err) {
      toast(err.message || "Override failed", "warn");
    }
    await load();
  });

  document.getElementById("refresh").addEventListener("click", load);
  await load();
}

// overrideCell renders a row's per-server target-override picker plus a pill
// describing the active override, if any (ADR-0105). The picker's data-* carry the
// current target/version so the redirect/pin prompts pre-fill sensibly.
function overrideCell(r) {
  const ov = r.override;
  const act = ov ? ov.action : "default";
  const opt = (val, label) => `<option value="${val}" ${act === val ? "selected" : ""}>${label}</option>`;
  const sel = `<select class="ca-ov" data-pid="${esc(r.calledProcessId)}"`
    + ` data-target="${esc((ov && ov.targetProcessId) || "")}" data-version="${(ov && ov.targetVersion) || ""}">`
    + opt("default", "Default (latest)")
    + opt("redirect", "Redirect…")
    + opt("pin", "Pin version…")
    + opt("disable", "Disabled")
    + `</select>`;
  let note = "";
  if (ov) {
    const label = ov.action === "redirect" ? `→ ${esc(ov.targetProcessId)}`
      : ov.action === "pin" ? `pin v${ov.targetVersion}`
        : "disabled";
    note = ` <span class="pill warn"><span class="dot"></span>${label}</span>`;
  }
  return sel + note;
}

// viewIncidents is the Operations "Incidents" view: what is stuck on this server, and
// the ways out of it (ADR-0061). Two shapes of incident land here: a *job* incident (a
// service-task job whose retries ran out and parked) and a job-less *timer* incident (a
// boundary / event-subprocess timer whose FEEL schedule stopped resolving,
// ADR-0064/0111).
//
// It opens on *causes*, not on rows (ADR-0337). One broken worker parks
// every instance that reaches its task, so the honest reading of "3 412 incidents" is
// one line — this element of this process, this failure, 3 412 tokens behind it — and
// the actions that belong to a whole cause sit on that line: fix the worker it names,
// then clear everything it parked in one call. The row list below is still there, and
// still carries every per-incident way out, but it is now a *page* of a chosen cause
// rather than the whole population rendered into the DOM.
//
// Each row links to the stuck element on the live diagram and to that instance's replay
// (ADR-0151) and resolves in place over POST /incidents/{elementInstanceKey}/resolve: a
// job incident re-activates its job with a fresh retry budget; a timer incident re-arms
// the element against the instance's current variables; an error incident throws its
// uncaught error again (each re-raising if it still fails).

// How many incident rows one page of the table renders. The API's own ceiling is 5000;
// asking for it put thousands of rows (each with an actions menu) into the DOM, which is
// what made this view slow to open, slow to filter and slow to refresh. A cause is what
// an operator acts on, so a page is for reading a sample of one — 200 rows is more than
// anybody scrolls, and the shared table enhancer stays instant over it.
const INCIDENT_ROWS_PAGE = 200;

// incidentMenu is the row's non-primary actions, behind the ⋯ menu every other table
// in the console puts them behind. Resolving is the one action that belongs on the row;
// correcting the data and reconfiguring the integration are the two ways to make that
// resolve *work*, and they were three visible buttons until the third one pushed the
// table past the width of its card (ADR-0163). Behind the menu, a fourth way out costs
// no width at all.
function incidentMenu(r, i) {
  const items = [];
  // The modeler's own repair form leads, when the task named one (ADR-0169): it is the
  // most specific thing on offer — the fields whoever wrote the task said matter, rather
  // than the whole variable set. Most tasks name none, which is why the raw editor below
  // it never goes away.
  if (r.repairForm) {
    items.push({ label: "Repair…", icon: "⚑", act: "repair", data: { row: i } });
  }
  items.push({ label: "Fix variables…", icon: "✎", act: "fixvars", data: { row: i } });
  if (r.connector && r.connectorId) {
    items.push({ label: "Configure worker…", icon: "⚙", act: "fixconn", data: { row: i } });
  } else if (r.connector && r.connectorKind) {
    // Nothing to open — the model names a worker nobody configured. Creating it is
    // the act, and the model already states the name and the Worker Type, so it
    // happens here rather than in the Console with the name carried in somebody's
    // head (ADR-0287).
    items.push({ label: "Create worker…", icon: "⚙", act: "addconn", data: { row: i } });
  } else if (r.connector) {
    // A worker named without its Worker Type: nothing to create it *as*, so the
    // Console, where the type is picked, stays the answer.
    items.push({ label: "Configure worker ↗", icon: "⚙", href: "#/console/workers" });
  }
  return items;
}

// causeMenu is the same idea one level up: the ways out that apply to every incident of
// a cause at once. Correcting variables is deliberately absent — that is per-instance
// data, and there is no honest bulk form for it; what a cause shares is its *worker*.
function causeMenu(g, i) {
  const items = [];
  if (g.connector && g.connectorId) {
    items.push({ label: "Configure worker…", icon: "⚙", act: "fixconn", data: { cause: i } });
  } else if (g.connector && g.connectorKind) {
    items.push({ label: "Create worker…", icon: "⚙", act: "addconn", data: { cause: i } });
  } else if (g.connector) {
    items.push({ label: "Configure worker ↗", icon: "⚙", href: "#/console/workers" });
  }
  if (g.processDefKey) {
    items.push({ label: "Open the live diagram ↗", icon: "→", href: `#/operations/p/${g.processDefKey}` });
  }
  return items;
}

async function viewIncidents() {
  view.innerHTML = `
    <div class="between">
      <h1>Incidents</h1>
      <button class="btn neutral" id="refresh" title="Reload the causes and the incident list">Refresh</button>
    </div>
    <p class="muted inc-lead">Where a token is stuck waiting for an operator (ADR-0061). A <b>job</b>
    incident is a service task whose retries ran out and parked; a <b>timer</b> incident is a
    recurring boundary or event-subprocess timer whose FEEL schedule stopped resolving
    (ADR-0111); an <b>error</b> incident is a BPMN error nothing caught (ADR-0089). The
    table below groups them by <b>cause</b> — the element that parked — because
    one broken integration parks every instance that reaches it: fix what the cause names, then
    <b>Resolve all</b> clears everything behind it in one go. <b>Resolve</b> re-activates the work:
    a parked job retries with the budget you grant, a timer re-arms against the instance's current
    variables, an uncaught error is thrown again — each re-raising if it still fails.</p>
    <div id="inc-note"></div>
    <div class="card" style="padding:0">
      <table data-dt-key="incident-causes">
        <thead><tr><th>Process</th><th>Element</th><th>Kind</th><th>Incidents</th><th>Since</th><th>Message</th><th></th></tr></thead>
        <tbody id="causes"><tr><td colspan="7" class="empty">Loading…</td></tr></tbody>
      </table>
    </div>
    <div class="between" style="margin-top:18px">
      <h2 style="font-size:15px;margin:0" id="rows-title">Incidents</h2>
      <button class="btn ghost" id="scope-clear" hidden title="Show incidents of every cause again">Show all causes</button>
    </div>
    <div class="card" style="padding:0">
      <div class="tasks-bulk" id="inc-bulk" hidden></div>
      <table data-dt-key="incidents">
        <thead><tr><th class="row-pick"></th><th>Instance</th><th>Element</th><th>Cause</th><th>Raised</th><th>Message</th><th></th></tr></thead>
        <tbody id="rows"><tr><td colspan="7" class="empty">Loading…</td></tr></tbody>
      </table>
    </div>`;
  const causesBody = document.getElementById("causes");
  const tbody = document.getElementById("rows");
  const note = document.getElementById("inc-note");
  const rowsTitle = document.getElementById("rows-title");
  const scopeClear = document.getElementById("scope-clear");

  let causes = [];        // the summary's groups: one per cause, biggest first
  let current = [];       // the rendered row page, so an action has the whole incident
  let scope = null;       // the cause the row list is showing, or null for all of them
  const picked = new Set(); // elementInstanceKey of every ticked row

  // The summary: one walk on the server, one line per cause, whatever the population.
  // This is also what makes the view usable while a flood is being produced — its size
  // does not grow with the number of parked tokens.
  const loadCauses = async () => {
    try {
      const sum = await api("GET", "/api/v1/incidents/summary");
      causes = (sum && sum.groups) || [];
      note.innerHTML = sum && sum.groupsTruncated
        ? `<p class="muted" style="font-size:12px;margin:0 2px 8px">${sum.total} incidents over more causes than this table holds; ${sum.ungrouped} are not in a row below.</p>`
        : "";
      if (!causes.length) {
        causesBody.innerHTML = `<tr><td colspan="7" class="empty">No incidents — nothing is stuck.</td></tr>`;
        return;
      }
      causesBody.innerHTML = causes.map((g, i) => {
        const proc = g.processDefKey
          ? `<a href="#/operations/p/${g.processDefKey}" title="Open this version's live diagram, where every stuck token is marked">${esc(g.processId || String(g.processDefKey))}</a>${g.version ? ` <span class="muted">v${g.version}</span>` : ""}`
          : `<span class="muted" title="These instances' definition is no longer deployed">(undeployed)</span>`;
        const el = `<span style="font-family:ui-monospace,monospace">${esc(g.elementId || "#" + g.elementIndex)}</span>`;
        const msg = `${esc(g.message || "—")}${g.messageVaries
          ? ` <span class="muted" title="The incidents in this group do not all carry the same message; this is the oldest one">· and others</span>`
          : ""}${incidentWorkerChip(g)}`;
        return `<tr>
          <td data-filter="${esc((g.processId || "") + " " + (g.processDefKey || ""))}">${proc}</td>
          <td>${el}</td>
          <td>${incidentPill(g)}</td>
          <td data-sort="${g.count}"><b>${g.count}</b></td>
          <td data-sort="${g.oldestRaisedAt || 0}" class="muted nowrap" title="The oldest incident of this cause; the newest is ${esc(fmtRaised(g.newestRaisedAt))}">${esc(fmtRaised(g.oldestRaisedAt))}</td>
          <td class="inc-msg">${msg}</td>
          <td class="row-actions">
            <button class="btn ghost sm" data-show="${i}" title="List this cause's incidents below">Show</button>
            ${g.processDefKey
              ? `<button class="btn sm" data-resolve-cause="${i}" title="Clear every incident of this cause and retry its work">Resolve all…</button>`
              // Without a definition there is nothing to scope the resolve by — every
              // selector left would reach other processes' incidents too. The rows below
              // still resolve, one or several at a time, by their own keys.
              : `<span class="muted" title="These instances' definition is gone, so this cause cannot be named as a scope — resolve the rows below instead">no scope</span>`}
            ${dropdown("⋯", "icon-btn", causeMenu(g, i))}</td>
        </tr>`;
      }).join("");
    } catch (e) {
      causesBody.innerHTML = `<tr><td colspan="7" class="empty">${esc(e.message)}</td></tr>`;
    }
  };

  // scopeQuery is the row page's scope: the selected cause, written as the same
  // selector the bulk resolve takes, so the rows shown and the incidents a "Resolve
  // all" touches are one query asked twice.
  const scopeQuery = () => {
    const q = [`limit=${INCIDENT_ROWS_PAGE}`];
    if (scope) {
      if (scope.processDefKey) q.push(`process=${scope.processDefKey}`);
      if (scope.elementId) q.push(`element=${encodeURIComponent(scope.elementId)}`);
      // The compiled index as well as the id: an instance whose definition is no
      // longer deployed has no BPMN id to scope by, and a scope with the element left
      // out is the whole definition — a much larger set than the line clicked.
      if (Number.isInteger(scope.elementIndex)) q.push(`elementIndex=${scope.elementIndex}`);
      if (scope.type) q.push(`type=${encodeURIComponent(scope.type)}`);
    }
    return "?" + q.join("&");
  };

  const renderBulk = () => {
    const bulk = document.getElementById("inc-bulk");
    if (!bulk) return;
    const n = picked.size;
    bulk.hidden = n === 0;
    if (!n) { bulk.innerHTML = ""; return; }
    bulk.innerHTML = `
      <span class="tasks-bulk-count">${n} selected</span>
      <span class="tasks-bulk-actions">
        <button class="btn small" id="inc-bulk-resolve" title="Clear the selected incidents and retry their work">Resolve selected…</button>
        <button class="btn ghost small" id="inc-bulk-clear" title="Clear the current selection">Clear</button>
      </span>`;
    bulk.querySelector("#inc-bulk-clear").addEventListener("click", () => { picked.clear(); renderRowsFromCurrent(); });
    bulk.querySelector("#inc-bulk-resolve").addEventListener("click", async () => {
      const chosen = current.filter((r) => picked.has(String(r.elementInstanceKey)));
      if (await resolveSelectionFlow({ api, toast, incidents: chosen })) {
        picked.clear();
        await load();
      }
    });
  };

  const renderRowsFromCurrent = () => {
    if (!current.length) {
      tbody.innerHTML = `<tr><td colspan="7" class="empty">${scope
        ? "No incidents left on this cause — it may have been resolved already."
        : "No incidents — nothing is stuck."}</td></tr>`;
      renderBulk();
      return;
    }
    tbody.innerHTML = current.map((r, i) => {
      // The instance opens on the live diagram of its own version, with the token
      // (and now the incident badge) on the stuck element; ▶ replays it step by step.
      const inst = r.processDefKey
        ? `<a href="#/operations/p/${r.processDefKey}/i/${r.processInstanceKey}" title="Open this instance on its live diagram">${r.processInstanceKey}</a>
           <a class="replay-link" href="#/operations/i/${r.processInstanceKey}" title="Replay this instance step by step">&#9654;</a>`
        : `<span title="This instance's definition is no longer deployed">${r.processInstanceKey}</span>`;
      // The element is named by its diagram id — what the modeler and the diagram
      // call it; the element instance key (the resolve key) and the compiled index
      // ride along as a title for anyone cross-referencing the graph.
      const el = `<span style="font-family:ui-monospace,monospace" title="Element instance ${r.elementInstanceKey} · compiled element index #${r.elementIndex}">${esc(r.elementId || r.elementInstanceKey)}</span>`;
      const cause = `${incidentPill(r)}${r.jobKey ? ` <span class="muted" style="font-family:ui-monospace,monospace">${r.jobKey}</span>` : ""}`;
      const key = String(r.elementInstanceKey);
      return `<tr>
        <td class="row-pick"><input type="checkbox" data-pick="${esc(key)}"${picked.has(key) ? " checked" : ""} aria-label="Select this incident"/></td>
        <td>${inst}</td>
        <td>${el}</td>
        <td>${cause}</td>
        <td data-sort="${r.raisedAt || 0}" class="nowrap">${esc(fmtRaised(r.raisedAt))}</td>
        <td class="inc-msg">${esc(r.message || "—")}${incidentWorkerChip(r)}</td>
        <td class="row-actions">
          <button class="btn sm" data-resolve="${i}" title="Resolve this incident">Resolve…</button>
          ${dropdown("⋯", "icon-btn", incidentMenu(r, i))}</td>
      </tr>`;
    }).join("");
    renderBulk();
  };

  // One page of rows, scoped to the selected cause. Capped deliberately: the answer to
  // a flood is the cause table above, not ten thousand rows in the DOM.
  const loadRows = async () => {
    try {
      const page = await api("GET", "/api/v1/incidents" + scopeQuery());
      current = (page && page.items) || [];
      // A selection only means anything for rows that are still on the page.
      const onPage = new Set(current.map((r) => String(r.elementInstanceKey)));
      for (const key of [...picked]) if (!onPage.has(key)) picked.delete(key);
      // The cap is on the response now, not in a header a reader had to know about
      // (ADR-0378).
      const capped = !!(page && page.truncated);
      rowsTitle.textContent = scope
        ? `${scope.elementId || "Element #" + scope.elementIndex} · ${scope.processId || scope.processDefKey}${capped ? ` — first ${current.length} of ${scope.count}` : ` — ${current.length}`}`
        : capped ? `Incidents — the first ${current.length}` : `Incidents — ${current.length}`;
      scopeClear.hidden = !scope;
      renderRowsFromCurrent();
    } catch (e) {
      tbody.innerHTML = `<tr><td colspan="7" class="empty">${esc(e.message)}</td></tr>`;
    }
  };

  // The causes first, then the rows: a cause that has just been resolved must stop
  // scoping the list below, or the page sits on an empty selection of something that no
  // longer exists.
  const load = async () => {
    await loadCauses();
    if (scope) {
      scope = causes.find((g) => g.processDefKey === scope.processDefKey
        && g.elementId === scope.elementId && g.type === scope.type) || null;
    }
    await loadRows();
  };

  // One delegated handler per table (each tbody persists across reloads; the rows
  // inside it do not, so per-row listeners would leak). The dialogs and the POSTs are
  // the shared incident flows every surface uses (ADR-0151).
  causesBody.addEventListener("click", async (e) => {
    const btn = e.target.closest("button[data-show], button[data-resolve-cause], .dropdown-menu button[data-act]");
    if (!btn) return;
    if (btn.dataset.show !== undefined) {
      scope = causes[Number(btn.dataset.show)] || null;
      picked.clear();
      await loadRows();
      tbody.closest(".card").scrollIntoView({ behavior: "smooth", block: "start" });
      return;
    }
    const g = causes[Number(btn.dataset.resolveCause ?? btn.dataset.cause)];
    if (!g) return;
    // A cause's worker is the fix for every incident behind it; the flows are the
    // per-incident ones (ADR-0160/0287), which only ever needed one representative.
    const act = btn.dataset.act;
    const retry = () => resolveCauseQuick({ api, toast, group: g });
    const changed = act === "fixconn"
      ? !!(await fixWorkerFlow({ api, toast, incident: g, retry, extraLabel: `Save & retry ${g.count}` }))
      : act === "addconn"
        ? !!(await addWorkerFlow({ api, toast, incident: g, retry, extraLabel: `Add & retry ${g.count}` }))
        : !!(await resolveCauseFlow({ api, toast, group: g }));
    if (changed) {
      picked.clear();
      await load();
      refreshIncidentBadge(); // don't make the nav wait out its interval to agree
    }
  });

  tbody.addEventListener("change", (e) => {
    const box = e.target.closest("input[type=checkbox][data-pick]");
    if (!box) return;
    if (box.checked) picked.add(box.dataset.pick);
    else picked.delete(box.dataset.pick);
    renderBulk();
  });

  tbody.addEventListener("click", async (e) => {
    const btn = e.target.closest("button[data-resolve], .dropdown-menu button[data-act]");
    if (!btn) return;
    // Both the row's primary button and its menu items carry the row index; the menu
    // items say *which* action in data-act.
    const incident = current[Number(btn.dataset.resolve ?? btn.dataset.row)];
    if (!incident) return;
    // Correcting the variables first is the other half of resolving: a retry alone
    // repeats whatever failed (ADR-0158). Reconfiguring the worker is the third
    // way, for when the message is about the integration and not the data (ADR-0160).
    // The repair form is the same correction as the first, through the fields the task's
    // author named rather than through raw JSON (ADR-0169).
    const act = btn.dataset.act;
    const changed = act === "repair"
      ? !!(await repairFormFlow({ api, toast, incident }))
      : act === "fixvars"
        ? !!(await fixVariablesFlow({ api, toast, incident }))
        : act === "fixconn"
          ? !!(await fixWorkerFlow({ api, toast, incident }))
          : act === "addconn"
            ? !!(await addWorkerFlow({ api, toast, incident }))
            : await resolveIncidentFlow({ api, toast, incident });
    if (changed) {
      await load();
      refreshIncidentBadge();
    }
  });

  scopeClear.addEventListener("click", async () => { scope = null; picked.clear(); await loadRows(); });
  document.getElementById("refresh").addEventListener("click", load);
  await load();
}


// viewMailOutbox is the Operations "Outbox" view: the messages a mail worker on
// the *preview* provider delivered in-server instead of sending (ADR-0150).
//
// It is what makes preview worth having. A first mail task can be modeled, run and
// read here before anyone owns a submission host or an OAuth bundle — and what is
// shown is not a paraphrase of the message but the very bytes the SMTP and Gmail
// providers would put on the wire, framed by the same code. So the headers, the MIME
// structure and the encoding are checkable here, which is precisely the part an author
// cannot verify by re-reading their own model.
//
// The HTML body is rendered in a sandboxed, script-less iframe: a mail body is
// composed from process variables, so it is untrusted markup by the same reasoning
// that keeps an uploaded SVG out of the DOM (ADR-0148).
// The Workers view (ADR-0157): who is doing the engine's out-of-process work, and
// what is waiting for someone to do it.
//
// The two tables only mean something read together. A job type's queue depth says
// how much is waiting; the workers table says whether anyone is taking it. Neither
// alone distinguishes "busy" from "abandoned", which is the question an operator
// actually arrives with — so the join is done here rather than left to the eye: a
// type with work queued, nothing in flight and no worker pulling it is drawn as a
// problem, and the worker that used to serve it is flagged for having gone quiet.
async function viewWorkers() {
  view.innerHTML = `
    <div class="between">
      <h1>Workers</h1>
      <span><button class="btn neutral" id="refresh" title="Reload the workers and queue depths now">Refresh</button></span>
    </div>
    <p class="muted">Who is doing the engine&rsquo;s work. A job type with a growing queue and no worker
      against it is the state worth catching here &mdash; counters cover this run of the server, while the
      queue depths come from durable state.</p>
    <div class="card wk-card" id="wk-collisions" hidden></div>
    <div class="card wk-card" id="wk-breakers" hidden></div>
    <div class="card wk-card" id="wk-types" data-fold-default="closed"><p class="empty">Loading&hellip;</p></div>
    <div class="card wk-card" id="wk-workers"></div>
    <div class="card wk-card" id="wk-gaps" hidden></div>
    <div class="card wk-card" id="wk-supervised" hidden></div>`;

  const types = document.getElementById("wk-types");
  const breakers = document.getElementById("wk-breakers");
  const workers = document.getElementById("wk-workers");
  const collisions = document.getElementById("wk-collisions");
  const gaps = document.getElementById("wk-gaps");
  const supervised = document.getElementById("wk-supervised");
  let showAllTypes = false;

  // A worker is counted as pulling a type while it holds one in flight, or while it
  // reported an outcome for it recently enough to still be at work. Anything else is
  // a type nobody is serving, which is what the red row says.
  const pullersOf = (list, type) => list.filter((w) => (w.types || {})[type] > 0);
  const fmtSeen = (ns) => {
    if (!ns) return "\u2014";
    const secs = Math.max(0, Math.round((Date.now() - ns / 1e6) / 1000));
    if (secs < 60) return `${secs}s ago`;
    if (secs < 3600) return `${Math.round(secs / 60)}m ago`;
    if (secs < 86400) return `${Math.round(secs / 3600)}h ago`;
    return fmtDateTime(ns / 1e6);
  };
  // When the engine will next try a held target. "Now" rather than a negative age: a
  // probe that is due goes out on the next round, and a row reading "-3s ago" would make
  // an operator wonder what went wrong when nothing has.
  const fmtNext = (ns) => {
    if (!ns) return "\u2014";
    const secs = Math.round((ns / 1e6 - Date.now()) / 1000);
    if (secs <= 0) return "now";
    if (secs < 60) return `in ${secs}s`;
    if (secs < 3600) return `in ${Math.round(secs / 60)}m`;
    return `in ${Math.round(secs / 3600)}h`;
  };
  // Past this a worker has almost certainly stopped rather than paused: the default
  // lease is five minutes, so anything beyond it has let its work go back on offer.
  const STALE_MS = 5 * 60 * 1000;
  const isStale = (w) => w.lastSeen && Date.now() - w.lastSeen / 1e6 > STALE_MS;

  const servedBy = (row, pullers) => {
    if (row.servedInProcess) {
      return `<span class="pill" title="Atlas works this type itself, so no external worker can lease it">in-process</span>`;
    }
    // A type nothing is *meant* to serve is not a type nobody *is* serving: a user
    // task waits for a person and the pull refuses it, so it must never be drawn as
    // an abandoned queue.
    if (!row.leasable) {
      return `<span class="pill vis" title="Not worker work — a user task is claimed by a person">people</span>`;
    }
    if (pullers.length) {
      return `<span class="pill ok"><span class="dot"></span>${pullers.length} worker${pullers.length === 1 ? "" : "s"}</span>`;
    }
    return `<span class="pill err"><span class="dot"></span>nobody</span>`;
  };

  const load = async () => {
    let data;
    try {
      data = await api("GET", "/api/v1/workers");
    } catch (e) {
      types.innerHTML = `<p class="empty">${esc(e.message)}</p>`;
      workers.innerHTML = "";
      gaps.hidden = true;
      collisions.hidden = true;
      return;
    }
    const allTypes = (data && data.types) || [];
    const workerRows = (data && data.workers) || [];
    // An engine knows two dozen built-in job types and a given installation uses two
    // of them. Listing every idle one buries the types someone actually deployed, so a
    // quiet built-in stays folded away until asked for.
    //
    // "Quiet" has to mean *unused*, which is what that sentence was always about — not
    // merely "nothing on the queue right now". A kind the engine serves itself has
    // nothing queued, nothing in flight and no puller (none may pull it), so on a
    // busy-only test a Worker Type that is working perfectly was folded away and one that
    // was failing was not: it appeared when it broke and vanished when it was fixed. An
    // operator looking for their Jira worker found nothing on a page whose whole subject
    // is who is doing the work.
    //
    // A deployed process referencing the type is what says an installation uses it, so
    // that keeps a row visible too. It is the same signal the Processes column shows,
    // which is why that column had to start counting worker, script, rule and user
    // tasks before this could lean on it.
    const busy = (t) => t.parked > 0 || t.inFlight > 0 || t.incidents > 0 || pullersOf(workerRows, t.type).length > 0;
    const inUse = (t) => busy(t) || (t.processes || []).length > 0;
    const idleBuiltIns = allTypes.filter((t) => t.builtIn && !inUse(t));
    const typeRows = showAllTypes ? allTypes : allTypes.filter((t) => !idleBuiltIns.includes(t));
    const unserved = typeRows.filter(
      (t) => t.leasable && t.parked > 0 && !t.inFlight && !pullersOf(workerRows, t.type).length);

    // The job-type table folds like every card here, but starts folded
    // (data-fold-default): the page's question is "is anything unserved?", which the
    // heading row answers, and the table is the detail behind it.
    types.innerHTML = `
      <div class="wk-head">
        <h2>Job types</h2>
        <span class="muted small">${typeRows.length} shown${unserved.length
          ? ` &middot; <span class="wk-unserved" title="${esc(`${unserved.length} job type${unserved.length === 1
            ? " has" : "s have"} work queued and nothing pulling it`)}">${unserved.length} unserved</span>` : ""}${
          idleBuiltIns.length ? ` &middot; <a href="#" id="wk-toggle-all">${showAllTypes
            ? "hide" : "show"} ${idleBuiltIns.length} idle built-in${idleBuiltIns.length === 1 ? "" : "s"}</a>` : ""}</span>
      </div>
      ${typeRows.length ? `<table data-dt-key="wk-types">
        <thead><tr>
          <th>Type</th><th>Served by</th>
          <th class="wk-num">Queued</th><th class="wk-num">In flight</th><th class="wk-num">Incidents</th>
        </tr></thead>
        <tbody>${typeRows.map((row) => {
          const pullers = pullersOf(workerRows, row.type);
          const stuck = unserved.includes(row);
          // Which process is waiting on this type. Fifty "nobody" rows say nothing
          // until you can see that, so the link is in the row rather than a drill-in.
          const used = (row.processes || []).map((u) =>
            `<a href="#/operations/p/${u.processDefKey}" title="${esc(`${u.processId} v${u.version}`)}">${esc(u.name || u.processId)}</a>`).join(", ");
          return `<tr class="${stuck ? "wk-stuck" : ""}">
            <td data-filter="${esc(row.type + " " + (row.processes || []).map((u) => `${u.name} ${u.processId}`).join(" "))}">
              <b>${esc(row.type)}</b>
              ${used ? `<span class="wk-used">${used}</span>` : ""}
              ${stuck ? `<span class="wk-why">Work is queued and nothing is pulling this type</span>` : ""}</td>
            <td>${servedBy(row, pullers)}</td>
            <td class="wk-num ${stuck ? "wk-count-bad" : ""}">${row.parked}${row.truncated ? "+" : ""}</td>
            <td class="wk-num ${stuck ? "wk-count-bad" : ""}">${row.servedInProcess ? "&mdash;" : row.inFlight}</td>
            <td class="wk-num">${row.incidents
              ? `<a href="#/operations/incidents">${row.incidents}</a>` : `<span class="muted">0</span>`}</td>
          </tr>`;
        }).join("")}</tbody>
      </table>` : `<p class="empty">No job types yet &mdash; deploy a process with a service task.</p>`}
      <p class="wk-note">An <b>in-process</b> type is worked by atlas itself and cannot be leased from
        outside; relocating it to a worker means turning that handler off.</p>`;

    workers.innerHTML = `
      <div class="wk-head">
        <h2>Workers</h2>
        <span class="muted small">${workerRows.length} seen this run</span>
      </div>
      ${workerRows.length ? `<table data-dt-key="wk-workers">
        <thead><tr>
          <th>Worker Instance</th><th>Pulls</th><th>Workers held</th>
          <th class="wk-num">In flight</th><th class="wk-num">Pulled</th>
          <th class="wk-num">Completed</th><th class="wk-num">Failed</th><th class="wk-num">Last seen</th>
        </tr></thead>
        <tbody>${workerRows.map((w) => `<tr class="${isStale(w) ? "wk-stale" : ""}">
          <td><b><a href="#" class="wk-open" data-worker="${esc(w.worker)}"
            title="Show the jobs this worker ran">${w.worker ? esc(w.worker) : "(unnamed)"}</a></b></td>
          <td>${Object.keys(w.types || {}).sort()
            .map((t) => `<span class="pill-kv">${esc(t)}</span>`).join(" ") || `<span class="muted">&mdash;</span>`}</td>
          <td>${(w.connectors || []).map((c) => `<span class="pill-kv">${esc(c)}${
              w.endpoints && Object.hasOwn(w.endpoints, c)
                ? ` <span class="muted">&rarr; ${esc(w.endpoints[c])}</span>` : ""}</span>`).join(" ")
            || `<span class="muted">&mdash;</span>`}</td>
          <td class="wk-num">${w.leased}</td>
          <td class="wk-num">${w.pulled}</td>
          <td class="wk-num">${w.completed}</td>
          <td class="wk-num ${w.failed ? "wk-count-bad" : "muted"}">${w.failed}</td>
          <td class="wk-num ${isStale(w) ? "wk-stale-at" : "muted"}">${esc(fmtSeen(w.lastSeen))}</td>
        </tr>`).join("")}</tbody>
      </table>` : `<p class="empty">No worker has pulled a job yet. A worker appears here the moment it
        leases its first job &mdash; point one at <span class="pill-kv">POST /api/v1/jobs/activate</span>
        and name the job type it serves.</p>`}
      <p class="wk-note">Counters are since this server started and are not restored on restart.
        <b>In flight</b> is what a Worker Instance holds a lease on right now. <b>Workers held</b> is
        what an instance reports it has credentials for &mdash; only it knows, since atlas holds none
        for a Worker Type it has handed over. Open an instance\u2019s name for the jobs it ran.</p>`;

    // Opening a worker asks for its recent jobs. They are deliberately not part of the
    // polled payload: the variables in them are process data, the endpoint is
    // admin-only, and a view that refreshes every few seconds should not carry them.
    workers.querySelectorAll(".wk-open").forEach((a) => {
      a.addEventListener("click", (ev) => {
        ev.preventDefault();
        showWorkerJobs(a.dataset.worker || "");
      });
    });

  // showWorkerJobs opens one worker's recent jobs: what it leased, what it was handed,
  // what it returned, and what failed.
  //
  // The counters above say how much; this says which. A failure that still has retries
  // left raises no incident, so before this its message existed nowhere an operator
  // could reach — the whole reason the dialog carries the error text at all.
  //
  // It is a tail in the server's memory, not history: a restart empties it, and a busy
  // worker pushes older jobs out. The dialog says so rather than letting an operator
  // read an empty list as "nothing ran".
  async function showWorkerJobs(worker) {
    const ov = document.createElement("div");
    ov.className = "modal-ov";
    ov.innerHTML = `
      <div class="modal wkjobs-modal" role="dialog" aria-modal="true" aria-label="Worker jobs">
        <div class="modal-head">
          <h2>${worker ? esc(worker) : "(unnamed worker)"} \u2014 recent jobs</h2>
          <button type="button" class="icon-btn" data-x aria-label="Close" title="Close">\u2715</button>
        </div>
        <div class="modal-body" id="wkjobs-body"><p class="empty">Loading\u2026</p></div>
        <div class="modal-foot">
          <span class="muted small">The last jobs this worker leased, newest first. The top of the
            list is the server\u2019s memory \u2014 a restart empties it, and older jobs age out.
            Anything under \u201cEarlier\u201d comes from the configured job-history worker and
            outlives a restart. The durable account of the run itself stays the instance
            timeline.</span>
          <button type="button" class="btn" data-done title="Close this dialog">Done</button>
        </div>
      </div>`;
    document.body.appendChild(ov);
    const close = () => { ov.remove(); document.removeEventListener("keydown", onKey); };
    const onKey = (e) => { if (e.key === "Escape") close(); };
    document.addEventListener("keydown", onKey);
    ov.addEventListener("mousedown", (e) => { if (e.target === ov) close(); });
    ov.querySelector("[data-x]").addEventListener("click", close);
    ov.querySelector("[data-done]").addEventListener("click", close);

    const body = ov.querySelector("#wkjobs-body");
    let jobs = [];
    try {
      const out = await api("GET", `/api/v1/workers/${encodeURIComponent(worker)}/jobs`);
      jobs = (out && out.jobs) || [];
    } catch (e) {
      // The endpoint is admin-only, and "you may not see this" is a different answer
      // from "nothing ran here" — saying which is the point.
      body.innerHTML = `<p class="empty">${esc(String(e && e.message || e))}</p>`;
      return;
    }
    if (!jobs.length) {
      // Nothing in this run — but the history may still hold the failure someone came
      // here to read, so the section below is still asked for.
      body.innerHTML = `<p class="empty">No jobs recorded for this worker in this run.</p>`;
      await appendHistory(ov, worker);
      return;
    }
    renderRuns(body, jobs);
    await appendHistory(ov, worker);
  }

  // renderRuns draws a list of job runs. The ring and the clio history share it: they
  // are the same rows, and showing them differently would suggest they are not.
  function renderRuns(body, jobs) {
    // Variables are shown collapsed: the list is for scanning outcomes, and a row of
    // JSON per job would bury the one that failed.
    const vars = (label, text) => text
      ? `<details class="wkjob-vars fold-sub"><summary>${label}</summary><pre>${esc(prettyJSON(text))}</pre></details>`
      : `<span class="muted small">${label}: none</span>`;
    body.innerHTML = `<div class="wkjob-list">${jobs.map((j) => {
      const took = j.settledAt && j.leasedAt
        ? `${Math.max(0, Math.round((j.settledAt - j.leasedAt) / 1e6))} ms` : "";
      return `<div class="wkjob wkjob-${esc(j.outcome.replace(/ /g, "-"))}">
        <div class="wkjob-head">
          <b>${esc(j.type)}</b>
          <span class="pill-kv">${esc(j.outcome)}</span>
          ${took ? `<span class="muted small">${esc(took)}</span>` : ""}
          ${j.elementId ? `<span class="muted small">${esc(j.elementId)}</span>` : ""}
          ${j.processInstanceKey
            ? `<a href="#/operations/i/${j.processInstanceKey}" title="Open the process instance">instance ${j.processInstanceKey}</a>`
            : ""}
        </div>
        ${j.error ? `<div class="wkjob-err">
          <div class="wkjob-attempts ${j.retries > 0 ? "" : "wkjob-parked"}">${j.retries > 0
            ? `${j.retries} ${j.retries === 1 ? "attempt" : "attempts"} left`
            : "No attempts left \u2014 this one has parked"}</div>
          <pre>${esc(j.error)}</pre></div>` : ""}
        <div class="wkjob-io">${vars("Handed in", j.in)}${vars("Returned", j.out)}</div>
      </div>`;
    }).join("")}</div>`;
  }

  // appendHistory adds what the configured clio worker holds, under the ring.
  //
  // It is a second request rather than part of the first because it reaches another
  // service: a dialog that waited on clio before showing anything would make the ring
  // — which is always there — hostage to a store that may not be. So the memory tail
  // renders first, and the history arrives under it or says why it did not.
  async function appendHistory(ov, worker) {
    const body = ov.querySelector("#wkjobs-body");
    if (!body) return;
    const box = document.createElement("div");
    box.className = "wkjob-history";
    box.innerHTML = `<div class="wkjob-history-head muted small">Loading the history\u2026</div>`;
    body.appendChild(box);

    let out;
    try {
      out = await api("GET", `/api/v1/workers/${encodeURIComponent(worker)}/history`);
    } catch (e) {
      box.innerHTML = `<div class="wkjob-history-head muted small">History unavailable: ${esc(String(e && e.message || e))}</div>`;
      return;
    }
    if (!out || !out.configured) {
      // Not a failure: this server was not asked to keep one. Naming the flag is more
      // use than an empty section that reads as "nothing ever ran".
      box.innerHTML = `<div class="wkjob-history-head muted small">${esc((out && out.note) || "No job history is configured on this server.")}</div>`;
      return;
    }
    const jobs = out.jobs || [];
    const head = `<div class="wkjob-history-head">
      <b>Earlier, from ${esc(out.connector)}</b>
      <span class="muted small">${jobs.length} entr${jobs.length === 1 ? "y" : "ies"}${
        out.scope === "failed" ? ", failures only" : ""}${
        out.truncated ? " \u2014 more than this window holds; query clio directly for the rest" : ""}${
        out.dropped ? ` \u2014 ${out.dropped} dropped while clio was slow or unreachable` : ""}</span>
    </div>`;
    if (!jobs.length) {
      box.innerHTML = head + `<p class="empty">Nothing in the history for this worker yet.</p>`;
      return;
    }
    const list = document.createElement("div");
    // The stored rows carry the same field names the ring does, so the same renderer
    // draws them. Only `in`/`out` arrive as text either way, which is why the ring
    // stores them as text in the first place.
    renderRuns(list, jobs);
    box.innerHTML = head;
    box.appendChild(list.firstElementChild);
  }

  // prettyJSON re-indents the stored JSON text for reading, and leaves it alone when it
  // will not parse — a clipped value is still worth showing as the text it is.
  function prettyJSON(text) {
    try { return JSON.stringify(JSON.parse(text), null, 2); } catch { return text; }
  }

    // Job types whose stored index a built-in has since taken. This is a data-directory
    // condition rather than a worker one, but it belongs where job types are shown, and
    // it has to be visible somewhere other than a container log: the server warns at
    // startup and `atlas check-job-types` answers offline, and neither reaches someone
    // running the engine on a machine they would rather not shell into.
    const collided = (data && data.jobTypeCollisions) || [];
    if (collided.length) {
      collisions.hidden = false;
      collisions.innerHTML = `
        <div class="wk-head"><h2>Job types on an index a built-in has taken</h2>
          <span class="muted small">${collided.length} type${collided.length === 1 ? "" : "s"}</span></div>
        <table class="no-enhance">
          <thead><tr><th>Job type</th><th class="wk-num">Index</th><th>That index now means</th></tr></thead>
          <tbody>${collided.map((c) => `<tr class="wk-stuck">
            <td><b>${esc(c.name)}</b></td>
            <td class="wk-num">${c.index}</td>
            <td><span class="pill-kv">${esc(c.nowMeans)}</span></td>
          </tr>`).join("")}</tbody>
        </table>
        <p class="wk-note">These types were given their index before a built-in Worker Type claimed it.
          Jobs already parked under it still carry it, so the engine would hand them to the built-in
          named above, while new jobs of the same type get a fresh index. Nothing is lost yet and the
          server runs normally &mdash; but do not treat these queues as healthy, and say so before the
          next deploy.</p>`;
    } else {
      collisions.hidden = true;
      collisions.innerHTML = "";
    }

    // Targets whose jobs are being held back (ADR-0340). This card sits above the queue
    // depths on purpose: a deep queue with a breaker over it and a deep queue nobody is
    // serving look identical in the type table, and only one of them means the engine has
    // decided to stop. Without this row, an outage that used to announce itself as a flood
    // of incidents announces itself as nothing at all.
    const held = (data && data.breakers) || [];
    if (held.length) {
      breakers.hidden = false;
      breakers.innerHTML = `
        <div class="wk-head"><h2>Held back</h2>
          <span class="muted small">${held.length} target${held.length === 1 ? "" : "s"}</span></div>
        <table class="no-enhance">
          <thead><tr><th>Target</th><th>Worker type</th><th>Since</th><th>Next attempt</th>
            <th>Last failure</th><th></th></tr></thead>
          <tbody>${held.map((b) => `<tr class="wk-stuck">
            <td><b>${esc(b.endpoint || b.connector || b.jobType)}</b>${b.state === "probing"
              ? ` <span class="pill-kv" title="One job is out right now, testing whether the target has recovered">probing</span>` : ""}</td>
            <td><span class="pill-kv">${esc(b.jobType)}</span></td>
            <td>${esc(fmtSeen(b.trippedAt))}</td>
            <td>${esc(fmtNext(b.probeAt))}</td>
            <td class="muted">${esc(b.reason || "\u2014")}</td>
            <td><button class="btn neutral sm" data-close-breaker="${esc(b.jobType)}"
              data-close-connector="${esc(b.connector || "")}"
              data-close-endpoint="${esc(b.endpoint || "")}"
              title="Stop holding this target's jobs back now, without waiting for the next attempt">Close now</button></td>
          </tr>`).join("")}</tbody>
        </table>
        <p class="wk-note">Atlas judged these targets down &mdash; three instances in a row failed against
          each &mdash; and stopped handing out their jobs. The held work is <b>waiting, not failed</b>: no
          retry has been spent on it and no incident raised, and it goes out by itself as soon as a target
          answers again. One job per attempt is sent through to test that. Fix the endpoint and press
          <b>Close now</b> if you would rather not wait; if the target is still down, the next three
          failures simply hold it again.</p>`;
      for (const b of breakers.querySelectorAll("[data-close-breaker]")) {
        b.onclick = async () => {
          b.disabled = true;
          try {
            // endpoint only where the row has one (a REST target, ADR-0340 amended):
            // every other breaker is keyed by job type and Worker as before.
            const target = { jobType: b.dataset.closeBreaker, connector: b.dataset.closeConnector };
            if (b.dataset.closeEndpoint) target.endpoint = b.dataset.closeEndpoint;
            await api("POST", "/api/v1/workers/breakers/close", target);
            toast("Released " + (b.dataset.closeEndpoint || b.dataset.closeConnector || b.dataset.closeBreaker));
          } catch (e) { toast(e.message, "err"); }
          setTimeout(load, 400);
        };
      }
    } else {
      breakers.hidden = true;
      breakers.innerHTML = "";
    }

    // Workers nothing can serve. This is the gap handing a credential to a Worker
    // Instance opens up: Atlas used to refuse an unconfigured worker when it held every
    // credential itself, and for a Worker Type it has handed over it no longer can. The
    // engine knows which names models ask for and the workers report which they hold;
    // only here do the two halves meet, which is why this is worth a card of its own
    // rather than a column somewhere.
    //
    // Every row names its version, because the deployment behind it need not be the
    // process's current one: an instance can still be running on a superseded version,
    // and a call activity can be pinned to one. Without the version the row reads as
    // "your current model is broken" about a model whose current version is fine.
    const missing = (data && data.unservedConnectors) || [];
    if (missing.length) {
      gaps.hidden = false;
      gaps.innerHTML = `
        <div class="wk-head"><h2>Workers nothing can serve</h2>
          <span class="muted small">${missing.length} name${missing.length === 1 ? "" : "s"}</span></div>
        <table class="no-enhance">
          <thead><tr><th>Worker</th><th>Worker type</th><th>Used by</th></tr></thead>
          <tbody>${missing.map((m) => `<tr class="wk-stuck">
            <td><b>${esc(m.name)}</b></td>
            <td><span class="pill-kv">${esc(m.jobType)}</span></td>
            <td>${(m.processes || []).map((p) => `<a href="#/operations/p/${p.processDefKey}" title="${
              esc(`${p.processId} v${p.version}`)}">${esc(p.name || p.processId)} <span class="ver-of">v${p.version}</span></a>`).join(", ")
              || `<span class="muted">&mdash;</span>`}</td>
          </tr>`).join("")}</tbody>
        </table>
        <p class="wk-note">These models name a worker, and neither atlas nor any Worker Instance seen
          this run holds a configuration for it &mdash; so their tasks will park. Configure the name on
          an instance that serves this Worker Type, or point the model at one that is configured. An
          instance that has not polled yet reports nothing, so a name may clear itself on its first poll. Only versions that
          can still create a job are counted: each process&rsquo;s current one, plus any an instance is
          running on or a call activity is pinned to &mdash; a version you superseded is not one of them.</p>`;
    } else {
      gaps.hidden = true;
      gaps.innerHTML = "";
    }

    // Supervised workers: the ones Atlas launched itself, and the only ones it can
    // restart or show logs for. A worker running in someone else's cluster gets the
    // counters above and nothing more — the view says so rather than offering a
    // button that would silently do nothing.
    const sup = (data && data.supervised) || [];
    if (sup.length) {
      supervised.hidden = false;
      supervised.innerHTML = `
        <div class="wk-head"><h2>Supervised by this server</h2>
          <span class="muted small">${sup.length} process${sup.length === 1 ? "" : "es"}</span></div>
        <table class="no-enhance">
          <thead><tr><th>Worker</th><th>Serves</th><th>State</th><th class="wk-num">PID</th>
            <th class="wk-num">Starts</th><th></th></tr></thead>
          <tbody>${sup.map((c) => `<tr class="${c.state === "failed" ? "wk-stuck" : ""}">
            <td><b>${esc(c.id)}</b>${c.lastExit
              ? `<span class="wk-why">${esc(c.lastExit)}</span>` : ""}</td>
            <td>${(c.kinds || []).map((k) => `<span class="pill-kv">${esc(k)}</span>`).join(" ")}</td>
            <td><span class="pill ${c.state === "running" ? "ok" : c.state === "failed" ? "err" : "warn"}">
              <span class="dot"></span>${esc(c.state)}</span></td>
            <td class="wk-num">${c.pid || "&mdash;"}</td>
            <td class="wk-num">${c.starts}</td>
            <td class="row-actions">
              ${(c.log || []).length ? `<button class="btn neutral sm" data-log="${esc(c.id)}" title="Show this worker’s recent log">Log</button>` : ""}
              <button class="btn neutral sm" data-restart="${esc(c.id)}" title="Restart this supervised worker process">&#8635; Restart</button></td>
          </tr>${(c.log || []).length ? `<tr class="wk-log-row" data-dt-detail data-log-for="${esc(c.id)}" hidden>
            <td colspan="6"><pre class="wk-log">${esc((c.log || []).join("\n"))}</pre></td></tr>` : ""}`).join("")}
          </tbody></table>`;
      for (const b of supervised.querySelectorAll("[data-restart]")) {
        b.onclick = async () => {
          b.disabled = true;
          try {
            await api("POST", `/api/v1/workers/${encodeURIComponent(b.dataset.restart)}/restart`);
            toast("Restarting " + b.dataset.restart);
          } catch (e) { toast(e.message, "err"); }
          setTimeout(load, 400);
        };
      }
      for (const b of supervised.querySelectorAll("[data-log]")) {
        b.onclick = () => {
          const row = supervised.querySelector(`[data-log-for="${CSS.escape(b.dataset.log)}"]`);
          if (row) row.hidden = !row.hidden;
        };
      }
    } else {
      supervised.hidden = true;
      supervised.innerHTML = "";
    }

    const toggle = document.getElementById("wk-toggle-all");
    if (toggle) {
      // The link sits in the card's heading row; on a folded card, fold.js opens the
      // card before it acts, so the rows it asks for are shown.
      toggle.onclick = (e) => { e.preventDefault(); showAllTypes = !showAllTypes; load(); };
    }
    enhanceViewTables();
    // A card that was empty when the route folded the view (no breaker held, every
    // name served) gets its heading on a later Refresh, and only this finds it then.
    foldCards(view, pageOf(location.hash));
  };

  document.getElementById("refresh").onclick = load;
  await load();
}

// viewBufferedMessages lists the messages kept for a subscription that has not opened yet
// (ADR-0370): published with a time to live while nothing waited for them. It is read a
// page at a time, narrowed to a message name and key, so the view costs what it shows.
async function viewBufferedMessages() {
  view.innerHTML = `
    <div class="between">
      <h1>Messages</h1>
      <span><button class="btn neutral" id="refresh" title="Reload the buffer">Refresh</button></span>
    </div>
    <p class="muted">Messages published with a time to live while nothing waited for them
    (ADR-0370). Each is kept until an instance starts waiting on its name and correlation
    key &mdash; that instance then receives it at once &mdash; or until its time is up and
    the timer sweep drops it. A message past its time is never delivered, even before the
    sweep reaches it. A publish without a time to live is not kept, and never shows here.</p>
    <div class="card">
      <div class="between" style="gap:8px;margin-bottom:8px">
        <span style="display:flex;gap:8px;flex-wrap:wrap">
          <input id="bm-name" class="filter-input" type="search" placeholder="Message name" aria-label="Message name">
          <input id="bm-key" class="filter-input" type="search" placeholder="Correlation key (needs a name)" aria-label="Correlation key">
          <button class="btn neutral" id="bm-apply">Filter</button>
        </span>
        <span class="muted" id="bm-total"></span>
      </div>
      <div id="bm-list"><p class="empty">Loading&hellip;</p></div>
      <div id="bm-more" style="margin-top:8px"></div>
    </div>`;
  const list = document.getElementById("bm-list");
  const more = document.getElementById("bm-more");
  const total = document.getElementById("bm-total");
  const nameIn = document.getElementById("bm-name");
  const keyIn = document.getElementById("bm-key");
  const fmtNano = (ns) => ns ? fmtDateTime(ns / 1e6) : "—";
  const payload = (vars) => (vars || []).map((v) => `${esc(v.name)} = ${esc(String(v.value).slice(0, 80))}`).join("<br>") || '<span class="muted">none</span>';
  const row = (m) => `<tr>
      <td><b>${esc(m.name)}</b>${m.expired ? ' <span class="pill warn" title="Past its time: nothing receives it now, and the next sweep drops it">expired</span>' : ""}</td>
      <td class="wrap-any">${m.correlationKey ? `<span class="chip">${esc(m.correlationKey)}</span>` : '<span class="muted">none</span>'}</td>
      <td class="wrap-any">${m.messageId ? esc(m.messageId) : '<span class="muted">—</span>'}</td>
      <td>${esc(fmtNano(m.bufferedAt))}</td>
      <td>${esc(fmtNano(m.expiresAt))}</td>
      <td class="wrap-any">${payload(m.variables)}</td>
    </tr>`;
  let rows = [];

  const load = async (after) => {
    const q = new URLSearchParams({ limit: "100" });
    const name = nameIn.value.trim();
    const key = keyIn.value.trim();
    if (name) q.set("name", name);
    if (name && key) q.set("correlationKey", key);
    if (after) q.set("after", after);
    let data;
    try {
      data = await api("GET", `/api/v1/messages/buffered?${q}`);
    } catch (e) {
      list.innerHTML = `<p class="empty">${esc(e.message)}</p>`;
      more.innerHTML = "";
      return;
    }
    rows = after ? rows.concat(data.messages || []) : (data.messages || []);
    total.textContent = `${data.total} waiting in all`;
    if (!rows.length) {
      list.innerHTML = `<p class="empty">Nothing waits${name ? ` for <b>${esc(name)}</b>` : ""}. A message is
        kept here only when it was published with <code>timeToLiveMs</code> and nothing was waiting for it.</p>`;
      more.innerHTML = "";
      return;
    }
    list.innerHTML = `<table class="table"><thead><tr>
        <th>Message</th><th>Correlation key</th><th>Message id</th><th>Published</th><th>Expires</th><th>Payload</th>
      </tr></thead><tbody>${rows.map(row).join("")}</tbody></table>`;
    more.innerHTML = data.nextCursor
      ? `<button class="btn ghost" id="bm-next">Load more</button>`
      : "";
    const next = document.getElementById("bm-next");
    if (next) next.addEventListener("click", () => load(data.nextCursor));
  };

  document.getElementById("refresh").addEventListener("click", () => load());
  document.getElementById("bm-apply").addEventListener("click", () => load());
  for (const input of [nameIn, keyIn]) {
    input.addEventListener("keydown", (e) => { if (e.key === "Enter") load(); });
  }
  await load();
}

async function viewMailOutbox() {
  view.innerHTML = `
    <div class="between">
      <h1>Outbox</h1>
      <span>
        <button class="btn neutral" id="refresh" title="Reload the outbox">Refresh</button>
        <button class="btn ghost danger" id="clear" title="Delete all messages from the preview outbox">Empty outbox</button>
      </span>
    </div>
    <p class="muted">Messages a mail worker using the <b>preview</b> provider
    delivered here instead of sending them (ADR-0150) — the zero-configuration way to
    see what a mail task actually produces, before a real provider exists. The message
    is framed by the same code that sends over SMTP or the Gmail API, so what you read
    here is what would go out. Nothing here was ever delivered to a recipient, and the
    outbox is memory only: it holds the newest messages and empties on restart.</p>
    <div class="card" id="ob-list"><p class="empty">Loading…</p></div>`;
  const list = document.getElementById("ob-list");
  const fmtNano = (ns) => ns ? fmtDateTime(ns / 1e6) : "—";
  const addrs = (a) => (a || []).join(", ");

  const load = async () => {
    let data;
    try {
      data = await api("GET", "/api/v1/mail/outbox");
    } catch (e) {
      list.innerHTML = `<p class="empty">${esc(e.message)}</p>`;
      return;
    }
    const msgs = (data && data.messages) || [];
    if (!msgs.length) {
      list.innerHTML = `<p class="empty">Nothing here yet. Add a mail worker with the
        <b>Preview</b> provider under Console &rsaquo; Workers, point a mail task at it,
        and every message it sends lands here.</p>`;
      return;
    }
    list.innerHTML = (data.truncated
      ? `<p class="muted" style="margin:10px 12px 0">Older messages have been dropped — the outbox keeps the newest ones.</p>`
      : "") + msgs.map((m) => `<details class="ob-msg fold-sub">
        <summary>
          <b>${esc(m.subject || "(no subject)")}</b>
          <span class="muted">· to ${esc(addrs(m.to)) || "—"}</span>
          <span class="muted">· ${esc(fmtNano(m.at))}</span>
          <span class="pill">${esc(m.connector || "?")}</span>
        </summary>
        <div class="ob-body">
          <div class="ob-head">
            <div><b>From</b> ${esc(m.from || "—")}</div>
            <div><b>To</b> ${esc(addrs(m.to)) || "—"}</div>
            ${m.cc && m.cc.length ? `<div><b>Cc</b> ${esc(addrs(m.cc))}</div>` : ""}
            ${m.bcc && m.bcc.length ? `<div><b>Bcc</b> ${esc(addrs(m.bcc))} <span class="muted">(never written into a header)</span></div>` : ""}
            ${m.messageId ? `<div><b>Message-ID</b> <span class="chip">${esc(m.messageId)}</span></div>` : ""}
          </div>
          ${m.body ? `<h3>Text</h3><pre class="ob-pre">${esc(m.body)}</pre>` : ""}
          ${m.html ? `<h3>HTML</h3><iframe class="ob-html" sandbox="" srcdoc="${esc(m.html)}" title="Rendered HTML body"></iframe>` : ""}
          <h3>Source</h3><pre class="ob-pre">${esc(m.raw || "")}</pre>
        </div>
      </details>`).join("");
  };

  document.getElementById("refresh").addEventListener("click", load);
  document.getElementById("clear").addEventListener("click", async () => {
    if (!confirm("Empty the preview outbox? Nothing here was ever sent.")) return;
    try {
      await api("DELETE", "/api/v1/mail/outbox");
      toast("Outbox emptied", "ok");
    } catch (e) { toast(e.message || "Could not empty the outbox", "warn"); }
    await load();
  });
  await load();
}

// viewADMockDirectory is the Operations "Mock directory" view: what the Active
// Directory workers running in mockup mode actually hold
// (ADR-0213).
//
// It is here because the Console used to show two things about a mocked directory and
// neither of them was the directory. The seed card under Organization > Workers holds
// the entries every forest *starts* from and is never written back, so an account a
// joiner created was not in it — reasonably mistaken for the directory all the same,
// since it was the only directory-shaped thing on screen. The other was the worker's
// log, one line per operation, which says what was asked for and not what is there.
//
// So this view is the directory: one card per worker, one tree per forest, the
// attributes of every entry, and the operation journal underneath. None of it is
// durable on either side — the forest dies with its worker, the report dies with this
// server — which the page says in as many words, because a view that looks like a
// database is how a mockup gets trusted with something it should not be.
async function viewADMockDirectory() {
  const gen = navGen;
  view.innerHTML = `
    <div class="between">
      <h1>Mock directory</h1>
      <span class="row" style="gap:12px; align-items:center">
        <label class="field inline" style="margin:0"><input type="checkbox" id="admockdir-follow" checked> Auto-refresh</label>
        <button class="btn neutral" id="admockdir-refresh" title="Reload what the workers have reported">Refresh</button>
      </span>
    </div>
    <p class="muted">What the Active Directory workers in <b>mockup mode</b> hold right now — the
    forests they simulate in their own memory, one per LDAP URL a task dialled. Nothing here
    reached a domain controller. It is not the <b>starting entries</b> under Organization &rsaquo;
    Workers: those are what every forest begins from and are never written back, so an account a
    process created appears here and not there. A worker restart empties its forests and they
    start from the seed again.</p>
    <div id="admockdir-list"><p class="empty">Loading…</p></div>`;
  const list = document.getElementById("admockdir-list");
  const fmtNano = (ns) => ns ? fmtDateTime(ns / 1e6) : "—";

  // splitDN breaks a DN into its RDNs, honouring the backslash escape — "cn=Meier\,
  // Ada,ou=users" is two components and not three, and a tree that got that wrong
  // would file an account under a container named after half its own name.
  const splitDN = (dn) => {
    const out = [];
    let cur = "";
    for (let i = 0; i < dn.length; i++) {
      const ch = dn[i];
      if (ch === "\\" && i + 1 < dn.length) { cur += ch + dn[++i]; continue; }
      if (ch === ",") { out.push(cur.trim()); cur = ""; continue; }
      cur += ch;
    }
    out.push(cur.trim());
    return out.filter((p) => p !== "");
  };

  // treeOf builds the containment tree from the DNs alone: the mock accepts an entry
  // whose parent does not exist (it has no schema and demanding a seeded OU chain
  // would cost every trial run a fixture), so a container is often implied by its
  // children rather than being an entry of its own. Such a node renders as a plain
  // label with no attributes, which is exactly what it is.
  const treeOf = (entries) => {
    const root = { children: new Map() };
    for (const e of entries || []) {
      const parts = splitDN(e.dn || "").reverse(); // dc=com, dc=example, ou=users, cn=Arno
      let node = root;
      for (const part of parts) {
        const key = part.toLowerCase();
        if (!node.children.has(key)) node.children.set(key, { rdn: part, children: new Map() });
        node = node.children.get(key);
      }
      node.entry = e;
    }
    return root;
  };

  const attrTable = (attrs) => {
    const names = Object.keys(attrs || {}).sort((a, b) => a.localeCompare(b));
    if (!names.length) return `<p class="muted" style="margin:6px 0 0">No attributes.</p>`;
    return `<table class="admock-attrs"><tbody>${names.map((n) => `<tr>
      <th>${esc(n)}</th><td>${(attrs[n] || []).map((v) => `<code>${esc(v)}</code>`).join("<br>")}</td>
    </tr>`).join("")}</tbody></table>`;
  };

  const renderNode = (node) => {
    const kids = [...node.children.values()].sort((a, b) => a.rdn.localeCompare(b.rdn));
    const inner = kids.length ? `<ul class="admock-tree">${kids.map(renderNode).join("")}</ul>` : "";
    if (!node.entry) {
      // Implied container: no entry of its own, so nothing to open.
      return `<li><span class="admock-node muted">${esc(node.rdn)}</span>${inner}</li>`;
    }
    const attrs = node.entry.attributes || {};
    const count = Object.keys(attrs).length;
    // data-k is the entry's identity across renders: what you opened stays open when
    // the view refreshes under you. The DN is unique within a forest, and the forest
    // and worker are prefixed by the callers below.
    return `<li><details class="admock-entry fold-sub" data-k="e|${esc(node.entry.dn || "")}">
        <summary><span class="admock-node">${esc(node.rdn)}</span>
          <span class="muted">· ${count} attribute${count === 1 ? "" : "s"}</span></summary>
        <div class="admock-detail">
          <div class="muted admock-dn">${esc(node.entry.dn || "")}</div>
          ${attrTable(attrs)}
        </div>
      </details>${inner}</li>`;
  };

  const renderForest = (f) => {
    const entries = f.entries || [];
    const tree = treeOf(entries);
    const body = entries.length
      ? `<ul class="admock-tree admock-root">${[...tree.children.values()]
          .sort((a, b) => a.rdn.localeCompare(b.rdn)).map(renderNode).join("")}</ul>`
      : `<p class="empty">This forest is empty — nothing has been created in it yet.</p>`;
    return `<div class="admock-forest" data-forest="${esc(f.url || "?")}">
      <div class="between">
        <h3><code>${esc(f.url || "?")}</code></h3>
        <span class="muted">${f.held || 0} entr${(f.held || 0) === 1 ? "y" : "ies"}</span>
      </div>
      ${f.truncated ? `<p class="muted">Showing the first ${entries.length} of ${f.held} —
        a forest this large is past what this view carries.</p>` : ""}
      ${body}
    </div>`;
  };

  const renderWorker = (w) => {
    const forests = w.forests || [];
    const ops = w.operations || [];
    // The whole worker is one card that folds under its heading (fold.js), remembered
    // by the worker's name: a mockup run against several forests is a lot of screen, and
    // an operator watching two workers wants to put one away without losing it. Open by
    // default — a card you have to open to learn there is anything in it is the state
    // this view exists to end.
    return `<div class="card admock-worker" data-worker="${esc(w.worker || "?")}" data-fold="${esc(w.worker || "?")}">
        <div class="admock-head">
          <h2>${esc(w.worker || "?")}</h2>
          <span class="muted">${w.seeded || 0} starting entr${(w.seeded || 0) === 1 ? "y" : "ies"} ·
          ${forests.length} forest${forests.length === 1 ? "" : "s"} dialled</span>
          <span class="admock-card-state">
            <span class="pill warn"><span class="dot"></span>mockup</span>
            <span class="muted" style="margin-left:8px">reported ${esc(fmtNano(w.at))}</span>
          </span>
        </div>
        ${forests.length ? forests.map(renderForest).join("")
          : `<p class="empty">No directory dialled yet. This worker is in mockup mode and has served
             no Active Directory task since it started — the first one creates the forest it names.</p>`}
        ${ops.length ? `<details class="admock-ops fold-sub" data-k="ops"><summary>${ops.length} operation${ops.length === 1 ? "" : "s"}</summary>
          <table class="admock-attrs"><tbody>${ops.map((o) => `<tr>
            <th>${esc(o.op || "")}</th>
            <td><code>${esc(o.dn || "")}</code>${o.detail ? ` <span class="muted">${esc(o.detail)}</span>` : ""}</td>
          </tr>`).reverse().join("")}</tbody></table></details>` : ""}
    </div>`;
  };

  // openKeys is which entries the reader has expanded, addressed by worker, forest and
  // DN rather than by position — a refresh must not close what somebody is reading, and
  // an entry that moved because a sibling was created is still the same entry.
  const keyOf = (d) => {
    const w = d.closest("[data-worker]"), f = d.closest("[data-forest]");
    return `${w ? w.dataset.worker : ""}|${f ? f.dataset.forest : ""}|${d.dataset.k || ""}`;
  };
  const foldState = () => {
    const state = new Map();
    for (const d of list.querySelectorAll("details")) state.set(keyOf(d), d.open);
    return state;
  };
  // Both directions are remembered, which is why this is a map and not a set of open
  // keys: a card is open by default, so "closed" is a decision too. A section the
  // reader has never seen — a worker reporting for the first time — is not in the map
  // and keeps whatever the markup says.
  const refold = (state) => {
    for (const d of list.querySelectorAll("details")) {
      const was = state.get(keyOf(d));
      if (was !== undefined) d.open = was;
    }
  };

  // The last payload rendered. A poll that brings nothing new leaves the DOM alone
  // entirely: the view refreshes every few seconds, and rebuilding an identical tree
  // would cost the reader their place — and their open entries — for no news at all.
  let rendered = null;
  const load = async () => {
    let data;
    try {
      data = await api("GET", "/api/v1/ad/mock-directory");
    } catch (e) {
      rendered = null; // re-render once it answers again, whatever it says
      list.innerHTML = `<p class="empty">${esc(e.message)}</p>`;
      return;
    }
    const fresh = JSON.stringify(data);
    if (fresh === rendered) return;
    const folds = foldState();
    rendered = fresh;
    const workers = (data && data.workers) || [];
    if (!workers.length) {
      list.innerHTML = `<div class="card"><p class="empty">No worker has reported a mock directory.
        Switch <b>Serve Active Directory tasks against a mockup</b> on under Organization &rsaquo;
        Workers; the worker restarts and reports itself, and every AD task it then serves shows up
        here.</p></div>`;
      return;
    }
    list.innerHTML = workers.map(renderWorker).join("");
    refold(folds);
    // The cards are new, so they get their toggles and their remembered fold again.
    foldCards(list, pageOf(location.hash));
  };

  await load();
  if (superseded(gen)) return;
  document.getElementById("admockdir-refresh").addEventListener("click", load);
  const follow = document.getElementById("admockdir-follow");
  // Five seconds: a mockup run is something you watch while clicking through a
  // process, and the read is a small in-memory list on a server that is not the
  // engine's run loop.
  const timer = setInterval(() => { if (follow.checked) load(); }, 5000);
  window.__atlasCleanup = () => clearInterval(timer);
}

// viewSQLMockJournal is the Operations "Mock database" view: what the SQL workers in
// mockup mode were actually asked (ADR-0224).
//
// It is the mock directory's sibling with one difference that decides its whole shape.
// That view answers "what is in the directory now" — state, so it draws a tree. This
// mock holds no state at all: it answers statements and executes nothing, so an INSERT
// changes nothing a later SELECT would see. There is no "now" to draw. What there is,
// is the sequence — and the sequence is the answer to the question a mockup run is made
// to ask: what did my process do?
//
// The refusals are the entries that matter most. A statement nobody seeded fails and
// names itself and its values, and that is how an operator builds the seed: read it
// here, paste it into the card under Workers.
async function viewSQLMockJournal() {
  const gen = navGen;
  view.innerHTML = `
    <div class="between">
      <h1>Mock database</h1>
      <span class="row" style="gap:12px; align-items:center">
        <label class="field inline" style="margin:0"><input type="checkbox" id="sqlmock-follow" checked> Auto-refresh</label>
        <button class="btn neutral" id="sqlmock-refresh" title="Reload what the workers have reported">Refresh</button>
      </span>
    </div>
    <p class="muted">Every statement the SQL workers in <b>mockup mode</b> have been asked, newest
    last. Nothing here reached a database. A statement shown in red had <b>no prepared answer</b> —
    it failed, and it names itself and the values it was given so you can paste it into the
    <b>Databases</b> card under Organization &rsaquo; Workers. There is no table to browse: this
    mockup answers statements and executes none, so an <code>INSERT</code> does not change what a
    later <code>SELECT</code> returns. A worker restart empties its journal.</p>
    <div id="sqlmock-list"><p class="empty">Loading…</p></div>`;
  const list = document.getElementById("sqlmock-list");
  const fmtNano = (ns) => ns ? fmtDateTime(ns / 1e6) : "—";

  // A bound value, as it goes to the driver. Rendered as JSON so a string "7" and the
  // number 7 are distinguishable — which is the whole question when a lookup found
  // nobody, and the reason this view carries the values at all.
  const val = (v) => `<code>${esc(JSON.stringify(v))}</code>`;
  const boundList = (st) => {
    const named = st.named || null;
    if (named && Object.keys(named).length) {
      return Object.keys(named).sort().map((k) => `${esc(k)} = ${val(named[k])}`).join(", ");
    }
    const params = st.params || [];
    if (!params.length) return "";
    // Numbered the way the statement addresses them, so the reader can line the value
    // up with the placeholder rather than counting commas.
    return params.map((p, i) => `<span class="muted">${i + 1}</span> ${val(p)}`).join(", ");
  };

  const renderStatement = (st) => {
    const bound = boundList(st);
    return `<tr class="${st.failed ? "sqlmock-failed" : ""}">
      <td class="sqlmock-seq muted">${esc(st.seq || "")}</td>
      <td>
        <code class="sqlmock-stmt">${esc(st.statement || "")}</code>
        ${bound ? `<div class="muted sqlmock-bound">${bound}</div>` : ""}
        ${st.failed && st.detail ? `<div class="sqlmock-detail">${esc(st.detail)}</div>` : ""}
      </td>
    </tr>`;
  };

  const renderWorker = (w) => {
    const sts = w.statements || [];
    const failed = sts.filter((s) => s.failed).length;
    // One card per worker, folding under its heading (fold.js) and remembered by the
    // worker's name, so a refresh does not reopen what somebody closed.
    return `<div class="card sqlmock-worker" data-worker="${esc(w.worker || "?")}" data-fold="${esc(w.worker || "?")}">
        <div class="admock-head">
          <h2>${esc(w.worker || "?")}</h2>
          <span class="muted">${w.seeded || 0} prepared answer${(w.seeded || 0) === 1 ? "" : "s"} ·
          ${w.held || 0} statement${(w.held || 0) === 1 ? "" : "s"} asked${
            failed ? ` · <b>${failed}</b> with no answer` : ""}</span>
          <span class="admock-card-state">
            <span class="pill warn"><span class="dot"></span>mockup</span>
            <span class="muted" style="margin-left:8px">reported ${esc(fmtNano(w.at))}</span>
          </span>
        </div>
        ${w.truncated ? `<p class="muted">Showing the newest ${sts.length} of ${w.held} — a run this
          long is past what this view carries.</p>` : ""}
        ${sts.length
          ? `<table class="admock-attrs sqlmock-table"><tbody>${sts.map(renderStatement).join("")}</tbody></table>`
          : `<p class="empty">Nothing asked yet. This worker is in mockup mode and has served no
             database task since it started.</p>`}
    </div>`;
  };

  // The last payload rendered. A poll that brings nothing new leaves the DOM alone: the
  // view refreshes every few seconds, and rebuilding an identical table would cost the
  // reader their scroll position for no news at all.
  let rendered = null;
  const load = async () => {
    let data;
    try {
      data = await api("GET", "/api/v1/sql/mock-journal");
    } catch (e) {
      rendered = null; // re-render once it answers again, whatever it says
      list.innerHTML = `<p class="empty">${esc(e.message)}</p>`;
      return;
    }
    const fresh = JSON.stringify(data);
    if (fresh === rendered) return;
    rendered = fresh;
    const workers = (data && data.workers) || [];
    if (!workers.length) {
      list.innerHTML = `<div class="card"><p class="empty">No worker has reported a mockup run.
        Switch <b>Answer database tasks from a mockup</b> on under Organization &rsaquo; Workers;
        the worker restarts and reports itself, and every database task it then serves shows up
        here.</p></div>`;
      return;
    }
    list.innerHTML = workers.map(renderWorker).join("");
    // The cards are new, so they get their toggles and their remembered fold again.
    foldCards(list, pageOf(location.hash));
  };

  await load();
  if (superseded(gen)) return;
  document.getElementById("sqlmock-refresh").addEventListener("click", load);
  const follow = document.getElementById("sqlmock-follow");
  // Five seconds, like the mock directory: a mockup run is something you watch while
  // clicking through a process, and the read is a small in-memory list on a server that
  // is not the engine's run loop.
  const timer = setInterval(() => { if (follow.checked) load(); }, 5000);
  window.__atlasCleanup = () => clearInterval(timer);
}

// viewMockups is the Operations "Mockups" view (ADR-0216): one card per mockup, drawn by
// its kind's renderer in mockups.js. Today the SharePoint Workers with the Mockup
// provider (ADR-0484) are its cards; the AD and SQL mockups keep
// their pages until they move here, and the page links to them so the question "what is
// simulated right now" still has one starting point. This is the page around the cards —
// the refresh, the folds a refresh must not undo, and emptying a SharePoint site.
async function viewMockups() {
  const gen = navGen;
  view.innerHTML = `
    <div class="between">
      <h1>Mockups</h1>
      <span class="row" style="gap:12px; align-items:center">
        <label class="field inline" style="margin:0"><input type="checkbox" id="spmock-follow" checked> Auto-refresh</label>
        <button class="btn neutral" id="spmock-refresh" title="Reload what the mockups hold">Refresh</button>
      </span>
    </div>
    <p class="muted">What the mockups hold and every operation they were asked, newest last.
    Nothing here reached a real system. A <b>SharePoint</b> Worker with the provider <b>Mockup</b>
    keeps its site in this server's memory: a list or library exists from the first time a task
    writes to it, and a restart of atlas empties it. An operation shown in red was <b>refused</b> —
    as the real site would have refused it — and failed its task with the reason given. The
    <a href="#/operations/ad-mock">mock directory</a>, the <a href="#/operations/sql-mock">mock
    database</a> and the <a href="#/operations/outbox">preview outbox</a> still have pages of
    their own.</p>
    <div id="spmock-list"><p class="empty">Loading…</p></div>`;
  const list = document.getElementById("spmock-list");

  // A card folds under its heading (fold.js), remembered by its worker. The sections
  // inside it — a list, the operations — are remembered here by worker and section,
  // both ways, so a refresh neither reopens what somebody closed nor closes what they
  // opened.
  const keyOf = (d) => {
    const w = d.closest("[data-worker]");
    return `${w ? w.dataset.worker : ""}|${d.dataset.k || ""}`;
  };
  const foldState = () => {
    const state = new Map();
    for (const d of list.querySelectorAll("details")) state.set(keyOf(d), d.open);
    return state;
  };
  const refold = (state) => {
    for (const d of list.querySelectorAll("details")) {
      const was = state.get(keyOf(d));
      if (was !== undefined) d.open = was;
    }
  };

  let rendered = null;
  const load = async () => {
    let data;
    try {
      data = await api("GET", "/api/v1/mocks");
    } catch (e) {
      rendered = null;
      list.innerHTML = `<p class="empty">${esc(e.message)}</p>`;
      return;
    }
    const fresh = JSON.stringify(data);
    if (fresh === rendered) return;
    const folds = foldState();
    rendered = fresh;
    list.innerHTML = mockupsHTML(data);
    refold(folds);
    foldCards(list, pageOf(location.hash));
  };

  list.addEventListener("click", async (e) => {
    const btn = e.target.closest("[data-spmock-clear]");
    if (!btn) return;
    // The button sits in the card's heading row; on a folded card fold.js opens the card
    // before this runs, so what it empties is in view.
    e.preventDefault();
    const worker = btn.dataset.spmockClear;
    if (!confirm(`Empty the mockup site of ${worker}? Its lists, libraries and journal are gone; nothing outside this server is touched.`)) return;
    try {
      await api("DELETE", "/api/v1/sharepoint/mock-sites/" + encodeURIComponent(worker));
      toast(`The site of ${worker} is empty`, "ok");
    } catch (err) {
      toast("Could not empty the site: " + (err && err.message ? err.message : err), "warn");
    }
    await load();
  });

  await load();
  if (superseded(gen)) return;
  document.getElementById("spmock-refresh").addEventListener("click", load);
  const follow = document.getElementById("spmock-follow");
  // Five seconds, like its two siblings: a mockup run is watched while clicking through a
  // process, and the read is a small in-memory snapshot off the engine's run loop.
  const timer = setInterval(() => { if (follow.checked) load(); }, 5000);
  window.__atlasCleanup = () => clearInterval(timer);
}

// viewDecisionDetail lists every evaluation of one decision — its "instances" —
// newest first, each showing the exact inputs it saw, the outputs it produced, and
// (expandable) the temis trace of which rules fired (ADR-0066). This is the
// drill-down for debugging a decision that isn't returning what you expect: the
// inputs show the precise evaluated value, with its JSON type and quoting, so a
// string compared against a number, a stray space, or a wrong type is visible.
async function viewDecisionDetail(id) {
  setTitle(`${id} · Decisions`);
  view.innerHTML = `
    <div class="between">
      <div>
        <div class="muted" style="font-size:12px"><a href="#/operations/decisions">← Decisions</a></div>
        <h1>${esc(id)}</h1>
      </div>
      <button class="btn neutral" id="refresh" title="Reload this decision’s evaluations">Refresh</button>
    </div>
    <p class="muted">Every evaluation of this decision, newest first — one row per
    evaluation. <b>Inputs</b> is what the decision actually saw (each value with its
    type); <b>Result</b> is what it produced, tagged with the rule that fired. Hover a
    result marked <b>&#8862;</b> to see the decision table with the matched rule
    highlighted — a rule that never matches (a string compared against a number, a
    stray space, a wrong type) shows its condition in red.</p>
    <h2 style="margin-top:20px">Deployed versions</h2>
    <p class="muted">Every version of this decision the engine holds, newest first.
    <b>Held by</b> names the deployed processes that pinned this exact version when they
    were deployed — they carry no copy of it, so it cannot be removed while they exist.
    Removing a version history goes oldest first: the current version cannot go while
    older ones remain, because the next deploy would silently fall back to one of
    them.</p>
    <div class="card" style="padding:0">
      <table data-dt-key="decision-versions">
        <thead><tr><th>Version</th><th>Key</th><th>Model</th><th>Deployed</th><th>Held by</th><th></th></tr></thead>
        <tbody id="version-rows"><tr><td colspan="6" class="empty">Loading…</td></tr></tbody>
      </table>
    </div>
    <div class="card" style="padding:0; margin-top:20px">
      <table data-dt-key="decision-evals">
        <thead><tr><th>When</th><th>Instance</th><th>Element</th><th>Inputs</th><th>Result</th><th></th></tr></thead>
        <tbody id="rows"><tr><td colspan="6" class="empty">Loading…</td></tr></tbody>
      </table>
    </div>
    <div class="dec-pop" id="dec-pop" hidden></div>`;
  const tbody = document.getElementById("rows");
  const pop = document.getElementById("dec-pop");
  const fmtNano = (ns) => ns ? fmtDateTime(ns / 1e6) : "—";
  // The rule matrix is drawn by dmn-trace.js, the one renderer the decision
  // editor's Test panel also uses, so a trace reads the same in both places.
  const tablesOf = (r) => traceTablesOf(r && r.trace);
  const matchedNums = (r) => matchedRuleNumbers(r && r.trace);
  const miniTable = (tt, n) => renderTraceTable(tt, n);

  // The deployed versions of this decision, and what holds each of them
  // (ADR-0336). It is the only place in the product
  // that answers "what is using this version", which is a question asked without a
  // deletion in mind — and the place a deletion has to stand.
  const versionRows = document.getElementById("version-rows");
  const loadVersions = async () => {
    let rows = [];
    try {
      rows = await api("GET", `/api/v1/decision-deployments?decisionId=${encodeURIComponent(id)}`) || [];
    } catch (e) {
      versionRows.innerHTML = `<tr><td colspan="6" class="empty">${esc(e.message)}</td></tr>`;
      return;
    }
    if (!rows.length) {
      versionRows.innerHTML = `<tr><td colspan="6" class="empty">
        This decision has no deployment of its own. It is evaluated from the model
        bundled with the process that calls it.</td></tr>`;
      return;
    }
    versionRows.innerHTML = rows.map((r) => {
      // Each holder says how it holds the version (ADR-0423): frozen at its deploy,
      // which deploying the process again undoes for new instances, or named on
      // purpose by its task.
      const held = (r.pinnedBy || []).length
        ? (r.pinnedBy || []).map((p) => {
            const how = holderNote(p);
            return `<a href="#/operations/p/${p.key}" title="${esc(how.title)}">${esc(p.name || p.processId)}</a>` +
              (how.label ? ` <span class="muted" title="${esc(how.title)}">${esc(how.label)}</span>` : "");
          }).join(", ")
        : '<span class="muted">—</span>';
      // The server decides; this only keeps the reader from clicking into a refusal,
      // and carries its reason as the tooltip.
      const state = versionDeleteState(r, rows);
      const action = state.deletable
        ? `<button class="btn ghost" data-delver="${r.key}" title="Remove this deployed version">Delete</button>`
        : `<span class="muted" title="${esc(state.why)}">held</span>`;
      return `<tr>
        <td><b>v${r.version}</b>${r.current ? ' <span class="pill ok"><span class="dot"></span>current</span>' : ""}</td>
        <td class="muted">${r.key}</td>
        <td class="muted">${esc(r.resourceName || r.modelName || "—")}</td>
        <td class="muted" data-sort="${r.deployedAt || 0}">${esc(fmtTime(r.deployedAt))}${r.deployedBy ? " · " + esc(r.deployedBy) : ""}</td>
        <td>${held}</td>
        <td class="row-actions">${action}</td></tr>`;
    }).join("");
    enhanceViewTables();
  };
  versionRows.addEventListener("click", async (e) => {
    const btn = e.target.closest("[data-delver]");
    if (!btn) return;
    if (!window.confirm("Remove this deployed version? Processes already pinned to it keep running against it — this is refused if any are.")) return;
    btn.disabled = true;
    try {
      await api("DELETE", `/api/v1/decision-deployments/${encodeURIComponent(btn.dataset.delver)}`);
      toast("Removed the deployed version", "ok");
    } catch (err) {
      // The server's refusal is the explanation: it names what is holding the
      // version, or why the current one cannot go yet.
      toast(err.message, "err");
      btn.disabled = false;
    }
    await loadVersions();
  });

  let evals = [];
  const load = async () => {
    try {
      evals = await api("GET", `/api/v1/decisions/${encodeURIComponent(id)}/evaluations`) || [];
      if (!evals.length) {
        tbody.innerHTML = `<tr><td colspan="6" class="empty">
          This decision has not been evaluated yet. Start a process instance whose
          business rule task calls it.</td></tr>`;
        return;
      }
      tbody.innerHTML = evals.map((r, i) => {
        const ins = r.inputs && typeof r.inputs === "object" ? Object.entries(r.inputs) : [];
        const pills = ins.length
          ? `<div class="in-pills">${ins.map(([k, v]) => `<span class="pill-kv"><b>${esc(k)}</b> = ${esc(traceValue(v))}</span>`).join("")}</div>`
          : '<span class="muted">—</span>';
        const outs = r.outputs && typeof r.outputs === "object" ? Object.entries(r.outputs) : [];
        const nums = matchedNums(r);
        const badge = nums.length ? `<span class="res-rule">Rule ${nums.join(", ")}</span>` : "";
        const hoverable = tablesOf(r).length ? " hoverable" : "";
        const result = outs.length
          ? `<div class="res">${outs.map(([k, v], oi) =>
              `<div class="res-row${hoverable}" data-ev="${i}"${hoverable ? ' tabindex="0"' : ""}>
                <span class="res-key">${esc(k)}</span>
                <span class="res-val">${esc(traceValue(v))}</span>
                ${oi === 0 ? badge : ""}
              </div>`).join("")}</div>`
          : '<span class="muted">—</span>';
        // The same door the replay's decision cards carry: the decision's graph with
        // this case drawn on it. data-decat is the server's exact decimal string, not
        // r.at — a nanosecond timestamp is past what a browser holds in a number, so
        // the parsed value is rounded and would address an evaluation that does not
        // exist (decision-graph.js).
        return `<tr>
          <td class="muted" data-sort="${r.at || 0}">${esc(fmtNano(r.at))}</td>
          <td><a href="#/operations/i/${r.instanceKey}" title="Replay this instance step by step">&#9654; ${r.instanceKey}</a></td>
          <td class="muted">${esc(r.elementId || "—")}${r.decisionVersion ? ` <span class="res-rule" title="The deployed version that answered">v${esc(String(r.decisionVersion))}</span>` : ""}</td>
          <td class="wrap-any">${pills}</td>
          <td class="wrap-any">${result}</td>
          <td class="row-actions"><button type="button" class="dec-open" data-decat="${esc(r.atKey || String(r.at))}"
            title="Open this decision's requirements graph with this case drawn on it">How this was decided &rarr;</button></td>
        </tr>`;
      }).join("");
    } catch (e) {
      tbody.innerHTML = `<tr><td colspan="6" class="empty">${esc(e.message)}</td></tr>`;
    }
  };

  // A shared, viewport-positioned popover reveals the matched-rule table on hover —
  // the "table as graphic" from temis, without a column of raw JSON.
  const showPop = (row) => {
    const r = evals[Number(row.dataset.ev)];
    const tables = tablesOf(r);
    if (!tables.length) return;
    pop.innerHTML = `<div class="pop-title">${esc(id)}</div>` +
      tables.map((tt, i) => miniTable(tt, tables.length > 1 ? i + 1 : 0)).join("");
    pop.hidden = false;
    placeTracePop(pop, row.getBoundingClientRect());
  };
  const hidePop = () => { pop.hidden = true; };
  // Opening the graph is the deliberate half of the same question the hover answers
  // in passing, and it is the one that survives being read by somebody else.
  tbody.addEventListener("click", (e) => {
    const btn = e.target.closest(".dec-open");
    if (!btn || !tbody.contains(btn)) return;
    const r = evals.find((x) => String(x.atKey || x.at) === btn.dataset.decat);
    if (!r) return;
    hidePop();
    openDecisionGraph({
      api, instanceKey: r.instanceKey, at: r.atKey || r.at,
      decisionId: id, taskLabel: r.elementId || "",
    });
  });
  tbody.addEventListener("pointerover", (e) => {
    const row = e.target.closest(".res-row.hoverable");
    if (row && tbody.contains(row)) showPop(row);
  });
  tbody.addEventListener("pointerout", (e) => {
    const row = e.target.closest(".res-row.hoverable");
    if (row && !(e.relatedTarget && e.relatedTarget.closest && e.relatedTarget.closest(".res-row.hoverable") === row)) hidePop();
  });
  tbody.addEventListener("focusin", (e) => { const row = e.target.closest(".res-row.hoverable"); if (row) showPop(row); });
  tbody.addEventListener("focusout", hidePop);

  document.getElementById("refresh").addEventListener("click", () => { load(); loadVersions(); });
  await Promise.all([load(), loadVersions()]);
}

// ---------- Tasks (Outlook-style inbox, ADR-0028) ----------

// A task's display title: the user task's element name, falling back to its BPMN
// id so a task authored without a name is still recognizable.
const taskTitle = (t) => t.name || t.elementId || "User task";

// taskPriority defaults an absent/zero priority to 50 (the model default), so
// sorting and display are stable regardless of what the API omits.
const taskPriority = (t) => (t.priority && t.priority > 0 ? t.priority : 50);

// taskOrder sorts the inbox like a real task list: tasks with a due date come
// first, earliest due first (an overdue task floats to the very top); then higher
// priority; then, as a stable tiebreak, older tasks (smaller key) first.
function taskOrder(a, b) {
  const da = a.dueDate || 0, db = b.dueDate || 0;
  if (!!da !== !!db) return da ? -1 : 1; // a due task before an undated one
  if (da && db && da !== db) return da - db; // sooner due first
  const pa = taskPriority(a), pb = taskPriority(b);
  if (pa !== pb) return pb - pa; // higher priority first
  return a.key < b.key ? -1 : a.key > b.key ? 1 : 0;
}

// openedLabel is when a task was opened as a short date and time, or "" when the
// server did not say. It is shown on the row and is part of what the filter
// searches, so "28.9." finds the tasks opened that day.
function openedLabel(t) {
  if (!t || !t.createdAt) return "";
  return fmtDateTime(t.createdAt, { seconds: false });
}

// dueInfo turns a task's Unix-ms due date into a short relative label and an
// overdue flag, or null when the task has no due date.
function dueInfo(t) {
  if (!t.dueDate) return null;
  const ms = t.dueDate - Date.now();
  const overdue = ms < 0;
  const mins = Math.round(Math.abs(ms) / 60000);
  let rel;
  if (mins < 1) rel = overdue ? "just now" : "in <1 min";
  else if (mins < 60) rel = `${mins} min`;
  else if (mins < 60 * 24) rel = `${Math.round(mins / 60)} h`;
  else rel = `${Math.round(mins / (60 * 24))} d`;
  const label = overdue ? `Overdue by ${rel}` : `Due in ${rel}`;
  const abs = fmtDateTime(t.dueDate);
  return { overdue, label, rel, abs };
}

// The built-in inbox folders. Each is a predicate over a task plus the current
// identity — with auth off "me" is a display-only identity the user types, and
// folder membership is derived purely from the task's assignment metadata.
//
// They are evaluated in the browser over the loaded page, which is what they have
// always done. The folders a person *makes* are not: those are a saved rule the
// server evaluates over the whole open-task population
// (ADR-0268), because a filter that only sees the
// capped page would report an empty folder while matching work exists.
const TASK_FOLDERS = [
  { id: "all", label: "All tasks", match: () => true },
  { id: "mine", label: "Assigned to me", match: (t, me) => !!me && t.assignee === me },
  { id: "unassigned", label: "Unassigned", match: (t) => !t.assignee },
  { id: "group", label: "Group tasks", match: (t) => !!t.candidateGroups },
];

// formRefusalMessage is what the Tasks app says when a form refuses to submit: the
// fields to go back to, named the way the form labels them. formviewer.js works out
// which fields those are and how many did not fit; this puts the console's own words
// around them (ADR-0267).
function formRefusalMessage(form, errors) {
  const { shown, rest } = formRefusalNames(form, errors);
  let msg = tr("form.invalidFields", { fields: shown.join(", ") });
  if (rest > 0) msg += " " + trPlural("form.invalidMore", rest);
  return msg;
}

// wizardHistory remembers, per sitting of a wizard (ADR-0449), the titles of the screens
// this tab has submitted, so a step can show where the person has come from. It is this
// tab's memory and nothing more: a sitting continued in another tab starts its list
// there, which is why a step says "Step n" and never "n of m" — the branches between the
// screens make the total unknowable anyway.
const wizardHistory = {
  key: (scope) => "atlas.wizard." + scope,
  get(scope) {
    try { return JSON.parse(sessionStorage.getItem(this.key(scope)) || "[]"); } catch { return []; }
  },
  add(scope, title) {
    try {
      const list = this.get(scope);
      list.push(title);
      sessionStorage.setItem(this.key(scope), JSON.stringify(list.slice(-20)));
    } catch { /* storage unavailable: the step shows no history */ }
  },
  clear(scope) {
    try { sessionStorage.removeItem(this.key(scope)); } catch { /* storage unavailable */ }
  },
};

// WIZARD_WAIT_DELAYS is how long the Tasks app waits before each look for a sitting's
// next screen when a worker or a timer stands between two (ADR-0449): soon at first,
// then less often, for about two minutes in all.
const WIZARD_WAIT_DELAYS = [1000, 2000, 4000, 8000, 15000, 30000, 60000];

// MFE1: offer both primary work destinations without inventing a mobile router.
// Start is the operator's, or a task user's once something is granted to them
// (ADR-0516); mobile navigation uses the same predicate as the desktop top bar
// (offered), never an authorisation rule of its own.
// On task selection the list pane (and this navigation) hides on narrow screens,
// so following a Start link cannot silently discard an in-progress form draft.
function mobileWorkEntryHTML(active) {
  const tasksCurrent = active === "tasks" ? ' aria-current="page"' : "";
  const startCurrent = active === "start" ? ' aria-current="page"' : "";
  return `<nav class="mfe-entry" aria-label="${esc(tr("mfe.navigation"))}">
    ${offered({ role: "user" })
      ? `<a class="mfe-entry-link${tasksCurrent ? " active" : ""}" href="#/tasks"${tasksCurrent}>${esc(tr("mfe.tasks"))}</a>`
      : ""}
    ${offered({ role: "operator", selfStart: true })
      ? `<a class="mfe-entry-link${startCurrent ? " active" : ""}" href="#/tasks/start"${startCurrent}>${esc(tr("mfe.start"))}</a>`
      : ""}
  </nav>`;
}

async function viewTasks(preselectKey) {
  // With auth on, identity is the signed-in user (server-authoritative); with auth
  // off it stays a typed, display-only identity (ADR-0045).
  const authOn = AUTH.enabled;
  const state = {
    tasks: [],
    // wizardWait is set while the pane waits for a wizard's next screen (ADR-0449,
    // waitForWizard): { scopeKey, gaveUp }. Null otherwise.
    wizardWait: null,
    // filtered holds the page of a saved folder, kept apart from tasks above rather
    // than replacing it: "All tasks" is the unfiltered page, and overwriting it with a
    // folder's three rows would make the list read 3 wherever the operator went next.
    filtered: null,
    folders: [], // the saved folders this identity can see
    folderCounts: {}, // folder id -> open tasks, from the server's single scan
    // The fixed folders' badges as the server counted them, over the whole open-task
    // population. Null until that scan answers, and an em dash on screen while it is
    // null, because a zero is a claim and "not counted yet" is not that claim.
    //
    // Only needed while the page below is capped: an uncapped page *is* the inbox, so
    // counting its rows is counting the population. Capped, it is a newest-first slice,
    // and counting that made each badge the size of the slice — a task assigned to me
    // and sitting past it left "Assigned to me" reading 0
    // (ADR-0365).
    builtinCounts: null,
    countsTruncated: false, // the counting scan hit its budget, so the badges are floors
    countsScanned: 0, // how many open tasks that scan looked at
    // A deep link (…/tasks/t/{jobKey}, e.g. from the Operations live view) lands on
    // the "All tasks" folder so the linked task is always in view, and preselects it.
    // A saved folder is selected as "saved:<id>".
    folder: "all",
    selected: preselectKey != null ? preselectKey : null, // job key of the selected task
    me: authOn ? ((AUTH.user && AUTH.user.username) || "") : (localStorage.getItem("atlas.tasks.me") || ""),
    assignable: [], // enabled users a task can be assigned to, for the picker
    mountedForm: null, // the live form-js viewer instance for the selected task, if any
    mountedLookups: null, // the searches attached to its directory fields, if any
    mountedProc: null, // the read-only process-view handle for the selected task, if mounted
    receipt: null, // mobile-only receipt after a server-confirmed task completion
    detailTab: "form", // which detail tab shows — "form" | "process" (kept across selections)
    query: "", // free-text filter over the visible tasks (name/process/assignee/…)
    sort: localStorage.getItem("atlas.tasks.sort") || "smart", // sort key, see SORTS
    selectMode: false, // multi-select for bulk actions
    picked: new Set(), // job keys ticked for a bulk action
    truncated: false, // the server returned a capped page (more tasks exist)
    nextCursor: null, // job key to pass as ?before= for the next (older) page
    // Which of these rows decide an order, as job key -> {orderId, itemId}.
    //
    // An approval is an ordinary user task and the list does not filter those out,
    // so they were already here — rendered like every other row, saying nothing
    // about the product, the price or the person waiting. This is the inbox
    // learning which of its own rows those are.
    approvals: new Map(),
    // The principals directory as id → name, so a task can be found by the name of
    // the person it is about while it only holds their id (see matchesQuery).
    names: new Map(),
  };

  // SORTS are the orderings the toolbar offers over the visible tasks. "smart" is
  // the default inbox order (taskOrder); the rest are single-key sorts an operator
  // reaches for when triaging a big queue. Age uses the monotonic job key.
  const SORTS = {
    smart: { label: "Smart (due · priority)", cmp: taskOrder },
    due: { label: "Due date", cmp: (a, b) => (a.dueDate || 8.64e15) - (b.dueDate || 8.64e15) || a.key - b.key },
    priority: { label: "Priority", cmp: (a, b) => taskPriority(b) - taskPriority(a) || a.key - b.key },
    name: { label: "Name (A–Z)", cmp: (a, b) => taskTitle(a).localeCompare(taskTitle(b)) || a.key - b.key },
    process: { label: "Process", cmp: (a, b) => (a.processId || "").localeCompare(b.processId || "") || a.key - b.key },
    newest: { label: "Newest first", cmp: (a, b) => b.key - a.key },
    oldest: { label: "Oldest first", cmp: (a, b) => a.key - b.key },
  };

  const identity = authOn
    ? `<div class="tasks-identity"><span>You</span><div class="tasks-me">${esc(state.me) || "—"}</div></div>`
    : `<label class="tasks-identity"><span>You</span>
        <input id="task-me" type="text" placeholder="e.g. editor" value="${esc(state.me)}" spellcheck="false" /></label>`;

  view.innerHTML = `
    <div class="tasks">
      <aside class="tasks-folders">
        ${identity}
        <nav id="task-folder-nav"></nav>
      </aside>
      <section class="tasks-list-pane">
        <div class="mfe-completion" role="status" aria-live="polite" tabindex="-1" hidden></div>
        ${mobileWorkEntryHTML("tasks")}
        <header class="tasks-list-head">
          <h2 id="task-list-title">All tasks</h2>
          <button class="btn ghost small" id="task-select" title="Select multiple tasks to act on them together">Select</button>
          <button class="btn ghost small" id="task-refresh" title="Reload the task list now">Refresh</button>
        </header>
        <div class="tasks-toolbar">
          <span class="tasks-search">
            <svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><circle cx="7" cy="7" r="4.5"/><path d="M11 11l3 3"/></svg>
            <input id="task-q" type="text" placeholder="${esc(tr("tasks.filter"))}" aria-label="Filter tasks" spellcheck="false"/>
          </span>
          <label class="tasks-sort">Sort
            <select id="task-sort">${Object.entries(SORTS).map(([k, s]) => `<option value="${k}"${k === state.sort ? " selected" : ""}>${esc(s.label)}</option>`).join("")}</select>
          </label>
        </div>
        <div class="tasks-rule" id="task-rule" hidden></div>
        <div class="tasks-bulk" id="task-bulk" hidden></div>
        <div class="tasks-trunc" id="task-trunc" hidden></div>
        <ul class="tasks-list" id="task-list"><li class="tasks-empty muted">Loading&hellip;</li></ul>
        <div class="tasks-col-resizer" id="tasks-col-resizer" title="Drag to resize" role="separator" aria-orientation="vertical"></div>
      </section>
      <section class="tasks-detail" id="task-detail"></section>
    </div>`;

  const nav = document.getElementById("task-folder-nav");
  const listEl = document.getElementById("task-list");
  const detailEl = document.getElementById("task-detail");
  const titleEl = document.getElementById("task-list-title");
  // The tasks the signed-in person completed, shown again read-only (ADR-0554). With
  // authentication off nobody is named on a completion, so there is nothing to list.
  const completed = authOn ? createCompletedView({ api, listEl, detailEl, titleEl, me: () => state.me }) : null;
  const inCompleted = () => !!completed && state.folder === "completed";

  // Make the list | detail divider draggable, so the detail (and its form) can be
  // widened or narrowed by resizing the list column. The width persists across
  // sessions. Folders stay fixed; the detail is the flexible remainder (1fr).
  (function wireDetailResize() {
    const grid = view.querySelector(".tasks");
    const listPane = view.querySelector(".tasks-list-pane");
    const rez = document.getElementById("tasks-col-resizer");
    if (!grid || !listPane || !rez) return;
    const MINW = 240, MAXW = 760;
    const foldersW = Math.round((view.querySelector(".tasks-folders") || {}).getBoundingClientRect
      ? view.querySelector(".tasks-folders").getBoundingClientRect().width : 210) || 210;
    const clamp = (w) => Math.min(MAXW, Math.max(MINW, w));
    const saved = parseInt(localStorage.getItem("atlas.tasks.listW"), 10);
    let listW = Number.isFinite(saved) ? clamp(saved) : 360;
    const apply = () => { grid.style.gridTemplateColumns = `${foldersW}px ${listW}px 1fr`; };
    apply();
    const move = (e) => { listW = clamp(Math.round(e.clientX - listPane.getBoundingClientRect().left)); apply(); };
    const up = () => {
      document.removeEventListener("pointermove", move);
      document.removeEventListener("pointerup", up);
      rez.classList.remove("dragging");
      document.body.style.userSelect = "";
      localStorage.setItem("atlas.tasks.listW", String(listW));
    };
    rez.addEventListener("pointerdown", (e) => {
      e.preventDefault();
      rez.classList.add("dragging");
      document.body.style.userSelect = "none";
      document.addEventListener("pointermove", move);
      document.addEventListener("pointerup", up);
    });
  })();

  // visible applies the folder, then the free-text query, then the chosen sort.
  //
  // The query reads what a task is about as well as what it is called: the values
  // of its form's fields (the list asks for them with ?content=1), each id among them also
  // under the name of the person it is, and the product an approval decides. A task
  // "for Patrick Blumer" holds his id, never his name; without the directory the
  // search for the name a person knows would find nothing. Every word of the query
  // has to match somewhere, so "blumer macbook" narrows rather than widens.
  const taskHaystack = (t) => {
    const ap = state.approvals.get(t.key);
    const content = (t.content || []).map((v) => {
      const name = state.names.get(v);
      return name ? v + " " + name : v;
    });
    return [taskTitle(t), t.processId, t.assignee, t.candidateGroups, t.elementId,
      t.assignee && state.names.get(t.assignee), ap && approvalName(ap), openedLabel(t),
      ...content].filter(Boolean).join(" ").toLowerCase();
  };
  const matchesQuery = (t, q) => {
    const hay = taskHaystack(t);
    return q.split(/\s+/).filter(Boolean).every((w) => hay.includes(w));
  };
  const visible = () => {
    const q = state.query.trim().toLowerCase();
    // A saved folder's rows were selected by the server, so the only thing left to
    // apply here is the free-text box and the sort. A built-in folder is still a
    // predicate over the loaded page, exactly as before.
    const items = savedFolder()
      ? (state.filtered || []).filter((t) => !q || matchesQuery(t, q))
      : (() => {
        const f = TASK_FOLDERS.find((x) => x.id === state.folder) || TASK_FOLDERS[0];
        return state.tasks.filter((t) => f.match(t, state.me) && (!q || matchesQuery(t, q)));
      })();
    return items.sort((SORTS[state.sort] || SORTS.smart).cmp);
  };

  // savedFolder is the saved folder currently selected, or null when a built-in
  // one is. The selection carries the id as "saved:<id>" so one field can hold
  // either kind without the two ever colliding on a name.
  function savedFolder() {
    if (!state.folder.startsWith("saved:")) return null;
    const id = state.folder.slice(6);
    return state.folders.find((f) => f.id === id) || null;
  }

  // folderButton draws one sidebar entry. count is a number, or null while the
  // server's answer is still on its way — shown as an em dash rather than a zero,
  // because a zero is a claim and "not counted yet" is not the same claim.
  function folderButton(id, label, count, saved) {
    const active = id === state.folder ? " active" : "";
    const icon = saved
      ? `<svg class="tasks-folder-ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><path d="M1.8 4.2h4.4l1.2 1.5h6.8v6.6a1 1 0 0 1-1 1H2.8a1 1 0 0 1-1-1V4.2z"/></svg>`
      : "";
    return `<button class="tasks-folder${active}" data-folder="${esc(id)}" title="${esc(label)}">
      ${icon}<span class="tasks-folder-label">${esc(label)}</span>
      <span class="tasks-count">${count === null ? "&mdash;" : count}</span>
    </button>`;
  }

  function renderFolders() {
    // Where the badge comes from follows what is loaded. An uncapped page holds every
    // open task, so counting its rows is exact and free; a capped one does not, and the
    // number then has to come from the server's own walk. The predicates live in
    // TASK_FOLDERS because this view filters its rows with them, and the server counts
    // with the same four (taskfolder.BuiltinFolders) so the two readings cannot say
    // different things (ADR-0365).
    const builtinCount = (f) => {
      if (!state.truncated) return state.tasks.filter((t) => f.match(t, state.me)).length;
      return state.builtinCounts && Object.prototype.hasOwnProperty.call(state.builtinCounts, f.id)
        ? state.builtinCounts[f.id]
        : null;
    };
    const builtin = TASK_FOLDERS.map((f) =>
      folderButton(f.id, f.label, builtinCount(f), false)).join("");
    // A folder is "mine" when I may edit it, which is exactly when I own it. One
    // shared with me sits under Geteilt: I work from it, I do not rewrite it.
    const mine = state.folders.filter((f) => f.editable);
    const shared = state.folders.filter((f) => !f.editable);
    const savedGroup = (title, list) => list.length
      ? `<div class="tasks-folder-head">${esc(title)}</div>` +
        list.map((f) => folderButton("saved:" + f.id, f.name,
          Object.prototype.hasOwnProperty.call(state.folderCounts, f.id) ? state.folderCounts[f.id] : null, true)).join("")
      : "";

    nav.innerHTML = builtin +
      (completed ? folderButton("completed", tr("tasks.completed.folder"), "", false) : "") +
      `<div class="tasks-folder-head">${esc(tr("tasks.folders.mine"))}</div>` +
      mine.map((f) => folderButton("saved:" + f.id, f.name,
        Object.prototype.hasOwnProperty.call(state.folderCounts, f.id) ? state.folderCounts[f.id] : null, true)).join("") +
      `<button class="tasks-folder-new" id="task-folder-new">＋ ${esc(tr("tasks.folders.new"))}</button>` +
      savedGroup(tr("tasks.folders.shared"), shared) +
      // A count the scan could not finish is a floor, and the sidebar says so rather
      // than letting a number that happens to be wrong pass for one that is right.
      (state.countsTruncated
        ? `<p class="tasks-folder-note muted">${esc(tr("tasks.folders.countsTruncated", { n: state.countsScanned || 0 }))}</p>`
        : "");

    nav.querySelectorAll(".tasks-folder").forEach((b) => {
      b.addEventListener("click", () => {
        if (b.dataset.folder === state.folder) return;
        if (inCompleted()) completed.hide();
        state.folder = b.dataset.folder;
        state.selected = null;
        state.filtered = null;
        if (inCompleted()) {
          renderFolders();
          syncCompletedChrome();
          renderFolderBar(null);
          renderBulk();
          completed.show({ reload: true, query: state.query });
          return;
        }
        // A saved folder's rows come from the server, so selecting one is a load,
        // not a re-filter of what is already here.
        if (state.folder.startsWith("saved:")) loadFolderPage();
        else renderAll();
      });
    });
    const add = nav.querySelector("#task-folder-new");
    if (add) add.addEventListener("click", () => editFolder(null));
  }

  // editFolder opens the dialog, on an existing folder or on nothing for a new
  // one, and puts the sidebar back in step with whatever came out of it.
  function editFolder(folder) {
    openFolderEditor({
      api, folder, me: state.me, toast,
      onSaved: async (saved) => {
        state.folder = "saved:" + saved.id;
        state.selected = null;
        await loadFolderList();
        await loadFolderPage();
      },
      onDeleted: async () => {
        state.folder = "all";
        state.filtered = null;
        state.selected = null;
        await loadFolderList();
        renderAll();
      },
    });
  }

  const byKey = (k) => state.tasks.find((t) => t.key === k);

  // syncCompletedChrome hides what only the inbox means: selecting several tasks and
  // sorting them mean nothing for completed ones. Inline display rather than [hidden],
  // which a class's own display rule outranks.
  function syncCompletedChrome() {
    const selectEl = document.getElementById("task-select");
    const sortLabel = view.querySelector(".tasks-sort");
    if (selectEl) selectEl.style.display = inCompleted() ? "none" : "";
    if (sortLabel) sortLabel.style.display = inCompleted() ? "none" : "";
  }

  function renderList() {
    syncCompletedChrome();
    if (inCompleted()) { completed.renderList(state.query); return; }
    const items = visible();
    const saved = savedFolder();
    const f = TASK_FOLDERS.find((x) => x.id === state.folder) || TASK_FOLDERS[0];
    titleEl.textContent = saved ? saved.name : f.label;
    renderFolderBar(saved);
    renderBulk();
    if (!items.length) {
      const empty = state.query.trim()
        ? "No tasks match your filter."
        : saved ? tr("tasks.folders.empty") : "No tasks in this folder.";
      listEl.innerHTML = `<li class="tasks-empty muted">${esc(empty)}</li>`;
      return;
    }
    const selMode = state.selectMode;
    listEl.innerHTML = items
      .map((t) => {
        const sel = t.key === state.selected ? " selected" : "";
        const picked = state.picked.has(t.key);
        const who = t.assignee ? esc(t.assignee) : t.candidateGroups ? esc(t.candidateGroups) : "Unassigned";
        const hi = taskPriority(t) >= 70 ? `<span class="prio-dot" title="High priority (${taskPriority(t)})"></span>` : "";
        const d = dueInfo(t);
        const due = d ? `<span class="due-badge${d.overdue ? " overdue" : ""}" title="${esc(d.abs)}">${esc(d.overdue ? "Overdue" : "Due " + d.rel)}</span>` : "";
        const cb = selMode ? `<input type="checkbox" class="tasks-check"${picked ? " checked" : ""} aria-label="Select task"/>` : "";
        // The task's own key, shown on every row. A queue of a dozen "Ersatzgerät
        // beschaffen" rows is otherwise unreadable: they differ in nothing a person
        // can see, so there is no way to tell which one was just completed, or to
        // name one to a colleague. It is the same key the deep link carries.
        //
        // It is what the lane chip used to sit beside, and the row has width for one
        // of the two: an 18-digit key plus two chips left "Ersatzgerät beschaffen"
        // rendering as "Ers…", which defeats both. The lane is on the detail pane
        // with its full path (see renderDetail), where it was already more useful
        // than a truncated leaf name here.
        const id = `<span class="tasks-item-id" title="Job-Key ${t.key}">#${t.key}</span>`;
        // When the task was opened, on the row, so a queue can be read by age without
        // opening each task. Absent for a task the server has no time for.
        const opened = t.createdAt
          ? `<span class="tasks-item-opened" title="${esc(tr("tasks.opened") + " " + fmtDateTime(t.createdAt))}">${esc(openedLabel(t))}</span>`
          : "";
        // A row that decides an order says so, and says where it is decided.
        //
        // It linked nowhere and was labelled nothing: the same decision also sat
        // behind a menu entry of its own, and neither place said it was the same
        // thing. The link names the **order line** rather than this task, because
        // that is what the approvals page takes and it takes it for a reason of its
        // own — a task key does not exist until the task activates, while the order
        // and the product do, and they survive a reassignment that changes the key.
        // Marked as what it is, and no longer a link: the decision is in this screen,
        // and a chip that opened a second surface to take it was the drift this
        // change removed.
        const ap = state.approvals.get(t.key);
        const approval = ap
          ? `<span class="chip approval" title="This task decides an order line">Approval</span>`
          : "";
        // And what it decides, on the row itself. Every approval task in an inbox is
        // called "Genehmigen", so the rows were distinguishable only by their job key:
        // a queue of fourteen identical lines, each of which had to be opened to learn
        // which product and whose order it was.
        const apprLine = ap
          ? `<span class="tasks-item-appr">${esc(approvalName(ap))}${ap.price ? ` · ${esc(ap.price)}` : ""}</span>`
          : "";
        return `<li class="tasks-item${sel}${picked ? " picked" : ""}" data-key="${t.key}">
          ${cb}
          <div class="tasks-item-body">
            <div class="tasks-item-top">
              <span class="tasks-item-title">${hi}${esc(taskTitle(t))}</span>
              ${approval}
              <span class="chip" title="${esc(t.processId || "")}">${esc(t.processId || "")}</span>
            </div>
            <div class="tasks-item-sub muted">
              <span class="tasks-item-meta">${id}${opened}<span>${who}</span>${apprLine}</span>${due}
            </div>
          </div>
        </li>`;
      })
      .join("");
    listEl.querySelectorAll(".tasks-item").forEach((li) => {
      li.addEventListener("click", () => {
        const key = Number(li.dataset.key);
        if (state.selectMode) { togglePick(key, li); return; }
        state.selected = key;
        state.wizardWait = null; // picking a task ends a wait for a wizard's next screen
        renderList();
        renderDetail();
      });
    });
  }

  // togglePick flips one task's bulk selection. It updates just that row (and the
  // bulk bar) rather than rebuilding the whole list, so ticking through a long
  // queue stays snappy.
  function togglePick(key, li) {
    if (state.picked.has(key)) state.picked.delete(key); else state.picked.add(key);
    const on = state.picked.has(key);
    if (li) {
      li.classList.toggle("picked", on);
      const cb = li.querySelector(".tasks-check");
      if (cb) cb.checked = on;
    }
    renderBulk();
  }

  // renderBulk draws the bulk-action bar while in select mode: a count, "all
  // visible", and the actions (claim / unclaim / assign / complete). Hidden
  // otherwise. Rebuilt on each pick, which is cheap (a handful of controls).
  function renderBulk() {
    const bulkEl = document.getElementById("task-bulk");
    if (!bulkEl) return;
    if (!state.selectMode) { bulkEl.hidden = true; bulkEl.innerHTML = ""; return; }
    const vis = visible();
    const n = state.picked.size;
    const allVisPicked = vis.length > 0 && vis.every((t) => state.picked.has(t.key));
    const assignOpts = state.assignable
      .map((u) => `<option value="${esc(u.username)}">${esc(u.displayName || u.username)}</option>`).join("");
    bulkEl.hidden = false;
    bulkEl.innerHTML = `
      <label class="tasks-bulk-all"><input type="checkbox" id="bulk-all"${allVisPicked ? " checked" : ""}/> All visible</label>
      <span class="tasks-bulk-count">${n} selected</span>
      <span class="tasks-bulk-actions">
        <button class="btn small" id="bulk-claim"${n ? "" : " disabled"} title="Claim the selected tasks">Claim</button>
        <button class="btn small" id="bulk-unclaim"${n ? "" : " disabled"} title="Release the selected tasks">Unclaim</button>
        ${state.assignable.length ? `<select class="tasks-assign" id="bulk-assign"${n ? "" : " disabled"}><option value="">Assign to&hellip;</option>${assignOpts}</select>` : ""}
        <button class="btn small" id="bulk-complete"${n ? "" : " disabled"} title="Complete the selected tasks">Complete</button>
        <button class="btn ghost small" id="bulk-clear"${n ? "" : " disabled"} title="Clear the current selection">Clear</button>
      </span>`;
    bulkEl.querySelector("#bulk-all").addEventListener("change", (e) => {
      if (e.target.checked) vis.forEach((t) => state.picked.add(t.key));
      else vis.forEach((t) => state.picked.delete(t.key));
      renderList();
    });
    bulkEl.querySelector("#bulk-claim").addEventListener("click", () => bulkAction("claim"));
    bulkEl.querySelector("#bulk-unclaim").addEventListener("click", () => bulkAction("unclaim"));
    bulkEl.querySelector("#bulk-complete").addEventListener("click", bulkComplete);
    bulkEl.querySelector("#bulk-clear").addEventListener("click", () => { state.picked.clear(); renderList(); });
    const asg = bulkEl.querySelector("#bulk-assign");
    if (asg) asg.addEventListener("change", (e) => { if (e.target.value) bulkAction("assign", e.target.value); });
  }

  // bulkAction claims / unclaims / assigns every picked task. The per-task calls run
  // in parallel (the engine serializes writes) and it reports how many succeeded.
  async function bulkAction(kind, assignee) {
    const keys = [...state.picked];
    if (!keys.length) return;
    if (kind === "claim" && !authOn && !state.me) { toast("Set your identity (top left) to claim", "err"); return; }
    const call = (k) => {
      if (kind === "unclaim") return api("POST", `/api/v1/tasks/${k}/unclaim`);
      if (kind === "assign") return api("POST", `/api/v1/tasks/${k}/claim`, { assignee });
      return api("POST", `/api/v1/tasks/${k}/claim`, authOn ? undefined : { assignee: state.me });
    };
    const verb = kind === "unclaim" ? "Unclaimed" : kind === "assign" ? `Assigned to ${assignee}` : "Claimed";
    const results = await Promise.allSettled(keys.map(call));
    const ok = results.filter((r) => r.status === "fulfilled").length;
    const fail = results.length - ok;
    toast(`${verb}: ${ok} done${fail ? `, ${fail} failed` : ""}`, fail ? "err" : "ok");
    state.picked.clear();
    await load();
  }

  // bulkComplete completes the picked tasks that have no form (a form needs its
  // own data, so those are skipped with a note). Confirms first, since completing
  // is irreversible.
  async function bulkComplete() {
    const tasks = [...state.picked].map(byKey).filter(Boolean);
    const formless = tasks.filter((t) => !t.formId);
    const withForm = tasks.length - formless.length;
    if (!formless.length) {
      toast(withForm ? "Selected tasks all have a form — complete those individually." : "Nothing to complete.", "err");
      return;
    }
    const skip = withForm ? ` (${withForm} with a form will be skipped)` : "";
    if (!confirm(`Complete ${formless.length} task${formless.length === 1 ? "" : "s"}?${skip}`)) return;
    const results = await Promise.allSettled(formless.map((t) => api("POST", `/api/v1/tasks/${t.key}/complete`)));
    const ok = results.filter((r) => r.status === "fulfilled").length;
    const fail = results.length - ok;
    toast(`Completed ${ok}${fail ? `, ${fail} failed` : ""}${withForm ? `, skipped ${withForm} with forms` : ""}`, fail ? "err" : "ok");
    state.picked.clear();
    await load();
  }

  // wizardBlock marks a step of a wizard (ADR-0449) with its number in this tab's walk
  // through the sitting and the screens before it; a task in no wizard has none.
  function wizardBlock(t) {
    if (!t.wizardScopeKey) return "";
    const past = wizardHistory.get(t.wizardScopeKey);
    const before = past.length ? `<p class="muted">Before: ${past.map((x) => esc(x)).join(" &rarr; ")}</p>` : "";
    return `<div class="tasks-wizard"><h2>Step ${past.length + 1} of a multi-step form</h2>${before}</div>`;
  }

  // completeCurrent completes the selected task, then lands on the task that slides
  // into its place (auto-advance), so an operator can clear a queue without
  // reaching for the mouse between tasks. Bound to the button and Ctrl/⌘+Enter.
  async function completeCurrent() {
    // Ctrl/⌘+Enter invokes this handler independently of the button's disabled
    // state. A still-pending completion must not send a duplicate command.
    if (document.getElementById("task-complete")?.disabled) return;
    const t = state.tasks.find((x) => x.key === state.selected);
    if (!t) return;
    if (decidedHere(t)) {
      // The same act by keyboard, and the same reason it has no button: completing an
      // approval with no variables is a rejection with no reason, written as if
      // somebody had meant it.
      toast("Use Approve or Reject above: this approval decides an order line", "err");
      return;
    }
    let payload;
    if (state.mountedForm) {
      const { data, errors } = state.mountedForm.submit();
      if (errors && Object.keys(errors).length > 0) { refuseIncompleteForm(errors, t); return; }
      // A file field (form-js filepicker) holds the picked File client-side, not its
      // bytes, so completing the task has to do something with it. There are two
      // answers and the task's own variables choose between them.
      // The first file picked, in any field: a read-only field that only offers a
      // document for download comes first in a correction form and holds none.
      const picked = [...document.querySelectorAll("#task-form input[type=file]")]
        .map((input) => (input.files && input.files.length ? input.files[0] : null))
        .find(Boolean) || null;
      // logoKatalog names the catalogue a picked image is the brand mark of. Where
      // it is set, the image goes straight to that catalogue's logo endpoint and
      // never becomes a process variable.
      //
      // # Why not carry the bytes through the process
      //
      // Because engine/budget.go says what that costs, in the comment on
      // DefaultMaxVariable: past a megabyte "it is a document, and a document in a
      // token's scope is rewritten into the log on every touch". A logo is capped at
      // half a megabyte, which is about 683 KB once base64 has grown it — under the
      // ceiling and rewritten into the write-ahead log at every step the process
      // takes afterwards, for ever. ADR-0316 already refused to put these same bytes
      // in the catalogue *record* for a weaker version of the same reason.
      //
      // # Why this is not a side channel
      //
      // It is the endpoint the Console's own catalogue screen uses, called by the
      // same browser with the same credentials, and it applies its own rules: PNG or
      // SVG, half a megabyte, and an administrator. The task that carries this field
      // is assigned to administrators for exactly that reason, so nothing here grants
      // anybody anything they did not already have.
      //
      // # Why the model names a catalogue and not a URL
      //
      // A URL would let a model make whoever completes a task issue any request it
      // liked, as them. A catalogue id can only ever mean "put this logo on that
      // catalogue", and the endpoint still decides whether they may.
      const logoKatalog = (state.formVars || {}).logoKatalog;
      if (picked && logoKatalog) {
        try {
          await apiBytes("PUT", "/api/v1/catalogs/" + encodeURIComponent(logoKatalog) + "/logo", picked);
        } catch (err) {
          // Before the completion and not after: a task that finished while its logo
          // did not is a process that believes the catalogue is branded. Stopping
          // here leaves the task where it is, with the file still picked.
          toast("Logo konnte nicht hochgeladen werden: " + err.message, "err");
          return;
        }
      } else if (picked) {
        // Every other file becomes a document (ADR-0543):
        // it is uploaded to the document store first, and the task is completed with the
        // reference under the field's own key. The file itself never enters a variable —
        // it used to be read as text into `csvText`, whatever the field was called, and
        // every step afterwards rewrote it into the log. The CSV upload form names its
        // field `csvText`, so the reference lands where the CSV import reads it.
        //
        // Before the completion and not after, as for the logo: a task completed while
        // its file did not arrive is a process that believes it has one.
        const keys = fileFieldKeys(state.mountedSchema);
        const inputs = [...document.querySelectorAll("#task-form input[type=file]")];
        try {
          for (let i = 0; i < inputs.length; i++) {
            const file = inputs[i].files && inputs[i].files[0];
            const key = keys[i];
            if (!file || !key) continue;
            data[key] = await apiBytes("POST", "/api/v1/documents?name=" + encodeURIComponent(file.name || "document"), file);
          }
        } catch (err) {
          toast(tr("tasks.complete.uploadFailed", { error: err.message }), "err");
          return;
        }
      }
      // A field that only offered a document hands it back as null; completing with
      // that would clear the variable the document is in. A field given a new file
      // keeps the new reference.
      for (const key of Object.keys(state.formDocs || {})) {
        if (data[key] == null) delete data[key];
      }
      payload = { variables: data };
      // The revision of the form the person answered through, so the task is shown
      // again in this form even after it changes (ADR-0554).
      if (state.mountedRevision) payload.formRevision = state.mountedRevision;
    }
    const btn = document.getElementById("task-complete");
    if (btn) btn.disabled = true;
    const idx = visible().findIndex((x) => x.key === t.key); // the slot to land back on
    try {
      const res = await api("POST", "/api/v1/tasks/" + t.key + "/complete", payload);
      toast("Task completed");
      // Reload through load(), not a bare GET: the page is capped, and its truncation
      // flag and cursor ride the response *headers*. Re-reading only the body left both
      // at what the first load saw — so "Load older" kept paging from a cursor that had
      // moved, and the "more exist" banner stayed up after the queue had drained below
      // the cap. Clearing the selection first is what makes it one request: the task
      // just completed is gone, and load() would otherwise go fetch it by key to find
      // that out. The slot it occupied is re-selected below.
      state.selected = null;
      await load();
      // A step of a wizard lands on the sitting's next screen rather than on the next
      // slot of the queue (ADR-0449).
      if (res && res.wizard && followWizard(res.wizard, t)) {
        renderAll();
        return;
      }
      if (window.matchMedia("(max-width: 860px)").matches) {
        // On a phone auto-advancing to the next detail would hide the confirmation
        // behind the selected pane. Return to the inbox instead: the server has
        // acknowledged completion and the person can now choose the next task.
        // This is an in-memory receipt, not a replacement event or a claim about
        // an unconfirmed offline action.
        state.receipt = { name: taskTitle(t) };
        renderAll();
        document.querySelector(".mfe-completion")?.focus();
        return;
      }
      const after = visible();
      state.selected = after.length ? after[Math.min(Math.max(idx, 0), after.length - 1)].key : null;
      renderAll();
    } catch (err) {
      toast("Complete failed: " + err.message, "err");
      if (btn) btn.disabled = false;
    }
  }

  // refuseIncompleteForm answers a submit the form itself rejected. form-js has
  // already marked the offending fields; the two things it cannot do are what this
  // adds.
  //
  // The first is where. The form stays mounted while the Process tab is showing —
  // that is deliberate, it is how Complete has its data either way — so pressing
  // Complete from there used to answer "please fix the highlighted fields" about
  // fields on the pane the person was not looking at. Nothing was highlighted on
  // their screen. So the refusal brings the form forward before it complains about
  // it.
  //
  // The second is which — see formRefusalMessage, which the Start view shares.
  function refuseIncompleteForm(errors, t) {
    showDetailTab("form", t);
    toast(formRefusalMessage(state.mountedForm, errors), "err");
    scrollToFirstInvalidField("task-form");
  }

  // followWizard carries the person on through a wizard (ADR-0449). It records the
  // screen just submitted, and selects the sitting's next screen when the server has
  // claimed one for them, or holds the pane while the sitting waits on a worker or a
  // timer. It reports whether it chose the selection; when it did not, the queue's
  // auto-advance does.
  function followWizard(wz, done) {
    wizardHistory.add(wz.scopeKey, taskTitle(done));
    switch (wz.state) {
      case "step":
        if (!wz.task) return false;
        if (!state.tasks.some((x) => x.key === wz.task.key)) state.tasks.push(wz.task);
        state.selected = wz.task.key;
        return true;
      case "pending":
        waitForWizard(wz);
        return true;
      case "handedOver":
        wizardHistory.clear(wz.scopeKey);
        toast("The next step of this form is with somebody else");
        return false;
      case "done":
        wizardHistory.clear(wz.scopeKey);
        toast("All steps of this form are done");
        return false;
      default:
        return false;
    }
  }

  // waitForWizard holds the pane on a sitting that has nothing open, and looks again,
  // less often each time (WIZARD_WAIT_DELAYS), for its next screen among the tasks this
  // person may see. A screen nobody holds is claimed for them, as the server does when
  // it can answer at once. It stops when the person picks another task or leaves the
  // view, and after the last delay it says where the screen will turn up instead.
  function waitForWizard(wz) {
    const gen = navGen;
    const wait = { scopeKey: wz.scopeKey, gaveUp: false };
    state.wizardWait = wait;
    state.selected = null;
    let attempt = 0;
    const tick = async () => {
      if (superseded(gen) || state.wizardWait !== wait) return;
      let page = null;
      try { page = await api("GET", "/api/v1/tasks?processInstance=" + wz.processInstanceKey); } catch { /* look again */ }
      if (superseded(gen) || state.wizardWait !== wait) return;
      const next = ((page && page.items) || []).find((x) => x.wizardScopeKey === wz.scopeKey);
      if (next) {
        if (!next.assignee && authOn) {
          try {
            await api("POST", "/api/v1/tasks/" + next.key + "/claim");
            next.assignee = state.me;
          } catch { /* taken meanwhile: it opens as whoever holds it now */ }
          if (superseded(gen) || state.wizardWait !== wait) return;
        }
        state.wizardWait = null;
        if (!state.tasks.some((x) => x.key === next.key)) state.tasks.push(next);
        state.selected = next.key;
        renderAll();
        return;
      }
      if (attempt >= WIZARD_WAIT_DELAYS.length) {
        wait.gaveUp = true;
        renderDetail();
        return;
      }
      setTimeout(tick, WIZARD_WAIT_DELAYS[attempt++]);
    };
    setTimeout(tick, WIZARD_WAIT_DELAYS[attempt++]);
  }

  // destroyForm tears down the live form-js instance (if any) before the detail
  // pane is re-rendered or the selection changes, so no viewer leaks.
  function destroyForm() {
    // The directory fields' searches first: they hold requests and listeners on the
    // form being torn down (ADR-0473).
    if (state.mountedLookups) {
      try { state.mountedLookups.destroy(); } catch { /* already gone */ }
      state.mountedLookups = null;
    }
    if (state.mountedForm) {
      try { state.mountedForm.destroy(); } catch { /* already gone */ }
      state.mountedForm = null;
    }
    state.mountedRevision = "";
    // And the variables it was filled from, so the two have one lifetime. This is
    // hygiene rather than a fix: nothing reads them without a mounted form, and a
    // mount always sets them, so a stale value cannot currently be reached. Kept
    // because the day they are read from somewhere else is the day that stops
    // being true, and the failure then is somebody's logo on another catalogue.
    state.formVars = null;
    state.formDocs = null;
  }

  // withPeopleNamed hands a form the people of an approval by name, beside their
  // ids, for display: the shipped approval form's heading says for whom, and an id
  // there is a key the approver would have to look up. The names are not form
  // fields, so completing the form never writes them into the process — the order
  // and the process keep ids (ADR-0314).
  //
  // A task that is not an approval — a provisioning step — carries the same two ids
  // and was shown them raw. For those the names come from the principals directory
  // (`names`, id → display name), so a form can say for whom without the process
  // ever holding a name.
  function withPeopleNamed(data, approval, names) {
    const out = { ...data };
    if (approval && approval.recipientName && out.recipientName == null) out.recipientName = approval.recipientName;
    if (approval && approval.ordererName && out.ordererName == null) out.ordererName = approval.ordererName;
    if (names) {
      if (out.recipientName == null && typeof out.recipient === "string" && names.has(out.recipient)) {
        out.recipientName = names.get(out.recipient);
      }
      if (out.ordererName == null && typeof out.orderer === "string" && names.has(out.orderer)) {
        out.ordererName = names.get(out.orderer);
      }
    }
    return out;
  }

  // peopleNames is the principals directory as id → display name, read once and
  // shared by every form this page mounts. Any signed-in caller may read it
  // (ADR-0073). A failed read answers with no names — the form then shows the ids
  // it always showed — and is retried on the next mount rather than remembered.
  let peopleNamesLoad = null;
  function peopleNames() {
    if (!peopleNamesLoad) {
      peopleNamesLoad = api("GET", "/api/v1/principals")
        .then((dir) => new Map((dir || []).map((p) => [p.id, p.name || p.id])))
        .catch(() => { peopleNamesLoad = null; return new Map(); });
    }
    return peopleNamesLoad;
  }

  // mountForm loads the vendored form-js viewer, the task's bound form schema,
  // and the instance's current variables, then renders the form prefilled — a
  // field whose key matches a variable shows its value (ADR-0028). Guards against
  // the selection changing while the (async) load is in flight.
  async function mountForm(t) {
    const host = document.getElementById("task-form");
    if (!host) return;
    try {
      const [{ Form }, def, data, names] = await Promise.all([
        loadFormViewer(),
        api("GET", "/api/v1/forms/" + encodeURIComponent(t.formId)),
        // Prefill from the task's own element-instance scope — where its input-mapped
        // fields live — so a task nested in a subprocess or multi-instance body fills
        // from its own fields, not just the process root (ADR-0084). Falls back to the
        // process instance when a task carries no element-instance key. A failed read
        // just yields a blank form rather than blocking the task.
        api("GET", "/api/v1/instances/" + (t.elementInstanceKey || t.processInstanceKey) + "/variables").catch(() => ({})),
        peopleNames(),
      ]);
      if (state.selected !== t.key) return; // selection moved on; drop this mount
      host.innerHTML = "";
      // A directory field searches its remote data source through this task: the
      // server checks that this person may work on it and reads which Worker and which
      // properties from the stored form (ADR-0473). The form's selects mount the search
      // themselves; a directory field saved as a textfield has it attached below. A form
      // without one asks nothing.
      const lookups = { transport: taskTransport(t.key), data: data || {} };
      // atlasLocale: the e-mail view speaks the language the Tasks app does
      // (ADR-0489).
      const form = new Form({ container: host, atlasRemote: remoteAdapter(lookups), atlasDecisions: decisionOptions({ formId: t.formId }), atlasLocale: trLocale(), atlasNumberMarks: numberMarks() });
      // A file field whose variable already names a document offers that document
      // (ADR-0548, S2): the failures of a check to download, correct and upload again.
      // form-js knows a picked File, not a reference, so the reference stays out of the
      // data it is given and is drawn as a download link beside the field instead.
      const docs = takeFormDocuments(def.schema, data);
      await form.importSchema(def.schema, withPeopleNamed(data || {}, state.approvals.get(t.key), names));
      offerFormDocuments(host, def.schema, docs);
      state.formDocs = docs;
      if (state.selected !== t.key) { try { form.destroy(); } catch { /* noop */ } return; }
      state.mountedForm = form;
      state.mountedSchema = def.schema;
      state.mountedRevision = def.revision || "";
      state.mountedLookups = attachRemoteSelects(form, host, lookups);
      // The variables the form was filled from, kept beside it. Completing the task
      // needs one the form does not render — which catalogue a picked logo belongs
      // to — and reading it back off the submitted data would only find the fields
      // somebody can see and edit.
      state.formVars = data || {};
    } catch (err) {
      host.innerHTML = `<p class="muted err">Failed to load form: ${esc(err.message)}</p>`;
    }
  }

  // destroyProc tears down the read-only process viewer before the detail pane is
  // re-rendered or the selection changes, so no bpmn-js viewer leaks.
  function destroyProc() {
    if (state.mountedProc) {
      try { state.mountedProc.destroy(); } catch { /* already gone */ }
      state.mountedProc = null;
    }
  }

  // mountProc lazily loads the read-only process view — the BPMN diagram of the
  // task's instance with its progress overlaid — into the expanded panel. Guards
  // against the selection changing while the (async) import/mount is in flight.
  async function mountProc(t) {
    const host = document.getElementById("tp-canvas");
    if (!host) return;
    destroyProc();
    try {
      const mod = await import("./editor.js");
      if (state.selected !== t.key || !document.getElementById("tp-canvas")) return;
      state.mountedProc = await mod.mountTaskProcess(host, {
        api, instanceKey: t.processInstanceKey, activeElementId: t.elementId,
        // Drilling into a call activity descends into the child instance in place
        // (ADR-0246). The variables below the diagram
        // follow it, so the tab keeps
        // reading as one thing: this is the process, and this is what it carries.
        onInstance: (key) => renderProcVars(t, key),
      });
    } catch (err) {
      host.innerHTML = `<p class="muted err" style="padding:16px">Could not load the process view: ${esc(err.message)}</p>`;
    }
    renderProcVars(t); // the instance's current variables, beneath the diagram
  }

  // renderProcVars fills the Process tab's Variables list with the instance's
  // current process variables, so the assignee sees the data the process carries,
  // not just where the token is. Guards against the selection moving on mid-fetch.
  //
  // `key` is which instance's variables to show: the task's own by default, and the
  // child's once the diagram above has been drilled into (ADR-0245) — a called
  // process is a separate instance with separate variables, and showing the caller's
  // beside the child's diagram would quietly answer the wrong question.
  async function renderProcVars(t, key = t.processInstanceKey) {
    if (!document.getElementById("tp-vars-body")) return;
    let vars;
    try {
      vars = await api("GET", "/api/v1/instances/" + key + "/variables");
    } catch (err) {
      const b = document.getElementById("tp-vars-body");
      if (b && state.selected === t.key) b.innerHTML = `<p class="muted err">Could not load variables: ${esc(err.message)}</p>`;
      return;
    }
    if (state.selected !== t.key) return;
    const b = document.getElementById("tp-vars-body");
    if (!b) return;
    const entries = vars && typeof vars === "object" ? Object.entries(vars) : [];
    if (!entries.length) { b.innerHTML = `<p class="muted">No variables set yet.</p>`; return; }
    const fmt = (v) => (v === null || v === undefined ? "null" : typeof v === "object" ? JSON.stringify(v) : String(v));
    b.innerHTML = `<table class="tp-vars-table"><tbody>${entries
      .sort((a, c) => a[0].localeCompare(c[0]))
      .map(([k, v]) => `<tr><td class="tp-var-k">${esc(k)}</td><td class="tp-var-v"><code>${esc(fmt(v))}</code></td></tr>`)
      .join("")}</tbody></table>`;
  }

  // --- An approval, decided here ---------------------------------------------
  //
  // An approval is an ordinary user task and the inbox never filtered those out, so
  // the rows were already here — saying nothing about the product, the price or the
  // person waiting, and decided by opening a second surface in another tab. This is
  // the inbox reading its own rows (#1029).
  //
  // The separate page stays: it is what an approval notification links to, and
  // somebody arriving from a mail has no inbox to arrive in.

  // APPROVAL_FORM is the form the three approval models Atlas ships all carry. It is
  // what makes the two buttons below answerable: `genehmigt` and `begruendung` are
  // that form's contract, not a general one. An installation binds a product to its
  // own model by name (order.Line.ApprovalProcess), and that model's form may be
  // asking for something else entirely — so it keeps its form and this block says
  // only what is being decided.
  const APPROVAL_FORM = "genehmigung";

  // openLinkedApproval selects the approval a notification's link names.
  //
  // The mail names the **order line** and not the task, and deliberately: a task key
  // does not exist until the task activates, while the order and the product do, and
  // they survive a reassignment that changes the key. So the line is resolved against
  // the approvals this person holds — by position first, then by product, which is
  // what every link sent before a product could be ordered twice carries.
  //
  // Once. A link is an arrival, not a filter: re-selecting it after every reload
  // would drag the person back to it each time they decided something else.
  let linkOpened = false;
  function openLinkedApproval() {
    if (linkOpened) return;
    linkOpened = true;
    const q = new URLSearchParams((location.hash.split("?")[1] || ""));
    const order = q.get("order");
    const item = q.get("item");
    if (!order || !item) return;
    for (const [key, a] of state.approvals) {
      if (a.orderId === order && (a.positionId === item || a.itemId === item)) {
        state.selected = key;
        return;
      }
    }
    // Not held. The ordinary reason is that somebody else decided it, or that it was
    // withdrawn — so the inbox opens anyway and says why the approval that was linked
    // is not in front of them. A blank screen would read as the link being broken.
    toast("That approval is not in your inbox: it may already be decided", "err");
  }

  // decidedHere reports whether this task is an approval this screen answers itself.
  //
  // It is the shipped model and nothing else: `genehmigt` and `begruendung` are that
  // form's contract. Where it holds, the block below is the *only* way to answer in
  // this screen — the generic Complete button and the form's own checkbox answer the
  // same question by accident, and a task completed with no variables reads as
  // `genehmigt = null`, which is not true, which is a rejection with no reason.
  const decidedHere = (t) => !!t && state.approvals.has(t.key) && t.formId === APPROVAL_FORM;

  // inLanguage is the entry one language selects out of a map keyed by language
  // tags — **by the language and not by the whole tag**.
  //
  // A catalogue declares the tags its texts are keyed by, and `de-DE`, `fr-CH` and
  // `pt-BR` are as correct as `de`, `fr` and `pt`. A reader's language is a
  // language: `navigator.language` narrowed to its first subtag, because that is
  // what the two lists below are written in. Matching whole tags, a catalogue kept
  // in de-DE and fr-FR answers every lookup with nothing and the row falls through
  // to whichever text the release happened to list first — the product named in a
  // language the approver did not ask for, with nothing saying so.
  //
  // The same correction the shop carries (ADR-0413, as amended). It is here
  // separately because this is a second surface reading the same maps, and the
  // first fix did not reach it.
  function inLanguage(texts, base) {
    if (texts[base]) return texts[base];
    for (const tag of Object.keys(texts)) {
      if (texts[tag] && String(tag).toLowerCase().split("-")[0] === base) return texts[tag];
    }
    return "";
  }

  // readerLanguages is what this reader has a chance with, best first: their own,
  // then the two the Console itself is written in.
  const readerLanguages = () => [(navigator.language || "en").slice(0, 2), "en", "de"];

  // approvalName is the product as the catalogue wrote it, in a language this reader
  // has a chance with, falling back to the id. The Console is English and a catalogue
  // need not be, so "the first text there is" beats showing an id.
  function approvalName(a) {
    const texts = a.texts || {};
    for (const base of readerLanguages()) {
      const said = inLanguage(texts, base);
      if (said) return said;
    }
    const first = Object.values(texts).find((v) => v);
    return first || a.itemId || "—";
  }

  // approvalCatalogue is the catalogue the order came from, in a language this reader
  // has a chance with. Empty where the release's catalogue is gone, which is the one
  // case the row is simply left out.
  function approvalCatalogue(a) {
    const texts = a.catalogTexts || {};
    for (const base of readerLanguages()) {
      const said = inLanguage(texts, base);
      if (said) return said;
    }
    return Object.values(texts).find((v) => v) || "";
  }

  // approvalSiblings are the other approvals of the same order this person holds.
  // One decision with one reason covers them, which is what /approvals/decide is for
  // — and it refuses keys from more than one order, because one reason cannot cover
  // two requests.
  function approvalSiblings(key, orderId) {
    const out = [];
    for (const [k, a] of state.approvals) {
      if (k !== key && a.orderId && a.orderId === orderId) out.push(k);
    }
    return out;
  }

  // approvalBlock is what the approver reads before deciding, and the decision.
  function approvalBlock(t) {
    const a = state.approvals.get(t.key);
    if (!a) return "";
    const row = (label, val) => val
      ? `<div class="tasks-field"><span class="tasks-field-label muted">${label}</span><span>${val}</span></div>`
      : "";
    const others = approvalSiblings(t.key, a.orderId);
    const decides = decidedHere(t)
      ? `<div class="appr-decide">
          <label class="appr-reason-label" for="appr-reason">Reason
            <span class="muted">— required for a rejection, and read by the person who ordered</span></label>
          <textarea id="appr-reason" rows="2" placeholder="Why this is refused"></textarea>
          ${others.length ? `<label class="appr-together" for="appr-together">
            <input type="checkbox" id="appr-together">
            Decide the ${others.length} other position${others.length === 1 ? "" : "s"} of this order with it
          </label>` : ""}
          <div class="appr-buttons">
            <button class="btn" id="appr-approve" title="Approve this order line">Approve</button>
            <button class="btn neutral" id="appr-reject" title="Refuse this order line">Reject</button>
          </div>
        </div>`
      : `<p class="muted">This approval runs on a model of its own, so what completing
          it means belongs to its form below rather than to two buttons here.</p>`;
    return `<div class="tasks-approval">
      <h2>Approval</h2>
      <div class="tasks-fields">
        ${row("Product", `${esc(approvalName(a))} <span class="chip">${esc(a.itemId)}</span>`)}
        ${row("Variant", a.variantId ? esc(a.variantId) : "")}
        ${row("Cost", a.price ? esc(a.price) : "")}
        ${row("For", esc(a.recipientName || a.recipient))}
        ${row("Ordered by", esc(a.ordererName || a.orderer))}
        ${row("Order", `<span class="chip">${esc(a.orderId)}</span>`)}
        ${row("Catalogue", esc(approvalCatalogue(a)))}
        ${(a.answers || []).map((x) => row(esc(x.label || x.key), esc(x.value))).join("")}
        ${a.amended ? row("Order form", `<span class="muted">corrected after the order was placed</span>`) : ""}
      </div>
      ${decides}
    </div>`;
  }

  // decideApproval sends the decision, for this line or for the order's lines
  // together.
  //
  // A rejection with no reason is refused here and not sent. The server takes one
  // either way — a reason is not a field it can require without breaking every model
  // that completes an approval by other means — and an order line refused with no
  // word to the person waiting is the one outcome this screen must not produce
  // quietly.
  async function decideApproval(t, approved) {
    const a = state.approvals.get(t.key);
    if (!a) return;
    const reason = (document.getElementById("appr-reason") || {}).value || "";
    if (!approved && !reason.trim()) {
      toast("A rejection needs a reason: it is what the person who ordered is told", "err");
      return;
    }
    const together = (document.getElementById("appr-together") || {}).checked;
    const batch = together ? [t.key, ...approvalSiblings(t.key, a.orderId)] : [t.key];
    for (const id of ["appr-approve", "appr-reject"]) {
      const b = document.getElementById(id);
      if (b) b.disabled = true;
    }
    try {
      if (batch.length > 1) {
        // Each is still its own process instance, so the server completes each as its
        // own task and answers per line. A partial result is said rather than rounded
        // off: a completion that went through has already handed its answer to its
        // process.
        const res = await api("POST", "/api/v1/approvals/decide",
          { approved, reason: reason.trim(), taskKeys: batch });
        const skipped = (res && res.skipped) || [];
        toast(skipped.length
          ? `Decided ${batch.length - skipped.length} of ${batch.length}; ${skipped.length} could not be`
          : `Decided ${batch.length} positions`, skipped.length ? "err" : undefined);
      } else {
        await api("POST", "/api/v1/tasks/" + t.key + "/complete",
          { variables: { genehmigt: approved, begruendung: reason.trim() } });
        toast(approved ? "Approved" : "Rejected");
      }
      state.selected = null;
      await load();
    } catch (err) {
      toast("Decision failed: " + err.message, "err");
      for (const id of ["appr-approve", "appr-reject"]) {
        const b = document.getElementById(id);
        if (b) b.disabled = false;
      }
    }
  }

  function renderDetail() {
    destroyForm();
    destroyProc();
    if (inCompleted()) { completed.renderDetail(); return; }
    const t = state.tasks.find((x) => x.key === state.selected);
    // A narrow screen shows the list or the task, not both side by side
    // (ADR-0417); the grid says which.
    const grid = detailEl.closest(".tasks");
    if (grid) grid.classList.toggle("has-selection", !!t || !!state.wizardWait);
    if (!t) {
      // A wizard waiting on a worker or a timer between two screens (ADR-0449).
      const w = state.wizardWait;
      detailEl.innerHTML = w
        ? `<div class="tasks-form-placeholder tasks-wizard-wait"><p class="muted">${w.gaveUp
            ? "Your answers are saved. The next step of this form is taking longer than usual; it will appear in your inbox when it is ready."
            : "Your answers are saved. Waiting for the next step of this form&hellip;"}</p></div>`
        : `<div class="tasks-detail-empty muted">Select a task to see its details.</div>`;
      return;
    }
    const row = (label, val) =>
      `<div class="tasks-field"><span class="tasks-field-label muted">${label}</span><span>${val}</span></div>`;
    // Claim toggles to unclaim once the task is mine; claiming needs an identity.
    const mine = !!state.me && t.assignee === state.me;
    const claimLabel = mine ? "Unclaim" : "Claim";
    const claimHint = !state.me && !mine ? ` title="Set your identity (top left) to claim"` : "";
    const claimDisabled = !state.me && !mine ? " disabled" : "";
    // Assign-to picker, sourced from real users (ADR-0045). Shown when accounts
    // exist; selecting one assigns the task to that user.
    const assignSelect = state.assignable.length
      ? `<select class="tasks-assign" id="task-assign" title="Assign to a user">
          <option value="">Assign to&hellip;</option>
          ${state.assignable.map((u) =>
            `<option value="${esc(u.username)}"${u.username === t.assignee ? " selected" : ""}>${esc(u.displayName || u.username)}</option>`).join("")}
        </select>`
      : "";
    const formArea = decidedHere(t)
      ? `<div class="tasks-form-placeholder"><p class="muted">This approval is answered above:
         Approve or Reject sends the decision its model reads.</p></div>`
      : t.formId
        ? `<div class="tasks-form" id="task-form"><p class="muted">Loading form&hellip;</p></div>`
        : `<div class="tasks-form-placeholder"><p class="muted">This task has no form; completing it
           records no variables.</p></div>`;
    // The form and a read-only view of the whole process instance sit side by side
    // as tabs, so the assignee can flip to "what has run and what's still ahead"
    // without the form scrolling away below.
    const tab = state.detailTab === "process" ? "process" : "form";
    const tabBar = `
      <div class="tasks-detail-tabs" id="task-dtabs" role="tablist">
        <button type="button" role="tab" data-dtab="form"${tab === "form" ? ' class="active" aria-selected="true"' : ' aria-selected="false"'} title="Show the task form">Form</button>
        <button type="button" role="tab" data-dtab="process"${tab === "process" ? ' class="active" aria-selected="true"' : ' aria-selected="false"'} title="Show the process diagram and variables">Process</button>
      </div>`;
    const procPane = `
      <div class="tasks-tabpane" id="pane-process"${tab === "process" ? "" : " hidden"}>
        <div class="tp-legend">
          <span><i class="tp-sw here"></i> This task</span>
          <span><i class="tp-sw active"></i> Active</span>
          <span><i class="tp-sw done"></i> Completed</span>
        </div>
        <div class="tp-canvas" id="tp-canvas"><p class="tp-msg muted">Loading&hellip;</p></div>
        <div class="tp-vars" id="tp-vars">
          <h3 class="tp-vars-head">Variables</h3>
          <div id="tp-vars-body"><p class="tp-msg muted">Loading&hellip;</p></div>
        </div>
      </div>`;
    // The element's <bpmn:documentation> (ADR-0025) is the modeler's instruction for
    // whoever picks the task up — what to check, which rule applies, when to refuse. It
    // leads the detail, above the metadata rows, because it is what the assignee needs
    // before doing anything; a task whose element carries none simply shows no block.
    //
    // It is rendered as Markdown, not escaped into one paragraph: a work instruction is
    // a list of checks and an emphasised "do not", and the person doing the work should
    // read it as one. renderMarkdown escapes the source before it parses anything, so
    // the modeller's prose can style this block but can never script it.
    const docBlock = (t.documentation || "").trim()
      ? `<div class="tasks-doc"><h2>What to do</h2><div class="md">${renderMarkdown(t.documentation)}</div></div>`
      : "";
    detailEl.innerHTML = `
      <button class="btn ghost small tasks-back" id="task-back">\u2039 Back to the list</button>
      <header class="tasks-detail-head">
        <h1>${esc(taskTitle(t))}</h1>
        <div class="tasks-detail-actions">
          ${assignSelect}
          <button class="btn neutral" id="task-claim"${claimDisabled}${claimHint || ` title="${mine ? "Release this task back to the queue" : "Claim this task so it is assigned to you"}"`}>${claimLabel}</button>
          ${decidedHere(t) ? "" : `<button class="btn" id="task-complete" title="Complete (Ctrl/⌘ + Enter)">Complete task</button>`}
          <button class="btn ghost" id="task-print" title="${esc(tr("tasks.print.title"))}">${esc(tr("tasks.print"))}</button>
        </div>
      </header>
      ${wizardBlock(t)}
      ${docBlock}
      ${approvalBlock(t)}
      <div class="tasks-fields">
        ${row("Process", esc(t.processId || "—"))}
        ${row("Element", `<span class="chip">${esc(t.elementId || "—")}</span>`)}
        ${row("Assignee", esc(t.assignee || "—"))}
        ${row("Candidate groups", esc(t.candidateGroups || "—"))}
        ${t.lane ? row("Lane", esc((t.lanePath && t.lanePath.length > 1 ? t.lanePath : [t.lane]).join(" › "))) : ""}
        ${row("Priority", `${taskPriority(t)}${taskPriority(t) >= 70 ? ' <span class="prio-dot" title="High priority"></span>' : ""}`)}
        ${row(tr("tasks.opened"), t.createdAt ? esc(fmtDateTime(t.createdAt)) : "—")}
        ${row("Due", (() => { const d = dueInfo(t); return d ? `<span class="${d.overdue ? "due-text overdue" : "due-text"}" title="${esc(d.abs)}">${esc(d.label)} · ${esc(d.abs)}</span>` : "—"; })())}
        ${row("Instance", `<span class="chip">${t.processInstanceKey}</span>`)}
        ${row("Task key", `<span class="chip">${t.key}</span>`)}
      </div>
      ${tabBar}
      <div class="tasks-tab-body">
        <div class="tasks-tabpane" id="pane-form"${tab === "form" ? "" : " hidden"}>${formArea}</div>
        ${procPane}
      </div>`;
    const completeBtn = document.getElementById("task-complete");
    if (completeBtn) completeBtn.addEventListener("click", () => completeCurrent());
    // Print the task as it is being filled in (ADR-0555 §6).
    document.getElementById("task-print").addEventListener("click", () => printTaskDetail(detailEl, { who: state.me }));
    for (const [id, approved] of [["appr-approve", true], ["appr-reject", false]]) {
      const b = document.getElementById(id);
      if (b) b.addEventListener("click", () => decideApproval(t, approved));
    }
    document.getElementById("task-back").addEventListener("click", () => {
      state.selected = null;
      renderList();
      renderDetail();
      if (refreshPending) refreshInboxSafely();
    });
    document.getElementById("task-claim").addEventListener("click", async (e) => {
      const btn = e.currentTarget;
      btn.disabled = true;
      try {
        if (mine) {
          await api("POST", "/api/v1/tasks/" + t.key + "/unclaim");
          toast("Task released");
        } else {
          // With auth on the server claims for the signed-in user (empty body);
          // with auth off we pass the typed identity.
          await api("POST", "/api/v1/tasks/" + t.key + "/claim", authOn ? undefined : { assignee: state.me });
          toast("Task claimed");
        }
        await load(); // keeps the selection; the detail re-renders with the new assignee
      } catch (err) {
        toast("Claim failed: " + err.message, "err");
        btn.disabled = false;
      }
    });
    const assignEl = document.getElementById("task-assign");
    if (assignEl) {
      assignEl.addEventListener("change", async (e) => {
        const username = e.target.value;
        if (!username) return;
        try {
          await api("POST", "/api/v1/tasks/" + t.key + "/claim", { assignee: username });
          toast("Assigned to " + username);
          await load();
        } catch (err) {
          toast("Assign failed: " + err.message, "err");
          e.target.value = t.assignee || "";
        }
      });
    }
    // Always mount the form (when the task has one) so Complete has its data even
    // while the Process tab is showing. The process diagram mounts lazily the first
    // time its tab is opened; the chosen tab is kept across task selections.
    if (t.formId && !decidedHere(t)) mountForm(t);
    const dtabs = document.getElementById("task-dtabs");
    dtabs.addEventListener("click", (e) => {
      const b = e.target.closest("button[data-dtab]");
      if (!b) return;
      showDetailTab(b.dataset.dtab, t);
    });
    if (tab === "process") mountProc(t);
  }

  // showDetailTab moves the detail pane to one of its two tabs — the tab strip's
  // click handler, factored out because Complete needs it too (see
  // refuseIncompleteForm). Re-reads the panes from the document rather than closing
  // over them, so it is safe to call from anywhere after a render.
  function showDetailTab(next, t) {
    if (next !== "form" && next !== "process") return;
    if (next === state.detailTab) return;
    state.detailTab = next;
    const dtabs = document.getElementById("task-dtabs");
    for (const btn of (dtabs ? dtabs.querySelectorAll("button[data-dtab]") : [])) {
      const on = btn.dataset.dtab === next;
      btn.classList.toggle("active", on);
      btn.setAttribute("aria-selected", on ? "true" : "false");
    }
    const paneForm = document.getElementById("pane-form");
    const paneProc = document.getElementById("pane-process");
    if (paneForm) paneForm.hidden = next !== "form";
    if (paneProc) paneProc.hidden = next !== "process";
    if (next === "process" && t && !state.mountedProc) mountProc(t);
  }

  function renderMobileReceipt() {
    const el = document.querySelector(".mfe-completion");
    if (!el) return;
    if (!state.receipt) {
      el.hidden = true;
      el.textContent = "";
      return;
    }
    el.hidden = false;
    el.innerHTML = `<span>${esc(tr("mfe.completed", { task: state.receipt.name }))}</span>
      <button type="button" class="btn ghost small" aria-label="${esc(tr("mfe.dismiss"))}">${esc(tr("mfe.dismiss"))}</button>`;
    el.querySelector("button").addEventListener("click", () => {
      state.receipt = null;
      renderMobileReceipt();
    });
  }

  function renderAll() {
    renderMobileReceipt();
    renderFolders();
    renderTrunc();
    renderList();
    renderDetail();
  }

  // renderTrunc shows a banner when the server returned a capped page, so the count
  // never reads as "these are all the tasks" when it isn't. It offers a "Load older"
  // affordance (the cursor page) alongside the hint to narrow by filter.
  function renderTrunc() {
    const el = document.getElementById("task-trunc");
    if (!el) return;
    if (!state.truncated || inCompleted()) { el.hidden = true; el.innerHTML = ""; return; }
    el.hidden = false;
    // Count the list the person is actually looking at: inside a folder that is the
    // folder's page, not the unfiltered one loaded beside it for the built-in badges.
    const loaded = (savedFolder() ? state.filtered : state.tasks) || [];
    el.innerHTML =
      `<span>Showing the newest ${loaded.length} tasks — more exist. Filter to narrow, or load older.</span>` +
      `<button class="btn ghost small" id="task-older"${state.nextCursor ? "" : " disabled"} title="Load the next page of older tasks">Load older</button>`;
    const older = document.getElementById("task-older");
    if (older) older.addEventListener("click", loadOlder);
  }

  async function load({ passive = false } = {}) {
    try {
      // The list is capped and newest-first; the response says so in `truncated` and
      // hands back `nextCursor` for paging to older tasks (see loadOlder). Reading it
      // off the body rather than a header is the point: a header is a thing a caller
      // has to know to ask for, and this one went unread for years
      // (ADR-0378).
      const [page, names] = await Promise.all([api("GET", "/api/v1/tasks?content=1"), peopleNames()]);
      if (passive && (state.selected != null || state.selectMode || state.picked.size)) return;
      state.names = names;
      state.tasks = (page && page.items) || [];
      state.truncated = !!(page && page.truncated);
      state.nextCursor = (page && page.nextCursor) || null;
      // A deep-linked task (…/tasks/t/{key}, e.g. from the Operations live view) can
      // sit outside the capped task-list page during a flood. Rather than silently
      // dropping the selection — which left the form unreachable — fetch that one task
      // by key and fold it in, so it stays selectable and its form mounts. A 404 means
      // there is no open task with that key (e.g. it was completed): clear it then.
      if (state.selected != null && !state.tasks.some((t) => t.key === state.selected)) {
        try {
          state.tasks.push(await api("GET", "/api/v1/tasks/" + encodeURIComponent(state.selected)));
        } catch {
          state.selected = null;
        }
      }
      state.tasks.sort(taskOrder);
      // Before the first paint, so a row is never drawn unmarked and then relabelled
      // under somebody's eyes.
      await loadApprovalKeys();
      if (passive && (state.selected != null || state.selectMode || state.picked.size)) return;
      openLinkedApproval();
      renderAll();
      // Every mutation in this view (complete, claim, a bulk action) reloads through
      // here. When a saved folder is open, its page and the sidebar badges are part
      // of "what is there now" — without this a completed task stays in the folder
      // it was completed from, because the unfiltered page above is not the list on
      // screen.
      if (savedFolder()) await loadFolderPage();
      // The scan is paid when something on screen needs it: a saved folder's badge
      // always, a fixed folder's badge only once the page it would otherwise be
      // counted from stops holding the whole inbox. Measured at ~6 000 open tasks it is
      // ~100ms against the ~2ms the page itself costs, which is not a price to put on
      // every inbox load for a number the page can already answer exactly.
      if (state.folders.length || state.truncated) await refreshCounts();
    } catch (e) {
      listEl.innerHTML = `<li class="tasks-empty err">Failed to load tasks: ${esc(e.message)}</li>`;
    }
  }

  // loadApprovalKeys asks which of the open tasks decide an order.
  //
  // Keyed by job key, which both lists carry: /api/v1/tasks returns it as `key`, and
  // /api/v1/approvals returns the same task object inside each entry. So the two are
  // joined on the page without the server changing.
  //
  // Guarded, and that is not defensive habit. This is an addition to a screen that
  // worked without it: a reader who holds no approvals, a route that answers
  // unexpectedly, a server mid-restart — none of that is the inbox failing, and none
  // of it may take the inbox down. A failure leaves the map empty and every row
  // renders exactly as it did before.
  async function loadApprovalKeys() {
    // An approval decides an order, and a server without a catalogue takes none.
    if (!FEATURES.catalogue) { state.approvals = new Map(); return; }
    try {
      const page = await api("GET", "/api/v1/approvals");
      const next = new Map();
      for (const a of (page && page.items) || []) {
        if (a && a.task && a.task.key != null) {
          // What the route already answers with, kept whole rather than reduced to
          // the two ids the chip's link needs. The row is no longer only marked as an
          // approval — it says what it decides, and every field of that sentence is in
          // this response already (ADR-0311's one call).
          next.set(a.task.key, {
            orderId: a.orderId || "", itemId: a.itemId || "",
            positionId: a.positionId || "", variantId: a.variantId || "",
            recipient: a.recipient || "", orderer: a.orderer || "",
            // The two people by name, as the server resolved them when it read the
            // approval. The ids stay beside them: the form of the task may still
            // read one, and a name is only for the reader.
            recipientName: a.recipientName || "", ordererName: a.ordererName || "",
            price: a.price || "", texts: a.texts || {},
            // Which customer's catalogue this order came from. The page this replaced
            // said it in the catalogue's own colours; the Console is Atlas's own
            // surface and wears nobody's brand, so it says it in words instead — an
            // approver deciding for two customers needs to know which one this is.
            catalogTexts: a.catalogTexts || {},
            // What the orderer answered on the product's form, read from the order,
            // and whether it was corrected since
            // (ADR-0441).
            answers: Array.isArray(a.answers) ? a.answers : [], amended: !!a.amended,
          });
        }
      }
      state.approvals = next;
    } catch {
      state.approvals = new Map();
    }
  }

  // loadOlder pages to the next (older) slice of tasks using the cursor the last
  // capped page handed back, and folds the new rows into the current set — so an
  // operator can reach tasks beyond the newest page without narrowing by filter.
  async function loadOlder() {
    if (!state.nextCursor) return;
    // Paging inside a saved folder has to keep the folder: without it the next page
    // would be the unfiltered one, and rows that the folder excludes would appear
    // under its name.
    const saved = savedFolder();
    const into = saved ? (state.filtered || (state.filtered = [])) : state.tasks;
    const q = "/api/v1/tasks?content=1&before=" + encodeURIComponent(state.nextCursor) +
      (saved ? "&folder=" + encodeURIComponent(saved.id) : "");
    try {
      const page = await api("GET", q);
      const seen = new Set(into.map((t) => t.key));
      for (const t of (page && page.items) || []) if (!seen.has(t.key)) into.push(t);
      state.truncated = !!(page && page.truncated);
      state.nextCursor = (page && page.nextCursor) || null;
      into.sort(taskOrder);
      renderAll();
    } catch (e) {
      toast("Load older failed: " + e.message, "err");
    }
  }

  async function loadAssignable() {
    try { state.assignable = await api("GET", "/api/v1/users/assignable"); }
    catch { state.assignable = []; }
  }

  // renderFolderBar shows what the selected saved folder actually asks for. The
  // rule is the folder's own explanation of itself — without it, two folders with
  // similar names are indistinguishable until you open the editor.
  function renderFolderBar(saved) {
    const bar = document.getElementById("task-rule");
    if (!bar) return;
    if (!saved) { bar.hidden = true; bar.innerHTML = ""; return; }
    bar.hidden = false;
    // The generated FEEL on one line: the folder editor shows it formatted, but
    // here it is a caption, and a caption that wraps to four lines is a banner.
    const oneLine = String(saved.feel || "").replace(/\s*\n\s*/g, " ");
    // Edit sits with the rule rather than up in the header. The header holds the
    // folder's name, and a name somebody chose is longer than "All tasks" — with a
    // third button beside it there was no width left to show one.
    const readOnly = !saved.editable;
    bar.innerHTML = `<span>${esc(tr("tasks.folders.rule"))}</span>` +
      `<code class="tasks-rule-feel" title="${esc(saved.feel || "")}">${esc(oneLine)}</code>` +
      `<button class="btn ghost small" id="task-folder-edit"${readOnly ? " disabled" : ""} title="${
        esc(readOnly ? tr("tasks.folders.readOnly", { owner: saved.owner || "—" }) : tr("common.edit"))
      }">${esc(tr("common.edit"))}</button>`;
    const edit = bar.querySelector("#task-folder-edit");
    if (edit && !readOnly) edit.addEventListener("click", () => editFolder(saved));
  }

  // loadFolderList refreshes the saved folders and their badge counts. The counts
  // are one request for all of them, not one per folder.
  async function loadFolderList() {
    try {
      state.folders = await loadFolders(api, authOn ? "" : state.me);
    } catch (e) {
      state.folders = [];
      toast(tr("tasks.folders.loadFailed", { error: e.message }), "err");
    }
    // Same rule as in load(): the walk is paid for a badge that needs it.
    if (state.folders.length || state.truncated) await refreshCounts();
  }

  // refreshCounts re-reads every folder's badge. It is its own function because a
  // completed task changes the numbers, and re-listing the folders to learn that
  // would be a second request for something that did not change.
  async function refreshCounts() {
    try {
      const counts = await loadCounts(api, authOn ? "" : state.me);
      state.folderCounts = (counts && counts.folders) || {};
      state.builtinCounts = (counts && counts.builtin) || null;
      state.countsTruncated = !!(counts && counts.truncated);
      state.countsScanned = (counts && counts.total) || 0;
    } catch {
      // A failed count leaves the badges as em dashes rather than as zeros: the
      // folders themselves still work, and a wrong number is worse than none.
      state.folderCounts = {};
      state.builtinCounts = null;
    }
    renderFolders();
  }

  // loadFolderPage fetches the rows of the selected saved folder. The server does
  // the filtering, so this is a page like any other — same cap, same cursor.
  async function loadFolderPage() {
    const saved = savedFolder();
    if (!saved) { state.filtered = null; renderAll(); return; }
    try {
      const page = await api("GET", "/api/v1/tasks?content=1&folder=" + encodeURIComponent(saved.id) +
        (authOn || !state.me ? "" : "&me=" + encodeURIComponent(state.me)));
      state.filtered = (page && page.items) || [];
      state.truncated = !!(page && page.truncated);
      state.nextCursor = (page && page.nextCursor) || null;
      renderAll();
    } catch (e) {
      state.filtered = [];
      renderAll();
      toast(tr("tasks.folders.loadFailed", { error: e.message }), "err");
    }
  }

  const meInput = document.getElementById("task-me");
  if (meInput) {
    meInput.addEventListener("input", (e) => {
      state.me = e.target.value.trim();
      localStorage.setItem("atlas.tasks.me", state.me);
      renderFolders();
      renderList();
      // With auth off, who "me" is decides what an "assigned to me" folder counts,
      // so the badges are stale the moment the name changes.
      loadFolderList();
    });
  }
  document.getElementById("task-refresh").addEventListener("click", async () => {
    // A refresh is "show me what is there now", which includes a model somebody
    // deployed since this page loaded — so the editor's value lists are re-read too.
    forgetCatalogue();
    await loadFolderList();
    if (inCompleted()) { await completed.show({ reload: true, query: state.query }); return; }
    await load();
  });

  const qEl = document.getElementById("task-q");
  if (qEl) qEl.addEventListener("input", (e) => { state.query = e.target.value; renderList(); });
  const sortEl = document.getElementById("task-sort");
  if (sortEl) sortEl.addEventListener("change", (e) => {
    state.sort = SORTS[e.target.value] ? e.target.value : "smart";
    localStorage.setItem("atlas.tasks.sort", state.sort);
    renderList();
  });
  const selectBtn = document.getElementById("task-select");
  if (selectBtn) selectBtn.addEventListener("click", () => {
    state.selectMode = !state.selectMode;
    selectBtn.classList.toggle("on", state.selectMode);
    selectBtn.textContent = state.selectMode ? "Done" : "Select";
    if (!state.selectMode) state.picked.clear();
    renderList();
  });

  // Ctrl/⌘+Enter completes the selected task (auto-advancing to the next), so an
  // operator can clear a queue from the keyboard. A self-removing capture listener
  // keeps it scoped to the tasks view — the SPA replaces view.innerHTML on
  // navigation, so once .tasks leaves the DOM the handler unbinds itself.
  const tasksRoot = view.querySelector(".tasks");
  const onTasksKey = (e) => {
    if (!tasksRoot || !document.body.contains(tasksRoot)) { document.removeEventListener("keydown", onTasksKey, true); return; }
    if ((e.ctrlKey || e.metaKey) && e.key === "Enter" && !state.selectMode && state.selected != null) {
      e.preventDefault();
      completeCurrent();
    }
  };
  document.addEventListener("keydown", onTasksKey, true);

  // Background snapshots can arrive while the user is typing into a form.
  // Only repaint a list with no selected task; keep the pending update until
  // Back to the list is pressed. Never re-mount a selected form-js instance.
  let refreshPending = false;
  let refreshingInbox = false;
  async function refreshInboxSafely() {
    if (!refreshPending || refreshingInbox || document.hidden || state.selected != null ||
        state.wizardWait || state.selectMode || state.picked.size) return;
    refreshPending = false;
    refreshingInbox = true;
    try { await load({ passive: true }); }
    finally {
      refreshingInbox = false;
      if (refreshPending) refreshInboxSafely();
    }
  }
  const onTasksChanged = () => { refreshPending = true; refreshInboxSafely(); };
  document.addEventListener("atlas:tasks-changed", onTasksChanged);
  const existingCleanup = window.__atlasCleanup;
  window.__atlasCleanup = () => {
    document.removeEventListener("atlas:tasks-changed", onTasksChanged);
    document.removeEventListener("keydown", onTasksKey, true);
    if (existingCleanup) existingCleanup();
  };

  await loadAssignable();
  await load();
  await loadFolderList();
}

// ---------- Start a process via its start form (ADR-0028) ----------
async function viewStartProcess() {
  const state = {
    procs: [], selected: null, form: null, links: [], query: "",
    collapsed: loadStartSet(START_COLLAPSED_KEY), favourites: new Set(),
    // favServer is whether the stars are kept on the server for the signed-in person,
    // which is settled by the first read: a server without authentication answers 404,
    // and then they are kept in this browser instead.
    favServer: false,
  };
  view.innerHTML = `
    <div class="tasks" id="start-grid">
      <section class="tasks-list-pane">
        ${mobileWorkEntryHTML("start")}
        <header class="tasks-list-head"><h2>Start a process</h2>
          <button class="btn ghost small" id="start-refresh" title="Reload the list of startable processes">Refresh</button></header>
        <div class="tasks-toolbar">
          <span class="tasks-search">
            <svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" aria-hidden="true"><circle cx="7" cy="7" r="4.5"/><path d="M11 11l3 3"/></svg>
            <input id="start-q" type="text" placeholder="${esc(tr("start.filter"))}" aria-label="${esc(tr("start.filter"))}" spellcheck="false"/>
          </span>
        </div>
        <ul class="tasks-list" id="start-list"><li class="tasks-empty muted">Loading&hellip;</li></ul>
      </section>
      <section class="tasks-detail" id="start-detail"></section>
    </div>`;
  const listEl = view.querySelector("#start-list");
  const detailEl = view.querySelector("#start-detail");

  function destroyForm() {
    if (state.form) { try { state.form.destroy(); } catch { /* noop */ } state.form = null; }
  }

  async function mountStartForm(p) {
    const host = detailEl.querySelector("#start-form");
    if (!host) return;
    try {
      const [{ Form }, def] = await Promise.all([
        loadFormViewer(),
        api("GET", "/api/v1/forms/" + encodeURIComponent(p.startFormId)),
      ]);
      if (state.selected !== p.key) return;
      host.innerHTML = "";
      const form = new Form({ container: host, atlasDecisions: decisionOptions({ formId: p.startFormId }), atlasLocale: trLocale() });
      await form.importSchema(def.schema, {});
      state.form = form;
      // The declared start variables this form does not ask for, beneath it. Which ones
      // those are is only known once the schema is here.
      const extra = detailEl.querySelector("#start-extra");
      if (extra) {
        extra.innerHTML = extraStartFieldsHTML(uncoveredStartVariables(p.startVariables, def.schema));
        wireStartJSONEditors(extra);
      }
    } catch (e) {
      host.innerHTML = `<p class="muted err">Failed to load the start form: ${esc(e.message)}</p>`;
    }
  }

  function renderDetail() {
    destroyForm();
    const p = state.procs.find((x) => x.key === state.selected);
    const grid = detailEl.closest(".tasks");
    if (grid) grid.classList.toggle("has-selection", !!p);
    if (!p) {
      detailEl.innerHTML = `<div class="tasks-detail-empty muted">Select a process to start it via its form.</div>`;
      return;
    }
    detailEl.innerHTML = `
      <button class="btn ghost small tasks-back" id="start-back">\u2039 Back to the list</button>
      <header class="tasks-detail-head">
        <h1>${esc(p.name || p.processId)}</h1>
        <button class="btn" id="start-go" title="Start a new instance with the form values above">Start process</button>
      </header>
      <div class="tasks-fields">
        <div class="tasks-field"><span class="tasks-field-label muted">Process</span><span class="chip">${esc(p.processId)}</span></div>
        <div class="tasks-field"><span class="tasks-field-label muted">Version</span><span>${p.version}</span></div>
      </div>
      <div class="tasks-form" id="start-form"><p class="muted">Loading form&hellip;</p></div>
      <div class="tasks-form-extra" id="start-extra"></div>
      <div class="tasks-publish" id="start-publish"></div>`;
    renderPublish(p);
    detailEl.querySelector("#start-back").addEventListener("click", () => {
      state.selected = null;
      renderList();
      renderDetail();
    });
    detailEl.querySelector("#start-go").addEventListener("click", async (e) => {
      const btn = e.currentTarget;
      let variables = {};
      if (state.form) {
        const { data, errors } = state.form.submit();
        if (errors && Object.keys(errors).length > 0) {
          // One pane here, so there is nothing to bring forward — but "which field?"
          // is the same question it was in the inbox, and it gets the same answer.
          toast(formRefusalMessage(state.form, errors), "err");
          scrollToFirstInvalidField("start-form");
          return;
        }
        // The declared half: a missing required value or malformed JSON stops the start
        // and says which. The form's data wins on a shared name, though by construction
        // the two bind different ones.
        let declared = {};
        try { declared = readTypedDeployBody(detailEl.querySelector("#start-extra")).variables || {}; }
        catch (err) { toast(err.message, "err"); return; }
        variables = { ...declared, ...(data || {}) };
      }
      btn.disabled = true;
      try {
        const res = await api("POST", `/api/v1/processes/${p.key}/instances`, { variables });
        toast("Process started");
        // A start that runs into a wizard opens its first screen, claimed for the
        // starter (ADR-0449); any other lands in the inbox where its first task appears.
        const wz = res && res.wizard;
        location.hash = wz && wz.state === "step" && wz.task ? "#/tasks/t/" + wz.task.key : "#/tasks";
      } catch (err) { toast("Start failed: " + err.message, "err"); btn.disabled = false; }
    });
    mountStartForm(p);
  }

  // renderPublish draws the "Public link" section: an unauthenticated URL anyone
  // can use to start this process via its form (ADR-0029). It offers publish,
  // copy, and revoke, and re-renders itself after each change.
  function renderPublish(p) {
    const host = detailEl.querySelector("#start-publish");
    if (!host) return;
    const link = state.links.find((l) => l.processId === p.processId);
    if (!link) {
      host.innerHTML = `
        <div class="publish-head"><span class="tasks-field-label muted">Public link</span></div>
        <p class="muted publish-hint">No public link yet. Publish one to let anyone start this process from a form &mdash; no sign-in required.</p>
        <button class="btn ghost small" id="publish-create" title="Create a public, sign-in-free link to start this process">Publish public link</button>`;
      host.querySelector("#publish-create").addEventListener("click", async (e) => {
        e.currentTarget.disabled = true;
        try {
          const created = await api("POST", "/api/v1/public-links", { processId: p.processId });
          state.links = state.links.filter((l) => l.processId !== p.processId).concat(created);
          toast("Public link published");
          renderPublish(p);
        } catch (err) { toast("Publish failed: " + err.message, "err"); e.currentTarget.disabled = false; }
      });
      return;
    }
    const url = location.origin + link.url;
    host.innerHTML = `
      <div class="publish-head"><span class="tasks-field-label muted">Public link</span>
        <span class="chip ok">Live</span></div>
      <div class="publish-row">
        <input class="publish-url" id="publish-url" type="text" readonly value="${esc(url)}" />
        <button class="btn ghost small" id="publish-copy" title="Copy the public link to the clipboard">Copy</button>
        <a class="btn ghost small" href="${esc(link.url)}" target="_blank" rel="noopener">Open</a>
      </div>
      <button class="btn ghost small danger" id="publish-revoke" title="Revoke the public link so its URL stops working">Revoke</button>`;
    host.querySelector("#publish-url").addEventListener("focus", (e) => e.currentTarget.select());
    host.querySelector("#publish-copy").addEventListener("click", async () => {
      try { await navigator.clipboard.writeText(url); toast("Link copied"); }
      catch { const el = host.querySelector("#publish-url"); el.focus(); el.select(); toast("Press Ctrl/Cmd+C to copy", "err"); }
    });
    host.querySelector("#publish-revoke").addEventListener("click", async (e) => {
      if (!confirm("Revoke this public link? The URL will stop working immediately.")) return;
      e.currentTarget.disabled = true;
      try {
        await api("DELETE", "/api/v1/public-links/" + encodeURIComponent(link.token));
        state.links = state.links.filter((l) => l.token !== link.token);
        toast("Public link revoked");
        renderPublish(p);
      } catch (err) { toast("Revoke failed: " + err.message, "err"); e.currentTarget.disabled = false; }
    });
  }

  // renderList draws the startable processes grouped by the application each was
  // deployed under, so a growing list stays one a person can find their way down.
  // The filter box narrows it first: every word has to match the process's name, its
  // id or its application's name. While it is in use every group is open, because a
  // match hidden in a closed group would read as no match at all.
  function renderList() {
    if (!state.procs.length) {
      listEl.innerHTML = `<li class="tasks-empty muted">No process has a start form. Link one on a start event in the Modeler's Implement tab.</li>`;
      return;
    }
    const q = state.query.trim().toLowerCase();
    const words = q.split(/\s+/).filter(Boolean);
    const shown = state.procs.filter((p) => {
      const hay = [p.name, p.processId, p.applicationName].filter(Boolean).join(" ").toLowerCase();
      return words.every((w) => hay.includes(w));
    });
    if (!shown.length) {
      listEl.innerHTML = `<li class="tasks-empty muted">${esc(tr("start.noMatch", { q: state.query.trim() }))}</li>`;
      return;
    }
    const groups = startGroups(shown, state.favourites);
    const item = (p) => {
      const sel = p.key === state.selected ? " selected" : "";
      const fav = state.favourites.has(p.processId);
      const favLabel = esc(tr(fav ? "start.fav.remove" : "start.fav.add"));
      // The star leads the row: the row clips at its right edge when a name is long,
      // and a control that can be clipped away is one somebody cannot reach.
      return `<li class="tasks-item${sel}" data-key="${p.key}">
        <button class="start-fav${fav ? " on" : ""}" data-fav="${esc(p.processId)}" aria-pressed="${fav}" title="${favLabel}" aria-label="${favLabel}">
          <svg width="15" height="15" viewBox="0 0 16 16" aria-hidden="true"><path d="M8 1.6l1.9 4.1 4.5.5-3.4 3 1 4.4L8 11.3l-4 2.3 1-4.4-3.4-3 4.5-.5z"/></svg>
        </button>
        <div class="tasks-item-top"><span class="tasks-item-title">${esc(p.name || p.processId)}</span>
          <span class="chip">v${p.version}</span></div>
        <div class="tasks-item-sub muted">${esc(p.processId)}</div></li>`;
    };
    // Nothing is filed under an application this viewer may see: a heading over the
    // one group would only push the list down.
    if (groups.length === 1 && groups[0].id === "other") {
      listEl.innerHTML = groups[0].procs.map(item).join("");
    } else {
      listEl.innerHTML = groups.map((g) => {
        const open = words.length > 0 || !state.collapsed.has(g.id);
        const title = g.id === "other" ? ` title="${esc(tr("start.group.otherTitle"))}"` : "";
        return `<li class="start-group">
          <button class="start-group-head" data-group="${esc(g.id)}" aria-expanded="${open}"${title}>
            <span class="start-group-label">${esc(g.label)}</span><span class="tasks-count">${g.procs.length}</span>
          </button></li>${open ? g.procs.map(item).join("") : ""}`;
      }).join("");
    }
    listEl.querySelectorAll(".tasks-item").forEach((li) =>
      li.addEventListener("click", () => { state.selected = Number(li.dataset.key); renderList(); renderDetail(); }));
    listEl.querySelectorAll(".start-group-head").forEach((b) =>
      b.addEventListener("click", () => {
        // While filtering every group is held open, so a click there changes nothing
        // the viewer could see; it is not taken as a wish to close the group later.
        if (words.length) return;
        const id = b.dataset.group;
        if (state.collapsed.has(id)) state.collapsed.delete(id); else state.collapsed.add(id);
        saveStartSet(START_COLLAPSED_KEY, state.collapsed);
        renderList();
      }));
    // The star marks the process, not the version: a favourite follows the process
    // id, so deploying v2 keeps it starred. It does not open the process it sits on.
    listEl.querySelectorAll(".start-fav").forEach((b) =>
      b.addEventListener("click", (e) => { e.stopPropagation(); toggleFavourite(b.dataset.fav); }));
  }

  // toggleFavourite shows the change at once and then keeps it: on the server for a
  // signed-in person, whose answer is the list as it now stands, or in this browser.
  // A server that refuses puts the star back as it was and says why.
  async function toggleFavourite(id) {
    const on = !state.favourites.has(id);
    const before = new Set(state.favourites);
    if (on) state.favourites.add(id); else state.favourites.delete(id);
    renderList();
    if (!state.favServer) { saveStartSet(START_FAVOURITES_KEY, state.favourites); return; }
    try {
      const res = await api(on ? "PUT" : "DELETE", "/api/v1/me/start-favourites/" + encodeURIComponent(id));
      state.favourites = new Set((res && res.processIds) || []);
    } catch (err) {
      state.favourites = before;
      toast(tr("start.fav.failed", { error: err.message }), "err");
    }
    renderList();
  }

  // loadFavourites reads the signed-in person's stars, or this browser's when the
  // server keeps none (404: authentication is off). Any other failure leaves the stars
  // with the server and shows none until the next read, rather than offering the
  // browser's list as though it were theirs.
  async function loadFavourites() {
    try {
      const res = await api("GET", "/api/v1/me/start-favourites");
      state.favServer = true;
      state.favourites = new Set((res && Array.isArray(res.processIds)) ? res.processIds : []);
    } catch (err) {
      state.favServer = err.status !== 404;
      state.favourites = state.favServer ? new Set() : loadStartSet(START_FAVOURITES_KEY);
    }
  }

  async function load() {
    try {
      const [all, links] = await Promise.all([
        api("GET", "/api/v1/processes"),
        api("GET", "/api/v1/public-links").catch(() => []),
        loadFavourites(),
      ]);
      state.links = Array.isArray(links) ? links : [];
      // Only executable processes with a start form; keep the latest version per
      // process id. A non-executable process is descriptive-only and never offered
      // to start (the API refuses it too).
      const latest = new Map();
      for (const p of all) {
        if (!p.startFormId || p.executable === false) continue;
        const cur = latest.get(p.processId);
        if (!cur || p.version > cur.version) latest.set(p.processId, p);
      }
      state.procs = [...latest.values()].sort((a, b) => (a.name || a.processId).localeCompare(b.name || b.processId));
      if (!state.procs.some((p) => p.key === state.selected)) state.selected = null;
      renderList();
      renderDetail();
    } catch (e) {
      listEl.innerHTML = `<li class="tasks-empty err">Failed to load processes: ${esc(e.message)}</li>`;
    }
  }
  view.querySelector("#start-refresh").addEventListener("click", load);
  view.querySelector("#start-q").addEventListener("input", (e) => { state.query = e.target.value; renderList(); });
  await load();
}

// ---------- Start a granted process yourself (ADR-0516) ----------
// The task user's Start view. It lists what GET /api/v1/me/startable-processes
// answers — the processes an administrator granted to this person or their groups —
// and starts one through POST /api/v1/me/processes/{key}/instances. The person never
// sees a deployment key, a version or a grant: they pick a process by its name and
// application, fill its start form, and are told when the server has durably started
// it. Every state a start can end in is said in words, including the one nobody can
// know: a broken connection leaves the outcome unknown, and the view says so rather
// than offering a second start as though the first had failed.
async function viewSelfStart() {
  const state = { procs: [], selected: null, form: null, submitting: false, query: "" };
  view.innerHTML = `
    <div class="tasks" id="selfstart-grid">
      <section class="tasks-list-pane">
        ${mobileWorkEntryHTML("start")}
        <header class="tasks-list-head"><h2>${esc(tr("selfstart.title"))}</h2>
          <button class="btn ghost small" id="selfstart-refresh">${esc(tr("selfstart.refresh"))}</button></header>
        <ul class="tasks-list" id="selfstart-list" aria-busy="true"><li class="tasks-empty muted">${esc(tr("selfstart.loading"))}</li></ul>
      </section>
      <section class="tasks-detail" id="selfstart-detail"></section>
    </div>`;
  const listEl = view.querySelector("#selfstart-list");
  const detailEl = view.querySelector("#selfstart-detail");

  function destroyForm() {
    if (state.form) { try { state.form.destroy(); } catch { /* noop */ } state.form = null; }
  }

  // status writes the one message the detail pane carries, in a live region so a
  // screen reader hears it. kind is ok, err or info; actions are extra buttons.
  function status(kind, text, actions = []) {
    const host = detailEl.querySelector("#selfstart-status");
    if (!host) return;
    host.className = "selfstart-status " + kind;
    host.hidden = !text;
    host.innerHTML = text ? `<p>${esc(text)}</p>${actions.map((a) =>
      a.href ? `<a class="btn ghost small" href="${esc(a.href)}">${esc(a.label)}</a>`
        : `<button class="btn ghost small" data-act="${esc(a.id)}">${esc(a.label)}</button>`).join(" ")}` : "";
    for (const a of actions) {
      if (a.run) host.querySelector(`[data-act="${a.id}"]`).addEventListener("click", a.run);
    }
  }

  function renderList() {
    listEl.setAttribute("aria-busy", "false");
    if (!state.procs.length) {
      listEl.innerHTML = `<li class="tasks-empty muted" id="selfstart-empty">${esc(tr("selfstart.empty"))}</li>`;
      return;
    }
    let lastApp = null;
    listEl.innerHTML = state.procs.map((p) => {
      const head = p.applicationId !== lastApp
        ? `<li class="start-group"><span class="start-group-head selfstart-app">${esc(p.applicationName || tr("start.group.other"))}</span></li>` : "";
      lastApp = p.applicationId;
      const sel = p.key === state.selected ? " selected" : "";
      return `${head}<li class="tasks-item${sel}" data-key="${p.key}" tabindex="0" role="button"
          aria-pressed="${p.key === state.selected}">
        <div class="tasks-item-top"><span class="tasks-item-title">${esc(p.name || p.processId)}</span></div>
        <div class="tasks-item-sub muted">${esc(p.applicationName || "")}</div></li>`;
    }).join("");
    listEl.querySelectorAll(".tasks-item").forEach((li) => {
      const open = () => { state.selected = Number(li.dataset.key); renderList(); renderDetail(); };
      li.addEventListener("click", open);
      li.addEventListener("keydown", (e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); open(); } });
    });
  }

  function renderDetail() {
    destroyForm();
    const p = state.procs.find((x) => x.key === state.selected);
    const grid = detailEl.closest(".tasks");
    if (grid) grid.classList.toggle("has-selection", !!p);
    if (!p) {
      detailEl.innerHTML = `<div class="tasks-detail-empty muted">${esc(tr("selfstart.pick"))}</div>`;
      return;
    }
    detailEl.innerHTML = `
      <button class="btn ghost small tasks-back" id="selfstart-back">‹ ${esc(tr("selfstart.back"))}</button>
      <header class="tasks-detail-head">
        <h1>${esc(p.name || p.processId)}</h1>
      </header>
      <p class="muted selfstart-app-line">${esc(p.applicationName || "")}</p>
      <div class="tasks-form" id="selfstart-form">${p.startForm && p.startForm.available
        ? `<p class="muted">${esc(tr("selfstart.formLoading"))}</p>`
        : `<p class="muted">${esc(tr("selfstart.noForm"))}</p>`}</div>
      <div class="selfstart-status" id="selfstart-status" role="status" aria-live="polite" hidden></div>
      <div class="selfstart-actions"><button class="btn" id="selfstart-go">${esc(tr("selfstart.start"))}</button></div>`;
    detailEl.querySelector("#selfstart-back").addEventListener("click", () => {
      state.selected = null; renderList(); renderDetail();
    });
    detailEl.querySelector("#selfstart-go").addEventListener("click", () => submit(p));
    if (p.startForm && p.startForm.available) mountForm(p);
  }

  async function mountForm(p) {
    const host = detailEl.querySelector("#selfstart-form");
    try {
      const [{ Form }, def] = await Promise.all([
        loadFormViewer(),
        api("GET", "/api/v1/forms/" + encodeURIComponent(p.startForm.formId)),
      ]);
      if (state.selected !== p.key || !host.isConnected) return;
      host.innerHTML = "";
      const form = new Form({ container: host, atlasDecisions: decisionOptions({ formId: p.startForm.formId }), atlasLocale: trLocale() });
      await form.importSchema(def.schema, {});
      state.form = form;
    } catch (e) {
      host.innerHTML = `<p class="muted err">${esc(tr("selfstart.formFailed", { error: e.message }))}</p>`;
      const go = detailEl.querySelector("#selfstart-go");
      if (go) go.disabled = true;
    }
  }

  // submit starts the selected process once. The button and the in-flight flag stop a
  // double tap from sending a second start; neither makes the start idempotent, and
  // nothing here claims it is.
  async function submit(p) {
    if (state.submitting) return;
    const btn = detailEl.querySelector("#selfstart-go");
    let variables = {};
    if (p.startForm && p.startForm.available) {
      if (!state.form) return; // the form has not loaded, or could not
      const { data, errors } = state.form.submit();
      if (errors && Object.keys(errors).length > 0) {
        status("err", formRefusalMessage(state.form, errors));
        scrollToFirstInvalidField("selfstart-form");
        return;
      }
      variables = data || {};
    }
    state.submitting = true;
    btn.disabled = true;
    btn.setAttribute("aria-busy", "true");
    status("info", tr("selfstart.submitting"));
    let res;
    try {
      res = await api("POST", `/api/v1/me/processes/${p.key}/instances`, { variables });
    } catch (err) {
      state.submitting = false;
      btn.removeAttribute("aria-busy");
      refused(p, err, btn);
      return;
    }
    state.submitting = false;
    btn.removeAttribute("aria-busy");
    const wz = res && res.wizard;
    if (wz && wz.state === "step" && wz.task) { location.hash = "#/tasks/t/" + wz.task.key; return; }
    destroyForm();
    const form = detailEl.querySelector("#selfstart-form");
    if (form) form.hidden = true;
    btn.hidden = true;
    status("ok", tr("selfstart.started", { name: p.name || p.processId, ref: String((res && res.instanceKey) || "") }), [
      { id: "tasks", label: tr("selfstart.toTasks"), href: "#/tasks" },
      { id: "again", label: tr("selfstart.another"), run: () => { state.selected = null; load(); } },
    ]);
  }

  // refused says what an unsuccessful start means for the person. Only a refusal the
  // server stated is a refusal; anything else — no answer, a broken connection, an
  // error after the server took the request — may have started the process.
  function refused(p, err, btn) {
    const reload = { id: "reload", label: tr("selfstart.reload"), run: () => { state.selected = null; load(); } };
    switch (err.status) {
      case 400:
        btn.disabled = false;
        status("err", tr("selfstart.invalid", { error: err.message }));
        return;
      case 401:
        status("err", tr("selfstart.session"), [{ id: "login", label: tr("selfstart.signIn"), run: () => location.reload() }]);
        return;
      case 403:
      case 404:
        status("err", tr("selfstart.revoked"), [reload]);
        return;
      case 409:
        status("err", tr("selfstart.changed"), [reload]);
        return;
      case 503:
        btn.disabled = false;
        status("err", tr("selfstart.unavailable"));
        return;
      default:
        status("err", tr("selfstart.unknown"), [
          { id: "tasks", label: tr("selfstart.toTasks"), href: "#/tasks" },
          { id: "retry", label: tr("selfstart.retryAnyway"), run: () => { btn.disabled = false; status("info", ""); } },
        ]);
    }
  }

  async function load() {
    listEl.setAttribute("aria-busy", "true");
    try {
      const page = await api("GET", "/api/v1/me/startable-processes");
      state.procs = (page && Array.isArray(page.items)) ? page.items : [];
      SELF_START = { checked: true, available: state.procs.length > 0 };
      if (!state.procs.some((p) => p.key === state.selected)) state.selected = null;
      renderList();
      renderDetail();
    } catch (e) {
      listEl.setAttribute("aria-busy", "false");
      if (e.status === 401) {
        listEl.innerHTML = `<li class="tasks-empty err">${esc(tr("selfstart.session"))}</li>`;
        return;
      }
      listEl.innerHTML = `<li class="tasks-empty err">${esc(tr("selfstart.loadFailed", { error: e.message }))}</li>`;
    }
  }
  view.querySelector("#selfstart-refresh").addEventListener("click", load);
  await load();
}

// startGroups buckets the Start view's processes by the application each was
// deployed under, named as the listing names it (applicationName). A process filed
// under no application, or under one the viewer may not see — the listing then
// leaves the name out — goes to "other", which comes last. Applications sort by
// name, since that is what a person scans for; the processes keep the order given.
//
// The viewer's favourites (process ids) come first, as a group of their own. A
// favourite stays in its application's group too: the favourites are a shortcut, and
// an application's group that lost a process whenever somebody starred it would
// no longer say what the application offers.
function startGroups(procs, favourites) {
  const byId = new Map();
  for (const p of procs) {
    const id = p.applicationName && p.projectId ? "app:" + p.projectId : "other";
    if (!byId.has(id)) byId.set(id, { id, label: id === "other" ? tr("start.group.other") : p.applicationName, procs: [] });
    byId.get(id).procs.push(p);
  }
  const groups = [...byId.values()].sort((a, b) =>
    (a.id === "other") - (b.id === "other") || a.label.localeCompare(b.label));
  const favs = procs.filter((p) => favourites && favourites.has(p.processId));
  return favs.length ? [{ id: "fav", label: tr("start.group.favourites"), procs: favs }, ...groups] : groups;
}

// The groups a viewer closed on the Start view, remembered in this browser like the
// inbox's list width, and the processes starred there when nobody is signed in — a
// signed-in person's stars are kept on the server. Both are sets of strings, group ids
// and process ids, kept as a JSON array under one key each.
const START_COLLAPSED_KEY = "atlas.start.collapsed";
const START_FAVOURITES_KEY = "atlas.start.favourites";

function loadStartSet(key) {
  try {
    const ids = JSON.parse(localStorage.getItem(key) || "[]");
    return new Set(Array.isArray(ids) ? ids.filter((x) => typeof x === "string") : []);
  } catch { return new Set(); }
}

function saveStartSet(key, ids) {
  try { localStorage.setItem(key, JSON.stringify([...ids])); } catch { /* nothing to remember it with */ }
}

// viewSwitchedOff is what a bookmark into the catalogue's views opens on a server that
// switched the area off: the reason, in words, instead of a view whose every call
// answers 404 and reads as something broken.
function viewSwitchedOff() {
  view.innerHTML = `
    <div class="card empty">
      <h1>Switched off</h1>
      <p class="muted">The shop, the catalogue, the orders and the inventory are switched off on this server (--catalogue=false). Nothing stored was removed; an administrator turns them back on at the next start.</p>
      <a class="btn ghost" href="#/console">Back to Console</a>
    </div>`;
}

function viewComingSoon(appId) {
  const name = (APPS.find((a) => a.id === appId) || {}).name || "This app";
  view.innerHTML = `
    <div class="card empty">
      <h1>${esc(name)}</h1>
      <p class="muted">${esc(name)} is on the atlas roadmap and isn't part of this build yet.</p>
      <a class="btn ghost" href="#/console">Back to Console</a>
    </div>`;
}

// ---------- Data ----------
// The information model is the answer to what BPMN leaves open. A <dataObject> is
// scoped to one process definition, and its itemSubjectRef points at a type the
// specification deliberately does not describe — so two processes that both handle
// an order share a five-letter string and nothing else. These views author the
// missing half: a UML class-diagram subset, owned by a process application, that
// itemSubjectRef resolves against (ADR-0230).
//
// Why a class diagram and not an entity-relationship one: an ERD's vocabulary is
// storage — entities, columns, foreign keys — and where a datum is persisted is the
// data store's question, settled per store. A class diagram says what an Order *is*
// without saying where it lives. It also brings the split this area's two tabs are:
// UML already distinguishes the class diagram (types) from the object diagram
// (actual instances), which is exactly Atlas's design-time/run-time line.
async function viewInfoModels() {
  view.innerHTML = `<p class="muted">Loading information models…</p>`;

  let models, applications;
  try {
    [models, applications] = await Promise.all([
      api("GET", "/api/v1/infomodel/models"),
      api("GET", "/api/v1/applications"),
    ]);
  } catch (e) {
    view.innerHTML = `<div class="card empty"><h1>Data</h1><p>${esc(e.message)}</p></div>`;
    return;
  }

  const byApplication = new Map(applications.map((app) => [app.id, app]));
  const writable = applications.filter((app) => !app.protected && roleRank(app.myRole) >= 2);
  const canEdit = (m) => {
    const app = byApplication.get(m.applicationId);
    return !!app && !app.protected && roleRank(app.myRole) >= 2;
  };

  const row = (m) => {
    const app = byApplication.get(m.applicationId);
    const actions = [];
    if (canEdit(m)) actions.push(
      { label: "Rename", icon: "✎", act: "rename-im", data: { id: m.id } },
      { sep: true },
      { label: "Delete", icon: "🗑", act: "delete-im", data: { id: m.id }, danger: true },
    );
    return `<tr data-name="${esc(`${m.name} ${app ? app.name : ""}`.toLowerCase())}">
      <td><div class="artifact-name"><span class="chip">UML</span>
        <a href="#/data/m/${encodeURIComponent(m.id)}"><b>${esc(m.name)}</b></a>${starButton("infomodel", m.id)}</div>
        ${m.documentation ? `<div class="muted" style="font-size:12px; padding-left:54px">${esc(markdownToPlain(m.documentation))}</div>` : ""}</td>
      <td>${app ? `<span class="mi-icon">📦</span>${esc(app.name)}
        <a class="dm-link" href="#/data/derived/${encodeURIComponent(app.id)}"
           title="What ${esc(app.name)}'s processes actually carry, read from the processes themselves">as built →</a>
        <a class="dm-link" href="#/data/difference/${encodeURIComponent(app.id)}"
           title="What this model plans that ${esc(app.name)}'s processes do not build yet, and the other way round">difference →</a>`
        : `<span class="muted">Missing application</span>`}</td>
      <td class="muted">${m.classes} ${m.classes === 1 ? "class" : "classes"}</td>
      <td class="muted">${m.associations}</td>
      <td class="muted">r${m.revision}</td>
      <td class="muted" data-sort="${m.updatedAt || 0}">${esc(fmtTime(m.updatedAt))}</td>
      <td class="row-actions">${actions.length ? dropdown("⋯", "icon-btn", actions) : ""}</td>
    </tr>`;
  };

  view.innerHTML = `<div id="im-root">
    <div class="between">
      <div>
        <h1>Information model</h1>
        <p class="muted" style="margin:0">What the data in your processes <i>is</i> — classes, their attributes and
          their business keys — as a UML class diagram shared across every process in an application.</p>
      </div>
      ${writable.length ? `<div style="display:flex; gap:8px; align-items:center">
        <button class="btn ghost" data-act="import-im"
          title="Read a class diagram somebody already drew: atlas's own JSON, or the XMI a UML tool exports">Import…</button>
        <button class="btn ghost" data-act="derived-im"
          title="Read what an application's processes already imply, without modelling anything">As built…</button>
        <button class="btn" data-act="new-im">Create new</button>
      </div>` : ""}
    </div>
    ${applications.length ? "" : `<div class="card empty" style="margin-top:16px">
      <h2>Create an application first</h2>
      <p>An information model belongs to a Process Application and inherits its sharing permissions — which is
         what lets the processes in that application share one vocabulary for their data.</p>
      <a class="btn ghost" href="#/modeler">Open Modeler</a>
    </div>`}
    <div class="card" style="padding:0; margin-top:16px">
      <table data-dt-key="info-models">
        <thead><tr><th>Model</th><th>Application</th><th>Classes</th><th>Associations</th><th>Revision</th><th>Last changed</th><th></th></tr></thead>
        <tbody>${models.map(row).join("") || `<tr><td colspan="7" class="empty">${writable.length
          ? "No information model yet. Create one, then draw the business objects your processes move — an Order, a Customer, a Claim."
          : "No information model is visible to you."}</td></tr>`}</tbody>
      </table>
    </div>
    <div class="card" style="margin-top:16px">
      <h2 style="margin-top:0">Why this exists</h2>
      <p class="muted" style="margin-bottom:8px">BPMN scopes a data object to one process definition, and its
        <code>itemSubjectRef</code> points at a type the specification deliberately leaves opaque. So a model can say
        that <code>order</code> is of type <code>Order</code>, and nothing anywhere says what an <code>Order</code> is
        — or that the <code>Order</code> in another process is the same one.</p>
      <p class="muted" style="margin:0">A class here fills that slot: a name, typed attributes, and a
        <b>business key</b> — the part BPMN has no equivalent for, and the part that makes
        <code>Order#ORD-1</code> the same order in three processes.</p>
    </div>
  </div>`;

  const root = document.getElementById("im-root");
  root.addEventListener("click", async (e) => {
    if (e.target.closest('[data-act="import-im"]')) {
      if (!writable.length) return;
      // The file is chosen first, while the click's user activation is still live: a
      // browser refuses to open a file picker from a task that no longer counts as a
      // gesture, and putting a dialog in front of it costs exactly that.
      const file = await pickFile(".json,.xml,.xmi,.uml,application/json,application/xml,text/xml");
      if (!file) return;
      let target = writable[0];
      if (writable.length > 1) {
        const picked = await openPickModal({
          title: "Import an information model",
          label: "Application",
          options: writable.map((a) => ({ value: a.id, label: a.name })),
          hint: "The imported model belongs to this application and is shared by every process in it.",
          okLabel: "Continue",
        });
        if (!picked) return;
        target = writable.find((a) => a.id === picked.option.value);
      }
      if (!target) return;
      await runImport({
        app: target, file, api, toast,
        navigate: (id) => { location.hash = `#/data/m/${encodeURIComponent(id)}`; },
      });
      return;
    }
    // "As built" is scoped to an application, not to a model — an application with no
    // model at all is exactly the case it exists for, and that case has no row to
    // hang a link on. Every application is offered, not only the writable ones:
    // reading what a process implies changes nothing.
    if (e.target.closest('[data-act="derived-im"]')) {
      const picked = await openPickModal({
        title: "As built",
        label: "Application",
        options: applications.map((app) => ({ value: app.id, label: app.name })),
        hint: "Read what this application's processes already imply about its data. Nothing is modelled and nothing is written.",
        okLabel: "Read it",
      });
      if (!picked) return;
      location.hash = `#/data/derived/${encodeURIComponent(picked.option.value)}`;
      return;
    }
    const btn = e.target.closest('[data-act="new-im"]');
    if (!btn || !writable.length) return;
    const picked = await openPickModal({
      title: "New information model",
      label: "Application",
      options: writable.map((app) => ({ value: app.id, label: app.name })),
      nameLabel: "Model name",
      nameFor: (app) => `${app.label} data`,
      hint: "The model belongs to this application and is shared by every process in it.",
    });
    if (!picked) return;
    try {
      const created = await api("POST", "/api/v1/infomodel/models", { applicationId: picked.option.value, name: picked.name });
      toast(`${picked.name} created`, "ok");
      location.hash = `#/data/m/${encodeURIComponent(created.id)}`;
    } catch (err) { toast(err.message, "err"); }
  });

  onMenuAction(root, async (act, button) => {
    const id = button.dataset.id;
    const model = models.find((m) => m.id === id);
    if (!model) return;
    if (act === "rename-im") {
      const name = window.prompt("Model name:", model.name);
      if (name == null || !name.trim()) return;
      await api("PUT", `/api/v1/infomodel/models/${encodeURIComponent(id)}`, { name: name.trim() });
      toast("Renamed", "ok");
      return route();
    }
    if (act === "delete-im") {
      if (!window.confirm(`Delete "${model.name}"? The classes and associations in it go with it.`)) return;
      await api("DELETE", `/api/v1/infomodel/models/${encodeURIComponent(id)}`);
      toast("Deleted", "ok");
      return route();
    }
  });
  enhanceViewTables();
}

// viewDataInstances is the same subject one altitude down: not what an Order *is*,
// but which orders are out there right now. UML draws that as an object diagram —
// instances of the classes next door — and this is its list form, which is what an
// operator scans. It groups by the type the BPMN model declared in itemSubjectRef,
// because that string is what the information model will resolve against; joining a
// resolved class, and correlating two instances by business key, are the next slices.
async function viewDataInstances() {
  // The query lives in the URL, so a found datum is a link somebody can send: the
  // object diagram's "this customer is not in this instance" note points here.
  const params = new URLSearchParams((location.hash.split("?")[1] || ""));
  const classFilter = params.get("class") || "";
  const keyFilter = params.get("key") || "";
  const history = params.get("history") === "true";

  view.innerHTML = `<p class="muted">Loading data objects…</p>`;
  const query = new URLSearchParams();
  if (classFilter) query.set("class", classFilter);
  if (keyFilter) query.set("key", keyFilter);
  if (history) query.set("history", "true");

  let index, models;
  try {
    [index, models] = await Promise.all([
      api("GET", "/api/v1/data-objects" + (query.toString() ? "?" + query : "")),
      api("GET", "/api/v1/infomodel/models").catch(() => []),
    ]);
  } catch (e) {
    view.innerHTML = `<div class="card empty"><h1>Data</h1><p>${esc(e.message)}</p></div>`;
    return;
  }
  const rows = (index && index.objects) || [];

  // A declared type that no class in any information model matches is the gap this
  // area exists to close, so it is marked rather than left looking like one that
  // resolves. The join is by name, because that is all itemSubjectRef carries.
  const classNames = new Set();
  await Promise.all((models || []).map(async (m) => {
    try {
      const full = await api("GET", `/api/v1/infomodel/models/${encodeURIComponent(m.id)}`);
      for (const c of full.classes || []) classNames.add(c.name);
    } catch { /* a model we cannot read simply contributes no names */ }
  }));

  const fmtVal = (r) => {
    if (r.kind === "null" || r.value == null) return `<span class="muted"><i>unset</i></span>`;
    if (r.kind === "json") return `<code>${esc(JSON.stringify(r.value))}</code>`;
    return `<code>${esc(String(r.value))}</code>`;
  };
  const goto = (next) => {
    const q = new URLSearchParams();
    if (next.class) q.set("class", next.class);
    if (next.key) q.set("key", next.key);
    if (next.history) q.set("history", "true");
    location.hash = "#/data/instances" + (q.toString() ? "?" + q : "");
  };

  // Grouped by class, and inside a class by business key — because the key is what
  // says two rows are the same datum. Rows whose class declares no identity fall
  // into one unkeyed group rather than pretending each is its own thing.
  const groups = new Map();
  for (const r of rows) {
    const key = r.itemType || "";
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(r);
  }

  const identityBlock = (items) => {
    const keyed = new Map();
    for (const r of items) {
      const k = r.key || "";
      if (!keyed.has(k)) keyed.set(k, []);
      keyed.get(k).push(r);
    }
    return [...keyed.entries()].sort((a, b) => a[0].localeCompare(b[0])).map(([k, list]) => {
      const instances = new Set(list.map((i) => i.instanceKey)).size;
      // The headline: one datum, several instances. It is the sentence the whole
      // information model exists to make sayable.
      const head = k
        ? `<div class="im-key-head"><span class="im-key">⚿ ${esc(k)}</span>
             <span class="muted">${instances} ${instances === 1 ? "instance" : "instances"}</span>
             ${keyFilter ? "" : `<button type="button" class="btn ghost small" data-key="${esc(k)}"
               data-class="${esc(list[0].itemType || "")}" title="Show only this one">Isolate</button>`}</div>`
        : `<div class="im-key-head"><span class="muted im-key none"
             title="This class declares no business key, so nothing says which of these are the same datum">no identity declared</span></div>`;
      return head + `<table>
        <thead><tr><th>Object</th><th>State</th><th>Value</th><th>Process</th><th>Instance</th></tr></thead>
        <tbody>${list.map((r) => `<tr>
          <td><b>${esc(r.name)}</b>${r.isCollection ? ` <span class="do-coll">list</span>` : ""}</td>
          <td>${r.state ? `<span class="do-state">${esc(r.state)}</span>` : `<span class="muted">—</span>`}</td>
          <td>${fmtVal(r)}</td>
          <td class="muted">${esc(r.processId || "—")}</td>
          <td><a href="#/operations/i/${r.instanceKey}" title="Open this instance's Data tab">${r.instanceKey}</a>
            ${r.instanceState && r.instanceState !== "active" ? ` <span class="im-past">${esc(r.instanceState)}</span>` : ""}</td>
        </tr>`).join("")}</tbody>
      </table>`;
    }).join("");
  };

  const groupBlock = ([type, items]) => {
    const resolved = type && classNames.has(type);
    const head = type
      ? `<span class="do-class">${esc(type)}</span>${resolved
        ? `<span class="im-resolved" title="A class of this name is modelled in an information model">modelled</span>`
        : `<span class="im-unresolved" title="No class of this name exists in any information model you can see. Model it so the type means something across processes.">not modelled</span>`}`
      : `<span class="do-class none">untyped</span><span class="im-unresolved"
           title="This data object declares no itemSubjectRef, so nothing says what kind of thing it is.">no declared type</span>`;
    // Each type's card folds under its heading (fold.js), remembered by the type.
    return `<div class="card" style="padding:0; margin-top:16px" data-fold="${esc(type || "-untyped")}">
      <div class="im-group-head"><h2>${head}</h2><span class="muted">${items.length}
        ${items.length === 1 ? "object" : "objects"}</span></div>
      <div class="im-groups">${identityBlock(items)}</div>
    </div>`;
  };

  const ordered = [...groups.entries()].sort((a, b) => (a[0] || "\uffff").localeCompare(b[0] || "\uffff"));
  const filtering = classFilter || keyFilter;
  view.innerHTML = `<div id="di-root">
    <div class="between">
      <div>
        <h1>Data objects${keyFilter ? ` · ⚿ ${esc(keyFilter)}` : ""}</h1>
        <p class="muted" style="margin:0">Which instances carry which data, grouped by the type their model
          declares and by the business key that says two of them are the same one.</p>
      </div>
      <a class="btn neutral" href="#/data">Model →</a>
    </div>
    <div class="card di-filters">
      <label class="di-field"><span>Class</span>
        <input id="di-class" value="${esc(classFilter)}" placeholder="Order" list="di-classes"/></label>
      <datalist id="di-classes">${[...classNames].sort().map((n) => `<option value="${esc(n)}"></option>`).join("")}</datalist>
      <label class="di-field"><span>Business key</span>
        <input id="di-key" value="${esc(keyFilter)}" placeholder="ORD-1"/></label>
      <label class="di-toggle"><input type="checkbox" id="di-history"${history ? " checked" : ""}/>
        <span>Include finished instances</span></label>
      <button class="btn" id="di-apply">Search</button>
      ${filtering || history ? `<button class="btn ghost" id="di-clear">Clear</button>` : ""}
    </div>
    ${rows.length ? ordered.map(groupBlock).join("") : `<div class="card empty" style="margin-top:16px">
      <h2>${filtering ? "Nothing carries that" : "No data objects in flight"}</h2>
      <p>${filtering
        ? `No ${history ? "instance" : "running instance"} carries a data object matching that${history ? "" : " — try including finished instances"}.`
        : "Running instances that carry BPMN data objects show up here. Draw a data object on a process, give an activity a data association to write it, and start an instance."}</p>
      <a class="btn ghost" href="#/operations">Open Operations</a>
    </div>`}
    <p class="muted di-note">Examined ${index.scanned} instance${index.scanned === 1 ? "" : "s"}${history
      ? "" : " — running only"}.${index.truncated
      ? " <b>The sweep stopped before the end</b>, so this is a page and not the whole answer: narrow it with a class or a key."
      : ""}
      ${history ? "" : " A finished instance keeps its data until it is purged; tick the box above to sweep those too."}</p>
  </div>`;

  const root = document.getElementById("di-root");
  const apply = () => goto({
    class: document.getElementById("di-class").value.trim(),
    key: document.getElementById("di-key").value.trim(),
    history: document.getElementById("di-history").checked,
  });
  root.addEventListener("click", (e) => {
    if (e.target.closest("#di-apply")) return apply();
    if (e.target.closest("#di-clear")) return goto({});
    const isolate = e.target.closest("[data-key]");
    if (isolate) return goto({ class: isolate.dataset.class, key: isolate.dataset.key, history });
  });
  root.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && e.target.closest(".di-field")) apply();
  });
  enhanceViewTables();
}

// viewDerivedModel opens the *as built* reading of one application: the classes,
// members and states its processes imply, with nothing modelled by hand
// (ADR-0301). It is the counterpart of
// viewInfoModel, not a mode of it — the two are different statements about the same
// subject, and keeping them apart is the whole point.
async function viewDerivedModel(applicationId) {
  const gen = navGen;
  const mod = await import("./derived-model.js");
  const application = await resolveProject(applicationId);
  if (superseded(gen)) return;
  // Two live diagram-js instances stand on this page, so leaving it has to take them
  // down rather than leave them bound to markup that is gone.
  window.__atlasCleanup = mod.cleanupDerivedModel;
  await mod.mountDerivedModel(view, { api, applicationId, application });
}

// viewModelDifference reads the authored model against what the processes build
// (ADR-0310). It is the
// third reading of one subject, and it is a list rather than a fourth drawing —
// precisely so a reader cannot mistake it for either picture.
async function viewModelDifference(applicationId) {
  const gen = navGen;
  const mod = await import("./model-difference.js");
  const application = await resolveProject(applicationId);
  if (superseded(gen)) return;
  await mod.mountModelDifference(view, { api, applicationId, application });
}

// viewObjectCatalog lists every class of every model the caller can see, and
// viewObjectDetail opens one of them with everywhere it is used
// (ADR-0338). They are the
// vocabulary's own reading: the canvas and the model list are both per document, so
// neither could answer "what else depends on this Order" or show the estate's classes
// together. Both are read-only and both live in one module, because the list's rows and
// the detail's tables say the same things about the same subject.
async function viewObjectCatalog() {
  const mod = await import("./business-objects.js");
  await mod.mountObjectCatalog(view, { api });
}

async function viewObjectDetail(modelId, className) {
  const mod = await import("./business-objects.js");
  await mod.mountObjectDetail(view, { api, modelId, className });
}

// The business architecture (ADR-0305, roadmap B8) lives in its own module, read
// against the catalogue rather than written in English here (ADR-0267): the gap report
// as the landing view with the capability list one tab away, one capability with what
// realizes it and what it measured, and the value streams with their stages.
async function viewCapabilityMap() {
  const mod = await import("./capabilities.js");
  await mod.mountCapabilityMap(view, { api });
}

async function viewCapabilityDetail(key) {
  const mod = await import("./capabilities.js");
  await mod.mountCapabilityDetail(view, { api, toast, key });
}

async function viewValueStreams() {
  const mod = await import("./capabilities.js");
  await mod.mountValueStreams(view, { api });
}

async function viewValueStreamDetail(key) {
  const mod = await import("./capabilities.js");
  await mod.mountValueStreamDetail(view, { api, toast, key });
}

// viewInfoModel opens one model on the class canvas, which lives in its own module
// so the shell stays small.
async function viewInfoModel(id) {
  const mod = await import("./infomodel-editor.js");
  await mod.mountClassDiagram(view, { api, toast, id });
}

// Panorama keeps the Open Exchange XML canonical. The library owns documents;
// its diagram-js viewer is a read-only projection and therefore cannot discard
// unsupported standard content when a model is opened (ADR-0189).
async function viewPanoramaModels() {
  view.innerHTML = `<p class="muted">Loading architecture models…</p>`;

  let models, applications;
  try {
    [models, applications] = await Promise.all([
      api("GET", "/api/v1/panorama/models"),
      api("GET", "/api/v1/applications"),
    ]);
  } catch (e) {
    view.innerHTML = `<div class="card empty"><h1>Panorama</h1><p>${esc(e.message)}</p></div>`;
    return;
  }

  const byApplication = new Map(applications.map((app) => [app.id, app]));
  const writable = applications.filter((app) => !app.protected && roleRank(app.myRole) >= 2);
  const canEdit = (model) => {
    const app = byApplication.get(model.applicationId);
    return !!app && !app.protected && roleRank(app.myRole) >= 2;
  };

  const row = (model) => {
    const app = byApplication.get(model.applicationId);
    const editable = canEdit(model);
    const actions = [
      { label: "Export XML", icon: "↓", href: `/api/v1/panorama/models/${encodeURIComponent(model.id)}/xml` },
    ];
    if (editable) actions.push(
      { label: "Rename", icon: "✎", act: "rename-panorama", data: { id: model.id } },
      { sep: true },
      { label: "Delete", icon: "🗑", act: "delete-panorama", data: { id: model.id }, danger: true },
    );
    return `<tr data-name="${esc(`${model.name} ${app ? app.name : ""}`.toLowerCase())}">
      <td><div class="artifact-name"><span class="chip">ARCHI</span>
        <a href="#/panorama/models/${encodeURIComponent(model.id)}"><b>${esc(model.name)}</b></a>${starButton("panorama", model.id)}</div>
        <div class="muted" style="font-size:12px; padding-left:54px">${esc(model.id)}</div></td>
      <td>${app ? `<span class="mi-icon">📦</span>${esc(app.name)}` : `<span class="muted">Missing application</span>`}</td>
      <td><span class="chip">ArchiMate 3.2</span></td>
      <td class="muted">r${model.revision}</td>
      <td class="muted" data-sort="${model.updatedAt || 0}">${esc(fmtTime(model.updatedAt))}</td>
      <td class="row-actions">${dropdown("⋯", "icon-btn", actions)}</td>
    </tr>`;
  };

  view.innerHTML = `<div id="panorama-root">
    <div class="between">
      <div>
        <h1>Architecture models</h1>
        <p class="muted" style="margin:0">ArchiMate 3.2 models stored as interoperable Open Exchange XML.</p>
      </div>
      ${writable.length ? dropdown("Create new", "btn", [
        { label: "Blank ArchiMate model", icon: "◇", act: "new-panorama" },
        { label: "Import Open Exchange XML…", icon: "📥", act: "import-panorama" },
      ]) : ""}
    </div>
    ${applications.length ? "" : `<div class="card empty" style="margin-top:16px">
      <h2>Create an application first</h2>
      <p>Every architecture model belongs to a Process Application and inherits its sharing permissions.</p>
      <a class="btn ghost" href="#/modeler">Open Modeler</a>
    </div>`}
    <div class="card" style="padding:0; margin-top:16px">
      <table data-dt-key="panorama-models">
        <thead><tr><th>Model</th><th>Application</th><th>Notation</th><th>Revision</th><th>Last changed</th><th></th></tr></thead>
        <tbody>${models.map(row).join("") || `<tr><td colspan="6" class="empty">${writable.length
          ? "No architecture models yet — create a blank model or import Open Exchange XML."
          : "No architecture models are visible to you."}</td></tr>`}</tbody>
      </table>
    </div>
  </div>`;

  const panoramaRoot = document.getElementById("panorama-root");

  const applicationOptions = () => writable.map((app) => ({ value: app.id, label: app.name }));

  const saveImported = async (xml, suggestedName) => {
    const validation = await api("POST", "/api/v1/panorama/validate", xml, true);
    if (!validation.valid) {
      const first = validation.problems && validation.problems[0];
      throw new Error(first ? first.message : "The document is not valid ArchiMate Open Exchange XML");
    }
    if (!writable.length) return;
    const picked = await openPickModal({
      title: "Import architecture model",
      label: "Application",
      options: applicationOptions(),
      nameLabel: "Model name",
      nameFor: () => validation.name || suggestedName || "Architecture model",
      okLabel: "Import",
      hint: "The model belongs to this application and inherits its sharing.",
    });
    if (!picked) return;
    await api("POST", "/api/v1/panorama/models", {
      applicationId: picked.option.value, name: picked.name, notation: "archimate-3.2", xml,
    });
    toast(`${picked.name} imported`, "ok");
    return route();
  };

  onMenuAction(panoramaRoot, async (act, button) => {
    try {
      if (act === "import-panorama") {
        const input = document.createElement("input");
        input.type = "file";
        input.accept = ".xml,.archimate,application/xml,text/xml";
        input.addEventListener("change", async () => {
          const file = input.files && input.files[0];
          if (!file) return;
          try { await saveImported(await file.text(), file.name.replace(/\.(archimate\.)?xml$/i, "")); }
          catch (e) { toast(e.message, "err"); }
        });
        input.click();
      }
      if (act === "new-panorama") {
        if (!writable.length) return;
        const picked = await openPickModal({
          title: "New architecture model",
          label: "Application",
          options: applicationOptions(),
          nameLabel: "Model name",
          nameFor: () => "Application landscape",
          hint: "The model belongs to this application and inherits its sharing.",
        });
        if (!picked) return;
        const identifier = `model-${globalThis.crypto && globalThis.crypto.randomUUID ? globalThis.crypto.randomUUID() : Date.now()}`;
        const xml = `<?xml version="1.0" encoding="UTF-8"?>\n` +
          `<model xmlns="http://www.opengroup.org/xsd/archimate/3.0/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" identifier="${identifier}">\n` +
          `  <name xml:lang="en">${esc(picked.name)}</name>\n</model>\n`;
        await api("POST", "/api/v1/panorama/models", {
          applicationId: picked.option.value, name: picked.name, notation: "archimate-3.2", xml,
        });
        toast(`${picked.name} created`, "ok");
        return route();
      }
      if (act === "rename-panorama") {
        const model = models.find((item) => item.id === button.dataset.id);
        if (!model) return;
        const name = window.prompt("Model name:", model.name);
        if (name == null || !name.trim() || name.trim() === model.name) return;
        await api("PUT", `/api/v1/panorama/models/${encodeURIComponent(model.id)}`, {
          expectedRevision: model.revision, name: name.trim(),
        });
        toast("Architecture model renamed", "ok");
        return route();
      }
      if (act === "delete-panorama") {
        const model = models.find((item) => item.id === button.dataset.id);
        if (!model || !window.confirm(`Delete architecture model “${model.name}”?`)) return;
        await api("DELETE", `/api/v1/panorama/models/${encodeURIComponent(model.id)}`);
        toast("Architecture model deleted", "ok");
        return route();
      }
    } catch (e) {
      toast(e.message, "err");
    }
  });
}

// The Starmap (ADR-0211's derived landscape mesh). Panorama's landing view: it is
// computed from what this server already holds, so it has something to show before
// anybody has modeled anything.
//
// "Starmap" is the name on the page; the record and the code that draws it still say
// landscape and mesh, which is what they are describing. The rename is of the view,
// not of the thing it draws.
//
// With ?release=<application>/<version> it is the release lens (ADR-0495 §4): the same
// renderer, drawing that release's recorded architecture instead of the live landscape.
// The architecture dialog's "Open in Panorama" links here.
//
// Nothing extra is needed to let a reader in who is not a modeler, and that is checked
// rather than assumed: the router gates no route by role. The role on a menu entry
// decides only whether the menus offer it (`offered`), and the server refuses what the
// principal may not read. So the lens opens for whoever followed the link, and the
// release's mesh route answers by the application's viewer scope — the same rule as the
// dialog the link is in. What a non-modeler loses is only the notation table, which is
// already optional to this view, and the Panorama menu entries, which they were never
// offered.
async function viewPanoramaStarmap() {
  const gen = navGen;
  const mod = await import("./panorama-mesh.js");
  if (superseded(gen)) return;
  const query = new URLSearchParams(location.hash.split("?")[1] || "");
  const release = query.get("release");
  // ?node= opens the live starmap on a node of the knowledge graph (Atlas Graph).
  if (release === null) return await mod.mountPanoramaMesh(view, { api, toast, focus: query.get("node") });
  // The version is the last segment, so an application id is read whole whatever it
  // holds; the link encodes it, and URLSearchParams has already decoded it.
  const cut = release.lastIndexOf("/");
  const appID = cut > 0 ? release.slice(0, cut) : "";
  const version = cut > 0 ? Number(release.slice(cut + 1)) : NaN;
  if (!appID || !Number.isInteger(version) || version <= 0) {
    view.innerHTML = `<div class="card empty"><h1>Release</h1>
      <p>This link does not name a release: it needs an application and a version, as
      <code>?release=application/3</code>.</p></div>`;
    return;
  }
  await mod.mountPanoramaMesh(view, { api, toast, source: mod.releaseSource(api, appID, version) });
}

// viewAtlasGraph opens the Atlas Graph (ADR-0591). The route answers whether or not
// the menu offered it, so a bookmark on a server without the engine lands on the page
// that says so rather than on a failure.
async function viewAtlasGraph() {
  const gen = navGen;
  const [mod, info] = await Promise.all([import("./atlas-graph.js"), loadFeatures()]);
  if (superseded(gen)) return;
  await mod.mountAtlasGraph(view, { api, features: { knowledge: info ? info.knowledge === true : FEATURES.knowledge } });
}

async function viewPanoramaEstate() {
  const gen = navGen;
  const mod = await import("./panorama-estate.js");
  if (superseded(gen)) return;
  await mod.mountPanoramaEstate(view, { api, toast });
}

async function viewPanoramaModel(id) {
  const gen = navGen;
  const mod = await import("./panorama-viewer.js");
  if (superseded(gen)) return;
  await mod.mountPanoramaViewer(view, { api, toast, id });
}

// resolveProject looks up a project's display name so the editor can render a
// breadcrumb link back to it. Returns {id, name} or null when the id is empty
// or unknown (a new/ungrouped artifact, or a best-effort lookup that failed —
// in which case the editor just falls back to a Home-only trail).
async function resolveProject(projectId) {
  if (!projectId) return null;
  try {
    const projects = await api("GET", "/api/v1/applications");
    const p = projects.find((x) => x.id === projectId);
    return p ? { id: p.id, name: p.name } : null;
  } catch { return null; }
}

async function viewEditor(key, projectId) {
  const gen = navGen;
  const mod = await import("./editor.js");
  // A deployed version carries the application it was deployed from, and the route
  // that opens one (#/modeler/d/{key}) does not name it. Resolving it here is not
  // cosmetic: without an application there is no information model to read, so a data
  // object's Type field offers no classes, shows no class, and cannot even say that
  // the one typed is unmodelled — it silently degrades to a plain text box, which is
  // exactly what it looked like before there was an information model at all.
  if (!projectId && key != null) {
    try {
      const procs = await api("GET", "/api/v1/processes");
      const d = (procs || []).find((x) => String(x.key) === String(key));
      projectId = (d && d.projectId) || "";
    } catch { /* best-effort, as for a draft: the field falls back to plain text */ }
  }
  const project = await resolveProject(projectId);
  // The mount's own generation guard can't see this wrapper's pre-mount awaits: a
  // superseded wrapper would run the mount to completion and clobber the newer view.
  if (superseded(gen)) return;
  await mod.mountEditor(view, { api, toast, key, projectId, project });
}

async function viewEditorDraft(id) {
  const gen = navGen;
  const mod = await import("./editor.js");
  // A decision authored for one of this diagram's business rule tasks left what it
  // saved behind on the way out; the task adopts it as the editor mounts, which is
  // what keeps the ADR-0062 round trip working now that it is a navigation rather
  // than a window (ADR-0320). One-shot: taking it
  // clears it, so reopening the diagram later does not re-apply it.
  const { takeAdoption } = await import("./dmn-editor.js");
  const adopt = takeAdoption(id);
  // An existing draft carries its own projectId; resolve it so the editor can
  // offer a "back to project" breadcrumb (the route alone doesn't name it).
  let projectId = "";
  try {
    const drafts = await api("GET", "/api/v1/drafts");
    const d = drafts.find((x) => x.processId === id);
    projectId = (d && d.projectId) || "";
  } catch { /* best-effort: fall back to a Home-only crumb */ }
  const project = await resolveProject(projectId);
  if (superseded(gen)) return; // a newer navigation landed during the pre-mount fetches
  // A trip to the form editor from one of this diagram's steps ends here: the element is
  // selected again, and a form saved on the way is linked to it (ADR-0465).
  // Taken this late, after the superseded check, because leaving for a form can itself
  // save the draft under a new id — a navigation of its own, which the form route then
  // overtakes — and that mount must not be the one to consume the trip.
  const { takeFormTrip } = await import("./form-return.js");
  if (superseded(gen)) return;
  const formTrip = takeFormTrip(id);
  await mod.mountEditor(view, { api, toast, draftId: id, projectId, project, adopt, formTrip });
}

// viewDmnEditor mounts the decision editor
// (ADR-0320). refId edits an existing decision; without it a new one is authored,
// filed into projectId. draftId opens a decision that exists only as a draft, which
// has no reference to be addressed by (ADR-0321). forTask is the
// {processId, elementId} of the business rule task the author pressed "＋ New
// decision" on, which decides where back goes and whose task adopts what is saved to
// the model.
async function viewDmnEditor({ refId, draftId, projectId, forTask } = {}) {
  const gen = navGen;
  const mod = await import("./dmn-editor.js");
  if (superseded(gen)) return; // don't mount over a newer view after the dynamic import
  await mod.mountDmnEditor(view, { api, toast, refId, draftId, projectId, forTask });
}

// generateFor, when given, is the {processId, elementId} the "＋ New form" door on a
// step carried here: the editor opens its generator on that step rather than asking
// the author to say again what pressing that door already said
// (ADR-0260). from, when given, is the {draftId, elementId} the
// Modeler's form doors left from, which is where back goes and whose element links
// what is saved (ADR-0465).
async function viewFormEditor(formId, projectId, generateFor, from) {
  const gen = navGen;
  const mod = await import("./form-editor.js");
  if (superseded(gen)) return; // don't mount over a newer view after the dynamic import
  await mod.mountFormEditor(view, { api, toast, formId, projectId, generateFor, from });
}

async function viewLive(key, instance) {
  const mod = await import("./editor.js");
  // apiRaw rides along for X-Archive-State on the panel's instance search: the rows
  // it marks are answered from the exported log rather than this store, and that is a
  // header. Pagination is not — it is in the body now
  // (ADR-0378).
  await mod.mountLive(view, { api, apiRaw, toast, key, instance, mayUse });
}

async function viewCollaboration(key) {
  const mod = await import("./editor.js");
  await mod.mountCollaboration(view, { api, toast, key });
}

async function viewInstanceReplay(key) {
  const mod = await import("./editor.js");
  await mod.mountInstanceReplay(view, { api, toast, key, mayUse });
}

// ---------- Router ----------
// viewDmnViewer renders a referenced DMN model: its decision requirements graph
// (decisions, input data, and the requirements between them) drawn read-only from
// the graph the embedded engine exposes, with an Edit button that opens the
// embedded dmn-js editor (ADR-0062) on the same model. The SVG itself is a
// picture, not an edit surface — editing happens in the modeler overlay, and on
// save the view re-renders from the updated model.
async function viewDmnViewer(refId) {
  const gen = navGen;
  view.innerHTML = `<div class="card"><p class="muted">Loading decision model…</p></div>`;
  let g, ref = null;
  try {
    // The graph carries no model handle, so the reference is fetched alongside it
    // to know which model the Edit button should open.
    const [graph, refs] = await Promise.all([
      api("GET", `/api/v1/dmnrefs/${encodeURIComponent(refId)}/graph`),
      api("GET", "/api/v1/dmnrefs").catch(() => []),
    ]);
    g = graph;
    ref = (refs || []).find((r) => r.id === refId) || null;
  } catch (e) {
    if (superseded(gen)) return;
    view.innerHTML = `<div class="card empty"><h1>Could not load model</h1><p class="muted">${esc(e.message)}</p></div>`;
    return;
  }
  if (superseded(gen)) return; // navigated away while the graph loaded
  const title = g.modelName || (ref && ref.name) || "DMN model";
  // Back link mirrors a process/form opened from a project: return to the owning
  // project (resolved from the ref's projectId) rather than the Modeler home, so
  // the operator lands where they came from. Ungrouped models keep "← Modeler".
  const projId = (ref && ref.projectId) || "";
  const back = projId
    ? `<a href="#/modeler/p/${encodeURIComponent(projId)}" id="dmn-back">← Project</a>`
    : `<a href="#/modeler" id="dmn-back">← Modeler</a>`;
  const resolveBack = async () => {
    if (!projId) return;
    try {
      const projects = await api("GET", "/api/v1/applications");
      const p = (projects || []).find((x) => x.id === projId);
      const el = document.getElementById("dmn-back");
      if (p && el && !superseded(gen)) el.textContent = `← ${p.name}`;
    } catch { /* keep the generic "← Project" label, which still links correctly */ }
  };
  const editBtn = ref && ref.modelRef
    ? `<button class="btn" id="dmn-edit" title="Edit this decision in atlas">Edit</button>` : "";
  // Edit navigates to the decision editor's own page; coming back re-renders this
  // viewer from the stored model. Also resolves the back link's project name.
  const wireEdit = () => {
    const b = document.getElementById("dmn-edit");
    if (b) b.addEventListener("click", () => {
      editDmnRef({ id: ref.id, modelRef: ref.modelRef, projectId: ref.projectId || "", name: ref.name });
    });
    resolveBack();
  };
  if (!g.valid) {
    view.innerHTML = `<div class="card">${back}
      <div class="between"><h1>${esc(title)}</h1><div class="row">${editBtn}</div></div>
      <p class="muted">${g.resolved ? "This model has errors and can't be shown:" : "This reference doesn't resolve to a temis model."}</p>
      <pre class="muted" style="white-space:pre-wrap">${esc(g.message || "unavailable")}</pre></div>`;
    wireEdit();
    return;
  }
  view.innerHTML = `<div class="card">${back}
    <div class="between">
      <h1>${esc(title)} <span class="muted" style="font-size:14px;font-weight:normal">· DMN view</span></h1>
      <div class="row">${editBtn}</div>
    </div>
    <div id="dmn-canvas" style="overflow:auto;border:1px solid #e5e7eb;border-radius:10px;background:var(--diagram-bg);padding:8px">${renderDrgSvg(g)}</div>
    <p class="muted" style="font-size:12px">This decision can be edited in atlas (<b>Edit</b>) or used from a business rule task through the Modeler's decision picker.</p></div>`;
  wireEdit();
}

// The decision requirements graph is drawn by decision-graph.js — one renderer,
// shared with the Operations decision modal, so a decision is the same picture
// whether it is being designed or being accounted for.

// setTitle sets the browser tab / history title with the distinctive part first, so
// several open Atlas tabs are told apart at a glance. "" falls back to plain "atlas".
function setTitle(label) {
  document.title = label ? `${label} · atlas` : "atlas";
}

// routeTitle derives a tab title from the route alone (set immediately on navigation).
// Views with a dynamic subject — a diagram, an instance, a decision — refine it once
// their data loads (see setTitle calls in the editor/live/replay mounts).
// viewRepository is the community repository gallery (ADR-0081): browse the
// curated catalog of workers, service tasks and script tasks and install one
// into this server's template store. The trust split is the load-bearing UI
// signal — a data-only worker/service task installs in one click ("Data only"),
// while a script task carries code, so it reads "Runs code" and installs through a
// review affordance (and is admin-gated server-side). No secret ever travels in a
// shared package.
async function viewRepository() {
  view.innerHTML = `
    <div class="between">
      <h1>Repository</h1>
      <button class="btn neutral" id="repo-refresh" title="Reload the repository catalog">Refresh</button>
    </div>
    <p class="muted">Workers, service tasks and scripts the community already built,
    packaged as element templates. Installing one keeps its template on this server;
    applying it to a task in the Modeler is not built yet (ADR-0212). Data-only workers install in a click; a script task carries code, so it
    is imported for review. Credentials never travel in a shared package — you connect
    those on your server.</p>
    <div class="ops-toolbar">
      <input id="repo-q" class="filter-input" type="search" placeholder="Search workers, tasks and scripts…" aria-label="Search the repository">
      <div class="seg" id="repo-kinds" role="tablist">
        <button class="active" data-kind="" role="tab" title="Show all packages">All</button>
        <button data-kind="connector" role="tab" title="Show workers only">Workers</button>
        <button data-kind="service-task" role="tab" title="Show service tasks only">Service tasks</button>
        <button data-kind="script-task" role="tab" title="Show script tasks only">Script tasks</button>
      </div>
    </div>
    <div id="repo-grid" class="repo-grid"><div class="card empty">Loading…</div></div>`;

  const grid = document.getElementById("repo-grid");
  // The catalog's own "connector" kind keeps its spelling — a package authored
  // elsewhere carries it — but what an operator reads is the Worker vocabulary.
  const kindLabel = { "connector": "Worker", "service-task": "Service task", "script-task": "Script task" };
  let packages = [];
  let installed = new Set();
  let kind = "";

  const render = () => {
    const q = document.getElementById("repo-q").value.trim().toLowerCase();
    const list = packages.filter((p) => {
      if (kind && p.kind !== kind) return false;
      if (q && !(`${p.title} ${p.description} ${p.author}`).toLowerCase().includes(q)) return false;
      return true;
    });
    if (!list.length) {
      grid.innerHTML = `<div class="card empty">Nothing matches. Try another term or tab.</div>`;
      return;
    }
    grid.innerHTML = list.map((p) => {
      const isInstalled = installed.has(p.id);
      const trust = p.carriesCode
        ? '<span class="pill warn"><span class="dot"></span>Runs code</span>'
        : '<span class="pill ok"><span class="dot"></span>Data only</span>';
      const action = isInstalled
        ? `<button class="btn ghost danger" data-act="uninstall" data-id="${esc(p.id)}" title="Remove this template from your server">Remove</button>`
        : p.carriesCode
          ? `<button class="btn neutral" data-act="install" data-id="${esc(p.id)}" title="Review the code, then install this template">Review &amp; install</button>`
          : `<button class="btn" data-act="install" data-id="${esc(p.id)}" title="Install this template on this server">Install</button>`;
      const installedTag = isInstalled ? '<span class="pill ok"><span class="dot"></span>Installed</span>' : "";
      return `<div class="repo-card card">
        <div class="repo-head">
          <div class="repo-title">
            <h3>${esc(p.title)}</h3>
            <div class="muted repo-author">${esc(p.author)}</div>
          </div>
          <span class="chip">${esc(kindLabel[p.kind] || p.kind)}</span>
        </div>
        <p class="repo-desc">${esc(p.description)}</p>
        <div class="repo-meta">
          <span class="chip">v${esc(p.version)}</span>
          <span class="chip">Atlas ${esc(p.engineCompat)}</span>
          ${trust}
          ${installedTag}
        </div>
        <div class="repo-foot">${action}</div>
      </div>`;
    }).join("");
  };

  const load = async () => {
    grid.innerHTML = `<div class="card empty">Loading…</div>`;
    try {
      const [pkgs, inst] = await Promise.all([
        api("GET", "/api/v1/repository/packages"),
        api("GET", "/api/v1/repository/installed"),
      ]);
      packages = pkgs || [];
      installed = new Set((inst || []).map((r) => r.id));
      render();
    } catch (e) {
      grid.innerHTML = `<div class="card empty">${esc(e.message)}</div>`;
    }
  };

  grid.addEventListener("click", async (e) => {
    const btn = e.target.closest("button[data-act]");
    if (!btn) return;
    const id = btn.dataset.id;
    const pkg = packages.find((p) => p.id === id);
    const name = pkg ? pkg.title : "Package";
    btn.disabled = true;
    try {
      if (btn.dataset.act === "install") {
        const res = await api("POST", `/api/v1/repository/packages/${encodeURIComponent(id)}/install`);
        installed.add(id);
        toast(res && res.reviewRequired ? `${name} imported for review` : `${name} installed`, "ok");
      } else {
        await api("DELETE", `/api/v1/repository/installed/${encodeURIComponent(id)}`);
        installed.delete(id);
        toast(`${name} removed`, "ok");
      }
      render();
    } catch (err) {
      toast(err.message, "err");
      btn.disabled = false;
    }
  });

  document.getElementById("repo-q").addEventListener("input", render);
  document.getElementById("repo-kinds").addEventListener("click", (e) => {
    const b = e.target.closest("button[data-kind]");
    if (!b) return;
    kind = b.dataset.kind;
    document.querySelectorAll("#repo-kinds button").forEach((x) => x.classList.toggle("active", x === b));
    render();
  });
  document.getElementById("repo-refresh").addEventListener("click", load);
  await load();
}

function routeTitle(path) {
  const opsInst = path.match(/^#\/operations\/i\/(\d+)$/);
  if (opsInst) return `Instance ${opsInst[1]} · Operations`;
  const rules = [
    [/^#\/(console)?$/, "Console"],
    [/^#\/console\/engine$/, "Engine · Console"],
    [/^#\/console\/logs$/, "Logs · Console"],
    [/^#\/console\/backup$/, "Backup · Console"],
    [/^#\/console\/org$/, "Organization · Console"],
    [/^#\/console\/workers$/, "Workers · Console"],
    [/^#\/console\/events$/, "Events · Console"],
    [/^#\/console\/content-sources$/, "Content sources · Console"],
    [/^#\/operations\/event-log$/, "Event log · Operations"],
    [/^#\/operations\/environment$/, "Environment values · Operations"],
    [/^#\/console\/api-tokens$/, "API tokens · Console"],
    [/^#\/console\/connections/, "Connected accounts · Console"],
    [/^#\/console\/connected-systems/, "Connected systems · Console"],
    [/^#\/console\/start-grants/, "Start grants · Console"],
    [/^#\/console\/approvals$/, "Approvals · Console"],
    [/^#\/console\/security$/, "Security · Console"],
    [/^#\/modeler\/new/, "New diagram · Modeler"],
    [/^#\/modeler\/form\/new/, "New form · Modeler"],
    [/^#\/modeler\/form\//, "Form · Modeler"],
    [/^#\/modeler\/dmn\//, "Decision · Modeler"],
    [/^#\/modeler\/(d|draft)\//, "Diagram · Modeler"],
    [/^#\/modeler\/p\//, "Project · Modeler"],
    [/^#\/modeler\/repository$/, "Repository · Modeler"],
    [/^#\/modeler$/, "Modeler"],
    [/^#\/tasks\/start$/, "Start a process · Tasks"],
    [/^#\/tasks\/t\//, "Task · Tasks"],
    [/^#\/tasks$/, "Tasks"],
    [/^#\/operations\/decisions\//, "Decision · Operations"],
    [/^#\/operations\/decisions$/, "Decisions · Operations"],
    [/^#\/operations\/c\//, "Collaboration · Operations"],
    [/^#\/operations\/interactions\//, "Interactions · Operations"],
    [/^#\/operations\/p\//, "Live view · Operations"],
    [/^#\/operations$/, "Instances · Operations"],
    [/^#\/data\/instances$/, "Instances · Data"],
    [/^#\/data\/objects\/.+/, "Business object · Data"],
    [/^#\/data\/objects$/, "Business objects · Data"],
    [/^#\/data\/m\//, "Class diagram · Data"],
    [/^#\/data$/, "Model · Data"],
    [/^#\/panorama\/starmap$/, "Starmap · Panorama"],
    [/^#\/panorama\/models\//, "Architecture view · Panorama"],
    [/^#\/panorama$/, "Models · Panorama"],
  ];
  for (const [re, label] of rules) if (re.test(path)) return label;
  return "";
}

async function route() {
  // Any navigation closes the app switcher and tears down an editor/live view.
  document.getElementById("drawer").hidden = true;
  document.getElementById("scrim").hidden = true;
  if (window.__atlasCleanup) { try { window.__atlasCleanup(); } catch { /* ignore */ } }
  navGen++; // supersede any view handler still awaiting from a previous navigation
  // The FEEL assistant's top-bar button is offered to whoever may use its routes; this
  // is the first point after boot at which the principal is known.
  const feelBtn = document.getElementById("feel-assistant-btn");
  if (feelBtn) feelBtn.hidden = !mayUse("modeler");

  const hash = location.hash || "#/console";
  // #/console/connectors is the pre-ADR-0203 spelling of the Workers page. A
  // bookmark or an old link still resolves, by rewriting the hash rather than by
  // carrying a second route: one page, one name, and the old URL lands on it.
  if (/^#\/console\/connectors\b/.test(hash)) {
    location.replace(hash.replace("#/console/connectors", "#/console/workers"));
    return;
  }
  // #/panorama/landscape is the view's previous name. Same rewrite, same reason: it
  // is one page under one name, and every bookmark, saved link and pasted URL from
  // before the rename lands on it.
  if (/^#\/panorama\/landscape\b/.test(hash)) {
    location.replace(hash.replace("#/panorama/landscape", "#/panorama/starmap"));
    return;
  }
  const [path, arg] = [hash.replace(/\?.*$/, ""), hash];
  let appId = "console";

  if (path.startsWith("#/modeler")) appId = "modeler";
  else if (path.startsWith("#/tasks")) appId = "tasks";
  else if (path.startsWith("#/operations")) appId = "operations";
  else if (path.startsWith("#/panorama") || path === "#/graph") appId = "panorama";
  else if (path.startsWith("#/data")) appId = "data";
  else if (path.startsWith("#/catalog")) appId = "catalog";

  // Gate the whole app behind login when enforcement is on and no session is
  // active. Auth off (the default) skips this entirely.
  if (!AUTH.loaded) await loadAuth();
  if (AUTH.enabled && !AUTH.user) {
    document.getElementById("app-name").textContent = "atlas";
    document.getElementById("app-symbol").innerHTML = ""; // no app is open yet
    document.getElementById("topnav").innerHTML = "";
    paintApps(); // nobody is signed in, so nobody holds a role: the drawer says so too
    document.getElementById("mobile-more").hidden = true;
    syncIncidentBadge(""); // the login screen has no nav to badge, and must not poll
    stopPresence(); // and nobody to be present: a logged-out tab reports nothing
    updateAccount();
    return viewLogin();
  }

  startPresence(); // signed in, so this tab is somebody being here (presence.go)
  if (!FEATURES.loaded) await loadFeatures(); // before the menus are painted from it
  if (AUTH.user) loadLinking(); // not awaited: it only decides one entry of a closed menu
  // Awaited once per identity: it decides whether Start is in the menus painted next.
  if (AUTH.user && !SELF_START.checked) await loadSelfStart();
  setChrome(appId, path);
  setTitle(routeTitle(path));
  // A mark and a visit belong to an account, so both wait for somebody signed in.
  setShortcutsEnabled(!!AUTH.user);
  noteDiagramOpened(path);
  updateAccount();
  window.scrollTo(0, 0);

  try {
    if (isCatalogueRoute(path) && !FEATURES.catalogue) return viewSwitchedOff();
    if (path === "#/" || path === "#/console") return await viewConsoleDashboard();
    if (path === "#/console/engine") return await viewConsoleEngine();
    if (path === "#/console/logs") return await viewConsoleLogs();
    if (path === "#/console/backup") return await viewConsoleBackup();
    if (path === "#/console/org") return await viewConsoleOrg();
    if (path === "#/console/workers") return await viewConsoleWorkers();
    if (path === "#/console/secrets") return await viewConsoleSecrets();
    if (path === "#/console/ai-access") {
      const gen = navGen;
      return await viewAIAccess({ api, toast, view, isSuperseded: () => superseded(gen) });
    }
    if (path === "#/console/api-tokens") {
      const gen = navGen;
      const { viewAPITokens } = await import("./apitokens.js");
      return await viewAPITokens({ api, toast, view, isSuperseded: () => superseded(gen) });
    }
    if (path === "#/console/connections") {
      const gen = navGen;
      const { viewConnections } = await import("./connections.js");
      return await viewConnections({ api, toast, view, isSuperseded: () => superseded(gen), canConfigure: mayUse("admin") });
    }
    if (path === "#/console/connected-systems") {
      const gen = navGen;
      const { viewConnectedSystems } = await import("./connectedsystems.js");
      return await viewConnectedSystems({ api, toast, view, isSuperseded: () => superseded(gen) });
    }
    if (path === "#/console/start-grants") {
      const gen = navGen;
      const { viewStartGrants } = await import("./startgrants.js");
      return await viewStartGrants({ api, view, isSuperseded: () => superseded(gen),
        isAdmin: mayUse("admin"), authEnabled: AUTH.enabled });
    }
    if (path === "#/console/approvals") {
      const gen = navGen;
      const { viewApprovals } = await import("./approvals.js");
      return await viewApprovals({ api, toast, view, isSuperseded: () => superseded(gen),
        signedIn: !!(AUTH.enabled && AUTH.user), canOperate: mayUse("operator") });
    }
    if (path === "#/console/security") {
      const gen = navGen;
      const { viewSecurity } = await import("./security.js");
      return await viewSecurity({ api, toast, view, isSuperseded: () => superseded(gen),
        onLinkingChanged: () => loadLinking(true) });
    }
    if (path === "#/console/audit") return await viewConsoleAudit();
    if (path === "#/console/content-sources") {
      const gen = navGen;
      const { viewContentSources } = await import("./content-sources.js");
      return await viewContentSources({ api, toast, view, isSuperseded: () => superseded(gen) });
    }
    if (path === "#/console/settings") return await renderDisplaySettings(view, { api, toast });
    if (path === "#/console/events") {
      const gen = navGen;
      const { viewEvents } = await import("./events.js");
      return await viewEvents({ api, view, isSuperseded: () => superseded(gen) });
    }
    if (path === "#/catalog/reporting") {
      const { viewDeliveryReport } = await import("./deliveryreport.js");
      return viewDeliveryReport({ api, view });
    }
    if (path === "#/catalog/building-blocks") {
      const gen = navGen;
      const { viewBuildingBlocks } = await import("./buildingblocks.js");
      return await viewBuildingBlocks({ api, toast, view, isSuperseded: () => superseded(gen) });
    }
    if (path === "#/catalog") {
      const gen = navGen;
      const { viewCatalogs } = await import("./catalog-admin.js");
      return await viewCatalogs({ api, toast, view, isSuperseded: () => superseded(gen) });
    }
    // A catalogue, one of its tabs, or one product in it: #/catalog/c/<id>/<tab> opens
    // the page on that tab (catalog-admin.js catalogTabs), and #/catalog/c/<id>/p/<product>
    // on the products tab with that product's editor open, which is where a match on the
    // list of catalogues leads. A tab the page does not draw opens its first one.
    const cd = path.match(/^#\/catalog\/c\/([^/]+)(?:\/(?!p\/)([a-z]+))?(?:\/p\/([^/]+))?$/);
    if (cd) {
      const gen = navGen;
      const { viewCatalogDetail } = await import("./catalog-admin.js");
      // me travels with the context because one card on that page is the owner's
      // alone (ADR-0071): an editor may change the catalogue and not who else can.
      return await viewCatalogDetail({
        api, apiBytes, toast, view, isSuperseded: () => superseded(gen),
        me: AUTH.user, enforced: AUTH.enabled,
      }, decodeURIComponent(cd[1]), cd[3] ? decodeURIComponent(cd[3]) : "", cd[2] || "");
    }
    if (path === "#/modeler") return await viewModelerHome();
    if (path === "#/modeler/repository") return await viewRepository();
    const pd = path.match(/^#\/modeler\/p\/([^/]+)(?:\/(artifacts|deployments|constants))?$/);
    if (pd) return await viewProjectDetail(decodeURIComponent(pd[1]), pd[2] || "artifacts");
    const dnew = path.match(/^#\/modeler\/new(?:\/p\/(.+))?$/);
    // A new diagram, form or decision is created inside an application, so an address
    // that names none asks for one first (ADR-0544).
    if (dnew && !dnew[1]) return await routeIntoApplication(path, "#/modeler/new", tr("application.pick.titleDiagram"));
    if (dnew) return await viewEditor(null, dnew[1] ? decodeURIComponent(dnew[1]) : "");
    if (/^#\/modeler\/form\/new(?!\/p\/)/.test(path)) {
      return await routeIntoApplication(path, "#/modeler/form/new", tr("application.pick.titleForm"));
    }
    if (/^#\/modeler\/dmn\/new(?!\/p\/)/.test(path)) {
      return await routeIntoApplication(path, "#/modeler/dmn/new", tr("application.pick.titleDecision"));
    }
    // A form editor reached from a step in a diagram carries the way back as a
    // /from/{draft}/{element} tail (ADR-0465). It is
    // taken off before the form routes below are matched, so each keeps the shape it
    // had, and handed to whichever of them matches.
    let formPath = path;
    let formFrom = null;
    const ftail = path.match(/^(#\/modeler\/form\/.+)\/from\/([^/]+)\/([^/]+)$/);
    if (ftail) {
      formPath = ftail[1];
      formFrom = { draftId: decodeURIComponent(ftail[2]), elementId: decodeURIComponent(ftail[3]) };
    }
    const fnew = formPath.match(/^#\/modeler\/form\/new(?:\/p\/([^/]+))?$/);
    if (fnew) return await viewFormEditor(null, fnew[1] ? decodeURIComponent(fnew[1]) : "", null, formFrom);
    // A new form for a named step: the Modeler's "＋ New form" on a user task carries
    // the process and the element, and on a start event the process alone — which is
    // the start-form case, where the form is for the process itself. A diagram filed
    // under an application names it too, so the form is filed where its process is
    // (ADR-0465, amendment 2026-10-20).
    const ffor = formPath.match(/^#\/modeler\/form\/new(?:\/p\/([^/]+))?\/for\/([^/]+)(?:\/([^/]+))?$/);
    if (ffor) {
      return await viewFormEditor(null, ffor[1] ? decodeURIComponent(ffor[1]) : "", {
        processId: decodeURIComponent(ffor[2]),
        elementId: ffor[3] ? decodeURIComponent(ffor[3]) : "",
      }, formFrom);
    }
    const fe = formPath.match(/^#\/modeler\/form\/e\/(.+)$/);
    if (fe) return await viewFormEditor(decodeURIComponent(fe[1]), "", null, formFrom);
    const dm = path.match(/^#\/modeler\/draft\/(.+)$/);
    if (dm) return await viewEditorDraft(decodeURIComponent(dm[1]));
    // The decision editor, before the viewer below: "new" and "e/…" would otherwise
    // be read as reference ids by its catch-all
    // (ADR-0320). The /for/… tail is the shape
    // ADR-0260 gave "Create a new form" pressed on a step — here it is "＋ New
    // decision" pressed on a business rule task, and it is what sends the author
    // back to that diagram.
    const dnewdec = path.match(/^#\/modeler\/dmn\/new(?:\/p\/([^/]+))?(?:\/for\/([^/]+)\/([^/]+))?$/);
    if (dnewdec) {
      return await viewDmnEditor({
        projectId: dnewdec[1] ? decodeURIComponent(dnewdec[1]) : "",
        forTask: dnewdec[3]
          ? { processId: decodeURIComponent(dnewdec[2]), elementId: decodeURIComponent(dnewdec[3]) }
          : null,
      });
    }
    const dedit = path.match(/^#\/modeler\/dmn\/e\/([^/]+)(?:\/for\/([^/]+)\/([^/]+))?$/);
    if (dedit) {
      return await viewDmnEditor({
        refId: decodeURIComponent(dedit[1]),
        forTask: dedit[3]
          ? { processId: decodeURIComponent(dedit[2]), elementId: decodeURIComponent(dedit[3]) }
          : null,
      });
    }
    // A decision draft has no reference to be addressed by, so it is addressed by
    // itself (ADR-0321). Before the viewer's catch-all, like its
    // siblings.
    const ddraft = path.match(/^#\/modeler\/dmn\/d\/([^/]+)(?:\/for\/([^/]+)\/([^/]+))?$/);
    if (ddraft) {
      return await viewDmnEditor({
        draftId: decodeURIComponent(ddraft[1]),
        forTask: ddraft[3]
          ? { processId: decodeURIComponent(ddraft[2]), elementId: decodeURIComponent(ddraft[3]) }
          : null,
      });
    }
    const dv = path.match(/^#\/modeler\/dmn\/(.+)$/);
    if (dv) return await viewDmnViewer(decodeURIComponent(dv[1]));
    const m = path.match(/^#\/modeler\/d\/(\d+)$/);
    if (m) return await viewEditor(Number(m[1]));
    if (path === "#/tasks") return await viewTasks();
    // Operators keep their Start view; everybody else gets the processes granted to
    // them (ADR-0516). Which one is a navigation choice — both views' calls are
    // authorized by the server on their own.
    if (path === "#/tasks/start") return mayUse("operator") ? await viewStartProcess() : await viewSelfStart();
    // A single task can be deep-linked (…/t/{jobKey}) — the Operations live view
    // links a running instance's active user task straight to its form here, so an
    // operator jumps from "where is the token" to "work the task" in one click.
    const tk = path.match(/^#\/tasks\/t\/(\d+)$/);
    if (tk) return await viewTasks(Number(tk[1]));
    if (path === "#/operations") return await viewInstances();
    if (path === "#/operations/incidents") {
      // MFE2: a bounded, read-only cause-first view on phones and tablets.
      // Desktop Operations retains all its existing remediation controls.
      if (window.matchMedia("(max-width: 800px), (max-width: 1100px) and (pointer: coarse)").matches) {
        const gen = navGen;
        const { viewMobileIncidentTriage } = await import("./mfe2-triage.js");
        if (superseded(gen)) return;
        return await viewMobileIncidentTriage({
          api, view, t: tr, fmtRaised, canOperate: mayUse("operator"),
          isSuperseded: () => superseded(gen),
        });
      }
      return await viewIncidents();
    }
    if (path === "#/operations/workers") return await viewWorkers();
    if (path === "#/operations/outbox") return await viewMailOutbox();
    if (path === "#/operations/messages") return await viewBufferedMessages();
    if (path === "#/operations/environment") return await viewEnvironmentValues();
    if (path === "#/operations/event-log") {
      const gen = navGen;
      const { viewEventLog } = await import("./eventlog.js");
      return await viewEventLog({ api, view, isSuperseded: () => superseded(gen) });
    }
    // Who a process talks to (ADR-0559): the interaction graph, collapsed, and the
    // replay of only its messages.
    const ixm = path.match(/^#\/operations\/interactions\/([^/]+)$/);
    if (ixm) {
      const gen = navGen;
      const { viewInteractions } = await import("./interactions.js");
      return await viewInteractions({ api, view, processId: decodeURIComponent(ixm[1]), isSuperseded: () => superseded(gen) });
    }
    if (path === "#/operations/ad-mock") return await viewADMockDirectory();
    if (path === "#/operations/sql-mock") return await viewSQLMockJournal();
    if (path === "#/operations/mockups") return await viewMockups();
    if (path === "#/operations/decisions") return await viewDecisions();
    if (path === "#/tasks/recertification") {
      // Taken before the import, as the routes above take it: the closure is read
      // after the view's first await, and without it that read threw.
      const gen = navGen;
      const { viewRecertification } = await import("./recertification.js");
      return await viewRecertification({ api, toast, view, isSuperseded: () => superseded(gen) });
    }
    if (path === "#/operations/reconciliation") {
      // Taken before the import, as the routes above take it: the closure is read
      // after the view's first await, and without it that read threw.
      const gen = navGen;
      const { viewReconciliation } = await import("./reconciliation.js");
      return await viewReconciliation({ api, toast, view, isSuperseded: () => superseded(gen) });
    }
    if (path === "#/operations/call-activities") return await viewCallActivities();
    if (path === "#/panorama/starmap") return await viewPanoramaStarmap();
    if (path === "#/graph") return await viewAtlasGraph();
    if (path === "#/panorama/estate") return await viewPanoramaEstate();
    if (path === "#/panorama") return await viewPanoramaModels();
    if (path === "#/panorama/capabilities") return await viewCapabilityMap();
    if (path === "#/panorama/value-streams") return await viewValueStreams();
    // A key is lowercase letters, digits and hyphens, so it never collides with a
    // route segment; it is still decoded, because a link may carry it encoded.
    const pcap = path.match(/^#\/panorama\/capabilities\/([^/]+)$/);
    if (pcap) return await viewCapabilityDetail(decodeURIComponent(pcap[1]));
    const pvs = path.match(/^#\/panorama\/value-streams\/([^/]+)$/);
    if (pvs) return await viewValueStreamDetail(decodeURIComponent(pvs[1]));
    const pm = path.match(/^#\/panorama\/models\/(.+)$/);
    if (pm) return await viewPanoramaModel(decodeURIComponent(pm[1]));
    if (path === "#/data") return await viewInfoModels();
    if (path === "#/data/objects") return await viewObjectCatalog();
    // …/objects/{modelId}/{class}: both are encoded, because a class name is a name a
    // person chose ("Line item") and a model id is opaque.
    const imo = path.match(/^#\/data\/objects\/([^/]+)\/(.+)$/);
    if (imo) return await viewObjectDetail(decodeURIComponent(imo[1]), decodeURIComponent(imo[2]));
    if (path === "#/data/instances") return await viewDataInstances();
    const imm = path.match(/^#\/data\/m\/(.+)$/);
    if (imm) return await viewInfoModel(decodeURIComponent(imm[1]));
    const imd = path.match(/^#\/data\/derived\/(.+)$/);
    if (imd) return await viewDerivedModel(decodeURIComponent(imd[1]));
    const imdiff = path.match(/^#\/data\/difference\/(.+)$/);
    if (imdiff) return await viewModelDifference(decodeURIComponent(imdiff[1]));
    // Drill into one decision's evaluations (its "instances"). The id is URL-encoded
    // because a DMN decision id may contain spaces or other reserved characters.
    const dd = path.match(/^#\/operations\/decisions\/(.+)$/);
    if (dd) return await viewDecisionDetail(decodeURIComponent(dd[1]));
    // A specific instance can be deep-linked (…/i/{instanceKey}) — the Modeler's
    // Deploy & run builds this so a roundtrip lands straight on the started
    // instance. The plain form defaults the picker to "All instances".
    const li = path.match(/^#\/operations\/p\/(\d+)\/i\/(\d+)$/);
    if (li) return await viewLive(Number(li[1]), Number(li[2]));
    const lm = path.match(/^#\/operations\/p\/(\d+)$/);
    if (lm) return await viewLive(Number(lm[1]));
    const cm = path.match(/^#\/operations\/c\/(\d+)$/);
    if (cm) return await viewCollaboration(Number(cm[1]));
    // A single instance can be replayed step by step (…/i/{instanceKey}) — the
    // token walks the diagram in activation order (ADR-0046).
    const im = path.match(/^#\/operations\/i\/(\d+)$/);
    if (im) return await viewInstanceReplay(Number(im[1]));
    if (appId !== "console" && appId !== "modeler" && appId !== "tasks" && appId !== "panorama" && appId !== "data") return viewComingSoon(appId);
    // Unknown route → dashboard.
    location.hash = "#/console";
  } catch (e) {
    view.innerHTML = `<div class="card empty"><h1>Something went wrong</h1><p class="muted">${esc(e.message)}</p></div>`;
  } finally {
    // One integration point for every data table: after a view renders, give each of
    // its tables shared column sorting + a per-column filter row (table.js). A table
    // opts out with class "no-enhance"; enhanceTable itself skips any table without a
    // header row and never double-enhances, so this is safe to run on every route.
    enhanceViewTables();
    // The same for topics: every card headed by an <h2> folds under it, remembered
    // per page (fold.js). It re-syncs a card it has seen, so it is safe here too.
    foldCards(view, pageOf(location.hash));
  }
}

// enhanceViewTables applies the shared sort/filter enhancer to every eligible table
// currently in the main view. It runs once per navigation (not as a live observer),
// so it never watches the modeler's heavy SVG; each enhanced table then keeps itself
// current via its own lightweight tbody observer as rows refresh.
//
// Rebuilding only a <tbody> therefore needs nothing. Code that replaces a whole *table*
// — a refresh that rewrites its container, a pane that loads lazily, a results panel —
// calls this again when it is done, or that list silently loses its sorting and its
// filter row (ADR-0286).
function enhanceViewTables() {
  for (const t of view.querySelectorAll("table:not(.no-enhance)")) {
    enhanceTable(t, { key: t.dataset.dtKey || undefined });
  }
}

initShell();
window.addEventListener("hashchange", route);
loadAuth().then(route);
// Reconcile this person's display preferences with the server. Not awaited before
// the first render: every formatter reads the browser's mirror synchronously, so
// the first paint is already in the right format, and an unreachable server must
// not hold the console back. A re-render follows only when the server's answer is
// different from what this browser remembered — a first sign-in here, or a change
// made somewhere else.
const prefsAtBoot = prefs(); // what this browser remembered, before the server answers
loadPrefs(api).then(() => {
  const now = prefs();
  const same = now.region === prefsAtBoot.region
    && now.timeZone === prefsAtBoot.timeZone
    && now.language === prefsAtBoot.language;
  if (!same) route();
});
// Reconcile the org-wide brand colour with the server. The inline bootstrap in
// index.html has already applied the cached palette (no flash); this confirms or
// updates it once the network responds, and is the first paint of the accent for a
// browser that has no cache yet.
syncFromServer();
// Keep the appearance in step with the system (for a `system` preference) and with a
// choice made in another tab. index.html applied the mirrored one before first paint,
// and loadPrefs above applies the account's as soon as the server answers.
watchSystemAppearance();
// Paint the brand logo from the cached flag immediately (no flash of the "A" for a
// branded instance), then reconcile the actual presence with the server.
applyLogo(hasLogoCached());
syncLogoFromServer();
