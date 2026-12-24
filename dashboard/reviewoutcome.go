package main

import (
	"strconv"
	"strings"
)

// What became of a pull request's agent review (docs/designs/pr-review-filter.md §3), read from the stored
// reviewer cards alone. A card's status does not answer it: a card can be DONE with nothing posted, and a
// posted high review waits in REVIEW. So afterRun writes why a card ended, and this file reads it.

// The reasons afterRun and a merge leave on a reviewer card. The first two are prefixes: more may follow.
const (
	reasonReviewPosted     = "review posted"
	reasonChangesRequested = "changes requested"
	reasonReviewStale      = "review-stale (head moved)"
	reasonPRMerged         = "pull request merged"

	// D-152 (docs/designs/policy-proposals.md §4). A merge finishes neither of the first two.
	reasonInjection = "prompt-injection"
	reasonGapLost   = "gap-not-recorded"
	reasonGapHeld   = "policy-gap"
	reasonNoCatalog = "policy-catalog-unreadable"
)

// reviewPosted reports whether a card's reason says its review reached the forge.
func reviewPosted(reason string) bool {
	return strings.HasPrefix(reason, reasonReviewPosted) || strings.HasPrefix(reason, reasonChangesRequested)
}

// cardPosted is reviewPosted, and for a card from before v0.107.0, whose high or critical review left no
// reason, what its labels say.
func cardPosted(t *TaskRecord) bool {
	if reviewPosted(t.BlockReason) {
		return true
	}
	return hasLabel(t.Labels, LabelPRReviewNeedsManual) && prSeverityRank(severityOf(t.Labels)) >= prSeverityRank("high") &&
		(t.Status == StatusReview || t.Status == StatusDone) && (t.BlockReason == "" || t.BlockReason == reasonPRMerged)
}

// reviewRound orders a pull request's reviewer cards: the first is 1, a re-review its own number, the review
// at merge last. ok is false for a card that is not a reviewer's.
func reviewRound(t *TaskRecord) (round int, ok bool) {
	if !isPRReviewerRole(t.Role) {
		return 0, false
	}
	switch job := keyJob(t.DedupKey); {
	case job == prJobReviewerMerged:
		return 1 << 30, true
	case job == prJobReviewer:
		return 1, true
	case isReviewerJob(job):
		n, _ := strconv.Atoi(strings.TrimPrefix(job, prJobReviewer+"-r"))
		return n, true
	}
	return 0, false
}

// prCardRef is the pull request a card is about, as a map key; "" when it is about none.
func prCardRef(t *TaskRecord) string {
	owner, repo, n, ok := prKeyParts(t.DedupKey)
	if !ok {
		return ""
	}
	return prRefKey(owner+"/"+repo, n)
}

func prRefKey(repo string, n int) string { return strings.ToLower(aiPRRef(repo, n)) }

// reviewOutcome is one pull request's review.
type reviewOutcome struct {
	Posted     bool
	Held       bool // a reply that held a secret waits for a person
	Person     bool // a person must act
	Severity   string
	Latest     *TaskRecord // nil: no reviewer card
	Unfinished bool        // a card other than Latest is not finished
	Current    bool        // Latest itself is posted
	Read       *TaskRecord // the newest posted card, whose severity Severity is; nil: none
}

// outcomesOf reads every pull request's review from a product's cards.
func outcomesOf(cards []TaskRecord) map[string]reviewOutcome {
	by := map[string][]*TaskRecord{}
	for i := range cards {
		if _, ok := reviewRound(&cards[i]); ok {
			if ref := prCardRef(&cards[i]); ref != "" {
				by[ref] = append(by[ref], &cards[i])
			}
		}
	}
	out := make(map[string]reviewOutcome, len(by))
	for ref, cs := range by {
		out[ref] = reviewOutcomeOf(cs)
	}
	return out
}

