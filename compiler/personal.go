package compiler

import (
	"fmt"
	"sort"
	"strings"

	"github.com/pblumer/atlas/expr"
)

// The deploy-time refusal ADR-0314 rests on.
//
// A variable declared personal is enciphered under its subject's data key before it ever
// becomes a command, so what the engine holds is bytes. Ciphertext cannot be compared,
// matched or routed on — so an expression reading one would either fail at runtime or, far
// worse, succeed against the bytes and route on them. Neither is a thing to discover in
// production.
//
// The record puts the check here for a reason worth restating: the compiler holds both the
// declaration and every compiled expression, so this is decidable at deploy time (I5). The
// alternative is what the ISDS recommendation R-06 already is — a rule that relies on a
// modeller remembering — and that is the stated reason R-06 is amber.
//
// The rule's boundary is not a matter of taste. It is *who evaluates the expression*:
//
//   - the engine, during command processing → refused, because the value is ciphertext there;
//   - a connector worker → outside the rule, because that is the edge where ADR-0314
//     permits plaintext, and where it sends a transform that must combine personal values.
//
// Which side each expression falls on was read out of the code rather than assumed: see
// engineEvaluatedExpressions and workerEvaluatedExpressions below.

// engineEvaluatedExpressions are the compiled expressions the *engine* evaluates, during
// command processing. Each one is checked against the personal-variable declaration,
// because at that point a declared value is ciphertext and ciphertext cannot be compared,
// matched or routed on.
//
// The set is not a judgement call: it is what the type walk in personal_visitor_test.go
// finds, minus what a worker evaluates. That test fails if a path appears in neither list,
// so a new expression kind cannot slip past the rule.
var engineEvaluatedExpressions = map[string]bool{
	"adHocs.CompletionCondition":             true,
	"adHocs.ResultElement":                   true,
	"boundaryEventDets.Condition":            true,
	"boundaryEventDets.CorrelationKey":       true,
	"boundaryEventDets.Schedule.Expr":        true,
	"businessRuleTasks.InputMappings.Source": true,
	"conditionals.Condition":                 true,
	"conditionalStarts.Condition":            true,
	"complexGateways.Activation":             true,
	"dataInAssocs.Value":                     true,
	"dataOutAssocs.Writes.Value":             true,
	"eventSubProcesses.Condition":            true,
	"eventSubProcesses.CorrelationKey":       true,
	"eventSubProcesses.Schedule.Expr":        true,
	"flows.Condition":                        true,
	"ioInputs.Source":                        true,
	"ioOutputs.Source":                       true,
	"messageCatches.CorrelationKey":          true,
	"messageStarts.CorrelationKey":           true,
	"messageThrows.CorrelationKey":           true,
	"mockupTasks.Expr":                       true,
	"multiInstances.Cardinality":             true,
	"multiInstances.CompletionCondition":     true,
	"multiInstances.InputCollection":         true,
	"multiInstances.LoopCondition":           true,
	"multiInstances.OutputElement":           true,
	"receiveTasks.CorrelationKey":            true,
	"scriptTasks.Expr":                       true,
	"timerCatches.Schedule.Expr":             true,
	"timerStarts.Schedule.Expr":              true,
	"userTasks.AssigneeExpr":                 true,
	"userTasks.CandidateGroupsExpr":          true,
}

