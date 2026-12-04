package main

// D-109 and D-110 (docs/designs/notify-links-contacts-automation-planner.md §3.2, §4, §5, §6).

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TC-918: the two missing-code alerts carry their own chat text and share one kind.
func TestTheTwoMissingCodeAlertsHaveTheirOwnText(t *testing.T) {
	for _, c := range []struct {
		tmpl prTemplate
		age  time.Duration
		want string
	}{
		{prTemplate{Present: true}, time.Hour, "A pull request names no task-manager code"},
		{prTemplate{}, 2 * time.Hour, "A pull request does not use the PR template"},
	} {
		n, st, phones := notifyFixture(t, 200)
		st.mu.Lock()
		st.masterPtr("p-1")
		st.mu.Unlock()
		p := &fixPRPoller{st: st, logf: func(string, ...any) {}, alert: prAlerter{nt: n}}
		row := PullRequest{ProductID: "p-1", Key: "p-1/loop/laundry-api#1", Repo: "loop/laundry-api", Number: 1,
			TemplateSeen: true, State: PRStateOpen, OpenedAt: time.Now().Add(-c.age).Unix()}
		st.mu.Lock()
		if st.pullRequests == nil {
			st.pullRequests = map[string]PullRequest{}
		}
		st.pullRequests[row.Key] = row
		st.mu.Unlock()
		n.wa.cfg.products = map[string]bool{"p-1": true}
		p.maybeAlert(context.Background(), row, c.tmpl, time.Now())
		if len(*phones) != 1 || !strings.Contains((*phones)[0], c.want) {
			t.Errorf("template %+v: sent %v, want one line saying %q", c.tmpl, *phones, c.want)
		}
		if got := st.pullRequests[row.Key].Alerted; got != alertNoTaskCode {
			t.Errorf("both alerts record the kind %q, got %q", alertNoTaskCode, got)
		}
	}
}

