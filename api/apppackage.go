package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/pblumer/atlas/api/apppkg"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/logging"
)

// The application package from the Console (ADR-0467, amended 2026-10-21).
//
// `atlas export` writes a package from a terminal: the application's source, and the
// catalogues named with --catalog, whose groups and people become questions
// answered by name. A person without a terminal had only the source download, which
// carries no shop, and the catalogue's own export, which carries its groups and
// people as this installation's ids — ids another installation does not have, which
// its import keeps without a word. This is the same package from one route, built by
// the same code the command uses (apppkg), so what the Console downloads `atlas
// import` installs and the other way round.
//
// The import has no route of its own. The Console calls the routes the command
// does — the source import, the constants, the publish, the catalogue import, each
// under the authority it already asks — and needs from the server only what it
// cannot do in a browser without a second copy of the rules: answering the
// package's questions from this server's directory (handlePackageAnswers).

// packagePreview is what GET …/package?preview=true answers instead of the archive:
// what the download would hold, and what it would say on a terminal.
type packagePreview struct {
	ApplicationID string   `json:"applicationId"`
	Key           string   `json:"key"`
	Files         []string `json:"files"`
	Catalogs      []string `json:"catalogs"`
	Products      int      `json:"products"`
	// Publish says the import publishes the catalogues: every one has a release here.
	Publish bool `json:"publish"`
	// Questions counts the groups and people the catalogues name, each a question the
	// importing server answers by name.
	Questions int `json:"questions"`
	// Workers names the Workers worker.json carries, with ?workers=true.
	Workers  []string `json:"workers,omitempty"`
	Notes    []string `json:"notes"`
	Warnings []string `json:"warnings"`
}

// handleExportApplicationPackage serves GET /api/v1/applications/{id}/package: the
// application's source tree, ?constants=true with its constants, and every
// ?catalog= named as katalog.json with fragen.json and antworten.json, ?workers=true
// the Workers its processes name as worker.json (ADR-draft-package-carries-workers) — the package
// `atlas export` writes, as one gzip tar. ?preview=true answers what it would hold
// instead.
//
// The source needs a viewer's access, as the source download does. A catalogue needs
// the productmanager role and a maintainer's access to it, as its own export does,
// because it is exported through that export.
func (s *Server) handleExportApplicationPackage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	proj, code, msg := s.authorizeProject(r, id, ScopeRoleViewer)
	if code != 0 {
		httpapi.Error(w, code, msg)
		return
	}
	q := r.URL.Query()
	withConstants, err := boolQuery(q.Get("constants"), "constants")
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	withWorkers, err := boolQuery(q.Get("workers"), "workers")
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	preview, err := boolQuery(q.Get("preview"), "preview")
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	catalogs := listQuery(q["catalog"])
	p := httpapi.PrincipalFrom(r.Context())
	if len(catalogs) > 0 {
		if s.catalogueOff {
			httpapi.Error(w, http.StatusConflict, "this server has its catalogue switched off (--catalogue=false); export the application without catalogues")
			return
		}
		if !mayReach(p, RoleProductManager) {
			refuseRole(w, r, RoleProductManager)
			return
		}
	}

	files, man, err := s.packageSource(proj, withConstants)
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "export package: "+err.Error())
		return
	}
	out := packagePreview{ApplicationID: id, Key: man.Key, Catalogs: catalogs, Notes: []string{}, Warnings: []string{}}
	if withWorkers {
		wf, pkg, err := s.packageWorkerFiles(r, man)
		if err != nil {
			httpapi.Error(w, http.StatusInternalServerError, "export package: "+err.Error())
			return
		}
		files = append(files, wf...)
		for _, wk := range pkg.Workers {
			out.Workers = append(out.Workers, wk.Name)
		}
		out.Notes = append(out.Notes, workerNotes(pkg)...)
	}

	if len(catalogs) > 0 {
		shop, code, msg := s.packageShop(p, catalogs, packageApplication(man))
		if code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
		shopFiles, err := packageShopFiles(shop)
		if err != nil {
			httpapi.Error(w, http.StatusInternalServerError, "export package: "+err.Error())
			return
		}
		files = append(files, shopFiles...)
		out.Products, out.Publish, out.Questions = shop.Products, shop.Publish, len(shop.Questions)
		out.Notes = append(out.Notes, shop.Notes...)
		out.Warnings = append(out.Warnings, shop.Warnings...)
	}
	if preview {
		for _, f := range files {
			out.Files = append(out.Files, f.Path)
		}
		httpapi.JSON(w, http.StatusOK, out)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", man.Key+"-package.tar.gz"))
	if err := writeSourceArchive(w, files); err != nil {
		logging.Error(logging.ApplicationSourceStreamFailed, "application package stream failed after the header was sent",
			slog.String("error", err.Error()))
	}
}

