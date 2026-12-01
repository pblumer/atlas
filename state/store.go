// Package state is Atlas's materialized state store: the queryable fold of
// the event log (ADR-0001), backed by Pebble (ADR-0003).
//
// State is never the source of truth — the WAL is. Durability therefore belongs
// to the WAL's fsync (ADR-0005), so state transactions commit without their own
// fsync (NoSync): after a crash the store may trail the log, and recovery
// replays events from [Store.LastAppliedPosition] forward to catch up. Because
// each transaction commits its mutations and the advanced position atomically,
// state and position can never disagree.
//
// Keys are organized into column-family indexes (see keys.go) so the engine's
// access patterns — "elements of this instance", "open jobs of this type",
// "timers due by now" — are prefix or range scans rather than full scans.
//
// A Store is owned by a single partition goroutine (invariant I3); it holds no
// locks of its own.
package state

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/cockroachdb/pebble"
	"github.com/pblumer/atlas/model"
)

// metaLastApplied keys the highest log position folded into the store.
const metaLastApplied = "last_applied_position"

// Store wraps a Pebble database. It embeds [queries], so every read the store
// serves is the same code a [ReadView] serves — see that type's comment for why
// there are two ways in.
type Store struct {
	queries

	db *pebble.DB
	// tuning is what Open was asked for, kept so it can be reported and tested.
	tuning Tuning
	// freeBatch caches one indexed batch for reuse across transactions. The
	// store is single-writer (invariant I3), so at most one transaction is live
	// at a time and a single cached batch suffices — this keeps NewTransaction
	// from allocating a Pebble batch every batch cycle (invariant I1).
	freeBatch *pebble.Batch
}

// Open opens (creating if needed) the state store rooted at dir.
//
// Options tune the storage engine; see [Tuning] for what each one is for and why
// Pebble's own default is wrong once a store holds millions of keys. With none, the
// store gets [defaultTuning].
func Open(dir string, opts ...Option) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	tuning := defaultTuning()
	for _, opt := range opts {
		opt(&tuning)
	}
	popts, cache := tuning.pebbleOptions()
	db, err := pebble.Open(dir, popts)
	if cache != nil {
		// Pebble took its own reference during the open, so this one is done — the DB
		// keeps the cache alive, and closing the store releases it. Dropping it on the
		// error path too is what keeps a failed open from leaking the whole cache.
		cache.Unref()
	}
	if err != nil {
		return nil, err
	}
	s := &Store{queries: queries{r: db}, db: db, tuning: tuning}
	// The runtime aggregate counters (ADR-0080) are derived state added after the
	// fact. A live store persists across restarts and replays only the tail, so the
	// counters would read zero for instances that already exist. Seed them once from
	// the current state; thereafter applyToState maintains them and replay rebuilds
	// the tail.
	if err := s.backfillRuntimeCountersIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill runtime counters: %w", err)
	}
	// The finished-count and last-activity summary counters (ADR-0083) are a later
	// addition, so a store that already ran the ADR-0080 backfill still needs them
	// seeded once from the current active instances and history.
	if err := s.backfillSummaryCountersIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill summary counters: %w", err)
	}
	// The engine-wide open-job / pending-timer / subscription counters (ADR-0142) are a
	// later addition again, and a store that already holds open work must not report
	// zero for it and then drift negative as that work finishes.
	if err := s.backfillRuntimeTotalsIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill runtime totals: %w", err)
	}
	// The buffered-message counter (ADR-0370) arrived after the buffer it counts, so a
	// store that already holds waiting messages is counted once.
	if err := s.backfillBufferedMessagesIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill buffered messages: %w", err)
	}
	// The per-element termination counters (ADR-0249) are the latest addition, and an
	// uncounted cancellation does not read as unknown on the overlay — it reads as a
	// completion. The lifecycle trail has recorded them all along, so they are
	// reconstructed once from it.
	if err := s.backfillElementTerminationsIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill element terminations: %w", err)
	}
	// The per-flow traversal counters (ADR-0496) arrive on stores
	// that already hold years of element counts; left at zero, every arrow of a busy
	// process would read "never reached". The trail recorded the flows, so they are
	// reconstructed once from it.
	if err := s.backfillFlowTakenIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill flow counters: %w", err)
	}
	// The reverse call-activity link index is a later addition still. Children that
	// already exist recorded their parent on their own record but never wrote the
	// index, and without it a cancel of their caller would leave them running — so
	// it is seeded once from those records.
	if err := s.backfillChildIndexIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill child index: %w", err)
	}
	// The by-definition instance indexes are later still. Unlike a counter, a missing
	// index does not read low — it reads *empty*, so a store upgraded into this
	// version would answer "this version's instances" with nothing until it was
	// seeded once from the instances and history it already holds.
	if err := s.backfillInstanceDefIndexIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill instance-by-definition index: %w", err)
	}
	// The which-instances-are-on-this-element index is the newest of them, and reads
	// empty rather than low for the same reason: an operator filtering by a task on an
	// upgraded store would be told nothing is waiting there. The live tokens already
	// record the element they sit on, so it is seeded once from them.
	if err := s.backfillElementTokenIndexIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill element-token index: %w", err)
	}
	// The scope-trigger index (#1494) is later again. A missing entry would leave an
	// armed event-subprocess trigger un-disarmed when its scope completes — not
	// merely unlisted — so it is seeded once from the live triggers before the
	// processor reads it.
	if err := s.backfillScopeTriggerIndexIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: backfill scope-trigger index: %w", err)
	}
	// A hold is keyed by its position since ADR-draft-entitlement-per-position. A
	// store written before keys it by product, and a key the reads no longer form
	// is a hold nobody can find or end — so each is rewritten once, from the value
	// it carries, before the processor reads one.
	if err := s.migrateEntitlementPositionsIfNeeded(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: key entitlements by position: %w", err)
	}
	// MI history was introduced after the existing replay trail. Only a
	// provably empty store may advertise the v1 projection as complete;
	// an upgraded store retains an absent marker until audited migration.
	if err := s.initializeMIHistoryIndexReadiness(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("state: MI history index readiness: %w", err)
	}
	return s, nil
}

// DiskSpaceUsage is the store's own account of the bytes it holds on disk: tables, its
// log, manifest and the output of compactions in progress. It is kept in memory by the
// store, so reading it touches no file and needs nothing from the run loop. Tables a
// recovery checkpoint still links after the store compacted them away are not in it —
// they belong to the checkpoint now (ADR-0131).
func (s *Store) DiskSpaceUsage() uint64 { return s.db.Metrics().DiskSpaceUsage() }

// Close flushes and closes the store.
func (s *Store) Close() error {
	if s.freeBatch != nil {
		s.freeBatch.Close()
		s.freeBatch = nil
	}
	return s.db.Close()
}

// NewTransaction starts a transaction. Reads through it see its own pending
// writes (it is an indexed batch). Mutations become visible only on Commit. The
// underlying batch is drawn from the store's cache when available, so steady-
// state processing does not allocate one (invariant I1).
func (s *Store) NewTransaction() *Tx {
	b := s.freeBatch
	if b != nil {
		s.freeBatch = nil
		b.Reset()
	} else {
		b = s.db.NewIndexedBatch()
	}
	return &Tx{b: b, store: s}
}

// recycle returns a finished batch to the cache for reuse, or closes it if one
// is already cached.
func (s *Store) recycle(b *pebble.Batch) error {
	if s.freeBatch == nil {
		s.freeBatch = b
		return nil
	}
	return b.Close()
}

// LastAppliedPosition returns the highest log position folded into committed
// state, or 0 if none has been applied yet (genesis).
func (q queries) LastAppliedPosition() (uint64, error) {
	raw, ok, err := getCopy(q.r, keyMeta(metaLastApplied))
	if err != nil || !ok {
		return 0, err
	}
	if len(raw) != 8 {
		return 0, fmt.Errorf("state: corrupt last-applied position (%d bytes)", len(raw))
	}
	return binary.BigEndian.Uint64(raw), nil
}

// ElementInstancesOfProcess calls fn with the key of every element instance
// belonging to the given process instance, via the elByProc index.
func (q queries) ElementInstancesOfProcess(procKey uint64, fn func(elKey uint64) error) error {
	return q.scanPrefix(elByProcPrefix(procKey), func(k, _ []byte) error {
		return fn(trailingKey(k))
	})
}

// ActivatableJobs calls fn with the key of every open job of the given type,
// via the jobActivatable index — the worker-polling access pattern.
//
// A non-nil error from fn ends the scan and comes back from here, which is how a
// caller that wants a *page* pays for a page: the index is ordered, so stopping at
// the nth entry visits n entries whatever the backlog behind it. Returning nil once
// full and discarding the rest reads the whole slice instead, and that is what made
// a worker's heartbeat cost grow with the backlog it was there to drain
// (ADR-0270). Callers that stop deliberately use a sentinel and
// unwrap it; anything else is a real failure.
func (q queries) ActivatableJobs(jobType int32, fn func(jobKey uint64) error) error {
	return q.scanPrefix(jobActivatablePrefix(jobType), func(k, _ []byte) error {
		return fn(trailingKey(k))
	})
}

// ActivatableJobsDesc calls fn with the key of every open job of the given type in
// DESCENDING key order (newest first), starting just below `before` — before == 0
// starts from the newest key. It backs the task inbox's newest-first, cursor-paged
// listing (GET /tasks?before=): a flood parks its oldest tasks at the low keys, so
// paging from the newest downward surfaces the tasks an operator most likely wants
// first while still bounding the scan. Worker polling keeps using ActivatableJobs
// (oldest-first, FIFO) — this is a read-side ordering only.
func (q queries) ActivatableJobsDesc(jobType int32, before uint64, fn func(jobKey uint64) error) error {
	lo := jobActivatablePrefix(jobType)
	hi := prefixEnd(lo)
	if before != 0 {
		// UpperBound is exclusive, so this starts at the highest key strictly below
		// `before` — the natural cursor for "the next older page".
		hi = keyJobActivatable(jobType, before)
	}
	return q.scanRangeDesc(lo, hi, func(k, _ []byte) error {
		return fn(trailingKey(k))
	})
}

// JobOfElement returns the key of the job held by the given element instance, or
// ok=false if it holds none. It is the read-side counterpart of Tx.JobOfElement,
// used to resolve one instance's open jobs through the element→job reverse index
// rather than scanning the global activatable index.
func (q queries) JobOfElement(elKey uint64) (uint64, bool, error) {
	raw, ok, err := getCopy(q.r, keyJobByElement(elKey))
	if err != nil || !ok {
		return 0, false, err
	}
	return binary.BigEndian.Uint64(raw), true, nil
}

// JobActivatable reports whether one job is on the jobActivatable index — whether a
// worker's pull would be handed it now. It asks the index itself rather than
// restating the rule [Tx.PutJob] applies to it (retries left, no backoff, no lease),
// so a caller that reached the job some other way, such as through the element→job
// reverse index, reads exactly what a scan of the index would have found.
func (q queries) JobActivatable(jobType int32, jobKey uint64) (bool, error) {
	_, ok, err := getCopy(q.r, keyJobActivatable(jobType, jobKey))
	return ok, err
}

