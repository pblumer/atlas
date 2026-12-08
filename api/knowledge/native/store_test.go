package native

import (
	"context"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cockroachdb/pebble"
)

func testAssertion(subject, pred, obj string) Assertion {
	return Assertion{
		Subject:         subject,
		Predicate:       pred,
		Object:          obj,
		ValidFrom:       100,
		ValidTo:         OpenValidTo,
		Provenance:      ProvenanceAsserted,
		Verification:    VerificationUnverified,
		By:              "alice",
		OntologyVersion: "1.0",
	}
}

func TestNoForbiddenImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("ParseFile(%s): %v", e.Name(), err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if path == "github.com/pblumer/atlas/api" ||
				strings.HasPrefix(path, "github.com/pblumer/atlas/engine") ||
				strings.HasPrefix(path, "github.com/pblumer/atlas/state") {
				t.Fatalf("%s imports forbidden package %q", e.Name(), path)
			}
		}
	}
}

func TestWriteReadSupersedeChainAndReopen(t *testing.T) {
	dir := t.TempDir()
	var now atomic.Int64
	now.Store(1_000_000)

	s, err := Open(dir,
		WithBlockCacheBytes(4<<20),
		WithMemtableBytes(2<<20),
		WithMaxConcurrentCompactions(2),
		WithNow(now.Load),
	)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Write first assertion; caller-supplied RecordedAt must be overwritten by store.
	a1 := testAssertion("capability:pol-p1", "governs", "capability:c1")
	a1.RecordedAt = 42
	res1, err := s.Write(context.Background(), a1)
	if err != nil {
		t.Fatalf("Write a1: %v", err)
	}
	if !res1.Created {
		t.Fatal("res1.Created = false, want true")
	}
	if res1.Assertion.RecordedAt < 1_000_000 {
		t.Fatalf("RecordedAt = %d, expected >= 1_000_000 (must ignore caller value)", res1.Assertion.RecordedAt)
	}

	// Write a literal property assertion and a second edge.
	aLit := testAssertion("capability:pol-p1", "title", "Data Retention")
	aLit.Literal = true
	aLit.LiteralType = "string"
	resLit, err := s.Write(context.Background(), aLit)
	if err != nil {
		t.Fatalf("Write aLit: %v", err)
	}

	// Supersede a1 even if wall clock skews backwards!
	now.Store(500_000)
	a2 := testAssertion("capability:pol-p1", "governs", "capability:c2")
	a2.Supersedes = res1.Assertion.ID
	res2, err := s.Write(context.Background(), a2)
	if err != nil {
		t.Fatalf("Write a2: %v", err)
	}
	if res2.Assertion.RecordedAt <= res1.Assertion.RecordedAt {
		t.Fatalf("RecordedAt not monotonic across backward clock: %d <= %d", res2.Assertion.RecordedAt, res1.Assertion.RecordedAt)
	}

	// Superseding a1 again must return ErrConflict.
	aDupSup := testAssertion("capability:pol-p1", "governs", "capability:c3")
	aDupSup.Supersedes = res1.Assertion.ID
	if _, err := s.Write(context.Background(), aDupSup); !errors.Is(err, ErrConflict) {
		t.Fatalf("double supersession err = %v, want ErrConflict", err)
	}

	// Superseding an unknown assertion returns ErrNotFound.
	aMissingSup := testAssertion("capability:pol-p1", "governs", "capability:c4")
	aMissingSup.Supersedes = ID{9, 9, 9}
	if _, err := s.Write(context.Background(), aMissingSup); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing supersession err = %v, want ErrNotFound", err)
	}

	// Close and reopen: verify persistence, secondary indexes, chain, as-of, monotonic clock.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	now.Store(100) // even lower clock on reopen
	s, err = Open(dir, WithNow(now.Load))
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()

	if s.LastRecordedAt() != res2.Assertion.RecordedAt {
		t.Fatalf("LastRecordedAt = %d, want %d", s.LastRecordedAt(), res2.Assertion.RecordedAt)
	}
	_ = s.DiskBytes()

	got1, ok, err := s.Get(res1.Assertion.ID)
	if err != nil || !ok {
		t.Fatalf("Get(a1): ok=%v err=%v", ok, err)
	}
	if got1.Verification != VerificationSuperseded {
		t.Fatalf("superseded assertion verification = %v, want superseded", got1.Verification)
	}
	succ, ok, err := s.Successor(res1.Assertion.ID)
	if err != nil || !ok || succ != res2.Assertion.ID {
		t.Fatalf("Successor(a1) = (%s, %v, %v), want %s", succ, ok, err, res2.Assertion.ID)
	}
	if _, ok, err := s.Successor(res2.Assertion.ID); err != nil || ok {
		t.Fatalf("Successor(a2) = (%v, %v), want false", ok, err)
	}
	if _, ok, err := s.Get(ID{7, 7}); err != nil || ok {
		t.Fatalf("Get(unknown) = (%v, %v), want false", ok, err)
	}

	bySubj, err := s.BySubject("capability:pol-p1")
	if err != nil {
		t.Fatalf("BySubject: %v", err)
	}
	if len(bySubj) != 3 {
		t.Fatalf("BySubject len = %d, want 3", len(bySubj))
	}

	byPO, err := s.ByPredicateObject("governs", "capability:c2")
	if err != nil {
		t.Fatalf("ByPredicateObject: %v", err)
	}
	if len(byPO) != 1 || byPO[0] != res2.Assertion.ID {
		t.Fatalf("ByPredicateObject = %v, want [%s]", byPO, res2.Assertion.ID)
	}
	// Literals are excluded from edge index o.
	byLit, err := s.ByPredicateObject("title", resLit.Assertion.Object)
	if err != nil || len(byLit) != 0 {
		t.Fatalf("ByPredicateObject(literal) = (%v, %v), want empty", byLit, err)
	}

	chain, err := s.Chain(res2.Assertion.ID)
	if err != nil {
		t.Fatalf("Chain: %v", err)
	}
	if len(chain) != 2 || chain[0] != res2.Assertion.ID || chain[1] != res1.Assertion.ID {
		t.Fatalf("Chain = %v, want [%s, %s]", chain, res2.Assertion.ID, res1.Assertion.ID)
	}

	asOf, ok, err := s.AsOf("capability:pol-p1", "governs", 100)
	if err != nil || !ok || asOf.ID != res2.Assertion.ID {
		t.Fatalf("AsOf(100) = (%s, %v, %v), want %s", asOf.ID, ok, err, res2.Assertion.ID)
	}
	if _, ok, err := s.AsOf("capability:pol-p1", "governs", 99); err != nil || ok {
		t.Fatalf("AsOf(99) = (%v, %v), want false", ok, err)
	}

	var scanned int
	if err := s.ScanAll(func(a Assertion) error {
		scanned++
		return nil
	}); err != nil || scanned != 3 {
		t.Fatalf("ScanAll count=%d err=%v, want 3 nil", scanned, err)
	}
}

