package mcp

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// The shop catalogue tools: what a product manager maintains
// (ADR-0312, ADR-0315) — the products and services on offer, the catalogues that
// offer them, and the release that freezes a version of both so an order has
// something immutable to name.
//
// These are the tools ADR-0376 decided to expose
// after the surface they adapt stopped moving. Each is one HTTP operation and
// nothing more (ADR-0016): the adapter interprets no catalogue, resolves no edge
// and decides no publish — [catalog.Publish] does all of that behind the route,
// so a refusal an agent reads here is the same refusal a person reads in the
// Console.
//
// # Three things the descriptions have to carry, because an agent has no screen
//
// **Saving a product replaces it.** A field left out is a field cleared, which is
// harmless for a form that rendered every field and is the likeliest way for an
// agent to destroy work. So every write tool says to read first, and the product
// tool takes the revision it read.
//
// **Deleting is not how a product ends.** A product is withdrawn rather than
// removed, because an order placed years ago and an entitlement still held both
// resolve through it; withdrawal is a state on the ordinary save. The one delete
// there is, the administrator's purge (ADR-0469), exists for a
// development installation and is refused by a server started with
// --catalogue-purge=false, so its tools say so before they say anything else.
//
// **Nothing is orderable until it is published.** Editing a catalogue changes
// what the *next* release will contain and changes nothing the shop shows.
//
// # Who may call them
//
// The catalogue routes require the `productmanager` role plus editor or owner on
// the catalogue itself, and both are the caller's — the adapter holds no
// credential of its own (ADR-0196). Over the HTTP transport the caller's own
// credential is forwarded, so a signed-in product manager reaches exactly their
// own catalogues. Over stdio the adapter authenticates with an API token, and no
// API token can carry `productmanager` today: tokenRoles gives an admin minter
// the legacy set, which ADR-0315 deliberately kept the new role out of. So the
// read tools work there and the write tools answer 403, which is the honest
// outcome rather than a hole to widen.

// catalogIDArg is the JSON Schema for a tool whose only argument is a catalogue id.
func catalogIDArg(desc string) map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{"id": stringProp(desc)},
		"required":   []any{"id"},
	}
}

// catalogRecordProps are the writable fields of a catalogue, shared by create and
// update so the two cannot drift into describing different records.
//
// Every list here is **the complete list**, never an addition: the handler
// replaces the field it is given. That is stated on each one rather than once at
// the top, because a model reading a single property description is the case
// these have to survive.
func catalogRecordProps() map[string]any {
	return map[string]any{
		"texts": objectProp("The catalogue's name per language tag, e.g. " +
			"{\"de\": \"Standardarbeitsplatz\", \"fr\": \"Poste de travail standard\"}."),
		"languages": arrayProp("The language tags this catalogue is offered in, e.g. [\"de\", \"fr\"]. " +
			"Publishing refuses a product missing a text for any of them, so adding a language " +
			"is a commitment every product has to meet. THE COMPLETE LIST — it replaces what is there."),
		"rank": integerProp("Which catalogue a person gets when their groups reach several: the " +
			"HIGHEST rank wins, and a person sees exactly one. Ranks must be unique across " +
			"catalogues and publishing refuses a collision."),
		"groups": arrayProp("The audience: the group ids whose members may see this catalogue. " +
			"EMPTY MEANS NOBODY, not everybody — a catalogue somebody is still filling must not " +
			"be a shop that is already open. THE COMPLETE LIST."),
		"items": arrayProp("The product ids this catalogue OFFERS. A product exists whether or " +
			"not a catalogue offers it, so creating one and forgetting this is the likeliest way " +
			"to lose work: it is stored, and nothing carries it. THE COMPLETE LIST."),
		"edges": arrayProp("How the offered products relate: [{from, to, kind}] with kind one of " +
			"\"composition\" (the part is integral to the whole and always ordered with it), " +
			"\"aggregation\" (the part is optional and separately orderable), " +
			"\"requires\" (from cannot be provisioned before to — the only kind that means \"after\"), " +
			"\"excludes\" (the two must never be held by the same person; symmetric). " +
			"Structure and precedence must both be acyclic or publishing refuses. THE COMPLETE LIST."),
		"members": arrayProp("Who else maintains this catalogue: [{ref: {type: \"user\"|\"group\", id}, " +
			"role: \"viewer\"|\"editor\"}]. Only the OWNER may change this; an editor changing the " +
			"catalogue and its member list would be a grant that amplifies itself. THE COMPLETE LIST."),
		"structured": map[string]any{"type": "boolean",
			"description": "Opt the catalogue in to DECLARED STRUCTURE (ADR-0524). " +
				"Every product it offers must then carry `kind`: a Marktleistung (\"offering\") is the " +
				"whole a person orders — contained by nothing, including at least one service, containing " +
				"services only, filed under a `category` and a `productGroup` that are CAPABILITY KEYS, the " +
				"product group one the category capability requires; a service (\"service\") is one " +
				"building block with its own lifecycle process, no parts, no heading, and is offered only " +
				"inside a Marktleistung. Publishing refuses a structured catalogue that breaks any of it, " +
				"and an order cannot ask for a service on its own. Convert the products first, then switch it on."},
		"revision": integerProp("THE REVISION YOU READ, as a precondition. Because `items`, `edges` " +
			"and `members` are replaced whole, the list you send is normally one you read and " +
			"changed — and without this, a change somebody made in between is erased by yours " +
			"with nothing to say it happened. When set, the write is refused as a conflict " +
			"unless the catalogue is still on that revision. Omitting it changes unconditionally, " +
			"which is only right when you are sending values that came from nowhere but you."),
	}
}