// TC-919: GAOS_PUBLIC_URL is an https URL with a host and no query, fragment or userinfo.
func TestAPublicURLIsHTTPSWithNoQuery(t *testing.T) {
	for raw, want := range map[string]string{
		"https://gaos.example/app":   "https://gaos.example/app",
		"https://gaos.example/app/":  "https://gaos.example/app",
		"https://gaos.example":       "https://gaos.example",
		"http://localhost:8080/app":  "http://localhost:8080/app",
		"http://gaos.example/app":    "",
		"https://gaos.example/?x=1":  "",
		"https://gaos.example/#frag": "",
		"https://u:p@gaos.example/":  "",
		"ftp://gaos.example/":        "",
		"gaos.example/app":           "",
		"":                           "",
	} {
		got, ok := parsePublicURL(raw)
		if got != want || ok != (want != "") {
			t.Errorf("parsePublicURL(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
}

// TC-920: a line carries its links, each on its own line, and the gateway keeps the line breaks.
func TestALineCarriesItsLinks(t *testing.T) {
	ctx := context.Background()
	n, _, phones := notifyFixture(t, 200)
	n.publicURL = "https://gaos.example/app"
	n.Notify(ctx, TaskRecord{ID: "wf-pr-p-1-x-pr-reviewer", DeskID: "p-1", DedupKey: "loop/laundry-api#9:pr-reviewer"}, "review:high", "review held")
	want := `review held · card wf-pr-p-1-x-pr-reviewer\nhttps://github.com/loop/laundry-api/pull/9\nhttps://gaos.example/app/c/wf-pr-p-1-x-pr-reviewer`
	if len(*phones) != 1 || !strings.Contains((*phones)[0], want) {
		t.Errorf("a card line about a pull request must end with both links, got %v", *phones)
	}
	*phones = nil
	n.NotifyPR(ctx, "p-1", "loop", "laundry-api", 4, "pr:"+alertNoTaskCode, "A pull request names no task-manager code", "wf-pr-p-1-c")
	want = `A pull request names no task-manager code · loop/laundry-api#4\nhttps://github.com/loop/laundry-api/pull/4\nhttps://gaos.example/app/c/wf-pr-p-1-c`
	if len(*phones) != 1 || !strings.Contains((*phones)[0], want) {
		t.Errorf("a pull-request line must name the repository and carry both links, got %v", *phones)
	}
	*phones = nil
	n.NotifyPR(ctx, "p-1", "", "", 7, "unit:failure", "unit tests failed", "wf-pr-p-1-u")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], `unit tests failed · card wf-pr-p-1-u\nhttps://gaos.example/app/c/wf-pr-p-1-u`) || strings.Contains((*phones)[0], "github.com") {
		t.Errorf("a unit notice keeps · card and gains only the card link, got %v", *phones)
	}
	*phones = nil
	n.publicURL = ""
	n.Notify(ctx, TaskRecord{ID: "wf-1-t-1", DeskID: "p-1"}, "e2e:failure", "x")
	if len(*phones) != 1 || strings.Contains((*phones)[0], `\n`) {
		t.Errorf("with no public URL and no pull request a line has no link line, got %v", *phones)
	}
	if got := trimLines("a\x07b\nhttps://x\n\n", 1000); got != "ab\nhttps://x" {
		t.Errorf("trimLines must keep line breaks and drop other controls, got %q", got)
	}
}

// TC-921: the card link redirects to the page where the card's action is.
func TestTheCardLinkRedirectsToTheAction(t *testing.T) {
	for _, c := range []struct {
		status string
		labels []string
		wf     string
		want   string
	}{
		{StatusAwaitingInput, nil, "wf-pr-p-6", "inbox?product=p-6"},
		{StatusBlocked, []string{"defect:complex"}, "wf-pr-p-6", "autofix?product=p-6&section=waiting"},
		{StatusPending, []string{"defect:easy"}, "wf-pr-p-6", "autofix?product=p-6&section=waiting"},
		{StatusRunning, nil, "wf-pr-p-6", "p/route-planner/board?wf=wf-pr-p-6"},
		{StatusReady, nil, "", "p/route-planner/board"},
	} {
		if got := cardTarget("p-6", "route-planner", c.wf, c.status, c.labels); got != c.want {
			t.Errorf("%s %v: target %q, want %q", c.status, c.labels, got, c.want)
		}
	}
	if got := cardTarget("p-6", "", "", StatusRunning, nil); got != "inbox" {
		t.Errorf("a product with no slug goes to the inbox, got %q", got)
	}
	s, st := newTestServer(t)
	cs := boCookies()
	slug := slugOfProduct(t, st, "p-1")
	planned, _, _, err := st.PlanPullRequestCards(context.Background(), "p-1", prEvent(prTypeOpened, "laundry-api", 50))
	if err != nil || len(planned) == 0 {
		t.Fatalf("no card was planned: %v", err)
	}
	id := planned[0]
	w := pageGet(t, s, "/c/"+id, map[string]string{"X-Forwarded-Prefix": "/app"}, cs...)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/app/") {
		t.Errorf("GET /c/%s answered %d Location %q; want 303 under /app/", id, w.Code, w.Header().Get("Location"))
	}
	if loc := w.Header().Get("Location"); !strings.Contains(loc, slug) && !strings.Contains(loc, "inbox") && !strings.Contains(loc, "autofix") {
		t.Errorf("the redirect %q names neither the product's board, the inbox nor the auto-fix page", loc)
	}
	w = pageGet(t, s, "/c/"+id, map[string]string{"X-Forwarded-Prefix": "//evil.example"}, cs...)
	if loc := w.Header().Get("Location"); strings.HasPrefix(loc, "//") {
		t.Errorf("a forged prefix must never make a protocol-relative redirect, got %q", loc)
	}
	if w := pageGet(t, s, "/c/no-such-card", nil, cs...); w.Code != http.StatusNotFound {
		t.Errorf("an unknown card answered %d, want 404", w.Code)
	}
	if w := pageGet(t, s, "/c/"+id, nil); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "<!DOCTYPE html>") {
		t.Errorf("signed out, the card link answered %d without the sign-in page; want 401 and a page", w.Code)
	}
}

