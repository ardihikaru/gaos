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

// Review now (D-143, docs/designs/manual-pr-review.md §2). Names are invented (D-085).

type reviewEnv struct {
	srv   *server
	st    *MemStore
	aim   *fakeAIM
	calls int
}

type reviewForge struct {
	e   *reviewEnv
	pr  ghPR
	err error
	mu  *sync.Mutex
	on  func() // runs inside the read of the pull request
	add string // the diff
}

func (g *reviewForge) pullRequest(context.Context, string, string, int) (ghPR, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.e.calls++
	if g.on != nil {
		g.on()
	}
	return g.pr, g.err
}

func (g *reviewForge) pullFiles(context.Context, string, string, int) ([]ghFile, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.e.calls++
	return []ghFile{{Filename: "a.go", Patch: "+x" + g.add}}, nil
}

// newReviewEnv is p-1 following loop/laundry-api with pull request 42 opened and its review dropped
// while the switch was off. The switch is on again, the signed-in account is an auto-fix admin and a
// fake gateway would run the turn.
func newReviewEnv(t *testing.T) (*reviewEnv, *reviewForge) {
	t.Helper()
	t.Setenv("GAOS_RUNNER", "manual")
	autoFixAdminsFile(t, 0o600, testEmail)
	srv, st := newTestServer(t)
	st.mu.Lock()
	m := st.masterPtr("p-1")
	if !productOwns(m.Repos, "loop", "laundry-api") {
		m.Repos = append(m.Repos, "loop/laundry-api")
	}
	st.mu.Unlock()
	e := &reviewEnv{srv: srv, st: st}
	pr := openPR()
	pr.Number = 42
	g := &reviewForge{e: e, pr: pr, mu: &sync.Mutex{}}
	srv.flow = &prFlow{st: st, gh: g, ctx: &prContextCache{}, logf: func(string, ...any) {}}
	oldReady := prContextReady
	prContextReady = func(k string) bool { _, ok := srv.flow.ctx.get(k); return ok }
	t.Cleanup(func() { prContextReady = oldReady })
	st.SetPRHooks(func(tk TaskRecord) []PacketPart { return prPacketParts(srv.flow.ctx, tk) }, nil)
	f, ad := newFakeAIM(t)
	f.pending = 1 << 20 // the turn never ends during a test
	ad.Client.Switch = st.AIFlag()
	st.SetAdapter(ad)
	srv.adapter = ad
	e.aim = f
	switchAI(t, st, false)
	if srv.flow.handle(context.Background(), e.event()) != flowDone {
		t.Fatal("the delivery was not handled")
	}
	switchAI(t, st, true)
	if len(aiNotices(t, st, noticeAIDropped)) != 1 || len(e.cards(t)) != 0 {
		t.Fatal("the fixture must start with one drop notice and no reviewer card")
	}
	e.calls = 0
	return e, g
}

func (e *reviewEnv) event() PREvent {
	return PREvent{Kind: "github", Type: prTypeOpened, Org: "loop", Repo: "laundry-api", PRNumber: 42, Title: "A change"}
}

func (e *reviewEnv) cards(t *testing.T) []TaskRecord {
	t.Helper()
	all, err := e.st.PRCards(context.Background(), "p-1")
	if err != nil {
		t.Fatal(err)
	}
	var out []TaskRecord
	for _, c := range all {
		if strings.EqualFold(c.DedupKey, "loop/laundry-api#42:pr-reviewer") {
			out = append(out, c)
		}
	}
	return out
}

func (e *reviewEnv) post(t *testing.T, view string) (int, string, string) {
	t.Helper()
	rec := do(t, e.srv, "POST", "/products/p-1/prs/review",
		url.Values{"ref": {"loop/laundry-api#42"}, "view": {view}}, boCookies()...)
	return rec.Code, rec.Body.String(), rec.Header().Get("HX-Trigger")
}

func (e *reviewEnv) page(t *testing.T, path string) string {
	t.Helper()
	return do(t, e.srv, "GET", path, nil, boCookies()...).Body.String()
}

func (e *reviewEnv) row(t *testing.T, change func(*PullRequest)) {
	t.Helper()
	e.st.mu.Lock()
	defer e.st.mu.Unlock()
	for k, r := range e.st.pullRequests {
		if r.ProductID == "p-1" && r.Number == 42 && strings.EqualFold(r.Repo, "loop/laundry-api") {
			change(&r)
			e.st.pullRequests[k] = r
			return
		}
	}
	t.Fatal("the pull request has no row")
}

const (
	reviewForm = `hx-post="products/p-1/prs/review"`
	reviewOff  = `disabled aria-describedby="`
)

