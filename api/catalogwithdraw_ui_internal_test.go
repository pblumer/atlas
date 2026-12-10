package api

import (
	"strings"
	"testing"
)

// The Console's half of withdrawing several products at once
// (ADR-draft-withdraw-several-products): the products ticked in the table are
// previewed before anything is withdrawn, and the withdrawal is a second button
// under that preview.

func TestTheWithdrawalPreviewsTheTickedProductsBeforeItWithdraws(t *testing.T) {
	src := readWeb(t, "catalog-admin.js")
	if !strings.Contains(src, `data-act="withdraw-ticked"`) || !strings.Contains(src, `<div class="withdraw-report"></div>`) {
		t.Error("the products section no longer offers to withdraw the ticked products")
	}
	wire := webRegion(t, src, "function wireWithdraw(", "\n}\n")
	if !strings.Contains(wire, `".export-pick:checked"`) {
		t.Error("the withdrawal no longer acts on the products ticked in the table")
	}
	preview := strings.Index(wire, `api("GET", route(ids))`)
	post := strings.Index(wire, `api("POST", route(ids))`)
	if preview < 0 || post < 0 {
		t.Fatalf("the card no longer previews or no longer withdraws:\n%s", wire)
	}
	if !strings.Contains(wire, `if (b.dataset.act === "withdraw-confirm")`) {
		t.Error("the withdrawal is no longer tied to the button the preview draws")
	}
	plan := webRegion(t, src, "export function withdrawPlanHTML(", "\n}\n")
	for _, want := range []string{"plan.leftIn", "plan.warnings", `data-act="withdraw-confirm"`} {
		if !strings.Contains(plan, want) {
			t.Errorf("the preview no longer shows %s", want)
		}
	}
}

// The hint under the products used to say a withdrawn product is published and
// stays unorderable; the server refuses the publish instead.
func TestTheConsoleNoLongerSaysAWithdrawnProductIsPublished(t *testing.T) {
	if src := readWeb(t, "catalog-admin.js"); strings.Contains(src, "is published along with the rest and stays unorderable") {
		t.Error("the Console still says a withdrawn product is published; publishing refuses it")
	}
}