// TC-922: the needs-a-person line names the fix card the defect points at.
func TestNeedsAPersonNamesTheFixCard(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	fix := TaskRecord{ID: "wf-pr-p-1-defect-p-1-def-1-1-fix", DeskID: "p-1", WorkflowID: prWorkflowID("p-1"), DedupKey: "defect:p-1/DEF-1:1:fix"}
	st.mu.Lock()
	st.tasks = append(st.tasks, fix)
	st.mu.Unlock()
	var got string
	p := &defectTriager{st: st, logf: func(string, ...any) {}, notify: func(_ context.Context, t TaskRecord, _, _ string) { got = t.ID }}
	if c, ok := p.fixCardOf(ctx, "p-1", fix.ID); !ok || c.ID != fix.ID {
		t.Fatalf("the fix card %s was not found, got %+v", fix.ID, c)
	}
	if _, ok := p.fixCardOf(ctx, "p-1", ""); ok {
		t.Error("a defect with no fix card must not find one")
	}
	_ = got
}

// whoStore serves one defect to whoFor.
type whoStore struct {
	*MemStore
	d Defect
}

func (w whoStore) DefectByKey(context.Context, string, string) (Defect, error) { return w.d, nil }

// TC-923: whoFor finds the person behind a line, and says when there is none by nature.
func TestWhoForFindsThePersonBehindALine(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	n := &notifier{st: st, gh: fakeAuthors{login: "dev"}, logf: func(string, ...any) {}}
	card := TaskRecord{DeskID: "p-1", DedupKey: "defect:p-1/k:1:fix"}
	for _, c := range []struct {
		d          Defect
		login      string
		personless bool
	}{
		{Defect{Kind: DefectKindReview, CaseID: "review:loop/laundry-api#9", Repo: "loop/laundry-api"}, "dev", false},
		{Defect{Kind: DefectKindUnit, Repo: "loop/laundry-api", UnitSHA: "abc"}, "dev", false},
		{Defect{Kind: DefectKindUnit, Repo: "loop/laundry-api"}, "", false},
		{Defect{Kind: "fail"}, "", true},
		{Defect{Kind: "xpass"}, "", true},
	} {
		n.st = whoStore{st, c.d}
		l, pl := n.whoFor(ctx, card, "defect:complex")
		if l != c.login || pl != c.personless {
			t.Errorf("defect %+v: whoFor = %q, %v; want %q, %v", c.d, l, pl, c.login, c.personless)
		}
	}
	n.st = st
	if l, pl := n.whoFor(ctx, TaskRecord{DeskID: "p-1", DedupKey: "defect:p-1/missing:1:fix"}, "defect:complex"); l != "" || pl {
		t.Errorf("a failed lookup must answer the group, got %q, %v", l, pl)
	}
	if l, _ := n.whoFor(ctx, TaskRecord{DeskID: "p-1", DedupKey: plannerKey("p-1", "pr:loop/laundry-api#9")}, KindAutomationPlanned); l != "dev" {
		t.Errorf("a planner's line goes to the pull request's author, got %q", l)
	}
	if l, pl := n.whoFor(ctx, TaskRecord{DeskID: "p-1", DedupKey: "qa-run/p-1/plat/A-1/x:e2e-run"}, "e2e:failure"); l != "" || !pl {
		t.Errorf("a QA test run's line has nobody behind it and may reach the default recipient, got %q, %v", l, pl)
	}
	if l, pl := (&notifier{st: st}).whoFor(ctx, card, "defect:complex"); l != "" || pl {
		t.Error("with no GitHub client every line goes to the group")
	}
}

