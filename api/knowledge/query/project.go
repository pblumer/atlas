package query

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
)

// A projection is the estate at one altitude, as one person may see it: the nodes of
// the chosen layers and kinds, and the edges between them (ADR-0591 §1). It is what a
// view opens on, where a query walks from start nodes.
//
// What the caller may not see never shapes it, more strictly than a walk: a hidden
// node is left out and is counted nowhere, not even in a cluster's size, and an edge
// is drawn only when both its ends and its statement are visible. There are no
// restricted placeholders, because a projection does not walk anywhere; it draws
// what it may.
//
// Above ProjectionBudget visible nodes it answers clusters instead: one per
// application, and one per kind for the nodes of no application, each with its nodes
// by kind, the visible edges between them counted, and the nodes of no application
// named with the applications their edges join (ADR-draft-atlas-graph-estate-map
// §1). A projection that cannot fit even so is refused with
// ErrProjectionTooLarge.

// ProjectionBudget is the most nodes a projection draws whole: the starmap's budget
// (ADR-0211 §7), so the successor view meets the bar it is measured against.
const ProjectionBudget = 400

// MaxApplications is the most applications a projection may be scoped to.
const MaxApplications = MaxStarts

// projectionBatch is how many nodes or statements one authorization batch decides.
const projectionBatch = 512

// ErrProjectionTooLarge: the visible nodes fall into more clusters than the budget.
// The message names the filters that narrow it.
var ErrProjectionTooLarge = errors.New("query: projection too large")

// Projection asks for the estate at one altitude.
type Projection struct {
	// Layers are the node layers drawn: derived, modeled and asserted. None draws
	// the derived layer. Observed is no layer of nodes: numbers are properties.
	Layers []string `json:"layers,omitempty"`
	// Kinds keeps these node kinds, which must belong to the layers. None keeps
	// every kind of the layers but assertion, whose statements are drawn as edges.
	Kinds []string `json:"kinds,omitempty"`
	// Applications scopes the projection to these application keys: their nodes,
	// and the nodes of no application that their visible edges reach. None draws
	// every application.
	Applications []string `json:"applications,omitempty"`
	Time         *Time    `json:"time,omitempty"`
	// Verification is one of Default (also ""), VerifiedOnly and IncludeRetired.
	Verification string `json:"verification,omitempty"`
}

// ProjectionAnswer is a projection's answer: the nodes and edges, or, when they are
// more than ProjectionBudget, the clusters that stand for them.
type ProjectionAnswer struct {
	Nodes []ProjectedNode `json:"nodes"`
	Edges []Via           `json:"edges"`
	// Clustered says the nodes were too many to draw, and Clusters stand for them.
	Clustered    bool          `json:"clustered"`
	Clusters     []Cluster     `json:"clusters"`
	ClusterEdges []ClusterEdge `json:"clusterEdges"`
	// Linked names, in a clustered answer, every visible node of no application
	// that a drawn edge joins to an application cluster, with those clusters
	// (ADR-draft-atlas-graph-estate-map §1).
	Linked []LinkedNode `json:"linked"`
	// IndexBuiltAt is when the snapshot the projection read was built.
	IndexBuiltAt time.Time `json:"indexBuiltAt"`

	processes map[string][]string // a clustered answer's visible processes, by cluster
}

// ClusterProcesses returns, for a clustered answer, the visible processes of each
// application cluster in id order, from which its observed numbers are summed. It
// is nil for an answer drawn whole, and not part of the answer's JSON.
func (a ProjectionAnswer) ClusterProcesses() map[string][]string { return a.processes }

// ProjectedNode is one drawn node.
type ProjectedNode struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Layer string `json:"layer"`
	State string `json:"state"`
	// Label is the name its owner gave it, when it gave one.
	Label string `json:"label,omitempty"`
	// ElementType is an activity's BPMN element type, such as "userTask"
	// (ADR-0597).
	ElementType string `json:"elementType,omitempty"`
	// Current marks a node of a layer with no history in an answer as of a past
	// time: it is as of now, not as of validAt (ADR-0589 §4).
	Current bool `json:"current,omitempty"`
}

// Cluster stands for the visible nodes of one application, or of one kind that
// belongs to no application.
type Cluster struct {
	ID   string `json:"id"` // cluster:application/<key> or cluster:kind/<kind>
	By   string `json:"by"` // "application" or "kind"
	Key  string `json:"key"`
	Size int    `json:"size"` // visible nodes only
	// Kinds counts the cluster's visible nodes by kind; they add up to Size.
	Kinds map[string]int `json:"kinds"`
}

