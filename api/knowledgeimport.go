package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/pblumer/atlas/api/docstore"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/logging"
)

// The file import (AKE10 PR 11, §4 step 1, §9 Q2): POST /api/v1/knowledge/imports.
// An administrator uploads one JSON Lines file. It is registered as the source
// source:file/<sha256>, which is never stale: a file does not change under its
// digest. Each line is checked as an assertion is, and written as imported and
// unverified, keyed by (source, item), so the same file imported again writes
// nothing. A line's long text goes to the document store, kept for the knowledge
// engine, and the statement holds its digest.
//
// A bad line does not stop the good ones: the answer counts the written and the
// duplicates, and lists every refused line with its number. Only what makes every
// further line pointless stops the import: the owners' rules or the store failing,
// answered as the write routes answer them. Lines written before then stay, and
// importing the file again completes it.

// knowledgeImportMode writes imported statements: an editor of the container files
// them, as for an assertion, and nothing is counted against a quota.
var knowledgeImportMode = knowledgeWriteMode{provenance: native.ProvenanceImported, minRole: ScopeRoleEditor}

// knowledgeDocumentOwner is who keeps the documents an import stores.
const knowledgeDocumentOwner = "knowledge"

// knowledgeImportSourceItem is the item of the statement that registers the source.
const knowledgeImportSourceItem = "#source"

// importResponse is what an import answers.
type importResponse struct {
	Source string `json:"source"`
	// Written and Duplicates count lines; registering the source is not one.
	Written    int             `json:"written"`
	Duplicates int             `json:"duplicates"`
	Refused    []importRefusal `json:"refused"`
}

type importRefusal struct {
	Line  int    `json:"line"`
	Item  string `json:"item,omitempty"`
	Code  string `json:"code"`
	Error string `json:"error"`
}

// knowledgeImportStore is what an import reads and writes of the native store.
type knowledgeImportStore interface {
	knowledgeStatementStore
	SourceItem(source, item string) (native.ID, bool, error)
}

// knowledgeDocuments is what an import needs of the document store.
type knowledgeDocuments interface {
	Put(ctx context.Context, name, declaredType, uploader string, body io.Reader) (docstore.Record, error)
	Keep(id, owner string) error
}

func (s *Server) handleKnowledgeImport(w http.ResponseWriter, r *http.Request) {
	p := httpapi.PrincipalFrom(r.Context())
	switch {
	case p == nil || p.UserID == "":
		knowledgeRefuse(w, r, http.StatusForbidden, "no_person", "no_person",
			"a file is imported by a person; this credential names none")
		return
	case p.ClientID != "":
		knowledgeRefuse(w, r, http.StatusForbidden, "agents_only_propose", "agent",
			"an agent proposes; importing is for people")
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, s.budgets().DataUpload))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		knowledgeError(w, http.StatusRequestEntityTooLarge, "import_too_large", "the file is larger than the data upload limit")
		return
	case err != nil:
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_import", "the file could not be read")
		return
	case len(knowledge.ReadImport(data, "")) == 0:
		knowledgeError(w, http.StatusUnprocessableEntity, "invalid_import", "the file has no lines")
		return
	}
	if _, ok := s.knowledgePin(w); !ok {
		return
	}
	docs, err := s.documents()
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "the document store could not be opened")
		return
	}
	s.importFile(w, r, p, s.knowledge.Store(), docs, data)
}

