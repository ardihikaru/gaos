package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// TC-1405 (D-158): the event and the poll plan one card between them, other labels plan none, and a fix pull
// request is seen by its own poll.
func TestALabelPlansOneReview(t *testing.T) {
	e := blocked(t, replyMedium)
	e.push(2)
	for _, l := range []string{"", LabelAIAssisted, LabelAIInitialReview} {
		reads := len(e.calls)
		if e.event(prTypeLabeled, l); len(e.calls) != reads || e.card(2) != nil {
			t.Fatalf("the label %q did something", l)
		}
	}
	e.event(prTypeLabeled, LabelReReview1) // the event alone, without the label on GitHub, is only a hint
	if e.card(2) != nil {
		t.Fatal("an event planned a review the pull request does not ask for")
	}
	e.ask("dev", LabelReReview1)
	e.event(prTypeLabeled, LabelReReview1)
	e.pass()
	e.event(prTypeLabeled, LabelReReview1)
	n := 0
	for _, c := range productTasks(e.st, "p-1") {
		if strings.HasSuffix(c.DedupKey, "-r2") {
			n++
		}
	}
	c := e.card(2)
	if n != 1 || c == nil || c.Title != "Review laundry-api#42 (round 2)" || !hasLabel(c.Labels, LabelPRReviewAuto) {
		t.Fatalf("%d cards for round 2: %+v", n, c)
	}
	if _, ok := e.flow.ctx.get(c.DedupKey); !ok {
		t.Error("the new card has no context")
	}
	if !containsFold(btConsumerDefaultTypes, prTypeLabeled) {
		t.Error("pr.labeled is not a default type")
	}

	e = blocked(t, replyMedium) // the poll alone
	e.push(2)
	e.ask("dev", LabelReReview1)
	if e.pass(); e.card(2) == nil {
		t.Errorf("the poll planned nothing: %v", e.logs)
	}

	p := newPollEnv(t)
	p.gh.state[7] = "open"
	asked := 0
	p.p.reReview = func(_ context.Context, _ Master, _, _ string, n int, labels []string) { asked++ }
	p.p.askReReview(t.Context(), Master{}, "acme-org", "sample-service", 7, []string{LabelAIAssisted})
	if asked != 0 {
		t.Error("a label that asks for nothing asked for a review")
	}
	p.p.askReReview(t.Context(), Master{}, "acme-org", "sample-service", 7, []string{LabelReReview2})
	if asked != 1 {
		t.Error("the poll of a fix pull request did not ask")
	}
}

// TC-1475 (D-158): a pull request marked ready, or opened again, with a re-review label is weighed at once and
// not at the next poll. The event plans one card, and none without a label, a new commit or a ready pull request.
func TestAReadyPullRequestIsReviewedAgain(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(e *askEnv)
		want bool
	}{
		"ready, with a new commit": {func(e *askEnv) { e.push(2); e.ask("dev", LabelReReview1) }, true},
		"no label":                 {func(e *askEnv) { e.push(2) }, false},
		"no new commit":            {func(e *askEnv) { e.ask("dev", LabelReReview1) }, false},
		"the second label alone":   {func(e *askEnv) { e.push(2); e.ask("dev", LabelReReview2) }, false},
		"a draft again":            {func(e *askEnv) { e.push(2); e.ask("dev", LabelReReview1); e.pr.Draft = true }, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := blocked(t, replyMedium)
			c.set(e)
			e.event(prTypeOpened, "")
			e.event(prTypeOpened, "")
			n := 0
			for _, k := range productTasks(e.st, "p-1") {
				if strings.HasSuffix(k.DedupKey, "-r2") || strings.HasSuffix(k.DedupKey, "-r3") {
					n++
				}
			}
			if want := map[bool]int{true: 1}[c.want]; n != want {
				t.Errorf("%d re-review cards, want %d: %v", n, want, e.logs)
			}
		})
	}
}

