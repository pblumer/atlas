package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Tool is one MCP tool: its advertised name, human/model-facing description,
// JSON Schema for arguments, and the handler that fulfils a call by talking to
// the Atlas server.
type Tool struct {
	Name        string
	Description string
	InputSchema map[string]any
	Handler     func(c *Client, args map[string]any) (string, error)
	// Catalogue marks a tool of the shop, the catalogue, the orders or the
	// inventory: one an adapter built WithoutCatalogue does not offer, because the
	// server it fronts does not serve the route behind it
	// (ADR-0434).
	// TestWithoutCatalogueOffersNoToolOfTheArea fails for a tool of the area that
	// does not say so.
	Catalogue bool
	// Knowledge marks a tool of the knowledge engine (AKE10): only an adapter built
	// WithKnowledge offers it, because only a server started with --knowledge
	// serves the route behind it.
	Knowledge bool
}

// noArgs is the JSON Schema for a tool that takes no arguments.
func noArgs() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{},
	}
}

// keyArg is the JSON Schema for a tool whose only argument is a process
// definition key.
func keyArg(desc string) map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"key": map[string]any{
				"type":        "integer",
				"description": desc,
			},
		},
		"required": []any{"key"},
	}
}

// defaultTools is the set of tools this server exposes. Each maps directly onto
// an Atlas HTTP endpoint; the returned text is the endpoint's JSON (or XML) body
// so a model receives the server's structured response verbatim. The runtime
// tools are listed here; the design-time and human-task tools (projects, drafts,
// forms, decisions, task completion) are appended from authoringTools.
func defaultTools() []Tool {
	tools := append(runtimeTools(), authoringTools()...)
	tools = append(tools, collabTools()...)
	tools = append(tools, infomodelTools()...)
	tools = append(tools, capabilityTools()...)
	tools = append(tools, pubInterfaceTools()...)
	tools = append(tools, catalogTools()...)
	tools = append(tools, shopTools()...)
	tools = append(tools, hubTools()...)
	tools = append(tools, knowledgeTools()...)
	return append(tools, contentTools()...)
}

