// Filling a catalogue, as a screen rather than as a sequence of curl calls.
//
// The shop's three models landed with an API and no authoring surface: catalogues,
// products, the edges between them and the release that freezes all of it were
// reachable only by somebody willing to hand-write JSON. That is an answer for
// whoever wrote the API. The product manager's actual question is "how do I put a
// laptop in the catalogue", and this page answers exactly that.
//
// Three things it does deliberately:
//
//   - **It publishes here, and shows every refusal.** Publish is the moment the
//     catalogue is proven: both graphs acyclic, every binding resolved, a text for
//     every declared language, ranks unique. The server answers 422 with the whole
//     list, and this page renders that list rather than a status code — the problems
//     are the work, and hiding them behind "publish failed" would make the screen
//     useless exactly when it matters.
//   - **It binds processes from what is deployed**, never from free text. A product
//     whose provisioning process does not exist is an order that fails at the moment
//     somebody is waiting for a laptop, and a select list cannot make that mistake.
//   - **It keeps the two graphs apart.** Structure (composition, aggregation) says
//     what belongs to what; precedence (requires) says what must exist first. They
//     are different questions, they are validated separately, and a screen that put
//     them in one list would teach the conflation the record had to correct.

// The console's "pick one of these" dialog, shared rather than reinvented: it is
// what replaced the window.prompt pickers elsewhere, and it is covered by an
// end-to-end test against exactly the list length a prompt could not show.
import { openPickModal } from "./pickmodal.js";
// The plan, and a box for every catalogue, product and process the file would
// replace (ADR-0467).
import { importAsking } from "./importchoices.js";
import { isForeignAnswer } from "./apifailure.js";
import { mappingsCard, wireMappings } from "./packagemappings.js";
import { fmtDateTime } from "./datefmt.js";
// A product's picture is scaled in the browser before it is uploaded, exactly as a
// person's is (ADR-0391, amended).
import { uploadPicture, PRODUCT } from "./picturescale.js";
// A product's content from the wiki (ADR-0491):
// the panel, the catalogue's refresh, and the words the read-only fields use.
import { mountContentPanel, mountCatalogRefresh } from "./catalog-content.js";
import { t } from "./i18n.js";
import { deliveryCard, wireDelivery } from "./deliveryreport.js";
import { foldCards, pageOf } from "./fold.js";
// The symbols the shop's tile layout draws (ADR-0525); the keys are
// the only names a product may carry as its icon.
import { PRODUCT_ICONS, drawIcon } from "./shop-icons.js";

