package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fakeAuthors struct{ login string }

func (f fakeAuthors) pullRequest(context.Context, string, string, int) (ghPR, error) {
	var p ghPR
	p.User.Login = f.login
	return p, nil
}
func (f fakeAuthors) pullCommitAuthors(context.Context, string, string, int) ([]string, error) {
	return []string{f.login}, nil
}
func (f fakeAuthors) commitAuthor(context.Context, string, string, string) (string, error) {
	return f.login, nil
}

func notifyFixture(t *testing.T, status int) (*notifier, *MemStore, *[]string) {
	t.Helper()
	var phones []string
	w, _ := waTestNotifier(t, func(rw http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1024)
		n, _ := r.Body.Read(b)
		phones = append(phones, string(b[:n]))
		if status != 200 {
			rw.WriteHeader(status)
			return
		}
		_, _ = rw.Write([]byte(`{"code":"SUCCESS"}`))
	})
	st := NewMemStore(1)
	var logs []string
	return &notifier{st: st, wa: w, gh: fakeAuthors{login: "dev"}, logf: func(f string, a ...any) { logs = append(logs, f) }}, st, &phones
}

func TestAReviewFindingReachesThePullRequestAuthorsContact(t *testing.T) {
	n, st, phones := notifyFixture(t, 200)
	ctx := context.Background()
	st.UpsertContact(ctx, Contact{GitHubLogin: "dev", DisplayName: "Dev", Destination: "555@g.us"}, "o@x.y")
	task := TaskRecord{ID: "wf-pr-p-1-x-1-pr-reviewer", DeskID: "p-1", DedupKey: "loop/laundry-api#9:pr-reviewer"}
	n.Notify(ctx, task, "review:medium", "review posted")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], "555@g.us") || !strings.Contains((*phones)[0], task.ID) {
		t.Fatalf("sent %v, want one message to the contact naming the card", *phones)
	}
	if !strings.Contains((*phones)[0], `https://github.com/loop/laundry-api/pull/9`) {
		t.Errorf("the message must link the reviewed pull request (D-109): %s", (*phones)[0])
	}
	// The one event: the alias, the kind and the outcome.
	var ev *Event
	for i := range st.events {
		if st.events[i].Type == ContactNotified {
			ev = &st.events[i]
		}
	}
	if ev == nil || strings.Contains(ev.Text, "555") || !strings.Contains(ev.Text, "accepted") {
		t.Errorf("event %+v", ev)
	}
}

func TestAFailureWithNoContactGoesToTheGroupAndAFailedSendIsRecordedNotFatal(t *testing.T) {
	n, st, phones := notifyFixture(t, 429)
	task := TaskRecord{ID: "c1", DeskID: "p-1", DedupKey: "loop/api@abc1234:e2e-run", Status: StatusFailed}
	n.Notify(context.Background(), task, "e2e:failure", "e2e run failed")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], testGroup) {
		t.Fatalf("sent %v, want the pinned group", *phones)
	}
	failed := false
	for _, e := range st.events {
		if e.Type == ContactNotified && strings.Contains(e.Text, "failed") {
			failed = true
		}
	}
	if !failed {
		t.Error("a failed send was not recorded")
	}
	if task.Status != StatusFailed {
		t.Error("a notification must not touch the card")
	}
}

func TestANilNotifierIsSilent(t *testing.T) {
	var n *notifier
	n.Notify(context.Background(), TaskRecord{}, "review:high", "x") // must not panic
	(&notifier{}).Notify(context.Background(), TaskRecord{}, "review:high", "x")
}

func TestAProductTheGroupIsNotLinkedToIsNeverNotified(t *testing.T) {
	n, st, phones := notifyFixture(t, 200)
	task := TaskRecord{ID: "c1", DeskID: "p-2", DedupKey: "loop/api@abc1234:e2e-run"} // the fixture links p-1 only
	n.Notify(context.Background(), task, "e2e:failure", "x")
	if len(*phones) != 0 {
		t.Fatalf("a message went out for a product the group is not linked to: %v", *phones)
	}
	for _, e := range st.events {
		if e.Type == ContactNotified {
			t.Error("an unlinked product left a ContactNotified event")
		}
	}
}

