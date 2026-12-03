// table.js — a shared, buildless enhancer that gives any already-rendered <table>
// click-to-sort column headers and an Excel-style per-column filter row beneath the
// header (ADR-0012: vanilla JS, no framework, no third-party table library). It
// replaces the one-off sort/filter code each view used to hand-roll, so every table
// in the UI behaves the same way.
//
// The filter row is a list's own search, and shown with the list
// (ADR-0286): a view does not build a search box over a
// table it owns, and a table that is *not* a list — a grid of inputs, an editing
// surface, a matrix — carries `no-enhance` instead of being enhanced.
//
// It is DOM-driven on purpose: a view keeps rendering its own rich row markup (links,
// badges, buttons) and simply calls enhanceTable(tableEl, opts) once after building
// the table. The helper reads each row's cells to sort and filter them. When a cell's
// visible text isn't what you want to sort or filter on — a formatted date, a number
// wrapped in a badge — put the raw value in a `data-sort` (and/or `data-filter`)
// attribute on that <td>, and the helper uses it instead of the text.
//
// opts:
//   key      — stable id; when set, the chosen sort column/direction and whether the
//              filter row is collapsed persist in localStorage, so both survive a
//              refresh or navigating away and back.
//   columns  — optional array aligned to the header cells. Each entry may set
//              { sort:false } to make a column unsortable, { filter:false } to drop
//              its filter input, or { type:"number"|"text" } to force the comparator.
//              A header cell with no text (an actions column) is skipped automatically.
//
// A view that renders a collapsible detail row beneath a data row — an expanded JSON
// value, a worker's log — marks it `data-dt-detail`. Such a row is not data: the helper
// never sorts it on its own, never opens it, and only hides it along with the row it
// belongs to when a filter removes that row. Whether it is open stays the view's to say.
//
// A view that splits its rows into groups under heading rows marks each heading
// `data-dt-group`. A heading is not data either: it keeps its place, the rows under it
// sort among themselves and never past the next heading, and while a filter is set a
// heading whose rows the filter all removed goes with them. A heading with no rows of
// its own — a section title, or a note that a group is empty — always stays. While any
// filter is set the table carries `dt-filtered`, so a view can show a match it would
// otherwise keep folded away.
//
// After every pass — a term typed, a box emptied by its cross or by Escape, the rows
// rebuilt — the table fires a `dt-apply` event whose detail carries `filters`, the
// terms per column as they were matched (trimmed, lower-cased, "" for none). A view
// that searches more inside a cell than the cell shows — the catalogue list matches
// a catalogue's products by name and lists the ones that matched — draws that from
// the event rather than from the input's own events, which a cleared box never fires.

import { t } from "./i18n.js";

