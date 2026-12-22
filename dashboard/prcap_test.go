package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// The pull-request card cap (D-120, docs/designs/pr-card-cap.md). Names are invented (D-085).

func capRow(s *MemStore, pid string, n int) PullRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pullRequests[pullRequestKey(pid, "loop/laundry-api", n)]
}

func capOpen(t *testing.T, s *MemStore, n int) ([]string, Result) {
	t.Helper()
	planned, _, res, err := s.PlanPullRequestCards(context.Background(), "p-1", prEvent(prTypeOpened, "laundry-api", n))
	if err != nil {
		t.Fatalf("open #%d: %v", n, err)
	}
	return planned, res
}

// TC-1026
func TestPRCapRemembersAndOrders(t *testing.T) {
	t.Setenv("GAOS_PR_MAX_OPEN", "2")
	ctx := context.Background()
	s := NewMemStore(1)
	capOpen(t, s, 1)
	if n, _ := s.OpenPRCards(ctx, "p-1"); n != 2 {
		t.Fatalf("open cards %d, want the cap's own count 2", n)
	}
	planned, res := capOpen(t, s, 2)
	first := capRow(s, "p-1", 2).CapSkippedAt
	if len(planned) != 0 || !res.Capped || first == 0 {
		t.Fatalf("a capped pull request: planned %v capped %v mark %d", planned, res.Capped, first)
	}
	// A replay keeps the first time.
	autoFixNow = func() int64 { return first + 60 }
	t.Cleanup(func() { autoFixNow = func() int64 { return time.Now().Unix() } })
	capOpen(t, s, 2)
	if got := capRow(s, "p-1", 2).CapSkippedAt; got != first {
		t.Errorf("a replay moved the mark %d -> %d", first, got)
	}
	// Room frees up, but a new pull request never overtakes the one waiting.
	for _, c := range prCardsOf(s, "p-1") {
		setStatus(s, c.ID, StatusCanceled)
	}
	if planned, res := capOpen(t, s, 3); len(planned) != 0 || !res.Capped || capRow(s, "p-1", 3).CapSkippedAt == 0 {
		t.Errorf("a new pull request overtook the queue: planned %v capped %v", planned, res.Capped)
	}
	// The oldest is planned and its mark cleared; then the next one is.
	if planned, _ := capOpen(t, s, 2); len(planned) != 2 || capRow(s, "p-1", 2).CapSkippedAt != 0 {
		t.Errorf("the oldest waiting pull request was not planned: %v mark %d", planned, capRow(s, "p-1", 2).CapSkippedAt)
	}
	// A reopened pull request's closed row is open again when it waits.
	s.mu.Lock()
	r := s.pullRequests[pullRequestKey("p-1", "loop/laundry-api", 3)]
	r.State, r.CapSkippedAt = PRStateClosed, 0
	s.pullRequests[r.Key] = r
	s.mu.Unlock()
	capOpen(t, s, 3)
	if r := capRow(s, "p-1", 3); r.State != PRStateOpen || r.CapSkippedAt == 0 {
		t.Errorf("a reopened pull request: %s mark %d", r.State, r.CapSkippedAt)
	}
}

func prCardsOf(s *MemStore, pid string) []TaskRecord {
	cs, _ := s.PRCards(context.Background(), pid)
	return cs
}

