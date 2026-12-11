package mcp_test

import (
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"testing"
)

// The MCP server is a pure adapter over the Atlas HTTP API (ADR-0016): every
// advertised tool proxies to exactly one /api/v1 operation, and MCP is strictly
// a subset of HTTP. Unlike the HTTP↔OpenAPI surface — which cannot drift because
// TestOpenAPICoversEveryRoute reads one route table — nothing structurally stops
// the MCP surface from silently falling behind the API as new endpoints land.
//
// This test is that missing guard. It classifies every HTTP operation as either
// covered by a named tool or deliberately omitted, and fails when a new route is
// neither — so adding an endpoint forces a conscious decision (expose it, or
// record why not) instead of an unnoticed capability gap. The maps below are the
// single source of that decision; keep them honest and this test keeps the two
// surfaces from drifting apart the way issue #198's follow-up warned they could.

// mcpToolRoutes maps each advertised MCP tool to the "METHOD /pattern" HTTP
// operation it proxies to. Every entry must be a real API route and every
// advertised tool must appear here (both asserted below).
var mcpToolRoutes = map[string]string{
	"atlas_info":  "GET /api/v1/info",
	"atlas_stats": "GET /api/v1/stats",
	// The storage guard (ADR-0481): a read, and the one that explains a
	// 507 or 503 an agent has just been given.
	"atlas_storage":        "GET /api/v1/storage",
	"atlas_deploy":         "POST /api/v1/deployments",
	"atlas_list_processes": "GET /api/v1/processes",
	"atlas_product_usage":  "GET /api/v1/catalog-products/{id}/usage",

	// Whether and where the server is slow, and the profile that says why
	// (ADR-0502): reads an administrator's agent diagnoses with.
	"atlas_runtime_health":  "GET /api/v1/debug/runtime",
	"atlas_runtime_profile": "GET /api/v1/debug/pprof/{profile}/summary",

	// The portal catalogue an agent maintains as a product manager
	// (ADR-0376). A product is withdrawn through the ordinary save, because an
	// order placed years ago still resolves through it; the one delete is the
	// administrator's purge for a development installation, refused by a server
	// started with --catalogue-purge=false (ADR-0469).
	"atlas_list_catalogs":             "GET /api/v1/catalogs",
	"atlas_get_catalog":               "GET /api/v1/catalogs/{id}",
	"atlas_create_catalog":            "POST /api/v1/catalogs",
	"atlas_update_catalog":            "PATCH /api/v1/catalogs/{id}",
	"atlas_list_catalog_products":     "GET /api/v1/catalog-products",
	"atlas_catalog_approver_report":   "GET /api/v1/catalog-products/approver-report",
	"atlas_catalog_fulfilment_report": "GET /api/v1/catalog-products/fulfilment-report",
	"atlas_catalog_translation_gaps":  "GET /api/v1/catalog-products/translation-gaps",
	"atlas_catalog_delivery_report":   "GET /api/v1/catalog-products/delivery-report",
	"atlas_catalog_building_blocks":   "GET /api/v1/catalog-building-blocks",
	"atlas_save_catalog_product":      "POST /api/v1/catalog-products",
	"atlas_publish_catalog":           "POST /api/v1/catalogs/{id}/releases",
	"atlas_rebind_catalog_product":    "POST /api/v1/catalog-products/{id}/rebind",
	"atlas_catalog_releases":          "GET /api/v1/catalogs/{id}/releases",
	"atlas_catalog_unpublished":       "GET /api/v1/catalogs/{id}/unpublished",
	"atlas_import_catalog":            "POST /api/v1/catalogs/import",
	// atlas hub (ADR-0499): the operator-pinned signed registry, read and installed
	// as the Console does. The import is a dry run unless asked, refuses changes
	// nobody decided, and leaves a package's catalogues to a person.
	"atlas_hub_list_releases":           "GET /api/v1/blueprints",
	"atlas_hub_preview_release":         "GET /api/v1/blueprints/{id}/releases/{version}/preview",
	"atlas_hub_import_release":          "POST /api/v1/blueprints/{id}/releases/{version}/import",
	"atlas_hub_release_architecture":    "GET /api/v1/blueprints/{id}/releases/{version}/architecture",
	"atlas_hub_installations":           "GET /api/v1/blueprints/installations",
	"atlas_export_catalog":              "GET /api/v1/catalogs/{id}/document",
	"atlas_export_catalog_products":     "GET /api/v1/catalog-products/document",
	"atlas_import_catalog_archimate":    "POST /api/v1/catalogs/{id}/import",
	"atlas_catalog_deletion":            "GET /api/v1/catalogs/{id}/deletion",
	"atlas_release_pruning":             "GET /api/v1/catalogs/{id}/releases/pruning",
	"atlas_prune_releases":              "POST /api/v1/catalogs/{id}/releases/pruning",
	"atlas_delete_catalog":              "DELETE /api/v1/catalogs/{id}",
	"atlas_catalog_product_deletion":    "GET /api/v1/catalog-products/{id}/deletion",
	"atlas_delete_catalog_product":      "DELETE /api/v1/catalog-products/{id}",
	"atlas_catalog_products_withdrawal": "GET /api/v1/catalog-products/withdrawal",
	"atlas_withdraw_catalog_products":   "POST /api/v1/catalog-products/withdrawal",
	"atlas_catalog_products_deletion":   "GET /api/v1/catalog-products/deletion",
	"atlas_delete_catalog_products":     "POST /api/v1/catalog-products/deletion",
	// A product's content from an external source
	// (ADR-0491), maintained like the
	// rest of the product.
	"atlas_catalog_product_content":         "GET /api/v1/catalog-products/{id}/content",
	"atlas_search_content_source":           "GET /api/v1/catalog-products/{id}/content/search",
	"atlas_preview_content_page":            "GET /api/v1/catalog-products/{id}/content/preview",
	"atlas_link_catalog_product_content":    "POST /api/v1/catalog-products/{id}/content",
	"atlas_refresh_catalog_product_content": "POST /api/v1/catalog-products/{id}/content/refresh",
	"atlas_unlink_catalog_product_content":  "POST /api/v1/catalog-products/{id}/content/unlink",
	"atlas_refresh_catalog_content":         "POST /api/v1/catalogs/{id}/content/refresh",
	"atlas_catalog_refresh_status":          "GET /api/v1/catalogs/{id}/content/refresh",
	// What a held position offers and whether it takes it now (ADR-0429). Reading it
	// changes nothing; asking for an action is omitted below.
	"atlas_order_line_actions": "GET /api/v1/orders/{id}/lines/{item}/actions",
	// Asking for one, as the caller: customer, operator or system. The server refuses an
	// action that does not declare the trigger and a trigger the caller may not ask as,
	// and — on a server started with --mcp-shop=false — a customer's action over MCP
	// (ADR-0550, which reverses the decision of 2026-10-01).
	"atlas_ask_order_line_action": "POST /api/v1/orders/{id}/lines/{item}/actions/{action}",
	// The shop's customer side (ADR-0550): what a person does in
	// the portal, as that person, refused over MCP by a server started with
	// --mcp-shop=false.
	"atlas_shop_catalogs":       "GET /api/v1/shop/catalogs",
	"atlas_shop_catalog":        "GET /api/v1/shop/catalog",
	"atlas_shop_form_query":     "POST /api/v1/shop/releases/{release}/items/{item}/form-data/{field}/query",
	"atlas_place_order":         "POST /api/v1/orders",
	"atlas_list_orders":         "GET /api/v1/orders",
	"atlas_get_order":           "GET /api/v1/orders/{id}",
	"atlas_order_ready_lines":   "GET /api/v1/orders/{id}/next",
	"atlas_order_round":         "GET /api/v1/orders/{id}/round",
	"atlas_shop_tasks":          "GET /api/v1/shop/tasks",
	"atlas_order_line_progress": "GET /api/v1/shop/orders/{id}/lines/{position}/progress",
	"atlas_cancel_order":        "POST /api/v1/orders/{id}/cancel",
	"atlas_cancel_order_line":   "POST /api/v1/orders/{id}/lines/{item}/cancel",
	"atlas_amend_order_line":    "POST /api/v1/orders/{id}/lines/{item}/details",
	"atlas_return_order_line":   "POST /api/v1/orders/{id}/lines/{item}/return",
	"atlas_change_order_line":   "POST /api/v1/orders/{id}/lines/{item}/change",
	"atlas_list_approvals":      "GET /api/v1/approvals",
	"atlas_decide_approvals":    "POST /api/v1/approvals/decide",
	// How what was asked ended (ADR-0429 §3). Reading changes nothing; reporting it
	// is omitted below.
	"atlas_order_line_outcomes":        "GET /api/v1/orders/{id}/lines/{item}/outcomes",
	"atlas_get_process_xml":            "GET /api/v1/processes/{key}/xml",
	"atlas_save_process_diagram":       "PUT /api/v1/processes/{key}/diagram",
	"atlas_delete_process":             "DELETE /api/v1/processes/{key}",
	"atlas_delete_decision_deployment": "DELETE /api/v1/decision-deployments/{key}",
	"atlas_process_runtime":            "GET /api/v1/processes/{key}/runtime",
	"atlas_process_statistics":         "GET /api/v1/processes/{key}/statistics",
	"atlas_process_versions":           "GET /api/v1/processes/{key}/versions",
	"atlas_compare_versions":           "GET /api/v1/processes/{key}/comparison",
	"atlas_call_activities":            "GET /api/v1/call-activities",

	// Published process interfaces (ADR-0373): the reads an agent models an
	// interaction with another domain from, and the candidates a publisher reads.
	"atlas_list_published_interfaces": "GET /api/v1/published-interfaces",
	"atlas_get_published_interface":   "GET /api/v1/published-interfaces/{id}",
	"atlas_interface_candidates":      "GET /api/v1/processes/{key}/interface-candidates",

	// The business architecture (ADR-0305):
	// the map an agent needs in order to say what a process it deploys is *for*.
	"atlas_business_architecture_subset": "GET /api/v1/business-architecture/subset",
	"atlas_business_architecture_gaps":   "GET /api/v1/business-architecture/gaps",
	"atlas_list_capabilities":            "GET /api/v1/capabilities",
	"atlas_get_capability":               "GET /api/v1/capabilities/{key}",
	"atlas_capability_coverage":          "GET /api/v1/capabilities/{key}/coverage",
	"atlas_measure_capability":           "GET /api/v1/capabilities/{key}/measurement",
	"atlas_create_capability":            "POST /api/v1/capabilities",
	"atlas_save_capability":              "PUT /api/v1/capabilities/{key}",
	"atlas_delete_capability":            "DELETE /api/v1/capabilities/{key}",
	"atlas_list_value_streams":           "GET /api/v1/value-streams",
	"atlas_get_value_stream":             "GET /api/v1/value-streams/{key}",
	"atlas_create_value_stream":          "POST /api/v1/value-streams",
	"atlas_save_value_stream":            "PUT /api/v1/value-streams/{key}",
	"atlas_delete_value_stream":          "DELETE /api/v1/value-streams/{key}",
	"atlas_confirm_capability":           "POST /api/v1/capabilities/{key}/confirmation",
	"atlas_confirm_value_stream":         "POST /api/v1/value-streams/{key}/confirmation",
	"atlas_create_instance":              "POST /api/v1/processes/{key}/instances",
	"atlas_list_instances":               "GET /api/v1/instances",
	"atlas_cancel_instance":              "DELETE /api/v1/instances/{key}",
	"atlas_cancel_instances":             "POST /api/v1/processes/{key}/cancel-instances",
	"atlas_create_project":               "POST /api/v1/projects",
	"atlas_list_projects":                "GET /api/v1/projects",
	"atlas_delete_project":               "DELETE /api/v1/projects/{id}",
	"atlas_create_application":           "POST /api/v1/applications",
	"atlas_list_applications":            "GET /api/v1/applications",
	"atlas_delete_application":           "DELETE /api/v1/applications/{id}",
	"atlas_copy_application":             "POST /api/v1/applications/{id}/copy",
	"atlas_save_draft":                   "POST /api/v1/drafts",
	"atlas_save_form":                    "POST /api/v1/forms",
	"atlas_upload_decision_model":        "POST /api/v1/dmn-models",
	"atlas_deploy_decision":              "POST /api/v1/decision-deployments",
	"atlas_try_decision":                 "POST /api/v1/decisions/evaluate",
	"atlas_register_decision":            "POST /api/v1/dmnrefs",
	"atlas_deploy_project":               "POST /api/v1/projects/{id}/deploy",
	"atlas_deploy_application":           "POST /api/v1/applications/{id}/deploy",
	"atlas_publish_application":          "POST /api/v1/applications/{id}/publish",
	"atlas_application_releases":         "GET /api/v1/applications/{id}/releases",
	"atlas_release_architecture":         "GET /api/v1/applications/{id}/releases/{version}/architecture",
	"atlas_application_deployments":      "GET /api/v1/applications/{id}/deployments",
	"atlas_application_deletion_preview": "GET /api/v1/applications/{id}/deletion-preview",
	// The clean-up of what belongs to no application
	// (ADR-0544).
	"atlas_list_unassigned":                    "GET /api/v1/unassigned",
	"atlas_adopt_artifacts":                    "POST /api/v1/applications/{id}/adopt",
	"atlas_application_constants":              "GET /api/v1/applications/{id}/constants",
	"atlas_server_constants":                   "GET /api/v1/server/constants",
	"atlas_list_tasks":                         "GET /api/v1/tasks",
	"atlas_get_task":                           "GET /api/v1/tasks/{key}",
	"atlas_list_completed_tasks":               "GET /api/v1/tasks/completed",
	"atlas_get_completed_task":                 "GET /api/v1/tasks/completed/{key}",
	"atlas_complete_task":                      "POST /api/v1/tasks/{key}/complete",
	"atlas_claim_task":                         "POST /api/v1/tasks/{key}/claim",
	"atlas_unclaim_task":                       "POST /api/v1/tasks/{key}/unclaim",
	"atlas_publish_message":                    "POST /api/v1/messages",
	"atlas_environment_values":                 "GET /api/v1/environment/values",
	"atlas_set_environment_value":              "PUT /api/v1/environment/values/{name}",
	"atlas_remove_environment_value":           "DELETE /api/v1/environment/values/{name}",
	"atlas_buffered_messages":                  "GET /api/v1/messages/buffered",
	"atlas_trigger_start":                      "POST /api/v1/processes/{processId}/triggers/{message}",
	"atlas_complete_job":                       "POST /api/v1/jobs/{key}/complete",
	"atlas_fail_job":                           "POST /api/v1/jobs/{key}/fail",
	"atlas_throw_job_error":                    "POST /api/v1/jobs/{key}/error",
	"atlas_list_incidents":                     "GET /api/v1/incidents",
	"atlas_workers":                            "GET /api/v1/workers",
	"atlas_close_breaker":                      "POST /api/v1/workers/breakers/close",
	"atlas_feed_subscriptions":                 "GET /api/v1/feed-subscriptions",
	"atlas_event_catalog":                      "GET /api/v1/event-catalog",
	"atlas_event_listeners":                    "GET /api/v1/event-catalog/listeners",
	"atlas_signals":                            "GET /api/v1/signals",
	"atlas_message_names":                      "GET /api/v1/message-names",
	"atlas_event_log":                          "GET /api/v1/event-log",
	"atlas_process_interactions":               "GET /api/v1/process-interactions",
	"atlas_process_interaction_replay":         "GET /api/v1/process-interactions/replay",
	"atlas_collaboration_check":                "POST /api/v1/collaboration-check",
	"atlas_resolve_incident":                   "POST /api/v1/incidents/{key}/resolve",
	"atlas_incident_summary":                   "GET /api/v1/incidents/summary",
	"atlas_resolve_incidents":                  "POST /api/v1/incidents/resolve",
	"atlas_migration_plan":                     "POST /api/v1/instances/{key}/migrate/plan",
	"atlas_migrate_instance":                   "POST /api/v1/instances/{key}/migrate",
	"atlas_fork_instance":                      "POST /api/v1/instances/{key}/migrate/fork",
	"atlas_migrate_instances":                  "POST /api/v1/processes/{key}/migrate-instances",
	"atlas_reindex_instances":                  "POST /api/v1/processes/{key}/reindex-instances",
	"atlas_mail_outbox":                        "GET /api/v1/mail/outbox",
	"atlas_clear_mail_outbox":                  "DELETE /api/v1/mail/outbox",
	"atlas_document_meta":                      "GET /api/v1/documents/{id}/meta",
	"atlas_read_document":                      "GET /api/v1/documents/{id}",
	"atlas_upload_document":                    "POST /api/v1/documents",
	"atlas_instance_variables":                 "GET /api/v1/instances/{key}/variables",
	"atlas_instance_jobs":                      "GET /api/v1/instances/{key}/jobs",
	"atlas_instance_timeline":                  "GET /api/v1/instances/{key}/timeline",
	"atlas_instance_multi_instances":           "GET /api/v1/instances/{key}/multi-instances",
	"atlas_instance_outline":                   "GET /api/v1/instances/{key}/outline",
	"atlas_multi_instance_body":                "GET /api/v1/instances/{key}/multi-instances/{bodyKey}",
	"atlas_multi_instance_iterations":          "GET /api/v1/instances/{key}/multi-instances/{bodyKey}/iterations",
	"atlas_multi_instance_iteration":           "GET /api/v1/instances/{key}/multi-instances/{bodyKey}/iterations/{iterationKey}",
	"atlas_multi_instance_iteration_steps":     "GET /api/v1/instances/{key}/multi-instances/{bodyKey}/iterations/{iterationKey}/steps",
	"atlas_multi_instance_iteration_variables": "GET /api/v1/instances/{key}/multi-instances/{bodyKey}/iterations/{iterationKey}/variables",
	"atlas_instances_summary":                  "GET /api/v1/instances/summary",
	"atlas_search_instances":                   "GET /api/v1/instances/search",
	"atlas_instance_data_objects":              "GET /api/v1/instances/{key}/data-objects",
	"atlas_terminate_instances":                "POST /api/v1/instances/terminate",
	// Clearing a test's runs (ADR-0486): the
	// preview, and the administrator's delete a production server switches off.
	"atlas_finished_instances_deletion": "GET /api/v1/processes/{key}/history-purge",
	"atlas_delete_finished_instances":   "POST /api/v1/processes/{key}/history-purge",
	"atlas_instance_decisions":          "GET /api/v1/instances/{key}/decisions",
	"atlas_instance_agent_runs":         "GET /api/v1/instances/{key}/agent-runs",
	"atlas_deployed_decisions":          "GET /api/v1/decisions/deployed",
	"atlas_decision_deployments":        "GET /api/v1/decision-deployments",
	"atlas_deployed_decision_model":     "GET /api/v1/decision-deployments/{key}/xml",
	"atlas_dmnref_graph":                "GET /api/v1/dmnrefs/{id}/graph",
	"atlas_dmnref_logic":                "GET /api/v1/dmnrefs/{id}/logic",
	"atlas_decision_binding":            "GET /api/v1/decisions/{id}/binding",
	"atlas_get_decision_model":          "GET /api/v1/dmn-models/{ref}/xml",
	"atlas_collaboration_runtime":       "GET /api/v1/collaborations/{key}/runtime",
	"atlas_list_drafts":                 "GET /api/v1/drafts",
	"atlas_get_draft_xml":               "GET /api/v1/drafts/{id}/xml",
	"atlas_compare_draft":               "GET /api/v1/drafts/{id}/comparison",
	"atlas_delete_draft":                "DELETE /api/v1/drafts/{id}",
	"atlas_join_session":                "POST /api/v1/drafts/{id}/session/join",
	"atlas_session_poll":                "POST /api/v1/drafts/{id}/session/poll",
	"atlas_session_lock":                "POST /api/v1/drafts/{id}/session/lock",
	"atlas_session_change":              "POST /api/v1/drafts/{id}/session/change",
	"atlas_session_presence":            "POST /api/v1/drafts/{id}/session/presence",
	"atlas_leave_session":               "POST /api/v1/drafts/{id}/session/leave",
	"atlas_list_forms":                  "GET /api/v1/forms",
	"atlas_get_form":                    "GET /api/v1/forms/{id}",
	"atlas_list_decision_refs":          "GET /api/v1/dmnrefs",
	"atlas_list_decisions":              "GET /api/v1/decisions",
	"atlas_decision_evaluations":        "GET /api/v1/decisions/{id}/evaluations",
	"atlas_variable_audit":              "GET /api/v1/instances/{key}/variable-audit",
	"atlas_instance_authorizations":     "GET /api/v1/instances/{key}/authorizations",
	"atlas_assignable_users":            "GET /api/v1/users/assignable",
	"atlas_infomodel_subset":            "GET /api/v1/infomodel/subset",
	"atlas_list_information_models":     "GET /api/v1/infomodel/models",
	"atlas_get_information_model":       "GET /api/v1/infomodel/models/{id}",
	"atlas_create_information_model":    "POST /api/v1/infomodel/models",
	"atlas_import_information_model":    "POST /api/v1/infomodel/import",
	"atlas_save_information_model":      "PUT /api/v1/infomodel/models/{id}",
	"atlas_delete_information_model":    "DELETE /api/v1/infomodel/models/{id}",
	"atlas_information_model_schema":    "GET /api/v1/infomodel/models/{id}/schema",
	"atlas_data_objects":                "GET /api/v1/data-objects",
	"atlas_instance_object_graph":       "GET /api/v1/instances/{key}/object-graph",
	"atlas_instance_lifecycle":          "GET /api/v1/instances/{key}/lifecycle",
	"atlas_derived_information_model":   "GET /api/v1/infomodel/derived",
	"atlas_model_difference":            "GET /api/v1/infomodel/difference",
	"atlas_validate_information_model":  "POST /api/v1/infomodel/validate",
	"atlas_class_catalog":               "GET /api/v1/infomodel/classes",
	"atlas_class_usage":                 "GET /api/v1/infomodel/models/{id}/usage",
}

