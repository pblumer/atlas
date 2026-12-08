package objectauth_test

import (
	"context"
	"errors"
	"testing"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/objectauth"
)

var alice = &httpapi.Principal{UserID: "usr_alice", Username: "alice", Roles: []string{"user"}}

// allowAll answers Allow for every object, and counts its calls.
type allowAll struct{ calls int }

func (a *allowAll) Decide(_ context.Context, _ *httpapi.Principal, _ objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	a.calls++
	for i := range objs {
		out[i] = objectauth.Allow
	}
	return nil
}

// allowIDs allows only the listed ids.
type allowIDs map[string]bool

func (a allowIDs) Decide(_ context.Context, _ *httpapi.Principal, _ objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	for i, o := range objs {
		if a[o.ID] {
			out[i] = objectauth.Allow
		}
	}
	return nil
}

// failing allows the first object, then reports an error.
type failing struct{}

func (failing) Decide(_ context.Context, _ *httpapi.Principal, _ objectauth.Action, _ []objectauth.Object, out []objectauth.Decision) error {
	out[0] = objectauth.Allow
	return errors.New("store unreadable")
}

func objs(ids ...string) []objectauth.Object {
	o := make([]objectauth.Object, len(ids))
	for i, id := range ids {
		o[i] = objectauth.Object{Kind: "process", ID: id}
	}
	return o
}

func allDenied(t *testing.T, out []objectauth.Decision) {
	t.Helper()
	for i, d := range out {
		if d != objectauth.Deny {
			t.Fatalf("out[%d] = %v, want Deny", i, d)
		}
	}
}

func TestTheZeroDecisionIsDeny(t *testing.T) {
	var d objectauth.Decision
	if d != objectauth.Deny || d.Allowed() {
		t.Fatalf("zero Decision = %v, Allowed %v; want Deny, false", d, d.Allowed())
	}
}

func TestAnErrorDeniesTheWholeBatch(t *testing.T) {
	out := make([]objectauth.Decision, 3)
	err := objectauth.Check(context.Background(), failing{}, alice, objectauth.See, objs("a", "b", "c"), out)
	if err == nil {
		t.Fatal("Check returned nil error from a failing authorizer")
	}
	allDenied(t, out)
}