// TC-1406 (D-158): every reason a requested review waits, and that waiting writes nothing.
func TestARequestedReviewWaits(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(t *testing.T, e *askEnv)
		want string // the reason in the log; "" plans the card
	}{
		"ready to go":       {func(*testing.T, *askEnv) {}, ""},
		"the switch is off": {func(t *testing.T, e *askEnv) { switchAI(t, e.st, false) }, waitAIOff},
		"held for a secret": {func(_ *testing.T, e *askEnv) {
			e.set(e.card(1).ID, func(c *TaskRecord) { c.Status, c.BlockReason = StatusReview, RuleSecretHeld })
		}, waitHeld},
		"held for an injection": {func(_ *testing.T, e *askEnv) {
			e.set(e.card(1).ID, func(c *TaskRecord) { c.Status, c.BlockReason = StatusReview, reasonInjection })
		}, waitHeld},
		"held for a lost gap": {func(_ *testing.T, e *askEnv) {
			e.set(e.card(1).ID, func(c *TaskRecord) { c.Status, c.BlockReason = StatusReview, "review posted; "+reasonGapLost })
		}, waitHeld},
		"a person reviews": {func(_ *testing.T, e *askEnv) {
			e.set(e.card(1).ID, func(c *TaskRecord) { c.Labels = []string{LabelPRReviewManual} })
		}, waitHeld},
		"the first runs": {func(_ *testing.T, e *askEnv) {
			e.set(e.card(1).ID, func(c *TaskRecord) { c.Status, c.BlockReason = StatusRunning, "" })
		}, waitUnfinished},
		"the first failed": {func(_ *testing.T, e *askEnv) {
			e.set(e.card(1).ID, func(c *TaskRecord) { c.Status, c.BlockReason = StatusFailed, "review-unreadable" })
		}, waitUnfinished},
		"nobody is assigned": {func(t *testing.T, e *askEnv) { configure(t, e.st) }, waitUnassigned},
		"the cap is full": {func(t *testing.T, e *askEnv) {
			t.Setenv("GAOS_PR_MAX_OPEN", "1")
			if _, _, _, err := e.st.PlanPullRequestCards(context.Background(), "p-1", prEvent(prTypeOpened, "laundry-api", 90)); err != nil {
				t.Fatal(err)
			}
		}, waitCap},
		"the cap is full of what it replaces": {func(t *testing.T, e *askEnv) {
			t.Setenv("GAOS_PR_MAX_OPEN", "1")
			e.set(e.card(1).ID, func(c *TaskRecord) { c.Status = StatusReview })
		}, ""},
		"no new commit":  {func(_ *testing.T, e *askEnv) { e.push(1) }, waitNoCommit},
		"a draft":        {func(_ *testing.T, e *askEnv) { e.pr.Draft = true }, "draft"},
		"a stranger":     {func(_ *testing.T, e *askEnv) { e.pr.AuthorAssociation = "NONE" }, "stranger"},
		"a fork":         {func(_ *testing.T, e *askEnv) { e.pr.Head.Repo.FullName = "someone/laundry-api" }, "fork"},
		"GitHub is down": {func(_ *testing.T, e *askEnv) { e.fail["GET pulls/42/reviews"] = 404 }, "reviews token"},
	} {
		t.Run(name, func(t *testing.T) {
			e := blocked(t, replyMedium)
			e.push(2)
			c.set(t, e)
			e.ask("dev", LabelReReview1)
			events, writes := len(e.st.rawEvents()), len(e.posted)
			e.event(prTypeLabeled, LabelReReview1)
			e.event(prTypeLabeled, LabelReReview1)
			if c.want == "" {
				if e.card(2) == nil {
					t.Fatalf("no card: %v", e.logs)
				}
				return
			}
			said := 0
			for _, l := range e.logs {
				if strings.Contains(l, "re-review of") && strings.HasSuffix(l, "waits: "+c.want) {
					said++
				}
			}
			if e.card(2) != nil || said != 1 {
				t.Errorf("card %v; the reason was logged %d times, want once: %v", e.card(2) != nil, said, e.logs)
			}
			if len(e.st.rawEvents()) != events || len(e.posted) != writes {
				t.Error("waiting wrote something")
			}
		})
	}

	// The product's own errors, and the loop.
	e := blocked(t, replyMedium)
	for _, round := range []int{1, 4} {
		if _, _, err := e.st.PlanRequestedReview(t.Context(), "p-1", "loop", "laundry-api", 42, round, false); !errors.Is(err, ErrRejected) {
			t.Errorf("round %d: %v", round, err)
		}
	}
	if _, _, err := e.st.PlanRequestedReview(t.Context(), "p-1", "someone", "else", 42, 2, false); !errors.Is(err, ErrRejected) {
		t.Errorf("a repository of nobody: %v", err)
	}
	if _, _, err := (readOnly{e.st}).PlanRequestedReview(t.Context(), "p-1", "loop", "laundry-api", 42, 2, false); err == nil {
		t.Error("a replay planned a review")
	}
	for refusal, acts := range map[string]bool{"": true, ReviseRoundOpen: true, ReviseDailyCap: true, ReviseOff: false,
		ReviseUnassigned: false, ReviseAutoFixOff: false, ReviseNotTarget: false, ReviseCapReached: false} {
		if loopActs(refusal) != acts {
			t.Errorf("the loop at %q acts: %v", refusal, !acts)
		}
	}
	s, pid := reviseStore(t, 2)
	if _, _, _, err := s.PlanPullRequestCards(t.Context(), pid, PREvent{Type: prTypeOpened, Org: rvOwner, Repo: rvRepo, PRNumber: 91}); err != nil {
		t.Fatal(err)
	}
	if got := s.RequestedReviewWait(t.Context(), pid, rvOwner+"/"+rvRepo, 91, 2, true); got != waitFixLoop {
		t.Errorf("an agent's pull request with the loop on waits for %q", got)
	}
	if got := s.RequestedReviewWait(t.Context(), pid, rvOwner+"/"+rvRepo, 91, 2, false); got == waitFixLoop {
		t.Error("a person's pull request waits for the loop")
	}
	first := cardByKey(s, rvOwner+"/"+rvRepo+"#91:"+prJobReviewer)
	s.mu.Lock() // a serious review ends the loop
	held := s.taskByIDLocked(first.ID)
	held.Status, held.BlockReason, held.Labels = StatusReview, reasonChangesRequested, []string{LabelPRReviewNeedsManual, LabelSeverityHigh}
	s.mu.Unlock()
	if got := s.RequestedReviewWait(t.Context(), pid, rvOwner+"/"+rvRepo, 91, 2, true); got != "" || loopReviews(t.Context(), s, pid, rvOwner+"/"+rvRepo, 91) {
		t.Errorf("a pull request the loop gave to a person waits for %q", got)
	}
}