// workerEvaluatedExpressions are evaluated in a connector worker rather than by the
// engine, and are therefore outside the rule — deliberately, not by omission.
//
// This is the boundary ADR-0314 draws and it falls exactly here: "Out at the edge — the
// job payload handed to a worker after fsync... Deciphering happens in the post-commit
// phase and in handlers, where reading a key is permitted." A worker expression is that
// edge. It is also where the record sends a transform that has to combine personal values:
// "belong in the worker that needs the result (ADR-0047), where the plaintext exists for
// the duration of one call and is never written back in the clear."
//
// Every one of these is a ConnectorTaskDetail field, and none of them is evaluated in
// engine/: the evaluation sites are connector/rest/worker.go:95, connector/mail/worker.go:89,
// connector/ldap/worker.go:190, connector/ad/worker.go (resolveValue, and evalEntry for the
// inline attributes), connector/jira/worker.go:82,
// connector/discord/offload.go:141, connector/s3/offload.go:155,
// connector/exchange/offload.go:100, connector/teamsphone/offload.go (resolveValue),
// connector/googlecontacts/offload.go, connector/carddav/offload.go, connector/calendar/resolve.go and
// connector/wikiwikibangbang/offload.go (Resolve and resolveValue) and
// connector/agent/aitask.go:133, each over the scope variables handed to that call.
//
// THE EXEMPTION IS CONDITIONAL, and the condition is the next step's to satisfy: it holds
// only while the values a worker binds are deciphered before it binds them. If the
// enciphering step lands without deciphering at that point, every entry here becomes a
// worker evaluating FEEL over ciphertext — and this comment is where to come back to.
var workerEvaluatedExpressions = map[string]string{
	// A mail task's passwordFor names the account whose password link it carries
	// (ADR-0526). It is resolved beside the mail's recipients,
	// in connector/mail/offload.go (Resolve), over the scope variables handed to that call.
	"passwordFor.Expr":                        "evaluated where the mail task is resolved (connector/mail/offload.go, Resolve), beside its recipients — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AdAttributes.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AdBaseDN.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AdBindDN.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AdDN.Expr":                "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AdFilter.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AdMemberDN.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AdNewDN.Expr":             "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AdNewPassword.Expr":       "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AdURL.Expr":               "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AgentPrompt.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.Bcc.Expr":                 "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.Body.Expr":                "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.BodyHTML.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.Cc.Expr":                  "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.DiscordAfter.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.DiscordChannel.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.DiscordContent.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.DiscordFields.Val.Expr":   "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.DiscordMessage.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.DiscordName.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.EntraAttributes.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.EntraConnector.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.EntraDeltaLink.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.EntraFilter.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.EntraGroupID.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.EntraNewPassword.Expr":    "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.EntraSearch.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.EntraUserID.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.Fields.Val.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.From.Expr":                "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.Headers.Val.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraAssignee.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraComment.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraDescription.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraFields.Val.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraIssue.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraIssueType.Expr":       "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraJQL.Expr":             "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraProject.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraQuery.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraSummary.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.JiraTransition.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.LdapBaseDN.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.LdapBindDN.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.LdapDN.Expr":              "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.LdapFilter.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.LdapNewPassword.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.LdapURL.Expr":             "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.List.Expr":                "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.MailAttachment.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.MailBucket.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.MailDestination.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.MailFolder.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.MailKey.Expr":             "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.MailMessage.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.MailSubject.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.Query.Val.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.RemedyFields.Val.Expr":    "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.RemedyForm.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3Bucket.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3Content.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3ContentType.Expr":       "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3Delimiter.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3Key.Expr":               "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3Metadata.Val.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3Prefix.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3SourceBucket.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3SourceKey.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.S3StartAfter.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ScimBaseURL.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ScimFilter.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ScimResource.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ScimResourceID.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ScrapeSelector.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SharePointContent.Expr":   "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SharePointFilter.Expr":    "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SharePointItemID.Expr":    "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SharePointPageToken.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SharePointPath.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SharePointQuotaGB.Expr":   "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SharePointWarnPct.Expr":   "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SharePointSelect.Expr":    "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SheetsFolder.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SheetsID.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SheetsRange.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SheetsTab.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SheetsTitle.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SheetsValues.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ShopOrder.Expr":           "evaluated in the server's shop command task (api/shopcommand.go), a connector edge like the user task's, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ShopPosition.Expr":        "evaluated in the server's shop command task (api/shopcommand.go), a connector edge like the user task's, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ShopRecipient.Expr":       "evaluated in the server's shop order and command tasks (api/shopcommand.go), a connector edge like the user task's, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ShopAnswers.Expr":         "evaluated in the server's shop order task (api/shopcommand.go), a connector edge like the user task's, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.Site.Expr":                "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SoapAction.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SoapBody.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.SoapEndpoint.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.To.Expr":                  "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.Url.Expr":                 "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.UserDisplayName.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.UserEmail.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.UserName.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.UserPassword.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.UserRoles.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",

	// The Exchange Worker's (ADR-0462), in a block of their own so the
	// table above keeps its alignment.
	"connectorTasks.ExchangeConnector.Expr":  "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.ExchangeParameters.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",

	"connectorTasks.SharePointServerParameters.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",

	// Teams Phone's values are one list keyed by attribute name rather than a field per
	// attribute, so one path covers every value its operations take.
	"connectorTasks.TeamsPhoneArgs.Val.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",

	// The Google Contacts Worker's (ADR-0476).
	"connectorTasks.GoogleContactsConnector.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.GoogleContactsContactID.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.GoogleContactsQuery.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.GoogleContactsField.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.GoogleContactsGroup.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.GoogleContactsContact.Expr":   "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",

	// The CardDAV Worker's (ADR-0490).
	"connectorTasks.CardDAVConnector.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.CardDAVContactID.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.CardDAVQuery.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.CardDAVField.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.CardDAVGroup.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.CardDAVContact.Expr":   "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",

	// The calendar Worker's (ADR-0552).
	"connectorTasks.CalendarConnector.Expr":    "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.CalendarInput.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AtlasReportConnector.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.AtlasReportInput.Expr":     "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.McpConnector.Expr":         "evaluated where the MCP task is resolved for a worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.McpInput.Expr":             "evaluated where the MCP task is resolved for a worker, not by the engine — the edge where ADR-0314 permits plaintext",

	// The wikiwikibangbang Worker's (ADR-0498).
	"connectorTasks.WikiConnector.Expr":       "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiItem.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiSpace.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiItemType.Expr":        "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiParent.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiTitle.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiProperties.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiMatchField.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiLabels.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiText.Expr":            "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiBlocks.Expr":          "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiTransition.Expr":      "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiComment.Expr":         "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiQuery.Expr":           "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",
	"connectorTasks.WikiImportConnector.Expr": "evaluated in a connector worker, not by the engine — the edge where ADR-0314 permits plaintext",

	// A mail template's FEEL (ADR-0487): rendered by the mail worker in
	// connector/mail/offload.go (Resolve), over the same scope as the fields beside it.
	"connectorTasks.MailSubjectTmpl.nodes.expr": "a mail template, rendered in a connector worker — the same edge as MailSubject",
	"connectorTasks.BodyTmpl.nodes.expr":        "a mail template, rendered in a connector worker — the same edge as Body",
	"connectorTasks.BodyHTMLTmpl.nodes.expr":    "a mail template, rendered in a connector worker — the same edge as BodyHTML",
}

