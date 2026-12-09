package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/pblumer/atlas/compiler"
	"github.com/pblumer/atlas/connector/ad"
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
	"github.com/pblumer/atlas/connector/remedy"
	"github.com/pblumer/atlas/connector/rest"
	"github.com/pblumer/atlas/connector/s3"
	"github.com/pblumer/atlas/connector/scim"
	"github.com/pblumer/atlas/connector/sharepoint"
	"github.com/pblumer/atlas/connector/sharepointserver"
	"github.com/pblumer/atlas/connector/soap"
	"github.com/pblumer/atlas/connector/sqldb"
	"github.com/pblumer/atlas/connector/teamsphone"
	"github.com/pblumer/atlas/connector/temis"
	"github.com/pblumer/atlas/connector/webscrape"
	"github.com/pblumer/atlas/connector/wikiwikibangbang"
)

// The engine→worker payload contract (ADR-0168): when a worker leases a worker
// job, the engine has already resolved the task's authored detail against the
// instance's variables, and only the resulting *values* travel. The credential and
// the endpoint stay with the worker.
//
// resolveConnectorTask is one switch with an arm per Worker Type, and each arm
// names the exact field set its kind puts on the wire. That field set is a contract
// with the worker on the far side: rename a key here and the worker reads a zero
// value, with nothing failing at compile time on either side. Only mail and csv had
// a test that leased a real job and looked at the payload, so the other arms could
// have been renamed silently.
//
// These pin one lease per kind: the payload arrives, it carries the kind's own name,
// and the fields a worker dereferences are populated from what the model authored.

// connectorTaskModel is the smallest model that puts one leasable worker job in
// the queue: a start event, one service task carrying the authored element, an end.
func connectorTaskModel(procID, element string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
                  xmlns:atlas="http://atlas/schema/1.0" id="defs-%s">
  <bpmn:process id="%s" isExecutable="true">
    <bpmn:startEvent id="s"/>
    <bpmn:serviceTask id="t">
      <bpmn:extensionElements>%s</bpmn:extensionElements>
    </bpmn:serviceTask>
    <bpmn:endEvent id="e"/>
    <bpmn:sequenceFlow id="f1" sourceRef="s" targetRef="t"/>
    <bpmn:sequenceFlow id="f2" sourceRef="t" targetRef="e"/>
  </bpmn:process>
</bpmn:definitions>`, procID, procID, element)
}

// leaseConnectorPayload deploys a one-task model, starts an instance of it, and
// leases the job as an external worker would — returning the worker payload the
// engine resolved for it. Every offloadable kind is offloaded so that each kind is
// leasable from outside rather than served in process.
func leaseConnectorPayload(t *testing.T, procID, element, jobType, variables string) connectorPayload {
	t.Helper()
	srv, _ := newValidateServer(t, WithOffloadedConnectorKinds(offloadableKindNames()))

	code, raw := serveInternal(t, srv, http.MethodPost, "/api/v1/deployments",
		connectorTaskModel(procID, element), "application/xml")
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("deploy %s: status=%d body=%s", procID, code, raw)
	}
	code, raw = serveInternal(t, srv, http.MethodPost, "/api/v1/processes/1/instances",
		variables, "application/json")
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("create instance for %s: status=%d body=%s", procID, code, raw)
	}

	code, raw = serveInternal(t, srv, http.MethodPost, "/api/v1/jobs/activate",
		fmt.Sprintf(`{"type":%q,"worker":"w1"}`, jobType), "application/json")
	if code != http.StatusOK {
		t.Fatalf("lease %s: status=%d body=%s", jobType, code, raw)
	}
	var out struct {
		Jobs []struct {
			Connector *connectorPayload `json:"connector"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode lease of %s: %v (%s)", jobType, err, raw)
	}
	if len(out.Jobs) != 1 {
		t.Fatalf("leased %d jobs of type %s, want 1; body=%s", len(out.Jobs), jobType, raw)
	}
	if out.Jobs[0].Connector == nil {
		t.Fatalf("%s job leased with no worker payload: the worker has nothing to act on", jobType)
	}
	return *out.Jobs[0].Connector
}

