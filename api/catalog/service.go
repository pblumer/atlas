package catalog

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/pblumer/atlas/api/httpapi"
	"github.com/pblumer/atlas/api/runloop"
	"github.com/pblumer/atlas/limits"
)

// The catalogue's HTTP surface (ADR-0147: an API area is a service, not more
// Server methods).
//
// The single-writer boundary is the [runloop.Loop] this service holds. Every
// store access goes through it and nothing else, which is invariant I3 — and it
// is the one thing a review of this package has to check line by line. Nothing
// here is engine state: a catalogue is authored, never executed, so none of it
// reaches the event log, the processor or recovery.

// Service is the catalogue API area.
type Service struct {
	loop  *runloop.Loop
	store *Store
	// now is injected so tests are deterministic and so the one place a timestamp
	// is read stays visible.
	now func() int64
	// admin answers whether a principal administers the instance. It is a function
	// rather than a role name so this package never carries a second copy of the
	// role vocabulary — a list kept in two places is a list that eventually
	// disagrees with itself.
	// admin answers "does this caller pass as an administrator here". It is called
	// with a **nil principal** when nobody is signed in, so every implementation
	// must be nil-safe — and the server's says yes in that case, because with
	// enforcement off there is nobody to be rather than nobody who may.
	admin func(*httpapi.Principal) bool

	// refreshRuns is the progress of each catalogue's content refresh, kept in
	// memory for the status route (refreshrun.go).
	refreshRuns refreshRuns

	// Limits are the installation's resource budgets. New sets them to
	// [limits.Default]; the server overwrites them with its own once it has read
	// the environment.
	Limits limits.Limits

	// Approvers resolves an approval rule's reference to somebody, for the report
	// in approverreport.go. It is a settable field for the reason Limits is: the
	// accounts and the groups belong to the server, which builds this service
	// before it has them.
	//
	// Nil is a real state and not a bug — a Service built by a test that does not
	// care about approvals has none — so the report refuses rather than guessing.
	// Both guesses are available and both are worse than a refusal: every
	// reference unresolvable reports the whole catalogue as broken, and every one
	// resolvable reports a clean estate nobody checked.
	Approvers ApproverLookup

	// Processes answers what is deployed and what is worked, for the report in
	// fulfilmentreport.go. Settable for Approvers' reason and nil for Approvers'
	// reason: the deployments and the workers belong to the server, and a Service
	// built without them refuses the report rather than guessing at it.
	Processes ProcessLookup

	// EntryPoints answers which start events a deployed process has, so publishing
	// can refuse a lifecycle binding that names one it does not (ADR-0425). Nil
	// skips that check, for the reason Processes may be nil.
	EntryPoints EntryPointLookup

	// Forms answers which fields a configuration form has, so publishing can refuse
	// one that names a field after a variable the order sets itself
	// (ADR-0441). Nil skips that check.
	Forms FormFieldLookup

	// Personal answers which variables a deployed process declares personal data,
	// so publishing can warn about an answer that would reach it in the clear
	// (AnswerWarnings). Nil skips the warning.
	Personal PersonalLookup

	// Capabilities reads the capability register, so publishing a structured
	// catalogue can hold its category and product group to it and word them from
	// it (ADR-0524). Nil refuses the publish of a
	// structured catalogue rather than skipping the check: a heading that was never
	// checked must not read as one that was. A catalogue that has not opted in
	// never asks.
	Capabilities CapabilityLookup

	// Models answers the BPMN a process id was deployed from, for an export that
	// carries the processes its products are bound to (export.go). Nil refuses
	// such an export rather than leaving the processes out unannounced.
	Models ProcessSource

	// Deployer deploys the processes an imported document carries (export.go).
	// Nil refuses such a document.
	Deployer ProcessDeployer

	// Baselines remembers what the last import of a document brought, so an import
	// tells a record edited here from one the document moved on (documentplan.go).
	// Nil remembers nothing: every difference is then a question.
	Baselines Baselines

	// Remainders counts the order lines a converted product left on its old
	// processes, for the fulfilment report (ADR-0427). Nil leaves the report's
	// remainder empty.
	Remainders RemainderLookup

	// Content reaches the configured content sources
	// (ADR-0491). Nil is an
	// installation with none, and it is the ordinary state: every route of the
	// binding then answers that none is configured, and nothing else changes.
	Content ContentSources

	// BindingChanged is told the source of a binding that was linked, refreshed
	// or removed, so the recheck watches the pages it now holds — and stops
	// watching the ones nothing holds any more — at once rather than at its next
	// sweep. Nil does nothing.
	BindingChanged func(source string)

	// Publisher answers the system a request comes through when it is a person's
	// grant for that system's shop, and empty strings otherwise
	// (ADR-0565). A function, as
	// admin is, so this package carries neither the scope vocabulary nor a reading of
	// a principal's scope: the server decides which grant that is. An import through
	// it marks the catalogues it writes as maintained in that system, and a write
	// through it to such a catalogue is that system's own. Nil is no such request
	// ever, so nothing is marked and every marked catalogue is held.
	Publisher func(p *httpapi.Principal) (client, name string)
}

