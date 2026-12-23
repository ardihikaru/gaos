package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const prReviewCard = "rv-100"

// reviewed is a click's pull request with a finished AI review; the verdict is stored as afterRun stores it.
func (e *prEnv) reviewed(t *testing.T, verdict string) repositoryPR {
	t.Helper()
	pr := e.click(t)
	sev := "none"
	if verdict == verdictFindings {
		sev = "medium"
	}
	e.s.mu.Lock()
	e.s.tasks = append(e.s.tasks, TaskRecord{ID: prReviewCard, DeskID: e.desk, Role: roleReviewerLegacy, DedupKey: "o/r#100:" + prJobReviewer,
		Status: StatusDone, BlockReason: reasonReviewPosted, Labels: []string{LabelPRReviewAuto, "severity:" + sev}})
	e.s.mu.Unlock()
	v := repoPRVerdict{Card: prReviewCard, Commit: pr.Commit, Verdict: verdict}
	if _, found, err := e.store.keepVerdict(t.Context(), e.desk, "O/R#100", prReviewCard, "the reply", v); err != nil || !found {
		t.Fatalf("the verdict was not kept: %v %v", found, err)
	}
	return *e.card(t).Entry.PR
}

func (e *prEnv) pass(t *testing.T) repositoryPR {
	t.Helper()
	if err := e.look(t.Context(), e.card(t)); err != nil {
		t.Fatalf("the watch failed: %v", err)
	}
	return *e.card(t).Entry.PR
}

func (e *prEnv) columnOf(t *testing.T) string {
	t.Helper()
	b, err := e.s.Board(t.Context(), e.desk)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range b.Cards {
		if c.ID == prCard {
			return c.Column
		}
	}
	return ""
}

func (e *prEnv) pull(f func(p *ghPR)) {
	e.gh.mu.Lock()
	defer e.gh.mu.Unlock()
	f(&e.gh.pulls[0])
}

// clickMerge clicks Merge and waits for the work.
func (e *prEnv) clickMerge(t *testing.T, head string) (repositoryPR, error) {
	t.Helper()
	err := e.claimMerge(t.Context(), e.card(t), head, "op")
	e.wg.Wait()
	return *e.card(t).Entry.PR, err
}

const mergeCall = "PUT pulls/100/merge"

// TC-1375 (D-156): the label, the reviewer and the AI review follow the pull request, in this order; a
// step that fails keeps its name, and the next click goes on from it.
func TestWhatFollowsThePullRequest(t *testing.T) {
	for _, c := range []struct{ step, call, code string }{
		{stepLabel, "POST issues/100/labels", "token-refused"},
		{stepReviewer, "POST pulls/100/requested_reviewers", "reviewer-refused"},
		{stepStart, "", codeNotStarted},
	} {
		t.Run(c.step, func(t *testing.T) {
			e := newPREnv(t)
			var started []string
			var no error
			e.start = func(_ context.Context, _, repo string, n int, actor string) error {
				if len(e.gh.labels[n]) == 0 || len(e.gh.asked[n]) == 0 {
					t.Error("the review began before the label and the reviewer")
				}
				if no == nil {
					started = append(started, aiPRRef(repo, n)+" "+actor)
				}
				return no
			}
			status := map[string]int{stepLabel: 403, stepReviewer: 422}[c.step]
			if e.gh.fail[c.call] = status; c.call == "" {
				no = errors.New("AI manager is off.")
			}
			pr := e.click(t)
			if pr.Step != c.step || pr.Fail != c.code || pr.State != repoPROpen || pr.Number != 100 || len(started) != 0 {
				t.Fatalf("stopped as %+v with %v started", pr, started)
			}
			if c.step == stepStart && pr.FailText != "AI manager is off." {
				t.Fatalf("the reason became %q", pr.FailText)
			}
			e.heal()
			no = nil
			if pr = e.click(t); pr.Step != "" || pr.Fail != "" || pr.FailText != "" || strings.Join(started, ",") != "o/r#100 op" {
				t.Fatalf("the second click ended as %+v with %v started", pr, started)
			}
			if got := strings.Join(e.gh.labels[100], ","); got != LabelAIAssisted {
				t.Fatalf("the labels are %q", got)
			}
			if len(e.gh.asked[100]) == 0 || len(e.gh.pulls) != 1 {
				t.Fatalf("reviewers %v, %d pull requests", e.gh.asked[100], len(e.gh.pulls))
			}
		})
	}

	t.Run("a pull request from before the label", func(t *testing.T) {
		e := newPREnv(t)
		e.click(t)
		e.gh.labels = nil
		ran := 0
		e.start = func(context.Context, string, string, int, string) error { ran++; return nil }
		if err := e.claim(t.Context(), e.card(t), seenReview, "op"); err != nil {
			t.Fatal(err)
		}
		e.wg.Wait()
		if pr := e.card(t).Entry.PR; pr.Step != "" || ran != 1 || len(e.gh.labels[100]) != 1 || len(e.gh.pulls) != 1 {
			t.Fatalf("Review now ended as %+v, %d reviews, labels %v", pr, ran, e.gh.labels)
		}
	})
	t.Run("a retry after the review has finished", func(t *testing.T) {
		e := newPREnv(t)
		e.gh.fail["POST pulls/100/requested_reviewers"] = 422
		e.reviewed(t, verdictClean)
		e.heal()
		if pr := e.click(t); pr.Step != "" || pr.Review == nil {
			t.Fatalf("got %+v; the verdict must survive a step's write", pr)
		}
		if pr := e.pass(t); pr.OK != pr.Commit {
			t.Fatalf("got %+v; it belongs in Merge OK", pr)
		}
	})
}

