package catalog

import (
	"errors"
	"net/url"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// A reference is an entry the shop lists so that something obtained in another
// portal is found where a person looks, and opens instead of ordering (ADR-0569).
//
// It is an item rather than a link beside the items because findability is the
// whole of the need: a link in a navigation bar is not a row under the heading
// somebody opened and does not answer a search. And it is a kind of its own rather
// than an ordinary product with a process that hands out the address, because that
// process would leave an order, an approval and an inventory row behind for
// something Atlas never delivered.
//
// So the rule every orderable item owes — a lifecycle (checkBindings) — is not
// loosened for it. A reference is held to a different rule instead: it promises
// nothing Atlas would have to keep, and publishing refuses every field that would
// say otherwise.

// maxReferenceAddress bounds an address. Browsers and proxies differ in what they
// accept beyond it, and an address longer than this is a payload, not a portal.
const maxReferenceAddress = 2048

// ReferenceAddress checks an address a reference may open and returns it as the
// shop will open it (ADR-0569 § 4).
//
// It is the one place the rule lives, called where an address is written and again
// where a catalogue is published, because a catalogue document import and the API
// write drafts too. The address reaches every reader of the shop, so it is held
// narrowly:
//
//   - an absolute https address with a host — no other scheme, so no javascript:,
//     data: or file:, and no plain http a network in between could rewrite;
//   - no user information, which is how an address shows one host and opens another
//     (https://portal.example@attacker.example);
//   - no whitespace, control characters or backslashes, which browsers read in ways
//     a parser on the server does not;
//   - at most [maxReferenceAddress] bytes.
//
// Surrounding whitespace is what a pasted address brings along and is dropped. The
// result is re-serialised by net/url, so what an editor saw after saving is what the
// shop opens. The server never fetches it.
func ReferenceAddress(raw string) (string, error) {
	addr := strings.TrimSpace(raw)
	switch {
	case addr == "":
		return "", errors.New("names no address")
	case len(addr) > maxReferenceAddress:
		return "", errors.New("is longer than 2048 bytes")
	}
	for _, r := range addr {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '\\' {
			return "", errors.New("contains whitespace, a control character or a backslash")
		}
	}
	u, err := url.Parse(addr)
	if err != nil {
		return "", errors.New("is not an address: " + err.Error())
	}
	switch {
	case u.Scheme != "https":
		return "", errors.New("is not an https address; a reference opens https addresses only")
	case u.Opaque != "" || u.Host == "" || u.Hostname() == "":
		return "", errors.New("names no host; a reference opens an absolute https address")
	case u.User != nil:
		return "", errors.New("carries user information before its host; an address that " +
			"shows one host and opens another is refused")
	}
	return u.String(), nil
}

// normaliseReference puts every address of a reference into the form the shop
// opens, or says which one it cannot. A save calls it so the stored draft holds
// what the Console then shows; an address it refuses is refused there, before the
// Console has to draw it.
func normaliseReference(ref *Reference) (*Reference, error) {
	if ref == nil {
		return nil, nil
	}
	out := ref.Copy()
	if strings.TrimSpace(out.URL) != "" {
		u, err := ReferenceAddress(out.URL)
		if err != nil {
			return nil, errors.New("the reference address " + err.Error())
		}
		out.URL = u
	}
	for lang, raw := range out.URLs {
		u, err := ReferenceAddress(raw)
		if err != nil {
			return nil, errors.New("the reference address for " + lang + " " + err.Error())
		}
		out.URLs[lang] = u
	}
	return out, nil
}

// checkReference holds what a reference owes to publish, and refuses a reference
// address on an item that is not one. languages are the declared languages of the
// catalogue being published; nil skips the check of the overrides' language tags.
func checkReference(it Item, languages []string, add func(Problem)) {
	if !it.IsReference() {
		if it.Reference != nil {
			add(Problem{Item: it.ID, Message: "carries a reference address and is not a reference; " +
				"only an item of kind \"reference\" opens an address"})
		}
		return
	}
	if it.Reference == nil || strings.TrimSpace(it.Reference.URL) == "" {
		add(Problem{Item: it.ID, Message: "is a reference and names no address; " +
			"a reference is the address it opens"})
	} else if _, err := ReferenceAddress(it.Reference.URL); err != nil {
		add(Problem{Item: it.ID, Message: "is a reference whose address " + err.Error()})
	}
	if it.Reference != nil {
		langs := make([]string, 0, len(it.Reference.URLs))
		for lang := range it.Reference.URLs {
			langs = append(langs, lang)
		}
		sort.Strings(langs)
		for _, lang := range langs {
			if languages != nil && !slices.Contains(languages, lang) {
				add(Problem{Item: it.ID, Message: "is a reference with an address for " + lang +
					", which the catalogue does not declare; nobody would ever be sent there"})
			}
			if _, err := ReferenceAddress(it.Reference.URLs[lang]); err != nil {
				add(Problem{Item: it.ID, Message: "is a reference whose address for " + lang + " " +
					err.Error()})
			}
		}
	}
	for _, field := range promisedBy(it) {
		add(Problem{Item: it.ID, Message: "is a reference and " + field + "; a reference is " +
			"obtained in another portal, and Atlas promises nothing about it — leave it out"})
	}
}

// promisedBy names every field of a reference that would say Atlas fulfils,
// approves, grants or prices it. A price and a service level are only shown, and
// are refused anyway: shown by Atlas they read as a price and a level Atlas stands
// behind, and nobody keeps them in step with the other portal (ADR-0569 § 2).
func promisedBy(it Item) []string {
	var out []string
	say := func(cond bool, what string) {
		if cond {
			out = append(out, what)
		}
	}
	say(strings.TrimSpace(it.ProvisionProcess) != "", "binds a provision process")
	say(strings.TrimSpace(it.DeprovisionProcess) != "", "binds a deprovision process")
	say(strings.TrimSpace(it.LifecycleProcess) != "", "binds a lifecycle process")
	say(len(it.Operations) > 0, "names operations")
	say(len(it.Actions) > 0, "names actions")
	say(it.LifecycleForm != "", "names a lifecycle form")
	say(len(it.Variants) > 0, "offers variants")
	say((it.Approval.Kind != "" && it.Approval.Kind != KindNone) || it.Approval.Ref != "",
		"carries an approval rule")
	say(it.ConfigForm != "", "asks a configuration form")
	say(len(it.Targets) > 0, "names target references")
	say(it.MaxDays != 0, "limits how long it is held")
	say(it.MultipleAllowed, "may be held more than once")
	say(len(it.CommandedBy) > 0, "names applications that may command it")
	say(len(it.OrderableBy) > 0, "names applications that may order it")
	say(len(it.Eligible) > 0, "narrows who may receive it")
	say(it.Price != "", "names a price")
	say(it.ServiceLevel != nil, "names a service level")
	return out
}

// checkReferenceEdges refuses every edge that starts or ends at a reference. A
// reference is not part of a Marktleistung, because a Marktleistung is provisioned
// and a reference cannot be; it precedes nothing, because it is never provisioned;
// and it conflicts with nothing, because it is never held.
func checkReferenceEdges(in Input, byID map[string]Item, add func(Problem)) {
	for _, e := range in.Edges {
		ends := []string{e.From, e.To}
		if e.From == e.To {
			ends = ends[:1]
		}
		for _, end := range ends {
			if it, ok := byID[end]; ok && it.IsReference() {
				add(Problem{Item: end, Message: "is a reference and is joined to " + otherEnd(e, end) +
					" by a " + string(e.Kind) + " edge; a reference stands alone, because it is " +
					"never ordered, provisioned or held"})
			}
		}
	}
}

// otherEnd is the end of an edge that is not id.
func otherEnd(e Edge, id string) string {
	if e.From == id {
		return e.To
	}
	return e.From
}
