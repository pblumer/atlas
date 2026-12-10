package jira

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/connector/nettimeout"
)

// apiBase is the REST API version this worker speaks. See the package doc for why
// it is 2 and not 3: v3 requires an Atlassian Document Format tree where v2 takes a
// string, and a process writing one sentence into a description should not have to
// build a document tree to do it.
const apiBase = "/rest/api/2"

// searchPageSize is how many issues one search request asks for. Jira caps a page far
// lower than a large query's result set, so a search pages either way; asking for a
// round hundred keeps the request count low without asking for a response nobody
// wants in memory at once.
const searchPageSize = 100

// SearchCeiling is the most results an *uncapped* read may accumulate before it gives
// up. A model that authors maxResults="0" asks for every match and the compiler writes
// that through verbatim (I5) — but "every match" is a number Jira decides, and a JQL can
// be wrong about it by four orders of magnitude. Left unbounded the loop pages until the
// site runs out, holds every issue in memory at once, and then lands the lot in ONE
// process variable that the engine has to encode and fsync into the log: one mistyped
// query is an out-of-memory in the server rather than a failed task. It is also the only
// thing that ends the loop at all against a server that ignores the paging offset, which
// the account search's bare-array answer gives it no other way to detect.
//
// Reaching it is an error and not a truncation. A model told it read everything when it
// read the first few thousand is a defect nobody finds twice; a failed job says what
// happened, retries, and raises an incident an operator can act on (ADR-0061).
//
// Exported because it is the number the error message names, and a test that asserts the
// message should not have to repeat it.
const SearchCeiling = 5000

// ceilingReached is the refusal an uncapped read ends with. It names the fix, because
// the fix is one attribute on the task.
func ceilingReached(op string, n int) error {
	return fmt.Errorf("jira: %s read %d results and the task sets no maxResults; give it a maxResults "+
		"(or narrow the query) — an uncapped read past %d lands every match in one process variable",
		op, n, SearchCeiling)
}

// searchJQLPath is the endpoint a search uses on Jira Cloud, and the one place this
// worker leaves apiBase behind. Atlassian removed the offset-paged
// /rest/api/{2,3}/search from Cloud over 2025 — a site that has been switched over
// answers 410 Gone, "The requested API has been removed" — and directs callers to
// /search/jql, whose paging is an opaque nextPageToken. Its migration guidance names
// the v3 path; v3 is the answer that is correct whether or not v2 also serves it,
// which is why this is not a guess to be revisited.
//
// Search can afford v3 where the write operations cannot. ADF governs how a
// description or a comment body is *written*, and a search only reads, so nothing here
// asks a model author to build a document tree (the whole reason for apiBase = 2). The
// cost lands on the read side instead: a description inside a returned issue arrives as
// a document tree rather than a string.
const searchJQLPath = "/rest/api/3/search/jql"

// searchJQLFields is what /search/jql is asked to return. Unlike the endpoint it
// replaces, it returns no fields at all unless asked — so naming Jira's own former
// default here is what keeps a model that read issue.fields.summary working across the
// migration rather than silently receiving issues with nothing in them.
var searchJQLFields = []string{"*navigable"}

// Connector is the server-side configuration of one Jira instance: the BaseURL (e.g.
// "https://acme.atlassian.net") and exactly one credential shape.
//
// Email and APIToken are Jira Cloud's: an account's address and an API token, sent as
// HTTP Basic, which is how Atlassian documents an API token. Token alone is a Jira
// Data Center personal access token, sent as a bearer. The values are resolved from
// the vault at build time and held only here, never persisted (I6).
type Connector struct {
	BaseURL  string
	Email    string
	APIToken string
	Token    string
}

// HTTPClient calls a real Jira over its REST API. It is stateless — the credential is
// sent per request rather than exchanged for a session — so it is safe for concurrent
// use by the worker.
type HTTPClient struct {
	conn Connector
	http *http.Client
}

// NewHTTPClient builds a Jira REST client for a configured worker, bounded by the
// shared worker call budget (ADR-0149). The worker may run on the run-loop
// goroutine, so an unbounded call would let a hung Jira stall the whole engine; see
// the nettimeout package doc.
func NewHTTPClient(conn Connector) *HTTPClient {
	conn.BaseURL = strings.TrimRight(strings.TrimSpace(conn.BaseURL), "/")
	return &HTTPClient{conn: conn, http: nettimeout.HTTPClient()}
}

