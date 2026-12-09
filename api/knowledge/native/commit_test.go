package native

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cockroachdb/pebble"
)

// fakeDB is a thread-safe in-memory pebbleDB double used to test group-commit
// coalescing, batch error handling, and error propagation.
type fakeDB struct {
	mu           sync.Mutex
	data         map[string][]byte
	syncCommits  atomic.Int64
	getErr       error
	getCloserErr error
	iterErr      error
	iterNextErr  error
	iterCloseErr error
	batchSetErr  error
	batchSetAt   int // if > 0, fail on the Nth Set call within a batch
	// batchSetOnKey, if set, fails every Set whose key contains it.
	batchSetOnKey string
	// getErrFamily, if set, fails every Get of a key in that key family.
	getErrFamily   byte
	commitErr      error
	batchClose     error
	closeErr       error
	compactErr     error
	batchDeleteErr error
	compactions    atomic.Int64
}

func newFakeDB() *fakeDB {
	return &fakeDB{data: make(map[string][]byte)}
}

func (f *fakeDB) Get(key []byte) ([]byte, io.Closer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return nil, nil, f.getErr
	}
	if f.getErrFamily != 0 && len(key) > 0 && key[0] == f.getErrFamily {
		return nil, nil, errors.New("get refused on family")
	}
	v, ok := f.data[string(key)]
	if !ok {
		return nil, nil, pebble.ErrNotFound
	}
	cp := append([]byte(nil), v...)
	return cp, &fakeCloser{err: f.getCloserErr}, nil
}

func (f *fakeDB) NewBatch() pebbleBatch {
	return &fakeBatch{db: f}
}

func (f *fakeDB) NewIter(o *pebble.IterOptions) (pebbleIter, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.iterErr != nil {
		return nil, f.iterErr
	}
	type kv struct {
		k, v []byte
	}
	var items []kv
	for k, v := range f.data {
		kb := []byte(k)
		if o != nil && o.LowerBound != nil && string(kb) < string(o.LowerBound) {
			continue
		}
		if o != nil && o.UpperBound != nil && string(kb) >= string(o.UpperBound) {
			continue
		}
		items = append(items, kv{k: kb, v: append([]byte(nil), v...)})
	}
	// Simple insertion sort by key bytes.
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && string(items[j].k) < string(items[j-1].k); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
	ks := make([][]byte, len(items))
	vs := make([][]byte, len(items))
	for i, it := range items {
		ks[i] = it.k
		vs[i] = it.v
	}
	return &fakeIter{
		keys:     ks,
		vals:     vs,
		idx:      -1,
		err:      f.iterNextErr,
		closeErr: f.iterCloseErr,
	}, nil
}

func (f *fakeDB) Metrics() *pebble.Metrics { return &pebble.Metrics{} }

func (f *fakeDB) Checkpoint(string) error { return nil }

func (f *fakeDB) Compact([]byte, []byte, bool) error {
	f.compactions.Add(1)
	return f.compactErr
}

func (f *fakeDB) Close() error { return f.closeErr }

type fakeCloser struct{ err error }

func (c *fakeCloser) Close() error { return c.err }

type fakeBatch struct {
	db       *fakeDB
	setCount int
	ops      []struct {
		k, v []byte
		del  bool
	}
}

func (b *fakeBatch) Set(key, value []byte, _ *pebble.WriteOptions) error {
	b.setCount++
	if b.db.batchSetOnKey != "" && strings.Contains(string(key), b.db.batchSetOnKey) {
		return errors.New("set refused on key")
	}
	if b.db.batchSetErr != nil && (b.db.batchSetAt == 0 || b.setCount == b.db.batchSetAt) {
		return b.db.batchSetErr
	}
	b.ops = append(b.ops, struct {
		k, v []byte
		del  bool
	}{
		k: append([]byte(nil), key...),
		v: append([]byte(nil), value...),
	})
	return nil
}