// LinkedNode is a visible node of no application that a drawn edge joins to one or
// more application clusters.
type LinkedNode struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label,omitempty"`
	// Clusters are the application clusters it is joined to, in id order.
	Clusters []string `json:"clusters"`
}

// ClusterEdge counts the visible edges from one cluster to another.
type ClusterEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Edges int    `json:"edges"`
}

type projectionPlan struct {
	plan
	kinds map[string]bool
	mask  index.Mask
	apps  map[string]bool // nil draws every application
}

var nodeLayers = map[string]graphmodel.Layer{
	string(graphmodel.Derived): graphmodel.Derived, string(graphmodel.Modeled): graphmodel.Modeled,
	string(graphmodel.Asserted): graphmodel.Asserted,
}

// compileProjection validates pr against the catalogue.
func compileProjection(pr Projection, now time.Time) (*projectionPlan, error) {
	p := &projectionPlan{plan: plan{validAt: now.UnixNano(), mode: Default}, kinds: map[string]bool{}}
	drawn := map[graphmodel.Layer]bool{}
	for _, l := range pr.Layers {
		layer, ok := nodeLayers[l]
		if !ok {
			return nil, invalid("layer %q is not one of derived, modeled and asserted; observed numbers are properties of nodes, not nodes", l)
		}
		drawn[layer] = true
	}
	if len(drawn) == 0 {
		drawn[graphmodel.Derived] = true
	}
	for _, k := range pr.Kinds {
		kind, ok := graphmodel.KindOf(k)
		if !ok {
			return nil, invalid("kind %q is not declared", k)
		}
		if !drawn[kind.Layer] {
			return nil, invalid("kind %q is of the %s layer, which is not drawn", k, kind.Layer)
		}
		p.kinds[k] = true
	}
	if len(pr.Kinds) == 0 {
		// The estate view draws a landscape: activities only when asked for by kind,
		// since they are several times the processes (ADR-0597 §4).
		for _, k := range graphmodel.Kinds() {
			p.kinds[k.Name] = drawn[k.Layer] && k.Name != "assertion" && k.Name != "activity"
		}
	}
	var edges []string
	for _, e := range graphmodel.EdgeKinds() {
		if drawn[e.Layer] {
			edges = append(edges, e.Name)
		}
	}
	p.mask, _ = index.MaskOf(edges...) // every name comes from the catalogue
	if len(pr.Applications) > MaxApplications {
		return nil, invalid("at most %d applications", MaxApplications)
	}
	for _, a := range pr.Applications {
		if _, err := graphmodel.New("application", a); err != nil {
			return nil, invalid("application %q: %v", a, err)
		}
		if p.apps == nil {
			p.apps = map[string]bool{}
		}
		p.apps[a] = true
	}
	if err := p.filters(pr.Time, pr.Verification, now); err != nil {
		return nil, err
	}
	return p, nil
}

// applicationOf is the application a node belongs to, for the kinds whose identity
// names one.
func applicationOf(id graphmodel.ID) (string, bool) {
	switch id.Kind() {
	case "application", "process", "definition", "class", "activity":
		return id.Parts()[0], true
	}
	return "", false
}

// A node's place in one projection.
const (
	outside uint8 = iota
	core          // visible, and of a drawn application or of all of them
	side          // visible, of no application, in a scoped projection: drawn once joined
	joined        // a side node a drawn edge reaches
)

type projection struct {
	ctx  context.Context
	pin  *index.Pin
	who  *httpapi.Principal
	az   objectauth.Authorizer
	p    *projectionPlan
	role map[index.Ref]uint8
	core []index.Ref // in ref order
	side []index.Ref // in ref order
}

type candidate struct {
	from index.Ref
	e    index.Edge
}

// oneLinePerTarget folds the relationships one process has to one target, one per
// element, into one line without an element: the estate view is a landscape, and a
// line per element would only thicken it (ADR-0595).
func oneLinePerTarget(cands []candidate) []candidate {
	type line struct {
		from, other index.Ref
		out         bool
		kind        string
		stmt        native.ID
	}
	seen := map[line]bool{}
	out := cands[:0:0]
	for _, c := range cands {
		k := line{c.from, c.e.Other, c.e.Out, c.e.Kind, c.e.Assertion}
		if seen[k] {
			continue
		}
		seen[k] = true
		c.e.Element, c.e.ElementType = "", ""
		out = append(out, c)
	}
	return out
}

