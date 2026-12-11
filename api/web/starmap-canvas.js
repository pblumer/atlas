// The starmap for a landscape too large to draw as SVG (ADR-draft-starmap-canvas).
//
// Up to CANVAS_ABOVE nodes the starmap is an SVG with a node element per resource,
// and its layout compares every node with every other one: measured, 400 nodes paint
// in about a second and 800 in more than two (api/panoramamesh.go). Past that it is
// the layout and the DOM that run out, not the screen. This module is the other way
// to draw the same picture:
//
//   - settleLarge lays the graph out with a Barnes-Hut approximation, so a step costs
//     n·log n rather than n², and starts from where everything already was, so a
//     re-read of a live landscape moves nothing that did not change;
//   - drawLarge paints it on one canvas: every edge as one path and every kind's nodes
//     as one fill, so a frame of a few thousand nodes costs a few milliseconds and a
//     zoom or a hover repaints instead of restyling thousands of elements;
//   - nodeAt answers what is under the pointer, which the SVG got from the DOM.
//
// It owns nothing about the starmap's meaning. Which node is selected, lit or in the
// impact, what a node is called and what colour its kind is are all decided by
// panorama-mesh.js and handed in; this module only puts them on the bitmap.

// CANVAS_ABOVE is where the starmap stops being an SVG. It is the budget the SVG was
// measured to (meshMaxNodes before the canvas existed), so everything at or under it
// keeps the SVG and all it carries: shapes, notations' marks, keyboard focus, export.
export const CANVAS_ABOVE = 400;

// The layout's constants, in the starmap's world units, where an application is about
// 40 across and a worker about 12. They are d3-force's model (velocity Verlet, a
// decaying alpha, many-body repulsion, springs along the edges, a pull to the centre),
// scaled to those units.
const CHARGE = -620;          // repulsion of one ordinary node; an application counts thrice
const APP_MASS = 3;
const THETA2 = 1.44;          // Barnes-Hut opening criterion, squared (θ = 1.2)
const PULL = 0.035;           // the pull to the centre, so loose pieces do not drift off
const VELOCITY_DECAY = 0.42;
const ALPHA_MIN = 0.004;
const COLD_TICKS = 220;       // a cold start cools from 1 to ALPHA_MIN in this many steps
const WARM_ALPHA = 0.12;      // a warm start only resettles what moved
const WARM_TICKS = 40;        // and cools in this many steps
const WARM_SHARE = 0.8;       // the share of nodes that must already have a place
const GAP = 22;               // space between two nodes a spring holds together
// A spring to a hub (a worker forty applications call) is long and weak: it says
// "related" while the springs inside an application hold that application together.
// Without this the hubs pull every process into the middle and the picture is a
// sea urchin instead of a map.
const HUB = 24;
const HUB_REACH = 320;

// mulberry32, as the SVG layout seeds its own: the same landscape settles to the
// same picture every time, which is what lets a test point at a node.
function seeded(seed) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6D2B79F5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const massOf = (n) => (n.kind === "application" ? APP_MASS : 1);

// A quadtree cell. A leaf holds one body, or several that sit on the same point.
function cell(x, y, s) {
  return { x, y, s, kids: null, body: null, more: null, m: 0, cx: 0, cy: 0 };
}

function insert(root, n) {
  let q = root;
  for (let depth = 0; ; depth++) {
    if (!q.kids) {
      if (!q.body) { q.body = n; return; }
      // Coincident, or as deep as a float can usefully split: keep them together.
      if (depth > 40 || (q.body.x === n.x && q.body.y === n.y)) { (q.more ||= []).push(n); return; }
      const moved = [q.body, ...(q.more || [])];
      q.body = null; q.more = null; q.kids = [null, null, null, null];
      for (const b of moved) insert(childFor(q, b), b);
    }
    q = childFor(q, n);
  }
}

function childFor(q, n) {
  const h = q.s / 2;
  const k = (n.x >= q.x + h ? 1 : 0) + (n.y >= q.y + h ? 2 : 0);
  return (q.kids[k] ||= cell(q.x + (k & 1 ? h : 0), q.y + (k & 2 ? h : 0), h));
}