// importFile imports data as p into st, its texts into docs.
func (s *Server) importFile(w http.ResponseWriter, r *http.Request, p *httpapi.Principal, st knowledgeImportStore, docs knowledgeDocuments, data []byte) {
	ctx := r.Context()
	digest := knowledge.FileDigest(data)
	source := knowledge.FileSource(digest)
	container := r.URL.Query().Get("container")
	out := importResponse{Source: source, Refused: []importRefusal{}}

	// The source first: a file whose source cannot be registered imports nothing.
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		name = "file " + digest[:12]
	}
	label := writeRequest{Subject: source, Predicate: "label", Literal: &literalView{Type: "string", Content: name}, Container: container}
	if _, refusal := s.importStatement(ctx, p, st, docs, label, knowledgeImportSourceItem, source, nil); refusal != nil {
		refusal.answer(w, r)
		return
	}

	for _, line := range knowledge.ReadImport(data, digest) {
		refuse := func(code, msg string) {
			out.Refused = append(out.Refused, importRefusal{Line: line.Number, Item: line.Item, Code: code, Error: msg})
		}
		if line.Err != nil {
			refuse("invalid_line", line.Err.Error())
			continue
		}
		req, refusal := decodeStatement(line.Statement)
		var (
			text    *string
			written bool
		)
		if refusal == nil && line.HasText {
			text, refusal = &line.Text, textLiteral(&req, line.Text)
		}
		if refusal == nil {
			if req.Container == "" {
				req.Container = container
			}
			written, refusal = s.importStatement(ctx, p, st, docs, req, line.Item, source, text)
		}
		switch {
		case refusal == nil && written:
			out.Written++
		case refusal == nil:
			out.Duplicates++
		case refusal.status == http.StatusServiceUnavailable || refusal.status == http.StatusInternalServerError:
			refusal.answer(w, r)
			return
		default:
			if refusal.reason != "" {
				auditRefusal(r, logging.KnowledgeRefused, "knowledge import line refused",
					knowledgeAuditActor(r, append([]slog.Attr{slog.String("reason", refusal.reason), slog.Int("status", refusal.status),
						slog.String("source", source), slog.Int("line", line.Number)}, refusal.attrs...)...)...)
			}
			msg := refusal.msg
			if refusal.status == http.StatusNotFound {
				msg = "an end of the statement is not there, or not yours to see"
			}
			code := refusal.code
			if code == "" {
				code = "hidden"
			}
			refuse(code, msg)
		}
	}
	status := http.StatusOK
	if out.Written > 0 {
		status = http.StatusCreated
	}
	httpapi.JSON(w, status, out)
}

// importStatement writes one statement of the import, once: a statement the store
// already holds for (source, item) is a duplicate, and nothing is checked, stored
// or written for it. A text is kept in the document store once the statement has
// passed its checks, just before the write. It answers whether it wrote one.
func (s *Server) importStatement(ctx context.Context, p *httpapi.Principal, st knowledgeImportStore, docs knowledgeDocuments, req writeRequest, item, source string, text *string) (bool, *writeRefusal) {
	switch _, found, err := st.SourceItem(source, item); {
	case err != nil:
		return false, refusedUnreadable
	case found:
		return false, nil
	}
	a, refusal := buildStatement(req)
	var fresh bool
	if refusal == nil {
		fresh, refusal = newNativeSubject(st, a.Subject)
	}
	if refusal == nil {
		a.Source, a.SourceItem = source, item
		a, refusal = s.checkStatement(ctx, p, st, req, a, knowledgeImportMode, fresh)
	}
	if refusal == nil && text != nil {
		refusal = keepText(ctx, p, docs, item, *text)
	}
	if refusal != nil {
		return false, refusal
	}
	res, err := st.Write(ctx, a)
	if refusal := storeRefusal(err, false); refusal != nil {
		return false, refusal
	}
	if res.Created {
		s.knowledge.Index().Assert(res.Assertion)
	}
	return res.Created, nil
}

// newNativeSubject reports whether subject is a policy or source no statement is
// about yet: the import's own new policies, and the file's source. The statement
// that brings it into being decides who sees it, through its container.
func newNativeSubject(st knowledgeImportStore, subject string) (bool, *writeRefusal) {
	if !strings.HasPrefix(subject, "policy:") && !strings.HasPrefix(subject, "source:") {
		return false, nil
	}
	ids, err := st.BySubject(subject)
	if err != nil {
		return false, refusedUnreadable
	}
	return len(ids) == 0, nil
}

// textLiteral states a line's text as the statement's docref literal, by digest.
func textLiteral(req *writeRequest, text string) *writeRefusal {
	if req.Literal != nil || req.Object != "" {
		return &writeRefusal{status: http.StatusUnprocessableEntity, code: "invalid_statement", msg: `a line with "text" has neither an object nor a literal: the text is its value`}
	}
	sum := sha256.Sum256([]byte(text))
	req.Literal = &literalView{Type: "docref", Content: "sha256:" + hex.EncodeToString(sum[:])}
	return nil
}

// keepText keeps a line's text in the document store for the knowledge engine. It
// is stored as given and never read.
func keepText(ctx context.Context, p *httpapi.Principal, docs knowledgeDocuments, item, text string) *writeRefusal {
	rec, err := docs.Put(ctx, item+".txt", "text/plain", p.UserID, strings.NewReader(text))
	if err == nil {
		err = docs.Keep(rec.ID, knowledgeDocumentOwner)
	}
	if err != nil {
		return &writeRefusal{status: http.StatusUnprocessableEntity, code: "document_not_stored", msg: "the text could not be kept in the document store"}
	}
	return nil
}
