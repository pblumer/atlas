// The query console of Atlas Graph (ADR-0592, AKE11 part B): Atlas Graph Query in an
// editor, its answer drawn as a graph, a table and JSON, and the graph explored one
// node at a time, as the owner approved in the mockups of 2026-12-10.
//
// Everything it shows comes from POST /api/v1/knowledge/cypher, which answers for
// what the reader may see: a relationship to something hidden is neither drawn nor
// counted, here or in a neighbour's "+n". Exploring a node asks the same route for
// that node's relationships, so it is a query like any other, audited like one.
//
// The layout is a small force simulation with no randomness: the same answer lands
// the same way, and exploring moves only what it adds, so what the reader has found
// stays where they found it. It runs in the browser with no bundler (ADR-0012).

import { fmtCount } from "./numfmt.js";
import { fmtTime } from "./datefmt.js";
import { esc, SVG, kindOf, SEVERITY, el, panZoom, applicationOf } from "./atlas-graph-shared.js";
import { onStarmap, starmapHash, RETURN_KEY } from "./atlas-graph-starmap.js";
import { attachCompletion } from "./atlas-graph-complete.js";
import { readSaved, writeSaved, saveQuery, renameSaved, removeSaved, changedFrom, MAX_NAME } from "./atlas-graph-saved.js";

const CYPHER = "/api/v1/knowledge/cypher";
const SCHEMA = "/api/v1/knowledge/schema";

// NEIGHBOURS is the most relationships one node offers at once; a node with more
// says so and offers the first ones.
export const NEIGHBOURS = 200;

// HISTORY_KEY keeps the reader's last queries in this browser, never on the server:
// a query's text can carry content, which is why the audit log keeps only its digest.
export const HISTORY_KEY = "atlas.graph.queries";
const HISTORY_MAX = 20;

// HASH_MAX is the longest query the route carries; a longer one runs but is not
// written into the address.
const HASH_MAX = 4000;

// EXAMPLES are questions that read any estate. observed marks those that need the
// starmap's numbers.
export const EXAMPLES = [
  { title: "Applications and their processes", query: "MATCH (a:application)-[c:contains]->(p:process)\nRETURN a, c, p\nLIMIT 100" },
  { title: "Capabilities nothing realizes", query: "MATCH (c:capability)\nWHERE NOT EXISTS { MATCH (:process)-[:realizes]->(c) }\nRETURN c" },
  { title: "Workers more than one application uses", query: "MATCH (a:application)-[:contains]->(:process)-[:uses]->(w:worker)\nWITH w, count(DISTINCT a) AS apps\nWHERE apps > 1\nRETURN w.name AS worker, apps\nORDER BY apps DESC" },
  { title: "Long call chains", query: "MATCH path = (a:process)-[:calls*1..16]->(b:process)\nWHERE length(path) > 3\nRETURN path\nLIMIT 20" },
  { title: "Policies and what they govern", query: "MATCH (pol:policy)-[g:governs]->(x)\nRETURN pol, g, x" },
  { title: "Statements nobody has verified", query: "MATCH (s)-[r]->(o)\nWHERE r.verification = \"unverified\"\nRETURN s, r, o\nLIMIT 100" },
  { title: "How many of each kind", query: "MATCH (n)\nRETURN n.kind AS kind, count(*) AS nodes\nORDER BY nodes DESC" },
  { title: "Processes with live instances", observed: true, query: "MATCH (a:application)-[:contains]->(p:process)\nWHERE p.live > 0\nRETURN a.name AS application, p.name AS process, p.live AS live\nORDER BY live DESC" },
  { title: "Workers in trouble and who uses them", observed: true, query: "MATCH (p:process)-[u:uses]->(w:worker)\nWHERE w.severity <> \"ok\"\nRETURN p, u, w" },
];

// ---- the text ----

const KEYWORDS = new Set(("MATCH OPTIONAL WHERE WITH RETURN DISTINCT ORDER BY SKIP LIMIT AS AND OR XOR NOT IN " +
  "STARTS ENDS CONTAINS IS NULL TRUE FALSE EXISTS ASC DESC ASCENDING DESCENDING CREATE MERGE DELETE DETACH SET " +
  "REMOVE CALL YIELD UNWIND UNION ALL FOREACH LOAD CSV CASE WHEN THEN ELSE END").split(" "));

const TOKEN = /(\/\/[^\n]*|\/\*[\s\S]*?(?:\*\/|$))|("(?:[^"\\\n]|\\.)*"?|'(?:[^'\\\n]|\\.)*'?)|(`[^`\n]*`?)|(\$[A-Za-z_][A-Za-z0-9_]*)|(\d+(?:\.\d+)?)|([A-Za-z_][A-Za-z0-9_]*)|(\s+)|([\s\S])/g;

// tokens splits a query into what the editor colours: comment, string, param,
// number, keyword, label (a kind after a colon), fn (a name before a bracket), name,
// space and punct. Each token has its text and where it starts.
export function tokens(text) {
  const out = [];
  for (const m of text.matchAll(TOKEN)) {
    let type = "punct";
    if (m[1]) type = "comment";
    else if (m[2]) type = "string";
    else if (m[3]) type = "name";
    else if (m[4]) type = "param";
    else if (m[5]) type = "number";
    else if (m[6]) type = "word";
    else if (m[7]) type = "space";
    out.push({ type, text: m[0], start: m.index });
  }
  const solid = (i, step) => { for (let j = i + step; j >= 0 && j < out.length; j += step) if (out[j].type !== "space") return out[j]; return null; };
  out.forEach((t, i) => {
    if (t.type !== "word") return;
    const before = solid(i, -1), after = solid(i, 1);
    if (before && before.text === ":") t.type = "label";
    else if (KEYWORDS.has(t.text.toUpperCase())) t.type = "keyword";
    else if (after && after.text === "(") t.type = "fn";
    else t.type = "name";
  });
  return out;
}

// highlight is the editor's coloured copy of text. mark, {start, end}, is the part a
// refusal names; it is underlined.
export function highlight(text, mark) {
  let html = "";
  // A mark at the very end underlines the space after the text.
  if (mark && mark.start >= text.length) return highlight(text).slice(0, -2) + `<span class="agq-err"> </span>\n `;
  if (mark && mark.end > text.length) mark = { start: mark.start, end: text.length };
  const cuts = mark ? [mark.start, mark.end] : [];
  for (const t of tokens(text)) {
    const end = t.start + t.text.length;
    const cls = t.type === "space" || t.type === "punct" ? "" : "agq-t-" + t.type;
    // A token is cut where the mark starts and ends, so the mark is one span.
    const at = [t.start, ...cuts.filter((c) => c > t.start && c < end), end];
    for (let i = 0; i < at.length - 1; i++) {
      if (mark && at[i] === mark.start) html += `<span class="agq-err">`;
      const s = esc(text.slice(at[i], at[i + 1]));
      html += cls ? `<span class="${cls}">${s}</span>` : s;
      if (mark && at[i + 1] === mark.end) html += `</span>`;
    }
  }
  // The copy must end as the text does, or a last empty line has no height.
  return html + "\n ";
}

// offsetOf is where line and column, both from 1, stand in text.
export function offsetOf(text, line, column) {
  let at = 0;
  for (let l = 1; l < line; l++) {
    const nl = text.indexOf("\n", at);
    if (nl < 0) return text.length;
    at = nl + 1;
  }
  return Math.min(text.length, at + Math.max(0, column - 1));
}

// refusalRange is the part of text a refusal names: its feature where the text
// spells it there, else the word at its place, else one character.
export function refusalRange(text, body) {
  if (!body || !body.line) return null;
  const start = offsetOf(text, body.line, body.column || 1);
  if (body.feature && text.slice(start, start + body.feature.length).toUpperCase() === body.feature.toUpperCase()) {
    return { start, end: start + body.feature.length };
  }
  const word = /^[A-Za-z0-9_$]+/.exec(text.slice(start));
  return { start, end: start + (word ? word[0].length : 1) };
}

