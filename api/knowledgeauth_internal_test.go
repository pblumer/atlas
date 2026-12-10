package api

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/objectauth"
	"github.com/pblumer/atlas/model"
)

// knowledgeAuthFixture is a server under authentication with three applications:
// "orders" shared with alice as viewer, "billing" private to bob, and the system
// application, plus a legacy application that has no portable key yet.
func knowledgeAuthFixture(t *testing.T) *Server {
	t.Helper()
	srv := newServerForErrors(t)
	srv.authEnabled = true
	for _, p := range []project{
		{ID: "p-orders", Key: "orders", Name: "Orders", OwnerID: "usr_owner", Visibility: VisibilityShared,
			Members: []projectMember{{Ref: principalRef{Type: PrincipalTypeUser, ID: "usr_alice"}, Role: ScopeRoleViewer}}},
		{ID: "p-billing", Key: "billing", Name: "Billing", OwnerID: "usr_bob"},
		{ID: systemProjectID, Name: "System", OwnerID: systemOwnerID, Protected: true},
		{ID: "p-legacy", Name: "Legacy", OwnerID: "usr_alice"},
	} {
		p.CreatedAt, p.UpdatedAt = 1, 1
		if err := srv.projects.Save(p); err != nil {
			t.Fatalf("seed project %s: %v", p.ID, err)
		}
	}
	return srv
}

var (
	kaAlice    = &httpapi.Principal{UserID: "usr_alice", Roles: []string{RoleUser}}
	kaBob      = &httpapi.Principal{UserID: "usr_bob", Roles: []string{RoleUser}}
	kaAdmin    = &httpapi.Principal{UserID: "usr_admin", Roles: []string{RoleAdmin}}
	kaOperator = &httpapi.Principal{UserID: "usr_op", Roles: []string{RoleOperator}}
	kaModeler  = &httpapi.Principal{UserID: "usr_mod", Roles: []string{RoleModeler}}
	// A machine credential whose reach is the billing application only (ADR-0410).
	kaReachBilling = &httpapi.Principal{UserID: "usr_admin", Roles: []string{RoleAdmin}, Reach: []string{"p-billing"}}
)

func kaDecide(t *testing.T, srv *Server, p *httpapi.Principal, objs ...objectauth.Object) []objectauth.Decision {
	t.Helper()
	out := make([]objectauth.Decision, len(objs))
	if err := objectauth.Check(context.Background(), srv.knowledgeAuthorizer(), p, objectauth.See, objs, out); err != nil {
		t.Fatalf("Check: %v", err)
	}
	return out
}

func obj(kind, id string) objectauth.Object { return objectauth.Object{Kind: kind, ID: id} }

func kaWant(t *testing.T, name string, got []objectauth.Decision, want ...bool) {
	t.Helper()
	for i := range want {
		if got[i].Allowed() != want[i] {
			t.Fatalf("%s: object %d = %v, want allowed=%v (all: %v)", name, i, got[i], want[i], got)
		}
	}
}

// TestKnowledgeAuthApplicationScopedKinds: an application and what lives in it —
// its processes, their definitions and its classes — are visible exactly as the
// application's sharing scope says (ADR-0071, ADR-0278).
func TestKnowledgeAuthApplicationScopedKinds(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	batch := []objectauth.Object{
		obj("application", "orders"),
		obj("process", "orders/Process_Approve"),
		obj("definition", "orders/Process_Approve@3"),
		obj("class", "orders/Order"),
		obj("application", "billing"),
		obj("process", "billing/Process_Invoice"),
		obj("application", "nosuchapp"),
		obj("application", "system"),
		obj("process", "system/Process_Platform"),
		obj("activity", "orders/Process_Approve/Task_Review"), // as its application
		obj("activity", "billing/Process_Invoice/Task_Send"),
	}
	kaWant(t, "alice", kaDecide(t, srv, kaAlice, batch...), true, true, true, true, false, false, false, true, true, true, false)
	kaWant(t, "bob", kaDecide(t, srv, kaBob, batch...), false, false, false, false, true, true, false, true, true, false, true)
	kaWant(t, "admin", kaDecide(t, srv, kaAdmin, batch...), true, true, true, true, true, true, false, true, true, true, true)
	// A reach only takes away, even from an admin (ADR-0410).
	kaWant(t, "reach", kaDecide(t, srv, kaReachBilling, batch...), false, false, false, false, true, true, false, false, false, false, true)
}

// TestKnowledgeAuthRefusesMalformedAndKeylessApplications: an id off its kind's
// grammar is denied, and so is an application that has no portable key yet: no
// canonical id can name it, and guessing the key it would get is how two
// applications end up answering to one name.
func TestKnowledgeAuthRefusesMalformedAndKeylessApplications(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	got := kaDecide(t, srv, kaAdmin,
		obj("process", "orders"),           // no processId
		obj("definition", "orders/P@zero"), // bad version
		obj("application", "a b"),          // space
		obj("application", "legacy"),       // keyless project
		obj("application", "p-legacy"),     // its local id is not its identity
	)
	kaWant(t, "malformed", got, false, false, false, false, false)
}

