package api

import (
	"encoding/json"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/pblumer/atlas/authz"
	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/connector/agent"
	"github.com/pblumer/atlas/connector/discord"
	"github.com/pblumer/atlas/connector/mail"
	"github.com/pblumer/atlas/connector/s3"
	"github.com/pblumer/atlas/connector/sharepoint"
	"github.com/pblumer/atlas/internal/certstore"
	"github.com/pblumer/atlas/logging"
)

// What a supervised worker is told at spawn, and why the engine is allowed to tell it.
//
// ADR-0168 draws the line at the *job payload*: the engine decides what to send, the
// worker knows where to send it and with what credential, and a secret never travels
// with a leased job. That line is what lets a worker sit in a network the engine
// cannot reach, and nothing here moves it — a [mail.Job] still has nowhere to put a
// password.
//
// A supervised worker is the one case where the engine also happens to *be* the
// operator. It is this process's own child: same host, same user, started by the same
// command line, and it already inherits this process's whole environment. So handing
// it a worker's configuration through that environment is the operator setting the
// worker up, done by the program instead of by hand — the secret goes neither over
// the wire nor into a payload, and an `atlas worker` run by hand is configured
// exactly the same way, from the same variables.
//
// That distinction is why this file provisions only *supervised* children. An
// external worker gets nothing from here; its operator sets its environment, which is
// the arrangement ADR-0168 is actually about.
//
// It also makes mail the first *managed* kind Atlas can offload by default: mail's
// endpoint and password live in the worker store rather than the environment, and
// until the engine could hand them over, offloading mail meant handing every mail
// task to a worker with no mailbox.

// Environment variables a supervised worker reads its mail configuration from. They
// are the same names an operator sets by hand for an external worker — there is no
// private channel between a supervised worker and its parent, because a private
// channel is how the supervised path would quietly become the only tested one
// (ADR-0157).
const (
	// mailConnectorsEnv lists the worker names this worker can send through.
	mailConnectorsEnv = "ATLAS_MAIL_CONNECTORS"
	// mailOutboxURLEnv is where a preview worker delivers: this server's own
	// outbox, over the API. A worker frames the message and posts it back, so the
	// operator reads it in Operations › Outbox as if it had never left (ADR-0150).
	mailOutboxURLEnv = "ATLAS_MAIL_OUTBOX_URL"
)

// mailWorkerEnv renders this server's mail workers as the environment a
// supervised worker builds the identical clients from. It is re-read on every spawn,
// so an operator who adds a worker in the Console and presses Restart in the
// Workers view has a worker that can send through it — without restarting Atlas.
//
// It reads the worker store and the vault, so it runs on the run-loop goroutine
// (their owner), like buildMailClients does.
func (s *Server) mailWorkerEnv() []string {
	var (
		names    []string
		env      []string
		storeEnv []string
	)
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindMail || !c.Enabled {
				continue
			}
			key := connectorEnvKey(c.Name)
			if key == "" {
				continue
			}
			// Two names that fold to the same variable would silently give one of them
			// the other's credential, so the second is left out and said out loud. The
			// worker then reports it as a worker it does not hold, and the Workers
			// view shows it among the names served nowhere (ADR-0168).
			if first, dup := taken[key]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two mail workers share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			// A missing SECRET tells the worker not to log in, so a Worker whose
			// reference resolves to nothing is left out rather than handed over as a
			// relay nobody configured — the engine records the same reason for it.
			secret, err := s.mailCredential(c.CredentialsRef)
			if err != nil && mailProviderOf(c) != mail.ProviderPreview {
				logging.Warn(logging.WorkerSupervisorFailed,
					"a mail worker's credential reference resolves to nothing; it is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("error", err.Error()))
				continue
			}
			taken[key] = c.Name
			names = append(names, c.Name)
			env = append(env, mailConnectorEnv(key, c, secret)...)
		}
		storeEnv = s.mailStoreEnvLocked(recs)
	})
	if len(names) == 0 {
		return nil
	}
	env = append(env, storeEnv...)
	env = append(env, mailConnectorsEnv+"="+strings.Join(names, ","))
	if s.superviseURL != "" {
		env = append(env, mailOutboxURLEnv+"="+strings.TrimRight(s.superviseURL, "/")+"/api/v1/mail/outbox")
	}
	return env
}

// mailConnectorEnv is one worker's configuration as environment variables: exactly
// the fields [mail.ProviderConfig] is built from, so the worker's client and the
// engine's are the same client built from the same values.
//
// The secret is written last and only when there is one, so a worker with no
// credential does not hand the child an empty variable that looks like a configured
// blank password.
func mailConnectorEnv(key string, c connector, secret string) []string {
	p := mailEnvPrefix + key + "_"
	env := []string{
		p + "PROVIDER=" + mailProviderOf(c),
		p + "ENDPOINT=" + strings.TrimSpace(c.Endpoint),
		p + "SENDER=" + strings.TrimSpace(c.Sender),
	}
	// The IMAP side, when the Worker reads its mailbox (ADR-0438): a
	// Worker Instance serving a list or a get needs to reach the same mailbox the
	// engine's watch reads.
	if m := strings.TrimSpace(c.MailboxEndpoint); m != "" {
		env = append(env, p+"MAILBOX="+m)
	}
	// The malware scanner, when the Worker names one: a Worker Instance handing an
	// attachment on must scan it exactly as the engine would have
	// (ADR-0478).
	if sc := strings.TrimSpace(c.Scanner); sc != "" {
		env = append(env, p+"SCANNER="+sc)
	}
	if secret != "" {
		env = append(env, p+"SECRET="+secret)
	}
	return env
}

// mailEnvPrefix is where a mail worker's configuration lives. It matches the worker's
// own constant of the same name; TestSupervisedMailEnvUsesTheWorkersOwnNames holds
// the two together.
const mailEnvPrefix = "ATLAS_MAIL_"

// mailProviderOf is a record's provider, defaulted the way buildMailClients defaults
// it, so a record written before the field existed is handed over as what it actually
// is rather than as an empty provider the worker would have to guess at.
func mailProviderOf(c connector) string {
	if p := strings.TrimSpace(c.Provider); p != "" {
		return p
	}
	return mail.ProviderSMTP
}

// provisionedConnectorKinds maps each kind whose configuration the engine hands to a
// supervised worker to the function that renders it. It is the one list: a managed
// kind may only be in [DefaultOffloadedKinds] if it appears here, because otherwise
// the default would move its tasks to a worker holding nothing to serve them with —
// TestEveryDefaultOffloadedKindCanBeServedByItsWorker checks exactly that.
func (s *Server) provisionedConnectorKinds() map[string]func() []string {
	return map[string]func() []string{
		connectorKindMail: s.mailWorkerEnv,
		// An agent model is temis's shape — an endpoint in the record, one plain secret
		// in the vault — plus the two things only an agent has: its wire format and its
		// model name. Provisioned for temis's reason, and worker-only for the clearest
		// reason ADR-0164 has (ADR-0255).
		connectorKindAgent: s.agentWorkerEnv,
		// AD is not a managed kind — no worker record, no store entry — but its
		// bind-password *reference* can resolve out of the vault, which a supervised
		// worker cannot read either. So it is provisioned for the same reason mail
		// is, and defaulting it without this would have moved every vault-backed AD
		// task to a worker holding nothing to bind with.
		"ad": s.adWorkerEnv,
		// REST is neither managed nor credential-free: the endpoint is in the model but
		// the auth secret is a vault reference, which is AD's shape exactly. Provisioned
		// for AD's reason, and defaulted onto a worker for the plainest one there is —
		// an HTTP call to somebody else's host is the original argument for ADR-0164.
		"rest": s.restWorkerEnv,
		// LDAP is AD's shape without Microsoft's dialect: the directory is model data
		// and travels, the bind password and client certificate are vault references
		// and cannot. Provisioned for AD's reason, and defaulted with it.
		"ldap": s.ldapWorkerEnv,
		// SOAP is REST's shape in an envelope: the call is model data and travels, the
		// credential behind authSecret is a vault reference and cannot. Provisioned
		// for REST's reason, and defaulted with it.
		"soap": s.soapWorkerEnv,
		// SCIM is REST's shape with a provisioning vocabulary. Same reason again.
		"scim": s.scimWorkerEnv,
		// temis is clio's shape with a decision service: endpoint in the connector
		// store, token in the vault, neither readable by a supervised worker.
		connectorKindTemis: s.temisWorkerEnv,
		// SharePoint is a managed kind like Jira: the site's address and its OAuth
		// bundle are a record and a vault secret, so a supervised worker holding
		// neither could serve no SharePoint task at all.
		connectorKindSharePoint: s.sharepointWorkerEnv,
		// Entra is worker-only like AD (the engine holds no tenant credential, ADR-0172),
		// and provisioned for the same reason: a supervised worker has no vault, so the
		// engine renders its client secret out of the vault. Only the secret — tenant and
		// client id are not secret and are inherited from this process's own environment.
		"entra": s.entraWorkerEnv,
		// Exchange is worker-only like Entra and provisioned for S3's reason: the bundle
		// is the whole of what says which organization and as whom, and it lives in the
		// vault, so a supervised worker holding neither could serve no Exchange task.
		connectorKindExchange: s.exchangeWorkerEnv,
		// SharePoint Server is provisioned for an operator who supervises the kind by
		// hand on a farm server; it is deliberately not in the default-supervised list,
		// because a worker beside Atlas has no farm to reach
		// (ADR-0540).
		connectorKindSharePointServer: s.sharePointServerWorkerEnv,
		// Teams Phone is Entra's shape: a tenant in the Console, its app certificate in a
		// vault bundle, and a supervised worker with no vault of its own — so the engine
		// renders the bundle into the variables the worker reads.
		connectorKindTeamsPhone: s.teamsPhoneWorkerEnv,
		// Google Contacts is Exchange's shape: the bundle says whose address book and as
		// whom, it lives in the vault, and a supervised worker has no vault of its own.
		connectorKindGoogleContacts: s.googleContactsWorkerEnv,
		// CardDAV likewise: the bundle holds the password and the endpoint says which
		// server, and a supervised worker has neither of its own.
		connectorKindCardDAV: s.cardDAVWorkerEnv,
		// The calendar likewise: the bundle says which provider and as whom, and a
		// supervised worker has no vault of its own.
		connectorKindCalendar: s.calendarWorkerEnv,
		// The wiki likewise: the bundle holds the token and the endpoint says which wiki,
		// and a supervised worker has neither of its own.
		connectorKindWiki: s.wikiWorkerEnv,
		// The Atlas report likewise: the bundle holds the technical principal's token
		// and the endpoint says which server, and a supervised worker has neither.
		connectorKindAtlasReport: s.atlasReportWorkerEnv,
		connectorKindMCP:         s.mcpWorkerEnv,
		// The three SQL products. Unlike every kind above them the *whole* configuration
		// is the secret — a DSN has no public half — so what is rendered here is one
		// connection string per configured database and nothing else
		// (ADR-0188).
		// Remedy is provisioned for exactly mail's reason: its base URL and service
		// account live in the worker store and the vault (ADR-0106), so a supervised
		// worker holding neither could serve no Remedy task at all.
		connectorKindRemedy: s.remedyWorkerEnv,
		// clio is Remedy's shape with an event store in place of an ITSM instance
		// (ADR-0036): the base endpoint is in the connector store and the token in the
		// vault, so a supervised worker holding neither could serve no clio task.
		connectorKindClio: s.clioWorkerEnv,
		// Jira is provisioned for exactly Remedy's reason: its site URL and credential
		// live in the worker store and the vault (ADR-0201), so a supervised worker
		// holding neither could serve no Jira task at all.
		connectorKindJira:         s.jiraWorkerEnv,
		connectorKindGoogleSheets: s.googleSheetsWorkerEnv,
		// Discord is provisioned for Google Sheets' reason: the bot token is the whole
		// configuration and lives in the Worker store and the vault
		// (ADR-0258), so a supervised worker holding neither could serve
		// no Discord task at all.
		connectorKindDiscord: s.discordWorkerEnv,
		// S3 is provisioned for Discord's reason with one field more: the access key is
		// the whole identity and lives in the Worker store and the vault
		// (ADR-0442), so a supervised worker holding neither
		// could serve no object-store task at all. The endpoint travels beside it because
		// for this kind it is not only an override — it is what says the store is not
		// AWS, and therefore how its buckets are addressed.
		connectorKindS3:       s.s3WorkerEnv,
		connectorKindPostgres: func() []string { return s.sqlWorkerEnvByName(connectorKindPostgres) },
		connectorKindMariaDB:  func() []string { return s.sqlWorkerEnvByName(connectorKindMariaDB) },
		connectorKindMSSQL:    func() []string { return s.sqlWorkerEnvByName(connectorKindMSSQL) },
	}
}

