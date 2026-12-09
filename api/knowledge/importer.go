package knowledge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// The file import's reading (AKE10 PR 11, §9 Q2). A file is JSON Lines: one
// statement per line, in the shape of POST /api/v1/knowledge/assertions, plus
//   - "item": the line's id within the file, unique in it. The store keys the
//     statement by (source, item), so importing the same file again writes nothing.
//   - "text", optionally: a long text, which the server keeps in the document store
//     and states as the statement's docref literal, by its digest.
//
// A new policy is named "new:<name>" as a subject or object: the same name in the
// same file is the same policy, and the same file always mints the same id for it,
// so a second import of the file meets the statements of the first. "mint" is not
// offered: a line that minted afresh could not be met again.
//
// The content is data. Nothing here reads a statement's text for instructions,
// and nothing evaluates it.

// ImportLine is one line of a file, read.
type ImportLine struct {
	// Number counts from 1, blank lines included, as an editor shows them.
	Number int
	Item   string
	// Text is the line's long text, when it has one.
	Text    string
	HasText bool
	// Statement is the line without its item and text, its new: names resolved.
	Statement []byte
	// Err says why the line is not one; the other fields may then be partial.
	Err error
}

// ErrImportLine is a line that is not a statement of an import.
var ErrImportLine = errors.New("knowledge import: invalid line")

// importNew prefixes a policy the file names.
const importNew = "new:"

// FileSource is the source an imported file is registered as.
func FileSource(digest string) string { return "source:file/" + digest }

// FileDigest is the digest that names a file.
func FileDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ImportedPolicy is the policy that the name in the file with digest stands for.
// It is shaped as a UUIDv7, as every policy id is, but derived, not drawn.
func ImportedPolicy(digest, name string) string {
	sum := sha256.Sum256([]byte("atlas knowledge import\x00" + digest + "\x00" + name))
	var id uuid.UUID
	copy(id[:], sum[:16])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	return "policy:" + id.String()
}

// ReadImport splits data, the file with digest, into its lines. Blank lines are
// skipped; every other line is returned, with Err set when it is not one.
func ReadImport(data []byte, digest string) []ImportLine {
	var out []ImportLine
	seen := map[string]int{}
	for i, raw := range bytes.Split(data, []byte("\n")) {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			continue
		}
		line := readLine(raw, digest)
		line.Number = i + 1
		if line.Err == nil {
			if first, dup := seen[line.Item]; dup {
				line.Err = fmt.Errorf("%w: item %q is line %d's already", ErrImportLine, line.Item, first)
			} else {
				seen[line.Item] = line.Number
			}
		}
		out = append(out, line)
	}
	return out
}

func readLine(raw []byte, digest string) ImportLine {
	bad := func(format string, args ...any) ImportLine {
		return ImportLine{Err: fmt.Errorf("%w: "+format, append([]any{ErrImportLine}, args...)...)}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return bad("not a JSON object")
	}
	var line ImportLine
	if err := json.Unmarshal(fields["item"], &line.Item); err != nil || line.Item == "" || strings.ContainsRune(line.Item, 0) {
		return bad(`"item" names the line: a string, not empty`)
	}
	delete(fields, "item")
	if t, ok := fields["text"]; ok {
		if err := json.Unmarshal(t, &line.Text); err != nil || line.Text == "" {
			return bad(`"text" is a string, not empty`)
		}
		line.HasText = true
		delete(fields, "text")
	}
	if _, ok := fields["mint"]; ok {
		return bad(`an import names a new policy as "new:<name>", not with "mint"`)
	}
	for _, end := range []string{"subject", "object"} {
		var v string
		if json.Unmarshal(fields[end], &v) != nil || !strings.HasPrefix(v, importNew) {
			continue
		}
		name := strings.TrimPrefix(v, importNew)
		if name == "" {
			return bad(`%q names no new policy`, v)
		}
		fields[end], _ = json.Marshal(ImportedPolicy(digest, name))
	}
	line.Statement, _ = json.Marshal(fields)
	return line
}
