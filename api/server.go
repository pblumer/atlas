// Package api is the single-binary server surface for Atlas: it embeds one
// engine.Processor behind an HTTP API and serves an embedded web UI, so a single
// self-contained binary can deploy BPMN models, run instances, and (as the UI
// grows) view them in a browser. See ADR-0011.
//
// # Respecting the single-writer invariant
//
// The engine is a single-writer partition (invariant I3): exactly one goroutine
// may touch a partition's processor and state. HTTP handlers, by contrast, run
// concurrently. The Server bridges the two by owning a run loop goroutine that is
// the sole toucher of the processor; handlers submit closures to it via do and
// block for the result. No processor method is ever called from a handler
// goroutine directly.
//
// # Scope of the skeleton
//
// This is the Milestone S skeleton (ROADMAP.md): deploy XML, create an instance,
// read stats, health, and a static UI shell. Deployments are durable via an
// on-disk sidecar store (ADR-0019) reloaded on startup, so diagrams, versions,
// and recovered instances survive a restart; the eventual event-sourced
// deployment path arrives with the Milestone 4 public API. Workers take jobs over
// the same HTTP API, by the leased, at-least-once protocol of ADR-0007: they lease
// by type (POST /jobs/activate, long-polling), and report complete, fail or a BPMN
// error with the lease token the activation returned. An operator can finish or
// fail a parked job by hand on the same routes, with a reason recorded for audit.
package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"embed"
	"encoding/hex"
	"fmt"
	"github.com/pblumer/atlas/api/sidecar"
	"github.com/pblumer/atlas/workertype/install"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pblumer/atlas"
	"github.com/pblumer/atlas/api/capability"
	"github.com/pblumer/atlas/api/collab"
	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/identity"
	"github.com/pblumer/atlas/api/infomodel"
	"github.com/pblumer/atlas/api/knowledge"
	"github.com/pblumer/atlas/api/knowledge/ontology"
	"github.com/pblumer/atlas/api/objectauth"
	"github.com/pblumer/atlas/api/panorama"
	"github.com/pblumer/atlas/api/policy"
	"github.com/pblumer/atlas/api/pubinterface"
	"github.com/pblumer/atlas/api/runloop"
	"github.com/pblumer/atlas/api/startfavourites"
	"github.com/pblumer/atlas/api/startgrant"
	"github.com/pblumer/atlas/api/storage"
	"github.com/pblumer/atlas/api/taskfolder"
	"github.com/pblumer/atlas/api/userprefs"
	"github.com/pblumer/atlas/authz"
	"github.com/pblumer/atlas/checkpoint"
	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/connector/ad"
	"github.com/pblumer/atlas/connector/clio"
	"github.com/pblumer/atlas/connector/csvimport"
	"github.com/pblumer/atlas/connector/discord"
	"github.com/pblumer/atlas/connector/envname"
	"github.com/pblumer/atlas/connector/googlesheets"
	"github.com/pblumer/atlas/connector/jira"
	"github.com/pblumer/atlas/connector/ldap"
	"github.com/pblumer/atlas/connector/ldif"
	"github.com/pblumer/atlas/connector/mail"
	"github.com/pblumer/atlas/connector/remedy"
	"github.com/pblumer/atlas/connector/rest"
	"github.com/pblumer/atlas/connector/s3"
	"github.com/pblumer/atlas/connector/scim"
	"github.com/pblumer/atlas/connector/script"
	"github.com/pblumer/atlas/connector/sharepoint"
	"github.com/pblumer/atlas/connector/soap"
	"github.com/pblumer/atlas/connector/sqldb"
	"github.com/pblumer/atlas/connector/temis"
	"github.com/pblumer/atlas/connector/webscrape"
	"github.com/pblumer/atlas/dmn"
	"github.com/pblumer/atlas/engine"
	"github.com/pblumer/atlas/internal/diskspace"
	"github.com/pblumer/atlas/job"
	"github.com/pblumer/atlas/jobtype"
	"github.com/pblumer/atlas/limits"
	"github.com/pblumer/atlas/logging"
	"github.com/pblumer/atlas/metrics"
	"github.com/pblumer/atlas/model"
	"github.com/pblumer/atlas/opensearch"
	"github.com/pblumer/atlas/playground"
	"github.com/pblumer/atlas/promquery"
	"github.com/pblumer/atlas/state"
	"github.com/pblumer/atlas/tracing"

	"github.com/pblumer/atlas/api/catalog"
	"github.com/pblumer/atlas/api/contentsource"
	"github.com/pblumer/atlas/api/decisiondoc"
	"github.com/pblumer/atlas/api/feelgen"
	"github.com/pblumer/atlas/api/formavailability"
	"github.com/pblumer/atlas/api/formdecision"
	"github.com/pblumer/atlas/api/formgen"
	"github.com/pblumer/atlas/api/formlookup"
	"github.com/pblumer/atlas/api/mihistory"
	"github.com/pblumer/atlas/api/order"
	playgroundapi "github.com/pblumer/atlas/api/playground"
	"github.com/pblumer/atlas/api/processdoc"
	"github.com/pblumer/atlas/api/releasenotes"
	"github.com/pblumer/atlas/api/servicereport"
	"github.com/pblumer/atlas/api/token"
	"github.com/pblumer/atlas/api/vault"
	"github.com/pblumer/atlas/api/workerquery"
)

// dmnResolverFromEnv picks the DMN model source. When ATLAS_DMN_RESOLVER_URL is
// set, models are fetched from that temis model service (with an optional bearer
// token from ATLAS_DMN_RESOLVER_TOKEN); otherwise the zero-config on-disk folder
// dir is used. Both satisfy dmn.Resolver (ADR-0034/0014).
func dmnResolverFromEnv(dir string) dmn.Resolver {
	if base := strings.TrimSpace(os.Getenv("ATLAS_DMN_RESOLVER_URL")); base != "" {
		return dmn.ServiceResolver{
			BaseURL: base,
			Token:   strings.TrimSpace(os.Getenv("ATLAS_DMN_RESOLVER_TOKEN")),
		}
	}
	return dmn.DirResolver{Dir: dir}
}

// temisRegistryFromEnv builds a temis decision-worker registry from the
// environment alone (the pre-managed mechanism, ADR-0041's env secret model):
// ATLAS_TEMIS_CONNECTORS lists names, and per name N, ATLAS_TEMIS_<N>_URL /
// ATLAS_TEMIS_<N>_TOKEN configure it. Managed workers are layered on
// top of this by [Server.buildTemisClients]; this helper is the env-only base.
func temisRegistryFromEnv() *temis.Registry {
	reg := temis.NewRegistry()
	reg.Replace(envTemisClients())
	return reg
}

// connectorEnvKey normalizes a worker name into its environment-variable
// fragment: upper-case, with each run of non-alphanumeric characters collapsed to
// a single underscore and leading/trailing underscores trimmed.
//
// The fold itself is [envname.Key], because a worker reads the variables this
// renders and a worker has to name the one it could not resolve. Three packages
// applying the same rule separately is a bug an operator meets as "I set that
// variable and it still says it is missing".
func connectorEnvKey(name string) string { return envname.Key(name) }

//go:embed web
var webFS embed.FS

// Version is the Atlas product version reported to the UI and the CLI. It is
// UI/display metadata only and unrelated to a deployment's process version.
//
// It is a var, not a const, so a release build can stamp the tag into it with
//
//	go build -ldflags "-X github.com/pblumer/atlas/api.Version=0.34.0"
//
// A plain checkout build keeps the "-dev" suffix; the exact commit is always
// available from the embedded VCS metadata (see buildInfo).
var Version = "0.34.0-dev"

// deployment is the server-side record of a deployed definition. The compiled
// process itself lives in the processor; here we keep the metadata the UI needs
// plus the original XML so the viewer can render it. DeployedAt is server-side
// display metadata (wall-clock at deploy time), not engine state.
type deployment struct {
	Key        uint64
	ProcessID  string
	Name       string // human-readable <process name="…">, for display
	Version    int32
	DeployedAt int64  // unix seconds, for the UI's "last changed" column
	ProjectID  string // project the deployment's draft belonged to, "" when none
	DeployedBy string // account that deployed it, "" when unknown (ADR-0205)
	xml        []byte
	cp         *compiler.CompiledProcess // for the live overlay's element-id mapping
	// inactive mirrors the persisted deactivation flag (ADR-0119) so the process
	// listing can report it without re-reading the sidecar. The processor holds the
	// authoritative gate; this is the display copy, kept in sync on toggle and load.
	inactive bool
	// diagramUpdatedAt / diagramUpdatedBy mirror the persisted stamp of the last
	// layout-only adjustment (ADR-0251), so the process
	// listing can say the picture is no longer the deployed one without re-reading
	// the sidecar. Zero and empty for a diagram nobody has adjusted.
	diagramUpdatedAt int64
	diagramUpdatedBy string
	// poolCount is how many pools xml declares, read once by pools: a deployed body
	// only ever changes its diagram (handleUpdateProcessDiagram), never its pools.
	poolCount  int
	poolsKnown bool
}

// pools is how many <participant> pools the deployed model declares. Counted on the
// first call and kept, because the process list asks for every deployment on every
// call and parsing each model again held the run loop. Run-loop goroutine only.
func (d *deployment) pools() int {
	if !d.poolsKnown {
		d.poolCount, d.poolsKnown = collaborationParticipants(d.xml), true
	}
	return d.poolCount
}

