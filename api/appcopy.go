package api

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/api/capability"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/importplan"
)

// Copying an application inside one server (ADR-draft-application-copy).
//
// Export and import cannot do it: an import finds its application by the portable
// key, and a process, form or decision reference is one record per id on the whole
// server, so a tree brought back either updates the application it came from or
// stops at artifacts another application holds. A copy is therefore the export's
// tree, given a new key and new ids before the import's own writer files it:
//
//   - every process of the application takes its id plus one suffix (_copy, _copy2,
//     … or the caller's), and every reference to it inside the application's
//     processes follows — the <process id>, a participant's processRef, a call
//     activity's processId, the diagram plane's bpmnElement;
//   - every form takes its id plus the same suffix, and every formId naming it
//     follows;
//   - every decision reference becomes a new record pointing at the same model:
//     a model is the decision's logic under a handle, and a copy of the logic would
//     need a decision id of its own inside the DMN as well, which a process names
//     and which the engine resolves by that id alone;
//   - realizations follow the processes; the copy proposes nothing to the capability
//     map, it only realizes what the map already has.
//
// What the tree does not carry is not copied: releases, deployments, instances,
// members, start grants, decision drafts and Panorama models.
//
// Design-time state throughout: sidecar records, nothing in the event log (I2, I4).

// maxCopySuffix bounds the automatic suffix: _copy, then _copy2 to _copy99.
const maxCopySuffix = 99

// copySuffixPattern is what a chosen suffix may hold: characters every BPMN id
// (an XML NCName after its first character) and every form id may carry, so the
// suffix cannot turn a valid id into an invalid one or break an attribute.
var copySuffixPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)

// validCopySuffix reports whether a chosen suffix may be appended to ids.
func validCopySuffix(s string) bool { return copySuffixPattern.MatchString(s) }

// copyIDs maps each artifact id of the source to the copy's.
type copyIDs struct {
	processes map[string]string
	forms     map[string]string
	decisions map[string]string
}

// refs flattens the mapping into the kind:id refs an import plan speaks.
func (ids copyIDs) refs() map[string]string {
	out := map[string]string{}
	for k, v := range ids.processes {
		out["process:"+k] = v
	}
	for k, v := range ids.forms {
		out["form:"+k] = v
	}
	for k, v := range ids.decisions {
		out["decision:"+k] = v
	}
	return out
}

// copyTaken is every id the server already uses, per kind.
type copyTaken struct {
	// processes holds draft ids and every process id ever deployed: a deployed
	// process with no draft still owns its id, and a copy deployed under it would
	// become that process's next version.
	processes map[string]bool
	forms     map[string]bool
	decisions map[string]bool
}

// copyTakenOnLoop reads the ids in use. Runs on the run loop.
func (s *Server) copyTakenOnLoop() (copyTaken, error) {
	taken := copyTaken{processes: map[string]bool{}, forms: map[string]bool{}, decisions: map[string]bool{}}
	drafts, err := s.drafts.LoadAll()
	if err != nil {
		return taken, err
	}
	for _, d := range drafts {
		taken.processes[d.ProcessID] = true
	}
	for pid := range s.versions {
		taken.processes[pid] = true
	}
	forms, err := s.forms.LoadAll()
	if err != nil {
		return taken, err
	}
	for _, f := range forms {
		taken.forms[f.ID] = true
	}
	refs, err := s.dmnrefs.LoadAll()
	if err != nil {
		return taken, err
	}
	for _, r := range refs {
		taken.decisions[r.ID] = true
	}
	return taken, nil
}

// clashes names, as refs, the ids of a mapping that are taken now.
func (ids copyIDs) clashes(taken copyTaken) []string {
	var out []string
	for _, v := range ids.processes {
		if taken.processes[v] {
			out = append(out, "process:"+v)
		}
	}
	for _, v := range ids.forms {
		if taken.forms[v] {
			out = append(out, "form:"+v)
		}
	}
	for _, v := range ids.decisions {
		if taken.decisions[v] {
			out = append(out, "decision:"+v)
		}
	}
	sort.Strings(out)
	return out
}