// Environment a supervised Entra worker reads its tenants from — the same names an
// operator sets by hand for an external worker (there is no private channel, ADR-0157).
const (
	entraEnvPrefix     = "ATLAS_ENTRA_"
	entraConnectorsEnv = entraEnvPrefix + "CONNECTORS"
)

// entraWorkerEnv renders the credentials a supervised Entra worker needs out of the
// vault, one variable per tenant this process's environment names in ATLAS_ENTRA_CONNECTORS.
//
// It is the AD story with a worker name in place of a bind-secret reference. The
// Entra worker is worker-only (ADR-0172): it reads ATLAS_ENTRA_<NAME>_TENANT_ID,
// _CLIENT_ID and one credential — _CLIENT_SECRET, or _CLIENT_CERTIFICATE, the app's
// certificate with its private key as PEM (ADR-0172, amended) — and the engine never
// builds an Entra client. Tenant and client id are not secret and reach a supervised
// child by inheriting this process's environment; the credential must not sit there in
// the clear, so an operator who wants it in the vault sets
// ATLAS_ENTRA_<NAME>_CLIENT_SECRET_REF (or _CLIENT_CERTIFICATE_REF) to a vault key
// instead and types the value into the Console. This resolves that reference — vault
// first, environment on a miss (ADR-0069/0041) — and hands the child the value under the
// exact name the worker reads it by.
//
// A tenant whose credential the operator set directly is left untouched: the child
// already inherits it, and overriding it would let a stale vault entry silently win
// over an explicit choice.
//
// Re-rendered on every spawn and refresh, like the mail and AD configuration, so a
// secret an operator adds or rotates in the Console reaches the worker without a restart.
// It reads the vault, so it runs on the run-loop goroutine (invariant I3), its owner.
func (s *Server) entraWorkerEnv() []string {
	var env []string
	var names []string
	var fromStore bool // a store tenant contributed a name; only then must CONNECTORS be rendered
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	s.do(func() {
		// Tenants an operator set directly on the host (env): inherited by the child, so
		// only the #565 vault-reference bridge is done here — but they still belong in the
		// rendered CONNECTORS list so a store-based render below does not drop them.
		for _, name := range splitConnectorList(os.Getenv(entraConnectorsEnv)) {
			addName(name)
			envKey := connectorEnvKey(name)
			if envKey == "" {
				continue
			}
			key := entraEnvPrefix + envKey + "_"
			if strings.TrimSpace(os.Getenv(key+"CLIENT_SECRET")) != "" ||
				strings.TrimSpace(os.Getenv(key+"CLIENT_CERTIFICATE")) != "" ||
				strings.TrimSpace(os.Getenv(key+"CLIENT_CERTIFICATE_THUMBPRINT")) != "" {
				continue // the operator set the credential directly; nothing to resolve
			}
			for _, cred := range []string{"CLIENT_SECRET", "CLIENT_CERTIFICATE"} {
				if ref := strings.TrimSpace(os.Getenv(key + cred + "_REF")); ref != "" {
					if value := s.resolveConnectorSecret(ref); value != "" {
						env = append(env, key+cred+"="+value)
					}
				}
			}
		}
		// Tenants an operator added in the Console (ADR-0172, amended): the tenant id,
		// client id and the credential — a client secret or a certificate — live
		// together in the vault bundle credentialsRef names. Render the three variables
		// the worker reads — the engine holds none of them, it only hands them to its
		// own supervised child at spawn.
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised entra worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindEntra || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// credential — the mail/AD collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two entra workers share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			// A bundle that does not resolve (no secret set yet, or malformed) is left out
			// rather than handed over half-filled: the worker then simply does not build
			// that tenant, and the Console shows the worker as configured-not-working
			// instead of a token failing mid-run.
			b, ok := entraBundleParse(s.resolveConnectorSecret(c.CredentialsRef))
			if !ok {
				continue
			}
			taken[envKey] = c.Name
			key := entraEnvPrefix + envKey + "_"
			env = append(env, key+"TENANT_ID="+b.TenantID, key+"CLIENT_ID="+b.ClientID)
			switch {
			case b.CertificateThumbprint != "":
				env = append(env, key+"CLIENT_CERTIFICATE_THUMBPRINT="+b.CertificateThumbprint)
			case b.Certificate != "":
				env = append(env, key+"CLIENT_CERTIFICATE="+b.Certificate)
			default:
				env = append(env, key+"CLIENT_SECRET="+b.ClientSecret)
			}
			if base := strings.TrimSpace(c.Endpoint); base != "" {
				env = append(env, key+"BASE_URL="+base) // a national cloud overrides the Graph base
			}
			addName(c.Name)
			fromStore = true
		}
	})
	// Only a store tenant needs CONNECTORS rendered: an operator who set it on the host
	// has it inherited by the child already, so rendering it there would be redundant.
	// When the store does contribute, render the union so an env-named tenant is not lost
	// to the override.
	if !fromStore {
		return env
	}
	return append(env, entraConnectorsEnv+"="+strings.Join(names, ","))
}

// entraBundle is the OAuth bundle an operator stores in the vault under an entra
// worker's credentialsRef: the tenant id, client id and one credential together, so
// the record itself holds no credential (ADR-0172). The credential is a client secret;
// or a certificate — the app's certificate and its private key as one PEM text; or the
// thumbprint of a certificate in the Windows certificate store of the host the worker
// runs on, whose key signs there and is never read (ADR-0172, amended). ok is false
// when the bundle is absent, missing a field, or carries more than one credential — the
// tenant is then left unconfigured rather than handed over half-filled or with the
// choice left to precedence.
type entraBundle struct {
	TenantID              string `json:"tenantId"`
	ClientID              string `json:"clientId"`
	ClientSecret          string `json:"clientSecret"`
	Certificate           string `json:"certificate"`
	CertificateThumbprint string `json:"certificateThumbprint"`
}

// certStoreSupported says whether a supervised Entra or SharePoint worker on this host
// has a certificate store to find a thumbprint in. Only Windows has one; elsewhere a
// thumbprint bundle is left out like any that does not resolve, because handing it over
// would make the worker refuse to start — for every tenant or instance it serves, not
// only this one. A variable so both answers are testable on one platform.
var certStoreSupported = certstore.Supported

// entraBundleParse parses a vault bundle value. An empty value, invalid JSON, a missing
// field, more than one credential, or a thumbprint on a host without a certificate store
// yield ok=false.
func entraBundleParse(raw string) (entraBundle, bool) {
	if strings.TrimSpace(raw) == "" {
		return entraBundle{}, false
	}
	var b entraBundle
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return entraBundle{}, false
	}
	if strings.TrimSpace(b.TenantID) == "" || strings.TrimSpace(b.ClientID) == "" {
		return entraBundle{}, false
	}
	b.Certificate = strings.TrimSpace(b.Certificate)
	b.CertificateThumbprint = strings.TrimSpace(b.CertificateThumbprint)
	credentials := 0
	for _, c := range []string{strings.TrimSpace(b.ClientSecret), b.Certificate, b.CertificateThumbprint} {
		if c != "" {
			credentials++
		}
	}
	if credentials != 1 {
		return entraBundle{}, false // none, or more than one
	}
	if b.CertificateThumbprint != "" && !certStoreSupported {
		return entraBundle{}, false
	}
	return b, true
}

