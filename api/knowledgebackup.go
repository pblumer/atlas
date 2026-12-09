package api

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The knowledge store in a whole-instance snapshot (ADR-0109, ADR-0282, AKE10 §2).
//
// The store holds the only copy of what people asserted, so a snapshot carries it.
// It cannot be carried like the other directories, by reading its files: it is an
// open Pebble store, and a compaction that runs during the walk can delete a file
// the walk has not reached yet. So a running engine's store is copied first, with
// Pebble's own checkpoint, and the archive takes the copy under the store's own
// name. A restore then needs nothing special: the copy is a store, and it is moved
// into place like every other directory.
//
// A store left behind by a server that ran with --knowledge and now runs without it
// is closed, so its files are read as they are. Turning the engine off does not
// drop its data from the backups.

// knowledgeSnapshot returns the file system and the extra directory a snapshot
// reads the knowledge store from, and a function that removes any copy it made.
// With the engine off, that is the data directory itself.
func (s *Server) knowledgeSnapshot(fsys fs.FS) (fs.FS, func(), error) {
	if s.knowledge == nil {
		return fsys, func() {}, nil
	}
	// The copy sits beside the store, on the same file system, so Pebble can link
	// its files rather than copy them. A leading dot keeps it out of the inventory.
	tmp, err := os.MkdirTemp(s.dataDir, ".knowledge-backup-")
	if err == nil {
		err = s.knowledge.Store().Checkpoint(filepath.Join(tmp, knowledgeDir))
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return overlayFS{base: fsys, dir: knowledgeDir, sub: os.DirFS(filepath.Join(tmp, knowledgeDir))}, cleanup, nil
}

// overlayFS serves dir from sub and every other name from base.
type overlayFS struct {
	base fs.FS
	dir  string
	sub  fs.FS
}

func (o overlayFS) Open(name string) (fs.File, error) {
	if name == o.dir {
		return o.sub.Open(".")
	}
	if rest, ok := strings.CutPrefix(name, o.dir+"/"); ok {
		return o.sub.Open(rest)
	}
	return o.base.Open(name)
}