// TestEachConnectorKindResolvesItsOwnPayload walks the kinds whose arm had no lease
// behind it. Each asserts the kind name the worker dispatches on, plus the fields it
// dereferences — including at least one resolved from a FEEL expression, since
// resolving against the instance's variables is the whole reason this happens in the
// engine rather than at the worker.
func TestEachConnectorKindResolvesItsOwnPayload(t *testing.T) {
	const vars = `{"variables":{"userDN":"cn=ada,dc=example,dc=com","tenant":"contoso","impact":"2-Significant","ldifText":"dn: cn=ada\\nobjectClass: person"}}`

	for _, tc := range []struct {
		name    string
		element string
		jobType string
		want    string         // payload kind, which is what the worker dispatches on
		fields  map[string]any // fields a worker reads, and what the model authored
		// variables overrides the shared set for a case that needs its own. A kind
		// whose payload is *every* variable the task sees — clio's write body — reads
		// the shared set exactly, so a case that merely needed one more expression
		// would otherwise change what an unrelated case asserts.
		variables string
	}{
		{
			name:    "rest",
			element: `<atlas:restConnector method="post" url="https://api.example.com/customers" resultVariable="created"/>`,
			jobType: compiler.RestJobType,
			want:    "rest",
			fields:  map[string]any{"method": "POST", "url": "https://api.example.com/customers"},
		},
		{
			name:    "ad",
			element: `<atlas:adConnector url="ldaps://dc.example.com" operation="add-group-member" dn="cn=Admins,dc=example,dc=com" memberDN="=userDN"/>`,
			jobType: compiler.AdJobType,
			want:    "ad",
			// memberDN is authored as a FEEL expression: the engine resolved it
			// against the instance's variables before the payload left.
			fields: map[string]any{"operation": "add-group-member", "memberDN": "cn=ada,dc=example,dc=com"},
		},
		{
			// A task that names a Console-configured directory instead of carrying its
			// own url (ADR-0206). The *name* is what has to travel: the worker holds
			// that directory's URL and bind credentials under it, so a payload that
			// dropped the name would leave the worker with nothing to dial.
			name:    "ad-named-directory",
			element: `<atlas:adConnector connector="prod-forest" operation="disable" dn="cn=Arno,dc=example,dc=com"/>`,
			jobType: compiler.AdJobType,
			want:    "ad",
			fields:  map[string]any{"connector": "prod-forest", "operation": "disable"},
		},
		{
			// The search a membership change does first. The scope travels with it,
			// because "is this group anywhere under here" and "is it directly under
			// here" are different questions (ADR-0166, amended a fifth time).
			name:    "ad-search",
			element: `<atlas:adConnector url="ldaps://dc.example.com" operation="search" baseDN="ou=groups,dc=example,dc=com" scope="one" filter="(cn=Vertrieb)" resultVariable="gruppe"/>`,
			jobType: compiler.AdJobType,
			want:    "ad",
			fields: map[string]any{
				"operation": "search", "baseDN": "ou=groups,dc=example,dc=com",
				"scope": "one", "filter": "(cn=Vertrieb)", "resultVariable": "gruppe",
			},
		},
		{
			// A clio write. The event *body* is the one payload field no worker could
			// reconstruct: it is the task's input mappings, or every variable it sees,
			// which lives only in engine state (ADR-0036/0174). The idempotency key
			// travels for the same reason REST's does — it is the job key, and a retry
			// must write the same event once.
			name:    "clio-write",
			element: `<atlas:clioConnector connector="events" operation="write" subject="/kunden/42" eventType="kunde.angelegt"/>`,
			jobType: compiler.ClioWriteJobType,
			want:    "clio",
			fields: map[string]any{
				"connector": "events", "operation": "write",
				"subject": "/kunden/42", "eventType": "kunde.angelegt",
				"data": map[string]any{
					"userDN": "cn=ada,dc=example,dc=com", "tenant": "contoso",
					"impact": "2-Significant", "ldifText": `dn: cn=ada\nobjectClass: person`,
				},
			},
		},
		{
			// A clio read: no body, a limit, and a result variable — the half a write
			// does not have, and the half the worker writes back.
			name:    "clio-read",
			element: `<atlas:clioConnector connector="events" operation="read" subject="/kunden/42" limit="25" resultVariable="ereignisse"/>`,
			jobType: compiler.ClioReadJobType,
			want:    "clio",
			fields: map[string]any{
				"connector": "events", "operation": "read", "subject": "/kunden/42",
				"limit": float64(25), "resultVariable": "ereignisse",
			},
		},
		{
			name:    "webscrape",
			element: `<atlas:webscrapeConnector url="https://example.com" selector=".price" resultVariable="hits"/>`,
			jobType: compiler.WebScrapeJobType,
			want:    "webscrape",
			fields:  map[string]any{"url": "https://example.com", "selector": ".price"},
		},
		{
			// A feed scrape. format and maxItems are compile-time structural data
			// (ADR-0190) and decide what the worker *does*: without the format it
			// fetches the feed as HTML and applies a CSS selector to XML.
			name:    "webscrape-feed",
			element: `<atlas:webscrapeConnector url="https://example.com/rss" format="rss" maxItems="15" plainText="true" resultVariable="schlagzeilen"/>`,
			jobType: compiler.WebScrapeJobType,
			want:    "webscrape",
			fields: map[string]any{
				"url": "https://example.com/rss", "format": "rss", "maxItems": float64(15),
				"plainText": true,
			},
		},
		{
			// A structured HTML scrape. The field list decides the result's *shape*:
			// a worker that receives the item selector without the fields returns the
			// items' text as strings, and the model reads .zins off a string
			// (ADR-0231).
			name: "webscrape-fields",
			element: `<atlas:webscrapeConnector url="https://example.com/zinsen" selector="tr.row" absoluteLinks="true" resultVariable="zinsen">` +
				`<atlas:scrapeField name="laufzeit" selector="td.term"/>` +
				`<atlas:scrapeField name="link" selector="a" attribute="href"/>` +
				`</atlas:webscrapeConnector>`,
			jobType: compiler.WebScrapeJobType,
			want:    "webscrape",
			fields: map[string]any{
				"url": "https://example.com/zinsen", "selector": "tr.row", "absoluteLinks": true,
				"fields": []any{
					map[string]any{"name": "laufzeit", "selector": "td.term"},
					map[string]any{"name": "link", "selector": "a", "attribute": "href"},
				},
			},
		},
		{
			name:    "entra",
			element: `<atlas:entraConnector connector="=tenant" operation="list-users" resultVariable="users"/>`,
			jobType: compiler.EntraJobType,
			want:    "entra",
			// The worker *name* travels, never the client secret (ADR-0168), and
			// the name itself may be authored as FEEL.
			fields: map[string]any{"connector": "contoso", "operation": "list-users"},
		},
		{
			// The operation and its values travel — a FEEL list stays a list, and a
			// setting the model left out does not travel, so the worker can tell it from
			// one the model named — while the tenant's app certificate does not exist
			// here to travel.
			name:      "teamsphone",
			variables: `{"variables":{"agentIds":["a-1","a-2"]}}`,
			element:   `<atlas:teamsPhoneConnector connector="contoso" operation="ensure-call-queue" name="CQ Support" resourceAccountId="ra-1" agents="=agentIds" resultVariable="queue"/>`,
			jobType:   compiler.TeamsPhoneJobType,
			want:      "teamsphone",
			fields: map[string]any{
				"connector": "contoso", "operation": "ensure-call-queue", "resultVariable": "queue",
				"args": map[string]any{
					"name": "CQ Support", "resourceAccountId": "ra-1", "agents": []any{"a-1", "a-2"},
				},
			},
		},
		{
			name:    "remedy",
			element: `<atlas:remedyConnector connector="helix-itsm" form="HPD:IncidentInterface_Create" resultVariable="incidentNumber"><atlas:remedyField name="Description" value="Disk full on server"/><atlas:remedyField name="Impact" value="=impact"/></atlas:remedyConnector>`,
			jobType: compiler.RemedyJobType,
			want:    "remedy",
			fields:  map[string]any{"connector": "helix-itsm", "form": "HPD:IncidentInterface_Create"},
		},
		{
			name:    "ldif",
			element: `<atlas:ldifConnector format="ldif" source="ldifText" resultVariable="entries"/>`,
			jobType: compiler.LdifJobType,
			want:    "ldif",
			fields:  map[string]any{"format": "ldif"},
		},
		{
			name:    "postgres",
			element: `<atlas:postgresConnector connector="hr-db" operation="query" statement="SELECT 1" resultVariable="rows"/>`,
			jobType: compiler.PostgresJobType,
			// The SQL arm is shared by all three products and reports which one it is
			// in the payload kind, so a worker holding one DSN cannot be handed
			// another product's statement.
			want:   "postgres",
			fields: map[string]any{"connector": "hr-db", "operation": "query", "statement": "SELECT 1", "product": "postgres"},
		},
		{
			// Google Sheets. The Worker's *name* travels and the service-account
			// private key does not — it is a worker record and a vault secret, which
			// the worker resolves for itself (ADR-0235).
			//
			// Two fields here exist only because the engine resolved them. The
			// spreadsheet was authored as the URL a person copies out of the browser
			// and leaves as a bare id, because a worker that had to strip /edit#gid=0
			// would be re-deciding what the model meant. And `values` was a FEEL
			// variable holding rows: what travels is [][]any, already projected, so a
			// worker never has to know what a FEEL context is.
			name:      "googlesheets",
			variables: `{"variables":{"sheetUrl":"https://docs.google.com/spreadsheets/d/1AbCdEfGh/edit#gid=0","zeilen":[["Ada","Lovelace"]]}}`,
			element:   `<atlas:googleSheetsConnector connector="acme" operation="append-row" spreadsheet="=sheetUrl" range="Eingang!A:B" values="=zeilen" resultVariable="antwort"/>`,
			jobType:   compiler.GoogleSheetsJobType,
			want:      "googlesheets",
			fields: map[string]any{
				"connector": "acme", "operation": "append-row",
				"spreadsheet": "1AbCdEfGh", "range": "Eingang!A:B",
				"values":         []any{[]any{"Ada", "Lovelace"}},
				"resultVariable": "antwort",
			},
		},
		{
			// LDAP authors its own server (ADR-0154), so the endpoint travels and the
			// credentials do not: bindSecretRef is a *reference* the worker resolves
			// against whatever secret store it has, which is the whole point of
			// keeping it a reference (ADR-0041/0168).
			name:      "ldap",
			variables: `{"variables":{"ldapFilter":"(uid=ada)"}}`,
			element:   `<atlas:ldapConnector url="ldaps://dir.example.com" bindDN="cn=svc,dc=example,dc=com" bindSecret="ldap-bind" operation="search" baseDN="ou=people,dc=example,dc=com" scope="sub" filter="=ldapFilter" resultVariable="treffer"/>`,
			jobType:   compiler.LdapJobType,
			want:      "ldap",
			fields: map[string]any{
				"url": "ldaps://dir.example.com", "operation": "search",
				"baseDN": "ou=people,dc=example,dc=com", "scope": "sub",
				"filter": "(uid=ada)", "bindSecretRef": "ldap-bind",
				"resultVariable": "treffer",
			},
		},
		{
			// SOAP is REST's arm exactly: everything about the call is model data and
			// travels resolved, while the credential behind `auth` stays a reference.
			// The body is the field that had to be resolved here — it is a FEEL
			// expression over the instance's variables, and a worker has no scope
			// chain to evaluate one against.
			name:      "soap",
			variables: `{"variables":{"soapBody":"<GetRate><ccy>EUR</ccy></GetRate>"}}`,
			element:   `<atlas:soapConnector endpoint="https://example.com/svc" operation="GetRate" soapVersion="1.2" body="=soapBody" resultVariable="kurs"/>`,
			jobType:   compiler.SoapJobType,
			want:      "soap",
			fields: map[string]any{
				"endpoint": "https://example.com/svc", "operation": "GetRate",
				"body": "<GetRate><ccy>EUR</ccy></GetRate>", "resultVariable": "kurs",
			},
		},
		{
			// SharePoint names its instance and the Graph endpoint stays with the
			// worker — a URL is half a credential (ADR-0141/0168). requestId is the
			// job key, frozen at resolve time rather than recomputed where the retry
			// happens, so a retried job carries the key of the job it retries.
			name: "sharepoint",
			element: `<atlas:sharePointConnector connector="contoso" site="contoso.sharepoint.com,/sites/ops" list="Onboarding" resultVariable="angelegt">` +
				`<atlas:itemField name="Title" value="=userDN"/>` +
				`</atlas:sharePointConnector>`,
			jobType: compiler.SharePointJobType,
			want:    "sharepoint",
			fields: map[string]any{
				"connector": "contoso", "operation": "create-item", "site": "contoso.sharepoint.com,/sites/ops",
				"list":   "Onboarding",
				"fields": map[string]any{"Title": "cn=ada,dc=example,dc=com"},
			},
		},
		{
			// Every other operation rides its own job type — which a worker built before
			// operations existed does not lease — and the same arm: the operation and
			// the values it takes travel, the endpoint and the bundle do not.
			name: "sharepoint operation",
			element: `<atlas:sharePointConnector connector="contoso" operation="update-item" site="https://contoso.sharepoint.com/sites/ops" list="Onboarding" itemId="=itemNr" resultVariable="aktualisiert">` +
				`<atlas:itemField name="Status" value="Erledigt"/>` +
				`</atlas:sharePointConnector>`,
			variables: `{"variables":{"itemNr":"17"}}`,
			jobType:   compiler.SharePointOpsJobType,
			want:      "sharepoint",
			fields: map[string]any{
				"connector": "contoso", "operation": "update-item",
				"site": "https://contoso.sharepoint.com/sites/ops", "list": "Onboarding",
				"itemId": "17", "fields": map[string]any{"Status": "Erledigt"},
				"resultVariable": "aktualisiert",
			},
		},
		{
			// SCIM sends the authored operation and its operands, not the method and
			// URL derived from them: a parked job's payload is read by an operator,
			// and the derivation's own failure cases belong where both halves reach
			// them (ADR-0168).
			name:      "scim",
			variables: `{"variables":{"scimFilter":"userName eq \"ada\""}}`,
			element:   `<atlas:scimConnector baseUrl="https://idp.example.com/scim/v2" resource="Users" operation="search" filter="=scimFilter" resultVariable="konten"/>`,
			jobType:   compiler.ScimJobType,
			want:      "scim",
			fields: map[string]any{
				"operation": "search", "baseUrl": "https://idp.example.com/scim/v2",
				"resource": "Users", "filter": `userName eq "ada"`,
				"resultVariable": "konten",
			},
		},
		{
			// An ai task's question travels resolved; the endpoint, the credential and
			// the wire format never leave the Worker (ADR-0168, ADR-0041/0069). The
			// *model* does travel, because which model a step asks is what the step is
			// about rather than what the deployment is (ADR-0256) — which is the whole
			// reason two tasks can ask two models through one Worker.
			name:      "aitask",
			variables: `{"variables":{"betreff":"Dachsanierung"}}`,
			element: `<atlas:agentConnector connector="anthropic_pb" model="claude-haiku-4-5" ` +
				`prompt="=&quot;Klassifiziere: &quot; + betreff" resultVariable="kategorie"/>`,
			jobType: compiler.AiTaskJobType,
			want:    "agent",
			fields: map[string]any{
				"connector": "anthropic_pb", "model": "claude-haiku-4-5",
				"prompt": "Klassifiziere: Dachsanierung", "resultVariable": "kategorie",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instanceVars := vars
			if tc.variables != "" {
				instanceVars = tc.variables
			}
			got := leaseConnectorPayload(t, tc.name+"-proc", tc.element, tc.jobType, instanceVars)
			if got.Kind != tc.want {
				t.Errorf("payload kind = %q, want %q: the worker dispatches on this", got.Kind, tc.want)
			}
			for k, want := range tc.fields {
				// DeepEqual, not ==: a payload field can be a list (a scrape's item
				// fields), and comparing those with == panics rather than failing.
				if !reflect.DeepEqual(got.Fields[k], want) {
					t.Errorf("field %q = %#v, want %#v", k, got.Fields[k], want)
				}
			}
		})
	}
}

