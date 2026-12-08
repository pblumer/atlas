package native

import (
	"bufio"
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	crashHelperEnv = "ATLAS_NATIVE_CRASH_HELPER"
	crashDirEnv    = "ATLAS_NATIVE_CRASH_DIR"
)

type ackedWrite struct {
	id        ID
	subject   string
	predicate string
	object    string
}

// TestCrashGroupCommitHelper is the subprocess target killed at random points
// while committing durable assertions and verifications through group commit.
func TestCrashGroupCommitHelper(t *testing.T) {
	if os.Getenv(crashHelperEnv) != "1" {
		return
	}
	dir := os.Getenv(crashDirEnv)
	s, err := Open(dir, WithBlockCacheBytes(2<<20), WithMemtableBytes(1<<20))
	if err != nil {
		fmt.Fprintf(os.Stderr, "open: %v\n", err)
		os.Exit(2)
	}

	var outMu sync.Mutex
	var prevMu sync.Mutex
	var prevIDs []ID

	const workers = 3
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		w := w
		wg.Add(1)
		go func() {
			defer wg.Done()
			for seq := 0; ; seq++ {
				subj := fmt.Sprintf("capability:pol-p-%d-%d", w, seq%5)
				pred := "governs"
				obj := fmt.Sprintf("capability:c-%d-%d", w, seq)
				a := Assertion{
					Subject:         subj,
					Predicate:       pred,
					Object:          obj,
					ValidFrom:       int64(seq),
					ValidTo:         OpenValidTo,
					Provenance:      ProvenanceAsserted,
					Verification:    VerificationUnverified,
					By:              fmt.Sprintf("user-%d", w),
					OntologyVersion: "1.0",
					IdempotencyKey:  fmt.Sprintf("crash-%d-%d", w, seq),
				}
				if seq > 0 && seq%4 == 0 {
					prevMu.Lock()
					if len(prevIDs) > 0 {
						a.Supersedes = prevIDs[len(prevIDs)-1]
						prevIDs = prevIDs[:len(prevIDs)-1]
					}
					prevMu.Unlock()
				}
				res, err := s.Write(context.Background(), a)
				if err != nil {
					if err == ErrConflict {
						// Another goroutine may have superseded the popped id first.
						continue
					}
					fmt.Fprintf(os.Stderr, "write: %v\n", err)
					os.Exit(3)
				}
				if res.Assertion.Supersedes == (ID{}) && seq%4 == 1 {
					prevMu.Lock()
					prevIDs = append(prevIDs, res.Assertion.ID)
					prevMu.Unlock()
				}
				line := fmt.Sprintf("%s|%s|%s|%s\n", res.Assertion.ID.String(), subj, pred, obj)
				outMu.Lock()
				_, _ = os.Stdout.WriteString(line)
				outMu.Unlock()
			}
		}()
	}
	wg.Wait()
}

