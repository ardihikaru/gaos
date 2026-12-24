package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// labelLog is a label writer that remembers what it was asked to add.
type labelLog struct {
	added []string
	err   error
}

func (l *labelLog) addAILabels(_ context.Context, owner, repo string, n int, names []string) error {
	l.added = append(l.added, aiPRRef(owner+"/"+repo, n)+" "+strings.Join(names, ","))
	return l.err
}

func (l *labelLog) removeSizeLabel(context.Context, string, string, int, string) error { return nil }

// newBoardReviewEnv is newReviewEnv with a QA card about pull request 42 on the board.
func newBoardReviewEnv(t *testing.T) (*reviewEnv, *reviewForge, *labelLog) {
	t.Helper()
	e, g := newReviewEnv(t)
	l := &labelLog{}
	e.srv.flow.labels = newAILabeler(e.st, l, func(string, ...any) {})
	e.st.mu.Lock()
	e.st.tasks = append(e.st.tasks, TaskRecord{ID: "qa-42", DeskID: "p-1", Title: "Automate", Status: StatusReady, Role: "e2e-author",
		DedupKey: "loop/laundry-api#42:" + prJobE2EBuild})
	e.st.mu.Unlock()
	return e, g, l
}

const boardReviewPost = `hx-post="products/p-1/prs/review"`

// offered is the reviewRef of the QA card in the client board's document.
func (e *reviewEnv) offered(t *testing.T) string {
	t.Helper()
	var doc pagedBoard
	if err := json.Unmarshal([]byte(e.page(t, "/products/p-1/board?paged=1")), &doc); err != nil {
		t.Fatal(err)
	}
	for _, c := range doc.Cards {
		if c.ID == "qa-42" {
			return c.ReviewRef
		}
	}
	t.Fatal("the QA card is not on the board")
	return ""
}

// TC-1507: a card offers Review now while its open GitHub pull request has no ai-initial-review and its first
// review can start.
func TestACardOffersTheInitialReview(t *testing.T) {
	const ref = "loop/laundry-api#42"
	row := func(change func(*PullRequest)) func(*testing.T, *reviewEnv) {
		return func(t *testing.T, e *reviewEnv) { e.row(t, change) }
	}
	card := func(job, status, reason string) func(*testing.T, *reviewEnv) {
		return func(t *testing.T, e *reviewEnv) { e.plan(t, job, status, reason) }
	}
	for name, c := range map[string]struct {
		set  func(*testing.T, *reviewEnv)
		want string
	}{
		"no review card":    {func(*testing.T, *reviewEnv) {}, ref},
		"another label":     {row(func(r *PullRequest) { r.Labels = []string{LabelHugePR} }), ref},
		"taken off by hand": {row(func(r *PullRequest) { r.LabelsSeen = []string{LabelAIInitialReview} }), ref},
		"the first failed":  {card(prJobReviewer, StatusFailed, "review-unreadable"), ref},
		"labelled":          {row(func(r *PullRequest) { r.Labels = []string{LabelAIInitialReview} }), ""},
		"merged":            {row(func(r *PullRequest) { r.State = PRStateMerged }), ""},
		"a QA pull request": {row(func(r *PullRequest) { r.Kind = PRKindQA }), ""},
		"waits for room":    {row(func(r *PullRequest) { r.CapSkippedAt = 1 }), ""},
		"reviewed":          {card(prJobReviewer, StatusDone, reasonReviewPosted), ""},
		"being reviewed":    {card(prJobReviewer, StatusRunning, ""), ""},
		"canceled":          {card(prJobReviewer, StatusCanceled, ""), ref}, // D-174
		"a failed re-review": {func(t *testing.T, e *reviewEnv) {
			e.plan(t, prJobReviewer, StatusDone, reasonReviewPosted)
			e.plan(t, prJobReviewer+"-r2", StatusFailed, "")
		}, ""},
		"the AI manager is off": {func(t *testing.T, e *reviewEnv) { switchAI(t, e.st, false) }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, _ := newBoardReviewEnv(t)
			c.set(t, e)
			if got := e.offered(t); got != c.want {
				t.Errorf("the card offers a review of %q, want %q", got, c.want)
			}
		})
	}
	t.Run("GitLab", func(t *testing.T) {
		withGitLabHost(t, "gitlab.example.com")
		st := NewMemStore(1)
		const repo = "gitlab.example.com/loop/laundry-api"
		k := pullRequestKey("p-1", repo, 7)
		st.pullRequests[k] = PullRequest{Key: k, ProductID: "p-1", Repo: repo, Number: 7, Kind: PRKindReview, State: PRStateOpen}
		card := TaskRecord{ID: "gl", DeskID: "p-1", DedupKey: repo + "#7:" + prJobE2EBuild}
		if ref := st.cardPRRefLocked(&card); ref != repo+"#7" {
			t.Fatalf("the card is about %q", ref)
		}
		cards := []BoardCard{{ID: "gl"}}
		st.decorateCardsReviewLocked(cards, map[string]*TaskRecord{"gl": &card}, "p-1")
		if cards[0].reviewable != nil {
			t.Error("a GitLab merge request is offered a label GAOS cannot write")
		}
	})
}

