package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/knowledge/native"
	"github.com/pblumer/atlas/api/objectauth"
	"github.com/pblumer/atlas/job"
	"github.com/pblumer/atlas/logging"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"
)

// The verification of knowledge statements (AKE10 PR 10; ADR-0586 §5, ADR-0587 §5).
// Verified is reachable only by a person completing the built-in task of the system
// process atlas-knowledge-verification. Its service task, io.atlas.knowledge.verify,
// is answered here: it checks separation of duties, writes the decision to the
// native store, once per job, and only then completes the job.
//
// Nothing of this touches the hot path (I1–I6): the decision is a job completion
// like any other, and its effect on the native store is a side effect of the job's
// handler, idempotent by the job's key, so a handler run again after a crash between
// the write and the completion finds its record and completes.

const (
	// knowledgeVerifyProcess is the embedded system process; knowledgeVerifyForm its
	// task's form. Both exist only with --knowledge.
	knowledgeVerifyProcess = "atlas-knowledge-verification"
	knowledgeVerifyForm    = "knowledge-pruefen"
	// knowledgeVerifierRefused is the BPMN error a decision by someone who may not
	// make it raises. The process catches it and offers the task again.
	knowledgeVerifierRefused = "knowledge-verifier-refused"
)

// The verification process's variables.
const (
	kvAssertion = "assertionId"
	kvExtension = "extensionId"
	kvGroups    = "candidateGroups"
	kvStatement = "aussage"
	kvDecision  = "entscheidung"
	kvReason    = "begruendung"
)

// errKnowledgeVerify is a verification that cannot be decided at all: the job then
// fails, and after its retries an operator sees the incident.
var errKnowledgeVerify = errors.New("knowledge verification")

// knowledgeVerifyHandler answers io.atlas.knowledge.verify. It runs off the run
// loop: it asks the loop for the verifier and the owners' rules.
func (s *Server) knowledgeVerifyHandler(rd state.Reader) job.CompletingHandler {
	return func(j job.Job) (job.Completion, error) {
		return job.Completion{}, s.knowledgeVerify(context.Background(), rd, j, s.knowledgeStore())
	}
}

// knowledgeVerifyStore is what a verification reads and writes of the native store.
type knowledgeVerifyStore interface {
	statementVerifyStore
	knowledgeExtensionStore
}

// statementVerifyStore is what the verification of a statement reads and writes.
type statementVerifyStore interface {
	Get(id native.ID) (native.Assertion, bool, error)
	RecordVerification(ctx context.Context, w native.VerificationWrite) (native.VerificationResult, error)
}

// knowledgeStore is the engine's store, or nil while the engine is off.
func (s *Server) knowledgeStore() knowledgeVerifyStore {
	if s.knowledge == nil {
		return nil
	}
	return s.knowledge.Store()
}

// knowledgeVerify decides one verification job. A plain error fails the job; a
// *job.BPMNError sends the task back for somebody who may decide it.
func (s *Server) knowledgeVerify(ctx context.Context, rd state.Reader, j job.Job, st knowledgeVerifyStore) error {
	if st == nil {
		return fmt.Errorf("%w: the knowledge engine is off", errKnowledgeVerify)
	}
	ei, ok, err := rd.GetElementInstance(j.ElementInstanceKey)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", errKnowledgeVerify, err)
	case !ok:
		return fmt.Errorf("%w: no element instance %d", errKnowledgeVerify, j.ElementInstanceKey)
	}
	var system bool
	s.do(func() { system = s.isSystemDefKey(ei.ProcessDefKey) })
	if !system {
		// Only the platform's own process may say a statement is verified: a model
		// anybody deployed with this job type would otherwise be a way around the task.
		return fmt.Errorf("%w: io.atlas.knowledge.verify answers only the system process %s", errKnowledgeVerify, knowledgeVerifyProcess)
	}
	scope, err := state.VisibleVariablesMap(rd, j.ElementInstanceKey)
	if err != nil {
		return fmt.Errorf("%w: read the variables: %w", errKnowledgeVerify, err)
	}
	vars := make(map[string]string, len(scope))
	for name, v := range scope {
		if v.Kind == model.VarString {
			vars[name] = v.Text
		}
	}
	// The same process verifies statements and ontology extensions (ADR-0587 §4).
	if _, ok := vars[kvExtension]; ok {
		return s.decideExtension(ctx, vars, j, st)
	}
	return s.decideVerification(ctx, vars, j, st)
}

