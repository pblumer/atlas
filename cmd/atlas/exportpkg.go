package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/pblumer/atlas/api/apppkg"
)

// `atlas export` writes a package from a running atlas: the directory `atlas
// import` installs (ADR-0437), so what was built on one installation reaches
// another with one command on each side
// (ADR-0467).
//
//	atlas.json, *.bpmn, *.form.json, *.dmn  the application's source (ADR-0134)
//	konstanten.json                         its constants, as this server holds them
//	katalog.json                            the catalogues named with --catalog
//	fragen.json                             one question per group and person they name
//	antworten.json                          the answers, as this server names them
//
// The server gains nothing for it: the source comes from the source export, the
// shop from the catalogue export, the names from the directory, all under the
// authority each already asks. What the command adds is what turns their answers
// into a package another installation can take:
//
//   - Every group and person the catalogues name becomes a {{question}}. Its id is
//     this server's and means nothing on the next; its name is the same on both, so
//     the answer is the name, and `atlas import` finds it in the target's directory.
//   - A process a product is bound to travels once: in the application when the
//     application holds it, else in katalog.json, which the catalogue import
//     deploys.
//   - What cannot travel is named, with what it will do on the target, rather than
//     left for the import to discover there.

const packageAnswers = apppkg.AnswersFile

// maxExportEntries bounds the files a source archive may unpack to, as the server
// bounds what it reads back.
const maxExportEntries = 2000

// repeatedFlag collects a flag given more than once, each value once.
type repeatedFlag []string

func (r *repeatedFlag) String() string { return strings.Join(*r, ",") }

func (r *repeatedFlag) Set(v string) error {
	v = strings.TrimSpace(v)
	if v == "" {
		return errors.New("an empty value")
	}
	if !slices.Contains(*r, v) {
		*r = append(*r, v)
	}
	return nil
}

func runExport(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	server := fs.String("server", "http://localhost:8080", "base URL of the atlas server to export from")
	token := fs.String("token", os.Getenv("ATLAS_TOKEN"),
		"bearer token, when the server requires authentication (or ATLAS_TOKEN); it needs the modeler role for the application and productmanager, maintaining each catalogue, for the shop")
	var applications repeatedFlag
	fs.Var(&applications, "application",
		"an application to export: its key, its id, or a name only it carries; repeatable — several are written as a package set, a folder each")
	all := fs.Bool("all", false, "export every application you may read, as a package set; an application the platform manages is left out")
	var catalogs repeatedFlag
	fs.Var(&catalogs, "catalog", "a catalogue to export with the application, by id; repeatable")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("name the directory: atlas export --application KEY [flags] DIR")
	}
	if len(applications) == 0 && !*all {
		return errors.New("name the application: atlas export --application KEY [flags] DIR, or --all for every application")
	}
	if len(applications) > 0 && *all {
		return errors.New("--all exports every application; name applications with --application or pass --all, not both")
	}
	dir := fs.Arg(0)
	if *all || len(applications) > 1 {
		return exportSet(newAPIClient(*server, *token), out, dir, applications, catalogs)
	}

	// The directory first: one that is somebody else's is refused before the server
	// is asked anything.
	earlier, err := readEarlierPackage(dir)
	if err != nil {
		return err
	}

	c := &exportClient{apiClient: newAPIClient(*server, *token)}
	app, err := c.application(applications[0])
	if err != nil {
		return err
	}
	exp, err := c.export(app)
	if err != nil {
		return err
	}
	files, man := exp.files, exp.man
	workers, err := c.workers(workerNames(man))
	if err != nil {
		return err
	}
	wf, err := workers.files()
	if err != nil {
		return err
	}
	files = append(files, wf...)

	var s apppkg.Shop
	if len(catalogs) > 0 {
		if s, err = c.shop(catalogs, man, earlier.questions); err != nil {
			return err
		}
		extra, err := shopFiles(s)
		if err != nil {
			return err
		}
		files = append(files, extra...)
	}
	if err := writePackage(dir, earlier, files); err != nil {
		return err
	}

	exp.report(out, workers.carried())
	workers.report(out)
	install := "atlas import --server <target> " + dir
	if len(catalogs) == 0 {
		fmt.Fprintln(out, "no catalogue: the package installs the application alone")
	} else {
		if reportShop(out, catalogs, s) {
			install = "atlas import --server <target> --answers " + filepath.Join(dir, packageAnswers) + " " + dir
		}
	}
	fmt.Fprintf(out, "wrote %s\ninstall it with: %s\n", dir, install)
	return nil
}

