package expr

import (
	"sort"

	"github.com/pblumer/feel"
	"github.com/pblumer/feel/builtins"
)

// MemberReads reports which members of the variable root an expression reads by path,
// root.NAME, and whether it also reads root in any other way: as a whole, inside a
// filter, or as the argument of a call. members is sorted and unique.
//
// It reads the syntax tree the engine compiles, so a member is found where FEEL finds
// one, whatever the spacing. A name the expression binds itself (an iterator, a
// function parameter, a context key) is not root even when it is spelled the same, and
// is left out. A source that does not parse yields nothing: the compile reports the
// syntax error.
//
// It is a deploy-time reading, used where a caller wants to know what a condition over
// a namespace needs without evaluating it: the conditional start event's members of
// environment (ADR-draft-environment-values-conditional-start).
func MemberReads(src, root string) (members []string, whole bool) {
	reg := builtins.Default()
	ast, err := feel.ParseWithNames(src, reg)
	if err != nil || ast == nil {
		return nil, false
	}
	c := &callCheck{reg: reg, bound: map[string]bool{"item": true}}
	c.collectBindings(ast)
	if c.bound[root] {
		return nil, false
	}
	seen := map[string]bool{}
	var walk func(e feel.Expr)
	walk = func(e feel.Expr) {
		switch n := e.(type) {
		case *feel.PathExpr:
			if ref, ok := n.X.(*feel.NameRef); ok && ref.Name == root {
				if !seen[n.Name] {
					seen[n.Name] = true
					members = append(members, n.Name)
				}
				return
			}
		case *feel.NameRef:
			if n.Name == root {
				whole = true
			}
			return
		}
		c.each(e, walk)
	}
	walk(ast)
	sort.Strings(members)
	return members, whole
}
