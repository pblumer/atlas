package query

import (
	"strings"
	"time"

	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
)

// rowCtx evaluates expressions over one row. Comparison follows openCypher's
// three-valued logic: null (nil) where a value is missing or of the wrong type, and
// WHERE keeps a row only when its condition is true.
type rowCtx struct {
	m   *matcher
	row []any
}

func (e Const) eval(*rowCtx) any { return e.Value }

func (e ListOf) eval(r *rowCtx) any {
	out := make([]any, len(e.Items))
	for i, x := range e.Items {
		out[i] = x.eval(r)
	}
	return out
}

func (e SlotRef) eval(r *rowCtx) any { return r.row[e.Slot] }

func (e PropOf) eval(r *rowCtx) any {
	switch v := r.row[e.Slot].(type) {
	case index.Ref:
		if observedKey(e.Key) {
			return r.m.observedNode(v, e.Key)
		}
		return r.m.nodeProp(v, e.Key)
	case relVal:
		if observedKey(e.Key) {
			return r.m.taken(v)
		}
		return relProp(v, e.Key)
	}
	return nil
}

func (e Op) eval(r *rowCtx) any {
	switch e.Op {
	case "AND", "OR":
		return logic(e.Op, e.L.eval(r), e.R.eval(r))
	}
	l, rv := e.L.eval(r), e.R.eval(r)
	switch e.Op {
	case "=":
		return equal3(l, rv)
	case "<>":
		return not3(equal3(l, rv))
	case "IN":
		return in3(l, rv)
	case "STARTS WITH", "ENDS WITH", "CONTAINS":
		a, ok1 := l.(string)
		b, ok2 := rv.(string)
		if !ok1 || !ok2 {
			return nil
		}
		switch e.Op {
		case "STARTS WITH":
			return strings.HasPrefix(a, b)
		case "ENDS WITH":
			return strings.HasSuffix(a, b)
		}
		return strings.Contains(a, b)
	}
	c, ok := compare(l, rv)
	if !ok {
		return nil
	}
	switch e.Op {
	case "<":
		return c < 0
	case "<=":
		return c <= 0
	case ">":
		return c > 0
	}
	return c >= 0
}

func (e Not) eval(r *rowCtx) any { return not3(e.X.eval(r)) }

func (e Neg) eval(r *rowCtx) any {
	switch v := e.X.eval(r).(type) {
	case int64:
		return -v
	case float64:
		return -v
	}
	return nil
}

func (e Null) eval(r *rowCtx) any { return (e.X.eval(r) == nil) != e.Not }

// Agg is read by the projection that groups; as an expression it is nothing.
func (Agg) eval(*rowCtx) any { return nil }

func (e Exists) eval(r *rowCtx) any { return r.m.sub(e, r.row) }

func (e Fn) eval(r *rowCtx) any {
	p, ok := r.row[e.Slot].(pathVal)
	if !ok {
		return nil
	}
	switch e.Name {
	case "length":
		return int64(len(p.rels))
	case "nodes":
		out := make([]any, len(p.nodes))
		for i, n := range p.nodes {
			out[i] = n
		}
		return out
	}
	out := make([]any, len(p.rels))
	for i, rel := range p.rels {
		out[i] = rel
	}
	return out
}

func logic(op string, l, r any) any {
	a, aok := l.(bool)
	b, bok := r.(bool)
	if op == "AND" {
		switch {
		case aok && !a, bok && !b:
			return false
		case aok && bok:
			return true
		}
		return nil
	}
	switch {
	case aok && a, bok && b:
		return true
	case aok && bok:
		return false
	}
	return nil
}

func not3(v any) any {
	if b, ok := v.(bool); ok {
		return !b
	}
	return nil
}