// cloud reports whether this worker authenticates as Jira Cloud does. It is what
// decides both the authentication scheme and how an account is addressed when
// assigning an issue — the two follow from the same fact, so neither is guessed.
func (c *HTTPClient) cloud() bool { return strings.TrimSpace(c.conn.Token) == "" }

// Do performs one operation. Every failure — a transport error, a non-2xx status, an
// operation nothing implements — is returned so the job stays pending and is retried,
// then raises an incident (ADR-0061), rather than completing a token on work that did
// not happen.
func (c *HTTPClient) Do(ctx context.Context, req Request) (any, error) {
	req = trimIdentifiers(req)
	switch req.Operation {
	case "create-issue":
		return c.call(ctx, http.MethodPost, apiBase+"/issue", map[string]any{"fields": c.createFields(req)}, req)
	case "get-issue":
		return c.call(ctx, http.MethodGet, apiBase+"/issue/"+url.PathEscape(req.Issue), nil, req)
	case "update-issue":
		return c.call(ctx, http.MethodPut, apiBase+"/issue/"+url.PathEscape(req.Issue), map[string]any{"fields": c.updateFields(req)}, req)
	case "transition-issue":
		return c.transition(ctx, req)
	case "add-comment":
		return c.call(ctx, http.MethodPost, apiBase+"/issue/"+url.PathEscape(req.Issue)+"/comment", map[string]any{"body": req.Comment}, req)
	case "assign-issue":
		field := "name" // Data Center addresses an account by username
		if c.cloud() {
			field = "accountId"
		}
		return c.call(ctx, http.MethodPut, apiBase+"/issue/"+url.PathEscape(req.Issue)+"/assignee", map[string]any{field: req.Assignee}, req)
	case "search":
		return c.search(ctx, req)
	case "search-users":
		return c.searchUsers(ctx, req)
	default:
		return nil, fmt.Errorf("jira: unknown operation %q (want %s)", req.Operation, strings.Join(OpNames(), ", "))
	}
}

// trimIdentifiers strips surrounding whitespace from the values that *name* something
// in Jira — an issue, a project, an issue type, a transition, an account. Whitespace is
// never part of such a name, and Jira compares them exactly: a project key that arrived
// as "OPS " is answered with "The target project does not exist or you do not have
// permission to create issues in it", which reads as a wrong key or a missing grant and
// sends an operator looking in Jira for a fault that is a stray space in a form field.
//
// An account search's term is trimmed with them, for the same reason rather than by
// analogy: Jira matches it as a *substring* of a display name and an address, so a
// leading space is not a difference in formatting but a term nothing can match.
//
// It is deliberately only those. A summary, a description, a comment and a JQL are
// content: what they contain is the author's business, and silently reshaping text a
// model composed would be a different kind of surprise. A JQL's own whitespace is
// insignificant to Jira's parser, so trimming it would buy nothing to weigh against
// that.
func trimIdentifiers(req Request) Request {
	req.Issue = strings.TrimSpace(req.Issue)
	req.Project = strings.TrimSpace(req.Project)
	req.IssueType = strings.TrimSpace(req.IssueType)
	req.Transition = strings.TrimSpace(req.Transition)
	req.Assignee = strings.TrimSpace(req.Assignee)
	req.Query = strings.TrimSpace(req.Query)
	return req
}

// createFields builds the field object an issue is created from: the project and the
// issue type wrapped as Jira wants them, the summary and description plain, and the
// model's extra fields merged in — those last, so a model can override anything this
// worker composed rather than be blocked by it.
func (c *HTTPClient) createFields(req Request) map[string]any {
	fields := map[string]any{
		"project":   idOrKey(req.Project, "key"),
		"issuetype": idOrKey(req.IssueType, "name"),
		"summary":   req.Summary,
	}
	if req.Description != "" {
		fields["description"] = req.Description
	}
	for k, v := range req.Fields {
		fields[k] = v
	}
	return fields
}

// updateFields builds the field object an update sends: only what the model actually
// changed. An update carrying every field would overwrite what somebody edited in Jira
// between the two steps of a process, which is the sort of loss nobody attributes to
// the workflow engine.
func (c *HTTPClient) updateFields(req Request) map[string]any {
	fields := map[string]any{}
	if req.Summary != "" {
		fields["summary"] = req.Summary
	}
	if req.Description != "" {
		fields["description"] = req.Description
	}
	for k, v := range req.Fields {
		fields[k] = v
	}
	return fields
}