func (b *fakeBatch) Delete(key []byte, _ *pebble.WriteOptions) error {
	if b.db.batchDeleteErr != nil {
		return b.db.batchDeleteErr
	}
	b.ops = append(b.ops, struct {
		k, v []byte
		del  bool
	}{k: append([]byte(nil), key...), del: true})
	return nil
}

func (b *fakeBatch) Commit(opts *pebble.WriteOptions) error {
	if opts != pebble.Sync {
		return errors.New("expected pebble.Sync commit")
	}
	if b.db.commitErr != nil {
		return b.db.commitErr
	}
	b.db.mu.Lock()
	defer b.db.mu.Unlock()
	for _, op := range b.ops {
		if op.del {
			delete(b.db.data, string(op.k))
			continue
		}
		b.db.data[string(op.k)] = op.v
	}
	b.db.syncCommits.Add(1)
	return nil
}

func (b *fakeBatch) Close() error { return b.db.batchClose }

type fakeIter struct {
	keys     [][]byte
	vals     [][]byte
	idx      int
	err      error
	closeErr error
}

func (it *fakeIter) First() bool {
	if len(it.keys) == 0 {
		it.idx = -1
		return false
	}
	it.idx = 0
	return true
}

func (it *fakeIter) Last() bool {
	if len(it.keys) == 0 {
		it.idx = -1
		return false
	}
	it.idx = len(it.keys) - 1
	return true
}

func (it *fakeIter) Next() bool {
	it.idx++
	return it.idx >= 0 && it.idx < len(it.keys)
}

func (it *fakeIter) Prev() bool {
	it.idx--
	return it.idx >= 0 && it.idx < len(it.keys)
}

func (it *fakeIter) Valid() bool   { return it.idx >= 0 && it.idx < len(it.keys) }
func (it *fakeIter) Key() []byte   { return it.keys[it.idx] }
func (it *fakeIter) Value() []byte { return it.vals[it.idx] }
func (it *fakeIter) Error() error  { return it.err }
func (it *fakeIter) Close() error  { return it.closeErr }

func TestGroupCommitCoalescesConcurrentWriters(t *testing.T) {
	db := newFakeDB()
	// Slow down Commit slightly inside a wrapper so queued writers pile up into
	// a single group commit.
	gate := make(chan struct{})
	s, err := openWithOpener(t.TempDir(), func(_ string, _ *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return &slowCommitDB{fakeDB: db, gate: gate}, nil, nil
	}, WithMaxGroupSize(64))
	if err != nil {
		t.Fatalf("openWithOpener: %v", err)
	}
	defer s.Close()

	const writers = 16
	errs := make(chan error, writers)
	// First writer enters Commit and blocks on gate; remaining writers queue in channel.
	go func() {
		_, err := s.Write(context.Background(), Assertion{
			Subject:    "capability:pol-p0",
			Predicate:  "governs",
			Object:     "capability:c0",
			ValidFrom:  0,
			ValidTo:    OpenValidTo,
			Provenance: ProvenanceAsserted,
			By:         "alice",
		})
		errs <- err
	}()
	// Wait until first commit is in flight, then launch 15 concurrent writers.
	<-gate
	for i := 1; i < writers; i++ {
		i := i
		go func() {
			_, err := s.Write(context.Background(), Assertion{
				Subject:    fmt.Sprintf("capability:pol-p%d", i),
				Predicate:  "governs",
				Object:     fmt.Sprintf("capability:c%d", i),
				ValidFrom:  0,
				ValidTo:    OpenValidTo,
				Provenance: ProvenanceAsserted,
				By:         "alice",
			})
			errs <- err
		}()
	}
	// Unblock the first commit only once all other writers are queued, so they
	// form one group whatever the machine's speed.
	waitQueued(t, s, writers-1)
	close(gate)

	for i := 0; i < writers; i++ {
		if err := <-errs; err != nil {
			t.Fatalf("writer %d failed: %v", i, err)
		}
	}
	if got := db.syncCommits.Load(); got != 2 {
		t.Fatalf("Sync commits = %d, want 2: the first writer's and one for the %d queued behind it", got, writers-1)
	}
}