func TestIdempotencySourceItemAndIdempotencyKey(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	// 1) (source, item, digest): same item twice -> one record.
	imp1 := testAssertion("capability:pol-p1", "governs", "capability:c1")
	imp1.Provenance = ProvenanceImported
	imp1.Source = "source:file/sha256abc"
	imp1.SourceItem = "item-1"
	r1, err := s.Write(context.Background(), imp1)
	if err != nil || !r1.Created {
		t.Fatalf("first import: created=%v err=%v", r1.Created, err)
	}

	r1Again, err := s.Write(context.Background(), imp1)
	if err != nil {
		t.Fatalf("duplicate import err: %v", err)
	}
	if r1Again.Created || r1Again.Assertion.ID != r1.Assertion.ID {
		t.Fatalf("duplicate import created=%v id=%s, want false %s", r1Again.Created, r1Again.Assertion.ID, r1.Assertion.ID)
	}

	// Same (source, item) with different content without supersede option -> ErrConflict.
	impChanged := imp1
	impChanged.Object = "capability:c2"
	if _, err := s.Write(context.Background(), impChanged); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed digest without supersede err = %v, want ErrConflict", err)
	}

	// Same (source, item) with WithSupersedeOnDigestChange -> new assertion superseding old one.
	r2, err := s.Write(context.Background(), impChanged, WithSupersedeOnDigestChange())
	if err != nil || !r2.Created || r2.Assertion.Supersedes != r1.Assertion.ID {
		t.Fatalf("changed digest with supersede: created=%v sup=%s err=%v", r2.Created, r2.Assertion.Supersedes, err)
	}
	// Re-importing the changed digest again is now an idempotent no-op returning r2.
	r2Again, err := s.Write(context.Background(), impChanged, WithSupersedeOnDigestChange())
	if err != nil || r2Again.Created || r2Again.Assertion.ID != r2.Assertion.ID {
		t.Fatalf("re-import r2: created=%v id=%s err=%v", r2Again.Created, r2Again.Assertion.ID, err)
	}

	// 2) Caller IdempotencyKey: same key + same content -> no-op; same key + different content -> ErrConflict.
	k1 := testAssertion("capability:pol-p2", "governs", "process:app/proc")
	k1.IdempotencyKey = "req-42"
	kr1, err := s.Write(context.Background(), k1)
	if err != nil || !kr1.Created {
		t.Fatalf("first keyed write: created=%v err=%v", kr1.Created, err)
	}
	kr1Again, err := s.Write(context.Background(), k1)
	if err != nil || kr1Again.Created || kr1Again.Assertion.ID != kr1.Assertion.ID {
		t.Fatalf("duplicate keyed write: created=%v id=%s err=%v", kr1Again.Created, kr1Again.Assertion.ID, err)
	}
	kDiff := k1
	kDiff.Object = "process:app/other"
	if _, err := s.Write(context.Background(), kDiff); !errors.Is(err, ErrConflict) {
		t.Fatalf("same key different content err = %v, want ErrConflict", err)
	}

	// Batch write including two items with same key inside the same batch.
	b1 := testAssertion("capability:pol-p3", "governs", "capability:c9")
	b1.IdempotencyKey = "batch-key-1"
	results, err := s.AppendBatch(context.Background(), []Assertion{b1, b1})
	if err != nil {
		t.Fatalf("AppendBatch: %v", err)
	}
	if len(results) != 2 || !results[0].Created || results[1].Created || results[0].Assertion.ID != results[1].Assertion.ID {
		t.Fatalf("AppendBatch idempotency unexpected: %+v", results)
	}
	// Same IdempotencyKey with different content in the same batch -> ErrConflict.
	b1Diff := b1
	b1Diff.Object = "capability:c10"
	if _, err := s.AppendBatch(context.Background(), []Assertion{b1, b1Diff}); !errors.Is(err, ErrConflict) {
		t.Fatalf("AppendBatch conflicting IdempotencyKey err = %v, want ErrConflict", err)
	}
	// Two identical (Source, SourceItem) items in the same batch -> one record.
	sItem := testAssertion("capability:pol-p4", "governs", "capability:c11")
	sItem.Provenance = ProvenanceImported
	sItem.Source = "source:file/same-batch"
	sItem.SourceItem = "row-1"
	sRes, err := s.AppendBatch(context.Background(), []Assertion{sItem, sItem})
	if err != nil || len(sRes) != 2 || !sRes[0].Created || sRes[1].Created || sRes[0].Assertion.ID != sRes[1].Assertion.ID {
		t.Fatalf("AppendBatch same source item: %+v err=%v", sRes, err)
	}
	// Same (Source, SourceItem) with different digest in the same batch: conflict without supersede, chain with supersede.
	sItemChanged := sItem
	sItemChanged.Object = "capability:c12"
	sItemChanged.SourceItem = "row-2"
	sItemOrig := sItem
	sItemOrig.SourceItem = "row-2"
	if _, err := s.AppendBatch(context.Background(), []Assertion{sItemOrig, sItemChanged}); !errors.Is(err, ErrConflict) {
		t.Fatalf("AppendBatch source conflict err = %v, want ErrConflict", err)
	}
	supRes, err := s.AppendBatch(context.Background(), []Assertion{sItemOrig, sItemChanged}, WithSupersedeOnDigestChange())
	if err != nil || len(supRes) != 2 || supRes[1].Assertion.Supersedes != supRes[0].Assertion.ID {
		t.Fatalf("AppendBatch source supersede: %+v err=%v", supRes, err)
	}
	// Double supersession within a single batch -> ErrConflict.
	if _, err := s.AppendBatch(context.Background(), []Assertion{
		{Subject: "capability:pol-p5", Predicate: "governs", Object: "capability:a", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, Supersedes: r1.Assertion.ID},
		{Subject: "capability:pol-p5", Predicate: "governs", Object: "capability:b", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, Supersedes: r1.Assertion.ID},
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("AppendBatch double supersession err = %v, want ErrConflict", err)
	}
	// AsOf skips superseded assertion and returns earlier live overlapping one.
	aBase := testAssertion("capability:pol-asof-skip", "governs", "capability:1")
	aBase.ValidFrom, aBase.ValidTo = 100, 500
	rBase, err := s.Write(context.Background(), aBase)
	if err != nil {
		t.Fatalf("Write aBase: %v", err)
	}
	aTarget := testAssertion("capability:pol-asof-skip", "governs", "capability:2")
	aTarget.ValidFrom, aTarget.ValidTo = 100, 500
	rTarget, err := s.Write(context.Background(), aTarget)
	if err != nil {
		t.Fatalf("Write aTarget: %v", err)
	}
	aReplacement := testAssertion("capability:pol-asof-other", "governs", "capability:3")
	aReplacement.ValidFrom, aReplacement.ValidTo = 100, 500
	aReplacement.Supersedes = rTarget.Assertion.ID
	if _, err := s.Write(context.Background(), aReplacement); err != nil {
		t.Fatalf("Write aReplacement: %v", err)
	}
	gotAsOf, ok, err := s.AsOf("capability:pol-asof-skip", "governs", 200)
	if err != nil || !ok || gotAsOf.ID != rBase.Assertion.ID {
		t.Fatalf("AsOf skipping superseded = (%s, %v, %v), want %s", gotAsOf.ID, ok, err, rBase.Assertion.ID)
	}
	emptyRes, err := s.AppendBatch(context.Background(), nil)
	if err != nil || len(emptyRes) != 0 {
		t.Fatalf("empty AppendBatch = (%v, %v), want nil nil", emptyRes, err)
	}
}

