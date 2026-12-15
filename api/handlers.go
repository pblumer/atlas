package api

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pblumer/atlas/api/layout"
	"github.com/pblumer/atlas/api/taskfolder"
	"github.com/pblumer/atlas/api/vault"
	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/connector/ad"
	"github.com/pblumer/atlas/connector/agent"
	"github.com/pblumer/atlas/connector/atlasreport"
	"github.com/pblumer/atlas/connector/calendar"
	"github.com/pblumer/atlas/connector/carddav"
	"github.com/pblumer/atlas/connector/clio"
	"github.com/pblumer/atlas/connector/csvimport"
	"github.com/pblumer/atlas/connector/discord"
	"github.com/pblumer/atlas/connector/entra"
	"github.com/pblumer/atlas/connector/exchange"
	"github.com/pblumer/atlas/connector/googlecontacts"
	"github.com/pblumer/atlas/connector/googlesheets"
	"github.com/pblumer/atlas/connector/jira"
	"github.com/pblumer/atlas/connector/ldap"
	"github.com/pblumer/atlas/connector/ldif"
	"github.com/pblumer/atlas/connector/mail"
	"github.com/pblumer/atlas/connector/mcptool"
	"github.com/pblumer/atlas/connector/remedy"
	"github.com/pblumer/atlas/connector/rest"
	"github.com/pblumer/atlas/connector/s3"
	"github.com/pblumer/atlas/connector/scim"
	"github.com/pblumer/atlas/connector/script"
	"github.com/pblumer/atlas/connector/sharepoint"
	"github.com/pblumer/atlas/connector/sharepointserver"
	"github.com/pblumer/atlas/connector/soap"
	"github.com/pblumer/atlas/connector/sqldb"
	"github.com/pblumer/atlas/connector/teamsphone"
	"github.com/pblumer/atlas/connector/temis"
	"github.com/pblumer/atlas/connector/webscrape"
	"github.com/pblumer/atlas/connector/wikiwikibangbang"
	"github.com/pblumer/atlas/dmn"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/expr"
	"github.com/pblumer/atlas/expr/feelers"
	"github.com/pblumer/atlas/logging"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/state"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/infomodel"
	"github.com/pblumer/atlas/api/workerproto"
	"github.com/pblumer/atlas/workertype"
)

// deployedProcess is one process registered by a deployment. A collaboration
// deploys several (one per executable pool); a plain model deploys one.
type deployedProcess struct {
	Key       uint64 `json:"key"`
	ProcessID string `json:"processId"`
	Name      string `json:"name"`
	Version   int32  `json:"version"`
}

// deployResp echoes the first deployed process flat (single-process clients read
// key/processId/version) and lists every process the model deployed, so a
// collaboration surfaces all its pools.
type deployResp struct {
	Key         uint64            `json:"key"`
	ProcessID   string            `json:"processId"`
	Version     int32             `json:"version"`
	Deployments []deployedProcess `json:"deployments"`
	// Warnings are things that deployed fine but will not hold as written: a worker
	// reference naming something that is not configured, or is configured as another
	// kind, or cannot be built; and an Atlas extension element bound to a namespace
	// that is not Atlas', which runs but which the Modeler cannot read back. The
	// deploy succeeds anyway (a model is routinely deployed before its workers
	// exist), but the author is told now rather than by the first token to park, or
	// by the first save that drops their configuration (ADR-0158).
	Warnings []string `json:"warnings,omitempty"`
}

type processResp struct {
	Key        uint64 `json:"key"`
	ProcessID  string `json:"processId"`
	Name       string `json:"name"`
	Version    int32  `json:"version"`
	DeployedAt int64  `json:"deployedAt"`
	// ProjectID names the project this definition's draft belonged to at deploy time,
	// so the Modeler home groups deployed definitions into the same project folders as
	// design-time artifacts (ADR-0034). Empty for a definition deployed outside a
	// project, which the UI shows under "Ungrouped".
	ProjectID string `json:"projectId,omitempty"`
	// ApplicationName is the name of that application, so the Tasks app's Start view
	// can group the startable processes under it without reading the application
	// list. Absent where the caller may not see the application (ADR-0071): a private
	// application's name stays as hidden as the application, and only its opaque id
	// is listed. Absent, too, for a definition filed under no application or under
	// one deleted since (ADR-0466).
	ApplicationName string `json:"applicationName,omitempty"`
	// CollaborationKey groups a collaboration's pools: when non-zero, this process
	// is a pool of a collaboration and the value is the stable key the Operations
	// replay view is opened with (#/operations/c/{collaborationKey}). Zero for a
	// standalone process (ADR-0038).
	CollaborationKey uint64 `json:"collaborationKey,omitempty"`
	// StartFormID names the form the UI shows before starting an instance, empty
	// when the process has no start form (ADR-0028). It lets the Tasks app offer a
	// "start via form" flow whose submitted data becomes the start variables.
	StartFormID string `json:"startFormId,omitempty"`
	// StartVariables are the start variables the process declares (atlas:startForm),
	// absent when it declares none. A start surface that shows the start form renders
	// the ones the form does not bind beside it, so the form does not silently replace
	// the declaration: without them a declared value the form never asks for is simply
	// missing from every instance started that way.
	StartVariables []startVariableResp `json:"startVariables,omitempty"`
	// Constants are the values every instance of this definition starts with and nobody
	// is asked for (atlas:constants, ADR-0454), absent when it declares
	// none. Listed so a client can tell them from inputs: a start variable naming one is
	// dropped, because the constant is written first.
	Constants []constantResp `json:"constants,omitempty"`
	// Executable is the process's bpmn:isExecutable flag. A non-executable process
	// still lists (so it can be inspected) but is omitted from the start surfaces and
	// cannot be started. Always emitted so the UI can filter on it.
	Executable bool `json:"executable"`
	// VersionTag is the process's atlas:versionTag revision label, empty when unset.
	VersionTag string `json:"versionTag,omitempty"`
	// Active reports whether the definition may auto-start new instances from its
	// timer/message/signal start events. A deactivated definition (false) stays
	// deployed and keeps its running instances, but does not self-start (ADR-0119).
	// Always emitted so the UI can render the active/inactive control unambiguously.
	Active bool `json:"active"`
	// DiagramUpdatedAt / DiagramUpdatedBy stamp the last layout-only adjustment made
	// to this definition's diagram (ADR-0251), absent when
	// the picture is still the one it was deployed with. The UI says so where the
	// diagram is shown: the drawing is no longer the deployed artefact, and a reader
	// comparing it against a printed copy deserves to know that before they conclude
	// somebody redeployed.
	DiagramUpdatedAt     int64  `json:"diagramUpdatedAt,omitempty"`
	DiagramUpdatedBy     string `json:"diagramUpdatedBy,omitempty"`
	DiagramUpdatedByName string `json:"diagramUpdatedByName,omitempty"`
	// DeployedBy is the account that deployed this version (ADR-0205), and
	// DeployedByName the name a colleague knows it by: a version is created by its
	// deploy, so this is who created what the Modeler shows when it opens one. Both
	// absent where nobody is known — a system deploy, authentication off, or a
	// version deployed before it was recorded.
	DeployedBy     string `json:"deployedBy,omitempty"`
	DeployedByName string `json:"deployedByName,omitempty"`
	// FrozenDecisions are the decisions this definition's latest-bound business rule
	// tasks were frozen on when it was deployed under ADR-0319, and what latest
	// resolves to now. Absent on every definition that follows latest, which is every
	// one deployed since ADR-0423 — so the listing says which definitions do not
	// behave as their binding reads, and only those.
	FrozenDecisions []frozenDecisionResp `json:"frozenDecisions,omitempty"`
}

// startVariableResp is one declared start variable as the start surfaces read it: the
// same {name, type, default, required} the Modeler reads off the model.
type startVariableResp struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Default  string `json:"default,omitempty"`
	Required bool   `json:"required,omitempty"`
}

// startVariablesOf is a definition's declared start variables in their response shape,
// nil when it declares none, so the field is left out of the listing.
func startVariablesOf(cp *compiler.CompiledProcess) []startVariableResp {
	decl := cp.StartVariables()
	if len(decl) == 0 {
		return nil
	}
	out := make([]startVariableResp, len(decl))
	for i, v := range decl {
		out[i] = startVariableResp{Name: v.Name, Type: v.Type, Default: v.Default, Required: v.Required}
	}
	return out
}

// constantResp is one process constant as declared: its name, type and value.
type constantResp struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
	// Source is "application" or "server" for a constant whose value the installation
	// holds — read as application.NAME or server.NAME, its Value then only the fallback
	// (ADR-0453, ADR-0456); absent for a process constant.
	Source string `json:"source,omitempty"`
	// Info marks a fact Atlas fills itself, such as server.environment.
	Info bool `json:"info,omitempty"`
}

// constantsOf is a definition's constants in their response shape, nil when it declares
// none, so the field is left out of the listing.
func constantsOf(cp *compiler.CompiledProcess) []constantResp {
	decl := cp.Constants()
	if len(decl) == 0 {
		return nil
	}
	out := make([]constantResp, len(decl))
	for i, c := range decl {
		out[i] = constantResp{Name: c.Name, Type: c.Type, Value: c.Value, Source: c.Namespace, Info: c.Info}
	}
	return out
}

// collaborationParticipants reports how many <participant> pools a model's
// <collaboration> declares. Two or more marks the XML as a collaboration whose
// pools deploy as sibling definitions sharing this XML (ADR-0023).
func collaborationParticipants(body []byte) int {
	// Most models are a single process and never name a participant; answering them
	// without a parse keeps the draft list from decoding every model it lists.
	if !bytes.Contains(body, []byte("participant")) {
		return 0
	}
	var d struct {
		Participants []struct{} `xml:"collaboration>participant"`
	}
	// A deployed body is well-formed XML; on the impossible parse error the zero
	// value (no participants) is the right answer anyway.
	_ = xml.Unmarshal(body, &d)
	return len(d.Participants)
}

// poolSiblings returns the deployments that are pools of the same collaboration
// as d — every deployment sharing d's identical BPMN body — keeping the highest
// version of each pool (so a redeploy of the same collaboration shows its current
// pools), in registration order. For a standalone process it returns just d.
// Must be called on the run-loop goroutine.
func (s *Server) poolSiblings(d *deployment) []*deployment {
	if d.pools() < 2 {
		return []*deployment{d}
	}
	latest := map[string]*deployment{}
	for _, key := range s.order {
		sib := s.deployments[key]
		if !bytes.Equal(sib.xml, d.xml) {
			continue
		}
		if cur, ok := latest[sib.ProcessID]; !ok || sib.Version > cur.Version {
			latest[sib.ProcessID] = sib
		}
	}
	var out []*deployment
	for _, key := range s.order {
		sib := s.deployments[key]
		if latest[sib.ProcessID] == sib {
			out = append(out, sib)
		}
	}
	return out
}

// collaborationKeyOf returns the stable group key for the collaboration d belongs
// to, or 0 when d is a standalone process. poolSiblings lists pools in
// registration order and keys are assigned monotonically, so the first pool
// carries the smallest key — a stable group id. Must be called on the run-loop
// goroutine.
func (s *Server) collaborationKeyOf(d *deployment) uint64 {
	pools := s.poolSiblings(d)
	if len(pools) < 2 {
		return 0
	}
	return pools[0].Key
}

// processIdentity extracts the first process element's id and name from BPMN XML.
// encoding/xml matches on local name, so it works whether or not the element
// carries a namespace prefix (<process> or <bpmn:process>).
func processIdentity(body []byte) (id, name string) {
	var d struct {
		Processes []struct {
			ID   string `xml:"id,attr"`
			Name string `xml:"name,attr"`
		} `xml:"process"`
	}
	if err := xml.Unmarshal(body, &d); err != nil || len(d.Processes) == 0 {
		return "", ""
	}
	return d.Processes[0].ID, d.Processes[0].Name
}

type infoResp struct {
	Product string `json:"product"`
	Version string `json:"version"`
	// Docs reports whether the OpenAPI spec and the API explorer are served
	// (the --docs gate, ADR-0043), so the web UI can show or hide its
	// "API Explorer" entry without probing /api/docs.
	Docs bool `json:"docs"`
	// Catalogue reports whether the shop, the catalogue, the orders and the
	// inventory are served (the --catalogue gate,
	// ADR-0434), so the Console can leave them out
	// of its menus rather than lead somebody to a view whose every call is a 404.
	Catalogue bool `json:"catalogue"`
	// Knowledge reports whether the knowledge engine runs (--knowledge, AKE10), so
	// the MCP adapter offers its tools only where its routes are served.
	Knowledge bool `json:"knowledge"`
	// MCPShop reports whether the shop's customer side — ordering, following and
	// changing orders, approving, a customer's actions — is offered to agents over
	// MCP (the --mcp-shop switch, ADR-0550), so an adapter
	// or an agent can say so before a tool call is refused.
	MCPShop bool `json:"mcpShop"`
	// FullReplayMaxIterations is the largest multi-instance body the Operations
	// replay still loads in full (--replay-full-max-iterations, ADR-0517); an instance
	// with a larger one, or with more than four times this across its bodies, opens in
	// the bounded view.
	FullReplayMaxIterations int `json:"fullReplayMaxIterations"`
	// Revision/BuildTime/Modified/Go are the binary's embedded VCS build metadata,
	// so the web UI can show exactly which commit the running server was built from.
	Revision  string `json:"revision,omitempty"`
	BuildTime string `json:"buildTime,omitempty"`
	Modified  bool   `json:"modified"`
	Go        string `json:"go,omitempty"`
}

type runtimeElement struct {
	ElementID string `json:"elementId"`
	Type      string `json:"type"`
	Tokens    int    `json:"tokens"`    // tokens sitting here now (live — drawn green)
	Visits    int    `json:"visits"`    // tokens that have ever arrived here (history: completed + cancelled + live)
	Incidents int    `json:"incidents"` // of those live tokens, how many are parked behind an incident (drawn red)
	// Terminated is how many of the visits left cancelled rather than completed — a
	// losing event-gateway branch, a scope torn down, an activity a boundary event
	// interrupted. The gray "passed through" badge is visits − tokens − terminated, so
	// a diagram can say which branch of a deferred choice actually won: both branches
	// are armed and both are visited, and only this number differs
	// (ADR-0249).
	Terminated int `json:"terminated"`
}

// runtimeIncident is one unresolved incident on the overlay: which element instance is
// parked, why, and what to resolve. It carries the *BPMN* element id (the diagram
// speaks that, while model.IncidentValue holds the compiled index) so the browser can
// mark the shape without a second lookup.
type runtimeIncident struct {
	ElementInstanceKey uint64 `json:"elementInstanceKey"`
	ProcessInstanceKey uint64 `json:"processInstanceKey"`
	JobKey             uint64 `json:"jobKey"`
	ElementID          string `json:"elementId"`
	RaisedAt           int64  `json:"raisedAt"`
	Message            string `json:"message"`
	// Worker names the server-registered worker the stuck task refers to, and
	// ConnectorKind the kind it needs; ConnectorID is the configured record's id when
	// one exists under that name and kind. A worker task's incident is usually a
	// worker problem, and the fix is a field on the worker — so the operator gets
	// there from the incident instead of reading the name out of a message (ADR-0160).
	// All three are empty for a task that names no worker.
	Connector     string `json:"connector,omitempty"`
	ConnectorKind string `json:"connectorKind,omitempty"`
	ConnectorID   string `json:"connectorId,omitempty"`
	// RepairForm is the form the modeler bound to this task for repairing a parked
	// instance of it (ADR-0169) — the fields worth looking at when this task goes wrong,
	// instead of the whole variable set as raw JSON. Empty when the task names none, in
	// which case the raw editor is the only way, exactly as before. It is a better
	// editor over the audited operator override (ADR-0098), never a second write path.
	RepairForm string `json:"repairForm,omitempty"`
}

type runtimeResp struct {
	Instances int `json:"instances"`
	// Finished is how many of this definition's instances have ended, from the O(1)
	// per-definition counter (ADR-0083). It rides here because the live view already
	// polls this endpoint and needs a real total to say what its (paged) instance
	// list was drawn from — a panel that reports the size of its own page as the
	// total is read as the whole truth.
	Finished int              `json:"finished"`
	Tokens   int              `json:"tokens"`
	Elements []runtimeElement `json:"elements"`
	// Incidents is why a token is not moving (ADR-0061). Without it a parked token
	// renders exactly like one that is legitimately waiting, which is the reading an
	// operator then gives it — "the task is still open" — while the engine has in fact
	// been holding a failure for hours (ADR-0150).
	Incidents []runtimeIncident `json:"incidents"`
	// IncidentTotal is how many of this definition's tokens are parked right now —
	// the number the diagram's badges and the header pill say, which is not the
	// length of the list above: that list is a bounded page of *details*, and under a
	// flood it is a hundred rows out of thousands.
	//
	// Keeping the two apart is the whole point. A count read off the page was a
	// floor presented as a total, and a page the bounded scan never reached made it a
	// zero presented as a total — a process with thousands of parked tokens rendering
	// as healthy on its own diagram (ADR-0366).
	IncidentTotal int `json:"incidentTotal"`
	// IncidentsTruncated marks a capped page: more tokens are parked than the overlay
	// details. It says nothing about the counts, which are exact whenever
	// IncidentCountsExact is set — it is what tells the browser the *panel* is showing
	// a page, so it can point at the incidents view for the rest.
	IncidentsTruncated bool `json:"incidentsTruncated"`
	// IncidentCountsExact reports that IncidentTotal and the per-element counts are
	// the whole truth rather than what a bounded scan happened to reach. False only
	// when the exact reading could not be taken at all (the loop is closing, or the
	// store errored), in which case the counts fall back to the bounded scan's and a
	// reader must treat them as a floor.
	IncidentCountsExact bool `json:"incidentCountsExact"`
	// Flows is how many tokens arrived over each sequence flow, the arrows' half of the
	// heatmap (ADR-0496): for the whole definition from the
	// maintained counter, for one isolated instance folded from its own trail. A flow no
	// token took is absent, as an element no token reached is; the browser draws the
	// diagram's other arrows at zero.
	Flows []runtimeFlow `json:"flows"`
}

// runtimeFlow is one sequence flow on the overlay, named by its BPMN id.
type runtimeFlow struct {
	FlowID string `json:"flowId"`
	Visits int    `json:"visits"`
}

// maxRuntimeIncidents bounds the overlay's *details* — how many rows the resolve panel
// is handed for one definition, or for one isolated instance.
//
// It no longer bounds a count, and the second bound that used to stand beside it
// (how far the aggregate view read on the run loop to find its incidents) is gone
// entirely. Between them those two are what made a flood on one definition read as a
// healthy diagram on another: the counts came off the page, the page came off a scan in
// key order, and the scan was spent before it reached the definition being drawn
// (ADR-0366).
//
// Counts now come from the off-loop reading in api/runtimeincidents.go, which walks
// the whole family and is exact; this is only the size of the page.
const maxRuntimeIncidents = 100

// collabPool is one pool (participant) of a collaboration, as a deployed
// definition the collaboration runtime aggregates.
type collabPool struct {
	Key       uint64 `json:"key"`
	ProcessID string `json:"processId"`
	Name      string `json:"name"`
	Version   int32  `json:"version"`
}

// collabFlow is one delivered message flow on the replay timeline: which message
// crossed to which receiving element, when, and between which instances. The
// receiving element is the message-flow edge's target on the shared diagram.
type collabFlow struct {
	At                int64  `json:"at"` // unix nanoseconds
	MessageName       string `json:"messageName"`
	CorrelationKey    string `json:"correlationKey"`
	ReceiverElementID string `json:"receiverElementId"`
	SenderInstance    uint64 `json:"senderInstance,omitempty"`
	ReceiverInstance  uint64 `json:"receiverInstance,omitempty"`
}

// collabRuntimeResp is the whole collaboration's runtime for the replay view:
// its pools, the merged live/visited element overlay across every pool, and the
// time-ordered message flows that crossed between them (ADR-0038).
type collabRuntimeResp struct {
	Pools        []collabPool     `json:"pools"`
	Instances    int              `json:"instances"`
	Tokens       int              `json:"tokens"`
	Elements     []runtimeElement `json:"elements"`
	MessageFlows []collabFlow     `json:"messageFlows"`
}

// timelineStep is one element activation on a single instance's replay timeline:
// which BPMN element a token entered, its type, when, and the variable values as
// they stood when the token entered it (ADR-0046, ADR-0048). Steps are ordered
// oldest-first, so the Operations view can step through them and show the
// variables at each point.
type timelineStep struct {
	At        int64          `json:"at"`              // unix nanoseconds (element activated)
	EndAt     int64          `json:"endAt,omitempty"` // unix nanoseconds (element completed), 0 if still active
	ElementID string         `json:"elementId"`
	Type      string         `json:"type"`
	Variables []variableView `json:"variables"`
	// VariablesAfter is the variable set as it stood once this element finished, where
	// Variables is the set it saw on entry (ADR-0159). A task that writes its result on
	// completion — a job's outputs, an output mapping — shows nothing in Variables, so
	// the replay would report "no variables" for an element that in fact produced some.
	// Absent while the element is still active or parked, since it has not finished.
	VariablesAfter []variableView `json:"variablesAfter,omitempty"`
	// Writes is what this element instance itself produced: every variable its own
	// processing wrote, at the value it last wrote (ADR-0219).
	// This is the honest answer to "what came out of this task", which the difference
	// between Variables and VariablesAfter is not — two branches of a fork each see the
	// other's writes land inside their own window, so a diff credits both writes to both
	// tasks. Absent for an element that wrote nothing, and for every element of an
	// instance whose history predates attribution (see VariableAttribution).
	Writes []variableView `json:"writes,omitempty"`
	// Inputs is what this element itself was handed: the values its zeebe:ioMapping
	// inputs were evaluated to, in its own activity-local scope (ADR-0068). Variables
	// and VariablesAfter carry the process (and subprocess) scopes, so these locals are
	// on the log but in neither. Absent for an element that declares no input mapping.
	Inputs []variableView `json:"inputs,omitempty"`
	// Iteration is which round of a loop this step is, 1-based, from the loopCounter the
	// engine binds into the round's own scope (ADR-0077/0133). Zero for an element that
	// is not one round of a loop, so a plain step carries nothing extra.
	Iteration          int    `json:"iteration,omitempty"`
	Position           uint64 `json:"position"`
	TokenID            uint64 `json:"tokenId,omitempty"`
	ParentTokenID      uint64 `json:"parentTokenId,omitempty"` // durable lineage for exact MI body grouping
	ElementInstanceKey uint64 `json:"elementInstanceKey,omitempty"`
	// InIteration is the element instance key of the multi-instance iteration this step
	// ran inside — an inner element of a multi-instance subprocess, or a nested body —
	// so the history can nest it under that iteration instead of listing every
	// iteration's inner steps side by side (ADR-0517's outline owner, read back). Token
	// lineage cannot say this: an embedded subprocess's inner start gets a fresh token.
	// Zero for a step outside any iteration, for an iteration itself (its body groups it
	// by ParentTokenID), and wherever the store does not hold the owner.
	InIteration     uint64 `json:"inIteration,omitempty"`
	SourceElementID string `json:"sourceElementId,omitempty"`
	Action          string `json:"action,omitempty"`
	Relation        string `json:"relation,omitempty"`
	// ChildInstanceKey is the process instance a call activity started as its child
	// (ADR-0076), so the replay view can drill from the caller's call activity into
	// the child's own replay. Zero for a non-call-activity step, or a call activity
	// whose child was never created (it parked). Resolved by the reverse
	// ParentElementInstanceKey link, covering active and completed children.
	ChildInstanceKey uint64 `json:"childInstanceKey,omitempty"`
	// Manual attributes a step an operator forced rather than one the engine drove on
	// its own (ADR-0159) — who completed the parked job by hand, and why. Absent for
	// every ordinary step, so its presence alone marks the intervention.
	Manual *manualActionView `json:"manual,omitempty"`
	// Loop explains a looping activity: what the model says it repeats while (or until),
	// its cap, which round this step is, and — on a round — whether the loop went round
	// again and what ended it (ADR-0077/0133). Absent for every element that does not
	// loop. See timeline_loop.go.
	Loop *loopView `json:"loop,omitempty"`
	// Migration marks the one step that is not an element activation at all: the point
	// at which an operator rebound this instance to another version of its process
	// (ADR-0162). It sits in the ordered step list at the log position the migration
	// happened, because that is the whole point — the steps before it name elements of
	// the version the instance left, and only the boundary explains why. Absent on
	// every ordinary step; present only with Action "migrate".
	Migration *migrationView `json:"migration,omitempty"`
	// Fork is the other step that is not an element activation: the point at which this
	// instance's work left for a new instance of another version, or arrived from an
	// older one (ADR-0389). A replay that simply stopped
	// mid-diagram reads as a defect and one that starts mid-diagram reads as a ghost;
	// this row is what makes each of them a decision somebody made, with a reason.
	// Absent on every ordinary step; present only with Action "fork".
	Fork *forkView `json:"fork,omitempty"`
}

// forkView renders one end of a fork on the replay timeline: which instance the work
// went to or came from, the version it is running there, and who decided it. Direction
// is "out" on the instance that was ended and "in" on the one continuing it — the two
// halves are separate records on separate instances, so a reader never has to work out
// which side of the link they are on.
type forkView struct {
	Direction   string `json:"direction"`
	InstanceKey uint64 `json:"instanceKey,omitempty"`
	Version     int32  `json:"version,omitempty"`
	Actor       string `json:"actor,omitempty"`
	Reason      string `json:"reason"`
	At          int64  `json:"at"`
}

// forkRow is one fork as read off the operator-action log, before the instance it links
// to is resolved: the record says which way the work went and why, and the instance's
// own Predecessor/Successor field says where — one link per direction, so the pair is
// unambiguous without the record carrying a key.
type forkRow struct {
	pos    uint64
	at     int64
	kind   model.OperatorActionKind
	actor  string
	reason string
}

// migrationView renders one migration on the replay timeline (ADR-0162): which version
// the instance left, which it arrived on, who moved it and why. Both sides are named the
// way an operator reads a process — its version number and tag — rather than by the
// definition keys the log actually stores. A side whose definition has since been
// deleted keeps its key and reports no version, which is the honest answer: the record
// says the instance was there, and nothing left can say what "there" looked like.
type migrationView struct {
	FromProcessDefKey uint64 `json:"fromProcessDefKey"`
	FromVersion       int32  `json:"fromVersion,omitempty"`
	FromVersionTag    string `json:"fromVersionTag,omitempty"`
	ToProcessDefKey   uint64 `json:"toProcessDefKey"`
	ToVersion         int32  `json:"toVersion,omitempty"`
	ToVersionTag      string `json:"toVersionTag,omitempty"`
	Actor             string `json:"actor,omitempty"`
	Reason            string `json:"reason"`
	At                int64  `json:"at"`
}

// migrationRow is one migration as read off the log, before it is resolved into the
// view above: the target version is not on the record, it is the source of the next
// migration (or the definition the instance is on now).
type migrationRow struct {
	pos    uint64
	at     int64
	from   uint64
	actor  string
	reason string
}

// manualActionView renders one operator intervention on a step for the operator UI
// (ADR-0159). Reason is always present — the routes that mint these records require it
// — while Actor is empty when auth is off or the caller was unidentified, exactly like
// the variable-override attribution it sits beside.
type manualActionView struct {
	Action string `json:"action"`
	Actor  string `json:"actor,omitempty"`
	Reason string `json:"reason"`
	At     int64  `json:"at"`
	// ErrorCode is the BPMN error a throw by hand threw (ADR-0089); absent for a
	// completion by hand.
	ErrorCode string `json:"errorCode,omitempty"`
}

type timelineToken struct {
	TokenID uint64 `json:"tokenId"`
	// ParentTokenID is the token this one was forked from — 0 where nothing forked it.
	// It is what lets a reader put a group of sibling tokens back together: an
	// event-based gateway's armed branches are all forks of the gateway's own token, so
	// the replay can draw their race once, on the gateway, the way the live overlay
	// does (ADR-0110, ADR-0249).
	ParentTokenID      uint64 `json:"parentTokenId,omitempty"`
	ElementID          string `json:"elementId"`
	ElementInstanceKey uint64 `json:"elementInstanceKey"`
	State              string `json:"state"`
}

type timelineFrame struct {
	Position uint64          `json:"position"`
	At       int64           `json:"at"`
	Tokens   []timelineToken `json:"tokens"`
}

// instanceTimelineResp is one process instance's step-by-step replay: its
// definition, lifecycle state, and the ordered elements a token walked through
// (ADR-0046). It powers the single-process replay transport, the analogue of the
// collaboration message-flow timeline.
type instanceTimelineResp struct {
	InstanceKey   uint64          `json:"instanceKey"`
	ProcessDefKey uint64          `json:"processDefKey"`
	ProcessID     string          `json:"processId"`
	Version       int32           `json:"version"`
	VersionTag    string          `json:"versionTag,omitempty"`
	State         string          `json:"state"`
	Steps         []timelineStep  `json:"steps"`
	Frames        []timelineFrame `json:"frames"`
	// Migrated says this instance has been rebound to another version at least once
	// (ADR-0162), so its earlier steps were recorded against a definition other than
	// the one named above — which is the definition the diagram shows. A reader that
	// ignores this still gets correct per-step element ids; one that honours it can say
	// why a step names an element the diagram does not contain.
	Migrated bool `json:"migrated,omitempty"`
	// PredecessorInstanceKey and SuccessorInstanceKey are the two ends of a fork
	// (ADR-0389). A replay that stops mid-diagram is not a
	// defect when the instance was forked away: the rest of the story is in the
	// instance named here, under the version that runs it.
	PredecessorInstanceKey uint64 `json:"predecessorInstanceKey,omitempty"`
	SuccessorInstanceKey   uint64 `json:"successorInstanceKey,omitempty"`
	// VariableAttribution says this instance's history records *which element* wrote each
	// variable (ADR-0219), so a step's `writes` is the
	// element's own production rather than a guess. It is false for an instance that ran
	// before attribution existed: there the log cannot say, and a reader that wants an
	// "out" list has only the old inference — what changed between the element's
	// activation and its completion, which on a fork also contains the sibling's writes.
	VariableAttribution bool `json:"variableAttribution,omitempty"`
}

type instanceResp struct {
	Key              uint64         `json:"key"`
	ProcessDefKey    uint64         `json:"processDefKey"`
	ProcessID        string         `json:"processId"`
	Version          int32          `json:"version"`
	VersionTag       string         `json:"versionTag,omitempty"`
	ElementInstances int            `json:"elementInstances"`
	State            string         `json:"state"`
	CreatedAt        int64          `json:"createdAt,omitempty"`
	CompletedAt      int64          `json:"completedAt,omitempty"`
	CorrelationKey   string         `json:"correlationKey,omitempty"`
	Variables        []variableView `json:"variables"`
	// Archived marks a row the exported event log answered for rather than this
	// server's own store: the instance was hard-deleted by history retention
	// (ADR-0115) and exists only in the archive. It cannot be opened, cancelled or
	// migrated, and what it reports is what the log recorded, not what is true now.
	Archived bool `json:"archived,omitempty"`
	// PredecessorInstanceKey and SuccessorInstanceKey are the two ends of a fork
	// (ADR-0389): the instance this one continues, and the
	// one continuing it. A terminated row carrying a successor ended because its work
	// moved to another version, not because somebody cancelled it — which is the one
	// thing the lifecycle state cannot say on its own, since both are "terminated".
	PredecessorInstanceKey uint64 `json:"predecessorInstanceKey,omitempty"`
	SuccessorInstanceKey   uint64 `json:"successorInstanceKey,omitempty"`
	// Incidents is how many of this instance's tokens are parked, counted through the
	// instance's own element index — exact, and bounded by the tokens that instance
	// holds rather than by anything the rest of the engine is doing.
	//
	// A pointer because *absent* and *zero* are different claims and the console acts
	// on the difference. A row that carries it says "this instance is parked behind n
	// incidents", zero included; a row without it says nothing either way. Only the
	// search fills it: its result set is capped at 200, so the per-row walk is paid on
	// a bounded set, and the search is where a reader concludes an instance is healthy
	// from the word "active" beside it (ADR-0365).
	Incidents *int `json:"incidents,omitempty"`
}

type statsResp struct {
	ActiveProcessInstances int `json:"activeProcessInstances"`
	ActiveElementInstances int `json:"activeElementInstances"`
	// UnresolvedIncidents is how many tokens are parked behind an incident right now
	// (ADR-0061). The shell polls it for the Operations nav badge, so "something is
	// stuck" reaches an operator who is not looking at a diagram (ADR-0151).
	UnresolvedIncidents int `json:"unresolvedIncidents"`
}

// createInstanceResp answers a start with the definition it started and the engine's
// live counts, and not with the instance key: that key is minted inside the batch on the
// single writer and frozen into the activation event, and nothing carries it back out
// (invariants I3/I6). A caller that needs the identity of what it just started therefore
// reconstructs it from the instance listing around the call — which is a guess when two
// callers start the same definition at once. Closing that is
// ADR-0335.
type createInstanceResp struct {
	DefinitionKey uint64 `json:"definitionKey"`
	// InstanceKey is the instance this start created. Absent where the start
	// created none — a call answered before anything was minted.
	InstanceKey uint64    `json:"instanceKey,omitempty"`
	Stats       statsResp `json:"stats"`
	// Wizard is where the first sitting the instance entered stands, when the start
	// led into a wizard (ADR-0449): the starter is carried to its first screen.
	Wizard *wizardResp `json:"wizard,omitempty"`
}

type cancelInstanceResp struct {
	InstanceKey uint64    `json:"instanceKey"`
	State       string    `json:"state"`
	Stats       statsResp `json:"stats"`
}

type cancelInstancesResp struct {
	DefinitionKey uint64    `json:"definitionKey"`
	Canceled      int       `json:"canceled"`
	Remaining     bool      `json:"remaining"` // the per-call cap was hit; call again to continue
	Stats         statsResp `json:"stats"`
}

type failJobReq struct {
	Retries int32  `json:"retries"`
	Message string `json:"message"`
	// Worker names the worker reporting the failure. With LeaseToken it is the
	// protocol path (ADR-0007): the report is accepted only from the holder of the
	// job's current lease, so a stale worker cannot burn a retry — or raise an
	// incident — on work another worker is now doing. Omitting both leaves the
	// operator path, which is unfenced by design.
	Worker     string `json:"worker"`
	LeaseToken uint64 `json:"leaseToken"`
	// RetryBackoff is the delay in milliseconds a worker asks to wait before its failed job
	// may be retried (ADR-0111). 0 (or absent) retries immediately, the pre-0111 behavior.
	RetryBackoff int64 `json:"retryBackoff"`
	// Rejected says the target answered and refused the request as wrong — an HTTP 400,
	// say — rather than failing to answer. The job fails exactly as without it; the
	// circuit breaker hears that the target answers instead of a failure against it
	// (ADR-0340, amended 2026-11-11). Absent, as from any worker older than the field,
	// the failure counts against the target as it always did.
	Rejected bool `json:"rejected"`
}

type resolveIncidentReq struct {
	Retries int32 `json:"retries"`
}

// incidentView is one unresolved incident as the operator surfaces read it. Besides
// the resolve key (ElementInstanceKey) it carries the diagram context the Operations
// live view and the single-instance replay need to draw the incident *on the element
// it stalls* and link it back: the definition it belongs to and the BPMN id of the
// stuck element. Both are resolved on read from the instance and its compiled
// process — the durable IncidentValue keeps holding only the compiled element index
// (I6: nothing here is written back into an event) — ADR-0151.
type incidentView struct {
	ElementInstanceKey uint64 `json:"elementInstanceKey"`
	ProcessInstanceKey uint64 `json:"processInstanceKey"`
	ProcessDefKey      uint64 `json:"processDefKey,omitempty"`
	ProcessID          string `json:"processId,omitempty"`
	JobKey             uint64 `json:"jobKey"`
	// ElementID is the BPMN diagram id of the stuck element (the id every other view
	// calls `elementId`), empty when the instance outlived its deployment.
	// ElementIndex is the compiled-graph index the incident actually stores.
	ElementID    string `json:"elementId,omitempty"`
	ElementIndex int32  `json:"elementIndex"`
	// Type is what parked: "job" (a service-task job whose retries ran out) or
	// "timer" (a job-less timer whose FEEL schedule stopped resolving, ADR-0064/0111).
	Type     string `json:"type"`
	RaisedAt int64  `json:"raisedAt"`
	Message  string `json:"message"`
	// Worker / ConnectorKind / ConnectorID are the server-registered worker the
	// stuck task refers to, so the fix is one click from the incident rather than a
	// name read out of a message (ADR-0160). Empty when the task names no worker,
	// and ConnectorID alone is empty when nothing is configured under that name.
	Connector     string `json:"connector,omitempty"`
	ConnectorKind string `json:"connectorKind,omitempty"`
	ConnectorID   string `json:"connectorId,omitempty"`
	// RepairForm is the form the modeler bound to this task for repairing a parked
	// instance of it (ADR-0169) — the fields worth looking at when this task goes wrong,
	// instead of the whole variable set as raw JSON. Empty when the task names none, in
	// which case the raw editor is the only way, exactly as before. It is a better
	// editor over the audited operator override (ADR-0098), never a second write path.
	RepairForm string `json:"repairForm,omitempty"`
}

// handleInfo reports product/version metadata for the UI shell.
type logsResp struct {
	Lines []string `json:"lines"`
}

// handleLogs returns the recent process-log tail so an operator can diagnose from
// the web UI without shell access. Logs can carry operational detail, so when auth
// is enforced it is admin-only; with auth off (open single-user mode) it is open
// like the rest of the API. Reports an empty list when no buffer was wired.
func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	lines := []string{}
	if s.logs != nil {
		lines = s.logs.Lines()
	}
	httpapi.JSON(w, http.StatusOK, logsResp{Lines: lines})
}

func (s *Server) handleInfo(w http.ResponseWriter, _ *http.Request) {
	b := buildInfo()
	httpapi.JSON(w, http.StatusOK, infoResp{
		Product:                 "Atlas",
		Version:                 Version,
		Docs:                    s.docsEnabled,
		Catalogue:               !s.catalogueOff,
		Knowledge:               s.knowledgeOn,
		MCPShop:                 !s.catalogueOff && !s.mcpShopOff,
		FullReplayMaxIterations: s.fullReplayMaxIterations(),
		Revision:                b.Revision,
		BuildTime:               b.Time,
		Modified:                b.Modified,
		Go:                      b.Go,
	})
}

type validateFeelReq struct {
	Expression string `json:"expression"`
}

