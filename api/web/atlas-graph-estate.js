// The clustered estate of Atlas Graph (ADR-draft-atlas-graph-estate-map). Above the
// projection's 400-node budget the server answers clusters; this module draws them as
// a map of applications, or as a list to switch to.
//
// The map draws applications only. Two are joined by a line when one calls the other,
// or when both are linked to the same worker, decision, capability or policy that at
// most SHARED_AT_MOST applications share; a node shared more widely draws no line and
// is listed beside the map instead, since a line to everything says nothing.
// Applications joined by lines form a group; those with none are chips below the map.
// Layout is deterministic, as everywhere in the view: the same answer lands in the
// same place every time.

import { esc, el, kindOf } from "./atlas-graph-shared.js";
import { exploreHash } from "./atlas-graph-query.js";

// SHARED_AT_MOST is how many applications may share a node for it to draw lines.
export const SHARED_AT_MOST = 6;

const APP_PREFIX = "cluster:application/";
const appOf = (clusterId) => clusterId.startsWith(APP_PREFIX) ? clusterId.slice(APP_PREFIX.length) : "";

// estateModel reads a clustered answer: the applications with their kinds, links,
// calls and observed numbers, the groups they form, those on their own, the nodes
// shared too widely to draw, and the clusters of no application.
export function estateModel(answer) {
  const observed = (answer.observed && answer.observed.clusters) || {};
  const apps = new Map();
  const others = [];
  for (const c of answer.clusters || []) {
    if (c.by !== "application") {
      others.push({ kind: c.key, size: c.size });
      continue;
    }
    apps.set(c.key, {
      key: c.key, size: c.size, kinds: c.kinds || {}, links: {}, linked: [],
      callsOut: 0, callsIn: 0, obs: observed[c.id] || null, nb: new Map(),
    });
  }
  const nb = (a, b) => {
    const m = apps.get(a).nb;
    if (!m.has(b)) m.set(b, { out: 0, in: 0, shared: [] });
    return m.get(b);
  };
  for (const e of answer.clusterEdges || []) {
    const a = appOf(e.from), b = appOf(e.to);
    if (!apps.has(a) || !apps.has(b)) continue;
    apps.get(a).callsOut += e.edges;
    apps.get(b).callsIn += e.edges;
    nb(a, b).out += e.edges;
    nb(b, a).in += e.edges;
  }
  const wide = [];
  for (const n of answer.linked || []) {
    const keys = (n.clusters || []).map(appOf).filter((k) => apps.has(k));
    for (const k of keys) {
      const a = apps.get(k);
      a.links[n.kind] = (a.links[n.kind] || 0) + 1;
      a.linked.push(n);
    }
    if (keys.length > SHARED_AT_MOST) {
      wide.push({ ...n, apps: keys.length });
      continue;
    }
    for (const a of keys) for (const b of keys) if (a !== b) nb(a, b).shared.push(n);
  }
  const bySize = (a, b) => b.size - a.size || a.key.localeCompare(b.key, undefined, { numeric: true });
  const seen = new Set(), groups = [], singles = [];
  for (const start of [...apps.values()].sort(bySize)) {
    if (seen.has(start.key)) continue;
    seen.add(start.key);
    if (!start.nb.size) {
      singles.push(start);
      continue;
    }
    // Breadth first from the largest, the larger neighbours first, so neighbours
    // land near each other.
    const members = [], queue = [start];
    while (queue.length) {
      const a = queue.shift();
      members.push(a);
      for (const n of [...a.nb.keys()].map((k) => apps.get(k)).sort(bySize)) {
        if (!seen.has(n.key)) {
          seen.add(n.key);
          queue.push(n);
        }
      }
    }
    groups.push(members);
  }
  const weight = (g) => g.reduce((s, a) => s + a.size, 0);
  groups.sort((a, b) => b.length - a.length || weight(b) - weight(a) || a[0].key.localeCompare(b[0].key));
  wide.sort((a, b) => b.apps - a.apps || a.id.localeCompare(b.id));
  others.sort((a, b) => b.size - a.size || a.kind.localeCompare(b.kind));
  return { apps, groups, singles, wide, others };
}

// The map's measures: a card, the gaps between cards, a group's padding and title.
export const CARD = { w: 230, h: 74, gx: 80, gy: 60, pad: 22, head: 30 };

