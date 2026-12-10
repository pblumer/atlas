package jira_test

import (
	"strings"
	"testing"

	"github.com/pblumer/atlas/connector/jira"
)

// TestCheckEndpointAcceptsASiteRoot keeps the URLs an operator should give working, and
// normalizes the trailing slash away so the client never builds a "//rest" path.
func TestCheckEndpointAcceptsASiteRoot(t *testing.T) {
	for raw, want := range map[string]string{
		"https://acme.atlassian.net":            "https://acme.atlassian.net",
		" https://acme.atlassian.net/ ":         "https://acme.atlassian.net",
		"https://jira.example.com":              "https://jira.example.com",
		"https://intranet.example.com/jira/":    "https://intranet.example.com/jira",
		"https://jira.example.com:8443/tracker": "https://jira.example.com:8443/tracker",
		"http://127.0.0.1:8080":                 "http://127.0.0.1:8080",
		"http://localhost:2990/jira":            "http://localhost:2990/jira",
	} {
		got, err := jira.CheckEndpoint(raw)
		if err != nil {
			t.Errorf("CheckEndpoint(%q) refused a site root: %v", raw, err)
			continue
		}
		if got != want {
			t.Errorf("CheckEndpoint(%q) = %q, want %q", raw, got, want)
		}
	}
}

// TestCheckEndpointRefusesWhatPeoplePasteInstead covers the mistakes the check exists
// for, each with the part of the message that tells the operator what to do instead.
func TestCheckEndpointRefusesWhatPeoplePasteInstead(t *testing.T) {
	for raw, want := range map[string]string{
		"":                                    "required",
		"acme.atlassian.net":                  "absolute https URL",
		"ftp://jira.example.com":              "absolute https URL",
		"http://jira.example.com":             "must use https",
		"https://bob:secret@jira.example.com": "no credentials",
		"https://acme.atlassian.net/jira/software/projects/OPS/boards/1": "Jira Cloud site alone",
		"https://acme.atlassian.net/browse/OPS-42":                       "Jira Cloud site alone",
		"https://jira.example.com/rest/api/2":                            "REST API path",
		"https://intranet.example.com/jira/rest/api/latest":              "REST API path",
		"https://jira.example.com/browse/OPS-42":                         "not a page inside it",
		"https://jira.example.com/secure/Dashboard.jspa":                 "not a page inside it",
		"https://jira.example.com/issues/?jql=project%3DOPS":             "without ?query",
		"https://jira.example.com/#top":                                  "without ?query",
	} {
		_, err := jira.CheckEndpoint(raw)
		if err == nil {
			t.Errorf("CheckEndpoint(%q) accepted a URL that is not a Jira site root", raw)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("CheckEndpoint(%q) = %q, want it to mention %q", raw, err, want)
		}
	}
}