type validateFeelResp struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// handleValidateFeel compiles a FEEL expression with the same engine deployment
// uses, so the Modeler can flag syntax/type errors as they're typed instead of
// only at deploy time. Unknown identifiers are allowed (they're process
// variables, discovered via CompileAuto) — but an unknown *function* is not, and
// neither is a built-in called with an argument count its signature cannot take
// (ADR-0388): the engine compiles either into a constant null and says nothing,
// which is the one answer a route named "validate" must not give. Certifying the
// expression to somebody who asked exactly the right question is worse than never
// having been asked (ADR-0392).
//
// It is a pure compile: no state is read or written, so it runs off the
// single-writer loop (no s.do) and never touches the processor hot path — a
// read-only edit-time check, consistent with "compile, don't interpret"
// (ADR-0008).
func (s *Server) handleValidateFeel(w http.ResponseWriter, r *http.Request) {
	var req validateFeelReq
	if err := json.NewDecoder(io.LimitReader(r.Body, s.budgets().Request)).Decode(&req); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	// A blank expression is a no-op success: an empty field simply carries no
	// condition/script, which the editor treats as unset rather than an error.
	if strings.TrimSpace(req.Expression) == "" {
		httpapi.JSON(w, http.StatusOK, validateFeelResp{OK: true})
		return
	}
	if _, err := expr.CompileAuto(req.Expression); err != nil {
		httpapi.JSON(w, http.StatusOK, validateFeelResp{OK: false, Error: err.Error()})
		return
	}
	if err := expr.CheckCallsError(req.Expression); err != nil {
		httpapi.JSON(w, http.StatusOK, validateFeelResp{OK: false, Error: err.Error()})
		return
	}
	httpapi.JSON(w, http.StatusOK, validateFeelResp{OK: true})
}

type evalFeelReq struct {
	Expression string         `json:"expression"`
	Variables  map[string]any `json:"variables"`
}

type evalFeelResp struct {
	OK     bool   `json:"ok"`
	Result string `json:"result"`
	Kind   string `json:"kind"`
	Error  string `json:"error,omitempty"`
}

// handleEvaluateFeel compiles and evaluates a FEEL expression against sample
// variables, so the Modeler's "Test expression" can show what an expression
// produces before deploying. A FEEL type error (number + string, division by
// zero, …) evaluates to null rather than erroring — reported faithfully as a
// null result. Like validation, it's a pure compile+eval over a caller-supplied
// scope: no engine state is read or written, so it runs off the single-writer
// loop and never touches the processor hot path (ADR-0008).
func (s *Server) handleEvaluateFeel(w http.ResponseWriter, r *http.Request) {
	dec := json.NewDecoder(io.LimitReader(r.Body, s.budgets().Request))
	dec.UseNumber() // keep numbers exact (json.Number) for FEEL's decimals
	var req evalFeelReq
	if err := dec.Decode(&req); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	if strings.TrimSpace(req.Expression) == "" {
		httpapi.JSON(w, http.StatusOK, evalFeelResp{OK: false, Error: "empty expression"})
		return
	}
	compiled, err := expr.CompileAuto(req.Expression)
	if err != nil {
		httpapi.JSON(w, http.StatusOK, evalFeelResp{OK: false, Error: err.Error()})
		return
	}
	bindings, err := feelBindings(req.Variables)
	if err != nil {
		httpapi.JSON(w, http.StatusOK, evalFeelResp{OK: false, Error: err.Error()})
		return
	}
	v, err := compiled.Eval(bindings)
	if err != nil {
		httpapi.JSON(w, http.StatusOK, evalFeelResp{OK: false, Error: err.Error()})
		return
	}
	kind, b, text := expr.Classify(v)
	result := text
	switch kind {
	case expr.KindBool:
		result = strconv.FormatBool(b)
	case expr.KindNull:
		result = "null"
	}
	httpapi.JSON(w, http.StatusOK, evalFeelResp{OK: true, Result: result, Kind: kind.Label()})
}

type renderTemplateReq struct {
	Template  string         `json:"template"`
	Variables map[string]any `json:"variables"`
	HTML      bool           `json:"html"`
}

type renderTemplateResp struct {
	OK       bool              `json:"ok"`
	Result   string            `json:"result"`
	Problems []feelers.Problem `json:"problems"`
	Error    string            `json:"error,omitempty"`
	// Line and Column place a template that does not compile; 0 when it compiled or
	// the fault has no place (a '=' value's FEEL).
	Line   int `json:"line,omitempty"`
	Column int `json:"column,omitempty"`
}

// handleRenderTemplate renders a mail text against sample variables, so the Modeler's
// template editor can show what a mail will say before anything is deployed
// (ADR-0487). It reads a value as a mail task with templating on
// does: a leading '=' makes it one FEEL expression, otherwise its {{ }} placeholders
// and sections are the template language, compiled by the same rules a deploy
// applies. With html set, what a placeholder inserts is escaped, as the HTML body's
// is. Like the FEEL evaluate route it is a pure compile and render over a
// caller-supplied scope: no state is read or written, so it runs off the
// single-writer loop.
func (s *Server) handleRenderTemplate(w http.ResponseWriter, r *http.Request) {
	dec := json.NewDecoder(io.LimitReader(r.Body, s.budgets().Request))
	dec.UseNumber()
	var req renderTemplateReq
	if err := dec.Decode(&req); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	bindings, err := feelBindings(req.Variables)
	if err != nil {
		httpapi.JSON(w, http.StatusOK, renderTemplateResp{OK: false, Error: err.Error(), Problems: []feelers.Problem{}})
		return
	}
	if trimmed := strings.TrimSpace(req.Template); strings.HasPrefix(trimmed, "=") {
		compiled, err := gatedFEEL(strings.TrimSpace(trimmed[1:]))
		if err != nil {
			httpapi.JSON(w, http.StatusOK, renderTemplateResp{OK: false, Error: err.Error(), Problems: []feelers.Problem{}})
			return
		}
		v, err := compiled.Eval(bindings)
		if err != nil {
			httpapi.JSON(w, http.StatusOK, renderTemplateResp{OK: false, Error: err.Error(), Problems: []feelers.Problem{}})
			return
		}
		_, _, text := expr.Classify(v)
		httpapi.JSON(w, http.StatusOK, renderTemplateResp{OK: true, Result: text, Problems: []feelers.Problem{}})
		return
	}
	tpl, err := feelers.Compile(req.Template, gatedFEEL)
	if err != nil {
		resp := renderTemplateResp{OK: false, Error: err.Error(), Problems: []feelers.Problem{}}
		var fe *feelers.Error
		if errors.As(err, &fe) {
			resp.Line, resp.Column = fe.Line, fe.Column
		}
		httpapi.JSON(w, http.StatusOK, resp)
		return
	}
	var escape func(string) string
	if req.HTML {
		escape = html.EscapeString
	}
	out, problems := tpl.Render(feelers.Vars(bindings), escape)
	if problems == nil {
		problems = []feelers.Problem{}
	}
	httpapi.JSON(w, http.StatusOK, renderTemplateResp{OK: true, Result: out, Problems: problems})
}

// gatedFEEL compiles one of a template's FEEL blocks as a deploy does: refusing a call
// this build can only ever answer with null (ADR-0388) before compiling it, so a
// preview never passes what the deploy would then refuse.
func gatedFEEL(src string) (*expr.Compiled, error) {
	if err := expr.CheckCallsError(src); err != nil {
		return nil, err
	}
	return expr.CompileAuto(src)
}

// feelBindings converts the JSON sample variables into FEEL values. Numbers keep
// their exact text (json.Number) so decimals aren't mangled by float rounding.
// Objects and arrays bind as FEEL contexts and lists — the same contract as start
// variables (ADR-0037).
func feelBindings(in map[string]any) (map[string]expr.Value, error) {
	out := make(map[string]expr.Value, len(in))
	for name, raw := range in {
		switch x := raw.(type) {
		case nil:
			out[name] = expr.Null
		case bool:
			out[name] = expr.Bool(x)
		case string:
			out[name] = expr.String(x)
		case json.Number:
			out[name] = expr.FromStored(expr.KindNumber, false, x.String())
		case map[string]any, []any:
			out[name] = expr.FromJSON(x)
		default:
			return nil, fmt.Errorf("variable %q: unsupported value type %T", name, raw)
		}
	}
	return out, nil
}

// handleDeploy parses a BPMN XML body, compiles and deploys every executable
// process it contains — one for a plain model, several for a collaboration (one
// per pool) — and returns the assigned key/id/version for each. Each pool's
// process becomes its own runnable definition; the message flows between pools
// are the diagram's counterpart of the message events that link them at runtime
// (ADR-0023).
func (s *Server) handleDeploy(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	if len(body) == 0 {
		httpapi.Error(w, http.StatusBadRequest, "empty request body: expected BPMN XML")
		return
	}
	resp, refused := s.deployBody(r, body)
	if refused != nil {
		httpapi.JSON(w, refused.status, refused.body)
		return
	}
	httpapi.JSON(w, http.StatusOK, resp)
}

// deployRefusal is why a deploy did not happen: the status and body the deploy
// route answers with, and the same in one sentence for a caller that reports it
// inside an answer of its own, as a catalogue import does.
type deployRefusal struct {
	status int
	body   any
	reason string
}

// refusedWith is the refusal whose body is the API's ordinary error envelope.
func refusedWith(status int, msg string) *deployRefusal {
	return &deployRefusal{status: status, body: map[string]string{"error": msg}, reason: msg}
}

// deployBody is everything POST /api/v1/deployments does with a model once it has
// read it, as the caller of r: the DMN models it needs, the application it files
// under, who may listen to and claim what, and the deploy itself. It is the one
// door a BPMN model is deployed through on a person's behalf, so a catalogue
// import that carries processes takes it too rather than a second, laxer copy
// (ADR-0451). It must not be called on the run loop.
func (s *Server) deployBody(r *http.Request, body []byte) (deployResp, *deployRefusal) {
	// Resolve the DMN model this diagram's business rule tasks need and bundle it,
	// so a decision authored in Atlas deploys together with its process instead of
	// model-less (which would create DMN jobs that can never evaluate and then fail
	// every future deploy). The reference records are read on the loop; resolving and
	// compiling the models — I/O + CPU — runs off it, like the project deploy.
	var (
		refs    []dmnRef
		loadErr error
		// The decisions already deployed in their own right: a latest-bound task
		// naming one needs no model bundled with this process, because the deploy
		// pins it to that deployment's key
		// (ADR-0327). Registry
		// state, so it is read on the loop beside the references.
		deployedDecisionIDs map[string]bool
	)
	s.do(func() {
		refs, loadErr = s.dmnrefs.LoadAll()
		deployedDecisionIDs = s.dmnRegistry.LatestDecisionIDs()
	})
	if loadErr != nil {
		return deployResp{}, refusedWith(http.StatusInternalServerError, "list dmn references: "+loadErr.Error())
	}
	dmnXMLs, refuse, dmnErr := s.dmnForDeployBody(r.Context(), body, refs, deployedDecisionIDs)
	if dmnErr != nil {
		return deployResp{}, refusedWith(http.StatusInternalServerError, "resolve dmn model: "+dmnErr.Error())
	}
	if refuse != "" {
		return deployResp{}, refusedWith(http.StatusConflict, refuse)
	}

	// Resolve the project this deploy files under, so the Modeler home groups the
	// deployed definition into the same folder as its draft (ADR-0034). An explicit
	// ?projectId= (the editor sends its current project) wins and, when non-empty,
	// must name an existing project; without the param we inherit the matching draft's
	// project so an API/MCP deploy of a project draft still lands in its folder. A
	// deploy with neither is Ungrouped.
	projectID := r.URL.Query().Get("projectId")
	hasProjectParam := r.URL.Query().Has("projectId")
	pid, _ := processIdentity(body)

	// Inherit the matching draft's project when the caller named none. A project
	// that has since been deleted degrades to Ungrouped (ADR-0034) rather than
	// failing the deploy over a stale record the caller does not own.
	if !hasProjectParam {
		var (
			d       draft
			ok      bool
			readErr error
		)
		s.do(func() { d, ok, readErr = s.drafts.Get(pid) })
		if readErr != nil {
			return deployResp{}, refusedWith(http.StatusInternalServerError, "read draft: "+readErr.Error())
		}
		if ok && d.ProjectID != "" {
			var exists bool
			s.do(func() { _, exists, readErr = s.projects.Get(d.ProjectID) })
			if readErr != nil {
				return deployResp{}, refusedWith(http.StatusInternalServerError, "read project: "+readErr.Error())
			}
			if exists {
				projectID = d.ProjectID
			}
		}
	}
	// Without a draft to inherit from, a new version files where the process's
	// earlier versions are: redeploying a definition through the API must not need
	// to be told an application its history already names
	// (ADR-0544).
	if !hasProjectParam && projectID == "" {
		var readErr error
		s.do(func() { projectID, readErr = s.deployedApplicationOf(pid) })
		if readErr != nil {
			return deployResp{}, refusedWith(http.StatusInternalServerError, "read project: "+readErr.Error())
		}
	}
	if code, msg := s.unfiledRefusal(projectID, "a deployed process"); code != 0 {
		return deployResp{}, refusedWith(code, msg)
	}
	// Filing a definition into a project is a write on that project, so it needs
	// editor there — the check the project deploy path has always made, and the
	// axis a role-per-route table cannot express (ADR-0071,
	// ADR-0278). Without it the global modeler role was enough
	// to publish a runnable definition into any private project whose id the caller
	// knew, by naming it or by matching the process id of a draft filed in it.
	//
	// It runs before the message claim and before deployModel, so a refused deploy
	// leaves behind neither a sidecar file nor a registry entry. It also has to stay
	// outside the deploy's own do(): authorization reads the project store through a
	// do() of its own, and Loop.Do is a rendezvous, so dispatching onto the loop from
	// the loop would deadlock.
	// The id of a system process is atlas's alone (ADR-0122): a model that reuses it
	// outside the system project would be started in its place, with its rights.
	if msg := s.reservedProcessRefusal(body, projectID); msg != "" {
		return deployResp{}, refusedWith(http.StatusForbidden, msg)
	}
	if projectID != "" {
		if code, msg := s.authorizeTargetProject(r, projectID, ScopeRoleEditor); code != 0 {
			return deployResp{}, refusedWith(code, msg)
		}
	}
	// Who may listen to the personal data atlas emits (ADR-0435 §6), before anything
	// is persisted. It reads only the bytes and the caller, so it runs here rather
	// than on the loop.
	if found := s.personalListenersBlocking(r, body); len(found) > 0 {
		auditPersonalListenerRefusal(r, found)
		return deployResp{}, &deployRefusal{status: http.StatusForbidden, body: personalListenerBody(r, found),
			reason: personalListenerReason(r, found)}
	}
	var (
		resp       deployResp
		compErr    error
		persistErr error
		claimed    string
		refused    *mailboxRefusal
		e          error
	)
	s.do(func() {
		// Who may use a mailbox, checked before anything is persisted
		// (ADR-0438): a definition that reads somebody else's mailbox
		// must not exist even briefly.
		if refused, e = s.mailboxUseBlockingModel(r, body); e != nil {
			persistErr = e
			return
		} else if refused != nil {
			return
		}
		// The claim on a message name, checked before anything is persisted (ADR-0205):
		// a definition that would be delivered somebody else's inbound events must not
		// exist even briefly.
		if claimed, e = s.claimBlockingModel(r, body); e != nil {
			persistErr = e
			return
		} else if claimed != "" {
			return
		}
		var deployed []deployedProcess
		deployed, compErr, persistErr = s.deployModel(body, dmnXMLs, time.Now().Unix(), projectID, principalID(r))
		if compErr != nil || persistErr != nil {
			return
		}
		resp = deployResp{
			Key:         deployed[0].Key,
			ProcessID:   deployed[0].ProcessID,
			Version:     deployed[0].Version,
			Deployments: deployed,
		}
		// Still on the run loop, where the worker store and the registries may be
		// read (I3), and with every pool of a collaboration already registered.
		resp.Warnings = append(resp.Warnings, s.deployWarningsOnLoop(deployed, projectID)...)
	})
	switch {
	case compErr != nil:
		// A compile failure is a client error: the submitted model is invalid.
		return deployResp{}, refusedWith(http.StatusBadRequest, compErr.Error())
	case persistErr != nil:
		return deployResp{}, refusedWith(http.StatusInternalServerError, "persist deployment: "+persistErr.Error())
	case refused != nil:
		return deployResp{}, &deployRefusal{status: http.StatusForbidden, body: mailboxRefusalBody(refused),
			reason: mailboxRefusalReason(refused)}
	case claimed != "":
		detail := "An inbound worker you cannot reach publishes under this " +
			"message name. Rename the message in your model, or ask whoever owns that worker to share it."
		return deployResp{}, &deployRefusal{status: http.StatusConflict, body: claimBody(claimed, detail),
			reason: "the message name " + claimed + " is claimed elsewhere: " + detail}
	}
	// Off the run loop on purpose: this reads nothing but the bytes the caller
	// sent, and work that does not need the engine's single writer does not
	// belong on it (I3). Once for the model rather than once per deployed pool —
	// a namespace prefix is bound at the document root, so every pool of a
	// collaboration shares the one declaration and the one mistake.
	resp.Warnings = append(resp.Warnings, foreignAtlasNamespaceWarnings(body)...)
	resp.Warnings = append(resp.Warnings, searchableDeclarationWarnings(body)...)
	return resp, nil
}

// deployModel compiles and registers every executable process in one BPMN model
// — one for a plain model, several for a collaboration (one per pool) — persisting
// each before registering it (durable before visible, I2 / ADR-0019). It returns
// the deployed processes, or a compile error (a client error: the model is
// invalid) or a persist error (a server error), the two failure modes the deploy
// handlers distinguish. It MUST be called on the run-loop goroutine (inside do),
// since it mutates the deployment registry and the processor.
//
// A mid-model persist failure leaves earlier processes deployed (no rollback
// yet) — an honest limitation until deployment is a first-class WAL event.
//
// dmnXML is the resolved DMN model this model's business rule tasks evaluate
// against (nil when there are none). It is snapshotted into each process's
// deployment record and registered in the DMN registry under the process key, so
// the tasks run now and re-register on restart (ADR-0014/ADR-0034). The caller is
// responsible for having validated it; a compile failure here is a server error.
//
// projectID files every process the model deploys under a project, so the Modeler
// home can group deployed definitions the way it groups design-time artifacts
// (ADR-0034). Empty for a deploy made outside a project.
//
// deployedBy is the account doing it (ADR-0205). An ungrouped definition has no
// other identity, and the claim on a message name needs one to ask "is this
// yours"; empty — a system deploy, or authentication off — reads as ownerless,
// which is open.
func (s *Server) deployModel(body []byte, dmnXMLs [][]byte, deployedAt int64, projectID, deployedBy string) (deployed []deployedProcess, compErr, persistErr error) {
	// Set while registering: whether any process in this model binds to a directory,
	// which is what a supervised AD worker may need a fresh credential for.
	var refreshWorkers bool
	deployables, err := compiler.ParseAll(s.nextKey, 1, bytes.NewReader(body))
	if err != nil {
		return nil, err, nil
	}
	// Every path into the registry comes through here, so the id of a system process
	// is refused here too, on the compiled id, whatever the caller checked before
	// (systemprocessguard.go).
	if projectID != systemProjectID {
		for i := range deployables {
			if id := deployables[i].Process.ProcessId(); s.systemPIDs[id] {
				return nil, errors.New(reservedProcessMessage(id)), nil
			}
		}
	}
	// A personal declaration is a promise that the values can be destroyed, and the
	// thing that gets destroyed is a key in the vault. With no vault there is no key,
	// so the values would be stored in the clear while the model said otherwise — the
	// deploy is refused rather than accepted into that state (ADR-0314).
	if s.vault == nil {
		for i := range deployables {
			if cp := deployables[i].Process; cp.HasPersonalVariables() {
				return nil, fmt.Errorf("process %q declares personal variables (atlas:personal), which are enciphered under a key in the vault, and this server runs with the vault disabled: the values would be stored in the clear and nothing could be erased. Enable the vault or drop the declaration (ADR-0314)", cp.BpmnProcessId), nil
			}
		}
	}
	// Resolve every fixed decision version the model names before anything is
	// written, so a version that is not deployed refuses the whole model instead of
	// leaving the processes before it deployed
	// (ADR-0423).
	versionPins := make([]map[compiler.DecisionVersionRef]uint64, len(deployables))
	for i := range deployables {
		pins, err := s.resolveVersionPins(deployables[i].Process)
		if err != nil {
			return nil, err, nil
		}
		versionPins[i] = pins
	}
	// Spend the keys ParseAll just handed out, durably, before any record claims one
	// (ADR-0339). ParseAll assigned
	// s.nextKey+i, so this reserves exactly that span and leaves the counter past it.
	if _, err := s.reserveKeys(len(deployables)); err != nil {
		return nil, nil, err
	}
	dmnStrings := make([]string, len(dmnXMLs))
	for i, x := range dmnXMLs {
		dmnStrings[i] = string(x)
	}
	deployed = make([]deployedProcess, 0, len(deployables))
	for i := range deployables {
		cp := deployables[i].Process
		pid := cp.Intern(cp.BpmnProcessId)
		version := s.versions[pid] + 1
		cp.Version = version
		key := cp.Key // ParseAll assigned s.nextKey+i in document order
		// A pool's name labels its process; fall back to the process's own name.
		name := deployables[i].PoolName
		if name == "" {
			name = deployables[i].ProcessName
		}

		// Latest is settled when the job is worked, and the evaluation records the
		// deployment that answered; a fixed version was resolved above
		// (ADR-0423).
		cp.ResolveLatestAtRuntime(versionPins[i])

		// Translate the process's model-authored job types into the engine-wide index
		// space before it can create any job, so the type a job carries means the same
		// thing in every definition (ADR-0007/0157). Resolution is idempotent, so a
		// redeploy of the same model lands on the same indices.
		//
		// It comes before the record is written and before the version is counted,
		// because interning a new type is itself a durable write that can fail. Done
		// after the save, a failure answered the deploy with an error while leaving its
		// record on disk — so the definition the caller was told had failed came back
		// on the next restart — and with its version already spent, so a retry deployed
		// as the next one.
		if err := cp.ResolveJobTypes(s.jobTypes.Intern); err != nil {
			return deployed, nil, err
		}

		if err := s.deploys.Save(persistedDeployment{
			Key:              key,
			ProcessID:        pid,
			Name:             name,
			Version:          version,
			DeployedAt:       deployedAt,
			ProjectID:        projectID,
			DeployedBy:       deployedBy,
			XML:              string(body),
			DMNXMLs:          dmnStrings,
			BindingPolicy:    bindingRuntime,
			DecisionBindings: persistedVersionPins(versionPins[i]),
		}); err != nil {
			return deployed, nil, err
		}

		s.versions[pid] = version
		s.proc.Deploy(cp)
		// Arm this fresh version's timer start events and supersede any the prior
		// version left running, so the process starts on its schedule (ADR-0051).
		// Only fresh deploys arm; loadDeployments (recovery) restores armed timers
		// from the log instead. Skip it for a first-version process with no timer
		// start events — the common case — so no timer scan runs; a re-version may
		// need to supersede a prior version's schedule even if it has none itself.
		if version > 1 || len(cp.TimerStartEvents()) > 0 {
			s.proc.ArmStartTimers(cp.Key)
		}
		// Bring the latches of its conditional start events in line with the
		// environment as it is, without starting anything, and clear those of start
		// events the prior version had and this one has not
		// (ADR-0582). Fresh deploys only, as
		// for timers.
		if version > 1 || cp.HasConditionalStarts() {
			s.proc.ArmConditionalStarts(cp.Key)
		}
		// Register the process's decisions so its business rule tasks can evaluate.
		// A process may bundle several models (its tasks span models); register each.
		for _, dmnXML := range dmnXMLs {
			if err := s.dmnRegistry.Deploy(key, dmnXML); err != nil {
				return deployed, nil, fmt.Errorf("register dmn model for %s: %w", pid, err)
			}
		}
		// The Starmap's collection no longer describes this server. Deploying is the
		// change a person makes and then immediately goes looking for, so it is the
		// one that does not wait out the TTL (see forgetLandscape).
		s.forgetLandscape()
		s.proc.SetDefinitionApplication(key, projectID) // ADR-0453
		s.deployments[key] = &deployment{
			Key:        key,
			ProcessID:  pid,
			Name:       name,
			Version:    version,
			DeployedAt: deployedAt,
			ProjectID:  projectID,
			DeployedBy: deployedBy,
			xml:        body,
			cp:         cp,
		}
		s.order = append(s.order, key)
		// The counter is already past this key: reserveKeys above moved it, durably,
		// before any of these records existed.
		// A model that names a secret reference — a directory's bind password, a REST,
		// SOAP or SCIM task's auth secret, an LDAP secret — may name one this server's
		// supervised worker is not holding yet: each is handed exactly the references
		// the deployed models make (deployedSecretRefEnvLocked).
		refreshWorkers = refreshWorkers || namesWorkerSecrets(cp) || len(mailExportStores(cp)) > 0
		deployed = append(deployed, deployedProcess{Key: key, ProcessID: pid, Name: name, Version: version})
	}
	// Run the arm commands queued above (ADR-0051) so a timer start event's durable
	// timer is created and fsynced as part of the deploy, before it is acknowledged.
	// A no-op for a model with no timer start events. Applying commands is all this
	// needs — a deploy starts no instance, so it unblocks no in-process handler and
	// nothing has to leave the loop.
	if err := s.proc.RunUntilIdle(); err != nil {
		return deployed, nil, err
	}
	// Let a supervised worker pick up a secret it is not holding yet — an AD bind
	// password, a REST, SOAP or SCIM auth secret, an LDAP secret — and a supervised
	// mail worker an S3 Worker a new export-attachment writes into. Off the loop,
	// because rendering a child's environment needs the loop this deploy is running
	// on; and only when a new model actually names such a reference, so the common
	// deploy queues nothing. The refresh restarts a child only when its
	// environment really changed, so a redeploy that names the same reference — or
	// one whose reference resolves to nothing — costs no restart.
	if refreshWorkers && s.supervisor != nil {
		go s.refreshSupervisedWorkers()
	}
	return deployed, nil, nil
}

// handleListProcesses lists deployed definitions in registration order.
func (s *Server) handleListProcesses(w http.ResponseWriter, r *http.Request) {
	list := []processResp{}
	s.do(func() {
		// The application names are a convenience on a list every view reads, so an
		// application store that cannot be read costs the names, not the list. The
		// failure is not lost by being swallowed here: every application route reads
		// the same store and answers it with a 500.
		projs, _ := s.projectsByID()
		principal := httpapi.PrincipalFrom(r.Context())
		for _, key := range s.order {
			d := s.deployments[key]
			appName := ""
			if p, ok := projs[d.ProjectID]; ok && scopeRank(p.effectiveRole(principal, s.authEnabled)) > 0 {
				appName = p.Name
			}
			list = append(list, processResp{
				Key:              d.Key,
				ProcessID:        d.ProcessID,
				Name:             d.Name,
				Version:          d.Version,
				DeployedAt:       d.DeployedAt,
				ProjectID:        d.ProjectID,
				ApplicationName:  appName,
				CollaborationKey: s.collaborationKeyOf(d),
				StartFormID:      d.cp.StartFormId(),
				StartVariables:   startVariablesOf(d.cp),
				Constants:        constantsOf(d.cp),
				Executable:       d.cp.IsExecutable(),
				VersionTag:       d.cp.VersionTag(),
				Active:           !d.inactive,
				DiagramUpdatedAt: d.diagramUpdatedAt,
				DiagramUpdatedBy: d.diagramUpdatedBy,
				DeployedBy:       d.DeployedBy,
				FrozenDecisions:  s.frozenDecisionsOf(d),
			})
		}
	})
	// The people are named after the writer's turn, for the reason handleListDrafts
	// gives.
	name := s.principalNamer()
	for i := range list {
		list[i].DeployedByName = name(list[i].DeployedBy)
		list[i].DiagramUpdatedByName = name(list[i].DiagramUpdatedBy)
	}
	httpapi.JSON(w, http.StatusOK, list)
}

// handleProcessXML returns a deployed definition's BPMN XML for the browser to
// render. If the model carries no diagram layout, a generated left-to-right
// layout is injected so it still renders (ensureDiagramLayout).
func (s *Server) handleProcessXML(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid definition key")
		return
	}
	var raw []byte
	p := httpapi.PrincipalFrom(r.Context())
	s.do(func() {
		if d, ok := s.deployments[key]; ok && definitionReadable(p, d) {
			raw = d.xml
		}
	})
	if raw == nil {
		httpapi.Error(w, http.StatusNotFound, "no deployment with that key")
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write(layout.Ensure(raw))
}

// handleUpdateProcessDiagram replaces a deployed definition's diagram without
// deploying anything (ADR-0251).
//
// A BPMN model's diagram interchange is presentation, not behaviour: the compiler
// never reads it, and a CompiledProcess holds no coordinate. So a label that turns
// out to sit under a runtime badge, a task in the wrong row, an edge routed
// through a name — all of that is a picture problem, and answering it with a
// redeploy mints a version that differs from its predecessor in nothing the engine
// can see, leaves every running instance rendering the old picture until somebody
// migrates it, and buries the versions that *are* real changes among the ones that
// are not.
//
// This takes the submitted document's diagram and nothing else. The stored model's
// bytes outside its <BPMNDiagram> come back untouched (layout.Transplant), so the
// deployment keeps its key, its version, its CompiledProcess and its instances: no
// recompile, no re-arm, no migration. A submitted document whose model differs is
// refused with 409 rather than partially applied — the operator has edited more
// than the picture, and saying so is the only honest answer.
//
// A collaboration deploys one document as several definitions (ADR-0023), so the
// adjustment lands on all of them: the pools of one drawing must not disagree about
// where they are. They are found the way poolSiblings finds them — an identical
// body — narrowed to the deploy that produced this one, so an older version that
// happens to carry the same bytes keeps the picture it was deployed with.
func (s *Server) handleUpdateProcessDiagram(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid definition key")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	if len(body) == 0 {
		httpapi.Error(w, http.StatusBadRequest, "empty request body: expected BPMN XML")
		return
	}

	// Read the stored document on the loop, transplant off it: parsing two models is
	// pure CPU on a body that may be megabytes, and the loop is the one goroutine
	// every command in flight is queued behind (I3).
	var stored []byte
	s.do(func() {
		if d, ok := s.deployments[key]; ok {
			stored = d.xml
		}
	})
	if stored == nil {
		httpapi.Error(w, http.StatusNotFound, "no deployment with that key")
		return
	}
	merged, err := layout.Transplant(stored, body)
	switch {
	case errors.Is(err, layout.ErrDifferentModel):
		// The detail the transplant worked out rides along: a caller who believes they
		// changed nothing needs to be pointed at the element, not left to diff two
		// documents by eye.
		httpapi.Error(w, http.StatusConflict,
			"this diagram's model differs from the deployed one — only the layout can be saved to a deployment; deploy it as a new version to change the process itself. "+
				strings.TrimPrefix(err.Error(), layout.ErrDifferentModel.Error()+" "))
		return
	case errors.Is(err, layout.ErrNoDiagram):
		httpapi.Error(w, http.StatusBadRequest,
			"the submitted model carries no diagram to save")
		return
	case err != nil:
		httpapi.Error(w, http.StatusBadRequest, "read the submitted model: "+err.Error())
		return
	}

	var (
		found      bool
		raced      bool
		processID  string
		updated    = []uint64{}
		loadErr    error
		persistErr error
	)
	at, by := time.Now().Unix(), principalID(r)
	s.do(func() {
		d, ok := s.deployments[key]
		if !ok {
			return
		}
		found, processID = true, d.ProcessID
		// The transplant was computed against the document read a moment ago. If
		// another writer has replaced it since, applying this would silently discard
		// their change; the caller re-reads and re-saves instead.
		if !bytes.Equal(d.xml, stored) {
			raced = true
			return
		}
		for _, k := range s.order {
			sib := s.deployments[k]
			// Identical body and the same deploy: the definitions this one drawing was
			// deployed as. DeployedAt is stamped once per deploy call, so it separates
			// two deploys of the same bytes — different versions, each keeping the
			// picture it went out with.
			if sib.DeployedAt != d.DeployedAt || !bytes.Equal(sib.xml, stored) {
				continue
			}
			// Durable before visible (I2), per record: the display copy is swapped only
			// after its own record is on disk, so a persist that fails halfway leaves
			// the store and the registry agreeing on what happened.
			rec, ok, err := s.deploys.load(sib.Key)
			if err != nil {
				loadErr = err
				return
			}
			if !ok {
				// The registry and the sidecar have diverged (should not happen). Skip a
				// sibling rather than write a record this server invented; if it is the
				// definition that was addressed, there is nothing to save onto and the
				// answer is the same one a missing key gets.
				if sib.Key == key {
					found = false
					return
				}
				continue
			}
			rec.XML = string(merged)
			rec.DiagramUpdatedAt, rec.DiagramUpdatedBy = at, by
			if err := s.deploys.Save(rec); err != nil {
				persistErr = err
				return
			}
			sib.xml = merged
			sib.diagramUpdatedAt, sib.diagramUpdatedBy = at, by
			updated = append(updated, sib.Key)
		}
	})
	switch {
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no deployment with that key")
	case raced:
		httpapi.Error(w, http.StatusConflict,
			"this deployment's diagram changed while you were editing it — reopen it and save again")
	case loadErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read deployment: "+loadErr.Error())
	case persistErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "persist deployment: "+persistErr.Error())
	default:
		audit(r, logging.DeploymentDiagramUpdated,
			"a deployed definition's diagram was adjusted; the process itself is unchanged",
			slog.Uint64("deploymentKey", key),
			slog.String("processId", processID),
			slog.Int("definitionsUpdated", len(updated)))
		httpapi.JSON(w, http.StatusOK, map[string]any{
			"key": key, "updated": updated, "diagramUpdatedAt": at,
		})
	}
}

// handleLayout regenerates a posted model's diagram layout: it discards whatever
// diagram interchange the BPMN carries and returns the model with a freshly
// generated left-to-right layout, backing the Modeler's "Auto-layout" button. Like
// validate it is a pure transform — no key minted, no definition registered, no
// state touched — so it runs off the run-loop goroutine. A model whose layout can't
// be regenerated (unparseable, or nodeless) comes back unchanged; only a missing or
// unreadable body is a 4xx, matching the deploy and validate endpoints.
func (s *Server) handleLayout(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	if len(body) == 0 {
		httpapi.Error(w, http.StatusBadRequest, "empty request body: expected BPMN XML")
		return
	}
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write(layout.Regenerate(body))
}

// handleDeleteProcess removes a deployed definition (one version). It refuses if
// the definition still has running instances, since a live instance resolves its
// definition by key on every batch. With force=true it cancels them instead and
// overrides the order and catalogue guards (forceDeleteProcess).
func (s *Server) handleDeleteProcess(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid definition key")
		return
	}
	force, err := boolQuery(r.URL.Query().Get("force"), "force")
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if force {
		s.forceDeleteProcess(w, r, key)
		return
	}
	var (
		found      bool
		protected  bool
		running    int
		scanErr    error
		persistErr error
		needed     string
		released   []string
		processID  string
		lastOne    bool
	)
	// Whether an order still needs this process is a scan of the order store, so it
	// is asked off the run loop, before the delete's own turn (ADR-0427). Only the
	// last deployed version of a process id is guarded: an order starts the newest.
	s.do(func() {
		if d, ok := s.deployments[key]; ok {
			processID = d.ProcessID
			lastOne = s.onlyVersionOnLoop(key, processID)
		}
	})
	if lastOne {
		if needed, scanErr = s.processStillNeeded(processID); scanErr != nil {
			httpapi.Error(w, http.StatusInternalServerError, "check orders: "+scanErr.Error())
			return
		}
	}
	s.do(func() {
		d, ok := s.deployments[key]
		if !ok {
			return
		}
		found = true
		// A bootstrap-deployed platform process is platform-managed (ADR-0122):
		// refuse deletion for every caller. A copy of its id filed elsewhere is not one
		// and may go (systemprocessguard.go).
		if s.isSystemDeployment(d) {
			protected = true
			return
		}
		if needed != "" {
			return
		}
		// Re-asked here, in the turn that deletes: a version deployed meanwhile makes
		// this one no longer the last, and a release published meanwhile binds.
		if s.onlyVersionOnLoop(key, d.ProcessID) {
			if released, scanErr = s.releaseBindsOnLoop(d.ProcessID); scanErr != nil || len(released) > 0 {
				return
			}
		}
		// The per-definition live count is maintained on the write path (ADR-0083),
		// so the refusal check is a single counter read. It used to walk every
		// active instance in the engine to count one definition's.
		running, scanErr = s.store.DefInstanceCount(key)
		if scanErr != nil || running > 0 {
			return
		}
		persistErr = s.undeployOnLoop(key)
	})
	switch {
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no deployment with that key")
	case protected:
		httpapi.Error(w, http.StatusForbidden, "protected system process cannot be deleted")
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "check instances: "+scanErr.Error())
	case needed != "":
		httpapi.Error(w, http.StatusConflict, needed+forceHint)
	case len(released) > 0:
		httpapi.Error(w, http.StatusConflict, fmt.Sprintf("cannot delete: the current catalogue "+
			"release binds %s for %s; an order placed now would freeze it (ADR-0427)",
			processID, strings.Join(released, ", "))+forceHint)
	case running > 0:
		httpapi.Error(w, http.StatusConflict, fmt.Sprintf("cannot delete: %d running instance(s); cancel them first", running)+forceHint)
	case persistErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "remove deployment: "+persistErr.Error())
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleSetProcessActive activates or deactivates a deployed definition (ADR-0119).
// A deactivated definition stays deployed and keeps its running instances, but no
// longer auto-starts new ones when its timer, message, or signal start events fire —
// the operator has paused it (e.g. a timer-driven process). Reactivating restores
// automatic starts. The flag persists in the deployment sidecar and is re-applied on
// restart. Body: {"active": bool}.
func (s *Server) handleSetProcessActive(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid definition key")
		return
	}
	var body struct {
		Active bool `json:"active"`
	}
	if err := json.NewDecoder(httpapi.LimitBody(w, r, s.budgets().Request)).Decode(&body); err != nil {
		if httpapi.BodyTooLarge(w, err) {
			return
		}
		httpapi.Error(w, http.StatusBadRequest, "invalid body: expected {\"active\": bool}")
		return
	}
	var (
		found      bool
		loadErr    error
		persistErr error
	)
	s.do(func() {
		d, ok := s.deployments[key]
		if !ok {
			return
		}
		found = true
		// No-op fast path: an unchanged flag rewrites nothing (idempotent PUT).
		if d.inactive == !body.Active {
			return
		}
		// Read the full record so the rewrite preserves the XML and DMN models the
		// in-memory deployment does not hold, then flip the flag. Durable before visible
		// (I2, ADR-0019): persist first, then apply to the engine and the display copy.
		rec, ok, err := s.deploys.load(key)
		if err != nil {
			loadErr = err
			return
		}
		if !ok {
			// The registry and the sidecar have diverged (should not happen); treat it as
			// not found rather than silently applying an unpersisted change.
			found = false
			return
		}
		rec.Inactive = !body.Active
		if err := s.deploys.Save(rec); err != nil {
			persistErr = err
			return
		}
		s.proc.SetProcessActive(key, body.Active)
		d.inactive = !body.Active
	})
	switch {
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no deployment with that key")
	case loadErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read deployment: "+loadErr.Error())
	case persistErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "persist deployment: "+persistErr.Error())
	default:
		httpapi.JSON(w, http.StatusOK, map[string]any{"key": key, "active": body.Active})
	}
}