// TC-1243: a dropped review offers Review now on its notice and on the Pull requests page, or says why not.
func TestADroppedReviewOffersReviewNow(t *testing.T) {
	const bell, prs = "/ui/bo/notifications", "/ui/bo/prs"
	e, _ := newReviewEnv(t)
	for _, p := range []string{bell, prs} {
		if n := strings.Count(e.page(t, p), reviewForm); n != 1 {
			t.Errorf("%s offers %d Review now form(s), want 1", p, n)
		}
	}
	// A notice GAOS stored before this version is recognised: its sentence is pinned.
	n := Notice{Kind: noticeAIDropped, Ref: "loop/laundry-api#42",
		Text: "Pull request opened loop/laundry-api#42: action for the pr-reviewer agent dropped, AI manager is currently disabled."}
	if !aiDropIsReview(n) {
		t.Error("a stored drop notice of a review is not recognised")
	}
	for _, other := range []Notice{
		{Kind: noticeAIDropped, Ref: n.Ref, Text: aiDropText(aiPRMerged, n.Ref, "unit-test")},
		{Kind: noticeAIDropped, Ref: n.Ref, Text: aiDropText(aiReview, n.Ref, "fixer")},
		{Kind: "review:needs", Ref: n.Ref, Text: n.Text},
	} {
		if aiDropIsReview(other) {
			t.Errorf("a notice that is not a dropped review offers one: %+v", other)
		}
	}

	switchAI(t, e.st, false)
	b := e.page(t, bell)
	if strings.Contains(b, reviewForm) || !strings.Contains(b, reviewOff) || !strings.Contains(b, "AI manager is off. <a href=\"integrations\"") {
		t.Error("with the switch off the button must be disabled, say why and link to Integrations")
	}
	if strings.Contains(e.page(t, prs), reviewForm) {
		t.Error("the Pull requests page offers a start while the switch is off")
	}
	switchAI(t, e.st, true)

	autoFixAdminsFile(t, 0o600, "someone-else@example.test")
	// D-184: an account off the admin list is offered the start like any other.
	if b := e.page(t, bell); !strings.Contains(b, reviewForm) {
		t.Error("an account that is not an admin must be offered the button")
	}
	autoFixAdminsFile(t, 0o600, testEmail)

	// D-184: a read-only account sees the button disabled, with the reason.
	writer := e.srv.auth
	// The same address, now marked read-only in the users file.
	accounts := parseUsers(strings.NewReader(testEmail+":"+testHashLine()+":read-only"), func(f string, args ...any) { t.Errorf(f, args...) })
	e.srv.auth = newAuthority(accounts, testKey, testLabel)
	// The read-only mark is part of the cookie's signature, so this account needs its own cookie.
	if b := do(t, e.srv, "GET", bell, nil, e.srv.auth.cookie(testEmail)).Body.String(); strings.Contains(b, reviewForm) || !strings.Contains(b, reviewReadOnly) {
		t.Error("a read-only account must see a disabled button and the reason")
	}
	// The rest of the test runs as the writing account again.
	e.srv.auth = writer

	e.row(t, func(r *PullRequest) { r.CapSkippedAt = 5 })
	if b := e.page(t, bell); strings.Contains(b, reviewForm) || !strings.Contains(b, "Waiting for room") {
		t.Error("a pull request waiting for card room must say so")
	}
	for _, state := range []string{PRStateMerged, PRStateClosed} {
		e.row(t, func(r *PullRequest) { r.CapSkippedAt, r.State = 0, state })
		if b := e.page(t, bell); strings.Contains(b, "Review now") {
			t.Errorf("a %s pull request still offers a review", state)
		}
	}
	e.row(t, func(r *PullRequest) { r.State = PRStateOpen })
	if _, _, _, err := e.st.PlanPullRequestCards(context.Background(), "p-1", e.event()); err != nil {
		t.Fatal(err)
	}
	if b := e.page(t, bell); strings.Contains(b, "Review now") || !strings.Contains(b, `href="c/`+e.cards(t)[0].ID+`"`) {
		t.Error("a review that has a card must link to it instead")
	}
	if e.calls != 0 {
		t.Errorf("rendering the pages read the forge %d time(s)", e.calls)
	}
}