// Server hosts the engine behind an HTTP surface. Construct it with New, mount
// Handler on an http.Server, and call Close to stop the run loop.
type Server struct {
	proc  *engine.Processor
	store *state.Store

	// blueprints is an optional immutable operator-pinned registry client. All
	// network I/O stays in HTTP handlers, outside the processor run loop.
	blueprints blueprintSource

	// limits are the installation's resource budgets: how much a caller, a called
	// service, or a running process may make this server hold at once. Every ceiling
	// in the API reads its number from here rather than from a constant beside the
	// handler, so the set is enumerable and an operator can move it (ADR-0291).
	// New defaults it to limits.Default(), so a server nobody configured has every
	// budget it always had.
	limits limits.Limits

	// dataDir is the root under which every durable store lives (the WAL, the
	// state store, and the design-time sidecar directories). The backup/restore
	// endpoints (ADR-0107) read and write the design-time subtree of it; nothing
	// else needs it, so it is set once at construction and read-only thereafter.
	dataDir string

	// nodeID is this installation's stable runtime id (ADR-0189 §6), read once at
	// construction and read-only thereafter. A CardDAV create derives its contact's name
	// from it and the job key (ADR-0490), which is why it is kept here
	// rather than read from the settings store on the run loop for every job handed out.
	nodeID string

	// runLoop is the single-writer goroutine that owns the processor, the store
	// and the registries; every handler reaches them through it (I3, ADR-0002).
	// quit stops it, and every background sweeper alongside it.
	runLoop *runloop.Loop
	quit    chan struct{}
	wg      sync.WaitGroup

	// The fields below are touched only on the run-loop goroutine (via do), so
	// they need no locking — the same single-owner discipline as process state.
	deployments map[uint64]*deployment
	order       []uint64 // deployment keys in registration order, for stable listing
	nextKey     uint64
	versions    map[string]int32 // bpmnProcessId → highest version deployed
	deploys     *deployStore     // durable sidecar for deployments (ADR-0019)
	// decisionDeploys is the durable sidecar for decision deployments — DMN models
	// published as runtime artifacts in their own right
	// (ADR-0319) — and decisionVersions the
	// per-decision-id version counter it rebuilds at startup, the decision
	// counterpart of versions above.
	decisionDeploys  *decisionStore
	decisionVersions map[string]int32
	// decisionVersionKeys maps a decision id and version to the decision deployment
	// holding it — what a fixed-version business rule task resolves to at deploy
	// time, and how an evaluation's recorded key is read back as a version
	// (ADR-0423). It follows the records
	// exactly as decisionVersions does.
	decisionVersionKeys map[string]map[int32]uint64
	// keySpace is the durable floor under nextKey: the highest definition key this
	// installation has ever issued. Without it the counter is rebuilt from the
	// surviving records, and deleting the highest-keyed one hands its key — and the
	// instance history filed under it — to the next deploy
	// (ADR-0339).
	keySpace *keySpaceStore
	// landscapes is what the Starmap last read this server's *structure* as
	// (ADR-0211 §7). It holds no health and nobody's view of anything — see
	// [meshFacts] — and it lives here, under the same single-owner discipline as the
	// registry above, which is also what makes it single-flight: two readers arriving
	// together are two loop turns, and the second finds what the first left.
	landscapes meshCollection
	// runtimeIncidents is the last exact per-definition incident count the live
	// diagram's aggregate overlay was answered from
	// (ADR-0366). Guarded by its own
	// mutex and deliberately NOT run-loop owned: the walk behind it must happen off
	// the loop (ADR-0266), so the result has no reason to travel back onto it — see
	// api/runtimeincidents.go.
	runtimeIncidents runtimeIncidentCache
	// elementNames is the BPMN id → name map of each deployed definition, parsed
	// from the stored document on first use — see api/portalprogress.go. Guarded by
	// its own mutex for the reason above: the parse grows with the document, and the
	// loop's only part in it is handing over the bytes.
	elementNames elementNameCache
	// jobTypes is the engine-wide job-type table (ADR-0007/0157). Compiled processes
	// are resolved through it at deploy and on reload so a job type index means the
	// same thing in every definition; it also turns an index on a job back into a name.
	jobTypes *jobtype.Registry
	// workers is the Workers view's runtime registry (ADR-0157): who pulled what,
	// this run. Not durable and not engine state — see api/workers.go.
	workers *workerRegistry
	// breakers holds back a failing target's jobs instead of translating its outage
	// into one incident per instance (ADR-0340). Runtime state under the same
	// single-owner discipline as the registry above — see api/workerbreaker.go.
	breakers *workerBreakers
	// gateResume is where the external pull's last *gated* scan of each job type
	// stopped, the HTTP half of the rotation the in-process runner keeps for itself.
	// See [Server.scanHeldCandidates].
	gateResume map[int32]uint64
	// serveResume is where a worker's scan for the jobs it serves last stopped, per job
	// type and worker. See [Server.scanServedCandidates].
	serveResume map[serveResumeKey]uint64
	// jobWaiters parks long-polling workers until a job of their type is durable
	// (ADR-0157). Guarded by its own mutex, deliberately NOT run-loop owned: the
	// waiting happens off the loop — see api/jobwait.go.
	jobWaiters *jobWaiters
	// driveMu serializes the scheduler halves of job driving — claiming a round and
	// applying its outcomes — and deliberately not the handlers in between, so a
	// worker waiting on a dead host no longer holds up unrelated work. See
	// [Server.drive].
	driveMu sync.Mutex
	// supervisor runs the worker processes Atlas launches itself (ADR-0157 step 7).
	// nil unless the operator asked for them on the command line — never from a
	// request, which is what keeps this from being a spawn endpoint.
	supervisor *supervisor
	// SuperviseSpecs, superviseHandles and superviseURL are what to run, read off
	// the server's own command line and held in the same order.
	SuperviseSpecs   []SuperviseSpec
	superviseHandles [][]string
	superviseURL     string
	// workerTypesDir holds installed Worker Type artifacts, and installedTypes is its
	// store, opened in New; allowUnsignedWorkerTypes admits unsigned ones, for
	// development only (ADR-0535, migration step 3). See [WithInstalledWorkerTypes].
	workerTypesDir           string
	installedURL             string
	allowUnsignedWorkerTypes bool
	installedTypes           *install.Store
	// installedWorkers are the configured Workers of installed Worker Types, run-loop
	// owned like the other design-time stores (ADR-0535 §4).
	installedWorkers *sidecar.Store[installedWorker]
	// offloadedKinds are the managed Worker Types this server does not serve
	// itself; their jobs park for an external worker. See [WithOffloadedConnectorKinds].
	offloadedKinds []string
	drafts         *draftStore // durable sidecar for saved-but-not-deployed diagrams
	// targetClient calls another Atlas — a deployment target (ADR-0129). It is set
	// only where the operator named certificate authorities of their own with
	// --tls-ca; nil means the default client, verifying against the host's roots
	// (ADR-0191).
	targetClient *http.Client
	// operatorRoots are the host's roots with the operator's CA bundle added, where
	// --tls-ca named one, and tlsCAFile is that bundle's path. Beyond a peer Atlas
	// they count for the wiki this installation works with: the content sources read
	// it with the roots, and a supervised wikiwikibangbang worker is handed the path
	// (ADR-0561).
	operatorRoots *x509.CertPool
	tlsCAFile     string
	forms         *formStore // durable sidecar for form definitions (ADR-0028)
	// playgroundScenarios holds saved Playground runs: the requests that make one,
	// what it must show, and the last report it produced
	// (ADR-0215).
	playgroundScenarios *playgroundScenarioStore
	publicLinks         *publicLinkStore  // durable sidecar for public start links (ADR-0029)
	publicRate          *rateLimiter      // throttles the unauthenticated public endpoints
	registerRate        *rateLimiter      // throttles OAuth self-registration, on its own budget
	tokenRate           *rateLimiter      // throttles the OAuth token and revocation endpoints, on their own budget
	logins              *loginGuard       // throttles authentication attempts (see loginguard.go)
	recoveryRate        *rateLimiter      // throttles "forgot password" per address (ADR-0526)
	passwordMails       *rateLimiter      // at most one password link mailed per account per five minutes
	projects            *projectStore     // durable sidecar for projects grouping artifacts (ADR-0034)
	releases            *releaseStore     // durable sidecar for application releases (ADR-0128)
	grantAudit          *grantAuditStore  // durable sidecar for access-control history (ADR-0186)
	startGrants         *startgrant.Store // ADR-0516, run-loop owned; never accessed by engine
	deployTokenStore    *deployTokenStore // durable sidecar for peer deploy tokens (ADR-0129)
	deployTokens        *deployTokenIndex // in-memory hash->token index, read on the handler goroutine
	apiTokenStore       *apiTokenStore    // durable sidecar for machine credentials (ADR-0194)
	// directorySync holds one record: where the Entra mirror resumes from and how
	// many runs have written (ADR-0332).
	directorySync *directorySyncStore
	// pubInterfaces holds the published process interfaces of ADR-0373 — contracts,
	// their bindings and their view and send grants. Run-loop owned; the engine never
	// reads it.
	pubInterfaces *pubinterface.Store
	// inventoryLoads holds one record per target system: whether a commissioning
	// load has ever been applied for it, and what the loads amounted to
	// (ADR-0333). The inventory itself cannot answer
	// the first question — "loaded and found nothing" leaves it as empty as "never
	// loaded" — and those two call for opposite actions.
	inventoryLoads *inventoryLoadStore
	// discrepancies is the durable journal of what Atlas and the target systems
	// disagreed about (ADR-0334). Transitions rather than samples:
	// a disagreement that persists is one record whose last-seen moment moves, and
	// one that goes away is that record closed.
	discrepancies *discrepancyStore
	// recertifications is what people attested about the inventory
	// (ADR-0341): the campaigns, and the judgements made in
	// them. It answers the question the journal beside it cannot — not "is this
	// record true" but "is this right still needed", which only a person can say.
	recertifications *recertifyStore
	apiTokens        *apiTokenIndex // in-memory hash->token index, same discipline as the deploy one
	// instanceCreds are the secrets installed Worker Types' instances are launched
	// with, in memory only (instancecredential.go).
	instanceCreds *instanceCredentials
	targets       *targetStore     // durable sidecar for peer deployment targets (ADR-0129)
	appVersions   map[string]int32 // applicationId → highest release version published (ADR-0128)
	// processDocs is the documentation area as a self-contained service: it owns
	// its store and version counters and reaches shared state only through the run
	// loop it was given (ADR-0143/0147).
	processDocs  *processdoc.Service
	decisionDocs *decisiondoc.Service
	// miHistory serves the bounded multi-instance history (ADR-0517). It reads
	// only through read views taken off the run loop (miHistoryView).
	miHistory *mihistory.Service
	// identity holds linked external accounts and delegated connections and brokers
	// their credentials; policies is the policy administration point; governed is the
	// in-memory view of which Workers carry an identity policy, read by the
	// enforcement point and the completion guard without a store read
	// (ADR-0475). identity is nil when the vault is
	// disabled: a delegated credential has nowhere else it may live.
	identity *identity.Service
	policies *policy.Service
	governed atomic.Pointer[map[string]governedWorker]
	// msLink is the Microsoft account-linking flow, nil when linking is off. It is
	// swapped whole when an administrator sets linking up or removes it in the
	// Console, so a request reads it once and keeps the flow it read.
	msLink atomic.Pointer[microsoftLink]
	// msLinkStart is what the start flags said about linking (WithMicrosoftLinking).
	// Any of them given, they decide and the Console only shows them.
	msLinkStart MicrosoftLinkConfig
	// catalogs serves the self-service portal's product catalogues and the releases
	// published from them (ADR-0312). Another
	// area service on the ADR-0147 shape: its own store, the run loop for every
	// access, no engine state anywhere.
	catalogs *catalog.Service
	// reports answers the delivery report and the reports that name people
	// (ADR-0515), reaching the engine through api/shopcontract only.
	reports *servicereport.Service
	// orders serves the portal's orders: what somebody asked for, against one
	// frozen catalogue release.
	orders *order.Service
	// catalogStore and orderStore are the same two stores the services above hold,
	// kept here for one reader that is neither of them: the approval page
	// (approvals.go) joins a running task to the order it decides and the catalogue
	// that order came from, and has to do it off the run loop, because it walks the
	// open tasks (ADR-0239). Sidecar stores are written atomically and may be read
	// directly for exactly that reason — it is the same access the order service is
	// already built with (catalogStore.Release below).
	catalogStore *catalog.Store
	orderStore   *order.Store
	// contentSources configures the external sources a product's content may
	// come from, and contentRunner rechecks what was copied from them
	// (ADR-0491). With no source
	// configured the runner follows nothing and nothing else changes.
	contentSources *contentsource.Service
	contentRunner  *contentsource.Runner
	// contentTransport is the HTTP transport content-source adapters use; nil is
	// the process-wide one, which carries the outbound proxy.
	contentTransport http.RoundTripper
	// taskFolders serves the Tasks app's saved filters (ADR-0268).
	taskFolders *taskfolder.Service
	// userPrefs serves how one person reads the console — number format, time
	// zone, language (ADR-0459).
	userPrefs *userprefs.Service
	// startFavourites serves the processes each person starred on the Tasks app's
	// Start view (ADR-0466).
	startFavourites *startfavourites.Service
	// startGrantAdmin serves the administration of ADR-0516's process-scoped start
	// grants over startGrants, on the run loop.
	startGrantAdmin *startgrant.Service
	// pubInterfaceSvc serves ADR-0373's published interfaces over pubInterfaces, on
	// the run loop.
	pubInterfaceSvc *pubinterface.Service
	// formGen writes a form from a description and from the process it belongs to
	// (ADR-0260). It is the one area service that holds no run
	// loop, because it owns no state: it stores nothing, and the three closures in
	// formgeneration.go are its whole reach into this server.
	formGen *formgen.Service
	// formLookup serves a task form's remote data sources, and workerQueries the
	// Worker Instances that answer them through queryBroker — the protocol's
	// non-durable message kind beside the job (ADR-0473).
	// None of the three holds a run loop or reaches the log: a lookup is a query that
	// lives as long as the request waiting on it. formlookups.go is their whole
	// reach into this server.
	formLookup    *formlookup.Service
	workerQueries *workerquery.Service
	queryBroker   *workerquery.Broker
	lookupRate    *rateLimiter
	// formDecision gives a form field its options from a deployed DMN decision
	// (ADR-0511). It owns no state and holds no run
	// loop: formdecisions.go is its whole reach into this server.
	formDecision *formdecision.Service
	// formAvailability answers a name field's live check whether a name is still free
	// (ADR-0519), through the same broker as the form lookups. It owns no state;
	// formavailability.go is its whole reach into this server.
	formAvailability *formavailability.Service
	// feelGen writes a FEEL expression from a conversation with the author
	// (ADR-0445). Like formGen it owns no state and holds no run
	// loop; feelgeneration.go is its whole reach into this server.
	feelGen *feelgen.Service
	// feelMetrics counts what the FEEL assistant's requests came to; nil when this
	// server exports no metrics (feelgeneration.go).
	feelMetrics *feelAssistantMetrics
	// runLoopStats and engineStats are the run loop's and the writer's own histograms,
	// read back by the runtime health (runtimehealth.go); nil when this server exports
	// no metrics, because then nothing observes them.
	runLoopStats *runLoopMetrics
	engineStats  *engineMetrics
	// probeStats is the run-loop reference probe's exposition (runloopprobe.go); nil
	// when this server exports no metrics, and then no probe runs.
	probeStats *runLoopProbeMetrics
	// releaseNotes serves the Console's release notes, read from the CHANGELOG this
	// binary embeds (ADR-0444). Like formGen it
	// owns no state and holds no run loop.
	releaseNotes *releasenotes.Service
	// playground serves the Modeler's Playground area, and playgroundSessions
	// holds its live sandboxes. Each sandbox owns its own single-writer goroutine,
	// so neither field is guarded by this server's run loop (ADR-0215).
	playground         *playgroundapi.Service
	playgroundSessions *playground.Registry
	// playgroundTTL is how long an untouched sandbox is kept and playgroundSweep
	// how often the reaper looks; WithPlaygroundSessions overrides both.
	playgroundTTL, playgroundSweep time.Duration
	// panorama is the application-owned ArchiMate model library (ADR-0189),
	// isolated as a per-area service under ADR-0147.
	panorama  *panorama.Service
	infomodel *infomodel.Service
	// panoramaModels and infomodelModels are the stores behind those two services,
	// held so a favourite diagram resolves on the run loop without going back through
	// a service that would re-enter it (ADR-0460).
	panoramaModels  *panorama.Store
	infomodelModels *infomodel.Store
	// capabilities is the business-architecture registry: the business capabilities
	// an organisation must be able to perform and the value streams whose stages they
	// perform (ADR-0305). Design-time, and a
	// per-area service under ADR-0147 like the two above.
	capabilities *capability.Service
	// capabilityRecords and valueStreamRecords are the two stores behind that
	// service. The service owns writing them; the Server keeps a handle because
	// Panorama resolves a capability binding against them (ADR-0189 §4) from
	// collectBindingCatalog, which already runs on the run loop — going back through
	// the service there would re-enter the loop it is standing on.
	capabilityRecords  *capability.Store
	valueStreamRecords *capability.StreamStore
	// bundledRealizations are the realizations application bundles brought, one record
	// per application (ADR-0528). The source import
	// writes them, deleting an application removes them, and every read of the map —
	// the service, the release architecture sketch, Panorama — sees them beside the
	// capability records' own.
	bundledRealizations *capability.RealizationStore
	// remoteNodes is what peer Atlas servers last said about themselves
	// (ADR-0189 §6, P4c). It carries its own lock rather than living on the run
	// loop, because it is written by goroutines waiting on the network and putting
	// it behind the single writer would mean holding that writer across a remote
	// call. Set once before Handler is mounted; the map inside is mutated under its
	// own mutex thereafter.
	remoteNodes *remoteNodeCache

	// remoteLandscapes is what peer Atlas servers last said about their own derived
	// landscapes (ADR-0402, the estate altitude). A
	// second cache rather than a second field on the first one, because the two reads
	// cost different amounts and fail independently: a starmap this server's credential
	// may not read must not expire a descriptor that answered, or the estate would
	// report a healthy peer as gone. Same lifetime rules as remoteNodes otherwise —
	// set once before Handler is mounted, mutated under its own mutex.
	remoteLandscapes *remoteLandscapeCache

	// panoramaMesh is Panorama's derived landscape altitude (ADR-0211): a graph
	// computed from this server's own resources, never stored. Separate from the
	// model library above because declared intent and derived fact must not share
	// a surface.
	panoramaMesh     *panorama.Mesh
	systemPIDs       map[string]bool           // process ids of the bootstrap-deployed platform processes, protected from deletion (ADR-0122)
	deploySysProcs   bool                      // opt-in: bootstrap-deploy the embedded platform processes at startup (ADR-0122)
	userProvisioning bool                      // opt-in: enable the user-provisioning worker for system processes (ADR-0123)
	dmnrefs          *dmnRefStore              // durable sidecar for DMN reference artifacts (ADR-0034)
	favourites       *favouriteStore           // one list of marked products per account (ADR-0348)
	dmnDrafts        *dmnDraftStore            // durable sidecar for decision work in progress (ADR-0321)
	connectors       *connectorStore           // durable sidecar for managed workers (ADR-0041)
	callOverrides    *callOverrideStore        // durable sidecar for per-server call-activity target overrides (ADR-0105)
	appConstants     *applicationConstantStore // durable sidecar for each application's constants on this installation (ADR-0453)
	baselines        *importBaselineStore      // what the last import brought, per artifact: the base an import compares with (ADR-0467)
	hubInstalls      *hubInstallationStore     // where each application installed from atlas hub came from: registry, signing key, release, digest (ADR-0499)
	mappings         *packageMappingStore      // what a package's names mean on this installation (ADR-0467)
	srvConstants     *serverConstantStore      // durable sidecar for the installation's constants for every application (ADR-0456)
	repository       []repositoryPackage       // curated, bundled repository catalog, immutable after New (ADR-0081)
	repositoryStore  *repositoryStore          // durable sidecar for installed repository templates (ADR-0081)
	settings         *settingsStore            // durable sidecar for org-wide UI settings, e.g. the brand theme (ADR-0113)
	vault            *vault.Vault              // engine-internal encrypted secret store, nil when disabled (ADR-0069/0070)
	vaultEnabled     bool                      // whether to build the vault; on by default, off via WithoutVault (ADR-0070)
	users            *userStore                // durable sidecar for user accounts (ADR-0044)
	groups           *groupStore               // durable sidecar for user groups (ADR-0180)
	// diagramShortcuts is one record per account of the diagrams it marked and the
	// ones it opened last (ADR-0460).
	diagramShortcuts *diagramShortcutStore

	// sessions holds live login sessions in memory. Unlike the sidecar stores it
	// is touched from concurrent handler goroutines, so it guards itself with a
	// mutex; it is not engine state and does not persist (ADR-0044).
	sessions *sessionStore

	// lastLogins is the day each account last signed in, beside the account rather
	// than on it. Written by the sign-in path off the run loop and serialised by its
	// own mutex, like sessions (ADR-0477, lastlogin.go).
	lastLogins *lastLoginStore

	// collab holds live collaborative-editing sessions on drafts in memory
	// (ADR-0140). Like sessions it is reached from concurrent handler goroutines
	// (SSE streams and POSTs), guards itself with a mutex, and never persists or
	// touches the engine — it is design-time coordination around a draft, not
	// engine state.
	collab *collab.Registry

	// collabKeepalive is how often an idle SSE session stream writes a keepalive
	// comment. net/http only learns a client vanished when a write fails, so these
	// periodic writes are what detect a half-open (zombie) browser connection and
	// let its participant be reaped; they also keep proxies from timing out an idle
	// stream. WithCollabKeepaliveInterval overrides it (tests use a short value).
	collabKeepalive time.Duration

	// authEnabled gates authentication enforcement. Off by default: the server
	// stays fully open (single-user) until an operator opts in with WithAuth,
	// mirroring how docsEnabled gates the API explorer (ADR-0044/0043). Set once
	// before Handler is mounted; read-only thereafter.
	authEnabled bool

	// internalToken is a random secret minted at startup when auth is enabled, so a
	// process this server started itself can call the API without a login
	// (ADR-0049). It resolves to a non-admin service principal. Empty when auth is
	// off.
	//
	// Today that means the supervised workers, handed it at spawn (see
	// workerTokenEnv). The MCP adapter used to hold it too and no longer does: it
	// forwards its caller's credential instead, which is what stopped /mcp being a
	// way to act as this principal without presenting anything
	// (ADR-0196).
	internalToken string
	// brokerKey is what a supervised Worker Instance presents, beside the internal
	// token, when it asks for a person's delegated credential
	// (ADR-0475 §11). Every supervised child holds the
	// internal token; only the one serving a brokered Worker Type is handed this key, so
	// a compromised child of another kind cannot obtain a person's token by leasing a
	// job it does not serve. Minted per start, kept in memory only; empty when auth is
	// off.
	brokerKey string

	// dmnResolver turns a DMN reference handle into model XML; dmnValidator wraps
	// it with a temis compile for the deploy-time validation gate (ADR-0034).
	dmnResolver  dmn.Resolver
	dmnValidator *dmn.Validator

	// dmnRegistry holds the compiled DMN model for each deployed process (keyed by
	// def key); jobRunner drives the in-process DMN worker that evaluates business
	// rule tasks (ADR-0014). Both are touched only on the run-loop goroutine.
	dmnRegistry *dmn.Registry
	jobRunner   *job.Runner
	// jobRetryBackoff is the delay a failed in-process job waits before its next
	// attempt (ADR-0111, amendment 2026-11-04); see WithJobRetryBackoff.
	jobRetryBackoff func(retriesLeft int32) int64
	// ldapPool reuses bound LDAP connections across jobs (ADR-0154, amended). It is
	// held here so Close can release what it is holding at shutdown.
	ldapPool *ldap.Pool

	// scriptWorkers maps a script language's reserved job-type index to the
	// interpreter that runs it (ADR-0047). An operator registers each language with
	// WithScriptWorker; a language with no worker parks its tasks. Set once before
	// Handler is mounted; read-only thereafter.
	scriptWorkers map[int32]script.Exec

	// temisRegistry resolves a worker name to a temis service client for
	// *central* business rule tasks (ADR-0050), built from the environment at
	// startup (ADR-0041 secret model). Read only while driving jobs on the run loop.
	temisRegistry *temis.Registry

	// clioRegistry resolves a worker name to a clio event-store client for clio
	// tasks (write/query/read, ADR-0036), built from the managed
	// worker store at startup and rebuilt on every worker change, with each
	// endpoint token resolved from the vault (ADR-0041). Read only while driving
	// jobs on the run loop, so it needs no lock.
	clioRegistry *clio.Registry

	// history appends settled job runs to a clio worker, when an operator named
	// one (see workerhistory.go). nil means they did not, and the console's ring is
	// the whole of what this server remembers.
	history *historyExporter
	// mailRegistry resolves a worker name to a mail-provider client for outbound
	// mail tasks (ADR-0079), built from the managed worker store at
	// startup and rebuilt on every worker change, with each provider's credential
	// resolved from the vault (ADR-0041). Read only while driving jobs on the run
	// loop, so it needs no lock.
	mailRegistry *mail.Registry

	// mailOutbox is where the preview mail provider delivers (ADR-0150) — the
	// zero-configuration provider a first mail task uses before anyone has a
	// submission host or an OAuth bundle. It is created once and outlives every
	// registry rebuild, holds its own lock (a mail worker writes it off the run loop
	// while an HTTP read serves the Outbox view), and is deliberately not durable:
	// nothing here was ever sent, so nothing survives a restart.
	mailOutbox *mail.Outbox

	// adMockView is what this server knows about the mock Active Directories its
	// workers hold (ADR-0213). A mock forest lives in
	// the worker's memory and is reported here, so Operations can show it; like the
	// preview outbox it holds its own lock (a worker posts off the run loop while an
	// HTTP read serves the view) and is deliberately not durable — nothing it describes
	// exists anywhere but in a worker's memory either.
	adMockView *ad.MockView

	// sqlMockView is what this server knows about the mockup runs its SQL workers have
	// answered: the newest journal each reported. Memory, its own lock, off the run
	// loop — runtime state, never engine state (ADR-0224).
	sqlMockView *sqldb.MockJournalView

	// sqlProbe checks a SQL worker's connection string, when the binary that built
	// this server linked a database driver (WithSQLProbe). Nil is the ordinary state
	// of an embedder, and the Console's check says so rather than reporting a
	// worker broken.
	sqlProbe SQLProbe

	// sharePointRegistry resolves a worker name to the Microsoft Graph client for
	// SharePoint tasks (ADR-0141), built from the managed worker store at
	// startup and rebuilt on every worker change, with each worker's OAuth
	// credential resolved from the vault (ADR-0041). Read only while driving jobs on
	// the run loop, so it needs no lock.
	sharePointRegistry *sharepoint.Registry

	// sharePointMocks holds the site of every SharePoint Worker whose provider is the
	// mockup (ADR-0484). It is created with the registry but never
	// swapped with it: a rebuild re-binds the clients and must not throw away what a run
	// wrote into a site. It holds its own lock — a supervised worker forwards its
	// operations here off the run loop while the engine's own handler writes from the job
	// goroutine — and is deliberately not durable, like the preview outbox: nothing in it
	// exists anywhere else, so nothing survives a restart.
	sharePointMocks *sharepoint.MockSites

	// remedyRegistry resolves a worker name to a BMC Remedy AR System client for
	// Remedy tasks (ADR-0106), built from the managed worker store at
	// startup and rebuilt on every worker change, with each instance's credential
	// bundle resolved from the vault (ADR-0041). Read only while driving jobs on the
	// run loop, so it needs no lock.
	remedyRegistry *remedy.Registry

	// jiraRegistry resolves a worker name to an Atlassian Jira REST client for Jira
	// tasks (ADR-0201), built from the managed worker
	// store at startup and rebuilt on every worker change, with each instance's
	// credential bundle resolved from the vault (ADR-0041). Read only while driving
	// jobs on the run loop, so it needs no lock.
	jiraRegistry *jira.Registry

	// googleSheetsRegistry resolves a Worker name to a Google client (Sheets v4 and
	// Drive v3) for Google Sheets tasks (ADR-0235), built from
	// the Worker store at startup and rebuilt on every change to it, with each
	// Worker's OAuth credential bundle resolved from the vault (ADR-0041). Read only
	// while driving jobs on the run loop, so it needs no lock.
	googleSheetsRegistry *googlesheets.Registry

	// discordRegistry resolves a Worker name to a Discord API client for Discord tasks
	// (ADR-0258), built from the Worker store at startup and rebuilt on
	// every change to it, with each Worker's bot token resolved from the vault
	// (ADR-0041). Read only while driving jobs on the run loop, so it needs no lock.
	discordRegistry *discord.Registry
	// s3Registry resolves a Worker name to an S3 API client for object-store tasks
	// (ADR-0442). Built from the Worker store at startup and
	// rebuilt on every change; a task naming a Worker that is not in it parks with the
	// reason (ADR-0158). The access key lives here and in the vault, never in a model.
	s3Registry *s3.Registry

	// docCfg is where this installation keeps documents, and docState the document
	// store, opened on first use (documents.go,
	// ADR-0543).
	docCfg   documentConfig
	docState documentState

	// inboundSubs holds the operator-configured clio inbound subscriptions the
	// inbound bridge polls (ADR-0075). Owned by the run-loop goroutine. inboundPoll
	// is that bridge's poll cadence (WithInboundPollInterval; 0 disables the bridge).
	// inboundHealth is why each watch that cannot read its source is not reading —
	// runtime only, like feedPushes below.
	inboundSubs   *inboundSubStore
	inboundPoll   time.Duration
	inboundHealth *inboundHealth
	// feedSubs holds the event feed's push subscriptions and feedPush the cadence they
	// are delivered at (WithFeedPushInterval; 0 disables delivery). feedPushes is each
	// subscription's runtime hold after a failed delivery, feedPushClient and
	// feedPushClock the HTTP client and clock delivery uses, injectable for tests
	// (ADR-0433).
	feedSubs       *feedSubStore
	feedPush       time.Duration
	feedPushes     *feedPushState
	feedPushClient *http.Client
	feedPushClock  func() time.Time
	// inboundClock is the clock the bridge paces per-watch cadences by, injectable so a
	// test does not have to wait one out. nil means time.Now.
	inboundClock func() time.Time
	// inboundBatch caps how many clio events one poll of a subscription reads and
	// republishes (the ReadEvents Limit). It bounds the burst a single poll can hand
	// the run loop so a large backlog drains as bounded catch-up across ticks rather
	// than monopolizing the single writer with one unbounded publish storm (ADR-0075).
	inboundBatch int

	// osExportCfg is the OpenSearch event-exporter configuration (ADR-0114); it is
	// enabled only when a URL is set (WithOpenSearchExporter). exporter is the built
	// WAL-tailing sink, nil when disabled, and exporterPoll is its poll cadence. The
	// exporter runs on its own goroutine off the run loop — it only reads the durable
	// WAL files and the state store's applied-position watermark, never the processor
	// — so it never touches the single-writer invariant (I3).
	osExportCfg opensearch.Config
	exporter    *opensearch.Exporter
	// eventSearch, when non-nil, replaces the client Panorama's historical context
	// reads the exported event log through (ADR-0189 P5b), so a test drives the
	// adapter without a live cluster. Nil in production, where a client is built
	// from osExportCfg per call.
	eventSearch opensearch.Searcher
	// metricsQueryCfg is the Prometheus-compatible store Panorama's historical
	// context reads node metrics from (ADR-0189 P5b-ii). It is read-only and
	// separate from the exposition Atlas serves at /metrics: this is somebody
	// else's server, holding what they scraped. Enabled only when a URL is set.
	// metricsQuery, when non-nil, replaces the client for a test.
	metricsQueryCfg promquery.Config
	metricsQuery    promquery.Querier
	exporterPoll    time.Duration
	// exporterTicks, when non-nil, replaces the exporter loop's real ticker so a test
	// drives each export pass explicitly rather than racing a wall-clock cadence.
	// exporterTicked, when non-nil, receives once after each triggered pass completes,
	// so a test awaits the pass it triggered without polling. Both are nil in
	// production (a real ticker drives the loop, nothing observes it). Set together by
	// withExporterTrigger — the same deterministic-test seam as the retention sweep.
	exporterTicks  <-chan time.Time
	exporterTicked chan struct{}
	// probeTicks and probeTicked are the same seam for the run-loop reference probe
	// (runloopprobe.go), set together by withRunLoopProbeTrigger; nil in production.
	probeTicks  <-chan time.Time
	probeTicked chan struct{}

	// Retention (ADR-0115): hard-delete finished-instance history older than
	// retentionMaxAge, gated on the safe (exported, else durable) position so nothing
	// is deleted before it is archived. retentionMaxAge is the server-wide default
	// (WithRetention); a definition declaring atlas:historyTtl overrides it for its own
	// instances and enables retention on its own (ADR-0144), so a zero here is not
	// "retention off" but "off for everything that declares nothing".
	// The sweep is bounded (retentionBatch per tick) and resumable (retentionCursor);
	// all three are touched only on the run-loop goroutine (via do), so no lock.
	retentionMaxAge   time.Duration
	retentionInterval time.Duration
	// triggerReceiptTTL is how long a directed trigger's receipt is kept (ADR-0425):
	// a sender's retry inside it answers with the first instance, one after it is a
	// new trigger. lastReceiptPrune paces the prune to once an hour, on the
	// retention sweep's tick, so the log carries one prune event an hour and not one
	// a tick.
	triggerReceiptTTL time.Duration
	lastReceiptPrune  int64
	// eventFeedTTL is how long a row of the event feed is kept (ADR-0429 §5); zero
	// keeps the default of 30 days. lastFeedPrune paces its prune like the receipts'.
	eventFeedTTL  time.Duration
	lastFeedPrune int64
	// eventLogTTL is how long a row of the event log is kept (ADR-0472 §4);
	// zero keeps the default of 30 days. lastEventLogPrune paces its prune like the
	// feed's.
	eventLogTTL       time.Duration
	lastEventLogPrune int64
	// messageTTLMax is the longest time to live a published message may ask for
	// (ADR-0370); zero keeps the default of seven days. A buffered message is data a
	// caller makes this server hold, so how long it may be held is bounded like how
	// much of it may be.
	messageTTLMax   time.Duration
	retentionBatch  int
	retentionCursor uint64

	// now reads wall-clock time (unix nanoseconds) for the retention sweep's
	// eligibility cutoff. It is injected so a test can drive the cutoff
	// deterministically instead of tuning durations against real time — the same
	// discipline the engine applies to event timestamps (invariant I4). It defaults
	// to the system clock; a test overrides it with withClock, sharing one clock
	// with the engine so a finished instance's CompletedAt and the sweep's "now"
	// come from a single controllable source.
	now func() int64
	// statsCaches holds what the statistics endpoint has already read: results shared
	// for a minute, and the contributions of finished instances, whose history no longer
	// changes (ADR-0496). Built on first use by statsCachesFor.
	statsCachesOnce sync.Once
	statsCaches     *processStatsCaches
	// retentionTicks, when non-nil, replaces the retention sweep's real ticker so a
	// test triggers each sweep explicitly rather than racing a wall-clock cadence.
	// retentionSwept, when non-nil, receives once after each triggered sweep
	// completes, so a test awaits the sweep it triggered without polling. Both are
	// nil in production (a real ticker drives the sweep, nothing observes it). Set
	// together by withRetentionTrigger.
	retentionTicks <-chan time.Time
	retentionSwept chan struct{}
	// timerTicks, when non-nil, replaces the timer scheduler's real ticker, so a test
	// that owns a clock owns the only one in the picture. It is the same seam the
	// retention sweep and the checkpoint loop have, and it is here for a sharper
	// reason than theirs: this loop does not only fire timers, it *drives jobs* — so
	// on a server standing still it is the one goroutine that can hand work out while
	// a test is counting what went out. A test that passes a channel it never sends
	// on has silenced it; nil is production, where a real ticker drives it and nothing
	// observes it. Set by withTimerTrigger.
	timerTicks <-chan time.Time

	// Recovery checkpoints (ADR-0131): on a fixed cadence, snapshot the applied state
	// so a restart replays only the WAL suffix past it instead of the whole log — the
	// bounded-recovery-time property. Off unless checkpointInterval > 0
	// (WithCheckpoints); checkpointKeep bounds how many published checkpoints survive,
	// since each one hard-links the SSTables it captured and so pins their disk.
	// checkpointRoot is derived from the data dir through checkpoint.Dir, the same
	// function startup recovery resolves, so the two can never disagree.
	//
	// The snapshot itself runs on the run loop (via do), which is what makes its
	// position exact: no batch can be half-applied while it is taken (invariant I3).
	// Pruning runs off the loop — it only removes directories this goroutine published.
	checkpointRoot string
	// verifyCheckpoint re-hashes one published checkpoint's state files against its
	// manifest — checkpoint.Verify, held here so a test can count the whole-store reads
	// a request costs (ADR-0486). Set in New.
	verifyCheckpoint func(root string, pos uint64) (*checkpoint.Manifest, error)
	// verdicts remembers whether each published checkpoint verified, for the /metrics
	// gauges, which would otherwise re-hash every checkpoint on every scrape
	// (ADR-0488).
	verdicts           checkpointVerdicts
	checkpointInterval time.Duration
	checkpointKeep     int
	// checkpointTicks, when non-nil, replaces the checkpoint loop's real ticker so a
	// test takes each checkpoint explicitly rather than racing a wall-clock cadence.
	// checkpointDone, when non-nil, receives once after each triggered pass completes.
	// Both are nil in production. Set together by withCheckpointTrigger — the same
	// deterministic-test seam as the retention sweep and the exporter.
	checkpointTicks <-chan time.Time
	checkpointDone  chan struct{}
	// checkpointOffLoop, when non-nil, runs on the checkpoint goroutine at each point
	// where the pass has just left the run loop and is about to do work that reads the
	// whole state store: phase "commit" before publishing a staged checkpoint, phase
	// "cut" before verifying checkpoints for compaction. Nil in production.
	//
	// It is a test seam because the property it guards — that the loop is free during
	// those reads — is invisible from outside the server, and losing it costs seconds of
	// a server that answers nothing, with no symptom pointing at the checkpoint.
	checkpointOffLoop func(phase string)

	// compactWAL enables deleting the WAL segments a checkpoint and every consumer
	// watermark make redundant (ADR-0131), on the same tick that takes the checkpoint —
	// a fresh checkpoint is what licenses new deletion, so there is nothing to schedule
	// separately. Opt-in (WithWALCompaction), like history retention (ADR-0115) and for
	// the same reason: it is the one irreversible operation here.
	compactWAL bool
	// checkpointRequests carries on-demand pass requests from a handler to the checkpoint
	// goroutine, each with its own reply channel (ADR-0131). Running them *on that
	// goroutine* is the point: an operator's pass and a scheduled one then serialize by
	// construction rather than by a lock, and both run the same code. It is nil when
	// checkpointing is off, which is what makes the endpoint's refusal honest.
	checkpointRequests chan checkpointRequest
	// lastPass is the most recent pass's outcome, for the status endpoint. Written by the
	// checkpoint goroutine, read by handler goroutines, hence the mutex.
	lastPassMu sync.Mutex
	lastPass   *checkpointPass

	// storage watches the disk under the data directory and, below the reserve,
	// freezes new writes until there is room again (ADR-0481).
	// storageReserve is that reserve: 0 unless WithStorageReserve set one, so a server
	// built without it watches and warns but never refuses — the binary's flag is what
	// turns the freeze on by default. storageRead, when non-nil, replaces the real
	// file-system reading so a test can script a disk filling up.
	storage        *storage.Monitor
	storageReserve uint64
	storageRead    func(dir string) (diskspace.Usage, error)

	// backupsInFlight counts whole-instance snapshots currently streaming (ADR-0109).
	// A snapshot reads the WAL files off the run loop, so a compaction underneath one
	// could delete a segment the archive still needs; a pass that sees a non-zero count
	// skips and retries on the next tick.
	//
	// The ordering is what makes a zero reading safe rather than merely likely: a backup
	// increments *before* it picks the checkpoint it will carry, so a pass that reads
	// zero is one whose deletion the backup's later choice of checkpoint already accounts
	// for — its suffix starts at or above the cut. Atomic because the two run on
	// different goroutines.
	backupsInFlight atomic.Int64

	// metricsEnabled gates the Prometheus exposition at /metrics, and metrics is the
	// registry it serves (ADR-0142). On by default (opt-out, like the API docs): the
	// exposition carries only bounded-cardinality aggregates, so the cost of having it
	// is a port an operator may not want open rather than data leaking. Built once at
	// construction — a duplicate registration then fails the boot, not a scrape.
	metricsEnabled bool
	metrics        *metrics.Registry

	// traceRoutes wraps every /api/v1 route in a server span (ADR-0142). Opt-in and off
	// by default: with no collector configured there is nothing to send spans to, and an
	// operator who has not asked for tracing should not pay a wrapper per request.
	// Probes, the metrics scrape and the static UI are never traced — they run forever
	// on a timer and would bury the traces someone is actually looking for.
	traceRoutes bool

	// readyTimeout bounds how long GET /readyz waits for the run-loop goroutine to
	// answer before it reports the writer as unresponsive (ADR-0142). It exists so a
	// wedged writer fails the probe instead of hanging it; withReadyTimeout shortens it
	// for tests.
	readyTimeout time.Duration

	// docsEnabled gates the OpenAPI spec and the Scalar API explorer. On by
	// default (opt-out), consistent with the already-open web UI and MCP
	// endpoint; an operator who does not want the interactive surface disables
	// it with --docs=false / WithoutDocs (ADR-0043). Set once before Handler is
	// mounted; read-only thereafter.
	docsEnabled bool

	// applicationRequired refuses a process, decision or form that would be created,
	// deployed or moved outside an application
	// (ADR-0544). Copied from
	// applicationRequiredByDefault when the server is built; read-only thereafter.
	applicationRequired bool

	// catalogueOff is the shop, the catalogue, the orders and the inventory switched
	// off with --catalogue=false / WithoutCatalogue
	// (ADR-0434). Spelled as "off" rather than
	// "enabled" on purpose: the zero value is the shipped default, and seventy-odd
	// tests build a Server as a literal and expect the whole surface. Set once before
	// Handler is mounted; read-only thereafter.
	catalogueOff bool
	// knowledgeOn is the knowledge engine switched on with --knowledge /
	// WithKnowledge (AKE10). Off by default; set before New opens anything.
	knowledgeOn bool
	// knowledge is the running engine: its store and index. Nil unless knowledgeOn.
	knowledge *knowledge.Service
	// knowledgeAuthzOverride replaces the owners' adapters for the knowledge read
	// routes in tests. Nil in production.
	knowledgeAuthzOverride objectauth.Authorizer
	// knowledgeProposalQuota is the installation's proposals per person and hour
	// (WithKnowledgeProposalQuota); nil means knowledge.DefaultProposalQuota.
	knowledgeProposalQuota *int
	// knowledgeRetention is how long a retired knowledge statement is kept, by
	// the kind of its subject; a kind not named is kept (AKE10 PR 13b).
	knowledgeRetention map[string]time.Duration
	// knowledgeNow is the quota's clock; nil means time.Now. Tests set it.
	knowledgeNow func() time.Time
	// knowledgeProposals is the proposal quota, built once on first use.
	knowledgeQuotaOnce sync.Once
	knowledgeProposals *knowledge.Quota
	// knowledgeVocab is the ontology with the installation's verified extensions,
	// replaced whole when another is verified; knowledgeExtMu orders those
	// decisions (ADR-0587 §4).
	knowledgeVocab atomic.Pointer[ontology.Vocabulary]
	knowledgeExtMu sync.Mutex
	// fullReplayMax is where the Operations replay hands over to the bounded view
	// (WithFullReplayMaxIterations, replaybound.go); unset means the default.
	fullReplayMax    int
	fullReplayMaxSet bool
	// cataloguePurgeOff is the administrator's permanent delete of a catalogue or a
	// product switched off with --catalogue-purge=false / WithoutCataloguePurge
	// (ADR-0469). Spelled as "off" for catalogueOff's reason: the
	// zero value is the shipped default, and the default is opt-out — an installation
	// that must not be able to delete orders and holds says so. Set once before
	// Handler is mounted.
	cataloguePurgeOff bool
	// instancePurgeOff is an administrator's delete of a version's finished instances
	// switched off with --instance-purge=false / WithoutInstancePurge
	// (ADR-0486). "off" for the same reason as
	// cataloguePurgeOff: the purge is an opt-out, so the zero value allows it. Set once
	// before Handler is mounted.
	instancePurgeOff bool
	// mcpShopOff refuses the shop's customer side to requests that came through MCP
	// (--mcp-shop=false / WithoutMCPShop, ADR-0550). "off"
	// for cataloguePurgeOff's reason: offering it is the default. Set once before
	// Handler is mounted.
	mcpShopOff bool
	// catalogueReporting is every process id that calls the order routes, read once
	// at start when the catalogue is off (processesReportingToOrders); nil otherwise.
	catalogueReporting map[string]bool

	// logs is the recent-process-log tail exposed at GET /api/v1/logs, so an
	// operator can read server logs from the web UI without shell access. Nil when
	// the command did not wire a buffer (WithLogBuffer), in which case the endpoint
	// reports no lines. Set once at construction; read-only thereafter.
	logs *LogBuffer

	// mcpHandler is the Model Context Protocol transport, when the binary built one
	// (WithMCP). Handler mounts it at /mcp inside its own mux so it passes the
	// access boundary like every other route; it used to be mounted beside this
	// server, where withAuth never saw it and anything that could reach the port
	// drove the whole API (ADR-0196). Nil leaves /mcp
	// unmounted. Set once before Handler is mounted; read-only thereafter.
	mcpHandler http.Handler

	// The OAuth authorization server (ADR-0200): the clients an operator registered,
	// the grants people approved for them, and the short-lived codes in flight
	// between an approval and its token exchange. Each durable store is owned by the
	// run loop; each index is the concurrent half the handlers read. The codes are
	// in memory only — a code is worthless a minute after it is issued.
	oauthClientStore *oauthClientStore
	oauthClients     *oauthClientIndex
	oauthGrantStore  *oauthGrantStore
	oauthGrants      *oauthGrantIndex
	oauthCodes       *oauthCodeStore

	// dynamicRegistration opens RFC 7591 self-registration
	// (WithDynamicClientRegistration). Off by default: it is the one unauthenticated
	// endpoint that writes durable state, and oauthregister.go is where that is
	// argued. Read at mount time and by the metadata document, so the route and what
	// advertises it cannot disagree. Set once before Handler is mounted; read-only
	// thereafter.
	dynamicRegistration bool

	// Connected systems (ADR-0512 §1): the client ID metadata documents read for
	// authorization requests, held in memory only, and the client assertions already
	// spent at the token and revocation endpoints. clientMetadataPrivate lets the
	// documents be read from private addresses (WithClientMetadataPrivateAddresses).
	// Both are built after the options, so the budgets an installation configured are
	// the ones they hold.
	clientMetadataPrivate bool
	clientMetadata        *clientMetadataFetcher
	assertionReplay       *assertionReplayCache

	// externalURL is the origin this server is reachable under from outside, when an
	// operator stated one (WithExternalURL). It is what the RFC 9728 discovery
	// documents and the WWW-Authenticate challenge build their absolute URLs from;
	// empty means derive them from the request (ADR-0200).
	externalURL string

	// hsts is the Strict-Transport-Security value sent with answers to requests that
	// arrived over HTTPS, where an operator asked for one (WithHSTS); empty sends
	// none (ADR-0560).
	hsts string

	// selfURL is how this process reaches its own HTTP server — the address its
	// supervised workers are told to work for (cmd/atlas: internalURL), which is a
	// loopback origin and, where this server terminates TLS, a plaintext loopback
	// port nothing outside the process can use.
	//
	// The shipped system processes need it: they do their work by calling Atlas's
	// own API, and a model cannot carry an installation's address. externalURL is
	// the wrong value for that — it is set only when an operator states one, and a
	// request built on an empty base fails silently, which is the defect the
	// fulfilment report exists to surface.
	selfURL string

	// oidc is the identity provider people may sign in with, when an operator
	// configured one (WithOIDC, ADR-0210). Nil is the
	// default and means the local password is the only way in: the routes are not
	// mounted, and nothing is ever fetched from anybody. Set once before Handler is
	// mounted; read-only thereafter, and the provider guards its own caches.
	oidc *oidcProvider

	// oidcStates holds the federated logins in flight — the state, nonce and PKCE
	// verifier a callback needs to finish one. Handler-goroutine state like the
	// sessions and the authorization codes, so it guards itself and is never
	// persisted (oidclogin.go).
	oidcStates *oidcStateStore

	// publicCORSOrigins is the allow-list of web origins permitted to call the
	// unauthenticated /public/forms endpoints cross-origin, so a start form can be
	// embedded in an external site (ADR-0186). Empty is the closed default — no
	// cross-origin access, exactly as before the field existed; the sentinel "*"
	// allows any origin. It opens *only* the cookieless public surface, never
	// /api/v1. Set once before Handler is mounted; read-only thereafter.
	publicCORSOrigins []string
}