const esc = (s) => String(s == null ? "" : s).replace(/[&<>"']/g, (c) =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const fmtTime = (unix) => unix ? fmtDateTime(unix * 1000) : "—";

// refusalCard is a refused publish as the page shows it, whichever button asked:
// Publish below the release list, or Save & Publish in the product form.
function refusalCard(err) {
  return `<div class="card" style="margin-top:12px; border-color:var(--danger)">
    <b>Not published.</b>
    <p class="muted" style="margin:6px 0 0">Nothing was frozen; the catalogue is unchanged.</p>
    ${publishRefusal(err)}</div>`;
}

// carriedRefusal is a Save & Publish whose publish was refused. The save reloads the
// page, which would take the report with it, so it is carried across the reload and
// shown where the Publish button shows its own.
let carriedRefusal = null;

// carriedWarnings are the warnings of a publish that went through. Every publish
// reloads the page, so they ride across the reload like a refusal does, and are
// shown in the same place.
let carriedWarnings = null;

// warningsCard renders what a publish that went through warns about: answers of a
// product's order form that reach one of its processes in the clear
// (ADR-0443). The release stands; the
// card says what to change before the next one.
function warningsCard(warnings) {
  const where = (p) => (p.item ? `item ${p.item}` : p.catalog ? `catalogue ${p.catalog}` : "");
  return `<div class="card publish-warnings" style="margin-top:12px; border-color:var(--warn)">
    <b>Published, with ${warnings.length} ${warnings.length === 1 ? "warning" : "warnings"}.</b>
    <p class="muted" style="margin:6px 0 0">The release stands. These answers are kept in the
      process's history as they were given:</p>
    <ul style="margin:6px 0 0">${warnings.map((p) => {
    const w = where(p);
    return `<li>${w ? `<b>${esc(w)}</b> — ` : ""}${esc(p.message)}</li>`;
  }).join("")}</ul></div>`;
}

// publishRefusal renders why a publish was refused.
//
// The server proves a catalogue at publish and answers 422 with every problem at
// once — each one naming the catalogue or the item it belongs to. That list *is*
// the work: "no text for declared language de" tells a product manager what to
// type, and a status code tells them to ask somebody. So the list is rendered as
// a list, and the fallback is only for a failure that is not a refusal at all.
function publishRefusal(err) {
  const problems = ((err.body || {}).problems) || [];
  if (!problems.length) {
    // Not a refusal: a 403, a 500, a network fault. err.message is what there is,
    // and when even that is empty — HTTP/2 carries no reason phrase, so statusText
    // is "" — the status number is more use than a blank box.
    return `<pre style="white-space:pre-wrap; margin:8px 0 0">${
      esc(err.message || `HTTP ${err.status || "?"}`)}</pre>`;
  }
  const where = (p) => (p.item ? `item ${p.item}` : p.catalog ? `catalogue ${p.catalog}` : "");
  // Most messages are a predicate about what they name — "is quarantined — …",
  // "has no passed recheck …", "holds content copied before …" — and read as a
  // sentence after the name. A dash between the two made "item laptop — is
  // quarantined — the page …" read as three fragments; only a message that is not a
  // predicate keeps it.
  const predicate = (m) => /^(is|has|holds|names|binds|carries)\b/.test(String(m || ""));
  return `<p style="margin:8px 0 0">${problems.length} ${
    problems.length === 1 ? "problem" : "problems"} to fix:</p>
    <ul style="margin:6px 0 0">${problems.map((p) => {
    const w = where(p);
    return `<li>${w ? `<b>${esc(w)}</b>${predicate(p.message) ? " " : " — "}` : ""}${esc(p.message)}</li>`;
  }).join("")}</ul>`;
}

// The vocabularies, spelled as the server spells them (api/catalog/catalog.go).
// They are duplicated here rather than fetched because they are part of this
// screen's shape — a kind the server does not know would be refused on save, and
// STATES/KINDS/EDGE_KINDS are pinned by a test against the Go source so the two
// cannot drift.
const STATES = [
  { id: "draft", name: "Draft", what: "not orderable; still being worked on" },
  { id: "active", name: "Active", what: "orderable, within its lifecycle window" },
  { id: "withdrawn", name: "Withdrawn", what: "no longer offered; existing orders still resolve through it" },
];

const APPROVAL_KINDS = [
  { id: "none", name: "No approval", ref: "", what: "provisioned as soon as it is ordered" },
  { id: "fixed", name: "A named person", ref: "username", what: "always the same approver" },
  { id: "role", name: "A group", ref: "group", what: "whoever in the group picks it up" },
  { id: "superior", name: "The orderer's superior", ref: "", what: "resolved through the directory, and escalates up the chain" },
];

// EDGE_KINDS is the whole vocabulary of the catalogue's edges, used to *read* one.
const EDGE_KINDS = [
  { id: "composition", name: "contains", what: "an integral part, always ordered with the whole and not deselectable" },
  { id: "aggregation", name: "optionally contains", what: "offered beside the whole and separately orderable" },
  { id: "requires", name: "requires", what: "precedence: the other must be provisioned first" },
  { id: "excludes", name: "must not be held with", what: "incompatibility: one person may never hold both" },
];

// STRUCTURE_CHOICES are the three states one service can be in with respect to one
// product — the kit's whole vocabulary, in the order somebody reads them.
const STRUCTURE_CHOICES = [
  { id: "none", name: "not part of it", what: "no relation to this product" },
  { id: "composition", name: "included", what: "always ordered with it, and not deselectable" },
  { id: "aggregation", name: "optional", what: "offered beside it, ordered only if ticked" },
];

// STRUCTURE_IDS are the edge kinds the kit owns — every choice above except "not
// part of it", which is the absence of an edge rather than one of its own. Derived
// from the list rather than spelled again, because a fourth answer added above and
// forgotten here would be a save that silently drops it.
const STRUCTURE_IDS = STRUCTURE_CHOICES.map((c) => c.id).filter((c) => c !== "none");

// PAIRWISE_KINDS is what the pairwise form may still *write* (#1022).
//
// Structure is assembled per product now: a catalogue is built out of services that
// each provision themselves, and what a product adds is an arrangement — which of
// them come with it, and which are offered beside it. That is one question asked per
// service, and asking it again as "pick a from, pick a relationship, pick a to"
// would be a second way to say the same thing. Two ways drift, and the one that
// drifts here decides what somebody is actually ordering.
//
// Everything the kit does not own is pairwise, and derived rather than listed for
// the reason STRUCTURE_IDS is: a fourth kind added above and forgotten here would
// be a kind nothing can author. Both of them *are* pairwise — "the account before
// the mailbox" and "never these two together" are statements about two products
// that belong to neither.
const PAIRWISE_KINDS = EDGE_KINDS.filter((k) => !STRUCTURE_IDS.includes(k.id));

// textOf reads a multilingual name, preferring the catalogue's first language and
// falling back to the id — a product with no text yet is still a product, and a row
// that rendered as an empty cell would be unfindable.
function textOf(texts, langs, fallback) {
  const t = texts || {};
  for (const l of langs || []) if (t[l]) return t[l];
  const any = Object.values(t).find(Boolean);
  return any || fallback;
}

// ---------- The listing ----------

export async function viewCatalogs({ api, toast, view, isSuperseded }) {
  let cats = [];
  let report = null;
  let translation = null;
  let mappings = null;
  let accounts = null;
  // The products, so the list can be searched by what the catalogues offer and not
  // only by what they are called. null is "could not be read": the search then
  // matches product ids, which is what a catalogue itself holds, rather than nothing.
  let products = null;
  // null means the directory could not be read, which is different from an empty
  // one: the first degrades to typed ids, the second says there are no groups yet.
  let dir = null;
  try {
    cats = (await api("GET", "/api/v1/catalogs")) || [];
    products = await api("GET", "/api/v1/catalog-products").catch(() => null);
    dir = await api("GET", "/api/v1/principals").catch(() => null);
    // Which approval rules reach nobody. null is "could not be read", which the
    // card below says out loud rather than rendering as "nothing is wrong".
    report = await api("GET", "/api/v1/catalog-products/approver-report").catch(() => null);
    // And where a catalogue is written in one of its languages and not another.
    // Publishing refused that until it was pointed out that the shop falls back
    // rather than showing a blank — so the refusal held usable catalogues back and
    // protected nobody. This card is what took its place, and it is the whole
    // reason removing the refusal is safe: a gap nothing says out loud is a gap
    // that surfaces months later as "the French shop reads oddly".
    translation = await api("GET", "/api/v1/catalog-products/translation-gaps").catch(() => null);
    // What other installations' names mean here, as package imports chose them
    // (ADR-0467), and the accounts a fixed approver may name.
    mappings = await api("GET", "/api/v1/catalogs/import/mappings").catch(() => null);
    accounts = await api("GET", "/api/v1/users/assignable").catch(() => null);
  } catch (e) {
    if (isSuperseded()) return;
    throw e;
  }
  if (isSuperseded()) return;

  const offers = catalogOffers(cats, products);
  const rows = cats.map((c) => `<tr data-cat="${esc(c.id)}">
    <td><a href="#/catalog/c/${encodeURIComponent(c.id)}">${esc(textOf(c.texts, c.languages, c.id))}</a>
      <div class="muted">${esc(c.id)}</div></td>
    <td>${c.rank}</td>
    <td>${esc((c.languages || []).join(", ")) || "—"}</td>
    <td data-sort="${(c.items || []).length}"
      data-filter="${esc(productFilterText(c, offers.get(c.id)))}">${(c.items || []).length}<div
      class="cat-prod-hits" hidden></div></td>
    <td>${(c.groups || []).length
    ? esc((c.groups || []).map((g) => nameOfPrincipal(dir, g)).join(", "))
    : "<span class='muted'>nobody yet</span>"}</td>
    <td>${fmtTime(c.updatedAt)}</td>
  </tr>`).join("");

  view.innerHTML = `
    <div class="row">
      <h2 style="margin:0">Catalogues</h2>
    </div>
    <p class="muted" style="max-width:62ch">A catalogue is what one audience is offered.
      Which one a person sees is decided by their groups and its rank — the highest rank
      they reach wins — so two catalogues may not share a rank. A catalogue naming no
      group reaches <b>nobody</b>: the dangerous default is the one where a catalogue
      somebody is still filling is already open to everybody.</p>
    ${cats.length ? `<p class="muted cat-prod-search-hint" style="max-width:62ch">${esc(t("catalog.list.productSearch"))}</p>` : ""}
    <div class="cat-cols">
      <div class="cat-main">
        ${cats.length ? `<table class="table cat-list">
          <thead><tr><th>Catalogue</th><th>Rank</th><th>Languages</th><th>Products</th><th>Audience</th><th>Changed</th></tr></thead>
          <tbody>${rows}</tbody></table>`
    : `<div class="empty"><p>No catalogue yet. The one beside it is the first.</p></div>`}
      </div>
      <aside class="cat-side">
    <div class="card">
      <h3 style="margin:0 0 10px">New catalogue</h3>
      <form class="cat-new">
        <label class="field">Name<input name="name" required autocomplete="off"
          placeholder="Workplace"></label>
        <label class="field">Languages<input name="languages" value="de" autocomplete="off"
          placeholder="de, fr"></label>
        <label class="field">Rank<input name="rank" type="number" value="${cats.length + 1}" required></label>
        ${audienceField(dir, [])}
        <button class="btn" type="submit">Create</button>
      </form>
    </div>
      </aside>
    </div>

    ${importCard()}
    ${mappingsCard(mappings, dir, accounts)}
    ${approverCard(report)}
    ${translationCard(translation)}
    ${deliveryCard()}`;

  wireProductSearch(view.querySelector("table.cat-list"), offers);
  wireImport({ api, toast, view });
  wireDelivery({ api, view });
  wireMappings({ api, toast, view, dir, accounts, redraw });

  view.querySelector(".cat-new").addEventListener("submit", async (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    const langs = languageList(f.get("languages"));
    if (!langs.length) { toast("A catalogue needs at least one language", "err"); return; }
    // The name is stored under the first language: a catalogue with a name in no
    // language it offers would fail to publish, and asking for the pair here is
    // simpler than explaining the refusal later.
    const texts = {}; texts[langs[0]] = String(f.get("name")).trim();
    try {
      const c = await api("POST", "/api/v1/catalogs", {
        texts, languages: langs, rank: Number(f.get("rank")),
        groups: audienceFrom(f), items: [],
      });
      location.hash = `#/catalog/c/${encodeURIComponent(c.id)}`;
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

// ---------- Finding a product from the list ----------
//
// Somebody looking for a product rarely knows which catalogue offers it, and the
// list of catalogues only said how many products each had. So the Products column's
// filter searches the products themselves — every name in every language, and the
// id — and a row that matched names the products that did.
//
// It is the column's own filter and not a box above the table (ADR-0286): the
// question "which catalogues offer this" is a narrowing of this list, and a second
// search over it would be a second way to narrow it that behaves differently. What
// the filter cannot do by itself is say *which* product matched, and that is the
// part drawn here.

// PRODUCT_COL is the Products column of the list: the cell that carries the search
// text and the matches. Spelled once, for the header and the listener to agree on.
const PRODUCT_COL = 3;

// PRODUCT_HITS is how many matches a row names before it counts the rest: a term of
// one letter matches most of a large catalogue, and a cell listing all of them would
// push every other catalogue off the screen.
const PRODUCT_HITS = 8;

// catalogOffers resolves each catalogue's product ids to what the search needs: the
// name shown, every text matched, and the id. A product the caller cannot read — its
// home is a catalogue somebody else maintains, or the list did not answer — is still
// offered here, and is found by its id rather than missing from the search.
function catalogOffers(cats, products) {
  const byID = new Map((products || []).map((p) => [p.id, p]));
  const out = new Map();
  for (const c of cats) {
    out.set(c.id, (c.items || []).map((iid) => {
      const p = byID.get(iid);
      const texts = Object.values((p && p.texts) || {}).filter(Boolean);
      return {
        id: iid,
        name: p ? textOf(p.texts, c.languages, iid) : iid,
        texts,
        hay: [iid, ...texts].join("\u0000").toLowerCase(),
      };
    }));
  }
  return out;
}

// productFilterText is what the Products column is filtered on: the count it shows,
// so a count typed there still finds its row, then every product's id and names.
function productFilterText(c, offered) {
  return [String((c.items || []).length), ...(offered || []).flatMap((o) => [o.id, ...o.texts])].join(" ");
}

// productMatches lists the products of one catalogue the term matches, in the
// catalogue's order. Matched one product at a time, unlike the column filter, which
// matches the cell's whole text: a term spanning the end of one name and the start of
// the next keeps the row there, and naming no product for it is the honest answer.
function productMatches(offered, term) {
  if (!term) return [];
  return (offered || []).filter((o) => o.hay.includes(term));
}

// productHitsHTML draws the matches of one row. A product found by a name in another
// language than the one shown says that name too, or the row would name a product
// with nothing in it like what was typed.
function productHitsHTML(catID, hits, term) {
  const shown = hits.slice(0, PRODUCT_HITS).map((o) => {
    const other = o.name.toLowerCase().includes(term) || o.id.toLowerCase().includes(term)
      ? "" : o.texts.find((x) => x.toLowerCase().includes(term)) || "";
    return `<li><a href="#/catalog/c/${encodeURIComponent(catID)}/p/${encodeURIComponent(o.id)}">${esc(o.name)}</a>${other
      ? ` <span class="muted">(${esc(other)})</span>` : ""}<div class="muted">${esc(o.id)}</div></li>`;
  }).join("");
  const rest = hits.length - PRODUCT_HITS;
  return `<ul>${shown}</ul>${rest > 0 ? `<div class="muted">${esc(t("catalog.list.productHitsMore", { n: rest }))}</div>` : ""}`;
}

// wireProductSearch redraws the matches whenever the list is filtered. It listens to
// the table's own pass (table.js, dt-apply) rather than to the input: a box emptied by
// its cross or by Escape fires no input event, and the matches of a search nobody is
// running any more must not stay on the screen.
function wireProductSearch(table, offers) {
  if (!table) return;
  table.addEventListener("dt-apply", (e) => {
    const term = (e.detail && e.detail.filters && e.detail.filters[PRODUCT_COL]) || "";
    for (const row of table.tBodies[0].rows) {
      const box = row.querySelector(".cat-prod-hits");
      if (!box) continue;
      const hits = productMatches(offers.get(row.dataset.cat), term);
      box.hidden = hits.length === 0;
      box.innerHTML = hits.length ? productHitsHTML(row.dataset.cat, hits, term) : "";
    }
  });
}

const list = (s) => String(s || "").split(",").map((x) => x.trim()).filter(Boolean);

// languageList cuts the language box into tags.
//
// On a comma, a semicolon or any run of whitespace. A language tag can contain
// none of the three, so all three are separators and none of them is ambiguous —
// and a maintainer who reaches for the wrong one gets the languages they meant
// instead of one refusal naming a tag they never intended to write.
//
// This is NOT the normalisation ADR-0413 refused. That was about a stored ENTRY
// that might be one tag or two, where only its author knew which; this is about
// how a human's single line is cut into entries at all, and that has one reading.
// The API stays strict: it takes a list, and an entry carrying a separator is
// still refused there, because nothing typed it — a caller built it.
const languageList = (s) => String(s || "").split(/[,;\s]+/).filter(Boolean);

// approverCard is the standing list of approval rules that reach nobody.
//
// An approval rule's reference becomes a task's assignee or its candidate groups,
// and neither is checked when the rule is written nor reported when it fires: the
// approval is created, lands in nobody's inbox, and the order waits. The picker in
// the product form stops new ones being written; it shows a broken rule only to
// somebody who happens to open that product, and a rule written last year is
// exactly the one nobody opens.
//
// Three states, and the third is the reason this is a card rather than a line:
//
//   - problems, listed with what each names and why it reaches nobody;
//   - none, said as "none of the N I looked at" — an empty list with no count
//     reads as "nothing was checked", which is the answer somebody wants to see;
//   - unreadable, said out loud. The server refuses rather than guessing when it
//     cannot resolve accounts and groups, and the page must not turn that refusal
//     into a clean bill of health.
function approverCard(report) {
  if (report === null) {
    return `<div class="card" data-fold="approvers" style="margin-top:18px; max-width:860px">
      <h2 style="margin:0 0 6px">Approvers</h2>
      <p class="muted" style="margin:0">This report could not be read, so nothing here says
        whether any approval rule reaches somebody.</p></div>`;
  }
  const problems = report.problems || [];
  const checked = report.checked || 0;
  if (!problems.length) {
    return `<div class="card" data-fold="approvers" style="margin-top:18px; max-width:860px">
      <h2 style="margin:0 0 6px">Approvers</h2>
      <p class="muted" style="margin:0">Every approval rule reaches somebody
        &mdash; ${checked} product${checked === 1 ? "" : "s"} checked.</p></div>`;
  }
  const rows = problems.map((p) => `<tr>
    <td><code>${esc(p.itemId)}</code></td>
    <td><a href="#/catalog/c/${encodeURIComponent(p.homeCatalog)}">${esc(p.homeCatalog)}</a></td>
    <td>${esc(p.kind)}</td>
    <td>${p.ref ? `<code>${esc(p.ref)}</code>` : "<span class='muted'>—</span>"}</td>
    <td>${esc(p.why)}</td></tr>`).join("");
  return `<div class="card" data-fold="approvers" style="margin-top:18px; max-width:860px">
    <h2 style="margin:0 0 6px">Approvers that reach nobody</h2>
    <p class="muted" style="max-width:62ch; margin:0 0 10px">${problems.length} of ${checked}
      products name an approver that resolves to nobody. The approval is still created when one
      is ordered; it lands in no inbox, and the order waits without saying why. Correct each in
      its home catalogue.</p>
    <table class="table">
      <thead><tr><th>Product</th><th>Home</th><th>Kind</th><th>Names</th><th>Why</th></tr></thead>
      <tbody>${rows}</tbody></table></div>`;
}

// translationCard is what a catalogue still owes its own languages.
//
// It exists because a gate was removed. Publishing used to refuse a product named
// in one declared language and not another; the refusal protected no reader — the
// shop shows the name the catalogue has rather than a blank — but it did make
// the gap impossible to ignore. A gap nobody says out loud arrives months later
// as "the French shop reads oddly", reported by a reader rather than found by a
// maintainer.
//
// Grouped by product and not listed per language, because four rows reading
// "no name in fr", "no description in fr", "no category in fr", "no product group
// in fr" are one piece of work: open that product. The three states are the
// approver card's, for the reason given there.
function translationCard(report) {
  if (report === null) {
    return `<div class="card" data-fold="translations" style="margin-top:18px; max-width:860px">
      <h2 style="margin:0 0 6px">Translations</h2>
      <p class="muted" style="margin:0">This report could not be read, so nothing here says
        whether any catalogue is missing a translation.</p></div>`;
  }
  const gaps = report.gaps || [];
  const checked = report.checked || 0;
  // Both counts, because either alone is ambiguous: no gaps across no catalogues
  // is the answer somebody maintaining nothing gets, and it must not read like a
  // finished estate.
  const covered = (report.catalogs || []).length;
  const over = `${checked} product${checked === 1 ? "" : "s"} in
    ${covered} catalogue${covered === 1 ? "" : "s"}`;
  if (!gaps.length) {
    return `<div class="card" data-fold="translations" style="margin-top:18px; max-width:860px">
      <h2 style="margin:0 0 6px">Translations</h2>
      <p class="muted" style="margin:0">Every product is written in every language its
        catalogue declares &mdash; ${over} checked.</p></div>`;
  }
  // One row per product per catalogue, with what is missing gathered into it.
  const byProduct = new Map();
  for (const g of gaps) {
    const at = `${g.catalog}\u0000${g.item}`;
    if (!byProduct.has(at)) byProduct.set(at, { catalog: g.catalog, item: g.item, what: [] });
    byProduct.get(at).what.push(g.message);
  }
  const rows = [...byProduct.values()].map((r) => `<tr>
    <td><code>${esc(r.item)}</code></td>
    <td><a href="#/catalog/c/${encodeURIComponent(r.catalog)}">${esc(r.catalog)}</a></td>
    <td>${r.what.map((w) => esc(w)).join("; ")}</td></tr>`).join("");
  return `<div class="card" data-fold="translations" style="margin-top:18px; max-width:860px">
    <h2 style="margin:0 0 6px">Still to translate</h2>
    <p class="muted" style="max-width:62ch; margin:0 0 10px">${byProduct.size} of ${over}
      say something in one of their catalogue's languages and not in another. This
      does <b>not</b> stop a publish: the shop shows the language that exists rather than a
      blank, which is why it is worth publishing and why nothing else would ever mention it.</p>
    <table class="table">
      <thead><tr><th>Product</th><th>Catalogue</th><th>Missing</th></tr></thead>
      <tbody>${rows}</tbody></table></div>`;
}

// ---------- Who, picked rather than typed ----------
//
// The header above says this page binds processes from what is deployed and never
// from free text, because a product naming a process nobody wrote is an order that
// fails while somebody waits for a laptop. The same rule had an exception: every
// field about *people* asked for an opaque id, typed from memory.
//
// It was worse than inconvenient. The audience field's placeholder read
// "kunde-a, kunde-b" — names — while Catalog.ReachedBy compares its entries against
// the group ids a session carries (`grp_…`). Following the placeholder produced a
// catalogue that reaches nobody, with no error anywhere, and the hint beside the
// sharing form sent the reader to Console → Organization, which shows group names
// and not their ids.
//
// The directory (ADR-0073) is what makes the picker possible at all: it is readable
// by any authenticated caller, where GET /api/v1/groups is admin-only and the people
// who fill catalogues are product managers.

// nameOfPrincipal resolves an id through the directory and answers with the id
// itself when it cannot. The id is the truth; the name is the courtesy.
function nameOfPrincipal(dir, id) {
  const hit = (dir || []).find((p) => p.id === id);
  return hit ? hit.name : id;
}

// groupChoices is what an audience may be: groups, and nothing else. ReachedBy
// compares a catalogue's audience against group ids, so a user named there would
// match nothing — and a picker offering one would manufacture the very mistake it
// exists to prevent. The sharing picker below offers both, because membership is a
// different question with a different answer.
function groupChoices(dir) {
  return (dir || []).filter((p) => p.type === "group")
    .slice().sort((a, b) => a.name.localeCompare(b.name));
}

// audienceField is a picker over the directory, and the old id field when there is
// no directory to pick from. Degrading is not a nicety: a picker with no options
// and no explanation is worse than the input it replaced, because it looks like an
// answer ("there are no groups") to a question it never asked.
function audienceField(dir, chosen) {
  const have = new Set(chosen || []);
  if (dir === null) {
    return `<label class="field">Audience (group ids, comma separated; empty reaches nobody)
      <input name="groups-raw" value="${esc((chosen || []).join(", "))}" autocomplete="off"></label>
      <p class="muted" style="margin:0 0 10px">The directory could not be read, so groups are
        named by id here for now.</p>`;
  }
  const choices = groupChoices(dir);
  // A group named here but gone from the directory keeps its box, checked. Dropping
  // it would let saving the form remove an audience silently, and leaving it out
  // unchecked would do the same on the next save.
  const orphans = (chosen || []).filter((id) => !choices.some((g) => g.id === id))
    .map((id) => ({ id, name: `${id} — no longer in the directory` }));
  const boxes = [...choices, ...orphans];
  if (!boxes.length) {
    return `<div class="field">Audience
      <p class="muted" style="margin:6px 0 0">No group exists yet, so this catalogue can reach
        nobody. An administrator creates groups under Console → Administration → Organization.</p></div>`;
  }
  return `<div class="field">Audience (none chosen reaches nobody)
    <div class="audience-boxes" style="display:grid; gap:4px; margin-top:6px">
      ${boxes.map((g) => `<label style="display:flex; gap:6px; align-items:center; font-weight:400">
        <input type="checkbox" name="groups" value="${esc(g.id)}"${have.has(g.id) ? " checked" : ""}>
        <span>${esc(g.name)}</span></label>`).join("")}
    </div></div>`;
}

// shareWhoField offers the directory, or asks for an id when there is none to
// offer. Both halves of a grant come from one choice here — the type and the id —
// because they are one fact about one person, and asking for them separately is
// how "user" ends up in front of a group id.
function shareWhoField(dir, cat) {
  if (dir === null) {
    return `<label class="field">Kind<select name="type">
        <option value="user">One account</option>
        <option value="group">A group — everybody in it</option>
      </select></label>
      <label class="field">Id
        <input name="id" required autocomplete="off" placeholder="usr_… or grp_…">
        <span class="muted">The directory could not be read, so the account or group is
          named by id here for now.</span></label>`;
  }
  // Whoever already holds a grant, and the owner, are not offered again: adding
  // somebody twice is not a second grant, it is a list that disagrees with itself.
  const taken = new Set([cat.ownerId, ...(cat.members || []).map((m) => (m.ref || {}).id)]);
  const choices = dir.filter((p) => !taken.has(p.id))
    .slice().sort((a, b) => a.name.localeCompare(b.name));
  if (!choices.length) {
    return `<p class="muted" style="margin:0 0 10px">Everybody in the directory already
      maintains this catalogue.</p>`;
  }
  return `<label class="field">Who<select name="who" required>
      ${choices.map((p) => `<option value="${esc(p.type)}|${esc(p.id)}">${esc(p.name)}${
    p.type === "group" ? " (group)" : ""}</option>`).join("")}
    </select></label>`;
}

// approvalFrom reads the approver the chosen kind asks for, and nothing else.
//
// Reading only the field in play is what clears a ref when somebody switches from
// "a named person" to "the orderer's superior": the old username would otherwise
// ride along in a rule that has no use for it, and sit in the catalogue looking
// like an answer to a question nobody asked.
//
// A kind that is not one of the four built-in ones names an approval process of the
// installation's own (order.Line.ApprovalProcess), and its approver is whatever
// that process reads — so it is kept in its own field and sent back as it was.
function approvalFrom(f) {
  const kind = String(f.get("akind") || "none");
  const field = isProcessKind(kind) ? "aref-process" : { fixed: "aref-fixed", role: "aref-role" }[kind];
  return { kind, ref: field ? String(f.get(field) || "").trim() : "" };
}

// isProcessKind is true for an approval kind this form has no built-in meaning for:
// a registered approval process named directly.
const isProcessKind = (kind) => !!kind && !APPROVAL_KINDS.some((k) => k.id === kind);

// approvalKindOptions is the kind select's options. The four built-in kinds, plus
// the product's own kind where it names an approval process: without it the select
// would show "No approval", and saving any other field would silently store that.
function approvalKindOptions(ap, opt) {
  const kind = ap.kind || "none";
  const own = isProcessKind(kind)
    ? opt(kind, kind, `${kind} — approval process of this installation`) : "";
  return APPROVAL_KINDS.map((k) => opt(k.id, kind, `${k.name} — ${k.what}`)).join("") + own;
}

// audienceFrom reads whichever of the two controls was rendered. The picker names
// its boxes "groups"; the degraded input is "groups-raw", and its absence is what
// says a picker was drawn.
const audienceFrom = (f) =>
  f.get("groups-raw") === null ? f.getAll("groups").map(String) : list(f.get("groups-raw"));

// The target references, as one line of `system:reference` each.
//
// One per line rather than comma-separated, because a reference is frequently a
// distinguished name and a distinguished name is full of commas. The system is
// split on the *first* colon for the same reason in the other direction: an LDAP
// URL or a scoped SKU carries colons of its own, and splitting on the last one
// would silently move half the reference into the system name.
const targetLines = (targets) =>
  (targets || []).map((t) => `${t.system || ""}:${t.ref || ""}`).join("\n");

const parseTargets = (raw) => String(raw || "").split("\n")
  .map((line) => line.trim())
  .filter(Boolean)
  .map((line) => {
    const at = line.indexOf(":");
    // A line with no colon is kept as a reference with no system rather than
    // dropped. Publishing then refuses it by name, which is how the author finds
    // out — a line this form quietly swallowed would be a reference somebody
    // believes they entered.
    return at < 0
      ? { system: "", ref: line }
      : { system: line.slice(0, at).trim(), ref: line.slice(at + 1).trim() };
  });

// The orderable shapes, as one line of `id = name` each.
//
// A variant is an id and a name per language, and the form's other multilingual
// field — the product's own name — is one box per language. That does not scale
// here: the number of shapes is unbounded, so a box per shape per language is a
// grid nobody can read, and adding a shape would have to add controls to a form
// that is one static string with one submit handler.
//
// So it is the idiom this form already uses for a list of small records, the way
// `targets` is: one line each, split on the first separator, with the syntax stated
// on the control. `=` and not `:`, because a name legitimately carries a colon
// ("15 Zoll: Aluminium") and an id does not.
//
// **Only the languages this catalogue declares are rendered**, exactly as the
// product's name boxes are. A text in a language it does not declare belongs to a
// catalogue that does, and [parseVariants] carries it through untouched rather than
// showing it here to be edited by somebody who cannot read it.
// The shapes a product is ordered in, as a grid: one row per shape, one column
// for its id and one for each language the catalogue declares.
//
// It replaces a textarea with a syntax of its own — `gross = de:Gross | en:Large`.
// That syntax was better than the semicolon convention it outlived, because it
// NAMED each language rather than making it a position to count out. It was still
// a syntax somebody had to be taught, in a form where every other text is a box,
// and the two separators it spent (`=` and `|`) were two characters a shape name
// could not contain.
//
// Rows rather than a textarea costs one thing and it is worth naming: a textarea
// can be pasted into and a grid cannot. What it buys is that a shape is entered
// the way everything else on this form is, and that the Nth column is the Nth
// language on every row without anybody checking.

// variantRows draws the grid. Two blank rows follow the stored ones so the common
// case — adding a shape to a product that has some — needs no button; the button
// below the grid is for the rest.
export function variantRows(variants, langs, blanks) {
  const ls = (langs || []).length ? langs : [""];
  const rows = [...(variants || [])];
  for (let n = 0; n < (blanks === undefined ? 2 : blanks); n += 1) rows.push({ id: "", texts: {} });
  const head = `<div class="varrow varhead" style="--langs:${ls.length}">
    <span>Id</span>${ls.map((l) => `<span>${esc(l || "name")}</span>`).join("")}</div>`;
  return `<div class="vargrid">${head}${rows.map((v, n) => variantRow(v, ls, n)).join("")}</div>`;
}

// variantRow is one shape. The id carries the row's index in its name, and every
// name box carries the same index, which is what ties a row together across a
// FormData that has no notion of rows.
function variantRow(v, ls, n) {
  const texts = v.texts || {};
  return `<div class="varrow" style="--langs:${ls.length}">
    <input name="var-${n}-id" value="${esc(v.id || "")}" autocomplete="off"
      spellcheck="false" placeholder="gross">
    ${ls.map((l) => `<input name="var-${n}-${esc(l)}" value="${esc(texts[l] || "")}"
      autocomplete="off" placeholder="${esc(l ? "" : "15 Zoll")}">`).join("")}</div>`;
}

// parseVariants reads the grid back.
//
// Rows are found by their id boxes rather than counted, so a row appended after
// the form was drawn is read like any other and a gap in the numbering is
// harmless. A row with no id is not a shape and is dropped — that is how one is
// removed, and it is why the blank rows at the bottom cost nothing.
//
// The declared languages are rebuilt from the row and the rest of the texts are
// kept: a name cleared in a box is cleared on the shape, and a name in a language
// this catalogue does not declare survives a save made here. That is the rule the
// product's own texts follow one level up, and it is why this takes the stored
// variants rather than building from the form alone.
//
// A row with an id and no name is kept rather than dropped, for the reason
// parseTargets keeps a line with no colon: a shape this form swallowed would be
// one somebody believes they entered. The shop falls back to the id, so the
// omission is visible rather than silent.
const parseVariants = (f, langs, stored) => {
  const was = {};
  for (const v of stored || []) was[v.id] = v.texts || {};
  const ls = (langs || []).length ? langs : [""];

  const indexes = [];
  for (const key of f.keys()) {
    const m = /^var-(\d+)-id$/.exec(key);
    if (m) indexes.push(Number(m[1]));
  }
  indexes.sort((a, b) => a - b);

  const out = [];
  for (const n of indexes) {
    const id = String(f.get(`var-${n}-id`) || "").trim();
    if (!id) continue;
    const texts = { ...(was[id] || {}) };
    for (const l of ls) {
      const name = String(f.get(`var-${n}-${l}`) || "").trim();
      if (name) texts[l] = name; else delete texts[l];
    }
    out.push({ id, texts });
  }
  return out;
};

// The product's actions (ADR-0429): everything that can be asked of a position. The
// first two rows are the order's own — the provision it starts and the return — and
// keep their key and effect; every further row is a change or a service somebody asks
// for, with the message the lifecycle process starts or waits at, who may ask, and
// what the button says in each language this catalogue declares.
//
// It replaces three boxes for ADR-0425's operation map. A product that still carries
// that map opens as the actions it means — the same reading the server's ActionList
// gives — and is saved as actions, so nothing is migrated and nothing is lost.
//
// Rows work like the shapes above: the index in every control's name ties a row
// together across a FormData that has no rows, a blank row is drawn for the common
// case, and clearing a row's key and message removes it.

const ACTION_TRIGGERS = ["customer", "operator", "system"];

// legacyActions reads the operation map as actions.
function legacyActions(ops) {
  const o = ops || {};
  const out = [];
  if (o.provision) out.push({ key: "provision", message: o.provision, effect: "provision" });
  if (o.deprovision) {
    out.push({ key: "deprovision", message: o.deprovision, effect: "deprovision", triggers: ["customer", "operator"] });
  }
  if (o.change) out.push({ key: "change", message: o.change, effect: "change", triggers: ["customer", "operator"] });
  return out;
}

// actionsOf is the rows the editor draws: the declared actions, or the operation map
// read as actions, always led by the provision and the return.
export function actionsOf(v) {
  const declared = (v.actions && v.actions.length) ? v.actions : legacyActions(v.operations);
  const fixed = ["provision", "deprovision"].map((k) => declared.find((a) => a.key === k)
    || { key: k, message: "", effect: k, triggers: k === "deprovision" ? ["customer"] : [] });
  return [...fixed, ...declared.filter((a) => a.key !== "provision" && a.key !== "deprovision")];
}

// actionRows draws the grid, with one blank row after the stored ones.
export function actionRows(v, langs) {
  const ls = (langs || []).length ? langs : [""];
  const rows = [...actionsOf(v), { key: "", message: "", effect: "change", triggers: [] }];
  const head = `<div class="actrow acthead" style="--langs:${ls.length}">
    <span>Key</span><span>Message</span><span>Effect</span><span>Who may ask</span>
    ${ls.map((l) => `<span>${esc(l ? `Label ${l}` : "Label")}</span>`).join("")}</div>`;
  return `<div class="actgrid">${head}${rows.map((a, n) => actionRow(a, ls, n)).join("")}</div>`;
}

// actionRow is one action. The first two rows are the order's: their key and effect
// are fixed, the provision is asked for by nobody but the order, and neither carries a
// label — the portal names the return in its own words.
export function actionRow(a, ls, n) {
  const fixed = n < 2;
  const trig = new Set(a.triggers || []);
  const who = fixed && a.effect === "provision" ? ["the order"]
    : (fixed ? ["customer", "operator"] : ACTION_TRIGGERS);
  const triggers = who[0] === "the order"
    ? `<span class="muted">the order</span>`
    : who.map((t) => `<label class="acttrig"><input type="checkbox" name="act-${n}-trig-${t}"${trig.has(t) ? " checked" : ""}> ${t}</label>`).join("");
  const effect = fixed
    ? `<input type="hidden" name="act-${n}-effect" value="${esc(a.effect)}"><span class="acteffect">${esc(a.effect)}</span>`
    : `<select name="act-${n}-effect">${["change", "service"].map((e) =>
      `<option value="${e}"${a.effect === e ? " selected" : ""}>${e}</option>`).join("")}</select>`;
  const labels = a.labels || {};
  return `<div class="actrow" style="--langs:${ls.length}" data-action-row="${n}">
    <input name="act-${n}-key" value="${esc(a.key || "")}" autocomplete="off" spellcheck="false"
      placeholder="storage-extend"${fixed ? " readonly" : ""}>
    <input name="act-${n}-msg" value="${esc(a.message || "")}" autocomplete="off" spellcheck="false"
      placeholder="${esc(fixed ? `laptop.${a.key}` : "laptop.storage.extend")}">
    ${effect}<span class="acttrigs">${triggers}</span>
    ${ls.map((l) => fixed ? "<span></span>" : `<input name="act-${n}-label-${esc(l)}"
      value="${esc(labels[l] || "")}" autocomplete="off">`).join("")}</div>`;
}

// parseActions reads the grid back, or nothing for a product with no lifecycle
// process. Labels in languages this catalogue does not declare, and the form and the
// outcomes this grid has no controls for yet, are carried from the stored action of
// the same key, so a save made here keeps what another catalogue or a later slice
// wrote.
export function parseActions(f, langs, stored) {
  if (!f.get("lifecycleProcess")) return undefined;
  const was = {};
  for (const a of actionsOf(stored || {})) was[a.key] = a;
  const ls = (langs || []).length ? langs : [""];
  const indexes = [];
  for (const key of f.keys()) {
    const m = /^act-(\d+)-key$/.exec(key);
    if (m) indexes.push(Number(m[1]));
  }
  indexes.sort((a, b) => a - b);
  const out = [];
  for (const n of indexes) {
    const key = String(f.get(`act-${n}-key`) || "").trim();
    const message = String(f.get(`act-${n}-msg`) || "").trim();
    if (!key && !message) continue;
    const effect = String(f.get(`act-${n}-effect`) || "").trim();
    const prior = was[key] || {};
    const a = { key, message, effect };
    const triggers = ACTION_TRIGGERS.filter((t) => f.get(`act-${n}-trig-${t}`));
    if (triggers.length) a.triggers = triggers;
    const labels = { ...(prior.labels || {}) };
    for (const l of ls) {
      const box = f.get(`act-${n}-label-${l}`);
      if (box === null) continue;
      const val = String(box).trim();
      if (val) labels[l] = val; else delete labels[l];
    }
    if (Object.keys(labels).length) a.labels = labels;
    if (prior.form) a.form = prior.form;
    if (prior.outcomes && Object.keys(prior.outcomes).length) a.outcomes = prior.outcomes;
    out.push(a);
  }
  return out;
}

// eligibleField is who may RECEIVE this product, as a picker over the directory
// and as an id field when there is no directory to pick from.
//
// A sibling of [audienceField] and deliberately not a call to it, because the two
// mean opposite things when nothing is chosen. A catalogue with no audience reaches
// **nobody** — fail-closed, so a shop being filled in is not open to everybody. A
// product with no eligible group narrows **nothing**: the catalogue's audience
// already decided, and this only ever narrows it further (ADR-0347). One control
// with one wording would state the wrong default for one of the two, and the
// wording is the whole value of the control.
//
// Orphans keep their box for the reason they do there: not drawing a value and
// unticking it save the same result, so a group the directory has lost would be
// dropped by the next save of an unrelated field.
function eligibleField(dir, chosen) {
  const have = new Set(chosen || []);
  const hint = "Empty is the ordinary case and narrows nothing. This never opens "
    + "anything: whoever is outside the catalogue's audience cannot reach the product "
    + "whatever is chosen here. It is the <b>recipient</b> who is checked and never "
    + "the orderer, so a manager ordering for a new hire keeps working &mdash; and an "
    + "order refused by it is refused when it is placed, with the product named.";
  if (dir === null) {
    return `<label class="field wide">Who may receive it (group ids, comma separated)
      <span class="muted" style="display:block; margin:2px 0 6px">${hint}</span>
      <input name="eligible-raw" value="${esc((chosen || []).join(", "))}" autocomplete="off">
      <span class="muted">The directory could not be read, so groups are named by id
        here for now.</span></label>`;
  }
  const choices = groupChoices(dir);
  const orphans = (chosen || []).filter((id) => !choices.some((g) => g.id === id))
    .map((id) => ({ id, name: `${id} — no longer in the directory` }));
  const boxes = [...choices, ...orphans];
  if (!boxes.length) {
    return `<div class="field wide">Who may receive it
      <span class="muted" style="display:block; margin:2px 0 6px">${hint}</span>
      <p class="muted" style="margin:0">No group exists yet, so there is nothing to
        narrow to. An administrator creates groups under Console → Administration → Organization.</p></div>`;
  }
  return `<div class="field wide">Who may receive it (none chosen narrows nothing)
    <span class="muted" style="display:block; margin:2px 0 6px">${hint}</span>
    <div class="eligible-boxes" style="display:grid; gap:4px; margin-top:6px">
      ${boxes.map((g) => `<label style="display:flex; gap:6px; align-items:center; font-weight:400">
        <input type="checkbox" name="eligible" value="${esc(g.id)}"${have.has(g.id) ? " checked" : ""}>
        <span>${esc(g.name)}</span></label>`).join("")}
    </div></div>`;
}

// eligibleFrom reads whichever of the two controls was rendered, the way
// audienceFrom does: the picker names its boxes "eligible", the degraded input is
// "eligible-raw", and its absence is what says a picker was drawn.
const eligibleFrom = (f) =>
  f.get("eligible-raw") === null ? f.getAll("eligible").map(String) : list(f.get("eligible-raw"));

// commandedByField is which process applications may COMMAND this product
// (ADR-0429 §10, decision 1): a process deployed into one of them may ask a held
// position for an action with a Shop send task in mode "command".
//
// The eligible picker's shape, and the audience's default. Nothing chosen allows
// nothing — fail-closed, because a process acting on somebody's held right is the
// one door here that no person opens. So the label states the empty case, as the
// other two pickers do, and the hint sets it against the eligible groups, where
// nothing chosen means the opposite.
//
// An application is offered by name and stored by its portable key (ADR-0134),
// which is the identity that survives a move between servers. A key that no
// application here carries keeps its box, for the reason an orphaned group does:
// a box not drawn saves the same result as one unticked, and the catalogue may
// have come from a server where that application exists — or the application may
// be one this reader may not see. A typed box takes a key that is not offered, and
// is the whole field when the applications could not be read (apps is null).
function commandedByField(apps, chosen) {
  return appKeysField(apps, chosen, {
    name: "commandedBy", cls: "commanded-by", verb: "command", placeholder: "hr-leavers",
    hint: "A process deployed into one of these applications may ask a held "
      + "position of this product for an action, with a Shop send task in mode "
      + "<code>command</code> &mdash; a leaver process returning the right, a maintenance "
      + "process resetting a password. It may ask only for an action whose triggers include "
      + "<b>operator</b> or <b>system</b>, and never for the provision. <b>Empty is the "
      + "default and means no process may command it</b> &mdash; the opposite of the "
      + "eligible groups, where nothing chosen narrows nothing. The list is read from the "
      + "newest published release when the task runs, so taking an application out and "
      + "publishing stops it at once, for every right already held.",
  });
}

// orderableByField is which process applications may ORDER this product for somebody
// (ADR-0520): a process deployed into one of them may place
// an order with a Shop send task in mode "order" — an HR joiner process ordering the
// starter package. The same picker as commandedByField, and the same fail-closed
// default, for the same reason: nobody opens this door by hand.
function orderableByField(apps, chosen) {
  return appKeysField(apps, chosen, {
    name: "orderableBy", cls: "orderable-by", verb: "order", placeholder: "hr-eintritte",
    hint: "A process deployed into one of these applications may order this product for "
      + "a person, with a Shop send task in mode <code>order</code> &mdash; an HR joiner "
      + "process ordering the starter package for somebody who joins. The order is placed "
      + "in the application's name and goes through every check a person's order does: "
      + "eligibility, conflicts, the orderable window and the approval rule. <b>Empty is "
      + "the default and means no process may order it.</b> The list is read from the "
      + "newest published release when the task runs.",
  });
}

// appKeysField is the picker behind both: application boxes by name, stored by
// portable key (ADR-0134), and a typed box for a key not offered.
function appKeysField(apps, chosen, o) {
  const keys = chosen || [];
  const typed = (value, label, note) => `<label style="display:block; margin-top:8px">${label}
      <input name="${o.name}-keys" value="${esc(value)}" autocomplete="off" spellcheck="false"
        placeholder="${o.placeholder}">
      <span class="muted" style="display:block; margin-top:2px">${note}</span></label>`;
  if (!Array.isArray(apps)) {
    return `<div class="field wide ${o.cls}">Applications whose processes may ${o.verb} it
      (application keys, comma separated; empty: no process may)
      <span class="muted" style="display:block; margin:2px 0 6px">${o.hint}</span>
      ${typed(keys.join(", "), "",
    "The applications could not be read, so they are named by key here for now.")}</div>`;
  }
  const keyed = apps.filter((a) => a && a.key)
    .map((a) => ({ key: a.key, name: a.name || a.key }))
    .sort((a, b) => a.name.localeCompare(b.name));
  const keyless = apps.filter((a) => a && !a.key).map((a) => a.name || a.id).filter(Boolean);
  const orphans = [...new Set(keys)].filter((k) => k && !keyed.some((a) => a.key === k));
  const boxes = [
    ...keyed.map((a) => ({ key: a.key, text: `${esc(a.name)} <code>${esc(a.key)}</code>` })),
    ...orphans.map((k) => ({ key: k, text: `<code>${esc(k)}</code> &mdash; no application here carries this key` })),
  ];
  const have = new Set(keys);
  return `<div class="field wide ${o.cls}">Applications whose processes may ${o.verb} it
    (none chosen: no process may)
    <span class="muted" style="display:block; margin:2px 0 6px">${o.hint}</span>
    ${boxes.length ? `<div class="commanded-boxes" style="display:grid; gap:4px; margin-top:6px">
      ${boxes.map((b) => `<label style="display:flex; gap:6px; align-items:center; font-weight:400">
        <input type="checkbox" name="${o.name}" value="${esc(b.key)}"${have.has(b.key) ? " checked" : ""}>
        <span>${b.text}</span></label>`).join("")}
    </div>` : `<p class="muted" style="margin:0">No application here has a key yet, so there is
      none to tick; name one by its key below.</p>`}
    ${keyless.length ? `<p class="muted" style="margin:6px 0 0">Not offered, because they have no
      portable key yet: ${keyless.map(esc).join(", ")}.</p>` : ""}
    ${typed("", "Another application, by its key (comma separated)",
    "For one not listed here &mdash; on another server, or one you cannot see. Once "
    + "saved it is listed above with the others, and unticking it there takes it away.")}</div>`;
}

// commandedByFrom reads the ticked boxes and the typed keys as one list, each once
// and none blank: publishing refuses a blank entry and a repeated one, and neither
// says anything a single entry does not. Always a list, empty included, because a
// save replaces the product and an absent field would keep the stored one — the
// eligible groups' rule. orderableByFrom is the same for the other list.
const appKeysFrom = (f, name) => [...new Set([
  ...f.getAll(name).map((k) => String(k).trim()),
  ...list(f.get(`${name}-keys`)),
].filter(Boolean))];
const commandedByFrom = (f) => appKeysFrom(f, "commandedBy");
const orderableByFrom = (f) => appKeysFrom(f, "orderableBy");

// The orderable window, as two dates.
//
// Nanoseconds in the record and days on the screen, and the conversion is the
// whole of the care this needs. A window is authored as "from this day until that
// day" — a product opens on the first of the month, not at 09:17:43 — so a
// maintainer types dates and the form decides what time of day each one means.
//
// **The end is the end of that day.** Somebody who writes 31.10. means the product
// is orderable on the 31st, and storing midnight would have closed it the moment
// the 30th ended. That is the off-by-one this pairing exists to prevent, and it is
// the reason the two sides are not converted by the same rule.
//
// UTC on both sides, because the record is the server's own Unix time and a
// browser's zone is not the server's. The hint says so rather than leaving a
// maintainer in Zurich to discover it from a product that opened at two in the
// morning.
const dayStart = (date) => date ? Date.parse(`${date}T00:00:00Z`) * 1e6 : 0;
const dayEnd = (date) => date ? Date.parse(`${date}T23:59:59.999Z`) * 1e6 : 0;

// dateOf renders one side back into the box it was typed in. Zero is unbounded and
// renders as an empty box, which is what an unbounded side means.
export const dateOf = (ns) => {
  const n = Number(ns) || 0;
  return n ? new Date(n / 1e6).toISOString().slice(0, 10) : "";
};

// lifecycleFrom reads the two boxes back.
//
// An omitted side stays zero rather than becoming a date, and the whole object is
// omitted when neither side is given: a product with `{from: 0, until: 0}` and one
// with no window at all are the same product, and writing the first would put a
// field in every record that says nothing.
const lifecycleFrom = (f) => {
  const from = dayStart(String(f.get("orderableFrom") || "").trim());
  const until = dayEnd(String(f.get("orderableUntil") || "").trim());
  return from || until ? { from, until } : {};
};

// Everything a product says per language, drawn as one box per language.
//
// A catalogue declares the languages it is kept in, and every text on a product
// is a map keyed by those tags. So the form draws the list: one box per declared
// language, side by side, each labelled with its tag. Four languages is four
// boxes in a row, and a catalogue that adds a fifth grows a fifth box without
// anybody editing this.
//
// It replaces a convention that packed the wordings into one box separated by
// semicolons (ADR-0412, amended). That convention was compact and it was a trap:
// the mapping from position to language was invisible, and the separator leaked —
// a live catalogue was saved with the single language tag `de; en`, because
// somebody applied the rule they had been taught here to the language list one
// screen up (ADR-0413). Every box
// now says which language it is, and nothing has to be counted.

// langFields draws the row. `prefix` is the control name each box carries before
// its tag, which is what productBody reads them back by.
function langFields(prefix, langs, values, opts) {
  const { rows, placeholder, listID } = opts || {};
  const ls = langs || [];
  return `<div class="langrow" style="--langs:${ls.length}">${ls.map((l) => `
    <label class="langbox"><span class="langtag">${esc(l)}</span>
      ${rows
    ? `<textarea name="${esc(prefix)}-${esc(l)}" rows="${rows}"
        placeholder="${esc(placeholder || "")}">${esc((values || {})[l] || "")}</textarea>`
    : `<input name="${esc(prefix)}-${esc(l)}" value="${esc((values || {})[l] || "")}"
        autocomplete="off" placeholder="${esc(placeholder || "")}"
        ${listID ? `list="${esc(listID)}-${esc(l)}"` : ""}>`}
    </label>`).join("")}</div>`;
}

// headingBoxes is what the two heading rows are filled with.
//
// A heading is two things on the record: the string everything GROUPS by, and a
// wording per language that is SHOWN (ADR-0412). Where there are wordings the boxes hold
// them. Where there are none — every product written before the wordings existed,
// and every heading somebody simply never translated — the key goes in the first
// declared language's box and the rest stand empty, because the key is what every
// language renders. That is what makes the row round-trip: what it shows, saved
// unchanged, stores what it read.
export function headingBoxes(key, texts, langs) {
  if ((langs || []).some((l) => (texts || {})[l])) return texts || {};
  const first = (langs || [])[0];
  return first && key ? { [first]: key } : {};
}

// headingFrom reads one heading row back into the key and the wordings.
//
// The key is the first box that has anything in it, in the order the catalogue
// declares its languages — so a maintainer who fills only the second box still
// gets a heading rather than a wording with nothing to group by, which publishing
// refuses. Writing the two apart is what ADR-0412 chose over making the heading a
// map: a key no reader sees keeps "same category" a fact about the catalogue.
//
// Wordings are stored only when more than one box is filled. One box is "this
// heading is not translated": the key renders in every language, which is what a
// single-language catalogue wants and what the whole installed base carries.
// Written for the declared languages only and merged over what is stored, so a
// wording belonging to a catalogue next door survives a save made here — the rule
// the names and the descriptions follow.
export function headingFrom(f, prefix, langs, was) {
  const texts = { ...(was || {}) };
  const filled = [];
  for (const l of langs || []) {
    const val = String(f.get(`${prefix}-${l}`) || "").trim();
    if (val) { texts[l] = val; filled.push(val); } else { delete texts[l]; }
  }
  if (filled.length < 2) {
    for (const l of langs || []) delete texts[l];
  }
  return { key: filled[0] || "", texts };
}

// knownHeadingsIn is the pick list for one box: every wording already used for
// this heading in THIS language, plus the keys of headings nobody has worded yet.
//
// Per language, because a German box offering French wordings is a list somebody
// has to read past. The keys are in it because a heading with no wordings is
// still a heading to reuse, and typing a second spelling of one is how a category
// becomes two.

function knownHeadingsIn(items, field, lang, first) {
  const out = new Set();
  for (const i of items) {
    const key = (i[field] || "").trim();
    const worded = (i[`${field}Texts`] || {})[lang];
    if (worded) out.add(worded);
    else if (key && first) out.add(key);
  }
  return [...out].sort();
}

// productBody is what saving the product form posts.
//
// A function and not a block inside the submit handler, for the reason
// workerCreateBody is one: what a create carries is the thing worth proving, and a
// body assembled inside an event listener can only be proved by clicking through
// the Console. The handler above keeps what is genuinely its own — the toasts, the
// picture, the second write that offers a new product.
//
// **Saving a product REPLACES it, and this form does not render every field a
// product has**: the orderable window has no control here. Built from the controls
// alone, the body cleared it on every save and moved the creation date to today —
// silently, because a field it dropped is one it never shows. So the stored record
// is the seed and the form's own fields are laid over it. It also carries the
// revision, which turns a colleague's edit in between from a silent overwrite into
// a refusal (ADR-0376).
//
// The four that used to sit in that list — the shapes, the search terms, the
// eligible groups and the ceiling — are rendered now, and being rendered is what
// makes them the form's to write: a control somebody can empty has to be able to
// empty it, or it is a field that only ever grows.
export function productBody(f, { productID, homeCatalog, langs, stored }) {
  const was = stored || {};
  // Texts are merged rather than rebuilt, for the same reason one level down: a
  // product is shared between catalogues, this form renders one box per language
  // *this* catalogue declares, and a text in a language it does not declare belongs
  // to a catalogue that does. Emptying a box that is rendered still clears that
  // text, or a text could be added and never taken away.
  const texts = { ...(was.texts || {}) };
  for (const l of langs || []) {
    const val = String(f.get(`t-${l}`) || "").trim();
    if (val) texts[l] = val; else delete texts[l];
  }
  // The descriptions follow the names exactly, merge rule included: this form
  // renders one box per language *this* catalogue declares, and a description in a
  // language it does not declare belongs to a catalogue that does and must survive
  // a save made here. Emptying a rendered box still clears it, or a description
  // could be written and never taken back.
  const descriptions = { ...(was.descriptions || {}) };
  for (const l of langs || []) {
    const val = String(f.get(`d-${l}`) || "").trim();
    if (val) descriptions[l] = val; else delete descriptions[l];
  }
  // The two headings, each read back from its own row of per-language boxes.
  const cg = headingFrom(f, "cat", langs, was.categoryTexts);
  const pg = headingFrom(f, "grp", langs, was.productGroupTexts);
  // A product bound to a content source takes its descriptions and keywords from
  // there (ADR-0491 § 1): the form draws
  // them read-only and without a name, so they are sent back exactly as stored —
  // which is what the server's save accepts for a bound product, and the only
  // thing it accepts.
  const bound = !!was.contentSource;
  return {
    ...was,
    id: productID, homeCatalog, state: f.get("state"), texts,
    kind: f.get("kind") || "",
    // Only a reference opens an address; on any other kind it is dropped, because
    // publishing refuses it there (ADR-0569).
    reference: referenceFrom(f, langs || [], was.reference),
    icon: f.get("icon") || "",
    descriptions: bound ? was.descriptions : descriptions,
    // The binding itself is never sent back. It is the server's (only linking,
    // refreshing and unlinking write it), a save that leaves it out keeps the
    // stored one, and the copy this page holds is not the stored one: its copy
    // times are Unix nanoseconds, past what a JavaScript number holds exactly, so
    // echoing them claimed a binding a few hundred nanoseconds off and every save
    // of a bound product was refused as a conflict.
    contentSource: undefined,
    approval: approvalFrom(f),
    category: cg.key, categoryTexts: cg.texts,
    productGroup: pg.key, productGroupTexts: pg.texts,
    price: String(f.get("price") || "").trim(),
    serviceLevel: serviceLevelFrom(f, langs || [], was.serviceLevel),
    configForm: f.get("configForm") || "",
    provisionProcess: f.get("provisionProcess") || "",
    deprovisionProcess: f.get("deprovisionProcess") || "",
    lifecycleProcess: f.get("lifecycleProcess") || "",
    // The operation map is read as actions and saved as actions (ADR-0429).
    operations: undefined,
    actions: parseActions(f, langs, was),
    // Who may command those actions (ADR-0429 §10). Not tied to the lifecycle
    // process the way the actions are: a product with two processes still has a
    // return a leaver process may ask for.
    commandedBy: commandedByFrom(f),
    orderableBy: orderableByFrom(f),
    lifecycleForm: f.get("lifecycleProcess") ? (f.get("lifecycleForm") || "") : "",
    multipleAllowed: !!f.get("multipleAllowed"),
    targets: parseTargets(f.get("targets")),
    keywords: bound ? was.keywords : list(f.get("keywords")),
    eligible: eligibleFrom(f),
    maxDays: maxDaysFrom(f),
    lifecycle: lifecycleFrom(f),
    // Merged over what is stored, so a name in a language this catalogue does not
    // declare survives a save made here — the rule the texts above follow.
    variants: parseVariants(f, langs, was.variants),
  };
}

// maxDaysFrom reads the ceiling as a whole number of days, and reads anything that
// is not one as no ceiling at all.
//
// Zero and a negative are different statements and only one of them is sayable
// here: zero means the right does not end, and a negative would grant a right that
// ended before it began — publishing refuses it, and the number input cannot
// produce it. What a browser *can* hand over is an empty string or, on a field
// somebody pasted into, text; both become no ceiling rather than NaN, which would
// marshal as null and reach the server as a number nobody typed.
const maxDaysFrom = (f) => {
  const days = Math.trunc(Number(f.get("maxDays")));
  return Number.isFinite(days) && days > 0 ? days : 0;
};

// ---------- One catalogue ----------

export async function viewCatalogDetail({ api, apiBytes, toast, view, isSuperseded, me, enforced }, id, focus, wanted) {
  let cat, items, releases, processes, forms, dir, people, unpublished, apps;
  try {
    [cat, items, releases, processes, forms, dir, people, unpublished, apps] = await Promise.all([
      api("GET", `/api/v1/catalogs/${encodeURIComponent(id)}`),
      api("GET", "/api/v1/catalog-products"),
      api("GET", `/api/v1/catalogs/${encodeURIComponent(id)}/releases`),
      api("GET", "/api/v1/processes"),
      // The forms a product may ask its orderer to fill in. Offered from what
      // exists, never as free text, for the reason the processes beside it are: a
      // product naming a form nobody wrote is a basket somebody cannot get past.
      api("GET", "/api/v1/forms").catch(() => []),
      // The principals directory (ADR-0073), for every place this page used to ask
      // somebody to type an id. null is "could not read it", which the pickers
      // degrade on; it is deliberately not [] , which would read as "nobody exists".
      api("GET", "/api/v1/principals").catch(() => null),
      // The accounts a task can be assigned to (ADR-0045), which is the one list
      // that carries a *username* — the principals directory carries display names
      // and ids, and an approval for a named person is matched by username.
      api("GET", "/api/v1/users/assignable").catch(() => null),
      // What publishing would change for the people ordering. .catch(() => null)
      // and deliberately not an empty answer: null is "not known" and draws
      // nothing, where an empty difference is drawn as "the shop is serving this
      // as it stands" — a claim a read that failed is in no position to make.
      api("GET", `/api/v1/catalogs/${encodeURIComponent(id)}/unpublished`).catch(() => null),
      // The process applications a product may let command it (ADR-0429 §10), offered
      // by name and stored by key. null is "could not be read", and the field falls
      // back to typed keys on it — a list that failed must not read as "none exist",
      // and must not take the rest of the form with it.
      api("GET", "/api/v1/applications").catch(() => null),
    ]);
  } catch (e) {
    if (isSuperseded()) return;
    throw e;
  }
  if (isSuperseded()) return;

  items = items || [];
  releases = releases || [];
  // Anything but a list is a read that did not answer, whatever it returned.
  apps = Array.isArray(apps) ? apps : null;
  const langs = cat.languages || [];
  const offered = cat.items || [];
  const byID = {};
  for (const it of items) byID[it.id] = it;
  // What this catalogue could still offer. Deliberately the list and not a
  // comparison of two counts: an id may be offered and no longer defined — the
  // product row says "offered but not defined" for exactly that — and one such
  // entry makes the counts equal while products nobody has offered are sitting
  // there, so the button to offer them was not drawn at all.
  const offerable = items.filter((it) => !offered.includes(it.id));

  // Deployed processes, by id, newest version first. A product binds an id and not
  // a version: what runs is whatever is deployed when the line is reached, which is
  // the same rule the order's approval process follows.
  const procIDs = [...new Set((processes || []).map((p) => p.processId || p.id).filter(Boolean))].sort();
  const formList = (forms || []).map((f) => ({ id: f.id, name: f.name || f.id }))
    .sort((a, b) => a.name.localeCompare(b.name));

  // One line per section that says what it holds, readable while it is folded: a
  // folded page is only quicker to read than an open one if the headings still
  // answer "is there anything to do here?".
  const drafts = offered.filter((iid) => byID[iid] && byID[iid].state !== "active").length;
  const missing = offered.filter((iid) => !byID[iid]).length;
  const bound = offered.filter((iid) => byID[iid] && byID[iid].contentSource).length;
  const share = referenceShare(offered, byID);
  const edges = cat.edges || [];
  const pending = unpublished && unpublished.released
    ? (unpublished.added || []).length + (unpublished.removed || []).length + (unpublished.changed || []).length
    : 0;
  const lastRelease = releases.reduce((a, r) => (!a || r.createdAt > a.createdAt ? r : a), null);
  const appearance = appearanceCard(cat, me, enforced);
  const sharing = sharingCard(cat, me, enforced, dir);
  const transfer = transferCard(cat);
  const purge = mayTheme(me, enforced) ? purgeCard(cat, items, langs) : null;
  // A catalogue maintained in another system is changed there: the server refuses
  // every edit made here, so the page says where and locks what it would refuse.
  const held = cat.maintainedIn || null;

  const steps = [
    pageSection("products", "1", "Products", [
    `${offered.length} offered`,
    drafts ? `${drafts} not active` : "",
    missing ? `${missing} not defined` : "",
    share.refs ? referenceShareText(share) : "",
  ], `<p>Create a product, or offer one that another catalogue already maintains. A
      product is edited through its <b>home catalogue</b>; every catalogue that offers it
      shows the same record.</p>
    ${share.refs ? `<p data-reference-share><b>${esc(referenceShareText(share))}.</b> A
      reference leads to another portal and is never ordered here. Nothing limits how many a
      catalogue lists, but a catalogue made mostly of references has become a list of links:
      worth asking whether some of them are things Atlas could fulfil.</p>` : ""}
    <p>Everything offered here is orderable once this catalogue is published. A product
      in <b>draft</b> or <b>withdrawn</b> state stops the publish until it is active or no
      longer offered: tick products and choose <b>${esc(t("catalog.withdraw.ticked"))}</b> to
      withdraw them and take them out of the offer in one step.</p>
    <p>A row's <b>export</b> downloads that one product as a file another installation
      imports; tick products in the first column to export several at once (tab
      ${tabLink(cat.id, "transfer", "Export and import")}).</p>`, `<div class="product-list">
      ${offered.length ? `<div class="product-table"><table class="table">
        <thead><tr><th aria-label="Export"></th><th>Product</th><th>State</th><th>Approval</th><th>Provisioned by</th><th></th></tr></thead>
        <tbody>${offered.map((iid) => productRow(byID[iid], iid, langs, offered.length > 1)).join("")}</tbody></table></div>`
    : `<div class="empty"><p>Nothing offered yet.</p></div>`}

      <div class="row" style="margin-top:10px">
        <button class="btn" data-act="new-product">New product</button>
        ${offerable.length ? `<button class="btn ghost" data-act="add-existing">Offer an existing product</button>` : ""}
        ${offered.length ? `<button class="btn ghost" data-act="withdraw-ticked">${esc(t("catalog.withdraw.ticked"))}</button>` : ""}
      </div>
      <div class="withdraw-report"></div>
      <!-- Two panels, and never both at once: editing a product and arranging what
           it is made of are two questions about the same row, and a row has one
           answer open at a time. They live here, under the button that opens a new
           product, and move into a row under the product being edited. -->
      <div class="product-panels">
        <div class="product-editor"></div>
        <div class="assemble-editor"></div>
      </div>
    </div>`),

    pageSection("content", "2", "Descriptions", [
    bound ? `${bound} from the wiki` : "written here",
  ], `<p>A product's name, description, keywords and picture are written in its editor
      (tab ${tabLink(cat.id, "products", "Products")}, <b>Edit</b>).</p>
    <p>Where a content source is configured, a product can take them from a wiki page
      instead: one page per language, its child pages appended. While it is linked those
      fields are read-only here, and the product owner maintains them in the wiki.</p>
    <p>${esc(t("content.catalog.intro"))}</p>`, `<div class="content-catalog"></div>
      ${bound ? "" : `<p class="muted cat-content-none">${esc(t("content.catalog.none"))}
        Link a product to a wiki page in its editor.</p>`}`),

    pageSection("relations", "3", "Assemble", [
    edges.length ? `${edges.length} relation${edges.length === 1 ? "" : "s"}` : "no relations",
  ], `<p>Three different questions, kept apart. <b>Structure</b> says what belongs to
      what — assemble it per product with <b>Assemble</b> in its row (tab
      ${tabLink(cat.id, "products", "Products")}). <b>Precedence</b> says what has to exist first, and it is what the
      fulfilment order is computed from; structure and precedence must both be free of
      cycles, and publishing proves it.</p>
    <p><b>Incompatibility</b> says what one person may never hold together — the clerk
      who may create a supplier must not also approve payments to it. Neither right is
      wrong there; the combination is, and an order that would produce it is refused
      rather than reported afterwards.</p>`, `<div class="cat-cols">
      <div class="cat-main">${edgeTable(edges, byID, langs)}</div>
      ${offered.length > 1 ? `<aside class="cat-side">${edgeForm(offered, byID, langs)}</aside>`
    : `<p class="muted">Two products are needed before one can relate to another.</p>`}
    </div>`),

    pageSection("publish", "4", "Publish", [
    !releases.length ? "never published"
      : pending ? `${pending} unpublished change${pending === 1 ? "" : "s"}`
        : unpublished && unpublished.released ? "up to date" : "",
    lastRelease ? `last ${fmtTime(lastRelease.createdAt)}` : "",
  ], `<p>Publishing freezes what the first three steps hold into a release. An order names one release
      and is immune to every edit made afterwards, which is why a catalogue can be
      reworked while approvals are still pending.</p>
    <p>Publishing checks the whole catalogue at once — a text for every language, every
      process binding, both graphs free of cycles — and lists every problem it finds.</p>`,
  `${unpublishedCard(unpublished, langs)}
    <div class="row"><button class="btn" data-act="publish">Publish</button></div>
    <div class="publish-report"></div>
    ${releases.length ? `<table class="table" style="margin-top:12px">
      <thead><tr><th>Release</th><th>Published</th><th>Products</th></tr></thead>
      <tbody>${releases.map((r) => `<tr><td>${esc(r.id)}</td><td>${fmtTime(r.createdAt)}</td>
        <td>${(r.items || []).length}</td></tr>`).join("")}</tbody></table>`
    : `<p class="muted">Never published. Until it is, the shop shows this catalogue to nobody.</p>`}`),
  ];
  const upkeep = [
    pageSection("settings", "", "What this catalogue is", [
    langs.join(", "),
    `rank ${cat.rank}`,
    (cat.groups || []).length ? `${cat.groups.length} audience group${cat.groups.length === 1 ? "" : "s"}` : "reaches nobody",
  ], `<p>Its name, the languages it is offered in, its rank against the other catalogues,
      and who reaches it.</p>
    <p>${(cat.groups || []).length
    ? "Everybody in these groups reaches this catalogue, unless a higher-ranked one reaches them first."
    : "<b>No group named, so nobody reaches this catalogue</b> — the shop will tell them no catalogue is assigned to them."}</p>
    <p>Adding a language is a commitment every product has to meet before the next
      publish.</p>`, `<div class="card">
      <form class="cat-meta">
        ${langs.map((l) => `<label class="field">Name (${esc(l)})<input name="t-${esc(l)}"
          value="${esc((cat.texts || {})[l] || "")}" autocomplete="off"></label>`).join("")}
        <label class="field">Languages<input name="languages" value="${esc(langs.join(", "))}" autocomplete="off"></label>
        <label class="field">Rank<input name="rank" type="number" value="${cat.rank}"></label>
        ${audienceField(dir, cat.groups)}
        <label class="field inline wide"><input type="checkbox" name="structured"
          ${cat.structured ? "checked" : ""}> Structured: Marktleistungen and services
          <span class="muted" style="display:block; margin:2px 0 6px">Every product then says
            whether it is a <b>Marktleistung</b> &mdash; the whole somebody orders, built from
            services &mdash; or a <b>service</b>, one building block with its own lifecycle
            process. The shop offers Marktleistungen only, a service only inside one, and the
            category and product group of a Marktleistung are <b>capability keys</b>: the
            category a capability, the product group one it requires. Publishing refuses what
            does not fit, so convert the products first and switch this on after.</span></label>
        <button class="btn" type="submit">Save</button>
      </form>
      </div>`),

    pageSection("appearance", "", "How this catalogue looks", [appearance.summary], appearance.about, appearance.body),

    pageSection("sharing", "", "Who maintains this catalogue", [sharing.summary], sharing.about, sharing.body),

    pageSection("reporting", "", t("catalog.reporting.title"), [reportingSummary(cat)], `<p>${esc(t("catalog.reporting.about"))}</p>`,
    reportingBody(cat, dir, mayShare(cat, me, enforced))),

    pageSection("transfer", "", "Export and import", [], transfer.about, transfer.body),

    purge ? pageSection("purge", "", "Delete for good", [], purge.about, purge.body, "danger") : "",
  ].filter(Boolean);
  const tab = pickTab(steps, upkeep, focus ? "products" : wanted);

  view.innerHTML = `
    <div class="row">
      <h2 style="margin:0">${esc(textOf(cat.texts, langs, cat.id))}</h2>
      <span class="muted">${esc(cat.id)}</span>
    </div>
    <p><a href="#/catalog">← All catalogues</a></p>
    ${held ? maintainedBanner(held, mayTheme(me, enforced)) : ""}
    <p class="muted cat-steps-intro">Four steps, in the order a catalogue is filled: put
      products in, describe them, assemble them, publish. Each is a tab, set apart from
      one more for the catalogue's own settings; the address names the tab that is open,
      so a link or a bookmark leads straight to it.</p>
    ${catalogTabs(steps, upkeep, tab, cat.id)}`;
  // A card inside a tab that is headed as a topic folds like every topic (fold.js). The
  // page folds them itself rather than waiting for the router, so a card is folded or
  // open as remembered from the first paint, also where the page is mounted without
  // the router.
  foldCards(view, pageOf(location.hash));
  // The address names the tab that is open, also when it was reached naming none, or
  // naming one this catalogue does not draw (the purge, for somebody who is not an
  // administrator). Corrected in place, so the router does not draw the page again.
  // An address naming a product is put back by focusProduct, once it has opened it.
  const here = catalogTabHref(cat.id, tab);
  if (!focus && location.hash.startsWith("#/catalog/c/") && location.hash !== here) {
    try { history.replaceState(null, "", here); } catch { /* the address stays; the tab is shown */ }
  }

  wire({ api, apiBytes, toast, view }, cat, items, byID, langs, procIDs, formList,
    mayShare(cat, me, enforced), mayTheme(me, enforced), dir, people, apps);
  // After wire(), which starts this render's listeners: the tabs' is one of them.
  wireTabs(view);
  wireTransfer({ api, toast, view }, cat);
  wireReporting({ api, toast, view }, cat, redraw);
  // Refreshing every bound product is offered only where there is one: a catalogue
  // without a bound product has nothing to refresh, and an installation without a
  // content source cannot have one, so its screen is the one it always had.
  mountCatalogRefresh(view.querySelector(".content-catalog"), { api, toast, reload: redraw }, cat.id,
    offered.filter((iid) => byID[iid] && byID[iid].contentSource).length);
  wirePurge({ api, toast, view }, cat);
  wireWithdraw({ api, toast, view });
  if (held) {
    holdEditing(view, held);
    wireTakeBack({ api, toast, view }, cat);
  }
  // Last, once every control is wired and the held ones are disabled: opening the
  // product is a click on its own edit button, and that has to mean what it means
  // when somebody presses it.
  if (focus) focusProduct({ toast, view }, cat.id, focus);
}

// focusProduct opens the product an address named (#/catalog/c/<id>/p/<product>):
// the products tab shown, its row on screen, its editor open beneath it — what pressing
// its edit button does, because that is what "open this product" means on this page.
// A product offered here and defined nowhere this maintainer can read has no editor,
// and a product whose catalogue is maintained elsewhere has its button disabled; both
// are marked in the list instead. One the catalogue no longer offers is said.
//
// The address is then put back to the products tab's. The page redraws itself by
// re-entering its address after every save, and an address still naming the product
// would open its editor again after saving another product, or after closing it.
function focusProduct({ toast, view }, catID, pid) {
  try { history.replaceState(null, "", catalogTabHref(catID, "products")); } catch { /* the address stays; the page still opens the product */ }
  const row = [...view.querySelectorAll(".product-list tbody tr")]
    .find((r) => [...r.querySelectorAll("[data-id]")].some((b) => b.dataset.id === pid));
  if (!row) {
    toast(t("catalog.focus.notOffered", { id: pid }), "err");
    return;
  }
  showTab(view, "products");
  const edit = row.querySelector('button[data-act="edit"]');
  if (edit && !edit.disabled) edit.click();
  else row.classList.add("product-focus");
  row.scrollIntoView({ block: "start" });
}

// ---------- A catalogue maintained in another system ----------
//
// A wiki that keeps a catalogue as its own pages publishes it through the document
// import, and the next publish replaces what the import carries
// (ADR-0565). So the server refuses
// every change made here while the catalogue is maintained there, and the page says so
// before anybody makes one: a banner naming the system with a link to where the
// catalogue is maintained, and every control in the sections the server would refuse
// disabled. The appearance stays an administrator's, and exporting stays open. An
// administrator sees the one way out — taking the catalogue back.

// HELD_SECTIONS are the sections whose writes the server refuses while the catalogue
// is maintained elsewhere.
const HELD_SECTIONS = ["products", "content", "relations", "publish", "settings", "sharing", "reporting", "purge"];

// safeLink answers an address the banner may link to: an absolute https URL, or "".
function safeLink(u) {
  try {
    const url = new URL(String(u || ""));
    return url.protocol === "https:" ? url.href : "";
  } catch { return ""; }
}

// maintainedBanner says where the catalogue is maintained and, to an administrator,
// how to take it back.
export function maintainedBanner(m, admin) {
  const name = m.name || m.client;
  const href = safeLink(m.url);
  return `<div class="card cat-maintained" role="status" style="border-color:var(--warn); background:var(--warn-soft)">
    <p style="margin-top:0"><b>${esc(t("catalog.maintained.title", { name }))}</b></p>
    <p>${esc(t("catalog.maintained.body", { name }))}</p>
    ${href ? `<p><a href="${esc(href)}" target="_blank" rel="noopener noreferrer">${esc(t("catalog.maintained.open", { name }))}</a></p>` : ""}
    ${admin ? `<p class="muted">${esc(t("catalog.maintained.takeBackAbout", { name }))}</p>
      <div class="row"><button class="btn ghost danger" data-act="take-back">${esc(t("catalog.maintained.takeBack"))}</button></div>` : ""}
  </div>`;
}

// holdEditing disables every control in the sections the server would refuse, so a
// save is not offered that can only be answered 409. The product table's export
// ticks and each row's export stay, because exporting reads.
export function holdEditing(view, m) {
  const why = t("catalog.maintained.locked", { name: m.name || m.client });
  for (const key of HELD_SECTIONS) {
    const sec = view.querySelector(`.cat-section[data-section="${key}"]`);
    if (!sec) continue;
    for (const el of sec.querySelectorAll("button, input, select, textarea")) {
      if (el.classList.contains("export-pick") || el.dataset.act === "export-product") continue;
      el.disabled = true;
      el.title = why;
    }
  }
}

// wireTakeBack asks before it takes the catalogue back, and reloads the page, which is
// then an ordinary catalogue again.
function wireTakeBack({ api, toast, view }, cat) {
  const btn = view.querySelector("button[data-act='take-back']");
  if (!btn) return;
  const name = cat.maintainedIn.name || cat.maintainedIn.client;
  btn.addEventListener("click", async () => {
    if (!window.confirm(t("catalog.maintained.confirm", { name }))) return;
    try {
      await api("DELETE", `/api/v1/catalogs/${encodeURIComponent(cat.id)}/maintainer`);
      toast(t("catalog.maintained.done"));
      redraw();
    } catch (err) { toast(err.message, "err"); }
  });
}

// ---------- Deleting for good ----------
//
// A catalogue has no delete on a production server: an order placed years ago and a
// right still held resolve through it (ADR-0312), and a product is withdrawn instead.
// A development installation is the exception — somebody imports a catalogue, orders
// from it to watch the fulfilment run, and must be able to start over — so an
// administrator can purge one (ADR-0469). It is on unless the server
// was started with --catalogue-purge=false, which a production installation should be.
//
// The card never deletes on the first click. It asks the server what would go and
// shows the whole answer — the orders, the running work, the holds, the warnings —
// and the button stays disabled until the id is typed again. On a server that switched
// the purge off it shows the same preview and says so, because "what would this
// remove" is still worth knowing where it cannot be done.

// purgeCard is the administrator's panel for deleting this catalogue, or products
// whose home it is, for good. The products are boxes to tick and go in one purge,
// one or forty: one preview names them all, and an order carrying nothing but them
// goes whole, which deleting them one after the other would not do.
function purgeCard(cat, items, langs) {
  const own = items.filter((it) => it.homeCatalog === cat.id);
  return {
    about: `<p>For a development or test installation only.</p>
      <p>Deletes the catalogue, or products of its own, with every order placed from
      it, the process instances still working those orders and the rights they granted —
      with no undo.</p>
      <p>On a production installation withdraw a product instead.</p>`,
    body: `<div class="card cat-purge" style="max-width:62ch; border-color:var(--danger)">
      <div class="row">
        <button class="btn danger" type="button" data-act="purge-catalog">Delete this catalogue…</button>
      </div>
      ${own.length ? `<div class="field" style="margin-top:12px">${esc(t("catalog.purge.products"))}
        <div class="purge-products" style="max-height:16em; overflow:auto; margin-top:4px">${own.map((it) =>
    `<label style="display:block"><input type="checkbox" name="purgeProduct" value="${esc(it.id)}"> ${
      esc(textOf(it.texts, langs, it.id))} (${esc(it.id)})</label>`).join("")}</div></div>
      <div class="row">
        <button class="btn ghost" type="button" data-act="purge-all">${esc(t("catalog.purge.all"))}</button>
        <button class="btn ghost danger" type="button" data-act="purge-products">${esc(t("catalog.purge.selected"))}</button>
      </div>` : ""}
      <div class="purge-report"></div>
    </div>`,
  };
}

// purgeList renders one list of the plan, or nothing when it is empty.
function purgeList(title, ids) {
  if (!ids || !ids.length) return "";
  return `<p style="margin:8px 0 2px"><b>${esc(title)}</b></p>
    <ul style="margin:0">${ids.map((x) => `<li>${esc(x)}</li>`).join("")}</ul>`;
}

// purgePlanHTML renders what the server says a purge would remove, and the
// confirmation it needs.
export function purgePlanHTML(plan) {
  const what = plan.kind === "catalog" ? "catalogue" : "product";
  // Several products: what is asked for is what was found and what was not, and the
  // delete names all of it again, so a purge that stopped halfway repeats unchanged.
  const several = plan.kind === "products";
  const asked = several ? [...plan.products, ...(plan.missing || [])] : [];
  const counts = [];
  if (plan.instances) counts.push(`${plan.instances} running process instance(s) are cancelled`);
  if (plan.entitlements) counts.push(`${plan.entitlements} right(s) of ${plan.holders} person(s) leave the inventory`);
  return `<div style="margin-top:12px">
    ${plan.enabled ? "" : `<p><b>Deleting for good is switched off on this server.</b> It was
      started with <code>--catalogue-purge=false</code> (or <code>ATLAS_CATALOGUE_PURGE=false</code>),
      as a production installation should be.</p>`}
    <p style="margin:0 0 4px">${several ? esc(t("catalog.purge.wouldRemove", { n: asked.length }))
    : `Deleting ${esc(what)} <b>${esc(plan.id)}</b> would remove:`}</p>
    ${purgeList("Catalogue", plan.catalogs)}
    ${purgeList("Releases", plan.releases)}
    ${purgeList("Products", plan.products)}
    ${purgeList(t("catalog.purge.missing"), plan.missing)}
    ${purgeList("Orders", plan.orders)}
    ${purgeList("Orders that stay, with these lines withdrawn",
    (plan.keptOrders || []).map((k) => `${k.order}: ${k.products.join(", ")}`))}
    ${purgeList("Catalogues that stop offering",
    (plan.strippedFrom || []).map((s) => `${s.catalog}: ${s.products.join(", ")}`))}
    ${counts.length ? `<p style="margin:8px 0 0">${esc(counts.join("; "))}.</p>` : ""}
    ${purgeList("Processes that stay deployed", plan.processes)}
    ${(plan.warnings || []).length ? `<div class="card" style="margin-top:10px; border-color:var(--warn)">
      <b>${plan.enabled ? "Read this before you confirm" : "What deleting would mean"}</b>
      <ul style="margin:6px 0 0">${plan.warnings.map((w) => `<li>${esc(w)}</li>`).join("")}</ul></div>` : ""}
    ${plan.enabled ? `<label class="field" style="margin-top:12px">${several
    ? esc(t("catalog.purge.confirmCount", { n: plan.confirm })) : `Type <code>${esc(plan.confirm)}</code> to confirm`}
        <input name="purgeConfirm" autocomplete="off" spellcheck="false"></label>
      <div class="row"><button class="btn danger" type="button" data-act="purge-confirm"
        data-kind="${esc(plan.kind)}" data-id="${esc(plan.id)}" data-ids="${esc(asked.join(","))}"
        data-confirm="${esc(plan.confirm)}" disabled>${several ? esc(t("catalog.purge.deleteProducts", { n: asked.length }))
    : `Delete ${esc(what)} for good`}</button></div>` : ""}
  </div>`;
}

function wirePurge({ api, toast, view }, cat) {
  const card = view.querySelector(".cat-purge");
  if (!card) return;
  const report = card.querySelector(".purge-report");
  const enc = encodeURIComponent;
  const base = (kind, id) => kind === "catalog"
    ? `/api/v1/catalogs/${enc(id)}` : `/api/v1/catalog-products/${enc(id)}`;
  // Several products in one purge, one or many: ?ids=a,b.
  const several = (ids) => `/api/v1/catalog-products/deletion?ids=${ids.map(enc).join(",")}`;

  card.addEventListener("input", (e) => {
    if (e.target.name !== "purgeConfirm") return;
    const b = card.querySelector('[data-act="purge-confirm"]');
    if (b) b.disabled = e.target.value.trim() !== b.dataset.confirm;
  });
  card.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-act]");
    if (!b) return;
    const act = b.dataset.act;
    try {
      if (act === "purge-catalog") {
        report.innerHTML = purgePlanHTML(await api("GET", `${base("catalog", cat.id)}/deletion`));
        return;
      }
      if (act === "purge-all") {
        // Ticks every product, or clears them when every one is ticked already.
        const boxes = [...card.querySelectorAll('[name="purgeProduct"]')];
        const all = boxes.every((x) => x.checked);
        for (const x of boxes) x.checked = !all;
        return;
      }
      if (act === "purge-products") {
        const ids = [...card.querySelectorAll('[name="purgeProduct"]:checked')].map((x) => x.value);
        if (!ids.length) { toast(t("catalog.purge.none"), "err"); return; }
        report.innerHTML = purgePlanHTML(await api("GET", several(ids)));
        return;
      }
      if (act === "purge-confirm") {
        const { kind, id, confirm } = b.dataset;
        if (card.querySelector('[name="purgeConfirm"]').value.trim() !== confirm) return;
        b.disabled = true;
        if (kind === "products") {
          const ids = b.dataset.ids.split(",");
          await api("POST", `${several(ids)}&confirm=${enc(confirm)}`);
          toast(t("catalog.purge.done", { n: ids.length }));
          redraw();
          return;
        }
        await api("DELETE", `${base(kind, id)}?confirm=${enc(id)}`);
        toast(`${kind === "catalog" ? "Catalogue" : "Product"} ${id} deleted for good.`);
        if (kind === "catalog") location.hash = "#/catalog";
        else redraw();
      }
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

// ---------- Withdrawing several products at once ----------
//
// How products are taken off sale where the catalogue keeps its history
// (ADR-draft-withdraw-several-products): the products ticked in the table are set
// to withdrawn and taken out of every catalogue the person may change, with the
// relations that name them. Nothing is deleted and nothing is published. The
// button never acts on the first click: it asks the server what would change and
// shows it, and the withdrawal is a second button under that answer.

// withdrawPlanHTML renders what the server says a withdrawal would change.
export function withdrawPlanHTML(plan) {
  const offers = (list) => (list || []).map((o) => `${o.catalog}: ${o.products.join(", ")}`);
  return `<div class="card" style="margin-top:12px; max-width:62ch">
    ${purgeList(t("catalog.withdraw.products"), plan.products)}
    ${purgeList(t("catalog.withdraw.already"), plan.already)}
    ${purgeList(t("catalog.withdraw.removedFrom"), offers(plan.removedFrom))}
    ${purgeList(t("catalog.withdraw.leftIn"), offers(plan.leftIn))}
    ${(plan.warnings || []).length ? `<ul style="margin:8px 0 0">${plan.warnings
    .map((w) => `<li>${esc(w)}</li>`).join("")}</ul>` : ""}
    <div class="row" style="margin-top:10px">
      <button class="btn danger" type="button" data-act="withdraw-confirm"
        data-ids="${esc([...plan.products, ...plan.already].join(","))}">${esc(t("catalog.withdraw.confirm"))}</button>
      <button class="btn ghost" type="button" data-act="withdraw-cancel">${esc(t("catalog.withdraw.cancel"))}</button>
    </div>
  </div>`;
}

function wireWithdraw({ api, toast, view }) {
  const report = view.querySelector(".withdraw-report");
  if (!report) return;
  const enc = encodeURIComponent;
  const route = (ids) => `/api/v1/catalog-products/withdrawal?ids=${ids.map(enc).join(",")}`;
  view.addEventListener("click", async (e) => {
    const b = e.target.closest('button[data-act^="withdraw-"]');
    if (!b) return;
    try {
      if (b.dataset.act === "withdraw-ticked") {
        const ids = [...view.querySelectorAll(".export-pick:checked")].map((c) => c.value);
        if (!ids.length) { toast(t("catalog.withdraw.none"), "err"); return; }
        report.innerHTML = withdrawPlanHTML(await api("GET", route(ids)));
        return;
      }
      if (b.dataset.act === "withdraw-cancel") {
        report.innerHTML = "";
        return;
      }
      if (b.dataset.act === "withdraw-confirm") {
        b.disabled = true;
        const ids = b.dataset.ids.split(",").filter(Boolean);
        await api("POST", route(ids));
        toast(t("catalog.withdraw.done", { n: ids.length }));
        redraw();
      }
    } catch (err) {
      b.disabled = false;
      toast(err.message, "err");
    }
  }, { signal: viewListeners.signal });
}

// ---------- Moving a catalogue between installations ----------
//
// A catalogue leaves as the document the import takes (ADR-0451),
// so the file a person downloads here is the file they review and import on the
// other installation — not a second format to keep level with the first. Two shapes:
// the whole catalogue, imported as it is, and a choice of products, imported into
// whichever catalogue the person is looking at there.
//
// The processes are a choice and not a default. A product binds a process by id,
// and on another installation that id may already name the right process, a
// different one, or nothing; only the person moving the catalogue knows which, and
// carrying them deploys them there, which needs the modeler role as well.

// transferCard is the export and import panel of one catalogue.
function transferCard(cat) {
  return {
    about: `<p>Export this catalogue, or the products ticked in section <i>Products</i>, as a
      file another installation imports — the catalogue's backup.</p>
      <p>A theme, the logo and pictures stay here.</p>
      <p>Importing products here offers every one of them in this catalogue; one this
      server does not have yet is maintained here.</p>`,
    body: `<div class="card cat-transfer" style="max-width:62ch">
      <label class="field inline"><input type="checkbox" name="withProcesses">
        Include the processes the products are bound to</label>
      <div class="row">
        <button class="btn" type="button" data-act="export-catalog">Export catalogue</button>
        <button class="btn neutral" type="button" data-act="export-products">Export ticked products</button>
      </div>
      <label class="field" style="margin-top:12px">Import products into ${esc(cat.id)}
        <input type="file" name="productsFile" accept="application/json,.json"></label>
      <div class="row"><button class="btn neutral" type="button" data-act="import-products">Import</button></div>
      <div class="transfer-report"></div>
    </div>`,
  };
}

// importCard is the list page's panel for importing a whole catalogue document.
// Like every section below the list, it folds under its heading (fold-topic, fold.js).
function importCard() {
  return `<section class="fold-topic" data-fold="import" style="margin-top:26px">
    <h2 style="margin:0 0 10px">Import a catalogue</h2>
    <p class="muted" style="max-width:62ch">A file exported from a catalogue, here or on
      another installation. Nothing is written unless all of it can be: every problem is
      listed at once. Importing the same file again updates what it created.</p>
    <div class="card cat-import" style="max-width:62ch">
      <label class="field">Catalogue file<input type="file" name="catalogFile" accept="application/json,.json"></label>
      <label class="field inline"><input type="checkbox" name="publish"> Publish every catalogue once it is imported</label>
      <div class="row"><button class="btn" type="button" data-act="import-catalog">Import</button></div>
      <div class="import-report"></div>
    </div></section>`;
}

// downloadJSON hands the browser a document to save.
function downloadJSON(name, doc) {
  const blob = new Blob([JSON.stringify(doc, null, 2) + "\n"], { type: "application/json" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 0);
}

// readDocument reads a chosen file as a catalogue document, or says why it is not one.
async function readDocument(input) {
  const file = input && input.files && input.files[0];
  if (!file) throw new Error("Choose a file first.");
  try {
    return JSON.parse(await file.text());
  } catch (e) {
    throw new Error(`${file.name} is not a catalogue document: ${e.message}`);
  }
}

// importRefusal renders a refused import. It lists every problem with what it is
// about, because that list is the work, and names the processes the import deployed
// before it was refused, because those stay deployed.
//
// A failure whose answer is not this server's — a page a proxy in front wrote, or
// nothing — is not a refusal of the document at all, and says so: its text is in
// err.message (failureMessage, apifailure.js), and the line under it tells the
// reader the file is not what to look at.
function importRefusal(err) {
  const foreign = !!err.status && isForeignAnswer(err.body);
  const body = (!foreign && err.body) || {};
  const problems = body.problems || [];
  const deployed = body.deployed || [];
  return `<div class="card" style="margin-top:12px; border-color:var(--danger)">
    <b>Not imported.</b>
    ${deployed.length ? `<p style="margin:6px 0 0">These processes were deployed before the import
      was refused, and stay deployed: ${esc(deployed.join(", "))}</p>`
    : `<p class="muted" style="margin:6px 0 0">Nothing was written.</p>`}
    ${problems.length ? `<ul style="margin:6px 0 0">${problems.map((p) =>
    `<li><b>${esc(p.subject)}</b> — ${esc(p.problem)}</li>`).join("")}</ul>`
    : `<pre style="white-space:pre-wrap; margin:8px 0 0">${esc(err.message || `HTTP ${err.status || "?"}`)}</pre>`}
    ${foreign ? `<p class="muted import-foreign" style="margin:6px 0 0">This answer is not in this server's
      own format. Something between the browser and the server — a proxy, a gateway or a
      firewall — may have answered in its place, so the file itself was probably never read.</p>` : ""}
  </div>`;
}

// importSummary says in one line what an import that went through did. The page is
// drawn again from what was written, so the line is what survives the redraw.
function importSummary(res) {
  const n = (list) => (list || []).length;
  const parts = [`${n(res.created)} created`, `${n(res.updated)} updated`];
  const kept = (res.artifacts || []).filter((a) => a.outcome === "kept").length;
  if (kept) parts.push(`${kept} kept as they were`);
  if (n(res.deployed)) parts.push(`${n(res.deployed)} processes deployed`);
  if (n(res.unchanged)) parts.push(`${n(res.unchanged)} processes unchanged`);
  if (n(res.releases)) parts.push(`${n(res.releases)} published`);
  return `Imported: ${parts.join(", ")}`;
}

// redraw renders the current page again from the server.
function redraw() {
  const h = location.hash; location.hash = "#/catalog"; location.hash = h;
}

// missingNote says which bound processes an export could not carry.
function missingNote(doc, toast) {
  const missing = doc.missingProcesses || [];
  if (missing.length) {
    toast(`Not deployed here, so not in the file: ${missing.join(", ")}`, "err");
  }
}

function wireTransfer({ api, toast, view }, cat) {
  const card = view.querySelector(".cat-transfer");
  if (!card) return;
  const report = card.querySelector(".transfer-report");
  const withProcesses = () => card.querySelector('[name="withProcesses"]').checked;
  const enc = encodeURIComponent;

  // exportProducts downloads the products named as one document — the ticked ones,
  // or the one row whose export was pressed. Both take the same route and the same
  // choice about processes, so a single product's file is the file the ticks make
  // for it.
  const exportProducts = async (ids) => {
    const doc = await api("GET", `/api/v1/catalog-products/document?ids=${ids.map(enc).join(",")}${
      withProcesses() ? "&processes=true" : ""}`);
    downloadJSON(ids.length === 1 ? `product-${ids[0]}.json` : `products-${cat.id}.json`, doc);
    missingNote(doc, toast);
  };

  // A row's export is one product without ticking it and scrolling down to this
  // panel. It listens on the product table, not the panel, because that is where the
  // button is; the catalogue editor's own click handler knows no such act and lets
  // it pass.
  const table = view.querySelector(".product-list");
  if (table) {
    table.addEventListener("click", async (e) => {
      const b = e.target.closest('button[data-act="export-product"]');
      if (!b) return;
      try {
        await exportProducts([b.dataset.id]);
      } catch (err) {
        toast(err.message, "err");
      }
    });
  }

  card.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-act]");
    if (!b) return;
    const act = b.dataset.act;
    report.innerHTML = "";
    try {
      if (act === "export-catalog") {
        const doc = await api("GET", `/api/v1/catalogs/${enc(cat.id)}/document${withProcesses() ? "?processes=true" : ""}`);
        downloadJSON(`catalogue-${cat.id}.json`, doc);
        missingNote(doc, toast);
        return;
      }
      if (act === "export-products") {
        const ids = [...view.querySelectorAll(".export-pick:checked")].map((c) => c.value);
        if (!ids.length) { toast("Tick the products to export in the table above.", "err"); return; }
        await exportProducts(ids);
        return;
      }
      if (act === "import-products") {
        const doc = await readDocument(card.querySelector('[name="productsFile"]'));
        let res;
        try {
          res = await importAsking((query) => api("POST",
            `/api/v1/catalogs/import?into=${enc(cat.id)}${query ? "&" + query : ""}`, doc),
          { title: "Import products" });
        } catch (err) {
          report.innerHTML = importRefusal(err);
          return;
        }
        if (!res) return;
        toast(importSummary(res));
        redraw();
      }
    } catch (err) {
      toast(err.message, "err");
    }
  });
}

function wireImport({ api, toast, view }) {
  const card = view.querySelector(".cat-import");
  if (!card) return;
  const report = card.querySelector(".import-report");
  card.addEventListener("click", async (e) => {
    const b = e.target.closest('button[data-act="import-catalog"]');
    if (!b) return;
    report.innerHTML = "";
    let doc;
    try {
      doc = await readDocument(card.querySelector('[name="catalogFile"]'));
    } catch (err) {
      toast(err.message, "err");
      return;
    }
    if (card.querySelector('[name="publish"]').checked) doc.publish = true;
    let res;
    try {
      res = await importAsking((query) => api("POST", `/api/v1/catalogs/import${query ? "?" + query : ""}`, doc),
        { title: "Import a shop" });
    } catch (err) {
      report.innerHTML = importRefusal(err);
      return;
    }
    if (!res) return;
    toast(importSummary(res));
    redraw();
  });
}

// ---------- What publishing would change ----------
//
// The shop serves a release — a frozen copy — and every screen above serves the
// live catalogue. Both are right, and between one publish and the next they say
// different things with nothing on either saying so.
//
// One direction of that is invisible rather than merely unstated. Take a product
// out of a catalogue and it leaves this screen at once; the shop goes on
// offering it from the release. It is then absent from every screen its
// maintainer has and present on the one they do not, so the case most worth
// knowing about is the only one nothing could show. The release table underneath
// listed dates and left the reader to work out whether today's catalogue is one
// of them, which is not a question a date answers.
//
// The quiet case is drawn too, and for the same reason: "the shop is offering
// this exactly as it stands" is an answer somebody needs, and a panel that speaks
// up only when something is wrong cannot be told apart from one that failed to
// check.

// unpublishedCard states the difference between the newest release and the
// catalogue above it. langs picks the language a name is read in, the same way the
// product table picks it.
function unpublishedCard(diff, langs) {
  // Not known — an older server, or a read that failed. Nothing is drawn: silence
  // reads as "no answer here", where either sentence below would be a claim about
  // the shop that this page cannot support.
  if (!diff) return "";
  // Never published is already said under the release table, and in that state
  // every offered product counts as added — a list nobody needs to read to learn
  // that the shop shows this catalogue to nobody at all.
  if (!diff.released) return "";

  const against = `<span class="muted">against ${esc(diff.releaseId)}, published
    ${esc(fmtTime(diff.releasedAt))}</span>`;
  const added = diff.added || [], removed = diff.removed || [], changed = diff.changed || [];
  if (!added.length && !removed.length && !changed.length) {
    return `<div class="card portal-current" style="margin:12px 0">
      <div class="row"><span class="pill ok">Nothing to publish</span>
      The shop is offering this catalogue exactly as it stands.</div>
      <p class="muted" style="margin:6px 0 0">${against}</p></div>`;
  }

  // The state is worth saying on a product about to be added, and only there: a
  // draft or withdrawn product is offered but not orderable, so publishing it
  // changes the catalogue and changes nothing for the person ordering. Said here,
  // that is one sentence; found afterwards, it is a republish.
  const names = (list, withState) => `<ul style="margin:0; padding-left:18px">${list
    .map((x) => `<li>${esc(textOf(x.texts, langs, x.id))}
      <span class="muted">${esc(x.id)}</span>${withState && x.state && x.state !== "active"
    ? ` <span class="pill warn">${esc((STATES.find((st) => st.id === x.state) || {}).name || x.state)}</span>`
    : ""}</li>`).join("")}</ul>`;

  const block = (list, kind, title, note, withState) => list.length
    ? `<div class="portal-${kind}" style="margin:12px 0 0"><b>${title} (${list.length})</b>
        <p class="muted" style="margin:2px 0 6px; max-width:62ch">${note}</p>
        ${names(list, withState)}</div>`
    : "";

  // Removed first, because it is the one the reader cannot find anywhere else.
  return `<div class="card portal-behind" style="margin:12px 0; border-color:#b26b00">
    <div class="row"><span class="pill warn">Unpublished changes</span>${against}</div>
    ${block(removed, "removed", "Still offered in the shop", `Not in this catalogue any more.
      The release goes on offering them, and this is the only screen that says so —
      publishing is what takes them away from the people ordering.`, false)}
    ${block(added, "added", "Not in the shop yet", `Offered here and absent from the release.
      Publishing puts them in front of the people ordering; one that is still in draft
      or withdrawn stops the publish until it is active or no longer offered.`, true)}
    ${block(changed, "changed", "Edited since the release", `Offered in both. The shop is showing
      the name, description, price or state the product had when it was published.`, false)}
  </div>`;
}

// referenceShare counts the references among the products a catalogue offers and
// defines (ADR-0569). Offered ids no product answers to are left out of both counts:
// they are neither a reference nor anything else, and the row says so already.
export function referenceShare(offered, byID) {
  const defined = (offered || []).filter((iid) => (byID || {})[iid]);
  const refs = defined.filter((iid) => byID[iid].kind === "reference").length;
  const of = defined.length;
  return { refs, of, percent: of ? Math.round((refs / of) * 100) : 0 };
}

// referenceShareText says the share in words, for the section's one-line summary.
export function referenceShareText(share) {
  const what = share.refs === 1 ? "1 reference" : `${share.refs} references`;
  return `${what} to other portals (${share.percent} %)`;
}

// referenceHost is the host a reference leads to, as the shop shows it, or "" where
// its address is not one the shop would open.
function referenceHost(it) {
  try {
    const u = new URL(((it || {}).reference || {}).url || "");
    return u.protocol === "https:" ? u.hostname : "";
  } catch {
    return "";
  }
}

function productRow(it, iid, langs, canAssemble) {
  if (!it) {
    return `<tr><td></td><td>${esc(iid)}</td><td colspan="3" class="muted">offered but not defined —
      publishing will refuse this</td>
      <td class="row-actions"><button class="btn ghost danger" data-act="drop" data-id="${esc(iid)}">remove</button></td></tr>`;
  }
  const ap = it.approval || {};
  const kind = APPROVAL_KINDS.find((k) => k.id === ap.kind) || APPROVAL_KINDS[0];
  const ref = it.kind === "reference";
  return `<tr${ref ? ' class="reference-row"' : ""}>
    <td><input type="checkbox" class="export-pick" value="${esc(it.id)}"
      aria-label="Export ${esc(textOf(it.texts, langs, it.id))}"></td>
    <td>${esc(textOf(it.texts, langs, it.id))}${it.contentSource
    ? ` <span class="pill" title="${esc(t("content.pillTitle"))}">${esc(t("content.pill"))}</span>` : ""}${ref
    ? ' <span class="pill" title="Obtained in another portal and never ordered here (ADR-0569)">Reference</span>' : ""}<div class="muted">${esc(it.id)}</div></td>
    <td>${esc((STATES.find((s) => s.id === it.state) || {}).name || it.state || "—")}</td>
    <td>${esc(kind.name)}${ap.ref ? ` <span class="muted">(${esc(ap.ref)})</span>` : ""}</td>
    <td>${ref ? `<span class="muted">leads to</span> ${esc(referenceHost(it) || "—")}`
    : esc(it.lifecycleProcess || it.provisionProcess || "—")}</td>
    <td class="row-actions"><button class="btn ghost" data-act="edit" data-id="${esc(it.id)}">edit</button>
      <button class="btn ghost" data-act="export-product" data-id="${esc(it.id)}"
        title="Download this product as a file another installation imports">export</button>
      ${canAssemble && !(it && it.kind === "reference")
    ? `<button class="btn ghost" data-act="assemble" data-id="${esc(it.id)}">assemble</button>` : ""}
      <button class="btn ghost danger" data-act="drop" data-id="${esc(it.id)}">remove</button></td>
  </tr>`;
}

// ---------- The construction kit ----------
//
// A catalogue is built out of services that each provision themselves; what a
// *product* adds is an arrangement — which of those services come with it, and
// which are offered beside it. Said as edges, that arrangement is a set of triples
// spread across a table sorted by relationship, and assembling one product means
// finding its rows among everybody else's and adding them one at a time.
//
// The kit asks the arrangement as the question somebody actually has, once per
// service and all at once: not part of it, included, or optional. The three answers
// are exhaustive and mutually exclusive, which is what makes them radios — and one
// save writes the whole arrangement, because "included" and "not part of it" are
// the same control and a screen that could only add would be the edge table again.
//
// It is deliberately structure only. Precedence is a statement about two products
// and belongs to neither of them, so it stays where a pairwise form can ask it.

// assembleKit draws the arrangement of one product as it stands.
function assembleKit(pid, offered, byID, langs, edges) {
  const name = (i) => textOf((byID[i] || {}).texts, langs, i);
  // A thing cannot be part of itself, so it is not among its own parts. The row
  // would be refused on save anyway; offering it and then refusing it is a worse
  // screen than never offering it.
  const standing = (other) => {
    const e = (edges || []).find((x) =>
      x.from === pid && x.to === other && STRUCTURE_IDS.includes(x.kind));
    return e ? e.kind : "none";
  };
  // Nor is a reference (ADR-0569): it is obtained in another portal and is part of
  // nothing. One already recorded as a part is still listed, so it can be taken out.
  const isRef = (i) => ((byID[i] || {}).kind) === "reference";
  const parts = offered.filter((i) => i !== pid && (!isRef(i) || standing(i) !== "none"));
  // A cell carries the control and not the word above it. The column says which
  // answer it is, once, and repeating that in every cell cost the table about 180px
  // of width — which is the difference between a kit that fits beside the product
  // list and one that scrolls sideways in it. The name a cell loses on screen it
  // keeps for a reader who cannot see the column: aria-label names the product and
  // the answer together, so a radio is never announced as a bare choice, and the
  // title still explains what the answer means on hover.
  const rows = parts.map((other) => {
    const now = standing(other);
    return `<tr><td>${esc(name(other))}<div class="muted">${esc(other)}</div></td>
      ${STRUCTURE_CHOICES.map((c) => `<td><label class="field inline" title="${esc(c.what)}">
        <input type="radio" name="part-${esc(other)}" value="${esc(c.id)}"${
  c.id === now ? " checked" : ""} aria-label="${esc(name(other))}: ${esc(c.name)}"></label></td>`).join("")}</tr>`;
  }).join("");
  // No margin spelled here: the card is read in two places — in a row under its
  // product, and under the list's buttons — and only the stylesheet knows which; an
  // inline style would win over both.
  return `<form class="assemble card" data-product="${esc(pid)}">
    <h4 style="margin:0 0 4px">What ${esc(name(pid))} is made of</h4>
    <p class="muted" style="max-width:62ch; margin:0 0 10px">Every other product this catalogue
      offers, and where each one stands with respect to this one. <b>Included</b> is ordered
      with it and cannot be deselected; <b>optional</b> is offered beside it and ordered only
      if it is ticked. Saving writes the whole arrangement at once.</p>
    <table class="table">
      <thead><tr><th>Product</th>${STRUCTURE_CHOICES.map((c) =>
    `<th title="${esc(c.what)}">${esc(c.name)}</th>`).join("")}</tr></thead>
      <tbody>${rows}</tbody></table>
    <div class="row" style="margin-top:10px">
      <button class="btn" type="button" data-act="assemble-save">Save the arrangement</button>
      <button class="btn neutral" type="button" data-act="assemble-cancel">Cancel</button>
    </div>
  </form>`;
}

// referenceEdgeRefusal says why an edge may not be recorded because one of its ends
// is a reference (ADR-0569 § 2), or returns "" when neither is. The reason is the
// one publishing gives; saying it here is saying it while the person still knows
// which choice they just made, instead of in a list of problems at publish.
export function referenceEdgeRefusal(edge, byID, nameOf) {
  const name = nameOf || ((i) => i);
  const isRef = (i) => ((byID || {})[i] || {}).kind === "reference";
  const ref = isRef(edge.from) ? edge.from : (isRef(edge.to) ? edge.to : "");
  if (!ref) return "";
  const other = ref === edge.from ? edge.to : edge.from;
  const kind = (EDGE_KINDS.find((k) => k.id === edge.kind) || {}).name || edge.kind;
  return `${name(ref)} is a reference to another portal and cannot be joined to ${name(other)} ` +
    `(${kind}): a reference stands alone, because it is never ordered, provisioned or held. ` +
    "Nothing was saved.";
}

// contains reports whether `whole` already carries `part`, directly or through
// another product, following structure edges only.
//
// It is the question a loop is made of: putting B inside A is a cycle exactly when
// B already contains A. Publishing proves the same thing over the whole graph and
// refuses — but three screens and one publish later, about a catalogue somebody has
// since added to, which is why the kit asks it at the moment the choice is made.
function contains(edges, whole, part) {
  const seen = new Set();
  const walk = (at) => {
    if (at === part) return true;
    if (seen.has(at)) return false;
    seen.add(at);
    return (edges || []).some((e) =>
      e.from === at && STRUCTURE_IDS.includes(e.kind) && walk(e.to));
  };
  return walk(whole);
}

// pairKey names an unordered pair, so the two directions of one symmetric fact
// answer to the same key.
const pairKey = (a, b) => [a, b].sort().join("\u0000");

function edgeTable(edges, byID, langs) {
  const name = (id) => esc(textOf((byID[id] || {}).texts, langs, id));
  const row = (e, act, data) => {
    const k = EDGE_KINDS.find((x) => x.id === e.kind);
    return `<tr><td>${name(e.from)}</td>
      <td class="muted">${esc(k ? k.name : e.kind)}</td>
      <td>${name(e.to)}</td>
      <td class="row-actions"><button class="btn ghost danger" data-act="${act}" ${data}>remove</button></td></tr>`;
  };
  const rows = (kind) => edges.filter((e) => e.kind === kind)
    .map((e) => row(e, "unedge",
      `data-edge="${esc(e.from)}|${esc(e.kind)}|${esc(e.to)}"`)).join("");

  // An incompatibility is the only symmetric kind: "A must not be held with B" is
  // exactly "B must not be held with A", and publishing writes both directions into
  // the release whichever way round it was authored. So one fact is drawn as one
  // row even where both directions were stored, and removing it removes both —
  // taking away one direction would leave the other, and the row nobody could
  // account for would come straight back.
  const seen = new Set();
  const incompatibility = edges.filter((e) => e.kind === "excludes").filter((e) => {
    const key = pairKey(e.from, e.to);
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  }).map((e) => row(e, "unexclude",
    `data-pair="${esc(e.from)}|${esc(e.to)}"`)).join("");

  const structure = rows("composition") + rows("aggregation");
  const precedence = rows("requires");
  return `
    <h4 style="margin:14px 0 4px">Structure</h4>
    ${structure ? `<table class="table"><tbody>${structure}</tbody></table>`
    : `<p class="muted">Nothing contains anything else.</p>`}
    <h4 style="margin:14px 0 4px">Precedence</h4>
    ${precedence ? `<table class="table"><tbody>${precedence}</tbody></table>`
    : `<p class="muted">Nothing has to exist before anything else.</p>`}
    <h4 style="margin:14px 0 4px">Incompatibility</h4>
    ${incompatibility ? `<table class="table"><tbody>${incompatibility}</tbody></table>`
    : `<p class="muted">Nothing is incompatible with anything else.</p>`}`;
}

function edgeForm(offered, byID, langs) {
  const opts = offered.map((i) =>
    `<option value="${esc(i)}">${esc(textOf((byID[i] || {}).texts, langs, i))}</option>`).join("");
  // No width and no margin here: like every form on this page that is read both beside
  // its list and stacked under it, only the stylesheet knows which layout is in force.
  return `<form class="edge-new card">
    <h4 style="margin:0 0 10px">Relate two products</h4>
    <label class="field">From<select name="from">${opts}</select></label>
    <label class="field">Relationship<select name="kind">
      ${PAIRWISE_KINDS.map((k) => `<option value="${k.id}" title="${esc(k.what)}">${esc(k.name)} — ${esc(k.what)}</option>`).join("")}
    </select></label>
    <label class="field">To<select name="to">${opts}</select></label>
    <button class="btn" type="submit">Add</button>
  </form>`;
}

// mayShare mirrors the server's rule rather than guessing at it: sharing is the
// owner's, an editor may change the catalogue and not who else can (ADR-0071).
// --- How a catalogue looks ---------------------------------------------------
//
// A catalogue's appearance is per catalogue and has been since it was built: the
// shop and the approval page paint themselves from it, and the API has carried
// it all along. No screen offered it. So the one thing that makes a catalogue
// somebody *else's* — their colour, their typeface, their mark at the top — was
// reachable only by whoever was willing to write JSON by hand, which is the exact
// state this page exists to end.
//
// Administration and not catalogue maintenance, like the server has it: an editor
// may change what a catalogue offers and may not change whose it looks like. The
// form is drawn for an administrator only, because offering a form that always
// ends in 403 is its own kind of lie.

// TYPEFACES are the stacks the binary ships, spelled as the server spells them
// (api/catalog/theme.go). A list and not a URL: a web font would reach a third
// party on every shop page load, carrying the visitor's address there.
const TYPEFACES = [
  { id: "system", name: "System", what: "whatever the reader's device uses" },
  { id: "humanist", name: "Humanist", what: "Segoe UI, Candara, Optima" },
  { id: "serif", name: "Serif", what: "Georgia, Cambria, Times" },
  { id: "mono", name: "Monospace", what: "SF Mono, Cascadia, Menlo" },
];

// mayTheme mirrors the server's gate, which is stricter than the one on the rest
// of this page: an editor may change what the catalogue offers, and only an
// administrator may change what it looks like.
function mayTheme(me, enforced) {
  if (!enforced) return true;
  return !!me && (me.roles || []).includes("admin");
}

// iconMarkup writes a product icon into the form's template from the shop's own
// outline data, each outline escaped as an attribute value.
function iconMarkup(name) {
  const paths = PRODUCT_ICONS[name] || PRODUCT_ICONS.package;
  return `<svg viewBox="0 0 24 24" width="28" height="28" fill="none" stroke="currentColor"
    stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${
  paths.map((d) => `<path d="${esc(d)}"></path>`).join("")}</svg>`;
}

function appearanceCard(cat, me, enforced) {
  const theme = cat.theme || {};
  const accent = theme.accent || "";
  const logoURL = `/api/v1/catalogs/${encodeURIComponent(cat.id)}/logo`;
  const shopLogoURL = `/api/v1/catalogs/${encodeURIComponent(cat.id)}/shop-logo`;
  const titles = theme.shopTitle || {};
  const titled = Object.values(titles).some((v) => v && v.trim());
  // One box per language the catalogue is kept in, and one for any language a
  // title was stored in that the catalogue has since dropped — otherwise that
  // title could be neither seen nor taken away here.
  const titleLangs = [...new Set([...(cat.languages || []), ...Object.keys(titles)])];
  if (!titleLangs.length) titleLangs.push("de");
  const summary = accent || theme.typeface || theme.layout || titled
    ? [accent, theme.typeface, theme.layout, titled ? "own shop title" : ""].filter(Boolean).join(", ")
    : "the instance's";

  if (!mayTheme(me, enforced)) {
    return {
      summary,
      about: `<p>${accent || theme.typeface
    ? `Its own appearance: ${esc(accent || "the instance colour")}, ${
      esc(theme.typeface || "the instance typeface")}.`
    : "The instance's own appearance."}</p><p>Changing it is an administrator's.</p>`,
      body: "",
    };
  }

  return {
    summary,
    about: `<p>The shop and the approval page paint themselves from this, so a customer sees
      their own brand rather than yours. Leave both empty and the catalogue wears the
      instance's appearance.</p>
      <p>Setting it is an administrator's; an editor may change what the catalogue offers
      and not whose it looks like.</p>
      <p>The brand mark is shown at the top of the shop for whoever reaches this
      catalogue. Without one it falls back to the instance's. PNG or SVG.</p>`,
    body: `<div class="card">
      <form class="cat-theme">
        <label class="field">Accent colour
          <span class="row" style="gap:8px; align-items:center">
            <input type="color" name="accentpick" value="${esc(accent || "#0b5cff")}"
              aria-label="Pick the accent colour" style="width:44px; padding:2px">
            <input name="accent" value="${esc(accent)}" autocomplete="off" spellcheck="false"
              placeholder="#rrggbb — empty wears the instance colour" style="flex:1">
          </span></label>
        <label class="field">Typeface<select name="typeface">
          <option value=""${theme.typeface ? "" : " selected"}>The instance's</option>
          ${TYPEFACES.map((f) => `<option value="${esc(f.id)}"${
    theme.typeface === f.id ? " selected" : ""}>${esc(f.name)} — ${esc(f.what)}</option>`).join("")}
        </select></label>
        <label class="field">Shop layout<select name="layout">
          <option value=""${theme.layout ? "" : " selected"}>Cascade &mdash; headings, then groups, then products</option>
          <option value="tiles"${theme.layout === "tiles" ? " selected" : ""}>Tiles &mdash; one row of tiles per catalogue, with icons and search</option>
        </select></label>
        <fieldset class="field" style="border:0; padding:0; margin:0">
          <legend>Shop title</legend>
          ${titleLangs.map((l) => `<label class="row" style="gap:8px; align-items:center; margin:0 0 6px">
            <span class="muted" style="min-width:3em">${esc(l.toUpperCase())}</span>
            <input name="shoptitle-${esc(l)}" data-lang="${esc(l)}" value="${esc(titles[l] || "")}"
              maxlength="120" autocomplete="off" style="flex:1"
              placeholder="Empty: this catalogue's name, or &laquo;Shop&raquo; beside other catalogues">
          </label>`).join("")}
          <span class="muted" style="display:block; margin:4px 0 0">The heading beside the brand
            mark. Where a person reaches several catalogues, the shop shows the title of the
            highest-ranked one.</span>
        </fieldset>
        <div class="row">
          <button class="btn" type="submit">Save appearance</button>
          ${accent || theme.typeface || theme.layout || titled
    ? `<button class="btn neutral" type="button" data-act="theme-clear">Wear the instance's</button>` : ""}
        </div>
      </form>
    </div>

    <div class="card" style="margin:18px 0 0; max-width:640px">
      <h4 style="margin:0 0 10px">Brand mark</h4>
      <p><img class="cat-logo" src="${esc(logoURL)}" alt=""
        style="max-height:64px; max-width:240px" hidden></p>
      <p class="muted cat-logo-none" hidden>No mark of its own.</p>
      <div class="row">
        <input type="file" class="logo-file" accept="image/png,image/svg+xml"
          aria-label="Choose a brand mark">
        <button class="btn neutral" type="button" data-act="logo-upload">Upload</button>
        <button class="btn ghost danger" type="button" data-act="logo-remove">Remove</button>
      </div>
    </div>

    <div class="card" style="margin:18px 0 0; max-width:640px">
      <h4 style="margin:0 0 10px">Shop logo</h4>
      <p class="muted" style="margin:0 0 8px">Shown beside the shop title in the shop's
        header. Where a person reaches several catalogues, the shop shows the logo of the
        highest-ranked one. Without one, the shop shows the brand mark above, then the
        instance's.</p>
      <p><img class="cat-shoplogo" src="${esc(shopLogoURL)}" alt=""
        style="max-height:64px; max-width:240px" hidden></p>
      <p class="muted cat-shoplogo-none" hidden>No shop logo; the brand mark stands in.</p>
      <div class="row">
        <input type="file" class="shoplogo-file" accept="image/png,image/svg+xml"
          aria-label="Choose a shop logo">
        <button class="btn neutral" type="button" data-act="shoplogo-upload">Upload</button>
        <button class="btn ghost danger" type="button" data-act="shoplogo-remove">Remove</button>
      </div>
    </div>`,
  };
}

// With enforcement off there is nobody to be, so everybody is.
//
// It decides what to *offer*, never what is allowed — the server refuses either
// way. Showing a form that always ends in 403 is its own kind of lie.
function mayShare(cat, me, enforced) {
  if (!enforced) return true;
  if (!me) return false;
  if ((me.roles || []).includes("admin")) return true;
  return !!cat.ownerId && cat.ownerId === me.id;
}

const MEMBER_ROLES = [
  { id: "viewer", name: "Viewer", what: "may read it, and may include its products in another catalogue" },
  { id: "editor", name: "Editor", what: "may change it and publish it — but not change this list" },
];

function sharingCard(cat, me, enforced, dir) {
  const can = mayShare(cat, me, enforced);
  const members = cat.members || [];
  const rows = members.map((m) => {
    const r = MEMBER_ROLES.find((x) => x.id === m.role);
    const ref = m.ref || {};
    return `<tr><td>${esc(ref.type === "group" ? "Group" : "User")}</td>
      <td>${esc(nameOfPrincipal(dir, ref.id || ""))}
        <div class="muted"><code>${esc(ref.id || "")}</code></div></td>
      <td>${esc(r ? r.name : m.role)}</td>
      <td class="row-actions">${can ? `<button class="btn ghost danger" data-act="unshare"
        data-ref="${esc(ref.type || "user")}|${esc(ref.id || "")}">remove</button>` : ""}</td></tr>`;
  }).join("");

  return {
    summary: `${members.length ? `${members.length} besides the owner` : "the owner only"}`,
    about: `<p>The role says somebody may maintain catalogues at all; this says which ones.</p>
      <p>Sharing is the owner's: an editor may change this catalogue and publish it, and
      may not change this list.</p>
      <p>Owner: ${cat.ownerId
    ? `${esc(nameOfPrincipal(dir, cat.ownerId))} <code>${esc(cat.ownerId)}</code>`
    : "<code>—</code>"}${
      cat.ownerId ? "" : " <span>(created before ownership, or with authentication off)</span>"}</p>`,
    body: `<div class="cat-cols">
      <div class="cat-main">${members.length ? `<table class="table">
        <thead><tr><th>Kind</th><th>Id</th><th>May</th><th></th></tr></thead>
        <tbody>${rows}</tbody></table>`
    : `<p class="muted">Nobody else. Only the owner and administrators maintain it.</p>`}
      </div>
      ${can ? `<aside class="cat-side"><form class="share-new card">
      <h4 style="margin:0 0 10px">Let somebody else maintain it</h4>
      ${shareWhoField(dir, cat)}
      <label class="field">May<select name="role">
        ${MEMBER_ROLES.map((r) => `<option value="${r.id}">${esc(r.name)} — ${esc(r.what)}</option>`).join("")}
      </select></label>
      <button class="btn" type="submit">Add</button>
    </form></aside>`
    : `<p class="muted">You maintain this catalogue but do not own it, so who else may is
      the owner's to change.</p>`}
    </div>`,
  };
}

// productForm renders the editor for one product, or for a new one.
//
// It is read in two passes, because it answers two questions to two different
// readers, and used to interleave them. A product manager writing a laptop into
// the catalogue asks "what will people see?" — a name, a heading, a price. Only
// then does anybody ask "and what happens when somebody orders it?" — who
// approves, which process runs, what the target systems call it. The old form
// alternated between the two four times down a single column, so answering either
// question meant reading past the other.
//
// Two columns, over the grid the console already has (.grid2's breakpoint, reused
// rather than re-chosen). Short fields pair up; anything carrying an explanation
// keeps the full width, because prose in a half column is a column of syllables.
//
// The palette is the console's own tokens throughout. Nothing here introduces a
// colour: the sections are separated by --border, their hints are --muted, and a
// theme change reaches this form because it never spelled a colour out.
// savePicture puts a chosen picture on the product, or takes the existing one
// away. Does nothing when the form says nothing about it, which is the ordinary
// save.
//
// A failure here is reported and not raised: the product is saved by the time this
// runs, and a page that reported "not saved" because an image did not upload would
// send somebody looking for a change that is in fact stored.
async function savePicture({ api, apiBytes, toast }, pid, f) {
  const file = f.get("picture");
  const path = `/api/v1/catalog-products/${encodeURIComponent(pid)}/picture`;
  try {
    if (file && file.size > 0) {
      // Scaled down first, so a photograph straight off a camera is taken rather
      // than refused for its size; an SVG goes as it is (picturescale.js).
      await uploadPicture(file, (picture) => apiBytes("PUT", path, picture), PRODUCT);
      return;
    }
    if (f.get("dropPicture")) await api("DELETE", path);
  } catch (err) {
    toast(`The product was saved, but its picture was not: ${err.message}`, "err");
  }
}

// fillBoundFields puts a bound product's source-supplied description and keywords
// into the read-only places productForm drew for them. As text, never as markup:
// they are a wiki page's words.
function fillBoundFields(editor, it) {
  if (!it || !it.contentSource) return;
  for (const pre of editor.querySelectorAll("[data-bound-desc]")) {
    pre.textContent = ((it.descriptions || {})[pre.dataset.boundDesc]) || "—";
  }
  const kw = editor.querySelector("[data-bound-keywords]");
  if (kw) kw.textContent = (it.keywords || []).join(", ") || "—";
}

// partOfNote says which products in THIS catalogue carry this one, because that is
// what decides whether the two headings below are read at all.
//
// The shop's cascade reads Kategorie › Produktgruppe › Produkt › Services. The
// two upper columns are collected from the products nothing contains and the two
// lower ones from the containment graph, so a product that is a part is reached
// through the product carrying it and its own heading is never read. The form
// offers both fields on every product regardless, and its hint claimed the heading
// was where the product sits — so a maintainer could fill in a column that had
// already stopped reading the field.
//
// **It is a note and not a hidden field.** Containment belongs to a catalogue and
// not to the product: an item is referenced by several catalogues, each with its
// own edges, so the same product is legitimately a part here and offered on its own
// next door. Hiding the controls would hide a heading that another catalogue reads.
// So the honest answer is to say where this one stands, in this catalogue, and
// leave the decision with the person reading it.
//
// Empty for a new product, which nothing can carry yet, and empty for a root —
// where the fields do what they say and a note would be noise.
function partOfNote(it, cat, items, langs) {
  if (!it) return "";
  const byID = {};
  for (const i of items || []) byID[i.id] = i;
  const wholes = (cat.edges || [])
    .filter((e) => e.to === it.id && (e.kind === "composition" || e.kind === "aggregation"))
    .map((e) => esc(textOf((byID[e.from] || {}).texts, langs, e.from)));
  if (!wholes.length) return "";
  const carriers = wholes.length === 1
    ? `<b>${wholes[0]}</b>`
    : wholes.slice(0, -1).map((w) => `<b>${w}</b>`).join(", ")
      + ` and <b>${wholes[wholes.length - 1]}</b>`;
  const one = wholes.length === 1;
  return `<p class="form-sec-hint">In this catalogue ${carriers} ${one ? "carries" : "carry"}
    this product, so the shop offers it as a <b>Service</b> behind
    ${one ? "it" : "them"} and not as a Marktleistung of its own. The two headings below
    are read off the products nothing contains, so a requester reaches this product under
    ${one ? `${wholes[0]}&rsquo;s` : "the carrying product&rsquo;s"} heading and not under
    what is written here. It still counts in another catalogue that offers this product on
    its own. To have it offered in its own right, open
    ${one ? `${wholes[0]}&rsquo;s` : "the carrying product&rsquo;s"} row and answer
    &ldquo;${esc(STRUCTURE_CHOICES[0].name)}&rdquo; for this product under
    <b>assemble</b>.</p>`;
}

// publishNeeds is what a product must carry before a catalogue offering it can be
// published, read off the form as it stands. It is the product's half of what
// publishing checks (catalog.Publish and its lifecycle checks), stated up front:
// Save & Publish on a product without them saves it and is then refused, and a
// refusal after the fact is a worse way to learn the rules than a list beside the
// fields. Each entry names the section and the field it is about, so the list can
// take a reader to it. It does not claim to be all of publishing — languages,
// cycles and ranks are the catalogue's, not the product's — and says so.
function publishNeeds(form) {
  const val = (n) => {
    const el = form.elements.namedItem(n);
    return el && "value" in el ? String(el.value || "").trim() : "";
  };
  const firstName = form.querySelector('[name^="t-"]');
  const life = val("lifecycleProcess");
  const kind = val("akind");
  if (val("kind") === "reference") return referenceNeeds(form, val, firstName);
  const needs = [
    { sec: "shows", field: "id", what: "an id", ok: val("id") !== "" },
    { sec: "shows", field: firstName ? firstName.name : "", what: "a name in at least one language",
      ok: [...form.querySelectorAll('[name^="t-"]')].some((el) => el.value.trim() !== "") },
    { sec: "order", field: "state", what: "the state Active (a draft is saved but never published)",
      ok: val("state") === "active" },
    life
      ? { sec: "fulfil", field: val("act-0-msg") ? "act-1-msg" : "act-0-msg",
        what: "a message for the provision and the deprovision action of the lifecycle process",
        ok: val("act-0-msg") !== "" && val("act-1-msg") !== "" }
      : { sec: "fulfil", field: val("provisionProcess") ? "deprovisionProcess" : "provisionProcess",
        what: "a process that provisions it and one that revokes it",
        ok: val("provisionProcess") !== "" && val("deprovisionProcess") !== "" },
  ];
  if (kind === "fixed" || kind === "role") {
    needs.push({ sec: "order", field: `aref-${kind}`, what: "an approver for the approval rule",
      ok: val(`aref-${kind}`) !== "" });
  }
  return needs;
}

// publishNeedsHTML draws that list: what is missing first in words, then every entry
// with whether it is there, each one a button that opens its section at the field.
function publishNeedsHTML(needs) {
  const missing = needs.filter((n) => !n.ok).length;
  const head = missing
    ? `Required to publish &mdash; ${missing} still missing:`
    : "Everything this product needs to be published is filled in.";
  return `<p class="publish-needs-head">${head}</p>
    <ul>${needs.map((n) => `<li class="${n.ok ? "ok" : "missing"}"><button type="button"
      class="btn ghost small publish-need" data-need-sec="${esc(n.sec)}" data-need-field="${esc(n.field)}"
      aria-label="${esc(n.what)}: ${n.ok ? "done" : "missing"}"><span
      aria-hidden="true">${n.ok ? "&#10003;" : "&#10007;"}</span> ${esc(n.what)}</button></li>`).join("")}</ul>
    <p class="publish-needs-note">Publishing also checks the catalogue as a whole &mdash; its
      languages, the structure between products &mdash; so it can still refuse for a reason
      outside this product, and says which.</p>`;
}

// The catalogue page in tabs (ADR-0573), in the order a
// catalogue is filled — products in, described, assembled, published — and then, set
// apart at the end of the row, one tab for what is done to the catalogue as a whole,
// whose topics are a second row of tabs inside it. A tab says its step, its title and
// one line of what it holds, so the row answers "is there anything to do here?"
// without opening a single one. A panel puts the controls on the left and what they do
// on the right, where a paragraph is read beside the field it explains rather than
// above it.
//
// The tab open is part of the address (#/catalog/c/<id>/<tab>): a link or a bookmark
// leads to it, a reload stays on it, and the browser's Back button returns to the tab
// before. A plain click switches the tab in place and pushes the address, so a form
// half-filled in one tab is still there in the next — the products ticked for an
// export, say, which the Export and import tab then exports. Every panel stays in the
// page while hidden, so what the other tabs hold is read and wired as before.

// UPKEEP is the key of the tab that holds the catalogue's settings and maintenance.
// It names no section, so it never appears in an address: the address names the
// topic inside it that is open.
const UPKEEP = "upkeep";

// pageSection describes one section, which the page draws as a tab and its panel.
// step is its number in the sequence, or "" for one that belongs to no step; summary
// is the parts of its one-line status, empty ones left out; about is the explanation
// for the right-hand column.
export function pageSection(key, step, title, summary, about, body, tone) {
  const line = (summary || []).filter(Boolean).map(esc).join(" · ");
  return { key, step, title, line, about, body, tone: tone || "" };
}

// catalogTabHref is the address of one tab of a catalogue's page.
export function catalogTabHref(catID, key) {
  return `#/catalog/c/${encodeURIComponent(catID)}/${encodeURIComponent(key)}`;
}

// tabLink is a link in a paragraph that leads to another tab of the same page, and
// switches to it in place like the tab itself (wireTabs).
function tabLink(catID, key, label) {
  return `<a href="${esc(catalogTabHref(catID, key))}" data-tab="${esc(key)}">${esc(label)}</a>`;
}

// pickTab answers which tab to open: the one the address named, if this page draws
// it, else the first step.
export function pickTab(steps, upkeep, wanted) {
  const all = [...steps, ...upkeep];
  return (all.find((s) => s.key === wanted) || all[0]).key;
}

// sectionPanel draws one section's panel, hidden unless its tab is the one open.
export function sectionPanel(s, shown) {
  return `<section class="cat-section${s.tone ? ` ${esc(s.tone)}` : ""}" id="cat-panel-${esc(s.key)}"
      role="tabpanel" aria-labelledby="cat-tab-${esc(s.key)}" data-section="${esc(s.key)}"${shown ? "" : " hidden"}>
    <div class="cat-sec-body">
      <div class="cat-sec-main">${s.body || ""}</div>
      ${s.about ? `<aside class="cat-sec-about">${s.about}</aside>` : ""}
    </div>
  </section>`;
}

// catalogTabs draws the two rows of tabs and every panel. One tab is selected in each
// row, and only the selected one is reached with the Tab key: the arrow keys move
// along a row (wireTabs), as a tab list is operated everywhere else.
export function catalogTabs(steps, upkeep, active, catID) {
  const inUpkeep = upkeep.some((s) => s.key === active);
  const tab = (s, selected, opts = {}) => {
    const key = opts.group || s.key;
    const step = s.step ? `<span class="cat-sec-step" aria-hidden="true">${esc(s.step)}</span>` : "";
    return `<a role="tab" class="cat-tab${s.tone ? ` ${esc(s.tone)}` : ""}${selected ? " active" : ""}"
        id="cat-tab-${esc(key)}" href="${esc(catalogTabHref(catID, opts.target || s.key))}"
        data-tab="${esc(opts.target || s.key)}"${opts.group ? ` data-group="${esc(opts.group)}"` : ""}
        aria-selected="${selected}" aria-controls="cat-panel-${esc(key)}" tabindex="${selected ? 0 : -1}">
      <span class="cat-tab-title">${step}${esc(opts.title || s.title)}</span>${
  s.line && !opts.plain ? `<span class="cat-tab-sum">${s.line}</span>` : ""}</a>`;
  };
  // The group's tab leads to the topic open inside it, or to its first topic; its
  // line is the first topic's, which says whether the catalogue reaches anybody.
  const first = upkeep[0];
  const target = inUpkeep ? active : first.key;
  return `<div class="cat-tabs" role="tablist" aria-label="${esc(t("catalog.tabs.label"))}" data-cat="${esc(catID)}">
      ${steps.map((s) => tab(s, s.key === active)).join("")}
      <span class="cat-tabs-gap" aria-hidden="true"></span>
      ${tab(first, inUpkeep, { group: UPKEEP, target, title: t("catalog.tabs.upkeep") })}
    </div>
    <div class="cat-panels">
      ${steps.map((s) => sectionPanel(s, s.key === active)).join("")}
      <div class="cat-upkeep" id="cat-panel-${UPKEEP}" role="tabpanel" aria-labelledby="cat-tab-${UPKEEP}"${inUpkeep ? "" : " hidden"}>
        <div class="cat-subtabs" role="tablist" aria-label="${esc(t("catalog.tabs.upkeep"))}">
          ${upkeep.map((s) => tab(s, s.key === target, { plain: true })).join("")}
        </div>
        ${upkeep.map((s) => sectionPanel(s, s.key === target)).join("")}
      </div>
    </div>`;
}

// showTab opens the tab of one section in place: its tab selected in its row, the
// group's tab too when the section is one of the settings, and the other panels of its
// row hidden. A step hides the other steps and the settings; a topic of the settings
// hides only the other topics, so the group's tab opens again on the topic last open
// in it. It answers whether the page draws that section at all.
export function showTab(view, key) {
  const panel = view.querySelector(`.cat-section[data-section="${CSS.escape(key)}"]`);
  if (!panel) return false;
  const upkeep = view.querySelector(".cat-upkeep");
  const inUpkeep = !!(upkeep && upkeep.contains(panel));
  const select = (a, on) => {
    a.classList.toggle("active", on);
    a.setAttribute("aria-selected", String(on));
    a.tabIndex = on ? 0 : -1;
  };
  for (const a of view.querySelectorAll(".cat-tabs > [role=tab]")) {
    select(a, a.dataset.group ? inUpkeep : a.dataset.tab === key);
  }
  if (upkeep) upkeep.hidden = !inUpkeep;
  // Every step is hidden but the one shown; a topic of the settings hides the others
  // inside the group's panel and leaves their state alone otherwise.
  for (const sec of view.querySelectorAll(".cat-panels > .cat-section")) sec.hidden = sec !== panel;
  if (inUpkeep) {
    for (const sec of upkeep.querySelectorAll(":scope > .cat-section")) sec.hidden = sec !== panel;
  }
  if (inUpkeep) {
    for (const a of upkeep.querySelectorAll(".cat-subtabs > [role=tab]")) select(a, a.dataset.tab === key);
    const bar = view.querySelector(".cat-tabs");
    const group = bar && bar.querySelector(`:scope > [data-group="${UPKEEP}"]`);
    if (group) {
      group.dataset.tab = key;
      group.setAttribute("href", catalogTabHref(bar.dataset.cat, key));
    }
  }
  return true;
}

// wireTabs switches tabs on a plain click, on a tab or on a link in a paragraph that
// leads to one, and writes the address, so Back returns to the tab before. A click
// with a modifier, or with another button, is left to the browser, which opens the
// tab's address in a new browser tab: the address is the tab. The arrow keys, Home and
// End move along a row of tabs and open the tab they reach.
function wireTabs(view) {
  const open = (a) => {
    const key = a.dataset.tab;
    if (!showTab(view, key)) return;
    const href = a.getAttribute("href");
    if (href && location.hash !== href) {
      try { history.pushState(null, "", href); } catch { /* the tab is shown; the address stays */ }
    }
  };
  view.addEventListener("click", (e) => {
    const a = e.target.closest && e.target.closest("a[data-tab]");
    if (!a || !view.contains(a)) return;
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    open(a);
  }, { signal: viewListeners.signal });
  view.addEventListener("keydown", (e) => {
    const a = e.target.closest && e.target.closest("[role=tablist] > [role=tab]");
    if (!a) return;
    const row = [...a.parentElement.querySelectorAll(":scope > [role=tab]")];
    const i = row.indexOf(a);
    const next = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: row.length - 1 }[e.key];
    if (next === undefined) return;
    e.preventDefault();
    const to = row[(next + row.length) % row.length];
    to.focus();
    open(to);
  }, { signal: viewListeners.signal });
}

// Which sections of the product form a maintainer has folded away, per browser. The
// form explains every field, which is right the first time and a scroll every time
// after, so a section closed once stays closed on the next product opened. Kept in
// localStorage and not on the server: it is how one person reads the form, not a fact
// about the catalogue. A storage that cannot be read (a private window) opens all.
const SECTIONS_KEY = "atlas.catalog.productSections";
function foldedSections() {
  try { return JSON.parse(localStorage.getItem(SECTIONS_KEY) || "{}") || {}; } catch { return {}; }
}
function sectionOpen(key) { return foldedSections()[key] !== true; }
function rememberSection(key, open) {
  try {
    const folded = foldedSections();
    if (open) delete folded[key]; else folded[key] = true;
    localStorage.setItem(SECTIONS_KEY, JSON.stringify(folded));
  } catch { /* the fold still works; it is only not remembered */ }
}

function productForm(it, cat, langs, procIDs, formList, items, dir, people, apps) {
  const v = it || { state: "draft", approval: { kind: "none" }, texts: {} };
  const ap = v.approval || {};
  // A reference (ADR-0569) is never ordered, so the fields that say how an order is
  // priced, approved and fulfilled are hidden while the kind is one. Hidden, not
  // removed: a value one of them still holds is still saved, and the note under the
  // address names it, so nothing is cleared without somebody choosing to.
  const refHidden = v.kind === "reference" ? " hidden" : "";
  // A whole section the kind hides is marked on itself rather than wrapped: the
  // form's section rules select a section as a direct child of the form.
  const orderOnlyGroup = (html, hidden) => html.replace("<details ", `<details data-order-only${hidden} `);
  // Bound to a content source, the description, the keywords and the picture are the
  // source's: drawn read-only, filled in as text after the form is in the page
  // (fillBoundFields), and changed by refreshing or unlinking in the panel above.
  const bound = v.contentSource || null;
  const boundNote = (key) => bound
    ? `<p class="bound-note">${esc(t(key, { source: bound.source }))}</p>` : "";
  const opt = (id, sel, label) =>
    `<option value="${esc(id)}"${id === sel ? " selected" : ""}>${esc(label)}</option>`;
  const procSelect = (name, sel) => `<select name="${name}">
      <option value="">— none —</option>
      ${procIDs.map((p) => opt(p, sel || "", p)).join("")}
      ${sel && !procIDs.includes(sel) ? opt(sel, sel, `${sel} (not deployed)`) : ""}
    </select>`;
  // group draws one section of the form as something a maintainer can fold away. The
  // form is long — every field explains itself, which is right the first time and a
  // scroll every time after — so a section somebody has closed stays closed on the
  // next product they open (sectionOpen). The body keeps the form's two-column grid.
  const group = (key, title, hint, body) => `<details class="form-group fold-sub" data-sec="${esc(key)}"${
    sectionOpen(key) ? " open" : ""}>
      <summary class="form-sec">${esc(title)}</summary>
      ${hint ? `<p class="form-sec-hint">${hint}</p>` : ""}
      <div class="form-group-body">${body}</div></details>`;
  // No width and no margin spelled here: the card is read in two places — in a row
  // under the product it edits, and under the list's buttons for a new product — and
  // only the stylesheet knows which. An inline style would win over both.
  return `<div class="card">
    <div class="between" style="margin:0 0 10px">
      <h3 style="margin:0">${it ? "Edit product" : "New product"}</h3>
      <button class="btn ghost" type="button" data-act="fold-sections">Collapse all</button>
    </div>
    ${it ? `<div class="content-panel" data-product="${esc(it.id)}"></div>` : ""}
    <form class="product-form" data-editing="${esc(it ? it.id : "")}">
      <div class="publish-needs" aria-live="polite"></div>
      ${group("shows", "What the catalogue shows",
    "The product as somebody browsing it meets it. Everything here is read by whoever orders.", `
      <label class="field">Id${it ? "" : " (short, stable, never renamed)"}
        <input name="id" value="${esc(v.id || "")}" ${it ? "readonly" : "required"} autocomplete="off"
          placeholder="laptop"></label>
      <label class="field wide">Name
        <span class="muted" style="display:block; margin:2px 0 6px">One box per language
          this catalogue is kept in. A product named in one of them and not another
          still publishes &mdash; the shop shows the name it has rather than a blank
          &mdash; and the catalogue screen lists what is still untranslated.</span>
        ${langFields("t", langs, v.texts)}</label>
      <label class="field wide">Description
        <span class="muted" style="display:block; margin:2px 0 6px">What the thing
          <i>is</i>, for somebody who read the name and is still not sure. Optional:
          most products do not need one. Written in one language and not another it
          still publishes, and the reader of the other language is shown the one that
          exists rather than an empty panel. Markdown is shown formatted in the shop and
          on the fact sheet: headings (<code>#</code>), lists (<code>-</code>,
          <code>1.</code>), <code>**bold**</code>, <code>*italic*</code>,
          <code>[links](https://…)</code> and <code>&#96;code&#96;</code>.</span>
        ${bound ? `<div class="bound-fields">${langs.map((l) => `<div class="langbox"><span
          class="langtag">${esc(l)}</span><pre class="bound-text" data-bound-desc="${esc(l)}"></pre></div>`).join("")}</div>
          ${boundNote("content.readonly")}`
    : langFields("d", langs, v.descriptions, { rows: 3 })}</label>
      `)}
      ${group("filing", "Where the shop files it",
    "The heading and group it is listed under, and the words it is found by.", `
      ${partOfNote(it, cat, items, langs)}
      <label class="field wide">Kind
        <span class="muted" style="display:block; margin:2px 0 6px">What this product is
          ${cat && cat.structured ? "&mdash; <b>this catalogue is structured, so every product needs one</b>" : "&mdash; optional while the catalogue is not structured"}.
          A <b>Marktleistung</b> is the whole somebody orders, assembled from services like a
          house from bricks; it carries the category and product group. A <b>service</b> is one
          brick: its own lifecycle process, no parts, no heading, ordered only as part of a
          Marktleistung. A <b>reference</b> (Verweis) is obtained in another portal: the shop
          lists it and opens its address instead of ordering it, in every catalogue
          (ADR-0569).</span>
        <select name="kind">
          <option value="" ${!v.kind ? "selected" : ""}>&mdash; not declared</option>
          <option value="offering" ${v.kind === "offering" ? "selected" : ""}>Marktleistung</option>
          <option value="service" ${v.kind === "service" ? "selected" : ""}>Service</option>
          <option value="reference" ${v.kind === "reference" ? "selected" : ""}>Reference to another portal (Verweis)</option>
        </select></label>
      ${referenceField(v.reference, langs)}
      <div class="field wide reference-leftovers" hidden aria-live="polite"></div>
      <label class="field wide">Icon
        <span class="muted" style="display:block; margin:2px 0 6px">The symbol the shop's
          tile layout draws on this product's tile and page. A name, not a picture: the
          shop carries the symbols itself. Leave it empty and the tile shows a parcel.
          The cascade layout does not draw it.</span>
        <span class="row" style="gap:10px; align-items:center">
          <select name="icon">
            <option value="" ${!v.icon ? "selected" : ""}>&mdash; none (parcel)</option>
            ${Object.keys(PRODUCT_ICONS).map((k) => `<option value="${esc(k)}"${
  v.icon === k ? " selected" : ""}>${esc(k)}</option>`).join("")}
          </select>
          <span class="icon-preview" style="display:inline-flex; width:28px; height:28px">${
  iconMarkup(v.icon)}</span>
        </span></label>
      <label class="field wide">Category
        <span class="muted" style="display:block; margin:2px 0 6px">The heading the
          shop groups this product under &mdash; <code>Arbeitsplatz</code>,
          <code>Kommunikation</code>. One box per language, like the name above.
          <b>The first box that has anything in it is what the shop groups by</b>;
          the others are how that heading is worded for a reader. Fill only one and it
          reads the same in every language. It has no ordering of its own (the shop
          sorts alphabetically, by what the reader sees) and two spellings are two
          headings. Leave the row empty and the product sits under the shop's heading
          for those that carry none. <b>Read off the products nothing contains</b>: the
          shop reaches a part through the product that carries it, so a heading
          written on a part is never read there.</span>
        ${langFields("cat", langs, headingBoxes(v.category, v.categoryTexts, langs),
    { placeholder: "Arbeitsplatz", listID: "known-categories" })}
        ${langs.map((l, n) => `<datalist id="known-categories-${esc(l)}">${
  knownHeadingsIn(items, "category", l, n === 0)
    .map((c) => `<option value="${esc(c)}"></option>`).join("")}</datalist>`).join("")}</label>
      <label class="field wide">Product group
        <span class="muted" style="display:block; margin:2px 0 6px">One level below the
          category, and the shop reads the two as a chain: <b>Kategorie &rsaquo;
          Produktgruppe &rsaquo; Produkt &rsaquo; Services</b>. It is written exactly like
          the heading above and carries the same costs &mdash; no ordering of its own,
          two spellings are two groups. The group has no record and therefore no category
          of its own: the chain is assembled from the products that carry both, so a
          group whose products sit in two categories appears under both. Read off the
          same products the heading above is.</span>
        ${langFields("grp", langs, headingBoxes(v.productGroup, v.productGroupTexts, langs),
    { placeholder: "Mobile Geräte", listID: "known-groups" })}
        ${langs.map((l, n) => `<datalist id="known-groups-${esc(l)}">${
  knownHeadingsIn(items, "productGroup", l, n === 0)
    .map((g) => `<option value="${esc(g)}"></option>`).join("")}</datalist>`).join("")}</label>
      <label class="field wide">Search terms
        <span class="muted" style="display:block; margin:2px 0 6px">Words somebody might
          search for that are <b>not</b> the product's name &mdash; synonyms, the vendor's
          own term, the abbreviation everybody uses, the thing it replaced. Comma
          separated. The shop searches the id, every name the product carries and these;
          the story this serves is finding a service <i>when the exact name is not
          known</i>, which is the person a search over names alone cannot help. One flat
          list and <b>not one per language</b>: a synonym list is for finding, and a
          searcher's language is not the catalogue's &mdash; somebody reading a German
          catalogue types <code>laptop</code> as readily as <code>Notebook</code>.</span>
        ${bound ? `<p class="bound-text" data-bound-keywords></p>${boundNote("content.readonly")}`
    : `<input name="keywords" value="${esc((v.keywords || []).join(", "))}"
          autocomplete="off" placeholder="Notebook, mobiles Gerät, M365">`}</label>
      `)}
      ${group("offer", "What is offered",
    "Its cost, its shapes and its picture: what somebody choosing it compares.", `
      <div class="order-only"${refHidden}>
      <label class="field wide">Cost
        <span class="muted" style="display:block; margin:2px 0 6px">Written as you want it
          read — <code>CHF 1'200.&ndash;</code>, <code>49.&ndash; / Monat</code>,
          <code>im Grundpaket enthalten</code>. It is <b>shown and never computed</b>:
          nothing adds these up, because a total would need a currency, a rate and a date
          that are your finance rules and not the catalogue's. It is frozen into the
          release, so an approver's figure stays the figure they decided on. Leave it
          empty to say nothing about cost.</span>
        <input name="price" value="${esc(v.price || "")}" autocomplete="off"
          placeholder="CHF 1'200.&ndash;"></label>
      ${serviceLevelField(v.serviceLevel, langs)}
      <label class="field inline wide"><input type="checkbox" name="multipleAllowed"
        ${v.multipleAllowed ? "checked" : ""}> May be held more than once
        <span class="muted">— two licences, two mailboxes</span></label>
      <div class="field wide">Orderable shapes
        <span class="muted" style="display:block; margin:2px 0 6px">A laptop's size, a
          licence tier: the same product, ordered in one of several shapes. One row each
          &mdash; a short id that never changes, then the name ${langs.length > 1
    ? `in each of this catalogue's ${langs.length} languages` : "somebody reads"}.
          <b>Clear the id to remove a shape.</b> They are <b>unordered on purpose</b>
          &mdash; &ldquo;higher&rdquo; is meaningful for a tier and meaningless for
          Windows against Linux &mdash; so the basket asks the orderer, and <b>refuses to
          place the order until a shape is chosen</b> for every position that has any.
          How many may be ticked is not asked here: &ldquo;may be held more than
          once&rdquo; above already answers it. Leave it empty for a product with one
          shape, which is most of them.</span>
        ${variantRows(v.variants, langs)}
        <button type="button" class="btn ghost" data-add-shape>Add a shape</button></div>
      </div>
      <div class="field wide">Picture
        <span class="muted" style="display:block; margin:2px 0 6px">A photograph of the
          thing or the vendor's mark, shown to whoever is choosing — PNG, JPEG or SVG.
          A large photograph is scaled down before it is uploaded, to about three times
          what the shop draws; an SVG is served back exactly as uploaded. It is
          <b>not frozen into a release</b>: a
          better photograph of the same laptop is not a different laptop, so a new
          picture appears on old orders too. Most of a catalogue reads as a list of
          names; this is the one thing that makes it read as a shop.</span>
        ${it ? `<img class="product-picture" alt=""
          src="/api/v1/catalog-products/${encodeURIComponent(v.id)}/picture?t=${Date.now()}"
          onerror="this.remove()">` : ""}
        <input type="file" name="picture" accept="image/png,image/jpeg,image/svg+xml"${bound ? " disabled" : ""}>
        ${it ? `<label class="field inline"><input type="checkbox" name="dropPicture"${bound ? " disabled" : ""}>
          Remove the picture this product has</label>` : ""}
        ${boundNote("content.readonlyPicture")}</div>
      `)}
      ${group("order", "How an order is handled",
    "What happens after somebody puts it in the basket. None of it is shown in the catalogue, " +
    "except that an approval is needed at all.", `
      <label class="field wide">Orderable window
        <span class="muted" style="display:block; margin:2px 0 6px">The days between
          which this product may be ordered. Both ends are <b>inclusive</b> and either
          may be left empty: empty on the left is &ldquo;from whenever it is published&rdquo;,
          empty on the right is &ldquo;until somebody withdraws it&rdquo;, and empty on both
          is the ordinary product. The window is what lets a catalogue be
          <b>published ahead of the date it opens</b> &mdash; the product is visible,
          and the shop will not put it in a basket before the first day or after the
          last. An order outside it is <b>refused by the server</b>, not only hidden by
          the shop. Dates are the server's own (UTC), so a window that matters to the
          hour is not what this field is for.</span>
        <div class="row">
          <label>from <input name="orderableFrom" type="date"
            value="${esc(dateOf((v.lifecycle || {}).from))}"></label>
          <label>until <input name="orderableUntil" type="date"
            value="${esc(dateOf((v.lifecycle || {}).until))}"></label>
        </div></label>
      <label class="field">State<select name="state">
        ${STATES.map((s) => opt(s.id, v.state || "draft", `${s.name} — ${s.what}`)).join("")}
      </select></label>
      <div class="order-only"${refHidden}>
      <label class="field">Approval<select name="akind">
        ${approvalKindOptions(ap, opt)}
      </select></label>
      ${approverField(ap, dir, people)}
      ${eligibleField(dir, v.eligible)}
      <label class="field wide">Details the orderer fills in
        <span class="muted" style="display:block; margin:2px 0 6px">An atlas form, for what
          this product needs that its name does not say — a cost centre, a site, an
          employee number. It is shown in the basket and its answers travel with the
          order line, so an approver reads them and a provisioning process can act on
          them. Most products need none.</span>
        <select name="configForm">
          <option value="">— none —</option>
          ${formList.map((f) => opt(f.id, v.configForm || "",
    f.name === f.id ? f.id : `${f.name} (${f.id})`)).join("")}
          ${v.configForm && !formList.some((f) => f.id === v.configForm)
    ? opt(v.configForm, v.configForm, `${v.configForm} (no such form)`) : ""}
        </select></label>
      </div>
      `)}
      ${orderOnlyGroup(group("fulfil", "How it is fulfilled",
    "The processes that grant and revoke it, how long a right lasts, and what it is called " +
    "in the systems that hold it.", `
      <label class="field">Provisioned by${procSelect("provisionProcess", v.provisionProcess)}</label>
      <label class="field">Revoked by${procSelect("deprovisionProcess", v.deprovisionProcess)}</label>
      <label class="field wide">Or one lifecycle process for everything
        <span class="muted" style="display:block; margin:2px 0 6px">Instead of the two
          processes above: <b>one</b> process whose operations are message start events.
          Leave the two above empty when you choose one here. Its actions are listed
          below. Publishing checks that the process starts or waits at each action's
          message and has no plain start.</span>
        ${procSelect("lifecycleProcess", v.lifecycleProcess)}</label>
      <label class="field">How the process runs
        <select name="lifecycleForm">
          <option value=""${(v.lifecycleForm || "") === "" ? " selected" : ""}>One instance per operation</option>
          <option value="per-position"${v.lifecycleForm === "per-position" ? " selected" : ""}>One instance per position, for as long as it is held</option>
        </select></label>
      <div class="field wide">Actions of the lifecycle process
        <span class="muted" style="display:block; margin:2px 0 6px">What can be asked of
          a position (ADR-0429). The first two are the order's: it starts the
          <b>provision</b>, and the <b>deprovision</b> is the return. Add a row for every
          <b>change</b> of what is held (more storage) and every <b>service</b> that
          changes nothing held (a password reset, an inactivation) &mdash; with the message
          the process starts or waits at, who may ask for it, and what its button says.
          A change never changes the product or its variant: that is a return and a new
          order. <b>Clear the key and the message to remove an action.</b></span>
        ${actionRows(v, langs)}
        <button type="button" class="btn ghost" data-add-action>Add an action</button></div>
      ${commandedByField(apps, v.commandedBy)}
      ${orderableByField(apps, v.orderableBy)}
      <label class="field wide">How long the right may last
        <span class="muted" style="display:block; margin:2px 0 6px">In days, or
          <code>0</code> for a right that does not end &mdash; which is the ordinary case.
          A <b>ceiling declared as policy</b> ("nobody holds this for more than ninety
          days") and not a date somebody chose: an order cannot yet name a shorter end
          within it. It reaches a grant through the release like the bindings above, so a
          ceiling relaxed next week does not lengthen a right granted this week under the
          stricter one. It never applies to a right found by a commissioning load: that
          start is the day the right was discovered, and a ceiling measured from it would
          schedule the whole estate to expire on the anniversary of the switch-on.</span>
        <input name="maxDays" type="number" min="0" step="1" inputmode="numeric"
          value="${esc(String(v.maxDays || 0))}" autocomplete="off"></label>
      <label class="field wide">Known in the target systems as
        <span class="muted" style="display:block; margin:2px 0 6px">One per line, as
          <code>system:reference</code> — <code>ad:CN=VPN-Users</code>,
          <code>entra:ENTERPRISEPACK</code>. This is what a commissioning load joins a right
          it found to this product by, and it is compared literally, case and all. Leave it
          empty for anything nothing outside atlas grants: a load will then never name this
          product, which is the right answer and not a gap. Two products claiming one
          reference is refused when the catalogue is published — a right that matches both
          is attributed to neither.</span>
        <textarea name="targets" rows="3" spellcheck="false"
          placeholder="ad:CN=VPN-Users">${esc(targetLines(v.targets))}</textarea></label>
      `), refHidden)}
      ${maintainersNote(cat, dir)}
      <div class="row">
        <button class="btn" type="submit" data-publish="no">Save Draft</button>
        <button class="btn" type="submit" data-publish="yes" title="Save this product and publish the catalogue, so the shop offers what was just saved">Save &amp; Publish</button>
        <button class="btn neutral" type="button" data-act="cancel-product">Cancel</button>
      </div>
    </form>
  </div>`;
}

// approverField is the approver control, and there are three of them because the
// question has three answers: a username for a named person, a group for a group,
// and nothing at all for the two kinds that resolve without one. Only the one the
// chosen kind asks for is shown.
//
// **The value differs per kind, and that is not a preference.** genehmigung-fix.bpmn
// puts the ref in `assignee`, and holdsTask compares an assignee against the
// caller's *username*; genehmigung-rolle.bpmn puts it in `candidateGroups`, matched
// against group *ids* first and names only after. So a named person is a username
// and a group is an id — an id in the first or a name in the second matches nobody,
// and the order waits for an approval that reaches no inbox. That is the most
// expensive typo left in this screen, because nothing reports it: the approval is
// created, it simply sits there.
//
// APPROVAL_KINDS already carries which sort each kind wants, in its `ref` field, so
// the table above is the one place that says it.
function approverField(ap, dir, people) {
  const kind = ap.kind || "none";
  const ref = ap.ref || "";
  const box = (forKind, body) => `<label class="field wide aref-for" data-kind="${forKind}"${
    kind === forKind ? "" : " hidden"}>Approver${body}</label>`;

  // A username, from the list a task assignee is picked from (ADR-0045) — not from
  // the principals directory, which carries display names and ids and cannot answer
  // "what is this person's username".
  const person = people === null
    ? `<input name="aref-fixed" value="${esc(kind === "fixed" ? ref : "")}" autocomplete="off"
         placeholder="username">
       <span class="muted" style="display:block; margin:4px 0 0">The account list could not be
         read, so the approver is named by username here for now.</span>`
    : `<select name="aref-fixed">
         <option value="">— nobody yet —</option>
         ${people.map((u) => `<option value="${esc(u.username)}"${
      kind === "fixed" && u.username === ref ? " selected" : ""}>${
      esc(u.displayName ? `${u.displayName} (${u.username})` : u.username)}</option>`).join("")}
         ${kind === "fixed" && ref && !people.some((u) => u.username === ref)
      ? `<option value="${esc(ref)}" selected>${esc(ref)} — no such account</option>` : ""}
       </select>
       <span class="muted" style="display:block; margin:4px 0 0">Always this person. The
         approval lands in their inbox by username.</span>`;

  const groups = dir === null
    ? `<input name="aref-role" value="${esc(kind === "role" ? ref : "")}" autocomplete="off"
         placeholder="grp_…">
       <span class="muted" style="display:block; margin:4px 0 0">The directory could not be
         read, so the group is named by id here for now.</span>`
    : `<select name="aref-role">
         <option value="">— no group yet —</option>
         ${groupChoices(dir).map((g) => `<option value="${esc(g.id)}"${
      kind === "role" && g.id === ref ? " selected" : ""}>${esc(g.name)}</option>`).join("")}
         ${kind === "role" && ref && !groupChoices(dir).some((g) => g.id === ref)
      ? `<option value="${esc(ref)}" selected>${esc(ref)} — no such group</option>` : ""}
       </select>
       <span class="muted" style="display:block; margin:4px 0 0">Whoever in the group picks it
         up. Stored as the group's id, so renaming the group does not lose the approver.</span>`;

  // An approval process of the installation's own reads its approver however it
  // was written to, so the value is shown and sent back as it is stored.
  const process = isProcessKind(kind)
    ? box(kind, `<input name="aref-process" value="${esc(ref)}" autocomplete="off">
       <span class="muted" style="display:block; margin:4px 0 0">Passed to the approval
         process ${esc(kind)} as it is written here.</span>`)
    : "";

  return box("fixed", person) + box("role", groups) + process;
}

// maintainersNote answers, where it is asked, a question this form has no field
// for: who besides me may look after this product.
//
// There is no deputy on a product, and that is a decision rather than a gap.
// Item.HomeCatalog records it: an item is referenced by catalogues rather than
// owned by one, so access cannot be inherited from "the catalogue it is in", and a
// per-item member list is the per-artifact ACL ADR-0071 weighed and refused — a
// grant per product makes sharing a bundle N actions and the management surface
// explodes. Maintenance is the home catalogue's, and a deputy is an editor there.
//
// So the form does not offer a control. It names the people the answer already has,
// and says where it is changed — which is what somebody looking for a missing field
// actually needs.
function maintainersNote(cat, dir) {
  const editors = (cat.members || []).filter((m) => m.role === "editor")
    .map((m) => nameOfPrincipal(dir, (m.ref || {}).id || ""));
  const who = [cat.ownerId ? nameOfPrincipal(dir, cat.ownerId) : null, ...editors].filter(Boolean);
  return `<p class="form-sec-hint wide">Maintained by ${who.length
    ? `<b>${who.map(esc).join("</b>, <b>")}</b>`
    : "whoever administers this installation"} — everybody who may maintain
    <b>${esc(textOf(cat.texts, cat.languages, cat.id))}</b>. A product has no deputy of
    its own: it is referenced by several catalogues and maintained through its home one,
    so a stand-in is an editor of the catalogue, added under <i>Who maintains this
    catalogue</i> below.</p>`;
}

// wireAppearance is the appearance card's half of the page.
//
// Kept out of wire()'s click handler because the logo does not go through api():
// that helper JSON-encodes its body, and a brand mark is raw PNG or SVG bytes with
// the Content-Type carrying the format. Bending the shared helper for one caller
// would put a third meaning on its fourth argument, which is already a boolean
// named isXML.
// The listeners this page hangs on the console's view element.
//
// That element is shared: every page of the console renders into it, and it
// outlives each of them. A listener added to it is therefore added again on every
// visit and every reload of this page — including the reload a save does — and the
// ones from earlier renders kept running, each with its own closure over elements
// that were no longer on screen. That stayed invisible while their effects landed
// on detached nodes. Once the product form moved into a row under the product it
// edits, the stale handlers found the live row too, and a product opened after a
// save showed its form twice, once per render since the page was first opened.
// The same stale handlers would also repeat an action, such as a publish.
//
// So every render starts by removing the previous render's listeners, and leaving
// the page removes them too (__atlasCleanup, which the router calls on every
// navigation).
let viewListeners = null;
function freshViewListeners() {
  if (viewListeners) viewListeners.abort();
  const own = new AbortController();
  viewListeners = own;
  window.__atlasCleanup = () => own.abort();
  return own.signal;
}

function wireAppearance({ api, toast, view }, id, reload) {
  const form = view.querySelector(".cat-theme");
  if (!form) return;
  const accent = form.querySelector("input[name=accent]");
  const picker = form.querySelector("input[name=accentpick]");

  // The picker writes the field, and never the other way round: the field is what
  // is sent, and it is the only one of the two that can say "empty", which is how
  // a catalogue goes back to wearing the instance's colour. A picker has no empty.
  picker.addEventListener("input", () => { accent.value = picker.value; });
  accent.addEventListener("input", () => {
    if (/^#[0-9a-fA-F]{6}$/.test(accent.value.trim())) picker.value = accent.value.trim().toLowerCase();
  });

  const putTheme = async (body) => {
    try {
      await api("PUT", `/api/v1/catalogs/${encodeURIComponent(id)}/theme`, body);
      toast("Saved");
      reload();
    } catch (err) { toast(err.message, "err"); }
  };

  form.addEventListener("submit", (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    const shopTitle = {};
    for (const input of form.querySelectorAll("input[data-lang]")) {
      const v = input.value.trim();
      if (v) shopTitle[input.dataset.lang] = v;
    }
    putTheme({
      accent: String(f.get("accent") || "").trim().toLowerCase(),
      typeface: String(f.get("typeface") || ""),
      layout: String(f.get("layout") || ""),
      shopTitle,
    });
  });

  // The mark. Its presence is not a field on the catalogue, so the image itself is
  // the answer: it loads or it 404s, and the note below it says which.
  // The brand mark and the shop logo, the same way.
  for (const cls of ["cat-logo", "cat-shoplogo"]) {
    const img = view.querySelector(`.${cls}`);
    const none = view.querySelector(`.${cls}-none`);
    if (!img) continue;
    const has = () => { img.hidden = false; none.hidden = true; };
    const hasNot = () => { img.hidden = true; none.hidden = false; };
    img.addEventListener("load", has);
    img.addEventListener("error", hasNot);
    // The request is already in flight by the time this runs, and a cached answer
    // can land before the listeners do. complete says it finished; naturalWidth
    // says whether it finished with an image.
    if (img.complete) (img.naturalWidth ? has : hasNot)();
  }

  // Which approver control is in play follows from the kind, and the form is
  // re-rendered from scratch each time a product is opened — so the listener sits on
  // the view rather than on the select, and survives every re-render.
  view.addEventListener("change", (e) => {
    const pick = e.target.closest('select[name="icon"]');
    if (!pick) return;
    const preview = pick.parentElement.querySelector(".icon-preview");
    if (!preview) return;
    const svg = drawIcon(pick.value);
    svg.setAttribute("width", "28");
    svg.setAttribute("height", "28");
    preview.replaceChildren(svg);
  }, { signal: viewListeners.signal });

  view.addEventListener("change", (e) => {
    const sel = e.target.closest('select[name="akind"]');
    if (!sel) return;
    const form = sel.closest("form");
    if (!form) return;
    for (const box of form.querySelectorAll(".aref-for")) {
      box.hidden = box.dataset.kind !== sel.value;
    }
  }, { signal: viewListeners.signal });

  view.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-act]");
    if (!b) return;

    if (b.dataset.act === "theme-clear") {
      // Both fields, not a missing body: the server stores what it is given, so
      // two empty strings are how an appearance is taken away.
      putTheme({ accent: "", typeface: "", layout: "", shopTitle: {} });
      return;
    }

    // Two marks under one set of rules: the brand mark and the shop logo.
    const marks = {
      "logo-upload": ["logo", ".logo-file"], "logo-remove": ["logo"],
      "shoplogo-upload": ["shop-logo", ".shoplogo-file"], "shoplogo-remove": ["shop-logo"],
    };
    const [markPath, markFile] = marks[b.dataset.act] || [];

    if (markFile) {
      const file = view.querySelector(markFile).files[0];
      if (!file) { toast("Choose a PNG or SVG first", "err"); return; }
      b.disabled = true;
      try {
        // No size check here. The server carries the limit, it is configurable, and
        // a number copied into this page would be a second copy that goes stale
        // silently — its refusal names the actual figure.
        const res = await fetch(`/api/v1/catalogs/${encodeURIComponent(id)}/${markPath}`, {
          method: "PUT", body: file,
          headers: { "Content-Type": file.type || "application/octet-stream" },
        });
        if (!res.ok) {
          const text = await res.text();
          let data = null;
          try { data = text ? JSON.parse(text) : null; } catch { /* keep text */ }
          throw new Error((data && data.error) || text || `HTTP ${res.status}`);
        }
        toast("Uploaded");
        reload();
      } catch (err) { toast(err.message, "err"); } finally { b.disabled = false; }
      return;
    }

    if (markPath) {
      b.disabled = true;
      try {
        await api("DELETE", `/api/v1/catalogs/${encodeURIComponent(id)}/${markPath}`);
        toast("Removed");
        reload();
      } catch (err) { toast(err.message, "err"); } finally { b.disabled = false; }
    }
  }, { signal: viewListeners.signal });
}

function wire({ api, apiBytes, toast, view }, cat, items, byID, langs, procIDs, formList, canShare, canTheme, dir, people, apps) {
  const id = cat.id;
  // Before anything is wired: this render's listeners replace the last one's.
  freshViewListeners();
  const reload = () => { const h = location.hash; location.hash = "#/catalog"; location.hash = h; };
  // patch changes a catalogue with no precondition. That is right for a form whose
  // every field is on the screen: what it overwrites is what somebody is looking at.
  const patch = async (body) => {
    await api("PATCH", `/api/v1/catalogs/${encodeURIComponent(id)}`, body);
  };

  // patchList is for the other kind of caller, and the catalogue has six of them.
  // `items`, `edges` and `members` are replaced whole when sent, and every place
  // that sends one computes it out of `cat` — the snapshot this page was rendered
  // from. Adding a product posts every product plus that one, so two maintainers
  // adding one a second apart means the second write is the first one's
  // disappearance, with no error and no trace.
  //
  // So it states the revision the page was rendered at and the server refuses if
  // the catalogue has moved past it (ADR-0376). Deliberately `cat.revision` and not
  // a fresh read: a precondition re-read at write time is no precondition at all.
  const patchList = async (body) => {
    await api("PATCH", `/api/v1/catalogs/${encodeURIComponent(id)}`,
      { ...body, revision: cat.revision });
  };

  // patchFailed turns the server's refusal into what a person can do. The 409 names
  // the revision that was read, which is a sentence for an API caller; a person has
  // a page that is out of date, and reload() brings them the current one.
  const patchFailed = (err) => {
    if (err.status === 409) {
      toast("Somebody else changed this catalogue while this page was open. " +
        "Nothing was saved — the page now shows their version, so try again.", "err");
      reload();
      return;
    }
    toast(err.message, "err");
  };
  const editor = view.querySelector(".product-editor");
  const assembler = view.querySelector(".assemble-editor");
  if (carriedRefusal && carriedRefusal.catalog === id) {
    const report = view.querySelector(".publish-report");
    if (report) {
      report.innerHTML = refusalCard(carriedRefusal.err);
      report.scrollIntoView({ block: "center" });
    }
    carriedRefusal = null;
  }
  if (carriedWarnings && carriedWarnings.catalog === id) {
    const report = view.querySelector(".publish-report");
    if (report) {
      report.innerHTML = warningsCard(carriedWarnings.warnings);
      report.scrollIntoView({ block: "center" });
    }
    carriedWarnings = null;
  }

  // ---- Where the editor panel sits ----
  //
  // Across the list's whole width, never in a column beside it. Beside the list the
  // form was a third of a wide screen and scrolled inside itself, which is where the
  // width of this page is. An existing product's form (and its kit) opens in a row of
  // its own directly under the product; a new product, which has no row yet, opens
  // directly under the button that asked for it, where the two containers live
  // (.product-panels). Nothing is measured: a panel in the flow of the page is where
  // it is, and the reader's row does not move when it opens.
  //
  // listEl and not `list`: this module has a `list` helper at the top that splits a
  // comma-separated field, and the catalogue's own save calls it a hundred lines
  // below. A DOM element named `list` shadowed it for the whole of this function, so
  // renaming a catalogue or changing its languages threw "list is not a function" —
  // caught by the submit handler and shown as a toast, which is why it read as a
  // server refusal rather than as a page that could not run.
  const listEl = view.querySelector(".product-list");
  const home = view.querySelector(".product-panels");
  // The row the open panel belongs to, or null for a new product.
  let anchor = null;

  // The row a product was opened from gets a row of its own directly beneath it, and
  // the panel moves into that. It is marked as a detail row (data-dt-detail), so the
  // shared table enhancer sorts it with its product and hides it with it (table.js).
  let detailRow = null;
  const inline = (row) => !!row && row.tagName === "TR";
  const dropDetail = () => {
    // The two containers go back under the buttons, in their order, so the next
    // panel — a new product's included — finds them where the page put them.
    home.append(editor, assembler);
    if (detailRow) { detailRow.remove(); detailRow = null; }
  };

  // keepUnder puts the panel back under its product after the list moved it. A sort
  // appends every row again, and a filter hides some: the panel stays under its
  // product, and is shown again when a filter brings the product back.
  const keepUnder = () => {
    if (!anchor || !detailRow) return;
    if (anchor.nextElementSibling !== detailRow) anchor.after(detailRow);
    detailRow.hidden = anchor.hidden;
  };
  // Both arrive as ordinary events on the list; one frame later the table has been
  // rebuilt.
  const realign = () => requestAnimationFrame(keepUnder);
  if (listEl) {
    listEl.addEventListener("click", realign);
    listEl.addEventListener("input", realign);
  }

  // markEditing keeps the highlight on exactly one row: the panel says which product
  // it is editing, and a second highlight would make that a guess.
  const markEditing = (row) => {
    for (const tr of view.querySelectorAll(".product-list tr.editing")) tr.classList.remove("editing");
    if (row) row.classList.add("editing");
  };

  // openPanel puts one panel in place, empties the other and marks the row the two
  // belong to. One function for the product's form and for the kit, because they are
  // one act and one place: a row has one answer open at a time, and a panel carrying
  // the previous product's highlight is worse than no highlight at all.
  const openPanel = (into, html, row) => {
    editor.innerHTML = "";
    assembler.innerHTML = "";
    dropDetail();
    into.innerHTML = html;
    anchor = inline(row) ? row : null;
    markEditing(anchor);
    if (anchor) {
      detailRow = document.createElement("tr");
      detailRow.className = "product-edit-row";
      detailRow.setAttribute("data-dt-detail", "");
      const cell = document.createElement("td");
      cell.colSpan = anchor.cells.length;
      cell.appendChild(into);
      detailRow.appendChild(cell);
      anchor.after(detailRow);
    } else {
      // Under the button that was pressed, which can be the bottom of the screen.
      into.scrollIntoView({ block: "nearest" });
    }
  };
  const openEditor = (html, row) => { openPanel(editor, html, row); wireProductForm(); syncFoldButton(); };
  const openAssembler = (html, row) => openPanel(assembler, html, row);

  const closePanel = () => {
    editor.innerHTML = "";
    assembler.innerHTML = "";
    dropDetail();
    markEditing(null);
    anchor = null;
  };

  // A section folded or unfolded is remembered for the next product (sectionOpen).
  // toggle does not bubble, so it is caught on the way down; the container is wired
  // once here and not per form, or every product opened would add a listener.
  editor.addEventListener("toggle", (e) => {
    const d = e.target;
    if (d.matches && d.matches("details.form-group")) {
      rememberSection(d.dataset.sec, d.open);
      syncFoldButton();
    }
  }, true);
  // A required field inside a folded section would stop the save with a message
  // pointing at nothing on screen, so the section holding it opens first.
  editor.addEventListener("invalid", (e) => {
    const d = e.target.closest && e.target.closest("details.form-group");
    if (d && !d.open) d.open = true;
  }, true);
  // syncFoldButton names what the button would do next: collapse while anything is
  // open, expand once everything is folded.
  const syncFoldButton = () => {
    const b = editor.querySelector('[data-act="fold-sections"]');
    if (!b) return;
    const anyOpen = [...editor.querySelectorAll("details.form-group")].some((d) => d.open);
    b.textContent = anyOpen ? "Collapse all" : "Expand all";
  };

  view.querySelector(".cat-meta").addEventListener("submit", async (e) => {
    e.preventDefault();
    const f = new FormData(e.target);
    const texts = {};
    for (const l of langs) {
      const val = String(f.get(`t-${l}`) || "").trim();
      if (val) texts[l] = val;
    }
    try {
      await patch({
        texts, languages: languageList(f.get("languages")), rank: Number(f.get("rank")),
        groups: audienceFrom(f), structured: f.get("structured") === "on",
      });
      toast("Saved");
      reload();
    } catch (err) { toast(err.message, "err"); }
  });

  if (canTheme) wireAppearance({ api, toast, view }, id, reload);

  view.addEventListener("click", async (e) => {
    const b = e.target.closest("button[data-act]");
    if (!b) return;
    const act = b.dataset.act;

    if (act === "new-product") {
      // A new product has no row yet, so the panel opens level with the button that
      // asked for it — which is where the reader is looking.
      openEditor(productForm(null, cat, langs, procIDs, formList, items, dir, people, apps),
        b.closest(".row"));
      return;
    }
    if (act === "edit") {
      const it = byID[b.dataset.id];
      openEditor(productForm(it, cat, langs, procIDs, formList, items, dir, people, apps),
        b.closest("tr"));
      fillBoundFields(editor, it);
      // The wiki panel draws itself, or nothing where no content source exists.
      mountContentPanel(editor.querySelector(".content-panel"), { api, toast, reload }, it);
      return;
    }
    if (act === "cancel-product") { closePanel(); return; }
    if (act === "fold-sections") {
      const groups = [...editor.querySelectorAll("details.form-group")];
      const fold = groups.some((d) => d.open);
      for (const d of groups) d.open = !fold;
      return;
    }

    if (act === "assemble") {
      openAssembler(assembleKit(
        b.dataset.id, cat.items || [], byID, langs, cat.edges || []), b.closest("tr"));
      return;
    }
    if (act === "assemble-cancel") { closePanel(); return; }

    if (act === "assemble-save") {
      const form = assembler.querySelector(".assemble");
      if (!form) return;
      const pid = form.dataset.product;
      const f = new FormData(form);
      // Everything this product is made of, as the form now says it. A choice of
      // "none" is the absence of an edge and not an edge of its own, so it simply
      // does not appear.
      const chosen = [];
      for (const [field, value] of f.entries()) {
        if (!field.startsWith("part-")) continue;
        if (!STRUCTURE_IDS.includes(String(value))) continue;
        chosen.push({ from: pid, to: field.slice("part-".length), kind: String(value) });
      }
      // Everything else stays exactly as it was: another whole's arrangement, and
      // every edge of a kind the kit does not own — precedence and incompatibility,
      // this product's own included. The kit was asked one question and may only
      // answer that one; a save that replaced the edge list wholesale would delete
      // what this screen never showed. The filter is structural rather than a list
      // of kinds to spare, so a kind added later is kept without being remembered.
      const kept = (cat.edges || []).filter((e) =>
        !(e.from === pid && STRUCTURE_IDS.includes(e.kind)));
      const edges = [...kept, ...chosen];

      // Refuse a loop here, naming the product that closes it. The rule is the
      // publish rule and the reason to apply it now is the reader: at this moment
      // they know which choice they just made, and at publish they have a list of
      // problems about a catalogue they have since edited.
      const nameOfRef = (i) => textOf((byID[i] || {}).texts, langs, i);
      const refused = chosen.map((e) => referenceEdgeRefusal(e, byID, nameOfRef)).find(Boolean);
      if (refused) { toast(refused, "err"); return; }
      const looped = chosen.find((e) => contains(kept, e.to, pid));
      if (looped) {
        const nameOf = (i) => textOf((byID[i] || {}).texts, langs, i);
        toast(`${nameOf(looped.to)} already contains ${nameOf(pid)}, so it cannot also be ` +
          `part of it. Nothing was saved — a catalogue with a loop cannot be published.`, "err");
        return;
      }
      try { await patchList({ edges }); toast("Saved"); reload(); }
      catch (err) { patchFailed(err); }
      return;
    }

    if (act === "add-existing") {
      // A dialog with a real list, because the prompt this replaces was not one:
      // it printed the products as lines of text and asked for an id back, so
      // nothing in it could be clicked, a typo was answered with "No product with
      // that id", and a browser truncates a prompt body past a handful of lines —
      // which cuts off the newest products, the ones somebody is most likely to be
      // looking for. The same failure the application picker had, and the same fix.
      const free = items.filter((it) => !(cat.items || []).includes(it.id))
        .map((f) => ({ value: f.id, label: `${textOf(f.texts, langs, f.id)} — ${f.id}` }))
        .sort((a, b) => a.label.localeCompare(b.label));
      // The button is drawn from this same list, so an empty one means the page is
      // stale rather than that there is nothing to offer.
      if (!free.length) { toast("Every product is already offered here"); return; }
      const picked = await openPickModal({
        title: "Offer an existing product",
        label: "Product",
        options: free,
        hint: "Offering it here does not copy it: the product stays edited through its home catalogue.",
        okLabel: "Offer",
      });
      if (!picked) return;
      try { await patchList({ items: [...(cat.items || []), picked.option.value] }); reload(); }
      catch (err) { patchFailed(err); }
      return;
    }

    if (act === "drop") {
      // Removing takes it out of this catalogue; the product itself stays, because
      // another catalogue may offer it and an order placed through an old release
      // still has to resolve.
      const next = (cat.items || []).filter((x) => x !== b.dataset.id);
      const edges = (cat.edges || []).filter((x) => x.from !== b.dataset.id && x.to !== b.dataset.id);
      try { await patchList({ items: next, edges }); reload(); }
      catch (err) { patchFailed(err); }
      return;
    }

    if (act === "unedge") {
      const [from, kind, to] = b.dataset.edge.split("|");
      const edges = (cat.edges || []).filter((x) => !(x.from === from && x.kind === kind && x.to === to));
      try { await patchList({ edges }); reload(); }
      catch (err) { patchFailed(err); }
      return;
    }

    if (act === "unexclude") {
      const [a, b2] = b.dataset.pair.split("|");
      // Both directions, because the row is one fact: taking away the one that was
      // drawn would leave the mirror, and the row would come straight back with
      // nothing to say why.
      const edges = (cat.edges || []).filter((x) => !(x.kind === "excludes"
        && ((x.from === a && x.to === b2) || (x.from === b2 && x.to === a))));
      try { await patchList({ edges }); reload(); }
      catch (err) { patchFailed(err); }
      return;
    }

    if (act === "unshare") {
      if (!canShare) return;
      const [type, refID] = b.dataset.ref.split("|");
      const members = (cat.members || []).filter(
        (m) => !((m.ref || {}).type === type && (m.ref || {}).id === refID));
      try { await patchList({ members }); reload(); }
      catch (err) { patchFailed(err); }
      return;
    }

    if (act === "publish") {
      const report = view.querySelector(".publish-report");
      report.innerHTML = "";
      b.disabled = true;
      try {
        const rel = await api("POST", `/api/v1/catalogs/${encodeURIComponent(id)}/releases`);
        toast(`Published ${rel.id}`);
        if (rel && Array.isArray(rel.warnings) && rel.warnings.length) {
          carriedWarnings = { catalog: id, warnings: rel.warnings };
        }
        reload();
      } catch (err) {
        // The refusal is the useful part: the server answers with every problem at
        // once, and a reader needs all of them, not the first.
        //
        // A refused publish is 422 with {"problems":[…]} and carries no "error" key,
        // which is the shape this page must read. Reading err.message instead showed
        // a card with an empty box under it — the screen said "not published" and
        // withheld the entire reason, which is the one thing its own comment above
        // says it must never do.
        report.innerHTML = refusalCard(err);
      } finally { b.disabled = false; }
    }
  }, { signal: viewListeners.signal });

  const shareNew = view.querySelector(".share-new");
  if (shareNew) {
    shareNew.addEventListener("submit", async (e) => {
      e.preventDefault();
      const f = new FormData(e.target);
      // One control or two, depending on whether the directory could be read.
      const who = f.get("who");
      const cut = who === null ? -1 : String(who).indexOf("|");
      const refType = who === null ? String(f.get("type") || "user") : String(who).slice(0, cut);
      const refID = who === null
        ? String(f.get("id") || "").trim()
        : String(who).slice(cut + 1);
      if (!refID) { toast("Somebody has to be chosen", "err"); return; }
      const members = [...(cat.members || []),
        { ref: { type: refType, id: refID }, role: f.get("role") }];
      try { await patchList({ members }); reload(); }
      catch (err) { patchFailed(err); }
    });
  }

  const edgeNew = view.querySelector(".edge-new");
  if (edgeNew) {
    edgeNew.addEventListener("submit", async (e) => {
      e.preventDefault();
      const f = new FormData(e.target);
      const from = f.get("from"), to = f.get("to"), kind = f.get("kind");
      if (from === to) { toast("A product cannot relate to itself", "err"); return; }
      const refused = referenceEdgeRefusal({ from, to, kind }, byID,
        (i) => textOf((byID[i] || {}).texts, langs, i));
      if (refused) { toast(refused, "err"); return; }
      const have = cat.edges || [];
      // An incompatibility is symmetric, so the mirror of one already recorded is
      // the same fact said backwards rather than a second one. Added anyway it
      // would draw one row, be removed as a pair, and leave whoever authored it
      // wondering where the other went.
      const already = have.some((e) => e.kind === kind
        && ((e.from === from && e.to === to)
          || (kind === "excludes" && e.from === to && e.to === from)));
      if (already) { toast("That is already recorded", "err"); return; }
      const edges = [...have, { from, to, kind }];
      try { await patchList({ edges }); reload(); }
      catch (err) { patchFailed(err); }
    });
  }

  function wireProductForm() {
    // The list of what publishing needs, kept current while the form is filled in.
    const pform = editor.querySelector(".product-form");
    // The kind reference hides the order fields and names those still filled
    // (ADR-0569). Wired before the publish list, so a button the note draws is
    // there by the time anything reads the form.
    if (pform) {
      const update = () => showReference(pform);
      pform.addEventListener("input", update);
      pform.addEventListener("change", update);
      pform.addEventListener("click", (e) => {
        if (!e.target.closest("[data-clear-order-fields]")) return;
        clearOrderFields(pform);
      });
      update();
    }
    const needsBox = editor.querySelector(".publish-needs");
    if (pform && needsBox) {
      const refresh = () => { needsBox.innerHTML = publishNeedsHTML(publishNeeds(pform)); };
      pform.addEventListener("input", refresh);
      pform.addEventListener("change", refresh);
      refresh();
      // An entry takes the reader to its field, opening the section it is folded in.
      needsBox.addEventListener("click", (e) => {
        const b = e.target.closest("[data-need-field]");
        if (!b) return;
        const d = pform.querySelector(`details.form-group[data-sec="${b.dataset.needSec}"]`);
        if (d) d.open = true;
        const f = b.dataset.needField ? pform.elements.namedItem(b.dataset.needField) : null;
        const el = f && f.focus ? f : null;
        if (el) { el.scrollIntoView({ block: "center" }); el.focus(); }
      });
    }

    // One more action row, appended for the reason a shape row is: nothing already
    // typed is lost, and the index comes from the rows that are there.
    const actGrid = editor.querySelector(".actgrid");
    const addAction = editor.querySelector("[data-add-action]");
    if (actGrid && addAction) {
      addAction.addEventListener("click", () => {
        const used = [...actGrid.querySelectorAll('input[name$="-key"]')]
          .map((i) => Number(/^act-(\d+)-key$/.exec(i.name)[1]));
        const next = used.length ? Math.max(...used) + 1 : 0;
        const holder = document.createElement("div");
        holder.innerHTML = actionRow({ key: "", message: "", effect: "change", triggers: [] },
          langs.length ? langs : [""], next);
        const row = holder.firstElementChild;
        actGrid.appendChild(row);
        row.querySelector("input").focus();
      });
    }
    // Choosing a lifecycle process pre-fills the two messages every lifecycle has,
    // named after the product, where nobody has written one yet (ADR-0429 §1).
    const lifeSel = pform && pform.elements.namedItem("lifecycleProcess");
    if (pform && lifeSel) {
      lifeSel.addEventListener("change", () => {
        const id = String((pform.elements.namedItem("id") || {}).value || "").trim();
        if (!lifeSel.value || !id) return;
        for (const [n, key] of [[0, "provision"], [1, "deprovision"]]) {
          const box = pform.elements.namedItem(`act-${n}-msg`);
          if (box && !box.value.trim()) box.value = `${id}.${key}`;
        }
        pform.dispatchEvent(new Event("input"));
      });
    }

    // One more row of shape boxes. Two blank ones are drawn with the grid, which
    // covers adding a shape to a product that has some; this is for the rest, and
    // it appends rather than re-rendering so that nothing already typed is lost.
    //
    // The index is taken from the rows that are there rather than counted up in a
    // variable: the form can be redrawn between presses, and a counter would then
    // reuse a number and make two rows write one shape.
    const grid = editor.querySelector(".vargrid");
    const addShape = editor.querySelector("[data-add-shape]");
    if (grid && addShape) {
      addShape.addEventListener("click", () => {
        const used = [...grid.querySelectorAll('input[name$="-id"]')]
          .map((i) => Number(/^var-(\d+)-id$/.exec(i.name)[1]));
        const next = used.length ? Math.max(...used) + 1 : 0;
        const ls = langs.length ? langs : [""];
        const row = document.createElement("div");
        row.className = "varrow";
        row.style.setProperty("--langs", String(ls.length));
        row.innerHTML = `<input name="var-${next}-id" autocomplete="off" spellcheck="false"
          placeholder="gross">${ls.map((l) => `<input name="var-${next}-${esc(l)}"
          autocomplete="off">`).join("")}`;
        grid.appendChild(row);
        row.querySelector("input").focus();
      });
    }

    editor.querySelector(".product-form").addEventListener("submit", async (e) => {
      e.preventDefault();
      const f = new FormData(e.target);
      const editing = e.target.dataset.editing;
      const pid = String(editing || f.get("id") || "").trim();
      if (!pid) { toast("A product needs an id", "err"); return; }

      // Which catalogue is responsible for this product afterwards.
      //
      // A product is referenced by catalogues and edited through exactly one
      // (ADR-0315), and the server treats a save naming a different home as a
      // deliberate ADOPTION — it checks that the caller may edit both sides and
      // moves it. This screen used to send the catalogue being viewed every time,
      // so opening a product from a catalogue that merely offers it and pressing
      // save took it away from whoever was responsible for it, silently, and with
      // the languages of the new home deciding which boxes were drawn from then on.
      //
      // So it is asked, and only when there is something to ask: a product with no
      // home yet is a new one, and a product already at home here has nothing to
      // move. Cancelling keeps the home rather than abandoning the save, because
      // the two are different decisions and the maintainer came here to edit.
      const was = byID[pid] || {};
      let home = id;
      if (was.homeCatalog && was.homeCatalog !== id) {
        home = window.confirm(
          `This product is maintained in ${was.homeCatalog}, not in this catalogue.\n\n`
          + "OK moves it here, so this catalogue's editors become responsible for it "
          + "and its boxes follow this catalogue's languages.\n\n"
          + "Cancel keeps it where it is and saves your changes anyway.")
          ? id
          : was.homeCatalog;
      }
      const body = productBody(f, {
        productID: pid, homeCatalog: home, langs, stored: was,
      });
      try {
        await api("POST", "/api/v1/catalog-products", body);
        // A new product is offered by the catalogue it was created in: creating one
        // that nothing offers is the likeliest way to lose work here. So it comes
        // straight after the record and before anything optional — whatever a later
        // step throws, the product is already where somebody will look for it.
        //
        // This is a second write, and it carries the catalogue's revision like every
        // other list write — so it has its own refusal, reported in its own words.
        // Letting the outer catch take it would tell somebody their *product* was
        // changed by a colleague, when the product saved fine and it is the
        // catalogue that moved; they would go looking for a conflict that is not
        // there, and never learn the product is stored but unoffered.
        if (!editing && !(cat.items || []).includes(pid)) {
          try {
            await patchList({ items: [...(cat.items || []), pid] });
          } catch (listErr) {
            if (listErr.status !== 409) throw listErr;
            toast(`The product was saved, but somebody else changed this catalogue ` +
              `meanwhile, so "${pid}" was not added to what it offers. Add it from ` +
              `the product list.`, "err");
            reload();
            return;
          }
        }
        // The picture is its own request, because it is bytes and the product is a
        // record. It goes last, after the record exists and after the catalogue
        // offers it: a product that was refused never acquires a picture, and
        // savePicture reports its own failures rather than raising them.
        //
        // That total-ness is not enough on its own, which is how this went wrong
        // once: the bag below is evaluated HERE, by the caller, before savePicture's
        // try block is entered. A name the caller cannot resolve throws from this
        // line, lands in the outer catch, and takes every step after it. Keeping
        // the step last means the only thing a throw here can still cost is the
        // picture — one upload, and visibly missing.
        // A bound product's picture is the content source's, and the picture routes
        // refuse to set or remove it; the form disables both controls, and this says
        // the same for whatever a browser still hands over.
        if (!was.contentSource) await savePicture({ api, apiBytes, toast }, pid, f);
        // Save & Publish freezes the catalogue straight after the product is stored,
        // so a change reaches the shop in one act rather than two screens. The save
        // stands either way: a refused publish is reported with every problem, on the
        // page the reload brings back, exactly where the Publish button reports its
        // own (refusalCard) — the product was saved, and saying only "not published"
        // would hide the one thing somebody needs to fix.
        if (e.submitter && e.submitter.dataset.publish === "yes") {
          try {
            const rel = await api("POST", `/api/v1/catalogs/${encodeURIComponent(id)}/releases`);
            toast(`Saved and published ${(rel && rel.id) || ""}`.trim());
            if (rel && Array.isArray(rel.warnings) && rel.warnings.length) {
              carriedWarnings = { catalog: id, warnings: rel.warnings };
            }
          } catch (pubErr) {
            carriedRefusal = { catalog: id, err: pubErr };
            toast("Saved, but the catalogue was not published — the reasons are below " +
              "the release list.", "err");
          }
          reload();
          return;
        }
        toast("Saved");
        reload();
      } catch (err) {
        // The server's refusal is written for a caller that can state a revision.
        // A person has none; they have a page that is out of date, so say the thing
        // they can act on and put the current record in front of them. reload()
        // returns to the catalogue rather than reopening this form, and the message
        // says so — telling somebody their form was refreshed when it was closed
        // sends them looking for a change that is not on the screen.
        //
        // Only the stale revision is that case. The same status also refuses a
        // product whose catalogue is maintained in another system, and a bound
        // product's supplied fields; those are not somebody else's edit, and
        // reloading would not change them, so the server's own sentence is shown.
        if (err.status === 409 && /changed since it was read/.test(err.message || "")) {
          toast("Somebody else changed this product while you were editing it. " +
            "Nothing was saved — the page now shows their version, so open the " +
            "product again and reapply your change.", "err");
          reload();
          return;
        }
        toast(err.message, "err");
      }
    });
  }
}

// ---------- Service level (ADR-0515) ----------
//
// A name and a delivery time in working days. The per-language names are drawn only
// for a catalogue with more than one language; a name in a language the catalogue
// does not declare survives a save made here, as the texts do.

// ---------- A reference's address (ADR-0569) ----------
//
// The https address a reference opens, and optionally one per declared language for
// a portal that keeps one address per language. The server refuses anything but an
// absolute https address and stores it normalised; an address for a language this
// catalogue does not declare survives a save made here, as the texts do.

function referenceField(ref, langs) {
  const v = ref || {};
  const per = langs.length > 1 ? `<span class="muted" style="display:block; margin:8px 0 6px">Per
      language, optional &mdash; leave a box empty and that language opens the address above.</span>
    ${langFields("ref-url", langs, v.urls, { placeholder: "https://…" })}` : "";
  return `<div class="field wide" data-reference>Portal address (only for a reference)
    <span class="muted" style="display:block; margin:2px 0 6px">Where the shop sends the reader
      of a reference: an absolute <code>https</code> address. The shop shows the host beside the
      link and opens it in a new window; Atlas never fetches it. Ignored for every other kind.</span>
    <input name="ref-url" value="${esc(v.url || "")}" autocomplete="off" spellcheck="false"
      placeholder="https://portal.example.org/">
    ${per}</div>`;
}

// REFERENCE_PROMISES are the fields publishing refuses on a reference, each with
// the words the form labels it by: the Console's copy of the server's promisedBy
// (api/catalog/reference.go), read off the body a save would post.
const REFERENCE_PROMISES = [
  ["provisionProcess", "Provisioned by", (b) => !!b.provisionProcess],
  ["deprovisionProcess", "Revoked by", (b) => !!b.deprovisionProcess],
  ["lifecycleProcess", "Lifecycle process", (b) => !!b.lifecycleProcess],
  ["actions", "Actions of the lifecycle process", (b) => (b.actions || []).length > 0],
  ["variants", "Orderable shapes", (b) => (b.variants || []).length > 0],
  ["approval", "Approval", (b) => !!b.approval && ((b.approval.kind && b.approval.kind !== "none") || !!b.approval.ref)],
  ["configForm", "Details the orderer fills in", (b) => !!b.configForm],
  ["targets", "Known in the target systems as", (b) => (b.targets || []).length > 0],
  ["maxDays", "How long the right may last", (b) => !!b.maxDays],
  ["multipleAllowed", "May be held more than once", (b) => !!b.multipleAllowed],
  ["commandedBy", "Applications whose processes may command it", (b) => (b.commandedBy || []).length > 0],
  ["orderableBy", "Applications whose processes may order it", (b) => (b.orderableBy || []).length > 0],
  ["eligible", "Who may receive it", (b) => (b.eligible || []).length > 0],
  ["price", "Cost", (b) => !!b.price],
  ["serviceLevel", "Service level", (b) => !!b.serviceLevel],
];

// referenceLeftovers names the order fields a body still fills although it is a
// reference — what a product brings along from an earlier kind. Empty for a body
// that is not a reference.
export function referenceLeftovers(body) {
  if (!body || body.kind !== "reference") return [];
  return REFERENCE_PROMISES.filter(([, , filled]) => filled(body)).map(([field, label]) => ({ field, label }));
}

// formLeftovers reads the leftovers off the form as it stands, through the same
// productBody a save posts, so the two cannot disagree about what is filled.
function formLeftovers(form) {
  const langs = [...form.querySelectorAll('[name^="t-"]')].map((el) => el.name.slice(2));
  return referenceLeftovers(productBody(new FormData(form), {
    productID: "", homeCatalog: "", langs, stored: {},
  }));
}

// referenceNeeds is what a reference needs to be published, in place of the
// lifecycle a product needs: an https address, and no order field left filled.
function referenceNeeds(form, val, firstName) {
  const left = formLeftovers(form);
  return [
    { sec: "shows", field: "id", what: "an id", ok: val("id") !== "" },
    { sec: "shows", field: firstName ? firstName.name : "", what: "a name in at least one language",
      ok: [...form.querySelectorAll('[name^="t-"]')].some((el) => el.value.trim() !== "") },
    { sec: "order", field: "state", what: "the state Active (a draft is saved but never published)",
      ok: val("state") === "active" },
    { sec: "filing", field: "ref-url", what: "an https address for the portal it leads to",
      ok: /^https:\/\/[^/\s]+/i.test(val("ref-url")) },
    { sec: "filing", field: "ref-url", what: "no order field left from an earlier kind",
      ok: left.length === 0 },
  ];
}

// showReference hides or shows the order fields with the kind, and says which of
// them still hold a value while they are hidden, with a button that empties them.
// It never empties them by itself: a kind chosen by mistake and chosen back must
// find the product as it was.
export function showReference(form) {
  if (!form) return;
  const kindEl = form.elements.namedItem("kind");
  const isRef = !!kindEl && kindEl.value === "reference";
  for (const box of form.querySelectorAll(".order-only, [data-order-only]")) box.hidden = isRef;
  const note = form.querySelector(".reference-leftovers");
  if (!note) return;
  const left = isRef ? formLeftovers(form) : [];
  note.hidden = left.length === 0;
  note.innerHTML = left.length === 0 ? "" : `<p class="publish-needs-head">This reference still
      carries ${left.length === 1 ? "an order field" : `${left.length} order fields`} from an earlier
      kind, hidden while it is a reference and refused when it is published:</p>
    <ul>${left.map((l) => `<li>${esc(l.label)}</li>`).join("")}</ul>
    <button type="button" class="btn ghost small" data-clear-order-fields>Clear these fields</button>`;
}

// clearOrderFields empties every control the kind reference hides — the one way the
// order fields are cleared, and only because somebody pressed the button for it.
export function clearOrderFields(form) {
  for (const box of form.querySelectorAll(".order-only, [data-order-only]")) {
    for (const el of box.querySelectorAll("input, select, textarea")) {
      if (el.type === "checkbox" || el.type === "radio") el.checked = false;
      else if (el.type === "file") continue;
      else if (el.tagName === "SELECT") {
        const none = [...el.options].find((o) => o.value === "none") || [...el.options].find((o) => o.value === "");
        el.value = none ? none.value : "";
      } else if (el.name === "maxDays") el.value = "0";
      else el.value = "";
    }
  }
  const akind = form.elements.namedItem("akind");
  if (akind) akind.dispatchEvent(new Event("change", { bubbles: true }));
  form.dispatchEvent(new Event("input", { bubbles: true }));
}

// referenceFrom reads the address back, and only for a reference. An empty address
// is sent as typed, so the publish refuses it with its reason instead of this form
// dropping the reference silently.
export function referenceFrom(f, langs, was) {
  if (f.get("kind") !== "reference") return undefined;
  const urls = { ...((was && was.urls) || {}) };
  if (langs.length > 1) {
    for (const l of langs) {
      const val = String(f.get(`ref-url-${l}`) || "").trim();
      if (val) urls[l] = val; else delete urls[l];
    }
  }
  const out = { url: String(f.get("ref-url") || "").trim() };
  if (Object.keys(urls).length) out.urls = urls;
  return out;
}

function serviceLevelField(sl, langs) {
  const v = sl || {};
  const names = langs.length > 1 ? langs.map((l) => `<label class="field">${esc(t("product.serviceLevel.nameIn", { lang: l }))}
      <input name="sl-${esc(l)}" value="${esc((v.nameTexts || {})[l] || "")}" autocomplete="off"></label>`).join("") : "";
  return `<div class="field wide" data-service-level>${esc(t("product.serviceLevel.title"))}
    <span class="muted" style="display:block; margin:2px 0 6px">${esc(t("product.serviceLevel.hint"))}</span>
    <div class="sl-row">
      <label class="field">${esc(t("product.serviceLevel.name"))}
        <input name="slName" value="${esc(v.name || "")}" autocomplete="off" placeholder="Standard"></label>
      <label class="field">${esc(t("product.serviceLevel.days"))}
        <input name="slDays" type="number" min="1" max="365" step="1" value="${v.deliveryDays || ""}"></label>
      ${names}
    </div></div>`;
}

// serviceLevelFrom reads the fields back. No name and no days is no service level;
// anything else is sent as typed, so a half-filled one is refused by the publish
// with its reason rather than silently dropped here.
export function serviceLevelFrom(f, langs, was) {
  const name = String(f.get("slName") || "").trim();
  const daysRaw = String(f.get("slDays") || "").trim();
  if (!name && !daysRaw) return undefined;
  const nameTexts = { ...((was && was.nameTexts) || {}) };
  if (langs.length > 1) {
    for (const l of langs) {
      const val = String(f.get(`sl-${l}`) || "").trim();
      if (val) nameTexts[l] = val; else delete nameTexts[l];
    }
  }
  const out = { name, deliveryDays: daysRaw ? Number(daysRaw) : 0 };
  if (Object.keys(nameTexts).length) out.nameTexts = nameTexts;
  return out;
}

// ---------- Customer responsibles (ADR-0515) ----------
//
// The groups whose members read the organisation dashboard of this catalogue's
// audience, by name. A grant of access to names, so it is the owner's and an
// administrator's to give, as sharing is; an editor sees who holds it and no form.

function reportingSummary(cat) {
  const n = (cat.reportingGroups || []).length;
  return n ? t("catalog.reporting.some", { n }) : t("catalog.reporting.none");
}

function reportingBody(cat, dir, can) {
  const chosen = cat.reportingGroups || [];
  if (!can) {
    return `<div class="card"><p class="muted" style="margin:0">${chosen.length
      ? esc(chosen.map((g) => nameOfPrincipal(dir, g)).join(", ")) : esc(t("catalog.reporting.none"))}</p>
      <p class="muted" style="margin:6px 0 0">${esc(t("catalog.reporting.ownerOnly"))}</p></div>`;
  }
  const have = new Set(chosen);
  const field = dir === null
    ? `<label class="field">${esc(t("catalog.reporting.ids"))}
        <input name="rgroups-raw" value="${esc(chosen.join(", "))}" autocomplete="off"></label>`
    : (() => {
      const choices = groupChoices(dir);
      const orphans = chosen.filter((id) => !choices.some((g) => g.id === id)).map((id) => ({ id, name: id }));
      const boxes = [...choices, ...orphans];
      if (!boxes.length) return `<p class="muted">${esc(t("catalog.reporting.noGroups"))}</p>`;
      return `<div class="audience-boxes" style="display:grid; gap:4px; margin-top:6px">
        ${boxes.map((g) => `<label style="display:flex; gap:6px; align-items:center; font-weight:400">
          <input type="checkbox" name="rgroups" value="${esc(g.id)}"${have.has(g.id) ? " checked" : ""}>
          <span>${esc(g.name)}</span></label>`).join("")}</div>`;
    })();
  return `<div class="card"><form class="cat-reporting">
    <p class="muted" style="margin:0 0 8px">${esc(t("catalog.reporting.hint"))}</p>
    ${field}
    <button class="btn" type="submit" style="margin-top:10px">${esc(t("catalog.reporting.save"))}</button>
  </form></div>`;
}

// reportingFrom reads whichever control was drawn, as audienceFrom does.
export const reportingFrom = (f) =>
  f.get("rgroups-raw") === null ? f.getAll("rgroups").map(String) : list(f.get("rgroups-raw"));

function wireReporting({ api, toast, view }, cat, reload) {
  const form = view.querySelector(".cat-reporting");
  if (!form) return;
  form.addEventListener("submit", async (e) => {
    e.preventDefault();
    try {
      await api("PATCH", `/api/v1/catalogs/${encodeURIComponent(cat.id)}`,
        { reportingGroups: reportingFrom(new FormData(form)), revision: cat.revision });
      toast(t("catalog.reporting.saved"));
      reload();
    } catch (err) { toast(err.message, "err"); }
  });
}
