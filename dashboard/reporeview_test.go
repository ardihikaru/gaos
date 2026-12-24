package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
)

// AI review on or off, per linked repository (D-165, docs/designs/repo-review-switch.md).

func reviewOffRepo(t *testing.T, st Store, entry string) {
	t.Helper()
	if _, err := st.SetRepoReview(context.Background(), "p-1", entry, false, testEmail); err != nil {
		t.Fatal(err)
	}
}

// TC-1468
func TestTheReviewSwitchChangesOneRepository(t *testing.T) {
	st := NewMemStore(1)
	ctx := context.Background()
	if _, err := st.SetRepoKind(ctx, "p-1", "loop/laundry-api", "be", testEmail); err != nil {
		t.Fatal(err)
	}
	res, err := st.SetRepoReview(ctx, "p-1", "Loop/Laundry-API", false, testEmail)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.NewEvents) != 1 || res.NewEvents[0].Type != RecordUpdated || !strings.Contains(res.NewEvents[0].Text, "AI review of loop/laundry-api off by ") {
		t.Errorf("the event reads %+v", res.NewEvents)
	}
	m := masterOf(t, st, "p-1")
	if !reviewOffFor(m, "Loop", "laundry-api") || reviewOffFor(m, "loop", "laundry-web") || m.RepoKinds["loop/laundry-api"] != "be" {
		t.Errorf("off is %v and the kinds %v; want one repository off and the kind kept", m.ReviewOff, m.RepoKinds)
	}
	if res, err := st.SetRepoReview(ctx, "p-1", "loop/laundry-api", false, testEmail); err != nil || len(res.NewEvents) != 0 {
		t.Errorf("the same value again answered %v with %d event(s); want none", err, len(res.NewEvents))
	}
	var rr repoRefusal
	if _, err := st.SetRepoReview(ctx, "p-1", "acme/elsewhere", false, testEmail); !errors.As(err, &rr) || rr.Status != 404 {
		t.Errorf("a repository that is not linked answered %v; want a 404 refusal", err)
	}
	if _, err := st.SetRepoReview(ctx, "p-9", "loop/laundry-api", false, testEmail); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown product answered %v", err)
	}
	if _, err := st.SetRepoReview(ctx, "p-1", "loop/laundry-api", true, testEmail); err != nil || len(masterOf(t, st, "p-1").ReviewOff) != 0 {
		t.Errorf("switching on answered %v and left %v", err, masterOf(t, st, "p-1").ReviewOff)
	}
	// Unlinking forgets the setting, and so does a load of an entry that is no longer linked.
	reviewOffRepo(t, st, "loop/laundry-api")
	if _, err := st.SetRepoLinked(ctx, "p-1", "loop/laundry-api", false, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	if m := masterOf(t, st, "p-1"); len(m.ReviewOff) != 0 {
		t.Errorf("after an unlink the setting stays: %v", m.ReviewOff)
	}
	if got := reviewOffSet([]string{"acme/api", "acme/gone"}, []string{"Acme/API"}); len(got) != 1 || !got["acme/api"] {
		t.Errorf("a load kept %v; want only the linked repository", got)
	}
}

// TC-1469
func TestTheReviewSwitchSurvivesARestart(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := t.Context()
	const tenant = "conf-repo-review-restart"
	st := newArcadeTestStore(t, arc, tenant)
	reviewOffRepo(t, st, "loop/laundry-api")
	reopen := func() Master {
		next, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
		if err != nil {
			t.Fatal(err)
		}
		return masterOf(t, next, "p-1")
	}
	if m := reopen(); !reviewOffFor(m, "loop", "laundry-api") || len(m.ReviewOff) != 1 {
		t.Errorf("after a restart off is %v; want loop/laundry-api", m.ReviewOff)
	}
	if _, err := st.SetRepoReview(ctx, "p-1", "loop/laundry-api", true, testEmail); err != nil {
		t.Fatal(err)
	}
	if m := reopen(); len(m.ReviewOff) != 0 {
		t.Errorf("the last repository switched on came back off after a restart: %v", m.ReviewOff)
	}
}

func jobsOf(t *testing.T, st Store) string {
	t.Helper()
	cards, err := st.PRCards(context.Background(), "p-1")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cards {
		if _, _, _, ok := prKeyParts(c.DedupKey); ok && c.Status != StatusCanceled {
			out = append(out, c.DedupKey)
		}
	}
	return strings.Join(out, " ")
}