// AllActivatableJobs calls fn with the key of every open job of ANY type, via the
// same jobActivatable index — the whole column family rather than one job type's
// slice, so it costs the server's whole job population. No request path uses it:
// listing the jobs one instance is parked on goes through that instance's element
// index and [queries.JobOfElement] instead, and worker polling uses the type-scoped
// ActivatableJobs.
func (q queries) AllActivatableJobs(fn func(jobKey uint64) error) error {
	return q.scanPrefix([]byte{byte(cfJobActivatable)}, func(k, _ []byte) error {
		return fn(trailingKey(k))
	})
}

// DueTimers calls fn for every timer whose due date is at or before now, in due
// order. Because the due date is the index prefix, this is a range scan from the
// start of the timer family up to now — no scheduler structure, no full scan.
func (q queries) DueTimers(now int64, fn func(timerKey uint64, v *model.TimerValue) error) error {
	lo := []byte{byte(cfTimer)}
	hi := prefixEnd(appendOrderedInt64([]byte{byte(cfTimer)}, now))
	return q.scanRange(lo, hi, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTTimer, raw)
		if err != nil {
			return err
		}
		return fn(trailingKey(k), v.(*model.TimerValue))
	})
}

// StartTimers calls fn for every armed start timer — one whose owning process
// instance key is zero, so it instantiates a definition on fire rather than
// continuing a waiting element (ADR-0051). It is a full scan of the timer family,
// used only when a definition is (re)deployed (off the hot path), so arming can be
// idempotent and can supersede a prior version's schedule.
func (q queries) StartTimers(fn func(timerKey uint64, v *model.TimerValue) error) error {
	return q.scanPrefix([]byte{byte(cfTimer)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTTimer, raw)
		if err != nil {
			return err
		}
		tv := v.(*model.TimerValue)
		if tv.ProcessInstanceKey != 0 {
			return nil // an instance-owned timer (catch/boundary), not a start timer
		}
		return fn(trailingKey(k), tv)
	})
}

// GetJob returns the committed job for key, reporting whether it was present.
// Unlike Tx.GetJob it reads outside a transaction, for queries such as a worker
// runner pulling activatable jobs.
func (q queries) GetJob(key uint64) (*model.JobValue, bool, error) {
	raw, ok, err := getCopy(q.r, keyJob(key))
	if err != nil || !ok {
		return nil, ok, err
	}
	v, err := model.DecodeValue(model.VTJob, raw)
	if err != nil {
		return nil, false, err
	}
	return v.(*model.JobValue), true, nil
}

// GetIncident returns the committed incident on an element instance, or nil if
// there is none. It reads outside a transaction, for the resolve endpoint's
// existence check (ADR-0061).
func (q queries) GetIncident(elKey uint64) (*model.IncidentValue, error) {
	raw, ok, err := getCopy(q.r, keyIncident(elKey))
	if err != nil || !ok {
		return nil, err
	}
	v, err := model.DecodeValue(model.VTIncident, raw)
	if err != nil {
		return nil, err
	}
	return v.(*model.IncidentValue), nil
}

// GetElementInstance returns the committed element instance for key, reporting
// whether it was present. Like GetJob it reads outside a transaction, for
// consumers such as the in-process DMN worker resolving the decision an
// activatable business-rule job belongs to.
func (q queries) GetElementInstance(key uint64) (*model.ElementInstanceValue, bool, error) {
	return decodeElementInstance(getCopy(q.r, keyElementInstance(key)))
}

// decodeElementInstance turns a raw get into an element instance. It is shared by
// the live store and a [ReadView], so the two cannot decode the same bytes
// differently.
func decodeElementInstance(raw []byte, ok bool, err error) (*model.ElementInstanceValue, bool, error) {
	if err != nil || !ok {
		return nil, ok, err
	}
	v, err := model.DecodeValue(model.VTElementInstance, raw)
	if err != nil {
		return nil, false, err
	}
	return v.(*model.ElementInstanceValue), true, nil
}

// ActiveProcessInstanceCount returns how many process instances are live.
func (q queries) ActiveProcessInstanceCount() (int, error) {
	return q.countPrefix([]byte{byte(cfProcessInstance)})
}

// IncidentCount returns how many unresolved incidents exist — how many tokens are
// parked waiting for an operator (ADR-0061). Counted from state by walking the
// incident family's keys, not from a maintained counter: an incident leaves state
// two ways, resolved by an operator *and* dropped with the element instance it sits
// on (an instance cancel or an interrupting boundary event, which announce no
// resolution), so a maintained number would drift while a scan cannot. The family
// holds one key per stuck token, which is the population an operator is expected to
// keep near zero.
func (q queries) IncidentCount() (int, error) {
	return q.countPrefix([]byte{byte(cfIncident)})
}

// DefInstanceCount returns how many instances of one definition are live, read
// from the maintained per-definition counter in O(1) rather than scanning every
// instance (ADR-0080).
func (q queries) DefInstanceCount(procDefKey uint64) (int, error) {
	raw, ok, err := getCopy(q.r, keyDefInstanceCount(procDefKey))
	if err != nil || !ok {
		return 0, err
	}
	return int(decodeCounter(raw)), nil
}

// TotalActiveInstances is how many process instances are live across every definition,
// summed from the maintained per-definition counters (ADR-0080) rather than by walking
// the instance records.
//
// The distinction is the whole point: the authoritative
// [Store.ActiveProcessInstanceCount] scans the runtime set, so it costs more the busier
// the engine is — fine for a request, wrong for something a Prometheus scrape takes every
// fifteen seconds. This sum reads one key per **deployed definition**, a number that
// changes only when someone deploys (ADR-0142).
//
// One honest qualification, measured rather than assumed (BenchmarkTotalActiveInstances):
// these are *merge* counters, so a read also folds in whatever operands Pebble has not
// compacted yet — right after a burst of starts the sum costs O(recent writes), not
// O(definitions). A flush collapses them, after which the sum is flat regardless of how
// many instances are running: 2,000 instances read as fast as 100. Flushes happen on
// their own, and the ADR-0131 checkpoint cadence forces one every few minutes, so the
// backlog is bounded in a running engine. Even un-compacted it stays cheaper than the
// scan it replaces.
func (q queries) TotalActiveInstances() (int64, error) {
	return q.sumCounters([]byte{byte(cfDefInstanceCount)})
}

// TotalLiveTokens is how many element instances hold live tokens across every definition,
// summed from the maintained per-definition-element counters (ADR-0080). Bounded by the
// number of deployed *elements* — design-time size, not runtime population — for the same
// reason as [Store.TotalActiveInstances].
func (q queries) TotalLiveTokens() (int64, error) {
	return q.sumCounters([]byte{byte(cfElementTokenCount)})
}