// mapLayout places the groups' cards: each group a box of cards in rows, the boxes
// packed in rows as wide as the stage is wide for its height. It answers each
// application's card by key, the boxes, and the drawing's size.
export function mapLayout(groups, aspect = 1.6) {
  const boxes = groups.map((members) => {
    const n = members.length;
    const cols = n <= 3 ? n : Math.ceil(Math.sqrt(n * 1.5));
    const rows = Math.ceil(n / cols);
    return {
      members, cols,
      w: CARD.pad * 2 + cols * CARD.w + (cols - 1) * CARD.gx,
      h: CARD.head + CARD.pad + rows * CARD.h + (rows - 1) * CARD.gy,
    };
  });
  const gap = 28;
  const pack = (rowWidth) => {
    const at = [];
    let x = 0, y = 0, rowH = 0, width = 0;
    for (const b of boxes) {
      if (x > 0 && x + b.w > rowWidth) {
        x = 0;
        y += rowH + gap;
        rowH = 0;
      }
      at.push({ x, y });
      x += b.w + gap;
      rowH = Math.max(rowH, b.h);
      width = Math.max(width, x - gap);
    }
    return { at, width: Math.max(width, 1), height: Math.max(y + rowH, 1) };
  };
  // The row width whose packing the stage shows largest: every width at which a
  // row breaks differently is tried, from the widest box to all in one row.
  const widest = Math.max(0, ...boxes.map((b) => b.w));
  let best = pack(widest), bestScale = Math.min(aspect / best.width, 1 / best.height);
  let run = 0;
  for (const b of boxes) {
    run += b.w + (run ? gap : 0);
    if (run <= widest) continue;
    const p = pack(run);
    const scale = Math.min(aspect / p.width, 1 / p.height);
    if (scale > bestScale) {
      best = p;
      bestScale = scale;
    }
  }
  const pos = new Map();
  boxes.forEach((b, i) => {
    b.x = best.at[i].x;
    b.y = best.at[i].y;
    b.members.forEach((a, j) => {
      pos.set(a.key, {
        x: b.x + CARD.pad + (j % b.cols) * (CARD.w + CARD.gx),
        y: b.y + CARD.head + Math.floor(j / b.cols) * (CARD.h + CARD.gy),
      });
    });
  });
  return { pos, boxes, width: best.width, height: best.height };
}

// clip is where the line from the centre of one card towards another's centre leaves
// the card.
export function clip(cx, cy, tx, ty) {
  const dx = tx - cx, dy = ty - cy;
  if (!dx && !dy) return { x: cx, y: cy };
  const t = Math.min(dx ? (CARD.w / 2) / Math.abs(dx) : Infinity, dy ? (CARD.h / 2) / Math.abs(dy) : Infinity);
  return { x: cx + dx * t, y: cy + dy * t };
}

// counted names counts by kind, the most first: "6 processes · 1 class". Kinds in
// skip are left out.
export function counted(counts, fmt, skip = []) {
  return Object.entries(counts || {})
    .filter(([k, n]) => n > 0 && !skip.includes(k))
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([k, n]) => `${fmt(n)} ${(n === 1 ? kindOf(k).label : kindOf(k).plural).toLowerCase()}`)
    .join(" · ");
}

// pairs are the lines of one group: one per pair of neighbours, with the calls each
// way and the nodes they share.
export function pairs(members) {
  const out = [];
  for (const a of members) {
    for (const [k, r] of a.nb) {
      if (a.key < k) out.push({ a: a.key, b: k, out: r.out, in: r.in, shared: r.shared });
    }
  }
  return out;
}

function lineText(p, fmt) {
  const parts = [];
  if (p.out + p.in) parts.push(`calls ${fmt(p.out + p.in)}`);
  if (p.shared.length) parts.push(`${fmt(p.shared.length)} shared`);
  return parts.join(" · ");
}

const truncate = (s, n) => s.length > n ? s.slice(0, n - 1) + "…" : s;

