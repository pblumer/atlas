// Package objectauth answers one question for the knowledge engine: may this
// principal take this action on these objects (ADR-0587 §1)?
//
// It is the interface only. The adapters that answer it delegate to the rule of
// the area that owns each object — sharing scopes for projects and artifacts
// (ADR-0071, ADR-0278), instance visibility (ADR-0275), a machine credential's
// reach (ADR-0410) — and never invent a new one (ADR-0420). They land in later
// slices; until then nothing is wired to this package.
//
// It fails closed. The zero [Decision] is [Deny]; [Check], the only entry point
// callers use, clears the answers before asking, denies the whole batch on any
// error, and never asks on behalf of nobody. An installation may add a policy
// decision point (the authz package, ADR-0475) with [Intersect], which can only
// take permits away.
//
// It is batched. A traversal asks once per frontier, not once per node, so the
// cost of authorizing a walk grows with its steps, not with its N+1 store reads
// (AKE1S F3).
//
// How a denial is shown is the caller's business: an object addressed directly
// answers 404, an object reached by an edge becomes a restricted placeholder and
// the walk stops there (ADR-0420 §8 as amended, ADR-0587 §2).
package objectauth

import (
	"context"
	"errors"
	"fmt"

	"github.com/pblumer/atlas/api/httpapi"
)

// Action is what the principal wants to do with an object.
type Action uint8

const (
	// See is reading an object or reaching it in a walk.
	See Action = iota + 1
	// Assert is a person writing an asserted statement about the object.
	Assert
	// Propose is an agent writing a hypothesized statement for its caller.
	Propose
	// Verify is completing the verification task for a statement.
	Verify
	// ExtendOntology is proposing or verifying an installation's ontology change.
	ExtendOntology
)

func (a Action) String() string {
	switch a {
	case See:
		return "see"
	case Assert:
		return "assert"
	case Propose:
		return "propose"
	case Verify:
		return "verify"
	case ExtendOntology:
		return "extend-ontology"
	}
	return fmt.Sprintf("action(%d)", uint8(a))
}

func (a Action) known() bool { return a >= See && a <= ExtendOntology }

// Object names one object by its canonical identity (ADR-0586 §1): Kind is the
// kind ("process", "assertion", …) and ID the identity without the kind prefix.
type Object struct {
	Kind string
	ID   string
}

// Decision is the answer for one object.
type Decision uint8

const (
	// Deny is the zero value: anything not explicitly allowed is denied.
	Deny Decision = iota
	// Allow lets the action happen.
	Allow
)

// Allowed is the only question a caller asks of a Decision.
func (d Decision) Allowed() bool { return d == Allow }

func (d Decision) String() string {
	if d == Allow {
		return "Allow"
	}
	return "Deny"
}

// Authorizer decides one action for a batch of objects.
//
// Decide writes one answer per object into out, which has len(objs) and arrives
// all Deny. It leaves an object Deny unless it is sure. A returned error means
// the caller treats every answer as Deny, whatever was written. Implementations
// must not keep objs or out after returning.
//
// Callers do not call Decide directly: they call [Check], which enforces the
// fail-closed contract around it.
type Authorizer interface {
	Decide(ctx context.Context, p *httpapi.Principal, a Action, objs []Object, out []Decision) error
}

// Errors [Check] reports when it refuses to ask.
var (
	ErrNoAuthorizer  = errors.New("objectauth: no authorizer")
	ErrUnknownAction = errors.New("objectauth: unknown action")
	ErrOutLength     = errors.New("objectauth: len(out) differs from len(objs)")
)

// Check asks az whether p may take action a on each of objs, and writes the
// answers into out. Every path that is not a clean answer leaves out all Deny:
// a nil principal (without asking), a nil authorizer, an unknown action, a
// mismatched out, a cancelled context, or an error from az.
func Check(ctx context.Context, az Authorizer, p *httpapi.Principal, a Action, objs []Object, out []Decision) error {
	clear(out)
	switch {
	case len(out) != len(objs):
		return ErrOutLength
	case len(objs) == 0, p == nil:
		return nil
	case az == nil:
		return ErrNoAuthorizer
	case !a.known():
		return ErrUnknownAction
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := az.Decide(ctx, p, a, objs, out); err != nil {
		clear(out)
		return err
	}
	return nil
}

// Intersect allows an object only when every one of azs allows it. It is how a
// policy decision point is added behind the owner's rule: it can take a permit
// away and never grant one. Intersect of nothing denies everything.
func Intersect(azs ...Authorizer) Authorizer { return intersect(azs) }

type intersect []Authorizer

func (in intersect) Decide(ctx context.Context, p *httpapi.Principal, a Action, objs []Object, out []Decision) error {
	if len(in) == 0 {
		return nil
	}
	if err := Check(ctx, in[0], p, a, objs, out); err != nil {
		return err
	}
	if len(in) == 1 {
		return nil
	}
	tmp := make([]Decision, len(objs))
	for _, az := range in[1:] {
		if err := Check(ctx, az, p, a, objs, tmp); err != nil {
			return err
		}
		for i := range out {
			if !tmp[i].Allowed() {
				out[i] = Deny
			}
		}
	}
	return nil
}

// ByKind routes each object to the authorizer of its kind, asking each one once
// per batch with that kind's objects in their original order. An object whose
// kind has no authorizer is denied. An error from any kind denies the whole batch.
func ByKind(m map[string]Authorizer) Authorizer { return byKind(m) }

type byKind map[string]Authorizer

func (bk byKind) Decide(ctx context.Context, p *httpapi.Principal, a Action, objs []Object, out []Decision) error {
	// Fast path: a frontier is usually of one kind.
	first := objs[0].Kind
	same := true
	for i := 1; i < len(objs); i++ {
		if objs[i].Kind != first {
			same = false
			break
		}
	}
	if same {
		az, ok := bk[first]
		if !ok {
			return nil
		}
		return Check(ctx, az, p, a, objs, out)
	}

	groups := make(map[string][]int, len(bk))
	for i, o := range objs {
		if _, ok := bk[o.Kind]; ok {
			groups[o.Kind] = append(groups[o.Kind], i)
		}
	}
	for kind, idx := range groups {
		sub := make([]Object, len(idx))
		for j, i := range idx {
			sub[j] = objs[i]
		}
		ans := make([]Decision, len(idx))
		if err := Check(ctx, bk[kind], p, a, sub, ans); err != nil {
			return err
		}
		for j, i := range idx {
			out[i] = ans[j]
		}
	}
	return nil
}