// sumCounters adds up every merge counter in a family. A counter whose value is too short
// to decode reads as zero rather than failing the whole sum: one unreadable key should
// cost a slightly low gauge, not a broken scrape.
func (q queries) sumCounters(prefix []byte) (int64, error) {
	var total int64
	err := q.scanPrefix(prefix, func(_, raw []byte) error {
		total += decodeCounter(raw)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// DefCompletedCount returns how many instances of one definition have finished
// (completed or terminated), from the maintained counter in O(1) rather than scanning
// the history (ADR-0083).
func (q queries) DefCompletedCount(procDefKey uint64) (int, error) {
	raw, ok, err := getCopy(q.r, keyDefCompletedCount(procDefKey))
	if err != nil || !ok {
		return 0, err
	}
	return int(decodeCounter(raw)), nil
}

// DefLastActivity returns the unix-nano timestamp of a definition's most recent
// instance lifecycle event (0 if it has had none), read in O(1) (ADR-0083).
func (q queries) DefLastActivity(procDefKey uint64) (int64, error) {
	raw, ok, err := getCopy(q.r, keyDefLastActivity(procDefKey))
	if err != nil || !ok {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(raw)), nil
}

// ElementLiveTokens calls fn with each of a definition's elements that currently
// holds live tokens and how many — one prefix scan over the per-element token
// counters, so it is O(elements), not O(instances) (ADR-0080).
func (q queries) ElementLiveTokens(procDefKey uint64, fn func(elementId int32, count int64) error) error {
	return q.scanPrefix(runtimeCountPrefix(cfElementTokenCount, procDefKey), func(k, raw []byte) error {
		return fn(elementIdFromCountKey(k), decodeCounter(raw))
	})
}

// ElementVisitTotals calls fn with each of a definition's elements and its
// cumulative visit count — the aggregate heatmap, read in O(elements) from the
// maintained per-element visit counter instead of summing every instance's visit
// history (ADR-0080, aggregating ADR-0022).
func (q queries) ElementVisitTotals(procDefKey uint64, fn func(elementId int32, count int64) error) error {
	return q.scanPrefix(runtimeCountPrefix(cfElementVisitAgg, procDefKey), func(k, raw []byte) error {
		return fn(elementIdFromCountKey(k), decodeCounter(raw))
	})
}

// ElementTerminationTotals calls fn with each of a definition's elements and how many
// tokens left it cancelled rather than completed — the counterpart of
// ElementVisitTotals, read the same way in O(elements) from a maintained counter
// (ADR-0080, ADR-0249). An element nothing was ever cancelled
// on is absent, so a caller that folds this over the visit totals leaves it at zero.
func (q queries) ElementTerminationTotals(procDefKey uint64, fn func(elementId int32, count int64) error) error {
	return q.scanPrefix(runtimeCountPrefix(cfElementTerminationAgg, procDefKey), func(k, raw []byte) error {
		return fn(elementIdFromCountKey(k), decodeCounter(raw))
	})
}

// FlowTakenTotals calls fn with each of a definition's sequence flows that a token has
// arrived over, and how many times — the arrows' half of the retained heatmap, read in
// O(flows) from a maintained counter like ElementVisitTotals
// (ADR-0496). A flow no token ever took is absent; the caller walks
// the compiled process when it needs the zeroes.
func (q queries) FlowTakenTotals(procDefKey uint64, fn func(flowId int32, count int64) error) error {
	return q.scanPrefix(runtimeCountPrefix(cfFlowTakenAgg, procDefKey), func(k, raw []byte) error {
		return fn(elementIdFromCountKey(k), decodeCounter(raw))
	})
}

// metaRuntimeCountersV1 marks that the ADR-0080 runtime counters have been seeded
// from pre-existing state. Its presence makes the backfill a one-time migration.
const metaRuntimeCountersV1 = "runtime_counters_v1"

// backfillRuntimeCountersIfNeeded seeds the runtime aggregate counters from the
// current state the first time a store gains them, then records that it has done
// so. It scans the process-instance, element-instance, and element-visit families
// once, accumulating per-definition and per-(definition, element) totals in memory,
// and writes them plus the marker in a single atomic, synced batch — so a crash
// mid-migration leaves nothing and the next open re-runs cleanly (no double count).
func (s *Store) backfillRuntimeCountersIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaRuntimeCountersV1)); err != nil || ok {
		return err
	}

	type defElem struct {
		def uint64
		el  int32
	}
	defCounts := map[uint64]int64{}
	tokenCounts := map[defElem]int64{}
	visitCounts := map[defElem]int64{}

	if err := s.scanPrefix([]byte{byte(cfProcessInstance)}, func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		defCounts[v.(*model.ProcessInstanceValue).ProcessDefKey]++
		return nil
	}); err != nil {
		return err
	}
	if err := s.scanPrefix([]byte{byte(cfElementInstance)}, func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTElementInstance, raw)
		if err != nil {
			return err
		}
		ei := v.(*model.ElementInstanceValue)
		tokenCounts[defElem{ei.ProcessDefKey, ei.ElementId}]++
		return nil
	}); err != nil {
		return err
	}
	if err := s.scanPrefix([]byte{byte(cfElementVisit)}, func(k, raw []byte) error {
		// elVisit key: [cf][procDefKey:8][piKey:8][elementId:4]; value is the count.
		def := binary.BigEndian.Uint64(k[1:9])
		visitCounts[defElem{def, elementIdFromVisitKey(k)}] += decodeCounter(raw)
		return nil
	}); err != nil {
		return err
	}

	// Collect every counter merge into one list so the writes and their single error
	// check are shared across the three families.
	type counterMerge struct {
		key   []byte
		delta int64
	}
	merges := make([]counterMerge, 0, len(defCounts)+len(tokenCounts)+len(visitCounts))
	for def, n := range defCounts {
		merges = append(merges, counterMerge{keyDefInstanceCount(def), n})
	}
	for de, n := range tokenCounts {
		merges = append(merges, counterMerge{keyElementTokenCount(de.def, de.el), n})
	}
	for de, n := range visitCounts {
		merges = append(merges, counterMerge{keyElementVisitAgg(de.def, de.el), n})
	}

	b := s.db.NewBatch()
	defer b.Close()
	for _, m := range merges {
		if err := b.Merge(m.key, encodeCounter(m.delta), nil); err != nil {
			return err
		}
	}
	if err := b.Set(keyMeta(metaRuntimeCountersV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// metaEntitlementPositionsV1 marks that every hold is keyed by its position
// (ADR-draft-entitlement-per-position).
const metaEntitlementPositionsV1 = "entitlement_positions_v1"

// migrateEntitlementPositionsIfNeeded rewrites every hold written under the
// product key — (principal, item) — to its position key, computed from the value
// it carries, then records that it has done so. Old and new are written in one
// atomic, synced batch, so a crash mid-migration leaves the store as it was and
// the next open re-runs it.
//
// It cannot merge or split anything: under the product key a principal held an
// item at most once, so each old key becomes exactly one new key. What it cannot
// do is bring back a position the product key overwrote — the second grant of the
// same item replaced the first, and the first is in the log, not in state. The
// record says so, and says what an operator does about it.
func (s *Store) migrateEntitlementPositionsIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaEntitlementPositionsV1)); err != nil || ok {
		return err
	}
	type move struct{ from, to, raw []byte }
	var moves []move
	if err := s.scanPrefix([]byte{byte(cfEntitlement)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTEntitlement, raw)
		if err != nil {
			return err
		}
		e := v.(*model.EntitlementValue)
		to := keyEntitlement(e.Principal, e.ItemID, e.OrderID, e.VariantID)
		if !bytes.Equal(k, to) {
			moves = append(moves, move{
				from: append([]byte(nil), k...), to: to, raw: append([]byte(nil), raw...),
			})
		}
		return nil
	}); err != nil {
		return err
	}
	b := s.db.NewBatch()
	defer b.Close()
	for _, m := range moves {
		if err := b.Delete(m.from, nil); err != nil {
			return err
		}
		if err := b.Set(m.to, m.raw, nil); err != nil {
			return err
		}
	}
	if err := b.Set(keyMeta(metaEntitlementPositionsV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// metaElementTerminationsV1 marks that the ADR-0249 termination counters have been
// reconstructed from the retained lifecycle trail. Separate from the ADR-0080 marker so
// a store that already ran that one still reconstructs these.
const metaElementTerminationsV1 = "element_terminations_v1"

// backfillElementTerminationsIfNeeded reconstructs the per-element termination counters
// from the lifecycle trail (ADR-0136) the first time a store gains them.
//
// It matters more than a missing number usually would. The overlay derives "completed
// here and moved on" as visits − live − terminated, so a cancellation that was never
// counted does not read as unknown — it reads as a completion. On an event-based gateway
// that is most of the history: every decided race leaves one branch completed and one
// cancelled, so without this a long-running definition shows both branches as near-equal
// winners, which is the exact misreading ADR-0249 exists to remove. The trail has
// recorded ReplayTerminated all along, so the facts are there; only the counters are not.
//
// The reconstruction is a *delta*, not a sum: a store that ran the counting build for a
// while before this landed has some of the trail already counted, and topping each
// (definition, instance, element) up to what the trail says is both correct there and
// idempotent — a second run computes zero. An instance whose record is gone (purged
// history, ADR-0146) has no definition to attribute to and is skipped; its counters went
// with it, and its aggregate contribution stays whatever was already counted.
//
// It is the most expensive of the one-time seedings — the trail is the largest retained
// family — but it is paid once per store, at open, in exchange for a heatmap that is
// right about history rather than only about what happens next.
//
// One imprecision, accepted and bounded: a migrated instance (ADR-0162) is attributed to
// the definition it runs under now, so cancellations from before the migration land on
// the target version. Live counting attributes each to the version it happened under;
// only this one-time reconstruction cannot, because the trail does not carry the
// definition the element belonged to.
func (s *Store) backfillElementTerminationsIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaElementTerminationsV1)); err != nil || ok {
		return err
	}

	// Which definition each instance belongs to — live instances and finished ones
	// alike, since the trail outlives the run it describes.
	defOf := map[uint64]uint64{}
	for _, cf := range []columnFamily{cfProcessInstance, cfProcessInstanceHistory} {
		if err := s.scanPrefix([]byte{byte(cf)}, func(k, raw []byte) error {
			v, err := model.DecodeValue(model.VTProcessInstance, raw)
			if err != nil {
				return err
			}
			defOf[trailingKey(k)] = v.(*model.ProcessInstanceValue).ProcessDefKey
			return nil
		}); err != nil {
			return err
		}
	}

	type instElem struct {
		def, pi uint64
		el      int32
	}
	fromTrail := map[instElem]int64{}
	if err := s.AllElementReplay(func(piKey uint64, _ int64, _ uint64, v ElementReplayValue) error {
		if v.Action != ReplayTerminated {
			return nil
		}
		def, ok := defOf[piKey]
		if !ok {
			return nil
		}
		fromTrail[instElem{def, piKey, v.ElementID}]++
		return nil
	}); err != nil {
		return err
	}

	counted := map[instElem]int64{}
	if err := s.scanPrefix([]byte{byte(cfElementTermination)}, func(k, raw []byte) error {
		// elTerm key: [cf][procDefKey:8][piKey:8][elementId:4]; the value is the count.
		def := binary.BigEndian.Uint64(k[1:9])
		pi := binary.BigEndian.Uint64(k[9:17])
		counted[instElem{def, pi, elementIdFromVisitKey(k)}] += decodeCounter(raw)
		return nil
	}); err != nil {
		return err
	}

	b := s.db.NewBatch()
	defer b.Close()
	for ie, n := range fromTrail {
		delta := n - counted[ie]
		if delta <= 0 {
			continue
		}
		if err := b.Merge(keyElementTermination(ie.def, ie.pi, ie.el), encodeCounter(delta), nil); err != nil {
			return err
		}
		if err := b.Merge(keyElementTerminationAgg(ie.def, ie.el), encodeCounter(delta), nil); err != nil {
			return err
		}
	}
	if err := b.Set(keyMeta(metaElementTerminationsV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// metaFlowTakenV1 marks that the per-flow traversal counters
// (ADR-0496) have been reconstructed from the lifecycle trail.
const metaFlowTakenV1 = "flow_taken_v1"

// backfillFlowTakenIfNeeded reconstructs the per-flow traversal counters from the
// lifecycle trail (ADR-0136) the first time a store gains them.
//
// Without it a store upgraded into the counter would draw every arrow of a long-running
// process cold — dashed, "never reached" — between shapes whose visit counts go back
// years. The trail has recorded the flow every activation came over all along
// (SourceFlowID), so the facts are there.
//
// The counting rule is the live one in applyToState: an activation over a flow counts
// for it, except a catch armed by an event-based gateway, which counts only once its
// race is decided in its favour. The trail does not say which activations were armed,
// so that part is read off what is left: a branch still waiting is a live element
// instance carrying its race group (EventGatewayKey) and is skipped; a branch that was
// cancelled is skipped when another activation armed by the same token completed —
// the race's winner. A parallel branch torn down while its sibling finished looks the
// same and goes uncounted too; that imprecision is accepted, once, for history.
//
// Like the termination backfill, an instance whose record is gone (purged, ADR-0146) is
// skipped, and a migrated instance (ADR-0162) is attributed to the definition it runs
// under now. Unlike it, there is no per-instance counter to top up, so the marker alone
// makes it one-time: it is written in the same synced batch as the counts.
func (s *Store) backfillFlowTakenIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaFlowTakenV1)); err != nil || ok {
		return err
	}

	defOf := map[uint64]uint64{}
	for _, cf := range []columnFamily{cfProcessInstance, cfProcessInstanceHistory} {
		if err := s.scanPrefix([]byte{byte(cf)}, func(k, raw []byte) error {
			v, err := model.DecodeValue(model.VTProcessInstance, raw)
			if err != nil {
				return err
			}
			defOf[trailingKey(k)] = v.(*model.ProcessInstanceValue).ProcessDefKey
			return nil
		}); err != nil {
			return err
		}
	}

	type defFlow struct {
		def  uint64
		flow int32
	}
	counts := map[defFlow]int64{}

	// The trail is grouped by instance, so one instance's activations are gathered and
	// judged together when the scan moves past it.
	type arrival struct {
		flow   int32
		parent uint64
		end    byte // 0 while the element instance has not ended
	}
	var (
		current  uint64
		arrivals = map[uint64]*arrival{} // element instance key → its arrival over a flow
		won      = map[uint64]bool{}     // parent token ids that armed a branch which completed
	)
	flush := func() error {
		def, ok := defOf[current]
		if !ok {
			return nil
		}
		for elKey, a := range arrivals {
			switch a.end {
			case 0:
				ei, live, err := s.GetElementInstance(elKey)
				if err != nil {
					return err
				}
				if live && ei.EventGatewayKey != 0 {
					continue // an armed branch whose race is still open
				}
			case ReplayTerminated:
				if a.parent != 0 && won[a.parent] {
					continue // the losing branch of a decided race
				}
			}
			counts[defFlow{def, a.flow}]++
		}
		return nil
	}
	if err := s.AllElementReplay(func(piKey uint64, _ int64, _ uint64, v ElementReplayValue) error {
		if piKey != current {
			if err := flush(); err != nil {
				return err
			}
			current = piKey
			clear(arrivals)
			clear(won)
		}
		switch v.Action {
		case ReplayActivated:
			if v.SourceFlowID >= 0 {
				arrivals[v.ElementInstanceKey] = &arrival{flow: v.SourceFlowID, parent: v.ParentTokenID}
			}
		case ReplayCompleted, ReplayTerminated:
			a := arrivals[v.ElementInstanceKey]
			if a == nil {
				return nil
			}
			a.end = v.Action
			if v.Action == ReplayCompleted && a.parent != 0 {
				won[a.parent] = true
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := flush(); err != nil {
		return err
	}

	b := s.db.NewBatch()
	defer b.Close()
	for df, n := range counts {
		if err := b.Merge(keyFlowTakenAgg(df.def, df.flow), encodeCounter(n), nil); err != nil {
			return err
		}
	}
	if err := b.Set(keyMeta(metaFlowTakenV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// OpenJobs is how many jobs are currently waiting for a worker, engine-wide, read from
// the maintained counter rather than by scanning the job family (ADR-0142).
func (q queries) OpenJobs() (int64, error) { return q.runtimeTotal(rtOpenJobs) }

// PendingTimers is how many timers are currently waiting to fire, engine-wide.
func (q queries) PendingTimers() (int64, error) { return q.runtimeTotal(rtPendingTimers) }

// MessageSubscriptions is how many message subscriptions are currently waiting to
// correlate, engine-wide.
func (q queries) MessageSubscriptions() (int64, error) { return q.runtimeTotal(rtMessageSubscriptions) }

// runtimeTotal reads one engine-wide live-entity counter. An unset counter is zero, not
// an error: a store that has never opened one of these has none open.
func (q queries) runtimeTotal(kind runtimeTotalKind) (int64, error) {
	raw, ok, err := getCopy(q.r, keyRuntimeTotal(kind))
	if err != nil || !ok {
		return 0, err
	}
	return decodeCounter(raw), nil
}

// metaRuntimeTotalsV1 marks that the ADR-0142 engine-wide live-entity counters have
// been seeded from pre-existing state — a one-time migration, separate from the
// ADR-0080 and ADR-0083 markers so a store that already ran those still seeds these.
const metaRuntimeTotalsV1 = "runtime_totals_v1"

// backfillRuntimeTotalsIfNeeded seeds the engine-wide open-job, pending-timer and
// message-subscription counters from current state the first time a store gains them.
// Without it a store that already holds work would report zero for everything already
// open and then drift negative as that work finished — a gauge that is worse than
// absent, because it looks plausible.
//
// It scans each family once and writes the counts plus the marker in a single atomic,
// synced batch, so a crash mid-migration leaves nothing behind and the next open re-runs
// cleanly rather than double-counting (the ADR-0080 backfill's shape).
func (s *Store) backfillRuntimeTotalsIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaRuntimeTotalsV1)); err != nil || ok {
		return err
	}

	counts := map[runtimeTotalKind]int64{}
	for _, fam := range []struct {
		cf   columnFamily
		kind runtimeTotalKind
	}{
		{cfJob, rtOpenJobs},
		{cfTimer, rtPendingTimers},
		{cfMessageSubscription, rtMessageSubscriptions},
	} {
		n, err := s.countPrefix([]byte{byte(fam.cf)})
		if err != nil {
			return err
		}
		counts[fam.kind] = int64(n)
	}

	b := s.db.NewBatch()
	defer b.Close()
	for kind, n := range counts {
		if n == 0 {
			continue // nothing open: leave the counter unset, which already reads as zero
		}
		if err := b.Merge(keyRuntimeTotal(kind), encodeCounter(n), nil); err != nil {
			return err
		}
	}
	if err := b.Set(keyMeta(metaRuntimeTotalsV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// metaBufferedMessagesV1 marks that the buffered-message counter has been seeded from
// the buffer it counts.
const metaBufferedMessagesV1 = "buffered_messages_v1"

// backfillBufferedMessagesIfNeeded seeds the buffered-message counter from the buffer
// the first time a store gains it, in one synced batch with its marker — the shape of
// backfillRuntimeTotalsIfNeeded, for the counter that arrived after it.
func (s *Store) backfillBufferedMessagesIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaBufferedMessagesV1)); err != nil || ok {
		return err
	}
	n, err := s.countPrefix([]byte{byte(cfBufferedMessage)})
	if err != nil {
		return err
	}
	b := s.db.NewBatch()
	defer b.Close()
	if n > 0 {
		if err := b.Merge(keyRuntimeTotal(rtBufferedMessages), encodeCounter(int64(n)), nil); err != nil {
			return err
		}
	}
	if err := b.Set(keyMeta(metaBufferedMessagesV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// metaSummaryCountersV1 marks that the ADR-0083 finished-count and last-activity
// counters have been seeded from pre-existing state — a one-time migration, separate
// from metaRuntimeCountersV1 so a store that already ran the ADR-0080 backfill still
// seeds these.
const metaSummaryCountersV1 = "summary_counters_v1"

// metaChildIndexV1 marks that the reverse call-activity link index has been seeded
// from pre-existing child instances — a one-time migration, with its own marker so a
// store that already ran the earlier backfills still gets this one.
const metaChildIndexV1 = "child_index_v1"

// backfillChildIndexIfNeeded builds the childByParent index for children that were
// created before the index existed.
//
// A child records its own parent, so the information was never lost — only the
// direction the engine reads was missing. Without this seeding, cancelling a caller
// deployed before the upgrade would silently leave its child running, which is worse
// than the slow scan the index replaces. Runs once, at open, over the active family
// only: a finished child has no live link to record.
func (s *Store) backfillChildIndexIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaChildIndexV1)); err != nil || ok {
		return err
	}
	type link struct{ parent, child uint64 }
	var links []link
	if err := s.scanPrefix([]byte{byte(cfProcessInstance)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		if pi := v.(*model.ProcessInstanceValue); pi.ParentElementInstanceKey != 0 {
			links = append(links, link{parent: pi.ParentElementInstanceKey, child: trailingKey(k)})
		}
		return nil
	}); err != nil {
		return err
	}

	b := s.db.NewBatch()
	defer b.Close()
	for _, l := range links {
		if err := b.Set(keyChildByParent(l.parent, l.child), nil, nil); err != nil {
			return err
		}
	}
	if err := b.Set(keyMeta(metaChildIndexV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

// backfillSummaryCountersIfNeeded seeds the per-definition finished-instance count and
// last-activity timestamp from current state the first time a store gains them. It
// scans the active process instances (for each definition's newest CreatedAt) and the
// history (finished counts and newest CompletedAt), then writes the counts as merges
// and the last-activity as a set, plus the marker, in one atomic synced batch — so a
// crash mid-migration leaves nothing and the next open re-runs cleanly.
func (s *Store) backfillSummaryCountersIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaSummaryCountersV1)); err != nil || ok {
		return err
	}

	completed := map[uint64]int64{}
	lastActivity := map[uint64]int64{}
	bump := func(def uint64, ts int64) {
		if ts > lastActivity[def] {
			lastActivity[def] = ts
		}
	}
	if err := s.scanPrefix([]byte{byte(cfProcessInstance)}, func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		pi := v.(*model.ProcessInstanceValue)
		bump(pi.ProcessDefKey, pi.CreatedAt)
		return nil
	}); err != nil {
		return err
	}
	if err := s.scanPrefix([]byte{byte(cfProcessInstanceHistory)}, func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		pi := v.(*model.ProcessInstanceValue)
		completed[pi.ProcessDefKey]++
		bump(pi.ProcessDefKey, pi.CompletedAt)
		if pi.CreatedAt > lastActivity[pi.ProcessDefKey] {
			lastActivity[pi.ProcessDefKey] = pi.CreatedAt
		}
		return nil
	}); err != nil {
		return err
	}

	b := s.db.NewBatch()
	defer b.Close()
	for def, n := range completed {
		if err := b.Merge(keyDefCompletedCount(def), encodeCounter(n), nil); err != nil {
			return err
		}
	}
	for def, ts := range lastActivity {
		if err := b.Set(keyDefLastActivity(def), appendBE64(nil, uint64(ts)), nil); err != nil {
			return err
		}
	}
	if err := b.Set(keyMeta(metaSummaryCountersV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

const metaInstanceDefIndexV1 = "instance_def_index_v1"

// backfillInstanceDefIndexIfNeeded seeds the by-definition instance indexes from
// the instances and history a store already holds, the first time it gains them,
// then records that it has done so. It scans the two process-instance families
// once and writes their index entries plus the marker in a single atomic, synced
// batch — so a crash mid-migration leaves nothing and the next open re-runs
// cleanly.
//
// Both entries are valueless, so an interrupted and repeated run could only rewrite
// keys it had already written; the marker is nevertheless what keeps a normal open
// from re-scanning the whole store every time.
func (s *Store) backfillInstanceDefIndexIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaInstanceDefIndexV1)); err != nil || ok {
		return err
	}

	b := s.db.NewBatch()
	defer b.Close()
	if err := s.scanPrefix([]byte{byte(cfProcessInstance)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		return b.Set(keyInstanceByDef(v.(*model.ProcessInstanceValue).ProcessDefKey, trailingKey(k)), nil, nil)
	}); err != nil {
		return err
	}
	if err := s.scanPrefix([]byte{byte(cfProcessInstanceHistory)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		pi := v.(*model.ProcessInstanceValue)
		return b.Set(keyInstanceDoneByDef(pi.ProcessDefKey, pi.CompletedAt, trailingKey(k)), nil, nil)
	}); err != nil {
		return err
	}
	if err := b.Set(keyMeta(metaInstanceDefIndexV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

const metaElementTokenIndexV1 = "element_token_index_v1"

// backfillElementTokenIndexIfNeeded seeds the piByEl index from the element
// instances a store already holds, the first time it gains that index, then records
// that it has done so.
//
// It matters for the same reason the by-definition one does: a missing index does
// not read low, it reads *empty*. An operator on an upgraded store who clicked a
// task holding thousands of tokens would be told no instance is sitting on it — an
// answer that looks like a fact about the process rather than about the upgrade.
// Every live token already carries its (definition, element) on its own record, so
// nothing was lost; only the direction the reader needs was missing.
//
// One scan of the element-instance family, written with the marker in a single
// atomic, synced batch: a crash mid-migration leaves nothing and the next open
// re-runs cleanly. The entries are valueless, so a repeated run could only rewrite
// keys it had already written.
func (s *Store) backfillElementTokenIndexIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaElementTokenIndexV1)); err != nil || ok {
		return err
	}

	b := s.db.NewBatch()
	defer b.Close()
	if err := s.scanPrefix([]byte{byte(cfElementInstance)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTElementInstance, raw)
		if err != nil {
			return err
		}
		ei := v.(*model.ElementInstanceValue)
		return b.Set(keyInstanceByElement(ei.ProcessDefKey, ei.ElementId, ei.ProcessInstanceKey, trailingKey(k)), nil, nil)
	}); err != nil {
		return err
	}
	if err := b.Set(keyMeta(metaElementTokenIndexV1), []byte{1}, nil); err != nil {
		return err
	}
	return b.Commit(pebble.Sync)
}