func TestRecordVerificationAndJobIdempotency(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	prop := testAssertion("capability:pol-p1", "about", "capability:c1")
	prop.Provenance = ProvenanceHypothesized
	res, err := s.Write(context.Background(), prop)
	if err != nil {
		t.Fatalf("Write proposal: %v", err)
	}

	// Job-driven verification succeeds once, retries idempotently, conflicts on different verdict.
	vw := VerificationWrite{
		AssertionID:        res.Assertion.ID,
		Verdict:            VerificationVerified,
		By:                 "reviewer",
		ProcessInstanceKey: "pi-100",
		JobKey:             "job-77",
		Reason:             "confirmed",
	}
	v1, err := s.RecordVerification(context.Background(), vw)
	if err != nil || !v1.Created || v1.Record.Verdict != VerificationVerified {
		t.Fatalf("first verification: created=%v rec=%+v err=%v", v1.Created, v1.Record, err)
	}
	vRetry, err := s.RecordVerification(context.Background(), vw)
	if err != nil || vRetry.Created || vRetry.Record.ID != v1.Record.ID {
		t.Fatalf("verification retry: created=%v id=%s err=%v", vRetry.Created, vRetry.Record.ID, err)
	}
	vwConflict := vw
	vwConflict.Verdict = VerificationRejected
	if _, err := s.RecordVerification(context.Background(), vwConflict); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting job verification err = %v, want ErrConflict", err)
	}

	// Non-job verification (e.g. disputed later) appends a second record.
	v2, err := s.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: res.Assertion.ID,
		Verdict:     VerificationDisputed,
		By:          "auditor",
	})
	if err != nil || !v2.Created {
		t.Fatalf("second verification: created=%v err=%v", v2.Created, err)
	}

	got, ok, err := s.Get(res.Assertion.ID)
	if err != nil || !ok || got.Verification != VerificationDisputed {
		t.Fatalf("assertion after verifications: ok=%v verif=%v err=%v", ok, got.Verification, err)
	}
	hist, err := s.Verifications(res.Assertion.ID)
	if err != nil || len(hist) != 2 || hist[0].ID != v1.Record.ID || hist[1].ID != v2.Record.ID {
		t.Fatalf("Verifications = (%+v, %v), want 2 chronological records", hist, err)
	}

	// Validation and NotFound branches.
	if _, err := s.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: ID{9, 9},
		Verdict:     VerificationVerified,
		By:          "alice",
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing assertion verification err = %v, want ErrNotFound", err)
	}
	if _, err := s.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: res.Assertion.ID,
		Verdict:     VerificationUnverified,
		By:          "alice",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid verdict err = %v, want ErrInvalidInput", err)
	}
	if _, err := s.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: res.Assertion.ID,
		Verdict:     VerificationVerified,
		By:          "",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty verifier err = %v, want ErrInvalidInput", err)
	}
	if _, err := s.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: ID{},
		Verdict:     VerificationVerified,
		By:          "alice",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("zero assertionID err = %v, want ErrInvalidInput", err)
	}
}

