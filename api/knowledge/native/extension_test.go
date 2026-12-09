package native

import (
	"context"
	"errors"
	"testing"

	"github.com/cockroachdb/pebble"
)

func openFakeStore(t *testing.T) (*Store, *fakeDB) {
	t.Helper()
	db := newFakeDB()
	s, err := openWithOpener(t.TempDir(), func(string, *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return db, nil, nil
	})
	if err != nil {
		t.Fatalf("open fake: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, db
}

func TestExtensionsAreProposedDecidedOnceAndNumbered(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	first, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte(`{"a":1}`), ProposedBy: "alice", IdempotencyKey: "k1"})
	if err != nil || !first.Created || first.Record.Status != ExtensionProposed || first.Record.ProposedAt == 0 {
		t.Fatalf("propose: %+v %v", first, err)
	}
	// The same proposal under the same key answers the first; another is a conflict.
	again, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte(`{"a":1}`), ProposedBy: "alice", IdempotencyKey: "k1"})
	if err != nil || again.Created || again.Record.ID != first.Record.ID {
		t.Fatalf("repeat: %+v %v", again, err)
	}
	if _, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte(`{"a":2}`), ProposedBy: "alice", IdempotencyKey: "k1"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("other content under the key = %v, want ErrConflict", err)
	}
	second, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte(`{"b":1}`), ProposedBy: "bob"})
	if err != nil || !second.Created {
		t.Fatalf("second: %+v %v", second, err)
	}
	third, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte(`{"c":1}`), ProposedBy: "bob"})
	if err != nil {
		t.Fatalf("third: %v", err)
	}

	// The proposer does not decide.
	if _, err := s.DecideExtension(ctx, ExtensionDecision{ID: first.Record.ID, Verdict: ExtensionVerified, By: "alice"}); !errors.Is(err, ErrSameReviewer) {
		t.Fatalf("self decision = %v, want ErrSameReviewer", err)
	}
	// Verified ones are numbered in the order decided; a rejected one takes no number.
	d := ExtensionDecision{ID: second.Record.ID, Verdict: ExtensionVerified, By: "alice", Reason: "ok", ProcessInstanceKey: "7", JobKey: "j1"}
	v2, err := s.DecideExtension(ctx, d)
	if err != nil || !v2.Created || v2.Record.Installation != 1 || v2.Record.Status != ExtensionVerified ||
		v2.Record.DecidedBy != "alice" || v2.Record.Reason != "ok" || v2.Record.JobKey != "j1" || v2.Record.DecidedAt == 0 {
		t.Fatalf("verify second: %+v %v", v2, err)
	}
	// The job's retry finds its record; the same job with another decision conflicts.
	retry, err := s.DecideExtension(ctx, d)
	if err != nil || retry.Created || retry.Record.Installation != 1 {
		t.Fatalf("retry: %+v %v", retry, err)
	}
	d.Verdict = ExtensionRejected
	if _, err := s.DecideExtension(ctx, d); !errors.Is(err, ErrConflict) {
		t.Fatalf("same job, other decision = %v, want ErrConflict", err)
	}
	// A decided extension is not decided again.
	if _, err := s.DecideExtension(ctx, ExtensionDecision{ID: second.Record.ID, Verdict: ExtensionRejected, By: "carol"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second decision = %v, want ErrConflict", err)
	}
	rej, err := s.DecideExtension(ctx, ExtensionDecision{ID: third.Record.ID, Verdict: ExtensionRejected, By: "alice"})
	if err != nil || rej.Record.Installation != 0 || rej.Record.Status != ExtensionRejected {
		t.Fatalf("reject: %+v %v", rej, err)
	}
	v1, err := s.DecideExtension(ctx, ExtensionDecision{ID: first.Record.ID, Verdict: ExtensionVerified, By: "bob"})
	if err != nil || v1.Record.Installation != 2 {
		t.Fatalf("verify first: %+v %v", v1, err)
	}
	if _, err := s.DecideExtension(ctx, ExtensionDecision{ID: mustID(t), Verdict: ExtensionVerified, By: "bob"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown = %v, want ErrNotFound", err)
	}

	// Everything survives a reopen, in the order proposed.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	all, err := s.Extensions()
	if err != nil || len(all) != 3 {
		t.Fatalf("Extensions: %d %v", len(all), err)
	}
	if all[0].ID != first.Record.ID || all[0].Installation != 2 || string(all[0].Declaration) != `{"a":1}` ||
		all[0].IdempotencyKey != "k1" || all[1].Installation != 1 || all[2].Status != ExtensionRejected {
		t.Fatalf("after reopen: %+v", all)
	}
	got, ok, err := s.Extension(second.Record.ID)
	if err != nil || !ok || got.ProcessInstanceKey != "7" {
		t.Fatalf("Extension: %+v %v %v", got, ok, err)
	}
	if _, ok, err := s.Extension(mustID(t)); ok || err != nil {
		t.Fatalf("unknown Extension: %v %v", ok, err)
	}
	fourth, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte(`{"d":1}`), ProposedBy: "bob"})
	if err != nil {
		t.Fatalf("fourth: %v", err)
	}
	if v, err := s.DecideExtension(ctx, ExtensionDecision{ID: fourth.Record.ID, Verdict: ExtensionVerified, By: "alice"}); err != nil || v.Record.Installation != 3 {
		t.Fatalf("numbering after reopen: %+v %v", v, err)
	}
}