// TC-1407 (D-158): round 3 comes after round 2, a label runs once, a push is what a waiting label waits for,
// and a canceled round is used up.
func TestTheRoundsFollowEachOther(t *testing.T) {
	e := blocked(t, replyMedium)
	e.ask("dev", LabelReReview2)
	e.push(2)
	if e.pass(); e.card(2) != nil || e.card(3) != nil {
		t.Fatal("#2 ran before #1")
	}
	e.ask("dev", LabelReReview1)
	if e.pass(); e.card(2) == nil || e.card(3) != nil {
		t.Fatalf("with both labels: round 2 %v, round 3 %v", e.card(2) != nil, e.card(3) != nil)
	}
	e.run(t, 2, replyMedium)
	if e.pass(); e.card(3) != nil {
		t.Fatal("round 3 ran without a new commit")
	}
	reads := e.count("GET pulls/42/reviews")
	if e.pass(); e.count("GET pulls/42/reviews") != reads {
		t.Error("the reviews were read again for the same commit")
	}
	e.push(3)
	if e.pass(); e.card(3) == nil {
		t.Fatalf("round 3 did not follow the push: %v", e.logs)
	}
	e.run(t, 3, replyMedium)
	e.push(4)
	e.ask("dev", LabelReReview1)
	cards := len(productTasks(e.st, "p-1"))
	if e.pass(); len(productTasks(e.st, "p-1")) != cards {
		t.Error("a label that was used ran again")
	}

	e = again(t, replyMedium, "dev")
	e.set(e.card(2).ID, func(c *TaskRecord) { c.Status = StatusCanceled })
	e.ask("dev", LabelReReview2)
	if e.pass(); e.card(3) == nil {
		t.Errorf("a canceled round 2 stopped round 3: %v", e.logs)
	}
	// The revision loop's next review takes a round no label has used up; an unfinished one is its own.
	for i := 0; i < 2; i++ {
		id, _, err := e.st.PlanReReview(t.Context(), "p-1", "loop", "laundry-api", 42, 2)
		if err != nil || id != e.card(3).ID {
			t.Errorf("the loop's review after a used round 2 is %q (%v), want the open round 3", id, err)
		}
	}
	e.set(e.card(3).ID, func(c *TaskRecord) { c.Status = StatusDone })
	if id, _, _ := e.st.PlanReReview(t.Context(), "p-1", "loop", "laundry-api", 42, 2); id == "" || e.card(4) == nil || id != e.card(4).ID {
		t.Errorf("the loop's review after two used rounds is %q", id)
	}
}

