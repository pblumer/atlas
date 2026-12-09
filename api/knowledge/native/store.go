package native

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cockroachdb/pebble"
)

const defaultMaxGroupSize = 256

// Option configures a [Store] opened with [Open].
type Option func(*config)

type config struct {
	blockCacheBytes          int64
	memtableBytes            int64
	maxConcurrentCompactions int
	maxGroupSize             int
	now                      func() int64
	mintID                   func() (ID, error)
}

// WithBlockCacheBytes sets the Pebble block cache size in bytes.
func WithBlockCacheBytes(n int64) Option {
	return func(c *config) {
		if n > 0 {
			c.blockCacheBytes = n
		}
	}
}

// WithMemtableBytes sets the Pebble memtable size in bytes.
func WithMemtableBytes(n int64) Option {
	return func(c *config) {
		if n > 0 {
			c.memtableBytes = n
		}
	}
}

// WithMaxConcurrentCompactions sets Pebble's maximum concurrent compactions.
func WithMaxConcurrentCompactions(n int) Option {
	return func(c *config) {
		if n >= 1 {
			c.maxConcurrentCompactions = n
		}
	}
}

// WithMaxGroupSize bounds how many queued writes coalesce into one Sync commit.
func WithMaxGroupSize(n int) Option {
	return func(c *config) {
		if n >= 1 {
			c.maxGroupSize = n
		}
	}
}

// WithNow overrides the wall clock used when assigning store RecordedAt values.
func WithNow(fn func() int64) Option {
	return func(c *config) {
		if fn != nil {
			c.now = fn
		}
	}
}

// WriteOption configures an assertion write.
type WriteOption func(*writeOpts)

type writeOpts struct {
	supersedeOnDigestChange bool
}

// WithSupersedeOnDigestChange causes a write whose (Source, SourceItem) already
// exists with a different ContentDigest to mint a superseding assertion rather
// than returning ErrConflict.
func WithSupersedeOnDigestChange() WriteOption {
	return func(o *writeOpts) { o.supersedeOnDigestChange = true }
}

// WriteResult describes the outcome of writing an assertion.
type WriteResult struct {
	Assertion Assertion
	Created   bool
}

// VerificationWrite records a human or BPMN-task verification decision.
type VerificationWrite struct {
	AssertionID        ID
	Verdict            Verification
	By                 string
	ProcessInstanceKey string
	JobKey             string
	Reason             string
}

// VerificationResult describes the outcome of recording a verification.
type VerificationResult struct {
	Record  VerificationRecord
	Created bool
}

type openDBFunc func(dir string, opts *pebble.Options) (pebbleDB, *pebble.Cache, error)

// Store is the dedicated Pebble-backed native-assertion store (ADR-0588 §1–§2).
type Store struct {
	db             pebbleDB
	cache          *pebble.Cache
	writer         *groupWriter
	now            func() int64
	mintID         func() (ID, error)
	maxGroupSize   int
	lastRecordedAt atomic.Int64

	closeOnce sync.Once
	closeErr  error
}

// Open opens or creates a native-assertion Store in dir.
func Open(dir string, opts ...Option) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return openWithOpener(dir, openRealPebble, opts...)
}

