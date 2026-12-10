// Package query answers the knowledge engine's structured queries (ADR-0589): a
// walk from start nodes over typed steps, authorized once per level through
// objectauth, bounded by a hard visit cap and a deadline, and a search by name and
// canonical identity, authorized in batches.
//
// The query is data. There is no textual language. A query is validated against the
// catalogue before it runs, and an undeclared edge or node kind is refused.
//
// What the caller may not see never shapes an answer:
//   - a hidden start is "not found", exactly like an unknown one
//   - a node or statement the walk may not pass becomes a restricted placeholder
//     that names only the visible node it stood on, the edge kind and the direction;
//     several hidden nodes behind one placeholder are one placeholder
//   - visits, the cap, the estimate and the result size count only edges whose
//     both ends, and whose statement, the caller may see
//
// An authorization error ends the query with no answer (fail closed). A partial
// answer only ever comes from the visit cap or the deadline.
//
// It reads one pinned view of the index ([index.Pin]) and never the native store:
// full records of returned statements are the caller's to read. It imports nothing
// of package api, engine or state (ADR-0590).
package query

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge/index"
)

// Errors of a query. The routes map them: ErrInvalid and ErrTooLarge to 422,
// ErrNotFound to 404, ErrAuthorization to 503 with no body.
var (
	// ErrInvalid: the query is malformed or names something the catalogue does not
	// declare.
	ErrInvalid = errors.New("query: invalid")
	// ErrNotFound: a start node is unknown or hidden. The two are one answer.
	ErrNotFound = errors.New("query: no such start node")
	// ErrTooLarge: the estimate after the first hop is more than RefuseFactor times
	// the visit cap. The query cannot fit; it was not run further.
	ErrTooLarge = errors.New("query: too large")
	// ErrAuthorization: the authorizer failed. Nothing is answered.
	ErrAuthorization = errors.New("query: authorization failed")
)

// Limits of the shape of a query, independent of the installation's bounds.
const (
	MaxStarts = 64
	MaxSteps  = 8
	MaxDepth  = 16
	// RefuseFactor: a query whose estimate is above this many times its visit cap is
	// refused (ADR-0589 §3, owner decision 1).
	RefuseFactor = 10
)

// Verification modes (ADR-0586 §5, ADR-0589 §1).
const (
	// Default walks verified statements, and unverified and disputed ones marked as
	// such.
	Default = "default"
	// VerifiedOnly walks verified statements only.
	VerifiedOnly = "verifiedOnly"
	// IncludeRetired adds rejected and superseded statements.
	IncludeRetired = "includeRetired"
)

// Query is one structured query, as the HTTP and MCP surfaces receive it.
type Query struct {
	// Start holds canonical ids, "kind:identity".
	Start []string `json:"start"`
	Steps []Step   `json:"steps"`
	// Result keeps nodes of these kinds only; nil keeps all. The walk still passes
	// through the others.
	Result *Result `json:"result,omitempty"`
	Time   *Time   `json:"time,omitempty"`
	// Verification is one of Default (also ""), VerifiedOnly and IncludeRetired.
	Verification string  `json:"verification,omitempty"`
	Bounds       *Bounds `json:"bounds,omitempty"`
}

// Step follows edges of the given kinds in one direction, up to depth levels. Its
// output is its input together with everything it reached (Cypher's *0..depth).
type Step struct {
	Edges     []string `json:"edges"`
	Direction string   `json:"direction"` // "out", "in" or "both"
	Depth     int      `json:"depth"`
}

// Result selects the kinds of nodes an answer returns.
type Result struct {
	Kinds []string `json:"kinds"`
}

// Time holds the query's times. KnownAt is reserved and refused (owner decision 3).
type Time struct {
	ValidAt *time.Time `json:"validAt,omitempty"`
	KnownAt *time.Time `json:"knownAt,omitempty"`
}

// Bounds lower the installation's ceilings for one query. Zero keeps the ceiling,
// and a value above it is lowered to it.
type Bounds struct {
	VisitCap int    `json:"visitCap,omitempty"`
	Deadline string `json:"deadline,omitempty"` // a Go duration, such as "250ms"
}

// Limits are the installation's ceilings (ADR-0589 §3, ADR-0592 §4). The scan,
// row and result caps bound pattern queries only.
type Limits struct {
	VisitCap  int
	Deadline  time.Duration
	ScanCap   int
	RowCap    int
	ResultCap int
}

