package expr

import (
	"strings"
	"testing"
)

// MemberReads names the members a condition reads under one root, and says when it
// reads the root as a whole — what a conditional start's instance is seeded with
// (ADR-draft-environment-values-conditional-start).
func TestMemberReads(t *testing.T) {
	for _, tc := range []struct {
		src     string
		members string
		whole   bool
	}{
		{"environment.stock < 20", "stock", false},
		{"environment.stock < environment.minimum and environment.stock > 0", "minimum,stock", false},
		{"count(get entries(environment)) > 3", "", true},
		{"environment.stock < 20 or environment = null", "stock", true},
		{"amount > 100", "", false},
		{"if environment.open then environment.level else 0", "level,open", false},
	} {
		members, whole := MemberReads(tc.src, "environment")
		if strings.Join(members, ",") != tc.members || whole != tc.whole {
			t.Errorf("%s: members = %v whole = %v, want %q and %v", tc.src, members, whole, tc.members, tc.whole)
		}
	}
	if members, whole := MemberReads("this is ((( not feel", "environment"); len(members) != 0 || whole {
		t.Errorf("an expression that does not parse = %v %v, want nothing", members, whole)
	}
}
