package objectauth_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/objectauth"
)

// scopeRule stands in for an adapter over ADR-0071's sharing scopes: each object
// is filed into a project, and the caller may see it when the project is public,
// they own it, or one of their groups is a member. It reads only in-memory maps,
// as an adapter does once the projects are loaded for the request, so the
// benchmark measures the interface and the per-object rule, not a store.
type scopeRule struct {
	projectOf map[string]string          // object id -> project id
	public    map[string]bool            // project id -> visible to every signed-in caller
	owner     map[string]string          // project id -> owner user id
	members   map[string]map[string]bool // project id -> member group ids
}

func (s *scopeRule) Decide(_ context.Context, p *httpapi.Principal, _ objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	for i, o := range objs {
		pr, ok := s.projectOf[o.ID]
		if !ok {
			continue
		}
		if s.public[pr] || s.owner[pr] == p.UserID {
			out[i] = objectauth.Allow
			continue
		}
		m := s.members[pr]
		for _, g := range p.GroupIDs {
			if m[g] {
				out[i] = objectauth.Allow
				break
			}
		}
	}
	return nil
}

// estate builds n objects spread over 100 projects, a quarter of them public and
// a tenth of the rest shared with the caller's group.
func estate(n int) (*scopeRule, []objectauth.Object) {
	s := &scopeRule{
		projectOf: make(map[string]string, n),
		public:    map[string]bool{},
		owner:     map[string]string{},
		members:   map[string]map[string]bool{},
	}
	for j := 0; j < 100; j++ {
		pr := "prj_" + strconv.Itoa(j)
		s.owner[pr] = "usr_" + strconv.Itoa(j)
		s.public[pr] = j%4 == 0
		s.members[pr] = map[string]bool{"grp_other": true}
		if j%10 == 1 {
			s.members[pr]["grp_ops"] = true
		}
	}
	objs := make([]objectauth.Object, n)
	for i := range objs {
		id := strconv.Itoa(i)
		s.projectOf[id] = "prj_" + strconv.Itoa(i%100)
		kind := "process"
		if i%3 == 0 {
			kind = "worker"
		}
		objs[i] = objectauth.Object{Kind: kind, ID: id}
	}
	return s, objs
}

var bob = &httpapi.Principal{UserID: "usr_bob", Roles: []string{"user"}, GroupIDs: []string{"grp_ops", "grp_finance"}}

// BenchmarkFrontier1000 is one batched decision for a 1,000-object frontier of
// one kind: the cost a walk pays per step. ADR-0587 §9's budget is 22 ms, the
// time AKE1S measured for resolving a whole 10k-node estate.
func BenchmarkFrontier1000(b *testing.B) {
	rule, objs := estate(1000)
	for i := range objs {
		objs[i].Kind = "process"
	}
	az := objectauth.ByKind(map[string]objectauth.Authorizer{"process": rule})
	out := make([]objectauth.Decision, len(objs))
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := objectauth.Check(ctx, az, bob, objectauth.See, objs, out); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkFrontier1000MixedKinds is the same frontier split over two kinds, so
// ByKind has to group and scatter.
func BenchmarkFrontier1000MixedKinds(b *testing.B) {
	rule, objs := estate(1000)
	az := objectauth.ByKind(map[string]objectauth.Authorizer{"process": rule, "worker": rule})
	out := make([]objectauth.Decision, len(objs))
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := objectauth.Check(ctx, az, bob, objectauth.See, objs, out); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkFrontier1000WithPDP adds a second authorizer behind the owner rule, as
// an installation does when it plugs in IAE's policy decision point.
func BenchmarkFrontier1000WithPDP(b *testing.B) {
	rule, objs := estate(1000)
	az := objectauth.Intersect(
		objectauth.ByKind(map[string]objectauth.Authorizer{"process": rule, "worker": rule}),
		&allowAll{},
	)
	out := make([]objectauth.Decision, len(objs))
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := objectauth.Check(ctx, az, bob, objectauth.See, objs, out); err != nil {
			b.Fatal(err)
		}
	}
}
