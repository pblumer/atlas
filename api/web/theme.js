// Atlas UI theming — org-wide company colours (buildless, ADR-0012 / ADR-0113).
//
// The whole app chrome (buttons, links, active nav, focus rings, pills, toggles)
// is painted from four CSS custom properties: --accent, --accent-hover,
// --accent-soft and --accent-ink. Overriding those on the document root re-tints
// the entire UI to an organisation's brand colour, without touching any component
// CSS. The same four carry the form runtime: form-theme.css maps them onto the
// tokens the vendored form-js renderer reads, so a task form is painted from the
// brand colour like everything else.
//
// The brand accent is **org-wide**: it is stored on the server
// (GET/PUT/DELETE /api/v1/settings/theme) so every user of the instance sees it.
// localStorage is only a client-side cache of the last-applied palette, so the
// tiny inline bootstrap in index.html can paint the brand colour before this
// module (or the network) has loaded — no flash of the default blue. The server
// value always wins: syncFromServer() reconciles the cache on boot.
//
// This module is the single source of truth for how a chosen colour derives the
// hover/soft shades. The server stores only the source accent; the shades are
// derived here.

// localStorage cache key. Value is JSON: { color, vars, look } — the source hex,
// the fully-derived CSS variable map the bootstrap applies verbatim, and the name of
// the ready-made look. Each part is there only when the organisation set it: a look
// without a brand colour is { look }.
export const THEME_KEY = "atlas.theme";

// The server endpoint that holds the org-wide accent.
const THEME_URL = "/api/v1/settings/theme";

// The variables a theme overrides. Kept as a list so applyAccent can cleanly
// clear *all* of them when resetting to the built-in default.
export const THEME_VARS = ["--accent", "--accent-hover", "--accent-soft", "--accent-ink", "--accent-on-dark"];

// The stock Atlas accent — shown as the "default" swatch and the value we reset
// to. Mirrors :root in app.css; if that changes, change this too.
export const DEFAULT_ACCENT = "#0b5cff";

// A short menu of ready-made brand colours so picking one is a single click. The
// custom picker covers everything else.
//
// "CD Bund" is the Swiss Confederation federal red (Bundesrot) from the CD Bund
// corporate design (bk.admin.ch/de/corporate-design-grundelemente): Pantone 485,
// i.e. the flag/coat-of-arms red, #D52B1E. It is the one-click colour template the
// federal design asks for; the hover/soft shades derive from it like any other
// accent. Only the accent is themed here (ADR-0113) — the CD Bund's typography and
// layout rules stay out of scope for a colour theme, and the logo is set separately
// (ADR-0148), so a federal office pairs this red with its own uploaded logo.
export const PRESETS = [
  { name: "Atlas", color: DEFAULT_ACCENT },
  { name: "CD Bund", color: "#d52b1e" },
  { name: "Indigo", color: "#4f46e5" },
  { name: "Violet", color: "#7c3aed" },
  { name: "Teal", color: "#0d7a63" },
  { name: "Emerald", color: "#047857" },
  { name: "Amber", color: "#b45309" },
  { name: "Rose", color: "#be123c" },
  { name: "Slate", color: "#334155" },
];

// The ready-made looks (ADR-draft-ready-made-looks): a whole palette and the shape
// of a corner, chosen in one step. Like the accent a look is org-wide — stored on
// the server, cached here for the first paint — and unlike the accent it is not
// derived in this module: each look is a pair of token blocks in looks.css, light and
// dark, selected by `data-look` on the document root. This list only names them and
// carries the three colours the settings card previews a look with (its page, its
// surface and its accent, as looks.css declares them); the Go test
// TestLooksAreOneList holds it against the stylesheet and the server's list.
//
// A look sets tokens and nothing else, which is why the vendored editors need no
// rule of their own for it: they are painted from the same tokens through the
// bridges the dark appearance already uses (app.css, form-theme.css).
export const LOOKS = [
  { id: "ocean", name: "Ocean", swatch: ["#eef6f9", "#ffffff", "#0a6c8f"] },
  { id: "forest", name: "Forest", swatch: ["#f3f5ef", "#ffffff", "#2f6b3a"] },
  { id: "sunset", name: "Sunset", swatch: ["#fff7f0", "#ffffff", "#c2410c"] },
  { id: "berry", name: "Berry", swatch: ["#f7f3fb", "#ffffff", "#7e22ce"] },
  { id: "swiss", name: "Swiss", swatch: ["#f2f5f8", "#ffffff", "#cc2027"] },
  { id: "capacity", name: "Capacity", swatch: ["#f7f7f8", "#ffffff", "#4f5fe6"] },
];