// Option configures a Server at construction. Options are applied in New before
// the run loop starts, so they set fields that are read-only afterwards.
type Option func(*Server)

// WithLogBuffer wires the server's recent-log tail, exposed at GET /api/v1/logs,
// so an operator can read server logs from the web UI. The command builds the
// buffer, tees the standard logger into it, and passes it here.
func WithLogBuffer(b *LogBuffer) Option { return func(s *Server) { s.logs = b } }

// budgets is how every handler reads a ceiling. It defaults a Server that was built
// as a struct literal — tests do, in seventy-odd places — to [limits.Default],
// because the zero Limits is sixteen ceilings of zero and a ceiling of zero admits
// nothing. That failure does not look like missing configuration; it looks like a
// bad request, and a test asserting "too large" would pass for the wrong reason.
// New always sets them, so this only ever fires for a literal.
func (s *Server) budgets() limits.Limits {
	if s.limits == (limits.Limits{}) {
		return limits.Default()
	}
	return s.limits
}

// WithJobRetryBackoff sets how long a failed in-process job waits before it is tried
// again, given the retries it has left (ADR-0111, amendment 2026-11-04). The default is
// job.DefaultRetryBackoff; nil retries at once, which tests that drive a failing task
// to its incident within one call use.
func WithJobRetryBackoff(f func(retriesLeft int32) int64) Option {
	return func(s *Server) { s.jobRetryBackoff = f }
}

// WithLimits sets the installation's resource budgets. Without it a server runs on
// [limits.Default], which is what every ceiling in the API was before they had a
// name. There is deliberately no way to remove a budget: "off" is the state they
// exist to prevent, so an unset field is a default and not an absence.
func WithLimits(l limits.Limits) Option { return func(s *Server) { s.limits = l } }

// WithoutDocs disables the OpenAPI document at /api/v1/openapi.json and the
// Scalar API explorer at /api/docs, which are otherwise served by default. Pass
// it when the interactive, mutating "Try it out" surface should not be exposed
// (ADR-0043).
func WithoutDocs() Option { return func(s *Server) { s.docsEnabled = false } }

// WithMCP mounts an MCP transport at /mcp, behind this server's own access
// boundary. The handler is taken as an http.Handler rather than a concrete type
// so the dependency runs one way: the mcp package adapts this API, and this
// package need not know it exists.
//
// Mounting it here is the whole point. The transport used to be registered on a
// mux beside this one, which meant withAuth never resolved a principal for it and
// --auth did not gate it — while the adapter attached a service credential of its
// own to the calls it made, so reaching the port was enough to drive the API.
// Passing the handler in makes that a decision this package owns rather than one
// the wiring in cmd can make differently (ADR-0196).
func WithMCP(h http.Handler) Option { return func(s *Server) { s.mcpHandler = h } }

// WithContentTransport sets the HTTP transport the content-source adapters reach
// their sources with (ADR-0491). The
// default is the process-wide transport, which carries the outbound proxy; a test
// passes its TLS test server's.
func WithContentTransport(rt http.RoundTripper) Option {
	return func(s *Server) { s.contentTransport = rt }
}

// mcpTransport is the MCP handler with one thing added: every request entering it
// is stamped with mcpTransportHeader, which the adapter forwards on the API calls
// its tools make. That is what lets the boundary tell a tool call apart from a
// client driving /api/v1 with a token approved only for the transport — the two
// carry the same credential and are otherwise the same request.
//
// Stamping rather than trusting: whatever the caller sent under that name is
// replaced, so the marker is only ever a value this server put there. With
// authentication off there is no internal token and the header is removed instead,
// which keeps "no secret" from reading as "matched".
//
// The header goes on a clone, so the request the mux handed us is not mutated —
// nothing downstream of this handler expects its headers to have been rewritten.
func (s *Server) mcpTransport() http.Handler {
	h := s.mcpHandler
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.Clone(r.Context())
		if s.internalToken == "" {
			r.Header.Del(mcpTransportHeader)
		} else {
			r.Header.Set(mcpTransportHeader, s.internalToken)
		}
		h.ServeHTTP(w, r)
	})
}

// WithPublicFormsCORS allows the given web origins to call the unauthenticated
// /public/forms endpoints cross-origin, so a process's start form can be embedded
// in an external site (a custom order widget, say) rather than only iframed from
// Atlas's own page (ADR-0186). Off by default — with no origins the public
// endpoints send no CORS headers and a cross-origin fetch is blocked by the
// browser, exactly as before. The sentinel "*" allows any origin. It opens only the
// cookieless public surface; the authenticated /api/v1 surface is never
// CORS-enabled, and no Access-Control-Allow-Credentials is ever sent, so a
// permissive origin still reaches only what a visitor to the public link can.
func WithPublicFormsCORS(origins []string) Option {
	return func(s *Server) {
		trimmed := make([]string, 0, len(origins))
		for _, o := range origins {
			if o = strings.TrimSpace(o); o != "" {
				trimmed = append(trimmed, o)
			}
		}
		s.publicCORSOrigins = trimmed
	}
}

// WithSystemProcesses bootstrap-deploys Atlas's own embedded platform processes
// (user intake, access review, offboarding) into the protected system project at
// startup (ADR-0122). Opt-in — the installed binary (cmd/atlas) enables it, while
// the engine tests construct servers without it so a fresh instance still starts
// with no deployments.
func WithSystemProcesses() Option { return func(s *Server) { s.deploySysProcs = true } }

// WithUserProvisioning enables the in-process user-provisioning worker
// (create/set-password/disable Atlas logins) for the protected system project's
// processes (ADR-0123). Opt-in and off by default: it deliberately, and narrowly,
// reopens the ADR-0044/0049 boundary that no automated identity may manage users —
// so an instance keeps the human-in-the-loop ADR-0122 behavior until an operator
// turns this on. When off, a userConnector job has no worker and parks.
func WithUserProvisioning() Option { return func(s *Server) { s.userProvisioning = true } }

// WithInboundPollInterval sets the clio inbound bridge's poll cadence (ADR-0075).
// A non-positive interval disables the bridge (useful in tests that drive it
// directly). The default is 2s.
func WithInboundPollInterval(d time.Duration) Option {
	return func(s *Server) { s.inboundPoll = d }
}

// WithFeedPushInterval sets how often push delivery of the event feed runs. A
// non-positive interval disables it (tests drive it directly). The default is 2s.
func WithFeedPushInterval(d time.Duration) Option {
	return func(s *Server) { s.feedPush = d }
}

// WithCollabKeepaliveInterval sets how often an idle collaboration SSE stream
// writes a keepalive comment, the mechanism that detects a half-open browser
// connection so its session participant is reaped (ADR-0140). A non-positive
// value restores the default (15s). Tests pass a short interval to exercise it.
func WithCollabKeepaliveInterval(d time.Duration) Option {
	return func(s *Server) {
		if d > 0 {
			s.collabKeepalive = d
		}
	}
}

// WithInboundBatchLimit caps how many clio events one poll of a subscription reads
// and republishes (ADR-0075). A non-positive value restores the default. It bounds
// the burst a single poll hands the run loop; a large backlog then drains as
// bounded catch-up across ticks instead of one unbounded publish storm.
func WithInboundBatchLimit(n int) Option {
	return func(s *Server) {
		if n > 0 {
			s.inboundBatch = n
		}
	}
}

// WithoutVault disables the engine-internal encrypted secret vault, which is
// otherwise on by default (ADR-0070). With it disabled the secret endpoints
// return 503 and worker credentials resolve only from the environment
// (ADR-0041 A2). Pass it when Atlas must not custody a key or ciphertext at all.
func WithoutVault() Option { return func(s *Server) { s.vaultEnabled = false } }

// WithScriptWorker registers the interpreter for one script language (identified
// by its reserved job-type index, e.g. compiler.PwshJobTypeIndex), so a deployed
// script task in that language actually runs instead of parking on its job
// (ADR-0047). It executes arbitrary interpreter code on the server host, so
// register only the languages whose trust boundary is acceptable (the eventual
// isolation boundary is an external worker in the customer's environment). exec is
// the interpreter seam — pass script.New(script.Python) etc., or a fake in tests.
func WithScriptWorker(jobType int32, exec script.Exec) Option {
	return func(s *Server) {
		if s.scriptWorkers == nil {
			s.scriptWorkers = map[int32]script.Exec{}
		}
		s.scriptWorkers[jobType] = exec
	}
}

// WithOpenSearchExporter enables the OpenSearch event exporter (ADR-0114): a
// WAL-tailing sink that mirrors the durable event log into an OpenSearch index so
// history stays searchable and can outlive engine-side retention. It is opt-in —
// a config with an empty URL leaves the exporter off. The endpoint, credentials,
// and index live in server config, never in a model.
func WithOpenSearchExporter(cfg opensearch.Config) Option {
	return func(s *Server) { s.osExportCfg = cfg }
}

// WithMetricsQuery points Panorama's historical context at a Prometheus-compatible
// store (ADR-0189 P5b-ii). It is read-only and unrelated to the /metrics endpoint
// Atlas serves: this is where somebody else keeps what they scraped. An empty URL
// leaves the metrics half of every context answer reported as not-configured,
// which is then true of the server rather than a guess about the store.
func WithMetricsQuery(cfg promquery.Config) Option {
	return func(s *Server) { s.metricsQueryCfg = cfg }
}

// WithOpenSearchExportInterval sets how often the exporter polls the log for newly
// durable records (ADR-0114). A non-positive value restores the default (5s).
// Tests pass a short interval to exercise the loop.
func WithOpenSearchExportInterval(d time.Duration) Option {
	return func(s *Server) {
		if d > 0 {
			s.exporterPoll = d
		}
	}
}

// withExporterTrigger replaces the exporter loop's real ticker with an explicit tick
// channel and, optionally, a completion channel signaled after each triggered export
// pass. It is unexported — a test seam, not an operator knob — so a test drives export
// passes deterministically: send on ticks, receive on ticked, then assert, with no
// wall-clock cadence or polling (ADR-0114). Mirrors withRetentionTrigger.
func withExporterTrigger(ticks <-chan time.Time, ticked chan struct{}) Option {
	return func(s *Server) {
		s.exporterTicks = ticks
		s.exporterTicked = ticked
	}
}

const (
	// DefaultRetentionInterval is the default cadence of the history-retention sweep.
	// Exported so the CLI can show it as the default of --retention-interval rather
	// than restate a number that would drift from this one.
	DefaultRetentionInterval = time.Minute
	// DefaultRetentionBatch bounds how many finished instances one sweep tick evaluates,
	// so the scan never blocks the run loop (ADR-0115 / ADR-0085 no-full-scan rule).
	// Together the two bound the drain rate of a backlog: DefaultRetentionBatch per
	// DefaultRetentionInterval. Exported for the CLI, like DefaultRetentionInterval.
	DefaultRetentionBatch = 1000
)

// WithRetention enables history retention (ADR-0115): a finished instance whose
// terminal event is older than maxAge and whose events are already exported (its
// terminal position is at or below the safe position) is hard-deleted from the state
// store. A non-positive maxAge leaves the server with no default age — the opt-in
// default — and retention then applies only to definitions declaring their own
// atlas:historyTtl (ADR-0144).
func WithRetention(maxAge time.Duration) Option {
	return func(s *Server) {
		if maxAge > 0 {
			s.retentionMaxAge = maxAge
		}
	}
}

// WithTriggerReceiptRetention sets how long a directed trigger's receipt is kept
// (ADR-0425); the default is 30 days. A retry that arrives after its receipt was
// dropped starts a new instance, so this is the longest a sender may take to retry.
func WithTriggerReceiptRetention(d time.Duration) Option {
	return func(s *Server) {
		if d > 0 {
			s.triggerReceiptTTL = d
		}
	}
}

// WithMessageTTLMax sets the longest time to live a published message may ask for
// (ADR-0370); the default is seven days. A publish asking for more is refused with 400
// rather than shortened, because a sender that asked for a lifetime is relying on it.
func WithMessageTTLMax(d time.Duration) Option {
	return func(s *Server) {
		if d > 0 {
			s.messageTTLMax = d
		}
	}
}

// DefaultMessageTTLMax is the longest time to live a published message may ask for
// when the operator set nothing (ADR-0370).
const DefaultMessageTTLMax = 7 * 24 * time.Hour

func (s *Server) messageTTLLimit() time.Duration {
	if s.messageTTLMax > 0 {
		return s.messageTTLMax
	}
	return DefaultMessageTTLMax
}

// WithEventFeedRetention sets how long a row of the event feed is kept (ADR-0429 §5);
// the default is 30 days. A consumer whose cursor is older than that is answered 410.
func WithEventFeedRetention(d time.Duration) Option {
	return func(s *Server) {
		if d > 0 {
			s.eventFeedTTL = d
		}
	}
}

// WithRetentionInterval sets the retention sweep cadence (ADR-0115). A non-positive
// value restores the default. Tests pass a short interval to exercise the sweep.
func WithRetentionInterval(d time.Duration) Option {
	return func(s *Server) {
		if d > 0 {
			s.retentionInterval = d
		}
	}
}

// WithPlaygroundSessions sets how long an untouched Playground sandbox is kept and
// how often the sweep looks for one to reclaim. Non-positive values restore the
// defaults. An operator with long-running exploratory sessions can raise the TTL;
// tests pass a short one to exercise the sweep.
func WithPlaygroundSessions(ttl, sweep time.Duration) Option {
	return func(s *Server) {
		if ttl > 0 {
			s.playgroundTTL = ttl
		}
		if sweep > 0 {
			s.playgroundSweep = sweep
		}
	}
}

// WithRetentionBatch caps how many finished instances one retention sweep tick
// evaluates and purges (ADR-0115), bounding the work a single tick does on the run
// loop; a larger backlog then drains as bounded catch-up across ticks. A non-positive
// value restores the default.
func WithRetentionBatch(n int) Option {
	return func(s *Server) {
		if n > 0 {
			s.retentionBatch = n
		}
	}
}

// withClock overrides the server clock the retention sweep reads for its eligibility
// cutoff (unix nanoseconds). It is unexported — a test seam, not an operator knob — so
// a test can share one deterministic clock with the engine and make a finished
// instance's age exact rather than tuned against real time (invariant I4).
func withClock(now func() int64) Option {
	return func(s *Server) {
		if now != nil {
			s.now = now
		}
	}
}

// withTimerTrigger replaces the timer scheduler's real ticker with an explicit tick
// channel. It is unexported — a test seam — and the reason it exists is the drive
// that follows each tick rather than the timers themselves: a test that advances its
// own clock and then counts what the engine handed out is otherwise sharing the
// question with a goroutine firing every real second. Passing a channel nothing is
// ever sent on holds it still for the whole test.
func withTimerTrigger(ticks <-chan time.Time) Option {
	return func(s *Server) { s.timerTicks = ticks }
}

// withRetentionTrigger replaces the retention sweep's real ticker with an explicit
// tick channel and, optionally, a completion channel signaled after each triggered
// sweep. It is unexported — a test seam — so a test drives sweeps deterministically:
// send on ticks, receive on swept, then assert, with no wall-clock cadence or polling.
func withRetentionTrigger(ticks <-chan time.Time, swept chan struct{}) Option {
	return func(s *Server) {
		s.retentionTicks = ticks
		s.retentionSwept = swept
	}
}

const (
	// checkpointKeepDefault is how many published checkpoints survive a prune. More
	// than one so a checkpoint found to be corrupt at restore time still has an older
	// one behind it; few enough that the SSTables they pin stay bounded (ADR-0131).
	checkpointKeepDefault = 3
)

// WithCheckpoints enables periodic recovery checkpoints at the given cadence
// (ADR-0131). Each one snapshots the applied state, so a restart replays only the log
// past it rather than from genesis — recovery time becomes a function of the cadence
// instead of the log's whole length.
//
// It is purely additive: nothing is deleted, the WAL stays the source of truth, and a
// missing, failed, or corrupt checkpoint only makes the next recovery slower (invariant
// I2). A non-positive cadence leaves checkpointing off.
func WithCheckpoints(every time.Duration) Option {
	return func(s *Server) {
		if every > 0 {
			s.checkpointInterval = every
		}
	}
}

// WithCheckpointRetention sets how many published checkpoints are kept (ADR-0131). A
// checkpoint hard-links the SSTables it captured, so keeping every one would pin every
// file the store ever wrote; keeping a few leaves a fallback if the newest is corrupt.
// A non-positive value restores the default.
func WithCheckpointRetention(keep int) Option {
	return func(s *Server) {
		if keep > 0 {
			s.checkpointKeep = keep
		}
	}
}