// idOrKey addresses a project or an issue type the way Jira expects: by id when the
// authored value is all digits, otherwise by the named member (a project's key, an
// issue type's name). Jira accepts both forms and rejects the wrong member outright,
// so choosing here is what lets a model write "OPS" or "10000" and have either work.
func idOrKey(value, member string) map[string]any {
	if isDigits(value) {
		return map[string]any{"id": value}
	}
	return map[string]any{member: value}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// transition moves an issue through its workflow, resolving a transition authored by
// name first. Jira's API takes only a transition id; a model that had to carry the id
// would be pinned to one workflow configuration, and the id is not what a person
// reading the process sees in Jira.
func (c *HTTPClient) transition(ctx context.Context, req Request) (any, error) {
	id := req.Transition
	if !isDigits(id) {
		resolved, err := c.transitionID(ctx, req)
		if err != nil {
			return nil, err
		}
		id = resolved
	}
	body := map[string]any{"transition": map[string]any{"id": id}}
	if req.Comment != "" {
		// Jira carries a comment on a transition in the update block, not the fields
		// block: it is an *add* to a list, which is why the shape is nested this way.
		body["update"] = map[string]any{"comment": []any{map[string]any{"add": map[string]any{"body": req.Comment}}}}
	}
	if len(req.Fields) > 0 {
		body["fields"] = req.Fields
	}
	return c.call(ctx, http.MethodPost, apiBase+"/issue/"+url.PathEscape(req.Issue)+"/transitions", body, req)
}

// transitionID looks up the transition whose name the model authored, matched without
// regard to case or surrounding space. A name that is not on offer is an error that
// lists the ones that are — the issue's current status decides them, so "no such
// transition" alone would send an operator looking in the wrong place.
func (c *HTTPClient) transitionID(ctx context.Context, req Request) (string, error) {
	raw, err := c.call(ctx, http.MethodGet, apiBase+"/issue/"+url.PathEscape(req.Issue)+"/transitions", nil, req)
	if err != nil {
		return "", err
	}
	envelope, _ := raw.(map[string]any)
	list, _ := envelope["transitions"].([]any)
	want := strings.ToLower(strings.TrimSpace(req.Transition))
	var available []string
	for _, entry := range list {
		t, _ := entry.(map[string]any)
		name, _ := t["name"].(string)
		if name == "" {
			continue
		}
		available = append(available, name)
		if strings.ToLower(name) != want {
			continue
		}
		switch id := t["id"].(type) {
		case string:
			return id, nil
		case json.Number:
			return id.String(), nil
		}
	}
	return "", fmt.Errorf("jira: issue %s has no transition named %q; from its current status it offers %s",
		req.Issue, req.Transition, strings.Join(available, ", "))
}

// search runs a JQL query and returns the matching issues, following Jira's paging
// until the model's cap is reached or the result set is exhausted. The paging
// envelope stays here: a model that had to unwrap {startAt,total,issues} and loop
// would be modelling the API rather than the work.
// search runs the model's JQL and answers with the issues themselves. Which endpoint
// serves it depends on the product, because the deprecation that moved Cloud to
// /search/jql is a Cloud change: Data Center still serves the offset-paged
// /rest/api/2/search and does not necessarily serve the other at all. The worker
// already knows which product it is talking to from the credential shape (see cloud),
// so it asks each the way that product answers rather than making an operator choose.
func (c *HTTPClient) search(ctx context.Context, req Request) (any, error) {
	if c.cloud() {
		return c.searchJQL(ctx, req)
	}
	return c.searchOffset(ctx, req)
}

// searchJQL pages Jira Cloud's /search/jql by its opaque nextPageToken. The envelope
// carries no total — the only thing that says another page exists is the token, and
// its absence ends the read.
func (c *HTTPClient) searchJQL(ctx context.Context, req Request) (any, error) {
	issues := []any{}
	token := ""
	for {
		page := searchPageSize
		if req.MaxResults > 0 {
			remaining := int(req.MaxResults) - len(issues)
			if remaining <= 0 {
				break
			}
			if remaining < page {
				page = remaining
			}
		}
		body := map[string]any{"jql": req.JQL, "maxResults": page, "fields": searchJQLFields}
		if token != "" {
			body["nextPageToken"] = token
		}
		raw, err := c.call(ctx, http.MethodPost, searchJQLPath, body, req)
		if err != nil {
			return nil, err
		}
		envelope, _ := raw.(map[string]any)
		got, _ := envelope["issues"].([]any)
		issues = append(issues, got...)
		// The cap is the model's statement about what may reach its result variable, so
		// it is applied to what arrived rather than trusted to the server.
		if req.MaxResults > 0 && len(issues) >= int(req.MaxResults) {
			return issues[:req.MaxResults], nil
		}
		if req.MaxResults <= 0 && len(issues) > SearchCeiling {
			return nil, ceilingReached(req.Operation, len(issues))
		}
		// An empty page is the end of the result set whatever the envelope says, the
		// same guard the offset path needs against a query whose matches shrink
		// mid-read.
		if len(got) == 0 {
			break
		}
		next, _ := envelope["nextPageToken"].(string)
		// A token that does not advance cannot describe a *next* page. Ending the read
		// there is what keeps a server answering with the same token from looping
		// forever, which is the failure the offset path used the total to avoid.
		if next == "" || next == token {
			break
		}
		token = next
	}
	return issues, nil
}

// searchOffset pages Jira Data Center's /rest/api/2/search by startAt. It is the
// original implementation, unchanged: Data Center is not affected by the Cloud
// deprecation, and moving it would be a regression rather than a migration.
func (c *HTTPClient) searchOffset(ctx context.Context, req Request) (any, error) {
	issues := []any{}
	for {
		page := searchPageSize
		if req.MaxResults > 0 {
			remaining := int(req.MaxResults) - len(issues)
			if remaining <= 0 {
				break
			}
			if remaining < page {
				page = remaining
			}
		}
		body := map[string]any{"jql": req.JQL, "startAt": len(issues), "maxResults": page}
		raw, err := c.call(ctx, http.MethodPost, apiBase+"/search", body, req)
		if err != nil {
			return nil, err
		}
		envelope, _ := raw.(map[string]any)
		got, _ := envelope["issues"].([]any)
		issues = append(issues, got...)
		// Jira normally honours the page size asked of it, but the cap is the model's
		// statement about what may reach its result variable, so it is applied to what
		// arrived rather than trusted to the server.
		if req.MaxResults > 0 && len(issues) >= int(req.MaxResults) {
			return issues[:req.MaxResults], nil
		}
		if req.MaxResults <= 0 && len(issues) > SearchCeiling {
			return nil, ceilingReached(req.Operation, len(issues))
		}
		// An empty page is the end of the result set whatever the total says: trusting
		// the total alone is how a query whose matches shrink mid-read loops forever.
		if len(got) == 0 {
			break
		}
		total, ok := envelope["total"].(json.Number)
		if !ok {
			break
		}
		n, err := total.Int64()
		if err != nil || int64(len(issues)) >= n {
			break
		}
	}
	return issues, nil
}

// searchUsers looks accounts up by a fragment of a name or an address, and answers with
// the accounts themselves. It is what makes assign-issue usable from a process
// (ADR-0223): Jira hands an issue to an accountId, a process knows a
// person by their address, and this is the step between the two.
//
// Two things about it are decided by the product, and both follow from the credential
// rather than from anything an operator has to choose:
//
//   - The parameter naming the term. Jira Cloud takes query, which it matches against a
//     display name and an address; Data Center takes username. Cloud does not merely
//     prefer query — it refuses username outright, because after its GDPR changes an
//     account is not addressable by name from outside.
//   - Nothing else: the path, the paging and the shape of the answer are the same on
//     both, so there is one loop here rather than two.
//
// A project restricts the search to the accounts that project can actually assign,
// through Jira's assignable-user endpoint. It is worth its own endpoint rather than a
// filter afterwards: an account that exists but cannot be assigned in the project is
// exactly the value that makes a later assign-issue fail with "User cannot be assigned
// issues", one task after the one that chose it.
func (c *HTTPClient) searchUsers(ctx context.Context, req Request) (any, error) {
	path := apiBase + "/user/search"
	if req.Project != "" {
		path = apiBase + "/user/assignable/search"
	}
	term := "username" // Data Center matches a username fragment
	if c.cloud() {
		term = "query" // Cloud matches a display name or an address, and refuses username
	}
	users := []any{}
	for {
		// Ask for no more than the cap allows. It stays positive because the loop returns
		// as soon as the cap is reached, so this is never asked to page zero accounts.
		page := searchPageSize
		if remaining := int(req.MaxResults) - len(users); req.MaxResults > 0 && remaining < page {
			page = remaining
		}
		q := url.Values{}
		q.Set(term, req.Query)
		if req.Project != "" {
			q.Set("project", req.Project)
		}
		q.Set("startAt", strconv.Itoa(len(users)))
		q.Set("maxResults", strconv.Itoa(page))
		raw, err := c.call(ctx, http.MethodGet, path+"?"+q.Encode(), nil, req)
		if err != nil {
			return nil, err
		}
		// Unlike an issue search this endpoint answers with a bare array: there is no
		// envelope, so no total and no token — the page's own length is the only thing
		// that says whether another one exists.
		got, _ := raw.([]any)
		users = append(users, got...)
		// The cap is the model's statement about what may reach its result variable, so
		// it is applied to what arrived rather than trusted to the server.
		if req.MaxResults > 0 && len(users) >= int(req.MaxResults) {
			return users[:req.MaxResults], nil
		}
		if req.MaxResults <= 0 && len(users) > SearchCeiling {
			return nil, ceilingReached(req.Operation, len(users))
		}
		// A short page is the end of the result set. It is not on its own what stops a
		// server that ignores startAt — one that answers every page in full is read
		// forever, and a bare array carries no total to notice that with; the ceiling
		// above is what ends that read.
		if len(got) < page {
			break
		}
	}
	return users, nil
}

// jiraError is the error envelope Jira returns. Surfacing its messages is the
// difference between "HTTP 400" and "Field 'summary' is required", which is the whole
// of what an operator needs from a rejected call.
type jiraError struct {
	ErrorMessages []string          `json:"errorMessages"`
	Errors        map[string]string `json:"errors"`
}

// call performs one request and decodes the response. A 2xx with no body — which is
// what Jira answers an update, a transition and an assign with — returns nil rather
// than an error: the operation succeeded, and there is simply nothing to write back.
func (c *HTTPClient) call(ctx context.Context, method, path string, body any, req Request) (any, error) {
	if strings.TrimSpace(c.conn.BaseURL) == "" {
		return nil, fmt.Errorf("jira: worker has no base URL")
	}
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("jira: encode %s request: %w", req.Operation, err)
		}
		payload = bytes.NewReader(encoded)
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, c.conn.BaseURL+path, payload)
	if err != nil {
		return nil, fmt.Errorf("jira: build %s request: %w", req.Operation, err)
	}
	if c.cloud() {
		httpReq.SetBasicAuth(c.conn.Email, c.conn.APIToken)
	} else {
		httpReq.Header.Set("Authorization", "Bearer "+c.conn.Token)
	}
	httpReq.Header.Set("Accept", "application/json")
	if body != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if req.RequestID != "" {
		httpReq.Header.Set("X-Request-ID", req.RequestID)
	}
	resp, err := c.http.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("jira: %s: %w", req.Operation, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("jira: %s returned HTTP %d: %s", req.Operation, resp.StatusCode, describeError(raw))
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // keep issue ids and numeric field values exact through the variable round-trip
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("jira: decode %s response: %w", req.Operation, err)
	}
	return out, nil
}