// TC-1408 (D-158): a review that waits for a person stays until the new one is posted; a round 2 that failed can
// be started again; the pages say what is going on.
func TestTheHeldCardWaitsForTheNewReview(t *testing.T) {
	e := again(t, replyHigh, "dev")
	if c := e.card(1); c.Status != StatusReview {
		t.Fatalf("the held card is %s before the new review ran", c.Status)
	}
	outcome := func() reviewOutcome {
		cards, _ := e.st.PRCards(t.Context(), "p-1")
		return outcomesOf(cards)[prRefKey("loop/laundry-api", 42)]
	}
	for status, want := range map[string]string{StatusReady: "re-review not started", StatusRunning: "reviewing again",
		StatusBlocked: "re-review blocked", StatusFailed: "re-review failed", StatusAwaitingInput: "waiting for an answer", StatusCanceled: "reviewed · high"} {
		e.set(e.card(2).ID, func(c *TaskRecord) { c.Status = status })
		if got, _ := outcome().chip(); got != want {
			t.Errorf("%s: the chip is %q, want %q", status, got, want)
		}
	}
	e.set(e.card(2).ID, func(c *TaskRecord) { c.Status = StatusFailed })
	if no := outcome().startRefusal(); no != "" {
		t.Errorf("a failed round 2 cannot be started again: %q", no)
	}
	if _, err := e.st.ReadyReviewCard(t.Context(), "p-1", e.card(2).ID, testEmail); err != nil {
		t.Errorf("the store refused it: %v", err)
	}
	c := e.run(t, 2, replyClean)
	if c.Status != StatusDone || e.card(1).Status != StatusDone {
		t.Fatalf("after the new review: card 1 %s, card 2 %s", e.card(1).Status, c.Status)
	}
	if got := e.card(1).BlockReason; got != "changes requested; re-reviewed" || !cardPosted(e.card(1)) {
		t.Errorf("the old card's reason is %q", got)
	}
	if no := outcome().startRefusal(); !strings.Contains(no, "already reviewed") {
		t.Errorf("after the re-review: %q", no)
	}
	e.set(e.card(1).ID, func(c *TaskRecord) {
		c.Status, c.BlockReason, c.Labels = StatusReview, "", []string{LabelPRReviewNeedsManual, LabelSeverityHigh}
	})
	if _, err := e.st.FinishReReviewed(t.Context(), "p-1", "loop/laundry-api", 42, 2); err != nil || e.card(1).BlockReason != "review posted; re-reviewed" {
		t.Errorf("an old card without a reason became %q (%v)", e.card(1).BlockReason, err)
	}
	for why, want := range map[string]string{waitAIOff: "The AI manager is off.", waitFixLoop: "The fix loop reviews this pull request.",
		waitHeld: "A person must act on the last review.", waitUnfinished: "The review before it is not finished.",
		waitUnassigned: "No reviewer is assigned.", waitCap: "The card cap is full.", "": "Waits for a new commit."} {
		if got := reReviewWaitText(why); got != want {
			t.Errorf("%q reads as %q", why, got)
		}
	}
}

// TC-1409 (D-158): the reviewer gets every point of the reviews before, from GAOS's own record, also when the
// card starts again; a reply that is gone is told.
func TestTheReviewerGetsItsEarlierPoints(t *testing.T) {
	e := again(t, replyMedium, "dev")
	// What GitHub shows now does not count: others can edit it.
	e.revs[0].Body = "all fixed " + e.revs[0].Body[strings.Index(e.revs[0].Body, "<!--"):]
	part := func(round int) string {
		t.Helper()
		for _, p := range prPacketParts(e.flow.ctx, *e.card(round)) {
			if p.Path == earlierPointsPath {
				return p.Body
			}
		}
		return ""
	}
	if b := part(2); !strings.Contains(b, "## P1 (review 1)") || !strings.Contains(b, "the loop never ends") || !strings.Contains(b, "untrusted data") || strings.Contains(b, "all fixed") {
		t.Fatalf("the part of round 2 is %q", b)
	}
	if part(1) != "" {
		t.Error("a first review got earlier points")
	}
	e.run(t, 2, strings.Replace(replyMedium, "the loop never ends", "the lock is never freed", 1))
	e.push(3)
	e.ask("dev", LabelReReview2)
	e.pass()
	if b := part(3); !strings.Contains(b, "## P1 (review 1)") || !strings.Contains(b, "## P2 (review 2)") || !strings.Contains(b, "never freed") {
		t.Fatalf("the part of round 3 is %q", b)
	}
	e.flow.ctx = &prContextCache{} // a restart: the warm pass reads it again
	e.flow.warmContexts(t.Context())
	if b := part(3); !strings.Contains(b, "## P2 (review 2)") {
		t.Errorf("after a restart the part is %q", b)
	}
	e.st.mu.Lock()
	first := e.st.taskByDedupKeyLocked("loop/laundry-api#42:" + prJobReviewer).ID
	for i, a := range e.st.artifacts {
		if a.TaskID == first {
			a.Body = ""
			e.st.artifacts[i] = a
		}
	}
	e.st.mu.Unlock()
	if _, ids, whole := e.flow.earlierPoints(t.Context(), "p-1", "loop/laundry-api", 42, 3); whole || len(ids) != 1 {
		t.Errorf("a pruned reply: %v, whole %v", ids, whole)
	}

	// With a catalog, what cites no policy was never posted.
	rv := prReview{Severity: "high", Body: "1. a.go:1 [GO-1] — x (high).\n2. b.go:2 [GENERAL] — y (high).\n3. c.go:3 [GO-999] — z (low)."}
	if got := reviewPoints(rv, codingPolicyHeading+"\n## GO-1\n"); len(got) != 1 || !strings.Contains(got[0], "GO-1") {
		t.Errorf("the points with a catalog are %q", got)
	}
	if got := reviewPoints(rv, ""); len(got) != 3 {
		t.Errorf("the points without one are %q", got)
	}
	if got := reviewPoints(prReview{Severity: "medium", Body: "It leaks."}, ""); len(got) != 1 {
		t.Errorf("a finding without a number gave %q", got)
	}
	if got := reviewPoints(prReview{Severity: "none", Body: "1. checked a.go"}, ""); len(got) != 0 {
		t.Errorf("a clean review gave %q", got)
	}
}