// handleProcessRuntime returns, for one definition, how many instances are live
// and how many tokens (element instances) currently sit on each BPMN element —
// the data the browser overlays onto the diagram. An optional ?instance=<key>
// filter narrows the result to a single process instance, so the live view can
// isolate one instance on the diagram instead of aggregating all of them.
func (s *Server) handleProcessRuntime(w http.ResponseWriter, r *http.Request) {
	s.serveProcessRuntime(w, r, func(resp runtimeResp) any { return resp })
}

// serveProcessRuntime reads the overlay a request asks for and answers what answer
// makes of it: the whole overlay, or its counts (handleProcessRuntimeCounts). One
// reading behind both is what keeps the counts the overlay's own.
func (s *Server) serveProcessRuntime(w http.ResponseWriter, r *http.Request, answer func(runtimeResp) any) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid definition key")
		return
	}
	// instanceFilter == 0 means "all instances"; instance keys are never 0.
	var instanceFilter uint64
	if q := r.URL.Query().Get("instance"); q != "" {
		instanceFilter, err = strconv.ParseUint(q, 10, 64)
		if err != nil {
			httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
			return
		}
	}
	var (
		found   bool
		scanErr error
		// cp is carried out of the loop turn so the exact incident counts can be
		// mapped back onto BPMN ids off it. A CompiledProcess is immutable once
		// deployed (I5), which is what makes that safe — readOffLoop hands the same
		// pointer to its own callers for the same reason.
		cp   *compiler.CompiledProcess
		resp = runtimeResp{Elements: []runtimeElement{}, Incidents: []runtimeIncident{}, Flows: []runtimeFlow{}}
	)
	s.do(func() {
		d, ok := s.deployments[key]
		if !ok {
			return
		}
		found = true
		cp = d.cp

		byElement := map[string]*runtimeElement{}
		var order []string
		// get returns the accumulator for an element index, creating it (and
		// recording its position) on first sight. Both the live-token scan and the
		// visit-history scan funnel through it, so an element carries its live and
		// historical counts on one entry.
		get := func(elementId int32) *runtimeElement {
			bid := d.cp.ElementBpmnId(elementId)
			if bid == "" {
				return nil
			}
			e := byElement[bid]
			if e == nil {
				e = &runtimeElement{ElementID: bid, Type: d.cp.Node(elementId).Type.String()}
				byElement[bid] = e
				order = append(order, bid)
			}
			return e
		}

		// One resolver for the whole overlay, so the worker store is read once for
		// the page rather than once per parked token (ADR-0160).
		connectorFor := s.incidentConnectorLookup()
		// addIncident records one parked element instance of the *isolated instance*
		// on the overlay: a count on the element (so the diagram can mark the shape)
		// and, while the page has room, the detail behind it (so the panel can say why
		// and offer the resolve).
		//
		// Counting and paging are separate, and that separation is the correction: this
		// used to stop counting when the page filled, which made a single instance
		// holding more than a hundred parked tokens report exactly a hundred — on the
		// one branch whose counts nothing else corrects
		// (ADR-0366).
		addIncident := func(elKey uint64, v *model.IncidentValue) {
			e := get(v.ElementId)
			if e == nil {
				return
			}
			e.Incidents++
			resp.IncidentTotal++
			if len(resp.Incidents) >= maxRuntimeIncidents {
				resp.IncidentsTruncated = true
				return
			}
			inc := runtimeIncident{
				ElementInstanceKey: elKey,
				ProcessInstanceKey: v.ProcessInstanceKey,
				JobKey:             v.JobKey,
				ElementID:          e.ElementID,
				RaisedAt:           v.RaisedAt,
				Message:            v.Message,
			}
			inc.Connector, inc.ConnectorKind, inc.ConnectorID = connectorFor(d.cp, v.ElementId)
			inc.RepairForm = d.cp.RepairForm(v.ElementId)
			resp.Incidents = append(resp.Incidents, inc)
		}

		// The definition's finished-instance total, on both branches: the live view
		// reads it to label its paged instance list, and that label must not change
		// meaning when the operator isolates a single instance on the diagram. It is
		// one counter read (ADR-0083), not a scan.
		if resp.Finished, scanErr = s.store.DefCompletedCount(key); scanErr != nil {
			return
		}

		// scan runs one store read, keeping the first error so the reads after it
		// become no-ops rather than masking it — the same short-circuit the nested
		// form had, flat enough to append a counter to.
		scan := func(fn func() error) {
			if scanErr == nil {
				scanErr = fn()
			}
		}

		if instanceFilter == 0 {
			// Aggregate over the whole definition: read the maintained per-element
			// and per-definition counters (ADR-0080). This is O(elements), never a
			// scan over every instance, so the view stays responsive — and the run
			// loop unblocked — at hundreds of thousands of instances.
			scan(func() error {
				return s.store.ElementLiveTokens(key, func(elementId int32, count int64) error {
					if count == 0 {
						return nil
					}
					if e := get(elementId); e != nil {
						e.Tokens += int(count)
						resp.Tokens += int(count)
					}
					return nil
				})
			})
			scan(func() error {
				return s.store.ElementVisitTotals(key, func(elementId int32, count int64) error {
					if e := get(elementId); e != nil {
						e.Visits += int(count)
					}
					return nil
				})
			})
			scan(func() error {
				return s.store.ElementTerminationTotals(key, func(elementId int32, count int64) error {
					if e := get(elementId); e != nil {
						e.Terminated += int(count)
					}
					return nil
				})
			})
			scan(func() error {
				return s.store.FlowTakenTotals(key, func(flowId int32, count int64) error {
					if id := d.cp.FlowBpmnId(flowId); id != "" && count > 0 {
						resp.Flows = append(resp.Flows, runtimeFlow{FlowID: id, Visits: int(count)})
					}
					return nil
				})
			})
			scan(func() error {
				n, err := s.store.DefInstanceCount(key)
				resp.Instances = n
				return err
			})
			// No incident scan here. Collecting them on the loop is what bounded them,
			// and bounding them by a walk of the *whole* family in key order is what let
			// another definition's flood spend this one's budget
			// (ADR-0366). They arrive
			// from the off-loop reading once this turn is over.
		} else {
			// Isolating one instance on the diagram (a deliberate single-instance
			// action, not the default view). The elByProc index lists exactly this
			// instance's element instances, so the overlay costs the tokens *it*
			// holds rather than every token in the engine — the follow-up ADR-0080
			// left open. The definition check stays: an instance key from another
			// definition must draw nothing on this diagram.
			//
			// Its counts are exact by construction: the walk enumerates this instance's
			// own element instances, so it sees every token it holds and every incident
			// hanging off one. Nothing bounds it but the instance itself.
			resp.IncidentCountsExact = true
			scan(func() error {
				return s.store.ElementInstancesOfProcess(instanceFilter, func(elKey uint64) error {
					v, ok, err := s.store.GetElementInstance(elKey)
					if err != nil || !ok {
						return err
					}
					if v.ProcessDefKey != key {
						return nil
					}
					if e := get(v.ElementId); e != nil {
						e.Tokens++
						resp.Tokens++
					}
					// One point lookup per token this instance holds: an element instance is
					// where an incident hangs (ADR-0061), so the walk that draws the tokens
					// also finds every reason one of them is not moving.
					//
					// The lookup is paid past the detail cap too, and deliberately: it is
					// bounded by the tokens of *one* instance, and stopping at a hundred
					// used to stop the counting with it — the one branch whose counts
					// nothing else corrects (ADR-0366).
					inc, err := s.store.GetIncident(elKey)
					if err != nil {
						return err
					}
					if inc != nil {
						addIncident(elKey, inc)
					}
					return nil
				})
			})
			scan(func() error {
				return s.store.ElementVisitHistory(key, instanceFilter, func(elementId int32, count int64) error {
					if e := get(elementId); e != nil {
						e.Visits += int(count)
					}
					return nil
				})
			})
			scan(func() error {
				return s.store.ElementTerminationHistory(key, instanceFilter, func(elementId int32, count int64) error {
					if e := get(elementId); e != nil {
						e.Terminated += int(count)
					}
					return nil
				})
			})
			scan(func() error {
				// Filtered to one instance: ask for that instance, do not walk
				// the family looking for it (ADR-0080's rule, applied to the one
				// scan its own view had left).
				pi, ok, err := s.store.ActiveProcessInstance(instanceFilter)
				if err != nil {
					return err
				}
				if ok && pi.ProcessDefKey == key {
					resp.Instances++
				}
				return nil
			})
		}
		if scanErr != nil {
			return
		}
		for _, bid := range order {
			resp.Elements = append(resp.Elements, *byElement[bid])
		}
	})
	// The aggregate branch's incidents — its counts and its detail page both — come
	// from the off-loop reading. The single-instance branch needs neither: its walk is
	// bounded by one instance's own tokens, so it counts every one of them and finds
	// every incident hanging off them.
	//
	// After the loop turn, not inside it: the reading takes its snapshot through the
	// loop itself (ADR-0266), and dispatching onto the loop from a closure the loop is
	// running would deadlock.
	if found && scanErr == nil && instanceFilter == 0 {
		applyIncidentOverlay(s, key, cp, &resp)
	}
	// One isolated instance's arrows are folded from its trail, on a snapshot after the
	// loop turn rather than inside it: the trail grows with every round an instance loops,
	// and the overlay is polled every 1.5 seconds (ADR-0496).
	if found && scanErr == nil && instanceFilter != 0 {
		scanErr = s.readOffLoop(func(rv *state.ReadView, _ defIndex) error {
			flows, err := instanceFlowVisits(rv, instanceFilter, key, cp)
			resp.Flows = flows
			return err
		})
	}
	switch {
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no deployment with that key")
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read runtime: "+scanErr.Error())
	default:
		httpapi.JSON(w, http.StatusOK, answer(resp))
	}
}

// applyIncidentOverlay puts one definition's parked tokens onto the aggregate overlay:
// the exact total, the exact count on each element, and a bounded page of the details
// behind them (ADR-0366).
//
// A definition with nothing parked gets zeroes, and that is a statement rather than an
// absence: the reading is a whole snapshot of the incident family, so "not in it" means
// "none". It is the case this exists for — a healthy definition must be able to say it
// is healthy, and under the bounded scan it could not be told apart from an unreached
// one.
//
// A reading that could not be taken leaves the response saying so through
// IncidentCountsExact and carrying no incidents, rather than a zero it has not earned.
func applyIncidentOverlay(s *Server, key uint64, cp *compiler.CompiledProcess, resp *runtimeResp) {
	parked, ok := s.incidentOverlay(key)
	if !ok || cp == nil {
		return
	}
	resp.IncidentCountsExact = true
	resp.IncidentTotal = parked.total
	resp.Incidents = append(resp.Incidents, parked.details...)
	resp.IncidentsTruncated = parked.detailsTruncated
	at := make(map[string]int, len(resp.Elements))
	for i := range resp.Elements {
		at[resp.Elements[i].ElementID] = i
	}
	// An element holding a parked token that the live-token counters did not report
	// would otherwise be counted in the total and drawn nowhere. It should not happen —
	// an incident hangs on an active element instance — but a diagram that silently
	// drops one is the failure this whole change is about, so it is added rather than
	// discarded. Collected first and appended after, because appending while the index
	// above is in use would invalidate it.
	var unplaced []runtimeElement
	for elementID, n := range parked.byElement {
		bid := cp.ElementBpmnId(elementID)
		if bid == "" {
			continue
		}
		if i, ok := at[bid]; ok {
			resp.Elements[i].Incidents = n
			continue
		}
		unplaced = append(unplaced, runtimeElement{
			ElementID: bid, Type: cp.Node(elementID).Type.String(), Incidents: n,
		})
	}
	// Map iteration is unordered; the overlay is polled, so an order that reshuffles
	// between two identical readings is a diff where there is no change.
	sort.Slice(unplaced, func(i, j int) bool { return unplaced[i].ElementID < unplaced[j].ElementID })
	resp.Elements = append(resp.Elements, unplaced...)
}

// handleCollaborationRuntime returns the runtime of a whole collaboration for the
// replay view: its pools, the live-token/visited overlay merged across every pool
// onto the shared diagram, and the message flows that crossed between them in the
// order they occurred (the replay timeline, ADR-0038). The path key may be any
// pool of the collaboration; the sibling pools are discovered from the shared XML.
func (s *Server) handleCollaborationRuntime(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid definition key")
		return
	}
	var (
		found   bool
		scanErr error
		resp    = collabRuntimeResp{Pools: []collabPool{}, Elements: []runtimeElement{}, MessageFlows: []collabFlow{}}
	)
	// Flows are collected across pools then sorted into one timeline; ts leads,
	// with the log position as a stable tiebreaker for same-nanosecond flows.
	type tsFlow struct {
		ts  int64
		pos uint64
		f   collabFlow
	}
	var flows []tsFlow
	s.do(func() {
		d, ok := s.deployments[key]
		if !ok {
			return
		}
		found = true
		pools := s.poolSiblings(d)

		// scan runs one store scan, keeping the first error so later scans on a
		// broken store become no-ops instead of masking it.
		scan := func(fn func() error) {
			if scanErr == nil {
				scanErr = fn()
			}
		}
		byElement := map[string]*runtimeElement{}
		var order []string
		for _, pd := range pools {
			pd := pd
			resp.Pools = append(resp.Pools, collabPool{Key: pd.Key, ProcessID: pd.ProcessID, Name: pd.Name, Version: pd.Version})
			// Resolve this pool's element indices against its own compiled process;
			// the shared diagram's ids are globally unique, so pools merge cleanly.
			get := func(elementId int32) *runtimeElement {
				bid := pd.cp.ElementBpmnId(elementId)
				if bid == "" {
					return nil
				}
				e := byElement[bid]
				if e == nil {
					e = &runtimeElement{ElementID: bid, Type: pd.cp.Node(elementId).Type.String()}
					byElement[bid] = e
					order = append(order, bid)
				}
				return e
			}
			scan(func() error {
				// Per-element live tokens for this pool come from the maintained
				// counters (ADR-0080), like the single-process runtime view above.
				// Walking every element instance in the engine — once per pool — was
				// O(tokens × pools) on the run loop for a number already counted.
				return s.store.ElementLiveTokens(pd.Key, func(elementId int32, count int64) error {
					if count == 0 {
						return nil
					}
					if e := get(elementId); e != nil {
						e.Tokens += int(count)
						resp.Tokens += int(count)
					}
					return nil
				})
			})
			scan(func() error {
				return s.store.ElementVisitHistory(pd.Key, 0, func(elementId int32, count int64) error {
					if e := get(elementId); e != nil {
						e.Visits += int(count)
					}
					return nil
				})
			})
			scan(func() error {
				// The cancelled half of the same history, from the same per-instance
				// family, so a pool's merged counts stay consistent with each other
				// (ADR-0249).
				return s.store.ElementTerminationHistory(pd.Key, 0, func(elementId int32, count int64) error {
					if e := get(elementId); e != nil {
						e.Terminated += int(count)
					}
					return nil
				})
			})
			scan(func() error {
				// The pool's live instance count is a maintained counter (ADR-0083),
				// so a collaboration with N pools costs N point reads rather than N
				// walks of the whole instance family.
				n, err := s.store.DefInstanceCount(pd.Key)
				if err != nil {
					return err
				}
				resp.Instances += n
				return nil
			})
			scan(func() error {
				return s.store.MessageFlowHistory(pd.Key, func(ts int64, pos uint64, v *model.MessageFlowValue) error {
					flows = append(flows, tsFlow{ts: ts, pos: pos, f: collabFlow{
						At:                ts,
						MessageName:       v.MessageName,
						CorrelationKey:    v.CorrelationKey,
						ReceiverElementID: pd.cp.ElementBpmnId(v.ReceiverElementId),
						SenderInstance:    v.SenderProcessInstanceKey,
						ReceiverInstance:  v.ReceiverProcessInstanceKey,
					}})
					return nil
				})
			})
		}
		if scanErr != nil {
			return
		}
		for _, bid := range order {
			resp.Elements = append(resp.Elements, *byElement[bid])
		}
	})
	switch {
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no deployment with that key")
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read collaboration runtime: "+scanErr.Error())
	default:
		sort.Slice(flows, func(i, j int) bool {
			if flows[i].ts != flows[j].ts {
				return flows[i].ts < flows[j].ts
			}
			return flows[i].pos < flows[j].pos
		})
		for _, tf := range flows {
			resp.MessageFlows = append(resp.MessageFlows, tf.f)
		}
		httpapi.JSON(w, http.StatusOK, resp)
	}
}

// handleInstanceTimeline returns one process instance's step-by-step replay: the
// ordered elements a token activated over the instance's life, each with its
// diagram id, type, and event timestamp (ADR-0046). The instance is resolved
// whether it is still running or already finished, and its element indices are
// mapped to diagram ids via its definition's compiled process. This is the
// single-process analogue of the collaboration message-flow timeline: the browser
// steps the token through the elements in order.
func (s *Server) handleInstanceTimeline(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	var (
		foundInstance bool
		foundDef      bool
		scanErr       error
		resp          = instanceTimelineResp{InstanceKey: key, Steps: []timelineStep{}, Frames: []timelineFrame{}}
	)

	// The reverse call-activity link map (a child instance records the call activity
	// that started it, ADR-0076) is the one part of a replay whose cost grows with the
	// *whole* instance population rather than with this instance: there is no index
	// from parent to child, so finding this instance's children means walking both
	// instance families. That walk is built here, off the run loop, before the fold
	// below takes the loop — otherwise opening one replay stops the engine for as long
	// as the walk takes, which at a large population is exactly the stall ADR-0080
	// removed from the runtime views.
	//
	// Deciding whether the map is needed at all costs two per-instance reads repeated
	// from the fold (the instance and its migration history). That is cheap, and it
	// buys skipping the walk entirely for a definition that calls no other process.
	var childByParent map[uint64]uint64
	linkErr := s.readOffLoop(func(rv *state.ReadView, defs defIndex) error {
		pi, ok, err := rv.ProcessInstance(key)
		if err != nil || !ok {
			return err
		}
		var migrations []migrationBoundary
		if err := rv.OperatorActionHistory(key, func(_ int64, pos uint64, v *model.OperatorActionValue) error {
			if v.Kind == model.OperatorActionMigrate {
				migrations = append(migrations, migrationBoundary{pos: pos, from: v.FromProcessDefKey})
			}
			return nil
		}); err != nil {
			return err
		}
		ver := newVersionAt(migrations, pi.ProcessDefKey, func(defKey uint64) *compiler.CompiledProcess {
			return defs[defKey].cp
		})
		if !ver.anyHasCallActivities() {
			return nil
		}
		childByParent = map[uint64]uint64{}
		link := func(childKey uint64, v *model.ProcessInstanceValue) error {
			if v.ParentElementInstanceKey != 0 {
				childByParent[v.ParentElementInstanceKey] = childKey
			}
			return nil
		}
		if err := rv.ActiveProcessInstances(link); err != nil {
			return err
		}
		return rv.CompletedProcessInstances(link)
	})
	switch {
	case errors.Is(linkErr, errLoopClosing):
		httpapi.Error(w, http.StatusServiceUnavailable, linkErr.Error())
		return
	case linkErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read instance timeline: "+linkErr.Error())
		return
	}

	s.do(func() {
		pi, ok, err := s.store.ProcessInstance(key)
		if err != nil {
			scanErr = err
			return
		}
		if !ok {
			return
		}
		foundInstance = true
		resp.ProcessDefKey = pi.ProcessDefKey
		resp.State = pi.State.String()

		d, ok := s.deployments[pi.ProcessDefKey]
		if !ok {
			// The instance outlived its deployment (definition deleted); its element
			// indices can no longer be mapped to a diagram.
			return
		}
		foundDef = true
		resp.ProcessID = d.ProcessID
		resp.Version = d.Version
		if d.cp != nil {
			resp.VersionTag = d.cp.VersionTag()
		}

		// Collect the element steps and the variable changes, each with its log
		// position, then fold the variables into the steps below.
		type stepRow struct {
			at        int64
			pos       uint64
			elementID int32
		}
		type varChange struct {
			pos      uint64
			endPos   uint64 // last position the change's scope is live (^0 for the root scope)
			producer uint64 // element instance that wrote it; 0 = none recorded
			view     variableView
			// elem is set on one element of a list being set — a multi-instance round's
			// result joining its body's collection (ADR-0296) — rather than a whole
			// value: the fold applies it to the list as it stands
			// (ADR-0549).
			elem *model.VariableValue
		}
		var (
			stepRows []stepRow
			changes  []varChange
		)
		type replayRow struct {
			at  int64
			pos uint64
			v   state.ElementReplayValue
		}
		var replayRows []replayRow
		// Which iteration each inner step ran in. Only the steps inside a multi-instance
		// iteration have an entry, so for an instance without one this reads nothing.
		iterationOwner := map[uint64]uint64{}
		scanErr = s.store.IterationOwners(key, func(elementKey, iterationKey uint64) error {
			iterationOwner[elementKey] = iterationKey
			return nil
		})
		if scanErr == nil {
			scanErr = s.store.ElementStepHistory(key, func(ts int64, pos uint64, elementId int32) error {
				stepRows = append(stepRows, stepRow{at: ts, pos: pos, elementID: elementId})
				return nil
			})
		}
		if scanErr == nil {
			scanErr = s.store.ElementReplayHistory(key, func(ts int64, pos uint64, v state.ElementReplayValue) error {
				replayRows = append(replayRows, replayRow{ts, pos, v})
				return nil
			})
		}
		// Operator interventions (ADR-0159): who forced a step by hand, and why. Keyed by
		// the element instance the action was applied to, so it attaches to that element's
		// step below — the element id is resolved from the step, never read off the log
		// (invariant I5 keeps ids interned, so the record carries only keys).
		// The same scan yields the migrations (ADR-0162). A migration is instance-wide,
		// so its record carries no element instance and never lands in manualByElement;
		// what it carries is the definition the instance left and the position it left
		// it at, which is what every element index below has to be read through.
		manualByElement := map[uint64]manualActionView{}
		var migrations []migrationBoundary
		var migrationRows []migrationRow
		var forkRows []forkRow
		if scanErr == nil {
			scanErr = s.store.OperatorActionHistory(key, func(ts int64, pos uint64, v *model.OperatorActionValue) error {
				if v.Kind == model.OperatorActionMigrate {
					migrations = append(migrations, migrationBoundary{pos: pos, from: v.FromProcessDefKey})
					migrationRows = append(migrationRows, migrationRow{
						pos: pos, at: ts, from: v.FromProcessDefKey, actor: v.Actor, reason: v.Reason,
					})
					return nil
				}
				// A fork is instance-wide like a migration, and deliberately *not* a
				// version boundary: the predecessor ran only its own version, and the
				// successor only the new one, so neither instance's element indices are
				// ever read through two graphs (ADR-0389).
				if v.Kind == model.OperatorActionForkedTo || v.Kind == model.OperatorActionForkedFrom {
					forkRows = append(forkRows, forkRow{pos: pos, at: ts, kind: v.Kind, actor: v.Actor, reason: v.Reason})
					return nil
				}
				if v.ElementInstanceKey != 0 {
					manualByElement[v.ElementInstanceKey] = manualActionView{
						Action: v.Kind.String(), Actor: v.Actor, Reason: v.Reason, At: ts,
						ErrorCode: v.ErrorCode,
					}
				}
				return nil
			})
		}
		// Every element index below is resolved through the definition in force at its
		// own log position rather than through the one the instance is on now. For an
		// instance that never migrated the two are the same and this costs one map
		// lookup per row; for one that did, it is the difference between naming the
		// element that ran and naming whichever element now holds that index.
		ver := newVersionAt(migrations, pi.ProcessDefKey, func(defKey uint64) *compiler.CompiledProcess {
			if dd, ok := s.deployments[defKey]; ok {
				return dd.cp
			}
			return nil
		})
		resp.Migrated = ver.migrated()
		resp.PredecessorInstanceKey, resp.SuccessorInstanceKey = pi.PredecessorInstanceKey, pi.SuccessorInstanceKey
		// childByParent was built off the loop above; nil means this instance's
		// definitions call no other process, so no step can carry a drill-in link.
		// Variable snapshots are scope-aware: the process-instance (root) scope plus
		// each embedded subprocess scope of this instance, so a subprocess's local
		// variables (its input mappings) are visible in the replay, labeled by their
		// subprocess. A local-scope drop is not snapshotted (ADR-0068), so a local is
		// bounded to its subprocess's lifetime — shown only for steps at or before the
		// subprocess completes (ADR-0074). endPos ^0 = never expires (the root scope).
		const noEnd = ^uint64(0)
		type scopeSpan struct {
			scopeKey uint64
			label    string
			kind     string // what the scope is: see variableView.ScopeKind
			endPos   uint64
		}
		// A loop body is a scope too. Its rounds do not each get their own copy of the
		// work: a standard loop holds what the iterations write at the *body* scope, so
		// each round can read the previous one's result, and only promotes it when the
		// loop ends (ADR-0133); a multi-instance loop assembles its output collection
		// there the same way (ADR-0077). Folded like a subprocess scope, that work shows
		// up while the loop is running and against the round that did it — without this a
		// finished iteration truthfully reported that nothing had changed in the process
		// scope, which reads as "this round did nothing".
		//
		// The body is identified from the log rather than guessed: every iteration is
		// activated carrying its body's token as ParentTokenID, so the tokens named that
		// way *are* the bodies. A loop that never ran an iteration has no such scope, and
		// nothing to show in it either.
		loopBodyTokens := map[uint64]struct{}{}
		for _, rr := range replayRows {
			if rr.v.Action != 1 || rr.v.ParentTokenID == 0 || !ver.isLoop(rr.pos, rr.v.ElementID) {
				continue
			}
			loopBodyTokens[rr.v.ParentTokenID] = struct{}{}
		}
		subScopes := map[uint64]*scopeSpan{}
		var subScopeList []*scopeSpan
		for _, rr := range replayRows {
			_, isLoopBody := loopBodyTokens[rr.v.TokenID]
			isLoopBody = isLoopBody && ver.isLoop(rr.pos, rr.v.ElementID)
			if !isLoopBody && !ver.isType(rr.pos, rr.v.ElementID, compiler.TypeSubProcess) {
				continue
			}
			if rr.v.Action == 1 { // the scope opened
				kind := scopeKindSubprocess
				if isLoopBody {
					kind = scopeKindMultiInstanceBody
					if ver.isStandardLoop(rr.pos, rr.v.ElementID) {
						kind = scopeKindLoopBody
					}
				}
				sp := &scopeSpan{scopeKey: rr.v.ElementInstanceKey, label: ver.elementID(rr.pos, rr.v.ElementID), kind: kind, endPos: noEnd}
				subScopes[rr.v.ElementInstanceKey] = sp
				subScopeList = append(subScopeList, sp)
			} else if sp := subScopes[rr.v.ElementInstanceKey]; sp != nil { // it completed/terminated
				sp.endPos = rr.pos
			}
		}
		// External-override attribution (ADR-0098): an operator override emits a
		// variable event immediately followed by its audit event, so the audit's log
		// position is the variable change's position plus one. Map each override's actor
		// back onto the variable change's position, keyed by the global log position so
		// it matches whichever scope's snapshot fold carries that change. Overrides
		// keyed by the process instance cover every scope. An audit with no identity
		// (auth off) is skipped — there is no actor to surface.
		actorByPos := map[uint64]string{}
		if scanErr == nil {
			scanErr = s.store.VariableAuditHistory(key, func(_ int64, pos uint64, v *model.VariableAuditValue) error {
				if v.Actor != "" && pos > 0 {
					actorByPos[pos-1] = v.Actor
				}
				return nil
			})
		}
		if scanErr == nil {
			scanErr = s.store.VariableSnapshotHistory(key, func(_ int64, pos uint64, v *model.VariableValue) error {
				view := toVariableView(v)
				view.Actor = actorByPos[pos]
				view.Constant = constantKind(ver.cp(pos), v.Name)
				changes = append(changes, varChange{pos: pos, endPos: noEnd, producer: v.ProducerKey, view: view})
				return nil
			})
		}
		for _, sp := range subScopeList {
			if scanErr != nil {
				break
			}
			// A multi-instance body's collection fills one element per round, and only
			// the element is retained. Read first so the fold can show the list as each
			// round left it, and so the body's values can say whether its elements are on
			// record at all: an instance recorded before they were retained has none, and
			// its collection reads as seeded until the loop promotes it.
			recorded := false
			if sp.kind == scopeKindMultiInstanceBody {
				scanErr = s.store.VariableElementHistory(key, sp.scopeKey, func(_ int64, pos uint64, v *model.VariableValue) error {
					el := *v
					view := variableView{Name: v.Name, Scope: sp.label, ScopeKind: sp.kind}
					changes = append(changes, varChange{pos: pos, endPos: sp.endPos, producer: v.ProducerKey, view: view, elem: &el})
					recorded = true
					return nil
				})
				if scanErr != nil {
					break
				}
			}
			scanErr = s.store.VariableSnapshotHistory(sp.scopeKey, func(_ int64, pos uint64, v *model.VariableValue) error {
				view := toVariableView(v)
				view.Scope = sp.label
				view.ScopeKind = sp.kind
				view.ElementsRecorded = recorded
				view.Actor = actorByPos[pos]
				changes = append(changes, varChange{pos: pos, endPos: sp.endPos, producer: v.ProducerKey, view: view})
				return nil
			})
		}
		if scanErr != nil {
			return
		}
		// Both histories are keyed by log position; sort by it so the fold walks
		// them in true execution order regardless of clock monotonicity.
		sort.Slice(stepRows, func(i, j int) bool { return stepRows[i].pos < stepRows[j].pos })
		sort.Slice(changes, func(i, j int) bool { return changes[i].pos < changes[j].pos })
		sort.Slice(replayRows, func(i, j int) bool { return replayRows[i].pos < replayRows[j].pos })

		// Fold the causal lifecycle facts into stable multi-token frames. The
		// processor is sequential, so a token's completion on one element and the
		// activation it causes on the next land at different log positions. Emitting
		// a frame per row would show the token vanish between the two — a flicker,
		// and at a parallel join the merge would appear to lose an arrival. Instead a
		// non-leaf completion is *deferred*: the token stays visible on the completed
		// element until the activation it causes appears, at which point it moves.
		// The link is the graph, not a guessed token id: an activation arriving via
		// flow F is the successor of whatever completed on F's source node, so a join
		// (whose continuation leaves on one flow whose source is the gateway)
		// consumes every waiting arrival in a single transition. Only a leaf
		// completion (an end event, no outgoing flow) removes its token at once,
		// yielding the one legitimate empty frame that marks the instance done.
		//
		// A *termination* is never deferred. An element torn down by an interrupting
		// boundary event, a cancelled instance, or a terminate end event hands its
		// token to no one — its outgoing flow is never taken — so waiting for a
		// successor would leave a ghost token parked on it forever, outliving the
		// instance itself (ADR-0136).
		active := map[uint64]timelineToken{}
		torn := map[uint64]bool{}                 // element instances torn down rather than completed
		pending := map[uint64]pendingCompletion{} // completions awaiting their successor
		activations := map[uint64]state.ElementReplayValue{}
		endAt := map[uint64]int64{}   // element instance key → completion timestamp (Action==2)
		endPos := map[uint64]uint64{} // element instance key → completion log position (ADR-0159)
		// One round of a loop hands its token to no one either: an inner iteration never
		// takes the activity's outgoing flow — the body owns it and takes it once, when
		// the loop ends (ADR-0077/0133). Deferring a finished round would therefore leave
		// its token waiting for a successor that never comes, and a loop of N rounds would
		// pile up N ghost tokens on its own shape for the rest of the replay. A round is
		// recognised the same way the scope fold above finds the bodies: its token is
		// named by one.
		isLoopRound := func(v state.ElementReplayValue) bool {
			_, ok := loopBodyTokens[v.ParentTokenID]
			return ok
		}
		emitFrame := func(pos uint64, at int64) {
			tokens := make([]timelineToken, 0, len(active))
			for _, token := range active {
				tokens = append(tokens, token)
			}
			sort.Slice(tokens, func(i, j int) bool {
				if tokens[i].TokenID != tokens[j].TokenID {
					return tokens[i].TokenID < tokens[j].TokenID
				}
				return tokens[i].ElementInstanceKey < tokens[j].ElementInstanceKey
			})
			resp.Frames = append(resp.Frames, timelineFrame{Position: pos, At: at, Tokens: tokens})
		}
		for _, rr := range replayRows {
			v := rr.v
			switch {
			case v.Action == state.ReplayActivated:
				activations[rr.pos] = v
				// This activation is the successor of any deferred completion on its
				// incoming flow's source node: those tokens move into it now.
				if src, ok := ver.flowSource(rr.pos, v.SourceFlowID); ok {
					for eik, pc := range pending {
						if ver.sameElement(pc.pos, pc.v.ElementID, rr.pos, src) {
							delete(pending, eik)
							delete(active, eik)
						}
					}
				}
				stateName := "active"
				if n, ok := ver.node(rr.pos, v.ElementID); ok && n.Type == compiler.TypeParallelGateway && n.IncomingCount > 1 {
					stateName = "waiting"
				}
				active[v.ElementInstanceKey] = timelineToken{TokenID: v.TokenID, ParentTokenID: v.ParentTokenID, ElementID: ver.elementID(rr.pos, v.ElementID), ElementInstanceKey: v.ElementInstanceKey, State: stateName}
				emitFrame(rr.pos, rr.at)
			case v.Action == state.ReplayTerminated, ver.isLeaf(rr.pos, v.ElementID), isLoopRound(v),
				ver.isType(rr.pos, v.ElementID, compiler.TypeEventBasedGateway):
				if v.Action == state.ReplayTerminated {
					torn[v.ElementInstanceKey] = true
				}
				// Nothing will activate from here — a termination hands its token on to
				// no one, a leaf has no successor to move into, a finished loop round
				// leaves its activity's outgoing flow to the body, and an event-based
				// gateway armed its branches back on *activation* and takes no outgoing
				// flow of its own (ADR-0110) — so remove it at once.
				//
				// The gateway is the one element whose successors activate before it
				// completes, so deferring it waits for an arrival that has already been
				// and gone: its token would sit on the gateway for the rest of the
				// replay, and on a looping model that reads as a race still running one
				// round after it was decided.
				endAt[v.ElementInstanceKey] = rr.at
				endPos[v.ElementInstanceKey] = rr.pos
				delete(pending, v.ElementInstanceKey)
				delete(active, v.ElementInstanceKey)
				emitFrame(rr.pos, rr.at)
			default:
				// Defer: keep the token visible until its successor activates.
				endAt[v.ElementInstanceKey] = rr.at
				endPos[v.ElementInstanceKey] = rr.pos
				pending[v.ElementInstanceKey] = pendingCompletion{v: v, pos: rr.pos}
			}
		}
		// A finished instance holds no element instance, so it can hold no token: drop
		// anything still deferred and show the empty terminal frame. Live folds resolve
		// every deferral above; this catches history written before terminations were
		// recorded distinctly (ADR-0136), which would otherwise strand a ghost token on
		// the last frame of an already-completed instance.
		if len(active) > 0 && pi.State != model.PIActive && len(replayRows) > 0 {
			last := replayRows[len(replayRows)-1]
			active = map[uint64]timelineToken{}
			emitFrame(last.pos, last.at)
		}

		// What each element instance was actually handed. Two kinds of value live in an
		// activity's own scope, keyed by the element instance, and the folds above read
		// neither: its zeebe:ioMapping inputs, evaluated when the token arrived (ADR-0068),
		// and — for one round of a loop — that round's 1-based loopCounter and the item it
		// is running for (ADR-0077/0133). Both sit on the log and appeared nowhere in the
		// timeline, which is why six activations of the same looping task read as six
		// identical rows carrying nothing that told them apart.
		//
		// Kept off Variables / VariablesAfter deliberately: a local belongs to one element
		// instance, and folding it into the shared running set would leak it onto every
		// concurrent step. The names wanted are listed explicitly rather than taking the
		// whole scope — a loop *body's* scope also accumulates what its iterations wrote,
		// which is the loop's result and not an input to any one round — and an element
		// that declares neither mappings nor a loop is never scanned at all.
		inputsByEIK := map[uint64][]variableView{}
		// What an element instance wrote into that same scope of its own. A round of a
		// multi-instance keeps its result there until the body collects it (ADR-0077), and
		// none of the folds above reads the scope, so without this every round reported
		// writing nothing. Only the element's own writes count (its producer key): an
		// operator's correction of a local is not the element's output. A loop body and a
		// subprocess are left out — their scopes are folded above and attributed there.
		localWritesByEIK := map[uint64][]variableView{}
		iterationByEIK := map[uint64]int{}
		for actPos, v := range activations {
			acp := ver.cp(actPos)
			if acp == nil {
				continue // its definition is gone; nothing can say what it declared
			}
			if v.ElementInstanceKey == 0 {
				continue
			}
			targets := map[string]struct{}{}
			for _, m := range acp.IOInputs(v.ElementID) {
				targets[acp.Intern(m.Target)] = struct{}{}
			}
			if mi := acp.Node(v.ElementID).MultiInstance; mi >= 0 {
				targets[engine.LoopCounterVariable] = struct{}{}
				if d := acp.MultiInstance(mi); d.InputElement >= 0 {
					targets[acp.Intern(d.InputElement)] = struct{}{}
				}
			}
			if len(targets) == 0 {
				continue
			}
			_, isBody := loopBodyTokens[v.TokenID]
			ownScope := !isBody && !ver.isType(actPos, v.ElementID, compiler.TypeSubProcess)
			byName := map[string]variableView{}
			written := map[string]variableView{}
			if scanErr = s.store.VariableSnapshotHistory(v.ElementInstanceKey, func(_ int64, pos uint64, vv *model.VariableValue) error {
				if _, ok := targets[vv.Name]; !ok {
					if ownScope && vv.ProducerKey == v.ElementInstanceKey {
						view := toVariableView(vv)
						view.Scope = ver.elementID(actPos, v.ElementID)
						view.ScopeKind = scopeKindLocal
						written[vv.Name] = view // the last value it wrote
					}
					return nil
				}
				view := toVariableView(vv)
				view.Actor = actorByPos[pos] // an operator may have corrected a local too (ADR-0098)
				byName[vv.Name] = view       // later write wins, as in the folds above
				return nil
			}); scanErr != nil {
				return
			}
			list := make([]variableView, 0, len(byName))
			for _, view := range byName {
				list = append(list, view)
			}
			sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
			inputsByEIK[v.ElementInstanceKey] = list
			if len(written) > 0 {
				own := make([]variableView, 0, len(written))
				for _, view := range written {
					own = append(own, view)
				}
				localWritesByEIK[v.ElementInstanceKey] = own
			}
			// The counter is also this step's identity — which round of the loop it is — so
			// the history can tell repeated activations of one task apart without the
			// operator reading variable lists. Surfaced as a number of its own rather than
			// left for the frontend to fish out of the list by name.
			if lc, ok := byName[engine.LoopCounterVariable]; ok {
				if n, err := strconv.Atoi(lc.Value); err == nil && n > 0 {
					iterationByEIK[v.ElementInstanceKey] = n
				}
			}
		}

		// Walk the steps in order, advancing through every variable change at or
		// before each step's position, so a step carries the variables as they stood
		// when the token entered that element. A change overwrites the previous value
		// for the same (scope, name) — a subprocess-local shadows nothing here, it is a
		// distinct entry keyed by its scope. A local is only surfaced while its
		// subprocess is live (endPos), since its drop is not snapshotted (ADR-0074).
		// The scope kind is part of the key: a multi-instance subprocess's body and each of
		// its iterations are two scopes under one element id, and a variable of the same
		// name in each is two variables, not one overwriting the other.
		type varKey struct{ scope, kind, name string }
		type varEntry struct {
			view   variableView
			endPos uint64
		}
		// fold applies one change to a running set: a whole value replaces the entry, an
		// element is set into the list the entry holds.
		fold := func(m map[varKey]varEntry, c varChange) {
			k := varKey{c.view.Scope, c.view.ScopeKind, c.view.Name}
			if c.elem == nil {
				m[k] = varEntry{view: c.view, endPos: c.endPos}
				return
			}
			if e, ok := m[k]; ok {
				if view, ok := withListElement(e.view, c.elem); ok {
					m[k] = varEntry{view: view, endPos: e.endPos}
				}
			}
		}
		running := map[varKey]varEntry{}
		ci := 0
		for _, sr := range stepRows {
			for ci < len(changes) && changes[ci].pos <= sr.pos {
				fold(running, changes[ci])
				ci++
			}
			vars := make([]variableView, 0, len(running))
			for _, e := range running {
				if sr.pos <= e.endPos { // the variable's scope is still live at this step
					vars = append(vars, e.view)
				}
			}
			sort.Slice(vars, func(i, j int) bool {
				if vars[i].Scope != vars[j].Scope {
					return vars[i].Scope < vars[j].Scope // process (root) scope first
				}
				if vars[i].ScopeKind != vars[j].ScopeKind {
					return vars[i].ScopeKind < vars[j].ScopeKind
				}
				return vars[i].Name < vars[j].Name
			})
			// Every recorded step is a real activated node, so its diagram id is
			// always present (unlike the shared runtime overlay's get, which guards
			// synthetic elements).
			step := timelineStep{
				At:        sr.at,
				Position:  sr.pos,
				ElementID: ver.elementID(sr.pos, sr.elementID),
				Type:      ver.nodeType(sr.pos, sr.elementID),
				Variables: vars,
				Action:    "activate",
			}
			if rv, ok := activations[sr.pos]; ok {
				step.TokenID, step.ParentTokenID, step.ElementInstanceKey = rv.TokenID, rv.ParentTokenID, rv.ElementInstanceKey
				step.InIteration = iterationOwner[rv.ElementInstanceKey]
				step.Inputs = inputsByEIK[rv.ElementInstanceKey]
				step.Iteration = iterationByEIK[rv.ElementInstanceKey]
				// A step a person forced carries its attribution (ADR-0159).
				if m, ok := manualByElement[rv.ElementInstanceKey]; ok {
					mv := m
					step.Manual = &mv
				}
				// A call activity carries the child instance it started, so the replay
				// can drill from the caller into the child (ADR-0076).
				if childByParent != nil && ver.isType(sr.pos, sr.elementID, compiler.TypeCallActivity) {
					step.ChildInstanceKey = childByParent[rv.ElementInstanceKey]
				}
				// The completion of this same element instance (Action==2) gives the
				// element's end time, so the history can show start → end per element
				// like Operate. Absent (still active / parked), endAt stays zero.
				step.EndAt = endAt[rv.ElementInstanceKey]
				// The activation's incoming flow identifies the element the token came
				// from (the flow's source node). The frontend animates the token dot
				// along that real edge — for a fork branch the predecessor is the
				// gateway, not the previous row in the linear step list.
				if src, ok := ver.flowSource(sr.pos, rv.SourceFlowID); ok {
					step.SourceElementID = ver.elementID(sr.pos, src)
				}
				if rv.ParentTokenID != 0 {
					step.Relation = "fork"
				}
				if n, ok := ver.node(sr.pos, rv.ElementID); ok && n.Type == compiler.TypeParallelGateway && n.IncomingCount > 1 {
					step.Relation = "join-arrival"
				}
			}
			resp.Steps = append(resp.Steps, step)
		}

		// The migrations take their place in the same ordered list (ADR-0162). A
		// migration is not an element activation — it has no token, no element instance
		// and no variables of its own — but it is the fact that explains why the steps
		// on either side of it name elements of different versions, so leaving it out of
		// the sequence would leave that unexplained. Its target is read off the chain:
		// the definition it moved *to* is the one the next migration moved *from*, and
		// for the last migration it is the definition the instance is on now.
		version := func(defKey uint64) (int32, string) {
			dd, ok := s.deployments[defKey]
			if !ok {
				return 0, "" // deleted since; the key is all that is left of it
			}
			if dd.cp == nil {
				return dd.Version, ""
			}
			return dd.Version, dd.cp.VersionTag()
		}
		sort.Slice(migrationRows, func(i, j int) bool { return migrationRows[i].pos < migrationRows[j].pos })
		for i, m := range migrationRows {
			to := pi.ProcessDefKey
			if i+1 < len(migrationRows) {
				to = migrationRows[i+1].from
			}
			fromVer, fromTag := version(m.from)
			toVer, toTag := version(to)
			resp.Steps = append(resp.Steps, timelineStep{
				At:        m.at,
				Position:  m.pos,
				Type:      "migration",
				Action:    "migrate",
				Variables: []variableView{},
				Migration: &migrationView{
					FromProcessDefKey: m.from, FromVersion: fromVer, FromVersionTag: fromTag,
					ToProcessDefKey: to, ToVersion: toVer, ToVersionTag: toTag,
					Actor: m.actor, Reason: m.reason, At: m.at,
				},
			})
		}
		for _, f := range forkRows {
			other, direction := pi.SuccessorInstanceKey, "out"
			if f.kind == model.OperatorActionForkedFrom {
				other, direction = pi.PredecessorInstanceKey, "in"
			}
			ver := int32(0)
			if other != 0 {
				if o, ok, err := s.store.ProcessInstance(other); err == nil && ok {
					// The linked instance's version, not this one's: what a reader wants
					// to know is what the work is running on now (or what it ran on
					// before), and the instance beside them already says their own.
					if dd, found := s.deployments[o.ProcessDefKey]; found {
						ver = dd.Version
					}
				}
			}
			resp.Steps = append(resp.Steps, timelineStep{
				At:        f.at,
				Position:  f.pos,
				Type:      "fork",
				Action:    "fork",
				Variables: []variableView{},
				Fork: &forkView{
					Direction: direction, InstanceKey: other, Version: ver,
					Actor: f.actor, Reason: f.reason, At: f.at,
				},
			})
		}
		if len(migrationRows) > 0 || len(forkRows) > 0 {
			sort.Slice(resp.Steps, func(i, j int) bool { return resp.Steps[i].Position < resp.Steps[j].Position })
		}

		// A second sweep for the variables as they stood once each element *finished*
		// (ADR-0159). The pass above answers "what did this element see on entry"; a task
		// that writes its result on completion has nothing to show there, which reads as
		// "the element has no variables" even though it produced some. Folding the same
		// ordered change list up to the element's completion position answers "what did it
		// leave behind". Only a finished element has one, so an element still parked keeps
		// it absent. The refs are walked in completion order so the sweep stays linear over
		// the change list rather than re-folding per step.
		type afterRef struct {
			idx int
			pos uint64
		}
		refs := make([]afterRef, 0, len(resp.Steps))
		for i := range resp.Steps {
			if k := resp.Steps[i].ElementInstanceKey; k != 0 {
				if p, ok := endPos[k]; ok {
					refs = append(refs, afterRef{idx: i, pos: p})
				}
			}
		}
		sort.Slice(refs, func(a, b int) bool { return refs[a].pos < refs[b].pos })
		after := map[varKey]varEntry{}
		ai := 0
		for _, r := range refs {
			for ai < len(changes) && changes[ai].pos <= r.pos {
				fold(after, changes[ai])
				ai++
			}
			vars := make([]variableView, 0, len(after))
			for _, e := range after {
				if r.pos <= e.endPos {
					vars = append(vars, e.view)
				}
			}
			sort.Slice(vars, func(i, j int) bool {
				if vars[i].Scope != vars[j].Scope {
					return vars[i].Scope < vars[j].Scope
				}
				if vars[i].ScopeKind != vars[j].ScopeKind {
					return vars[i].ScopeKind < vars[j].ScopeKind
				}
				return vars[i].Name < vars[j].Name
			})
			resp.Steps[r.idx].VariablesAfter = vars
		}

		// What each element itself produced (ADR-0219). The two
		// folds above are snapshots — everything the instance held at a point in time — and
		// the difference between them was, until the engine recorded who wrote what, the
		// only available answer to "what did this task put there". On a fork it is the wrong
		// answer: both branches run inside each other's window, so each branch's snapshot
		// diff contains the sibling's writes too, and the diagram credited both variables to
		// both tasks. Attribution is read straight off the change: the last value each
		// element instance wrote, per (scope, name). An instance recorded before attribution
		// existed reports none, which the flag on the response states so a reader can tell
		// "wrote nothing" from "nothing was recorded".
		byProducer := map[uint64]map[varKey]variableView{}
		for _, c := range changes {
			if c.producer == 0 {
				continue // start variables, an operator override, or pre-attribution history
			}
			if c.elem != nil {
				// A round's element joining the body's collection is the round's result
				// on its way to the loop's; the round's own result is already its output.
				continue
			}
			w := byProducer[c.producer]
			if w == nil {
				w = map[varKey]variableView{}
				byProducer[c.producer] = w
			}
			w[varKey{c.view.Scope, c.view.ScopeKind, c.view.Name}] = c.view
		}
		resp.VariableAttribution = len(byProducer) > 0
		for i := range resp.Steps {
			w := byProducer[resp.Steps[i].ElementInstanceKey]
			own := localWritesByEIK[resp.Steps[i].ElementInstanceKey]
			if len(w) == 0 && len(own) == 0 {
				continue
			}
			vars := make([]variableView, 0, len(w)+len(own))
			for _, view := range w {
				vars = append(vars, view)
			}
			vars = append(vars, own...)
			sort.Slice(vars, func(a, b int) bool {
				if vars[a].Scope != vars[b].Scope {
					return vars[a].Scope < vars[b].Scope
				}
				if vars[a].ScopeKind != vars[b].ScopeKind {
					return vars[a].ScopeKind < vars[b].ScopeKind
				}
				return vars[a].Name < vars[b].Name
			})
			resp.Steps[i].Writes = vars
		}
		// With both variable folds in place, explain the loops: the model's condition and
		// cap, and what each round led to (ADR-0077/0133). It runs last because a round's
		// condition is evaluated over what it left behind, which is what the sweep above
		// just computed.
		annotateLoops(resp.Steps, ver, activations, loopBodyTokens, torn)
	})
	switch {
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read timeline: "+scanErr.Error())
	case !foundInstance:
		httpapi.Error(w, http.StatusNotFound, "no instance with that key")
	case !foundDef:
		httpapi.Error(w, http.StatusNotFound, "instance's definition is no longer deployed")
	default:
		httpapi.JSON(w, http.StatusOK, resp)
	}
}