// runtimeTools are the deploy/instance/inspect tools.
func runtimeTools() []Tool {
	return []Tool{
		{
			Name:        "atlas_info",
			Description: "Get atlas server product and version information.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/info"))
			},
		},
		{
			Name: "atlas_deploy",
			Description: "Deploy a BPMN 2.0 XML process definition to atlas, into an application. The " +
				"model is compiled and validated; only elements atlas can execute are accepted. Without " +
				"projectId it files under the application of the draft with its process id, else of the " +
				"process's earlier versions; with none of these the deploy is refused, because every " +
				"process belongs to an application. Returns the assigned definition key, process id, and version.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"xml": map[string]any{
						"type":        "string",
						"description": "The full BPMN 2.0 XML document to deploy.",
					},
					"projectId": map[string]any{
						"type":        "string",
						"description": "The application id to deploy into (from atlas_create_application or atlas_list_applications).",
					},
				},
				"required": []any{"xml"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				xml, err := argString(args, "xml")
				if err != nil {
					return "", err
				}
				path := "/api/v1/deployments"
				if pid, _ := args["projectId"].(string); pid != "" {
					path += "?projectId=" + url.QueryEscape(pid)
				}
				return asText(c.post(path, "application/xml", []byte(xml)))
			},
		},
		{
			Name:        "atlas_list_processes",
			Description: "List all deployed process definitions with their key, process id, version, deploy time, and who deployed each version (deployedBy, deployedByName).",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/processes"))
			},
		},
		{
			Name:      "atlas_product_usage",
			Catalogue: true,
			Description: "Where one catalogue product is used, read out of the release backwards: " +
				"which catalogues offer it, which wholes carry it and whether integrally " +
				"(composition) or optionally (aggregation), what it needs, what needs it, what " +
				"it may never be held together with, and how many people hold it broken down by " +
				"origin. The reverse question — what breaks if this service is retired, rebound " +
				"or moved — cannot be answered from any forward view of the catalogue. Holders " +
				"are counted and never named.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"itemId": map[string]any{
						"type": "string",
						"description": "The catalogue product id, as a published release names it " +
							"(not its display text).",
					},
				},
				"required": []any{"itemId"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "itemId")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/catalog-products/" + url.PathEscape(id) + "/usage"))
			},
		},
		{
			Name:        "atlas_get_process_xml",
			Description: "Get the original BPMN XML of a deployed process definition by its key.",
			InputSchema: keyArg("The process definition key returned by atlas_deploy or atlas_list_processes."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/processes/" + strconv.FormatUint(key, 10) + "/xml"))
			},
		},
		{
			Name: "atlas_save_process_diagram",
			Description: "Save an adjusted diagram onto a deployed definition without redeploying it: " +
				"the submitted model's layout replaces the stored one, and nothing else about the " +
				"definition changes — same key, same version, same compiled process, same running " +
				"instances. Read the model with atlas_get_process_xml, move shapes, labels or edges, " +
				"and send the whole document back. Refused with a conflict if anything but the layout " +
				"differs from the deployed model; use atlas_deploy for that. A collaboration's pools " +
				"are all updated together, and the adjusted picture is what every view of that " +
				"definition draws from then on, finished instances included.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{
						"type":        "integer",
						"description": "The process definition key whose diagram to replace.",
					},
					"xml": map[string]any{
						"type":        "string",
						"description": "The full BPMN 2.0 XML document: the deployed model with its diagram adjusted.",
					},
				},
				"required": []any{"key", "xml"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				xml, err := argString(args, "xml")
				if err != nil {
					return "", err
				}
				return asText(c.put("/api/v1/processes/"+strconv.FormatUint(key, 10)+"/diagram",
					"application/xml", []byte(xml)))
			},
		},
		{
			Name: "atlas_process_runtime",
			Description: "Get live runtime state for one process definition: how many instances are " +
				"active and how many tokens sit on each BPMN element right now.",
			InputSchema: keyArg("The process definition key to inspect."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/processes/" + strconv.FormatUint(key, 10) + "/runtime"))
			},
		},
		{
			Name: "atlas_process_versions",
			Description: "List every deployed version of a process with what it still holds — the answer to " +
				"'which versions still have work in them'. Give any version's definition key; the answer covers " +
				"all versions of that process id, newest first, each with its key, version number, version tag, " +
				"deploy time, active flag (whether it may start instances by itself) and how many of its " +
				"instances are running, how many have finished and how many tokens are parked behind an " +
				"incident. A version with nothing in it is listed with zeroes. Use it before migrating or " +
				"deleting old versions, then atlas_list_instances with process=<key> for the instances of one.",
			InputSchema: keyArg("Any deployed version's process definition key (from atlas_list_processes)."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/processes/" + strconv.FormatUint(key, 10) + "/versions"))
			},
		},
		{
			Name: "atlas_compare_versions",
			Description: "Compare two deployed versions of one process: what changed from the version `with` names — " +
				"by default the one before — to the version `key` names. Lists every element added, removed or " +
				"changed, matched by element id, each with its type, name and container; for a changed element every " +
				"field it states differently (name, sourceRef/targetRef, condition, task definition, headers, input " +
				"and output mappings, script, form, event definition…) with its value before and after, as a path " +
				"like extensionElements/zeebe:ioMapping/zeebe:input[total]@source. Also whether the two are the " +
				"same model, where they first differ, and counts by kind. The diagram, formatting, attribute order, " +
				"attributes at their default and the incoming/outgoing hints are not compared. Use it before " +
				"migrating instances to a newer version (with atlas_migration_plan) and to say what a deploy " +
				"changed; compare a draft with a version with atlas_compare_draft.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":  map[string]any{"type": "integer", "description": "Definition key of the version to compare to — the newer one, usually (from atlas_list_processes or atlas_process_versions)."},
					"with": map[string]any{"type": "integer", "description": "Optional definition key of the version to compare from, a version of the same process; defaults to the version before `key`."},
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				path := "/api/v1/processes/" + strconv.FormatUint(key, 10) + "/comparison"
				if _, ok := args["with"]; ok {
					with, err := argUint(args, "with")
					if err != nil {
						return "", err
					}
					path += "?with=" + strconv.FormatUint(with, 10)
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_process_statistics",
			Description: "Get how one process definition's elements and sequence flows were used over a period, and " +
				"where the time went — the figures behind the Operations heatmap. For every element and flow of the " +
				"model, zeroes included (a zero is a path no instance took in the period): how many tokens arrived. " +
				"For every element: how long its instances took from activation to completion, and for a task split " +
				"at the moment a person claimed it or a Worker leased it into waiting and working — each as count, " +
				"mean, median, 90th percentile, maximum and total in milliseconds. A task completed without being " +
				"claimed has a duration but no split. Also the instances started, finished and running. 'from' and " +
				"'to' are RFC 3339 moments or unix nanoseconds (default: the beginning of retained history, and now). " +
				"At most a bounded number of instances is read, newest first; 'truncated' says when the bound cut " +
				"the period short. A result is shared for a minute, so 'to' says when it was folded. Times are " +
				"per task, never per person.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{
						"type":        "integer",
						"description": "The process definition key (from atlas_list_processes).",
					},
					"from": stringProp("Optional start of the period, inclusive: RFC 3339 or unix nanoseconds."),
					"to":   stringProp("Optional end of the period, exclusive: RFC 3339 or unix nanoseconds; default now."),
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				q := url.Values{}
				for _, name := range []string{"from", "to"} {
					if v := optString(args, name); v != "" {
						q.Set(name, v)
					}
				}
				path := "/api/v1/processes/" + strconv.FormatUint(key, 10) + "/statistics"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_call_activities",
			Description: "List every call activity across all deployed processes on this server, with " +
				"its caller, the process id it calls, its version binding and propagation flags, whether " +
				"it is a multi-instance loop, and whether the called process is currently deployed here " +
				"(resolved) or not (would park at runtime). The per-server call-activity management view.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/call-activities"))
			},
		},
		{
			Name: "atlas_collaboration_runtime",
			Description: "Get live runtime state for a collaboration (a multi-pool model) by one of its pool " +
				"definition keys: the pools, the token counts on each element, and the message flows between pools. " +
				"Refused with a not-found error if no deployment has that key.",
			InputSchema: keyArg("A pool's process definition key (from atlas_list_processes) in the collaboration to inspect."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/collaborations/" + strconv.FormatUint(key, 10) + "/runtime"))
			},
		},
		{
			Name: "atlas_create_instance",
			Description: "Start a new instance of a deployed process definition by its key and run it " +
				"until the engine goes idle. Optionally seed the instance scope with start variables " +
				"(the same {name: value} shape a human's start form submits); a declared start variable " +
				"left out takes the default the process declares. Returns the resulting " +
				"live instance counts.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{
						"type":        "integer",
						"description": "The process definition key to instantiate.",
					},
					"variables": objectProp("Optional start variables to seed the instance scope, e.g. {\"amount\": 42}. Omit for none."),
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
				return asText(c.post("/api/v1/processes/"+strconv.FormatUint(key, 10)+"/instances", "application/json", body))
			},
		},
		{
			Name: "atlas_list_instances",
			Description: "List process instances with their definition, version, token count, state and variables. " +
				"With no arguments: every instance in the engine, capped. 'process' narrows to one definition key and " +
				"reads that version's own index, so the cost is the page rather than the store — and it is what makes " +
				"'state' (active|finished|all) and cursor paging available. 'element' narrows further to the instances " +
				"whose token is sitting on that BPMN element id right now — the \"who is stuck on this task?\" " +
				"question, answered from the element's own index rather than by reading through the version; it needs " +
				"'process' (an element id is only meaningful within the version defining it) and lists live instances " +
				"only, since a finished instance holds no token. Returns {items, total, totalExact, truncated, " +
				"nextCursor} like atlas_list_tasks: hand nextCursor back as 'before' for the next, older page. " +
				"'total' is how many there are and 'totalExact' whether that is the population or merely what this " +
				"page saw — exact wherever a maintained counter knows it, which is one definition's halves and the " +
				"engine's live total. A truncated page with " +
				"no nextCursor means there is more but this listing has no position to resume from — narrow it with " +
				"'process' and a single 'state' to get one. To reach one particular instance use " +
				"atlas_search_instances, which answers a bare instance key with a point read.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"process": map[string]any{
						"type":        "integer",
						"description": "Optional process definition key (from atlas_list_processes): narrows to that version and reads its index.",
					},
					"element": stringProp("Optional BPMN element id (as written in the model, e.g. \"Eintritt_verbuchen\"): lists only the instances whose token is sitting on that element right now. Requires 'process'."),
					"state":   stringProp("Optional half to list: \"active\", \"finished\" or \"all\" (the default). A single half is what a cursor can page."),
					"limit": map[string]any{
						"type":        "integer",
						"description": "Optional maximum rows to return (default 1000, max 10000).",
					},
					"before": stringProp("Optional cursor: the nextCursor of a previous page, passed back verbatim, to fetch the next (older) page. Requires 'process' and a single 'state' — the two halves are ordered differently, so one cursor cannot address both."),
					"values": valuesProp,
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return listInstancesPage(c, args)
			},
		},
		{
			Name: "atlas_instances_summary",
			Description: "Per-definition instance counts — one row per deployed definition with its processId, " +
				"version, active and completed instance counts, and last-activity time. The operations overview.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/instances/summary"))
			},
		},
		{
			Name: "atlas_search_instances",
			Description: "Find instances by key or variable content. 'q' is a bare process instance key (looked up " +
				"directly, live or finished, and returned with its whole variable set), or \"name=value\" (variable " +
				"name exact), or a term matched over variable names and values. A term is matched whole — " +
				"\"kdnr=MT-100\" finds MT-100 and not MT-10001 — with * for any run of characters and ? for exactly " +
				"one, so \"*MT-1*\" is the substring search; \\* and \\? match those characters literally. A content " +
				"query returns the matching instances (active first, then most-recently-completed), each with the " +
				"variables that matched; that result is capped.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"q":       stringProp("The query: a bare instance key, or \"name=value\" (name exact), or a term over variable names/values. The term is matched whole; use * for any run of characters and ? for exactly one, and \\* or \\? for those characters themselves. When 'process' names a definition that declares the variable atlas:searchable, the value index answers it — exactly for a literal term, and from the pattern's literal head for a wild one."),
					"process": stringProp("Optional process definition key: narrows the search to that version, which also makes it read that version's index instead of every instance."),
					"values":  valuesProp,
				},
				"required": []any{"q"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				q, err := argString(args, "q")
				if err != nil {
					return "", err
				}
				return asText(c.get(searchInstancesPath(q, optString(args, "process"), optString(args, "values"))))
			},
		},
		{
			Name: "atlas_instance_variables",
			Description: "Read one process instance's variables as a typed JSON object (name → value). " +
				"An instance with no variables (or an unknown key) returns an empty object.",
			InputSchema: keyArg("The instance key (from atlas_list_instances) to read variables for."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/variables"))
			},
		},
		// The document store (ADR-0543): a file a
		// process received is a document, and a variable holds only its reference
		// {"$document": "doc_…", …}. These read and create documents for an agent, under
		// the same access rule as everyone: a document is its uploader's until it enters
		// an instance, then readable by whoever may read that instance.
		{
			Name: "atlas_document_meta",
			Description: "Read what a document is without its bytes: its reference ({$document, name, contentType, size, sha256}), " +
				"whether it is pending (uploaded, not yet in any instance) or bound, when it was uploaded, which backend holds it, " +
				"and whether its bytes are available. The id is the $document of a reference in a variable.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The document id, doc_… — the $document of a reference.")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/documents/" + url.PathEscape(id) + "/meta"))
			},
		},
		{
			Name: "atlas_read_document",
			Description: "Read a text document's content — a CSV a form uploaded, a JSON or XML file — at most maxBytes of it " +
				"(default 65536, at most 1048576), and say whether it was cut. A binary document (a PDF, an image) is not " +
				"returned: its type and size are, because bytes an agent cannot read only fill its context.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":       stringProp("The document id, doc_… — the $document of a reference."),
					"maxBytes": map[string]any{"type": "integer", "description": "Optional: how much of the text to return (default 65536, at most 1048576)."},
				},
				"required": []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				max := uint64(64 << 10)
				if n, ok, err := optPositiveUint(args, "maxBytes"); err != nil {
					return "", err
				} else if ok {
					max = min(n, 1<<20)
				}
				resp, err := c.doResponse(http.MethodGet, "/api/v1/documents/"+url.PathEscape(id), "", nil)
				if err != nil {
					return "", err
				}
				return documentText(id, resp.header.Get("Content-Type"), resp.body, int(max)), nil
			},
		},
		{
			Name: "atlas_upload_document",
			Description: "Store text as a new document — a CSV to start a process with, a JSON payload — and answer the reference a " +
				"variable holds ({$document, name, contentType, size, sha256}). Pass that reference as a variable's value when " +
				"starting an instance or completing a task; the document is yours until it enters an instance, and is removed if " +
				"nothing uses it within the server's time to live (24 h by default). The type is detected from the content and the " +
				"name's extension.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":        stringProp("The file name, e.g. mitarbeitende.csv; its extension refines the detected type."),
					"content":     stringProp("The document's text."),
					"contentType": stringProp("Optional: the type you claim, e.g. text/csv. Kept beside the detected one, not in its place."),
				},
				"required": []any{"name", "content"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				name, err := argString(args, "name")
				if err != nil {
					return "", err
				}
				content, err := argString(args, "content")
				if err != nil {
					return "", err
				}
				ct := optString(args, "contentType")
				if ct == "" {
					ct = "text/plain; charset=utf-8"
				}
				return asText(c.post("/api/v1/documents?name="+url.QueryEscape(name), ct, []byte(content)))
			},
		},
		{
			Name: "atlas_variable_audit",
			Description: "Read one process instance's variable-override audit trail — the \"who changed it\" " +
				"history of external corrections to live state (ADR-0098): each entry has the actor, target scope, " +
				"variable name, and typed new value. An instance with no overrides (or an unknown key) returns [].",
			InputSchema: keyArg("The instance key (from atlas_list_instances) whose override audit trail to read."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/variable-audit"))
			},
		},
		{
			Name: "atlas_instance_authorizations",
			Description: "Read one process instance's recorded authorization decisions " +
				"(ADR-0475): for each governed Worker action, who initiated the " +
				"instance, for whom and as which external identity the action ran, the Worker and Worker Instance, " +
				"the resource and action digest, the deciding policy and version, the effect and reason code, " +
				"whether it was enforced or shadow, and the trace that explains it. This is how to answer why an " +
				"action was refused. An instance with no governed actions (or an unknown key) returns [].",
			InputSchema: keyArg("The instance key (from atlas_list_instances) whose authorization decisions to read."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/authorizations"))
			},
		},
		{
			Name: "atlas_instance_data_objects",
			Description: "Read one process instance's BPMN data objects — each with its name, current data " +
				"state, typed value, declared class (itemSubjectRef) and collection flag, plus the trail of " +
				"every state it passed through and which element wrote each one. An instance with no data " +
				"objects (or an unknown key) returns [].",
			InputSchema: keyArg("The instance key (from atlas_list_instances) whose data objects to read."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/data-objects"))
			},
		},
		{
			Name: "atlas_instance_jobs",
			Description: "List one process instance's activatable jobs — a token parked on a service (or " +
				"other job-backed) task exposes its job here with the job key, element, and type. Use a job key " +
				"with atlas_complete_job or atlas_fail_job. An instance with no jobs (or an unknown key) returns [].",
			InputSchema: keyArg("The instance key (from atlas_list_instances) whose jobs to list."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/jobs"))
			},
		},
		{
			Name: "atlas_instance_timeline",
			Description: "Read one process instance's step-by-step replay timeline: the activated elements " +
				"in order with the variable values live at each step. Refused with a not-found error if no " +
				"instance has that key.",
			InputSchema: keyArg("The instance key (from atlas_list_instances) to build a timeline for."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/timeline"))
			},
		},
		{
			Name: "atlas_instance_multi_instances",
			Description: "List one process instance's multi-instance body executions (ADR-0517): each concrete " +
				"activation of a multi-instance activity with its mode, state and iteration counters (seeded, active, " +
				"completed, terminated, incidents raised). Bounded and paged: pass the nextCursor back as 'cursor'. " +
				"'parentIteration' lists the bodies nested in that iteration instead of the top level. A 409 " +
				"history_unavailable means this installation's history index is not verified complete — not that no " +
				"iterations ran. Use this instead of atlas_instance_timeline for large loops.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":             integerProp("The instance key (from atlas_list_instances)."),
					"parentIteration": integerProp("Optional iteration element-instance key whose nested bodies to list."),
					"limit":           integerProp("Optional page size, 1-200 (default 100)."),
					"cursor":          stringProp("Optional nextCursor of the previous page, passed back verbatim."),
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				q, err := miQuery(args, "parentIteration", "limit")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/multi-instances" + q))
			},
		},
		{
			Name: "atlas_instance_outline",
			Description: "Page through one process instance's step history without the steps inside multi-instance " +
				"iterations (ADR-0517): each element activation and end in order, a multi-instance body execution as one " +
				"activation and one end (multiInstanceBody: true; its iterations are in atlas_multi_instance_iterations). " +
				"Bounded and paged: pass the nextCursor back as 'cursor'. Use this instead of atlas_instance_timeline for " +
				"instances with large loops.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":    integerProp("The instance key (from atlas_list_instances)."),
					"limit":  integerProp("Optional page size, 1-200 (default 100)."),
					"cursor": stringProp("Optional nextCursor of the previous page, passed back verbatim."),
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				q, err := miQuery(args, "limit")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/outline" + q))
			},
		},
		{
			Name: "atlas_multi_instance_body",
			Description: "Read one multi-instance body execution of an instance (ADR-0517): its iteration counters " +
				"and how many of its incidents are open now.",
			InputSchema: miBodySchema(nil),
			Handler: func(c *Client, args map[string]any) (string, error) {
				path, err := miBodyPath(args)
				if err != nil {
					return "", err
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_multi_instance_iterations",
			Description: "Page through the iterations of one multi-instance body execution in iteration-number order " +
				"(ADR-0517). Filters: 'state' (active, completed, terminated), 'incidents' (true: iterations that had an " +
				"incident), 'iteration' (exact iteration number), 'from' (start at an iteration number), " +
				"'elementInstanceKey' (exact lookup). Pass nextCursor back as 'cursor' with the same filters; a page " +
				"may hold fewer rows than the limit and still carry a cursor.",
			InputSchema: miBodySchema(map[string]any{
				"state":              stringProp("Optional lifecycle state: active, completed or terminated."),
				"incidents":          map[string]any{"type": "boolean", "description": "Optional: true lists only iterations that had at least one incident."},
				"iteration":          integerProp("Optional exact iteration number (loopCounter)."),
				"from":               integerProp("Optional iteration number to start the page at."),
				"elementInstanceKey": integerProp("Optional exact iteration element-instance key; not combinable with filters."),
				"limit":              integerProp("Optional page size, 1-200 (default 100)."),
				"cursor":             stringProp("Optional nextCursor of the previous page, passed back verbatim."),
			}),
			Handler: func(c *Client, args map[string]any) (string, error) {
				path, err := miBodyPath(args)
				if err != nil {
					return "", err
				}
				q, err := miQuery(args, "iteration", "from", "elementInstanceKey", "limit")
				if err != nil {
					return "", err
				}
				extra := url.Values{}
				if v, ok := args["state"]; ok {
					st, isStr := v.(string)
					if !isStr {
						return "", fmt.Errorf("argument %q must be a string", "state")
					}
					extra.Set("state", st)
				}
				if v, ok := args["incidents"]; ok {
					b, isBool := v.(bool)
					if !isBool {
						return "", fmt.Errorf("argument %q must be a boolean", "incidents")
					}
					extra.Set("incidents", strconv.FormatBool(b))
				}
				if len(extra) > 0 {
					if q == "" {
						q = "?" + extra.Encode()
					} else {
						q += "&" + extra.Encode()
					}
				}
				return asText(c.get(path + "/iterations" + q))
			},
		},
		{
			Name: "atlas_multi_instance_iteration",
			Description: "Read one multi-instance iteration (ADR-0517): its iteration number, state and log positions, " +
				"the incidents attributed to it (open, resolved, superseded, or cleared because its element ended) and " +
				"the multi-instance bodies nested in it.",
			InputSchema: miBodySchema(map[string]any{
				"iterationKey": integerProp("The iteration's element-instance key (from atlas_multi_instance_iterations)."),
			}, "iterationKey"),
			Handler: func(c *Client, args map[string]any) (string, error) {
				path, err := miBodyPath(args)
				if err != nil {
					return "", err
				}
				it, err := argUint(args, "iterationKey")
				if err != nil {
					return "", err
				}
				return asText(c.get(path + "/iterations/" + strconv.FormatUint(it, 10)))
			},
		},
		{
			Name: "atlas_multi_instance_iteration_steps",
			Description: "Page through the replay window of one multi-instance iteration (ADR-0517): its own " +
				"activation and end (multiInstanceIteration: true) and every element that ran inside it in order, a " +
				"nested multi-instance body as one step (multiInstanceBody: true; its iterations have their own steps). " +
				"Bounded and paged: pass the nextCursor back as 'cursor'. A 409 history_unavailable means this " +
				"installation's iteration steps are not verified complete — not that nothing ran.",
			InputSchema: miBodySchema(map[string]any{
				"iterationKey": integerProp("The iteration's element-instance key (from atlas_multi_instance_iterations)."),
				"limit":        integerProp("Optional page size, 1-200 (default 100)."),
				"cursor":       stringProp("Optional nextCursor of the previous page, passed back verbatim."),
			}, "iterationKey"),
			Handler: func(c *Client, args map[string]any) (string, error) {
				path, err := miBodyPath(args)
				if err != nil {
					return "", err
				}
				it, err := argUint(args, "iterationKey")
				if err != nil {
					return "", err
				}
				q, err := miQuery(args, "limit")
				if err != nil {
					return "", err
				}
				return asText(c.get(path + "/iterations/" + strconv.FormatUint(it, 10) + "/steps" + q))
			},
		},
		{
			Name: "atlas_multi_instance_iteration_variables",
			Description: "Read one multi-instance iteration's variables as they stood at a log position (ADR-0517) — " +
				"pass a step's position from atlas_multi_instance_iteration_steps as 'at': the iteration's own scope and " +
				"every scope running inside it then, each folded to the latest value per name at or before that position. " +
				"The body's and the instance's scopes are not included. 'truncated' and 'valueTruncated' say when not all " +
				"was read.",
			InputSchema: miBodySchema(map[string]any{
				"iterationKey": integerProp("The iteration's element-instance key (from atlas_multi_instance_iterations)."),
				"at":           integerProp("The log position of the step (from atlas_multi_instance_iteration_steps)."),
			}, "iterationKey", "at"),
			Handler: func(c *Client, args map[string]any) (string, error) {
				path, err := miBodyPath(args)
				if err != nil {
					return "", err
				}
				it, err := argUint(args, "iterationKey")
				if err != nil {
					return "", err
				}
				at, err := argUint(args, "at")
				if err != nil {
					return "", err
				}
				return asText(c.get(path + "/iterations/" + strconv.FormatUint(it, 10) + "/variables?at=" + strconv.FormatUint(at, 10)))
			},
		},
		{
			Name: "atlas_instance_decisions",
			Description: "Read the DMN decision evaluations one process instance made — each with the decision id, " +
				"the business rule task that called it, and the inputs, outputs, and evaluation trace. An instance " +
				"that evaluated no decisions (or an unknown key) returns [].",
			InputSchema: keyArg("The instance key (from atlas_list_instances) whose decision evaluations to read."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/decisions"))
			},
		},
		{
			Name: "atlas_instance_agent_runs",
			Description: "Read what one process instance's agents did, in the order it happened: every call to a " +
				"language model — an ai task's one call, or a round of an agent-driven ad-hoc subprocess — with the " +
				"element, the round, the model that answered, why it stopped, the tokens it read and wrote " +
				"(inputTokens counts everything read, cached or not), the element's running totals, the tools the " +
				"round called, and limit (\"rounds\" or \"tokens\") when the call reached its maxIterations or " +
				"tokenBudget and the container parked on an incident. Facts of kind \"toolResult\" are what each " +
				"tool an agent called returned, with the callId it answers. The token counts and the texts are the " +
				"worker's account; the element, the round, the totals and the bound are the engine's. text is " +
				"\"clear\", \"erased\" (the data subject's key was destroyed) or \"withheld\". An instance that asked " +
				"no model (or an unknown key) returns [].",
			InputSchema: keyArg("The instance key (from atlas_list_instances) whose model calls to read."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/instances/" + strconv.FormatUint(key, 10) + "/agent-runs"))
			},
		},
		{
			Name: "atlas_cancel_instance",
			Description: "Cancel (terminate) one running process instance by its instance key. All " +
				"its tokens are discarded and the instance moves to the 'terminated' state. " +
				"Use the large instance key from atlas_list_instances, not a definition key. " +
				"Returns the instance key, its new state, and live engine stats.",
			InputSchema: keyArg("The instance key (from atlas_list_instances) to cancel."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				return asText(c.del("/api/v1/instances/" + strconv.FormatUint(key, 10)))
			},
		},
		{
			Name: "atlas_cancel_instances",
			Description: "Bulk-cancel (terminate) a definition's running instances by its DEFINITION key — " +
				"the drain for a runaway flood where cancelling instances one at a time is infeasible. " +
				"Cancels up to a bounded batch per call (optional 'limit', default 5000, max 50000) and " +
				"returns {definitionKey, canceled, remaining, stats}. When 'remaining' is true the cap was " +
				"hit; call again with the same key until 'canceled' is 0. Pass the small DEFINITION key " +
				"from atlas_list_processes, not an instance key.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{
						"type":        "integer",
						"description": "The process DEFINITION key (from atlas_list_processes) whose running instances to cancel.",
					},
					"limit": map[string]any{
						"type":        "integer",
						"description": "Maximum instances to cancel in this call (default 5000, capped at 50000).",
					},
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				path := "/api/v1/processes/" + strconv.FormatUint(key, 10) + "/cancel-instances"
				if _, ok := args["limit"]; ok {
					limit, err := argUint(args, "limit")
					if err != nil {
						return "", err
					}
					path += "?limit=" + strconv.FormatUint(limit, 10)
				}
				return asText(c.post(path, "application/json", []byte("{}")))
			},
		},
		{
			Name: "atlas_terminate_instances",
			Description: "Terminate a selected set of running instances in one call. Two mutually exclusive " +
				"modes: pass 'keys' — an explicit array of instance keys (from atlas_list_instances) — to " +
				"terminate exactly those; or pass 'processDefKey' (from atlas_list_processes) to terminate that " +
				"definition's active instances, optionally narrowed by 'q' (a variable query like \"name=value\" " +
				"or free text) and bounded per call by 'limit'. Returns {terminated, notFound, remaining, stats}: " +
				"in keys mode 'notFound' counts keys with no active instance; in filter mode 'remaining' true " +
				"means the cap was hit — call again with the same arguments until it is false.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"keys": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "integer"},
						"description": "Explicit instance keys to terminate. Mutually exclusive with processDefKey.",
					},
					"processDefKey": map[string]any{"type": "integer", "description": "Terminate this definition's active instances (from atlas_list_processes). Mutually exclusive with keys."},
					"q":             stringProp("Optional variable query to narrow filter mode (\"name=value\" or free text). Only with processDefKey."),
					"limit":         map[string]any{"type": "integer", "minimum": 1, "description": "Filter-mode per-call cap (capped by the API). Repeat while remaining is true."},
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				body, err := terminateInstancesBody(args)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/instances/terminate", "application/json", body))
			},
		},
		{
			Name: "atlas_finished_instances_deletion",
			Description: "Read what deleting a process version's finished instances FOR GOOD would " +
				"consider, without deleting anything: how many finished before the cut-off 'before' " +
				"(RFC 3339 or unix nanoseconds, default now — the answer repeats the moment it used), " +
				"how many are still running and stay, the gate a purge waits on ('exporter': only what " +
				"OpenSearch already holds; 'durable': no exporter runs), the version's atlas:historyTtl " +
				"and the server-wide retention age, whether this server allows the purge ('enabled') and " +
				"what 'confirm' must repeat. Pass the small DEFINITION key from atlas_list_processes. " +
				"Administrators only. Call it before atlas_delete_finished_instances and tell the person " +
				"the count. For a process that runs again and again, atlas:historyTtl on the model deletes " +
				"its finished instances without anybody asking.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":    map[string]any{"type": "integer", "description": "The process DEFINITION key (from atlas_list_processes)."},
					"before": stringProp("Optional cut-off: instances that finished strictly before it. RFC 3339 or unix nanoseconds; default now."),
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				q := url.Values{}
				if before := optString(args, "before"); before != "" {
					q.Set("before", before)
				}
				return asText(c.get(historyPurgePath(key, q)))
			},
		},
		{
			Name: "atlas_delete_finished_instances",
			Description: "Delete one batch of a process version's finished instances FOR GOOD — those " +
				"that finished before 'before' (default now), newest first, at most 'limit' (default " +
				"1000, max 5000). There is no undo. Running instances are never touched, and an instance " +
				"whose events the OpenSearch exporter does not have yet is passed over and counted in " +
				"'held'. Returns {purged, held, remaining, nextCursor}: while 'remaining' is true, call " +
				"again with the same arguments and 'after' set to 'nextCursor'. Meant for development and " +
				"test installations, for clearing the runs of a test; refused with 403 on a server started " +
				"with --instance-purge=false. Administrators only. 'confirm' must repeat the process id. " +
				"Only call this when the person asked for these instances to be deleted and has seen the " +
				"count from atlas_finished_instances_deletion. It does not free disk by itself: the log " +
				"keeps every event until WAL compaction removes it.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":     map[string]any{"type": "integer", "description": "The process DEFINITION key (from atlas_list_processes)."},
					"confirm": stringProp("The process id of that definition. Anything else deletes nothing."),
					"before":  stringProp("Optional cut-off: instances that finished strictly before it. RFC 3339 or unix nanoseconds; default now. Repeat the preview's 'before' so both mean the same instances."),
					"limit":   map[string]any{"type": "integer", "minimum": 1, "description": "Most instances to delete in this call (default 1000, capped at 5000)."},
					"after":   stringProp("The 'nextCursor' of the previous call, to continue where it stopped."),
				},
				"required": []any{"key", "confirm"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				confirm, err := argString(args, "confirm")
				if err != nil {
					return "", err
				}
				q := url.Values{"confirm": {confirm}}
				for _, name := range []string{"before", "after"} {
					if v := optString(args, name); v != "" {
						q.Set(name, v)
					}
				}
				if limit, ok, err := optPositiveUint(args, "limit"); err != nil {
					return "", err
				} else if ok {
					q.Set("limit", strconv.FormatUint(limit, 10))
				}
				return asText(c.post(historyPurgePath(key, q), "application/json", []byte("{}")))
			},
		},
		{
			Name: "atlas_delete_process",
			Description: "Delete a deployed process definition by its key, removing it from the engine " +
				"and from disk. Refused with a conflict error if the definition still has running " +
				"instances, if an order line could still start it, or if the current catalogue release " +
				"binds it — the error says which. force=true overrides all three: it cancels the running " +
				"instances (that needs the operator or admin role) and removes the definition even though " +
				"an order or a catalogue product still needs it, irreversibly. Use it only when the person " +
				"you work for has decided the process is to go. A protected system process is never " +
				"deleted. Returns a confirmation.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key": map[string]any{"type": "integer", "description": "The process definition key (from atlas_list_processes) to delete."},
					"force": map[string]any{"type": "boolean",
						"description": "Cancel its running instances and override the order and catalogue guards. Irreversible."},
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				path := "/api/v1/processes/" + strconv.FormatUint(key, 10)
				if args["force"] == true {
					path += "?force=true"
				}
				body, err := c.del(path)
				if err != nil {
					return "", err
				}
				// The endpoint answers 204 No Content on success; give the model an
				// explicit confirmation rather than an empty string.
				if len(body) == 0 {
					return `{"deleted":true,"key":` + strconv.FormatUint(key, 10) + `}`, nil
				}
				return string(body), nil
			},
		},
		{
			Name: "atlas_delete_decision_deployment",
			Description: "Delete a deployed DMN decision by its deployment key, removing it from the " +
				"engine and from disk. Refused with a conflict error while a deployed process is " +
				"pinned to it — pins outlive the instances that used them, so having no running " +
				"instances is not enough — and while it is the current version of a decision that " +
				"has older versions still deployed, which means removing a version history oldest " +
				"first. The refusal says which of the two it is. Returns a confirmation.",
			InputSchema: keyArg("The decision deployment key (from atlas_decision_deployments) to delete."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				body, err := c.del("/api/v1/decision-deployments/" + strconv.FormatUint(key, 10))
				if err != nil {
					return "", err
				}
				// 204 No Content on success, like the process delete above: give the model
				// an explicit confirmation rather than an empty string.
				if len(body) == 0 {
					return `{"deleted":true,"key":` + strconv.FormatUint(key, 10) + `}`, nil
				}
				return string(body), nil
			},
		},
		{
			Name: "atlas_mail_outbox",
			Description: "List what a mail worker on the \"preview\" provider delivered in-server instead of " +
				"sending (ADR-0150) — how a scenario checks what a mail task actually produced, with no mail " +
				"server, no credential, and no real recipient involved. Newest first; each message carries its " +
				"worker, addressing, subject, bodies, and the framed RFC 5322 source that would have gone " +
				"out on the wire. Optional 'limit' returns only the newest n. Returns {messages, truncated}.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Maximum messages to return, newest first (default: everything the outbox holds).",
					},
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				path := "/api/v1/mail/outbox"
				if limit, present, err := optPositiveUint(args, "limit"); err != nil {
					return "", err
				} else if present {
					path += "?limit=" + strconv.FormatUint(limit, 10)
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_clear_mail_outbox",
			Description: "Empty the preview mail outbox so the next run's messages are the only ones in it — " +
				"the reset between two scenario runs. Nothing in the outbox was ever delivered to a recipient, " +
				"so this discards no record of a real send.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				body, err := c.del("/api/v1/mail/outbox")
				if err != nil {
					return "", err
				}
				// 204 No Content on success: answer with a confirmation rather than "".
				if len(body) == 0 {
					return `{"cleared":true}`, nil
				}
				return string(body), nil
			},
		},
		{
			Name:        "atlas_stats",
			Description: "Get live engine counts: active process instances and active element instances (tokens).",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/stats"))
			},
		},
		{
			Name: "atlas_storage",
			Description: "Read the disk under the server's data directory: each file system it writes to with " +
				"its size and free space, the reserve below which the server refuses new writes (HTTP 507) " +
				"until space is back, the resulting state (ok, warn, frozen, halted, unknown), what the WAL " +
				"and the state store hold, and a forecast of when the reserve is reached. Ask it when a write " +
				"is refused with 507 or 503: frozen means free space and retry; halted means a write to disk " +
				"failed and the server needs a restart. Administrators only.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/storage"))
			},
		},
		{
			Name: "atlas_runtime_health",
			Description: "Measure whether, and where, the server is slow, over a window of 'seconds' (default 5, " +
				"at most 20; 0 answers at once with figures since the start). Read it first when the server is " +
				"reported slow, before taking a profile. It returns the run loop's turns per second and how long " +
				"callers waited for the single writer (wait) and how long each turn held it (held); the writer's " +
				"batches, commands and events per second, its queue and its fsync and commit latencies; the " +
				"scheduler latency and the goroutines (runnable, running, waiting); the garbage collector's cycles, " +
				"pauses and share of the CPU, the allocation rate and the heap. Latencies are count, mean, p50, p90, " +
				"p99 and max in milliseconds; percentiles are bucket bounds. The answer's note gives rules of thumb " +
				"for reading it and which profile to take next (atlas_runtime_profile). Administrators only.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"seconds": map[string]any{
						"type":        "integer",
						"description": "Optional window in seconds, 0 to 20 (default 5).",
					},
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				path := "/api/v1/debug/runtime"
				if _, ok := args["seconds"]; ok {
					n, err := argUint(args, "seconds")
					if err != nil {
						return "", err
					}
					path += "?seconds=" + strconv.FormatUint(n, 10)
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_runtime_profile",
			Description: "Take a runtime profile of the server and get it summarized: 'profile' records CPU time " +
				"over 'seconds' (default 10, at most 20) and lists the functions by their own time (flat) and with " +
				"what they called (cum), in milliseconds and percent, with the cores used; 'heap' lists the live " +
				"memory and 'allocs' the memory allocated since the start the same way, in bytes ('gc' true " +
				"collects first); 'goroutine' counts the goroutines and lists the largest groups sharing a stack, " +
				"leaf frame first. 'top' bounds each list (default 20, at most 50). Function names are Go " +
				"package paths, so a hot spot maps to the source; no argument values are included. One CPU " +
				"profile runs at a time (an error while another does). Take it after atlas_runtime_health has " +
				"said where to look. Administrators only.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind": map[string]any{
						"type":        "string",
						"enum":        []any{"profile", "heap", "allocs", "goroutine"},
						"description": "Which profile: profile (CPU), heap, allocs or goroutine.",
					},
					"seconds": map[string]any{
						"type":        "integer",
						"description": "Optional CPU window in seconds, 1 to 20 (default 10). Only for kind profile.",
					},
					"top": map[string]any{
						"type":        "integer",
						"description": "Optional length of each list, 1 to 50 (default 20).",
					},
					"gc": map[string]any{
						"type":        "boolean",
						"description": "Optional: collect garbage first, so heap shows what is live now. Only for heap and allocs.",
					},
				},
				"required": []any{"kind"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				kind, err := argString(args, "kind")
				if err != nil {
					return "", err
				}
				q := url.Values{}
				for _, name := range []string{"seconds", "top"} {
					n, ok, err := optPositiveUint(args, name)
					if err != nil {
						return "", err
					}
					if ok {
						q.Set(name, strconv.FormatUint(n, 10))
					}
				}
				if gc, _ := args["gc"].(bool); gc {
					q.Set("gc", "1")
				}
				path := "/api/v1/debug/pprof/" + url.PathEscape(kind) + "/summary"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_environment_values",
			Description: "Report the environment values this installation holds — named states of the " +
				"world outside, such as a stock level or a temperature, that external systems report — and " +
				"every conditional start event of the newest version of each process: its condition over " +
				"environment.NAME, the values it reads, whether it is met, the instance it last started and " +
				"why its evaluation last failed. A conditional start starts its process once each time its " +
				"condition becomes true (ADR-0582).",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get("/api/v1/environment/values"))
			},
		},
		{
			Name: "atlas_set_environment_value",
			Description: "Set an environment value by 'name' (letters, digits, underscores; starting with a " +
				"letter) to 'value' (a number, string, boolean, object or list). The conditional starts are " +
				"evaluated at once: each whose condition has become true starts its process, and 'started' " +
				"lists those instances. A value equal to the one held changes nothing (changed=false). A " +
				"condition that stays true starts nothing more; it must become false first.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":  stringProp("The value's name, read by a condition as environment.NAME, e.g. \"bestand\"."),
					"value": map[string]any{"description": "The value: a number, string, boolean, object or list. Not null — use atlas_remove_environment_value."},
				},
				"required": []any{"name", "value"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				name, err := argString(args, "name")
				if err != nil {
					return "", err
				}
				v, ok := args["value"]
				if !ok || v == nil {
					return "", fmt.Errorf("value is required; to remove a value use atlas_remove_environment_value")
				}
				body, err := json.Marshal(map[string]any{"value": v})
				if err != nil {
					return "", err
				}
				return asText(c.put("/api/v1/environment/values/"+url.PathEscape(name), "application/json", body))
			},
		},
		{
			Name: "atlas_remove_environment_value",
			Description: "Remove an environment value by 'name'. A condition that read it reads null and is " +
				"no longer met. Removing a value not held answers changed=false.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"name": stringProp("The value's name.")},
				"required":   []any{"name"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				name, err := argString(args, "name")
				if err != nil {
					return "", err
				}
				return asText(c.del("/api/v1/environment/values/" + url.PathEscape(name)))
			},
		},
		{
			Name: "atlas_publish_message",
			Description: "Publish a message for correlation: any instance waiting at a message catch event " +
				"whose correlation key matches is delivered the message and advances. Provide the message " +
				"'name' and, when the catch event correlates on a key, the 'correlationKey' value to match. " +
				"A message that matches no waiting instance is a legal no-op — unless it carries 'timeToLiveMs': " +
				"then it is kept that long, and the first instance that starts waiting for its name and key in that " +
				"time receives it (ADR-0370). A 'messageId' with a time to live makes a retry of the same message a " +
				"no-op while it lives. A message with a time to live may not carry a variable any deployed process " +
				"declares personal (422). Optional 'variables' are merged into a correlated instance's scope. " +
				"Returns {name, correlationKey, timeToLiveMs, messageId, stats}. A message a catalogue " +
				"product's action starts or waits at is refused (409): the order sends it, never a publish by name.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":           stringProp("The message name (matches the BPMN message's name)."),
					"correlationKey": stringProp("The correlation key value to match against waiting instances. Omit for an unkeyed message."),
					"variables":      objectProp("Optional variables merged into a correlated instance's scope, e.g. {\"approved\": true}. Omit for none."),
					"timeToLiveMs":   integerProp("How long, in milliseconds, to keep the message for an instance that starts waiting later. Omit to lose it when nothing waits now. The server caps it (default 7 days)."),
					"messageId":      stringProp("Your id for this message; with timeToLiveMs, a retry with the same id is a no-op while the message lives."),
				},
				"required": []any{"name"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				name, err := argString(args, "name")
				if err != nil {
					return "", err
				}
				body, err := messageBody(name, args)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/messages", "application/json", body))
			},
		},
		{
			Name: "atlas_buffered_messages",
			Description: "List the messages waiting in the buffer: published with a time to live while nothing " +
				"waited for them, kept for the instance that starts waiting later (ADR-0370). Each carries its " +
				"key, name, correlationKey, messageId, bufferedAt and expiresAt (Unix nanoseconds), expired " +
				"(past its time, waiting only for the sweep — nothing receives it now) and its variables. " +
				"Optional 'name' narrows to one message name and, with it, 'correlationKey' to one key; 'limit' " +
				"bounds the page (default 100, at most 1000) and 'after' continues from the nextCursor a previous " +
				"call returned. Returns {messages, total, nextCursor}; total counts the whole buffer.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":           stringProp("Only messages with this name."),
					"correlationKey": stringProp("Only messages with this correlation key; needs 'name'."),
					"limit":          map[string]any{"type": "integer", "minimum": 1, "description": "Maximum messages to return (default 100, at most 1000)."},
					"after":          stringProp("The nextCursor a previous call returned, to continue the listing."),
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				query, err := batchQuery(args)
				if err != nil {
					return "", err
				}
				q, _ := url.ParseQuery(strings.TrimPrefix(query, "?"))
				if name := optString(args, "name"); name != "" {
					q.Set("name", name)
				}
				if key := optString(args, "correlationKey"); key != "" {
					q.Set("correlationKey", key)
				}
				path := "/api/v1/messages/buffered"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_trigger_start",
			Description: "Start the newest deployed version of a process at ONE of its message start " +
				"events — a directed trigger (ADR-0425). Unlike atlas_publish_message, which broadcasts by " +
				"name and answers the same whether or not anything started, this answers with the " +
				"instance it started (201), with the instance an earlier call with the same 'triggerId' " +
				"started (200, replayed), or with why it started nothing: 404 unknown process or start " +
				"event, 409 for a start event a catalogue product binds (those start through the order), " +
				"a singleton already running, or a deactivated process. 'triggerId' is REQUIRED — reuse it " +
				"when retrying the same thing. Returns {instanceKey, replayed}.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"processId": stringProp("The BPMN process id."),
					"message":   stringProp("The message name of the start event to enter."),
					"triggerId": stringProp("Your id for this trigger; a retry with the same id starts nothing new."),
					"variables": objectProp("Optional start variables, e.g. {\"employeeId\": \"E-1\"}."),
				},
				"required": []any{"processId", "message", "triggerId"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				processID, err := argString(args, "processId")
				if err != nil {
					return "", err
				}
				message, err := argString(args, "message")
				if err != nil {
					return "", err
				}
				triggerID, err := argString(args, "triggerId")
				if err != nil {
					return "", err
				}
				payload := map[string]any{"triggerId": triggerID}
				if v, ok := args["variables"]; ok && v != nil {
					if _, isObj := v.(map[string]any); !isObj {
						return "", errors.New("variables must be an object")
					}
					payload["variables"] = v
				}
				body, err := json.Marshal(payload)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/processes/"+url.PathEscape(processID)+"/triggers/"+
					url.PathEscape(message), "application/json", body))
			},
		},
		{
			Name: "atlas_complete_job",
			Description: "Complete a job by hand by its job key — the operator counterpart to an external " +
				"worker completing it, driving an instance parked on a service (or other job-backed) task " +
				"forward. Optional 'variables' are written into the instance scope as the job's outputs. " +
				"A 'reason' is REQUIRED: forcing a step the engine would not have taken on its own is an " +
				"operator intervention, recorded with who did it and why in append-only audit history that " +
				"the instance timeline and replay surface (ADR-0159). " +
				"Refused with a not-found error if no job has that key. Returns {jobKey}.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":       map[string]any{"type": "integer", "description": "The job key to complete."},
					"reason":    map[string]any{"type": "string", "description": "Why this job is being completed by hand — recorded in the instance's audit trail. Required."},
					"variables": objectProp("Optional job output variables, e.g. {\"paid\": true}. Omit for none."),
				},
				"required": []any{"key", "reason"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				reason, err := argString(args, "reason")
				if err != nil {
					return "", err
				}
				body, err := optVariablesBodyWith(args, map[string]any{"reason": reason})
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/jobs/"+strconv.FormatUint(key, 10)+"/complete", "application/json", body))
			},
		},
		{
			Name: "atlas_fail_job",
			Description: "Fail a job by its job key — the operator counterpart to atlas_complete_job. " +
				"'retries' is how many attempts the job has left after this failure: a positive value " +
				"re-activates the job for another try; 0 (the default) exhausts it and raises an incident " +
				"that blocks the instance until resolved. An optional 'message' records why it failed. " +
				"Refused with a not-found error if no job has that key. Returns {jobKey}.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":     map[string]any{"type": "integer", "description": "The job key to fail."},
					"retries": map[string]any{"type": "integer", "minimum": 0, "description": "Attempts left after this failure. 0 (default) raises an incident; a positive value re-activates the job."},
					"message": stringProp("Optional failure message recorded on the incident/job."),
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				body, err := failJobBody(args)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/jobs/"+strconv.FormatUint(key, 10)+"/fail", "application/json", body))
			},
		},
		{
			Name: "atlas_throw_job_error",
			Description: "Throw a BPMN error from a job by hand, by its job key — the operator counterpart to a " +
				"worker ending its job with an error code instead of a result (ADR-0089). A matching error " +
				"boundary or error event subprocess catches the code and the instance takes the error path; " +
				"with none in reach the job is kept under an incident naming the code (and 'errorMessage', " +
				"when given), and resolving that incident retries the job. A 'reason' is REQUIRED: forcing " +
				"the error flow is an operator intervention, recorded with who did it, why and which code in " +
				"append-only audit history (ADR-0159). Refused with a not-found error if no job has that key. " +
				"Returns {jobKey}.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":          map[string]any{"type": "integer", "description": "The job key to throw the error from."},
					"errorCode":    stringProp("The BPMN error code — what an error boundary or error event subprocess matches on."),
					"errorMessage": stringProp("Optional message; the incident carries it after the code when nothing catches the error."),
					"reason":       map[string]any{"type": "string", "description": "Why this error is being thrown by hand — recorded in the instance's audit trail. Required."},
				},
				"required": []any{"key", "errorCode", "reason"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				code, err := argString(args, "errorCode")
				if err != nil {
					return "", err
				}
				reason, err := argString(args, "reason")
				if err != nil {
					return "", err
				}
				payload := map[string]any{"errorCode": code, "reason": reason}
				if msg := optString(args, "errorMessage"); msg != "" {
					payload["errorMessage"] = msg
				}
				body, _ := json.Marshal(payload)
				return asText(c.post("/api/v1/jobs/"+strconv.FormatUint(key, 10)+"/error", "application/json", body))
			},
		},
		{
			Name: "atlas_workers",
			Description: "The Workers view — who is doing the engine's out-of-process work, and what is waiting. " +
				"Returns {types, workers, breakers}. Each 'types' row is a job type with its 'parked' queue depth, " +
				"'inFlight' count (leased to a worker right now), 'incidents', and 'servedInProcess' — true when " +
				"atlas works that type itself, in which case no external worker can lease it. Each 'workers' row " +
				"is a worker seen since this server started: the 'types' it pulls, how many it holds 'inFlight', " +
				"and its 'pulled' / 'completed' / 'failed' counts with 'lastSeen'. " +
				"CHECK 'breakers' FIRST when a queue is not moving: each row is a target whose jobs atlas is " +
				"deliberately holding back because it kept failing (ADR-0340), with 'connector' (the Worker the " +
				"model names) or, for a REST task, 'endpoint' (the scheme and host it calls), 'jobType', 'state' (\"open\" or \"probing\"), 'trippedAt', 'reason' (what it last " +
				"failed with), 'probeAt' (when the next single job goes through to test it) and 'refused'. That " +
				"work is WAITING, NOT FAILED — no retry spent, no incident raised — and it resumes by itself as " +
				"soon as the target answers, so there is nothing to resolve and no incident will appear for it. " +
				"A type with a growing 'parked' count, zero 'inFlight' and no worker pulling it means work nobody " +
				"is serving ONLY when no breaker row covers it; otherwise the engine has stopped serving it on " +
				"purpose and the fix is the target, not the worker. Use atlas_close_breaker after fixing one " +
				"rather than waiting out its cooldown. Worker counters cover this server run only and are not " +
				"restored on restart.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get("/api/v1/workers"))
			},
		},
		{
			Name: "atlas_close_breaker",
			Description: "Stop holding one target's jobs back, now, without waiting for the engine's next " +
				"attempt (ADR-0340). Use it after fixing what a breaker row in atlas_workers reported — a " +
				"worker configuration, a credential, the endpoint itself. 'jobType' is required and is the row's " +
				"job type; 'connector' is its Worker name, omitted for a job type that names no Worker; 'endpoint' " +
				"is the row's endpoint, which a REST task's breaker is keyed by instead (scheme and host it calls). " +
				"Returns {jobType, connector, endpoint, closed}; closed=false means nothing was being held, which is not " +
				"an error — a target that recovered on its own a moment earlier looks exactly like that. " +
				"Closing a target that is in fact still down is safe and cheap: the next three failures simply " +
				"hold it again, and they spend one retry each rather than parking tokens. There is deliberately " +
				"no way to OPEN a breaker: judging a target down is a conclusion the engine draws from what " +
				"workers report, not something to assert.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"jobType":   map[string]any{"type": "string", "description": "The held row's job type, e.g. io.atlas.mail.send"},
					"connector": map[string]any{"type": "string", "description": "The Worker name the model states; omit when the row has none"},
					"endpoint":  map[string]any{"type": "string", "description": "The row's endpoint, for a REST task's breaker (e.g. https://api.example.com); omit when the row has none"},
				},
				"required": []any{"jobType"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				jobType, err := argString(args, "jobType")
				if err != nil {
					return "", err
				}
				body, err := json.Marshal(map[string]any{
					"jobType": jobType, "connector": optString(args, "connector"),
					"endpoint": optString(args, "endpoint"),
				})
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/workers/breakers/close", "application/json", body))
			},
		},
		{
			Name: "atlas_feed_subscriptions",
			Description: "The event feed's push subscriptions — which systems beyond atlas (a CMDB, a billing " +
				"system) are sent the feed of action outcomes, granted and revoked rights and incidents, and whether that " +
				"delivery is moving. Admin-only. Each row names its cloudevents Worker ('workerId', " +
				"'workerName'), the catalogues it is narrowed to ('reach'; empty is the whole feed), its " +
				"'cursor' (the feed position delivered through), 'enabled' and 'disabledReason' (set when the " +
				"feed's retention dropped rows it had not delivered — it stays off until an administrator " +
				"re-enables it), and 'deliveredAt'. A row with a 'hold' is FAILING: its endpoint refused or did " +
				"not answer, and delivery waits on a backoff ladder with the cursor where it was — nothing is " +
				"skipped — showing 'failures', 'failingSince', 'retryAt' and 'lastError'. Fix the endpoint or " +
				"its credential; delivery resumes by itself. Read-only: creating, changing and ending " +
				"subscriptions is administrator configuration and has no tool.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get("/api/v1/feed-subscriptions"))
			},
		},
		{
			Name: "atlas_event_catalog",
			Description: "The catalogue of the events atlas emits (ADR-0435) — the answer to \"what can I listen to?\". " +
				"Each entry has its 'type' (the name used verbatim as the signal, the message or the CloudEvents " +
				"type, atlas.<subject>.<fact>; an entry with 'shaped' describes a shape, such as a product " +
				"action's outcome named by its product), 'kind' (domain: a system process's fact; platform: the " +
				"engine's or the server's), 'meaning' in English and German, 'moment' (the system process and " +
				"element, or the record it is derived from), 'channels' (signal, message, feed, log), 'payload' " +
				"(each field with its type, whether it is always there, and whether it is personal data), " +
				"'neverSecret' (the test holding it free of secrets), 'since', 'stability' and 'access' per " +
				"channel. 'listenable' marks what a model may listen to with a signal start or catch.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get("/api/v1/event-catalog"))
			},
		},
		{
			Name: "atlas_event_listeners",
			Description: "Who listens to atlas's events in this installation (ADR-0435 §7), admin-only: every " +
				"deployed definition with a signal start, catch, boundary or event subprocess, or a message " +
				"receiver, on an atlas.* name — 'type', 'channel', 'processId', 'version', 'definitionKey', " +
				"'projectId', 'element', 'role', and 'personal' (the personal-data fields it receives) — with " +
				"'catalogued' false for a name atlas never emits and 'system' for atlas's own processes; and " +
				"every feed subscription ('feed'), which receives every type in 'feedTypes' narrowed by its " +
				"reach. 'feedDelivered' is false where the service catalogue is switched off.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get("/api/v1/event-catalog/listeners"))
			},
		},
		{
			Name: "atlas_signals",
			Description: "The signals this installation's own models throw and receive (ADR-0447) — not the " +
				"events atlas emits, which are atlas_event_catalog. Grouped by name ('signals'), each with its " +
				"'points' (processId, processName, version, 'newest', definitionKey, projectId, 'system', " +
				"'inactive', elementId, 'role' — throw, start, catch, boundary or event-subprocess — and, for a " +
				"boundary or an event subprocess, 'interrupting') and its 'findings', each a 'rule' and a " +
				"'message': signal.unreceived (thrown, and no newest, active definition receives it: every " +
				"throw is lost), signal.unthrown (received, and no deployed definition throws it), " +
				"signal.crosses-projects (thrown in one project and received in another: every variable of " +
				"the throwing instance goes with it) and signal.reserved-name (a model outside atlas's system " +
				"processes throws an atlas.* name). An atlas.* name is listed only for such a throw; who " +
				"receives one is atlas_event_listeners. Every deployed version is listed; findings read the " +
				"newest version of each process and know nothing of running instances.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get("/api/v1/signals"))
			},
		},
		{
			Name: "atlas_message_names",
			Description: "The messages of this installation (ADR-0446), grouped by name ('messages'): each name's " +
				"'sources' — the deployed processes that wait for it ('process') or send it ('process-throw', " +
				"a message throw or end event or a send task), with version, 'newest', projectId, 'system', " +
				"'role' and 'interrupting'; the inbound watches of Workers that publish it ('inbound-watch', " +
				"with 'lastError' and 'failingSince' while the watch cannot read its source); " +
				"and the product actions that send it ('product-action', for the catalogues you maintain) — " +
				"and its 'findings': message.unreceived (a process throw, an enabled watch or an active " +
				"product action sends a name no newest, active definition waits for, so what it sends is " +
				"lost), message.crosses-projects (sent in one project and waited for in another) and " +
				"message.reserved-name (a model outside atlas's system processes sends an atlas.* name). It " +
				"never says that nothing sends a name: atlas_publish_message may send any. Findings read the " +
				"newest version of each process.",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.get("/api/v1/message-names"))
			},
		},
		{
			Name: "atlas_event_log",
			Description: "The event log (ADR-0472): what was actually sent and where it arrived, newest " +
				"first — the runtime counterpart of atlas_signals and atlas_message_names. Each row has a 'kind': " +
				"'signal.thrown' or 'message.sent' (a send: its 'source' — process, publish, inbound or directed — " +
				"its 'sender' for a process, and 'reached' and 'started', both 0 for a send nobody received), " +
				"'signal.received', 'signal.started', 'message.received', 'message.started' (a delivery: the " +
				"'receiver' instance, definition and element, and the sending instance), or 'message.kept', " +
				"'message.taken', 'message.expired' (the buffer). Rows sharing a 'cause' belong to one send. No " +
				"payload is ever logged. Optional 'channel' (signal or message), 'name' and 'instance' (a process " +
				"instance key, sending or receiving) narrow the page; 'limit' is 1–500 (default 100); 'before' " +
				"continues to older rows from a page's 'next', 'after' to newer ones from its 'latest'. Rows are " +
				"read as their instances are: an operator or administrator reads every row, a project member the " +
				"rows of their projects' definitions.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel":  stringProp("signal or message: only rows of that channel."),
					"name":     stringProp("Only rows of this signal or message name, exactly."),
					"instance": stringProp("A process instance key: only rows it sent or received."),
					"limit":    map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "description": "Maximum rows to return (default 100, at most 500)."},
					"before":   stringProp("The 'next' of a previous page, to read older rows."),
					"after":    stringProp("The 'latest' of a previous page, to read newer rows."),
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				q := url.Values{}
				for _, name := range []string{"channel", "name", "instance", "before", "after"} {
					if v := optString(args, name); v != "" {
						q.Set(name, v)
					}
				}
				if v, ok := args["limit"]; ok {
					switch n := v.(type) {
					case float64:
						q.Set("limit", strconv.Itoa(int(n)))
					case string:
						q.Set("limit", n)
					}
				}
				path := "/api/v1/event-log"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_process_interactions",
			Description: "The interaction graph around one process (ADR-0559): which participants exchange which " +
				"message names with it. Each exchange ('from', 'to', 'message') says whether the newest, active " +
				"definitions make it 'possible' and what the event log 'observed' in the window: 'received' (arrivals, " +
				"deliveries and instances started), 'started' and 'lastAt'. 'participants' are processes (white boxes, " +
				"with the pool name they were deployed under) and black boxes: inbound watches and product actions " +
				"that may send what it waits for, 'publish' (the API or atlas's own order publishes), 'inbound', " +
				"'directed', 'removed' (a definition no longer deployed) and 'outside-view' (a party whose rows you may " +
				"not read, without a name). 'unreceived' counts its sends that reached nobody; 'ports' are its message " +
				"names and the elements behind them. Rows are read as atlas_event_log reads them; 'observed.partial' " +
				"and 'observed.readFrom' say when the bounded scan stopped early, 'retention' how far the log reaches. " +
				"Use it to see how a process is connected, and call it again for a neighbour to extend the picture.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"processId": stringProp("The BPMN process id to compute the graph around."),
					"window":    stringProp("How far back the observed layer reads, as a duration such as 24h (default: the event-log retention)."),
				},
				"required": []string{"processId"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				q := url.Values{}
				q.Set("processId", optString(args, "processId"))
				if v := optString(args, "window"); v != "" {
					q.Set("window", v)
				}
				return asText(c.get("/api/v1/process-interactions?" + q.Encode()))
			},
		},
		{
			Name: "atlas_process_interaction_replay",
			Description: "The arrivals atlas_process_interactions counts, listed one by one, oldest first (ADR-0559 §8): " +
				"each 'event' is 'received' (a message arrived at a waiting element), 'started' (it started an " +
				"instance), 'unreceived' (a send of the process reached nobody) or 'outside' (what one of its sends " +
				"reached outside your view, as 'count' and 'started'), with 'at', 'from', 'to' and 'message' as the " +
				"graph's participant ids and the 'correlationKey' your row carries. Without a cursor the newest page of " +
				"the window; 'before' continues to older events from a page's 'next', 'after' to newer ones from its " +
				"'latest'. Reading backwards, 'more' false means the history begins there: the window's start or the " +
				"oldest row the event log keeps. Use it to follow one business case by its correlation key across " +
				"processes.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"processId": stringProp("The BPMN process id the graph is computed around."),
					"window":    stringProp("How far back to read, as a duration such as 24h (default: the event-log retention)."),
					"before":    stringProp("The 'next' of a previous page, to read older events."),
					"after":     stringProp("The 'latest' of a previous page, to read newer events."),
					"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 2000, "description": "Maximum events to return (default 500, at most 2000)."},
				},
				"required": []string{"processId"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				q := url.Values{}
				q.Set("processId", optString(args, "processId"))
				for _, name := range []string{"window", "before", "after"} {
					if v := optString(args, name); v != "" {
						q.Set(name, v)
					}
				}
				if v, ok := args["limit"]; ok {
					switch n := v.(type) {
					case float64:
						q.Set("limit", strconv.Itoa(int(n)))
					case string:
						q.Set("limit", n)
					}
				}
				return asText(c.get("/api/v1/process-interactions/replay?" + q.Encode()))
			},
		},
		{
			Name: "atlas_collaboration_check",
			Description: "Read a BPMN model as a collaboration and compare it with what is deployed (ADR-0559); " +
				"nothing is stored or deployed. Each of 'pools' has a 'kind' read from its content: 'modelled' (its " +
				"process is in the model and holds flow elements), 'reference' (it holds none and names a deployed " +
				"process by the attribute atlas:processId on the participant; 'resolved' is that process's newest " +
				"deployed version, absent when none is deployed) or 'external' (neither). A white box also lists the " +
				"message names it 'sends' and 'receives', and a resolved reference its 'points': each 'element' of the " +
				"deployed version that sends ('direction' out) or waits for (in) a 'message'. 'flows' are the message flows between pools with the " +
				"'message' each carries: its messageRef's, else the one the element it docks on sends or waits for. 'findings' are hints: " +
				"collaboration.participant-unresolved, collaboration.flow-not-sent, collaboration.flow-not-received, " +
				"collaboration.flow-unnamed, collaboration.undrawn-exchange and collaboration.reaches-outside. Use it " +
				"before saving a draft that shows several processes together: reference the processes that are " +
				"deployed from their own files instead of modelling them a second time.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"xml": stringProp("The BPMN 2.0 XML to read.")},
				"required":   []any{"xml"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				xml, err := argString(args, "xml")
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/collaboration-check", "application/xml", []byte(xml)))
			},
		},
		{
			Name: "atlas_list_incidents",
			Description: "List unresolved incidents — the operator \"what's stuck\" view. Each incident carries " +
				"its elementInstanceKey (pass it to atlas_resolve_incident), processInstanceKey, processDefKey, " +
				"processId, jobKey, elementId (the BPMN id of the stuck element; elementIndex is its compiled " +
				"index), type (\"job\" or \"timer\"), raisedAt, and message. Optional 'instance' / 'process' " +
				"scope the list to one process instance or one deployed definition, 'element' / 'type' / " +
				"'message' narrow it to one BPMN element, one kind, or a fragment of the failure text, and " +
				"'limit' bounds the page. Returns {incidents, truncated}; when 'truncated' is true, more " +
				"incidents exist than were returned — under a flood call atlas_incident_summary instead, which " +
				"answers in one line per cause, and clear whole causes with atlas_resolve_incidents.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Maximum incidents to return (API default is generous, capped at 5000).",
					},
					"instance": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Only incidents of this process instance key.",
					},
					"process": map[string]any{
						"type":        "integer",
						"minimum":     1,
						"description": "Only incidents of instances of this deployed definition key.",
					},
					"element":      stringProp("Only incidents parked on this BPMN element id (the 'elementId' of a row, or of an atlas_incident_summary group)."),
					"elementIndex": map[string]any{"type": "integer", "minimum": 0, "description": "Only incidents parked on this compiled element index — what a group whose definition is no longer deployed has instead of a BPMN id."},
					"type":         stringProp("Only incidents of this kind: \"job\", \"timer\", \"budget\", \"error\" (a BPMN error nothing caught) or \"agent\" (an agent that reached its maxIterations or tokenBudget)."),
					"message":      stringProp("Only incidents whose message contains this text (case-insensitive)."),
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				path, sep := "/api/v1/incidents", "?"
				for _, name := range []string{"limit", "instance", "process"} {
					v, present, err := optPositiveUint(args, name)
					if err != nil {
						return "", err
					}
					if present {
						path += sep + name + "=" + strconv.FormatUint(v, 10)
						sep = "&"
					}
				}
				// Not optPositiveUint: 0 is a real element index, so "present" and
				// "positive" are different questions here.
				if _, ok := args["elementIndex"]; ok {
					v, err := argUint(args, "elementIndex")
					if err != nil {
						return "", err
					}
					path += sep + "elementIndex=" + strconv.FormatUint(v, 10)
					sep = "&"
				}
				for _, name := range []string{"element", "type", "message"} {
					if v := optString(args, name); v != "" {
						path += sep + name + "=" + url.QueryEscape(v)
						sep = "&"
					}
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_resolve_incident",
			Description: "Resolve the incident on an element instance by its elementInstanceKey (from " +
				"atlas_list_incidents) and retry its blocked job. Optional 'retries' sets how many attempts to " +
				"grant (default 1). Refused with a not-found error if there is no incident on that element " +
				"instance. Returns {elementInstanceKey, jobKey, retries}.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":     map[string]any{"type": "integer", "description": "The elementInstanceKey (from atlas_list_incidents) whose incident to resolve."},
					"retries": map[string]any{"type": "integer", "minimum": 1, "description": "Attempts to grant the re-activated job (default 1)."},
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				body, err := resolveIncidentBody(args)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/incidents/"+strconv.FormatUint(key, 10)+"/resolve", "application/json", body))
			},
		},
		{
			Name: "atlas_incident_summary",
			Description: "What is stuck, by cause — the reading to use when many tokens are parked, because " +
				"its size is the number of causes and not the number of incidents. Returns {total, groups, " +
				"groupsTruncated, ungrouped}: each group is one (processDefKey, elementId, type) with its " +
				"'count', the 'oldestRaisedAt'/'newestRaisedAt' window it has been running, a representative " +
				"'message' (the oldest incident's) with 'messageVaries' when the group holds more than one " +
				"wording, and the worker the parked task resolves through ('connector', 'connectorKind', " +
				"'connectorId' — an empty id means no worker is configured under that name, which is often the " +
				"cause itself). Groups come biggest first, so the flood is the first row. Optional 'process' / " +
				"'instance' scope it like atlas_list_incidents. Fix the cause the group names, then clear it " +
				"with atlas_resolve_incidents using the same processDefKey/elementId/type.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"instance": map[string]any{"type": "integer", "minimum": 1, "description": "Only incidents of this process instance key."},
					"process":  map[string]any{"type": "integer", "minimum": 1, "description": "Only incidents of instances of this deployed definition key."},
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				path, sep := "/api/v1/incidents/summary", "?"
				for _, name := range []string{"instance", "process"} {
					v, present, err := optPositiveUint(args, name)
					if err != nil {
						return "", err
					}
					if present {
						path += sep + name + "=" + strconv.FormatUint(v, 10)
						sep = "&"
					}
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_resolve_incidents",
			Description: "Resolve many incidents in one call — what to use after fixing a cause that parked " +
				"a whole population. Two mutually exclusive modes: pass 'keys', an explicit array of " +
				"elementInstanceKey values (from atlas_list_incidents), or a scope — any of 'processDefKey', " +
				"'processInstanceKey', 'elementId', 'type', 'message' — which resolves every incident matching " +
				"it, bounded per call by 'limit'. A scope must name at least one of those: resolving every " +
				"incident on the server is asked for deliberately with type=\"job\". 'retries' is the budget " +
				"each resumed job gets (default 1); a retry against an unfixed cause parks the token again " +
				"with the new reason, so fix first and resolve after. Returns {resolved, notFound, remaining, " +
				"stats}: 'remaining' true means the per-call cap was hit — call again with the same arguments " +
				"until it is false.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"keys": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "integer"},
						"description": "Explicit elementInstanceKey values to resolve. Mutually exclusive with the scope fields.",
					},
					"processDefKey":      map[string]any{"type": "integer", "minimum": 1, "description": "Resolve incidents of instances of this deployed definition."},
					"processInstanceKey": map[string]any{"type": "integer", "minimum": 1, "description": "Resolve incidents of this one process instance."},
					"elementId":          stringProp("Resolve incidents parked on this BPMN element id (an atlas_incident_summary group's elementId)."),
					"elementIndex":       map[string]any{"type": "integer", "minimum": 0, "description": "Resolve incidents parked on this compiled element index (a group's elementIndex) — the way to name the element of a group whose definition is no longer deployed, where no BPMN id can be resolved. Use it with processDefKey; an index means nothing outside its own definition."},
					"type":               stringProp("Resolve incidents of this kind: \"job\", \"timer\", \"budget\", \"error\" (a BPMN error nothing caught) or \"agent\" (an agent that reached its maxIterations or tokenBudget)."),
					"message":            stringProp("Resolve incidents whose message contains this text (case-insensitive)."),
					"retries":            map[string]any{"type": "integer", "minimum": 1, "description": "Attempts to grant each re-activated job (default 1)."},
					"limit":              map[string]any{"type": "integer", "minimum": 1, "description": "Scope-mode per-call cap (default 500, capped at 5000). Repeat while remaining is true."},
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				body, err := resolveIncidentsBody(args)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/incidents/resolve", "application/json", body))
			},
		},
		{
			Name: "atlas_migration_plan",
			Description: "Answer what migrating a running instance to another version of its process would " +
				"do — without changing anything. Returns {instanceKey, fromProcessDefKey, fromVersion, " +
				"toProcessDefKey, toVersion, mapping, problems, migratable}: 'mapping' pairs BPMN element ids " +
				"matched between the two versions, and 'problems' is every reason the migration would be " +
				"refused (a token on an element the target does not have, a changed element type or scope, a " +
				"catch waiting on a different message). Call this before atlas_migrate_instance — the mapping " +
				"is derived from two graphs and 'which of my tokens would be stranded' is not answerable by " +
				"eye (ADR-0162). The answer also carries 'fork': what atlas_fork_instance would do instead " +
				"— {resume, parked, candidates, variables, dataObjects, jobs, forkable, problems} — so a " +
				"refused rebinding comes back with its next step rather than a dead end. 'at' names the " +
				"elements the instance stands on, and 'changes'/'counts' list what the target version adds, " +
				"removes or changes against the instance's (as atlas_compare_versions does): a change at an " +
				"element in 'at' is the one the instance meets first.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":                 map[string]any{"type": "integer", "description": "The running instance key to plan a migration for."},
					"targetProcessDefKey": map[string]any{"type": "integer", "description": "The deployed definition key to migrate to — another version of the same process."},
					"mapping":             migrationMappingSchema(),
					"resume":              forkResumeSchema(),
				},
				"required": []any{"key", "targetProcessDefKey"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				body, err := migrationBody(args, false)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/instances/"+strconv.FormatUint(key, 10)+"/migrate/plan", "application/json", body))
			},
		},
		{
			Name: "atlas_migrate_instance",
			Description: "Rebind a running instance to another version of its process, keeping its variables, " +
				"jobs, history and element instance keys — the alternative to cancelling and restarting it " +
				"when a model fix cannot otherwise reach an instance that is already running. A 'reason' is " +
				"required and recorded as an operator action with the caller's identity. Refused (409) with " +
				"the same plan atlas_migration_plan returns when the mapping does not hold; nothing is " +
				"written in that case (ADR-0162).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":                 map[string]any{"type": "integer", "description": "The running instance key to migrate."},
					"targetProcessDefKey": map[string]any{"type": "integer", "description": "The deployed definition key to migrate to — another version of the same process."},
					"reason":              map[string]any{"type": "string", "description": "Why this instance is being migrated. Recorded in the instance's audit trail and shown on its replay."},
					"mapping":             migrationMappingSchema(),
				},
				"required": []any{"key", "targetProcessDefKey", "reason"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				body, err := migrationBody(args, true)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/instances/"+strconv.FormatUint(key, 10)+"/migrate", "application/json", body))
			},
		},
		{
			Name: "atlas_fork_instance",
			Description: "Continue a running instance in a NEW instance of another version of its process, " +
				"when atlas_migrate_instance has refused because its tokens cannot be rebound. The instance " +
				"is ended where it is and a successor of the target version starts at the elements in " +
				"'resume' (or, if none are given, at the ones proposed from where its tokens are now), " +
				"carrying its root-scope variables and data objects; each instance's record names the other. " +
				"In-flight jobs, user tasks and incidents end with the predecessor and are NOT carried — " +
				"call atlas_migration_plan first and read its 'fork' block before using this. A 'reason' is " +
				"required and recorded as an operator action on both instances. Refused (409) with the same " +
				"fork plan when it does not hold, writing nothing. Returns the plan plus " +
				"'successorInstanceKey' (ADR-0389).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":                 map[string]any{"type": "integer", "description": "The running instance key to fork. A call activity's child cannot be forked."},
					"targetProcessDefKey": map[string]any{"type": "integer", "description": "The deployed definition key to continue in — another version of the same process."},
					"reason":              map[string]any{"type": "string", "description": "Why this instance is being forked. Recorded in both instances' audit trails."},
					"resume":              forkResumeSchema(),
				},
				"required": []any{"key", "targetProcessDefKey", "reason"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				body, err := migrationBody(args, true)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/instances/"+strconv.FormatUint(key, 10)+"/migrate/fork", "application/json", body))
			},
		},
		{
			Name: "atlas_migrate_instances",
			Description: "Migrate a bounded batch of one deployed definition's running instances to another " +
				"version of the same process. Each instance is migrated independently, so a refusal on one " +
				"does not roll back the others: returns {toProcessDefKey, migrated, refused, remaining, " +
				"nextCursor}, where 'refused' carries a full plan per instance that could not move. Repeat " +
				"while 'remaining' is true, passing 'nextCursor' as 'after': a refused instance stays on " +
				"its version, and a call without the cursor starts from the oldest instance again. A " +
				"'reason' is required (ADR-0162).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":                 map[string]any{"type": "integer", "description": "The deployed definition key whose running instances to migrate."},
					"targetProcessDefKey": map[string]any{"type": "integer", "description": "The deployed definition key to migrate them to."},
					"reason":              map[string]any{"type": "string", "description": "Why these instances are being migrated. Recorded per instance in its audit trail."},
					"limit":               map[string]any{"type": "integer", "minimum": 1, "description": "Maximum instances to migrate in this call (default 500, capped at 5000)."},
					"after":               map[string]any{"type": "string", "description": "The nextCursor the previous call returned; this call continues past it. Omit on the first call."},
					"mapping":             migrationMappingSchema(),
				},
				"required": []any{"key", "targetProcessDefKey", "reason"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				body, err := migrationBody(args, true)
				if err != nil {
					return "", err
				}
				query, err := batchQuery(args)
				if err != nil {
					return "", err
				}
				path := "/api/v1/processes/" + strconv.FormatUint(key, 10) + "/migrate-instances" + query
				return asText(c.post(path, "application/json", body))
			},
		},
		{
			Name: "atlas_reindex_instances",
			Description: "Bring a bounded batch of one deployed definition's running instances back in " +
				"line with what it declares atlas:searchable, so a value search over that version finds " +
				"them by index. Needed only for instances migrated onto a version whose declaration " +
				"differs from the one that wrote their values — a migration corrects that as it happens. " +
				"Returns {processDefKey, searchable, submitted, remaining, nextCursor}; repeat while " +
				"'remaining' is true, passing 'nextCursor' as 'after' — without it every call selects the " +
				"same instances again. Idempotent: an instance already in step is written nothing (ADR-0244).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"key":   map[string]any{"type": "integer", "description": "The deployed definition key whose running instances to reindex."},
					"limit": map[string]any{"type": "integer", "minimum": 1, "description": "Maximum instances to reindex in this call (default 500, capped at 5000)."},
					"after": map[string]any{"type": "string", "description": "The nextCursor the previous call returned; this call continues past it. Omit on the first call."},
				},
				"required": []any{"key"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				key, err := argUint(args, "key")
				if err != nil {
					return "", err
				}
				query, err := batchQuery(args)
				if err != nil {
					return "", err
				}
				path := "/api/v1/processes/" + strconv.FormatUint(key, 10) + "/reindex-instances" + query
				return asText(c.post(path, "application/json", nil))
			},
		},
	}
}