// normalizeLook returns the id of a look this version ships, or "" for anything
// else — none chosen, or a name a later version stored. An unknown look is drawn as
// the stock console rather than as a half-applied one.
export function normalizeLook(input) {
  return typeof input === "string" && LOOKS.some((l) => l.id === input) ? input : "";
}

// normalizeHex accepts "#rgb", "#rrggbb" or the same without the leading "#" and
// returns a lowercase "#rrggbb", or null if it isn't a valid hex colour. Mirrors
// the server's normalizeAccent (settings.go).
export function normalizeHex(input) {
  if (typeof input !== "string") return null;
  let h = input.trim().toLowerCase();
  if (h[0] === "#") h = h.slice(1);
  if (/^[0-9a-f]{3}$/.test(h)) h = h.split("").map((c) => c + c).join("");
  if (!/^[0-9a-f]{6}$/.test(h)) return null;
  return "#" + h;
}

function toRgb(hex) {
  const h = normalizeHex(hex) || DEFAULT_ACCENT;
  return [1, 3, 5].map((i) => parseInt(h.slice(i, i + 2), 16));
}

function toHex([r, g, b]) {
  const c = (n) => Math.max(0, Math.min(255, Math.round(n))).toString(16).padStart(2, "0");
  return "#" + c(r) + c(g) + c(b);
}

// mix blends `amount` of `other` into `base` (both hex), amount in [0,1].
function mix(base, other, amount) {
  const a = toRgb(base);
  const b = toRgb(other);
  return toHex(a.map((v, i) => v * (1 - amount) + b[i] * amount));
}

// srgbToLinear undoes the sRGB transfer function for one 0-255 channel, per the
// WCAG 2.1 relative-luminance definition.
function srgbToLinear(channel) {
  const c = channel / 255;
  return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
}