// planCopyIDs chooses the copy's ids. Processes and forms take one suffix, the
// same for all, so the copy's ids read as one family: the caller's when given —
// refused, never changed, when an id it gives is taken — else the first of _copy,
// _copy2, … that leaves every id free. Decision references take freshly minted ids,
// as any new reference does.
func planCopyIDs(processIDs, formIDs, decisionIDs []string, taken copyTaken, suffix string, mint func() (string, error)) (copyIDs, error) {
	candidates := []string{suffix}
	if suffix == "" {
		candidates = []string{"_copy"}
		for n := 2; n <= maxCopySuffix; n++ {
			candidates = append(candidates, "_copy"+strconv.Itoa(n))
		}
	}
	with := func(ids []string, sfx string) map[string]string {
		out := make(map[string]string, len(ids))
		for _, id := range ids {
			out[id] = id + sfx
		}
		return out
	}
	var ids copyIDs
	found := false
	for _, sfx := range candidates {
		ids = copyIDs{processes: with(processIDs, sfx), forms: with(formIDs, sfx)}
		clash := ids.clashes(taken)
		if len(clash) == 0 {
			found = true
			break
		}
		if suffix != "" {
			return copyIDs{}, sourceRefusal{http.StatusConflict, fmt.Sprintf(
				"the suffix %q gives ids this server already uses (%s); choose another idSuffix", suffix, strings.Join(clash, ", "))}
		}
	}
	if !found {
		return copyIDs{}, sourceRefusal{http.StatusConflict, fmt.Sprintf(
			"no suffix from _copy to _copy%d gives ids this server does not use yet; choose an idSuffix", maxCopySuffix)}
	}
	ids.decisions = make(map[string]string, len(decisionIDs))
	used := map[string]bool{}
	for _, id := range decisionIDs {
		for attempt := 0; ; attempt++ {
			if attempt == 10 {
				return copyIDs{}, fmt.Errorf("could not mint a free id for decision reference %q", id)
			}
			n, err := mint()
			if err != nil {
				return copyIDs{}, fmt.Errorf("mint decision reference id: %w", err)
			}
			if !taken.decisions[n] && !used[n] {
				ids.decisions[id], used[n] = n, true
				break
			}
		}
	}
	return ids, nil
}

// startTag is one start element of a document: its bytes [start, end) and the
// element as the decoder read it.
type startTag struct {
	start, end int
	el         xml.StartElement
}

// startTags lists a document's start elements with their byte spans. It reads the
// document with the XML decoder, so markup inside a comment, a CDATA section or a
// processing instruction is never mistaken for an element, and it refuses a
// document that is not well-formed.
func startTags(doc []byte) ([]startTag, error) {
	d := xml.NewDecoder(bytes.NewReader(doc))
	var out []startTag
	for {
		off := d.InputOffset()
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok {
			out = append(out, startTag{start: int(off), end: int(d.InputOffset()), el: se})
		}
	}
}

// processIDsOf names the processes a BPMN document declares, in document order. A
// collaboration declares one per pool.
func processIDsOf(doc []byte) ([]string, error) {
	tags, err := startTags(doc)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, t := range tags {
		if t.el.Name.Local != "process" {
			continue
		}
		for _, a := range t.el.Attr {
			if a.Name.Space == "" && a.Name.Local == "id" && a.Value != "" {
				ids = append(ids, a.Value)
			}
		}
	}
	return ids, nil
}

// attrPattern finds one attribute inside a start tag: the whitespace before it, its
// name, the equals sign with its spacing, and its value in either quote.
var attrPattern = regexp.MustCompile(`(\s)([A-Za-z_][\w.:-]*)(\s*=\s*)(?:"([^"]*)"|'([^']*)')`)

