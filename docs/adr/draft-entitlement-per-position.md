# ADR-DRAFT: A hold is a position, not a product

- **Status:** Accepted
- **Implementation:** Landed
- **Date:** 2026-12-01

## Context and problem statement

The inventory ([ADR-0312](0312-portal-catalogue-order-inventory.md)) keyed a hold by
`(principal, item)`. A principal could therefore hold a product once, and
[ADR-0384](0384-order-position-key.md) recorded the consequence under *What this does
not do*: `GrantEntitlement` replaced a hold already there, so somebody provisioned
twice was recorded as holding one thing.

It was reported from the shop (2026-12-01). Somebody ordered two Power Platform
environments on two orders, and three things went wrong:

- "My services" showed **1×**: the second grant had replaced the first.
- The row's X gave back "the product". It actually returned the newest position, and
  nothing on the screen said which one.
- **Giving back one environment ended the record of both.** The return revoked
  `(principal, item)`, which deleted the only hold. The environment still in use was
  then recorded as gone, and the entitlement history said the product had ended.

The last point is about the inventory's integrity, not about how the shop displays it.
It also explains the first point. The question is what identifies a hold.

## Decision drivers

- An entitlement is evidence (ADR-0312, ADR-0346). Returning one position must not end
  the record of another position that is still held.
- Replay stays deterministic. The log is append-only and replayed whole, and
  revocations written before this record named only a product (I4, I6).
- The event feed publishes one row per event, keyed by log position
  (ADR-0429 §5). An event that ends several holds can publish only one of them.
- A store upgraded in place must keep every hold it has. Old keys that the new reads no
  longer form would be holds nobody can find or end.

## Considered options

1. **Key a hold by its position `(principal, item, order, variant)`** and let a
   revocation name a position.
2. Key a hold by `(principal, item, variant)`, the per-variant key ADR-0384 names.
3. Keep the product key and add a count of holds.

## Decision outcome

Chosen option: **1, a hold is keyed by its position**. A position is what an order line
is: the order, and within it the variant. ADR-0384 keys a line by item and variant, so
the pair is unique inside one order. A hold that nothing ordered (adopted, legacy) has
no order and is keyed by its variant alone.

- **Key.** `ent:<principal>0x00<item>0x00<order>0x00<variant>`. The item stays first
  after the principal, so "what does this person hold" still comes back in item order
  and "what of this item do they hold" is a prefix read. The separator after the item
  keeps `vpn` from scanning `vpn-admin`.
- **Grant.** A grant writes its own position. A re-grant of the same position still
  replaces it.
- **Revocation.** `EntitlementHistoryValue` gains a trailing marker, `Exact`. With the
  marker, a revocation ends exactly the hold of `OrderID` and `VariantID`
  (`Processor.RevokeHold`). Without it, a revocation ends every position of the
  product. That is what every revocation written before this record decodes to, and
  what it ended when it was written. The marker is appended after the last string, so
  older records decode unchanged.
- **Callers.** Every caller in the API names the holds it ends: an order's return names
  its line; a catalogue purge names the holds of the orders it removes; a
  reconciliation correction reads the holds of the pair off the loop and revokes each
  one. Each ended hold therefore gets its own feed row. Only legacy events take the
  whole-product path.
- **History key.** The position is appended after the item, because two positions of
  one product can end in the same nanosecond. Rows written earlier keep their keys:
  they are never rewritten and cannot collide with rows that carry a position.
- **Migration.** On open, the store rewrites each product-keyed hold to its position
  key once, computed from the value it carries. The old and new keys and a marker
  (`entitlement_positions_v1`) are written in one synced batch, so a crash leaves the
  store as it was. Under the product key a principal held an item at most once, so
  every old key becomes exactly one new key.
- **Reads that ask per product.** `Entitlement(principal, item)` returns the hold with
  the best origin (ordered before adopted before legacy), because its caller, the
  commissioning load, is deciding whether a weaker source may write beside it.
  A process command that addresses a person by product is **refused** when the person
  holds the product through two orders. It cannot tell which one is meant, which is the
  same refusal ADR-0384 gives for a product that an order carries twice. A
  recertification row is one position, and its id includes the order where there is
  one.
- **Shop.** "My services" counts the positions held. Under the entry's events, each
  position has its own **Return**. The row's X is offered only where there is a single
  position. When two positions have the same name on their order form, the order
  number is added to tell them apart.

### Consequences

- **Positive:** Returning one of two environments ends the record of that one only, in
  the inventory, in the history and on the feed. The shop shows how many positions
  somebody holds and lets each one be given back individually.
- **Negative / trade-offs accepted:**
  - **The migration cannot recover a hold the product key already overwrote.** The
    first of two grants for the same item was replaced in state and survives only in
    the log. A store upgraded in place therefore keeps one hold where two were
    provisioned. A replay from an empty store under this binary would find both. An
    operator closes the gap through reconciliation (adopt) or by having the position
    granted again. Rebuilding holds from orders at boot was rejected: Atlas would issue
    grants that nobody decided, against orders that retention may already have half
    deleted.
  - **A store built under the old key and a replay from an empty store can differ** for
    a principal who held a product twice before this record: one hold or two, and a
    legacy revocation then ends one or both. Both results follow deterministically from
    this binary's fold. The difference exists because the old fold discarded
    information, not because this fold is non-deterministic.
  - **A legacy whole-product revocation publishes one feed row** even where it ends
    several holds (only possible in such a replay). The other ended holds are recorded
    in the history.
  - **Command tasks addressed by person and product now fail when the product is held
    twice.** Before, they silently acted on the newest grant. A model that has to handle
    the case catches `SHOP_COMMAND_REFUSED` (ADR-0521).
- **Follow-ups / risks to watch:** A leaver process that wants to return *every*
  position of a product needs a way to say so. That is a separate decision, not a
  default this record should guess.

### Scale-out assessment

The inventory is engine state on the single partition that owns the run loop. This
record changes the layout of a key within that family and adds no cross-partition read
or write. The hold's identity becomes stable (order and variant are frozen when the
order is placed), which makes it easier to route by principal later, not harder. The
migration runs per store at open, before the processor reads it, so each replica of a
future partition cell migrates its own copy. Standalone mode is unchanged.

## Pros and cons of the options

### Option 1: position key
- Good: matches what was provisioned, one hold per order line. A return ends exactly
  what it gave back.
- Bad: needs a one-time key migration and a marker on revocations.

### Option 2: variant key
- Good: smaller change.
- Bad: does not fix the reported case. Both environments had no variant and differed
  only in their order.

### Option 3: count
- Good: no key change.
- Bad: a count cannot say which hold a return ends, or under which order and approval
  each one was granted. A history row needs exactly that information.

## Links

- Amends [ADR-0312](0312-portal-catalogue-order-inventory.md) (the inventory) and closes
  the gap [ADR-0384](0384-order-position-key.md) names under *What this does not do*.
- Relates to [ADR-0346](0346-entitlement-history.md) (history rows) and
  [ADR-0429](0429-product-actions-are-commands-with-published-outcomes.md) §5 (the feed).