// relativeLuminance is WCAG 2.1's L for a hex colour, in [0,1].
export function relativeLuminance(hex) {
  const [r, g, b] = toRgb(hex).map(srgbToLinear);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

// contrastRatio is WCAG 2.1's ratio between two hex colours, in [1,21].
export function contrastRatio(a, b) {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

// INK_LIGHT / INK_DARK are the two candidates for text on an accent fill. The dark
// one is the UI's own ink (--text in app.css), not pure black, so a button label on
// a pale brand colour matches the type around it rather than out-blackening it.
export const INK_LIGHT = "#ffffff";
export const INK_DARK = "#14161a";

// accentInk picks the readable label colour for text on the accent fill. Which of
// the two wins is not a matter of taste: it is whichever has the higher WCAG
// contrast against the fill, which for a mid-tone brand colour is the difference
// between a legible primary button and one that fails an accessibility audit. The
// stock blue and a federal red both keep white; a pale brand yellow or mint gets
// dark ink instead of the white that was hard-coded at every such rule before.
export function accentInk(color) {
  const accent = normalizeHex(color) || DEFAULT_ACCENT;
  return contrastRatio(accent, INK_LIGHT) >= contrastRatio(accent, INK_DARK)
    ? INK_LIGHT
    : INK_DARK;
}

// DARK_SURFACE is the dark appearance's --surface (app.css, ADR-0507), the lightest
// ground text is set on there, and DARK_SOFT_SHARE how much of the accent its soft
// tint carries (`--accent-soft` in the dark block). Mirrors app.css; if those
// change, change these too.
export const DARK_SURFACE = "#1d2025";
const DARK_SOFT_SHARE = 0.22;

// accentOnDark is the brand colour as *text* in the dark appearance (ADR-0507). A
// colour chosen for a white page is usually too dark to read on a dark one — the
// federal red stands 3.3:1 on the dark surface, a navy under 2 — and a link nobody
// can read is not a brand colour shown, it is a link lost. So the colour is lightened
// towards white, a step at a time, until it reaches WCAG's 4.5:1 for text on both
// grounds it is set on: the surface, and the accent's own soft tint behind a pill or
// an active row. It keeps its hue; a colour that already reads stays as it is.
export function accentOnDark(color) {
  const accent = normalizeHex(color) || DEFAULT_ACCENT;
  const soft = mix(DARK_SURFACE, accent, DARK_SOFT_SHARE);
  for (let step = 0; step <= 20; step++) {
    const tone = mix(accent, "#ffffff", step * 0.05);
    if (contrastRatio(tone, DARK_SURFACE) >= 4.5 && contrastRatio(tone, soft) >= 4.5) return tone;
  }
  return "#ffffff";
}

// derivePalette turns one brand colour into the full accent variable map. The
// hover shade is the colour darkened ~18% (matching the stock #0b5cff→#0a4ad1
// step); the soft shade is a ~90% white tint, the pale background used behind
// pills, focus rings and the active drawer item; the ink is the label colour that
// stays readable on the accent itself; the on-dark tone is the accent as text in the
// dark appearance, which app.css reads only there.
export function derivePalette(color) {
  const accent = normalizeHex(color) || DEFAULT_ACCENT;
  return {
    "--accent": accent,
    "--accent-hover": mix(accent, "#000000", 0.18),
    "--accent-soft": mix(accent, "#ffffff", 0.9),
    "--accent-ink": accentInk(accent),
    "--accent-on-dark": accentOnDark(accent),
  };
}

// ---------- Applying + local cache ----------

// applyAccent sets the accent variables on the document root, or clears them all
// (falling back to app.css's :root default) when passed a falsy colour.
export function applyAccent(color) {
  const root = document.documentElement;
  const norm = normalizeHex(color);
  if (!norm) {
    for (const v of THEME_VARS) root.style.removeProperty(v);
    return;
  }
  for (const [k, val] of Object.entries(derivePalette(norm))) root.style.setProperty(k, val);
}

// applyLook selects a look on the document root, or the stock console when passed
// anything that is not one. The stylesheet does the rest (looks.css).
export function applyLook(look) {
  const root = document.documentElement;
  const id = normalizeLook(look);
  if (id) root.setAttribute("data-look", id);
  else root.removeAttribute("data-look");
}

// readCache returns the cached record as { color, vars, look } — color and vars
// absent without a brand colour, look "" without a look — or null when the cache
// holds neither.
export function readCache() {
  try {
    const raw = localStorage.getItem(THEME_KEY);
    if (!raw) return null;
    const t = JSON.parse(raw);
    if (!t) return null;
    const color = t.vars ? normalizeHex(t.color) : null;
    const look = normalizeLook(t.look);
    if (!color && !look) return null;
    return color ? { color, vars: t.vars, look } : { look };
  } catch { /* ignore malformed */ }
  return null;
}

// writeCache stores what the server holds: the accent with its derived palette, the
// look, both, or — when the organisation set neither — nothing at all.
function writeCache(color, look) {
  const norm = normalizeHex(color);
  const id = normalizeLook(look);
  if (!norm && !id) return clearCache();
  const record = {};
  if (norm) { record.color = norm; record.vars = derivePalette(norm); }
  if (id) record.look = id;
  try {
    localStorage.setItem(THEME_KEY, JSON.stringify(record));
  } catch { /* quota/denied — the server still holds the source of truth */ }
}

function clearCache() {
  try { localStorage.removeItem(THEME_KEY); } catch { /* ignore */ }
}

// currentAccent is the accent colour in effect locally (cached override or the
// default), for seeding the settings controls synchronously.
export function currentAccent() {
  const t = readCache();
  return (t && normalizeHex(t.color)) || DEFAULT_ACCENT;
}

// hasCustomAccent reports whether the organisation set a brand colour of its own,
// as opposed to the accent being the stock one or the look's.
export function hasCustomAccent() {
  const t = readCache();
  return !!(t && t.color);
}

// effectiveAccent is the accent the console is drawn with: the organisation's own
// brand colour when it set one, else the chosen look's, else the stock one.
export function effectiveAccent() {
  const t = readCache();
  if (t && t.color) return t.color;
  const look = LOOKS.find((l) => l.id === (t && t.look));
  return look ? look.swatch[2] : DEFAULT_ACCENT;
}

// currentLook is the look in effect locally, or "" for the stock console.
export function currentLook() {
  const t = readCache();
  return (t && t.look) || "";
}

// applyCurrent re-applies exactly what the cache holds (or clears to default) —
// used to revert an optimistic preview when a server write fails.
export function applyCurrent() {
  const t = readCache();
  applyAccent(t ? t.color : null);
  applyLook(t ? t.look : "");
}

// ---------- Server (source of truth) ----------

// getServerTheme reads the org-wide theme as { accent, look }, each "" when not set.
// It resolves to null on a network/parse failure so callers can distinguish "no
// override" from "couldn't reach the server" and keep the cache.
export async function getServerTheme() {
  try {
    const res = await fetch(THEME_URL);
    if (!res.ok) return null;
    const body = await res.json();
    return { accent: normalizeHex(body && body.accent) || "", look: normalizeLook(body && body.look) };
  } catch {
    return null;
  }
}

// getServerAccent reads the org-wide accent alone: "" when none is set, null when
// the server could not be reached.
export async function getServerAccent() {
  const t = await getServerTheme();
  return t ? t.accent : null;
}

// putTheme writes the named fields and caches what the server answers with. A field
// left out of `fields` keeps its stored value (settings.go, handleSetTheme), which is
// what lets the colour and the look be set by separate controls.
async function putTheme(fields) {
  const res = await fetch(THEME_URL, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(fields),
  });
  if (!res.ok) throw new Error(await errorMessage(res));
  let body = null;
  try { body = await res.json(); } catch { /* an empty answer: cache what was sent */ }
  const cached = readCache() || {};
  const pick = (key, fallback) => (body && typeof body[key] === "string" ? body[key]
    : key in fields ? fields[key] : fallback);
  writeCache(pick("accent", cached.color || ""), pick("look", cached.look || ""));
}

// setServerAccent persists the org-wide accent (admin-only when auth is on). It
// throws an Error carrying the server's message on failure (e.g. a 403 for a
// non-admin), so the caller can surface it and revert.
export async function setServerAccent(color) {
  const norm = normalizeHex(color);
  if (!norm) throw new Error("Not a valid colour");
  await putTheme({ accent: norm });
  return norm;
}

// clearServerAccent drops the organisation's own brand colour and keeps the look,
// so the accent falls back to the look's — or to the stock one without a look.
export async function clearServerAccent() {
  await putTheme({ accent: "" });
}

// setServerLook persists the org-wide look (admin-only when auth is on); "" returns
// to the stock console. The brand colour is left as it is. Throws like
// setServerAccent.
export async function setServerLook(look) {
  const id = normalizeLook(look);
  if (look && !id) throw new Error("Not a look this version ships");
  await putTheme({ look: id });
  return id;
}

// resetServerAccent clears the whole org-wide theme — brand colour and look —
// restoring the built-in console.
export async function resetServerAccent() {
  const res = await fetch(THEME_URL, { method: "DELETE" });
  if (!res.ok) throw new Error(await errorMessage(res));
  clearCache();
}

async function errorMessage(res) {
  try {
    const body = await res.json();
    if (body && body.error) return body.error;
  } catch { /* fall through */ }
  return res.status === 403
    ? "Changing the theme requires the admin role"
    : `Request failed (${res.status})`;
}

// syncFromServer reconciles the local cache with the org-wide value on boot: the
// server's accent and look are applied and cached; an empty value clears the local
// one; an unreachable server leaves the cache (already applied by the bootstrap)
// intact. A page that does not link looks.css gets the attribute and no palette —
// the look is the Console's, and the public pages keep their own token set.
export async function syncFromServer() {
  const theme = await getServerTheme();
  if (theme === null) return; // offline — keep whatever the bootstrap applied
  applyAccent(theme.accent || null);
  applyLook(theme.look);
  writeCache(theme.accent, theme.look);
}