// exported is one application as a package carries it: its source, and its
// constants as this server holds them.
type exported struct {
	man       exportManifest
	files     []sourceEntry
	constants []packageConstant
}

// export reads one application's package from the server.
func (c *exportClient) export(app applicationEntry) (exported, error) {
	var e exported
	var err error
	if e.files, err = c.source(app.ID); err != nil {
		return e, err
	}
	if e.man, err = exportManifestOf(e.files); err != nil {
		return e, err
	}
	// The constants as this server holds them, as a suggestion: the import sets
	// those the target lacks and asks before it replaces one the target holds
	// otherwise — INT and PROD rightly differ.
	held, err := c.constants(app.ID)
	if err != nil {
		return e, err
	}
	if e.constants = held.Constants; len(e.constants) > 0 {
		sort.Slice(e.constants, func(i, j int) bool { return e.constants[i].Name < e.constants[j].Name })
		data, err := encodeJSON(constantsFile{Constants: e.constants})
		if err != nil {
			return e, err
		}
		e.files = append(e.files, sourceEntry{name: packageConstants, data: data})
	}
	return e, nil
}

// report says what the application's package holds, and what the target needs
// that it does not carry: workers names the Workers worker.json carries for it.
func (e exported) report(out io.Writer, workers map[string]bool) {
	man := e.man
	fmt.Fprintf(out, "application %q (%s): %d processes, %d forms, %d decisions, %d decision models, %d information models\n",
		man.Name, man.Key, len(man.Processes), len(man.Forms), len(man.Decisions), man.models(), len(man.InformationModels))
	if len(e.constants) > 0 {
		fmt.Fprintf(out, "constants: %d in %s, as this server holds them; the import sets those the target lacks and asks before it replaces one it holds otherwise\n",
			len(e.constants), packageConstants)
	}
	// What the processes read from the installation and no package carries: the
	// target has to have it before the application runs there as it does here.
	carried := map[string]bool{}
	for _, k := range e.constants {
		carried[k.Name] = true
	}
	var needs []packageNeed
	for _, n := range man.Needs {
		if !(n.Kind == "application-constant" && carried[n.Name]) && !(n.Kind == "worker" && workers[n.Name]) {
			needs = append(needs, n)
		}
	}
	if len(needs) > 0 {
		fmt.Fprintln(out, "the target needs, and the package does not carry:")
		for _, n := range needs {
			fmt.Fprintf(out, "  %s, read by %s: %s\n", n.what(), strings.Join(n.Processes, ", "), n.where())
		}
	}
}

// shopFiles are the files a shop is in a package.
func shopFiles(s apppkg.Shop) ([]sourceEntry, error) {
	files := []sourceEntry{{name: packageCatalogue, data: s.Document}}
	if len(s.Questions) == 0 {
		return files, nil
	}
	q, err := encodeJSON(s.Questions)
	if err != nil {
		return nil, err
	}
	a, err := encodeJSON(s.Answers)
	if err != nil {
		return nil, err
	}
	return append(files, sourceEntry{name: packageQuestions, data: q}, sourceEntry{name: packageAnswers, data: a}), nil
}

// reportShop says what the shop carries and what will not work on the target as it
// does here. It reports whether the shop asks questions.
func reportShop(out io.Writer, catalogs []string, s apppkg.Shop) bool {
	publish := "not published on import"
	if s.Publish {
		publish = "published on import"
	}
	fmt.Fprintf(out, "catalogues: %s (%d products, %s)\n", strings.Join(catalogs, ", "), s.Products, publish)
	for _, n := range s.Notes {
		fmt.Fprintf(out, "  %s\n", n)
	}
	if len(s.Questions) > 0 {
		fmt.Fprintf(out, "questions: %d, answered in %s with the names this server gives them\n", len(s.Questions), packageAnswers)
	}
	for _, w := range s.Warnings {
		fmt.Fprintf(out, "  warning: %s\n", w)
	}
	return len(s.Questions) > 0
}