// expressionKindByPath names each engine-evaluated path in the modeller's vocabulary, so
// the refusal can say which expression it found rather than only which variable. Kept as a
// map keyed by the same path strings as the list above, which is what lets
// personal_visitor_test.go check that expressionSites actually reads every path the rule
// claims to cover — a list of paths with no reader would pass every other check and refuse
// nothing.
var expressionKindByPath = map[string]string{
	"adHocs.CompletionCondition":             "ad-hoc completion condition",
	"adHocs.ResultElement":                   "ad-hoc result element",
	"boundaryEventDets.Condition":            "boundary event condition",
	"boundaryEventDets.CorrelationKey":       "boundary event correlation key",
	"boundaryEventDets.Schedule.Expr":        "boundary timer schedule",
	"businessRuleTasks.InputMappings.Source": "decision input mapping",
	"conditionals.Condition":                 "conditional event condition",
	"conditionalStarts.Condition":            "conditional start condition",
	"complexGateways.Activation":             "complex gateway activation condition",
	"dataInAssocs.Value":                     "data input association",
	"dataOutAssocs.Writes.Value":             "data output association",
	"eventSubProcesses.Condition":            "event subprocess condition",
	"eventSubProcesses.CorrelationKey":       "event subprocess correlation key",
	"eventSubProcesses.Schedule.Expr":        "event subprocess timer schedule",
	"flows.Condition":                        "sequence flow condition",
	"ioInputs.Source":                        "input mapping",
	"ioOutputs.Source":                       "output mapping",
	"messageCatches.CorrelationKey":          "message catch correlation key",
	"messageStarts.CorrelationKey":           "message start correlation key",
	"messageThrows.CorrelationKey":           "message throw correlation key",
	"mockupTasks.Expr":                       "mockup task",
	"multiInstances.Cardinality":             "multi-instance cardinality",
	"multiInstances.CompletionCondition":     "multi-instance completion condition",
	"multiInstances.InputCollection":         "multi-instance input collection",
	"multiInstances.LoopCondition":           "loop condition",
	"multiInstances.OutputElement":           "multi-instance output element",
	"receiveTasks.CorrelationKey":            "receive task correlation key",
	"scriptTasks.Expr":                       "script task",
	"timerCatches.Schedule.Expr":             "timer schedule",
	"timerStarts.Schedule.Expr":              "timer start schedule",
	"userTasks.AssigneeExpr":                 "user task assignee expression",
	"userTasks.CandidateGroupsExpr":          "user task candidate groups expression",
}