// TC-1380 (D-156): each condition alone keeps a card out of Merge OK, and takes it out again.
func TestWhenACardIsInMergeOK(t *testing.T) {
	yes, no := true, false
	for name, c := range map[string]struct {
		change func(e *prEnv)
		want   string // the column
		stays  bool   // "not known" changes nothing
	}{
		"nothing":         {func(e *prEnv) {}, ColMergeOK, true},
		"a hook":          {func(e *prEnv) { e.pull(func(p *ghPR) { p.MergeableState = "has_hooks" }) }, ColMergeOK, true},
		"a new commit":    {func(e *prEnv) { e.pull(func(p *ghPR) { p.Head.SHA = fakeHead }) }, ColReview, false},
		"a fork":          {func(e *prEnv) { e.pull(func(p *ghPR) { p.Head.Repo.FullName = "x/r" }) }, ColReview, false},
		"a draft":         {func(e *prEnv) { e.pull(func(p *ghPR) { p.Draft = true }) }, ColReview, false},
		"another base":    {func(e *prEnv) { e.pull(func(p *ghPR) { p.Base.Ref = "main" }) }, ColReview, false},
		"a conflict":      {func(e *prEnv) { e.pull(func(p *ghPR) { p.Mergeable, p.MergeableState = &no, "dirty" }) }, ColReview, false},
		"blocked":         {func(e *prEnv) { e.pull(func(p *ghPR) { p.MergeableState = "blocked" }) }, ColReview, false},
		"behind":          {func(e *prEnv) { e.pull(func(p *ghPR) { p.MergeableState = "behind" }) }, ColReview, false},
		"a failed check":  {func(e *prEnv) { e.pull(func(p *ghPR) { p.MergeableState = "unstable" }) }, ColReview, false},
		"closed":          {func(e *prEnv) { e.pull(func(p *ghPR) { p.State = "closed" }) }, ColReview, false},
		"still computing": {func(e *prEnv) { e.pull(func(p *ghPR) { p.Mergeable, p.MergeableState = nil, "unknown" }) }, ColReview, true},
		"computing state": {func(e *prEnv) { e.pull(func(p *ghPR) { p.Mergeable, p.MergeableState = &yes, "unknown" }) }, ColReview, true},
		"changes requested, then a comment": {func(e *prEnv) {
			e.gh.reviews = []ghReviewRead{personReview("Ann", "CHANGES_REQUESTED"), personReview("ann", "COMMENTED")}
		}, ColReview, false},
		"changes requested, then approved": {func(e *prEnv) {
			e.gh.reviews = []ghReviewRead{personReview("ann", "CHANGES_REQUESTED"), personReview("ann", "APPROVED")}
		}, ColMergeOK, true},
		"a full page of reviews": {func(e *prEnv) { e.gh.reviews = make([]ghReviewRead, ghListMax) }, ColReview, false},
		"the review was not posted": {func(e *prEnv) {
			e.s.mu.Lock()
			e.s.taskByIDLocked(prReviewCard).BlockReason = "review-stale (head moved)"
			e.s.mu.Unlock()
		}, ColReview, false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPREnv(t)
			e.reviewed(t, verdictClean)
			c.change(e)
			e.pass(t)
			if got := e.columnOf(t); got != c.want {
				t.Errorf("before: the card is in %s, want %s", got, c.want)
			}
			e = newPREnv(t)
			e.reviewed(t, verdictClean)
			if e.pass(t); e.columnOf(t) != ColMergeOK {
				t.Fatal("a clean review does not put the card in Merge OK")
			}
			c.change(e)
			e.pass(t)
			if in := e.columnOf(t) == ColMergeOK; in != c.stays {
				t.Errorf("after: in Merge OK is %v, want %v", in, c.stays)
			}
		})
	}
	for _, v := range []string{verdictFindings, verdictMoved, verdictPartial, verdictUnread} {
		e := newPREnv(t)
		e.reviewed(t, v)
		if pr := e.pass(t); pr.OK != "" {
			t.Errorf("a review that is %s puts the card in Merge OK", v)
		}
	}
	// A card that ran again leaves at once, with GitHub away.
	e := newPREnv(t)
	e.reviewed(t, verdictClean)
	e.pass(t)
	e.gh.fail["GET pulls/100"] = 502
	e.rerun(2)
	if got := e.columnOf(t); got != ColReview {
		t.Errorf("after another run the card is in %s", got)
	}
}