// TestKnowledgeAuthRegisterKindsAreReadableByAnySignedInIdentity is F6: the register's
// rule, as its routes have it (roleAny) and as the binding resolver's comment says.
func TestKnowledgeAuthRegisterKindsAreReadableByAnySignedInIdentity(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	got := kaDecide(t, srv, kaAlice, obj("capability", "order-capture"), obj("valuestream", "order-to-cash"), obj("stage", "order-to-cash/capture"))
	kaWant(t, "register", got, true, true, true)
	got = kaDecide(t, srv, kaAlice, obj("capability", "Not A Key/"))
	kaWant(t, "malformed register id", got, false)
}

// TestKnowledgeAuthWorkersAndDecisionsFollowTheirRoutes: a worker is read by
// operators, a decision by modelers and operators, and an admin satisfies every
// role, as on their routes (owner decision of 2026-12-08). Anyone else meets a
// restricted placeholder, never more than the routes show.
func TestKnowledgeAuthWorkersAndDecisionsFollowTheirRoutes(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	batch := []objectauth.Object{obj("worker", "io.atlas.http"), obj("decision", "Decision_Discount")}
	kaWant(t, "user", kaDecide(t, srv, kaAlice, batch...), false, false)
	kaWant(t, "operator", kaDecide(t, srv, kaOperator, batch...), true, true)
	kaWant(t, "modeler", kaDecide(t, srv, kaModeler, batch...), false, true)
	kaWant(t, "admin", kaDecide(t, srv, kaAdmin, batch...), true, true)
}

// TestKnowledgeAuthInstancesFollowADR0275 is F5: an instance is visible to a member of
// the application its definition was deployed from, to whoever holds a task on it,
// and to operators — the rule instanceAccessFor applies on every instance route.
func TestKnowledgeAuthInstancesFollowADR0275(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	srv.authEnabled = false // deploy as the harness does, then judge under auth
	x := deployTestHarness{t, srv.Handler()}
	def := handlersDeployAt(t, x, "/api/v1/deployments", handlersDataBPMN)
	srv.authEnabled = true
	srv.do(func() { srv.deployments[def].ProjectID = "p-orders" })
	const inst = uint64(7101)
	handlersSeedInstance(t, srv, inst, def, model.DataObjectValue{Name: "draft", Kind: model.VarNull})

	id := fmt.Sprint(inst)
	kaWant(t, "member", kaDecide(t, srv, kaAlice, obj("instance", id)), true)
	kaWant(t, "stranger", kaDecide(t, srv, kaBob, obj("instance", id)), false)
	kaWant(t, "operator", kaDecide(t, srv, kaOperator, obj("instance", id)), true)
	kaWant(t, "unknown", kaDecide(t, srv, kaAlice, obj("instance", "999999")), false)
	kaWant(t, "malformed", kaDecide(t, srv, kaAlice, obj("instance", "seven")), false)
}

// TestKnowledgeAuthMixedBatchAnswersInInputOrder: one batch of several kinds comes
// back with each answer where its object was.
func TestKnowledgeAuthMixedBatchAnswersInInputOrder(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	got := kaDecide(t, srv, kaAlice,
		obj("worker", "w"), obj("application", "orders"), obj("capability", "c"),
		obj("application", "billing"), obj("assertion", "01890a5d-ac96-774b-bcce-b302099a8057"),
	)
	// A statement the engine does not hold (here there is no engine at all) is
	// denied (ADR-0587 §4).
	kaWant(t, "mixed", got, false, true, true, false, false)
}

// TestKnowledgeAuthFailsClosed: with authentication off nothing is visible (F4,
// ADR-0587 T12); only See is answered, writes having rules of their own; an owner
// store that cannot be read denies the whole batch.
func TestKnowledgeAuthFailsClosed(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	ctx := context.Background()
	az := srv.knowledgeAuthorizer()
	all := []objectauth.Object{obj("application", "orders"), obj("capability", "c"), obj("instance", "1")}
	out := make([]objectauth.Decision, len(all))

	srv.authEnabled = false
	if err := objectauth.Check(ctx, az, kaAdmin, objectauth.See, all, out); err != nil {
		t.Fatal(err)
	}
	kaWant(t, "auth off", out, false, false, false)
	srv.authEnabled = true

	for _, a := range []objectauth.Action{objectauth.Assert, objectauth.Propose, objectauth.Verify, objectauth.ExtendOntology} {
		if err := objectauth.Check(ctx, az, kaAdmin, a, all, out); err != nil {
			t.Fatal(err)
		}
		kaWant(t, a.String(), out, false, false, false)
	}

	srv.projects = brokenStore(newProjectStore(filepath.Join(t.TempDir(), "gone")))
	if err := objectauth.Check(ctx, az, kaAdmin, objectauth.See, all, out); err == nil {
		t.Fatal("a broken project store did not fail the batch")
	}
	kaWant(t, "broken store", out, false, false, false)
}

