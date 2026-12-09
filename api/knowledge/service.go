// Package knowledge is the knowledge engine's service: it owns the native store
// and the traversal index, and their lifecycle (AKE10 §2, §3).
//
// It knows nothing of the server it runs in. The owners' graph reaches it as
// [index.Source]s the server passes in, so this package imports neither api nor
// engine nor state (ADR-0147, ADR-0584).
//
// The lifecycle, in order:
//
//   - [Open] opens the native store in its own directory, before anything is served.
//     A store that cannot be opened fails the start, with its path named.
//   - [Service.Start] builds the index on a goroutine of its own, so the run loop is
//     never held for it. Until the first build succeeds, [Service.Ready] is false and
//     the routes answer 503 (ADR-0589 §6). A failed build is reported and retried.
//     Once built, the index rebuilds itself whenever a write asks for it.
//   - [Service.Close] stops the build, waits for it, and closes the store. It is
//     called after the HTTP server has drained, so no request is still reading.
package knowledge

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
)

// Default timings for [Config].
const (
	// DefaultDebounce is how long a write waits for others before the index
	// rebuilds, so a burst of writes costs one rebuild.
	DefaultDebounce = 2 * time.Second
	// DefaultRetry is how long a failed first build waits before it tries again.
	DefaultRetry = 5 * time.Second
	// DefaultPurgeInterval is how often retention purges when any kind has one.
	DefaultPurgeInterval = time.Hour
)

// Config is what the service is opened with.
type Config struct {
	// Dir is the store's own directory, <data-dir>/knowledge.
	Dir string
	// Sources are the owners' graphs the index is built from.
	Sources []index.Source
	// Debounce and Retry default to DefaultDebounce and DefaultRetry when zero.
	Debounce time.Duration
	Retry    time.Duration
	// OnError hears every failed build. It may be nil.
	OnError func(error)
	// OnReady hears the first build finishing. It may be nil.
	OnReady func()
	// Now is the clock the index stamps its builds with; time.Now when nil.
	Now func() time.Time
	// StoreOptions are passed to native.Open.
	StoreOptions []native.Option
	// Erased reports a statement whose value erasure made unreadable (ADR-0587 §7).
	// The index leaves it out, so a rebuild after an erasure drops its edges. An
	// error fails the build, which keeps the current snapshot. Nil erases nothing.
	Erased func(native.Assertion) (bool, error)
	// Retention is how long a retired statement is kept, by the kind of its
	// subject: once superseded or rejected for longer, its content is purged and a
	// tombstone stays (AKE10 PR 13b). A kind not named is kept.
	Retention map[string]time.Duration
	// PurgeInterval defaults to DefaultPurgeInterval. Purges run on it only when
	// Retention names a kind; RequestPurge asks for one at any time.
	PurgeInterval time.Duration
	// OnPurged hears every purge that changed something. It may be nil.
	OnPurged func(PurgeResult)
}

// PurgeResult is what one purge turned into tombstones.
type PurgeResult struct {
	// Retired counts statements retired for longer than their kind's retention.
	Retired int
	// Erased counts statements whose value an erasure made unreadable.
	Erased int
}

// Service is one running knowledge engine.
type Service struct {
	store *native.Store
	index *index.Index
	cfg   Config
	after func(time.Duration) <-chan time.Time

	purges    chan struct{}
	ready     atomic.Bool
	startOnce sync.Once
	cancel    context.CancelFunc
	done      chan struct{}

	closeOnce sync.Once
	closeErr  error
}

// Open opens the native store in cfg.Dir. It builds nothing yet.
func Open(cfg Config) (*Service, error) {
	st, err := native.Open(cfg.Dir, cfg.StoreOptions...)
	if err != nil {
		return nil, fmt.Errorf("knowledge: open the store in %s: %w", cfg.Dir, err)
	}
	if cfg.Debounce <= 0 {
		cfg.Debounce = DefaultDebounce
	}
	if cfg.Retry <= 0 {
		cfg.Retry = DefaultRetry
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.PurgeInterval <= 0 {
		cfg.PurgeInterval = DefaultPurgeInterval
	}
	return &Service{
		store:  st,
		index:  index.New(cfg.Sources, readable(st.ScanAll, cfg.Erased), cfg.Now),
		cfg:    cfg,
		after:  time.After,
		done:   make(chan struct{}),
		purges: make(chan struct{}, 1),
	}, nil
}

// Store is the native assertion store.
func (s *Service) Store() *native.Store { return s.store }

// Index is the traversal index. Pinning it before [Service.Ready] answers
// index.ErrNotBuilt.
func (s *Service) Index() *index.Index { return s.index }

// Ready reports whether the first build has finished.
func (s *Service) Ready() bool { return s.ready.Load() }

// Start builds the index in the background and keeps it rebuilt. Calling it again
// does nothing.
func (s *Service) Start() {
	s.startOnce.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		s.cancel = cancel
		go s.run(ctx)
	})
}

