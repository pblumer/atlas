// What the two modes of Atlas Graph share (ADR-0591, ADR-0592): how a kind is drawn
// and named, the SVG helpers, and moving about a drawing. The estate view
// (atlas-graph.js) and the query console (atlas-graph-query.js) draw nodes alike, so
// a process looks the same whichever way it was found.

export const esc = (value) => String(value ?? "").replace(/[&<>"']/g, (c) =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);

export const SVG = "http://www.w3.org/2000/svg";

// How each kind is drawn and named. Colour tells the layer, shape the kind.
export const KIND = {
  application: { label: "Application", plural: "Applications", layer: "derived", shape: "rect" },
  process: { label: "Process", plural: "Processes", layer: "derived", shape: "rect" },
  worker: { label: "Worker", plural: "Workers", layer: "derived", shape: "circle" },
  decision: { label: "Decision", plural: "Decisions", layer: "derived", shape: "diamond" },
  definition: { label: "Definition", plural: "Definitions", layer: "derived", shape: "rect" },
  activity: { label: "Activity", plural: "Activities", layer: "derived", shape: "rect" },
  capability: { label: "Capability", plural: "Capabilities", layer: "modeled", shape: "rect" },
  valuestream: { label: "Value stream", plural: "Value streams", layer: "modeled", shape: "rect" },
  stage: { label: "Stage", plural: "Stages", layer: "modeled", shape: "rect" },
  class: { label: "Class", plural: "Classes", layer: "modeled", shape: "rect" },
  policy: { label: "Policy", plural: "Policies", layer: "asserted", shape: "rect" },
  source: { label: "Source", plural: "Sources", layer: "asserted", shape: "rect" },
  assertion: { label: "Statement", plural: "Statements", layer: "asserted", shape: "rect" },
};

export const kindOf = (k) => KIND[k] || { label: k, plural: k, layer: "derived", shape: "rect" };

// applicationOf names the application a node belongs to, from its canonical id, the
// rule the server scopes by (query.applicationOf).
export function applicationOf(id) {
  const colon = id.indexOf(":");
  const kind = id.slice(0, colon);
  const rest = id.slice(colon + 1);
  if (kind === "application") return rest;
  if (kind === "process" || kind === "definition" || kind === "class" || kind === "activity") return rest.split("/")[0];
  return "";
}

// A status is a ring around a node, never its fill.
export const SEVERITY = { critical: "#c0392b", attention: "#b45309" };

export function el(name, attrs, parent) {
  const e = document.createElementNS(SVG, name);
  for (const [k, v] of Object.entries(attrs || {})) if (v !== undefined && v !== null) e.setAttribute(k, v);
  if (parent) parent.appendChild(e);
  return e;
}

// panZoom moves about svg through its viewBox: the wheel zooms about the pointer, a
// drag on the background pans. canPan says whether a pointerdown target is
// background. It answers fit(width, height), zoom(factor) and reset().
export function panZoom(svg, { canPan = (t) => t === svg, onScale } = {}) {
  const view = { x: 0, y: 0, w: 1, h: 1, full: null };
  const set = (v) => {
    Object.assign(view, v);
    svg.setAttribute("viewBox", `${view.x} ${view.y} ${view.w} ${view.h}`);
    if (onScale) onScale(view.full ? view.full.w / view.w : 1);
  };
  const zoom = (factor, cx, cy) => {
    if (!view.full) return;
    const w = Math.min(view.full.w * 2, Math.max(view.full.w / 12, view.w / factor));
    const h = w * (view.h / view.w);
    const px = cx ?? view.x + view.w / 2, py = cy ?? view.y + view.h / 2;
    set({ x: px - (px - view.x) * (w / view.w), y: py - (py - view.y) * (h / view.h), w, h });
  };
  svg.addEventListener("wheel", (e) => {
    e.preventDefault();
    const r = svg.getBoundingClientRect();
    zoom(e.deltaY < 0 ? 1.2 : 1 / 1.2, view.x + ((e.clientX - r.left) / r.width) * view.w, view.y + ((e.clientY - r.top) / r.height) * view.h);
  }, { passive: false });
  let drag = null;
  svg.addEventListener("pointerdown", (e) => { if (canPan(e.target)) drag = { x: e.clientX, y: e.clientY, vx: view.x, vy: view.y }; });
  window.addEventListener("pointerup", () => { drag = null; });
  svg.addEventListener("pointermove", (e) => {
    if (!drag) return;
    const r = svg.getBoundingClientRect();
    set({ x: drag.vx - ((e.clientX - drag.x) / r.width) * view.w, y: drag.vy - ((e.clientY - drag.y) / r.height) * view.h });
  });
  // toUser converts a pointer position to the drawing's units.
  const toUser = (clientX, clientY) => {
    const r = svg.getBoundingClientRect();
    return { x: view.x + ((clientX - r.left) / (r.width || 1)) * view.w, y: view.y + ((clientY - r.top) / (r.height || 1)) * view.h };
  };
  return {
    view,
    fit(w, h, x = 0, y = 0) {
      const m = 24;
      view.full = { x: x - m, y: y - m, w: w + 2 * m, h: h + 2 * m };
      set({ ...view.full });
    },
    zoom: (factor) => zoom(factor),
    reset: () => { if (view.full) set({ ...view.full }); },
    toUser,
  };
}
