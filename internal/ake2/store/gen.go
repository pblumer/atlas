package store

import (
	"encoding/binary"
	"fmt"
	"math/rand"
)

// Predicates is the synthetic ontology's asserted vocabulary.
var Predicates = []string{"governs", "about", "retainedFor", "owner", "classification", "derivedFrom", "appliesTo", "reviewedBy"}

// Gen is a seeded generator of N assertions over an estate of Nodes nodes.
// SupersedeShare of them supersede an earlier live assertion on the same
// (subject, predicate), so supersession chains grow as they would under
// correction and re-import.
type Gen struct {
	N, Nodes       int
	Seed           int64
	SupersedeShare float64
}

// Subject names the i-th estate node in canonical kind:identity form.
func Subject(i int) string {
	switch i % 10 {
	case 0, 1:
		return fmt.Sprintf("capability:cap-%d", i)
	case 2:
		return fmt.Sprintf("policy:%d", i)
	default:
		return fmt.Sprintf("process:app-%d/p%d", i%97, i)
	}
}

// All returns the assertions in write order.
func (g Gen) All() []Assertion {
	r := rand.New(rand.NewSource(g.Seed))
	out := make([]Assertion, 0, g.N)
	var heads []int // indexes of assertions not (yet) superseded
	for i := 0; i < g.N; i++ {
		var a Assertion
		binary.BigEndian.PutUint64(a.ID[:8], uint64(i+1))
		binary.BigEndian.PutUint64(a.ID[8:], r.Uint64())
		a.RecordedAt = int64(i + 1)
		if len(heads) > 0 && r.Float64() < g.SupersedeShare {
			h := r.Intn(len(heads))
			prev := out[heads[h]]
			a.Subject, a.Predicate, a.Supersedes = prev.Subject, prev.Predicate, prev.ID
			heads[h] = i
		} else {
			a.Subject = Subject(r.Intn(g.Nodes))
			a.Predicate = Predicates[r.Intn(len(Predicates))]
			heads = append(heads, i)
		}
		if r.Float64() < 0.3 {
			a.Object, a.Literal = fmt.Sprintf("literal value %d", r.Intn(1000)), true
		} else {
			a.Object = Subject(r.Intn(g.Nodes))
		}
		a.ValidFrom = r.Int63n(1_000_000)
		a.ValidTo = Open
		if r.Float64() < 0.3 {
			a.ValidTo = a.ValidFrom + 1 + r.Int63n(100_000)
		}
		a.By = fmt.Sprintf("usr_%d", r.Intn(50))
		a.Prov, a.Verif, a.Ontology = uint8(r.Intn(3)), uint8(r.Intn(5)), 1
		out = append(out, a)
	}
	return out
}