func openWithOpener(dir string, opener openDBFunc, opts ...Option) (*Store, error) {
	cfg := config{
		maxConcurrentCompactions: max(2, runtime.NumCPU()/2),
		maxGroupSize:             defaultMaxGroupSize,
		now:                      func() int64 { return time.Now().UnixNano() },
		mintID:                   NewID,
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	popts := &pebble.Options{}
	var cache *pebble.Cache
	if cfg.blockCacheBytes > 0 {
		cache = pebble.NewCache(cfg.blockCacheBytes)
		popts.Cache = cache
	}
	if cfg.memtableBytes > 0 {
		popts.MemTableSize = uint64(cfg.memtableBytes)
	}
	n := cfg.maxConcurrentCompactions
	popts.MaxConcurrentCompactions = func() int { return n }

	db, openedCache, err := opener(dir, popts)
	if openedCache != nil {
		cache = openedCache
	}
	if cache != nil {
		cache.Unref()
	}
	if err != nil {
		return nil, err
	}

	s := &Store{
		db:           db,
		cache:        cache,
		now:          cfg.now,
		mintID:       cfg.mintID,
		maxGroupSize: cfg.maxGroupSize,
	}
	if err := s.loadLastRecordedAt(); err != nil {
		_ = db.Close()
		return nil, err
	}
	s.writer = newGroupWriter(s, cfg.maxGroupSize*2)
	return s, nil
}

func (s *Store) loadLastRecordedAt() error {
	raw, closer, err := s.db.Get(keyMeta(metaLastRecordedAt))
	if errors.Is(err, pebble.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(raw) != 8 {
		_ = closer.Close()
		return ErrCorrupt
	}
	s.lastRecordedAt.Store(int64(binary.BigEndian.Uint64(raw)))
	return closer.Close()
}

// Close drains pending writes and closes the underlying Pebble store.
func (s *Store) Close() error {
	s.closeOnce.Do(func() {
		if s.writer != nil {
			s.writer.close()
		}
		s.closeErr = s.db.Close()
	})
	return s.closeErr
}

// Write durably appends a single assertion through the group-commit writer.
func (s *Store) Write(ctx context.Context, a Assertion, opts ...WriteOption) (WriteResult, error) {
	res, err := s.AppendBatch(ctx, []Assertion{a}, opts...)
	if err != nil {
		return WriteResult{}, err
	}
	return res[0], nil
}

// AppendBatch durably appends all assertions in batch within one Sync commit.
func (s *Store) AppendBatch(ctx context.Context, batch []Assertion, opts ...WriteOption) ([]WriteResult, error) {
	if len(batch) == 0 {
		return nil, nil
	}
	var o writeOpts
	for _, opt := range opts {
		opt(&o)
	}
	reply, err := s.writer.submit(ctx, writeRequest{
		kind:       opAssertions,
		assertions: batch,
		supersede:  o.supersedeOnDigestChange,
		reply:      make(chan writeReply, 1),
	})
	if err != nil {
		return nil, err
	}
	return reply.assertions, nil
}

// RecordVerification durably records a verification decision and updates the
// target assertion's verification status, idempotently by JobKey when set.
func (s *Store) RecordVerification(ctx context.Context, w VerificationWrite) (VerificationResult, error) {
	reply, err := s.writer.submit(ctx, writeRequest{
		kind:  opVerification,
		verif: w,
		reply: make(chan writeReply, 1),
	})
	if err != nil {
		return VerificationResult{}, err
	}
	return reply.verif, nil
}

// Get retrieves an assertion by its UUIDv7 ID.
func (s *Store) Get(id ID) (Assertion, bool, error) {
	raw, closer, err := s.db.Get(keyRecord(id))
	if errors.Is(err, pebble.ErrNotFound) {
		return Assertion{}, false, nil
	}
	if err != nil {
		return Assertion{}, false, err
	}
	a, decErr := decodeAssertion(raw)
	if closeErr := closer.Close(); decErr == nil && closeErr != nil {
		return Assertion{}, false, closeErr
	}
	if decErr != nil {
		return Assertion{}, false, decErr
	}
	return a, true, nil
}

// BySubject returns the IDs of all assertions with the given subject.
func (s *Store) BySubject(subject string) ([]ID, error) {
	return s.scanIDs(prefixSubject(subject))
}

// ByPredicateObject returns the IDs of all non-literal assertions matching (pred, obj).
func (s *Store) ByPredicateObject(pred, obj string) ([]ID, error) {
	return s.scanIDs(prefixPredicateObject(pred, obj))
}

func (s *Store) scanIDs(prefix []byte) ([]ID, error) {
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: prefixUpperBound(prefix),
	})
	if err != nil {
		return nil, err
	}
	var ids []ID
	for it.First(); it.Valid(); it.Next() {
		ids = append(ids, extractTrailingID(it.Key()))
	}
	if err := finishIter(it); err != nil {
		return nil, err
	}
	return ids, nil
}

// Successor returns the superseding assertion ID for id if one exists.
func (s *Store) Successor(id ID) (ID, bool, error) {
	raw, closer, err := s.db.Get(keySuperseded(id))
	if errors.Is(err, pebble.ErrNotFound) {
		return ID{}, false, nil
	}
	if err != nil {
		return ID{}, false, err
	}
	var succ ID
	if len(raw) != 16 {
		_ = closer.Close()
		return ID{}, false, ErrCorrupt
	}
	copy(succ[:], raw)
	if err := closer.Close(); err != nil {
		return ID{}, false, err
	}
	return succ, true, nil
}

// AsOf returns the newest non-superseded assertion on (subject, pred) whose
// half-open valid-time interval [ValidFrom, ValidTo) contains validAt.
func (s *Store) AsOf(subject, pred string, validAt int64) (Assertion, bool, error) {
	prefix := prefixValid(subject, pred)
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: prefixUpperBound(prefix),
	})
	if err != nil {
		return Assertion{}, false, err
	}
	for it.Last(); it.Valid(); it.Prev() {
		from, to, err := decodeValidInterval(it.Value())
		if err != nil {
			_ = it.Close()
			return Assertion{}, false, err
		}
		if validAt < from || validAt >= to {
			continue
		}
		id := extractTrailingID(it.Key())
		_, superseded, err := s.Successor(id)
		if err != nil {
			_ = it.Close()
			return Assertion{}, false, err
		}
		if superseded {
			continue
		}
		if err := finishIter(it); err != nil {
			return Assertion{}, false, err
		}
		return s.Get(id)
	}
	if err := finishIter(it); err != nil {
		return Assertion{}, false, err
	}
	return Assertion{}, false, nil
}