// Environment a supervised Teams Phone worker reads its tenants from — the same names
// an operator sets by hand for an external worker (there is no private channel,
// ADR-0157).
const (
	teamsPhoneEnvPrefix     = "ATLAS_TEAMSPHONE_"
	teamsPhoneConnectorsEnv = teamsPhoneEnvPrefix + "CONNECTORS"
)

// teamsPhoneWorkerEnv renders the tenants an operator added in the Console as the
// environment a supervised Teams Phone worker builds them from: per tenant the tenant
// id, the client id, and either the certificate PEM or the thumbprint of a certificate
// in the worker host's store — the bundle behind the record's credentialsRef, which the
// engine reads out of the vault and hands only to its own supervised child at spawn.
//
// It is entraWorkerEnv without the host-set reference bridge: a tenant an operator sets
// directly on the host is inherited by the child as it is, and only a Console tenant
// needs rendering. Re-rendered on every spawn and refresh, so a tenant added or a
// certificate rotated in the Console reaches the worker without a restart. It reads the
// vault, so it runs on the run-loop goroutine (invariant I3), its owner.
func (s *Server) teamsPhoneWorkerEnv() []string {
	var env []string
	names := splitConnectorList(os.Getenv(teamsPhoneConnectorsEnv))
	seen := map[string]bool{}
	for _, n := range names {
		seen[n] = true
	}
	var fromStore bool
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised teamsphone worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindTeamsPhone || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// app — the mail/Entra collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two teamsphone workers share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			// A bundle that does not resolve is left out rather than handed over
			// half-filled: the worker then simply does not build that tenant.
			b, ok := teamsPhoneBundleParse(s.resolveConnectorSecret(c.CredentialsRef))
			if !ok {
				continue
			}
			taken[envKey] = c.Name
			key := teamsPhoneEnvPrefix + envKey + "_"
			env = append(env, key+"TENANT_ID="+b.TenantID, key+"CLIENT_ID="+b.ClientID)
			if b.Certificate != "" {
				env = append(env, key+"CERTIFICATE="+b.Certificate)
			} else {
				env = append(env, key+"CERTIFICATE_THUMBPRINT="+b.CertificateThumbprint)
			}
			if !seen[c.Name] {
				seen[c.Name] = true
				names = append(names, c.Name)
			}
			fromStore = true
		}
	})
	if !fromStore {
		return env
	}
	return append(env, teamsPhoneConnectorsEnv+"="+strings.Join(names, ","))
}

// teamsPhoneBundle is the bundle an operator stores in the vault under a teamsphone
// worker's credentialsRef: the tenant id, the app's client id and one way to its
// certificate — the certificate and its key as one PEM text, or the thumbprint of a
// certificate already in the worker host's store. ok is false when the bundle is
// absent, missing a field, or names both.
type teamsPhoneBundle struct {
	TenantID              string `json:"tenantId"`
	ClientID              string `json:"clientId"`
	Certificate           string `json:"certificate"`
	CertificateThumbprint string `json:"certificateThumbprint"`
}

func teamsPhoneBundleParse(raw string) (teamsPhoneBundle, bool) {
	if strings.TrimSpace(raw) == "" {
		return teamsPhoneBundle{}, false
	}
	var b teamsPhoneBundle
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return teamsPhoneBundle{}, false
	}
	b.TenantID, b.ClientID = strings.TrimSpace(b.TenantID), strings.TrimSpace(b.ClientID)
	b.Certificate, b.CertificateThumbprint = strings.TrimSpace(b.Certificate), strings.TrimSpace(b.CertificateThumbprint)
	if b.TenantID == "" || b.ClientID == "" {
		return teamsPhoneBundle{}, false
	}
	if (b.Certificate != "") == (b.CertificateThumbprint != "") {
		return teamsPhoneBundle{}, false // neither, or both
	}
	return b, true
}

// Environment a supervised Remedy worker reads its AR System instances from — the
// same names an operator sets by hand for an external worker (there is no private
// channel, ADR-0157). remedyEnvPrefix matches the worker's own constant of the same
// name; TestSupervisedRemedyEnvUsesTheWorkersOwnNames holds the two together.
// Environment a supervised clio worker reads its event stores from — the same names
// an operator sets by hand for an external worker (there is no private channel,
// ADR-0157). clioEnvPrefix matches the worker's own constant of the same name;
// TestSupervisedClioEnvUsesTheWorkersOwnNames holds the two together.
const (
	clioEnvPrefix     = "ATLAS_CLIO_"
	clioConnectorsEnv = clioEnvPrefix + "CONNECTORS"
)

// clioWorkerEnv renders this server's clio connectors as the environment a supervised
// worker builds the identical clients from: each instance's base endpoint and, where
// one is configured, the bearer token behind its credentialsRef.
//
// It is Remedy's story with an event store in place of an ITSM instance
// (ADR-0036/0168). One difference is deliberate: a connector with no token is still
// rendered. clio may be reached without one — a store an operator runs beside Atlas —
// and dropping such a connector would leave a working instance unserved, where Remedy
// without a password is simply not configured.
//
// A connector an operator configured on the host is left untouched and kept in the
// rendered list: the child inherits ATLAS_CLIO_<NAME>_* already, and dropping its name
// would let a store connector silently take the whole list away from it.
//
// It reads the connector store and the vault, so it runs on the run-loop goroutine
// (their owner, invariant I3), like buildClioClients does.
func (s *Server) clioWorkerEnv() []string {
	var (
		env       []string
		names     []string
		fromStore bool // a store connector contributed a name; only then must CONNECTORS be rendered
	)
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	// Stores an operator set directly on the host: inherited by the child as they are,
	// so nothing is rendered for them — they are only kept in the list below.
	for _, name := range splitConnectorList(os.Getenv(clioConnectorsEnv)) {
		addName(name)
	}
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the connector store for a supervised clio worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindClio || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// token — the mail/remedy collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two clio connectors share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			endpoint := strings.TrimSpace(c.Endpoint)
			if endpoint == "" {
				// Nothing to reach: left out rather than handed over half-filled, so the
				// worker starts and the Console shows the connector as configured-not-working.
				continue
			}
			taken[envKey] = c.Name
			key := clioEnvPrefix + envKey + "_"
			env = append(env, key+"ENDPOINT="+endpoint)
			if token := strings.TrimSpace(s.resolveConnectorSecret(c.CredentialsRef)); token != "" {
				env = append(env, key+"TOKEN="+token)
			}
			addName(c.Name)
			fromStore = true
		}
	})
	// Only a store connector needs CONNECTORS rendered: an operator who set it on the
	// host has it inherited by the child already. When the store does contribute,
	// render the union so a host-named store is not lost to the override.
	if !fromStore {
		return nil
	}
	return append(env, clioConnectorsEnv+"="+strings.Join(names, ","))
}

const (
	temisEnvPrefix     = "ATLAS_TEMIS_"
	temisConnectorsEnv = temisEnvPrefix + "CONNECTORS"
)

// temisWorkerEnv renders the decision services a supervised temis worker needs
// (ADR-0233, slice 7). It is clioWorkerEnv's shape with a decision service in place
// of an event store: the endpoint is a connector record and the token a vault
// reference behind it, neither of which a supervised worker can read.
//
// A service with no token is still handed over, for clio's reason rather than
// Remedy's: a decision service run beside Atlas may be reachable without one, and
// dropping it would leave a working installation unserved.
//
// It reads the connector store and the vault, so it runs on the run-loop goroutine
// (invariant I3), like buildTemisClients does.
func (s *Server) temisWorkerEnv() []string {
	var (
		env       []string
		names     []string
		fromStore bool
	)
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	// Services an operator set directly on the host: inherited by the child as they
	// are, so nothing is rendered for them — they are only kept in the list below.
	for _, name := range splitConnectorList(os.Getenv(temisConnectorsEnv)) {
		addName(name)
	}
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the connector store for a supervised temis worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindTemis || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two temis services share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			endpoint := strings.TrimSpace(c.Endpoint)
			if endpoint == "" {
				// Nothing to reach: left out rather than handed over half-filled, so
				// the worker starts and the Console shows it as configured-not-working.
				continue
			}
			taken[envKey] = c.Name
			key := temisEnvPrefix + envKey + "_"
			env = append(env, key+"URL="+endpoint)
			if token := strings.TrimSpace(s.resolveConnectorSecret(c.CredentialsRef)); token != "" {
				env = append(env, key+"TOKEN="+token)
			}
			addName(c.Name)
			fromStore = true
		}
	})
	if !fromStore {
		return nil
	}
	return append(env, temisConnectorsEnv+"="+strings.Join(names, ","))
}

const (
	remedyEnvPrefix     = "ATLAS_REMEDY_"
	remedyConnectorsEnv = remedyEnvPrefix + "CONNECTORS"
)

