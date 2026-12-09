package api

// This file is the inventory of everything Atlas keeps on disk, and what a backup
// owes each of it (ADR-0282).
//
// It exists because the previous arrangement could not be kept correct. The
// backup's list of directories lived in one file and the code creating those
// directories lived in twenty others, with nothing connecting them. Adding a store
// did not fail any test, so twelve of them drifted out of the archive — including
// the vault, whose key was backed up while the encrypted secrets it opens were
// not, and the job-type table, whose numbers are what already-stored jobs mean by
// their type. The archive reported success throughout.
//
// The list is still a list. What changed is that it is now the *only* one, that
// backup and restore are derived from it rather than kept alongside it, and that a
// test boots a server and refuses any directory this file does not classify. A
// store added tomorrow cannot be merged without someone deciding what happens to
// it when the disk is gone.

// storeClass says what a backup owes a store. The classes differ in more than
// whether they are copied: they decide which archive carries them, and moving one
// between installations is a different act from restoring one after a disk failure.
type storeClass string

const (
	// classDesignTime is authoring: models, forms, projects, documentation. It is
	// what the design-time export carries, and it is meant to be moved between
	// installations, so it must never contain a secret or a credential.
	classDesignTime storeClass = "design-time"
	// classInstance is authoring and configuration that belongs to *this*
	// installation rather than travelling with an export: process documentation,
	// information models, saved playground scenarios, and the per-server call
	// resolution overrides. A whole-instance snapshot carries it; the portable
	// design-time export does not.
	//
	// The line between this and classDesignTime is a judgement, and for three of the
	// four it is arguably the wrong one — documentation and information models are
	// as much a part of a model as its forms are, and an author moving work between
	// installations would probably expect them. They are here because the reported
	// finding was that the *snapshot* omitted them, and widening the portable export
	// as a side effect of fixing that would be a change nobody asked for. The
	// registry now makes it a visible question rather than an invisible omission.
	classInstance storeClass = "instance"
	// classRuntime is the engine's own durable state — the log and what it needs to
	// come back. Losing it loses running work.
	classRuntime storeClass = "runtime"
	// classIdentity is who may do what: accounts, groups, and the settings that
	// decide access. Restoring without it leaves an installation nobody can enter.
	classIdentity storeClass = "identity"
	// classCredential is a standing permission held by a machine — API tokens,
	// deploy tokens, OAuth clients and grants. Whether a restore should carry these
	// or deliberately revoke them is a decision an operator makes; leaving them out
	// silently is not that decision.
	classCredential storeClass = "credential"
	// classSecret is material that opens other material: the vault and its key.
	// Only the protected full snapshot carries it.
	classSecret storeClass = "secret"
	// classEphemeral is derivable from what the other classes hold, so an archive
	// carrying it would only carry a stale copy. The state store is the example: it
	// is a materialization of the log.
	classEphemeral storeClass = "ephemeral"
)

// storeEntry is one thing on disk and what is owed it.
type storeEntry struct {
	// name is the directory (or file) directly under the data directory.
	name string
	// class decides which archives carry it.
	class storeClass
	// isFile marks the entries that are single files rather than directories.
	isFile bool
	// onDemand marks the ones a booted server does not create until the feature
	// behind them is used. They still have to be backed up when they are there;
	// this only says that their absence is not a missing store.
	onDemand bool
	// ownMechanism marks a store the archive carries through a path of its own
	// rather than by copying the directory whole. The checkpoint root is the case:
	// a snapshot takes the newest checkpoint that *verifies* and only that one,
	// because shipping a checkpoint nobody can check would trade a loud failure for
	// a silent one, and shipping all of them would multiply the archive by their
	// number. Classified, backed up, and not walked.
	ownMechanism bool
	// optIn marks a store a whole-instance snapshot carries only when it is asked for.
	// The document store is the case (ADR-0543): it
	// can be many times the size of everything else, and not every installation needs
	// its documents back from a snapshot — some keep them in a bucket with its own
	// backup. A restore still accepts it whenever an archive carries it.
	optIn bool
	// why records what is lost with it, for the person reading this list while
	// deciding whether their restore is complete.
	why string
}

