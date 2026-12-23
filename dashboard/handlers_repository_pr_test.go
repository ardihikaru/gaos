package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func (e *prEnv) server(t *testing.T) *server {
	t.Helper()
	rend, err := NewRenderer(false, ".")
	if err != nil {
		t.Fatal(err)
	}
	return &server{store: e.store, rend: rend, arc: &Arcade{DB: "gaos"}, auth: newTestAuthority(), repositoryPRs: e.repositoryPRs}
}

// TC-1370.
func TestWhoMayOpenAPullRequest(t *testing.T) {
	autoFixAdminsFile(t, 0o600, testEmail)
	e := newPREnv(t)
	srv := e.server(t)
	get := "/ui/repository-result/" + e.desk + "/" + prCard
	post := "/products/" + e.desk + "/board/cards/" + prCard + "/pull-request"
	seen := url.Values{"seen": {e.seen(t)}}
	page := func() string {
		t.Helper()
		w := do(t, srv, "GET", get, nil, boCookies()...)
		if w.Code != http.StatusOK {
			t.Fatalf("GET gave %d: %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	has := func(name, body string, want ...string) {
		t.Helper()
		for _, x := range want {
			if no, found := strings.CutPrefix(x, "!"); found == strings.Contains(body, strings.TrimPrefix(x, "!")) {
				t.Errorf("%s: %q present=%v in\n%s", name, no, found, body)
			}
		}
	}
	refused := func(name string, code int, cookies ...*http.Cookie) {
		t.Helper()
		if w := do(t, srv, "POST", post, seen, cookies...); w.Code != code {
			t.Errorf("%s gave %d, want %d", name, w.Code, code)
		}
		e.wg.Wait()
		if w := e.gh.writes(); w != "" {
			t.Fatalf("%s: GitHub got %q", name, w)
		}
	}

	if w := do(t, srv, "GET", get, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("a signed-out read gave %d", w.Code)
	}
	refused("signed out", http.StatusUnauthorized)
	has("ready", page(), "age_test.go", ">new<", prRef, "Reviewer: octo-reviewer", "nobody has read them", "Open pull request", seen.Get("seen"), "must be closed by hand", "!every 2s")

	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	refused("not an admin", http.StatusForbidden, boCookies()...)
	has("not an admin", page(), "Your account cannot open pull requests.", "!<button type=\"button\" class=\"btn btn-primary\"")
	autoFixAdminsFile(t, 0o600, testEmail)

	if w := do(t, srv, "POST", strings.Replace(post, e.desk, "p-none", 1), seen, boCookies()...); w.Code != http.StatusNotFound {
		t.Errorf("another product's card gave %d", w.Code)
	}
	for _, r := range []string{"", "octo-writer", "OCTO-Writer"} {
		e.reviewer = r
		refused("reviewer "+r, http.StatusConflict, boCookies()...)
	}
	e.reviewer = ""
	has("not set up", page(), "GAOS_REPOSITORY_PR_REVIEWER is empty", "!btn-primary")
	e.reviewer = "octo-reviewer"
	for in, want := range map[string]string{"@octo-reviewer": "octo-reviewer", "two words": "", "-x": "", "": ""} {
		t.Setenv("GAOS_REPOSITORY_PR_REVIEWER", in)
		if got, _ := repositoryReviewerFromEnv(); got != want {
			t.Errorf("the reviewer %q reads as %q", in, got)
		}
	}
	cross := httptest.NewRequest("POST", post, strings.NewReader(seen.Encode()))
	cross.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	cross.AddCookie(boCookies()[0])
	cw := httptest.NewRecorder()
	srv.routes().ServeHTTP(cw, cross)
	e.wg.Wait()
	if cw.Code != http.StatusForbidden || e.gh.writes() != "" {
		t.Errorf("a cross-site click gave %d and writes %q", cw.Code, e.gh.writes())
	}
	live := func(at int) { e.s.mu.Lock(); e.s.replayAtSeq = at; e.s.mu.Unlock() }
	live(1)
	refused("a replay", http.StatusConflict, boCookies()...)
	live(liveMode)
	status := func(s string) { e.edit(func(task *TaskRecord, _ *repositoryTaskEntry) { task.Status = s }) }
	status(StatusReady)
	refused("not in Review", http.StatusConflict, boCookies()...)
	has("not in Review", page(), "is-empty", "!<h4")
	sheet := func() string {
		return do(t, srv, "GET", "/ui/timing/"+e.desk+"/"+prCard, nil, boCookies()...).Body.String()
	}
	id := `id="tmResult-` + liveKey(e.desk, prCard) + `"`
	has("the sheet before Review", sheet(), id, "is-empty")
	status(StatusReview)
	has("the sheet in Review", sheet(), id, "Reading the changed files", `hx-trigger="load"`)
	e.s.mu.Lock()
	other := ""
	for _, task := range e.s.tasks {
		if task.DeskID == e.desk && task.ID != prCard {
			other = task.ID
		}
	}
	e.s.mu.Unlock()
	if w := do(t, srv, "GET", "/ui/timing/"+e.desk+"/"+other, nil, boCookies()...); strings.Contains(w.Body.String(), "tmResult-") {
		t.Error("an ordinary card has the section")
	}

	// The rows of §2 that a record decides.
	put := func(pr *repositoryPR) { e.edit(func(_ *TaskRecord, b *repositoryTaskEntry) { b.PR = pr }) }
	now, old := time.Now().Unix(), time.Now().Unix()-repoPRStale
	base := repositoryPR{State: repoPRWorking, Step: stepBranch, Claim: "c", At: now, Attempt: 1, Round: 1, Digest: "dd", Branch: prRef,
		Files: []repositoryPRFile{{Kind: changeNew, Path: "of-the-commit.go"}}, Commit: fakeHead, Author: "octo-writer", Reviewer: "octo-reviewer"}
	row := func(name string, f func(*repositoryPR), want ...string) {
		t.Helper()
		pr := base
		f(&pr)
		put(&pr)
		e.pulls.kept = nil
		has(name, page(), want...)
	}
	row("working", func(*repositoryPR) {}, "creating the branch…", "every 2s", " disabled>")
	row("interrupted", func(p *repositoryPR) { p.At = old }, "GAOS was interrupted.", "Try again", "of-the-commit.go", "!every 2s")
	row("failed", func(p *repositoryPR) { p.State, p.Fail = repoPRFailed, "token-refused" }, "Contents: write", "Try again")
	status(StatusRunning)
	row("failed, moved", func(p *repositoryPR) { p.State, p.Fail = repoPRFailed, "no-answer" }, "Move the card back to Review", "!Try again")
	status(StatusReview)
	row("failed without a commit", func(p *repositoryPR) {
		p.State, p.Fail, p.Commit, p.Step = repoPRFailed, "files-changed", "", stepCheck
	}, "The files changed since you looked", "Open pull request")
	e.gh.pulls = []ghPR{{Number: 100, State: "open"}}
	opened := func(p *repositoryPR) { p.State, p.Step, p.Number, p.Link = repoPROpen, "", 100, "linked" }
	row("open", opened, "https://github.com/o/r/pull/100", "is open.", "linked to issue #7", "commits that GAOS did not make", "!btn-primary")
	row("review missing", func(p *repositoryPR) { opened(p); p.Step, p.Fail = stepReviewer, "reviewer-refused" }, "did not accept octo-reviewer", "Stopped while asking for the review.", "Try again")
	row("later attempt", func(p *repositoryPR) { opened(p); p.Attempt = 9 }, "Later changes are not in it.")
	e.gh.fail["GET pulls/100"] = 502
	row("GitHub is away", opened, "was opened. GitHub could not be read now.")
	e.heal()
	e.gh.pulls[0].State = "closed"
	row("closed", opened, "was closed. Reopen it on GitHub", "!btn-primary")
	row("closed, run again", func(p *repositoryPR) { opened(p); p.Attempt = 9 }, "has run again since", "-r2", "Open pull request")
	e.gh.pulls[0].Merged = true
	row("merged", opened, "was merged.", "!btn-primary")
	put(nil)

	// The rows that the files decide.
	e.wk.err = workerUnread("The worker did not answer.")
	e.reads.kept = nil
	has("unread", page(), "could not be read. The worker did not answer.", "Read again")
	e.wk.err = nil
	e.reads.kept = nil
	e.wk.put(".github/workflows/x.yml", "on: push")
	has("refused", page(), "This change cannot be sent from here.", "!btn-primary")
	delete(e.wk.files, ".github/workflows/x.yml")
	delete(e.wk.files, "age_test.go")
	e.reads.kept = nil
	has("no change", page(), "The AI changed no files.", "!btn-primary")
	e.wk.put("age_test.go", "package age\n")
	e.reads.kept = nil

	// The click, the card's link and the receipt.
	e.gh.pulls = nil
	w := do(t, srv, "POST", post, seen, boCookies()...)
	if w.Code != http.StatusOK {
		t.Fatalf("the click gave %d: %s", w.Code, w.Body)
	}
	e.wg.Wait()
	has("after the click", page(), "/pull/100", "is open.")
	board := do(t, srv, "GET", "/p/"+e.desk+"/board", nil, boCookies()...)
	if to := board.Header().Get("Location"); to != "" {
		board = do(t, srv, "GET", to, nil, boCookies()...)
	}
	has("the card", board.Body.String(), "https://github.com/o/r/pull/100", "PR #100")
	b := e.card(t).Batch
	if got := withoutPR(b.Entries); got[0].PR != nil || b.Entries[0].PR == nil {
		t.Error("the receipt carries the record, or the record was lost")
	}
}
