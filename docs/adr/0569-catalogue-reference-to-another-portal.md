# ADR-0569: A catalogue may carry a reference, an entry that sends the reader to another portal and is never ordered in Atlas

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-11-30
- **Deciders:** requested 2026-11-30 by the maintainer, who asked whether a catalogue can list a product that consists only of a link to another web portal. Accepted by the maintainer on 2026-12-01.
- **Open question:** whether following a reference must leave a trace — who left the shop for which portal, and when. This record decides that it leaves none: the shop opens the address and Atlas records nothing, because a reference grants nothing and an inventory row for it would claim a right nobody holds. If the catalogue owner needs to know how often a reference is used, or an audit needs to show that a person was pointed to the right portal, a count or a log event would be needed, and neither is designed here. Nobody has asked for it yet.
- **Question checked:** 2026-11

## Context and problem statement

Every item in a catalogue is something Atlas fulfils. Publishing proves it: `checkItems`
calls `checkBindings` for every item (`api/catalog/publish.go`, `api/catalog/lifecycle.go`),
and an item that binds neither a provision and a deprovision process nor a lifecycle
process (ADR-0425) is refused with "no provision process bound". The comment beside the
deprovision check states the reason: a catalogue that can only grant is not a lifecycle.

Not everything a person in an organisation needs is ordered through Atlas. Mobile
contracts, travel bookings, training courses or hardware from a framework agreement are
often ordered in another portal, run by another unit or a supplier. For the person
looking for them, the shop is the one place to start. Where such a thing is missing from
the catalogue, the person searches the shop, finds nothing, and either gives up or asks
the service desk. The catalogue owner cannot fix that today: the item model has no field
for a target address (`api/catalog/catalog.go`, `Item`), `ItemKind` knows only
`offering` and `service` (ADR-0524), and the only link the shop draws is *More in the
wiki* under a description bound to a content source (ADR-0491 § 5), which always points
at the bound wiki page.

The workarounds available today do not answer the need:

- An item bound to a process that does nothing turns a pointer into an order, with a
  basket, an approval, an inventory row and a fulfilment report entry for something Atlas
  never delivered.
- An address written into a description is plain text. Descriptions are never markup
  (ADR-0491), and the rich content of a bound description keeps a link's label only.

The question this record answers: **how does a catalogue list something that is
obtained elsewhere, so that it can be found in the shop, without Atlas pretending to
fulfil it?**

## Decision drivers

- **Findability.** The shop is where a person starts. Something obtained elsewhere must
  be found by name, keyword and heading like everything else (ADR-0355, ADR-0383).
- **An order still means what it means.** Orders, approvals, inventory, the commissioning
  load (ADR-0333), conflicting rights (ADR-0342) and the fulfilment and approver reports
  rest on the rule that every orderable item has a lifecycle. Nothing here may weaken that
  rule for the items it already governs.
- **A release still means what it means.** What the shop shows comes from a release and
  is frozen in it (`Release.Items`). A reference is shown from a release like every other
  entry.
- **No new attack surface on the reader.** An address chosen by a catalogue editor and
  opened by every reader of the shop is a phishing and script-injection vector if it is
  not constrained.
- **No new attack surface on the server.** The server must not fetch addresses a
  catalogue editor chose.
- **Unchanged without use.** A catalogue that carries no reference publishes, orders and
  reports exactly as before.

## Considered options

1. **Keep the status quo**: a reference is an item bound to a process that only hands
   out the address.
2. **A reference is a kind of item**: `Item.Kind` gains `reference`, carrying a target
   address and no lifecycle, shown in the shop and never ordered.
3. **A catalogue carries a list of links** beside its items, for instance in its theme or
   navigation, outside the item model.
4. **Descriptions may carry hyperlinks**: an ordinary product's description links to the
   other portal.
5. **An action that redirects**: a product whose provisioning answers with an address
   the shop then opens.

## Decision outcome

Chosen option: **2 — a reference is a kind of item.** It is the only option in which the
entry is found where a person looks — in the cascade, the tiles and the search — and in
which the rule *every orderable item has a lifecycle* stays exactly as strict, because a
reference is not orderable at all.

### 1. The model

- `ItemKind` gains `ItemReference = "reference"` (German in the Console and the shop:
  *Verweis*). It is valid in every catalogue, structured or not. `checkStructure`
  (`api/catalog/structure.go`) accepts it beside `""`, `offering` and `service`.
