# ADR-DRAFT: Ready-made looks are token-only palettes, chosen for the organisation

- **Status:** Proposed
- **Implementation:** Partial
- **Date:** 2026-12-07
- **Deciders:** atlas maintainers (requested 2026-12-07: show atlas in different themes, following what orbithek does, without breaking any editor)
- **Open question:** Whether a look should also be offered as a personal choice, beside light and dark, rather than only for the whole organisation
- **Question checked:** 2026-12

Milestones S (single-binary server and web UI) and A (Modeler and authoring
experience).

## Context and problem statement

Two things decide how the Console is drawn today. The organisation sets one **brand
accent** ([ADR-0113](0113-org-wide-ui-theme.md)); each person chooses an
**appearance** — light, dark, following the system, or the cockpit skin
([ADR-0507](0507-ui-appearance-modes.md), [ADR-0509](0509-cockpit-appearance-skin.md)).
Everything else — the page and surface colours, the borders, the greys of the text,
the radius of a card — is the one stock palette in `api/web/app.css`.

An organisation that wants the Console to look different beyond one colour has
nothing to choose from. orbithek, which shares the Console's visual language, ships
ready-made themes for this (its ADR-0085): one stylesheet per theme, embedded in the
binary, chosen by name in the corporate design, applied under the administrator's own
colours. Its themes restyle components by class name — bars, buttons, fields,
headings — and bring fonts; its record accepts that "a change to the markup can leave
a theme partly applied until it is adjusted".

That trade-off does not carry over unchanged. The Console embeds four vendored
editors — bpmn-js, dmn-js, form-js with its playground, and the code editors — whose
markup is not ours, whose layout measures text, and which were made to follow the
dark appearance through a small number of token bridges rather than a fork. A theme
that reaches into components can cover a context pad, shift a palette entry or change
the width a label was measured at, and would have to be re-verified against every
editor on every vendor upgrade.

How does an organisation get a distinctly different look in one step, without any
look being able to break an editor?

## Decision drivers

- No look can break or misdraw an editor, and that is guaranteed by construction and
  held by tests, not by having looked at each one once.
- One step for an administrator; nobody writes CSS.
- The brand accent stays the organisation's and wins over a look; light or dark stays
  the person's (ADR-0113, ADR-0507).
- Every colour claim is measured against WCAG 2.1, as ADR-0507 requires.
- Buildless, nothing fetched from elsewhere ([ADR-0012](0012-web-ui-app-shell.md)).
- Today's installations look exactly as they do until somebody chooses a look.
- Display-only: no workflow state, no engine path.

## Considered options

1. **Component-level theme stylesheets, as orbithek has them** — one sheet per theme,
   free to restyle any selector and to bring fonts.
2. **Token-only looks** — a look is a pair of custom-property blocks, light and dark,
   answering the palette tokens `app.css` already declares, selected by an attribute
   on the document root.
3. **More accent presets only** — keep one colour as the whole of theming.
4. **A free-form stylesheet an administrator uploads.**

## Decision outcome

Chosen option: **2 — token-only looks**, because it is the only one in which "no
editor breaks" follows from what a look *is*. The dark appearance already proved that
the whole Console and all four editors can be repainted through tokens; a look that
may only answer those tokens rides the same, already verified bridges.

- **What a look is.** Two blocks in `api/web/looks.css`:
  `:root[data-look="<id>"]:not([data-appearance="cockpit"])` (light) and
  `:root[data-look="<id>"][data-appearance="dark"]` (dark). Custom properties only —
  no component selector, no at-rule, no `url()`, no `!important`, and only tokens
  `app.css`'s palette declares. In practice a look sets the page, surface, border and
  text colours, the diagram canvas, an accent, the card radius and the card shadow.
- **Six looks ship:** Ocean, Forest, Sunset, Berry, Swiss and Capacity — the palettes
  of orbithek's themes of the same names, adjusted where the measurements below
  required it. orbithek's Night is not carried over, because here dark is the
  person's choice and every look answers it; Comic and Sketch are not, because they
  consist of exactly what a token-only look may not do.
- **Whose choice.** The organisation's, like the accent: stored beside it in
  `settings/theme.json` as `look`, served by the public
  `GET /api/v1/settings/theme`, set by the admin-gated `PUT`. A `PUT` changes the
  fields it names and keeps the others, so the colour and the look are set by
  separate controls and a client written before looks existed does not drop the look.
  `""` clears one field; `DELETE` clears both. An unknown name is refused.