// TestKnowledgeAuthInstanceStoreErrorFailsTheBatch: an instance record that cannot
// be read is an error, not "not visible".
func TestKnowledgeAuthInstanceStoreErrorFailsTheBatch(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	srv.authEnabled = false // deploy as the harness does, then judge under auth
	x := deployTestHarness{t, srv.Handler()}
	def := handlersDeployAt(t, x, "/api/v1/deployments", handlersDataBPMN)
	srv.authEnabled = true
	const inst = uint64(7102)
	handlersSeedInstance(t, srv, inst, def, model.DataObjectValue{Name: "draft", Kind: model.VarNull})
	handlersInject(t, srv, func() error { return srv.store.InjectCorruptProcessInstance(inst) })
	out := make([]objectauth.Decision, 1)
	err := objectauth.Check(context.Background(), srv.knowledgeAuthorizer(), kaAlice, objectauth.See,
		[]objectauth.Object{obj("instance", fmt.Sprint(inst))}, out)
	if err == nil || out[0].Allowed() {
		t.Fatalf("Check = %v, %v; want an error and a denial", err, out[0])
	}
}

// BenchmarkKnowledgeAuthApplications is the per-principal resolution AKE1S left open,
// with authentication on: one batch of 1,000 process objects spread over 1, 10 and
// 100 applications, for a member of a tenth of them (ADR-0587 §9).
func BenchmarkKnowledgeAuthApplications(b *testing.B) {
	for _, apps := range []int{1, 10, 100} {
		b.Run(fmt.Sprintf("apps=%d", apps), func(b *testing.B) {
			srv := newServerForErrors(b)
			srv.authEnabled = true
			for i := 0; i < apps; i++ {
				p := project{ID: fmt.Sprintf("p%d", i), Key: fmt.Sprintf("app-%d", i), OwnerID: "usr_owner", Visibility: VisibilityShared, CreatedAt: 1, UpdatedAt: 1}
				if i%10 == 0 {
					p.Members = []projectMember{{Ref: principalRef{Type: PrincipalTypeUser, ID: "usr_alice"}, Role: ScopeRoleViewer}}
				}
				if err := srv.projects.Save(p); err != nil {
					b.Fatal(err)
				}
			}
			objs := make([]objectauth.Object, 1000)
			for i := range objs {
				objs[i] = obj("process", fmt.Sprintf("app-%d/Process_%d", i%apps, i))
			}
			out := make([]objectauth.Decision, len(objs))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				// An authorizer per request, as the routes build it, so each batch
				// pays for its read of the projects.
				if err := objectauth.Check(context.Background(), srv.knowledgeAuthorizer(), kaAlice, objectauth.See, objs, out); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// One authorizer is one request's (AKE10 PR 14a): it reads the applications once,
// so every batch of a walk decides against that read, and the next request's
// authorizer reads them again, so a revoked membership holds from there.
func TestKnowledgeAuthReadsTheApplicationsOncePerRequest(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	first := srv.knowledgeAuthorizer()
	decide := func(az objectauth.Authorizer) bool {
		out := make([]objectauth.Decision, 1)
		if err := objectauth.Check(context.Background(), az, kaAlice, objectauth.See, []objectauth.Object{obj("process", "orders/Approve")}, out); err != nil {
			t.Fatal(err)
		}
		return out[0].Allowed()
	}
	if !decide(first) {
		t.Fatal("alice, a viewer of orders, does not see its process")
	}
	orders, _, err := srv.projects.Get("p-orders")
	if err != nil {
		t.Fatal(err)
	}
	orders.Members = nil
	if err := srv.projects.Save(orders); err != nil {
		t.Fatal(err)
	}
	if !decide(first) {
		t.Fatal("a later batch of the same request read the applications again")
	}
	if decide(srv.knowledgeAuthorizer()) {
		t.Fatal("the next request does not see the revoked membership")
	}
}

// A request whose read of the applications fails fails every batch, not only the
// first.
func TestKnowledgeAuthKeepsAFailedReadForTheRequest(t *testing.T) {
	srv := knowledgeAuthFixture(t)
	az := srv.knowledgeAuthorizer()
	srv.projects = brokenStore(newProjectStore(filepath.Join(t.TempDir(), "gone")))
	for range 2 {
		out := []objectauth.Decision{objectauth.Allow}
		if err := objectauth.Check(context.Background(), az, kaAlice, objectauth.See, []objectauth.Object{obj("process", "orders/Approve")}, out); err == nil || out[0].Allowed() {
			t.Fatalf("a failed read answered %v, %v", out[0], err)
		}
	}
}
