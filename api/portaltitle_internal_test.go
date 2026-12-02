package api

import (
	"strings"
	"testing"
)

// The shop's heading names the shop when it shows several catalogues.
//
// ADR-0522 lets a person see every catalogue they are the audience for, and the
// top-ranked one decides the theme, the languages and the mark. The heading
// followed it too, and printed that one catalogue's name above every row — so a
// shop with the rows "Microsoft 365: Kommunikation und Telefonie" and "Microsoft
// 365 für Mitarbeitende" was titled with the first, as though the second were
// part of it. With one catalogue the heading is its name; with several it is
// "Shop" — unless the appearance sets a title of its own, which comes first.

// TestTheHeadingNamesTheShopWhenThereAreSeveralCatalogues.
func TestTheHeadingNamesTheShopWhenThereAreSeveralCatalogues(t *testing.T) {
	src := readWeb(t, "shop.js")
	head := webRegion(t, src, "function render() {", "renderNav()")
	if !strings.Contains(head, "el('h1', {}, pageTitle())") {
		t.Error("the heading is no longer drawn from pageTitle, so it no longer " +
			"tells one catalogue from several")
	}
	if strings.Contains(head, "state.catalog.texts") {
		t.Error("the heading reads the top-ranked catalogue's name directly again, " +
			"which titles a shop of several catalogues with one of them")
	}
	title := webRegion(t, src, "function pageTitle() {", "\n}")
	if !strings.Contains(title, "state.catalogs.length > 1") {
		t.Error("pageTitle no longer distinguishes a shop of several catalogues")
	}
	if !strings.Contains(title, "t('portal.title')") {
		t.Error("pageTitle no longer falls back to the shop's own title")
	}
	// A title the appearance sets wins over both rules, and is asked first.
	own := strings.Index(title, ".shopTitle")
	several := strings.Index(title, "state.catalogs.length > 1")
	if own < 0 {
		t.Error("pageTitle no longer reads the shop title the appearance sets")
	} else if several >= 0 && own > several {
		t.Error("pageTitle asks how many catalogues there are before the title the " +
			"appearance sets, so a shop of several never shows its own title")
	}
}

// TestTheConsoleSendsTheShopTitle: the appearance form has a box per language
// for the shop title, and what is typed into them reaches the theme it saves.
func TestTheConsoleSendsTheShopTitle(t *testing.T) {
	src := readWeb(t, "catalog-admin.js")
	card := webRegion(t, src, "function appearanceCard(", "\n}")
	if !strings.Contains(card, "shoptitle-") {
		t.Error("the appearance form has no shop title field")
	}
	wire := webRegion(t, src, "function wireAppearance(", "\n}")
	if !strings.Contains(wire, "shopTitle,") {
		t.Error("saving the appearance no longer sends the shop title")
	}
	if !strings.Contains(wire, "shopTitle: {}") {
		t.Error("wearing the instance's appearance no longer clears the shop title")
	}
}

// TestTheShopHeaderTriesTheShopLogoFirst: the header's mark is the shop logo the
// top-ranked catalogue's appearance sets, then that catalogue's brand mark, then
// the operator's — each tried when the one before answers 404.
func TestTheShopHeaderTriesTheShopLogoFirst(t *testing.T) {
	src := readWeb(t, "shop.js")
	body := webRegion(t, src, "function renderMark() {", "\n}")
	shop := strings.Index(body, "/shop-logo")
	brand := strings.Index(body, "/logo`")
	instance := strings.Index(body, "INSTANCE_MARK]")
	if shop < 0 || brand < 0 || instance < 0 {
		t.Fatalf("the header no longer tries shop logo, brand mark and instance mark "+
			"(shop %d, brand %d, instance %d)", shop, brand, instance)
	}
	if !(brand < instance) {
		t.Error("the brand mark is no longer tried before the instance's")
	}
	if !strings.Contains(body, "markChain.shift()") {
		t.Error("a mark that fails no longer falls through to the next one")
	}
}

// TestTheConsoleManagesTheShopLogo: the appearance section uploads and removes the
// shop logo through its own route, beside the brand mark.
func TestTheConsoleManagesTheShopLogo(t *testing.T) {
	src := readWeb(t, "catalog-admin.js")
	card := webRegion(t, src, "function appearanceCard(", "\n}")
	for _, want := range []string{"/shop-logo", `data-act="shoplogo-upload"`, `data-act="shoplogo-remove"`} {
		if !strings.Contains(card, want) {
			t.Errorf("the appearance section lacks %s", want)
		}
	}
	wire := webRegion(t, src, "function wireAppearance(", "\n}")
	if !strings.Contains(wire, `"shoplogo-upload": ["shop-logo"`) {
		t.Error("uploading the shop logo no longer goes to its own route")
	}
}