func TestGroupCommitOverlayAcrossCoalescedRequests(t *testing.T) {
	db := newFakeDB()
	s, err := openWithOpener(t.TempDir(), func(_ string, _ *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return db, nil, nil
	}, WithMaxGroupSize(64))
	if err != nil {
		t.Fatalf("openWithOpener: %v", err)
	}
	defer s.Close()

	// Seed an assertion so a coalesced group can supersede/verify against overlay.
	seed, err := s.Write(context.Background(), Assertion{
		Subject: "capability:pol-seed", Predicate: "governs", Object: "capability:seed",
		ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, By: "alice",
	})
	if err != nil {
		t.Fatalf("seed write: %v", err)
	}
	// Wait until slowCommitDB blocks the first group commit, then queue coalesced
	// requests that exercise overlay.assertions, overlay.superseded, overlay.idempKeys.
	firstDone := make(chan error, 1)
	slow := &slowCommitDB{fakeDB: db, gate: make(chan struct{})}
	s2, err := openWithOpener(t.TempDir(), func(_ string, _ *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return slow, nil, nil
	}, WithMaxGroupSize(64))
	if err != nil {
		t.Fatalf("openWithOpener s2: %v", err)
	}
	defer s2.Close()

	go func() {
		_, err := s2.Write(context.Background(), Assertion{
			Subject: "capability:pol-g0", Predicate: "governs", Object: "capability:0",
			ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, By: "alice",
		})
		firstDone <- err
	}()
	<-slow.gate

	// Queue 4 requests into the next single group commit:
	// 1) write with IdempotencyKey "k-overlay"
	// 2) duplicate IdempotencyKey "k-overlay" (hits overlay.idempKeys + overlay.assertions)
	// 3) supersede seed (sets overlay.superseded)
	// 4) supersede seed again (hits overlay.superseded -> ErrConflict)
	// 5) verify seed (hits overlay.assertions)
	r1 := make(chan WriteResult, 1)
	r2 := make(chan WriteResult, 1)
	r3 := make(chan error, 1)
	r4 := make(chan error, 1)
	r5 := make(chan error, 1)
	go func() {
		res, _ := s2.Write(context.Background(), Assertion{
			Subject: "capability:pol-ov", Predicate: "governs", Object: "capability:ov",
			ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, By: "alice", IdempotencyKey: "k-overlay",
		})
		r1 <- res
	}()
	go func() {
		res, _ := s2.Write(context.Background(), Assertion{
			Subject: "capability:pol-ov", Predicate: "governs", Object: "capability:ov",
			ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, By: "alice", IdempotencyKey: "k-overlay",
		})
		r2 <- res
	}()
	go func() {
		_, err := s2.Write(context.Background(), Assertion{
			Subject: "capability:pol-s", Predicate: "governs", Object: "capability:s2",
			ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, By: "alice", Supersedes: seed.Assertion.ID,
		})
		r3 <- err
	}()
	go func() {
		_, err := s2.Write(context.Background(), Assertion{
			Subject: "capability:pol-s", Predicate: "governs", Object: "capability:s3",
			ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, By: "alice", Supersedes: seed.Assertion.ID,
		})
		r4 <- err
	}()
	go func() {
		_, err := s2.RecordVerification(context.Background(), VerificationWrite{
			AssertionID: seed.Assertion.ID, Verdict: VerificationVerified, By: "reviewer",
		})
		r5 <- err
	}()
	waitQueued(t, s2, 5)
	close(slow.gate)
	if err := <-firstDone; err != nil {
		t.Fatalf("firstDone: %v", err)
	}
	res1, res2 := <-r1, <-r2
	if res1.Assertion.ID != res2.Assertion.ID || (res1.Created == res2.Created) {
		t.Fatalf("coalesced idempotency mismatch: %+v vs %+v", res1, res2)
	}
	err3, err4, err5 := <-r3, <-r4, <-r5
	if err3 != nil && err4 != nil {
		t.Fatalf("both supersessions failed: %v, %v", err3, err4)
	}
	if !errors.Is(err3, ErrConflict) && !errors.Is(err4, ErrConflict) {
		t.Fatalf("expected one supersession ErrConflict, got err3=%v err4=%v", err3, err4)
	}
	// The five requests reach the group in any order. A verification queued after a
	// supersession of the seed reads it through the overlay, finds it superseded and
	// is refused (ADR-0586 §4); one queued before verifies it. Nothing else is right.
	if err5 != nil && !errors.Is(err5, ErrConflict) {
		t.Fatalf("coalesced RecordVerification = %v, want nil or ErrConflict", err5)
	}
}