// remedyWorkerEnv renders this server's Remedy workers as the environment a
// supervised worker builds the identical clients from: the AR System base URL and the
// {username,password} bundle behind each worker's credentialsRef.
//
// It is mail's story with an ITSM instance in place of a mailbox (ADR-0106/0168). The
// base URL and the service account live in the worker store and the vault, which a
// supervised worker can read no more than it can read the engine's memory — so
// offloading Remedy without this would hand every Remedy task to a worker with no
// instance to file against.
//
// A worker an operator configured on the host is left untouched and kept in the
// rendered list: the child inherits ATLAS_REMEDY_<NAME>_* already, and dropping its
// name would let a store worker silently take the whole list away from it.
//
// It reads the worker store and the vault, so it runs on the run-loop goroutine
// (their owner, invariant I3), like buildRemedyClients does.
func (s *Server) remedyWorkerEnv() []string {
	var (
		env       []string
		names     []string
		fromStore bool // a store worker contributed a name; only then must CONNECTORS be rendered
	)
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	// Instances an operator set directly on the host: inherited by the child as they
	// are, so nothing is rendered for them — they are only kept in the list below.
	for _, name := range splitConnectorList(os.Getenv(remedyConnectorsEnv)) {
		addName(name)
	}
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised remedy worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindRemedy || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// credential — the mail/entra collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two remedy workers share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			endpoint := strings.TrimSpace(c.Endpoint)
			creds, ok := remedyBundleParse(s.resolveConnectorSecret(c.CredentialsRef))
			// A worker with no endpoint, or whose bundle does not resolve (no secret
			// set yet, or malformed), is left out rather than handed over half-filled:
			// the worker then refuses at startup on a *named* instance missing a field,
			// which would take down every other kind it serves. Left out, it simply is
			// not served, and the Console shows the worker as configured-not-working.
			if endpoint == "" || !ok {
				continue
			}
			taken[envKey] = c.Name
			key := remedyEnvPrefix + envKey + "_"
			env = append(env,
				key+"ENDPOINT="+endpoint,
				key+"USERNAME="+creds.Username,
				key+"PASSWORD="+creds.Password)
			addName(c.Name)
			fromStore = true
		}
	})
	// Only a store worker needs CONNECTORS rendered: an operator who set it on the
	// host has it inherited by the child already. When the store does contribute,
	// render the union so a host-named instance is not lost to the override.
	if !fromStore {
		return nil
	}
	return append(env, remedyConnectorsEnv+"="+strings.Join(names, ","))
}

// remedyBundleParse parses the vault bundle a remedy worker's credentialsRef names
// (ADR-0106): the AR System username and password together, so the record itself holds
// no credential. ok is false when the bundle is absent, invalid JSON, or missing a
// field — the instance is then left unconfigured rather than handed over half-filled,
// because an AR System login needs both halves.
func remedyBundleParse(raw string) (remedyCredentials, bool) {
	if strings.TrimSpace(raw) == "" {
		return remedyCredentials{}, false
	}
	var c remedyCredentials
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return remedyCredentials{}, false
	}
	if strings.TrimSpace(c.Username) == "" || strings.TrimSpace(c.Password) == "" {
		return remedyCredentials{}, false
	}
	return c, true
}

// Environment a supervised SharePoint worker reads its instances from — the same
// names an operator sets by hand for an external worker (there is no private channel,
// ADR-0157). sharepointEnvPrefix matches the worker's own constant of the same name;
// TestSupervisedSharePointEnvUsesTheWorkersOwnNames holds the two together.
const (
	sharepointEnvPrefix     = "ATLAS_SHAREPOINT_"
	sharepointConnectorsEnv = sharepointEnvPrefix + "CONNECTORS"
	// sharepointMockURLEnv is where a worker forwards the operations of a mockup
	// Worker (ATLAS_SHAREPOINT_<NAME>_MOCK=1): this server's site for it, over the API
	// (ADR-0484).
	sharepointMockURLEnv = sharepointEnvPrefix + "MOCK_URL"
)

// sharepointWorkerEnv renders this server's SharePoint instances as the environment a
// supervised worker builds the identical clients from (ADR-0233, slice 5).
//
// It is jiraWorkerEnv's story with a document library in place of an issue tracker
// (ADR-0141/0168): the Graph endpoint and the OAuth bundle live in the worker store
// and the vault, which a supervised worker can read no more than it can read the
// engine's memory — so offloading SharePoint without this would hand every task to a
// worker with no site to create items in.
//
// One difference from Jira is deliberate: the credential is handed over as the *whole
// bundle*, one opaque value, rather than field by field. The bundle has no public half
// worth splitting — tenant and client ids sit in the same vault secret as the client
// secret and the refresh token — and splitting it would mean this function deciding
// the grant's shape a second time, where getting it wrong yields a worker that fails
// every job. sharepoint.NewProviderClient parses and validates it on the far side, as
// it already does here. It is the SQL kinds' arrangement (ADR-0188) for the SQL kinds'
// reason.
//
// A worker an operator configured on the host is left untouched and kept in the
// rendered list: the child inherits ATLAS_SHAREPOINT_<NAME>_* already, and dropping
// its name would let a store instance silently take the whole list away from it.
//
// It reads the worker store and the vault, so it runs on the run-loop goroutine
// (their owner, invariant I3), like buildSharePointClients does.
func (s *Server) sharepointWorkerEnv() []string {
	var (
		env       []string
		names     []string
		fromStore bool // a store instance contributed a name; only then must CONNECTORS be rendered
		brokered  bool // a delegated Worker is among them; only then is the broker key handed over
		mocked    bool // a mockup is among them; only then is the mockup's address handed over
	)
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	// Instances an operator set directly on the host: inherited by the child as they
	// are, so nothing is rendered for them — they are only kept in the list below.
	for _, name := range splitConnectorList(os.Getenv(sharepointConnectorsEnv)) {
		addName(name)
	}
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised sharepoint worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindSharePoint || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// credential — the mail/jira collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two sharepoint workers share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			// A mockup has no endpoint and no credential: the child is told only that it
			// is one, and forwards each operation to this server's site for it
			// (ADR-0484). Without an address to forward to it
			// could only refuse the Worker at startup, taking the other instances it
			// serves down with it, so then it is left out and its tasks wait here.
			if c.Provider == sharepoint.MockProvider {
				if s.superviseURL == "" {
					continue
				}
				taken[envKey] = c.Name
				env = append(env, sharepointEnvPrefix+envKey+"_MOCK=1")
				addName(c.Name)
				fromStore, mocked = true, true
				continue
			}
			// A delegated Worker's credential is brokered per authorized job and never
			// handed over whole (ADR-0475 §4): the child
			// learns only where the Graph is and that it must ask for a token, so a
			// compromised child holds no refresh token and no app secret for it.
			if c.Identity != nil && authz.IsDelegated(c.Identity.Mode) {
				taken[envKey] = c.Name
				key := sharepointEnvPrefix + envKey + "_"
				if endpoint := strings.TrimSpace(c.Endpoint); endpoint != "" {
					env = append(env, key+"ENDPOINT="+endpoint)
				}
				env = append(env, key+"BROKERED=1")
				addName(c.Name)
				fromStore, brokered = true, true
				continue
			}
			bundle := strings.TrimSpace(s.resolveConnectorSecret(c.CredentialsRef))
			// An instance whose bundle does not resolve — no secret set yet — is left
			// out rather than handed over empty: the worker refuses at startup on a
			// *named* instance it cannot build, which would take down every other kind
			// it serves. Left out, it is simply not served, and the Console shows it as
			// configured-not-working.
			if bundle == "" {
				continue
			}
			// A certificate named by its thumbprint on a host without a certificate store
			// is left out for the same reason, as an Entra tenant's is (entraBundleParse):
			// the worker could only refuse it. buildSharePointClients reports why, so the
			// Console shows the instance as configured-not-working (ADR-0141, amended).
			if sharepoint.CertificateThumbprint(bundle) != "" && !certStoreSupported {
				continue
			}
			taken[envKey] = c.Name
			key := sharepointEnvPrefix + envKey + "_"
			// The endpoint is optional: blank means the Graph default, which is what
			// buildSharePointClients passes too, so a record without one builds the
			// same client on both sides.
			if endpoint := strings.TrimSpace(c.Endpoint); endpoint != "" {
				env = append(env, key+"ENDPOINT="+endpoint)
			}
			env = append(env, key+"CREDENTIALS="+bundle)
			addName(c.Name)
			fromStore = true
		}
	})
	// Only a store instance needs CONNECTORS rendered: an operator who set it on the
	// host has it inherited by the child already. When the store does contribute,
	// render the union so a host-named instance is not lost to the override.
	if !fromStore {
		return nil
	}
	// The broker key goes only to the process serving a delegated Worker: with it, and
	// only with it, that process is handed a person's token (handleAuthorizeJob).
	if brokered && s.brokerKey != "" {
		env = append(env, brokerKeyEnv+"="+s.brokerKey)
	}
	if mocked {
		env = append(env, sharepointMockURLEnv+"="+strings.TrimRight(s.superviseURL, "/")+"/api/v1/sharepoint/mock-sites")
	}
	return append(env, sharepointConnectorsEnv+"="+strings.Join(names, ","))
}

// Environment a supervised Google Sheets worker reads its identities from — the same
// names an operator sets by hand for an external worker (there is no private channel,
// ADR-0157). googleSheetsEnvPrefix matches the worker's own constant of the same name;
// TestSupervisedGoogleSheetsEnvUsesTheWorkersOwnNames holds the two together.
const (
	googleSheetsEnvPrefix     = "ATLAS_GOOGLESHEETS_"
	googleSheetsConnectorsEnv = googleSheetsEnvPrefix + "CONNECTORS"
)