// expressionSite is one compiled expression and what to call it when refusing. There is
// deliberately no element id: not one of the compiled detail types carrying an expression
// holds a node reference, so naming the element would mean a different index-to-node
// mapping per detail type. The expression's own source text is exact and greppable, which
// is what a modeller needs to find it.
type expressionSite struct {
	path string // the field path, so the coverage test can check this reads every one
	e    *expr.Compiled
}

// unbindPersonalFilterNames keeps a declared personal variable out of a filter that
// only names it there. Inside a filter a name may as well be a key of the elements
// (people[vorname != null]), and before CompileAuto bound such names that is all it
// ever read; binding the variable now would hand the filter ciphertext wherever an
// element lacks the key — the comparison against bytes the rule below exists to
// prevent. So such a name stays unbound: the element's key, or null, as before, and
// the expression deploys as it did. A personal name read outside a filter is
// untouched and still refused below.
//
// Only the engine-evaluated sites are touched: a worker evaluates its expressions
// where the plaintext exists, so there the variable stays bound.
func (p *CompiledProcess) unbindPersonalFilterNames() {
	if len(p.personalSet) == 0 {
		return
	}
	personal := func(name string) bool {
		_, ok := p.personalSet[name]
		return ok
	}
	for _, site := range p.expressionSites() {
		if site.e != nil {
			site.e.UnbindFilterOnly(personal)
		}
	}
}

// refuseExpressionsReadingPersonalData is called by Build on the assembled process. It
// returns nil when nothing is declared, which is every process that has not opted in — the
// rule cannot break an existing model that says nothing.
func (p *CompiledProcess) refuseExpressionsReadingPersonalData() error {
	if len(p.personalSet) == 0 {
		return nil
	}
	for _, site := range p.expressionSites() {
		if site.e == nil {
			continue
		}
		var hits []string
		for _, in := range site.e.Inputs() {
			if _, ok := p.personalSet[in]; ok {
				hits = append(hits, in)
			}
		}
		if len(hits) == 0 {
			continue
		}
		sort.Strings(hits)
		kind := expressionKindByPath[site.path]
		if kind == "" {
			kind = site.path
		}
		// No article before %s: the kinds start with both vowels and consonants ("output
		// mapping", "input mapping"), and "a output mapping" in a deploy error is the kind
		// of sloppiness that makes a reader trust the rest of the message less.
		hint := ""
		if site.path == "ioOutputs.Source" {
			// The one shape that may read a personal variable: handing it out unchanged.
			hint = ". To hand a personal value out of a subprocess, map it to its own name unchanged " +
				"(source \"=" + hits[0] + "\", target \"" + hits[0] + "\"); renaming it is not possible, because the " +
				"sealed value is bound to its name"
		}
		return fmt.Errorf(
			"compiler: %s reads personal variable(s) %v: %q — a variable declared personal is enciphered "+
				"before the engine sees it, so it cannot be compared, matched or routed on. Move the transform into "+
				"the worker that needs the result, where the plaintext exists for one call (ADR-0314, ADR-0047)%s",
			kind, hits, site.e.Source(), hint)
	}
	return nil
}