// scriptJobTaskModel is a script task authored in a general-purpose language, which
// is its own node type rather than a task (ADR-0047) but resolves through
// the same switch and for the same reason: the source lives in the compiled process
// and the variables it sees come from walking the scope chain, neither of which a
// worker has.
func scriptJobTaskModel() string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
                  xmlns:atlas="http://atlas/schema/1.0" id="defs-script">
  <bpmn:process id="script-proc" isExecutable="true">
    <bpmn:startEvent id="s"/>
    <bpmn:scriptTask id="t">
      <bpmn:extensionElements>
        <atlas:jobScript language="javascript" resultVariable="total">result = 1 + 1;</atlas:jobScript>
      </bpmn:extensionElements>
    </bpmn:scriptTask>
    <bpmn:endEvent id="e"/>
    <bpmn:sequenceFlow id="f1" sourceRef="s" targetRef="t"/>
    <bpmn:sequenceFlow id="f2" sourceRef="t" targetRef="e"/>
  </bpmn:process>
</bpmn:definitions>`
}

// What a script task needs on the far side is an interpreter, not a credential, so
// the source itself travels — the one payload where that is true.
func TestScriptJobTaskResolvesItsSource(t *testing.T) {
	srv, _ := newValidateServer(t, WithOffloadedConnectorKinds(offloadableKindNames()))

	code, raw := serveInternal(t, srv, http.MethodPost, "/api/v1/deployments",
		scriptJobTaskModel(), "application/xml")
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("deploy script model: status=%d body=%s", code, raw)
	}
	code, raw = serveInternal(t, srv, http.MethodPost, "/api/v1/processes/1/instances",
		`{"variables":{}}`, "application/json")
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("create instance: status=%d body=%s", code, raw)
	}

	code, raw = serveInternal(t, srv, http.MethodPost, "/api/v1/jobs/activate",
		fmt.Sprintf(`{"type":%q,"worker":"js-1"}`, compiler.JsJobType), "application/json")
	if code != http.StatusOK {
		t.Fatalf("lease script job: status=%d body=%s", code, raw)
	}
	var out struct {
		Jobs []struct {
			Connector *connectorPayload `json:"connector"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode lease: %v (%s)", err, raw)
	}
	if len(out.Jobs) != 1 || out.Jobs[0].Connector == nil {
		t.Fatalf("script job leased without a payload; body=%s", raw)
	}
	got := *out.Jobs[0].Connector
	if got.Kind != "script" {
		t.Errorf("payload kind = %q, want \"script\"", got.Kind)
	}
	if got.Fields["source"] != "result = 1 + 1;" {
		t.Errorf("source = %#v, want the authored script body", got.Fields["source"])
	}
}