// TC-1244: every refusal that needs no forge read makes none and plans nothing.
func TestReviewNowRefusesWithoutReadingTheForge(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(t *testing.T, e *reviewEnv)
		code int
		want string
	}{
		"no row": {func(t *testing.T, e *reviewEnv) { e.row(t, func(r *PullRequest) { r.Kind = PRKindQA }) }, 404, "No such pull request."},
		"unlinked": {func(t *testing.T, e *reviewEnv) {
			e.st.mu.Lock()
			e.st.masterPtr("p-1").Repos = nil
			e.st.mu.Unlock()
		}, 422, "no longer follows this repository"},
		"switch off":    {func(t *testing.T, e *reviewEnv) { switchAI(t, e.st, false) }, 409, "AI manager is off. Switch it on in Integrations first."},
		"runner off":    {func(t *testing.T, e *reviewEnv) { t.Setenv("GAOS_RUNNER", "off") }, 409, "The runner is off"},
		"no forge":      {func(t *testing.T, e *reviewEnv) { e.srv.flow.gh = nil }, 422, "is not configured"},
		"being started": {func(t *testing.T, e *reviewEnv) { e.srv.flow.takeReview("loop/laundry-api#42", time.Now()) }, 409, "already starting"},
		"too many": {func(t *testing.T, e *reviewEnv) {
			for i := 0; i < reviewNowPerMinute; i++ {
				e.srv.flow.takeReview("k"+string(rune('a'+i)), time.Now())
			}
		}, 429, "Too many reviews"},
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := newReviewEnv(t)
			c.set(t, e)
			before := len(e.cards(t))
			code, body, _ := e.post(t, "notifications")
			if code != c.code || !strings.Contains(plainText(body), c.want) {
				t.Errorf("answered %d; want %d with %q", code, c.code, c.want)
			}
			if e.calls != 0 || len(e.cards(t)) != before {
				t.Errorf("a refusal read the forge %d time(s) and planned %d card(s)", e.calls, len(e.cards(t))-before)
			}
		})
	}
	e, _ := newReviewEnv(t)
	if rec := do(t, e.srv, "POST", "/products/p-1/prs/review", url.Values{"ref": {"loop/laundry-api#42"}}); rec.Code < 400 || e.calls != 0 {
		t.Errorf("a request with no session answered %d after %d read(s)", rec.Code, e.calls)
	}
	// Two products list the repository: its events go to the first, so the second starts nothing.
	e.st.mu.Lock()
	second := e.st.masterPtr("p-2")
	second.Repos = append(second.Repos, "Loop/Laundry-API")
	e.st.mu.Unlock()
	if _, err := e.st.UpsertPullRequest(context.Background(), PullRequest{ProductID: "p-2", Repo: "loop/laundry-api", Number: 42, Kind: PRKindReview, OpenedAt: 1}); err != nil {
		t.Fatal(err)
	}
	rec := do(t, e.srv, "POST", "/products/p-2/prs/review", url.Values{"ref": {"loop/laundry-api#42"}}, boCookies()...)
	if rec.Code != 409 || !strings.Contains(plainText(rec.Body.String()), "Another product receives") || e.calls != 0 || len(e.cards(t)) != 0 {
		t.Errorf("the second product answered %d after %d read(s)", rec.Code, e.calls)
	}
	if _, err := (readOnly{e.st}).ReadyReviewCard(context.Background(), "p-1", "x", testEmail); !errors.Is(err, ErrRejected) {
		t.Errorf("the replay store must refuse: %v", err)
	}
}

// TC-1245: one click plans one reviewer card and starts one turn, whoever else is first.
func TestReviewNowPlansAndStartsOneReview(t *testing.T) {
	for _, view := range []string{"notifications", "prs"} {
		t.Run(view, func(t *testing.T) {
			e, _ := newReviewEnv(t)
			code, body, trig := e.post(t, view)
			if code != 200 || !strings.Contains(plainText(body), "Review of loop/laundry-api#42 started.") {
				t.Fatalf("answered %d: %s", code, plainText(body))
			}
			if (trig == "prs-changed") != (view == "prs") {
				t.Errorf("HX-Trigger is %q on %s", trig, view)
			}
			cs := e.cards(t)
			if len(cs) != 1 || (cs[0].Status != StatusDispatched && cs[0].Status != StatusRunning) {
				t.Fatalf("cards %+v; want one, started", cs)
			}
			if code, _, _ := e.post(t, view); code != 409 || len(e.cards(t)) != 1 {
				t.Errorf("a second click answered %d with %d card(s); want 409 and one", code, len(e.cards(t)))
			}
			named := false
			for _, ev := range e.st.events {
				named = named || (ev.Payload.Task == cs[0].ID && ev.Payload.Rule == MoveSchedule && ev.Payload.Actor == actorAlias(testEmail))
			}
			if !named {
				t.Error("no event names the admin who started the review")
			}
		})
	}
	t.Run("two clicks at once", func(t *testing.T) {
		e, _ := newReviewEnv(t)
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i := range codes {
			wg.Add(1)
			go func() { defer wg.Done(); codes[i], _, _ = e.post(t, "notifications") }()
		}
		wg.Wait()
		if len(e.cards(t)) != 1 || (codes[0] != 200 && codes[1] != 200) {
			t.Errorf("two clicks answered %v with %d card(s)", codes, len(e.cards(t)))
		}
	})
	t.Run("the scheduler was first", func(t *testing.T) {
		e, _ := newReviewEnv(t)
		if _, _, _, err := e.st.PlanPullRequestCards(context.Background(), "p-1", e.event()); err != nil {
			t.Fatal(err)
		}
		id := e.cards(t)[0].ID
		for _, st := range []string{StatusReady, StatusDispatched} {
			e.st.moveTaskByID(id, st, MoveSchedule)
		}
		got := e.srv.flow.startReview(context.Background(), "p-1", id, "loop/laundry-api#42", testEmail)
		if got.outcome != "started" {
			t.Errorf("a card already dispatched reads %+v", got)
		}
	})
}

