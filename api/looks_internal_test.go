package api

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The ready-made looks (ADR-draft-ready-made-looks) are held by four tests, and
// each stands for one promise the record makes:
//
//   - a look is tokens and nothing else, so it cannot disturb an editor;
//   - the server, the stylesheet and the settings card offer one list;
//   - a look's dark block answers every colour its light block names;
//   - a look is never harder to read than the stock console.

// lookBlock is one rule of looks.css: which look, which of its two palettes, and
// the custom properties it declares.
type lookBlock struct {
	id    string
	dark  bool
	decls map[string]string
	order []string
}

var (
	lookLightSel = regexp.MustCompile(`^:root\[data-look="([a-z][a-z0-9-]*)"\]:not\(\[data-appearance="cockpit"\]\)$`)
	lookDarkSel  = regexp.MustCompile(`^:root\[data-look="([a-z][a-z0-9-]*)"\]\[data-appearance="dark"\]$`)
	cssRule      = regexp.MustCompile(`(?s)([^{}]*)\{([^{}]*)\}`)
	hexColour    = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	// colourValue is the pattern the appearance test reads a palette colour by
	// (TestDarkSurfacedAppearancesAnswerEveryPaletteColour), so the two tests mean
	// the same thing by "a colour".
	colourValue = regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b|\b(rgb|rgba|hsl|hsla)\(|\b(white|black)\b`)
	// lookBrand are the brand tokens: declared once, in the light block, because an
	// organisation's own accent is applied inline over them and app.css derives the
	// dark shades from whichever accent is in force.
	lookBrand = []string{"--accent", "--accent-hover", "--accent-soft", "--accent-ink"}
)

// parseLooks reads looks.css into its blocks and fails on anything in the file
// that is not one: that is the tokens-only rule, enforced where the file is read so
// no other test can reason about a stylesheet that broke it.
func parseLooks(t *testing.T) []lookBlock {
	t.Helper()
	css := stripComments(readWeb(t, "looks.css"))
	for _, banned := range []string{"@", "url(", "!important", "expression("} {
		if strings.Contains(css, banned) {
			t.Fatalf("looks.css contains %q: a look is custom properties only — no at-rule, no file, no !important", banned)
		}
	}
	var blocks []lookBlock
	rest := css
	for _, m := range cssRule.FindAllStringSubmatch(css, -1) {
		rest = strings.Replace(rest, m[0], "", 1)
		sel := strings.TrimSpace(m[1])
		b := lookBlock{decls: map[string]string{}}
		if s := lookLightSel.FindStringSubmatch(sel); s != nil {
			b.id = s[1]
		} else if s := lookDarkSel.FindStringSubmatch(sel); s != nil {
			b.id, b.dark = s[1], true
		} else {
			t.Fatalf("looks.css has a rule for %q: a look may only be written as "+
				`:root[data-look="<id>"]:not([data-appearance="cockpit"]) and :root[data-look="<id>"][data-appearance="dark"] — `+
				"a component selector is how a look would reach into an editor", sel)
		}
		for _, d := range strings.Split(m[2], ";") {
			if d = strings.TrimSpace(d); d == "" {
				continue
			}
			name, value, ok := strings.Cut(d, ":")
			name, value = strings.TrimSpace(name), strings.TrimSpace(value)
			if !ok || !strings.HasPrefix(name, "--") {
				t.Fatalf("looks.css, %s: %q is not a custom property; a look declares tokens and nothing else", sel, d)
			}
			if _, dup := b.decls[name]; dup {
				t.Fatalf("looks.css, %s: %s is declared twice", sel, name)
			}
			b.decls[name] = value
			b.order = append(b.order, name)
		}
		blocks = append(blocks, b)
	}
	if strings.TrimSpace(rest) != "" {
		t.Fatalf("looks.css has text outside its rules: %q", strings.TrimSpace(rest))
	}
	return blocks
}

// lookPair returns the light and the dark block of one look.
func lookPair(t *testing.T, blocks []lookBlock, id string) (light, dark lookBlock) {
	t.Helper()
	var haveLight, haveDark bool
	for _, b := range blocks {
		if b.id != id {
			continue
		}
		if b.dark {
			dark, haveDark = b, true
		} else {
			light, haveLight = b, true
		}
	}
	if !haveLight || !haveDark {
		t.Fatalf("look %q needs a light and a dark block in looks.css (light: %v, dark: %v)", id, haveLight, haveDark)
	}
	return light, dark
}

// A look is tokens and nothing else, and every token it sets is one the console
// reads.
//
// The first half is parseLooks. The second is what keeps a look from being a
// placebo or a private vocabulary: a custom property app.css never declares in its
// palette is either a typo — the look silently does not apply — or the start of a
// second token set only looks know about.
func TestLooksAreTokensOnly(t *testing.T) {
	blocks := parseLooks(t)
	palette := rootBlock.FindStringSubmatch(stripComments(readWeb(t, "app.css")))
	if palette == nil {
		t.Fatal("app.css has no :root palette block")
	}
	known := map[string]bool{}
	for _, m := range regexp.MustCompile(`(--[a-zA-Z0-9-]+)\s*:`).FindAllStringSubmatch(palette[1], -1) {
		known[m[1]] = true
	}
	if len(known) < 20 {
		t.Fatalf("read only %d tokens from app.css's palette; the pattern no longer reads it", len(known))
	}
	for _, b := range blocks {
		for _, name := range b.order {
			if !known[name] {
				t.Errorf("look %q sets %s, which app.css's palette does not declare", b.id, name)
			}
		}
	}
}

// The server, the stylesheet and the settings card offer one list of looks.
//
// A name the server accepts without a block in looks.css is a look that can be
// chosen and changes nothing; a block the server does not know cannot be chosen;
// and a preview in the settings card that shows other colours than the look brings
// is a promise the look does not keep.
func TestLooksAreOneList(t *testing.T) {
	blocks := parseLooks(t)
	var inCSS []string
	for _, b := range blocks {
		if !slices.Contains(inCSS, b.id) {
			inCSS = append(inCSS, b.id)
		}
	}
	if !slices.Equal(inCSS, looks) {
		t.Errorf("looks.css has %v, the server offers %v (looks.go); same looks, same order", inCSS, looks)
	}
	if len(blocks) != 2*len(looks) {
		t.Errorf("looks.css has %d blocks for %d looks; each look is one light and one dark block", len(blocks), len(looks))
	}

	entry := regexp.MustCompile(`\{\s*id:\s*"([^"]+)",\s*name:\s*"[^"]+",\s*swatch:\s*\["([^"]+)",\s*"([^"]+)",\s*"([^"]+)"\]\s*\}`)
	js := readWeb(t, "theme.js")
	start := strings.Index(js, "export const LOOKS = [")
	if start < 0 {
		t.Fatal("theme.js no longer exports LOOKS")
	}
	list := js[start : start+strings.Index(js[start:], "];")]
	var inJS []string
	for _, m := range entry.FindAllStringSubmatch(list, -1) {
		inJS = append(inJS, m[1])
		if !validLook(m[1]) {
			continue // reported below, as a difference between the lists
		}
		light, _ := lookPair(t, blocks, m[1])
		for i, token := range []string{"--bg", "--surface", "--accent"} {
			if got, want := m[2+i], light.decls[token]; got != want {
				t.Errorf("theme.js previews look %q with %s for %s; looks.css declares %s", m[1], got, token, want)
			}
		}
	}
	if !slices.Equal(inJS, looks) {
		t.Errorf("theme.js LOOKS has %v, the server offers %v (looks.go); same looks, same order", inJS, looks)
	}
	if validLook("") || validLook("neon") {
		t.Error(`validLook accepts a name that is not a look; "" is the stock console, not a look`)
	}
}

