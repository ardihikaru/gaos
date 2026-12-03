package main

// The card link (D-110, docs/designs/notify-links-contacts-automation-planner.md §5): the GAOS link a
// notification line carries, <GAOS_PUBLIC_URL>/c/<taskId>. It answers 303 to the page where the
// card's action is -- the Inbox for a question, the Auto-fix waiting list for a held defect card, the
// board otherwise. It is a page route (pagePatterns), so a signed-out browser gets the sign-in page.

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var cardIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)

// cardTarget is where a card's action lives, relative to the site's base.
func cardTarget(productID, slug, workflowID, status string, labels []string) string {
	defect := false
	for _, l := range labels {
		if strings.HasPrefix(l, "defect:") {
			defect = true
		}
	}
	switch {
	case status == StatusAwaitingInput:
		return "inbox?" + url.Values{"product": {productID}}.Encode()
	case defect && (status == StatusBlocked || status == StatusPending):
		return "autofix?" + url.Values{"product": {productID}, "section": {"waiting"}}.Encode()
	case slug != "":
		q := ""
		if workflowID != "" {
			q = "?" + url.Values{"wf": {workflowID}}.Encode()
		}
		return "p/" + url.PathEscape(slug) + "/board" + q
	}
	return "inbox"
}

// handleCardLink is GET /c/{taskId}.
func (s *server) handleCardLink(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("taskId")
	if !cardIDPattern.MatchString(id) {
		jsonStatus(w, http.StatusNotFound, map[string]string{"error": "no such card"})
		return
	}
	ctx := r.Context()
	products, err := s.store.Products(ctx)
	if err != nil {
		jsonStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "the store is unavailable"})
		return
	}
	for _, p := range products {
		c, err := s.store.BoardCard(ctx, p.ID, id)
		if err != nil {
			continue
		}
		wf := ""
		if cards, err := s.store.PRCards(ctx, p.ID); err == nil {
			for _, t := range cards {
				if t.ID == id {
					wf = t.WorkflowID
				}
			}
		}
		slug := p.Slug
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Location", sitePrefix(r)+"/"+cardTarget(p.ID, slug, wf, c.Status, c.Labels))
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	jsonStatus(w, http.StatusNotFound, map[string]string{"error": "no such card"})
}
