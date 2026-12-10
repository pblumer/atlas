package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/importplan"
)

// A package carries the configured Workers its processes name
// (ADR-draft-package-carries-workers, amending ADR-0467's "the names travel, the
// values do not"). What a Worker is configured as travels: its Worker Type, endpoint,
// provider, sender, model, mailbox, scanner, the tools it permits and the *name* of
// the vault entry it reads its credential from. What is this installation's does not:
// the secret behind that name (sealed with this installation's key, ADR-0069), the
// id, who owns it and whom it is shared with, its identity policy, and whether it is
// switched on.
//
// The import follows ADR-0467's rule, as constants do: a Worker the target lacks is
// created, switched off, because its endpoint is the source's and pointing INT at a
// DEV system by accident is the failure this exists to prevent; one the target holds
// as the last import left it is updated; one edited here is kept; one both sides moved
// is decided per Worker with ?overwrite= or ?keep=. A Worker is never turned into
// another Worker Type by an import.

// workerPackageFile is the file a package carries its Workers in.
const workerPackageFile = "worker.json"

// workerPackageFormat is the version of worker.json this build writes and reads.
const workerPackageFormat = 1

// workerBaselineScope is the scope Worker imports remember their bases under. Workers
// are the installation's, not an application's, so there is one scope for all.
const workerBaselineScope = "workers"

// packagedWorker is one Worker as a package carries it.
type packagedWorker struct {
	Name            string         `json:"name"`
	Kind            string         `json:"kind"`
	Endpoint        string         `json:"endpoint,omitempty"`
	CredentialsRef  string         `json:"credentialsRef,omitempty"`
	Provider        string         `json:"provider,omitempty"`
	Sender          string         `json:"sender,omitempty"`
	MailboxEndpoint string         `json:"mailboxEndpoint,omitempty"`
	Scanner         string         `json:"scanner,omitempty"`
	Model           string         `json:"model,omitempty"`
	FormLookups     bool           `json:"formLookups,omitempty"`
	Tools           []mcpToolGrant `json:"tools,omitempty"`
}

// workerPackage is worker.json.
type workerPackage struct {
	FormatVersion int              `json:"formatVersion"`
	Workers       []packagedWorker `json:"workers"`
	// Missing names a Worker asked for that this server does not have; Withheld one
	// the caller may not read. Both are said on export and ignored on import.
	Missing  []string `json:"missing,omitempty"`
	Withheld []string `json:"withheld,omitempty"`
}

// sqlDSNRefPlaceholder stands for a SQL Worker's own connection-string entry in a
// package. That entry is named after the record's id (sqlDSNRef), which differs on
// every installation, so the package names it by role and the import names it after
// the record it creates.
const sqlDSNRefPlaceholder = "sql/{id}/dsn"

// packWorker is a Worker as a package carries it.
func packWorker(c connector) packagedWorker {
	ref := c.CredentialsRef
	if c.ID != "" && ref == sqlDSNRef(c.ID) {
		ref = sqlDSNRefPlaceholder
	}
	return packagedWorker{
		Name: c.Name, Kind: c.Kind, Endpoint: c.Endpoint, CredentialsRef: ref,
		Provider: c.Provider, Sender: c.Sender, MailboxEndpoint: c.MailboxEndpoint,
		Scanner: c.Scanner, Model: c.Model, FormLookups: c.FormLookups, Tools: c.Tools,
	}
}

// hash is what a packaged Worker is compared by: every field it carries.
func (p packagedWorker) hash() string {
	raw, _ := json.Marshal(p)
	return importplan.Hash(raw)
}