const metaScopeTriggerIndexV1 = "scope_trigger_index_v1"

// backfillScopeTriggerIndexIfNeeded seeds the scope-trigger index from the armed
// event-subprocess triggers a store already holds, the first time it gains that
// index, then records that it has done so. The index is a function of the live
// element instances alone — a trigger is live exactly while its record is — so the
// records it is seeded from are complete by construction; no history is needed.
//
// One scan of the element-instance family, written with the marker in a single
// atomic, synced batch, like the element-token index: a crash leaves nothing and
// the next open re-runs it.
func (s *Store) backfillScopeTriggerIndexIfNeeded() error {
	if _, ok, err := getCopy(s.db, keyMeta(metaScopeTriggerIndexV1)); err != nil || ok {
		return err
	}
	b := s.db.NewBatch()
	defer b.Close()
	err := s.scanPrefix([]byte{byte(cfElementInstance)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTElementInstance, raw)
		if err != nil {
			return err
		}
		if ei := v.(*model.ElementInstanceValue); ei.BpmnElementType == EventSubTriggerType {
			return b.Set(keyScopeTrigger(ei.FlowScopeKey, trailingKey(k)), nil, nil)
		}
		return nil
	})
	if err == nil {
		err = b.Set(keyMeta(metaScopeTriggerIndexV1), []byte{1}, nil)
	}
	if err == nil {
		err = b.Commit(pebble.Sync)
	}
	return err
}

