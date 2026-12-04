package main

import (
	"net/http"
	"strings"
)

// The Contacts page (D-110, docs/designs/notify-links-contacts-automation-planner.md §6.4): the
// contact registry, with every destination masked, and the form that changes it for an auto-fix
// admin. Everyone signed in sees the table; only an admin sees the form, the Remove buttons and the
// TaskMgr people the GitHub account field suggests (BR-63: the per-person directory is admin-only).

// buildContacts fills the Contacts view. productID is the request's ?product=, kept only when it
// names a product, so the form's select starts there.
func (s *server) buildContacts(r *http.Request, bo *BOView, products []Product, productID string) {
	bo.Title = "Contacts"
	bo.Sub = "Who receives GAOS's WhatsApp lines, and which ones. A destination is shown masked; a TaskMgr number is never shown."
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
	if cs, err := s.store.ListContacts(r.Context()); err == nil {
		for _, c := range cs {
			row := ContactRow{ProductID: c.ProductID, ProductName: names[c.ProductID], Login: c.GitHubLogin, Name: c.DisplayName,
				Default: strings.TrimSpace(c.GitHubLogin) == DefaultRecipient, NotifyOn: c.NotifyOn}
			if strings.TrimSpace(c.Destination) == DestTracker {
				row.FromTracker = true
			} else {
				row.Destination = maskDestination(c.Destination)
			}
			v.Rows = append(v.Rows, row)
		}
	}
	if v.CanEdit && s.tracker != nil {
		for _, p := range s.tracker.people.snapshot().People {
			if p.Checked && strings.TrimSpace(p.GitHub) != "" {
				v.People = append(v.People, PersonOption{Login: p.GitHub, Name: p.Name})
			}
		}
	}
	bo.Contacts = v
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