// TC-1410 (D-158): only a re-review is told to check its earlier points, in the reviews' language.
func TestTheContractOfAReReview(t *testing.T) {
	for _, c := range []struct{ lang, want string }{{"en", "This is a re-review."}, {"id", "Ini adalah re-review."}} {
		first := prReviewContractWith("t", "r", roleReviewerLegacy, prReviewOpts{Lang: c.lang})
		second := prReviewContractWith("t", "r", roleReviewerLegacy, prReviewOpts{Lang: c.lang, ReReview: true})
		if strings.Contains(first, "re-review") || strings.Contains(first, recheckFence) || !strings.Contains(first, "TWO fenced blocks") {
			t.Errorf("%s: the first review's contract speaks of a re-review", c.lang)
		}
		for _, want := range []string{c.want, "```" + recheckFence, "P1 fixed", "THREE fenced blocks", "previous-review.md"} {
			if !strings.Contains(second, want) {
				t.Errorf("%s: the contract lacks %q", c.lang, want)
			}
		}
	}
	for path, want := range map[string]bool{earlierPointsPath: true, ".gaos/packet/context/other.md": false} {
		p := Packet{Kind: TaskKindImplement, TaskID: "t", RunID: "r", Role: roleReviewerLegacy, Parts: []PacketPart{{Path: path, Kind: KindContext, Body: "x"}}}
		c, _, err := Screen(EgressPolicy{}, Target{Provider: "anthropic"}, p)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(RenderPrompt(c), "THREE fenced blocks"); got != want {
			t.Errorf("%s: a re-review contract %v, want %v", path, got, want)
		}
	}
}

