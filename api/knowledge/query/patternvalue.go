package query

import (
	"cmp"
	"math"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/api/knowledge/index"
)

// order is the total order of ORDER BY, min and max, ascending: nodes, then
// relationships, lists, lists of relationships, paths, strings, booleans, numbers,
// and null last. Nodes order by id, numbers by value across integers and floats.
func order(a, b any) int {
	if c := cmp.Compare(rank(a), rank(b)); c != 0 {
		return c
	}
	switch x := a.(type) {
	case index.Ref:
		return cmp.Compare(x, b.(index.Ref))
	case relVal:
		return orderRel(x, b.(relVal))
	case []any:
		y := b.([]any)
		for i := range min(len(x), len(y)) {
			if c := order(x[i], y[i]); c != 0 {
				return c
			}
		}
		return cmp.Compare(len(x), len(y))
	case hopsVal:
		return orderRels(x.rels, b.(hopsVal).rels)
	case pathVal:
		y := b.(pathVal)
		for i := range min(len(x.nodes), len(y.nodes)) {
			if c := cmp.Compare(x.nodes[i], y.nodes[i]); c != 0 {
				return c
			}
		}
		if c := cmp.Compare(len(x.nodes), len(y.nodes)); c != 0 {
			return c
		}
		return orderRels(x.rels, y.rels)
	case string:
		return strings.Compare(x, b.(string))
	case bool:
		y := b.(bool)
		switch {
		case x == y:
			return 0
		case !x:
			return -1
		}
		return 1
	case nil:
		return 0
	}
	c, _ := compare(a, b) // two numbers
	return c
}

func rank(v any) int {
	switch v.(type) {
	case index.Ref:
		return 0
	case relVal:
		return 1
	case []any:
		return 2
	case hopsVal:
		return 3
	case pathVal:
		return 4
	case string:
		return 5
	case bool:
		return 6
	case int64, float64:
		return 7
	}
	return 8 // null
}

func orderRel(a, b relVal) int {
	x, y := a.key(), b.key()
	return cmp.Or(cmp.Compare(x.subject, y.subject), cmp.Compare(x.object, y.object),
		strings.Compare(x.kind, y.kind), strings.Compare(x.stmt.String(), y.stmt.String()), strings.Compare(x.element, y.element))
}

func orderRels(a, b []relVal) int {
	for i := range min(len(a), len(b)) {
		if c := orderRel(a[i], b[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

// keyOf is a value's key for DISTINCT and grouping: equal keys for equal values,
// numbers equal by value across integers and floats, and nulls equal to each other.
func keyOf(v any) string {
	var b strings.Builder
	writeKey(&b, v)
	return b.String()
}

func writeKey(b *strings.Builder, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("~")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case int64:
		b.WriteString("#" + strconv.FormatInt(x, 10))
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < 1<<53 {
			b.WriteString("#" + strconv.FormatInt(int64(x), 10))
		} else {
			b.WriteString("#" + strconv.FormatFloat(x, 'g', -1, 64))
		}
	case string:
		b.WriteString(strconv.Quote(x))
	case index.Ref:
		b.WriteString("n" + strconv.Itoa(int(x)))
	case relVal:
		writeRel(b, x)
	case hopsVal:
		b.WriteString("h")
		writeRels(b, x.rels)
	case pathVal:
		b.WriteString("p")
		for _, n := range x.nodes {
			b.WriteString(" n" + strconv.Itoa(int(n)))
		}
		writeRels(b, x.rels)
	case []any:
		b.WriteString("[")
		for _, y := range x {
			writeKey(b, y)
			b.WriteString(",")
		}
		b.WriteString("]")
	}
}

func writeRel(b *strings.Builder, r relVal) {
	k := r.key()
	b.WriteString("r" + strconv.Itoa(int(k.subject)) + " " + strconv.Itoa(int(k.object)) + " " + strconv.Quote(k.kind) + " " + k.stmt.String() + " " + strconv.Quote(k.element))
}

func writeRels(b *strings.Builder, rs []relVal) {
	b.WriteString("[")
	for _, r := range rs {
		writeRel(b, r)
		b.WriteString(",")
	}
	b.WriteString("]")
}

// acc accumulates one aggregate of one group. Every aggregate but count(*) skips
// null; sum and avg are null when they meet a value that is not a number.
type acc struct {
	a    Agg
	seen map[string]bool
	n    int64
	list []any
	best any
	isum int64
	fsum float64
	frac bool // a float was summed
	bad  bool // a value that is not a number was summed
}

func newAcc(a Agg) *acc {
	return &acc{a: a, seen: map[string]bool{}, list: []any{}}
}

func (a *acc) add(r *rowCtx) {
	if a.a.X == nil {
		a.n++
		return
	}
	v := a.a.X.eval(r)
	if v == nil {
		return
	}
	if a.a.Distinct {
		k := keyOf(v)
		if a.seen[k] {
			return
		}
		a.seen[k] = true
	}
	a.n++
	switch a.a.Fn {
	case "collect":
		a.list = append(a.list, v)
	case "min":
		if a.best == nil || order(v, a.best) < 0 {
			a.best = v
		}
	case "max":
		if a.best == nil || order(v, a.best) > 0 {
			a.best = v
		}
	case "sum", "avg":
		switch x := v.(type) {
		case int64:
			a.isum += x
			a.fsum += float64(x)
		case float64:
			a.frac = true
			a.fsum += x
		default:
			a.bad = true
		}
	}
}

func (a *acc) result() any {
	switch a.a.Fn {
	case "count":
		return a.n
	case "collect":
		return a.list
	case "min", "max":
		return a.best
	}
	if a.bad || (a.a.Fn == "avg" && a.n == 0) {
		return nil
	}
	if a.a.Fn == "avg" {
		return a.fsum / float64(a.n)
	}
	if a.frac {
		return a.fsum
	}
	return a.isum
}
