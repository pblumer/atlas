package api

// Erasure of the knowledge engine's personal data (ADR-0587 §7, AKE10 PR 13).
//
// A predicate the ontology declares personal data carries a value about a person,
// and every statement of it names that person: its data subject, declared by the
// writer and never inferred (ADR-0314). The value is enciphered under the data
// subject's key before the statement is written, and the content digest the store
// keeps is keyed by that key, so no plain hash of the value is left either. The
// subject is the same as a process's: DELETE /api/v1/personal-data/{subject}
// destroys one key, and with it the person's values in processes, documents and
// knowledge alike, in every copy of the journal and every backup.
//
// After an erasure a statement still exists, with who wrote it, when and about
// which node, and reads as erased. The index holds no values; it is rebuilt so
// that an erased statement's edges leave it.

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/vault"
)

// maxDataSubject bounds a data subject's id: the vault names its key file by it.
const maxDataSubject = 100

// personalPredicate reports whether the vocabulary declares pred personal data.
func (s *Server) personalPredicate(pred string) bool {
	p, ok := s.vocabulary().Predicate(pred)
	return ok && p.PersonalData
}

// personalName binds a sealed value to the statement's subject and predicate, so
// an envelope moved to another statement does not open.
func personalName(a native.Assertion) string {
	return "knowledge:" + a.Subject + " " + a.Predicate
}

// checkDataSubject refuses a data subject where it does not belong, and its absence
// where it does. It runs once the predicate is known to the vocabulary.
func (s *Server) checkDataSubject(req writeRequest, a native.Assertion) *writeRefusal {
	personal := s.personalPredicate(a.Predicate)
	switch {
	case !personal && req.DataSubject != "":
		return &writeRefusal{status: http.StatusUnprocessableEntity, code: "invalid_statement",
			msg: "dataSubject names whose personal data a value is; " + a.Predicate + " is not declared personal data"}
	case !personal:
		return nil
	case !validDataSubject(req.DataSubject):
		return &writeRefusal{status: http.StatusUnprocessableEntity, code: "data_subject_required",
			msg: fmt.Sprintf("%s is personal data: name its data subject in dataSubject, the id the person's data is erased by (at most %d characters)", a.Predicate, maxDataSubject)}
	case s.vault == nil:
		return &writeRefusal{status: http.StatusUnprocessableEntity, code: "vault_disabled",
			msg: "personal data is enciphered under a key in the vault, and this server runs with the vault disabled (ADR-0314)"}
	}
	return nil
}

// validDataSubject: a data subject is an id, trimmed, printable and short.
func validDataSubject(id string) bool {
	if id == "" || len(id) > maxDataSubject || strings.TrimSpace(id) != id {
		return false
	}
	return !strings.ContainsFunc(id, func(r rune) bool { return !unicode.IsPrint(r) })
}

// sealPersonal enciphers a's value under subject's key and keys its digest by it.
// a is otherwise ready to write: the digest covers it as it will be stored.
func (s *Server) sealPersonal(subject string, a native.Assertion) (native.Assertion, error) {
	name := personalName(a)
	// Both use the subject's key: one fails where the other does.
	digest, errDigest := s.vault.Digest(subject, name, []byte(a.PlainDigest()))
	env, errSeal := s.vault.Seal(subject, name, 0, a.Object)
	if err := errors.Join(errDigest, errSeal); err != nil {
		return a, err
	}
	a.Object, a.ContentDigest = env.Text(), hex.EncodeToString(digest)
	return a, nil
}

// openPersonal shows a personal statement's value, deciphered, with its data
// subject, or marks it erased. Any other statement it leaves as it is.
func (s *Server) openPersonal(v *statementView) error {
	if v.Literal == nil || !s.personalPredicate(v.Predicate) {
		return nil
	}
	env, ok := vault.ParseEnvelope(v.Literal.Content)
	if !ok {
		return fmt.Errorf("knowledge: personal statement %s holds no envelope", v.ID)
	}
	v.DataSubject = env.Subject
	if s.vault == nil {
		return errors.New("knowledge: a personal statement and no vault to open it")
	}
	plain, err := s.vault.Open(personalName(native.Assertion{Subject: v.Subject, Predicate: v.Predicate}), env)
	switch {
	case errors.Is(err, vault.ErrErased):
		v.Literal, v.Erased = nil, true
		return nil
	case err != nil:
		return err
	}
	v.Literal.Content = plain
	return nil
}

// knowledgeErased reports a statement whose data subject's key is gone, or a
// personal one purged, whose data subject nobody can tell any more. The index
// leaves such statements out, and a purge turns the first into the second. Without
// a vault nothing can be told erased, and the index, which holds no values, keeps
// them.
func (s *Server) knowledgeErased(a native.Assertion) (bool, error) {
	if !a.Literal || !s.personalPredicate(a.Predicate) {
		return false, nil
	}
	if a.Purged() {
		return true, nil
	}
	if s.vault == nil {
		return false, nil
	}
	env, ok := vault.ParseEnvelope(a.Object)
	if !ok {
		return false, nil
	}
	has, err := s.vault.HasDataKey(env.Subject)
	return !has, err
}

// knowledgeAfterErasure rebuilds the index once a data subject's key is gone, so
// that their statements' edges leave it, and purges their statements, so that the
// ciphertext leaves the store's files too.
func (s *Server) knowledgeAfterErasure() {
	if s.knowledge != nil {
		s.knowledge.Index().RequestRebuild()
		s.knowledge.RequestPurge()
	}
}