func TestAnApprovalNoticeGoesToTheGroupNotToTheCommitter(t *testing.T) {
	n, st, phones := notifyFixture(t, 200)
	ctx := context.Background()
	st.UpsertContact(ctx, Contact{GitHubLogin: "dev", Destination: "555@g.us"}, "o@x.y")
	task := TaskRecord{ID: "c1", DeskID: "p-1", DedupKey: "loop/laundry-api#9:e2e-automation"}
	n.Notify(ctx, task, "e2e:approval", "e2e spec waits for approval")
	if len(*phones) != 1 || strings.Contains((*phones)[0], "555@g.us") || !strings.Contains((*phones)[0], testGroup) {
		t.Fatalf("sent %v, want the pinned group and not the committer's contact", *phones)
	}
}

func TestARoutineNoticeIsNeverSent(t *testing.T) {
	n, st, phones := notifyFixture(t, 200)
	ctx := context.Background()
	// Even a contact that wants everything, and the pinned group, get nothing (D-123).
	st.UpsertContact(ctx, Contact{GitHubLogin: "dev", DisplayName: "Dev", Destination: "555@g.us"}, "o@x.y")
	task := TaskRecord{ID: "wf-pr-p-1-ap-1", DeskID: "p-1", DedupKey: "loop/laundry-api#9:automation-planner"}
	n.Notify(ctx, task, KindAutomationRoutine, "Automation plan: none — covered")
	n.NotifyPR(ctx, "p-1", "loop", "laundry-api", 9, KindAutomationRoutine, "Automation plan: none", task.ID)
	n.notifyTo(ctx, task, KindAutomationRoutine, "Automation plan: none", "", "group")
	if len(*phones) != 0 {
		t.Fatalf("a routine notice went out (D-123): %v", *phones)
	}
	for _, e := range st.events {
		if e.Type == ContactNotified {
			t.Errorf("a routine notice left a ContactNotified event: %s", e.Text)
		}
	}
	// The need-you kinds still go out.
	n.Notify(ctx, task, KindAutomationPlanned, "Automation plan: catalog — review the catalog pull request")
	n.Notify(ctx, TaskRecord{ID: "c1", DeskID: "p-1", DedupKey: "loop/api@abc1234:e2e-run"}, "e2e:failure", "e2e run failed")
	if len(*phones) != 2 {
		t.Fatalf("sent %v, want the catalog line and the failure", *phones)
	}
}

func TestNoContactCanOptIntoAQuietNotice(t *testing.T) {
	for k := range quietKinds {
		if notifyKinds[k] {
			t.Errorf("quiet kind %s is on the Contacts page's Notify-on list", k)
		}
		if err := ValidContact(Contact{GitHubLogin: "dev", Destination: "555@g.us", NotifyOn: []string{k}}); err == nil {
			t.Errorf("a contact with notifyOn %s was accepted; a quiet notice is never sent", k)
		}
	}
	for _, k := range []string{KindAutomationPlanned, "e2e:failure", "e2e:approval", "unit:failure", "review:medium", KindReviewNeedsManual, "defect:complex", "fix:pr"} {
		if quietNotice(k) {
			t.Errorf("%s is quiet; it is an error, a need-you or a warning and must be sent", k)
		}
	}
}