function accumulate(q) {
  if (q.kids) {
    for (const c of q.kids) {
      if (!c) continue;
      accumulate(c);
      q.m += c.m; q.cx += c.cx * c.m; q.cy += c.cy * c.m;
    }
  } else {
    let m = massOf(q.body);
    q.m = m; q.cx = q.body.x * m; q.cy = q.body.y * m;
    if (q.more) for (const b of q.more) { m = massOf(b); q.m += m; q.cx += b.x * m; q.cy += b.y * m; }
  }
  if (q.m) { q.cx /= q.m; q.cy /= q.m; }
}

function repel(q, n, alpha, jitter) {
  const dx = q.cx - n.x, dy = q.cy - n.y;
  let l = dx * dx + dy * dy;
  if (q.kids) {
    if (q.s * q.s < THETA2 * l) {
      // Far enough to stand for all of it at its centre of mass.
      const w = CHARGE * q.m * alpha / l;
      n.vx += dx * w; n.vy += dy * w;
      return;
    }
    for (const c of q.kids) if (c) repel(c, n, alpha, jitter);
    return;
  }
  push(q.body, n, alpha, jitter);
  if (q.more) for (const b of q.more) push(b, n, alpha, jitter);
}

// push is one body's repulsion on another, the near case Barnes-Hut does not group.
function push(b, n, alpha, jitter) {
  if (b === n) return;
  let x = b.x - n.x, y = b.y - n.y;
  if (!x && !y) { x = jitter(); y = jitter(); }
  let l = x * x + y * y;
  // Closer than a node's own size the force stops growing, or two nodes that start
  // on top of each other fling one another off the picture.
  if (l < 400) l = Math.sqrt(400 * l);
  const w = CHARGE * massOf(b) * alpha / l;
  n.vx += x * w; n.vy += y * w;
}

// springsFor turns edges into the springs between their two ends. Its strength is
// d3's: one over the smaller of the two ends' degrees, so a leaf hangs firmly off its
// owner while a node with many links is not torn apart by them.
function springsFor(nodes, edges) {
  const index = new Map(nodes.map((n, i) => [n.id, i]));
  const degree = new Array(nodes.length).fill(0);
  const pairs = [];
  for (const e of edges) {
    const a = index.get(e.from), b = index.get(e.to);
    if (a === undefined || b === undefined || a === b) continue;
    pairs.push([a, b]);
    degree[a]++; degree[b]++;
  }
  return pairs.map(([a, b]) => {
    const s = nodes[a], t = nodes[b];
    const most = Math.max(degree[a], degree[b]);
    const hub = most > HUB;
    return {
      s, t,
      dist: (s.r || 12) + (t.r || 12) + (hub ? HUB_REACH : GAP),
      strength: (1 / Math.min(degree[a], degree[b])) * (hub ? (HUB / most) * 0.25 : 1),
      bias: degree[a] / (degree[a] + degree[b]),
    };
  });
}

