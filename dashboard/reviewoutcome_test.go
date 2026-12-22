package main

import (
	"context"
	"strings"
	"testing"
)

// rvCard is a reviewer card of loop/laundry-api#n. Labels follow the reason.
func rvCard(n, job, status, reason string, labels ...string) TaskRecord {
	return TaskRecord{ID: n + job, DeskID: "p-1", Role: "pr-reviewer", DedupKey: "loop/laundry-api#" + n + ":" + job,
		Status: status, BlockReason: reason, Labels: labels}
}

// TC-1283: what the page says about a pull request's review, from its cards.
func TestReviewOutcomeOfAPullRequestsCards(t *testing.T) {
	const first, second, tenth, atMerge = prJobReviewer, prJobReviewer + "-r2", prJobReviewer + "-r10", prJobReviewerMerged
	auto, manual, needs, high := LabelPRReviewAuto, LabelPRReviewManual, LabelPRReviewNeedsManual, LabelSeverityHigh
	type cs = []TaskRecord
	for name, c := range map[string]struct {
		cards                        cs
		text, class                  string
		posted, person, held, unfini bool
	}{
		"no card":                   {nil, "not reviewed", "", false, false, false, false},
		"posted":                    {cs{rvCard("1", first, StatusDone, "review posted", auto, LabelSeverityLow)}, "reviewed · low", "st-ok", true, false, false, false},
		"posted, no severity":       {cs{rvCard("1", first, StatusDone, "changes requested", auto)}, "reviewed", "st-ok", true, false, false, false},
		"high waits":                {cs{rvCard("1", first, StatusReview, "changes requested", needs, high)}, "reviewed · high", "st-warn", true, true, false, false},
		"high then merged":          {cs{rvCard("1", first, StatusDone, "changes requested; pull request merged", needs, high)}, "reviewed · high", "st-ok", true, false, false, false},
		"high, labels edited":       {cs{rvCard("1", first, StatusReview, "review posted", auto, LabelSeverityLow)}, "reviewed · low", "st-ok", true, false, false, false},
		"old high waits":            {cs{rvCard("1", first, StatusReview, "", needs, high)}, "reviewed · high", "st-warn", true, true, false, false},
		"old high merged":           {cs{rvCard("1", first, StatusDone, "pull request merged", needs, high)}, "reviewed · high", "st-ok", true, false, false, false},
		"labels on a stale card":    {cs{rvCard("1", first, StatusDone, "review-stale (head moved)", needs, high)}, "a person reviews", "", false, false, false, false},
		"held":                      {cs{rvCard("1", first, StatusReview, RuleSecretHeld, needs, high)}, "review held", "st-bad", false, true, true, false},
		"merged before the post":    {cs{rvCard("1", first, StatusDone, "pull request merged", auto)}, "not reviewed", "", false, false, false, false},
		"closed":                    {cs{rvCard("1", first, StatusDone, "pull request closed", auto)}, "not reviewed", "", false, false, false, false},
		"canceled":                  {cs{rvCard("1", first, StatusCanceled, "", auto)}, "not reviewed", "", false, false, false, false},
		"stale":                     {cs{rvCard("1", first, StatusFailed, reasonReviewStale, auto, high)}, "review failed", "st-bad", false, false, false, false},
		"blocked":                   {cs{rvCard("1", first, StatusBlocked, BlockEgress, auto)}, "review blocked", "st-warn", false, false, false, false},
		"planned":                   {cs{rvCard("1", first, StatusPending, "", auto)}, "review not started", "", false, false, false, false},
		"ready":                     {cs{rvCard("1", first, StatusReady, "", auto)}, "review not started", "", false, false, false, false},
		"deferred":                  {cs{rvCard("1", first, StatusDeferred, "", auto)}, "review not started", "", false, false, false, false},
		"dispatched":                {cs{rvCard("1", first, StatusDispatched, "", auto)}, "reviewing", "", false, false, false, false},
		"running":                   {cs{rvCard("1", first, StatusRunning, "", auto)}, "reviewing", "", false, false, false, false},
		"posting":                   {cs{rvCard("1", first, StatusReview, "", auto)}, "reviewing", "", false, false, false, false},
		"a question":                {cs{rvCard("1", first, StatusAwaitingInput, "", auto)}, "waiting for an answer", "st-warn", false, true, false, false},
		"manual":                    {cs{rvCard("1", first, StatusReady, "", manual)}, "a person reviews", "", false, false, false, false},
		"rounds count as numbers":   {cs{rvCard("1", tenth, StatusFailed, "", auto), rvCard("1", second, StatusReady, "", auto)}, "review failed", "st-bad", false, false, false, true},
		"the newest posted counts":  {cs{rvCard("1", second, StatusDone, "review posted", LabelSeverityLow), rvCard("1", first, StatusDone, "review posted", high), rvCard("1", tenth, StatusRunning, "", auto)}, "reviewed · low", "st-ok", true, false, false, false},
		"a review at merge is last": {cs{rvCard("1", atMerge, StatusDone, "review posted (merged)", LabelSeverityNone), rvCard("1", tenth, StatusFailed, "", auto)}, "reviewed · none", "st-ok", true, false, false, false},
	} {
		o := outcomesOf(c.cards)["loop/laundry-api#1"]
		text, class := o.chip()
		if text != c.text || class != c.class {
			t.Errorf("%s: the chip is %q (%q), want %q (%q)", name, text, class, c.text, c.class)
		}
		if o.Posted != c.posted || o.Person != c.person || o.Held != c.held || o.Unfinished != c.unfini {
			t.Errorf("%s: posted %v person %v held %v unfinished %v", name, o.Posted, o.Person, o.Held, o.Unfinished)
		}
	}
	// Cards of other work and of other pull requests never mix in.
	other := rvCard("1", "unit-test", StatusDone, "review posted")
	other.Role = "unit-test"
	got := outcomesOf(cs{other, rvCard("2", first, StatusDone, "review posted")})
	if got["loop/laundry-api#1"].Posted || !got["loop/laundry-api#2"].Posted {
		t.Errorf("the outcomes mix cards: %+v", got)
	}
}