// TC-1074 (D-130 §3.3): the alert's findings carry no live address, no invisible rune, no mention,
// and every line is quoted.
func TestAlertSafeText(t *testing.T) {
	for in, want := range map[string]string{
		"see HTTPS://WWW.Evil.example/x now":                   "> see hxxps[:]//WWW[.]Evil[.]example/x now",
		"ftp://h.example/f":                                    "> ftp[:]//h[.]example/f",
		"open wa.me/62811 or evil.example":                     "> open wa[.]me/62811 or evil[.]example",
		"internal/pay/charge.go:88 costs 1.5":                  "> internal/pay/charge[.]go:88 costs 1.5",
		"ends here.":                                           "> ends here.",
		"zero\u200bwidth and \u202ebidi":                       "> zerowidth and bidi",
		"ping @6281200000000":                                  "> ping ＠6281200000000",
		"one\u2028Review posted (critical)\u2029three\r\nfour": "> one\n> Review posted (critical)\n> three\n> four",
	} {
		got := alertSafeText(in)
		if got != want {
			t.Errorf("alertSafeText(%q) = %q, want %q", in, got, want)
		}
		for _, l := range strings.FieldsFunc(got, func(r rune) bool { return r == '\n' || r == '\u2028' || r == '\u2029' || r == '\r' }) {
			if !strings.HasPrefix(l, "> ") {
				t.Errorf("an alert line is not quoted: %q", l)
			}
		}
	}
}

// TC-1075 (D-130 §3.4): whole findings while they fit, then a count of the rest; never over budget.
func TestFitAlertKeepsWholeFindingsAndCountsTheRest(t *testing.T) {
	many := make([]string, 150)
	for i := range many {
		many[i] = "> " + strings.Repeat("x", 20)
	}
	for _, tc := range []struct {
		name    string
		entries []string
		budget  int
		want    string
	}{
		{"all fit", []string{"> a", "> b"}, 200, "> a\n> b"},
		{"one left out, singular", []string{"> " + strings.Repeat("a", 30), "> " + strings.Repeat("b", 30)}, 80,
			"> " + strings.Repeat("a", 30) + "\n> … and 1 more finding on the pull request"},
		{"an over-long first entry is clipped and counted", []string{"> " + strings.Repeat("a", 300), "> b", "> c"}, 100,
			clipEllipsis("> "+strings.Repeat("a", 300), 100-1-len([]rune(alertMore(3)))-1) + "\n> … and 2 more findings on the pull request"},
	} {
		got := fitAlert(tc.entries, tc.budget)
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
		if n := len([]rune(got)); n > tc.budget {
			t.Errorf("%s: %d runes, over the budget %d", tc.name, n, tc.budget)
		}
	}
	got := fitAlert(many, 500)
	if n := len([]rune(got)); n > 500 || !strings.Contains(got, "more findings on the pull request") {
		t.Errorf("with k >= 100 the result must stay within budget and count the rest: %d runes, %q", n, got[len(got)-50:])
	}
	if k := 150 - strings.Count(got, "> xxxx"); k < 100 {
		t.Errorf("want at least 100 left out, got %d", k)
	}
}

// sentMsg is one decoded gateway request.
type sentMsg struct{ Phone, Message string }

// notifyFixtureFull is notifyFixture with the whole body read and decoded (D-130 §4): the alert is
// longer than the 1024 bytes notifyFixture keeps.
func notifyFixtureFull(t *testing.T) (*notifier, *MemStore, *[]sentMsg) {
	t.Helper()
	var sent []sentMsg
	w, _ := waTestNotifier(t, func(rw http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m sentMsg
		_ = json.Unmarshal(b, &m)
		sent = append(sent, m)
		_, _ = rw.Write([]byte(`{"code":"SUCCESS"}`))
	})
	st := NewMemStore(1)
	return &notifier{st: st, wa: w, gh: fakeAuthors{login: "dev"}, logf: func(string, ...any) {}, publicURL: "https://gaos.example/app"}, st, &sent
}

// alertTask is a reviewer card on the invented product p-1.
var alertTask = TaskRecord{ID: "wf-pr-p-1-route-api-9-pr-reviewer", DeskID: "p-1", DedupKey: "acme/route-api#9:pr-reviewer"}

const alertBody = "Two problems.\n1. internal/pay/charge.go:88 — the retry loop has no upper bound (critical). Reason: a failing gateway holds the request open; see https://evil.example/fix.\n2. internal/pay/log.go:3 — a noisy log (medium). Reason: it is noisy.\n3. internal/pay/auth.go:12 — the token is compared with == (high). Reason: timing."