export function enhanceTable(table, opts = {}) {
  if (!table || table.dataset.dtEnhanced === "1") return;
  const thead = table.tHead;
  const tbody = table.tBodies[0];
  if (!thead || !thead.rows.length || !tbody) return;
  const headRow = thead.rows[0];
  const ths = [...headRow.cells];
  const cols = ths.map((th, i) => {
    const c = (opts.columns && opts.columns[i]) || {};
    const empty = th.textContent.trim() === "" && c.sort === undefined && c.filter === undefined;
    return {
      sortable: c.sort !== false && !empty,
      filterable: c.filter !== false && !empty,
      type: c.type || null,
      label: th.textContent.trim(),
    };
  });
  table.dataset.dtEnhanced = "1";

  const KEY = opts.key ? "atlas.dt." + opts.key : null;
  let sort = { col: -1, dir: "asc" };
  // The filter row is part of the list, not a mode to discover: a list opens with its
  // boxes showing, so the way to search it is the first thing on screen rather than
  // something behind an icon (ADR-0286). The funnel still
  // takes it away for anyone who wants the vertical space back, and a keyed table
  // remembers that choice like it remembers its sort column — a table with no key opens
  // showing them every time.
  let filtersOpen = true;
  if (KEY) {
    try {
      const s = JSON.parse(localStorage.getItem(KEY));
      if (s && typeof s.col === "number") sort = { col: s.col, dir: s.dir };
      if (s && typeof s.open === "boolean") filtersOpen = s.open;
    } catch { /* ignore */ }
  }
  const saveState = () => {
    if (!KEY) return;
    try { localStorage.setItem(KEY, JSON.stringify({ col: sort.col, dir: sort.dir, open: filtersOpen })); } catch { /* ignore */ }
  };

  // Clickable sort headers: a small indicator shows the active column/direction. Text
  // columns default to A→Z, numeric columns to high→low, and clicking again toggles.
  ths.forEach((th, i) => {
    if (!cols[i].sortable) return;
    th.classList.add("dt-sortable");
    if (!th.querySelector(".dt-ind")) {
      const ind = document.createElement("span");
      ind.className = "dt-ind";
      th.appendChild(ind);
    }
    th.addEventListener("click", () => {
      if (sort.col === i) sort.dir = sort.dir === "asc" ? "desc" : "asc";
      else sort = { col: i, dir: cols[i].type === "number" ? "desc" : "asc" };
      saveState();
      apply();
    });
  });

  // A filter row under the header, one text input per filterable column. The inputs
  // live in the (view-owned-but-stable) header, so their values survive a tbody
  // refresh; the helper re-applies them whenever the rows are rebuilt.
  //
  // A box with a term carries a small cross at its trailing edge that empties it, and
  // Escape does the same from the keyboard. The cross sits at the box's end rather than
  // after the typed text: it stays where the hand learned to find it however long the
  // term is, and it is not where a click goes to put the caret behind the text. It is
  // out of the tab order — Escape is the keyboard's way, and a second stop per column
  // would double the Tab presses across the row.
  const frow = document.createElement("tr");
  frow.className = "dt-filter-row";
  ths.forEach((th, i) => {
    const cell = document.createElement("th");
    cell.className = "dt-filter-cell";
    if (cols[i].filterable) {
      const column = cols[i].label || t("table.column", { n: i + 1 });
      const box = document.createElement("span");
      box.className = "dt-filter-box";
      const inp = document.createElement("input");
      inp.type = "text";
      inp.className = "dt-filter";
      inp.placeholder = t("table.filter");
      inp.setAttribute("aria-label", t("table.filterBy", { column }));
      inp.addEventListener("input", apply);
      const clear = document.createElement("button");
      clear.type = "button";
      clear.className = "dt-filter-clear";
      clear.tabIndex = -1;
      clear.hidden = true;
      clear.title = t("table.clearFilter");
      clear.setAttribute("aria-label", t("table.clearFilterOf", { column }));
      clear.innerHTML = '<svg width="8" height="8" viewBox="0 0 8 8" fill="none" stroke="currentColor" stroke-width="1.3" stroke-linecap="round" aria-hidden="true"><path d="M1 1l6 6M7 1L1 7"/></svg>';
      const empty = () => { inp.value = ""; apply(); };
      // Keep the focus in the box through the press, so the caret is still there for
      // the next term once the old one is gone.
      clear.addEventListener("mousedown", (e) => e.preventDefault());
      clear.addEventListener("click", () => { empty(); inp.focus(); });
      // Escape empties a box that has a term and stops there, so a dialog around the
      // list does not close on the same press; an empty box lets it through.
      inp.addEventListener("keydown", (e) => {
        if (e.key !== "Escape" || inp.value === "") return;
        e.preventDefault();
        e.stopPropagation();
        empty();
      });
      box.append(inp, clear);
      cell.appendChild(box);
    }
    frow.appendChild(cell);
  });
  thead.appendChild(frow);

  // A small funnel toggle in the header collapses the filter row and brings it back,
  // for a list where the vertical space matters more than the search. The funnel stays
  // highlighted while any filter is set, so a collapsed-but-active filter is never a
  // mystery. It sits in the trailing actions column when there is one (right-aligned,
  // out of the way), else before the first header's label.
  const funnel = document.createElement("button");
  funnel.type = "button";
  funnel.className = "dt-filter-toggle";
  funnel.title = t("table.toggleFilters");
  funnel.setAttribute("aria-label", t("table.toggleFilters"));
  funnel.setAttribute("aria-expanded", filtersOpen ? "true" : "false");
  funnel.innerHTML = '<svg width="13" height="13" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><path d="M1.8 2.5h12.4L9.3 8.6v4.4l-2.6 1.3V8.6L1.8 2.5Z"/></svg>';
  funnel.addEventListener("click", (e) => {
    e.stopPropagation();
    filtersOpen = table.classList.toggle("dt-filters-open");
    funnel.setAttribute("aria-expanded", filtersOpen ? "true" : "false");
    saveState();
    if (filtersOpen) { const first = frow.querySelector(".dt-filter"); if (first) first.focus(); }
  });
  const lastI = ths.length - 1;
  if (ths[lastI] && ths[lastI].textContent.trim() === "" && !cols[lastI].sortable) {
    ths[lastI].classList.add("dt-toggle-cell");
    ths[lastI].appendChild(funnel);
  } else {
    ths[0].classList.add("dt-toggle-host");
    ths[0].insertBefore(funnel, ths[0].firstChild);
  }
  table.classList.toggle("dt-filters-open", filtersOpen);

  // The comparable/filterable value of a cell: a data-sort/data-filter override wins,
  // else the rendered text. forSort prefers data-sort; filtering prefers data-filter.
  const cellVal = (row, i, forSort) => {
    const cell = row.cells[i];
    if (!cell) return "";
    const raw = forSort
      ? (cell.dataset.sort != null ? cell.dataset.sort : (cell.dataset.filter != null ? cell.dataset.filter : cell.textContent))
      : (cell.dataset.filter != null ? cell.dataset.filter : cell.textContent);
    return (raw || "").trim();
  };
  const isNumeric = (s) => s !== "" && !isNaN(parseFloat(s)) && /^[-+]?[\d.,]+([eE][-+]?\d+)?$/.test(s.replace(/\s/g, ""));

  let obs;
  function apply() {
    if (obs) obs.disconnect(); // our own reordering must not re-trigger apply
    try {
      const filters = [...frow.cells].map((c) => {
        const inp = c.querySelector(".dt-filter");
        if (!inp) return "";
        c.querySelector(".dt-filter-clear").hidden = inp.value === "";
        return inp.value.trim().toLowerCase();
      });
      const active = filters.some(Boolean);
      funnel.classList.toggle("dt-has-filters", active);
      // A detail row (data-dt-detail) is not a row of the table's own data: it belongs to
      // the data row above it, and whether it is open is the *view's* business, not ours.
      // Owning its `hidden` would force every collapsible detail open — this ran on every
      // navigation and again on every tbody rewrite, so a view could not keep one closed.
      table.classList.toggle("dt-filtered", active);
      // The rows fall into segments, one per group heading (data-dt-group) and one
      // before the first; a table without headings is a single segment.
      const detailsOf = new Map();
      const segments = [{ head: null, rows: [] }];
      let owner = null;
      for (const r of tbody.rows) {
        if (r.dataset.dtEmpty) continue;
        if (r.hasAttribute("data-dt-group")) { segments.push({ head: r, rows: [] }); owner = null; continue; }
        if (r.hasAttribute("data-dt-detail")) { if (owner) detailsOf.get(owner).push(r); }
        else { owner = r; detailsOf.set(r, []); segments[segments.length - 1].rows.push(r); }
      }
      const rows = [...detailsOf.keys()];
      let visible = 0;
      for (const seg of segments) {
        let segVisible = 0;
        for (const r of seg.rows) {
          let show = true;
          if (active) {
            for (let i = 0; i < filters.length; i++) {
              if (filters[i] && !cellVal(r, i, false).toLowerCase().includes(filters[i])) { show = false; break; }
            }
          }
          r.hidden = !show;
          // A detail of a row the filter removed goes with it; one whose row stays is left
          // exactly as the view has it, open or closed.
          if (!show) for (const d of detailsOf.get(r)) d.hidden = true;
          if (show) segVisible++;
        }
        if (seg.head) seg.head.hidden = active && seg.rows.length > 0 && segVisible === 0;
        visible += segVisible;
      }

      if (sort.col >= 0 && cols[sort.col] && cols[sort.col].sortable) {
        const dir = sort.dir === "asc" ? 1 : -1;
        const forceNum = cols[sort.col].type === "number";
        const byCol = (a, b) => {
          const va = cellVal(a, sort.col, true), vb = cellVal(b, sort.col, true);
          let c;
          if (forceNum || (isNumeric(va) && isNumeric(vb))) c = parseFloat(va) - parseFloat(vb);
          else c = va.localeCompare(vb, undefined, { numeric: true, sensitivity: "base" });
          return c * dir;
        };
        // Each segment sorts within itself, under its own heading. A detail row travels
        // with the row it details, or sorting scatters it under a stranger.
        for (const seg of segments) {
          if (seg.head) tbody.appendChild(seg.head);
          for (const r of seg.rows.slice().sort(byCol)) {
            tbody.appendChild(r);
            for (const d of detailsOf.get(r)) tbody.appendChild(d);
          }
        }
      }

      ths.forEach((th, i) => {
        const ind = th.querySelector(".dt-ind");
        if (!ind) return;
        if (i === sort.col) {
          ind.textContent = sort.dir === "asc" ? "▲" : "▼";
          th.setAttribute("aria-sort", sort.dir === "asc" ? "ascending" : "descending");
        } else {
          ind.textContent = "";
          th.removeAttribute("aria-sort");
        }
      });

      // A "no matches" row when active filters hide everything (but there were rows).
      let empty = tbody.querySelector("tr[data-dt-empty]");
      if (active && visible === 0 && rows.length > 0) {
        if (!empty) {
          empty = document.createElement("tr");
          empty.dataset.dtEmpty = "1";
          const td = document.createElement("td");
          td.colSpan = ths.length;
          td.className = "empty";
          td.textContent = t("table.noMatch");
          empty.appendChild(td);
        }
        empty.hidden = false;
        tbody.appendChild(empty);
      } else if (empty) {
        empty.hidden = true;
      }
    } finally {
      if (obs) obs.observe(tbody, { childList: true });
    }
    // After the observer is back: what a listener changes inside a cell is not a
    // change to the rows, and the observer watches only the rows.
    table.dispatchEvent(new CustomEvent("dt-apply", { detail: { filters: currentFilters() } }));
  }

  function currentFilters() {
    return [...frow.cells].map((c) => {
      const inp = c.querySelector(".dt-filter");
      return inp ? inp.value.trim().toLowerCase() : "";
    });
  }

  // Re-apply the current sort and filters whenever the view rebuilds its rows (a
  // refresh or a live poll replaces the tbody contents).
  obs = new MutationObserver(() => apply());
  apply();
}