// googleSheetsWorkerEnv renders this server's Google identities as the environment a
// supervised worker builds the identical clients from.
//
// It is sharepointWorkerEnv's story with a spreadsheet in place of a document library:
// the credential lives in the vault behind each Worker's credentialsRef, which a
// supervised worker can read no more than it can read the engine's memory — so
// offloading Google Sheets without this would hand every task to a worker with no
// identity to act as.
//
// The credential is handed over as the *whole bundle*, one opaque value, for
// SharePoint's reason: the bundle has no public half worth splitting — the service
// account's address sits in the same vault secret as its private key — and splitting
// it would mean deciding the grant's shape a second time here, where getting it wrong
// yields a worker that fails every job. googlesheets.NewProviderClient parses and
// validates it on the far side, as it already does here.
//
// A worker an operator configured on the host is left untouched and kept in the
// rendered list: the child inherits ATLAS_GOOGLESHEETS_<NAME>_* already, and dropping
// its name would let a store instance silently take the whole list away from it.
//
// It reads the worker store and the vault, so it runs on the run-loop goroutine
// (their owner, invariant I3), like buildGoogleSheetsClients does.
func (s *Server) googleSheetsWorkerEnv() []string {
	var (
		env       []string
		names     []string
		fromStore bool // a store instance contributed a name; only then must CONNECTORS be rendered
	)
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	// Identities an operator set directly on the host: inherited by the child as they
	// are, so nothing is rendered for them — they are only kept in the list below.
	for _, name := range splitConnectorList(os.Getenv(googleSheetsConnectorsEnv)) {
		addName(name)
	}
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised google sheets worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindGoogleSheets || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// credential — the mail/jira collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two google sheets workers share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			bundle := strings.TrimSpace(s.resolveConnectorSecret(c.CredentialsRef))
			// An identity whose bundle does not resolve — no secret set yet — is left
			// out rather than handed over empty: the worker refuses at startup on a
			// *named* identity it cannot build, which would take down every other kind
			// it serves. Left out, it is simply not served, and the Console shows it as
			// configured-not-working.
			if bundle == "" {
				continue
			}
			taken[envKey] = c.Name
			key := googleSheetsEnvPrefix + envKey + "_"
			// The endpoint is optional: blank means Google's own API bases, which is
			// what buildGoogleSheetsClients passes too, so a record without one builds
			// the same client on both sides.
			if endpoint := strings.TrimSpace(c.Endpoint); endpoint != "" {
				env = append(env, key+"ENDPOINT="+endpoint)
			}
			env = append(env, key+"CREDENTIALS="+bundle)
			addName(c.Name)
			fromStore = true
		}
	})
	// Only a store identity needs CONNECTORS rendered: an operator who set it on the
	// host has it inherited by the child already. When the store does contribute,
	// render the union so a host-named identity is not lost to the override.
	if !fromStore {
		return nil
	}
	return append(env, googleSheetsConnectorsEnv+"="+strings.Join(names, ","))
}

// Environment a supervised Discord worker reads its bot identities from — the same
// names an operator sets by hand for an external worker (there is no private channel,
// ADR-0157). discordEnvPrefix matches the worker's own constant of the same name;
// TestSupervisedDiscordEnvUsesTheWorkersOwnNames holds the two together.
const (
	discordEnvPrefix     = "ATLAS_DISCORD_"
	discordConnectorsEnv = discordEnvPrefix + "CONNECTORS"
)

// discordWorkerEnv renders the bot tokens a supervised Discord worker needs out of the
// vault, one variable per Worker the store holds.
//
// It is Google Sheets' shape with a chat platform in place of a spreadsheet API: the
// credential is the whole configuration, and the endpoint is an optional override
// rather than a per-tenant address, so a record carrying only a credentialsRef is
// complete. The token is handed over as the bare value the worker's own
// ATLAS_DISCORD_<NAME>_TOKEN takes — there is one field, so there is no bundle shape to
// decide twice.
//
// A worker an operator configured on the host is left untouched and kept in the
// rendered list: the child inherits ATLAS_DISCORD_<NAME>_* already, and dropping its
// name would let a store instance silently take the whole list away from it.
//
// It reads the worker store and the vault, so it runs on the run-loop goroutine (their
// owner, invariant I3), like buildDiscordClients does.
func (s *Server) discordWorkerEnv() []string {
	var (
		env       []string
		names     []string
		fromStore bool // a store instance contributed a name; only then must CONNECTORS be rendered
	)
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	// Identities an operator set directly on the host: inherited by the child as they
	// are, so nothing is rendered for them — they are only kept in the list below.
	for _, name := range splitConnectorList(os.Getenv(discordConnectorsEnv)) {
		addName(name)
	}
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised discord worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindDiscord || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// token — the mail/jira collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two discord workers share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			token, ok := discordBundleParse(s.resolveConnectorSecret(c.CredentialsRef))
			// A Worker whose bundle does not resolve — no secret set yet, or no
			// botToken in it — is left out rather than handed over empty: the worker
			// refuses at startup on a *named* identity it cannot build, which would
			// take down every other kind it serves. Left out, it is simply not served,
			// and the Console shows it as configured-not-working.
			if !ok {
				continue
			}
			taken[envKey] = c.Name
			key := discordEnvPrefix + envKey + "_"
			// The endpoint is optional: blank means Discord's own API base, which is
			// what buildDiscordClients passes too, so a record without one builds the
			// same client on both sides.
			if endpoint := strings.TrimSpace(c.Endpoint); endpoint != "" {
				env = append(env, key+"URL="+endpoint)
			}
			env = append(env, key+"TOKEN="+token)
			addName(c.Name)
			fromStore = true
		}
	})
	// Only a store identity needs CONNECTORS rendered: an operator who set it on the
	// host has it inherited by the child already. When the store does contribute,
	// render the union so a host-named identity is not lost to the override.
	if !fromStore {
		return nil
	}
	return append(env, discordConnectorsEnv+"="+strings.Join(names, ","))
}

// discordBundleParse reads a Discord Worker's vault bundle and answers with the bare
// token, or false when the bundle is absent, malformed or carries no usable botToken.
//
// The reading itself is connector/discord's, not a second copy of it: a supervised
// worker must be handed exactly what the engine would have built its client from, and
// the scheme-prefix rule in particular is too easy to restate differently. What stays
// here is only the shape this caller wants — a value and "is it usable" — because a
// worker with no credential is skipped rather than reported (see the callers above).
func discordBundleParse(raw string) (string, bool) {
	token, err := discord.TokenFromBundle(raw)
	if err != nil {
		return "", false
	}
	return token, true
}

// Environment a supervised S3 worker reads its object-store identities from — the same
// names an operator sets by hand for an external worker (there is no private channel,
// ADR-0157). s3EnvPrefix matches the worker's own constant of the same name;
// TestSupervisedS3EnvUsesTheWorkersOwnNames holds the two together.
const (
	s3EnvPrefix     = "ATLAS_S3_"
	s3ConnectorsEnv = s3EnvPrefix + "CONNECTORS"
)

// s3WorkerEnv renders the access keys a supervised S3 worker needs out of the vault, one
// set of variables per Worker the store holds.
//
// The credential arrives as *the whole bundle*, one opaque JSON value, rather than as one
// variable per field — Google Sheets' and the SQL kinds' arrangement, chosen for their
// reason: [s3.CredentialsFromBundle] parses it, insists on the region and reports what is
// missing, exactly as it does in the engine, so a worker cannot end up with a different
// reading of the same JSON. The endpoint travels as its own variable because it is not
// secret and because it is the one piece of an S3 Worker's configuration an operator
// changes without reissuing a key.
//
// A Worker an operator configured on the host is left untouched and kept in the rendered
// list: the child inherits ATLAS_S3_<NAME>_* already, and dropping its name would let a
// store instance silently take the whole list away from it.
//
// It reads the Worker store and the vault, so it runs on the run-loop goroutine (their
// owner, invariant I3), like buildS3Clients does.
func (s *Server) s3WorkerEnv() []string {
	var (
		env       []string
		names     []string
		fromStore bool // a store instance contributed a name; only then must CONNECTORS be rendered
	)
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	// Identities an operator set directly on the host: inherited by the child as they
	// are, so nothing is rendered for them — they are only kept in the list below.
	for _, name := range splitConnectorList(os.Getenv(s3ConnectorsEnv)) {
		addName(name)
	}
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised s3 worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindS3 || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// key — the mail/jira collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two s3 workers share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			bundle := s.resolveConnectorSecret(c.CredentialsRef)
			// A Worker whose bundle does not resolve — no secret set yet, or no region in
			// it — is left out rather than handed over empty: the worker refuses at
			// startup on a *named* identity it cannot build, which would take down every
			// other kind it serves. Left out, it is simply not served, and the Console
			// shows it as configured-not-working.
			if !s3BundleUsable(bundle) {
				continue
			}
			taken[envKey] = c.Name
			env = append(env, s3IdentityEnv(envKey, c, bundle)...)
			addName(c.Name)
			fromStore = true
		}
	})
	// Only a store identity needs CONNECTORS rendered: an operator who set it on the host
	// has it inherited by the child already. When the store does contribute, render the
	// union so a host-named identity is not lost to the override.
	if !fromStore {
		return nil
	}
	return append(env, s3ConnectorsEnv+"="+strings.Join(names, ","))
}

// s3IdentityEnv is one S3 Worker's identity as the variables a worker reads it from:
// the same for the s3 kind's own worker and for a mail worker exporting into it, so
// both build the identical client.
func s3IdentityEnv(envKey string, c connector, bundle string) []string {
	key := s3EnvPrefix + envKey + "_"
	var env []string
	// The endpoint is optional: blank means AWS at the bundle's region, which is what
	// buildS3Clients passes too, so a record without one builds the same client on
	// both sides.
	if endpoint := strings.TrimSpace(c.Endpoint); endpoint != "" {
		env = append(env, key+"URL="+endpoint)
	}
	return append(env, key+"CREDENTIALS="+bundle)
}

// s3BundleUsable reports whether an S3 Worker's vault bundle builds an identity at all.
//
// The reading itself is connector/s3's, not a second copy of it: a supervised worker must
// be handed exactly what the engine would have built its client from, and the region rule
// in particular is too easy to restate differently. What stays here is only the shape this
// caller wants — usable or not — because a Worker with no credential is skipped rather
// than reported (see the caller above).
func s3BundleUsable(raw string) bool {
	_, _, _, _, err := s3.CredentialsFromBundle(raw)
	return err == nil
}

// Environment a supervised Jira worker reads its sites from — the same names an
// operator sets by hand for an external worker (there is no private channel, ADR-0157).
// jiraEnvPrefix matches the worker's own constant of the same name;
// TestSupervisedJiraEnvUsesTheWorkersOwnNames holds the two together.
const (
	jiraEnvPrefix     = "ATLAS_JIRA_"
	jiraConnectorsEnv = jiraEnvPrefix + "CONNECTORS"
)