// equal3 is openCypher's =: null when either side is null, numbers compared by
// value across integers and floats, and values of different types unequal.
func equal3(l, r any) any {
	if l == nil || r == nil {
		return nil
	}
	if x, y, ok := numbers(l, r); ok {
		return x == y
	}
	switch a := l.(type) {
	case []any:
		b, ok := r.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		var unknown bool
		for i := range a {
			switch equal3(a[i], b[i]) {
			case false:
				return false
			case nil:
				unknown = true
			}
		}
		if unknown {
			return nil
		}
		return true
	case relVal:
		b, ok := r.(relVal)
		return ok && a.key() == b.key()
	case hopsVal:
		b, ok := r.(hopsVal)
		return ok && sameRels(a.rels, b.rels)
	case pathVal:
		b, ok := r.(pathVal)
		return ok && sameRels(a.rels, b.rels) && slicesEqual(a.nodes, b.nodes)
	}
	return l == r
}

func sameRels(a, b []relVal) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].key() != b[i].key() {
			return false
		}
	}
	return true
}

func slicesEqual(a, b []index.Ref) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func in3(l, r any) any {
	list, ok := r.([]any)
	if !ok {
		return nil
	}
	var unknown bool
	for _, x := range list {
		switch equal3(l, x) {
		case true:
			return true
		case nil:
			unknown = true
		}
	}
	if unknown {
		return nil
	}
	return false
}

// numbers reads two numbers as floats when both are numbers and either is a
// float, or as exact integers otherwise.
func numbers(l, r any) (float64, float64, bool) {
	switch a := l.(type) {
	case int64:
		switch b := r.(type) {
		case int64:
			// Exact: two integers are compared without a detour through float64.
			if a == b {
				return 0, 0, true
			}
			if a < b {
				return 0, 1, true
			}
			return 1, 0, true
		case float64:
			return float64(a), b, true
		}
	case float64:
		switch b := r.(type) {
		case int64:
			return a, float64(b), true
		case float64:
			return a, b, true
		}
	}
	return 0, 0, false
}

// compare orders two numbers or two strings; anything else has no order.
func compare(l, r any) (int, bool) {
	if x, y, ok := numbers(l, r); ok {
		switch {
		case x < y:
			return -1, true
		case x > y:
			return 1, true
		}
		return 0, true
	}
	a, ok1 := l.(string)
	b, ok2 := r.(string)
	if !ok1 || !ok2 {
		return 0, false
	}
	return strings.Compare(a, b), true
}

// nodeProp is one of NodeProperties of a node.
func (m *matcher) nodeProp(n index.Ref, key string) any {
	id, state := m.pin.Node(n)
	switch key {
	case "id":
		return id.String()
	case "kind":
		return id.Kind()
	case "name":
		if l := m.pin.Label(n); l != "" {
			return l
		}
		return nil
	case "state":
		return state.String()
	case "layer":
		return string(layers[id.Kind()])
	case "elementType":
		if t := m.pin.ElementType(n); t != "" {
			return t
		}
		return nil
	}
	if app, ok := applicationOf(id); ok {
		return app
	}
	return nil
}

// relProp is one of RelationshipProperties of a relationship. Times are RFC 3339
// in UTC, so they order as strings.
func relProp(r relVal, key string) any {
	switch key {
	case "kind":
		return r.e.Kind
	case "layer":
		return string(layers[r.e.Kind])
	case "provenance":
		if r.e.Assertion.IsZero() {
			return "owner"
		}
		return "statement"
	case "element", "elementType":
		v := r.e.Element
		if key == "elementType" {
			v = r.e.ElementType
		}
		if v == "" {
			return nil
		}
		return v
	}
	if r.e.Assertion.IsZero() {
		return nil
	}
	a := r.e.Attrs
	switch key {
	case "verification":
		return a.Verification.String()
	case "validFrom":
		return stamp(a.ValidFrom)
	case "validTo":
		if a.ValidTo == native.OpenValidTo {
			return nil
		}
		return stamp(a.ValidTo)
	}
	return r.e.Assertion.String()
}

func stamp(ns int64) string { return time.Unix(0, ns).UTC().Format(time.RFC3339Nano) }
