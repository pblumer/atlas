package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A Jira Worker's endpoint is checked when it is saved, at create and at edit alike: a
// board URL copied from the browser, or the REST path the client appends itself, is
// refused with the reason in the form instead of failing the first job with a 404. A
// site root is accepted and stored without its trailing slash.
func TestAJiraWorkerEndpointIsCheckedWhenSaved(t *testing.T) {
	st := openLookupStack(t, t.TempDir())
	admin := newClient(t)
	if login(t, admin, st.ts, "root", "rootpassword") != http.StatusOK {
		t.Fatal("admin login failed")
	}
	for endpoint, want := range map[string]string{
		"https://acme.atlassian.net/jira/software/projects/OPS/boards/1": "Jira Cloud site alone",
		"https://jira.example.com/rest/api/2":                            "REST API path",
		"http://jira.example.com":                                        "must use https",
	} {
		code, b := cReq(t, admin, st.ts, "POST", "/api/v1/connectors",
			`{"name":"bad_jira","kind":"jira","endpoint":"`+endpoint+`","credentialsRef":"j"}`)
		if code != http.StatusBadRequest || !strings.Contains(string(b), want) {
			t.Errorf("create with endpoint %s: %d (%s), want 400 mentioning %q", endpoint, code, b, want)
		}
	}

	code, b := cReq(t, admin, st.ts, "POST", "/api/v1/connectors",
		`{"name":"ops_jira","kind":"jira","endpoint":"https://acme.atlassian.net/","credentialsRef":"j"}`)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("create with a site root: %d (%s)", code, b)
	}
	var created struct {
		Endpoint string `json:"endpoint"`
	}
	if err := json.Unmarshal(b, &created); err != nil {
		t.Fatalf("decode create response: %v (%s)", err, b)
	}
	if created.Endpoint != "https://acme.atlassian.net" {
		t.Errorf("stored endpoint %q, want the site root without its trailing slash", created.Endpoint)
	}

	id := connectorID(t, admin, st.ts, "ops_jira")
	if code, b := cReq(t, admin, st.ts, "PATCH", "/api/v1/connectors/"+id,
		`{"endpoint":"https://acme.atlassian.net/browse/OPS-42"}`); code != http.StatusBadRequest || !strings.Contains(string(b), "Jira Cloud site alone") {
		t.Errorf("edit to an issue URL: %d (%s), want 400", code, b)
	}
	if code, b := cReq(t, admin, st.ts, "PATCH", "/api/v1/connectors/"+id,
		`{"endpoint":"https://other.atlassian.net"}`); code != http.StatusOK {
		t.Errorf("edit to another site root: %d (%s), want 200", code, b)
	}
}