// describeError renders Jira's error envelope, falling back to the raw body when the
// response is not one (a proxy's HTML error page, most often — which is itself the
// answer to "why is this failing").
func describeError(raw []byte) string {
	var e jiraError
	if err := json.Unmarshal(raw, &e); err == nil && (len(e.ErrorMessages) > 0 || len(e.Errors) > 0) {
		parts := append([]string{}, e.ErrorMessages...)
		for field, msg := range e.Errors {
			parts = append(parts, field+": "+msg)
		}
		sortStrings(parts)
		return strings.Join(parts, "; ")
	}
	text := strings.TrimSpace(string(raw))
	if len(text) > 500 {
		text = text[:500] + "…"
	}
	return text
}

// sortStrings keeps a multi-field error message stable across runs: Go's map
// iteration is randomized, and an error text that reorders itself is one a test
// cannot assert and an operator cannot compare between two incidents.
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// ProviderConfig is the per-connector data the server resolves before building a
// client: the Jira base URL (Endpoint) and the resolved Secret — the credential JSON
// bundle held in the vault under the worker's credentialsRef. The secret lives only
// here at build time, never in a model or an event (I6).
type ProviderConfig struct {
	Endpoint string
	Secret   string
}

// credentialBundle is the JSON an operator stores in the vault under a Jira
// worker's credentialsRef. There is deliberately no "method" field: which of the
// two shapes a bundle is, is already said by the fields it carries, and a method
// naming one while the fields say the other is a state with no right answer.
type credentialBundle struct {
	Email    string `json:"email,omitempty"`
	APIToken string `json:"apiToken,omitempty"`
	Token    string `json:"token,omitempty"`
}

