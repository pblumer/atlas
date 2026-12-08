package ake1s

import (
	"fmt"
	"strings"
)

// The shapes below are the subset of the existing HTTP responses the spike reads.

// MeshDoc is GET /api/v1/panorama/mesh.
type MeshDoc struct {
	Nodes []struct {
		ID          string `json:"id"`
		Kind        string `json:"kind"`
		Name        string `json:"name"`
		Application string `json:"application"`
		ProcessID   string `json:"processId"`
		Version     int32  `json:"version"`
	} `json:"nodes"`
	Edges []struct {
		From string `json:"from"`
		To   string `json:"to"`
		Kind string `json:"kind"`
	} `json:"edges"`
	Clustered  bool `json:"clustered"`
	Restricted int  `json:"restricted"`
}

// AppDoc is one row of GET /api/v1/applications.
type AppDoc struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}

// CapabilityDoc is GET /api/v1/capabilities/{key}; the list route carries no
// realizations, so the spike reads every record once (N+1 requests).
type CapabilityDoc struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Requires     []string `json:"requires"`
	Realizations []struct {
		Kind           string `json:"kind"`
		ApplicationKey string `json:"applicationKey"`
		ProcessID      string `json:"processId"`
		WorkerRef      string `json:"workerRef"`
	} `json:"realizations"`
}

// ValueStreamDoc is GET /api/v1/value-streams/{key}.
type ValueStreamDoc struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Stages []struct {
		Key          string   `json:"key"`
		Name         string   `json:"name"`
		Capabilities []string `json:"capabilities"`
	} `json:"stages"`
}

// Sources is everything one request resolves from.
type Sources struct {
	Mesh         MeshDoc
	Apps         []AppDoc
	Capabilities []CapabilityDoc
	ValueStreams []ValueStreamDoc
}

// Joins counts how well the surfaces' identities meet.
type Joins struct {
	MeshNodes, CatalogueNodes   int
	AppIDsMapped, AppIDsUnkeyed int // mesh hex id -> portable key
	ProcessVersionsCollapsed    int // deployments folded into one (app, processId)
	RealizationsProcess         int
	RealizationsMatched         int // to a deployed process by (appKey, processId)
	RealizationsByIDOnly        int // would match on processId alone, not with the app key
	RealizationsWorker          int
	WorkerRealizationsMatched   int
	UnresolvedWorkers           int // mesh names a worker that is not configured
	StageRefs, StageRefsMatched int
	RequiresRefs, RequiresMatch int
}