// --- a package set --------------------------------------------------------------

// earlierSet is what an earlier export of a set left in the directory: the folders
// it wrote, and the questions of its shop.
type earlierSet struct {
	folders   []string
	questions map[string]packageQuestion
	// root are the files an earlier set wrote beside its folders.
	root []string
}

// readEarlierSet reads the directory a set is to be written into, as
// readEarlierPackage reads a package's: absent or empty it is the export's, holding
// a set it is an earlier export's and is updated, and holding anything else it is
// refused — a single application's package included, whose files a set would
// otherwise be written around.
func readEarlierSet(dir string) (earlierSet, error) {
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return earlierSet{}, nil
	}
	if err != nil {
		return earlierSet{}, err
	}
	if !info.IsDir() {
		return earlierSet{}, fmt.Errorf("%s is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return earlierSet{}, err
	}
	if len(entries) == 0 {
		return earlierSet{}, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, apppkg.SetFile))
	if errors.Is(err, os.ErrNotExist) {
		if _, single := os.Stat(filepath.Join(dir, packageManifest)); single == nil {
			return earlierSet{}, fmt.Errorf("%s holds one application's package; several applications are written as a set, into an empty directory or into one a set was exported to", dir)
		}
		return earlierSet{}, fmt.Errorf("%s is not empty and holds no package set (no %s); export into an empty directory or into one a set was exported to", dir, apppkg.SetFile)
	}
	if err != nil {
		return earlierSet{}, err
	}
	set, err := apppkg.ReadSet(raw)
	if err != nil {
		return earlierSet{}, fmt.Errorf("%s: %w; mend or delete it, and export again", dir, err)
	}
	earlier := earlierSet{root: []string{apppkg.SetFile, packageCatalogue, packageQuestions, packageAnswers, packageWorkers}}
	for _, p := range set.Packages {
		earlier.folders = append(earlier.folders, p.Path)
	}
	q, err := readOptional(filepath.Join(dir, packageQuestions))
	if err != nil {
		return earlierSet{}, err
	}
	if q != nil {
		if err := json.Unmarshal(q, &earlier.questions); err != nil {
			return earlierSet{}, fmt.Errorf("%s: %w; mend or delete it, and export again", filepath.Join(dir, packageQuestions), err)
		}
	}
	return earlier, nil
}

