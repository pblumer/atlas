package mcp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
)

// optString returns a string argument, or "" when it is absent or not a string —
// for the optional fields (projectId, name) the authoring tools accept.
func optString(args map[string]any, name string) string {
	s, _ := args[name].(string)
	return s
}

// optPositiveUint extracts an optional positive integer argument.
func optPositiveUint(args map[string]any, name string) (uint64, bool, error) {
	if _, ok := args[name]; !ok {
		return 0, false, nil
	}
	n, err := argUint(args, name)
	if err != nil {
		return 0, false, err
	}
	if n == 0 {
		return 0, false, fmt.Errorf("argument %q must be a positive integer", name)
	}
	return n, true, nil
}

// argObjectJSON marshals a required object argument (a form schema, completion
// variables) back to JSON to forward as a request body.
func argObjectJSON(args map[string]any, name string) ([]byte, error) {
	v, ok := args[name]
	if !ok {
		return nil, fmt.Errorf("missing required argument: %s", name)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("argument %q must be an object", name)
	}
	return json.Marshal(m)
}

// objectProp is a JSON-Schema object property (used for form schemas and
// completion variables that are free-form objects).
func objectProp(desc string) map[string]any {
	return map[string]any{"type": "object", "description": desc}
}

// optVariablesMap returns the optional "variables" object argument as a map,
// empty when absent. A present non-object value is an error, mirroring the HTTP
// endpoints that decode {"variables": ...} (parseStartVariables).
func optVariablesMap(args map[string]any) (map[string]any, error) {
	if raw, ok := args["variables"]; ok {
		m, isObject := raw.(map[string]any)
		if !isObject {
			return nil, fmt.Errorf("argument %q must be an object", "variables")
		}
		return m, nil
	}
	return map[string]any{}, nil
}

// optVariablesBody builds the JSON body {"variables": {...}} from an optional
// "variables" object argument. It is shared by instance start, task completion,
// and job completion so all forward variables identically — the same {name: value}
// shape a human's start or task form submits.
func optVariablesBody(args map[string]any) ([]byte, error) {
	vars, err := optVariablesMap(args)
	if err != nil {
		return nil, err
	}
	// Marshalling a map[string]any of JSON-decoded values cannot fail.
	body, _ := json.Marshal(map[string]any{"variables": vars})
	return body, nil
}

// optVariablesBodyWith builds a request body of {variables, ...extra}: the optional
// variables map plus any additional top-level fields the route requires (the
// mandatory completion reason of ADR-0159, say). Splitting it from optVariablesBody
// keeps the plain variables-only callers unchanged.
func optVariablesBodyWith(args map[string]any, extra map[string]any) ([]byte, error) {
	vars, err := optVariablesMap(args)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"variables": vars}
	for k, v := range extra {
		payload[k] = v
	}
	// Marshalling JSON-decoded values plus plain strings cannot fail.
	body, _ := json.Marshal(payload)
	return body, nil
}

// failJobBody builds the fail-job request body {retries, message?} from the tool
// arguments. retries defaults to 0 (which exhausts the job and raises an
// incident). The /fail endpoint requires a JSON body — unlike /complete it does
// not tolerate an empty one — so this always marshals a non-empty object.
func failJobBody(args map[string]any) ([]byte, error) {
	retries := uint64(0)
	if _, ok := args["retries"]; ok {
		r, err := argUint(args, "retries")
		if err != nil {
			return nil, err
		}
		retries = r
	}
	payload := map[string]any{"retries": retries}
	if msg := optString(args, "message"); msg != "" {
		payload["message"] = msg
	}
	body, _ := json.Marshal(payload)
	return body, nil
}

// terminateInstancesBody builds the terminate request body from the tool
// arguments. Two mutually exclusive selectors: an explicit "keys" array, or a
// "processDefKey" with optional "q" (variable query) and "limit" (filter-mode
// per-call cap). At least one selector is required here; the server rejects
// supplying both.
func terminateInstancesBody(args map[string]any) ([]byte, error) {
	payload := map[string]any{}
	if raw, ok := args["keys"]; ok {
		arr, isArray := raw.([]any)
		if !isArray {
			return nil, fmt.Errorf("argument %q must be an array of instance keys", "keys")
		}
		keys := make([]uint64, 0, len(arr))
		for i, el := range arr {
			// Reuse the name-keyed integer coercion for each element so the array
			// accepts the same JSON shapes a scalar key argument does.
			k, err := argUint(map[string]any{"key": el}, "key")
			if err != nil {
				return nil, fmt.Errorf("keys[%d] must be a non-negative integer", i)
			}
			keys = append(keys, k)
		}
		payload["keys"] = keys
	}
	if _, ok := args["processDefKey"]; ok {
		k, err := argUint(args, "processDefKey")
		if err != nil {
			return nil, err
		}
		payload["processDefKey"] = k
	}
	if q := optString(args, "q"); q != "" {
		payload["q"] = q
	}
	if _, ok := args["limit"]; ok {
		limit, err := argUint(args, "limit")
		if err != nil {
			return nil, err
		}
		payload["limit"] = limit
	}
	_, hasKeys := payload["keys"]
	_, hasDef := payload["processDefKey"]
	if !hasKeys && !hasDef {
		return nil, fmt.Errorf("provide either %q or %q", "keys", "processDefKey")
	}
	body, _ := json.Marshal(payload)
	return body, nil
}

// claimTaskBody builds the claim request body {assignee} from the tool
// arguments. The endpoint's body is optional; forwarding {"assignee":""} when no
// assignee is given preserves the server's own semantics — with auth on that
// self-claims for the caller, with auth off it is rejected as "assignee required".
func claimTaskBody(args map[string]any) []byte {
	body, _ := json.Marshal(map[string]any{"assignee": optString(args, "assignee")})
	return body
}

// withProjectID appends an optional ?projectId= filter to a list path when the
// tool arguments carry one, so the design-time list reads can be scoped to a
// project exactly as the HTTP endpoints allow.
func withProjectID(path string, args map[string]any) string {
	if pid := optString(args, "projectId"); pid != "" {
		return path + "?projectId=" + url.QueryEscape(pid)
	}
	return path
}

