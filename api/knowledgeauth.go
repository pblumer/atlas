package api

import (
	"context"
	"slices"
	"strconv"
	"sync"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/objectauth"
)

// knowledgeAuthorizer answers "may this principal see these objects" for every kind
// the server owns, so a knowledge traversal asks the same rule each area's routes
// already apply, and never a new one (ADR-0587 §3, ADR-0420).
//
// It is built per request, and reads the applications once for it (AKE10 PR 14a):
// every batch of the request, whatever the depth of the walk, decides against the
// same read, so a walk costs one read of the projects rather than one per frontier.
// The next request reads them again, so a membership revoked between two requests
// holds from the second (AKE10 §6 "revoked permission"). It must not outlive the
// request it was built for.
//
// It fails closed beyond what objectauth.Check already guarantees:
//   - With authentication off it denies everything. Every object check would pass
//     with no principal to check, so the knowledge engine does not activate then
//     (ADR-0587 T12, baseline F4), and this adapter does not answer as if it had.
//   - It answers See only. Writes are decided by the write routes' own rules
//     (knowledgewrite.go), on top of See.
//   - Kinds held by the native store (policy, source, assertion) follow AKE6 §4
//     (knowledgenativeauth.go).
//
// It reads owner stores through the run loop, so it must not be called on it.
func (s *Server) knowledgeAuthorizer() objectauth.Authorizer {
	projects := &knowledgeProjects{s: s}
	apps := knowledgeAppAuth{s, projects}
	signedIn := knowledgeRoleAuth{s, nil}
	native := &knowledgeNativeAuth{s: s, projects: projects}
	az := objectauth.ByKind(map[string]objectauth.Authorizer{
		// ADR-0071, ADR-0278: an application's sharing scope governs what is in it.
		// This replaces definitionReadable's permit-all for knowledge reads only
		// (baseline F3); the definition listings keep ADR-0447 §5's behaviour.
		"application": apps,
		"process":     apps,
		"definition":  apps,
		"class":       apps,
		"activity":    apps, // as its process (ADR-draft-knowledge-activity-nodes)
		// ADR-0275, as instanceAccessFor applies it on every instance route (F5).
		"instance": knowledgeInstanceAuth{s},
		// The register's rule: any signed-in identity, as its routes have it (roleAny)
		// and as panorama.Catalog says (F6).
		"capability":  signedIn,
		"valuestream": signedIn,
		"stage":       signedIn,
		// As their routes, not wider (owner decision of 2026-12-08): GET /workers is
		// operator, GET /decisions is modeler and the deployed decisions operator.
		"worker":   knowledgeRoleAuth{s, []string{RoleOperator}},
		"decision": knowledgeRoleAuth{s, []string{RoleModeler, RoleOperator}},
		// The native store's own objects (AKE6 §4): their container's scope, and for
		// a statement both its ends.
		"assertion": native,
		"policy":    native,
		"source":    native,
	})
	// A statement's ends are decided by this same authorizer, and so against the
	// same read of the applications.
	native.az = az
	return az
}

// knowledgeProjects is one request's read of the applications by key, made on its
// first use. A nil one reads every time.
type knowledgeProjects struct {
	s     *Server
	once  sync.Once
	byKey map[string]project
	err   error
}

// get answers the applications by key, read through the run loop.
func (r *knowledgeProjects) get(s *Server) (map[string]project, error) {
	read := func() (byKey map[string]project, err error) {
		s.do(func() { byKey, err = s.projectsByKey() })
		return byKey, err
	}
	if r == nil {
		return read()
	}
	r.once.Do(func() { r.byKey, r.err = read() })
	return r.byKey, r.err
}

// knowledgeAnswers reports whether an adapter answers at all for this call: only See,
// and only with authentication on. When it does not, every answer stays Deny.
func (s *Server) knowledgeAnswers(a objectauth.Action, out []objectauth.Decision) bool {
	if a == objectauth.See && s.authEnabled {
		return true
	}
	clear(out)
	return false
}

// knowledgeAppAuth answers for an application and the kinds that live in one, by the
// application's sharing scope. The application is named by its portable key, the
// first part of every one of these identities (semantic model §1).
type knowledgeAppAuth struct {
	s        *Server
	projects *knowledgeProjects
}

func (k knowledgeAppAuth) Decide(_ context.Context, p *httpapi.Principal, a objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	if !k.s.knowledgeAnswers(a, out) {
		return nil
	}
	// One read of the projects per request, whatever the batches (AKE1S F3).
	byKey, err := k.projects.get(k.s)
	if err != nil {
		clear(out)
		return err
	}
	for i, o := range objs {
		out[i] = objectauth.Deny
		id, err := graphmodel.Parse(o.Kind + ":" + o.ID)
		if err != nil {
			continue
		}
		proj, ok := byKey[id.Parts()[0]]
		if ok && scopeRank(proj.effectiveRole(p, true)) >= scopeRank(ScopeRoleViewer) {
			out[i] = objectauth.Allow
		}
	}
	return nil
}

// projectsByKey maps each application's portable key to it. The system application
// has no key and answers to "system" (semantic model §1). An application without a
// key yet is left out: nothing can name it until applicationKeyFor gives it one, and
// a read must not write that key. Must run on the run loop.
func (s *Server) projectsByKey() (map[string]project, error) {
	all, err := s.projects.LoadAll()
	if err != nil {
		return nil, err
	}
	m := make(map[string]project, len(all))
	for _, p := range all {
		switch {
		case p.Key != "":
			m[p.Key] = p
		case p.ID == systemProjectID:
			m[systemProjectID] = p
		}
	}
	return m, nil
}

// knowledgeInstanceAuth answers for a process instance, named by its key, as
// instanceAccessFor does: operators and admins see every instance, anyone else one
// whose application grants them view or on which they hold a task (ADR-0275).
type knowledgeInstanceAuth struct{ s *Server }

func (k knowledgeInstanceAuth) Decide(_ context.Context, p *httpapi.Principal, a objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	if !k.s.knowledgeAnswers(a, out) {
		return nil
	}
	if p.HasRole(RoleOperator) || p.HasRole(RoleAdmin) {
		for i := range out {
			out[i] = objectauth.Allow
		}
		return nil
	}
	var err error
	k.s.do(func() {
		for i, o := range objs {
			out[i] = objectauth.Deny
			key, perr := strconv.ParseUint(o.ID, 10, 64)
			if perr != nil {
				continue
			}
			acc, known, lerr := k.s.instanceAccessOnLoop(p, key)
			if lerr != nil {
				err = lerr
				return
			}
			if known && acc.any() {
				out[i] = objectauth.Allow
			}
		}
	})
	if err != nil {
		clear(out)
	}
	return err
}

// knowledgeRoleAuth answers for kinds whose routes are gated by role alone: any
// signed-in identity when roles is empty, otherwise one of roles or admin, which
// satisfies every role as the route gate has it. A malformed id is denied.
type knowledgeRoleAuth struct {
	s     *Server
	roles []string
}

func (k knowledgeRoleAuth) Decide(_ context.Context, p *httpapi.Principal, a objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	if !k.s.knowledgeAnswers(a, out) {
		return nil
	}
	allowed := len(k.roles) == 0 || p.HasRole(RoleAdmin) || slices.ContainsFunc(k.roles, p.HasRole)
	for i, o := range objs {
		out[i] = objectauth.Deny
		if _, err := graphmodel.Parse(o.Kind + ":" + o.ID); err == nil && allowed {
			out[i] = objectauth.Allow
		}
	}
	return nil
}