- `Item` gains one field:

  ```go
  // Reference is where a reference sends the reader, and is set on an item of kind
  // reference and on no other.
  Reference *Reference `json:"reference,omitempty"`

  type Reference struct {
      // URL is the address the shop opens. Required.
      URL string `json:"url"`
      // URLs overrides URL for a language tag, for a portal that keeps one address
      // per language. Optional; a language without an entry opens URL.
      URLs map[string]string `json:"urls,omitempty"`
  }
  ```

  One address with optional per-language overrides, not one address per language
  required, because most portals choose the language themselves and a catalogue
  declaring three languages should not have to enter the same address three times.

### 2. What publishing proves about a reference

A reference owes what every item owes to be shown: it is active, it has a name, its
translations are complete in the declared languages, its icon is one the shop draws, its
description and keywords follow the existing rules, and it may be bound to a content
source (ADR-0491) like any item.

Beside that, publishing proves:

- **It carries an address.** `Reference.URL` is set; an item of another kind carrying
  `Reference` is refused.
- **Every address is safe to open** (§ 4).
- **Every override names a declared language.** An override for a language the
  catalogue does not declare is refused, as an unknown translation would be.
- **It promises nothing Atlas would have to keep.** A reference carries none of:
  provision, deprovision or lifecycle process, operations, actions, lifecycle form,
  variants, an approval rule other than none, a configuration form, targets, `maxDays`,
  `multipleAllowed`, `commandedBy`, `orderableBy`, `eligible`, a price or a service
  level. Each refusal names the field. A price and a service level are informative
  fields, and they are refused anyway: shown by Atlas, they read as a price and a level
  Atlas stands behind, and nobody keeps them in step with the other portal. The
  description is the place to say what the other portal charges.
- **It stands alone in the graph.** No composition, aggregation, requires or excludes
  edge may start or end at a reference. A reference is not part of a Marktleistung,
  because a Marktleistung is provisioned and a reference cannot be; it cannot precede
  anything, because it is never provisioned; it cannot conflict with a right, because it
  is never held.
- **In a structured catalogue it is filed like a Marktleistung.** It names a category and
  a product group, both capability keys checked against the register as for a
  Marktleistung (ADR-0524). It sits in the cascade beside Marktleistungen, at the level a
  person orders from. In a catalogue that is not structured, category and product group
  are optional, as for every product, and the depth reading of ADR-0383 sees a reference
  as a root.

`checkBindings` is not loosened. It is not called for a reference; the reference check
above is called instead, and it refuses every binding. An item that is not a reference
owes its lifecycle exactly as before.

### 3. A reference is never ordered

- `place` (`api/order/service.go`) refuses a selection naming a reference, with
  400 and a sentence that names the item and says it is obtained in another portal. It
  is checked on what was asked for, before `Expand`, beside the check that refuses a
  stray service (ADR-0524). Because no edge reaches a reference, `Expand` can never pull
  one into an order.
- A shop command task and a shop order task (ADR-0429, ADR-0520) refuse a reference for
  the same reason.
- The inventory never holds a reference, the commissioning load never attributes to one
  (it has no targets), and the fulfilment, delivery and approver reports leave references
  out, because none of their questions has an answer for an item that is never ordered.
  The translation gap report includes references, because their texts are read.

### 4. The address

The address is the part of this record that reaches every reader, so it is constrained
where it is written and again where it is published:

- **Absolute `https` only.** Any other scheme is refused, including `http`, `javascript`,
  `data`, `file` and `mailto`. A relative address is refused.
- **A host and nothing hidden.** The address names a host; it carries no user
  information (`user:password@`), no control characters and no whitespace, and it is at
  most 2048 bytes long. It is stored as parsed and re-serialised by `net/url`, so what
  the Console showed the editor is what the shop opens.
- **Checked on save and on publish.** The draft save refuses a malformed address, so the
  Console never holds one it would have to draw; publishing proves it again, because a
  catalogue document import (ADR-0436) or the API writes drafts too.
- **The server never fetches it.** Atlas does not check that the address is reachable,
  does not follow it and does not read a title or a picture from it. A reachability
  check would turn every catalogue editor into somebody who can make the server send
  requests to an address of their choosing.
- **The reader sees where it goes.** The shop shows the target host next to the button,
  opens the address in a new tab with `rel="noopener noreferrer"`, and draws it as a link
  element so the browser's own address preview works. A reader who is about to leave the
  organisation's shop for a foreign host can see so before clicking.
- **Frozen with the release.** The address travels in `Release.Items` like every other
  field. When the other portal moves, the catalogue publishes a new release; between the
  move and the publish the shop opens the old address. That is the same trade every text
  in a release makes, and the alternative — reading the address live — would make the
  shop show something no release ever contained.

### 5. The shop

A reference is drawn in the same places as an orderable item — cascade row, tile,
search result, product page — so a person finds it where they look. It differs in three
visible ways:

