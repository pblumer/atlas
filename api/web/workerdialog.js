// The worker configuration dialog, in one place (ADR-0160). A configured worker is
// reconfigured from two very different places — Console › Workers, where an operator
// is administering integrations, and an incident, where a token is parked *because*
// this worker did not work — and both need the same fields, the same per-type rules
// about which of them apply, and the same "check it before you save" button. So the
// dialog lives here and both call it.
//
// It opens on an existing record, and — since the incident that names a worker nobody
// configured (ADR-0158's "no worker registered as X") — on one that does not exist yet.
// Creating from the Console stays its inline form there, because that is where a
// Worker Type and a name are *chosen*; creating from an incident chooses neither, since
// the model already states both, so it is the same dialog with those two fields fixed
// and a POST instead of a PATCH (ADR-0287). What
// every surface shares either way is the shape of a Worker Type's fields, exported as
// workerShape so the rules cannot drift apart.
//
// Deleting one lives here too (ADR-0163). It is not a dialog on the same record, but
// it asks the same kind of question — what does this worker's configuration mean
// for the models that resolve through it — and putting it here is what makes it
// reachable from a test at all: app.js boots the whole console on import, so anything
// left in it is only ever exercised by hand.

// What this Worker Type needs at the provider before any of these fields mean
// anything — the same text the Modeler's panel shows beside the type, and the deep
// link into this server's own handbook (ADR-0289).
// An operator opening this dialog on an empty record is the other half of the audience
// the panel's block was written for.
import { workerKindDocHTML, docForWorkerKind, handbookHref } from "./workertypedocs.js";
import { t } from "./i18n.js";
import { fieldInfoHTML } from "./fieldhelp.js";