func personReview(login, state string) (r ghReviewRead) {
	r.User.Login, r.State = login, state
	return
}

// TC-1378 (D-156): the verdict of one reply is stored once; another run of the review replaces it, and a
// change of a file's mode makes it partial.
func TestTheVerdictIsKeptWithTheReply(t *testing.T) {
	e := newPREnv(t)
	pr := e.reviewed(t, verdictClean)
	keep := func(reply, verdict string) string {
		t.Helper()
		got, _, err := e.store.keepVerdict(t.Context(), e.desk, "o/r#100", prReviewCard, reply, repoPRVerdict{Card: prReviewCard, Commit: pr.Commit, Verdict: verdict})
		if err != nil {
			t.Fatal(err)
		}
		if stored := e.card(t).Entry.PR.Review; *stored != got {
			t.Fatalf("answered %+v, stored %+v", got, stored)
		}
		return got.Verdict
	}
	if got := keep("the reply", verdictUnread); got != verdictClean {
		t.Errorf("the same reply after a restart became %q", got)
	}
	if got := keep("another reply", verdictFindings); got != verdictFindings {
		t.Errorf("a new run kept %q", got)
	}
	e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) {
		p := *b.PR
		p.Files = []repositoryPRFile{{Kind: changeChanged, Path: "run.sh", Mode: true}}
		b.PR = &p
	})
	if got := keep("a third reply", verdictClean); got != verdictPartial {
		t.Errorf("with a mode change it is %q", got)
	}
	if _, found, _ := e.store.keepVerdict(t.Context(), e.desk, "o/r#7", "x", "r", repoPRVerdict{}); found {
		t.Error("a pull request that no card opened has a record")
	}
	e.db.failCommit = true
	if _, _, err := e.store.keepVerdict(t.Context(), e.desk, "o/r#100", prReviewCard, "a fourth", repoPRVerdict{}); err == nil {
		t.Error("a verdict that could not be stored gave no error")
	}
}

