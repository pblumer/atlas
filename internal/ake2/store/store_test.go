package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestBothLayoutsAnswerAlikeAndSurviveReopen(t *testing.T) {
	as := Gen{N: 3000, Nodes: 500, Seed: 7, SupersedeShare: 0.2}.All()
	dir := t.TempDir()
	open := func() (Store, Store) {
		s, err := OpenSegment(filepath.Join(dir, "seg"))
		if err != nil {
			t.Fatal(err)
		}
		p, err := OpenPebble(filepath.Join(dir, "peb"), 8<<20)
		if err != nil {
			t.Fatal(err)
		}
		return s, p
	}
	s, p := open()
	for i := 0; i < len(as); i += 100 {
		if err := s.Append(as[i : i+100]); err != nil {
			t.Fatal(err)
		}
		if err := p.Append(as[i : i+100]); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	p.Close()
	// a torn tail must be dropped on replay
	f, _ := os.OpenFile(filepath.Join(dir, "seg", "journal.seg"), os.O_APPEND|os.O_WRONLY, 0)
	f.Write([]byte{200, 1, 2})
	f.Close()
	s, p = open()
	defer s.Close()
	defer p.Close()
	for i := 0; i < 300; i++ {
		a := as[i*7%len(as)]
		for _, st := range []Store{s, p} {
			got, ok, err := st.Get(a.ID)
			if err != nil || !ok || !reflect.DeepEqual(got.Subject+got.Object, a.Subject+a.Object) {
				t.Fatalf("get %d: %v %v", i, ok, err)
			}
		}
		x, _ := s.BySubject(a.Subject)
		y, _ := p.BySubject(a.Subject)
		if len(x) != len(y) {
			t.Fatalf("by subject %s: %d vs %d", a.Subject, len(x), len(y))
		}
		ca, _ := s.Chain(a.ID)
		cb, _ := p.Chain(a.ID)
		if !reflect.DeepEqual(ca, cb) {
			t.Fatalf("chain differs")
		}
		for _, at := range []int64{0, 500_000, 999_999} {
			u, uok, _ := s.AsOf(a.Subject, a.Predicate, at)
			v, vok, _ := p.AsOf(a.Subject, a.Predicate, at)
			if uok != vok || u.ID != v.ID {
				t.Fatalf("as-of differs for %s/%s@%d", a.Subject, a.Predicate, at)
			}
		}
	}
}