// New builds the service. Every dependency is an explicit argument (ADR-0147).
func New(loop *runloop.Loop, store *Store, now func() int64, admin func(*httpapi.Principal) bool) *Service {
	return &Service{loop: loop, store: store, now: now, admin: admin, Limits: limits.Default()}
}

// budgets is how this service reads a ceiling. It defaults a Service built as a
// struct literal to [limits.Default], because the zero Limits is every ceiling at
// zero and a ceiling of zero admits nothing — a failure that looks like a bad
// request rather than like missing configuration. New always sets them.
func (s *Service) budgets() limits.Limits {
	if s.Limits == (limits.Limits{}) {
		return limits.Default()
	}
	return s.Limits
}

// mayEdit reports whether p may change this catalogue: the object axis of
// ADR-0278, checked where the action happens rather than at the boundary, because
// the boundary knows the role and not the catalogue.
//
// It reads nothing. A principal carries its roles and its group membership from
// login (ADR-0180), so this is a pure check — which is what lets it run inside the
// same run-loop closure as the write it guards, rather than needing a second
// rendezvous the loop cannot give it.
func (s *Service) mayEdit(c Catalog, p *httpapi.Principal) bool {
	// Asked first, and deliberately before the nil guard below: with enforcement
	// off there is no identity to carry, and every other area of Atlas reads that
	// as "everything is permitted" (Server.isAdmin, requireAdmin, the drawer's
	// mayUse). The catalogue read it as "nobody may do anything", so on a default
	// single-binary install a catalogue could be created and then never changed —
	// it answered 404 to its own author from the next request onward.
	if s.admin(p) {
		return true
	}
	// Fail closed: a request that arrived without an identity is not the owner of
	// a catalogue that happens to have none.
	if p == nil {
		return false
	}
	if c.OwnerID != "" && c.OwnerID == p.UserID {
		return true
	}
	return grantedRole(c, p) == RoleEditor
}

// mayShare reports whether p may change who else may maintain this catalogue.
//
// Narrower than mayEdit on purpose, and the distinction is ADR-0071's: an editor
// may read and write, the *owner* may read, write and share. Letting an editor
// rewrite the member list makes the grant self-amplifying — whoever is given
// editor can hand editor to anybody, and the owner's choice of who maintains their
// catalogue stops being the owner's. It is the same rule projects enforce with
// checkProjectRole(..., ScopeRoleOwner), and the catalogue was the one object that
// did not.
//
// Admin passes, as it passes everywhere.
func (s *Service) mayShare(c Catalog, p *httpapi.Principal) bool {
	if s.admin(p) {
		return true
	}
	if p == nil {
		return false
	}
	return c.OwnerID != "" && c.OwnerID == p.UserID
}