// exportSet writes several applications as a package set
// (ADR-0593): atlas-packages.json, a folder per
// application holding the package it would be alone, and the catalogues once beside
// them, built against all of the applications — a product bound to a process of any
// of them is carried by that application. wanted empty means every application the
// caller may read, less those the platform manages.
//
// Everything is read before anything is written, so a server that refuses one
// application, or a folder that holds somebody else's files, leaves the directory
// as it was.
func exportSet(api apiClient, out io.Writer, dir string, wanted, catalogs []string) error {
	earlier, err := readEarlierSet(dir)
	if err != nil {
		return err
	}
	c := &exportClient{apiClient: api}
	listed, err := c.applications()
	if err != nil {
		return err
	}
	var apps []applicationEntry
	if len(wanted) == 0 {
		// By name, then id: the same server writes the same set.
		sort.Slice(listed, func(i, j int) bool {
			if listed[i].Name != listed[j].Name {
				return listed[i].Name < listed[j].Name
			}
			return listed[i].ID < listed[j].ID
		})
		for _, a := range listed {
			if !a.Protected {
				apps = append(apps, a)
			}
		}
	}
	for _, want := range wanted {
		app, err := findApplication(listed, want)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(apps, func(a applicationEntry) bool { return a.ID == app.ID }) {
			apps = append(apps, app)
		}
	}
	if len(apps) == 0 {
		return errors.New("no application on this server that you may read")
	}

	type folder struct {
		path    string
		earlier earlierPackage
		exp     exported
	}
	var (
		folders []folder
		set     = apppkg.Set{FormatVersion: apppkg.SetFormatVersion}
		union   exportManifest
		taken   = map[string]bool{}
	)
	for _, app := range apps {
		exp, err := c.export(app)
		if err != nil {
			return err
		}
		f := folder{path: apppkg.Folder(exp.man.Key, taken), exp: exp}
		if f.earlier, err = readEarlierPackage(filepath.Join(dir, f.path)); err != nil {
			return err
		}
		folders = append(folders, f)
		set.Packages = append(set.Packages, apppkg.SetEntry{Path: f.path, Key: exp.man.Key, Name: exp.man.Name})
		union.Processes = append(union.Processes, exp.man.Processes...)
		union.Forms = append(union.Forms, exp.man.Forms...)
		union.Needs = append(union.Needs, exp.man.Needs...)
	}
	// The Workers every application names, once at the root: a Worker is the
	// installation's, and two applications naming it name the same one.
	workers, err := c.workers(workerNames(union))
	if err != nil {
		return err
	}
	index, err := encodeJSON(set)
	if err != nil {
		return err
	}
	root := []sourceEntry{{name: apppkg.SetFile, data: index}}
	wf, err := workers.files()
	if err != nil {
		return err
	}
	root = append(root, wf...)
	var shop apppkg.Shop
	if len(catalogs) > 0 {
		if shop, err = c.shop(catalogs, union, earlier.questions); err != nil {
			return err
		}
		files, err := shopFiles(shop)
		if err != nil {
			return err
		}
		root = append(root, files...)
	}
	// A folder the earlier set wrote and this one does not: its package goes, as far
	// as an export wrote it. Read before the first write, like everything else.
	type dropped struct {
		path    string
		earlier earlierPackage
	}
	var gone []dropped
	for _, p := range earlier.folders {
		if taken[p] {
			continue
		}
		e, err := readEarlierPackage(filepath.Join(dir, p))
		if err != nil {
			return err
		}
		// The manifest too: writePackage leaves it to the export that rewrites it,
		// and nothing rewrites this one.
		e.files = append(e.files, packageManifest)
		gone = append(gone, dropped{path: p, earlier: e})
	}

	for _, f := range folders {
		if err := writePackage(filepath.Join(dir, f.path), f.earlier, f.exp.files); err != nil {
			return err
		}
	}
	if err := writePackage(dir, earlierPackage{files: earlier.root}, root); err != nil {
		return err
	}
	for _, g := range gone {
		if err := writePackage(filepath.Join(dir, g.path), g.earlier, nil); err != nil {
			return err
		}
		// The folder itself goes when the export emptied it; one somebody put a
		// README in stays.
		_ = os.Remove(filepath.Join(dir, g.path))
	}

	for _, f := range folders {
		fmt.Fprintf(out, "%s/: ", f.path)
		f.exp.report(out, workers.carried())
	}
	workers.report(out)
	if len(catalogs) == 0 {
		fmt.Fprintln(out, "no catalogue: the set installs the applications alone")
	} else {
		reportShop(out, catalogs, shop)
	}
	fmt.Fprintf(out, "wrote %s: %d applications\ninstall them with: atlas import --server <target> %s\n", dir, len(folders), dir)
	return nil
}

// exportManifest is what the command reads of the atlas.json the server wrote:
// which artifacts the application holds, and the files they are in.
type exportManifest struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Processes []struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	} `json:"processes"`
	Forms []struct {
		ID   string `json:"id"`
		Path string `json:"path"`
	} `json:"forms"`
	Decisions []struct {
		ID       string `json:"id"`
		ModelRef string `json:"modelRef"`
		Path     string `json:"path"`
	} `json:"decisions"`
	// InformationModels and Architecture name what a format-4 tree carries of the
	// application's architecture (ADR-0528): files an earlier export wrote and a later
	// one has to be able to take away again.
	InformationModels []struct {
		Name string `json:"name"`
		Path string `json:"path"`
	} `json:"informationModels"`
	Architecture string `json:"architecture"`
	// Needs is what the processes read from the installation, as the server read it
	// from its drafts.
	Needs []packageNeed `json:"needs"`
}