- a marker *Externes Portal* (and its translations) on the row and the tile;
- the button *Zum Portal* with the target host instead of *In den Warenkorb*, and no
  quantity, variant or configuration controls;
- no approval, price, service level or delivery information on the product page,
  because none exists.

A reference never enters the basket. The words live in the shop's message catalogue;
the shop handbook gets a section on references.

### 6. The Console

The product editor offers the kind *Verweis*. For a reference it shows the address and
its per-language overrides, hides the process, action, approval, variant, form, target
and policy fields, and reports a field the item still carries from an earlier kind as
a publish problem rather than clearing it silently. The structure view draws a reference
without edges and refuses an edge to or from one at the moment it is drawn, with the
same sentence publishing would use.

### 7. Everything that carries an item

The catalogue export and the document import (ADR-0436) carry `kind` and `reference`
like every other field. A catalogue maintained in another system (ADR-0565) may write
references; mapping them is that system's business. The ArchiMate import produces no
references. MCP tools that save a catalogue product carry the field. A hub bundle carries
it with the catalogue.

### As built (2026-12-01)

The first slice landed the server, the shop and the agent surface:

- **Model** — `ItemReference`, `Item.Reference` and `Reference` in `api/catalog/catalog.go`;
  the rules in `api/catalog/reference.go` (`ReferenceAddress`, `checkReference`,
  `checkReferenceEdges`).
- **Save and publish** — `HandleSaveItem` refuses a malformed address with 400 and stores a
  valid one normalised; `checkItems` holds a reference to `checkReference` instead of
  `checkBindings`; `checkStructure` accepts the kind and files it under headings in a
  structured catalogue, and `HeadingProblems` and `WordHeadings` treat it like a
  Marktleistung. The release copies the address, and leaves references out of the waves and
  out of `withoutApproval`.
- **Order** — `place` refuses a selection naming a reference before it is expanded. A shop
  order task reaches the same `place`; a command task acts on a held position, and a
  reference is never held. The fulfilment report skips references; the approver and delivery
  reports find nothing to say about them.
- **Shop** — `api/web/shop.js` marks a reference in the cascade, the search, the tiles and the
  product page, draws a link with the host instead of a basket control, opens it with
  `rel="noopener noreferrer"`, and puts into an href only an absolute https address. The shop
  handbook has a section `#verweis`.
- **Agents** — `atlas_save_catalog_product` declares `kind: "reference"` and `reference`.
- **Console** — the product editor offers the kind *Reference to another portal (Verweis)* and
  a field for the address, with one box per declared language; the save sends `reference` for
  a reference alone and drops it for every other kind. While the kind is a reference it hides
  the cost, service level, repeatability, shapes, approval, eligible groups, order form and the
  whole *How it is fulfilled* section, and its list of what publishing needs asks for an https
  address instead of two processes. Hiding clears nothing: a note names every hidden field that
  still holds a value, with a button *Clear these fields* that empties them on request.

- **Structure** — the construction kit offers no reference as a part (one recorded earlier is
  still listed, so it can be taken out), a reference has no kit of its own, and saving the kit
  or the form *Relate two products* refuses an edge to or from a reference with the reason
  publishing gives, writing nothing.

- **Catalogue screen** — the products section says how many of the products it offers are
  references and what share that is, in its folded summary and beside the list, and marks each
  reference in the list with the host it leads to in place of a process. Nothing refuses a
  catalogue made mostly of references.

Everything this record decides is built. What stays open is the open question above.

### Consequences

- **Positive:**
  - Something obtained elsewhere is found in the shop, by name, keyword and heading,
    with no basket, approval or inventory row that would misstate what happened.
  - The lifecycle rule for orderable items is untouched; it is no longer the reason a
    catalogue cannot point elsewhere.
  - The address is constrained once, in the server, rather than trusted to every place
    that draws it.
- **Negative / trade-offs accepted:**
  - A third reading of `ItemKind`, and an item kind that is valid outside structured
    catalogues, where until now `kind` was only meaningful inside one.
  - An address that changes needs a publish. Between the change and the publish the
    shop opens the old address.
  - Atlas cannot say whether a reference still works. A dead link is found by a reader,
    not by the server.
  - A reference is visible to the catalogue's whole audience. `eligible` is refused
    because it narrows who may *receive*, and a reference is received by nobody; a
    reference for part of an audience needs a narrowing of who may *see*, which no item
    has today.