type slowCommitDB struct {
	*fakeDB
	gate chan struct{}
	once sync.Once
}

func (s *slowCommitDB) NewBatch() pebbleBatch {
	return &slowBatch{fakeBatch: &fakeBatch{db: s.fakeDB}, db: s}
}

type slowBatch struct {
	*fakeBatch
	db *slowCommitDB
}

func (b *slowBatch) Commit(opts *pebble.WriteOptions) error {
	b.db.once.Do(func() {
		b.db.gate <- struct{}{}
		// Wait until gate is closed by test after launching remaining writers.
		<-b.db.gate
	})
	return b.fakeBatch.Commit(opts)
}

func TestGroupCommitPartialFailureAndContextCancel(t *testing.T) {
	db := newFakeDB()
	s, err := openWithOpener(t.TempDir(), func(_ string, _ *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return db, nil, nil
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	// Invalid request skips pebble commit completely.
	_, err = s.Write(context.Background(), Assertion{Subject: "", Predicate: "governs"})
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid write err = %v, want ErrInvalidInput", err)
	}
	if db.syncCommits.Load() != 0 {
		t.Fatalf("syncCommits = %d, want 0 for invalid write", db.syncCommits.Load())
	}

	// Pre-canceled context never submits.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.Write(ctx, Assertion{
		Subject:    "capability:pol-p1",
		Predicate:  "governs",
		Object:     "capability:c1",
		ValidTo:    OpenValidTo,
		Provenance: ProvenanceAsserted,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled write err = %v, want context.Canceled", err)
	}

	// Verification write with pre-canceled context.
	_, err = s.RecordVerification(ctx, VerificationWrite{
		AssertionID: ID{1},
		Verdict:     VerificationVerified,
		By:          "alice",
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled verification err = %v, want context.Canceled", err)
	}
}

func TestWriteAfterCloseReturnsErrClosed(t *testing.T) {
	db := newFakeDB()
	s, err := openWithOpener(t.TempDir(), func(_ string, _ *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return db, nil, nil
	})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Second Close is idempotent.
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := s.Write(context.Background(), Assertion{
		Subject:    "capability:pol-p1",
		Predicate:  "governs",
		Object:     "capability:c1",
		ValidTo:    OpenValidTo,
		Provenance: ProvenanceAsserted,
	}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Write after Close err = %v, want ErrClosed", err)
	}
	if _, err := s.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: ID{1},
		Verdict:     VerificationVerified,
		By:          "alice",
	}); !errors.Is(err, ErrClosed) {
		t.Fatalf("RecordVerification after Close err = %v, want ErrClosed", err)
	}
}

