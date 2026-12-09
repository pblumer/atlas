package index

import (
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/pblumer/atlas/api/graphmodel"
)

// postings map name and identity tokens to the nodes that carry them (ADR-0589 §7).
// They are the only text the index keeps: lower-cased tokens, never a whole label.
type postings struct {
	tokens []string  // sorted
	lists  [][]int32 // lists[i] are the nodes of tokens[i], ascending
}

// tokens splits s into lower-cased runs of letters and digits.
func tokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// nodeTokens are a node's search tokens: its owner's label and the parts of its
// identity. A search by canonical id reads the nodes, which are sorted by it.
func nodeTokens(id graphmodel.ID, label string) []string {
	return append(tokens(label), tokens(strings.Join(id.Parts(), " "))...)
}

func postingsOf(nodes []nodeRec, labels map[graphmodel.ID]string) postings {
	by := map[string][]int32{}
	for i, n := range nodes {
		for _, t := range nodeTokens(n.id, labels[n.id]) {
			if l := by[t]; len(l) == 0 || l[len(l)-1] != int32(i) {
				by[t] = append(l, int32(i))
			}
		}
	}
	p := postings{tokens: make([]string, 0, len(by))}
	for t := range by {
		p.tokens = append(p.tokens, t)
	}
	slices.Sort(p.tokens)
	p.lists = make([][]int32, len(p.tokens))
	for i, t := range p.tokens {
		p.lists[i] = by[t]
	}
	return p
}

// match returns the nodes with a token that starts with prefix, ascending and
// distinct. An empty prefix matches nothing.
func (p postings) match(prefix string) []int32 {
	prefix = strings.ToLower(prefix)
	if prefix == "" {
		return nil
	}
	i := sort.SearchStrings(p.tokens, prefix)
	var out []int32
	for ; i < len(p.tokens) && strings.HasPrefix(p.tokens[i], prefix); i++ {
		out = append(out, p.lists[i]...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