// catalogItemProps are the writable fields of a product. The whole record is sent
// on every save, so this list is also the list of fields an incomplete write
// destroys — which is why it is one place and not two.
func catalogItemProps() map[string]any {
	return map[string]any{
		"id": stringProp("The identity, chosen and not minted: a model, an import and a " +
			"catalogue's item list all refer to a product by it. It cannot be renamed later."),
		"homeCatalog": stringProp("The catalogue whose editors may change this product. A product " +
			"is REFERENCED by several catalogues and EDITED through exactly one, so this is not " +
			"\"the catalogue it is in\" — it is who is responsible for it. Moving it needs editor " +
			"on both the old home and the new one."),
		"state": stringProp("\"draft\" (being written, cannot be published), \"active\" (a release " +
			"may carry it), or \"withdrawn\" (no longer orderable, still resolvable forever). " +
			"THERE IS NO DELETE: an order placed years ago and an entitlement still held both " +
			"resolve through this product, so retiring one means setting \"withdrawn\" here."),
		"texts": objectProp("The product's name per language tag. Publishing refuses a product " +
			"missing a text for any language its catalogue declares."),
		"descriptions": objectProp("What the product IS, per language tag, beside the name in " +
			"texts — the sentence somebody reads when the name was not enough. Optional as a " +
			"whole: most products need none, and one with none publishes. Once there is one, " +
			"publishing demands it in EVERY language the catalogue declares, because a product " +
			"explained to one audience and not another leaves the other an empty panel. " +
			"Whitespace does not count as one."),
		"approval": objectProp("How an order line for this product is approved: {kind, ref}. " +
			"kind is \"none\" (ordered without approval), \"fixed\" (ref names one principal), " +
			"\"role\" (ref names a group; any member may approve), \"superior\" (the RECIPIENT's " +
			"line manager, resolved from the directory), or the name of a registered approval " +
			"process. Publishing refuses a kind that needs a ref and has none."),
		"provisionProcess": stringProp("The BPMN process id that grants this product. It must " +
			"already be deployed — choosing a process is not deploying one, and a product manager " +
			"is deliberately not a modeller. REQUIRED to publish."),
		"deprovisionProcess": stringProp("The BPMN process id that revokes it. REQUIRED to " +
			"publish, and the requirement is the point: a catalogue that can only grant is not a " +
			"lifecycle, and the day somebody must revoke at scale is the wrong day to find out " +
			"the process was never written."),
		"lifecycleProcess": stringProp("ONE BPMN process id for the whole lifecycle of this product, " +
			"IN PLACE OF provisionProcess and deprovisionProcess (ADR-0425) — set this and leave those two " +
			"empty, or the reverse; never both. Each operation is a message start event of that process, " +
			"named in `operations`. Publishing checks the newest deployed version: every named start " +
			"event must exist, and the process must have NO none start event (a start by hand would " +
			"otherwise take it)."),
		"operations": objectProp("LEGACY form of `actions` (ADR-0425), still read: for a lifecycleProcess, which message start event each operation " +
			"enters, {\"provision\": \"<message name>\", \"deprovision\": \"<message name>\", " +
			"\"change\": \"<message name>\"}. provision and deprovision are REQUIRED to publish, change " +
			"is optional. The key is the contract an order asks for; the message name is the process's " +
			"own business and may be renamed with the process."),
		"actions": arrayProp("For a lifecycleProcess, IN PLACE OF `operations` (ADR-0429): the product's " +
			"actions, each {key, message, effect, triggers, labels, form, outcomes}. effect is one of " +
			"\"provision\" (exactly one, keyed \"provision\", no triggers — the order starts it), " +
			"\"deprovision\" (exactly one, keyed \"deprovision\", triggers among \"customer\" and " +
			"\"operator\"), \"change\" (changes the configuration of what is held, never the item or " +
			"variant) or \"service\" (changes nothing that is held, e.g. a password reset or an " +
			"inactivation). triggers says who may ask for a change or service: \"customer\" (the orderer " +
			"or the recipient), \"operator\", \"system\". key is [a-z0-9-], unique; message is the " +
			"message the process starts or waits at, unique within the product. labels are button texts " +
			"per language (a missing one is reported, not refused). form is an atlas form id for what the " +
			"action needs. outcomes maps \"completed\" / \"rejected\" / \"failed\" to the event type it " +
			"is published under (default <message>.<outcome>). Publishing checks each message against the " +
			"newest deployed version: a message start in the per-operation form; in the per-position form " +
			"a correlated catch for change and service, a catch and a start for deprovision. A message an " +
			"inbound watch publishes is refused. Send either operations or actions, never both."),
		"commandedBy": arrayProp("The keys of the process applications whose processes may issue this " +
			"product's actions with a shop command task (<atlas:shopTask mode=\"command\">), e.g. " +
			"[\"hr-leavers\"]. Only an action whose triggers include \"operator\" or \"system\" can be " +
			"issued so, never the provision. Empty (the default) means no process may command it. It is " +
			"read from the newest release when a task commands, so removing a key and publishing stops " +
			"that application at once for every right already held."),
		"orderableBy": arrayProp("The keys of the process applications whose processes may ORDER this " +
			"product for somebody with a shop order task (<atlas:shopTask mode=\"order\">), e.g. " +
			"[\"hr-eintritte\"] for an HR joiner process ordering the starter package. The order meets " +
			"every check a person's order meets. Empty (the default) means no process may order it. It " +
			"is read from the newest release when a task orders, so removing a key and publishing stops " +
			"that application at once."),
		"lifecycleForm": stringProp("For a lifecycleProcess: how it runs. \"per-operation\" (the default, " +
			"also what empty means) starts an instance for every operation. \"per-position\" starts ONE " +
			"instance per order position at provisioning and DELIVERS every later operation to it: the " +
			"`deprovision` message must then also be caught in the strand (and still be a message start " +
			"event, the fallback for a right with no running instance), `change` must be a catch event, " +
			"every such catch must declare a correlation key (orderId + \"/\" + positionId), and no cycle " +
			"in the process may run without waiting. Publishing checks all of it."),
		"lifecycle": objectProp("The window in which it may be ordered: {from, until} as Unix " +
			"nanoseconds. Zero on a side means unbounded there, which is the ordinary case. " +
			"BOTH ENDS ARE INCLUSIVE AND IT IS ENFORCED: an order placed outside the window is " +
			"refused with 403, naming the product and the date. It is authored as days — the " +
			"Console stores the END of the last one, so a product orderable \"until the 31st\" " +
			"is orderable on the 31st, and a value you compute yourself should do the same. It " +
			"governs ordering only: a right already held when the window closes keeps running, " +
			"and when a right ends is `maxDays`."),
		"variants": arrayProp("The orderable shapes of this product: [{id, texts}] — a laptop's " +
			"size, a licence tier. UNORDERED on purpose: \"higher\" is meaningful for a tier and " +
			"meaningless for Windows against Linux, so the basket asks the orderer."),
		"multipleAllowed": map[string]any{"type": "boolean",
			"description": "Whether one person may hold this more than once — two licences, two " +
				"mailboxes. Where false, the basket marks it as already held and skips it."},
		"targets": arrayProp("What this product is called in the systems that actually hold it: " +
			"[{system, ref}] — {\"system\": \"ad\", \"ref\": \"CN=VPN-Users,...\"}. It is what lets a " +
			"commissioning load attribute a right it FOUND to this product, so it is a claim to be " +
			"checked, not the provisioning process. Compared literally, case and all. The same ref " +
			"on two products is refused at publish: an observation matching both cannot be attributed."),
		"eligible": arrayProp("Group ids whose members may RECEIVE this product, narrowing the " +
			"catalogue's audience for this one product. Empty is the ordinary case and narrows " +
			"nothing — it never opens anything, because the catalogue's audience stays the gate. " +
			"The RECIPIENT is checked, never the orderer: a manager ordering for a new hire must " +
			"keep working."),
		"maxDays": integerProp("How long a right this product grants may last, in days, or 0 for " +
			"one that does not end. A CEILING DECLARED AS POLICY — \"nobody holds this for more " +
			"than ninety days\" — not a date somebody chose. It never applies to a right found by " +
			"a commissioning load."),
		"keywords": arrayProp("Words somebody might search for that are NOT the product's name: " +
			"synonyms, the vendor's term, the abbreviation everybody uses, the thing it replaced. " +
			"One flat list and not one per language, because a synonym list is for finding and a " +
			"searcher's language is not the catalogue's."),
		"configForm": stringProp("The id of an atlas form the orderer fills in for this product — " +
			"a cost centre, a site — whose answers travel with the order line. The catalogue names " +
			"the id and never resolves it, so an id that exists is the caller's to verify."),
		"price": stringProp("What it costs, written as the catalogue wants it read: \"CHF 1'200.–\", " +
			"\"49.– / Monat\", \"im Grundpaket enthalten\". DISPLAYED AND NEVER COMPUTED — nothing " +
			"adds these up. It is frozen into the release and copied onto the order line, so an " +
			"approver's figure stays the figure they decided on."),
		"serviceLevel": map[string]any{"type": "object",
			"description": "What the product promises about its delivery: {name, nameTexts, deliveryDays}. " +
				"deliveryDays is a whole number of working days (Monday to Friday, 1 to 365) from the later " +
				"of the order and its approval until the right begins. Frozen into the release and copied " +
				"onto the order line, so every position is measured against the promise it was ordered " +
				"under (atlas_catalog_delivery_report). Leave it out for a product that promises nothing.",
			"properties": map[string]any{
				"name":         stringProp("The service level's name, e.g. Standard or Express"),
				"nameTexts":    map[string]any{"type": "object", "description": "The name per language tag"},
				"deliveryDays": map[string]any{"type": "integer", "minimum": 1, "maximum": 365},
			}},
		"kind": map[string]any{"type": "string", "enum": []any{"", "offering", "service", "reference"},
			"description": "What it is in a STRUCTURED catalogue (ADR-0524): " +
				"\"offering\" for a Marktleistung, the whole a person orders, assembled from services like " +
				"a house from bricks; \"service\" for one brick, with its own lifecycle process, provisioned " +
				"autonomously and ordered only as part of a Marktleistung. Leave it empty outside a " +
				"structured catalogue, where the level is read off the graph. \"reference\" (Verweis, " +
				"ADR-0569) is valid in EVERY catalogue: an entry obtained in ANOTHER PORTAL, found in the " +
				"shop like a product and NEVER ORDERED here — the shop opens `reference.url` instead. A " +
				"reference carries no process, operations, actions, variants, approval rule (other than " +
				"none), configuration form, targets, maxDays, multipleAllowed, commandedBy, orderableBy, " +
				"eligible, price or service level, and no edge may touch it; publishing refuses each. In a " +
				"structured catalogue it names a category and a product group like a Marktleistung."},
		"reference": map[string]any{"type": "object",
			"description": "Where a product of kind \"reference\" sends the reader, and set on no other " +
				"kind: {url, urls}. `url` is required: an ABSOLUTE HTTPS address with a host, no user " +
				"information, no whitespace, at most 2048 bytes — a save refuses anything else with 400 " +
				"and stores the address normalised. `urls` optionally overrides it per declared language " +
				"tag, for a portal with one address per language. The server never fetches it.",
			"properties": map[string]any{
				"url":  stringProp("The https address the shop opens"),
				"urls": map[string]any{"type": "object", "description": "An https address per language tag, overriding url"},
			}},
		"icon": map[string]any{"type": "string", "enum": productIconEnum(),
			"description": "The symbol the shop's tile layout draws on the product's tile and " +
				"page — a NAME the shop carries, not a picture. Empty draws a parcel. Publishing " +
				"refuses a name outside this list. Only a catalogue whose theme layout is " +
				"\"tiles\" shows it."},
		"category": stringProp("The heading the shop groups it under — \"Arbeitsplatz\", " +
			"\"Kommunikation\". THE KEY AND NOT THE WORDING: the shop groups by this value and " +
			"renders `categoryTexts` beside it, so two spellings are two categories. Reuse a " +
			"heading already in the catalogue rather than inventing a second spelling of it. A " +
			"heading and nothing else: no ordering and no entity behind it. It is read off the " +
			"products NOTHING CONTAINS: on a product that is a part of another one the shop " +
			"never reads it, so set it on the offering and not on the services behind it. In a " +
			"STRUCTURED catalogue it is the key of a capability (\"arbeitsalltag-bewaeltigen\"), " +
			"checked against the register at publish and worded from the capability's name " +
			"where `categoryTexts` has no wording."),
		"categoryTexts": objectProp("The heading per language tag, where `category` above is what " +
			"the shop groups by: {\"de\": \"Arbeitsplatz\", \"fr\": \"Poste de travail\"}. " +
			"Leave it out and the key renders in every language, which is the ordinary state for " +
			"a catalogue declaring one. Optional as a whole and ALL-OR-NOTHING once there is one: " +
			"publishing refuses a heading translated into one declared language and not another, " +
			"because the fallback renders and one audience silently reads somebody else's column " +
			"head. Translations without a `category` are refused too — nothing would read them."),
		"productGroup": stringProp("The group one level below the heading: the shop's cascade " +
			"reads Kategorie > Produktgruppe > Produkt > Services. The key, exactly as `category` " +
			"above is, with `productGroupTexts` for the wording, and read off the same products — " +
			"the group has no record and therefore no category of its own, so the chain is " +
			"assembled per product and a group whose products sit in two categories appears " +
			"under both. In a STRUCTURED catalogue it is the key of a capability that the " +
			"category capability lists in its `requires`."),
		"productGroupTexts": objectProp("The product group per language tag, exactly as " +
			"`categoryTexts` is the heading's — same key-and-wording split, same all-or-nothing " +
			"rule at publication. See that property."),

		"revision": integerProp("THE REVISION YOU READ, as a precondition. When set, the write is " +
			"refused with a conflict unless the stored product is still on it — which is what " +
			"makes a read-modify-write safe against a second maintainer, who would otherwise be " +
			"overwritten with nothing to say they existed. Omitting it replaces unconditionally, " +
			"which is only right when you are creating the product. Note that this is the " +
			"`revision` and NOT the `updatedAt` beside it: that one is Unix nanoseconds, a number " +
			"too large for a JSON client to hand back unchanged."),
	}
}

