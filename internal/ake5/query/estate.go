package query

import (
	"context"
	"fmt"
	"math/rand"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/objectauth"
	"github.com/pblumer/atlas/internal/ake2/fed"
)

// Estate is a seeded estate: AKE1S/AKE2's resolved graph (modeled and derived
// layers) plus an asserted layer of policies and sources, with the edge
// attributes ADR-0586 gives asserted facts.
type Estate struct {
	Nodes []Node
	Edges []Edge
	Kinds []string
	EKind []string
	// ByKind lists node ordinals per kind name, for picking starts.
	ByKind map[string][]int32
}

// Words name nodes, so search has realistic tokens.
var Words = []string{"payroll", "invoice", "order", "customer", "claims", "billing", "onboarding", "audit",
	"shipping", "pricing", "contract", "ledger", "refund", "identity", "inventory", "procurement",
	"retention", "privacy", "security", "travel", "expense", "vendor", "support", "release"}

// Generate builds an estate of about n nodes (seed fixed per call).
func Generate(n int, seed int64) *Estate {
	g, _ := fed.Resolve(fed.Synth{Nodes: n, Seed: seed}.Sources())
	r := rand.New(rand.NewSource(seed + 7))
	e := &Estate{ByKind: map[string][]int32{}}
	kindIx := map[string]uint8{}
	for _, k := range fed.Catalogue {
		kindIx[k.Name] = uint8(len(e.Kinds))
		e.Kinds = append(e.Kinds, k.Name)
	}
	ekIx := map[string]uint8{}
	for _, k := range fed.Edges {
		ekIx[k.Name] = uint8(len(e.EKind))
		e.EKind = append(e.EKind, k.Name)
	}
	name := func() string {
		return Words[r.Intn(len(Words))] + " " + Words[r.Intn(len(Words))]
	}
	add := func(id, kind, project string) int32 {
		v := int32(len(e.Nodes))
		e.Nodes = append(e.Nodes, Node{ID: id, Kind: kindIx[kind], Name: name(), Project: project})
		e.ByKind[kind] = append(e.ByKind[kind], v)
		return v
	}
	// Federated layers. A process is filed under its application's project, as
	// ADR-0071 files a deployment; everything else is spread over 100 projects.
	for i, nd := range g.Nodes {
		add(nd.ID, nd.Kind, fmt.Sprintf("prj_%d", (i*7919)%100))
	}
	contains := ekIx["contains"]
	for _, ed := range g.Edges {
		k := ekIx[ed.Kind]
		if k == contains {
			e.Nodes[ed.To].Project = e.Nodes[ed.From].Project
		}
		e.Edges = append(e.Edges, Edge{From: ed.From, To: ed.To, Kind: k, ValidTo: Open})
	}
	// Asserted layer: one source per 1,000 nodes, policies at 2 % of the estate,
	// each derived from a source and governing 1–4 capabilities or processes.
	caps, procs := e.ByKind["capability"], e.ByKind["process"]
	nSources := max(1, n/1000)
	sources := make([]int32, nSources)
	for i := range sources {
		sources[i] = add(fmt.Sprintf("source:s%d", i), "source", fmt.Sprintf("prj_%d", i%100))
	}
	recorded := int64(0)
	nPolicies := max(1, n*2/100)
	for i := 0; i < nPolicies; i++ {
		p := add(fmt.Sprintf("policy:%d", i), "policy", fmt.Sprintf("prj_%d", r.Intn(100)))
		recorded += Now / int64(4*nPolicies+1)
		e.Edges = append(e.Edges, Edge{From: p, To: sources[r.Intn(nSources)], Kind: ekIx["derived-from"],
			Verif: Verified, ValidFrom: 0, ValidTo: Open, Recorded: recorded})
		for k := 1 + r.Intn(4); k > 0; k-- {
			to := caps[r.Intn(len(caps))]
			if r.Float64() < 0.3 {
				to = procs[r.Intn(len(procs))]
			}
			ed := Edge{From: p, To: to, Kind: ekIx["governs"], ValidFrom: r.Int63n(Now), ValidTo: Open, Recorded: recorded}
			if r.Float64() < 0.3 {
				ed.ValidTo = ed.ValidFrom + 1 + r.Int63n(Now/5)
			}
			switch x := r.Float64(); {
			case x < 0.55:
				ed.Verif = Verified
			case x < 0.80:
				ed.Verif = Unverified
			case x < 0.85:
				ed.Verif = Disputed
			case x < 0.90:
				ed.Verif = Rejected
			default:
				ed.Verif = Superseded
				ed.SupersededAt = recorded + 1 + r.Int63n(Now-recorded)
			}
			e.Edges = append(e.Edges, ed)
		}
	}
	return e
}

// Mask returns the bitmask of the named edge kinds.
func (e *Estate) Mask(names ...string) uint32 {
	var m uint32
	for _, n := range names {
		for i, k := range e.EKind {
			if k == n {
				m |= 1 << i
			}
		}
	}
	return m
}

// KindMask returns the bitmask of the named node kinds.
func (e *Estate) KindMask(names ...string) uint32 {
	var m uint32
	for _, n := range names {
		for i, k := range e.Kinds {
			if k == n {
				m |= 1 << i
			}
		}
	}
	return m
}

// Scope stands in for an adapter over ADR-0071's sharing scopes, as
// api/objectauth/bench_test.go does: each object is filed into a project, and a
// caller sees it when the project is public, they own it, or one of their groups
// is a member. It reads in-memory maps only.
type Scope struct {
	ProjectOf map[string]string
	Public    map[string]bool
	Owner     map[string]string
	Members   map[string]map[string]bool
}

// Decide implements objectauth.Authorizer.
func (s *Scope) Decide(_ context.Context, p *httpapi.Principal, _ objectauth.Action, objs []objectauth.Object, out []objectauth.Decision) error {
	for i, o := range objs {
		pr, ok := s.ProjectOf[o.ID]
		if !ok {
			continue
		}
		if s.Public[pr] || s.Owner[pr] == p.UserID {
			out[i] = objectauth.Allow
			continue
		}
		m := s.Members[pr]
		for _, g := range p.GroupIDs {
			if m[g] {
				out[i] = objectauth.Allow
				break
			}
		}
	}
	return nil
}

// NewScope files every node under its project: a quarter of the 100 projects
// are public; grp_ops is a member of a tenth of the rest (so Bob sees about 35 %
// of the estate); grp_platform is a member of all but five (Ops sees 95 %).
func NewScope(e *Estate) *Scope {
	s := &Scope{ProjectOf: make(map[string]string, len(e.Nodes)), Public: map[string]bool{},
		Owner: map[string]string{}, Members: map[string]map[string]bool{}}
	for j := 0; j < 100; j++ {
		pr := fmt.Sprintf("prj_%d", j)
		s.Owner[pr] = fmt.Sprintf("usr_%d", j)
		s.Public[pr] = j%4 == 0
		s.Members[pr] = map[string]bool{}
		if j%10 == 1 {
			s.Members[pr]["grp_ops"] = true
		}
		if j%20 != 19 {
			s.Members[pr]["grp_platform"] = true
		}
	}
	for _, nd := range e.Nodes {
		s.ProjectOf[nd.ID] = nd.Project
	}
	return s
}

// The two principals the measurements use.
var (
	Ops = &httpapi.Principal{UserID: "usr_ops", Roles: []string{"user"}, GroupIDs: []string{"grp_platform"}}
	Bob = &httpapi.Principal{UserID: "usr_bob", Roles: []string{"user"}, GroupIDs: []string{"grp_ops", "grp_finance"}}
)