// TC-1246: a review that did not start says why, and what the card's state is.
func TestReviewNowSaysWhyNothingStarted(t *testing.T) {
	for name, c := range map[string]struct {
		set   func(t *testing.T, e *reviewEnv, g *reviewForge)
		code  int
		want  string
		cards int
	}{
		"draft":      {func(t *testing.T, e *reviewEnv, g *reviewForge) { g.pr.Draft = true }, 422, "it is a draft", 0},
		"fork":       {func(t *testing.T, e *reviewEnv, g *reviewForge) { g.pr.Head.Repo.FullName = "else/laundry-api" }, 422, "it comes from a fork", 0},
		"stranger":   {func(t *testing.T, e *reviewEnv, g *reviewForge) { g.pr.AuthorAssociation = "NONE" }, 422, "its author is not a member", 0},
		"merged":     {func(t *testing.T, e *reviewEnv, g *reviewForge) { g.pr.Merged, g.pr.State = true, "closed" }, 409, "no longer open", 0},
		"transient":  {func(t *testing.T, e *reviewEnv, g *reviewForge) { g.err = context.DeadlineExceeded }, 424, "try again in a minute", 0},
		"permanent":  {func(t *testing.T, e *reviewEnv, g *reviewForge) { g.err = &ghError{Status: http.StatusNotFound} }, 422, "The forge refused to show", 0},
		"switch off": {func(t *testing.T, e *reviewEnv, g *reviewForge) { g.on = func() { e.st.aiOn.Store(false) } }, 409, "AI manager is off", 0},
		"cap": {func(t *testing.T, e *reviewEnv, g *reviewForge) {
			t.Setenv("GAOS_PR_MAX_OPEN", "1")
			ev := e.event()
			ev.PRNumber = 7
			if _, _, _, err := e.st.PlanPullRequestCards(context.Background(), "p-1", ev); err != nil {
				t.Fatal(err)
			}
		}, 200, "planned when there is room", 0},
		"unassigned": {func(t *testing.T, e *reviewEnv, g *reviewForge) {
			if _, err := e.st.SetAssigned(context.Background(), "p-1", nil, true, testEmail); err != nil {
				t.Fatal(err)
			}
		}, 422, "No reviewer agent is assigned", 0},
		"a live turn": {func(t *testing.T, e *reviewEnv, g *reviewForge) {
			ev := e.event()
			ev.PRNumber = 7
			if _, _, _, err := e.st.PlanPullRequestCards(context.Background(), "p-1", ev); err != nil {
				t.Fatal(err)
			}
			cards, _ := e.st.PRCards(context.Background(), "p-1")
			for _, k := range cards {
				if strings.HasSuffix(k.DedupKey, "#7:pr-reviewer") {
					e.st.moveTaskByID(k.ID, StatusReady, MoveSchedule)
					e.st.moveTaskByID(k.ID, StatusDispatched, MoveSchedule)
				}
			}
		}, 200, "is planned but has not started: p-1 already has a live turn", 1},
		"a secret": {func(t *testing.T, e *reviewEnv, g *reviewForge) { g.add = " ghp_1234567890abcdefghijklmnopqrstuvwxyz" }, 200, "is blocked: ", 1},
	} {
		t.Run(name, func(t *testing.T) {
			e, g := newReviewEnv(t)
			c.set(t, e, g)
			code, body, _ := e.post(t, "notifications")
			if text := plainText(body); code != c.code || !strings.Contains(text, c.want) {
				i := strings.Index(text, "eview of")
				t.Errorf("answered %d; want %d with %q (toast near: %.200s)", code, c.code, c.want, text[max(i, 0):])
			}
			if strings.Contains(body, "ghp_1234") {
				t.Error("the answer carries the secret")
			}
			if n := len(e.cards(t)); n != c.cards {
				t.Errorf("%d reviewer card(s), want %d", n, c.cards)
			}
		})
	}
}