func TestNoPrincipalIsDeniedWithoutAsking(t *testing.T) {
	az := &allowAll{}
	out := make([]objectauth.Decision, 2)
	if err := objectauth.Check(context.Background(), az, nil, objectauth.See, objs("a", "b"), out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	allDenied(t, out)
	if az.calls != 0 {
		t.Fatalf("authorizer asked %d times for an anonymous caller", az.calls)
	}
}

func TestNoAuthorizerDeniesEverything(t *testing.T) {
	out := make([]objectauth.Decision, 1)
	if err := objectauth.Check(context.Background(), nil, alice, objectauth.See, objs("a"), out); err == nil {
		t.Fatal("Check with a nil authorizer returned nil error")
	}
	allDenied(t, out)
}

func TestAnUnknownActionIsDenied(t *testing.T) {
	az := &allowAll{}
	out := make([]objectauth.Decision, 1)
	if err := objectauth.Check(context.Background(), az, alice, objectauth.Action(200), objs("a"), out); err == nil {
		t.Fatal("Check with an unknown action returned nil error")
	}
	allDenied(t, out)
}

func TestAMismatchedOutputIsRefused(t *testing.T) {
	out := make([]objectauth.Decision, 1)
	out[0] = objectauth.Allow
	if err := objectauth.Check(context.Background(), &allowAll{}, alice, objectauth.See, objs("a", "b"), out); err == nil {
		t.Fatal("Check with len(out) != len(objs) returned nil error")
	}
	allDenied(t, out)
}

func TestACancelledContextIsDenied(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	az := &allowAll{}
	out := make([]objectauth.Decision, 1)
	if err := objectauth.Check(ctx, az, alice, objectauth.See, objs("a"), out); err == nil {
		t.Fatal("Check with a cancelled context returned nil error")
	}
	allDenied(t, out)
}

func TestStaleAllowsInOutAreCleared(t *testing.T) {
	// A reused buffer from a previous frontier must not leak its permits.
	out := []objectauth.Decision{objectauth.Allow, objectauth.Allow}
	if err := objectauth.Check(context.Background(), allowIDs{"b": true}, alice, objectauth.See, objs("a", "b"), out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if out[0] != objectauth.Deny || out[1] != objectauth.Allow {
		t.Fatalf("out = %v, want [Deny Allow]", out)
	}
}

func TestAnEmptyBatchAsksNobody(t *testing.T) {
	az := &allowAll{}
	if err := objectauth.Check(context.Background(), az, alice, objectauth.See, nil, nil); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if az.calls != 0 {
		t.Fatalf("authorizer asked %d times for an empty batch", az.calls)
	}
}

func TestIntersectOnlyNarrows(t *testing.T) {
	// The owner rule allows a and b; a policy decision point allows b and c.
	// Only b survives: a second authorizer can take away, never add.
	az := objectauth.Intersect(allowIDs{"a": true, "b": true}, allowIDs{"b": true, "c": true})
	out := make([]objectauth.Decision, 3)
	if err := objectauth.Check(context.Background(), az, alice, objectauth.See, objs("a", "b", "c"), out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := []objectauth.Decision{objectauth.Deny, objectauth.Allow, objectauth.Deny}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("out = %v, want %v", out, want)
		}
	}
}

func TestIntersectOfNothingDenies(t *testing.T) {
	out := make([]objectauth.Decision, 1)
	if err := objectauth.Check(context.Background(), objectauth.Intersect(), alice, objectauth.See, objs("a"), out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	allDenied(t, out)
}

func TestIntersectFailsClosedWhenOneFails(t *testing.T) {
	out := make([]objectauth.Decision, 2)
	err := objectauth.Check(context.Background(), objectauth.Intersect(&allowAll{}, failing{}), alice, objectauth.See, objs("a", "b"), out)
	if err == nil {
		t.Fatal("Intersect hid an error")
	}
	allDenied(t, out)
}

func TestByKindRoutesAndDeniesUnknownKinds(t *testing.T) {
	procs := &allowAll{}
	az := objectauth.ByKind(map[string]objectauth.Authorizer{"process": procs})
	in := []objectauth.Object{
		{Kind: "process", ID: "p1"},
		{Kind: "payroll", ID: "x"}, // nobody answers for this kind
		{Kind: "process", ID: "p2"},
	}
	out := make([]objectauth.Decision, len(in))
	if err := objectauth.Check(context.Background(), az, alice, objectauth.See, in, out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := []objectauth.Decision{objectauth.Allow, objectauth.Deny, objectauth.Allow}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("out = %v, want %v", out, want)
		}
	}
	if procs.calls != 1 {
		t.Fatalf("process authorizer asked %d times, want once per batch", procs.calls)
	}
}

func TestByKindKeepsEachObjectsOwnAnswer(t *testing.T) {
	az := objectauth.ByKind(map[string]objectauth.Authorizer{
		"process": allowIDs{"p2": true},
		"worker":  allowIDs{"w1": true},
	})
	in := []objectauth.Object{
		{Kind: "worker", ID: "w1"},
		{Kind: "process", ID: "p1"},
		{Kind: "worker", ID: "w2"},
		{Kind: "process", ID: "p2"},
	}
	out := make([]objectauth.Decision, len(in))
	if err := objectauth.Check(context.Background(), az, alice, objectauth.See, in, out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	want := []objectauth.Decision{objectauth.Allow, objectauth.Deny, objectauth.Deny, objectauth.Allow}
	for i := range want {
		if out[i] != want[i] {
			t.Fatalf("out = %v, want %v", out, want)
		}
	}
}

func TestByKindFailsClosedWhenOneKindFails(t *testing.T) {
	az := objectauth.ByKind(map[string]objectauth.Authorizer{
		"process": &allowAll{},
		"worker":  failing{},
	})
	in := []objectauth.Object{{Kind: "process", ID: "p1"}, {Kind: "worker", ID: "w1"}}
	out := make([]objectauth.Decision, len(in))
	if err := objectauth.Check(context.Background(), az, alice, objectauth.See, in, out); err == nil {
		t.Fatal("ByKind hid an error")
	}
	allDenied(t, out)
}

func TestActionsHaveNames(t *testing.T) {
	for a, want := range map[objectauth.Action]string{
		objectauth.See: "see", objectauth.Assert: "assert", objectauth.Propose: "propose",
		objectauth.Verify: "verify", objectauth.ExtendOntology: "extend-ontology",
	} {
		if got := a.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", a, got, want)
		}
	}
}

func TestAnUnknownActionNamesItsNumber(t *testing.T) {
	if got := objectauth.Action(200).String(); got != "action(200)" {
		t.Fatalf("Action(200).String() = %q, want %q", got, "action(200)")
	}
}

func TestDecisionsHaveNames(t *testing.T) {
	if objectauth.Allow.String() != "Allow" || objectauth.Deny.String() != "Deny" {
		t.Fatalf("names: Allow=%q Deny=%q", objectauth.Allow, objectauth.Deny)
	}
}

func TestIntersectOfOneIsThatOne(t *testing.T) {
	out := make([]objectauth.Decision, 2)
	if err := objectauth.Check(context.Background(), objectauth.Intersect(allowIDs{"b": true}), alice, objectauth.See, objs("a", "b"), out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if out[0] != objectauth.Deny || out[1] != objectauth.Allow {
		t.Fatalf("out = %v, want [Deny Allow]", out)
	}
}

func TestIntersectFailsClosedWhenTheFirstFails(t *testing.T) {
	second := &allowAll{}
	out := make([]objectauth.Decision, 2)
	if err := objectauth.Check(context.Background(), objectauth.Intersect(failing{}, second), alice, objectauth.See, objs("a", "b"), out); err == nil {
		t.Fatal("Intersect hid the first authorizer's error")
	}
	allDenied(t, out)
	if second.calls != 0 {
		t.Fatalf("second authorizer asked %d times after the first failed", second.calls)
	}
}

func TestByKindAsksOnceForAFrontierOfOneKind(t *testing.T) {
	procs := &allowAll{}
	az := objectauth.ByKind(map[string]objectauth.Authorizer{"process": procs})
	out := make([]objectauth.Decision, 3)
	if err := objectauth.Check(context.Background(), az, alice, objectauth.See, objs("a", "b", "c"), out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	for i, d := range out {
		if d != objectauth.Allow {
			t.Fatalf("out[%d] = %v, want Allow", i, d)
		}
	}
	if procs.calls != 1 {
		t.Fatalf("process authorizer asked %d times, want once", procs.calls)
	}
}

func TestByKindDeniesAFrontierOfAnUnknownKind(t *testing.T) {
	az := objectauth.ByKind(map[string]objectauth.Authorizer{"worker": &allowAll{}})
	out := make([]objectauth.Decision, 2)
	if err := objectauth.Check(context.Background(), az, alice, objectauth.See, objs("a", "b"), out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	allDenied(t, out)
}
