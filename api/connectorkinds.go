package api

import (
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/connector/clio"
	"github.com/pblumer/atlas/connector/discord"
	"github.com/pblumer/atlas/connector/googlesheets"
	"github.com/pblumer/atlas/connector/jira"
	"github.com/pblumer/atlas/connector/mail"
	"github.com/pblumer/atlas/connector/remedy"
	"github.com/pblumer/atlas/connector/s3"
	"github.com/pblumer/atlas/connector/sharepoint"
	"github.com/pblumer/atlas/connector/sharepointserver"
	"github.com/pblumer/atlas/connector/temis"
	"github.com/pblumer/atlas/job"
	"github.com/pblumer/atlas/state"
)

// managedConnectorKind describes one operator-managed Worker Type end to end: how
// a create request for it is validated, how its runtime registry is created and its
// job worker(s) registered at startup, and how that registry is rebuilt from the
// worker store on every change. The ordered slice below is the *single* list every
// worker path consults — the create whitelist, the create validation, the startup
// wiring, and the registry rebuild all derive from it — so adding a kind is one entry
// here instead of edits scattered across the create handler, the server constructor,
// and rebuildConnectorRegistries.
//
// (The reserved compiler.*JobTypeIndex values are stable identifiers baked into
// compiled processes; each entry references its own and none of them move.)
type managedConnectorKind struct {
	// name is the connector.Kind value (e.g. "mail"); see the connectorKind* constants.
	name string
	// validateCreate checks and normalizes a decoded create request for this kind. It
	// may mutate p (default a mail provider, clear the mail-only Provider/Sender fields
	// for kinds that don't use them) and returns a human-readable message when the
	// request is invalid; the empty string means the request is valid.
	validateCreate func(p *createConnectorParams) string
	// newRegistry creates this kind's empty client registry and assigns it to its
	// Server field, before rebuild populates it. Runs once at startup.
	newRegistry func(s *Server)
	// registerHandlers subscribes this kind's in-process job worker(s) under their
	// reserved job type(s), resolving each job's worker from the compiled process
	// (processLookup) and its client from the registry. Runs once at startup, after
	// newRegistry. The worker runs off the run loop and after fsync (I2/I3).
	registerHandlers func(s *Server, store *state.Store)
	// rebuild rebuilds this kind's live client registry from the current worker
	// store and swaps it atomically. It reads the store, so it runs on the run-loop
	// goroutine (the store's owner), like the build*Clients helpers it wraps.
	rebuild func(s *Server) error
	// problem reports why a *configured* worker of this kind is not in the live
	// registry — disabled, missing an endpoint or credential, of another kind — and
	// false when it is usable or unknown. It is what lets the worker list say a
	// record is stored but not working, instead of leaving that to be discovered by a
	// token parking on it (ADR-0158).
	problem func(s *Server, name string) (string, bool)
	// jobTypes are the reserved compiler job-type indices whose tasks resolve a
	// worker of this kind. They are what turns a model's worker reference back
	// into "a worker of kind X is required here", so a deploy can check the name
	// against the store instead of leaving the mismatch to the first token (ADR-0158).
	jobTypes []int32
	// workerOnly marks a kind the engine never runs itself: it builds no client and
	// subscribes no in-process handler, so the tenant credential never enters the
	// engine (ADR-0172). The store entry exists only so an operator can configure it in
	// the Console and the supervised worker is provisioned from it (superviseEnv). Its
	// newRegistry/rebuild/registerHandlers are therefore nil and skipped at setup.
	workerOnly bool
}

// createConnectorParams is the decoded body of a create-connector request. The
// per-kind validators normalize it in place (see managedConnectorKind.validateCreate)
// before handleCreateConnector persists it as a worker record.
type createConnectorParams struct {
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Endpoint       string `json:"endpoint"`
	CredentialsRef string `json:"credentialsRef"`
	Provider       string `json:"provider"`
	Sender         string `json:"sender"`
	// MailboxEndpoint is an SMTP mail Worker's IMAP endpoint
	// (ADR-0438); cleared for every other kind.
	MailboxEndpoint string `json:"mailboxEndpoint"`
	// Scanner is a mail Worker's malware scanner
	// (ADR-0478); cleared for every other kind.
	Scanner string `json:"scanner"`
	Enabled *bool  `json:"enabled"`
	// ConnectionString is a SQL worker's whole configuration, sealed into the vault
	// by the create handler which then stores only the reference — so the record still
	// holds no secret (I6). It exists because for these kinds the credential *is* the
	// configuration: a dialog that asked only for a vault key would be a form with one
	// field that is not the thing the operator has in their hand. Naming an existing
	// key with credentialsRef instead still works and is what an operator who already
	// keeps their DSNs in the vault does. Never echoed back.
	ConnectionString string `json:"connectionString"`
	// Model is which model an agent Worker asks
	// (ADR-0255). Not a secret, so it travels as
	// itself and is echoed back — it is the setting an operator changes most often.
	Model string `json:"model"`
	// FormLookups lets task forms search through the Worker
	// (ADR-0473); only a kind a form can search may set it.
	FormLookups bool `json:"formLookups"`
	// Tools is an MCP Worker's list of permitted tools (ADR-0568).
	Tools []mcpToolGrant `json:"tools"`
}