// listQuery reads a query parameter that is repeatable or comma-separated, each
// value once, in the order given.
func listQuery(values []string) []string {
	var out []string
	for _, v := range values {
		for _, one := range strings.Split(v, ",") {
			if one = strings.TrimSpace(one); one != "" && !slices.Contains(out, one) {
				out = append(out, one)
			}
		}
	}
	return out
}

// packageSource is one application's source tree as a package carries it, and its
// manifest. It takes a turn of the run loop.
func (s *Server) packageSource(proj project, withConstants bool) ([]sourceFile, sourceManifest, error) {
	var (
		rec     sourceRecords
		loadErr error
	)
	s.do(func() { rec, loadErr = s.loadApplicationSource(proj, withConstants) })
	if loadErr != nil {
		return nil, sourceManifest{}, loadErr
	}
	files, err := rec.tree()
	if err != nil {
		return nil, sourceManifest{}, err
	}
	man, _, err := parseSourceTree(files)
	return files, man, err
}

// packageApplication is what of a tree a shop refers to: its processes and forms.
func packageApplication(mans ...sourceManifest) apppkg.Application {
	var app apppkg.Application
	for _, man := range mans {
		for _, proc := range man.Processes {
			app.Processes = append(app.Processes, proc.ID)
		}
		for _, f := range man.Forms {
			app.Forms = append(app.Forms, f.ID)
		}
	}
	return app
}

// packageShopFiles are the files a shop is in a package: katalog.json, and with
// questions fragen.json and antworten.json.
func packageShopFiles(shop apppkg.Shop) ([]sourceFile, error) {
	files := []sourceFile{{Path: apppkg.CatalogueFile, Data: shop.Document}}
	if len(shop.Questions) == 0 {
		return files, nil
	}
	questions, err := apppkg.EncodeJSON(shop.Questions)
	if err != nil {
		return nil, err
	}
	answers, err := apppkg.EncodeJSON(shop.Answers)
	if err != nil {
		return nil, err
	}
	return append(files, sourceFile{Path: apppkg.QuestionsFile, Data: questions},
		sourceFile{Path: apppkg.AnswersFile, Data: answers}), nil
}

// packageSetPreview is what GET /api/v1/applications/packages?preview=true answers
// instead of the archive.
type packageSetPreview struct {
	Packages []packageSetEntry `json:"packages"`
	// Files are the files at the root of the set: its index and the shop.
	Files     []string `json:"files"`
	Catalogs  []string `json:"catalogs"`
	Products  int      `json:"products"`
	Publish   bool     `json:"publish"`
	Questions int      `json:"questions"`
	Workers   []string `json:"workers,omitempty"`
	Notes     []string `json:"notes"`
	Warnings  []string `json:"warnings"`
}

// packageSetEntry is one application of a set: where its package is, and its files
// there.
type packageSetEntry struct {
	ApplicationID string   `json:"applicationId"`
	Key           string   `json:"key"`
	Name          string   `json:"name"`
	Path          string   `json:"path"`
	Files         []string `json:"files"`
}