func TestValidationAndAsOfHalfOpenAndUnbounded(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer s.Close()

	badCases := []Assertion{
		{Subject: "", Predicate: "governs", Object: "capability:x", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted},
		{Subject: "capability:a", Predicate: "", Object: "capability:x", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted},
		{Subject: "capability:a", Predicate: "governs", Object: "", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted},
		{Subject: "capability:a\x00b", Predicate: "governs", Object: "capability:x", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted},
		{Subject: "capability:a", Predicate: "g\x00p", Object: "capability:x", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted},
		{Subject: "capability:a", Predicate: "governs", Object: "x\x00y", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted},
		{Subject: "capability:a", Predicate: "governs", Object: "capability:x", ValidFrom: 10, ValidTo: 10, Provenance: ProvenanceAsserted},
		{Subject: "capability:a", Predicate: "governs", Object: "capability:x", ValidFrom: 20, ValidTo: 10, Provenance: ProvenanceAsserted},
		{Subject: "capability:a", Predicate: "governs", Object: "capability:x", ValidTo: OpenValidTo, Provenance: Provenance(99)},
		{Subject: "capability:a", Predicate: "governs", Object: "capability:x", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, Verification: Verification(99)},
		{Subject: "capability:a", Predicate: "governs", Object: "capability:x", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, Source: "s\x001", SourceItem: "1"},
		{Subject: "capability:a", Predicate: "governs", Object: "capability:x", ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, Source: "s1"},
	}
	for i, tc := range badCases {
		if _, err := s.Write(context.Background(), tc); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("badCase[%d] err = %v, want ErrInvalidInput", i, err)
		}
	}

	// Valid interval [100, 200) and [300, 400): half-open boundary checks.
	a1 := testAssertion("capability:pol-p1", "governs", "capability:1")
	a1.ValidFrom, a1.ValidTo = 100, 200
	r1, err := s.Write(context.Background(), a1)
	if err != nil {
		t.Fatalf("Write a1: %v", err)
	}
	a2 := testAssertion("capability:pol-p1", "governs", "capability:2")
	a2.ValidFrom, a2.ValidTo = 300, 400
	r2, err := s.Write(context.Background(), a2)
	if err != nil {
		t.Fatalf("Write a2: %v", err)
	}
	// Exact start 100 matches r1; exact end 200 is excluded.
	if got, ok, err := s.AsOf("capability:pol-p1", "governs", 100); err != nil || !ok || got.ID != r1.Assertion.ID {
		t.Fatalf("AsOf(100) = (%s, %v, %v)", got.ID, ok, err)
	}
	if _, ok, err := s.AsOf("capability:pol-p1", "governs", 200); err != nil || ok {
		t.Fatalf("AsOf(200) = (%v, %v), want false", ok, err)
	}
	if got, ok, err := s.AsOf("capability:pol-p1", "governs", 350); err != nil || !ok || got.ID != r2.Assertion.ID {
		t.Fatalf("AsOf(350) = (%s, %v, %v)", got.ID, ok, err)
	}
}