// jiraWorkerEnv renders this server's Jira workers as the environment a supervised
// worker builds the identical clients from: the site URL and, out of the vault bundle
// behind each worker's credentialsRef, either the Cloud {email, apiToken} pair or a
// Data Center personal access token.
//
// It is Remedy's story with an issue tracker in place of an AR System (ADR-0201/0168).
// The site URL and the credential live in the worker store and the vault, which a
// supervised worker can read no more than it can read the engine's memory — so
// offloading Jira without this would hand every Jira task to a worker with no site to
// file against.
//
// Exactly one credential shape is rendered per worker, chosen the way
// jira.NewProviderClient chooses it, so the supervised worker cannot end up talking to
// a product the engine thinks it is not: the shape decides the authentication scheme,
// how an assignee is addressed, and which search endpoint is used.
//
// A worker an operator configured on the host is left untouched and kept in the
// rendered list: the child inherits ATLAS_JIRA_<NAME>_* already, and dropping its name
// would let a store worker silently take the whole list away from it.
//
// It reads the worker store and the vault, so it runs on the run-loop goroutine
// (their owner, invariant I3), like buildJiraClients does.
func (s *Server) jiraWorkerEnv() []string {
	var (
		env       []string
		names     []string
		fromStore bool // a store worker contributed a name; only then must CONNECTORS be rendered
	)
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	// Instances an operator set directly on the host: inherited by the child as they
	// are, so nothing is rendered for them — they are only kept in the list below.
	for _, name := range splitConnectorList(os.Getenv(jiraConnectorsEnv)) {
		addName(name)
	}
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised jira worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindJira || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// credential — the mail/entra collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two jira workers share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			endpoint := strings.TrimSpace(c.Endpoint)
			creds, ok := jiraBundleParse(s.resolveConnectorSecret(c.CredentialsRef))
			// A worker with no site, or whose bundle does not resolve (no secret set
			// yet, or neither shape), is left out rather than handed over half-filled:
			// the worker then refuses at startup on a *named* instance missing a field,
			// which would take down every other kind it serves. Left out, it simply is
			// not served, and the Console shows the worker as configured-not-working.
			if endpoint == "" || !ok {
				continue
			}
			taken[envKey] = c.Name
			key := jiraEnvPrefix + envKey + "_"
			env = append(env, key+"URL="+endpoint)
			if creds.Token != "" {
				env = append(env, key+"TOKEN="+creds.Token)
			} else {
				env = append(env, key+"EMAIL="+creds.Email, key+"API_TOKEN="+creds.APIToken)
			}
			addName(c.Name)
			fromStore = true
		}
	})
	// Only a store worker needs CONNECTORS rendered: an operator who set it on the
	// host has it inherited by the child already. When the store does contribute,
	// render the union so a host-named instance is not lost to the override.
	if !fromStore {
		return nil
	}
	return append(env, jiraConnectorsEnv+"="+strings.Join(names, ","))
}

// jiraBundleParse parses the vault bundle a jira worker's credentialsRef names
// (ADR-0201) and returns it reduced to the one shape that will be used. The precedence
// is jira.NewProviderClient's — a Data Center token wins over a Cloud pair — so a
// supervised worker is handed the same product the engine would have talked to rather
// than a second guess at it. ok is false when the bundle is absent, invalid JSON, or
// neither shape.
func jiraBundleParse(raw string) (jiraCredentials, bool) {
	if strings.TrimSpace(raw) == "" {
		return jiraCredentials{}, false
	}
	var c jiraCredentials
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return jiraCredentials{}, false
	}
	switch {
	case strings.TrimSpace(c.Token) != "":
		return jiraCredentials{Token: strings.TrimSpace(c.Token)}, true
	case strings.TrimSpace(c.Email) != "" && strings.TrimSpace(c.APIToken) != "":
		return jiraCredentials{Email: strings.TrimSpace(c.Email), APIToken: strings.TrimSpace(c.APIToken)}, true
	default:
		return jiraCredentials{}, false
	}
}

// adDirectoryEnvLocked renders the Console-configured AD directories a supervised
// worker builds its registry from: ATLAS_AD_CONNECTORS naming them, and per name an
// ATLAS_AD_<NAME>_URL, _BIND_DN and _PASSWORD out of the record and the vault bundle.
//
// "Locked" because it reads the worker store and the vault and must run on the run
// loop; its caller is already inside s.do, so it does not open a second one.
func (s *Server) adDirectoryEnvLocked() []string {
	recs, err := s.connectors.LoadAll()
	if err != nil {
		logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised ad worker",
			slog.String("error", err.Error()))
		return nil
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
	var (
		env   []string
		names []string
	)
	taken := map[string]string{}
	for _, c := range recs {
		if c.Kind != connectorKindAD || !c.Enabled {
			continue
		}
		envKey := connectorEnvKey(c.Name)
		if envKey == "" {
			continue
		}
		// Two names folding to one variable would give one directory the other's
		// service account — the mail/entra/remedy collision, left out for the reason
		// they are, and worse here: the credential opens a forest.
		if first, dup := taken[envKey]; dup {
			logging.Warn(logging.WorkerSupervisorFailed,
				"two active directory workers share one environment name; the second is not handed to the supervised worker",
				slog.String("connector", c.Name), slog.String("collidesWith", first))
			continue
		}
		url := strings.TrimSpace(c.Endpoint)
		creds, ok := adBundleParse(s.resolveConnectorSecret(c.CredentialsRef))
		// A directory with no URL, or whose bundle does not resolve yet, is left out
		// whole rather than handed over half-filled: the worker refuses to start on a
		// *named* directory missing a field, which would take down every other kind it
		// serves. Left out, it is simply not served, and the Console shows the record as
		// configured-not-working.
		if url == "" || !ok {
			continue
		}
		taken[envKey] = c.Name
		key := adDirEnvPrefix + envKey + "_"
		env = append(env,
			key+"URL="+url,
			key+"BIND_DN="+creds.BindDN,
			key+"PASSWORD="+creds.Password)
		names = append(names, c.Name)
	}
	if len(names) == 0 {
		return nil
	}
	return append(env, adConnectorsEnv+"="+strings.Join(names, ","))
}

// adCredentials is the vault bundle an AD worker's credentialsRef names: the
// service account's DN and its password together, so the record holds neither
// (ADR-0041 / I6). Both halves are required — a bind DN with no password is an
// *anonymous* bind to Active Directory, which succeeds and then fails on permissions
// somewhere far from the cause.
type adCredentials struct {
	BindDN   string `json:"bindDN"`
	Password string `json:"password"`
}

// adBundleParse parses that bundle. ok is false when it is absent, invalid JSON, or
// missing a field.
func adBundleParse(raw string) (adCredentials, bool) {
	if strings.TrimSpace(raw) == "" {
		return adCredentials{}, false
	}
	var c adCredentials
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return adCredentials{}, false
	}
	if strings.TrimSpace(c.BindDN) == "" || strings.TrimSpace(c.Password) == "" {
		return adCredentials{}, false
	}
	return c, true
}