func (s *Service) run(ctx context.Context) {
	defer close(s.done)
	for {
		err := s.index.Rebuild(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return
		}
		s.report(err)
		select {
		case <-ctx.Done():
			return
		case <-s.after(s.cfg.Retry):
		}
	}
	s.ready.Store(true)
	if s.cfg.OnReady != nil {
		s.cfg.OnReady()
	}
	purging := make(chan struct{})
	go func() {
		defer close(purging)
		s.purgeLoop(ctx)
	}()
	s.index.Run(ctx, s.cfg.Debounce, s.report)
	<-purging
}

// RequestPurge asks for a purge, as an erasure does. Requests made while one is
// pending fold into it.
func (s *Service) RequestPurge() {
	select {
	case s.purges <- struct{}{}:
	default:
	}
}

// purgeLoop purges on request, and on the interval when a kind has a retention.
func (s *Service) purgeLoop(ctx context.Context) {
	for {
		var tick <-chan time.Time
		if len(s.cfg.Retention) > 0 {
			tick = s.after(s.cfg.PurgeInterval)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.purges:
		case <-tick:
		}
		res, err := s.Purge(ctx, s.cfg.Now())
		switch {
		case err != nil:
			s.report(err)
		case res != PurgeResult{} && s.cfg.OnPurged != nil:
			s.cfg.OnPurged(res)
		}
	}
}

// Purge turns into tombstones the statements an erasure made unreadable and those
// retired for longer than their kind's retention at now, and asks for an index
// rebuild when it changed anything. Live statements are never purged.
func (s *Service) Purge(ctx context.Context, now time.Time) (PurgeResult, error) {
	var (
		res PurgeResult
		ids []native.ID
	)
	err := s.store.ScanAll(func(a native.Assertion) error {
		if a.Purged() {
			return nil
		}
		if s.cfg.Erased != nil {
			gone, err := s.cfg.Erased(a)
			if err != nil {
				return err
			}
			if gone {
				ids, res.Erased = append(ids, a.ID), res.Erased+1
				return nil
			}
		}
		kind, _, _ := strings.Cut(a.Subject, ":")
		keep, ok := s.cfg.Retention[kind]
		if !ok {
			return nil
		}
		at, retired, err := s.store.RetiredAt(a)
		if retired && now.UnixNano()-at >= int64(keep) {
			ids, res.Retired = append(ids, a.ID), res.Retired+1
		}
		return err
	})
	if err != nil {
		return PurgeResult{}, err
	}
	n, err := s.store.Purge(ctx, ids)
	if n > 0 {
		s.index.RequestRebuild()
	}
	return res, err
}

func (s *Service) report(err error) {
	if s.cfg.OnError != nil {
		s.cfg.OnError(err)
	}
}

// Close stops the background build, waits for it, and closes the store. A build
// in progress is abandoned rather than waited out. Calling it again returns the
// first answer.
func (s *Service) Close() error {
	s.closeOnce.Do(func() {
		s.startOnce.Do(func() { close(s.done) }) // never started: nothing to wait for
		if s.cancel != nil {
			s.cancel()
		}
		<-s.done
		s.closeErr = s.store.Close()
	})
	return s.closeErr
}

// readable is scan without the statements erased reports.
func readable(scan index.Assertions, erased func(native.Assertion) (bool, error)) index.Assertions {
	if erased == nil {
		return scan
	}
	return func(fn func(native.Assertion) error) error {
		return scan(func(a native.Assertion) error {
			gone, err := erased(a)
			if err != nil || gone {
				return err
			}
			return fn(a)
		})
	}
}