func TestExtensionInputIsRefused(t *testing.T) {
	ctx := context.Background()
	s, _ := openFakeStore(t)
	for name, p := range map[string]ExtensionProposal{
		"no declaration": {ProposedBy: "a"},
		"nobody":         {Declaration: []byte("x")},
		"NUL key":        {Declaration: []byte("x"), ProposedBy: "a", IdempotencyKey: "a\x00b"},
	} {
		if _, err := s.ProposeExtension(ctx, p); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: %v, want ErrInvalidInput", name, err)
		}
	}
	id := mustID(t)
	for name, d := range map[string]ExtensionDecision{
		"no id":     {Verdict: ExtensionVerified, By: "b"},
		"nobody":    {ID: id, Verdict: ExtensionVerified},
		"proposed":  {ID: id, Verdict: ExtensionProposed, By: "b"},
		"no status": {ID: id, By: "b"},
		"NUL job":   {ID: id, Verdict: ExtensionVerified, By: "b", JobKey: "\x00"},
	} {
		if _, err := s.DecideExtension(ctx, d); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: %v, want ErrInvalidInput", name, err)
		}
	}
	if _, err := s.ProposeExtension(context.Background(), ExtensionProposal{Declaration: []byte("x"), ProposedBy: "a"}); err != nil {
		t.Fatalf("a valid proposal: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.ProposeExtension(cancelled, ExtensionProposal{Declaration: []byte("x"), ProposedBy: "a"}); err == nil {
		t.Fatal("a cancelled proposal succeeded")
	}
	if _, err := s.DecideExtension(cancelled, ExtensionDecision{ID: id, Verdict: ExtensionVerified, By: "b"}); err == nil {
		t.Fatal("a cancelled decision succeeded")
	}
}