// managedConnectorKinds is the ordered registry of managed worker kinds. Order is
// preserved everywhere it is iterated (the startup wiring, the rebuild sequence, the
// whitelist error message), so it stays stable across releases.
var managedConnectorKinds = append([]managedConnectorKind{
	{
		// A *central* business rule task delegates its decision to a remote temis
		// service instead of the embedded library (ADR-0050). It registers via
		// HandleCompleting because a decision's completion both writes its result back
		// and retains the evaluation for debugging (ADR-0066). Workers come from the
		// environment plus operator-managed instances in the Console (ADR-0041).
		name:           connectorKindTemis,
		validateCreate: validateEndpointOnlyConnector,
		newRegistry:    func(s *Server) { s.temisRegistry = temis.NewRegistry() },
		registerHandlers: func(s *Server, store *state.Store) {
			s.jobRunner.HandleCompleting(compiler.TemisDecisionJobTypeIndex, func(rd state.Reader) job.CompletingHandler {
				return temis.Handler(rd, s.processLookup, s.temisRegistry, nil)
			})
		},
		rebuild: func(s *Server) error {
			clients, problems, err := s.buildTemisClients()
			if err != nil {
				return err
			}
			s.temisRegistry.ReplaceWith(clients, problems)
			return nil
		},
		problem: func(s *Server, name string) (string, bool) {
			if s.temisRegistry == nil {
				return "", false
			}
			return s.temisRegistry.Problem(name)
		},
		jobTypes: []int32{compiler.TemisDecisionJobTypeIndex},
	},
	{
		// A clio task appends, reads, or queries a server-registered clio
		// event store (ADR-0036) — one worker per operation under its own reserved job
		// type. The endpoint and token live in the managed worker store; the token is
		// resolved from the vault at build time (ADR-0041).
		name:           connectorKindClio,
		validateCreate: validateEndpointOnlyConnector,
		newRegistry:    func(s *Server) { s.clioRegistry = clio.NewRegistry() },
		registerHandlers: func(s *Server, store *state.Store) {
			s.jobRunner.Handle(compiler.ClioWriteJobTypeIndex, func(rd state.Reader) job.Handler { return clio.Handler(rd, s.processLookup, s.clioRegistry) })
			s.jobRunner.HandleWithOutput(compiler.ClioQueryJobTypeIndex, func(rd state.Reader) job.OutputHandler { return clio.QueryHandler(rd, s.processLookup, s.clioRegistry) })
			s.jobRunner.HandleWithOutput(compiler.ClioReadJobTypeIndex, func(rd state.Reader) job.OutputHandler { return clio.ReadHandler(rd, s.processLookup, s.clioRegistry) })
		},
		rebuild: func(s *Server) error {
			clients, problems, err := s.buildClioClients()
			if err != nil {
				return err
			}
			s.clioRegistry.ReplaceWith(clients, problems)
			return nil
		},
		problem: func(s *Server, name string) (string, bool) {
			if s.clioRegistry == nil {
				return "", false
			}
			return s.clioRegistry.Problem(name)
		},
		jobTypes: []int32{compiler.ClioWriteJobTypeIndex, compiler.ClioQueryJobTypeIndex, compiler.ClioReadJobTypeIndex},
	},
	{
		// An outbound mail task sends a model-authored message through a
		// server-registered provider (ADR-0079). The provider host and credential live
		// in the managed worker store; the credential is resolved from the vault at
		// build time (ADR-0041), so a secret never lives in a model. The preview
		// provider (ADR-0150) is the exception that needs neither: it frames the message
		// identically and delivers it to the server's outbox.
		name:           connectorKindMail,
		validateCreate: validateMailConnector,
		newRegistry: func(s *Server) {
			s.mailRegistry = mail.NewRegistry()
			// The outbox is created with the registry but never swapped with it: a
			// rebuild re-binds the preview clients and must not throw away what they
			// already delivered (ADR-0150). 0 takes the default capacity.
			s.mailOutbox = mail.NewOutbox(0)
		},
		registerHandlers: func(s *Server, store *state.Store) {
			s.jobRunner.HandleWithOutput(compiler.MailJobTypeIndex, func(rd state.Reader) job.OutputHandler {
				return mail.HandlerWith(rd, s.processLookup, s.mailRegistry, mailDirectory{s}, serverDocuments{s})
			})
		},
		rebuild: func(s *Server) error {
			clients, problems, err := s.buildMailClients()
			if err != nil {
				return err
			}
			s.mailRegistry.ReplaceWith(clients, problems)
			return nil
		},
		problem: func(s *Server, name string) (string, bool) {
			if s.mailRegistry == nil {
				return "", false
			}
			return s.mailRegistry.Problem(name)
		},
		jobTypes: []int32{compiler.MailJobTypeIndex},
	},
	{
		// A SharePoint task performs one list or library operation through a
		// server-registered Microsoft Graph provider (ADR-0141, amended) and writes what
		// Graph answered into the task's result variable (HandleWithOutput). Two job
		// types, one handler: create-item keeps the one it always had and every other
		// operation rides its own, so a worker built before the operations existed is
		// never handed one (compiler.SharePointOpsJobType). The Graph base and OAuth
		// credential live in the managed worker store; the credential is resolved from
		// the vault at build time (ADR-0041).
		name:           connectorKindSharePoint,
		validateCreate: validateSharePointConnector,
		newRegistry: func(s *Server) {
			s.sharePointRegistry = sharepoint.NewRegistry()
			// The mockups outlive every rebuild, as the preview outbox does: a rebuild
			// re-binds the clients and must not empty a site a run has written to.
			s.sharePointMocks = sharepoint.NewMockSites(nil)
		},
		registerHandlers: func(s *Server, store *state.Store) {
			for _, jobType := range []int32{compiler.SharePointJobTypeIndex, compiler.SharePointOpsJobTypeIndex} {
				s.jobRunner.HandleWithOutput(jobType, func(rd state.Reader) job.OutputHandler {
					return sharepoint.Handler(rd, s.processLookup, s.sharePointRegistry)
				})
			}
		},
		rebuild: func(s *Server) error {
			clients, problems, err := s.buildSharePointClients()
			if err != nil {
				return err
			}
			s.sharePointRegistry.ReplaceWith(clients, problems)
			return nil
		},
		problem: func(s *Server, name string) (string, bool) {
			if s.sharePointRegistry == nil {
				return "", false
			}
			why, ok := s.sharePointRegistry.Problem(name)
			if ok && why == problemGovernedInProcess {
				return "", false
			}
			return why, ok
		},
		jobTypes: []int32{compiler.SharePointJobTypeIndex, compiler.SharePointOpsJobTypeIndex},
	},
	{
		// A BMC Remedy task creates an entry (e.g. an incident) in a Remedy
		// form through the AR System REST API (ADR-0106) and writes the new entry id into
		// the task's result variable (HandleWithOutput). The base URL and credential
		// bundle live in the managed worker store; the bundle is resolved from the
		// vault at build time (ADR-0041).
		name:           connectorKindRemedy,
		validateCreate: validateRemedyConnector,
		newRegistry:    func(s *Server) { s.remedyRegistry = remedy.NewRegistry() },
		registerHandlers: func(s *Server, store *state.Store) {
			s.jobRunner.HandleWithOutput(compiler.RemedyJobTypeIndex, func(rd state.Reader) job.OutputHandler { return remedy.Handler(rd, s.processLookup, s.remedyRegistry) })
		},
		rebuild: func(s *Server) error {
			clients, problems, err := s.buildRemedyClients()
			if err != nil {
				return err
			}
			s.remedyRegistry.ReplaceWith(clients, problems)
			return nil
		},
		problem: func(s *Server, name string) (string, bool) {
			if s.remedyRegistry == nil {
				return "", false
			}
			return s.remedyRegistry.Problem(name)
		},
		jobTypes: []int32{compiler.RemedyJobTypeIndex},
	},
	{
		// A Jira task performs one issue-tracker operation against a
		// server-registered Atlassian Jira instance (ADR-0201) and
		// writes what Jira returned into the task's result variable
		// (HandleWithOutput) — for the operations Jira answers with something. The
		// base URL and credential bundle live in the managed worker store; the
		// bundle is resolved from the vault at build time (ADR-0041), so a model
		// carries neither a URL nor a secret.
		name:           connectorKindJira,
		validateCreate: validateJiraConnector,
		newRegistry:    func(s *Server) { s.jiraRegistry = jira.NewRegistry() },
		registerHandlers: func(s *Server, store *state.Store) {
			s.jobRunner.HandleWithOutput(compiler.JiraJobTypeIndex, func(rd state.Reader) job.OutputHandler {
				return jira.Handler(rd, s.processLookup, s.jiraRegistry)
			})
		},
		rebuild: func(s *Server) error {
			clients, problems, err := s.buildJiraClients()
			if err != nil {
				return err
			}
			s.jiraRegistry.ReplaceWith(clients, problems)
			return nil
		},
		problem: func(s *Server, name string) (string, bool) {
			if s.jiraRegistry == nil {
				return "", false
			}
			return s.jiraRegistry.Problem(name)
		},
		jobTypes: []int32{compiler.JiraJobTypeIndex},
	},
	{
		// A Google Sheets task performs one spreadsheet operation against a Worker an
		// operator configured (ADR-0235) and writes what Google
		// returned into the task's result variable (HandleWithOutput) — for the
		// operations that answer with something. The credential bundle lives in the
		// Worker store as a reference and is resolved from the vault at build time
		// (ADR-0041), so a model carries neither an address nor a key.
		name:           connectorKindGoogleSheets,
		validateCreate: validateGoogleSheetsConnector,
		newRegistry:    func(s *Server) { s.googleSheetsRegistry = googlesheets.NewRegistry() },
		registerHandlers: func(s *Server, store *state.Store) {
			s.jobRunner.HandleWithOutput(compiler.GoogleSheetsJobTypeIndex, func(rd state.Reader) job.OutputHandler {
				return googlesheets.Handler(rd, s.processLookup, s.googleSheetsRegistry)
			})
		},
		rebuild: func(s *Server) error {
			clients, problems, err := s.buildGoogleSheetsClients()
			if err != nil {
				return err
			}
			s.googleSheetsRegistry.ReplaceWith(clients, problems)
			return nil
		},
		problem: func(s *Server, name string) (string, bool) {
			if s.googleSheetsRegistry == nil {
				return "", false
			}
			return s.googleSheetsRegistry.Problem(name)
		},
		jobTypes: []int32{compiler.GoogleSheetsJobTypeIndex},
	},
	{
		// A Discord task performs one chat operation against a Worker an operator
		// configured (ADR-0258) and writes what Discord returned into
		// the task's result variable (HandleWithOutput) — for the operations that
		// answer with something. The bot token lives in the Worker store as a reference
		// and is resolved from the vault at build time (ADR-0041), so a model carries
		// neither an address nor a token.
		name:           connectorKindDiscord,
		validateCreate: validateDiscordConnector,
		newRegistry:    func(s *Server) { s.discordRegistry = discord.NewRegistry() },
		registerHandlers: func(s *Server, store *state.Store) {
			s.jobRunner.HandleWithOutput(compiler.DiscordJobTypeIndex, func(rd state.Reader) job.OutputHandler {
				return discord.Handler(rd, s.processLookup, s.discordRegistry)
			})
		},
		rebuild: func(s *Server) error {
			clients, problems, err := s.buildDiscordClients()
			if err != nil {
				return err
			}
			s.discordRegistry.ReplaceWith(clients, problems)
			return nil
		},
		problem: func(s *Server, name string) (string, bool) {
			if s.discordRegistry == nil {
				return "", false
			}
			return s.discordRegistry.Problem(name)
		},
		jobTypes: []int32{compiler.DiscordJobTypeIndex},
	},
	{
		// An S3 task performs one object operation against a Worker an operator
		// configured (ADR-0442) and writes what the store
		// returned into the task's result variable. Unlike Discord and Google Sheets the
		// endpoint is meaningful and optional at once: blank is AWS at the credential
		// bundle's region, and anything else is the store the installation runs.
		name:           connectorKindS3,
		validateCreate: validateS3Connector,
		newRegistry:    func(s *Server) { s.s3Registry = s3.NewRegistry() },
		registerHandlers: func(s *Server, store *state.Store) {
			s.jobRunner.HandleWithOutput(compiler.S3JobTypeIndex, func(rd state.Reader) job.OutputHandler {
				// The two document operations reach the document store, for this job's
				// instance only (ADR-0543).
				return s3.HandlerWith(rd, s.processLookup, s.s3Registry, func(instance uint64) s3.DocumentStore {
					return jobDocuments{s: s, instance: instance}
				})
			})
		},
		rebuild: func(s *Server) error {
			clients, problems, err := s.buildS3Clients()
			if err != nil {
				return err
			}
			s.s3Registry.ReplaceWith(clients, problems)
			return nil
		},
		problem: func(s *Server, name string) (string, bool) {
			if s.s3Registry == nil {
				return "", false
			}
			return s.s3Registry.Problem(name)
		},
		jobTypes: []int32{compiler.S3JobTypeIndex},
	},
	{
		// A Microsoft Entra ID task manages the cloud directory over Graph
		// (ADR-0172). It is worker-only: the engine builds no client and holds no tenant
		// credential — the store entry exists only so an operator can add a tenant in the
		// Console and the supervised entra worker is provisioned from it (superviseEnv),
		// the credential resolved from the vault as an OAuth bundle. So there is no
		// registry, no rebuild and no in-process handler here; the compiler's worker
		// name check (jobTypes) still uses the store so a deploy catches a name typo.
		name:           connectorKindEntra,
		workerOnly:     true,
		validateCreate: validateEntraConnector,
		jobTypes:       []int32{compiler.EntraJobTypeIndex},
	},
	{
		// An Exchange task administers a mailbox, a permission, a distribution group
		// or a mailbox setting in Exchange Online or on an Exchange Server
		// (ADR-0462). Worker-only for Entra's reason, and more so: the
		// credential administers every mailbox in an organization. The store entry is
		// what supervision provisions the worker from (superviseEnv); jobTypes keeps the
		// deploy-time name check.
		name:           connectorKindExchange,
		workerOnly:     true,
		validateCreate: validateExchangeConnector,
		jobTypes:       []int32{compiler.ExchangeJobTypeIndex},
	},
	{
		// A SharePoint Server task administers a site collection on a farm
		// (ADR-0540). Worker-only because the work is PowerShell
		// only a farm server can run; the record exists so a deploy can check the name and
		// the Console can show the web application.
		name:           connectorKindSharePointServer,
		workerOnly:     true,
		validateCreate: validateSharePointServerConnector,
		jobTypes:       []int32{compiler.SharePointServerJobTypeIndex},
	},
	{
		// A Microsoft Teams Phone task provisions or removes a voice app and its
		// resource account (ADR-0463). Worker-only for Entra's
		// reason and one of its own: the work is PowerShell that only a worker host with
		// the MicrosoftTeams module runs, so the engine has nothing to run it with — and
		// the app is a tenant-wide Teams administrator that must not enter the engine.
		// The record exists so an operator can add a tenant in the Console and the
		// supervised worker be provisioned from it (teamsPhoneWorkerEnv).
		name:           connectorKindTeamsPhone,
		workerOnly:     true,
		validateCreate: validateTeamsPhoneConnector,
		jobTypes:       []int32{compiler.TeamsPhoneJobTypeIndex},
	},
	{
		// A Google Contacts task finds, reads, lists, creates, updates or deletes a
		// contact in an address book, labels one, or searches the organization's
		// directory (ADR-0476). Worker-only for Exchange's
		// reason: the credential reads a person's whole address book — a service account
		// with domain-wide delegation, or that person's own refresh token — and has no
		// business on the engine's run loop. The record exists so an operator can add an
		// address book in the Console and the supervised worker be provisioned from it
		// (googleContactsWorkerEnv).
		name:           connectorKindGoogleContacts,
		workerOnly:     true,
		validateCreate: validateGoogleContactsConnector,
		jobTypes:       []int32{compiler.GoogleContactsJobTypeIndex},
	},
	{
		// A CardDAV task finds, reads, searches, lists, creates, updates or deletes a
		// contact in a CardDAV address book — iCloud, Nextcloud, mailbox.org, Radicale and
		// most mail providers' — or changes its groups (ADR-0490).
		// Worker-only for Google Contacts' reason: the password reads somebody's whole
		// address book and has no business on the engine's run loop.
		name:           connectorKindCardDAV,
		workerOnly:     true,
		validateCreate: validateCardDAVConnector,
		jobTypes:       []int32{compiler.CardDAVJobTypeIndex},
	},
	{
		// A calendar task finds free slots in one or more calendars, reserves one,
		// confirms, cancels or reads a booking (ADR-0552), in
		// Microsoft 365 or the mock — the provider is the bundle's. Worker-only for
		// CardDAV's reason: the credential reaches every calendar it may read and has no
		// business on the engine's run loop.
		name:           connectorKindCalendar,
		workerOnly:     true,
		validateCreate: validateCalendarConnector,
		jobTypes:       []int32{compiler.CalendarJobTypeIndex},
	},
	{
		// A wikiwikibangbang task creates, reads, updates or moves an item of a
		// wikiwikibangbang wiki, comments on it, queries items, reads a page as Markdown or
		// appends to one (ADR-0498). Worker-only for CardDAV's
		// reason: the token writes as the wiki account and has no business on the engine's
		// run loop.
		name:           connectorKindWiki,
		workerOnly:     true,
		validateCreate: validateWikiConnector,
		jobTypes:       []int32{compiler.WikiwikibangbangJobTypeIndex},
	},
	{
		// An Atlas report task reads one of Atlas's own read routes and folds the answer
		// into a report a form's chart draws (ADR-0555 §3). Worker-only for the
		// wiki's reason: the token reads as a technical principal and has no business on
		// the engine's run loop, and a report read over HTTP is a read like any client's.
		name:           connectorKindAtlasReport,
		workerOnly:     true,
		validateCreate: validateAtlasReportConnector,
		jobTypes:       []int32{compiler.AtlasReportJobTypeIndex},
	},
	{
		// An MCP task calls one tool of a Model Context Protocol server
		// (ADR-0568). Worker-only for the reason every call to another
		// system is: it can take as long as the other system likes, and the credential
		// behind it has no business on the engine's run loop (ADR-0164).
		name:           connectorKindMCP,
		workerOnly:     true,
		validateCreate: validateMCPConnector,
		jobTypes:       []int32{compiler.MCPJobTypeIndex},
	},
	{
		// An Active Directory task performs one directory operation against a
		// domain controller an operator configured here
		// (ADR-0206). The URL lives in the record and the
		// bind account in a vault bundle behind credentialsRef, so a model names the
		// directory and says nothing else about it.
		//
		// Worker-only for Entra's reason and one of its own: the engine never binds, so
		// a service account allowed to write half a forest never enters it (ADR-0164
		// puts every task on a worker anyway). A task that carries its own
		// url instead — the shape AD had before records — still compiles and is served
		// by the same worker; it just resolves nothing here.
		name:           connectorKindAD,
		workerOnly:     true,
		validateCreate: validateADConnector,
		jobTypes:       []int32{compiler.AdJobTypeIndex},
	},
	{
		// An agent-driven ad-hoc subprocess asks a model which of its tools to run next
		// (ADR-0253). The record holds the endpoint, the wire format and the model
		// name; the API key is a vault key behind credentialsRef
		// (ADR-0255).
		//
		// Worker-only, and of every kind that is, this one least optionally: a round is
		// one model call, minutes long and able to hang, which is the clearest case
		// ADR-0164 has. So there is no registry, no rebuild and no in-process handler —
		// the record exists so an operator can add a model in the Console and the
		// supervised agent worker be provisioned from it (agentWorkerEnv), and so a
		// deploy catches a typo in the name a model refers to.
		name:           connectorKindAgent,
		workerOnly:     true,
		validateCreate: validateAgentConnector,
		// Two job types, one kind. The round an agent container parks, and the single
		// call an ai service task makes (ADR-0256). They are one
		// kind because they are one credential and one endpoint — an operator
		// configuring "the model" configures both — and two job types because their
		// completions are different shapes, which is clio's arrangement exactly.
		jobTypes: []int32{compiler.AgentJobTypeIndex, compiler.AiTaskJobTypeIndex},
	},
	{
		// A CloudEvents endpoint is where push delivery sends the event feed
		// (ADR-0433). No task names
		// it, so it has no job type, no client registry and no in-process handler: the
		// record is the endpoint and the credential, and the feed's subscriptions
		// (feedsubs.go) name it. The engine delivers to it itself, off the run loop
		// (feedpush.go), from the feed it already holds.
		name:             connectorKindCloudEvents,
		validateCreate:   validateCloudEventsConnector,
		newRegistry:      func(*Server) {},
		registerHandlers: func(*Server, *state.Store) {},
		rebuild:          func(*Server) error { return nil },
		problem:          func(*Server, string) (string, bool) { return "", false },
	},
}, sqlManagedConnectorKinds()...)

