package native

import (
	"context"
	"path/filepath"
	"testing"
)

// A checkpoint is a store of its own: it opens and holds every acknowledged write.
// Writing one over an existing directory is refused, not merged into it.
func TestCheckpointIsACompleteCopy(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "kn"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	res, err := st.Write(context.Background(), testAssertion("capability:pol-p1", "governs", "capability:c1"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if err := st.Checkpoint(dst); err != nil {
		t.Fatalf("Checkpoint: %v", err)
	}
	if err := st.Checkpoint(dst); err == nil {
		t.Fatal("a second checkpoint into the same directory was accepted")
	}
	cp, err := Open(dst)
	if err != nil {
		t.Fatalf("Open copy: %v", err)
	}
	defer cp.Close()
	if _, ok, err := cp.Get(res.Assertion.ID); err != nil || !ok {
		t.Fatalf("copy lacks the acknowledged write: ok=%v err=%v", ok, err)
	}
}