// WithStorageReserve sets the disk space the server keeps free for itself
// (ADR-0481). While less than this is available under the data
// directory, the server refuses new writes — the HTTP layer answers 507 — and starts
// no work of its own, so the state store and the checkpoints that give WAL space back
// still have room to write; it resumes by itself once the reserve and a quarter of it
// are free. 0 keeps the monitoring and the warnings and turns the freeze off.
func WithStorageReserve(bytes uint64) Option {
	return func(s *Server) { s.storageReserve = bytes }
}

// withStorageReader replaces the file-system reading the storage monitor takes, so a
// test can script a disk filling and draining without filling one.
func withStorageReader(read func(dir string) (diskspace.Usage, error)) Option {
	return func(s *Server) { s.storageRead = read }
}

// WithoutMetrics turns off the Prometheus exposition at /metrics (ADR-0142). It is
// served by default — a system meant to be operated should be observable without extra
// configuration, and the exposition carries only bounded-cardinality aggregates — so
// this is for an operator who does not want the surface open at all.
func WithoutMetrics() Option {
	return func(s *Server) { s.metricsEnabled = false }
}

// WithTracing wraps every /api/v1 route in an OpenTelemetry server span (ADR-0142). The
// command passes it when a collector endpoint is configured; without it the routes are
// registered bare, so tracing costs exactly nothing when nobody asked for it.
//
// The engine is deliberately not traced — see the tracing package for why, and for the
// test that keeps it that way.
func WithTracing() Option {
	return func(s *Server) { s.traceRoutes = true }
}

// WithWALCompaction deletes the WAL segments a recovery checkpoint and every consumer
// watermark make redundant (ADR-0131), bounding the log's disk instead of letting it
// grow with all history. It has no effect without WithCheckpoints: the cut is derived
// from a checkpoint, and compaction runs on the tick that takes one.
//
// It is opt-in, unlike checkpointing, for the same reason history retention is
// (ADR-0115): this is the one step here that destroys data. The cut itself is
// conservative — the newest **fully verified** checkpoint (manifest and state files) at
// or below the store, floored by every consumer watermark, with a corrupt, foreign, or
// ahead-of-store checkpoint licensing no deletion at all — but a conservative cut is
// still a deletion, and an operator should choose it.
func WithWALCompaction() Option {
	return func(s *Server) { s.compactWAL = true }
}

// withCheckpointTrigger replaces the checkpoint loop's real ticker with an explicit
// tick channel and, optionally, a completion channel signaled after each triggered
// pass. It is unexported — a test seam, not an operator knob — so a test takes
// checkpoints deterministically: send on ticks, receive on done, then assert, with no
// wall-clock cadence or polling. Mirrors withRetentionTrigger.
func withCheckpointTrigger(ticks <-chan time.Time, done chan struct{}) Option {
	return func(s *Server) {
		s.checkpointTicks = ticks
		s.checkpointDone = done
	}
}

// withCheckpointOffLoopHook installs the just-left-the-loop seam. Test-only, for the
// same reason as withCheckpointTrigger.
func withCheckpointOffLoopHook(fn func(phase string)) Option {
	return func(s *Server) { s.checkpointOffLoop = fn }
}

// offLoop announces that the pass has left the run loop and is about to read the state
// store. It is a no-op unless a test installed the seam.
func (s *Server) offLoop(phase string) {
	if s.checkpointOffLoop != nil {
		s.checkpointOffLoop(phase)
	}
}

// withReadyTimeout shortens the deadline GET /readyz gives the run loop. Like
// withCheckpointTrigger it is a test seam rather than an operator knob: a test that
// wedges the run loop should not have to wait out the production deadline to see the
// probe give up.
func withReadyTimeout(d time.Duration) Option {
	return func(s *Server) { s.readyTimeout = d }
}