// decideVerification decides one verification from the job's variables.
func (s *Server) decideVerification(ctx context.Context, vars map[string]string, j job.Job, st statementVerifyStore) error {
	id, err := native.ParseID(vars[kvAssertion])
	if err != nil {
		return fmt.Errorf("%w: %s is not a statement id", errKnowledgeVerify, kvAssertion)
	}
	verdict, ok := knowledgeVerdicts[vars[kvDecision]]
	if !ok {
		return knowledgeRefuseVerifier("the decision is verified, rejected or disputed")
	}
	a, found, err := st.Get(id)
	switch {
	case err != nil:
		return fmt.Errorf("%w: read the statement: %w", errKnowledgeVerify, err)
	case !found:
		return fmt.Errorf("%w: statement %s is not in the store", errKnowledgeVerify, id)
	}
	verifier := vars[taskCompleterVar]
	switch {
	case verifier == "":
		return knowledgeRefuseVerifier("nobody is named as having decided")
	case verifier == a.By || verifier == a.ActingFor:
		return knowledgeRefuseVerifier("who wrote a statement, or had an agent propose it, does not verify it")
	}
	p, err := s.principalOf(verifier)
	switch {
	case errors.Is(err, httpapi.ErrNoSuchPrincipal):
		return knowledgeRefuseVerifier("the person who decided has no account")
	case err != nil:
		return fmt.Errorf("%w: resolve the verifier: %w", errKnowledgeVerify, err)
	}
	visible, err := see(ctx, s.knowledgeAuthz(), p, objectauth.Object{Kind: "assertion", ID: id.String()})
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", errKnowledgeVerify, err)
	case !visible[0]:
		return knowledgeRefuseVerifier("the person who decided may not see the statement")
	}
	// Idempotent by the job's key: a run after a crash between this write and the
	// completion finds its record.
	res, err := st.RecordVerification(ctx, native.VerificationWrite{
		AssertionID: id, Verdict: verdict, By: verifier, Reason: vars[kvReason],
		ProcessInstanceKey: strconv.FormatUint(j.ProcessInstanceKey, 10),
		JobKey:             strconv.FormatUint(j.Key, 10),
	})
	if err != nil {
		return fmt.Errorf("%w: record the decision: %w", errKnowledgeVerify, err)
	}
	if res.Created {
		s.knowledge.Index().Verify(id, verdict)
	}
	return nil
}

// knowledgeVerdicts are the decisions the task offers.
var knowledgeVerdicts = map[string]native.Verification{
	"verified": native.VerificationVerified,
	"rejected": native.VerificationRejected,
	"disputed": native.VerificationDisputed,
}

func knowledgeRefuseVerifier(why string) error {
	return &job.BPMNError{Code: knowledgeVerifierRefused, Message: why}
}

// startKnowledgeVerification starts one verification of a, addressed to the groups
// the vocabulary names for its predicate, and answers the instance's key.
func (s *Server) startKnowledgeVerification(a native.Assertion) (uint64, error) {
	groups, err := s.vocabulary().CandidateGroups(a.Predicate)
	if err != nil {
		return 0, err
	}
	object := a.Object
	switch {
	case a.Literal && s.personalPredicate(a.Predicate):
		// The task is no place for personal data: the verifier reads the value in
		// the statement, where it is deciphered for whom may see it.
		object = "(personal data: read the statement)"
	case a.Literal:
		object = strconv.Quote(object)
	}
	return s.startVerificationProcess(kvAssertion, a.ID.String(), groups, a.Subject+" "+a.Predicate+" "+object)
}

// startVerificationProcess starts one instance of the verification process for the
// statement or extension idVar names, addressed to groups and showing text, and
// answers the instance's key.
func (s *Server) startVerificationProcess(idVar, id string, groups []string, text string) (uint64, error) {
	var defKey, inst uint64
	s.do(func() {
		if d := s.latestDeploymentOf(knowledgeVerifyProcess); d != nil {
			defKey = d.Key
		}
	})
	if defKey == 0 {
		return 0, errors.New("the verification process is not deployed")
	}
	vars := []model.VariableValue{
		{Name: idVar, Kind: model.VarString, Text: id},
		{Name: kvGroups, Kind: model.VarString, Text: strings.Join(groups, ",")},
		{Name: kvStatement, Kind: model.VarString, Text: text},
	}
	s.do(func() { s.proc.CreateInstanceReporting(defKey, &inst, vars...) })
	// The key is reported once the command has run.
	if err := s.drive(); err != nil || inst == 0 {
		return 0, errors.Join(errors.New("the verification instance was not created"), err)
	}
	return inst, nil
}

// refuseAgentVerification refuses an agent completing a verification task. Agents
// are never verifiers (ADR-0587 §5): the decision is a person's, and the completion
// names only the person an agent acts for.
func (s *Server) refuseAgentVerification(w http.ResponseWriter, r *http.Request, key uint64) bool {
	p := httpapi.PrincipalFrom(r.Context())
	if p == nil || p.ClientID == "" {
		return false
	}
	var verification bool
	s.do(func() {
		if jv, ok, err := s.store.GetJob(key); err == nil && ok {
			tr := s.enrichTask(key, jv)
			verification = tr.ProcessID == knowledgeVerifyProcess && s.isSystemDefKey(tr.ProcessDefKey)
		}
	})
	if !verification {
		return false
	}
	auditRefusal(r, logging.KnowledgeRefused, "an agent may not verify a knowledge statement",
		knowledgeAuditActor(r, slog.String("reason", "agent_verifies"), slog.Uint64("task", key))...)
	knowledgeError(w, http.StatusForbidden, "agents_do_not_verify", "a knowledge statement is verified by a person, not by an agent")
	return true
}