// TC-1381 (D-156): one click, one merge, of the commit that was shown.
func TestAClickMergesTheReviewedCommit(t *testing.T) {
	ready := func(t *testing.T) (*prEnv, string) {
		e := newPREnv(t)
		e.reviewed(t, verdictClean)
		return e, e.pass(t).OK
	}
	t.Run("merged", func(t *testing.T) {
		e, head := ready(t)
		pr, err := e.clickMerge(t, head)
		if err != nil || pr.Merged == nil || pr.Merged.By != "op" || pr.Merged.Login != "octo-writer" || pr.OK != "" || pr.State != repoPROpen || pr.Step != "" {
			t.Fatalf("got %+v, merged %+v, %v", pr, pr.Merged, err)
		}
		if in := e.gh.bodies[mergeCall]; in["sha"] != head || in["merge_method"] != "merge" || len(in) != 2 {
			t.Fatalf("GitHub was asked %v", in)
		}
		if st := taskStatusOf(e.s, prCard); st != StatusDone {
			t.Fatalf("the card is in %s", st)
		}
		e.s.mu.RLock()
		ev := e.s.events[len(e.s.events)-2:]
		e.s.mu.RUnlock()
		if ev[0].Payload.Rule != RulePRMerged || ev[0].Payload.Actor != "op" || !strings.Contains(ev[0].Text, "#100 merged by op") || !strings.Contains(ev[0].Text, head[:7]) ||
			ev[1].Type != TaskMoved || ev[1].Payload.To != StatusDone || ev[1].Seq != ev[0].Seq+1 {
			t.Fatalf("the timeline says %+v", ev)
		}
		if _, err := e.clickMerge(t, head); !errors.Is(err, ErrRejected) || e.gh.count(mergeCall) != 1 {
			t.Fatalf("a second click gave %v and %d merges", err, e.gh.count(mergeCall))
		}
	})
	t.Run("two clicks", func(t *testing.T) {
		e, head := ready(t)
		c := e.card(t)
		var wg sync.WaitGroup
		won := make(chan bool, 8)
		for range 8 {
			wg.Add(1)
			go func() { defer wg.Done(); won <- e.claimMerge(t.Context(), c, head, "op") == nil }()
		}
		wg.Wait()
		e.wg.Wait()
		n := 0
		for range 8 {
			if <-won {
				n++
			}
		}
		if n != 1 || e.gh.count(mergeCall) != 1 {
			t.Fatalf("%d clicks won with %d merges", n, e.gh.count(mergeCall))
		}
	})
	for status, want := range map[int]string{405: "does not allow merge commits", 409: "commits that GAOS did not make", 403: "Contents: write"} {
		t.Run(itoa(status), func(t *testing.T) {
			e, head := ready(t)
			e.gh.fail[mergeCall] = status
			pr, err := e.clickMerge(t, head)
			if err != nil || pr.Merged != nil || pr.State != repoPROpen || pr.Step != "" || !strings.Contains(pr.FailText, want) || pr.MergeBy != "" {
				t.Fatalf("got %+v, %v", pr, err)
			}
			if st := taskStatusOf(e.s, prCard); st != StatusReview {
				t.Fatalf("the card is in %s", st)
			}
			e.heal()
			if pr, err = e.clickMerge(t, head); err != nil || pr.Merged == nil {
				t.Fatalf("the next click gave %+v, %v", pr, err)
			}
		})
	}
	t.Run("the answer is lost", func(t *testing.T) {
		e, head := ready(t)
		e.gh.lose[mergeCall] = true
		if pr, err := e.clickMerge(t, head); err != nil || pr.Merged == nil || pr.Merged.By != "op" || taskStatusOf(e.s, prCard) != StatusDone {
			t.Fatalf("got %+v, %v", pr, err)
		}
	})
	t.Run("GAOS stops in the middle", func(t *testing.T) {
		for _, merged := range []bool{true, false} {
			e, head := ready(t)
			e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) {
				p := *b.PR
				p.State, p.Step, p.MergeBy, p.MergeAs, p.At = repoPRWorking, stepMerge, "op", "octo-writer", time.Now().Unix()-repoPRStale
				b.PR = &p
			})
			if merged {
				e.pull(func(p *ghPR) { p.Merged, p.State, p.MergedBy.Login = true, "closed", "octo-writer" })
			}
			if n := len(e.store.watchedRepositoryCards(time.Now().Unix())); n != 1 {
				t.Fatalf("the watch looks at %d cards", n)
			}
			pr := e.pass(t)
			if merged && (pr.Merged == nil || pr.Merged.By != "op") || !merged && (pr.Merged != nil || pr.OK != head || pr.State != repoPROpen || pr.Step != "") {
				t.Fatalf("merged=%v ended as %+v", merged, pr)
			}
			if !merged && pr.MergeBy != "" {
				t.Fatalf("a click that merged nothing is still kept: %q", pr.MergeBy)
			}
		}
	})
}