// sqlManagedConnectorKinds are the three SQL products (ADR-0173, ADR-0188). Each is
// worker-only for the same reason Entra is, and more strongly: a DSN *is* a credential,
// so the engine builds no client and registers no handler. The store entry exists so an
// operator can add a database in the Console instead of on a command line, and
// superviseEnv renders its connection string into the supervised worker's environment.
// An external worker is handed nothing and still reads its own environment, which is
// what keeps ADR-0173's promise intact for every worker Atlas does not start itself.
//
// They are generated from one description rather than written three times, because
// nothing about a product belongs here: the three differ in a driver name and a
// placeholder syntax (sqldb.Product), never in how a Console record for one is
// validated, disabled or reported broken. Three hand-written entries are three chances
// for one product to quietly lose a rule the other two keep.
func sqlManagedConnectorKinds() []managedConnectorKind {
	kinds := make([]managedConnectorKind, 0, len(sqlConnectorProducts))
	for _, p := range sqlConnectorProducts {
		kinds = append(kinds, managedConnectorKind{
			name:           p.name,
			workerOnly:     true,
			validateCreate: validateSQLConnector,
			problem:        func(s *Server, connector string) (string, bool) { return s.sqlConnectorProblem(p.name, connector) },
			jobTypes:       []int32{p.jobType},
		})
	}
	return kinds
}