// catalogBody marshals exactly the declared properties a caller supplied, so a
// tool forwards the fields its schema advertises and nothing a caller invented.
func catalogBody(args map[string]any, props map[string]any) []byte {
	body, _ := json.Marshal(recordFromArgs(args, props))
	return body
}

// withID returns the catalogue-scoped path for a tool that names one, escaping
// the id so a caller cannot reach a sibling route by supplying a path.
func withID(id, suffix string) string {
	return "/api/v1/catalogs/" + url.PathEscape(id) + suffix
}

func catalogTools() []Tool {
	return markCatalogue([]Tool{
		{
			Name: "atlas_list_catalogs",
			Description: "List the product catalogues you maintain, lowest rank first. This is the " +
				"MAINTENANCE list and not the shop one: being the audience for a catalogue puts " +
				"nothing in it, so a customer never learns which other customers exist. Read this " +
				"before changing anything — a catalogue's id is what every other catalogue tool names.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/catalogs"))
			},
		},
		{
			Name: "atlas_get_catalog",
			Description: "Read one product catalogue whole: its texts, languages, rank, audience " +
				"groups, the product ids it offers, the edges between them, and who maintains it. " +
				"A catalogue you may not see reads as absent, so a 404 does not tell you whether " +
				"it exists.",
			InputSchema: catalogIDArg("The catalogue id, as atlas_list_catalogs returns it."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get(withID(id, "")))
			},
		},
		{
			Name: "atlas_create_catalog",
			Description: "Create a product catalogue. You become its owner. NOTHING IS ORDERABLE " +
				"UNTIL IT IS PUBLISHED — this creates the thing that is edited, and " +
				"atlas_publish_catalog creates the thing that is ordered from. Note two defaults " +
				"that are the opposite of the friendly guess: an empty `groups` means NOBODY may " +
				"see it, and a product is offered only once its id is in `items`. A catalogue " +
				"cannot be deleted afterwards on a production server, so create one when you mean to.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": catalogRecordProps(),
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				return asText(c.post("/api/v1/catalogs", "application/json",
					catalogBody(args, catalogRecordProps())))
			},
		},
		{
			Name: "atlas_update_catalog",
			Description: "Change a catalogue: what it offers, the edges between its products, its " +
				"languages, rank, audience and maintainers. Only the fields you send are changed, " +
				"but each one you do send REPLACES that field whole — sending `items` with one id " +
				"drops every other product the catalogue offered. Read it with atlas_get_catalog " +
				"first, send the full list back, and pass the `revision` it answered with — the " +
				"write is then refused rather than erasing a change somebody made in between. Changing it changes nothing the shop shows " +
				"until you publish. Requires editor on the catalogue; only its owner may change " +
				"`members`.",
			InputSchema: func() map[string]any {
				props := catalogRecordProps()
				props["id"] = stringProp("The catalogue to change.")
				return map[string]any{"type": "object", "properties": props, "required": []any{"id"}}
			}(),
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.patch(withID(id, ""), "application/json",
					catalogBody(args, catalogRecordProps())))
			},
		},
		{
			Name: "atlas_list_catalog_products",
			Description: "List the products and services whose home catalogue you maintain, with " +
				"every field: texts, state, approval rule, process bindings, targets, eligibility, " +
				"price, the two headings and their wording per language, keywords, and the " +
				"`revision` each is on. READ THIS " +
				"BEFORE EVERY CHANGE — atlas_save_catalog_product replaces the whole record, so " +
				"this is where the fields you are not changing come from.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/catalog-products"))
			},
		},
		{
			Name: "atlas_catalog_approver_report",
			Description: "Which of the products you maintain name an approver that reaches " +
				"nobody. An approval rule's reference becomes a task's assignee (a named " +
				"person, matched by username) or its candidate groups (a group, matched by id " +
				"or name); neither is checked when the rule is written, and neither failure is " +
				"reported when it fires — the approval is created, lands in no inbox, and the " +
				"order waits. Run this before publishing: a rule that reaches nobody is not a " +
				"publish error, so nothing else will tell you. It stays silent about a rule " +
				"that still reaches somebody, about a kind that names an approval process " +
				"directly, and about a leftover reference beside a kind that needs none.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/catalog-products/approver-report"))
			},
		},
		{
			Name: "atlas_catalog_fulfilment_report",
			Description: "Which of the services you offer cannot be fulfilled on this " +
				"installation. A catalogue binds a product to processes by name, and nothing " +
				"checks those names — not when the binding is written, not when the catalogue " +
				"is published, not when an order reaches one. Two ways it fails: the process " +
				"was never deployed, or it is deployed and waits on a job type nothing works. " +
				"THE SECOND RAISES NO INCIDENT AT ALL: a parked token is work waiting, not " +
				"work failed, so no retry is spent, nothing turns red, and the order simply " +
				"stands at waiting. This is the only place it is said. It walks the whole path " +
				"an order takes — the fulfilment orchestration, the approval process where the " +
				"rule needs one, then provisioning and the return — because any of them stops " +
				"it, and it reads the newest release of each catalogue you maintain, since " +
				"that is what can be ordered today. A problem on the shared orchestration is " +
				"reported once and names no product: it is one fact about the installation and " +
				"stops every order alike. Run it beside atlas_catalog_approver_report, which " +
				"asks the other half — that one whether the rule reaches a person, this one " +
				"whether the work reaches a worker.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/catalog-products/fulfilment-report"))
			},
		},
		{
			Name: "atlas_catalog_building_blocks",
			Description: "Search a content source (a wikiwikibangbang wiki) for the services it describes, " +
				"as building blocks for offerings: each page with id, key, title, space and state, the " +
				"products you maintain that are bound to it (usedBy) and how many products you do not " +
				"maintain use it (usedElsewhere). A page nobody uses is a service described and not yet " +
				"offered. Read-only. Bind a page to a product with the product's content binding.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source": stringProp("The content source's id"),
					"q":      stringProp("What to search for"),
				},
				"required": []string{"source", "q"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				q := url.Values{}
				for _, k := range []string{"source", "q"} {
					if v, _ := args[k].(string); v != "" {
						q.Set(k, v)
					}
				}
				return asText(c.get("/api/v1/catalog-building-blocks?" + q.Encode()))
			},
		},
		{
			Name: "atlas_catalog_delivery_report",
			Description: "How the products of the catalogues you maintain were ordered, delivered " +
				"against their promise and are held now. Per product: positions ordered in the " +
				"period, delivered, met, missed, overdue, open, awaiting approval and failed, the " +
				"share of promises kept, the median and 90th-percentile lead time in working days " +
				"(Monday to Friday, from the later of the order and its approval until the right " +
				"began) and the median approval wait, plus how many hold the product now. A " +
				"position is measured against the service level its line was ORDERED UNDER, not " +
				"against what the catalogue promises today. A product with no service level has a " +
				"lead time and no verdict. Counts and durations only; nobody is named. Use it to " +
				"answer whether a service keeps its delivery promise, and which products are late.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"from":    stringProp("First order date in the period, YYYY-MM-DD (default: 90 days before to)"),
					"to":      stringProp("Last order date in the period, YYYY-MM-DD (default: today)"),
					"catalog": stringProp("Narrow to one catalogue you maintain, by id"),
					"lang":    stringProp("Language tag to name products in (default de)"),
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				q := url.Values{}
				for _, k := range []string{"from", "to", "catalog", "lang"} {
					if v, _ := args[k].(string); v != "" {
						q.Set(k, v)
					}
				}
				path := "/api/v1/catalog-products/delivery-report"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_catalog_translation_gaps",
			Description: "Where the catalogues you maintain are written in one of their " +
				"declared languages and not another: the name, the description, the two " +
				"headings and the name of every shape the product is ordered in, per product " +
				"and per language. Publishing used to refuse these and " +
				"does not any more — the shop falls back to the language the catalogue has, " +
				"so the refusal protected no reader and instead held a usable catalogue back " +
				"until the last translation arrived. What the refusal did do is make the gap " +
				"impossible to ignore, and this is that half kept. READ THIS BEFORE TELLING " +
				"SOMEBODY A CATALOGUE IS FINISHED: a gap here is invisible in the shop, " +
				"because a reader is shown the language that exists and nothing says it was " +
				"not the one they asked for. It reads the catalogues AS THEY STAND rather " +
				"than their releases, unlike the two reports beside it, because it is a list " +
				"of work to do — computed from the same input a publish is, so it says " +
				"exactly what the next publish would have to live with. A product named in no " +
				"language at all is not here: that one is still refused at publish.",
			InputSchema: noArgs(),
			Handler: func(c *Client, _ map[string]any) (string, error) {
				return asText(c.get("/api/v1/catalog-products/translation-gaps"))
			},
		},
		{
			Name: "atlas_order_line_actions",
			Description: "Which actions one held order position offers you, and whether it takes " +
				"each one now (ADR-0429): a product declares what can be asked of what somebody " +
				"holds — a larger mailbox, a password reset — and for a product that runs one " +
				"instance per position, whether the action is possible right now is the " +
				"process's answer, read from where its instance stands. Each action carries its " +
				"key, effect, triggers, labels, form, `available` and, when it is not, `why`. " +
				"READ-ONLY. To ask for one use atlas_ask_order_line_action; a change keyed " +
				"`change` also goes through atlas_change_order_line.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"orderId": map[string]any{"type": "string", "description": "The order id."},
					"item": map[string]any{
						"type": "string",
						"description": "The position: the product id, or itemId#variantId where " +
							"one order carries the product in two shapes.",
					},
				},
				"required": []any{"orderId", "item"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "orderId")
				if err != nil {
					return "", err
				}
				item, err := argString(args, "item")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/orders/" + url.PathEscape(id) + "/lines/" +
					url.PathEscape(item) + "/actions"))
			},
		},
		{
			Name: "atlas_order_line_outcomes",
			Description: "How the commands of one held order position ended (ADR-0429 §3): its " +
				"provision, its return and every action asked of it, each with the command id, " +
				"the action, the outcome (completed, rejected, failed), the event type it is " +
				"published under, who reported it and when. READ-ONLY: an outcome is reported by " +
				"the process that carried the action out, not by an agent. Use it after " +
				"atlas_ask_order_line_action to learn whether what you asked for happened.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"orderId": map[string]any{"type": "string", "description": "The order id."},
					"item": map[string]any{
						"type": "string",
						"description": "The position: the product id, or itemId#variantId where " +
							"one order carries the product in two shapes.",
					},
				},
				"required": []any{"orderId", "item"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "orderId")
				if err != nil {
					return "", err
				}
				item, err := argString(args, "item")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/orders/" + url.PathEscape(id) + "/lines/" +
					url.PathEscape(item) + "/outcomes"))
			},
		},
		{
			Name: "atlas_ask_order_line_action",
			Description: "Ask one held order position for an action its product declares " +
				"(ADR-0429): as a CUSTOMER — a larger mailbox, a password reset the person asks " +
				"for what they hold — or as an OPERATOR or the SYSTEM — a reset an operator runs, " +
				"a threshold crossing an observer reports. It reaches the target system: the " +
				"action is delivered to the process that carries the right, which acts on it. " +
				"You ask as yourself, with your own rights: as customer whoever placed the order " +
				"or holds the position (or an operator), as operator or system only an operator. " +
				"The server refuses (403) an action that does not declare the trigger you name, " +
				"and a trigger you may not ask as. A server may have switched customer actions " +
				"off for agents (--mcp-shop=false): it then answers 403 naming that setting for " +
				"trigger customer, and operator and system still work. Read " +
				"atlas_order_line_actions first: it says which actions exist and whether the " +
				"position takes each NOW — a 409 means it does not. commandId makes a retry " +
				"answer with the first outcome instead of asking twice: reuse it when you " +
				"retry, and choose a new one only for a new request.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"orderId": map[string]any{"type": "string", "description": "The order id."},
					"item": map[string]any{
						"type": "string",
						"description": "The position: the product id, or itemId#variantId where " +
							"one order carries the product in two shapes.",
					},
					"action":    map[string]any{"type": "string", "description": "The action's key, e.g. password-reset."},
					"commandId": map[string]any{"type": "string", "description": "Idempotency id for this request."},
					"trigger": map[string]any{
						"type": "string", "enum": []any{"customer", "operator", "system"},
						"description": "Which of the action's triggers you ask as: customer for " +
							"the person who ordered or holds the position, operator for a person " +
							"running the service, system for an observed condition.",
					},
					"reason":    map[string]any{"type": "string", "description": "Why; it reaches the process."},
					"variables": map[string]any{"type": "object", "description": "What the action needs."},
				},
				"required": []any{"orderId", "item", "action", "commandId", "trigger"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "orderId")
				if err != nil {
					return "", err
				}
				item, err := argString(args, "item")
				if err != nil {
					return "", err
				}
				action, err := argString(args, "action")
				if err != nil {
					return "", err
				}
				commandID, err := argString(args, "commandId")
				if err != nil {
					return "", err
				}
				trigger, err := argString(args, "trigger")
				if err != nil {
					return "", err
				}
				// Whether a customer's action may be asked over MCP is the server's
				// decision (--mcp-shop, ADR-0550); the adapter
				// only refuses what no server would understand.
				switch trigger {
				case "customer", "operator", "system":
				default:
					return "", fmt.Errorf("trigger must be customer, operator or system")
				}
				body := map[string]any{"commandId": commandID, "trigger": trigger}
				if reason, ok := args["reason"].(string); ok && reason != "" {
					body["reason"] = reason
				}
				if vars, ok := args["variables"].(map[string]any); ok && len(vars) > 0 {
					body["variables"] = vars
				}
				raw, err := json.Marshal(body)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/orders/"+url.PathEscape(id)+"/lines/"+
					url.PathEscape(item)+"/actions/"+url.PathEscape(action), "application/json", raw))
			},
		},
		{
			Name: "atlas_save_catalog_product",
			Description: "Create or change one product or service. THIS IS A FULL REPLACE: every " +
				"field you leave out is CLEARED, including translations, variants, keywords, " +
				"eligibility, the product group and the deprovisioning binding. To change a " +
				"product, call " +
				"atlas_list_catalog_products, take the record, change what you mean to change, " +
				"send the whole thing back, and pass the `revision` you read — the write is then " +
				"refused with 409 if somebody else changed it meanwhile, instead of silently " +
				"overwriting them. Omit `revision` only when creating. " +
				"TO RETIRE A PRODUCT, SAVE IT WITH state=\"withdrawn\": there is no delete, because " +
				"an order placed years ago and an entitlement still held both resolve through it. " +
				"Saved as withdrawn, it also leaves the offer of every catalogue you may change; " +
				"publish those catalogues to take it out of the shop. To withdraw several, use " +
				"atlas_withdraw_catalog_products. " +
				"A product is stored whether or not any catalogue offers it, so add its id to the " +
				"home catalogue's `items` with atlas_update_catalog, and publish before anybody " +
				"can order it.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": catalogItemProps(),
				"required":   []any{"id", "homeCatalog"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				if _, err := argString(args, "id"); err != nil {
					return "", err
				}
				if _, err := argString(args, "homeCatalog"); err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/catalog-products", "application/json",
					catalogBody(args, catalogItemProps())))
			},
		},
		{
			Name: "atlas_publish_catalog",
			Description: "Publish a catalogue: validate it and freeze a release, which is the " +
				"immutable thing an order names. Until a catalogue has one, the shop shows it to " +
				"nobody; after one, editing the catalogue changes the NEXT release and not what is " +
				"being ordered today. A refused publish WRITES NOTHING and answers with every " +
				"problem at once (422) — each naming the catalogue or the product it belongs to — " +
				"so fix them together rather than one per attempt. It refuses, among others: a " +
				"product still in draft, a missing text for a declared language, an unresolved or " +
				"absent provisioning or deprovisioning binding, an approval rule needing a ref and " +
				"having none, a cycle in the structure or precedence edges, two catalogues at the " +
				"same rank, and the same target ref on two products. A publish that goes through may " +
				"carry `warnings`, one per product: answers of its order form that reach a process the " +
				"product binds without that process declaring them personal data. The release is made " +
				"regardless; settle each by declaring the answer personal in the process " +
				"(atlas:personal) or, when it names nobody, marking the form field personal=false.",
			InputSchema: catalogIDArg("The catalogue to publish."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				// No body: a publish is the catalogue as it stands, not an argument.
				return asText(c.post(withID(id, "/releases"), "", nil))
			},
		},
		{
			Name: "atlas_rebind_catalog_product",
			Description: "Move the order lines of a product that was converted to a lifecycle " +
				"process (ADR-0425) from the processes they froze when they were placed to the " +
				"product's CURRENT lifecycle binding (ADR-0427). By default a line keeps its frozen " +
				"processes, so a grant is revoked by the rules it was granted under; move lines only " +
				"when the old process can no longer succeed — its target system was replaced. Each " +
				"moved line records what it was bound to, who moved it, when and 'reason' (REQUIRED). " +
				"Lines whose process is running now are left. Check the fulfilment report's " +
				"`remainder` first: it counts the lines still on each old process. Returns {lines, orders}.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":     stringProp("The product id."),
					"reason": stringProp("Why the lines no longer revoke by the rules they were granted under."),
				},
				"required": []any{"id", "reason"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				reason, err := argString(args, "reason")
				if err != nil {
					return "", err
				}
				body, err := json.Marshal(map[string]string{"reason": reason})
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/catalog-products/"+url.PathEscape(id)+"/rebind",
					"application/json", body))
			},
		},
		{
			Name: "atlas_catalog_releases",
			Description: "List a catalogue's releases, newest first. A release is frozen: it " +
				"carries the products, edges, approval rules, ceilings and prices as they stood " +
				"when it was published, which is what lets an order placed last month stay " +
				"answerable after this month's edits. Read this to see what the shop is actually " +
				"offering, as opposed to what the catalogue currently says.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": stringProp("The catalogue whose releases to list."),
					"limit": map[string]any{"type": "integer", "description": "Answer only this many of " +
						"the newest; 1 is the release the shop offers, whose id an order names. A " +
						"catalogue that is published often has hundreds."},
				},
				"required": []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				path := withID(id, "/releases")
				if n, ok, err := optPositiveUint(args, "limit"); err != nil {
					return "", err
				} else if ok {
					path += "?limit=" + strconv.FormatUint(n, 10)
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_catalog_unpublished",
			Description: "What publishing this catalogue would change for the people ordering: " +
				"products it would ADD, products the shop is STILL OFFERING that it would take " +
				"away, and products EDITED since the release being served. Ask it before and " +
				"after editing a catalogue. The second group is the one worth the call: a " +
				"product dropped from a catalogue is gone from every listing at once and the " +
				"release goes on offering it, so nothing else you can read says it is still on " +
				"the shop. \"Edited\" is decided on the record's revision and not on a " +
				"comparison of fields, so a save that changed nothing still counts — the remedy " +
				"is atlas_publish_catalog, which loses nothing. A product offered here but homed " +
				"in a catalogue you do not maintain is never reported as edited, because you " +
				"cannot read it to compare.",
			InputSchema: catalogIDArg("The catalogue to compare against its newest release."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get(withID(id, "/unpublished")))
			},
		},
		{
			Name: "atlas_import_catalog",
			Description: "Import a whole shop as one document: {catalogs, products, edges, processes, publish} — " +
				"exactly what atlas_export_catalog and atlas_export_catalog_products answer. Each " +
				"catalogue carries its id, texts, rank, languages, items (the product ids it offers), " +
				"groups (its audience), members and edges; each product carries the fields " +
				"atlas_save_catalog_product takes, including its homeCatalog. IDs are the document's " +
				"own and stable, so importing the same document again finds what the first import " +
				"created and CHANGES NOTHING: what is as the document has it is not written, and a " +
				"catalogue is released again only when the import changed it or a product it offers. " +
				"Work done on the server is never replaced unasked: a catalogue, product or process " +
				"that DIFFERS from the server's is written only when named in `overwrite` and left as " +
				"it is when named in `keep` (refs catalog:<id>, product:<id>, process:<id>, or * for " +
				"every one the other list does not name); one in neither stops the import with 409, " +
				"`undecided` and the plan. Pass dryRun:true first to see the plan — every artifact " +
				"with its status (new, unchanged, changed) — and ask the person which changes to take. " +
				"Pass `into` to import a document of PRODUCTS ALONE into a catalogue you " +
				"maintain: every product is offered there, one new to this server is homed there, one " +
				"it already has keeps its home, and the document's edges are added to that catalogue. " +
				"`processes` ({id, xml} each) are deployed BEFORE the catalogue is written and need the " +
				"modeler role as well; one already deployed with the same model is left unchanged, and " +
				"a catalogue refused after they deployed leaves them deployed. ALL OR NOTHING " +
				"otherwise: every id, every catalogue you must maintain and — with publish:true — every " +
				"publish problem is checked before anything is written; a refusal writes nothing and " +
				"lists every problem with its subject (catalog:<id>, product:<id>, process:<id>). " +
				"Returns {created, updated, releases, deployed, unchanged, artifacts}. A theme, a logo " +
				"and pictures are not part of a document.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"catalogs": map[string]any{"type": "array", "items": map[string]any{"type": "object"},
						"description": "The catalogues, each with its id. None when importing into a catalogue"},
					"products": map[string]any{"type": "array", "items": map[string]any{"type": "object"},
						"description": "The products, each with its id and — unless imported into a catalogue — its homeCatalog"},
					"edges": map[string]any{"type": "array", "items": map[string]any{"type": "object"},
						"description": "Edges between the document's products, {from, to, kind}; only with into"},
					"processes": map[string]any{"type": "array", "items": map[string]any{"type": "object"},
						"description": "BPMN models the products are bound to, {id, xml} each, deployed first"},
					"publish": map[string]any{"type": "boolean",
						"description": "Publish a release of every catalogue in the document once it is written"},
					"into": stringProp("Import the document's products into this existing catalogue you maintain"),
					"dryRun": map[string]any{"type": "boolean",
						"description": "Answer the plan — every artifact with its status and outcome — and write nothing"},
					"overwrite": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
						"description": "Refs of changed artifacts to replace with the document's (catalog:<id>, product:<id>, process:<id>, or *)"},
					"keep": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
						"description": "Refs of changed artifacts to leave as the server has them (or *)"},
				},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				body, err := json.Marshal(map[string]any{
					"catalogs": args["catalogs"], "products": args["products"], "edges": args["edges"],
					"processes": args["processes"], "publish": args["publish"] == true,
				})
				if err != nil {
					return "", err
				}
				q := url.Values{}
				if into, _ := args["into"].(string); into != "" {
					q.Set("into", into)
				}
				if args["dryRun"] == true {
					q.Set("dryRun", "true")
				}
				for _, list := range []string{"overwrite", "keep"} {
					if refs := stringList(args[list]); len(refs) > 0 {
						q.Set(list, strings.Join(refs, ","))
					}
				}
				path := "/api/v1/catalogs/import"
				if len(q) > 0 {
					path += "?" + q.Encode()
				}
				return asText(c.post(path, "application/json", body))
			},
		},
		{
			Name: "atlas_export_catalog",
			Description: "Export a catalogue you maintain as the document atlas_import_catalog takes: " +
				"the catalogue with every product it maintains or offers, without what belongs to " +
				"this installation (owner, revisions, times, theme, logo, pictures). With " +
				"processes:true it carries the BPMN of every process the products are bound to, and " +
				"names any this server has not deployed under missingProcesses. Use it to move a " +
				"catalogue to another server, or to keep it as a reviewable file.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":        stringProp("The catalogue to export."),
					"processes": map[string]any{"type": "boolean", "description": "Carry the processes the products are bound to"},
				},
				"required": []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				suffix := "/document"
				if args["processes"] == true {
					suffix += "?processes=true"
				}
				return asText(c.get(withID(id, suffix)))
			},
		},
		{
			Name: "atlas_export_catalog_products",
			Description: "Export chosen products whose home you maintain, with the edges between them, " +
				"as a document to import into another catalogue with atlas_import_catalog and `into`. " +
				"It carries no catalogue. With processes:true it carries the processes the products " +
				"are bound to, as atlas_export_catalog does.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
						"description": "The product ids to export"},
					"processes": map[string]any{"type": "boolean", "description": "Carry the processes the products are bound to"},
				},
				"required": []any{"ids"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				raw, _ := args["ids"].([]any)
				var ids []string
				for _, v := range raw {
					if id, ok := v.(string); ok && id != "" {
						ids = append(ids, url.QueryEscape(id))
					}
				}
				if len(ids) == 0 {
					return "", fmt.Errorf("ids: name at least one product")
				}
				path := "/api/v1/catalog-products/document?ids=" + strings.Join(ids, ",")
				if args["processes"] == true {
					path += "&processes=true"
				}
				return asText(c.get(path))
			},
		},
		{
			Name: "atlas_import_catalog_archimate",
			Description: "Derive catalogue drafts from an ArchiMate Open Exchange model: Products " +
				"and Business Services become products, compositions become integral parts and " +
				"aggregations optional ones. Everything arrives as a DRAFT and nothing becomes " +
				"orderable — the bindings, approval rules and texts still have to be filled in " +
				"with atlas_save_catalog_product. A product already stored is LEFT AS IT IS and " +
				"reported as skipped: the model is where a catalogue starts, not something it " +
				"follows, so a second import cannot undo work somebody did after the first.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":  stringProp("The catalogue to import into. It must already exist."),
					"xml": stringProp("The full ArchiMate Open Exchange XML document."),
				},
				"required": []any{"id", "xml"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				model, err := argString(args, "xml")
				if err != nil {
					return "", err
				}
				return asText(c.post(withID(id, "/import"), "application/xml", []byte(model)))
			},
		},
		{
			Name: "atlas_catalog_deletion",
			Description: "Read what deleting a catalogue FOR GOOD would remove, without removing " +
				"anything: its releases, its brand mark and every product whose home it is; the " +
				"catalogues that would stop offering those products; the orders that would be " +
				"deleted and those that stay with lines withdrawn; how many running instances " +
				"would be cancelled and how many holds of how many people would leave the " +
				"inventory; the processes that stay deployed; and `warnings` to read. `enabled` " +
				"says whether this server allows the purge — it is on unless the server was " +
				"started with --catalogue-purge=false, which a production installation should " +
				"be. Administrators only. Call it before atlas_delete_catalog and " +
				"show the person the warnings.",
			InputSchema: catalogIDArg("The catalogue whose deletion to preview."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get(withID(id, "/deletion")))
			},
		},
		{
			Name: "atlas_delete_catalog",
			Description: "Delete a catalogue FOR GOOD, with everything atlas_catalog_deletion " +
				"names: releases, its own products, the orders placed from it, the running " +
				"instances working them (cancelled — what they did in a target system is NOT " +
				"undone) and the holds they granted (taken out of the inventory with NO " +
				"deprovisioning). There is no undo. Meant for development and test installations; " +
				"refused with 403 on a server started with --catalogue-purge=false, and on " +
				"production a product is withdrawn instead. Administrators only. `confirm` must " +
				"repeat the catalogue id. Only call this when the person asked for this catalogue " +
				"to be deleted and has seen the preview.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":      stringProp("The catalogue to delete."),
					"confirm": stringProp("The catalogue id again. Anything else deletes nothing."),
				},
				"required": []any{"id", "confirm"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				confirm, err := argString(args, "confirm")
				if err != nil {
					return "", err
				}
				return asText(c.del(withID(id, "?confirm="+url.QueryEscape(confirm))))
			},
		},
		{
			Name: "atlas_release_pruning",
			Description: "Read what pruning a catalogue's releases would delete, without deleting " +
				"anything: every release that is neither the newest (what the shop offers) nor " +
				"named by an order (whose approval, corrections, actions and reports read it " +
				"back), and every release that stays with why (`newest` or `orders`). A catalogue " +
				"that is published often accumulates hundreds of releases. Administrators only. " +
				"Call it before atlas_prune_releases and tell the person how many would go.",
			InputSchema: catalogIDArg("The catalogue whose releases to preview pruning."),
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get(withID(id, "/releases/pruning")))
			},
		},
		{
			Name: "atlas_prune_releases",
			Description: "Prune a catalogue's releases: delete every release atlas_release_pruning " +
				"names, which is every release that is neither the newest nor named by an " +
				"order. Permanent — a pruned release cannot be restored — but it touches no " +
				"order, running instance or hold, and the shop keeps offering the newest. " +
				"Administrators only. `confirm` must repeat the catalogue id. Only call this when " +
				"the person asked for the old releases to be removed.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":      stringProp("The catalogue whose releases to prune."),
					"confirm": stringProp("The catalogue id again. Anything else deletes nothing."),
				},
				"required": []any{"id", "confirm"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				confirm, err := argString(args, "confirm")
				if err != nil {
					return "", err
				}
				return asText(c.post(withID(id, "/releases/pruning?confirm="+url.QueryEscape(confirm)), "application/json", nil))
			},
		},
		{
			Name: "atlas_catalog_product_deletion",
			Description: "Read what deleting a product FOR GOOD would remove, without removing " +
				"anything: the catalogues that would stop offering it, the orders of nothing but " +
				"it, the orders that stay with its lines withdrawn, how many running instances " +
				"would be cancelled and holds removed, the catalogues whose published release " +
				"still offers it until they are published again, and `warnings`. `enabled` says " +
				"whether this server allows the purge (refused after --catalogue-purge=false; " +
				"meant for development and test installations). Administrators only. To take a product off sale on " +
				"production, save it with state \"withdrawn\" instead.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"id": stringProp("The product id.")},
				"required":   []any{"id"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/catalog-products/" + url.PathEscape(id) + "/deletion"))
			},
		},
		{
			Name: "atlas_delete_catalog_product",
			Description: "Delete a product FOR GOOD, with everything " +
				"atlas_catalog_product_deletion names. There is no undo. Meant for development and " +
				"test installations; refused with 403 on a server started with " +
				"--catalogue-purge=false. On production withdraw it with atlas_save_catalog_product " +
				"and state \"withdrawn\". Administrators only. `confirm` must repeat the product " +
				"id. Only call this when the person asked for this product to be deleted and has " +
				"seen the preview.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":      stringProp("The product to delete."),
					"confirm": stringProp("The product id again. Anything else deletes nothing."),
				},
				"required": []any{"id", "confirm"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				id, err := argString(args, "id")
				if err != nil {
					return "", err
				}
				confirm, err := argString(args, "confirm")
				if err != nil {
					return "", err
				}
				return asText(c.del("/api/v1/catalog-products/" + url.PathEscape(id) +
					"?confirm=" + url.QueryEscape(confirm)))
			},
		},
		{
			Name: "atlas_catalog_products_withdrawal",
			Description: "Read what withdrawing SEVERAL products at once would change, without " +
				"changing anything: the products that would be set to withdrawn and those that are " +
				"already, the catalogues you may change that would stop offering them (removedFrom), " +
				"the catalogues you only read that go on offering them and cannot be published until " +
				"their maintainer takes them out (leftIn), the catalogues whose published release " +
				"goes on offering them until published again (stillOffered), and `warnings`. This is " +
				"how products are taken off sale on a production installation: nothing is deleted.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
						"description": "The product ids to withdraw."},
				},
				"required": []any{"ids"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				ids, err := purgeProductIDs(args)
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/catalog-products/withdrawal?ids=" + ids))
			},
		},
		{
			Name: "atlas_withdraw_catalog_products",
			Description: "Withdraw SEVERAL products at once: each is set to withdrawn and taken out " +
				"of the offer of every catalogue you may change, with the relations that name it, so " +
				"those catalogues can be published again. Nothing is published — call " +
				"atlas_publish_catalog afterwards to take them out of the shop — and nothing is " +
				"deleted: orders and held rights go on resolving through the products. All or " +
				"nothing: one product that does not exist or whose home you may not change refuses " +
				"the whole call. Call atlas_catalog_products_withdrawal first and show the person " +
				"what it says.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
						"description": "The product ids to withdraw."},
				},
				"required": []any{"ids"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				ids, err := purgeProductIDs(args)
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/catalog-products/withdrawal?ids="+ids, "application/json", nil))
			},
		},
		{
			Name: "atlas_catalog_products_deletion",
			Description: "Read what deleting SEVERAL products FOR GOOD in one purge would remove, " +
				"without removing anything: the plan atlas_catalog_product_deletion answers, for " +
				"all of `ids` together. One purge is not the same as one product after the other: " +
				"an order carrying nothing but products named here goes whole. `missing` names " +
				"the ids no product has, `confirm` is what atlas_delete_catalog_products has to " +
				"repeat (how many ids were named), and `enabled` says whether this server allows " +
				"the purge (refused after --catalogue-purge=false; meant for development and " +
				"test installations). Administrators only.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
						"description": "The product ids whose deletion to preview."},
				},
				"required": []any{"ids"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				ids, err := purgeProductIDs(args)
				if err != nil {
					return "", err
				}
				return asText(c.get("/api/v1/catalog-products/deletion?ids=" + ids))
			},
		},
		{
			Name: "atlas_delete_catalog_products",
			Description: "Delete SEVERAL products FOR GOOD in one purge, with everything " +
				"atlas_catalog_products_deletion names. There is no undo. Meant for development " +
				"and test installations; refused with 403 on a server started with " +
				"--catalogue-purge=false. On production withdraw each with " +
				"atlas_save_catalog_product and state \"withdrawn\". Administrators only. " +
				"`confirm` must be how many ids are named. An id no product has is answered in " +
				"`missing` and deletes nothing, so the same call can be repeated after a failure. " +
				"Only call this when the person asked for exactly these products to be deleted " +
				"and has seen the preview.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
						"description": "The products to delete."},
					"confirm": map[string]any{"type": "integer",
						"description": "How many ids are named. Anything else deletes nothing."},
				},
				"required": []any{"ids", "confirm"},
			},
			Handler: func(c *Client, args map[string]any) (string, error) {
				ids, err := purgeProductIDs(args)
				if err != nil {
					return "", err
				}
				confirm, err := argUint(args, "confirm")
				if err != nil {
					return "", err
				}
				return asText(c.post("/api/v1/catalog-products/deletion?ids="+ids+
					"&confirm="+strconv.FormatUint(confirm, 10), "application/json", nil))
			},
		},
	})
}