// handleExportApplicationPackages serves GET /api/v1/applications/packages: several
// applications as one package set (ADR-0593) — each
// ?application= in a folder of its own, the package GET …/{id}/package answers for
// it without catalogues, and every ?catalog= once at the root, built against all of
// the applications, so a product bound to a process of any of them is carried by
// that application. ?constants=true carries each application's constants in its
// tree, ?workers=true the Workers their processes name once at the root as
// worker.json; ?preview=true answers what the set would hold.
//
// Every application needs a viewer's access, as its own download does, and one the
// caller may not read refuses the whole set: a set that silently left an application
// out would be imported as if it were complete.
func (s *Server) handleExportApplicationPackages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	withConstants, err := boolQuery(q.Get("constants"), "constants")
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	withWorkers, err := boolQuery(q.Get("workers"), "workers")
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	preview, err := boolQuery(q.Get("preview"), "preview")
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	ids := listQuery(q["application"])
	if len(ids) == 0 {
		httpapi.Error(w, http.StatusBadRequest, "name the applications: ?application=ID, repeatable or comma-separated")
		return
	}
	catalogs := listQuery(q["catalog"])
	p := httpapi.PrincipalFrom(r.Context())
	if len(catalogs) > 0 {
		if s.catalogueOff {
			httpapi.Error(w, http.StatusConflict, "this server has its catalogue switched off (--catalogue=false); export the applications without catalogues")
			return
		}
		if !mayReach(p, RoleProductManager) {
			refuseRole(w, r, RoleProductManager)
			return
		}
	}

	var (
		out   = packageSetPreview{Packages: []packageSetEntry{}, Catalogs: catalogs, Notes: []string{}, Warnings: []string{}}
		set   = apppkg.Set{FormatVersion: apppkg.SetFormatVersion}
		files []sourceFile
		mans  []sourceManifest
		taken = map[string]bool{}
	)
	// One application per turn of the run loop: a turn's cost stays one
	// application's, however many the set names.
	for _, id := range ids {
		proj, code, msg := s.authorizeProject(r, id, ScopeRoleViewer)
		if code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
		tree, man, err := s.packageSource(proj, withConstants)
		if err != nil {
			httpapi.Error(w, http.StatusInternalServerError, "export packages: "+err.Error())
			return
		}
		folder := apppkg.Folder(man.Key, taken)
		entry := packageSetEntry{ApplicationID: id, Key: man.Key, Name: man.Name, Path: folder}
		for _, f := range tree {
			entry.Files = append(entry.Files, f.Path)
			files = append(files, sourceFile{Path: folder + "/" + f.Path, Data: f.Data})
		}
		out.Packages = append(out.Packages, entry)
		set.Packages = append(set.Packages, apppkg.SetEntry{Path: folder, Key: man.Key, Name: man.Name})
		mans = append(mans, man)
	}
	index, err := apppkg.EncodeJSON(set)
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "export packages: "+err.Error())
		return
	}
	root := []sourceFile{{Path: apppkg.SetFile, Data: index}}
	if withWorkers {
		wf, pkg, err := s.packageWorkerFiles(r, mans...)
		if err != nil {
			httpapi.Error(w, http.StatusInternalServerError, "export packages: "+err.Error())
			return
		}
		root = append(root, wf...)
		for _, wk := range pkg.Workers {
			out.Workers = append(out.Workers, wk.Name)
		}
		out.Notes = append(out.Notes, workerNotes(pkg)...)
	}
	if len(catalogs) > 0 {
		shop, code, msg := s.packageShop(p, catalogs, packageApplication(mans...))
		if code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
		shopFiles, err := packageShopFiles(shop)
		if err != nil {
			httpapi.Error(w, http.StatusInternalServerError, "export packages: "+err.Error())
			return
		}
		root = append(root, shopFiles...)
		out.Products, out.Publish, out.Questions = shop.Products, shop.Publish, len(shop.Questions)
		out.Notes = append(out.Notes, shop.Notes...)
		out.Warnings = append(out.Warnings, shop.Warnings...)
	}
	if preview {
		for _, f := range root {
			out.Files = append(out.Files, f.Path)
		}
		httpapi.JSON(w, http.StatusOK, out)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", "atlas-packages.tar.gz"))
	// The index first, so a reader knows what it holds before the folders.
	if err := writeSourceArchive(w, append(root, files...)); err != nil {
		logging.Error(logging.ApplicationSourceStreamFailed, "application package set stream failed after the header was sent",
			slog.String("error", err.Error()))
	}
}

// packageShop exports each catalogue as its own export does, for p, and builds the
// package's shop from them. code and msg are the first refusal, 0 when there is none.
// Each export takes its own turn of the run loop, so this runs off it.
func (s *Server) packageShop(p *httpapi.Principal, catalogs []string, app apppkg.Application) (apppkg.Shop, int, string) {
	parts := make([]apppkg.Part, 0, len(catalogs))
	for _, cid := range catalogs {
		doc, code, msg := s.catalogs.ExportDocument(p, cid, true)
		if code != 0 {
			return apppkg.Shop{}, code, msg
		}
		released, err := s.catalogs.Released(cid)
		if err != nil {
			return apppkg.Shop{}, http.StatusInternalServerError, "export package: " + err.Error()
		}
		// As data, the way the command reads the export's answer: a field this server
		// adds later travels without this code knowing it.
		raw, err := json.Marshal(doc)
		if err != nil {
			return apppkg.Shop{}, http.StatusInternalServerError, "export package: " + err.Error()
		}
		var data map[string]any
		if err := apppkg.Decode(raw, &data); err != nil {
			return apppkg.Shop{}, http.StatusInternalServerError, "export package: " + err.Error()
		}
		parts = append(parts, apppkg.Part{ID: cid, Document: data, Released: released})
	}
	dir, err := s.packageDirectory()
	if err != nil {
		return apppkg.Shop{}, http.StatusInternalServerError, "export package: " + err.Error()
	}
	shop, err := apppkg.BuildShop(parts, app, dir, nil)
	if err != nil {
		return apppkg.Shop{}, http.StatusInternalServerError, "export package: " + err.Error()
	}
	return shop, 0, ""
}

