package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/httpapi"
)

// projectView is the JSON shape of a project for the Modeler. Artifacts is the
// number of design-time artifacts currently tagged with this project, including
// Panorama architecture models. OwnerID, Visibility, and Members are the
// ADR-0071 sharing scope;
// MyRole is the caller's own effective role, so the UI can gate its sharing
// controls (hide "Share" from a viewer, "Delete" from a non-owner, …) without
// re-deriving the rule client-side.
type projectView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Key is the portable application key (ADR-0134), empty until one is derived.
	Key        string          `json:"key,omitempty"`
	OwnerID    string          `json:"ownerId,omitempty"`
	Visibility string          `json:"visibility"`
	Members    []projectMember `json:"members"`
	MyRole     string          `json:"myRole"`
	Protected  bool            `json:"protected"`
	CreatedAt  int64           `json:"createdAt"`
	UpdatedAt  int64           `json:"updatedAt"`
	Artifacts  int             `json:"artifacts"`
}

// projectViewFor renders a project for the requesting principal. It normalizes
// Members to a non-nil slice and defaults an empty (pre-scopes) Visibility to
// private, so the JSON shape is stable, and stamps MyRole from the same pure
// access rule the handlers enforce.
func (s *Server) projectViewFor(r *http.Request, p project, artifacts int) projectView {
	vis := p.Visibility
	if vis == "" {
		vis = VisibilityPrivate
	}
	members := p.Members
	if members == nil {
		members = []projectMember{}
	}
	return projectView{
		ID:         p.ID,
		Name:       p.Name,
		Key:        p.Key,
		OwnerID:    p.OwnerID,
		Visibility: vis,
		Members:    members,
		MyRole:     p.effectiveRole(httpapi.PrincipalFrom(r.Context()), s.authEnabled),
		Protected:  p.Protected,
		CreatedAt:  p.CreatedAt,
		UpdatedAt:  p.UpdatedAt,
		Artifacts:  artifacts,
	}
}

// newID mints a random, URL-safe id for design-time artifacts (projects, DMN
// references). These are organizational state, not engine facts (ADR-0034), so a
// server-generated random id is fine — it never enters the event log and is not
// replayed.
func newID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// handleCreateProject creates a named project. Body: {"name": "..."}.
func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var payload struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	name := strings.TrimSpace(payload.Name)
	if name == "" {
		httpapi.Error(w, http.StatusBadRequest, "project name is required")
		return
	}
	id, err := newID()
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "generate id: "+err.Error())
		return
	}
	now := time.Now().Unix()
	// A new project is private to its creator (ADR-0071). Under auth the owner is
	// the signed-in principal; with auth off there is no principal, so the project
	// is ownerless and the open single-user server treats it as fully accessible.
	rec := project{ID: id, Name: name, Visibility: VisibilityPrivate, CreatedAt: now, UpdatedAt: now}
	if p := httpapi.PrincipalFrom(r.Context()); p != nil {
		rec.OwnerID = p.UserID
	}
	var saveErr error
	s.do(func() {
		// The portable key (ADR-0134) is assigned here so a new application has one
		// from the start; it is derived from the name once and then never changes,
		// because it is the identity a repository is matched on across servers.
		if rec.Key, saveErr = s.deriveApplicationKey(rec); saveErr != nil {
			return
		}
		if saveErr = s.projects.Save(rec); saveErr == nil {
			s.noteApplication(rec)
		}
	})
	if saveErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "create project: "+saveErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, s.projectViewFor(r, rec, 0))
}

// handleListProjects lists the projects the caller may see (oldest first) with a
// live count of the artifacts tagged into each. Under auth a project the caller
// has no role on is filtered out entirely — the same information hiding the
// per-project 404 gives — so a private project never appears in another user's
// list (ADR-0071). With auth off every project is listed (open, single-user).
func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	list := []projectView{}
	// The drafts and the rule references are only counted here, and are read off the
	// run loop (see handleListDrafts): decoding every model on the server while
	// holding the single writer is what made the Modeler wait.
	drafts, loadErr := s.drafts.LoadAll()
	if loadErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "list projects: "+loadErr.Error())
		return
	}
	refs, loadErr := s.dmnrefs.LoadAll()
	if loadErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "list projects: "+loadErr.Error())
		return
	}
	s.do(func() {
		var projs []project
		if projs, loadErr = s.projects.LoadAll(); loadErr != nil {
			return
		}
		counts := map[string]int{}
		for _, d := range drafts {
			if d.ProjectID != "" {
				counts[d.ProjectID]++
			}
		}
		for _, rec := range refs {
			if rec.ProjectID != "" {
				counts[rec.ProjectID]++
			}
		}
		panoramaCounts, err := s.panorama.CountsByApplicationOnLoop()
		if err != nil {
			loadErr = err
			return
		}
		for applicationID, count := range panoramaCounts {
			counts[applicationID] += count
		}
		for _, p := range projs {
			if scopeRank(p.effectiveRole(httpapi.PrincipalFrom(r.Context()), s.authEnabled)) == 0 {
				continue
			}
			list = append(list, s.projectViewFor(r, p, counts[p.ID]))
		}
	})
	if loadErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "list projects: "+loadErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, list)
}