// listColumns are the list's columns for the model: the kinds the applications hold,
// the kinds they are linked to, the calls, and with observed numbers live and
// incidents.
export function listColumns(model, observed) {
  const kinds = new Set(), links = new Set();
  for (const a of model.apps.values()) {
    for (const [k, n] of Object.entries(a.kinds)) if (n && k !== "application") kinds.add(k);
    for (const k of Object.keys(a.links)) links.add(k);
  }
  const order = (s) => [...s].sort((a, b) => a.localeCompare(b));
  const cols = [{ id: "name", label: "Application", get: (a) => a.key, text: true }];
  for (const k of order(kinds)) cols.push({ id: "k:" + k, label: kindOf(k).plural, get: (a) => a.kinds[k] || 0 });
  for (const k of order(links)) cols.push({ id: "l:" + k, label: kindOf(k).plural, get: (a) => a.links[k] || 0, linked: true });
  cols.push({ id: "calls", label: "Calls / called", get: (a) => a.callsOut + a.callsIn, show: (a, fmt) => `${fmt(a.callsOut)} / ${fmt(a.callsIn)}` });
  if (observed) {
    cols.push({ id: "live", label: "Live", get: (a) => (a.obs ? a.obs.live : -1), show: (a, fmt) => (a.obs ? fmt(a.obs.live) : "–") });
    cols.push({ id: "incidents", label: "Incidents", get: (a) => (a.obs ? a.obs.incidents || 0 : -1), show: (a, fmt) => (a.obs ? fmt(a.obs.incidents || 0) : "–") });
  }
  return cols;
}

// capabilityGroups groups applications by the capabilities they are linked to, an
// application under each of its capabilities, those with none last. It answers null
// when no application is linked to a capability.
export function capabilityGroups(apps) {
  const groups = new Map();
  const none = [];
  for (const a of apps) {
    const caps = a.linked.filter((n) => n.kind === "capability");
    if (!caps.length) none.push(a);
    for (const c of caps) {
      if (!groups.has(c.id)) groups.set(c.id, { title: c.label || c.id, apps: [] });
      groups.get(c.id).apps.push(a);
    }
  }
  if (!groups.size) return null;
  const out = [...groups.values()].sort((a, b) => a.title.localeCompare(b.title));
  if (none.length) out.push({ title: "No capability", apps: none });
  return out;
}