// New builds a Server over an already-recovered processor and its store and
// starts the run-loop goroutine. dataDir is the base data directory; the durable
// deployment and draft sidecar stores live in its "deployments" and "drafts"
// subdirectories (ADR-0019). New reloads any deployments found there,
// re-registering them with the processor so recovered instances resolve their
// definition and the UI can render diagrams again. The caller retains ownership
// of proc and store (Close here stops only the loop, not the engine).
func New(proc *engine.Processor, store *state.Store, dataDir string, opts ...Option) (*Server, error) {
	ds, err := newDeployStore(filepath.Join(dataDir, "deployments"))
	if err != nil {
		return nil, err
	}
	decisionDeploys, err := newDecisionStore(filepath.Join(dataDir, "decisions"))
	if err != nil {
		return nil, err
	}
	// Opened beside the two stores whose records carry definition keys, because it is
	// what stops one of those keys being issued twice.
	keySpace, err := newKeySpaceStore(filepath.Join(dataDir, "keyspace"))
	if err != nil {
		return nil, err
	}
	// The engine-wide job-type table. Every compiled process is resolved through it
	// before it is deployed, so the job type a service task's job carries means the
	// same thing across definitions (ADR-0007/0157).
	jobTypes, err := jobtype.NewRegistry(filepath.Join(dataDir, "jobtypes"))
	if err != nil {
		return nil, err
	}
	// A store written before the reserved range reached these indices holds
	// model-authored types on them. The table cannot keep such a record — the index
	// belongs to a built-in now — but dropping it in silence is what would let jobs
	// already on disk be read as the built-in's. So it is said out loud, once, with
	// the name and what its index means now. The server still starts: the repair is
	// not decided yet, and taking an instance down over it would be the larger harm.
	for _, c := range jobTypes.Dropped() {
		logging.Warn(logging.JobTypeIndexCollision,
			"a stored job type sits on an index a built-in has since taken; its parked jobs would be read as that built-in's",
			slog.String("jobType", c.Name), slog.Int("index", int(c.Index)),
			slog.String("indexNowMeans", c.NowMeans))
	}
	drafts, err := newDraftStore(filepath.Join(dataDir, "drafts"))
	if err != nil {
		return nil, err
	}
	playgroundScenarios, err := newPlaygroundScenarioStore(filepath.Join(dataDir, "playground-scenarios"))
	if err != nil {
		return nil, err
	}
	forms, err := newFormStore(filepath.Join(dataDir, "forms"))
	if err != nil {
		return nil, err
	}
	publicLinks, err := newPublicLinkStore(filepath.Join(dataDir, "public-links"))
	if err != nil {
		return nil, err
	}
	projects, err := newProjectStore(filepath.Join(dataDir, "projects"))
	if err != nil {
		return nil, err
	}
	processDocStore, err := processdoc.NewStore(filepath.Join(dataDir, "process-docs"))
	if err != nil {
		return nil, err
	}
	decisionDocStore, err := decisiondoc.NewStore(filepath.Join(dataDir, "decision-docs"))
	if err != nil {
		return nil, err
	}
	catalogStore, err := catalog.NewStore(filepath.Join(dataDir, "catalog"))
	if err != nil {
		return nil, err
	}
	contentSourceStore, err := contentsource.NewStore(filepath.Join(dataDir, "contentsources"))
	if err != nil {
		return nil, err
	}
	orderStore, err := order.NewStore(filepath.Join(dataDir, "orders"))
	if err != nil {
		return nil, err
	}
	taskFolderStore, err := taskfolder.NewStore(filepath.Join(dataDir, "task-folders"))
	if err != nil {
		return nil, err
	}
	userPrefsStore, err := userprefs.NewStore(filepath.Join(dataDir, "user-preferences"))
	if err != nil {
		return nil, err
	}
	startFavouritesStore, err := startfavourites.NewStore(filepath.Join(dataDir, "start-favourites"))
	if err != nil {
		return nil, err
	}
	panoramaStore, err := panorama.NewStore(filepath.Join(dataDir, "panorama-models"))
	if err != nil {
		return nil, err
	}
	infomodelStore, err := infomodel.NewStore(filepath.Join(dataDir, "information-models"))
	if err != nil {
		return nil, err
	}
	capabilityStore, err := capability.NewStore(filepath.Join(dataDir, "capabilities"))
	if err != nil {
		return nil, err
	}
	valueStreamStore, err := capability.NewStreamStore(filepath.Join(dataDir, "value-streams"))
	if err != nil {
		return nil, err
	}
	bundledRealizationStore, err := capability.NewRealizationStore(filepath.Join(dataDir, "capability-realizations"))
	if err != nil {
		return nil, err
	}
	releases, err := newReleaseStore(filepath.Join(dataDir, "releases"))
	if err != nil {
		return nil, err
	}
	grantAudit, err := newGrantAuditStore(filepath.Join(dataDir, "grant-audit"))
	if err != nil {
		return nil, err
	}
	startGrants, err := startgrant.NewStore(filepath.Join(dataDir, "start-grants"))
	if err != nil {
		return nil, err
	}
	pubInterfaces, err := pubinterface.NewStore(filepath.Join(dataDir, "published-interfaces"))
	if err != nil {
		return nil, err
	}
	apiTokenStore, err := newAPITokenStore(filepath.Join(dataDir, "api-tokens"))
	if err != nil {
		return nil, err
	}
	deployTokenStore, err := newDeployTokenStore(filepath.Join(dataDir, "deploy-tokens"))
	if err != nil {
		return nil, err
	}
	oauthClientStore, err := newOAuthClientStore(filepath.Join(dataDir, "oauth-clients"))
	if err != nil {
		return nil, err
	}
	oauthGrantStore, err := newOAuthGrantStore(filepath.Join(dataDir, "oauth-grants"))
	if err != nil {
		return nil, err
	}
	targets, err := newTargetStore(filepath.Join(dataDir, "targets"))
	if err != nil {
		return nil, err
	}
	dmnrefs, err := newDmnRefStore(filepath.Join(dataDir, "dmnrefs"))
	if err != nil {
		return nil, err
	}
	diagramShortcuts, err := newDiagramShortcutStore(filepath.Join(dataDir, "diagram-shortcuts"))
	if err != nil {
		return nil, err
	}
	favourites, err := newFavouriteStore(filepath.Join(dataDir, "favourites"))
	if err != nil {
		return nil, err
	}
	dmnDrafts, err := newDmnDraftStore(filepath.Join(dataDir, "dmn-drafts"))
	if err != nil {
		return nil, err
	}
	users, err := newUserStore(filepath.Join(dataDir, "users"))
	if err != nil {
		return nil, err
	}
	lastLogins, err := newLastLoginStore(filepath.Join(dataDir, "last-logins"), users)
	if err != nil {
		return nil, err
	}
	groups, err := newGroupStore(filepath.Join(dataDir, "groups"))
	if err != nil {
		return nil, err
	}
	directorySync, err := newDirectorySyncStore(filepath.Join(dataDir, "directory-sync"))
	if err != nil {
		return nil, err
	}
	inventoryLoads, err := newInventoryLoadStore(filepath.Join(dataDir, "inventory-loads"))
	if err != nil {
		return nil, err
	}
	discrepancies, err := newDiscrepancyStore(filepath.Join(dataDir, "discrepancies"))
	if err != nil {
		return nil, err
	}
	recertifications, err := newRecertifyStore(
		filepath.Join(dataDir, "recertification-campaigns"),
		filepath.Join(dataDir, "recertification-rows"))
	if err != nil {
		return nil, err
	}
	connectors, err := newConnectorStore(filepath.Join(dataDir, "connectors"))
	if err != nil {
		return nil, err
	}
	callOverrides, err := newCallOverrideStore(filepath.Join(dataDir, "call-overrides"))
	if err != nil {
		return nil, err
	}
	appConstants, err := newApplicationConstantStore(filepath.Join(dataDir, "application-constants"))
	if err != nil {
		return nil, err
	}
	baselines, err := newImportBaselineStore(filepath.Join(dataDir, "import-baselines"))
	if err != nil {
		return nil, err
	}
	hubInstalls, err := newHubInstallationStore(filepath.Join(dataDir, "blueprint-installations"))
	if err != nil {
		return nil, err
	}
	mappings, err := newPackageMappingStore(filepath.Join(dataDir, "package-mappings"))
	if err != nil {
		return nil, err
	}
	srvConstants, err := newServerConstantStore(filepath.Join(dataDir, "server-constants"))
	if err != nil {
		return nil, err
	}
	// Carry a pre-rename install across before opening the store, so templates
	// installed when the area was still called "Marketplace" are still there.
	if err := migrateRepositoryDir(dataDir); err != nil {
		return nil, err
	}
	repositoryStore, err := newRepositoryStore(filepath.Join(dataDir, "repository"))
	if err != nil {
		return nil, err
	}
	// The repository catalog is curated and compiled into the binary (ADR-0081);
	// an invalid bundled package is a build error, so it fails construction here.
	repositoryCatalog, err := loadBundledCatalog()
	if err != nil {
		return nil, err
	}
	inboundSubs, err := newInboundSubStore(filepath.Join(dataDir, "inbound-subscriptions"))
	if err != nil {
		return nil, err
	}
	feedSubs, err := newFeedSubStore(filepath.Join(dataDir, "feed-subscriptions"))
	if err != nil {
		return nil, err
	}
	settings, err := newSettingsStore(filepath.Join(dataDir, "settings"))
	if err != nil {
		return nil, err
	}
	// The node identity is minted here rather than on the first read of the
	// descriptor, for two reasons: a stable id must not be the side effect of
	// somebody's GET, and a data directory this server cannot write to is an
	// operator's problem to see at startup rather than weeks later on a request
	// (ADR-0189 §6).
	node, err := ensureNodeIdentity(settings)
	if err != nil {
		return nil, err
	}
	// DMN reference models are resolved either from a temis model service (when
	// configured) or the zero-config <data-dir>/dmn-models folder. Both satisfy the
	// Resolver interface, so the rest of the server is unaffected (ADR-0034/0014).
	resolver := dmnResolverFromEnv(filepath.Join(dataDir, "dmn-models"))
	blueprints, err := configuredBlueprintSource()
	if err != nil {
		return nil, err
	}
	// quit stops the run loop and every background sweeper alike, so the loop is
	// built from it rather than owning it.
	quit := make(chan struct{})
	s := &Server{
		proc:             proc,
		store:            store,
		dataDir:          dataDir,
		nodeID:           node.ID,
		limits:           limits.Default(), // WithLimits overrides; there is no "no budget"
		remoteNodes:      newRemoteNodeCache(),
		remoteLandscapes: newRemoteLandscapeCache(),
		quit:             quit,
		runLoop:          runloop.New(quit),
		deployments:      map[uint64]*deployment{},
		nextKey:          1,
		versions:         map[string]int32{},
		deploys:          ds,

		// Its own group: gofmt aligns a literal's contiguous run, and folding these
		// into the one above would rewrite every line of it for no change in meaning.
		decisionDeploys:     decisionDeploys,
		keySpace:            keySpace,
		decisionVersions:    map[string]int32{},
		decisionVersionKeys: map[string]map[int32]uint64{},
		jobTypes:            jobTypes,
		workers:             newWorkerRegistry(nil),
		breakers:            newWorkerBreakers(nil),
		gateResume:          map[int32]uint64{},
		serveResume:         map[serveResumeKey]uint64{},
		// Created unconditionally, not with a worker registry: AD is worker-only
		// (ADR-0206), so this server never holds a mock
		// directory of its own and is only ever the place the workers' reports land.
		adMockView:          ad.NewMockView(0),
		sqlMockView:         sqldb.NewMockJournalView(0),
		jobWaiters:          newJobWaiters(),
		drafts:              drafts,
		forms:               forms,
		playgroundScenarios: playgroundScenarios,
		publicLinks:         publicLinks,
		// A public start link tolerates a modest burst then ~1 start/sec per IP;
		// generous for a human intake form, throttling for a script (ADR-0029).
		publicRate: newRateLimiter(20, 1),
		// Registration gets its own budget rather than sharing publicRate: a flood of
		// registrations must not throttle the token exchanges of the clients that
		// already registered, or abuse of the open endpoint becomes an outage for
		// everybody else. Burst enough for an operator wiring up several workers at
		// once, then one every five seconds — slow enough that churning the bounded
		// registry from outside is not worth anyone's time (ADR-0197, ADR-0200).
		registerRate: newRateLimiter(30, 0.2),
		logins:       newLoginGuard(),
		// "Forgot password" mails somebody: a burst of five, then one every twenty
		// seconds per address, and one mail per account per five minutes, so neither a
		// script nor a prankster can turn the form into a mail cannon aimed at a person
		// (ADR-0526).
		recoveryRate:      newRateLimiter(5, 0.05),
		passwordMails:     newRateLimiter(1, 1.0/300),
		projects:          projects,
		releases:          releases,
		grantAudit:        grantAudit,
		startGrants:       startGrants,
		pubInterfaces:     pubInterfaces,
		deployTokenStore:  deployTokenStore,
		deployTokens:      newDeployTokenIndex(),
		apiTokenStore:     apiTokenStore,
		apiTokens:         newAPITokenIndex(),
		instanceCreds:     newInstanceCredentials(),
		oauthClientStore:  oauthClientStore,
		oauthClients:      newOAuthClientIndex(),
		oauthGrantStore:   oauthGrantStore,
		oauthGrants:       newOAuthGrantIndex(),
		oauthCodes:        newOAuthCodeStore(),
		targets:           targets,
		appVersions:       map[string]int32{},
		dmnrefs:           dmnrefs,
		favourites:        favourites,
		diagramShortcuts:  diagramShortcuts,
		panoramaModels:    panoramaStore,
		infomodelModels:   infomodelStore,
		dmnDrafts:         dmnDrafts,
		connectors:        connectors,
		callOverrides:     callOverrides,
		appConstants:      appConstants,
		baselines:         baselines,
		hubInstalls:       hubInstalls,
		mappings:          mappings,
		srvConstants:      srvConstants,
		repository:        repositoryCatalog,
		repositoryStore:   repositoryStore,
		inboundSubs:       inboundSubs,
		inboundHealth:     newInboundHealth(),
		feedSubs:          feedSubs,
		feedPushes:        newFeedPushState(),
		settings:          settings,
		playgroundTTL:     playgroundSessionTTL, // WithPlaygroundSessions overrides both of these
		playgroundSweep:   playgroundReapInterval,
		inboundPoll:       2 * time.Second,          // default tick; WithInboundPollInterval overrides, 0 disables
		feedPush:          2 * time.Second,          // default tick; WithFeedPushInterval overrides, 0 disables
		inboundBatch:      defaultInboundBatch,      // per-poll ReadEvents cap; WithInboundBatchLimit overrides
		exporterPoll:      5 * time.Second,          // OpenSearch export cadence; WithOpenSearchExportInterval overrides (ADR-0114)
		retentionInterval: DefaultRetentionInterval, // history-retention sweep cadence; WithRetentionInterval overrides (ADR-0115)
		retentionBatch:    DefaultRetentionBatch,    // finished instances evaluated per sweep tick
		checkpointKeep:    checkpointKeepDefault,    // published checkpoints kept; WithCheckpointRetention overrides (ADR-0131)
		vaultEnabled:      true,                     // opt-out: built unless WithoutVault is passed (ADR-0070)
		users:             users,
		lastLogins:        lastLogins,
		groups:            groups,
		directorySync:     directorySync,
		inventoryLoads:    inventoryLoads,
		discrepancies:     discrepancies,
		recertifications:  recertifications,
		sessions:          newSessionStore(defaultSessionTTL),
		oidcStates:        newOIDCStateStore(),
		collab:            collab.NewRegistry(),
		collabKeepalive:   collab.KeepaliveInterval,
		dmnResolver:       resolver,
		dmnValidator:      dmn.NewValidator(resolver),
		dmnRegistry:       dmn.NewRegistry(),
		docsEnabled:       true, // opt-out: served unless WithoutDocs is passed (ADR-0043)
		metricsEnabled:    true, // opt-out: served unless WithoutMetrics is passed (ADR-0142)
		readyTimeout:      readyTimeoutDefault,

		applicationRequired: applicationRequiredByDefault,
	}
	// The retention sweep reads its eligibility cutoff from the system clock by
	// default; the options below may replace it (withClock) for a deterministic
	// test. Set here rather than in the literal above to keep the literal's comment
	// alignment intact (invariant I4).
	s.now = func() int64 { return time.Now().UnixNano() }
	// The checkpoint root is derived, not configurable: recovery resolves the same
	// path through checkpoint.Dir, and a knob here could only make them disagree
	// (ADR-0131). Set outside the literal for the same alignment reason as above.
	s.checkpointRoot = checkpoint.Dir(dataDir)
	s.verifyCheckpoint = checkpoint.Verify
	// The documentation area is a service rather than a set of Server methods
	// (ADR-0147). It is built here, after the Server exists, because two of its
	// collaborators are the server's: the shared public-route rate limiter, and the
	// deployment lookup, which reads the registry and so is only ever called from
	// inside the run loop the service was given.
	// Generating a form is design-time authoring that asks the agent Worker an
	// operator already configured (ADR-0255): one endpoint, one credential, one
	// place to change the model. Its collaborators are this server's because the
	// scopes and the single writer are this package's to apply.
	s.formGen = formgen.New(
		s.agentWorkersForGeneration,
		s.dialAgentWorker,
		s.processSourceForGeneration,
	)
	// The FEEL assistant asks the same AI Workers through the same dial: what a model
	// writes there is checked by the engine before the author sees it, which is the
	// one thing it adds to form generation's pattern.
	s.feelGen = feelgen.New(s.agentWorkersForFeel, s.dialAgentWorker)
	s.feelGen.Observe = s.observeFeelAssistant
	s.releaseNotes = releasenotes.New(atlas.Changelog, atlas.ADRIndex)
	if s.miHistory, err = mihistory.New(s.miHistoryView, time.Now, func(v *model.VariableValue) (string, string) {
		view := toVariableView(v)
		return view.Kind, view.Value
	}); err != nil {
		return nil, err
	}
	s.processDocs = processdoc.New(
		s.runLoop,
		processDocStore,
		func(clientIP string) bool { return s.publicRate.allow(clientIP) },
		func(processID string) (processdoc.Deployment, bool) {
			d := s.latestDeploymentByProcessID(processID)
			if d == nil {
				return processdoc.Deployment{}, false
			}
			return processdoc.Deployment{Key: d.Key, Version: d.Version}, true
		},
		token.New,
	)
	// Decision documentation is the same area service for a second artifact kind
	// (ADR-0324). It takes no deployment lookup: a decision
	// document is a sign-off artifact and is usually published before the decision
	// is deployed, so the field would be empty in the case it exists for.
	s.decisionDocs = decisiondoc.New(
		s.runLoop,
		decisionDocStore,
		func(clientIP string) bool { return s.publicRate.allow(clientIP) },
		token.New,
	)
	// The portal catalogue is another area service on the same shape: it takes the
	// run loop, its store, and the server clock, and nothing else.
	s.catalogs = catalog.New(s.runLoop, catalogStore, func() int64 { return s.now() },
		// "Passes as an administrator here" — which with enforcement off is everybody,
		// exactly as Server.isAdmin answers it for every other area. Written with the
		// nil check because a request carries no principal when nobody is signed in.
		func(p *httpapi.Principal) bool { return !s.authEnabled || (p != nil && p.HasRole(RoleAdmin)) })
	// Orders read releases straight from the catalogue store. The closure runs
	// inside the order service's own run-loop closure, so it must not dispatch
	// onto the loop again — Do is a rendezvous, and a nested one would deadlock.
	// The wake is the fulfilment process's only prompt: a settled line publishes
	// a message correlated on the order id, and the orchestrator parked on it asks
	// what may start next. Publishing runs the processor, which is a visit to the
	// loop of its own — so the order service calls this outside its own closure.
	s.catalogStore, s.orderStore = catalogStore, orderStore
	s.reports = &servicereport.Service{
		Now: func() int64 { return s.now() }, Catalogs: catalogStore.Catalogs, ReleasesOf: catalogStore.ReleasesOf,
		MayEdit: s.catalogs.MayEdit, Orders: orderStore.All,
		Inventory: shopInventory{s}, Directory: shopDirectory{s},
		NameOf: s.principalNamer, Audit: auditNamesRead,
	}
	s.orders = order.New(s.runLoop, orderStore, func() int64 { return s.now() },
		catalogStore.Release, s.catalogs.MayOrderFrom,
		// Which groups the recipient is in, for the eligibility check
		// (ADR-0347). It reuses the principal synthesis the
		// reminder route needed — the same question, asked about somebody who is not
		// calling — and takes its group ids and nothing else.
		func(recipient string) ([]string, error) {
			p, err := s.principalOf(recipient)
			if err != nil {
				return nil, err
			}
			return p.GroupIDs, nil
		},
		// Whose name an order may carry (ADR-0349).
		//
		// The operator role, and not a manager relationship. When ADR-0349 was
		// written Atlas held no such relationship; an account may now carry its line
		// manager (ADR-0470), but that record
		// decided only whom an approval goes to. Whether a line manager may order
		// in their people's name is ADR-0349's open question, and a gate does not
		// widen itself because the data for a different rule arrived.
		//
		// With enforcement off there is nobody to be, exactly as everywhere else.
		func(p *httpapi.Principal) bool {
			return !s.authEnabled ||
				(p != nil && (p.HasRole(RoleOperator) || p.HasRole(RoleAdmin)))
		},
		func(message, orderID string, vars map[string]string) error {
			start := make([]model.VariableValue, 0, len(vars))
			for name, value := range vars {
				start = append(start, model.VariableValue{Name: name, Kind: model.VarString, Text: value})
			}
			// A map has no order and start variables are written in the order given,
			// so sort: the same order must produce the same log, live and on replay.
			sort.Slice(start, func(i, j int) bool { return start[i].Name < start[j].Name })
			if message == order.AdvancedMessage {
				s.do(func() { s.publishOrderAdvanced(orderID, start...) })
			} else {
				s.do(func() { s.proc.PublishMessage(message, orderID, start...) })
			}
			return s.drive()
		},
		// The notification's link is built on the operator's configured origin and
		// on nothing else. Deriving it from whichever host the orderer happened to
		// reach would put an internal address in a mail to somebody who cannot
		// resolve it.
		func() string { return s.externalURL },
		func() string { return s.selfURL },
		// The inventory. A right the portal granted is engine state, not order
		// state, because it outlives the order: the instance that produced it is
		// eligible for retention deletion long before the right ends, and a record
		// that cannot be rebuilt after that is not a record. Origin is set here and
		// not by the order service — an order can only ever produce an ordered
		// right, and a package that cannot name another origin cannot mislabel one.
		func(g order.Grant) error {
			s.do(func() {
				grant := s.proc.GrantEntitlement
				if g.Outcome.Set() {
					// The provision's outcome rides the same command as its grant,
					// so one fsync commits both (ADR-0429 §3, I2).
					grant = func(v model.EntitlementValue) {
						s.proc.GrantEntitlementWithOutcome(v, outcomeValue(g.Outcome, orderTriggerSource))
					}
				}
				grant(model.EntitlementValue{
					Principal: g.Principal, ItemID: g.ItemID, VariantID: g.VariantID,
					OrderID: g.OrderID, Since: g.At, Origin: model.OriginOrdered,
					// The end travels with the grant, computed from the ceiling the
					// release froze (ADR-0344). It is set
					// only here, which is what keeps it off adopted and legacy rights:
					// neither is granted by an order, and neither knows when it began.
					Until: g.Until,
					// Who approved the line travels with the grant, so the right keeps
					// its approver after retention has deleted the order.
					ApprovedBy: g.ApprovedBy,
				})
			})
			return s.drive()
		},
		// And the closing of a hold. The reason is Returned and never anything
		// else: this callback is reached only from a line that reached Returned,
		// which is a right that was given back. The correction path — a right
		// reconciliation found the target system does not have — goes through
		// handleRevokeDiscrepancy and says so there, because the two rows assert
		// different things (ADR-0346).
		func(r order.Revocation) error {
			// The position, not the product: the recipient may hold the same
			// product through another order, and that hold stays
			// (ADR-0570).
			s.do(func() {
				if r.Outcome.Set() {
					s.proc.RevokeHoldWithOutcome(r.Principal, r.ItemID, r.OrderID, r.VariantID, r.At,
						model.EndReturned, r.By, outcomeValue(r.Outcome, orderTriggerSource))
					return
				}
				s.proc.RevokeHold(r.Principal, r.ItemID, r.OrderID, r.VariantID, r.At, model.EndReturned, r.By)
			})
			return s.drive()
		},
		// And what they already hold, for the basket's second resolution. Read off
		// the loop: it is one person's inventory, but it is a scan (ADR-0239).
		func(principal string) (map[string]bool, error) {
			out := map[string]bool{}
			err := s.readOffLoop(func(rv *state.ReadView, _ defIndex) error {
				return rv.EntitlementsOf(principal, func(v *model.EntitlementValue) error {
					out[v.ItemID] = true
					return nil
				})
			})
			return out, err
		})
	// The Tasks app's folders are the second such area. Both collaborators are the
	// server's for the same reason: the editor's value lists come from the
	// deployment registry and the user store, which only the loop may read, and the
	// counts come from a walk of the open tasks, which only the server can do.
	s.taskFolders = taskfolder.New(
		s.runLoop,
		taskFolderStore,
		s.taskFolderOptions,
		s.countTaskFolders,
		taskfolder.NewID,
	)
	// Display preferences need nothing from the engine — they are stored and read
	// back — so the loop is their whole collaborator: it is what serializes two
	// tabs saving the same record.
	s.userPrefs = userprefs.New(s.runLoop, userPrefsStore)
	// Start favourites check one thing against the engine — that a process is
	// deployed before it can be starred — and read it on the loop, which the
	// service's own turn already holds when it asks.
	s.startFavourites = startfavourites.New(s.runLoop, startFavouritesStore,
		func(processID string) bool { _, ok := s.versions[processID]; return ok },
		func() int { return int(s.budgets().StartFavourites) })
	// Start grants (ADR-0516) are checked against the directory and the deployment
	// registry in the same loop turn that writes them. Whether authentication is on is
	// read per request: the options that turn it on are applied below.
	s.startGrantAdmin = startgrant.NewService(s.runLoop, s.startGrants, s.startGrantDirectory(),
		s.startGrantTarget, func() bool { return s.authEnabled }, func() int64 { return time.Now().Unix() })
	// Published interfaces (ADR-0373) check the deployed definition, the caller's role
	// on its application and the directory in the same loop turn that writes them.
	s.pubInterfaceSvc = pubinterface.NewService(s.runLoop, s.pubInterfaces, s.pubInterfaceHost(),
		func() bool { return s.authEnabled }, func() int64 { return time.Now().Unix() })
	// Panorama reuses the process-application scope rather than inventing an ACL.
	// The resolver is called only from the service's run-loop turn, so reading the
	// project store here keeps both authorization and model persistence under the
	// same single writer (ADR-0189/0147).
	s.panorama = panorama.New(
		s.runLoop,
		panoramaStore,
		func(r *http.Request, applicationID string) (panorama.ApplicationAccess, error) {
			app, ok, err := s.projects.Get(applicationID)
			if err != nil || !ok {
				return panorama.ApplicationAccess{Exists: ok}, err
			}
			role := app.effectiveRole(httpapi.PrincipalFrom(r.Context()), s.authEnabled)
			return panorama.ApplicationAccess{
				Exists: true, CanView: scopeRank(role) >= scopeRank(ScopeRoleViewer),
				CanEdit: scopeRank(role) >= scopeRank(ScopeRoleEditor), Protected: app.Protected,
			}, nil
		},
		token.New,
		time.Now,
		s.collectBindingCatalog,
		s.collectFacts,
	).WithContextResolver(s.collectContext)
	s.panoramaMesh = panorama.NewMesh(s.runLoop, s.collectLandscape, s.panorama.OverlaysOnLoop, meshMaxNodes, time.Now)
	// The information model reuses the same process-application scope, for the same
	// reason Panorama does: a second ACL would be a second thing to get wrong. The
	// resolver runs only inside the service's loop turn, so authorization and model
	// persistence stay under one writer (ADR-0147, I3).
	s.infomodel = infomodel.New(
		s.runLoop,
		infomodelStore,
		func(r *http.Request, applicationID string) (infomodel.ApplicationAccess, error) {
			app, ok, err := s.projects.Get(applicationID)
			if err != nil || !ok {
				return infomodel.ApplicationAccess{Exists: ok}, err
			}
			role := app.effectiveRole(httpapi.PrincipalFrom(r.Context()), s.authEnabled)
			return infomodel.ApplicationAccess{
				Exists: true, CanView: scopeRank(role) >= scopeRank(ScopeRoleViewer),
				CanEdit: scopeRank(role) >= scopeRank(ScopeRoleEditor), Protected: app.Protected,
			}, nil
		},
		token.New,
		time.Now,
	)
	// The business-architecture registry needs no sharing scope of its own: a
	// capability map exists to cross the silos an application scope draws, so the map
	// is readable by every signed-in identity and written by a modeler (the route table
	// says so). What *is* filtered is the landscape it is compared against — a process
	// outside the caller's scope travels as a placeholder, so a realization pointing at
	// it reads as restricted rather than as missing.
	s.capabilities = capability.New(
		s.runLoop,
		capabilityStore,
		valueStreamStore,
		s.collectCapabilityLandscape,
		s.confirmationHorizon,
		time.Now,
	)
	s.capabilityRecords, s.valueStreamRecords = capabilityStore, valueStreamStore
	s.bundledRealizations = bundledRealizationStore
	s.capabilities.SetBundledRealizations(bundledRealizationStore)
	// Measuring is the one capability read that walks instances, so it is wired
	// separately and runs off the loop (ADR-0239). Everything else in that area is
	// design-time size and runs on it.
	s.capabilities.SetMeasurementResolver(s.measureCapability)
	s.blueprints = blueprints
	s.jobRetryBackoff = job.DefaultRetryBackoff
	for _, opt := range opts {
		opt(s)
	}
	if err := s.openKnowledge(); err != nil {
		return nil, err
	}
	if err := s.openInstalledWorkerTypes(); err != nil {
		return nil, err
	}
	s.storage = s.newStorageMonitor()
	s.newFormLookups()
	s.newFormDecisions()
	s.newFormAvailability()
	// The OAuth token and revocation endpoints draw on a bucket of their own, sized
	// for a confidential server-side client renewing many people's tokens from one
	// address rather than for a person at a public form (limits.TokenEndpointBurst,
	// ADR-0510). Built after the options, so the budgets an installation configured
	// are the ones it holds.
	s.tokenRate = newRateLimiter(float64(s.budgets().TokenEndpointBurst), float64(s.budgets().TokenEndpointRate))
	s.clientMetadata = s.newClientMetadataFetcher()
	s.assertionReplay = newAssertionReplayCache(maxAssertionReplay)
	// The Playground's sandboxes are engines of their own, so the registry is not
	// behind this server's run loop — but *finding* the model a session runs is
	// design-time state and authorization, and both stay here
	// (ADR-0215). Built after the options, so
	// WithPlaygroundSessions reaches the registry it configures.
	s.playgroundSessions = playground.NewRegistry(s.playgroundTTL, playgroundMaxSessions)
	s.playground = playgroundapi.New(s.playgroundSessions, s.playgroundModel, startVarsFromMap)
	// A sandbox's business rule tasks evaluate the decisions this server has deployed,
	// as production's do, rather than being answered by a stub.
	s.playground.Decisions = s.dmnRegistry
	s.playground.DecisionPins = s.playgroundDecisionPins
	// Every sub-service reads the ceilings this server was configured with, rather
	// than the defaults its own constructor set. One assignment each, here, because
	// the options have all run by now: WithLimits is what s.limits already reflects.
	// A service added without a line here keeps the defaults — the completeness test
	// in the limits package is what notices.
	s.formGen.Limits = s.budgets()
	s.feelGen.Limits = s.budgets()
	s.processDocs.Limits = s.budgets()
	s.startGrantAdmin.Limits = s.budgets()
	s.pubInterfaceSvc.Limits = s.budgets()
	s.decisionDocs.Limits = s.budgets()
	s.taskFolders.Limits = s.budgets()
	s.panorama.Limits = s.budgets()
	s.infomodel.Limits = s.budgets()
	s.catalogs.Limits = s.budgets()
	s.userPrefs.Limits = s.budgets()
	// The catalogue can now say which approval rules reach nobody. It asks; the
	// accounts and the groups are the server's, and this is where the two meet.
	s.catalogs.Approvers = approverLookup{s: s}
	s.catalogs.Processes = processLookup{s: s}
	s.catalogs.EntryPoints = processLookup{s: s}
	s.catalogs.Forms = processLookup{s: s}
	s.catalogs.Models = processLookup{s: s}
	s.catalogs.Deployer = catalogDeployer{s: s}
	s.catalogs.Baselines = catalogBaselines{s: s}
	// Which grant marks a catalogue as maintained in another system, and whose writes
	// to it are that system's own (ADR-0565).
	s.catalogs.Publisher = catalogPublisher
	s.catalogs.Personal = processLookup{s: s}
	// And what a structured catalogue's headings name: the capability register.
	s.catalogs.Capabilities = catalog.Register{Loop: s.runLoop, Store: s.capabilityRecords}
	s.catalogs.Remainders = remainderLookup{s: s}
	// The content sources: the credential is resolved on the loop like every
	// Worker's, the fetches and the recheck run off it (I3).
	contentReg := contentsource.NewRegistry(s.runLoop, contentSourceStore, s.resolveConnectorSecret)
	contentReg.Transport = s.contentRoundTripper()
	s.catalogs.Content = contentReg
	s.contentSources = contentsource.NewService(contentReg, func() int64 { return s.now() })
	s.contentSources.Limits = s.budgets()
	s.contentSources.InUse = s.catalogs.BoundTo
	s.contentRunner = contentsource.NewRunner(contentReg, s.catalogs.Rechecks(), func() int64 { return s.now() })
	contentReg.OnChange(s.contentRunner.Reload)
	s.catalogs.BindingChanged = s.contentRunner.Kick
	s.orders.Limits = s.budgets()
	s.orders.CheckAnswers = s.checkOrderAnswers
	// An outcome that comes without a right changing hands — a provision that
	// failed or was refused, a return that failed — is written on its own
	// (ADR-0429 §3).
	s.orders.ReportOutcomesTo(func(o order.Outcome) error {
		_, err := s.recordOutcome(o, orderTriggerSource)
		return err
	})
	s.capabilities.Limits = s.budgets()
	s.playground.Limits = s.budgets()
	// The encrypted secret vault (ADR-0069) is on by default (ADR-0070) unless
	// WithoutVault disabled it. An operator key from the environment is preferred
	// and never persisted; absent one, a key is loaded from — or generated into —
	// <data-dir>/vault.key so the vault works with no provisioning. Built after the
	// options so WithoutVault takes effect before any key file is touched.
	if s.vaultEnabled {
		key, source, err := vault.ResolveKey(filepath.Join(dataDir, "vault.key"))
		if err != nil {
			return nil, err
		}
		if s.vault, err = vault.New(filepath.Join(dataDir, "vault"), key); err != nil {
			return nil, err
		}
		if source == "generated" {
			logging.Info(logging.VaultKeyGenerated,
				"generated a vault master key readable by this account only; set ATLAS_VAULT_KEY for a stronger "+
					"at-rest posture or pass --vault=false to disable (ADR-0070)",
				slog.String("path", filepath.Join(dataDir, "vault.key")))
		}
	}
	// Identity-aware Worker execution (ADR-0475). The
	// policy store opens whatever state it is in — a set that will not build leaves
	// every governed action refused rather than the server down — and the identity
	// service exists only with a vault, where a delegated credential has to live.
	if s.policies, err = policy.Open(s.runLoop, filepath.Join(dataDir, "policies"), time.Now); err != nil {
		return nil, err
	}
	s.policies.Limits = s.budgets()
	s.policies.SetSubjectResolver(func(id string) (authz.Subject, bool) {
		subj, err := s.subjectOf(id)
		return subj, err == nil && subj.Known
	})
	if s.vault != nil {
		identityStores, err := identity.OpenStores(filepath.Join(dataDir, "identity"))
		if err != nil {
			return nil, err
		}
		s.identity = identity.New(s.runLoop, identityStores, s.vault, s.refreshDelegatedToken,
			s.configuredWorkerExists, time.Now)
		s.identity.Limits = s.budgets()
		s.startMicrosoftLinking()
	}
	s.refreshGoverned()

	// When enforcement is on, make sure a fresh instance has an admin to log in
	// with (ADR-0044) and mint the internal service token the in-process MCP
	// adapter uses to authenticate its loopback calls (ADR-0049). Both run before
	// the loop serves traffic, so touching the user store directly here respects
	// the single-writer discipline.
	if s.authEnabled {
		if err := s.bootstrapAdmin(time.Now().Unix()); err != nil {
			return nil, err
		}
		// And bring accounts written before roles were enforced up to the model, so an
		// upgrade takes nothing away from an installation that is running work
		// (rolesupgrade.go). Same goroutine, same reason, and idempotent: each record
		// carries the marker that says it has been through this.
		if err := s.upgradeLegacyRoles(time.Now().Unix()); err != nil {
			return nil, err
		}
		// A login day left behind by an account that is gone is removed before anybody
		// can sign in (lastlogin.go). Reported and not fatal: it is a convenience
		// column, and it must not be what keeps a server from starting.
		if err := s.lastLogins.prune(); err != nil {
			logging.Warn(logging.AuthLoginDateUnrecorded, "login days of deleted accounts could not be pruned",
				slog.String("error", err.Error()))
		}
		token, err := randomHex(32)
		if err != nil {
			return nil, err
		}
		s.internalToken = token
		if s.brokerKey, err = randomHex(32); err != nil {
			return nil, err
		}
	}
	// Ensure the protected system project exists (ADR-0122). Like bootstrapAdmin,
	// this runs on the constructing goroutine before the loop serves traffic, so it
	// touches the project store directly within the single-writer discipline. It is
	// idempotent, so it is safe on every start regardless of auth.
	if err := s.ensureSystemProject(time.Now().Unix()); err != nil {
		return nil, err
	}
	// The in-process DMN worker evaluates business rule tasks off no separate
	// goroutine (the single-binary server drives jobs synchronously on the run
	// loop). One handler serves every process: it resolves each job's decision,
	// inputs, and result variable from the compiled process the job belongs to
	// (ProcessLookup), so it registers once under the reserved DMN job type
	// (compiler.DMNJobTypeIndex). It registers via HandleCompleting because a
	// decision's completion both writes its result back as a process variable and
	// retains the evaluation (inputs, outputs, trace) for debugging (ADR-0066).
	// Wake long-polling workers when a job of their type becomes durable. The notifier
	// fires on the processor's goroutine right after fsync (ADR-0005), so what it calls
	// must be bounded and non-blocking — closing channels, never sending on them.
	proc.SetJobNotifier(func(jobType int32) { s.jobWaiters.notify(jobType) })
	s.jobRunner = job.NewRunner(store, proc)
	// The dispatch gate: the in-process runner asks it before handing a job out and
	// tells it how each one ended, without learning what a Worker is (ADR-0340).
	s.jobRunner.SetGate(jobGate{s})
	// A failed in-process job waits before it is tried again (ADR-0111, amendment
	// 2026-11-04): connector faults are mostly transient — a directory that has not yet
	// replicated what it was just asked to create — and three attempts within one second
	// turned each of them into an incident.
	s.jobRunner.SetRetryBackoff(s.jobRetryBackoff)
	s.breakers.onChange = s.logBreakerChange
	s.jobRunner.HandleCompleting(compiler.DMNJobTypeIndex, func(rd state.Reader) job.CompletingHandler {
		// A business rule task over a file reads it from, and stores its result in, the
		// document store, for the job's own instance (ADR-0548). The summary is cut to
		// the variable budget, because it is a variable.
		return dmn.HandlerWithRows(rd, s.processLookup, s.dmnRegistry, nil, dmn.RowsOptions{
			Docs:       dmnRowDocuments{s},
			MaxSummary: int(s.budgets().Variable),
		})
	})
	// Script-language workers (PowerShell, Python, JavaScript) each register under
	// their reserved job type and resolve each job's script from the compiled
	// process via processLookup, exactly like the DMN worker (ADR-0047). They run
	// arbitrary interpreter code, so only the languages an operator registered with
	// WithScriptWorker subscribe; the rest park.
	for jobType, exec := range s.scriptWorkers {
		s.jobRunner.HandleWithOutput(jobType, func(rd state.Reader) job.OutputHandler { return script.Handler(rd, s.processLookup, exec) })
	}
	// Managed worker job workers (temis, clio, mail, sharepoint, remedy, jira): one
	// registry plus job worker(s) per kind, all driven from the managedConnectorKinds
	// registry so adding a kind needs no new block here. Each registry is created and
	// built before the loop serves traffic and rebuilt on every worker change; a
	// task whose worker is not configured parks until it is.
	if err := s.setupManagedConnectors(store); err != nil {
		return nil, err
	}
	// An HTTP-REST task calls a model-authored endpoint (ADR-0067). One
	// worker serves every process under the reserved REST job type; it resolves each
	// job's method/url/headers/query/result-variable from the compiled process, calls
	// the API off the run loop and after fsync, and writes the JSON response into the
	// task's result variable. The endpoint and headers live in the model; a request's
	// authentication secret is a *reference* the worker resolves at call time from the
	// environment (resolveConnectorSecret, ADR-0041), so a token never lives in a model.
	// For oauth2 (client-credentials) the worker exchanges the client secret for a
	// bearer token through the token provider, caching it until it nears expiry
	// (ADR-0152).
	s.jobRunner.HandleWithOutput(compiler.RestJobTypeIndex, func(rd state.Reader) job.OutputHandler {
		return rest.Handler(rd, s.processLookup, rest.NewHTTPClient(), s.resolveConnectorSecret, rest.NewTokenProvider())
	})
	// A SCIM 2.0 task provisions/reads an identity resource against a
	// model-authored service provider (ADR-0153). Like REST the base URL and resource
	// live in the model and the authentication secret is a *reference* the worker
	// resolves at call time (resolveConnectorSecret, ADR-0041); unlike REST it speaks
	// SCIM (application/scim+json, resource-path URLs, filtered search). One worker
	// serves every process under the reserved SCIM job type.
	s.jobRunner.HandleWithOutput(compiler.ScimJobTypeIndex, func(rd state.Reader) job.OutputHandler {
		return scim.Handler(rd, s.processLookup, scim.NewHTTPClient(), s.resolveConnectorSecret)
	})
	// A generic LDAP task performs a directory operation (search/add/modify/
	// delete/modify-password) against a model-authored server (ADR-0154). The server URL
	// and DNs live in the model; the bind password is a *reference* the worker resolves
	// at call time (resolveConnectorSecret, ADR-0041). One worker serves every process
	// under the reserved LDAP job type; each job dials, binds, operates, and closes.
	//
	// The dialer pools its connections (ADR-0154, amended): a run over a few hundred
	// accounts would otherwise pay a handshake and a bind per entry. The pool is keyed
	// by the whole credential, so a connection bound as one identity is never handed to
	// a job asking for another, and Close releases what it holds at shutdown.
	s.ldapPool = ldap.NewPool(ldap.NewDialer(), ldap.PoolOptions{})
	s.jobRunner.HandleWithOutput(compiler.LdapJobTypeIndex, func(rd state.Reader) job.OutputHandler {
		return ldap.HandlerWithDocuments(rd, s.processLookup, s.ldapPool, s.resolveConnectorSecret, jobDocuments{s: s})
	})
	// A SOAP / Web Services (WSDL) task invokes an operation against a
	// model-authored web-service endpoint (ADR-0165) — reading identities (import) or
	// provisioning accounts (outbound). Like REST the endpoint and body live in the model
	// and any authentication secret is a *reference* the worker resolves at call time
	// (resolveConnectorSecret, ADR-0041); the worker wraps the body in a SOAP envelope,
	// carries the SOAPAction, and turns a SOAP fault into the job-failure message. One
	// worker serves every process under the reserved SOAP job type.
	s.jobRunner.HandleWithOutput(compiler.SoapJobTypeIndex, func(rd state.Reader) job.OutputHandler {
		return soap.Handler(rd, s.processLookup, soap.NewHTTPClient(), s.resolveConnectorSecret)
	})
	// An Active Directory task performs an AD-specific provisioning operation
	// (create-user, set-password via unicodePwd, enable/disable via userAccountControl,
	// add/remove a group member) against a model-authored server (ADR-0166). AD speaks
	// LDAP; the server URL and DNs live in the model, the bind password is a *reference*
	// the worker resolves at call time (resolveConnectorSecret, ADR-0041). One worker
	// serves every process under the reserved AD job type; each job dials, binds,
	// operates, and closes.
	// A shop send task states how a product action ended (ADR-0429 §4). It is the
	// server's own: it reads the order and hands the outcome back on the completion,
	// which the engine appends in the batch that completes the job.
	s.jobRunner.HandleCompleting(compiler.ShopJobTypeIndex, func(rd state.Reader) job.CompletingHandler {
		return s.shopTaskHandler(rd)
	})
	// A shop command task asks a held position for one of its product's actions in
	// the name of its process's application (ADR-0429 §4, §10 decision 1). It acts
	// through the order act, which waits on the run loop, so only a round that works
	// its jobs off the loop takes it.
	s.jobRunner.HandleOffLoop(compiler.ShopCommandJobTypeIndex, func(rd state.Reader) job.CompletingHandler {
		return s.shopCommandHandler(rd)
	})
	s.jobRunner.HandleWithOutput(compiler.AdJobTypeIndex, func(rd state.Reader) job.OutputHandler {
		// No directory registry in-process: a task naming a Console-configured
		// directory is served by the worker that holds it (ADR-0164/0168), and this
		// path exists only for a task that carries its own url.
		// A search may write its result as a document, for the job's own instance
		// (docs/planning/ad-search-as-document.md).
		return ad.HandlerWithDocuments(rd, s.processLookup, ad.NewDialer(), s.resolveConnectorSecret, nil, jobDocuments{s: s})
	})
	// A CSV-import service task parses an uploaded CSV (a `csvText` variable) against
	// a `columnConfig` layout into a `rows` collection, in-process, so a batch of
	// records is ingested and validated on the engine with the file arriving through a
	// user-task form rather than a side-channel endpoint (ADR-0087). One worker serves
	// every process under the reserved CSV-import job type.
	s.jobRunner.HandleWithOutput(compiler.CsvImportJobTypeIndex, func(rd state.Reader) job.OutputHandler {
		// A source variable may name an uploaded document rather than hold its text
		// (ADR-0543).
		return csvimport.HandlerWithStores(rd, s.processLookup, s.readDocumentBytes, func(instance uint64) csvimport.DocumentStore {
			return jobDocuments{s: s, instance: instance}
		})
	})
	// A web-scraping service task fetches a model-authored URL and extracts the
	// elements matching a CSS selector, in-process, off the run loop and after fsync,
	// writing the extracted values into the task's result variable as a JSON array.
	// The URL and selector live in the model, like REST (ADR-0118). One worker serves
	// every process under the reserved web-scrape job type.
	s.jobRunner.HandleWithOutput(compiler.WebScrapeJobTypeIndex, func(rd state.Reader) job.OutputHandler {
		return webscrape.Handler(rd, s.processLookup, webscrape.NewHTTPClient())
	})
	// A directory-file task reads or writes LDIF/DSML entries (ADR-0171).
	// Like CSV it is a pure transform — no network, no credential — so it runs here as
	// well as on a worker, and neither placement can block the other.
	s.jobRunner.HandleWithOutput(compiler.LdifJobTypeIndex, func(rd state.Reader) job.OutputHandler {
		return ldif.Handler(rd, s.processLookup)
	})
	// User-provisioning worker (ADR-0123), opt-in. The handler mutates the
	// run-loop-owned user store, so it is a closure over s and runs on the loop (the
	// server drives jobs synchronously); it is gated at runtime to the system project.
	// The knowledge engine's verification task (AKE10 PR 10), only with --knowledge.
	// Off the loop: it asks the loop for the verifier and the owners' rules.
	if s.knowledgeOn {
		s.jobRunner.HandleOffLoop(compiler.KnowledgeVerifyJobTypeIndex, s.knowledgeVerifyHandler)
	}
	if s.userProvisioning {
		s.jobRunner.Handle(compiler.UserConnectorJobTypeIndex, func(rd state.Reader) job.Handler { return s.userConnectorHandler(rd) })
	}
	// Kinds the operator moved to a worker lose their in-process handler here, after
	// every registration path has run (ADR-0168).
	if err := s.applyOffloadedKinds(); err != nil {
		return nil, err
	}
	// The floor first, so the counter starts above every key ever issued rather than
	// above every key that still has a record. loadDeployments then raises it further
	// for the records that survive, which is what keeps an installation that predates
	// the floor correct.
	if err := s.loadKeyFloor(); err != nil {
		return nil, err
	}
	if err := s.loadDeployments(); err != nil {
		return nil, err
	}
	// Rebuild the per-application release counter from the durable release records,
	// so the next publish after a restart continues the sequence (ADR-0128).
	if err := s.loadReleaseVersions(); err != nil {
		return nil, err
	}
	// Same discipline for the per-process documentation counter, so an export after
	// a restart continues the sequence instead of minting a second v1 (ADR-0143).
	if err := s.processDocs.LoadVersions(); err != nil {
		return nil, err
	}
	// And for the per-decision one (ADR-0324).
	if err := s.decisionDocs.LoadVersions(); err != nil {
		return nil, err
	}
	// Peer deploy tokens (ADR-0129) into the in-memory index the auth middleware
	// reads, so a peer's credential keeps working across a restart.
	if err := s.loadAPITokens(); err != nil {
		return nil, err
	}
	s.checkWorkerTokenEnv()
	if err := s.loadDeployTokens(); err != nil {
		return nil, err
	}
	// Registered OAuth clients and the grants people approved for them (ADR-0200).
	// Both into their in-memory indexes before traffic, for the reason the token
	// indexes exist: resolving a credential happens on a handler goroutine and must
	// touch neither the disk nor a run-loop-owned store.
	if err := s.loadOAuth(); err != nil {
		return nil, err
	}
	// Push per-server call-activity overrides into the processor. Runs after
	// loadDeployments so a pin's version resolves to a definition key, and before the
	// loop serves traffic so touching the processor directly is single-writer-safe
	// (ADR-0105).
	if err := s.loadCallOverrides(); err != nil {
		return nil, err
	}
	// And the constants this installation holds — each application's and its own — with
	// the facts the namespaces carry, which a bound constant is seeded from (ADR-0453,
	// ADR-0456). Same place and same reason as the overrides above.
	if err := s.loadHeldConstants(); err != nil {
		return nil, err
	}
	// Bootstrap-deploy Atlas's own platform processes into the protected system
	// project (ADR-0122), when enabled. Runs after loadDeployments so its
	// idempotency check sees the recovered deployments (a restart adds no versions),
	// and before the loop serves traffic so the deploy path is single-writer-safe —
	// the same discipline loadDeployments itself uses.
	if s.deploySysProcs {
		if err := s.ensureSystemProcesses(time.Now().Unix()); err != nil {
			return nil, err
		}
		// Mint the public start link for the self-service registration process so a
		// fresh instance's login screen offers a "Registrieren" link out of the box
		// (ADR-0126). Runs after ensureSystemProcesses so the default process is
		// deployed, and before the loop serves so the mint is single-writer-safe.
		if err := s.ensureRegistrationLink(time.Now().Unix()); err != nil {
			return nil, err
		}
	}
	// Switching the catalogue off is never refused, but it is not silent about the
	// orders it strands: after recovery and the deployments, before the loop serves,
	// so the counters and the stores are read directly (ADR-0434).
	if s.catalogueOff {
		s.warnCatalogueWorkInFlight()
	}
	// Build the OpenSearch exporter when configured (ADR-0114). It tails the durable
	// WAL under dataDir and is bounded by the state store's applied-position
	// watermark (LastAppliedPosition), so it only ever indexes records that are on
	// disk — durable-before-visible (I2) — while never touching the processor.
	if s.osExportCfg.Enabled() {
		exp, err := opensearch.New(
			filepath.Join(dataDir, "wal"),
			s.store.LastAppliedPosition,
			opensearch.NewHTTPClient(s.osExportCfg),
			s.osExportCfg.Index,
			opensearch.NewPositionStore(filepath.Join(dataDir, "exporter")),
		)
		if err != nil {
			return nil, err
		}
		s.exporter = exp
	}

	// The job-history exporter, when an operator named a worker for it. It is a
	// plain goroutine rather than one of the tracked three: nothing waits for it, and
	// a shutdown that blocked on draining telemetry would be the tail wagging the dog.
	//
	// The registry holds it too, because the settle path is where a run becomes a
	// history entry.
	s.workers.history = s.history
	if s.history != nil {
		go s.history.run(quit)
	}

	s.wg.Add(3)
	go s.loop()
	// The knowledge index reads the owners through the loop, so its first build can
	// only start now. It runs on a goroutine of its own and never holds the loop for
	// longer than one read of the owners (AKE10 §2).
	s.startKnowledge()

	// Supervised workers, if the operator asked for any on the command line, or if the
	// default opt-out set applies. They stop with the server: the same `atlas worker`
	// an operator could run by hand, just launched here (ADR-0157 step 7).
	//
	// They are registered after the run loop is running because a worker's environment
	// is read from the worker store, and the store is the loop's to read.
	if len(s.SuperviseSpecs) > 0 {
		s.supervisor = newSupervisor(quit)
		for i, spec := range s.SuperviseSpecs {
			// The argv is derived only from typed server configuration. A request
			// can restart this fixed worker, never add an argument or command.
			args := supervisedWorkerArgs(s.superviseURL, spec, s.superviseHandles[i])
			s.supervisor.add(spec, args, s.superviseEnv(spec))
		}
	}
	// Installed Worker Type artifacts (ADR-0535, migration step 3). They are
	// verified before every start; an install while running adds to this supervisor.
	s.superviseInstalled(quit)
	if s.supervisor != nil {
		s.supervisor.start()
	}
	go s.timerScheduler(time.Second)
	// The storage monitor reads the disk on its own goroutine — a statfs, off the run
	// loop — and its first reading is taken at once, so the admission check below the
	// routes has an answer before the first write arrives (ADR-0481).
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.storage.Run(quit, storage.DefaultInterval)
	}()
	// The collaboration reaper evicts idle detached session participants (MCP
	// agents that stopped polling) and releases their locks (ADR-0140). It runs off
	// the run loop — the collab registry is its own mutex-guarded, engine-independent
	// state — so it never touches the processor or the invariants.
	go s.collabReaper(collab.ReapInterval)
	// A Playground sandbox is a live engine and a directory on disk, and a closed
	// browser tab never says goodbye. The reaper is what keeps an abandoned session
	// from holding either for ever. Like the collaboration reaper it runs off the
	// run loop: sessions own their own writers.
	s.wg.Add(1)
	go s.playgroundReaper(s.playgroundSweep)
	// The clio inbound bridge polls configured subscriptions and republishes new
	// clio events as Atlas messages (ADR-0075). It is a separate goroutine like the
	// timer scheduler — it does its network reads off the run loop and hands only the
	// resulting publish onto it (invariant I3). A non-positive interval disables it.
	if s.inboundPoll > 0 {
		s.wg.Add(1)
		go s.inboundBridge(s.inboundPoll)
	}
	// Push delivery POSTs the event feed to the cloudevents Workers its subscriptions
	// name (ADR-0433): a goroutine
	// like the inbound bridge, its network I/O off the run loop and only the cursor's
	// write on it. A non-positive interval disables it.
	if s.feedPush > 0 {
		s.wg.Add(1)
		go s.feedPusher(s.feedPush)
	}
	// The content recheck (ADR-0491 §
	// 9): a goroutine per content source, its network I/O off the run loop and
	// only its findings written through it. Not on a server that serves no
	// catalogue — there is nothing to show content in.
	if !s.catalogueOff {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.contentRunner.Run(quit)
		}()
	}
	// The OpenSearch exporter tails the durable log and bulk-indexes new records
	// (ADR-0114). Like the timer scheduler and inbound bridge it is a separate
	// goroutine doing its I/O off the run loop; it reads only the durable WAL files
	// and the concurrent-safe applied-position watermark, so it never funnels
	// through do() and never touches the processor (invariant I3).
	if s.exporter != nil {
		s.wg.Add(1)
		go s.exporterLoop(s.exporterPoll)
	}
	// History retention hard-deletes finished instances past the max age, gated on the
	// exported (else durable) position (ADR-0115). The sweeper always runs: retention is
	// configured server-wide *or* per definition (atlas:historyTtl, ADR-0144), and a
	// definition carrying one can be deployed at any moment — so the cheap standing tick
	// is what makes a mid-flight deploy take effect. A tick with nothing due and no
	// server-wide age costs one empty range scan of the expiry index (ADR-0146). Like the
	// other pollers it
	// computes wall-clock time off the run loop and hops onto it via do() to touch the
	// processor and its bounded, resumable cursor.
	s.wg.Add(1)
	go s.retentionSweeper(s.retentionInterval)
	// The document store's sweep removes uploads nobody used within their time to live
	// and documents whose instances history retention removed. It reads state through a
	// view, off the run loop, and touches nothing until the store exists.
	s.wg.Add(1)
	go s.documentSweeper(documentSweepInterval)
	// Recovery checkpoints bound restart time (ADR-0131). Off unless a cadence is
	// configured. Unlike the pollers above, this one's actual work happens *on* the run
	// loop — a snapshot is only exact at a batch boundary (invariant I3) — so the
	// goroutine exists to own the cadence and the off-loop pruning, not the snapshot.
	if s.metricsEnabled {
		if err := s.buildMetrics(); err != nil {
			return nil, err
		}
		// The run-loop reference probe (runloopprobe.go) measures the single writer on a
		// fixed cadence, whatever the traffic. It runs only with metrics, because the
		// registry is the only place its measurements go.
		s.wg.Add(1)
		go s.runLoopProbe(&runLoopProber{srv: s, metrics: s.probeStats, deadline: runLoopProbeDeadline})
	}
	if s.checkpointInterval > 0 {
		s.checkpointRequests = make(chan checkpointRequest)
		s.wg.Add(1)
		go s.checkpointLoop(s.checkpointInterval)
	}
	return s, nil
}