// paths are the files the manifest names, each once.
func (m exportManifest) paths() []string {
	var out []string
	add := func(p string) {
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, p := range m.Processes {
		add(p.Path)
	}
	for _, f := range m.Forms {
		add(f.Path)
	}
	for _, d := range m.Decisions {
		add(d.Path)
	}
	for _, im := range m.InformationModels {
		add(im.Path)
	}
	add(m.Architecture)
	return out
}

// models counts the decision models the source carries, one per file.
func (m exportManifest) models() int {
	files := map[string]bool{}
	for _, d := range m.Decisions {
		if d.Path != "" {
			files[d.Path] = true
		}
	}
	return len(files)
}

func exportManifestOf(files []sourceEntry) (exportManifest, error) {
	var man exportManifest
	for _, f := range files {
		if f.name == packageManifest {
			if err := json.Unmarshal(f.data, &man); err != nil {
				return man, fmt.Errorf("the server's %s: %w", packageManifest, err)
			}
			return man, nil
		}
	}
	return man, fmt.Errorf("the server's source archive has no %s", packageManifest)
}

// earlierPackage is what an earlier export left in the directory: the files it
// wrote, so this one removes those it no longer writes, and the questions, whose
// wording somebody may have improved since.
type earlierPackage struct {
	files     []string
	questions map[string]packageQuestion
}

// readEarlierPackage reads the directory an export is to write. Absent or empty, it
// is the export's. Holding a package, it is an earlier export's — the way a package
// is kept in git — and is updated. Holding anything else, it is somebody's, and the
// export is refused rather than mixed into it.
func readEarlierPackage(dir string) (earlierPackage, error) {
	info, err := os.Stat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return earlierPackage{}, nil
	}
	if err != nil {
		return earlierPackage{}, err
	}
	if !info.IsDir() {
		return earlierPackage{}, fmt.Errorf("%s is not a directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return earlierPackage{}, err
	}
	if len(entries) == 0 {
		return earlierPackage{}, nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, packageManifest))
	if errors.Is(err, os.ErrNotExist) {
		return earlierPackage{}, fmt.Errorf("%s is not empty and holds no package (no %s); export into an empty directory or into one an export wrote", dir, packageManifest)
	}
	if err != nil {
		return earlierPackage{}, err
	}
	var man exportManifest
	if err := json.Unmarshal(raw, &man); err != nil {
		return earlierPackage{}, fmt.Errorf("%s: %w", filepath.Join(dir, packageManifest), err)
	}
	earlier := earlierPackage{files: []string{packageCatalogue, packageQuestions, packageAnswers, packageConstants, packageWorkers}}
	for _, p := range man.paths() {
		// Only what lies inside: a manifest naming ../x does not get x deleted.
		if filepath.IsLocal(filepath.FromSlash(p)) {
			earlier.files = append(earlier.files, p)
		}
	}
	q, err := readOptional(filepath.Join(dir, packageQuestions))
	if err != nil {
		return earlierPackage{}, err
	}
	if q != nil {
		if err := json.Unmarshal(q, &earlier.questions); err != nil {
			return earlierPackage{}, fmt.Errorf("%s: %w; mend or delete it, and export again", filepath.Join(dir, packageQuestions), err)
		}
	}
	return earlier, nil
}

// writePackage writes the files, then removes what the earlier export wrote and
// this one does not. In that order, a write that fails leaves a file too many,
// never one too few.
func writePackage(dir string, earlier earlierPackage, files []sourceEntry) error {
	written := map[string]bool{}
	for _, f := range files {
		target := filepath.Join(dir, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, f.data, 0o644); err != nil {
			return err
		}
		written[f.name] = true
	}
	for _, p := range earlier.files {
		if written[p] {
			continue
		}
		if err := os.Remove(filepath.Join(dir, filepath.FromSlash(p))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// A folder the export emptied goes too; one with anything else in it stays.
		for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
			if os.Remove(filepath.Join(dir, filepath.FromSlash(d))) != nil {
				break
			}
		}
	}
	return nil
}

// unpackSource reads the source archive the server answered. It holds the server's
// own layout, but it is still read as data: a path that would land outside the
// package is refused, not written.
func unpackSource(archive []byte) ([]sourceEntry, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, errors.New("the server's source archive is not a gzip stream")
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	var files []sourceEntry
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, errors.New("the server's source archive is corrupt")
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if len(files) >= maxExportEntries {
			return nil, errors.New("the server's source archive has too many files")
		}
		name := path.Clean(hdr.Name)
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return nil, fmt.Errorf("the server's source archive names %q, which is outside the package", hdr.Name)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("the server's source archive: %s: %w", name, err)
		}
		files = append(files, sourceEntry{name: name, data: data})
	}
}