// searchInstancesPath builds the instance-search path for a query, escaping the
// raw query string into the ?q= parameter the endpoint parses (a bare instance
// key, name=value with the name exact and the value a substring, or free text over
// names/values). A non-empty process key narrows the search to that definition,
// which is also what lets the server read that definition's index instead of every
// instance.
// listInstancesPath builds the instances-listing URL from the tool's optional
// arguments. Every one of them is a narrowing, and the unscoped call — no
// arguments at all — stays the bare path it always was.
//
// The one combination it refuses itself is 'element' without 'process'. The server
// refuses it too, but as an HTTP 400 an agent then has to interpret; saying it here
// makes the reason part of the tool's own answer, and costs a round trip nobody
// wanted to make.
func listInstancesPath(args map[string]any) (string, error) {
	q := url.Values{}
	process, hasProcess, err := optPositiveUint(args, "process")
	if err != nil {
		return "", err
	}
	if hasProcess {
		q.Set("process", strconv.FormatUint(process, 10))
	}
	if element := optString(args, "element"); element != "" {
		if !hasProcess {
			return "", fmt.Errorf("argument \"element\" requires \"process\": a BPMN element id is only meaningful within the version that defines it")
		}
		q.Set("element", element)
	}
	if state := optString(args, "state"); state != "" {
		q.Set("state", state)
	}
	limit, hasLimit, err := optPositiveUint(args, "limit")
	if err != nil {
		return "", err
	}
	if hasLimit {
		q.Set("limit", strconv.FormatUint(limit, 10))
	}
	// The cursor is passed through exactly as the server wrote it. It is a string,
	// unlike the task inbox's, because the finished half's position is a (completion
	// time, instance key) pair — completion order is not key order, so one number
	// cannot name a place in it. Nothing here parses it: a cursor this tool
	// interpreted would be a cursor it could get wrong.
	if before := optString(args, "before"); before != "" {
		q.Set("before", before)
	}
	// "preview" cuts long variable values to their beginning on the server, so a page of
	// instances holding uploaded files does not cost an agent its context. Passed through
	// as given; the server refuses a mode it does not know.
	if values := optString(args, "values"); values != "" {
		q.Set("values", values)
	}
	if len(q) == 0 {
		return "/api/v1/instances", nil
	}
	return "/api/v1/instances?" + q.Encode(), nil
}

// listInstancesPage runs the listing. The envelope comes from the server.
func listInstancesPage(c *Client, args map[string]any) (string, error) {
	path, err := listInstancesPath(args)
	if err != nil {
		return "", err
	}
	// Straight through: the server answers {items, total, totalExact, truncated,
	// nextCursor} itself now (ADR-0378).
	//
	// This function used to *be* that shape — it read a bare array, read the cap out of
	// X-Instances-Truncated and the cursor out of X-Instances-Next-Cursor, and stitched
	// the three into an object, because an agent handed a bare array has no way to tell
	// a complete listing from a page of one. A consumer rebuilding the envelope on its
	// own side is the clearest argument there was for putting it on the server's.
	return asText(c.get(path))
}

func searchInstancesPath(q, process, values string) string {
	path := "/api/v1/instances/search?q=" + url.QueryEscape(q)
	if process != "" {
		path += "&process=" + url.QueryEscape(process)
	}
	if values != "" {
		path += "&values=" + url.QueryEscape(values)
	}
	return path
}

// resolveIncidentBody builds the resolve request body {retries} from the tool
// arguments. The /resolve endpoint requires a JSON body; the server coerces a
// retries value below 1 up to 1, so an omitted argument (sending {"retries":0})
// grants the default single retry.
func resolveIncidentBody(args map[string]any) ([]byte, error) {
	retries := uint64(0)
	if _, ok := args["retries"]; ok {
		r, err := argUint(args, "retries")
		if err != nil {
			return nil, err
		}
		retries = r
	}
	body, _ := json.Marshal(map[string]any{"retries": retries})
	return body, nil
}

// resolveIncidentsBody builds the bulk-resolve request from the tool arguments:
// either an explicit key set or a scope, never both, and the API refuses a scope
// that names nothing (ADR-0337).
func resolveIncidentsBody(args map[string]any) ([]byte, error) {
	payload := map[string]any{}
	if raw, ok := args["keys"]; ok {
		arr, isArray := raw.([]any)
		if !isArray {
			return nil, fmt.Errorf("argument %q must be an array of element instance keys", "keys")
		}
		keys := make([]uint64, 0, len(arr))
		for i, el := range arr {
			k, err := argUint(map[string]any{"key": el}, "key")
			if err != nil {
				return nil, fmt.Errorf("keys[%d] must be a non-negative integer", i)
			}
			keys = append(keys, k)
		}
		payload["keys"] = keys
	}
	for _, name := range []string{"processDefKey", "processInstanceKey", "elementIndex", "retries", "limit"} {
		if _, ok := args[name]; !ok {
			continue
		}
		n, err := argUint(args, name)
		if err != nil {
			return nil, err
		}
		payload[name] = n
	}
	for _, name := range []string{"elementId", "type", "message"} {
		if v := optString(args, name); v != "" {
			payload[name] = v
		}
	}
	_, hasKeys := payload["keys"]
	scoped := false
	for _, name := range []string{"processDefKey", "processInstanceKey", "elementId", "elementIndex", "type", "message"} {
		if _, ok := payload[name]; ok {
			scoped = true
		}
	}
	if !hasKeys && !scoped {
		return nil, fmt.Errorf("name what to resolve: %q, or a scope (%q / %q / %q / %q / %q / %q)",
			"keys", "processDefKey", "processInstanceKey", "elementId", "elementIndex", "type", "message")
	}
	if hasKeys && scoped {
		return nil, fmt.Errorf("provide either %q or a scope, not both", "keys")
	}
	body, _ := json.Marshal(payload)
	return body, nil
}