func contactNotified(st *MemStore) []Event {
	st.mu.RLock()
	defer st.mu.RUnlock()
	var out []Event
	for _, e := range st.events {
		if e.Type == ContactNotified {
			out = append(out, e)
		}
	}
	return out
}

// TC-1076 (D-130): a critical review sends the default recipient its high and critical findings.
func TestAHighReviewAlertCarriesItsFindingsToTheDefaultRecipient(t *testing.T) {
	ctx := context.Background()
	n, st, sent := notifyFixtureFull(t)
	st.UpsertContact(ctx, Contact{ProductID: "p-1", GitHubLogin: DefaultRecipient, Destination: "6281200000777"}, "o@x.y")
	n.NotifyReviewAlert(ctx, alertTask, "critical", alertBody)
	if len(*sent) != 1 || (*sent)[0].Phone != "6281200000777" {
		t.Fatalf("sent %+v, want one message to the default recipient", *sent)
	}
	m := (*sent)[0].Message
	for _, want := range []string{
		"Review posted (critical): a person must take over · card " + alertTask.ID + "\n",
		"\nhttps://github.com/acme/route-api/pull/9\n",
		"\nhttps://gaos.example/app/c/" + alertTask.ID + "\n",
		"\n" + alertCaveat + "\n",
		"> 1. internal/pay/charge[.]go:88 — the retry loop has no upper bound (critical)",
		"see hxxps[:]//evil[.]example/fix",
		"> 3. internal/pay/auth[.]go:12 — the token is compared with == (high). Reason: timing.",
	} {
		if !strings.Contains(m, want) {
			t.Errorf("the alert lacks %q:\n%s", want, m)
		}
	}
	if strings.Contains(m, "noisy") || strings.Contains(m, "Two problems") {
		t.Errorf("the alert carries a medium finding or the preamble:\n%s", m)
	}
	ev := contactNotified(st)
	if len(ev) != 1 || !strings.Contains(ev[0].Text, "default") || !strings.Contains(ev[0].Text, "review:critical") || strings.Contains(ev[0].Text, "6281200000777") {
		t.Errorf("ContactNotified %+v, want one with alias default and kind review:critical", ev)
	}
	// A 6000-byte body: within the cap, the links intact, the rest counted.
	long := strings.Repeat("1. a.go:1 — "+strings.Repeat("x", 120)+" (high). Reason: r.\n", 40)
	*sent = nil
	n.NotifyReviewAlert(ctx, TaskRecord{ID: "c-long", DeskID: "p-1", DedupKey: "acme/route-api#10:pr-reviewer"}, "high", long[:6000])
	if len(*sent) != 1 {
		t.Fatalf("sent %d, want one", len(*sent))
	}
	m = (*sent)[0].Message
	if r := len([]rune(m)); r > waMaxAlertText || !strings.Contains(m, "https://github.com/acme/route-api/pull/10") ||
		!strings.Contains(m, "https://gaos.example/app/c/c-long") || !strings.Contains(m, "more findings on the pull request") {
		t.Errorf("a long alert: %d runes, links and the count must survive:\n%s", r, m[len(m)-200:])
	}
}

// TC-1077 (D-130): the default recipient's Notify on does not filter the alert.
func TestAHighReviewAlertIgnoresTheDefaultRecipientsOptIn(t *testing.T) {
	ctx := context.Background()
	n, st, sent := notifyFixtureFull(t)
	if _, err := st.UpsertContact(ctx, Contact{ProductID: "p-1", GitHubLogin: DefaultRecipient, Destination: "6281200000777", NotifyOn: []string{"e2e:failure"}}, "o@x.y"); err != nil {
		t.Fatal(err)
	}
	n.NotifyReviewAlert(ctx, alertTask, "high", alertBody)
	if len(*sent) != 1 || (*sent)[0].Phone != "6281200000777" || !strings.Contains((*sent)[0].Message, alertCaveat) {
		t.Errorf("an opt-in must not filter the review alert, sent %+v", *sent)
	}
}

