package api

import (
	"strings"
	"testing"
)

// The Console's half of the purge (ADR-0469): a card only an
// administrator is drawn, that asks the server what would go before it offers to
// delete anything, and whose delete button stays disabled until the id is typed
// again. The server refuses each of those on its own; the card is what keeps a
// person from meeting the refusal as the first sign of what they were about to do.

func TestThePurgeCardIsDrawnForAnAdministratorOnly(t *testing.T) {
	src := readWeb(t, "catalog-admin.js")
	if !strings.Contains(src, "const purge = mayTheme(me, enforced) ? purgeCard(cat, items, langs) : null;") ||
		!strings.Contains(src, `purge ? pageSection("purge"`) {
		t.Error("the purge card is no longer drawn behind the administrator check")
	}
}

func TestThePurgeCardPreviewsBeforeItDeletes(t *testing.T) {
	wire := webRegion(t, readWeb(t, "catalog-admin.js"), "function wirePurge(", "\n}\n")
	preview := strings.Index(wire, "/deletion`")
	del := strings.Index(wire, `api("DELETE"`)
	if preview < 0 || del < 0 {
		t.Fatalf("the card no longer reads the preview or no longer deletes:\n%s", wire)
	}
	if !strings.Contains(wire, "?confirm=${enc(id)}") {
		t.Error("the delete does not repeat the id it deletes, so the server refuses every one")
	}
	if !strings.Contains(wire, "&confirm=${enc(confirm)}") {
		t.Error("the delete of several products does not repeat how many, so the server refuses every one")
	}
	// The delete answers a button the preview drew; the click that opens the card
	// only reads.
	if !strings.Contains(wire, `if (act === "purge-confirm")`) {
		t.Error("the delete is no longer tied to the confirmation button the preview draws")
	}
}

func TestThePurgeButtonStartsDisabledAndNeedsTheID(t *testing.T) {
	plan := webRegion(t, readWeb(t, "catalog-admin.js"), "export function purgePlanHTML(", "\n}\n")
	if !strings.Contains(plan, `data-act="purge-confirm"`) || !strings.Contains(plan, `data-confirm="${esc(plan.confirm)}" disabled>`) {
		t.Error("the confirmation button is not drawn disabled")
	}
	if !strings.Contains(plan, "plan.enabled ?") {
		t.Error("the confirmation is drawn on a server that switched the purge off")
	}
	if !strings.Contains(plan, "plan.warnings") {
		t.Error("the warnings the server sends are not shown before the confirmation")
	}
	wire := webRegion(t, readWeb(t, "catalog-admin.js"), "function wirePurge(", "\n}\n")
	if !strings.Contains(wire, "b.disabled = e.target.value.trim() !== b.dataset.confirm") {
		t.Error("typing the id no longer decides whether the button may be pressed")
	}
}

// Several products are ticked and deleted in one purge: the card offers every
// product of the catalogue as a box, and the products go through the route that
// takes several, so one and many are previewed and confirmed the same way.
func TestThePurgeCardDeletesSeveralProductsAtOnce(t *testing.T) {
	src := readWeb(t, "catalog-admin.js")
	card := webRegion(t, src, "function purgeCard(", "\n}\n")
	if !strings.Contains(card, `type="checkbox" name="purgeProduct"`) {
		t.Error("the card no longer offers its products as boxes to tick")
	}
	if !strings.Contains(card, `data-act="purge-all"`) {
		t.Error("the card has no way to tick every product at once")
	}
	wire := webRegion(t, src, "function wirePurge(", "\n}\n")
	if !strings.Contains(wire, "/api/v1/catalog-products/deletion?ids=") {
		t.Error("the products are no longer deleted through the route that takes several")
	}
	if !strings.Contains(wire, `api("POST", `) {
		t.Error("the card no longer carries out the purge of several products")
	}
	plan := webRegion(t, src, "export function purgePlanHTML(", "\n}\n")
	if !strings.Contains(plan, "plan.missing") {
		t.Error("the products the server did not find are not shown")
	}
}
