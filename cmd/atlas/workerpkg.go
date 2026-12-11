package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/pblumer/atlas/api/importplan"
)

// A package carries the configured Workers its processes name, in worker.json
// (ADR-draft-package-carries-workers): what a Worker is configured as, and the name
// of the vault entry its credential is in — never the secret. The import creates a
// Worker the target lacks switched off, and decides one the target holds otherwise as
// it decides every other artifact, under the ref worker:NAME.

// packageWorkers is the file a package carries its Workers in: at the root of a
// single package, and once at the root of a set.
const packageWorkers = "worker.json"

// exportedWorkers is what GET /api/v1/configured-workers/export answers.
type exportedWorkers struct {
	FormatVersion int               `json:"formatVersion"`
	Workers       []json.RawMessage `json:"workers"`
	Missing       []string          `json:"missing"`
	Withheld      []string          `json:"withheld"`
	names         []string
}

// workerNames are the Workers the manifests' processes name, each once, sorted.
func workerNames(mans ...exportManifest) []string {
	var names []string
	for _, m := range mans {
		for _, n := range m.Needs {
			if n.Kind == "worker" && !slices.Contains(names, n.Name) {
				names = append(names, n.Name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// workers reads the named Workers as a package carries them. No name, no request.
func (c *exportClient) workers(names []string) (exportedWorkers, error) {
	var w exportedWorkers
	if len(names) == 0 {
		return w, nil
	}
	q := url.Values{"name": {strings.Join(names, ",")}}
	if err := c.do(http.MethodGet, "/api/v1/configured-workers/export?"+q.Encode(), nil, &w); err != nil {
		return w, fmt.Errorf("export the workers: %w", err)
	}
	for _, raw := range w.Workers {
		var one struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &one); err != nil {
			return w, err
		}
		w.names = append(w.names, one.Name)
	}
	return w, nil
}

// carried says which Workers worker.json carries, by name.
func (w exportedWorkers) carried() map[string]bool {
	out := map[string]bool{}
	for _, n := range w.names {
		out[n] = true
	}
	return out
}

// files is worker.json, nothing when no Worker is carried.
func (w exportedWorkers) files() ([]sourceEntry, error) {
	if len(w.Workers) == 0 {
		return nil, nil
	}
	data, err := encodeJSON(struct {
		FormatVersion int               `json:"formatVersion"`
		Workers       []json.RawMessage `json:"workers"`
	}{w.FormatVersion, w.Workers})
	if err != nil {
		return nil, err
	}
	return []sourceEntry{{name: packageWorkers, data: data}}, nil
}

// report says what worker.json carries and what it could not.
func (w exportedWorkers) report(out io.Writer) {
	if len(w.names) > 0 {
		fmt.Fprintf(out, "workers: %s in %s, without their secrets; the import creates those the target lacks switched off, and asks before it replaces one it holds otherwise\n",
			strings.Join(w.names, ", "), packageWorkers)
	}
	for _, n := range w.Withheld {
		fmt.Fprintf(out, "  warning: worker %q is named by a process and you may not read its configuration; the package does not carry it\n", n)
	}
}

// --- import --------------------------------------------------------------------

// workersImportBody is what POST /api/v1/configured-workers/import answers.
type workersImportBody struct {
	Artifacts          []importplan.Artifact `json:"artifacts"`
	Created            []string              `json:"created"`
	Updated            []string              `json:"updated"`
	NotWritten         []string              `json:"notWritten"`
	MissingCredentials []string              `json:"missingCredentials"`
}

func (c *importClient) importWorkers(raw []byte, query string) (workersImportBody, error) {
	var res workersImportBody
	err := c.do(http.MethodPost, "/api/v1/configured-workers/import"+query, raw, &res)
	return res, err
}

// planWorkers asks the server how the package's Workers compare with its own. A
// package without worker.json has no Workers to plan.
func (c *importClient) planWorkers(raw []byte) (importPlan, workersImportBody, error) {
	var p importPlan
	if raw == nil {
		return p, workersImportBody{}, nil
	}
	res, err := c.importWorkers(raw, "?dryRun=true")
	if err != nil {
		return p, res, fmt.Errorf("%s: %w", packageWorkers, err)
	}
	for _, a := range res.Artifacts {
		// A Worker configured here as another Worker Type is kept whatever is decided;
		// the server says so in the detail, and nothing is asked about it.
		fixed := a.Detail != "" && a.Outcome == importplan.Kept
		p.artifacts = append(p.artifacts, planned{Artifact: a, detail: a.Detail, fixed: fixed})
	}
	return p, res, nil
}

// carriedWorkers names the Workers a planned worker.json carries.
func (p importPlan) carriedWorkers() map[string]bool {
	out := map[string]bool{}
	for _, a := range p.artifacts {
		if name, ok := strings.CutPrefix(a.Ref, "worker:"); ok {
			out[name] = true
		}
	}
	return out
}

// dropCarried leaves out of the plan's needs the Workers the package carries: whether
// they are configured is what the Workers' own plan says.
func (p *importPlan) dropCarried(workers map[string]bool) {
	if len(workers) == 0 {
		return
	}
	kept := p.needs[:0]
	for _, n := range p.needs {
		if !(n.Kind == "worker" && workers[n.Name]) {
			kept = append(kept, n)
		}
	}
	p.needs = kept
}

// showWorkers writes the Workers' plan, and what the target has to do before it can
// switch them on.
func showWorkers(out io.Writer, p importPlan, res workersImportBody, all bool) {
	if len(p.artifacts) == 0 {
		return
	}
	fmt.Fprintln(out, "workers:")
	p.show(out, all)
	if n := len(res.MissingCredentials); n > 0 {
		fmt.Fprintf(out, "  this server holds no secret for: %s; store each under the name its worker gives, in the Console under Admin → Vault\n",
			strings.Join(res.MissingCredentials, ", "))
	}
}

// writeWorkers imports the Workers with the decisions their plan settled, before the
// applications, so the publish's warnings say what is still missing rather than what
// the next step creates.
func (r importRun) writeWorkers(raw []byte, decided string) error {
	if raw == nil {
		return nil
	}
	res, err := r.c.importWorkers(raw, decided)
	if err != nil {
		return fmt.Errorf("%s: %w", packageWorkers, err)
	}
	if len(res.Created) > 0 {
		fmt.Fprintf(r.out, "workers created, switched off: %s; check each endpoint and secret, then switch it on under Workers\n", strings.Join(res.Created, ", "))
	}
	if len(res.Updated) > 0 {
		fmt.Fprintf(r.out, "workers updated: %s\n", strings.Join(res.Updated, ", "))
	}
	if len(res.NotWritten) > 0 {
		fmt.Fprintf(r.out, "  warning: workers not updated, you may not edit them: %s\n", strings.Join(res.NotWritten, ", "))
	}
	if k := kept(res.Artifacts); len(k) > 0 {
		fmt.Fprintf(r.out, "  workers kept as the server has them: %s\n", strings.Join(k, ", "))
	}
	if len(res.MissingCredentials) > 0 {
		fmt.Fprintf(r.out, "  warning: this server holds no secret for workers %s; store each under the name its worker gives before switching it on\n",
			strings.Join(res.MissingCredentials, ", "))
	}
	return nil
}