func TestOpenRealErrorAndPebbleErrorPaths(t *testing.T) {
	// Real Pebble lock error when opening the same dir twice.
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("second Open on locked dir succeeded, want error")
	}
	_ = s.Close()

	// Invalid path (file instead of directory) fails MkdirAll.
	filePath := filepath.Join(t.TempDir(), "notadir")
	if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := Open(filepath.Join(filePath, "sub")); err == nil {
		t.Fatal("Open under regular file succeeded, want error")
	}

	// Open error from pebble.Open seam.
	boom := errors.New("boom")
	if _, err := openWithOpener(dir, func(string, *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return nil, pebble.NewCache(1 << 20), boom
	}); !errors.Is(err, boom) {
		t.Fatalf("open error = %v, want boom", err)
	}

	// Meta read error on Open.
	dbMetaErr := newFakeDB()
	dbMetaErr.getErr = boom
	if _, err := openWithOpener(dir, func(string, *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return dbMetaErr, nil, nil
	}); !errors.Is(err, boom) {
		t.Fatalf("meta get error = %v, want boom", err)
	}

	// Corrupt meta length on Open.
	dbCorruptMeta := newFakeDB()
	dbCorruptMeta.data[string(keyMeta(metaLastRecordedAt))] = []byte{1, 2}
	if _, err := openWithOpener(dir, func(string, *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return dbCorruptMeta, nil, nil
	}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt meta error = %v, want ErrCorrupt", err)
	}

	// Test every read/write/iterate/close error path through fakeDB.
	db := newFakeDB()
	fs, err := openWithOpener(dir, func(string, *pebble.Options) (pebbleDB, *pebble.Cache, error) {
		return db, nil, nil
	})
	if err != nil {
		t.Fatalf("open fake: %v", err)
	}
	res, err := fs.Write(context.Background(), testAssertion("capability:pol-p1", "governs", "capability:1"))
	if err != nil {
		t.Fatalf("Write fake: %v", err)
	}

	// UUID minting error.
	fs.mintID = func() (ID, error) { return ID{}, boom }
	if _, err := fs.Write(context.Background(), testAssertion("capability:pol-p1", "governs", "capability:2")); !errors.Is(err, boom) {
		t.Fatalf("mintID error on Write = %v, want boom", err)
	}
	if _, err := fs.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: res.Assertion.ID,
		Verdict:     VerificationVerified,
		By:          "alice",
	}); !errors.Is(err, boom) {
		t.Fatalf("mintID error on Verify = %v, want boom", err)
	}
	fs.mintID = NewID

	// db.Get errors across read & write methods.
	db.getErr = boom
	if _, _, err := fs.Get(res.Assertion.ID); !errors.Is(err, boom) {
		t.Fatalf("Get error = %v, want boom", err)
	}
	if _, _, err := fs.Successor(res.Assertion.ID); !errors.Is(err, boom) {
		t.Fatalf("Successor error = %v, want boom", err)
	}
	if _, err := fs.Chain(res.Assertion.ID); !errors.Is(err, boom) {
		t.Fatalf("Chain error = %v, want boom", err)
	}
	if _, err := fs.Write(context.Background(), Assertion{
		Subject: "capability:pol-p1", Predicate: "governs", Object: "capability:2",
		ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, Supersedes: res.Assertion.ID,
	}); !errors.Is(err, boom) {
		t.Fatalf("Supersedes Get error = %v, want boom", err)
	}
	if _, err := fs.Write(context.Background(), Assertion{
		Subject: "capability:pol-p1", Predicate: "governs", Object: "capability:2",
		ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, IdempotencyKey: "k1",
	}); !errors.Is(err, boom) {
		t.Fatalf("IdempotencyKey Get error = %v, want boom", err)
	}
	if _, err := fs.Write(context.Background(), Assertion{
		Subject: "capability:pol-p1", Predicate: "governs", Object: "capability:2",
		ValidTo: OpenValidTo, Provenance: ProvenanceImported, Source: "s1", SourceItem: "i1",
	}); !errors.Is(err, boom) {
		t.Fatalf("SourceItem Get error = %v, want boom", err)
	}
	if _, err := fs.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: res.Assertion.ID, Verdict: VerificationVerified, By: "alice", JobKey: "j1",
	}); !errors.Is(err, boom) {
		t.Fatalf("RecordVerification job Get error = %v, want boom", err)
	}
	if _, err := fs.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: res.Assertion.ID, Verdict: VerificationVerified, By: "alice",
	}); !errors.Is(err, boom) {
		t.Fatalf("RecordVerification assertion Get error = %v, want boom", err)
	}
	db.getErr = nil

	// Closer.Close error on Get.
	db.getCloserErr = boom
	if _, _, err := fs.Get(res.Assertion.ID); !errors.Is(err, boom) {
		t.Fatalf("Get closer error = %v, want boom", err)
	}
	db.getCloserErr = nil

	// Iter creation error.
	db.iterErr = boom
	if _, err := fs.BySubject("capability:pol-p1"); !errors.Is(err, boom) {
		t.Fatalf("BySubject iter error = %v, want boom", err)
	}
	if _, _, err := fs.AsOf("capability:pol-p1", "governs", 100); !errors.Is(err, boom) {
		t.Fatalf("AsOf iter error = %v, want boom", err)
	}
	if _, err := fs.Verifications(res.Assertion.ID); !errors.Is(err, boom) {
		t.Fatalf("Verifications iter error = %v, want boom", err)
	}
	if err := fs.ScanAll(func(Assertion) error { return nil }); !errors.Is(err, boom) {
		t.Fatalf("ScanAll iter error = %v, want boom", err)
	}
	db.iterErr = nil

	// Iter next / close errors.
	db.iterNextErr = boom
	if _, err := fs.BySubject("capability:pol-p1"); !errors.Is(err, boom) {
		t.Fatalf("BySubject iterNext error = %v, want boom", err)
	}
	if _, _, err := fs.AsOf("capability:pol-p1", "governs", 9999999); !errors.Is(err, boom) {
		t.Fatalf("AsOf iterNext error = %v, want boom", err)
	}
	if _, err := fs.Verifications(res.Assertion.ID); !errors.Is(err, boom) {
		t.Fatalf("Verifications iterNext error = %v, want boom", err)
	}
	if err := fs.ScanAll(func(Assertion) error { return nil }); !errors.Is(err, boom) {
		t.Fatalf("ScanAll iterNext error = %v, want boom", err)
	}
	db.iterNextErr = nil

	db.iterCloseErr = boom
	if _, err := fs.BySubject("capability:pol-p1"); !errors.Is(err, boom) {
		t.Fatalf("BySubject iterClose error = %v, want boom", err)
	}
	if err := fs.ScanAll(func(Assertion) error { return nil }); !errors.Is(err, boom) {
		t.Fatalf("ScanAll iterClose error = %v, want boom", err)
	}
	db.iterCloseErr = nil

	// ScanAll callback error.
	if err := fs.ScanAll(func(Assertion) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("ScanAll cb error = %v, want boom", err)
	}

	// Corrupt secondary/record payloads.
	db.mu.Lock()
	db.data[string(keyValid("capability:pol-p1", "governs", res.Assertion.ID))] = []byte{1, 2}
	db.mu.Unlock()
	if _, _, err := fs.AsOf("capability:pol-p1", "governs", 100); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("AsOf corrupt interval error = %v, want ErrCorrupt", err)
	}
	db.mu.Lock()
	db.data[string(keyValid("capability:pol-p1", "governs", res.Assertion.ID))] = func() []byte {
		b := encodeValidInterval(100, OpenValidTo)
		return b[:]
	}()
	// Corrupt superseded lookup in AsOf.
	db.getErr = boom
	db.mu.Unlock()
	if _, _, err := fs.AsOf("capability:pol-p1", "governs", 100); !errors.Is(err, boom) {
		t.Fatalf("AsOf superseded get error = %v, want boom", err)
	}
	db.getErr = nil

	// Corrupt verification record and ScanAll record.
	db.mu.Lock()
	vid, _ := NewID()
	db.data[string(keyVerification(res.Assertion.ID, vid))] = []byte{99}
	db.mu.Unlock()
	if _, err := fs.Verifications(res.Assertion.ID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Verifications corrupt error = %v, want ErrCorrupt", err)
	}

	// Broken supersession chain (missing target or cycle).
	idA, _ := NewID()
	aBroken := testAssertion("capability:pol-p9", "governs", "capability:9")
	aBroken.ID = idA
	aBroken.Supersedes = ID{8, 8}
	db.mu.Lock()
	db.data[string(keyRecord(idA))] = encodeAssertion(nil, &aBroken)
	db.mu.Unlock()
	if _, err := fs.Chain(idA); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Chain broken link error = %v, want ErrCorrupt", err)
	}
	// Cycle detection in Chain.
	aCycle := aBroken
	aCycle.Supersedes = idA
	db.mu.Lock()
	db.data[string(keyRecord(idA))] = encodeAssertion(nil, &aCycle)
	db.mu.Unlock()
	if _, err := fs.Chain(idA); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Chain cycle error = %v, want ErrCorrupt", err)
	}

	db.mu.Lock()
	db.data[string(keyRecord(res.Assertion.ID))] = []byte{99}
	db.mu.Unlock()
	if _, _, err := fs.Get(res.Assertion.ID); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Get corrupt record error = %v, want ErrCorrupt", err)
	}
	if err := fs.ScanAll(func(Assertion) error { return nil }); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("ScanAll corrupt record error = %v, want ErrCorrupt", err)
	}

	// Create a clean assertion for batch.Set and verification tests (res.Assertion was corrupted above for ScanAll).
	resClean, err := fs.Write(context.Background(), testAssertion("capability:pol-clean", "governs", "capability:clean"))
	if err != nil {
		t.Fatalf("Write resClean: %v", err)
	}

	// Batch set and commit errors at each Set call position.
	for setAt := 1; setAt <= 9; setAt++ {
		db.batchSetErr = boom
		db.batchSetAt = setAt
		aErr := testAssertion("capability:pol-p2", "governs", "capability:2")
		aErr.Supersedes = resClean.Assertion.ID
		aErr.IdempotencyKey = "set-fail-key"
		aErr.Provenance = ProvenanceImported
		aErr.Source = "source:setfail"
		aErr.SourceItem = "item-1"
		if _, err := fs.Write(context.Background(), aErr); !errors.Is(err, boom) {
			t.Fatalf("batch.Set(%d) error = %v, want boom", setAt, err)
		}
	}
	for setAt := 1; setAt <= 3; setAt++ {
		db.batchSetErr = boom
		db.batchSetAt = setAt
		if _, err := fs.RecordVerification(context.Background(), VerificationWrite{
			AssertionID: resClean.Assertion.ID,
			Verdict:     VerificationVerified,
			By:          "alice",
			JobKey:      "job-set-fail",
		}); !errors.Is(err, boom) {
			t.Fatalf("RecordVerification batch.Set(%d) error = %v, want boom", setAt, err)
		}
	}
	db.batchSetErr = nil
	db.batchSetAt = 0

	// Corrupt idempotency, source-item, and verification job-key values + missing targets.
	db.mu.Lock()
	aMissing := testAssertion("capability:pol-p1", "governs", "capability:m")
	missingDig := aMissing.computeDigest()
	db.data[string(keyIdempotency(idempScopeAssertion, "corrupt-val"))] = []byte{1}
	db.data[string(keyIdempotency(idempScopeAssertion, "missing-target"))] = encodeIdempotencyValue(
		missingDig, ID{6, 6})
	db.data[string(keySourceItem("s-corrupt", "i1"))] = []byte{1}
	db.data[string(keySourceItem("s-missing", "i1"))] = encodeIdempotencyValue(
		missingDig, ID{6, 7})
	db.data[string(keyIdempotency(idempScopeVerification, "v-corrupt"))] = []byte{1}
	vwMiss := VerificationWrite{AssertionID: resClean.Assertion.ID, Verdict: VerificationVerified, By: "alice", JobKey: "v-missing"}
	db.data[string(keyIdempotency(idempScopeVerification, "v-missing"))] = encodeIdempotencyValue(verificationDigest(vwMiss), ID{6, 8})
	// Also test corrupt verification record behind valid job key.
	vidCorrupt, _ := NewID()
	vwCorruptRec := VerificationWrite{AssertionID: resClean.Assertion.ID, Verdict: VerificationVerified, By: "alice", JobKey: "v-corrupt-rec"}
	db.data[string(keyIdempotency(idempScopeVerification, "v-corrupt-rec"))] = encodeIdempotencyValue(verificationDigest(vwCorruptRec), vidCorrupt)
	db.data[string(keyVerification(resClean.Assertion.ID, vidCorrupt))] = []byte{99}
	// Corrupt Successor length.
	db.data[string(keySuperseded(ID{5, 5}))] = []byte{1, 2, 3}
	db.mu.Unlock()

	if _, _, err := fs.Successor(ID{5, 5}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Successor corrupt length err = %v, want ErrCorrupt", err)
	}
	db.mu.Lock()
	db.data[string(keySuperseded(ID{5, 5}))] = make([]byte, 16)
	db.mu.Unlock()
	db.getCloserErr = boom
	if _, _, err := fs.Successor(ID{5, 5}); !errors.Is(err, boom) {
		t.Fatalf("Successor closer err = %v, want boom", err)
	}
	db.getCloserErr = nil

	if _, err := fs.Write(context.Background(), Assertion{
		Subject: "capability:pol-p1", Predicate: "governs", Object: "capability:m",
		ValidTo: OpenValidTo, Provenance: ProvenanceAsserted, IdempotencyKey: "corrupt-val",
	}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt idempotency key err = %v, want ErrCorrupt", err)
	}
	aMissingIdemp := aMissing
	aMissingIdemp.IdempotencyKey = "missing-target"
	if _, err := fs.Write(context.Background(), aMissingIdemp); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("missing target idempotency key err = %v, want ErrCorrupt", err)
	}
	if _, err := fs.Write(context.Background(), Assertion{
		Subject: "capability:pol-p1", Predicate: "governs", Object: "capability:m",
		ValidTo: OpenValidTo, Provenance: ProvenanceImported, Source: "s-corrupt", SourceItem: "i1",
	}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt source item err = %v, want ErrCorrupt", err)
	}
	aMissingSrc := aMissing
	aMissingSrc.Provenance = ProvenanceImported
	aMissingSrc.Source = "s-missing"
	aMissingSrc.SourceItem = "i1"
	if _, err := fs.Write(context.Background(), aMissingSrc); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("missing target source item err = %v, want ErrCorrupt", err)
	}
	if _, err := fs.RecordVerification(context.Background(), VerificationWrite{
		AssertionID: resClean.Assertion.ID, Verdict: VerificationVerified, By: "alice", JobKey: "v-corrupt",
	}); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt job key err = %v, want ErrCorrupt", err)
	}
	if _, err := fs.RecordVerification(context.Background(), vwMiss); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("missing verification target err = %v, want ErrCorrupt", err)
	}
	if _, err := fs.RecordVerification(context.Background(), vwCorruptRec); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt verification record behind job key err = %v, want ErrCorrupt", err)
	}

	// AsOf finishIter error when iterCloseErr is set and interval does not match.
	db.iterCloseErr = boom
	if _, _, err := fs.AsOf("capability:pol-p1", "governs", 9999999); !errors.Is(err, boom) {
		t.Fatalf("AsOf finishIter err = %v, want boom", err)
	}
	db.iterCloseErr = nil

	db.commitErr = boom
	if _, err := fs.Write(context.Background(), testAssertion("capability:pol-p2", "governs", "capability:2")); !errors.Is(err, boom) {
		t.Fatalf("batch.Commit error = %v, want boom", err)
	}
	db.commitErr = nil

	// db.Close error surfaces.
	db.closeErr = boom
	if err := fs.Close(); !errors.Is(err, boom) {
		t.Fatalf("Close error = %v, want boom", err)
	}
}

