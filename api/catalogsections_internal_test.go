package api

import (
	"strings"
	"testing"
)

// The catalogue page in tabs (catalog-admin.js pageSection, catalogTabs,
// ADR-draft-catalogue-page-in-tabs): one tab per step, in the order a catalogue is
// filled — products, descriptions, assemble, publish — and one more, set apart, for
// the catalogue's own settings and maintenance, whose topics are a second row of tabs
// inside it. The tab open is part of the address (#/catalog/c/<id>/<tab>), so a link
// or a bookmark leads to it and the browser's Back button returns to the tab before.
// The switching itself is proven in the browser (e2e/catalog-sections.spec.mjs); what
// is held here is the order and the contract.

func TestTheCataloguePageIsInStepsInTheOrderACatalogueIsFilled(t *testing.T) {
	src := readWeb(t, "catalog-admin.js")
	page := webRegion(t, src, "export async function viewCatalogDetail(", "\n}\n")
	order := []string{
		`pageSection("products", "1"`,
		`pageSection("content", "2"`,
		`pageSection("relations", "3"`,
		`pageSection("publish", "4"`,
		`pageSection("settings"`,
		`pageSection("appearance"`,
		`pageSection("sharing"`,
		`pageSection("transfer"`,
		`pageSection("purge"`,
	}
	at := -1
	for _, frag := range order {
		i := strings.Index(page, frag)
		if i < 0 {
			t.Fatalf("the page no longer draws the section %s", frag)
		}
		if i < at {
			t.Errorf("the section %s is drawn before the one it follows", frag)
		}
		at = i
	}
}

func TestACataloguePageSectionIsATabPanelShownByItsTab(t *testing.T) {
	src := readWeb(t, "catalog-admin.js")
	panel := webRegion(t, src, "export function sectionPanel(", "\n}\n")
	// A panel is shown by its tab, so it no longer folds: a fold inside a tab would be a
	// second way to hide what the tab was opened to show.
	if strings.Contains(panel, "fold-topic") || strings.Contains(panel, "data-fold") {
		t.Error("a tab panel still folds like a topic; its tab is what shows and hides it")
	}
	for _, want := range []string{`role="tabpanel"`, `aria-labelledby="cat-tab-${esc(s.key)}"`, `data-section="${esc(s.key)}"`} {
		if !strings.Contains(panel, want) {
			t.Errorf("a panel no longer carries %s", want)
		}
	}
	if !strings.Contains(panel, `<aside class="cat-sec-about">`) || !strings.Contains(panel, `<div class="cat-sec-main">`) {
		t.Error("a panel no longer keeps its explanation in a column of its own beside the controls")
	}
	tabs := webRegion(t, src, "export function catalogTabs(", "\n}\n")
	for _, want := range []string{`role="tablist"`, `role="tab"`, `aria-selected=`, `aria-controls=`, `class="cat-upkeep"`, `class="cat-subtabs"`} {
		if !strings.Contains(tabs, want) {
			t.Errorf("the tabs no longer carry %s", want)
		}
	}
	// The settings and maintenance come after the four steps, and never between them.
	if strings.Index(tabs, "steps.map(") > strings.Index(tabs, "upkeep.map(") {
		t.Error("the settings tab is drawn before the steps")
	}
	page := webRegion(t, src, "export async function viewCatalogDetail(", "\n}\n")
	if !strings.Contains(page, "catalogTabs(steps, upkeep, tab, cat.id)") {
		t.Error("the page no longer draws its sections as tabs")
	}
	if strings.Contains(page, "cat-more-head") {
		t.Error("the settings are still drawn as a list below the steps")
	}
	css := readWeb(t, "app.css")
	if !strings.Contains(css, `grid-template-areas: "main about"`) {
		t.Error("on a wide screen the explanation is no longer beside the controls")
	}
}

// The tab is part of the address. A plain click switches it in place, so a form
// half-filled in one tab is still there in the next, and pushes the address, so Back
// returns to the tab before; the router opens the tab an address names.
func TestTheOpenCatalogueTabIsInTheAddress(t *testing.T) {
	src := readWeb(t, "catalog-admin.js")
	wire := webRegion(t, src, "function wireTabs(", "\n}\n")
	if !strings.Contains(wire, "history.pushState(") {
		t.Error("switching a tab no longer writes the address, so Back cannot return to it")
	}
	if !strings.Contains(wire, "e.metaKey || e.ctrlKey || e.shiftKey") {
		t.Error("a modified click on a tab no longer opens it in a new browser tab")
	}
	if !strings.Contains(wire, "signal: viewListeners.signal") {
		t.Error("the tab listener outlives its render, so every visit adds one more")
	}
	if !strings.Contains(src, "export function catalogTabHref(catID, key)") {
		t.Error("the address of a tab is no longer said in one place")
	}
	if !strings.Contains(src, "export async function viewCatalogDetail({ api, apiBytes, toast, view, isSuperseded, me, enforced }, id, focus, wanted) {") ||
		!strings.Contains(src, `const tab = pickTab(steps, upkeep, focus ? "products" : wanted);`) {
		t.Error("the page no longer opens the tab it is handed, or the products tab for a product")
	}
	focus := webRegion(t, src, "function focusProduct(", "\n}\n")
	if !strings.Contains(focus, `catalogTabHref(catID, "products")`) || !strings.Contains(focus, `showTab(view, "products")`) {
		t.Error("the product an address names no longer opens in the products tab")
	}
	app := readWeb(t, "app.js")
	if !strings.Contains(app, `const cd = path.match(/^#\/catalog\/c\/([^/]+)(?:\/(?!p\/)([a-z]+))?(?:\/p\/([^/]+))?$/);`) {
		t.Error("the router no longer reads the tab from a catalogue's address")
	}
	if !strings.Contains(app, `cd[3] ? decodeURIComponent(cd[3]) : "", cd[2] || "")`) {
		t.Error("the router no longer hands the tab it read to the page")
	}
}
