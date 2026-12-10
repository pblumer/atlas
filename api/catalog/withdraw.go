package catalog

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/pblumer/atlas/api/httpapi"
)

// Withdrawing several products at once
// (ADR-draft-withdraw-several-products).
//
// A product is taken off sale by withdrawing it, never by deleting it: an order
// placed years ago and a right still held resolve through it (ADR-0312). Withdrawn
// one at a time through the ordinary save, that is two steps per product and the
// second is easy to miss — a catalogue that still offers a withdrawn product
// refuses to publish, so the state alone takes nothing off sale and blocks the
// publish that would.
//
// So withdrawing several products does both halves in one turn of the run loop:
// each product named is set to withdrawn, and every catalogue the caller may change
// stops offering it, with the relations that name it. A catalogue the caller may
// read and not change goes on offering it and is named in the answer, because its
// maintainer has to take it out before publishing again. Nothing is published: the
// shop goes on offering what its release froze until each catalogue is published
// again, and publishing carries every other unpublished change of that catalogue,
// which is its maintainer's to decide.
//
// The single save does the second half too: a product saved as withdrawn leaves
// the offers the caller may change (takeOutOfOffers), so the old two-step way and
// this one end in the same place.
//
// It is all or nothing. A product named that does not exist, or whose home the
// caller may not change, refuses the whole request before anything is written: a
// list with one wrong entry is a list somebody should read again. Nothing here
// touches an order, an instance or a held right, and withdrawing a product twice
// changes nothing the second time.

// WithdrawOffer is a catalogue and the products named that it offers.
type WithdrawOffer struct {
	Catalog  string   `json:"catalog"`
	Products []string `json:"products"`
	// Relations counts the edges of the catalogue that name one of the products
	// and go with it. Only set where the catalogue is changed.
	Relations int `json:"relations,omitempty"`
}

// WithdrawRelease is a catalogue whose published release carries products that
// are withdrawn. The shop offers them until that catalogue is published again.
type WithdrawRelease struct {
	Catalog  string   `json:"catalog"`
	Release  string   `json:"release"`
	Products []string `json:"products"`
}

// WithdrawPlan is what withdrawing several products changes, answered before it
// acts (Done false) and after it has (Done true). Lists are never null.
type WithdrawPlan struct {
	Done bool `json:"done"`
	// Products are the products set to withdrawn; Already those that were
	// withdrawn before and are only taken out of the offers.
	Products []string `json:"products"`
	Already  []string `json:"already"`
	// RemovedFrom are the catalogues that stop offering the products; LeftIn those
	// the caller may read and not change, which go on offering them and cannot be
	// published until their maintainer takes them out.
	RemovedFrom []WithdrawOffer `json:"removedFrom"`
	LeftIn      []WithdrawOffer `json:"leftIn"`
	// StillOffered are the catalogues whose published release goes on offering
	// the products until they are published again.
	StillOffered []WithdrawRelease `json:"stillOffered"`
	// Warnings say in sentences what the lists mean for whoever confirms.
	Warnings []string `json:"warnings"`
}

// withdrawRefusal is why a withdrawal is refused whole.
type withdrawRefusal struct {
	status  int
	message string
	// held, with heldIn and subject, is a catalogue maintained in another system.
	held    *Maintainer
	heldIn  string
	subject string
}

// HandleWithdrawal serves GET /api/v1/catalog-products/withdrawal?ids=a,b: what
// withdrawing the products named would change. Nothing is changed.
func (s *Service) HandleWithdrawal(w http.ResponseWriter, r *http.Request) {
	s.withdraw(w, r, false)
}

// HandleWithdraw serves POST /api/v1/catalog-products/withdrawal?ids=a,b: the
// products named are withdrawn and taken out of the offer of every catalogue the
// caller may change.
func (s *Service) HandleWithdraw(w http.ResponseWriter, r *http.Request) {
	s.withdraw(w, r, true)
}

func (s *Service) withdraw(w http.ResponseWriter, r *http.Request, apply bool) {
	var ids []string
	seen := map[string]bool{}
	for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		httpapi.Error(w, http.StatusBadRequest, "name the products to withdraw: ?ids=a,b")
		return
	}
	sort.Strings(ids)

	p := httpapi.PrincipalFrom(r.Context())
	var (
		plan    WithdrawPlan
		refused *withdrawRefusal
		opErr   error
	)
	// One turn of the loop for the plan and the writes: a catalogue changed between
	// the two would otherwise be written back as it was read.
	s.loop.Do(func() {
		plan, refused, opErr = s.withdrawOnLoop(ids, p, apply)
	})
	switch {
	case opErr != nil:
		httpapi.Error(w, http.StatusInternalServerError, "withdraw products: "+opErr.Error())
	case refused != nil && refused.held != nil:
		RefuseHeld(w, refused.subject, refused.heldIn, refused.held)
	case refused != nil:
		httpapi.Error(w, refused.status, refused.message)
	default:
		httpapi.JSON(w, http.StatusOK, plan)
	}
}

