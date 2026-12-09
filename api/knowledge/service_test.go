package knowledge

import (
	"context"
	"errors"
	"go/build"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
)

// source is an owner whose Scan the test steers: each call takes its answer from
// answers, or blocks until the build is cancelled when block is set.
type source struct {
	mu      sync.Mutex
	answers []error
	block   bool
	scans   chan struct{}
}

func (s *source) Scan(ctx context.Context, node func(graphmodel.Node) error, _ func(graphmodel.Edge) error) error {
	defer func() {
		if s.scans != nil {
			s.scans <- struct{}{}
		}
	}()
	s.mu.Lock()
	block := s.block
	var err error
	if len(s.answers) > 0 {
		err, s.answers = s.answers[0], s.answers[1:]
	}
	s.mu.Unlock()
	if block {
		<-ctx.Done()
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	return node(graphmodel.Node{ID: graphmodel.MustParse("capability:c1"), State: graphmodel.Resolved})
}

func open(t *testing.T, src index.Source, onErr func(error)) *Service {
	t.Helper()
	svc, err := Open(Config{Dir: filepath.Join(t.TempDir(), "knowledge"), Sources: []index.Source{src}, OnError: onErr})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = svc.Close() })
	return svc
}

func waitReady(t *testing.T, svc *Service) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !svc.Ready() {
		if time.Now().After(deadline) {
			t.Fatal("the index was never built")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestOpenNamesThePathItCouldNotOpen(t *testing.T) {
	file := filepath.Join(t.TempDir(), "knowledge")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Open(Config{Dir: file})
	if err == nil || !strings.Contains(err.Error(), file) {
		t.Fatalf("Open over a file = %v, want an error naming %s", err, file)
	}
}

func TestOpenFillsTheDefaults(t *testing.T) {
	svc := open(t, &source{}, nil)
	if svc.cfg.Debounce != DefaultDebounce || svc.cfg.Retry != DefaultRetry || svc.cfg.Now == nil {
		t.Fatalf("defaults not filled: %+v", svc.cfg)
	}
	if svc.Store() == nil || svc.Index() == nil {
		t.Fatal("no store or index")
	}
}

func TestNotReadyUntilBuiltThenServesPins(t *testing.T) {
	svc := open(t, &source{}, nil)
	if svc.Ready() {
		t.Fatal("ready before Start")
	}
	if _, err := svc.Index().Pin(); !errors.Is(err, index.ErrNotBuilt) {
		t.Fatalf("Pin before the build = %v, want ErrNotBuilt", err)
	}
	svc.Start()
	svc.Start() // a second Start does nothing
	waitReady(t, svc)
	pin, err := svc.Index().Pin()
	if err != nil {
		t.Fatalf("Pin: %v", err)
	}
	if _, ok := pin.Lookup(graphmodel.MustParse("capability:c1")); !ok {
		t.Fatal("the owner's node is not in the index")
	}
}

// A failed first build is reported and retried; the service becomes ready once a
// build succeeds.
func TestAFailedBuildIsReportedAndRetried(t *testing.T) {
	boom := errors.New("owner down")
	src := &source{answers: []error{boom}}
	var mu sync.Mutex
	var heard []error
	svc := open(t, src, func(err error) { mu.Lock(); heard = append(heard, err); mu.Unlock() })
	tick := make(chan time.Time)
	svc.after = func(time.Duration) <-chan time.Time { return tick }
	svc.Start()
	tick <- time.Time{} // the retry waits for this
	waitReady(t, svc)
	mu.Lock()
	defer mu.Unlock()
	if len(heard) != 1 || !errors.Is(heard[0], boom) {
		t.Fatalf("reported %v, want the one failure", heard)
	}
}

// Without an OnError, a failure is still retried.
func TestAFailureWithNobodyListeningIsRetried(t *testing.T) {
	src := &source{answers: []error{errors.New("owner down")}}
	svc := open(t, src, nil)
	tick := make(chan time.Time, 1)
	tick <- time.Time{}
	svc.after = func(time.Duration) <-chan time.Time { return tick }
	svc.Start()
	waitReady(t, svc)
}

// Close during the wait between two attempts returns without another attempt.
func TestCloseDuringTheRetryWait(t *testing.T) {
	src := &source{answers: []error{errors.New("owner down")}, scans: make(chan struct{}, 4)}
	svc := open(t, src, nil)
	svc.after = func(time.Duration) <-chan time.Time { return nil } // never fires
	svc.Start()
	<-src.scans
	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if svc.Ready() {
		t.Fatal("ready after a build that never succeeded")
	}
}

// Close during a build abandons it: the owner sees the cancellation and Close
// does not wait for a build that would never end.
func TestCloseDuringABuildDoesNotBlock(t *testing.T) {
	src := &source{block: true, scans: make(chan struct{}, 1)}
	svc := open(t, src, nil)
	svc.Start()
	done := make(chan error, 1)
	go func() { done <- svc.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close blocked on a build in progress")
	}
	<-src.scans
}

func TestCloseWithoutStartAndTwice(t *testing.T) {
	svc := open(t, &source{}, nil)
	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	svc.Start() // after Close: does nothing, and must not panic
}

// Once built, a write asks for a rebuild, which runs after the debounce.
func TestAWriteRebuildsAfterTheDebounce(t *testing.T) {
	src := &source{scans: make(chan struct{}, 4)}
	readied := make(chan struct{})
	svc, err := Open(Config{Dir: filepath.Join(t.TempDir(), "knowledge"), Sources: []index.Source{src}, Debounce: time.Millisecond,
		OnReady: func() { close(readied) }})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	svc.Start()
	<-src.scans
	<-readied
	waitReady(t, svc)
	svc.Index().RequestRebuild()
	select {
	case <-src.scans:
	case <-time.After(10 * time.Second):
		t.Fatal("no rebuild after a request")
	}
}

// TestPackageImportsNoServer (ADR-0590 §3).
func TestPackageImportsNoServer(t *testing.T) {
	pkg, err := build.Import("github.com/pblumer/atlas/api/knowledge", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, imp := range pkg.Imports {
		switch imp {
		case "github.com/pblumer/atlas/api", "github.com/pblumer/atlas/engine", "github.com/pblumer/atlas/state":
			t.Fatalf("imports %s", imp)
		}
	}
}

func TestQuotaIsASlidingWindowPerKey(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	q := NewQuota(2, time.Hour, func() time.Time { return now })
	for i, want := range []bool{true, true, false} {
		if ok, _ := q.Admit("alice"); ok != want {
			t.Fatalf("admission %d = %v", i+1, ok)
		}
	}
	if ok, _ := q.Admit("bob"); !ok {
		t.Fatal("bob shares alice's quota")
	}
	now = now.Add(30 * time.Minute)
	ok, retry := q.Admit("alice")
	if ok || retry != 30*time.Minute {
		t.Fatalf("still full: %v, retry after %v", ok, retry)
	}
	now = now.Add(30*time.Minute + time.Nanosecond)
	if ok, _ := q.Admit("alice"); !ok {
		t.Fatal("the window did not slide")
	}
	none := NewQuota(0, time.Hour, func() time.Time { return now })
	if ok, retry := none.Admit("alice"); ok || retry != time.Hour {
		t.Fatalf("a zero quota: %v %v", ok, retry)
	}
}

// TestTheIndexReadsNoErasedStatement: the scan the index builds from leaves out what
// Erased reports, and an error from it fails the build rather than guess.
func TestTheIndexReadsNoErasedStatement(t *testing.T) {
	ids := []native.ID{{1}, {2}, {3}}
	scan := func(fn func(native.Assertion) error) error {
		for _, id := range ids {
			if err := fn(native.Assertion{ID: id}); err != nil {
				return err
			}
		}
		return nil
	}
	if got := readable(scan, nil); got == nil {
		t.Fatal("no scan without Erased")
	}
	boom := errors.New("vault down")
	var seen []native.ID
	err := readable(scan, func(a native.Assertion) (bool, error) {
		switch a.ID {
		case ids[1]:
			return true, nil
		case ids[2]:
			return false, boom
		}
		return false, nil
	})(func(a native.Assertion) error { seen = append(seen, a.ID); return nil })
	if !errors.Is(err, boom) || len(seen) != 1 || seen[0] != ids[0] {
		t.Fatalf("seen %v, err %v", seen, err)
	}
	// Opened with it, the service's index uses it.
	svc, err := Open(Config{Dir: filepath.Join(t.TempDir(), "knowledge"), Erased: func(native.Assertion) (bool, error) { return false, boom }})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	if _, err := svc.Store().Write(context.Background(), native.Assertion{Subject: "policy:01a25acc-37fa-7498-88b4-6ce91c2deb54", Predicate: "label", Literal: true, LiteralType: "string", Object: "x", ValidTo: native.OpenValidTo, Provenance: native.ProvenanceAsserted, Verification: native.VerificationUnverified, By: "u"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Index().Rebuild(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("rebuild = %v, want the filter's error", err)
	}
}

const svcPolicy = "policy:01a25acc-37fa-7498-88b4-6ce91c2deb54"

func svcLabel(t *testing.T, svc *Service, text string, supersedes native.ID) native.Assertion {
	t.Helper()
	res, err := svc.Store().Write(context.Background(), native.Assertion{Subject: svcPolicy, Predicate: "label", Literal: true, LiteralType: "string",
		Object: text, ValidTo: native.OpenValidTo, Supersedes: supersedes, Provenance: native.ProvenanceAsserted, By: "u"})
	if err != nil {
		t.Fatal(err)
	}
	return res.Assertion
}

// Retention purges what was retired for longer than its kind keeps, and nothing
// live; erasure purges what Erased reports, whatever its retention.
func TestPurgeByRetentionAndErasure(t *testing.T) {
	var erased native.ID
	svc, err := Open(Config{Dir: filepath.Join(t.TempDir(), "knowledge"),
		Retention: map[string]time.Duration{"policy": time.Hour},
		Erased:    func(a native.Assertion) (bool, error) { return a.ID == erased, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	old := svcLabel(t, svc, "Two eyes", native.ID{})
	cur := svcLabel(t, svc, "Four eyes", old.ID)
	ctx := context.Background()

	// Not yet past its retention.
	if res, err := svc.Purge(ctx, time.Unix(0, cur.RecordedAt).Add(time.Minute)); err != nil || res != (PurgeResult{}) {
		t.Fatalf("early: %+v %v", res, err)
	}
	if res, err := svc.Purge(ctx, time.Unix(0, cur.RecordedAt).Add(2*time.Hour)); err != nil || res != (PurgeResult{Retired: 1}) {
		t.Fatalf("retired: %+v %v", res, err)
	}
	if a, _, _ := svc.Store().Get(old.ID); !a.Purged() {
		t.Fatal("not purged")
	}
	if a, _, _ := svc.Store().Get(cur.ID); a.Purged() {
		t.Fatal("a live statement purged")
	}
	erased = cur.ID
	if res, err := svc.Purge(ctx, time.Unix(0, cur.RecordedAt)); err != nil || res != (PurgeResult{Erased: 1}) {
		t.Fatalf("erased: %+v %v", res, err)
	}
	// Another kind's retention says nothing about policies.
	svc.cfg.Retention = map[string]time.Duration{"source": time.Nanosecond}
	third := svcLabel(t, svc, "Six eyes", native.ID{})
	svcLabel(t, svc, "Eight eyes", third.ID)
	if res, err := svc.Purge(ctx, time.Now().Add(time.Hour)); err != nil || res != (PurgeResult{}) {
		t.Fatalf("other kind: %+v %v", res, err)
	}
	boom := errors.New("vault down")
	svc.cfg.Erased = func(native.Assertion) (bool, error) { return false, boom }
	if _, err := svc.Purge(ctx, time.Now()); !errors.Is(err, boom) {
		t.Fatalf("erased error: %v", err)
	}
}

// The running service purges on its interval when a kind has a retention, and on
// request; a failed purge is reported.
func TestTheServicePurgesOnItsIntervalAndOnRequest(t *testing.T) {
	purged := make(chan PurgeResult, 4)
	failed := make(chan error, 4)
	var mu sync.Mutex
	var erasedErr error
	svc, err := Open(Config{Dir: filepath.Join(t.TempDir(), "knowledge"), PurgeInterval: time.Millisecond,
		Retention: map[string]time.Duration{"policy": time.Nanosecond},
		Erased: func(native.Assertion) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			return false, erasedErr
		},
		OnPurged: func(r PurgeResult) { purged <- r },
		OnError:  func(err error) { failed <- err }})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	old := svcLabel(t, svc, "Two eyes", native.ID{})
	svcLabel(t, svc, "Four eyes", old.ID)
	svc.Start()
	select {
	case r := <-purged:
		if r.Retired != 1 {
			t.Fatalf("purged %+v", r)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no purge on the interval")
	}
	mu.Lock()
	erasedErr = errors.New("vault down")
	mu.Unlock()
	svc.RequestPurge()
	svc.RequestPurge() // folds into the pending one
	select {
	case <-failed:
	case <-time.After(10 * time.Second):
		t.Fatal("a failed purge was not reported")
	}
}