// TestGroupFailsWholeWhenARequestFailsAfterStaging: a request that fails after it
// staged part of itself into the shared batch must not let the group commit, or
// its half would become durable beside the requests that succeeded.
func TestGroupFailsWholeWhenARequestFailsAfterStaging(t *testing.T) {
	db := newFakeDB()
	slow := &slowCommitDB{fakeDB: db, gate: make(chan struct{})}
	s, err := openWithOpener(t.TempDir(), func(_ string, _ *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return slow, nil, nil
	}, WithMaxGroupSize(64))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	first := make(chan error, 1)
	go func() {
		_, err := s.Write(context.Background(), testAssertion("capability:first", "governs", "capability:x"))
		first <- err
	}()
	<-slow.gate // the first group is blocked in its commit

	// Fails on its subject key, after its record key was staged.
	db.mu.Lock()
	db.batchSetOnKey = "capability:bad"
	db.mu.Unlock()
	good, bad := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := s.Write(context.Background(), testAssertion("capability:good", "governs", "capability:x"))
		good <- err
	}()
	go func() {
		_, err := s.Write(context.Background(), testAssertion("capability:bad", "governs", "capability:x"))
		bad <- err
	}()
	waitQueued(t, s, 2)
	commitsBefore := db.syncCommits.Load()
	close(slow.gate)
	if err := <-first; err != nil {
		t.Fatalf("first: %v", err)
	}
	if err := <-bad; err == nil {
		t.Fatal("the failing request succeeded")
	}
	if err := <-good; err == nil {
		t.Fatal("a request in the failed group succeeded")
	}
	if got := db.syncCommits.Load(); got != commitsBefore+1 {
		t.Fatalf("sync commits = %d, want only the first group's (%d)", got, commitsBefore+1)
	}
	for _, subject := range []string{"capability:good", "capability:bad"} {
		if ids, err := s.BySubject(subject); err != nil || len(ids) != 0 {
			t.Fatalf("BySubject(%s) = %v, %v; want nothing durable", subject, ids, err)
		}
	}
}

