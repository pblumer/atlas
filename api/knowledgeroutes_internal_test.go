package api

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/graphmodel"
	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/api/knowledge/index"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/internal/diskspace"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/wal"
)

// knowledgeServer builds a Server in dir with opts. prepare runs on dir first. The
// caller closes it, or leaves that to the cleanup; closing twice is not done.
func knowledgeServer(t *testing.T, prepare func(dir string), opts ...Option) (*Server, string, error) {
	t.Helper()
	t.Setenv("ATLAS_ADMIN_USERNAME", "admin")
	t.Setenv("ATLAS_ADMIN_PASSWORD", "admin-password-1")
	dir := t.TempDir()
	if prepare != nil {
		prepare(dir)
	}
	log, err := wal.Open(wal.Options{Dir: filepath.Join(dir, "wal")})
	if err != nil {
		t.Fatalf("wal.Open: %v", err)
	}
	store, err := state.Open(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatalf("state.Open: %v", err)
	}
	proc := engine.New(1, log, store, nil)
	if err := proc.Recover(); err != nil {
		t.Fatalf("Recover: %v", err)
	}
	srv, err := New(proc, store, dir, opts...)
	t.Cleanup(func() {
		_ = store.Close()
		_ = log.Close()
	})
	return srv, dir, err
}