// persistentStores is the inventory. Adding a store means adding a line here; the
// completeness test will not let it be skipped.
var persistentStores = []storeEntry{
	// --- runtime -----------------------------------------------------------
	{name: "wal", class: classRuntime, why: "the log: every event that ever happened"},
	{name: "checkpoints", class: classRuntime, onDemand: true, ownMechanism: true, why: "the prefix a compacted log no longer carries"},
	{name: "jobtypes", class: classRuntime, why: "the numbers already-stored jobs mean by their type, and the high-water mark that keeps one from being issued twice; re-interning assigns different ones"},
	{name: "keyspace", class: classRuntime, why: "the highest definition key ever issued; without it a deleted definition's key comes back and the next one inherits its instance history"},
	{name: "exporter", class: classRuntime, onDemand: true, why: "how far the event export has read, so a restore does not re-export history"},
	{name: "documents", class: classRuntime, onDemand: true, optIn: true, why: "the files processes received — CSV uploads, PDFs — that variables refer to by reference (ADR-0543). A snapshot carries them only when asked to; restored without them, the references stay and say the document is not available"},

	// --- design time -------------------------------------------------------
	{name: "deployments", class: classDesignTime, why: "the deployed process definitions"},
	{name: "decisions", class: classDesignTime, why: "the deployed decision definitions, and the DMN source the registry is rebuilt from"},
	{name: "drafts", class: classDesignTime, why: "work in progress in the Modeler"},
	{name: "forms", class: classDesignTime, why: "task forms"},
	{name: "form-revisions", class: classDesignTime, why: "every schema a task form was saved or answered with, so a completed task is shown in the form it was answered in (ADR-0554)"},
	{name: "projects", class: classDesignTime, why: "applications and their sharing scopes"},
	{name: "panorama-models", class: classDesignTime, why: "landscape models"},
	{name: "capabilities", class: classDesignTime, why: "the business capabilities the organisation must be able to perform, and how each is currently done"},
	{name: "value-streams", class: classDesignTime, why: "the value streams whose stages those capabilities perform"},
	{name: "capability-realizations", class: classDesignTime, why: "which capabilities each application's bundle says its processes and Workers realize (ADR-0528)"},
	{name: "releases", class: classDesignTime, why: "published application versions"},
	{name: "dmnrefs", class: classDesignTime, why: "decision references"},
	{name: "dmn-models", class: classDesignTime, onDemand: true, why: "decision models"},
	{name: "dmn-drafts", class: classDesignTime, why: "decision work in progress in the Modeler, before it is written to the model every reference resolves"},
	{name: "public-links", class: classDesignTime, why: "shared links to forms"},
	{name: "connectors", class: classDesignTime, why: "worker definitions"},
	{name: "contentsources", class: classInstance, why: "the external sources a product's content may come from, each with the reference to its read credential in the vault — never the credential (ADR-0491). Which wiki this installation reads is this installation's, so it travels with a snapshot and not with a portable export"},
	{name: "catalog", class: classDesignTime, why: "the shop's catalogues, the products in them, and the releases orders are placed against"},
	{name: "orders", class: classInstance, why: "what somebody asked for, and how far each line got"},
	{name: "favourites", class: classInstance, why: "the products each account marked to find again (ADR-0348). A convenience and not a right — nothing here decides what anybody may order — but it is one person's own arrangement of a catalogue they use, and restoring an estate without it hands everybody back a shop they have to set up again"},
	{name: "diagram-shortcuts", class: classInstance, why: "the diagrams each account marked as favourites and the ones it opened last (ADR-0460). A convenience and not a right — a mark grants nothing, and what it resolves to is decided by each diagram's own scope at read time — but it is one person's arrangement of the Console, and it names this installation's diagrams, so it travels with a snapshot and not with a portable export"},
	{name: "repository", class: classDesignTime, why: "the shared artifact repository"},
	{name: "inbound-subscriptions", class: classDesignTime, why: "which worker receives which message"},
	{name: "feed-subscriptions", class: classInstance, why: "which CloudEvents endpoint is pushed the event feed, and the position each has been delivered through. The position names this installation's log, so it belongs to a snapshot of this installation and not to a portable export (ADR-0433)"},
	{name: "settings", class: classDesignTime, why: "installation settings, including the OIDC claim mapping"},
	{name: "process-docs", class: classInstance, why: "process documentation"},
	{name: "decision-docs", class: classInstance, why: "decision documentation — the sign-off artifact for a business rule, with its own version line"},
	{name: "information-models", class: classInstance, why: "the vocabulary data objects are typed against"},
	{name: "playground-scenarios", class: classInstance, why: "saved playground scenarios"},
	{name: "call-overrides", class: classInstance, why: "which process a call activity resolves to on this server"},
	{name: "blueprint-installations", class: classInstance, why: "where each application installed from atlas hub came from on this installation — the registry, the pinned key that signed its index, the release and its exact digest, and whether the import finished (ADR-0499). It is this installation's history, so it never travels with an export, and it is never an engine event"},
	{name: "import-baselines", class: classInstance, why: "what the last import brought to this installation, per artifact, as a hash: the base an import tells an edit made here from an update by (ADR-0467). It describes this installation's history of imports, so it means nothing on another one and never travels with an export"},
	{name: "package-mappings", class: classInstance, why: "what the names an application package gives its catalogues' groups, people and approvers mean on this installation, as people chose them when a name was not found here (ADR-0467). It is this installation's answer to another's names, so it means nothing elsewhere and never travels with an export"},
	{name: "application-constants", class: classInstance, why: "the constants each application holds on this installation — the tenant, app id or suffix its processes read as application.NAME here, which differ between DEV, INT and PROD and so never travel with an export (ADR-0453)"},
	{name: "server-constants", class: classInstance, why: "the constants this installation holds for every application, read as server.NAME — like an application's, they differ between DEV, INT and PROD and never travel with an export (ADR-0456)"},
	{name: "task-folders", class: classInstance, why: "the saved task views people work out of, and who each is shared with"},
	{name: "start-favourites", class: classInstance, why: "the processes each account starred on the Tasks app's Start view. A convenience and not a right — a mark grants nothing — but it is one person's arrangement of the list they start work from, and it names this installation's processes, so it travels with a snapshot and not with a portable export"},
	{name: "knowledge", class: classInstance, onDemand: true, ownMechanism: true, why: "the knowledge engine's statements, their provenance and their verification history (AKE10). Nothing else holds them: the index is rebuilt from this store and the owners, but the statements themselves are only here. Created only with --knowledge, and carried as a Pebble checkpoint of the running store (knowledgebackup.go); a portable export does not carry it, because a statement names this installation's objects"},
	{name: "user-preferences", class: classInstance, why: "how each person reads this console — number format, time zone, interface language. Small, and not rebuildable from anything else: losing it puts every timestamp back on whatever clock each browser happens to be in, silently and for everybody at once"},

	// --- identity ----------------------------------------------------------
	{name: "users", class: classIdentity, why: "accounts and their roles"},
	{name: "last-logins", class: classIdentity, why: "the UTC day each account last signed in, kept beside it (ADR-0477). It belongs with the accounts it describes: restored without them it would name nobody, and an installation restored without it only shows no login until each account signs in again"},
	{name: "groups", class: classIdentity, why: "group membership, which grants project access"},
	{name: "directory-sync", class: classIdentity, onDemand: true, why: "where the Entra mirror resumes from; without it the next run enumerates the whole tenant again, which is expensive and safe"},
	{name: "inventory-loads", class: classIdentity, onDemand: true, why: "whether a commissioning load has ever been applied per target system; without it a restored installation cannot tell a system it loaded and found empty from one it never loaded, and those call for opposite actions"},
	{name: "discrepancies", class: classIdentity, onDemand: true, why: "the journal of what atlas and the target systems disagreed about, and who decided what about it; it is evidence and it is not in the event log, so nothing else can rebuild it"},
	{name: "recertification-campaigns", class: classIdentity, onDemand: true, why: "what was asked of whom, when, and by whose authority; an attestation with no campaign around it says nothing about what else was in front of the reviewer"},
	{name: "policies", class: classIdentity, why: "the authorization policies governed Worker actions are decided by, every published version immutable (ADR-0475). A restore without them fails closed — every enforced action is refused for want of an applicable policy — and the recorded decisions in the log name versions nothing could show any more"},
	{name: "recertification-rows", class: classIdentity, onDemand: true, why: "the attestations themselves — who judged which right still needed, and when. Separate from the campaigns because there are thousands per campaign and each is written once; losing them loses the evidence and nothing can reconstruct a judgement"},

	// --- credentials -------------------------------------------------------
	{name: "api-tokens", class: classCredential, why: "machine access to the API"},
	{name: "deploy-tokens", class: classCredential, why: "what a peer atlas publishes with"},
	{name: "oauth-clients", class: classCredential, why: "registered OAuth clients"},
	{name: "oauth-grants", class: classCredential, why: "standing OAuth authorizations"},
	{name: "grant-audit", class: classCredential, why: "the trail of who was granted what"},
	{name: "published-interfaces", class: classCredential, why: "the process interfaces this installation publishes (ADR-0373): contracts bound to this installation's definition keys, and the view and send grants on them. A send grant lets another domain drive work in, so like a start grant it is a standing permission a portable export must never confer"},
	{name: "start-grants", class: classCredential, why: "installation-specific process-scoped mayStart grants and immutable admin audit; portable exports must never confer permissions"},
	{name: "targets", class: classCredential, why: "where workers send, and what they authenticate with"},
	{name: "identity", class: classCredential, why: "the external accounts people linked and the delegated connections they authorize, with the Workers each owner allowed. Standing permissions to act as a person: whether a restore carries or revokes them is an operator's decision. The refresh credentials are not here but in the vault, so a restore of this without the vault leaves every connection asking its owner to sign in again"},

	// --- secrets -----------------------------------------------------------
	{name: "vault", class: classSecret, why: "the encrypted secrets themselves"},
	{name: "vault.key", class: classSecret, isFile: true, why: "the key that opens the vault; useless without it, and it without the vault"},

	// --- rebuildable -------------------------------------------------------
	{name: "state", class: classEphemeral, why: "a materialization of the log; recovery rebuilds it"},
}