// settleLarge places every node (in place: x and y on the objects passed in) and
// returns how long it took, in milliseconds.
//
// pinned is the starmap's Map of id to {x, y} a reader dragged a node to; a pinned
// node stays exactly there and the rest settle around it. from is where each node
// was on the last paint: when most of the picture already has a place it is a warm
// start, which only lets the newcomers find theirs and the rest adjust, so a live
// re-read does not shuffle the map under the reader's eyes.
export function settleLarge(nodes, edges, { pinned = null, from = null, seed = 0x5EED, aspect = 1 } = {}) {
  const started = performance.now();
  const random = seeded(seed);
  const jitter = () => (random() - 0.5) * 1e-3;
  const byId = new Map(nodes.map((n) => [n.id, n]));
  let placed = 0;
  for (const n of nodes) {
    const pin = pinned?.get(n.id), was = from?.get(n.id);
    n.vx = 0; n.vy = 0; n.fx = null; n.fy = null;
    if (pin) { n.x = pin.x; n.y = pin.y; n.fx = pin.x; n.fy = pin.y; n.held = true; placed++; }
    else if (was) { n.x = was.x; n.y = was.y; placed++; }
    else n.x = n.y = undefined;
  }
  const warm = nodes.length > 0 && placed / nodes.length >= WARM_SHARE;

  // A cold start puts the applications on a sunflower and everything an application
  // holds beside it, so the simulation refines a sensible picture rather than
  // untangling a random one — that is most of why COLD_TICKS steps are enough.
  const apps = nodes.filter((n) => n.kind === "application" && n.x === undefined);
  apps.forEach((a, k) => {
    const r = 90 * Math.sqrt(k + 0.5), t = k * Math.PI * (3 - Math.sqrt(5));
    a.x = r * Math.cos(t); a.y = r * Math.sin(t);
  });
  const spread = 90 * Math.sqrt(Math.max(apps.length, nodes.length / 8) + 0.5);
  const anchorOf = (n) => {
    const own = n.application && byId.get(n.application);
    if (own && own.x !== undefined) return own;
    return null;
  };
  for (const n of nodes) {
    if (n.x !== undefined) continue;
    const anchor = anchorOf(n);
    const r = anchor ? 30 + random() * 90 : random() * spread, t = random() * Math.PI * 2;
    n.x = (anchor ? anchor.x : 0) + r * Math.cos(t);
    n.y = (anchor ? anchor.y : 0) + r * Math.sin(t);
  }

  const springs = springsFor(nodes, edges);
  // A node no spring holds is kept near the picture by the pull alone, so it gets
  // twice the pull, as the SVG layout gives it (ADR-0211 §7, amendment of
  // 2026-09-07): otherwise the loose nodes drift to the far edges of the wide axis.
  const sprung = new Set();
  for (const sp of springs) { sprung.add(sp.s); sprung.add(sp.t); }
  // The pull is weaker along the frame's long side, so the picture settles into the
  // shape it will be shown in rather than a disc with empty canvas beside it — the
  // SVG layout aims its pull for the same reason (see forcesFor).
  const wide = Math.min(Math.max(aspect, 0.4), 2.5);
  const pullX = PULL * Math.min(1, 1 / (wide * wide)), pullY = PULL * Math.min(1, wide * wide);
  const decay = warm ? 1 - Math.pow(ALPHA_MIN / WARM_ALPHA, 1 / WARM_TICKS)
    : 1 - Math.pow(ALPHA_MIN, 1 / COLD_TICKS);
  let alpha = warm ? WARM_ALPHA : 1;
  while (alpha > ALPHA_MIN && nodes.length > 1) {
    let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity;
    for (const n of nodes) {
      if (n.x < x0) x0 = n.x; if (n.y < y0) y0 = n.y;
      if (n.x > x1) x1 = n.x; if (n.y > y1) y1 = n.y;
    }
    const root = cell(x0, y0, Math.max(x1 - x0, y1 - y0) + 1);
    for (const n of nodes) insert(root, n);
    accumulate(root);
    for (const n of nodes) repel(root, n, alpha, jitter);
    for (const sp of springs) {
      const { s, t } = sp;
      let x = t.x + t.vx - s.x - s.vx, y = t.y + t.vy - s.y - s.vy;
      let l = Math.sqrt(x * x + y * y) || 1e-6;
      l = ((l - sp.dist) / l) * alpha * sp.strength;
      x *= l; y *= l;
      t.vx -= x * sp.bias; t.vy -= y * sp.bias;
      s.vx += x * (1 - sp.bias); s.vy += y * (1 - sp.bias);
    }
    for (const n of nodes) {
      if (n.fx != null) { n.x = n.fx; n.y = n.fy; n.vx = n.vy = 0; continue; }
      const loose = sprung.has(n) ? 1 : 2;
      n.vx -= n.x * pullX * loose * alpha; n.vy -= n.y * pullY * loose * alpha;
      n.x += (n.vx *= 1 - VELOCITY_DECAY);
      n.y += (n.vy *= 1 - VELOCITY_DECAY);
    }
    alpha -= alpha * decay;
  }
  for (const n of nodes) { delete n.vx; delete n.vy; delete n.fx; delete n.fy; }
  return performance.now() - started;
}

// The scale from world units to the canvas's own pixels, the same mapping the SVG's
// viewBox makes and pointToFrame inverts: the view is kept in the frame's aspect, so
// one factor serves both axes.
export function scaleOf(view, width) {
  return width / Math.max(view.w, 1e-9);
}

// shownRadius is how big a node is drawn, in screen pixels. Zoomed in it is its
// real size. Zoomed out a node would shrink to nothing long before the picture fits,
// so it keeps a floor that grows with how much it matters: an application stays a
// visible dot on a map of three thousand, a worker a speck.
export function shownRadius(r, k) {
  return Math.max(r * k, 1.2 + r / 9);
}