// TC-1382 (D-156): what changed since the operator looked stops the merge before GitHub is asked.
func TestAMergeChecksEverythingAgain(t *testing.T) {
	for name, change := range map[string]func(e *prEnv){
		"a new commit":   func(e *prEnv) { e.pull(func(p *ghPR) { p.Head.SHA = fakeHead }) },
		"another base":   func(e *prEnv) { e.pull(func(p *ghPR) { p.Base.Ref = "main" }) },
		"a request":      func(e *prEnv) { e.gh.reviews = []ghReviewRead{personReview("ann", "CHANGES_REQUESTED")} },
		"a CI file":      func(e *prEnv) { e.gh.put(fakeHead, ".github/workflows/ci.yml", "100644", "on: push") },
		"public":         func(e *prEnv) { e.gh.private = false },
		"GitHub is away": func(e *prEnv) { e.gh.fail["GET pulls/100"] = 502 },
		"withdrawn":      func(e *prEnv) { delete(e.allowed, "o/r") },
		"run again":      func(e *prEnv) { e.rerun(2) },
		"moved":          func(e *prEnv) { e.edit(func(task *TaskRecord, _ *repositoryTaskEntry) { task.Status = StatusReady }) },
		"no longer OK": func(e *prEnv) {
			e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) { p := *b.PR; p.OK = ""; b.PR = &p })
		},
		"a replay": func(e *prEnv) { e.s.mu.Lock(); e.s.replayAtSeq = 1; e.s.mu.Unlock() },
	} {
		t.Run(name, func(t *testing.T) {
			e := newPREnv(t)
			e.reviewed(t, verdictClean)
			head := e.pass(t).OK
			change(e)
			pr, err := e.clickMerge(t, head)
			if e.gh.count(mergeCall) != 0 || pr.Merged != nil || (err == nil && pr.FailText == "") {
				t.Fatalf("%d merges, %+v, %v", e.gh.count(mergeCall), pr, err)
			}
		})
	}
	e := newPREnv(t)
	e.reviewed(t, verdictClean)
	e.pass(t)
	for _, head := range []string{"", fakeHead} {
		if _, err := e.clickMerge(t, head); !errors.Is(err, ErrRejected) {
			t.Errorf("the head %q gave %v", head, err)
		}
	}
	for _, c := range [][2]string{{"main", fakeHead}, {prRef, ""}, {prRef, "main"}} {
		if err := e.repositoryPRs.gh.mergePull(t.Context(), "o/r", 100, c[0], c[1]); err == nil {
			t.Errorf("a merge of %q at %q was sent", c[0], c[1])
		}
	}
	if e.gh.count(mergeCall) != 0 {
		t.Error("GitHub was asked to merge")
	}
}

// TC-1384 (D-156): a merge on GitHub finishes the card once, and names nobody of GAOS.
func TestAMergeOnGitHubFinishesTheCard(t *testing.T) {
	merge := func(e *prEnv, login string) {
		e.pull(func(p *ghPR) { p.Merged, p.State, p.MergeCommitSHA, p.MergedBy.Login = true, "closed", fakeHead, login })
	}
	e := newPREnv(t)
	e.reviewed(t, verdictFindings)
	merge(e, "ann")
	pr := e.pass(t)
	if pr.Merged == nil || pr.Merged.By != "" || pr.Merged.Login != "ann" || taskStatusOf(e.s, prCard) != StatusDone {
		t.Fatalf("got %+v, merged %+v", pr, pr.Merged)
	}
	if n := len(e.store.watchedRepositoryCards(time.Now().Unix())); n != 0 {
		t.Fatalf("the watch still looks at %d cards", n)
	}

	e = newPREnv(t) // a click that never reached GitHub does not get another person's merge
	e.reviewed(t, verdictClean)
	e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) {
		p := *b.PR
		p.MergeBy, p.MergeAs = "op", "octo-writer"
		b.PR = &p
	})
	merge(e, "ann")
	if pr := e.pass(t); pr.Merged == nil || pr.Merged.By != "" {
		t.Fatalf("the merge is recorded as %+v", pr.Merged)
	}

	e = newPREnv(t) // the card ran again
	e.click(t)
	e.rerun(2)
	merge(e, "ann")
	if pr := e.pass(t); pr.Merged == nil || taskStatusOf(e.s, prCard) != StatusReview {
		t.Fatalf("got %+v with the card in %s", pr, taskStatusOf(e.s, prCard))
	}

	e = newPREnv(t) // the database refuses: memory stays as it was
	e.click(t)
	merge(e, "ann")
	e.db.failCommit = true
	if err := e.look(t.Context(), e.card(t)); err == nil {
		t.Fatal("a merge that could not be stored gave no error")
	}
	if e.card(t).Entry.PR.Merged != nil || taskStatusOf(e.s, prCard) != StatusReview {
		t.Fatal("memory changed although the database refused")
	}
}