// exporterLoop polls the durable log on a fixed cadence and hands each newly
// durable batch of records to the OpenSearch exporter (ADR-0114). A tick error
// (OpenSearch unreachable, a transient index failure) is logged and retried on the
// next tick — the exporter leaves its high-water mark unadvanced on failure, so no
// record is skipped and delivery stays at-least-once.
//
// The trigger is a seam for deterministic tests: production runs a real ticker,
// while a test injects an explicit tick channel (withExporterTrigger) so an export
// pass runs exactly when the test says — no cadence to race, no polling. When
// exporterTicked is set the loop signals it after each triggered pass so the test can
// await completion. This mirrors the retention sweep's clock/ticker seam.
func (s *Server) exporterLoop(every time.Duration) {
	defer s.wg.Done()
	ticks := s.exporterTicks
	if ticks == nil {
		t := time.NewTicker(every)
		defer t.Stop()
		ticks = t.C
	}
	for {
		select {
		case <-s.quit:
			return
		case <-ticks:
			if n, err := s.exporter.Tick(context.Background()); err != nil {
				logging.Warn(logging.ExporterTickFailed, "opensearch export tick failed; will retry next tick",
					slog.String("error", err.Error()))
			} else if n > 0 {
				logging.Info(logging.ExporterIndexed, "indexed records into opensearch",
					slog.Int("records", n))
			}
			if s.exporterTicked != nil {
				select {
				case s.exporterTicked <- struct{}{}:
				case <-s.quit:
					return
				}
			}
		}
	}
}

// retentionSweeper runs the history-retention sweep on a fixed cadence (ADR-0115).
// Wall-clock "now" is read from s.now() off the run loop; the sweep itself hops onto
// the loop via do() so its scan, purge commands, and cursor are single-writer-safe.
//
// The trigger and clock are seams for deterministic tests (invariant I4): production
// runs a real ticker and the system clock, while a test injects an explicit tick
// channel and a fixed clock (withRetentionTrigger/withClock) so a sweep fires exactly
// when the test says and evaluates a time the test controls — no scheduling luck, no
// wall-clock-tuned durations. When retentionSwept is set the sweeper signals it after
// each triggered sweep so the test can await completion.
func (s *Server) retentionSweeper(every time.Duration) {
	defer s.wg.Done()
	ticks := s.retentionTicks
	if ticks == nil {
		t := time.NewTicker(every)
		defer t.Stop()
		ticks = t.C
	}
	for {
		select {
		case <-s.quit:
			return
		case <-ticks:
			// A purge writes its events before it frees anything, so it waits while the
			// disk is below the reserve; finished instances stay eligible meanwhile.
			if !s.writesPaused() {
				now := s.now()
				s.do(func() { s.sweepRetention(now) })
			}
			if s.retentionSwept != nil {
				select {
				case s.retentionSwept <- struct{}{}:
				case <-s.quit:
					return
				}
			}
		}
	}
}

// defaultTriggerReceiptTTL is how long a trigger receipt is kept when the operator
// set nothing (ADR-0425).
const defaultTriggerReceiptTTL = 30 * 24 * time.Hour

// pruneTriggerReceipts drops the trigger receipts older than their retention, at
// most once an hour. It runs on the run loop, inside the retention sweep's turn.
func (s *Server) pruneTriggerReceipts(now int64) {
	if now-s.lastReceiptPrune < int64(time.Hour) {
		return
	}
	s.lastReceiptPrune = now
	ttl := s.triggerReceiptTTL
	if ttl <= 0 {
		ttl = defaultTriggerReceiptTTL
	}
	cutoff := now - int64(ttl)
	if stale, err := s.store.HasTriggerReceiptBefore(cutoff); err != nil || !stale {
		return
	}
	s.proc.PruneTriggerReceipts(cutoff)
	_ = s.proc.RunUntilIdle()
}

// purgeTarget is one finished instance a sweep decided to hard-delete, carrying the
// history value the purge command needs (its definition key, and the purge due date that
// locates its schedule entry) so neither the command nor applyToState reads it again.
type purgeTarget struct {
	key uint64
	pi  model.ProcessInstanceValue
}

// sweepRetention hard-deletes the finished instances that are eligible now, from two
// sources: what a definition's own historyTtl scheduled (the due-date index, ADR-0146)
// and — only when the operator configured a server-wide max age — what that age has
// caught in the bounded key-order window (ADR-0115). Both apply the same export gate, so
// nothing is deleted before it is archived. It runs inside a do() turn, so the scans, the
// purge commands it enqueues, and the cursor advance are one atomic single-writer step.
// Errors are logged and retried next tick.
func (s *Server) sweepRetention(now int64) {
	s.pruneTriggerReceipts(now)
	s.pruneEventFeed(now)
	s.pruneEventLog(now)
	// A transient read error just skips this tick (retried on the next), matching the
	// silent, best-effort style of the other run-loop pollers (timerScheduler).
	safePos, err := s.retentionSafePosition()
	if err != nil {
		return
	}
	targets := s.scheduledPurges(now, safePos)
	if s.retentionMaxAge > 0 {
		targets = s.agedPurges(targets, now, safePos)
	}
	if len(targets) == 0 {
		return
	}
	for i := range targets {
		s.proc.PurgeInstance(targets[i].key, &targets[i].pi)
	}
	// Applying the purge commands is the whole of the work: a purge unblocks no
	// in-process handler. An error is retried on the next tick.
	_ = s.proc.RunUntilIdle()
	// No single age to name: instances in one sweep may have come due under different
	// per-definition TTLs, or under the server-wide age (ADR-0144).
	logging.Info(logging.RetentionPurged, "purged finished instances past their history TTL",
		slog.Int("instances", len(targets)))
}

// scheduledPurges collects the instances whose declared history TTL has elapsed, by
// range-scanning the due-date index up to now for at most one batch (ADR-0146). This is
// what makes a tick cost what is *due* rather than what the history *holds*: an idle
// server pays one empty scan, and a due instance is never delayed by the millions of
// finished records that no policy can touch. An instance whose events are not yet
// exported keeps its index entry and is re-offered on the next tick — the export gate
// delays a purge, it never cancels one (ADR-0115).
func (s *Server) scheduledPurges(now int64, safePos uint64) []purgeTarget {
	var targets []purgeTarget
	if _, err := s.store.DueHistoryExpiries(now, s.retentionBatch, func(_ int64, piKey uint64) error {
		pi, ok, err := s.store.ProcessInstance(piKey)
		if err != nil {
			return err
		}
		// No record behind the entry: nothing to delete, and nothing to decide from.
		if !ok {
			return nil
		}
		if pi.CompletedPosition != 0 && pi.CompletedPosition <= safePos {
			targets = append(targets, purgeTarget{piKey, *pi})
		}
		return nil
	}); err != nil {
		return nil
	}
	return targets
}

// agedPurges appends what the server-wide max age has caught, from one bounded, resumable
// window of the history in key order (ADR-0115). That age has no schedule behind it — it
// is a flag that can change between restarts, and it is the only thing that reaches
// records finished before ADR-0146 indexed them — so this path still scans rather than
// asks. A definition's own TTL wins over the age for its instances (ADR-0144), and an
// instance already scheduled above is skipped so one sweep never purges it twice.
func (s *Server) agedPurges(targets []purgeTarget, now int64, safePos uint64) []purgeTarget {
	scheduled := make(map[uint64]struct{}, len(targets))
	for i := range targets {
		scheduled[targets[i].key] = struct{}{}
	}
	next, more, err := s.store.CompletedProcessInstancesFrom(s.retentionCursor, s.retentionBatch,
		func(key uint64, v *model.ProcessInstanceValue) error {
			if _, dup := scheduled[key]; dup {
				return nil
			}
			// The max age is the instance's own definition's when it declares one, else the
			// server-wide setting (ADR-0144); zero means nothing retains this instance.
			maxAge := s.retentionAgeFor(v.ProcessDefKey)
			if maxAge <= 0 {
				return nil
			}
			// Eligible only when old enough AND export-provable: a zero CompletedPosition
			// (a record written before this feature) is never provably exported, so it is
			// conservatively skipped rather than deleted (ADR-0115).
			if v.CompletedAt <= now-maxAge && v.CompletedPosition != 0 && v.CompletedPosition <= safePos {
				targets = append(targets, purgeTarget{key, *v})
			}
			return nil
		})
	if err != nil {
		return targets
	}
	// Advance the cursor; wrap to genesis at the end so the next pass re-evaluates
	// instances that have since aged past the cutoff or become exported.
	if more {
		s.retentionCursor = next
	} else {
		s.retentionCursor = 0
	}
	return targets
}

// retentionAgeFor returns the retention max age in nanoseconds that governs a finished
// instance of defKey: the definition's own atlas:historyTtl when it declares one
// (ADR-0144), otherwise the server-wide max age. Zero means no retention applies and
// the instance is kept indefinitely — the case for an undeployed definition (its
// compiled process is gone, so only a server-wide setting can still reach it). Reads
// the deployment registry, so it runs on the loop, inside the sweep's do() turn.
func (s *Server) retentionAgeFor(defKey uint64) int64 {
	if cp := s.processLookup(defKey); cp != nil {
		if ttl := cp.HistoryTtlNanos(); ttl > 0 {
			return ttl
		}
	}
	return s.retentionMaxAge.Nanoseconds()
}

// retentionSafePosition is the highest log position safe to hard-delete up to: the
// exporter's high-water mark when the exporter is enabled (delete only what OpenSearch
// already holds — the operator's export-before-delete requirement), otherwise the
// state store's durable applied position (retention still works standalone, with the
// WAL as the archive of record). See ADR-0115.
func (s *Server) retentionSafePosition() (uint64, error) {
	if s.exporter != nil {
		return s.exporter.HighWaterMark(), nil
	}
	return s.store.LastAppliedPosition()
}

// checkpointLoop publishes a recovery checkpoint on a fixed cadence and prunes the
// ones it makes redundant (ADR-0131). A failed pass is logged and retried on the next
// tick: a checkpoint is an optimization over the WAL, never a durability step, so
// losing one costs a slower recovery and nothing else (invariant I2).
//
// The trigger is the same seam the retention sweep and exporter use — production runs
// a real ticker, a test injects an explicit channel (withCheckpointTrigger) so a
// checkpoint is taken exactly when the test says. When checkpointDone is set the loop
// signals it after each triggered pass so the test can await completion.
func (s *Server) checkpointLoop(every time.Duration) {
	defer s.wg.Done()
	ticks := s.checkpointTicks
	if ticks == nil {
		t := time.NewTicker(every)
		defer t.Stop()
		ticks = t.C
	}
	// last is the position most recently reported as published. An idle server
	// re-publishes nothing (Publish is a no-op at an existing position), so tracking it
	// keeps the cadence from logging the same line forever. Only this goroutine reads
	// or writes it, so it stays a local.
	var last uint64
	for {
		select {
		case <-s.quit:
			return
		case req := <-s.checkpointRequests:
			// An operator asked for a pass (ADR-0131 slice 8). It runs *here*, on the same
			// goroutine as the cadence, so an on-demand pass and a scheduled one can never
			// overlap — and it is the same pass, not a second code path.
			res := s.runCheckpointPass(&last, req.compact)
			select {
			case req.reply <- res:
			case <-s.quit:
				return
			}
		case <-ticks:
			s.runCheckpointPass(&last, false)
			if s.checkpointDone != nil {
				select {
				case s.checkpointDone <- struct{}{}:
				case <-s.quit:
					return
				}
			}
		}
	}
}

// runCheckpointPass takes a checkpoint and, when compaction is enabled, compacts on the
// same pass: the checkpoint just taken is what licenses any new deletion, so running the
// two together keeps them in one order. It records the result for the status endpoint
// and returns it for the operator who asked.
//
// compact asks for compaction on this one pass when the server does not compact on its
// own: an administrator's request, after a confirmation, is the choice --compact-wal
// leaves to a person (ADR-0486). It changes
// nothing about the cut — the same checkpoint, watermarks and backup gate decide it.
//
// last carries the position most recently *logged* as published. An idle server
// re-publishes nothing (Publish is a no-op at an existing position), so tracking it keeps
// the cadence from logging the same line forever. Only the checkpoint goroutine touches
// it, so it needs no lock.
func (s *Server) runCheckpointPass(last *uint64, compact bool) checkpointPass {
	res := checkpointPass{At: s.now()}
	pos, err := s.takeCheckpoint()
	res.Position = pos
	if err != nil {
		res.CheckpointError = err.Error()
	}
	if pos != 0 && pos != *last {
		*last = pos
		logging.Info(logging.CheckpointPublished, "published a recovery checkpoint; recovery replays only past it",
			slog.Uint64("position", pos))
	}
	if s.compactWAL || compact {
		res.Compaction = true
		removed, note, cerr := s.compactLog()
		res.SegmentsRemoved = removed
		res.Note = note
		if cerr != nil {
			res.CompactionError = cerr.Error()
		}
	}
	s.lastPassMu.Lock()
	s.lastPass = &res
	s.lastPassMu.Unlock()
	return res
}