// A look's dark block answers every colour its light block names.
//
// The light block is not scoped to the light appearance — a page that never sets
// data-appearance is a light page — so it also applies on a dark one, above
// app.css's dark palette. Whatever colour it names and the dark block forgets is
// therefore drawn in its light value on a dark page: a white panel, a pale canvas.
// The brand tokens are the exception by design, and the accent as text is the one
// colour the dark block must take from the organisation's brand before its own.
func TestLooksAnswerDarkForEveryLightColour(t *testing.T) {
	blocks := parseLooks(t)
	accentText := regexp.MustCompile(`^var\(--accent-on-dark,\s*#[0-9a-fA-F]{6}\)$`)
	for _, id := range looks {
		light, dark := lookPair(t, blocks, id)
		for _, name := range light.order {
			if slices.Contains(lookBrand, name) || !colourValue.MatchString(light.decls[name]) {
				continue
			}
			if _, ok := dark.decls[name]; !ok {
				t.Errorf("look %q names %s in its light block and not in its dark one, so a dark page draws the light value", id, name)
			}
		}
		for _, name := range lookBrand {
			if _, ok := light.decls[name]; !ok {
				t.Errorf("look %q does not declare %s; a look brings a whole accent or none of it", id, name)
			}
			if _, ok := dark.decls[name]; ok {
				t.Errorf("look %q declares %s in its dark block; the brand tokens are declared once, and app.css derives the dark shades", id, name)
			}
		}
		if v := dark.decls["--accent-text"]; !accentText.MatchString(v) {
			t.Errorf("look %q, dark: --accent-text is %q; it must read var(--accent-on-dark, #rrggbb) so an organisation's brand colour stays the link colour", id, v)
		}
		if _, ok := light.decls["--accent-text"]; ok {
			t.Errorf("look %q declares --accent-text in its light block; there it is the accent itself (app.css)", id)
		}
	}
}

