# ADR-DRAFT: A catalogue's own page is a row of tabs, and the tab open is in its address

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-03
- **Deciders:** pblumer (maintainer; asked on 2026-12-03 for the catalogue page's numbered topics to be drawn as tabs in the order of the page, chose the variant with the settings as one tab of their own set apart, and asked for the tab in the address)

## Context and problem statement

A catalogue's own page (`catalog-admin.js` `viewCatalogDetail`) was a column of sections:
four numbered steps — Products, Descriptions, Assemble, Publish — and below them, under
the heading *Settings and maintenance*, six more: what the catalogue is, how it looks,
who maintains it, reporting, export and import, and the purge for an administrator.
ADR-0505 (amendment of 2026-11-02) made each a `fold-topic` that starts folded, and the
browser remembered which ones a maintainer kept open.

The page is read one step at a time, and the folds served that: a maintainer opened the
step at hand. But a step that is open stays open, so after a while the page is a long
column again, and moving from one step to the next means scrolling past the open ones
or folding them by hand. Nor could a link lead to a step: an address named the
catalogue, or one product in it, and nothing in between.

## Decision drivers

- One step on screen at a time, without the maintainer having to fold the others away.
- The order a catalogue is filled stays visible: the steps are a sequence, not a menu.
- A link, a bookmark and a reload lead to the step, and Back returns to the one before.
- Nothing typed in one step is lost by looking at another — products ticked for an
  export are exported from another step.
- The settings are something done to the catalogue as a whole, not a fifth step.

## Considered options

1. **Tabs for the four steps; the settings stay below as folding sections.** The
   smallest change, but the page is still a long column under the tabs.
2. **Tabs for the four steps, and one more, set apart at the end of the row, for the
   settings and maintenance, whose topics are a second row of tabs inside it.**
3. **One row of tabs for all ten topics.** Simple, but a row too wide for most screens,
   and the steps stop reading as a sequence among the settings.

## Decision outcome

Chosen option: **2**, because it shows one step at a time, keeps the four steps as a
numbered sequence, and keeps the settings one click away without mixing them in.

- Each step's tab says its number, its title and the one line of what it holds that the
  folded section used to say, so the row answers "is there anything to do here?"
  without opening a tab. The settings' tab carries the line of its first topic, which
  says whether the catalogue reaches anybody.
- The tab open is the last segment of the address: `#/catalog/c/<id>/<tab>`, where the
  tab is a section's key (`products`, `content`, `relations`, `publish`, `settings`,
  `appearance`, `sharing`, `reporting`, `transfer`, `purge`). The settings' tab itself
  has no key in the address: the address names the topic open inside it. An address
  that names no tab, or one this page does not draw for this person, opens the first
  step and is corrected in place. `#/catalog/c/<id>/p/<product>` opens the products tab.
- A plain click switches the tab in place and pushes the address (`history.pushState`),
  so every panel stays in the page while hidden and a form half-filled in one tab is
  still there in the next. Back changes the address, and the router draws the page
  again on the tab it names. A click with a modifier is left to the browser, which
  opens the tab's address in a new browser tab. A link in an explanation that names
  another tab switches to it the same way.
- The tabs are an ARIA tab list: the selected tab is the one reached with the Tab key,
  and the arrow keys, Home and End move along a row.
- The sections no longer fold: a tab is what shows and hides them. A card inside a tab
  that is headed as a topic still folds by ADR-0505's rule.

### Consequences

- **Positive:** One step on screen at a time; links, bookmarks and Back work per step;
  nothing typed is lost between steps.
- **Negative / trade-offs accepted:** Two steps can no longer be read side by side on
  one long page. Back from one tab to the previous redraws the page from the server
  rather than only switching the panel, because the router owns every change of the
  address; what was typed and not saved is lost on Back, as on any navigation.
- **Follow-ups / risks to watch:** The keys under which the sections' folds were
  remembered (`atlas.sec.catalog/c/<section>`) are no longer read.

## Pros and cons of the options

### Option 1
- Good: smallest change; the settings stay where they were.
- Bad: the page is still a column, the problem this answers.

### Option 2
- Good: one step at a time; the sequence stays a sequence; the settings are one click away.
- Bad: a second row of tabs inside one of them.

### Option 3
- Good: one level only.
- Bad: ten tabs do not fit most screens; the four steps no longer read as a sequence.

## Links

- amends ADR-0505 (its 2026-11-02 amendment: a catalogue's own page folds its sections)