// messageBody builds the publish-message request body {name, correlationKey?,
// variables} from the tool arguments. name is placed by the caller (already
// validated non-empty); the optional variables object is validated here and the
// server reads it from the same body via parseStartVariables.
func messageBody(name string, args map[string]any) ([]byte, error) {
	vars, err := optVariablesMap(args)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"name": name, "variables": vars}
	if ck := optString(args, "correlationKey"); ck != "" {
		payload["correlationKey"] = ck
	}
	// A time to live keeps a message nothing waits for yet; an id makes a retry of it a
	// no-op while it lives (ADR-0370). The server checks both.
	ttl, ok, err := optPositiveUint(args, "timeToLiveMs")
	if err != nil {
		return nil, err
	}
	if ok {
		payload["timeToLiveMs"] = ttl
	}
	if id := optString(args, "messageId"); id != "" {
		payload["messageId"] = id
	}
	body, _ := json.Marshal(payload)
	return body, nil
}

func stringProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

// valuesProp is the 'values' argument of the instance listing and search tools: the
// server's ?values= mode, which cuts long variable values when it is "preview".
var valuesProp = map[string]any{
	"type": "string",
	"enum": []any{"full", "preview"},
	"description": "Optional: \"preview\" cuts every variable value longer than 512 bytes to its beginning and marks it " +
		"truncated, with its size in bytes and its line count (a text) or its shape and element count (JSON). " +
		"\"full\", the default, returns values whole. Use preview to scan many instances; read one whole with " +
		"atlas_search_instances and its bare key.",
}