// TC-1385 (D-156): the watch leaves a record alone that a click works on, keeps to its pace, and a step's
// write keeps what the watch learned.
func TestTheWatchAndAClick(t *testing.T) {
	e := newPREnv(t)
	e.reviewed(t, verdictClean)
	busy := func(at int64) {
		e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) {
			p := *b.PR
			p.State, p.Step, p.At = repoPRWorking, stepReviewer, at
			b.PR = &p
		})
	}
	c := e.card(t)
	busy(time.Now().Unix())
	if err := e.look(t.Context(), c); err != nil || e.card(t).Entry.PR.OK != "" || e.card(t).Entry.PR.State != repoPRWorking {
		t.Fatalf("the watch changed a busy record: %+v, %v", e.card(t).Entry.PR, err)
	}
	if n := len(e.store.watchedRepositoryCards(time.Now().Unix())); n != 0 {
		t.Fatal("a busy record is watched")
	}
	e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) { p := *b.PR; p.State, p.Step = repoPROpen, ""; b.PR = &p })
	head := e.pass(t).OK
	stale := *e.card(t).Entry.PR
	stale.OK, stale.Review = "", nil
	if err := e.store.recordRepositoryPR(t.Context(), e.card(t), stale); err != nil || e.card(t).Entry.PR.OK != head || e.card(t).Entry.PR.Review == nil {
		t.Fatalf("a step's write lost what the watch knew: %+v, %v", e.card(t).Entry.PR, err)
	}

	// The pace: once a minute in the first hour, then every five.
	now := time.Now()
	reads := func(at time.Time) int {
		e.watch(t.Context(), at)
		n := 0
		e.gh.mu.Lock()
		for _, call := range e.gh.calls {
			if call == "GET pulls/100" {
				n++
			}
		}
		e.gh.mu.Unlock()
		return n
	}
	first := reads(now)
	if reads(now.Add(30*time.Second)) != first || reads(now.Add(61*time.Second)) != first+1 {
		t.Error("a fresh pull request is not read once a minute")
	}
	later := now.Add(2 * time.Hour)
	n := reads(later)
	if reads(later.Add(2*time.Minute)) != n || reads(later.Add(5*time.Minute+time.Second)) != n+1 {
		t.Error("an old one is not read every five minutes")
	}
	e.gh.fail["GET pulls/100"] = 502
	n = reads(later.Add(20 * time.Minute))
	if reads(later.Add(26*time.Minute)) != n {
		t.Error("a failure does not slow the watch down")
	}
	if e.columnOf(t) != ColMergeOK {
		t.Error("GitHub being away took the card out of Merge OK")
	}
	var none *repositoryPRs
	none.watch(t.Context(), now) // repository tasks are off
}

// TC-1386, TC-1387 (D-156): the column is the same everywhere it is shown; whatever speaks of a status, and
// the ranks, stay with Review. Every move the column refuses says why, to the client too.
func TestTheMergeOKColumn(t *testing.T) {
	e := newPREnv(t)
	e.reviewed(t, verdictClean)
	head := e.pass(t).OK
	ctx := t.Context()
	page, err := e.s.BoardPage(ctx, e.desk, BoardQuery{}, BoardWindow{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range page.Columns {
		want := 0
		if c.ID == ColMergeOK {
			want = 1
		}
		got := 0
		for _, card := range c.Cards {
			if card.ID == prCard {
				got++
			}
		}
		if got != want || (c.ID == ColMergeOK && c.Matched != 1) {
			t.Errorf("column %s shows the card %d times (matched %d)", c.ID, got, c.Matched)
		}
	}
	table, _ := e.s.BoardPage(ctx, e.desk, BoardQuery{View: "table"}, BoardWindow{})
	found := false
	for _, r := range table.Rows {
		found = found || r.ID == prCard && r.Column == ColMergeOK && r.Status == StatusReview
	}
	one, _ := e.s.BoardCard(ctx, e.desk, prCard)
	if !found || one.Column != ColMergeOK || strings.Join(one.Moves, ",") != "ready,canceled" {
		t.Errorf("the table has it: %v; one card: %s, moves %v", found, one.Column, one.Moves)
	}
	if columnOf(StatusReview) != ColReview {
		t.Error("the status REVIEW has another column now")
	}
	doc := boardRefusals()
	for to, want := range map[string]string{ColDone: whyDoneMergeOK, ColReview: whyBackMergeOK, ColMergeOK: whyOrderMergeOK, "": whyOrderMergeOK, ColBlocked: "", ColWorking: ""} {
		_, err := e.s.MoveCard(ctx, e.desk, prCard, CardMove{Column: to})
		if !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), want) {
			t.Errorf("a move to %q gave %v", to, err)
		}
		if got, ok := doc.ByStatus[refusalMergeOK][to]; ok && !strings.Contains(err.Error(), got) {
			t.Errorf("the client is told %q for %q, the server says %v", got, to, err)
		}
	}
	if doc.ByStatus[refusalMergeOK][ColDone] != whyDoneMergeOK || doc.ByStatus[refusalMergeOK][ColReady] != "" {
		t.Errorf("the client's refusals are %v", doc.ByStatus[refusalMergeOK])
	}
	for _, s := range taskStatuses() {
		if a, _ := legalMove(TaskRecord{Status: s}, ColMergeOK); a != "" {
			t.Errorf("a %s card can be dropped into Merge OK", s)
		}
	}

	// Nothing moves while the merge is sent.
	e.gh.on = func(call string) {
		if call == mergeCall {
			if _, err := e.s.MoveCard(ctx, e.desk, prCard, CardMove{Column: ColReady}); err == nil || !strings.Contains(err.Error(), whyMerging) {
				t.Errorf("a move during the merge gave %v", err)
			}
		}
	}
	if pr, err := e.clickMerge(t, head); err != nil || pr.Merged == nil {
		t.Fatalf("got %+v, %v", pr, err)
	}
	e = newPREnv(t)
	e.reviewed(t, verdictClean)
	e.pass(t)
	if _, err := e.s.MoveCard(ctx, e.desk, prCard, CardMove{Column: ColReady}); err != nil {
		t.Errorf("a card in Merge OK cannot run again: %v", err)
	}
	if got := e.columnOf(t); got != ColReady {
		t.Errorf("it went to %s", got)
	}
}

