# ADR-DRAFT: Several products are withdrawn at once and taken out of the offer

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-10
- **Deciders:** Atlas maintainers

## Context and problem statement

A product is taken off sale by withdrawing it, never by deleting it: an order placed
years ago and a right still held resolve through the product
([ADR-0312](0312-portal-catalogue-order-inventory.md)). On a production installation
that is the only way, because the purge of [ADR-0469](0469-catalogue-purge.md) is
switched off there.

Withdrawing was one product at a time, through the ordinary save with
`state: withdrawn`, and the state alone takes nothing off sale. A catalogue that still
offers a withdrawn product refuses to publish ("state is withdrawn, not active"), and
the shop goes on offering what the last release froze. So taking a product off sale
was two steps per product — withdraw it, then remove it from the offer of every
catalogue that has it — and the second was easy to miss. The Console's hint said the
opposite of what the server did: that a withdrawn product is published along with the
rest and stays unorderable.

The question: **how does somebody take several products off sale at once, on an
installation where nothing may be deleted?**

## Decision drivers

- Nothing is deleted; orders, instances and held rights are not touched.
- After the withdrawal, the catalogues it changed can be published again.
- Publishing stays the maintainer's decision: it carries every other unpublished change
  of a catalogue, not only the withdrawal.
- No catalogue the caller may not change is changed.
- Whoever confirms sees what changes before it changes.

## Considered options

1. **Set the state only**, for several products in one request.
2. **Set the state and take the products out of the offer** of every catalogue the
   caller may change, with the relations that name them.
3. **Option 2 and publish** every catalogue it changed.

For the single save, decided by the requester on the same day: whether a product saved
as withdrawn also leaves the offers, or keeps the old behaviour (state only).

## Decision outcome

Chosen option: **2**, decided by the requester on 2026-12-10, because it is the only
one after which the catalogues can be published again without the shop's release
going live as a side effect.

- **The routes.** `GET /api/v1/catalog-products/withdrawal?ids=a,b` answers the plan and
  changes nothing; `POST` on the same address carries it out, in one turn of the run loop
  with the plan, so a catalogue changed in between is not written back as it was read.
  Both are the product manager's and carry the `Catalogue` tag. `ids` is spelled as the
  export of several products spells it ([ADR-0451](0451-catalogue-export.md)).
- **What changes.** Each product named is set to `withdrawn`, its revision advanced. Every
  catalogue the caller may change that offers one of them stops offering it, and loses
  the edges that name it; its revision advances. The products are kept.
- **What does not.** Nothing is published: the plan names each catalogue whose published
  release goes on offering a product (`stillOffered`). A catalogue the caller may read and
  not change goes on offering the products and is named (`leftIn`): it cannot be
  published until its maintainer takes them out. A catalogue the caller cannot see is
  neither changed nor named. No order, instance or held right is touched.
- **All or nothing.** A product that does not exist, or whose home the caller cannot see
  (404), whose home the caller may not change (403), or whose home is maintained in
  another system (409, [ADR-0565](0565-a-shop-and-its-catalogues-from-another-system.md)) refuses the
  whole request before anything is written. A list with one wrong entry is a list
  somebody should read again. This differs from the purge of several products, which
  skips a missing id: a purge that stopped halfway has to be repeatable after some of its
  products are gone; a withdrawal leaves its products in place, so the same request
  stays valid.
- **Repeatable.** The catalogues are written before the products. Stopped between the two,
  the products are still active and offered nowhere, which publishes, and the same
  request finishes the work. A product withdrawn already is not written again
  (`already`), and only taken out of any offer that still has it.
- **No confirmation repeated.** Unlike the purge, nothing is lost: a withdrawn product is
  offered again by setting it active and adding it to a catalogue. The preview is the
  Console's first step and the MCP tool's instruction, not a server-side requirement.
- **The single save does the same.** A product saved with `state: withdrawn` through
  `POST /api/v1/catalog-products` is taken out of the offer of every catalogue the caller
  may change, with the relations that name it, in the same turn of the run loop as the
  save. Otherwise the old door would keep leading into the publish refusal this record
  removes. The save answers the product as before and has no preview: what it changes is
  only what the caller may change, and the product stays. Saving it active again does not
  put it back in any offer; that stays the maintainer's choice. A catalogue the caller may
  only read goes on offering it, as with several products, but the save does not name it.
- **Every surface.** The Console's products table offers *Withdraw ticked products…*,
  acting on the same ticks the export uses, with a preview before the withdrawal. MCP
  offers `atlas_catalog_products_withdrawal` and `atlas_withdraw_catalog_products`. The
  Console's two hints that said a withdrawn product is published now say it stops the
  publish.

### Consequences

- **Positive:**
  - A production installation can take a set of products off sale in one step, and the
    catalogues it changed publish.
  - No change to the engine, the log or `applyToState`; two design-time stores are written
    through the run loop as every catalogue write is.
- **Negative / trade-offs accepted:**
  - The single save now changes catalogues besides the product, which a client reading
    the old contract does not expect: a catalogue's revision advances when one of its
    products is saved as withdrawn, so a client holding that catalogue's old revision is
    refused with 409 on its next precondition write and has to read it again.
  - The edges removed with a product are not restored when it is offered again. A
    requirement another product had on it is gone with it. The plan counts them and says
    so.
  - The shop goes on offering the products until each catalogue is published. That is the
    point of not publishing, and the plan names each such catalogue.
  - A catalogue in `leftIn` stays unpublishable until somebody who may change it acts.
- **Follow-ups / risks to watch:** `ids` travels in the query, so a very long list can
  exceed what a proxy in front of Atlas accepts; nothing limits the number of products.
  Neither has been needed.

## Pros and cons of the options

### Option 1 — the state only
- Good: the smallest change; the same as the single save, several times.
- Bad: every catalogue offering one of the products refuses to publish until somebody
  takes them out by hand — the trap this record removes, multiplied.

### Option 2 — the state and the offer (chosen)
- Good: one step leaves catalogues that publish; nothing goes live unasked.
- Bad: the shop goes on offering the products until each catalogue is published.

### Option 3 — option 2 and publish
- Good: the products leave the shop at once.
- Bad: publishing carries every other unpublished change of each catalogue, which the
  person withdrawing may not have reviewed and may not be the one to decide.

## Links

- relates to [ADR-0312](0312-portal-catalogue-order-inventory.md) (withdrawn, not deleted),
  [ADR-0469](0469-catalogue-purge.md) (the purge, and its several-products amendment),
  [ADR-0451](0451-catalogue-export.md) (the `ids` spelling and the ticks it shares),
  [ADR-0565](0565-a-shop-and-its-catalogues-from-another-system.md) (catalogues maintained elsewhere)