// grantedRole returns the strongest member role this principal holds on the
// catalogue, or "" for none. Editor outranks viewer, so a person granted both
// directly and through a group gets the stronger of the two rather than whichever
// entry happens to come first.
func grantedRole(c Catalog, p *httpapi.Principal) MemberRole {
	if p == nil {
		return ""
	}
	var best MemberRole
	for _, m := range c.Members {
		matches := false
		switch m.Ref.Type {
		case "user":
			matches = m.Ref.ID == p.UserID
		case "group":
			matches = p.InGroup(m.Ref.ID)
		}
		if !matches {
			continue
		}
		if m.Role == RoleEditor {
			return RoleEditor
		}
		if m.Role == RoleViewer {
			best = RoleViewer
		}
	}
	return best
}

// newID mints an opaque id with a self-describing prefix, so a bare id in a log
// or a URL says what kind of thing it is.
func newID(prefix string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}

// decodeBody reads a JSON body against the catalogue's budget for one and answers
// the refusal itself: 413 for a body past the budget, 400 for one that is not JSON.
func (s *Service) decodeBody(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(httpapi.LimitBody(w, r, s.budgets().ModelUpload)).Decode(into); err != nil {
		if httpapi.BodyTooLarge(w, err) {
			return false
		}
		httpapi.Error(w, http.StatusBadRequest, "malformed JSON body: "+err.Error())
		return false
	}
	return true
}

// HandleListCatalogs lists the catalogues the caller maintains, lowest rank
// first. It is the maintenance sight, not the portal one: being the audience for
// a catalogue puts nothing in this list, and GET /shop/catalog answers that
// question instead. A customer must not learn from a listing which other
// customers exist.
func (s *Service) HandleListCatalogs(w http.ResponseWriter, r *http.Request) {
	p := httpapi.PrincipalFrom(r.Context())
	out := []Catalog{}
	var loadErr error
	s.loop.Do(func() {
		var all []Catalog
		if all, loadErr = s.store.Catalogs(); loadErr != nil {
			return
		}
		for _, c := range all {
			if s.mayEdit(c, p) {
				out = append(out, c)
			}
		}
	})
	if loadErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "list catalogues: "+loadErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// HandleCreateCatalog creates one.
func (s *Service) HandleCreateCatalog(w http.ResponseWriter, r *http.Request) {
	var in Catalog
	if !s.decodeBody(w, r, &in) {
		return
	}
	// Refused here and never on the way out: an installation already carrying a
	// tag that is not one has to be able to open the catalogue and correct it.
	if why := LanguageListProblem(in.Languages); why != "" {
		httpapi.Error(w, http.StatusBadRequest, why)
		return
	}
	id, err := newID("cat")
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "mint id: "+err.Error())
		return
	}
	in.ID = id
	// Revision 1, so there is always a revision to state: a catalogue at zero
	// would read as "no precondition available" from the moment it existed.
	in.Revision = 1
	in.CreatedAt, in.UpdatedAt = s.now(), s.now()
	if p := httpapi.PrincipalFrom(r.Context()); p != nil {
		in.OwnerID = p.UserID
	}

	var saveErr error
	s.loop.Do(func() { saveErr = s.store.SaveCatalog(in) })
	if saveErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "save catalogue: "+saveErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusCreated, in)
}

// HandleGetCatalog reads one. A missing catalogue is 404 rather than an empty
// object: a reader has to be able to tell "no such catalogue" from "a catalogue
// with nothing in it".
func (s *Service) HandleGetCatalog(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p := httpapi.PrincipalFrom(r.Context())
	var (
		got     Catalog
		found   bool
		loadErr error
	)
	s.loop.Do(func() {
		if got, found, loadErr = s.store.Catalog(id); loadErr != nil || !found {
			return
		}
		// A catalogue somebody may not see reads as absent. A refusal that
		// distinguishes "not yours" from "no such thing" answers the question it
		// was meant to withhold.
		found = s.mayRead(got, p)
	})
	switch {
	case loadErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "read catalogue: "+loadErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no catalogue "+id)
	default:
		httpapi.JSON(w, http.StatusOK, got)
	}
}