// NewProviderClient builds the Jira client for a managed worker. A misconfigured
// worker returns an error so the caller can skip it — its tasks then park with that
// reason (ADR-0158) rather than calling Jira unauthenticated and being told nothing
// useful by a 401.
func NewProviderClient(cfg ProviderConfig) (Client, error) {
	base := strings.TrimSpace(cfg.Endpoint)
	if base == "" {
		return nil, fmt.Errorf("jira: worker has no base URL (set it to the Jira site, e.g. https://acme.atlassian.net)")
	}
	secret := strings.TrimSpace(cfg.Secret)
	if secret == "" {
		return nil, fmt.Errorf("jira: worker has no credential (set credentialsRef to a vault bundle {email, apiToken} for Jira Cloud or {token} for a Data Center personal access token)")
	}
	var b credentialBundle
	if err := json.Unmarshal([]byte(secret), &b); err != nil {
		return nil, fmt.Errorf("jira: credential is not valid JSON: %w", err)
	}
	switch {
	case strings.TrimSpace(b.Token) != "":
		return NewHTTPClient(Connector{BaseURL: base, Token: strings.TrimSpace(b.Token)}), nil
	case strings.TrimSpace(b.Email) != "" && strings.TrimSpace(b.APIToken) != "":
		return NewHTTPClient(Connector{BaseURL: base, Email: strings.TrimSpace(b.Email), APIToken: strings.TrimSpace(b.APIToken)}), nil
	default:
		return nil, fmt.Errorf("jira: credential is neither shape: a Jira Cloud bundle needs \"email\" and \"apiToken\", a Data Center bundle needs \"token\"")
	}
}