// Resolve builds the per-request graph from the owning surfaces' documents.
func Resolve(src Sources) (*Graph, Joins) {
	g := NewGraph()
	var j Joins
	j.MeshNodes = len(src.Mesh.Nodes)

	appKey := map[string]string{} // mesh "application:<id>" -> portable key
	for _, a := range src.Apps {
		k := a.Key
		if k == "" {
			k = a.ID
			j.AppIDsUnkeyed++
		} else {
			j.AppIDsMapped++
		}
		appKey["application:"+a.ID] = k
	}

	meshToCat := map[string]int32{}
	byProcessID := map[string][]int32{}
	for _, n := range src.Mesh.Nodes {
		var id, kind string
		unresolved := false
		switch {
		case n.Kind == "application":
			kind, id = "application", "application:"+keyOr(appKey, n.ID)
		case n.Kind == "process":
			kind, id = "process", "process:"+keyOr(appKey, n.Application)+"/"+n.ProcessID
			if _, seen := g.Lookup(id); seen {
				j.ProcessVersionsCollapsed++
			}
		case n.Kind == "worker" || n.Kind == "decision":
			kind, id = n.Kind, n.Kind+":"+strings.TrimPrefix(n.ID, n.Kind+":")
		case n.Kind == "restricted":
			kind, id = "restricted", n.ID
		case strings.HasPrefix(n.ID, "unresolved:"):
			// unresolved:<kind>:<name> — the mesh encodes resolution state in the id.
			parts := strings.SplitN(n.ID, ":", 3)
			kind, unresolved = parts[1], true
			if kind == "process" {
				id = "process:?/" + parts[2]
			} else {
				id = kind + ":" + parts[2]
			}
			if kind == "worker" {
				j.UnresolvedWorkers++
			}
		default:
			continue // drafts, targets, catalogues: outside the spike's catalogue
		}
		if _, ok := kindByName(kind); !ok {
			continue
		}
		i := g.Add(Node{ID: id, Kind: kind, Name: n.Name, Restricted: kind == "restricted", Unresolved: unresolved})
		meshToCat[n.ID] = i
		if kind == "process" && !unresolved {
			byProcessID[n.ProcessID] = appendUnique(byProcessID[n.ProcessID], i)
		}
	}
	seenEdge := map[string]bool{}
	for _, e := range src.Mesh.Edges {
		f, ok1 := meshToCat[e.From]
		t, ok2 := meshToCat[e.To]
		if !ok1 || !ok2 {
			continue
		}
		if _, ok := edgeByName(e.Kind); !ok {
			continue
		}
		k := fmt.Sprintf("%d>%d:%s", f, t, e.Kind)
		if seenEdge[k] {
			continue // versions collapsed into one process
		}
		seenEdge[k] = true
		g.Link(f, t, e.Kind)
		if g.Nodes[t].Unresolved {
			g.Findings = append(g.Findings, Finding{"declared-target-missing", g.Nodes[f].ID + " " + e.Kind + " " + g.Nodes[t].ID})
		}
	}

	for _, c := range src.Capabilities {
		ci := g.Add(Node{ID: "capability:" + c.Key, Kind: "capability", Name: c.Name})
		for _, r := range c.Realizations {
			switch r.Kind {
			case "process":
				j.RealizationsProcess++
				pid := "process:" + r.ApplicationKey + "/" + r.ProcessID
				pi, ok := g.Lookup(pid)
				if ok {
					j.RealizationsMatched++
				} else {
					if len(byProcessID[r.ProcessID]) > 0 {
						j.RealizationsByIDOnly++
					}
					pi = g.Add(Node{ID: pid, Kind: "process", Unresolved: true})
					g.Findings = append(g.Findings, Finding{"realization-not-deployed", c.Key + " -> " + pid})
				}
				g.Link(pi, ci, "realizes")
			case "worker":
				j.RealizationsWorker++
				wi, ok := g.Lookup("worker:" + r.WorkerRef)
				if ok && !g.Nodes[wi].Unresolved {
					j.WorkerRealizationsMatched++
				}
				if !ok {
					wi = g.Add(Node{ID: "worker:" + r.WorkerRef, Kind: "worker", Unresolved: true})
				}
				g.Link(wi, ci, "realizes")
			}
		}
	}
	for _, c := range src.Capabilities {
		ci, _ := g.Lookup("capability:" + c.Key)
		for _, req := range c.Requires {
			j.RequiresRefs++
			ri, ok := g.Lookup("capability:" + req)
			if ok {
				j.RequiresMatch++
			} else {
				ri = g.Add(Node{ID: "capability:" + req, Kind: "capability", Unresolved: true})
			}
			g.Link(ci, ri, "requires")
		}
	}
	for _, v := range src.ValueStreams {
		vi := g.Add(Node{ID: "valuestream:" + v.Key, Kind: "valuestream", Name: v.Name})
		for _, s := range v.Stages {
			si := g.Add(Node{ID: "stage:" + v.Key + "/" + s.Key, Kind: "stage", Name: s.Name})
			g.Link(vi, si, "has-stage")
			for _, ck := range s.Capabilities {
				j.StageRefs++
				ci, ok := g.Lookup("capability:" + ck)
				if ok {
					j.StageRefsMatched++
				} else {
					ci = g.Add(Node{ID: "capability:" + ck, Kind: "capability", Unresolved: true})
				}
				g.Link(si, ci, "needs")
			}
		}
	}
	j.CatalogueNodes = len(g.Nodes)
	return g, j
}

func keyOr(m map[string]string, meshID string) string {
	if k, ok := m[meshID]; ok {
		return k
	}
	return strings.TrimPrefix(meshID, "application:")
}

func appendUnique(xs []int32, x int32) []int32 {
	for _, y := range xs {
		if y == x {
			return xs
		}
	}
	return append(xs, x)
}