// TC-1383 (D-156): who may merge, and what the section says and offers. Reading it writes nothing.
func TestTheMergeOnThePage(t *testing.T) {
	autoFixAdminsFile(t, 0o600, testEmail)
	e := newPREnv(t)
	srv := e.server(t)
	get, post := "/ui/repository-result/"+e.desk+"/"+prCard, "/products/"+e.desk+"/board/cards/"+prCard+"/merge"
	page := func() string { return do(t, srv, "GET", get, nil, boCookies()...).Body.String() }
	has := func(name string, want ...string) {
		t.Helper()
		e.pulls.kept = nil
		body := page()
		for _, x := range want {
			if no, found := strings.CutPrefix(x, "!"); found == strings.Contains(body, strings.TrimPrefix(x, "!")) {
				t.Errorf("%s: %q present=%v in\n%s", name, no, found, body)
			}
		}
	}
	has("before", "GAOS then starts one paid AI review.")
	e.click(t)
	has("not reviewed", "has not reviewed this pull request", "Review now", "one paid AI run", `"seen":"review"`, "!Merge into", "age_test.go", "/pull/100/files")
	add := func(status, reason string, labels ...string) {
		e.s.mu.Lock()
		defer e.s.mu.Unlock()
		e.s.tasks = append(e.s.tasks[:0:0], e.s.tasks...)
		for i := range e.s.tasks {
			if e.s.tasks[i].ID == prReviewCard {
				e.s.tasks = append(e.s.tasks[:i], e.s.tasks[i+1:]...)
				break
			}
		}
		e.s.tasks = append(e.s.tasks, TaskRecord{ID: prReviewCard, DeskID: e.desk, Role: roleReviewerLegacy, DedupKey: "o/r#100:" + prJobReviewer,
			Status: status, BlockReason: reason, Labels: append(labels, LabelPRReviewAuto)})
	}
	add(StatusReady, "")
	has("planned", "has not started yet", "!Review now")
	add(StatusRunning, "")
	has("running", "The AI is reviewing this pull request.", "!Review now")
	add(StatusFailed, "review-unreadable")
	has("failed", "stopped: review-unreadable.", "Review now")
	add(StatusCanceled, "")
	has("canceled", "A person must look at the review.", "Open the review card", "!Review now")
	add(StatusDone, reasonReviewPosted, "severity:medium")
	has("reviewed before", "It is not known what the AI read.", "You can merge it there.", "!Merge into", "!Review now")
	verdict := func(v string) {
		e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) {
			p := *b.PR
			p.Review = &repoPRVerdict{Card: prReviewCard, Commit: p.Commit, Verdict: v}
			b.PR = &p
		})
	}
	verdict(verdictFindings)
	has("findings", "The AI reported a medium issue.", "!Merge into", "!Policy proposals")
	add(StatusDone, reasonReviewPosted, "severity:none")
	has("findings no policy covers", "not in its review on GitHub", `href="proposals"`, "!Merge into", "!Read it on GitHub")
	add(StatusDone, reasonReviewPosted, "severity:medium")
	verdict(verdictPartial)
	has("partial", "did not see the whole change", "!Merge into")
	verdict(verdictClean)
	e.pull(func(p *ghPR) { p.MergeableState = "unstable" })
	has("checks", "Checks on GitHub failed or are still running.", "!Merge into")
	e.pull(func(p *ghPR) { p.MergeableState = "clean" })
	before := len(e.s.events)
	head := e.card(t).Entry.PR.Commit
	has("ready", "found no issues in commit "+head[:7], "Look at the files yourself", "adds a merge commit to develop", "must be closed by hand", "Merge into develop", head, "!Try again")
	if len(e.s.events) != before || e.card(t).Entry.PR.OK != "" {
		t.Fatal("reading the section wrote something")
	}
	e.pass(t)
	board := do(t, srv, "GET", "/p/"+e.desk+"/board", nil, boCookies()...)
	if to := board.Header().Get("Location"); to != "" {
		board = do(t, srv, "GET", to, nil, boCookies()...)
	}
	if b := board.Body.String(); !strings.Contains(b, `id="mg-`+prCard+`"`) || !strings.Contains(b, `data-timing-at="result"`) {
		t.Error("the card in Merge OK has no Merge button")
	}

	form := url.Values{"head": {head}}
	if w := do(t, srv, "POST", post, form); w.Code != http.StatusUnauthorized {
		t.Errorf("signed out gave %d", w.Code)
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	if w := do(t, srv, "POST", post, form, boCookies()...); w.Code != http.StatusForbidden {
		t.Errorf("not an admin gave %d", w.Code)
	}
	has("not an admin", "Your account cannot merge pull requests.", "!Merge into")
	autoFixAdminsFile(t, 0o600, testEmail)
	if w := do(t, srv, "POST", post, url.Values{"head": {fakeHead}}, boCookies()...); w.Code != http.StatusConflict {
		t.Errorf("an old page gave %d", w.Code)
	}
	if e.wg.Wait(); e.gh.count(mergeCall) != 0 {
		t.Fatal("a refused click merged")
	}
	for step, label := range map[string]string{stepLabel: "Review now", stepStart: "Review now", stepMerge: "Merge into develop"} {
		was := *e.card(t).Entry.PR
		e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) {
			p := was
			p.State, p.Step, p.At = repoPRWorking, step, time.Now().Unix()
			b.PR = &p
		})
		has("busy: "+step, " disabled>"+label+"</button>", "!Try again")
		e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) { b.PR = &was })
	}
	e.gh.fail[mergeCall] = 405
	if w := do(t, srv, "POST", post, form, boCookies()...); w.Code != http.StatusOK {
		t.Fatalf("the click gave %d: %s", w.Code, w.Body)
	}
	e.wg.Wait()
	has("refused by GitHub", "The merge was stopped. GitHub refused the merge", "Merge into develop")
	e.heal()
	do(t, srv, "POST", post, form, boCookies()...)
	e.wg.Wait()
	has("merged", "was merged by ", "!Merge into", "!Try again")
}