// handleUpdateProject updates a project's mutable fields. Body may carry any of
// {"name","visibility","ownerId"}; at least one is required. Renaming, changing
// visibility (private/shared), and transferring ownership all require the owner
// role (ADR-0071) — under auth off the open server treats every caller as owner,
// so a name-only PATCH keeps working exactly as before. A transfer must name an
// existing user.
func (s *Server) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var payload struct {
		Name       *string `json:"name"`
		Visibility *string `json:"visibility"`
		OwnerID    *string `json:"ownerId"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if payload.Name == nil && payload.Visibility == nil && payload.OwnerID == nil {
		httpapi.Error(w, http.StatusBadRequest, "no fields to update")
		return
	}
	var name string
	if payload.Name != nil {
		if name = strings.TrimSpace(*payload.Name); name == "" {
			httpapi.Error(w, http.StatusBadRequest, "project name cannot be empty")
			return
		}
	}
	if payload.Visibility != nil && *payload.Visibility != VisibilityPrivate && *payload.Visibility != VisibilityShared {
		httpapi.Error(w, http.StatusBadRequest, `visibility must be "private" or "shared"`)
		return
	}
	var (
		notFound            bool
		forbidden           int
		fmsg                string
		ownerMissing        bool
		getErr, saveErr     error
		lookupErr, countErr error
		view                projectView
	)
	s.do(func() {
		rec, ok, e := s.projects.Get(id)
		if e != nil {
			getErr = e
			return
		}
		if !ok {
			notFound = true
			return
		}
		if code, msg := s.checkProjectRole(r, rec, ScopeRoleOwner); code != 0 {
			forbidden, fmsg = code, msg
			return
		}
		if code, msg := protectedGuard(rec); code != 0 {
			forbidden, fmsg = code, msg
			return
		}
		if payload.OwnerID != nil && s.authEnabled {
			if _, ok, e := s.users.Get(*payload.OwnerID); e != nil {
				lookupErr = e
				return
			} else if !ok {
				ownerMissing = true
				return
			}
		}
		// Old values, captured before mutation, so the audit entries below record the
		// actual transition and only when something changed (ADR-0184).
		oldVisibility := rec.Visibility
		if oldVisibility == "" {
			oldVisibility = VisibilityPrivate
		}
		oldOwner := rec.OwnerID
		if payload.Name != nil {
			rec.Name = name
		}
		if payload.Visibility != nil {
			rec.Visibility = *payload.Visibility
		}
		if payload.OwnerID != nil {
			// Ownership transfer (ADR-0071). The new owner holds the implicit owner
			// role, so drop any explicit grant they had — the owner is never also a
			// listed member, the same invariant handleSetProjectMember enforces on the
			// add path. Matching by id alone is safe: a user id and a group id never
			// collide (distinct usr_/grp_ prefixes). The previous owner is left with no
			// grant on purpose: a transfer is a clean handoff, so an owner who wants
			// continued access shares the project before transferring it.
			rec.Members = removeMember(rec.Members, *payload.OwnerID)
			rec.OwnerID = *payload.OwnerID
		}
		rec.UpdatedAt = time.Now().Unix()
		if saveErr = s.projects.Save(rec); saveErr != nil {
			return
		}
		s.noteApplication(rec)
		// Audit the access-control changes — visibility flips and ownership transfers,
		// each only when the value actually changed (ADR-0184). A
		// rename is not an access change and is not recorded.
		if payload.Visibility != nil && *payload.Visibility != oldVisibility {
			if saveErr = s.recordGrantAudit(r, grantAudit{
				ApplicationID: id, Action: GrantActionVisibility,
				From: oldVisibility, To: *payload.Visibility,
			}); saveErr != nil {
				return
			}
		}
		if payload.OwnerID != nil && *payload.OwnerID != oldOwner {
			if saveErr = s.recordGrantAudit(r, grantAudit{
				ApplicationID: id, Action: GrantActionTransfer,
				From: oldOwner, To: *payload.OwnerID,
			}); saveErr != nil {
				return
			}
		}
		n, e := s.countArtifactsInProject(id)
		if e != nil {
			countErr = e
			return
		}
		view = s.projectViewFor(r, rec, n)
	})
	switch {
	case getErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read project: "+getErr.Error())
	case notFound:
		httpapi.Error(w, http.StatusNotFound, "no project with that id")
	case forbidden != 0:
		httpapi.Error(w, forbidden, fmsg)
	case lookupErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "look up new owner: "+lookupErr.Error())
	case ownerMissing:
		httpapi.Error(w, http.StatusBadRequest, "no user with that id")
	case saveErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "update project: "+saveErr.Error())
	case countErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "count artifacts: "+countErr.Error())
	default:
		httpapi.JSON(w, http.StatusOK, view)
	}
}

// handleDeleteProject removes a project. Deleting requires the owner role
// (ADR-0071); it stays idempotent, so deleting an absent project — one a caller
// cannot see is indistinguishable from one that is gone — still succeeds.
// Artifacts tagged with the id are intentionally left in place; they read as
// Ungrouped once the project is gone (ADR-0034). With purge=true they go with it,
// running instances included (purgeApplication).
func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	purge, err := boolQuery(r.URL.Query().Get("purge"), "purge")
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if purge {
		s.purgeApplication(w, r, id)
		return
	}
	var (
		notFound        bool
		panoramaBlocked bool
		held            int
		forbidden       int
		fmsg            string
		getErr          error
		delErr          error
	)
	s.do(func() {
		rec, ok, e := s.projects.Get(id)
		if e != nil {
			getErr = e
			return
		}
		if !ok {
			notFound = true // absent: idempotent success below
			return
		}
		if code, msg := s.checkProjectRole(r, rec, ScopeRoleOwner); code != 0 {
			forbidden, fmsg = code, msg
			return
		}
		if code, msg := protectedGuard(rec); code != 0 {
			forbidden, fmsg = code, msg
			return
		}
		// Panorama models have strict application ownership (ADR-0189), unlike the
		// older artifacts that can degrade to Not assigned. Refuse to orphan them;
		// the user can export/delete them first, and a later move operation can make
		// this guard a choice of destination instead.
		panoramaCount, err := s.panorama.CountForApplicationOnLoop(id)
		if err != nil {
			delErr = err
			return
		}
		if panoramaCount > 0 {
			panoramaBlocked = true
			return
		}
		// Nor may it leave processes, decisions or forms behind under Not assigned
		// (ADR-0544): they are moved into another
		// application first, or go with this one in a purge.
		if s.applicationRequired {
			inv, err := s.inventoryOnLoop(rec)
			if err != nil {
				delErr = err
				return
			}
			if held = inv.heldArtifacts(); held > 0 {
				return
			}
		}
		delErr = s.deleteApplicationRecordOnLoop(id)
	})
	switch {
	case getErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read project: "+getErr.Error())
	case forbidden != 0:
		httpapi.Error(w, forbidden, fmsg)
	case panoramaBlocked:
		httpapi.Error(w, http.StatusConflict, "application contains Panorama models; delete them before deleting the application")
	case held > 0:
		httpapi.Error(w, http.StatusConflict, fmt.Sprintf("the application still holds %d processes, decisions, forms "+
			"or drafts, which would belong to no application: move them into another application, or delete them "+
			"with it (?purge=true, see GET .../deletion-preview)", held))
	case delErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "delete project: "+delErr.Error())
	case notFound:
		w.WriteHeader(http.StatusNoContent) // idempotent: nothing to delete
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// deleteApplicationRecordOnLoop removes an application and the metadata reachable
// only through its id — what a plain delete removes, and the last step of a purge.
// Must be called on the run loop.
func (s *Server) deleteApplicationRecordOnLoop(id string) error {
	// Drop the application's release history *before* the application itself
	// (ADR-0128). Unlike the artifacts — which deliberately survive and fall back
	// to Ungrouped — a release is metadata *about* this application, reachable
	// only through its id, so leaving the records behind would accumulate
	// unreachable files. The deployed definitions themselves are untouched.
	//
	// The order matters for the failure case: releases first means a failed
	// cleanup leaves the application intact, so a retry deletes both and
	// self-heals. Deleting the application first would make the very orphans
	// this cleanup exists to prevent, permanently — the retry would take the
	// idempotent "already gone" path and never revisit the records.
	if err := s.releases.deleteForApplication(id); err != nil {
		return err
	}
	// The access-control history is metadata about this application, reachable only
	// through its id, so it is cleaned up with the application like its releases
	// (ADR-0184). Same ordering rationale: audit before the
	// application, so a failed cleanup self-heals on retry.
	if err := s.grantAudit.deleteForApplication(id); err != nil {
		return err
	}
	// Its constants on this installation are configuration of this application alone
	// (ADR-0453): gone with it, before it, for the
	// same self-healing order.
	if err := s.appConstants.Delete(id); err != nil {
		return err
	}
	// The realizations its bundle brought are the application's, not the map's
	// (ADR-0528): gone with it, so the map stops
	// claiming that an application nobody has realizes a capability. The capabilities
	// themselves stay — they are the organisation's.
	if s.bundledRealizations != nil {
		if err := s.bundledRealizations.Delete(id); err != nil {
			return err
		}
	}
	s.forgetApplication(id)
	if err := s.projects.Delete(id); err != nil {
		return err
	}
	delete(s.appVersions, id)
	return nil
}

// countArtifactsInProject counts the design-time artifacts tagged with a project
// id, including Panorama models. It must be called on the run-loop goroutine
// (inside do).
func (s *Server) countArtifactsInProject(id string) (int, error) {
	drafts, err := s.drafts.LoadAll()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range drafts {
		if d.ProjectID == id {
			n++
		}
	}
	refs, err := s.dmnrefs.LoadAll()
	if err != nil {
		return 0, err
	}
	for _, r := range refs {
		if r.ProjectID == id {
			n++
		}
	}
	panoramaCount, err := s.panorama.CountForApplicationOnLoop(id)
	if err != nil {
		return 0, err
	}
	n += panoramaCount
	return n, nil
}