- **Order of precedence.** The stock palette, then the look, then the organisation's
  accent (applied inline by `theme.js`, so it outranks a look's accent). The
  appearance is orthogonal: every look has a light and a dark palette; the cockpit is
  a skin of its own and takes no look.
- **First paint.** The look's name is cached with the accent (`atlas.theme`) and the
  inline bootstrap in `index.html` writes `data-look` before the body is parsed.
- **Measured, not judged.** `TestLooksKeepTheConsoleReadable` computes, for every
  look in both appearances, the WCAG 2.1 contrast of each pairing the Console sets
  text or a mark in. Each must reach 4.5:1 (text) or 3:1 (marks), or the ratio the
  stock Console has for that pairing where that is lower: a look is never harder to
  read than the Console it replaces. A light look stays a light page and a dark
  surface is never lighter than the stock dark one, which keeps the brand-colour
  tone `theme.js` derives for dark (accentOnDark) valid under every look.
- **One list.** The server's list, the stylesheet's blocks and the settings card's
  previews are held together by `TestLooksAreOneList`.

### Scale-out readiness

The look is design-time operator configuration in the settings sidecar, exactly as
the accent is: it is not partition state, takes no part in routing, is not written
to the log and is read by no engine path. It lives where ADR-0113's record already
lives and moves with it under any future placement of the settings store. The
read-modify-write of the `PUT` runs as one step on the API run loop.

### Consequences

- **Positive:** a different look is one click, in light and dark; the brand colour
  and each person's appearance keep working over it; no editor can be disturbed by a
  look, and a vendor upgrade needs no per-look check.
- **Positive:** verifying the looks in the form editor showed that its frame — the
  section heads, the Download and Embed buttons and the two JSON panes — was unreadable
  in the *stock* dark appearance. That bridge is added with this change, for dark and
  cockpit, with or without a look.
- **Negative / trade-offs accepted:** a look changes colours, one radius and one
  shadow — not typefaces, not the shape of a button, not the layout. It is visibly
  less than orbithek's themes. Most radii and all font stacks in `app.css` are still
  written out rather than read from a token (the palette's own comment on
  `--font-sans` says so); each one moved onto a token becomes something a look can
  set, without changing this decision.
- **Negative / trade-offs accepted:** in the light appearance the vendored editors
  keep their own white panels and neutral greys, so on a tinted look the properties
  panel and the palettes stay neutral. That is the stock behaviour and it is legible;
  it is not the look's colour.
- **Negative / trade-offs accepted:** the public pages (public form, answer and
  password pages, OAuth consent) and the portal declare their own token sets and do
  not link `looks.css`; they keep the stock palette with the organisation's accent.
  The portal has its own theme per catalogue
  ([ADR-0316](0316-portal-theme-per-catalogue.md)). With a look and no brand colour,
  those pages therefore show the stock accent, not the look's.
- **Follow-ups / risks to watch:** a palette token added to `app.css` is not
  automatically answered by the looks; it falls back to the stock light or dark value,
  which the contrast test measures against each look's surfaces only for the pairings
  it lists.

## Pros and cons of the options

### Option 1: component-level theme stylesheets

Strongest form: this is what makes a theme a theme — orbithek's Comic and Swiss are
recognisable precisely because they change outlines, shadows, fonts and bars, and
orbithek has shipped nine of them.

- Good: far more distinct looks.
- Bad: every selector a theme writes is a dependency on markup, much of it vendored.
  The failure the request names — an editor that no longer draws or works correctly —
  is reachable from any rule, and only a per-theme, per-editor check on every change
  could rule it out. A font changes text metrics the canvases lay out with.

### Option 2: token-only looks

- Good: safety is structural and test-held; the dark bridges are reused, not
  duplicated.
- Bad: less expressive, see the trade-offs above.

### Option 3: more accent presets

Strongest form: no new mechanism at all.

- Bad: it does not answer the request; an accent tints, it does not change the page.

### Option 4: an uploaded stylesheet

Strongest form: unlimited freedom for whoever needs it, as orbithek's own stylesheet
offers.

- Bad: it is option 1's risk without the product's review, on a surface that is
  served to every browser before login.

## Links

- extends [ADR-0113](0113-org-wide-ui-theme.md) (the org-wide theme record gains `look`)
- relates to [ADR-0507](0507-ui-appearance-modes.md) and
  [ADR-0509](0509-cockpit-appearance-skin.md) (appearance stays personal; the cockpit
  takes no look), [ADR-0263](0263-form-runtime-brand-theming.md) (the form runtime
  follows through the same tokens), [ADR-0316](0316-portal-theme-per-catalogue.md)
  (the portal keeps its own theme)
- modelled on orbithek's ADR-0085 (ready-made themes) and ADR-0213 (the Capacity theme)
