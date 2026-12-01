package order

// What a settled line leaves behind.
//
// An order is a request that completes; an entitlement is a right that persists.
// Keeping the second in the order record would tie "what does this person hold
// today" to the retention of the instance that granted it, and the two have
// nothing to do with each other: the order may be deleted years before the right
// ends. So a line that reaches done hands the fact to the inventory, and a line
// that is given back takes it away again.
//
// Only those two transitions do. A skipped line provisioned nothing — it was
// satisfied because the recipient already held the item, and a right that
// predates this order is adopted rather than granted, which is a different origin
// recorded by a different path. Writing it here would make every pre-existing
// privilege look like something this portal handed out.

// Grant is what one settled line tells the inventory. It carries no origin: a
// grant this package makes always came through an order, and a package that
// cannot name any other origin cannot mislabel one.
type Grant struct {
	// Principal is who holds it — an id, never a name.
	Principal string
	ItemID    string
	VariantID string
	// OrderID is the order that granted it, so a right can be traced back to the
	// request and the approval behind it for as long as both are kept.
	OrderID string
	// At is when it started, read from the server clock by the caller.
	At int64
	// Until is when it was meant to end, or zero for a right that does not end.
	// Computed from the ceiling the release's product declared, frozen into the
	// line when the order was placed (ADR-0344).
	//
	// A promise about when the access should end, not a statement that it has: the
	// record stays held past it, and a modelled process is what actually takes the
	// access away.
	Until int64
	// ApprovedBy is who approved the line, copied from it (Line.ApprovedBy), so the
	// right keeps its approver after retention has deleted the order.
	ApprovedBy string
	// Outcome is the provision's ending, written in the same batch as the grant
	// (ADR-0429 §3).
	Outcome Outcome
}

// Revocation is what one returned line tells the inventory: which hold ends.
//
// It names the position — the order and the variant — and not only the product,
// because the recipient may hold the same product through another order, and
// giving this one back must end the record of this one and no other
// (ADR-draft-entitlement-per-position).
type Revocation struct {
	Principal string
	ItemID    string
	VariantID string
	// OrderID is the order whose line was given back: the order that granted the
	// hold now ending.
	OrderID string
	// At is when it ended: the order's moment, the same frozen value the grant
	// used, so the pair of history timestamps comes from one source.
	At int64
	// By is who asked for the return, carried on the line.
	By string
	// Outcome is the return's ending, written in the same batch (ADR-0429 §3).
	Outcome Outcome
}