// TestIDsAreCanonical: subject, node objects and containers are canonical graph
// ids (ADR-0586 §1); the subject is the partition key (ADR-0588 §5).
func TestIDsAreCanonical(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		name string
		edit func(*Assertion)
		ok   bool
	}{
		{"canonical", func(*Assertion) {}, true},
		{"subject not canonical", func(a *Assertion) { a.Subject = "policy:p1" }, false},
		{"subject with resolution state", func(a *Assertion) { a.Subject = "unresolved:worker:x" }, false},
		{"node object not canonical", func(a *Assertion) { a.Object = "cap:x" }, false},
		{"literal object is free text", func(a *Assertion) { a.Literal, a.LiteralType, a.Object = true, "string", "any text: at all" }, true},
		{"container not canonical", func(a *Assertion) { a.Container = "app-1" }, false},
		{"container canonical", func(a *Assertion) { a.Container = "application:order-desk" }, true},
	} {
		a := testAssertion("capability:order-capture", "requires", "capability:billing")
		tc.edit(&a)
		_, err := s.Write(context.Background(), a)
		if tc.ok != (err == nil) || (!tc.ok && !errors.Is(err, ErrInvalidInput)) {
			t.Fatalf("%s: Write = %v", tc.name, err)
		}
	}
}

func TestIDAsCanonicalAssertion(t *testing.T) {
	id, err := NewID()
	if err != nil {
		t.Fatal(err)
	}
	gid, err := id.Assertion()
	if err != nil || gid.String() != "assertion:"+id.String() {
		t.Fatalf("Assertion() = %v, %v", gid, err)
	}
	if _, err := (ID{}).Assertion(); err == nil {
		t.Fatal("the zero id is a canonical assertion id")
	}
}