// TC-1027
func TestPRCapNeverRefusesAMerge(t *testing.T) {
	t.Setenv("GAOS_PR_MAX_OPEN", "2")
	ctx := context.Background()
	s := NewMemStore(1)
	unitAgentOn(t, s, "p-1")
	capOpen(t, s, 1)
	capOpen(t, s, 2) // waits
	ev := prEvent(prTypeMerged, "laundry-api", 2)
	ev.MergeChecked = true
	planned, _, res, err := s.PlanPullRequestCards(ctx, "p-1", ev)
	if err != nil || res.Capped || len(planned) != 1 {
		t.Fatalf("a merge at the cap: planned %v capped %v err %v", planned, res.Capped, err)
	}
	if capRow(s, "p-1", 2).CapSkippedAt != 0 {
		t.Error("a merged pull request still waits for room")
	}
	// A waiting row is not a reviewed one: the D-116 review at merge still applies to it.
	s.mu.Lock()
	r := s.pullRequests[pullRequestKey("p-1", "loop/laundry-api", 9)]
	r.Key, r.ProductID, r.Repo, r.Number, r.Kind, r.State, r.CapSkippedAt = pullRequestKey("p-1", "loop/laundry-api", 9), "p-1", "loop/laundry-api", 9, PRKindReview, PRStateOpen, 1
	s.pullRequests[r.Key] = r
	has := s.hasReviewRowLocked("p-1", "loop/laundry-api", 9)
	s.mu.Unlock()
	if has {
		t.Error("a waiting row counted as a reviewed one")
	}
}

// TC-1028
func TestPRCapReplanOutcomes(t *testing.T) {
	t.Setenv("GAOS_PR_MAX_OPEN", "2")
	ctx := context.Background()
	open := ghPR{Number: 2, Title: "A change", State: "open", AuthorAssociation: "MEMBER"}
	for name, tc := range map[string]struct {
		pr      ghPR
		err     error
		free    bool
		planned bool
		waits   bool
	}{
		"cap still full":  {pr: open, free: false, waits: true},
		"room":            {pr: open, free: true, planned: true},
		"merged meantime": {pr: ghPR{Number: 2, State: "closed", Merged: true, AuthorAssociation: "MEMBER"}, free: true},
		"now a draft":     {pr: ghPR{Number: 2, State: "open", Draft: true, AuthorAssociation: "MEMBER"}, free: true},
		"a stranger":      {pr: ghPR{Number: 2, State: "open", AuthorAssociation: "NONE"}, free: true},
		"gone":            {err: &ghError{Status: 404}, free: true},
		"github down":     {err: &ghError{Status: 502}, free: true, waits: true},
	} {
		s := NewMemStore(1)
		capOpen(t, s, 1)
		capOpen(t, s, 2)
		if tc.free {
			for _, c := range prCardsOf(s, "p-1") {
				setStatus(s, c.ID, StatusCanceled)
			}
		}
		var logs []string
		f := &prFlow{st: s, gh: fakePRSource{pr: tc.pr, err: tc.err}, ctx: &prContextCache{},
			logf: func(m string, a ...any) { logs = append(logs, fmt.Sprintf(m, a...)) }}
		f.replanCapped(ctx)
		r := capRow(s, "p-1", 2)
		got := cardByKey(s, prEvent(prTypeOpened, "laundry-api", 2).Key(prJobReviewer)) != nil
		if got != tc.planned || (r.CapSkippedAt != 0) != tc.waits {
			t.Errorf("%s: planned %v (want %v) waits %v (want %v); logs %v", name, got, tc.planned, r.CapSkippedAt != 0, tc.waits, logs)
		}
	}
}