// plan gives the pull request a reviewer card for the job, in the given state.
func (e *reviewEnv) plan(t *testing.T, job, status, reason string, labels ...string) string {
	t.Helper()
	if len(e.cards(t)) == 0 {
		if _, _, _, err := e.st.PlanPullRequestCards(context.Background(), "p-1", e.event()); err != nil {
			t.Fatal(err)
		}
	}
	id := e.cards(t)[0].ID
	e.st.mu.Lock()
	defer e.st.mu.Unlock()
	if job != prJobReviewer {
		c := e.st.taskByIDLocked(id).Clone()
		id += "-" + job
		c.ID, c.DedupKey = id, "loop/laundry-api#42:"+job
		e.st.tasks = append(e.st.tasks, c)
	}
	c := e.st.taskByIDLocked(id)
	c.Status, c.BlockReason = status, reason
	if len(labels) > 0 {
		c.Labels = labels
	}
	return id
}

func (e *reviewEnv) card(id string) TaskRecord {
	e.st.mu.Lock()
	defer e.st.mu.Unlock()
	return e.st.taskByIDLocked(id).Clone()
}

const openReviewRow = "/ui/bo/prs?open=" + "pr%3Ap-1%2Floop%2Flaundry-api%2342"

// TC-1286: Review now follows the state of the review, and the route agrees with the page.
func TestReviewNowIsOfferedByCardState(t *testing.T) {
	r2 := prJobReviewer + "-r2"
	for name, c := range map[string]struct {
		set    func(e *reviewEnv)
		offer  bool
		refuse string // the route's words when it is not offered
	}{
		"no card":             {func(e *reviewEnv) {}, true, ""},
		"planned":             {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusPending, "") }, true, ""},
		"ready":               {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusReady, "") }, true, ""},
		"failed":              {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusFailed, "review-unreadable") }, true, ""},
		"blocked":             {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusBlocked, BlockEgress) }, true, ""},
		"dispatched":          {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusDispatched, "") }, false, "its card is DISPATCHED"},
		"running":             {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusRunning, "") }, false, "its card is RUNNING"},
		"question":            {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusAwaitingInput, "") }, false, "its card is AWAITING_INPUT"},
		"in review":           {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusReview, "") }, false, "its card is REVIEW"},
		"deferred":            {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusDeferred, "") }, false, "its card is DEFERRED"},
		"done":                {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusDone, "review-stale (head moved)") }, false, "its card is DONE"},
		"canceled":            {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusCanceled, "") }, true, ""}, // D-174
		"canceled while held": {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusCanceled, RuleSecretHeld) }, false, "A person reviews"},
		"posted, then canceled": {func(e *reviewEnv) {
			e.plan(t, prJobReviewer, StatusDone, "review posted")
			e.plan(t, r2, StatusCanceled, "")
		}, false, "already reviewed"},
		"posted": {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusDone, "review posted") }, false, "already reviewed"},
		"manual": {func(e *reviewEnv) { e.plan(t, prJobReviewer, StatusReady, "", LabelPRReviewManual) }, false, "A person reviews"},
		"an older one unfinished": {func(e *reviewEnv) {
			e.plan(t, prJobReviewer, StatusRunning, "")
			e.plan(t, r2, StatusFailed, "")
		}, false, "Another review of this pull request is not finished."},
		"the newest failed": {func(e *reviewEnv) {
			e.plan(t, prJobReviewer, StatusFailed, "")
			e.plan(t, r2, StatusFailed, "")
		}, true, ""},
		"posted, then failed": {func(e *reviewEnv) {
			e.plan(t, prJobReviewer, StatusDone, "review posted")
			e.plan(t, r2, StatusFailed, "")
		}, true, ""}, // D-158: a later round that failed starts again
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := newReviewEnv(t)
			c.set(e)
			b := e.page(t, openReviewRow)
			// The list and the open drawer each offer it.
			if n := strings.Count(b, reviewForm); (n == 2) != c.offer || (n != 0 && n != 2) {
				t.Errorf("the page has %d form(s), offered must be %v", n, c.offer)
			}
			if c.offer {
				switchAI(t, e.st, false)
				if b := e.page(t, openReviewRow); strings.Contains(b, reviewForm) || !strings.Contains(b, reviewAIOff) {
					t.Error("with the switch off the button must be disabled and say why")
				}
				switchAI(t, e.st, true)
				autoFixAdminsFile(t, 0o600, "someone-else@example.test")
				// D-184: the list and the drawer offer it off the admin list too.
				if b := e.page(t, openReviewRow); strings.Count(b, reviewForm) != 2 {
					t.Error("an account that is not an admin must be offered the button")
				}
				return
			}
			cards, _ := e.st.PRCards(context.Background(), "p-1")
			code, body, _ := e.post(t, "prs")
			after, _ := e.st.PRCards(context.Background(), "p-1")
			if code != 409 || !strings.Contains(plainText(body), c.refuse) || e.calls != 0 || len(after) != len(cards) {
				t.Errorf("the route answered %d after %d read(s): want 409 with %q", code, e.calls, c.refuse)
			}
		})
	}
}

