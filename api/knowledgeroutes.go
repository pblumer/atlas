package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/logging"
)

// The knowledge engine's activation (AKE10 §2, PR 7). It is optional and off by
// default: without WithKnowledge nothing of it exists — no directory, no store, no
// index, no route (ADR-0584). With it, the store opens in its own directory once the
// server's own state is up, the index builds off the run loop, and every route under
// /api/v1/knowledge/ answers 503 until that build has finished (ADR-0589 §6).
//
// The routes themselves land in later slices. Until they do, a built index answers
// 404 for every path under the prefix, like an endpoint that does not exist yet.

// knowledgeDir is the store's directory under the data directory.
const knowledgeDir = "knowledge"

// knowledgePrefix is the path every knowledge route lives under.
const knowledgePrefix = "/api/v1/knowledge/"

// errKnowledgeBuilding is the body of the 503 a knowledge route answers while the
// index is being built: the code ADR-0589 §6 names, so a client can match it.
const errKnowledgeBuilding = "knowledge_index_building"

// ErrKnowledgeWithoutAuth is New refusing the knowledge engine on a server without
// authentication (ADR-0587 §6, baseline F4). Every answer the engine gives is
// filtered by who asks; with nobody asking, there is nothing to filter by. cmd/atlas
// refuses the flags first, and New repeats the refusal so that an embedder cannot get
// round it.
var ErrKnowledgeWithoutAuth = errors.New("api: the knowledge engine (WithKnowledge, --knowledge) needs authentication (WithAuth, --auth)")

// WithKnowledge turns the knowledge engine on (AKE10). It needs WithAuth: New refuses
// it otherwise, with ErrKnowledgeWithoutAuth.
func WithKnowledge() Option { return func(s *Server) { s.knowledgeOn = true } }

// WithKnowledgeProposalQuota sets how many statements one person, or the agents
// acting for them, may propose per hour (ADR-0587 T14). Zero turns proposals off.
func WithKnowledgeProposalQuota(n int) Option {
	return func(s *Server) { s.knowledgeProposalQuota = &n }
}

// knowledgeSources are the owners' graphs the index is built from: one resolver
// for the nine owned kinds. The native store's own kinds come from the store.
func (s *Server) knowledgeSources() []index.Source {
	return []index.Source{ownedResolver{s}}
}

// openKnowledge opens the knowledge store when the engine is on. It runs in New once
// the options are applied: the engine has recovered by then (I2, I4), and nothing
// has started yet that a refusal would have to stop. The build starts later, in
// startKnowledge, because it reads the owners through the run loop.
func (s *Server) openKnowledge() error {
	if !s.knowledgeOn {
		return nil
	}
	if !s.authEnabled {
		return ErrKnowledgeWithoutAuth
	}
	dir := filepath.Join(s.dataDir, knowledgeDir)
	svc, err := knowledge.Open(knowledge.Config{
		Dir:       dir,
		Sources:   s.knowledgeSources(),
		OnError:   s.knowledgeFailed,
		Erased:    s.knowledgeErased,
		Retention: s.knowledgeRetention,
		OnPurged:  knowledgePurged,
		OnReady: func() {
			logging.Info(logging.KnowledgeIndexReady, "knowledge index built; the knowledge routes answer")
		},
	})
	if err != nil {
		return err
	}
	// The vocabulary the store's statements were written under: the built-in one
	// with the verified extensions. One that no longer applies stops the start
	// rather than leave statements under a vocabulary that cannot read them.
	if err := s.loadVocabulary(svc.Store()); err != nil {
		return errors.Join(fmt.Errorf("knowledge: the ontology's extensions: %w", err), svc.Close())
	}
	s.knowledge = svc
	s.followKnowledgeOwners()
	logging.Info(logging.KnowledgeEnabled, "knowledge engine enabled", slog.String("dir", dir))
	return nil
}

// followKnowledgeOwners makes the index follow the stores the owned kinds are read
// from: a write to any of them asks for a rebuild, which the index debounces
// (knowledge.DefaultDebounce), so a burst of writes costs one build. A deployment's
// registry entry changes in the same run-loop turn as its record, before the debounced
// build reads it; forgetLandscape, the starmap's own hook for structural changes,
// asks too.
func (s *Server) followKnowledgeOwners() {
	changed := s.knowledgeOwnersChanged
	s.projects.OnChange(changed)            // applications
	s.connectors.OnChange(changed)          // workers
	s.callOverrides.OnChange(changed)       // where calls go
	s.capabilityRecords.OnChange(changed)   // capabilities, requires, realizes
	s.bundledRealizations.OnChange(changed) // realizations a bundle brought
	s.valueStreamRecords.OnChange(changed)  // value streams, stages, needs
	s.infomodelModels.OnChange(changed)     // classes
	s.deploys.OnChange(changed)             // processes and definitions
	s.decisionDeploys.OnChange(changed)     // decisions
}

// knowledgeOwnersChanged asks the knowledge index for a rebuild, when the engine is
// on. It never blocks.
func (s *Server) knowledgeOwnersChanged() {
	if s.knowledge != nil {
		s.knowledge.Index().RequestRebuild()
	}
}

// startKnowledge starts the first index build. It runs once the run loop serves.
func (s *Server) startKnowledge() {
	if s.knowledge != nil {
		s.knowledge.Start()
	}
}

// closeKnowledge stops the build and closes the store. Close calls it after the run
// loop and the workers have stopped, which in cmd/atlas is after the HTTP server
// drained.
func (s *Server) closeKnowledge() {
	if s.knowledge == nil {
		return
	}
	s.knowledgeFailed(s.knowledge.Close())
}

// knowledgeFailed logs an error of the knowledge engine's background work: a failed
// index build, or a store that did not close cleanly. A nil error says nothing.
func (s *Server) knowledgeFailed(err error) {
	if err != nil {
		logging.Warn(logging.KnowledgeIndexBuildFailed, "knowledge engine: background work failed",
			slog.String("error", err.Error()))
	}
}

// handleKnowledge answers every path under the prefix until the routes land: 503
// while the index is being built, 404 afterwards.
func (s *Server) handleKnowledge(w http.ResponseWriter, _ *http.Request) {
	if !s.knowledge.Ready() {
		w.Header().Set("Retry-After", "5")
		httpapi.Error(w, http.StatusServiceUnavailable, errKnowledgeBuilding)
		return
	}
	httpapi.Error(w, http.StatusNotFound, "not found")
}
