package graphmodel

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Errors of [Parse] and [New]. Each wraps the id it refused.
var (
	// ErrMalformed: the text does not follow its kind's grammar.
	ErrMalformed = errors.New("graphmodel: malformed id")
	// ErrUnknownKind: the kind is not declared in the catalogue.
	ErrUnknownKind = errors.New("graphmodel: unknown kind")
	// ErrResolutionState: the id spells a resolution state (unresolved, restricted,
	// retired), which is an attribute, never part of an id (semantic model §1 rule 1).
	ErrResolutionState = errors.New("graphmodel: resolution state is not part of an id")
	// ErrTenantPrefix: the id carries a <tenant>~ prefix. The grammar reserves it,
	// and tenancy is not in the first slice (semantic model §1 rule 4).
	ErrTenantPrefix = errors.New("graphmodel: tenant prefix is reserved")
)

// resolutionStates are the words the landscape mesh once put into ids (AKE1S F2).
var resolutionStates = map[string]bool{"unresolved": true, "restricted": true, "retired": true}

// shape is the grammar of a kind's identity.
type shape uint8

const (
	shapeOne       shape = iota + 1 // <key>
	shapeTwo                        // <a>/<b>
	shapeVersioned                  // <a>/<b>@<version>
	shapeUUID                       // a lowercase UUIDv7, minted by the native store
	shapeThree                      // <a>/<b>/<c>
)

// ID is a canonical node id, kind:identity (ADR-0420 §3, semantic model §1). It is
// comparable, so it serves as a map key. The zero ID is no node.
type ID struct {
	kind     string
	identity string
}

// Kind returns the id's kind.
func (id ID) Kind() string { return id.kind }

// IsZero reports whether id is the zero ID.
func (id ID) IsZero() bool { return id.kind == "" }

// String returns the id as text, kind:identity. The zero ID is "".
func (id ID) String() string {
	if id.IsZero() {
		return ""
	}
	return id.kind + ":" + id.identity
}

// Parts returns the identity's parts as its kind's grammar splits them: one for
// <key> and <uuid>, two for <a>/<b>, three for <a>/<b>@<version> and <a>/<b>/<c>. New(id.Kind(),
// id.Parts()...) returns id.
func (id ID) Parts() []string {
	if id.IsZero() {
		return nil
	}
	k, _ := KindOf(id.kind)
	switch k.shape {
	case shapeTwo:
		return strings.SplitN(id.identity, "/", 2)
	case shapeThree:
		return strings.SplitN(id.identity, "/", 3)
	case shapeVersioned:
		a, rest, _ := strings.Cut(id.identity, "/")
		b, v, _ := strings.Cut(rest, "@")
		return []string{a, b, v}
	default:
		return []string{id.identity}
	}
}

// Parse reads a canonical id. It refuses an undeclared kind, an identity that does
// not follow its kind's grammar, a resolution state spelled into the id, and the
// reserved tenant prefix.
func Parse(s string) (ID, error) {
	kind, identity, ok := strings.Cut(s, ":")
	if strings.Contains(kind, "~") {
		return ID{}, fmt.Errorf("%w: %q", ErrTenantPrefix, s)
	}
	if !ok || kind == "" || identity == "" {
		return ID{}, fmt.Errorf("%w: %q is not kind:identity", ErrMalformed, s)
	}
	if resolutionStates[kind] {
		return ID{}, fmt.Errorf("%w: %q", ErrResolutionState, s)
	}
	k, known := KindOf(kind)
	if !known {
		return ID{}, fmt.Errorf("%w: %q in %q", ErrUnknownKind, kind, s)
	}
	if !k.shape.valid(identity) {
		return ID{}, fmt.Errorf("%w: %q does not match %s", ErrMalformed, s, k.Identity)
	}
	return ID{kind: kind, identity: identity}, nil
}

// MustParse is Parse for ids written into code and tests. It panics on an error.
func MustParse(s string) ID {
	id, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return id
}

// New builds a canonical id from its kind and its parts, as [ID.Parts] returns them.
func New(kind string, parts ...string) (ID, error) {
	if resolutionStates[kind] {
		return ID{}, fmt.Errorf("%w: %q", ErrResolutionState, kind)
	}
	k, known := KindOf(kind)
	if !known {
		return ID{}, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	var identity string
	switch {
	case k.shape == shapeTwo && len(parts) == 2:
		identity = parts[0] + "/" + parts[1]
	case k.shape == shapeThree && len(parts) == 3:
		identity = parts[0] + "/" + parts[1] + "/" + parts[2]
	case k.shape == shapeVersioned && len(parts) == 3:
		identity = parts[0] + "/" + parts[1] + "@" + parts[2]
	case (k.shape == shapeOne || k.shape == shapeUUID) && len(parts) == 1:
		identity = parts[0]
	default:
		return ID{}, fmt.Errorf("%w: %s takes the parts of %s, not %d", ErrMalformed, kind, k.Identity, len(parts))
	}
	return Parse(kind + ":" + identity)
}

func (sh shape) valid(identity string) bool {
	switch sh {
	case shapeTwo:
		a, b, ok := strings.Cut(identity, "/")
		return ok && validSegment(a) && validSegment(b)
	case shapeThree:
		parts := strings.Split(identity, "/")
		return len(parts) == 3 && validSegment(parts[0]) && validSegment(parts[1]) && validSegment(parts[2])
	case shapeVersioned:
		a, rest, ok := strings.Cut(identity, "/")
		if !ok {
			return false
		}
		b, v, ok := strings.Cut(rest, "@")
		return ok && validSegment(a) && validSegment(b) && validVersion(v)
	case shapeUUID:
		return validUUIDv7(identity)
	default:
		return validSegment(identity)
	}
}

// validSegment admits one non-empty part of an identity: valid UTF-8, printable, no
// space, and none of the characters the grammar uses as separators (: / @) or
// reserves (~).
func validSegment(s string) bool {
	if s == "" || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) || unicode.IsSpace(r) || strings.ContainsRune(":/@~", r) {
			return false
		}
	}
	return true
}

// validVersion admits a definition version: a positive int32 in decimal, without a
// leading zero.
func validVersion(s string) bool {
	if s == "" || s[0] == '0' {
		return false
	}
	n, err := strconv.ParseInt(s, 10, 32)
	return err == nil && n > 0
}

// validUUIDv7 admits a lowercase, hyphenated UUID of version 7 and the RFC 9562
// variant (semantic model §1 rule 3: minted ids are UUIDv7, never recycled).
func validUUIDv7(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
				return false
			}
		}
	}
	return s[14] == '7' && strings.IndexByte("89ab", s[19]) >= 0
}