// batchQuery renders the paging arguments the batch tools share — a page size and the
// cursor the previous call handed back — as the query string their endpoints read.
//
// A cursor that is present but is not the string the server handed back is refused
// rather than dropped: dropped, the call would quietly start from the front again,
// which is the repeat the cursor exists to prevent.
func batchQuery(args map[string]any) (string, error) {
	q := url.Values{}
	if limit, present, err := optPositiveUint(args, "limit"); err != nil {
		return "", err
	} else if present {
		q.Set("limit", strconv.FormatUint(limit, 10))
	}
	if v, present := args["after"]; present {
		after, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("argument %q must be the nextCursor string the previous call returned", "after")
		}
		if after = strings.TrimSpace(after); after != "" {
			q.Set("after", after)
		}
	}
	if len(q) == 0 {
		return "", nil
	}
	return "?" + q.Encode(), nil
}

// migrationMappingSchema describes the optional element-id overrides all three
// migration tools accept. Ids, never compiled indices: an index is an internal encoding
// that shifts between versions, and pairing by the id a modeler wrote is what makes the
// default mapping work at all (ADR-0162).
func migrationMappingSchema() map[string]any {
	return map[string]any{
		"type": "array",
		"description": "Optional element-id overrides, for elements whose BPMN id changed between the two " +
			"versions. Elements whose ids match are paired automatically and need no entry here.",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"from": map[string]any{"type": "string", "description": "BPMN element id in the source version."},
				"to":   map[string]any{"type": "string", "description": "BPMN element id in the target version."},
			},
			"required": []any{"from", "to"},
		},
	}
}