// sqlConnectorProducts is the one table of the SQL products this server manages: the
// Console-facing kind name — the same word sqldb.Product, `atlas worker --connector`
// and the BPMN extension use — and the reserved job type a task of it carries, in the
// order the Console offers them. Everything else about the three is identical, and
// sqlConnectorKinds reads its names from here so a product cannot be offered in one
// list and absent from the other.
var sqlConnectorProducts = []struct {
	name    string
	jobType int32
}{
	{connectorKindPostgres, compiler.PostgresJobTypeIndex},
	{connectorKindMariaDB, compiler.MariaDBJobTypeIndex},
	{connectorKindMSSQL, compiler.MsSqlJobTypeIndex},
}

// setupManagedConnectors wires every managed Worker Type at startup: it creates each
// kind's registry, populates it from the worker store, and subscribes its job
// worker(s). Each registry is built here — before the loop serves traffic — and rebuilt
// on every worker change; a task whose worker is not configured parks until it
// is. It runs on the run-loop goroutine (the worker store's owner), after
// s.jobRunner and s.connectors are set.
func (s *Server) setupManagedConnectors(store *state.Store) error {
	for _, k := range managedConnectorKinds {
		// A worker-only kind runs entirely on a supervised worker: the engine builds no
		// client and subscribes no handler for it, so the tenant credential never enters
		// the engine (ADR-0172). Its store entry is read only by superviseEnv.
		if k.workerOnly {
			continue
		}
		k.newRegistry(s)
		if err := k.rebuild(s); err != nil {
			return err
		}
		k.registerHandlers(s, store)
	}
	return nil
}

// offloadableKinds maps an operator-facing kind name to the reserved job types its
// in-process handler serves. It is the vocabulary of --offload-connectors, and it
// deliberately spans more than the *managed* kinds: a kind is offloadable if Atlas
// runs it itself, whether or not it also has a server-side registry. CSV import is
// the clearest example — it has no registry precisely because it needs no credential
// (ADR-0168), and it is the first kind meant to move.
//
// The user task is absent on purpose: it waits for a person, and the pull refuses it
// for that reason rather than because a handler serves it. Every *other* in-process
// handler must appear here, and TestEveryInProcessHandlerIsOffloadable fails when one
// does not: a worker Atlas can run but an operator cannot move is a kind that can
// only ever run on the loop, which is the thing ADR-0164 rules out.
var offloadableKinds = map[string][]int32{
	connectorKindTemis:        {compiler.TemisDecisionJobTypeIndex},
	connectorKindClio:         {compiler.ClioWriteJobTypeIndex, compiler.ClioQueryJobTypeIndex, compiler.ClioReadJobTypeIndex},
	connectorKindMail:         {compiler.MailJobTypeIndex},
	connectorKindSharePoint:   {compiler.SharePointJobTypeIndex, compiler.SharePointOpsJobTypeIndex},
	connectorKindRemedy:       {compiler.RemedyJobTypeIndex},
	connectorKindJira:         {compiler.JiraJobTypeIndex},
	connectorKindGoogleSheets: {compiler.GoogleSheetsJobTypeIndex},
	connectorKindDiscord:      {compiler.DiscordJobTypeIndex},
	connectorKindS3:           {compiler.S3JobTypeIndex},
	"csv":                     {compiler.CsvImportJobTypeIndex},
	"ldif":                    {compiler.LdifJobTypeIndex},
	"rest":                    {compiler.RestJobTypeIndex},
	"scim":                    {compiler.ScimJobTypeIndex},
	"ldap":                    {compiler.LdapJobTypeIndex},
	"soap":                    {compiler.SoapJobTypeIndex},
	"ad":                      {compiler.AdJobTypeIndex},
	"webscrape":               {compiler.WebScrapeJobTypeIndex},
	"dmn":                     {compiler.DMNJobTypeIndex},
	"script":                  {compiler.PwshJobTypeIndex, compiler.PythonJobTypeIndex, compiler.JsJobTypeIndex},
}

