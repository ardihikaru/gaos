package main

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// What proves an added policy proposal (D-159, docs/designs/policy-evidence.md): the published policy, and the
// policy cards that carried a change of it into the repositories. The cards are found by the policy's id each
// time; nothing about the link is stored.

// PolicyCard is one policy card, as far as the evidence needs it.
type PolicyCard struct {
	ProductID, ID, Title, Status, Client, PolicyID string
	PlannedAt, ChangedAt                           int64
}

// policyOfRef reads the policy id out of a policy card's reference, <client>:<policy id>:<revision>.
func policyOfRef(ref, client string) string {
	rest, ok := strings.CutPrefix(ref, client+":")
	if !ok || client == "" {
		return ""
	}
	id, _, ok := strings.Cut(rest, ":")
	if !ok || !policyIDPattern.MatchString(id) {
		return ""
	}
	return id
}

// PolicyCards are every product's policy cards, the newest first.
func (s *MemStore) PolicyCards(ctx context.Context) ([]PolicyCard, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []PolicyCard
	var tasks []*TaskRecord
	for i := range s.tasks {
		t := &s.tasks[i]
		if !hasLabel(t.Labels, LabelSourcePolicy) {
			continue
		}
		for _, ref := range t.APIRefs {
			if id := policyOfRef(ref, t.APIOwner); id != "" {
				out = append(out, PolicyCard{ProductID: t.DeskID, ID: t.ID, Title: t.Title, Status: t.Status, Client: t.APIOwner, PolicyID: id, PlannedAt: t.APIAt})
				tasks = append(tasks, t)
				break
			}
		}
	}
	changed := s.lastChangesLocked(tasks)
	for i := range out {
		if out[i].ChangedAt = changed[out[i].ID].At; out[i].ChangedAt == 0 {
			out[i].ChangedAt = out[i].PlannedAt
		}
	}
	slices.SortStableFunc(out, func(a, b PolicyCard) int {
		if a.PlannedAt != b.PlannedAt {
			return int(b.PlannedAt - a.PlannedAt)
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out, nil
}

const evidenceCardsMax = 5

// ProposalEvidence is the Evidence block.
type ProposalEvidence struct {
	PolicyID, Title, Repo, File, FileURL, Read, Problem string
	Published                                           bool
	Cards                                               []*EvidenceCard
	More                                                int
	None                                                string // why there is no card
}

// EvidenceCard is one policy card on the page.
type EvidenceCard struct {
	ID, ProductID, Product, Title, Client, Status, Class, Ago string
	Older                                                     bool   // planned before the proposal was seen
	ViewPost                                                  string // where the read-only page is asked for; "" when it is not offered
}

func evidenceCard(c PolicyCard, pp PolicyProposal, names map[string]string, now time.Time) *EvidenceCard {
	e := &EvidenceCard{ID: c.ID, ProductID: c.ProductID, Product: names[c.ProductID], Title: c.Title, Client: c.Client,
		Status: c.Status, Ago: agoAt(c.ChangedAt, now), Older: c.PlannedAt < pp.FirstSeenAt}
	if e.Product == "" {
		e.Product = c.ProductID
	}
	switch c.Status {
	case StatusDone:
		e.Class = "st-ok"
	case StatusFailed, StatusBlocked:
		e.Class = "st-bad"
	}
	return e
}

// countingCard is the newest card that speaks for a proposal in the list: of its own product, and not older.
func countingCard(cards []PolicyCard, pp PolicyProposal) *PolicyCard {
	for i := range cards {
		if c := &cards[i]; c.PolicyID == pp.PolicyID && c.ProductID == pp.ProductID && c.PlannedAt >= pp.FirstSeenAt {
			return c
		}
	}
	return nil
}

// cardsOfPolicy are the cards of a proposal's policy, its own product's first.
func cardsOfPolicy(cards []PolicyCard, pp PolicyProposal) []PolicyCard {
	var own, others []PolicyCard
	for _, c := range cards {
		switch {
		case c.PolicyID != pp.PolicyID:
		case c.ProductID == pp.ProductID:
			own = append(own, c)
		default:
			others = append(others, c)
		}
	}
	return append(own, others...)
}

func (s *server) proposalEvidence(ctx context.Context, pp PolicyProposal, names map[string]string, admin bool, now time.Time) *ProposalEvidence {
	e := &ProposalEvidence{PolicyID: pp.PolicyID, Repo: s.policyNumbers.repo(pp.Kind)}
	idx, err := s.policyNumbers.index(ctx, pp.Kind, false, policyIndexPageWait)
	if err == nil {
		if _, ok := idx.Policies[pp.PolicyID]; !ok && time.Since(idx.At) > policyIndexPause {
			// Often it was published a moment ago: read again before saying that it is missing.
			idx, err = s.policyNumbers.index(ctx, pp.Kind, true, policyIndexPageWait)
		}
	}
	if idx != nil {
		e.Read = agoAt(idx.At.Unix(), now)
		if p, ok := idx.Policies[pp.PolicyID]; ok {
			e.Published, e.Title = true, p.Title
			if sr := idx.find(policySeriesOf(pp.PolicyID)); sr != nil && sr.File != "" {
				e.File, e.FileURL = strings.TrimPrefix(sr.File, "policies/"), "https://github.com/"+idx.Repo+"/blob/HEAD/"+sr.File
			}
		}
	}
	if err != nil {
		e.Problem = policyIndexProblem(err, pp.Kind, e.Repo)
	}
	cards, err := s.store.PolicyCards(ctx)
	if err != nil {
		e.None = "The cards could not be read."
		return e
	}
	cards = cardsOfPolicy(cards, pp)
	e.More = max(0, len(cards)-evidenceCardsMax)
	_, signs := s.readonlyKey()
	for _, c := range cards[:min(len(cards), evidenceCardsMax)] {
		row := evidenceCard(c, pp, names, now)
		if admin && signs {
			row.ViewPost = "proposals/" + pp.ID + "/view"
		}
		e.Cards = append(e.Cards, row)
	}
	if pp.Kind == policyKindBE {
		e.None = "No card for " + pp.PolicyID + " yet. The documentation portal sends one when somebody changes the policy's severity or verifiers there."
	} else {
		e.None = "Policy cards exist for backend policies only."
	}
	return e
}

// POST /proposals/{id}/view — make the read-only link of one of the proposal's policy cards, and open it.
func (s *server) handleProposalView(w http.ResponseWriter, r *http.Request) {
	ss, _, ok := s.proposalAdmin(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	id, card := r.PathValue("id"), r.PostFormValue("card")
	cards, err := s.store.PolicyCards(r.Context())
	if err != nil {
		http.Error(w, "the cards could not be read", http.StatusServiceUnavailable)
		return
	}
	for _, pp := range s.allProposals(r.Context()) {
		if pp.ID != id || pp.Status != proposalAdded {
			continue
		}
		for _, c := range cardsOfPolicy(cards, pp) {
			if c.ID != card {
				continue
			}
			to := s.policyViewURL(c.ProductID, c.ID, roDefaultTTL)
			if to == "" {
				http.Error(w, "read-only links are unavailable", http.StatusServiceUnavailable)
				return
			}
			log.Printf("read-only link: card %s for %dh by %s", c.ID, roDefaultTTL, actorHandle(ss.Email))
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
	}
	http.Error(w, "this proposal has no such card", http.StatusNotFound)
}

// ---- the timeline sheet of a policy card ----

// policyPullURL is a step's pull request on GitHub. The worker opens them there in one repository only, and both
// forges are named owner/repo: an equal name on the other forge gets no link.
func policyPullURL(repo string, n int) string {
	gh := strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_GITHUB_REPO"))
	if n <= 0 || gh == "" || repo != gh || strings.EqualFold(repo, strings.TrimSpace(os.Getenv("GAOS_POLICY_SYNC_GITEA_REPO"))) {
		return ""
	}
	return prGitHubURL(repo, n)
}

var policyAheadWords = map[string]string{"claimed": "The worker takes it", "pr-policy": "Pull request in the policy repository",
	"pr-docs": "Pull request in the documentation repository", "deploy-done": "Documentation deployed", "done": "Finished"}

// policyRows words a policy card's journey for the sheet.
func policyRows(steps []TimelineStep, status string) []LiveRow {
	var rows []LiveRow
	for _, st := range steps {
		row := LiveRow{Mark: "done", Time: absTime(st.At)}
		pull := "Pull request " + st.Repo + " #" + strconv.Itoa(st.Number)
		switch st.Kind {
		case "backlog":
			row.Words = "Planned"
		case "claimed":
			row.Words = "Taken by the worker"
		case "pr-opened":
			row.Words, row.URL = pull+" opened", policyPullURL(st.Repo, st.Number)
		case "pr-merged":
			if row.Words, row.URL = pull+" merged", policyPullURL(st.Repo, st.Number); st.Number == 0 {
				row.Words = st.Repo + " already had the change"
			}
		case "deploy-start":
			row.Words = "Documentation deploy started"
		case "deploy-done":
			row.Words, row.Label = "Documentation deployed", st.Detail
		case "done":
			row.Words = "Finished"
		case "failed":
			row.Mark, row.Words, row.Label = "failed", "Failed", st.Detail
		default:
			row.Words = "Moved to " + st.Status
		}
		rows = append(rows, row)
	}
	if !finished(status) {
		for i, kind := range expectedAhead(steps) {
			mark := "next"
			if i == 0 && columnOf(status) == ColWorking {
				mark = "now"
			}
			rows = append(rows, LiveRow{Mark: mark, Words: policyAheadWords[kind]})
		}
	}
	return rows
}

// withoutAI words the totals of a card no AI works on.
func (v *TimingView) withoutAI() {
	v.Policy, v.Attempts, v.Cost = true, nil, ""
	for i := range v.Totals {
		switch {
		case strings.HasPrefix(v.Totals[i].Label, "With the AI"):
			v.Totals[i].Label = "Worker"
		case strings.HasPrefix(v.Totals[i].Label, "Idle"):
			v.Totals[i].Label = "Waiting"
		}
	}
	if before, after, ok := strings.Cut(v.Workflow, " · AI "); ok {
		if _, idle, ok := strings.Cut(after, " · "); ok {
			before += " · " + idle
		}
		v.Workflow = before
	}
}

// policySheet turns the sheet of a policy card into its journey. It answers whether the card is one.
func (s *server) policySheet(ctx context.Context, productID, taskID string, live *LiveView, rest *TimingView) bool {
	c, err := s.store.BoardCard(ctx, productID, taskID)
	if err != nil || !hasLabel(c.Labels, LabelSourcePolicy) {
		return false
	}
	live.Title, live.Heading, live.Text, live.Notes, live.Last, live.Quiet = "Policy sync", "", "", nil, "", false
	steps, err := s.store.PolicyTimeline(ctx, productID, taskID)
	if err != nil {
		live.Rows, live.Text = nil, "The journey of this card could not be read."
	} else {
		live.Rows = policyRows(steps, live.Status)
	}
	live.Seen += ".p" + strconv.Itoa(len(steps)) // a new step refreshes an open sheet
	if live.URL != "" {
		live.URL = timingURL(productID, taskID) + "/live?seen=" + url.QueryEscape(live.Seen)
	}
	if rest != nil {
		rest.withoutAI()
	}
	return true
}