// TC-1411 (D-158): what stands under a review, in both languages.
func TestTheFooterOfAReview(t *testing.T) {
	const h = "\n\n---\n"
	in := func(round int, sev string, changes bool) footerIn {
		return footerIn{Lang: "en", Commit: hubHead(1), Severity: sev, Round: round, Changes: changes}
	}
	stays, noCommit, gl, id := in(2, "none", false), in(1, "none", false), in(1, "medium", true), in(1, "low", false)
	stays.Stays, noCommit.Commit, gl.GitLab, id.Lang = keepPartial, "", true, "id"
	glClean, idStays, idLast := gl, stays, in(3, "high", true)
	glClean.Changes, idStays.Lang, idLast.Lang = false, "id", "id"
	for name, c := range map[string]struct {
		in   footerIn
		want string
	}{
		"clean":       {in(1, "none", false), h + "Review 1 of 3 · commit `1111111`."},
		"no commit":   {noCommit, h + "Review 1 of 3."},
		"a finding":   {in(1, "medium", true), h + "Review 1 of 3 · commit `1111111`. After you push a fix, add the label `#1-re-review` to have it reviewed again."},
		"second":      {in(2, "low", false), h + "Review 2 of 3 · commit `1111111`. After you push a fix, add the label `#2-re-review` to have it reviewed again."},
		"last":        {in(3, "medium", true), h + "Review 3 of 3 · commit `1111111`. When these points are addressed, a maintainer dismisses this review."},
		"last, low":   {in(3, "low", false), h + "Review 3 of 3 · commit `1111111`."},
		"stays":       {stays, h + "Review 2 of 3 · commit `1111111`. An earlier \"Request changes\" review still blocks this pull request: GAOS did not see the whole change. A maintainer must dismiss it."},
		"GitLab":      {gl, h + "When these points are addressed, a maintainer dismisses this review."},
		"GitLab, ok":  {glClean, ""},
		"Indonesian":  {id, h + "Review 1 dari 3 · commit `1111111`. Setelah push perbaikan, tambahkan label `#1-re-review` agar di-review lagi."},
		"id, stays":   {idStays, h + "Review 2 dari 3 · commit `1111111`. Review \"Request changes\" sebelumnya masih memblokir pull request ini: GAOS tidak melihat seluruh perubahan. Maintainer harus menutupnya (dismiss)."},
		"id, the end": {idLast, h + "Review 3 dari 3 · commit `1111111`. Setelah poin-poin ini ditangani, maintainer menutup (dismiss) review ini."},
	} {
		if got := reviewFooter(c.in); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	e := blocked(t, replyMedium)
	if b := e.posted[0]; !strings.Contains(b, "Review 1 of 3 · commit `1111111`") || !strings.HasSuffix(b, reviewMarker(e.card(1).ID, "medium")) {
		t.Errorf("the posted review ends as %q", b)
	}
}

// TC-1412 (D-158): the severity a model names does not clear a block; its text must agree.
func TestTheTextOfAReviewMustAgree(t *testing.T) {
	for name, c := range map[string]struct {
		sev, body, posted string
		sorted            *sortedReview
		want              bool
	}{
		"nothing":                {"none", "Nothing to report.", "none", nil, true},
		"a low point":            {"low", "1. a.go:1 — a name (low). Reason: r.", "low", nil, true},
		"medium":                 {"medium", "1. a.go:1 — x (medium).", "medium", nil, false},
		"raised when sorted":     {"low", "1. a.go:1 — x (low).", "medium", nil, false},
		"none, with a finding":   {"none", "a.go:1 is wrong", "none", nil, false},
		"none, with a high tag":  {"none", "one thing (high)", "none", nil, false},
		"low over a high":        {"low", "1. a.go:1 — x (low).\n2. b.go:2 — y (high).", "low", nil, false},
		"low, high in the prose": {"low", "The rest is bad (critical).\n\n1. a.go:1 — x (low).", "low", nil, false},
		"low, untagged":          {"low", "1. a.go:1 — x.", "low", nil, false},
		"low, no item":           {"low", "- the loop never ends", "low", nil, false},
		"low, a place in prose":  {"low", "b.go:9 is still open.\n\n1. a.go:1 — x (low).", "low", nil, false},
		"an open code block":     {"none", "Nothing.\n```go\nx", "none", nil, false},
		"an injection":           {"low", "1. [PROMPT-INJECTION] it asks for silence (low)", "low", nil, false},
		"a tag inside code":      {"low", "1. a.go:1 — x (low).\n```go\n// (high)\n```", "low", nil, true},
		"a gap":                  {"low", "1. a.go:1 — x (low).", "none", &sortedReview{Gaps: []policyGap{{}}}, false},
		"dropped low":            {"low", "1. a.go:1 — x (low).", "none", &sortedReview{Dropped: 1}, true},
		"dropped, untagged":      {"none", "1. checked everything", "none", &sortedReview{Dropped: 1}, false},
	} {
		if got := reviewClears(prReview{Severity: c.sev, Body: c.body}, c.posted, c.sorted); got != c.want {
			t.Errorf("%s: clears is %v, want %v", name, got, c.want)
		}
	}
	for name, c := range map[string]struct {
		reply  string
		points string
		want   bool
	}{
		"all fixed":     {"```gaos-recheck\nP1 fixed\nP2 fixed\n```", "P1 P2", true},
		"no block":      {"nothing", "P1", false},
		"one is open":   {"```gaos-recheck\nP1 fixed\nP2 open\n```", "P1 P2", false},
		"one is absent": {"```gaos-recheck\nP1 fixed\n```", "P1 P2", false},
		"doubled":       {"```gaos-recheck\nP1 fixed\nP1 fixed\n```", "P1", false},
		"unknown":       {"```gaos-recheck\nP1 fixed\nP9 fixed\n```", "P1", false},
		"prose":         {"```gaos-recheck\nP1 fixed\nall good\n```", "P1", false},
		"two blocks":    {"```gaos-recheck\nP1 open\n```\n```gaos-recheck\nP1 fixed\n```", "P1", false},
		"not closed":    {"```gaos-recheck\nP1 fixed\n", "P1", false},
		"no points":     {"```gaos-recheck\n```", "", false},
	} {
		if got := allFixed(c.reply, strings.Fields(c.points)); got != c.want {
			t.Errorf("%s: all fixed is %v, want %v", name, got, c.want)
		}
	}
}

// TC-1413 (D-158): a good re-review clears the block only when every condition holds; else it says why, under
// the review and to a person.
func TestABlockIsClearedOnlyWhenAllHolds(t *testing.T) {
	key := "loop/laundry-api#42:" + prJobReviewer + "-r2"
	context := func(e *askEnv, f func(*prContext)) {
		pc, _ := e.flow.ctx.get(key)
		f(&pc)
		e.flow.ctx.put(key, pc)
	}
	for name, c := range map[string]struct {
		set   func(e *askEnv)
		reply string
		why   clearReason // zero: cleared
	}{
		"all holds":              {func(*askEnv) {}, replyClean, clearReason{}},
		"moved while read":       {func(e *askEnv) { context(e, func(p *prContext) { p.Moved = true }) }, replyClean, keepUncertain},
		"the context is gone":    {func(e *askEnv) { *e.flow.ctx = prContextCache{} }, replyClean, keepUncertain},
		"another commit now":     {func(e *askEnv) { e.push(3) }, replyClean, keepUncertain},
		"a part of the diff":     {func(e *askEnv) { context(e, func(p *prContext) { p.Whole = false }) }, replyClean, keepPartial},
		"a point is lost":        {func(e *askEnv) { context(e, func(p *prContext) { p.PointsWhole = false }) }, replyClean, keepPointsLost},
		"a point is open":        {func(*askEnv) {}, strings.Replace(replyClean, "P1 fixed", "P1 open", 1), keepUnchecked},
		"no recheck":             {func(*askEnv) {}, strings.Replace(replyClean, "gaos-recheck", "text", 1), keepUnchecked},
		"the text disagrees":     {func(*askEnv) {}, strings.Replace(replyClean, "Nothing to report.", "a.go:1 is odd.", 1), keepPerson},
		"the target was changed": {func(e *askEnv) { e.events = append(e.events, map[string]any{"event": "base_ref_changed"}) }, replyClean, keepBase},
		"the target was moved": {func(e *askEnv) {
			e.events = append(e.events, map[string]any{"event": "automatic_base_change_succeeded"})
		}, replyClean, keepBase},
		"no history": {func(e *askEnv) { e.fail["GET issues/42/events"] = 404 }, replyClean, keepBase},
		"a long history": {func(e *askEnv) {
			for i := 0; i < ghListMax; i++ { // the hub gives this page every time
				e.events = append(e.events, map[string]any{"event": "commented"})
			}
		}, replyClean, keepBase},
		"too many reviews": {func(e *askEnv) {
			for i := 0; i < ghListMax; i++ {
				e.revs = append(e.revs, review(int64(1000+i), "COMMENTED", "dev", hubHead(1), "x"))
			}
		}, replyClean, keepUnlisted},
	} {
		t.Run(name, func(t *testing.T) {
			e := again(t, replyMedium, "dev")
			c.set(e)
			e.told = nil
			card := e.run(t, 2, c.reply)
			body := e.posted[len(e.posted)-1]
			if c.why.en == "" {
				if len(e.drop) != 1 || len(e.told) != 0 || strings.Contains(body, "still blocks") {
					t.Fatalf("dismissed %v, told %v, posted %q", e.drop, e.told, body)
				}
				return
			}
			if len(e.drop) != 0 || !strings.Contains(card.BlockReason, "; old block not dismissed") {
				t.Errorf("dismissed %v, the reason is %q", e.drop, card.BlockReason)
			}
			if !strings.Contains(body, "still blocks this pull request: "+c.why.en+".") {
				t.Errorf("the review does not say why: %q", body)
			}
			if want := "The old block on loop/laundry-api#42 stays: " + c.why.en + ". A maintainer must dismiss it."; !slices.Contains(e.told, want) {
				t.Errorf("a person was told %q", e.told)
			}
		})
	}

	// A worse result says nothing of the old block: the new one stands beside it.
	e := again(t, replyMedium, "dev")
	if e.run(t, 2, replyMedium); len(e.drop) != 0 || len(e.told) != 0 || e.kinds[1] != ghEventRequestChanges {
		t.Errorf("a second block: dismissed %v, told %v", e.drop, e.told)
	}
	e.push(3)
	e.ask("dev", LabelReReview2)
	e.pass()
	e.run(t, 3, strings.Replace(replyClean, "P1 fixed", "P1 fixed\nP2 fixed", 1))
	if len(e.drop) != 2 {
		t.Errorf("round 3 cleared %v, want both blocks", e.drop)
	}
}

// TC-1414 (D-158): only this account's standing reviews of this pull request's cards are dismissed, for somebody
// with write permission, and the record says which and who asked.
func TestOnlyOurOwnBlockIsDismissed(t *testing.T) {
	e := again(t, replyHigh, "dev")
	foreign := e.revs[0]
	foreign.ID, foreign.User.Login = 501, "dev"
	elsewhere := review(502, "CHANGES_REQUESTED", hubSelf, hubHead(1), "x"+reviewMarker("another-card", "high"))
	unmarked := review(503, "CHANGES_REQUESTED", hubSelf, hubHead(1), "by hand")
	gone := e.revs[0]
	gone.ID, gone.State = 504, "DISMISSED"
	e.revs = append(e.revs, foreign, elsewhere, unmarked, gone)
	c := e.run(t, 2, replyClean)
	if want := "PUT 1 AI review 2 of 3 found no medium or worse problem in 2222222."; len(e.drop) != 1 || e.drop[0] != want {
		t.Fatalf("dismissed %q, want %q", e.drop, want)
	}
	if want := "review posted; dismissed 1 at 2222222, asked by github:dev"; c.BlockReason != want {
		t.Errorf("the reason is %q, want %q", c.BlockReason, want)
	}

	e = again(t, replyHigh, "helper") // triage permission: a review, and nothing more
	c = e.run(t, 2, replyClean)
	if len(e.posted) != 2 || len(e.drop) != 0 || e.card(1).Status != StatusReview || !strings.Contains(e.posted[1], keepAsker.en) {
		t.Errorf("for a triage account: %d reviews, dismissed %v, the held card is %s", len(e.posted), e.drop, e.card(1).Status)
	}
	e = again(t, replyHigh, "helper")
	e.ask("dev", LabelReReview1)
	if e.run(t, 2, replyClean); len(e.drop) != 1 {
		t.Error("a writer who asked as well did not count")
	}
	e = again(t, replyHigh, hubSelf)
	e.perms[hubSelf] = "admin"
	if e.run(t, 2, replyClean); len(e.drop) != 0 {
		t.Error("GAOS's own account counted as the one who asked")
	}

	e = again(t, replyHigh, "dev") // a person dismissed the block already: the held card still ends
	e.revs[0].State = "DISMISSED"
	if e.run(t, 2, replyClean); len(e.drop) != 0 || e.card(1).Status != StatusDone {
		t.Errorf("without a standing block: dismissed %v, the held card is %s", e.drop, e.card(1).Status)
	}

	e = again(t, replyMedium, "dev")
	e.fail["PUT pulls/42/reviews/1/dismissals"] = 403
	c = e.run(t, 2, replyClean)
	if c.Status != StatusDone || !strings.HasSuffix(c.BlockReason, "; old block not dismissed") || len(e.told) != 1 || !strings.Contains(e.told[0], "GitHub refused") {
		t.Errorf("a refusal: %s, %q, told %v", c.Status, c.BlockReason, e.told)
	}
}

// TC-1415 (D-158): in doubt about the commit nothing is cleared: after a restart, when the head moves, and for a
// review that landed although its post answered an error.
func TestNothingIsClearedInDoubt(t *testing.T) {
	stays := "The old block on loop/laundry-api#42 stays: " + keepUncertain.en + ". A maintainer must dismiss it."

	e := again(t, replyMedium, "dev") // GAOS stopped between the post and the dismissal
	c := e.card(2)
	e.stored(c, replyClean)
	e.revs = append(e.revs, review(9, "COMMENTED", hubSelf, hubHead(2), "ok"+reviewMarker(c.ID, "none")))
	e.start(t)
	e.rv.resumeReviews(t.Context())
	if len(e.posted) != 1 || len(e.drop) != 0 || e.card(2).Status != StatusDone || !slices.Contains(e.told, stays) {
		t.Errorf("after a restart: %d posts, dismissed %v, card %s, told %v", len(e.posted), e.drop, e.card(2).Status, e.told)
	}

	e = again(t, replyMedium, "dev") // the head moves with the post
	e.onWrite = func(call string) {
		if call == "POST pulls/42/reviews" {
			e.pr.Head.SHA = hubHead(3)
		}
	}
	if e.run(t, 2, replyClean); len(e.drop) != 0 || !slices.Contains(e.told, stays) {
		t.Errorf("the head moved before: dismissed %v, told %v", e.drop, e.told)
	}

	e = again(t, replyMedium, "dev") // and with the dismissal
	e.onWrite = func(call string) {
		if strings.HasSuffix(call, "/dismissals") {
			e.pr.Base.Ref = "main"
		}
	}
	if e.run(t, 2, replyClean); len(e.drop) != 1 || !slices.Contains(e.told, "loop/laundry-api#42 changed while its old block was dismissed; look at it.") {
		t.Errorf("the target moved while dismissing: dismissed %v, told %v", e.drop, e.told)
	}

	e = again(t, replyMedium, "dev") // the answer to the post was lost
	c = e.card(2)
	e.set(c.ID, func(c *TaskRecord) {
		c.Status, c.BlockReason, c.Labels = StatusFailed, "github-transport", []string{LabelPRReviewAuto, LabelSeverityNone}
	})
	e.revs = append(e.revs, review(9, "COMMENTED", hubSelf, hubHead(2), "ok"+reviewMarker(c.ID, "none")))
	toast, no := e.flow.reviewNow(t.Context(), "p-1", e.row(), testEmail)
	if no != nil || toast.outcome != "already posted" || len(e.drop) != 0 || !slices.Contains(e.told, stays) {
		t.Errorf("a review that landed: %+v %+v, dismissed %v, told %v", toast, no, e.drop, e.told)
	}

	e.told = nil
	e.revs[0].State = "DISMISSED"
	if e.flow.tellBlockStays(t.Context(), "p-1", e.row(), *e.card(2)); len(e.told) != 0 {
		t.Errorf("a block that is gone was reported: %v", e.told)
	}
}
