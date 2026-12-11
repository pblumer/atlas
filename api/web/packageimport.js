// Installing an application package from the Console
// (ADR-0467, amended 2026-10-21).
//
// A package is what "Export application…" downloads and `atlas export` writes: the
// application's source tree, and optionally katalog.json with the catalogues that sell
// it, fragen.json with one question per group and person they name, and antworten.json
// with the names the exporting server gives them. A plain source tree is a package
// without a shop. Several applications come as a package set: atlas-packages.json, a
// folder per application holding its package, and the shop once at the root
// (ADR-0593).
//
// The import takes the steps `atlas import` takes, through the same routes and under
// the authority each asks: the plan first — the application's, its constants', the
// catalogues', the Workers worker.json carries — with the questions answered from this server's directory, one dialog
// for whatever differs from what is here, then the application, its constants, a
// publish when the package brings a shop (its products are bound to the processes the
// publish deploys), and the catalogues. The rules — which artifact is new, behind,
// ahead or changed; which group a name means here — are the server's; this module
// only asks the person and calls the routes in order.
//
// It lives in its own module for the reason the other dialogs do: app.js boots the
// whole console on import, so anything left inside it is only ever exercised by hand.

import { decisionQuery, needsAsking, openImportChoices } from "./importchoices.js";
import { t, plural } from "./i18n.js";