// nodeAt is the node under a point in world units, or null. A miss by a few pixels
// still counts — a two-pixel dot is not a target anybody can hit exactly. Where the
// point is on several, the one it is most nearly the centre of wins, relative to its
// size: zoomed out, a worker's dot beside an application's is still the worker's.
export function nodeAt(nodes, x, y, k) {
  let best = null, bestScore = Infinity;
  const slack = 5 / k;
  for (const n of nodes) {
    const reach = shownRadius(n.r, k) / k, d = Math.hypot(n.x - x, n.y - y);
    if (d - reach >= slack) continue;
    const score = d / reach;
    if (score < bestScore) { bestScore = score; best = n; }
  }
  return best;
}

// trace adds one node's outline to the current path: its shape where it is big
// enough on screen for a shape to read, a circle where it is not.
function trace(ctx, n, sx, sy, sr, vertices) {
  const pts = sr >= 6 ? vertices(n, sr) : null;
  if (pts && pts.length) {
    ctx.moveTo(sx + pts[0][0], sy + pts[0][1]);
    for (let i = 1; i < pts.length; i++) ctx.lineTo(sx + pts[i][0], sy + pts[i][1]);
    ctx.closePath();
  } else {
    ctx.moveTo(sx + sr, sy);
    ctx.arc(sx, sy, sr, 0, Math.PI * 2);
  }
}