// A look is never harder to read than the stock console.
//
// Each pairing the console sets text or a mark in is measured (WCAG 2.1 contrast)
// in the palette a look produces — the stock palette with the look's tokens over
// it — and has to reach its floor: 4.5:1 for text, 3:1 for a graphical mark, or
// the ratio the stock console itself has for that pairing where that is lower. The
// stock console is the bar on purpose. A look is chosen for a whole organisation by
// one person; nobody who reads the console should lose legibility to that choice.
//
// Two limits are not contrast. A light look stays a light page and a dark one a
// dark page, because the vendored editors keep their own light surfaces in the
// light appearance and only the dark appearance turns them over; and a dark surface
// is never lighter than the stock one, because theme.js lightens an organisation's
// brand colour until it reads on *that* surface (accentOnDark).
func TestLooksKeepTheConsoleReadable(t *testing.T) {
	blocks := parseLooks(t)
	app := stripComments(readWeb(t, "app.css"))
	decl := regexp.MustCompile(`(--[a-zA-Z0-9-]+)\s*:\s*([^;]+);`)
	read := func(body string) map[string]string {
		out := map[string]string{}
		for _, m := range decl.FindAllStringSubmatch(body, -1) {
			out[m[1]] = strings.TrimSpace(m[2])
		}
		return out
	}
	stockLightBlock := rootBlock.FindStringSubmatch(app)
	stockDarkBlock := regexp.MustCompile(`(?s):root\[data-appearance="dark"\]\s*\{(.*?)\}`).FindStringSubmatch(app)
	if stockLightBlock == nil || stockDarkBlock == nil {
		t.Fatal("app.css has no :root palette block or no dark one")
	}
	stockLight := read(stockLightBlock[1])
	stockDark := overlay(stockLight, read(stockDarkBlock[1]))
	// In dark the stock accent as text is a mix app.css writes out; its literal
	// stand-in here is the value that mix computes to for the stock blue.
	stockDark["--accent-text"] = mixHex(stockLight["--accent"], "#ffffff", 0.35)

	type pair struct {
		fg, bg string
		floor  float64
	}
	text := []pair{
		{"--text", "--surface", 4.5}, {"--text", "--bg", 4.5},
		{"--muted", "--surface", 4.5}, {"--muted", "--bg", 4.5},
		{"--accent-ink", "--accent", 4.5},
		{"--accent-text", "--surface", 4.5}, {"--accent-text", "--bg", 4.5}, {"--accent-text", "--accent-soft", 4.5},
		{"--danger", "--surface", 4.5}, {"--warn", "--surface", 4.5}, {"--ok", "--surface", 4.5},
		{"--diagram-label", "--diagram-shape-fill", 4.5},
		{"--diagram-shape-stroke", "--diagram-shape-fill", 3}, {"--diagram-shape-stroke", "--diagram-bg", 3},
		{"--mesh-ink", "--bg", 3}, {"--mesh-line", "--bg", 3}, {"--mesh-attention", "--bg", 3},
	}

	measured := 0
	check := func(id, appearance string, palette, stock map[string]string) {
		for _, p := range text {
			got, ok := paletteContrast(palette, p.fg, p.bg)
			base, okBase := paletteContrast(stock, p.fg, p.bg)
			if !ok || !okBase {
				t.Errorf("look %q, %s: %s on %s cannot be measured; both must resolve to a #rrggbb colour", id, appearance, p.fg, p.bg)
				continue
			}
			measured++
			// A hundredth of slack: the ratios are compared after rounding channels.
			if floor := math.Min(p.floor, base); got < floor-0.01 {
				t.Errorf("look %q, %s: %s on %s is %.2f:1; it needs %.2f:1 (WCAG floor %.1f, stock console %.2f)",
					id, appearance, p.fg, p.bg, got, floor, p.floor, base)
			}
		}
	}

	stockDarkSurface := luminance(stockDark["--surface"])
	for _, id := range looks {
		light, dark := lookPair(t, blocks, id)

		lightPalette := overlay(stockLight, light.decls)
		lightPalette["--accent-text"] = lightPalette["--accent"]
		stockLightText := overlay(stockLight, map[string]string{"--accent-text": stockLight["--accent"]})
		check(id, "light", lightPalette, stockLightText)

		// The dark palette as a browser computes it: app.css's dark block, the look's
		// light block over it (it applies there too), the look's dark block over that,
		// and the two shades app.css derives from the accent with !important.
		darkPalette := overlay(overlay(stockDark, light.decls), dark.decls)
		darkPalette["--accent-text"] = strings.TrimSuffix(strings.TrimSpace(strings.SplitN(dark.decls["--accent-text"], ",", 2)[1]), ")")
		darkPalette["--accent-soft"] = mixHex(darkPalette["--surface"], darkPalette["--accent"], 0.22)
		stockDarkText := overlay(stockDark, map[string]string{
			"--accent-soft": mixHex(stockDark["--surface"], stockDark["--accent"], 0.22),
		})
		check(id, "dark", darkPalette, stockDarkText)

		for _, token := range []string{"--bg", "--surface", "--diagram-bg"} {
			if l := luminance(lightPalette[token]); l < 0.8 {
				t.Errorf("look %q, light: %s has luminance %.2f; a light look stays a light page (0.80 or more)", id, token, l)
			}
		}
		if l := luminance(darkPalette["--surface"]); l > stockDarkSurface+1e-9 {
			t.Errorf("look %q, dark: --surface (%s) is lighter than the stock dark surface (%s); a brand colour is lightened to read on that one",
				id, darkPalette["--surface"], stockDark["--surface"])
		}
		for _, token := range []string{"--bg", "--diagram-bg"} {
			if luminance(darkPalette[token]) > luminance(darkPalette["--surface"])+1e-9 {
				t.Errorf("look %q, dark: %s is lighter than --surface; a card stands on the page, not below it", id, token)
			}
		}
	}
	// Non-vacuous: every look, both appearances, every pairing.
	if want := len(looks) * 2 * len(text); measured != want {
		t.Errorf("measured %d pairings, want %d", measured, want)
	}
}