// DefaultOffloadedKinds are the Worker Types Atlas moves onto a worker of its
// own accord, and supervises a worker for. It is the opt-out half of ADR-0164:
// somebody trying Atlas gets the out-of-process architecture without configuring
// anything, because the engine starts the worker itself.
//
// A kind belongs here when a supervised worker can actually serve it, which is true
// two ways. Most of these need **no credential** at all: what each of them needs is
// something a worker has by being a separate process — a CPU for a script, network
// reach for a scrape, neither for a CSV parse.
//
// Mail is the other way, and the reason the set is not simply "the unmanaged kinds".
// Its endpoint and password live in the worker store rather than the environment
// (ADR-0036/0041), so for as long as a child only inherited the environment, moving
// mail here would have handed every mail task to a worker with no mailbox. The engine
// now writes that configuration into the child's environment at spawn (see
// superviseEnv), which is the operator setting the worker up, done by the program —
// so mail is served, and it is served by the process that should be waiting on an
// SMTP handshake. Every managed kind here must be one superviseEnv provisions;
// TestEveryDefaultOffloadedKindCanBeServedByItsWorker holds that.
//
// Active Directory is the third way in, and the one that made the set worth
// re-deciding (ADR-0182). It is not managed — it holds no
// worker record, and an AD task authors its own server — but its bind password is
// a per-task *reference* that resolves out of the vault, which a supervised worker
// can read no more than it can read the worker store. So it is defaulted on the
// same condition mail is: superviseEnv hands the child exactly the references the
// deployed models name (adWorkerEnv). It belongs here because a directory write is
// the plainest case of work that should never sit on the engine's loop — a bind, a
// modify and a close against a domain controller somebody else operates — and
// because the credential is worth less to an attacker in a worker than in the engine
// (ADR-0166's own argument for offloading it at all).
//
// BMC Remedy is the fourth way in, and it is mail's way exactly (ADR-0192).
// It is a managed kind whose AR System address and service account live in the worker
// store and the vault, so it was excluded for as long as the engine had no worker to
// hand them to — not as a judgement about the kind. ADR-0106's amendment built that
// worker and the handover (remedyWorkerEnv), which leaves no reason for a ticket create,
// three round trips to somebody else's ITSM host, to keep happening on the loop.
//
// Jira is the fifth, and it is Remedy's way exactly (ADR-0218).
// A managed kind whose site address and Atlassian credential live in the worker store
// and the vault, excluded only for as long as there was nothing to hand them to;
// ADR-0201's follow-ups built the worker and jiraWorkerEnv built the handover. What
// decided it was not the argument but watching an operator look for the worker: a kind
// the engine serves itself appears in the Workers view only when something is wrong with
// it, so a working Jira worker is a row that is folded away as quiet, in a table whose
// whole subject is who is doing the work.
//
// clio is the eighth, and it is Remedy's way exactly (ADR-0231's successor): a managed
// kind whose endpoint and token live in the connector store and the vault, excluded
// only for as long as there was nothing to hand them to. It has a worker now
// (worker.RunClioJob) and clioWorkerEnv builds the handover, which leaves no reason
// for three round trips to somebody else's event store to keep happening on the loop —
// least of all for the write, whose whole point is that it is durable somewhere else.
//
// REST and LDIF are the sixth and seventh, and they are what turns the deprecation of
// ADR-0164 into its rule (ADR-0233). An HTTP call to
// somebody else's host is the *original* case for not running integrations on the
// engine's loop — it was left in-engine only because a REST task's auth secret is a
// vault reference a supervised worker cannot resolve, which is AD's problem and now has
// AD's answer (restWorkerEnv). LDIF needs no answer: it reads and writes a file, and a
// supervised worker is a child on the same host.
//
// LDAP is the ninth, and it is AD's way exactly (ADR-0233, slice 3). The two kinds
// share a shape — a task authors its own directory URL and bind DN, and names its
// bind password and client certificate as vault *references* — so it was excluded for
// the same reason AD was and is included now on the same condition: ldapWorkerEnv
// hands the child exactly the references the deployed models name. A bind, a modify
// and a close against a directory somebody else operates is the same work AD's
// argument was about; that one kind speaks it through Microsoft's dialect and the
// other through the standard one changes nothing about where it belongs.
//
// SOAP is the tenth, and it is REST's way exactly (ADR-0233, slice 4) — the same call
// in an envelope, over the same protocol, with the same one thing that cannot travel:
// the credential behind its authSecret. soapWorkerEnv is restWorkerEnv with a
// different job type, which is the sense in which this slice was already decided when
// REST's was.
//
// SharePoint is the eleventh, and it is Jira's way exactly (ADR-0233, slice 5): a
// managed kind whose Graph endpoint and OAuth bundle live in the worker store and the
// vault, excluded only for as long as there was nothing to hand them to. It has a
// worker now (worker.RunSharePointJob) and sharepointWorkerEnv builds the handover,
// which leaves no reason for an item create against Microsoft's Graph — a token fetch
// and an HTTP round trip — to keep happening on the loop.
//
// SCIM is the twelfth, and REST's way a third time (ADR-0233, slice 6): the same
// call with a provisioning vocabulary, the same one thing that cannot travel.
// scimWorkerEnv is the third caller of one collector rather than a third copy of it.
//
// temis is the thirteenth and the last (ADR-0233, slice 7), and it is the one that
// did not copy the others: a central decision is a business rule task, and its
// completion carries a durable evaluation record rather than only variables. Moving
// it meant widening the engine-worker completion contract so a worker can report the
// evaluation it performed — which is why it went last.
//
// With it the record's "owed a worker half" table is empty.
func DefaultOffloadedKinds() []string {
	return []string{"ad", connectorKindClio, "csv", connectorKindDiscord, connectorKindGoogleSheets, connectorKindJira, "ldap", "ldif", connectorKindMail, connectorKindRemedy, "rest", connectorKindS3, "scim", "script", connectorKindSharePoint, "soap", connectorKindTemis, "webscrape"}
}

// DefaultSupervisedWorkerOnlyKinds are the worker-only Worker Types Atlas supervises
// by default (ADR-0172). Unlike the offloaded kinds these have no in-engine form at all,
// so --in-process-connectors cannot apply to them: the worker is the only way to run
// them. It starts with nothing to serve and parks (exitNothingToServe); the moment an
// operator adds a tenant in the Console, refreshSupervisedWorkers brings it up — no
// flag, no restart of Atlas. That is what makes the tenant a Console entry rather than a
// deployment change.
func DefaultSupervisedWorkerOnlyKinds() []string {
	return []string{connectorKindAgent, connectorKindEntra, connectorKindExchange, connectorKindTeamsPhone, connectorKindGoogleContacts, connectorKindCardDAV, connectorKindCalendar, connectorKindWiki, connectorKindAtlasReport, connectorKindMCP, connectorKindPostgres, connectorKindMariaDB, connectorKindMSSQL}
}

// applyOffloadedKinds removes the in-process handlers for the kinds an operator
// moved to a worker, after every registration path has run. Doing it as a removal
// rather than a condition at each site is what makes it impossible to miss one.
//
// An unknown name is an error rather than a no-op: an operator who misspells one
// would otherwise believe they had relocated a kind while it kept running in the
// engine, which is the single outcome this exists to prevent.
func (s *Server) applyOffloadedKinds() error {
	for _, name := range s.offloadedKinds {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		types, ok := offloadableKinds[name]
		if !ok {
			return fmt.Errorf("api: cannot offload Worker Type %q: no such kind (have %s)",
				name, strings.Join(offloadableKindNames(), ", "))
		}
		for _, jt := range types {
			s.jobRunner.Unhandle(jt)
		}
	}
	return nil
}

