// Completion in the Atlas Graph Query editor (ADR-0592, AKE11 part B).
//
// What it proposes is read from the schema route, so it can only offer what the
// language and this server's vocabulary have: node kinds after a colon in a node,
// relationship kinds after one in a relationship (those that fit the node they leave
// first), the properties of what a variable is bound to after a dot, parameters after
// a dollar, and keywords, functions and variables in an expression. It never reads the
// graph's contents, so it shows nobody anything the schema does not already say.

import { esc } from "./atlas-graph-shared.js";

// KEYWORDS are what a read-only query is written with; the write clauses the language
// refuses are not proposed.
const KEYWORDS = ["MATCH", "OPTIONAL MATCH", "WHERE", "WITH", "RETURN", "DISTINCT", "ORDER BY", "SKIP", "LIMIT",
  "AS", "AND", "OR", "XOR", "NOT", "IN", "STARTS WITH", "ENDS WITH", "CONTAINS", "IS NULL", "IS NOT NULL",
  "EXISTS", "ASC", "DESC", "CASE", "WHEN", "THEN", "ELSE", "END", "TRUE", "FALSE", "NULL"];

// HINTS say what a property holds, where the schema gives only its name.
const HINTS = {
  id: "its id, e.g. \"process:orders/Approve\"", kind: "its kind", name: "text", label: "text", layer: "derived, modeled or asserted",
  state: "resolved or unresolved", verification: "verified or unverified", assertion: "the statement that asserts it",
  validFrom: "when it starts to hold", validTo: "when it stops holding",
  element: "the BPMN element it comes from, e.g. \"Call_Invoice\"",
  elementType: "its BPMN type, e.g. userTask, serviceTask, callActivity or subProcess",
  live: "running instances", completed: "finished instances", severity: "ok, attention or critical",
  incidents: "open incidents", reason: "why it is in trouble", taken: "how often it was taken", takenSince: "since when",
};

const WORD = /[A-Za-z0-9_]/;