// TC-1029
func TestPRCapFreesAMergedBlockedE2E(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		reason  string
		planner bool
		cancel  bool
	}{
		"no case line":        {reason: "no QA-case line in the pull request description", cancel: true},
		"catalog in review":   {reason: "catalog pull request https://github.example/x/pull/1 waits for review"},
		"planned case":        {reason: plannedReasonPrefix + "QA-case: CART-1 mode:create"},
		"planner still at it": {reason: "the automation planner failed", planner: true},
	} {
		for _, via := range []string{"merge", "sweep"} {
			s := NewMemStore(1)
			capOpen(t, s, 4)
			e2e := cardByKey(s, prEvent(prTypeOpened, "laundry-api", 4).Key(prJobE2EBuild))
			s.mu.Lock()
			tk := s.taskByIDLocked(e2e.ID)
			tk.Status, tk.BlockReason = StatusBlocked, tc.reason
			if tc.planner {
				s.tasks = append(s.tasks, TaskRecord{ID: "ap-1", DeskID: "p-1", Role: jobAutomationPlanner, Status: StatusReady,
					DedupKey: "automation/p-1/pr:loop/laundry-api#4"})
			}
			s.mu.Unlock()
			if via == "merge" {
				ev := prEvent(prTypeMerged, "laundry-api", 4)
				ev.MergeChecked = true
				if _, _, _, err := s.PlanPullRequestCards(ctx, "p-1", ev); err != nil {
					t.Fatal(err)
				}
			} else {
				s.mu.Lock()
				r := s.pullRequests[pullRequestKey("p-1", "loop/laundry-api", 4)]
				r.State = PRStateMerged
				s.pullRequests[r.Key] = r
				s.mu.Unlock()
				if _, err := s.CancelMergedBlockedE2E(ctx); err != nil {
					t.Fatal(err)
				}
			}
			got := cardByKey(s, e2e.DedupKey).Status
			if (got == StatusCanceled) != tc.cancel {
				t.Errorf("%s via %s: the e2e card is %s", name, via, got)
			}
		}
	}
}

// TC-1030
func TestPRCapIsShownOnThePullRequestsPage(t *testing.T) {
	t.Setenv("GAOS_PR_MAX_OPEN", "2")
	f := prFixtureWithRows(t)
	ctx := context.Background()
	if _, _, _, err := f.s.PlanPullRequestCards(ctx, f.pid, prEvent(prTypeOpened, "laundry-api", 40)); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := f.s.PlanPullRequestCards(ctx, f.pid, prEvent(prTypeOpened, "laundry-api", 41)); err != nil {
		t.Fatal(err)
	}
	body := prSection(prGet(t, f, "/ui/bo/prs"))
	for _, want := range []string{"The card cap", "open pull-request cards", "2 <i>/</i> 2", "1 waiting for room, oldest",
		"waiting for room</span>", "GAOS_PR_MAX_OPEN", "a new pull request never overtakes them", "A merge is never refused"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

// TC-1031
func TestResumeRevisionsHonoursTheClaim(t *testing.T) {
	ctx := context.Background()
	e, _ := revisionEnv(t, 2, nil)
	if _, err := e.s.SetAssigned(ctx, e.pid, []string{"a-13"}, true, testEmail); err != nil {
		t.Fatal(err)
	}
	e.run(fixReplyText(goodFix()))
	_, _ = e.s.SetAssigned(ctx, e.pid, []string{"a-10", "a-13"}, true, testEmail)
	// afterRun holds the round's claim: the 5-minute sweep leaves the record alone.
	e.fx.claim(e.key)
	e.fx.resumeRevisions(ctx)
	if rec, _ := e.revisionRecord(); rec.ReviseDone || cardByKey(e.s, reReviewKey(rvOwner, rvRepo, 91, 2)) != nil {
		t.Errorf("the sweep ran under a held claim: %+v", rec)
	}
	e.fx.release(e.key)
	e.fx.resumeRevisions(ctx)
	if rec, _ := e.revisionRecord(); !rec.ReviseDone {
		t.Errorf("the sweep did not finish once the claim was free: %+v", rec)
	}
}

// TC-1032
func TestPRCapSurvivesARestart(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := t.Context()
	tenant := "conf-pr-cap"
	first := newArcadeTestStore(t, arc, tenant)
	ms, _ := first.Masters(ctx)
	m := ms[0]
	if _, err := first.UpsertPullRequest(ctx, PullRequest{ProductID: m.ID, Repo: m.Repos[0], Number: 7, Kind: PRKindReview,
		Title: "waits", CapSkippedAt: 1234}); err != nil {
		t.Fatal(err)
	}
	second, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := second.PullRequests(ctx, m.ID)
	for _, r := range rows {
		if r.Number == 7 && r.CapSkippedAt == 1234 {
			return
		}
	}
	t.Errorf("capSkippedAt did not survive a reopen: %+v", rows)
}