// overlay returns base with over's declarations on top.
func overlay(base, over map[string]string) map[string]string {
	out := make(map[string]string, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// paletteContrast is the WCAG 2.1 contrast of two tokens of a palette, following a
// plain var(--other) reference once; ok is false when either is not a #rrggbb colour.
func paletteContrast(palette map[string]string, fg, bg string) (ratio float64, ok bool) {
	resolve := func(name string) (string, bool) {
		v := palette[name]
		if ref := regexp.MustCompile(`^var\((--[a-zA-Z0-9-]+)\)$`).FindStringSubmatch(v); ref != nil {
			v = palette[ref[1]]
		}
		if !hexColour.MatchString(v) {
			// The stock diagram tokens are written as hsl(225, 10%, 15%).
			if v == "hsl(225, 10%, 15%)" {
				return "#22242a", true
			}
			return "", false
		}
		return v, true
	}
	a, okA := resolve(fg)
	b, okB := resolve(bg)
	if !okA || !okB {
		return 0, false
	}
	la, lb := luminance(a), luminance(b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05), true
}

func hexChannels(hex string) [3]float64 {
	var out [3]float64
	for i := range out {
		n, err := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		if err != nil {
			panic(fmt.Sprintf("not a #rrggbb colour: %q", hex))
		}
		out[i] = float64(n)
	}
	return out
}

// luminance is WCAG 2.1's relative luminance of a #rrggbb colour, as theme.js
// computes it (relativeLuminance).
func luminance(hex string) float64 {
	c := hexChannels(hex)
	lin := func(v float64) float64 {
		v /= 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c[0]) + 0.7152*lin(c[1]) + 0.0722*lin(c[2])
}

// mixHex blends amount of other into base in sRGB, as theme.js's mix and a
// `color-mix(in srgb, …)` do.
func mixHex(base, other string, amount float64) string {
	a, b := hexChannels(base), hexChannels(other)
	var out [3]int
	for i := range out {
		out[i] = int(math.Round(a[i]*(1-amount) + b[i]*amount))
	}
	return fmt.Sprintf("#%02x%02x%02x", out[0], out[1], out[2])
}