// InjectCorruptProcessInstance writes an undecodable record under a process
// instance's key. It is a test/tooling affordance only — it lets a caller in another
// package exercise the decode-error path of the active-instance scan
// (ActiveProcessInstances) that operator read/admin handlers depend on. Production
// code writes process instances through Tx.PutProcessInstance, never this.
func (s *Store) InjectCorruptProcessInstance(key uint64) error {
	return s.db.Set(keyProcessInstance(key), []byte{0x01}, pebble.NoSync)
}

// InjectCorruptElementInstance writes an undecodable record under an element
// instance's key. Like InjectCorruptProcessInstance it is a test/tooling affordance
// only — it lets a caller in another package exercise the decode-error path of a
// GetElementInstance read (e.g. the set-variables handler's scope validation).
// Production code writes element instances through Tx.PutElementInstance, never this.
func (s *Store) InjectCorruptElementInstance(key uint64) error {
	return s.db.Set(keyElementInstance(key), []byte{0x01}, pebble.NoSync)
}

// InjectCorruptIncident writes an undecodable record under an incident's key — the
// incident-list counterpart of InjectCorruptProcessInstance. It lets a caller exercise
// the decode-error branch of the incident scan (Incidents), which the operator "what's
// stuck" list depends on to surface a 500 rather than silently drop rows. Test/tooling
// only; production writes incidents through Tx.PutIncident.
func (s *Store) InjectCorruptIncident(elKey uint64) error {
	return s.db.Set(keyIncident(elKey), []byte{0x01}, pebble.NoSync)
}

// InjectCorruptDataObject writes an undecodable record under a scope's data object,
// and InjectCorruptDataObjectSnapshot one under its retained state trail. Like the
// injectors above they are test/tooling affordances only: they let a caller exercise
// the decode-error branches of DataObjectsOfScope and DataObjectSnapshotHistory, which
// the instance Data view depends on to report a 500 rather than serve a datum with a
// hole in its history — a trail missing its middle reads as a value that never passed
// through a state it did. Production writes data objects through Tx.PutDataObject and
// Tx.RecordDataObjectSnapshot, never these.
func (s *Store) InjectCorruptDataObject(scope uint64, name string) error {
	return s.db.Set(keyDataObject(scope, name), []byte{0x01}, pebble.NoSync)
}

func (s *Store) InjectCorruptDataObjectSnapshot(scope uint64, ts int64, pos uint64) error {
	return s.db.Set(keyDataObjectSnapshot(scope, ts, pos), []byte{0x01}, pebble.NoSync)
}

// ActiveProcessInstances calls fn with the key and value of every live process
// instance, via the process-instance column family — the operator "list running
// instances" access pattern.
func (q queries) ActiveProcessInstances(fn func(key uint64, v *model.ProcessInstanceValue) error) error {
	return q.scanPrefix([]byte{byte(cfProcessInstance)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		return fn(trailingKey(k), v.(*model.ProcessInstanceValue))
	})
}

// CompletedProcessInstances calls fn with the key and value of every process
// instance that has reached a terminal state, via the history column family —
// the operator "list finished instances" access pattern (ADR-0017). Each value
// carries its terminal State and CompletedAt.
func (q queries) CompletedProcessInstances(fn func(key uint64, v *model.ProcessInstanceValue) error) error {
	return q.scanPrefix([]byte{byte(cfProcessInstanceHistory)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		return fn(trailingKey(k), v.(*model.ProcessInstanceValue))
	})
}

// ActiveInstancesOfDef calls fn with every live instance of one definition in
// ASCENDING key order — oldest first — starting just above `after`; after == 0 starts
// from the oldest. It reads the same by-definition index as
// [queries.ActiveInstancesOfDefDesc], so its cost is what it yields and not the store.
//
// It is the walk for a batch that works through a version in bounded calls (ADR-0162):
// the key of the last instance a call looked at is the cursor for the next, whatever
// the call did with it. Resuming from the front instead meets every instance the batch
// left in place again — a refused migration stays on its version — and a page of them
// is then all any later call ever sees. Ascending, because an instance started on the
// version while the batch runs has a key above every cursor so far, and is reached —
// keys are a partition's monotonic counter, and the server runs one partition
// (ADR-0006). A second partition would need a cursor per partition.
func (q queries) ActiveInstancesOfDef(procDefKey, after uint64, fn func(key uint64, v *model.ProcessInstanceValue) error) error {
	lo := instanceByDefPrefix(procDefKey)
	hi := prefixEnd(lo)
	if after != 0 {
		// LowerBound is inclusive. Every entry of this index is the same length, so the
		// entry for `after` with one byte appended sorts strictly above it and below
		// every later entry — the start of "the next page", whether or not `after`
		// itself is still in the index.
		lo = append(keyInstanceByDef(procDefKey, after), 0)
	}
	return q.scanRange(lo, hi, q.instanceOfEntry(keyProcessInstance, fn))
}

// ActiveInstancesOfDefDesc calls fn with every live instance of one definition in
// DESCENDING key order — newest first — starting just below `before`; before == 0
// starts from the newest. It reads the by-definition index, so its cost is the
// page it yields plus one point read per row, not the size of the store: a version
// with three running instances costs three reads whether the engine holds a
// thousand instances or a million.
//
// It is the definition-scoped counterpart of [queries.ActiveProcessInstancesDesc],
// and it takes a cursor rather than only a limit because a version's list is paged
// rather than truncated. The caller stops a page by returning a sentinel from fn,
// exactly as the task inbox pages ActivatableJobsDesc; the key of the last row it
// kept is the cursor for the next (older) page.
func (q queries) ActiveInstancesOfDefDesc(procDefKey, before uint64, fn func(key uint64, v *model.ProcessInstanceValue) error) error {
	lo := instanceByDefPrefix(procDefKey)
	hi := prefixEnd(lo)
	if before != 0 {
		// UpperBound is exclusive, so this starts at the highest key strictly below
		// `before` — the natural cursor for "the next older page".
		hi = keyInstanceByDef(procDefKey, before)
	}
	return q.instancesOfDefDesc(lo, hi, keyProcessInstance, fn)
}

// FinishedInstancesOfDefDesc calls fn with every finished instance of one
// definition in DESCENDING completion order — most recently finished first —
// starting just below the (beforeCompletedAt, beforeKey) cursor; a zero cursor
// starts from the most recent. It is the history counterpart of
// [queries.ActiveInstancesOfDefDesc], and it gets that order from the index key
// rather than by sorting the history in memory — which is what
// [queries.CompletedProcessInstancesDesc] cannot do, since the history family is
// in key order and an instance started first can finish last.
//
// The cursor is a pair for that same reason. fn receives the value, whose
// CompletedAt together with the key forms the cursor for the next page.
func (q queries) FinishedInstancesOfDefDesc(procDefKey uint64, beforeCompletedAt int64, beforeKey uint64, fn func(key uint64, v *model.ProcessInstanceValue) error) error {
	lo := instanceDoneByDefPrefix(procDefKey)
	hi := prefixEnd(lo)
	if beforeCompletedAt != 0 || beforeKey != 0 {
		hi = keyInstanceDoneByDef(procDefKey, beforeCompletedAt, beforeKey)
	}
	return q.instancesOfDefDesc(lo, hi, keyProcessInstanceHistory, fn)
}

// CountFinishedOfDefBefore counts the finished instances of one definition that
// completed strictly before the cut-off, which is how many a history purge up to it
// would consider (ADR-0486). It walks the
// piDoneByDef index entries of that range and decodes no record, so a preview over
// millions of instances reads millions of keys and nothing else.
func (q queries) CountFinishedOfDefBefore(procDefKey uint64, before int64) (int, error) {
	count := 0
	err := q.scanRange(instanceDoneByDefPrefix(procDefKey), keyInstanceDoneByDef(procDefKey, before, 0), func(_, _ []byte) error {
		count++
		return nil
	})
	return count, err
}

// InstancesOnElementDesc calls fn with every live instance of one definition that
// currently holds a token on the given element, in DESCENDING instance-key order —
// newest first — starting just below `before`; before == 0 starts from the newest.
//
// It reads the piByEl index, so its cost is the answer and not the version: an
// element five instances are waiting on costs five reads whether the definition
// holds five instances or five hundred thousand. That is the whole point of the
// index — the alternative is testing every live instance of the version for a
// token on one element, which is a walk that grows with the population and would
// run on every poll of the Operations view (ADR-0080's rule, applied to a filter).
//
// An instance is yielded once however many tokens it holds on the element: a loop
// or a multi-instance activity puts several there, and "which instances are on
// this task" is a question about instances. The entries of one instance are
// adjacent, so the de-duplication is a comparison with the previous key rather
// than a set.
//
// fn may stop the walk early by returning a sentinel error, exactly as the
// by-definition walks do; the key of the last row it kept is the cursor for the
// next (older) page.
func (q queries) InstancesOnElementDesc(procDefKey uint64, elementId int32, before uint64, fn func(key uint64, v *model.ProcessInstanceValue) error) error {
	lo := instanceByElementPrefix(procDefKey, elementId)
	hi := prefixEnd(lo)
	if before != 0 {
		// UpperBound is exclusive and every entry of an instance sorts at or above the
		// start of its own sub-range, so this starts strictly below the whole instance.
		hi = appendBE64(instanceByElementPrefix(procDefKey, elementId), before)
	}
	var last uint64 // the instance the previous entry named; keys are never 0
	return q.scanRangeDesc(lo, hi, func(k, _ []byte) error {
		key := instanceFromElementIndexKey(k)
		if key == last {
			return nil // another token of the same instance on the same element
		}
		last = key
		raw, ok, err := getCopy(q.r, keyProcessInstance(key))
		if err != nil || !ok {
			// An entry whose instance is gone is skipped rather than reported, for the
			// same reason the by-definition walks skip theirs: the pair is written in
			// one batch, so this is only reachable on a store awaiting its backfill.
			return err
		}
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		return fn(key, v.(*model.ProcessInstanceValue))
	})
}