- **Follow-ups / risks to watch:**
  - The open question: whether following a reference must leave a trace.
  - Whether a narrowing of visibility per item is needed, for references and for
    orderable items alike. If it is, it is its own record, not an exception for
    references.
  - The tile layout's accessibility audit (ADR-0525's open question) must include the
    reference marker and the external-portal button.
  - A catalogue owner may be tempted to use references for things Atlas could fulfil.
    The Console shows the share of references in a catalogue on the catalogue screen,
    so that drift is visible; nothing refuses it.

### Scale-out readiness

A reference adds a field to a catalogue item and a refusal to order placement. Both live
in the catalogue and order services, which hold no engine state. No partition, record
or `applyToState` path is touched, and no event type is added.

## Pros and cons of the options

### Option 1 — keep the status quo (a process that hands out the address)
- Good: nothing to build. Every guarantee holds, because a reference is just another
  orderable product.
- Good: the order is a trace. Who was pointed where is recorded, which answers the open
  question for free.
- Bad: the record is false. The inventory shows a right that does not exist, the reports
  count a delivery that did not happen, and an approver may be asked to approve a link.
- Bad: every catalogue owner needs a process author for every pointer, and every order
  for a pointer starts an instance.

### Option 2 — a reference is a kind of item (chosen)
- Good: found where everything else is found; the record states what happened, which is
  nothing.
- Good: the lifecycle rule for orderable items stays exactly as strict.
- Bad: a new kind with its own publish rules, and every reader of items — order, reports,
  shop, Console, export — has to know it.
- Bad: no trace that a reference was followed (the open question).

### Option 3 — a list of links on the catalogue
- Good: small and clearly outside the order model; nothing that reads items changes.
- Good: fits portals that are destinations in their own right (*the HR portal*), not
  products.
- Bad: not found where a person looks. A link in a navigation bar is not a row under the
  heading *Mobile* and does not answer a search for *Handy*. Findability is the driver
  this record exists for.
- Bad: a second place with its own texts, translations and audience rules.

### Option 4 — hyperlinks in descriptions
- Good: useful on its own, for pointing from a fulfilled product to further information.
- Bad: does not answer the question. The product still needs a lifecycle, so it is still
  an order with nothing behind it.
- Bad: reverses a decision of ADR-0491 — foreign content is never markup — for every
  description, and the reader would have to inspect running text for addresses.

### Option 5 — an action whose outcome is an address
- Good: reuses the order and action model of ADR-0429; leaves a trace.
- Bad: the same false record as option 1, with more machinery: an order, an instance and
  a published outcome so that the shop can open a page.
- Bad: the address reaches the reader through a process variable, which is a weaker
  place to constrain it than a catalogue field checked at publish.

## Amendment (2026-12-02): a reference's tile is the link

§ 5 drew a reference's tile like every other tile: a click opened a product page, and the page
carried *Zum Portal*. The maintainer decided that a reference is a pure pointer, so in the tile
layout **the tile itself is the link**: a click opens the portal in a new tab
(`target="_blank" rel="noopener noreferrer"`), and the tile shows the mark *Externes Portal* and
the target host before anybody clicks. Being a real link, it lets the browser show the address
on hover. A reference whose address the shop may not open keeps the ordinary tile; its page says
what it is and offers no link.

The same holds in the cascade and in the search: a reference's **name is the link** to its
portal, into a new tab, where an orderable product's name opens its column. The info panel is
unchanged.

## Correction (2026-12-01): a product's own description already links

The context and option 4 above say that an address written into a description is plain
text. That holds for a description a content source supplies (ADR-0491), which keeps a link's
label only. It does not hold for a product's own description: the shop renders it as Markdown
through the Console's closed renderer (ADR-0250), and `[label](https://…)` becomes a link there.
Option 4 therefore exists already for unbound products, and its last "Bad" applies only to bound
ones.

The decision stands, because the reason option 4 was rejected is the first "Bad", not the
last: a product whose description links to another portal still binds a lifecycle, is still
put in a basket and still produces an order, an approval and an inventory row for something
Atlas never delivers.

## Links

- relates to ADR-0524 (Marktleistung and service, the kinds this one joins)
- relates to ADR-0425 and ADR-0429 (the lifecycle binding a reference does not carry)
- relates to ADR-0491 (content from a source; foreign content is never markup; *More in
  the wiki* is the only link the shop draws today)
- relates to ADR-0383 and ADR-0360 (the cascade and the headings a reference is filed
  under)
- relates to ADR-0355 (search, which is why a reference is an item)
- relates to ADR-0347 (eligibility, which a reference does not carry)
- relates to ADR-0391 (a product's picture; the refusal of external addresses for
  pictures is the same caution applied in the other direction)
- relates to ADR-0525 (the tile layout a reference is drawn in)
- relates to ADR-0436 and ADR-0565 (import and catalogues maintained elsewhere, which
  carry the new field)
