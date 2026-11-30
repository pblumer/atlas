package catalog

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pblumer/atlas/api/httpapi"
)

// A theme belongs to a catalogue (ADR-0316).
//
// ADR-0113 stores one accent for the instance, on the grounds that a brand is an
// organisation property rather than a personal preference. That reasoning
// survives ten catalogues; it relocates. An instance serving several customer
// groups has several brands, and the catalogue is what tells them apart.
//
// What is stored is the *source* accent and nothing derived from it. theme.js
// computes the hover and soft shades, and --accent-ink — white or near-black,
// whichever contrasts better against the chosen colour (ADR-0263). Eleven copies
// of that derivation is eleven places for one of them to be wrong, and the one
// that matters most is the one that keeps a button's label readable on a pale
// brand yellow.

// Theme is a catalogue's appearance. An empty field means the instance's own.
type Theme struct {
	// Accent is the source brand colour as #rgb or #rrggbb, lower case.
	Accent string `json:"accent,omitempty"`
	// Typeface names one of [Typefaces]. It is a choice from a list rather than a
	// URL on purpose: a web-font URL would reach a third party on every portal
	// page load, carrying the visitor's address there — an outbound dependency on
	// pages that must render when nothing else is reachable, and a data flow an
	// operator in public administration cannot accept on a customer-facing
	// surface.
	Typeface string `json:"typeface,omitempty"`
	// Layout is how the shop lays this catalogue out (ADR-0525):
	// "cascade" (the columns Kategorie, Produktgruppe, Produkt, Services) or
	// "tiles" (a start page of tiles, one row of them per catalogue, and a page per
	// product). Empty is the cascade, as every catalogue was before the field.
	Layout string `json:"layout,omitempty"`
	// ShopTitle is the heading the shop shows beside its mark, per language tag
	// (ADR-0522, amendment of 2026-11-30). Like Layout it is read from the
	// catalogue whose theme the shop wears — with several catalogues the
	// highest-ranked — and it names the shop rather than this catalogue. Empty is
	// the rule without it: the catalogue's own name when it is the only one the
	// reader reaches, "Shop" when there are several.
	ShopTitle map[string]string `json:"shopTitle,omitempty"`
}

// ShopTitleMax is the longest shop title, in characters. A heading longer than
// this no longer fits beside the mark on a phone, and nothing longer is a title.
const ShopTitleMax = 120

// IsZero reports whether the theme sets nothing, so the catalogue wears the
// instance's appearance. A method and not a comparison with Theme{}: a map
// field makes the struct incomparable.
func (t Theme) IsZero() bool {
	return t.Accent == "" && t.Typeface == "" && t.Layout == "" && len(t.ShopTitle) == 0
}

// normalise trims what a caller typed and drops a language left empty, so an
// empty box clears that language instead of storing a blank heading — which the
// shop would draw as no heading at all.
func (t *Theme) normalise() {
	t.Accent = strings.ToLower(strings.TrimSpace(t.Accent))
	t.Typeface = strings.TrimSpace(t.Typeface)
	t.Layout = strings.TrimSpace(t.Layout)
	var titles map[string]string
	for lang, text := range t.ShopTitle {
		if text = strings.TrimSpace(text); text != "" {
			if titles == nil {
				titles = make(map[string]string, len(t.ShopTitle))
			}
			titles[strings.TrimSpace(lang)] = text
		}
	}
	t.ShopTitle = titles
}

// Layouts are the shop layouts a catalogue may choose.
var Layouts = []string{"cascade", "tiles"}

// Typefaces are the font stacks the binary ships. Each names a fallback, because
// a stack of one is a stack that fails on the machine without that font.
var Typefaces = map[string]string{
	"system":   `system-ui, -apple-system, "Segoe UI", Roboto, sans-serif`,
	"humanist": `"Segoe UI", Candara, Optima, "Trebuchet MS", sans-serif`,
	"serif":    `Georgia, Cambria, "Times New Roman", serif`,
	"mono":     `ui-monospace, "SF Mono", "Cascadia Mono", Menlo, monospace`,
}

// hexColour is the two spellings a browser takes. Anything else would leave the
// page half-branded with no error anywhere.
var hexColour = regexp.MustCompile(`^#([0-9a-f]{3}|[0-9a-f]{6})$`)

// Valid reports whether this theme can be stored, and says why not.
func (t Theme) Valid() error {
	if t.Accent != "" && !hexColour.MatchString(t.Accent) {
		return fmt.Errorf("catalog: %q is not a colour — write it as #rgb or #rrggbb", t.Accent)
	}
	if t.Typeface != "" {
		if _, ok := Typefaces[t.Typeface]; !ok {
			names := make([]string, 0, len(Typefaces))
			for n := range Typefaces {
				names = append(names, n)
			}
			return fmt.Errorf("catalog: %q is not a typeface this server ships; choose one of %s",
				t.Typeface, strings.Join(names, ", "))
		}
	}
	if t.Layout != "" && !slices.Contains(Layouts, t.Layout) {
		return fmt.Errorf("catalog: %q is not a shop layout; choose one of %s",
			t.Layout, strings.Join(Layouts, ", "))
	}
	for lang, text := range t.ShopTitle {
		if !ValidLanguageTag(lang) {
			return fmt.Errorf("catalog: %q is not a language tag; a shop title is kept "+
				"per tag like \"de\", \"en\" or \"de-CH\"", lang)
		}
		if n := utf8.RuneCountInString(text); n > ShopTitleMax {
			return fmt.Errorf("catalog: the shop title for %q is %d characters long; "+
				"at most %d fit beside the mark", lang, n, ShopTitleMax)
		}
		if strings.IndexFunc(text, unicode.IsControl) >= 0 {
			return fmt.Errorf("catalog: the shop title for %q contains a control "+
				"character; a heading is one line of text", lang)
		}
	}
	return nil
}

// HandleSetTheme sets or clears a catalogue's appearance.
//
// Administration, not catalogue maintenance (decision 12). That is the smaller
// change: the logo upload keeps the gate it has, and no new file-validation
// surface reaches a lesser role. The cost is that ten brands queue behind one
// administrator — acceptable, because a brand changes rarely and a catalogue's
// contents change weekly.
func (s *Service) HandleSetTheme(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p := httpapi.PrincipalFrom(r.Context())

	var in Theme
	if err := json.NewDecoder(httpapi.LimitBody(w, r, s.budgets().Settings)).Decode(&in); err != nil {
		if httpapi.BodyTooLarge(w, err) {
			return
		}
		httpapi.Error(w, http.StatusBadRequest, "malformed JSON body: "+err.Error())
		return
	}
	in.normalise()
	if err := in.Valid(); err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	var (
		got     Catalog
		found   bool
		allowed bool
		opErr   error
	)
	s.loop.Do(func() {
		if got, found, opErr = s.store.Catalog(id); opErr != nil || !found {
			return
		}
		if found = s.mayRead(got, p); !found {
			return
		}
		if allowed = s.admin(p); !allowed {
			return
		}
		got.Theme = in
		// Advanced like every other writer: an appearance change a stale caller
		// cannot see is still a change it must not overwrite.
		got.Revision++
		got.UpdatedAt = s.now()
		opErr = s.store.SaveCatalog(got)
	})

	switch {
	case opErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "set theme: "+opErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no catalogue "+id)
	case !allowed:
		httpapi.Error(w, http.StatusForbidden, "a catalogue's appearance is set by an administrator")
	default:
		httpapi.JSON(w, http.StatusOK, got)
	}
}