// handleExportWorkers serves GET /api/v1/configured-workers/export?name=…: the named
// Workers as worker.json. A name this server does not have is listed under missing,
// one the caller may not read under withheld; neither refuses the export, because the
// package is still worth having and says what it lacks.
func (s *Server) handleExportWorkers(w http.ResponseWriter, r *http.Request) {
	out, err := s.packageWorkers(r, listQuery(r.URL.Query()["name"]))
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "export workers: "+err.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// packageWorkers is worker.json for the named Workers, as the caller may read them.
func (s *Server) packageWorkers(r *http.Request, names []string) (workerPackage, error) {
	out := workerPackage{FormatVersion: workerPackageFormat, Workers: []packagedWorker{}}
	var loadErr error
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			loadErr = err
			return
		}
		byName := map[string]connector{}
		for _, c := range recs {
			byName[strings.ToLower(c.Name)] = c
		}
		for _, n := range names {
			c, ok := byName[strings.ToLower(n)]
			switch {
			case !ok:
				out.Missing = append(out.Missing, n)
			case func() bool { code, _ := s.checkConnectorRole(r, c, ScopeRoleViewer); return code != 0 }():
				out.Withheld = append(out.Withheld, n)
			default:
				out.Workers = append(out.Workers, packWorker(c))
			}
		}
	})
	sort.Slice(out.Workers, func(i, j int) bool { return out.Workers[i].Name < out.Workers[j].Name })
	return out, loadErr
}