// A FEEL expression that resolves to nothing does not refuse the lease and does not
// fail the job in the engine: the field travels as null and the worker on the far
// side fails it with a message an operator can read. That is the deliberate split —
// refusing here would park the token with nothing said about why — and it is what
// makes the arms' `return nil` on a resolve error a defensive path rather than the
// normal one for a bad expression. Pinned because it is easy to "fix" the null away
// into a lease refusal and be sure that is an improvement.
func TestAnUnresolvableFeelFieldTravelsAsNullRatherThanBlockingTheLease(t *testing.T) {
	for _, tc := range []struct {
		name    string
		element string
		jobType string
		field   string
	}{
		{
			name:    "mail",
			element: `<atlas:mailConnector connector="office365" to="=missing" subject="Hi" body="There"/>`,
			jobType: compiler.MailJobType,
			field:   "to",
		},
		{
			name:    "rest",
			element: `<atlas:restConnector method="get" url="=missing" resultVariable="r"/>`,
			jobType: compiler.RestJobType,
			field:   "url",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := leaseConnectorPayload(t, tc.name+"-null", tc.element, tc.jobType, `{"variables":{}}`)
			if v, present := got.Fields[tc.field]; !present || (v != nil && v != "") {
				t.Errorf("field %q = %#v, want the zero value: an unresolved expression must not invent one", tc.field, v)
			}
		})
	}
}

