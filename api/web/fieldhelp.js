// The info button beside a field's label: a small "i" that opens a short note on what
// the field wants — what to enter, in which form, an example — and, where the note
// cannot say it all, a link to the handbook card that does.
//
// One module because the same question is asked on every form that configures a Worker:
// the Modeler's Implement panel (what a task states) and the Console's Worker dialogs
// (what the server holds). A help pattern written twice is two patterns, and the next
// form would invent a third.
//
// The note is in the DOM from the start, hidden, rather than built on click: a search of
// the panel's text and a test reading it see what the reader would see, and the button
// only toggles it. It sits inside the field's label, so the label must name its control
// with `for` — otherwise the button, being the first labelable element, becomes the
// control the label describes and clicking the caption focuses the button instead of
// the input.

import { t } from "./i18n.js";

const esc = (s) => String(s).replace(/[&<>"']/g, (c) =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

let seq = 0;

// fieldInfoHTML renders the button and its hidden note. `text` is plain text and is
// escaped; `html` is static module markup (the Worker setup lines), never a value from a
// model, a record or a request. `href` adds the handbook link. Nothing to say renders
// nothing, so a caller can pass an absent hint without checking.
export function fieldInfoHTML({ text, html, href } = {}) {
  if (!text && !html) return "";
  installFieldInfo();
  const id = `field-info-${++seq}`;
  const body = html || esc(text);
  const link = href
    ? ` <a class="field-info-link" href="${esc(href)}" target="_blank" rel="noopener">${esc(t("fieldHelp.handbook"))} <span aria-hidden="true">&#8599;</span></a>`
    : "";
  return `<button type="button" class="field-info" aria-label="${esc(t("fieldHelp.label"))}" title="${esc(t("fieldHelp.label"))}" aria-expanded="false" aria-controls="${id}">i</button><span class="field-info-pop" id="${id}" hidden>${body}${link}</span>`;
}

// setOpen shows or hides one note and keeps its button's state in step.
function setOpen(btn, open) {
  const pop = btn.ownerDocument.getElementById(btn.getAttribute("aria-controls"));
  if (!pop) return;
  pop.hidden = !open;
  btn.setAttribute("aria-expanded", open ? "true" : "false");
}

function closeAll(doc, except) {
  doc.querySelectorAll('.field-info[aria-expanded="true"]').forEach((b) => { if (b !== except) setOpen(b, false); });
}

let installed = false;

// installFieldInfo wires every button on the page with one listener, installed the first
// time a button is rendered. The forms re-render their fields on every change of kind or
// operation, so wiring each button would mean wiring it again after every render.
// Capture phase, because several panels stop click propagation for their own reasons,
// and a note that cannot open there is worse than none.
export function installFieldInfo(doc = typeof document === "undefined" ? null : document) {
  if (installed || !doc) return;
  installed = true;
  doc.addEventListener("click", (e) => {
    const target = e.target instanceof Element ? e.target : null;
    const btn = target && target.closest(".field-info");
    if (btn) {
      // Inside a label a click would also be forwarded to the labelled control.
      e.preventDefault();
      const open = btn.getAttribute("aria-expanded") !== "true";
      closeAll(doc, btn);
      setOpen(btn, open);
      return;
    }
    // A click inside an open note (selecting text, following the link) keeps it open.
    if (target && target.closest(".field-info-pop")) return;
    closeAll(doc, null);
  }, true);
  doc.addEventListener("keydown", (e) => {
    if (e.key !== "Escape") return;
    const open = doc.querySelector('.field-info[aria-expanded="true"]');
    if (!open) return;
    closeAll(doc, null);
    open.focus();
  }, true);
}