// markPersonalPassThroughs finds the output mappings that hand a declared personal value
// out under its own name and marks them Verbatim, so the engine copies the sealed record
// instead of evaluating an expression over it.
//
// This is the one write of a declared variable the engine may perform, and it is not an
// exception to the rule below so much as the case the rule never meant: the engine
// computes nothing. A sealed value is bound to its data subject and its variable name
// (the AEAD's additional data, api/vault/personal.go), not to a scope, so the identical
// bytes under the identical name open exactly where the original opens and die with the
// same erased key — the same copy a call activity propagating its child's variables, a
// fork or a migration already makes. Renaming is not a pass-through: the envelope would no
// longer open under the new name, and the engine cannot re-seal it.
//
// It is what lets a wizard hand out the personal answers its screens collected
// (ADR-0449), whose only way out of the subprocess is its output mappings.
func (p *CompiledProcess) markPersonalPassThroughs() {
	if len(p.personalSet) == 0 {
		return
	}
	for i := range p.ioOutputs {
		m := &p.ioOutputs[i]
		if name := p.Intern(m.Target); p.IsPersonal(name) && passesThrough(m.Source, name) {
			m.Verbatim = true
		}
	}
}

// passesThrough reports whether e is nothing but a reference to the variable name.
func passesThrough(e *expr.Compiled, name string) bool {
	if e == nil {
		return false
	}
	in := e.Inputs()
	return len(in) == 1 && in[0] == name && strings.TrimSpace(e.Source()) == name
}

// refuseEngineWritesToPersonalData is the other direction of the same rule, and it exists
// because enciphering happens at an edge and the engine has no key.
//
// A declared variable may be *written* — that is how a name gets into an instance at all —
// but only by something that can seal it: a form submission, a worker's result, an
// operator's write. An engine-evaluated expression cannot. An output mapping computing a
// value into a declared variable would write it readable, in the log, permanently
// un-erasable, while the declaration promised the opposite.
//
// So the writes the engine performs itself are refused here, where it is decidable (I5),
// rather than left to park as an incident at runtime. The runtime check stays as the
// backstop for the paths no deploy can see — a message payload correlating into an
// instance — and it is also what covers any write target this list misses, which is worth
// saying plainly: unlike the expression sites, a write target is an interned index
// indistinguishable by reflection from any other int32, so there is no completeness guard
// for this half beyond reading it.
func (p *CompiledProcess) refuseEngineWritesToPersonalData() error {
	if len(p.personalSet) == 0 {
		return nil
	}
	refuse := func(kind, name string) error {
		if name == "" || !p.IsPersonal(name) {
			return nil
		}
		return fmt.Errorf(
			"compiler: %s writes personal variable %q — the engine cannot encipher a value, because it holds no key, "+
				"so a value it computes into a declared variable would be stored in the clear and could never be erased. "+
				"A personal value may only be written by something that seals it: a form, a worker's result, or an "+
				"operator. Have the worker that produces it return it under that name, or, to hand it out of a "+
				"subprocess, map it to its own name unchanged (source \"=%s\") (ADR-0314, ADR-0047)",
			kind, name, name)
	}
	for i := range p.ioInputs {
		if err := refuse("input mapping", p.Intern(p.ioInputs[i].Target)); err != nil {
			return err
		}
	}
	for i := range p.ioOutputs {
		if p.ioOutputs[i].Verbatim {
			continue // the sealed value moves under its own name; the engine computes nothing
		}
		if err := refuse("output mapping", p.Intern(p.ioOutputs[i].Target)); err != nil {
			return err
		}
	}
	for i := range p.scriptTasks {
		if err := refuse("script task result variable", p.scriptTasks[i].ResultVar); err != nil {
			return err
		}
	}
	for i := range p.multiInstances {
		if err := refuse("multi-instance output collection", p.Intern(p.multiInstances[i].OutputCollection)); err != nil {
			return err
		}
		if err := refuse("multi-instance element variable", p.Intern(p.multiInstances[i].InputElement)); err != nil {
			return err
		}
	}
	return nil
}