// Local DMN evaluation is the one thing behind the payload gate that must never get
// an arm, and with ADR-0233's table empty it is the only one left. It is a business
// rule task like a central decision — same node type, same gate — so nothing but the
// absence of a case keeps a local decision from being handed to a worker that holds
// no DMN model and could not evaluate it.
//
// This test stood on ldap, then soap, sharepoint, scim and temis in turn, naming
// whichever kind was still owed a worker half. There are none left, so what it
// guards now is the carve-out itself: pure, deterministic, CPU-bounded work stays in
// the engine.
func TestLocalDMNMustNotGainAPayloadArm(t *testing.T) {
	if arms := payloadArms(t); len(arms) == 0 {
		t.Fatal("no payload arms parsed at all; the switch or the pattern must have changed")
	} else if _, has := arms["compiler.DMNJobTypeIndex"]; has {
		t.Error("the payload switch has an arm for local DMN: a decision evaluated by the engine's own library " +
			"would be handed to a worker that holds no model. If this is deliberate it needs a record, " +
			"because ADR-0233 lists local DMN among what stays in the engine.")
	}
}

// localDecisionPayloadBPMN is Start → BusinessRuleTask(local) → End: a decision with
// no connector, which is what makes it local.
const localDecisionPayloadBPMN = `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL"
                  xmlns:zeebe="http://camunda.org/schema/zeebe/1.0"
                  xmlns:atlas="http://atlas/schema/1.0" id="defs-dmn-proc">
  <bpmn:process id="dmn-proc" isExecutable="true">
    <bpmn:startEvent id="s"/>
    <bpmn:businessRuleTask id="decide">
      <bpmn:extensionElements>
        <zeebe:calledDecision decisionId="Rate" resultVariable="found"/>
      </bpmn:extensionElements>
    </bpmn:businessRuleTask>
    <bpmn:endEvent id="e"/>
    <bpmn:sequenceFlow id="f1" sourceRef="s" targetRef="decide"/>
    <bpmn:sequenceFlow id="f2" sourceRef="decide" targetRef="e"/>
  </bpmn:process>
</bpmn:definitions>`