// forkResumeSchema is where a fork picks the work up again: element ids in the *target*
// version, which is the only element identity a human controls. Optional everywhere —
// omitting it asks the server for the proposal derived from where the tokens are now,
// which is right whenever the ids survived the edit
// (ADR-0389).
func forkResumeSchema() map[string]any {
	return map[string]any{
		"type": "array",
		"description": "BPMN element ids in the TARGET version where the successor instance starts. Omit to " +
			"use the proposal derived from where this instance's tokens are now. Each must be an element in " +
			"the process itself (not inside a subprocess), not a boundary event, an event subprocess or a " +
			"joining gateway.",
		"items": map[string]any{"type": "string"},
	}
}

// migrationBody assembles the shared request body for the migration tools. withReason
// is true for the two that actually write, where the API requires one.
func migrationBody(args map[string]any, withReason bool) ([]byte, error) {
	target, err := argUint(args, "targetProcessDefKey")
	if err != nil {
		return nil, err
	}
	body := map[string]any{"targetProcessDefKey": target}
	if withReason {
		reason, err := argString(args, "reason")
		if err != nil {
			return nil, err
		}
		body["reason"] = reason
	}
	if raw, ok := args["mapping"]; ok && raw != nil {
		body["mapping"] = raw
	}
	// Resume points ride on the same body: the plan endpoint answers both readings of
	// "move this instance to that version" at once, and the fork endpoint takes them as
	// where the successor starts (ADR-0389).
	if raw, ok := args["resume"]; ok && raw != nil {
		body["resume"] = raw
	}
	return json.Marshal(body)
}

