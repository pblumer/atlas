package docstore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// A kept document outlives its time to live and its instances; the sweep leaves it.
func TestKeptDocumentsOutliveTheSweep(t *testing.T) {
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	s, _ := openTest(t, Options{Now: c.now})
	ctx := context.Background()
	kept, _ := s.Put(ctx, "policy.txt", "", "", strings.NewReader("policy text"))
	if err := s.Keep(kept.ID, "knowledge"); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep(kept.ID, "knowledge"); err != nil {
		t.Fatalf("keeping twice: %v", err)
	}
	if err := s.Keep(kept.ID, ""); err == nil {
		t.Fatal("kept by nobody")
	}
	if err := s.Keep("doc_missing", "knowledge"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	// Kept while the sweep decides: a bound document kept between the listing and
	// its removal stays too.
	late, _ := s.Put(ctx, "late.txt", "", "", strings.NewReader("late"))
	_ = s.Bind(late.ID, 1)
	c.t = c.t.Add(48 * time.Hour)
	res, err := s.Sweep(ctx, time.Hour, func(uint64) (bool, error) {
		if err := s.Keep(late.ID, "knowledge"); err != nil {
			t.Error(err)
		}
		return false, nil
	})
	if err != nil || res != (SweepResult{}) {
		t.Fatalf("sweep = %+v, %v", res, err)
	}
	for _, id := range []string{kept.ID, late.ID} {
		rec, err := s.Get(id)
		if err != nil || rec.KeptFor != "knowledge" {
			t.Fatalf("%s: %+v %v", id, rec, err)
		}
	}
	if body := readAll(t, s, kept); body != "policy text" {
		t.Fatalf("bytes: %q", body)
	}
}