func waitKnowledgeReady(t *testing.T, srv *Server) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !srv.knowledge.Ready() {
		if time.Now().After(deadline) {
			t.Fatal("the knowledge index was never built")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Off means absent (AKE10 §6): no directory, no store, and the prefix is not mounted.
func TestKnowledgeIsAbsentWithoutTheFlag(t *testing.T) {
	srv, dir, err := knowledgeServer(t, nil, WithAuth())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer srv.Close()
	if srv.knowledge != nil {
		t.Fatal("a knowledge engine exists without the flag")
	}
	if _, err := os.Stat(filepath.Join(dir, knowledgeDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the knowledge directory exists without the flag: %v", err)
	}
	mux, _ := srv.mountRoutes()
	if _, pattern := mux.Handler(httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/query", nil)); pattern == knowledgePrefix {
		t.Fatal("the knowledge prefix is mounted without the flag")
	}
}

// Auth off (ADR-0587 §6, F4): New refuses the engine and creates nothing.
func TestKnowledgeIsRefusedWithoutAuth(t *testing.T) {
	srv, dir, err := knowledgeServer(t, nil, WithKnowledge())
	if srv != nil {
		srv.Close()
	}
	if !errors.Is(err, ErrKnowledgeWithoutAuth) {
		t.Fatalf("New with knowledge and no auth = %v, want ErrKnowledgeWithoutAuth", err)
	}
	if _, err := os.Stat(filepath.Join(dir, knowledgeDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the refused start created the knowledge directory: %v", err)
	}
}

// A store that cannot be opened fails the start, and the error names its path.
func TestKnowledgeOpenErrorNamesThePath(t *testing.T) {
	var path string
	srv, _, err := knowledgeServer(t, func(dir string) {
		path = filepath.Join(dir, knowledgeDir)
		if err := os.WriteFile(path, []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
	}, WithAuth(), WithKnowledge())
	if srv != nil {
		srv.Close()
	}
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("New over a blocked knowledge directory = %v, want an error naming %s", err, path)
	}
}

// With the flag the store opens in <data-dir>/knowledge, the prefix is mounted, the
// index builds from the owners in the background, the storage guard reads the
// store's directory, and Close closes the store.
func TestKnowledgeStartsBuildsAndCloses(t *testing.T) {
	var mu sync.Mutex
	var read []string
	reader := func(dir string) (diskspace.Usage, error) {
		mu.Lock()
		read = append(read, dir)
		mu.Unlock()
		return diskspace.Usage{Total: 1 << 40, Free: 1 << 39, Available: 1 << 39}, nil
	}
	srv, dir, err := knowledgeServer(t, nil, WithAuth(), WithKnowledge(), withStorageReader(reader))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, knowledgeDir)); err != nil || !info.IsDir() {
		t.Fatalf("no knowledge directory: %v", err)
	}
	mux, _ := srv.mountRoutes()
	if _, pattern := mux.Handler(httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/not-a-route", nil)); pattern != knowledgePrefix {
		t.Fatalf("the knowledge prefix is not mounted: %q", pattern)
	}
	if _, pattern := mux.Handler(httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/query", nil)); pattern != "POST /api/v1/knowledge/query" {
		t.Fatalf("the query route is not mounted: %q", pattern)
	}
	waitKnowledgeReady(t, srv)
	pin, err := srv.knowledge.Index().Pin()
	if err != nil {
		t.Fatalf("Pin: %v", err)
	}
	// The system project is an application every server has; the owners' resolver
	// put it in the index.
	found := false
	pin.Search("application:", func(index.Ref) bool { found = true; return false })
	if !found {
		t.Fatal("the index holds no application: the owners were not read")
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		mu.Lock()
		ok := slices.Contains(read, filepath.Join(dir, knowledgeDir))
		mu.Unlock()
		if ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the storage guard never read the knowledge directory")
		}
		time.Sleep(5 * time.Millisecond)
	}
	srv.Close()
	if _, err := srv.knowledge.Store().Write(context.Background(), native.Assertion{}); err == nil {
		t.Fatal("the store still takes writes after Close")
	}
}

// Shutting down while the first build reads the owners neither leaks nor blocks:
// the read gives up when the loop stops, and the store is closed after it.
func TestKnowledgeCloseDuringTheBuild(t *testing.T) {
	srv, _, err := knowledgeServer(t, nil, WithAuth(), WithKnowledge())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	done := make(chan struct{})
	go func() { srv.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("Close blocked on the knowledge build")
	}
}

// A read of the owners after the loop stopped is an error, not an empty graph.
func TestOwnedGraphAfterCloseIsAnError(t *testing.T) {
	srv, _, err := knowledgeServer(t, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	srv.Close()
	if _, err := srv.ownedGraph(context.Background()); !errors.Is(err, errServerClosed) {
		t.Fatalf("ownedGraph after Close = %v, want errServerClosed", err)
	}
}

// The sources the index is built from cover every owned kind.
func TestKnowledgeSourcesCoverTheOwnedKinds(t *testing.T) {
	srv := newServerForErrors(t)
	var reg graphmodel.Registry
	for _, src := range srv.knowledgeSources() {
		r, ok := src.(graphmodel.Resolver)
		if !ok {
			t.Fatalf("%T is a source but not a resolver", src)
		}
		if err := reg.Register(r); err != nil {
			t.Fatal(err)
		}
	}
	if got := reg.Missing(); !slices.Equal(got, pendingKnowledgeResolvers) {
		t.Fatalf("kinds without a source = %q, want %q", got, pendingKnowledgeResolvers)
	}
}

// openKnowledgeService opens a service in dir without starting it.
func openKnowledgeService(t *testing.T, dir string) *knowledge.Service {
	t.Helper()
	svc, err := knowledge.Open(knowledge.Config{Dir: filepath.Join(dir, knowledgeDir)})
	if err != nil {
		t.Fatalf("knowledge.Open: %v", err)
	}
	return svc
}

// 503 knowledge_index_building until the first build, then 404 for every path
// under the prefix, since no route exists yet.
func TestKnowledgeAnswers503UntilBuiltThen404(t *testing.T) {
	svc := openKnowledgeService(t, t.TempDir())
	defer svc.Close()
	s := &Server{knowledge: svc}
	rec := httptest.NewRecorder()
	s.handleKnowledge(rec, httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/query", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), errKnowledgeBuilding) || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("before the build: %d %q", rec.Code, rec.Body.String())
	}
	svc.Start()
	deadline := time.Now().Add(30 * time.Second)
	for !svc.Ready() {
		if time.Now().After(deadline) {
			t.Fatal("never built")
		}
		time.Sleep(time.Millisecond)
	}
	rec = httptest.NewRecorder()
	s.handleKnowledge(rec, httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/search", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("after the build: %d %q", rec.Code, rec.Body.String())
	}
}

func TestKnowledgeFailedLogsOnlyAnError(t *testing.T) {
	s := &Server{}
	s.knowledgeFailed(nil)
	s.knowledgeFailed(errors.New("owner down"))
}

// untar reads a whole-instance snapshot into a map of name to content.
func untar(t *testing.T, body io.Reader) map[string][]byte {
	t.Helper()
	gz, err := gzip.NewReader(body)
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	out := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out[hdr.Name] = b
	}
}

// writeTree writes the archive's entries under prefix into dir.
func writeTree(t *testing.T, files map[string][]byte, prefix, dir string) {
	t.Helper()
	for name, b := range files {
		rest, ok := strings.CutPrefix(name, prefix+"/")
		if !ok {
			continue
		}
		p := filepath.Join(dir, filepath.FromSlash(rest))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func writeStatement(t *testing.T, st *native.Store) native.ID {
	t.Helper()
	res, err := st.Write(context.Background(), native.Assertion{
		Subject: "capability:pol-p1", Predicate: "governs", Object: "capability:c1",
		ValidFrom: 100, ValidTo: native.OpenValidTo, Provenance: native.ProvenanceAsserted,
		Verification: native.VerificationUnverified, By: "alice", OntologyVersion: "1.0",
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	return res.Assertion.ID
}

// assertRestorable opens the archive's knowledge directory as a store and finds id.
func assertRestorable(t *testing.T, files map[string][]byte, id native.ID) {
	t.Helper()
	restored := filepath.Join(t.TempDir(), "restored")
	writeTree(t, files, knowledgeDir, restored)
	st, err := native.Open(restored)
	if err != nil {
		t.Fatalf("the archived knowledge store does not open: %v", err)
	}
	defer st.Close()
	if _, ok, err := st.Get(id); err != nil || !ok {
		t.Fatalf("the archived store lacks the statement: ok=%v err=%v", ok, err)
	}
	if !allowedFullEntry(knowledgeDir) {
		t.Fatal("a restore would drop the knowledge store")
	}
}

// A running engine's store rides in the whole-instance snapshot as a checkpoint,
// under its own name, and the copy is removed afterwards.
func TestFullBackupCarriesTheRunningKnowledgeStore(t *testing.T) {
	dir := t.TempDir()
	svc := openKnowledgeService(t, dir)
	defer svc.Close()
	id := writeStatement(t, svc.Store())
	s := &Server{dataDir: dir, knowledge: svc}
	rec := httptest.NewRecorder()
	s.handleBackupFull(rec, httptest.NewRequest(http.MethodGet, "/api/v1/backup/full", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("backup: %d %s", rec.Code, rec.Body.String())
	}
	assertRestorable(t, untar(t, rec.Body), id)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".knowledge-backup-") {
			t.Fatalf("the checkpoint copy %s was left behind", e.Name())
		}
	}
}

// A store a server left behind when it ran with --knowledge is still carried when
// the engine is off: turning it off does not drop the data from the backups.
func TestFullBackupCarriesAClosedKnowledgeStore(t *testing.T) {
	dir := t.TempDir()
	svc := openKnowledgeService(t, dir)
	id := writeStatement(t, svc.Store())
	if err := svc.Close(); err != nil {
		t.Fatal(err)
	}
	s := &Server{dataDir: dir}
	rec := httptest.NewRecorder()
	s.handleBackupFull(rec, httptest.NewRequest(http.MethodGet, "/api/v1/backup/full", nil))
	assertRestorable(t, untar(t, rec.Body), id)
}

// A copy that cannot be made is an error status before any byte of the archive.
func TestFullBackupFailsWhenTheKnowledgeStoreCannotBeCopied(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the process cannot write to")
	}
	dir := t.TempDir()
	svc := openKnowledgeService(t, dir)
	defer svc.Close()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o700)
	s := &Server{dataDir: dir, knowledge: svc}
	rec := httptest.NewRecorder()
	s.handleBackupFull(rec, httptest.NewRequest(http.MethodGet, "/api/v1/backup/full", nil))
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "knowledge") {
		t.Fatalf("backup with an uncopyable store: %d %q", rec.Code, rec.Body.String())
	}
}

// The overlay serves the copy under the store's name and everything else from the
// data directory.
func TestOverlayFSServesTheCopyUnderTheStoresName(t *testing.T) {
	base, sub := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "a"), []byte("base"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "b"), []byte("sub"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := overlayFS{base: os.DirFS(base), dir: knowledgeDir, sub: os.DirFS(sub)}
	for name, want := range map[string]string{"a": "base", knowledgeDir + "/b": "sub"} {
		f, err := o.Open(name)
		if err != nil {
			t.Fatalf("Open %s: %v", name, err)
		}
		b, _ := io.ReadAll(f)
		_ = f.Close()
		if string(b) != want {
			t.Fatalf("%s = %q, want %q", name, b, want)
		}
	}
	if f, err := o.Open(knowledgeDir); err != nil {
		t.Fatalf("Open the directory: %v", err)
	} else {
		_ = f.Close()
	}
}
