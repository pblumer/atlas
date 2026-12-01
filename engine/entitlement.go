package engine

import "github.com/pblumer/atlas/model"

// The inventory's two commands.
//
// An entitlement is observed or derived, never authored
// (ADR-0312), so there are two of them and no
// third for editing one: a correction is a revocation and a grant, both of which
// say when they happened. The day somebody can edit an entitlement directly is the
// day the inventory stops being evidence and becomes an opinion.
//
// Both go through the log like every other engine fact, which is the whole point
// of putting the inventory here: the order instance that produced an entitlement
// is eligible for retention deletion long before the entitlement ends, and an
// access record that could not be rebuilt after that is not a record.

// GrantEntitlement enqueues the fact that a principal now holds an item. The
// moment travels in the value, read by the caller at command time and frozen into
// the event, so replay reproduces it rather than re-reading a clock (I4/I6).
//
// Granting a position already held replaces it, which is how a re-grant after a
// revocation reads: one entitlement with a new start, rather than two overlapping
// ones nobody can subtract. Another position of the same item — another order,
// another variant — is a hold of its own (ADR-draft-entitlement-per-position).
func (p *Processor) GrantEntitlement(v model.EntitlementValue) {
	p.queue = append(p.queue, Command{
		ValueType: model.VTEntitlement,
		Intent:    model.IntentEntitlementGranted,
		Value:     inflightValue{entitlement: v},
	})
}

// RevokeEntitlement enqueues the fact that a principal no longer holds an item —
// any position of it (ADR-draft-entitlement-per-position). To end one position,
// [Processor.RevokeHold].
// Revoking something nobody was recorded as holding is a no-op rather than an
// error: it is the state the caller asked for, and refusing it would make a
// reconciliation that removes a privilege twice into a failure.
//
// The moment and the reason travel in the value, read by the caller at command
// time and frozen into the event, so replay reproduces them rather than
// re-reading a clock or a request (I4/I6). Everything else about the hold that is
// ending — when it began, what it was ordered under, when it was meant to end —
// is deliberately *not* carried: it is already in state, and reading it where the
// event is folded is what makes a double revocation write one history row instead
// of two (ADR-0346).
//
// The value is an [model.EntitlementHistoryValue] with those three fields set and
// the rest left to the fold. A revocation and a hold are different facts, and the
// event that ends a hold says so in its type.
func (p *Processor) RevokeEntitlement(principal, itemID string, at int64,
	reason model.HoldEnd, by string) {

	p.queue = append(p.queue, Command{
		ValueType: model.VTEntitlementHistory,
		Intent:    model.IntentEntitlementRevoked,
		Value: inflightValue{entitlementEnd: model.EntitlementHistoryValue{
			Principal: principal, ItemID: itemID,
			EndedAt: at, EndedReason: reason, EndedBy: by,
		}},
	})
}

// RevokeHold enqueues the fact that a principal no longer holds one position of an
// item: the hold the order OrderID granted, of variant VariantID
// (ADR-draft-entitlement-per-position). Every other position of the same item
// stays held — giving back one of two environments ends the record of that one.
// A position nobody holds is a no-op, as [Processor.RevokeEntitlement] is.
//
// It is the revocation an order's return writes, and the one every caller that
// knows which hold it ends writes: the event's feed row is the hold it ended, and
// an event that ended several could publish only one of them.
func (p *Processor) RevokeHold(principal, itemID, orderID, variantID string, at int64,
	reason model.HoldEnd, by string) {

	p.queue = append(p.queue, Command{
		ValueType: model.VTEntitlementHistory,
		Intent:    model.IntentEntitlementRevoked,
		Value:     inflightValue{entitlementEnd: holdEnd(principal, itemID, orderID, variantID, at, reason, by)},
	})
}

// holdEnd is the revocation of one position, as [Processor.RevokeHold] and its
// outcome-carrying twin write it.
func holdEnd(principal, itemID, orderID, variantID string, at int64,
	reason model.HoldEnd, by string) model.EntitlementHistoryValue {
	return model.EntitlementHistoryValue{
		Principal: principal, ItemID: itemID, OrderID: orderID, VariantID: variantID,
		EndedAt: at, EndedReason: reason, EndedBy: by, Exact: true,
	}
}

// handleEntitlementGranted records a grant. It refuses an entitlement that names
// nobody or nothing: both halves of "who holds what" are required, and a record
// missing one is a fact about nothing that a reader would nonetheless count.
func handleEntitlementGranted(c *ProcessingContext) {
	v := c.cmd.Value.entitlement
	if !v.Valid() {
		return
	}
	c.appendEvent(0, model.VTEntitlement, model.IntentEntitlementGranted,
		inflightValue{entitlement: v})
	// A grant that ends a provision carries its outcome, appended by this same
	// handler so one fsync commits both (ADR-0429 §3, I2).
	if o := c.cmd.Value.actionOutcome; o.Valid() {
		appendActionOutcome(c, o)
	}
}

// handleEntitlementRevoked records a revocation.
func handleEntitlementRevoked(c *ProcessingContext) {
	v := c.cmd.Value.entitlementEnd
	if !v.Valid() {
		return
	}
	c.appendEvent(0, model.VTEntitlementHistory, model.IntentEntitlementRevoked,
		inflightValue{entitlementEnd: v})
	if o := c.cmd.Value.actionOutcome; o.Valid() {
		appendActionOutcome(c, o)
	}
}