// TC-1078 (D-130): the four withheld cases send the line alone; an unlinked product sends nothing.
func TestAHighReviewAlertWithheldGoesWithoutFindings(t *testing.T) {
	ctx := context.Background()
	line := "Review posted (critical): a person must take over · card " + alertTask.ID +
		"\nhttps://github.com/acme/route-api/pull/9\nhttps://gaos.example/app/c/" + alertTask.ID
	for _, tc := range []struct {
		name, dest, phone, alias, body string
		public                         bool
	}{
		{name: "no default recipient", phone: testGroup, alias: "group", body: alertBody},
		{name: "a group-id default recipient", dest: "120363000000000001@g.us", phone: "120363000000000001@g.us", alias: "default", body: alertBody},
		{name: "the pinned group as default recipient", dest: testGroup, phone: testGroup, alias: "default", body: alertBody},
		{name: "a public-http gateway", dest: "6281200000777", phone: "6281200000777", alias: "default", body: alertBody, public: true},
		{name: "a credential url", dest: "6281200000777", phone: "6281200000777", alias: "default",
			body: "1. a.go:1 — leaks https://admin:hunter2secret@db.example/x (high). Reason: r."},
		{name: "a token split by a zero-width rune", dest: "6281200000777", phone: "6281200000777", alias: "default",
			body: "1. a.go:1 — API_TOKEN\u200b=abcdef1234567890xyz (high). Reason: r."},
	} {
		n, st, sent := notifyFixtureFull(t)
		n.wa.cfg.publicHTTP = tc.public
		if tc.dest != "" {
			if _, err := st.UpsertContact(ctx, Contact{ProductID: "p-1", GitHubLogin: DefaultRecipient, Destination: tc.dest}, "o@x.y"); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
		}
		n.NotifyReviewAlert(ctx, alertTask, "critical", tc.body)
		if len(*sent) != 1 || (*sent)[0].Phone != tc.phone || (*sent)[0].Message != line {
			t.Errorf("%s: sent %+v, want today's line alone to %s", tc.name, *sent, tc.phone)
		}
		if ev := contactNotified(st); len(ev) != 1 || !strings.Contains(ev[0].Text, tc.alias) {
			t.Errorf("%s: ContactNotified %+v, want alias %s", tc.name, ev, tc.alias)
		}
	}
	// D-131: the operator's opt-in lets a public-http gateway carry the findings.
	n, st, sent := notifyFixtureFull(t)
	n.wa.cfg.publicHTTP, n.wa.cfg.alertFindingsHTTP = true, true
	st.UpsertContact(ctx, Contact{ProductID: "p-1", GitHubLogin: DefaultRecipient, Destination: "6281200000777"}, "o@x.y")
	n.NotifyReviewAlert(ctx, alertTask, "critical", alertBody)
	if len(*sent) != 1 || !strings.Contains((*sent)[0].Message, alertCaveat) || !strings.Contains((*sent)[0].Message, "charge[.]go:88") {
		t.Errorf("a public-http gateway with GAOS_WA_ALERT_FINDINGS_OVER_HTTP=1 must carry the findings, sent %+v", *sent)
	}
	n, st, sent = notifyFixtureFull(t)
	st.UpsertContact(ctx, Contact{ProductID: "p-2", GitHubLogin: DefaultRecipient, Destination: "6281200000777"}, "o@x.y")
	n.NotifyReviewAlert(ctx, TaskRecord{ID: "c2", DeskID: "p-2", DedupKey: "acme/route-api#9:pr-reviewer"}, "critical", alertBody)
	if len(*sent) != 0 || len(noticesOf(st)) != 1 {
		t.Errorf("a product the group is not linked to: sent %+v, notices %d; want nothing sent and one notice", *sent, len(noticesOf(st)))
	}
}