// handleCreateInstance starts one instance of a deployed definition, optionally
// seeded with variables from the request body ({"variables": {"amount": 100}}),
// runs the processor until idle, and returns the resulting live counts.
func (s *Server) handleCreateInstance(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid definition key")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	startVars, err := parseStartVariables(body)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	s.startInstance(w, r, key, startVars)
}

// parseStartVariables reads {"variables": {name: value}} from a request body
// into VariableValues. Scalars (number, string, boolean, null) are stored
// directly; numbers keep their exact textual form for FEEL's decimal semantics.
// Objects and arrays are stored as canonical JSON under VarJSON, so they bind
// back into FEEL as contexts and lists for property access (ADR-0037).
func parseStartVariables(body []byte) ([]model.VariableValue, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, nil
	}
	var payload struct {
		Variables map[string]any `json:"variables"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("invalid JSON body: %v", err)
	}
	return startVarsFromMap(payload.Variables)
}

// startVarsFromMap converts a name→value map (values in the encoding/json shape
// produced with UseNumber: nil, bool, json.Number, string, map, slice) into
// VariableValues. Scalars are stored directly, keeping a number's exact textual
// form for FEEL's decimal semantics; objects and arrays are stored as canonical
// JSON under VarJSON, so they bind back into FEEL as contexts and lists
// (ADR-0037). Shared by the JSON start body and the CSV upload path (ADR-0084).
func startVarsFromMap(vars map[string]any) ([]model.VariableValue, error) {
	if len(vars) == 0 {
		return nil, nil
	}
	out := make([]model.VariableValue, 0, len(vars))
	for name, raw := range vars {
		vv := model.VariableValue{Name: name}
		switch x := raw.(type) {
		case nil:
			vv.Kind = model.VarNull
		case bool:
			vv.Kind, vv.Bool = model.VarBool, x
		case json.Number:
			vv.Kind, vv.Text = model.VarNumber, x.String()
		case string:
			vv.Kind, vv.Text = model.VarString, x
		case map[string]any, []any:
			text, ok := expr.ToJSON(expr.FromJSON(x))
			if !ok {
				return nil, fmt.Errorf("variable %q: value is not encodable as JSON", name)
			}
			vv.Kind, vv.Text = model.VarJSON, text
		default:
			return nil, fmt.Errorf("variable %q: unsupported value type %T", name, raw)
		}
		out = append(out, vv)
	}
	return out, nil
}

// variableView renders a variable for the operator UI.
type variableView struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Kind  string `json:"kind"`
	// Scope labels a subprocess-local variable with the id of the embedded
	// subprocess it lives in; empty for a process (root) scope variable (ADR-0074).
	Scope string `json:"scope,omitempty"`
	// ScopeKind says what the scope Scope names is: "subprocess", "multiInstanceBody" or
	// "loopBody". A label alone cannot tell them apart — a multi-instance body and each of
	// its iterations carry the same element id — and the replay groups what a selected
	// element can reach by the scope it reaches it through. Empty at the process scope.
	ScopeKind string `json:"scopeKind,omitempty"`
	// Constant marks a process-scope variable the model's constants occupy (ADR-0454,
	// ADR-0456): "process" for a process constant's own variable, "application" or
	// "server" for the namespace the installation fills. Empty for every other variable.
	Constant string `json:"constant,omitempty"`
	// ElementsRecorded marks a multi-instance body's variable whose per-round element
	// writes are on record, so the timeline shows the output collection as each round
	// left it (ADR-0549). Absent on an instance recorded before
	// those writes were retained: its collection reads as seeded until the loop is done.
	ElementsRecorded bool `json:"elementsRecorded,omitempty"`
	// Actor names the operator who last set this value via an external override
	// (ADR-0098), so the timeline attributes a corrected value inline; empty when the
	// value was written by the model itself or the override carried no identity (auth
	// off). It is populated only by the timeline fold, which has the audit trail.
	Actor string `json:"actor,omitempty"`
	// Truncated marks a value a listing asked for with ?values=preview cut to its
	// beginning (variablepreview.go). Size is the whole value's length in bytes, Lines
	// its line count (a text), and Shape and Count what a structure is and how many
	// elements or fields it holds — what a reader of the preview needs to know about
	// the part it does not have. All are absent on a whole value.
	Truncated bool   `json:"truncated,omitempty"`
	Size      int    `json:"size,omitempty"`
	Lines     int    `json:"lines,omitempty"`
	Shape     string `json:"shape,omitempty"`
	Count     int    `json:"count,omitempty"`
}

func toVariableView(v *model.VariableValue) variableView {
	out := variableView{Name: v.Name}
	// An enciphered value is reported as what it is, never as the base64 it looks like.
	// This is the answer to the question ADR-0314 left open — whether the variable audit
	// should show that a value was declared personal rather than showing ciphertext — and
	// it is answered here rather than by deciphering, because these views (the timeline,
	// the audit, an instance list) are about what happened to a value and when, not about
	// the value; opening one per row would mean a vault read per row for a screen that
	// does not need the content. The two edges that do need it open it (ADR-0314's "out
	// at the edge"), and what a caller may read of an instance at all is decided by
	// ADR-0275, not here.
	if v.Kind == model.VarJSON {
		if env, ok := vault.ParseEnvelope(v.Text); ok {
			out.Kind = "personal"
			out.Value = "enciphered for data subject " + env.Subject
			return out
		}
	}
	switch v.Kind {
	case model.VarBool:
		out.Kind = "boolean"
		if v.Bool {
			out.Value = "true"
		} else {
			out.Value = "false"
		}
	case model.VarNumber:
		out.Kind, out.Value = "number", v.Text
	case model.VarString:
		out.Kind, out.Value = "string", v.Text
	case model.VarJSON:
		out.Kind, out.Value = "json", v.Text
	default:
		out.Kind, out.Value = "null", "null"
	}
	return out
}

// nativeVar converts a stored variable into its native JSON value, so a form
// (or any client) receives real types: a number as a number, an object/array as
// itself, not stringified. The number and JSON canonical strings are emitted
// verbatim via json.Number / json.RawMessage.
func nativeVar(v *model.VariableValue) any {
	switch v.Kind {
	case model.VarBool:
		return v.Bool
	case model.VarNumber:
		return json.Number(v.Text)
	case model.VarString:
		return v.Text
	case model.VarJSON:
		return json.RawMessage(v.Text)
	default:
		return nil // VarNull
	}
}

// handleInstanceVariables returns the variables visible at an instance scope as a
// typed JSON object ({"Name": "Patrick", ...}) — the shape the Tasks app feeds a
// bound form so a field whose key matches a variable is prefilled (ADR-0028). The
// key may be a process-instance root or a task's element-instance scope; the read
// resolves up the enclosing-scope chain (ADR-0068), so a user task without its own
// input-mapped locals still prefills from the process variables it inherits — the
// same set the token itself sees. An instance with no variables (or an unknown
// key) yields an empty object, not a 404: the endpoint is a convenience read, not
// an existence check.
func (s *Server) handleInstanceVariables(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	// Being signed in is not a relationship to this instance. The role gate on this
	// route is "any" so a task worker can prefill their form; the object question —
	// may *you* read *this* instance, and how much of it — is asked here
	// (ADR-0275, audit F11).
	acc, code, msg := s.instanceAccessFor(r, key)
	if code != 0 {
		httpapi.Error(w, code, msg)
		return
	}
	out := map[string]any{}
	var scanErr error
	s.do(func() {
		// The other edge ADR-0314 permits plaintext at: this is what a task's form is
		// prefilled from and what a task detail shows. Enciphering is about
		// *erasability*, not about access control — what a caller may read of an
		// instance is decided by acc above (ADR-0275), and a declared variable does not
		// quietly become a second, differently-ruled access boundary.
		scanErr = state.VisibleVariables(s.personalReader(s.store), key, func(v *model.VariableValue) error {
			if acc.allows(v.Name) {
				out[v.Name] = nativeVar(v)
			}
			return nil
		})
	})
	switch {
	case errors.Is(scanErr, vault.ErrErased):
		// Not a fault: this instance carries a value whose data subject has been erased,
		// so it is permanently unreadable and the form cannot be prefilled. Saying so is
		// the difference between the outcome ADR-0314 intends and a 500 somebody debugs.
		httpapi.Error(w, http.StatusConflict, "this instance holds personal data whose data subject has been erased, so it can no longer be read or completed: "+scanErr.Error())
		return
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read variables: "+scanErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// handleSetInstanceVariables sets or overwrites variables on a running instance
// from outside the model (ADR-0095): an operator correction to a stuck or
// misconfigured instance, the manual counterpart to the writes the model makes for
// itself. Body: {"variables": {…}, "scopeKey": <optional>}. Variables land in the
// instance root scope by default; a scopeKey (a live element instance key belonging
// to the instance) targets a subprocess/multi-instance-body local scope instead.
//
// It is admin-gated when auth is on — a deliberately narrower right than starting an
// instance, because it edits live process state — and open in single-user mode like
// the rest of the runtime surface. 404 if the instance is not running (a finished
// instance's state is history, not something to correct); 400 if the target scope
// does not belong to the instance. The change is recorded in the instance's variable
// timeline as the audit trail, and it does NOT re-evaluate any gateway a token has
// already passed — only the stored values change.
func (s *Server) handleSetInstanceVariables(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	// Decode variables and the optional scopeKey in one pass (UseNumber so a
	// number's exact textual form survives for FEEL's decimal semantics), then reuse
	// the shared start-variable conversion.
	var payload struct {
		Variables map[string]any `json:"variables"`
		ScopeKey  uint64         `json:"scopeKey"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	vars, err := startVarsFromMap(payload.Variables)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(vars) == 0 {
		httpapi.Error(w, http.StatusBadRequest, "no variables to set (body must carry a non-empty \"variables\" object)")
		return
	}
	// An operator may point a variable at a document they may read; it is bound to this
	// instance once the change is durable (ADR-0543).
	docIDs, code, msg := s.checkDocumentRefs(r, vars)
	if code != 0 {
		httpapi.Error(w, code, msg)
		return
	}
	scopeKey := payload.ScopeKey
	// A declared personal value is enciphered here, before it becomes a command, exactly
	// as it would be on the way in from a form or a worker (ADR-0314). An operator
	// correction is not an exception to erasability.
	sealScope := scopeKey
	if sealScope == 0 {
		sealScope = key
	}
	if err := s.encipherScopeVars(sealScope, vars); err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	// Who is making the change, for the audit trail (ADR-0098): the authenticated
	// principal's username, or "" when auth is off (single-user) or the caller is
	// unidentified. Read off the request before the run loop, like every other
	// principal read.
	actor := ""
	if p := httpapi.PrincipalFrom(r.Context()); p != nil {
		actor = p.Username
	}

	var (
		found    bool
		scopeBad bool
		scanErr  error
		runErr   error
	)
	s.do(func() {
		pi, ok, err := s.store.ProcessInstance(key)
		if err != nil {
			scanErr = err
			return
		}
		if !ok || pi.State != model.PIActive {
			return // not found stays 404: only a running instance can be corrected
		}
		found = true
		if scopeKey != 0 && scopeKey != key {
			ei, ok, err := s.store.GetElementInstance(scopeKey)
			if err != nil {
				scanErr = err
				return
			}
			if !ok || ei.ProcessInstanceKey != key {
				scopeBad = true
				return
			}
		}
		s.proc.SetVariables(key, scopeKey, actor, vars...)
	})
	// Drive the jobs this command unblocked OUTSIDE the run loop: the handlers are
	// where a worker's outbound call happens, and holding the single writer for
	// its duration is the stall ADR-0157 step 6 removes. A document the change names
	// is bound once it is durable, before a worker can be asked to read it.
	if runErr == nil {
		runErr = s.driveThen(func() {
			if found && !scopeBad && scanErr == nil {
				s.bindDocuments(docIDs, key)
			}
		})
	}
	switch {
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read instance: "+scanErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no running instance with that key")
	case scopeBad:
		httpapi.Error(w, http.StatusBadRequest, "scopeKey is not an element instance of this process instance")
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "set variables: "+runErr.Error())
	default:
		httpapi.JSON(w, http.StatusOK, map[string]any{"instanceKey": key, "variablesSet": len(vars)})
	}
}

// variableAuditView renders one external variable override for the audit view
// (ADR-0098): when it happened, who made it, on which scope, and the variable name
// and typed new value. It is the "who changed it" surface over the append-only audit
// history — the read side of POST /instances/{key}/variables.
type variableAuditView struct {
	At    int64  `json:"at"`
	Actor string `json:"actor"`
	Scope uint64 `json:"scope"`
	Name  string `json:"name"`
	Value any    `json:"value"`
	Kind  string `json:"kind"`
}

// varKindName maps a stored variable kind to the API's kind label, shared by the
// variable-audit view (and available to any other typed-variable view).
func varKindName(k model.VarKind) string {
	switch k {
	case model.VarBool:
		return "boolean"
	case model.VarNumber:
		return "number"
	case model.VarString:
		return "string"
	case model.VarJSON:
		return "json"
	default:
		return "null"
	}
}

// handleInstanceVariableAudit returns the external variable overrides a process
// instance received, in the order they happened, each with who made it, on which
// scope, and the variable name and typed new value (ADR-0098). It is the audit
// counterpart to the read-only variables view: because the records are append-only
// history, it works while the instance runs and after it has finished. An instance
// with no overrides (or an unknown key) yields an empty array, not a 404 — like the
// variables and decisions endpoints, it is a convenience read, not an existence check.
func (s *Server) handleInstanceVariableAudit(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	out := []variableAuditView{}
	var scanErr error
	s.do(func() {
		scanErr = s.store.VariableAuditHistory(key, func(ts int64, _ uint64, v *model.VariableAuditValue) error {
			view := variableAuditView{
				At:    ts,
				Actor: v.Actor,
				Scope: v.ScopeKey,
				Name:  v.Name,
				Value: nativeVar(&model.VariableValue{Kind: v.Kind, Bool: v.Bool, Text: v.Text}),
				Kind:  varKindName(v.Kind),
			}
			// The audit's subject is that somebody overrode this variable, not what the
			// value was, so an enciphered value is reported as what it is rather than as
			// the envelope it is stored as — the same reading the timeline takes, and the
			// answer to the question ADR-0314 left open for this view.
			if v.Kind == model.VarJSON {
				if env, ok := vault.ParseEnvelope(v.Text); ok {
					view.Kind, view.Value = "personal", "enciphered for data subject "+env.Subject
				}
			}
			out = append(out, view)
			return nil
		})
	})
	if scanErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read variable audit: "+scanErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// dataObjectView renders a data object for the operator UI: its name, its BPMN
// data state (the [received]/[approved] label), and its typed value. The value/kind
// mirror a variable's; state is what a variable has not — the per-datum lifecycle
// Atlas puts front and center (ADR-0053).
//
// Three of its fields are not on the value at all, and are what turn a list of
// current values into a Data view worth opening. ItemType and IsCollection come from
// the *definition* — what the model declared this datum to be — so an object states
// its class rather than only whatever a FEEL expression last happened to put in it.
// ProducedBy, At and History come from the *log*: which element wrote the value, when,
// and every state the object passed through on the way here. That trail has been
// recorded since ADR-0053 (cfDataObjectSnapshot) and, until now, never read.
type dataObjectView struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Value any    `json:"value"`
	Kind  string `json:"kind"`
	// ItemType is the declared class behind BPMN's itemSubjectRef — the type slot the
	// specification leaves opaque. Empty when the model declares none.
	ItemType     string `json:"itemType"`
	IsCollection bool   `json:"isCollection"`
	// At is when the object was last written, ProducedBy the BPMN id of the element
	// that wrote it. ProducedBy is empty in three cases the API deliberately does not
	// distinguish, because all three mean "no element can be named": the seeding at
	// instance creation (none ran), history recorded before write attribution existed,
	// and a write by an element whose definition has since been deleted. Naming the
	// wrong element would be worse than naming none — only the second is visibly
	// missing.
	At         int64             `json:"at"`
	ProducedBy string            `json:"producedBy"`
	History    []dataObjectState `json:"history"`
}

// dataObjectState is one entry in a data object's trail: the value and data state it
// held after one write, and who made it. Ordered oldest first, the way the object
// actually accrued.
type dataObjectState struct {
	At         int64  `json:"at"`
	State      string `json:"state"`
	Value      any    `json:"value"`
	Kind       string `json:"kind"`
	ProducedBy string `json:"producedBy"`
}

// dataObjectKindValue maps a data object's stored kind onto the JSON pair the UI
// reads, exactly as a variable's does — a data object is variable-shaped by design
// (ADR-0053), including the structured VarJSON payload of ADR-0037.
func dataObjectKindValue(v *model.DataObjectValue) (string, any) {
	switch v.Kind {
	case model.VarBool:
		return "boolean", v.Bool
	case model.VarNumber:
		return "number", json.Number(v.Text)
	case model.VarString:
		return "string", v.Text
	case model.VarJSON:
		return "json", json.RawMessage(v.Text)
	default:
		return "null", nil
	}
}

func toDataObjectView(v *model.DataObjectValue) dataObjectView {
	out := dataObjectView{Name: v.Name, State: v.State, History: []dataObjectState{}}
	out.Kind, out.Value = dataObjectKindValue(v)
	return out
}

// handleInstanceDataObjects returns a process instance's data objects as a JSON
// array, each carrying its name, data state, and typed value — so an operator sees
// the data the process carries and what lifecycle state it is in (ADR-0053). The
// objects come back in name order (the store scans the family by name). An instance
// with no data objects (or an unknown key) yields an empty array, not a 404: like
// the variables endpoint, it is a convenience read, not an existence check.
func (s *Server) handleInstanceDataObjects(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	out := []dataObjectView{}
	var scanErr error
	s.do(func() {
		scanErr = s.store.DataObjectsOfScope(key, func(v *model.DataObjectValue) error {
			out = append(out, toDataObjectView(v))
			return nil
		})
		if scanErr != nil || len(out) == 0 {
			return
		}
		byName := make(map[string]*dataObjectView, len(out))
		for i := range out {
			byName[out[i].Name] = &out[i]
		}
		s.annotateDataObjects(key, byName, &scanErr)
	})
	if scanErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read data objects: "+scanErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// annotateDataObjects fills in what the stored value cannot say on its own: what the
// model declared each object to be, and what the log says happened to it. Called under
// the run loop with the views indexed by name.
//
// An instance whose definition is gone (deleted while it ran) keeps its values and
// simply gains no declared class — the same posture the replay takes on an element
// index it can no longer map. A read error is reported through errp; the caller turns
// it into a 500 rather than serving a half-annotated list, because a trail missing its
// middle would read as a datum that never passed through a state it did.
func (s *Server) annotateDataObjects(key uint64, byName map[string]*dataObjectView, errp *error) {
	pi, ok, err := s.store.ProcessInstance(key)
	if err != nil {
		*errp = err
		return
	}
	if !ok {
		return
	}
	// The declared half: itemSubjectRef and isCollection are compile-time facts about
	// the datum, not runtime ones, so they come off the definition the instance is on.
	if d, ok := s.deployments[pi.ProcessDefKey]; ok && d.cp != nil {
		for _, do := range d.cp.DataObjects() {
			v, ok := byName[d.cp.Intern(do.Name)]
			if !ok {
				continue
			}
			v.ItemType = d.cp.Intern(do.ItemType)
			v.IsCollection = do.IsCollection
		}
	}
	// The recorded half: the trail, oldest first — the scan is ordered by (timestamp,
	// log position), which is the order the object actually accrued. Each entry keeps
	// the producer *key* for now; resolving keys to element ids needs two more scans,
	// and whether they are worth walking is not known until the trail has been read.
	//
	// A pending entry is addressed by (view, index) rather than by a pointer into the
	// history slice: appending the next entry may move that slice, and a pointer taken
	// before the move would write the producer into freed memory.
	type pending struct {
		view *dataObjectView
		idx  int
		key  uint64
	}
	var unresolved []pending
	if err := s.store.DataObjectSnapshotHistory(key, func(ts int64, _ uint64, v *model.DataObjectValue) error {
		view, ok := byName[v.Name]
		if !ok {
			return nil // an object of a scope this instance no longer carries
		}
		entry := dataObjectState{At: ts, State: v.State}
		entry.Kind, entry.Value = dataObjectKindValue(v)
		view.History = append(view.History, entry)
		view.At = entry.At
		if v.ProducerKey != 0 {
			unresolved = append(unresolved, pending{view: view, idx: len(view.History) - 1, key: v.ProducerKey})
		}
		return nil
	}); err != nil {
		*errp = err
		return
	}
	if len(unresolved) == 0 {
		// Nothing to attribute: an instance whose objects are only seeded, or one recorded
		// before write attribution existed. Either way the two scans below would find
		// nothing to say, and an instance's element history is the largest of the three —
		// so the common "no data written yet" read costs one scan, not three.
		return
	}
	// Producer keys name element *instances*; the diagram needs element ids, and an
	// index means whatever the definition in force at its own log position says it
	// means — so the same version resolver the replay uses maps them (ADR-0162), rather
	// than the definition the instance happens to be on now.
	var migrations []migrationBoundary
	if err := s.store.OperatorActionHistory(key, func(_ int64, pos uint64, v *model.OperatorActionValue) error {
		if v.Kind == model.OperatorActionMigrate {
			migrations = append(migrations, migrationBoundary{pos: pos, from: v.FromProcessDefKey})
		}
		return nil
	}); err != nil {
		*errp = err
		return
	}
	ver := newVersionAt(migrations, pi.ProcessDefKey, func(defKey uint64) *compiler.CompiledProcess {
		if dd, ok := s.deployments[defKey]; ok {
			return dd.cp
		}
		return nil
	})
	type elementAt struct {
		pos uint64
		idx int32
	}
	producers := map[uint64]elementAt{}
	if err := s.store.ElementReplayHistory(key, func(_ int64, pos uint64, v state.ElementReplayValue) error {
		// The first record of an element instance is the one whose position resolves its
		// index correctly: a migration between its activation and its write would make a
		// later position name a different element.
		if _, seen := producers[v.ElementInstanceKey]; !seen {
			producers[v.ElementInstanceKey] = elementAt{pos: pos, idx: v.ElementID}
		}
		return nil
	}); err != nil {
		*errp = err
		return
	}
	for _, p := range unresolved {
		// An element whose instance is not in the retained history, or whose definition is
		// gone, resolves to "" — the row then reads as unattributed rather than naming
		// whichever element last happened to resolve. The write is a fact either way; only
		// the label for it is missing.
		var id string
		if e, ok := producers[p.key]; ok {
			id = ver.elementID(e.pos, e.idx)
		}
		p.view.History[p.idx].ProducedBy = id
		// unresolved is in trail order, so the last write to touch a view is the one that
		// left it in its current value — the write the row's summary names.
		p.view.ProducedBy = id
	}
}

// handleDerivedModel answers what the application's processes imply about its data,
// without anyone having modelled it (ADR-0301).
//
// The derived model is what is *built*. What a person authors under Data is a
// different statement — a target, not yet reality — and this reads the first without
// touching the second: no model is created, seeded or updated, and the response is
// never stored. Their difference is the interesting part, and it is work not yet done
// rather than drift to be reconciled away.
//
// Per application by construction: one application's processes are what imply one
// vocabulary, so without one there is no set to read and the request is refused
// rather than answered with an accidental empty.
func (s *Server) handleDerivedModel(w http.ResponseWriter, r *http.Request) {
	applicationID := r.URL.Query().Get("applicationId")
	if strings.TrimSpace(applicationID) == "" {
		httpapi.Error(w, http.StatusBadRequest, "applicationId is required — a derived model is read from one application's processes")
		return
	}
	var cps []*compiler.CompiledProcess
	s.do(func() { cps = s.applicationProcessesOnLoop(applicationID) })
	httpapi.JSON(w, http.StatusOK, infomodel.Derive(cps))
}

// handleModelDifference answers what the application's processes and its authored
// model say differently (ADR-0310).
//
// It is stateless, which is what makes it possible: ADR-0301 §4 wanted an identity for a
// derived element that survives a re-derivation, because a *reconciliation* has to
// remember which change was rejected. Nothing here remembers anything — both sides are
// computed fresh and compared by name — so there is no identity to keep.
//
// A read, like the derivation it stands beside: nothing is written to either model.
func (s *Server) handleModelDifference(w http.ResponseWriter, r *http.Request) {
	applicationID := r.URL.Query().Get("applicationId")
	if strings.TrimSpace(applicationID) == "" {
		httpapi.Error(w, http.StatusBadRequest, "applicationId is required — a difference is read between one application's processes and its own model")
		return
	}
	var (
		cps   []*compiler.CompiledProcess
		vocab *infomodel.Vocabulary
		err   error
	)
	s.do(func() {
		cps = s.applicationProcessesOnLoop(applicationID)
		vocab, err = s.infomodel.VocabularyOnLoop(applicationID)
	})
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "could not read this application's information model")
		return
	}
	httpapi.JSON(w, http.StatusOK, infomodel.Difference(cps, vocab))
}

// lifecycleView is one data object's declared lifecycle with its own life drawn on
// it (ADR-0259 §4). The trace is inlined rather than nested under a key, because the
// caller's question is about the object and the machine is the answer, not a
// sub-object of it.
type lifecycleView struct {
	Object string `json:"object"`
	Class  string `json:"class"`
	infomodel.Trace
}

