package knowledge

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/pblumer/atlas/api/graphmodel"
)

func TestReadImportResolvesNewPoliciesAndItems(t *testing.T) {
	data := []byte(`{"item":"p1","subject":"new:retention","predicate":"label","literal":{"type":"string","content":"Retention"}}

{"item":"p1-gov","subject":"new:retention","predicate":"governs","object":"process:orders/Approve"}` + "\r\n" +
		`{"item":"p1-doc","subject":"new:retention","predicate":"document","text":"Keep records seven years."}
{"item":"about","subject":"assertion:01a25acc-37fa-7498-88b4-6ce91c2deb54","predicate":"about","object":"new:retention"}
`)
	digest := FileDigest(data)
	lines := ReadImport(data, digest)
	if len(lines) != 4 {
		t.Fatalf("%d lines", len(lines))
	}
	policy := ImportedPolicy(digest, "retention")
	if id, err := graphmodel.Parse(policy); err != nil || id.String() != policy {
		t.Fatalf("not a canonical policy: %q %v", policy, err)
	}
	if ImportedPolicy(digest, "other") == policy || ImportedPolicy("x", "retention") == policy {
		t.Fatal("policy ids are not per file and name")
	}
	for _, l := range lines {
		if l.Err != nil {
			t.Fatalf("line %d: %v", l.Number, l.Err)
		}
	}
	if lines[0].Number != 1 || lines[1].Number != 3 || lines[2].Number != 4 {
		t.Fatalf("numbers: %d %d %d", lines[0].Number, lines[1].Number, lines[2].Number)
	}
	var st map[string]any
	_ = json.Unmarshal(lines[1].Statement, &st)
	if st["subject"] != policy || st["object"] != "process:orders/Approve" || st["item"] != nil {
		t.Fatalf("statement: %v", st)
	}
	if !lines[2].HasText || lines[2].Text != "Keep records seven years." || strings.Contains(string(lines[2].Statement), "text") {
		t.Fatalf("text: %+v", lines[2])
	}
	_ = json.Unmarshal(lines[3].Statement, &st)
	if st["object"] != policy {
		t.Fatalf("object: %v", st)
	}
	if FileSource(digest) != "source:file/"+digest {
		t.Fatal(FileSource(digest))
	}
}

func TestReadImportRefusesWhatIsNotALine(t *testing.T) {
	for name, line := range map[string]string{
		"not JSON":    `{`,
		"array":       `[1]`,
		"null":        `null`,
		"no item":     `{"predicate":"label"}`,
		"empty item":  `{"item":""}`,
		"number item": `{"item":7}`,
		"NUL item":    `{"item":"a\u0000b"}`,
		"empty text":  `{"item":"a","text":""}`,
		"number text": `{"item":"a","text":1}`,
		"mint":        `{"item":"a","mint":"policy"}`,
		"empty new":   `{"item":"a","subject":"new:"}`,
	} {
		lines := ReadImport([]byte(line), "d")
		if len(lines) != 1 || !errors.Is(lines[0].Err, ErrImportLine) {
			t.Errorf("%s: %+v", name, lines)
		}
	}
	lines := ReadImport([]byte("{\"item\":\"a\"}\n{\"item\":\"a\"}"), "d")
	if lines[0].Err != nil || !errors.Is(lines[1].Err, ErrImportLine) || !strings.Contains(lines[1].Err.Error(), "line 1") {
		t.Fatalf("duplicate item: %+v", lines)
	}
	// An end that is not a string is left for the statement's own check.
	lines = ReadImport([]byte(`{"item":"a","subject":7}`), "d")
	if lines[0].Err != nil || !strings.Contains(string(lines[0].Statement), `"subject":7`) {
		t.Fatalf("number subject: %+v", lines[0])
	}
}