// packageDirectory is this server's directory in the package's terms: its users and
// groups by id, as GET /api/v1/principals lists them, and every enabled account by
// username — a fixed approver is an account, because the approval becomes a task
// assigned to that username.
func (s *Server) packageDirectory() ([]apppkg.DirectoryEntry, error) {
	var (
		list  []principalDirEntry
		users []User
		err   error
	)
	s.do(func() {
		if list, err = s.principalDirectoryOnLoop(); err != nil {
			return
		}
		users, err = s.users.LoadAll()
	})
	if err != nil {
		return nil, err
	}
	out := make([]apppkg.DirectoryEntry, 0, len(list)+len(users))
	for _, e := range list {
		out = append(out, apppkg.DirectoryEntry{Type: e.Type, ID: e.ID, Name: e.Name})
	}
	for _, u := range users {
		if u.Disabled {
			continue
		}
		name := u.DisplayName
		if name == "" {
			name = u.Username
		}
		out = append(out, apppkg.DirectoryEntry{Type: apppkg.KindAccount, ID: u.Username, Name: name})
	}
	return out, nil
}

// packageAnswersReq is what POST /api/v1/catalogs/import/answers takes: a package's
// katalog.json, its fragen.json, its answers — antworten.json as it came — and what
// the person importing chose instead.
type packageAnswersReq struct {
	Document  json.RawMessage            `json:"document"`
	Questions map[string]apppkg.Question `json:"questions"`
	Answers   map[string]string          `json:"answers"`
	Chosen    map[string]string          `json:"chosen"`
}

// packageAnswersResp is its answer: the document with every question answered, and
// how each answer was taken; or, with 422, the questions it could not answer.
type packageAnswersResp struct {
	Document json.RawMessage   `json:"document,omitempty"`
	Resolved map[string]string `json:"resolved,omitempty"`
	Notes    []string          `json:"notes"`
	Problems []apppkg.Problem  `json:"problems,omitempty"`
	// Learned are the choices worth adding to the table of names
	// (POST /api/v1/catalogs/import/mappings) once the import went through;
	// Remembered names the questions the table answered.
	Learned    []apppkg.Mapping `json:"learned"`
	Remembered []string         `json:"remembered"`
}

// handlePackageAnswers serves POST /api/v1/catalogs/import/answers: it answers a
// package's questions — the person's choice first, then this server's table of names
// for the packaged answer, then its directory, a group or a person by id or by a name
// exactly one of them carries — and puts the answers in place, the way `atlas import`
// does before it imports a catalogue. Nothing is written: the filled document is what
// the person then imports, through the catalogue import and its plan, and the choices
// worth remembering are answered for the caller to record once that went through. A
// question it cannot answer is named with why, and the ids an ambiguous name matches,
// so the Console can ask the person instead.
func (s *Server) handlePackageAnswers(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().AppBundle))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var req packageAnswersReq
	if err := json.Unmarshal(raw, &req); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	doc := []byte(req.Document)
	if len(doc) == 0 || !json.Valid(doc) {
		httpapi.Error(w, http.StatusBadRequest, "document is not a catalogue document")
		return
	}
	// A document sent as a JSON string (the file read as text) is the same document.
	var text string
	if json.Unmarshal(doc, &text) == nil {
		doc = []byte(text)
	}
	mappings, err := s.packageMappings()
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read the table: "+err.Error())
		return
	}
	res, err := apppkg.Resolve(doc, req.Questions, apppkg.Answers{Packaged: req.Answers, Chosen: req.Chosen, Mappings: mappings}, s.packageDirectory)
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read the directory: "+err.Error())
		return
	}
	resp := packageAnswersResp{Notes: res.Notes, Learned: res.Learned, Remembered: res.Remembered}
	if resp.Notes == nil {
		resp.Notes = []string{}
	}
	if resp.Learned == nil {
		resp.Learned = []apppkg.Mapping{}
	}
	if resp.Remembered == nil {
		resp.Remembered = []string{}
	}
	if len(res.Problems) > 0 {
		resp.Problems = res.Problems
		httpapi.JSON(w, http.StatusUnprocessableEntity, resp)
		return
	}
	filled, err := apppkg.Fill(doc, res.Values)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	resp.Document, resp.Resolved = filled, res.Values
	httpapi.JSON(w, http.StatusOK, resp)
}

// boolQuery reads a query flag that is true, false or absent.
func boolQuery(v, name string) (bool, error) {
	switch v {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	}
	return false, errors.New(name + " takes true or false, not " + fmt.Sprintf("%q", v))
}