// TC-1470
func TestAnOpenedPullRequestGetsNoReviewWhenTheRepositoryIsOff(t *testing.T) {
	e, g := newReviewEnv(t)
	t.Setenv("GAOS_PR_TEMPLATE_PRODUCTS", "p-1")
	reviewOffRepo(t, e.st, "loop/laundry-api")
	ev := e.event()
	ev.PRNumber = 43
	e.srv.flow.handle(t.Context(), ev)
	jobs := jobsOf(t, e.st)
	if strings.Contains(jobs, "#43:"+prJobReviewer) || !strings.Contains(jobs, "#43:"+prJobE2EBuild) {
		t.Errorf("the cards are %q; want the QA card and no reviewer card", jobs)
	}
	rows, _ := e.st.PullRequests(t.Context(), "p-1")
	if _, ok := reviewRow(rows, "loop", "laundry-api", 43); !ok {
		t.Error("the pull request lost its row")
	}
	if e.calls != 1 {
		t.Errorf("the forge was read %d time(s); want the pull request only, no changed files", e.calls)
	}
	// Another repository of the product keeps its review.
	ev.Repo = "laundry-web"
	e.srv.flow.handle(t.Context(), ev)
	if jobs := jobsOf(t, e.st); !strings.Contains(jobs, "laundry-web#43:"+prJobReviewer) {
		t.Errorf("the other repository got no review: %q", jobs)
	}
	// With no card at all the pull request's own record is kept.
	if _, err := e.st.SetAssigned(t.Context(), "p-1", []string{"a-10"}, true, testEmail); err != nil {
		t.Fatal(err)
	}
	g.pr.Body = "Sumber task:\nKode (jika dari task manager): AB-12\n"
	ev.Repo, ev.PRNumber = "laundry-api", 44
	e.srv.flow.handle(t.Context(), ev)
	rows, _ = e.st.PullRequests(t.Context(), "p-1")
	if r, _ := reviewRow(rows, "loop", "laundry-api", 44); r.TaskCode != "AB-12" || strings.Contains(jobsOf(t, e.st), "#44:") {
		t.Errorf("the row's task code is %q and the cards are %q; want AB-12 and no card of #44", r.TaskCode, jobsOf(t, e.st))
	}
}

// TC-1471
func TestNoReviewAtMergeWhenTheRepositoryIsOff(t *testing.T) {
	for _, off := range []bool{false, true} {
		st := NewMemStore(1)
		if off {
			reviewOffRepo(t, st, "loop/laundry-api")
		}
		ev := PREvent{Kind: "github", Type: prTypeMerged, Org: "loop", Repo: "laundry-api", PRNumber: 77, QA: QANo}
		if _, _, _, err := st.PlanPullRequestCards(t.Context(), "p-1", ev); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(jobsOf(t, st), prJobReviewerMerged); got == off {
			t.Errorf("AI review off is %t and a review at merge was planned: %t", off, got)
		}
	}
}

// TC-1472
func TestAWaitingPullRequestWithNothingToPlanStopsWaiting(t *testing.T) {
	st := NewMemStore(1)
	// Only a reviewer is assigned, so without the review no card is left.
	if _, err := st.SetAssigned(t.Context(), "p-1", []string{"a-10"}, true, testEmail); err != nil {
		t.Fatal(err)
	}
	ev := PREvent{Kind: "github", Type: prTypeOpened, Org: "loop", Repo: "laundry-api", PRNumber: 80}
	next := PREvent{Kind: "github", Type: prTypeOpened, Org: "loop", Repo: "laundry-web", PRNumber: 81}
	t.Setenv("GAOS_PR_MAX_OPEN", "1")
	first := PREvent{Kind: "github", Type: prTypeOpened, Org: "loop", Repo: "laundry-web", PRNumber: 79}
	for _, one := range []PREvent{first, ev, next} {
		if _, _, _, err := st.PlanPullRequestCards(t.Context(), "p-1", one); err != nil {
			t.Fatal(err)
		}
	}
	waiting := func() string {
		rows, _ := st.PullRequests(t.Context(), "p-1")
		var out []string
		for _, r := range capWaiting(rows) {
			out = append(out, r.Repo)
		}
		return strings.Join(out, " ")
	}
	if got := waiting(); got != "loop/laundry-api loop/laundry-web" {
		t.Fatalf("the fixture waits with %q", got)
	}
	reviewOffRepo(t, st, "loop/laundry-api")
	t.Setenv("GAOS_PR_MAX_OPEN", "5")
	_, _, res, err := st.PlanPullRequestCards(t.Context(), "p-1", ev)
	if err != nil || !strings.Contains(res.Skipped, skippedRepoReview) {
		t.Fatalf("its turn answered %v, skipped %q", err, res.Skipped)
	}
	if got := waiting(); got != "loop/laundry-web" {
		t.Errorf("%q still waits; the first one has nothing to plan and holds up the rest", got)
	}
	if _, _, _, err := st.PlanPullRequestCards(t.Context(), "p-1", next); err != nil || waiting() != "" {
		t.Errorf("the next one answered %v and %q still waits", err, waiting())
	}
}

