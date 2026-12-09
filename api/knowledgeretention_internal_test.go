package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/api/knowledge/native"
)

// Retention (AKE10 PR 13b): a retired statement past its kind's retention becomes a
// tombstone that says what it was and no longer what it said; a live one never
// does; an erasure purges the person's statements whatever the retention.

func TestParseKnowledgeRetention(t *testing.T) {
	got, err := ParseKnowledgeRetention(" source=24h, assertion=keep ,,policy=1m")
	if err != nil || len(got) != 2 || got["source"] != 24*time.Hour || got["policy"] != time.Minute {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := ParseKnowledgeRetention(""); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
	for _, bad := range []string{"source", "process=1h", "nope=1h", "source=1h,source=keep", "source=-1h", "source=0s", "source=soon"} {
		if _, err := ParseKnowledgeRetention(bad); err == nil || !strings.Contains(err.Error(), "knowledge retention") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestKnowledgeRetentionLeavesATombstone(t *testing.T) {
	srv, _ := keFixture(t, t.TempDir(), WithKnowledgeRetention(map[string]time.Duration{"policy": time.Nanosecond}))
	old := keMust(t, srv, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"Two eyes"},"container":"application:orders"}`)
	cur := keMust(t, srv, `{"subject":"`+old.Subject+`","predicate":"label","literal":{"type":"string","content":"Four eyes"},"supersedes":"`+old.ID+`"}`)

	res, err := srv.knowledge.Purge(context.Background(), time.Now().Add(time.Second))
	if err != nil || res != (knowledge.PurgeResult{Retired: 1}) {
		t.Fatalf("purge: %+v %v", res, err)
	}
	code, v := keRead(t, srv, old.ID)
	if code != http.StatusOK || !v.Purged || v.Literal != nil || v.ContentDigest != "" || v.Subject != old.Subject ||
		v.Predicate != "label" || v.Verification != "superseded" || v.SupersededBy != cur.ID {
		t.Fatalf("tombstone: %d %+v", code, v)
	}
	if code, v := keRead(t, srv, cur.ID); code != http.StatusOK || v.Purged || v.Literal == nil || v.Literal.Content != "Four eyes" ||
		len(v.Supersedes) != 1 || v.Supersedes[0] != old.ID {
		t.Fatalf("live: %d %+v", code, v)
	}
	if err := srv.knowledge.Index().Rebuild(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !keIndexed(t, srv, cur.ID) {
		t.Fatal("the live statement's supersedes edge left the index")
	}
}

// An erasure asks for a purge: the person's statements become tombstones without
// anyone calling Purge, leave the index, and are logged as erased.
func TestKnowledgeErasurePurgesThePersonsStatements(t *testing.T) {
	srv, _ := keFixture(t, t.TempDir())
	policy := keMust(t, srv, `{"mint":"policy","predicate":"label","literal":{"type":"string","content":"Four eyes"},"container":"application:orders"}`).Subject
	ida := keMust(t, srv, keContact(policy, "P-1", "Ida", ""))
	jon := keMust(t, srv, keContact(policy, "P-2", "Jon", ""))
	keErase(t, srv, "P-1")

	nid, _ := native.ParseID(ida.ID)
	deadline := time.Now().Add(30 * time.Second)
	for {
		a, _, err := srv.knowledge.Store().Get(nid)
		if err != nil {
			t.Fatal(err)
		}
		if a.Purged() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the erasure purged nothing")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if code, v := keRead(t, srv, ida.ID); code != http.StatusOK || !v.Purged || v.Literal != nil {
		t.Fatalf("purged: %d %+v", code, v)
	}
	if code, v := keRead(t, srv, jon.ID); code != http.StatusOK || v.Literal == nil || v.Literal.Content != "Jon" {
		t.Fatalf("kept: %d %+v", code, v)
	}
	a, _, _ := srv.knowledge.Store().Get(nid)
	if gone, err := srv.knowledgeErased(a); !gone || err != nil {
		t.Fatalf("a purged personal statement stays in the index: %v %v", gone, err)
	}
	if res, err := srv.knowledge.Purge(context.Background(), time.Now()); err != nil || res != (knowledge.PurgeResult{}) {
		t.Fatalf("a second purge: %+v %v", res, err)
	}
}