// TestWriteErrorPathsAfterALookup: each lookup after the first can fail on its own,
// and each failure is surfaced, never swallowed.
func TestWriteErrorPathsAfterALookup(t *testing.T) {
	ctx := context.Background()
	open := func(t *testing.T) (*Store, *fakeDB) {
		db := newFakeDB()
		s, err := openWithOpener(t.TempDir(), func(_ string, _ *pebble.Options) (pebbleDB, *pebble.Cache, error) {
			return db, nil, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s, db
	}
	setFamily := func(db *fakeDB, fam byte) {
		db.mu.Lock()
		db.getErrFamily = fam
		db.mu.Unlock()
	}

	t.Run("same idempotency key, different content, one batch", func(t *testing.T) {
		s, _ := open(t)
		a := testAssertion("capability:a", "requires", "capability:b")
		a.IdempotencyKey = "k"
		b := testAssertion("capability:a", "requires", "capability:c")
		b.IdempotencyKey = "k"
		if _, err := s.AppendBatch(ctx, []Assertion{a, b}); !errors.Is(err, ErrConflict) {
			t.Fatalf("AppendBatch = %v, want ErrConflict", err)
		}
	})
	t.Run("two supersessions of one id, one batch", func(t *testing.T) {
		s, _ := open(t)
		seed, err := s.Write(ctx, testAssertion("capability:a", "requires", "capability:b"))
		if err != nil {
			t.Fatal(err)
		}
		a := testAssertion("capability:a", "requires", "capability:c")
		a.Supersedes = seed.Assertion.ID
		b := testAssertion("capability:a", "requires", "capability:d")
		b.Supersedes = seed.Assertion.ID
		if _, err := s.AppendBatch(ctx, []Assertion{a, b}); !errors.Is(err, ErrConflict) {
			t.Fatalf("AppendBatch = %v, want ErrConflict", err)
		}
	})
	t.Run("idempotency key found, record unreadable", func(t *testing.T) {
		s, db := open(t)
		a := testAssertion("capability:a", "requires", "capability:b")
		a.IdempotencyKey = "k"
		if _, err := s.Write(ctx, a); err != nil {
			t.Fatal(err)
		}
		setFamily(db, familyRecord)
		if _, err := s.Write(ctx, a); err == nil {
			t.Fatal("Write succeeded with an unreadable record")
		}
	})
	t.Run("idempotency key found, closer fails", func(t *testing.T) {
		s, db := open(t)
		a := testAssertion("capability:a", "requires", "capability:b")
		a.IdempotencyKey = "k"
		if _, err := s.Write(ctx, a); err != nil {
			t.Fatal(err)
		}
		db.mu.Lock()
		db.getCloserErr = errors.New("closer")
		db.mu.Unlock()
		if _, err := s.Write(ctx, a); err == nil {
			t.Fatal("Write succeeded with a failing closer")
		}
	})
	t.Run("source item found, record unreadable", func(t *testing.T) {
		s, db := open(t)
		a := testAssertion("capability:a", "requires", "capability:b")
		a.Provenance, a.Source, a.SourceItem = ProvenanceImported, "file", "line-1"
		if _, err := s.Write(ctx, a); err != nil {
			t.Fatal(err)
		}
		setFamily(db, familyRecord)
		if _, err := s.Write(ctx, a); err == nil {
			t.Fatal("Write succeeded with an unreadable record")
		}
	})
	t.Run("supersession target unreadable", func(t *testing.T) {
		s, db := open(t)
		seed, err := s.Write(ctx, testAssertion("capability:a", "requires", "capability:b"))
		if err != nil {
			t.Fatal(err)
		}
		setFamily(db, familyRecord)
		a := testAssertion("capability:a", "requires", "capability:c")
		a.Supersedes = seed.Assertion.ID
		if _, err := s.Write(ctx, a); err == nil {
			t.Fatal("Write succeeded with an unreadable supersession target")
		}
	})
	t.Run("verification job key found, record unreadable", func(t *testing.T) {
		s, db := open(t)
		seed, err := s.Write(ctx, testAssertion("capability:a", "requires", "capability:b"))
		if err != nil {
			t.Fatal(err)
		}
		vw := VerificationWrite{AssertionID: seed.Assertion.ID, Verdict: VerificationVerified, By: "bob", JobKey: "job-1"}
		if _, err := s.RecordVerification(ctx, vw); err != nil {
			t.Fatal(err)
		}
		setFamily(db, familyVerification)
		if _, err := s.RecordVerification(ctx, vw); err == nil {
			t.Fatal("RecordVerification succeeded with an unreadable verification record")
		}
	})
	t.Run("a superseded assertion takes no verdict", func(t *testing.T) {
		s, _ := open(t)
		seed, err := s.Write(ctx, testAssertion("capability:a", "requires", "capability:b"))
		if err != nil {
			t.Fatal(err)
		}
		a := testAssertion("capability:a", "requires", "capability:c")
		a.Supersedes = seed.Assertion.ID
		if _, err := s.Write(ctx, a); err != nil {
			t.Fatal(err)
		}
		_, err = s.RecordVerification(ctx, VerificationWrite{AssertionID: seed.Assertion.ID, Verdict: VerificationVerified, By: "bob"})
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("RecordVerification of a superseded assertion = %v, want ErrConflict", err)
		}
		if got, _, _ := s.Get(seed.Assertion.ID); got.Verification != VerificationSuperseded {
			t.Fatalf("the superseded assertion is now %v", got.Verification)
		}
	})
}

// TestAsOfSurfacesAnIteratorErrorWhenNothingMatches: an iterator that fails is an
// error, not "no assertion valid at that time".
func TestAsOfSurfacesAnIteratorErrorWhenNothingMatches(t *testing.T) {
	db := newFakeDB()
	s, err := openWithOpener(t.TempDir(), func(_ string, _ *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return db, nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	db.mu.Lock()
	db.iterNextErr = errors.New("iterate")
	db.mu.Unlock()
	if _, ok, err := s.AsOf("capability:a", "requires", 1); err == nil || ok {
		t.Fatalf("AsOf = %v, %v; want the iterator's error", ok, err)
	}
}

// waitQueued waits until n requests are queued behind the group in flight, and
// fails the test rather than going on with fewer.
func waitQueued(t *testing.T, s *Store, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for len(s.writer.ch) < n {
		if time.Now().After(deadline) {
			t.Fatalf("only %d of %d requests queued", len(s.writer.ch), n)
		}
		time.Sleep(100 * time.Microsecond)
	}
}