// rewriteCopyBPMN points a process of the copy at the copy. It rewrites the value of
// exactly the attributes that name a process or a form by id, and only where the
// value is one the mapping holds:
//
//   - id on a <process>, processRef on any element, processId on a <calledElement>;
//   - bpmnElement on any element, when it names a process this document declares —
//     an element of this document whose id happens to equal another document's
//     process is that element, and is left with everything pointing at it;
//   - formId on a <formDefinition>.
//
// Everything else is left byte for byte as it was: element ids, the diagram, the
// formatting, a FEEL expression that computes a process id at runtime. The document
// is not re-serialized, because re-encoding XML would rewrite namespaces and
// whitespace the person who drew it chose.
func rewriteCopyBPMN(doc []byte, processes, forms map[string]string) ([]byte, error) {
	tags, err := startTags(doc)
	if err != nil {
		return nil, err
	}
	declared := map[string]bool{}
	for _, t := range tags {
		if t.el.Name.Local != "process" {
			continue
		}
		for _, a := range t.el.Attr {
			if a.Name.Space == "" && a.Name.Local == "id" {
				declared[a.Value] = true
			}
		}
	}
	target := func(element, attr, value string) (string, bool) {
		var m map[string]string
		switch {
		case attr == "id" && element == "process", attr == "processRef",
			attr == "processId" && element == "calledElement":
			m = processes
		case attr == "bpmnElement" && declared[value]:
			m = processes
		case attr == "formId" && element == "formDefinition":
			m = forms
		default:
			return "", false
		}
		v, ok := m[value]
		return v, ok
	}
	var out bytes.Buffer
	out.Grow(len(doc))
	last := 0
	for _, t := range tags {
		tag := doc[t.start:t.end]
		matches := attrPattern.FindAllSubmatchIndex(tag, -1)
		for _, m := range matches {
			name := string(tag[m[4]:m[5]])
			vs, ve := m[8], m[9] // the double-quoted value
			if vs < 0 {
				vs, ve = m[10], m[11] // the single-quoted one
			}
			repl, ok := target(t.el.Name.Local, name, string(tag[vs:ve]))
			if !ok {
				continue
			}
			out.Write(doc[last : t.start+vs])
			out.WriteString(repl)
			last = t.start + ve
		}
	}
	out.Write(doc[last:])
	return out.Bytes(), nil
}

// copySourceTree turns an application's exported tree into its copy's: the new
// name, the new ids throughout, decisions as references alone (the model files are
// dropped, so nothing is written under a handle the source resolves), and
// realizations without proposals. It answers the model handles the copy's decisions
// share with the source. The manifest keeps the source's key; the copy's is derived
// on the run loop, where the keys in use are known. Pure, like buildSourceTree.
func copySourceTree(files []sourceFile, name string, ids copyIDs) ([]sourceFile, []string, error) {
	if len(files) == 0 || files[0].Path != manifestPath {
		return nil, nil, fmt.Errorf("the tree does not start with %s", manifestPath)
	}
	var man sourceManifest
	if err := json.Unmarshal(files[0].Data, &man); err != nil {
		return nil, nil, fmt.Errorf("read manifest: %w", err)
	}
	data := make(map[string][]byte, len(files))
	for _, f := range files {
		data[f.Path] = f.Data
	}
	man.Name = name
	for i, p := range man.Processes {
		id, ok := ids.processes[p.ID]
		if !ok {
			return nil, nil, fmt.Errorf("process %q has no id in the copy", p.ID)
		}
		doc, err := rewriteCopyBPMN(data[p.Path], ids.processes, ids.forms)
		if err != nil {
			return nil, nil, fmt.Errorf("process %q: %w", p.ID, err)
		}
		man.Processes[i].ID, data[p.Path] = id, doc
	}
	for i, f := range man.Forms {
		id, ok := ids.forms[f.ID]
		if !ok {
			return nil, nil, fmt.Errorf("form %q has no id in the copy", f.ID)
		}
		man.Forms[i].ID = id
	}
	dropped := map[string]bool{}
	sharedSet := map[string]bool{}
	for i, d := range man.Decisions {
		id, ok := ids.decisions[d.ID]
		if !ok {
			return nil, nil, fmt.Errorf("decision reference %q has no id in the copy", d.ID)
		}
		if d.Path != "" {
			dropped[d.Path] = true
		}
		man.Decisions[i].ID, man.Decisions[i].Path = id, ""
		if d.ModelRef != "" {
			sharedSet[d.ModelRef] = true
		}
	}
	if man.Architecture != "" {
		var arch sourceArchitecture
		if err := json.Unmarshal(data[man.Architecture], &arch); err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", man.Architecture, err)
		}
		for i, r := range arch.Realizations {
			if id, ok := ids.processes[r.ProcessID]; ok && r.Kind == capability.RealizationProcess {
				arch.Realizations[i].ProcessID = id
			}
		}
		arch.Capabilities, arch.ValueStreams = []capability.Capability{}, []capability.ValueStream{}
		doc, err := json.MarshalIndent(arch, "", "  ")
		if err != nil {
			return nil, nil, fmt.Errorf("render architecture: %w", err)
		}
		data[man.Architecture] = newlineTerminated(doc)
	}
	manifest, err := json.MarshalIndent(man, "", "  ")
	if err != nil {
		return nil, nil, fmt.Errorf("render manifest: %w", err)
	}
	data[manifestPath] = newlineTerminated(manifest)

	out := make([]sourceFile, 0, len(files))
	for _, f := range files {
		if dropped[f.Path] {
			continue
		}
		out = append(out, sourceFile{Path: f.Path, Data: data[f.Path]})
	}
	shared := make([]string, 0, len(sharedSet))
	for h := range sharedSet {
		shared = append(shared, h)
	}
	sort.Strings(shared)
	return out, shared, nil
}