// TestCrashDuringGroupCommit kills a writing subprocess with SIGKILL (or
// TerminateProcess on Windows) at random points, reopens the store, and verifies
// that every acknowledged write survived intact, no half-visible corrupt record
// exists, and every secondary index matches the primary records.
func TestCrashDuringGroupCommit(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	dir := t.TempDir()
	rng := rand.New(rand.NewSource(42))
	allAcked := make(map[ID]ackedWrite)

	const iterations = 6
	for iter := 0; iter < iterations; iter++ {
		targetAcks := 3 + rng.Intn(8)
		cmd := exec.Command(exe, "-test.run=^TestCrashGroupCommitHelper$")
		cmd.Env = append(os.Environ(),
			crashHelperEnv+"=1",
			crashDirEnv+"="+dir,
		)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatalf("iter %d StdoutPipe: %v", iter, err)
		}
		stderrBuf := &strings.Builder{}
		cmd.Stderr = stderrBuf

		if err := cmd.Start(); err != nil {
			t.Fatalf("iter %d Start: %v", iter, err)
		}

		var iterAcked []ackedWrite
		var ackMu sync.Mutex
		reached := make(chan struct{})
		doneRead := make(chan struct{})
		go func() {
			defer close(doneRead)
			sc := bufio.NewScanner(stdout)
			notified := false
			for sc.Scan() {
				parts := strings.SplitN(sc.Text(), "|", 4)
				if len(parts) != 4 {
					continue
				}
				id, err := ParseID(parts[0])
				if err != nil {
					continue
				}
				ackMu.Lock()
				iterAcked = append(iterAcked, ackedWrite{
					id: id, subject: parts[1], predicate: parts[2], object: parts[3],
				})
				n := len(iterAcked)
				ackMu.Unlock()
				if !notified && n >= targetAcks {
					notified = true
					close(reached)
				}
			}
		}()

		select {
		case <-reached:
			// Add sub-millisecond jitter to hit in-flight group commits too.
			time.Sleep(time.Duration(rng.Intn(3)) * time.Millisecond)
		case <-time.After(15 * time.Second):
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatalf("iter %d timed out waiting for %d acks; stderr=%s", iter, targetAcks, stderrBuf.String())
		}

		if err := cmd.Process.Kill(); err != nil {
			t.Fatalf("iter %d Kill: %v", iter, err)
		}
		_ = cmd.Wait()
		<-doneRead

		ackMu.Lock()
		for _, w := range iterAcked {
			allAcked[w.id] = w
		}
		ackMu.Unlock()

		// Reopen and verify every acknowledged write and index consistency.
		s, err := Open(dir, WithBlockCacheBytes(2<<20), WithMemtableBytes(1<<20))
		if err != nil {
			t.Fatalf("iter %d reopen: %v", iter, err)
		}

		for id, want := range allAcked {
			got, ok, err := s.Get(id)
			if err != nil || !ok {
				_ = s.Close()
				t.Fatalf("iter %d missing acked write %s: ok=%v err=%v", iter, id, ok, err)
			}
			if got.Subject != want.subject || got.Predicate != want.predicate || got.Object != want.object {
				_ = s.Close()
				t.Fatalf("iter %d acked write %s corrupted: got (%s,%s,%s), want (%s,%s,%s)",
					iter, id, got.Subject, got.Predicate, got.Object, want.subject, want.predicate, want.object)
			}
		}

		// Verify all records decode cleanly and every secondary index agrees.
		primary := make(map[ID]Assertion)
		bySubj := make(map[string]map[ID]bool)
		byPO := make(map[string]map[ID]bool)
		supers := make(map[ID]ID)
		if err := s.ScanAll(func(a Assertion) error {
			primary[a.ID] = a
			if bySubj[a.Subject] == nil {
				bySubj[a.Subject] = make(map[ID]bool)
			}
			bySubj[a.Subject][a.ID] = true
			if !a.Literal {
				k := a.Predicate + "\x00" + a.Object
				if byPO[k] == nil {
					byPO[k] = make(map[ID]bool)
				}
				byPO[k][a.ID] = true
			}
			if a.Supersedes != (ID{}) {
				supers[a.Supersedes] = a.ID
			}
			return nil
		}); err != nil {
			_ = s.Close()
			t.Fatalf("iter %d ScanAll: %v", iter, err)
		}
		if len(primary) < len(allAcked) {
			_ = s.Close()
			t.Fatalf("iter %d primary count %d < acked %d", iter, len(primary), len(allAcked))
		}
		for subj, wantSet := range bySubj {
			gotIDs, err := s.BySubject(subj)
			if err != nil {
				_ = s.Close()
				t.Fatalf("iter %d BySubject(%s): %v", iter, subj, err)
			}
			if len(gotIDs) != len(wantSet) {
				_ = s.Close()
				t.Fatalf("iter %d BySubject(%s) len=%d, want %d", iter, subj, len(gotIDs), len(wantSet))
			}
			for _, id := range gotIDs {
				if !wantSet[id] {
					_ = s.Close()
					t.Fatalf("iter %d BySubject(%s) unexpected id %s", iter, subj, id)
				}
			}
		}
		for po, wantSet := range byPO {
			parts := strings.SplitN(po, "\x00", 2)
			gotIDs, err := s.ByPredicateObject(parts[0], parts[1])
			if err != nil {
				_ = s.Close()
				t.Fatalf("iter %d ByPredicateObject: %v", iter, err)
			}
			if len(gotIDs) != len(wantSet) {
				_ = s.Close()
				t.Fatalf("iter %d ByPredicateObject(%s,%s) len=%d, want %d", iter, parts[0], parts[1], len(gotIDs), len(wantSet))
			}
		}
		for oldID, newID := range supers {
			gotSucc, ok, err := s.Successor(oldID)
			if err != nil || !ok || gotSucc != newID {
				_ = s.Close()
				t.Fatalf("iter %d Successor(%s) = (%s,%v,%v), want %s", iter, oldID, gotSucc, ok, err, newID)
			}
			oldRec, ok, err := s.Get(oldID)
			if err != nil || !ok || oldRec.Verification != VerificationSuperseded {
				_ = s.Close()
				t.Fatalf("iter %d superseded record %s verif=%v ok=%v err=%v", iter, oldID, oldRec.Verification, ok, err)
			}
		}

		// Write one post-recovery assertion and verify it persists.
		post, err := s.Write(context.Background(), Assertion{
			Subject:         "capability:pol-post-recovery",
			Predicate:       "governs",
			Object:          "capability:post-" + strconv.Itoa(iter),
			ValidFrom:       0,
			ValidTo:         OpenValidTo,
			Provenance:      ProvenanceAsserted,
			Verification:    VerificationUnverified,
			By:              "recovery-check",
			OntologyVersion: "1.0",
		})
		if err != nil {
			_ = s.Close()
			t.Fatalf("iter %d post-recovery Write: %v", iter, err)
		}
		allAcked[post.Assertion.ID] = ackedWrite{
			id:        post.Assertion.ID,
			subject:   post.Assertion.Subject,
			predicate: post.Assertion.Predicate,
			object:    post.Assertion.Object,
		}
		if err := s.Close(); err != nil {
			t.Fatalf("iter %d Close: %v", iter, err)
		}
	}
}
