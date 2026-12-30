package main

import "net/http"

// Review now on a board card (D-171, docs/designs/board-initial-review.md): offered while the card's open
// pull request does not have the label ai-initial-review. The store says which cards those are, and the
// desk of the Pull requests page (reviewnow.go) whether this viewer may start the review.

// decorateCardsReviewLocked notes the pull request of each card that has no first review yet by its labels.
// GAOS writes labels on GitHub only. Caller holds s.mu.
func (s *MemStore) decorateCardsReviewLocked(cards []BoardCard, byID map[string]*TaskRecord, productID string) {
	for i := range cards {
		t := byID[cards[i].ID]
		if t == nil {
			continue
		}
		ref := s.cardPRRefLocked(t)
		if ref == "" {
			continue
		}
		owner, repo, n, ok := parsePRRef(ref)
		if !ok || forgeOf(owner, repo) != forgeGitHub {
			continue
		}
		r, ok := s.pullRequests[pullRequestKey(productID, owner+"/"+repo, n)]
		if ok && r.Kind == PRKindReview && r.State == PRStateOpen && !containsFold(r.Labels, LabelAIInitialReview) {
			cards[i].reviewable = &r
		}
	}
}

// offerReviews sets ReviewRef on the cards of a page. Nothing else does, so an answer that skips it offers
// no button. The desk copies the product's cards: it is built only when it is needed.
func (s *server) offerReviews(r *http.Request, productID string, p *BoardPage) {
	// D-184: every account that may write is offered the button.
	if !mayStartReview(r) {
		return
	}
	var d *reviewDesk
	offer := func(cards []BoardCard) {
		for i := range cards {
			row := cards[i].reviewable
			if row == nil {
				continue
			}
			if d == nil {
				d = s.newReviewDesk(r)
			}
			if a := d.action(productID, *row, "board", ""); a == nil || !a.Button || a.Off != "" {
				continue
			}
			if o := d.review(productID, row.Repo, row.Number); o.Latest != nil {
				if round, _ := reviewRound(o.Latest); round != 1 {
					continue // a re-review: its label is another one
				}
			}
			cards[i].ReviewRef = aiPRRef(row.Repo, row.Number)
		}
	}
	for i := range p.Columns {
		offer(p.Columns[i].Cards)
	}
	offer(p.Rows)
}
