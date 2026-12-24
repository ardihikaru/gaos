package main

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
)

// AI review on or off, per linked repository of a product (D-165, docs/designs/repo-review-switch.md).

// skippedRepoReview is Result.Skipped's word when an opened pull request gets no reviewer card because its
// repository has its AI review off.
const skippedRepoReview = "repo-review-off"

// reviewCapFull answers Review now in such a repository when no card may be planned.
const reviewCapFull = "The card cap is full; try again when a card finishes."

// reviewOffFor reports whether owner/repo gets no AI review by itself on a product.
func reviewOffFor(m Master, owner, repo string) bool {
	return m.ReviewOff[strings.ToLower(owner+"/"+repo)]
}

// SetRepoReview switches the AI review of one linked repository and touches nothing else. The value
// already stored writes nothing and emits nothing.
func (s *MemStore) SetRepoReview(ctx context.Context, productID, entry string, on bool, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.masterPtr(productID)
	if m == nil {
		return Result{}, ErrNotFound
	}
	i := indexFold(m.Repos, cleanEntry(entry))
	if i < 0 {
		return Result{}, repoRefusal{http.StatusNotFound, "Not linked: " + cleanEntry(entry) + "."}
	}
	stored := strings.TrimSpace(m.Repos[i])
	key := strings.ToLower(stored)
	if m.ReviewOff[key] == !on {
		c := m.Clone()
		return Result{Master: &c, Toast: "AI review of " + stored + " is already " + onOff(on) + "."}, nil
	}
	toast := stored + ": AI review is on for pull requests opened from now on."
	if on {
		delete(m.ReviewOff, key)
	} else {
		if m.ReviewOff == nil {
			m.ReviewOff = map[string]bool{}
		}
		m.ReviewOff[key] = true
		toast = stored + ": AI review is off. New pull requests get no AI review; Review now still works. Reviews already on the board still run."
	}
	alias := actorAlias(actor)
	ev := s.emit(RecordUpdated, productID, s.productName(productID)+": AI review of "+stored+" "+onOff(on)+" by "+alias,
		KindInfo, EventPayload{Actor: alias, Rule: "repo-review"})
	c := m.Clone()
	return Result{Master: &c, NewEvents: []Event{ev}, Toast: toast}, nil
}

func (s *ArcadeStore) SetRepoReview(ctx context.Context, productID, entry string, on bool, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.SetRepoReview(ctx, productID, entry, on, actor) })
}

func (readOnly) SetRepoReview(context.Context, string, string, bool, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// reviewOffList is the stored form: the entries, sorted; never nil, so switching the last one on is written.
func reviewOffList(m Master) []string {
	out := make([]string, 0, len(m.ReviewOff))
	for k, off := range m.ReviewOff {
		if off {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// reviewOffSet reads the stored form back. An entry that is not linked is dropped: a version without this
// setting may have unlinked it.
func reviewOffSet(entries, repos []string) map[string]bool {
	var out map[string]bool
	for _, e := range entries {
		if indexFold(repos, e) < 0 {
			continue
		}
		if out == nil {
			out = map[string]bool{}
		}
		out[strings.ToLower(e)] = true
	}
	return out
}

// repoReviewOffViews is the setting of each linked entry keyed by the entry as stored, like repoKindViews.
func repoReviewOffViews(m Master) map[string]bool {
	out := make(map[string]bool, len(m.Repos))
	for _, r := range m.Repos {
		out[r] = m.ReviewOff[strings.ToLower(strings.TrimSpace(r))]
	}
	return out
}

// repoReview is action=review of POST /products/{id}/repos. handleRepoLink made every check before it.
func (s *server) repoReview(w http.ResponseWriter, r *http.Request, ss session, id, shown, tab string, refuse func(int, string)) {
	v := r.PostFormValue("review")
	if v != "on" && v != "off" {
		refuse(http.StatusUnprocessableEntity, "The AI review of a repository is on or off.")
		return
	}
	res, err := s.mut(r).SetRepoReview(r.Context(), id, shown, v == "on", ss.Email)
	if err != nil {
		var rr repoRefusal
		switch {
		case errors.As(err, &rr):
			refuse(rr.Status, rr.Msg)
		case errors.Is(err, ErrNotFound):
			refuse(http.StatusNotFound, "No such product.")
		default:
			s.fail(w, r, err)
		}
		return
	}
	s.renderBOAfter(w, r, res, id, tab)
}
