// Atlas Graph: the successor view on the knowledge engine (ADR-0591, AKE7 PR 3).
//
// It draws what POST /api/v1/knowledge/projection answers: the estate at one
// altitude, as the reader may see it. Nothing here decides who sees what; a node the
// server left out is simply not there, and nothing counts it. The starmap is a
// separate module and is not touched (ADR-0591 §3).
//
// Layout is deterministic and runs in the browser with no bundler (ADR-0012): every
// application is a region with its nodes on a grid, the nodes of no application are
// grouped by kind, and the same answer lands in the same place every time. Above the
// server's 400-node budget the answer arrives as clusters, drawn as bubbles whose
// area is their size; above 400 clusters the server refuses, and the view asks which
// applications to draw instead.

// Counts are grouped and times written the way the reader chose, as everywhere else
// (numfmt.js, datefmt.js).
import { fmtCount } from "./numfmt.js";
import { fmtTime } from "./datefmt.js";

const esc = (value) => String(value ?? "").replace(/[&<>"']/g, (c) =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);

const SVG = "http://www.w3.org/2000/svg";

// The opening altitude: the kinds each layer adds. Definitions and statements are
// left to later views, as the starmap leaves them.
export const LAYER_KINDS = {
  derived: ["application", "process", "worker", "decision"],
  modeled: ["capability", "valuestream", "stage", "class"],
  asserted: ["policy", "source"],
};

export const LAYERS = [
  { id: "derived", label: "Derived", title: "What Atlas runs: applications, processes, workers, decisions" },
  { id: "modeled", label: "Modeled", title: "What is modelled: capabilities, value streams, stages, classes" },
  { id: "asserted", label: "Asserted", title: "What people and agents stated: policies and their statements" },
];

// How each kind is drawn and named. Colour tells the layer, shape the kind.
const KIND = {
  application: { label: "Application", plural: "Applications", layer: "derived", shape: "rect" },
  process: { label: "Process", plural: "Processes", layer: "derived", shape: "rect" },
  worker: { label: "Worker", plural: "Workers", layer: "derived", shape: "circle" },
  decision: { label: "Decision", plural: "Decisions", layer: "derived", shape: "diamond" },
  definition: { label: "Definition", plural: "Definitions", layer: "derived", shape: "rect" },
  capability: { label: "Capability", plural: "Capabilities", layer: "modeled", shape: "rect" },
  valuestream: { label: "Value stream", plural: "Value streams", layer: "modeled", shape: "rect" },
  stage: { label: "Stage", plural: "Stages", layer: "modeled", shape: "rect" },
  class: { label: "Class", plural: "Classes", layer: "modeled", shape: "rect" },
  policy: { label: "Policy", plural: "Policies", layer: "asserted", shape: "rect" },
  source: { label: "Source", plural: "Sources", layer: "asserted", shape: "rect" },
  assertion: { label: "Statement", plural: "Statements", layer: "asserted", shape: "rect" },
};

const kindOf = (k) => KIND[k] || { label: k, plural: k, layer: "derived", shape: "rect" };

// applicationOf names the application a node belongs to, from its canonical id, the
// rule the server scopes by (query.applicationOf).
export function applicationOf(id) {
  const colon = id.indexOf(":");
  const kind = id.slice(0, colon);
  const rest = id.slice(colon + 1);
  if (kind === "application") return rest;
  if (kind === "process" || kind === "definition" || kind === "class") return rest.split("/")[0];
  return "";
}

// Above this many nodes a node is a small shape and its name appears on zoom, on
// pointing or as the selection (the approved "dense" state).
export const DENSE_AT = 120;

// layout places a projection's nodes: regions per application and per kind of the
// nodes of no application, packed in rows. It answers positions by id, the regions,
// and the drawing's size.
export function layout(nodes, dense, aspect = 1.6) {
  const cellW = dense ? 26 : 168, cellH = dense ? 26 : 40, pad = 14, head = dense ? 26 : 30;
  const groups = new Map();
  const appNames = new Map();
  for (const n of nodes) {
    if (n.kind === "application") appNames.set(applicationOf(n.id), n.label || applicationOf(n.id));
  }
  for (const n of nodes) {
    const app = applicationOf(n.id);
    const key = app ? "app:" + app : "kind:" + n.kind;
    if (!groups.has(key)) groups.set(key, { key, app, kind: app ? "" : n.kind, members: [] });
    if (n.kind !== "application") groups.get(key).members.push(n);
  }
  const ordered = [...groups.values()].sort((a, b) => {
    if (!!a.app !== !!b.app) return a.app ? -1 : 1;
    const an = a.app ? (appNames.get(a.app) || a.app) : kindOf(a.kind).label;
    const bn = b.app ? (appNames.get(b.app) || b.app) : kindOf(b.kind).label;
    return an.localeCompare(bn, undefined, { numeric: true }) || a.key.localeCompare(b.key);
  });
  for (const g of ordered) {
    g.members.sort((a, b) => (a.kind.localeCompare(b.kind)) || (a.label || a.id).localeCompare(b.label || b.id, undefined, { numeric: true }));
    const n = Math.max(1, g.members.length);
    g.cols = Math.max(dense ? 3 : 1, Math.ceil(Math.sqrt(n * (dense ? 1.6 : 0.6))));
    g.rows = Math.ceil(n / g.cols);
    g.w = Math.max(dense ? 150 : 200, g.cols * cellW + pad * 2);
    g.h = head + Math.max(1, g.rows) * cellH + pad;
    g.title = g.app ? (appNames.get(g.app) || g.app) : kindOf(g.kind).plural;
  }
  const area = ordered.reduce((s, g) => s + (g.w + pad) * (g.h + pad), 0);
  // Rows as wide as the stage is wide for its height, so the fitted picture fills it.
  const widest = Math.max(...ordered.map((g) => g.w), 0);
  const rowWidth = Math.max(widest, Math.sqrt(area * aspect) * 1.3);
  const pos = new Map();
  let x = 0, y = 0, rowH = 0, width = 0;
  for (const g of ordered) {
    if (x > 0 && x + g.w > rowWidth) { x = 0; y += rowH + pad * 2; rowH = 0; }
    g.x = x; g.y = y;
    g.members.forEach((m, i) => {
      const cx = x + pad + (i % g.cols) * cellW + cellW / 2;
      const cy = y + head + Math.floor(i / g.cols) * cellH + cellH / 2;
      pos.set(m.id, { x: cx, y: cy, group: g });
    });
    if (g.app) pos.set("application:" + g.app, { x: x + g.w / 2, y: y + head / 2, group: g, title: true });
    x += g.w + pad * 2; rowH = Math.max(rowH, g.h); width = Math.max(width, x);
  }
  return { pos, groups: ordered, width: Math.max(width, 1), height: y + rowH + 1 };
}

// bubbles places clusters on a grid, the largest first, each a circle whose area is
// its size.
export function bubbles(clusters) {
  const sorted = [...clusters].sort((a, b) => b.size - a.size || a.id.localeCompare(b.id));
  const cols = Math.max(1, Math.ceil(Math.sqrt(sorted.length * 1.6)));
  const cell = 96;
  const pos = new Map();
  sorted.forEach((c, i) => {
    const d = Math.min(cell - 18, 16 + Math.sqrt(c.size) * 2.2);
    pos.set(c.id, { x: (i % cols) * cell + cell / 2, y: Math.floor(i / cols) * cell + cell / 2, d, rank: i, cluster: c });
  });
  return { pos, order: sorted, width: cols * cell, height: Math.ceil(sorted.length / cols) * cell };
}

// readState is the view's state from its route: #/graph?layers=…&observed=1&apps=….
export function readState(hash) {
  const q = new URLSearchParams((hash.split("?")[1]) || "");
  const layers = (q.get("layers") || "derived").split(",").filter((l) => LAYER_KINDS[l]);
  return {
    layers: layers.length ? layers : ["derived"],
    observed: q.get("observed") === "1",
    apps: (q.get("apps") || "").split(",").filter(Boolean),
  };
}

export function writeState(st) {
  const q = new URLSearchParams();
  if (st.layers.join(",") !== "derived") q.set("layers", st.layers.join(","));
  if (st.observed) q.set("observed", "1");
  if (st.apps.length) q.set("apps", st.apps.join(","));
  const s = q.toString();
  return "#/graph" + (s ? "?" + s.replace(/%2C/g, ",") : "");
}

// request is the projection the state asks for.
export function request(st) {
  const kinds = st.layers.flatMap((l) => LAYER_KINDS[l]);
  const body = { layers: st.layers, kinds };
  if (st.apps.length) body.applications = st.apps;
  if (st.observed) body.observed = true;
  return body;
}

const SEVERITY = { critical: "#c0392b", attention: "#b45309" };

function el(name, attrs, parent) {
  const e = document.createElementNS(SVG, name);
  for (const [k, v] of Object.entries(attrs || {})) if (v !== undefined && v !== null) e.setAttribute(k, v);
  if (parent) parent.appendChild(e);
  return e;
}

const fmt = (n) => fmtCount(n);

// mountAtlasGraph draws the view into root. features.knowledge false shows the
// switched-off page and asks nothing.
export async function mountAtlasGraph(root, { api, features = {}, now = () => performance.now() } = {}) {
  const started = now();
  if (features.knowledge === false) {
    // no-fold: the whole page is this one notice; there is no section to fold.
    root.innerHTML = `<div class="card empty no-fold ag-off" id="ag-off">
      <h1>Atlas Graph</h1>
      <p>The knowledge engine is switched off on this server. Atlas Graph draws what the engine knows,
      so it needs the server started with <code>--knowledge</code>.</p>
      <p class="muted">Until then the <a href="#/panorama/starmap">Starmap</a> shows the derived landscape.</p>
    </div>`;
    return;
  }
  const st = readState(location.hash);
  root.innerHTML = `<div class="ag-root" id="ag-root">
    <div class="ag-bar">
      <div class="ag-layers" role="group" aria-label="Layers">
        ${LAYERS.map((l) => `<button type="button" class="ag-chip" data-layer="${l.id}" title="${esc(l.title)}"
          aria-pressed="${st.layers.includes(l.id)}">${esc(l.label)}</button>`).join("")}
        <button type="button" class="ag-chip ag-observed" data-observed title="Live and completed instances, incidents and how often edges were taken"
          aria-pressed="${st.observed}">Observed</button>
      </div>
      <div class="ag-scope" id="ag-scope"></div>
      <div class="ag-zoom">
        <button type="button" class="btn ghost" data-zoom="in" title="Zoom in" aria-label="Zoom in">+</button>
        <button type="button" class="btn ghost" data-zoom="out" title="Zoom out" aria-label="Zoom out">−</button>
        <button type="button" class="btn ghost" data-zoom="fit" title="Fit to the window">Fit</button>
      </div>
    </div>
    <div class="ag-main">
      <div class="ag-stage" id="ag-stage">
        <div class="ag-banner" id="ag-banner" role="status"></div>
        <svg class="ag-canvas" id="ag-canvas" xmlns="${SVG}" role="img" aria-label="Atlas Graph"></svg>
        <div class="ag-message" id="ag-message" hidden></div>
      </div>
      <aside class="ag-side" id="ag-side" aria-label="Details"></aside>
    </div>
    <div class="ag-legend" id="ag-legend"></div>
  </div>`;
  const $ = (sel) => root.querySelector(sel);
  const svg = $("#ag-canvas");
  const view = { x: 0, y: 0, w: 1, h: 1, full: null };
  let drawn = null;

  const setView = (v) => {
    Object.assign(view, v);
    svg.setAttribute("viewBox", `${view.x} ${view.y} ${view.w} ${view.h}`);
    const scale = view.full ? view.full.w / view.w : 1;
    svg.classList.toggle("ag-named", scale >= 1.8);
  };
  const fit = (w, h) => {
    const m = 24;
    view.full = { x: -m, y: -m, w: w + 2 * m, h: h + 2 * m };
    setView({ ...view.full });
  };
  const zoom = (factor, cx, cy) => {
    if (!view.full) return;
    const w = Math.min(view.full.w * 2, Math.max(view.full.w / 12, view.w / factor));
    const h = w * (view.h / view.w);
    const px = cx ?? view.x + view.w / 2, py = cy ?? view.y + view.h / 2;
    setView({ x: px - (px - view.x) * (w / view.w), y: py - (py - view.y) * (h / view.h), w, h });
  };
  root.querySelectorAll("[data-zoom]").forEach((b) => b.addEventListener("click", () => {
    if (b.dataset.zoom === "fit") setView({ ...view.full });
    else zoom(b.dataset.zoom === "in" ? 1.5 : 1 / 1.5);
  }));
  svg.addEventListener("wheel", (e) => {
    e.preventDefault();
    const r = svg.getBoundingClientRect();
    zoom(e.deltaY < 0 ? 1.2 : 1 / 1.2, view.x + ((e.clientX - r.left) / r.width) * view.w, view.y + ((e.clientY - r.top) / r.height) * view.h);
  }, { passive: false });
  let drag = null;
  svg.addEventListener("pointerdown", (e) => { if (e.target === svg || e.target.classList.contains("ag-region")) drag = { x: e.clientX, y: e.clientY, vx: view.x, vy: view.y }; });
  window.addEventListener("pointerup", () => { drag = null; });
  svg.addEventListener("pointermove", (e) => {
    if (!drag) return;
    const r = svg.getBoundingClientRect();
    setView({ x: drag.vx - ((e.clientX - drag.x) / r.width) * view.w, y: drag.vy - ((e.clientY - drag.y) / r.height) * view.h });
  });

  const go = (next) => {
    const hash = writeState(next);
    if (location.hash !== hash) history.replaceState(null, "", hash);
    Object.assign(st, next);
    load();
  };
  root.querySelectorAll("[data-layer]").forEach((b) => b.addEventListener("click", () => {
    const id = b.dataset.layer;
    let layers = st.layers.includes(id) ? st.layers.filter((l) => l !== id) : [...st.layers, id];
    if (!layers.length) layers = [id];
    layers = LAYERS.map((l) => l.id).filter((l) => layers.includes(l));
    root.querySelectorAll("[data-layer]").forEach((c) => c.setAttribute("aria-pressed", String(layers.includes(c.dataset.layer))));
    go({ ...st, layers });
  }));
  $("[data-observed]").addEventListener("click", (e) => {
    e.currentTarget.setAttribute("aria-pressed", String(!st.observed));
    go({ ...st, observed: !st.observed });
  });

  const banner = (title, text, warn) => {
    const b = $("#ag-banner");
    b.innerHTML = `<b>${esc(title)}</b> ${esc(text)}`;
    b.classList.toggle("ag-warn", !!warn);
  };
  const message = (html) => {
    const m = $("#ag-message");
    m.hidden = !html;
    m.innerHTML = html || "";
    svg.style.display = html ? "none" : "";
  };
  const scope = () => {
    $("#ag-scope").innerHTML = st.apps.length
      ? `<span class="ag-scoped">Scoped to ${st.apps.map((a) => `<code>${esc(a)}</code>`).join(", ")}</span>
         <button type="button" class="btn ghost" id="ag-unscope">Whole estate</button>`
      : "";
    const un = $("#ag-unscope");
    if (un) un.addEventListener("click", () => go({ ...st, apps: [] }));
  };

  let seq = 0;
  async function load() {
    const mine = ++seq;
    scope();
    let answer;
    try {
      answer = await api("POST", "/api/v1/knowledge/projection", request(st));
    } catch (err) {
      if (mine !== seq) return;
      return failed(err);
    }
    if (mine !== seq) return;
    message("");
    if (answer.clustered) drawClusters(answer); else drawNodes(answer);
    root.dataset.agPaint = String(Math.round(now() - started));
    root.dataset.agReady = "1";
  }

  function failed(err) {
    const code = err && err.body && err.body.code;
    if (err && err.status === 503 && code === "knowledge_index_building") {
      banner("Building", "The knowledge index is being built. This view draws as soon as it is ready.");
      // no-fold: a one-line notice in place of the picture, not a section.
      message(`<div class="card empty no-fold"><p>The knowledge index is being built…</p></div>`);
      setTimeout(() => { if (root.isConnected) load(); }, 2000);
      return;
    }
    if (code === "projection_too_large") return chooser(err.body.error);
    banner("Not drawn", "");
    // no-fold: a one-line notice in place of the picture, not a section.
    message(`<div class="card empty no-fold"><p>${esc((err && err.message) || "The projection failed.")}</p></div>`);
    root.dataset.agReady = "1";
  }

  // chooser is the approved "too large" state: instead of a picture nobody can read,
  // the reader picks the applications to draw, their own first.
  async function chooser(reason) {
    banner("Too many to draw", reason || "", true);
    $("#ag-side").innerHTML = `<h2>Why nothing is drawn</h2>
      <p>${esc(reason || "")}</p><p>Choose applications, or narrow the layers above.</p>`;
    let apps = [];
    try { apps = (await api("GET", "/api/v1/projects")) || []; } catch { apps = []; }
    apps = apps.filter((a) => a.key).sort((a, b) => (a.name || a.key).localeCompare(b.name || b.key));
    // no-fold: the chooser is the only thing on the stage; folding it would hide the way out.
    message(`<div class="ag-chooser card no-fold" id="ag-chooser">
      <h2>Choose what to draw</h2>
      <p>Even grouped by application, this estate is more than one picture can hold. Pick the applications you want to see.</p>
      <label for="ag-find">Applications</label>
      <input id="ag-find" type="search" placeholder="Find an application">
      <div class="ag-pick" id="ag-pick">${apps.map((a) => `<label class="ag-pick-row" data-name="${esc((a.name || a.key).toLowerCase())}">
        <input type="checkbox" value="${esc(a.key)}"> <span>${esc(a.name || a.key)}</span></label>`).join("")}</div>
      <button type="button" class="btn" id="ag-draw" disabled>Draw</button>
    </div>`);
    const draw = $("#ag-draw");
    const picked = () => [...root.querySelectorAll("#ag-pick input:checked")].map((i) => i.value);
    $("#ag-pick").addEventListener("change", () => {
      const n = picked().length;
      draw.disabled = n === 0 || n > 64;
      draw.textContent = n ? `Draw ${n} application${n === 1 ? "" : "s"}` : "Draw";
    });
    $("#ag-find").addEventListener("input", (e) => {
      const q = e.target.value.trim().toLowerCase();
      root.querySelectorAll(".ag-pick-row").forEach((r) => { r.hidden = q && !r.dataset.name.includes(q); });
    });
    draw.addEventListener("click", () => go({ ...st, apps: picked() }));
    root.dataset.agReady = "1";
  }

  function legend(dense) {
    $("#ag-legend").innerHTML = `
      <span><i class="ag-key ag-derived"></i>Derived</span>
      <span><i class="ag-key ag-modeled"></i>Modeled</span>
      <span><i class="ag-key ag-asserted"></i>Asserted</span>
      <span><i class="ag-line ag-line-verified"></i>verified</span>
      <span><i class="ag-line ag-line-unverified"></i>unverified</span>
      <span><i class="ag-ring ag-ring-critical"></i>critical</span>
      <span><i class="ag-ring ag-ring-attention"></i>attention</span>
      ${dense ? `<span class="muted">Names appear when you zoom in or point at a node</span>` : ""}`;
  }

  function drawNodes(answer) {
    const nodes = answer.nodes || [];
    const edges = (answer.edges || []).filter((e) => e.edge !== "contains");
    const obs = answer.observed || null;
    const dense = nodes.length > DENSE_AT;
    const box = svg.getBoundingClientRect();
    const lay = layout(nodes, dense, box.width && box.height ? box.width / box.height : 1.6);
    drawn = { nodes, edges, lay, obs };
    svg.textContent = "";
    svg.classList.toggle("ag-dense", dense);
    const gRegions = el("g", { class: "ag-regions" }, svg);
    for (const g of lay.groups) {
      el("rect", { class: "ag-region" + (g.app ? "" : " ag-shared"), x: g.x, y: g.y, width: g.w, height: g.h, rx: 12 }, gRegions);
      const t = el("text", { class: "ag-region-title", x: g.x + 12, y: g.y + (dense ? 17 : 20) }, gRegions);
      t.textContent = g.title + " · " + g.members.length;
      if (g.app) t.setAttribute("data-node-id", "application:" + g.app);
    }
    const gEdges = el("g", { class: "ag-edges" }, svg);
    const taken = new Map((obs && obs.edges || []).map((e) => [e.edge + " " + e.from + " " + e.to, e]));
    const byNode = new Map();
    for (const e of edges) {
      const a = lay.pos.get(e.from), b = lay.pos.get(e.to);
      if (!a || !b) continue;
      const t = taken.get(e.edge + " " + e.from + " " + e.to);
      const cls = ["ag-edge", "ag-" + (e.layer || "derived")];
      if (e.verification) cls.push("ag-" + e.verification);
      const line = el("line", {
        class: cls.join(" "), x1: a.x, y1: a.y, x2: b.x, y2: b.y,
        "stroke-width": t ? (1 + Math.log10(1 + t.taken)).toFixed(2) : undefined,
        "data-edge": e.edge, "data-from": e.from, "data-to": e.to,
      }, gEdges);
      const title = el("title", {}, line);
      title.textContent = `${e.edge}${e.verification ? " (" + e.verification + ")" : ""}${t ? " · taken " + fmt(t.taken) : ""}`;
      for (const id of [e.from, e.to]) {
        if (!byNode.has(id)) byNode.set(id, []);
        byNode.get(id).push(line);
      }
    }
    const gNodes = el("g", { class: "ag-nodes" }, svg);
    for (const n of nodes) {
      if (n.kind === "application") continue;
      const p = lay.pos.get(n.id);
      if (!p) continue;
      const k = kindOf(n.kind);
      const o = obs && obs.nodes && obs.nodes[n.id];
      const g = el("g", {
        class: `ag-node ag-${k.layer} ag-k-${n.kind}` + (n.state === "unresolved" ? " ag-unresolved" : ""),
        transform: `translate(${p.x},${p.y})`, "data-node-id": n.id, tabindex: "0",
      }, gNodes);
      const label = n.label || n.id.slice(n.id.indexOf(":") + 1);
      if (dense) {
        const s = 9;
        if (k.shape === "circle") el("circle", { class: "ag-shape", r: s }, g);
        else if (k.shape === "diamond") el("rect", { class: "ag-shape", x: -s * 0.75, y: -s * 0.75, width: s * 1.5, height: s * 1.5, transform: "rotate(45)" }, g);
        else el("rect", { class: "ag-shape", x: -s, y: -s, width: s * 2, height: s * 2, rx: 3 }, g);
        if (o && SEVERITY[o.severity]) el("circle", { class: "ag-sev", r: s + 4, stroke: SEVERITY[o.severity] }, g);
        const t = el("text", { class: "ag-tag", y: s + 13 }, g);
        t.textContent = label;
      } else {
        const w = 156, h = 30;
        el("rect", { class: "ag-shape", x: -w / 2, y: -h / 2, width: w, height: h, rx: k.shape === "circle" ? 15 : 6 }, g);
        if (o && SEVERITY[o.severity]) el("rect", { class: "ag-sev", x: -w / 2 - 3, y: -h / 2 - 3, width: w + 6, height: h + 6, rx: 8, stroke: SEVERITY[o.severity] }, g);
        const kt = el("text", { class: "ag-kind", x: -w / 2 + 8, y: -3 }, g);
        kt.textContent = k.label;
        const t = el("text", { class: "ag-label", x: -w / 2 + 8, y: 10 }, g);
        t.textContent = label.length > 22 ? label.slice(0, 21) + "…" : label;
        if (o && o.live !== undefined) {
          const bt = el("text", { class: "ag-badge", x: w / 2 - 8, y: 4, "text-anchor": "end" }, g);
          bt.textContent = fmt(o.live) + " live";
        }
      }
      const title = el("title", {}, g);
      title.textContent = `${label} · ${k.label}`;
      g.addEventListener("pointerenter", () => hover(n.id, byNode));
      g.addEventListener("pointerleave", () => hover(null, byNode));
      g.addEventListener("focus", () => hover(n.id, byNode));
      g.addEventListener("blur", () => hover(null, byNode));
      g.addEventListener("click", () => select(n));
      g.addEventListener("keydown", (e) => { if (e.key === "Enter") select(n); });
    }
    fit(lay.width, lay.height);
    legend(dense);
    const age = answer.indexBuiltAt ? " · index built " + fmtTime(answer.indexBuiltAt) : "";
    banner(fmt(nodes.length) + " nodes", `${fmt(edges.length)} edges${dense ? " · names appear when you zoom in or point at a node" : ""}${age}`);
    side();
  }

  function hover(id, byNode) {
    svg.classList.toggle("ag-hovering", !!id);
    svg.querySelectorAll(".ag-lit").forEach((e) => e.classList.remove("ag-lit"));
    if (!id) return;
    const lit = new Set([id]);
    for (const line of byNode.get(id) || []) {
      line.classList.add("ag-lit");
      lit.add(line.dataset.from); lit.add(line.dataset.to);
    }
    for (const nid of lit) svg.querySelectorAll(`[data-node-id="${CSS.escape(nid)}"]`).forEach((n) => n.classList.add("ag-lit"));
  }

  function side(text) {
    $("#ag-side").innerHTML = text || `<h2>Atlas Graph</h2>
      <p class="muted">The estate as you may see it, drawn from the knowledge engine. Point at a node to light its neighbours; click it for its details.</p>
      <p class="muted">Switch layers above. <b>Observed</b> adds live instances, incidents and how often each edge was taken.</p>`;
  }

  function select(n) {
    svg.querySelectorAll(".ag-selected").forEach((e) => e.classList.remove("ag-selected"));
    svg.querySelectorAll(`[data-node-id="${CSS.escape(n.id)}"]`).forEach((e) => e.classList.add("ag-selected"));
    const k = kindOf(n.kind);
    const o = drawn && drawn.obs && drawn.obs.nodes && drawn.obs.nodes[n.id];
    const rel = drawn ? drawn.edges.filter((e) => e.from === n.id || e.to === n.id) : [];
    side(`<h2>${esc(n.label || n.id)}</h2>
      <div class="muted">${esc(k.label)} · ${esc(n.layer)}${n.state === "unresolved" ? " · not held by any owner" : ""}</div>
      <p><code>${esc(n.id)}</code></p>
      ${o ? `<h3>Observed</h3><dl class="ag-dl">
        ${o.live !== undefined ? `<dt>Live</dt><dd>${fmt(o.live)}</dd>` : ""}
        ${o.completed !== undefined ? `<dt>Completed</dt><dd>${fmt(o.completed)}</dd>` : ""}
        ${o.incidents ? `<dt>Incidents</dt><dd>${fmt(o.incidents)}</dd>` : ""}
        <dt>Severity</dt><dd>${esc(o.severity)}</dd></dl>
        ${o.reason ? `<p class="muted">${esc(o.reason)}</p>` : ""}` : ""}
      <h3>Edges</h3>
      ${rel.length ? `<ul class="ag-rel">${rel.map((e) => `<li>${e.from === n.id ? "→" : "←"} <b>${esc(e.edge)}</b> ${esc(e.from === n.id ? e.to : e.from)}${e.verification ? ` <span class="muted">(${esc(e.verification)})</span>` : ""}</li>`).join("")}</ul>` : `<p class="muted">None drawn.</p>`}`);
  }

  function drawClusters(answer) {
    const clusters = answer.clusters || [];
    const lay = bubbles(clusters);
    drawn = null;
    svg.textContent = "";
    svg.classList.remove("ag-dense");
    const total = clusters.reduce((s, c) => s + c.size, 0);
    const gEdges = el("g", { class: "ag-edges" }, svg);
    const max = Math.max(1, ...(answer.clusterEdges || []).map((e) => e.edges));
    for (const e of answer.clusterEdges || []) {
      const a = lay.pos.get(e.from), b = lay.pos.get(e.to);
      if (!a || !b) continue;
      const line = el("line", { class: "ag-edge ag-cluster-edge", x1: a.x, y1: a.y, x2: b.x, y2: b.y, "stroke-width": (1 + 5 * e.edges / max).toFixed(2) }, gEdges);
      el("title", {}, line).textContent = `${fmt(e.edges)} edges`;
    }
    const gNodes = el("g", { class: "ag-nodes" }, svg);
    for (const c of lay.order) {
      const p = lay.pos.get(c.id);
      const g = el("g", { class: `ag-bubble ag-by-${c.by}`, transform: `translate(${p.x},${p.y})`, "data-cluster-id": c.id, tabindex: "0" }, gNodes);
      el("circle", { r: p.d / 2 }, g);
      if (p.d >= 34) el("text", { class: "ag-bubble-n", y: 4 }, g).textContent = fmt(c.size);
      const name = c.by === "application" ? c.key : kindOf(c.key).plural;
      const t = el("text", { class: "ag-bubble-name" + (p.rank < 14 ? " ag-shown" : ""), y: p.d / 2 + 13 }, g);
      t.textContent = name;
      el("title", {}, g).textContent = `${name} · ${fmt(c.size)} nodes`;
      if (c.by === "application") g.addEventListener("click", () => go({ ...st, apps: [c.key] }));
    }
    fit(lay.width, lay.height);
    $("#ag-legend").innerHTML = `<span>Bubble area is the node count · lines are the edges between clusters, thicker for more</span>`;
    banner("Clustered", `${fmt(total)} nodes you may see in ${fmt(clusters.length)} clusters. Open an application to draw it.`);
    $("#ag-side").innerHTML = `<h2>${fmt(clusters.length)} clusters</h2>
      <p>Too many nodes to draw one by one, so each application is a bubble whose area is its node count.</p>
      <ul class="ag-clusters">${lay.order.slice(0, 12).map((c) => `<li><span>${esc(c.by === "application" ? c.key : kindOf(c.key).plural)}</span>
        <span class="muted">${fmt(c.size)}</span>${c.by === "application" ? `<button type="button" class="btn ghost" data-open="${esc(c.key)}">Open</button>` : ""}</li>`).join("")}</ul>
      ${lay.order.length > 12 ? `<p class="muted">${fmt(lay.order.length - 12)} more. Opening one draws that application with its neighbours.</p>` : ""}`;
    root.querySelectorAll("[data-open]").forEach((b) => b.addEventListener("click", () => go({ ...st, apps: [b.dataset.open] })));
  }

  await load();
}