// withdrawOnLoop plans a withdrawal and, with apply, carries it out. It runs on the
// run loop.
func (s *Service) withdrawOnLoop(ids []string, p *httpapi.Principal, apply bool) (WithdrawPlan, *withdrawRefusal, error) {
	plan := WithdrawPlan{Products: []string{}, Already: []string{}, RemovedFrom: []WithdrawOffer{},
		LeftIn: []WithdrawOffer{}, StillOffered: []WithdrawRelease{}, Warnings: []string{}}

	cats, err := s.store.Catalogs()
	if err != nil {
		return plan, nil, err
	}
	byID := map[string]Catalog{}
	for _, c := range cats {
		byID[c.ID] = c
	}

	// Every product is checked before any is written. A product whose home the
	// caller cannot see reads as absent, as it does to the save and the export.
	gone := map[string]bool{}
	var items []Item
	for _, id := range ids {
		it, found, err := s.store.Item(id)
		if err != nil {
			return plan, nil, err
		}
		home, known := byID[it.HomeCatalog]
		if !found || !known || !s.mayRead(home, p) {
			return plan, &withdrawRefusal{status: http.StatusNotFound, message: "no product " + id +
				"; nothing was withdrawn"}, nil
		}
		allowed, held := s.mayWrite(home, p)
		if !allowed {
			return plan, &withdrawRefusal{status: http.StatusForbidden, message: "not an editor of catalogue " +
				home.ID + ", the home of product " + id + "; nothing was withdrawn"}, nil
		}
		if held != nil {
			return plan, &withdrawRefusal{held: held, heldIn: home.ID,
				subject: "product " + id + " of catalogue " + home.ID}, nil
		}
		gone[id] = true
		items = append(items, it)
		if it.State == StateWithdrawn {
			plan.Already = append(plan.Already, id)
		} else {
			plan.Products = append(plan.Products, id)
		}
	}

	// The catalogues that offer them: changed where the caller may, named where
	// the caller may only read, and left out where the caller may not even see.
	var changed []Catalog
	for _, c := range cats {
		if !s.mayRead(c, p) {
			continue
		}
		// What the shop offers is the release, which may carry a product the
		// catalogue itself stopped offering since.
		newest, err := s.store.NewestReleasesOf(c.ID, 1)
		if err != nil {
			return plan, nil, err
		}
		if len(newest) > 0 {
			var carried []string
			for _, it := range newest[0].Items {
				if gone[it.ID] {
					carried = append(carried, it.ID)
				}
			}
			if len(carried) > 0 {
				sort.Strings(carried)
				plan.StillOffered = append(plan.StillOffered,
					WithdrawRelease{Catalog: c.ID, Release: newest[0].ID, Products: carried})
			}
		}

		next, lost := StripProducts(c, gone)
		if len(lost) == 0 {
			continue
		}
		if allowed, held := s.mayWrite(c, p); !allowed || held != nil {
			plan.LeftIn = append(plan.LeftIn, WithdrawOffer{Catalog: c.ID, Products: lost})
			continue
		}
		plan.RemovedFrom = append(plan.RemovedFrom, WithdrawOffer{Catalog: c.ID, Products: lost,
			Relations: len(c.Edges) - len(next.Edges)})
		changed = append(changed, next)
	}
	sort.Slice(plan.RemovedFrom, func(a, b int) bool { return plan.RemovedFrom[a].Catalog < plan.RemovedFrom[b].Catalog })
	sort.Slice(plan.LeftIn, func(a, b int) bool { return plan.LeftIn[a].Catalog < plan.LeftIn[b].Catalog })
	sort.Slice(plan.StillOffered, func(a, b int) bool { return plan.StillOffered[a].Catalog < plan.StillOffered[b].Catalog })
	plan.explain()

	if !apply {
		return plan, nil, nil
	}
	// The catalogues first: stopped after them, the products are still active and
	// merely offered nowhere, which publishes; stopped the other way round, a
	// catalogue would offer a withdrawn product and refuse to publish. Either way
	// the same request finishes the work.
	now := s.now()
	for _, c := range changed {
		c.Revision++
		c.UpdatedAt = now
		if err := s.store.SaveCatalog(c); err != nil {
			return plan, nil, err
		}
	}
	for _, it := range items {
		if it.State == StateWithdrawn {
			continue
		}
		it.State = StateWithdrawn
		it.Revision++
		it.UpdatedAt = now
		if err := s.store.SaveItem(it); err != nil {
			return plan, nil, err
		}
	}
	plan.Done = true
	return plan, nil, nil
}

// explain fills in the warnings.
func (p *WithdrawPlan) explain() {
	warn := func(format string, args ...any) { p.Warnings = append(p.Warnings, fmt.Sprintf(format, args...)) }
	warn("Withdrawn products are kept: orders placed and rights held go on resolving through " +
		"them, and nothing running is stopped. A product is offered again by setting it to active " +
		"and adding it to a catalogue.")
	for _, so := range p.StillOffered {
		warn("The shop goes on offering %s from catalogue %s until it is published again (release %s).",
			strings.Join(so.Products, ", "), so.Catalog, so.Release)
	}
	relations := 0
	for _, o := range p.RemovedFrom {
		relations += o.Relations
	}
	if relations > 0 {
		warn("%d relation(s) that name one of these products are removed with them, a requirement "+
			"another product had on one of them included. They are not restored when a product is "+
			"offered again.", relations)
	}
	for _, o := range p.LeftIn {
		warn("Catalogue %s goes on offering %s, because you may not change it. It cannot be "+
			"published again until its maintainer takes them out.", o.Catalog, strings.Join(o.Products, ", "))
	}
}

// takeOutOfOffers removes the products from every catalogue the caller may change,
// with the edges that name them, advancing each changed catalogue's revision. A
// catalogue the caller may only read, may not see, or that is maintained in
// another system is left alone. It runs on the run loop.
func (s *Service) takeOutOfOffers(gone map[string]bool, p *httpapi.Principal, now int64) error {
	cats, err := s.store.Catalogs()
	if err != nil {
		return err
	}
	for _, c := range cats {
		next, lost := StripProducts(c, gone)
		if len(lost) == 0 || !s.mayRead(c, p) {
			continue
		}
		if allowed, held := s.mayWrite(c, p); !allowed || held != nil {
			continue
		}
		next.Revision++
		next.UpdatedAt = now
		if err := s.store.SaveCatalog(next); err != nil {
			return err
		}
	}
	return nil
}