// TC-1287: a review that did not post starts again on its own card, with the diff of today.
func TestReviewNowRestartsTheSameCard(t *testing.T) {
	for name, c := range map[string]struct{ job, status, reason, rule string }{
		"failed":     {prJobReviewer, StatusFailed, "review-unreadable", MoveRetry},
		"head moved": {prJobReviewer, StatusFailed, reasonReviewStale, MoveRetry},
		"blocked":    {prJobReviewer, StatusBlocked, BlockEgress, MoveUnblock},
		"re-review":  {prJobReviewer + "-r2", StatusFailed, "github-token", MoveRetry},
		"not landed": {prJobReviewer, StatusFailed, "github-transport", MoveRetry},
		"canceled":   {prJobReviewer, StatusCanceled, "", MoveReviewAgain}, // D-174
	} {
		t.Run(name, func(t *testing.T) {
			e, g := newReviewEnv(t)
			if c.job != prJobReviewer {
				e.plan(t, prJobReviewer, StatusFailed, "")
			}
			id := e.plan(t, c.job, c.status, c.reason)
			before, _ := e.st.PRCards(context.Background(), "p-1")
			key := e.card(id).DedupKey
			e.srv.flow.ctx.put(key, prContext{Diff: "the old diff", HeadSHA: "old"})
			e.srv.flow.landed = func(context.Context, string, string, int, string) (bool, error) { return false, nil }
			g.pr.Head.SHA, g.add = rvHead2, "today"
			codes := make([]int, 2)
			var wg sync.WaitGroup
			for i := range codes {
				wg.Add(1)
				go func() { defer wg.Done(); codes[i], _, _ = e.post(t, "prs") }()
			}
			wg.Wait()
			if min(codes[0], codes[1]) != 200 || max(codes[0], codes[1]) != 409 {
				t.Errorf("two clicks answered %v; want one 200 and one 409", codes)
			}
			got := e.card(id)
			after, _ := e.st.PRCards(context.Background(), "p-1")
			if (got.Status != StatusDispatched && got.Status != StatusRunning) || got.BlockReason != "" || len(after) != len(before) {
				t.Errorf("the card is %s %q with %d card(s); want it started, no reason, %d", got.Status, got.BlockReason, len(after), len(before))
			}
			if pc, _ := e.srv.flow.ctx.get(key); pc.HeadSHA != rvHead2 || !strings.Contains(pc.Diff, "today") {
				t.Errorf("the reviewer would read the diff of %s", pc.HeadSHA)
			}
			n := 0
			e.st.mu.Lock()
			for _, ev := range e.st.events {
				if ev.Payload.Task == id && ev.Payload.Rule == c.rule && ev.Payload.Actor == actorAlias(testEmail) {
					n++
				}
			}
			e.st.mu.Unlock()
			if n != 1 {
				t.Errorf("%d event(s) name the admin and the rule %s, want 1", n, c.rule)
			}
		})
	}
	t.Run("a waiting card keeps its diff", func(t *testing.T) {
		e, g := newReviewEnv(t)
		id := e.plan(t, prJobReviewer, StatusReady, "")
		e.srv.flow.ctx.put(e.card(id).DedupKey, prContext{Diff: "+x", HeadSHA: rvHead})
		g.pr.Head.SHA = rvHead2
		if code, _, _ := e.post(t, "prs"); code != 200 {
			t.Fatalf("answered %d", code)
		}
		if pc, _ := e.srv.flow.ctx.get(e.card(id).DedupKey); pc.HeadSHA != rvHead {
			t.Error("the diff changed under a card the scheduler may be starting")
		}
	})
}

