package api

import (
	"context"
	"strings"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

// Visibility of the native store's own objects (ADR-0587 §3, AKE6 §4). It reuses
// ADR-0071's sharing scopes and adds no visibility model of its own.
//
// Every statement is filed into a container: an application ("application:<key>",
// ADR-0586 §1), or, when the container is empty, the ungrouped scope of the person
// it was written by or for, like a draft.
//   - A statement is visible when the caller may see its container, its subject and
//     its object when the object is a node. Its verification history goes with it.
//   - A policy or a source is visible when the caller may see the container of the
//     first statement about it, the one that brought it into being.
// A policy or source no statement is about is unknown, and denied.

// knowledgeAuthDepth bounds how deep one decision may recurse through statements
// about statements. Statements are written after what they name, so there is no
// cycle; the bound is a second line, and past it the answer is Deny.
const knowledgeAuthDepth = 8

type knowledgeDepthKey struct{}

// containerRole is p's scope role over a statement's container, by the rule of
// the scope: an application's members (ADR-0071), or the ungrouped scope's owner.
// A container nothing can resolve, and an ungrouped one without an owner, grant
// nothing.
func (s *Server) containerRole(p *httpapi.Principal, container, owner string, byKey map[string]project) string {
	if container == "" {
		if owner == "" {
			return ""
		}
		return s.ungroupedRoleFor(p, owner)
	}
	key, ok := strings.CutPrefix(container, "application:")
	if proj, found := byKey[key]; ok && found {
		return proj.effectiveRole(p, s.authEnabled)
	}
	return ""
}

// statementOwner is whose ungrouped scope holds an unfiled statement: the person an
// agent acted for, else the person who wrote it.
func statementOwner(a native.Assertion) string {
	if a.ActingFor != "" {
		return a.ActingFor
	}
	return a.By
}

// knowledgeNativeAuth answers for statements, policies and sources. st is the
// store it reads; nil means the engine's.
type knowledgeNativeAuth struct {
	s  *Server
	st nativeRecords
	// projects is the request's read of the applications, and az the authorizer
	// the ends are decided by; nil reads them anew and asks knowledgeAuthz.
	projects *knowledgeProjects
	az       objectauth.Authorizer
}

// nativeNeed is what one native object's visibility rests on.
type nativeNeed struct {
	known     bool
	container string
	owner     string
	ends      []objectauth.Object // a statement's subject and node object
}

func (k knowledgeNativeAuth) Decide(ctx context.Context, p *httpapi.Principal, a objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	if !k.s.knowledgeAnswers(a, out) {
		return nil
	}
	depth, _ := ctx.Value(knowledgeDepthKey{}).(int)
	st := k.st
	switch {
	case depth >= knowledgeAuthDepth:
		return nil
	case st == nil && k.s.knowledge == nil:
		return nil
	case st == nil:
		st = k.s.knowledge.Store()
	}
	needs := make([]nativeNeed, len(objs))
	endsAt := make([]int, len(objs)) // where each object's ends start in ends
	var ends []objectauth.Object
	// An object named twice in a batch is looked up once (AKE10 PR 14a): a policy's
	// statements all name it as their subject, so a batch of 500 of them names it
	// 500 times, and each lookup scans every statement about it.
	looked := make(map[objectauth.Object]int, len(objs))
	for i, o := range objs {
		if j, ok := looked[o]; ok {
			needs[i], endsAt[i] = needs[j], endsAt[j]
			continue
		}
		n, err := nativeNeedOf(st, o)
		if err != nil {
			return err
		}
		looked[o] = i
		needs[i], endsAt[i] = n, len(ends)
		ends = append(ends, n.ends...)
	}
	byKey, err := k.projects.get(k.s)
	if err != nil {
		return err
	}
	// Every statement's ends in one batch, through the whole authorizer: an end may
	// be an owner's object, a policy or another statement.
	az := k.az
	if az == nil {
		az = k.s.knowledgeAuthz()
	}
	seen := make([]objectauth.Decision, len(ends))
	if err := objectauth.Check(context.WithValue(ctx, knowledgeDepthKey{}, depth+1), az, p, objectauth.See, ends, seen); err != nil {
		return err
	}
	for i, n := range needs {
		ok := n.known && scopeRank(k.s.containerRole(p, n.container, n.owner, byKey)) >= scopeRank(ScopeRoleViewer)
		for _, d := range seen[endsAt[i] : endsAt[i]+len(n.ends)] {
			ok = ok && d.Allowed()
		}
		if ok {
			out[i] = objectauth.Allow
		}
	}
	return nil
}

// nativeRecords is what the native adapter reads of the store.
type nativeRecords interface {
	Get(id native.ID) (native.Assertion, bool, error)
	BySubject(subject string) ([]native.ID, error)
}

// nativeNeedOf finds what o's visibility rests on. An object the store does not
// hold, or an id that does not parse, is unknown.
func nativeNeedOf(st nativeRecords, o objectauth.Object) (nativeNeed, error) {
	var first func() ([]native.ID, error)
	switch o.Kind {
	case "assertion":
		id, err := native.ParseID(o.ID)
		if err != nil {
			return nativeNeed{}, nil
		}
		first = func() ([]native.ID, error) { return []native.ID{id}, nil }
	case "policy", "source":
		first = func() ([]native.ID, error) { return st.BySubject(o.Kind + ":" + o.ID) }
	default:
		return nativeNeed{}, nil
	}
	ids, err := first()
	if err != nil || len(ids) == 0 {
		return nativeNeed{}, err
	}
	a, found, err := st.Get(ids[0]) // ids are UUIDv7 in order: the first is the oldest
	if err != nil || !found {
		return nativeNeed{}, err
	}
	n := nativeNeed{known: true, container: a.Container, owner: statementOwner(a)}
	if o.Kind == "assertion" {
		n.ends = append(n.ends, endObject(a.Subject))
		if !a.Literal {
			n.ends = append(n.ends, endObject(a.Object))
		}
	}
	return n, nil
}

// endObject names a statement's end for objectauth. An end without a kind names
// nothing anyone may see.
func endObject(id string) objectauth.Object {
	kind, rest, _ := strings.Cut(id, ":")
	return objectauth.Object{Kind: kind, ID: rest}
}