// storeClassOf reports how an entry directly under the data directory is
// classified, and whether it is classified at all.
func storeClassOf(name string) (storeClass, bool) {
	for _, e := range persistentStores {
		if e.name == name {
			return e.class, true
		}
	}
	return "", false
}

// backupDirs is the design-time export: what an author moves between
// installations. Derived, so it cannot drift from the inventory — and by
// construction it carries no secret and no credential.
func backupDirs() []string {
	return namesOfClass(func(e storeEntry) bool { return e.class == classDesignTime && !e.isFile })
}

// fullBackupDirs is every directory a whole-instance snapshot carries: everything
// that cannot be rebuilt from the rest.
func fullBackupDirs() []string {
	return namesOfClass(func(e storeEntry) bool {
		return e.class != classEphemeral && !e.isFile && !e.ownMechanism && !e.optIn
	})
}

// optInBackupDirs are the directories a whole-instance snapshot carries only when it is
// asked to (storeEntry.optIn).
func optInBackupDirs() []string {
	return namesOfClass(func(e storeEntry) bool { return e.optIn && !e.isFile })
}

// fullBackupFiles is the same for the entries that are single files.
func fullBackupFiles() []string {
	return namesOfClass(func(e storeEntry) bool { return e.class != classEphemeral && e.isFile })
}

func namesOfClass(keep func(storeEntry) bool) []string {
	out := make([]string, 0, len(persistentStores))
	for _, e := range persistentStores {
		if keep(e) {
			out = append(out, e.name)
		}
	}
	return out
}