// splitConnectorList splits a comma-separated connector-names value, trimming spaces
// and dropping empties — the same shape the worker's own splitAndTrim produces.
func splitConnectorList(v string) []string {
	var out []string
	for _, part := range strings.Split(v, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// workerTokenEnv is the credential a supervised worker authenticates to this server
// with, when this server requires one.
//
// Without it a supervised worker under --auth is refused at every poll — it holds no
// token, and the job pull is authenticated like every other endpoint. That was a
// hole nobody fell into while offloading was opt-in; making it the default turned it
// into "Atlas starts a worker that cannot do anything" on every authenticated
// server, which is the worst kind of default.
//
// It is this server's own internal token (ADR-0049). The MCP adapter used to share
// it and no longer does — it forwards its caller's credential instead — so a
// supervised worker is now the only holder. That is the right credential for the
// same reason the mail
// configuration is: a supervised worker is this process's own child on this host,
// not a third party, and the token reaches it through its environment rather than
// argv. The principal it resolves to is deliberately not an admin, and a job is
// attributed to the worker's --id rather than to the principal, so the Workers view
// still says which worker did what.
//
// An operator who set ATLAS_TOKEN themselves keeps it: workerTokenEnv renders that
// value explicitly, which lets the script worker avoid inheriting the rest of the
// server environment. **That value must be one this server accepts** — an API token,
// ideally scoped `worker`
// (ADR-0194). It could not be, until API tokens existed: the supervisor
// honoured the variable while principalFor compared a bearer only against the
// internal token, so setting it handed every supervised worker a credential that was
// refused at every poll. checkWorkerTokenEnv says so at startup now, rather than
// leaving it to be discovered one failing job at a time.
// checkWorkerTokenEnv warns when an operator has set ATLAS_TOKEN to something this
// server will not accept. It runs at startup, after the token index is loaded, and
// changes nothing: the operator's choice is still honoured, because overriding it
// silently is what the comment above rejects. What it removes is the silence.
//
// Only the API-token index is consulted, not the internal token: the internal one
// is never served over any endpoint, so an operator cannot have obtained it and a
// match would mean something has gone wrong elsewhere.
func (s *Server) checkWorkerTokenEnv() {
	if !s.authEnabled {
		return
	}
	tok := strings.TrimSpace(os.Getenv("ATLAS_TOKEN"))
	if tok == "" {
		return
	}
	if _, ok := s.apiTokens.match(tok, time.Now().Unix()); ok {
		return
	}
	logging.Warn(logging.AuthWorkerTokenUnknown,
		"ATLAS_TOKEN is set to a value this server does not accept, and supervised workers "+
			"are given it instead of this server's own token — they will be refused at every "+
			"poll. Mint an API token with scope \"worker\" and set ATLAS_TOKEN to that, or "+
			"unset it and let the server hand its workers their credential")
}

func (s *Server) workerTokenEnv() []string {
	if !s.authEnabled || s.internalToken == "" {
		return nil
	}
	if token := strings.TrimSpace(os.Getenv("ATLAS_TOKEN")); token != "" {
		return []string{"ATLAS_TOKEN=" + token}
	}
	return []string{"ATLAS_TOKEN=" + s.internalToken}
}

// superviseEnv is the environment a supervised worker is spawned with: the token it
// authenticates with, and the configuration for the kinds it serves. It returns nil
// when neither applies — an unauthenticated server's --supervise worker inherits
// this process's environment unchanged, exactly as before.
func (s *Server) superviseEnv(spec SuperviseSpec) func() []string {
	render := []func() []string{s.workerTokenEnv}
	provisioned := s.provisionedConnectorKinds()
	for _, k := range spec.Connectors {
		if fn, ok := provisioned[strings.TrimSpace(k)]; ok {
			render = append(render, fn)
		}
	}
	return func() []string {
		var env []string
		for _, fn := range render {
			env = append(env, fn()...)
		}
		return env
	}
}

// refreshSupervisedWorkers restarts any supervised worker whose configuration a
// change has just altered. It must run OFF the run loop — reading that configuration
// goes onto it — so it is a step after the write rather than part of it.
func (s *Server) refreshSupervisedWorkers() {
	if s.supervisor != nil {
		s.supervisor.refresh()
	}
}

// doAndRefresh runs a write on the run loop and then lets the supervised workers pick
// up whatever it changed about them. Every path that can edit a worker or the
// secret behind one goes through it, so there is no route by which a change reaches
// the engine's own registries and not the worker's.
func (s *Server) doAndRefresh(fn func()) {
	s.do(fn)
	s.refreshSupervisedWorkers()
}

// adWorkerEnv renders the Active Directory bind passwords a supervised AD worker
// needs: one variable per secret reference the deployed models actually name,
// resolved through this server's vault or environment.
//
// AD is the kind that made this necessary. Every other provisioned kind is named by
// a *worker record* an operator created, so the engine knows what to hand over by
// reading its own store. An AD task names its own server and its own bind-password
// reference (ADR-0166), so what has to travel is not a configuration but whichever
// references the deployed models happen to make — which the engine knows because it
// compiled them, and a worker cannot know because it has neither the models nor the
// vault.
//
// Only what is deployed is handed over. That is the narrowest set that still works:
// a worker gets the passwords for the directories the running models actually use,
// and not the rest of the vault.
//
// Re-rendered on every spawn and on every refresh, like the mail configuration, so a
// secret an operator adds — or a model that starts naming a new one — reaches the
// worker without Atlas being restarted.
//
// It reads the deployment map and the vault, so it runs on the run-loop goroutine
// (invariant I3), their owner.
func (s *Server) adWorkerEnv() []string {
	var env []string
	s.do(func() {
		// The Console's mockup switch, when an operator has decided there
		// (ADR-0193). No stored record renders nothing, so a
		// server started with ATLAS_AD_MOCK by hand keeps deciding for itself; a
		// stored one decides either way, because a switch that says "off" while the
		// worker still simulates would be lying to the person who flipped it.
		if a, stored, err := s.settings.getADMock(); err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the AD mockup switch for a supervised worker",
				slog.String("error", err.Error()))
		} else if stored {
			env = append(env, adMockEnv+"="+boolEnv(a.Enabled))
			// The seed is a file Atlas wrote and Atlas names, not one an operator
			// pointed at: the Console is org-wide, and a path typed there belongs to
			// whichever host happens to run the worker
			// (ADR-0202). The path carries a digest of
			// the seed's content, which is what makes replacing a seed actually reach
			// the worker — refresh() restarts a child when its rendered environment
			// differs, and a fixed name would render the same string for new content.
			if seed := s.settings.adSeedPath(a); seed != "" && a.Enabled {
				env = append(env, adMockSeedEnv+"="+seed)
			}
			// And where to report the forest it ends up holding, so an operator can
			// see it in Operations rather than reconstruct it from the worker's log
			// (ADR-0213). Only when the mockup is
			// on: a worker writing to a real directory has nothing to show here, and
			// a "mock directory" view fed by a live one would be the worst possible
			// thing for this screen to be.
			if a.Enabled && s.superviseURL != "" {
				env = append(env, adMockViewURLEnv+"="+strings.TrimRight(s.superviseURL, "/")+"/api/v1/ad/mock-directory")
			}
		}
		// Directories an operator configured in the Console
		// (ADR-0206), rendered under the names the worker
		// reads — the Remedy shape exactly, because the problem is the same: the URL is
		// in a store and the bind account is in the vault, neither of which a supervised
		// worker can read.
		env = append(env, s.adDirectoryEnvLocked()...)
		env = append(env, s.deployedSecretRefEnvLocked("AD bind-secret", adBindSecretRefs)...)
	})
	return env
}

// deployedSecretRefEnvLocked renders one ATLAS_CONNECTOR_<REF>_TOKEN per secret
// reference the deployed models name, resolved through this server's vault or
// environment. refsOf says which references a compiled process makes; what names them
// in the collision warning.
//
// Two kinds need this and they need it identically. A worker *record* tells the
// engine what to hand over by being in its own store; a task that names its own
// endpoint and its own secret reference (an AD bind, a REST call's auth) tells it
// nothing — what has to travel is whichever references the deployed models happen to
// make, which the engine knows because it compiled them and a worker cannot know
// because it has neither the models nor the vault.
//
// Only what is deployed is handed over: a worker gets the secrets the running models
// actually use, and not the rest of the vault.
//
// It reads the deployment map and the vault, so it runs on the run-loop goroutine
// (invariant I3), their owner — the caller holds it.
func (s *Server) deployedSecretRefEnvLocked(what string, refsOf func(*compiler.CompiledProcess) []string) []string {
	keys := make([]uint64, 0, len(s.deployments))
	for key := range s.deployments {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })

	var env []string
	taken := map[string]string{}
	for _, key := range keys {
		d := s.deployments[key]
		if d == nil || d.cp == nil {
			continue
		}
		for _, ref := range refsOf(d.cp) {
			envKey := connectorEnvKey(ref)
			if envKey == "" {
				continue
			}
			// Two references that fold to one variable would silently give one of
			// them the other's password — the same collision two mail workers
			// can have, and left out for the same reason. The worker then fails
			// that job naming the reference, which is the honest outcome.
			if first, dup := taken[envKey]; dup {
				if first != ref {
					logging.Warn(logging.WorkerSupervisorFailed,
						"two "+what+" references share one environment name; the second is not handed to the supervised worker",
						slog.String("reference", ref), slog.String("collidesWith", first))
				}
				continue
			}
			taken[envKey] = ref
			// A reference nothing answers to is left out rather than handed over
			// empty: an empty variable reads as a configured blank password, and
			// the worker's own error names the variable an operator must set.
			if secret := s.resolveConnectorSecret(ref); secret != "" {
				env = append(env, adSecretEnv(envKey, secret))
			}
		}
	}
	return env
}

// restWorkerEnv renders the auth secrets a supervised REST worker needs: one variable
// per secret reference the deployed models name (ADR-0233).
//
// A REST task carries its endpoint, method, headers and body in the model, and all of
// that already travels with the job (ADR-0168). What does not travel is the secret
// behind its authSecret reference — the basic password, bearer token, api-key value or
// OAuth2 client secret — because a reference is resolved where it is used. On a
// supervised worker "where it is used" is a child process with no vault, so the engine
// resolves the references its own deployed models make and hands over exactly those.
//
// Without this, defaulting rest onto a worker would have moved every authenticated
// REST task to a process that fails it with "auth secret is not configured".
func (s *Server) restWorkerEnv() []string {
	var env []string
	s.do(func() {
		env = s.deployedSecretRefEnvLocked("REST auth-secret", restAuthSecretRefs)
	})
	return env
}

// scimWorkerEnv renders the auth secrets a supervised SCIM worker needs: one variable
// per secret reference the deployed models name (ADR-0233, slice 6).
//
// The third caller of the same collector, for the third kind that poses REST's
// problem: the provider's base URL and the resource are model data and travel with
// the job, while the credential behind its authSecret is a vault reference, and a
// reference is resolved where it is used.
func (s *Server) scimWorkerEnv() []string {
	var env []string
	s.do(func() {
		env = s.deployedSecretRefEnvLocked("SCIM auth-secret", scimAuthSecretRefs)
	})
	return env
}

// soapWorkerEnv renders the auth secrets a supervised SOAP worker needs: one variable
// per secret reference the deployed models name (ADR-0233, slice 4).
//
// It is restWorkerEnv with a different job type, because a SOAP task poses REST's
// problem exactly: the endpoint, the SOAPAction and the envelope body are model data
// and travel with the job, while the credential behind its authSecret is a vault
// reference, and a reference is resolved where it is used.
func (s *Server) soapWorkerEnv() []string {
	var env []string
	s.do(func() {
		env = s.deployedSecretRefEnvLocked("SOAP auth-secret", soapAuthSecretRefs)
	})
	return env
}

// namesWorkerSecrets says whether a compiled process names any secret reference a
// supervised worker is handed (deployedSecretRefEnvLocked): deploying it may change
// that worker's environment, so the deploy refreshes the supervised workers. Every
// collector passed to deployedSecretRefEnvLocked belongs here; a kind left out is
// handed a new reference only at its next spawn, which a deploy does not cause.
func namesWorkerSecrets(cp *compiler.CompiledProcess) bool {
	for _, refsOf := range workerSecretRefCollectors {
		if len(refsOf(cp)) > 0 {
			return true
		}
	}
	return false
}

// workerSecretRefCollectors are the reference collectors the supervised workers'
// environments are rendered from.
var workerSecretRefCollectors = []func(*compiler.CompiledProcess) []string{
	adBindSecretRefs, restAuthSecretRefs, scimAuthSecretRefs, soapAuthSecretRefs, ldapSecretRefs,
}

// restAuthSecretRefs returns the auth-secret references a compiled process's REST
// tasks name.
func restAuthSecretRefs(cp *compiler.CompiledProcess) []string {
	return authSecretRefs(cp, compiler.RestJobTypeIndex)
}

// scimAuthSecretRefs returns the same for its SCIM tasks.
func scimAuthSecretRefs(cp *compiler.CompiledProcess) []string {
	return authSecretRefs(cp, compiler.ScimJobTypeIndex)
}

// soapAuthSecretRefs returns the same for its SOAP tasks. REST and SOAP author their
// credentials identically — one [compiler.RestAuth] blob naming a vault reference —
// so they are one function called twice rather than two that drift.
func soapAuthSecretRefs(cp *compiler.CompiledProcess) []string {
	return authSecretRefs(cp, compiler.SoapJobTypeIndex)
}

