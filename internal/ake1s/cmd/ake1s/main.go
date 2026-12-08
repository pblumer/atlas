// Command ake1s runs the AKE1S spike against a running atlas server over its HTTP
// API: it federates the mesh, the application registry, the capability register
// and the value streams into one per-request graph and asks the cross-layer
// questions of issue #1823. Research code; see internal/ake1s.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/pblumer/atlas/internal/ake1s"
)

type client struct {
	base, token string
	requests    int
	bytes       int
}

func (c *client) get(path string, v any) error {
	req, err := http.NewRequest("GET", c.base+path, nil)
	if err != nil {
		return err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	c.requests++
	c.bytes += len(body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("GET %s: %s", path, resp.Status)
	}
	return json.Unmarshal(body, v)
}

func main() {
	base := flag.String("server", "http://127.0.0.1:18080", "atlas base URL")
	worker := flag.String("worker", "ucc_entra", "worker for the impact question")
	noApps := flag.Bool("no-apps", false, "skip the application registry, to measure joins on mesh ids alone")
	flag.Parse()
	c := &client{base: *base, token: os.Getenv("ATLAS_TOKEN")}

	t0 := time.Now()
	var src ake1s.Sources
	must(c.get("/api/v1/panorama/mesh", &src.Mesh))
	if !*noApps {
		must(c.get("/api/v1/applications", &src.Apps))
	}
	var capList []struct{ Key string }
	must(c.get("/api/v1/capabilities", &capList))
	for _, k := range capList {
		var d ake1s.CapabilityDoc
		must(c.get("/api/v1/capabilities/"+k.Key, &d))
		src.Capabilities = append(src.Capabilities, d)
	}
	var vsList []struct{ Key string }
	must(c.get("/api/v1/value-streams", &vsList))
	for _, k := range vsList {
		var d ake1s.ValueStreamDoc
		must(c.get("/api/v1/value-streams/"+k.Key, &d))
		src.ValueStreams = append(src.ValueStreams, d)
	}
	fetch := time.Since(t0)

	t1 := time.Now()
	g, j := ake1s.Resolve(src)
	resolve := time.Since(t1)
	nodes, edges := g.Stats()

	fmt.Printf("fetch: %d requests, %d bytes, %v\n", c.requests, c.bytes, fetch.Round(time.Millisecond))
	fmt.Printf("resolve: %v\n", resolve.Round(time.Microsecond))
	fmt.Printf("mesh clustered=%v restricted=%d\n", src.Mesh.Clustered, src.Mesh.Restricted)
	fmt.Printf("nodes: %v\nedges: %v\n", nodes, edges)
	fmt.Printf("joins: %+v\n", j)
	fmt.Printf("findings: %v\n", g.FindingCounts())

	q := ake1s.Query{
		Start: []string{"worker:" + *worker},
		Steps: []ake1s.Step{
			{Edges: []string{"uses"}, In: true, Depth: 1},
			{Edges: []string{"calls"}, In: true, Depth: 3},
			{Edges: []string{"realizes"}, Depth: 1},
			{Edges: []string{"requires"}, In: true, Depth: 3},
			{Edges: []string{"needs"}, In: true, Depth: 1},
		},
		Kinds: []string{"capability", "stage"},
	}
	t2 := time.Now()
	res, err := g.Run(q)
	must(err)
	fmt.Printf("impact of worker:%s (%v): estimate=%d visits=%d stops=%v\n  %v\n",
		*worker, time.Since(t2).Round(time.Microsecond), res.Estimate, res.Visits, res.Stops, res.Nodes)
	fmt.Printf("capabilities without a deployed realization: %v\n", g.UnrealizedCapabilities())
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