const esc = (s) => String(s == null ? "" : s).replace(/[&<>"']/g, (c) =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const text = (bytes) => new TextDecoder().decode(bytes);

// readArchive reads a gzip tar into its regular files, by path. Only the root files a
// package adds are read by name; the source tree goes to the server as the archive it
// came in, so an entry this reader does not understand costs nothing but its name.
export async function readArchive(bytes) {
  const stream = new Blob([bytes]).stream().pipeThrough(new DecompressionStream("gzip"));
  const tar = new Uint8Array(await new Response(stream).arrayBuffer());
  const field = (h, at, len) => text(h.subarray(at, at + len)).replace(/\0.*$/s, "");
  const files = new Map();
  for (let at = 0; at + 512 <= tar.length;) {
    const header = tar.subarray(at, at + 512);
    if (header.every((b) => b === 0)) break;
    const size = parseInt(field(header, 124, 12).trim() || "0", 8);
    const type = String.fromCharCode(header[156] || 48);
    const prefix = field(header, 345, 155);
    const name = (prefix ? prefix + "/" : "") + field(header, 0, 100);
    at += 512;
    if (type === "0" || type === "\0") files.set(name.replace(/^\.\//, ""), tar.subarray(at, at + size));
    at += Math.ceil(size / 512) * 512;
  }
  return files;
}

// openAnswers asks for what this server's directory could not answer: a group or a
// person nobody here carries by that name, or a name several people carry. Each is a
// choice among the principals of its kind (the ones an ambiguous name matches first) —
// a group or a user by id, an account (a fixed approver) by username; a question of
// another kind takes text. directory is GET /api/v1/principals with the accounts of
// GET /api/v1/users/assignable as { type: "account", id: username, name }. Resolves
// to { name: answer }, or null.
export function openAnswers(problems, directory) {
  return new Promise((resolve) => {
    const field = (p) => {
      if (p.kind !== "group" && p.kind !== "user" && p.kind !== "account") {
        return `<input type="text" class="package-answer" data-name="${esc(p.name)}" value="${esc(p.answer || "")}">`;
      }
      const all = directory.filter((e) => e.type === p.kind);
      const first = all.filter((e) => (p.candidates || []).includes(e.id));
      const rest = all.filter((e) => !(p.candidates || []).includes(e.id));
      const opt = (e) => `<option value="${esc(e.id)}">${esc(e.name)} (${esc(e.id)})</option>`;
      return `<select class="package-answer" data-name="${esc(p.name)}">
          <option value="">${esc(t("package.answers.choose"))}</option>${first.map(opt).join("")}${rest.map(opt).join("")}</select>`;
    };
    const ov = document.createElement("div");
    ov.className = "modal-ov";
    ov.innerHTML = `
      <div class="modal package-answers" role="dialog" aria-modal="true" aria-label="${esc(t("package.answers.title"))}">
        <div class="modal-head">
          <h2>${esc(t("package.answers.title"))}</h2>
          <button type="button" class="icon-btn" data-x aria-label="${esc(t("common.close"))}" title="${esc(t("common.close"))}">✕</button>
        </div>
        <div class="modal-body">
          <p>${esc(t("package.answers.intro"))}</p>
          ${problems.map((p) => `<div class="package-question" data-name="${esc(p.name)}">
            <label><b>${esc(p.question || p.name)}</b>
              <span class="muted small">${esc(p.answer ? t("package.answers.detail", { answer: p.answer, detail: p.detail }) : p.detail)}</span>
              ${field(p)}</label></div>`).join("")}
        </div>
        <div class="modal-foot"><span></span><span class="modal-actions">
          <button type="button" class="btn ghost" data-cancel>${esc(t("common.cancel"))}</button>
          <button type="button" class="btn" data-ok>${esc(t("package.answers.continue"))}</button></span></div>
      </div>`;
    document.body.appendChild(ov);
    let settled = false;
    const finish = (result) => {
      if (settled) return;
      settled = true;
      ov.remove();
      document.removeEventListener("keydown", onKey);
      resolve(result);
    };
    const onKey = (e) => { if (e.key === "Escape") finish(null); };
    document.addEventListener("keydown", onKey);
    ov.addEventListener("mousedown", (e) => { if (e.target === ov) finish(null); });
    ov.querySelector("[data-x]").addEventListener("click", () => finish(null));
    ov.querySelector("[data-cancel]").addEventListener("click", () => finish(null));
    ov.querySelector("[data-ok]").addEventListener("click", () => {
      const out = {};
      for (const f of ov.querySelectorAll(".package-answer")) {
        if (f.value.trim()) out[f.dataset.name] = f.value.trim();
      }
      finish(out);
    });
  });
}

// writeArchive writes files — a Map of path to bytes — as the gzip tar readArchive
// reads. It is how one application's folder of a package set becomes the archive the
// source import takes.
export async function writeArchive(files) {
  const enc = new TextEncoder();
  const blocks = [];
  for (const [path, data] of files) {
    // ustar keeps a name in 100 bytes and, for a longer one, its folders in 155 more.
    let name = enc.encode(path);
    let prefix = new Uint8Array(0);
    if (name.length > 100) {
      const cut = path.lastIndexOf("/", path.length - 2);
      name = enc.encode(path.slice(cut + 1));
      prefix = enc.encode(path.slice(0, Math.max(cut, 0)));
      if (cut < 0 || name.length > 100 || prefix.length > 155) throw new Error(t("package.set.pathTooLong", { path }));
    }
    const header = new Uint8Array(512);
    const put = (text, at) => header.set(typeof text === "string" ? enc.encode(text) : text, at);
    const octal = (n, len) => n.toString(8).padStart(len - 1, "0") + "\0";
    put(name, 0);
    put(octal(0o644, 8), 100);
    put(octal(0, 8), 108);
    put(octal(0, 8), 116);
    put(octal(data.length, 12), 124);
    put(octal(0, 12), 136);
    put("        ", 148);
    put("0", 156);
    put("ustar\0" + "00", 257);
    put(prefix, 345);
    put(octal(header.reduce((sum, b) => sum + b, 0), 7) + " ", 148);
    blocks.push(header, data, new Uint8Array((512 - (data.length % 512)) % 512));
  }
  blocks.push(new Uint8Array(1024));
  const stream = new Blob(blocks).stream().pipeThrough(new CompressionStream("gzip"));
  return new Uint8Array(await new Response(stream).arrayBuffer());
}

// steps are the requests of a package import, each under the name a failure is
// reported by. call is importPackage's.
function steps(call) {
  const ok = (res, what) => {
    if (res.status >= 200 && res.status < 300) return res.data;
    const d = res.data || {};
    const problems = (d.problems || []).map((p) => (p.subject ? `${p.subject}: ${p.problem}` : p.problem || p.detail));
    // A refused publish answers its cause under reason, not error (a draft that does
    // not compile is a 409 with deployed:false): name it, or the person reads a bare
    // status and has to publish by hand to learn why.
    throw new Error(`${what}: ${d.error || d.reason || "HTTP " + res.status}${problems.length ? " — " + problems.join("; ") : ""}`);
  };
  const q = (query, sep = "?") => (query ? sep + query : "");
  const constantsPath = (appId, query) => `/api/v1/applications/${encodeURIComponent(appId)}/constants/import${q(query)}`;

  // planApplication asks for one application's plans: its source's and its
  // constants'. app is { bytes, constants, importSource }.
  const planApplication = async (app) => {
    const source = async (query) => ok(await (app.importSource
      ? app.importSource(query)
      : call("POST", "/api/v1/applications/source" + q(query), app.bytes, "application/gzip")), t("package.what.application"));
    const plan = await source("dryRun=true");
    let constantsPlan = null;
    const constants = app.constants;
    if (constants && constants.constants && constants.constants.length) {
      // An application this server has never seen holds no constants: every one is new.
      constantsPlan = plan.created || !plan.applicationId
        ? { artifacts: constants.constants.map((c) => ({ ref: "constant:" + c.name, name: c.name, status: "new", outcome: "created" })) }
        : ok(await call("POST", constantsPath(plan.applicationId, "dryRun=true"), constants), t("package.what.constants"));
    }
    return { source, constants, plan, constantsPlan,
      artifacts: [...(plan.artifacts || []), ...((constantsPlan && constantsPlan.artifacts) || [])] };
  };

  // prepareShop answers the shop's questions from this server's directory, asking
  // the person for what it cannot find, and asks for the catalogues' plan. Nothing
  // is written. Resolves to null when the person cancelled.
  //
  // The person's choices go beside the package's answers, not over them: the server
  // remembers a choice against the name the package gave (ADR-0467), and answers
  // which choices are worth remembering (learned) and which questions its table of
  // names answered (remembered).
  const prepareShop = async (shop) => {
    const chosen = {};
    let directory = null;
    for (;;) {
      const res = await call("POST", "/api/v1/catalogs/import/answers",
        { document: shop.document, questions: shop.questions, answers: shop.answers, chosen });
      if (res.status === 200) {
        const plan = ok(await call("POST", "/api/v1/catalogs/import?dryRun=true", res.data.document), t("package.what.catalogues"));
        return { filled: res.data.document, learned: res.data.learned || [], remembered: res.data.remembered || [],
          plan, artifacts: plan.artifacts || [] };
      }
      if (res.status !== 422) ok(res, t("package.what.questions"));
      if (!directory) {
        const accounts = ok(await call("GET", "/api/v1/users/assignable"), t("package.what.accounts")).map((u) =>
          ({ type: "account", id: u.username, name: u.displayName || u.username }));
        directory = [...ok(await call("GET", "/api/v1/principals"), t("package.what.directory")), ...accounts];
      }
      const picked = await openAnswers(res.data.problems || [], directory);
      if (!picked) return null;
      Object.assign(chosen, picked);
    }
  };

  // writeApplication takes one planned application's steps with the decisions: its
  // source, its constants, and — when the package brings a shop, whose products are
  // bound to the processes a publish deploys — a publish, if the import changed the
  // application or it was never published here.
  const writeApplication = async (app, query, publish) => {
    const out = { source: await app.source(query), constants: null, published: null, warnings: [] };
    const appId = out.source.applicationId;
    if (app.constantsPlan) {
      out.constants = ok(await call("POST", constantsPath(appId, query), app.constants), t("package.what.constants"));
      if ((out.constants.notSet || []).length) {
        out.source.constantsNotSet = [...(out.source.constantsNotSet || []), ...out.constants.notSet];
      }
    }
    if (!publish) return out;
    const releases = ok(await call("GET", `/api/v1/applications/${encodeURIComponent(appId)}/releases`), t("package.what.releases"));
    const changed = out.source.created || (out.source.artifacts || []).some((a) =>
      (a.outcome === "created" || a.outcome === "updated") && !String(a.ref).startsWith("constant:"));
    if (!releases.length || changed) {
      const pub = ok(await call("POST", `/api/v1/applications/${encodeURIComponent(appId)}/publish`,
        { note: "Console package import" }), t("package.what.publish"));
      if (!pub.deployed) throw new Error(t("package.notPublished", { reason: pub.reason || t("package.refused") }));
      out.published = pub;
      out.warnings.push(...(pub.warnings || []));
    }
    return out;
  };

  // writeShop imports the filled catalogues, and only then keeps the person's
  // choices for the next import.
  const writeShop = async (shop, query) => {
    const out = { catalogue: null, learned: [], warnings: [] };
    out.catalogue = ok(await call("POST", "/api/v1/catalogs/import" + q(query), shop.filled), t("package.what.catalogues"));
    if (shop.learned.length) {
      ok(await call("POST", "/api/v1/catalogs/import/mappings", { mappings: shop.learned }), t("package.what.mappings"));
      out.learned = shop.learned;
    }
    out.warnings.push(...(out.catalogue.warnings || []).map((w) => (w.subject ? `${w.subject}: ${w.problem}` : String(w.problem || w))));
    return out;
  };
  // planWorkers asks how the Workers worker.json carries compare with this server's
  // (ADR-draft-package-carries-workers). A Worker configured here as another Worker
  // Type is kept whatever is decided, so it is not offered as a choice; it is said.
  const planWorkers = async (raw) => {
    if (!raw) return null;
    const plan = ok(await call("POST", "/api/v1/configured-workers/import?dryRun=true", raw, "application/json"), t("package.what.workers"));
    const fixed = (a) => !!a.detail && a.outcome === "kept";
    return { raw, plan, artifacts: (plan.artifacts || []).filter((a) => !fixed(a)),
      warnings: (plan.artifacts || []).filter(fixed).map((a) => `${a.name}: ${a.detail}`) };
  };

  // writeWorkers imports the Workers with the decisions, before the applications, so
  // what a publish warns about is what is still missing. A Worker it creates is
  // switched off; one whose secret this server does not hold is named.
  const writeWorkers = async (workers, query) => {
    if (!workers) return null;
    const res = ok(await call("POST", "/api/v1/configured-workers/import" + q(query), workers.raw, "application/json"), t("package.what.workers"));
    const warnings = [...workers.warnings];
    if ((res.created || []).length) warnings.push(t("package.workers.created", { names: res.created.join(", ") }));
    if ((res.missingCredentials || []).length) warnings.push(t("package.workers.noSecret", { names: res.missingCredentials.join(", ") }));
    if ((res.notWritten || []).length) warnings.push(t("package.workers.notWritten", { names: res.notWritten.join(", ") }));
    return { ...res, warnings };
  };
  return { planApplication, prepareShop, writeApplication, writeShop, planWorkers, writeWorkers };
}

// workersOf reads worker.json at the root of a package or a set, as the bytes it
// came in, or null.
const workersOf = (files) => (files.has(WORKERS_FILE) ? files.get(WORKERS_FILE) : null);

const WORKERS_FILE = "worker.json";

// shopOf reads the shop a package or a set carries at its root, or null.
function shopOf(files) {
  const json = (name) => (files.has(name) ? JSON.parse(text(files.get(name))) : null);
  return files.has("katalog.json") ? {
    document: text(files.get("katalog.json")),
    questions: json("fragen.json") || {},
    answers: json("antworten.json") || {},
  } : null;
}

// importPackage installs a package file. call(method, path, body, type) sends one
// request — body raw bytes with a type, or anything else as JSON — and resolves to
// { status, data }, the answer decoded. Resolves to what each step did, or null when
// the person cancelled; nothing is written before the last question is answered.
//
// importSource(query), when given, sends the application step instead of uploading
// the file to POST /api/v1/applications/source, and resolves as call does: the atlas
// hub dialog passes the server's own hub import, which fetches the release again,
// holds it to the previewed digest and records where the application came from
// (ADR-0499 amendment g). query is the step's query string without its "?".
//
// A file with atlas-packages.json is a package set — several applications, a folder
// each, and their shop once at the root — and is installed by importSet, whose answer
// has set: true.
export async function importPackage(file, { call, title = t("package.title"), importSource = null }) {
  const bytes = new Uint8Array(await file.arrayBuffer());
  const files = await readArchive(bytes);
  if (files.has(SET_FILE) && !importSource) return importSet(files, { call, title });
  const { planApplication, prepareShop, writeApplication, writeShop, planWorkers, writeWorkers } = steps(call);
  const shop = shopOf(files);
  const constants = files.has("konstanten.json") ? JSON.parse(text(files.get("konstanten.json"))) : null;

  // The plans.
  const workers = await planWorkers(workersOf(files));
  const app = await planApplication({ bytes, constants, importSource });
  const prepared = shop ? await prepareShop(shop) : null;
  if (shop && !prepared) return null;

  // One dialog for everything that differs from what is here.
  const artifacts = [...app.artifacts, ...((prepared && prepared.artifacts) || []), ...((workers && workers.artifacts) || [])];
  let query = "";
  if (needsAsking(artifacts)) {
    const choice = await openImportChoices({ title, artifacts, target: app.plan.name });
    if (!choice) return null;
    query = decisionQuery(choice);
  }

  // The steps, in the order `atlas import` takes them.
  const wrote = await writeWorkers(workers, query);
  const out = { ...(await writeApplication(app, query, !!shop)), catalogue: null,
    remembered: (prepared && prepared.remembered) || [], learned: [], workers: wrote };
  if (wrote) out.warnings.unshift(...wrote.warnings);
  if (shop) {
    const sold = await writeShop(prepared, query);
    out.catalogue = sold.catalogue;
    out.learned = sold.learned;
    out.warnings.push(...sold.warnings);
  }
  return out;
}

const SET_FILE = "atlas-packages.json";

// importSet installs a package set (ADR-0593): files are
// the archive's, by path. Every question is asked before the first write — the
// shop's questions, then what differs for each application in a dialog of its own,
// one after the other, then what differs for the catalogues — so cancelling any of
// them installs nothing. The applications are then imported in the set's order, each
// published when the set brings a shop, and the catalogues last.
//
// Resolves to { set: true, packages: [what importPackage answers per application],
// catalogue, remembered, learned, warnings }, or null when the person cancelled.
async function importSet(files, { call, title }) {
  const { planApplication, prepareShop, writeApplication, writeShop, planWorkers, writeWorkers } = steps(call);
  const index = JSON.parse(text(files.get(SET_FILE)));
  const entries = index.packages || [];
  const seen = new Set();
  const apps = [];
  for (const entry of entries) {
    const path = String(entry.path || "");
    // A folder is data: one that leaves the set, names it, or comes twice is refused.
    if (!path || path === "." || path === ".." || /[\\/]/.test(path) || seen.has(path) || !files.has(path + "/atlas.json")) {
      throw new Error(t("package.set.invalid", { path: path || "—" }));
    }
    seen.add(path);
    if (files.has(path + "/" + WORKERS_FILE)) throw new Error(t("package.set.workersInFolder", { path }));
    const own = new Map();
    for (const [name, data] of files) {
      if (name.startsWith(path + "/")) own.set(name.slice(path.length + 1), data);
    }
    apps.push({
      bytes: await writeArchive(own),
      constants: own.has("konstanten.json") ? JSON.parse(text(own.get("konstanten.json"))) : null,
    });
  }
  if (!apps.length) throw new Error(t("package.set.empty"));

  const shop = shopOf(files);
  const prepared = shop ? await prepareShop(shop) : null;
  if (shop && !prepared) return null;
  const workers = await planWorkers(workersOf(files));

  // The plans and the questions, application by application.
  const planned = [];
  for (const [i, app] of apps.entries()) {
    const plan = await planApplication(app);
    let query = "";
    if (needsAsking(plan.artifacts)) {
      const choice = await openImportChoices({
        title: t("package.set.step", { title, i: i + 1, n: apps.length }), artifacts: plan.artifacts, target: plan.plan.name,
      });
      if (!choice) return null;
      query = decisionQuery(choice);
    }
    planned.push({ plan, query });
  }
  let shopQuery = "";
  if (prepared && needsAsking(prepared.artifacts)) {
    const choice = await openImportChoices({ title, artifacts: prepared.artifacts, target: t("package.set.shop") });
    if (!choice) return null;
    shopQuery = decisionQuery(choice);
  }

  let workersQuery = "";
  if (workers && needsAsking(workers.artifacts)) {
    const choice = await openImportChoices({ title, artifacts: workers.artifacts, target: t("package.set.workers") });
    if (!choice) return null;
    workersQuery = decisionQuery(choice);
  }

  const out = { set: true, packages: [], catalogue: null, remembered: (prepared && prepared.remembered) || [],
    learned: [], warnings: [], workers: null };
  out.workers = await writeWorkers(workers, workersQuery);
  if (out.workers) out.warnings.push(...out.workers.warnings);
  for (const { plan, query } of planned) {
    out.packages.push(await writeApplication(plan, query, !!shop));
  }
  if (shop) {
    const sold = await writeShop(prepared, shopQuery);
    out.catalogue = sold.catalogue;
    out.learned = sold.learned;
    out.warnings.push(...sold.warnings);
  }
  return out;
}

// packageSummary says in a few words what a package import did.
export function packageSummary(out) {
  const parts = [];
  if (out.workers && ((out.workers.created || []).length || (out.workers.updated || []).length)) {
    parts.push(t("package.summary.workers", { created: (out.workers.created || []).length, updated: (out.workers.updated || []).length }));
  }
  if (out.set) {
    const published = out.packages.filter((p) => p.published).length;
    parts.push(plural("package.set.summary", out.packages.length));
    if (published) parts.push(plural("package.set.published", published));
  }
  if (out.published) parts.push(t("package.summary.published", { version: (out.published.release || {}).version }));
  if (out.catalogue) {
    const n = (k) => (out.catalogue[k] || []).length;
    parts.push(t("package.summary.shop", { created: n("created"), updated: n("updated"), releases: n("releases") }));
  }
  if ((out.remembered || []).length) parts.push(t("package.summary.remembered", { n: out.remembered.length }));
  if ((out.learned || []).length) parts.push(t("package.summary.learned", { n: out.learned.length }));
  return parts.join(" · ");
}