// takeCheckpoint publishes one checkpoint and prunes older ones, returning the position
// it captured (zero when nothing was published — an idle server or a failed pass).
//
// It is two halves, and which half runs where is the point.
//
// The **snapshot** hops onto the run loop via do(): between batches, the store's applied
// position and the state it holds agree exactly, which is precisely what makes a
// checkpoint's consistency boundary meaningful (invariant I3). That half is bounded — a
// flush and a directory of hard links to immutable files.
//
// The **commit** then runs off the loop, and has to. It checksums the staged directory,
// which means reading every byte of the state store; on a store of any size that is by
// far the longest step, and on the loop it would stop command processing — and with it
// every request the API serves, since even an off-loop reader takes a loop turn to open
// its view. The staged directory is a set of hard links under a name nothing else looks
// at, so the writer running on during the commit cannot change what is published.
// Pruning runs off the loop for the same reason, and is safe there because only this
// goroutine ever publishes into the root.
func (s *Server) takeCheckpoint() (uint64, error) {
	var staged *checkpoint.Staged
	var err error
	s.do(func() {
		var applied uint64
		if applied, err = s.store.LastAppliedPosition(); err != nil || applied == 0 {
			return // nothing durable yet: there is no state worth snapshotting
		}
		staged, err = s.proc.StageCheckpoint(s.checkpointRoot)
	})
	if err != nil {
		logging.Warn(logging.CheckpointFailed, "taking a recovery checkpoint failed; will retry next tick",
			slog.String("error", err.Error()))
		return 0, err
	}
	if staged == nil {
		// Nothing durable yet, or the loop is closing and the closure never ran. Either
		// way no snapshot was taken, so there is nothing to commit.
		return 0, nil
	}
	s.offLoop("commit")
	if _, err := staged.Commit(); err != nil {
		// Commit clears its own temporary directory, so a failed pass leaves nothing
		// behind for the next one to trip over.
		logging.Warn(logging.CheckpointFailed, "publishing a recovery checkpoint failed; will retry next tick",
			slog.String("error", err.Error()))
		return 0, err
	}
	pos := staged.AppliedPosition()
	// The commit just hashed exactly the files it published, which is the verification
	// a metrics scrape would otherwise repeat (ADR-0488).
	// A position that was already published hashed nothing, so it renews no verdict.
	if !staged.AlreadyPublished() {
		s.rememberPublished(pos)
	}
	if err := checkpoint.Prune(s.checkpointRoot, s.checkpointKeep); err != nil {
		// The checkpoint is published either way; a failed prune costs disk, not recovery,
		// so it is reported without discarding the position that was captured.
		logging.Warn(logging.CheckpointPruneFailed,
			"pruning old checkpoints failed; will retry next tick — this costs disk, not recovery",
			slog.String("error", err.Error()), slog.Uint64("position", pos))
		return pos, err
	}
	return pos, nil
}

// compactLog deletes the WAL segments the newest verified checkpoint and every consumer
// watermark make redundant (ADR-0131). Everything about it is fail-closed: a watermark
// that cannot be read, a snapshot in flight, or an error anywhere skips the pass
// entirely, because the cost of skipping is disk and the cost of proceeding is a segment
// recovery still needs.
//
// The deletion runs on the run loop (do): the WAL belongs to the single writer, which
// may be rolling a segment at the same moment (invariant I3). It is bounded work — a few
// unlinks and one directory fsync — and only for segments already proven redundant.
// It returns how many segments went, and a note naming why a pass did nothing when the
// reason is a deliberate hold rather than an error — so an operator who asked for a pass
// gets an answer, not a silent zero.
func (s *Server) compactLog() (int, string, error) {
	// A whole-instance snapshot streams the WAL files off the run loop; deleting
	// underneath one would ship an archive with a hole (ADR-0109). Skipping costs a tick.
	if s.backupsInFlight.Load() > 0 {
		return 0, "skipped: a whole-instance snapshot is streaming the WAL", nil
	}
	limits, err := s.consumerWatermarks()
	if err != nil {
		logging.Warn(logging.WALCompactionWatermarkFailed,
			"a consumer watermark is unavailable; skipping compaction this tick rather than "+
				"deleting a segment a consumer may still need",
			slog.String("error", err.Error()))
		return 0, "", err
	}
	// The applied position is loop-owned, so it is read on the loop — one point read.
	var lastApplied uint64
	s.do(func() { lastApplied, err = s.store.LastAppliedPosition() })
	if err != nil {
		logging.Warn(logging.WALCompactionFailed, "wal compaction failed; will retry next tick",
			slog.String("error", err.Error()))
		return 0, "", err
	}
	if lastApplied == 0 {
		// Nothing durable yet, or the loop is closing and the closure never ran. No
		// checkpoint can qualify against a zero position, so skip the verification
		// entirely rather than read every checkpoint to reach the same answer.
		return 0, "", nil
	}
	// Resolving the cut verifies checkpoints, and verifying one reads every byte of its
	// state files — the same whole-store read that must not happen on the writer. It runs
	// here, with the loop free. Checkpoints are immutable once published and only this
	// goroutine publishes into the root, so nothing it reads can change under it.
	s.offLoop("cut")
	cut, err := s.proc.CompactionCut(s.checkpointRoot, lastApplied, limits)
	if err != nil {
		logging.Warn(logging.WALCompactionFailed, "wal compaction failed; will retry next tick",
			slog.String("error", err.Error()))
		return 0, "", err
	}
	if cut == 0 {
		return 0, "", nil // nothing is provably redundant: the log stays whole
	}
	// The deletion itself does go on the loop: the WAL belongs to the single writer,
	// which may be rolling a segment at the same moment (invariant I3). This really is
	// the bounded work — a few unlinks and one directory fsync, for segments already
	// proven redundant.
	var removed int
	s.do(func() { removed, err = s.proc.CompactLogAt(cut) })
	if err != nil {
		logging.Warn(logging.WALCompactionFailed, "wal compaction failed; will retry next tick",
			slog.String("error", err.Error()))
		return 0, "", err
	}
	if removed > 0 {
		logging.Info(logging.WALCompactionSegmentsDeleted,
			"deleted WAL segments already covered by a checkpoint and every consumer watermark",
			slog.Int("segments", removed))
	}
	return removed, "", nil
}

// consumerWatermarks is the highest position each consumer of the durable log has
// provably read, which compaction may not delete past. It returns an error rather than a
// short list when one cannot be read: a missing watermark must hold the log, never
// silently stop constraining it.
//
// Only the OpenSearch exporter (ADR-0114) actually tails the WAL. History retention
// (ADR-0115) reads the state store rather than the log, so its safe position never binds
// tighter than the exporter's — it *is* the exporter's high-water mark when export is on
// — but it is included when retention is enabled so the gate matches ADR-0131's rule
// literally rather than by an argument that could stop holding.
func (s *Server) consumerWatermarks() ([]uint64, error) {
	var limits []uint64
	if s.exporter != nil {
		limits = append(limits, s.exporter.HighWaterMark())
	}
	if s.retentionMaxAge > 0 {
		pos, err := s.retentionSafePosition()
		if err != nil {
			return nil, err
		}
		limits = append(limits, pos)
	}
	return limits, nil
}

// processLookup resolves a def key to its compiled process for the DMN worker. It
// is called only while driving jobs on the run-loop goroutine, so reading the
// deployment registry here needs no locking.
func (s *Server) processLookup(defKey uint64) *compiler.CompiledProcess {
	if d, ok := s.deployments[defKey]; ok {
		return d.cp
	}
	return nil
}

// WithOffloadedConnectorKinds names the managed Worker Types this server must
// NOT serve itself, so their jobs park for an external worker instead
// (ADR-0168/0164).
//
// This is the operative act of relocating a kind. The type-keyed pull refuses a job
// type an in-process handler is registered for — that refusal is what keeps one job
// from being worked twice — so a kind stays in the engine until its handler is
// turned off here. What is left is exactly what an unconfigured worker already
// does: the job parks on the activatable index until something takes it.
//
// An unknown name is refused at startup rather than ignored. An operator who
// misspells a kind would otherwise believe they had relocated it while it kept
// running in the engine, which is the one outcome this flag exists to prevent.
func WithOffloadedConnectorKinds(kinds []string) Option {
	return func(s *Server) { s.offloadedKinds = kinds }
}

// WithSelfURL tells the server how it reaches its own HTTP API, so the shipped
// system processes can call it.
//
// An Option, so it comes from the process's own command line and from nowhere
// else: a request must not be able to point the engine's own orchestration at
// another server. Empty is a real state — a Server built by a test that never
// runs the fulfilment loop has none — and the models then build a request on an
// empty base, which fails the call rather than sending it somewhere else.
func WithSelfURL(url string) Option {
	return func(s *Server) { s.selfURL = strings.TrimRight(strings.TrimSpace(url), "/") }
}

// WithSupervisedWorkers asks the server to run these workers itself: one child
// process per entry, restarted while the server lives (ADR-0157 step 7).
//
// It is an Option, so it comes from the process's own command line and from
// nowhere else. Nothing a request carries can add, change or name a supervised
// worker's command — the API can restart one that is already configured, and can
// do nothing else to it.
func WithSupervisedWorkers(serverURL string, specs []SuperviseSpec, handles [][]string) Option {
	return func(s *Server) {
		s.superviseURL = serverURL
		s.SuperviseSpecs = specs
		s.superviseHandles = handles
	}
}

// WithWorkerHistory sends every settled job run to a clio worker, so a worker's
// history outlives this process and its retention becomes the operator's own policy
// in their own store (see workerhistory.go).
//
// Like the supervisor's configuration it is an Option, so the worker is named on
// this server's command line and nowhere else. The name is resolved at write time
// rather than at startup: an operator may create the worker after the server is
// running, and the history should start flowing when they do rather than at the next
// restart.
//
// scope is [HistoryScopeAll] or [HistoryScopeFailed]; anything else means all.
func WithWorkerHistory(connector, scope string) Option {
	return func(s *Server) {
		s.history = newHistoryExporter(connector, scope, func() (clio.Client, bool) {
			var (
				c  clio.Client
				ok bool
			)
			// On the loop: clientreg.Registry has no lock, and a worker rebuild
			// swaps its map wholesale. The network write happens outside, in run.
			s.do(func() { c, ok = s.clioRegistry.Client(connector) })
			return c, ok
		})
	}
}

// drive runs the engine and its in-process job handlers until nothing is left to
// do. It is where ADR-0157 step 6 actually lands: the run loop is held only for the
// processor's own steps — claiming jobs and applying their outcomes — while the
// handlers, which is where a worker's outbound call happens, run out here on the
// caller's goroutine.
//
// Before this, driving happened inside s.do, so every outbound call held the single
// writer for its duration. ADR-0155 measured that and ADR-0149 could only bound it
// with a timeout; now a slow host stalls the request that caused it, not the engine.
//
// The caller still waits for quiescence, which is deliberate: every request path and
// every test would otherwise change meaning. What changed is *who* waits — the
// caller's goroutine instead of the one goroutine everything else needs.
//
// The mutex covers the *scheduler* steps — claiming a round and applying its
// outcomes — and deliberately not the handlers in between. It used to cover the
// whole loop, and that is what the audit reported: one worker waiting on a dead
// host held it for its entire timeout, so starting, completing or cancelling any
// *other* instance waited behind a request that had nothing to do with it.
//
// Narrowing it is only safe because a claim now leases
// (ADR-0274). Without an identity on the claim, two callers
// driving at once would be
// handed the same job and work it twice; with one, the activation takes the job off
// the activatable index before Claim returns, so the second caller's claim cannot
// see it. The identity was the work — the mutex was only ever standing in for it.
//
// Serializing the two ends still buys something worth keeping: a claim and a submit
// are short, and running them one at a time keeps the run loop's queue from filling
// with drivers.
//
// Handlers read through a [state.ReadView] taken while the loop is held, so each
// round sees one coherent state rather than whatever the writer has reached since —
// the guarantee they used to get for free by running on the writer itself.
func (s *Server) drive() error { return s.driveThen(nil) }

// driveThen is drive with afterDurable run once, right after the first RunUntilIdle
// has made the caller's command durable and before any worker is handed a job it
// unblocked. It is where a route binds the documents its command carried
// (ADR-0543): bound later, a worker could already
// be asked to read a document its instance does not hold yet.
func (s *Server) driveThen(afterDurable func()) error {
	var pendingBinds []jobBind
	for {
		var (
			jobs []job.Job
			view *state.ReadView
			err  error
		)
		s.driveMu.Lock()
		s.do(func() {
			if err = s.proc.RunUntilIdle(); err != nil {
				return
			}
			// Below the storage reserve the in-process workers lease nothing new: a
			// leased job is new work, and its result would have to be written. What is
			// already leased finishes (ADR-0481).
			if s.storage.Frozen() {
				return
			}
			if jobs, err = s.jobRunner.Claim(); err != nil || len(jobs) == 0 {
				return
			}
			view = s.store.ReadView()
		})
		s.driveMu.Unlock()
		if err != nil {
			return err
		}
		// The caller's command, and the previous round's completions, are durable now:
		// RunUntilIdle above wrote them.
		if afterDurable != nil {
			afterDurable()
			afterDurable = nil
		}
		s.bindJobOutputs(pendingBinds)
		pendingBinds = nil
		if len(jobs) == 0 {
			return nil
		}
		// The slow part, with nobody waiting on it: a handler makes the outbound call
		// a worker exists for, and the caller that dispatched this round is the only
		// one that waits for it.
		// The round's handlers see plaintext for a declared personal value: every
		// connector resolves its expressions over this reader, and ADR-0314 sends the
		// transforms that combine personal values into the worker precisely because the
		// plaintext exists there for the duration of one call. Wrapping happens here,
		// off the run loop, so the vault read is off it too.
		outcomes := s.jobRunner.Work(jobs, s.personalReader(view))
		_ = view.Close()
		if len(outcomes) == 0 {
			return nil // nothing this runner serves; the rest is an external worker's
		}
		// What a handler returns is a worker result landing a job's output, which is
		// ADR-0314's in edge as much as an external worker's HTTP completion is — and it
		// does not pass through that endpoint, so it is sealed here, off the loop, before
		// Submit turns it into a command. A failure to seal fails the job: writing the
		// plaintext instead would put an un-erasable value in the log, which is the one
		// outcome this mechanism exists to prevent.
		for i := range outcomes {
			if outcomes[i].Err != nil || len(outcomes[i].Completion.Outputs) == 0 {
				continue
			}
			if sealErr := s.encipherJobVars(outcomes[i].Job.Key, outcomes[i].Completion.Outputs); sealErr != nil {
				outcomes[i].Err = sealErr
			}
		}
		// A worker's output may name a document it stored (an S3 get-document); it is
		// bound to the job's instance once the completion is durable, which is the next
		// round's RunUntilIdle (ADR-0543).
		for i := range outcomes {
			if outcomes[i].Err != nil {
				continue
			}
			if ids := documentRefsOf(outcomes[i].Completion.Outputs); len(ids) > 0 {
				pendingBinds = append(pendingBinds, jobBind{ids: ids, instance: outcomes[i].Job.ProcessInstanceKey})
			}
		}
		s.driveMu.Lock()
		s.do(func() { s.jobRunner.Submit(outcomes) })
		s.driveMu.Unlock()
	}
}

// loadDeployments rebuilds the in-memory deployment registry and re-registers
// each definition with the processor from the durable store, so a restart
// restores diagrams, names, versions, and the ability to advance recovered
// instances (ADR-0019). It runs before the loop serves traffic, so touching the
// registry and the processor directly here respects the single-writer invariant.
//
// Two stores feed it: process deployments and decision deployments
// (ADR-0319). They share one key space and
// each lists in ascending key order, so merging them replays registration in the
// order it happened live. That ordering is not cosmetic: a definition deployed
// before deploy-time pinning still resolves latest binding against "the newest
// model registered, of either kind", and rebuilding that pointer out of order
// would silently hand it a different model than it had before the restart.
func (s *Server) loadDeployments() error {
	procs, err := s.deploys.LoadAll()
	if err != nil {
		return err
	}
	decisions, err := s.decisionDeploys.LoadAll()
	if err != nil {
		return err
	}
	for i, j := 0, 0; i < len(procs) || j < len(decisions); {
		if j == len(decisions) || (i < len(procs) && procs[i].Key < decisions[j].Key) {
			if err := s.restoreDeployment(procs[i]); err != nil {
				return err
			}
			i++
			continue
		}
		if err := s.restoreDecisionDeployment(decisions[j]); err != nil {
			return err
		}
		j++
	}
	return nil
}

// restoreDeployment brings one process deployment back: recompile, re-resolve its
// job types, re-register its bundled DMN models and its resolved decision
// bindings, and put it in the in-memory registry. Split out of loadDeployments so
// the two record kinds can be replayed in one merged key order.
func (s *Server) restoreDeployment(rec persistedDeployment) error {
	// Recompile exactly the process this record represents (a collaboration's
	// XML holds several), keyed as originally assigned (ADR-0019/0022) — and
	// without the rules that gate a *deploy*
	// (ADR-0177, ADR-0393). This definition
	// passed the gate that existed when it was deployed and its instances have been
	// running under it since; a rule added to the compiler afterwards is a reason to
	// tell the operator, not to refuse to start. The model on disk did not change.
	//
	// That is every such rule, not only stage 5's: refusing a FEEL call this build
	// can only answer with null (ADR-0388) is raised while the process is still
	// being built, and it took a server into a crash loop before the reload carried
	// its own gate too.
	cp, problems, err := compiler.ReloadNamed(rec.Key, rec.Version, bytes.NewReader([]byte(rec.XML)), rec.ProcessID)
	if err != nil {
		// A stored model that no longer compiles *at all* is still a hard,
		// actionable error rather than a silently dropped definition (ADR-0019):
		// there is no definition to bring back, so its instances could not advance
		// either way. Name the record, since acting on it means editing that file.
		return fmt.Errorf("api: reload deployment %d (%s v%d) from %s: %w", rec.Key, rec.ProcessID, rec.Version, s.deploys.fileFor(rec.Key), err)
	}
	if len(problems) > 0 {
		// Not silent: the model is drifting from what the compiler now asks for,
		// and the next deploy of it will be refused. Named per deployment so the
		// operator can go straight to the model that needs fixing.
		logging.Warn(logging.DeploymentReloadedWithProblems,
			"a deployed definition would no longer be accepted at deploy; it was restored and keeps running exactly as it did — fix the model and deploy it again",
			slog.Uint64("deploymentKey", rec.Key),
			slog.String("processId", rec.ProcessID),
			slog.Int64("version", int64(rec.Version)),
			slog.String("artifact", "bpmn"),
			slog.String("problems", compiler.SummarizeProblems(problems)))
	}
	cp.Version = rec.Version
	// Restore the decision bindings this definition was deployed with
	// (ADR-0319), before the processor sees
	// it. A record with no policy marker predates deploy-time pinning, so it is
	// deliberately left unpinned and keeps resolving latest at task activation.
	switch rec.BindingPolicy {
	case bindingPinned:
		cp.PinDecisions(rec.decisionPins())
	case bindingRuntime:
		cp.ResolveLatestAtRuntime(rec.versionPins())
	}
	// Re-resolve the job types the same way the original deploy did. The registry
	// is durable and never recycles an index, so this lands on exactly the indices
	// the jobs already in state were written under (ADR-0007/0157).
	if err := cp.ResolveJobTypes(s.jobTypes.Intern); err != nil {
		return fmt.Errorf("api: resolve job types for deployment %d (%s v%d): %w", rec.Key, rec.ProcessID, rec.Version, err)
	}
	s.proc.Deploy(cp)
	// Re-register the process's DMN models so its business rule tasks evaluate
	// after a restart, exactly as they did when first deployed (ADR-0014). The
	// models are snapshotted in the deployment record (a legacy record carries a
	// single model), so no temis reference has to be re-resolved here.
	for _, dmnXML := range rec.dmnModels() {
		// The same split as the BPMN model above
		// (ADR-0177), for the same reason: refusing a
		// snapshotted DMN model here undeploys nothing, it only keeps the server from
		// starting. A decision that stopped compiling since the deploy fails when it
		// is evaluated — a job error on a worker, which the engine has an answer for
		// — while every other decision in the model keeps answering.
		dmnProblems, err := s.dmnRegistry.Reload(rec.Key, []byte(dmnXML))
		if err != nil {
			return fmt.Errorf("api: reload dmn model for def %d (%s) from %s: %w", rec.Key, rec.ProcessID, s.deploys.fileFor(rec.Key), err)
		}
		if dmnProblems != "" {
			logging.Warn(logging.DeploymentReloadedWithProblems,
				"a DMN model bundled with a deployed definition no longer compiles cleanly; the definition keeps running and the decisions that still compile keep answering — fix the model and deploy it again",
				slog.Uint64("deploymentKey", rec.Key),
				slog.String("processId", rec.ProcessID),
				slog.Int64("version", int64(rec.Version)),
				slog.String("artifact", "dmn"),
				slog.String("problems", dmnProblems))
		}
	}
	// Restore the deactivation flag (ADR-0119) before the loop serves traffic and
	// before timers tick, so a start timer restored from the log finds the definition
	// inactive and skips instantiation. loadDeployments does not re-arm timers (they
	// come back from the WAL), so this is the only place recovery re-applies the gate.
	if rec.Inactive {
		s.proc.SetProcessActive(rec.Key, false)
	}
	// Which application this definition is filed under, for its constants bound to one
	// (ADR-0453).
	s.proc.SetDefinitionApplication(rec.Key, rec.ProjectID)
	s.deployments[rec.Key] = &deployment{
		Key:        rec.Key,
		ProcessID:  rec.ProcessID,
		Name:       rec.Name,
		Version:    rec.Version,
		DeployedAt: rec.DeployedAt,
		ProjectID:  rec.ProjectID,
		DeployedBy: rec.DeployedBy,
		xml:        []byte(rec.XML),
		cp:         cp,
		inactive:   rec.Inactive,

		diagramUpdatedAt: rec.DiagramUpdatedAt,
		diagramUpdatedBy: rec.DiagramUpdatedBy,
	}
	s.order = append(s.order, rec.Key)
	if rec.Version > s.versions[rec.ProcessID] {
		s.versions[rec.ProcessID] = rec.Version
	}
	if rec.Key >= s.nextKey {
		s.nextKey = rec.Key + 1
	}
	return nil
}

// restoreDecisionDeployment brings one decision deployment back: recompile its
// persisted DMN source into the registry under the key it was deployed with, and
// resume its per-decision version counters
// (ADR-0319). Nothing compiled was ever
// persisted, so the registry is rebuilt from source here — off the processor, and
// before the loop serves traffic.
func (s *Server) restoreDecisionDeployment(rec persistedDecision) error {
	// The same ADR-0177 split the bundled models above get, for the same reason:
	// refusing a decision that has stopped compiling cleanly undeploys nothing, it
	// only keeps the server from starting. A decision whose logic no longer compiles
	// fails when it is evaluated — a job error on a worker, which the engine has an
	// answer for — while every other decision in the model keeps answering.
	problems, err := s.dmnRegistry.ReloadDecision(rec.Key, []byte(rec.XML))
	if err != nil {
		return fmt.Errorf("api: reload decision deployment %d from %s: %w", rec.Key, s.decisionDeploys.fileFor(rec.Key), err)
	}
	if problems != "" {
		logging.Warn(logging.DeploymentReloadedWithProblems,
			"a deployed decision no longer compiles cleanly; it was restored and the decisions that still compile keep answering — fix the model and publish it again",
			slog.Uint64("deploymentKey", rec.Key),
			slog.String("modelRef", rec.ModelRef),
			slog.String("artifact", "dmn"),
			slog.String("problems", problems))
	}
	for _, d := range rec.Decisions {
		if d.Version > s.decisionVersions[d.ID] {
			s.decisionVersions[d.ID] = d.Version
		}
	}
	s.indexDecisionVersions(rec)
	if rec.Key >= s.nextKey {
		s.nextKey = rec.Key + 1
	}
	return nil
}

// timerScheduler fires due timers on the run-loop goroutine at a fixed cadence,
// so intermediate timer events wake up without any external command. The tick is
// coarse (whole seconds) — timers are "fire at or after due", not real-time.
func (s *Server) timerScheduler(every time.Duration) {
	defer s.wg.Done()
	ticks := s.timerTicks
	if ticks == nil {
		t := time.NewTicker(every)
		defer t.Stop()
		ticks = t.C
	}
	for {
		select {
		case <-s.quit:
			return
		case <-ticks:
			// Fire due timers on the loop, then drive any jobs they unblocked (e.g. a
			// timer leading into a business rule task) OFF it: this tick runs every
			// second, and before ADR-0157 step 6 it was the path that could hold the
			// single writer for a worker call nobody had asked for.
			// Below the storage reserve, or once the engine has halted, a due timer
			// stays due: firing it is new work, and it fires on the first tick after
			// writes resume (ADR-0481).
			if s.writesPaused() {
				continue
			}
			ticked := false
			s.do(func() { ticked = s.proc.TickTimers() == nil })
			if ticked {
				_ = s.drive()
			}
		}
	}
}

// collabReaper periodically evicts detached collaboration-session participants
// (AI agents that joined over MCP and stopped polling) that have gone silent past
// the TTL, releasing their locks so a crashed or forgotten agent never holds an
// element forever (ADR-0140). Browser SSE participants are reaped on disconnect
// instead and are exempt. It runs off the run loop — the collab registry is its
// own mutex-guarded, engine-independent state — so it never touches the processor.
func (s *Server) collabReaper(every time.Duration) {
	defer s.wg.Done()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-s.quit:
			return
		case <-t.C:
			if n := s.collab.Reap(); n > 0 {
				logging.Info(logging.CollabParticipantsReaped,
					"reaped idle collaboration participants past their TTL (ADR-0140)",
					slog.Int("participants", n), slog.Duration("ttl", collab.ParticipantTTL))
			}
		}
	}
}