// catalogUpdate is what may be changed about an existing catalogue. Its id, and
// when it was created, are not among them.
type catalogUpdate struct {
	Texts     map[string]string `json:"texts,omitempty"`
	Rank      *int              `json:"rank,omitempty"`
	Languages []string          `json:"languages,omitempty"`
	Items     []string          `json:"items,omitempty"`
	Groups    []string          `json:"groups,omitempty"`
	Members   []Member          `json:"members,omitempty"`
	// ReportingGroups replaces the customer responsibles whole; an empty list
	// clears them. Like Members, only whoever may share the catalogue sets it.
	ReportingGroups []string `json:"reportingGroups,omitempty"`
	// Edges are the structure and precedence between the items this catalogue
	// offers. They live with the catalogue because they are what its release is
	// computed from.
	Edges []Edge `json:"edges,omitempty"`
	// Revision is the precondition: the revision the caller read. Zero states none
	// and writes unconditionally. See [Catalog.Revision] for why a partial patch
	// needs one at all — the three list fields above are replaced whole, and the
	// callers that send them compute the new list from a snapshot.
	Revision int64 `json:"revision,omitempty"`
	// Structured turns declared structure on or off
	// (ADR-0524). A pointer, like Rank, so a patch that
	// does not mention it leaves it where it is.
	Structured *bool `json:"structured,omitempty"`
}