// TC-1288: a click that cannot start the review changes nothing, spends nothing and says so.
func TestReviewNowLeavesACardItCannotStart(t *testing.T) {
	for name, c := range map[string]struct {
		reason string
		set    func(e *reviewEnv, g *reviewForge, id string)
		code   int
		want   string
		status string
		chip   string
	}{
		"a person took it during the click": {"review-unreadable", func(e *reviewEnv, g *reviewForge, id string) {
			g.on = func() { _, _ = e.st.SetTaskLabel(context.Background(), "p-1", id, LabelPRReviewManual, testEmail) }
		}, 200, "did not start: A person reviews this pull request.", StatusFailed, "a person reviews"},
		"it finished during the click": {"review-unreadable", func(e *reviewEnv, g *reviewForge, id string) {
			g.on = func() { e.plan(t, prJobReviewer, StatusDone, "review posted") }
		}, 200, "did not start: The agent already reviewed", StatusDone, "reviewed"},
		"the review had landed": {"github-transport", func(e *reviewEnv, g *reviewForge, id string) {
			e.srv.flow.landed = func(_ context.Context, o, r string, n int, card string) (bool, error) {
				return o+"/"+r == "loop/laundry-api" && n == 42 && card == id, nil
			}
		}, 200, "was already posted", StatusFailed, "reviewed"},
		"the reviews cannot be read": {"github-error", func(e *reviewEnv, g *reviewForge, id string) {
			e.srv.flow.landed = func(context.Context, string, string, int, string) (bool, error) { return false, errNoReviewList }
		}, 424, "try again in a minute", StatusFailed, "review failed"},
		"nothing can read them": {"github-error", func(e *reviewEnv, g *reviewForge, id string) {}, 424, "try again in a minute", StatusFailed, "review failed"},
		"the diff cannot be read": {"review-unreadable", func(e *reviewEnv, g *reviewForge, id string) { e.srv.flow.gh = noDiff{g} },
			424, "try again in a minute", StatusFailed, "review failed"},
	} {
		t.Run(name, func(t *testing.T) {
			e, g := newReviewEnv(t)
			id := e.plan(t, prJobReviewer, StatusFailed, c.reason)
			c.set(e, g, id)
			code, body, _ := e.post(t, "prs")
			if code != c.code || !strings.Contains(plainText(body), c.want) || strings.Contains(plainText(body), "#42 started.") {
				t.Errorf("answered %d %.300q; want %d with %q", code, plainText(body), c.code, c.want)
			}
			if got := e.card(id); got.Status != c.status {
				t.Errorf("the card is %s, want %s", got.Status, c.status)
			}
			cards, _ := e.st.PRCards(context.Background(), "p-1")
			if text, _ := outcomesOf(cards)["loop/laundry-api#42"].chip(); text != c.chip {
				t.Errorf("the page says %q, want %q", text, c.chip)
			}
		})
	}
	// DONE stays final, and only the newest card starts.
	e, _ := newReviewEnv(t)
	first := e.plan(t, prJobReviewer, StatusFailed, "")
	e.plan(t, prJobReviewer+"-r2", StatusFailed, "")
	if _, err := e.st.ReadyReviewCard(context.Background(), "p-1", first, testEmail); !errors.Is(err, ErrRejected) || e.card(first).Status != StatusFailed {
		t.Errorf("an older card was made ready: %v", err)
	}
	e2, _ := newReviewEnv(t)
	done := e2.plan(t, prJobReviewer, StatusDone, reasonReviewStale)
	if _, err := e2.st.ReadyReviewCard(context.Background(), "p-1", done, testEmail); !errors.Is(err, ErrRejected) || e2.card(done).Status != StatusDone {
		t.Errorf("a finished card was made ready: %v", err)
	}
}

// noDiff answers the pull request and not its files.
type noDiff struct{ *reviewForge }

func (noDiff) pullFiles(context.Context, string, string, int) ([]ghFile, error) {
	return nil, context.DeadlineExceeded
}

// TC-1300
func TestParsePRLink(t *testing.T) {
	withGitLabHost(t, "gitlab.example.test")
	for raw, want := range map[string]string{
		"loop/laundry-api#7":                                         "loop/laundry-api#7",
		"  https://github.com/loop/laundry-api/pull/7  ":             "loop/laundry-api#7",
		"https://github.com/loop/laundry-api/pull/7/":                "loop/laundry-api#7",
		"https://github.com/loop/laundry-api/pull/7/files?w=1#diff":  "loop/laundry-api#7",
		"https://github.com/loop/laundry-api/pull/7/changes/abc123":  "loop/laundry-api#7",
		"https://github.com/loop/laundry-api/pull/7#issuecomment-1":  "loop/laundry-api#7",
		"https://gitlab.example.test/t/sub/api/-/merge_requests/3":   "gitlab.example.test/t/sub/api#3",
		"https://gitlab.example.test/t/api/-/merge_requests/3/diffs": "gitlab.example.test/t/api#3",
		"": "", "loop/laundry-api": "", "loop/laundry-api#0": "", "#7": "",
		"http://github.com/loop/laundry-api/pull/7":           "",
		"https://github.com.evil.test/loop/a/pull/7":          "",
		"https://user@github.com/loop/laundry-api/pull/7":     "",
		"https://github.com:8443/loop/laundry-api/pull/7":     "",
		"https://github.com/loop/laundry-api/issues/7":        "",
		"https://github.com/loop/laundry-api/pull/7/settings": "",
		"https://169.254.169.254/loop/laundry-api/pull/7":     "",
		"loop/laundry-api#7" + strings.Repeat(" ", 1) + "x":   "",
		"https://github.com/loop/" + strings.Repeat("a", 300): "",
	} {
		owner, repo, n, ok := parsePRLink(raw)
		got := ""
		if ok {
			got = aiPRRef(owner+"/"+repo, n)
		}
		if got != want {
			t.Errorf("%.80q reads %q, want %q", raw, got, want)
		}
	}
}