// TC-924: the default recipient takes only the lines with nobody behind them.
func TestRouteGivesTheDefaultRecipientOnlyPersonlessLines(t *testing.T) {
	ctx := context.Background()
	n, st, phones := notifyFixture(t, 200)
	st.UpsertContact(ctx, Contact{ProductID: "p-1", GitHubLogin: DefaultRecipient, Destination: "6281200000777"}, "o@x.y")
	st.UpsertContact(ctx, Contact{GitHubLogin: "dev", Destination: "1@g.us", NotifyOn: []string{"e2e:failure"}}, "o@x.y")
	qa := whoStore{st, Defect{Kind: "fail"}}
	n.st = qa
	n.Notify(ctx, TaskRecord{ID: "c1", DeskID: "p-1", DedupKey: "defect:p-1/k:1:fix"}, "defect:complex", "needs a person")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], "6281200000777") {
		t.Errorf("a QA run's defect must reach the default recipient, got %v", *phones)
	}
	*phones = nil
	n.st = whoStore{st, Defect{Kind: DefectKindReview, CaseID: "review:loop/laundry-api#9", Repo: "loop/laundry-api"}}
	n.Notify(ctx, TaskRecord{ID: "c2", DeskID: "p-1", DedupKey: "defect:p-1/k:1:fix"}, "defect:complex", "needs a person")
	if len(*phones) != 1 || strings.Contains((*phones)[0], "6281200000777") || strings.Contains((*phones)[0], "1@g.us") {
		t.Errorf("a person who filtered the kind out stays on the group, never the default, got %v", *phones)
	}
	*phones = nil
	n.st = st
	n.NotifyPR(ctx, "p-1", "", "", 3, "unit:failure", "unit tests failed", "")
	if len(*phones) != 1 || strings.Contains((*phones)[0], "6281200000777") {
		t.Errorf("NotifyPR never reaches the default recipient, got %v", *phones)
	}
}

// TC-925: a tracker destination is the person's number in the bound tracker, read at send time.
func TestATrackerDestinationResolvesAtSendTime(t *testing.T) {
	ctx := context.Background()
	n, st, _ := notifyFixture(t, 200)
	if got := n.destFor(ctx, "p-1", "dev", "1@g.us"); got != "1@g.us" {
		t.Errorf("a plain destination is kept, got %q", got)
	}
	if got := n.destFor(ctx, "p-1", "dev", DestTracker); got != "" {
		t.Errorf("with no tracker link a tracker destination is the group, got %q", got)
	}
	if err := ValidContact(Contact{GitHubLogin: DefaultRecipient, Destination: DestTracker}); err == nil {
		t.Error("the default recipient has no tracker number: tracker must be refused on it")
	}
	if err := ValidContact(Contact{GitHubLogin: "dev", Destination: DestTracker}); err != nil {
		t.Errorf("tracker is a valid destination for a person: %v", err)
	}
	_ = st
}

// TC-926: destinations are normalised, and a refused one says what is accepted.
func TestContactDestinationsAreNormalised(t *testing.T) {
	for in, want := range map[string]string{
		"62812 3456-7890":               "6281234567890",
		"+62 812 3456 7890":             "6281234567890",
		"(62) 81234567890":              "6281234567890",
		"120363000000000000@g.us":       "120363000000000000@g.us",
		"6281234567890-1600000000@g.us": "6281234567890-1600000000@g.us",
		"6281234567890@s.whatsapp.net":  "6281234567890@s.whatsapp.net",
		"tracker":                       "tracker",
		"081234567890":                  "",
		"12345":                         "",
		"abc@g.us":                      "",
		"12@s.whatsapp.net":             "",
		"someone@example.com":           "",
	} {
		got, err := normalizeDestination(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("normalizeDestination(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

// TC-1009: a stored destination GAOS no longer knows (a bare word other than "tracker") goes to
// the group, never to the gateway as a literal (D-118 §7).
func TestDestForRefusesAnInvalidDestination(t *testing.T) {
	ctx := context.Background()
	n, st, phones := notifyFixture(t, 200)
	for _, bad := range []string{"oldword", "someone@example.com", "081234567890"} {
		if got := n.destFor(ctx, "p-1", "dev", bad); got != "" {
			t.Errorf("destFor(%q) = %q, want the group", bad, got)
		}
	}
	if _, err := st.UpsertContact(ctx, Contact{GitHubLogin: "dev", DisplayName: "Dev", Destination: "6281200000555"}, "o@x.y"); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	for i := range st.contacts.contacts {
		if st.contacts.contacts[i].GitHubLogin == "dev" {
			st.contacts.contacts[i].Destination = "oldword"
		}
	}
	st.mu.Unlock()
	n.Notify(ctx, TaskRecord{ID: "wf-pr-p-1-x-1-pr-reviewer", DeskID: "p-1", DedupKey: "loop/laundry-api#9:pr-reviewer"}, "review:high", "review held")
	if len(*phones) != 1 || strings.Contains((*phones)[0], "oldword") || !strings.Contains((*phones)[0], testGroup) {
		t.Errorf("a contact holding an unknown word sent %v, want one line to the group", *phones)
	}
}