// CheckEndpoint checks the base URL an operator gives a Jira Worker and returns it
// normalized (no trailing slash). It runs when the Worker is saved, so a URL copied
// from the browser is refused with a reason in the form, not discovered on the first
// job as a 404 or a 401.
//
// What it catches is what people paste instead of the site root:
//   - a page inside Jira (a board, an issue, a dashboard), which the client would put
//     in front of /rest/api/2 and so call a path that does not exist;
//   - the REST API's own path, which the client appends itself;
//   - a URL with credentials in it, which would leave the vault out of the picture.
//
// A Data Center site may live under a context path (https://intranet.example.com/jira),
// so a path is allowed there; a Jira Cloud site (*.atlassian.net) has none.
//
// The credential travels with every request, so the URL must be https. Plain http is
// accepted for a loopback host only, as for a CloudEvents endpoint and a deployment
// target, where nothing crosses a network.
func CheckEndpoint(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("the endpoint is required: the Jira site, e.g. https://acme.atlassian.net")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", fmt.Errorf("the endpoint must be an absolute https URL of the Jira site, e.g. https://acme.atlassian.net")
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "http" && !loopbackHost(host) {
		return "", fmt.Errorf("the endpoint must use https: the credential is sent with every request (plain http is accepted for a loopback host only)")
	}
	if u.User != nil {
		return "", fmt.Errorf("the endpoint carries no credentials in its URL; put them in the vault bundle credentialsRef names")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("the endpoint is the Jira site alone, without ?query or #fragment, e.g. https://acme.atlassian.net")
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	if path != "" && (strings.HasSuffix(host, ".atlassian.net") || strings.HasSuffix(host, ".jira.com")) {
		return "", fmt.Errorf("the endpoint is the Jira Cloud site alone, https://%s, not a page inside it (%s)", host, path)
	}
	for _, seg := range strings.Split(strings.ToLower(path), "/") {
		switch {
		case seg == "rest":
			return "", fmt.Errorf("the endpoint is the Jira site without the REST API path (%s): the Worker adds /rest/api/... itself", path)
		case seg == "browse" || seg == "secure" || seg == "projects" || seg == "issues" ||
			strings.HasSuffix(seg, ".jspa") || strings.HasSuffix(seg, ".action"):
			return "", fmt.Errorf("the endpoint is the Jira site, not a page inside it (%s); on Data Center keep only a context path such as /jira", path)
		}
	}
	return u.Scheme + "://" + u.Host + path, nil
}

// loopbackHost reports whether host names this machine.
func loopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}