// HandleUpdateCatalog changes what a catalogue offers.
func (s *Service) HandleUpdateCatalog(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var in catalogUpdate
	if !s.decodeBody(w, r, &in) {
		return
	}

	// Before the authority check and before the loop, because it is a statement
	// about the request and needs nothing that is stored. This is the way the live
	// bad tag was actually written: the catalogue existed first and the language
	// was added later.
	if in.Languages != nil {
		if why := LanguageListProblem(in.Languages); why != "" {
			httpapi.Error(w, http.StatusBadRequest, why)
			return
		}
	}

	p := httpapi.PrincipalFrom(r.Context())
	var (
		got         Catalog
		found       bool
		allowed     bool
		held        *Maintainer
		mayNotShare bool
		stale       bool
		unknownItem string
		loadErr     error
	)
	s.loop.Do(func() {
		got, found, loadErr = s.store.Catalog(id)
		if loadErr != nil || !found {
			return
		}
		// Not being allowed to see it hides it; being allowed to see but not
		// change it is a plain refusal, because by then its existence is no longer
		// the secret — only the authority is.
		if found = s.mayRead(got, p); !found {
			return
		}
		if allowed, held = s.mayWrite(got, p); !allowed || held != nil {
			return
		}
		// The precondition, checked after the authority and before anything is
		// applied: a caller who may not write this catalogue learns nothing about
		// which revision it is on, and a refused patch changes none of the fields
		// below rather than some of them.
		if in.Revision != 0 && in.Revision != got.Revision {
			stale = true
			return
		}
		if in.Texts != nil {
			got.Texts = in.Texts
		}
		if in.Rank != nil {
			got.Rank = *in.Rank
		}
		if in.Languages != nil {
			got.Languages = in.Languages
		}
		if in.Items != nil {
			// A catalogue cannot offer a product nobody has created. It could, and
			// the consequence arrived a long way from the cause: this write answered
			// 200 and the refusal appeared at the next publish, as "unknown item" —
			// against a catalogue the person had stopped thinking about, for an id
			// whose product reads as revision 0 because a stored product always
			// carries at least 1.
			//
			// Checked for existence and not for visibility. A product is referenced
			// by several catalogues and edited through exactly one, so refusing an
			// id whose home is elsewhere would forbid the sharing the model is built
			// around — and it would conceal nothing either way, since the caller
			// supplied the id.
			//
			// This does not move the proof out of publish (I5); publish still makes
			// it. It makes the same one earlier, where the mistake is still in front
			// of whoever made it.
			// Only what this write *adds*. A catalogue that already carries a
			// dangling id from before this rule has to stay repairable, and the
			// repair is a write of the list without it — which would be refused by
			// its own other damage if every entry were checked. Removing one of two
			// bad ids would then be impossible, and the only way out of a mistake
			// would be the one the rule is meant to prevent.
			had := make(map[string]bool, len(got.Items))
			for _, id := range got.Items {
				had[id] = true
			}
			for _, id := range in.Items {
				if had[id] {
					continue
				}
				_, exists, e := s.store.Item(id)
				if e != nil {
					loadErr = e
					return
				}
				if !exists {
					unknownItem = id
					return
				}
			}
			got.Items = in.Items
		}
		if in.Groups != nil {
			got.Groups = in.Groups
		}
		if in.Members != nil {
			// Sharing is the owner's, not an editor's (mayShare). Refused rather
			// than silently dropped: a maintainer who rewrote the list and was told
			// "saved" would believe a grant exists that does not.
			if !s.mayShare(got, p) {
				mayNotShare = true
				return
			}
			got.Members = in.Members
		}
		if in.ReportingGroups != nil {
			if !s.mayShare(got, p) {
				mayNotShare = true
				return
			}
			got.ReportingGroups = cleanGroups(in.ReportingGroups)
		}
		if in.Edges != nil {
			got.Edges = in.Edges
		}
		if in.Structured != nil {
			got.Structured = *in.Structured
		}
		got.Revision++
		got.UpdatedAt = s.now()
		loadErr = s.store.SaveCatalog(got)
	})
	switch {
	case loadErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "update catalogue: "+loadErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no catalogue "+id)
	case !allowed:
		httpapi.Error(w, http.StatusForbidden, "not an editor of catalogue "+id)
	case held != nil:
		RefuseHeld(w, "catalogue "+id, id, held)
	case stale:
		httpapi.Error(w, http.StatusConflict,
			"catalogue "+id+" changed since it was read; read it again, reapply the change "+
				"and state the revision you read")
	case mayNotShare:
		// Said plainly, because the difference is the point: this caller may change
		// the catalogue and may not change who else can.
		httpapi.Error(w, http.StatusForbidden,
			"changing who maintains catalogue "+id+" is the owner's; an editor may change the catalogue but not its member list")
	case unknownItem != "":
		httpapi.Error(w, http.StatusBadRequest,
			"catalogue "+id+" cannot offer "+unknownItem+" because no such product exists. "+
				"Create the product first, then offer it — a catalogue that offered it "+
				"anyway would be refused at its next publish, as \"unknown item\", a long "+
				"way from here")
	default:
		httpapi.JSON(w, http.StatusOK, got)
	}
}

// HandleListItems lists the products whose home catalogue the caller maintains.
// A product's rules — its approval, its process bindings — belong to whoever is
// responsible for it, and the portal reads what it may order from a release
// rather than from here.
func (s *Service) HandleListItems(w http.ResponseWriter, r *http.Request) {
	p := httpapi.PrincipalFrom(r.Context())
	out := []Item{}
	var loadErr error
	s.loop.Do(func() {
		var all []Item
		if all, loadErr = s.store.Items(); loadErr != nil {
			return
		}
		// One lookup per home catalogue rather than per product: a maintainer's
		// products share a handful of homes.
		seen := map[string]bool{}
		for _, it := range all {
			ok, known := seen[it.HomeCatalog]
			if !known {
				cat, found, e := s.store.Catalog(it.HomeCatalog)
				if e != nil {
					loadErr = e
					return
				}
				ok = found && s.mayEdit(cat, p)
				seen[it.HomeCatalog] = ok
			}
			if ok {
				out = append(out, it)
			}
		}
	})
	if loadErr != nil {
		httpapi.Error(w, http.StatusInternalServerError, "list products: "+loadErr.Error())
		return
	}
	httpapi.JSON(w, http.StatusOK, out)
}

