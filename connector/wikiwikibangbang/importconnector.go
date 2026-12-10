package wikiwikibangbang

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// The import connector operations (ADR-draft-wiki-import-connector) steer one of the wiki's own connectors —
// in practice an Atlassian import, one per Confluence space — through the wiki's
// administration API. They need the Worker's account to be a wiki administrator, as
// every route they call does; the wiki answers anyone else with 403.

// connectorPath is the path of one import connector, the id escaped as one segment.
func connectorPath(id string, rest ...string) string {
	p := "/api/connectors/" + url.PathEscape(id)
	for _, r := range rest {
		p += "/" + r
	}
	return p
}

// busy reports whether err is the wiki's 409 for a connector that is running.
func busy(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusConflict
}

// connectorBusy is a run asked of a connector that is already running.
type connectorBusy struct {
	call, message string
}

func (e *connectorBusy) Error() string {
	return fmt.Sprintf("wikiwikibangbang: %s: the import connector is running (%s); wait for get-connector to report running false", e.call, e.message)
}

// connectorNotFound is a connector id the wiki does not know.
type connectorNotFound struct {
	id string
}

func (e *connectorNotFound) Error() string {
	return fmt.Sprintf("wikiwikibangbang: the wiki has no import connector %q (or the Worker's account is not an administrator there)", e.id)
}

// runImport starts a run, or with preview-import a dry run that writes nothing. The
// wiki runs it in the background and answers 202 at once.
//
// A redelivered job whose earlier round may have started the run finds the connector
// running; that is taken as its own run rather than a failure, since a second start is
// exactly what the wiki's 409 prevents. On a first delivery a running connector is a
// failure (or CodeConnectorBusy), because the run that is going was not this task's.
func (c *Client) runImport(ctx context.Context, j Job) error {
	id := strings.TrimSpace(j.ImportConnector)
	name := j.Operation + " " + id
	err := c.call(ctx, name, http.MethodPost, connectorPath(id, "run"), nil,
		map[string]any{"dryRun": j.Operation == "preview-import"}, nil)
	switch {
	case err == nil:
		return nil
	case busy(err) && j.Redelivered:
		return nil
	case busy(err):
		var ae *APIError
		errors.As(err, &ae)
		return &connectorBusy{call: name, message: ae.Message}
	}
	var nf *notFound
	if errors.As(err, &nf) {
		return &connectorNotFound{id: id}
	}
	return err
}

// connectorKeys are the keys of an import connector a model sees, every one present.
var connectorKeys = []string{"id", "name", "kind", "enabled", "running", "lastRun", "lastPreview"}

// runKeys are the keys of a run a model sees: whether it was a dry run, when it
// started, how long it took, what it counted, its problems and its error.
var runKeys = []string{"dryRun", "started", "seconds", "new", "changed", "unchanged", "problems", "problemCount", "error"}

// getConnector reads one import connector and its runs. The wiki lists its connectors
// in one answer; the one asked for is picked from it. lastRun is the newest run,
// lastPreview the newest dry run — what a process checks before it runs for real —
// and each is null while there has been none since the wiki started.
func (c *Client) getConnector(ctx context.Context, id string) (map[string]any, error) {
	var a struct {
		Connectors []map[string]any `json:"connectors"`
	}
	if err := c.call(ctx, "read import connectors", http.MethodGet, "/api/connectors", nil, nil, &a); err != nil {
		var nf *notFound
		if errors.As(err, &nf) {
			return nil, &connectorNotFound{id: id}
		}
		return nil, err
	}
	for _, conn := range a.Connectors {
		if fmt.Sprint(conn["id"]) == id {
			return connectorSummary(conn), nil
		}
	}
	return nil, &connectorNotFound{id: id}
}

// connectorSummary projects the wiki's connector onto [connectorKeys].
func connectorSummary(conn map[string]any) map[string]any {
	status, _ := conn["status"].(map[string]any)
	history, _ := status["history"].([]any)
	out := map[string]any{
		"id": str(conn["id"]), "name": str(conn["name"]), "kind": str(conn["kind"]),
		"enabled": conn["enabled"] == true, "running": status["running"] == true,
		"lastRun": nil, "lastPreview": nil,
	}
	// The wiki keeps its runs newest first.
	for _, h := range history {
		run, ok := h.(map[string]any)
		if !ok {
			continue
		}
		if out["lastRun"] == nil {
			out["lastRun"] = runSummary(run)
		}
		if out["lastPreview"] == nil && run["dryRun"] == true {
			out["lastPreview"] = runSummary(run)
		}
	}
	return out
}

// runSummary projects one run onto [runKeys]. problemCount is the length of the
// problems the wiki lists — which it bounds, so it may count fewer than there were.
func runSummary(run map[string]any) map[string]any {
	problems, _ := run["problems"].([]any)
	if problems == nil {
		problems = []any{}
	}
	num := func(k string) any {
		if v, ok := run[k]; ok && v != nil {
			return v
		}
		return 0
	}
	return map[string]any{
		"dryRun": run["dryRun"] == true, "started": str(run["started"]), "seconds": num("seconds"),
		"new": num("new"), "changed": num("changed"), "unchanged": num("unchanged"),
		"problems": problems, "problemCount": len(problems), "error": str(run["error"]),
	}
}

// str is a JSON value as text, "" for null or absent.
func str(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

// releaseImport cuts over: the connector's items become ordinary items people change,
// and its schedule is turned off. It is safe to repeat — a second cut-over releases
// nothing more — so a redelivered job needs no check.
func (c *Client) releaseImport(ctx context.Context, id string) (map[string]any, error) {
	var a struct {
		Released []any `json:"released"`
	}
	err := c.call(ctx, "release-import "+id, http.MethodPost, connectorPath(id, "release"), nil, map[string]any{}, &a)
	var nf *notFound
	switch {
	case errors.As(err, &nf):
		return nil, &connectorNotFound{id: id}
	case busy(err):
		var ae *APIError
		errors.As(err, &ae)
		return nil, &connectorBusy{call: "release-import " + id, message: ae.Message}
	case err != nil:
		return nil, err
	}
	if a.Released == nil {
		a.Released = []any{}
	}
	return map[string]any{"released": a.Released}, nil
}