// leaseModelPayloadOrNil is leaseConnectorPayload without the insistence that a
// payload came back, and taking a whole model rather than one element — the shape a
// kind with no arm needs, since the last of them is not a service task at all.
func leaseModelPayloadOrNil(t *testing.T, modelXML, jobType, variables string) *connectorPayload {
	t.Helper()
	srv, _ := newValidateServer(t, WithOffloadedConnectorKinds(offloadableKindNames()))

	code, raw := serveInternal(t, srv, http.MethodPost, "/api/v1/deployments", modelXML, "application/xml")
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("deploy: status=%d body=%s", code, raw)
	}
	code, raw = serveInternal(t, srv, http.MethodPost, "/api/v1/processes/1/instances",
		variables, "application/json")
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("create instance: status=%d body=%s", code, raw)
	}
	code, raw = serveInternal(t, srv, http.MethodPost, "/api/v1/jobs/activate",
		fmt.Sprintf(`{"type":%q,"worker":"w1"}`, jobType), "application/json")
	if code != http.StatusOK {
		t.Fatalf("lease %s: status=%d body=%s", jobType, code, raw)
	}
	var out struct {
		Jobs []struct {
			Connector *connectorPayload `json:"connector"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode lease of %s: %v (%s)", jobType, err, raw)
	}
	if len(out.Jobs) != 1 {
		t.Fatalf("leased %d jobs of type %s, want 1; body=%s", len(out.Jobs), jobType, raw)
	}
	return out.Jobs[0].Connector
}

// The check the two bugs above needed, and neither had.
//
// Every arm of resolveConnectorTask writes a map literal by hand, and every kind
// already has a struct that says exactly what a resolved job is — the `json` tags the
// worker unmarshals into. The map and the struct are two spellings of one contract,
// kept in step by nothing: a field added to the struct and to the in-process handler
// but not to the map is invisible on both sides. It compiles, it deploys, it leases,
// and the worker reads a zero value.
//
// It happened twice. `ad.Job.Connector` (ADR-0206) never reached the map, so a task
// naming a Console-configured directory failed on the worker with "empty url".
// `webscrape.Job.Format` and `MaxItems` (ADR-0190) never reached it either, so an
// offloaded feed scrape was fetched as HTML and failed compiling a CSS selector the
// task had not authored — and webscrape is offloaded by default, so that is the path
// a shipped feed model actually took.
//
// The rule this pins: **the payload is exactly the resolved job.** Not a subset a
// reviewer has to notice is short, and not a superset carrying keys nothing reads.
func TestEveryPayloadArmSendsTheWholeResolvedJob(t *testing.T) {
	arms := payloadArms(t)
	for _, tc := range []struct {
		arm string // the job-type case the arm answers
		job any    // the resolved-job struct a worker unmarshals into
	}{
		{"compiler.MailJobTypeIndex", mail.Job{}},
		{"compiler.RemedyJobTypeIndex", remedy.Job{}},
		{"compiler.JiraJobTypeIndex", jira.Job{}},
		{"compiler.MsSqlJobTypeIndex", sqldb.Job{}},
		{"compiler.AdJobTypeIndex", ad.Job{}},
		{"compiler.LdapJobTypeIndex", ldap.Job{}},
		{"compiler.EntraJobTypeIndex", entra.Job{}},
		{"compiler.ClioWriteJobTypeIndex", clio.Job{}},
		{"compiler.WebScrapeJobTypeIndex", webscrape.Job{}},
		{"compiler.RestJobTypeIndex", rest.Job{}},
		{"compiler.SoapJobTypeIndex", soap.Job{}},
		{"compiler.SharePointJobTypeIndex", sharepoint.Job{}},
		{"compiler.ScimJobTypeIndex", scim.Job{}},
		{"compiler.TemisDecisionJobTypeIndex", temis.Job{}},
		{"compiler.GoogleSheetsJobTypeIndex", googlesheets.Job{}},
		{"compiler.CsvImportJobTypeIndex", csvimport.Job{}},
		{"compiler.LdifJobTypeIndex", ldif.Job{}},
		{"compiler.DiscordJobTypeIndex", discord.Job{}},
		{"compiler.S3JobTypeIndex", s3.Job{}},
		{"compiler.ExchangeJobTypeIndex", exchange.Job{}},
		{"compiler.SharePointServerJobTypeIndex", sharepointserver.Job{}},
		{"compiler.TeamsPhoneJobTypeIndex", teamsphone.Job{}},
		{"compiler.GoogleContactsJobTypeIndex", googlecontacts.Job{}},
		{"compiler.CardDAVJobTypeIndex", carddav.Job{}},
		{"compiler.WikiwikibangbangJobTypeIndex", wikiwikibangbang.Job{}},
	} {
		t.Run(tc.arm, func(t *testing.T) {
			sent, ok := arms[tc.arm]
			if !ok {
				t.Fatalf("no payload arm for %s; the switch or the pattern must have changed", tc.arm)
			}
			carried := jsonFieldNames(t, tc.job)
			for name := range carried {
				if !sent[name] {
					t.Errorf("the resolved job carries %q, but the payload arm does not send it — "+
						"the worker unmarshals a zero value and acts on it", name)
				}
			}
			for name := range sent {
				if !carried[name] {
					t.Errorf("the payload arm sends %q, which the resolved job has no field for — "+
						"nothing on the far side reads it", name)
				}
			}
		})
	}
}

// payloadCaseRe finds where one arm of resolveConnectorTask begins: the job-type case it
// answers. The arm's *body* is then everything up to the next case, which is why this is
// split from the map pattern rather than being one expression spanning both — an arm that
// writes no map literal would otherwise reach forward and claim the next arm's map, and
// the next arm would come up missing. That is not hypothetical: the ai task's arm hands
// its map to agent.TaskJobPayload, and building the pattern this way is what keeps it from
// silently eating Google Sheets' fields (ADR-0256).
var payloadCaseRe = regexp.MustCompile(`(?m)^\tcase (compiler\.[A-Za-z][A-Za-z0-9]*JobTypeIndex)[^\n]*:$`)

// payloadFieldsRe finds the field map inside one arm's body.
var payloadFieldsRe = regexp.MustCompile(`(?s)connectorPayload\{Kind:[^,]+, Fields: map\[string\]any\{(.*?)\n\t\t\}\}`)

// payloadKeyRe matches one key of such a map.
var payloadKeyRe = regexp.MustCompile(`"([a-zA-Z0-9_]+)":`)

// payloadArms reads the field set each arm sends, keyed by its job-type case.
//
// An arm that builds its payload through a function rather than a literal contributes
// nothing here, and that is the honest answer: this test can only read what is written in
// front of it. Such an arm owes the same check where its map actually lives — see
// agent.TestTheTaskPayloadIsTheWholeTask, which makes it against the resolved struct in
// the package that defines both.
func payloadArms(t *testing.T) map[string]map[string]bool {
	t.Helper()
	raw, err := os.ReadFile("handlers.go")
	if err != nil {
		t.Fatalf("read handlers.go: %v", err)
	}
	src := string(raw)
	cases := payloadCaseRe.FindAllStringSubmatchIndex(src, -1)
	out := map[string]map[string]bool{}
	for i, loc := range cases {
		end := len(src)
		if i+1 < len(cases) {
			end = cases[i+1][0]
		}
		name := src[loc[2]:loc[3]]
		body := src[loc[1]:end]
		m := payloadFieldsRe.FindStringSubmatch(body)
		if m == nil {
			continue // this arm builds its payload elsewhere
		}
		keys := map[string]bool{}
		for _, k := range payloadKeyRe.FindAllStringSubmatch(m[1], -1) {
			keys[k[1]] = true
		}
		out[name] = keys
	}
	if len(out) == 0 {
		t.Fatal("found no payload arms in handlers.go; the pattern must have changed")
	}
	return out
}

// jsonFieldNames is the wire contract a resolved-job struct declares: the names its
// `json` tags give, which is what a worker unmarshals by.
func jsonFieldNames(t *testing.T, v any) map[string]bool {
	t.Helper()
	rt := reflect.TypeOf(v)
	out := map[string]bool{}
	for i := 0; i < rt.NumField(); i++ {
		name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		out[name] = true
	}
	if len(out) == 0 {
		t.Fatalf("%s declares no json fields; it is not a resolved-job struct", rt)
	}
	return out
}

// Every offloadable Worker Type has a payload arm — and this is the check that was
// missing when the Discord Worker Type shipped.
//
// The table above holds each arm against its resolved job, which catches a *renamed* or
// *forgotten field*. It cannot catch a *missing arm*, because its rows are written by
// hand: a kind nobody adds a row for is simply not looked at. Discord had a worker case,
// a job type, a registry and an offload default, and no arm — so the engine leased the
// job, sent it with no resolved detail, and the worker raised
// "the job carried no resolved worker detail" on the first real message. Everything
// compiled and every other test passed.
//
// This derives its expectation from offloadableKinds instead, so the next kind is covered
// the moment it becomes offloadable rather than when somebody remembers.
func TestEveryOffloadableJobTypeHasAPayloadArm(t *testing.T) {
	answered := payloadArmCases(t)

	// Two kinds are offloadable and correctly have no arm, for reasons the tree states
	// elsewhere: a local DMN decision must never gain one
	// (TestLocalDMNMustNotGainAPayloadArm), and a script task is a different node type,
	// resolved before this switch is reached.
	exempt := map[string]bool{"dmn": true, "script": true}

	for kind, jobTypes := range offloadableKinds {
		if exempt[kind] {
			continue
		}
		for _, jt := range jobTypes {
			if !answered[jt] {
				t.Errorf("kind %q is offloadable but resolveConnectorTask answers no case for job type "+
					"index %d — the engine would lease its jobs and send them with no resolved detail, "+
					"and the worker would fail on the first real one", kind, jt)
			}
		}
	}
}

// payloadArmCaseRe matches a whole case line of resolveConnectorTask's switch, so that a
// shared arm is read as answering *every* constant it names rather than only the first.
// Three kinds share an arm today — the SQL products, and clio's write/query/read — and
// keying them by the first constant is what would otherwise make this guard demand arms
// that already exist.
var payloadArmCaseRe = regexp.MustCompile(`(?m)^\tcase (compiler\.[A-Za-z][A-Za-z0-9]*JobTypeIndex(?:, compiler\.[A-Za-z][A-Za-z0-9]*JobTypeIndex)*):$`)

// payloadArmConstRe pulls the individual constants out of such a line.
//
// All three patterns above admit a digit after the first letter, and that is not
// cosmetic: S3JobTypeIndex was the first constant with one, and a pattern of [A-Za-z]+
// skipped its arm silently — which is precisely the "guard stops covering a kind without
// failing" outcome the count assertion below exists to prevent, arriving by the back door.
var payloadArmConstRe = regexp.MustCompile(`compiler\.([A-Za-z][A-Za-z0-9]*JobTypeIndex)`)

// payloadArmCases is the set of reserved job-type indices resolveConnectorTask answers.
//
// The constant names are mapped to their values explicitly rather than derived from the
// job-type strings: the two do not fold onto each other (TemisDecisionJobTypeIndex serves
// "io.atlas.temis.decision"), and a clever rule that is wrong for one entry is worse than
// a table. What keeps the table from rotting is the count assertion below — a job type
// added to the reserved list fails here until it is named.
func payloadArmCases(t *testing.T) map[int32]bool {
	t.Helper()
	indexByConstName := map[string]int32{
		"DMNJobTypeIndex":              compiler.DMNJobTypeIndex,
		"UserTaskJobTypeIndex":         compiler.UserTaskJobTypeIndex,
		"PwshJobTypeIndex":             compiler.PwshJobTypeIndex,
		"TemisDecisionJobTypeIndex":    compiler.TemisDecisionJobTypeIndex,
		"RestJobTypeIndex":             compiler.RestJobTypeIndex,
		"PythonJobTypeIndex":           compiler.PythonJobTypeIndex,
		"JsJobTypeIndex":               compiler.JsJobTypeIndex,
		"ClioWriteJobTypeIndex":        compiler.ClioWriteJobTypeIndex,
		"ClioQueryJobTypeIndex":        compiler.ClioQueryJobTypeIndex,
		"ClioReadJobTypeIndex":         compiler.ClioReadJobTypeIndex,
		"MailJobTypeIndex":             compiler.MailJobTypeIndex,
		"CsvImportJobTypeIndex":        compiler.CsvImportJobTypeIndex,
		"SharePointJobTypeIndex":       compiler.SharePointJobTypeIndex,
		"RemedyJobTypeIndex":           compiler.RemedyJobTypeIndex,
		"WebScrapeJobTypeIndex":        compiler.WebScrapeJobTypeIndex,
		"UserConnectorJobTypeIndex":    compiler.UserConnectorJobTypeIndex,
		"ScimJobTypeIndex":             compiler.ScimJobTypeIndex,
		"LdapJobTypeIndex":             compiler.LdapJobTypeIndex,
		"SoapJobTypeIndex":             compiler.SoapJobTypeIndex,
		"AdJobTypeIndex":               compiler.AdJobTypeIndex,
		"MsSqlJobTypeIndex":            compiler.MsSqlJobTypeIndex,
		"MariaDBJobTypeIndex":          compiler.MariaDBJobTypeIndex,
		"PostgresJobTypeIndex":         compiler.PostgresJobTypeIndex,
		"EntraJobTypeIndex":            compiler.EntraJobTypeIndex,
		"LdifJobTypeIndex":             compiler.LdifJobTypeIndex,
		"JiraJobTypeIndex":             compiler.JiraJobTypeIndex,
		"GoogleSheetsJobTypeIndex":     compiler.GoogleSheetsJobTypeIndex,
		"AgentJobTypeIndex":            compiler.AgentJobTypeIndex,
		"AiTaskJobTypeIndex":           compiler.AiTaskJobTypeIndex,
		"DiscordJobTypeIndex":          compiler.DiscordJobTypeIndex,
		"ShopJobTypeIndex":             compiler.ShopJobTypeIndex,
		"ShopCommandJobTypeIndex":      compiler.ShopCommandJobTypeIndex,
		"S3JobTypeIndex":               compiler.S3JobTypeIndex,
		"ExchangeJobTypeIndex":         compiler.ExchangeJobTypeIndex,
		"SharePointServerJobTypeIndex": compiler.SharePointServerJobTypeIndex,
		"TeamsPhoneJobTypeIndex":       compiler.TeamsPhoneJobTypeIndex,
		"SharePointOpsJobTypeIndex":    compiler.SharePointOpsJobTypeIndex,

		"GoogleContactsJobTypeIndex": compiler.GoogleContactsJobTypeIndex,
		"CardDAVJobTypeIndex":        compiler.CardDAVJobTypeIndex,

		"WikiwikibangbangJobTypeIndex": compiler.WikiwikibangbangJobTypeIndex,

		"CalendarJobTypeIndex": compiler.CalendarJobTypeIndex,

		"AtlasReportJobTypeIndex": compiler.AtlasReportJobTypeIndex,
		"MCPJobTypeIndex":         compiler.MCPJobTypeIndex,

		"KnowledgeVerifyJobTypeIndex": compiler.KnowledgeVerifyJobTypeIndex,
	}
	if len(indexByConstName) != int(compiler.ReservedJobTypeCount()) {
		t.Fatalf("this table names %d job-type constants but the compiler reserves %d; "+
			"a reserved job type was added without being named here, and this guard would "+
			"stop covering it", len(indexByConstName), compiler.ReservedJobTypeCount())
	}

	raw, err := os.ReadFile("handlers.go")
	if err != nil {
		t.Fatalf("read handlers.go: %v", err)
	}
	out := map[int32]bool{}
	for _, line := range payloadArmCaseRe.FindAllStringSubmatch(string(raw), -1) {
		for _, c := range payloadArmConstRe.FindAllStringSubmatch(line[1], -1) {
			if idx, ok := indexByConstName[c[1]]; ok {
				out[idx] = true
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("found no payload arm cases in handlers.go; the pattern must have changed")
	}
	return out
}