// drawEstate draws a clustered answer into the view: the map or the list, the filter
// and the switch between them, the side panel and the legend. ctx carries the view's
// elements and actions.
export function drawEstate(answer, ctx) {
  const { root, svg, st, fmt, fit, go, banner, setSide, legend } = ctx;
  const model = estateModel(answer);
  const observed = !!(answer.observed && answer.observed.clusters);
  const view = st.view === "list" ? "list" : "map";
  const tools = root.querySelector("#ag-estate");
  const list = root.querySelector("#ag-list");
  const lone = root.querySelector("#ag-lone");
  const total = (answer.clusters || []).reduce((s, c) => s + c.size, 0);
  const connected = model.groups.reduce((s, g) => s + g.length, 0);
  banner(`${fmt(model.apps.size)} applications`,
    `${fmt(total)} nodes you may see. ${fmt(connected)} hang together in ${fmt(model.groups.length)} group${model.groups.length === 1 ? "" : "s"} through calls or shared workers, decisions and more; ${fmt(model.singles.length)} stand on their own.`);
  tools.hidden = false;
  tools.innerHTML = `<div class="ag-modes" role="group" aria-label="Show as">
      <button type="button" class="ag-mode" data-view="map" aria-pressed="${view === "map"}">Map</button>
      <button type="button" class="ag-mode" data-view="list" aria-pressed="${view === "list"}">List</button>
    </div>
    <input type="search" id="ag-filter" placeholder="Filter applications" aria-label="Filter applications">`;
  tools.querySelectorAll("[data-view]").forEach((b) => b.addEventListener("click", () => {
    if (b.dataset.view !== view) go({ ...st, view: b.dataset.view === "list" ? "list" : "" });
  }));
  const draw = (keys) => go({ ...st, apps: keys.slice(0, 64), view: "" });

  // The side panel: the estate's summary, or the selected application.
  const summary = () => {
    setSide(`<h2>${fmt(model.apps.size)} applications</h2>
      <p>${fmt(connected)} in ${fmt(model.groups.length)} group${model.groups.length === 1 ? "" : "s"}, ${fmt(model.singles.length)} on their own.
      Lines are calls, solid, and workers, decisions or more that at most ${SHARED_AT_MOST} applications share, dashed.</p>
      ${model.wide.length ? `<h3>Used across the estate</h3>
        <p class="muted">Shared by more than ${SHARED_AT_MOST} applications, so they draw no lines.</p>
        <ul class="ag-clusters">${model.wide.slice(0, 12).map((n) => `<li><a href="${esc(exploreHash(n.id))}">${esc(n.label || n.id)}</a>
          <span class="muted">${esc(kindOf(n.kind).label.toLowerCase())} · ${fmt(n.apps)} apps</span></li>`).join("")}</ul>` : ""}
      ${model.others.length ? `<h3>Outside applications</h3><p>${esc(model.others.map((o) => `${fmt(o.size)} ${(o.size === 1 ? kindOf(o.kind).label : kindOf(o.kind).plural).toLowerCase()}`).join(" · "))}</p>` : ""}
      <p class="muted">Select an application for its neighbours; double-click it to draw it node by node.</p>`);
  };
  let selected = "";
  const select = (key) => {
    selected = key;
    svg.classList.toggle("ag-focus", !!key);
    svg.querySelectorAll(".ag-card, .ag-link").forEach((e) => e.classList.remove("ag-lit", "ag-selected"));
    root.querySelectorAll(".ag-chip-app").forEach((c) => c.setAttribute("aria-pressed", String(c.dataset.app === key)));
    if (!key) return summary();
    const a = model.apps.get(key);
    svg.querySelector(`.ag-card[data-app="${CSS.escape(key)}"]`)?.classList.add("ag-lit", "ag-selected");
    for (const k of a.nb.keys()) {
      svg.querySelector(`.ag-card[data-app="${CSS.escape(k)}"]`)?.classList.add("ag-lit");
      svg.querySelector(`.ag-link[data-pair="${CSS.escape([key, k].sort().join(" "))}"]`)?.classList.add("ag-lit");
    }
    const nbs = [...a.nb.entries()].sort((x, y) => model.apps.get(y[0]).size - model.apps.get(x[0]).size || x[0].localeCompare(y[0]));
    const byKind = new Map();
    for (const n of a.linked) {
      if (!byKind.has(n.kind)) byKind.set(n.kind, []);
      byKind.get(n.kind).push(n);
    }
    const why = (r) => [
      r.out ? `calls it ${fmt(r.out)}×` : "", r.in ? `called by it ${fmt(r.in)}×` : "",
      r.shared.length ? `shares ${r.shared.map((n) => n.label || n.id).join(", ")}` : "",
    ].filter(Boolean).join(" · ");
    setSide(`<h2>${esc(key)}</h2>
      <p class="muted">Application · ${fmt(a.size)} nodes</p>
      ${a.obs ? `<dl class="ag-dl"><dt>Live</dt><dd>${fmt(a.obs.live)}</dd><dt>Completed</dt><dd>${fmt(a.obs.completed)}</dd>
        <dt>Incidents</dt><dd>${fmt(a.obs.incidents || 0)}</dd><dt>Severity</dt><dd>${esc(a.obs.severity)}</dd></dl>` : ""}
      <p>${esc(counted(a.kinds, fmt, ["application"]) || "No nodes besides the application")}</p>
      <h3>Neighbours · ${fmt(a.nb.size)}</h3>
      ${nbs.length ? `<ul class="ag-rel">${nbs.map(([k, r]) => `<li><button type="button" class="ag-goto" data-app="${esc(k)}">${esc(k)}</button>
        <br><span class="muted">${esc(why(r))}</span></li>`).join("")}</ul>` : `<p class="muted">None: it calls no other application and shares nothing that ${SHARED_AT_MOST} or fewer share.</p>`}
      ${[...byKind.entries()].map(([k, ns]) => `<h3>${esc(kindOf(k).plural)} · ${fmt(ns.length)}</h3>
        <ul class="ag-rel">${ns.map((n) => `<li><a href="${esc(exploreHash(n.id))}">${esc(n.label || n.id)}</a></li>`).join("")}</ul>`).join("")}
      <p class="ag-draw-actions"><button type="button" class="btn sm" id="ag-draw-one">Draw it</button>
      ${a.nb.size ? `<button type="button" class="btn ghost sm" id="ag-draw-nb">Draw with its neighbours</button>` : ""}</p>`);
    const side = root.querySelector("#ag-side");
    side.querySelector("#ag-draw-one").addEventListener("click", () => draw([key]));
    side.querySelector("#ag-draw-nb")?.addEventListener("click", () => draw([key, ...nbs.map(([k]) => k)]));
    side.querySelectorAll(".ag-goto").forEach((b) => b.addEventListener("click", () => select(b.dataset.app)));
  };

  svg.textContent = "";
  svg.classList.remove("ag-dense", "ag-focus");
  if (view === "list") {
    svg.style.display = "none";
    lone.hidden = true;
    list.hidden = false;
    drawList(list, model, observed, fmt, draw);
    legend(`<span>Sort by any column · ${observed ? "live and incidents are summed over each application's processes" : "Observed adds live instances and incidents"}</span>`);
  } else {
    svg.style.display = model.groups.length ? "" : "none";
    list.hidden = true;
    const lay = drawMap(svg, model, fmt, select, draw);
    lone.hidden = !model.singles.length;
    lone.classList.toggle("ag-lone-only", !model.groups.length);
    lone.innerHTML = `<p class="muted">On their own · ${fmt(model.singles.length)}, the largest first</p>
      <div class="ag-chips-apps">${model.singles.map((a, i) => `<button type="button" class="ag-chip-app" data-app="${esc(a.key)}" aria-pressed="false"${i >= 36 ? " hidden" : ""}
        title="${esc(counted(a.kinds, fmt, ["application"]))}">${esc(a.key)} <b>${fmt(a.size)}</b></button>`).join("")}
      ${model.singles.length > 36 ? `<button type="button" class="btn ghost small" id="ag-lone-all">Show all ${fmt(model.singles.length)}</button>` : ""}</div>`;
    lone.querySelectorAll(".ag-chip-app").forEach((c) => {
      c.addEventListener("click", () => select(selected === c.dataset.app ? "" : c.dataset.app));
      c.addEventListener("dblclick", () => draw([c.dataset.app]));
    });
    lone.querySelector("#ag-lone-all")?.addEventListener("click", (e) => {
      lone.querySelectorAll(".ag-chip-app[hidden]").forEach((c) => { c.hidden = false; });
      e.currentTarget.remove();
    });
    fit(lay.width, lay.height);
    legend(`<span><i class="ag-line"></i>calls</span><span><i class="ag-line ag-line-unverified"></i>shares a worker, decision or more</span>
      <span class="muted">Select an application for its neighbours · double-click draws it</span>`);
  }
  root.querySelector("#ag-filter").addEventListener("input", (e) => {
    const q = e.target.value.trim().toLowerCase();
    const hit = (k) => !q || k.toLowerCase().includes(q);
    svg.querySelectorAll(".ag-card").forEach((c) => c.classList.toggle("ag-dim", !hit(c.dataset.app)));
    lone.querySelectorAll(".ag-chip-app").forEach((c) => c.classList.toggle("ag-dim", !hit(c.dataset.app)));
    list.querySelectorAll("tr[data-app]").forEach((r) => { r.hidden = !hit(r.dataset.app); });
    list.querySelectorAll("tbody").forEach((b) => { b.hidden = !b.querySelector("tr[data-app]:not([hidden])"); });
  });
  summary();
}