// literal is s as a Cypher string.
export const literal = (s) => '"' + String(s).replace(/\\/g, "\\\\").replace(/"/g, '\\"') + '"';

// exploreHash opens the console on one node, to follow its relationships from there.
export function exploreHash(id) {
  return writeQueryState({ q: `MATCH (n {id: ${literal(id)}})\nRETURN n`, observed: false });
}

// readQueryState is the console's state from its route: #/graph?mode=query&q=…&observed=1&p=….
export function readQueryState(hash) {
  const q = new URLSearchParams((hash.split("?")[1]) || "");
  let params = null;
  try { params = q.get("p") ? JSON.parse(q.get("p")) : null; } catch { params = null; }
  return { q: q.get("q") || "", observed: q.get("observed") === "1", params };
}

export function writeQueryState(st) {
  const q = new URLSearchParams({ mode: "query" });
  if (st.q && st.q.length <= HASH_MAX) q.set("q", st.q);
  if (st.observed) q.set("observed", "1");
  if (st.params && Object.keys(st.params).length) q.set("p", JSON.stringify(st.params));
  return "#/graph?" + q.toString();
}

// ---- the answer ----

// valueKind says what a row's value is: null, boolean, number, string, list, node,
// rel, path or map.
export function valueKind(v) {
  if (v === null || v === undefined) return "null";
  if (Array.isArray(v)) return "list";
  if (typeof v === "object") {
    if (Array.isArray(v.nodes) && Array.isArray(v.relationships)) return "path";
    if (typeof v.edge === "string" && typeof v.from === "string" && typeof v.to === "string") return "rel";
    if (typeof v.id === "string" && typeof v.kind === "string") return "node";
    return "map";
  }
  return typeof v;
}

// A calls or uses relationship is one per BPMN element, so two from one process to
// one target differ only by their element (ADR-draft-knowledge-edges-per-element).
export const edgeKey = (e) => `${e.edge}|${e.from}|${e.to}|${e.assertion || ""}|${e.element || ""}`;
const takenKey = (e) => `${e.edge}|${e.from}|${e.to}|${e.element || ""}`;

export const nameOf = (n) => (n && (n.label || n.id.slice(n.id.indexOf(":") + 1))) || "";

// plain is a value as text, for a table cell, a list and CSV.
export function plain(v, quote = true) {
  switch (valueKind(v)) {
    case "null": return "null";
    case "string": return quote ? JSON.stringify(v) : v;
    case "list": return "[" + v.map((x) => plain(x, quote)).join(", ") + "]";
    case "node": return nameOf(v);
    case "rel": return v.edge;
    case "path": return `path of ${v.relationships.length}`;
    case "map": return JSON.stringify(v);
    default: return String(v);
  }
}

// csv is the answer's rows as comma-separated text, one line per row.
export function csv(answer) {
  const cell = (v) => {
    const s = plain(v, false);
    return /[",\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
  };
  return [answer.columns.map(cell), ...answer.rows.map((r) => r.map(cell))].map((r) => r.join(",")).join("\n") + "\n";
}

// ---- the layout ----

export const NODE_W = 156, NODE_H = 30;
const SPRING = 230;

// settle places ids. pos holds the places already given and is filled in; only the
// ids in moving move, and of those not the pinned. A new node starts beside the first
// placed node it is joined to, so exploring grows the picture where the reader looks.
export function settle(ids, edges, pos, { moving } = {}) {
  const move = new Set([...(moving || ids)].filter((id) => !(pos.get(id) && pos.get(id).pinned)));
  const near = new Map(), kids = new Map();
  for (const e of edges) {
    for (const [a, b] of [[e.from, e.to], [e.to, e.from]]) {
      if (!near.has(a)) near.set(a, []);
      near.get(a).push(b);
    }
  }
  let loose = 0;
  for (const id of ids) {
    if (pos.has(id)) continue;
    const parent = (near.get(id) || []).find((o) => o !== id && pos.has(o));
    if (parent) {
      const k = kids.get(parent) || 0;
      kids.set(parent, k + 1);
      const p = pos.get(parent), a = k * 2.39996 + 0.5, r = SPRING + 40 * Math.floor(k / 8);
      pos.set(id, { x: p.x + Math.cos(a) * r, y: p.y + Math.sin(a) * r });
    } else {
      const a = loose * 2.39996, r = 120 * Math.sqrt(loose);
      pos.set(id, { x: Math.cos(a) * r * 1.4, y: Math.sin(a) * r });
      loose++;
    }
    move.add(id);
  }
  if (!move.size) return pos;
  const all = ids.filter((id) => pos.has(id));
  const turns = move.size > 250 ? 80 : move.size > 100 ? 150 : 300;
  for (let i = 0; i < turns; i++) {
    const heat = 40 * (1 - i / turns) + 2;
    const push = new Map([...move].map((id) => [id, { x: 0, y: 0 }]));
    for (const a of move) {
      const pa = pos.get(a), f = push.get(a);
      for (const b of all) {
        if (a === b) continue;
        const pb = pos.get(b);
        let dx = pa.x - pb.x, dy = pa.y - pb.y;
        if (dx === 0 && dy === 0) { dx = a < b ? 1 : -1; dy = 0.5; }
        // Boxes are wide: distance counts horizontal room at half.
        const d2 = Math.max((dx / 2) * (dx / 2) + dy * dy, 64);
        const k = 90000 / d2;
        const d = Math.sqrt(dx * dx + dy * dy);
        f.x += (dx / d) * k; f.y += (dy / d) * k;
      }
      for (const b of near.get(a) || []) {
        if (b === a || !pos.has(b)) continue;
        const pb = pos.get(b), dx = pb.x - pa.x, dy = pb.y - pa.y, d = Math.sqrt(dx * dx + dy * dy) || 1;
        const k = (d - SPRING) * 0.06;
        f.x += (dx / d) * k; f.y += (dy / d) * k;
      }
      f.x -= pa.x * 0.004; f.y -= pa.y * 0.004;
    }
    for (const [id, f] of push) {
      const p = pos.get(id), d = Math.sqrt(f.x * f.x + f.y * f.y);
      if (d > 0) { const s = Math.min(d, heat) / d; p.x += f.x * s; p.y += f.y * s; }
    }
  }
  // Last, no two boxes overlap: the one that may move steps aside.
  for (let round = 0; round < 30; round++) {
    let moved = false;
    for (const a of move) {
      const pa = pos.get(a);
      for (const b of all) {
        if (a === b) continue;
        const pb = pos.get(b), ox = NODE_W + 24 - Math.abs(pa.x - pb.x), oy = NODE_H + 24 - Math.abs(pa.y - pb.y);
        if (ox <= 0 || oy <= 0) continue;
        if (oy < ox) pa.y += (pa.y >= pb.y ? 1 : -1) * oy; else pa.x += (pa.x >= pb.x ? 1 : -1) * ox;
        moved = true;
      }
    }
    if (!moved) break;
  }
  return pos;
}

// exit is where a line from a box's centre at (x, y) toward (tx, ty) leaves the box.
function exit(x, y, tx, ty, pad = 2) {
  const dx = tx - x, dy = ty - y;
  if (!dx && !dy) return { x, y };
  const t = Math.min(dx ? (NODE_W / 2 + pad) / Math.abs(dx) : Infinity, dy ? (NODE_H / 2 + pad) / Math.abs(dy) : Infinity);
  return { x: x + dx * t, y: y + dy * t };
}

// ---- the console ----

const fmt = (n) => fmtCount(n);

function readHistory() {
  try { return JSON.parse(localStorage.getItem(HISTORY_KEY) || "[]").filter((h) => h && typeof h.q === "string"); } catch { return []; }
}

function remember(entry) {
  const list = [entry, ...readHistory().filter((h) => h.q !== entry.q)].slice(0, HISTORY_MAX);
  try { localStorage.setItem(HISTORY_KEY, JSON.stringify(list)); } catch { /* a full or private store keeps nothing */ }
}

// mountGraphQuery draws the console into root. modes is the Estate | Query switch.
export async function mountGraphQuery(root, { api, now = () => performance.now(), modes = "" } = {}) {
  const st = readQueryState(location.hash);
  root.innerHTML = `<div class="ag-root agq-root" id="ag-root">
    <div class="ag-bar">
      ${modes}
      <span class="muted agq-what" id="agq-what">Atlas Graph Query, a read-only Cypher subset</span>
      <div class="agq-tools">
        <button type="button" class="btn ghost" id="agq-saved" aria-haspopup="menu" aria-expanded="false">Saved ▾</button>
        <button type="button" class="btn ghost" id="agq-history" aria-haspopup="menu" aria-expanded="false">History ▾</button>
        <button type="button" class="btn ghost" id="agq-examples" aria-haspopup="menu" aria-expanded="false">Examples ▾</button>
        <button type="button" class="btn ghost" id="agq-schema">Schema</button>
      </div>
      <div class="agq-pop" id="agq-pop" role="menu" hidden></div>
    </div>
    <div class="agq-editor">
      <div class="agq-code">
        <pre class="agq-hl" id="agq-hl" aria-hidden="true"></pre>
        <textarea class="agq-text" id="agq-text" spellcheck="false" autocapitalize="off" autocomplete="off"
          aria-label="Query" placeholder="MATCH (p:process)-[:uses]->(w:worker) RETURN p, w"></textarea>
      </div>
      <div class="agq-eside">
        <div class="agq-row"><button type="button" class="btn" id="agq-run">Run</button>
          <button type="button" class="btn ghost" id="agq-save" aria-haspopup="dialog" aria-expanded="false">Save…</button><span class="muted">Ctrl+Enter</span></div>
        <div class="agq-row"><button type="button" class="ag-chip" id="agq-observed" aria-pressed="${st.observed}"
          title="Allows live, completed, severity and taken, and adds the starmap's numbers to the answer">Observed</button>
          <span class="muted">numbers from the starmap</span></div>
        <div class="agq-row"><button type="button" class="agq-link" id="agq-params-toggle" aria-expanded="false">Parameters: <b id="agq-params-n">none</b></button></div>
        <textarea class="agq-params" id="agq-params" hidden spellcheck="false" aria-label="Parameters as JSON"
          placeholder='{"app": "application:orders"}'></textarea>
      </div>
    </div>
    <div class="ag-main">
      <div class="ag-stage" id="ag-stage">
        <div class="agq-tabs" role="tablist" aria-label="Answer">
          <button type="button" role="tab" class="agq-tab" data-tab="graph" aria-selected="true">Graph</button>
          <button type="button" role="tab" class="agq-tab" data-tab="table" aria-selected="false">Table</button>
          <button type="button" role="tab" class="agq-tab" data-tab="json" aria-selected="false">JSON</button>
          <span class="agq-meta" id="agq-meta"></span>
        </div>
        <div class="ag-banner" id="ag-banner" role="status"></div>
        <div class="agq-pane agq-graph" id="agq-graph">
          <svg class="ag-canvas agq-canvas" id="agq-canvas" xmlns="${SVG}" role="img" aria-label="The answer as a graph"></svg>
          <div class="agq-trail" id="agq-trail" hidden></div>
          <div class="agq-zoom">
            <button type="button" class="btn ghost" data-zoom="in" title="Zoom in" aria-label="Zoom in">+</button>
            <button type="button" class="btn ghost" data-zoom="out" title="Zoom out" aria-label="Zoom out">−</button>
            <button type="button" class="btn ghost" data-zoom="fit" title="Fit to the window">Fit</button>
          </div>
          <div class="agq-menu" id="agq-menu" role="menu" hidden></div>
        </div>
        <div class="agq-pane agq-scroll" id="agq-table" hidden></div>
        <div class="agq-pane agq-scroll" id="agq-json" hidden><pre class="agq-jsontext" id="agq-jsontext"></pre></div>
        <div class="ag-message" id="ag-message" hidden></div>
      </div>
      <aside class="ag-side" id="ag-side" aria-label="Details"></aside>
    </div>
    <div class="ag-legend" id="ag-legend">
      <span><i class="ag-key ag-derived"></i>Derived</span>
      <span><i class="ag-key ag-modeled"></i>Modeled</span>
      <span><i class="ag-key ag-asserted"></i>Asserted</span>
      <span><i class="ag-line ag-line-verified"></i>verified</span>
      <span><i class="ag-line ag-line-unverified"></i>unverified</span>
      <span><i class="ag-ring ag-ring-critical"></i>critical</span>
      <span><i class="ag-ring ag-ring-attention"></i>attention</span>
      <span class="agq-hint">Click a node for its relationships · double-click to show them all · right-click for more</span>
    </div>
  </div>`;
  const $ = (sel) => root.querySelector(sel);
  const text = $("#agq-text"), hl = $("#agq-hl"), svg = $("#agq-canvas"), side = $("#ag-side"), frame = $("#ag-root");
  let mark = null;

  // ---- the editor ----
  const paint = () => {
    hl.innerHTML = highlight(text.value, mark);
    const lines = text.value.split("\n").length;
    text.style.height = hl.style.height = `${Math.min(12, Math.max(3, lines)) * 21 + 20}px`;
    hl.scrollTop = text.scrollTop; hl.scrollLeft = text.scrollLeft;
  };
  text.value = st.q;
  text.addEventListener("input", () => { mark = null; paint(); });
  text.addEventListener("scroll", () => { hl.scrollTop = text.scrollTop; hl.scrollLeft = text.scrollLeft; });
  text.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); run(); }
  });
  paint();
  const setText = (q) => { text.value = q; mark = null; paint(); text.focus(); };

  let observed = st.observed;
  const obsBtn = $("#agq-observed");
  obsBtn.addEventListener("click", () => { observed = !observed; obsBtn.setAttribute("aria-pressed", String(observed)); });

  const params = $("#agq-params");
  params.value = st.params ? JSON.stringify(st.params) : "";
  const paramsCount = () => {
    let n = 0;
    try { n = params.value.trim() ? Object.keys(JSON.parse(params.value)).length : 0; } catch { n = -1; }
    $("#agq-params-n").textContent = n < 0 ? "not JSON" : n === 0 ? "none" : String(n);
  };
  paramsCount();
  params.addEventListener("input", paramsCount);
  $("#agq-params-toggle").addEventListener("click", (e) => {
    params.hidden = !params.hidden;
    e.currentTarget.setAttribute("aria-expanded", String(!params.hidden));
    if (!params.hidden) params.focus();
  });

  // ---- menus ----
  const pop = $("#agq-pop"), menu = $("#agq-menu");
  const closeMenus = () => {
    pop.hidden = true; menu.hidden = true;
    root.querySelectorAll("[aria-expanded='true'][aria-haspopup]").forEach((b) => b.setAttribute("aria-expanded", "false"));
  };
  root.addEventListener("keydown", (e) => { if (e.key === "Escape") closeMenus(); });
  root.addEventListener("pointerdown", (e) => { if (!e.target.closest(".agq-pop, .agq-menu, [aria-haspopup]")) closeMenus(); });
  const openPop = (btn, items, empty) => {
    const open = btn.getAttribute("aria-expanded") === "true";
    closeMenus();
    if (open) return;
    pop.setAttribute("role", "menu");
    pop.removeAttribute("aria-label");
    pop.innerHTML = items.length
      ? items.map((it, i) => `<button type="button" role="menuitem" data-i="${i}"><b>${esc(it.title)}</b>${it.sub ? `<span class="muted">${esc(it.sub)}</span>` : ""}</button>`).join("")
      : `<p class="muted">${esc(empty)}</p>`;
    placePop(btn);
    btn.setAttribute("aria-expanded", "true");
    pop.querySelectorAll("[data-i]").forEach((b) => b.addEventListener("click", () => { closeMenus(); items[+b.dataset.i].pick(); }));
  };
  // placePop puts the popover under btn, its right edge on btn's.
  function placePop(btn) {
    const r = btn.getBoundingClientRect(), base = root.getBoundingClientRect();
    pop.style.top = `${r.bottom - base.top + 4}px`;
    pop.style.right = `${Math.max(0, base.right - r.right)}px`;
    pop.hidden = false;
  }
  const oneLine = (q) => q.replace(/\s+/g, " ").trim();
  $("#agq-history").addEventListener("click", (e) => openPop(e.currentTarget, readHistory().map((h) => ({
    title: oneLine(h.q).slice(0, 90), sub: h.observed ? "observed" : "",
    pick: () => { current = null; setText(h.q); setObserved(!!h.observed); },
  })), "Queries you run in this browser are listed here."));
  $("#agq-examples").addEventListener("click", (e) => openPop(e.currentTarget, EXAMPLES.map((x) => ({
    title: x.title, sub: oneLine(x.query).slice(0, 70) + (x.observed ? " · observed" : ""),
    pick: () => { current = null; setText(x.query); setObserved(!!x.observed); run(); },
  })), ""));
  function setObserved(on) { observed = on; obsBtn.setAttribute("aria-pressed", String(on)); showWhat(); }

  // The schema is read once, when the panel or the completion first needs it.
  let schema = null, schemaAsk = null;
  const loadSchema = () => (schemaAsk ||= api("GET", SCHEMA).then((s) => (schema = s), (err) => { schemaAsk = null; throw err; }));
  $("#agq-schema").addEventListener("click", async () => {
    selected = null;
    try { await loadSchema(); } catch (err) { side.innerHTML = `<h2>Schema</h2><p>${esc(err.message)}</p>`; return; }
    showSchema();
  });

  // ---- completion ----
  attachCompletion({
    text, hl, host: frame,
    context: async () => {
      try { await loadSchema(); } catch { /* without the schema, keywords and parameters are still proposed */ }
      return { schema, observed, params: paramsNow() || null };
    },
  });

  // ---- saved queries ----
  // current is the saved query in the editor, kept to say when the editor has left it.
  let current = null;
  function paramsNow() {
    if (!params.value.trim()) return null;
    try { const p = JSON.parse(params.value); return p && typeof p === "object" && !Array.isArray(p) ? p : undefined; } catch { return undefined; }
  }
  const editorNow = () => ({ q: text.value, observed, params: paramsNow() });
  function showWhat() {
    const what = $("#agq-what");
    if (!current) { what.textContent = "Atlas Graph Query, a read-only Cypher subset"; return; }
    const changed = changedFrom(current, editorNow());
    what.innerHTML = `<span class="agq-current">Saved query: <b>${esc(current.name)}</b>${changed
      ? ` <span class="agq-changed">● changed</span> <button type="button" class="agq-link" id="agq-resave">Save</button> · <button type="button" class="agq-link" id="agq-saveas" aria-haspopup="dialog">Save as new…</button>` : ""}</span>`;
    what.querySelector("#agq-resave")?.addEventListener("click", () => store({ ...current, ...editorNow() }));
    what.querySelector("#agq-saveas")?.addEventListener("click", (e) => saveBox(e.currentTarget, true));
  }
  text.addEventListener("input", showWhat);
  obsBtn.addEventListener("click", showWhat);
  params.addEventListener("input", showWhat);

  // store saves entry and makes it the current one; it says so when it cannot.
  function store(entry) {
    if (paramsNow() === undefined) return { error: "The parameters are not a JSON object." };
    const r = saveQuery(readSaved(localStorage), entry);
    if (r.error) return r;
    if (!writeSaved(localStorage, r.queries)) return { error: "This browser did not keep it: its storage is full or switched off." };
    current = r.saved;
    showWhat();
    return r;
  }

  function saveBox(btn, asNew) {
    const open = btn.getAttribute("aria-expanded") === "true";
    closeMenus();
    if (open) return;
    const e = editorNow();
    const what = [e.observed ? "with Observed" : "with Observed off", e.params ? `${fmt(Object.keys(e.params).length)} parameter${Object.keys(e.params).length === 1 ? "" : "s"}` : "no parameters"].join(", ");
    pop.setAttribute("role", "dialog");
    pop.setAttribute("aria-label", "Save the query");
    pop.innerHTML = `<form class="agq-savebox" novalidate>
      <label for="agq-save-name">Name</label>
      <input id="agq-save-name" maxlength="${MAX_NAME}" autocomplete="off" value="${esc(current && !asNew ? current.name : "")}">
      <p class="agq-save-err" id="agq-save-err" role="alert" hidden></p>
      <div class="agq-row"><span class="muted">${esc(what)}</span>
        <button type="button" class="btn ghost" data-cancel>Cancel</button><button type="submit" class="btn">Save</button></div>
      <p class="muted agq-small">Kept in this browser. Share a query by its link.</p></form>`;
    placePop(btn);
    btn.setAttribute("aria-expanded", "true");
    const input = pop.querySelector("input");
    input.focus(); input.select();
    pop.querySelector("[data-cancel]").addEventListener("click", closeMenus);
    pop.querySelector("form").addEventListener("submit", (ev) => {
      ev.preventDefault();
      if (!text.value.trim()) return fail("There is no query to save.");
      const r = store({ id: asNew ? undefined : current?.id, name: input.value, ...editorNow() });
      if (r.error) return fail(r.error);
      closeMenus();
      banner(`${r.replaced ? "Saved over" : "Saved as"} <b>${esc(r.saved.name)}</b>.`);
    });
    function fail(msg) { const p = pop.querySelector("#agq-save-err"); p.textContent = msg; p.hidden = false; }
  }
  $("#agq-save").addEventListener("click", (e) => saveBox(e.currentTarget, !current));

  $("#agq-saved").addEventListener("click", (e) => savedList(e.currentTarget));
  function savedList(btn, keepOpen) {
    const open = btn.getAttribute("aria-expanded") === "true";
    if (!keepOpen) { closeMenus(); if (open) return; }
    const list = readSaved(localStorage);
    pop.setAttribute("role", "menu");
    pop.innerHTML = (list.length ? list.map((s, i) => `<div class="agq-saved-r" data-s="${i}">
        <button type="button" role="menuitem" class="agq-saved-pick" data-pick="${i}"><b>${esc(s.name)}${s.observed ? `<span class="agq-tag">observed</span>` : ""}${s.params ? Object.keys(s.params).map((k) => `<span class="agq-tag">$${esc(k)}</span>`).join("") : ""}</b>
          <span class="muted">${esc(oneLine(s.q).slice(0, 80))}</span></button>
        <span class="agq-saved-a"><button type="button" class="agq-link" data-rename="${i}">Rename</button><button type="button" class="agq-link" data-del="${i}">Delete</button></span></div>`).join("")
      : `<p class="muted">Save a query with <b>Save…</b> beside Run to find it here.</p>`) +
      `<p class="muted agq-small agq-saved-f">Kept in this browser, like the starmap's saved views. Share a query by its link.</p>`;
    placePop(btn);
    btn.setAttribute("aria-expanded", "true");
    // Drawn again after a change: the focus stays in the list, so Escape still closes it.
    if (keepOpen) (pop.querySelector("button") || btn).focus();
    const again = () => savedList(btn, true);
    pop.querySelectorAll("[data-pick]").forEach((b) => b.addEventListener("click", () => {
      const s = list[+b.dataset.pick];
      closeMenus();
      current = s;
      params.value = s.params ? JSON.stringify(s.params) : "";
      paramsCount();
      setObserved(!!s.observed);
      setText(s.q);
      showWhat();
      run();
    }));
    pop.querySelectorAll("[data-del]").forEach((b) => b.addEventListener("click", () => {
      const s = list[+b.dataset.del];
      if (b.dataset.sure !== "1") { b.dataset.sure = "1"; b.textContent = "Really delete?"; return; }
      writeSaved(localStorage, removeSaved(list, s.id));
      if (current && current.id === s.id) { current = null; showWhat(); }
      again();
    }));
    pop.querySelectorAll("[data-rename]").forEach((b) => b.addEventListener("click", () => {
      const s = list[+b.dataset.rename];
      const row = b.closest("[data-s]");
      row.innerHTML = `<form class="agq-rename"><input maxlength="${MAX_NAME}" value="${esc(s.name)}" aria-label="New name">
        <button type="submit" class="agq-link">Rename</button><button type="button" class="agq-link" data-back>Cancel</button>
        <p class="agq-save-err" role="alert" hidden></p></form>`;
      const input = row.querySelector("input");
      input.focus(); input.select();
      row.querySelector("[data-back]").addEventListener("click", again);
      row.querySelector("form").addEventListener("submit", (ev) => {
        ev.preventDefault();
        const r = renameSaved(list, s.id, input.value);
        if (r.error || !writeSaved(localStorage, r.queries)) {
          const p = row.querySelector(".agq-save-err"); p.textContent = r.error || "This browser did not keep it."; p.hidden = false; return;
        }
        if (current && current.id === s.id) { current = { ...current, name: input.value.trim() }; showWhat(); }
        again();
      });
    }));
  }

  // ---- the answer and its graph ----
  let answer = null, ms = 0, tab = "graph", selected = null, unfitted = false;
  const g = {
    nodes: new Map(), edges: new Map(), pos: new Map(), base: { nodes: new Set(), edges: new Set() },
    steps: [], known: new Map(), degree: new Map(), obsNodes: new Map(), taken: new Map(),
  };
  const pz = panZoom(svg, { canPan: (t) => t === svg });
  root.querySelectorAll("[data-zoom]").forEach((b) => b.addEventListener("click", () => {
    if (b.dataset.zoom === "fit") fitAll(); else pz.zoom(b.dataset.zoom === "in" ? 1.5 : 1 / 1.5);
  }));

  root.querySelectorAll("[data-tab]").forEach((b) => b.addEventListener("click", () => { if (!b.disabled) showTab(b.dataset.tab); }));
  function showTab(name) {
    tab = name;
    root.querySelectorAll("[data-tab]").forEach((b) => b.setAttribute("aria-selected", String(b.dataset.tab === name)));
    $("#agq-graph").hidden = name !== "graph";
    $("#agq-table").hidden = name !== "table";
    $("#agq-json").hidden = name !== "json";
    if (name === "graph" && unfitted) requestAnimationFrame(fitAll);
  }

  const banner = (html, cls) => {
    const b = $("#ag-banner");
    b.innerHTML = html || "";
    b.className = "ag-banner" + (cls ? " " + cls : "");
  };
  const message = (html) => {
    const m = $("#ag-message");
    m.hidden = !html;
    m.innerHTML = html || "";
    for (const id of ["#agq-graph", "#agq-table", "#agq-json"]) if (html) $(id).hidden = true;
    if (!html) showTab(tab);
  };

  let seq = 0;
  async function run() {
    const q = text.value.trim();
    if (!q) return;
    let p = null;
    if (params.value.trim()) {
      try { p = JSON.parse(params.value); } catch { p = undefined; }
      if (!p || typeof p !== "object" || Array.isArray(p)) {
        banner(`<b>Not run.</b> The parameters are not a JSON object.`, "ag-warn");
        return;
      }
    }
    const mine = ++seq;
    closeMenus();
    frame.dataset.agqReady = "0";
    $("#agq-run").disabled = true;
    banner(`Running…`);
    const body = { query: text.value };
    if (p) body.parameters = p;
    if (observed) body.observed = true;
    const t0 = now();
    const hash = writeQueryState({ q: text.value, observed, params: p });
    if (location.hash !== hash) history.replaceState(null, "", hash);
    remember({ q: text.value, observed });
    let a;
    try {
      a = await api("POST", CYPHER, body);
    } catch (err) {
      if (mine !== seq) return;
      $("#agq-run").disabled = false;
      return failed(err);
    }
    if (mine !== seq) return;
    $("#agq-run").disabled = false;
    ms = Math.round(now() - t0);
    mark = null; paint();
    show(a);
    frame.dataset.agqReady = "1";
  }
  $("#agq-run").addEventListener("click", run);

  function failed(err) {
    const b = err && err.body;
    const code = b && b.code;
    if (err && err.status === 422 && b && b.line) {
      mark = refusalRange(text.value, b);
      paint();
    }
    if (err && err.status === 503 && code === "knowledge_index_building") {
      banner(`<b>Building.</b> The knowledge index is being built; run the query again in a moment.`, "ag-warn");
    } else if (code === "query_too_large") {
      banner(`<b>Too large.</b> ${esc(b.error || "")}`, "ag-warn");
    } else if (code === "invalid_query") {
      banner(`<b>Not run.</b> ${esc(b.error || "")}`, "agq-error");
    } else {
      banner(`<b>Not run.</b> ${esc((err && err.message) || "The query failed.")}`, "agq-error");
    }
    frame.dataset.agqReady = "1";
  }

  // show takes a new answer: the graph starts again from what it holds.
  function show(a) {
    answer = a;
    Object.assign(g, {
      nodes: new Map(), edges: new Map(), pos: new Map(), steps: [], known: new Map(), degree: new Map(),
      obsNodes: new Map(), taken: new Map(),
    });
    for (const n of (a.graph && a.graph.nodes) || []) g.nodes.set(n.id, n);
    for (const e of (a.graph && a.graph.edges) || []) g.edges.set(edgeKey(e), e);
    g.base = { nodes: new Set(g.nodes.keys()), edges: new Set(g.edges.keys()) };
    observe(a.observed);
    selected = null;
    const drawable = g.nodes.size > 0;
    const gt = root.querySelector('[data-tab="graph"]');
    gt.disabled = !drawable;
    gt.title = drawable ? "" : "The answer holds no nodes or relationships";
    banner(a.partial ? `<b>Partial.</b> The match reached its ${esc(a.partial === "visitCap" ? "visit" : a.partial)} limit, so there may be more rows. Narrow the first MATCH or add a LIMIT.` : "", a.partial ? "ag-warn" : "");
    message("");
    table();
    $("#agq-jsontext").textContent = (() => { const s = JSON.stringify(a, null, 2); return s.length > 200000 ? s.slice(0, 200000) + "\n…" : s; })();
    pz.view.full = null;
    settle(order(), [...g.edges.values()], g.pos);
    showTab(drawable ? "graph" : "table");
    draw();
    fitAll();
    summary();
    degrees();
  }

  function observe(o) {
    if (!o) return;
    for (const [id, n] of Object.entries(o.nodes || {})) g.obsNodes.set(id, n);
    for (const e of o.edges || []) g.taken.set(takenKey(e), e.taken);
  }

  const order = () => [...g.nodes.keys()].sort();

  function meta() {
    const explored = g.steps.length;
    const rows = answer ? answer.rows.length : 0;
    $("#agq-meta").textContent = !answer ? "" : explored
      ? `${fmt(g.nodes.size)} nodes · ${fmt(g.edges.size)} relationships · ${fmt(rows)} row${rows === 1 ? "" : "s"} from the query, ${fmt(explored)} step${explored === 1 ? "" : "s"} explored`
      : `${fmt(rows)} row${rows === 1 ? "" : "s"} · ${fmt(ms)} ms${answer.indexBuiltAt ? " · index built " + fmtTime(answer.indexBuiltAt) : ""}`;
  }

  function fitAll() {
    if (!g.pos.size) return;
    let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
    for (const id of g.nodes.keys()) {
      const p = g.pos.get(id);
      if (!p) continue;
      x0 = Math.min(x0, p.x - NODE_W / 2); x1 = Math.max(x1, p.x + NODE_W / 2);
      y0 = Math.min(y0, p.y - NODE_H / 2 - 12); y1 = Math.max(y1, p.y + NODE_H / 2 + 12);
    }
    // The trail of explored steps stands over the top; nothing is drawn under it.
    if (g.steps.length) y0 -= 44;
    // A small answer is not blown up past its natural size.
    const box = svg.getBoundingClientRect();
    unfitted = !box.width;
    let w = x1 - x0, h = y1 - y0;
    if (box.width && box.height) {
      const minW = box.width * 0.9, minH = box.height * 0.9;
      if (w < minW) { x0 -= (minW - w) / 2; w = minW; }
      if (h < minH) { y0 -= (minH - h) / 2; h = minH; }
      const aspect = box.width / box.height;
      if (w / h < aspect) { const nw = h * aspect; x0 -= (nw - w) / 2; w = nw; } else { const nh = w / aspect; y0 -= (nh - h) / 2; h = nh; }
    }
    pz.fit(w, h, x0, y0);
  }

  // draw paints the graph as it stands: what the answer held and what was explored.
  let els = { nodes: new Map(), edges: [] };
  function draw(fresh = []) {
    svg.textContent = "";
    const defs = el("defs", {}, svg);
    for (const [id, colour] of [["agq-arrow", "#9aa7bd"], ["agq-arrow-modeled", "#2f8a55"], ["agq-arrow-asserted", "#7a4fc4"]]) {
      const m = el("marker", { id, viewBox: "0 0 10 10", refX: 9, refY: 5, markerWidth: 7, markerHeight: 7, orient: "auto-start-reverse" }, defs);
      el("path", { d: "M0,0L10,5L0,10z", fill: colour }, m);
    }
    els = { nodes: new Map(), edges: [] };
    const gEdges = el("g", { class: "ag-edges" }, svg);
    const pairs = new Map();
    for (const e of g.edges.values()) {
      const k = [e.from, e.to].sort().join("|");
      pairs.set(k, (pairs.get(k) || 0) + 1);
    }
    const seen = new Map();
    for (const e of g.edges.values()) {
      if (!g.pos.has(e.from) || !g.pos.has(e.to)) continue;
      const k = [e.from, e.to].sort().join("|");
      const i = seen.get(k) || 0;
      seen.set(k, i + 1);
      const bend = (i - (pairs.get(k) - 1) / 2) * 36 * (e.from < e.to ? 1 : -1);
      const layer = e.layer || "derived";
      const cls = ["ag-edge", "agq-edge", "ag-" + layer];
      if (e.verification) cls.push("ag-" + e.verification);
      const grp = el("g", { class: "agq-rel", "data-edge-key": edgeKey(e) }, gEdges);
      const path = el("path", { class: cls.join(" "), "marker-end": `url(#agq-arrow${layer === "derived" ? "" : "-" + layer})`, fill: "none" }, grp);
      const hit = el("path", { class: "agq-hit", fill: "none" }, grp);
      const taken = g.taken.get(takenKey(e));
      const label = el("text", { class: "agq-elabel", "text-anchor": "middle" }, grp);
      label.textContent = e.edge + (e.element ? ` · ${e.element}` : "") + (taken !== undefined ? ` · ${fmt(taken)}×` : "");
      el("title", {}, grp).textContent = `${e.edge}${e.element ? " from " + e.element + " (" + e.elementType + ")" : ""}${e.verification ? " (" + e.verification + ")" : ""}${taken !== undefined ? " · taken " + fmt(taken) : ""}`;
      const rec = { e, path, hit, label, bend, grp };
      els.edges.push(rec);
      place(rec);
      grp.addEventListener("click", (ev) => { ev.stopPropagation(); selectEdge(e); });
    }
    const gNodes = el("g", { class: "ag-nodes" }, svg);
    for (const id of order()) {
      const n = g.nodes.get(id), p = g.pos.get(id);
      if (!p) continue;
      const k = kindOf(n.kind), o = g.obsNodes.get(id);
      const node = el("g", {
        class: `ag-node agq-node ag-${n.layer || k.layer} ag-k-${n.kind}` + (n.state === "unresolved" ? " ag-unresolved" : "") +
          (id === selected ? " ag-selected" : "") + (fresh.includes(id) ? " agq-new" : "") + (p.pinned ? " agq-pinned" : ""),
        transform: `translate(${p.x},${p.y})`, "data-node-id": id, tabindex: "0",
      }, gNodes);
      el("rect", { class: "agq-halo", x: -NODE_W / 2 - 7, y: -NODE_H / 2 - 7, width: NODE_W + 14, height: NODE_H + 14, rx: k.shape === "circle" ? 22 : 12 }, node);
      el("rect", { class: "ag-shape", x: -NODE_W / 2, y: -NODE_H / 2, width: NODE_W, height: NODE_H, rx: k.shape === "circle" ? 15 : 6 }, node);
      if (o && SEVERITY[o.severity]) el("rect", { class: "ag-sev", x: -NODE_W / 2 - 3, y: -NODE_H / 2 - 3, width: NODE_W + 6, height: NODE_H + 6, rx: 8, stroke: SEVERITY[o.severity] }, node);
      const app = applicationOf(id);
      el("text", { class: "ag-kind", x: -NODE_W / 2 + 8, y: -3 }, node).textContent = k.label + (app && n.kind !== "application" ? " · " + app : "");
      const name = nameOf(n);
      el("text", { class: "ag-label", x: -NODE_W / 2 + 8, y: 10 }, node).textContent = name.length > 22 ? name.slice(0, 21) + "…" : name;
      el("title", {}, node).textContent = `${name} · ${k.label}`;
      const badge = el("g", { class: "agq-more", transform: `translate(${NODE_W / 2},${NODE_H / 2})` }, node);
      els.nodes.set(id, { node, badge });
      bindNode(node, n);
    }
    badges();
    meta();
    trail();
  }

  // place draws one relationship between where its ends stand now.
  function place(rec) {
    const a = g.pos.get(rec.e.from), b = g.pos.get(rec.e.to);
    let d, lx, ly;
    if (rec.e.from === rec.e.to) {
      const x = a.x + NODE_W / 2 - 20, y = a.y - NODE_H / 2;
      d = `M${x - 14},${y} C${x - 30},${y - 50} ${x + 30},${y - 50} ${x + 14},${y}`;
      lx = x; ly = y - 42;
    } else {
      const mx = (a.x + b.x) / 2, my = (a.y + b.y) / 2, dx = b.x - a.x, dy = b.y - a.y, len = Math.hypot(dx, dy) || 1;
      const cx = mx - (dy / len) * rec.bend, cy = my + (dx / len) * rec.bend;
      const s = exit(a.x, a.y, cx, cy), t = exit(b.x, b.y, cx, cy, 5);
      d = rec.bend ? `M${s.x},${s.y} Q${cx},${cy} ${t.x},${t.y}` : `M${s.x},${s.y} L${t.x},${t.y}`;
      lx = rec.bend ? (s.x + 2 * cx + t.x) / 4 : (s.x + t.x) / 2;
      ly = (rec.bend ? (s.y + 2 * cy + t.y) / 4 : (s.y + t.y) / 2) - 4;
    }
    rec.path.setAttribute("d", d);
    rec.hit.setAttribute("d", d);
    rec.label.setAttribute("x", lx.toFixed(1));
    rec.label.setAttribute("y", ly.toFixed(1));
  }

  // hidden is how many of a node's relationships the reader may see but the graph
  // does not show; "+" when it has more than the console asked for.
  function hidden(id) {
    const k = g.known.get(id);
    if (k) {
      const n = k.rels.filter((r) => !g.edges.has(edgeKey(r.rel))).length;
      return n ? fmt(n) + (k.truncated ? "+" : "") : k.truncated ? "+" : "";
    }
    if (!g.degree.has(id)) return "";
    let shown = 0;
    for (const e of g.edges.values()) if (e.from === id || e.to === id) shown++;
    const n = g.degree.get(id) - shown;
    return n > 0 ? fmt(n) : "";
  }

  function badges() {
    for (const [id, { badge }] of els.nodes) {
      badge.textContent = "";
      const n = hidden(id);
      if (!n) continue;
      el("circle", { r: 10 }, badge);
      el("text", { y: 3.5, "text-anchor": "middle" }, badge).textContent = "+" + n;
      el("title", {}, badge).textContent = `${n} more relationship${n === "1" ? "" : "s"}; double-click to show them`;
    }
  }

  // degrees asks how many relationships each drawn node has, for its "+n". A
  // refusal leaves the badges out; it says nothing about the answer.
  async function degrees() {
    const ids = order().filter((id) => !g.degree.has(id) && !g.known.has(id)).slice(0, 500);
    if (!ids.length) return;
    const mine = seq;
    try {
      const a = await api("POST", CYPHER, {
        query: "MATCH (n)-[r]-()\nWHERE n.id IN $ids\nRETURN n.id AS id, count(r) AS degree", parameters: { ids },
      });
      if (mine !== seq) return;
      for (const [id, d] of a.rows) g.degree.set(id, d);
      badges();
    } catch { /* no badges */ }
  }

  // neighbours asks the route for a node's relationships, as the reader may see them.
  async function neighbours(id) {
    if (g.known.has(id)) return g.known.get(id);
    const a = await api("POST", CYPHER, {
      query: `MATCH (n {id: $id})-[r]-(m)\nRETURN r, m\nLIMIT ${NEIGHBOURS + 1}`, parameters: { id }, ...(observed ? { observed: true } : {}),
    });
    const rows = a.rows.slice(0, NEIGHBOURS);
    const k = { rels: rows.map(([rel, other]) => ({ rel, other })), truncated: a.rows.length > NEIGHBOURS };
    observe(a.observed);
    g.known.set(id, k);
    return k;
  }

  // ---- exploring ----

  // apply makes one step: what it adds and what it takes away, kept so it can be
  // undone.
  function apply(step, fresh = []) {
    for (const n of step.removeNodes || []) g.nodes.delete(n.id);
    for (const e of step.removeEdges || []) g.edges.delete(edgeKey(e));
    for (const n of step.addNodes || []) g.nodes.set(n.id, n);
    for (const e of step.addEdges || []) g.edges.set(edgeKey(e), e);
    g.steps.push(step);
    settle(order(), [...g.edges.values()], g.pos, { moving: new Set(fresh) });
    if (selected && !g.nodes.has(selected)) selected = null;
    draw(fresh);
    // What a step adds stays in sight: the view widens when it falls outside.
    const v = pz.view;
    if (fresh.some((id) => { const p = g.pos.get(id); return p.x - NODE_W / 2 < v.x || p.x + NODE_W / 2 > v.x + v.w || p.y - NODE_H < v.y || p.y + NODE_H > v.y + v.h; })) fitAll();
    if (fresh.length) setTimeout(() => svg.querySelectorAll(".agq-new").forEach((n) => n.classList.remove("agq-new")), 1600);
    refreshSide();
    degrees();
  }

  function undo(to = g.steps.length - 1) {
    while (g.steps.length > to) {
      const s = g.steps.pop();
      for (const n of s.addNodes || []) g.nodes.delete(n.id);
      for (const e of s.addEdges || []) g.edges.delete(edgeKey(e));
      for (const n of s.removeNodes || []) g.nodes.set(n.id, n);
      for (const e of s.removeEdges || []) g.edges.set(edgeKey(e), e);
    }
    if (selected && !g.nodes.has(selected)) selected = null;
    draw();
    refreshSide();
  }

  // reveal shows the relationships of id that filter keeps, and the nodes at their
  // other ends.
  async function reveal(id, filter = () => true) {
    let k;
    try { k = await neighbours(id); } catch (err) { banner(`<b>Not shown.</b> ${esc(err.message)}`, "agq-error"); return; }
    const addNodes = [], addEdges = [];
    for (const { rel, other } of k.rels) {
      if (!filter(rel)) continue;
      if (!g.nodes.has(other.id) && !addNodes.some((n) => n.id === other.id)) addNodes.push(other);
      if (!g.edges.has(edgeKey(rel)) && !addEdges.some((e) => edgeKey(e) === edgeKey(rel))) addEdges.push(rel);
    }
    if (!addNodes.length && !addEdges.length) return;
    apply({ label: `${nameOf(g.nodes.get(id))} +${addNodes.length}`, addNodes, addEdges }, addNodes.map((n) => n.id));
  }

  // collapse takes away what exploring added around id: its relationships the answer
  // did not hold, and the nodes left joined to nothing.
  function collapse(id) {
    const removeEdges = [...g.edges.values()].filter((e) => (e.from === id || e.to === id) && !g.base.edges.has(edgeKey(e)));
    if (!removeEdges.length) return;
    const gone = new Set(removeEdges.map(edgeKey));
    const removeNodes = [];
    for (const n of g.nodes.values()) {
      if (n.id === id || g.base.nodes.has(n.id)) continue;
      const joined = [...g.edges.values()].some((e) => !gone.has(edgeKey(e)) && (e.from === n.id || e.to === n.id));
      if (!joined) removeNodes.push(n);
    }
    apply({ label: `${nameOf(g.nodes.get(id))} hidden around`, removeNodes, removeEdges });
  }

  function hideNode(id) {
    const n = g.nodes.get(id);
    apply({ label: `${nameOf(n)} hidden`, removeNodes: [n], removeEdges: [...g.edges.values()].filter((e) => e.from === id || e.to === id) });
  }

  function trail() {
    const t = $("#agq-trail");
    t.hidden = !g.steps.length;
    if (!g.steps.length) return;
    t.innerHTML = `<button type="button" class="agq-link" data-undo title="Undo the last step" aria-label="Undo the last step">↶</button>
      <button type="button" class="agq-link agq-crumb" data-to="0">Answer (${fmt(g.base.nodes.size)})</button>
      ${g.steps.map((s, i) => `<span class="agq-sep">›</span><button type="button" class="agq-link agq-crumb${i === g.steps.length - 1 ? " agq-here" : ""}" data-to="${i + 1}">${esc(s.label)}</button>`).join("")}
      <button type="button" class="agq-link agq-reset" data-to="0">Reset</button>`;
    t.querySelector("[data-undo]").addEventListener("click", () => undo());
    t.querySelectorAll("[data-to]").forEach((b) => b.addEventListener("click", () => undo(+b.dataset.to)));
  }

  // ---- pointing, clicking, dragging ----

  function bindNode(node, n) {
    let press = null;
    node.addEventListener("pointerdown", (e) => {
      if (e.button !== 0) return;
      e.stopPropagation();
      press = { x: e.clientX, y: e.clientY, moved: false };
      node.setPointerCapture?.(e.pointerId);
    });
    node.addEventListener("pointermove", (e) => {
      if (!press) return;
      if (!press.moved && Math.hypot(e.clientX - press.x, e.clientY - press.y) < 4) return;
      press.moved = true;
      const p = g.pos.get(n.id), u = pz.toUser(e.clientX, e.clientY);
      p.x = u.x; p.y = u.y; p.pinned = true;
      node.setAttribute("transform", `translate(${p.x},${p.y})`);
      node.classList.add("agq-pinned");
      for (const rec of els.edges) if (rec.e.from === n.id || rec.e.to === n.id) place(rec);
    });
    node.addEventListener("pointerup", () => {
      const was = press;
      press = null;
      if (was && !was.moved) select(n.id);
    });
    node.addEventListener("dblclick", (e) => { e.stopPropagation(); reveal(n.id); });
    node.addEventListener("contextmenu", (e) => { e.preventDefault(); select(n.id); openMenu(n.id, e); });
    node.addEventListener("pointerenter", () => light(n.id));
    node.addEventListener("pointerleave", () => light(null));
    node.addEventListener("focus", () => light(n.id));
    node.addEventListener("blur", () => light(null));
    node.addEventListener("keydown", (e) => {
      if (e.key === "+" || (e.key === "Enter" && e.shiftKey)) reveal(n.id);
      else if (e.key === "Enter") select(n.id);
      else if (e.key === "ContextMenu" || (e.key === "F10" && e.shiftKey)) { e.preventDefault(); select(n.id); openMenu(n.id); }
    });
  }
  // A click on the background, not the end of a pan, goes back to the answer.
  let down = null;
  svg.addEventListener("pointerdown", (e) => { down = { x: e.clientX, y: e.clientY }; });
  svg.addEventListener("click", (e) => {
    if (e.target !== svg || !down || Math.hypot(e.clientX - down.x, e.clientY - down.y) > 4) return;
    selected = null; mark0(); summary();
  });

  function light(id) {
    svg.classList.toggle("ag-hovering", !!id);
    svg.querySelectorAll(".ag-lit").forEach((x) => x.classList.remove("ag-lit"));
    if (!id) return;
    const lit = new Set([id]);
    for (const rec of els.edges) {
      if (rec.e.from !== id && rec.e.to !== id) continue;
      rec.grp.classList.add("ag-lit"); rec.path.classList.add("ag-lit");
      lit.add(rec.e.from); lit.add(rec.e.to);
    }
    for (const nid of lit) { const x = els.nodes.get(nid); if (x) x.node.classList.add("ag-lit"); }
  }

  const mark0 = () => svg.querySelectorAll(".ag-selected").forEach((x) => x.classList.remove("ag-selected"));

  function openMenu(id, e) {
    const stage = $("#agq-graph").getBoundingClientRect();
    let x, y;
    if (e) { x = e.clientX - stage.left; y = e.clientY - stage.top; } else {
      const r = els.nodes.get(id).node.getBoundingClientRect();
      x = r.right - stage.left; y = r.bottom - stage.top;
    }
    const k = g.known.get(id);
    const kinds = new Map();
    for (const { rel } of (k && k.rels) || []) {
      const dir = rel.from === id ? "→" : "←";
      const key = dir + " " + rel.edge;
      kinds.set(key, (kinds.get(key) || 0) + 1);
    }
    const p = g.pos.get(id);
    const items = [
      { label: "Show all relationships", note: k ? fmt(k.rels.length) + (k.truncated ? "+" : "") : "", act: () => reveal(id) },
      ...[...kinds].map(([key, n]) => ({
        label: `Show only ${key}`, note: fmt(n), sub: true,
        act: () => reveal(id, (rel) => (rel.from === id ? "→" : "←") + " " + rel.edge === key),
      })),
      { label: "Hide its relationships", act: () => collapse(id), sep: true },
      { label: "Hide this node", act: () => hideNode(id) },
      { label: p && p.pinned ? "Unpin" : "Pin in place", act: () => { p.pinned = !p.pinned; draw(); } },
      { label: "Query from here", note: "MATCH (n {id: …})", sep: true, act: () => setText(`MATCH (n {id: ${literal(id)}})-[r]-(m)\nRETURN n, r, m`) },
      ...(onStarmap(id) ? [{ label: "Open in Starmap", note: "↗", act: () => { keepReturn(); location.hash = starmapHash(id); } }] : []),
    ];
    menu.innerHTML = items.map((it, i) => `${it.sep ? `<div class="agq-hr" role="separator"></div>` : ""}<button type="button" role="menuitem" data-i="${i}"${it.sub ? ' class="agq-sub"' : ""}>
      <span>${esc(it.label)}</span><span class="muted">${esc(it.note || "")}</span></button>`).join("");
    menu.style.left = `${Math.min(x, stage.width - 270)}px`;
    menu.style.top = `${Math.min(y, Math.max(0, stage.height - 40 - items.length * 32))}px`;
    menu.hidden = false;
    menu.querySelectorAll("[data-i]").forEach((b) => b.addEventListener("click", () => { closeMenus(); items[+b.dataset.i].act(); }));
    menu.querySelector("button").focus();
    // Without the node's relationships the menu cannot offer its kinds; ask, then offer.
    if (!k) neighbours(id).then(() => { if (!menu.hidden) openMenu(id, e); badges(); }).catch(() => {});
  }

  // keepReturn remembers this console's address, so the starmap can lead back to it.
  const keepReturn = () => { try { sessionStorage.setItem(RETURN_KEY, location.hash); } catch { /* storage off: no way back */ } };
  side.addEventListener("click", (e) => { if (e.target.closest(".agq-starmap")) keepReturn(); });

  // ---- the side panel ----

  function refreshSide() {
    if (selected && g.nodes.has(selected)) nodeDetails(selected);
    else summary();
  }

  function select(id) {
    selected = id;
    mark0();
    const x = els.nodes.get(id);
    if (x) x.node.classList.add("ag-selected");
    nodeDetails(id);
  }

  function summary() {
    if (!answer) return intro();
    const count = (list, key) => {
      const m = new Map();
      for (const x of list) m.set(key(x), (m.get(key(x)) || 0) + 1);
      return [...m].sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]));
    };
    const kinds = count([...g.nodes.values()], (n) => n.kind);
    const rels = count([...g.edges.values()], (e) => e.edge);
    const trouble = [...g.nodes.values()].filter((n) => { const o = g.obsNodes.get(n.id); return o && SEVERITY[o.severity]; });
    side.innerHTML = `<h2>Answer</h2>
      <div class="muted">${fmt(answer.rows.length)} rows · ${fmt(g.nodes.size)} nodes · ${fmt(g.edges.size)} relationships</div>
      ${kinds.length ? `<h3>Nodes</h3><div>${kinds.map(([k, n]) => `<span class="agq-kc ag-${esc(kindOf(k).layer)}">${esc(kindOf(k).label)} <b>${fmt(n)}</b></span>`).join("")}</div>` : ""}
      ${rels.length ? `<h3>Relationships</h3><div>${rels.map(([k, n]) => `<span class="agq-rc">${esc(k)} <b>${fmt(n)}</b></span>`).join("")}</div>` : ""}
      ${trouble.length ? `<h3>Observed</h3><ul class="agq-list">${trouble.map((n) => { const o = g.obsNodes.get(n.id); return `<li><i class="ag-ring ag-ring-${esc(o.severity)}"></i>${esc(nameOf(n))} · ${esc(o.severity)}${o.incidents ? `, ${fmt(o.incidents)} incidents` : ""}</li>`; }).join("")}</ul>` : ""}
      ${g.nodes.size ? `<h3>From here</h3><p class="muted">Click a node for its details and relationships. Double-click shows all of them; the graph grows, and the trail above it steps back.</p>` :
        `<p>This answer holds no nodes or relationships, so there is nothing to draw. Return a node, such as <code>w</code> instead of <code>w.name</code>, to see it in the graph.</p>`}
      <h3>Export</h3><div class="agq-row"><button type="button" class="btn ghost" id="agq-csv">CSV</button><button type="button" class="btn ghost" id="agq-json-dl">JSON</button></div>`;
    side.querySelector("#agq-csv").addEventListener("click", () => download("answer.csv", "text/csv", csv(answer)));
    side.querySelector("#agq-json-dl").addEventListener("click", () => download("answer.json", "application/json", JSON.stringify(answer, null, 2)));
  }

  function intro() {
    side.innerHTML = `<h2>Atlas Graph Query</h2>
      <p class="muted">Ask the knowledge graph in a read-only Cypher subset. You see the graph as you may see it: a pattern through something hidden does not match, and counts leave it out.</p>
      <h3>Try one</h3>
      <ul class="agq-list agq-examples">${EXAMPLES.slice(0, 6).map((x, i) => `<li><button type="button" class="agq-link" data-ex="${i}">${esc(x.title)}</button></li>`).join("")}</ul>
      <p class="muted"><b>Schema</b> above lists the kinds and properties to ask about.</p>`;
    side.querySelectorAll("[data-ex]").forEach((b) => b.addEventListener("click", () => {
      const x = EXAMPLES[+b.dataset.ex];
      setText(x.query); setObserved(!!x.observed); run();
    }));
  }

  async function nodeDetails(id) {
    const n = g.nodes.get(id);
    if (!n) return summary();
    const k = kindOf(n.kind), o = g.obsNodes.get(id), app = applicationOf(id);
    const head = `<h2>${esc(nameOf(n))}</h2>
      <div class="muted">${esc(k.label)}${app && n.kind !== "application" ? " · " + esc(app) : ""} · ${esc(n.layer || k.layer)}${n.state === "unresolved" ? " · not held by any owner" : ""}</div>
      ${onStarmap(id) ? `<div class="agq-row agq-gap"><a class="btn ghost agq-starmap" href="${esc(starmapHash(id))}">Open in Starmap</a></div>` : ""}
      <dl class="ag-dl agq-dl"><dt>id</dt><dd><code>${esc(id)}</code></dd>
      ${o && o.live !== undefined && o.live !== null ? `<dt>live</dt><dd>${fmt(o.live)}</dd>` : ""}
      ${o && o.completed !== undefined && o.completed !== null ? `<dt>completed</dt><dd>${fmt(o.completed)}</dd>` : ""}
      ${o && o.incidents ? `<dt>incidents</dt><dd>${fmt(o.incidents)}</dd>` : ""}
      ${o && o.severity ? `<dt>severity</dt><dd>${esc(o.severity)}</dd>` : ""}</dl>`;
    side.innerHTML = head + `<h3>Relationships</h3><p class="muted">Reading…</p>`;
    let kn;
    try { kn = await neighbours(id); } catch (err) {
      if (selected === id) side.innerHTML = head + `<h3>Relationships</h3><p>${esc(err.message)}</p>`;
      return;
    }
    if (selected !== id) return;
    badges();
    const groups = new Map();
    for (const { rel, other } of kn.rels) {
      const dir = rel.from === id ? "→" : "←";
      const key = dir + " " + rel.edge;
      if (!groups.has(key)) groups.set(key, { dir, edge: rel.edge, items: [] });
      groups.get(key).items.push({ rel, other });
    }
    const list = [...groups.values()].sort((a, b) => (a.dir === b.dir ? 0 : a.dir === "←" ? -1 : 1) || a.edge.localeCompare(b.edge));
    const shownAll = (gr) => gr.items.every(({ rel }) => g.edges.has(edgeKey(rel)));
    const names = (gr) => {
      const ns = [...new Set(gr.items.map(({ other }) => nameOf(other)))]; // one target may be reached from several elements
      return ns.slice(0, 3).join(", ") + (ns.length > 3 ? `, ${fmt(ns.length - 3)} more` : "");
    };
    const total = kn.rels.length;
    side.innerHTML = head + `<h3>Relationships · ${fmt(total)}${kn.truncated ? "+" : ""}</h3>
      ${total ? list.map((gr, i) => `<div class="agq-relrow"><span class="agq-cnt">${fmt(gr.items.length)}</span>
        <span class="agq-reln">${gr.dir} ${esc(gr.edge)} · ${esc(names(gr))}</span>
        ${shownAll(gr) ? `<span class="muted">shown</span>` : `<button type="button" class="agq-link" data-group="${i}">show</button>`}</div>`).join("") :
        `<p class="muted">None you may see.</p>`}
      ${kn.truncated ? `<p class="muted">Showing the first ${fmt(NEIGHBOURS)}. Query from here to see them all.</p>` : ""}
      ${total ? `<div class="agq-row agq-gap"><button type="button" class="btn" id="agq-showall">Show all ${fmt(total)}</button>
        <button type="button" class="btn ghost" id="agq-hideall">Hide all</button></div>` : ""}
      <p class="muted agq-small">Only what you may see is listed; a relationship to something hidden is not counted.</p>`;
    side.querySelectorAll("[data-group]").forEach((b) => b.addEventListener("click", () => {
      const gr = list[+b.dataset.group];
      reveal(id, (rel) => (rel.from === id ? "→" : "←") === gr.dir && rel.edge === gr.edge);
    }));
    side.querySelector("#agq-showall")?.addEventListener("click", () => reveal(id));
    side.querySelector("#agq-hideall")?.addEventListener("click", () => collapse(id));
  }

  function selectEdge(e) {
    selected = null;
    mark0();
    const from = g.nodes.get(e.from), to = g.nodes.get(e.to);
    const taken = g.taken.get(takenKey(e));
    side.innerHTML = `<h2>${esc(e.edge)}</h2>
      <div class="muted">${esc(nameOf(from))} → ${esc(nameOf(to))} · ${esc(e.layer || "derived")}</div>
      <dl class="ag-dl agq-dl">
        <dt>from</dt><dd><code>${esc(e.from)}</code></dd><dt>to</dt><dd><code>${esc(e.to)}</code></dd>
        ${e.element ? `<dt>element</dt><dd><code>${esc(e.element)}</code></dd><dt>element type</dt><dd>${esc(e.elementType || "")}</dd>` : ""}
        ${e.assertion ? `<dt>statement</dt><dd><code>${esc(e.assertion)}</code></dd>` : ""}
        ${e.verification ? `<dt>verification</dt><dd>${esc(e.verification)}</dd>` : ""}
        ${e.validFrom ? `<dt>valid from</dt><dd>${esc(fmtTime(e.validFrom))}</dd>` : ""}
        ${e.validTo ? `<dt>valid to</dt><dd>${esc(fmtTime(e.validTo))}</dd>` : ""}
        ${taken !== undefined ? `<dt>taken</dt><dd>${fmt(taken)}</dd>` : ""}
      </dl>`;
  }

  function showSchema() {
    const s = schema;
    const byLayer = new Map();
    for (const k of s.nodeKinds || []) {
      if (!byLayer.has(k.layer)) byLayer.set(k.layer, []);
      byLayer.get(k.layer).push(k.name);
    }
    const insert = (word) => {
      const at = text.selectionStart ?? text.value.length;
      text.value = text.value.slice(0, at) + word + text.value.slice(text.selectionEnd ?? at);
      mark = null; paint(); text.focus();
      text.selectionStart = text.selectionEnd = at + word.length;
    };
    side.innerHTML = `<h2>Schema</h2><p class="muted">Click a name to put it into the query.</p>
      ${[...byLayer].map(([layer, names]) => `<h3>${esc(layer)} nodes</h3><div>${names.map((n) => `<button type="button" class="agq-kc ag-${esc(layer)}" data-ins=":${esc(n)}">${esc(n)}</button>`).join("")}</div>`).join("")}
      <h3>Relationships</h3><ul class="agq-list">${(s.relationshipKinds || []).map((r) => `<li><button type="button" class="agq-link" data-ins=":${esc(r.name)}">${esc(r.name)}</button>
        <span class="muted">${esc((r.from || []).join(", "))} → ${esc((r.to || []).join(", "))}</span></li>`).join("")}</ul>
      <h3>Properties</h3><p>${(s.nodeProperties || []).map((p) => `<button type="button" class="agq-link" data-ins=".${esc(p)}">${esc(p)}</button>`).join(" · ")}</p>
      <p class="muted">Of relationships: ${(s.relationshipProperties || []).map(esc).join(", ")}</p>
      <h3>Observed</h3><p class="muted">With Observed on: ${(s.observed && s.observed.nodeProperties || []).map(esc).join(", ")} on ${(s.observed && s.observed.nodeKinds || []).map(esc).join(", ")}; ${(s.observed && s.observed.relationshipProperties || []).map(esc).join(", ")} on ${(s.observed && s.observed.relationshipKinds || []).map(esc).join(", ")}.</p>
      <h3>Functions</h3><p>${(s.functions || []).map((f) => `<code>${esc(f)}</code>`).join(" ")}</p>
      <p class="muted">A variable-length relationship goes at most ${fmt(s.maxHops || 0)} hops.</p>`;
    side.querySelectorAll("[data-ins]").forEach((b) => b.addEventListener("click", () => insert(b.dataset.ins)));
  }

  // ---- the table ----

  function table() {
    const t = $("#agq-table");
    if (!answer.rows.length) {
      t.innerHTML = `<p class="muted agq-pad">No rows.</p>`;
      return;
    }
    const cell = (v) => {
      switch (valueKind(v)) {
        case "node": return `<button type="button" class="agq-nc ag-${esc(v.layer || kindOf(v.kind).layer)}" data-node="${esc(v.id)}"><small>${esc(kindOf(v.kind).label)}</small><b>${esc(nameOf(v))}</b></button>`;
        case "rel": {
          const taken = g.taken.get(takenKey(v));
          return `<button type="button" class="agq-relc${v.verification === "unverified" ? " agq-dash" : ""}" data-rel="${esc(edgeKey(v))}">${esc(v.edge)}${v.element ? " · " + esc(v.element) : ""}${v.verification ? " · " + esc(v.verification) : ""}${taken !== undefined ? " · " + fmt(taken) + "×" : ""}</button>`;
        }
        case "path": return `<span class="agq-relc">path · ${fmt(v.relationships.length)} hop${v.relationships.length === 1 ? "" : "s"}: ${esc(v.nodes.map(nameOf).join(" → "))}</span>`;
        case "null": return `<span class="muted">null</span>`;
        case "string": return `<span class="agq-str">${esc(JSON.stringify(v))}</span>`;
        case "number": return `<span class="agq-num">${esc(String(v))}</span>`;
        default: return esc(plain(v));
      }
    };
    t.innerHTML = `<table class="agq-table"><thead><tr><th></th>${answer.columns.map((c) => `<th>${esc(c)}</th>`).join("")}</tr></thead>
      <tbody>${answer.rows.map((r, i) => `<tr><td class="agq-i">${i + 1}</td>${r.map((v) => `<td>${cell(v)}</td>`).join("")}</tr>`).join("")}</tbody></table>`;
    const rels = new Map();
    const collect = (v) => {
      const k = valueKind(v);
      if (k === "rel") rels.set(edgeKey(v), v);
      else if (k === "list") v.forEach(collect);
      else if (k === "path") v.relationships.forEach(collect);
    };
    answer.rows.forEach((r) => r.forEach(collect));
    t.querySelectorAll("[data-node]").forEach((b) => b.addEventListener("click", () => { selected = b.dataset.node; nodeDetails(b.dataset.node); }));
    t.querySelectorAll("[data-rel]").forEach((b) => b.addEventListener("click", () => selectEdge(rels.get(b.dataset.rel))));
  }

  function download(name, type, body) {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(new Blob([body], { type }));
    a.download = name;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }

  showTab("graph");
  // no-fold: a one-line prompt in place of the answer before the first run, not a section.
  message(`<div class="card empty no-fold"><p>Write a query and press <b>Run</b>, or pick one of the examples.</p></div>`);
  intro();
  if (st.q) await run();
  else frame.dataset.agqReady = "1";
}