// HandleSaveItem writes a product, creating or replacing it.
//
// The id comes from the caller rather than being minted here: a product is
// referred to by name in a model, an import and a catalogue's item list, so it
// is a chosen identifier and not an opaque one.
//
// # Replacing safely
//
// The write is a full replace, which is the right shape for the form that sends
// every field it rendered and the wrong shape for anything that changes one field
// of a record it read earlier: a concurrent change is overwritten with nothing to
// say it existed. So a caller may state the [Item.Revision] it read, and the write
// is refused as a conflict unless the stored record still carries it
// (ADR-0376). It is the rule the capability map
// already uses, spelled the same way, so a reader who knows one knows the other.
//
// Stating it is optional, and that is deliberate rather than a transition: the
// Console builds its body from form fields and knows no revision, so demanding
// one would be a breaking change to the surface that has no concurrency problem —
// a person editing a form is looking at what they are about to overwrite. The
// precondition is for the caller that is not a person.
func (s *Service) HandleSaveItem(w http.ResponseWriter, r *http.Request) {
	var in Item
	if !s.decodeBody(w, r, &in) {
		return
	}
	if in.ID == "" {
		// The id is the key the store files it under, so a blank one would
		// overwrite whatever else has a blank one.
		httpapi.Error(w, http.StatusBadRequest, "a product needs an id")
		return
	}
	// A reference's address reaches every reader of the shop, so a malformed one is
	// refused where it is written, and a valid one is stored in the form the shop
	// will open — what the Console shows after the save is what a reader is sent to
	// (ADR-0569 § 4). Publishing proves it again for drafts written another way.
	ref, refErr := normaliseReference(in.Reference)
	if refErr != nil {
		httpapi.Error(w, http.StatusBadRequest, refErr.Error())
		return
	}
	in.Reference = ref
	now := s.now()
	in.UpdatedAt = now

	// A product is referenced by several catalogues and changed through exactly
	// one — its home — so that a catalogue cannot alter a product another
	// catalogue depends on (ADR-0315). A home
	// that does not exist is refused rather than tolerated: a product belonging to
	// nothing is a product nobody is responsible for.
	//
	// Both sides are checked, and the losing one is the half that is easy to miss.
	// Changing a product is a write on the catalogue responsible for it *now*, not
	// on the one the request would like it to belong to — otherwise a product is
	// taken by writing it back under somebody else's home, while whoever was
	// responsible for it keeps carrying it and is never told.
	p := httpapi.PrincipalFrom(r.Context())
	var (
		home    Catalog
		homeOK  bool
		allowed bool
		held    *Maintainer
		heldIn  string
		stale   string
		bound   string
		opErr   error
	)
	s.loop.Do(func() {
		home, homeOK, opErr = s.store.Catalog(in.HomeCatalog)
		if opErr != nil || !homeOK {
			return
		}
		// A home the caller cannot see reads as absent, as everywhere else: a
		// refusal that says "it exists, just not for you" answers the question the
		// gate withholds.
		if homeOK = s.mayRead(home, p); !homeOK {
			return
		}
		if allowed, held = s.mayWrite(home, p); !allowed || held != nil {
			heldIn = home.ID
			return
		}

		// The losing side, when there is one. A product whose home no longer
		// resolves has nobody responsible for it, so demanding that side's
		// permission would freeze it forever — nobody can satisfy a check against
		// a catalogue that is not there. The gaining side is still checked, so
		// that is an adoption rather than a free-for-all.
		var (
			prev   Item
			prevOK bool
		)
		if prev, prevOK, opErr = s.store.Item(in.ID); opErr != nil {
			return
		}
		if prevOK && prev.HomeCatalog != in.HomeCatalog {
			was, wasOK, e := s.store.Catalog(prev.HomeCatalog)
			if e != nil {
				opErr = e
				return
			}
			if wasOK {
				// The losing side hides itself the same way: somebody who cannot
				// see the catalogue a product belongs to is told the product is
				// not there, not that it is somebody else's.
				if homeOK = s.mayRead(was, p); !homeOK {
					return
				}
				if allowed, held = s.mayWrite(was, p); !allowed || held != nil {
					heldIn = was.ID
					return
				}
			}
		}

		// The precondition, checked last of all: whether this product moved on
		// since the caller read it is only worth answering once the caller has
		// been established as somebody who may write it at all. Answering it
		// earlier would tell a stranger that a product they may not see exists
		// and which revision it is on, one guess at a time.
		if in.Revision != 0 && in.Revision != prev.Revision {
			// The two cases need different action from the caller, so they are not
			// told the same thing: one re-reads and reapplies, the other stops
			// claiming to replace a product that is not there.
			if !prevOK {
				stale = "product " + in.ID + " does not exist, so there is no revision of it " +
					"to replace; omit revision to create it"
			} else {
				stale = "product " + in.ID + " changed since it was read; " +
					"read it again, reapply the change and state the revision you read"
			}
			return
		}
		// While bound, the fields a source supplies are the source's
		// (ADR-0491, § 1).
		if in, bound = boundSave(prev, prevOK, in); bound != "" {
			return
		}
		in.Revision = prev.Revision + 1
		// When a product came to exist is the server's, as updatedAt is and as the
		// import has it: stamped from the clock when the product is created and
		// kept from then on, whatever the body says. A save replaces what the
		// product says, not its history. Taken from the body, it moved with every
		// save — reset to now by a caller that left it out, set to anything by one
		// that stated it, and rounded by every client that decodes JSON numbers as
		// doubles, the Console's form among them: Unix nanoseconds are past the 2^53
		// a double holds exactly. A product stored without one has no history to
		// keep and is stamped on its next save, as if it were created then.
		if prevOK && prev.CreatedAt != 0 {
			in.CreatedAt = prev.CreatedAt
		} else {
			in.CreatedAt = now
		}

		if opErr = s.store.SaveItem(in); opErr != nil {
			return
		}
		// Withdrawn through the save, a product leaves the offer of every
		// catalogue the caller may change, as the withdrawal of several does: a
		// catalogue still offering it would refuse to publish, and the publish is
		// what takes it out of the shop (ADR-draft-withdraw-several-products).
		if in.State == StateWithdrawn {
			opErr = s.takeOutOfOffers(map[string]bool{in.ID: true}, p, now)
		}
	})

	switch {
	case opErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "save product: "+opErr.Error())
	case !homeOK:
		httpapi.Error(w, http.StatusNotFound, "no home catalogue "+in.HomeCatalog)
	case !allowed:
		httpapi.Error(w, http.StatusForbidden, "not an editor of catalogue "+in.HomeCatalog)
	case held != nil:
		RefuseHeld(w, "product "+in.ID+" of catalogue "+heldIn, heldIn, held)
	case stale != "":
		httpapi.Error(w, http.StatusConflict, stale)
	case bound != "":
		httpapi.Error(w, http.StatusConflict, bound)
	default:
		httpapi.JSON(w, http.StatusOK, in)
	}
}