// authoringTools are the design-time and human-task tools that let an agent set a
// scenario up end to end: create a project (a "folder"), save its diagram draft,
// forms, and decision, deploy the project (bundling the decision), and drive the
// resulting human tasks. Each is a thin adapter over one /api/v1 endpoint, exactly
// like the runtime tools (ADR-0016).
func authoringTools() []Tool {
	return []Tool{
		{
			Name: "atlas_create_project",
			Description: "Deprecated — use atlas_create_application (ADR-0128). Create a project (a " +
				"folder that groups a scenario's diagrams, forms, and rules — DMN decision references). Returns the " +
				"project's id — pass it to the other authoring tools to file artifacts under this project.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"name": stringProp("The project (folder) name, e.g. \"CSV_Test\".")},
				"required":   []any{"name"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				name, err := argString(args, "name")
				if err != nil {
					return "", err
				}
				body, _ := json.Marshal(map[string]string{"name": name})
				return asText(c.post("/api/v1/projects", "application/json", body))
			},
		},
		{
			Name:        "atlas_list_projects",
			Description: "Deprecated — use atlas_list_applications (ADR-0128). List projects (folders) with their id, name, and metadata.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/projects"))
			},
		},
		{
			Name: "atlas_delete_project",
			Description: "Deprecated — use atlas_delete_application (ADR-0128). Delete a design-time " +
				"project by id. The operation is idempotent. It removes only the project folder; tagged " +
				"drafts and rules (decision references) remain and become ungrouped. When authentication is " +
				"enabled, the caller must have the project owner role.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The project id from atlas_create_project or atlas_list_projects.")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				if _, err := c.del("/api/v1/projects/" + url.PathEscape(id)); err != nil {
					return "", err
				}
				confirmation, _ := json.Marshal(map[string]any{"deleted": true, "id": id})
				return string(confirmation), nil
			},
		},
		// Process applications (ADR-0128): the canonical vocabulary for the project
		// container. These tools proxy /api/v1/applications, the routes the
		// atlas_*_project tools' /api/v1/projects paths are now deprecated aliases of.
		{
			Name: "atlas_create_application",
			Description: "Create a process application (a container that groups a scenario's diagrams, " +
				"forms, and rules (DMN decision references) and publishes them together, ADR-0128). Returns the " +
				"application's id — pass it to the other authoring tools to file artifacts under it.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"name": stringProp("The application name, e.g. \"Onboarding\".")},
				"required":   []any{"name"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				name, err := argString(args, "name")
				if err != nil {
					return "", err
				}
				body, _ := json.Marshal(map[string]string{"name": name})
				return asText(c.post("/api/v1/applications", "application/json", body))
			},
		},
		{
			Name:        "atlas_list_applications",
			Description: "List process applications with their id, name, and metadata (ADR-0128).",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/applications"))
			},
		},
		{
			Name: "atlas_copy_application",
			Description: "Copy a process application into a new one on this server (ADR-draft-application-copy). " +
				"The copy gets the given name, a new portable key, and every process and form under its id plus one " +
				"suffix (idSuffix, else the first free of _copy, _copy2, …), with the references between them " +
				"rewritten — a call activity calls the copy's process, a user task opens the copy's form. Decision " +
				"references become new records pointing at the SAME models (sharedModels in the answer): changing " +
				"such a model changes both applications. Releases, deployments, instances, members and start grants " +
				"are not copied. Returns the new application's id under applicationId and, under ids, each source " +
				"artifact's new id. Pass dryRun=true to see the plan without writing anything.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":       stringProp("The source application id (from atlas_list_applications)."),
					"name":     stringProp("The copy's name, e.g. \"Onboarding Schulung\"."),
					"idSuffix": stringProp("Optional suffix every process and form id of the copy takes, e.g. \"_schulung\" (letters, digits, _ - . only). Refused when an id it gives is already taken."),
					"constants": map[string]any{"type": "boolean",
						"description": "Copy the application's constants too (default true); only an administrator's copy sets them."},
					"dryRun": map[string]any{"type": "boolean",
						"description": "Answer the plan alone; nothing is written."},
				},
				"required": []any{"id", "name"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				name, err := argString(args, "name")
				if err != nil {
					return "", err
				}
				payload := map[string]any{"name": name}
				if sfx := optString(args, "idSuffix"); sfx != "" {
					payload["idSuffix"] = sfx
				}
				if v, ok := args["constants"].(bool); ok {
					payload["constants"] = v
				}
				if args["dryRun"] == true {
					payload["dryRun"] = true
				}
				body, _ := json.Marshal(payload)
				return asText(c.post("/api/v1/applications/"+url.PathEscape(id)+"/copy", "application/json", body))
			},
		},
		{
			Name: "atlas_delete_application",
			Description: "Delete a design-time process application by id. The operation is idempotent. " +
				"By default it removes only an empty application container, and is refused while the " +
				"application still holds drafts, forms, decision references or deployments, which would " +
				"then belong to no application: move them first. purge=true deletes everything " +
				"the application owns on this server as well — deployed versions after cancelling their " +
				"running instances (that needs the operator or admin role), decision deployments, drafts, " +
				"forms, references and models — irreversibly, even where a catalogue product, an order or " +
				"another application's process still needs them. Read atlas_application_deletion_preview " +
				"first and purge only when the person you work for has decided to. When authentication is " +
				"enabled, the caller must have the owner role (ADR-0128).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": stringProp("The application id from atlas_create_application or atlas_list_applications."),
					"purge": map[string]any{"type": "boolean",
						"description": "Delete everything the application owns on this server too, running instances included. Irreversible."},
				},
				"required": []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				path := "/api/v1/applications/" + url.PathEscape(id)
				purge := args["purge"] == true
				if purge {
					path += "?purge=true"
				}
				if _, err := c.del(path); err != nil {
					return "", err
				}
				confirmation, _ := json.Marshal(map[string]any{"deleted": true, "id": id, "purged": purge})
				return string(confirmation), nil
			},
		},
		{
			Name: "atlas_application_deletion_preview",
			Description: "Read what deleting a process application with purge=true would remove — every " +
				"deployed version with its running instances, decision deployments, drafts, forms, " +
				"rules (decision references), Panorama and information models — and what outside the application " +
				"would stop working: catalogue products binding its processes, order lines that could still " +
				"start them, other applications' processes evaluating its decisions. Also says whether the " +
				"purge would be refused, and whether the caller lacks the operator role the cancellations " +
				"need. Read-only; owner only.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The application id whose deletion to preview.")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/applications/" + url.PathEscape(id) + "/deletion-preview"))
			},
		},
		{
			Name: "atlas_list_unassigned",
			Description: "List what belongs to no application and you may see: deployed processes " +
				"(with their version keys, and how many versions are filed elsewhere), drafts, forms, " +
				"rules (decision references), decision drafts and decision deployments. These were " +
				"written before every artifact had to belong to an application; nothing new can be " +
				"created unassigned. File them with atlas_adopt_artifacts. Read-only.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/unassigned"))
			},
		},
		{
			Name: "atlas_adopt_artifacts",
			Description: "File artifacts that belong to no application (atlas_list_unassigned) under one " +
				"application in one request: deployed processes by process id (every version moves, and " +
				"the other pools of a collaboration), drafts by process id, forms, rules (decision " +
				"references, with their unfiled decision drafts), decision drafts and decision deployment " +
				"keys. Metadata only: nothing is redeployed and running instances are untouched. Anything " +
				"that is already filed, or does not exist, refuses the whole request and nothing moves. " +
				"Needs editor on the application. Which application a process belongs to is its owner's " +
				"decision: confirm the grouping with the person you work for before adopting.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"applicationId":       stringProp("The application to file the artifacts under."),
					"processes":           arrayProp("Deployed process ids."),
					"drafts":              arrayProp("BPMN draft process ids."),
					"forms":               arrayProp("Form ids."),
					"decisionReferences":  arrayProp("Rule (decision reference) ids."),
					"decisionDrafts":      arrayProp("Decision draft ids."),
					"decisionDeployments": arrayProp("Decision deployment keys (integers)."),
				},
				"required": []any{"applicationId"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "applicationId")
				if err != nil {
					return "", err
				}
				payload := map[string]any{}
				for _, k := range []string{"processes", "drafts", "forms", "decisionReferences", "decisionDrafts", "decisionDeployments"} {
					if v, ok := args[k].([]any); ok && len(v) > 0 {
						payload[k] = v
					}
				}
				body, _ := json.Marshal(payload)
				return asText(c.post("/api/v1/applications/"+url.PathEscape(id)+"/adopt", "application/json", body))
			},
		},
		{
			Name: "atlas_save_draft",
			Description: "Save a BPMN 2.0 XML diagram as a draft in an application (projectId, from " +
				"atlas_create_application or atlas_list_applications). Every new draft belongs to an " +
				"application; a draft already filed keeps its application. The process id and name are read " +
				"from the diagram. A draft is design-time only — deploy it with atlas_deploy_application or " +
				"atlas_deploy.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"xml":       stringProp("The full BPMN 2.0 XML diagram to save as a draft."),
					"projectId": stringProp("The application id to file the draft under (from atlas_create_application)."),
				},
				"required": []any{"xml", "projectId"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				xml, err := argString(args, "xml")
				if err != nil {
					return "", err
				}
				path := "/api/v1/drafts"
				if pid := optString(args, "projectId"); pid != "" {
					path += "?projectId=" + url.QueryEscape(pid)
				}
				return asText(c.post(path, "application/xml", []byte(xml)))
			},
		},
		{
			Name: "atlas_save_form",
			Description: "Create or overwrite a form (a form-js JSON schema) by id in an application " +
				"(projectId). Every form belongs to an application. A user task binds to it by its formId. " +
				"Overwriting the same id updates it.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":        stringProp("The form id a user task's formId references."),
					"name":      stringProp("Optional display name (defaults to the id)."),
					"schema":    objectProp("The form-js schema document (an object with type and components)."),
					"projectId": stringProp("The application id to file the form under."),
				},
				"required": []any{"id", "schema", "projectId"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				schema, err := argObjectJSON(args, "schema")
				if err != nil {
					return "", err
				}
				payload := map[string]any{"id": id, "schema": json.RawMessage(schema)}
				if n := optString(args, "name"); n != "" {
					payload["name"] = n
				}
				if p := optString(args, "projectId"); p != "" {
					payload["projectId"] = p
				}
				body, _ := json.Marshal(payload)
				return asText(c.post("/api/v1/forms", "application/json", body))
			},
		},
		{
			Name: "atlas_upload_decision_model",
			Description: "Upload a DMN 1.x XML model under a handle so a decision it declares can be " +
				"resolved at deploy time. Pair it with atlas_register_decision (modelRef = this handle) " +
				"and deploy via atlas_deploy_project to bundle the decision into a business rule task.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"handle": stringProp("The model handle to store it under (referenced by a decision's modelRef)."),
					"xml":    stringProp("The full DMN XML document."),
				},
				"required": []any{"handle", "xml"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				handle, err := argString(args, "handle")
				if err != nil {
					return "", err
				}
				xml, err := argString(args, "xml")
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/dmn-models?handle="+url.QueryEscape(handle), "application/xml", []byte(xml)))
			},
		},
		{
			Name: "atlas_try_decision",
			Description: "Try a DMN model against sample inputs without deploying anything: returns what the " +
				"decision produced and the temis trace saying which rules fired and why. The model is the one " +
				"in the request, so this works on a decision that is stored nowhere yet — use it to check a " +
				"decision table you just wrote before atlas_upload_decision_model or atlas_deploy_decision. " +
				"Omit decisionId to be told what the model offers and which inputs each decision wants.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"xml":        stringProp("The full DMN XML document to try."),
					"decisionId": stringProp("Which decision in the model to run. Omitted, the model is only described."),
					"inputs":     map[string]any{"type": "object", "description": "The decision's input values, by input data name."},
				},
				"required": []any{"xml"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				xml, err := argString(args, "xml")
				if err != nil {
					return "", err
				}
				payload := map[string]any{"xml": xml}
				if id, _ := args["decisionId"].(string); id != "" {
					payload["decisionId"] = id
				}
				if in, ok := args["inputs"].(map[string]any); ok {
					payload["inputs"] = in
				}
				body, _ := json.Marshal(payload)
				return asText(c.post("/api/v1/decisions/evaluate", "application/json", body))
			},
		},
		{
			Name: "atlas_deploy_decision",
			Description: "Deploy one DMN model as a decision deployment: durable, versioned, and " +
				"evaluable on its own, without publishing the whole application around it. The " +
				"counterpart of atlas_deploy for a single diagram. Use it to try a decision on the " +
				"engine; use atlas_upload_decision_model plus atlas_register_decision first when a " +
				"business rule task must also be able to name it, since the picker resolves " +
				"references, not deployments.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"xml":       stringProp("The full DMN XML document to deploy."),
					"projectId": stringProp("The application id to file the deployment under; every decision deployment belongs to an application."),
					"modelRef":  stringProp("Optional model handle this was authored as, recorded as the deployment's provenance."),
				},
				"required": []any{"xml", "projectId"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				xml, err := argString(args, "xml")
				if err != nil {
					return "", err
				}
				q := url.Values{}
				if pid, _ := args["projectId"].(string); pid != "" {
					q.Set("projectId", pid)
				}
				if ref, _ := args["modelRef"].(string); ref != "" {
					q.Set("modelRef", ref)
				}
				path := "/api/v1/decision-deployments"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return asText(c.post(path, "application/xml", []byte(xml)))
			},
		},
		{
			Name: "atlas_register_decision",
			Description: "Register a rule — the Console's name for a decision reference (name + modelRef) — so a business rule task's " +
				"calledDecision resolves to an uploaded model at deploy time, in an application (projectId). " +
				"modelRef is the handle used with atlas_upload_decision_model.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":      stringProp("The rule (decision reference) name (typically the decisionId a rule task calls)."),
					"modelRef":  stringProp("The model handle (from atlas_upload_decision_model) that provides the decision."),
					"projectId": stringProp("The application id to file the reference under."),
				},
				"required": []any{"name", "modelRef", "projectId"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				name, err := argString(args, "name")
				if err != nil {
					return "", err
				}
				modelRef, err := argString(args, "modelRef")
				if err != nil {
					return "", err
				}
				payload := map[string]any{"name": name, "modelRef": modelRef}
				if p := optString(args, "projectId"); p != "" {
					payload["projectId"] = p
				}
				body, _ := json.Marshal(payload)
				return asText(c.post("/api/v1/dmnrefs", "application/json", body))
			},
		},
		{
			Name: "atlas_deployed_decisions",
			Description: "List deployed DMN decisions — one row per decision across all deployed definitions, " +
				"with the processes that reference it and how many times it has been evaluated. The decisions " +
				"overview, the counterpart to atlas_list_processes.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/decisions/deployed"))
			},
		},
		{
			Name: "atlas_decision_deployments",
			Description: "List the DMN decisions deployed as durable runtime artifacts — one row per decision " +
				"and version, with the application it was published from, the model and checksum behind it, and " +
				"whether it is the current version. This is what a process's latest-bound business rule task is " +
				"pinned to when the process is deployed, so a superseded version stays listed as long as a " +
				"definition still evaluates it. Optionally narrowed to one application or to one decision's " +
				"version history.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"applicationId": stringProp("Only decisions published from this application (from atlas_list_applications)."),
					"decisionId":    stringProp("Only this decision's versions, newest first."),
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				q := url.Values{}
				if v := optString(args, "applicationId"); v != "" {
					q.Set("applicationId", v)
				}
				if v := optString(args, "decisionId"); v != "" {
					q.Set("decisionId", v)
				}
				path := "/api/v1/decision-deployments"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_deployed_decision_model",
			Description: "Get the DMN XML of one deployed decision by its deployment key (from " +
				"atlas_decision_deployments) — the exact source the runtime was built from. Different from " +
				"atlas_get_decision_model, which reads the design-time model file behind a handle: that file is " +
				"edited in place, so only the deployment still knows what a running process evaluates.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"key": stringProp("The decision deployment key (from atlas_decision_deployments).")},
				"required":   []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argString(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/decision-deployments/" + url.PathEscape(key) + "/xml"))
			},
		},
		{
			Name: "atlas_decision_evaluations",
			Description: "List every retained evaluation of one DMN decision by its decision id — newest first, " +
				"each with the instance that made it, the inputs, outputs, and trace. Drill into a decision across " +
				"all its instances (the cross-instance counterpart to atlas_instance_decisions). An unknown id has " +
				"no evaluations and returns [].",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The decision id (from atlas_deployed_decisions or atlas_list_decisions).")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/decisions/" + url.PathEscape(id) + "/evaluations"))
			},
		},
		{
			Name: "atlas_dmnref_graph",
			Description: "Read a rule's (decision reference's) decision requirements graph (DRD) — its decision nodes and " +
				"the requirement edges between them — by the reference id from atlas_register_decision. Refused " +
				"with a not-found error if no reference has that id.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The rule (decision reference) id (from atlas_register_decision or atlas_list_projects artifacts).")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/dmnrefs/" + url.PathEscape(id) + "/graph"))
			},
		},
		{
			Name: "atlas_dmnref_logic",
			Description: "Read a rule's (decision reference's) logic, element by element: each decision's and business " +
				"knowledge model's boxed expression (literal, decision table, context, list, relation, invocation, " +
				"conditional, filter, iterator) as the engine's typed view — what atlas_dmnref_graph's nodes compute. " +
				"Refused with a not-found error if no reference has that id.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The rule (decision reference) id (from atlas_register_decision or atlas_list_projects artifacts).")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/dmnrefs/" + url.PathEscape(id) + "/logic"))
			},
		},
		{
			Name: "atlas_decision_binding",
			Description: "Read which model a business rule task's binding resolves its decision to, with that model's " +
				"requirements graph and logic. For a draft's task give binding (latest, version or deployment) and, for " +
				"version, the version: it is resolved as a deploy now and the worker would. For a deployed definition's task " +
				"give processKey and elementId instead: it is resolved as the worker resolves it for that definition.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":         stringProp("The decision id the task names."),
					"binding":    stringProp("latest (default), version or deployment — for a draft's task."),
					"version":    stringProp("The decision version a version-bound task names."),
					"processKey": stringProp("A deployed definition's key (from atlas_list_processes), to resolve its task instead."),
					"elementId":  stringProp("The business rule task's element id in that definition."),
				},
				"required": []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				q := url.Values{}
				for _, k := range []string{"binding", "version", "processKey", "elementId"} {
					if v, _ := args[k].(string); v != "" {
						q.Set(k, v)
					}
				}
				path := "/api/v1/decisions/" + url.PathEscape(id) + "/binding"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_get_decision_model",
			Description: "Get the raw DMN XML stored under a model handle — the handle used with " +
				"atlas_upload_decision_model, i.e. a rule's (decision reference's) modelRef. Refused with a not-found error " +
				"if no model matches the handle.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"ref": stringProp("The model handle (from atlas_upload_decision_model).")},
				"required":   []any{"ref"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				ref, err := argString(args, "ref")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/dmn-models/" + url.PathEscape(ref) + "/xml"))
			},
		},
		{
			Name: "atlas_deploy_project",
			Description: "Deprecated — use atlas_deploy_application (ADR-0128). Deploy a project by id: " +
				"compiles its diagram draft(s) and bundles the decisions its registered references " +
				"resolve, so a deployed business rule task can evaluate them. Returns the deployed definitions.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The project id to deploy (from atlas_create_project).")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/projects/"+url.PathEscape(id)+"/deploy", "application/json", []byte("")))
			},
		},
		{
			Name: "atlas_deploy_application",
			Description: "Publish a process application by id: validates and deploys its artifacts as one " +
				"bundle — compiles its diagram draft(s) and bundles the decisions its registered " +
				"references resolve, so a deployed business rule task can evaluate them. Returns the " +
				"deployed definitions (ADR-0128).",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The application id to publish (from atlas_create_application).")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/applications/"+url.PathEscape(id)+"/deploy", "application/json", []byte("")))
			},
		},
		{
			Name: "atlas_publish_application",
			Description: "Publish a process application by id: deploy its artifacts as one bundle and " +
				"record the next application release — a versioned manifest of what shipped together. " +
				"Optionally carries a note describing the change. Returns the deployed definitions and " +
				"the minted release (ADR-0128). A bundle that does not validate deploys nothing and " +
				"records no release.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":   stringProp("The application id to publish (from atlas_create_application)."),
					"note": stringProp("Optional changelog note describing what this release changes."),
				},
				"required": []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				payload := map[string]string{}
				if note, ok := args["note"].(string); ok && note != "" {
					payload["note"] = note
				}
				body, _ := json.Marshal(payload)
				return asText(c.post("/api/v1/applications/"+url.PathEscape(id)+"/publish", "application/json", body))
			},
		},
		{
			Name: "atlas_application_releases",
			Description: "List a process application's release history, newest first: each release's " +
				"version, publish time, note, and the artifacts (with their versions) that shipped in it (ADR-0128).",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The application id whose releases to list.")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/applications/" + url.PathEscape(id) + "/releases"))
			},
		},
		{
			Name: "atlas_release_architecture",
			Description: "Read one release's architecture snapshot, taken when the release was recorded " +
				"(ADR-0471): the messages its processes receive and whether each starts an instance, the " +
				"workers they name with their Worker Type (a name authored as FEEL is reported as decided at " +
				"run time), the local decisions they evaluate, and the calls they make into processes of other " +
				"applications — each with the process and element that states it — and the job types its service " +
				"tasks hand to subscribed workers. A release recorded since the physical view exists also carries " +
				"what this installation had in place for it: its name and environment, its external address, the " +
				"public start links, and per worker whether Atlas runs it or a worker process leases it, its " +
				"endpoint as scheme, host and port, and the worker instances seen serving it; from format " +
				"version 4 also the rest of its configuration that is not a secret (mail provider, scanner " +
				"endpoint, agent model, identity policy, whether a credential is configured) and the inbound " +
				"subscriptions that publish a message the release receives. From format version 5 the data " +
				"layer (layers=data) holds the data objects with the elements that read and write them, the " +
				"stores, the classes and whether the information model defines them, and each personal-data " +
				"declaration with the workers and job types that can read it in plaintext; never a value. " +
				"From format version 6 the business layer (layers=business) holds the processes as work, the " +
				"roles their tasks and lanes name and the catalogue products they carry out — a product only for " +
				"a caller who may maintain its catalogue — and the strategy layer (layers=strategy) the " +
				"capabilities the release realises and the value streams that use them. From format version 7 " +
				"the application layer also holds the coupling: the messages and signals the release throws " +
				"and catches, the processes of other applications at the other end of each, and the event " +
				"feed; another application is named only to a caller who may see it. " +
				"A Worker's configuration the " +
				"caller may not see, and the instances for a caller who is not an operator, are withheld. " +
				"layers narrows the answer: application is the logical part, technology the physical part, and " +
				"the answer's layers field says which the release records and which it shows. A release " +
				"recorded before snapshots existed has none, and the error says so.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":      stringProp("The application id."),
					"version": integerProp("The release version, as atlas_application_releases lists it."),
					"layers": stringProp("Optional: the layers to show, comma-separated, of strategy, business, " +
						"application, data and technology. Default application,technology."),
				},
				"required": []any{"id", "version"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				version, err := argUint(args, "version")
				if err != nil {
					return "", err
				}
				path := "/api/v1/applications/" + url.PathEscape(id) + "/releases/" +
					strconv.FormatUint(version, 10) + "/architecture"
				if layers, _ := args["layers"].(string); layers != "" {
					path += "?layers=" + url.QueryEscape(layers)
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_application_deployments",
			Description: "Report what a process application currently has deployed on this server: its " +
				"published version and each definition's version, active flag, and running/finished " +
				"instance counts (ADR-0128).",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The application id whose deployments to report.")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/applications/" + url.PathEscape(id) + "/deployments"))
			},
		},
		{
			Name: "atlas_application_constants",
			Description: "Report the constants a process application holds on this installation — read by its " +
				"processes as application.NAME — and what its deployed processes declare from it " +
				"(<atlas:constant source=\"application\"/>): each required name with the processes reading it " +
				"and its state here — set, missing, covered by a fallback, or held with another type. A missing " +
				"constant means a start is refused and a timer or message start runs without it. Read-only: " +
				"setting constants is an administrator's per-installation decision (ADR-0453).",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The application id whose constants to report.")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/applications/" + url.PathEscape(id) + "/constants"))
			},
		},
		{
			Name: "atlas_server_constants",
			Description: "Report the constants this installation holds for every application — read by a process " +
				"as server.NAME — and what the deployed processes declare from it (<atlas:constant " +
				"source=\"server\"/>), each with its state here: set, missing, covered by a fallback, or held " +
				"with another type. Read-only: setting them is an administrator's decision " +
				"(ADR-0456).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get("/api/v1/server/constants"))
			},
		},
		{
			Name: "atlas_list_drafts",
			Description: "List saved BPMN diagram drafts (design-time), optionally filtered to one project. " +
				"Each entry has the process id, name, project, save time, who created it (ownerId, ownerName) and who " +
				"last saved it (savedBy, savedByName). Read a draft's XML with atlas_get_draft_xml; compare it with " +
				"what is deployed with atlas_compare_draft.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"projectId": stringProp("Optional project id to filter by (from atlas_create_project).")},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get(withProjectID("/api/v1/drafts", args)))
			},
		},
		{
			Name: "atlas_get_draft_xml",
			Description: "Get a saved draft's BPMN 2.0 XML by its process id (from atlas_list_drafts). Refused " +
				"with a not-found error if no draft has that process id.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The draft's process id (from atlas_list_drafts).")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/drafts/" + url.PathEscape(id) + "/xml"))
			},
		},
		{
			Name: "atlas_compare_draft",
			Description: "Compare a saved draft with a deployed version of its process — the newest unless " +
				"`key` names another. A draft and a deployment are separate records: saving does not deploy, " +
				"and deploying does not save, so the draft an application opens may lack a change that is " +
				"deployed (and the next publish would deploy the draft over it). Answers whether the two " +
				"are the same model (the diagram is not compared), where they first differ, the compared " +
				"version and the newest version number, and who last saved the draft and who deployed the " +
				"version. Check this before editing a draft you did not just save, and after a deploy that " +
				"did not go through atlas_save_draft.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":  stringProp("The draft's process id (from atlas_list_drafts)."),
					"key": stringProp("Optional definition key of the version to compare against (from atlas_list_processes); defaults to the newest version of the draft's process."),
				},
				"required": []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				path := "/api/v1/drafts/" + url.PathEscape(id) + "/comparison"
				if key, _ := args["key"].(string); key != "" {
					path += "?key=" + url.QueryEscape(key)
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_delete_draft",
			Description: "Delete a saved BPMN diagram draft by its process id (from atlas_list_drafts). " +
				"The operation is idempotent — deleting a draft that is not there succeeds. This is a " +
				"design-time delete only: a definition already deployed from this draft keeps running and " +
				"is unaffected (remove one with atlas_delete_process). Drafts are not versioned, so the " +
				"diagram is gone; read it back with atlas_get_draft_xml first if it may be wanted again.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The draft's process id (from atlas_list_drafts).")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				if _, err := c.del("/api/v1/drafts/" + url.PathEscape(id)); err != nil {
					return "", err
				}
				confirmation, _ := json.Marshal(map[string]any{"deleted": true, "id": id})
				return string(confirmation), nil
			},
		},
		{
			Name: "atlas_list_forms",
			Description: "List saved form definitions (design-time), optionally filtered to one project. Each " +
				"entry has the form id and name. Read a form's schema with atlas_get_form.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"projectId": stringProp("Optional project id to filter by (from atlas_create_project).")},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get(withProjectID("/api/v1/forms", args)))
			},
		},
		{
			Name: "atlas_get_form",
			Description: "Get a form definition (its form-js schema) by its form id (from atlas_list_forms). " +
				"Refused with a not-found error if no form has that id.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The form id (from atlas_list_forms).")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/forms/" + url.PathEscape(id)))
			},
		},
		{
			Name: "atlas_list_decision_refs",
			Description: "List registered rules — DMN decision references (name + modelRef, from atlas_register_decision) — " +
				"optionally filtered to one project. These are the design-time artifacts; atlas_deployed_decisions " +
				"is the runtime counterpart.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"projectId": stringProp("Optional project id to filter by (from atlas_create_project).")},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get(withProjectID("/api/v1/dmnrefs", args)))
			},
		},
		{
			Name: "atlas_list_decisions",
			Description: "List the DMN decisions (with their inputs and outputs) discoverable from the registered " +
				"rules (decision references), optionally filtered to one project. Use a decision's id as a business rule " +
				"task's calledDecision. Each row carries `deployed`: false means the decision is in the model and " +
				"callable by name, but the engine cannot run it yet, so a task wired to it is refused at deploy.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"projectId": stringProp("Optional project id to filter by (from atlas_create_project).")},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get(withProjectID("/api/v1/decisions", args)))
			},
		},
		{
			Name: "atlas_list_tasks",
			Description: "List active (open) user tasks with optional limit, newest-first cursor, or " +
				"process-instance filter. Returns {items, truncated, nextCursor}; use nextCursor as before " +
				"to fetch the next older global page. Use a task key from items with atlas_complete_task.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Maximum tasks to return (API default 500, capped at 5000).",
					},
					"before": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Newest-first job-key cursor from nextCursor; use for global listing without processInstance.",
					},
					"processInstance": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Restrict tasks to one process instance key.",
					},
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				query := url.Values{}
				for _, name := range []string{"limit", "before", "processInstance"} {
					value, present, err := optPositiveUint(args, name)
					if err != nil {
						return "", err
					}
					if present {
						query.Set(name, strconv.FormatUint(value, 10))
					}
				}
				path := "/api/v1/tasks"
				if encoded := query.Encode(); encoded != "" {
					path += "?" + encoded
				}

				// Straight through, as for instances above: the envelope is the
				// server's now (ADR-0378).
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_complete_task",
			Description: "Complete an open user task by its task key, submitting its form data as " +
				"variables (the same shape a human submitting the form would). Drives the instance forward. " +
				"Use the task key from atlas_list_tasks, not a process or instance key.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":       map[string]any{"type": "integer", "description": "The task key (from atlas_list_tasks) to complete."},
					"variables": objectProp("The completion variables (form data), e.g. {\"csvText\": \"...\"}. Omit for none."),
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				body, err := optVariablesBody(args)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/tasks/"+strconv.FormatUint(key, 10)+"/complete", "application/json", body))
			},
		},
		{
			Name: "atlas_get_task",
			Description: "Fetch one open user task by its task key — the deep-link read primitive, so a task " +
				"stays reachable outside a capped atlas_list_tasks page. Returns the task's process, element, " +
				"documentation (the modeler's work instruction for it, when the element carries one), assignee, " +
				"form, priority, and due date. Refused with a not-found error if the key is not an open user task.",
			InputSchema: keyArg("The task key (from atlas_list_tasks) to fetch."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/tasks/" + strconv.FormatUint(key, 10)))
			},
		},
		{
			Name: "atlas_list_completed_tasks",
			Description: "List the user tasks the connected person completed, newest first (ADR-0554), for as " +
				"long as each instance's history is kept. Returns {items, nextCursor}; each item names the task, its " +
				"process, when it was completed and the form revision it was answered through. Hand nextCursor back as " +
				"'cursor' for the next, older page. Tasks completed before this list existed are not in it. Use a key " +
				"with atlas_get_completed_task to see what was answered.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit":   map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "description": "Maximum tasks to return (default 50, max 200)."},
					"cursor":  map[string]any{"type": "string", "description": "nextCursor of the previous page."},
					"process": map[string]any{"type": "string", "description": "Only tasks of this process id."},
					"from":    map[string]any{"type": "string", "description": "Completed at or after this instant (RFC 3339 or YYYY-MM-DD)."},
					"to":      map[string]any{"type": "string", "description": "Completed before this instant (RFC 3339 or YYYY-MM-DD)."},
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				query := url.Values{}
				limit, present, err := optPositiveUint(args, "limit")
				if err != nil {
					return "", err
				}
				if present {
					query.Set("limit", strconv.FormatUint(limit, 10))
				}
				for _, name := range []string{"cursor", "process", "from", "to"} {
					if v := optString(args, name); v != "" {
						query.Set(name, v)
					}
				}
				path := "/api/v1/tasks/completed"
				if encoded := query.Encode(); encoded != "" {
					path += "?" + encoded
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_get_completed_task",
			Description: "Show one task the connected person completed again, read-only (ADR-0554): the task, the " +
				"form revision it was answered through (null with formMissing when that form was deleted), the " +
				"variables the form binds as they stood once it was answered, which of them were the answer, and " +
				"which can no longer be read because their data subject was erased. Refused with a not-found error " +
				"for a task the person did not complete.",
			InputSchema: keyArg("The task key (from atlas_list_completed_tasks) to show."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/tasks/completed/" + strconv.FormatUint(key, 10)))
			},
		},
		{
			Name: "atlas_assignable_users",
			Description: "List the users an open task can be assigned to — each with a username and optional " +
				"display name. Feed a returned username as the 'assignee' for atlas_claim_task. Assigning work is " +
				"an everyday Tasks action (ADR-0045), so this is available to any authenticated caller (and open when " +
				"auth is off); disabled accounts are excluded. Returns [] when no enabled users exist.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/users/assignable"))
			},
		},
		{
			Name: "atlas_claim_task",
			Description: "Claim (assign) an open user task by its task key. 'assignee' names the user to assign " +
				"it to; omit it only when the server has authentication enabled, where an empty assignee claims the " +
				"task for the calling identity (without auth an assignee is required). Refused with a not-found error " +
				"if the key is not an open task. Returns {taskKey, assignee}.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":      map[string]any{"type": "integer", "description": "The task key (from atlas_list_tasks) to claim."},
					"assignee": stringProp("The user to assign the task to. Required unless the server authenticates the caller."),
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/tasks/"+strconv.FormatUint(key, 10)+"/claim", "application/json", claimTaskBody(args)))
			},
		},
		{
			Name: "atlas_unclaim_task",
			Description: "Release (unassign) an open user task by its task key, clearing its assignee so it is " +
				"available again. Refused with a not-found error if the key is not an open task. Returns " +
				"{taskKey, assignee} with an empty assignee.",
			InputSchema: keyArg("The task key (from atlas_list_tasks) to release."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/tasks/"+strconv.FormatUint(key, 10)+"/unclaim", "application/json", []byte("{}")))
			},
		},
	}
}