// Playground session bounds. A session holds a compiled model, two open stores
// and a goroutine, so both numbers are resource limits rather than tuning knobs:
// long enough that a person can think between two steps, few enough that a
// server cannot be talked into holding a fleet of engines.
const (
	playgroundSessionTTL   = 30 * time.Minute
	playgroundMaxSessions  = 8
	playgroundReapInterval = time.Minute
)

// playgroundReaper closes Playground sessions nobody has touched for the TTL.
func (s *Server) playgroundReaper(every time.Duration) {
	defer s.wg.Done()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-s.quit:
			s.playgroundSessions.CloseAll()
			return
		case <-t.C:
			if n := s.playgroundSessions.Reap(time.Now()); n > 0 {
				logging.Info(logging.PlaygroundSessionsReaped,
					"closed Playground sessions nobody came back to",
					slog.Int("sessions", n), slog.Duration("ttl", s.playgroundTTL))
			}
		}
	}
}

// playgroundModel resolves the model a Playground session is asked to run, and
// decides whether this request may read it. It is the one place the Playground
// touches design-time state, so both the lookup and the authorization live here
// rather than in the service (ADR-0215).
//
// A draft is read under the same per-artifact rule its own XML route uses
// (ADR-0071): running somebody's draft in a sandbox is reading it.
func (s *Server) playgroundModel(r *http.Request, kind, ref string) ([]byte, int, string) {
	switch kind {
	case "draft":
		var (
			rec     draft
			ok      bool
			readErr error
		)
		s.do(func() { rec, ok, readErr = s.drafts.Get(ref) })
		switch {
		case readErr != nil:
			return nil, http.StatusInternalServerError, "read draft: " + readErr.Error()
		case !ok:
			return nil, http.StatusNotFound, "no draft with that process id"
		}
		if code, msg := s.authorizeArtifact(r, rec.ProjectID, rec.OwnerID, ScopeRoleViewer); code != 0 {
			return nil, code, msg
		}
		return []byte(rec.XML), 0, ""
	case "process":
		key, err := strconv.ParseUint(ref, 10, 64)
		if err != nil {
			return nil, http.StatusBadRequest, "invalid definition key"
		}
		var raw []byte
		s.do(func() {
			if d, ok := s.deployments[key]; ok {
				raw = d.xml
			}
		})
		if raw == nil {
			return nil, http.StatusNotFound, "no deployment with that key"
		}
		// A deployed definition's XML is readable by any principal, exactly as
		// GET /api/v1/processes/{key}/xml serves it; running it in a sandbox reads
		// no more than that. The draft case above is the one with an owner to check.
		return raw, 0, ""
	default:
		return nil, http.StatusBadRequest, "unknown model source"
	}
}

// playgroundDecisionPins resolves the fixed decision versions a Playground model names,
// exactly as a deploy resolves them (ADR-0423), so a model the deploy would refuse for
// an undeployed version is refused by the sandbox too. The version index belongs to the
// loop, so the lookup runs there.
func (s *Server) playgroundDecisionPins(cp *compiler.CompiledProcess) (map[compiler.DecisionVersionRef]uint64, error) {
	var (
		pins map[compiler.DecisionVersionRef]uint64
		err  error
	)
	s.do(func() { pins, err = s.resolveVersionPins(cp) })
	return pins, err
}

// loop runs the single-writer goroutine that owns the processor. Every processor
// and registry access funnels through it, so the single-writer invariant holds
// even though HTTP handlers are concurrent; see [runloop] for the boundary
// itself.
func (s *Server) loop() {
	defer s.wg.Done()
	s.runLoop.Run()
}

// do runs fn on the run-loop goroutine and blocks until it completes. If the
// server is closing, fn does not run and do returns immediately; callers must
// treat their result variables' zero values as "not produced".
//
// It is a shorthand for the server's own handlers; a per-area service holds the
// [runloop.Loop] itself (ADR-0147).
func (s *Server) do(fn func()) { s.runLoop.Do(fn) }

// Close stops the run-loop goroutine. It does not close the processor, log, or
// store — the caller owns those.
func (s *Server) Close() {
	close(s.quit)
	s.wg.Wait()
	// The knowledge store is the server's own, unlike the engine's, so Close closes
	// it: after the loop has stopped, so a build waiting on the loop has given up.
	s.closeKnowledge()
	// After the workers have stopped, nothing is borrowing from the pool any more, so
	// the sockets it is holding can go.
	if s.ldapPool != nil {
		_ = s.ldapPool.Close()
	}
}

// Handler returns the HTTP handler: the JSON API under /api/v1, the probes, the
// MCP transport when one was supplied (WithMCP), the public share links, and the
// embedded web UI at the root — every one of them behind the access boundary.
//
// With --docs (the default) it also serves the OpenAPI document at
// /api/v1/openapi.json and the Scalar API explorer at /api/docs.
func (s *Server) Handler() http.Handler {
	mux, policy := s.mountRoutes()
	return withSecurityHeaders(s.withHSTS(s.withCrossOriginProtection(s.withAuth(policy, s.withStorageAdmission(mux)))))
}

// mountRoutes registers every route this server serves and, in the same pass,
// declares the access class of each one (see access.go).
//
// The two are built together on purpose. mount is the only way a route reaches
// the mux, and it cannot be called without stating a class, so "public because
// nobody said otherwise" is not a state this function can produce. A route
// mounted straight onto mux, bypassing it, is not thereby public either — it is
// undeclared, and classify gates what it does not know.
func (s *Server) mountRoutes() (*http.ServeMux, *accessPolicy) {
	mux := http.NewServeMux()
	policy := newAccessPolicy(mux)
	// Two declarations per route, both required by the signature: who may reach it
	// without a principal (access.go) and which role a principal needs
	// (routeroles.go). Neither has a default here, so a route cannot be mounted
	// without both being decided at the mount site.
	mount := func(class accessClass, role, pattern string, h http.Handler) {
		mux.Handle(pattern, h)
		policy.declare(pattern, class, role)
	}
	mountFunc := func(class accessClass, role, pattern string, h http.HandlerFunc) {
		mount(class, role, pattern, h)
	}

	// The Prometheus exposition sits beside the probes — same process, same port
	// (ADR-0142) — but not beside them in reach. It was the last route whose
	// protection depended on a proxy rule rather than on this server, and a scraper
	// is a machine, so it presents a credential like every other machine does: an
	// API token scoped "metrics", which reaches this one route and nothing else
	// (ADR-0198).
	if s.metricsEnabled {
		mountFunc(accessAuthenticated, roleAny, "GET /metrics", s.handleMetrics)
	}
	// Liveness: is this process alive. Unconditional on purpose — the only remedy a
	// liveness probe has is a restart, so it must not fail for anything a restart would
	// not fix (a long recovery above all). Readiness is the separate question, and it is
	// answered separately, at /readyz (ADR-0142). Both are public because a probe that
	// needs a credential does not work in the incident it exists for.
	mountFunc(accessPublic, roleAny, "GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mountFunc(accessPublic, roleAny, "GET /readyz", s.handleReadyz)
	// The knowledge engine, only when it is on (AKE10): without it the prefix is not
	// mounted, and answers like any path that never existed.
	if s.knowledge != nil {
		mountFunc(accessAuthenticated, roleAny, knowledgePrefix, s.handleKnowledge)
	}

	// What this server is, as an OAuth protected resource (RFC 9728, ADR-0200).
	// Public because it is the document a caller reads *after* being refused, to find
	// out what refused it — behind the credential it exists to help you obtain, it
	// could never be read by anyone who needed it. It names no secret: the origin, a
	// product name, and that a bearer goes in a header.
	mountFunc(accessPublic, roleAny, "GET "+protectedResourceMetadataPath, s.handleProtectedResourceMetadata)
	// A person's tasks as a resource of their own, for a client that works them and
	// nothing else (ADR-0510 §3).
	mountFunc(accessPublic, roleAny, "GET "+protectedResourceMetadataPath+oauthTasksResource, s.handleProtectedResourceMetadata)
	// A person's shop and tasks as a resource of their own, for a system that shows
	// the shop to its people and publishes catalogues it maintains
	// (ADR-0565).
	mountFunc(accessPublic, roleAny, "GET "+protectedResourceMetadataPath+oauthShopResource, s.handleProtectedResourceMetadata)
	// A connected system's own reading of this server, for the system grant an
	// administrator approves (ADR-0512 §2).
	mountFunc(accessPublic, roleAny, "GET "+protectedResourceMetadataPath+oauthSystemResource, s.handleProtectedResourceMetadata)
	// The authorization server (ADR-0200). Its metadata is public for the same
	// reason: a client reads it before it holds anything. /oauth/authorize is public
	// because an unauthenticated *browser* has to be able to land there — a 401 is
	// not an answer a person can act on — and the page it serves shows nothing until
	// it asks, while /oauth/token authenticates the client from its own body.
	// /oauth/revoke does too (RFC 7009): the client gives back a grant it holds, so a
	// session would be the wrong question here as well (ADR-0510).
	mountFunc(accessPublic, roleAny, "GET "+oauthMetadataPath, s.handleAuthorizationServerMetadata)
	mountFunc(accessPublic, roleAny, "GET "+oauthAuthorizePath, s.handleAuthorize)
	mountFunc(accessPublic, roleAny, "POST "+oauthTokenPath, s.handleToken)
	mountFunc(accessPublic, roleAny, "POST "+oauthRevokePath, s.handleRevoke)
	if s.dynamicRegistration {
		// RFC 7591 self-registration, when an operator opened it. Public because a
		// client that has nothing yet is the entire caller — and mounted only when it
		// is on, so a server that did not open it answers 404 rather than refusing
		// something it appears to offer (ADR-0200, oauthregister.go).
		mountFunc(accessPublic, roleAny, "POST "+oauthRegisterPath, s.handleRegisterDynamicClient)
	}
	if s.mcpHandler != nil {
		// The path-suffixed form, for the transport as a resource of its own. Served
		// only when that transport is, so the document never describes something this
		// binary does not answer on.
		mountFunc(accessPublic, roleAny, "GET "+protectedResourceMetadataPath+"/mcp", s.handleProtectedResourceMetadata)
	}
	if s.oidc != nil {
		// The federated login, when an operator configured a provider
		// (ADR-0210). Both halves are public because both are
		// a browser that is not signed in yet — that is the entire point of them — and
		// mounted only when there is somewhere to send it, so a server without a
		// provider answers 404 rather than redirecting nowhere.
		//
		// The callback is safe without a principal for the reasons oidclogin.go gives:
		// it is refused unless the state matches this browser, the state was one this
		// server minted and has not spent, and the token the code buys survives every
		// check in oidctoken.go.
		mountFunc(accessPublic, roleAny, "GET "+oidcStartPath, s.handleOIDCStart)
		mountFunc(accessPublic, roleAny, "GET "+oidcCallbackPath, s.handleOIDCCallback)
	}
	// Linking a Microsoft account (ADR-0475 §4). Not
	// public, unlike a login: only a person already signed in links an account, and
	// the callback must reach the session that started it. Mounted whether or not
	// linking is set up, because an administrator can set it up while the server
	// runs; until then both answer 404.
	mountFunc(accessAuthenticated, RoleUser, "GET "+linkMicrosoftStartPath, s.handleLinkMicrosoftStart)
	mountFunc(accessAuthenticated, RoleUser, "GET "+linkMicrosoftCallbackPath, s.handleLinkMicrosoftCallback)

	// Every /api/v1 route is registered from the single-source-of-truth route
	// table, the same list openapiDoc describes, so the served surface and its
	// OpenAPI spec cannot drift (ADR-0043). Each one is gated unless
	// publicAPIRoutes names it.
	for _, r := range s.apiRoutes() {
		route := r.method + " " + r.pattern
		class := apiRouteAccess(route)
		if s.traceRoutes {
			// The span is named for the *pattern*, which is fixed by this table, so the
			// set of span names is bounded by the code rather than by traffic (ADR-0142).
			mount(class, r.op.role, route, tracing.Handler(route, s.guardMCPShop(route, r.handler)))
			continue
		}
		mountFunc(class, r.op.role, route, s.guardMCPShop(route, r.handler))
	}

	// The MCP transport, when the binary supplied one (ADR-0016). It is mounted
	// here, inside this handler, rather than beside it: an adapter that drives the
	// whole API is exactly the surface that must not sit outside the boundary, and
	// wiring is not a place where that decision should be makeable
	// (ADR-0196).
	if s.mcpHandler != nil {
		transport := s.mcpTransport()
		mount(accessAuthenticated, roleAny, "/mcp", transport)
		mount(accessAuthenticated, roleAny, "/mcp/", transport)
	}

	// Anything under /api/v1 that no route above claimed. Without this the UI's "/"
	// catch-all would serve an unrouted API path — and, being public, would classify
	// it public on the way in, which is the shape of the bug this whole boundary is
	// about. Registering it keeps such a path gated, and answers it in the API's own
	// error envelope rather than with the file server's 404.
	mountFunc(accessAuthenticated, roleAny, "/api/v1/", func(w http.ResponseWriter, r *http.Request) {
		httpapi.Error(w, http.StatusNotFound, "no such endpoint: "+r.Method+" "+r.URL.Path)
	})

	// The OpenAPI document and the Scalar API explorer are gated behind --docs:
	// the explorer's "Try it out" exercises the same mutating surface as the API,
	// so an operator opts in explicitly (ADR-0043). The vendored Scalar asset is
	// served by the file server below at /vendor/scalar/.
	//
	// They are also behind the login. Nothing on the login screen reads either, and
	// the explorer is a developer surface that drives the whole API — the same
	// argument --docs already makes, one step further, now that requiring a login is
	// the default rather than the exception (ADR-0195). Gating
	// them together matters: an explorer whose document is refused is a page that
	// renders and then cannot load what it is for.
	if s.docsEnabled {
		mountFunc(accessAuthenticated, roleAny, "GET /api/v1/openapi.json", s.handleOpenAPI)
		mountFunc(accessAuthenticated, roleAny, "GET /api/docs", s.handleDocs)
		mountFunc(accessAuthenticated, roleAny, "GET /api/docs/", s.handleDocs)
	}

	// Public, unauthenticated share links (ADR-0029/0143). These expose exactly one
	// thing each: the start form, or the documentation version, that one token
	// names. The token in the URL is the whole authorization, and the handlers rate
	// limit them.
	mountFunc(accessPublic, roleAny, "GET "+processdoc.PublicPath+"{token}", s.processDocs.HandlePublic)
	mountFunc(accessPublic, roleAny, "GET "+decisiondoc.PublicPath+"{token}", s.decisionDocs.HandlePublic)
	mountFunc(accessPublic, roleAny, "GET /public/forms/{token}", s.handlePublicFormPage)
	mountFunc(accessPublic, roleAny, "GET /public/forms/{token}/schema", s.handlePublicFormSchema)
	mountFunc(accessPublic, roleAny, "POST /public/forms/{token}/start", s.handlePublicFormStart)
	// CORS preflight for the two JSON endpoints above, so an allow-listed external
	// site can embed the start form as a custom widget (ADR-0186). A cross-origin
	// GET /schema is a "simple" request needing no preflight (its handler sets the
	// header); a POST /start of application/json is preflighted, so it needs this.
	// A preflight carries no credentials by definition, so it is public with them.
	mountFunc(accessPublic, roleAny, "OPTIONS /public/forms/{token}/schema", s.handlePublicFormPreflight)
	mountFunc(accessPublic, roleAny, "OPTIONS /public/forms/{token}/start", s.handlePublicFormPreflight)
	// The options of a field of the link's form whose decision is bound to what the
	// visitor chose in another field (ADR-0511): only
	// that form's fields, only the values of the fields they bind.
	mountFunc(accessPublic, roleAny, "POST /public/forms/{token}/fields/{field}/options", s.handlePublicFieldOptions)
	mountFunc(accessPublic, roleAny, "OPTIONS /public/forms/{token}/fields/{field}/options", s.handlePublicFormPreflight)
	// A public wizard's later screens (ADR-0449). The pass in the Authorization header
	// is the whole authorization, and it opens the public sittings of one instance.
	mountFunc(accessPublic, roleAny, "GET /public/wizard/step", s.handlePublicWizardStep)
	mountFunc(accessPublic, roleAny, "POST /public/wizard/steps/{taskKey}/complete", s.handlePublicWizardComplete)
	mountFunc(accessPublic, roleAny, "OPTIONS /public/wizard/step", s.handlePublicFormPreflight)
	mountFunc(accessPublic, roleAny, "OPTIONS /public/wizard/steps/{taskKey}/complete", s.handlePublicFormPreflight)
	mountFunc(accessPublic, roleAny, "POST /public/wizard/steps/{taskKey}/fields/{field}/options", s.handlePublicWizardFieldOptions)
	mountFunc(accessPublic, roleAny, "OPTIONS /public/wizard/steps/{taskKey}/fields/{field}/options", s.handlePublicFormPreflight)
	// A user task answered through the link a mail carries
	// (ADR-0523). The page is static; the signed token in an
	// Authorization header is the whole authorization, and it opens one open task.
	mountFunc(accessPublic, roleAny, "GET "+answerPagePath, s.handlePublicAnswerPage)
	mountFunc(accessPublic, roleAny, "GET "+answerPagePath+"/task", s.handlePublicAnswerTask)
	mountFunc(accessPublic, roleAny, "POST "+answerPagePath+"/task/{taskKey}/complete", s.handlePublicAnswerComplete)
	// A password set by its owner through a one-time link, and the request for one
	// (ADR-0526). The page is
	// static; the signed token in an Authorization header is the whole authorization,
	// and it opens one account until its password changes. "Forgot" answers alike for
	// every input.
	mountFunc(accessPublic, roleAny, "GET "+passwordPagePath, s.handlePasswordPage)
	mountFunc(accessPublic, roleAny, "GET "+passwordPagePath+"/link", s.handlePasswordLinkState)
	mountFunc(accessPublic, roleAny, "POST "+passwordPagePath+"/link", s.handlePasswordLinkSet)
	mountFunc(accessPublic, roleAny, "POST "+passwordPagePath+"/forgot", s.handlePasswordForgot)

	// The shop was called the portal and lived at /portal.html. The address was
	// bookmarked, pasted into mails and printed on intranet pages, none of which a
	// rename reaches, so the old one keeps leading to the new one rather than to a
	// 404 that reads as the service having been switched off. The query is kept:
	// it is where a returning sign-in says how it went.
	//
	// Unless the shop *was* switched off (--catalogue=false), and then both addresses
	// say so: the page is a static file the catch-all below would otherwise serve, and
	// it would render and then fail every call it makes
	// (ADR-0434).
	if s.catalogueOff {
		mountFunc(accessPublic, roleAny, "GET /shop.html", s.handleSwitchedOffPage)
		mountFunc(accessPublic, roleAny, "GET /portal.html", s.handleSwitchedOffPage)
	} else {
		mountFunc(accessPublic, roleAny, "GET /portal.html", func(w http.ResponseWriter, r *http.Request) {
			to := "/shop.html"
			if r.URL.RawQuery != "" {
				to += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, to, http.StatusMovedPermanently)
		})
	}

	// The embedded UI is the catch-all; the more specific patterns above win under
	// net/http's precedence rules. Static assets, and the login screen has to load.
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		// webFS is compiled in, so this only fails on a broken build.
		panic("api: embedded web assets missing: " + err.Error())
	}
	mount(accessPublic, roleAny, "/", revalidated(sub, http.FileServerFS(sub)))

	return mux, policy
}

// readStats reads the live runtime counts from a consistent view.
//
// The instance and token counts come from the maintained per-definition counters
// (ADR-0080), not from walking the runtime families. Both readings are the same number
// — [TestStatsReadFromCountersAgreeWithTheScan] holds them against the authoritative
// scan across starts, completions and cancels — and they cost very differently: the
// counters are bounded by how many definitions and elements are *deployed*, which is
// design-time size, while the scan is O(active instances + tokens). On a server holding
// 50.000 instances and 200.000 tokens the scan walks a quarter of a million keys:
// measured at 49ms against 1.2ms for the counters, and — the part that matters more
// than the ratio — the scan tenfolds with the population while the counters barely move
// (BenchmarkStatsAtProductionSize).
//
// That difference is not a nicety. Eight call sites reach this, and seven of them are
// write paths that report the counts back in their response — starting an instance,
// **publishing a message**, cancelling or terminating a batch, a CSV upload — so on a
// message-driven model the engine paid that scan once per message. The eighth is
// GET /api/v1/stats, which the Console's incident badge polls every five seconds for a
// single field. ADR-0266 moved the scan off the run loop; this stops paying for it.
//
// The incident count stays a scan, deliberately. An incident leaves state two ways —
// resolved by an operator *and* dropped with the element instance it sits on (an
// instance cancel or an interrupting boundary event, which announce no resolution) — so
// a maintained number would drift where a scan cannot. It is affordable because the
// family holds one key per stuck token, which is the population an operator is expected
// to keep near zero; if that ever stops being true, the honest fix is fewer incidents.
func readStats(rv *state.ReadView) (statsResp, error) {
	pi, err := rv.TotalActiveInstances()
	if err != nil {
		return statsResp{}, err
	}
	ei, err := rv.TotalLiveTokens()
	if err != nil {
		return statsResp{}, err
	}
	inc, err := rv.IncidentCount()
	if err != nil {
		return statsResp{}, err
	}
	return statsResp{ActiveProcessInstances: int(pi), ActiveElementInstances: int(ei), UnresolvedIncidents: inc}, nil
}

// statsOffLoop reads the runtime counts with the run loop free.
//
// Seven of the eight callers are write paths that report the counts back in their
// response — starting an instance, publishing a message, cancelling or terminating a
// batch, a CSV upload. Each took a run-loop turn of its own purely for that read-back,
// so under a load generator the engine paid a quarter-million-key scan *per write*, on
// the single writer. That, rather than the parked instances themselves, is what kept the
// loop busy enough to put the whole API out of reach.
//
// The turn this still takes is the bounded one [Server.readOffLoop] describes: take
// the view, copy the deployment metadata. The counting happens with the loop free — and
// since [readStats] reads the maintained counters rather than scanning, it is now cheap
// there too rather than merely out of the way.
func (s *Server) statsOffLoop() (statsResp, error) {
	var stats statsResp
	err := s.readOffLoop(func(rv *state.ReadView, _ defIndex) error {
		var err error
		stats, err = readStats(rv)
		return err
	})
	return stats, err
}

// webETags maps each embedded UI file to a strong ETag over its bytes, built once at
// startup. The files are compiled in, so the map is fixed for the life of the process
// and needs no locking.
func webETags(root fs.FS) map[string]string {
	tags := map[string]string{}
	_ = fs.WalkDir(root, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // a file that cannot be read simply gets no tag
		}
		b, err := fs.ReadFile(root, p)
		if err != nil {
			return nil
		}
		sum := sha256.Sum256(b)
		tags["/"+p] = `"` + hex.EncodeToString(sum[:16]) + `"`
		return nil
	})
	return tags
}

// revalidated wraps the embedded-UI file server so every asset carries a validator.
//
// Without one the browser is left to guess how long a file stays fresh, and it guesses
// per file: an upgraded server could hand a returning browser a *mixed* UI — one module
// from the new build, another still from the old — and the app died on an import of
// something the stale half did not export yet. An embedded file has a zero modtime, so
// http.ServeContent omits Last-Modified and the responses had no validator at all.
//
// Each file gets a strong ETag over its own bytes and `Cache-Control: no-cache`, which
// means "reuse it, but ask first" rather than "do not store it": the browser keeps the
// copy and revalidates, and an unchanged file costs a 304 with no body. Because the
// header is set before the file server runs, http.ServeContent does the If-None-Match
// comparison itself. A path with no tag (nothing matches it in the FS) is passed through
// untouched — the file server will answer 404 for it.
func revalidated(root fs.FS, next http.Handler) http.Handler {
	tags := webETags(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		// The SPA shell is served for a bare directory path, so a request for "/" (or
		// any directory) is answered with the index inside it.
		if strings.HasSuffix(p, "/") {
			p += "index.html"
		}
		if tag, ok := tags[p]; ok {
			w.Header().Set("ETag", tag)
			w.Header().Set("Cache-Control", "no-cache")
			if ct := ownStaticType(p); ct != "" {
				w.Header().Set("Content-Type", ct)
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ownStaticType is the content type of an embedded script or stylesheet, said by this
// server rather than looked up.
//
// The file server would ask package mime, and mime asks the host: on Windows the
// registry, where any installed program may have written what ".js" is. Machines
// answer "application/javascript" and machines answer "text/plain". Every answer
// carries nosniff (withSecurityHeaders), so a browser loads a script or a stylesheet
// only when it is declared as one — which made the host's opinion decide whether the
// Console starts. These files are compiled into the binary; what they are is not a
// question for the machine it runs on. The file server keeps a type that is already
// set. Other extensions are left to it: nothing a browser refuses hangs on them.
func ownStaticType(p string) string {
	switch path.Ext(p) {
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	}
	return ""
}