// handleInstanceLifecycle answers "where has this datum got to in the life its class
// declares, and how did it get there" — the run-time twin of the lifecycle drawn in
// the information model, the way the object diagram is the run-time twin of the class
// diagram (ADR-0259 §4).
//
// It adds no fact. The trail, with the element that made each write, is the same one
// the Data tab lists; the machine is the same one the editor draws. What is new is
// reading them against each other, which is done here rather than in the browser for
// the reason the object graph is: which declared transition a move corresponds to is
// model semantics, and a second copy of that rule is a second place for it to be
// wrong.
//
// An object whose class declares no lifecycle is simply absent — nil is the normal
// case for a class and stays silent here as it does everywhere else.
func (s *Server) handleInstanceLifecycle(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	out := []lifecycleView{}
	var opErr error
	s.do(func() {
		objects := []dataObjectView{}
		if opErr = s.store.DataObjectsOfScope(key, func(v *model.DataObjectValue) error {
			objects = append(objects, toDataObjectView(v))
			return nil
		}); opErr != nil || len(objects) == 0 {
			return
		}
		byName := make(map[string]*dataObjectView, len(objects))
		for i := range objects {
			byName[objects[i].Name] = &objects[i]
		}
		// The same annotation the Data tab's list gets: the declared class off the
		// definition, and the trail off the log with each write attributed. Sharing it
		// is what keeps "who moved this datum" one answer rather than two that can come
		// to differ.
		s.annotateDataObjects(key, byName, &opErr)
		if opErr != nil {
			return
		}
		applicationID := ""
		pi, ok, err := s.store.ProcessInstance(key)
		if err != nil {
			opErr = err
			return
		}
		if ok {
			if d, found := s.deployments[pi.ProcessDefKey]; found && d.cp != nil {
				applicationID = d.ProjectID
			}
		}
		vocab, err := s.infomodel.VocabularyOnLoop(applicationID)
		if err != nil {
			opErr = err
			return
		}
		for i := range objects {
			o := &objects[i]
			if o.ItemType == "" {
				continue
			}
			c, found := vocab.Class(o.ItemType)
			if !found || c.Lifecycle == nil {
				continue
			}
			out = append(out, lifecycleView{
				Object: o.Name, Class: o.ItemType,
				Trace: infomodel.TraceLifecycle(c.Lifecycle, lifecycleTrail(o)),
			})
		}
	})
	if opErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read lifecycle: "+opErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// lifecycleTrail is the object's recorded life as the trace reads it. Where no
// history was recorded at all — an instance older than the snapshot history, or one
// whose objects were only ever seeded — the object's current state still says where
// it is, and saying that is better than drawing a machine nothing is standing on. It
// carries no attribution, which is honest: nothing is known about how it got there.
func lifecycleTrail(o *dataObjectView) []infomodel.TrailEntry {
	if len(o.History) == 0 {
		if o.State == "" {
			return nil
		}
		return []infomodel.TrailEntry{{State: o.State, At: o.At}}
	}
	trail := make([]infomodel.TrailEntry, 0, len(o.History))
	for _, h := range o.History {
		trail = append(trail, infomodel.TrailEntry{State: h.State, At: h.At, By: h.ProducedBy})
	}
	return trail
}

// handleInstanceObjectGraph derives one instance's object diagram: its data objects
// as UML object nodes, linked by the class model's associations resolved through
// the objects' own values (ADR-0230, slice 4).
//
// UML draws types and instances as two different diagrams, and that distinction is
// why a class diagram was the right notation for Atlas at all: it falls on the
// design-time/run-time line the engine already has. The class diagram says what an
// Order is; this says which orders are here and how they hang together.
//
// It is derived on the server rather than in the browser for the same reason the
// authoring subset is served rather than duplicated: the rules for what relates to
// what are model semantics, and a second copy of them in JavaScript is a second
// place for them to be wrong. The browser gets nodes and lines to draw.
func (s *Server) handleInstanceObjectGraph(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	var (
		objects []infomodel.ObjectValue
		vocab   *infomodel.Vocabulary
		opErr   error
	)
	s.do(func() {
		// The declared type of each object, which is what the graph resolves classes
		// by — read off the definition exactly as the Data tab's list does.
		declared := map[string]string{}
		applicationID := ""
		if pi, ok, err := s.store.ProcessInstance(key); err != nil {
			opErr = err
			return
		} else if ok {
			if d, found := s.deployments[pi.ProcessDefKey]; found && d.cp != nil {
				applicationID = d.ProjectID
				for _, do := range d.cp.DataObjects() {
					declared[d.cp.Intern(do.Name)] = d.cp.Intern(do.ItemType)
				}
			}
		}
		if opErr = s.store.DataObjectsOfScope(key, func(v *model.DataObjectValue) error {
			o := infomodel.ObjectValue{Name: v.Name, Class: declared[v.Name], State: v.State}
			// Only a structured value has members to draw; a scalar rides along as the
			// value itself, which the graph renders rather than trying to walk.
			if v.Kind == model.VarJSON {
				o.Value = json.RawMessage(v.Text)
			} else if raw, err := json.Marshal(scalarOf(v)); err == nil && v.Kind != model.VarNull {
				o.Value = raw
			}
			objects = append(objects, o)
			return nil
		}); opErr != nil {
			return
		}
		vocab, opErr = s.infomodel.VocabularyOnLoop(applicationID)
	})
	if opErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read object graph: "+opErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, infomodel.ObjectGraph(objects, vocab))
}

// scalarOf is a non-JSON data-object value as a Go value, so it marshals back to
// the canonical JSON the graph decodes. A number keeps its exact text.
func scalarOf(v *model.DataObjectValue) any {
	switch v.Kind {
	case model.VarBool:
		return v.Bool
	case model.VarNumber:
		return json.Number(v.Text)
	case model.VarString:
		return v.Text
	default:
		return nil
	}
}

// crossInstanceDataObject is one datum an instance is carrying, seen from the data's
// side rather than the process's. It is deliberately leaner than dataObjectView: no
// trail and no attribution, because those need a scan of the instance's whole element
// history and this view reads many instances at once. Both are one click away in that
// instance's Data tab.
type crossInstanceDataObject struct {
	InstanceKey   uint64 `json:"instanceKey"`
	InstanceState string `json:"instanceState"`
	ProcessID     string `json:"processId"`
	ProcessDefKey uint64 `json:"processDefKey"`
	Name          string `json:"name"`
	ItemType      string `json:"itemType"`
	IsCollection  bool   `json:"isCollection"`
	State         string `json:"state"`
	Value         any    `json:"value"`
	Kind          string `json:"kind"`
	// Key is the object's business key, when its declared class resolves to one that
	// has an identity. It is what makes this datum *this* order across processes, and
	// what the key filter matches on.
	Key string `json:"key,omitempty"`
}

// dataObjectIndexResp is the answer to "which instances carry this datum".
//
// It is an object rather than a bare array because the two answers a sweep can give
// are different: a complete list, and a list that stopped looking. An array cannot
// say which one it is holding, and a caller that cannot tell will read a partial
// answer as a whole one — which is the worst thing an index can do.
type dataObjectIndexResp struct {
	Objects []crossInstanceDataObject `json:"objects"`
	// Scanned is how many instances were examined, Truncated whether a bound stopped
	// the sweep before it ran out of instances.
	Scanned   int  `json:"scanned"`
	Truncated bool `json:"truncated"`
	// History says whether finished instances were included at all.
	History bool `json:"history"`
}

// The sweep's two bounds. Results are capped so one query cannot return a page
// nobody reads; the *scan* is capped separately because finished instances are
// retained indefinitely unless an operator turns retention on (ADR-0115 is opt-in),
// so "every instance ever run" is a real number here and an unbounded walk of it on
// a UI read is a trap rather than a feature.
const (
	dataObjectsAcrossInstancesLimit = 500
	dataObjectsScanLimit            = 5000
)

// handleDataObjectsAcrossInstances is the data-centric index: the landscape read
// from the data's side rather than the process's (ADR-0230).
//
// It answers the question BPMN structurally cannot express — *which instances, across
// which processes, are carrying this order* — and it answers it by sweeping rather
// than by a durable index, deliberately. A durable one would have to live in
// applyToState, know what a business key is (the engine reads integer indices; the
// key lives in the information model, which is design-time state it must not read),
// and be swept by a purge that deletes by instance-key prefix and could not reach it.
// That is a decision of its own, and worth taking when a sweep starts to hurt rather
// than before.
//
// With ?history=true the sweep includes finished instances, whose data objects are
// retained until they are purged. Without it, only running ones — the cheaper
// question, and usually the one being asked.
func (s *Server) handleDataObjectsAcrossInstances(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	classFilter := strings.TrimSpace(q.Get("class"))
	keyFilter := strings.TrimSpace(q.Get("key"))
	history := q.Get("history") == "true"

	resp := dataObjectIndexResp{Objects: []crossInstanceDataObject{}, History: history}
	var scanErr error
	s.do(func() {
		type instanceRow struct {
			key   uint64
			pi    model.ProcessInstanceValue
			state string
		}
		var rows []instanceRow
		collect := func(state string) func(uint64, *model.ProcessInstanceValue) error {
			return func(key uint64, v *model.ProcessInstanceValue) error {
				rows = append(rows, instanceRow{key: key, pi: *v, state: state})
				return nil
			}
		}
		// Newest instance first, so a sweep that hits a bound keeps the rows an
		// operator is most likely to be looking for — and *scanned* newest first, so
		// reaching that bound costs the bound rather than the whole population. Both
		// families are read descending and merged: taking the newest N of each and
		// sorting yields exactly the newest N of the two together.
		var moreActive, moreDone bool
		if moreActive, scanErr = s.store.ActiveProcessInstancesDesc(dataObjectsScanLimit, collect("active")); scanErr != nil {
			return
		}
		if history {
			if moreDone, scanErr = s.store.CompletedProcessInstancesDesc(dataObjectsScanLimit, collect("")); scanErr != nil {
				return
			}
		}
		// An instance the scan never reached is as much a truncation as a row it
		// reached and did not report, so the bound feeds the same flag — and it does
		// so whether or not the row loop below also stops early.
		unscanned := moreActive || moreDone
		resp.Truncated = unscanned
		sort.Slice(rows, func(a, b int) bool { return rows[a].key > rows[b].key })

		// The vocabulary is per application and the sweep crosses them, so it is
		// resolved once per application rather than once per instance.
		vocabs := map[string]*infomodel.Vocabulary{}
		vocabFor := func(applicationID string) *infomodel.Vocabulary {
			if v, ok := vocabs[applicationID]; ok {
				return v
			}
			v, err := s.infomodel.VocabularyOnLoop(applicationID)
			if err != nil {
				v = infomodel.NewVocabulary(nil) // best-effort: the values still read
			}
			vocabs[applicationID] = v
			return v
		}

		for _, row := range rows {
			if len(resp.Objects) >= dataObjectsAcrossInstancesLimit || resp.Scanned >= dataObjectsScanLimit {
				resp.Truncated = unscanned || len(rows) > resp.Scanned
				break
			}
			resp.Scanned++
			// The declared half comes off the definition, exactly as the per-instance
			// read does; an instance whose definition is gone reports no class.
			declared := map[string]compiler.CompiledDataObject{}
			processID, applicationID := "", ""
			var cp *compiler.CompiledProcess
			if d, ok := s.deployments[row.pi.ProcessDefKey]; ok && d.cp != nil {
				processID, applicationID, cp = d.ProcessID, d.ProjectID, d.cp
				for _, do := range cp.DataObjects() {
					declared[cp.Intern(do.Name)] = do
				}
			}
			state := row.state
			if state == "" {
				state = row.pi.State.String()
			}
			err := s.store.DataObjectsOfScope(row.key, func(v *model.DataObjectValue) error {
				item := crossInstanceDataObject{
					InstanceKey: row.key, InstanceState: state, ProcessID: processID,
					ProcessDefKey: row.pi.ProcessDefKey, Name: v.Name, State: v.State,
				}
				if do, ok := declared[v.Name]; ok && cp != nil {
					item.ItemType, item.IsCollection = cp.Intern(do.ItemType), do.IsCollection
				}
				if classFilter != "" && item.ItemType != classFilter {
					return nil
				}
				item.Kind, item.Value = dataObjectKindValue(v)
				if item.ItemType != "" && v.Kind == model.VarJSON {
					item.Key = infomodel.BusinessKey(vocabFor(applicationID), item.ItemType, json.RawMessage(v.Text))
				}
				// A key filter is a question about identity, so an object whose key is
				// unknown is not a match — answering "maybe" here would relate two data
				// that nothing says are the same.
				if keyFilter != "" && item.Key != keyFilter {
					return nil
				}
				resp.Objects = append(resp.Objects, item)
				return nil
			})
			if err != nil {
				scanErr = err
				return
			}
		}
	})
	if scanErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read data objects: "+scanErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, resp)
}

// decisionEvaluationView renders one DMN decision evaluation for the operator UI
// (ADR-0066): when it ran, which business rule task on the diagram made it, which
// decision it evaluated, and — the point of the record — the input context it saw,
// the outputs it produced, and the temis trace explaining which rules fired. The
// three payloads are already canonical JSON in the store, so they pass through as
// raw JSON rather than being re-encoded. Trace is omitted when the decision produced
// none (a literal-expression decision, or a remote decision returning no trace).
type decisionEvaluationView struct {
	At int64 `json:"at"`
	// AtKey is At again, as a decimal string, and it is not redundant: a nanosecond
	// timestamp is past 2^53, so a browser cannot hold one as a number without
	// rounding it (1789824241612033700 parses as …3800). Every client here is a
	// browser, and the timestamp is how an evaluation is addressed — so the number is
	// for reading and arithmetic, and this is the identity to hand back.
	AtKey      string          `json:"atKey"`
	ElementID  string          `json:"elementId"`
	DecisionID string          `json:"decisionId"`
	Inputs     json.RawMessage `json:"inputs"`
	Outputs    json.RawMessage `json:"outputs"`
	Trace      json.RawMessage `json:"trace,omitempty"`
	// DecisionKey and DecisionVersion say which deployment answered and which
	// version of the decision that is — absent for an evaluation recorded before
	// the key was, and the version absent for a model bundled with the process
	// (ADR-0423).
	DecisionKey     uint64 `json:"decisionKey,omitempty"`
	DecisionVersion int32  `json:"decisionVersion,omitempty"`
}

// rawJSONOr returns s as raw JSON, or fallback when s is empty — so a view field
// declared as JSON never carries an invalid empty document.
func rawJSONOr(s, fallback string) json.RawMessage {
	if s == "" {
		return json.RawMessage(fallback)
	}
	return json.RawMessage(s)
}

// handleInstanceDecisions returns the DMN decision evaluations a process instance
// made, in evaluation order, each with its inputs, outputs, and trace (ADR-0066).
// It is the "look up after the fact how a decision was made" surface: because the
// evaluations are durable history, it works while the instance runs and after it
// has finished. An instance that evaluated no decisions (or an unknown key) yields
// an empty array, not a 404 — like the variables and data-objects endpoints, it is
// a convenience read, not an existence check. The element id is mapped to its BPMN
// diagram id via the instance's compiled process; if the definition has since been
// deleted, the id is left empty (the diagram can no longer be resolved).
func (s *Server) handleInstanceDecisions(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	out := []decisionEvaluationView{}
	var scanErr error
	s.do(func() {
		scanErr = s.store.DecisionEvaluationHistory(key, func(ts int64, _ uint64, v *model.DecisionEvaluationValue) error {
			view := decisionEvaluationView{
				At:              ts,
				AtKey:           strconv.FormatInt(ts, 10),
				DecisionID:      v.DecisionId,
				Inputs:          rawJSONOr(v.InputsJSON, "{}"),
				Outputs:         rawJSONOr(v.OutputsJSON, "{}"),
				DecisionKey:     v.DecisionKey,
				DecisionVersion: s.decisionVersionOf(v.DecisionKey, v.DecisionId),
			}
			if v.TraceJSON != "" {
				view.Trace = json.RawMessage(v.TraceJSON)
			}
			if d, ok := s.deployments[v.ProcessDefKey]; ok {
				view.ElementID = d.cp.ElementBpmnId(v.ElementId)
			}
			out = append(out, view)
			return nil
		})
	})
	if scanErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read decisions: "+scanErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// decisionGraphView answers "how was this case decided" in one read: the
// evaluation itself — what it saw, what it produced, and the trace of which rules
// fired — together with the decision requirements graph of the model that
// produced it, so an operator can be shown the decision rather than told about it.
//
// The graph is the one the *evaluation* ran against, resolved from the process
// definition the record carries, not the design-time model as it reads today. A
// decision that was re-modelled since must not redraw the case that ran under the
// old shape.
//
// Service marks a decision service, whose evaluation retains no rule trace at all
// (ADR-0398). The distinction is load-bearing for the reader: the graph and the
// values are still exact, and only the rule-level detail is missing — which is a
// different sentence from "no rules fired".
type decisionGraphView struct {
	At         int64           `json:"at"`
	AtKey      string          `json:"atKey"`
	ElementID  string          `json:"elementId,omitempty"`
	DecisionID string          `json:"decisionId"`
	ModelName  string          `json:"modelName,omitempty"`
	Service    bool            `json:"service,omitempty"`
	Inputs     json.RawMessage `json:"inputs"`
	Outputs    json.RawMessage `json:"outputs"`
	Trace      json.RawMessage `json:"trace,omitempty"`
	Nodes      []dmn.GraphNode `json:"nodes"`
	Edges      []dmn.GraphEdge `json:"edges"`
	// DecisionKey and DecisionVersion as on decisionEvaluationView.
	DecisionKey     uint64 `json:"decisionKey,omitempty"`
	DecisionVersion int32  `json:"decisionVersion,omitempty"`
}

// handleInstanceDecisionGraph serves one of an instance's decision evaluations —
// the one recorded at `at` — with the requirements graph of the decision behind
// it. It is what the Operations viewers open when a business rule task is
// double-clicked: the picture of the decision, annotated with this case's values.
//
// `at` identifies the evaluation because the record is keyed by timestamp within
// the instance and the client passes back a timestamp it was served. An unknown
// instance or timestamp is a 404 rather than an empty document: the caller asked
// for one specific evaluation, and there is no such thing as an empty one.
func (s *Server) handleInstanceDecisionGraph(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	// The path carries the timestamp as the decimal string the listing served
	// (decisionEvaluationView.AtKey), because a browser rounds a nanosecond
	// timestamp the moment it parses one as a number. Parsed back here it is exact
	// again, so the comparison below is the identity it looks like.
	at, err := strconv.ParseInt(r.PathValue("at"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid evaluation timestamp")
		return
	}
	var out *decisionGraphView
	var scanErr error
	s.do(func() {
		scanErr = s.store.DecisionEvaluationHistory(key, func(ts int64, _ uint64, v *model.DecisionEvaluationValue) error {
			if ts != at {
				return nil
			}
			view := &decisionGraphView{
				At:              ts,
				AtKey:           strconv.FormatInt(ts, 10),
				DecisionID:      v.DecisionId,
				Inputs:          rawJSONOr(v.InputsJSON, "{}"),
				Outputs:         rawJSONOr(v.OutputsJSON, "{}"),
				Nodes:           []dmn.GraphNode{},
				Edges:           []dmn.GraphEdge{},
				DecisionKey:     v.DecisionKey,
				DecisionVersion: s.decisionVersionOf(v.DecisionKey, v.DecisionId),
			}
			if v.TraceJSON != "" {
				view.Trace = json.RawMessage(v.TraceJSON)
			}
			if d, ok := s.deployments[v.ProcessDefKey]; ok {
				view.ElementID = d.cp.ElementBpmnId(v.ElementId)
			}
			// The graph of the model that answered, when the record says which one did;
			// otherwise the process's own model, as before the key was recorded.
			graphKey := v.ProcessDefKey
			if v.DecisionKey != 0 {
				graphKey = v.DecisionKey
			}
			if g, ok := s.dmnRegistry.Graph(graphKey, v.DecisionId); ok {
				view.ModelName, view.Nodes, view.Edges = g.ModelName, g.Nodes, g.Edges
			}
			view.Service = s.dmnRegistry.IsService(v.ProcessDefKey, v.DecisionId)
			out = view
			// The evaluation asked for is in hand; the rest of the instance's decision
			// history is not this read's business.
			return errListTruncated
		})
	})
	if err := unlessTruncated(scanErr); err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read decisions: "+err.Error())
		return
	}
	if out == nil {
		httpapi.Error(w, http.StatusNotFound, "no decision evaluation recorded at that time")
		return
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// errListTruncated stops a bounded list scan once the page cap is reached. It is a
// sentinel to break the scan early, not a failure.
var errListTruncated = errors.New("list page full")

// unlessTruncated maps a bounded-scan result to a real error: the page-full sentinel
// (a deliberate early stop) becomes nil, any other error passes through. It lets the
// capped list handlers report a genuine scan failure without treating truncation as one.
func unlessTruncated(err error) error {
	if errors.Is(err, errListTruncated) {
		return nil
	}
	return err
}

const (
	// maxInstanceListDefault and maxInstanceListMax bound how many active and how many
	// completed instances GET /api/v1/instances returns (each capped independently),
	// so the endpoint can never try to enrich and serialize hundreds of thousands of
	// rows — the shape that made the operations page unreachable during the reported
	// flood. Raise per request with ?limit= (up to the max); narrow to one definition
	// with ?process=. The overview reads per-definition counts from
	// /api/v1/instances/summary instead, so the cap does not skew its tallies.
	maxInstanceListDefault = 1000
	maxInstanceListMax     = 10000
)

type instanceSummaryRow struct {
	ProcessDefKey     uint64 `json:"processDefKey"`
	ProcessID         string `json:"processId"`
	Version           int32  `json:"version"`
	Active            int    `json:"active"`
	Completed         int    `json:"completed"`
	LatestCompletedAt int64  `json:"latestCompletedAt"`
}

// handleInstancesSummary returns per-definition instance counts (active and finished,
// plus the last-activity time) read from the maintained O(1) counters — one point read
// per deployed definition, no instance scan (ADR-0083, extending ADR-0080). This is
// what keeps the operations overview responsive even when a definition has hundreds of
// thousands of instances: the earlier scan-based version blocked the single-writer loop
// on every load (the reported flood), and draining active instances into the history
// only moved that cost rather than removing it.
func (s *Server) handleInstancesSummary(w http.ResponseWriter, _ *http.Request) {
	var out []instanceSummaryRow
	s.do(func() {
		out = make([]instanceSummaryRow, 0, len(s.order))
		for _, key := range s.order {
			d := s.deployments[key]
			// Each is one O(1) point read of a maintained counter (ADR-0083/0080); the
			// only failure mode is a catastrophic store error, and this is a display
			// aggregate — a counter that cannot be read is shown as 0 rather than failing
			// the whole overview.
			active, _ := s.store.DefInstanceCount(key)
			completed, _ := s.store.DefCompletedCount(key)
			lastAct, _ := s.store.DefLastActivity(key)
			out = append(out, instanceSummaryRow{
				ProcessDefKey:     key,
				ProcessID:         d.ProcessID,
				Version:           d.Version,
				Active:            active,
				Completed:         completed,
				LatestCompletedAt: lastAct,
			})
		}
	})
	httpapi.JSON(w, http.StatusOK, out)
}

type publishMessageResp struct {
	Name           string `json:"name"`
	CorrelationKey string `json:"correlationKey"`
	// TimeToLiveMs and MessageId echo what the publish asked for (ADR-0370), so a
	// sender's log shows the lifetime the server accepted.
	TimeToLiveMs int64     `json:"timeToLiveMs,omitempty"`
	MessageId    string    `json:"messageId,omitempty"`
	Stats        statsResp `json:"stats"`
}

// handlePublishMessage publishes a message by name and correlation key, with
// optional payload variables, then runs the processor to idle so any waiting
// instance advances. It correlates against open subscriptions through the engine;
// a message that matches nothing is accepted as a no-op (no buffering yet,
// ADR-0020). Body: {"name","correlationKey","variables":{…}}.
func (s *Server) handlePublishMessage(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var payload struct {
		Name           string `json:"name"`
		CorrelationKey string `json:"correlationKey"`
		// TimeToLiveMs keeps a message nothing waits for yet, for a subscription that
		// opens later (ADR-0370); 0 or absent is ADR-0020's publish, lost when unmatched.
		TimeToLiveMs int64 `json:"timeToLiveMs"`
		// MessageId makes a repeat of the same message a no-op while the first lives.
		MessageId string `json:"messageId"`
	}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &payload); err != nil {
			httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}
	if payload.Name == "" {
		httpapi.Error(w, http.StatusBadRequest, "message name is required")
		return
	}
	ttl := time.Duration(payload.TimeToLiveMs) * time.Millisecond
	switch limit := s.messageTTLLimit(); {
	case payload.TimeToLiveMs < 0:
		httpapi.Error(w, http.StatusBadRequest, "timeToLiveMs must not be negative")
		return
	case payload.TimeToLiveMs > limit.Milliseconds():
		httpapi.Error(w, http.StatusBadRequest, "timeToLiveMs is longer than the "+limit.String()+
			" this server keeps a message (--message-ttl-max); a message kept that long is a record, not a message")
		return
	case payload.MessageId != "" && ttl == 0:
		httpapi.Error(w, http.StatusBadRequest, "messageId needs a timeToLiveMs: the id is remembered for as long as its message lives")
		return
	}
	vars, err := parseStartVariables(body)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	// Which instance a message reaches is decided by correlation, possibly long after
	// this request, so a document it named could not be bound to it
	// (ADR-0543).
	if code, msg := refuseDocumentRefs(vars); code != 0 {
		httpapi.Error(w, code, msg)
		return
	}
	var (
		runErr  error
		statErr error
		stats   statsResp
	)
	var (
		driveNeeded bool
		owner       string
		action      string
		ownerErr    error
		personalVar string
		personalIn  string
	)
	s.do(func() {
		// A message a catalogue product's action starts or waits at is the order's to
		// send. A per-position product's later actions are delivered to the one
		// instance that carries a position, and reported; by name they would reach
		// whatever waits under the key they carry (ADR-0428). A per-operation
		// product's actions are start events the order enters through its start act,
		// a return or an action; by name they would start the lifecycle process
		// outside the order — a provisioning no line knows of, a return the inventory
		// never hears about (ADR-0425 §8, ADR-0429 §1).
		if owner, action, ownerErr = s.catalogOwnerOfName(payload.Name); ownerErr != nil || owner != "" {
			return
		}
		if ttl == 0 {
			s.proc.PublishMessage(payload.Name, payload.CorrelationKey, vars...)
			driveNeeded = true
			return
		}
		// A buffered message keeps its payload readable until it is delivered or expires:
		// nothing on the message path can seal a value, because the instance whose data
		// subject would key it is known only once the message correlates (ADR-0314). So a
		// message that may be buffered must not carry a value any deployed process
		// declares personal (ADR-0370, amended 2026-10-13).
		if personalVar, personalIn = s.personalDeclarationOf(vars); personalVar != "" {
			return
		}
		s.proc.PublishMessageWithTTL(payload.Name, payload.CorrelationKey, payload.MessageId, ttl, vars...)
		driveNeeded = true
	})
	switch {
	case personalVar != "":
		httpapi.Error(w, http.StatusUnprocessableEntity, "variable "+personalVar+" is declared personal by process "+personalIn+
			"; a message with a timeToLiveMs is kept readable until it is delivered or expires, so it may not carry personal data")
		return
	case ownerErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read catalogue: "+ownerErr.Error())
		return
	case owner != "":
		httpapi.Error(w, http.StatusConflict, "message "+payload.Name+" is product "+owner+
			"'s action "+action+"; the order sends it — through its start act, a return or "+
			"the action — and it is never published by name")
		return
	}
	// The handlers run off the run loop (ADR-0157 step 6), so the drive and the
	// read-back that follows it are two separate visits to the loop — and the
	// read-back's is now only long enough to take a view, not to do the counting
	// (ADR-0266).
	if driveNeeded {
		if runErr = s.drive(); runErr == nil {
			stats, statErr = s.statsOffLoop()
		}
	}
	switch {
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "publish message: "+runErr.Error())
	case statErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read stats: "+statErr.Error())
	default:
		httpapi.JSON(w, http.StatusOK, publishMessageResp{Name: payload.Name, CorrelationKey: payload.CorrelationKey,
			TimeToLiveMs: payload.TimeToLiveMs, MessageId: payload.MessageId, Stats: stats})
	}
}

// handleCancelInstance terminates a running process instance: it terminates
// every active element instance and records the instance as terminated in
// history, so it disappears from the running list and the live overlay and shows
// as "terminated" in the finished list. Useful for a stuck instance (e.g. one
// parked on a wait that will never complete). 404 if no active instance has the
// key. Returns the resulting live counts.
func (s *Server) handleCancelInstance(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	var (
		found   bool
		scanErr error
		runErr  error
		statErr error
		stats   statsResp
	)
	var driveNeeded bool
	s.do(func() {
		_, found, scanErr = s.store.ActiveProcessInstance(key)
		if scanErr != nil || !found {
			return
		}
		s.proc.CancelInstance(key)
		driveNeeded = true
	})
	// The handlers run off the run loop (ADR-0157 step 6), so the drive and the
	// read-back that follows it are two separate visits to the loop — and the
	// read-back's is now only long enough to take a view, not to do the counting
	// (ADR-0266).
	if driveNeeded {
		if runErr = s.drive(); runErr == nil {
			// The order line this instance was working, if any, settles now that its
			// end is durable (ADR-0558).
			s.settleLinesEndedBy([]uint64{key})
			stats, statErr = s.statsOffLoop()
		}
	}
	switch {
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "find instance: "+scanErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no active instance with that key")
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "cancel instance: "+runErr.Error())
	case statErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read stats: "+statErr.Error())
	default:
		httpapi.JSON(w, http.StatusOK, cancelInstanceResp{InstanceKey: key, State: "terminated", Stats: stats})
	}
}

// errCancelBatchFull stops the active-instance scan once a bulk cancel has collected
// its per-call cap of instance keys. It is a sentinel to break the scan early, not a
// failure — the handler treats it as success.
var errCancelBatchFull = errors.New("cancel batch full")

const (
	// bulkCancelBatchDefault and bulkCancelBatchMax bound how many of a definition's
	// instances one POST .../cancel-instances call terminates. The cap keeps a single
	// call from holding the single-writer run loop while it terminates a runaway
	// backlog of hundreds of thousands of instances; the caller repeats while the
	// response reports remaining=true. This is the drain path for the reported
	// /employees flood, where per-instance cancellation is infeasible.
	bulkCancelBatchDefault = 5000
	bulkCancelBatchMax     = 50000
)

// handleCancelInstancesOfProcess terminates a bounded batch of a definition's running
// instances in one call: it scans the active process instances, cancels up to the
// per-call cap that belong to the definition, and reports how many it cancelled and
// whether the cap was hit (remaining=true → call again). All work happens in one run-
// loop turn so the terminations are atomic with the scan; the cap bounds the turn.
func (s *Server) handleCancelInstancesOfProcess(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid definition key")
		return
	}
	limit := bulkCancelBatchDefault
	if q := strings.TrimSpace(r.URL.Query().Get("limit")); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n <= 0 {
			httpapi.Error(w, http.StatusBadRequest, "invalid limit (want a positive integer)")
			return
		}
		limit = n
	}
	if limit > bulkCancelBatchMax {
		limit = bulkCancelBatchMax
	}
	var (
		found     bool
		remaining bool
		keys      []uint64
		opErr     error // any scan / drive / stats failure inside the run loop
		stats     statsResp
	)
	var driveNeeded bool
	// Two phases on purpose. Selecting is a read whose cost is the *whole* active
	// family — a definition with ten instances among a hundred thousand is still a
	// hundred-thousand-row walk — so it runs off the run loop. Cancelling is a write
	// and must be on it, but it is bounded by the batch limit. An instance that
	// finishes between the two is harmless: cancelling a key that is no longer live
	// is the same no-op the explicit-keys mode already relies on.
	opErr = s.readOffLoop(func(rv *state.ReadView, defs defIndex) error {
		if _, ok := defs[key]; !ok {
			return nil
		}
		found = true
		err := rv.ActiveProcessInstances(func(k uint64, v *model.ProcessInstanceValue) error {
			if v.ProcessDefKey != key {
				return nil
			}
			keys = append(keys, k)
			if len(keys) >= limit {
				return errCancelBatchFull // stop early: this batch is full
			}
			return nil
		})
		if err != nil && !errors.Is(err, errCancelBatchFull) {
			return err
		}
		remaining = errors.Is(err, errCancelBatchFull) // hit the cap → more may remain
		return nil
	})
	if opErr == nil && found && len(keys) > 0 {
		s.do(func() {
			for _, k := range keys {
				s.proc.CancelInstance(k)
			}
		})
		driveNeeded = true
	}
	if driveNeeded {
		if opErr = s.drive(); opErr == nil {
			s.settleLinesEndedBy(keys)
			stats, opErr = s.statsOffLoop()
		}
	}
	switch {
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no deployment with that key")
	case opErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "cancel instances: "+opErr.Error())
	default:
		httpapi.JSON(w, http.StatusOK, cancelInstancesResp{DefinitionKey: key, Canceled: len(keys), Remaining: remaining, Stats: stats})
	}
}

// terminateInstancesReq selects which running instances to terminate. Exactly one
// mode is used per call: Keys picks an explicit, hand-selected set (the operator
// ticked rows); ProcessDefKey (optionally narrowed by Query) terminates every active
// instance of one definition that matches — the "select all N matching" scope. Limit
// bounds a filter-mode call the way the bulk-drain endpoint does (repeat while the
// response reports remaining=true); it is ignored in keys mode, where the request is
// already the bound.
type terminateInstancesReq struct {
	Keys          []uint64 `json:"keys"`
	ProcessDefKey uint64   `json:"processDefKey"`
	Query         string   `json:"q"`
	Limit         int      `json:"limit"`
}

// terminateInstancesResp reports what a terminate call did: how many instances it
// terminated, how many requested keys had no active instance (keys mode only), and —
// for a filter-mode call that hit its per-call cap — whether more may remain.
type terminateInstancesResp struct {
	Terminated int       `json:"terminated"`
	NotFound   int       `json:"notFound"`
	Remaining  bool      `json:"remaining"`
	Stats      statsResp `json:"stats"`
}

// handleTerminateInstances terminates a selected set of running instances in one
// call. Two mutually exclusive modes: an explicit set of instance keys, or every
// active instance of a definition matching an optional variable query. It is the
// operator's bulk-terminate surface over the instances list; single-instance cancel
// (DELETE /instances/{key}) and the per-definition drain (cancel-instances) remain
// for their narrower uses. All terminations for a call happen in one run-loop turn so
// they are atomic with the scan/lookups; filter mode's Limit bounds that turn.
func (s *Server) handleTerminateInstances(w http.ResponseWriter, r *http.Request) {
	var req terminateInstancesReq
	if !s.decodeJSONBody(w, r, &req) {
		return
	}
	switch {
	case len(req.Keys) > 0 && req.ProcessDefKey != 0:
		httpapi.Error(w, http.StatusBadRequest, "specify either keys or processDefKey, not both")
		return
	case len(req.Keys) > 0:
		s.terminateByKeys(w, req.Keys)
	case req.ProcessDefKey != 0:
		s.terminateByFilter(w, req)
	default:
		httpapi.Error(w, http.StatusBadRequest, "want keys or processDefKey")
	}
}

// terminateByKeys terminates an explicit set of instance keys. Each key is checked
// with an O(1) point lookup (not a scan over the whole active set), so a hand-picked
// terminate stays cheap even under a flood; a key with no active instance — already
// finished, or never valid — is counted as notFound rather than failing the call.
// Duplicate keys in the request are collapsed. The request body limit already bounds
// the batch (a few thousand keys at most), which keeps one call from holding the run
// loop; the unbounded "drain everything" path is filter mode, which batches with
// remaining.
func (s *Server) terminateByKeys(w http.ResponseWriter, keys []uint64) {
	uniq := make(map[uint64]struct{}, len(keys))
	for _, k := range keys {
		uniq[k] = struct{}{}
	}
	var (
		terminated int
		opErr      error
		stats      statsResp
	)
	var (
		driveNeeded bool
		active      []uint64
	)
	s.do(func() {
		active = make([]uint64, 0, len(uniq))
		for k := range uniq {
			v, ok, err := s.store.ProcessInstance(k)
			if err != nil {
				opErr = err
				return
			}
			// Only a record in the active keyspace (State PIActive) is terminable; a
			// key found only in history is already finished → notFound.
			if ok && v.State == model.PIActive {
				active = append(active, k)
			}
		}
		for _, k := range active {
			s.proc.CancelInstance(k)
		}
		terminated = len(active)
		driveNeeded = true
	})
	if driveNeeded {
		if opErr = s.drive(); opErr == nil {
			s.settleLinesEndedBy(active)
			stats, opErr = s.statsOffLoop()
		}
	}
	if opErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "terminate instances: "+opErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, terminateInstancesResp{
		Terminated: terminated,
		NotFound:   len(uniq) - terminated,
		Stats:      stats,
	})
}

// terminateByFilter terminates every active instance of one definition that matches
// the request's optional variable query, up to a per-call cap. A blank query matches
// all of the definition's active instances. Like the bulk-drain endpoint it reports
// remaining=true when the cap was hit, so the caller repeats until it clears.
func (s *Server) terminateByFilter(w http.ResponseWriter, req terminateInstancesReq) {
	limit := bulkCancelBatchDefault
	if req.Limit != 0 {
		if req.Limit < 0 {
			httpapi.Error(w, http.StatusBadRequest, "invalid limit (want a positive integer)")
			return
		}
		limit = req.Limit
	}
	if limit > bulkCancelBatchMax {
		limit = bulkCancelBatchMax
	}
	// A blank query matches every active instance of the definition; otherwise only
	// those with a variable satisfying it (same matcher as the instances search).
	pred, hasQuery := parseVarQuery(req.Query)
	var (
		found     bool
		remaining bool
		keys      []uint64
		opErr     error
		stats     statsResp
	)
	var driveNeeded bool
	// Selecting runs off the run loop and terminating on it — see the same split in
	// [Server.handleCancelInstancesOfProcess]. With a query this read is the heavier
	// of the two by far: it reads every candidate's variables, which is the instances
	// search's cost with a definition filter in front of it.
	opErr = s.readOffLoop(func(rv *state.ReadView, defs defIndex) error {
		if _, ok := defs[req.ProcessDefKey]; !ok {
			return nil
		}
		found = true
		err := rv.ActiveProcessInstances(func(k uint64, v *model.ProcessInstanceValue) error {
			if v.ProcessDefKey != req.ProcessDefKey {
				return nil
			}
			if hasQuery {
				matched := false
				if verr := rv.VariablesOfScope(k, func(vv *model.VariableValue) error {
					if pred.match(toVariableView(vv)) {
						matched = true
					}
					return nil
				}); verr != nil {
					return verr
				}
				if !matched {
					return nil
				}
			}
			keys = append(keys, k)
			if len(keys) >= limit {
				return errCancelBatchFull // batch full: more may match, stop here
			}
			return nil
		})
		if err != nil && !errors.Is(err, errCancelBatchFull) {
			return err
		}
		remaining = errors.Is(err, errCancelBatchFull)
		return nil
	})
	if opErr == nil && found && len(keys) > 0 {
		s.do(func() {
			for _, k := range keys {
				s.proc.CancelInstance(k)
			}
		})
		driveNeeded = true
	}
	if driveNeeded {
		if opErr = s.drive(); opErr == nil {
			s.settleLinesEndedBy(keys)
			stats, opErr = s.statsOffLoop()
		}
	}
	switch {
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no deployment with that key")
	case opErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "terminate instances: "+opErr.Error())
	default:
		httpapi.JSON(w, http.StatusOK, terminateInstancesResp{
			Terminated: len(keys),
			Remaining:  remaining,
			Stats:      stats,
		})
	}
}

// --- user tasks (ADR-0028) ---

// jobResp is one activatable job an instance is parked on: its key (what
// /jobs/{key}/complete takes), the instance and definition it belongs to, the BPMN
// element it sits on, and its interned job type. It is the read side of the
// operator complete/fail affordance.
type jobResp struct {
	Key                uint64 `json:"key"`
	ProcessInstanceKey uint64 `json:"processInstanceKey"`
	ProcessDefKey      uint64 `json:"processDefKey,omitempty"`
	ElementID          string `json:"elementId,omitempty"`
	JobType            string `json:"jobType,omitempty"`
	Retries            int32  `json:"retries"`
}

// jobTypeName turns the job-type index on a job record back into the name an
// operator authored. The engine-wide table is authoritative: since job types are
// resolved at deploy (ADR-0007/0157) every job created from then on carries an
// index that means the same thing across definitions.
//
// The fallback is for a job written *before* that table existed, whose index was
// interned per process and is only meaningful against its own string table. Such
// a job can still be read out under the wrong name if its local index happens to
// collide with a registered one — it is why the jobs already in state need a
// migration, which lands with the type-keyed pull that makes it observable.
func (s *Server) jobTypeName(cp *compiler.CompiledProcess, jobType int32) string {
	if name, ok := s.jobTypes.Name(jobType); ok {
		return name
	}
	return cp.Intern(jobType)
}