// mcpOmittedRoutes lists HTTP operations intentionally not exposed as MCP tools,
// each with the reason. A route is either here or a value in mcpToolRoutes; the
// test rejects any operation that is in neither. When you add an /api/v1 route,
// add a matching tool (and an entry above) or record here why an agent should
// not have it.
var mcpOmittedRoutes = map[string]string{
	"POST /api/v1/jobs/{key}/documents/{id}": "the worker protocol: a document read under a job's lease, for the Worker Instance working that job; an agent holds no lease",
	// Installed Worker Type artifacts (ADR-0535, migration step 3). Installing one puts
	// code on the server that its supervisor runs; that is an administrator's decision
	// made with the artifact in hand, not something an agent should be able to do or
	// undo, and the upload is a binary the MCP transport does not carry.
	"POST /api/v1/worker-types/installed":                       "installs an executable the server will run; an administrator's act with the artifact in hand, and a binary upload",
	"DELETE /api/v1/worker-types/installed/{id}/{version}":      "stops and removes code the server runs; kept with the administrator who installed it",
	"GET /api/v1/worker-types/installed/{id}/workers":           "an administrator's view of which vault entries an installed Worker Type is handed",
	"PUT /api/v1/worker-types/installed/{id}/workers/{name}":    "binds vault secrets to code the server runs; kept with the administrator, like the install",
	"DELETE /api/v1/worker-types/installed/{id}/workers/{name}": "changes what code the server runs is handed; kept with the administrator",
	"GET /api/v1/worker-types/installed":                        "the installed releases are an administrator's view of what runs on this server; atlas_workers already shows the instances they run as",
	// The reports that name people (ADR-0515 §3).
	// They list who holds which right; an agent acting for somebody does not need a
	// list of other people's rights to do it, and the product manager's counting
	// report is a tool (atlas_catalog_delivery_report).
	"GET /api/v1/shop/reports":             "which name-bearing reports a person may open, for the shop's tabs; an agent has no tab to draw",
	"GET /api/v1/shop/team-report":         "names a line manager's reports and every right they hold; a disclosure for the person, not for an agent acting for them",
	"GET /api/v1/shop/organisation-report": "names a catalogue's whole audience and every right they hold; a disclosure for the customer responsible, not for an agent",
	// Identity-aware Worker execution (ADR-0475). An
	// agent reads the decisions (atlas_instance_authorizations); everything else here is
	// a Worker's protocol step, a person's consent or answer, or the administration of
	// who may do what — none of it an agent's to do.
	"POST /api/v1/jobs/{key}/authorize":                               "the worker protocol's credential-bearing step: an agent is not a Worker Instance and must never be handed a delegated credential",
	"GET /api/v1/instances/{key}/action-approvals":                    "a person's approval worklist, filtered per caller; an agent reads what was decided through atlas_instance_authorizations",
	"GET /api/v1/me/action-approvals":                                 "a person's own approval worklist across instances, for the Console; an approval is answered by a person in their own session (ADR-0428), so an agent has nothing to act on there",
	"POST /api/v1/instances/{key}/action-approvals/{approval}/decide": "an approval is a person's own answer, given in their own session (ADR-0428): deciding for a person",
	"PUT /api/v1/configured-workers/{id}/identity":                    "decides as whom a Worker acts: an administrator's act, not an agent's",
	"DELETE /api/v1/configured-workers/{id}/identity":                 "decides as whom a Worker acts: an administrator's act, not an agent's",
	"GET /api/v1/security/readiness":                                  "the security administrator's migration inventory, read in the Console",
	"GET /api/v1/security/linking/microsoft":                          "security administration: the app registration people link their accounts through",
	"PUT /api/v1/security/linking/microsoft":                          "security administration: setting up how people link accounts, with a client secret an agent must never handle",
	"DELETE /api/v1/security/linking/microsoft":                       "security administration: switching account linking off is an administrator's act",
	"GET /api/v1/security/policies":                                   "security administration: the policies decide what every Worker may do as anybody",
	"GET /api/v1/security/policies/{id}":                              "security administration: the policies decide what every Worker may do as anybody",
	"PUT /api/v1/security/policies/{id}/draft":                        "security administration: writing a policy is an administrator's act",
	"POST /api/v1/security/policies/{id}/publish":                     "security administration: publishing a policy is an administrator's act",
	"POST /api/v1/security/policies/{id}/enabled":                     "security administration: switching a policy is an administrator's act",
	"POST /api/v1/security/policies/simulate":                         "security administration's own playground for the policies it writes",
	"GET /api/v1/me/connections":                                      "a person's linked accounts and consent: theirs to manage, not an agent's",
	"GET /api/v1/users/{id}/connections":                              "a person's linked accounts and consent: an administrator's view, not an agent's",
	"POST /api/v1/connections/{id}/revoke":                            "a person's consent: withdrawn by its owner or an administrator, never by an agent",
	"PUT /api/v1/connections/{id}/workers":                            "a person's consent to which Workers act as them: theirs alone",
	// Server introspection / diagnostics an agent does not drive scenarios with.
	"GET /api/v1/logs": "admin diagnostics, not an agent authoring/runtime action",
	// A binary profile for `go tool pprof`, and a recording that costs the server while it
	// runs: read by a person with a profiler, not by an agent (ADR-0502).
	"GET /api/v1/debug/pprof/{profile}": "admin diagnostics: a binary profile for go tool pprof, not an agent action",
	// The order starting its own positions (ADR-0425) is the fulfilment and approval
	// models' call, made with the position's state behind it; an agent that wants a
	// position worked places or returns the order instead.
	"POST /api/v1/orders/{id}/lines/{item}/start": "the fulfilment models' own call, not an agent action",
	// The portal catalogue's own maintenance routes are tools now, not omissions —
	// see mcpToolRoutes and ADR-0376. What stays
	// out of the tool surface is what a product manager does not do: the instance's
	// appearance, and the ordering side, which is somebody's own.
	"PUT /api/v1/catalogs/{id}/theme": "an instance's appearance is an operator's choice, not an agent's",
	// ADR-0565.
	"DELETE /api/v1/catalogs/{id}/maintainer":                           "taking a catalogue back from the system it is maintained in decides between two systems which one wins from now on; it is an administrator's decision made knowing what that system will do next, and the refusal it lifts exists to stop an edit an agent was asked to make from being overwritten by the next publish",
	"POST /api/v1/instances":                                            "atlas_create_instance starts one by definition key, which is what an agent holding a process listing has; the by-id route exists for a model that knows an id and must not pin a version",
	"GET /api/v1/approvals/stalled":                                     "an operations list still settling with the portal around it; a tool is a public contract",
	"POST /api/v1/orders/{id}/lines/{item}/actions/{commandId}/outcome": "states how an action ended in a target system, which the process that carried it out reports, as a provisioning outcome is; an agent must not be able to assert it on that system's behalf",
	"POST /api/v1/orders/fulfilment/repair":                             "a repair that ends running processes and starts others; it is an operator looking at their own installation and deciding, and the dry run exists so that a person reads the list first",
	"POST /api/v1/orders/{id}/lines/{item}/escalate":                    "moving an approval is a deadline's act or a person's, and an agent is neither; the decision it leads to is one nobody should be able to nudge from a tool",
	"POST /api/v1/orders/{id}/lines/{item}/reassign":                    "same: an intervention records the person who made it, and an agent is not one",
	"GET /api/v1/approvals/{key}/logo":                                  "a brand mark is bytes for a browser; an agent has no use for the image",
	"GET /api/v1/users/{id}/avatar":                                     "a picture of a person is bytes for a browser; an agent has no use for the image",
	"PUT /api/v1/users/{id}/avatar":                                     "how a colleague appears to everybody else is a person's to choose, and an agent is not one; the bytes it would upload came from somewhere no record would name",
	"DELETE /api/v1/users/{id}/avatar":                                  "same: taking a face away changes how somebody appears as much as putting one there",
	"GET /api/v1/catalogs/{id}/logo":                                    "a brand mark is bytes for a browser; an agent has no use for the image and no business uploading one",
	"PUT /api/v1/catalogs/{id}/logo":                                    "a brand mark is bytes for a browser; an agent has no use for the image and no business uploading one",
	"DELETE /api/v1/catalogs/{id}/logo":                                 "a brand mark is bytes for a browser; an agent has no use for the image and no business uploading one",
	"GET /api/v1/catalogs/{id}/shop-logo":                               "a shop logo is bytes for a browser, like the brand mark; an agent has no use for the image and no business uploading one",
	"PUT /api/v1/catalogs/{id}/shop-logo":                               "a shop logo is bytes for a browser, like the brand mark; an agent has no use for the image and no business uploading one",
	"DELETE /api/v1/catalogs/{id}/shop-logo":                            "a shop logo is bytes for a browser, like the brand mark; an agent has no use for the image and no business uploading one",
	"GET /api/v1/catalog-products/{id}/picture":                         "a product's picture is bytes for a browser, same as a brand mark; an agent reads the product record instead",
	"GET /api/v1/catalog-products/{id}/content-images/{image}":          "an image of a product's description is bytes for a browser, same as its picture; an agent reads the rich description in the product record instead",
	"PUT /api/v1/catalog-products/{id}/picture":                         "a product's picture is bytes for a browser, same as a brand mark; an agent has no image to upload",
	"DELETE /api/v1/catalog-products/{id}/picture":                      "a product's picture is bytes for a browser, same as a brand mark; removing one is a maintainer's decision about how the catalogue looks",
	// The inventory. Same shape as the catalogue above — it answers about the
	// caller — with one more reason on top: a list of somebody's access is exactly
	// the read that should need a person behind it, and an agent acting as a server
	// identity is not one. The ?principal= form an administrator uses would hand
	// every agent the whole estate's access map through one tool call.
	"GET /api/v1/inventory": "what one person holds; an agent has no inventory of its own, and the administrator's form of it reads somebody else's access",
	// The orchestrator's report. It drives real provisioning, and an agent that
	// could report a line as provisioned could make an order say something no
	// target system ever did — the one place in this surface where a wrong call
	// is not a wrong answer but a wrong record. Its read half, /next, is a tool.
	"POST /api/v1/orders/{id}/lines/{item}": "reports a provisioning outcome, which an agent must not be able to assert on a target system's behalf",
	// The approval process's record of a decision. It takes the approver's name as a
	// field, so it records whoever the caller writes there: an agent approving as the
	// person it acts for does so through the person's own approvals
	// (atlas_decide_approvals, atlas_complete_task), which record the caller
	// (ADR-0550).
	"POST /api/v1/orders/{id}/lines/{item}/decision": "records a decision under whatever name the body gives, which is the approval process's call; an agent approves as the person it acts for through atlas_decide_approvals or the approval task, which record the caller",
	// The node descriptor (ADR-0189 §6). It answers "which runtime is this" — the
	// identity another *server* correlates against, not something an agent authors
	// or runs. An agent already knows which server it is talking to, because it is
	// the one it was pointed at, and the write half is an operator naming the
	// instance for other operators to recognise.
	"GET /api/v1/node": "runtime identity for cross-server correlation, not an agent action",
	// The overlay's counts without its incident details (ADR-0493): the route exists
	// so that a confined credential held by another system — a wiki's diagrams token —
	// reaches the numbers and not the messages. An agent holds no such credential and
	// reads the whole overlay through atlas_process_runtime, whose numbers these are.
	"GET /api/v1/processes/{key}/runtime/counts": "the counts of atlas_process_runtime, for a system that shows a process elsewhere and must not read its incidents; an agent reads the whole overlay",
	// The Console's release notes: prose for a person opening the landing page,
	// read from the CHANGELOG the binary embeds. atlas_info already says which
	// version an agent is talking to, and the same text is CHANGELOG.md in the
	// repository; a tool would put several hundred kilobytes of prose one call
	// away from every agent's context for no action it could take on it.
	"GET /api/v1/release-notes":           "the Console's release notes, prose for a person; atlas_info names the version and CHANGELOG.md holds the text",
	"GET /api/v1/release-notes/{version}": "the Console's release notes, prose for a person; atlas_info names the version and CHANGELOG.md holds the text",
	// The observation projection (ADR-0189 §6). The facts in it are ones an agent
	// already reaches directly — instances, incidents, deployments, releases — and
	// what this route adds is the *correlation onto an architecture model*, which
	// is a reading surface for a person rather than an authoring or runtime action.
	// Its shape is also at contract version 1 and still settling, and an MCP tool is
	// a public contract.
	"GET /api/v1/panorama/models/{id}/observations": "an architecture reading surface over facts an agent already reaches directly; contract still settling",
	// Historical context (ADR-0189 P5b) reads stores outside Atlas on the caller's
	// behalf. An agent that wants a metric or a log line asks the store that owns it,
	// with the whole query language available, rather than through a keyhole that
	// answers three fixed measures; and a tool here would let one agent fan queries
	// across somebody else's cluster from a loop. Its contract is also at version 1
	// and still settling, like the observations above.
	"GET /api/v1/panorama/models/{id}/context": "a keyhole onto stores an agent should query directly; contract still settling",
	// The drift journal (ADR-0189 P5) is the same reading surface over time, and it
	// is explicitly not durable: an agent handed it as a tool would read a
	// restart-emptied journal as an absence of change, which is the one reading it
	// must not produce. What an agent needs is the current answer, which the routes
	// it already has give it.
	"GET /api/v1/panorama/models/{id}/drift": "a non-durable reading surface; an agent must not read an emptied journal as an absence of change",
	"PUT /api/v1/node":                       "an operator naming this instance, not an agent action",
	// One evaluation with the requirements graph of the model it ran against
	// (ADR-0405). The route exists to
	// fill a drawing: most of what it carries is DMNDI bounds — where each shape
	// sits on a canvas — and an agent has no canvas. Every *fact* in it is already a
	// tool: the case itself (inputs, outputs, the rules that fired) is
	// atlas_instance_decisions and atlas_decision_evaluations, and the model's own
	// shape is atlas_deployed_decision_model or atlas_dmnref_graph.
	//
	// One thing is only here: the flag saying the evaluation went through a decision
	// *service*, which is why its trace is empty (ADR-0398). An agent reading an
	// empty trace today cannot tell "no rules were recorded" from "no rules
	// matched". That is worth a tool of its own if an agent ever needs to tell them
	// apart — on a surface an agent reads, not smuggled in behind a route whose
	// payload is a picture.
	"GET /api/v1/instances/{key}/decisions/{at}/graph": "a drawing's payload — diagram bounds for a canvas an agent does not have; the case and the model behind it are already tools",
	// One worker's recent jobs (ADR-0157): operator diagnostics about a *process*, and
	// a memory tail rather than a record. An agent debugging a run asks from the
	// instance side, where atlas_instance_jobs and the timeline answer the same
	// question durably and without an admin gate.
	"GET /api/v1/workers/{id}/jobs":    "operator diagnostics about a worker process, not an agent action",
	"GET /api/v1/workers/{id}/history": "the same diagnostics, read from the operator's own clio; an agent with access to that clio queries it there",

	// Task folders (ADR-0268) are one person's saved
	// filters over their own inbox — a preference, like the sort order or the column
	// width, not a fact about the engine. An agent has no folders, because it has no
	// sidebar; and giving it these tools would let it rearrange somebody else's
	// workspace, which is neither authoring nor running a process. Everything a
	// folder can filter on, an agent already reaches through atlas_list_tasks.
	"GET /api/v1/task-folders":          "one person's saved inbox filters, a console preference rather than an engine fact",
	"POST /api/v1/task-folders":         "the same: an agent has no sidebar to put a folder in",
	"PUT /api/v1/task-folders/{id}":     "editing somebody's saved filter is not an authoring or runtime action",
	"DELETE /api/v1/task-folders/{id}":  "deleting somebody's saved filter is not an authoring or runtime action",
	"GET /api/v1/task-folders/fields":   "describes the folder editor's controls; there is no editor on the agent side",
	"GET /api/v1/task-folders/counts":   "sidebar badge numbers; an agent counts from atlas_list_tasks",
	"POST /api/v1/task-folders/preview": "the folder dialog's live match count, an interaction rather than an action",

	// Generating a form from a description (ADR-0260). This is
	// the one route that is deliberately *not* for an agent, and the reason is that
	// an agent is already on the other side of it: the caller here is a language
	// model, and asking Atlas to ask its own configured model to write a form-js
	// schema is a detour through a second provider, a second bill and a second
	// prompt for a document this caller can write directly. It writes it and calls
	// atlas_save_form, which is the tool for putting a form into Atlas.
	//
	// The screen keeps the feature: it is for the person in the form editor who has
	// no agent, and its whole value is that it reaches the AI Worker an *operator*
	// configured rather than one the author has to bring.
	"POST /api/v1/forms/generate":        "an agent writes the form-js schema itself and saves it with atlas_save_form; asking Atlas to ask a second model is a detour",
	"GET /api/v1/forms/generate/workers": "the form editor's own probe for whether to show its Generate button",

	// The FEEL assistant (ADR-0445) is omitted for the reason form
	// generation is: the caller of an MCP tool is already a language model, and
	// asking Atlas to ask a second one to write an expression is a detour through a
	// second provider and a second bill. An agent writes the FEEL itself and checks it
	// with the FEEL validation and evaluation the Modeler uses.
	"POST /api/v1/feel/generate":        "an agent writes the FEEL expression itself; asking Atlas to ask a second model is a detour",
	"GET /api/v1/feel/generate/workers": "the FEEL assistant's own probe for whether to show its chat",

	// Backup/restore: an admin file-transfer of the data directory (ADR-0107 design-
	// time, ADR-0109 whole-instance snapshot), not an agent authoring/runtime action.
	"GET /api/v1/backup":        "admin data backup download, not an agent action",
	"POST /api/v1/restore":      "admin data restore upload, not an agent action",
	"GET /api/v1/backup/full":   "admin whole-instance snapshot download, not an agent action",
	"POST /api/v1/restore/full": "admin whole-instance snapshot upload, not an agent action",

	// Recovery checkpoints and WAL compaction (ADR-0131): storage housekeeping an
	// operator watches and occasionally forces before a restart. Same category as
	// backup/restore — it concerns the data directory, not the processes running in it,
	// and the control deletes WAL segments when compaction is on.
	// The Playground (ADR-0215) is a live sandbox bound to the
	// person who opened it: a session holds an engine and a temp directory, it is
	// reclaimed on a TTL of disuse, and it exists to let an *author* watch a model
	// run. An agent that wants to know how a model behaves has the durable surface
	// for it — deploy it and drive the instance — and would otherwise be holding
	// sandboxes nobody is watching. Revisit if the Modeler copilot (ADR-0032) grows
	// a reason to try a model before proposing it.
	"POST /api/v1/playground/sessions":                              "opens a live sandbox bound to its author, not an agent action",
	"GET /api/v1/playground/sessions/{id}":                          "state of an author's sandbox session",
	"DELETE /api/v1/playground/sessions/{id}":                       "closes an author's sandbox session",
	"POST /api/v1/playground/sessions/{id}/cases":                   "drives an author's sandbox; an agent uses the durable start path",
	"GET /api/v1/playground/sessions/{id}/cases/{caseKey}":          "reads a case out of an author's sandbox",
	"POST /api/v1/playground/sessions/{id}/run":                     "drives an author's sandbox",
	"POST /api/v1/playground/sessions/{id}/step":                    "drives an author's sandbox",
	"POST /api/v1/playground/sessions/{id}/pause":                   "drives an author's sandbox",
	"POST /api/v1/playground/sessions/{id}/resume":                  "drives an author's sandbox",
	"POST /api/v1/playground/sessions/{id}/clock":                   "moves an author's sandbox clock",
	"POST /api/v1/playground/sessions/{id}/messages":                "drives an author's sandbox",
	"GET /api/v1/playground/sessions/{id}/tasks":                    "lists what waits in an author's sandbox",
	"POST /api/v1/playground/sessions/{id}/tasks/{jobKey}/complete": "answers a task in an author's sandbox",
	"GET /api/v1/playground/sessions/{id}/overlay":                  "per-element counts of an author's sandbox run",
	"GET /api/v1/playground/sessions/{id}/heatmap":                  "element and flow counts of an author's sandbox run",
	"POST /api/v1/playground/sessions/{id}/generate":                "previews the dataset an author is describing in their sandbox",
	"POST /api/v1/playground/sessions/{id}/arrivals":                "previews the arrival stream an author is describing in their sandbox",
	"POST /api/v1/playground/sessions/{id}/verdict":                 "judges an author's sandbox run against their expectations",
	"POST /api/v1/playground/sessions/{id}/compare":                 "sets an author's sandbox run beside an earlier one",

	// Saved Playground scenarios are design-time records an author keeps beside a
	// draft. The automation path for them is `atlas playground` — a CLI that replays
	// the scenario's own requests and exits on the verdict, which is what a CI job
	// wants. Exposing them as tools as well is a deliberate later choice, not an
	// oversight: it would let an agent author and run regression scenarios, which is
	// a capability worth deciding on its own merits.
	"POST /api/v1/playground/scenarios":                 "author's saved sandbox scenario; automated via the atlas playground CLI",
	"GET /api/v1/playground/scenarios":                  "author's saved sandbox scenarios; automated via the atlas playground CLI",
	"GET /api/v1/playground/scenarios/{id}":             "author's saved sandbox scenario; automated via the atlas playground CLI",
	"PUT /api/v1/playground/scenarios/{id}/baseline":    "keeps a sandbox run as an author's baseline",
	"DELETE /api/v1/playground/scenarios/{id}":          "deletes an author's saved sandbox scenario",
	"POST /api/v1/playground/sessions/{id}/runs":        "starts a batch in an author's sandbox",
	"POST /api/v1/playground/sessions/{id}/runs/csv":    "starts a batch from an uploaded dataset in an author's sandbox",
	"GET /api/v1/playground/sessions/{id}/runs":         "progress of a batch in an author's sandbox",
	"POST /api/v1/playground/sessions/{id}/runs/cancel": "stops a batch in an author's sandbox",
	"GET /api/v1/playground/sessions/{id}/report":       "summary of an author's sandbox run",
	"GET /api/v1/playground/sessions/{id}/results":      "per-case results of an author's sandbox run",
	"GET /api/v1/playground/sessions/{id}/results.csv":  "the same results as a download",

	// Leasing is the external worker protocol's own surface (ADR-0007), not an agent
	// action: an MCP agent that completes a job does so as an operator, on a job it was
	// pointed at, and never needs to hold one against other workers.
	"POST /api/v1/jobs/{key}/activate": "worker-protocol lease, not an agent action",
	"POST /api/v1/jobs/activate":       "worker-protocol lease (type-keyed pull), not an agent action",
	// The query twin of the job protocol (ADR-0473): a Worker
	// Instance's lease and answer, not an agent's action.
	"POST /api/v1/worker-queries/activate":    "worker-protocol lease of a form lookup, not an agent action",
	"POST /api/v1/worker-queries/{id}/answer": "worker-protocol answer to a leased form lookup, fenced by a lease an agent never holds",
	// The same category: a mail worker running a preview worker hands the framed
	// message back to this server's outbox (ADR-0168). An agent reads the outbox with
	// atlas_mail_outbox; putting a message *into* it would be inventing a preview of
	// something no process sent.
	"POST /api/v1/mail/outbox": "worker delivering a preview it framed, not an agent action",
	// The same category twice over: a mock AD worker reporting the forest it holds, and
	// the Console view that reads it back. An agent asking what a mockup did reads the
	// job's own result and atlas_workers' log, both of which say it in the terms the
	// model is written in; a forest dump is an operator's picture, and an admin-gated
	// one (ADR-0213).
	"POST /api/v1/ad/mock-directory": "worker reporting the mock forest it holds, not an agent action",
	"GET /api/v1/ad/mock-directory":  "an operator's view of a mocked directory; an agent reads what a job did from the job",

	// The mock database's journal, omitted for the same two reasons as the directory
	// above it — and the read for a third: it carries the values a process bound, which
	// is the widest thing this surface could hand out on a hunch.
	"POST /api/v1/sql/mock-journal": "worker reporting the mockup run it answered, not an agent action",
	"GET /api/v1/sql/mock-journal":  "an operator's view of a mockup run; an agent reads what a job did from the job",

	// The SharePoint mockup's site: the operation route is a worker's transport, not an
	// agent's action — an agent that wants a list item written models a SharePoint task —
	// and the read and the reset are the operator's picture of a mockup run
	// (ADR-0484).
	"POST /api/v1/sharepoint/mock-sites/{worker}":   "worker performing a mockup Worker's operation, not an agent action",
	"GET /api/v1/mocks":                             "an operator's view of the mockups (ADR-0216); an agent reads what a job did from the job",
	"DELETE /api/v1/sharepoint/mock-sites/{worker}": "an operator emptying a mockup site between trial runs, not an agent action",
	"POST /api/v1/workers/{id}/restart":             "restarts an operating-system process; an operator action, deliberately not an agent one",
	"GET /api/v1/checkpoints":                       "admin recovery-checkpoint status, not an agent action",
	"GET /api/v1/catalogue-switch":                  "admin diagnosis of what switching the catalogue off strands, shown on the Console's dashboard; not an agent action",
	"POST /api/v1/checkpoints":                      "admin on-demand checkpoint/compaction, not an agent action",

	// Per-server call-activity target overrides (ADR-0105): admin operator config,
	// like workers — an agent reads the resolution via atlas_call_activities but
	// does not set server-local routing. requireAdmin-gated.
	"PUT /api/v1/call-activities/overrides/{processId}":    "per-server call-activity override is admin config, not an agent action",
	"DELETE /api/v1/call-activities/overrides/{processId}": "per-server call-activity override is admin config, not an agent action",

	// Deactivating/activating a deployed process (ADR-0119): operator config that pauses
	// automatic (timer/message/signal) starts, the same category as a call-activity
	// override — an operator action from the Console, not an agent scenario step.
	"PUT /api/v1/processes/{key}/active": "process deactivation is operator config, not an agent action",

	// Dry-run BPMN validation for the Modeler's Problems panel (ADR-0026): an MCP
	// agent deploys directly via atlas_deploy, which already compiles and validates.
	"POST /api/v1/validate": "modeler-time dry-run validation; atlas_deploy already compiles+validates",

	// Panorama P1 (ADR-0189) establishes the application-owned HTTP contract and
	// browser model library first. Its MCP authoring contract is a separate slice:
	// exposing raw XML mutations without first deciding tool-sized validation and
	// revision-conflict responses would freeze an awkward agent API prematurely.
	"POST /api/v1/panorama/validate":       "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	"GET /api/v1/panorama/models":          "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	"POST /api/v1/panorama/models":         "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	"GET /api/v1/panorama/models/{id}":     "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	"PUT /api/v1/panorama/models/{id}":     "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	"DELETE /api/v1/panorama/models/{id}":  "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	"GET /api/v1/panorama/models/{id}/xml": "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	// Where the boxes sit on a view is a person's spatial judgement about what is
	// legible, not a fact an agent can improve. A tool for it would let one rearrange
	// somebody's diagram with no way to see whether the result reads better — and
	// the arrangement is the one part of the document that carries no semantics for
	// an agent to reason about in the first place.
	"PUT /api/v1/panorama/models/{id}/layout": "how a diagram is arranged is a human judgement about legibility, with no semantics for an agent to act on",
	// The authoring subset is a property of this build, not of anybody's model. An
	// agent that wanted to know what ArchiMate permits should read ArchiMate; what
	// this route adds is the narrower question of what *Atlas* currently authors,
	// which is only useful to the canvas that has to enforce it during a drag.
	"GET /api/v1/panorama/subset": "the palette and matrix this build enforces, useful to the canvas rather than to an agent reasoning about a model",
	// Creating architecture content is authoring, and it rides with the rest of the
	// Panorama authoring surface rather than ahead of it: an agent that could add
	// elements and draw relationships would be modelling somebody's landscape, and
	// what a diagram should contain is the judgement the model exists to record.
	"POST /api/v1/panorama/models/{id}/elements":      "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	"POST /api/v1/panorama/models/{id}/relationships": "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	// The derived landscape mesh (ADR-0211) is read-only and would make an obvious
	// agent tool — "what depends on this worker" is exactly the question. It is
	// omitted for now because its payload shape is still moving: P2.5 adds node and
	// edge kinds across several slices, and an MCP tool is a public contract that
	// would pin that shape before it settles. Revisit once the slice is complete.
	"GET /api/v1/panorama/mesh": "landscape mesh payload is still gaining node kinds across P2.5; exposing it now would freeze a shape that is about to change",
	// The estate altitude (ADR-0402) is the same payload one altitude up, so it is held
	// back for the same reason and one of its own. Its shape is the mesh's, which is
	// still moving; and a domain on it carries how wide the credential that drew it was
	// (ADR-0410), which an agent tool would have to
	// explain on every answer or invite exactly the misreading the disclosure exists to
	// prevent — that a small domain is a small installation rather than a narrow
	// credential.
	"GET /api/v1/panorama/estate": "estate payload is the mesh's shape, still moving; and a domain's counts are as wide as the credential that drew it, which an MCP answer cannot state as the picture's legend does",
	// The notation mapping and the ArchiMate document generated from it are omitted
	// for the two reasons already given above rather than a third: the document is
	// derived from the mesh payload, whose shape is still moving, and both are at
	// mapping version 1, which is the same "still settling" the C4 projection below
	// is held back by. An agent asking for an architecture model of the instance is a
	// good tool to have — it is the one an assistant would reach for first — and it
	// is worth having once the mapping has stopped changing under it.
	"GET /api/v1/panorama/notations":      "notation mapping is at version 1 and still settling; exposing it now would freeze a contract that is about to change",
	"GET /api/v1/panorama/mesh/archimate": "generated from the mesh payload and the version-1 notation mapping, both of which are still moving; an MCP tool would pin them",
	// Bindings ride with the Panorama authoring surface: an agent that could set
	// one could rewrite an architecture model, which is the authoring contract
	// deferred above rather than a read-only query.
	"GET /api/v1/panorama/models/{id}/bindings":            "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	"PUT /api/v1/panorama/models/{id}/bindings":            "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	"GET /api/v1/panorama/models/{id}/bindings/candidates": "Panorama MCP authoring contract is deferred beyond the P1 HTTP model library",
	// The C4 projection is read-only and would make a fine agent tool, but its
	// mapping is version 1 and still settling; an MCP tool is a public contract.
	"GET /api/v1/panorama/models/{id}/c4": "C4 mapping is at version 1 and still settling; exposing it now would freeze a contract that is about to change",

	// Diagram-layout regeneration for the Modeler's Auto-layout button: a pure
	// rendering transform of BPMN-DI coordinates. An MCP agent authors BPMN-DI
	// directly (or relies on server-side ensureDiagramLayout on read), so it does
	// not drive a scenario through this.
	"POST /api/v1/layout":     "modeler-time diagram layout regeneration; a rendering concern, not a scenario action",
	"POST /api/v1/dmn-layout": "the same for a decision requirements graph, and needed even less by an agent: a model an agent uploads is completed on read anyway",

	// MIM/FIM XOML import (#471): a human file-upload in the Modeler that converts a
	// Microsoft Identity Manager workflow into a BPMN draft. An MCP agent authors BPMN
	// directly via the authoring tools, so it never drives this upload path.
	"POST /api/v1/imports/mim": "modeler-time MIM/FIM XOML upload that creates a draft; agents author BPMN directly",

	// Expression/script sandboxes: authored inside BPMN, not called standalone.
	"POST /api/v1/feel/validate": "modeler-time expression check, not a scenario action",
	"POST /api/v1/feel/evaluate": "modeler-time expression check, not a scenario action",
	"POST /api/v1/feel/template": "modeler-time preview of a mail template, not a scenario action",
	"POST /api/v1/scripts/run":   "modeler-time script check, not a scenario action",

	// CSV batch start: driven from a user task inside the process (ADR-0084).
	"POST /api/v1/processes/{key}/instances-from-csv": "in-process CSV ingestion, not a direct agent start",

	// Admin-gated operator correction to live state (ADR-0095): the MCP service
	// principal is deliberately non-admin, so overwriting an instance's variables
	// by hand is not an MCP capability. (terminate, in contrast, is exposed.)
	"POST /api/v1/instances/{key}/variables": "admin-gated live-state correction; the MCP service principal is deliberately non-admin",

	// Design-time edit: agents create artifacts and can read them back (list/get
	// are exposed), but mutating existing ones is the UI's job. Deleting a draft is
	// the one exception (atlas_delete_draft): an agent can *create* drafts, so
	// leaving it no way to remove one makes every generated or throwaway diagram
	// permanent litter that only a human can clear.
	"PATCH /api/v1/drafts/{id}": "artifact editing is a UI concern",
	// Filing a deployment under an application is the same gesture one altitude
	// down, and it is omitted on the same ground: it changes an artifact that
	// already exists, and a human is the one who decides where their estate lives.
	// It is worth saying what that costs, because the cost is real — re-filing the
	// deployments of an estate is a bulk edit nobody wants to do by hand, and the
	// only remaining path is a script holding an API token. If that trade is ever
	// revisited, it should be revisited for the draft move above at the same time:
	// the two are one decision wearing two routes.
	"PATCH /api/v1/processes/{key}":      "artifact editing is a UI concern",
	"DELETE /api/v1/forms/{id}":          "artifact editing is a UI concern",
	"PATCH /api/v1/dmnrefs/{id}":         "artifact editing is a UI concern",
	"DELETE /api/v1/dmnrefs/{id}":        "artifact editing is a UI concern",
	"GET /api/v1/dmnrefs/{id}/impact":    "it exists to fill that deletion's confirm dialog, and the deletion is a UI concern",
	"POST /api/v1/dmnrefs/{id}/validate": "modeler-time validation is a UI concern",
	"GET /api/v1/dmn-models":             "reading the model folder as a folder is housekeeping for the Modeler; an agent resolves a decision through the catalog, not the store",
	"DELETE /api/v1/dmn-models/{ref}":    "removing a file from that folder is the same housekeeping, and deleting an author's model is not an agent action",

	// The SSE join stream is a browser transport: an MCP agent cannot hold an
	// event stream, so it joins via the non-streaming atlas_join_session and reads
	// with atlas_session_poll instead. The stream endpoint itself carries no tool.
	"GET /api/v1/drafts/{id}/session": "live SSE co-editing transport for browsers; agents use atlas_join_session + atlas_session_poll (ADR-0140)",

	// Co-editing a decision (ADR-0323) is the same session
	// over a decision draft. The browser surface is the point of that record; the
	// agent surface is not duplicated for it, because an agent authoring a decision
	// already has the turn-based path (atlas_upload_decision_model, and
	// atlas_try_decision to check it) and six more tools would double the session
	// surface for a case nobody has asked for. Widening the existing six to take a
	// decision draft is the follow-up if somebody does.
	"GET /api/v1/dmn-drafts/{id}/session":           "live SSE co-editing transport for browsers; the agent session surface is not duplicated per artifact kind",
	"POST /api/v1/dmn-drafts/{id}/session/join":     "the agent session surface is not duplicated per artifact kind; an agent authors a decision turn-based",
	"POST /api/v1/dmn-drafts/{id}/session/poll":     "same as join",
	"POST /api/v1/dmn-drafts/{id}/session/leave":    "same as join",
	"POST /api/v1/dmn-drafts/{id}/session/presence": "same as join",
	"POST /api/v1/dmn-drafts/{id}/session/lock":     "same as join",
	"POST /api/v1/dmn-drafts/{id}/session/change":   "same as join",

	// Public start links: a human-sharing feature, not an agent action.
	"POST /api/v1/public-links":           "human share links, not an agent action",
	"GET /api/v1/public-links":            "human share links, not an agent action",
	"DELETE /api/v1/public-links/{token}": "human share links, not an agent action",

	// Project edit/membership: grouping metadata and access control, UI-owned.
	"PATCH /api/v1/projects/{id}":                   "project metadata edit is a UI concern",
	"PUT /api/v1/projects/{id}/members/{userId}":    "access control is an admin/UI concern",
	"DELETE /api/v1/projects/{id}/members/{userId}": "access control is an admin/UI concern",
	"POST /api/v1/projects/{id}/validate":           "modeler-time validation is a UI concern",
	"GET /api/v1/projects/{id}/audit":               "access-control history is an admin/UI concern",

	// Process application edit/membership (ADR-0128): the canonical /applications
	// surface. Create/list/delete/deploy are exposed as atlas_*_application tools
	// (see mcpToolRoutes); the rest mirror the omission of their /projects twins —
	// metadata edit, access control, and modeler-time validation are UI concerns.
	"PATCH /api/v1/applications/{id}":                   "application metadata edit is a UI concern",
	"PUT /api/v1/applications/{id}/members/{userId}":    "access control is an admin/UI concern",
	"DELETE /api/v1/applications/{id}/members/{userId}": "access control is an admin/UI concern",
	"POST /api/v1/applications/{id}/validate":           "modeler-time validation is a UI concern",
	"GET /api/v1/applications/{id}/audit":               "access-control history is an admin/UI concern",
	// ADR-0373: publishing, rebinding, deprecating and granting are deliberate acts on
	// a contract other domains bind to; the audit names people.
	"GET /api/v1/published-interfaces/{id}/versions/{version}":              "atlas_get_published_interface reads one version with its version argument (ADR-0373)",
	"GET /api/v1/published-interfaces/{id}/history":                         "the audit names the people who published and every audience granted; the application owner's (ADR-0373)",
	"POST /api/v1/published-interfaces/{id}/versions":                       "publishing a contract other domains bind to is a deliberate act on the HTTP surface (ADR-0373)",
	"PUT /api/v1/published-interfaces/{id}/versions/{version}/binding":      "rebinding a published contract is a deliberate act on the HTTP surface (ADR-0373)",
	"POST /api/v1/published-interfaces/{id}/versions/{version}/deprecation": "deprecating a contract consumers bind to is a deliberate act on the HTTP surface (ADR-0373)",
	"PUT /api/v1/published-interfaces/{id}/grants":                          "granting view or send is the application owner's own act from their session (ADR-0373)",

	// ADR-0516: changing who may start work is an administrator's act from their own
	// session, which no agent has; reading the grants and their history names people.
	"GET /api/v1/applications/{id}/start-grants":                     "start grants name who may start work; an admin/UI concern (ADR-0516)",
	"GET /api/v1/applications/{id}/start-grants/{processId}":         "start grants name who may start work; an admin/UI concern (ADR-0516)",
	"PUT /api/v1/applications/{id}/start-grants/{processId}":         "granting a start is an administrator's own act from their session (ADR-0516)",
	"DELETE /api/v1/applications/{id}/start-grants/{processId}":      "revoking a start is an administrator's own act from their session (ADR-0516)",
	"GET /api/v1/applications/{id}/start-grants/{processId}/history": "the audit trail names administrators and audiences; an admin/UI concern (ADR-0516)",
	"GET /api/v1/applications/{id}/start-grants/{processId}/preview": "answers who could start work; an admin/UI concern (ADR-0516)",
	"GET /api/v1/audit": "global access-control history is an admin/UI concern",

	// The directory mirror (ADR-0332). Both routes are
	// deliberately absent from the tool surface, and not merely unwritten: the pair
	// exists so that one scheduled process, carrying one narrowly scoped credential,
	// may create and disable accounts. Advertising it as a tool would put that reach
	// behind whatever an assistant is asked to do next, which is the opposite of
	// confining it — and the read half is no better, since it hands out the Graph
	// cursor whose movement is how a run loses changes.
	"GET /api/v1/directory-sync":  "account provisioning stays behind its own scoped credential, not an assistant's tool call",
	"POST /api/v1/directory-sync": "account provisioning stays behind its own scoped credential, not an assistant's tool call",

	// How one person reads the console — number format, time zone, language
	// (ADR-0459). Omitted because the thing it
	// configures is a screen, and an assistant has none: nothing a tool call could
	// do with this would change an answer it gives. The write half is the one worth
	// stating, because an MCP credential acts *as* a person: a tool that could set
	// it would let an assistant reformat somebody's console as a step of whatever it
	// was asked to do next, with the change showing up on their screen and nowhere
	// in what they asked for.
	"GET /api/v1/me/preferences": "it configures a screen, and an assistant has none",
	"PUT /api/v1/me/preferences": "an assistant acting as a person must not silently reformat that person's console",

	// The start favourites (ADR-0466): one
	// person's shortcuts on the Start view, for the reason the diagram shortcuts below
	// are omitted. An assistant starts a process by its id and needs no star to find it.
	"GET /api/v1/me/start-favourites":                "a person's own shortcuts on the Start view, a navigation aid for somebody at a screen that an assistant does not need",
	"GET /api/v1/me/startable-processes":             "a person's own self-service start list, answered only to their own signed-in session; an agent's credential is refused (ADR-0516)",
	"POST /api/v1/me/processes/{key}/instances":      "a person starting a granted process from their own signed-in session; an agent's credential is refused, and operators start through the existing tools (ADR-0516)",
	"PUT /api/v1/me/start-favourites/{processId}":    "starring a process on somebody's behalf sets a preference they did not choose",
	"DELETE /api/v1/me/start-favourites/{processId}": "as above, and unstarring is the half somebody would notice only by missing it",

	// The commissioning load (ADR-0333). The write half
	// is omitted for a reason of its own rather than by analogy with the pair above:
	// the load's entire safeguard is that several thousand permanent records are
	// entered only after a person has read what would be entered. A tool call makes
	// it something that can happen as a step of whatever an assistant was asked to do
	// next, which is the same "nobody decided" failure the record rejected the cheap
	// design for. The read half is harmless on its own and is omitted only because it
	// answers a question — has a load ever been applied here — that nothing but
	// running a load makes worth asking.
	"GET /api/v1/inventory-load":  "the commissioning load is an act with somebody responsible for it, and its state route is only useful beside it",
	"POST /api/v1/inventory-load": "entering years of evidence must follow a person reading the report, not a tool call made in passing",

	// Reconciliation (ADR-0334). The run is omitted for a reason
	// this table already knows: reporting a provisioning outcome is absent because
	// an agent "must not be able to assert on a target system's behalf", and a
	// reconciliation run asserts something stronger — that a scope was read
	// *completely*. An agent that made that promise without having read anything
	// would produce findings that are false and that a person then acts on.
	//
	// The three actions are the same class as returning an order line: they change
	// somebody's access, or what Atlas says about it, and each records who decided.
	// An agent is not who decided. The list is omitted for the reason GET
	// /api/v1/inventory is — it reads other people's access.
	"POST /api/v1/reconciliation":                  "a run asserts that a scope was read completely, which an agent cannot truthfully promise on a target system's behalf",
	"GET /api/v1/reconciliation":                   "open findings are other people's access, read the same way the inventory is",
	"POST /api/v1/reconciliation/{id}/adopt":       "accepting a right into the evidence store records who decided, and an agent is not who decided",
	"POST /api/v1/reconciliation/{id}/deprovision": "taking somebody's access away is the act with a blast radius outside Atlas; it is a person's",
	"POST /api/v1/reconciliation/{id}/revoke":      "removing a record Atlas could not substantiate is a judgement with an author",

	// Conflicts (ADR-0342). Omitted for the reason GET
	// /api/v1/inventory is, and one of its own: a list of who holds which forbidden
	// combination is other people's access with the sensitive part highlighted. It
	// is the shortest path from "read the inventory" to "name the people worth
	// looking at", which is a thing to hand a person and not a tool.
	"GET /api/v1/conflicts": "who holds a forbidden combination is other people's access with the interesting part marked",

	// Pending work (ADR-0343). Omitted, and the second mode is why.
	//
	// Asking what is waiting for *you* would be harmless as a tool. Asking what is
	// waiting for somebody else is an enumeration of another person's obligations,
	// and an assistant that can make that call can make it about everybody — which
	// is the organisation chart with workloads attached the record refuses to hand
	// to a person. One route, two modes, and a tool cannot expose only the safe one.
	"GET /api/v1/pending-work": "asking what is waiting for another person enumerates their obligations, and the route that answers for you is the same route",

	// Favourites (ADR-0348). Omitted, and not for a disclosure reason:
	// the routes only ever touch the caller's own list, so there is nothing here to
	// read about anybody else.
	//
	// A favourite is a **navigation aid for a person in front of a screen**. It
	// exists so somebody can find a product again among hundreds. An assistant does
	// not navigate a screen — it can list the catalogue and name a product directly
	// — so a tool here would buy nothing on the read side, and on the write side it
	// would let a robot set a preference into somebody's portal that they did not
	// choose and have no obvious way to attribute.
	"GET /api/v1/shop/favourites":             "a bookmark list is a navigation aid for a person at a screen, which an assistant does not need",
	"PUT /api/v1/shop/favourites/{itemId}":    "marking somebody's portal on their behalf sets a preference they did not choose and cannot easily attribute",
	"DELETE /api/v1/shop/favourites/{itemId}": "as above, and unmarking is the half somebody would notice only by missing it",
	// Favourite and recent diagrams (ADR-0460), for the shop favourites' reasons.
	"GET /api/v1/diagram-shortcuts":                           "a person's own shortcuts into the Console, a navigation aid for somebody at a screen that an assistant does not need",
	"PUT /api/v1/diagram-shortcuts/favourites/{kind}/{id}":    "marking a diagram on somebody's behalf sets a preference they did not choose",
	"DELETE /api/v1/diagram-shortcuts/favourites/{kind}/{id}": "as above, and unmarking is the half somebody would notice only by missing it",
	"POST /api/v1/diagram-shortcuts/recent":                   "the Console reports a canvas it opened; an assistant reading a model has opened nothing a person would want listed",

	// Access history (ADR-0346). Omitted, and the reason is
	// not the inventory's.
	//
	// The inventory routes are withheld because they are other people's access.
	// This one is withheld because of what it is *for*: it is the record an access
	// review reads, and the one structure in the portal built to outlive every
	// retention rule around it. A tool that could read it lets an assistant
	// assemble a person's whole access biography — every right, every period, every
	// decider — in one call, which is a dossier rather than an answer. The `?at=`
	// mode is sharper still: it reconstructs a past day, which is precisely the
	// evidence somebody would want before disputing it.
	"GET /api/v1/entitlements/history": "a person's access history is a biography, and the route reconstructs past days on request",

	// Expiry (ADR-0344). Omitted for the reason GET
	// /api/v1/inventory is: it is a list of other people's access, with the dates
	// their access ends attached. That it happens to be read-only does not make it
	// a smaller disclosure than the inventory itself — it is the inventory filtered
	// to the part somebody is about to lose.
	"GET /api/v1/entitlements/expiring": "what ends when is other people's access, read the same way the inventory is",

	// Recertification (ADR-0341). Omitted whole, and this
	// one is the sharpest case in the table rather than another instance of it.
	//
	// The record's entire design is the refusal of a signature nobody read behind.
	// There is no bulk decision, the interface asks one row at a time, and an
	// undecided row is never a keep — all of it to make an attestation cost the
	// reading it claims. A tool call is precisely the bulk decision wearing another
	// name: an assistant asked to "finish the access review" would answer four
	// hundred rows in a second, and every one of them would carry a person's id.
	// That is not a worse version of the feature, it is the failure the feature
	// exists to prevent, executed perfectly.
	//
	// The reads go for the reason GET /api/v1/inventory does — they are other
	// people's access — and closing goes because what it publishes is how many
	// questions went unanswered, which is a statement about people's diligence.
	"POST /api/v1/recertification":                        "a campaign asks people questions, and an agent opening one decides who is asked and about what",
	"GET /api/v1/recertification":                         "campaigns are other people's access under review, read the same way the inventory is",
	"GET /api/v1/recertification/{id}":                    "a campaign's rows are other people's access, each with the reviewer's name against it",
	"POST /api/v1/recertification/{id}/close":             "closing publishes how many questions nobody answered; it is a statement about people and belongs to one",
	"POST /api/v1/recertification/{id}/rows/{row}/keep":   "an attestation is a person saying a right is still needed; an agent saying it is the rubber stamp the whole record refuses",
	"POST /api/v1/recertification/{id}/rows/{row}/revoke": "taking somebody's access away is a person's act, and here it also records a judgement they must have made",

	// Workers + inbound subscriptions: infrastructure config, admin-owned.
	// Where this server runs each Worker Type: the Modeler's picker reads it to
	// badge a kind it is about to author (ADR-0183).
	// It describes the server's own arrangement, like the rest of this family, and an
	// agent that needs the same fact reads servedInProcess per job type from
	// atlas_workers, where it comes with the queue and the workers holding it.
	"GET /api/v1/connector-kinds":                        "server worker arrangement; atlas_workers reports the same per job type",
	"GET /api/v1/connectors":                             "worker infrastructure is admin config",
	"POST /api/v1/connectors":                            "worker infrastructure is admin config",
	"POST /api/v1/connectors/test":                       "worker infrastructure is admin config",
	"PATCH /api/v1/connectors/{id}":                      "worker infrastructure is admin config",
	"DELETE /api/v1/connectors/{id}":                     "worker infrastructure is admin config",
	"GET /api/v1/connectors/{id}/inbound-subscriptions":  "worker infrastructure is admin config",
	"POST /api/v1/connectors/{id}/inbound-subscriptions": "worker infrastructure is admin config",
	"PATCH /api/v1/inbound-subscriptions/{id}":           "worker infrastructure is admin config",
	"DELETE /api/v1/inbound-subscriptions/{id}":          "worker infrastructure is admin config",
	"POST /api/v1/connectors/{id}/provision-clio-key":    "worker infrastructure is admin config",
	// Which inbound watches publish a message name. It reads the same worker
	// configuration as the family above, and the blind spot it exists to close is not
	// one an agent has: a person authoring in the Console cannot see whether a
	// Console-configured watch feeds the name they typed, while an agent that wants a
	// process to run publishes the message itself with atlas_publish_message and never
	// depends on a watch existing at all.
	"POST /api/v1/feed-subscriptions":        "where the event feed is pushed is administrator configuration, like the worker it names",
	"PATCH /api/v1/feed-subscriptions/{id}":  "where the event feed is pushed is administrator configuration, like the worker it names",
	"DELETE /api/v1/feed-subscriptions/{id}": "where the event feed is pushed is administrator configuration, like the worker it names",
	"GET /api/v1/events":                     "a machine-to-machine pull feed for systems beyond Atlas (a CMDB, a billing system), paged by a cursor the consumer keeps; an agent reads how a position's actions ended with atlas_order_line_outcomes",
	"GET /api/v1/message-sources":            "the Modeler's authoring aid for picking a message name, flat for its picker — watch configuration, product actions and deployed catches and throws; an agent reads the same rows grouped by name, with their findings, through atlas_message_names (ADR-0446 §5), and publishes a message itself rather than needing one to exist",

	// atlas hub Blueprint Registry v1 (ADR-0499): this first integration is a
	// human-reviewed Console preview/download workflow. Unlike ordinary
	// application APIs, returning a raw downloaded package to an MCP agent
	// would bypass the dedicated import decision UI without adding a distinct
	// agent capability. MCP uses the existing application/import tools.
	"GET /api/v1/blueprints/connection":                               "a stream of the registry load's stations (NDJSON) for the Console to draw live; an agent lists with atlas_hub_list_releases, whose failure the operator's log explains (hub.registry_unavailable)",
	"GET /api/v1/blueprints/{id}/releases/{version}/architecture.svg": "a rendering for people to look at in the Console's atlas hub preview; atlas_hub_release_architecture returns the same facts as data",
	"GET /api/v1/blueprints/{id}/releases/{version}/diagrams":         "the package's raw BPMN files for the Console's diagram viewer; MCP never moves raw package content (ADR-0499 amendment d), and atlas_hub_release_architecture returns what the models fix as data",
	"GET /api/v1/blueprints/{id}/releases/{version}/package":          "binary download for an explicitly reviewed Console import; an agent installs through atlas_hub_import_release, which the server feeds the verified bytes, so MCP never moves raw package bytes",

	// Repository: package management, an admin/UI concern.
	"GET /api/v1/repository/packages":               "repository management is a UI concern",
	"GET /api/v1/repository/packages/{id}":          "repository management is a UI concern",
	"POST /api/v1/repository/packages/{id}/install": "repository management is a UI concern",
	"GET /api/v1/repository/installed":              "repository management is a UI concern",
	"DELETE /api/v1/repository/installed/{id}":      "repository management is a UI concern",

	// Peer deploy tokens and bundle import (ADR-0129): issuing a machine credential
	// is credential storage (admin-gated, same category as secrets), and the import
	// endpoint is a server-to-server transport authenticated by a deploy token — an
	// MCP agent publishes through atlas_publish_application, never by hand-posting a
	// bundle. Exposing either as a tool would hand an agent a capability the ADR
	// deliberately scoped to peers and admins.
	"POST /api/v1/deploy-tokens":        "issuing a peer credential is admin-only credential management, not an agent action",
	"GET /api/v1/deploy-tokens":         "credential listing is admin-only, not an agent action",
	"DELETE /api/v1/deploy-tokens/{id}": "credential revocation is admin-only, not an agent action",
	"POST /api/v1/applications/import":  "server-to-server bundle transport authenticated by a deploy token; agents publish via atlas_publish_application",

	// API tokens (ADR-0194): the same category one step wider. These
	// mint the credential a worker, a CI job or a remote MCP adapter authenticates
	// with, so a tool for them would let an agent issue itself a credential that
	// outlives the session it was asked in — the one capability a per-request
	// identity is designed not to have (ADR-0196).
	"POST /api/v1/api-tokens":        "minting a machine credential is admin-only credential management, not an agent action",
	"GET /api/v1/api-tokens":         "credential listing is admin-only, not an agent action",
	"DELETE /api/v1/api-tokens/{id}": "credential revocation is admin-only, not an agent action",

	// The OAuth authorization server (ADR-0200): the same category again, and here
	// the reason is sharper than "admin-only". These endpoints are how a *person*
	// decides which application may act as them, and how that decision is undone.
	// An agent reaching them over MCP would be an application granting itself the
	// standing to act as somebody — the exact thing the consent screen exists to put
	// in front of a human. The two read-only ones are omitted with it: a listing of
	// who approved what is an operator's view, and the consent context is a screen's
	// backing call, not a capability.
	"POST /api/v1/oauth-clients":                    "registering an application that may ask for access is admin-only, not an agent action",
	"GET /api/v1/oauth-clients":                     "client listing is admin-only, not an agent action",
	"DELETE /api/v1/oauth-clients/{id}":             "removing a client and its grants is admin-only, not an agent action",
	"GET /api/v1/oauth-grants":                      "who approved which application is an operator's view, not an agent capability",
	"DELETE /api/v1/oauth-grants/{id}":              "withdrawing a person's approval is theirs or an administrator's to do",
	"GET /api/v1/oauth/authorize-context":           "backs the consent screen in a browser; nothing for an agent to call",
	"GET /api/v1/connected-systems":                 "which systems an administrator connected, and what they reach, is credential administration, not an agent capability",
	"PUT /api/v1/connected-systems/{id}/preconsent": "changing whom a connected system may connect without asking is an administrator's decision about credentials",
	"DELETE /api/v1/connected-systems/{id}":         "disconnecting a system and its people's grants is admin-only credential management, not an agent action",
	"GET /api/v1/me/connected-systems":              "a person's connected systems and their consent: theirs to manage, not an agent's",
	"POST /api/v1/me/connected-systems/withdraw":    "withdrawing and declining is a person's consent decision; an agent must never make one",
	"POST /api/v1/oauth/authorize":                  "a person's consent decision, made on a screen — an agent must never record one",
	// Worker ownership (ADR-0205). Who may reach a worker's configuration is a
	// person's decision about their own thing, made on a screen by whoever owns it.
	// An agent acting as them could make it, which is the argument for exposing it —
	// and is exactly why it is not: a share is not undone by noticing it later.
	"PUT /api/v1/connectors/{id}/members/{principalId}":    "sharing a worker is the owner's decision, not an agent action",
	"DELETE /api/v1/connectors/{id}/members/{principalId}": "withdrawing somebody's access is the owner's decision, not an agent action",
	"PUT /api/v1/connectors/{id}/visibility":               "sealing or opening a worker is the owner's decision, not an agent action",
	"PUT /api/v1/connectors/{id}/owner/{userId}":           "handing a worker to somebody else is the owner's decision, not an agent action",

	// Deployment targets and promotion (ADR-0129, sending side): a target names
	// another server and the credential to reach it — admin config in the same
	// category as workers. Promotion ships work to a *different* engine, often a
	// production one; that is an operator's decision with consequences outside this
	// server, not a step an agent drives while building a scenario. An agent
	// publishes locally via atlas_publish_application and stops there.
	"POST /api/v1/targets":                                      "peer target configuration is admin config, not an agent action",
	"GET /api/v1/targets":                                       "peer target configuration is admin config, not an agent action",
	"DELETE /api/v1/targets/{id}":                               "peer target configuration is admin config, not an agent action",
	"POST /api/v1/applications/{id}/releases/{version}/promote": "shipping a release to another server is an operator decision with off-server consequences, not an agent action",
	"GET /api/v1/applications/{id}/targets":                     "per-peer status of admin-configured targets; an agent reads this server's own state via atlas_application_deployments",

	// The constants this installation holds — an application's and its own (ADR-0453,
	// ADR-0456): what every new instance reading them takes here.
	// Per-installation operator config in the category ADR-0105 kept read-only on MCP — an
	// agent reads them with atlas_application_constants and atlas_server_constants to
	// explain a refused start, and an administrator sets them.
	"PUT /api/v1/applications/{id}/constants":         "setting an application's per-installation constants is an administrator's decision, not an agent action; an agent reads them via atlas_application_constants",
	"POST /api/v1/applications/{id}/constants/import": "the constants half of atlas import: it sets per-installation values when an administrator runs it, which is that administrator's decision, not an agent action; an agent reads the constants via atlas_application_constants",
	"PUT /api/v1/server/constants":                    "setting the installation's constants is an administrator's decision, not an agent action; an agent reads them via atlas_server_constants",

	// Source-tree export/import (ADR-0134): a gzip-tar file transfer of an
	// application's whole working set, in the same category as backup/restore. An
	// agent authors through the granular tools it already has (atlas_save_draft,
	// atlas_save_form, atlas_register_decision), where each change is one legible
	// step; handing it an archive that silently rewrites every artifact of an
	// application at once is neither reviewable nor something an agent needs.
	"GET /api/v1/applications/{id}/source":                                    "bulk source-tree download; an agent reads artifacts individually via atlas_get_draft_xml / atlas_get_form",
	"GET /api/v1/applications/{id}/releases/{version}/architecture.svg":       "a rendering for people to look at; atlas_release_architecture returns the same facts as data",
	"GET /api/v1/applications/{id}/releases/{version}/architecture.xml":       "a document for architecture tools; atlas_release_architecture returns the same facts as data",
	"GET /api/v1/applications/{id}/releases/{version}/mesh":                   "the release lens's graph for Panorama's starmap, in the landscape mesh's still-moving shape; atlas_release_architecture returns the same facts as data",
	"GET /api/v1/applications/{id}/releases/{version}/architecture.embed.svg": "a rendering for a page outside Atlas, read with a diagrams token; atlas_release_architecture returns the facts as data",
	"GET /api/v1/architectures":                                               "the list a wiki picks a sketch from, read with a diagrams token; an agent finds releases through atlas_application_releases",
	"POST /api/v1/applications/source":                                        "bulk source-tree upload that rewrites a whole application; an agent authors via atlas_save_draft / atlas_save_form",
	"GET /api/v1/applications/{id}/needs":                                     "the list the Console's source download names before it downloads; an agent reads the same facts through atlas_application_constants, atlas_server_constants and atlas_workers",
	"GET /api/v1/applications/{id}/package":                                   "bulk package download, the source tree and its shop in one archive; an agent reads the application through the source tools and a catalogue through atlas_export_catalog",
	"GET /api/v1/applications/packages":                                       "bulk download of several applications and their shop in one archive; an agent reads each application through the source tools and a catalogue through atlas_export_catalog",
	"GET /api/v1/configured-workers/export":                                   "part of a package download, like the application package it rides in; an agent reads a Worker's configuration through the Worker routes it is allowed",
	"POST /api/v1/configured-workers/import":                                  "creates and rewrites the installation's Workers from a file: an operator's act during a package import, not an agent's",
	"GET /api/v1/catalogs/import/mappings":                                    "the installation's table of names a person keeps for package imports; an agent imports a catalogue document with its own ids through atlas_import_catalog and needs no translation",
	"POST /api/v1/catalogs/import/mappings":                                   "deciding which group or person here a package's name means is a person's decision, made in the Console's import or its table, not an agent action",
	"DELETE /api/v1/catalogs/import/mappings":                                 "editing the installation's table of names is a person's decision, made in the Console, not an agent action",
	"POST /api/v1/catalogs/import/answers":                                    "the Console's half of installing a package: it answers the package's questions from the directory so a person can import the filled catalogue; an agent imports a catalogue document with its own ids through atlas_import_catalog",

	// Process documentation (ADR-0138): the document is *produced in the browser*,
	// where bpmn-js holds the authoritative picture — an agent has no rendered
	// diagram to publish, so the create route is not a capability it can exercise.
	// The reads are of the produced artifact rather than of the model: an agent
	// that wants to know what a process does reads the model itself via
	// atlas_get_draft_xml / atlas_get_process_xml. Sharing is a publication
	// decision — it puts a process in front of an audience outside Atlas — and
	// belongs to the human making it.
	"POST /api/v1/processes/{processId}/documentation":       "the document is rendered in the browser; an agent has no diagram raster to publish",
	"GET /api/v1/processes/{processId}/documentation":        "history of a published artifact; an agent reads the model itself via atlas_get_process_xml",
	"GET /api/v1/documentation/{id}":                         "a published artifact's record; an agent reads the model itself via atlas_get_process_xml",
	"GET /api/v1/documentation/{id}/pdf":                     "binary document download is not an agent capability",
	"POST /api/v1/documentation/{id}/share":                  "publishing a process to an audience outside Atlas is a human decision, not an agent action",
	"DELETE /api/v1/documentation/{id}/share":                "revoking a publication is a human decision, not an agent action",
	"DELETE /api/v1/documentation/{id}":                      "pruning published history is a human decision, not an agent action",
	"POST /api/v1/processes/{processId}/documentation/prune": "retention over published history is a human decision, not an agent action",

	// Decision documentation is the same design for a second artifact kind
	// (ADR-0324), and omitted for the same reasons: the
	// document is rendered in the browser from dmn-js's own picture, and publishing
	// or revoking one is a human decision. An agent reads the decision itself with
	// atlas_get_decision_model and can check it with atlas_try_decision.
	"POST /api/v1/decisions/{decisionId}/documentation":       "the document is rendered in the browser; an agent has no requirements-graph raster to publish",
	"GET /api/v1/decisions/{decisionId}/documentation":        "history of a published artifact; an agent reads the model itself via atlas_get_decision_model",
	"POST /api/v1/decisions/{decisionId}/documentation/prune": "retention over published history is a human decision, not an agent action",
	"GET /api/v1/decision-docs/{id}":                          "a published artifact's record; an agent reads the model itself via atlas_get_decision_model",
	"GET /api/v1/decision-docs/{id}/pdf":                      "binary document download is not an agent capability",
	"POST /api/v1/decision-docs/{id}/share":                   "publishing a decision to an audience outside Atlas is a human decision, not an agent action",
	"DELETE /api/v1/decision-docs/{id}/share":                 "revoking a publication is a human decision, not an agent action",
	"DELETE /api/v1/decision-docs/{id}":                       "pruning published history is a human decision, not an agent action",

	// Artifact id availability (ADR-0222): a keystroke-level
	// probe that colours the Modeler's ID field while it is being typed. An agent
	// does not type; it saves, and the save itself is the authority — it refuses a
	// colliding id with a 409 that names what is in the way. Exposing the probe would
	// only invite an agent to ask first and then race the answer.
	"GET /api/v1/drafts/{id}/availability": "a live check for a field being typed; an agent learns the same thing from the save's 409",
	"GET /api/v1/forms/{id}/availability":  "a live check for a field being typed; an agent learns the same thing from the save's 409",
	// A person's directory search inside a task form, keystroke by keystroke and rate
	// limited per person (ADR-0473). An agent completing the
	// task submits the entry's id, and completion checks it against the directory the
	// same way it checks a person's — so the agent loses nothing it needs, and the
	// directory behind a Worker's credential is not made browsable by a tool.
	"POST /api/v1/tasks/{key}/form-data/{field}/query":      "a person's interactive directory search inside a task form; an agent submits the id and completion verifies it",
	"GET /api/v1/form-data/sources":                         "the form editor's picker feed for a directory field; an agent authors the form's atlasDataSource and the save checks it",
	"GET /api/v1/form-data/decisions":                       "the form editor's picker feed for a field whose options come from a decision; an agent lists decisions with atlas_deployed_decisions and authors the form's atlasDecision, which the save checks",
	"POST /api/v1/form-data/decisions/{decisionId}/options": "the form editor's preview of a decision against an author's inputs; an agent evaluates a model with atlas_try_decision",
	"POST /api/v1/forms/{id}/fields/{field}/options":        "what a rendered form asks for a field as a person chooses in the fields it is bound to; an agent reads the form and the deployed model, and completion checks the submitted value",
	"POST /api/v1/forms/{id}/fields/{field}/availability":   "what a rendered form asks while a person types a name; it needs a signed-in person, and the provisioning process an agent starts checks the name again",

	// Decision drafts (ADR-0321): the Modeler's holding place for a
	// decision an author has not finished. Its whole purpose is that nothing else
	// resolves it — not the picker, not a publish — so a tool over it would let an
	// agent write something no other tool can read. An agent that authors a decision
	// writes the model, which is what atlas_upload_decision_model already does.
	"POST /api/v1/dmn-drafts":         "a Modeler holding place nothing resolves; an agent writes the model with atlas_upload_decision_model",
	"GET /api/v1/dmn-drafts":          "a Modeler holding place nothing resolves; an agent reads decisions with atlas_list_decision_refs",
	"GET /api/v1/dmn-drafts/{id}/xml": "a Modeler holding place nothing resolves; an agent reads the model with atlas_get_decision_model",
	"DELETE /api/v1/dmn-drafts/{id}":  "discards Modeler work in progress an agent never wrote",

	// Secrets: credential storage; an agent must never read or write it.
	"GET /api/v1/content-sources":             "content-source configuration names a credential and is admin config",
	"POST /api/v1/content-sources":            "content-source configuration names a credential and is admin config",
	"GET /api/v1/content-sources/{id}":        "content-source configuration names a credential and is admin config",
	"PUT /api/v1/content-sources/{id}":        "content-source configuration names a credential and is admin config",
	"DELETE /api/v1/content-sources/{id}":     "content-source configuration names a credential and is admin config",
	"POST /api/v1/content-sources/{id}/check": "content-source configuration names a credential and is admin config",
	"GET /api/v1/secrets":                     "credential storage is not an agent capability",
	"PUT /api/v1/secrets/{name}":              "credential storage is not an agent capability",
	"DELETE /api/v1/secrets/{name}":           "credential storage is not an agent capability",

	// Personal-data erasure (ADR-0314): the most irreversible operation the API has, and
	// the one furthest from an agent's business. Destroying a data subject's key makes
	// every copy of their data unreadable everywhere, with no restore, on the strength of
	// a legal request a person received and has to answer for; an agent one call away
	// from it is a hazard no convenience pays for. The listing is omitted with it because
	// it enumerates identified people and serves the same operator task.
	"GET /api/v1/personal-data":              "enumerating data subjects is an operator's task, not an agent capability",
	"DELETE /api/v1/personal-data/{subject}": "erasing a person's data is irreversible and answers a legal request; it stays with a human operator",

	// UI theme: org-wide branding config for the Console, an admin/UI concern.
	"GET /api/v1/settings/theme":    "UI branding is a Console concern, not an agent action",
	"PUT /api/v1/settings/theme":    "UI branding is a Console concern, not an agent action",
	"DELETE /api/v1/settings/theme": "UI branding is a Console concern, not an agent action",

	// UI logo (ADR-0148): org-wide branding image for the Console, an admin/UI concern.
	"GET /api/v1/settings/logo":    "UI branding is a Console concern, not an agent action",
	"PUT /api/v1/settings/logo":    "UI branding is a Console concern, not an agent action",
	"DELETE /api/v1/settings/logo": "UI branding is a Console concern, not an agent action",

	// The Active Directory mockup switch (ADR-0181/ADR-0193).
	// The write decides whether this instance writes to a real directory — an
	// operator's call about their forest, not an agent's. The state is not hidden
	// from an agent either way: a mocked worker says so in the log atlas_workers
	// returns, which is where it is worth reading anyway, next to what it did.
	// The confirmation horizon is read out of every business-architecture answer that
	// applies it, so an agent never needs to ask for it separately; and widening it is
	// how somebody silences the freshness check, which is an operator's decision to make
	// deliberately rather than a tool an agent can reach for when a report annoys it.
	"GET /api/v1/settings/confirmation": "every gap report and coverage read already carries the horizon it applied",
	"PUT /api/v1/settings/confirmation": "widening the horizon silences the freshness check; that is an operator decision, not an agent action",

	"GET /api/v1/settings/ad-mock": "the AD mockup switch is a Console concern; its state shows in atlas_workers",
	"PUT /api/v1/settings/ad-mock": "whether this instance writes to a real directory is an operator decision, not an agent action",

	// The database mockup switch (ADR-0221), which is the AD one applied to the SQL
	// worker types and omitted for the same two reasons. The write decides whether
	// every SQL task on this instance reaches a real database — an operator's call
	// about their data, and the one with the widest blast radius of any switch here.
	// The state is not hidden from an agent either way: a mocked worker says so in the
	// log atlas_workers returns, beside what it answered.
	"GET /api/v1/settings/sql-mock": "the database mockup switch is a Console concern; its state shows in atlas_workers",
	"PUT /api/v1/settings/sql-mock": "whether this instance writes to a real database is an operator decision, not an agent action",

	// Self-service registration config (ADR-0126): a login-screen/admin concern,
	// not an agent action.
	"GET /api/v1/settings/registration":    "registration config is a Console/login concern, not an agent action",
	"PUT /api/v1/settings/registration":    "registration config is a Console/login concern, not an agent action",
	"DELETE /api/v1/settings/registration": "registration config is a Console/login concern, not an agent action",

	// Auth + user administration: security surface, deliberately off-limits.
	"POST /api/v1/auth/login":            "auth flow is not an agent capability",
	"POST /api/v1/auth/logout":           "auth flow is not an agent capability",
	"GET /api/v1/auth/me":                "auth flow is not an agent capability",
	"GET /api/v1/auth/providers":         "what the login screen offers a browser; an agent holds a credential already",
	"GET /api/v1/auth/password-recovery": "whether the login screen offers \"forgot password\"; an agent holds a credential already",
	"POST /api/v1/auth/password":         "a person changes their own password in a session of their own; a tool call carries a delegated credential, which the route refuses",
	// Presence (ADR-0228). The beacon is a browser saying its own tab
	// is open, and an agent holds a token rather than a session, so there is nothing
	// for it to stamp. Reading who is signed in is account administration, and where
	// a colleague is sitting is the last thing an agent should be able to fan out.
	"POST /api/v1/auth/presence":            "a browser reporting its own tab; an agent holds no session to be present in",
	"GET /api/v1/users/presence":            "who is signed in is user administration, and not an agent capability",
	"GET /api/v1/settings/oidc-mapping":     "who the identity provider's groups make an administrator here is not an agent decision",
	"PUT /api/v1/settings/oidc-mapping":     "who the identity provider's groups make an administrator here is not an agent decision",
	"GET /api/v1/users":                     "user administration is not an agent capability",
	"GET /api/v1/principals":                "user administration is not an agent capability",
	"POST /api/v1/users":                    "user administration is not an agent capability",
	"GET /api/v1/users/{id}":                "user administration is not an agent capability",
	"PATCH /api/v1/users/{id}":              "user administration is not an agent capability",
	"POST /api/v1/users/{id}/password":      "user administration is not an agent capability",
	"POST /api/v1/users/{id}/password-link": "user administration is not an agent capability, and a password link is a credential",
	"DELETE /api/v1/users/{id}":             "user administration is not an agent capability",

	"GET /api/v1/groups":                          "group administration is not an agent capability",
	"POST /api/v1/groups":                         "group administration is not an agent capability",
	"PATCH /api/v1/groups/{id}":                   "group administration is not an agent capability",
	"DELETE /api/v1/groups/{id}":                  "group administration is not an agent capability",
	"PUT /api/v1/groups/{id}/members/{userId}":    "group administration is not an agent capability",
	"DELETE /api/v1/groups/{id}/members/{userId}": "group administration is not an agent capability",
}

