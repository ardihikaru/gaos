package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// The Contacts page (D-110, docs/designs/notify-links-contacts-automation-planner.md §6.4): the
// contact registry, with every destination masked, and the form that changes it for an auto-fix
// admin. Everyone signed in sees the table; only an admin sees the form, the Remove buttons, the
// task-tracker people the GitHub account field suggests, and masked task-tracker numbers on
// tracker-backed contacts (BR-63: the per-person directory is admin-only).

// buildContacts fills the Contacts view. productID is the request's ?product=, kept only when it
// names a product, so the form's select starts there.
func (s *server) buildContacts(r *http.Request, bo *BOView, products []Product, productID string) {
	bo.Title = "Contacts"
	bo.Sub = "Who receives GAOS's WhatsApp lines, and which ones. Destinations are shown masked; task-tracker numbers are shown masked to admins only."
	ss, _ := sessionOf(r)
	v := &ContactsView{Kinds: notifyKindDocs, CanEdit: ss.Email != "" && autoFixAdmin(ss.Email)}
	names := map[string]string{}
	for _, p := range products {
		names[p.ID] = p.Name
		v.Products = append(v.Products, ProductOption{ID: p.ID, Name: p.Name})
		if p.ID == productID {
			v.Product = p.ID
		}
	}
	// The filter: ?product= keeps that product's contacts and the all-products ones (they reach
	// that product too); ?q= matches the account or the name, case-insensitively.
	v.Query = clipEllipsis(strings.TrimSpace(r.URL.Query().Get("q")), 80)
	q := strings.ToLower(v.Query)
	v.ProductOpts = []AFOpt{{Value: "", Label: "All products", On: v.Product == ""}}
	for _, p := range products {
		v.ProductOpts = append(v.ProductOpts, AFOpt{Value: p.ID, Label: afLine(p.Name, 40), On: v.Product == p.ID})
	}
	v.ResetHref = "ui/bo/contacts"
	if cs, err := s.store.ListContacts(r.Context()); err == nil {
		v.Total = len(cs)
		for _, c := range cs {
			if v.Product != "" && c.ProductID != "" && c.ProductID != v.Product {
				continue
			}
			if q != "" && !strings.Contains(strings.ToLower(c.GitHubLogin), q) && !strings.Contains(strings.ToLower(c.DisplayName), q) {
				continue
			}
			row := ContactRow{ProductID: c.ProductID, ProductName: names[c.ProductID], Login: c.GitHubLogin, Name: c.DisplayName,
				Default: strings.TrimSpace(c.GitHubLogin) == DefaultRecipient, NotifyOn: c.NotifyOn}
			if strings.TrimSpace(c.Destination) == DestTracker {
				row.FromTracker = true
				if v.CanEdit && s.tracker != nil {
					row.Destination, row.TrackerNote = s.trackerContactDest(r.Context(), c.ProductID, c.GitHubLogin)
				}
			} else if v.CanEdit {
				row.Destination = maskDestinationAdmin(c.Destination)
			} else {
				row.Destination = maskDestination(c.Destination)
			}
			v.Rows = append(v.Rows, row)
		}
	}
	// D-097: the table is paged like every other back-office list, listPageSize rows a page; the
	// links keep ?product= so the form's select stays where it was.
	prod, query := v.Product, v.Query
	v.Pager = paginate(len(v.Rows), pageParam(r.URL.Query().Get("page")), listPageSize, func(n int) (string, string) {
		return contactsHref("ui/bo/contacts", prod, query, n), contactsHref("contacts", prod, query, n)
	})
	v.Pager.Label = "Contact pages"
	v.Rows = sliceFor(v.Rows, v.Pager)
	if v.CanEdit && s.tracker != nil {
		// D-118 §8: the people of every profile an enabled binding names, one per login; the
		// profile whose name sorts first wins a login two of them hold.
		seen := map[string]bool{}
		for _, name := range s.tracker.sortedNames() {
			if !s.tracker.named(r.Context(), name) {
				continue
			}
			for _, p := range s.tracker.conns[name].people.snapshot().People {
				l := strings.ToLower(strings.TrimSpace(p.GitHub))
				if p.Checked && l != "" && !seen[l] {
					seen[l] = true
					v.People = append(v.People, PersonOption{Login: p.GitHub, Name: p.Name})
				}
			}
		}
	}
	bo.Contacts = v
}

// contactsHref is the Contacts page's address: the product, the search, then the page.
func contactsHref(base, product, query string, page int) string {
	h := agentsHref(base, product, page)
	if query == "" {
		return h
	}
	sep := "?"
	if strings.Contains(h, "?") {
		sep = "&"
	}
	// The search goes before the page so a page link reads product, q, page.
	if i := strings.Index(h, "page="); i > 0 {
		return h[:i] + "q=" + url.QueryEscape(query) + "&" + h[i:]
	}
	return h + sep + "q=" + url.QueryEscape(query)
}

// trackerContactDest resolves a tracker-backed contact's destination for an auto-fix admin,
// returning either the informative masked WhatsApp number or a short status note ("no WhatsApp" /
// "not linked"). Numbers are read from the in-memory tracker directory and never stored (BR-63).
func (s *server) trackerContactDest(ctx context.Context, productID, login string) (masked, note string) {
	if s.tracker == nil || strings.TrimSpace(login) == "" {
		return "", ""
	}
	check := func(c *trackerConn) (trPerson, bool) {
		if c == nil || c.people == nil {
			return trPerson{}, false
		}
		return c.people.login(login)
	}
	if productID != "" {
		if m, err := s.store.Master(ctx, productID); err == nil {
			if b, ok := s.tracker.binding(m); ok {
				if c, ok := s.tracker.conn(b.Connection); ok {
					if p, found := check(c); found {
						if p.usable() {
							return maskDestinationAdmin(p.WhatsApp), ""
						}
						return "", "no WhatsApp"
					}
					return "", "not linked"
				}
			}
		}
		return "", "not linked"
	}
	hasEnabled := false
	for _, name := range s.tracker.sortedNames() {
		if !s.tracker.named(ctx, name) {
			continue
		}
		hasEnabled = true
		if p, found := check(s.tracker.conns[name]); found {
			if p.usable() {
				return maskDestinationAdmin(p.WhatsApp), ""
			}
			return "", "no WhatsApp"
		}
	}
	if hasEnabled {
		return "", "not linked"
	}
	return "", ""
}

// contactNotifyOn reads the form's notifyOn values: one per ticked box. "*" (Everything), or no
// value at all, is everything: the empty list. A single comma- or space-separated value is still
// split, so an older client that sends one text field keeps working.
func contactNotifyOn(vals []string) []string {
	var on []string
	for _, v := range vals {
		for _, k := range strings.FieldsFunc(v, func(c rune) bool { return c == ',' || c == ' ' }) {
			if k == "*" {
				return nil
			}
			on = append(on, k)
		}
	}
	return on
}