// bindings reads which variable stands for what: {var: {rel, kind}}. A variable bound
// in a pattern with a kind keeps the first kind it is given.
export function bindings(text) {
  const out = new Map();
  const bind = (v, rel, kind) => {
    if (!v) return;
    const had = out.get(v);
    if (!had || (!had.kind && kind)) out.set(v, { rel, kind: kind || (had && had.kind) || "" });
  };
  for (const m of text.matchAll(/\(\s*([A-Za-z_]\w*)\s*(?::\s*([A-Za-z_]\w*))?\s*[)\s{:]/g)) bind(m[1], false, m[2]);
  for (const m of text.matchAll(/\[\s*([A-Za-z_]\w*)\s*(?::\s*([A-Za-z_]\w*))?\s*[\]\s{*:|]/g)) bind(m[1], true, m[2]);
  return out;
}

// opener is the bracket the caret stands in: "(", "[", "{" or "" outside all.
function opener(text, at) {
  let depth = { ")": 0, "]": 0, "}": 0 };
  const pair = { "(": ")", "[": "]", "{": "}" };
  for (let i = at - 1; i >= 0; i--) {
    const c = text[i];
    if (c in depth) depth[c]++;
    else if (c in pair) {
      if (depth[pair[c]]) depth[pair[c]]--;
      else return { c, at: i };
    }
  }
  return { c: "", at: -1 };
}

// leftNode is the kind of the node a relationship at bracket b leaves, and which way:
// {kind, dir: "out" | "in"}.
function leftNode(text, b, vars) {
  let i = b - 1;
  const dir = text[i] === "-" && text[i - 1] === "<" ? "in" : "out";
  while (i >= 0 && text[i] !== ")") { if (!/[-<\s]/.test(text[i])) return { kind: "", dir }; i--; }
  if (i < 0) return { kind: "", dir };
  let depth = 0, j = i;
  for (; j >= 0; j--) { if (text[j] === ")") depth++; else if (text[j] === "(" && --depth === 0) break; }
  const m = /^\(\s*([A-Za-z_]\w*)?\s*(?::\s*([A-Za-z_]\w*))?/.exec(text.slice(j, i + 1));
  if (!m) return { kind: "", dir };
  return { kind: m[2] || (m[1] && vars.get(m[1]) && vars.get(m[1]).kind) || "", dir };
}

// inText says whether at stands in a string or a comment, where nothing is proposed.
function inText(text, at) {
  const before = text.slice(0, at);
  const line = before.slice(before.lastIndexOf("\n") + 1);
  if (/\/\//.test(line.replace(/"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'/g, ""))) return true;
  let q = "";
  for (let i = 0; i < before.length; i++) {
    const c = before[i];
    if (q) { if (c === "\\") i++; else if (c === q) q = ""; } else if (c === '"' || c === "'") q = c;
  }
  return !!q;
}

const byPrefix = (prefix) => {
  const p = prefix.toLowerCase();
  return (it) => it.label.toLowerCase().startsWith(p);
};

// completionAt is what to propose with the caret at `at` of text: {from, to, title,
// items: [{label, hint, off, insert}]} or null. schema is the schema route's answer,
// or null before it is read. auto is true while typing, when an expression's words
// need two letters before anything is proposed.
export function completionAt(text, at, schema, { observed = false, params = null, auto = false } = {}) {
  if (inText(text, at)) return null;
  let from = at;
  while (from > 0 && WORD.test(text[from - 1])) from--;
  const prefix = text.slice(from, at);
  const c = text[from - 1] || "";
  const vars = bindings(text);
  const done = (title, items, start = from) => {
    const fit = items.filter(byPrefix(text.slice(start, at)));
    fit.sort((a, b) => !!a.off - !!b.off); // stable: the schema's order within each
    if (!fit.length || (fit.length === 1 && fit[0].label === text.slice(start, at))) return null;
    return { from: start, to: at, title, items: fit.map((it) => ({ insert: it.label, ...it })) };
  };

  if (c === "$") {
    const names = params && typeof params === "object" ? Object.keys(params) : [];
    return done("Parameters", names.map((n) => ({ label: "$" + n, hint: JSON.stringify(params[n]).slice(0, 40) })), from - 1);
  }
  if (c === ":" || c === "|") {
    if (!schema) return null;
    const o = opener(text, from - 1);
    if (o.c === "(") {
      return done("Node kinds", schema.nodeKinds.map((k) => ({ label: k.name, hint: `${k.layer} node` })));
    }
    if (o.c === "[") {
      const left = leftNode(text, o.at, vars);
      const items = schema.relationshipKinds.map((r) => {
        const ends = `${r.from.join(", ")} → ${r.to.join(", ")}`;
        const fits = !left.kind || (left.dir === "out" ? r.from : r.to).includes(left.kind);
        if (fits) return { label: r.name, hint: ends };
        const back = (left.dir === "out" ? r.to : r.from).includes(left.kind);
        return { label: r.name, off: true, hint: back ? `${ends}: the other way round` : `${ends}: not ${left.dir === "out" ? "from" : "into"} a ${left.kind}` };
      });
      const title = left.kind ? `Relationships ${left.dir === "out" ? "from" : "into"} a ${left.kind}` : "Relationship kinds";
      return done(title, items);
    }
    return null;
  }
  if (c === ".") {
    let v = from - 1;
    while (v > 0 && WORD.test(text[v - 1])) v--;
    const name = text.slice(v, from - 1);
    const b = vars.get(name);
    if (!b || !schema) return null;
    const obs = schema.observed || {};
    const own = (b.rel ? schema.relationshipProperties : schema.nodeProperties) || [];
    const may = !b.kind || ((b.rel ? obs.relationshipKinds : obs.nodeKinds) || []).includes(b.kind);
    const seen = may ? ((b.rel ? obs.relationshipProperties : obs.nodeProperties) || []) : [];
    const items = [
      ...own.map((p) => ({ label: p, hint: p === "kind" && b.kind ? `"${b.kind}"` : HINTS[p] || "" })),
      ...seen.map((p) => ({ label: p, off: !observed, hint: `observed · ${observed ? HINTS[p] || "" : "switch on Observed to use"}` })),
    ];
    const what = b.kind ? `a ${b.kind}` : b.rel ? "a relationship" : "a node";
    return done(`Properties of ${name} · ${what}`, items);
  }
  if (auto && prefix.length < 2) return null;
  return done("", [
    ...KEYWORDS.map((k) => ({ label: k, hint: "" })),
    ...[...vars.keys()].map((v) => ({ label: v, hint: vars.get(v).kind ? `${vars.get(v).rel ? "relationship" : "node"} · ${vars.get(v).kind}` : "variable" })),
    ...((schema && schema.functions) || []).map((f) => ({ label: f, hint: "function", insert: f + "(" })),
  ]);
}

// caretPoint is where character `at` of the editor's coloured copy is, relative to box.
export function caretPoint(hl, at, box) {
  const w = document.createTreeWalker(hl, NodeFilter.SHOW_TEXT);
  let n, left = at, last = null;
  while ((n = w.nextNode())) { last = n; if (left <= n.length) break; left -= n.length; }
  if (!n) { n = last; left = last ? last.length : 0; }
  if (!n) return { x: 0, y: 0 };
  const r = document.createRange();
  r.setStart(n, left); r.setEnd(n, left);
  const b = r.getBoundingClientRect(), base = box.getBoundingClientRect();
  return { x: b.left - base.left, y: b.bottom - base.top };
}

// attachCompletion runs the list under the caret of the editor text, whose coloured
// copy is hl, inside host. context() gives {schema, observed, params}; it may be async
// for the schema's first reading.
export function attachCompletion({ text, hl, host, context }) {
  const box = document.createElement("div");
  box.className = "agq-cmp";
  box.id = "agq-cmp";
  box.setAttribute("role", "listbox");
  box.hidden = true;
  host.append(box);
  text.setAttribute("aria-autocomplete", "list");
  text.setAttribute("aria-controls", "agq-cmp");
  let now = null, on = 0, quiet = false, asked = 0;

  const close = () => {
    now = null; box.hidden = true;
    text.removeAttribute("aria-activedescendant");
    text.setAttribute("aria-expanded", "false");
  };
  const draw = () => {
    box.innerHTML = (now.title ? `<div class="agq-cmp-h">${esc(now.title)}</div>` : "") +
      now.items.map((it, i) => `<div role="option" id="agq-cmp-${i}" class="agq-cmp-r${i === on ? " agq-on" : ""}${it.off ? " agq-off" : ""}" data-i="${i}" aria-selected="${i === on}">
        <b>${esc(it.label)}</b><span>${esc(it.hint || "")}</span></div>`).join("") +
      `<div class="agq-cmp-f"><span>↑↓ choose</span><span>Tab or Enter inserts</span><span>Esc closes</span></div>`;
    const p = caretPoint(hl, now.from, host);
    box.style.left = `${Math.max(0, Math.min(p.x - 8, host.clientWidth - 400))}px`;
    box.style.top = `${p.y + 4}px`;
    box.hidden = false;
    text.setAttribute("aria-expanded", "true");
    text.setAttribute("aria-activedescendant", `agq-cmp-${on}`);
    box.querySelector(".agq-on")?.scrollIntoView({ block: "nearest" });
  };
  const update = async (auto) => {
    const mine = ++asked;
    const ctx = await context();
    if (mine !== asked) return;
    const next = completionAt(text.value, text.selectionStart, ctx.schema, { ...ctx, auto });
    if (!next || text.selectionStart !== text.selectionEnd) return close();
    now = next; on = 0;
    draw();
  };
  const accept = (i) => {
    const it = now.items[i];
    quiet = true;
    text.focus();
    text.setRangeText(it.insert, now.from, now.to, "end");
    close();
    text.dispatchEvent(new Event("input", { bubbles: true }));
    quiet = false;
  };

  text.addEventListener("input", (e) => {
    if (quiet) return;
    const typed = e.data || "";
    if (/^[:.$|]$/.test(typed) || (/^\w$/.test(typed)) || (!typed && now)) update(true);
    else close();
  });
  text.addEventListener("keydown", (e) => {
    if (e.key === " " && e.ctrlKey) { e.preventDefault(); update(false); return; }
    if (!now) return;
    if (e.key === "ArrowDown" || e.key === "ArrowUp") {
      e.preventDefault();
      on = (on + (e.key === "ArrowDown" ? 1 : -1) + now.items.length) % now.items.length;
      draw();
    } else if ((e.key === "Tab" || e.key === "Enter") && !e.ctrlKey && !e.metaKey && !e.shiftKey) {
      e.preventDefault();
      accept(on);
    } else if (e.key === "Escape") {
      e.preventDefault(); e.stopPropagation();
      close();
    }
  });
  text.addEventListener("blur", close);
  text.addEventListener("pointerdown", close);
  // A click on the list must not take the focus from the editor first.
  box.addEventListener("pointerdown", (e) => e.preventDefault());
  box.addEventListener("click", (e) => {
    const r = e.target.closest("[data-i]");
    if (r && now) accept(+r.dataset.i);
  });
  return { close, update };
}