// handleListInstanceJobs lists the activatable jobs one instance is parked on,
// regardless of type — the read side of POST /jobs/{key}/complete. It mirrors
// handleListTasks but is scoped to one instance and not limited to user tasks, so
// a client that only speaks HTTP can discover the job keys of parked service tasks
// and finish them by hand.
//
// It walks the instance's own element index and asks the element→job reverse index
// for each token, so it costs the instance's live token count rather than the
// server's whole job population. That count is not small by construction — one
// multi-instance activity alone may hold limits.Iterations tokens — so the walk
// runs off the run loop (readOffLoop). Only the job-type names need the loop — the
// registry that holds them is loop-owned and has no lock — so they are resolved
// afterwards in one short dispatch that does a map lookup per row found.
func (s *Server) handleListInstanceJobs(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid instance key")
		return
	}
	jobs := []jobResp{}
	// The job-type index of each row and the compiled process its name falls back to,
	// kept beside the rows until the names are resolved on the loop. A row whose
	// definition is not deployed carries no cp and stays unnamed.
	type jobTypeRef struct {
		cp      *compiler.CompiledProcess
		jobType int32
	}
	var refs []jobTypeRef
	scanErr := s.readOffLoop(func(rv *state.ReadView, defs defIndex) error {
		return rv.ElementInstancesOfProcess(key, func(elKey uint64) error {
			jobKey, ok, err := rv.JobOfElement(elKey)
			if err != nil || !ok {
				return err // no job on this element (or a read error)
			}
			jv, ok, err := rv.GetJob(jobKey)
			if err != nil || !ok {
				return err
			}
			// Activatable exactly as a worker's pull sees it: a leased, backing-off or
			// incident-parked job is off the index, and so off this list.
			if on, err := rv.JobActivatable(jv.JobType, jobKey); err != nil || !on {
				return err
			}
			jr := jobResp{Key: jobKey, ProcessInstanceKey: jv.ProcessInstanceKey, Retries: jv.Retries}
			ref := jobTypeRef{jobType: jv.JobType}
			if ei, ok, err := rv.GetElementInstance(elKey); err == nil && ok {
				jr.ProcessDefKey = ei.ProcessDefKey
				if d, dok := defs[ei.ProcessDefKey]; dok && d.cp != nil {
					ref.cp = d.cp
					jr.ElementID = d.cp.ElementBpmnId(ei.ElementId)
				}
			}
			jobs = append(jobs, jr)
			refs = append(refs, ref)
			return nil
		})
	})
	if scanErr == nil && len(jobs) > 0 {
		resolved := false
		s.do(func() {
			for i, ref := range refs {
				if ref.cp != nil {
					jobs[i].JobType = s.jobTypeName(ref.cp, ref.jobType)
				}
			}
			resolved = true
		})
		if !resolved {
			scanErr = errLoopClosing
		}
	}
	switch {
	case errors.Is(scanErr, errLoopClosing):
		httpapi.Error(w, http.StatusServiceUnavailable, scanErr.Error())
		return
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "list jobs: "+scanErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, jobs)
}

type taskResp struct {
	Key                uint64 `json:"key"`
	ProcessInstanceKey uint64 `json:"processInstanceKey"`
	// ElementInstanceKey scopes the task's own variables — its input-mapped fields
	// live here, so the Tasks app pre-fills a bound form by reading this scope's
	// variables rather than the process root (ADR-0084 Slice 4).
	ElementInstanceKey uint64 `json:"elementInstanceKey,omitempty"`
	ProcessDefKey      uint64 `json:"processDefKey,omitempty"`
	ProcessID          string `json:"processId,omitempty"`
	ElementID          string `json:"elementId,omitempty"`
	Name               string `json:"name,omitempty"`
	// Documentation is the element's <bpmn:documentation> — the work instruction the
	// modeler wrote for whoever picks the task up (ADR-0025). Design-time metadata: the
	// engine never reads it, the Tasks app shows it above the form.
	Documentation   string `json:"documentation,omitempty"`
	Assignee        string `json:"assignee,omitempty"`
	CandidateGroups string `json:"candidateGroups,omitempty"`
	FormID          string `json:"formId,omitempty"`
	// Priority is the task's importance from the model (default 50); the inbox
	// sorts by it. DueDate is the absolute due instant in Unix milliseconds, or 0
	// when the task has no due date (ADR-0091).
	Priority int32 `json:"priority"`
	DueDate  int64 `json:"dueDate,omitempty"`
	// Lane is the organizational lane the task's element is drawn in (ADR-0121), leaf name
	// for a flat model; LanePath is the outermost-to-leaf path for a nested lane. Both empty
	// when the task is in no lane. Metadata only — the Tasks app groups/labels by it.
	Lane     string   `json:"lane,omitempty"`
	LanePath []string `json:"lanePath,omitempty"`
	// CreatedAt is when the task was opened, in Unix milliseconds: the job's own
	// creation stamp, or for a job written before it carried one, the activation of the
	// element it waits on. Omitted when neither is known.
	CreatedAt int64 `json:"createdAt,omitempty"`
	// Content is what the task is about, as the short text values of the fields its
	// form asks for (a recipient's id, an order, an address), so the inbox can find a
	// task by what is in it and not only by what it is called. A task without a form
	// has none. Only filled when the caller asks for it with ?content=1, because it
	// costs a variable and a form read per row (see taskContent).
	Content []string `json:"content,omitempty"`
	// WizardScopeKey is the sitting this task is a step of — the element instance of
	// its wizard subprocess — and Wizard that wizard's kind, "internal" or "public"
	// (ADR-0449). Both are empty for a task in no wizard.
	WizardScopeKey uint64 `json:"wizardScopeKey,omitempty"`
	Wizard         string `json:"wizard,omitempty"`
}

// handleListTasks lists open user tasks — activatable jobs of the reserved
// user-task type. Each entry carries the task's key, the instance it belongs to,
// and the element's assignment metadata from the compiled process.
// maxTaskListDefault and maxTaskListMax bound how many user tasks GET /api/v1/tasks
// returns per call, so the inbox loads even when a definition has parked hundreds of
// thousands of instances on a user task (the reported flood): the scan stops at the
// cap instead of enriching and shipping every job. Raise per request with ?limit= (up
// to the max); a capped page says so in the response's `truncated`.
const (
	maxTaskListDefault = 500
	maxTaskListMax     = 5000
)

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := maxTaskListDefault
	if v := strings.TrimSpace(q.Get("limit")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			httpapi.Error(w, http.StatusBadRequest, "invalid limit (want a positive integer)")
			return
		}
		limit = n
	}
	if limit > maxTaskListMax {
		limit = maxTaskListMax
	}

	// ?processInstance= scopes the list to one instance's open user tasks, resolved
	// through that instance's own element index rather than the global activatable
	// scan — so a small embedded client (the order-to-cash demo, which asks only for
	// its own instance's task) always finds it, even when a flood has pushed that
	// task past the global page cap.
	// A credential that states a reach of projects lists the tasks of those projects'
	// processes and no others, on every one of the paths below (ADR-0512 §2).
	inReach := s.taskProjectFilter(r)

	if v := strings.TrimSpace(q.Get("processInstance")); v != "" {
		s.listTasksForInstance(w, taskfolder.Viewer(r), v, limit, inReach)
		return
	}

	// ?before= is the newest-first pagination cursor: the job key handed back as
	// `nextCursor` on the previous (truncated) page. Absent, the scan starts from the
	// newest task.
	var before uint64
	if v := strings.TrimSpace(q.Get("before")); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			httpapi.Error(w, http.StatusBadRequest, "invalid before cursor (want a job key)")
			return
		}
		before = n
	}

	// ?folder= scopes the list to one saved folder's rule
	// (ADR-0268). It is answered off the run loop,
	// because a filtered page has to keep scanning past the tasks the rule rejects
	// and that walk grows with the open-task population, unlike the capped page
	// below.
	if id := folderQuery(r); id != "" {
		s.listTasksForFolder(w, r, id, limit, before, inReach)
		return
	}

	// A viewer who does not see every task gets the same page with what is not
	// theirs skipped (see [Server.taskVisibleTo]). That walk grows with the tasks it
	// skips, so it runs off the loop like a folder does. A page asked for its content
	// goes the same way whoever asks: each row's content reads the variables at its
	// scope and the form that allows them, which is disk work the writer must not
	// wait on. Operators and administrators keep the loop-bound page below for the
	// plain rows.
	if viewer := taskfolder.Viewer(r); wantsTaskContent(r) || (s.authEnabled && !viewer.SeesAll) || inReach != nil {
		s.listVisibleTasks(w, viewer, limit, before, wantsTaskContent(r), inReach)
		return
	}

	tasks := []taskResp{}
	truncated := false
	var nextCursor uint64
	var scanErr error
	s.do(func() {
		// Newest-first so a capped page shows the most recently created tasks — the
		// ones a just-started instance is parked on — instead of the oldest backlog
		// that a flood would otherwise pin to the front forever.
		err := s.store.ActivatableJobsDesc(compiler.UserTaskJobTypeIndex, before, func(jobKey uint64) error {
			if len(tasks) >= limit {
				truncated = true
				return errListTruncated // page full: stop before enriching more jobs
			}
			jv, ok, err := s.store.GetJob(jobKey)
			if err != nil || !ok {
				return err
			}
			tr := s.enrichTask(jobKey, jv)
			tasks = append(tasks, tr)
			nextCursor = jobKey // desc scan: the last kept key is the smallest on the page
			return nil
		})
		scanErr = unlessTruncated(err)
	})
	if scanErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "list tasks: "+scanErr.Error())
		return
	}
	// The page and its cap in one object
	// (ADR-0378). The cap used to ride in
	// X-Tasks-Truncated, which a caller had to know to read: the console's own sidebar
	// did not, and counted the rows of this page as the size of the inbox.
	//
	// The total is a floor on a capped page, and deliberately: counting every open task
	// is the folder-count walk, measured at ~108 ms against ~1.6 ms for serving this
	// page at 6 000 instances. GET /api/v1/task-folders/counts is the endpoint that
	// pays for it, and the one to ask when the number itself is what you need.
	page := httpapi.PageOf(tasks, truncated)
	if truncated {
		page = page.WithCursor(strconv.FormatUint(nextCursor, 10))
	}
	httpapi.JSON(w, http.StatusOK, page)
}

// listTasksForInstance writes one process instance's open user tasks, resolved
// through that instance's own element index (bounded by the instance's size) rather
// than the global activatable scan. This keeps a client that only cares about its
// own instance — the order-to-cash demo — working under a flood that has pushed that
// instance's task past the global /tasks page cap.
func (s *Server) listTasksForInstance(w http.ResponseWriter, viewer taskfolder.User, raw string, limit int, inReach func(uint64) bool) {
	instKey, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid processInstance (want an instance key)")
		return
	}
	tasks := []taskResp{}
	truncated := false
	var scanErr error
	s.do(func() {
		err := s.store.ElementInstancesOfProcess(instKey, func(elKey uint64) error {
			if len(tasks) >= limit {
				truncated = true
				return errListTruncated
			}
			jobKey, ok, err := s.store.JobOfElement(elKey)
			if err != nil || !ok {
				return err // no job on this element (or a read error)
			}
			jv, ok, err := s.store.GetJob(jobKey)
			if err != nil || !ok {
				return err
			}
			// Only open (activatable) user tasks — the same rows the global list
			// returns. Retries == 0 means the job is parked behind an incident.
			if jv.JobType != compiler.UserTaskJobTypeIndex || jv.Retries <= 0 {
				return nil
			}
			if tr := s.enrichTask(jobKey, jv); s.taskVisibleTo(viewer, tr) && taskInReach(inReach, tr) {
				tasks = append(tasks, tr)
			}
			return nil
		})
		scanErr = unlessTruncated(err)
	})
	if scanErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "list tasks: "+scanErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, httpapi.PageOf(tasks, truncated))
}

// enrichTask turns a user-task job into the response row the inbox and the
// single-task lookup both return: the job's key and instance, plus the element's
// name, documentation, assignment metadata, form, priority and due date from the
// compiled process.
// It is the one place that shape is built, so the list and the by-key fetch can never
// drift. Callers run it inside s.do (it reads the store and the deployments map).
func (s *Server) enrichTask(jobKey uint64, jv *model.JobValue) taskResp {
	return enrichTaskWith(s.store, s.deploymentMeta, jobKey, jv)
}

// enrichTaskWith is the enrichment itself, over whichever reader and deployment
// lookup the caller holds: the loop-owned store and registry for the listing
// above, an off-loop snapshot and its copy of the registry for a folder scan
// (taskfolders.go). One walk, two callers — the alternative was a second copy of
// it that would drift the first time either was touched.
func enrichTaskWith(r elementReader, def taskDefLookup, jobKey uint64, jv *model.JobValue) taskResp {
	tr := taskResp{
		Key:                jobKey,
		ProcessInstanceKey: jv.ProcessInstanceKey,
		ElementInstanceKey: jv.ElementInstanceKey,
		CreatedAt:          jv.CreatedAt / int64(time.Millisecond),
	}
	if tr.CreatedAt == 0 {
		tr.CreatedAt = activatedAt(r, jv) / int64(time.Millisecond)
	}
	if ei, ok, err := r.GetElementInstance(jv.ElementInstanceKey); err == nil && ok {
		tr.ProcessDefKey = ei.ProcessDefKey
		if processID, _, cp, dok := def(ei.ProcessDefKey); dok {
			tr.ProcessID = processID
			// A deployment whose compiled model is not loaded still names its process;
			// everything below reads the model, so it stops here rather than at a nil
			// dereference. On the loop that cannot happen, but an off-loop scan reads a
			// copy of the registry where it can (see defMeta).
			if cp == nil {
				return tr
			}
			tr.ElementID = cp.ElementBpmnId(ei.ElementId)
			// The organizational lane the task is drawn in (ADR-0121) — metadata for
			// grouping in the inbox: the leaf name plus the outermost-to-leaf path.
			if path := cp.LanePath(ei.ElementId); len(path) > 0 {
				tr.Lane = path[len(path)-1]
				tr.LanePath = path
			}
			if n := cp.Node(ei.ElementId); n.Type == compiler.TypeUserTask {
				detail := cp.UserTask(n.Detail)
				tr.Name = cp.Intern(detail.Name)
				// What the task is actually asking the person to do, if the modeler
				// wrote it down (ADR-0025).
				tr.Documentation = cp.ElementDocumentation(ei.ElementId)
				// Both halves of the assignment are the job's runtime values: the
				// assignee because claim and unclaim rewrite it (ADR-0042), the
				// candidate groups because a model may name them with an expression
				// and what it evaluated to belongs to this instance
				// (ADR-0318). The model's own value
				// is the fallback for a job written before the job carried them.
				tr.Assignee = jv.Assignee
				if tr.CandidateGroups = jv.CandidateGroups; tr.CandidateGroups == "" {
					tr.CandidateGroups = cp.Intern(detail.CandidateGroups)
				}
				tr.FormID = cp.Intern(detail.FormId)
				tr.Priority = detail.Priority
				// The due date is frozen on the job as an absolute instant
				// (nanoseconds); expose it as Unix ms for the browser.
				if jv.Deadline != 0 {
					tr.DueDate = jv.Deadline / int64(time.Millisecond)
				}
			}
			// The sitting the task is a step of (ADR-0449). Only a task the compiled
			// graph puts inside a wizard pays for the walk; a sitting that cannot be
			// read leaves the row as a plain task.
			if w := cp.EnclosingWizard(ei.ElementId); w >= 0 {
				if scope, err := enclosingWizardInstance(r, cp, ei); err == nil && scope != 0 {
					tr.WizardScopeKey, tr.Wizard = scope, cp.Wizard(w).String()
				}
			}
		}
	}
	return tr
}

// handleGetTask returns one open user task by its job key, enriched the same way as a
// list row. It is what keeps a deep link (…/tasks/t/{key}, e.g. from the Operations
// live view) working when the task falls outside the capped task-list page during a
// flood: the client fetches the one task directly instead of scanning a bounded list
// for it. 404 if no open job has that key (never existed, or already completed).
func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid task key")
		return
	}
	viewer := taskfolder.Viewer(r)
	reach := taskReachOf(r)
	// A connected system is told a task that ended from one it may not see
	// (ADR-0512 §2); every other caller is answered as before.
	_, isSystem := s.systemGrantOf(r)
	var (
		task  taskResp
		found bool
		ended *taskEnded
		opErr error
	)
	s.do(func() {
		jv, ok, err := s.store.GetJob(key)
		if err != nil {
			opErr = err
			return
		}
		// A completed or unknown job leaves found=false → 404. Only genuine user-task
		// jobs are addressable here; anything else (a service-task job) is treated as
		// absent so this stays the inbox's read side, not a generic job peek.
		if !ok || jv.JobType != compiler.UserTaskJobTypeIndex {
			if !ok && isSystem {
				ended, opErr = s.endedTaskFor(viewer, reach, key)
			}
			return
		}
		// A task the viewer may not see answers exactly as an absent one does: the
		// by-key read must not be a way round the list's filter — nor a reach's.
		if tr := s.enrichTask(key, jv); s.taskVisibleTo(viewer, tr) && s.inProjectsOnLoop(reach, tr.ProcessDefKey) {
			found = true
			task = tr
		}
	})
	switch {
	case opErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "get task: "+opErr.Error())
	case ended != nil:
		httpapi.JSON(w, http.StatusGone, ended)
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no open task with that key")
	default:
		httpapi.JSON(w, http.StatusOK, task)
	}
}

// handleCompleteTask completes a user task by its job key: it feeds the job
// completion back to the processor (the same path a service-task worker uses)
// and drives any jobs that unblocked (e.g. a business rule task the completion
// flowed into) to idle. 404 if the job doesn't exist or is already completed.
// handleFailJob applies a worker's failure report for a job (ADR-0061): the body
// carries the remaining retries and a message. With retries > 0 the job is retried;
// with none an incident is raised on its element. 404 if the job doesn't exist.
func (s *Server) handleFailJob(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid job key")
		return
	}
	var req failJobReq
	if !s.decodeJSONBody(w, r, &req) {
		return
	}
	principal := httpapi.PrincipalFrom(r.Context())
	var (
		found     bool
		notHolder bool
		refused   string
		runErr    error
	)
	s.do(func() {
		jv, ok, err := s.store.GetJob(key)
		if err != nil || !ok {
			return
		}
		found = true
		worker := strings.TrimSpace(req.Worker)
		if refused = s.instanceRefusesJob(principal, worker, jv); refused != "" {
			return
		}
		if worker != "" && !holdsLease(jv, worker, req.LeaseToken) {
			notHolder = true
			return
		}
		if worker != "" {
			// The breaker hears it before the command that records it, while the job
			// is still readable, and only for a *worker's* report: an operator failing
			// a job by hand is not evidence about a target (ADR-0340). A rejection is
			// evidence the target answers, and is told as such (amended 2026-11-11).
			switch {
			case !req.Rejected:
				s.breakers.failed(s.breakerTargetOfJob(jv), key, jv.ProcessInstanceKey, req.Message)
			case s.breakers.tracking(jv.JobType):
				s.breakers.succeeded(s.breakerTargetOfJob(jv))
			}
		}
		s.proc.FailJob(key, req.Retries, req.Message, req.RetryBackoff*int64(time.Millisecond))
		if worker != "" {
			if name, ok := s.jobTypes.Name(jv.JobType); ok {
				s.workers.failed(worker, name)
			}
			// The worker's own message, on the row for this job. Without it a
			// failure that still has retries left says nothing anywhere: no
			// incident is raised until they run out.
			s.workers.recordOutcome(worker, key, jobRunFailed, req.Message, req.Retries, nil)
		}
	})
	// Drive the jobs this command unblocked OUTSIDE the run loop: the handlers are
	// where a worker's outbound call happens, and holding the single writer for
	// its duration is the stall ADR-0157 step 6 removes.
	if runErr == nil {
		runErr = s.drive()
	}
	switch {
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "fail job: "+runErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no job with that key")
	case refused != "":
		refuseInstance(w, r, refused)
	case notHolder:
		httpapi.Error(w, http.StatusConflict,
			"worker "+strconv.Quote(strings.TrimSpace(req.Worker))+" does not hold this job's current lease; it may have elapsed and been taken by another worker")
	default:
		httpapi.JSON(w, http.StatusOK, map[string]any{"jobKey": key})
	}
}

// throwJobErrorReq is the body of POST /api/v1/jobs/{key}/error (ADR-0089).
type throwJobErrorReq struct {
	// ErrorCode is what an error boundary or error event subprocess matches on.
	ErrorCode string `json:"errorCode"`
	// ErrorMessage is the worker's own account of the error. Nothing reads it while a
	// handler catches the error; when nothing does, it follows the code on the incident.
	ErrorMessage string `json:"errorMessage"`
	// Worker and LeaseToken are the protocol path, fenced exactly as a completion or a
	// failure is (ADR-0007): only the holder of the job's current lease may throw.
	Worker     string `json:"worker"`
	LeaseToken uint64 `json:"leaseToken"`
	// Reason is the operator path: throwing by hand forces the error flow the engine
	// did not take on its own, so it is required and recorded like a completion by hand
	// (ADR-0159).
	Reason string `json:"reason"`
}

// handleThrowJobError ends a job with a BPMN error instead of a result (ADR-0089): a
// matching error boundary or error event subprocess catches it and the instance takes
// the error path; with none in reach the job is kept under an incident, and resolving
// that incident retries the job. It is the third answer a worker can give beside
// complete and fail, and it takes the same two doors complete does — the lease-holding
// worker, or an operator with a reason.
//
// A thrown error says nothing about whether the target behind the job is healthy: the
// worker may have reached it and been told no, or decided before ever calling it. So
// unlike a completion or a failure it neither closes nor feeds a circuit breaker
// (ADR-0340).
func (s *Server) handleThrowJobError(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid job key")
		return
	}
	var req throwJobErrorReq
	if !s.decodeJSONBody(w, r, &req) {
		return
	}
	code := strings.TrimSpace(req.ErrorCode)
	if code == "" {
		httpapi.Error(w, http.StatusBadRequest, "errorCode is required: it is what an error boundary or error event subprocess catches")
		return
	}
	worker := strings.TrimSpace(req.Worker)
	reason := strings.TrimSpace(req.Reason)
	if worker == "" && reason == "" {
		httpapi.Error(w, http.StatusBadRequest, "reason is required: throwing a job's error by hand is an operator intervention and is recorded with who did it and why")
		return
	}
	if worker != "" && req.LeaseToken == 0 {
		httpapi.Error(w, http.StatusBadRequest, "leaseToken is required when throwing as a worker; it is returned by the activation that leased the job")
		return
	}
	message := strings.TrimSpace(req.ErrorMessage)
	principal := httpapi.PrincipalFrom(r.Context())
	actor := ""
	if principal != nil {
		actor = principal.Username
	}
	var (
		found     bool
		notHolder bool
		refused   string
		runErr    error
	)
	s.do(func() {
		jv, ok, err := s.store.GetJob(key)
		if err != nil || !ok {
			return
		}
		found = true
		if refused = s.instanceRefusesJob(principal, worker, jv); refused != "" {
			return
		}
		if worker == "" {
			s.proc.ThrowJobErrorManually(key, code, message, actor, reason)
			return
		}
		if !holdsLease(jv, worker, req.LeaseToken) {
			notHolder = true
			return
		}
		s.proc.ThrowJobErrorWithMessage(key, code, message)
		// What the worker sent back, on the row its lease opened: the code first, since
		// that is what decided where the instance went.
		said := code
		if message != "" {
			said += ": " + message
		}
		s.workers.recordOutcome(worker, key, jobRunErrorThrown, said, jv.Retries, nil)
	})
	// Drive the jobs this command unblocked OUTSIDE the run loop: the handlers are
	// where a worker's outbound call happens, and holding the single writer for
	// its duration is the stall ADR-0157 step 6 removes.
	if runErr == nil {
		runErr = s.drive()
	}
	switch {
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "throw job error: "+runErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no job with that key")
	case refused != "":
		refuseInstance(w, r, refused)
	case notHolder:
		httpapi.Error(w, http.StatusConflict,
			"worker "+strconv.Quote(worker)+" does not hold this job's current lease; it may have elapsed and been taken by another worker. Lease it again, or throw as an operator with a reason")
	default:
		httpapi.JSON(w, http.StatusOK, map[string]any{"jobKey": key})
	}
}

// handleCompleteJob is the operator/manual counterpart to handleFailJob: it
// completes an activatable job by key, optionally writing the outputs a worker
// would have produced as {"variables": {...}} into the instance scope, then
// drives any jobs that unblocked. It runs the same processor path a service-task
// worker's CompleteJob takes, so it works for any job type. 404 if the job
// doesn't exist or is already completed.
//
// It has two doors. A worker completes a job it holds by presenting its id and
// the lease token its activation returned, fenced by holdsLease (ADR-0007). An
// operator completes a parked job by hand — when the external work was carried out
// out of band — and has to give a reason, which is recorded for audit (ADR-0159).
// Discovering the job key is out of scope here — that comes from runtime
// inspection.
//
// Because a person is forcing a step the engine would not have taken on its own, the
// body must carry a "reason" and the completion is recorded as an operator action —
// who, when, on which element, and why — in append-only audit history that the
// instance timeline and the replay surface (ADR-0159). A blank or missing reason is a
// 400: an unexplained manual completion is exactly what this route must not allow.
// decisionFromReport turns a worker's account of a central decision into the durable
// record the completion folds, or nil when there is nothing to fold.
//
// The division is the point. What the worker is believed about is the *evaluation*:
// which decision it asked for, the inputs it was handed, the outputs it got back and
// the service's trace. What it is not believed about is *which task this was* — the
// process, the element and the instance are read from the leased job, so a report
// cannot attach itself to a different element than the one whose lease it holds.
//
// A report on a job that is not a business rule task is dropped rather than refused:
// the completion is still valid and the variables still land. Refusing would turn a
// worker sending a field the engine does not want into a failed job, which is a worse
// answer than ignoring it.
//
// Runs inside the run loop (it reads the store), like its caller.
func (s *Server) decisionFromReport(jv *model.JobValue, rep *struct {
	DecisionID string         `json:"decisionId"`
	Inputs     map[string]any `json:"inputs"`
	Outputs    map[string]any `json:"outputs"`
	Trace      string         `json:"trace"`
}) *model.DecisionEvaluationValue {
	if rep == nil || strings.TrimSpace(rep.DecisionID) == "" {
		return nil
	}
	if !isBusinessRuleJobType(jv.JobType) {
		return nil
	}
	ei, ok, err := s.store.GetElementInstance(jv.ElementInstanceKey)
	if err != nil || !ok {
		return nil
	}
	d := s.deployments[ei.ProcessDefKey]
	if d == nil || d.cp == nil {
		return nil
	}
	return &model.DecisionEvaluationValue{
		ProcessInstanceKey: ei.ProcessInstanceKey,
		ElementInstanceKey: jv.ElementInstanceKey,
		ProcessDefKey:      d.cp.Key,
		ElementId:          ei.ElementId,
		DecisionId:         strings.TrimSpace(rep.DecisionID),
		InputsJSON:         dmn.JSONObject(rep.Inputs),
		OutputsJSON:        dmn.JSONObject(rep.Outputs),
		TraceJSON:          rep.Trace,
	}
}

// isBusinessRuleJobType reports whether a job type is one a decision evaluation may
// be reported for: the local DMN type and the central temis type are the only two
// element kinds that evaluate a decision at all.
func isBusinessRuleJobType(jobType int32) bool {
	return jobType == compiler.DMNJobTypeIndex || jobType == compiler.TemisDecisionJobTypeIndex
}

// toolCallReport is a worker's account of one tool an agent chose for the next round,
// as it arrives on a completion body (ADR-0254). It is [worker.ToolCallReport] spelled
// out on the receiving side, the way the decision report above is.
type toolCallReport struct {
	Tool      string         `json:"tool"`
	CallId    string         `json:"callId"`
	Arguments map[string]any `json:"arguments"`
}