// DefaultLimits are the ceilings an installation starts with. The visit cap is
// ADR-0589's default of 10,000, which AKE10 PR 14 measures.
var DefaultLimits = Limits{VisitCap: 10_000, Deadline: time.Second,
	ScanCap: DefaultScanCap, RowCap: DefaultRowCap, ResultCap: DefaultResultCap}

// plan is a validated query.
type plan struct {
	starts   []graphmodel.ID
	steps    []step
	kinds    map[string]bool // nil keeps every kind
	validAt  int64
	past     bool // validAt was given and lies before now: mark current elements
	mode     string
	visitCap int
	deadline time.Duration
}

type step struct {
	mask  index.Mask
	dir   graphmodel.Direction
	depth int
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// compile validates q against the catalogue and the limits.
func compile(q Query, lim Limits, now time.Time) (*plan, error) {
	p := &plan{validAt: now.UnixNano(), mode: Default, visitCap: lim.VisitCap, deadline: lim.Deadline}
	if len(q.Start) == 0 || len(q.Start) > MaxStarts {
		return nil, invalid("between 1 and %d start ids are required", MaxStarts)
	}
	for _, s := range q.Start {
		id, err := graphmodel.Parse(s)
		if err != nil {
			return nil, invalid("start %q: %v", s, err)
		}
		if !slices.Contains(p.starts, id) {
			p.starts = append(p.starts, id)
		}
	}
	if len(q.Steps) == 0 || len(q.Steps) > MaxSteps {
		return nil, invalid("between 1 and %d steps are required", MaxSteps)
	}
	for i, s := range q.Steps {
		st, err := compileStep(s)
		if err != nil {
			return nil, invalid("step %d: %v", i+1, err)
		}
		p.steps = append(p.steps, st)
	}
	if q.Result != nil {
		p.kinds = map[string]bool{}
		for _, k := range q.Result.Kinds {
			if _, ok := graphmodel.KindOf(k); !ok {
				return nil, invalid("result kind %q is not declared", k)
			}
			p.kinds[k] = true
		}
	}
	if err := p.filters(q.Time, q.Verification, now); err != nil {
		return nil, err
	}
	if b := q.Bounds; b != nil {
		if b.VisitCap < 0 {
			return nil, invalid("visitCap is negative")
		}
		if b.VisitCap > 0 && b.VisitCap < p.visitCap {
			p.visitCap = b.VisitCap
		}
		if b.Deadline != "" {
			d, err := time.ParseDuration(b.Deadline)
			if err != nil || d < 0 {
				return nil, invalid("deadline %q is not a non-negative duration", b.Deadline)
			}
			if d > 0 && d < p.deadline {
				p.deadline = d
			}
		}
	}
	return p, nil
}

// filters sets the time and the verification mode a query and a projection share.
func (p *plan) filters(t *Time, verification string, now time.Time) error {
	if t != nil {
		if t.KnownAt != nil {
			return invalid("knownAt is reserved and not supported yet")
		}
		if t.ValidAt != nil {
			p.validAt = t.ValidAt.UnixNano()
			p.past = t.ValidAt.Before(now)
		}
	}
	switch verification {
	case "", Default:
	case VerifiedOnly, IncludeRetired:
		p.mode = verification
	default:
		return invalid("verification %q is not one of %s, %s, %s", verification, Default, VerifiedOnly, IncludeRetired)
	}
	return nil
}

func compileStep(s Step) (step, error) {
	if len(s.Edges) == 0 {
		return step{}, errors.New("no edge kinds")
	}
	mask, err := index.MaskOf(s.Edges...)
	if err != nil {
		return step{}, err
	}
	st := step{mask: mask, depth: s.Depth}
	switch s.Direction {
	case "out":
		st.dir = graphmodel.Out
	case "in":
		st.dir = graphmodel.In
	case "both":
		st.dir = graphmodel.Both
	default:
		return step{}, fmt.Errorf("direction %q is not out, in or both", s.Direction)
	}
	if s.Depth < 1 || s.Depth > MaxDepth {
		return step{}, fmt.Errorf("depth %d is not between 1 and %d", s.Depth, MaxDepth)
	}
	return st, nil
}