// TC-1301
func TestReviewByReference(t *testing.T) {
	ctx := context.Background()
	post := func(t *testing.T, e *reviewEnv, ref string) (int, string, string) {
		rec := do(t, e.srv, "POST", "/prs/review", url.Values{"ref": {ref}}, boCookies()...)
		return rec.Code, plainText(rec.Body.String()), rec.Header().Get("HX-Trigger")
	}
	forget := func(e *reviewEnv) { // GAOS never heard of the pull request
		e.st.mu.Lock()
		e.st.pullRequests = map[string]PullRequest{}
		e.st.mu.Unlock()
	}

	e, _ := newReviewEnv(t)
	forget(e)
	code, body, trigger := post(t, e, "https://github.com/LOOP/Laundry-API/pull/42/files")
	cards := e.cards(t)
	if code != 200 || trigger != "prs-changed" || !strings.Contains(body, "started") || len(cards) != 1 || cards[0].DedupKey != "loop/laundry-api#42:pr-reviewer" {
		t.Fatalf("answered %d %q trigger %q with cards %+v", code, body, trigger, cards)
	}
	e.row(t, func(r *PullRequest) {
		if r.Repo != "loop/laundry-api" {
			t.Errorf("the row is of %q, want the forge's own spelling", r.Repo)
		}
	})
	// The delivery that comes later finds the same card.
	e.srv.flow.handle(ctx, e.event())
	if n := len(e.cards(t)); n != 1 {
		t.Errorf("a later delivery left %d reviewer cards, want 1", n)
	}
	if code, body, _ := post(t, e, "loop/laundry-api#42"); code != 409 || !strings.Contains(body, "This review cannot be started now") {
		t.Errorf("a second reference answered %d %q", code, body)
	}

	for name, c := range map[string]struct {
		ref  string
		set  func(e *reviewEnv, g *reviewForge)
		code int
		want string
		read bool // the forge is read before the refusal
	}{
		"not a link":     {"laundry", nil, 400, "Paste a pull request link", false},
		"unknown repo":   {"acme/unknown#1", nil, 404, "No product in GAOS follows this repository.", false},
		"switch off":     {"loop/laundry-api#42", func(e *reviewEnv, _ *reviewForge) { switchAI(t, e.st, false) }, 409, "AI manager is off.", false},
		"renamed":        {"loop/laundry-api#42", func(_ *reviewEnv, g *reviewForge) { g.pr.Base.Repo.FullName = "loop/new-name" }, 409, "This repository is now called loop/new-name", true},
		"a draft":        {"loop/laundry-api#42", func(_ *reviewEnv, g *reviewForge) { g.pr.Draft = true }, 422, "it is a draft", true},
		"a fork":         {"loop/laundry-api#42", func(_ *reviewEnv, g *reviewForge) { g.pr.Head.Repo.FullName = "x/laundry-api" }, 422, "it comes from a fork", true},
		"already merged": {"loop/laundry-api#42", func(_ *reviewEnv, g *reviewForge) { g.pr.Merged = true }, 409, "no longer open", true},
	} {
		e, g := newReviewEnv(t)
		forget(e)
		if c.set != nil {
			c.set(e, g)
		}
		code, body, _ := post(t, e, c.ref)
		if code != c.code || !strings.Contains(body, c.want) || len(e.cards(t)) != 0 || (e.calls > 0) != c.read {
			t.Errorf("%s: answered %d %q, %d card(s), %d forge read(s); want %d with %q", name, code, body, len(e.cards(t)), e.calls, c.code, c.want)
		}
	}

	// The form: enabled, disabled with its reason, absent.
	const form = `hx-post="prs/review"`
	e, _ = newReviewEnv(t)
	if p := e.page(t, "/ui/bo/prs"); strings.Count(p, form) != 1 || !strings.Contains(p, "Paste its link, or owner/repo#number") {
		t.Error("an admin must see the form once, with its hint")
	}
	switchAI(t, e.st, false)
	if p := e.page(t, "/ui/bo/prs"); !strings.Contains(p, `aria-describedby="prsLookupHint" disabled>`) || !strings.Contains(p, reviewAIOff) {
		t.Error("with the switch off the form must be disabled and say why")
	}
	autoFixAdminsFile(t, 0o600, "someone-else@example.test")
	// D-184: the form by reference is offered off the admin list too.
	if !strings.Contains(e.page(t, "/ui/bo/prs"), form) {
		t.Error("an account that is not an auto-fix admin must see the form")
	}
	if rec := do(t, e.srv, "POST", "/prs/review", url.Values{"ref": {"loop/laundry-api#42"}}); rec.Code != 401 {
		t.Errorf("signed out: %d, want 401", rec.Code)
	}
}