// drawLarge paints one frame. The scene is everything the starmap knows about what
// to emphasise; see panorama-mesh.js paintLarge for where each piece comes from.
//
//   nodes, edges     placed nodes ({id, x, y, r, kind, severity, held}) and edges
//                    ({from, to}) — edges whose ends are not both present are skipped
//   view, width, height, dpr
//   paint(n)         {fill, stroke, ring} resolved colours for a node
//   vertices(n, r)   the node's shape as points around its centre, or [] for a circle
//   label(n)         the text under it, "" for none
//   lit              the id under the pointer, or null; its neighbours light with it
//   impact           Set of ids the selection's impact reaches, or null
//   picked           Set of selected ids
//   context          Set of ids shown only as context for a search, or null
//   colours          {edge, accent, ink, halo, text}
export function drawLarge(ctx, scene) {
  const { nodes, edges, view, width, height, dpr = 1, paint, vertices, label,
    lit = null, impact = null, picked = new Set(), context = null, colours } = scene;
  const t0 = performance.now();
  const k = scaleOf(view, width);
  const sx = (x) => (x - view.x) * k, sy = (y) => (y - view.y) * k;
  const byId = new Map(nodes.map((n) => [n.id, n]));

  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, width, height);

  // What is emphasised: the hovered node and its neighbours, or the impact of the
  // selection. The hover wins while it lasts, as it does on the SVG.
  let lights = null;
  const touching = [];
  if (lit && byId.has(lit)) {
    lights = new Set([lit]);
    for (const e of edges) {
      if (e.from === lit && byId.has(e.to)) { lights.add(e.to); touching.push(e); }
      else if (e.to === lit && byId.has(e.from)) { lights.add(e.from); touching.push(e); }
    }
  } else if (impact) {
    lights = impact;
  }
  const on = (id) => !lights || lights.has(id);

  // Edges first, all in one path; then the emphasised ones over them.
  ctx.lineWidth = 0.6;
  ctx.strokeStyle = colours.edge;
  ctx.globalAlpha = lights ? 0.1 : 0.35;
  ctx.beginPath();
  for (const e of edges) {
    const a = byId.get(e.from), b = byId.get(e.to);
    if (!a || !b) continue;
    ctx.moveTo(sx(a.x), sy(a.y)); ctx.lineTo(sx(b.x), sy(b.y));
  }
  ctx.stroke();
  const strong = lit && byId.has(lit) ? touching
    : impact ? edges.filter((e) => impact.has(e.from) && impact.has(e.to)) : [];
  if (strong.length) {
    ctx.globalAlpha = 0.9;
    ctx.lineWidth = 1.6;
    ctx.strokeStyle = colours.accent;
    ctx.beginPath();
    for (const e of strong) {
      const a = byId.get(e.from), b = byId.get(e.to);
      if (!a || !b) continue;
      ctx.moveTo(sx(a.x), sy(a.y)); ctx.lineTo(sx(b.x), sy(b.y));
    }
    ctx.stroke();
  }

  // Nodes: batched by colour and by whether they are dimmed, the dimmed ones first so
  // the emphasised ones are never under them. Off-screen nodes are not traced at all.
  const groups = new Map();
  for (const n of nodes) {
    const r = shownRadius(n.r, k), x = sx(n.x), y = sy(n.y);
    if (x < -r || y < -r || x > width + r || y > height + r) continue;
    const p = paint(n);
    const dim = !on(n.id), faint = !dim && context && context.has(n.id);
    const key = `${dim ? 0 : 1}|${p.fill}|${p.stroke}|${faint ? 1 : 0}`;
    let g = groups.get(key);
    if (!g) groups.set(key, (g = { dim, faint, fill: p.fill, stroke: p.stroke, items: [] }));
    g.items.push([n, x, y, r]);
  }
  const ordered = [...groups.values()].sort((a, b) => Number(!a.dim) - Number(!b.dim));
  for (const g of ordered) {
    ctx.globalAlpha = g.dim ? 0.2 : g.faint ? 0.75 : 1;
    ctx.beginPath();
    for (const [n, x, y, r] of g.items) trace(ctx, n, x, y, r, vertices);
    ctx.fillStyle = g.fill;
    ctx.fill();
    ctx.lineWidth = 1.2;
    ctx.strokeStyle = g.stroke;
    ctx.stroke();
  }
  ctx.globalAlpha = 1;

  // Severity survives the zoom-out: a ring around anything critical or in need of
  // attention, thick enough to find on a map of thousands.
  for (const n of nodes) {
    const ring = paint(n).ring;
    if (!ring || !on(n.id)) continue;
    const r = shownRadius(n.r, k) + 2.5;
    ctx.beginPath(); ctx.arc(sx(n.x), sy(n.y), r, 0, Math.PI * 2);
    ctx.lineWidth = 2.2; ctx.strokeStyle = ring; ctx.stroke();
  }
  // The selection and the node under the pointer, outlined.
  for (const id of new Set([...picked, ...(lit ? [lit] : [])])) {
    const n = byId.get(id);
    if (!n) continue;
    ctx.beginPath(); ctx.arc(sx(n.x), sy(n.y), shownRadius(n.r, k) + 4, 0, Math.PI * 2);
    ctx.lineWidth = id === lit ? 2.5 : 2;
    ctx.strokeStyle = id === lit ? colours.accent : colours.ink;
    ctx.stroke();
  }

  // Names, in screen pixels so they stay readable at every zoom. Most important first
  // — the hovered node, the selection, what is lit, then the biggest — and a name that
  // would overlap one already written is left out rather than written over it.
  const taken = [];
  const free = (x0, y0, x1, y1) => {
    for (const b of taken) if (x0 < b[2] && x1 > b[0] && y0 < b[3] && y1 > b[1]) return false;
    taken.push([x0, y0, x1, y1]);
    return true;
  };
  const rank = (n) => (n.id === lit ? 4 : picked.has(n.id) ? 3 : lights?.has(n.id) ? 2 : 0);
  const candidates = nodes.filter((n) => {
    if (lights && !lights.has(n.id) && !picked.has(n.id)) return false;
    if (lights || picked.has(n.id)) return true;
    // Unemphasised, a name appears once its node is big enough on screen to own one;
    // an application's a little earlier, because it is what the map is read by.
    return n.r * k >= (n.kind === "application" ? 3 : 9);
  }).sort((a, b) => rank(b) - rank(a) || b.r - a.r);
  ctx.textAlign = "center";
  ctx.textBaseline = "top";
  ctx.lineJoin = "round";
  let named = 0;
  for (const n of candidates) {
    const text = label(n);
    if (!text) continue;
    const x = sx(n.x), y = sy(n.y) + shownRadius(n.r, k) + 3;
    if (x < -200 || x > width + 200 || y < -20 || y > height + 20) continue;
    const strongName = rank(n) >= 3 || n.kind === "application";
    ctx.font = `${strongName ? "600 " : ""}${rank(n) >= 3 ? 13 : 11}px system-ui, sans-serif`;
    const shown = text.length > 40 && rank(n) < 3 ? text.slice(0, 39) + "…" : text;
    const w = ctx.measureText(shown).width;
    if (!free(x - w / 2 - 2, y, x + w / 2 + 2, y + 15)) continue;
    ctx.lineWidth = 3; ctx.strokeStyle = colours.halo; ctx.strokeText(shown, x, y);
    ctx.fillStyle = colours.text; ctx.fillText(shown, x, y);
    named++;
  }
  return { ms: performance.now() - t0, named };
}