// preparedCopy is the copy's tree as the import's writer takes it: parsed, with what its
// processes need of the installation and the constants it offers, and the models the
// copy shares with its source.
type preparedCopy struct {
	man     sourceManifest
	byPath  map[string][]byte
	shared  []string
	needs   []sourceNeed
	unread  []string
	offered []heldConstant
}

// prepareCopyTree rewrites the source's tree for the copy and reads it back as an
// import reads an uploaded one, so the copy is held to every check a tree is. It
// compiles the processes to name their needs, so it runs off the run loop.
func prepareCopyTree(files []sourceFile, name string, ids copyIDs) (preparedCopy, error) {
	var tree preparedCopy
	files, shared, err := copySourceTree(files, name, ids)
	if err != nil {
		return tree, err
	}
	if tree.man, tree.byPath, err = parseSourceTree(files); err != nil {
		return tree, err
	}
	sources := make([]needSource, 0, len(tree.man.Processes))
	for _, p := range tree.man.Processes {
		sources = append(sources, needSource{ID: p.ID, XML: tree.byPath[p.Path]})
	}
	tree.needs, tree.unread = needsOf(sources)
	// parseSourceTree has read the constants already; reading them again cannot fail.
	tree.offered, _ = treeConstants(tree.man, tree.byPath)
	tree.shared = shared
	return tree, nil
}

// appCopyResult is the answer of a copy: the import result of the copy's tree —
// what was created, the needs, the constants set or not — plus where it came from,
// the id each artifact took and the models the copy shares with its source.
type appCopyResult struct {
	sourceImportResult
	SourceID string `json:"sourceId"`
	// IDs maps each source artifact, as a ref (process:<id>, form:<id>,
	// decision:<id>), to the copy's id.
	IDs map[string]string `json:"ids"`
	// SharedModels names the decision models the copy's references point at: the
	// source's, not copies. Changing one changes both applications' decisions.
	SharedModels []string `json:"sharedModels"`
}