// HandlePublish validates a catalogue and writes the release.
//
// A refused publish writes nothing: the problems are the response, and a release
// is only created once every one of them is gone. Reporting them all at once is
// deliberate — an author who fixes one refusal per attempt is an author who
// eventually works around the gate.
func (s *Service) HandlePublish(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	relID, err := newID("rel")
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "mint id: "+err.Error())
		return
	}

	p := httpapi.PrincipalFrom(r.Context())
	var (
		rel       Release
		problems  []Problem
		found     bool
		allowed   bool
		held      *Maintainer
		opErr     error
		languages []string
	)
	s.loop.Do(func() {
		var cat Catalog
		if cat, found, opErr = s.store.Catalog(id); opErr != nil || !found {
			return
		}
		if found = s.mayRead(cat, p); !found {
			return
		}
		// Publishing is what makes a catalogue orderable, so it is a write on it
		// and needs the same authority as changing it.
		if allowed, held = s.mayWrite(cat, p); !allowed || held != nil {
			return
		}
		languages = cat.Languages
		var in Input
		if in, found, opErr = s.store.InputFor(id, cat.Edges); opErr != nil || !found {
			return
		}
		rel, problems = Publish(in)
		// Publishing reads only Atlas's own recheck record and never the source
		// (§ 9): a bound product goes into a release only while it is not
		// quarantined and a recheck passed within the last interval.
		if len(problems) == 0 {
			if problems, opErr = s.contentProblems(rel.Items); opErr != nil {
				return
			}
		}
	})
	// What is deployed is the server's to answer, on its own visit to the loop, so it
	// is asked between computing the release and saving it (ADR-0425). The release
	// saved is the one computed above: a catalogue edited in between is published by
	// its next publish, not folded into this one.
	if opErr == nil && found && allowed && held == nil && len(problems) == 0 {
		problems = append(LifecycleProblems(rel.Items, s.EntryPoints), OrderFormProblems(rel.Items, s.Forms)...)
		// The register is the server's too, read the same way: after the release is
		// computed and before it is saved. Its words are frozen in only once every
		// heading resolved.
		problems = append(problems, HeadingProblems(rel, s.Capabilities)...)
	}
	if opErr == nil && found && allowed && held == nil && len(problems) == 0 {
		if rel.Structured {
			WordHeadings(rel.Items, languages, s.Capabilities)
		}
		rel.ID, rel.CatalogID, rel.CreatedAt = relID, id, s.now()
		s.loop.Do(func() { opErr = s.store.SaveRelease(rel) })
	}

	switch {
	case opErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "publish: "+opErr.Error())
	case !found:
		httpapi.Error(w, http.StatusNotFound, "no catalogue "+id)
	case !allowed:
		httpapi.Error(w, http.StatusForbidden, "not an editor of catalogue "+id)
	case held != nil:
		RefuseHeld(w, "catalogue "+id, id, held)
	case len(problems) > 0:
		httpapi.JSON(w, http.StatusUnprocessableEntity, map[string]any{"problems": problems})
	default:
		// Published, and said what the release leaves exposed: a warning is not a
		// refusal, so it rides on the answer rather than standing in its way.
		httpapi.JSON(w, http.StatusCreated, publishedRelease{Release: rel, Warnings: AnswerWarnings(rel.Items, s.Forms, s.Personal)})
	}
}