// markCatalogue marks every tool of this file as the catalogue's, in one place, so a
// tool added to the list above is withheld with the rest when the server switched
// the area off (ADR-0434).
func markCatalogue(tools []Tool) []Tool {
	for i := range tools {
		tools[i].Catalogue = true
	}
	return tools
}

// stringList reads an array argument of strings, skipping anything that is not a
// non-empty string.
func stringList(v any) []string {
	raw, _ := v.([]any)
	var out []string
	for _, e := range raw {
		if s, ok := e.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// productIconNames are the symbols the shop draws (api/catalog.Icons). Repeated
// here because this package does not import the server's; a test holds the two
// lists equal, so a symbol added to the shop reaches the schema or fails the build.
var productIconNames = []string{
	"user-cog", "users-group", "users", "user-shield", "user-search", "user-circle",
	"user-plus", "door-exit", "sitemap", "affiliate", "network", "server-2", "database",
	"fingerprint", "lock", "folder-cog", "device-laptop", "device-desktop", "device-mobile",
	"device-sim", "devices", "keyboard", "printer", "headset", "mail-cog", "mail-forward",
	"message-2", "id-badge-2", "shopping-cart-plus", "disc", "list-check",
	"presentation-analytics", "settings-cog", "chevrons-right", "file-text", "package",
}

func productIconEnum() []any {
	out := []any{""}
	for _, n := range productIconNames {
		out = append(out, n)
	}
	return out
}

// purgeProductIDs reads the `ids` of a call on several products — a purge or a
// withdrawal — as the query the route takes, each id once.
func purgeProductIDs(args map[string]any) (string, error) {
	raw, _ := args["ids"].([]any)
	var ids []string
	for _, v := range raw {
		if id, ok := v.(string); ok && id != "" {
			if e := url.QueryEscape(id); !slices.Contains(ids, e) {
				ids = append(ids, e)
			}
		}
	}
	if len(ids) == 0 {
		return "", fmt.Errorf("ids: name at least one product")
	}
	return strings.Join(ids, ","), nil
}