// Project answers pr for who over pin. It returns ErrInvalid,
// ErrProjectionTooLarge or ErrAuthorization (wrapped), or the context's error.
func (e *Engine) Project(ctx context.Context, pin *index.Pin, who *httpapi.Principal, pr Projection) (ProjectionAnswer, error) {
	pp, err := compileProjection(pr, e.now())
	if err != nil {
		return ProjectionAnswer{}, err
	}
	x := &projection{ctx: ctx, pin: pin, who: who, az: e.az, p: pp, role: map[index.Ref]uint8{}}
	if err := x.nodes(); err != nil {
		return ProjectionAnswer{}, err
	}
	edges, err := x.edges()
	if err != nil {
		return ProjectionAnswer{}, err
	}
	return x.answer(edges)
}

// nodes decides every node of the drawn kinds and applications, in batches.
func (x *projection) nodes() error {
	var refs []index.Ref
	var objs []objectauth.Object
	flush := func() error {
		dec, err := x.decide(objs)
		if err != nil {
			return err
		}
		for i, r := range refs {
			if !dec[i] {
				continue
			}
			id, _ := x.pin.Node(r)
			if _, has := applicationOf(id); has || x.p.apps == nil {
				x.role[r] = core
				x.core = append(x.core, r)
			} else {
				x.role[r] = side
				x.side = append(x.side, r)
			}
		}
		refs, objs = refs[:0], objs[:0]
		return nil
	}
	for i := range x.pin.Len() {
		r := index.Ref(i)
		id, _ := x.pin.Node(r)
		if !x.p.kinds[id.Kind()] {
			continue
		}
		if app, has := applicationOf(id); has && x.p.apps != nil && !x.p.apps[app] {
			continue
		}
		refs = append(refs, r)
		objs = append(objs, object(id))
		if len(refs) == projectionBatch {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

// edges collects the drawn edges: those between core nodes, and in a scoped
// projection those that join a side node to a core node, and then those between
// the side nodes so joined.
func (x *projection) edges() ([]candidate, error) {
	var cands []candidate
	for _, r := range x.core {
		x.pin.Neighbours(r, graphmodel.Out, x.p.mask, func(e index.Edge) bool {
			if role := x.role[e.Other]; (role == core || role == side) && x.p.admits(e) {
				cands = append(cands, candidate{r, e})
			}
			return true
		})
		if x.p.apps != nil {
			x.pin.Neighbours(r, graphmodel.In, x.p.mask, func(e index.Edge) bool {
				if x.role[e.Other] == side && x.p.admits(e) {
					cands = append(cands, candidate{r, e})
				}
				return true
			})
		}
	}
	drawn, err := x.visibleStatements(cands)
	if err != nil || x.p.apps == nil {
		return drawn, err
	}
	for _, c := range drawn {
		if x.role[c.e.Other] == side {
			x.role[c.e.Other] = joined
		}
	}
	var among []candidate
	for _, r := range x.side {
		if x.role[r] != joined {
			continue
		}
		x.pin.Neighbours(r, graphmodel.Out, x.p.mask, func(e index.Edge) bool {
			if x.role[e.Other] == joined && x.p.admits(e) {
				among = append(among, candidate{r, e})
			}
			return true
		})
	}
	more, err := x.visibleStatements(among)
	return append(drawn, more...), err
}

// visibleStatements keeps the candidates whose statement, if they have one, the
// caller may see. Each statement is decided once.
func (x *projection) visibleStatements(cands []candidate) ([]candidate, error) {
	seen := map[native.ID]bool{}
	var ids []native.ID
	var objs []objectauth.Object
	for _, c := range cands {
		if a := c.e.Assertion; !a.IsZero() && !seen[a] {
			seen[a] = true
			ids = append(ids, a)
			objs = append(objs, objectauth.Object{Kind: "assertion", ID: a.String()})
		}
	}
	visible := map[native.ID]bool{}
	for start := 0; start < len(objs); start += projectionBatch {
		end := min(start+projectionBatch, len(objs))
		dec, err := x.decide(objs[start:end])
		if err != nil {
			return nil, err
		}
		for i, ok := range dec {
			visible[ids[start+i]] = ok
		}
	}
	out := cands[:0]
	for _, c := range cands {
		if c.e.Assertion.IsZero() || visible[c.e.Assertion] {
			out = append(out, c)
		}
	}
	return out, nil
}

// decide asks the authorizer once for objs.
func (x *projection) decide(objs []objectauth.Object) ([]bool, error) {
	if err := x.ctx.Err(); err != nil {
		return nil, err
	}
	dec := make([]objectauth.Decision, len(objs))
	if len(objs) > 0 {
		if err := objectauth.Check(x.ctx, x.az, x.who, objectauth.See, objs, dec); err != nil {
			return nil, wrapAuth(err)
		}
	}
	out := make([]bool, len(objs))
	for i, d := range dec {
		out[i] = d.Allowed()
	}
	return out, nil
}

// answer renders the drawn nodes and edges, or their clusters.
func (x *projection) answer(edges []candidate) (ProjectionAnswer, error) {
	a := ProjectionAnswer{Nodes: []ProjectedNode{}, Edges: []Via{}, Clusters: []Cluster{}, ClusterEdges: []ClusterEdge{},
		Linked: []LinkedNode{}, IndexBuiltAt: x.pin.BuiltAt()}
	edges = oneLinePerTarget(edges)
	drawn := slices.Clone(x.core)
	for _, r := range x.side {
		if x.role[r] == joined {
			drawn = append(drawn, r)
		}
	}
	slices.Sort(drawn)
	if len(drawn) <= ProjectionBudget {
		for _, r := range drawn {
			id, state := x.pin.Node(r)
			layer := layers[id.Kind()]
			a.Nodes = append(a.Nodes, ProjectedNode{ID: id.String(), Kind: id.Kind(), Layer: string(layer), State: state.String(), ElementType: x.pin.ElementType(r),
				Label: x.pin.Label(r), Current: x.p.past && layer != graphmodel.Asserted})
		}
		for _, c := range edges {
			a.Edges = append(a.Edges, viaOf(x.pin, c.from, c.e, x.p.past))
		}
		return a, nil
	}
	a.Clustered = true
	a.processes = map[string][]string{}
	of := map[index.Ref]string{}
	sizes := map[string]*Cluster{}
	for _, r := range drawn {
		id, _ := x.pin.Node(r)
		c := Cluster{By: "kind", Key: id.Kind()}
		if app, has := applicationOf(id); has {
			c = Cluster{By: "application", Key: app}
		}
		c.ID = "cluster:" + c.By + "/" + c.Key
		if sizes[c.ID] == nil {
			c.Kinds = map[string]int{}
			sizes[c.ID] = &c
		}
		sizes[c.ID].Size++
		sizes[c.ID].Kinds[id.Kind()]++
		if id.Kind() == "process" {
			a.processes[c.ID] = append(a.processes[c.ID], id.String())
		}
		of[r] = c.ID
	}
	if len(sizes) > ProjectionBudget {
		return ProjectionAnswer{}, fmt.Errorf("%w: the %d nodes you may see fall into %d clusters, more than %d; narrow it with applications or kinds",
			ErrProjectionTooLarge, len(drawn), len(sizes), ProjectionBudget)
	}
	for _, c := range sizes {
		a.Clusters = append(a.Clusters, *c)
	}
	slices.SortFunc(a.Clusters, func(p, q Cluster) int { return strings.Compare(p.ID, q.ID) })
	counts := map[[2]string]int{}
	linked := map[index.Ref]map[string]bool{}
	for _, c := range edges {
		from, to := of[c.from], of[c.e.Other]
		if !c.e.Out {
			from, to = to, from
		}
		if from != to {
			counts[[2]string{from, to}]++
		}
		for _, end := range [2][2]index.Ref{{c.from, c.e.Other}, {c.e.Other, c.from}} {
			if sizes[of[end[0]]].By == "kind" && sizes[of[end[1]]].By == "application" {
				if linked[end[0]] == nil {
					linked[end[0]] = map[string]bool{}
				}
				linked[end[0]][of[end[1]]] = true
			}
		}
	}
	for r, apps := range linked {
		id, _ := x.pin.Node(r)
		n := LinkedNode{ID: id.String(), Kind: id.Kind(), Label: x.pin.Label(r)}
		for c := range apps {
			n.Clusters = append(n.Clusters, c)
		}
		slices.Sort(n.Clusters)
		a.Linked = append(a.Linked, n)
	}
	slices.SortFunc(a.Linked, func(p, q LinkedNode) int { return strings.Compare(p.ID, q.ID) })
	for k, n := range counts {
		a.ClusterEdges = append(a.ClusterEdges, ClusterEdge{From: k[0], To: k[1], Edges: n})
	}
	slices.SortFunc(a.ClusterEdges, func(p, q ClusterEdge) int {
		if c := strings.Compare(p.From, q.From); c != 0 {
			return c
		}
		return strings.Compare(p.To, q.To)
	})
	return a, nil
}