// asText adapts a client call's (body, error) into a tool handler's
// (text, error): the raw body becomes the tool's text content on success.
func asText(body []byte, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// parseUint parses a base-10 unsigned integer, used by argUint for string- and
// json.Number-typed key arguments.
func parseUint(s string) (uint64, error) {
	return strconv.ParseUint(s, 10, 64)
}

// historyPurgePath is the route the two history-purge tools proxy
// (ADR-0486), with its query.
func historyPurgePath(key uint64, q url.Values) string {
	path := "/api/v1/processes/" + strconv.FormatUint(key, 10) + "/history-purge"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return path
}

// miBodySchema is the input schema of a tool addressing one multi-instance body
// execution, plus extra properties.
func miBodySchema(extra map[string]any, required ...string) map[string]any {
	props := map[string]any{
		"key":     integerProp("The instance key (from atlas_list_instances)."),
		"bodyKey": integerProp("The body execution's element-instance key (from atlas_instance_multi_instances)."),
	}
	for k, v := range extra {
		props[k] = v
	}
	req := []any{"key", "bodyKey"}
	for _, r := range required {
		req = append(req, r)
	}
	return map[string]any{"type": "object", "properties": props, "required": req}
}

func miBodyPath(args map[string]any) (string, error) {
	key, err := argUint(args, "key")
	if err != nil {
		return "", err
	}
	body, err := argUint(args, "bodyKey")
	if err != nil {
		return "", err
	}
	return "/api/v1/instances/" + strconv.FormatUint(key, 10) + "/multi-instances/" + strconv.FormatUint(body, 10), nil
}

// miQuery renders the optional integer arguments and the cursor of the MI
// history tools as a query string. A cursor is passed through verbatim; one that
// is not a string is refused rather than dropped, since dropping it would
// silently restart from the first page.
func miQuery(args map[string]any, ints ...string) (string, error) {
	q := url.Values{}
	for _, name := range ints {
		v, present, err := optPositiveUint(args, name)
		if err != nil {
			return "", err
		}
		if present {
			q.Set(name, strconv.FormatUint(v, 10))
		}
	}
	if v, present := args["cursor"]; present {
		cur, ok := v.(string)
		if !ok {
			return "", fmt.Errorf("argument %q must be the nextCursor string the previous call returned", "cursor")
		}
		if cur = strings.TrimSpace(cur); cur != "" {
			q.Set("cursor", cur)
		}
	}
	if len(q) == 0 {
		return "", nil
	}
	return "?" + q.Encode(), nil
}