// expressionSites lists every engine-evaluated compiled expression in the process.
//
// Written out by hand rather than found by reflection, because reading unexported fields
// generically needs `unsafe`, and this repository uses that in exactly one production file
// — a Linux sandbox, where syscalls leave no choice. A hand-written list in a compiler that
// gates deployments is the cheaper trade.
//
// What keeps it from rotting is personal_visitor_test.go, which walks the *types* reachable
// from CompiledProcess and fails when a *expr.Compiled field is accounted for by neither
// list, and again when a path the lists claim is not actually read here. That guard paid for
// itself before it was committed: a hand scan of process.go found twenty expression-carrying
// types and missed the four nested TimerSchedule.Expr fields and the six map-valued
// connector fields.
func (p *CompiledProcess) expressionSites() []expressionSite {
	var out []expressionSite
	add := func(path string, e *expr.Compiled) {
		if e != nil {
			out = append(out, expressionSite{path: path, e: e})
		}
	}

	for i := range p.flows {
		add("flows.Condition", p.flows[i].Condition)
	}
	for i := range p.scriptTasks {
		add("scriptTasks.Expr", p.scriptTasks[i].Expr)
	}
	for i := range p.mockupTasks {
		add("mockupTasks.Expr", p.mockupTasks[i].Expr)
	}
	for i := range p.ioInputs {
		add("ioInputs.Source", p.ioInputs[i].Source)
	}
	for i := range p.ioOutputs {
		if p.ioOutputs[i].Verbatim {
			continue // copied, never evaluated: see markPersonalPassThroughs
		}
		add("ioOutputs.Source", p.ioOutputs[i].Source)
	}
	for i := range p.dataInAssocs {
		add("dataInAssocs.Value", p.dataInAssocs[i].Value)
	}
	for i := range p.dataOutAssocs {
		for j := range p.dataOutAssocs[i].Writes {
			add("dataOutAssocs.Writes.Value", p.dataOutAssocs[i].Writes[j].Value)
		}
	}
	for i := range p.multiInstances {
		d := p.multiInstances[i]
		add("multiInstances.InputCollection", d.InputCollection)
		add("multiInstances.Cardinality", d.Cardinality)
		add("multiInstances.OutputElement", d.OutputElement)
		add("multiInstances.CompletionCondition", d.CompletionCondition)
		add("multiInstances.LoopCondition", d.LoopCondition)
	}
	for i := range p.userTasks {
		add("userTasks.AssigneeExpr", p.userTasks[i].AssigneeExpr)
		add("userTasks.CandidateGroupsExpr", p.userTasks[i].CandidateGroupsExpr)
	}
	for i := range p.conditionals {
		add("conditionals.Condition", p.conditionals[i].Condition)
	}
	for i := range p.conditionalStarts {
		add("conditionalStarts.Condition", p.conditionalStarts[i].Condition)
	}
	for i := range p.complexGateways {
		add("complexGateways.Activation", p.complexGateways[i].Activation)
	}
	for i := range p.adHocs {
		add("adHocs.CompletionCondition", p.adHocs[i].CompletionCondition)
		add("adHocs.ResultElement", p.adHocs[i].ResultElement)
	}
	for i := range p.businessRuleTasks {
		for j := range p.businessRuleTasks[i].InputMappings {
			add("businessRuleTasks.InputMappings.Source", p.businessRuleTasks[i].InputMappings[j].Source)
		}
	}
	for i := range p.boundaryEventDets {
		d := p.boundaryEventDets[i]
		add("boundaryEventDets.Condition", d.Condition)
		add("boundaryEventDets.CorrelationKey", d.CorrelationKey)
		add("boundaryEventDets.Schedule.Expr", d.Schedule.Expr)
	}
	for i := range p.eventSubProcesses {
		d := p.eventSubProcesses[i]
		add("eventSubProcesses.Condition", d.Condition)
		add("eventSubProcesses.CorrelationKey", d.CorrelationKey)
		add("eventSubProcesses.Schedule.Expr", d.Schedule.Expr)
	}
	for i := range p.messageCatches {
		add("messageCatches.CorrelationKey", p.messageCatches[i].CorrelationKey)
	}
	for i := range p.receiveTasks {
		add("receiveTasks.CorrelationKey", p.receiveTasks[i].CorrelationKey)
	}
	for i := range p.messageThrows {
		add("messageThrows.CorrelationKey", p.messageThrows[i].CorrelationKey)
	}
	for i := range p.messageStarts {
		add("messageStarts.CorrelationKey", p.messageStarts[i].CorrelationKey)
	}
	for i := range p.timerCatches {
		add("timerCatches.Schedule.Expr", p.timerCatches[i].Schedule.Expr)
	}
	for i := range p.timerStarts {
		add("timerStarts.Schedule.Expr", p.timerStarts[i].Schedule.Expr)
	}
	return out
}