// TC-1473
func TestReviewNowReviewsARepositoryThatIsOff(t *testing.T) {
	e, _ := newReviewEnv(t)
	reviewOffRepo(t, e.st, "loop/laundry-api")
	t.Setenv("GAOS_PR_MAX_OPEN", "1")
	other := PREvent{Kind: "github", Type: prTypeOpened, Org: "loop", Repo: "laundry-web", PRNumber: 90}
	if _, _, _, err := e.st.PlanPullRequestCards(t.Context(), "p-1", other); err != nil {
		t.Fatal(err)
	}
	code, body, _ := e.post(t, "prs")
	if code != 409 || !strings.Contains(body, reviewCapFull) || len(e.cards(t)) != 0 {
		t.Errorf("with the cap full it answered %d and planned %d card(s): %s", code, len(e.cards(t)), body)
	}
	rows, _ := e.st.PullRequests(t.Context(), "p-1")
	if r, _ := reviewRow(rows, "loop", "laundry-api", 42); r.CapSkippedAt != 0 {
		t.Error("the refused request waits for room; its turn would drop the review in silence")
	}
	t.Setenv("GAOS_PR_MAX_OPEN", "9")
	if code, body, _ := e.post(t, "prs"); code != 200 || !strings.Contains(body, "started") || len(e.cards(t)) != 1 {
		t.Errorf("Review now answered %d with %d card(s): %s", code, len(e.cards(t)), body)
	}
}

// TC-1474
func TestTheReviewSwitchOnThePages(t *testing.T) {
	e, _ := newReviewEnv(t)
	if _, err := e.st.SetRepoLinked(t.Context(), "p-1", "Acme/API", true, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	post := func(v url.Values) (int, string) {
		v.Set("action", "review")
		v.Set("entry", "acme/api")
		rec := do(t, e.srv, "POST", "/products/p-1/repos", v, boCookies()...)
		return rec.Code, rec.Body.String()
	}
	off := func() bool { return reviewOffFor(masterOf(t, e.st, "p-1"), "acme", "api") }
	admins := os.Getenv("GAOS_AUTOFIX_ADMINS")
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	if code, _ := post(url.Values{"review": {"off"}}); code != 403 || off() {
		t.Errorf("a viewer got %d, off is %t", code, off())
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", admins)
	for _, v := range []url.Values{{}, {"review": {"OFF"}}} {
		if code, _ := post(v); code != 422 || off() {
			t.Errorf("%v answered %d, off is %t; want 422 and no change", v, code, off())
		}
	}
	if code, body := post(url.Values{"review": {"off"}}); code != 200 || !off() || !strings.Contains(body, "AI review is off. New pull requests get no AI review") {
		t.Errorf("switching off answered %d, off is %t", code, off())
	}
	sel := regexp.MustCompile(`(?s)<select id="review-acme-api".*?</select>`).FindString(e.page(t, "/products/p-1?tab=brd"))
	if !strings.Contains(sel, `<option value="off" selected>`) {
		t.Errorf("the select reads %q", sel)
	}
	reviewOffRepo(t, e.st, "loop/laundry-api") // the repository of pull request 42
	if !strings.Contains(e.page(t, "/ui/bo/prs?product=p-1"), "AI review off") {
		t.Error("the Pull requests page does not say that the AI review is off")
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	viewer := e.page(t, "/products/p-1?tab=brd")
	if strings.Contains(viewer, `name="review"`) || strings.Count(viewer, "AI review: off") != 1 {
		t.Error("a viewer must see one chip and no select")
	}
}