function drawMap(svg, model, fmt, select, draw) {
  const box = svg.getBoundingClientRect();
  const lay = mapLayout(model.groups, box.width && box.height ? box.width / box.height : 1.6);
  const defs = el("defs", {}, svg);
  const marker = el("marker", { id: "ag-arrow", viewBox: "0 0 10 10", refX: 9, refY: 5, markerWidth: 7, markerHeight: 7, orient: "auto-start-reverse" }, defs);
  el("path", { d: "M0,0L10,5L0,10z", class: "ag-arrow" }, marker);
  const gBoxes = el("g", { class: "ag-boxes" }, svg);
  const gLinks = el("g", { class: "ag-links" }, svg);
  const gCards = el("g", { class: "ag-cards" }, svg);
  for (const b of lay.boxes) {
    el("rect", { class: "ag-region ag-group", x: b.x, y: b.y, width: b.w, height: b.h, rx: 12 }, gBoxes);
    const t = el("text", { class: "ag-region-title", x: b.x + 12, y: b.y + 20 }, gBoxes);
    t.textContent = `${fmt(b.members.length)} applications`;
    const centre = (k) => {
      const p = lay.pos.get(k);
      return { x: p.x + CARD.w / 2, y: p.y + CARD.h / 2 };
    };
    for (const p of pairs(b.members)) {
      const a = centre(p.a), c = centre(p.b);
      const from = clip(a.x, a.y, c.x, c.y), to = clip(c.x, c.y, a.x, a.y);
      const calls = p.out + p.in;
      const g = el("g", { class: "ag-link" + (calls ? "" : " ag-shared"), "data-pair": `${p.a} ${p.b}` }, gLinks);
      el("line", {
        class: "ag-link-line", x1: from.x, y1: from.y, x2: to.x, y2: to.y,
        "stroke-width": (1.2 + Math.log2(1 + calls + p.shared.length)).toFixed(2),
        "marker-end": p.out ? "url(#ag-arrow)" : undefined, "marker-start": p.in ? "url(#ag-arrow)" : undefined,
      }, g);
      const label = el("text", { class: "ag-link-label", x: (from.x + to.x) / 2, y: (from.y + to.y) / 2 - 4 }, g);
      label.textContent = lineText(p, fmt);
      el("title", {}, g).textContent = `${p.a} – ${p.b}: ${lineText(p, fmt)}${p.shared.length ? " (" + p.shared.map((n) => n.label || n.id).join(", ") + ")" : ""}`;
    }
    for (const a of b.members) {
      const p = lay.pos.get(a.key);
      const sev = a.obs && (a.obs.severity === "critical" || a.obs.severity === "attention") ? " ag-sev-" + a.obs.severity : "";
      const g = el("g", { class: "ag-card" + sev, transform: `translate(${p.x},${p.y})`, "data-app": a.key, tabindex: "0" }, gCards);
      el("rect", { class: "ag-card-box", width: CARD.w, height: CARD.h, rx: 8 }, g);
      el("text", { class: "ag-card-title", x: 10, y: 21 }, g).textContent = truncate(a.key, 30);
      el("text", { class: "ag-card-line", x: 10, y: 40 }, g).textContent = truncate(counted(a.kinds, fmt, ["application"]) || "no processes", 38);
      const links = counted(a.links, fmt);
      const live = a.obs ? `${fmt(a.obs.live)} live` : "";
      el("text", { class: "ag-card-line", x: 10, y: 58 }, g).textContent = truncate([links, live].filter(Boolean).join(" · ") || "linked to nothing", 38);
      el("title", {}, g).textContent = `${a.key} · ${fmt(a.size)} nodes`;
      g.addEventListener("click", () => select(g.classList.contains("ag-selected") ? "" : a.key));
      g.addEventListener("dblclick", () => draw([a.key]));
      g.addEventListener("keydown", (e) => { if (e.key === "Enter") select(a.key); });
    }
  }
  return lay;
}