// reviewOutcomeOf reads one pull request's reviewer cards, in any order.
func reviewOutcomeOf(cards []*TaskRecord) reviewOutcome {
	var o reviewOutcome
	latest, posted := -1, -1
	for _, t := range cards {
		round, ok := reviewRound(t)
		if !ok {
			continue
		}
		if round > latest {
			latest, o.Latest = round, t
		}
		if cardPosted(t) {
			o.Posted = true
			if round > posted {
				posted, o.Severity, o.Read = round, severityOf(t.Labels), t
			}
		}
		o.Held = o.Held || (t.Status == StatusReview && t.BlockReason == RuleSecretHeld)
		o.Person = o.Person || t.Status == StatusAwaitingInput ||
			(t.Status == StatusReview && hasLabel(t.Labels, LabelPRReviewNeedsManual))
	}
	for _, t := range cards {
		// A posted review that waits for a person does not stop a newer one (D-158).
		if t != o.Latest && t.Status != StatusDone && t.Status != StatusFailed && t.Status != StatusCanceled &&
			!(t.Status == StatusReview && cardPosted(t)) {
			o.Unfinished = true
		}
	}
	o.Current = o.Latest != nil && cardPosted(o.Latest)
	return o
}

// reviewed reports that nothing is left to start: the latest review is posted, or it ended without a post
// after one that is.
func (o reviewOutcome) reviewed() bool {
	return o.Current || (o.Posted && (o.Latest.Status == StatusCanceled || o.Latest.Status == StatusDone))
}

// chip is the row's words and their class (design §3).
func (o reviewOutcome) chip() (text, class string) {
	switch {
	case o.Held:
		return "review held", "st-bad"
	case o.Posted && !o.reviewed():
		return o.againChip()
	case o.Posted:
		text, class = "reviewed", "st-ok"
		if o.Severity != "" {
			text += " · " + o.Severity
		}
		if o.Person {
			class = "st-warn"
		}
		return text, class
	case o.Latest == nil:
		return "not reviewed", ""
	case hasLabel(o.Latest.Labels, LabelPRReviewManual), hasLabel(o.Latest.Labels, LabelPRReviewNeedsManual):
		return "a person reviews", ""
	}
	switch o.Latest.Status {
	case StatusPending, StatusReady, StatusDeferred:
		return "review not started", ""
	case StatusAwaitingInput:
		return "waiting for an answer", "st-warn"
	case StatusDispatched, StatusRunning, StatusReview:
		return "reviewing", ""
	case StatusBlocked:
		return "review blocked", "st-warn"
	case StatusFailed:
		return "review failed", "st-bad"
	}
	return "not reviewed", ""
}

// againChip is chip while a later review than the posted one exists (D-158).
func (o reviewOutcome) againChip() (text, class string) {
	switch o.Latest.Status {
	case StatusPending, StatusReady, StatusDeferred:
		return "re-review not started", ""
	case StatusAwaitingInput:
		return "waiting for an answer", "st-warn"
	case StatusBlocked:
		return "re-review blocked", "st-warn"
	case StatusFailed:
		return "re-review failed", "st-bad"
	}
	return "reviewing again", ""
}

// reviewCanceled is why GAOS does not start a canceled review by itself; only Review now does (D-174).
const reviewCanceled = "Its review card was canceled. Review now on the Pull requests page starts it again."

// startRefusal says why Review now cannot start this review, "" when it can (design §5.1). The page, the
// route and the store ask the same question here. A pull request with no card is startable.
func (o reviewOutcome) startRefusal() string {
	switch {
	case o.reviewed():
		return "The agent already reviewed this pull request."
	case o.Latest == nil:
		return ""
	case o.Unfinished:
		return "Another review of this pull request is not finished."
	case !labelsAllowDispatch(o.Latest.Labels),
		o.Latest.Status == StatusCanceled && reviewNeverCloses(o.Latest.BlockReason): // D-174: a cancel ends no hold
		return "A person reviews this pull request."
	}
	switch o.Latest.Status {
	case StatusPending, StatusReady, StatusFailed, StatusBlocked, StatusCanceled:
		return ""
	}
	return "This review cannot be started now: its card is " + o.Latest.Status + "."
}