// authSecretRefs returns the auth-secret references the compiled process's tasks of
// one job type name, in node order. A task calling an open endpoint names none, and so
// does one whose auth carries only model data (a username without a password reference
// is not a secret to hand over).
func authSecretRefs(cp *compiler.CompiledProcess, jobType int32) []string {
	var out []string
	for id := int32(0); int(id) < cp.NodeCount(); id++ {
		n := cp.Node(id)
		if n.Type != compiler.TypeConnectorTask {
			continue
		}
		d := cp.ConnectorTask(n.Detail)
		if d == nil || d.JobType != jobType {
			continue
		}
		raw := strings.TrimSpace(cp.Intern(d.Auth))
		if raw == "" {
			continue
		}
		var auth compiler.RestAuth
		if err := json.Unmarshal([]byte(raw), &auth); err != nil {
			// The engine wrote this JSON at deploy time, so a parse failure is a bug
			// rather than an operator's mistake — skipping it hands over one secret
			// less, and the worker's own error names what is missing.
			continue
		}
		if ref := strings.TrimSpace(auth.SecretRef); ref != "" {
			out = append(out, ref)
		}
	}
	return out
}

// ldapWorkerEnv renders the directory credentials a supervised LDAP worker needs: one
// variable per secret reference the deployed models name (ADR-0233, slice 3).
//
// It is AD's handover, and it is one function call rather than a second copy of it
// because the two kinds pose the identical problem: an LDAP task authors its own
// server and bind DN (ADR-0154) and both travel with the job, while its bind password
// and its client certificate are *vault references*, and a reference is resolved where
// it is used. On a supervised worker that is a child process with no vault, so the
// engine resolves the references its own deployed models make and hands over exactly
// those.
//
// Both flavours are covered, because both fail the same way if they are not: a
// certificate reference nothing answers to is a bind that cannot present an identity,
// which is not a better outcome than a password reference nothing answers to.
func (s *Server) ldapWorkerEnv() []string {
	var env []string
	s.do(func() {
		env = s.deployedSecretRefEnvLocked("LDAP secret", ldapSecretRefs)
	})
	return env
}

// ldapSecretRefs returns the bind-password and client-certificate references a
// compiled process's LDAP tasks name, in node order. An anonymous bind over plain
// LDAP names neither; a task may name either or both.
func ldapSecretRefs(cp *compiler.CompiledProcess) []string {
	var out []string
	for id := int32(0); int(id) < cp.NodeCount(); id++ {
		n := cp.Node(id)
		if n.Type != compiler.TypeConnectorTask {
			continue
		}
		d := cp.ConnectorTask(n.Detail)
		if d == nil || d.JobType != compiler.LdapJobTypeIndex {
			continue
		}
		for _, ref := range []string{cp.Intern(d.LdapBindSecret), cp.Intern(d.LdapClientCertSecret)} {
			if ref = strings.TrimSpace(ref); ref != "" {
				out = append(out, ref)
			}
		}
	}
	return out
}

// adSecretEnv is one bind password under the name the worker reads it by. It is the
// same ATLAS_CONNECTOR_<REF>_TOKEN an operator sets by hand for an external worker —
// there is no private channel between a supervised worker and its parent.
func adSecretEnv(envKey, secret string) string {
	return "ATLAS_CONNECTOR_" + envKey + "_TOKEN=" + secret
}

// adBindSecretRefs returns the bind-password references a compiled process's AD
// tasks name, in node order. A task that binds anonymously names none.
func adBindSecretRefs(cp *compiler.CompiledProcess) []string {
	var out []string
	for id := int32(0); int(id) < cp.NodeCount(); id++ {
		n := cp.Node(id)
		if n.Type != compiler.TypeConnectorTask {
			continue
		}
		d := cp.ConnectorTask(n.Detail)
		if d == nil || d.JobType != compiler.AdJobTypeIndex {
			continue
		}
		if ref := strings.TrimSpace(cp.Intern(d.AdBindSecret)); ref != "" {
			out = append(out, ref)
		}
	}
	return out
}

// Environment variables the AD worker reads its mockup configuration from. They are
// the same names an operator sets by hand for an external worker (ADR-0181) — there
// is no private channel between a supervised worker and its parent, so what the
// Console writes and what a hand-run worker reads are one contract.
const (
	adMockEnv     = "ATLAS_AD_MOCK"
	adMockSeedEnv = "ATLAS_AD_MOCK_SEED"
	// adMockViewURLEnv is where a mock worker posts the forest it holds: this
	// server's own API, so the Console shows a directory that exists only in the
	// worker's memory (ADR-0213). It is the mail
	// outbox's shape — the worker sends, because a server cannot dial into every
	// network a worker sits in.
	adMockViewURLEnv = "ATLAS_AD_MOCK_VIEW_URL"
	// sqlMockViewURLEnv is where a mock SQL worker posts the journal it answered. It
	// is spelled out here rather than imported from the worker package for the reason
	// the drivers are kept out of this one (ADR-0173/ADR-0220): importing `worker` to
	// reach one string would link three database drivers into a package that never
	// opens a database. A test holds the two spellings together instead.
	sqlMockViewURLEnv = "ATLAS_SQL_MOCK_VIEW_URL"
	// adDirEnvPrefix and adConnectorsEnv are where a supervised AD worker reads the
	// directories an operator configured (ADR-0206) — the
	// same names an operator sets by hand for an external worker, because there is no
	// private channel between engine and child (ADR-0157).
	adDirEnvPrefix  = "ATLAS_AD_"
	adConnectorsEnv = adDirEnvPrefix + "CONNECTORS"
)

// boolEnv renders a switch as the yes/no the worker parses.
func boolEnv(on bool) string {
	if on {
		return "1"
	}
	return "0"
}

const (
	agentEnvPrefix     = "ATLAS_AGENT_"
	agentConnectorsEnv = agentEnvPrefix + "CONNECTORS"
)

// agentWorkerEnv renders the models a supervised agent worker needs
// (ADR-0255). It is temisWorkerEnv's shape — an
// endpoint from the record and one plain secret from the vault — with the two things an
// agent has that a decision service does not: which wire format the endpoint speaks, and
// which model to ask.
//
// The variables are the worker's own (ATLAS_AGENT_<NAME>_*), the same ones an operator
// sets by hand for an external worker. There is no private channel between Atlas and its
// own child (ADR-0157): a variable only the supervised path used would be the one nobody
// tests.
func (s *Server) agentWorkerEnv() []string {
	var (
		env       []string
		names     []string
		fromStore bool
	)
	seen := map[string]bool{}
	addName := func(n string) {
		if n = strings.TrimSpace(n); n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	// Models an operator set directly on the host: inherited by the child as they are,
	// so nothing is rendered for them — they are only kept in the list below so a
	// store-based render does not drop them.
	for _, name := range splitConnectorList(os.Getenv(agentConnectorsEnv)) {
		addName(name)
	}
	s.do(func() {
		recs, err := s.connectors.LoadAll()
		if err != nil {
			logging.Warn(logging.WorkerSupervisorFailed, "could not read the worker store for a supervised agent worker",
				slog.String("error", err.Error()))
			return
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].Name < recs[j].Name })
		taken := map[string]string{}
		for _, c := range recs {
			if c.Kind != connectorKindAgent || !c.Enabled {
				continue
			}
			envKey := connectorEnvKey(c.Name)
			if envKey == "" {
				continue
			}
			// Two names that fold to one variable would silently give one the other's
			// key — the mail/AD collision, left out for the same reason.
			if first, dup := taken[envKey]; dup {
				logging.Warn(logging.WorkerSupervisorFailed,
					"two agent models share one environment name; the second is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("collidesWith", first))
				continue
			}
			endpoint := strings.TrimSpace(c.Endpoint)
			// The vault secret is a key, or a JSON bundle naming an OAuth2 client
			// (ADR-draft-agent-worker-oauth-client-credentials). A bundle that does not
			// parse is left out, as an empty key is: handing it over as a key would
			// send the client secret to the model endpoint as a bearer token.
			apiKey, client, perr := agent.ParseCredential(s.resolveConnectorSecret(c.CredentialsRef))
			if perr != nil {
				logging.Warn(logging.WorkerSupervisorFailed,
					"an agent model's credential is neither a key nor a valid OAuth2 client; it is not handed to the supervised worker",
					slog.String("connector", c.Name), slog.String("error", perr.Error()))
				continue
			}
			// The worker's own rule, applied before the handover rather than after:
			// with neither a credential nor an endpoint there is nothing to reach, so
			// the model is left out and the worker starts without it — the Console then
			// shows it as configured-not-working instead of a token failing mid-run.
			if apiKey == "" && client == nil && endpoint == "" {
				continue
			}
			taken[envKey] = c.Name
			key := agentEnvPrefix + envKey + "_"
			if endpoint != "" {
				env = append(env, key+"ENDPOINT="+endpoint)
			}
			if apiKey != "" {
				env = append(env, key+"API_KEY="+apiKey)
			}
			if client != nil {
				env = append(env,
					key+"TOKEN_URL="+strings.TrimSpace(client.TokenURL),
					key+"CLIENT_ID="+strings.TrimSpace(client.ClientID),
					key+"CLIENT_SECRET="+client.ClientSecret)
				if scope := strings.TrimSpace(client.Scope); scope != "" {
					env = append(env, key+"SCOPE="+scope)
				}
			}
			if model := strings.TrimSpace(c.Model); model != "" {
				env = append(env, key+"MODEL="+model)
			}
			// Only the non-default protocol is rendered, so a Messages model's
			// environment is as short as a hand-written one would be.
			if p := strings.TrimSpace(c.Provider); p != "" && p != agentProtocolMessages {
				env = append(env, key+"PROTOCOL="+p)
			}
			addName(c.Name)
			fromStore = true
		}
	})
	if !fromStore {
		return nil
	}
	return append(env, agentConnectorsEnv+"="+strings.Join(names, ","))
}
