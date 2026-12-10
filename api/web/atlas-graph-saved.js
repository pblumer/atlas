// Saved queries in Atlas Graph Query (ADR-0592, AKE11 part B).
//
// A saved query is a query given a name: its text, Observed and its parameters. It
// lives in this browser's storage, as the starmap's saved views do (panorama-views.js),
// and for the same reason: a stored resource with an owner and a sharing scope is a
// decision about the product, and a link already shares a query. The UI says so.
//
// Everything here is a function over plain data, so what is kept and what replaces
// what can be checked without a page.

export const SAVED_KEY = "atlas.graph.saved";
export const SAVED_VERSION = 1;
// A bound, because storage is shared with the rest of the app. Reaching it refuses the
// save and says so, rather than dropping one somebody kept on purpose.
export const MAX_SAVED = 50;
export const MAX_NAME = 60;

// readSaved returns the saved queries, and an empty list for anything it does not
// recognise: half-understood storage is how a query opens that nobody saved.
export function readSaved(storage) {
  let parsed;
  try { parsed = JSON.parse(storage?.getItem(SAVED_KEY) || "null"); } catch { return []; }
  if (!parsed || parsed.version !== SAVED_VERSION || !Array.isArray(parsed.queries)) return [];
  return parsed.queries.filter((s) => s && typeof s.id === "string" && typeof s.name === "string" && typeof s.q === "string");
}

// writeSaved stores the list and reports whether the browser took it: storage can be
// full or off, and a save that quietly evaporated is worse than a refusal.
export function writeSaved(storage, queries) {
  try {
    storage.setItem(SAVED_KEY, JSON.stringify({ version: SAVED_VERSION, queries }));
    return true;
  } catch {
    return false;
  }
}

const same = (a, b) => a.trim().toLowerCase() === b.trim().toLowerCase();

// nameProblem says what is wrong with a name, or "" when nothing is.
export function nameProblem(name) {
  const n = String(name || "").trim();
  if (!n) return "Give it a name.";
  if (n.length > MAX_NAME) return `A name has at most ${MAX_NAME} characters.`;
  return "";
}

// saveQuery adds entry, or replaces the one it names by id, or else the one with its
// name. It returns {queries, saved, replaced} or {error}.
export function saveQuery(queries, { id, name, q, observed = false, params = null }, newID = freshID) {
  const problem = nameProblem(name);
  if (problem) return { error: problem };
  let at = id ? queries.findIndex((s) => s.id === id) : -1;
  if (at < 0) at = queries.findIndex((s) => same(s.name, name));
  const saved = { id: at >= 0 ? queries[at].id : newID(), name: name.trim(), q, observed: !!observed, params: params && Object.keys(params).length ? params : null };
  if (at < 0 && queries.length >= MAX_SAVED) return { error: `${MAX_SAVED} saved queries are the most this browser keeps. Delete one first.` };
  const next = [...queries];
  if (at >= 0) next[at] = saved; else next.unshift(saved);
  // A renamed save onto another's name would leave two of one name.
  const dup = next.findIndex((s, i) => i !== (at >= 0 ? at : 0) && s.id !== saved.id && same(s.name, saved.name));
  if (dup >= 0) next.splice(dup, 1);
  return { queries: next, saved, replaced: at >= 0 };
}

// renameSaved gives the query id a new name. It returns {queries} or {error}.
export function renameSaved(queries, id, name) {
  const problem = nameProblem(name);
  if (problem) return { error: problem };
  if (queries.some((s) => s.id !== id && same(s.name, name))) return { error: `"${name.trim()}" is the name of another saved query.` };
  return { queries: queries.map((s) => (s.id === id ? { ...s, name: name.trim() } : s)) };
}

export const removeSaved = (queries, id) => queries.filter((s) => s.id !== id);

// changedFrom says whether what is in the editor differs from the saved query s.
export function changedFrom(s, { q, observed, params }) {
  const norm = (p) => JSON.stringify(p && Object.keys(p).length ? p : null);
  return s.q !== q || !!s.observed !== !!observed || norm(s.params) !== norm(params);
}

function freshID() {
  return `q-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
}