// Chain walks Supersedes pointers backward from id to the original assertion.
func (s *Store) Chain(id ID) ([]ID, error) {
	seen := make(map[ID]struct{})
	var out []ID
	for !id.IsZero() {
		if _, dup := seen[id]; dup {
			return out, ErrCorrupt
		}
		seen[id] = struct{}{}
		a, ok, err := s.Get(id)
		if err != nil {
			return out, err
		}
		if !ok {
			return out, ErrCorrupt
		}
		out = append(out, id)
		id = a.Supersedes
	}
	return out, nil
}

// Verifications returns the chronological verification history for assertionID.
func (s *Store) Verifications(assertionID ID) ([]VerificationRecord, error) {
	prefix := prefixVerifications(assertionID)
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: prefixUpperBound(prefix),
	})
	if err != nil {
		return nil, err
	}
	var out []VerificationRecord
	for it.First(); it.Valid(); it.Next() {
		rec, err := decodeVerification(it.Value())
		if err != nil {
			_ = it.Close()
			return nil, err
		}
		out = append(out, rec)
	}
	if err := finishIter(it); err != nil {
		return nil, err
	}
	return out, nil
}

// ScanAll invokes fn for every stored assertion in ID order.
func (s *Store) ScanAll(fn func(Assertion) error) error {
	prefix := prefixAllRecords()
	it, err := s.db.NewIter(&pebble.IterOptions{
		LowerBound: prefix,
		UpperBound: prefixUpperBound(prefix),
	})
	if err != nil {
		return err
	}
	for it.First(); it.Valid(); it.Next() {
		a, err := decodeAssertion(it.Value())
		if err != nil {
			_ = it.Close()
			return err
		}
		if err := fn(a); err != nil {
			_ = it.Close()
			return err
		}
	}
	return finishIter(it)
}

// DiskBytes reports Pebble's current on-disk byte usage.
func (s *Store) DiskBytes() uint64 {
	return s.db.Metrics().DiskSpaceUsage()
}

// Checkpoint writes a consistent copy of the store into dir, which must not exist
// yet. The copy holds every acknowledged write, because a write is acknowledged
// only after its commit synced the log, and the checkpoint flushes that log into
// the copy. It is how a whole-instance snapshot carries the store (ADR-0282): a
// plain file walk of an open Pebble directory can catch a compaction halfway.
func (s *Store) Checkpoint(dir string) error {
	return s.db.Checkpoint(dir)
}

// LastRecordedAt returns the highest store-assigned RecordedAt timestamp.
func (s *Store) LastRecordedAt() int64 {
	return s.lastRecordedAt.Load()
}

func finishIter(it pebbleIter) error {
	if err := it.Error(); err != nil {
		_ = it.Close()
		return err
	}
	return it.Close()
}

func openRealPebble(dir string, opts *pebble.Options) (pebbleDB, *pebble.Cache, error) {
	db, err := pebble.Open(dir, opts)
	if err != nil {
		return nil, opts.Cache, err
	}
	return &realPebbleDB{db: db}, opts.Cache, nil
}

type realPebbleDB struct{ db *pebble.DB }

func (r *realPebbleDB) Get(key []byte) ([]byte, io.Closer, error) { return r.db.Get(key) }
func (r *realPebbleDB) NewBatch() pebbleBatch                     { return r.db.NewBatch() }
func (r *realPebbleDB) NewIter(o *pebble.IterOptions) (pebbleIter, error) {
	return r.db.NewIter(o)
}
func (r *realPebbleDB) Metrics() *pebble.Metrics { return r.db.Metrics() }
func (r *realPebbleDB) Checkpoint(dir string) error {
	return r.db.Checkpoint(dir, pebble.WithFlushedWAL())
}
func (r *realPebbleDB) Compact(start, end []byte, parallelize bool) error {
	return r.db.Compact(start, end, parallelize)
}
func (r *realPebbleDB) Close() error { return r.db.Close() }

// SourceItem returns the id of the statement written for item of source, when one
// was: an import that meets its item again writes nothing (duplicate ingestion).
func (s *Store) SourceItem(source, item string) (ID, bool, error) {
	raw, closer, err := s.db.Get(keySourceItem(source, item))
	if errors.Is(err, pebble.ErrNotFound) {
		return ID{}, false, nil
	}
	if err != nil {
		return ID{}, false, err
	}
	defer func() { _ = closer.Close() }()
	_, id, err := decodeIdempotencyValue(raw)
	if err != nil {
		return ID{}, false, err
	}
	return id, true, nil
}