// encodeJSON writes a package file as every package file is written.
func encodeJSON(v any) ([]byte, error) { return apppkg.EncodeJSON(v) }

// --- the shop -----------------------------------------------------------------

// shop exports the catalogues and makes them a package's (apppkg.BuildShop): the
// processes the application carries are left to it, the groups and people become
// questions, and what cannot travel is named.
func (c *exportClient) shop(ids []string, man exportManifest, earlier map[string]packageQuestion) (apppkg.Shop, error) {
	parts := make([]apppkg.Part, 0, len(ids))
	for _, id := range ids {
		doc, err := c.catalogue(id)
		if err != nil {
			return apppkg.Shop{}, err
		}
		released, err := c.released(id)
		if err != nil {
			return apppkg.Shop{}, err
		}
		parts = append(parts, apppkg.Part{ID: id, Document: doc, Released: released})
	}
	var app apppkg.Application
	for _, p := range man.Processes {
		app.Processes = append(app.Processes, p.ID)
	}
	for _, f := range man.Forms {
		app.Forms = append(app.Forms, f.ID)
	}
	dir, err := c.directory()
	if err != nil {
		return apppkg.Shop{}, err
	}
	return apppkg.BuildShop(parts, app, dir, earlier)
}

// --- the client ---------------------------------------------------------------

type exportClient struct {
	apiClient
}

type applicationEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
	// Protected marks an application the platform manages (ADR-0122). Every
	// installation brings its own, so --all leaves it out.
	Protected bool `json:"protected"`
}

// applications lists the applications the caller may read.
func (c *exportClient) applications() ([]applicationEntry, error) {
	var apps []applicationEntry
	err := c.do(http.MethodGet, "/api/v1/applications", nil, &apps)
	return apps, err
}

// application finds the application by id, then by key, then by a name only one
// application carries.
func (c *exportClient) application(want string) (applicationEntry, error) {
	apps, err := c.applications()
	if err != nil {
		return applicationEntry{}, err
	}
	return findApplication(apps, want)
}

func findApplication(apps []applicationEntry, want string) (applicationEntry, error) {
	for _, a := range apps {
		if a.ID == want {
			return a, nil
		}
	}
	for _, a := range apps {
		if a.Key != "" && a.Key == want {
			return a, nil
		}
	}
	var named []applicationEntry
	for _, a := range apps {
		if a.Name == want {
			named = append(named, a)
		}
	}
	switch len(named) {
	case 1:
		return named[0], nil
	case 0:
		return applicationEntry{}, fmt.Errorf("no application with the key, id or name %q on this server that you may read", want)
	default:
		ids := make([]string, 0, len(named))
		for _, a := range named {
			ids = append(ids, a.ID)
		}
		sort.Strings(ids)
		return applicationEntry{}, fmt.Errorf("%d applications are named %q; name one by its id: %s", len(named), want, strings.Join(ids, ", "))
	}
}

func (c *exportClient) source(id string) ([]sourceEntry, error) {
	raw, err := c.fetch("/api/v1/applications/" + url.PathEscape(id) + "/source")
	if err != nil {
		return nil, err
	}
	return unpackSource(raw)
}

// catalogue is the catalogue's document with the processes its products are bound
// to, decoded as data: numbers stay as the server wrote them.
func (c *exportClient) catalogue(id string) (map[string]any, error) {
	p := "/api/v1/catalogs/" + url.PathEscape(id) + "/document?processes=true"
	raw, err := c.fetch(p)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := apppkg.Decode(raw, &doc); err != nil {
		return nil, fmt.Errorf("GET %s: decode response: %w", p, err)
	}
	return doc, nil
}

// released reports whether the catalogue has a release here. Only a shop whose
// catalogues are all published here is published by the import: one still being
// built would otherwise be refused there for what is unfinished here.
func (c *exportClient) released(id string) (bool, error) {
	var releases []json.RawMessage
	err := c.do(http.MethodGet, "/api/v1/catalogs/"+url.PathEscape(id)+"/releases", nil, &releases)
	return len(releases) > 0, err
}

func (c *exportClient) directory() ([]directoryEntry, error) { return c.apiClient.directory() }
