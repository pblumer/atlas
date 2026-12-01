package api

import (
	"strings"
	"testing"
)

// The actions of a position given back are greyed out in "My services".
//
// The shop asks for a position's actions when its entry is opened and keeps the
// answer until the next one arrives. A position given back was no longer asked, so
// the answer read while it was still held stayed — every button available — and a
// press drew the server's 409 ("an action is asked only of a held right"). The
// position's own status now decides before the cached answer does.

// TestAGivenBackPositionOffersNoAction.
func TestAGivenBackPositionOffersNoAction(t *testing.T) {
	src := readWeb(t, "shop.js")
	buttons := webRegion(t, src, "function actionButtons(", "\n}")
	for _, half := range []struct{ needle, why string }{
		{"const gone = line.status !== 'done';", "the buttons do not ask whether the position is still held"},
		{"disabled: state.busy || gone || !a.available,", "a button of a position given back can still be pressed"},
		{"t('action.gone')", "a greyed button does not say why it is greyed"},
	} {
		if !strings.Contains(buttons, half.needle) {
			t.Errorf("actionButtons does not read %q: %s", half.needle, half.why)
		}
	}
	if !strings.Contains(webRegion(t, src, "function openAction(", "\n}"), "if (line.status !== 'done') return;") {
		t.Error("an action of a position given back can still be opened and sent")
	}
	if !strings.Contains(webRegion(t, src, "function actionPanel(", "\n}"), "if (line.status !== 'done') return null;") {
		t.Error("a form opened while the position was held stays open after it is given back")
	}
	ask := webRegion(t, src, "function askLineActions(", "\n}")
	if !strings.Contains(ask, "lineGone(l)") {
		t.Error("a position given back is not asked for its actions, so after a reload " +
			"they vanish instead of standing greyed out, and before one the held answer stays")
	}
}
