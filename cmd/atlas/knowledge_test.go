package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// --knowledge with --auth=false does not start (ADR-0587 §6, baseline F4): it stops
// before any store is opened, with one line naming both flags.
func TestServeRefusesKnowledgeWithoutAuth(t *testing.T) {
	for _, args := range [][]string{
		{"--knowledge", "--auth=false"},
		{"--auth=false"}, // with ATLAS_KNOWLEDGE=true
	} {
		dir := filepath.Join(t.TempDir(), "data")
		t.Setenv("ATLAS_KNOWLEDGE", "true")
		err := runServe(append([]string{"--data-dir", dir}, args...))
		if err == nil {
			t.Fatalf("%v started a server", args)
		}
		if msg := err.Error(); !strings.Contains(msg, "--knowledge") || !strings.Contains(msg, "--auth") || strings.Contains(msg, "\n") {
			t.Errorf("%v: %q is not one line naming both flags", args, msg)
		}
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%v: the refused start created the data directory: %v", args, err)
		}
	}
}

// ATLAS_KNOWLEDGE is read strictly: a value that is not a boolean stops the start.
func TestServeRefusesAKnowledgeSwitchThatIsNoBoolean(t *testing.T) {
	t.Setenv("ATLAS_KNOWLEDGE", "maybe")
	err := runServe([]string{"--data-dir", t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "ATLAS_KNOWLEDGE") {
		t.Fatalf("ATLAS_KNOWLEDGE=maybe: %v", err)
	}
}

func TestCheckKnowledgeAuth(t *testing.T) {
	for _, c := range []struct{ knowledge, auth, refused bool }{
		{false, false, false}, {false, true, false}, {true, true, false}, {true, false, true},
	} {
		if err := checkKnowledgeAuth(c.knowledge, c.auth); (err != nil) != c.refused {
			t.Errorf("knowledge=%v auth=%v: %v", c.knowledge, c.auth, err)
		}
	}
}

// A negative proposal quota stops the start before anything is opened.
func TestServeRefusesANegativeProposalQuota(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	err := runServe([]string{"--data-dir", dir, "--knowledge-proposal-quota=-1"})
	if err == nil || !strings.Contains(err.Error(), "--knowledge-proposal-quota") {
		t.Fatalf("a negative quota: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused start created the data directory: %v", err)
	}
}

// A retention that names no kind of the store, or no duration, stops the start
// before anything is opened.
func TestServeRefusesAnUnreadableKnowledgeRetention(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	err := runServe([]string{"--data-dir", dir, "--knowledge-retention=process=24h"})
	if err == nil || !strings.Contains(err.Error(), "--knowledge-retention") {
		t.Fatalf("a bad retention: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused start created the data directory: %v", err)
	}
}