function drawList(list, model, observed, fmt, draw) {
  const cols = listColumns(model, observed);
  let sort = { id: "name", desc: false };
  const sortBy = (rows) => {
    const c = cols.find((x) => x.id === sort.id);
    return [...rows].sort((a, b) => {
      const va = c.get(a), vb = c.get(b);
      const d = c.text ? String(va).localeCompare(String(vb), undefined, { numeric: true }) : va - vb;
      return (sort.desc ? -d : d) || a.key.localeCompare(b.key);
    });
  };
  const render = () => {
    const apps = [...model.apps.values()];
    const groups = capabilityGroups(apps) || [{ title: "", apps }];
    const cell = (c, a) => c.text ? `<td class="ag-list-name">${esc(a.key)}</td>`
      : `<td>${c.show ? esc(c.show(a, fmt)) : fmt(c.get(a))}</td>`;
    list.innerHTML = `<table class="ag-list-table">
      <thead><tr>${cols.map((c) => `<th scope="col" data-sort="${esc(c.id)}" aria-sort="${sort.id === c.id ? (sort.desc ? "descending" : "ascending") : "none"}"
        title="${c.linked ? "Linked to, distinct" : ""}">${esc(c.label)}${sort.id === c.id ? (sort.desc ? " ▾" : " ▴") : ""}</th>`).join("")}<th></th></tr></thead>
      ${groups.map((g) => `<tbody>
        ${g.title ? `<tr class="ag-list-group"><th colspan="${cols.length + 1}" scope="rowgroup">${esc(g.title)} · ${fmt(g.apps.length)}</th></tr>` : ""}
        ${sortBy(g.apps).map((a) => `<tr data-app="${esc(a.key)}"${a.obs && a.obs.severity === "critical" ? ' class="ag-sev-critical"' : ""}>
          ${cols.map((c) => cell(c, a)).join("")}<td><button type="button" class="btn ghost small" data-draw="${esc(a.key)}">Draw</button></td></tr>`).join("")}
      </tbody>`).join("")}
    </table>`;
    list.querySelectorAll("[data-sort]").forEach((th) => th.addEventListener("click", () => {
      const id = th.dataset.sort;
      sort = { id, desc: sort.id === id ? !sort.desc : id !== "name" };
      render();
      const f = list.ownerDocument.querySelector("#ag-filter");
      if (f && f.value) f.dispatchEvent(new Event("input"));
    }));
    list.querySelectorAll("[data-draw]").forEach((b) => b.addEventListener("click", () => draw([b.dataset.draw])));
  };
  render();
}
