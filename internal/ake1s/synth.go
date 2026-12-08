package ake1s

import (
	"fmt"
	"math/rand"
)

// Synth parameters: a seeded estate whose kind mix follows the local example
// (per application ~15 processes, ~2 workers used per process, ~1 capability per
// 3 processes, ~5 stages per value stream). restrictedShare hides that share of
// processes from the caller.
type Synth struct {
	Nodes           int
	Seed            int64
	RestrictedShare float64
}

// Sources builds documents in the shapes Resolve reads, so the synthetic estate
// goes through the same resolution as the real one.
func (s Synth) Sources() Sources {
	r := rand.New(rand.NewSource(s.Seed))
	// Budget the node count across kinds: processes 60%, capabilities 20%,
	// workers 8%, stages 8%, apps 3%, value streams 1%.
	procs := max(1, s.Nodes*60/100)
	caps := max(1, s.Nodes*20/100)
	workers := max(1, s.Nodes*8/100)
	stagesN := max(1, s.Nodes*8/100)
	apps := max(1, s.Nodes*3/100)
	vss := max(1, s.Nodes/100)

	var src Sources
	for a := 0; a < apps; a++ {
		src.Apps = append(src.Apps, AppDoc{ID: fmt.Sprintf("hex%04x", a), Key: fmt.Sprintf("app-%d", a)})
		src.Mesh.Nodes = append(src.Mesh.Nodes, meshNode(fmt.Sprintf("application:hex%04x", a), "application", "", ""))
	}
	for w := 0; w < workers; w++ {
		src.Mesh.Nodes = append(src.Mesh.Nodes, meshNode(fmt.Sprintf("worker:w%d", w), "worker", "", ""))
	}
	procApp := make([]int, procs)
	procID := make([]string, procs)
	for p := 0; p < procs; p++ {
		a := r.Intn(apps)
		procApp[p] = a
		id := fmt.Sprintf("process:%d", p+1)
		kind := "process"
		if r.Float64() < s.RestrictedShare {
			id, kind = fmt.Sprintf("restricted:%d", p+1), "restricted"
		}
		procID[p] = id
		src.Mesh.Nodes = append(src.Mesh.Nodes, meshNode(id, kind, fmt.Sprintf("application:hex%04x", a), fmt.Sprintf("p%d", p)))
		src.Mesh.Edges = append(src.Mesh.Edges, meshEdge(fmt.Sprintf("application:hex%04x", a), id, "contains"))
		for u := 0; u < 2; u++ { // power-law-ish: low worker ids are popular
			w := int(float64(workers) * r.Float64() * r.Float64())
			src.Mesh.Edges = append(src.Mesh.Edges, meshEdge(id, fmt.Sprintf("worker:w%d", w), "uses"))
		}
		if p > 0 && r.Float64() < 0.15 {
			src.Mesh.Edges = append(src.Mesh.Edges, meshEdge(id, procID[r.Intn(p)], "calls"))
		}
	}
	for c := 0; c < caps; c++ {
		doc := CapabilityDoc{Key: fmt.Sprintf("cap-%d", c), Name: fmt.Sprintf("Capability %d", c)}
		for k := 0; k < 3; k++ {
			p := r.Intn(procs)
			doc.Realizations = append(doc.Realizations, struct {
				Kind           string `json:"kind"`
				ApplicationKey string `json:"applicationKey"`
				ProcessID      string `json:"processId"`
				WorkerRef      string `json:"workerRef"`
			}{Kind: "process", ApplicationKey: fmt.Sprintf("app-%d", procApp[p]), ProcessID: fmt.Sprintf("p%d", p)})
		}
		if c > 0 && r.Float64() < 0.3 {
			doc.Requires = []string{fmt.Sprintf("cap-%d", r.Intn(c))}
		}
		src.Capabilities = append(src.Capabilities, doc)
	}
	perVS := max(1, stagesN/vss)
	for v := 0; v < vss; v++ {
		doc := ValueStreamDoc{Key: fmt.Sprintf("vs-%d", v)}
		for st := 0; st < perVS; st++ {
			doc.Stages = append(doc.Stages, struct {
				Key          string   `json:"key"`
				Name         string   `json:"name"`
				Capabilities []string `json:"capabilities"`
			}{Key: fmt.Sprintf("s%d", st), Capabilities: []string{fmt.Sprintf("cap-%d", r.Intn(caps)), fmt.Sprintf("cap-%d", r.Intn(caps))}})
		}
		src.ValueStreams = append(src.ValueStreams, doc)
	}
	return src
}

func meshNode(id, kind, app, pid string) (n struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Application string `json:"application"`
	ProcessID   string `json:"processId"`
	Version     int32  `json:"version"`
}) {
	n.ID, n.Kind, n.Application, n.ProcessID, n.Version = id, kind, app, pid, 1
	return n
}

func meshEdge(from, to, kind string) (e struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}) {
	e.From, e.To, e.Kind = from, to, kind
	return e
}