// TC-1508: only an auto-fix admin on the live board sees the button, on the board, the table and in the
// client board's document.
func TestTheInitialReviewButtonIsForAdmins(t *testing.T) {
	e, _, _ := newBoardReviewEnv(t)
	see := func(want bool, who string) {
		t.Helper()
		for _, p := range []string{"/products/p-1?tab=board", "/products/p-1?tab=board&view=table"} {
			b := e.page(t, p)
			if !strings.Contains(b, "qa-42") {
				t.Fatalf("%s does not show the card", p)
			}
			if got := strings.Contains(b, boardReviewPost) && strings.Contains(b, `id="rn-qa-42"`); got != want {
				t.Errorf("%s shows %s the button: %v, want %v", p, who, got, want)
			}
		}
		if got := e.offered(t) != ""; got != want {
			t.Errorf("the document offers %s the review: %v, want %v", who, got, want)
		}
	}
	see(true, "an admin")
	autoFixAdminsFile(t, 0o600, "someone-else@example.test")
	see(false, "another account")
	autoFixAdminsFile(t, 0o600, testEmail)
	do(t, e.srv, "POST", "/replay/floor?t=1", nil, boCookies()...)
	r, _ := http.NewRequest("GET", "/", nil)
	if _, replay := e.srv.mut(r).(readOnly); !replay {
		t.Fatal("the fixture is not in a replay")
	}
	if b := e.page(t, "/products/p-1?tab=board"); strings.Contains(b, boardReviewPost) {
		t.Error("a replay shows the button")
	}
}

// TC-1509: the button's request starts one review and is answered with the board.
func TestTheBoardStartsTheInitialReview(t *testing.T) {
	e, _, l := newBoardReviewEnv(t)
	autoFixAdminsFile(t, 0o600, "someone-else@example.test")
	if code, _, _ := e.post(t, "board"); code != 403 || len(e.cards(t)) != 0 {
		t.Errorf("an account that is not an admin got %d and %d card(s), want 403 and none", code, len(e.cards(t)))
	}
	autoFixAdminsFile(t, 0o600, testEmail)
	code, body, _ := e.post(t, "board")
	if code != 200 || !strings.Contains(plainText(body), "Review of loop/laundry-api#42 started.") || !strings.Contains(body, `id="boardCount"`) {
		t.Fatalf("answered %d without the toast or the board: %s", code, plainText(body))
	}
	if strings.Contains(body, boardReviewPost) || e.offered(t) != "" {
		t.Error("the button is still there after the start")
	}
	if cs := e.cards(t); len(cs) != 1 || (cs[0].Status != StatusDispatched && cs[0].Status != StatusRunning) {
		t.Errorf("cards %+v; want one, started", cs)
	}
	if len(l.added) != 1 || l.added[0] != "loop/laundry-api#42 "+LabelAIInitialReview {
		t.Errorf("labels written: %q, want ai-initial-review once", l.added)
	}
	if code, _, _ := e.post(t, "board"); code != 409 || len(e.cards(t)) != 1 {
		t.Errorf("a second click answered %d with %d card(s), want 409 and one", code, len(e.cards(t)))
	}
}

// TC-1510: Review now of a first review that has a card writes the label GitHub does not show, and only then.
func TestReviewNowLabelsACardThatExists(t *testing.T) {
	const one = "loop/laundry-api#42 " + LabelAIInitialReview
	for name, c := range map[string]struct {
		job, reason string
		label       bool  // GitHub shows it already
		landed      error // the forge cannot say whether the review landed: the start is refused
		write       error
		code        int
		want        string
	}{
		"missing":         {job: prJobReviewer, code: 200, want: one},
		"there already":   {job: prJobReviewer, label: true, code: 200},
		"a re-review":     {job: prJobReviewer + "-r2", code: 200},
		"a refused start": {job: prJobReviewer, reason: "github-transport", landed: errors.New("down"), code: 424},
		"a failed write":  {job: prJobReviewer, write: errors.New("403"), code: 200, want: one},
	} {
		t.Run(name, func(t *testing.T) {
			e, g, l := newBoardReviewEnv(t)
			l.err = c.write
			if c.job != prJobReviewer {
				e.plan(t, prJobReviewer, StatusFailed, "")
			}
			id := e.plan(t, c.job, StatusFailed, c.reason)
			e.srv.flow.landed = func(context.Context, string, string, int, string) (bool, error) { return false, c.landed }
			if c.label {
				if err := json.Unmarshal([]byte(`{"labels":[{"name":"`+LabelAIInitialReview+`"}]}`), &g.pr); err != nil {
					t.Fatal(err)
				}
			}
			code := do(t, e.srv, "POST", "/products/p-1/prs/review", url.Values{"ref": {"loop/laundry-api#42"}, "view": {"board"}}, boCookies()...).Code
			if code != c.code || strings.Join(l.added, ";") != c.want {
				t.Errorf("answered %d and wrote %q, want %d and %q", code, l.added, c.code, c.want)
			}
			if st := e.card(id).Status; (st == StatusDispatched || st == StatusRunning) != (c.code == 200) {
				t.Errorf("the review card is %s after a %d", st, c.code)
			}
		})
	}
}