// httpOperations fetches the live OpenAPI document from a running Atlas server
// and returns the set of "METHOD /pattern" operations it documents. That
// document is the API's single source of truth: TestOpenAPICoversEveryRoute
// guarantees it lists exactly the registered routes, so reading it here means
// this test tracks the real served surface without duplicating the route table.
func httpOperations(t *testing.T, atlasURL string) map[string]bool {
	t.Helper()
	resp, err := http.Get(atlasURL + "/api/v1/openapi.json")
	if err != nil {
		t.Fatalf("fetch openapi.json: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("openapi.json status = %d, want 200 (is docs enabled?)", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read openapi.json: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("decode openapi.json: %v", err)
	}
	ops := map[string]bool{}
	for pattern, methods := range doc.Paths {
		for method := range methods {
			ops[strings.ToUpper(method)+" "+pattern] = true
		}
	}
	if len(ops) == 0 {
		t.Fatal("openapi.json documented no operations")
	}
	return ops
}

// TestMCPToolSurfaceMatchesHTTPClassification is the drift guard: every HTTP
// operation is either covered by a tool or explicitly omitted, and the two
// classification maps reference only real, non-overlapping routes.
func TestMCPToolSurfaceMatchesHTTPClassification(t *testing.T) {
	atlas := newAtlas(t)
	ops := httpOperations(t, atlas.URL)

	covered := map[string]string{} // route -> tool
	for tool, route := range mcpToolRoutes {
		if !ops[route] {
			t.Errorf("tool %q maps to %q, which is not a documented HTTP operation", tool, route)
		}
		if other, dup := covered[route]; dup {
			t.Errorf("route %q is claimed by both %q and %q", route, other, tool)
		}
		covered[route] = tool
	}

	// A route cannot be both covered and omitted.
	for route := range mcpOmittedRoutes {
		if !ops[route] {
			t.Errorf("omitted route %q is not a documented HTTP operation (stale entry?)", route)
		}
		if tool, both := covered[route]; both {
			t.Errorf("route %q is both covered by %q and listed as omitted", route, tool)
		}
	}

	// The core assertion: no unclassified operation. A new /api/v1 route lands
	// here until it is exposed as a tool or recorded as omitted.
	var unclassified []string
	for route := range ops {
		if _, isCovered := covered[route]; isCovered {
			continue
		}
		if _, isOmitted := mcpOmittedRoutes[route]; isOmitted {
			continue
		}
		unclassified = append(unclassified, route)
	}
	if len(unclassified) > 0 {
		sort.Strings(unclassified)
		t.Fatalf("%d HTTP operation(s) are neither exposed as an MCP tool nor listed as intentionally omitted:\n\t%s\n"+
			"Add a tool (and an mcpToolRoutes entry) or record the reason in mcpOmittedRoutes.",
			len(unclassified), strings.Join(unclassified, "\n\t"))
	}
}

// TestEveryAdvertisedToolHasARouteMapping ties the tool registry to the
// classification: every tool the server advertises must appear in mcpToolRoutes,
// so a new tool cannot be added without also classifying the route it proxies.
func TestEveryAdvertisedToolHasARouteMapping(t *testing.T) {
	atlas := newAtlas(t)
	listed := run(t, atlas, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if len(listed) != 1 {
		t.Fatalf("tools/list returned %d responses, want 1", len(listed))
	}

	advertised := map[string]bool{}
	for _, name := range listedToolNames(t, listed[0]) {
		advertised[name] = true
		if _, ok := mcpToolRoutes[name]; !ok {
			t.Errorf("advertised tool %q has no mcpToolRoutes entry (classify the route it proxies)", name)
		}
	}
	// Reverse: no stale mapping for a tool that is no longer advertised.
	for name := range mcpToolRoutes {
		if !advertised[name] {
			t.Errorf("mcpToolRoutes maps %q, which tools/list does not advertise (stale entry?)", name)
		}
	}
}
