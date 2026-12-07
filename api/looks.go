package api

import "slices"

// looks are the ready-made looks an organisation can choose for the Console
// (ADR-draft-ready-made-looks), in the order the Console offers them. A look is a
// palette and a corner radius, written as custom properties in web/looks.css and
// selected by `data-look` on the document root; the server only keeps the name.
//
// The list is the single place a name becomes valid. The stylesheet has a block
// pair per name and theme.js a preview per name, and TestLooksAreOneList holds the
// three together, so a look cannot be offered without a palette or stored without
// being offered.
var looks = []string{"ocean", "forest", "sunset", "berry", "swiss", "capacity"}

// validLook reports whether name is one of looks. The empty name is not a look: it
// is the stock console, and callers treat it as "none chosen".
func validLook(name string) bool { return slices.Contains(looks, name) }