// parseToolCallReports reads {"toolCalls": [...]} out of a completion body.
//
// It is a second pass over the same bytes for the same reason parseStartVariables is
// one: the arguments become variables, and a number that went through the ordinary
// unmarshal would already have lost its exact textual form to float64. FEEL's decimal
// semantics (ADR-0037) are decided here, not later.
//
// A body without the field yields nothing, which is what every other kind's worker
// sends.
func parseToolCallReports(body []byte) ([]toolCallReport, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, nil
	}
	var payload struct {
		ToolCalls []toolCallReport `json:"toolCalls"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("invalid JSON body: %v", err)
	}
	return payload.ToolCalls, nil
}

// toolCallsFromReport turns a worker's account of what an agent chose next into the
// tool calls the completion command carries, or nil when there is nothing to fold.
//
// Three of its rules are decisionFromReport's, verbatim, because they are rules about
// what a worker is believed about rather than about decisions:
//
//   - Which container this is comes from the leased job, never from the report. There
//     is nothing to stamp here — the engine reads the container off the job key when it
//     folds — which is the point: the report has no way to name a different one.
//   - A report on a job that is not an agent round is dropped, not refused. The
//     completion is still valid and the variables still land; refusing would turn a
//     worker sending a field the engine does not want into a failed job.
//   - An empty report folds nothing. For an agent that is not a missing answer, it is
//     the answer: no calls means the run is finished, and the container completes
//     through the ordinary path.
//
// The fourth is this record's own, and it is why nothing below resolves a name:
// **arguments are believed, names are checked.** A tool call does not describe work
// that happened, it causes work to happen — so the name goes to driveAgentRound as the
// model said it, and *that* is where it is resolved against the container's compiled
// tool index (ADR-0253). A name the container does not offer raises an incident naming
// what is on offer, exactly as it does in process. Dropping an unknown name here
// instead would be worse than the incident: the agent would believe it took a step
// that never happened.
func toolCallsFromReport(jv *model.JobValue, reps []toolCallReport) ([]model.ToolCall, error) {
	if len(reps) == 0 || jv.JobType != compiler.AgentJobTypeIndex {
		return nil, nil
	}
	out := make([]model.ToolCall, 0, len(reps))
	for _, rep := range reps {
		args, err := startVarsFromMap(rep.Arguments)
		if err != nil {
			return nil, fmt.Errorf("tool call %q: %v", rep.Tool, err)
		}
		// A tool's arguments are a model's, handed to a tool; a document reference among
		// them would name a file nothing binds to anything.
		if code, msg := refuseDocumentRefs(args); code != 0 {
			return nil, fmt.Errorf("tool call %q: %s", rep.Tool, msg)
		}
		out = append(out, model.ToolCall{
			Tool:      strings.TrimSpace(rep.Tool),
			CallId:    strings.TrimSpace(rep.CallId),
			Arguments: args,
		})
	}
	return out, nil
}

func (s *Server) handleCompleteJob(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid job key")
		return
	}
	// Variables are parsed (and rejected on bad JSON) before the job is looked
	// up, so a malformed body is a 400 regardless of whether the key exists —
	// matching handleCompleteTask. An empty body completes with no variables.
	body, err := io.ReadAll(httpapi.LimitBody(w, r, s.budgets().ModelUpload))
	if err != nil {
		if httpapi.BodyTooLarge(w, err) {
			return
		}
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	vars, err := parseStartVariables(body)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	// A worker's result may name a document; the worker (or operator) must be one who
	// may use it, and it is bound to the job's instance once the completion is durable
	// (ADR-0543).
	docIDs, code, msg := s.checkDocumentRefs(r, vars)
	if code != 0 {
		httpapi.Error(w, code, msg)
		return
	}
	// A worker result landing a job's output is one of the two edges ADR-0314 enciphers
	// at: the completion command must already hold ciphertext, so nothing is enciphered
	// per command on the processor path (I1).
	if err := s.encipherJobVars(key, vars); err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	// An agent round's answer rides here beside the variables (ADR-0254). Read before
	// the run loop like the variables are, because turning arguments into variables is
	// a parse and a parse that fails is a 400, not a job that dies inside the loop.
	toolCalls, err := parseToolCallReports(body)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	// The account of the model call behind this completion rides beside them
	// (ADR-0566). Built here, off the run loop, because sealing its
	// texts for a process that declares personal data reads the vault (ADR-0314).
	callReport, err := parseAgentRunReport(body)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	agentRun := s.agentRunFromReport(key, callReport)
	// Forcing a step the engine would not have taken on its own is an intervention, so
	// it must say why (ADR-0159). The reason is required — not merely recorded when
	// offered — because the audit trail is the whole point of this route: without it a
	// completed step would carry no explanation of why a person overrode the model.
	var payload struct {
		Reason     string `json:"reason"`
		Worker     string `json:"worker"`
		LeaseToken uint64 `json:"leaseToken"`
		// Decision is a central business rule task's evaluation, reported by the
		// worker that performed it (ADR-0233's temis slice). It is the one thing a
		// completion carries besides variables, because a decision's record is
		// durable (ADR-0066) and a worker is now where the evaluation happens.
		//
		// Only the *account of the evaluation* is taken from here. Which element it
		// belongs to is stamped from the leased job below, so a report cannot claim
		// to be about a different task than the one it holds.
		Decision *struct {
			DecisionID string         `json:"decisionId"`
			Inputs     map[string]any `json:"inputs"`
			Outputs    map[string]any `json:"outputs"`
			Trace      string         `json:"trace"`
		} `json:"decision"`
		// ToolCalls is the second such field, and the last one this route grew: an
		// agent round's choice of what to run next (ADR-0254). It is read out of the
		// body by parseToolCallReports above rather than from here — the arguments
		// become variables and need the number-preserving decode — so this declaration
		// exists to keep the accepted shape of a completion stated in one place.
		ToolCalls []toolCallReport `json:"toolCalls"`
	}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &payload); err != nil {
			httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
			return
		}
	}
	reason := strings.TrimSpace(payload.Reason)
	// A worker reporting the outcome of a job it holds a lease on is the ordinary
	// protocol path (ADR-0007), not an intervention: it is doing exactly what the
	// model asked for. Only a completion *by hand* is an override, and only that one
	// needs a reason and an audit entry. The lease is what separates them — a caller
	// naming a worker it is not the holder for is refused below rather than quietly
	// demoted to an operator, so this cannot become a way around the audit trail.
	worker := strings.TrimSpace(payload.Worker)
	if worker == "" && reason == "" {
		httpapi.Error(w, http.StatusBadRequest, "reason is required: completing a job by hand is an operator intervention and is recorded with who did it and why")
		return
	}
	// A name is not a claim the protocol can trust on its own, so a worker completion
	// carries the token its lease was issued with (ADR-0007).
	if worker != "" && payload.LeaseToken == 0 {
		httpapi.Error(w, http.StatusBadRequest, "leaseToken is required when completing as a worker; it is returned by the activation that leased the job")
		return
	}
	// Who is intervening, for the audit trail (ADR-0159/0098): the authenticated
	// principal's username, or "" when auth is off (single-user) or the caller is
	// unidentified. Read off the request before the run loop, like every other
	// principal read.
	principal := httpapi.PrincipalFrom(r.Context())
	actor := ""
	if principal != nil {
		actor = principal.Username
	}
	var (
		found        bool
		notHolder    bool
		unauthorized bool
		refused      string
		badReport    error
		runErr       error
		jobInstance  uint64
	)
	s.do(func() {
		jv, ok, err := s.store.GetJob(key)
		if err != nil || !ok {
			return
		}
		found = true
		if refused = s.instanceRefusesJob(principal, worker, jv); refused != "" {
			return
		}
		jobInstance = jv.ProcessInstanceKey
		if worker != "" {
			if !holdsLease(jv, worker, payload.LeaseToken) {
				notHolder = true
				return
			}
			// A governed Worker's completion stands only on a permit recorded for this
			// very lease (ADR-0475 §11): a Worker that
			// acted without asking cannot move the process on, whatever it did.
			if s.refusesUnauthorizedCompletion(key, jv) {
				unauthorized = true
				return
			}
			// A decision report is accepted only from a lease-holding worker, and
			// only on a job that *is* a business rule task. A completion by hand
			// never carries one: an operator overriding a step is recorded as an
			// intervention (ADR-0159), and letting that path write an evaluation
			// record would put a decision nobody made into the audit trail.
			decision := s.decisionFromReport(jv, payload.Decision)
			// A tool-call report is accepted under the same two conditions, and
			// on a job that *is* an agent round. A completion by hand never
			// carries one either: an operator forcing a round would be choosing
			// the agent's next step for it, and the audit trail would record an
			// intervention while the instance recorded an agent's decision.
			calls, callErr := toolCallsFromReport(jv, toolCalls)
			switch {
			case callErr != nil:
				badReport = callErr
				return
			}
			// A worker's call reached its target, so the target is answering: close
			// any breaker on it, or break the failure streak it was building. Asked
			// before the command, while the job is still readable, and short-circuited
			// on a job type nothing has failed on — which is almost every completion
			// (ADR-0340).
			if s.breakers.tracking(jv.JobType) {
				s.breakers.succeeded(s.breakerTargetOfJob(jv))
			}
			switch {
			case decision != nil:
				s.proc.CompleteJobWithDecision(key, decision, vars...)
			case jv.JobType == compiler.AgentJobTypeIndex || jv.JobType == compiler.AiTaskJobTypeIndex:
				// A call to a language model: the round's choice, when it made one, and
				// the worker's account of the call. Both may be absent — no calls is the
				// agent's ending, and a worker that reports nothing has still asked a
				// model, which the engine records from what it knows itself.
				s.proc.CompleteJobWithAgentRun(key, agentRun, calls, vars...)
			default:
				// No calls is the agent's ending, and the ordinary completion is
				// exactly what it means: the container drains and finishes.
				s.proc.CompleteJob(key, vars...)
			}
			if name, ok := s.jobTypes.Name(jv.JobType); ok {
				s.workers.completed(worker, name)
			}
			// What the worker actually sent back, on the row its lease opened.
			s.workers.recordOutcome(worker, key, jobRunCompleted, "", jv.Retries, vars)
		} else {
			s.proc.CompleteJobManually(key, actor, reason, vars...)
		}
	})
	// Drive the jobs this command unblocked OUTSIDE the run loop: the handlers are
	// where a worker's outbound call happens, and holding the single writer for
	// its duration is the stall ADR-0157 step 6 removes.
	if runErr == nil {
		runErr = s.driveThen(func() {
			if found && refused == "" && !notHolder && !unauthorized && badReport == nil {
				s.bindDocuments(docIDs, jobInstance)
			}
		})
	}
	switch {
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "complete job: "+runErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no job with that key")
	case refused != "":
		refuseInstance(w, r, refused)
	case badReport != nil:
		httpapi.Error(w, http.StatusBadRequest, badReport.Error())
	case notHolder:
		httpapi.Error(w, http.StatusConflict,
			"worker "+strconv.Quote(worker)+" does not hold this job's current lease; it may have elapsed and been taken by another worker. Lease it again, or complete it as an operator with a reason")
	case unauthorized:
		auditRefusal(r, logging.AuthorizationRefused, "refused a completion no permit was recorded for",
			slog.Uint64("job", key), slog.String("worker", worker))
		httpapi.Error(w, http.StatusConflict,
			"this job belongs to a governed Worker and no permit was recorded for the lease it is held under: "+
				"authorize it (POST /api/v1/jobs/{key}/authorize) before acting, then complete it")
	default:
		httpapi.JSON(w, http.StatusOK, map[string]any{"jobKey": key})
	}
}

// handleResolveIncident resolves the incident on an element instance and resumes
// its job (ADR-0061): the body's retries (default 1) is how many attempts the
// re-activated job gets. 404 if there is no incident on that element.
func (s *Server) handleResolveIncident(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid element instance key")
		return
	}
	var req resolveIncidentReq
	if !s.decodeJSONBody(w, r, &req) {
		return
	}
	retries := req.Retries
	if retries < 1 {
		retries = 1
	}
	var (
		found  bool
		jobKey uint64
		runErr error
	)
	s.do(func() {
		inc, err := s.store.GetIncident(key)
		if err != nil || inc == nil {
			return
		}
		found = true
		jobKey = inc.JobKey
		s.proc.ResolveIncident(key, retries)
	})
	if found {
		// The operator's next move is the diagram they resolved this from, so the
		// overlay's counts must not spend the TTL still showing it parked
		// (ADR-0366).
		s.forgetIncidentCounts()
	}
	// Drive the jobs this command unblocked OUTSIDE the run loop: the handlers are
	// where a worker's outbound call happens, and holding the single writer for
	// its duration is the stall ADR-0157 step 6 removes.
	if runErr == nil {
		runErr = s.drive()
	}
	switch {
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "resolve incident: "+runErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no incident on that element instance")
	default:
		httpapi.JSON(w, http.StatusOK, map[string]any{"elementInstanceKey": key, "jobKey": jobKey, "retries": retries})
	}
}

// incidentType names what an incident parked, the distinction the operator views
// label: a job incident holds a service-task job whose retries ran out; one the
// execution budget raised holds a token that never got to run
// (ADR-0272); an error incident holds a BPMN error nothing caught, which resolving
// throws again (ADR-0089); an agent incident holds an agent-driven container that
// reached a bound its model states, which resolving grants once more (ADR-0566); a
// job-less incident is otherwise a timer whose FEEL schedule stopped resolving
// (ADR-0064/0111).
//
// A job outranks the reason: a worker's uncaught error keeps its job, and resolving
// it retries that job with the retries the operator grants, as for any parked job.
// An error end event's incident raised before IncidentUnhandledError existed carries
// no reason and still reads as "timer"; resolving it re-raises one that reads "error".
//
// The timer fallback is approximate and was already: a mockup task's simulated
// failure, a runaway loop and a gateway that cannot route all raise job-less
// incidents and all read as "timer" here. Classifying them is what
// model.IncidentReason is for, and doing it is a change to each of those sources
// rather than to this function.
func incidentType(v *model.IncidentValue) string {
	switch {
	case v.JobKey != 0:
		return "job"
	case v.Reason == model.IncidentOverBudget:
		return "budget"
	case v.Reason == model.IncidentUnhandledError:
		return "error"
	case v.Reason == model.IncidentAgentLimit:
		return "agent"
	default:
		return "timer"
	}
}

// handleListIncidents lists the unresolved incidents — the operator "what's stuck"
// view (ADR-0061). Scoped by the shared [incidentSelector]: one process instance
// (?instance=) or one deployed definition (?process=), because the replay badges a
// single instance's incidents and the live view a whole version's and neither should
// pull the server's entire — page-capped — list to find its own (ADR-0151); and, since
// a flood is read by cause, one BPMN element (?element=), one kind (?type=) or a
// fragment of the message (?message=), which are the group's rows
// (ADR-0337). The same selector is what a bulk resolve takes, so what
// this page shows and what that action touches cannot disagree.
func (s *Server) handleListIncidents(w http.ResponseWriter, r *http.Request) {
	limit := maxTaskListMax // incidents share the task list's ceiling; the default page is generous
	if q := strings.TrimSpace(r.URL.Query().Get("limit")); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n <= 0 {
			httpapi.Error(w, http.StatusBadRequest, "invalid limit (want a positive integer)")
			return
		}
		if limit = n; limit > maxTaskListMax {
			limit = maxTaskListMax
		}
	}
	sel, selErr := incidentSelectorFromQuery(r)
	if selErr != nil {
		httpapi.Error(w, http.StatusBadRequest, selErr.Error())
		return
	}
	list := []incidentView{}
	truncated := false
	// Off the run loop (ADR-0266). The walk itself
	// is over the incident family, which an operator is expected to keep near zero,
	// so cost is not what moved it: a turn on the loop is simply unavailable for as
	// long as the engine is busy, and this is an endpoint somebody reaches for
	// precisely when it is. The view is a second gain — an incident resolved while
	// the page is being built can no longer appear half-described.
	scanErr := s.readOffLoop(func(rv *state.ReadView, defs defIndex) error {
		// One resolver for the whole page: the worker store is read once, not once
		// per parked token, and not at all when nothing on the page is on a worker
		// task (ADR-0159). It reads a durable sidecar, which is safe to do off the
		// loop (ADR-0265).
		connectorFor := s.incidentConnectorLookup()
		return unlessTruncated(walkIncidents(rv, defs, sel, func(elKey uint64, v *model.IncidentValue, ctx incidentCtx, elementID string) error {
			if len(list) >= limit {
				truncated = true
				return errListTruncated // page full: bound the response even under a flood of failures
			}
			view := incidentView{
				ElementInstanceKey: elKey,
				ProcessInstanceKey: v.ProcessInstanceKey,
				ProcessDefKey:      ctx.defKey,
				ProcessID:          ctx.processID,
				JobKey:             v.JobKey,
				ElementIndex:       v.ElementId,
				Type:               incidentType(v),
				RaisedAt:           v.RaisedAt,
				Message:            v.Message,
			}
			if ctx.cp != nil {
				view.ElementID = elementID
				view.Connector, view.ConnectorKind, view.ConnectorID = connectorFor(ctx.cp, v.ElementId)
				view.RepairForm = ctx.cp.RepairForm(v.ElementId)
			}
			list = append(list, view)
			return nil
		}))
	})
	switch {
	case errors.Is(scanErr, errLoopClosing):
		httpapi.Error(w, http.StatusServiceUnavailable, scanErr.Error())
		return
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "list incidents: "+scanErr.Error())
		return
	}
	// One shape for every capped listing, so a client learns it once. This answered
	// with {"incidents": [...]} — an object, but its own object, with the cap in a
	// header beside it that the console's instance search never read
	// (ADR-0378).
	//
	// The total is a floor on a capped page: counting every match means walking the
	// whole incident family, which is what GET /api/v1/incidents/summary is for.
	httpapi.JSON(w, http.StatusOK, httpapi.PageOf(list, truncated))
}

func (s *Server) handleCompleteTask(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid task key")
		return
	}
	// A completion may carry the submitted form's data as {"variables": {...}},
	// written into the instance scope on completion exactly like a service-task
	// worker's outputs (ADR-0028; the engine path landed with ADR-0039). An empty
	// body completes with no variables.
	body, err := io.ReadAll(httpapi.LimitBody(w, r, s.budgets().ModelUpload))
	if err != nil {
		if httpapi.BodyTooLarge(w, err) {
			return
		}
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	vars, err := parseStartVariables(body)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	// A file field's answer is a reference to the document its browser uploaded; the
	// person completing must be one who may use it, and it is bound to the task's
	// instance once the completion is durable
	// (ADR-0543). Before sealing, which would hide
	// a reference inside a personal value.
	docIDs, code, msg := s.checkDocumentRefs(r, vars)
	if code != 0 {
		httpapi.Error(w, code, msg)
		return
	}
	// The form's answer is the other half of the in edge: a submitted personal value is
	// enciphered before it becomes a command (ADR-0314).
	if err := s.encipherJobVars(key, vars); err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	// Who completed it travels with the answer (taskcompleter.go): a task offered to
	// a group can otherwise only report the group as the one who decided.
	vars = withCompleter(r, vars)
	// Completing is deciding: it writes the form's answer into the instance and
	// lets the process act on it. Who may (taskauthority.go) is asked before the
	// processor is told anything.
	auth, authErr := s.mayWorkTask(r, key)
	if s.refuseTaskWork(w, auth, authErr) {
		return
	}
	// Nobody approves an order they placed themselves, whichever door they use.
	if s.refuseOwnOrderApproval(w, r, key) {
		return
	}
	// Nor does an agent verify a knowledge statement (ADR-0587 §5).
	if s.refuseAgentVerification(w, r, key) {
		return
	}
	// A directory field's value is the business decision, so it is checked before it
	// becomes one: its shape, and by default the directory once more
	// (ADR-0473). Off the run loop; a form without such a
	// field is not looked at.
	if s.checkTaskSubmission(w, r, key, body) {
		return
	}
	var (
		found  bool
		runErr error
		// sitting is the wizard the task is a step of (ADR-0449), 0 for none. It is
		// read before the completion, because a completed task's element instance is
		// gone, and with it the way up to the sitting.
		sitting, sittingPI uint64
		taskInstance       uint64
	)
	s.do(func() {
		// A job that can't be read — absent, already completed, or unreadable — is
		// simply not an open task (reported 404 below); GetJob reports ok=false in
		// every such case, so there's no separate error path to plumb here.
		jv, ok, err := s.store.GetJob(key)
		if err != nil || !ok {
			return
		}
		found = true
		taskInstance = jv.ProcessInstanceKey
		// A sitting that cannot be read is no reason to refuse the answer: the
		// completion goes ahead, and the next screen is found in the inbox instead.
		sitting, sittingPI, _ = s.wizardOfElement(jv.ElementInstanceKey)
		// A person's answer: who, and through which revision of the task's form, is
		// frozen beside the completion so the person can read the task again
		// (ADR-0554).
		revision := s.answeredRevisionOnLoop(s.taskFormIDOnLoop(jv), offeredFormRevision(body))
		s.proc.CompleteUserTask(key, completerOf(r), revision, vars...)
	})
	// Drive the jobs this command unblocked OUTSIDE the run loop: the handlers are
	// where a worker's outbound call happens, and holding the single writer for
	// its duration is the stall ADR-0157 step 6 removes.
	if runErr == nil {
		runErr = s.driveThen(func() {
			if found {
				s.bindDocuments(docIDs, taskInstance)
			}
		})
	}
	switch {
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "complete task: "+runErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no open task with that key")
	default:
		resp := map[string]any{"taskKey": key}
		// A step of a wizard answers with where the sitting now stands, so the person
		// is carried to the next screen rather than back to the inbox (ADR-0449).
		if sitting != 0 {
			if wz, err := s.continueWizard(r, sittingPI, sitting); err != nil {
				logWizardFailure(r, sittingPI, err)
			} else {
				resp["wizard"] = wz
			}
		}
		httpapi.JSON(w, http.StatusOK, resp)
	}
}

// handleClaimTask assigns an open user task to a person (claim), last-writer-wins
// (ADR-0042). Once the server has identity (ADR-0044/0045) claim is authoritative:
//
//   - With auth enabled, an empty/omitted body claims the task for the signed-in
//     user, and a named {"assignee": "..."} must be a real, enabled account
//     (400 otherwise) — you cannot assign work to a username that doesn't exist.
//   - With auth disabled (open single-user mode) there is no session identity, so
//     the caller must still name the assignee, unvalidated, as before.
//
// 404 if the job doesn't exist or is already completed.
func (s *Server) handleClaimTask(w http.ResponseWriter, r *http.Request) {
	// The body is optional now: an empty body (io.EOF) means "claim for me"
	// (auth on); a malformed non-empty body is still a 400.
	var body struct {
		Assignee string `json:"assignee"`
	}
	if err := json.NewDecoder(httpapi.LimitBody(w, r, s.budgets().Request)).Decode(&body); err != nil && err != io.EOF {
		if httpapi.BodyTooLarge(w, err) {
			return
		}
		httpapi.Error(w, http.StatusBadRequest, "invalid request body")
		return
	}
	assignee := strings.TrimSpace(body.Assignee)

	if s.authEnabled {
		p := httpapi.PrincipalFrom(r.Context())
		if p == nil {
			httpapi.Error(w, http.StatusUnauthorized, "authentication required")
			return
		}
		if assignee == "" {
			assignee = p.Username
		} else {
			// A named assignee must resolve to a real, enabled user; normalize to
			// the account's stored username (canonical case).
			var (
				canonical string
				known     bool
				vErr      error
			)
			s.do(func() {
				u, ok, e := s.users.byUsername(assignee)
				vErr = e
				known = ok && !u.Disabled
				if ok {
					canonical = u.Username
				}
			})
			if vErr != nil {
				httpapi.Error(w, http.StatusInternalServerError, "claim: "+vErr.Error())
				return
			}
			if !known {
				httpapi.Error(w, http.StatusBadRequest, "unknown or disabled user")
				return
			}
			assignee = canonical
		}
	} else if assignee == "" {
		httpapi.Error(w, http.StatusBadRequest, "assignee is required")
		return
	}
	s.assignTask(w, r, assignee)
}

// handleUnclaimTask releases a user task (assignee cleared), making it available
// again. 404 if the job doesn't exist or is already completed (ADR-0042).
// addressedToOnePersonOnLoop reports whether the task's model names an assignee and
// no candidate group, by literal or by expression. Such a task has exactly one
// holder and no pool behind them. Called on the run loop.
func (s *Server) addressedToOnePersonOnLoop(jv *model.JobValue) bool {
	if jv.CandidateGroups != "" {
		return false
	}
	ei, ok, err := s.store.GetElementInstance(jv.ElementInstanceKey)
	if err != nil || !ok {
		return false
	}
	_, _, cp, dok := s.deploymentMeta(ei.ProcessDefKey)
	if !dok || cp == nil {
		return false
	}
	n := cp.Node(ei.ElementId)
	if n.Type != compiler.TypeUserTask {
		return false
	}
	d := cp.UserTask(n.Detail)
	names := d.Assignee >= 0 || d.AssigneeExpr != nil
	group := d.CandidateGroups >= 0 || d.CandidateGroupsExpr != nil
	return names && !group
}

func (s *Server) handleUnclaimTask(w http.ResponseWriter, r *http.Request) {
	s.assignTask(w, r, "")
}

// assignTask drives an assignee change for a user task's job through the
// processor (the same run-loop path completion uses) and reports the outcome. An
// empty assignee unclaims. Shared by the claim and unclaim handlers.
func (s *Server) assignTask(w http.ResponseWriter, r *http.Request, assignee string) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid task key")
		return
	}
	// Claiming and releasing are gated with completion, and have to be: releasing
	// somebody else's task is how a caller who may not complete it makes sure
	// nobody can. An approval left holderless is an order stuck until an operator
	// repairs it (taskauthority.go).
	auth, authErr := s.mayWorkTask(r, key)
	if s.refuseTaskWork(w, auth, authErr) {
		return
	}
	var (
		found   bool
		nowhere bool
		runErr  error
	)
	s.do(func() {
		jv, ok, err := s.store.GetJob(key)
		if err != nil || !ok {
			return
		}
		found = true
		// A release gives a task back to the group it came from. One the model
		// addressed to a person and to no group has no group to go back to: emptied,
		// it would be a task that names nobody, which is open work for every account
		// (ADR-0317) — the opposite of what its model said.
		if assignee == "" && s.addressedToOnePersonOnLoop(jv) {
			nowhere = true
			return
		}
		s.proc.AssignJob(key, assignee)
	})
	if nowhere {
		httpapi.Error(w, http.StatusConflict, "this task is addressed to one person and to no group, so there is nobody to release it to; hand it to somebody instead")
		return
	}
	// Drive the jobs this command unblocked OUTSIDE the run loop: the handlers are
	// where a worker's outbound call happens, and holding the single writer for
	// its duration is the stall ADR-0157 step 6 removes.
	if runErr == nil {
		runErr = s.drive()
	}
	switch {
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "assign task: "+runErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no open task with that key")
	default:
		httpapi.JSON(w, http.StatusOK, map[string]any{"taskKey": key, "assignee": assignee})
	}
}

// handleStats returns the live instance counts.
func (s *Server) handleStats(w http.ResponseWriter, _ *http.Request) {
	stats, err := s.statsOffLoop()
	switch {
	case errors.Is(err, errLoopClosing):
		httpapi.Error(w, http.StatusServiceUnavailable, err.Error())
	case err != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read stats: "+err.Error())
	default:
		httpapi.JSON(w, http.StatusOK, stats)
	}
}

type draftResp struct {
	ProcessID string `json:"processId"`
	Name      string `json:"name"`
	ProjectID string `json:"projectId,omitempty"`
	SavedAt   int64  `json:"savedAt"`
	// OwnerID / SavedBy are who created the draft and whose save wrote its current
	// content, each beside the name a colleague knows them by, so the Modeler can say
	// who to ask about what it shows. Absent where the server does not know.
	OwnerID     string `json:"ownerId,omitempty"`
	OwnerName   string `json:"ownerName,omitempty"`
	SavedBy     string `json:"savedBy,omitempty"`
	SavedByName string `json:"savedByName,omitempty"`
	// Participants is how many pools the draft's collaboration holds, absent for a
	// model without one. It is read from the model each time, never stored: a file is
	// a process until a second pool is dragged into it, and a process again when the
	// pool is removed (ADR-0559, amendment of 2026-11-25). Two or more is what a
	// listing calls a collaboration.
	Participants int `json:"participants,omitempty"`
	// LayoutGenerated marks a draft that arrived without any diagram interchange and
	// was laid out on the way in (ADR-0124). Only a save that generated one sets it,
	// so the importer can say where the diagram came from — the file the author picked
	// did not have one, and what they are about to edit is Atlas's arrangement, not
	// theirs.
	LayoutGenerated bool `json:"layoutGenerated,omitempty"`
	// RenamedFrom is the process id this save moved the draft away from, set only
	// when the save actually renamed one (?from= named an existing draft under a
	// different id). The Modeler reads it to re-point its editing session — and its
	// live-collaboration session — at the draft's new id.
	RenamedFrom string `json:"renamedFrom,omitempty"`
}

// handleSaveDraft persists a diagram as a draft: the BPMN XML is stored without being
// compiled — so an incomplete or not-yet executable model can still be saved and
// reopened — keyed by its process id. Re-saving the same process id overwrites the
// previous draft rather than creating a version. An optional ?projectId= query files
// the draft into that project (ADR-0034); it must name an existing project, else the
// save is rejected.
//
// Because the key is the process id, renaming the process *is* renaming the artifact.
// An optional ?from= names the draft this save is editing — empty for a diagram that
// has never been saved — and is what makes the rename a move rather than a second
// draft: the record is written under the new id and the one it came from is removed,
// and a save that would land on an id another draft already holds is refused with 409
// instead of silently overwriting that draft (ADR-0222). A caller
// that omits ?from= keeps the plain upsert-by-id behaviour, which is what an import, a
// source-tree apply and the MCP authoring tools want.
//
// A model that carries no diagram interchange is laid out on the way in (ADR-0124).
// BPMN-DI is optional in the standard, and a semantic-only file is exactly what a
// generator or another tool hands over — deployed, such a model already renders,
// because the deployed-XML read generates a layout for it. A draft did not, so the
// same file imported instead of deployed opened onto an empty canvas. The response
// says a layout was generated, so the importer can pass that on rather than leaving
// the author to wonder whose arrangement they are looking at. A save from the Modeler
// always carries DI, so this never touches one.
func (s *Server) handleSaveDraft(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	if len(body) == 0 {
		httpapi.Error(w, http.StatusBadRequest, "empty request body: expected BPMN XML")
		return
	}
	pid, name := processIdentity(body)
	if pid == "" {
		httpapi.Error(w, http.StatusBadRequest, "cannot save draft: no <process id> in the diagram")
		return
	}
	projectID := r.URL.Query().Get("projectId")
	hasProjectParam := r.URL.Query().Has("projectId")
	// origin is the draft this save continues; renaming is true once the author has
	// changed the process id under it (or is saving a brand-new diagram, where origin
	// is empty). Both cases are the same rule: the id being saved onto must be free.
	origin := strings.TrimSpace(r.URL.Query().Get("from"))
	renaming := r.URL.Query().Has("from") && origin != pid

	// Scope gate (ADR-0071): overwriting a draft needs editor on its current
	// project, and filing into a project needs editor on that target.
	var (
		existing draft
		existed  bool
		getErr   error
	)
	s.do(func() { existing, existed, getErr = s.drafts.Get(pid) })
	if getErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read draft: "+getErr.Error())
		return
	}
	if renaming && existed {
		httpapi.Error(w, http.StatusConflict, fmt.Sprintf(
			"another draft already uses the process id %q — pick a different id, or open that draft to edit it", pid))
		return
	}
	if existed {
		if code, msg := s.authorizeArtifact(r, existing.ProjectID, existing.OwnerID, ScopeRoleEditor); code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
	}
	// A rename carries the record rather than copying it, so the draft it comes from
	// is authorized here (it is about to be deleted) and its project and creator are
	// carried over — renaming a draft inside an application must not drop it into
	// Ungrouped. An origin that is already gone (a co-editor deleted it) is not an
	// error: the save still lands, as a create.
	var (
		from        draft
		fromExisted bool
	)
	if renaming && origin != "" {
		s.do(func() { from, fromExisted, getErr = s.drafts.Get(origin) })
		if getErr != nil {
			httpapi.Error(w, http.StatusInternalServerError, "read draft: "+getErr.Error())
			return
		}
		if fromExisted {
			if code, msg := s.authorizeArtifact(r, from.ProjectID, from.OwnerID, ScopeRoleEditor); code != 0 {
				httpapi.Error(w, code, msg)
				return
			}
			// A rename *deletes* the record it came from, so a draft inside a protected
			// system project (ADR-0122) is refused here rather than at the write, where
			// only the destination's project is checked.
			var protectedOrigin bool
			if from.ProjectID != "" {
				s.do(func() {
					if proj, ok, e := s.projects.Get(from.ProjectID); e != nil {
						getErr = e
					} else if ok && proj.Protected {
						protectedOrigin = true
					}
				})
				if getErr != nil {
					httpapi.Error(w, http.StatusInternalServerError, "read project: "+getErr.Error())
					return
				}
			}
			if protectedOrigin {
				httpapi.Error(w, http.StatusForbidden, "protected system project cannot be modified")
				return
			}
		}
	}
	// base is the record this save continues: the draft under this id, or, on a
	// rename, the one being renamed. Neither exists for a genuinely new draft.
	base, continuing := existing, existed
	if renaming && fromExisted {
		base, continuing = from, true
	}
	destProjectID := base.ProjectID
	if hasProjectParam {
		destProjectID = projectID
	}
	// A new draft is filed under an application, and a filed one stays in one
	// (ADR-0544). A draft written before the rule
	// may still be saved where it is, so its author can finish it and adopt it.
	if !continuing {
		if code, msg := s.unfiledRefusal(destProjectID, "a draft"); code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
	} else if base.ProjectID != "" {
		if code, msg := s.unfileRefusal(destProjectID); code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
	}
	if destProjectID != "" && (hasProjectParam || !continuing) {
		if code, msg := s.authorizeTargetProject(r, destProjectID, ScopeRoleEditor); code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
	}

	// Preserve the original creator on overwrite; stamp the signed-in user on a new
	// draft, so an Ungrouped draft is their personal space (ADR-0071).
	ownerID := base.OwnerID
	if !continuing {
		ownerID = s.artifactOwnerOnCreate(r)
	}
	// movedFrom is the id this save renames the draft away from, echoed back so the
	// Modeler knows its editing session now addresses a different draft.
	movedFrom := ""
	if renaming && fromExisted {
		movedFrom = origin
	}
	stored, laidOut := layout.EnsureReport(body)
	rec := draft{ProcessID: pid, Name: name, ProjectID: destProjectID, OwnerID: ownerID, SavedAt: time.Now().Unix(), SavedBy: principalID(r), XML: string(stored)}
	var (
		saveErr, projErr error
		protectedProject bool
		taken            bool
		orphaned         bool
	)
	s.do(func() {
		// Backstop the scope check for protected system projects (ADR-0122), which
		// effectiveRole grants admins/owners on: writing into one is refused for all.
		if rec.ProjectID != "" {
			proj, ok, e := s.projects.Get(rec.ProjectID)
			if e != nil {
				projErr = e
				return
			}
			if ok && proj.Protected {
				protectedProject = true
				return
			}
		}
		// Re-check the target inside the writer's turn: the read above happened in an
		// earlier turn, so a concurrent save could have claimed the id since. Losing
		// the race must refuse, not overwrite.
		if renaming {
			if _, ok, e := s.drafts.Get(pid); e != nil {
				projErr = e
				return
			} else if ok {
				taken = true
				return
			}
		}
		if saveErr = s.drafts.Save(rec); saveErr != nil {
			return
		}
		// Save first, then drop the record the author renamed away from: the reverse
		// order would lose the diagram if the write failed. A failure here leaves the
		// old draft behind, which is reported rather than passed off as a clean save.
		if renaming && fromExisted {
			orphaned = s.drafts.Delete(origin) != nil
		}
	})
	switch {
	case projErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read project: "+projErr.Error())
	case protectedProject:
		httpapi.Error(w, http.StatusForbidden, "protected system project cannot be modified")
	case taken:
		httpapi.Error(w, http.StatusConflict, fmt.Sprintf(
			"another draft already uses the process id %q — pick a different id, or open that draft to edit it", pid))
	case saveErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "save draft: "+saveErr.Error())
	case orphaned:
		httpapi.Error(w, http.StatusInternalServerError, fmt.Sprintf(
			"saved as %q, but the draft it was renamed from (%q) could not be removed — delete it by hand", pid, origin))
	default:
		resp := draftRespOf(rec, s.principalNamer())
		resp.RenamedFrom, resp.LayoutGenerated = movedFrom, laidOut
		httpapi.JSON(w, http.StatusOK, resp)
	}
}

// draftRespOf is a stored draft as the Modeler lists it, its two people named by
// name (see principalNamer).
func draftRespOf(d draft, name func(string) string) draftResp {
	return draftResp{
		ProcessID: d.ProcessID, Name: d.Name, ProjectID: d.ProjectID, SavedAt: d.SavedAt,
		OwnerID: d.OwnerID, OwnerName: name(d.OwnerID),
		SavedBy: d.SavedBy, SavedByName: name(d.SavedBy),
		Participants: collaborationParticipants([]byte(d.XML)),
	}
}

// handleListDrafts lists saved drafts, most recently saved first. An optional
// ?projectId= query narrows the list to one project's artifacts (ADR-0034).
func (s *Server) handleListDrafts(w http.ResponseWriter, r *http.Request) {
	filter := r.URL.Query().Get("projectId")
	// Read straight from disk, off the run loop: a record is replaced by an atomic
	// rename, so a listing sees each one whole (sidecar.Store), and who may see a
	// draft depends only on the caller and its application's record. Holding the
	// single writer to decode every model on the server is what made the Modeler
	// wait whenever the engine was busy.
	var (
		visible []draft
		loadErr error
	)
	func() {
		var recs []draft
		if recs, loadErr = s.drafts.LoadAll(); loadErr != nil {
			return
		}
		var projs map[string]project
		if projs, loadErr = s.projectsByID(); loadErr != nil {
			return
		}
		for _, d := range recs {
			if filter != "" && d.ProjectID != filter {
				continue
			}
			// Membership inherits from the artifact's project (ADR-0071): hide a
			// draft in a project the caller cannot view.
			if !s.canViewArtifact(r, d.ProjectID, d.OwnerID, projs) {
				continue
			}
			visible = append(visible, d)
		}
	}()
	if loadErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "list drafts: "+loadErr.Error())
		return
	}
	// Named after the writer's turn: resolving a person reads the user store, and a
	// listing has no business holding the engine's single writer while it does.
	name := s.principalNamer()
	list := make([]draftResp, 0, len(visible))
	for _, d := range visible {
		list = append(list, draftRespOf(d, name))
	}
	httpapi.JSON(w, http.StatusOK, list)
}

// handleMoveDraft reassigns a draft to a different project (or to Ungrouped when
// projectId is empty), without touching its XML. Body: {"projectId": "..."}. A
// non-empty projectId must name an existing project (ADR-0034).
func (s *Server) handleMoveDraft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	body, err := io.ReadAll(io.LimitReader(r.Body, s.budgets().ModelUpload))
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "read body: "+err.Error())
		return
	}
	var payload struct {
		ProjectID string `json:"projectId"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	// Load the draft (to learn its current scope and to carry it into the save).
	var (
		rec    draft
		found  bool
		getErr error
	)
	s.do(func() { rec, found, getErr = s.drafts.Get(id) })
	if getErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read draft: "+getErr.Error())
		return
	}
	if !found {
		httpapi.Error(w, http.StatusNotFound, "no draft with that process id")
		return
	}
	// Moving a draft needs editor on both ends (ADR-0071): the project it leaves
	// and, when non-empty, the project it joins (which must exist).
	if code, msg := s.authorizeArtifact(r, rec.ProjectID, rec.OwnerID, ScopeRoleEditor); code != 0 {
		httpapi.Error(w, code, msg)
		return
	}
	if code, msg := s.unfileRefusal(payload.ProjectID); code != 0 {
		httpapi.Error(w, code, msg)
		return
	}
	var (
		projErr          error
		protectedProject bool
	)
	if payload.ProjectID != "" {
		if code, msg := s.authorizeTargetProject(r, payload.ProjectID, ScopeRoleEditor); code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
		// A protected system project's content is platform-managed (ADR-0122):
		// refuse moving into it, for any caller (backstops the scope check).
		s.do(func() {
			if proj, ok, e := s.projects.Get(payload.ProjectID); e != nil {
				projErr = e
			} else if ok && proj.Protected {
				protectedProject = true
			}
		})
		if projErr != nil {
			httpapi.Error(w, http.StatusInternalServerError, "read project: "+projErr.Error())
			return
		}
		if protectedProject {
			httpapi.Error(w, http.StatusForbidden, "protected system project cannot be modified")
			return
		}
	}
	rec.ProjectID = payload.ProjectID
	var saveErr error
	s.do(func() { saveErr = s.drafts.Save(rec) })
	if saveErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "move draft: "+saveErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, draftRespOf(rec, s.principalNamer()))
}

// handleDraftXML returns a draft's BPMN XML so the editor can reopen it, laying the
// model out if it carries no diagram interchange — the same read-time guarantee a
// deployed definition has (ADR-0124). Saving a draft generates the layout up front,
// so this is the safety net for the drafts stored before it did, and for any written
// around that path.
func (s *Server) handleDraftXML(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var (
		rec     draft
		ok      bool
		readErr error
	)
	s.do(func() { rec, ok, readErr = s.drafts.Get(id) })
	switch {
	case readErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read draft: "+readErr.Error())
	case !ok:
		httpapi.Error(w, http.StatusNotFound, "no draft with that process id")
	default:
		// The XML is the draft's content: reading it needs viewer on its project
		// scope (ADR-0071).
		if code, msg := s.authorizeArtifact(r, rec.ProjectID, rec.OwnerID, ScopeRoleViewer); code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		_, _ = w.Write(layout.Ensure([]byte(rec.XML)))
	}
}

// handleDeleteDraft removes a saved draft. Deleting an absent draft succeeds, so
// the operation is idempotent.
func (s *Server) handleDeleteDraft(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// Deletion inherits the draft's project scope (ADR-0071): editor required, an
	// invisible draft 404s, an absent one still succeeds (idempotent).
	var (
		projectID string
		ownerID   string
		found     bool
		getErr    error
	)
	s.do(func() {
		rec, ok, e := s.drafts.Get(id)
		if e != nil {
			getErr = e
			return
		}
		found = ok
		projectID = rec.ProjectID
		ownerID = rec.OwnerID
	})
	if getErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "read draft: "+getErr.Error())
		return
	}
	if found {
		if code, msg := s.authorizeArtifact(r, projectID, ownerID, ScopeRoleEditor); code != 0 {
			httpapi.Error(w, code, msg)
			return
		}
	}
	var delErr error
	s.do(func() { delErr = s.drafts.Delete(id) })
	if delErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "delete draft: "+delErr.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// defaultJobLease is how long a worker holds a job when it does not say (ADR-0007).
// Five minutes is long enough for ordinary work and short enough that a crashed
// worker's job is offered again while someone still cares.
const defaultJobLease = 5 * time.Minute

// maxJobLease bounds what a worker may ask for. A lease is the only thing that gets a
// job back from a worker that died, so an unbounded one is a job parked forever by a
// typo.
const maxJobLease = 24 * time.Hour

// handleActivateJob leases one job to an external worker (ADR-0007). While the lease
// holds, the job is off the activatable index — no other worker is offered it — and it
// records who holds it until when. When the lease elapses the job is offered again,
// which is what makes a worker crash recoverable without an operator.
//
// It leases a job the caller *names*. The type-keyed pull an external worker really
// wants ("give me the next send-email job") is not here yet, and deliberately so: job
// type indices are interned per process, so the global activatable index cannot tell
// one definition's "send-email" from another's "charge-card" — see ADR-0007. A worker
// that lists an instance's jobs and leases them by key is unambiguous today.
// maxJobPollWait bounds how long a type-keyed pull may hold its request open
// waiting for work. It is well under the proxy and load-balancer idle timeouts a
// deployment is likely to sit behind, so a poll ends by answering rather than by
// being cut off — a severed request looks like an error to a worker, and an empty
// answer does not.
const maxJobPollWait = 50 * time.Second

// maxJobsPerPull bounds one type-keyed activation. A worker that asks for more is
// given this many: the cap exists so a single request cannot lease an entire
// backlog, which would starve every other worker for a whole lease period.
const maxJobsPerPull = 100

// pulledJob is one leased job as a worker receives it: enough to do the work and
// report the outcome without a second call. Variables are the ones *visible at the
// task* — the element instance's scope chain, so an activity-local input mapping
// shadows the instance value exactly as it does for an in-process worker.
// idempotencyKey names one task execution across every delivery of it.
func idempotencyKey(nodeID string, jobKey uint64) string {
	return "atlas:" + nodeID + ":" + strconv.FormatUint(jobKey, 10)
}

type pulledJob struct {
	JobKey             uint64 `json:"jobKey"`
	Type               string `json:"type"`
	ProcessInstanceKey uint64 `json:"processInstanceKey"`
	ElementInstanceKey uint64 `json:"elementInstanceKey"`
	ProcessDefKey      uint64 `json:"processDefKey"`
	ElementID          string `json:"elementId"`
	Retries            int32  `json:"retries"`
	LeaseExpiresAt     int64  `json:"leaseExpiresAt"`
	// LeaseToken fences this lease: the worker presents it when it reports the
	// outcome, and a report carrying a token the job has moved past is refused
	// (ADR-0007). It is what makes a second instance of the same worker deployment
	// distinguishable from the first, which the worker id alone cannot do.
	LeaseToken uint64 `json:"leaseToken"`
	// IdempotencyKey is the same for every delivery of one task execution — retries,
	// redelivery after a lease ran out, the retry an incident's resolve starts — and
	// different for every execution and every installation: atlas:<node id>:<job key>.
	// A worker hands it to a target that filters duplicates, or checks by it before
	// acting (ADR-0538 §2).
	IdempotencyKey string         `json:"idempotencyKey"`
	Variables      map[string]any `json:"variables"`
	// Worker is a task resolved into plain values, present only for a
	// job whose kind Atlas no longer serves itself (ADR-0168). Absent for a plain
	// job-worker task, where there is nothing authored to resolve.
	Connector *connectorPayload `json:"connector,omitempty"`
}

