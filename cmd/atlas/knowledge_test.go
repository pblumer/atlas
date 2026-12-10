package main

import (
	"errors"
	"flag"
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

// TestKnowledgeSetting: the engine is on by default (opt-out). Without
// authentication it stays off unless somebody asked for it, and then the start is
// refused, because every answer depends on who asks.
func TestKnowledgeSetting(t *testing.T) {
	for _, c := range []struct {
		on, asked, auth bool
		want, refused   bool
	}{
		{on: true, asked: false, auth: true, want: true},    // the default
		{on: false, asked: true, auth: true, want: false},   // --knowledge=false
		{on: true, asked: true, auth: true, want: true},     // --knowledge
		{on: true, asked: false, auth: false, want: false},  // --auth=false alone: off, and it starts
		{on: false, asked: true, auth: false, want: false},  // --knowledge=false --auth=false
		{on: true, asked: true, auth: false, refused: true}, // --knowledge --auth=false
	} {
		got, err := knowledgeSetting(c.on, c.asked, c.auth)
		if (err != nil) != c.refused || got != c.want {
			t.Errorf("on=%v asked=%v auth=%v: %v, %v; want %v, refused %v", c.on, c.asked, c.auth, got, err, c.want, c.refused)
		}
	}
}

// TestKnowledgeAsked: the engine counts as asked for when the flag is on the command
// line or ATLAS_KNOWLEDGE is set, and not when only the default holds.
func TestKnowledgeAsked(t *testing.T) {
	parse := func(args ...string) *flag.FlagSet {
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		fs.Bool("knowledge", true, "")
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return fs
	}
	t.Setenv("ATLAS_KNOWLEDGE", "")
	if knowledgeAsked(parse()) {
		t.Error("the default counts as asked for")
	}
	if !knowledgeAsked(parse("--knowledge=false")) || !knowledgeAsked(parse("--knowledge")) {
		t.Error("the flag does not count as asked for")
	}
	t.Setenv("ATLAS_KNOWLEDGE", " true ")
	if !knowledgeAsked(parse()) {
		t.Error("ATLAS_KNOWLEDGE does not count as asked for")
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
