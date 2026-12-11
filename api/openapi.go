package api

import (
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/identity"
	"github.com/pblumer/atlas/api/policy"
)

// This file makes the /api/v1 surface self-describing (ADR-0043). The route
// table returned by apiRoutes is the single source of truth: Handler registers
// every entry on the mux, and openapiDoc renders the same list as an OpenAPI
// 3.1 document served at /api/v1/openapi.json. Because registration and
// description read one table, a served route cannot exist without a documented
// one; TestOpenAPICoversEveryRoute asserts the two never drift. The document
// feeds the vendored Scalar explorer at /api/docs (both served by default,
// disabled with --docs=false), whose "Try it out" issues same-origin requests
// to this live engine.

// apiRoute is one HTTP route of the /api/v1 surface: an http.ServeMux pattern,
// the handler bound to it, and the OpenAPI operation describing it.
type apiRoute struct {
	method  string           // "GET", "POST", "PATCH", "DELETE"
	pattern string           // net/http pattern path, e.g. "/api/v1/processes/{key}/xml"
	handler http.HandlerFunc // handler registered for method+pattern
	op      apiOp            // human/tool-facing description
}

// apiOp describes a route for the OpenAPI document, and names the role it needs.
// summary, tag and role are required (the drift and inventory tests enforce
// non-empty). req/resp bodies are filled in where they add value and default to a
// permissive object otherwise (ADR-0043).
type apiOp struct {
	summary string
	// tag groups the route in the API explorer, and two of its values carry more
	// than that: "Catalogue" and "Order" are the area --catalogue=false switches off
	// (catalogueRouteTags). A route of the shop, the catalogue, the orders or the
	// inventory takes one of the two, or it stays served on a server that said it
	// offers none of them — TestTheCatalogueSwitchCoversTheWholeArea holds that.
	tag string

	// role is what a signed-in identity must hold to reach this route, one of
	// routeRoles (ADR-0209). It sits here, beside the
	// summary, because this table is the single source of truth for the surface and a
	// second list of who-may-what is a second list to keep in step. Empty reaches
	// nobody, and TestEveryRouteDeclaresARole makes empty a failing build.
	role string

	status     int       // primary success status; 0 means 200 OK
	deprecated bool      // renders openapi `deprecated: true` (e.g. an alias kept for compat)
	req        *bodySpec // request body, or nil when the route takes none
	resp       *bodySpec // success response body, or nil when it returns no content
}

// bodySpec is one request or response payload: a media type and an optional
// JSON-Schema object (nil renders as a permissive object).
type bodySpec struct {
	mediaType string
	schema    map[string]any
	desc      string
}

// Schema and body helpers keep the route table below readable.
func schemaObj(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func tString() map[string]any  { return map[string]any{"type": "string"} }
func tInteger() map[string]any { return map[string]any{"type": "integer"} }
func tBool() map[string]any    { return map[string]any{"type": "boolean"} }
func tObject() map[string]any  { return map[string]any{"type": "object"} }

// tStrings is an array of strings — ids, mostly.
func tStrings() map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
}

func tArray() map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "object"}}
}

// tPage is the response schema of a *capped* listing: the rows it could fit, beside
// what the server knows about the population they came out of
// (ADR-0378). It is not `tArray()`, and saying so
// here is the difference between a generated client that works and one whose list type
// is wrong in the way the console's was.
func tPage() map[string]any {
	return schemaObj(map[string]any{
		"items":      tArray(),
		"total":      tInteger(),
		"totalExact": tBool(),
		"truncated":  tBool(),
		"nextCursor": tString(),
	}, "items", "total", "totalExact", "truncated")
}

func jsonBody(desc string, schema map[string]any) *bodySpec {
	return &bodySpec{mediaType: "application/json", schema: schema, desc: desc}
}

func xmlBody(desc string) *bodySpec {
	return &bodySpec{mediaType: "application/xml", schema: tString(), desc: desc}
}

// csvBody describes a text/csv download — a streamed table rather than a JSON
// document, so a caller can read it with a spreadsheet or a pipe.
func csvBody(desc string) *bodySpec {
	return &bodySpec{mediaType: "text/csv", schema: tString(), desc: desc}
}

// eventStreamBody describes a Server-Sent Events response — a long-lived
// text/event-stream of newline-delimited frames rather than a single JSON body
// (ADR-0140's live collaboration transport).
func eventStreamBody(desc string) *bodySpec {
	return &bodySpec{mediaType: "text/event-stream", schema: tString(), desc: desc}
}

// apiRoutes is the single source of truth for the /api/v1 surface. Handler
// iterates it to register handlers; openapiDoc iterates it to describe them.
// Adding an endpoint means adding one entry here — nothing is registered off to
// the side, so the spec cannot fall out of sync (ADR-0043).
//
// What it returns is what this server *offers*: the table less any area the
// operator switched off (offeredRoutes). Filtering here rather than at the mount
// keeps the mux, the OpenAPI document and the node descriptor reading one answer.
func (s *Server) apiRoutes() []apiRoute {
	return s.offeredRoutes([]apiRoute{
		{"GET", "/api/v1/info", s.handleInfo, apiOp{
			summary: "Product and version metadata, and which optional parts this server serves: the API explorer (docs) and the shop, catalogue, orders and inventory (catalogue, off with --catalogue=false)", tag: "System", role: roleAny,
			resp: jsonBody("Product metadata", schemaObj(map[string]any{
				"product": tString(), "version": tString(),
				"docs": tBool(), "catalogue": tBool(), "knowledge": tBool(),
				"fullReplayMaxIterations": tInteger(),
			}))}},
		// What switching the catalogue off strands, for the Console's dashboard
		// (ADR-0434). System, not Catalogue: it is the route that has something to say
		// precisely when the catalogue is off, so the switch must leave it served.
		{"GET", "/api/v1/catalogue-switch", s.handleCatalogueSwitch, apiOp{
			summary: "Whether the shop, catalogue, orders and inventory are served, and — when they are switched off (--catalogue=false) — how many instances of processes that call the order routes are still running, by process id: the shop's fulfilment and approval processes and the provision and deprovision processes products bind. Each fails at its next call to the order routes. Read live from the per-definition counters (ADR-0434, ADR-0080). Admin-only",
			tag:     "System", role: RoleAdmin,
			resp: jsonBody("The switch and what it strands", schemaObj(map[string]any{
				"catalogue": tBool(), "shopProcessInstances": tInteger(),
				"productProcessInstances": tInteger(), "processes": tArray(),
			}))}},
		// The node descriptor (ADR-0189 §6): which *runtime* is answering, as opposed
		// to /api/v1/info's account of which binary. It is what makes cross-server
		// correlation possible at all, so it is readable by any signed-in identity and
		// by the least-privilege status scope a remote correlator is given; writing it
		// is an operator act and stays with the administrator.
		{"GET", "/api/v1/node", s.handleNode, apiOp{
			summary: "This server's stable node descriptor: runtime identity, build, partition and supported features (ADR-0189)",
			tag:     "System", role: roleAny,
			resp: jsonBody("Node descriptor", schemaObj(map[string]any{
				"id": tString(), "name": tString(), "environment": tString(),
				"product": tString(), "version": tString(),
				"partition": tInteger(), "partitions": tInteger(), "features": tArray(),
			}, "id"))}},
		{"PUT", "/api/v1/node", s.handleUpdateNode, apiOp{
			summary: "Set this node's operator-owned display name, environment and labels (ADR-0189)",
			tag:     "System", role: RoleAdmin,
			req: jsonBody("Node identity", schemaObj(map[string]any{
				"name": tString(), "environment": tString(), "labels": tObject(),
			})), resp: jsonBody("Node descriptor", tObject())}},
		// The constants this installation holds for every application, read by a process
		// as server.NAME (ADR-0456). Read like an application's — the
		// Modeler offers them while a model is written — and replaced by an administrator.
		{"GET", "/api/v1/server/constants", s.handleGetServerConstants, apiOp{
			summary: "The constants this installation holds for every application — read by a process as server.NAME — and what the deployed processes require of them, each with its state: set, missing, covered by a fallback, or held with another type (ADR-0456)",
			tag:     "System", role: roleAny,
			resp: jsonBody("Constants and requirements", tObject())}},
		{"PUT", "/api/v1/server/constants", s.handlePutServerConstants, apiOp{
			summary: "Replace the constants this installation holds for every application; each is {name, type, value}, the name in capitals (TENANT_ID) and the type string, number, boolean or json. Instances started afterwards take them; running ones keep theirs (ADR-0456)",
			tag:     "System", role: RoleAdmin,
			req:  jsonBody("Constants", schemaObj(map[string]any{"constants": tArray()}, "constants")),
			resp: jsonBody("Constants and requirements", tObject())}},
		// The environment values the installation holds, read by a conditional start
		// event as environment.NAME; a change evaluates the conditional starts and starts
		// those whose condition has become true
		// (ADR-0582).
		{"GET", "/api/v1/environment/values", s.handleGetEnvironmentValues, apiOp{
			summary: "The environment values this installation holds — read by a conditional start event as environment.NAME — with who set each and when, and every conditional start event of the newest version of each process: its condition, the values it reads, whether it is met, the instance it last started and why its evaluation last failed",
			tag:     "System", role: roleAny,
			resp: jsonBody("Environment values and conditional starts", tObject())}},
		{"PUT", "/api/v1/environment/values/{name}", s.handlePutEnvironmentValue, apiOp{
			summary: "Set an environment value: body {value} with a number, string, boolean, object or list, at most 16 KiB. The conditional starts are evaluated in the same step, and each whose condition has become true starts its process once; started lists those instances. A value equal to the one held changes nothing (changed=false). At most 1000 values (409 past that)",
			tag:     "System", role: RoleOperator,
			req:  jsonBody("Value", schemaObj(map[string]any{"value": map[string]any{}}, "value")),
			resp: jsonBody("Change result", tObject())}},
		{"DELETE", "/api/v1/environment/values/{name}", s.handleDeleteEnvironmentValue, apiOp{
			summary: "Remove an environment value. A condition that read it reads null and is not met; nothing is started by a removal unless a condition reads the value's absence. Removing a value not held answers changed=false",
			tag:     "System", role: RoleOperator,
			resp: jsonBody("Change result", tObject())}},
		// The release notes the Console's landing page shows: CHANGELOG.md as this
		// binary was built from it (ADR-0444). Behind
		// the login like the page that reads them; /api/v1/info already tells a visitor
		// which version this is, and the notes are the Console's, not the login screen's.
		{"GET", "/api/v1/release-notes", s.releaseNotes.HandleList, apiOp{
			summary: "The releases in this server's release notes, newest first, with the number of changes each carries",
			tag:     "System", role: roleAny,
			resp: jsonBody("Releases", schemaObj(map[string]any{"releases": tArray()}, "releases"))}},
		{"GET", "/api/v1/release-notes/{version}", s.releaseNotes.HandleGet, apiOp{
			summary: "One release's notes — its introduction and its changes — by version, Unreleased included",
			tag:     "System", role: roleAny,
			resp: jsonBody("Release", schemaObj(map[string]any{
				"version": tString(), "date": tString(),
				"intro": tArray(), "changes": tArray(), "link": tObject(),
			}, "version", "intro", "changes"))}},
		{"GET", "/api/v1/stats", s.handleStats, apiOp{
			summary: "Live active-instance counts, plus how many tokens are parked behind an unresolved incident", tag: "System", role: roleAny,
			resp: jsonBody("Instance counts", schemaObj(map[string]any{
				"activeProcessInstances": tInteger(), "activeElementInstances": tInteger(),
				"unresolvedIncidents": tInteger(),
			}))}},
		{"GET", "/api/v1/logs", s.handleLogs, apiOp{
			summary: "Recent server log lines (admin-only when auth is on)", tag: "System", role: RoleAdmin,
			resp: jsonBody("Recent log lines, oldest first", schemaObj(map[string]any{
				"lines": tArray(),
			}))}},
		{"GET", "/api/v1/backup", s.handleBackup, apiOp{
			summary: "Download a backup of all design-time data (projects, drafts, deployments, forms, decisions, workers) as a gzip tar; excludes user accounts, the vault key, and runtime state (admin-only when auth is on) (ADR-0107)", tag: "System", role: RoleAdmin,
			resp: &bodySpec{mediaType: "application/gzip", schema: tString(), desc: "A gzip-compressed tar archive of the design-time data directory"}}},
		{"POST", "/api/v1/restore", s.handleRestore, apiOp{
			summary: "Restore design-time data from an uploaded backup archive; overwrites matching artifacts, skips anything outside the design-time allowlist, and needs a restart for deployed processes to take effect. A deployed definition whose key already names a different definition here is NOT taken, and neither is the archive's node identity — a key and an identity belong to the installation that issued them (admin-only when auth is on) (ADR-0107/ADR-0357)", tag: "System", role: RoleAdmin,
			req: &bodySpec{mediaType: "application/gzip", schema: tString(), desc: "A gzip tar archive produced by GET /api/v1/backup"},
			resp: jsonBody("Restore summary", schemaObj(map[string]any{
				"restored": tInteger(), "skipped": tInteger(), "restartRequired": tBool(), "note": tString(),
				"collisions": map[string]any{"type": "array", "items": schemaObj(map[string]any{
					"kind": tString(), "key": tInteger(), "here": tString(), "incoming": tString(),
				})},
			}))}},
		{"GET", "/api/v1/backup/full", s.handleBackupFull, apiOp{
			summary: "Download a whole-instance snapshot (design-time data plus the WAL — running instances — the user accounts and the vault key) as a gzip tar; excludes only the derivable state store, and the document store unless ?documents=true asks for it (admin-only when auth is on) (ADR-0109, ADR-0543)", tag: "System", role: RoleAdmin,
			resp: &bodySpec{mediaType: "application/gzip", schema: tString(), desc: "A gzip-compressed tar archive of the whole-instance snapshot"}}},
		{"POST", "/api/v1/restore/full", s.handleRestoreFull, apiOp{
			summary: "Stage a whole-instance snapshot for restore; it is applied on the next server restart, which replaces the WAL, running instances, design-time data, users and vault key, then rebuilds state from the restored WAL (admin-only when auth is on) (ADR-0109)", tag: "System", role: RoleAdmin,
			req: &bodySpec{mediaType: "application/gzip", schema: tString(), desc: "A gzip tar archive produced by GET /api/v1/backup/full"},
			resp: jsonBody("Restore staging summary", schemaObj(map[string]any{
				"restored": tInteger(), "restartRequired": tBool(), "note": tString(),
			}))}},

		{"GET", "/api/v1/checkpoints", s.handleCheckpointStatus, apiOp{
			summary: "Recovery-checkpoint and WAL-compaction status: what is configured, every published checkpoint and whether it still verifies, the last pass's outcome, and the WAL's current footprint (admin-only when auth is on) (ADR-0131). Verifying re-reads every checkpoint's state files; `?verify=false` describes them from their manifests and leaves `verified` out, which is what the dashboard asks for", tag: "System", role: RoleAdmin,
			resp: jsonBody("Checkpoint status", schemaObj(map[string]any{
				"enabled": tBool(), "intervalSeconds": tInteger(), "keep": tInteger(),
				"compaction": tBool(), "root": tString(), "checkpoints": tArray(),
				"lastPass": tObject(), "walSegments": tInteger(), "walBytes": tInteger(),
			}))}},
		{"POST", "/api/v1/checkpoints", s.handleCheckpointNow, apiOp{
			summary: "Take a recovery checkpoint now — and compact the WAL if compaction is enabled — instead of waiting for the next scheduled pass; 409 when checkpointing is disabled (admin-only when auth is on) (ADR-0131). `?compact=true` compacts on this one pass on a server started without --compact-wal, with the same gates as a scheduled pass (a verified checkpoint, the exporter and retention watermarks, no backup streaming); it deletes WAL segments irreversibly, and `compaction` in the answer says whether the pass compacted", tag: "System", role: RoleAdmin,
			resp: jsonBody("What the pass did", schemaObj(map[string]any{
				"at": tInteger(), "position": tInteger(), "checkpointError": tString(), "compaction": tBool(),
				"segmentsRemoved": tInteger(), "compactionError": tString(), "note": tString(),
			}))}},

		// What the server spends its time on and what it holds, as `go tool pprof` reads it
		// (ADR-0502). Admin-only: a profile shows the server's insides,
		// and a recording costs the server while it runs.
		{"GET", "/api/v1/debug/pprof/{profile}", s.handlePprof, apiOp{
			summary: "A runtime profile of this server for `go tool pprof`: `profile` records CPU samples over `?seconds=` (default 30, at most 120), `trace` an execution trace for `go tool trace` (default 5, at most 30); `heap`, `allocs`, `goroutine` and `threadcreate` are taken at once, `?debug=1` as text (`goroutine?debug=2`: every stack), `heap?gc=1` after a collection. One CPU profile and one trace at a time (409 while one runs); the command line is not offered. Audited as profile.downloaded (admin-only when auth is on) (ADR-0502)", tag: "System", role: RoleAdmin,
			resp: &bodySpec{mediaType: "application/octet-stream", schema: tString(), desc: "A gzip-compressed pprof profile, an execution trace, or text with ?debug="}}},
		// Whether, and where, the server is slow: the figures to read before a profile
		// (ADR-0502).
		{"GET", "/api/v1/debug/runtime", s.handleRuntimeHealth, apiOp{
			summary: "How this server is doing over a window of `?seconds=` (default 5, at most 20; 0 answers at once, with distributions since the start): the run loop's turns per second and how long callers waited for the single writer and how long each turn held it; the writer's batches, commands and events per second, its queue and its fsync and commit latencies; the scheduler latency, the goroutines (runnable, running, waiting), the garbage collector's cycles, pauses and share of the CPU, the allocation rate and the heap. Latencies are count, mean, p50, p90, p99 and max in milliseconds, the percentiles bucket bounds. runLoop and writer are absent on a server without metrics (admin-only when auth is on) (ADR-0502)", tag: "System", role: RoleAdmin,
			resp: jsonBody("Runtime health", schemaObj(map[string]any{
				"version": tString(), "go": tString(), "uptimeSeconds": tInteger(), "cpus": tInteger(),
				"gomaxprocs": tInteger(), "windowSeconds": tInteger(), "goroutines": tObject(),
				"schedulerLatency": tObject(), "memory": tObject(), "gc": tObject(),
				"runLoop": tObject(), "writer": tObject(), "note": tString(),
			}, "go", "windowSeconds", "goroutines", "memory", "gc", "note"))}},
		// The same profiles, read by the server and answered as a top-N list, for an agent
		// without a profiler (ADR-0502).
		{"GET", "/api/v1/debug/pprof/{profile}/summary", s.handlePprofSummary, apiOp{
			summary: "A runtime profile of this server summarized for reading rather than for `go tool pprof`: `profile` records CPU time over `?seconds=` (default 10, at most 20) and lists the functions by their own time (flat) and with their callees (cum), in milliseconds and percent, with the cores used; `heap` lists live memory and `allocs` allocated memory the same way, in bytes (`gc=1` collects first); `goroutine` counts every goroutine and lists the largest groups with the same stack, leaf frame first. `?top=` bounds each list (default 20, at most 50). No argument values are included. One CPU profile at a time (409 while one runs). Audited as profile.downloaded (admin-only when auth is on) (ADR-0502)", tag: "System", role: RoleAdmin,
			resp: jsonBody("Profile summary", schemaObj(map[string]any{
				"profile": tString(), "unit": tString(), "seconds": tInteger(), "samples": tInteger(),
				"cores": map[string]any{"type": "number"}, "total": map[string]any{"type": "number"}, "objects": tInteger(),
				"top": tArray(), "cumulative": tArray(), "stacks": tArray(), "note": tString(),
			}, "profile", "unit", "total", "note"))}},
		{"GET", "/api/v1/storage", s.storage.HandleGet, apiOp{
			summary: "The disk under the data directory: each file system the server writes to with its size, use and free space, the reserve below which the server refuses new writes (507) until space is back, the state that follows (ok, warn, frozen, halted after a failed write, unknown), what the WAL and the state store hold, and a forecast of when the reserve is reached, from a consumption rate smoothed over about six hours (admin-only when auth is on) (ADR-0481)", tag: "System", role: RoleAdmin,
			resp: jsonBody("Storage status", schemaObj(map[string]any{
				"state": tString(), "reason": tString(), "sampledAt": tString(),
				"reserveBytes": tInteger(), "resumeBytes": tInteger(),
				"fileSystems": map[string]any{"type": "array", "items": schemaObj(map[string]any{
					"paths": tArray(), "totalBytes": tInteger(), "usedBytes": tInteger(), "availableBytes": tInteger(),
					"usedPercent": map[string]any{"type": "number"}, "warnBelowBytes": tInteger(), "decides": tBool(),
					"forecast": tObject(),
				})},
				"forecast": schemaObj(map[string]any{
					"bytesPerSecond": map[string]any{"type": "number"}, "bytesPerDay": map[string]any{"type": "number"},
					"secondsUntilFreeze": map[string]any{"type": "number"}, "basisSeconds": map[string]any{"type": "number"},
				}),
				"atlas":        schemaObj(map[string]any{"walBytes": tInteger(), "walSegments": tInteger(), "stateBytes": tInteger()}),
				"engineHalted": tString(), "error": tString(),
			}, "state", "reason", "reserveBytes", "fileSystems"))}},

		{"POST", "/api/v1/feel/validate", s.handleValidateFeel, apiOp{
			summary: "Validate a FEEL expression: that it compiles, and that every call in it is one this build can make", tag: "FEEL", role: RoleModeler,
			req: jsonBody("FEEL expression", schemaObj(map[string]any{"expression": tString()}, "expression")),
			resp: jsonBody("Validation result", schemaObj(map[string]any{
				"ok": tBool(), "error": tString(),
			}))}},
		{"POST", "/api/v1/feel/evaluate", s.handleEvaluateFeel, apiOp{
			summary: "Evaluate a FEEL expression against variables", tag: "FEEL", role: RoleModeler,
			req: jsonBody("Expression and variables", schemaObj(map[string]any{
				"expression": tString(), "variables": tObject(),
			}, "expression")),
			resp: jsonBody("Evaluation result", schemaObj(map[string]any{
				"ok": tBool(), "result": tObject(), "kind": tString(), "error": tString(),
			}))}},
		{"POST", "/api/v1/feel/template", s.handleRenderTemplate, apiOp{
			summary: "Render a mail text against sample variables as a mail task with templating on would (ADR-0487): a leading '=' makes it one FEEL expression, otherwise its {{ }} placeholders, {{#if}} and {{#loop}} sections are compiled by the deploy's rules and rendered; with html, what a placeholder inserts is escaped. Answers the text, every placeholder that rendered as nothing, or the compile error with its line and column. Nothing is stored",
			tag:     "FEEL", role: RoleModeler,
			req: jsonBody("Template, variables and whether it is an HTML body", schemaObj(map[string]any{
				"template": tString(), "variables": tObject(), "html": tBool(),
			}, "template")),
			resp: jsonBody("Rendered text", schemaObj(map[string]any{
				"ok": tBool(), "result": tString(), "problems": tArray(), "error": tString(), "line": tInteger(), "column": tInteger(),
			}))}},
		// The FEEL assistant (ADR-0445): a conversation that writes an
		// expression, asked of the agent Worker an operator configured (ADR-0255), and
		// checked by this engine before the author sees it. Nothing is stored — the
		// expression goes to the assistant's editor, and from there to whatever field
		// the author copies or applies it to.
		{"GET", "/api/v1/feel/generate/workers", s.feelGen.HandleCapability, apiOp{
			summary: "Report whether an AI Worker is configured to write FEEL expressions, and which ones may be named — what the FEEL assistant asks before it offers its chat",
			tag:     "FEEL", role: RoleModeler, resp: jsonBody("Assistant capability", tObject())}},
		{"POST", "/api/v1/feel/generate", s.feelGen.HandleGenerate, apiOp{
			summary: "Answer the author's last message in a conversation with a FEEL expression, an explanation and an example, after compiling and evaluating it with this engine and letting the model correct what failed. Nothing is stored",
			tag:     "FEEL", role: RoleModeler,
			req: jsonBody("The conversation and the assistant's editor", schemaObj(map[string]any{
				"messages": tArray(), "expression": tString(), "variables": tObject(), "target": tString(),
				"worker": tString(), "model": tString(),
			}, "messages")),
			resp: jsonBody("A checked proposal", schemaObj(map[string]any{
				"expression": tString(), "explanation": tString(), "variables": tObject(),
				"check": tObject(), "reply": tString(), "attempts": tInteger(), "warning": tString(),
				"worker": tString(), "model": tString(),
			}))}},
		{"POST", "/api/v1/scripts/run", s.handleRunScript, apiOp{
			summary: "Run a script task against sample variables (admin-only when auth is on)", tag: "Scripts", role: RoleAdmin,
			req: jsonBody("Language, source, and sample variables", schemaObj(map[string]any{
				"language": tString(), "source": tString(), "variables": tObject(),
			}, "language", "source")),
			resp: jsonBody("Run result; errorCode is the code the script gave its error, when it gave one", schemaObj(map[string]any{
				"ok": tBool(), "result": tObject(), "error": tString(), "errorCode": tString(),
			}))}},

		{"POST", "/api/v1/deployments", s.handleDeploy, apiOp{
			summary: "Deploy a BPMN model into an application: ?projectId= names it; without it the model inherits the application of the draft with its process id, else of the process's earlier versions, and a model with none of the three is refused with 400 (ADR-0544). The response carries warnings for references that will not resolve at runtime (an unconfigured worker)", tag: "Deployments", role: RoleModeler,
			req: xmlBody("BPMN 2.0 XML"),
			resp: jsonBody("Deployed processes", schemaObj(map[string]any{
				"key": tInteger(), "processId": tString(), "version": tInteger(), "deployments": tArray(),
			}))}},
		{"POST", "/api/v1/validate", s.handleValidate, apiOp{
			summary: "Validate a BPMN model without deploying — a dry-run compile returning structured problems (errors and warnings) and the engine version, for the Modeler's Problems panel (ADR-0026). Pass ?applicationId= to also resolve each data object's itemSubjectRef against that application's information model and check its member writes and read order (ADR-0230)", tag: "Deployments", role: RoleModeler,
			req: xmlBody("BPMN 2.0 XML"),
			resp: jsonBody("Validation problems and the engine version that produced them", schemaObj(map[string]any{
				"version": tString(), "problems": tArray(),
			}))}},
		{"POST", "/api/v1/layout", s.handleLayout, apiOp{
			summary: "Regenerate a BPMN model's diagram layout — discards any existing diagram interchange and returns the model with a freshly generated left-to-right layout, backing the Modeler's Auto-layout button. A pure transform: nothing is compiled, deployed, or stored.", tag: "Deployments", role: RoleModeler,
			req:  xmlBody("BPMN 2.0 XML"),
			resp: xmlBody("BPMN 2.0 XML with regenerated diagram interchange")}},

		{"GET", "/api/v1/processes", s.handleListProcesses, apiOp{
			summary: "List deployed processes", tag: "Processes", role: roleAny, resp: jsonBody("Processes", tArray())}},
		{"GET", "/api/v1/processes/{key}/xml", s.handleProcessXML, apiOp{
			summary: "Fetch a deployed process's BPMN XML", tag: "Processes", role: roleAny,
			resp: xmlBody("BPMN 2.0 XML")}},
		{"PUT", "/api/v1/processes/{key}/diagram", s.handleUpdateProcessDiagram, apiOp{
			summary: "Save a deployed definition's diagram without redeploying it — the submitted model's diagram interchange replaces the stored one and nothing else about the definition changes: same key, same version, same compiled process, same running instances. The submitted model must be the deployed one (409 if its semantic content differs); a collaboration's pools are all updated together. Layout is presentation, so the adjusted picture is what every view of that definition draws from then on, finished instances included.", tag: "Processes", role: RoleModeler,
			req: xmlBody("BPMN 2.0 XML: the deployed model with its diagram adjusted"),
			resp: jsonBody("The key, the definitions updated, and when", schemaObj(map[string]any{
				"key": tInteger(), "updated": tArray(), "diagramUpdatedAt": tInteger(),
			}))}},
		// Filing a deployment under an application, after the fact (ADR-0034). A
		// deployment's project id was stamped once at deploy time and nothing could
		// change it afterwards, so a definition deployed through the raw API — or
		// before its application existed — stayed Ungrouped with a redeploy, and a
		// version bump, the only way out.
		{"PATCH", "/api/v1/processes/{key}", s.handleMoveProcess, apiOp{
			summary: "File a deployed process under another application (an empty projectId is refused: every process belongs to an application, ADR-0544). Metadata only: the version, the model and everything running are untouched. Every version of the definition moves, and so do the other pools of a collaboration, because they are one drawing",
			tag:     "Processes", role: RoleModeler,
			req:  jsonBody("Move", tObject()),
			resp: jsonBody("What moved", tObject())}},
		{"DELETE", "/api/v1/processes/{key}", s.handleDeleteProcess, apiOp{
			summary: "Delete a deployment. Refused while it has running instances, while an order line could still start it, or while the current catalogue release binds it (ADR-0427) — unless ?force=true, which cancels its running instances (that needs the operator or admin role) and removes it anyway; a protected system process is never deleted (ADR-0468)", tag: "Processes", role: RoleModeler,
			status: http.StatusNoContent}},
		{"GET", "/api/v1/processes/{key}/runtime", s.handleProcessRuntime, apiOp{
			summary: "Read a process's live runtime state", tag: "Processes", role: roleAny, resp: jsonBody("Runtime state", tObject())}},
		{"GET", "/api/v1/processes/{key}/statistics", s.handleProcessStatistics, apiOp{
			summary: "Read how a process's elements and sequence flows were used over a window, and where the time went: for every element and flow of the model (zeroes included) how many tokens arrived, and for every element how long its instances took — activation to completion, and for a task split at the moment it was claimed or leased into waiting and working — as count, mean, median, 90th percentile, maximum and total in milliseconds; and the instances started, finished and running. ?from= and ?to= are RFC 3339 moments or unix nanoseconds (default: the beginning of retained history, and now). The fold reads at most a bounded number of instances, newest first, and says so with truncated; a result is shared for a minute per definition and window, so to — the moment it was folded — may be up to a minute old (ADR-0496)", tag: "Processes", role: roleAny,
			resp: jsonBody("Statistics", schemaObj(map[string]any{
				"from": tInteger(), "to": tInteger(), "instances": tObject(), "elements": tArray(), "flows": tArray(),
				"scanned": tInteger(), "truncated": tBool(),
			}))}},
		{"GET", "/api/v1/processes/{key}/runtime/counts", s.handleProcessRuntimeCounts, apiOp{
			summary: "Read the counts of a process's live runtime state and nothing else: instances live and finished, and tokens live, passed, cancelled and parked behind an incident on each element — the same numbers as the runtime state, without its incident details and for the whole definition only (?instance= is refused). It is what a system that shows the process elsewhere reads, and all the diagrams scope reaches (ADR-0493)", tag: "Processes", role: roleAny,
			resp: jsonBody("Runtime counts", schemaObj(map[string]any{
				"instances": tInteger(), "finished": tInteger(), "tokens": tInteger(), "elements": tArray(),
				"incidentTotal": tInteger(), "incidentCountsExact": tBool(),
			}))}},
		{"GET", "/api/v1/processes/{key}/versions", s.handleProcessVersions, apiOp{
			summary: "Read what every deployed version of a definition's process still holds: for each version, newest first, its key, number, version tag, deploy time and active flag, and how many of its instances are running, how many have finished and how many tokens are parked behind an incident. A version with nothing in it is listed with zeroes. The cost is the number of versions, not of instances: the instance counts are maintained counters, the incident counts one shared reading of the incident family (incidentCountsExact false when it could not be taken)", tag: "Processes", role: roleAny,
			resp: jsonBody("Versions and their counts", schemaObj(map[string]any{
				"processId": tString(), "incidentCountsExact": tBool(), "versions": tArray(),
			}))}},
		{"PUT", "/api/v1/processes/{key}/active", s.handleSetProcessActive, apiOp{
			summary: "Activate or deactivate a deployed process (a deactivated process stays deployed but does not auto-start new instances from its timer/message/signal start events)", tag: "Processes", role: RoleOperator,
			req:  jsonBody("Active flag", schemaObj(map[string]any{"active": tBool()})),
			resp: jsonBody("The key and its new active state", tObject())}},
		{"GET", "/api/v1/call-activities", s.handleCallActivities, apiOp{
			summary: "List every call activity across deployed processes with its per-server resolution status", tag: "Processes", role: roleAny, resp: jsonBody("Call activities", tArray())}},
		{"PUT", "/api/v1/call-activities/overrides/{processId}", s.handleSetCallOverride, apiOp{
			summary: "Set a per-server call-activity target override (redirect/pin/disable) for a called process id", tag: "Processes", role: RoleAdmin,
			req: jsonBody("Override", tObject()), resp: jsonBody("Stored override", tObject())}},
		{"DELETE", "/api/v1/call-activities/overrides/{processId}", s.handleDeleteCallOverride, apiOp{
			summary: "Clear a called process id's per-server target override", tag: "Processes", role: RoleAdmin, status: http.StatusNoContent}},
		{"GET", "/api/v1/collaborations/{key}/runtime", s.handleCollaborationRuntime, apiOp{
			summary: "Read a collaboration's live runtime state", tag: "Collaborations", role: roleAny, resp: jsonBody("Runtime state", tObject())}},

		{"POST", "/api/v1/instances", s.handleCreateInstanceByProcessID, apiOp{
			summary: "Start the newest deployed version of a process by its BPMN process id — the way a model addresses another process, which knows an id and must not pin a version (a definition key pins one; use the route below for that)", tag: "Instances", role: RoleOperator,
			req: jsonBody("Process id and initial variables", schemaObj(map[string]any{
				"processId": tString(), "variables": tObject(),
			}, "processId")),
			resp: jsonBody("Created instance", tObject())}},
		{"POST", "/api/v1/processes/{key}/instances", s.handleCreateInstance, apiOp{
			summary: "Start a process instance; a declared start variable the body leaves out takes its default (ADR-0455)", tag: "Instances", role: RoleOperator,
			req:  jsonBody("Initial variables", schemaObj(map[string]any{"variables": tObject()})),
			resp: jsonBody("Created instance", tObject())}},
		{"POST", "/api/v1/processes/{processId}/triggers/{message}", s.handleTrigger, apiOp{
			summary: "Start the newest deployed version of a process at one of its message start events, idempotently per sender and trigger id (ADR-0425); 201 with the instance, 200 with the first instance for a repeated trigger, 404 for an unknown process or start event, 409 when refused (a catalogue product's operation, a singleton already running, a deactivated process)", tag: "Instances", role: RoleOperator,
			req: jsonBody("The trigger", schemaObj(map[string]any{
				"triggerId": tString(), "source": tString(), "variables": tObject(),
			}, "triggerId")),
			resp: jsonBody("The instance that answers", tObject())}},
		{"POST", "/api/v1/processes/{key}/instances-from-csv", s.handleCreateInstanceFromCSV, apiOp{
			summary: "Start a process instance from an uploaded CSV — multipart file + JSON column layout; seeds rows/rowCount/fileName as start variables (ADR-0084)", tag: "Instances", role: RoleOperator,
			req: &bodySpec{mediaType: "multipart/form-data", desc: "CSV file and a JSON column layout", schema: schemaObj(map[string]any{
				"file":   map[string]any{"type": "string", "format": "binary"},
				"config": tString(),
			}, "file", "config")},
			resp: jsonBody("Created instance with parsed row count", tObject())}},
		{"GET", "/api/v1/instances", s.handleListInstances, apiOp{
			summary: "List active and finished instances — capped per call (?limit=, default 1000, max 10000); ?process=<key> narrows to one definition and reads its index (cost is the page, not the store); ?state=active|finished returns one half (all = both, the default); ?before=<cursor> pages it (requires ?process=); ?element=<bpmn element id> narrows to the instances whose token is sitting on that element right now, read from its own index (requires ?process=, and lists live instances only — a finished one holds no token); ?values=preview cuts every variable value longer than 512 bytes to its beginning and marks it {truncated, size, lines | shape, count} (values=full, the default, returns them whole). Answers {items, total, totalExact, truncated, nextCursor}: total is exact wherever a maintained counter knows it (one definition's halves, the engine's live total) and a floor otherwise", tag: "Instances", role: RoleOperator, resp: jsonBody("Instances", tPage())}},
		// The document store (ADR-0543): a file a
		// process receives is kept here once and a variable holds a reference to it.
		// Every signed-in identity, because the one uploading is whoever completes a task
		// with a file field; who may *read* a document is decided per document — its
		// uploader, or whoever may read an instance it entered (ADR-0275).
		{"POST", "/api/v1/documents", s.handleUploadDocument, apiOp{
			summary: "Upload one document — the raw request body is the file, ?name= its file name, Content-Type the type claimed; at most limits.Document (35 MiB by default). Answers the reference a variable holds: {$document, name, contentType (detected), size, sha256}. The document is pending, readable by its uploader only, until a variable naming it enters an instance; unused, it is removed after its time to live (24 h by default)", tag: "Documents", role: roleAny, status: http.StatusCreated,
			req:  &bodySpec{mediaType: "application/octet-stream", desc: "The file's bytes", schema: map[string]any{"type": "string", "format": "binary"}},
			resp: jsonBody("Document reference", tObject())}},
		{"GET", "/api/v1/documents/{id}", s.handleDownloadDocument, apiOp{
			summary: "Download a document under its detected type — 404 for an id that does not exist or that the caller may not read (its uploader, or whoever may read an instance it entered); 410 when the reference survived and the bytes did not (a restore from a snapshot taken without documents). A type a browser would run as a page is sent as an attachment; ?download=1 asks for one", tag: "Documents", role: roleAny,
			resp: &bodySpec{mediaType: "application/octet-stream", desc: "The document's bytes", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"POST", "/api/v1/jobs/{key}/documents/{id}", s.handleJobDocument, apiOp{
			summary: "Read, as the lease-holding worker, a document the job's instance was given — the bytes, under the detected type, with the file name in X-Atlas-Document-Name. Answers only for a document bound to the root of the job's instance and only while the caller holds the job's current lease; 404 for anything else, 410 when the bytes are gone (ADR-0543)", tag: "Documents", role: RoleOperator,
			req: jsonBody("The holding worker id and the lease token its activation returned", schemaObj(map[string]any{
				"worker": tString(), "leaseToken": tInteger(),
			}, "worker", "leaseToken")),
			resp: &bodySpec{mediaType: "application/octet-stream", desc: "The document's bytes", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"GET", "/api/v1/documents/{id}/meta", s.handleDocumentMeta, apiOp{
			summary: "A document's reference and state without its bytes — {reference, state (pending|bound), createdAt, backend, available}; the same access rule as the download", tag: "Documents", role: roleAny,
			resp: jsonBody("Document metadata", tObject())}},
		{"GET", "/api/v1/instances/summary", s.handleInstancesSummary, apiOp{
			summary: "Per-definition instance counts (active/completed) — lean count-only scan for the operations overview", tag: "Instances", role: RoleOperator, resp: jsonBody("Instance summary", tArray())}},
		{"GET", "/api/v1/instances/search", s.handleSearchInstances, apiOp{
			summary: "Find instances by key or variable content — ?q= a bare instance key (point read, live or finished), or name=value (name exact), or a term matched over variable names and values; a term is matched whole, with * for any run of characters and ? for exactly one, and \\* or \\? for those characters literally; ?process=<key> narrows the search to one definition and reads its index instead of every instance — and for a variable that definition declares atlas:searchable, the value index answers it; ?values=preview cuts long variable values as the instance list does (an archived row stays whole)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Matching instances", tPage())}},
		// Every signed-in identity, not the operator role the rest of this group carries:
		// a task form is prefilled from the variables of the instance the task belongs to,
		// so a role narrower than "signed in" would hand a task worker an empty form. The
		// role is not the whole gate — the handler asks the *other* axis, may you see this
		// instance and how much of it (instancescope.go, ADR-0275).
		{"GET", "/api/v1/instances/{key}/variables", s.handleInstanceVariables, apiOp{
			summary: "Read a process instance's variables as a typed JSON object — scoped to the caller: everything for an operator, an admin, or a member of the project the definition was deployed from; for somebody holding a user task on the instance, only the fields that task's form asks for; 404 for anyone else",
			tag:     "Instances", role: roleAny,
			resp: jsonBody("Instance variables", tObject())}},
		{"POST", "/api/v1/instances/{key}/variables", s.handleSetInstanceVariables, apiOp{
			summary: "Set or overwrite variables on a running instance — an operator correction to live process state (admin-only when auth is on); optional scopeKey targets a subprocess local scope; does not re-evaluate already-passed gateways", tag: "Instances", role: RoleAdmin,
			req: jsonBody("Variables to set, and an optional target scope", schemaObj(map[string]any{
				"variables": tObject(), "scopeKey": tInteger(),
			}, "variables")),
			resp: jsonBody("Set result", schemaObj(map[string]any{
				"instanceKey": tInteger(), "variablesSet": tInteger(),
			}))}},
		{"GET", "/api/v1/instances/{key}/variable-audit", s.handleInstanceVariableAudit, apiOp{
			summary: "Read the external variable overrides a process instance received — the \"who changed it\" audit trail, each with actor, scope, variable name, and typed new value (ADR-0098)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Variable overrides", tArray())}},
		{"GET", "/api/v1/instances/{key}/data-objects", s.handleInstanceDataObjects, apiOp{
			summary: "Read a process instance's data objects — each with its name, data state, typed value, declared class (itemSubjectRef), collection flag, and the trail of every state it passed through with the element that wrote it", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Instance data objects", tArray())}},
		{"GET", "/api/v1/instances/{key}/object-graph", s.handleInstanceObjectGraph, apiOp{
			summary: "Derive a process instance's object diagram — its data objects as UML object nodes with their attributes and business keys, linked by containment and by matching business keys, plus the references this instance cannot resolve (ADR-0230)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Object graph", tObject())}},
		{"GET", "/api/v1/instances/{key}/lifecycle", s.handleInstanceLifecycle, apiOp{
			summary: "Read a process instance's data objects against the lifecycles their classes declare — the declared state machine with the states this instance has been through, the moves it made and the element that made each, plus the states and moves the model does not account for (ADR-0259)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Instance lifecycles", tArray())}},
		{"GET", "/api/v1/instances/{key}/timeline", s.handleInstanceTimeline, apiOp{
			summary: "Read a process instance's step-by-step replay timeline — each step's variables carry an actor when the value was set by an external operator override (ADR-0098)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Instance timeline", tObject())}},
		{"GET", "/api/v1/instances/{key}/outline", s.miHistory.HandleOutline, apiOp{
			summary: "Page through a process instance's step history without the steps inside multi-instance iterations — each element activation and end in the order it happened, a multi-instance body execution as one activation and one end — so a client can draw the history of an instance whose full timeline is too large to load. Query limit (1-200, default 100) and cursor. 409 history_unavailable while this installation's outline is not verified complete (ADR-0517)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Instance outline page", tObject())}},
		{"GET", "/api/v1/instances/{key}/multi-instances", s.miHistory.HandleBodies, apiOp{
			summary: "List a process instance's multi-instance body executions — each concrete activation of a multi-instance activity, never merged by BPMN element, with its mode, lifecycle state and iteration counters (seeded, active, completed, terminated, historical incidents). Bounded and cursor-paged: query limit (1-200, default 100), cursor, parentIteration (the iteration whose nested bodies to list; omitted lists the bodies no iteration encloses). 409 history_unavailable while this installation's history index is not verified complete (ADR-0517)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Multi-instance body executions", tObject())}},
		{"GET", "/api/v1/instances/{key}/multi-instances/{bodyKey}", s.miHistory.HandleBody, apiOp{
			summary: "Read one multi-instance body execution with its iteration counters and its currently open incidents, verified against the current incident table within a bounded number of reads (ADR-0517)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Multi-instance body execution", tObject())}},
		{"GET", "/api/v1/instances/{key}/multi-instances/{bodyKey}/iterations", s.miHistory.HandleIterations, apiOp{
			summary: "Page through the iterations of one multi-instance body execution in loopCounter order, by indexed seeks whose cost does not grow with the iteration count: query limit (1-200, default 100), cursor (opaque, signed, bound to the instance, body and filters, with a frozen high-water position), state (active, completed, terminated), incidents=true (iterations that had an incident), iteration (exact iteration number), from (start at an iteration number), elementInstanceKey (exact lookup). A state-filtered cursor answers 409 cursor_stale once the body changed (ADR-0517)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Iterations page", tObject())}},
		{"GET", "/api/v1/instances/{key}/multi-instances/{bodyKey}/iterations/{iterationKey}", s.miHistory.HandleIteration, apiOp{
			summary: "Read one multi-instance iteration: its iteration number, lifecycle state and log positions, the incidents attributed to it (open, resolved, superseded, or cleared because its element ended) and the multi-instance bodies nested in it (ADR-0517)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Iteration detail", tObject())}},
		{"GET", "/api/v1/instances/{key}/multi-instances/{bodyKey}/iterations/{iterationKey}/steps", s.miHistory.HandleIterationSteps, apiOp{
			summary: "Page through the replay window of one multi-instance iteration — its own activation, every element that ran inside it (a nested multi-instance body as one step) and its end, in the order they happened — without reading the rest of the instance. Query limit (1-200, default 100) and cursor. 409 history_unavailable while this installation's iteration steps are not verified complete (ADR-0517)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Iteration steps page", tObject())}},
		{"GET", "/api/v1/instances/{key}/multi-instances/{bodyKey}/iterations/{iterationKey}/variables", s.miHistory.HandleIterationVariables, apiOp{
			summary: "Read one multi-instance iteration's variables as they stood at a log position (query at, required) — a step of its replay window: the iteration's own scope and every scope running inside it then, each folded to the latest change per name at or before that position, rendered as the instance's other variable views render them. The body's and the instance's scopes are not included. Bounded per scope and per value (truncated flags) (ADR-0517)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Iteration variables at a step", tObject())}},
		{"GET", "/api/v1/instances/{key}/decisions", s.handleInstanceDecisions, apiOp{
			summary: "Read the DMN decision evaluations a process instance made — each with its inputs, outputs, and trace", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Decision evaluations", tArray())}},
		{"GET", "/api/v1/instances/{key}/agent-runs", s.handleInstanceAgentRuns, apiOp{
			summary: "Read what a process instance's agents did, in the order it happened: every call to a language model (an ai task's one call, or a round of an agent-driven ad-hoc subprocess) with the element, the round, the model that answered, why it stopped, the tokens it read and wrote (inputTokens counts everything read, cached or not; the two cache figures are parts of it), the element's running totals, the tools the round called, and whether the call reached its maxIterations or tokenBudget — and, as kind \"toolResult\", what each tool an agent called returned, with the call id it answers. The token counts and the texts are the worker's account; the element, the round, the totals and the bound are stated by the engine. Texts of a process that declares personal data are stored enciphered under the data subject's key and read back as text \"erased\" once that key is destroyed, or \"withheld\" when they could not be enciphered (ADR-0117, ADR-0314)", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Agent runs", tArray())}},
		{"GET", "/api/v1/instances/{key}/decisions/{at}/graph", s.handleInstanceDecisionGraph, apiOp{
			summary: "Read one decision evaluation with the requirements graph of the model it ran against — the decision drawn as the case saw it, for the Operations viewers' decision modal", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Decision evaluation and graph", tObject())}},
		{"GET", "/api/v1/instances/{key}/jobs", s.handleListInstanceJobs, apiOp{
			summary: "List the activatable jobs an instance is parked on (any type) — the read side of POST /jobs/{key}/complete", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Activatable jobs", tArray())}},
		{"POST", "/api/v1/decision-deployments", s.handleDeployDecision, apiOp{
			summary: "Deploy one DMN model as a decision deployment — the counterpart of POST /api/v1/deployments for a single diagram, through the same durable path a publish uses (ADR-0322). Body: the DMN XML. ?projectId= files it under an application and is required (ADR-0544), ?artifactId= and ?modelRef= record where it was authored", tag: "Decisions", role: RoleModeler,
			req:  xmlBody("DMN XML"),
			resp: jsonBody("The deployment key and the version each of its decisions is now at", tObject())}},
		// roleAny, like GET /api/v1/processes, which it is the decision counterpart of
		// and which exposes the same class of fact (a key, a version, when and by whom
		// it was deployed). The decision editor reads it to show the version a decision
		// is deployed at, and a modeler is not an operator (ADR-0209 roles are flat).
		{"GET", "/api/v1/decision-deployments", s.handleListDecisionDeployments, apiOp{
			summary: "List the DMN decisions deployed as runtime artifacts — one row per decision and version, with the application, model and checksum each came from; ?applicationId= narrows to one application and ?decisionId= to one decision's version history", tag: "Decisions", role: roleAny,
			resp: jsonBody("Deployed decision definitions", tArray())}},
		// roleAny, like GET /api/v1/processes/{key}/xml, which is its BPMN counterpart
		// and exposes strictly more: a deployed process model carries its scripts, its
		// FEEL conditions, its worker types and its connector configuration. A process
		// document reads this to show the rules behind a business rule task whose
		// decision has no model, and a modeler is not an operator (ADR-0209).
		{"GET", "/api/v1/decision-deployments/{key}/xml", s.handleDecisionDeploymentXML, apiOp{
			summary: "Fetch a deployed decision's DMN XML — the exact source the runtime registry was built from, not the model file as it stands now", tag: "Decisions", role: roleAny,
			resp: xmlBody("DMN XML")}},
		{"DELETE", "/api/v1/decision-deployments/{key}", s.handleDeleteDecisionDeployment, apiOp{
			summary: "Remove a decision deployment. Refused with 409 while a deployed process definition is pinned to it — pins survive an instance ending, so a live count is not the test — and while it is the current version of a decision that has older versions still deployed (ADR-0336). Deleting one that is already gone succeeds",
			tag:     "Decisions", role: RoleModeler, status: http.StatusNoContent}},
		{"POST", "/api/v1/decisions/evaluate", s.handleTryDecision, apiOp{
			summary: "Try a DMN model against sample inputs and get the temis trace back — what a decision returns and which rules fired, for the model in the request rather than anything deployed. Nothing is stored, keyed, or registered, and the DMN registry is untouched. With no decisionId it only describes what the model offers and its inputs. A model that does not compile comes back 200 with ok:false (ADR-0326)", tag: "Decisions", role: RoleModeler,
			req: jsonBody("The model to try, the decision to run, and its inputs", schemaObj(map[string]any{
				"xml": tString(), "decisionId": tString(), "inputs": tObject(),
			}, "xml")),
			resp: jsonBody("What the model offers and, when a decision was named, what it produced", tObject())}},
		{"GET", "/api/v1/decisions/deployed", s.handleDeployedDecisions, apiOp{
			summary: "List deployed and evaluated DMN decisions, one row per decision, with the processes that use it and its evaluation usage", tag: "Decisions", role: RoleOperator,
			resp: jsonBody("Deployed decisions", tArray())}},
		{"GET", "/api/v1/decisions/{id}/binding", s.handleDecisionBinding, apiOp{
			summary: "Which model a business rule task's binding resolves the decision to, with that model's requirements graph and logic. For a draft's task pass ?binding= (latest, version, deployment) and ?version=, and it is resolved as a deploy now and the worker would: a version to its decision deployment, latest to the newest decision deployment or else the stored model a deploy would bundle. For a deployed definition's task pass ?processKey= and ?elementId=, and it is resolved by the worker's own resolution against the definition's pins and bundle (ADR-0556)",
			tag:     "Decisions", role: RoleModeler, resp: jsonBody("The resolved model", tObject())}},
		{"GET", "/api/v1/decisions/{id}/evaluations", s.handleDecisionEvaluations, apiOp{
			summary: "List every retained evaluation of one decision — its inputs, outputs, and trace — newest first, for drilling into a decision's instances", tag: "Decisions", role: RoleOperator,
			resp: jsonBody("Decision evaluations", tArray())}},
		{"POST", "/api/v1/instances/{key}/migrate/plan", s.handleMigrationPlan, apiOp{
			summary: "Answer what migrating this instance to another version of its process would do — the derived element mapping and every reason it would be refused, where the instance stands (at: the element ids it has live element instances on), and what the target version changes against the instance's (changes and counts, as GET /api/v1/processes/{key}/comparison lists them) — writing nothing (admin-only when auth is on, ADR-0162, ADR-0530)", tag: "Instances", role: RoleAdmin,
			req: jsonBody("Target version, optional element-id overrides, and optional fork resume points", schemaObj(map[string]any{
				"targetProcessDefKey": tInteger(), "mapping": tArray(), "resume": tArray(),
			}, "targetProcessDefKey")),
			resp: jsonBody("Migration plan", tObject())}},
		{"POST", "/api/v1/instances/{key}/migrate", s.handleMigrateInstance, apiOp{
			summary: "Rebind a running instance to another version of its process, preserving its variables, jobs and history; refused with 409 and the same plan when the mapping does not hold. A reason is required and recorded as an operator action (admin-only when auth is on, ADR-0162)", tag: "Instances", role: RoleAdmin,
			req: jsonBody("Target version, reason, and optional element-id overrides", schemaObj(map[string]any{
				"targetProcessDefKey": tInteger(), "reason": tString(), "mapping": tArray(),
			}, "targetProcessDefKey", "reason")),
			resp: jsonBody("Migration result", tObject())}},
		{"POST", "/api/v1/instances/{key}/migrate/fork", s.handleForkInstance, apiOp{
			summary: "Continue a running instance in a NEW instance of another version: the instance is ended where it is, the successor starts at the resume elements named (or proposed from where its tokens are), carrying its variables and data objects, and each record names the other. In-flight jobs and tasks end with the predecessor. Refused with 409 and the same plan when it does not hold; a reason is required (admin-only when auth is on, ADR-0389)", tag: "Instances", role: RoleAdmin,
			req: jsonBody("Target version, reason, and the element ids to resume at", schemaObj(map[string]any{
				"targetProcessDefKey": tInteger(), "reason": tString(), "resume": tArray(),
			}, "targetProcessDefKey", "reason")),
			resp: jsonBody("Fork result", tObject())}},
		{"POST", "/api/v1/processes/{key}/migrate-instances", s.handleMigrateInstancesOfProcess, apiOp{
			summary: "Migrate a bounded batch of a definition's running instances to another version, oldest first (?limit=, default 500, max 5000); each instance is its own event, so a refusal does not roll back the rest. Repeat while the response reports remaining=true, passing its nextCursor as ?after= — a refused instance stays on the version, and without the cursor the next call would select it again (ADR-0162)", tag: "Instances", role: RoleAdmin,
			req: jsonBody("Target version, reason, and optional element-id overrides", schemaObj(map[string]any{
				"targetProcessDefKey": tInteger(), "reason": tString(), "mapping": tArray(),
			}, "targetProcessDefKey", "reason")),
			resp: jsonBody("Bulk migration result", tObject())}},
		{"POST", "/api/v1/processes/{key}/reindex-instances", s.handleReindexInstancesOfProcess, apiOp{
			summary: "Bring a bounded batch of a definition's running instances back in line with what it declares atlas:searchable, oldest first (?limit=, default 500, max 5000); repeat while the response reports remaining=true, passing its nextCursor as ?after= — a repaired instance stays on the version, and without the cursor the next call would select the same page again. Needed only for instances migrated onto a version whose declaration differs from the one that wrote their values (ADR-0244)", tag: "Instances", role: RoleAdmin,
			resp: jsonBody("Reindex result", tObject())}},
		{"DELETE", "/api/v1/instances/{key}", s.handleCancelInstance, apiOp{
			summary: "Cancel a running instance", tag: "Instances", role: RoleOperator, resp: jsonBody("Cancellation result", tObject())}},
		{"POST", "/api/v1/processes/{key}/cancel-instances", s.handleCancelInstancesOfProcess, apiOp{
			summary: "Cancel a bounded batch of a definition's running instances (?limit=, default 5000, max 50000); repeat while the response reports remaining=true", tag: "Instances", role: RoleOperator,
			resp: jsonBody("Bulk cancellation result", tObject())}},
		// Deleting a version's finished instances for good, on an administrator's request
		// (ADR-0486): the preview, then the delete in
		// bounded batches. Refused on a server started with --instance-purge=false.
		{"GET", "/api/v1/processes/{key}/history-purge", s.handleHistoryPurgePreview, apiOp{
			summary: "What deleting this version's finished instances for good would consider: how many finished before the cut-off `?before=` (RFC 3339 or unix nanoseconds, default now; the answer repeats the moment it used), how many are running and stay, the gate a purge waits on (`exporter`: only what OpenSearch already holds; `durable`: no exporter runs), what the version declares as atlas:historyTtl and the server-wide retention age, whether this server allows the purge (`enabled`) and what `confirm` must repeat. Counts index keys and changes nothing. The purge does not free disk by itself: the WAL keeps every event until compaction removes it (POST /api/v1/checkpoints?compact=true)", tag: "Instances", role: RoleAdmin,
			resp: jsonBody("The purge plan", tObject())}},
		{"POST", "/api/v1/processes/{key}/history-purge", s.handleHistoryPurge, apiOp{
			summary: "Delete one bounded batch of this version's finished instances for good — those that finished before `?before=` (default now), newest first, at most `?limit=` (default 1000, max 5000). Each is the durable purge event history retention uses, so recovery replays it; an instance whose events are not yet exported is passed over and counted in `held`. Repeat while `remaining` is true, passing `nextCursor` as `?after=`. Running instances are never touched. Permanent and meant for a development or test installation: refused with 403 on a server started with --instance-purge=false (ATLAS_INSTANCE_PURGE=false), and with 400 unless `?confirm=` repeats the process id", tag: "Instances", role: RoleAdmin,
			resp: jsonBody("The batch carried out", tObject())}},
		{"POST", "/api/v1/instances/terminate", s.handleTerminateInstances, apiOp{
			summary: "Terminate a selected set of running instances — body {keys:[…]} for an explicit selection, or {processDefKey, q?, limit?} to terminate a definition's matching instances (repeat while remaining=true)", tag: "Instances", role: RoleOperator,
			req:  jsonBody("Selection", schemaObj(map[string]any{"keys": tArray(), "processDefKey": tInteger(), "q": tString(), "limit": tInteger()})),
			resp: jsonBody("Termination result", tObject())}},

		{"POST", "/api/v1/messages", s.handlePublishMessage, apiOp{
			summary: "Publish a message for correlation. With timeToLiveMs a message nothing waits for yet is kept that long, and the first subscription that opens on its name and key receives it; messageId makes a retry a no-op while it lives (ADR-0370). 400 for a timeToLiveMs past --message-ttl-max or a messageId without one; 422 for a variable any deployed process declares personal on a message that may be kept. A message a catalogue product's action starts or waits at is refused with 409 naming the product and the action: the order sends it, through its start act, a return or the action (ADR-0429)", tag: "Messages", role: RoleOperator,
			req: jsonBody("Message", schemaObj(map[string]any{
				"name": tString(), "correlationKey": tString(), "variables": tObject(),
				"timeToLiveMs": tInteger(), "messageId": tString(),
			}, "name")),
			resp: jsonBody("Publish result", tObject())}},

		{"GET", "/api/v1/messages/buffered", s.handleBufferedMessages, apiOp{
			summary: "The messages waiting in the buffer for a subscription that has not opened yet (ADR-0370): name, correlation key, id, when each was published and when it expires, and its payload. ?name= narrows to one message name and, with it, ?correlationKey= to one key; ?limit= bounds the page (default 100, at most 1000) and ?after= continues from nextCursor. total counts the whole buffer", tag: "Messages", role: RoleOperator,
			resp: jsonBody("Waiting messages", tObject())}},

		{"POST", "/api/v1/workers/{id}/restart", s.handleRestartWorker, apiOp{
			summary: "Restart a worker process this server supervises (ADR-0157); 409 when it supervises none", tag: "Incidents", role: RoleOperator,
			resp: jsonBody("The worker that is restarting", tObject())}},
		// The knowledge engine's reads (AKE10 PR 8, ADR-0589 §8). Offered only with
		// --knowledge; every one answers 503 knowledge_index_building until the index
		// is built.
		{"POST", "/api/v1/knowledge/query", s.handleKnowledgeQuery, apiOp{
			summary: "A structured walk over the knowledge graph (ADR-0589): start ids, typed steps, result kinds, validAt and a verification mode. Every level is authorized for the caller; what they may not see past becomes a restricted placeholder. 404 for a hidden or unknown start, 422 invalid_query or query_too_large, 503 with no body when authorization fails; a bound that ends the walk answers partial. With observed:true the answer adds the starmap's numbers for its processes, workers, decisions and calls and uses edges (ADR-0591 §2), or, clustered, each application's numbers summed over its processes", tag: knowledgeRouteTag, role: roleAny,
			req: jsonBody("The query", schemaObj(map[string]any{
				"start": tStrings(), "steps": tArray(), "result": tObject(), "time": tObject(),
				"verification": tString(), "bounds": tObject(), "observed": tBool(),
			}, "start", "steps")),
			resp: jsonBody("Reached nodes with the edge that reached each, restricted placeholders, visits, the estimate and partial", tObject())}},
		{"POST", "/api/v1/knowledge/projection", s.handleKnowledgeProjection, apiOp{
			summary: "The knowledge graph at one altitude, as the Atlas Graph view opens on it (ADR-0591 §1): the nodes of the chosen layers (derived, modeled, asserted; derived by default) and kinds, optionally scoped to applications, and the edges between them, with validAt and a verification mode. A node the caller may not see is left out and counted nowhere, and an edge is drawn only when its ends and its statement are visible. Above 400 visible nodes it answers clusters instead, one per application and one per kind of the nodes of no application, with each cluster's nodes by kind and the visible edges between them counted, and linked naming every node of no application an edge joins to applications, with those applications (ADR-draft-atlas-graph-estate-map). 422 invalid_projection, or projection_too_large when even the clusters are too many, naming the filters that narrow it; 503 with no body when authorization fails. With observed:true the answer adds the starmap's numbers for its processes, workers, decisions and calls and uses edges (ADR-0591 §2)", tag: knowledgeRouteTag, role: roleAny,
			req: jsonBody("The projection", schemaObj(map[string]any{
				"layers": tStrings(), "kinds": tStrings(), "applications": tStrings(), "time": tObject(), "verification": tString(),
				"observed": tBool(),
			})),
			resp: jsonBody("The drawn nodes and edges, or the clusters that stand for them", schemaObj(map[string]any{
				"nodes": tArray(), "edges": tArray(), "clustered": tBool(), "clusters": tArray(), "clusterEdges": tArray(), "linked": tArray(), "indexBuiltAt": tString(),
				"observed": tObject(),
			}, "nodes", "edges", "clustered", "clusters", "clusterEdges"))}},
		{"POST", "/api/v1/knowledge/cypher", s.handleKnowledgeCypher, apiOp{
			summary: "Atlas Graph Query (ADR-0592): a read-only openCypher subset over the knowledge graph as the caller may see it. A pattern through a hidden node or statement does not match, and counts, NOT EXISTS and OPTIONAL MATCH answer for the caller's view. parameters travel beside the text; validAt and verification set the time and the verification mode; observed:true allows the observed properties (live, completed, severity, taken) and adds the starmap's numbers for the answer's graph. The answer has columns, rows (nodes, relationships, paths and values), a graph of the distinct nodes and edges the rows hold, partial with the bound that ended a plain match, and the counts. 422 invalid_query with the line, column and refused feature; 422 query_too_large for a text beyond its bounds, or a query that aggregates, orders, negates or matches optionally and reached a bound; 503 with no body when authorization fails", tag: knowledgeRouteTag, role: roleAny,
			req: jsonBody("The query", schemaObj(map[string]any{
				"query": tString(), "parameters": tObject(), "validAt": tString(), "verification": tString(), "observed": tBool(),
			}, "query")),
			resp: jsonBody("Columns, rows and the graph they hold", schemaObj(map[string]any{
				"columns": tStrings(), "rows": tArray(), "graph": tObject(), "partial": tString(), "visits": tInteger(), "scanned": tInteger(),
				"indexBuiltAt": tString(), "observed": tObject(),
			}, "columns", "rows", "graph"))}},
		{"GET", "/api/v1/knowledge/schema", s.handleKnowledgeSchema, apiOp{
			summary: "The vocabulary of Atlas Graph Query (ADR-0592 §5): the node kinds and relationship kinds with their layers and the kinds a relationship joins, the properties a query reads, the observed properties and what carries them, the functions and the longest variable-length relationship. Derived from the catalogue", tag: knowledgeRouteTag, role: roleAny,
			resp: jsonBody("The schema", schemaObj(map[string]any{
				"nodeKinds": tArray(), "relationshipKinds": tArray(), "nodeProperties": tStrings(), "relationshipProperties": tStrings(),
				"observed": tObject(), "functions": tStrings(), "maxHops": tInteger(),
			}, "nodeKinds", "relationshipKinds"))}},
		{"GET", "/api/v1/knowledge/search", s.handleKnowledgeSearch, apiOp{
			summary: "Find knowledge-graph nodes by a name or identity token prefix (?q=), or by a canonical id prefix when q has a colon; ?kind= keeps one node kind, ?limit= bounds the hits (default 20, at most 100). Hidden nodes are neither returned nor counted", tag: knowledgeRouteTag, role: roleAny,
			resp: jsonBody("The visible hits", schemaObj(map[string]any{"hits": tArray()}, "hits"))}},
		{"GET", "/api/v1/knowledge/assertions/{id}", s.handleKnowledgeAssertion, apiOp{
			summary: "One knowledge statement (U5): the record with its provenance and verification, the statements it replaced and the one that replaced it, its source and its verification history with the deciding process instance. A literal is marked as content. A personal-data value names its dataSubject; once that person's data is erased, the statement reads erased:true with no literal. A statement retention or an erasure purged reads purged:true: who wrote it, when, about what and its history, and no longer what it said. 404 for a hidden or unknown statement", tag: knowledgeRouteTag, role: roleAny,
			resp: jsonBody("The statement", tObject())}},
		{"POST", "/api/v1/knowledge/assertions", s.handleKnowledgeAssert, apiOp{
			summary: "Assert a knowledge statement as a person (AKE6 §5): validated against the ontology, filed into a container you may edit (the subject's application by default, else your own ungrouped scope), about ends you may see. It starts unverified. Who wrote it and how come from your sign-in: a payload naming them is refused (422 forged_provenance) and audited. Agents propose instead (403 agents_only_propose). An Idempotency-Key header, scoped to you, makes a retry answer the first write (200); the same key for a different statement is 409 write_conflict. Unstated validFrom and validTo are open. A predicate the ontology declares personal data needs dataSubject, the id the person's data is erased by, and no other may name one (422): its value is enciphered under that person's key in the vault (ADR-0314). 201 when written", tag: knowledgeRouteTag, role: RoleModeler,
			req: jsonBody("The statement", schemaObj(map[string]any{
				"mint": tString(), "subject": tString(), "predicate": tString(), "object": tString(),
				"literal": tObject(), "qualifiers": tObject(), "validFrom": tString(), "validTo": tString(),
				"container": tString(), "supersedes": tString(), "dataSubject": tString(),
			}, "predicate")),
			resp: jsonBody("The written statement's id, container, provenance and verification", tObject())}},
		{"POST", "/api/v1/knowledge/proposals", s.handleKnowledgeProposal, apiOp{
			summary: "Propose a knowledge statement (provenance hypothesized), as any signed-in person or an agent acting for one: the same checks as an assertion, except that seeing the container is enough, and a per-person quota per hour (429 proposal_quota with Retry-After). It starts unverified and starts one instance of the system process atlas-knowledge-verification, whose key is verificationInstance; a person of the predicate's verifier group who neither wrote it nor had an agent propose it decides it there", tag: knowledgeRouteTag, role: roleAny,
			req: jsonBody("The statement", schemaObj(map[string]any{
				"mint": tString(), "subject": tString(), "predicate": tString(), "object": tString(),
				"literal": tObject(), "qualifiers": tObject(), "validFrom": tString(), "validTo": tString(),
				"container": tString(), "supersedes": tString(), "dataSubject": tString(),
			}, "predicate")),
			resp: jsonBody("The proposed statement's id, container, provenance and verification", tObject())}},
		{"POST", "/api/v1/knowledge/imports", s.handleKnowledgeImport, apiOp{
			summary: "Import one JSON Lines file as an administrator (AKE10 §4): one statement per line in the shape of an assertion, plus an item id unique in the file, and optionally a text, which is kept in the document store and stated by its digest as a docref literal. A new policy is named new:<name>; the same name in the same file is the same policy. The file is registered as source:file/<sha256> (?name= labels it), and each line is checked as an assertion is (?container= files the lines that name none) and written as imported and unverified, keyed by (source, item): the same file imported again writes nothing and counts duplicates. A bad line does not stop the others; refused lists each with its line number. The content is data and is never interpreted. 413 import_too_large over the data upload limit; 201 when anything was written", tag: knowledgeRouteTag, role: RoleAdmin,
			req: &bodySpec{mediaType: "application/x-ndjson", desc: "The JSON Lines file", schema: tString()},
			resp: jsonBody("The source, what was written, the duplicates and the refused lines", schemaObj(map[string]any{
				"source": tString(), "written": tInteger(), "duplicates": tInteger(), "refused": tArray(),
			}, "source", "written", "duplicates", "refused"))}},
		{"GET", "/api/v1/knowledge/ontology", s.handleKnowledgeOntology, apiOp{
			summary: "The knowledge ontology (ADR-0586 §3): its version <builtin>.<installation>, every namespace with the groups that verify its statements, every predicate with its kinds, literal type, cardinality and qualifiers, and every installation extension with its review (proposed, verified with its installation number, or rejected). The vocabulary is not secret: any signed-in caller reads it", tag: knowledgeRouteTag, role: roleAny,
			resp: jsonBody("The vocabulary and its extensions", schemaObj(map[string]any{
				"version": tString(), "namespaces": tArray(), "predicates": tArray(), "extensions": tArray(),
			}, "version", "namespaces", "predicates", "extensions"))}},
		{"POST", "/api/v1/knowledge/ontology/extensions", s.handleKnowledgeExtension, apiOp{
			summary: "Propose an ontology extension as an administrator (ADR-0587 §4): new namespaces, each with the groups that verify it, and predicates named <namespace>.<name> whose subjects are asserted kinds. It may neither redeclare nor add to anything built in, and must apply to the vocabulary as it stands (422 invalid_extension). It is kept as proposed and starts one instance of atlas-knowledge-verification for the admin group, whose key is verificationInstance; it applies, as the next installation version, only once a second administrator has verified it there. Agents do not extend (403 agents_do_not_extend). An Idempotency-Key header makes a retry answer the first proposal (200). 201 when proposed", tag: knowledgeRouteTag, role: RoleAdmin,
			req:  jsonBody("The extension", schemaObj(map[string]any{"namespaces": tArray(), "predicates": tArray()})),
			resp: jsonBody("The proposed extension with its verification instance", tObject())}},
		{"GET", "/api/v1/workers", s.handleWorkers, apiOp{
			summary: "The Workers view: every job type with its queue depth, in-flight count and incidents, every worker seen this run (ADR-0157), and every target whose jobs a circuit breaker is holding back (ADR-0340)", tag: "Incidents", role: RoleOperator,
			resp: jsonBody("Workers and job-type queues", tObject())}},
		{"POST", "/api/v1/workers/breakers/close", s.handleCloseBreaker, apiOp{
			summary: "End a circuit breaker's hold early, for an operator who has already fixed the target (ADR-0340); 200 with closed:false when nothing was held", tag: "Incidents", role: RoleOperator,
			req: jsonBody("The target to stop holding back", schemaObj(map[string]any{
				"jobType": tString(), "connector": tString(), "endpoint": tString(),
			}, "jobType")),
			resp: jsonBody("Whether a hold was ended", tObject())}},
		{"GET", "/api/v1/workers/{id}/history", s.handleWorkerHistory, apiOp{
			summary: "One Worker Instance's job history from the configured clio worker, newest first (admin-only; empty when no job history is configured)", tag: "Incidents", role: RoleAdmin,
			resp: jsonBody("Worker job history", tObject())}},
		{"GET", "/api/v1/workers/{id}/jobs", s.handleWorkerJobs, apiOp{
			summary: "One worker's recent jobs: what it was handed, what it returned, and what failed (admin-only; a bounded in-memory tail, emptied by a restart)", tag: "Incidents", role: RoleAdmin,
			resp: jsonBody("Worker jobs", tObject())}},
		{"POST", "/api/v1/jobs/activate", s.handleActivateJobsByType, apiOp{
			summary: "Lease the next jobs of a named job type to an external worker — the type-keyed pull, optionally long-polling (ADR-0007)", tag: "Incidents", role: RoleOperator,
			req: jsonBody("Job type, worker id, lease, batch size, and how long to wait for work before answering empty", schemaObj(map[string]any{
				"type": tString(), "worker": tString(), "leaseMs": tInteger(), "maxJobs": tInteger(), "waitMs": tInteger(),
				// What the worker serves with its own configuration (ADR-0168), and where
				// each of those connects, as scheme://host:port (ADR-0471).
				"connectors": tArray(), "endpoints": tObject(),
				// The handshake (ADR-0535 §3): the Worker protocol major version, absent
				// meaning 1, and the Worker Type the instance runs. Every answer carries
				// the accepted versions in X-Atlas-Worker-Protocol.
				"protocol": tInteger(), "workerType": tObject(),
			}, "type")),
			resp: jsonBody("The leased jobs, with the variables visible at each task", tObject())}},
		// The Worker protocol's second message kind: a query a Worker Instance answers
		// with its Worker's credential, held only in memory for as long as somebody
		// waits on it — never an event, never a job (ADR-0473).
		{"POST", "/api/v1/worker-queries/activate", s.workerQueries.HandleActivate, apiOp{
			summary: "Lease the form lookups waiting for a Worker this Worker Instance holds, optionally long-polling — the query twin of the job pull; nothing about a query is durable", tag: "Workers", role: RoleOperator,
			req: jsonBody("Job type, worker id, the Workers this instance holds, batch size, and how long to wait", schemaObj(map[string]any{
				"type": tString(), "worker": tString(), "connectors": tArray(), "maxQueries": tInteger(), "waitMs": tInteger(),
				"protocol": tInteger(), "workerType": tObject(),
			}, "type", "worker")),
			resp: jsonBody("The leased queries", tObject())}},
		{"POST", "/api/v1/worker-queries/{id}/answer", s.workerQueries.HandleAnswer, apiOp{
			summary: "Answer a leased form lookup with one page or a failure code, fenced by its lease token; 404 once its asker has stopped waiting", tag: "Workers", role: RoleOperator,
			req: jsonBody("The holding worker id and lease token, and exactly one of page and error", schemaObj(map[string]any{
				"worker": tString(), "leaseToken": tString(), "page": tObject(), "error": tObject(),
			}, "worker", "leaseToken")),
			resp: jsonBody("Query id", tObject())}},
		{"POST", "/api/v1/jobs/{key}/activate", s.handleActivateJob, apiOp{
			summary: "Lease a job to an external worker for a bounded time (ADR-0007)", tag: "Incidents", role: RoleOperator,
			req: jsonBody("Worker id and how long to hold the job", schemaObj(map[string]any{
				"worker": tString(), "leaseMs": tInteger(),
			})),
			resp: jsonBody("Job key, holder, and when the lease runs out", tObject())}},
		{"POST", "/api/v1/jobs/{key}/complete", s.handleCompleteJob, apiOp{
			summary: "Complete a job — as its lease-holding worker (\"worker\" + \"leaseToken\"), or by hand as an operator (\"reason\", recorded for audit)", tag: "Incidents", role: RoleOperator,
			req: jsonBody("Either the holding worker id with the lease token its activation returned (protocol completion) or a reason (operator intervention), plus optional completion variables", schemaObj(map[string]any{
				"worker": tString(), "leaseToken": tInteger(), "reason": tString(), "variables": tObject(),
			})),
			resp: jsonBody("Job key", tObject())}},
		{"POST", "/api/v1/jobs/{key}/fail", s.handleFailJob, apiOp{
			summary: "Fail a job, carrying remaining retries (0 raises an incident)", tag: "Incidents", role: RoleOperator,
			req: jsonBody("Retries left and a failure message; a worker also presents its id and the lease token its activation returned, the delay before the next attempt in milliseconds, and rejected:true when the target answered that the request was wrong, which the circuit breaker does not count against it (ADR-0340)", schemaObj(map[string]any{
				"retries": tInteger(), "message": tString(), "worker": tString(), "leaseToken": tInteger(),
				"retryBackoff": tInteger(), "rejected": tBool(),
			})),
			resp: jsonBody("Job key and stats", tObject())}},
		{"POST", "/api/v1/jobs/{key}/error", s.handleThrowJobError, apiOp{
			summary: "Throw a BPMN error from a job instead of completing it (ADR-0089) — as its lease-holding worker (\"worker\" + \"leaseToken\"), or by hand as an operator (\"reason\", recorded for audit). A matching error boundary or error event subprocess catches it; with none in reach the job is kept under an incident whose resolve retries it", tag: "Incidents", role: RoleOperator,
			req: jsonBody("The code a catch matches, an optional message the incident carries when nothing catches it, and either the holding worker id with the lease token its activation returned or an operator's reason", schemaObj(map[string]any{
				"errorCode": tString(), "errorMessage": tString(), "worker": tString(), "leaseToken": tInteger(), "reason": tString(),
			}, "errorCode")),
			resp: jsonBody("Job key", tObject())}},
		// Identity-aware Worker execution (ADR-0475).
		{"POST", "/api/v1/jobs/{key}/authorize", s.handleAuthorizeJob, apiOp{
			summary: "Ask, as the lease-holding worker, whether a governed job's external action may run: the decision is recorded before the answer, the answer carries the parameters it covers, and a permitted delegated action its short-lived credential (supervised Worker Instances only). A legacy Worker is answered with enforcement off", tag: "Incidents", role: RoleOperator,
			req: jsonBody("The holding worker id and the lease token its activation returned", schemaObj(map[string]any{
				"worker": tString(), "leaseToken": tInteger(),
			}, "worker", "leaseToken")),
			resp: jsonBody("Effect, reason, decision key, policy and version, the authorized parameters, and for a permitted delegated action a bearer credential", tObject())}},
		{"GET", "/api/v1/instances/{key}/authorizations", s.handleInstanceAuthorizations, apiOp{
			summary: "An instance's recorded authorization decisions: who initiated it, for whom and as whom each action ran, which policy and version decided, and what it said", tag: "Authorization", role: RoleOperator,
			resp: jsonBody("Decisions in job and log order", tArray())}},
		{"GET", "/api/v1/instances/{key}/action-approvals", s.handleInstanceActionApprovals, apiOp{
			summary: "The approvals an instance's actions asked for, with every answer; an operator sees all, anybody else those they may answer or that were asked on their behalf", tag: "Authorization", role: RoleUser,
			resp: jsonBody("Approval requests with their answers", tArray())}},
		{"GET", "/api/v1/me/action-approvals", s.handleMyActionApprovals, apiOp{
			summary: "The open approvals the caller may answer and those asked on their behalf, across every instance, soonest-expiring first, with the caller's own standing answer (people only)", tag: "Authorization", role: RoleUser,
			resp: jsonBody("A page of open approval requests with their answers, the caller's role and answer, and the standing grants; truncated when more are open than one page holds", tObject())}},
		{"POST", "/api/v1/instances/{key}/action-approvals/{approval}/decide", s.handleDecideActionApproval, apiOp{
			summary: "Answer an action approval as a person in its approver group, or withdraw your answer; nobody approves an action that would run for themselves", tag: "Authorization", role: RoleUser,
			req: jsonBody("granted, rejected or withdrawn, and an optional reason", schemaObj(map[string]any{
				"outcome": tString(), "reason": tString(),
			}, "outcome")),
			resp: jsonBody("The answer recorded", tObject())}},
		{"PUT", "/api/v1/configured-workers/{id}/identity", s.handleSetWorkerIdentity, apiOp{
			summary: "Set a Worker's identity policy: service, delegated-fixed or delegated-per-job, shadow or enforced (admin-only; SharePoint Workers in this build)", tag: "Workers", role: RoleAdmin,
			req: jsonBody("Mode, enforcement, and the connection or actAs the mode needs", schemaObj(map[string]any{
				"mode": tString(), "enforcement": tString(), "connectionId": tString(), "actAs": tString(),
			}, "mode", "enforcement")),
			resp: jsonBody("The Worker", tObject())}},
		{"DELETE", "/api/v1/configured-workers/{id}/identity", s.handleClearWorkerIdentity, apiOp{
			summary: "Return a Worker to legacy behavior: no decision, nothing recorded (admin-only)", tag: "Workers", role: RoleAdmin, status: http.StatusNoContent}},
		{"GET", linkMicrosoftSetupPath, s.handleGetMicrosoftLinkSetup, apiOp{
			summary: "How people link Microsoft accounts on this server: whether the start flags or the Console set it up, the tenant, client id and scopes, whether a client secret is held (never the secret), the redirect URI the app registration has to list, and how many connections exist and how many of them cannot act (admin-only)", tag: "Authorization", role: RoleAdmin,
			resp: jsonBody("Linking setup", tObject())}},
		{"PUT", linkMicrosoftSetupPath, s.handlePutMicrosoftLinkSetup, apiOp{
			summary: "Set up, or change, linking Microsoft accounts from the Console: the directory (tenant) id and application (client) id as GUIDs, the delegated scopes, and the client secret, which goes to the vault and is never returned — leave it empty to keep the one held. People can link from the next request on. Refused while start flags set linking, and without the vault (admin-only)", tag: "Authorization", role: RoleAdmin,
			req: jsonBody("Linking setup", schemaObj(map[string]any{
				"tenantId": tString(), "clientId": tString(), "scopes": tString(), "clientSecret": tString(),
			}, "tenantId", "clientId", "scopes")),
			resp: jsonBody("Linking setup", tObject())}},
		{"DELETE", linkMicrosoftSetupPath, s.handleDeleteMicrosoftLinkSetup, apiOp{
			summary: "Remove the Console's linking setup and its client secret. Linking is off from the next request on; existing connections stay and cannot act until linking is set up again for their tenant (admin-only)", tag: "Authorization", role: RoleAdmin,
			resp: jsonBody("Linking setup", tObject())}},
		{"GET", "/api/v1/security/readiness", s.handleSecurityReadiness, apiOp{
			summary: "Every configured Worker, whether its actions are governed and how, and where its credential is (admin-only)", tag: "Authorization", role: RoleAdmin,
			resp: jsonBody("Workers and the policy set's load state", tObject())}},
		{"GET", "/api/v1/security/policies", s.policyRoute(func(p *policy.Service) http.HandlerFunc { return p.HandleList }), apiOp{
			summary: "Every authorization policy: its current version, whether it is enabled, and its draft (admin-only)", tag: "Authorization", role: RoleAdmin,
			resp: jsonBody("Policies", tArray())}},
		{"POST", "/api/v1/security/policies/simulate", s.policyRoute(func(p *policy.Service) http.HandlerFunc { return p.HandleSimulate }), apiOp{
			summary: "Evaluate a simulated request against the published policies, or one unpublished policy in place of its version, and explain the answer; nothing is recorded or enforced (admin-only)", tag: "Authorization", role: RoleAdmin,
			req:  jsonBody("The simulated subject, Worker, operation, resource, approvals and optionally a policy document", tObject()),
			resp: jsonBody("Effect, reason, deciding policy and version, obligations, trace, and the fields ignored", tObject())}},
		{"GET", "/api/v1/security/policies/{id}", s.policyRoute(func(p *policy.Service) http.HandlerFunc { return p.HandleGet }), apiOp{
			summary: "One policy with every version it has published (admin-only)", tag: "Authorization", role: RoleAdmin,
			resp: jsonBody("The policy and its versions", tObject())}},
		{"PUT", "/api/v1/security/policies/{id}/draft", s.policyRoute(func(p *policy.Service) http.HandlerFunc { return p.HandleSaveDraft }), apiOp{
			summary: "Save a policy document as the policy's draft; a document that does not compile is refused, and warnings are returned (admin-only)", tag: "Authorization", role: RoleAdmin,
			req:  jsonBody("The policy document", tObject()),
			resp: jsonBody("The policy with its draft", tObject())}},
		{"POST", "/api/v1/security/policies/{id}/publish", s.policyRoute(func(p *policy.Service) http.HandlerFunc { return p.HandlePublish }), apiOp{
			summary: "Publish the draft as the policy's next immutable version and enable it (admin-only)", tag: "Authorization", role: RoleAdmin,
			resp: jsonBody("The policy", tObject())}},
		{"POST", "/api/v1/security/policies/{id}/enabled", s.policyRoute(func(p *policy.Service) http.HandlerFunc { return p.HandleSetEnabled }), apiOp{
			summary: "Switch a published policy on or off (admin-only)", tag: "Authorization", role: RoleAdmin,
			req:  jsonBody("Whether it applies", schemaObj(map[string]any{"enabled": tBool()}, "enabled")),
			resp: jsonBody("The policy", tObject())}},
		{"GET", "/api/v1/me/connections", s.identityRoute(func(i *identity.Service) http.HandlerFunc { return i.HandleMine }), apiOp{
			summary: "Your linked external accounts and the delegated connections they authorize, with the Workers you allowed; never a credential", tag: "Connections", role: RoleUser,
			resp: jsonBody("Identities and connections", tObject())}},
		{"GET", "/api/v1/users/{id}/connections", s.identityRoute(func(i *identity.Service) http.HandlerFunc { return i.HandleOfUser }), apiOp{
			summary: "One user's linked accounts and delegated connections (admin-only)", tag: "Connections", role: RoleAdmin,
			resp: jsonBody("Identities and connections", tObject())}},
		{"POST", "/api/v1/connections/{id}/revoke", s.identityRoute(func(i *identity.Service) http.HandlerFunc { return i.HandleRevoke(s.principalIsAdmin) }), apiOp{
			summary: "Revoke a delegated connection for good, deleting its credential (its owner, or an administrator)", tag: "Connections", role: RoleUser,
			req:  jsonBody("Why", schemaObj(map[string]any{"reason": tString()})),
			resp: jsonBody("The revoked connection", tObject())}},
		{"PUT", "/api/v1/connections/{id}/workers", s.identityRoute(func(i *identity.Service) http.HandlerFunc { return i.HandleSetWorkers }), apiOp{
			summary: "Choose which configured Workers may act through your connection (its owner only: this is your consent)", tag: "Connections", role: RoleUser,
			req:  jsonBody("Worker names", schemaObj(map[string]any{"workers": map[string]any{"type": "array", "items": tString()}}, "workers")),
			resp: jsonBody("The connection", tObject())}},
		{"GET", "/api/v1/incidents", s.handleListIncidents, apiOp{
			summary: "List unresolved incidents, optionally scoped to one instance (?instance=), definition (?process=), BPMN element (?element=, or ?elementIndex= for an instance whose definition is no longer deployed), kind (?type=job|timer|budget|error|agent) or message fragment (?message=) — capped per call (?limit=, max 5000). Answers {items, total, totalExact, truncated}: on a capped page total is a floor, and GET /api/v1/incidents/summary is the reading that counts them all", tag: "Incidents", role: RoleOperator, resp: jsonBody("Incidents", tPage())}},
		{"GET", "/api/v1/incidents/summary", s.handleIncidentSummary, apiOp{
			summary: "What is stuck, by cause: one group per (definition, element, kind) with its count, its raised-at window, a representative message and the worker behind it — the constant-size reading of a flood, scoped like the list (?process=, ?instance=)", tag: "Incidents", role: RoleOperator,
			resp: jsonBody("Incident causes", tObject())}},
		{"POST", "/api/v1/incidents/resolve", s.handleResolveIncidents, apiOp{
			summary: "Resolve a selected set of incidents — body {keys:[…]} for an explicit selection, or a scope {processDefKey?, processInstanceKey?, elementId?, elementIndex?, type?, message?, limit?} to clear a whole cause (repeat while remaining=true); \"retries\" is the budget each resumed job gets (default 1)", tag: "Incidents", role: RoleOperator,
			req: jsonBody("Selection", schemaObj(map[string]any{
				"keys": tArray(), "processDefKey": tInteger(), "processInstanceKey": tInteger(),
				"elementId": tString(), "elementIndex": tInteger(), "type": tString(), "message": tString(),
				"retries": tInteger(), "limit": tInteger(),
			})),
			resp: jsonBody("Bulk resolve result", tObject())}},
		{"POST", "/api/v1/incidents/{key}/resolve", s.handleResolveIncident, apiOp{
			summary: "Resolve the incident on an element instance and retry its job", tag: "Incidents", role: RoleOperator,
			req:  jsonBody("Retries to grant the resumed job (default 1)", schemaObj(map[string]any{"retries": tInteger()})),
			resp: jsonBody("Element instance key and stats", tObject())}},

		{"GET", "/api/v1/tasks", s.handleListTasks, apiOp{
			summary: "List active user tasks, newest first — capped per call (?limit=, default 500, max 5000). Answers {items, total, totalExact, truncated, nextCursor}; pass nextCursor as ?before= to page to older tasks. On a capped page total is a floor — counting every open task is a walk, and GET /api/v1/task-folders/counts is what pays for it. ?processInstance=<key> scopes the list to one instance (flood-proof, for embedded clients). ?folder=<id> scopes it to a saved folder's rule, paged the same way. ?content=1 adds to each row the short text and number values of the fields its form asks for — none for a task without a form", tag: "Tasks", role: RoleUser, resp: jsonBody("Tasks", tPage())}},
		{"GET", "/api/v1/tasks/completed", s.handleListCompletedTasks, apiOp{
			summary: "List the user tasks the caller completed, newest first, for as long as each instance's history is kept (ADR-0554). ?process=<processId> and ?from= / ?to= (RFC 3339 or YYYY-MM-DD, by completion time) narrow it; ?limit= (default 50, max 200) and ?cursor= (the previous page's nextCursor) page it. Answers {items, nextCursor}. Tasks completed before this list existed are not in it", tag: "Tasks", role: RoleUser, resp: jsonBody("Completed tasks", tObject())}},
		{"GET", "/api/v1/tasks/completed/{key}", s.handleGetCompletedTask, apiOp{
			summary: "Show one task the caller completed again, read-only (ADR-0554): the task, the form revision it was answered through (null with formMissing when that form was deleted), the variables the form binds as they stood once it was answered, which of them were the answer, and which can no longer be read because their data subject was erased. 404 for a task the caller did not complete", tag: "Tasks", role: RoleUser, resp: jsonBody("Completed task", tObject())}},
		{"GET", "/api/v1/tasks/{key}", s.handleGetTask, apiOp{
			summary: "Fetch one open user task by key — the deep-link primitive so a task stays reachable outside a capped list page", tag: "Tasks", role: RoleUser, resp: jsonBody("Task", tObject())}},
		{"POST", "/api/v1/tasks/{key}/complete", s.handleCompleteTask, apiOp{
			summary: "Complete a user task. formRevision names the revision of the task's form the person answered through (the revision GET /api/v1/forms/{id} answers with); without it, or when it is no revision of that form, the form's current one is recorded (ADR-0554)", tag: "Tasks", role: RoleUser,
			req:  jsonBody("Completion variables", schemaObj(map[string]any{"variables": tObject(), "formRevision": tString()})),
			resp: jsonBody("Task key", tObject())}},
		{"POST", "/api/v1/tasks/{key}/form-data/{field}/query", s.formLookup.HandleQuery, apiOp{
			summary: "Search the remote data source of one directory field of a task's form: one bounded page of options from the Worker the form names, for a caller who may work on the task. The request carries only the term, the values of the form fields the source is bound to, a cursor and a page size; which Worker, resource and properties is the stored form's (ADR-0473)", tag: "Tasks", role: RoleUser,
			req: jsonBody("Search term, bound filter values, cursor, value to resolve, page size", schemaObj(map[string]any{
				"search": tString(), "filters": tObject(), "cursor": tString(), "value": tString(), "limit": tInteger(),
			})),
			resp: jsonBody("Options and the cursor of the next page", tObject())}},
		{"POST", "/api/v1/shop/releases/{release}/items/{item}/form-data/{field}/query", s.formLookup.HandleOrderFormQuery, apiOp{
			summary: "Search the remote data source of one directory field of a product's order form while the basket is filled in: the task form's search (ADR-0473), for a caller who may order from the release's catalogue, against the form the release's item names. A person chosen here is looked up again when the order is placed or its details are corrected, so a value the search would not have offered is refused there (ADR-0473, amended)", tag: "Order", role: RoleUser,
			req: jsonBody("Search term, bound filter values, cursor, value to resolve, page size", schemaObj(map[string]any{
				"search": tString(), "filters": tObject(), "cursor": tString(), "value": tString(), "limit": tInteger(),
			})),
			resp: jsonBody("Options and the cursor of the next page", tObject())}},
		{"POST", "/api/v1/tasks/{key}/claim", s.handleClaimTask, apiOp{
			summary: "Claim a user task (self, or assign a named user)", tag: "Tasks", role: RoleUser,
			req:  jsonBody("Optional assignee (empty claims for the signed-in user)", schemaObj(map[string]any{"assignee": tString()})),
			resp: jsonBody("Task and assignee", tObject())}},
		{"POST", "/api/v1/tasks/{key}/unclaim", s.handleUnclaimTask, apiOp{
			summary: "Release a user task's claim", tag: "Tasks", role: RoleUser, resp: jsonBody("Task key", tObject())}},

		// The Tasks app's folders: a saved filter over the inbox, built from
		// listboxes and stored as a rule the server turns into FEEL
		// (ADR-0268). Everything here is RoleUser —
		// a folder is a person's own view of the work they may already see, and it
		// grants no access to a task their role does not already reach.
		{"GET", "/api/v1/task-folders", s.taskFolders.HandleList, apiOp{
			summary: "List the task folders this identity can see — their own, those shared with a group they are in, and organisation-wide ones — in sidebar order, each with the FEEL its rule generates", tag: "Task folders", role: RoleUser,
			resp: jsonBody("Task folders", tArray())}},
		{"GET", "/api/v1/task-folders/fields", s.taskFolders.HandleFields, apiOp{
			summary: "The folder editor's catalogue: every field and operator a rule may use, and the value lists (deployed processes, user-task names, users, candidate groups, lanes) its listboxes are filled from. Ids and model data only — the interface text belongs to the client", tag: "Task folders", role: RoleUser,
			resp: jsonBody("Fields and value lists", tObject())}},
		{"GET", "/api/v1/task-folders/counts", s.taskFolders.HandleCounts, apiOp{
			summary: "How many open tasks each visible folder holds, answered from one scan of the open tasks. `truncated` means the scan hit its budget and the numbers are a floor", tag: "Task folders", role: RoleUser,
			resp: jsonBody("Counts per folder", tObject())}},
		{"POST", "/api/v1/task-folders/preview", s.taskFolders.HandlePreview, apiOp{
			summary: "What an unsaved rule would select: the FEEL it generates and how many open tasks match. An incomplete rule answers 200 with ok:false and the reason, because a half-filled dialog is not a client error", tag: "Task folders", role: RoleUser,
			req:  jsonBody("The rule being edited", schemaObj(map[string]any{"rule": tObject()}, "rule")),
			resp: jsonBody("Generated FEEL and match count", tObject())}},
		{"POST", "/api/v1/task-folders", s.taskFolders.HandleCreate, apiOp{
			summary: "Create a task folder. The rule is validated and compiled here, so a folder that is stored is one whose expression the FEEL compiler has already accepted", tag: "Task folders", role: RoleUser,
			req:  jsonBody("Name, visibility and rule", schemaObj(map[string]any{"name": tString(), "visibility": tString(), "groupId": tString(), "position": tInteger(), "rule": tObject()}, "name")),
			resp: jsonBody("The created folder", tObject())}},
		{"PUT", "/api/v1/task-folders/{id}", s.taskFolders.HandleUpdate, apiOp{
			summary: "Rewrite a task folder. Only its owner may: a shared folder is shared to be used, not rewritten under the team that works from it", tag: "Task folders", role: RoleUser,
			req:  jsonBody("Name, visibility and rule", schemaObj(map[string]any{"name": tString(), "visibility": tString(), "groupId": tString(), "position": tInteger(), "rule": tObject()}, "name")),
			resp: jsonBody("The updated folder", tObject())}},
		{"DELETE", "/api/v1/task-folders/{id}", s.taskFolders.HandleDelete, apiOp{
			summary: "Delete a task folder (owner only)", tag: "Task folders", role: RoleUser,
			resp: jsonBody("The deleted folder's id", tObject())}},

		// How one person reads the console: number format, time zone, language
		// (ADR-0459). Both verbs act on the signed-in
		// identity and on no other — there is no listing and no path parameter, so
		// one person's settings are not addressable by anybody else.
		{"GET", "/api/v1/me/preferences", s.userPrefs.HandleGet, apiOp{
			summary: "The signed-in person's display preferences: region (number and date format), time zone, interface language and appearance (light, dark, system or the cockpit skin). Unset fields are the defaults — nothing stored answers 200 with all four empty. On an instance without authentication there is no such resource and the answer is 404, which the console reads as \"keep these in the browser\"", tag: "Preferences", role: RoleUser,
			resp: jsonBody("Display preferences", schemaObj(map[string]any{"userId": tString(), "region": tString(), "timeZone": tString(), "language": tString(), "appearance": tString(), "updatedAt": tInteger()}))}},
		{"PUT", "/api/v1/me/preferences", s.userPrefs.HandleSave, apiOp{
			summary: "Rewrite the signed-in person's display preferences. The whole record is written, so a field sent empty is a field cleared back to the default — which is how the screen's reset works. A region outside the offered list, a language with no catalogue, a time zone the IANA database does not know, or an appearance other than light, dark, system or cockpit is refused rather than stored, because the browser is what formats and draws with it", tag: "Preferences", role: RoleUser,
			req:  jsonBody("Region, time zone, language and appearance", schemaObj(map[string]any{"region": tString(), "timeZone": tString(), "language": tString(), "appearance": tString()})),
			resp: jsonBody("The stored preferences", tObject())}},
		// The processes the signed-in person may start themselves (ADR-0516): what an
		// administrator granted them or a group they are in, newest version only. The
		// user role is the coarse gate; the handler also demands the person's own
		// session and reads the grants on every request.
		{"GET", "/api/v1/me/startable-processes", s.handleMyStartableProcesses, apiOp{
			summary: "The processes you may start yourself, now (ADR-0516): each one an administrator granted to you or to a group you are in, as its newest deployed version filed under the grant's application, executable, active and startable by hand — with its definition key, process id, name, version, application id and name, and whether it starts from a form (startForm.available, startForm.formId). Never a superseded version, another application's process or anything not granted, and nothing about who else may start it. Sorted by application, then name; at most 200, with total and truncated. Needs your own signed-in session: an API token or connected application is refused with 403 even when it carries the user role. 404 on a server without authentication, 503 while the grants cannot be trusted after a failed write. The key is not a permission: starting checks again", tag: "Tasks", role: RoleUser,
			resp: jsonBody("The processes you may start", tPage())}},
		{"POST", "/api/v1/me/processes/{key}/instances", s.handleMyProcessStart, apiOp{
			summary: "Start one instance of a process you may start yourself (ADR-0516), named by the definition key GET /api/v1/me/startable-processes lists — which is not a permission: every request is checked again. Body {\"variables\": {…}} holding only what the version's start form submits, or nothing for a process without one; any other field, a value the form has no field for, a field it only shows, a missing required value, a wrong type, a number or length outside its bounds or an option not on its list is refused with 400 and nothing is started. 403 for a definition you may not start, 404 for a key no definition has, 409 for a version that is superseded or cannot be started now (deactivated, not executable, start form missing). The grant and the version are checked again in the turn that submits the start, so a revocation already durable then refuses it. Answered after the start is durable — written and fsynced — with the definition key, the instance key and the live counts; the instance records you as its initiator. Needs your own signed-in session: an API token or connected application is refused with 403 even when it carries the user role; 404 on a server without authentication. A timed-out or broken connection leaves the outcome unknown, not failed", tag: "Tasks", role: RoleUser,
			req:  jsonBody("Start form values", schemaObj(map[string]any{"variables": tObject()})),
			resp: jsonBody("The started instance", schemaObj(map[string]any{"definitionKey": tInteger(), "instanceKey": tInteger(), "stats": tObject(), "wizard": tObject()}, "definitionKey", "instanceKey"))}},
		// The processes the signed-in person starred on the Tasks app's Start view
		// (ADR-0466). Keyed on the principal like the
		// preferences above; the path names a process, never a person. roleAny rather than
		// RoleUser, because roles do not nest and the people who start processes hold
		// `operator`, which need not come with `user`.
		{"GET", "/api/v1/me/start-favourites", s.startFavourites.HandleGet, apiOp{
			summary: "The processes you starred on the Tasks app's Start view, by process id in the order you marked them. Always your own. A mark grants nothing: whether you may start the process is decided when you start it. On an instance without authentication there is no such resource and the answer is 404, which the console reads as \"keep these in the browser\"", tag: "Preferences", role: roleAny,
			resp: jsonBody("Your start favourites", schemaObj(map[string]any{"processIds": tArray()}))}},
		{"PUT", "/api/v1/me/start-favourites/{processId}", s.startFavourites.HandleMark, apiOp{
			summary: "Star one process on the Start view. 404 for a process id with no deployed version; marking one already marked writes nothing; 422 past the StartFavourites budget. Answers the list as it now stands", tag: "Preferences", role: roleAny,
			resp: jsonBody("Your start favourites", schemaObj(map[string]any{"processIds": tArray()}))}},
		{"DELETE", "/api/v1/me/start-favourites/{processId}", s.startFavourites.HandleUnmark, apiOp{
			summary: "Clear one star. Never checked against the engine, so a mark on a process deleted since can always be taken away. Answers the list as it now stands", tag: "Preferences", role: roleAny,
			resp: jsonBody("Your start favourites", schemaObj(map[string]any{"processIds": tArray()}))}},

		{"POST", "/api/v1/drafts", s.handleSaveDraft, apiOp{
			summary: "Save a diagram draft, keyed by its process id. ?from=<draft id> names the draft being edited (empty for a never-saved diagram): a changed process id then renames the draft instead of leaving a second copy behind, and a save onto an id another draft already holds is refused with 409 (ADR-0222). Omit ?from= for the plain upsert-by-id an import or an agent wants. ?projectId= names the application; a new draft needs one, and a filed draft cannot be taken out of its application (ADR-0544)", tag: "Drafts", role: RoleModeler, req: jsonBody("Draft", tObject()), resp: jsonBody("Saved draft", tObject())}},
		{"GET", "/api/v1/diagram-shortcuts", s.handleListDiagramShortcuts, apiOp{
			summary: "The diagrams you marked as favourites and the ones you opened last, across the Modeler, Data and Panorama (ADR-0460). Always your own. A mark stores a kind and an id and grants nothing: each entry is resolved against the diagram's own scope on every read, a favourite you can no longer open comes back with available=false and no name so it can still be cleared, and a visit you can no longer open is left out", tag: "Drafts", role: roleAny,
			resp: jsonBody("Your favourites and recent diagrams", schemaObj(map[string]any{
				"favourites": tArray(), "recent": tArray(),
			}))}},
		{"PUT", "/api/v1/diagram-shortcuts/favourites/{kind}/{id}", s.handleMarkDiagram, apiOp{
			summary: "Mark one diagram as a favourite. kind is process (by process id), decision, infomodel or panorama. 404 for a diagram you cannot open; marking what is already marked writes nothing", tag: "Drafts", role: roleAny,
			resp: jsonBody("Your favourites and recent diagrams", tObject())}},
		{"DELETE", "/api/v1/diagram-shortcuts/favourites/{kind}/{id}", s.handleUnmarkDiagram, apiOp{
			summary: "Clear one favourite. Never checked against the diagram, so a mark that stopped resolving can always be taken away", tag: "Drafts", role: roleAny,
			resp: jsonBody("Your favourites and recent diagrams", tObject())}},
		{"POST", "/api/v1/diagram-shortcuts/recent", s.handleRecordDiagramVisit, apiOp{
			summary: "Note that you opened a diagram, which the Console does when a canvas opens. {kind, id}, or {kind: process, deploymentKey} for a deployed version. 404 for a diagram you cannot open; the list keeps the newest fifteen, one entry per diagram", tag: "Drafts", role: roleAny,
			req: jsonBody("The diagram opened", schemaObj(map[string]any{
				"kind": tString(), "id": tString(), "deploymentKey": tInteger(),
			}, "kind")), status: http.StatusNoContent}},
		{"GET", "/api/v1/processes/{key}/comparison", s.handleProcessComparison, apiOp{
			summary: "Compare two deployed versions of a process: what changed from the version ?with= names — by default the one before — to the one in the path. Every element added, removed or changed, matched by element id, and for a changed one each field it states differently (name, condition, task definition, input and output mappings, script, form, event definition…) with its value before and after; plus whether the two are the same model and where they first differ. The diagram, formatting, attribute order, attributes at their default and the incoming/outgoing hints are not compared. Both must be versions of the same process (ADR-0530)", tag: "Processes", role: roleAny,
			resp: jsonBody("The comparison", schemaObj(map[string]any{
				"processId": tString(), "from": tObject(), "to": tObject(),
				"sameModel": tBool(), "difference": tString(), "changes": tArray(), "counts": tObject(),
			}))}},
		{"GET", "/api/v1/drafts", s.handleListDrafts, apiOp{
			summary: "List diagram drafts", tag: "Drafts", role: RoleModeler, resp: jsonBody("Drafts", tArray())}},
		{"GET", "/api/v1/drafts/{id}/availability", s.handleDraftIDAvailability, apiOp{
			summary: "Report whether a process id is free to save a draft under — the live check behind the Modeler's Process ID field, so a collision shows while the id is typed rather than at Save", tag: "Drafts", role: RoleModeler, resp: jsonBody("Availability", tObject())}},
		{"GET", "/api/v1/drafts/{id}/xml", s.handleDraftXML, apiOp{
			summary: "Fetch a draft's BPMN XML", tag: "Drafts", role: RoleModeler, resp: xmlBody("BPMN 2.0 XML")}},
		{"GET", "/api/v1/drafts/{id}/comparison", s.handleDraftComparison, apiOp{
			summary: "Compare a draft with a deployed version of its process — the newest, or the one ?key= names: whether the two are the same model (the diagram is not compared), where they first differ, every element the draft adds, removes or changes against the version (as GET /api/v1/processes/{key}/comparison lists them), who last saved the draft and who deployed the version. A draft and a deployment are separate records, so this is how the Modeler says whether the draft it opened is what runs (ADR-0452, ADR-0530)", tag: "Drafts", role: RoleModeler,
			resp: jsonBody("The comparison", schemaObj(map[string]any{
				"processId": tString(), "ownerId": tString(), "ownerName": tString(),
				"savedAt": tInteger(), "savedBy": tString(), "savedByName": tString(),
				"deployed": tBool(), "key": tInteger(), "version": tInteger(), "latestVersion": tInteger(),
				"deployedAt": tInteger(), "deployedBy": tString(), "deployedByName": tString(),
				"sameModel": tBool(), "difference": tString(), "changes": tArray(), "counts": tObject(),
			}))}},
		{"PATCH", "/api/v1/drafts/{id}", s.handleMoveDraft, apiOp{
			summary: "Move a draft to another application (an empty projectId is refused, ADR-0544)", tag: "Drafts", role: RoleModeler, req: jsonBody("Move", tObject()), resp: jsonBody("Updated draft", tObject())}},
		{"DELETE", "/api/v1/drafts/{id}", s.handleDeleteDraft, apiOp{
			summary: "Delete a draft", tag: "Drafts", role: RoleModeler, status: http.StatusNoContent}},

		{"POST", "/api/v1/imports/mim", s.handleImportMIM, apiOp{
			summary: "Import a MIM/FIM XOML workflow as a BPMN draft (with a per-node conversion report) into the application ?projectId= names, which is required (ADR-0544)", tag: "Drafts", role: RoleModeler,
			req:  xmlBody("MIM/FIM XOML, or an Export-FIMConfig XML that embeds one"),
			resp: jsonBody("Created draft identity and conversion report", tObject())}},

		{"GET", "/api/v1/drafts/{id}/session", s.handleDraftSession(s.bpmnDraftSession()), apiOp{
			summary: "Join a draft's live collaboration session — a Server-Sent Events stream of sync, presence, lock, and change frames for real-time co-editing by people and AI agents (ADR-0140)", tag: "Live Sessions", role: RoleModeler,
			resp: eventStreamBody("SSE stream of session frames")}},
		{"POST", "/api/v1/drafts/{id}/session/join", s.handleDraftSessionJoin(s.bpmnDraftSession()), apiOp{
			summary: "Join a draft's live session without an event stream — for an AI agent over MCP that cannot hold an SSE connection; returns the sync snapshot (self id, roster, locks) and is driven with poll/presence/lock/change (ADR-0140 M2)", tag: "Live Sessions", role: RoleModeler,
			req:  jsonBody("Optional display name", schemaObj(map[string]any{"name": tString()})),
			resp: jsonBody("Sync snapshot with the joined participant's id", tObject())}},
		{"POST", "/api/v1/drafts/{id}/session/poll", s.handleDraftSessionPoll(s.bpmnDraftSession()), apiOp{
			summary: "Drain a participant's buffered frames and read the current roster and locks — the request/response read side for an agent with no live stream, and its liveness signal (ADR-0140 M2)", tag: "Live Sessions", role: RoleModeler,
			req:  jsonBody("Polling participant", schemaObj(map[string]any{"participantId": tString()}, "participantId")),
			resp: jsonBody("Roster, locks, and buffered events", tObject())}},
		{"POST", "/api/v1/drafts/{id}/session/leave", s.handleDraftSessionLeave(s.bpmnDraftSession()), apiOp{
			summary: "Leave a draft's live session, releasing the participant's locks — idempotent (ADR-0140 M2)", tag: "Live Sessions", role: RoleModeler,
			req:    jsonBody("Leaving participant", schemaObj(map[string]any{"participantId": tString()}, "participantId")),
			status: http.StatusNoContent}},
		{"POST", "/api/v1/drafts/{id}/session/presence", s.handleDraftSessionPresence(s.bpmnDraftSession()), apiOp{
			summary: "Update a participant's presence (selected element) in a draft's live session (ADR-0140)", tag: "Live Sessions", role: RoleModeler,
			req: jsonBody("Presence update", schemaObj(map[string]any{
				"participantId": tString(), "selection": tString(),
			}, "participantId")),
			status: http.StatusNoContent}},
		{"POST", "/api/v1/drafts/{id}/session/lock", s.handleDraftSessionLock(s.bpmnDraftSession()), apiOp{
			summary: "Acquire or release a per-element edit lock in a draft's live session; acquiring an element another participant holds is a 409 (ADR-0140)", tag: "Live Sessions", role: RoleModeler,
			req: jsonBody("Lock action", schemaObj(map[string]any{
				"participantId": tString(), "elementId": tString(), "action": tString(),
			}, "participantId", "elementId", "action")),
			status: http.StatusNoContent}},
		{"POST", "/api/v1/drafts/{id}/session/change", s.handleDraftSessionChange(s.bpmnDraftSession()), apiOp{
			summary: "Broadcast an element change to a draft's live session participants — relayed live, not persisted (ADR-0140)", tag: "Live Sessions", role: RoleModeler,
			req: jsonBody("Element change", schemaObj(map[string]any{
				"participantId": tString(), "elementId": tString(), "xml": tString(),
			}, "participantId", "elementId")),
			status: http.StatusNoContent}},

		// Co-editing a decision (ADR-0323): ADR-0140's session,
		// over a decision draft rather than a BPMN one. Same registry, same transport,
		// same lock semantics — the handlers take the subject, so this is a second
		// binding rather than a second implementation.
		{"GET", "/api/v1/dmn-drafts/{id}/session", s.handleDraftSession(s.dmnDraftSession()), apiOp{
			summary: "Join a decision draft's live collaboration session — a Server-Sent Events stream of sync, presence, lock, and change frames for real-time co-editing by people and AI agents (ADR-0323)", tag: "Live Sessions", role: RoleModeler,
			resp: eventStreamBody("SSE stream of session frames")}},
		{"POST", "/api/v1/dmn-drafts/{id}/session/join", s.handleDraftSessionJoin(s.dmnDraftSession()), apiOp{
			summary: "Join a decision draft's live session without an event stream — for an AI agent over MCP that cannot hold an SSE connection; returns the sync snapshot (self id, roster, locks) and is driven with poll/presence/lock/change (ADR-0323)", tag: "Live Sessions", role: RoleModeler,
			req:  jsonBody("Optional display name", schemaObj(map[string]any{"name": tString()})),
			resp: jsonBody("Sync snapshot with the joined participant's id", tObject())}},
		{"POST", "/api/v1/dmn-drafts/{id}/session/poll", s.handleDraftSessionPoll(s.dmnDraftSession()), apiOp{
			summary: "Drain a participant's buffered frames and read the current roster and locks — the request/response read side for an agent with no live stream, and its liveness signal (ADR-0323)", tag: "Live Sessions", role: RoleModeler,
			req:  jsonBody("Polling participant", schemaObj(map[string]any{"participantId": tString()}, "participantId")),
			resp: jsonBody("Roster, locks, and buffered events", tObject())}},
		{"POST", "/api/v1/dmn-drafts/{id}/session/leave", s.handleDraftSessionLeave(s.dmnDraftSession()), apiOp{
			summary: "Leave a decision draft's live session, releasing the participant's locks — idempotent (ADR-0323)", tag: "Live Sessions", role: RoleModeler,
			req:    jsonBody("Leaving participant", schemaObj(map[string]any{"participantId": tString()}, "participantId")),
			status: http.StatusNoContent}},
		{"POST", "/api/v1/dmn-drafts/{id}/session/presence", s.handleDraftSessionPresence(s.dmnDraftSession()), apiOp{
			summary: "Update a participant's presence (selected element) in a decision draft's live session (ADR-0323)", tag: "Live Sessions", role: RoleModeler,
			req: jsonBody("Presence update", schemaObj(map[string]any{
				"participantId": tString(), "selection": tString(),
			}, "participantId")),
			status: http.StatusNoContent}},
		{"POST", "/api/v1/dmn-drafts/{id}/session/lock", s.handleDraftSessionLock(s.dmnDraftSession()), apiOp{
			summary: "Acquire or release a lock in a decision draft's live session. In the requirements graph an element is a decision or an input datum; opening a decision's table locks that decision, because a table row has no stable identity to lock. Acquiring what another participant holds is a 409 (ADR-0323)", tag: "Live Sessions", role: RoleModeler,
			req: jsonBody("Lock action", schemaObj(map[string]any{
				"participantId": tString(), "elementId": tString(), "action": tString(),
			}, "participantId", "elementId", "action")),
			status: http.StatusNoContent}},
		{"POST", "/api/v1/dmn-drafts/{id}/session/change", s.handleDraftSessionChange(s.dmnDraftSession()), apiOp{
			summary: "Broadcast an element change to a decision draft's live session participants — relayed live, not persisted (ADR-0323)", tag: "Live Sessions", role: RoleModeler,
			req: jsonBody("Element change", schemaObj(map[string]any{
				"participantId": tString(), "elementId": tString(), "xml": tString(),
			}, "participantId", "elementId")),
			status: http.StatusNoContent}},

		{"POST", "/api/v1/forms", s.handleSaveForm, apiOp{
			summary: "Save a form definition. \"from\" names the form being edited (empty for a never-saved one): a changed id then renames the form instead of leaving a second copy behind, and a save onto an id another form already holds is refused with 409 (ADR-0222). Omit \"from\" for the plain upsert-by-id an import or an agent wants. \"projectId\" names the application: a new form needs one, and a save without it keeps the one the form is in (ADR-0544)", tag: "Forms", role: RoleModeler, req: jsonBody("Form", tObject()), resp: jsonBody("Saved form", tObject())}},
		{"GET", "/api/v1/forms", s.handleListForms, apiOp{
			summary: "List form definitions", tag: "Forms", role: roleAny, resp: jsonBody("Forms", tArray())}},
		{"GET", "/api/v1/form-data/sources", s.formLookup.HandleSources, apiOp{
			summary: "The remote data sources a form's directory field can name, what each lets a field search, filter and show, and the Workers of those types with whether each allows forms to search through it (ADR-0473)", tag: "Forms", role: RoleModeler,
			resp: jsonBody("Sources and Workers", tObject())}},
		{"GET", "/api/v1/form-data/decisions", s.formDecision.HandleList, apiOp{
			summary: "The decisions a select, radio group, checklist or tag list can take its options from: every decision with a decision deployment that takes no inputs, for the form editor's picker (ADR-0511)", tag: "Forms", role: RoleModeler,
			resp: jsonBody("Decisions", tObject())}},
		// RoleModeler, like POST /api/v1/decisions/evaluate: an author asks a decision
		// about inputs of their own choosing, for a form that may not be saved yet.
		{"POST", "/api/v1/form-data/decisions/{decisionId}/options", s.formDecision.HandleEvaluate, apiOp{
			summary: "The options a decision answers for the inputs the form editor gives: the newest decision deployment evaluated, its list normalized as form-js normalizes a field's options ({label, value}), and how many entries are no option. 404 not_deployed, 422 unbound_input, evaluation_failed or not_a_list (ADR-0511)", tag: "Forms", role: RoleModeler,
			req:  jsonBody("The decision's inputs", schemaObj(map[string]any{"inputs": tObject()})),
			resp: jsonBody("Options", tObject())}},
		// roleAny, like GET /api/v1/forms/{id}: whoever may read the form may ask what one
		// of its fields offers. Which decision and which inputs is the stored form's; the
		// request carries only the values of the fields it binds.
		// roleAny, like the options route above, but only for a signed-in person: the
		// check asks a Worker's credential, so nobody anonymous reaches it (ADR-0519).
		{"POST", "/api/v1/forms/{id}/fields/{field}/availability", s.handleFormFieldAvailability, apiOp{
			summary: "Whether the name typed into one field of a stored form is still free: every source the field's atlasAvailability block names — Entra groups and deleted groups by alias, Exchange recipients by alias, a SharePoint site at the field's host and managed path, a SharePoint Server site under the farm Worker's own web application — is asked through its Worker, and the answer is available=true only when none holds it. The request names only the value; which Workers and where is the stored form's. Nothing is written anywhere. 400 invalid_value for a name the sources cannot hold, 403 forbidden for a Worker that does not allow forms to ask through it, 404 not_found, 429 rate_limited, 503/504 when no Worker Instance answers (ADR-0519)", tag: "Forms", role: roleAny,
			req:  jsonBody("The typed value", schemaObj(map[string]any{"value": tString()})),
			resp: jsonBody("Availability", tObject())}},
		{"POST", "/api/v1/forms/{id}/fields/{field}/options", s.handleFormFieldOptions, apiOp{
			summary: "The options one field of a stored form takes from a decision, for the values chosen in the fields its inputs are bound to — a group, then its members. The request names only those fields' values; a value from a field with fixed choices must be one of them. 404 not_found, 400 invalid_query, 422 as the decision cannot answer (ADR-0511)", tag: "Forms", role: roleAny,
			req:  jsonBody("The values of the bound fields", schemaObj(map[string]any{"values": tObject()})),
			resp: jsonBody("Options", tObject())}},
		{"GET", "/api/v1/forms/{id}/availability", s.handleFormIDAvailability, apiOp{
			summary: "Report whether a form id is free — the live check behind the form editor's ID field, so a collision shows while the id is typed rather than at Save", tag: "Forms", role: RoleModeler, resp: jsonBody("Availability", tObject())}},
		{"GET", "/api/v1/forms/{id}", s.handleGetForm, apiOp{
			summary: "Fetch a form definition", tag: "Forms", role: roleAny, resp: jsonBody("Form", tObject())}},
		{"DELETE", "/api/v1/forms/{id}", s.handleDeleteForm, apiOp{
			summary: "Delete a form definition", tag: "Forms", role: RoleModeler, resp: jsonBody("Deleted id", tObject())}},

		// Writing a form from a description, and from the process it belongs to
		// (ADR-0260). Design-time authoring: it asks the agent
		// Worker an operator already configured (ADR-0255) and stores nothing — what
		// comes back is a proposal the author reads in the editor and saves through
		// the ordinary save path above, or does not.
		// The capability probe sits a segment deeper than the generation itself, so
		// that neither route can shadow GET /api/v1/forms/{id}: a form whose author
		// named it "generate" is unlikely and would otherwise be unreadable.
		{"GET", "/api/v1/forms/generate/workers", s.formGen.HandleCapability, apiOp{
			summary: "Report whether an AI Worker is configured to generate forms, and which ones may be named — what the editor asks before it offers the affordance at all",
			tag:     "Forms", role: RoleModeler, resp: jsonBody("Generation capability", tObject())}},
		{"POST", "/api/v1/forms/generate", s.formGen.HandleGenerate, apiOp{
			summary: "Generate a form-js schema from a description and, when a process is named, from that process's own documentation, steps and variable names. Nothing is stored: the schema is returned for the author to review and save",
			tag:     "Forms", role: RoleModeler,
			req: jsonBody("Generation request", schemaObj(map[string]any{
				"description": tString(), "worker": tString(), "model": tString(),
				"processId": tString(), "elementId": tString(), "formId": tString(), "schema": tObject(),
			})),
			resp: jsonBody("Generated form", tObject())}},

		// Panorama architecture models (ADR-0189) are application-owned Open Group
		// ArchiMate Model Exchange documents. Metadata and XML travel separately so a
		// listing never hauls every landscape document through the browser.
		{"POST", "/api/v1/panorama/validate", s.panorama.HandleValidate, apiOp{
			summary: "Validate an ArchiMate Open Exchange document without storing it (ADR-0189)", tag: "Panorama", role: RoleModeler,
			req: xmlBody("ArchiMate Open Exchange XML"), resp: jsonBody("Validation result", tObject())}},
		// The derived landscape mesh (ADR-0211): computed from this server's own
		// resources per requesting principal, never stored, and never mixed into the
		// ArchiMate documents above. Its status block declares which of ADR-0189 §6's
		// observation states this build cannot produce, so a consumer knows what the
		// absence of a finding is worth, and observedAt says when the landscape was
		// read — a consumer that renders this picture into a file has to put that
		// date in the file (ADR-0211 §10), and only the server can supply it.
		{"GET", "/api/v1/panorama/mesh", s.panoramaMesh.HandleGraph, apiOp{
			summary: "Derive the landscape mesh from this server's resources with severity, filtered for the caller (ADR-0211). Pass drafts=1 to include saved-but-not-deployed diagrams, which are left out by default so the size budget is spent on what this server actually runs. Pass view=products for the product map instead: the service catalogue, what each product is assembled from, and the processes that provision it — the two are separate pictures because a catalogue on the landscape would spend the size budget of everybody reading the estate", tag: "Panorama", role: RoleModeler,
			resp: jsonBody("Derived landscape graph", tObject())}},
		// The estate altitude (ADR-0402): one node per domain — this
		// runtime and every deployment target — joined where a promotion recorded a
		// join. An altitude *above* the landscape rather than the landscape repeated,
		// because eight domains at the mesh's measured node budget is a hairball by
		// arithmetic while every individual picture stays inside its budget.
		//
		// Read by the same right that reads the landscape, and every domain on it is as
		// wide as the credential that drew it: the local one as wide as the caller, a
		// peer as wide as the target's stored credential, with both the credential and
		// what it could not see stated on the domain (ADR-0410). It is deliberately not
		// in the `landscape` API scope: that scope exists so a peer can be handed the
		// narrowest credential that answers a starmap read, and an estate of estates is
		// a recursion this altitude refuses.
		{"GET", "/api/v1/panorama/estate", s.handlePanoramaEstate, apiOp{
			summary: "Derive the estate: one node per domain — this runtime and every configured deployment target — joined where a promotion recorded a join (ADR-0402). Each domain carries how many landscape nodes it holds, how many of those its credential could not see, and which credential drew it; a peer that answered and does not serve a starmap read is reported as a version boundary rather than as a fault", tag: "Panorama", role: RoleModeler,
			resp: jsonBody("Derived estate graph", tObject())}},
		// The vocabularies the landscape can be drawn in, with each one's mapping and
		// what it drops (ADR-0211 §8). Served rather than duplicated in the browser:
		// the picture's labels, its image export's stamp and the ArchiMate document
		// below all read this one table, and copies of it would drift apart.
		{"GET", "/api/v1/panorama/notations", s.panoramaMesh.HandleNotations, apiOp{
			summary: "List the notations the derived landscape can be projected into, with mapping and loss (ADR-0211)", tag: "Panorama", role: RoleModeler,
			resp: jsonBody("Notation mappings", tArray())}},
		// The same landscape as an ArchiMate Open Exchange document. A *model* export
		// in ADR-0211 §10's sense — structure only, no observation state — and it says
		// in its own documentation that it was generated rather than drawn.
		{"GET", "/api/v1/panorama/mesh/archimate", s.panoramaMesh.HandleArchiMate, apiOp{
			summary: "Export the derived landscape as an ArchiMate Open Exchange document, filtered for the caller (ADR-0211)", tag: "Panorama", role: RoleModeler,
			resp: xmlBody("ArchiMate Open Exchange XML")}},
		{"GET", "/api/v1/panorama/models", s.panorama.HandleList, apiOp{
			summary: "List application-owned Panorama model metadata visible to the caller (ADR-0189)", tag: "Panorama", role: RoleModeler,
			resp: jsonBody("Panorama models", tArray())}},
		{"POST", "/api/v1/panorama/models", s.panorama.HandleCreate, apiOp{
			summary: "Import an ArchiMate Open Exchange document as a Panorama model (ADR-0189)", tag: "Panorama", role: RoleModeler,
			status: http.StatusCreated,
			req: jsonBody("Panorama model import", schemaObj(map[string]any{
				"applicationId": tString(), "name": tString(), "notation": tString(), "xml": tString(),
			}, "applicationId", "xml")), resp: jsonBody("Created Panorama model metadata", tObject())}},
		{"GET", "/api/v1/panorama/models/{id}", s.panorama.HandleGet, apiOp{
			summary: "Fetch Panorama model metadata without its XML (ADR-0189)", tag: "Panorama", role: RoleModeler,
			resp: jsonBody("Panorama model metadata", tObject())}},
		{"PUT", "/api/v1/panorama/models/{id}", s.panorama.HandleUpdate, apiOp{
			summary: "Update a Panorama model using optimistic revision matching (ADR-0189)", tag: "Panorama", role: RoleModeler,
			req: jsonBody("Panorama model update", schemaObj(map[string]any{
				"expectedRevision": tInteger(), "name": tString(), "xml": tString(),
			}, "expectedRevision")), resp: jsonBody("Updated Panorama model metadata", tObject())}},
		{"DELETE", "/api/v1/panorama/models/{id}", s.panorama.HandleDelete, apiOp{
			summary: "Delete a Panorama model (ADR-0189)", tag: "Panorama", role: RoleModeler, status: http.StatusNoContent}},
		// Atlas bindings (ADR-0189 §4): which Atlas resource an ArchiMate element
		// refers to. Read resolves ids to names for this caller; write sets one key
		// on one element and leaves the rest of the document byte-for-byte alone.
		// The C4 projection (ADR-0211 §8). Read-only by construction: ArchiMate stays
		// the only authored notation, and there is deliberately no write counterpart.
		{"GET", "/api/v1/panorama/models/{id}/c4", s.panorama.HandleC4, apiOp{
			summary: "Project a Panorama model into C4, reporting what the mapping cannot express (ADR-0211)", tag: "Panorama", role: RoleModeler,
			resp: jsonBody("C4 projection", tObject())}},
		// The observation projection (ADR-0189 §6): the same bindings, read for what
		// the instance is doing rather than for names. It writes nothing — the stored
		// document is never mutated by observing it — and it is a separate route from
		// the model so a caller who wants the drawing does not pay for a scan of
		// every live instance.
		{"GET", "/api/v1/panorama/models/{id}/observations", s.panorama.HandleObservations, apiOp{
			summary: "Observe what a Panorama model's bound atlas resources are currently doing (ADR-0189)",
			tag:     "Panorama", role: RoleModeler,
			resp: jsonBody("Observation document", tObject())}},
		// What has been seen to change (ADR-0189 P5). A separate route from the
		// observations because the two cost different things: "what is happening"
		// reads the engine, "what changed" reads what previous answers established.
		{"GET", "/api/v1/panorama/models/{id}/drift", s.panorama.HandleDrift, apiOp{
			summary: "What has been seen to change about a Panorama model's bound resources, newest first (ADR-0189)",
			tag:     "Panorama", role: RoleModeler,
			resp: jsonBody("Drift journal", tObject())}},
		// Historical context from stores outside Atlas (ADR-0189 P5b). Element-scoped
		// because every bound value costs a query against somebody else's cluster,
		// and a model-wide answer would multiply that by the whole landscape.
		{"GET", "/api/v1/panorama/models/{id}/context", s.panorama.HandleContext, apiOp{
			summary: "Read historical context for one element from the stores outside atlas (ADR-0189)",
			tag:     "Panorama", role: RoleModeler,
			resp: jsonBody("Historical context document", tObject())}},
		// The authoring subset (ADR-0189 §2): the palette and the relationship matrix
		// the canvas enforces. Served rather than duplicated in the browser, so the
		// rule the canvas applies during a drag and the rule the server applies on
		// write cannot disagree.
		{"GET", "/api/v1/panorama/subset", s.panorama.HandleSubset, apiOp{
			summary: "The ArchiMate element and relationship subset atlas can author (ADR-0189)",
			tag:     "Panorama", role: RoleModeler,
			resp: jsonBody("Authoring subset and relationship matrix", tObject())}},
		// Moving shapes on a view (ADR-0189 §2). Separate from the model update
		// because it can do exactly one thing: the canvas sends what moved, never a
		// document, so a browser's serialiser can never rewrite somebody's model.
		{"PUT", "/api/v1/panorama/models/{id}/layout", s.panorama.HandleSetLayout, apiOp{
			summary: "Write new positions for shapes on a Panorama view (ADR-0189)",
			tag:     "Panorama", role: RoleModeler,
			req:  jsonBody("Moved shapes and the revision they were read at", tObject()),
			resp: jsonBody("The updated model summary", tObject())}},
		// Creating content (ADR-0189 §2). Two routes rather than one: adding a box and
		// joining two boxes fail in different ways and refuse for different reasons.
		// Neither takes a document — the canvas sends what it did, and the server
		// writes it, so §2's round-trip guarantee stays where the document is.
		{"POST", "/api/v1/panorama/models/{id}/elements", s.panorama.HandleAddElement, apiOp{
			summary: "Create an ArchiMate element and place it on a view (ADR-0189)",
			tag:     "Panorama", role: RoleModeler,
			req:  jsonBody("The element to create and where it goes", tObject()),
			resp: jsonBody("The updated model and the shape's identifier", tObject())}},
		{"POST", "/api/v1/panorama/models/{id}/relationships", s.panorama.HandleAddRelationship, apiOp{
			summary: "Draw a relationship between two elements on a view, within the authoring subset (ADR-0189)",
			tag:     "Panorama", role: RoleModeler,
			req:  jsonBody("The relationship to draw", tObject()),
			resp: jsonBody("The updated model and the relationship's identifier", tObject())}},
		{"GET", "/api/v1/panorama/models/{id}/bindings", s.panorama.HandleBindings, apiOp{
			summary: "Resolve a Panorama model's atlas bindings for the caller (ADR-0189)", tag: "Panorama", role: RoleModeler,
			resp: jsonBody("Resolved atlas bindings", tObject())}},
		{"GET", "/api/v1/panorama/models/{id}/bindings/candidates", s.panorama.HandleBindingCandidates, apiOp{
			summary: "List the atlas resources the caller may bind one key to (ADR-0189)", tag: "Panorama", role: RoleModeler,
			resp: jsonBody("Binding candidates", tObject())}},
		{"PUT", "/api/v1/panorama/models/{id}/bindings", s.panorama.HandleSetBinding, apiOp{
			summary: "Set one atlas binding on one ArchiMate element (ADR-0189)", tag: "Panorama", role: RoleModeler,
			req: jsonBody("Binding assignment", schemaObj(map[string]any{
				"expectedRevision": tInteger(), "elementId": tString(), "key": tString(), "values": tArray(),
			}, "expectedRevision", "elementId", "key")), resp: jsonBody("Updated Panorama model metadata", tObject())}},
		{"GET", "/api/v1/panorama/models/{id}/xml", s.panorama.HandleXML, apiOp{
			summary: "Export a Panorama model as its original ArchiMate Open Exchange XML (ADR-0189)", tag: "Panorama", role: RoleModeler,
			resp: xmlBody("ArchiMate Open Exchange XML")}},
		{"GET", "/api/v1/data-objects", s.handleDataObjectsAcrossInstances, apiOp{
			summary: "The data-centric index: which instances carry which data, newest instance first — the landscape read from the data's side rather than the process's. Filter with ?class= (the declared itemSubjectRef type) and ?key= (the business key, which is what makes a datum the same one across processes); ?history=true also sweeps finished instances. The answer says how many instances it examined and whether a bound stopped it", tag: "Information model", role: RoleOperator,
			resp: jsonBody("Data objects across instances", tObject())}},
		{"GET", "/api/v1/infomodel/subset", s.infomodel.HandleSubset, apiOp{
			summary: "Read the information model's authoring subset — the class kinds, association kinds, primitive types and multiplicities this build authors, the matrix of what may be drawn between what, and what it deliberately does not author (ADR-0230)", tag: "Information model", role: RoleModeler,
			resp: jsonBody("Authoring subset", tObject())}},
		{"POST", "/api/v1/infomodel/validate", s.infomodel.HandleValidate, apiOp{
			summary: "Judge an information-model document that has not been saved, and store nothing: the same verdict a write is checked against, asked of a document you are still holding. An invalid document is a 200 carrying findings rather than an error, because a model mid-edit is expected to be invalid. It reads no stored model, so it discloses nothing about what exists", tag: "Information model", role: RoleModeler,
			req: jsonBody("Information model content", schemaObj(map[string]any{
				"classes": tArray(), "associations": tArray(), "stores": tArray(),
			})),
			resp: jsonBody("The verdict, and what it is based on", tObject())}},
		{"GET", "/api/v1/infomodel/models", s.infomodel.HandleList, apiOp{
			summary: "List information models — the UML class-diagram documents that give a BPMN data object's itemSubjectRef a type to resolve against; filter with ?applicationId=", tag: "Information model", role: RoleModeler,
			resp: jsonBody("Information models", tArray())}},
		{"GET", "/api/v1/infomodel/difference", s.handleModelDifference, apiOp{
			summary: "Read the difference between what an application's processes build and what its information model plans — grouped as planned-but-not-built (the backlog) and built-but-not-described, with what derivation cannot see excluded and named. A reading over both, written to neither (?applicationId= required)", tag: "Information model", role: RoleModeler,
			resp: jsonBody("Difference between the built and the planned model", tObject())}},
		{"GET", "/api/v1/infomodel/derived", s.handleDerivedModel, apiOp{
			summary: "Derive an application's information model from the processes that use it — the classes their data objects carry, the members their writes target, and the states and transitions they actually reach, with what could not be read (a business key above all) stated beside it. A reading of what is built, never written into an authored model (?applicationId= required)", tag: "Information model", role: RoleModeler,
			resp: jsonBody("Derived information model", tObject())}},
		{"GET", "/api/v1/infomodel/classes", s.handleInfomodelCatalog, apiOp{
			summary: "The class catalogue: every business object, value type and enumeration across the information models you may view, with how many processes use each, which members and states they touch, and how many places the vocabulary itself uses it. One list across applications, because a vocabulary maintained per application is still one vocabulary; filter with ?applicationId=", tag: "Information model", role: RoleModeler,
			resp: jsonBody("Every modelled class, with where each is used", tArray())}},
		{"POST", "/api/v1/infomodel/models", s.infomodel.HandleCreate, apiOp{
			summary: "Start an empty information model for a process application", tag: "Information model", role: RoleModeler,
			req: jsonBody("New information model", schemaObj(map[string]any{
				"applicationId": tString(), "name": tString(), "documentation": tString(),
			}, "applicationId", "name")),
			resp: jsonBody("Information model", tObject()), status: http.StatusCreated}},
		{"POST", "/api/v1/infomodel/import", s.infomodel.HandleImport, apiOp{
			summary: "Import a UML class diagram as a new information model: atlas's own JSON, or the XMI 2.5.1 a UML tool exports. It goes through the same subset the canvas writes through, so anything outside it is dropped with a note naming the element; dryRun reports what an import would do and stores nothing (ADR-0232)", tag: "Information model", role: RoleModeler,
			req: jsonBody("Document to import", schemaObj(map[string]any{
				"applicationId": tString(), "name": tString(), "documentation": tString(),
				"format": tString(), "document": tString(), "dryRun": tBool(),
			}, "applicationId", "document")),
			resp: jsonBody("Import result: the notes, the validation verdict, and either the preview or the stored model", tObject()), status: http.StatusCreated}},
		{"GET", "/api/v1/infomodel/models/{id}", s.infomodel.HandleGet, apiOp{
			summary: "Read one information model whole — its classes, their attributes and business keys, its associations, and the validation verdict on all of it", tag: "Information model", role: RoleModeler,
			resp: jsonBody("Information model", tObject())}},
		{"PUT", "/api/v1/infomodel/models/{id}", s.infomodel.HandleUpdate, apiOp{
			summary: "Replace an information model's content. The whole document is sent; a model that does not validate is refused with its findings, and a stale revision is refused as a conflict", tag: "Information model", role: RoleModeler,
			req: jsonBody("Information model content", schemaObj(map[string]any{
				"name": tString(), "documentation": tString(), "classes": tArray(),
				"associations": tArray(), "stores": tArray(), "revision": tInteger(),
			})),
			resp: jsonBody("Information model", tObject())}},
		{"DELETE", "/api/v1/infomodel/models/{id}", s.infomodel.HandleDelete, apiOp{
			summary: "Delete an information model", tag: "Information model", role: RoleModeler,
			status: http.StatusNoContent}},
		{"GET", "/api/v1/infomodel/models/{id}/schema", s.infomodel.HandleSchema, apiOp{
			summary: "Project one class (?class=Order) to a JSON Schema — the derived, read-only contract a value of that class is checked against, together with what the projection could not carry", tag: "Information model", role: RoleModeler,
			resp: jsonBody("JSON Schema projection", tObject())}},
		{"GET", "/api/v1/infomodel/models/{id}/usage", s.handleInfomodelUsage, apiOp{
			summary: "Where one class (?class=Order) is used and how: every deployed process that declares, reads, writes or stores it — with the element, the member a write targets and the state it moves the object into — plus every place the vocabulary itself uses it (an attribute typed with it, an association, a lifecycle taking its states from it, a store holding it). Computed on every call and stored nowhere", tag: "Information model", role: RoleModeler,
			resp: jsonBody("Where one class is used, and how", tObject())}},

		// The business architecture (ADR-0305):
		// what the organisation must be able to do, above the processes that do it.
		// Design-time. Reading is open to every signed-in identity on purpose — a
		// capability map exists to cross the silos an application scope draws — while the
		// landscape each read is resolved against is still filtered by that scope.
		{"GET", "/api/v1/business-architecture/subset", s.capabilities.HandleSubset, apiOp{
			summary: "Read the business-architecture vocabularies this build accepts — capability states, interface kinds, resource kinds, realization kinds, KPI directions, SLA scopes, the gap-report finding kinds and the key pattern — plus the statement that capabilities have no hierarchy",
			tag:     "Business architecture", role: roleAny,
			resp: jsonBody("Authoring subset", tObject())}},
		{"GET", "/api/v1/business-architecture/gaps", s.capabilities.HandleGaps, apiOp{
			summary: "Compare the whole capability map against what this server runs: capabilities nothing realizes (the work still done by hand), realizations pointing at what is not here, deployed processes no capability claims, value-stream stages with no capability, dependencies naming no capability, and a call activity crossing into another capability's process that the caller never declared. Computed, never stored, and it says how much the caller's access hid from it",
			tag:     "Business architecture", role: roleAny,
			resp: jsonBody("Gap report", tObject())}},
		{"GET", "/api/v1/capabilities", s.capabilities.HandleListCapabilities, apiOp{
			summary: "List business capabilities. Filter with ?tag= (the only classification there is), ?state=, ?q= over name and key, ?realized=false — the adoption backlog, everything nothing currently does — and ?stale=true, its twin: everything nobody has confirmed within the installation's horizon",
			tag:     "Business architecture", role: roleAny,
			resp: jsonBody("Capabilities", tArray())}},
		{"POST", "/api/v1/capabilities", s.capabilities.HandleCreateCapability, apiOp{
			summary: "File a business capability: what has to be done, stated independently of how. A capability nothing realizes yet is valid and expected — it is the row the gap report counts",
			tag:     "Business architecture", role: RoleModeler,
			req: jsonBody("Capability", schemaObj(map[string]any{
				"key": tString(), "name": tString(), "summary": tString(), "scope": tString(),
				"inputs": tArray(), "outputs": tArray(), "owner": tObject(), "resources": tArray(),
				"realizations": tArray(), "requires": tArray(), "kpis": tArray(), "slas": tArray(),
				"tags": tArray(), "state": tString(),
			}, "key", "name")),
			resp: jsonBody("Capability", tObject()), status: http.StatusCreated}},
		{"GET", "/api/v1/capabilities/{key}", s.capabilities.HandleGetCapability, apiOp{
			summary: "Read one business capability whole", tag: "Business architecture", role: roleAny,
			resp: jsonBody("Capability", tObject())}},
		{"PUT", "/api/v1/capabilities/{key}", s.capabilities.HandleUpdateCapability, apiOp{
			summary: "Replace a capability's content. The whole record is sent; a stale revision is refused as a conflict, and the key cannot change because it is the identity every requires and value-stream stage names",
			tag:     "Business architecture", role: RoleModeler,
			req:  jsonBody("Capability", tObject()),
			resp: jsonBody("Capability", tObject())}},
		{"DELETE", "/api/v1/capabilities/{key}", s.capabilities.HandleDeleteCapability, apiOp{
			summary: "Delete a capability. It does not cascade and does not refuse: the answer names the dependencies and value-stream stages now pointing at nothing",
			tag:     "Business architecture", role: RoleModeler,
			resp: jsonBody("What the delete left dangling", tObject())}},
		{"POST", "/api/v1/capabilities/{key}/confirmation", s.capabilities.HandleConfirmCapability, apiOp{
			summary: "Record that somebody has read this capability and says it still describes reality. It is its own call and no edit sets it: a save that refreshed the date would let a typo fix assert that the owner, the scope and every SLA had been re-read. Optionally name who was asked and what the review found — the confirmer is almost never the owner, and a confirmation that names nobody says so rather than implying otherwise",
			tag:     "Business architecture", role: RoleModeler,
			req: jsonBody("Confirmation", schemaObj(map[string]any{
				"with": tString(), "note": tString(),
			})),
			resp: jsonBody("The confirmation, with the horizon it was judged against", tObject())}},
		{"GET", "/api/v1/capabilities/{key}/coverage", s.capabilities.HandleCoverage, apiOp{
			summary: "Resolve one capability against this server: what actually does it (with the deployed version and running instances, resolved now and stored nowhere), what it depends on and what those have promised, who depends on it, and which value-stream stages it performs. The KPIs and SLAs it carries are declarations — the answer says so",
			tag:     "Business architecture", role: roleAny,
			resp: jsonBody("Coverage", tObject())}},
		{"GET", "/api/v1/capabilities/{key}/measurement", s.capabilities.HandleMeasurement, apiOp{
			summary: "Measure one capability against what actually ran: the outcome distribution and cancellation counts from the maintained per-element counters (all-time, because a counter holds a total and not a series), cycle time over the window, and each declared SLA's attainment where it carries a machine-readable thresholdSeconds. ?windowDays= is required and at most 400 — an unbounded reading costs seconds at volume, which is what the measurement behind ADR-0305 established. Every figure says which basis it rests on, and every declared figure atlas could not compute is listed with the reason",
			tag:     "Business architecture", role: roleAny,
			resp: jsonBody("Measurement", tObject())}},
		{"GET", "/api/v1/value-streams", s.capabilities.HandleListValueStreams, apiOp{
			summary: "List value streams — the ordered activity that meets a customer need, whose stages name the capabilities performing them; filter with ?tag= and ?stale=true",
			tag:     "Business architecture", role: roleAny,
			resp: jsonBody("Value streams", tArray())}},
		{"POST", "/api/v1/value-streams", s.capabilities.HandleCreateValueStream, apiOp{
			summary: "File a value stream with its ordered stages",
			tag:     "Business architecture", role: RoleModeler,
			req: jsonBody("Value stream", schemaObj(map[string]any{
				"key": tString(), "name": tString(), "description": tString(),
				"owner": tObject(), "stages": tArray(), "kpis": tArray(), "tags": tArray(),
			}, "key", "name")),
			resp: jsonBody("Value stream", tObject()), status: http.StatusCreated}},
		{"GET", "/api/v1/value-streams/{key}", s.capabilities.HandleGetValueStream, apiOp{
			summary: "Read one value stream whole", tag: "Business architecture", role: roleAny,
			resp: jsonBody("Value stream", tObject())}},
		{"PUT", "/api/v1/value-streams/{key}", s.capabilities.HandleUpdateValueStream, apiOp{
			summary: "Replace a value stream's content; a stale revision is refused as a conflict and the key cannot change",
			tag:     "Business architecture", role: RoleModeler,
			req:  jsonBody("Value stream", tObject()),
			resp: jsonBody("Value stream", tObject())}},
		{"POST", "/api/v1/value-streams/{key}/confirmation", s.capabilities.HandleConfirmValueStream, apiOp{
			summary: "Record that somebody has read this value stream and says it still describes reality — the twin of a capability's confirmation, for the same reason: a stream's owner and KPIs decay exactly as a capability's do",
			tag:     "Business architecture", role: RoleModeler,
			req: jsonBody("Confirmation", schemaObj(map[string]any{
				"with": tString(), "note": tString(),
			})),
			resp: jsonBody("The confirmation, with the horizon it was judged against", tObject())}},
		{"DELETE", "/api/v1/value-streams/{key}", s.capabilities.HandleDeleteValueStream, apiOp{
			summary: "Delete a value stream", tag: "Business architecture", role: RoleModeler,
			status: http.StatusNoContent}},

		{"POST", "/api/v1/public-links", s.handleCreatePublicLink, apiOp{
			summary: "Publish a process: mint a public start link (ADR-0029)", tag: "Forms", role: RoleModeler,
			req:  jsonBody("Target", schemaObj(map[string]any{"processId": tString()}, "processId")),
			resp: jsonBody("Public link", tObject())}},
		{"GET", "/api/v1/public-links", s.handleListPublicLinks, apiOp{
			summary: "List public start links", tag: "Forms", role: RoleModeler, resp: jsonBody("Public links", tArray())}},
		{"DELETE", "/api/v1/public-links/{token}", s.handleRevokePublicLink, apiOp{
			summary: "Revoke a public start link", tag: "Forms", role: RoleModeler, resp: jsonBody("Revoked token", tObject())}},

		// The self-service shop's catalogue
		// (ADR-0312). Publishing is where the work
		// happens: a release proves the graphs acyclic, resolves every process
		// binding, checks the translations and the ranks, and computes the wave
		// schedule an order follows — so ordering never interprets a graph, and a
		// modelling error surfaces for whoever published it rather than as an
		// incident for whoever orders at 23:00. Reading a catalogue is open to any
		// signed-in identity because a shop user browses one; changing it needs
		// the role that maintains them.
		{"GET", "/api/v1/catalogs", s.catalogs.HandleListCatalogs, apiOp{
			summary: "Every product catalogue, lowest rank first", tag: "Catalogue", role: roleAny,
			resp: jsonBody("Catalogues", tArray())}},
		{"POST", "/api/v1/catalogs", s.catalogs.HandleCreateCatalog, apiOp{
			summary: "Create a product catalogue", tag: "Catalogue", role: RoleProductManager,
			req: jsonBody("Catalogue", schemaObj(map[string]any{
				"texts": tObject(), "rank": tInteger(), "languages": tArray(),
				"items": tArray(), "groups": tArray(),
			})),
			resp: jsonBody("The created catalogue", tObject())}},
		{"POST", "/api/v1/catalogs/import", s.catalogs.HandleImportDocument, apiOp{
			summary: "Import a whole shop as one document (ADR-0436): catalogues, the products they maintain and offer, and the edges between them, with optional `publish`. All or nothing — every id, authority and, when publishing, every publish problem is checked before the first write, and a refused document writes nothing and answers every problem at once (400 for the document itself, 403 for a catalogue you do not maintain, 422 for what publishing would refuse, 409 if the store moved during the import). IDs are the document's own, so importing it again finds what the first import created, and changes nothing that is as the document has it: no record is written again and no catalogue released again unless the import changed it or a product it offers. Each catalogue, product and process is compared with this server's and with the version the last import brought: one still as the last import left it and newer in the document is taken (behind), one edited here and as before in the document is kept (ahead). Work done here is not replaced unasked: one that both sides moved, or that no import brought yet, is written only when ?overwrite= names it (catalog:<id>, product:<id>, process:<id>, comma-separated, * for every one ?keep= does not name) and left as it is when ?keep= names it; one named in neither stops the import with 409, its problems, `undecided` and the plan (`artifacts`, each with its status new, unchanged or changed). ?dryRun=true answers the plan and writes nothing (ADR-0467). A theme, a logo and pictures are not part of a document. A catalogue a person's grant for `…/shop` of a connected system imports is marked `maintainedIn` that system — `{client, name, url}`, the client and its name from the grant and `url` from the document's `catalogs[].maintainedIn.url`, which must be https or left out (422); through anything else the document's `maintainedIn` is ignored, and a catalogue maintained in a system, or a product whose home it is, is refused with 409 and a problem carrying `maintainedIn`, unless the import comes through that system's own grant (ADR-0565). `?into=<catalogue>` imports a document of products alone into a catalogue you maintain (ADR-0451): every product is offered there, one new to this server is homed there, one it already has keeps its home, and the document's `edges` are added to that catalogue. `processes` — {id, xml} each, as an export carries them — are checked with the rest and deployed before anything else is written, through the same door as POST /api/v1/deployments, which needs the modeler role as well (403 without it); a process whose newest deployed version is the document's model already is left as it is. A catalogue refused after its processes deployed leaves them deployed, and the answer names them", tag: "Catalogue", role: RoleProductManager,
			req: jsonBody("Catalogue document: {catalogs, products, edges, processes, publish}", schemaObj(map[string]any{
				"catalogs": tArray(), "products": tArray(), "edges": tArray(), "processes": tArray(), "publish": tBool(),
			})),
			resp: jsonBody("What was created and updated, as catalog:<id> and product:<id>, the releases published, and the processes deployed and left unchanged", tObject())}},
		{"GET", "/api/v1/catalogs/import/mappings", s.handleListPackageMappings, apiOp{
			summary: "This installation's table of names for the packages it imports (ADR-0467): for each kind (group, user, account) and name a package gives, the principal it means here — a group's or user's id, an account's username — with its name here and whether it still exists. The package import reads it before the directory, so a name chosen once is not asked again", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("The table", tArray())}},
		{"POST", "/api/v1/catalogs/import/mappings", s.handleSetPackageMappings, apiOp{
			summary: "Add to or change this installation's table of names (ADR-0467): body {mappings: [{kind, answer, id}]}, kind group, user or account, answer the name a package gives, id the principal it means here (an account by username, ignoring case). Every entry is checked before any is written; one naming a principal this server does not have is refused with 422. An entry of the same kind and name is replaced. Answers the table", tag: "Catalogue", role: RoleProductManager,
			req:  jsonBody("Entries", schemaObj(map[string]any{"mappings": tArray()}, "mappings")),
			resp: jsonBody("The table", tArray())}},
		{"DELETE", "/api/v1/catalogs/import/mappings", s.handleDeletePackageMapping, apiOp{
			summary: "Remove one entry of this installation's table of names, by ?kind= and ?answer= (ADR-0467)", tag: "Catalogue", role: RoleProductManager, status: http.StatusNoContent}},
		{"POST", "/api/v1/catalogs/import/answers", s.handlePackageAnswers, apiOp{
			summary: "Answer an application package's questions before its catalogue document is imported (ADR-0467): body {document, questions, answers, chosen} — katalog.json, fragen.json, antworten.json, and what the person chose instead. Each question is answered by the choice, else by this installation's table of names for the packaged answer (GET /api/v1/catalogs/import/mappings) while the principal it names exists, else from the directory: a group or user by id or by a name exactly one principal of that kind carries, an account by username or display name; anything else is taken as written. Answers the document with every {{question}} replaced (each value escaped as a JSON string), how each answer was taken, the questions the table answered (remembered) and the choices worth adding to it (learned), or 422 with every question it could not answer — unanswered, unknown, or ambiguous with the ids the name matches. Nothing is written; the filled document is imported through POST /api/v1/catalogs/import and its plan", tag: "Catalogue", role: RoleProductManager,
			req:  jsonBody("A package's catalogue document, questions and answers", schemaObj(map[string]any{"document": tObject(), "questions": tObject(), "answers": tObject()}, "document")),
			resp: jsonBody("The filled document, the resolved answers and notes", tObject())}},
		{"GET", "/api/v1/catalogs/{id}/document", s.catalogs.HandleExportCatalog, apiOp{
			summary: "Export a catalogue as the document POST /api/v1/catalogs/import takes (ADR-0451): the catalogue with every product it maintains or offers. What belongs to this installation is left out — the owner, revisions and times, the theme, the logo and pictures. `?processes=true` adds the BPMN of every process the products are bound to, as the newest version was deployed — Atlas's own approval and fulfilment models excepted, which every installation has — and names under `missingProcesses` any this server has not deployed. Only a maintainer exports: 404 for a catalogue you cannot see, 403 for one you only view", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("Catalogue document: {catalogs, products, processes, missingProcesses}", tObject())}},
		{"GET", "/api/v1/catalogs/{id}", s.catalogs.HandleGetCatalog, apiOp{
			summary: "One product catalogue", tag: "Catalogue", role: roleAny,
			resp: jsonBody("The catalogue", tObject())}},
		{"PATCH", "/api/v1/catalogs/{id}", s.catalogs.HandleUpdateCatalog, apiOp{
			summary: "Change what a catalogue offers: its products, the edges between them, its languages, rank and audience. Only the fields you send are changed — but `items`, `edges` and `members` are each replaced **whole**, so send the complete list and not an addition. Because that list is normally computed from one you read, optionally state the `revision` you read it at: the write is then refused with 409 unless the catalogue is still on it, which is what stops two maintainers adding a product a second apart from one erasing the other. `structured` opts the catalogue in to declared structure (ADR-0524): every product says whether it is a Marktleistung (`kind: offering`) or a service (`kind: service`), a Marktleistung includes at least one service and contains services only, a service has no parts and is offered only inside a Marktleistung, and a Marktleistung's `category` and `productGroup` are keys of the capability register, the product group one the category requires. Publishing refuses a structured catalogue that breaks any of it. Omitting it changes unconditionally. A catalogue maintained in another system (`maintainedIn`) is refused with 409 `{error, maintainedIn}`, as every write to it and to the products whose home it is — products, pictures, content links, publishing, the ArchiMate import, deleting for good — until an administrator takes it back with DELETE …/maintainer; its theme, logo and release pruning stay an administrator's (ADR-0565)", tag: "Catalogue", role: RoleProductManager,
			req: jsonBody("Catalogue changes", schemaObj(map[string]any{
				"texts": tObject(), "rank": tInteger(), "languages": tArray(),
				"items": tArray(), "groups": tArray(), "edges": tArray(),
				"members": tArray(), "revision": tInteger(), "structured": tBool(),
			})),
			resp: jsonBody("The updated catalogue", tObject())}},
		// Deleting for good (ADR-0469): ADR-0312 gives the catalogue
		// no delete, so this is an administrator's purge, on by default and refused on
		// a server started with --catalogue-purge=false — which a production
		// installation is. The GET answers what the DELETE would remove, and the DELETE
		// has to repeat the id it deletes.
		{"GET", "/api/v1/catalogs/{id}/deletion", s.handleCatalogDeletion, apiOp{
			summary: "What deleting a catalogue for good would remove (ADR-0469): its releases, its brand mark and every product whose home it is; the catalogues that would lose those products; the orders placed against its releases or carrying nothing but its products, and those that stay with lines withdrawn; how many running instances would be cancelled and how many holds of how many people would leave the inventory; the processes that stay deployed; and the warnings to read before confirming. `enabled` is false on a server started with --catalogue-purge=false. Answered whether or not it allows the purge, and nothing is changed",
			tag:     "Catalogue", role: RoleAdmin,
			resp: jsonBody("The purge plan", tObject())}},
		{"DELETE", "/api/v1/catalogs/{id}", s.handleDeleteCatalog, apiOp{
			summary: "Delete a catalogue for good, with everything GET …/deletion names (ADR-0469). Permanent and meant for a development or test installation: refused with 403 on a server started with --catalogue-purge=false (ATLAS_CATALOGUE_PURGE=false), which a production installation should be, and with 400 unless `?confirm=` repeats the catalogue id. Running instances working its orders are cancelled without undoing what they did in a target system, and holds leave the inventory without any deprovisioning. Answers the plan it carried out, with `done: true`",
			tag:     "Catalogue", role: RoleAdmin,
			resp: jsonBody("The purge carried out", tObject())}},
		// A catalogue maintained in another system
		// (ADR-0565): an administrator
		// takes it back, and it is maintained here again.
		{"DELETE", "/api/v1/catalogs/{id}/maintainer", s.handleTakeBackCatalog, apiOp{
			summary: "Take a catalogue back from the system it is maintained in (ADR-0565): clears `maintainedIn`, so the catalogue and the products whose home it is are maintained here again and every write refused with 409 while it was set goes through. That system's next publish of it is then compared like any import and asked about rather than written over. Recorded in the audit trail with the system it was taken from. A catalogue maintained here already is answered as it is. 404 for a catalogue you cannot see. Answers the catalogue", tag: "Catalogue", role: RoleAdmin,
			resp: jsonBody("The catalogue, maintained here", tObject())}},
		{"POST", "/api/v1/catalogs/{id}/releases", s.catalogs.HandlePublish, apiOp{
			summary: "Publish a catalogue: validate it and freeze a release, or answer with every problem that stops it (422)", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("The published release", tObject())}},
		{"GET", "/api/v1/catalogs/{id}/releases", s.catalogs.HandleListReleases, apiOp{
			summary: "A catalogue's releases, newest first. Query limit (a positive whole number) answers only that many of the newest, read without reading the rest: the shop asks for limit=1", tag: "Catalogue", role: roleAny,
			resp: jsonBody("Releases", tArray())}},
		// Pruning a catalogue's old releases (catalogpurge.go): the GET answers what
		// the POST would remove, and the POST has to repeat the id.
		{"GET", "/api/v1/catalogs/{id}/releases/pruning", s.handleReleasePruning, apiOp{
			summary: "What pruning a catalogue's releases would remove: every release that is neither the newest (what the shop offers) nor named by an order (whose approval, corrections, actions and reports read it back), and every release that stays with why. Nothing is changed",
			tag:     "Catalogue", role: RoleAdmin,
			resp: jsonBody("The prune plan", tObject())}},
		{"POST", "/api/v1/catalogs/{id}/releases/pruning", s.handlePruneReleases, apiOp{
			summary: "Prune a catalogue's releases: delete every release GET …/releases/pruning names, which is every release that is neither the newest nor named by an order. Permanent; touches no order, instance or hold. Refused with 400 unless `?confirm=` repeats the catalogue id. Answers the plan it carried out, with `done: true`",
			tag:     "Catalogue", role: RoleAdmin,
			resp: jsonBody("The prune plan carried out", tObject())}},
		{"GET", "/api/v1/catalogs/{id}/unpublished", s.catalogs.HandleUnpublished, apiOp{
			summary: "What publishing this catalogue would change for the people ordering: " +
				"products it would add, products the shop is still offering that it would " +
				"take away, and products edited since the release it is serving",
			tag: "Catalogue", role: roleAny,
			resp: jsonBody("The difference between the newest release and the catalogue", tObject())}},
		{"GET", "/api/v1/shop/reports", s.reports.HandleMyReports, apiOp{
			summary: "Which of the two reports that name people you may open (ADR-0515): `team`, how many accounts name you as their line manager, and `organisations`, the catalogues whose reporting groups you are a member of. The shop draws a tab for each and none for the rest. Reads no report and names nobody",
			tag:     "Catalogue", role: RoleUser,
			resp: jsonBody("The reports you may open", tObject())}},
		{"GET", "/api/v1/shop/team-report", s.reports.HandleTeamReport, apiOp{
			summary: "What your direct reports hold now and how their positions ordered in the period stand — the accounts that name you as their line manager (ADR-0470), one level, by name (ADR-0515 §3). Per person: every right held, with its origin, its start and end and the price its order line carried; per position: who ordered it for whom, its service level, lead time in working days and verdict (met, missed, overdue, open, awaitingApproval, failed, noPromise, unmeasured); and per product the same counts the product manager's report has, over these people only. ?from= and ?to= are order dates (YYYY-MM-DD, default the last 90 days); ?lang= names products; ?format=csv with ?kind=positions answers the positions, otherwise the rights held, as semicolon-separated CSV. 404 when no account names you. Every answer writes an audit line (event audit.report_names_read) before it is sent",
			tag:     "Catalogue", role: RoleUser,
			resp: jsonBody("Your team's rights and positions", tObject())}},
		{"GET", "/api/v1/shop/organisation-report", s.reports.HandleOrganisationReport, apiOp{
			summary: "What the audience of one catalogue (?catalog=) holds and has ordered, for one of its customer responsibles — a member of a group the catalogue names in reportingGroups (ADR-0515 §3). The audience is everybody to whom this catalogue is the one they see: reached by its groups and by no higher-ranked catalogue (ADR-0347). The answer has the team report's shape, by name, over the products this catalogue has ever offered; ?from=, ?to=, ?lang=, ?format=csv and ?kind=positions as there. 404 for a catalogue that does not report to you, whether or not it exists. Every answer writes an audit line (event audit.report_names_read) before it is sent",
			tag:     "Catalogue", role: RoleUser,
			resp: jsonBody("The organisation's rights and positions", tObject())}},
		{"GET", "/api/v1/shop/favourites", s.handleListFavourites, apiOp{
			summary: "The products you have marked to find again. Always your own — there is no way to ask about anybody else, because nothing needs to see what another person bookmarked. A favourite stores a product id and nothing else: it says \"show me this again\", never \"I may have this\", so a catalogue reassignment or a withdrawn product leaves the mark alone and simply resolves to less",
			tag:     "Catalogue", role: RoleUser,
			resp: jsonBody("Your marked products", tObject())}},
		{"PUT", "/api/v1/shop/favourites/{itemId}", s.handleSetFavourite, apiOp{
			summary: "Mark one product. Marking what is already marked writes nothing and answers the list, so a star pressed twice does not churn the store",
			tag:     "Catalogue", role: RoleUser,
			resp: jsonBody("Your marked products", tObject())}},
		{"DELETE", "/api/v1/shop/favourites/{itemId}", s.handleClearFavourite, apiOp{
			summary: "Unmark one product. Clearing what is not marked is the state the caller asked for rather than an error",
			tag:     "Catalogue", role: RoleUser,
			resp: jsonBody("Your marked products", tObject())}},

		{"GET", "/api/v1/catalog-products", s.catalogs.HandleListItems, apiOp{
			summary: "Every product and service a catalogue may offer", tag: "Catalogue", role: roleAny,
			resp: jsonBody("Products", tArray())}},
		{"GET", "/api/v1/catalog-products/document", s.catalogs.HandleExportProducts, apiOp{
			summary: "Export chosen products as a document to import into another catalogue (ADR-0451): `?ids=a,b` names them, and the answer carries them with the edges of their home catalogues that join two of them, and no catalogue — POST /api/v1/catalogs/import?into=<catalogue> takes it. `?processes=true` adds the processes they are bound to, as the catalogue export does. Each must be a product whose home you maintain; any other answers 404, as the product list leaves it out", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("Catalogue document: {products, edges, processes, missingProcesses}", tObject())}},
		{"GET", "/api/v1/catalog-products/approver-report", s.catalogs.HandleApproverReport, apiOp{
			summary: "Which products name an approver that reaches nobody. An approval rule's reference becomes a task's assignee (`fixed`, matched against a username) or its candidate groups (`role`, matched against a group id or name), and neither is checked when the rule is written nor reported when it fires — the approval is created, lands in nobody's inbox, and the order waits. Scoped to the products you may maintain, because it names people. It deliberately leaves out a rule that still reaches somebody (candidate groups are a list and one live entry is enough), a kind that names a process directly (there is nothing to check it against), and a leftover reference beside a kind that needs none (untidy, not broken). 503 when this server cannot read accounts or groups at all, because the two available guesses — everything broken, everything fine — are both worse than saying so", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("The approver report", tObject())}},
		{"GET", "/api/v1/catalog-products/fulfilment-report", s.catalogs.HandleFulfilmentReport, apiOp{
			summary: "Which offered services cannot be fulfilled here. A catalogue binds a product to processes by name; nothing checks those names when the binding is written, when the catalogue is published, or when an order reaches one. Two ways it fails: the process was never deployed, or it is deployed and waits on a job type nothing works — and the second raises no incident at all, because a parked token is work waiting rather than work failed. The approver report's sibling, one stage further along: that one asks whether the rule reaches a person, this one whether the work reaches a worker. It walks the whole path an order takes — the fulfilment orchestration, the approval process where the rule needs one, then provisioning and the return — because any of them stops it, and reads the newest release of each catalogue you maintain, since that is what can be ordered today. A problem on the shared orchestration is reported once and carries no product: it is one fact about the installation and stops every order alike. 503 when this server cannot say what is deployed or worked",
			tag:     "Catalogue", role: RoleProductManager, resp: jsonBody("The fulfilment report", tObject())}},
		{"GET", "/api/v1/catalog-building-blocks", s.catalogs.HandleBuildingBlocks, apiOp{
			summary: "The services a content source describes, as building blocks to compose offerings from (tshopper phase A): a search of the source (?source=, ?q=) as its technical account reads it — id, key, title, space, state and address of each page — with `usedBy`, the products you maintain whose content binding names the page, and `usedElsewhere`, how many products you do not maintain use it, counted and not named. A page nobody uses is a service described and not yet offered. With neither ?source= nor ?q= it answers `sources`, the configured sources by id, name and kind, so a product manager can choose one without the administrator's configuration. 404 when no content source is configured, 400 for a missing or unknown source or an empty query, 502 when the source cannot be searched. Nothing is written",
			tag:     "Catalogue", role: RoleProductManager, resp: jsonBody("The pages found and what uses them", tObject())}},
		{"GET", "/api/v1/catalog-products/delivery-report", s.reports.HandleDeliveryReport, apiOp{
			summary: "How the products of the catalogues you maintain were ordered, delivered against their promise and are held now (ADR-0515). Per product: positions ordered in the period, delivered, met, missed, overdue, open, awaiting approval and failed, the share of promises kept, the median and 90th-percentile lead time in working days (Monday to Friday, from the later of the order and its approval until the right began) and the median approval wait, which is reported apart because the customer's organisation decides it; plus how many hold it now, whoever ordered it. A position is measured against the service level its line was ordered under, never against what the catalogue promises today. ?from= and ?to= are dates (YYYY-MM-DD, the server's zone, both inclusive) of when the order was placed, by default the last 90 days; ?catalog= narrows to one catalogue you maintain (404 otherwise); ?lang= names products in that language; ?format=csv answers the product rows as semicolon-separated CSV. Counts and durations only — nobody is named, as ADR-0353 decided for the person maintaining a service. Computed off the run loop on every call and stored nowhere",
			tag:     "Catalogue", role: RoleProductManager, resp: jsonBody("The delivery report", tObject())}},
		{"GET", "/api/v1/catalog-products/translation-gaps", s.catalogs.HandleTranslationGaps, apiOp{
			summary: "Where a catalogue is written in one of its declared languages and not another: the name, the description, the two headings and the name of every shape the product is ordered in, per product and per language. The shapes are not a cosmetic gap like the rest — the shop draws them in the basket, where an orderer has to choose one. Publishing used to refuse these and does not any more — the shop falls back to the language the catalogue has, so the refusal protected no reader and instead held a usable catalogue back until the last translation arrived. What the refusal did do is make the gap impossible to ignore, and this is that half kept: a gate removed with nothing in its place is how a half-translated catalogue becomes invisible again. Read off the catalogues you maintain AS THEY STAND rather than off their releases, unlike the two reports beside it, because it is a list of work to do and work to do is about what is being edited — computed from the same input a publish is, so it says exactly what the next publish would have to live with. A product that says something in no language at all is not here: that one is still refused at publish, because the shop would show its id and there is nothing to fall back to",
			tag:     "Catalogue", role: RoleProductManager, resp: jsonBody("The translation report", tObject())}},
		{"POST", "/api/v1/catalog-products/{id}/rebind", s.handleRebindProduct, apiOp{
			summary: "Move every order line of a product converted to a lifecycle process from the processes it froze to the product's current lifecycle binding (ADR-0427). Explicit and recorded: each moved line keeps what it was bound to, who moved it, when and why. A line whose process is running now is left where it is. reason is required. Needs edit on the product's home catalogue", tag: "Catalogue", role: RoleProductManager,
			req:  jsonBody("Why the lines are moved", schemaObj(map[string]any{"reason": tString()}, "reason")),
			resp: jsonBody("How many lines moved, in which orders", tObject())}},
		{"GET", "/api/v1/catalog-products/{id}/usage", s.handleProductUsage, apiOp{
			summary: "Where one product is used, read backwards out of the same edges the release froze: which catalogues offer it, which wholes carry it and whether integrally or optionally, what it needs, **what needs it**, what it may never be held with, and how many people hold it by origin. The reverse question is the one a maintainer cannot ask anywhere else — a product manager about to retire a service, rebind its provisioning or move it between catalogues has no other way to find out what they are about to break. Merged across catalogues, because a service does not belong to one: the same product carried by two catalogues is one thing somebody is about to change. Holders are counted and never listed — a list of the people holding one service is the inventory filtered to the interesting part",
			tag:     "Catalogue", role: RoleProductManager,
			resp: jsonBody("Where the product is used, what depends on it, and how many hold it", tObject())}},

		{"GET", "/api/v1/catalog-products/{id}/deletion", s.handleProductDeletion, apiOp{
			summary: "What deleting a product for good would remove (ADR-0469): the catalogues that would stop offering it, the orders carrying nothing but it, the orders that stay with its lines withdrawn, how many running instances would be cancelled and how many holds would leave the inventory, the catalogues whose published release still offers it, the processes that stay deployed, and the warnings to read before confirming. `enabled` says whether this server allows the purge. Nothing is changed",
			tag:     "Catalogue", role: RoleAdmin,
			resp: jsonBody("The purge plan", tObject())}},
		{"DELETE", "/api/v1/catalog-products/{id}", s.handleDeleteProduct, apiOp{
			summary: "Delete a product for good, with everything GET …/deletion names (ADR-0469). Permanent and meant for a development or test installation: refused with 403 on a server started with --catalogue-purge=false (ATLAS_CATALOGUE_PURGE=false), and with 400 unless `?confirm=` repeats the product id. On a production installation a product is withdrawn instead (`state: withdrawn`). Answers the plan it carried out, with `done: true`",
			tag:     "Catalogue", role: RoleAdmin,
			resp: jsonBody("The purge carried out", tObject())}},
		// Several products withdrawn at once
		// (ADR-0594): the GET answers what the POST would
		// change. Unlike the purge nothing is deleted, so it is the product
		// manager's and needs no confirmation repeated.
		{"GET", "/api/v1/catalog-products/withdrawal", s.catalogs.HandleWithdrawal, apiOp{
			summary: "What withdrawing several products at once would change: name them as `?ids=a,b`. Answers the products that would be set to `withdrawn` and those that are already, the catalogues you may change that would stop offering them (`removedFrom`, with how many relations go with them), the catalogues you may read and not change that go on offering them and cannot be published until their maintainer takes them out (`leftIn`), the catalogues whose published release goes on offering them until published again (`stillOffered`), and `warnings`. Each product must be one whose home catalogue you maintain: one that does not exist answers 404, one whose home you only read 403, and then nothing would be withdrawn. Nothing is changed", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("The withdrawal plan", tObject())}},
		{"POST", "/api/v1/catalog-products/withdrawal", s.catalogs.HandleWithdraw, apiOp{
			summary: "Withdraw several products at once, `?ids=a,b`: each is set to `withdrawn` and taken out of the offer of every catalogue you may change, with the relations that name it — so those catalogues can be published again, which a withdrawn product still offered refuses. Nothing is published: the shop goes on offering what each release froze until that catalogue is published again. Nothing is deleted, and no order, instance or held right is touched. All or nothing: a product that does not exist (404), whose home you may not change (403) or whose home is maintained in another system (409) refuses the whole request before anything is written. Withdrawing a product that is withdrawn already changes nothing. Answers the plan it carried out, with `done: true`", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("The withdrawal carried out", tObject())}},
		// Several products in one purge: one plan, one confirmation, and an order of
		// nothing but them gone whole. The POST repeats how many products it names.
		{"GET", "/api/v1/catalog-products/deletion", s.handleProductsDeletion, apiOp{
			summary: "What deleting several products for good, in one purge, would remove (ADR-0469): name them as `?ids=a,b`. The plan is the one GET /api/v1/catalog-products/{id}/deletion answers, for all of them together — so an order carrying nothing but products named here goes whole, where deleting them one after the other would keep it. `missing` names the products asked for that do not exist; 404 only when none of them does. `confirm` is what the POST has to repeat: how many products were named. `enabled` says whether this server allows the purge. Nothing is changed",
			tag:     "Catalogue", role: RoleAdmin,
			resp: jsonBody("The purge plan", tObject())}},
		{"POST", "/api/v1/catalog-products/deletion", s.handleDeleteProducts, apiOp{
			summary: "Delete several products for good in one purge, with everything the GET names (ADR-0469): `?ids=a,b&confirm=2`. Permanent and meant for a development or test installation: refused with 403 on a server started with --catalogue-purge=false (ATLAS_CATALOGUE_PURGE=false), and with 400 unless `?confirm=` repeats how many products `ids` names. A product named that does not exist is answered in `missing` and nothing is deleted for it, so a purge that stopped halfway is sent again unchanged; 404 when none exists. On a production installation products are withdrawn instead (`state: withdrawn`). Answers the plan it carried out, with `done: true`",
			tag:     "Catalogue", role: RoleAdmin,
			resp: jsonBody("The purge carried out", tObject())}},

		{"GET", "/api/v1/catalog-products/{id}/picture", s.catalogs.HandleGetPicture, apiOp{
			summary: "A product's picture — a photograph or the vendor's mark — or 404 when it has none, which is the ordinary case the caller falls back from. Readable by anybody a catalogue offering the product is for, and not only by whoever maintains it: a product is referenced by catalogues rather than owned by one, so a customer of one catalogue legitimately orders a product whose home is another. A product nobody may see answers the same 404, because the two must be indistinguishable", tag: "Catalogue", role: RoleUser,
			resp: &bodySpec{mediaType: "image/png", desc: "The picture (PNG, JPEG or SVG)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"GET", "/api/v1/catalog-products/{id}/content-images/{image}", s.catalogs.HandleGetContentImage, apiOp{
			summary: "One image a product's rich description shows, copied out of its content source at a link or refresh and named by the hash of its bytes (ADR-0491, amended 2026-10-28), so the shop never asks the source for anything. Behind the picture's gate: anybody a catalogue offering the product is for, and only while its content may be shown — a quarantine or a stale recheck answers 404 as an image nobody copied does", tag: "Catalogue", role: RoleUser,
			resp: &bodySpec{mediaType: "image/png", desc: "The image (PNG, JPEG or SVG)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"PUT", "/api/v1/catalog-products/{id}/picture", s.catalogs.HandleSetPicture, apiOp{
			summary: "Store a product's picture from the raw request body (image/png, image/jpeg or image/svg+xml). Set by whoever maintains the product's home catalogue: a picture is part of how the product is offered, and somebody who may not rename it may not re-illustrate it. The bytes are validated as the type they claim and served back under a sandbox policy. Not frozen into a release — a better photograph of the same laptop is not a different laptop", tag: "Catalogue", role: RoleProductManager, status: http.StatusNoContent,
			req: &bodySpec{mediaType: "image/png", desc: "The picture (PNG, JPEG or SVG)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"DELETE", "/api/v1/catalog-products/{id}/picture", s.catalogs.HandleDeletePicture, apiOp{
			summary: "Remove a product's picture, so the shop falls back to showing none. Same gate as setting one", tag: "Catalogue", role: RoleProductManager, status: http.StatusNoContent}},
		// A product's content from an external source
		// (ADR-0491). Every route is gated on
		// the product's home catalogue before it asks whether a source is configured;
		// with none, each answers 404 and nothing else changes.
		{"GET", "/api/v1/catalog-products/{id}/content", s.catalogs.HandleContentStatus, apiOp{
			summary: "What a product's content is bound to: the configured content sources to choose from (id, name, kind — never a credential), the binding (source, primary language, one page per language with its stable id, version, when it was copied, its child pages and the protected passages removed), the recheck record (quarantine with since and reason, last passed and last checked recheck) and whether the shop shows the content now. `sources` empty means no source is configured and the binding does not exist on this installation. Needs edit on the product's home catalogue", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("Sources, binding, recheck state", tObject())}},
		{"GET", "/api/v1/catalog-products/{id}/content/search", s.catalogs.HandleContentSearch, apiOp{
			summary: "Search a content source (?source=, ?q=) for pages to bind: id, key, title, space, state and address of each hit, as the source's technical account reads them. Nothing is written", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("Hits", tArray())}},
		{"GET", "/api/v1/catalog-products/{id}/content/preview", s.catalogs.HandleContentPreview, apiOp{
			summary: "Read one page (?source=, ?page= an address on the source's host, a key or an id) as linking would take it: the resolved stable id, title, state and version, the plain text it would supply — its body followed by every readable child page depth first — the keywords its labels give, every protected passage, block and child page the rules drop, every reason the page is refused (a read restriction on it or any ancestor, a hold, not live, a space not released for the shop, the account's standing), `boundTo` when the page is another product's own page, and `carriedBy` naming the products whose description holds it as a child page — a child page may describe a service of its own, and those products leave it out from their next refresh on. Nothing is written", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("The page as it would be taken", tObject())}},
		{"POST", "/api/v1/catalog-products/{id}/content", s.catalogs.HandleContentLink, apiOp{
			summary: "Bind a product to one page per language the home catalogue declares and write the binding and the fetched content — descriptions, keywords, the first picture the primary page names — in one draft save. All or nothing: a page the account cannot read, a page failing any security rule, the same page in two slots and a page that is another product's own page (named) are refused with every problem at once (422 or 409), and nothing is written. A child page of another product's page may be linked: that product leaves it, and everything below it, out of its description from its next refresh on, and publishing waits for that refresh. Optionally states the product's `revision` (409 when it moved). While bound, the supplied fields are read-only through the ordinary save", tag: "Catalogue", role: RoleProductManager,
			req: jsonBody("The binding", schemaObj(map[string]any{
				"source": tString(), "primary": tString(), "pages": tObject(), "revision": tInteger()}, "source", "pages")),
			resp: jsonBody("The product", tObject())}},
		{"POST", "/api/v1/catalog-products/{id}/content/refresh", s.catalogs.HandleContentRefresh, apiOp{
			summary: "Recheck, then fetch every bound page of a product again and write the result into the draft, all or nothing: a refresh that cannot read a page names it and the reason and leaves the product as it was. It is the only act that ends a quarantine. A request whose caller goes away before the recheck finishes answers 503 and records and writes nothing — a departed caller is no finding about the source. Optionally states the product's `revision`", tag: "Catalogue", role: RoleProductManager,
			req:  jsonBody("The precondition", schemaObj(map[string]any{"revision": tInteger()})),
			resp: jsonBody("The product", tObject())}},
		{"POST", "/api/v1/catalog-products/{id}/content/unlink", s.catalogs.HandleContentUnlink, apiOp{
			summary: "Remove one language page (`lang`) of a product's binding, or the whole binding (no `lang`), with a `reason` that is required and recorded in the audit log with who and when. The fields become editable again and keep the last fetched values — unless the product is quarantined, when the content in question is dropped. A slot takes its description and the keywords only it gave with it; the primary page goes only with the whole binding", tag: "Catalogue", role: RoleProductManager,
			req: jsonBody("What to unlink and why", schemaObj(map[string]any{
				"lang": tString(), "reason": tString(), "revision": tInteger()}, "reason")),
			resp: jsonBody("The product", tObject())}},
		{"POST", "/api/v1/catalogs/{id}/content/refresh", s.catalogs.HandleCatalogContentRefresh, apiOp{
			summary: "Refresh every bound product a catalogue offers, each all or nothing on its own; one homed in a catalogue you do not maintain is skipped. Answers one line per product: refreshed, refused (with the problems) or skipped. The batch runs to its end even when the caller stops waiting, so asking again after a client timeout finds the products refreshed. With ?wait=false it answers at once with 202 and the run's progress (state, total, done, the lines so far) and refreshes in the background; GET on the same path follows it. 409 with the running one's progress while a refresh of the catalogue is running", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("One line per bound product", tArray())}},
		{"GET", "/api/v1/catalogs/{id}/content/refresh", s.catalogs.HandleCatalogContentRefreshStatus, apiOp{
			summary: "How far the running content refresh of a catalogue has come, or how the last one ended: state (running or done), who started it and when, total bound products, how many are done, and one line per finished product — refreshed, refused (with the problems) or skipped. Kept in memory: 404 when none has run since the server started", tag: "Catalogue", role: RoleProductManager,
			resp: jsonBody("The refresh's progress", tObject())}},
		{"GET", "/api/v1/content-sources", s.contentSources.HandleList, apiOp{
			summary: "The configured content sources: id, name, kind (wikiwikibangbang), https base URL, the credentialsRef naming the vault secret that holds the technical account's read token (never the token), the picture field, the excluded labels and whether the shop links to a page. Admin-only", tag: "Catalogue", role: RoleAdmin,
			resp: jsonBody("Sources", tArray())}},
		{"POST", "/api/v1/content-sources", s.contentSources.HandleCreate, apiOp{
			summary: "Configure a content source. The base URL must be https and carry no credentials, query or fragment; the token is named by credentialsRef and lives in the vault. 409 when the id is taken. Admin-only", tag: "Catalogue", role: RoleAdmin, status: http.StatusCreated,
			req: jsonBody("The source", schemaObj(map[string]any{
				"id": tString(), "name": tString(), "kind": tString(), "baseURL": tString(),
				"credentialsRef": tString(), "pictureField": tString(), "excludedLabels": tArray(),
				"linkInShop": tBool()}, "id", "name", "kind", "baseURL", "credentialsRef")),
			resp: jsonBody("The source", tObject())}},
		{"GET", "/api/v1/content-sources/{id}", s.contentSources.HandleGet, apiOp{
			summary: "One content source. Admin-only", tag: "Catalogue", role: RoleAdmin,
			resp: jsonBody("The source", tObject())}},
		{"PUT", "/api/v1/content-sources/{id}", s.contentSources.HandleUpdate, apiOp{
			summary: "Replace a content source's configuration; its id stays, because bindings name it. Admin-only", tag: "Catalogue", role: RoleAdmin,
			req: jsonBody("The source", schemaObj(map[string]any{
				"name": tString(), "kind": tString(), "baseURL": tString(), "credentialsRef": tString(),
				"pictureField": tString(), "excludedLabels": tArray(), "linkInShop": tBool()}, "name", "kind", "baseURL", "credentialsRef")),
			resp: jsonBody("The source", tObject())}},
		{"DELETE", "/api/v1/content-sources/{id}", s.contentSources.HandleDelete, apiOp{
			summary: "Remove a content source. Refused (409, naming them) while products are bound to it, because their content could no longer be rechecked. Admin-only", tag: "Catalogue", role: RoleAdmin, status: http.StatusNoContent}},
		{"POST", "/api/v1/content-sources/{id}/check", s.contentSources.HandleCheck, apiOp{
			summary: "Ask the source for its technical account's standing: whether it is reachable with its credential, the token's scope, the spaces it holds viewer in, and every problem — a scope other than read, any system role, any space role other than viewer. Answers 200 either way. Admin-only", tag: "Catalogue", role: RoleAdmin,
			resp: jsonBody("Reachability and standing", tObject())}},
		{"POST", "/api/v1/catalog-products", s.catalogs.HandleSaveItem, apiOp{
			summary: "Create or replace a product: its texts, lifecycle window, variants, approval rule, the processes that provision and deprovision it — or `lifecycleProcess` with its `actions` (ADR-0429), each {key, message, effect, triggers, labels, form, outcomes}, in place of the two and of the legacy `operations` map — the groups eligible to receive it, and the `keywords` somebody might search for that are not its name — synonyms, the vendor's term, the abbreviation everybody uses. `commandedBy` lists the keys of the applications whose processes may issue the product's operator and system actions with a shop command task (ADR-0429 §10); it is read from the newest release when a task commands, so taking an application off it stops it for every right already held. `orderableBy` lists the applications whose processes may order the product for somebody with a shop order task (ADR-0520), read the same way. Keywords are one flat list rather than one per language, because a synonym list is for finding and a searcher's language is not the catalogue's. `configForm` names an atlas form the orderer fills in for this product — a cost centre, a site — whose answers travel with the order line. `price` is what it costs, written as the catalogue wants it read and never computed: it is displayed, frozen into the release and copied onto the order line, so an approver's figure stays the figure they decided on. `kind` says what it is in a structured catalogue: `offering` for a Marktleistung, the whole a person orders, or `service` for one building block with its own lifecycle, ordered only as part of a Marktleistung; empty outside one (ADR-0524). `icon` names one of the symbols the shop's tile layout draws (publishing refuses any other name); empty draws a parcel. `category` is the heading the shop groups it under and `productGroup` the group one level below it — headings and nothing else, with no ordering and no entity behind them. Both are **keys**: the shop groups by them and renders `categoryTexts` and `productGroupTexts`, each a heading per language tag, where the catalogue has them. Leave the texts out and the key renders in every language. They are optional as a whole and all-or-nothing once present: publishing refuses a heading translated into one declared language and not another. The write is a full **replace**, so a field left out is a field cleared: read the product first, change what you mean to change, and send the whole record back. Optionally state the `revision` you read — the write is then refused with 409 unless the stored product is still on it, which is what makes a read-modify-write safe against a second maintainer. Omitting it replaces unconditionally. Saved with `state: withdrawn`, the product is also taken out of the offer of every catalogue you may change, with the relations that name it, so those catalogues can be published again (ADR-0594); a catalogue you may only read goes on offering it", tag: "Catalogue", role: RoleProductManager,
			req: jsonBody("Product", schemaObj(map[string]any{
				"id": tString(), "homeCatalog": tString(), "state": tString(),
				"texts": tObject(), "lifecycle": tObject(), "variants": tArray(),
				"approval": tObject(), "provisionProcess": tString(),
				"deprovisionProcess": tString(), "multipleAllowed": tBool(),
				"targets": tArray(), "keywords": tArray(), "eligible": tArray(),
				"configForm": tString(), "price": tString(), "category": tString(),
				"categoryTexts": tObject(), "productGroup": tString(),
				"productGroupTexts": tObject(), "descriptions": tObject(),
				"maxDays": tInteger(), "revision": tInteger(),
				"lifecycleProcess": tString(), "lifecycleForm": tString(),
				"operations": tObject(), "actions": tArray(), "commandedBy": tArray(),
				"kind": tString(), "icon": tString(),
			}, "id")),
			resp: jsonBody("The saved product", tObject())}},

		{"PUT", "/api/v1/catalogs/{id}/theme", s.catalogs.HandleSetTheme, apiOp{
			summary: "Set or clear a catalogue's appearance: the source accent colour, one of the shipped typefaces and the shop layout (`cascade`, the default, or `tiles`: one row of tiles per catalogue with icons, a category menu and search) and `shopTitle`, the shop's heading per language tag (at most 120 characters; empty shows the catalogue's name, or \"Shop\" where a person reaches several catalogues). Administration rather than catalogue maintenance; an empty body restores the instance brand", tag: "Catalogue", role: RoleAdmin,
			req: jsonBody("Theme", schemaObj(map[string]any{
				"accent": tString(), "typeface": tString(), "layout": tString(),
				"shopTitle": tObject(),
			})),
			resp: jsonBody("The updated catalogue", tObject())}},
		{"GET", "/api/v1/catalogs/{id}/logo", s.catalogs.HandleGetLogo, apiOp{
			summary: "A catalogue's brand mark; 404 when it has none, and 404 too for a catalogue you may not read — unlike the instance logo this one is not public", tag: "Catalogue", role: roleAny,
			resp: &bodySpec{mediaType: "image/png", desc: "Brand mark (PNG or SVG)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"PUT", "/api/v1/catalogs/{id}/logo", s.catalogs.HandleSetLogo, apiOp{
			summary: "Upload a catalogue's brand mark — raw PNG or SVG body, max 512 KiB. Administration, like the appearance it belongs to", tag: "Catalogue", role: RoleAdmin, status: http.StatusNoContent,
			req: &bodySpec{mediaType: "image/png", desc: "PNG or SVG bytes (Content-Type sets the format)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"DELETE", "/api/v1/catalogs/{id}/logo", s.catalogs.HandleDeleteLogo, apiOp{
			summary: "Remove a catalogue's brand mark, so the shop falls back to the operator's", tag: "Catalogue", role: RoleAdmin, status: http.StatusNoContent}},
		{"GET", "/api/v1/catalogs/{id}/shop-logo", s.catalogs.HandleGetShopLogo, apiOp{
			summary: "The mark the shop's header shows when this is the catalogue whose appearance the shop wears (the highest-ranked one a person reaches); 404 when it has none, and for a catalogue you may not read. Without it the shop shows the catalogue's brand mark, then the operator's", tag: "Catalogue", role: roleAny,
			resp: &bodySpec{mediaType: "image/png", desc: "Shop mark (PNG or SVG)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"PUT", "/api/v1/catalogs/{id}/shop-logo", s.catalogs.HandleSetShopLogo, apiOp{
			summary: "Upload the shop's mark for this catalogue — raw PNG or SVG body, max 512 KiB. Administration, like the appearance it belongs to", tag: "Catalogue", role: RoleAdmin, status: http.StatusNoContent,
			req: &bodySpec{mediaType: "image/png", desc: "PNG or SVG bytes (Content-Type sets the format)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"DELETE", "/api/v1/catalogs/{id}/shop-logo", s.catalogs.HandleDeleteShopLogo, apiOp{
			summary: "Remove the shop's mark for this catalogue, so the shop falls back to the catalogue's brand mark and then the operator's", tag: "Catalogue", role: RoleAdmin, status: http.StatusNoContent}},
		{"POST", "/api/v1/catalogs/{id}/import", s.catalogs.HandleImport, apiOp{
			summary: "Derive catalogue drafts from an ArchiMate model: Products and Business Services become products, compositions become integral parts and aggregations optional ones. Nothing becomes orderable, and a product already stored is left as it is", tag: "Catalogue", role: RoleProductManager,
			req:  jsonBody("An ArchiMate Open Exchange document", tObject()),
			resp: jsonBody("What was imported, and what was skipped", tObject())}},
		// The approver's page (ADR-0311). One call answers
		// everything it shows, because the chain behind an approval — task, order,
		// release, catalogue — is one the approver may walk no step of themselves.
		{"POST", "/api/v1/orders/{id}/cancel", s.handleCancelOrder, apiOp{
			summary: "Withdraw everything in an order that has not happened yet, and say what could not be withdrawn. Yours to call for an order you placed, or an operator's for any; a line already running or finished keeps its outcome, and undoing a provisioned one is deprovisioning rather than this", tag: "Order", role: RoleUser,
			req:  jsonBody("An optional reason", schemaObj(map[string]any{"reason": tString()})),
			resp: jsonBody("The order, and which lines were withdrawn", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}/cancel", s.handleCancelLine, apiOp{
			summary: "Withdraw one position rather than the whole order. Yours for an order you placed, or an operator's for any. A position already running or finished keeps its outcome, and one its whole always carries cannot be taken back on its own — the basket does not let anybody deselect it either, and the refusal names what to withdraw instead", tag: "Order", role: RoleUser,
			req:  jsonBody("An optional reason", schemaObj(map[string]any{"reason": tString()})),
			resp: jsonBody("The order with that position withdrawn", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}/details", s.handleAmendLine, apiOp{
			summary: "Correct the details somebody gave when they ordered — the answers to the product's configuration form. What is *held* is never changed in place: another product is a return and a new order. A position not yet attempted is simply corrected; one the recipient already holds records the correction beside the old answers, with who and when, because correcting the record does not move the laptop; one being provisioned now is refused until its process has finished", tag: "Order", role: RoleUser,
			req: jsonBody("The corrected answers and an optional reason", schemaObj(map[string]any{
				"config": tObject(), "reason": tString(),
			})),
			resp: jsonBody("The order with the corrected position", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}/return", s.handleReturnLine, apiOp{
			summary: "Give back one provisioned line: start the deprovisioning the order froze when it was placed, so a grant is revoked by the rules that were in force when it was made. Refused while something still held requires it — the precedence graph read backwards", tag: "Order", role: RoleUser,
			resp: jsonBody("The order, and the process now revoking the line", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}/change", s.handleChangeLine, apiOp{
			summary: "Change one held position whose product runs one lifecycle instance per position (ADR-0428): the product's change message is delivered to the instance that carries the right, by key, and never started anew. changeId is required and makes a retry answer with the first delivery. 409 when the position is not per-position, not held, binds no change, or its instance is gone or not waiting for a change now", tag: "Order", role: RoleUser,
			req: jsonBody("The change: an idempotency id, why, and what the process needs", schemaObj(map[string]any{
				"changeId": tString(), "reason": tString(), "variables": tObject(),
			}, "changeId")),
			resp: jsonBody("The instance that took the change", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}/actions/{action}", s.handleLineAction, apiOp{
			summary: "Ask one held position for one of the actions its product declares (ADR-0429): a change or a service. Delivered to the instance that carries the right for a per-position product, started at the action's start event for a per-operation one. commandId is required and makes a retry answer with the first outcome. Whoever placed the order, the recipient who holds it, or an operator may ask for a customer action; an operator for any other. trigger, when given, names which of the action's triggers the caller asks as — the action must declare it, and operator and system are an operator's. A server started with --mcp-shop=false refuses a customer trigger, or none, to a request that came through MCP (ADR-0550). 403 when the caller is not one of the action's triggers; 409 when the line does not declare the action, is not held, or its instance does not wait for it now; the provision and the return are refused with the route that does them", tag: "Order", role: RoleUser,
			req: jsonBody("The action: an idempotency id, why, what the process needs, and optionally which trigger the caller asks as", schemaObj(map[string]any{
				"commandId": tString(), "reason": tString(), "variables": tObject(), "trigger": tString(),
			}, "commandId")),
			resp: jsonBody("The action and the instance that took it", tObject())}},
		{"GET", "/api/v1/orders/{id}/lines/{item}/actions", s.handleLineActions, apiOp{
			summary: "The actions the caller may ask of one position, each with whether the position takes it now — for a per-position product, whether its instance waits for the action's message at this moment, so the model decides when an action is possible (ADR-0429 §2). Read off the run loop", tag: "Order", role: RoleUser,
			resp: jsonBody("The position and its actions", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}/actions/{commandId}/outcome", s.handleReportOutcome, apiOp{
			summary: "Record how one action asked of a position ended (ADR-0429 §3): completed, rejected or failed, with an optional result — a JSON object of scalars, at most 4 KiB. The ending becomes an engine fact published under the event type the action declares (default <message>.<outcome>). For a process that reports over REST; idempotent per command: the same outcome again answers with the first (replayed), a different one is 409. The provision and the return are reported through the line's own report route, which records the right they change", tag: "Order", role: RoleOperator,
			req: jsonBody("The ending and what it carries", schemaObj(map[string]any{
				"outcome": tString(), "result": tObject(),
			}, "outcome")),
			resp: jsonBody("The outcome as recorded", tObject())}},
		{"GET", "/api/v1/orders/{id}/lines/{item}/outcomes", s.handleLineOutcomes, apiOp{
			summary: "How the commands of one position ended — the provision, the return and every action asked of it — each with its command id, action, outcome, event type, source and moment (ADR-0429 §3). Whoever may act on the order may read it. Read off the run loop", tag: "Order", role: RoleUser,
			resp: jsonBody("The position and its outcomes", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}/escalate", s.handleEscalateApproval, apiOp{
			summary: "Move one line's approval to the superior the caller names — or, with lineManager, to the current approver's line manager as the account records it — or stall it when there is none. One hop per call, because each call is one deadline that elapsed. Never decides: silence is not a refusal", tag: "Order", role: RoleOperator,
			req: jsonBody("Whom the caller's directory says the current approver reports to (empty means nobody does), or lineManager: true to ask the account instead; not both", schemaObj(map[string]any{
				"superior": tString(), "lineManager": tBool(),
			})),
			resp: jsonBody("Where the approval sits now, and whether it can go further", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}/reassign", s.handleReassignApproval, apiOp{
			summary: "Give a stuck approval to somebody a person chose, recording who intervened. Refuses to give it to the caller themselves: the escalation path exists so a stalled approval reaches somebody who will act on it", tag: "Order", role: RoleOperator,
			req: jsonBody("Whom to give it to", schemaObj(map[string]any{
				"to": tString(),
			}, "to")),
			resp: jsonBody("Where the approval sits now", tObject())}},
		{"GET", "/api/v1/approvals/stalled", s.handleStalledApprovals, apiOp{
			summary: "Every approval that can escalate no further — the chain ran out or the directory looped. A stall records a fact, and this is where somebody who can act reads it; an approval nobody can escalate and nobody is looking at is how an order waits forever", tag: "Order", role: RoleOperator,
			resp: jsonBody("Stalled approvals", tArray())}},
		{"GET", "/api/v1/approvals", s.handleListApprovals, apiOp{
			summary: "Every open approval addressed to you: the task, the order line it decides, the product as the release froze it, and the brand of the catalogue the order came from. Paged like the task list (?before=, and the same {items, total, totalExact, truncated, nextCursor} shape)", tag: "Order", role: RoleUser,
			resp: jsonBody("Approvals", tPage())}},
		{"POST", "/api/v1/approvals/decide", s.handleDecideApprovals, apiOp{
			summary: "Decide several of one order's approvals as one decision, with one reason. Each is still completed as its own task, because each is still its own process instance; the answer is per line, because there is no transaction spanning them. Refuses keys from more than one order — one reason cannot cover two requests", tag: "Order", role: RoleUser,
			req: jsonBody("The decision and the approvals it covers", schemaObj(map[string]any{
				"approved": tBool(),
				"reason":   tString(),
				"taskKeys": tArray(),
			}, "approved", "taskKeys")),
			resp: jsonBody("What was decided and what was not", tObject())}},
		{"GET", "/api/v1/approvals/{key}/logo", s.handleApprovalLogo, apiOp{
			summary: "The brand mark of the catalogue an approval's order came from; 404 when it has none. Gated by the task, not by the catalogue — an approver is not the catalogue's audience", tag: "Order", role: RoleUser,
			resp: &bodySpec{mediaType: "image/png", desc: "Brand mark (PNG or SVG)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"GET", "/api/v1/inventory", s.handleInventory, apiOp{
			summary: "What you hold today: every entitlement recorded against you, newest first — one per position, so a product held through two orders is listed twice — with where the knowledge came from (ordered, adopted or legacy) and the order that granted it. An administrator may ask about somebody else with ?principal=. Read from the inventory and never from orders — an order is deleted by retention long before the access it granted ends", tag: "Catalogue", role: RoleUser,
			resp: jsonBody("One principal's inventory", tObject())}},
		{"GET", "/api/v1/shop/catalog", s.catalogs.HandleMyCatalog, apiOp{
			summary: "The catalogue assigned to you: the highest-ranked one your groups reach (404 when none is)", tag: "Catalogue", role: RoleUser,
			resp: jsonBody("Your catalogue", tObject())}},
		{"GET", "/api/v1/shop/catalogs", s.catalogs.HandleMyCatalogs, apiOp{
			summary: "Every catalogue your groups reach, highest rank first (ADR-0522): the shop offers what all of them offer, a product in several from the highest-ranked, and an order goes to one catalogue's release, so a basket from two is placed as two orders. Reaching none is an empty list", tag: "Catalogue", role: RoleUser,
			resp: jsonBody("Your catalogues", tArray())}},
		// Shop orders (ADR-0312). An order names
		// exactly one release and carries the schedule that release computed, so
		// fulfilment reads one record and never recomputes a graph — and what was
		// ordered cannot change because somebody edited a product while an approval
		// was pending. Reading is confined to your own orders by the handler, not by
		// the role: an order somebody else placed is not yours to see.
		{"POST", "/api/v1/orders", s.orders.HandlePlace, apiOp{
			summary: "Place an order against one catalogue release: the chosen products plus everything they are made of. A product that comes in more than one shape must be given at least one in variants, keyed by item id and holding one entry per position — including where it arrived as an integral part and was never named in items. Naming two shapes orders the product twice, which is refused unless the catalogue says it may be held more than once", tag: "Order", role: RoleUser,
			req: jsonBody("Order", schemaObj(map[string]any{
				"releaseId": tString(), "items": tArray(), "recipient": tString(),
				"variants": tObject(),
			}, "releaseId", "items")),
			resp: jsonBody("The placed order", tObject())}},
		{"GET", "/api/v1/orders", s.orders.HandleList, apiOp{
			summary: "Your own orders, newest first", tag: "Order", role: RoleUser,
			resp: jsonBody("Orders", tArray())}},
		{"GET", "/api/v1/orders/{id}", s.orders.HandleGet, apiOp{
			summary: "One of your orders, with the status of every line", tag: "Order", role: RoleUser,
			resp: jsonBody("The order", tObject())}},
		{"POST", "/api/v1/orders/fulfilment/repair", s.handleRepairFulfilment, apiOp{
			summary: "End the fulfilment orchestrations that cannot do their work — one that names no order builds every request from nothing — and start one again for every open order left without one that an orchestration could move (an open order with nothing ready and no outcome coming, which a failed line leaves, is named under stuck and left for a person); and settle every order line still waiting on an instance that is no longer active — cancelled, terminated, or ended without reporting — as a failed report would (orphanedLines). Idempotent: an installation with nothing broken is answered with three empty lists. ?dryRun=true reports what it would do and changes nothing, which is what to run first", tag: "Order", role: RoleOperator,
			resp: jsonBody("What was ended and what was started again", tObject())}},
		{"GET", "/api/v1/shop/orders/{id}/lines/{position}/progress", s.handleLineProgress, apiOp{
			summary: "Where one of your own positions stands: the steps the process working on it is sitting on right now, by the names its model gives them. Gated on owning the order rather than on a role — somebody else's order answers 404, because whether it exists is not something this confirms — and it carries no process variable, because the caller already knows their own order and this says where, not what. A position nothing is running for answers state \"none\"", tag: "Order", role: RoleUser,
			resp: jsonBody("Where the position's process stands", tObject())}},
		{"GET", "/api/v1/shop/tasks", s.handleShopTasks, apiOp{
			summary: "The open tasks of your orders, and of the orders you hold a task in (ADR-0416): for each, the order and position it works, its name and form, whom it waits for — for an approval, by the rule the line is approved under (fixed, role, superior) — and whether you may answer it. Your own orders' tasks are read from the instances each position records, so their cost is your orders and not the server; the orders you hold a task in are found by walking the open tasks, bounded like the approval list, and `truncated` says when that bound bit. Those orders are returned under `orders`, without the answers given on the products' forms", tag: "Order", role: RoleUser,
			resp: jsonBody("Tasks, held orders, and whether the walk was cut short", tObject())}},

		// The two calls an orchestrator makes to drive an order: what may start,
		// and what came back. Operator work rather than the orderer's — nobody
		// reports the result of their own provisioning, and an operator drives
		// orders that are not theirs.
		{"GET", "/api/v1/orders/{id}/next", s.orders.HandleNext, apiOp{
			summary: "Which of an order's lines may be started now, each with the process that provisions it and the variant chosen: those still waiting whose preconditions are all provisioned", tag: "Order", role: RoleOperator,
			resp: jsonBody("Lines ready to start", tArray())}},
		{"GET", "/api/v1/orders/{id}/round", s.orders.HandleRound, apiOp{
			summary: "What the fulfilment orchestration decides its next step on, from one read of the order: ready, the lines that may start now exactly as /next answers them, and outstanding, the positions still running whose outcome will be reported. Nothing ready and nothing outstanding is the one answer on which the orchestration ends", tag: "Order", role: RoleOperator,
			resp: jsonBody("Ready lines and outstanding positions", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}", s.orders.HandleReport, apiOp{
			summary: "Record one line's provisioning outcome (done, skipped, failed or running) and propagate what it stopped", tag: "Order", role: RoleOperator,
			req: jsonBody("Outcome", schemaObj(map[string]any{
				"status": tString(),
			}, "status")),
			resp: jsonBody("The updated order", tObject())}},

		{"POST", "/api/v1/orders/{id}/lines/{item}/start", s.handleStartLine, apiOp{
			summary: "Start one position of an order: its approval when one is owed and nobody approved it, otherwise its provisioning through the product's frozen binding — a process started by hand or a lifecycle process's provision start event (ADR-0425). Idempotent: a position started before answers with that instance. approvedBy records the approval the calling approval process reached", tag: "Order", role: RoleOperator,
			req: jsonBody("What to start", schemaObj(map[string]any{
				"operation": tString(), "approvedBy": tString(),
			})),
			resp: jsonBody("The instance that answers", tObject())}},
		{"POST", "/api/v1/orders/{id}/lines/{item}/decision", s.orders.HandleDecide, apiOp{
			summary: "Record an approver's decision on a line, with who decided: a refusal, which needs a reason and settles the line — reporting will not take a rejection, because that is a decision with an author rather than a provisioning outcome — or, with \"approved\": true, an approval, which records approvedBy and approvedAt and leaves the line to be provisioned", tag: "Order", role: RoleOperator,
			req: jsonBody("Decision", schemaObj(map[string]any{
				"by": tString(), "reason": tString(), "approved": tBool(),
			}, "by")),
			resp: jsonBody("The updated order", tObject())}},

		// Process documentation (ADR-0143): a process published as one structured PDF
		// — the diagram plus every element's documentation and annotations — as an
		// immutable, per-process numbered version, optionally shared through a
		// revocable public link. The document is produced in the browser, where
		// bpmn-js already holds the authoritative picture; the server validates,
		// numbers, stores, and serves it.
		{"POST", "/api/v1/processes/{processId}/documentation", s.processDocs.HandleCreate, apiOp{
			summary: "Publish the next documentation version of a process: the produced PDF plus the element prose it describes (ADR-0143)", tag: "Documentation", role: RoleModeler,
			req: jsonBody("Documentation upload", schemaObj(map[string]any{
				"title": tString(), "note": tString(), "processName": tString(),
				"xml": tString(), "elements": tArray(), "pdfBase64": tString(),
			}, "pdfBase64")),
			resp: jsonBody("The minted documentation version", tObject())}},
		{"GET", "/api/v1/processes/{processId}/documentation", s.processDocs.HandleList, apiOp{
			summary: "A process's documentation history, newest version first (ADR-0143)", tag: "Documentation", role: roleAny,
			resp: jsonBody("Documentation versions", tArray())}},
		{"POST", "/api/v1/processes/{processId}/documentation/prune", s.processDocs.HandlePrune, apiOp{
			summary: "Prune a process's documentation history to the newest `keep` versions, deleting older ones and their PDFs (ADR-0143 retention)", tag: "Documentation", role: RoleModeler,
			req: jsonBody("Retention limit", schemaObj(map[string]any{
				"keep": tInteger(),
			}, "keep")),
			resp: jsonBody("The versions that were pruned", tObject())}},
		{"GET", "/api/v1/documentation/{id}", s.processDocs.HandleGet, apiOp{
			summary: "Fetch one documentation version in full: metadata, per-element prose, and the BPMN source it was produced from (ADR-0143)", tag: "Documentation", role: roleAny,
			resp: jsonBody("Documentation version", tObject())}},
		{"GET", "/api/v1/documentation/{id}/pdf", s.processDocs.HandleGetPDF, apiOp{
			summary: "Download a documentation version's PDF (ADR-0143)", tag: "Documentation", role: roleAny,
			resp: &bodySpec{mediaType: "application/pdf", schema: tString(), desc: "The published PDF document"}}},
		{"POST", "/api/v1/documentation/{id}/share", s.processDocs.HandleShare, apiOp{
			summary: "Share one documentation version: mint (or return) its revocable public link. Idempotent — a URL readers already hold never rotates (ADR-0143)", tag: "Documentation", role: RoleModeler,
			resp: jsonBody("The version with its share link", tObject())}},
		{"DELETE", "/api/v1/documentation/{id}/share", s.processDocs.HandleUnshare, apiOp{
			summary: "Revoke a documentation version's public link (ADR-0143)", tag: "Documentation", role: RoleModeler,
			resp: jsonBody("The version, now private", tObject())}},
		{"DELETE", "/api/v1/documentation/{id}", s.processDocs.HandleDelete, apiOp{
			summary: "Prune a documentation version, taking its public link with it (ADR-0143)", tag: "Documentation", role: RoleModeler,
			status: http.StatusNoContent}},

		// Decision documentation (ADR-0324): the same design
		// for a second artifact kind. A DMN decision published as one structured PDF
		// — the requirements graph plus every decision's prose, inputs and rule table
		// — as an immutable, per-decision numbered version, optionally shared through
		// a revocable public link. The version line is about sign-off, not about what
		// is running: the decision deployment record (ADR-0319) answers that, and a
		// document is routinely published from a draft before anything is deployed.
		{"POST", "/api/v1/decisions/{decisionId}/documentation", s.decisionDocs.HandleCreate, apiOp{
			summary: "Publish the next documentation version of a decision: the produced PDF plus the decision prose and rule tables it describes", tag: "Documentation", role: RoleModeler,
			req: jsonBody("Documentation upload", schemaObj(map[string]any{
				"title": tString(), "note": tString(), "modelName": tString(), "modelRef": tString(),
				"xml": tString(), "decisions": tArray(), "pdfBase64": tString(),
			}, "pdfBase64")),
			resp: jsonBody("The minted documentation version", tObject())}},
		{"GET", "/api/v1/decisions/{decisionId}/documentation", s.decisionDocs.HandleList, apiOp{
			summary: "A decision's documentation history, newest version first", tag: "Documentation", role: roleAny,
			resp: jsonBody("Documentation versions", tArray())}},
		{"POST", "/api/v1/decisions/{decisionId}/documentation/prune", s.decisionDocs.HandlePrune, apiOp{
			summary: "Prune a decision's documentation history to the newest `keep` versions, deleting older ones and their PDFs", tag: "Documentation", role: RoleModeler,
			req: jsonBody("Retention limit", schemaObj(map[string]any{
				"keep": tInteger(),
			}, "keep")),
			resp: jsonBody("The versions that were pruned", tObject())}},
		{"GET", "/api/v1/decision-docs/{id}", s.decisionDocs.HandleGet, apiOp{
			summary: "Fetch one decision documentation version in full: metadata, the documented decisions and rule tables, and the DMN source it was produced from", tag: "Documentation", role: roleAny,
			resp: jsonBody("Documentation version", tObject())}},
		{"GET", "/api/v1/decision-docs/{id}/pdf", s.decisionDocs.HandleGetPDF, apiOp{
			summary: "Download a decision documentation version's PDF", tag: "Documentation", role: roleAny,
			resp: &bodySpec{mediaType: "application/pdf", schema: tString(), desc: "The published PDF document"}}},
		{"POST", "/api/v1/decision-docs/{id}/share", s.decisionDocs.HandleShare, apiOp{
			summary: "Share one decision documentation version: mint (or return) its revocable public link. Idempotent — a URL readers already hold never rotates", tag: "Documentation", role: RoleModeler,
			resp: jsonBody("The version with its share link", tObject())}},
		{"DELETE", "/api/v1/decision-docs/{id}/share", s.decisionDocs.HandleUnshare, apiOp{
			summary: "Revoke a decision documentation version's public link", tag: "Documentation", role: RoleModeler,
			resp: jsonBody("The version, now private", tObject())}},
		{"DELETE", "/api/v1/decision-docs/{id}", s.decisionDocs.HandleDelete, apiOp{
			summary: "Prune a decision documentation version, taking its public link with it", tag: "Documentation", role: RoleModeler,
			status: http.StatusNoContent}},

		// The atlas hub Blueprint Registry is read through these routes; the one write,
		// the server-side import, goes through the application source import and
		// records where the application came from (ADR-0499 amendment g).
		{"GET", "/api/v1/blueprints/installations", s.handleListHubInstallations, apiOp{
			summary: "Where each application installed through the server-side atlas hub import came from, and what of it this server holds now, read from its own disk and so answered with the registry unreachable: the registry ID, the configured index URL, the fingerprint of the pinned key that signed the index, the publisher, Blueprint, version and exact digest, and the components the verified package carried — the application, its processes, forms, decisions and constants, its release, its catalogues and products — each present, missing, published or unpublished as it is here now, never as a client reported it. status is complete when the import finished and every component is here and the application's newest release carries its processes as they are, partial when one is missing or behind (installing the release again continues it), pending when the server stopped between recording and finishing the import, and removed when the application is gone. Lists the installations into applications the caller may view; who installed one only for an administrator (ADR-0499 amendments g and h)", tag: "Applications", role: RoleModeler,
			resp: jsonBody("atlas hub installations with their components, by application key", tArray())}},
		{"GET", "/api/v1/blueprints", s.handleListBlueprints, apiOp{
			summary: "List releases from the operator-pinned, signed public Blueprint registry (ADR-0499); returns 503 if no registry is configured", tag: "Applications", role: RoleModeler,
			resp: jsonBody("Trusted Blueprint index", tObject())}},
		{"GET", "/api/v1/blueprints/connection", s.handleBlueprintConnection, apiOp{
			summary: "Load the signed Blueprint index as GET /api/v1/blueprints does and stream each station of the way there as it is passed or where it stops — name resolved, TCP connection, TLS handshake, index read, signature verified — one JSON object per line: a start line, a line per station with its timing, facts and, on failure, a cause from a fixed vocabulary (the error text only for an administrator), and a done line carrying the verified index and how many releases this atlas may install; returns 503 if no registry is configured", tag: "Applications", role: RoleModeler,
			resp: &bodySpec{mediaType: "application/x-ndjson", schema: tString(), desc: "One JSON object per line: start, a step per station, done"}}},
		{"GET", "/api/v1/blueprints/{id}/releases/{version}/preview", s.handleBlueprintPreview, apiOp{
			summary: "Download and inspect a signed Blueprint package in memory: content digest, application identity, catalogue IDs, offered products and home-catalogue ownership, requirements and paths; does not import or deploy", tag: "Applications", role: RoleModeler,
			resp: jsonBody("Verified Blueprint preview", tObject())}},
		{"GET", "/api/v1/blueprints/{id}/releases/{version}/architecture", s.handleBlueprintArchitecture, apiOp{
			summary: "The architecture sketch of a signed atlas hub release's application before it is installed (ADR-0539), derived on this server from the process models its package carries and from nothing else: the messages its processes receive, the workers, job types, decisions and calls they name, the data objects and personal data they declare, the roles their user tasks name and the names they throw and catch. It is marked packaged and carries no physical part, no strategy layer, no catalogue products and no applications at the other end of a name — those belong to an installation, and a release published after installing records its own snapshot. ?digest= must equal the digest the preview reported; ?layers= as on a release's architecture route. Does not import or deploy", tag: "Applications", role: RoleModeler,
			resp: jsonBody("The Blueprint release and its derived architecture", schemaObj(map[string]any{
				"blueprintId": tString(), "version": tString(), "digest": tString(), "applicationKey": tString(),
				"application": tString(), "layers": tObject(), "architecture": tObject(),
			}, "blueprintId", "version", "digest", "architecture"))}},
		{"GET", "/api/v1/blueprints/{id}/releases/{version}/architecture.svg", s.handleBlueprintArchitectureSVG, apiOp{
			summary: "The architecture sketch of the route above as a standalone SVG, stamped with the Blueprint, its version and digest instead of a release, and served under a sandbox policy. ?digest= and ?layers= as on the JSON route", tag: "Applications", role: RoleModeler,
			resp: &bodySpec{mediaType: "image/svg+xml", schema: tString(), desc: "The derived architecture sketch"}}},
		{"GET", "/api/v1/blueprints/{id}/releases/{version}/diagrams", s.handleBlueprintDiagrams, apiOp{
			summary: "The BPMN models a signed atlas hub release's package carries, one per process file in its manifest's order, for the Console to draw read-only before anything is installed. ?digest= must equal the digest the preview reported. Does not import or deploy", tag: "Applications", role: RoleModeler,
			resp: jsonBody("The package's process models", schemaObj(map[string]any{
				"blueprintId": tString(), "version": tString(), "digest": tString(), "processes": tArray(),
			}, "blueprintId", "version", "digest", "processes"))}},
		{"GET", "/api/v1/blueprints/{id}/releases/{version}/package", s.handleBlueprintPackage, apiOp{
			summary: "Return verified gzip application package bytes only with If-Match equal to the digest from its preview; import is a separate authorized operation", tag: "Applications", role: RoleModeler,
			resp: &bodySpec{mediaType: "application/gzip", schema: tString(), desc: "Signed and inspected application package"}}},
		{"POST", "/api/v1/blueprints/{id}/releases/{version}/import", s.handleBlueprintImport, apiOp{
			summary: "Install the application of a signed atlas hub release: the server fetches it from its operator-pinned registry, refuses it unless ?digest= equals the digest the preview reported, inspects it and imports it through the same source import POST /api/v1/applications/source performs — the same plan, ?dryRun=true, ?overwrite= and ?keep= decisions (undecided stops with 409 and the plan), editor rule and needs. The package's catalogues are named under cataloguesNotImported and imported in the Console, where a person answers their questions. Before it writes, a real import records the release as pending under the application's key, and records it installed when it finishes; when the record cannot be written, nothing is imported (GET /api/v1/blueprints/installations; ADR-0499, ADR-0467).", tag: "Applications", role: RoleModeler,
			resp: jsonBody("Import result with the release it came from", tObject())}},

		// Process applications (ADR-0128) are the ADR-0034 project reframed as the
		// design-time unit of bundling, versioning, and portability. The canonical
		// surface is /api/v1/applications; each route binds to the same handler as
		// its /api/v1/projects twin below, which is kept as a deprecated alias for
		// one release so existing callers and saved MCP scripts keep working. The
		// on-disk store stays `projects/` and the artifact tag stays `projectId`
		// (zero migration) — the rename is at the API/UI boundary only.
		{"POST", "/api/v1/applications", s.handleCreateProject, apiOp{
			summary: "Create a process application (ADR-0128)", tag: "Applications", role: RoleModeler, req: jsonBody("Application", tObject()), resp: jsonBody("Created application", tObject())}},
		{"GET", "/api/v1/applications", s.handleListProjects, apiOp{
			summary: "List process applications", tag: "Applications", role: roleAny, resp: jsonBody("Applications", tArray())}},
		{"PATCH", "/api/v1/applications/{id}", s.handleUpdateProject, apiOp{
			summary: "Update an application: rename, set visibility (private/shared), or transfer ownership (ADR-0071)", tag: "Applications", role: RoleModeler,
			req:  jsonBody("Update", schemaObj(map[string]any{"name": tString(), "visibility": tString(), "ownerId": tString()})),
			resp: jsonBody("Updated application", tObject())}},
		{"DELETE", "/api/v1/applications/{id}", s.handleDeleteProject, apiOp{
			summary: "Delete a process application. Refused with 409 while it still holds processes, decisions, forms or drafts, which would then belong to no application: move them into another application first (ADR-0544); with ?purge=true everything it owns goes with it — deployed versions after cancelling their running instances, decision deployments, drafts, forms, decision references and models — irreversibly (ADR-0468). Read GET .../deletion-preview first", tag: "Applications", role: RoleModeler, status: http.StatusNoContent}},
		{"GET", "/api/v1/applications/{id}/deletion-preview", s.handleApplicationDeletionPreview, apiOp{
			summary: "What deleting an application with ?purge=true would remove — every deployed version with its running instances, decision deployments, drafts, forms, references and models — and what outside it would stop working: catalogue products binding its processes, order lines that could still start them, other applications' processes evaluating its decisions. Owner only (ADR-0468)", tag: "Applications", role: RoleModeler,
			resp: jsonBody("Deletion preview", tObject())}},
		{"PUT", "/api/v1/applications/{id}/members/{userId}", s.handleSetProjectMember, apiOp{
			summary: "Share an application with a user, or change their role (ADR-0071)", tag: "Applications", role: RoleModeler,
			req:  jsonBody("Member role", schemaObj(map[string]any{"role": tString()}, "role")),
			resp: jsonBody("Updated application", tObject())}},
		{"DELETE", "/api/v1/applications/{id}/members/{userId}", s.handleRemoveProjectMember, apiOp{
			summary: "Revoke a user's membership on an application (ADR-0071)", tag: "Applications", role: RoleModeler, resp: jsonBody("Updated application", tObject())}},
		{"POST", "/api/v1/applications/{id}/validate", s.handleValidateProject, apiOp{
			summary: "Validate an application's artifacts", tag: "Applications", role: RoleModeler, resp: jsonBody("Validation result", tObject())}},
		{"POST", "/api/v1/applications/{id}/copy", s.handleCopyApplication, apiOp{
			summary: "Copy an application into a new one on this server: the new name, a new portable key, and every process and form under its id plus one suffix — idSuffix when given (refused with 409 when an id it gives is taken), else the first of _copy, _copy2, … that leaves every id free — with the references between them rewritten (a process's id, processRef, a call activity's processId, the diagram's bpmnElement, a user task's formId). Decision references become new records pointing at the same models, which sharedModels names. Information models and realizations travel; the copy proposes nothing to the capability map. Releases, deployments, instances, members, start grants, decision drafts and Panorama models stay with the source. constants (default true) copies the application's constants, set only for an administrator as an import sets them; dryRun answers the plan alone. Viewer on the source; the copy is private and the caller's; the protected system application is refused (ADR-0571)", tag: "Applications", role: RoleModeler,
			req: jsonBody("Copy", schemaObj(map[string]any{
				"name": tString(), "idSuffix": tString(), "constants": tBool(), "dryRun": tBool(),
			}, "name")),
			resp: jsonBody("The import result of the copy, with sourceId, ids (source ref to the copy's id) and sharedModels", tObject())}},
		{"POST", "/api/v1/applications/{id}/adopt", s.handleAdoptArtifacts, apiOp{
			summary: "File artifacts that belong to no application under this one: deployed processes (every version, and the other pools of a collaboration), drafts, forms, decision references (with their unfiled decision drafts), decision drafts and decision deployments. Only what belongs to no application — no tag, or an application that no longer exists — may be adopted; one that cannot refuses the whole request with 409 and nothing is written. Needs editor on the application and on each artifact (ADR-0544)", tag: "Applications", role: RoleModeler,
			req: jsonBody("What to adopt", schemaObj(map[string]any{
				"processes": tArray(), "drafts": tArray(), "forms": tArray(), "decisionReferences": tArray(),
				"decisionDrafts": tArray(), "decisionDeployments": tArray(),
			})),
			resp: jsonBody("What was adopted", tObject())}},
		{"GET", "/api/v1/unassigned", s.handleListUnassigned, apiOp{
			summary: "List what belongs to no application and the caller may see — deployed processes with their version keys, drafts, forms, decision references, decision drafts and decision deployments — the inventory POST /api/v1/applications/{id}/adopt files from (ADR-0544)", tag: "Applications", role: RoleModeler,
			resp: jsonBody("Unassigned artifacts", tObject())}},
		{"POST", "/api/v1/applications/{id}/deploy", s.handleDeployProject, apiOp{
			summary: "Deploy an application's artifacts as one bundle, without recording a release (ADR-0128)", tag: "Applications", role: RoleModeler, resp: jsonBody("Deploy result", tObject())}},
		{"POST", "/api/v1/applications/{id}/publish", s.handlePublishApplication, apiOp{
			summary: "Publish an application: deploy its artifacts as one bundle and record the next application release (ADR-0128)", tag: "Applications", role: RoleModeler,
			req:  jsonBody("Publish options", schemaObj(map[string]any{"note": tString()})),
			resp: jsonBody("Publish result with the minted release", tObject())}},
		{"GET", "/api/v1/applications/{id}/releases", s.handleListReleases, apiOp{
			summary: "An application's release history, newest first (ADR-0128). Each release's architecture snapshot is left out; the architecture routes serve it", tag: "Applications", role: roleAny, resp: jsonBody("Releases", tArray())}},
		{"GET", "/api/v1/applications/{id}/releases/{version}/architecture", s.handleReleaseArchitecture, apiOp{
			summary: "A release's architecture snapshot, taken when the release was recorded (ADR-0471): the messages its processes receive, the workers they name, the local decisions they evaluate and the calls they make into processes the release did not ship and the job types they hand to subscribed workers, each with the elements that state it; and, from format version 2, what the recording installation had in place for it — its name, environment and external address, the public start links, and per worker its placement, its endpoint as scheme, host and port, and the worker instances seen serving it; from format version 4 also the rest of a worker's configuration that is not a secret (mail provider, scanner endpoint, agent model, identity policy, whether a credential is configured) and the inbound subscriptions that publish a message the release receives; from format version 5 the data layer: the data objects with the elements that read and write them, the data stores, the classes and whether the application's information model defines them, and each personal-data declaration with the workers and job types that can read it in plaintext, never a value; from format version 6 the business layer (the processes as work, the roles their tasks and lanes name, the catalogue products they carry out) and the strategy layer (the capabilities the release realises and the value streams that use them); from format version 7 the coupling (the messages and signals the release throws and catches, the processes of other applications at the other end of each, and the event feed). A worker's endpoint, configuration and inbound subjects are withheld from a caller who may not see that worker's configuration, the instances from a caller who is not an operator, a catalogue product from a caller who may not maintain its catalogue, and another application's name and processes from a caller who may not see it. ?layers= names the layers to show (strategy, business, application, data, technology; default application,technology): application is the logical part, technology the physical part, data, business and strategy the layers of those names, and the answer's layers field says which the release records and which it shows. 400 names an unknown layer; 404 names a release recorded before snapshots existed, or one that records none of the layers asked for", tag: "Applications", role: roleAny,
			resp: jsonBody("The release and its architecture snapshot", schemaObj(map[string]any{
				"applicationId": tString(), "application": tString(), "releaseId": tString(),
				"version": tInteger(), "publishedAt": tInteger(), "architecture": tObject(),
			}, "applicationId", "version", "architecture"))}},
		{"GET", "/api/v1/applications/{id}/releases/{version}/architecture.svg", s.handleReleaseArchitectureSVG, apiOp{
			summary: "A release's architecture sketch as a standalone SVG (ADR-0471): the ways in on the left, the application on its Atlas node in the middle, the dependencies on the right, with the release, the moment the snapshot was taken and what the sketch does not show written into the image. ?layers= as on the JSON route: the application layer alone is the logical view, the technology layer alone the installation with its worker processes and the systems they reach, the data layer a band below the picture, the strategy and business layers bands above it, any of them alone, and a narrowed picture says which layers it shows. The same snapshot and selection always render to the same bytes", tag: "Applications", role: roleAny,
			resp: &bodySpec{mediaType: "image/svg+xml", schema: tString(), desc: "The architecture sketch"}}},
		{"GET", "/api/v1/applications/{id}/releases/{version}/architecture.xml", s.handleReleaseArchitectureXML, apiOp{
			summary: "A release's architecture snapshot as an ArchiMate Open Exchange document (ADR-0471), for Archi and other architecture tools: the Atlas node, the release as an artifact realising the application component, the messages as application interfaces, the workers as application services and calls into other applications as their components. Generated, never authored, and it says so in its documentation. ?layers= as on the JSON route", tag: "Applications", role: roleAny,
			resp: &bodySpec{mediaType: "application/xml", schema: tString(), desc: "The ArchiMate Model Exchange document"}}},
		{"GET", "/api/v1/applications/{id}/releases/{version}/architecture.embed.svg", s.handleReleaseArchitectureEmbed, apiOp{
			summary: "A release's architecture sketch for a page outside Atlas (ADR-0493, as amended): the SVG of the route above, read as every reader may see it whoever asks — a worker keeps its name and Worker Type and loses its endpoints and configuration, instances and catalogue products are counted, another application is \"another application\", feed endpoints are withheld, and so are the owners of capabilities and value streams. It is what a wiki that shows the sketch to everybody who can open its page reads, with a token of scope diagrams. ?layers= as on the architecture routes", tag: "Applications", role: roleAny,
			resp: &bodySpec{mediaType: "image/svg+xml", schema: tString(), desc: "The architecture sketch, minimal for every reader"}}},
		{"GET", "/api/v1/architectures", s.handleListArchitectures, apiOp{
			summary: "The releases this caller may read an architecture sketch of, by application (ADR-0493, as amended): each application the caller may view with its releases that carry a snapshot, newest first, with the version, release id, when it was published and taken, and the layers it records — nothing about who published it. What a wiki offers when a sketch is inserted into a page", tag: "Applications", role: roleAny,
			resp: jsonBody("Applications and their releases with a sketch", schemaObj(map[string]any{"applications": tArray()}, "applications"))}},
		{"GET", "/api/v1/applications/{id}/releases/{version}/mesh", s.handleReleaseMesh, apiOp{
			summary: "A release's architecture snapshot as Panorama's starmap graph, the release lens (ADR-0495 §4): the same nodes, edges, restricted count, observation time and status the landscape mesh answers, drawn from what the release recorded rather than from this server's resources now, plus a lens object naming the release, when its snapshot was taken and which layers it records. Besides the landscape's kinds it draws messages, signals, job types, the event feed, the systems workers reach, capabilities, value streams, roles, data objects and business objects, and edges for receiving, throwing, accessing, realising, assignment, serving and reaching. Redacted as the architecture routes are: another application this caller may not see is a restricted placeholder, and an endpoint they may not see is left out. ?overlay=1 lays the live state of the release's own process versions (incidents, parked sites, instance counts) and of its workers over it, for an operator, the latter only where they may see that worker's configuration, and dates the graph now instead of at the snapshot; any other caller is answered the graph as recorded with lens.overlayWithheld set. 404 names a release recorded before snapshots existed", tag: "Applications", role: roleAny,
			resp: jsonBody("The release as a starmap graph", schemaObj(map[string]any{
				"nodes": tArray(), "edges": tArray(), "restricted": tInteger(), "observedAt": tInteger(),
				"status": tObject(), "lens": tObject(),
			}, "nodes", "edges", "lens"))}},
		{"GET", "/api/v1/applications/{id}/audit", s.handleListProjectAudit, apiOp{
			summary: "An application's access-control history — shares, revokes, visibility flips, and ownership transfers, newest first; owner-only (ADR-0071)", tag: "Applications", role: RoleModeler, resp: jsonBody("Grant audit events", tArray())}},
		{"GET", "/api/v1/applications/{id}/constants", s.handleGetApplicationConstants, apiOp{
			summary: "The constants an application holds on this installation — read by its processes as application.NAME — and what its deployed processes require of them, each with its state: set, missing, covered by a fallback, or held with another type (ADR-0453)", tag: "Applications", role: roleAny,
			resp: jsonBody("Constants and requirements", tObject())}},
		{"PUT", "/api/v1/applications/{id}/constants", s.handlePutApplicationConstants, apiOp{
			summary: "Replace the constants an application holds on this installation; each is {name, type, value}, the name in capitals (TENANT_ID) and the type string, number, boolean or json. Instances started afterwards take them; running ones keep theirs (ADR-0453)", tag: "Applications", role: RoleAdmin,
			req:  jsonBody("Constants", schemaObj(map[string]any{"constants": tArray()}, "constants")),
			resp: jsonBody("Constants and requirements", tObject())}},
		{"POST", "/api/v1/applications/{id}/constants/import", s.handleImportApplicationConstants, apiOp{
			summary: "Import the constants a package suggests, compared with what the application holds here and with what the last import suggested: a value this installation lacks is set, one still as the last import left it is updated, one an administrator set here while the package suggests what it did before is kept (ahead), and one both sides moved is decided with ?overwrite=/?keep= (refs constant:NAME, or *) — undecided stops the import with 409 and the plan. ?dryRun=true answers the plan alone. Setting a value is an administrator's: anyone else with an editor's role on the application gets the plan and `notSet`, the values an administrator still has to set, and nothing is written or remembered for them (ADR-0467)", tag: "Applications", role: RoleModeler,
			req:  jsonBody("Constants", schemaObj(map[string]any{"constants": tArray()}, "constants")),
			resp: jsonBody("The plan and what was set", tObject())}},
		{"GET", "/api/v1/applications/{id}/deployments", s.handleApplicationDeployments, apiOp{
			summary: "What this application currently has deployed on this server, with per-definition instance counts (ADR-0128)", tag: "Applications", role: roleAny, resp: jsonBody("Application deployments", tObject())}},

		// Process-scoped start grants (ADR-0516): who besides an operator may start a
		// process of an application, through the self-service routes that record
		// approves. Administration is an administrator's alone, from their own
		// session; none of these routes lets anybody start anything.
		{"GET", "/api/v1/applications/{id}/start-grants", s.startGrantAdmin.HandleList, apiOp{
			summary: "Every process of an application that was ever granted for a self-service start, revoked ones included, by process id: the current revision, whether it is granted, the user and group ids it names, and whether the process would be offered now — blockers, the codes the preview uses (empty: offered), with the newest version's definitionKey and version (ADR-0516). A process that cannot be resolved fails the list with 500 rather than reading as offered. Admin only; refused with 403 on a server without authentication", tag: "Applications", role: RoleAdmin,
			resp: jsonBody("Start grants", schemaObj(map[string]any{"items": tArray()}, "items"))}},
		{"GET", "/api/v1/applications/{id}/start-grants/{processId}", s.startGrantAdmin.HandleGet, apiOp{
			summary: "One process's start grant within an application (ADR-0516), with whether the process would be offered now: blockers, the codes the preview uses (empty: offered), and the newest version's definitionKey and version, absent when none is deployed. A process never granted answers revision 0 and an empty audience: nobody may start it, which is the default. 404 for an application that does not exist and has no grant record. Admin only", tag: "Applications", role: RoleAdmin,
			resp: jsonBody("The start grant", schemaObj(map[string]any{"applicationId": tString(), "processId": tString(), "revision": tInteger(), "granted": tBool(), "userIds": tStrings(), "groupIds": tStrings(), "changedAt": tInteger(), "changedBy": tString(), "blockers": tStrings(), "definitionKey": tInteger(), "version": tInteger()}, "applicationId", "processId", "revision", "granted", "userIds", "groupIds", "blockers"))}},
		{"PUT", "/api/v1/applications/{id}/start-grants/{processId}", s.startGrantAdmin.HandlePut, apiOp{
			summary: "Grant, or wholly replace, who may start a process of an application through the self-service routes (ADR-0516): explicit user ids and group ids of this server's directory, never names. expectedRevision is required (0 for a scope never granted) and a stale one answers 409 with currentRevision. The application must exist and not be a protected system application, the newest deployed version of the process must be filed under it, and every id must name an existing account or group; ids are sorted and must not repeat. The actor and the time are the server's: a body naming them is refused. Durable — written and fsynced — before the answer, and audited. Granting exactly the audience already granted writes nothing (changed false). Admin only, from their own signed-in session; 403 on a server without authentication. A grant is not the user role: a person also needs that role and a signed-in session", tag: "Applications", role: RoleAdmin,
			req:  jsonBody("The audience", schemaObj(map[string]any{"userIds": tStrings(), "groupIds": tStrings(), "expectedRevision": tInteger(), "applicationId": tString(), "processId": tString()}, "expectedRevision")),
			resp: jsonBody("The start grant as it now stands, and whether this request changed it", tObject())}},
		{"DELETE", "/api/v1/applications/{id}/start-grants/{processId}", s.startGrantAdmin.HandleDelete, apiOp{
			summary: "Revoke a process's start grant within an application (ADR-0516). ?expectedRevision= is required; a stale one answers 409 with currentRevision. Every authorization check after the durable revocation refuses; a start that passed its check before may still finish. Works whether or not the application and process still exist, and revoking what is already revoked writes nothing (changed false). Admin only, from their own signed-in session", tag: "Applications", role: RoleAdmin,
			resp: jsonBody("The start grant as it now stands, and whether this request changed it", tObject())}},
		{"GET", "/api/v1/applications/{id}/start-grants/{processId}/history", s.startGrantAdmin.HandleHistory, apiOp{
			summary: "Every audited change of a process's start grant, newest first: revision, time, the administrator who made it, grant or revoke, and the whole audience it left (ADR-0516). Admin only", tag: "Applications", role: RoleAdmin,
			resp: jsonBody("Audited changes", schemaObj(map[string]any{"items": tArray(), "total": tInteger()}, "items", "total"))}},
		{"GET", "/api/v1/applications/{id}/start-grants/{processId}/preview", s.startGrantAdmin.HandlePreview, apiOp{
			summary: "Whether one account (?userId=) or one group (?groupId=) would be offered a process for a self-service start now, and why not (ADR-0516): granted and matchedBy (user, group:<id>, from the directory's current membership), accountIssues (disabled, missing-user-role), and blockers on the process's newest version (application-missing, application-protected, not-deployed, newest-version-in-other-application, not-executable, inactive, trigger-only, constants-missing). Writes nothing. Admin only", tag: "Applications", role: RoleAdmin,
			resp: jsonBody("The preview", tObject())}},

		// Published process interfaces (ADR-0373): the small, versioned contract a
		// process offers another domain, derived from a deployed definition and
		// published as an act, with the right to read it (view) and to deliver to it
		// (send) granted apart. A consumer reads the contract and never the elements
		// behind it; the publishing application's members read the binding too.
		{"GET", "/api/v1/published-interfaces", s.pubInterfaceSvc.HandleList, apiOp{
			summary: "The published process interfaces the caller may see, by id — and only those: one the caller may not view is not listed (ADR-0373). Each with its latest contract version, whether that version is deprecated and available (unavailableReasons: definition-missing, definition-inactive, definition-in-other-application), its entry point names, public, and maySend. processId and applicationId only for the publishing application's members", tag: "Processes", role: roleAny,
			resp: jsonBody("Published interfaces", schemaObj(map[string]any{"items": tArray(), "total": tInteger()}, "items", "total"))}},
		{"GET", "/api/v1/published-interfaces/{id}", s.pubInterfaceSvc.HandleGet, apiOp{
			summary: "One published interface with every contract version (ADR-0373): each version's contract — entry points (name, kind, starts, correlationKey, payload), returns (errors, escalations, reply messages) and terminal outcomes — whether it is deprecated, and whether it is available. Visible to anybody when public, to the view grant's audience and to the publishing application's members; 404 otherwise, as for one that does not exist. Only the members read each version's binding (definition and element ids), and only the application owner reads the grants", tag: "Processes", role: roleAny,
			resp: jsonBody("The interface", tObject())}},
		{"GET", "/api/v1/published-interfaces/{id}/versions/{version}", s.pubInterfaceSvc.HandleGetVersion, apiOp{
			summary: "One contract version of a published interface (ADR-0373), visible as the interface is. A version is immutable; its binding may move to a newer definition that realizes the same contract", tag: "Processes", role: roleAny,
			resp: jsonBody("The contract version", tObject())}},
		{"GET", "/api/v1/published-interfaces/{id}/history", s.pubInterfaceSvc.HandleHistory, apiOp{
			summary: "The audit of a published interface, newest first: every publish, rebind, deprecation and grant change with its revision, time and actor, and for a grant change the whole of both audiences it left (ADR-0373, ADR-0184). The publishing application owner's to read", tag: "Processes", role: RoleModeler,
			resp: jsonBody("Audited changes", schemaObj(map[string]any{"items": tArray(), "total": tInteger()}, "items", "total"))}},
		{"GET", "/api/v1/processes/{key}/interface-candidates", s.pubInterfaceSvc.HandleCandidates, apiOp{
			summary: "What one deployed definition offers for publication as an interface (ADR-0373): every element a message can reach (message start, intermediate catch, receive task, event subprocess, message boundary) with its kind, whether it starts an instance, its message name, correlation key and the payload the model states (an information-model class, the names its output mappings read, or untyped); every root-scope end event as a terminal outcome; the error and escalation codes that can leave an instance uncaught; and the messages it throws. Also the interfaces this process already publishes. For the application's members", tag: "Processes", role: roleAny,
			resp: jsonBody("Candidates", tObject())}},
		{"POST", "/api/v1/published-interfaces/{id}/versions", s.pubInterfaceSvc.HandlePublish, apiOp{
			summary: "Publish a new contract version of an interface, creating it on its first (ADR-0373). The body names the deployed definition (definitionKey), which of its elements are entry points and under what name ({name, elementId}), what every root-scope end event is called ({name, elementIds} — all of them, several may share one outcome of one kind), and which thrown messages are replies; kind, correlation key, payload, errors and escalations are derived, never typed. expectedRevision is required (0 for a new interface). The id is a lower-case slug fixed to the process. A contract equal to the newest version's is refused with 409 — rebind it instead. A commitment is refused: nothing measures one yet. Needs an editor's role on the definition's application and authentication; problems are answered as a list", tag: "Processes", role: RoleModeler,
			req:  jsonBody("The selection", schemaObj(map[string]any{"definitionKey": tInteger(), "entryPoints": tArray(), "outcomes": tArray(), "replies": tStrings(), "expectedRevision": tInteger()}, "definitionKey", "entryPoints", "expectedRevision")),
			resp: jsonBody("The interface as it now stands, and the version published", tObject())}},
		{"PUT", "/api/v1/published-interfaces/{id}/versions/{version}/binding", s.pubInterfaceSvc.HandleRebind, apiOp{
			summary: "Rebind one contract version to another deployed definition of the same process and application — the publisher's refactoring behind an unchanged contract (ADR-0373). The element mapping defaults to the current one; entryPoints and outcomes may give it anew where an element was renamed. The definition must realize exactly the version's contract; one that does not is refused with 409 and what differs, which is a new version. expectedRevision is required. Needs an editor's role", tag: "Processes", role: RoleModeler,
			req:  jsonBody("The definition and, optionally, the new element mapping", schemaObj(map[string]any{"definitionKey": tInteger(), "entryPoints": tArray(), "outcomes": tArray(), "expectedRevision": tInteger()}, "definitionKey", "expectedRevision")),
			resp: jsonBody("The interface as it now stands", tObject())}},
		{"POST", "/api/v1/published-interfaces/{id}/versions/{version}/deprecation", s.pubInterfaceSvc.HandleDeprecate, apiOp{
			summary: "Deprecate one contract version, with an optional note saying what to move to (ADR-0373, the vocabulary of ADR-0130). The version stays readable and deliverable; deprecating is not undone, and deprecating again answers 409. expectedRevision is required. Needs an editor's role", tag: "Processes", role: RoleModeler,
			req:  jsonBody("The note", schemaObj(map[string]any{"note": tString(), "expectedRevision": tInteger()}, "expectedRevision")),
			resp: jsonBody("The interface as it now stands", tObject())}},
		{"PUT", "/api/v1/published-interfaces/{id}/grants", s.pubInterfaceSvc.HandleSetGrants, apiOp{
			summary: "Wholly replace who may view and who may send to a published interface (ADR-0373): public (viewable without a grant; never implies send), view and send, each {userIds, groupIds} of this server's directory. The rights are separate: seeing a contract lets nobody deliver to it. Every id must exist; expectedRevision is required. Audited with both audiences. The application owner's act, from their own signed-in session. The send grant is what the peer endpoint of ADR-0372 will check; until it exists, it lets nobody deliver anything", tag: "Processes", role: RoleModeler,
			req:  jsonBody("The grants", schemaObj(map[string]any{"public": tBool(), "view": tObject(), "send": tObject(), "expectedRevision": tInteger()}, "expectedRevision")),
			resp: jsonBody("The interface as it now stands", tObject())}},

		{"POST", "/api/v1/applications/import", s.handleImportBundle, apiOp{
			summary: "Receive a published application bundle from a peer atlas: validate and deploy it all-or-nothing, then record the publisher's release (ADR-0129). The only operation a deploy token may reach.", tag: "Applications", role: RoleModeler,
			req: jsonBody("Bundle", schemaObj(map[string]any{
				"application": tString(), "release": tObject(), "artifacts": tArray(),
			}, "application", "release", "artifacts")),
			resp: jsonBody("Import result", tObject())}},

		{"POST", "/api/v1/applications/{id}/releases/{version}/promote", s.handlePromoteRelease, apiOp{
			summary: "Promote an existing release to one or more deployment targets: ship the frozen artifacts to peer atlas servers, reported per target (ADR-0129)", tag: "Applications", role: RoleModeler,
			req:  jsonBody("Targets", schemaObj(map[string]any{"targetIds": tArray()}, "targetIds")),
			resp: jsonBody("Per-target promotion results", tObject())}},

		{"GET", "/api/v1/applications/{id}/source", s.handleExportApplicationSource, apiOp{
			summary: "Download an application's source — its drafts, forms, and decision references — as the curated source layout (a manifest plus native .bpmn and .form.json files) in a gzip tar. A decision model this server keeps in its own model folder travels as a .dmn file beside its references; one served by a remote temis service stays a reference. ?constants=true adds the constants the application holds here as constants.json, a suggestion the importing server compares and asks about. The manifest names under needs what the drafts read from the installation and no tree carries: server constants, application constants and configured workers (ADR-0134, ADR-0467)", tag: "Applications", role: RoleModeler,
			resp: &bodySpec{mediaType: "application/gzip", schema: tString(), desc: "A gzip-compressed tar of the application's source tree"}}},
		{"GET", "/api/v1/applications/{id}/package", s.handleExportApplicationPackage, apiOp{
			summary: "Download an application package — what `atlas export` writes — as one gzip tar: the application's source tree (as GET …/source answers it; ?constants=true with its constants), with ?workers=true the Workers its processes name as worker.json at the root (never a secret; ADR-0599), and with ?catalog= (repeatable or comma-separated) those catalogues as katalog.json, every group and person they name turned into a {{question}} in fragen.json and answered by name in antworten.json, and a process a product is bound to carried once. A catalogue needs the productmanager role and a maintainer's access, as its own export does; the source a viewer's. ?preview=true answers what the package would hold — files, products, questions, notes and warnings — instead of the archive (ADR-0467)", tag: "Applications", role: RoleModeler,
			resp: &bodySpec{mediaType: "application/gzip", schema: tString(), desc: "A gzip-compressed tar of the package"}}},
		{"GET", "/api/v1/applications/packages", s.handleExportApplicationPackages, apiOp{
			summary: "Download several applications as one package set, a gzip tar: atlas-packages.json naming a folder per ?application= (repeatable or comma-separated), each folder the package GET …/{id}/package answers for that application without catalogues (?constants=true with its constants), with ?workers=true the Workers its processes name as worker.json at the root (never a secret; ADR-0599), and every ?catalog= once at the root as katalog.json, fragen.json and antworten.json, built against all of the applications, so a process a product is bound to is carried by whichever application holds it. Every application needs a viewer's access and one the caller may not read refuses the whole set; a catalogue needs the productmanager role and a maintainer's access. ?preview=true answers what the set would hold — the folders, the root files, products, questions, notes and warnings — instead of the archive. `atlas import` and the Console's import install a set application by application, then its catalogues (ADR-0593)", tag: "Applications", role: RoleModeler,
			resp: &bodySpec{mediaType: "application/gzip", schema: tString(), desc: "A gzip-compressed tar of the package set"}}},
		{"GET", "/api/v1/applications/{id}/needs", s.handleApplicationNeeds, apiOp{
			summary: "What an application's drafts need from the installation they run on and no source download carries — the server constants and application constants they read, the configured workers they name — each with how this server answers it (set, missing, fallback, type-mismatch; configured, missing, other-type, unusable), the drafts whose needs could not be read because they do not compile, how many constant values the application holds here, and the catalogues the caller may put in its package, each marked bound when one of its products runs on a process of the application (ADR-0467)", tag: "Applications", role: RoleModeler,
			resp: jsonBody("Needs", tObject())}},
		{"POST", "/api/v1/applications/source", s.handleImportApplicationSource, apiOp{
			summary: "Read a source tree into this server. The application is identified by the portable key in the manifest — created when this server has never seen it, updated in place when it has. Never deletes: local artifacts the tree omits are reported, not removed. Decision models the tree carries are compiled first and stored under their handles; a handle holding a different model that a decision outside the application uses is refused with 409, and a server whose models come from a remote temis service names them under modelsSkipped. Each artifact is compared with this server's and with the version the last import brought: new and behind (as the last import left it, newer in the tree) are written, unchanged and ahead (edited here, as before in the tree) are left, and changed (both moved, or never imported) is written only when ?overwrite= names it and kept when ?keep= does — undecided stops the import with 409 and the plan; ?dryRun=true answers the plan alone. Constants the tree carries (constant:NAME) are planned alike and set only for an administrator; anyone else gets constantsNotSet. The answer names under needs what the tree's processes read from this installation and how it answers each once the import is in (ADR-0134, ADR-0467). A format-4 tree also carries the application's information models (infomodel:NAME, planned like artifacts), its realizations (realizations:KEY, the application's own, replaced as the tree states them) and proposals for the capability map: a key the map has is linked and never written over; one it lacks is a gap that stops the import until ?adopt= files the proposal, ?map=capability:KEY=EXISTING files it under a key the map has, or ?omit= leaves it out (ADR-0528).", tag: "Applications", role: RoleModeler,
			req:  &bodySpec{mediaType: "application/gzip", schema: tString(), desc: "A gzip tar of a source tree, as produced by GET /api/v1/applications/{id}/source"},
			resp: jsonBody("Import result", tObject())}},

		{"GET", "/api/v1/applications/{id}/targets", s.handleApplicationTargets, apiOp{
			summary: "What each configured deployment target currently runs for this application; best-effort, an unreachable peer is reported as such (ADR-0129)", tag: "Applications", role: RoleModeler,
			resp: jsonBody("Per-target status", tArray())}},

		{"POST", "/api/v1/targets", s.handleCreateTarget, apiOp{
			summary: "Register a deployment target: a peer atlas this server can promote releases to; credentials are stored by reference, never by value (admin-only, ADR-0129). credentialRef is what a promotion presents and readCredentialRef what a read of the peer presents — its descriptor, and the estate altitude's landscape (ADR-0402) — because a token carries one scope and the two jobs need different ones: a deploy credential is refused both read routes, and a landscape credential is refused the import route. Leave readCredentialRef empty to present the same credential for both, which is what every target configured before it did", tag: "Deployment targets", role: RoleAdmin,
			req: jsonBody("Target", schemaObj(map[string]any{
				"name": tString(), "baseUrl": tString(), "kind": tString(),
				"credentialRef": tString(), "readCredentialRef": tString(),
			}, "name", "baseUrl")),
			resp: jsonBody("Created target", tObject())}},
		{"GET", "/api/v1/targets", s.handleListTargets, apiOp{
			summary: "List deployment targets and the application bindings learned from them (ADR-0129)", tag: "Deployment targets", role: RoleModeler,
			resp: jsonBody("Targets", tArray())}},
		{"DELETE", "/api/v1/targets/{id}", s.handleDeleteTarget, apiOp{
			summary: "Remove a deployment target (admin-only, ADR-0129)", tag: "Deployment targets", role: RoleAdmin, status: http.StatusNoContent}},

		{"POST", "/api/v1/deploy-tokens", s.handleCreateDeployToken, apiOp{
			summary: "Mint a deploy token for a peer atlas to publish here; the secret is returned once and never again (admin-only, ADR-0129)", tag: "Deploy tokens", role: RoleAdmin,
			req:  jsonBody("Token name", schemaObj(map[string]any{"name": tString()}, "name")),
			resp: jsonBody("Minted token, including its one-time secret", tObject())}},
		{"GET", "/api/v1/deploy-tokens", s.handleListDeployTokens, apiOp{
			summary: "List deploy tokens by identity and provenance; secrets are not stored and never returned (admin-only, ADR-0129)", tag: "Deploy tokens", role: RoleAdmin,
			resp: jsonBody("Deploy tokens", tArray())}},
		{"DELETE", "/api/v1/deploy-tokens/{id}", s.handleRevokeDeployToken, apiOp{
			summary: "Revoke a deploy token, effective immediately (admin-only, ADR-0129)", tag: "Deploy tokens", role: RoleAdmin,
			status: http.StatusNoContent}},

		{"POST", "/api/v1/api-tokens", s.handleCreateAPIToken, apiOp{
			summary: "Mint an API token for a machine — a worker on another host, a stdio MCP adapter, a CI job. The secret is returned once and never again — or, with vaultSecret, sealed in this server's vault under that name and not returned at all; the scope bounds what it may reach and the lifetime when it stops working (admin-only, ADR-0194)", tag: "API tokens", role: RoleAdmin,
			req: jsonBody("Token name, scope (full, worker, metrics, status, diagrams, directory, inventory, landscape or events), as reach the projects a landscape token may see (required), the projects whose architecture sketches a diagrams token reads (optional; none reads none), or the catalogues whose products an events token reads (optional; none reads the whole feed), and lifetime in days (0 = never expires). A token carries its minter's non-admin roles, except an events token, which carries feedreader and nothing else. vaultSecret (optional) names the vault secret to seal the token as — e.g. atlas, which the shop's system processes present (ADR-0411); an existing secret of that name is replaced, and without a vault (503) or when the vault refuses the write no token is minted", schemaObj(map[string]any{
				"name": tString(), "scope": tString(), "reach": tArray(), "expiresInDays": tInteger(), "vaultSecret": tString(),
			}, "name", "scope")),
			resp: jsonBody("Minted token: its one-time secret as token, or, when sealed in the vault, vaultSecret and no secret", tObject())}},
		{"GET", "/api/v1/api-tokens", s.handleListAPITokens, apiOp{
			summary: "List API tokens by identity, scope, lifetime and provenance; secrets are not stored and never returned (admin-only, ADR-0194)", tag: "API tokens", role: RoleAdmin,
			resp: jsonBody("API tokens", tArray())}},
		{"DELETE", "/api/v1/api-tokens/{id}", s.handleRevokeAPIToken, apiOp{
			summary: "Revoke an API token, effective immediately (admin-only, ADR-0194)", tag: "API tokens", role: RoleAdmin,
			status: http.StatusNoContent}},

		{"POST", "/api/v1/oauth-clients", s.handleRegisterOAuthClient, apiOp{
			summary: "Register an OAuth client — a hosted application allowed to ask a person for access. The secret is returned once and never again (admin-only, ADR-0200)", tag: "OAuth", role: RoleAdmin,
			req: jsonBody("Client name and the exact redirect URIs it may be sent back to", schemaObj(map[string]any{
				"name": tString(), "redirectUris": tArray(),
			}, "name", "redirectUris")),
			resp: jsonBody("Registered client, including its one-time secret", tObject())}},
		{"GET", "/api/v1/oauth-clients", s.handleListOAuthClients, apiOp{
			summary: "List registered OAuth clients; secrets are not stored and never returned (admin-only, ADR-0200)", tag: "OAuth", role: RoleAdmin,
			resp: jsonBody("OAuth clients", tArray())}},
		{"DELETE", "/api/v1/oauth-clients/{id}", s.handleDeleteOAuthClient, apiOp{
			summary: "Remove an OAuth client and revoke every grant approved for it (admin-only, ADR-0200)", tag: "OAuth", role: RoleAdmin,
			status: http.StatusNoContent}},
		{"GET", "/api/v1/oauth-grants", s.handleListOAuthGrants, apiOp{
			summary: "List standing OAuth approvals — your own, or everyone's for an administrator (ADR-0200)", tag: "OAuth", role: roleAny,
			resp: jsonBody("OAuth grants", tArray())}},
		{"DELETE", "/api/v1/oauth-grants/{id}", s.handleRevokeOAuthGrant, apiOp{
			summary: "Withdraw an OAuth approval, effective on the next request. Your own, or anyone's for an administrator (ADR-0200)", tag: "OAuth", role: roleAny,
			status: http.StatusNoContent}},
		{"GET", "/api/v1/connected-systems", s.handleListConnectedSystems, apiOp{
			summary: "List the connected systems (ADR-0512): per system its host and name, who approved it and when, its capabilities with their reach of projects, whether its people may connect without being asked (pre-consent), how many people are connected, when it last used Atlas, and for one no longer connected when and why it was disconnected (admin-only)", tag: "OAuth", role: RoleAdmin,
			resp: jsonBody("Connected systems", tArray())}},
		{"PUT", "/api/v1/connected-systems/{id}/preconsent", s.handleSetSystemPreconsent, apiOp{
			summary: "Turn a connected system's pre-consent off, so its people are asked on the consent screen before they connect; only {\"preconsent\": false} is accepted — pre-consent is given by approving the system (admin-only, ADR-0512)", tag: "OAuth", role: RoleAdmin,
			req:    jsonBody("Pre-consent", schemaObj(map[string]any{"preconsent": tBool()}, "preconsent")),
			status: http.StatusNoContent}},
		{"DELETE", "/api/v1/connected-systems/{id}", s.handleDisconnectSystem, apiOp{
			summary: "Disconnect a connected system: its system grant is withdrawn, and with ?people=withdraw every person's grant of the same client too (admin-only, ADR-0512)", tag: "OAuth", role: RoleAdmin,
			status: http.StatusNoContent}},
		{"GET", "/api/v1/me/connected-systems", s.handleMyConnectedSystems, apiOp{
			summary: "The connected systems you are connected to, and those an administrator pre-approved for you, with whether you declined them (ADR-0512)", tag: "OAuth", role: roleAny,
			resp: jsonBody("Your connected systems", tArray())}},
		{"POST", "/api/v1/me/connected-systems/withdraw", s.handleWithdrawFromSystem, apiOp{
			summary: "Withdraw your own grants of a connected system and decline it, so pre-consent does not connect you to it again without your asking (ADR-0512)", tag: "OAuth", role: roleAny,
			req:    jsonBody("The system's client id", schemaObj(map[string]any{"clientId": tString()}, "clientId")),
			status: http.StatusNoContent}},
		{"GET", "/api/v1/oauth/authorize-context", s.handleAuthorizeContext, apiOp{
			summary: "What the consent screen is being asked to approve: the client, the resource, and who is signed in (ADR-0200)", tag: "OAuth", role: roleAny,
			resp: jsonBody("Consent context", tObject())}},
		{"POST", "/api/v1/oauth/authorize", s.handleApprove, apiOp{
			summary: "Record a person's decision on an authorization request and return where their browser should go next (ADR-0200)", tag: "OAuth", role: roleAny,
			req:  jsonBody("The authorization request, repeated, plus the decision", tObject()),
			resp: jsonBody("Where to send the browser", tObject())}},

		// Deprecated aliases (ADR-0128): the pre-rename /projects surface. Same
		// handlers as /applications above; retained for one release for compat.
		{"POST", "/api/v1/projects", s.handleCreateProject, apiOp{
			summary: "Create a project (deprecated: use POST /api/v1/applications)", tag: "Projects", role: RoleModeler, deprecated: true, req: jsonBody("Project", tObject()), resp: jsonBody("Created project", tObject())}},
		{"GET", "/api/v1/projects", s.handleListProjects, apiOp{
			summary: "List projects (deprecated: use GET /api/v1/applications)", tag: "Projects", role: roleAny, deprecated: true, resp: jsonBody("Projects", tArray())}},
		{"PATCH", "/api/v1/projects/{id}", s.handleUpdateProject, apiOp{
			summary: "Update a project (deprecated: use PATCH /api/v1/applications/{id})", tag: "Projects", role: RoleModeler, deprecated: true,
			req:  jsonBody("Update", schemaObj(map[string]any{"name": tString(), "visibility": tString(), "ownerId": tString()})),
			resp: jsonBody("Updated project", tObject())}},
		{"DELETE", "/api/v1/projects/{id}", s.handleDeleteProject, apiOp{
			summary: "Delete a project (deprecated: use DELETE /api/v1/applications/{id})", tag: "Projects", role: RoleModeler, deprecated: true, status: http.StatusNoContent}},
		{"PUT", "/api/v1/projects/{id}/members/{userId}", s.handleSetProjectMember, apiOp{
			summary: "Share a project with a user (deprecated: use PUT /api/v1/applications/{id}/members/{userId})", tag: "Projects", role: RoleModeler, deprecated: true,
			req:  jsonBody("Member role", schemaObj(map[string]any{"role": tString()}, "role")),
			resp: jsonBody("Updated project", tObject())}},
		{"DELETE", "/api/v1/projects/{id}/members/{userId}", s.handleRemoveProjectMember, apiOp{
			summary: "Revoke a user's membership on a project (deprecated: use DELETE /api/v1/applications/{id}/members/{userId})", tag: "Projects", role: RoleModeler, deprecated: true, resp: jsonBody("Updated project", tObject())}},
		{"POST", "/api/v1/projects/{id}/validate", s.handleValidateProject, apiOp{
			summary: "Validate a project's artifacts (deprecated: use POST /api/v1/applications/{id}/validate)", tag: "Projects", role: RoleModeler, deprecated: true, resp: jsonBody("Validation result", tObject())}},
		{"POST", "/api/v1/projects/{id}/deploy", s.handleDeployProject, apiOp{
			summary: "Deploy a project's artifacts (deprecated: use POST /api/v1/applications/{id}/deploy)", tag: "Projects", role: RoleModeler, deprecated: true, resp: jsonBody("Deploy result", tObject())}},
		{"GET", "/api/v1/projects/{id}/audit", s.handleListProjectAudit, apiOp{
			summary: "A project's access-control history (deprecated: use GET /api/v1/applications/{id}/audit)", tag: "Projects", role: RoleModeler, deprecated: true, resp: jsonBody("Grant audit events", tArray())}},

		{"POST", "/api/v1/playground/sessions", s.playground.HandleOpen, apiOp{
			summary: "Open a Playground session on a draft, a deployed definition, or an inline model", tag: "Playground", role: RoleModeler,
			req: jsonBody("Session to open", tObject()), resp: jsonBody("Session", tObject())}},
		{"GET", "/api/v1/playground/sessions/{id}", s.playground.HandleStatus, apiOp{
			summary: "Read a Playground session's state", tag: "Playground", role: RoleModeler, resp: jsonBody("Session", tObject())}},
		{"DELETE", "/api/v1/playground/sessions/{id}", s.playground.HandleClose, apiOp{
			summary: "Close a Playground session and discard its sandbox", tag: "Playground", role: RoleModeler, resp: jsonBody("Closed", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/cases", s.playground.HandleStartCase, apiOp{
			summary: "Start one case in a Playground session", tag: "Playground", role: RoleModeler,
			req: jsonBody("Start variables", tObject()), resp: jsonBody("Case", tObject())}},
		{"GET", "/api/v1/playground/sessions/{id}/cases/{caseKey}", s.playground.HandleCase, apiOp{
			summary: "Read what became of one Playground case", tag: "Playground", role: RoleModeler, resp: jsonBody("Case", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/run", s.playground.HandleRun, apiOp{
			summary: "Run a Playground session until it comes to rest, its budget stops it, or it is paused", tag: "Playground", role: RoleModeler,
			resp: jsonBody("Progress", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/step", s.playground.HandleStep, apiOp{
			summary: "Carry out exactly one occurrence in a Playground session", tag: "Playground", role: RoleModeler, resp: jsonBody("Occurrence", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/pause", s.playground.HandlePause, apiOp{
			summary: "Hold a Playground run at its next occurrence", tag: "Playground", role: RoleModeler, resp: jsonBody("Paused", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/resume", s.playground.HandleResume, apiOp{
			summary: "Let a paused Playground session run again", tag: "Playground", role: RoleModeler, resp: jsonBody("Paused", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/clock", s.playground.HandleAdvanceClock, apiOp{
			summary: "Jump a Playground session's simulated clock and fire what came due", tag: "Playground", role: RoleModeler,
			req: jsonBody("Advance", tObject()), resp: jsonBody("Simulated time", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/messages", s.playground.HandlePublishMessage, apiOp{
			summary: "Publish a message into a Playground session", tag: "Playground", role: RoleModeler,
			req: jsonBody("Message", tObject()), resp: jsonBody("Published", tObject())}},
		{"GET", "/api/v1/playground/sessions/{id}/tasks", s.playground.HandleTasks, apiOp{
			summary: "List the Playground jobs waiting for a person", tag: "Playground", role: RoleModeler, resp: jsonBody("Tasks", tArray())}},
		{"POST", "/api/v1/playground/sessions/{id}/tasks/{jobKey}/complete", s.playground.HandleCompleteTask, apiOp{
			summary: "Complete a parked Playground task by hand", tag: "Playground", role: RoleModeler,
			req: jsonBody("Output variables", tObject()), resp: jsonBody("Completed", tObject())}},
		{"GET", "/api/v1/playground/sessions/{id}/overlay", s.playground.HandleOverlay, apiOp{
			summary: "Read a Playground run's per-element visit counts", tag: "Playground", role: RoleModeler, resp: jsonBody("Element visits", tObject())}},
		{"GET", "/api/v1/playground/sessions/{id}/heatmap", s.playground.HandleHeatMap, apiOp{
			summary: "Read a Playground run's element and sequence-flow token counts, including the paths it never took",
			tag:     "Playground", role: RoleModeler, resp: jsonBody("Heat map", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/runs", s.playground.HandleStartRun, apiOp{
			summary: "Start a Playground batch over a dataset listed inline or described field by field", tag: "Playground", role: RoleModeler,
			req: jsonBody("Cases or a dataset description, and an arrival profile", tObject()), resp: jsonBody("Run status", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/generate", s.playground.HandleGeneratePreview, apiOp{
			summary: "Preview the first cases a Playground dataset description would produce", tag: "Playground", role: RoleModeler,
			req: jsonBody("A dataset description", tObject()), resp: jsonBody("The first generated cases", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/arrivals", s.playground.HandleArrivalProfile, apiOp{
			summary: "Preview the shape of a Playground arrival stream: how many cases land in each slice of the time it covers",
			tag:     "Playground", role: RoleModeler,
			req: jsonBody("A case count and an arrival profile", tObject()), resp: jsonBody("The stream's shape", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/runs/csv", s.playground.HandleStartRunFromCSV, apiOp{
			summary: "Start a Playground batch over an uploaded CSV, one case per row", tag: "Playground", role: RoleModeler,
			resp: jsonBody("Run status", tObject())}},
		{"GET", "/api/v1/playground/sessions/{id}/runs", s.playground.HandleRunStatus, apiOp{
			summary: "Read how far a Playground batch has got", tag: "Playground", role: RoleModeler, resp: jsonBody("Run status", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/runs/cancel", s.playground.HandleCancelRun, apiOp{
			summary: "Stop a Playground batch, leaving what it did readable", tag: "Playground", role: RoleModeler, resp: jsonBody("Run status", tObject())}},
		{"GET", "/api/v1/playground/sessions/{id}/report", s.playground.HandleReport, apiOp{
			summary: "Read a Playground run's summary: outcomes, durations, elements and pools", tag: "Playground", role: RoleModeler,
			resp: jsonBody("Run report", tObject())}},
		{"GET", "/api/v1/playground/sessions/{id}/results", s.playground.HandleResults, apiOp{
			summary: "Read one page of a Playground run's per-case results", tag: "Playground", role: RoleModeler,
			resp: jsonBody("Results page", tObject())}},
		{"GET", "/api/v1/playground/sessions/{id}/results.csv", s.playground.HandleResultsCSV, apiOp{
			summary: "Download a Playground run's per-case results as CSV", tag: "Playground", role: RoleModeler,
			resp: csvBody("Results as CSV")}},
		{"POST", "/api/v1/playground/sessions/{id}/verdict", s.playground.HandleVerdict, apiOp{
			summary: "Judge a Playground run against a set of expectations, run-wide and per case", tag: "Playground", role: RoleModeler,
			req: jsonBody("Expectations, including per-case rules in FEEL", tObject()), resp: jsonBody("Verdict", tObject())}},
		{"POST", "/api/v1/playground/sessions/{id}/compare", s.playground.HandleCompare, apiOp{
			summary: "Set a Playground run beside an earlier run's report", tag: "Playground", role: RoleModeler,
			req: jsonBody("A baseline report", tObject()), resp: jsonBody("Comparison", tObject())}},

		{"POST", "/api/v1/playground/scenarios", s.handleSaveScenario, apiOp{
			summary: "Save a Playground scenario: the requests that make a run, and what it must show", tag: "Playground",
			role: RoleModeler, req: jsonBody("Scenario", tObject()), resp: jsonBody("Saved scenario", tObject())}},
		{"GET", "/api/v1/playground/scenarios", s.handleListScenarios, apiOp{
			summary: "List saved Playground scenarios", tag: "Playground", role: RoleModeler,
			resp: jsonBody("Scenarios", tArray())}},
		{"GET", "/api/v1/playground/scenarios/{id}", s.handleGetScenario, apiOp{
			summary: "Read one Playground scenario with its spec and baseline", tag: "Playground", role: RoleModeler,
			resp: jsonBody("Scenario", tObject())}},
		{"PUT", "/api/v1/playground/scenarios/{id}/baseline", s.handleSaveScenarioBaseline, apiOp{
			summary: "Keep a run's report as the scenario's baseline", tag: "Playground", role: RoleModeler,
			req: jsonBody("A run report", tObject()), resp: jsonBody("Saved scenario", tObject())}},
		{"DELETE", "/api/v1/playground/scenarios/{id}", s.handleDeleteScenario, apiOp{
			summary: "Delete a saved Playground scenario", tag: "Playground", role: RoleModeler,
			resp: jsonBody("Deleted", tObject())}},

		{"POST", "/api/v1/dmnrefs", s.handleCreateDmnRef, apiOp{
			summary: "Create a DMN reference artifact in the application its projectId names, which is required (ADR-0544)", tag: "DMN References", role: RoleModeler, req: jsonBody("DMN reference", tObject()), resp: jsonBody("Created reference", tObject())}},
		{"GET", "/api/v1/dmnrefs", s.handleListDmnRefs, apiOp{
			summary: "List DMN reference artifacts", tag: "DMN References", role: RoleModeler, resp: jsonBody("References", tArray())}},
		{"PATCH", "/api/v1/dmnrefs/{id}", s.handleUpdateDmnRef, apiOp{
			summary: "Update a DMN reference: move it to another application (an empty projectId is refused) and/or rename it", tag: "DMN References", role: RoleModeler, req: jsonBody("Update", tObject()), resp: jsonBody("Updated reference", tObject())}},
		{"GET", "/api/v1/dmnrefs/{id}/impact", s.handleDmnRefImpact, apiOp{
			summary: "What deleting this DMN reference would break: the decisions its model provides, which of them no other reference provides, and the deployed definitions and drafts that could then not be deployed, each with its binding. A read that refuses nothing — the Console renders it in the delete confirm (ADR-0331)",
			tag:     "DMN References", role: RoleModeler, resp: jsonBody("Deletion impact", tObject())}},
		{"DELETE", "/api/v1/dmnrefs/{id}", s.handleDeleteDmnRef, apiOp{
			summary: "Delete a DMN reference", tag: "DMN References", role: RoleModeler, status: http.StatusNoContent}},
		{"POST", "/api/v1/dmnrefs/{id}/validate", s.handleValidateDmnRef, apiOp{
			summary: "Validate a DMN reference compiles", tag: "DMN References", role: RoleModeler, resp: jsonBody("Validation result", tObject())}},
		{"GET", "/api/v1/decisions", s.handleListDecisions, apiOp{
			summary: "List DMN decisions (with inputs and outputs) available from DMN references", tag: "DMN References", role: RoleModeler, resp: jsonBody("Decisions", tArray())}},
		{"GET", "/api/v1/dmnrefs/{id}/graph", s.handleDmnRefGraph, apiOp{
			summary: "A DMN reference's decision requirements graph for the read-only viewer", tag: "DMN References", role: RoleModeler, resp: jsonBody("Model graph", tObject())}},
		{"GET", "/api/v1/dmnrefs/{id}/logic", s.handleDmnRefLogic, apiOp{
			summary: "A DMN reference's logic, element by element: each decision's and business knowledge model's boxed expression (literal, decision table, context, list, relation, invocation, conditional, filter, iterator) as the engine's typed view, for the Modeler's read-only decision peek (ADR-0556)", tag: "DMN References", role: RoleModeler, resp: jsonBody("Model logic", tObject())}},
		{"POST", "/api/v1/dmn-layout", s.handleDmnLayout, apiOp{
			summary: "Regenerate a DMN model's decision requirements diagram — discards any existing DMNDI and returns the model with a freshly laid-out graph, backing the decision editor's Auto-layout action. A pure transform: nothing is compiled, stored, or deployed (ADR-0325)", tag: "Decisions", role: RoleModeler,
			req:  xmlBody("DMN XML"),
			resp: xmlBody("DMN XML with a regenerated decision requirements diagram")}},
		{"GET", "/api/v1/dmn-models/{ref}/xml", s.handleDmnModelXML, apiOp{
			summary: "The raw DMN model XML for a model handle, for the embedded DMN editor", tag: "DMN References", role: RoleModeler, resp: jsonBody("DMN XML", tObject())}},
		{"GET", "/api/v1/dmn-models", s.handleListDmnModels, apiOp{
			summary: "List the local DMN model store — one row per stored handle with what the model declares and whether any DMN reference points at it. A model nothing points at is reachable nowhere else, which is what this exists for (ADR-0330)",
			tag:     "DMN References", role: RoleModeler, resp: jsonBody("Stored DMN models", tArray())}},
		{"DELETE", "/api/v1/dmn-models/{ref}", s.handleDeleteDmnModel, apiOp{
			summary: "Remove a stored DMN model file. Refused with 409 while any DMN reference points at the handle, because deleting it would leave them unresolved; a decision deployment's modelRef does not block, since that record carries its own XML and never reads the file (ADR-0336)",
			tag:     "DMN References", role: RoleModeler, status: http.StatusNoContent}},
		{"POST", "/api/v1/dmn-models", s.handleUploadDmnModel, apiOp{
			summary: "Upload a DMN model file into the local model store and return its reference handle. ?handle= overwrites that model in place. Otherwise the handle is derived from ?name=: with ?from= present (the model handle this editing session opened, empty for a decision that has none) the derived handle must be free, or the upload is refused with 409 rather than silently forking a second copy (ADR-0222); without ?from= a taken handle is suffixed, which is the upsert an import or an agent wants", tag: "DMN References", role: RoleModeler, req: jsonBody("DMN XML", tObject()), resp: jsonBody("Stored model", tObject())}},

		{"POST", "/api/v1/dmn-drafts", s.handleSaveDmnDraft, apiOp{
			summary: "Save decision work in progress, without writing the model every reference resolves. Keyed by the decision's reference id, or by a minted id for a decision that is not in the model yet (ADR-0321)", tag: "Decision drafts", role: RoleModeler, req: jsonBody("Decision draft", tObject()), resp: jsonBody("Saved decision draft", tObject())}},
		{"GET", "/api/v1/dmn-drafts", s.handleListDmnDrafts, apiOp{
			summary: "List decision drafts", tag: "Decision drafts", role: RoleModeler, resp: jsonBody("Decision drafts", tArray())}},
		{"GET", "/api/v1/dmn-drafts/{id}/xml", s.handleDmnDraftXML, apiOp{
			summary: "Fetch a decision draft's DMN XML", tag: "Decision drafts", role: RoleModeler, resp: xmlBody("DMN XML")}},
		{"DELETE", "/api/v1/dmn-drafts/{id}", s.handleDeleteDmnDraft, apiOp{
			summary: "Discard a decision draft — what the editor does once the work has been written to the model, and what \"Discard draft\" does", tag: "Decision drafts", role: RoleModeler, status: http.StatusNoContent}},

		// ADR-0203: configured Workers are the design-time configuration resource;
		// /api/v1/workers remains the existing runtime/Operations view above.
		{"GET", "/api/v1/configured-workers", s.handleListConnectors, apiOp{
			summary: "List configured Workers", tag: "Workers", role: roleAny, resp: jsonBody("Configured Workers", tArray())}},
		{"POST", "/api/v1/configured-workers", s.handleCreateConnector, apiOp{
			summary: "Create a configured Worker", tag: "Workers", role: RoleModeler, req: jsonBody("Configured Worker", tObject()), resp: jsonBody("Created configured Worker", tObject())}},
		{"PATCH", "/api/v1/configured-workers/{id}", s.handleUpdateConnector, apiOp{
			summary: "Update a configured Worker (endpoint, provider, sender, credential reference, enabled)", tag: "Workers", role: RoleModeler, req: jsonBody("Configured Worker update", tObject()), resp: jsonBody("Updated configured Worker", tObject())}},
		{"DELETE", "/api/v1/configured-workers/{id}", s.handleDeleteConnector, apiOp{
			summary: "Delete a configured Worker; refused while deployed models still reference it unless ?force=true", tag: "Workers", role: RoleModeler, status: http.StatusNoContent}},
		{"GET", "/api/v1/configured-workers/export", s.handleExportWorkers, apiOp{
			summary: "The named configured Workers as a package carries them (worker.json, ADR-0599): Worker Type, endpoint, provider, sender, model, mailbox, scanner, permitted tools and the name of the vault entry holding the credential — never the secret, the id, the owner, the sharing, the identity policy or whether it is switched on. ?name= is repeatable or comma-separated; a name this server lacks is listed under missing, one the caller may not read under withheld", tag: "Workers", role: RoleModeler,
			resp: jsonBody("worker.json", schemaObj(map[string]any{"formatVersion": tInteger(), "workers": tArray(), "missing": tArray(), "withheld": tArray()}))}},
		{"POST", "/api/v1/configured-workers/import", s.handleImportWorkers, apiOp{
			summary: "Import the Workers a package carries (worker.json). A Worker this server lacks is created switched off, owned by the caller; one held as the last import left it is updated; one edited here is kept; one both sides moved is decided with ?overwrite= or ?keep= (refs worker:NAME, or *), and answers 409 with the plan until it is. A Worker is never turned into another Worker Type. ?dryRun=true answers the plan and writes nothing. missingCredentials names the Workers whose vault entry this server does not hold", tag: "Workers", role: RoleModeler,
			req: jsonBody("worker.json", tObject()), resp: jsonBody("What the import did, or would do", tObject())}},
		{"GET", "/api/v1/worker-types", s.handleConnectorKinds, apiOp{
			summary: "List available Worker Types and where this server runs them", tag: "Workers", role: roleAny,
			resp: jsonBody("Worker Type placements", schemaObj(map[string]any{"kinds": tArray()}))}},
		// Installed Worker Type artifacts (ADR-0535, migration step 3): verified by
		// digest at install and before every launch, run by the supervisor with an
		// allowlisted environment. Unsigned artifacts are refused unless the server was
		// started with --allow-unsigned-worker-types, for development only.
		{"GET", "/api/v1/worker-types/installed", s.handleListInstalledWorkerTypes, apiOp{
			summary: "List the Worker Type artifacts installed on this server, with their digest, origin and signature state (admin-only)", tag: "Workers", role: RoleAdmin,
			resp: jsonBody("Installed releases, this server's platform and whether unsigned artifacts are admitted", tObject())}},
		{"POST", "/api/v1/worker-types/installed", s.handleInstallWorkerType, apiOp{
			summary: "Install a Worker Type artifact: the manifest and the executable for this server's platform, verified against the manifest's sha256 before anything is kept, then started under the supervisor (admin-only; unsigned artifacts only with --allow-unsigned-worker-types)", tag: "Workers", role: RoleAdmin,
			req: &bodySpec{mediaType: "multipart/form-data", desc: "The manifest part first, then the artifact part", schema: schemaObj(map[string]any{
				"manifest": tString(), "artifact": tString(),
			}, "manifest", "artifact")},
			resp: jsonBody("The installed release", tObject())}},
		{"DELETE", "/api/v1/worker-types/installed/{id}/{version}", s.handleRemoveInstalledWorkerType, apiOp{
			summary: "Stop and remove an installed Worker Type release (admin-only)", tag: "Workers", role: RoleAdmin,
			resp: jsonBody("The removed release", tObject())}},
		// Configured Workers of an installed Worker Type (ADR-0535 §4): settings checked
		// against the manifest's JSON Schema, secrets only as vault entry names.
		{"GET", "/api/v1/worker-types/installed/{id}/workers", s.handleListInstalledWorkers, apiOp{
			summary: "List the configured Workers of an installed Worker Type; secrets appear only as the vault entries that hold them (admin-only)", tag: "Workers", role: RoleAdmin,
			resp: jsonBody("Configured Workers", tObject())}},
		{"PUT", "/api/v1/worker-types/installed/{id}/workers/{name}", s.handlePutInstalledWorker, apiOp{
			summary: "Create or replace a configured Worker of an installed Worker Type: config is checked against every installed release's schema, each secret property names a vault entry under secrets, and the type's instances restart with it (admin-only)", tag: "Workers", role: RoleAdmin,
			req: jsonBody("Settings and, per secret property, the vault entry holding it", schemaObj(map[string]any{
				"config": tObject(), "secrets": tObject(),
			})),
			resp: jsonBody("The configured Worker", tObject())}},
		{"DELETE", "/api/v1/worker-types/installed/{id}/workers/{name}", s.handleDeleteInstalledWorker, apiOp{
			summary: "Remove a configured Worker of an installed Worker Type; its instances restart without it (admin-only)", tag: "Workers", role: RoleAdmin,
			resp: jsonBody("The removed Worker", tObject())}},

		// The legacy /connectors routes remain compatibility aliases during the ADR-0203
		// migration. They bind to the same handlers and stores, so no second source
		// of truth is introduced.
		{"GET", "/api/v1/connectors", s.handleListConnectors, apiOp{
			summary: "List managed workers (deprecated: use GET /api/v1/configured-workers)", tag: "Workers", role: roleAny, deprecated: true, resp: jsonBody("Workers", tArray())}},
		{"POST", "/api/v1/connectors", s.handleCreateConnector, apiOp{
			summary: "Create a managed worker (deprecated: use POST /api/v1/configured-workers)", tag: "Workers", role: RoleModeler, deprecated: true, req: jsonBody("Worker", tObject()), resp: jsonBody("Created worker", tObject())}},
		{"PATCH", "/api/v1/connectors/{id}", s.handleUpdateConnector, apiOp{
			summary: "Update a managed worker (deprecated: use PATCH /api/v1/configured-workers/{id})", tag: "Workers", role: RoleModeler, deprecated: true, req: jsonBody("Worker update", tObject()), resp: jsonBody("Updated worker", tObject())}},
		{"DELETE", "/api/v1/connectors/{id}", s.handleDeleteConnector, apiOp{
			summary: "Delete a managed worker (deprecated: use DELETE /api/v1/configured-workers/{id})", tag: "Workers", role: RoleModeler, deprecated: true, status: http.StatusNoContent}},

		{"GET", "/api/v1/connector-kinds", s.handleConnectorKinds, apiOp{
			summary: "List Worker Types (deprecated: use GET /api/v1/worker-types)", tag: "Workers", role: roleAny, deprecated: true,
			resp: jsonBody("Worker Type placements", schemaObj(map[string]any{"kinds": tArray()}))}},

		{"POST", "/api/v1/connectors/test", s.handleTestConnector, apiOp{
			summary: "Check a worker without saving it — a mail worker connects and authenticates (or sends a test message to \"to\"), a SQL worker dials its connection string", tag: "Workers", role: RoleModeler,
			req: jsonBody("Worker check", tObject()), resp: jsonBody("Check result", tObject())}},

		{"GET", "/api/v1/mail/outbox", s.handleMailOutbox, apiOp{
			summary: "List the messages the preview mail provider delivered, newest first (?limit=)", tag: "Workers", role: RoleOperator, resp: jsonBody("Outbox", tObject())}},
		{"POST", "/api/v1/mail/outbox", s.handleDeliverMailOutbox, apiOp{
			summary: "Deliver a framed message into the preview outbox (used by a mail worker running the preview provider)", tag: "Workers", role: RoleOperator,
			req: jsonBody("Outbox message", tObject()), status: http.StatusNoContent}},
		{"DELETE", "/api/v1/mail/outbox", s.handleClearMailOutbox, apiOp{
			summary: "Empty the preview mail outbox", tag: "Workers", role: RoleOperator, status: http.StatusNoContent}},

		{"GET", "/api/v1/ad/mock-directory", s.handleADMockDirectory, apiOp{
			summary: "Show the mock Active Directories this server's workers hold — one forest per LDAP URL, with what a mockup run put in them", tag: "Workers", role: RoleAdmin,
			resp: jsonBody("Mock directories", schemaObj(map[string]any{"workers": tArray()}))}},
		{"POST", "/api/v1/ad/mock-directory", s.handleReportADMockDirectory, apiOp{
			summary: "Report a mock directory (used by an AD worker running in mockup mode)", tag: "Workers", role: RoleOperator,
			req: jsonBody("Mock directory", tObject()), status: http.StatusNoContent}},

		{"GET", "/api/v1/sql/mock-journal", s.handleSQLMockJournal, apiOp{
			summary: "Show what a database mockup run was asked — every statement, with the values the process bound. Admin-gated: a bound parameter is whatever the process bound, and nothing can tell a password from an id", tag: "Workers", role: RoleAdmin,
			resp: jsonBody("Mock journals", schemaObj(map[string]any{"workers": tArray()}))}},
		{"POST", "/api/v1/sql/mock-journal", s.handleReportSQLMockJournal, apiOp{
			summary: "Report a mockup journal (used by a SQL worker running in mockup mode)", tag: "Workers", role: RoleOperator,
			req: jsonBody("Mock journal", tObject()), status: http.StatusNoContent}},

		{"GET", "/api/v1/mocks", s.handleMockReports, apiOp{
			summary: "Show the mockups this server can see, one report each — kind, holder, target, summary and the kind's own data (today the SharePoint mockups: their sites and the operations each was asked). Admin-gated: what a process writes into a mockup is shaped like the real thing", tag: "Workers", role: RoleAdmin,
			resp: jsonBody("Mock reports", schemaObj(map[string]any{"reports": tArray()}))}},
		{"POST", "/api/v1/sharepoint/mock-sites/{worker}", s.handleSharePointMockOperation, apiOp{
			summary: "Perform one SharePoint operation against a mockup Worker's site (used by a SharePoint worker running in mockup mode); a refusal answers 422 with the site's reason", tag: "Workers", role: RoleOperator,
			req: jsonBody("SharePoint operation", tObject()), resp: jsonBody("What the site answered", schemaObj(map[string]any{"answer": tObject()}))}},
		{"DELETE", "/api/v1/sharepoint/mock-sites/{worker}", s.handleClearSharePointMockSite, apiOp{
			summary: "Empty a mockup Worker's site and its journal", tag: "Workers", role: RoleAdmin, status: http.StatusNoContent}},

		{"GET", "/api/v1/connectors/{id}/inbound-subscriptions", s.handleListInboundSubscriptions, apiOp{
			summary: "List a worker's inbound event watches — clio, Jira, Google, Discord and mail Workers carry them — each with `lastError` and `failingSince` (unix seconds) while it cannot read its source", tag: "Workers", role: RoleModeler, resp: jsonBody("Subscriptions", tArray())}},
		{"POST", "/api/v1/connectors/{id}/inbound-subscriptions", s.handleCreateInboundSubscription, apiOp{
			summary: "Create an inbound event watch on a worker; what it names follows the worker's kind (a clio subject, a JQL, a sheet or Drive folder, a Discord channel, a mail folder with its allowedSenders, requireDmarcPass and includeBody). A mail watch is refused on a Worker with no mailbox to read: SMTP without an IMAP endpoint, preview, or Graph without a sender", tag: "Workers", role: RoleModeler, req: jsonBody("Subscription", tObject()), resp: jsonBody("Created subscription", tObject())}},
		{"PATCH", "/api/v1/inbound-subscriptions/{id}", s.handleUpdateInboundSubscription, apiOp{
			summary: "Update an inbound event subscription", tag: "Workers", role: RoleModeler, req: jsonBody("Subscription update", tObject()), resp: jsonBody("Updated subscription", tObject())}},
		{"DELETE", "/api/v1/inbound-subscriptions/{id}", s.handleDeleteInboundSubscription, apiOp{
			summary: "Delete an inbound event subscription", tag: "Workers", role: RoleModeler, status: http.StatusNoContent}},
		{"GET", "/api/v1/events", s.handleListEvents, apiOp{
			summary: "The event feed (ADR-0429 §5, ADR-0435): every action outcome, grant and revocation, and every incident raised and resolved, as CloudEvents 1.0 structured JSON in log order. `after` is the cursor of the last event the caller holds (a decimal position, the `next` of the previous page); leave it out to read from the oldest held. `limit` is 1–1000, default 100. Delivery is at least once: deduplicate by `id`. The feed keeps its rows for `--event-feed-ttl` (30 days); a cursor older than the oldest held is answered 410 with `oldest`, the cursor to resume from. Every catalogue event's data names the catalogue that maintains its product as `homeCatalog`; an `events` token minted with a reach of catalogues is answered only the events whose `homeCatalog` it names, never an incident, which belongs to no catalogue, its cursor moving past the rest, and a page reads at most 10000 rows, so a narrowed page can be short or empty with `more` set. On a server whose service catalogue is switched off the feed is still served, without the catalogue's events. It requires the `feedreader` role, which a token minted with the `events` scope carries and nothing else", tag: "Events", role: RoleFeedReader,
			resp: jsonBody("A page of events: {events, next, more}", tObject())}},
		{"GET", "/api/v1/feed-subscriptions", s.handleListFeedSubscriptions, apiOp{
			summary: "List the event feed's push subscriptions (ADR-0433): each names the cloudevents Worker it is delivered to, the catalogues it is narrowed to, its cursor, whether it is enabled and why delivery switched it off, when its endpoint last accepted a batch, and — while the endpoint is failing — its hold: failures in a row, since when, the next attempt and the last error (admin-only)", tag: "Events", role: RoleAdmin,
			resp: jsonBody("Feed subscriptions", tArray())}},
		{"POST", "/api/v1/feed-subscriptions", s.handleCreateFeedSubscription, apiOp{
			summary: "Push the event feed to a cloudevents Worker's endpoint: the server POSTs the feed's events after the subscription's cursor as CloudEvents batches (application/cloudevents-batch+json), with the Worker's credential as a bearer token, and moves the cursor when the endpoint answers 2xx — at least once, deduplicated by id. A failing endpoint is held on a backoff ladder, never skipped (admin-only)", tag: "Events", role: RoleAdmin,
			req: jsonBody("The cloudevents Worker, the catalogues it is narrowed to as reach (none delivers the whole feed), the batch size (1–1000, default 100), whether it starts enabled, and from: oldest (the default) or now", schemaObj(map[string]any{
				"workerId": tString(), "reach": tArray(), "batchSize": tInteger(), "enabled": tBool(), "from": tString(),
			}, "workerId")),
			resp: jsonBody("Created subscription", tObject()), status: http.StatusCreated}},
		{"PATCH", "/api/v1/feed-subscriptions/{id}", s.handleUpdateFeedSubscription, apiOp{
			summary: "Change a feed subscription: its reach, its batch size, whether it is enabled (enabling clears why delivery switched it off), or with from (oldest or now) where its cursor stands. Moving the cursor or enabling lifts a hold (admin-only)", tag: "Events", role: RoleAdmin,
			req: jsonBody("Subscription update", schemaObj(map[string]any{
				"reach": tArray(), "batchSize": tInteger(), "enabled": tBool(), "from": tString(),
			})),
			resp: jsonBody("Updated subscription", tObject())}},
		{"DELETE", "/api/v1/feed-subscriptions/{id}", s.handleDeleteFeedSubscription, apiOp{
			summary: "End a feed subscription (admin-only)", tag: "Events", role: RoleAdmin, status: http.StatusNoContent}},
		{"GET", "/api/v1/event-catalog", s.handleEventCatalog, apiOp{
			summary: "The catalogue of the events atlas emits (ADR-0435): for each, its name, kind (domain or platform), meaning in English and German, the moment it is emitted, its channels (signal, message, feed, log), its payload with every field marked as personal data or not, the test that holds it free of secrets, the version it arrived in, its stability and who may receive it. Readable by modelers, because choosing an event to listen to is modelling", tag: "Events", role: RoleModeler,
			resp: jsonBody("Event catalogue", schemaObj(map[string]any{"entries": tArray()}))}},
		{"GET", "/api/v1/event-catalog/listeners", s.handleEventListeners, apiOp{
			summary: "Who listens to atlas's events in this installation (ADR-0435 §7): every deployed definition with a signal start, catch, boundary or event subprocess, or a message receiver, on an atlas.* name — with process, version, project, element and the personal-data fields it receives — and every feed subscription. A map of where personal data flows across every project, so administrator-only", tag: "Events", role: RoleAdmin,
			resp: jsonBody("Event listeners", schemaObj(map[string]any{"processes": tArray(), "feed": tArray(), "feedTypes": tArray(), "catalogueWithheld": map[string]any{"type": "boolean"}}))}},
		{"GET", "/api/v1/message-sources", s.handleListMessageSources, apiOp{
			summary: "List every message name with where it comes from (ADR-0429 §6, ADR-0446 §1), each row tagged by `sourceKind`: `inbound-watch` — a Worker's event, with the worker and, for a viewer of it, the watch; `product-action` — a product's action, with the product, the action's key, effect and triggers and the process the product binds it to, for the catalogues the caller maintains; `process` — where a deployed version of a process waits for it; `process-throw` — where one sends it, at a message throw or end event or a send task naming a message. A process row carries `version`, `newest`, `definitionKey`, `projectId`, `system`, `role` (start, catch, boundary, event-subprocess or throw) and, for a boundary or an event subprocess, `interrupting`; every deployed version is listed. The Modeler groups its message picker by these and tells a model whether its message has a source", tag: "Workers", role: RoleModeler, resp: jsonBody("Message sources", tArray())}},
		{"GET", "/api/v1/message-names", s.handleListMessageNames, apiOp{
			summary: "The messages of this installation (ADR-0446): the rows of /api/v1/message-sources, under the same filters, grouped by message name, each with its `findings` — `message.unreceived` (a process throw of the newest version, an enabled inbound watch or an active product action sends a name no newest, active definition waits for), `message.crosses-projects` (sent in one project, waited for in another or without one) and `message.reserved-name` (a model outside atlas's system processes sends an atlas.* name). Never 'nothing sends it': the publish route may send any name. Findings read the newest version of each process; every version is listed", tag: "Events", role: RoleModeler,
			resp: jsonBody("Message names", schemaObj(map[string]any{"messages": tArray()}))}},
		{"GET", "/api/v1/event-log", s.handleEventLog, apiOp{
			summary: "The event log (ADR-0472): every signal thrown and message sent, and where each arrived, newest first. A row's `kind` is `signal.thrown` or `message.sent` (a send, with `source` — process, publish, inbound or directed — and how many waiting elements it `reached` and instances it `started`, both 0 for a send that reached nobody), `signal.received`, `signal.started`, `message.received`, `message.started` (a delivery, with the `receiver` and the sending instance), or `message.kept`, `message.taken` and `message.expired` (the buffer, ADR-0370). Rows that share a `cause` were written while one command was processed: a send and what it reached. Never a payload. `before` reads older rows than a cursor (the `next` of a page), `after` newer ones (its `latest`); `limit` 1–500, default 100; `channel` (signal or message), `name` and `instance` narrow the page, and a page reads at most 10000 rows, so a narrow one can be short with `more`. Rows are read as their instances are (ADR-0275): an operator or an administrator reads every row, a project member the rows of definitions deployed from a project they may view, and a row naming no definition only the first; so the route is open to every signed-in caller and the rows decide. Rows are kept for `--event-log-ttl` (30 days); `prunedThrough` says how far", tag: "Events", role: roleAny,
			resp: jsonBody("Event log page", schemaObj(map[string]any{"rows": tArray(), "next": tString(), "latest": tString(), "more": map[string]any{"type": "boolean"}, "prunedThrough": tString()}))}},
		{"GET", "/api/v1/process-interactions", s.handleProcessInteractions, apiOp{
			summary: "The interaction graph around one process (ADR-0559): who exchanges which message names with `processId`, in two layers kept apart. `possible` is what the newest, active definitions make possible — a process waiting for a name it sends, a process, an enabled inbound watch or an active product action sending a name it waits for (watches and product actions only for a modeller, under the filters of /api/v1/message-sources). `observed` is what the event log shows in the `window` (a duration, default the event-log retention): how many times a message arrived, how many instances it started, and when last. `unreceived` counts its sends that reached nobody; `ports` are its message names with the elements behind them. Participants are processes (white boxes) and black boxes: inbound watches, product actions, `publish` (the API or atlas's own order publishes), `inbound` and `directed` as the log knows them, `removed` for a definition no longer deployed, and `outside-view`, without a name, for a sender or receiver whose rows the caller may not read: rows are read as on /api/v1/event-log. The scan reads at most 100000 rows; `observed.partial` and `observed.readFrom` say when and where it stopped. `retention` is how long this server keeps the event log", tag: "Events", role: roleAny,
			resp: jsonBody("Interaction graph", schemaObj(map[string]any{"processId": tString(), "participants": tArray(), "exchanges": tArray(), "unreceived": tArray(), "ports": tArray(), "observed": tObject(), "retention": tString()}))}},
		{"GET", "/api/v1/process-interactions/replay", s.handleProcessInteractionReplay, apiOp{
			summary: "The message-only replay around one process (ADR-0559 §8): the arrivals /api/v1/process-interactions counts, one `event` each, oldest first — `received` (a message arrived at a waiting element), `started` (it started an instance), `unreceived` (a send of the process reached nobody) and `outside` (what a send of the process reached outside the caller's view: `count` and `started`, not where) — each with `position`, `at`, `from`, `to` and `message` as participant ids of the graph, and the `correlationKey` the caller's row carries. Attributed and filtered exactly as the graph is. With no cursor the newest page of the `window`; `before` reads older events from a page's `next`, `after` newer ones from its `latest`; `limit` 1–2000 events, default 500. A page ends between two commands and reads at most 100000 rows; `more` says it was cut, and reading backwards a page with `more` false reached the window's start or the oldest row the event log keeps, which is where the history begins", tag: "Events", role: roleAny,
			resp: jsonBody("Replay page", schemaObj(map[string]any{"processId": tString(), "events": tArray(), "participants": tArray(), "next": tString(), "latest": tString(), "more": map[string]any{"type": "boolean"}, "rows": tInteger(), "from": tString(), "to": tString()}))}},
		{"POST", "/api/v1/collaboration-check", s.handleCollaborationCheck, apiOp{
			summary: "Read a BPMN model as a collaboration and compare it with what is deployed (ADR-0559, amendment of 2026-11-25); nothing is stored or deployed. `collaboration` is whether the model holds two or more participants. Each of `pools` has a `kind` read from its content, never from a flag: `modelled` (its process is in the model and holds flow elements; `processId` is its own), `reference` (it holds none and names a deployed process by `atlas:processId`; `resolved` is that process's newest deployed version, absent when none is deployed) or `external` (neither: an external party, or a pool nobody decided about yet). A white box also answers the message names it `sends` and `receives`, which a message flow's name is picked from, and a resolved reference its `points`: each `element` of the deployed version that sends (`direction` `out`) or waits for (`in`) a `message`, with its `role`, so a client that shows the deployed drawing can say where a message leaves or arrives. Each of `flows` is a message flow between the pools its ends lie in, with the `message` name its messageRef gives, else the one the element it docks on sends or waits for. `findings` are hints, each with a `rule`, a `message` in English, its parts for a client that words it in another language (`subject`, `other`, `messageName`) and the `pool` or `flow` it is on: `collaboration.participant-unresolved`, `collaboration.flow-not-sent`, `collaboration.flow-not-received`, `collaboration.flow-unnamed` (a flow that names no message is not checked), `collaboration.undrawn-exchange` (one white box sends a name another waits for and no flow shows it) and `collaboration.reaches-outside` (a deployed process outside the model also waits for a flow's name). A pool modelled in the model is read from the model itself, a reference from the deployed definition", tag: "Events", role: RoleModeler,
			req:  xmlBody("BPMN 2.0 XML"),
			resp: jsonBody("Pools, flows and findings", schemaObj(map[string]any{"collaboration": map[string]any{"type": "boolean"}, "pools": tArray(), "flows": tArray(), "findings": tArray()}))}},
		{"GET", "/api/v1/signals", s.handleListSignals, apiOp{
			summary: "The signals of this installation (ADR-0447): every signal name the deployed definitions throw or receive outside atlas.*, and an atlas.* name thrown by a model outside atlas's system processes, each with its `points` (process, name, version, `newest`, definition key, project, `system`, `inactive`, element and `role` — throw, start, catch, boundary or event-subprocess — and, for a boundary or an event subprocess, `interrupting`) and its `findings`: `signal.unreceived`, `signal.unthrown`, `signal.crosses-projects`, `signal.reserved-name`. Derived from the definitions on request, not stored, and blind to running instances: findings read the newest version of each process. A receiver of an atlas.* name is the administrator's view at /api/v1/event-catalog/listeners", tag: "Events", role: RoleModeler,
			resp: jsonBody("Signals", schemaObj(map[string]any{"signals": tArray()}))}},

		{"PUT", "/api/v1/connectors/{id}/members/{principalId}", s.handleSetConnectorMember, apiOp{
			summary: "Share a worker with a user or a group, or change their role (ADR-0205); owner only", tag: "Workers", role: RoleModeler, req: jsonBody("Member role", tObject()), resp: jsonBody("Updated worker", tObject())}},
		{"DELETE", "/api/v1/connectors/{id}/members/{principalId}", s.handleRemoveConnectorMember, apiOp{
			summary: "Withdraw a user's or a group's access to a worker (ADR-0205); owner only", tag: "Workers", role: RoleModeler, resp: jsonBody("Updated worker", tObject())}},
		{"PUT", "/api/v1/connectors/{id}/visibility", s.handleSetConnectorVisibility, apiOp{
			summary: "Seal a worker again, or open it to its member list (ADR-0205); owner only", tag: "Workers", role: RoleModeler, req: jsonBody("Visibility", tObject()), resp: jsonBody("Updated worker", tObject())}},
		{"PUT", "/api/v1/connectors/{id}/owner/{userId}", s.handleTransferConnector, apiOp{
			summary: "Hand a worker to another account (ADR-0205); owner only", tag: "Workers", role: RoleModeler, resp: jsonBody("Updated worker", tObject())}},
		{"POST", "/api/v1/connectors/{id}/provision-clio-key", s.handleProvisionClioKey, apiOp{
			summary: "Mint a scoped clio key (admin token supplied once) and seal it as this worker's credential", tag: "Workers", role: RoleAdmin, req: jsonBody("Provision request", tObject()), resp: jsonBody("Provisioned credential", tObject())}},

		{"GET", "/api/v1/repository/packages", s.handleListRepository, apiOp{
			summary: "Browse the repository catalog (filter by ?kind and ?q)", tag: "Repository", role: RoleModeler, resp: jsonBody("Catalog packages", tArray())}},
		{"GET", "/api/v1/repository/packages/{id}", s.handleGetRepositoryPackage, apiOp{
			summary: "Get one repository package with its element-template payload", tag: "Repository", role: RoleModeler, resp: jsonBody("Package", tObject())}},
		{"POST", "/api/v1/repository/packages/{id}/install", s.handleInstallRepositoryPackage, apiOp{
			summary: "Install a package's template (script tasks are admin-gated and imported for review)", tag: "Repository", role: RoleModeler, resp: jsonBody("Installed template", tObject())}},
		{"GET", "/api/v1/repository/installed", s.handleListInstalled, apiOp{
			summary: "List templates installed from the repository", tag: "Repository", role: RoleModeler, resp: jsonBody("Installed templates", tArray())}},
		{"DELETE", "/api/v1/repository/installed/{id}", s.handleUninstall, apiOp{
			summary: "Uninstall a repository template", tag: "Repository", role: RoleModeler, status: http.StatusNoContent}},

		{"GET", "/api/v1/secrets", s.handleListSecrets, apiOp{
			summary: "List secret names and metadata in the encrypted vault (never values)", tag: "Secrets", role: RoleAdmin, resp: jsonBody("Secrets", tArray())}},
		{"PUT", "/api/v1/secrets/{name}", s.handleSetSecret, apiOp{
			summary: "Store or overwrite a secret value in the encrypted vault", tag: "Secrets", role: RoleAdmin, req: jsonBody("Secret value", schemaObj(map[string]any{"value": tString()}, "value")), resp: jsonBody("Secret metadata", tObject())}},
		{"DELETE", "/api/v1/secrets/{name}", s.handleDeleteSecret, apiOp{
			summary: "Delete a secret from the encrypted vault", tag: "Secrets", role: RoleAdmin, status: http.StatusNoContent}},

		{"GET", "/api/v1/personal-data", s.handleListDataSubjects, apiOp{
			summary: "List the data subjects whose personal data is still readable (ids only, never content) (ADR-0314)", tag: "Secrets", role: RoleAdmin, resp: jsonBody("Data subjects", tArray())}},
		{"DELETE", "/api/v1/personal-data/{subject}", s.handleEraseDataSubject, apiOp{
			summary: "Erase one data subject: destroy their key, making every copy of their personal data permanently unreadable (ADR-0314), in processes, documents and knowledge statements alike; the knowledge index is then rebuilt without the erased statements", tag: "Secrets", role: RoleAdmin,
			resp: jsonBody("Erasure outcome", schemaObj(map[string]any{"subject": tString(), "erased": tBool()}))}},

		{"GET", "/api/v1/settings/theme", s.handleGetTheme, apiOp{
			summary: "Get the org-wide UI theme: brand accent colour and ready-made look (public; applied before login)", tag: "System", role: roleAny,
			resp: jsonBody("Theme", schemaObj(map[string]any{"accent": tString(), "look": tString()}))}},
		{"PUT", "/api/v1/settings/theme", s.handleSetTheme, apiOp{
			summary: "Set the org-wide UI brand accent colour, the ready-made look, or both; a field left out keeps its value (admin-only when auth is on) (ADR-0113, ADR-0581)", tag: "System", role: RoleAdmin,
			req:  jsonBody("Theme", schemaObj(map[string]any{"accent": tString(), "look": tString()})),
			resp: jsonBody("Theme", schemaObj(map[string]any{"accent": tString(), "look": tString()}))}},
		{"DELETE", "/api/v1/settings/theme", s.handleDeleteTheme, apiOp{
			summary: "Reset the org-wide UI theme to the built-in default (admin-only when auth is on) (ADR-0113)", tag: "System", role: RoleAdmin, status: http.StatusNoContent}},

		{"GET", "/api/v1/settings/logo", s.handleGetLogo, apiOp{
			summary: "Get the org-wide brand logo image; 404 when none is set (public; shown before login) (ADR-0148)", tag: "System", role: roleAny,
			resp: &bodySpec{mediaType: "image/png", desc: "Brand logo image (PNG or SVG)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"PUT", "/api/v1/settings/logo", s.handleSetLogo, apiOp{
			summary: "Upload the org-wide brand logo — raw PNG or SVG body, max 512 KiB (admin-only when auth is on) (ADR-0148)", tag: "System", role: RoleAdmin, status: http.StatusNoContent,
			req: &bodySpec{mediaType: "image/png", desc: "PNG or SVG logo bytes (Content-Type sets the format)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"DELETE", "/api/v1/settings/logo", s.handleDeleteLogo, apiOp{
			summary: "Remove the org-wide brand logo, restoring the built-in atlas mark (admin-only when auth is on) (ADR-0148)", tag: "System", role: RoleAdmin, status: http.StatusNoContent}},

		{"GET", "/api/v1/settings/ad-mock", s.handleGetADMock, apiOp{
			summary: "The org-wide Active Directory mockup switch: whether directory writes are simulated in the worker's memory instead of reaching a domain controller, and the seed file it starts from (ADR-0181)", tag: "Settings", role: roleAny,
			resp: jsonBody("ADMock", tObject())}},
		{"PUT", "/api/v1/settings/ad-mock", s.handleSetADMock, apiOp{
			summary: "Turn the Active Directory mockup on or off. Admin-gated; the supervised AD worker is restarted holding the new setting, so no server restart is needed", tag: "Settings", role: RoleAdmin,
			req:  jsonBody("ADMockRequest", tObject()),
			resp: jsonBody("ADMock", tObject())}},
		{"GET", "/api/v1/settings/sql-mock", s.handleGetSQLMock, apiOp{
			summary: "The org-wide database mockup switch: whether SQL Server, MariaDB and PostgreSQL tasks are answered from seeded answers in the worker's memory instead of reaching a database, and the seed it starts from", tag: "Settings", role: roleAny,
			resp: jsonBody("SQLMock", tObject())}},
		{"PUT", "/api/v1/settings/sql-mock", s.handleSetSQLMock, apiOp{
			summary: "Turn the database mockup on or off. Admin-gated; the supervised SQL workers are restarted holding the new setting, so no server restart is needed", tag: "Settings", role: RoleAdmin,
			req:  jsonBody("SQLMockRequest", tObject()),
			resp: jsonBody("SQLMock", tObject())}},
		{"GET", "/api/v1/settings/registration", s.handleGetRegistration, apiOp{
			summary: "Whether the login screen offers a self-service registration link, and its public URL (public; read before login) (ADR-0126)", tag: "System", role: roleAny,
			resp: jsonBody("Registration config", schemaObj(map[string]any{
				"enabled": tBool(), "processId": tString(), "url": tString(),
			}))}},
		{"PUT", "/api/v1/settings/registration", s.handleSetRegistration, apiOp{
			summary: "Configure the self-service registration process and mint its public link; empty processId disables it (admin-only when auth is on) (ADR-0126)", tag: "System", role: RoleAdmin,
			req: jsonBody("Registration process", schemaObj(map[string]any{"processId": tString()})),
			resp: jsonBody("Registration config", schemaObj(map[string]any{
				"enabled": tBool(), "processId": tString(), "url": tString(),
			}))}},
		{"DELETE", "/api/v1/settings/registration", s.handleDeleteRegistration, apiOp{
			summary: "Switch self-service registration off (admin-only when auth is on) (ADR-0126)", tag: "System", role: RoleAdmin, status: http.StatusNoContent}},

		{"GET", "/api/v1/settings/confirmation", s.handleGetConfirmation, apiOp{
			summary: "Read how many months a business-architecture confirmation stays fresh before the gap report reports it, and whether that is this installation's decision or the built-in default",
			tag:     "Settings", role: roleAny, resp: jsonBody("Confirmation horizon", tObject())}},
		{"PUT", "/api/v1/settings/confirmation", s.handleSetConfirmation, apiOp{
			summary: "Set the confirmation horizon in months. Zero restores the default; a negative value switches the freshness check off while a map is being built. A very long interval is accepted rather than capped — it silences the check, and the honest answer is that it is one visible number that travels with every report applying it",
			tag:     "Settings", role: RoleAdmin,
			req:  jsonBody("Horizon", schemaObj(map[string]any{"horizonMonths": tInteger()}, "horizonMonths")),
			resp: jsonBody("Confirmation horizon", tObject())}},
		{"GET", "/api/v1/settings/oidc-mapping", s.handleGetOIDCMapping, apiOp{
			summary: "Read the rule set that turns an identity provider's claim into atlas roles and group membership (ADR-0210)", tag: "Auth", role: RoleAdmin,
			resp: jsonBody("Claim mapping", tObject())}},
		{"PUT", "/api/v1/settings/oidc-mapping", s.handleSetOIDCMapping, apiOp{
			summary: "Store that rule set. While it is on, whoever administers the provider's groups administers this instance's roles; a rule naming a role atlas does not enforce or a group that does not exist is refused here rather than granting nothing on every login (ADR-0210)", tag: "Auth", role: RoleAdmin,
			req:  jsonBody("Claim mapping", tObject()),
			resp: jsonBody("Claim mapping", tObject())}},

		{"POST", "/api/v1/auth/login", s.handleLogin, apiOp{
			summary: "Log in with a username and password", tag: "Auth", role: roleAny,
			req: jsonBody("Credentials", schemaObj(map[string]any{
				"username": tString(), "password": tString(),
			}, "username", "password")),
			resp: jsonBody("Authenticated user", tObject())}},
		{"POST", "/api/v1/auth/logout", s.handleLogout, apiOp{
			summary: "Log out the current session", tag: "Auth", role: roleAny, resp: jsonBody("Logout result", tObject())}},
		{"POST", "/api/v1/auth/presence", s.handlePresenceBeacon, apiOp{
			summary: "Report that the caller's own session is still open, and with active=true that somebody is using it (ADR-0228)", tag: "Auth", role: roleAny,
			req:  jsonBody("Activity", schemaObj(map[string]any{"active": tBool()})),
			resp: jsonBody("Accepted", tObject())}},
		{"GET", "/api/v1/auth/providers", s.handleAuthProviders, apiOp{
			summary: "List the identity providers this server offers besides the password form — empty unless an operator configured one (ADR-0210)", tag: "Auth", role: roleAny,
			resp: jsonBody("Configured identity providers", tArray())}},
		{"GET", "/api/v1/auth/password-recovery", s.handlePasswordRecovery, apiOp{
			summary: "Whether the login screen offers \"forgot password\": the server can sign a password link (vault), build it (external URL) and mail it (the proc_passwort_link system process) (public; read before login)", tag: "Auth", role: roleAny,
			resp: jsonBody("Password recovery", schemaObj(map[string]any{"enabled": tBool()}))}},
		{"POST", "/api/v1/auth/password", s.handleChangeOwnPassword, apiOp{
			summary: "Change the signed-in person's own password. Asks for the current one, is throttled like a login, and ends every other session of the account", tag: "Auth", role: roleAny,
			req: jsonBody("Current and new password", schemaObj(map[string]any{
				"currentPassword": tString(), "newPassword": tString(),
			}, "currentPassword", "newPassword")),
			resp: jsonBody("User id", tObject())}},
		{"GET", "/api/v1/auth/me", s.handleMe, apiOp{
			summary: "Report auth status and the current user, with the groups the user is a member of", tag: "Auth", role: roleAny,
			resp: jsonBody("Auth status", schemaObj(map[string]any{
				"authEnabled": tBool(), "user": tObject(),
			}))}},

		{"GET", "/api/v1/users", s.handleListUsers, apiOp{
			summary: "List user accounts, each with whether somebody is signed in as it right now (ADR-0228) and the UTC day it last signed in, lastLoginDate (ADR-0477)", tag: "Users", role: RoleAdmin, resp: jsonBody("Users", tArray())}},
		{"GET", "/api/v1/users/presence", s.handleUserPresence, apiOp{
			summary: "Who is signed in right now: one entry per account holding a live session, online / idle / offline (ADR-0228)", tag: "Users", role: RoleAdmin,
			resp: jsonBody("Presence", tArray())}},
		{"GET", "/api/v1/users/assignable", s.handleListAssignableUsers, apiOp{
			summary: "List users a task can be assigned to", tag: "Users", role: roleAny, resp: jsonBody("Assignable users", tArray())}},
		{"GET", "/api/v1/principals", s.handleListPrincipals, apiOp{
			summary: "List principals (users; groups later) for member and assignee pickers — id-referenced, any authenticated caller (ADR-0073)", tag: "Users", role: roleAny, resp: jsonBody("Principals", tArray())}},
		{"POST", "/api/v1/users", s.handleCreateUser, apiOp{
			summary: "Create a user account. Without a password the account awaits activation: send its owner a password link (POST /api/v1/users/{id}/password-link). The password field is deprecated", tag: "Users", role: RoleAdmin, status: http.StatusCreated,
			req: jsonBody("New user", schemaObj(map[string]any{
				"username": tString(), "email": tString(), "displayName": tString(),
				"password": tString(), "roles": map[string]any{"type": "array", "items": tString()},
			}, "username")),
			resp: jsonBody("Created user", tObject())}},
		{"GET", "/api/v1/users/{id}", s.handleGetUser, apiOp{
			summary: "Fetch a user account", tag: "Users", role: RoleAdmin, resp: jsonBody("User", tObject())}},
		{"PATCH", "/api/v1/users/{id}", s.handlePatchUser, apiOp{
			summary: "Update a user account. managerId sets the account's line manager by principal id (\"\" clears it), and is refused while the directory mirror reports it", tag: "Users", role: RoleAdmin,
			req: jsonBody("User changes", schemaObj(map[string]any{
				"email": tString(), "displayName": tString(),
				"roles": map[string]any{"type": "array", "items": tString()}, "disabled": tBool(),
				"managerId": tString(),
			})),
			resp: jsonBody("Updated user", tObject())}},
		{"POST", "/api/v1/users/{id}/password", s.handleSetUserPassword, apiOp{
			summary: "Set a user's password, ending the account's sessions. Deprecated: a password is set by its owner — send them a link instead (POST /api/v1/users/{id}/password-link)", tag: "Users", role: RoleAdmin, deprecated: true,
			req:  jsonBody("New password", schemaObj(map[string]any{"password": tString()}, "password")),
			resp: jsonBody("User id", tObject())}},
		{"POST", "/api/v1/users/{id}/password-link", s.handleUserPasswordLink, apiOp{
			summary: "Have the account's owner set their password: send=true mails them a one-time link through the proc_passwort_link system process; send=false returns the link to hand over in person. revoke=true first makes the current password stop working — for a password somebody else knows — ending the account's sessions and grants; refused for the caller's own account and the last administrator who can sign in. The administrator never chooses a password", tag: "Users", role: RoleAdmin,
			req:  jsonBody("Send or hand over, and whether to revoke the current password", schemaObj(map[string]any{"send": tBool(), "revoke": tBool()})),
			resp: jsonBody("Sent, or the link and when it expires", tObject())}},
		{"DELETE", "/api/v1/users/{id}", s.handleDeleteUser, apiOp{
			summary: "Delete a user account", tag: "Users", role: RoleAdmin, status: http.StatusNoContent}},
		{"GET", "/api/v1/users/{id}/avatar", s.handleGetAvatar, apiOp{
			summary: "An account's picture; 404 when it has none. Readable by anybody signed in, which is the point of having one — a face beside a name in a task list, an approval or a recipient picker is read by colleagues, not by administrators", tag: "Users", role: RoleUser,
			resp: &bodySpec{mediaType: "image/png", desc: "The account's picture (PNG or JPEG)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"PUT", "/api/v1/users/{id}/avatar", s.handleSetAvatar, apiOp{
			summary: "Set an account's picture from the raw body (image/png or image/jpeg; deliberately not SVG). The account itself or an administrator — not an operator: changing how a colleague appears to everybody else is not running what is deployed", tag: "Users", role: RoleUser, status: http.StatusNoContent,
			req: &bodySpec{mediaType: "image/png", desc: "The picture (PNG or JPEG)", schema: map[string]any{"type": "string", "format": "binary"}}}},
		{"DELETE", "/api/v1/users/{id}/avatar", s.handleDeleteAvatar, apiOp{
			summary: "Remove an account's picture. Same gate as setting one: taking a face away changes how somebody appears as much as putting one there", tag: "Users", role: RoleUser, status: http.StatusNoContent}},

		{"GET", "/api/v1/groups", s.handleListGroups, apiOp{
			summary: "List user groups (admin)", tag: "Groups", role: RoleAdmin, resp: jsonBody("Groups", tArray())}},
		{"POST", "/api/v1/groups", s.handleCreateGroup, apiOp{
			summary: "Create a user group (admin)", tag: "Groups", role: RoleAdmin, status: http.StatusCreated,
			req:  jsonBody("New group", schemaObj(map[string]any{"name": tString()}, "name")),
			resp: jsonBody("Created group", tObject())}},
		{"PATCH", "/api/v1/groups/{id}", s.handleRenameGroup, apiOp{
			summary: "Rename a user group (admin)", tag: "Groups", role: RoleAdmin,
			req:  jsonBody("Group changes", schemaObj(map[string]any{"name": tString()}, "name")),
			resp: jsonBody("Updated group", tObject())}},
		{"DELETE", "/api/v1/groups/{id}", s.handleDeleteGroup, apiOp{
			summary: "Delete a user group (admin)", tag: "Groups", role: RoleAdmin, status: http.StatusNoContent}},
		{"PUT", "/api/v1/groups/{id}/members/{userId}", s.handleAddGroupMember, apiOp{
			summary: "Add a user to a group (admin)", tag: "Groups", role: RoleAdmin, resp: jsonBody("Updated group", tObject())}},
		{"DELETE", "/api/v1/groups/{id}/members/{userId}", s.handleRemoveGroupMember, apiOp{
			summary: "Remove a user from a group (admin)", tag: "Groups", role: RoleAdmin, resp: jsonBody("Updated group", tObject())}},

		{"GET", "/api/v1/directory-sync", s.handleDirectorySyncState, apiOp{
			summary: "Where the Entra mirror resumes from: the revision to pin a report to, the two Graph delta cursors, and whether this installation has ever applied a synchronisation. Refused outright when this server runs without authentication",
			tag:     "Directory", role: RoleOperator,
			resp: jsonBody("Sync state", schemaObj(map[string]any{
				"revision": tInteger(), "usersDeltaLink": tString(), "groupsDeltaLink": tString(),
				"everApplied": tBool(), "lastAppliedAt": tInteger(),
			}))}},
		{"POST", "/api/v1/directory-sync", s.handleDirectorySync, apiOp{
			summary: "Report one Entra delta read — the changed accounts and groups plus the cursors they ended at — and receive what it decided. Writes nothing unless `apply` is true and `fromRevision` is still current, so an omitted field reports rather than provisions. Refused outright when this server runs without authentication",
			tag:     "Directory", role: RoleOperator,
			req: jsonBody("A change set, and whether it may be written", schemaObj(map[string]any{
				"apply": tBool(), "fromRevision": tInteger(),
				"users": tArray(), "usersDeltaLink": tString(),
				"groups": tArray(), "groupsDeltaLink": tString(),
			})),
			resp: jsonBody("What the run decided, whether or not it wrote it", tObject())}},

		{"GET", "/api/v1/inventory-load", s.handleInventoryLoadState, apiOp{
			summary: "Whether a commissioning load has ever been applied for one target system (?system=), when it last wrote, when it last only reported, and how many rights it has recorded. The inventory itself cannot answer the first question: a system loaded and found empty looks exactly like one nobody ever loaded",
			tag:     "Catalogue", role: RoleOperator,
			resp: jsonBody("Load state for one system", schemaObj(map[string]any{
				"system": tString(), "everApplied": tBool(), "lastAppliedAt": tInteger(),
				"lastReportedAt": tInteger(), "runs": tInteger(), "granted": tInteger(),
			}))}},
		{"POST", "/api/v1/inventory-load", s.handleInventoryLoad, apiOp{
			summary: "Report the rights one reading of one target system found, and receive what it decided: which would be recorded as pre-existing (origin `legacy`), which are already held by a better authority and left alone, which subjects resolve to no account, and which references no product claims. Writes nothing unless `apply` is true, so an omitted field reports. It only ever adds — a right this batch does not mention is never revoked, because a batch is one system's partial answer and silence is not evidence",
			tag:     "Catalogue", role: RoleOperator,
			req: jsonBody("What one target system was found to grant, and whether it may be written", schemaObj(map[string]any{
				"apply": tBool(), "system": tString(), "observations": tArray(),
			})),
			resp: jsonBody("What the load decided, whether or not it wrote it", tObject())}},

		{"POST", "/api/v1/reconciliation", s.handleReconcile, apiOp{
			summary: "Compare one reading of one target system against the inventory and record what changed. Name what the reading covered completely — `refs` (these references, read whole), `subjects` (everything these people hold here, read whole), or both; at least one is required. This route reads absence as a finding, so a recorded right not seen inside that scope is reported as missing, and outside it nothing is concluded at all. A subject scope is what answers \"is this person out of everything\", which a group listing structurally cannot. It writes no entitlement and touches no target system: the two directions it finds are acted on one at a time, by a person",
			tag:     "Catalogue", role: RoleOperator,
			req: jsonBody("A complete reading of a declared scope", schemaObj(map[string]any{
				"system": tString(), "refs": tArray(), "subjects": tArray(), "observations": tArray(),
			}, "system")),
			resp: jsonBody("What the run found, and the transitions it recorded", tObject())}},
		{"GET", "/api/v1/reconciliation", s.handleListDiscrepancies, apiOp{
			summary: "Every disagreement that still stands, newest first, optionally one system's (?system=). A closed finding is history and stays in the journal; this answers what is wrong now",
			tag:     "Catalogue", role: RoleOperator,
			resp: jsonBody("Open findings", tArray())}},
		{"POST", "/api/v1/reconciliation/{id}/adopt", s.handleAdoptDiscrepancy, apiOp{
			summary: "Accept an unmanaged right into the inventory, recorded with origin `adopted` — atlas did not grant it and does not claim to. For a finding of kind `unmanaged` only",
			tag:     "Catalogue", role: RoleOperator,
			resp: jsonBody("The finding, now closed", tObject())}},
		{"POST", "/api/v1/reconciliation/{id}/deprovision", s.handleDeprovisionDiscrepancy, apiOp{
			summary: "Take away an unmanaged right by running the product's deprovisioning process — never a direct worker call. The process is the catalogue's as it stands now, which is a weaker guarantee than an order's return has, because a right nobody ordered has no frozen release. For a finding of kind `unmanaged` only",
			tag:     "Catalogue", role: RoleOperator,
			resp: jsonBody("The finding, now closed", tObject())}},
		{"POST", "/api/v1/reconciliation/{id}/revoke", s.handleRevokeDiscrepancy, apiOp{
			summary: "Stop asserting a right the target system does not have: remove the inventory record. It touches no target system — there is nothing there to touch, which is the finding — and the journal keeps what atlas used to claim. For a finding of kind `missing` only",
			tag:     "Catalogue", role: RoleOperator,
			resp: jsonBody("The finding, now closed", tObject())}},

		{"GET", "/api/v1/conflicts", s.handleConflicts, apiOp{
			summary: "Who holds a combination the catalogue forbids. A catalogue declares one with an edge of kind `excludes`, and unlike a product's maximum duration it takes effect for **everybody** the day it is published — an expiry is part of what was granted, a conflict is a statement about what may coexist now. Nothing here acts: a conflict is a fact about a pair, and no rule can say which half is wrong, so the remedy is an order's return or an access review and both record who decided",
			tag:     "Catalogue", role: RoleOperator,
			resp: jsonBody("Who holds a forbidden pair, oldest combination first", tObject())}},

		{"GET", "/api/v1/pending-work", s.handlePendingWork, apiOp{
			summary: "What is waiting for you across atlas: open approvals addressed to you, and recertification rows you still owe. `?principal=` asks about somebody else and is the **operator's** — a portal where any user can enumerate any other user's pending work has turned an inbox into an organisation chart with workloads attached. Nothing is listed that the person cannot act on right now: not a row in a closed campaign, not one somebody already decided. It counts as well as lists, because the first decision a reminder makes is whether to send at all. Atlas does not send: `examples/erinnerung.bpmn` does, with the mail task that already exists",
			tag:     "Order", role: RoleUser,
			resp: jsonBody("The items waiting, oldest first, and the counts", tObject())}},

		{"GET", "/api/v1/entitlements/expiring", s.handleExpiring, apiOp{
			summary: "What is due to end within `?within=` days (default 30), and everything already past its end. A right past its end is still **held** — the target system still has it and nothing has run — so this reports a debt rather than a state of the world, and the record stays true. It acts on nothing: the deprovisioning is the product's own process, run by a modelled one. `unendable` counts the overdue rights whose product binds no such process, because no amount of running it will reduce them",
			tag:     "Catalogue", role: RoleOperator,
			resp: jsonBody("What ends soon, what should have ended, and the counts", tObject())}},

		{"GET", "/api/v1/entitlements/history", s.handleEntitlementHistory, apiOp{
			summary: "What this principal **used to** hold: every hold that has ended, most recently ended first. `?principal=` asks about somebody else and needs the **admin** role, exactly as the inventory does. `?at=` (RFC 3339 or unix nanoseconds) answers the access review's real question instead — what the record said they held at that moment, drawn from the ended holds *and* from what is still held. Every row says whether it is evidence of access or only of a claim: a hold closed as `corrected` is one reconciliation found the target system did not have, and reporting it as a period of access would assert what ADR-0334 declined to decide. The row survives the order that produced it, which retention deletes long before the access ends, and `overdueDays` is the only surviving trace that a right outstayed the end it was granted with",
			tag:     "Catalogue", role: RoleUser,
			resp: jsonBody("The ended holds, or what the record said at a moment", tObject())}},

		{"POST", "/api/v1/recertification", s.handleOpenRecertification, apiOp{
			summary: "Open a recertification campaign: turn what the inventory records into questions somebody has to answer. Narrow it with `items` and `principals`, or leave both out for the whole inventory — this route concludes nothing from absence, so a campaign over everything is a big campaign rather than a wrong one. `reviewers` maps each holder to the person who answers for them; atlas does not derive it, because a line-manager lookup is a directory question and belongs to a modelled process. A holder nobody names gives an unassigned row, which lands with the campaign's owner rather than stopping the campaign — or, when `reviewerGroup` names a group (by name or id), with that group: any member may decide it. An unknown group is refused",
			tag:     "Catalogue", role: RoleOperator,
			req: jsonBody("What to certify and who answers for it", schemaObj(map[string]any{
				"name": tString(), "items": tArray(), "principals": tArray(),
				"reviewers": tObject(), "reviewerGroup": tString(), "dueAt": tInteger(),
			}, "name")),
			resp: jsonBody("The campaign and the questions it asks", tObject())}},
		{"GET", "/api/v1/recertification", s.handleListRecertifications, apiOp{
			summary: "Every campaign, newest first, headers only",
			tag:     "Catalogue", role: RoleUser,
			resp: jsonBody("Campaigns", tArray())}},
		{"GET", "/api/v1/recertification/{id}", s.handleReadRecertification, apiOp{
			summary: "One campaign with its rows and its counts. `?mine=true` narrows it to the rows the caller may answer, which is what a reviewer wants: a manager opening a five-thousand-row campaign to find their four is being asked to work for the software. `undecided` is a first-class count and never a subtraction — a row nobody answered is not certified",
			tag:     "Catalogue", role: RoleUser,
			resp: jsonBody("The campaign, its rows and its counts", tObject())}},
		{"POST", "/api/v1/recertification/{id}/close", s.handleCloseRecertification, apiOp{
			summary: "Declare a campaign over. It changes no row: a campaign closes with undecided rows still in it, and that number is the finding. Closing that certified the remainder would manufacture a signature nobody gave; closing that revoked it would take access away because somebody was on holiday",
			tag:     "Catalogue", role: RoleOperator,
			resp: jsonBody("The campaign, now closed", tObject())}},
		{"POST", "/api/v1/recertification/{id}/rows/{row}/keep", s.handleKeepRecertifyRow, apiOp{
			summary: "Attest that this right is still needed. Writes no entitlement — nothing changed, the judgement is what is new. One row per call: there is deliberately no way to answer several at once, because a campaign answered in bulk is a signature without a reading behind it. Authorised by the row rather than by the role: the reviewer it names may answer it, as may an operator or an administrator",
			tag:     "Catalogue", role: RoleUser,
			req:  jsonBody("An optional note", schemaObj(map[string]any{"note": tString()})),
			resp: jsonBody("The row, now decided", tObject())}},
		{"POST", "/api/v1/recertification/{id}/rows/{row}/revoke", s.handleRevokeRecertifyRow, apiOp{
			summary: "Attest that this right is no longer needed, and run the product's deprovisioning process — never a direct worker call. A right an order granted goes back through that order, as a return does: the line becomes returning and the process the order froze starts with the order, the position and the reason (outcome return-started); a return the order refuses (the line already going back, or still needed) is a 409 and decides nothing. A right already gone by the time the decision arrives is recorded and starts nothing: a campaign is a snapshot and the estate moves under it. A decided row cannot be decided again, because an attestation says what somebody judged at one moment",
			tag:     "Catalogue", role: RoleUser,
			req:  jsonBody("An optional note", schemaObj(map[string]any{"note": tString()})),
			resp: jsonBody("The row, now decided", tObject())}},

		{"GET", "/api/v1/audit", s.handleListAudit, apiOp{
			summary: "The access-control history across every application, and the changes to the constants an application or this installation holds (action constants, each name with what it was and became; no applicationId for the installation's), newest first — the global admin audit view (ADR-0184, ADR-0456). Admin-only. Optional filters: applicationId, action (share|unshare|visibility|transfer|constants); limit caps the window (default 200, max 1000). Answers {items, total, totalExact, truncated}: total is how many events matched the filters, which this read counts in full, so a capped page still says how many there are", tag: "Audit", role: RoleAdmin, resp: jsonBody("Grant audit events", tPage())}},
	})
}

// pathParamRe matches an http.ServeMux path wildcard, e.g. {key} in
// /api/v1/processes/{key}/xml.
var pathParamRe = regexp.MustCompile(`\{([^}]+)\}`)

// openapiDoc renders the route table as an OpenAPI 3.1 document. It is pure
// (reads only the static table), so a nil-engine Server can produce it for the
// drift test. Map values marshal with sorted keys, so the JSON is deterministic.
func (s *Server) openapiDoc() map[string]any {
	paths := map[string]any{}
	tagset := map[string]struct{}{}
	for _, r := range s.apiRoutes() {
		item, ok := paths[r.pattern].(map[string]any)
		if !ok {
			item = map[string]any{}
			paths[r.pattern] = item
		}
		item[strings.ToLower(r.method)] = operationDoc(r)
		tagset[r.op.tag] = struct{}{}
	}
	names := make([]string, 0, len(tagset))
	for t := range tagset {
		names = append(names, t)
	}
	sort.Strings(names)
	tags := make([]any, 0, len(names))
	for _, t := range names {
		tags = append(tags, map[string]any{"name": t})
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":   "Atlas HTTP API",
			"version": Version,
			"description": "The atlas single-binary HTTP API: deploy BPMN models, run " +
				"instances, and inspect live runtime state. This surface is " +
				"unauthenticated by design — put auth in front before exposing it " +
				"publicly (see ADR-0016).",
		},
		"servers": []any{map[string]any{"url": "/"}},
		"tags":    tags,
		"paths":   paths,
		"components": map[string]any{"schemas": map[string]any{
			"Error": schemaObj(map[string]any{"error": tString()}, "error"),
		}},
	}
}

// operationDoc builds the OpenAPI operation object for one route: its summary,
// tag, path parameters (derived from the pattern's wildcards), optional request
// body, the primary success response, and a shared default error response.
func operationDoc(r apiRoute) map[string]any {
	op := map[string]any{
		"summary":     r.op.summary,
		"operationId": operationID(r),
		"tags":        []any{r.op.tag},
	}
	if r.op.deprecated {
		op["deprecated"] = true
	}
	// Who may call it, in the document that describes it. A client author reading
	// the explorer would otherwise learn the answer from a 403 in production, and
	// the answer already lives one field away in the same table
	// (ADR-0209).
	if r.op.role != roleAny {
		op["description"] = "Requires the `" + r.op.role + "` role when authentication is on."
	}
	if params := pathParams(r.pattern); len(params) > 0 {
		op["parameters"] = params
	}
	if r.op.req != nil {
		op["requestBody"] = map[string]any{
			"required":    true,
			"description": r.op.req.desc,
			"content":     mediaContent(r.op.req),
		}
	}
	status := r.op.status
	if status == 0 {
		status = http.StatusOK
	}
	success := map[string]any{"description": http.StatusText(status)}
	if status != http.StatusNoContent && r.op.resp != nil {
		success["content"] = mediaContent(r.op.resp)
	}
	op["responses"] = map[string]any{
		strconv.Itoa(status): success,
		"default": map[string]any{
			"description": "Error",
			"content": map[string]any{"application/json": map[string]any{
				"schema": map[string]any{"$ref": "#/components/schemas/Error"},
			}},
		},
	}
	return op
}

// pathParams turns each {wildcard} in a pattern into a required string path
// parameter, so the explorer prompts for it in "Try it out".
func pathParams(pattern string) []any {
	var out []any
	for _, m := range pathParamRe.FindAllStringSubmatch(pattern, -1) {
		out = append(out, map[string]any{
			"name":     m[1],
			"in":       "path",
			"required": true,
			"schema":   tString(),
		})
	}
	return out
}

// mediaContent wraps a body's schema under its media type, defaulting a nil
// schema to a permissive object so a route without a hand-written schema still
// produces a valid document.
func mediaContent(b *bodySpec) map[string]any {
	schema := b.schema
	if schema == nil {
		schema = tObject()
	}
	return map[string]any{b.mediaType: map[string]any{"schema": schema}}
}

// operationID is a stable, unique id derived from method and pattern, e.g.
// "get_processes_key_xml", used by client generators and deep links.
func operationID(r apiRoute) string {
	id := strings.ToLower(r.method)
	for _, seg := range strings.Split(strings.TrimPrefix(r.pattern, "/api/v1/"), "/") {
		seg = strings.Trim(seg, "{}")
		if seg != "" {
			id += "_" + seg
		}
	}
	return id
}

// docsHTML is the /api/docs page: it loads the vendored Scalar standalone build
// (served by the file server at /vendor/scalar/) and points it at this server's
// own OpenAPI document, so the explorer and its "Try it out" run same-origin
// against the live engine.
const docsHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<title>Atlas API</title>
</head>
<body>
<div id="app"></div>
<script src="/vendor/scalar/standalone.js"></script>
<script>
  Scalar.createApiReference('#app', { url: '/api/v1/openapi.json' })
</script>
</body>
</html>
`

// handleOpenAPI serves the generated OpenAPI 3.1 document. Registered only when
// docs are enabled (--docs), so the API surface is not described to anonymous
// callers unless an operator opts in (ADR-0043).
func (s *Server) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	httpapi.JSON(w, http.StatusOK, s.openapiDoc())
}

// handleDocs serves the Scalar API explorer shell. Registered only when docs
// are enabled (--docs).
func (s *Server) handleDocs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(docsHTML))
}