// TC-1376, TC-1377 (D-156): GAOS starts the review of its own pull request without the forge's event; a
// review that is there already is as good as started, and a refusal is an error with its words.
func TestGAOSStartsTheReviewItself(t *testing.T) {
	start := func(e *reviewEnv, repo string) error { return e.srv.startOwnReview(t.Context(), "p-1", repo, 42, "op") }
	e, _ := newReviewEnv(t)
	if err := start(e, "Loop/Laundry-API"); err != nil {
		t.Fatalf("the review did not start: %v", err)
	}
	if c := e.cards(t); len(c) != 1 || c[0].Status != StatusRunning && c[0].Status != StatusDispatched {
		t.Fatalf("the cards are %+v", c)
	}
	if e.srv.flow.handle(t.Context(), e.event()); len(e.cards(t)) != 1 {
		t.Fatal("the event planned a second review")
	}
	if err := start(e, "loop/laundry-api"); err != nil || len(e.cards(t)) != 1 {
		t.Fatalf("a second start gave %v and %d cards", err, len(e.cards(t)))
	}

	e, _ = newReviewEnv(t)
	switchAI(t, e.st, false)
	if err := start(e, "loop/laundry-api"); err == nil || !strings.Contains(err.Error(), "AI manager is off") {
		t.Errorf("with the switch off: %v", err)
	}
	e, _ = newReviewEnv(t)
	if err := start(e, "other/repo"); err == nil {
		t.Error("a repository that GAOS does not follow was reviewed")
	}
	e, g := newReviewEnv(t)
	g.pr.Draft = true
	if err := start(e, "loop/laundry-api"); err == nil || !strings.Contains(err.Error(), "it is a draft") {
		t.Errorf("a draft gave %v", err)
	}
}