// TC-1284: the outcome reads what afterRun really writes, and a label edit or a merge does not change it.
func TestTheReviewOutcomeReadsWhatAfterRunWrites(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		reply  string
		err    error
		status string
		chip   string
		posted bool
	}{
		"none":       {prReplyOf("none", "all good"), nil, StatusDone, "reviewed · none", true},
		"medium":     {prReplyOf("medium", "a.go:1 — x. Reason: y."), nil, StatusDone, "reviewed · medium", true},
		"high":       {prReplyOf("high", "a.go:1 — x. Reason: y."), nil, StatusReview, "reviewed · high", true},
		"held":       {prReplyOf("high", "found it: API_TOKEN=abcdef123456789"), nil, StatusReview, "review held", false},
		"refused":    {prReplyOf("high", "x. Reason: y."), &ghError{Status: 404}, StatusFailed, "review failed", false},
		"head moved": {prReplyOf("high", "x. Reason: y."), &ghError{Status: 422}, StatusFailed, "review failed", false},
		"unreadable": {"no block", nil, StatusFailed, "review failed", false},
	} {
		st, card := prReviewFixture(t)
		cache := &prContextCache{}
		cache.put(card.DedupKey, prContext{HeadSHA: rvHead})
		(&prReviewer{st: st, gh: &fakePoster{err: c.err}, cache: cache, logf: func(string, ...any) {}}).afterRun(ctx, card, c.reply)
		read := func() (reviewOutcome, string) {
			cards, _ := st.PRCards(ctx, "p-1")
			o := outcomesOf(cards)["loop/laundry-api#77"]
			text, _ := o.chip()
			return o, text
		}
		if o, text := read(); o.Posted != c.posted || text != c.chip || o.Latest.Status != c.status {
			t.Errorf("%s: %s posted %v %q, want %s %v %q", name, o.Latest.Status, o.Posted, text, c.status, c.posted, c.chip)
		}
		if name != "high" {
			continue
		}
		for _, l := range []string{LabelPRReviewAuto, LabelSeverityLow} {
			if _, err := st.SetTaskLabel(ctx, "p-1", card.ID, l, testEmail); err != nil {
				t.Fatal(err)
			}
		}
		if o, _ := read(); !o.Posted {
			t.Error("a label edit hid a posted review")
		}
		st.mu.Lock()
		st.finishMergedReviewLocked(st.taskByIDLocked(card.ID))
		st.mu.Unlock()
		if o, _ := read(); !o.Posted || o.Latest.Status != StatusDone || !strings.HasSuffix(o.Latest.BlockReason, reasonPRMerged) {
			t.Errorf("a merge hid a posted review: %+v", o.Latest)
		}
	}
}