func TestExtensionStoreFailures(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("boom")
	s, db := openFakeStore(t)
	prop := func(key string) ExtensionResult {
		t.Helper()
		r, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte("x" + key), ProposedBy: "a", IdempotencyKey: key})
		if err != nil {
			t.Fatalf("propose %s: %v", key, err)
		}
		return r
	}
	p := prop("p")

	// Minting.
	s.mintID = func() (ID, error) { return ID{}, boom }
	if _, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte("y"), ProposedBy: "a"}); !errors.Is(err, boom) {
		t.Fatalf("mint = %v", err)
	}
	s.mintID = NewID

	// Every write the proposal and the decision stage.
	for i, key := range []string{"e\x00", "k\x00e", "k\x00d", metaInstallation} {
		tag := string(rune('0' + i))
		db.batchSetOnKey = key
		_, perr := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte("z" + tag), ProposedBy: "a", IdempotencyKey: "z" + tag})
		db.batchSetOnKey = ""
		q := prop("q" + tag)
		db.batchSetOnKey = key
		_, derr := s.DecideExtension(ctx, ExtensionDecision{ID: q.Record.ID, Verdict: ExtensionVerified, By: "b", JobKey: "j" + tag})
		switch key {
		case "e\x00", "k\x00e":
			if perr == nil {
				t.Errorf("set %q: the proposal succeeded", key)
			}
		}
		if key != "k\x00e" && derr == nil {
			t.Errorf("set %q: the decision succeeded", key)
		}
		db.batchSetOnKey = ""
	}

	// Reads: the record, the idempotency key, the installation counter.
	for _, fam := range []byte{familyExtension, familyIdempotency, familyMeta} {
		db.getErrFamily = fam
		_, derr := s.DecideExtension(ctx, ExtensionDecision{ID: p.Record.ID, Verdict: ExtensionVerified, By: "b", JobKey: "jr"})
		if derr == nil {
			t.Errorf("get on family %c: the decision succeeded", fam)
		}
		db.getErrFamily = 0
	}
	// A key whose record cannot be read.
	db.getErrFamily = familyExtension
	if _, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte("xp"), ProposedBy: "a", IdempotencyKey: "p"}); err == nil {
		t.Error("record read failure behind a key: the proposal succeeded")
	}
	db.getErrFamily = familyIdempotency
	if _, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte("x"), ProposedBy: "a", IdempotencyKey: "p"}); err == nil {
		t.Error("idempotency read failure: the proposal succeeded")
	}
	db.getErrFamily = 0
	db.getErr = boom
	if _, _, err := s.Extension(p.Record.ID); !errors.Is(err, boom) {
		t.Fatalf("Extension get = %v", err)
	}
	db.getErr = nil
	db.iterErr = boom
	if _, err := s.Extensions(); !errors.Is(err, boom) {
		t.Fatalf("Extensions iter = %v", err)
	}
	db.iterErr = nil
	db.iterNextErr = boom
	if _, err := s.Extensions(); !errors.Is(err, boom) {
		t.Fatalf("Extensions next = %v", err)
	}
	db.iterNextErr = nil

	// Corruption: of a record, of the counter, of an idempotency value, and a key
	// that names a record that is not there.
	db.mu.Lock()
	db.data[string(keyMeta(metaInstallation))] = []byte{1}
	db.mu.Unlock()
	if _, err := s.DecideExtension(ctx, ExtensionDecision{ID: p.Record.ID, Verdict: ExtensionVerified, By: "b"}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt counter = %v", err)
	}
	db.mu.Lock()
	delete(db.data, string(keyMeta(metaInstallation)))
	db.data[string(keyIdempotency(idempScopeExtension, "p"))] = []byte{0}
	db.mu.Unlock()
	if _, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte("xp"), ProposedBy: "a", IdempotencyKey: "p"}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt key value = %v", err)
	}
	ghost := mustID(t)
	db.mu.Lock()
	db.data[string(keyIdempotency(idempScopeExtension, "p"))] = encodeIdempotencyValue(proposalDigest(ExtensionProposal{Declaration: []byte("xp"), ProposedBy: "a"}), ghost)
	db.mu.Unlock()
	if _, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte("xp"), ProposedBy: "a", IdempotencyKey: "p"}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("key without its record = %v", err)
	}
	db.mu.Lock()
	db.data[string(keyExtension(ghost))] = []byte{9}
	db.mu.Unlock()
	if _, err := s.ProposeExtension(ctx, ExtensionProposal{Declaration: []byte("xp"), ProposedBy: "a", IdempotencyKey: "p"}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt record behind a key = %v", err)
	}
	if _, err := s.DecideExtension(ctx, ExtensionDecision{ID: ghost, Verdict: ExtensionVerified, By: "b"}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt record = %v", err)
	}
	if _, _, err := s.Extension(ghost); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Extension corrupt = %v", err)
	}
	if _, err := s.Extensions(); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Extensions corrupt = %v", err)
	}
}

func TestExtensionRecordEncoding(t *testing.T) {
	rec := ExtensionRecord{ID: mustID(t), Declaration: []byte("d"), ProposedBy: "a", Status: ExtensionVerified, Installation: 4}
	got, err := decodeExtension(encodeExtension(nil, &rec))
	if err != nil || got.Installation != 4 || string(got.Declaration) != "d" {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	bad := rec
	bad.Status = 9
	if _, err := decodeExtension(encodeExtension(nil, &bad)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("unknown status = %v", err)
	}
	bad.Status = 0
	if _, err := decodeExtension(encodeExtension(nil, &bad)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("no status = %v", err)
	}
	if _, err := decodeExtension(append(encodeExtension(nil, &rec), 0)); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("trailing byte = %v", err)
	}
	for s, want := range map[ExtensionStatus]string{ExtensionProposed: "proposed", ExtensionVerified: "verified", ExtensionRejected: "rejected", 0: "unknown"} {
		if s.String() != want {
			t.Errorf("%d = %q, want %q", s, s.String(), want)
		}
	}
}

func mustID(t *testing.T) ID {
	t.Helper()
	id, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestSourceItemFindsTheStatementOfAnItem(t *testing.T) {
	s, db := openFakeStore(t)
	a := testAssertion("policy:01a25acc-37fa-7498-88b4-6ce91c2deb54", "label", "x")
	a.Literal, a.LiteralType, a.Source, a.SourceItem = true, "string", "source:file/abc", "line-1"
	res, err := s.Write(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if id, ok, err := s.SourceItem("source:file/abc", "line-1"); err != nil || !ok || id != res.Assertion.ID {
		t.Fatalf("found: %v %v %v", id, ok, err)
	}
	if _, ok, err := s.SourceItem("source:file/abc", "line-2"); ok || err != nil {
		t.Fatalf("missing: %v %v", ok, err)
	}
	db.mu.Lock()
	db.data[string(keySourceItem("source:file/abc", "bad"))] = []byte{1}
	db.mu.Unlock()
	if _, _, err := s.SourceItem("source:file/abc", "bad"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt: %v", err)
	}
	db.getErr = errors.New("disk")
	if _, _, err := s.SourceItem("source:file/abc", "line-1"); err == nil {
		t.Fatal("get error")
	}
}