// instancesOfDefDesc walks one of the by-definition indexes backwards and hands fn
// the record each entry names. The two indexes differ only in their key range and
// in which family holds the record, so the walk itself is written once.
func (q queries) instancesOfDefDesc(lo, hi []byte, recordKey func(uint64) []byte, fn func(key uint64, v *model.ProcessInstanceValue) error) error {
	return q.scanRangeDesc(lo, hi, q.instanceOfEntry(recordKey, fn))
}

// instanceOfEntry turns a by-definition index entry into the record it names, for a
// walk in either direction.
func (q queries) instanceOfEntry(recordKey func(uint64) []byte, fn func(key uint64, v *model.ProcessInstanceValue) error) func(k, _ []byte) error {
	return func(k, _ []byte) error {
		key := trailingKey(k)
		raw, ok, err := getCopy(q.r, recordKey(key))
		if err != nil || !ok {
			// An index entry whose record is gone is skipped rather than reported: the
			// pair is written in one batch, so this can only be a store that predates
			// the index and has not been backfilled.
			return err
		}
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return err
		}
		return fn(key, v.(*model.ProcessInstanceValue))
	}
}

// ActiveProcessInstancesDesc calls fn with live process instances in descending key
// order — newest first, since keys are allocated in creation order — and stops after
// limit of them, reporting whether more remained.
//
// It is the bounded form of [queries.ActiveProcessInstances], for the read paths that
// only ever show the newest page: collecting every instance and sorting afterwards
// costs O(instances) in time and memory to display O(limit) rows, which is the shape
// ADR-0080 removed from the runtime views. A limit of zero or less scans nothing.
func (q queries) ActiveProcessInstancesDesc(limit int, fn func(key uint64, v *model.ProcessInstanceValue) error) (more bool, err error) {
	return q.instancesDesc(cfProcessInstance, limit, fn)
}

// CompletedProcessInstancesDesc is [queries.ActiveProcessInstancesDesc] over the
// terminal-history family: finished instances, newest first, bounded.
func (q queries) CompletedProcessInstancesDesc(limit int, fn func(key uint64, v *model.ProcessInstanceValue) error) (more bool, err error) {
	return q.instancesDesc(cfProcessInstanceHistory, limit, fn)
}

func (q queries) instancesDesc(cf columnFamily, limit int, fn func(key uint64, v *model.ProcessInstanceValue) error) (more bool, err error) {
	if limit <= 0 {
		return false, nil
	}
	prefix := []byte{byte(cf)}
	n := 0
	scanErr := q.scanRangeDesc(prefix, prefixEnd(prefix), func(k, raw []byte) error {
		if n >= limit {
			more = true
			return errScanWindowFull
		}
		v, derr := model.DecodeValue(model.VTProcessInstance, raw)
		if derr != nil {
			return derr
		}
		n++
		return fn(trailingKey(k), v.(*model.ProcessInstanceValue))
	})
	if errors.Is(scanErr, errScanWindowFull) {
		return more, nil
	}
	return more, scanErr
}

// InstancesByVariable calls fn with the key of every process instance holding the
// given variable value — a seek into the value index, not a walk of the instances.
// It is the answer to the operator's real question ("where is MT-1998?"), and its
// cost is the number of matches plus a seek, whatever the engine holds.
//
// prefix asks the other question an ordered index can answer: every value starting
// with value, rather than equal to it. Both are the same scan over a different
// bound — see [variableIndexExactPrefix] for why the exact one needs a terminator.
//
// Only writes the instance's process declared searchable are in the index, and only
// since the declaration existed, so a caller that must not miss an older instance
// falls back to a content walk. The index never reports an instance that does not
// hold the value.
func (q queries) InstancesByVariable(name, value string, prefix bool, fn func(piKey uint64) error) error {
	scan := variableIndexExactPrefix(name, value)
	if prefix {
		scan = variableIndexValuePrefix(name, value)
	}
	return q.scanPrefix(scan, func(k, _ []byte) error {
		return fn(trailingKey(k))
	})
}

// errScanWindowFull halts a bounded scan once its per-tick cap is reached; it never
// escapes CompletedProcessInstancesFrom.
var errScanWindowFull = errors.New("state: scan window full")

// CompletedProcessInstancesFrom scans finished instances in key order starting at
// startKey, invoking fn for up to limit of them, and returns the key to resume from
// next and whether the window filled (more may remain). It gives the retention sweep
// a bounded, resumable window so one tick never scans the whole history family on the
// run loop (ADR-0115, honoring the ADR-0085 no-full-scan rule). When the scan reaches
// the end, more is false and the caller restarts from genesis.
func (q queries) CompletedProcessInstancesFrom(startKey uint64, limit int, fn func(key uint64, v *model.ProcessInstanceValue) error) (next uint64, more bool, err error) {
	lo := keyProcessInstanceHistory(startKey)
	hi := prefixEnd([]byte{byte(cfProcessInstanceHistory)})
	n := 0
	scanErr := q.scanRange(lo, hi, func(k, raw []byte) error {
		if n >= limit {
			more = true
			return errScanWindowFull
		}
		v, derr := model.DecodeValue(model.VTProcessInstance, raw)
		if derr != nil {
			return derr
		}
		key := trailingKey(k)
		if ferr := fn(key, v.(*model.ProcessInstanceValue)); ferr != nil {
			return ferr
		}
		next = key + 1
		n++
		return nil
	})
	if errors.Is(scanErr, errScanWindowFull) {
		scanErr = nil
	}
	if scanErr != nil {
		return 0, false, scanErr
	}
	return next, more, nil
}

// DueHistoryExpiries calls fn with the purge due date and instance key of every finished
// instance whose history TTL has elapsed by now, in due-date order, for up to limit of
// them; it reports whether the window filled (more may be due). This is the retention
// sweep's candidate set (ADR-0146): a range scan bounded by now, so a tick costs what is
// due rather than what the history holds — the property the key-order scan lacked, and
// the one ADR-0085 built the due-timer index for. An idle server pays one empty scan.
func (q queries) DueHistoryExpiries(now int64, limit int, fn func(dueDate int64, piKey uint64) error) (more bool, err error) {
	lo := []byte{byte(cfHistoryExpiry)}
	hi := prefixEnd(appendOrderedInt64([]byte{byte(cfHistoryExpiry)}, now))
	n := 0
	scanErr := q.scanRange(lo, hi, func(k, _ []byte) error {
		if n >= limit {
			more = true
			return errScanWindowFull
		}
		if ferr := fn(orderedInt64At(k, 1), trailingKey(k)); ferr != nil {
			return ferr
		}
		n++
		return nil
	})
	if errors.Is(scanErr, errScanWindowFull) {
		scanErr = nil
	}
	if scanErr != nil {
		return false, scanErr
	}
	return more, nil
}

// Incidents calls fn with the element-instance key and value of every unresolved
// incident — the operator "list incidents" access pattern (ADR-0061).
func (q queries) Incidents(fn func(elementKey uint64, v *model.IncidentValue) error) error {
	return q.scanPrefix([]byte{byte(cfIncident)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTIncident, raw)
		if err != nil {
			return err
		}
		return fn(trailingKey(k), v.(*model.IncidentValue))
	})
}

// EntitlementsOf calls fn with everything one principal holds, in item order.
//
// Bounded by one person's inventory rather than by the population, which is what
// makes it answerable at all — but it is still a scan, and every caller takes a
// read view rather than the run loop for it (ADR-0239).
func (q queries) EntitlementsOf(principal string, fn func(v *model.EntitlementValue) error) error {
	return q.scanPrefix(entitlementPrefix(principal), func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTEntitlement, raw)
		if err != nil {
			return err
		}
		return fn(v.(*model.EntitlementValue))
	})
}

// Entitlements calls fn with every entitlement the inventory holds, in key order:
// by principal, and within a principal by item.
//
// This is the one query that grows with the **population** rather than with one
// person, and it exists because the inventory's key answers only one direction.
// "What does Alice hold" is a prefix scan; "who holds VPN access" is not
// answerable without walking the family, because the principal comes first in the
// key (see [entitlementPrefix] for why it has to).
//
// That asymmetry is the shape of the question ADR-0312 left open — whether
// reconciliation over a whole estate becomes a population-sized job — and the
// answer here is: yes, it is one, so it runs off the loop through a read view like
// every other population-sized query (ADR-0239), once per reconciliation run
// rather than once per item. A by-item index would remove the walk and would cost
// a second column family that every write has to keep in step; it is the right
// trade the day somebody measures this walk hurting, and the wrong one before.
func (q queries) Entitlements(fn func(v *model.EntitlementValue) error) error {
	return q.scanPrefix([]byte{byte(cfEntitlement)}, func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTEntitlement, raw)
		if err != nil {
			return err
		}
		return fn(v.(*model.EntitlementValue))
	})
}

// Entitlement reads whether one principal holds one item, and if so the hold that
// answers it best. A read of that one item's positions rather than of the whole
// inventory, because "do you already have this" is asked once per product and a
// scan per product would make the question cost the inventory.
//
// A principal can hold several positions of one item
// (ADR-draft-entitlement-per-position). Where they disagree about where the
// knowledge came from, the best origin answers — ordered before adopted before
// legacy — because the caller asking is deciding whether a weaker source may
// write over it, and the answer has to be "no" while anything better stands.
func (q queries) Entitlement(principal, itemID string) (*model.EntitlementValue, bool, error) {
	var best *model.EntitlementValue
	err := q.scanPrefix(entitlementItemPrefix(principal, itemID), func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTEntitlement, raw)
		if err != nil {
			return err
		}
		if e := v.(*model.EntitlementValue); best == nil || e.Origin < best.Origin {
			best = e
		}
		return nil
	})
	if err != nil || best == nil {
		return nil, false, err
	}
	return best, true, nil
}

// EntitlementHistoryOf calls fn with every hold one principal has ended, most
// recently ended first.
//
// Descending, because the family only grows and the question asked of it is
// almost always about the recent past; a caller after an old period gives a
// window. There is no whole-family scan beside this one on purpose — "every hold
// everybody has ever ended" is a question with no bounded answer, and a route
// that offered it would be a slow way to export the estate's access history.
func (q queries) EntitlementHistoryOf(principal string, fn func(v *model.EntitlementHistoryValue) error) error {
	lo := entitlementHistoryPrefix(principal)
	return q.scanRangeDesc(lo, prefixEnd(lo), func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTEntitlementHistory, raw)
		if err != nil {
			return err
		}
		return fn(v.(*model.EntitlementHistoryValue))
	})
}

// EntitlementCount returns how many entitlements the inventory holds. It is the
// measurement the record's open question asks for — whether a column family of
// millions stays within a workable checkpoint — and the number an operator reads
// before believing an answer about the estate.
func (q queries) EntitlementCount() (int, error) {
	return q.countPrefix([]byte{byte(cfEntitlement)})
}

// ActiveElementInstanceCount returns how many element instances are live.
func (q queries) ActiveElementInstanceCount() (int, error) {
	return q.countPrefix([]byte{byte(cfElementInstance)})
}

// ActiveElementInstances calls fn with the key and value of every live element
// instance. Each carries the BPMN element (as a compiled-graph index) it sits on,
// which the live diagram overlay maps back to a diagram element.
func (q queries) ActiveElementInstances(fn func(key uint64, v *model.ElementInstanceValue) error) error {
	return q.scanPrefix([]byte{byte(cfElementInstance)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTElementInstance, raw)
		if err != nil {
			return err
		}
		return fn(trailingKey(k), v.(*model.ElementInstanceValue))
	})
}

