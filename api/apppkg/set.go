package apppkg

import (
	"encoding/json"
	"fmt"
	"strings"
)

// A package set (ADR-draft-application-package-set) is several application packages
// that move together: one folder per application, each a package as it would be
// alone, and the shop — the catalogues that sell them — once, beside the folders.
//
//	atlas-packages.json                       which folders hold a package
//	<folder>/atlas.json, <folder>/…           one application's package
//	katalog.json, fragen.json, antworten.json the catalogues, for all of them
//
// The shop sits at the root because a catalogue is not one application's: its
// products may run on processes of several, and a catalogue carried in each of their
// packages would be imported once per application and asked about each time.

// SetFile names the manifest at the root of a package set.
const SetFile = "atlas-packages.json"

// SetFormatVersion is the version this code writes and the newest it reads.
const SetFormatVersion = 1

// Set is atlas-packages.json.
type Set struct {
	FormatVersion int        `json:"formatVersion"`
	Packages      []SetEntry `json:"packages"`
}

// SetEntry is one application of a set: the folder its package is in, and the key
// and name its manifest carries, so a reader can list a set without opening it.
type SetEntry struct {
	Path string `json:"path"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// Folder is the folder an application's package takes in a set: its key, as far as
// a key is a file name on every system, made different from every folder in taken.
// It records the folder in taken.
func Folder(key string, taken map[string]bool) string {
	var b strings.Builder
	for _, r := range strings.ToLower(key) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "application"
	}
	name := base
	for n := 2; taken[name]; n++ {
		name = fmt.Sprintf("%s-%d", base, n)
	}
	taken[name] = true
	return name
}

// ReadSet reads atlas-packages.json and holds it to what a reader relies on: a
// version it knows, at least one package, and every package in a folder of its own
// directly under the root — a path is data, and one that leaves the set or names the
// root would have a reader take files that are not that package's.
func ReadSet(raw []byte) (Set, error) {
	var set Set
	if err := json.Unmarshal(raw, &set); err != nil {
		return set, fmt.Errorf("%s: %w", SetFile, err)
	}
	if set.FormatVersion < 1 || set.FormatVersion > SetFormatVersion {
		return set, fmt.Errorf("%s has format version %d; this atlas reads up to %d", SetFile, set.FormatVersion, SetFormatVersion)
	}
	if len(set.Packages) == 0 {
		return set, fmt.Errorf("%s names no package", SetFile)
	}
	seen := map[string]bool{}
	for _, p := range set.Packages {
		if p.Path == "" || p.Path == "." || p.Path == ".." || strings.ContainsAny(p.Path, `/\`) {
			return set, fmt.Errorf("%s names the folder %q; a package's folder lies directly under the set", SetFile, p.Path)
		}
		if seen[p.Path] {
			return set, fmt.Errorf("%s names the folder %q twice", SetFile, p.Path)
		}
		seen[p.Path] = true
	}
	return set, nil
}