// handleCopyApplication copies an application into a new one on this server.
// POST /api/v1/applications/{id}/copy, body {"name", "idSuffix"?, "constants"?,
// "dryRun"?}.
//
// Viewer on the source is enough: a viewer may export it, and may create an
// application from any tree, so a copy grants nothing the two steps do not. The
// copy is created as an import creates an application — private, owned by the
// caller — and its constants are set only for an administrator, as an import sets
// them; anyone else is told which were not set. The protected system application is
// not copied: its processes run Worker Types only it may run, and a copy of them
// could never be published.
//
// The records are read on the run loop, the tree rendered and rewritten off it
// (rendering compiles the drafts), and the copy written in a second turn that checks
// again that every id it takes is still free.
func (s *Server) handleCopyApplication(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var payload struct {
		Name      string `json:"name"`
		IDSuffix  string `json:"idSuffix"`
		Constants *bool  `json:"constants"`
		DryRun    bool   `json:"dryRun"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	name := strings.TrimSpace(payload.Name)
	if name == "" {
		httpapi.Error(w, http.StatusBadRequest, "the copy's name is required")
		return
	}
	if payload.IDSuffix != "" && !validCopySuffix(payload.IDSuffix) {
		httpapi.Error(w, http.StatusBadRequest, "idSuffix may hold only letters, digits, '_', '-' and '.', at most 40 of them")
		return
	}
	withConstants := payload.Constants == nil || *payload.Constants

	src, code, msg := s.authorizeProject(r, r.PathValue("id"), ScopeRoleViewer)
	if code != 0 {
		httpapi.Error(w, code, msg)
		return
	}
	if src.Protected {
		httpapi.Error(w, http.StatusForbidden, "the protected system application cannot be copied")
		return
	}

	var (
		rec     sourceRecords
		taken   copyTaken
		loadErr error
	)
	s.do(func() {
		if rec, loadErr = s.loadApplicationSource(src, withConstants); loadErr != nil {
			return
		}
		taken, loadErr = s.copyTakenOnLoop()
	})
	if loadErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "copy application: "+loadErr.Error())
		return
	}

	files, err := rec.tree()
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "copy application: "+err.Error())
		return
	}
	var processIDs, formIDs, decisionIDs []string
	seen := map[string]bool{}
	for _, d := range rec.drafts {
		declared, err := processIDsOf([]byte(d.XML))
		if err != nil {
			httpapi.Error(w, http.StatusUnprocessableEntity, fmt.Sprintf(
				"the application cannot be copied: process %q is not well-formed BPMN (%s); fix or remove it first", d.ProcessID, err))
			return
		}
		for _, id := range append([]string{d.ProcessID}, declared...) {
			if !seen[id] {
				seen[id] = true
				processIDs = append(processIDs, id)
			}
		}
	}
	for _, f := range rec.forms {
		formIDs = append(formIDs, f.ID)
	}
	for _, d := range rec.refs {
		decisionIDs = append(decisionIDs, d.ID)
	}
	ids, err := planCopyIDs(processIDs, formIDs, decisionIDs, taken, payload.IDSuffix, newID)
	if err != nil {
		writeCopyError(w, err)
		return
	}
	tree, err := prepareCopyTree(files, name, ids)
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "copy application: "+err.Error())
		return
	}
	man, byPath := tree.man, tree.byPath

	caller := s.sourceCallerFor(r)
	// The copy proposes nothing to the capability map: a realization whose capability
	// the map no longer has is left out rather than asked about.
	decide := importplan.Decisions{DryRun: payload.DryRun, OmitAll: true}
	var (
		res      sourceImportResult
		applyErr error
	)
	s.do(func() {
		now, err := s.copyTakenOnLoop()
		if err != nil {
			applyErr = err
			return
		}
		if clash := ids.clashes(now); len(clash) > 0 {
			applyErr = sourceRefusal{http.StatusConflict, fmt.Sprintf(
				"ids the copy would take were taken while it was prepared (%s); copy again", strings.Join(clash, ", "))}
			return
		}
		if man.Key, applyErr = s.deriveApplicationKey(project{Name: name}); applyErr != nil {
			return
		}
		if res, applyErr = s.applySourceTree(man, byPath, caller, decide); applyErr == nil {
			res.Needs = s.answerNeedsOnLoop(res.ApplicationID, tree.needs, pendingConstants(res, tree.offered))
			res.NeedsUnread = tree.unread
		}
	})
	if applyErr != nil {
		writeCopyError(w, applyErr)
		return
	}
	httpapi.JSON(w, http.StatusOK, appCopyResult{
		sourceImportResult: res, SourceID: src.ID, IDs: ids.refs(), SharedModels: tree.shared,
	})
}

// writeCopyError answers a copy that did not happen: a refusal with its own status,
// a plan that stopped (which a copy of new ids should never meet) as a conflict with
// the plan, anything else as the server's failure.
func writeCopyError(w http.ResponseWriter, err error) {
	var (
		refusal   sourceRefusal
		undecided sourceUndecided
	)
	switch {
	case errors.As(err, &refusal):
		httpapi.Error(w, refusal.status, refusal.msg)
	case errors.As(err, &undecided):
		httpapi.JSON(w, http.StatusConflict, map[string]any{
			"error": undecided.Error(), "undecided": undecided.refs, "plan": undecided.plan,
		})
	default:
		httpapi.Error(w, http.StatusInternalServerError, "copy application: "+err.Error())
	}
}