// ElementVisitHistory folds the token-visit counters for a process definition,
// calling fn with each visited element index and how many tokens have passed
// through it. With instanceFilter == 0 it aggregates every instance of the
// definition (the heatmap the live overlay draws in gray); with a non-zero
// instanceFilter it reports only that one instance's visits. Because the key
// ends with the element index and the same element sits under a distinct
// instance-key prefix per instance, a definition-wide scan can report the same
// element index once per instance — the caller sums the counts. Pebble folds
// the merge deltas for each key, so raw carries the current total for that key.
func (q queries) ElementVisitHistory(procDefKey, instanceFilter uint64, fn func(elementId int32, count int64) error) error {
	prefix := elementVisitDefPrefix(procDefKey)
	if instanceFilter != 0 {
		prefix = elementVisitInstancePrefix(procDefKey, instanceFilter)
	}
	return q.scanPrefix(prefix, func(k, raw []byte) error {
		return fn(elementIdFromVisitKey(k), decodeCounter(raw))
	})
}

// ElementTerminationHistory folds the token-termination counters for a process
// definition, calling fn with each element index and how many tokens were cancelled on
// it — the same scan shape as ElementVisitHistory, over the same key layout, so the two
// halves of "a token was here and left" are read identically. instanceFilter == 0
// aggregates the definition's instances; a non-zero one isolates that instance.
func (q queries) ElementTerminationHistory(procDefKey, instanceFilter uint64, fn func(elementId int32, count int64) error) error {
	prefix := elementTerminationDefPrefix(procDefKey)
	if instanceFilter != 0 {
		prefix = elementTerminationInstancePrefix(procDefKey, instanceFilter)
	}
	return q.scanPrefix(prefix, func(k, raw []byte) error {
		return fn(elementIdFromVisitKey(k), decodeCounter(raw))
	})
}

// MessageFlowHistory folds the retained message flows a definition received,
// calling fn with each flow's event timestamp, log position, and payload in the
// order they occurred (the replay timeline). Because the key sorts by timestamp
// then position, a definition-wide scan yields a monotonic sequence. The caller
// resolves the receiver element index to a diagram id via the compiled process.
func (q queries) MessageFlowHistory(receiverDefKey uint64, fn func(ts int64, pos uint64, v *model.MessageFlowValue) error) error {
	return q.scanPrefix(messageFlowDefPrefix(receiverDefKey), func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTMessageFlow, raw)
		if err != nil {
			return err
		}
		return fn(timestampFromFlowKey(k), positionFromFlowKey(k), v.(*model.MessageFlowValue))
	})
}

// ElementStepHistory folds the retained element-activation steps of one process
// instance, calling fn with each step's event timestamp, log position, and the
// activated element's compiled-graph index in the order they occurred (the
// step-by-step replay timeline, ADR-0046). Because the key sorts by timestamp
// then position, an instance-wide scan yields a monotonic sequence. The caller
// resolves the element index to a diagram id via the instance's compiled process.
func (q queries) ElementStepHistory(piKey uint64, fn func(ts int64, pos uint64, elementId int32) error) error {
	return q.scanPrefix(elementStepInstancePrefix(piKey), func(k, raw []byte) error {
		return fn(timestampFromStepKey(k), positionFromStepKey(k), int32(binary.BigEndian.Uint32(raw)))
	})
}

// The action codes of an ElementReplayValue — what the token did at this element.
// Completion and termination are deliberately distinct: a completed element hands
// its token on to a successor, a terminated one (interrupted by a boundary event,
// torn down with its scope, cancelled) does not, so a replay must not wait for a
// successor that will never activate (ADR-0136). Codes are persisted, so their
// numeric values are part of the on-disk history format and must not be reused.
const (
	ReplayActivated  byte = 1 // the token entered the element
	ReplayCompleted  byte = 2 // the element finished; its successor takes the token
	ReplayTerminated byte = 3 // the element was torn down; the token dies with it
)

// ElementReplayValue is one durable causal token-lifecycle fact.
type ElementReplayValue struct {
	ElementID, SourceFlowID                    int32
	ElementInstanceKey, TokenID, ParentTokenID uint64
	Action                                     byte
}

// ElementReplayHistory scans causal token lifecycle facts in deterministic order.
func (q queries) ElementReplayHistory(piKey uint64, fn func(ts int64, pos uint64, v ElementReplayValue) error) error {
	return q.scanPrefix(elementReplayInstancePrefix(piKey), func(k, raw []byte) error {
		v, err := decodeElementReplay(raw)
		if err != nil {
			return err
		}
		return fn(timestampFromStepKey(k), positionFromStepKey(k), v)
	})
}

// AllElementReplay scans every retained token-lifecycle fact in the store, in
// instance order and in time order within an instance, naming the instance each
// fact belongs to.
//
// ElementReplayHistory answers "what happened in this case"; this answers "what
// happened at all", which is the question a whole-run analysis asks — how often
// each element and each sequence flow carried a token. Doing it as one iteration
// matters: a scan per case over fifty thousand cases is fifty thousand
// iterators, and the caller wanted a single number per element.
func (q queries) AllElementReplay(fn func(piKey uint64, ts int64, pos uint64, v ElementReplayValue) error) error {
	return q.scanPrefix([]byte{byte(cfElementReplay)}, func(k, raw []byte) error {
		v, err := decodeElementReplay(raw)
		if err != nil {
			return err
		}
		return fn(instanceFromReplayKey(k), timestampFromStepKey(k), positionFromStepKey(k), v)
	})
}

// decodeElementReplay reads one stored lifecycle fact. The width is checked
// rather than decoded through model.DecodeValue because the record is a fixed
// layout written by RecordElementReplay and nothing else.
func decodeElementReplay(raw []byte) (ElementReplayValue, error) {
	if len(raw) != 33 {
		return ElementReplayValue{}, fmt.Errorf("state: corrupt element replay value (%d bytes)", len(raw))
	}
	return ElementReplayValue{
		ElementID: int32(binary.BigEndian.Uint32(raw)), ElementInstanceKey: binary.BigEndian.Uint64(raw[4:]),
		TokenID: binary.BigEndian.Uint64(raw[12:]), ParentTokenID: binary.BigEndian.Uint64(raw[20:]),
		SourceFlowID: int32(binary.BigEndian.Uint32(raw[28:])), Action: raw[32],
	}, nil
}

// JobTakeValue is one retained take-up or hand-back of a task: the element instance
// whose job it was, and whether it was taken (JobTaken) or handed back (JobReleased).
type JobTakeValue struct {
	ElementInstanceKey uint64
	Kind               byte
}

// JobTakeHistory calls fn with every take-up and hand-back of one process instance's
// tasks, in the order they happened (ADR-0496). Paired with the
// lifecycle trail's activation and completion of the same element instance, it splits
// the time a task took into waiting for somebody and being worked on.
func (q queries) JobTakeHistory(piKey uint64, fn func(ts int64, pos uint64, v JobTakeValue) error) error {
	return q.scanPrefix(jobTakeInstancePrefix(piKey), func(k, raw []byte) error {
		if len(raw) != 9 {
			return fmt.Errorf("state: corrupt job take value (%d bytes)", len(raw))
		}
		return fn(timestampFromStepKey(k), positionFromStepKey(k),
			JobTakeValue{ElementInstanceKey: binary.BigEndian.Uint64(raw), Kind: raw[8]})
	})
}

// VariableSnapshotHistory folds the retained variable changes of one scope (a
// process instance), calling fn with each change's event timestamp, log position,
// and the variable's new state in the order they occurred (ADR-0048). Because the
// key sorts by timestamp then position, a scope-wide scan yields a monotonic
// sequence a caller folds by position to reconstruct the variables as of any step.
func (q queries) VariableSnapshotHistory(scopeKey uint64, fn func(ts int64, pos uint64, v *model.VariableValue) error) error {
	return q.scanPrefix(variableSnapshotScopePrefix(scopeKey), func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTVariable, raw)
		if err != nil {
			return err
		}
		return fn(timestampFromVarSnapKey(k), positionFromVarSnapKey(k), v.(*model.VariableValue))
	})
}

// VariableElementHistory visits the retained element writes of one scope of one
// instance in change order, each a VariableValue whose Index names the element it set
// (ADR-0296). A reader folds them over the scope's whole-value snapshots
// (VariableSnapshotHistory) by position to see a list as each write left it.
func (q queries) VariableElementHistory(piKey, scopeKey uint64, fn func(ts int64, pos uint64, v *model.VariableValue) error) error {
	return q.scanPrefix(variableElementSnapshotScopePrefix(piKey, scopeKey), func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTVariable, raw)
		if err != nil {
			return err
		}
		return fn(timestampFromVarSnapKey(k), positionFromVarSnapKey(k), v.(*model.VariableValue))
	})
}

// DecisionEvaluationHistory folds the retained DMN decision evaluations of one
// scope (a process instance), calling fn with each evaluation's event timestamp,
// log position, and its frozen record (decision id, inputs, outputs, trace) in the
// order they occurred (ADR-0066). Because the key sorts by timestamp then position,
// a scope-wide scan yields a monotonic sequence — the same ordering as the variable
// and element-step timelines, so a business rule task's decision reasoning lines up
// with the step at which it ran. Used to surface how a decision was made to
// operators, both live and after the instance has finished.
func (q queries) DecisionEvaluationHistory(scopeKey uint64, fn func(ts int64, pos uint64, v *model.DecisionEvaluationValue) error) error {
	return q.scanPrefix(decisionEvaluationScopePrefix(scopeKey), func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTDecisionEvaluation, raw)
		if err != nil {
			return err
		}
		return fn(timestampFromDecisionEvalKey(k), positionFromDecisionEvalKey(k), v.(*model.DecisionEvaluationValue))
	})
}

// VariableAuditHistory folds the retained external variable overrides of one process
// instance, calling fn with each override's event timestamp, log position, and its
// frozen record (who set which variable, on which scope, to what value) in the order
// they occurred (ADR-0098). Because the key sorts by timestamp then position, a
// scope-wide scan yields a monotonic sequence — the same ordering as the variable and
// decision timelines — so the "who changed it" trail lines up with the step at which
// each override happened. It surfaces to operators both live and after the instance
// has finished, since the records are append-only history.
func (q queries) VariableAuditHistory(piKey uint64, fn func(ts int64, pos uint64, v *model.VariableAuditValue) error) error {
	return q.scanPrefix(variableAuditScopePrefix(piKey), func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTVariableAudit, raw)
		if err != nil {
			return err
		}
		return fn(timestampFromVariableAuditKey(k), positionFromVariableAuditKey(k), v.(*model.VariableAuditValue))
	})
}