// offloadableKindNames lists every kind that can be named, for the error above.
// IsOffloadableKind reports whether a Worker Type has in-process handlers at all,
// which is what makes it nameable in --offload-connectors: offloading is the removal
// of those handlers, so a kind that has none (entra, which only ever runs on a
// worker) is refused there rather than silently accepted. A caller that wants a
// worker for a kind asks this first, so it can supervise a worker-only kind without
// walking into that refusal (ADR-0164/0168).
func IsOffloadableKind(name string) bool {
	_, ok := offloadableKinds[name]
	return ok
}

func offloadableKindNames() []string {
	names := make([]string, 0, len(offloadableKinds))
	for name := range offloadableKinds {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// lookupManagedConnectorKind returns the descriptor for a kind name, or false if the
// kind is not a managed one (e.g. the model-authored http.rest kind).
func lookupManagedConnectorKind(name string) (managedConnectorKind, bool) {
	for _, k := range managedConnectorKinds {
		if k.name == name {
			return k, true
		}
	}
	return managedConnectorKind{}, false
}

// managedConnectorKindsError is the 400 message for an unsupported create kind. It is
// built from the registry so it always lists exactly the supported kinds, in order
// (e.g. Worker Type must be "temis", "clio", "mail", "sharepoint", or "remedy").
func managedConnectorKindsError() string {
	quoted := make([]string, len(managedConnectorKinds))
	for i, k := range managedConnectorKinds {
		quoted[i] = "\"" + k.name + "\""
	}
	if len(quoted) == 1 {
		return "Worker Type must be " + quoted[0]
	}
	return "Worker Type must be " + strings.Join(quoted[:len(quoted)-1], ", ") + ", or " + quoted[len(quoted)-1]
}

// validateEndpointOnlyConnector validates a temis or clio create request: the
// mail-only Provider/Sender fields do not apply, and an endpoint is required.
func validateEndpointOnlyConnector(p *createConnectorParams) string {
	p.Provider, p.Sender = "", ""
	if p.Endpoint == "" {
		return "worker endpoint is required"
	}
	return ""
}

// validateCloudEventsConnector validates a CloudEvents endpoint: the absolute URL push
// delivery POSTs the feed to, and an optional credentialsRef naming the vault key sent
// as its bearer token. It must be https, as a deployment target's must (targetstore.go):
// the feed names who holds what across the catalogue, and the credential travels with
// it. Plain http is accepted for a loopback host only, where nothing crosses a network.
func validateCloudEventsConnector(p *createConnectorParams) string {
	p.Provider, p.Sender, p.Model = "", "", ""
	if p.Endpoint == "" {
		return "a cloudevents worker requires the endpoint the event feed is delivered to"
	}
	u, err := url.Parse(p.Endpoint)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "a cloudevents endpoint must be an absolute https URL"
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return "a cloudevents endpoint must use https (plain http is accepted for a loopback host only)"
	}
	if u.User != nil {
		return "a cloudevents endpoint carries no credentials in its URL; name a vault key as credentialsRef"
	}
	return ""
}

// validateRemedyConnector validates a Remedy create request: like temis/clio it needs
// an endpoint, and it also needs a credentialsRef naming a vault {username,password}
// bundle to authenticate against the AR System (ADR-0106); the secret itself never
// lives in the record (I6).
func validateRemedyConnector(p *createConnectorParams) string {
	p.Provider, p.Sender = "", ""
	if p.Endpoint == "" {
		return "worker endpoint is required"
	}
	if p.CredentialsRef == "" {
		return "a remedy worker requires a credentialsRef naming a vault {username,password} bundle"
	}
	return ""
}

// validateADConnector validates an Active Directory create request: it needs the
// directory's LDAP URL as its endpoint, and a credentialsRef naming a vault
// {bindDN, password} bundle — the Remedy and Entra shape, so the record itself holds
// no credential and not even the service account's name (I6).
//
// The URL's scheme is checked here because getting it wrong has a specific and
// expensive failure: AD refuses to set a password over an unencrypted channel, so an
// ldap:// directory silently works for every operation except the one a joiner needs
// most, and only discovers that on the first real run.
func validateADConnector(p *createConnectorParams) string {
	p.Provider, p.Sender = "", ""
	if p.Endpoint == "" {
		return "an active directory worker requires an endpoint — the domain controller's LDAP URL, e.g. ldaps://dc.example.com:636"
	}
	if !strings.HasPrefix(p.Endpoint, "ldap://") && !strings.HasPrefix(p.Endpoint, "ldaps://") {
		return "an active directory endpoint must be an LDAP URL (ldaps://host:636, or ldap://host:389 with StartTLS)"
	}
	if p.CredentialsRef == "" {
		return "an active directory worker requires a credentialsRef naming a vault {bindDN, password} bundle"
	}
	return ""
}

// validateJiraConnector validates a Jira create request: like Remedy it needs both an
// endpoint — the Jira site, e.g. https://acme.atlassian.net — and a credentialsRef
// naming a vault bundle. Which of the two bundle shapes it is ({email, apiToken} for
// Cloud, {token} for a Data Center personal access token) is not decided here: the
// record holds only the reference, and the bundle behind it is read at build time
// (I6), where being wrong becomes a problem on the worker rather than a refused
// form. Provider/Sender are mail-only.
//
// The endpoint's shape, on the other hand, is decided here: it is in the request,
// and the usual mistake — a board or issue URL copied from the browser, or the REST
// path the client appends itself — would otherwise surface only as a 404 on the
// first job. jira.CheckEndpoint states the rules and normalizes the URL.
func validateJiraConnector(p *createConnectorParams) string {
	p.Provider, p.Sender = "", ""
	if p.Endpoint == "" {
		return "worker endpoint is required (the Jira site, e.g. https://acme.atlassian.net)"
	}
	endpoint, err := jira.CheckEndpoint(p.Endpoint)
	if err != nil {
		return "jira worker: " + err.Error()
	}
	p.Endpoint = endpoint
	if p.CredentialsRef == "" {
		return "a jira worker requires a credentialsRef naming a vault bundle: {email, apiToken} for Jira Cloud, or {token} for a Data Center personal access token"
	}
	return ""
}

// validateGoogleSheetsConnector validates a Google Sheets Worker an operator is
// adding. Unlike Jira or Remedy it needs no endpoint: Google's API bases are the same
// for everyone, and the endpoint field stays an override for an operator behind a
// proxy. What it does need is the credentialsRef, because for this Worker Type the
// credential *is* the whole configuration (ADR-0235).
// Provider/Sender are mail-only.
//
// The function keeps the validate*Connector name its siblings in this table carry.
func validateGoogleSheetsConnector(p *createConnectorParams) string {
	p.Provider, p.Sender = "", ""
	if p.CredentialsRef == "" {
		return "a Google Sheets Worker requires a credentialsRef naming a vault bundle: " +
			"{method:\"serviceAccount\", clientEmail, privateKey} for a service account, " +
			"or {method:\"refreshToken\", clientId, clientSecret, refreshToken} for a consumer account"
	}
	return ""
}

// validateDiscordConnector validates a Discord Worker an operator is adding. Like
// Google Sheets it needs no endpoint: Discord's API base is the same for everyone, and
// the endpoint field stays an override for an operator behind a proxy. What it does
// need is the credentialsRef, because for this Worker Type the credential *is* the
// whole configuration (ADR-0258). Provider/Sender are mail-only.
func validateDiscordConnector(p *createConnectorParams) string {
	p.Provider, p.Sender = "", ""
	if p.CredentialsRef == "" {
		return "a Discord Worker requires a credentialsRef naming a vault bundle: {botToken}"
	}
	return ""
}

// validateS3Connector validates an S3 Worker an operator is adding. The credential is
// required — an unsigned request to an object store is refused by every store worth
// using — and the endpoint is not: blank means AWS at the region the bundle names, which
// is the only configuration an AWS installation needs.
//
// It deliberately does not check that the endpoint is reachable or that the key works.
// A Worker is a durable record an operator may create before the bucket exists, and a
// create that failed on a store that happens to be down is a create an operator cannot
// make at all; a key that does not work shows up as a problem on the Worker
// (ADR-0158), which is where it belongs.
func validateS3Connector(p *createConnectorParams) string {
	p.Provider, p.Sender, p.Model = "", "", ""
	if strings.TrimSpace(p.CredentialsRef) == "" {
		return "an S3 Worker requires a credentialsRef naming a vault bundle: {accessKeyId, secretAccessKey, region} — and optionally sessionToken"
	}
	return ""
}

// validateSharePointConnector validates a SharePoint create request: it defaults its
// Graph API base (endpoint is an optional override) and needs a credentialsRef
// naming a vault OAuth auth bundle (ADR-0141) — unless the provider is the mockup,
// which needs neither (ADR-0484). Sender is mail-only.
func validateSharePointConnector(p *createConnectorParams) string {
	p.Sender = ""
	if p.Provider == sharepoint.MockProvider {
		// A mockup reaches no tenant and authenticates against nothing, so an endpoint
		// or a credential written into the form would be dead configuration that reads
		// as if it were in use — the preview mail provider's rule
		// (ADR-0484).
		p.Endpoint, p.CredentialsRef = "", ""
		return ""
	}
	// Anything else is Microsoft Graph, which has no provider name of its own: a record
	// stored before the mockup existed has none, and a client that sends one — the
	// Console once sent the mail form's — must still create the same Worker.
	p.Provider = ""
	if p.CredentialsRef == "" {
		return "a sharepoint worker requires a credentialsRef naming a vault auth bundle (or provider \"mock\" for a mockup that reaches no tenant)"
	}
	return ""
}

// validateEntraConnector checks an Entra tenant a Console operator is adding. The
// tenant id, client id and client secret live together in a vault bundle the
// credentialsRef names — never in the record, and never in a model (ADR-0172). An
// optional endpoint overrides the Graph base for a national cloud; the mail-only
// fields do not apply.
// Agent protocol names, the wire format a model endpoint speaks. They are the worker's
// own names (ATLAS_AGENT_<NAME>_PROTOCOL), not a second vocabulary
// (ADR-0255).
const (
	agentProtocolMessages        = "messages"
	agentProtocolChatCompletions = "chat-completions"
)

// validateAgentConnector checks an agent Worker's record. Its three rules are the
// worker's own (ADR-0254), stated once more where the operator is looking — a record the
// Console accepts and the worker then refuses at startup would move that discovery to a
// log nobody is reading.
func validateAgentConnector(p *createConnectorParams) string {
	p.Sender = "" // an agent has no sender; Provider carries its wire format instead
	if p.Provider == "" {
		p.Provider = agentProtocolMessages
	}
	if p.Provider != agentProtocolMessages && p.Provider != agentProtocolChatCompletions {
		return "an agent worker speaks " + strconv.Quote(agentProtocolMessages) + " or " +
			strconv.Quote(agentProtocolChatCompletions) + "; " + strconv.Quote(p.Provider) + " is neither"
	}
	// A key unless an endpoint is named, and the asymmetry is the worker's: pointing at
	// a provider's public endpoint with no credential is certainly a misconfiguration,
	// while a self-hosted or in-cluster one may legitimately be open.
	if p.CredentialsRef == "" && p.Endpoint == "" {
		return "an agent worker requires a credentialsRef naming the vault key that holds its API key, " +
			"or an endpoint, if that endpoint needs none"
	}
	// The Chat-Completions adapter has no default model on purpose: which model an
	// account may use is not something Atlas can know, and a guess would surface as a
	// 404 on the first round of a running process rather than here.
	if p.Provider == agentProtocolChatCompletions && p.Model == "" {
		return "an agent worker speaking " + strconv.Quote(agentProtocolChatCompletions) +
			" must name its model; there is no default"
	}
	return ""
}

func validateEntraConnector(p *createConnectorParams) string {
	p.Provider, p.Sender = "", ""
	if p.CredentialsRef == "" {
		return "an entra worker requires a credentialsRef naming a vault bundle {tenantId, clientId, clientSecret} or {tenantId, clientId, certificate}"
	}
	return ""
}

// validateTeamsPhoneConnector accepts a Teams Phone tenant: the whole configuration is
// the vault bundle, so a record without a credentialsRef has nothing to sign in with.
// An endpoint has no meaning for this kind — the module reaches Microsoft's own — and is
// refused rather than stored and ignored.
func validateTeamsPhoneConnector(p *createConnectorParams) string {
	p.Provider, p.Sender = "", ""
	if strings.TrimSpace(p.Endpoint) != "" {
		return "a teamsphone worker takes no endpoint: the MicrosoftTeams module reaches Microsoft itself"
	}
	if p.CredentialsRef == "" {
		return "a teamsphone worker requires a credentialsRef naming a vault bundle {tenantId, clientId, certificate} or {tenantId, clientId, certificateThumbprint}"
	}
	return ""
}

// validateGoogleContactsConnector checks an address book a Console operator is adding.
// Whose address book it is and as whom lives in the vault bundle the credentialsRef
// names — a service account with the Workspace user it acts as, or a refresh token — so
// a record without one has nothing to read with. The endpoint is optional: empty is the
// People API itself.
func validateGoogleContactsConnector(p *createConnectorParams) string {
	p.Provider, p.Sender, p.Model = "", "", ""
	if p.CredentialsRef == "" {
		return "a googlecontacts worker requires a credentialsRef naming a vault bundle: {method: serviceAccount, clientEmail, privateKey, subject} or {method: refreshToken, clientId, clientSecret, refreshToken}"
	}
	return ""
}

// validateCardDAVConnector checks an address book a Console operator is adding. Unlike
// Google Contacts it needs an endpoint — CardDAV has no one address for everyone — and,
// like Jira, a credentialsRef naming the vault bundle with the account's username and
// password. Whether the endpoint is https and the bundle well-formed is decided where
// the client is built (carddav.CheckBundle), which is also what supervision asks.
func validateCardDAVConnector(p *createConnectorParams) string {
	p.Provider, p.Sender, p.Model = "", "", ""
	if p.Endpoint == "" {
		return "a carddav worker requires an endpoint: the address book's URL, or the server's (https://cloud.example.ch/remote.php/dav, https://contacts.icloud.com)"
	}
	if p.CredentialsRef == "" {
		return "a carddav worker requires a credentialsRef naming a vault bundle: {username, password, groups}"
	}
	return ""
}

// validateCalendarConnector checks a calendar account a Console operator is adding. The
// bundle behind credentialsRef says which provider and as whom; the endpoint is the
// provider's API root and may stay empty for its public one. Whether the two build a
// backend is decided where the backend is built (calendar.CheckBundle), which is also
// what supervision asks.
func validateCalendarConnector(p *createConnectorParams) string {
	p.Provider, p.Sender, p.Model = "", "", ""
	if p.CredentialsRef == "" {
		return "a calendar worker requires a credentialsRef naming a vault bundle: {provider, tenantId, clientId, clientSecret} for Microsoft 365, or {provider: \"mock\", calendars}"
	}
	return ""
}

// validateWikiConnector checks a wiki a Console operator is adding: CardDAV's shape — an
// endpoint, the wiki's base URL, and a credentialsRef naming the vault bundle with the
// account's API token. Whether the endpoint is https and the bundle well-formed is decided
// where the client is built (wikiwikibangbang.CheckBundle), which is also what supervision
// asks; whether the account holds a system role is asked of the wiki on the first call.
func validateWikiConnector(p *createConnectorParams) string {
	p.Provider, p.Sender, p.Model = "", "", ""
	if p.Endpoint == "" {
		return "a wikiwikibangbang worker requires an endpoint: the wiki's base URL (https://wiki.example.ch)"
	}
	if p.CredentialsRef == "" {
		return "a wikiwikibangbang worker requires a credentialsRef naming a vault bundle: {token}"
	}
	return ""
}

// validateAtlasReportConnector checks an Atlas server a Console operator is adding for
// reports: the wiki's shape — an endpoint, the server's base URL, and a credentialsRef
// naming the vault bundle with a technical principal's API token. Whether the endpoint
// is http(s) and the bundle well-formed is decided where the client is built
// (atlasreport.CheckBundle), which is also what supervision asks; whether the token's
// roles may read the route an operation reads is asked of the server on the first call.
func validateAtlasReportConnector(p *createConnectorParams) string {
	p.Provider, p.Sender, p.Model = "", "", ""
	if p.Endpoint == "" {
		return "an atlasreport worker requires an endpoint: the Atlas server's base URL (https://atlas.example.ch)"
	}
	if p.CredentialsRef == "" {
		return "an atlasreport worker requires a credentialsRef naming a vault bundle: {token}, a technical principal's API token"
	}
	return ""
}

// validateExchangeConnector checks an Exchange organization a Console operator is
// adding. Everything that says which organization and as whom lives in the vault bundle
// the credentialsRef names — Online's {organization, clientId, certificate or
// clientSecret}, or an Exchange Server's {"target": "onprem", …} — so a bundle is
// required even for a server reached as the worker's own Kerberos identity: it is
// what says the target is a server at all. The endpoint stays optional here because its
// meaning depends on that target, which only the bundle knows.
func validateExchangeConnector(p *createConnectorParams) string {
	p.Provider, p.Sender, p.Model = "", "", ""
	if p.CredentialsRef == "" {
		return "an exchange worker requires a credentialsRef naming a vault bundle: {organization, clientId, certificate} for Exchange Online, or {\"target\": \"onprem\", …} for an Exchange Server"
	}
	return ""
}

// validateSharePointServerConnector checks a SharePoint Server Worker a Console operator
// is adding: the endpoint must be the web application's URL. The settings are optional
// and hold no credential, so they are read only when they are given.
func validateSharePointServerConnector(p *createConnectorParams) string {
	p.Provider, p.Sender, p.Model = "", "", ""
	if strings.TrimSpace(p.Endpoint) == "" {
		return "a sharepointserver worker requires an endpoint: the web application's URL, such as http://sp01.contoso.local"
	}
	if err := sharepointserver.CheckBundle(p.Endpoint, ""); err != nil {
		return strings.TrimPrefix(err.Error(), "sharepointserver: ")
	}
	return ""
}

// normalizeConnectorUpdate re-applies the per-kind create validation to a record a
// PATCH has just changed, returning a message when the result is unusable. A partial
// body carries no kind, so it cannot route through validateCreate — which is exactly
// how an SMTP endpoint could be edited into a shape that only fails much later, at
// send time (ADR-0150). The *record* does carry its kind, so the check a create got is
// re-run against the record the update produced, which is what lets an operator switch
// a mail worker's provider from an incident and be told immediately that the new
// one needs a credential (ADR-0160).
//
// Only the kinds in the switch below validate anything (Jira's endpoint among them,
// since a pasted board URL is as wrong at edit as at create); every other kind passes
// through untouched, so emptying a temis endpoint is still allowed and reported as a problem on the
// worker rather than refused — the shape an operator uses to park a worker they
// are in the middle of moving.
func normalizeConnectorUpdate(rec *connector) string {
	// The kinds whose *edited* record has to satisfy what a create would have demanded.
	// Mail because switching a provider changes which fields are required; agent for
	// the same reason — changing the protocol to chat-completions makes the model
	// required, and accepting that edit would leave a Worker the supervised child
	// refuses at startup (ADR-0255).
	var validate func(*createConnectorParams) string
	switch rec.Kind {
	case connectorKindMail:
		validate = validateMailConnector
	case connectorKindAgent:
		validate = validateAgentConnector
	case connectorKindMCP:
		validate = validateMCPConnector
	case connectorKindCloudEvents:
		validate = validateCloudEventsConnector
	case connectorKindJira:
		// An edited endpoint is held to the rules a new one is: a board URL pasted
		// into the edit dialog fails the same way a pasted one at create does.
		validate = validateJiraConnector
	case connectorKindSharePoint:
		// Switching to or from the mockup changes what is required: Graph needs a
		// credential, the mockup takes none.
		validate = validateSharePointConnector
	default:
		return ""
	}
	p := createConnectorParams{
		Name:            rec.Name,
		Kind:            rec.Kind,
		Endpoint:        strings.TrimSpace(rec.Endpoint),
		CredentialsRef:  strings.TrimSpace(rec.CredentialsRef),
		Provider:        strings.TrimSpace(rec.Provider),
		Sender:          strings.TrimSpace(rec.Sender),
		Model:           strings.TrimSpace(rec.Model),
		MailboxEndpoint: strings.TrimSpace(rec.MailboxEndpoint),
		Scanner:         strings.TrimSpace(rec.Scanner),
		Tools:           rec.Tools,
	}
	if msg := validate(&p); msg != "" {
		return msg
	}
	rec.Tools = p.Tools
	rec.Endpoint, rec.CredentialsRef = p.Endpoint, p.CredentialsRef
	rec.Provider, rec.Sender, rec.Model = p.Provider, p.Sender, p.Model
	rec.MailboxEndpoint = p.MailboxEndpoint
	rec.Scanner = p.Scanner
	return ""
}

// validateMailConnector validates a mail create request (ADR-0079/0081/0150): the
// provider is SMTP (the default), Gmail, Microsoft Graph, or preview; a sender
// (default From address) is always required; SMTP needs a submission endpoint, which
// is normalized to "host:port" here, so an endpoint written without a port is fixed
// (or explained) at the moment someone types it rather than at the moment a token
// parks behind an incident; a native provider needs a credentialsRef pointing at a
// vault auth bundle instead; and preview needs neither, which is the point of it.
func validateMailConnector(p *createConnectorParams) string {
	if p.Provider == "" {
		p.Provider = mail.ProviderSMTP
	}
	switch p.Provider {
	case mail.ProviderSMTP, mail.ProviderGmail, mail.ProviderMicrosoft, mail.ProviderPreview:
	default:
		return "mail worker provider must be \"smtp\", \"gmail\", \"microsoft\", or \"preview\""
	}
	if p.Sender == "" {
		return "mail worker sender (default From address) is required"
	}
	// The scanner is the Worker's, whatever its provider — except preview, which has
	// no mailbox and so hands nothing on. Normalized here so a typo is found while
	// typing rather than at the first attachment.
	if p.Provider == mail.ProviderPreview {
		p.Scanner = ""
	} else if p.Scanner != "" {
		scanner, err := mail.NormalizeScannerEndpoint(p.Scanner)
		if err != nil {
			return err.Error()
		}
		p.Scanner = scanner
	}
	switch p.Provider {
	case mail.ProviderSMTP:
		endpoint, err := mail.NormalizeSMTPEndpoint(p.Endpoint)
		if err != nil {
			return err.Error()
		}
		p.Endpoint = endpoint
		// The IMAP side is optional — a Worker that only sends names none — and is
		// normalized here for the same reason the SMTP endpoint is: a typo found while
		// typing, not at the first poll.
		if p.MailboxEndpoint != "" {
			imap, err := mail.NormalizeIMAPEndpoint(p.MailboxEndpoint)
			if err != nil {
				return err.Error()
			}
			p.MailboxEndpoint = imap
		}
		return ""
	}
	// Gmail and Microsoft read through the API they send with, and preview has no
	// mailbox; an IMAP endpoint there would be dead configuration that reads as live.
	// Cleared rather than refused, as preview's endpoint is below: it is a rule about
	// the provider, and switching a Worker away from SMTP must not need a second edit.
	p.MailboxEndpoint = ""
	switch p.Provider {
	case mail.ProviderPreview:
		// A preview worker dials nothing and authenticates against nothing, so an
		// endpoint or credential written into the form would be dead configuration
		// that reads as if it were in use.
		p.Endpoint, p.CredentialsRef = "", ""
	default:
		if p.CredentialsRef == "" {
			return "a " + p.Provider + " mail worker requires a credentialsRef naming a vault auth bundle"
		}
	}
	return ""
}