// workerNeeds are the names of the Workers the manifests' processes name, each once,
// sorted.
func workerNeeds(mans ...sourceManifest) []string {
	var names []string
	for _, m := range mans {
		for _, n := range m.Needs {
			if n.Kind == needWorker && !slices.Contains(names, n.Name) {
				names = append(names, n.Name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// packageWorkerFiles is worker.json for the Workers the manifests name, nothing when
// they name none, with the notes a preview shows: a Worker this server lacks, and one
// the caller may not read.
func (s *Server) packageWorkerFiles(r *http.Request, mans ...sourceManifest) ([]sourceFile, workerPackage, error) {
	names := workerNeeds(mans...)
	if len(names) == 0 {
		return nil, workerPackage{}, nil
	}
	pkg, err := s.packageWorkers(r, names)
	if err != nil || len(pkg.Workers) == 0 {
		return nil, pkg, err
	}
	data, err := json.MarshalIndent(workerPackage{FormatVersion: pkg.FormatVersion, Workers: pkg.Workers}, "", "  ")
	if err != nil {
		return nil, pkg, err
	}
	return []sourceFile{{Path: workerPackageFile, Data: append(data, '\n')}}, pkg, nil
}

// workerNotes say in a preview what worker.json could not carry.
func workerNotes(pkg workerPackage) []string {
	var notes []string
	for _, n := range pkg.Missing {
		notes = append(notes, fmt.Sprintf("worker %q is named by a process and not configured on this server; the package does not carry it", n))
	}
	for _, n := range pkg.Withheld {
		notes = append(notes, fmt.Sprintf("worker %q is named by a process and you may not read its configuration; the package does not carry it", n))
	}
	return notes
}

// readWorkerPackage reads and checks worker.json: this format, every Worker named
// once, of a Worker Type this server configures, naming no reserved vault entry, and
// nothing in it this build does not know — a field it does not know could be a secret
// somebody put there, and is refused rather than dropped unseen.
func readWorkerPackage(raw []byte) (workerPackage, error) {
	var pkg workerPackage
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&pkg); err != nil {
		return pkg, fmt.Errorf("invalid %s: %w", workerPackageFile, err)
	}
	if pkg.FormatVersion != workerPackageFormat {
		return pkg, fmt.Errorf("%s says format %d; this server reads format %d", workerPackageFile, pkg.FormatVersion, workerPackageFormat)
	}
	seen := map[string]bool{}
	for i := range pkg.Workers {
		p := &pkg.Workers[i]
		p.Name, p.Kind = strings.TrimSpace(p.Name), strings.TrimSpace(p.Kind)
		p.CredentialsRef = strings.TrimSpace(p.CredentialsRef)
		if p.Name == "" {
			return pkg, fmt.Errorf("%s: a worker has no name", workerPackageFile)
		}
		if seen[strings.ToLower(p.Name)] {
			return pkg, fmt.Errorf("%s names the worker %q twice", workerPackageFile, p.Name)
		}
		seen[strings.ToLower(p.Name)] = true
		if _, ok := lookupManagedConnectorKind(p.Kind); !ok {
			return pkg, fmt.Errorf("worker %q: %s", p.Name, managedConnectorKindsError())
		}
		if msg := refuseReservedRef(p.CredentialsRef); msg != "" {
			return pkg, fmt.Errorf("worker %q: %s", p.Name, msg)
		}
	}
	return pkg, nil
}

// checkPackagedWorker runs the Worker Type's own checks on a Worker as it would be
// created, and answers the record they leave. The connection-string placeholder is
// put in place of the id the record will have.
func checkPackagedWorker(p packagedWorker, id string) (connector, error) {
	kind, _ := lookupManagedConnectorKind(p.Kind)
	ref := p.CredentialsRef
	if ref == sqlDSNRefPlaceholder {
		ref = sqlDSNRef(id)
	}
	params := createConnectorParams{
		Name: p.Name, Kind: p.Kind, Endpoint: p.Endpoint, CredentialsRef: ref,
		Provider: p.Provider, Sender: p.Sender, MailboxEndpoint: p.MailboxEndpoint,
		Scanner: p.Scanner, Model: p.Model, FormLookups: p.FormLookups, Tools: p.Tools,
	}
	if msg := kind.validateCreate(&params); msg != "" {
		return connector{}, fmt.Errorf("worker %q: %s", p.Name, msg)
	}
	if params.Kind != connectorKindMail {
		params.MailboxEndpoint, params.Scanner = "", ""
	}
	if params.FormLookups && !formLookupKind(params.Kind) {
		return connector{}, fmt.Errorf("worker %q: %s", p.Name, refuseFormLookups(params.Kind))
	}
	return connector{
		ID: id, Name: params.Name, Kind: params.Kind, Endpoint: params.Endpoint,
		CredentialsRef: params.CredentialsRef, Provider: params.Provider, Sender: params.Sender,
		MailboxEndpoint: params.MailboxEndpoint, Scanner: params.Scanner, Model: params.Model,
		FormLookups: params.FormLookups, Tools: params.Tools,
	}, nil
}

type workerImportResp struct {
	DryRun    bool                  `json:"dryRun,omitempty"`
	Artifacts []importplan.Artifact `json:"artifacts"`
	Created   []string              `json:"created"`
	Updated   []string              `json:"updated"`
	// NotWritten names a Worker the import would have updated and did not, because
	// the caller may not edit it.
	NotWritten []string `json:"notWritten,omitempty"`
	// MissingCredentials names each Worker the package carries whose credential
	// reference resolves to nothing on this server: its secret has to be stored here
	// before the Worker can be switched on. Said, not refused — a dry run is how an
	// operator learns which secrets to store.
	MissingCredentials []string `json:"missingCredentials"`
}

// workerImportPlan is what an import makes of each Worker it carries.
type workerImportPlan struct {
	artifacts  []importplan.Artifact
	undecided  []string
	create     []connector
	update     []connector
	notWritten []string
	reconciled map[string]string
	missing    []string
}

// planWorkerImport compares each packaged Worker (ref worker:NAME) with the one this
// server holds under its name and with its base. Run loop only: it reads the stores,
// the vault and the caller's role on each held Worker.
func (s *Server) planWorkerImport(r *http.Request, pkg workerPackage, held []connector, bases map[string]string, decide importplan.Decisions) (workerImportPlan, error) {
	byName := map[string]connector{}
	for _, c := range held {
		byName[strings.ToLower(c.Name)] = c
	}
	plan := workerImportPlan{artifacts: []importplan.Artifact{}, reconciled: map[string]string{}}
	for _, p := range pkg.Workers {
		ref := "worker:" + p.Name
		h, exists := byName[strings.ToLower(p.Name)]
		in := p.hash()
		status := importplan.Classify(exists, packWorker(h).hash(), in, bases[ref])
		outcome := decide.Outcome(ref, status)
		art := importplan.Artifact{Ref: ref, Name: p.Name, Status: status, Outcome: outcome}
		if exists && h.Kind != p.Kind {
			// Turning a Worker into another type would break every model that names it
			// as the type it is. Never, whatever was decided.
			art.Outcome = importplan.Kept
			art.Detail = fmt.Sprintf("configured here as Worker Type %s; an import does not change a Worker's type", h.Kind)
			plan.artifacts = append(plan.artifacts, art)
			continue
		}
		credRef := p.CredentialsRef
		switch {
		case outcome == importplan.Undecided:
			plan.undecided = append(plan.undecided, ref)
		case outcome == importplan.Created:
			id, err := newID()
			if err != nil {
				return plan, err
			}
			rec, err := checkPackagedWorker(p, id)
			if err != nil {
				return plan, err
			}
			credRef = rec.CredentialsRef
			plan.create = append(plan.create, rec)
			plan.reconciled[ref] = in
		case importplan.Writes(outcome):
			if code, _ := s.checkConnectorRole(r, h, ScopeRoleEditor); code != 0 {
				plan.notWritten = append(plan.notWritten, p.Name)
				break
			}
			rec, err := checkPackagedWorker(p, h.ID)
			if err != nil {
				return plan, err
			}
			credRef = rec.CredentialsRef
			// What is this installation's stays: the id, who owns it and whom it is
			// shared with, its identity policy, and whether it is on.
			rec.Enabled, rec.CreatedAt = h.Enabled, h.CreatedAt
			rec.OwnerID, rec.Visibility, rec.Members, rec.Identity = h.OwnerID, h.Visibility, h.Members, h.Identity
			plan.update = append(plan.update, rec)
			plan.reconciled[ref] = in
		default:
			credRef = h.CredentialsRef
			plan.reconciled[ref] = in
		}
		art.Outcome = outcome
		plan.artifacts = append(plan.artifacts, art)
		// A planned creation has its own entry name already; the placeholder is left
		// only where nothing will be written, and resolves to nothing.
		if credRef != "" && s.resolveConnectorSecret(credRef) == "" {
			plan.missing = append(plan.missing, p.Name)
		}
	}
	return plan, nil
}

// handleImportWorkers serves POST /api/v1/configured-workers/import: worker.json in
// the body, decisions in the query as on the other import routes.
func (s *Server) handleImportWorkers(w http.ResponseWriter, r *http.Request) {
	decide, err := importplan.Parse(r.URL.Query())
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	pkg, err := readWorkerPackage(raw)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	owner := ""
	if pr := httpapi.PrincipalFrom(r.Context()); pr != nil {
		owner = pr.UserID
	}
	resp := workerImportResp{DryRun: decide.DryRun, Artifacts: []importplan.Artifact{}, Created: []string{}, Updated: []string{}, MissingCredentials: []string{}}
	var (
		undecided []string
		badErr    error
		opErr     error
	)
	s.doAndRefresh(func() {
		held, err := s.connectors.LoadAll()
		if err != nil {
			opErr = err
			return
		}
		bases, err := s.importBaselines(workerBaselineScope)
		if err != nil {
			opErr = err
			return
		}
		plan, err := s.planWorkerImport(r, pkg, held, bases, decide)
		if err != nil {
			badErr = err
			return
		}
		resp.Artifacts = append(resp.Artifacts, plan.artifacts...)
		resp.NotWritten = plan.notWritten
		resp.MissingCredentials = append(resp.MissingCredentials, plan.missing...)
		undecided = plan.undecided
		if decide.DryRun || len(undecided) > 0 {
			return
		}
		now := time.Now().Unix()
		for _, c := range plan.create {
			c.Enabled, c.CreatedAt, c.OwnerID, c.Visibility = false, now, owner, VisibilityPrivate
			if opErr = s.connectors.Save(c); opErr != nil {
				return
			}
			resp.Created = append(resp.Created, c.Name)
		}
		for _, c := range plan.update {
			c.UpdatedAt = now
			if opErr = s.connectors.Save(c); opErr != nil {
				return
			}
			resp.Updated = append(resp.Updated, c.Name)
		}
		if len(plan.create)+len(plan.update) > 0 {
			if opErr = s.rebuildConnectorRegistries(); opErr != nil {
				return
			}
		}
		opErr = s.recordImportBaselines(workerBaselineScope, plan.reconciled)
	})
	switch {
	case badErr != nil:
		httpapi.Error(w, http.StatusBadRequest, badErr.Error())
	case opErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "import workers: "+opErr.Error())
	case !decide.DryRun && len(undecided) > 0:
		httpapi.JSON(w, http.StatusConflict, map[string]any{
			"error":     sourceUndecided{refs: undecided}.Error(),
			"undecided": undecided, "plan": resp,
		})
	default:
		httpapi.JSON(w, http.StatusOK, resp)
	}
}