// OperatorActionHistory folds the retained operator interventions of one process
// instance, calling fn with each action's event timestamp, log position, and its frozen
// record (who acted, on which element, and why) in the order they occurred (ADR-0159).
// Like VariableAuditHistory the key sorts by timestamp then position, so the trail lines
// up with the step at which each intervention happened, and it surfaces both live and
// after the instance has finished since the records are append-only history.
func (q queries) OperatorActionHistory(piKey uint64, fn func(ts int64, pos uint64, v *model.OperatorActionValue) error) error {
	return q.scanPrefix(operatorActionScopePrefix(piKey), func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTOperatorAction, raw)
		if err != nil {
			return err
		}
		return fn(timestampFromOperatorActionKey(k), positionFromOperatorActionKey(k), v.(*model.OperatorActionValue))
	})
}

// EachDecisionEvaluation folds every retained DMN decision evaluation across all
// process instances, calling fn with the owning scope (process instance) key, the
// evaluation's event timestamp, and its frozen record (ADR-0066). It scans the
// whole decision-evaluation column family — the global "which decisions ran, and
// how often" access pattern the Operations decisions overview uses, as opposed to
// DecisionEvaluationHistory, which folds a single instance's evaluations. The scan
// order is scope then timestamp then position; a caller that only aggregates by
// decision id does not depend on it.
func (q queries) EachDecisionEvaluation(fn func(scopeKey uint64, ts int64, v *model.DecisionEvaluationValue) error) error {
	return q.scanPrefix([]byte{byte(cfDecisionEvaluation)}, func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTDecisionEvaluation, raw)
		if err != nil {
			return err
		}
		return fn(scopeFromDecisionEvalKey(k), timestampFromDecisionEvalKey(k), v.(*model.DecisionEvaluationValue))
	})
}

// ActiveProcessInstance returns the live process instance for key and whether one
// exists, as a point read of the active family alone.
//
// It is deliberately narrower than [queries.ProcessInstance], which also answers
// from history: a caller asking "may I cancel this?" must not be told yes about an
// instance that already finished. Existence checks used to walk the whole active
// family looking for one key — O(instances) to answer a question a single lookup
// answers, and on the run loop at that.
func (q queries) ActiveProcessInstance(key uint64) (*model.ProcessInstanceValue, bool, error) {
	raw, ok, err := getCopy(q.r, keyProcessInstance(key))
	if err != nil || !ok {
		return nil, false, err
	}
	v, err := model.DecodeValue(model.VTProcessInstance, raw)
	if err != nil {
		return nil, false, err
	}
	return v.(*model.ProcessInstanceValue), true, nil
}

// ChildInstancesOfParent calls fn with the process instance key of every live child
// a call-activity element instance started (ADR-0076), via the childByParent index.
//
// The alternative — the one this replaced — is a walk of every live instance
// comparing ParentElementInstanceKey, which the engine performed *per call
// activity* when tearing one down. Cancelling a parent holding many children was
// therefore quadratic in the instance population.
func (q queries) ChildInstancesOfParent(callElKey uint64, fn func(childPiKey uint64) error) error {
	return q.scanPrefix(childByParentPrefix(callElKey), func(k, _ []byte) error {
		return fn(trailingKey(k))
	})
}

// ProcessInstance returns the process instance for key and whether it was found,
// looking first in the active family and then in the terminal-history family
// (ADR-0017). It lets a query resolve an instance's definition whether it is
// still running or already finished — the lookup the single-process replay uses.
func (q queries) ProcessInstance(key uint64) (*model.ProcessInstanceValue, bool, error) {
	for _, k := range [][]byte{keyProcessInstance(key), keyProcessInstanceHistory(key)} {
		raw, ok, err := getCopy(q.r, k)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			continue
		}
		v, err := model.DecodeValue(model.VTProcessInstance, raw)
		if err != nil {
			return nil, false, err
		}
		return v.(*model.ProcessInstanceValue), true, nil
	}
	return nil, false, nil
}

// VariablesOfScope calls fn with every variable owned by the given scope, via
// the variable column family. Used to build a FEEL evaluation scope and to
// surface an instance's variables to operators.
func (q queries) VariablesOfScope(scope uint64, fn func(v *model.VariableValue) error) error {
	return q.scanPrefix(variablePrefix(scope), func(_, raw []byte) error {
		return decodeVariable(raw, fn)
	})
}

// decodeVariable turns raw variable bytes into a value for fn. Shared with a
// [ReadView] for the same reason as decodeElementInstance.
func decodeVariable(raw []byte, fn func(v *model.VariableValue) error) error {
	v, err := model.DecodeValue(model.VTVariable, raw)
	if err != nil {
		return err
	}
	return fn(v.(*model.VariableValue))
}

// VisibleVariablesOfScope calls fn with every variable *visible* at the given
// scope: the scope's own variables plus those inherited from each enclosing scope,
// walking up the FlowScopeKey chain to the process root, with the nearest scope
// winning when a name is shadowed. This mirrors the engine's variable visibility
// (ResolveVariable / bindInputsChain, ADR-0068): a token at an activity-local
// scope sees its locals over anything inherited. Passing the process-instance root
// key yields exactly the root's variables (it has no enclosing scope), so callers
// reading a root instance are unaffected.
//
// It is the [Reader]-level [VisibleVariables] under a name that reads better at a
// call site holding a *Store; the walk itself lives there, shared with the worker
// workers.
func (q queries) VisibleVariablesOfScope(scope uint64, fn func(v *model.VariableValue) error) error {
	return VisibleVariables(q, scope, fn)
}

// CompensablesOfScope calls fn with every completed compensable activity retained
// under the given scope, in completion order (ADR-0103). Used to surface a scope's
// pending compensations to operators and by tests to assert the index is cleaned when
// a scope tears down. Mirrors VariablesOfScope (committed reads only).
func (q queries) CompensablesOfScope(scope uint64, fn func(v *model.CompensableValue) error) error {
	return q.scanPrefix(compensableScopePrefix(scope), func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTCompensable, raw)
		if err != nil {
			return err
		}
		return fn(v.(*model.CompensableValue))
	})
}

// DataObjectsOfScope calls fn with every data object owned by the given scope,
// via the data-object column family — the current value of each. Used to surface
// an instance's data to operators and, later, to build a FEEL scope for data
// associations (ADR-0053). Mirrors VariablesOfScope.
func (q queries) DataObjectsOfScope(scope uint64, fn func(v *model.DataObjectValue) error) error {
	return q.scanPrefix(dataObjectPrefix(scope), func(_, raw []byte) error {
		v, err := model.DecodeValue(model.VTDataObject, raw)
		if err != nil {
			return err
		}
		return fn(v.(*model.DataObjectValue))
	})
}

// DataObjectSnapshotHistory folds the retained data-object state changes of one
// scope, calling fn with each change's event timestamp, log position, and the
// object's new state in the order they occurred (ADR-0053). Because the key sorts
// by timestamp then position, a scope-wide scan yields a monotonic sequence a
// caller folds by position — the event-sourced data-state timeline and the basis
// for lineage. Mirrors VariableSnapshotHistory (ADR-0048).
func (q queries) DataObjectSnapshotHistory(scopeKey uint64, fn func(ts int64, pos uint64, v *model.DataObjectValue) error) error {
	return q.scanPrefix(dataObjectSnapshotScopePrefix(scopeKey), func(k, raw []byte) error {
		v, err := model.DecodeValue(model.VTDataObject, raw)
		if err != nil {
			return err
		}
		return fn(timestampFromDataObjSnapKey(k), positionFromDataObjSnapKey(k), v.(*model.DataObjectValue))
	})
}

func (q queries) countPrefix(prefix []byte) (int, error) {
	count := 0
	err := q.scanPrefix(prefix, func(_, _ []byte) error {
		count++
		return nil
	})
	return count, err
}

// queries is the read-only surface of the store: every scan, every point read,
// with no way to mutate anything. It exists once and is embedded twice — by
// [Store], reading the live database, and by [ReadView], reading a consistent
// snapshot — so a query is written once and serves either.
//
// The split is what lets a long read run *off* the run loop. A query that scans
// a whole column family is O(instances); run on the loop it holds the engine's
// single writer for its whole duration, which is how one operator search made a
// 500k-instance server stop answering anything at all (ADR-0080 removed the
// scans from the runtime views for exactly this reason; ADR-0239
// finishes the job for the ones that must still scan). A caller that takes a
// ReadView and scans it touches no run-loop state, so the engine keeps
// processing commands while the scan runs.
type queries struct{ r iterReader }

func (q queries) scanPrefix(prefix []byte, fn func(k, v []byte) error) error {
	return q.scanRange(prefix, prefixEnd(prefix), fn)
}

// iterReader is the slice of pebble both the database and a snapshot provide.
type iterReader interface {
	reader
	NewIter(o *pebble.IterOptions) (*pebble.Iterator, error)
}

func (q queries) scanRange(lo, hi []byte, fn func(k, v []byte) error) error {
	return scanRangeWith(q.r, lo, hi, fn)
}

func scanRangeWith(r iterReader, lo, hi []byte, fn func(k, v []byte) error) error {
	iter, err := r.NewIter(&pebble.IterOptions{LowerBound: lo, UpperBound: hi})
	if err != nil {
		return err
	}
	defer iter.Close()
	for iter.First(); iter.Valid(); iter.Next() {
		if err := fn(iter.Key(), iter.Value()); err != nil {
			return err
		}
	}
	return iter.Error()
}

// scanRangeDesc is scanRange in reverse — it walks [lo, hi) from the highest key
// down to the lowest, so a caller can page a key-ordered index newest-first.
func (q queries) scanRangeDesc(lo, hi []byte, fn func(k, v []byte) error) error {
	iter, err := q.r.NewIter(&pebble.IterOptions{LowerBound: lo, UpperBound: hi})
	if err != nil {
		return err
	}
	defer iter.Close()
	for iter.Last(); iter.Valid(); iter.Prev() {
		if err := fn(iter.Key(), iter.Value()); err != nil {
			return err
		}
	}
	return iter.Error()
}

// reader is the read surface shared by *pebble.DB and an indexed *pebble.Batch.
type reader interface {
	Get(key []byte) ([]byte, io.Closer, error)
}

// getCopy fetches key and returns an owned copy of the value, reporting whether
// it was present. Pebble's returned slice is only valid until its closer runs,
// so the value is copied out.
func getCopy(r reader, key []byte) ([]byte, bool, error) {
	v, closer, err := r.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	out := append([]byte(nil), v...)
	return out, true, closer.Close()
}

// Snapshot writes a consistent, durable snapshot of the store into destDir, which
// must not already exist (Pebble creates it). It is the state half of an engine
// recovery checkpoint (ADR-0131).
//
// The memtable is flushed first, on purpose: ordinary transactions commit
// pebble.NoSync (ADR-0005) because the WAL's fsync is the durability point, so
// without the flush a snapshot could inherit that same trailing property and
// silently omit recently applied state. Flushing means the snapshot's files
// provably contain every write committed up to the caller's applied position.
//
// Like every other Store method it is called on the owning partition goroutine
// (invariant I3) — for a checkpoint, at a batch boundary.
func (s *Store) Snapshot(destDir string) error {
	if err := s.db.Flush(); err != nil {
		return fmt.Errorf("state: flush before snapshot: %w", err)
	}
	if err := s.db.Checkpoint(destDir, pebble.WithFlushedWAL()); err != nil {
		return fmt.Errorf("state: snapshot: %w", err)
	}
	return nil
}