// handleActivateJobsByType is the type-keyed pull ADR-0007 designed and its
// amendment deferred: a worker asks for the next jobs of a *named* type rather
// than having to know a job key. It is what makes an out-of-process worker
// possible at all, and it only became correct once job types were resolved into
// one engine-wide index space (ADR-0157) — before that a name meant a different
// index in every definition.
//
// Two types are refused rather than served. One an in-process worker is already
// draining would be worked twice, because that runner does not lease: it
// dispatches whatever is activatable. And a user task is not worker work — it
// waits for a person and is claimed through the Tasks app.
//
// Body: {"type": "send-email", "worker": "w1", "leaseMs": 30000, "maxJobs": 5}.
// An empty jobs array is the ordinary answer for an idle queue; the caller polls
// again. (Long-poll, so it need not, is the next slice.)
func (s *Server) handleActivateJobsByType(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Type    string `json:"type"`
		Worker  string `json:"worker"`
		LeaseMs int64  `json:"leaseMs"`
		MaxJobs int    `json:"maxJobs"`
		// WaitMs long-polls: how long to hold the request open waiting for a job of
		// this type before answering empty. 0 (or absent) answers immediately.
		WaitMs int64 `json:"waitMs"`
		// Workers names the worker configurations this worker holds — the
		// providers it can actually reach. Only the worker knows this: once a kind is
		// offloaded the engine holds no credential for it and cannot read another
		// process's environment. Reporting it here is what lets the Workers view say
		// which names deployed models reference and *nothing* can serve (ADR-0168).
		Connectors []string `json:"connectors,omitempty"`
		// Endpoints are where those workers connect, keyed by worker name, as the
		// worker reduced them to scheme, host and port (ADR-0471). The server reduces
		// them again before keeping them — a report is input, not a promise — and an
		// architecture sketch draws them for workers the server holds no
		// configuration for.
		Endpoints map[string]string `json:"endpoints,omitempty"`
		// Protocol and WorkerType are the handshake (ADR-0535 §3): the Worker
		// protocol major version this instance speaks — absent is version 1, every
		// client from before the handshake — and the Worker Type it runs, when it
		// reports one.
		Protocol   int                   `json:"protocol,omitempty"`
		WorkerType *workerproto.Identity `json:"workerType,omitempty"`
	}
	// Every answer names the versions this server speaks, refusals included: that is
	// how a newer client tells an older server from a broken one.
	w.Header().Set(workerproto.Header, workerproto.HeaderValue)
	if err := json.NewDecoder(httpapi.LimitBody(w, r, s.budgets().Request)).Decode(&body); err != nil && err != io.EOF {
		if httpapi.BodyTooLarge(w, err) {
			return
		}
		httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	if err := workerproto.Check(body.Protocol); err != nil {
		httpapi.Error(w, http.StatusBadRequest, err.Error())
		return
	}
	if wt := body.WorkerType; wt != nil {
		if err := workertype.CheckIdentity(wt.ID, wt.Version, wt.Digest); err != nil {
			httpapi.Error(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	reported := reportedEndpoints(body.Connectors, body.Endpoints)
	body.Type = strings.TrimSpace(body.Type)
	if body.Type == "" {
		httpapi.Error(w, http.StatusBadRequest, "type is required: a worker leases by job type")
		return
	}
	// An installed Worker Type's instance leases only the types its manifest declares,
	// as itself (ADR-0545).
	if why := httpapi.InstanceRefusal(httpapi.PrincipalFrom(r.Context()), body.Worker, body.Type); why != "" {
		refuseInstance(w, r, why)
		return
	}
	lease := defaultJobLease
	if body.LeaseMs > 0 {
		lease = time.Duration(body.LeaseMs) * time.Millisecond
	}
	if lease > maxJobLease {
		httpapi.Error(w, http.StatusBadRequest,
			"leaseMs is longer than the "+maxJobLease.String()+" maximum; a lease is what returns a job from a dead worker")
		return
	}
	want := body.MaxJobs
	if want <= 0 {
		want = 1
	}
	if want > maxJobsPerPull {
		want = maxJobsPerPull
	}
	wait := time.Duration(body.WaitMs) * time.Millisecond
	if wait > maxJobPollWait {
		wait = maxJobPollWait
	}

	var (
		unknown  bool
		inProc   bool
		jobs     []pulledJob
		scanErr  error
		runErr   error
		reserved bool
		jobType  int32
		// held is read off the loop by the long poll below, and written only inside
		// s.do — which is synchronous, so the write happens-before the read.
		held bool
	)
	attempt := func() {
		s.do(func() {
			var ok bool
			jobType, ok = s.jobTypes.Index(body.Type)
			if !ok {
				unknown = true
				return
			}
			if jobType == compiler.UserTaskJobTypeIndex {
				reserved = true
				return
			}
			if s.jobRunner.Handles(jobType) {
				inProc = true
				return
			}
			// Collect first, then lease: activating mutates the very index being scanned.
			// The scan *stops* at the page it wanted rather than reading on and
			// discarding: the callback used to keep returning nil once it was full, so a
			// poll for one job walked every waiting job of that type, and the cost of a
			// worker's heartbeat grew with the backlog it was there to drain
			// (ADR-0270).
			var keys []uint64
			held = s.breakers.holdingFor(jobType)
			if serves := servedConnectors(body.Connectors); serves != nil {
				// The worker named the workers it holds: it is leased only their jobs,
				// so a second worker of the same type serving another name never
				// takes, and fails, a job meant for the first.
				scanErr = s.scanServedCandidates(jobType, body.Worker, serves, held, want, &keys)
			} else if held {
				// A target under this type is down, so the candidates have to be
				// filtered as they are scanned rather than after: collecting first
				// would fill the page with jobs that may not go out and hand back
				// nothing (ADR-0340).
				scanErr = s.scanHeldCandidates(jobType, want, &keys)
			} else {
				// Nothing held: forget where a gated scan of this type once stopped,
				// so the next outage starts at the newest jobs rather than part-way
				// down a rotation that ended when the last one recovered.
				delete(s.gateResume, jobType)
				scanErr = unlessTruncated(s.store.ActivatableJobs(jobType, func(k uint64) error {
					keys = append(keys, k)
					if len(keys) >= want {
						return errListTruncated
					}
					return nil
				}))
			}
			if scanErr != nil {
				return
			}
			// A mail that carries a password link goes out only through a worker the
			// server itself runs (ADR-0526): the resolved
			// message is the link, and a lease by any other credential — an operator's
			// session, an API token they minted — would hand it to whoever holds that.
			if jobType == compiler.MailJobTypeIndex && !s.ownWorker(r) {
				keys = slices.DeleteFunc(keys, s.carriesPasswordLink)
			}
			for _, k := range keys {
				s.proc.ActivateJob(k, body.Worker, int64(lease))
			}
			// Applying the activation is all that is needed here: leasing takes a job
			// off the activatable index, so it unblocks no in-process handler and there
			// is nothing to run off the loop.
			if runErr = s.proc.RunUntilIdle(); runErr != nil {
				return
			}
			for _, k := range keys {
				j, ok := s.pulledJob(k, body.Type)
				if !ok {
					continue // completed or re-leased between the scan and here
				}
				jobs = append(jobs, j)
			}
			// Every poll, productive or not: this is what says somebody is serving
			// this queue, and a queue with no work in it can say nothing else.
			s.workers.polls(body.Worker, body.Type)
			s.workers.leased(body.Worker, body.Type, len(jobs))
			// The variables as they stood at lease time are the half an operator
			// cannot reconstruct later: the instance moves on, and this is what the
			// worker was actually given.
			s.workers.recordLease(body.Worker, jobs)
			// Recorded on every poll, not just a productive one: an idle worker still
			// holds its workers, and it is exactly the idle case an operator is
			// looking at when work is not moving.
			s.workers.holdsConnectors(body.Worker, body.Connectors, reported)
			s.workers.identifies(body.Worker, body.Protocol, body.WorkerType)
		})
	}

	attempt()
	// Long-poll: park until the engine says a job of this type is durable, rather
	// than answering empty and being asked again.
	//
	// Two things make this correct. The waiter is registered BEFORE the retry, so a
	// job created between the failed attempt and the registration still wakes it —
	// register-then-look, never look-then-register. And the waiting happens out here,
	// outside s.do: a request holding the run loop while it waits would freeze the
	// single writer for the whole poll, which is the stall this entire sequence
	// exists to remove.
	if wait > 0 && len(jobs) == 0 && !unknown && !inProc && !reserved && scanErr == nil && runErr == nil {
		if held {
			// A breaker is holding this type back (ADR-0340), and that changes what a
			// wake-up means. Nearly every job arriving under a held type belongs to the
			// target that is down, so waking on each one would have this request scan
			// and answer empty at the rate the flood is being created — a held queue
			// turned into a spin, which is the failure the record warns about.
			//
			// So the poll simply sleeps out its own wait and looks once more at the end.
			// It costs a job of a *healthy* Worker sharing this type up to one poll of
			// latency, which is the price of not spinning; it is paid only while a
			// breaker is open, and a second worker polling on its own schedule shortens
			// it in practice.
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-timer.C:
				attempt()
			case <-r.Context().Done():
			case <-s.quit:
			}
		} else {
			woken, cancel := s.jobWaiters.wait(jobType)
			defer cancel()
			attempt()
			if len(jobs) == 0 {
				timer := time.NewTimer(wait)
				defer timer.Stop()
				select {
				case <-woken:
					attempt()
				case <-timer.C:
				case <-r.Context().Done():
				case <-s.quit:
				}
			}
		}
	}
	switch {
	case unknown:
		httpapi.Error(w, http.StatusNotFound,
			"no job type "+strconv.Quote(body.Type)+" is known to this engine; it is registered when a process using it is deployed")
	case reserved:
		httpapi.Error(w, http.StatusConflict,
			"a user task is not worker work: it waits for a person and is claimed through the Tasks API")
	case inProc:
		httpapi.Error(w, http.StatusConflict,
			"job type "+strconv.Quote(body.Type)+" is served by an in-process worker; leasing it externally would run the work twice")
	case scanErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "activate jobs: "+scanErr.Error())
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "activate jobs: "+runErr.Error())
	default:
		if jobs == nil {
			jobs = []pulledJob{}
		}
		httpapi.JSON(w, http.StatusOK, map[string]any{"jobs": jobs, "worker": body.Worker})
	}
}

// connectorPayload is a task resolved into plain values: everything the
// worker needs to do the work, and nothing that only the engine can understand.
type connectorPayload struct {
	Kind   string         `json:"kind"`
	Fields map[string]any `json:"fields"`
}

// resolveConnectorTask turns a leased worker job into the payload a worker can
// act on, or nil when there is nothing to resolve.
//
// This is the split ADR-0168 draws. Finding a task's detail in the compiled process
// and evaluating it against the instance's variables is engine work by necessity —
// FEEL is compiled at deploy (ADR-0008/0015), and a worker has neither the compiled
// process nor the scope chain. So the engine resolves, and only the *values* travel;
// the worker holds the endpoint and the credential and makes the call.
//
// Resolution happens at lease time rather than at call time, so a variable changed
// in between is not seen. That is the same instant the in-process handler already
// read, moved earlier by the length of one lease.
//
// Runs on the run-loop goroutine, which is where the store and the deployment
// registry are readable.
func (s *Server) resolveConnectorTask(jobKey uint64, jv *model.JobValue, ei *model.ElementInstanceValue, cp *compiler.CompiledProcess) *connectorPayload {
	node := cp.Node(ei.ElementId)
	// Every kind below resolves its own expressions over the variables this reader
	// yields, so wrapping it once is what makes a worker expression see the plaintext of
	// a declared personal value rather than the envelope it is stored as (ADR-0314).
	// compiler/personal.go exempts worker-evaluated expressions from the refusal on
	// exactly that basis, and the exemption is only true because of this line.
	rd := s.personalReader(s.store)
	// A script task is its own node type rather than a task, but it resolves
	// the same way and for the same reason: the source is in the compiled process and
	// the variables it sees come from walking the scope chain, neither of which a
	// worker has. What it needs on the far side is an interpreter, not a credential.
	if node.Type == compiler.TypeScriptJobTask {
		j, err := script.Resolve(rd, cp, cp.ScriptJobTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		// The codes the process catches travel too: a worker has no compiled process to
		// ask, and they are what makes a script's coded failure a BPMN error rather than
		// a failure (ADR-0461).
		return &connectorPayload{Kind: "script", Fields: map[string]any{
			"source": j.Source, "input": j.Input, "resultVariable": j.Result,
			"errorCodes": j.ErrorCodes,
		}}
	}
	// An agent-driven ad-hoc subprocess is its own node type as well, and its round job
	// resolves for the same reason a script task does: the toolbox lives in the compiled
	// process — element ids, the modeler's documentation, the declared parameters — and
	// what the earlier rounds' calls returned lives in the container's scope. Neither is
	// anything a worker has; what it has is the model endpoint and the credential behind
	// it, and neither of those travels (ADR-0254).
	//
	// A plain ad-hoc parks no job on its container at all, so a job here is an agent
	// round by construction — and Resolve says so itself rather than trusting that.
	if node.Type == compiler.TypeAdHocSubProcess {
		r, err := agent.Resolve(rd, cp, ei, jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		// What the run's record adds: which round this is, the earlier rounds to put
		// in front of the model again, and what has changed since it was last told
		// (ADR-0567).
		r.Request = agent.WithTranscript(r.Request, s.store, cp, ei.ProcessInstanceKey, jv.ElementInstanceKey,
			agent.ContextLimit(cp, ei.ElementId), s.openAgentRunForReplay)
		return &connectorPayload{Kind: "agent", Fields: agent.ResolveJobPayload(r)}
	}
	// A *central* business rule task resolves too, so the gate admits both node types
	// and the switch below decides. A *local* decision is a business rule task as
	// well and deliberately has no arm: it is evaluated in the engine by a library,
	// which is exactly what ADR-0233's carve-out keeps there.
	if node.Type != compiler.TypeConnectorTask && node.Type != compiler.TypeBusinessRuleTask {
		return nil // a plain job-worker task: nothing authored to resolve
	}
	switch jv.JobType {
	case compiler.TemisDecisionJobTypeIndex:
		// The one arm that is not a connector task's. What a worker needs is the
		// decision id and the input context the engine built for it; what comes back
		// is more than variables, which is why this kind went last (ADR-0233).
		j, err := temis.Resolve(rd, cp, cp.BusinessRuleTask(node.Detail), ei, jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "temis", Fields: map[string]any{
			"connector": j.Connector, "decisionId": j.DecisionID,
			"inputs": j.Inputs, "resultVariable": j.Result,
		}}
	case compiler.CsvImportJobTypeIndex:
		// A source that names a document is not read here: this runs on the run loop,
		// and reading a document is file or network I/O. The payload carries the
		// document's id instead, and the Worker Instance reads it under the job's lease
		// (POST /api/v1/jobs/{key}/documents/{id},
		// ADR-0543).
		j, err := csvimport.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			// The worker will fail the job with a message of its own; refusing to lease
			// here would park the token with nothing said about why.
			return nil
		}
		return &connectorPayload{Kind: "csv", Fields: map[string]any{
			"source": j.Source, "sourceDocument": j.SourceDocument, "delimiter": j.Delimiter, "hasHeader": j.HasHeader,
			"columns": j.Columns, "resultVariable": j.Result,
			"format": j.Format, "operation": j.Operation,
			// apply-corrections (ADR-0548, S2): the corrected records or the file they are
			// in, the lines to drop, the file's name and this server's document budget.
			"corrections": j.Corrections, "correctionsDocument": j.CorrectionsDocument,
			"drop": j.Drop, "documentName": j.DocumentName,
			"documentLimit": s.budgets().Document,
		}}
	case compiler.LdifJobTypeIndex:
		// A pure transform: what travels is the file text (or the entries) and the
		// format, and there is no credential to leave behind.
		j, err := ldif.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "ldif", Fields: map[string]any{
			"format": j.Format, "operation": j.Operation,
			"source": j.Source, "resultVariable": j.Result,
		}}
	case compiler.MailJobTypeIndex:
		// The message travels; the SMTP host and password do not. What names the
		// credential is the worker's name, which the worker resolves against its
		// own configuration — the whole of ADR-0168's decision, in one field.
		j, err := mail.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey, mailDirectory{s})
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "mail", Fields: map[string]any{
			"connector": j.Connector, "from": j.From, "to": j.To, "cc": j.Cc, "bcc": j.Bcc,
			"subject": j.Subject, "body": j.Body, "html": j.HTML, "messageId": j.MessageID,
			// The mailbox half (ADR-0438): what to do and to which
			// message — never how to reach the mailbox, which the worker holds.
			"operation": j.Operation, "folder": j.Folder, "target": j.Target,
			"destination": j.Destination, "maxResults": j.MaxResults,
			"includeBody": j.IncludeBody, "unreadOnly": j.UnreadOnly,
			// A get's HTML body (ADR-0489).
			"includeHtml":    j.IncludeHTML,
			"resultVariable": j.ResultVariable,
			// The documents half (ADR-0478): which
			// attachment, which types the task accepts, and for an export the S3
			// Worker's *name* and where in it — never its access key.
			"attachment": j.Attachment, "allowedTypes": j.AllowedTypes,
			"store": j.Store, "bucket": j.Bucket, "key": j.Key,
			"errorCodes": j.ErrorCodes,
			// Why the task could not be resolved — the answer link a mail is for
			// (ADR-0523); the worker fails the job with it.
			"resolveError": j.ResolveError,
			// What a preview must not keep: a password link
			// (ADR-0526).
			"withhold": j.Withhold,
		}}
	case compiler.RemedyJobTypeIndex:
		// The form and its field values travel; the AR System base URL and the service
		// account's password do not. Remedy is mail's situation exactly — one
		// operator-managed instance behind a name (ADR-0106) — so what names the
		// credential is the worker's name, resolved against the worker's own
		// configuration.
		j, err := remedy.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "remedy", Fields: map[string]any{
			"connector": j.Connector, "form": j.Form, "values": j.Values,
			"requestId": j.RequestID, "resultVariable": j.ResultVariable,
		}}
	case compiler.JiraJobTypeIndex:
		// The operation and its values travel; the site URL and the {email, apiToken}
		// or personal-access token do not. Jira is Remedy's situation exactly — one
		// operator-managed instance behind a name (ADR-0201) — so what names the
		// credential is the worker's name, resolved against the worker's own
		// configuration. That is also what lets the worker operate as a different
		// Atlassian account from anything the engine holds.
		j, err := jira.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "jira", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "issue": j.Issue,
			"project": j.Project, "issueType": j.IssueType, "summary": j.Summary,
			"description": j.Description, "transition": j.Transition, "comment": j.Comment,
			"assignee": j.Assignee, "jql": j.JQL, "query": j.Query, "maxResults": j.MaxResults,
			"fields": j.Fields, "requestId": j.RequestID, "resultVariable": j.ResultVariable,
		}}
	case compiler.AiTaskJobTypeIndex:
		// The question travels; the endpoint, the credential and the wire format do not
		// (ADR-0168). The *model* does — it is authored on the element, because which
		// model a step asks is what the step is about, not what the deployment is
		// (ADR-0256) — and so does the prompt with its FEEL already evaluated against
		// the variables the task sees, which is engine work by necessity.
		//
		// This is the agent's second job type, not a discriminator inside its first: an
		// ai task completes with variables through the ordinary job path, while an agent
		// round's completion carries tool calls the engine turns into activations
		// (ADR-0253/0254). Two arms rather than one payload nobody can read without
		// knowing which it is.
		//
		// Through rd like every other arm: the prompt is one of the worker-evaluated
		// expressions compiler/personal.go exempts, and that exemption only holds while
		// it is evaluated over the plaintext of a declared personal value (ADR-0314).
		j, err := agent.ResolveTask(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "agent", Fields: agent.TaskJobPayload(j)}
	case compiler.GoogleSheetsJobTypeIndex:
		// The operation, the spreadsheet, the range and the already-projected rows
		// travel; the service account's private key does not. Google Sheets is Jira's
		// situation exactly — one operator-managed credential behind a name
		// (ADR-0235) — so what travels is the *Worker's* name,
		// resolved against the Worker Instance's own configuration. That is also what
		// lets it act as a different Google identity from anything the engine holds.
		j, err := googlesheets.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "googlesheets", Fields: map[string]any{
			"connector": j.Worker, "operation": j.Operation, "spreadsheet": j.Spreadsheet,
			"sheet": j.Sheet, "range": j.Range, "title": j.Title, "folder": j.Folder,
			"values": j.Values, "input": j.Input, "header": j.Header,
			"requestId": j.RequestID, "resultVariable": j.ResultVariable,
		}}
	case compiler.DiscordJobTypeIndex:
		// The channel, the message and the body travel; the bot token does not exist
		// here to travel. Same split as Jira's above (ADR-0258).
		j, err := discord.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "discord", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "channel": j.Channel,
			"message": j.Message, "content": j.Content, "name": j.Name,
			"after": j.After, "maxResults": j.MaxResults, "fields": j.Fields,
			"nonce": j.Nonce, "resultVariable": j.ResultVariable,
		}}
	case compiler.S3JobTypeIndex:
		// The bucket, the key and — for a put — the document travel; the access key does
		// not exist here to travel. Same split as Jira's above
		// (ADR-0442), and with one consequence this kind has that
		// the others do not: on an offloaded installation the *bytes* of a put go from
		// the worker to the store, so the engine only ever held the variable they were
		// composed from.
		j, err := s3.Resolve(s.store, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "s3", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "bucket": j.Bucket,
			"key": j.Key, "content": j.Content, "contentType": j.ContentType,
			"encoding": j.Encoding, "prefix": j.Prefix, "delimiter": j.Delimiter,
			"startAfter": j.StartAfter, "maxKeys": j.MaxKeys,
			"sourceBucket": j.SourceBucket, "sourceKey": j.SourceKey,
			"expiresIn": j.ExpiresIn, "metadata": j.Metadata,
			"resultVariable": j.ResultVariable,
		}}
	case compiler.MsSqlJobTypeIndex, compiler.MariaDBJobTypeIndex, compiler.PostgresJobTypeIndex:
		// The statement and its bound parameters travel; the DSN does not exist here
		// to travel. SQL is the first kind with no in-process handler at all, so this
		// is not one of two paths that could drift — it is the only one (ADR-0173).
		j, err := sqldb.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: j.Product, Fields: map[string]any{
			"connector": j.Connector, "product": j.Product, "operation": j.Operation,
			"statement": j.Statement, "params": j.Params, "named": j.Named,
			"maxRows": j.MaxRows, "resultVariable": j.ResultVariable,
			// A query written as a document, with this server's document budget
			// (docs/planning/ad-search-as-document.md, S3).
			"asDocument": j.AsDocument, "documentName": j.DocumentName,
			"documentLimit": s.budgets().Document,
		}}
	case compiler.AdJobTypeIndex:
		// AD authors its own server (ADR-0166), so unlike mail the endpoint travels.
		// What does not is the bind password: the *reference* travels and whoever runs
		// the job resolves it, so an offloaded AD task never reads the engine's vault
		// (ADR-0168).
		j, err := ad.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "ad", Fields: map[string]any{
			// The worker name, for a task that addresses a Console-configured
			// directory instead of carrying its own url (ADR-0206): the worker holds
			// that directory's URL and credentials under this name, so without it the
			// job reaches a worker with nothing to dial.
			"connector": j.Connector,
			"url":       j.URL, "bindDN": j.BindDN, "bindSecretRef": j.BindSecret,
			"startTLS": j.StartTLS, "operation": j.Operation, "dn": j.DN,
			"memberDN": j.MemberDN, "newDN": j.NewDN, "newPassword": j.NewPassword,
			"attributes": j.Attributes, "baseDN": j.BaseDN, "filter": j.Filter,
			"scope": j.Scope, "cookie": j.Cookie, "cookieVariable": j.CookieVariable,
			"maxEntries": j.MaxEntries, "objectSecurity": j.ObjectSecurity,
			"resultVariable": j.ResultVariable,
			// A search's attribute selection and the variable its found goes to on its
			// own (ADR-0166, amended 2026-11-03).
			"select": j.Select, "foundVariable": j.FoundVariable,
			// A search written as a document, and the file's name
			// (docs/planning/ad-search-as-document.md). Left out, a Worker Instance
			// would write the whole result into the variable instead.
			"asDocument": j.AsDocument, "documentName": j.DocumentName,
			// The document budget this server holds an upload to, so a Worker Instance
			// checks the search against the limit the upload will meet rather than
			// against a default of its own.
			"documentLimit": s.budgets().Document,
		}}
	case compiler.LdapJobTypeIndex:
		// LDAP authors its own server (ADR-0154), so like AD the endpoint travels and
		// the credentials do not: the bind-password and client-certificate
		// *references* travel and whoever runs the job resolves them, so an offloaded
		// LDAP task never reads the engine's vault (ADR-0168).
		j, err := ldap.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "ldap", Fields: map[string]any{
			"url": j.URL, "startTLS": j.StartTLS, "bindDN": j.BindDN,
			"bindSecretRef": j.BindSecret, "clientCertSecretRef": j.ClientCertSecret,
			"operation": j.Operation, "dn": j.DN, "attributes": j.Attributes,
			"newPassword": j.NewPassword, "baseDN": j.BaseDN, "scope": j.Scope,
			"filter": j.Filter, "pageSize": j.PageSize, "maxEntries": j.MaxEntries,
			"resultVariable": j.ResultVariable,
			// A search's attribute selection, and the search written as a document with
			// this server's document budget (docs/planning/ad-search-as-document.md, S3).
			"select": j.Select, "asDocument": j.AsDocument, "documentName": j.DocumentName,
			"documentLimit": s.budgets().Document,
		}}
	case compiler.SoapJobTypeIndex:
		// REST's arm exactly, and for REST's reason: everything about the call is model
		// data and travels resolved, while the credential behind authSecret stays a
		// reference for whoever runs the job to resolve (ADR-0168).
		j, err := soap.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "soap", Fields: map[string]any{
			"endpoint": j.Endpoint, "operation": j.Operation, "action": j.Action,
			"version": j.Version, "body": j.Body, "auth": j.Auth,
			"resultVariable": j.Result,
		}}
	case compiler.SharePointJobTypeIndex, compiler.SharePointOpsJobTypeIndex:
		// Jira's arm exactly, and for Jira's reason: the task names its instance, and
		// the Graph endpoint and OAuth bundle stay with the worker — a URL is half a
		// credential (ADR-0141/0168). The operation, the site, the list and the values
		// it takes are model data and travel. Both job types share the arm: which one a
		// job carries decides which workers lease it, not what it says.
		j, err := sharepoint.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "sharepoint", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "site": j.Site,
			"list": j.List, "itemId": j.ItemID, "path": j.Path, "fields": j.Fields,
			"content": j.Content, "encoding": j.Encoding, "filter": j.Filter,
			"select": j.Select, "pageToken": j.PageToken, "maxResults": j.MaxResults,
			"quotaGB": j.QuotaGB, "warningPercent": j.WarningPercent,
			"requestId": j.RequestID, "resultVariable": j.Result,
			// The codes the process catches travel, because a worker has no compiled
			// process to ask whether a refusal is a path or a failure (ADR-0461).
			"errorCodes": j.ErrorCodes,
		}}
	case compiler.ScimJobTypeIndex:
		// The authored operation and its operands travel, not the method and URL
		// derived from them: a parked job's payload is read by an operator, and the
		// derivation's own failure cases (a get with no id) belong where both halves
		// reach them (ADR-0168).
		j, err := scim.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "scim", Fields: map[string]any{
			"operation": j.Operation, "baseUrl": j.BaseURL, "resource": j.Resource,
			"resourceId": j.ResourceID, "filter": j.Filter, "body": j.Body,
			"auth": j.Auth, "idempotencyKey": j.IdempotencyKey,
			"resultVariable": j.Result,
		}}
	case compiler.EntraJobTypeIndex:
		// The operation and the ids travel; the tenant's app credential does not
		// exist here to travel. Worker-only, like the SQL kinds (ADR-0172).
		j, err := entra.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "entra", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "userId": j.UserID,
			"groupId": j.GroupID, "attributes": j.Attributes, "newPassword": j.NewPassword,
			"filter": j.Filter, "select": j.Select, "pageSize": j.PageSize, "maxUsers": j.MaxUsers,
			"search": j.Search, "advancedQuery": j.Advanced, "deltaLink": j.DeltaLink,
			// keep travels so the worker filters each delta page before it answers: only
			// what it keeps ever reaches a completion, and so the log
			// (ADR-0553).
			"keep":           j.Keep,
			"resultVariable": j.ResultVariable, "errorCodes": j.ErrorCodes,
		}}
	case compiler.ExchangeJobTypeIndex:
		// Entra's arm with Exchange's operation: the operation and its evaluated
		// parameters travel, and nothing that says how to reach the organization — that
		// and the credential exist only on the worker. Which cmdlet the operation becomes
		// is the worker's to decide too, because it depends on the organization's target
		// (ADR-0462).
		j, err := exchange.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "exchange", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "cmdlet": j.Cmdlet,
			"parameters": j.Parameters, "maxResults": j.MaxResults,
			"resultVariable": j.ResultVariable,
		}}
	case compiler.SharePointServerJobTypeIndex:
		// The operation and its evaluated parameters travel, and the codes the process
		// catches (ADR-0461); the web application and the account are the worker's.
		j, err := sharepointserver.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "sharepointserver", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "parameters": j.Parameters,
			"resultVariable": j.ResultVariable, "errorCodes": j.ErrorCodes,
		}}
	case compiler.TeamsPhoneJobTypeIndex:
		// The operation and its values travel; the tenant's app certificate does not
		// exist here to travel. Worker-only, like Entra (ADR-0463). The codes the process
		// catches travel too, for the reason a script task's do: they are what makes a
		// refusal a BPMN error rather than a failure, and a worker has no compiled process
		// to ask (ADR-0461).
		j, err := teamsphone.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "teamsphone", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "args": j.Args,
			"resultVariable": j.ResultVariable, "errorCodes": j.ErrorCodes,
		}}
	case compiler.GoogleContactsJobTypeIndex:
		// Exchange's arm with an address book's operation: the evaluated values travel,
		// and nothing that says whose address book or as whom — that and the credential
		// exist only on the worker (ADR-0476). The codes the
		// process catches travel too, so a missing contact can take the process's path
		// for it (ADR-0461).
		j, err := googlecontacts.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "googlecontacts", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "contactId": j.ContactID,
			"query": j.Query, "field": j.Field, "group": j.Group, "contact": j.Contact,
			"maxResults": j.MaxResults, "resultVariable": j.ResultVariable, "errorCodes": j.ErrorCodes,
		}}
	case compiler.CardDAVJobTypeIndex:
		// Google Contacts' arm with a CardDAV address book: the evaluated values travel,
		// and nothing that says which server or as whom (ADR-0490). The
		// create key does: it is derived from this installation's node id and the job key,
		// so a create repeated after a lease elapsed names the contact the first round
		// made, and no other installation's job names the same one.
		j, err := carddav.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey, jobKey, s.nodeID)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "carddav", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "contactId": j.ContactID,
			"query": j.Query, "field": j.Field, "group": j.Group, "contact": j.Contact,
			"maxResults": j.MaxResults, "resultVariable": j.ResultVariable, "errorCodes": j.ErrorCodes,
			"createKey": j.CreateKey,
		}}
	case compiler.CalendarJobTypeIndex:
		// CardDAV's arm for a calendar: the evaluated input travels, and nothing that
		// says which provider or as whom (ADR-0552). The create key
		// does, so a reservation repeated after a lease elapsed finds the placeholder the
		// first round made. The fields are the resolved job's own, marshalled rather than
		// listed, so the arm cannot send a field the job lacks or drop one it carries.
		j, err := calendar.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey, jobKey, s.nodeID)
		if err != nil {
			return nil
		}
		raw, err := json.Marshal(j)
		if err != nil {
			return nil
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil
		}
		return &connectorPayload{Kind: "calendar", Fields: fields}
	case compiler.AtlasReportJobTypeIndex:
		// The calendar's arm for a report: the evaluated input travels, and nothing that
		// says which server or as whom (ADR-0555 §3). A report is a read, so
		// there is no create key to carry.
		j, err := atlasreport.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		raw, err := json.Marshal(j)
		if err != nil {
			return nil
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil
		}
		return &connectorPayload{Kind: "atlasreport", Fields: fields}
	case compiler.MCPJobTypeIndex:
		// An MCP task resolves like every other: the evaluated arguments travel, and
		// nothing that says where the server is or how it is spoken to. What this arm
		// adds is the Worker's say: a tool its list does not permit travels as a
		// refusal, which the worker honours by making no call
		// (ADR-0568).
		j, err := mcptool.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		j.Refused = s.mcpToolRefusal(j.Connector, j.Tool)
		raw, err := json.Marshal(j)
		if err != nil {
			return nil
		}
		// Decoded with its numbers kept as written: an argument is a process value,
		// and a float64 on the way would round a long identifier.
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var fields map[string]any
		if err := dec.Decode(&fields); err != nil {
			return nil
		}
		return &connectorPayload{Kind: "mcp", Fields: fields}
	case compiler.WikiwikibangbangJobTypeIndex:
		// The evaluated values travel, and nothing that says which wiki or as whom
		// (ADR-0498). So does whether the job has been leased
		// before: an append or a comment checks for its earlier round's write only then,
		// and the lease epoch is a fact of the job the worker does not otherwise read.
		j, err := wikiwikibangbang.Resolve(rd, cp, cp.ConnectorTask(node.Detail), jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		j.Redelivered = jv.LeaseEpoch > 1
		return &connectorPayload{Kind: "wikiwikibangbang", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "item": j.Item, "space": j.Space,
			"itemType": j.ItemType, "parent": j.Parent, "title": j.Title, "properties": j.Properties,
			"matchField": j.MatchField, "labels": j.Labels, "text": j.Text, "blocks": j.Blocks,
			"transition": j.Transition, "comment": j.Comment, "query": j.Query,
			"importConnector": j.ImportConnector,
			"maxResults":      j.MaxResults, "resultVariable": j.ResultVariable, "errorCodes": j.ErrorCodes,
			"redelivered": j.Redelivered,
		}}
	case compiler.ClioWriteJobTypeIndex, compiler.ClioQueryJobTypeIndex, compiler.ClioReadJobTypeIndex:
		// One arm for the three clio operations: the resolved job says which it is, so
		// a worker dispatches on the payload rather than on a job-type index it would
		// have to keep in step with the compiler. The endpoint and token stay with the
		// worker under the connector's name (ADR-0036/0168); what travels is what only
		// the engine has — including a write's event body, which is the task's input
		// mappings or the variables it sees, and exists nowhere but in engine state.
		j, err := clio.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "clio", Fields: map[string]any{
			"connector": j.Connector, "operation": j.Operation, "subject": j.Subject,
			"eventType": j.EventType, "query": j.Query, "reduceSpec": j.ReduceSpec,
			"limit": j.Limit, "data": j.Data, "idempotencyKey": j.IdempotencyKey,
			"resultVariable": j.Result,
		}}
	case compiler.WebScrapeJobTypeIndex:
		// No credential at all here — what the worker adds is network reach. A page
		// only reachable from somewhere the engine is not is the case for moving it.
		j, err := webscrape.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "webscrape", Fields: map[string]any{
			"url": j.URL, "selector": j.Selector, "attribute": j.Attribute,
			// format and maxItems are compile-time structural data (ADR-0190) and
			// decide what the worker *does*: without the format it fetches a feed as
			// HTML and compiles the (empty) selector, which fails the job with a
			// complaint about a CSS selector the task never authored. fields decides
			// the same for the result's *shape* — objects or strings
			// (ADR-0231).
			"format": j.Format, "maxItems": j.MaxItems,
			"fields": j.Fields, "absoluteLinks": j.AbsoluteLinks, "plainText": j.PlainText,
			"resultVariable": j.Result,
		}}
	case compiler.RestJobTypeIndex:
		// The authored auth travels — its type, username, api-key header name, OAuth
		// endpoint and the *reference* naming the secret. The secret behind that
		// reference does not: the worker resolves it from its own store.
		j, err := rest.Resolve(rd, cp, cp.ConnectorTask(node.Detail), ei, jv.ElementInstanceKey, jobKey)
		if err != nil {
			return nil
		}
		return &connectorPayload{Kind: "rest", Fields: map[string]any{
			"method": j.Method, "url": j.URL, "headers": j.Headers, "query": j.Query,
			"body": j.Body, "auth": j.Auth, "idempotencyKey": j.IdempotencyKey,
			"resultVariable": j.Result,
		}}
	}
	return nil
}

// holdsLease reports whether a worker's report may be trusted: the job must be
// leased right now, to that worker, under the very lease the token names.
//
// The token is what the worker id cannot supply. Two instances of one worker
// deployment share a name, so when the first one's lease elapses and the second
// takes the job, a late report from the first still presents the right *name*.
// The epoch moves with every lease, so the stale report names a lease the job has
// left behind and is refused (ADR-0007's fencing item).
func holdsLease(jv *model.JobValue, worker string, token uint64) bool {
	return jv.LeaseExpiresAt != 0 && jv.Assignee == worker && jv.LeaseEpoch == token && token != 0
}

// pulledJob reads one leased job back out of state, with the element it sits on
// and the variables visible there. It reads the lease deadline back rather than
// recomputing it: the engine froze that value from its own clock, and it is what
// the worker has to trust (invariant I6). Runs on the run-loop goroutine.
func (s *Server) pulledJob(jobKey uint64, typeName string) (pulledJob, bool) {
	jv, ok, err := s.store.GetJob(jobKey)
	if err != nil || !ok {
		return pulledJob{}, false
	}
	j := pulledJob{
		JobKey:             jobKey,
		Type:               typeName,
		ProcessInstanceKey: jv.ProcessInstanceKey,
		ElementInstanceKey: jv.ElementInstanceKey,
		Retries:            jv.Retries,
		LeaseExpiresAt:     jv.LeaseExpiresAt,
		LeaseToken:         jv.LeaseEpoch,
		IdempotencyKey:     idempotencyKey(s.nodeID, jobKey),
		Variables:          map[string]any{},
	}
	if ei, ok, err := s.store.GetElementInstance(jv.ElementInstanceKey); err == nil && ok {
		j.ProcessDefKey = ei.ProcessDefKey
		if d, dok := s.deployments[ei.ProcessDefKey]; dok {
			j.ElementID = d.cp.ElementBpmnId(ei.ElementId)
			j.Connector = s.resolveConnectorTask(jobKey, jv, ei, d.cp)
		}
	}
	// The task's own scope chain, so an input mapping shadows the instance value — read
	// through the opening reader, because the payload handed to a worker is one of the two
	// edges ADR-0314 permits plaintext at. A worker that received the envelope would
	// either send ciphertext to the far end or fail on it, and either way the transform
	// the record moves *into* the worker could not be written.
	if err := state.VisibleVariables(s.personalReader(s.store), jv.ElementInstanceKey, func(v *model.VariableValue) error {
		j.Variables[v.Name] = nativeVar(v)
		return nil
	}); err != nil {
		// The one read failure worth naming: a value whose data subject has been erased
		// cannot be opened, so this job cannot be handed out at all. ADR-0314 accepts
		// that consequence — an erased subject's live instance can no longer provision —
		// but it must not be silent, or a worker polls forever with nothing saying why.
		logging.Warn(logging.PersonalValueUnreadable, "withholding a job whose variables cannot be read",
			slog.Uint64("jobKey", jobKey), slog.String("reason", err.Error()))
		return pulledJob{}, false
	}
	return j, true
}

func (s *Server) handleActivateJob(w http.ResponseWriter, r *http.Request) {
	key, err := strconv.ParseUint(r.PathValue("key"), 10, 64)
	if err != nil {
		httpapi.Error(w, http.StatusBadRequest, "invalid job key")
		return
	}
	var body struct {
		Worker  string `json:"worker"`
		LeaseMs int64  `json:"leaseMs"`
	}
	// An empty body is a valid activation: an anonymous worker taking the default lease.
	if err := json.NewDecoder(httpapi.LimitBody(w, r, s.budgets().Request)).Decode(&body); err != nil && err != io.EOF {
		if httpapi.BodyTooLarge(w, err) {
			return
		}
		httpapi.Error(w, http.StatusBadRequest, "invalid JSON body: "+err.Error())
		return
	}
	lease := defaultJobLease
	if body.LeaseMs > 0 {
		lease = time.Duration(body.LeaseMs) * time.Millisecond
	}
	if lease > maxJobLease {
		httpapi.Error(w, http.StatusBadRequest,
			"leaseMs is longer than the "+maxJobLease.String()+" maximum; a lease is what returns a job from a dead worker")
		return
	}

	var (
		found  bool
		held   bool
		expiry int64
		runErr error
	)
	s.do(func() {
		jv, ok, err := s.store.GetJob(key)
		if err != nil || !ok {
			return
		}
		found = true
		if jv.LeaseExpiresAt != 0 {
			held = true // another worker holds it; its lease has to elapse first
			return
		}
		s.proc.ActivateJob(key, body.Worker, int64(lease))
		// As above: a lease unblocks no in-process handler, so applying the command is
		// the whole of the work and it belongs on the loop.
		runErr = s.proc.RunUntilIdle()
		if runErr != nil {
			return
		}
		// Read back what was committed rather than recomputing the deadline here: the
		// handler froze it from the engine's clock, and that is the value the worker has
		// to trust (invariant I6).
		if jv, ok, err := s.store.GetJob(key); err == nil && ok {
			expiry = jv.LeaseExpiresAt
		}
	})
	switch {
	case runErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "activate job: "+runErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no job with that key")
	case held:
		httpapi.Error(w, http.StatusConflict, "another worker holds this job; its lease has not elapsed yet")
	default:
		httpapi.JSON(w, http.StatusOK, map[string]any{
			"jobKey": key, "worker": body.Worker, "leaseExpiresAt": expiry,
		})
	}
}