const esc = (s) => String(s).replace(/[&<>"']/g, (c) =>
  ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

// workerCreateBody builds the POST /api/v1/connectors body from the add form.
//
// It lives here rather than in app.js for the reason the delete flow does: app.js
// boots the whole console on import and cannot be exercised in isolation, and this is
// a part worth exercising. "Which fields does this create carry" is a decision, not a
// transcription — the form keeps every field in the DOM and only *hides* the ones a
// kind does not use, so a hidden field still has a value and FormData still reports it.
// parseToolGrants reads an MCP Worker's list of permitted tools as an operator writes it
// (ADR-0568): one tool per line — its name, then what a second delivery
// does and whether a repeated effect can be undone. The two words are optional here and
// the server fills in the worst case for a line that leaves them out; a word it does
// not know is sent as written, so the refusal names it.
export function parseToolGrants(text) {
  return String(text || "").split("\n").map((line) => line.trim()).filter(Boolean).map((line) => {
    const [name, idempotency, effect] = line.split(/[\s,;]+/);
    const grant = { name };
    if (idempotency) grant.idempotency = idempotency;
    if (effect) grant.effect = effect;
    return grant;
  });
}

// formatToolGrants writes a stored list back the way parseToolGrants reads it.
export function formatToolGrants(tools) {
  return (tools || []).map((t) => [t.name, t.idempotency, t.effect].filter(Boolean).join(" ")).join("\n");
}

export function workerCreateBody(form) {
  const f = form instanceof FormData ? form : new FormData(form);
  const get = (k) => String(f.get(k) || "").trim();
  const body = {
    name: get("name"),
    kind: get("kind") || "temis",
    endpoint: get("endpoint"),
    sender: get("sender"),
    credentialsRef: get("credentialsRef"),
  };
  if (body.kind === "mail") body.provider = get("provider") || "smtp";
  // A SharePoint Worker reaches Microsoft Graph unless it is the mockup, whose site is
  // kept in this server's memory (ADR-0484). Graph has no provider
  // name of its own, so only the mockup sends one.
  if (body.kind === "sharepoint" && get("provider")) body.provider = get("provider");
  // An SMTP mail Worker reads its mailbox over IMAP when it names an endpoint for it
  // (ADR-0438); the native providers read through their own API, so
  // the field belongs to SMTP alone and a value left in it for another provider stays
  // behind rather than being refused by the server.
  if (workerShape(body.kind, body.provider).mailbox) {
    const mailbox = get("mailboxEndpoint");
    if (mailbox) body.mailboxEndpoint = mailbox;
  }
  // The malware scanner every attachment the Worker hands on is scanned by
  // (ADR-0478).
  if (workerShape(body.kind, body.provider).scanner) {
    const scanner = get("scanner");
    if (scanner) body.scanner = scanner;
  }
  // An agent's provider is its wire format, and its model is the one piece of a
  // Worker's configuration that is neither endpoint nor credential
  // (ADR-0255).
  if (body.kind === "agent") {
    body.provider = get("provider") || "messages";
    body.model = get("model");
  }
  // An MCP Worker's list of the tools a process may call on its server. It is sent
  // even when empty: a Worker that permits nothing is a valid one, and the safe one to
  // start from.
  if (body.kind === "mcp") body.tools = parseToolGrants(f.get("tools"));
  // A connection string is a SQL worker's whole configuration and belongs to no
  // other kind, so the gate is the kind — not whether the field happens to hold
  // something. Asking only "is it non-empty" is what let a DSN typed for a kind picked
  // earlier, or one a password manager put into a type="password" input nobody can
  // see, refuse a jira create with a message about databases.
  if (workerShape(body.kind, body.provider).sql) {
    const conn = get("connectionString");
    if (conn) body.connectionString = conn;
  }
  return body;
}

// workerShape says which fields a worker of this type and provider actually
// uses, and what to call them. It is the one description of that: a native mail
// provider and SharePoint default their API base and authenticate with a vault
// credential bundle, SMTP needs a host:port it can dial, the preview transport dials
// nothing at all (which is the point of it, ADR-0150), and temis/clio take an
// endpoint plus an optional token reference.
//
// `credRef` is "required", "optional", or "none"; `endpoint` and `sender` are booleans.
// One connection-string example per database product, because the three share this
// form and share nothing else about a DSN. SQL Server takes a sqlserver:// URL,
// PostgreSQL a postgres:// one, and MariaDB a form that is not a URL at all — the
// MySQL driver's own `user:pass@tcp(host:port)/db`. The example is the only thing on
// screen that says which is expected, so showing one product's to another is showing
// the operator the wrong syntax and leaving the driver to reject it later, in a
// sentence that names none of the six parts a connection string has.
//
// The hosts are example.com and the password is obviously a placeholder: an example
// nobody could paste unchanged is an example nobody pastes half-changed.
const SQL_DSN_EXAMPLES = {
  mssql: "sqlserver://atlas:PASSWORT@sql.example.com:1433?database=hr",
  mariadb: "atlas:PASSWORT@tcp(mariadb.example.com:3306)/hr?parseTime=true",
  postgres: "postgres://atlas:PASSWORT@db.example.com:5432/hr?sslmode=require",
};

// WORKER_HELP_FIELDS are the fields of a Worker record the Console asks for, by the
// name both forms give them. Each has an info button, and what it says depends on the
// Worker Type — a Jira endpoint is a site, an S3 endpoint is empty for AWS — so the
// note is looked up most specific first: the field for this kind and provider, for this
// kind, then the field alone, which every field has. The texts are in the locale files
// (`workerHelp.*`), in every language the Console speaks.
export const WORKER_HELP_FIELDS = ["kind", "provider", "name", "endpoint", "sender", "mailboxEndpoint",
  "scanner", "model", "tools", "connectionString", "credentialsRef"];

export function workerFieldHelp(kind, provider, field) {
  const keys = [];
  if (kind && provider) keys.push(`workerHelp.${field}.${kind}.${provider}`);
  if (kind) keys.push(`workerHelp.${field}.${kind}`);
  keys.push(`workerHelp.${field}`);
  for (const key of keys) {
    const text = t(key);
    if (text !== key) return text;
  }
  return "";
}

// workerFieldInfoHTML is the info button for one field of a Worker of this kind, with
// the link to the kind's handbook card. The note is static locale markup, so it is
// rendered as markup; nothing in it comes from a record or a request.
export function workerFieldInfoHTML(kind, provider, field) {
  const html = workerFieldHelp(kind, provider, field);
  const doc = kind ? docForWorkerKind(kind) : null;
  return fieldInfoHTML({ html, href: doc ? handbookHref(doc) : "" });
}

// fillWorkerFieldInfo renders every info slot of a form for the kind and provider now
// chosen. A slot is an empty element carrying `data-help="<field>"` inside the field's
// caption; the forms call this whenever the kind or provider changes, because the note
// changes with them.
export function fillWorkerFieldInfo(root, kind, provider) {
  root.querySelectorAll("[data-help]").forEach((slot) => {
    slot.innerHTML = workerFieldInfoHTML(kind, provider, slot.dataset.help);
  });
}

export function workerShape(kind, provider) {
  const mail = kind === "mail";
  const preview = mail && provider === "preview";
  const native = mail && provider !== "smtp" && !preview;
  const sharepoint = kind === "sharepoint";
  // A SharePoint mockup is preview's counterpart for a site: it reaches no tenant and
  // authenticates against nothing, so it has no credential to name.
  const spMock = sharepoint && provider === "mock";
  const remedy = kind === "remedy";
  // Jira is Remedy's shape exactly: a site to reach and a credential bundle to reach
  // it with, neither derivable from the other.
  const jira = kind === "jira";
  const entra = kind === "entra";
  // Teams Phone is Entra's shape: Microsoft's endpoints are the same for everyone, so the
  // credential bundle is the whole configuration — with a certificate, or the thumbprint
  // of one already in the worker host's store, and never a client secret.
  const teamsphone = kind === "teamsphone";
  // Google Sheets is SharePoint's shape: Google's API bases are the same for everyone,
  // so there is no endpoint to author — the credential bundle *is* the configuration.
  const googlesheets = kind === "googlesheets";
  // Discord is Google Sheets' shape: one API base for everyone, so the credential is
  // the whole configuration and there is no endpoint to author.
  const discord = kind === "discord";
  // Google Contacts is Google Sheets' shape: the People API's address is the same for
  // everyone, so the credential bundle — which also says whose address book — is the
  // whole configuration.
  const googlecontacts = kind === "googlecontacts";
  // CardDAV is Jira's shape: a server to reach and an account to reach it with, neither
  // derivable from the other — every provider runs its own CardDAV server.
  const carddav = kind === "carddav";
  // A calendar Worker is Exchange's shape: a bundle that is the whole credential and
  // says which provider answers, and an endpoint that stays empty for the provider's
  // public API root.
  const calendar = kind === "calendar";
  // The wiki is CardDAV's shape: a base URL to reach and an account's token to reach it
  // with — every wiki is an installation of its own.
  const wiki = kind === "wikiwikibangbang";
  // The Atlas report is the wiki's shape: a base URL to reach and an account's token to
  // reach it with — the server a report reads may be another installation than this one.
  const atlasReport = kind === "atlasreport";
  const mcp = kind === "mcp";
  // S3 is the one bundle kind whose endpoint is still worth authoring, and it carries
  // two meanings at once: empty is AWS at the region the bundle names, and anything else
  // is the store the installation runs — which is also what decides that its buckets are
  // addressed in the path rather than in the hostname.
  const s3 = kind === "s3";
  // Exchange is S3's shape: a bundle that is the whole credential, and an endpoint whose
  // meaning the bundle decides — empty for Exchange Online, a sovereign cloud's host, or
  // an Exchange Server's Remote PowerShell URI.
  const exchange = kind === "exchange";
  // SharePoint Server's endpoint is the web application, and it has no credential at
  // all: the worker runs on the farm as an account that may administer it.
  const spServer = kind === "sharepointserver";
  // Active Directory is Remedy's shape: an LDAP URL to dial and a bind account to dial
  // it with, neither derivable from the other. It is the newest kind to stop carrying
  // its directory in the model (ADR-0206).
  const ad = kind === "ad";
  // An agent model is temis's shape — an endpoint to reach and a key to reach it with —
  // plus the two things only an agent has: which wire format that endpoint speaks, and
  // which model to ask (ADR-0253/ADR-0254). The endpoint is optional here, unlike
  // temis's: each protocol has a public default, and an operator names one only for a
  // gateway, a proxy or a self-hosted deployment.
  const agent = kind === "agent";
  // A CloudEvents endpoint is where push delivery sends the event feed: an https URL
  // and, optionally, the vault key sent as its bearer token. No task names it; the
  // Worker's Feed… panel subscribes it to the feed.
  const cloudevents = kind === "cloudevents";
  // The three SQL products. Their whole configuration is one secret — a connection
  // string has no public half — so there is no endpoint to author: what the Console
  // shows is a redacted label the server derived from the string itself.
  const sql = kind === "postgres" || kind === "mariadb" || kind === "mssql";
  // Kinds that default their API base and authenticate with a credential bundle
  // instead of dialing a host:port. Remedy is not one: it needs both.
  const bundle = native || sharepoint || entra || teamsphone || sql || googlesheets || googlecontacts || discord;
  return {
    mail,
    sql,
    // An Entra Worker can let task forms search its directory — a directory field of a
    // form that names it (ADR-0473). It is a switch on the
    // Worker because it puts this Worker's credential behind every such form, and that
    // is its editors' decision, not the form author's.
    // A SharePoint or Exchange Worker can let an order form ask whether a site name or an
    // alias is still free (ADR-0519), and so can a SharePoint Server Worker for a site on
    // its farm (ADR-0519, amended 2026-11-10), under the same switch for
    // the same reason. An Active Directory Worker can let a directory field search its
    // accounts and groups the same way (ADR-0473, amended 2026-11-04).
    formLookups: entra || sharepoint || kind === "exchange" || kind === "sharepointserver" || ad,
    // An SMTP mail Worker can name an IMAP endpoint, which is what lets it read the
    // mailbox it sends from (ADR-0438). Gmail and Graph read through the
    // API they send with; preview has no mailbox at all.
    mailbox: mail && !native && !preview,
    // Every mail Worker that has a mailbox can name a malware scanner; the attachments
    // it hands on are scanned by it first (ADR-0478).
    // Preview has no mailbox and hands nothing on.
    scanner: mail && !preview,
    // The example for this product's connection string, empty for a kind that has
    // none. Both the create form and the edit dialog read it from here, so the two
    // cannot disagree about what a SQL Server DSN looks like.
    dsnPlaceholder: SQL_DSN_EXAMPLES[kind] || "",
    // Which types can be checked without saving. A mail worker connects and
    // authenticates; a SQL worker dials its connection string. The rest have no
    // check yet, and the server says so by name rather than silently doing nothing.
    test: mail || sql,
    provider: mail || agent || sharepoint,
    // The provider select's options follow the kind: mail picks a transport, an agent
    // picks a wire format, SharePoint Graph or the mockup. One list per kind, so the
    // form cannot offer SMTP to an agent.
    providerOptions: agent ? AGENT_PROTOCOLS : (mail ? PROVIDERS : (sharepoint ? SHAREPOINT_PROVIDERS : [])),
    // An agent Worker names the model it asks, and since ADR-0256 that is the *default*
    // rather than the only source: a task or an agent container may name its own, so one
    // Worker — one endpoint, one key — serves a cheap classification and a strong piece
    // of advice in the same process. What stays here is the answer to "what does a step
    // that names none ask?", which is a deployment's business and an operator's to read
    // without opening a secret store. That is also why it is a record field and not a
    // vault bundle entry.
    model: agent,
    // An MCP Worker lists the tools a process may call on its server.
    tools: mcp,
    endpoint: !bundle && !preview,
    // A mail worker always has a sender: it is the default From address, and the
    // preview transport frames the message exactly as it would be sent, so it needs
    // one too.
    sender: mail,
    // A SQL worker is created by pasting the connection string, which the server
    // seals into the vault and replaces with a reference — so the reference is one of
    // two ways in, not the only one, and the form must not insist on it.
    // An agent's key is required *unless* an endpoint is named — a self-hosted endpoint
    // may legitimately need none — so the form asks for it without insisting, and the
    // server refuses a record with neither.
    credRef: preview || spMock || spServer ? "none" : (sql ? "optional" : (bundle || remedy || jira || ad || s3 || exchange || carddav || calendar || wiki || atlasReport ? "required" : "optional")),
    modelPlaceholder: provider === "chat-completions" ? "gpt-4o" : "claude-opus-5",
    endpointPlaceholder: agent
      ? (provider === "chat-completions"
        ? "https://api.openai.com/v1/chat/completions (optional)"
        : "https://api.anthropic.com/v1/messages (optional)")
      : cloudevents
      ? "https://billing.example.com/atlas/events"
      : mail
      ? "smtp.office365.com:587"
      : s3
      ? "https://minio.example:9000 (empty = AWS)"
      : spServer
      ? "http://sp01.contoso.local (the web application)"
      : exchange
      ? "http://exch01.contoso.local/PowerShell/ (empty = Exchange Online)"
      : carddav
      ? "https://cloud.example.ch/remote.php/dav"
      : calendar
      ? "empty for Microsoft 365 and Google; the calendar home for CalDAV; the EWS URL for Exchange Server"
      : wiki
      ? "https://wiki.example.ch"
      : atlasReport
      ? "https://atlas.example.ch"
      : (ad ? "ldaps://dc.example.com:636"
        : (remedy ? "https://helix.example.com:8008" : (jira ? "https://acme.atlassian.net" : "https://temis.internal"))),
    credRefLabel: agent
      ? "API key reference (a vault key holding the key)"
      : cloudevents
      ? "Bearer token reference (optional; a vault key holding the token)"
      : ad
      ? "Credential reference (vault {bindDN, password})"
      : discord
      ? "Credential reference (vault {botToken})"
      : s3
      ? "Credential reference (vault {accessKeyId, secretAccessKey, region})"
      : exchange
      ? "Credential reference (vault {organization, clientId, certificate} or {target: onprem, …})"
      : googlecontacts
      ? "Credential reference (vault Google auth bundle with subject)"
      : carddav
      ? "Credential reference (vault {username, password, groups})"
      : calendar
      ? "Credential reference (vault {provider, …}: Microsoft 365, Google or mock)"
      : wiki
      ? "Credential reference (vault {token})"
      : atlasReport
      ? "Credential reference (vault {token}, or the token alone)"
      : googlesheets
      ? "Credential reference (vault Google auth bundle)"
      : jira
      ? "Credential reference (vault {email, apiToken} or {token})"
      : remedy
      ? "Credential reference (vault {username,password})"
      : (sql ? "\u2026 or a credential reference (a vault key already holding the DSN)"
        : (entra ? "Credential reference (vault {tenantId, clientId, clientSecret or certificate})"
          : (teamsphone ? "Credential reference (vault {tenantId, clientId, certificate or certificateThumbprint})"
            : (bundle ? "Credential reference (vault auth bundle)" : "Token reference (optional)")))),
    credRefPlaceholder: agent
      ? "anthropic_api_key (a vault key holding the key)"
      : cloudevents
      ? "billing_feed_token (a vault key holding the token)"
      : ad
      ? "ad_prod_bind (vault {bindDN, password})"
      : discord
      ? "discord_team (vault {botToken})"
      : s3
      ? "s3_archiv (vault {accessKeyId, secretAccessKey, region})"
      : exchange
      ? "exo_contoso (vault Exchange bundle)"
      : googlecontacts
      ? "google_contacts_verkauf (vault JSON bundle)"
      : carddav
      ? "carddav_verkauf (vault {username, password, groups})"
      : calendar
      ? "kalender_filiale (vault {provider, …})"
      : wiki
      ? "wiki_bot (vault {token})"
      : atlasReport
      ? "atlas_report (vault {token})"
      : googlesheets
      ? "google_sheets_auth (vault JSON bundle)"
      : jira
      ? "jira_acme (vault {email, apiToken} or {token})"
      : remedy
      ? "remedy_creds (vault {username,password})"
      : (sql ? kind + "_hr_dsn (a vault key holding the whole connection string)"
        : (entra ? "entra_blumer (vault {tenantId, clientId, clientSecret or certificate})"
          : (teamsphone ? "teams_contoso (vault {tenantId, clientId, certificate or certificateThumbprint})"
            : (sharepoint ? "sharepoint_auth (vault JSON bundle)" : (native ? "gmail_auth (vault JSON bundle)" : "risk_token"))))),
    hint: agent
      ? "The model an <b>agent-driven ad-hoc subprocess</b> asks which of its tools to run next. Its <b>API key</b> is a vault key named here \u2014 never a value \u2014 and the endpoint is optional: each wire format has a public default, so name one only for a gateway, a proxy or a self-hosted deployment. A round is one model call, minutes long and able to hang, so atlas never runs it itself: it supervises a worker for this kind and picks the model up as soon as you save, with no restart. <b>Messages</b> is Anthropic's format (also OpenRouter's <code>/api/v1/messages</code>); <b>Chat Completions</b> is OpenAI's, and anything calling itself OpenAI-compatible \u2014 that one has no default model, so name it."
      : cloudevents
      ? "Where the <b>event feed</b> is pushed: atlas POSTs the outcomes of product actions, every right granted and revoked, and every incident raised and resolved to this <b>https</b> address as CloudEvents batches (<code>application/cloudevents-batch+json</code>), and sends the token behind the reference as <code>Authorization: Bearer</code>. Nothing is sent until you subscribe the worker to the feed: <b>Feed…</b> in its menu, where you can narrow it to some catalogues. A refused batch is held and retried, never skipped; the receiver deduplicates by each event's <code>id</code>."
      : teamsphone
      ? "The credential reference names a vault bundle \u2014 never a value: <code>{\"tenantId\": \"\u2026\", \"clientId\": \"\u2026\", \"certificate\": \"-----BEGIN CERTIFICATE-----\u2026\"}</code> with the app\u0027s certificate and its unencrypted private key as one PEM text, or <code>\"certificateThumbprint\"</code> in its place for a certificate already in the worker host\u0027s <code>CurrentUser\\My</code> or <code>LocalMachine\\My</code>. There is no endpoint: the MicrosoftTeams module reaches Microsoft itself, through the host\u0027s proxy. The worker host needs <b>PowerShell 7</b> and the <b>MicrosoftTeams</b> module; atlas supervises the worker and picks the tenant up as soon as you save."
      : discord
      ? "The credential reference names a vault bundle holding the bot token \u2014 never a value: <code>{\"botToken\": \"\u2026\"}</code>, from <b>Discord Developer Portal &rsaquo; your application &rsaquo; Bot &rsaquo; Reset Token</b>. Store the token alone; atlas composes the <code>Bot </code> scheme itself. There is no endpoint to name \u2014 Discord\u0027s API base is the same for everyone \u2014 so the field stays empty unless you sit behind a proxy. The bot must be <b>invited to the server</b> and hold <b>View Channel</b> and <b>Send Messages</b> in every channel a process writes to: a missing grant comes back as code 50001, <i>Missing Access</i>, not as a bad token."
      : s3
      ? "The credential reference names a vault bundle holding the access key \u2014 never a value: <code>{\"accessKeyId\": \"\u2026\", \"secretAccessKey\": \"\u2026\", \"region\": \"eu-central-1\"}</code>, plus <code>\"sessionToken\"</code> for a key issued by STS. The <b>region belongs in the bundle</b> because the request signature is computed with it. Leave the <b>endpoint empty for AWS</b>; for MinIO, Ceph, Garage, R2 or Wasabi enter the store\u0027s base URL \u2014 which is also what tells atlas to address buckets in the path. The <b>bucket is not part of this record</b>: a task names it, so one key can serve several."
      : exchange
      ? "The credential reference names a vault bundle that says which organization this is and as whom \u2014 never a value. <b>Exchange Online:</b> <code>{\"organization\": \"contoso.onmicrosoft.com\", \"clientId\": \"\u2026\", \"certificate\": \"-----BEGIN CERTIFICATE-----\u2026-----BEGIN PRIVATE KEY-----\u2026\"}</code> for an app registration with <code>Exchange.ManageAsApp</code> and an Exchange role; leave the <b>endpoint empty</b>. <b>Exchange Server:</b> <code>{\"target\": \"onprem\"}</code>, with <code>username</code> and <code>password</code> unless the worker runs as a Kerberos service account, and the server\u0027s <b>Remote PowerShell URI</b> as endpoint \u2014 that worker needs PowerShell on its host, in practice a Windows domain member running <code>atlas worker --connector exchange</code>."
      : googlecontacts
      ? "The credential reference names a JSON auth bundle in the vault \u2014 never a secret value \u2014 and the bundle also says <b>whose address book</b> this Worker uses. In a Google Workspace: <code>{\"method\": \"serviceAccount\", \"clientEmail\": \"\u2026@\u2026.iam.gserviceaccount.com\", \"privateKey\": \"-----BEGIN PRIVATE KEY-----\u2026\", \"subject\": \"verkauf@firma.ch\"}</code>; the <b>subject is required</b>, because a service account has no contacts of its own, and the service account needs <b>domain-wide delegation</b> for the contacts scope. For a gmail.com account: <code>{\"method\": \"refreshToken\", \"clientId\": \"\u2026\", \"clientSecret\": \"\u2026\", \"refreshToken\": \"\u2026\"}</code>. Search directory needs the directory scope as well: add <code>\"scope\": \"https://www.googleapis.com/auth/contacts https://www.googleapis.com/auth/directory.readonly\"</code>. One Worker per address book."
      : carddav
      ? "The <b>endpoint</b> is the address book\u0027s URL, or any URL of the server it can be found from \u2014 <code>https://cloud.example.ch/remote.php/dav</code> for Nextcloud, <code>https://contacts.icloud.com</code> for iCloud, the server\u0027s root for Radicale or Baïkal. When the account has more than one address book, the first task says which ones there are, and you set the endpoint to the one this Worker uses. It must be <b>https</b>. The credential reference names a vault bundle \u2014 never a value: <code>{\"username\": \"\u2026\", \"password\": \"\u2026\", \"groups\": \"categories\"}</code>, with an <b>app-specific password</b> where the provider issues one, and <code>\"groups\": \"group-vcards\"</code> for iCloud and Fastmail. One Worker per address book."
      : calendar
      ? "The credential reference names a vault bundle that says <b>which provider</b> answers and as whom \u2014 never a value. <b>Microsoft 365:</b> <code>{\"provider\": \"microsoft-graph\", \"tenantId\": \"\u2026\", \"clientId\": \"\u2026\", \"clientSecret\": \"\u2026\"}</code> for an app registration with the application permission <code>Calendars.ReadWrite</code>; restrict it in Exchange Online to the booking calendars, because unrestricted it reaches every mailbox. Leave the <b>endpoint empty</b>. A task names a calendar by its mailbox address, normally a <b>resource mailbox</b>. <b>Google Workspace:</b> <code>{\"provider\": \"google-calendar\", \"clientEmail\": \"\u2026@\u2026.iam.gserviceaccount.com\", \"privateKey\": \"-----BEGIN PRIVATE KEY-----\u2026\"}</code> for a service account the booking calendars are <b>shared with</b> (\u201cmake changes to events\u201d); add <code>\"subject\"</code> and domain-wide delegation only if the Worker shall invite attendees. A task names a calendar by its calendar id. <b>CalDAV</b> (Nextcloud, iCloud, Fastmail, Synology, Radicale and most providers): <code>{\"provider\": \"caldav\", \"username\": \"\u2026\", \"password\": \"\u2026\", \"timeZone\": \"Europe/Zurich\"}</code> with an <b>app-specific password</b> where the provider issues one; the <b>endpoint is the calendar home</b> (<code>https://cloud.example.ch/remote.php/dav/calendars/verkauf/</code>), and a task names a calendar by its collection name below it. <b>Exchange Server</b> on premises: <code>{\"provider\": \"exchange-ews\", \"username\": \"CONTOSO\\\\svc-booking\", \"password\": \"\u2026\"}</code> for a service account with <b>Editor</b> on each booking mailbox\u0027s calendar, authenticating with NTLM (<code>\"authentication\": \"basic\"</code> where only Basic is enabled); the <b>endpoint is the EWS URL</b> (<code>https://mail.contoso.ch/EWS/Exchange.asmx</code>), and a task names a calendar by its mailbox address. <b>Mock:</b> <code>{\"provider\": \"mock\", \"calendars\": {\"werkstatt@firma.ch\": {}}}</code> keeps the calendars in the worker\u0027s memory, the way to try a booking process before the tenant is ready."
      : wiki
      ? "The <b>endpoint</b> is the wiki\u0027s base URL, where its web UI is \u2014 <code>https://wiki.example.ch</code>, with the path when it runs below one. It must be <b>https</b>. The credential reference names a vault bundle \u2014 never a value: <code>{\"token\": \"wwbb_\u2026\"}</code>, an API token of a <b>technical account of its own</b> that is an editor in the spaces processes write to. An account with the system role <code>admin</code> or <code>erasure</code> is refused, and it must not be the read-only account the catalogue reads the wiki with. One Worker per wiki and account."
      : atlasReport
      ? "The <b>endpoint</b> is the base URL of the Atlas server whose figures the reports read \u2014 <code>https://atlas.example.ch</code>, this one or another. The credential reference names a vault secret \u2014 never a value: <code>{\"token\": \"atl_\u2026\"}</code>, or the token alone as the API-token page seals it when you give it a vault secret name. It is an API token of scope <code>full</code> minted by a <b>technical account of its own</b> with the role <b>operator</b>, and <b>product manager</b> of the catalogues for the delivery report. A token of scope <code>worker</code> is not one: it reaches the job protocol and no read route. One Worker per server and account."
      : googlesheets
      ? "The credential reference names a JSON auth bundle in the vault \u2014 never a secret value. A <b>service account</b> is the normal shape: <code>{\"method\": \"serviceAccount\", \"clientEmail\": \"\u2026@\u2026.iam.gserviceaccount.com\", \"privateKey\": \"-----BEGIN PRIVATE KEY-----\u2026\"}</code>, copied out of the JSON key file Google hands out. A service account owns nothing by itself: <b>share each spreadsheet or folder with its address</b>, exactly as you would with a colleague, or it will read a 403 where you see a document."
      : ad
      ? "The directory's <b>LDAP URL</b> and a vault bundle holding the service account: <code>{\"bindDN\": \"cn=svc-atlas,ou=Dienstkonten,dc=example,dc=com\", \"password\": \"\u2026\"}</code>. Use <b>ldaps://</b> unless you enable StartTLS \u2014 Active Directory refuses to set a password over an unencrypted channel, so an <code>ldap://</code> directory works for everything except the one thing a joiner needs. A model names this worker and says nothing else about the directory."
      : spMock
      ? "Needs nothing else: every operation runs against a site atlas keeps in its own memory \u2014 lists and libraries appear the first time a task writes to them \u2014 and you see what a run wrote in <b>Operations &rsaquo; Diagnostics &rsaquo; Mockups</b>. The way to try a SharePoint process before you own a tenant; a restart of atlas empties the site."
      : sql
      ? "The <b>whole connection string</b> is the credential \u2014 it is sealed into the vault and the record keeps only a reference, so the Console can never show it back. Atlas supervises a worker for this kind, and it picks the database up as soon as you save; no restart and no start parameter. To replace a connection string later, overwrite its vault key under <b>Secrets</b>."
      : (!mail
      ? ""
      : (preview
        ? "Needs nothing else: messages are framed exactly as they would be sent and land in <b>Operations &rsaquo; Diagnostics &rsaquo; Outbox</b> instead of going out. The way to try a mail task before you own a mail server."
        : (native
          ? "The credential reference names a JSON auth bundle in the vault — never a secret value. A Google OAuth client still in <i>Testing</i> expires its refresh token after 7 days. To <b>read</b> the mailbox — a watch, or a task that lists, files or answers mail — the same credential also needs read access: <code>Mail.Read</code> (or <code>Mail.ReadWrite</code> to change it) for Microsoft, <code>gmail.readonly</code> (and <code>gmail.modify</code>) for Gmail."
          : "Host and port of the submission server. Without a port, 587 is assumed (465 for <code>smtps://</code>). The sender logs in with the password the token reference names; leave the reference empty for an internal relay that admits this server by its address (often port 25) — the worker then sends without logging in. Name an <b>IMAP endpoint</b> too and the same mailbox can be read — by a watch, or a task that lists, files or answers mail; it logs in as the sender with the same credential, and always over TLS."))),
  };
}

// AGENT_PROTOCOLS are the wire formats an agent model endpoint speaks. They are the
// worker's own names (ATLAS_AGENT_<NAME>_PROTOCOL), not a second vocabulary.
const AGENT_PROTOCOLS = [
  ["messages", "Messages (Anthropic)"],
  ["chat-completions", "Chat Completions (OpenAI-compatible)"],
];

// SHAREPOINT_PROVIDERS: Graph is the record without a provider, as every SharePoint
// Worker created before the mockup existed is.
const SHAREPOINT_PROVIDERS = [
  ["", "Microsoft Graph"],
  ["mock", "Mockup (in-app site)"],
];

const PROVIDERS = [
  ["smtp", "SMTP"],
  ["gmail", "Gmail API"],
  ["microsoft", "Microsoft Graph"],
  ["preview", "Preview (in-app outbox)"],
];

// editWorkerFlow opens the dialog on an existing worker, PATCHes what changed,
// and reports what the operator chose. `intro` is the caller's reason for opening it
// (an incident says which task is parked on this worker); `extraLabel`, when given,
// adds a second confirm button — the incident's "Save & retry", which saves and then
// wants the job tried again.
//
// Resolves {saved, extra} after a successful save, or null when nothing was written
// (cancelled, or the save failed and was reported). `okToast` is the success message;
// pass "" when the caller reports the outcome of the whole action instead.
export async function editWorkerFlow({ api, toast, worker, intro = "", extraLabel = "", okToast = "Worker updated" }) {
  const choice = await askWorker({ api, worker, intro, extraLabel });
  if (!choice) return null;
  try {
    await api("PATCH", "/api/v1/connectors/" + encodeURIComponent(worker.id), choice.patch);
  } catch (e) {
    const msg = e && e.message ? e.message : String(e);
    // Managing workers is admin-only when auth is on (ADR-0041); say that rather
    // than leaving a bare 403 to be read as "the change was wrong".
    toast(/403|forbidden/i.test(msg) ? "Changing a worker needs an admin account" : "Could not save the worker: " + msg, "warn");
    return null;
  }
  // A caller that follows the save with something else (the incident's retry) says so
  // itself, in one message, rather than stacking two toasts on one action.
  if (okToast) toast(okToast, "ok");
  return { saved: true, extra: choice.extra };
}

// createWorkerFlow opens the same dialog on a worker that does not exist yet and
// POSTs it. `name` and `kind` come from whoever knows them — today the incident, which
// reads them off the model's own reference — and are shown fixed rather than typed:
// the name is the binding every deployed model resolves through (ADR-0036/0041), so a
// worker created under a near-miss of it would leave the parked task parked and the
// operator looking at a worker that seems right.
//
// Resolves {saved, extra} after the create, or null when nothing was written.
export async function createWorkerFlow({ api, toast, name, kind, intro = "", extraLabel = "", okToast = "Worker added" }) {
  const choice = await askWorker({ api, worker: { name, kind, enabled: true }, intro, extraLabel, create: true });
  if (!choice) return null;
  try {
    await api("POST", "/api/v1/connectors", choice.body);
  } catch (e) {
    const msg = e && e.message ? e.message : String(e);
    toast(/403|forbidden/i.test(msg) ? "Adding a worker needs an admin account" : "Could not add the worker: " + msg, "warn");
    return null;
  }
  if (okToast) toast(okToast, "ok");
  return { saved: true, extra: choice.extra };
}

// askWorker renders the dialog and resolves to {patch, extra} — or {body, extra} when
// `create` is set, since a create sends a whole record and an edit sends only what
// changed — or null when nothing was confirmed. The fields re-shape as the provider
// changes, because "which of these do I have to fill in" is a property of the provider
// and finding that out from a rejected save is a worse way to learn it.
function askWorker({ api, worker, intro, extraLabel, create = false }) {
  return new Promise((resolve) => {
    const c = worker || {};
    const ov = document.createElement("div");
    ov.className = "modal-ov";
    ov.innerHTML = `
      <div class="modal confirm-modal conn-modal" role="dialog" aria-modal="true" aria-labelledby="conn-edit-title">
        <div class="modal-head"><h2 id="conn-edit-title">${create ? "New worker" : "Worker"} &middot; ${esc(c.name || "")}</h2></div>
        <div class="modal-body">
          ${intro ? `<p class="inc-modal-msg">${esc(intro)}</p>` : ""}
          ${c.problem ? `<p class="conn-problem"><b>Not usable right now:</b> ${esc(c.problem)}</p>` : ""}
          <p class="muted" style="margin:0 0 10px">${create
            ? "The name and the Worker Type are the model's, not yours to pick here — they are what the parked task states, and a worker created under anything else would leave it parked. Fill in what it takes to reach the target; it is live as soon as you save."
            : "The name is what every model references, so it is fixed here — changing it would leave those tasks looking for a worker that no longer exists. Everything else takes effect at once; a parked task retries against the new configuration."}</p>
          <div class="conn-fields">
            <label class="field conn-f-name" for="conn-name" style="flex:1 1 200px"><span>Name<span data-help="name"></span></span><input id="conn-name" value="${esc(c.name || "")}" disabled/></label>
            <label class="field" for="conn-kind"><span>Kind<span data-help="kind"></span></span><input id="conn-kind" value="${esc(c.kind || "")}" disabled/></label>
            <label class="field conn-f-provider" for="conn-provider"><span><span class="conn-provider-label">Provider</span><span data-help="provider"></span></span><select id="conn-provider"></select></label>
            <label class="field conn-f-endpoint" for="conn-endpoint" style="flex:1 1 220px"><span><span class="conn-endpoint-label">Endpoint</span><span data-help="endpoint"></span></span><input id="conn-endpoint" value="${esc(c.endpoint || "")}"/></label>
            <label class="field conn-f-sender" for="conn-sender" style="flex:1 1 200px"><span>Sender<span data-help="sender"></span></span><input id="conn-sender" value="${esc(c.sender || "")}" placeholder="bot@example.com"/></label>
            <label class="field conn-f-mailbox" for="conn-mailbox" style="flex:1 1 220px"><span>IMAP endpoint (optional)<span data-help="mailboxEndpoint"></span></span><input id="conn-mailbox" value="${esc(c.mailboxEndpoint || "")}" placeholder="imaps://imap.example.com:993"/></label>
            <label class="field conn-f-scanner" for="conn-scanner" style="flex:1 1 220px"><span>Malware scanner (optional)<span data-help="scanner"></span></span><input id="conn-scanner" value="${esc(c.scanner || "")}" placeholder="clamd://clamav.internal:3310"/></label>
            <label class="field conn-f-model" for="conn-model" style="flex:1 1 200px"><span>Default model<span data-help="model"></span></span><input id="conn-model" value="${esc(c.model || "")}"/></label>
            <label class="field conn-f-tools" for="conn-tools" style="flex:1 1 100%"><span>Permitted tools<span data-help="tools"></span></span><textarea id="conn-tools" rows="5" spellcheck="false">${esc(formatToolGrants(c.tools))}</textarea></label>
            <label class="field conn-f-credref" for="conn-credref" style="flex:1 1 200px"><span><span class="conn-credref-label">Token reference</span><span data-help="credentialsRef"></span></span><input id="conn-credref" value="${esc(c.credentialsRef || "")}"/></label>
            <label class="field conn-f-connstr" for="conn-connstr" style="flex:1 1 100%"><span>Connection string<span data-help="connectionString"></span></span><input id="conn-connstr" type="password" autocomplete="new-password"/></label>
          </div>
          <label class="conn-enabled"><input type="checkbox" id="conn-enabled"${c.enabled ? " checked" : ""}/> <span>Enabled — a disabled worker is skipped, and its tasks park</span></label>
          <label class="conn-formlookups"><input type="checkbox" id="conn-formlookups"${c.formLookups ? " checked" : ""}/> <span>Forms may search — a directory field of a task form that names this Worker searches its directory with this Worker's credential, and shows name, mail and the properties the form names to whoever may work on the task; a name field of a form that names it asks whether a name (a group alias, a site address) is still free, and learns only yes or no</span></label>
          <p class="muted conn-hint" style="margin:8px 0 0;font-size:12.5px"></p>
          <div class="conn-setup" style="margin:10px 0 0">${workerKindDocHTML(c.kind)}</div>
          <p class="conn-test-result" style="margin:8px 0 0;font-size:12.5px" hidden></p>
        </div>
        <div class="modal-foot">
          <button class="btn neutral" data-conn-cancel title="Close without saving">Cancel</button>
          <button class="btn neutral conn-f-test" data-conn-test title="Connect and authenticate with what is typed above — nothing is saved and no message is sent">Test connection</button>
          <button class="btn${extraLabel ? " neutral" : ""}" data-conn-save title="${create ? "Add this worker" : "Save the worker changes"}">${create ? "Add worker" : "Save"}</button>
          ${extraLabel ? `<button class="btn" data-conn-extra title="${create ? "Add this worker and retry the parked task" : "Save the changes and retry the parked task"}">${esc(extraLabel)}</button>` : ""}
        </div>
      </div>`;
    document.body.appendChild(ov);

    const providerSel = ov.querySelector("#conn-provider");
    const endpointIn = ov.querySelector("#conn-endpoint");
    const senderIn = ov.querySelector("#conn-sender");
    const mailboxIn = ov.querySelector("#conn-mailbox");
    const scannerIn = ov.querySelector("#conn-scanner");
    const modelIn = ov.querySelector("#conn-model");
    const toolsIn = ov.querySelector("#conn-tools");
    const credRefIn = ov.querySelector("#conn-credref");
    const connStrIn = ov.querySelector("#conn-connstr");
    const enabledIn = ov.querySelector("#conn-enabled");
    const formLookupsIn = ov.querySelector("#conn-formlookups");
    const testOut = ov.querySelector(".conn-test-result");

    // The kind's shape as stored, read once: it says whether this kind has a provider
    // select at all, and with which options.
    const sh0 = workerShape(c.kind, c.provider);
    // The live shape follows that select for the kinds that have one — mail's transport
    // and an agent's wire format both decide which other fields are needed.
    const shape = () => workerShape(c.kind, sh0.provider ? providerSel.value : c.provider);
    // Options first: the select is empty in the markup so one list per kind can fill it,
    // rather than the form offering SMTP to an agent.
    providerSel.innerHTML = sh0.providerOptions
      .map(([v, l]) => `<option value="${v}"${(c.provider || sh0.providerOptions[0]?.[0]) === v ? " selected" : ""}>${esc(l)}</option>`)
      .join("");
    const sync = () => {
      const sh = shape();
      const show = (sel, on) => { const el = ov.querySelector(sel); if (el) el.style.display = on ? "" : "none"; };
      show(".conn-f-provider", sh.provider);
      show(".conn-f-model", sh.model);
      show(".conn-f-tools", sh.tools);
      ov.querySelector(".conn-provider-label").textContent = sh0.model ? "Wire format" : "Provider";
      if (modelIn) modelIn.placeholder = sh.modelPlaceholder || "";
      show(".conn-f-endpoint", sh.endpoint);
      show(".conn-f-sender", sh.sender);
      show(".conn-f-mailbox", sh.mailbox);
      show(".conn-f-scanner", sh.scanner);
      show(".conn-f-credref", sh.credRef !== "none");
      // Two fields the edit dialog has no business showing. The name is the heading
      // when it is fixed and already stored; on a create it is what the operator is
      // about to commit to, so it is on the form, disabled, where it can be read back.
      // A connection string is a SQL worker's whole configuration and is sealed into
      // the vault on the way in (ADR-0188) — so there is one to type on a create and
      // never one to show back on an edit.
      show(".conn-f-name", create);
      show(".conn-f-connstr", create && sh.sql);
      show(".conn-enabled", !create);
      show(".conn-formlookups", !create && sh.formLookups);
      show(".conn-f-test", sh.test);
      endpointIn.placeholder = sh.endpointPlaceholder;
      ov.querySelector(".conn-credref-label").textContent = sh.credRefLabel;
      credRefIn.placeholder = sh.credRefPlaceholder;
      connStrIn.placeholder = sh.dsnPlaceholder;
      ov.querySelector(".conn-hint").innerHTML = sh.hint;
      fillWorkerFieldInfo(ov, c.kind, sh0.provider ? providerSel.value : c.provider);
    };
    providerSel.addEventListener("change", sync);
    sync();

    ov.querySelector("[data-conn-test]").addEventListener("click", async (e) => {
      const btn = e.currentTarget;
      testOut.hidden = false;
      testOut.className = "conn-test-result muted";
      testOut.textContent = "Checking…";
      btn.disabled = true;
      try {
        // On an edit, a SQL worker is checked through the vault reference it already
        // has: the dialog never shows a connection string back, so there is nothing
        // typed here to check instead. Which is the case that matters — an operator
        // opens this dialog because a worker *stopped* working. On a create the string
        // is right there on the form, and checking it before it is sealed is the last
        // moment the operator can still fix it in the field they are looking at.
        const res = await api("POST", "/api/v1/connectors/test", {
          name: c.name, kind: c.kind, provider: providerSel.value,
          endpoint: endpointIn.value.trim(), sender: senderIn.value.trim(),
          credentialsRef: credRefIn.value.trim(),
          connectionString: create && shape().sql ? connStrIn.value.trim() : "",
        });
        testOut.className = "conn-test-result " + (res.ok ? "ok" : "err");
        testOut.textContent = (res.ok ? "✓ " : "✕ ") + (res.detail || (res.ok ? "Works." : "Failed."));
      } catch (err) {
        testOut.className = "conn-test-result err";
        testOut.textContent = "✕ " + (err && err.message ? err.message : err);
      } finally { btn.disabled = false; }
    });

    const close = (value) => { ov.remove(); document.removeEventListener("keydown", onKey); resolve(value); };
    const onKey = (e) => { if (e.key === "Escape") close(null); };
    // A create goes through workerCreateBody, the same function the Console's add form
    // posts through, rather than assembling a second body here — "which fields does a
    // create carry" is one decision (ADR-0160), and two copies of it is how the Console
    // and this dialog would come to disagree about, say, an agent's model. The form it
    // reads is synthesized from what this kind actually shows: a hidden field carries no
    // value here, so nothing a shape hides can reach the server.
    const createBody = (sh) => {
      const f = new FormData();
      f.set("name", c.name || "");
      f.set("kind", c.kind || "");
      if (sh.provider) f.set("provider", providerSel.value);
      if (sh.endpoint) f.set("endpoint", endpointIn.value.trim());
      if (sh.sender) f.set("sender", senderIn.value.trim());
      if (sh.mailbox) f.set("mailboxEndpoint", mailboxIn.value.trim());
      if (sh.scanner) f.set("scanner", scannerIn.value.trim());
      if (sh.model) f.set("model", modelIn.value.trim());
      if (sh.tools) f.set("tools", toolsIn.value);
      if (sh.credRef !== "none") f.set("credentialsRef", credRefIn.value.trim());
      if (sh.sql) f.set("connectionString", connStrIn.value.trim());
      return workerCreateBody(f);
    };

    // The patch carries every field this kind and provider actually use — the server
    // re-runs the kind's full validation on the resulting record (ADR-0160), so it has
    // to see what the operator is looking at. A field the shape hides is *omitted*,
    // not sent empty: a SharePoint worker's endpoint is an optional override of the
    // Graph API base that the dialog does not offer, and sending "" for it would
    // silently delete it. Where a value genuinely has to go (switching to the preview
    // transport, which dials nothing) the server clears it, because that is a rule
    // about the provider and not about which fields a form drew.
    const submit = (extra) => {
      const sh = shape();
      if (create) {
        close({ body: createBody(sh), extra });
        return;
      }
      const patch = { enabled: enabledIn.checked };
      if (sh.formLookups) patch.formLookups = formLookupsIn.checked;
      if (sh.endpoint) patch.endpoint = endpointIn.value.trim();
      if (sh.credRef !== "none") patch.credentialsRef = credRefIn.value.trim();
      if (sh.mail) {
        patch.provider = providerSel.value;
        patch.sender = senderIn.value.trim();
        // The IMAP endpoint is SMTP's alone. Hidden for any other provider, it is left
        // out like every hidden field; the server clears it when the provider changes.
        if (sh.mailbox) patch.mailboxEndpoint = mailboxIn.value.trim();
        if (sh.scanner) patch.scanner = scannerIn.value.trim();
      }
      if (sh.model) {
        patch.provider = providerSel.value;
        patch.model = modelIn.value.trim();
      }
      // The whole list, so that removing a line removes the permission.
      if (sh.tools) patch.tools = parseToolGrants(toolsIn.value);
      // Switching a SharePoint Worker to the mockup or back; the server clears the
      // credential reference the mockup does not use.
      if (c.kind === "sharepoint") patch.provider = providerSel.value;
      close({ patch, extra });
    };

    document.addEventListener("keydown", onKey);
    ov.querySelector("[data-conn-cancel]").addEventListener("click", () => close(null));
    ov.querySelector("[data-conn-save]").addEventListener("click", () => submit(false));
    const extraBtn = ov.querySelector("[data-conn-extra]");
    if (extraBtn) extraBtn.addEventListener("click", () => submit(true));
    ov.addEventListener("click", (e) => { if (e.target === ov) close(null); });
    // Focus what this kind is most often opened to change: an agent's model, a mail
    // worker's transport, everything else its endpoint. On a create the same holds,
    // except for the kinds with no endpoint to type — there the credential is the
    // configuration, so that is where the cursor belongs.
    const first = sh0.model ? modelIn : (c.kind === "mail" ? providerSel : endpointIn);
    (create && first === endpointIn && !sh0.endpoint ? credRefIn : first).focus();
  });
}

// workerUsageHTML says what a worker is *for*, read off the deployed models
// rather than remembered: the processes whose tasks resolve through it, and how many
// instances are running on them. It is what makes Delete a decision rather than a
// click (ADR-0163) — and it is the same set the server refuses the delete with, so
// the row and the refusal cannot tell different stories.
//
// It is a *count*, with the list one click behind it in openWorkerUsage. Inline,
// the list was the row: a mail worker twenty-one deployed definitions reference drew
// fourteen wrapped lines of links, and the endpoint, the status pill and the actions
// beside them were pushed apart by it — on the one row where something is actually
// wrong, that is the row you cannot read. The numbers are what a scan needs; which
// processes is what a decision needs, and a decision has a click to spare.
export function workerUsageHTML(usedBy) {
  if (!usedBy || !usedBy.length) {
    return `<div class="muted conn-usage">Referenced by no deployed process</div>`;
  }
  const { defs, procs, live } = usageCounts(usedBy);
  // Definitions and processes are different numbers and mean different things: a model
  // deployed five times is five definitions of one process, and saying "used by 21
  // processes" for eight of them would overstate the blast radius. They collapse into
  // one phrase only when they agree.
  const head = procs === defs
    ? `Used by <b>${defs}</b> deployed process${defs === 1 ? "" : "es"}`
    : `Used by <b>${procs}</b> process${procs === 1 ? "" : "es"} &middot; <b>${defs}</b> deployed versions`;
  const running = live
    ? ` &middot; <b>${live}</b> running instance${live === 1 ? "" : "s"}`
    : "";
  return `<div class="conn-usage"><button type="button" class="conn-usage-btn" data-usage
    title="Which deployed processes resolve through this worker — and what deleting it would park">${head}${running}<span class="conn-usage-more" aria-hidden="true">&rsaquo;</span></button></div>`;
}

// usageCounts reduces the raw list to the three numbers the row has room for: how many
// deployed definitions resolve through the worker, how many distinct processes those
// are, and how many instances are running on them.
function usageCounts(usedBy) {
  return {
    defs: usedBy.length,
    procs: new Set(usedBy.map((u) => u.processId || u.name || String(u.processDefKey))).size,
    live: usedBy.reduce((n, u) => n + (u.activeInstances || 0), 0),
  };
}

// groupUsage collapses the definitions into one entry per process, newest version
// first. The server sends one row per deployed definition in definition-key order —
// which for a model redeployed all afternoon is the same name repeated with a rising
// version, and reading that list is counting. Grouped, the answer to "does anything
// still run on it" is the group's own line.
//
// Group order stays the server's (first appearance); only the versions inside a group
// are reversed, so the current one leads.
function groupUsage(usedBy) {
  const groups = [];
  const byKey = new Map();
  for (const u of usedBy) {
    const key = u.processId || u.name || String(u.processDefKey);
    let g = byKey.get(key);
    if (!g) {
      g = { key, name: u.name || u.processId || key, processId: u.processId || "", versions: [], live: 0 };
      byKey.set(key, g);
      groups.push(g);
    }
    g.versions.push(u);
    g.live += u.activeInstances || 0;
  }
  for (const g of groups) g.versions.sort((a, b) => (b.version || 0) - (a.version || 0));
  return groups;
}

// openWorkerUsage opens the list the row's count stands for: every deployed process
// that resolves through this worker, grouped by process, each version linking to its
// Operations page and carrying the elements whose tasks resolve through it and the
// instances running on it right now.
//
// It reads what is already on the record — the same usedBy the row counted and the same
// set the delete refusal names — so it opens instantly and cannot disagree with either.
// Returns the overlay so a caller (or a test) can close it.
export function openWorkerUsage({ worker }) {
  const c = worker || {};
  const usedBy = c.usedBy || [];
  const groups = groupUsage(usedBy);
  const { defs, procs, live } = usageCounts(usedBy);
  // A filter earns its line only once scanning stops being enough. Below that it is one
  // more thing to look past on the way to a list you can already see all of.
  const filtered = groups.length > 6;

  const verHTML = (u) => `<a class="usage-ver" href="#/operations/p/${esc(String(u.processDefKey))}"
      title="Open this version in Operations">
      <span class="usage-ver-v">v${esc(String(u.version))}</span>
      <span class="usage-el">${(u.elements || []).length ? esc((u.elements || []).join(", ")) : "—"}</span>
      ${u.activeInstances ? `<span class="pill ok usage-live">${u.activeInstances} running</span>` : ""}
    </a>`;
  const groupHTML = (g) => `<div class="usage-group" data-usage-text="${esc(
      `${g.name} ${g.processId} ${g.versions.map((u) => "v" + u.version + " " + (u.elements || []).join(" ")).join(" ")}`.toLowerCase())}">
      <div class="usage-group-head">
        <b>${esc(g.name)}</b>
        ${g.processId && g.processId !== g.name ? `<span class="chip">${esc(g.processId)}</span>` : ""}
        <span class="muted small">${g.versions.length} deployed version${g.versions.length === 1 ? "" : "s"}${
          g.live ? ` &middot; ${g.live} running` : ""}</span>
      </div>
      ${g.versions.map(verHTML).join("")}
    </div>`;

  const ov = document.createElement("div");
  ov.className = "modal-ov";
  ov.innerHTML = `
    <div class="modal usage-modal" role="dialog" aria-modal="true" aria-labelledby="usage-title">
      <div class="modal-head">
        <h2 id="usage-title">Used by &middot; ${esc(c.name || "")}</h2>
        <button type="button" class="icon-btn" data-usage-x aria-label="Close" title="Close">&#10005;</button>
      </div>
      <div class="modal-body">
        <p class="muted usage-intro">${procs === defs
          ? `<b>${defs}</b> deployed process${defs === 1 ? "" : "es"}`
          : `<b>${procs}</b> process${procs === 1 ? "" : "es"} in <b>${defs}</b> deployed versions`} resolve
          through this worker${live ? `, with <b>${live}</b> instance${live === 1 ? "" : "s"} running on them` : ""}.
          Each version links to its Operations page and names the tasks that resolve here.</p>
        ${filtered ? `<input type="text" class="usage-filter" data-usage-filter placeholder="Filter processes…" autocomplete="off" spellcheck="false"/>` : ""}
        <div data-usage-list>${groups.map(groupHTML).join("")}</div>
        <p class="usage-empty" data-usage-none hidden>No process matches that.</p>
      </div>
      <div class="modal-foot">
        <span class="muted small">Deleting this worker parks these tasks with
          &ldquo;no worker registered as ${esc(c.name || "")}&rdquo; until one of the same name
          and kind exists again.</span>
        <button type="button" class="btn" data-usage-done title="Close this dialog">Done</button>
      </div>
    </div>`;
  document.body.appendChild(ov);

  const close = () => { ov.remove(); document.removeEventListener("keydown", onKey); };
  const onKey = (e) => { if (e.key === "Escape") close(); };
  document.addEventListener("keydown", onKey);
  ov.addEventListener("mousedown", (e) => { if (e.target === ov) close(); });
  ov.querySelector("[data-usage-x]").addEventListener("click", close);
  ov.querySelector("[data-usage-done]").addEventListener("click", close);
  // A version link navigates the console underneath; leaving the dialog standing over
  // the page it just moved to would be a dialog about a worker you can no longer see.
  for (const a of ov.querySelectorAll(".usage-ver")) a.addEventListener("click", close);

  const filter = ov.querySelector("[data-usage-filter]");
  if (filter) {
    const none = ov.querySelector("[data-usage-none]");
    filter.addEventListener("input", () => {
      const q = filter.value.trim().toLowerCase();
      let shown = 0;
      for (const g of ov.querySelectorAll(".usage-group")) {
        const hit = !q || (g.dataset.usageText || "").includes(q);
        g.hidden = !hit;
        if (hit) shown++;
      }
      none.hidden = shown > 0;
    });
    filter.focus();
  } else {
    ov.querySelector("[data-usage-done]").focus();
  }
  return ov;
}

// deleteWorkerFlow asks, then deletes — and when the server refuses because deployed
// models still reference the worker (ADR-0163), asks the *second* question with the
// answer in hand: these processes, this many instances running, their tasks will park
// with "no worker registered" until it exists again. Resolves true when the
// worker was actually deleted, so the caller reloads only then.
//
// Two prompts rather than one pre-flight check: the usage shown on the row may be
// stale by the time the button is pressed, and the server is the one that decides.
export async function deleteWorkerFlow({ api, worker }) {
  const c = worker || {};
  if (!window.confirm(`Delete worker "${c.name}"?`)) return false;
  const url = "/api/v1/connectors/" + encodeURIComponent(c.id);
  try {
    await api("DELETE", url);
    return true;
  } catch (err) {
    const used = err && err.body && err.body.usedBy;
    if (!used || !used.length) throw err;
    const lines = used.map((u) => `  \u2022 ${u.name || u.processId} v${u.version}${
      u.activeInstances ? ` (${u.activeInstances} running)` : ""} \u2014 ${(u.elements || []).join(", ")}`).join("\n");
    if (!window.confirm(
      `"${c.name}" is referenced by ${used.length} deployed process${used.length === 1 ? "" : "es"}:\n\n${lines}\n\n` +
      `Deleting it parks those tasks with "no worker registered as ${c.name}" until a worker of the same name and Worker Type exists again.\n\nDelete anyway?`)) {
      return false;
    }
    await api("DELETE", url + "?force=true");
    return true;
  }
}

// --- Checking a worker from the row -----------------------------------------
//
// The check has two modes, and they are not degrees of the same thing: a probe
// connects, upgrades and authenticates and stops at the door, and a send puts a
// real message in a real person's inbox. The server tells them apart by whether
// `to` is empty (api/connectors.go), which is the right contract for an API and was
// the wrong question to put to a person: it was asked as a window.prompt saying
// "leave empty to only check the connection", so "stop at the door" had to be
// expressed by typing nothing into the same box that means "send mail to this
// address", and a stray character sent it.
//
// And a prompt is refusable. A sandboxed frame, or the "prevent this page from
// creating additional dialogs" box somebody ticks once, makes window.prompt return
// null without opening — indistinguishable from Cancel, so the check silently did
// not happen on a page where the operator had just asked for it. A dialog the page
// draws itself cannot be suppressed by the browser and cannot be mistaken for a
// cancellation.

// askTestRecipient resolves to the recipient the operator chose — "" for a probe —
// or null if they cancelled.
function askTestRecipient(c) {
  return new Promise((resolve) => {
    const ov = document.createElement("div");
    ov.className = "modal-ov";
    ov.innerHTML = `
      <div class="modal confirm-modal" role="dialog" aria-modal="true" aria-label="Check worker">
        <div class="modal-head"><h2>Check "${esc(c.name || "")}"</h2></div>
        <div class="modal-body">
          <label class="field"><span>What to check</span>
            <select id="wt-mode">
              <option value="probe">The connection and the credential</option>
              <option value="send">Send a real test message</option>
            </select></label>
          <label class="field" id="wt-to-field" hidden><span>To</span>
            <input id="wt-to" type="email" autocomplete="off" placeholder="name@example.org"/></label>
          <p class="muted small" id="wt-what"></p>
        </div>
        <div class="modal-foot">
          <button class="btn neutral" data-wt-cancel>Cancel</button>
          <button class="btn" data-wt-go>Check</button>
        </div>
      </div>`;
    document.body.appendChild(ov);

    const mode = ov.querySelector("#wt-mode");
    const toField = ov.querySelector("#wt-to-field");
    const toIn = ov.querySelector("#wt-to");
    const what = ov.querySelector("#wt-what");
    const go = ov.querySelector("[data-wt-go]");

    // What each mode actually does, said where the choice is made. A probe proves
    // the worker can be reached and admitted; only a send proves the provider does
    // something with a message — and only a send is visible to somebody else.
    const sync = () => {
      const sending = mode.value === "send";
      toField.hidden = !sending;
      go.textContent = sending ? "Send" : "Check";
      what.textContent = sending
        ? "A message arrives in that inbox, from this worker. Nothing is stored and no process runs."
        : "Connect, authenticate, disconnect. Nothing is sent and nobody is written to.";
      if (sending) toIn.focus();
    };
    mode.addEventListener("change", sync);
    sync();

    let settled = false;
    const close = (value) => {
      if (settled) return;
      settled = true;
      ov.remove();
      document.removeEventListener("keydown", onKey);
      resolve(value);
    };
    const submit = () => {
      if (mode.value !== "send") { close(""); return; }
      const to = toIn.value.trim();
      // Checked here and not only at the provider: a send with a malformed address
      // fails somewhere inside the provider's error vocabulary, and the operator
      // reads that as "the worker is broken" rather than as "that is not an address".
      if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(to)) { toIn.focus(); toIn.select(); return; }
      close(to);
    };
    const onKey = (e) => {
      if (e.key === "Escape") { e.preventDefault(); close(null); return; }
      if (e.key === "Enter" && ov.contains(document.activeElement)) { e.preventDefault(); submit(); }
    };
    document.addEventListener("keydown", onKey);
    ov.addEventListener("mousedown", (e) => { if (e.target === ov) close(null); });
    ov.querySelector("[data-wt-cancel]").addEventListener("click", () => close(null));
    go.addEventListener("click", submit);
    mode.focus();
  });
}

// testWorkerFlow is the row's "Check…": ask a mail worker what kind of check this
// is, run it, and say what came back. Resolves true when the worker answered ok,
// false on a failure or a cancellation — the caller reloads nothing either way,
// since a check changes no state.
//
// It lives here rather than in app.js for the reason the delete flow does: app.js
// boots the whole console on import, so anything left inside it is only ever
// exercised by hand — and what this decides (which mode was chosen, whether an
// address is an address, what reaches the server) is worth exercising.
export async function testWorkerFlow({ api, toast, worker }) {
  const c = worker || {};
  let to = "";
  // Only mail has a second half: every other Worker Type's check dials and stops,
  // because the equivalent of "send one to see" would be running a statement.
  if (c.kind === "mail") {
    to = await askTestRecipient(c);
    if (to === null) return false;
  }
  // A check can take seconds and the menu it was started from is already gone, so
  // without a word here nothing at all happens until the result lands.
  toast(`Checking "${c.name}"…`);
  try {
    const res = await api("POST", "/api/v1/connectors/test", {
      name: c.name, kind: c.kind, provider: c.provider, endpoint: c.endpoint,
      sender: c.sender, credentialsRef: c.credentialsRef, to,
    });
    toast(res.detail || (res.ok ? "Worker works" : "Check failed"), res.ok ? "ok" : "warn");
    return !!res.ok;
  } catch (err) {
    toast("Check failed: " + (err && err.message ? err.message : err), "warn");
    return false;
  }
}