// publishedRelease is a publish's answer: the release, and what it warns about.
type publishedRelease struct {
	Release
	Warnings []Problem `json:"warnings,omitempty"`
}

// HandleListReleases lists a catalogue's releases, newest first.
func (s *Service) HandleListReleases(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p := httpapi.PrincipalFrom(r.Context())
	// ?limit=n answers only the n newest releases, read without reading the rest
	// (releaseindex.go). The shop asks for one: the newest is the one it offers, and
	// a catalogue that is worked on has hundreds.
	limit := 0
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			httpapi.Error(w, http.StatusBadRequest, "limit must be a positive whole number")
			return
		}
		limit = n
	}
	out := []Release{}
	var (
		visible bool
		loadErr error
	)
	// Which sources let the shop link to a page, read before the loop: the
	// sources are visited through it themselves.
	linkInShop, err := s.linksInShop()
	if err != nil {
		httpapi.Error(w, http.StatusInternalServerError, "list releases: "+err.Error())
		return
	}
	s.loop.Do(func() {
		cat, found, e := s.store.Catalog(id)
		if e != nil {
			loadErr = e
			return
		}
		if visible = found && s.mayRead(cat, p); !visible {
			return
		}
		if out, loadErr = s.store.NewestReleasesOf(id, limit); loadErr != nil {
			return
		}
		out, loadErr = s.withholdReleases(out, linkInShop)
	})
	switch {
	case loadErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "list releases: "+loadErr.Error())
	case !visible:
		httpapi.Error(w, http.StatusNotFound, "no catalogue "+id)
	default:
		httpapi.JSON(w, http.StatusOK, out)
	}
}
