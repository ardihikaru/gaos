package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The notification bell (D-128, docs/designs/notification-bell.md).

// raiseN records one notice and fails the test on an error.
func raiseN(t *testing.T, s Store, pid string, in NoticeIn) {
	t.Helper()
	if _, err := s.RaiseNotice(context.Background(), pid, in); err != nil {
		t.Fatalf("RaiseNotice: %v", err)
	}
}

// TC-1057
func TestNoticesAfterAndNewestFirst(t *testing.T) {
	ctx := context.Background()
	s := NewMemStore(1)
	raiseN(t, s, "p-1", NoticeIn{Kind: "unit:failure", Text: "one"})
	s.RecordNotification(ctx, "p-1", "group", "unit:failure", "accepted") // another event between
	raiseN(t, s, "p-1", NoticeIn{Kind: "unit:failure", Text: "two"})
	raiseN(t, s, "p-1", NoticeIn{Kind: "review:high", Text: "three"})

	n, high, epoch, err := s.NoticesAfter(ctx, 0)
	if err != nil || n != 3 || epoch == "" {
		t.Fatalf("NoticesAfter(0) = %d, %d, %q, %v; want 3 notices", n, high, epoch, err)
	}
	ns, _ := s.Notices(ctx, 2)
	if len(ns) != 2 || ns[0].Text != "three" || ns[1].Text != "two" {
		t.Fatalf("Notices(2) = %+v, want three then two", ns)
	}
	if ns[0].Seq != high {
		t.Errorf("the highest notice seq is %d, want the newest notice's %d", high, ns[0].Seq)
	}
	if n, _, _, _ := s.NoticesAfter(ctx, ns[1].Seq); n != 1 {
		t.Errorf("NoticesAfter(the second notice) = %d, want 1", n)
	}
	if n, _, _, _ := s.NoticesAfter(ctx, high); n != 0 {
		t.Errorf("NoticesAfter(the highest) = %d, want 0", n)
	}
}

// TC-1058
func TestNoticeIndexIsRebuiltAtBoot(t *testing.T) {
	ctx := context.Background()
	s := NewMemStore(1)
	raiseN(t, s, "p-1", NoticeIn{Kind: "unit:failure", Text: "one · PR #5", Ref: "#5"})
	raiseN(t, s, "p-1", NoticeIn{Kind: "review:high", Text: "two · card t-1", Card: "t-1", Ref: "acme/api#9"})
	wantN, wantHigh, _, _ := s.NoticesAfter(ctx, 0)
	want, _ := s.Notices(ctx, 10)

	r := restartFrom(t, s)
	n, high, _, _ := r.NoticesAfter(ctx, 0)
	got, _ := r.Notices(ctx, 10)
	if n != wantN || high != wantHigh {
		t.Errorf("after a reload NoticesAfter(0) = %d, %d; want %d, %d", n, high, wantN, wantHigh)
	}
	if len(got) != len(want) {
		t.Fatalf("after a reload Notices = %d, want %d", len(got), len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		g.At, w.At = 0, 0
		if g != w {
			t.Errorf("notice %d after a reload is %+v, want %+v", i, g, w)
		}
	}
}

// noticesOf is every NoticeRaised on the store's stream, oldest first.
func noticesOf(st *MemStore) []Event {
	st.mu.RLock()
	defer st.mu.RUnlock()
	var out []Event
	for _, e := range st.events {
		if e.Type == NoticeRaised {
			out = append(out, e)
		}
	}
	return out
}

func countType(st *MemStore, t EventType) int {
	st.mu.RLock()
	defer st.mu.RUnlock()
	n := 0
	for _, e := range st.events {
		if e.Type == t {
			n++
		}
	}
	return n
}

const jenkinsLine = "no unit-test result from Jenkins on a merge; is the Jenkins stage installed?"

// TC-1059
func TestBellRaisesWithWhatsAppOff(t *testing.T) {
	st := NewMemStore(1)
	n := &notifier{st: st}
	n.NotifyPR(context.Background(), "p-1", "", "", 5040, "unit:failure", jenkinsLine, "")
	ns := noticesOf(st)
	if len(ns) != 1 {
		t.Fatalf("%d notices with WhatsApp off, want 1", len(ns))
	}
	e := ns[0]
	if e.Text != jenkinsLine+" · PR #5040" || e.Payload.Rule != "unit:failure" || e.Payload.Reason != "#5040" || e.Payload.Task != "" || e.DeskID != "p-1" {
		t.Errorf("the notice is %q rule=%q reason=%q task=%q desk=%q", e.Text, e.Payload.Rule, e.Payload.Reason, e.Payload.Task, e.DeskID)
	}
	if e.Kind != KindInfo {
		t.Errorf("a notice's Event.Kind is %q, want info: it must not move the floor's counter", e.Kind)
	}
	if c := countType(st, ContactNotified); c != 0 {
		t.Errorf("WhatsApp is off, yet %d ContactNotified were written", c)
	}
}

// TC-1060
func TestBellRaisesBeforeAFailedSend(t *testing.T) {
	n, st, phones := notifyFixture(t, 429)
	task := TaskRecord{ID: "c1", DeskID: "p-1", DedupKey: "loop/api@abc1234:e2e-run"}
	n.Notify(context.Background(), task, "e2e:failure", "e2e run failed")
	if len(*phones) != 1 {
		t.Fatalf("sent %d, want one attempt", len(*phones))
	}
	if ns := noticesOf(st); len(ns) != 1 || ns[0].Text != "e2e run failed · card c1" || ns[0].Payload.Task != "c1" {
		t.Fatalf("notices %+v, want one for the card", ns)
	}
	failed := false
	for _, e := range st.events {
		failed = failed || (e.Type == ContactNotified && strings.Contains(e.Text, "failed"))
	}
	if !failed {
		t.Error("the failed send was not recorded as ContactNotified failed")
	}
}

// TC-1061
func TestBellSkipsQuietKinds(t *testing.T) {
	st := NewMemStore(1)
	n := &notifier{st: st}
	n.Notify(context.Background(), TaskRecord{ID: "c1", DeskID: "p-1"}, KindAutomationRoutine, "nothing to automate")
	if ns := noticesOf(st); len(ns) != 0 {
		t.Errorf("a quiet kind left %d notices, want none (D-123)", len(ns))
	}
}

// TC-1062
func TestBellTextIsOneLineWithNoURL(t *testing.T) {
	st := NewMemStore(1)
	n := &notifier{st: st}
	ctx := context.Background()
	// autofixpr.go-shaped: the text ends ": <PR URL>" and the card's key is no PR key.
	n.Notify(ctx, TaskRecord{ID: "c1", DeskID: "p-1", DedupKey: "defect:abc"}, "fix:opened", "auto-fix draft PR loop/api#12: https://github.com/loop/api/pull/12")
	// automationplanner.go-shaped: a summary, a newline, then a URL.
	n.Notify(ctx, TaskRecord{ID: "c2", DeskID: "p-1"}, "automation:planned", "catalog PR waits for review: adds 3 cases\nhttps://github.com/loop/catalog/pull/4")
	long := strings.Repeat("é", 1000)
	n.NotifyPR(ctx, "p-1", "", "", 5040, "unit:failure", long, "")
	ns := noticesOf(st)
	if len(ns) != 3 {
		t.Fatalf("%d notices, want 3", len(ns))
	}
	for _, e := range ns {
		if strings.Contains(e.Text, "http") || strings.ContainsAny(e.Text, "\n\r") {
			t.Errorf("a stored notice holds a URL or a line break: %q", e.Text)
		}
	}
	if ns[0].Text != "auto-fix draft PR loop/api#12 · card c1" || ns[0].Payload.Reason != "loop/api#12" {
		t.Errorf("the auto-fix line is %q with ref %q, want its link kept as the ref and no dangling colon", ns[0].Text, ns[0].Payload.Reason)
	}
	if ns[1].Text != "catalog PR waits for review: adds 3 cases · card c2" {
		t.Errorf("the planner line is %q", ns[1].Text)
	}
	r := []rune(ns[2].Text)
	if len(r) != 300 || !strings.HasSuffix(ns[2].Text, "… · PR #5040") {
		t.Errorf("a 1 000-rune line is stored as %d runes ending %q; want exactly 300 ending \"… · PR #5040\"", len(r), string(r[max(0, len(r)-14):]))
	}
}

// TC-1063
func TestBellWithholdsASecret(t *testing.T) {
	st := NewMemStore(1)
	var logs []string
	n := &notifier{st: st, logf: func(f string, a ...any) { logs = append(logs, f) }}
	n.NotifyPR(context.Background(), "p-1", "loop", "api", 7, "pr:failure", "deploy failed: token: ghp_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "")
	ns := noticesOf(st)
	if len(ns) != 1 || ns[0].Text != noticeWithheld+" · loop/api#7" || ns[0].Payload.Rule != "pr:failure" || ns[0].Payload.Reason != "loop/api#7" {
		t.Fatalf("notices %+v, want the withheld sentence with its kind and reference kept", ns)
	}
	if strings.Contains(strings.Join(logs, "\n"), "ghp_") {
		t.Error("the log repeats the secret")
	}
}

// TC-1064
func TestBellLeavesWhatsAppUnchanged(t *testing.T) {
	n, st, phones := notifyFixture(t, 200)
	ctx := context.Background()
	task := TaskRecord{ID: "wf-pr-p-1-x-1-pr-reviewer", DeskID: "p-1", DedupKey: "loop/laundry-api#9:pr-reviewer"}
	n.Notify(ctx, task, "review:high", "review held")
	n.NotifyPR(ctx, "p-1", "", "", 5040, "unit:failure", jenkinsLine, "")
	n.NotifyPR(ctx, "p-1", "loop", "api", 3, "pr:failure", "checks failed", "c9")
	want := []string{
		`"message":"review held · card wf-pr-p-1-x-1-pr-reviewer\nhttps://github.com/loop/laundry-api/pull/9"`,
		`"message":"` + jenkinsLine + ` · PR #5040"`,
		`"message":"checks failed · loop/api#3\nhttps://github.com/loop/api/pull/3"`,
	}
	if len(*phones) != len(want) {
		t.Fatalf("sent %d messages, want %d", len(*phones), len(want))
	}
	for i, w := range want {
		if !strings.Contains((*phones)[i], w) {
			t.Errorf("WhatsApp message %d is %s, want it to carry %s byte for byte", i, (*phones)[i], w)
		}
	}
	ns := noticesOf(st)
	if len(ns) != 3 || ns[0].Payload.Reason != "loop/laundry-api#9" || ns[2].Payload.Reason != "loop/api#3" || ns[2].Payload.Task != "c9" {
		t.Fatalf("notices %+v", ns)
	}
	// An automation planner's card names its source pull request through the planner key.
	n.Notify(ctx, TaskRecord{ID: "ap-1", DeskID: "p-1", DedupKey: "automation/p-1/pr:loop/laundry-api#9"}, KindAutomationPlanned, "catalog PR waits")
	if ns := noticesOf(st); ns[len(ns)-1].Payload.Reason != "loop/laundry-api#9" {
		t.Errorf("the planner card's notice has ref %q, want loop/laundry-api#9", ns[len(ns)-1].Payload.Reason)
	}
}

// TC-1065
func TestBellGuardDropsRepeatsAndCapsPerKind(t *testing.T) {
	st := NewMemStore(1)
	n := &notifier{st: st}
	ctx := context.Background()
	n.NotifyPR(ctx, "p-1", "", "", 1, "unit:failure", "same line", "")
	n.NotifyPR(ctx, "p-1", "", "", 1, "unit:failure", "same line", "") // a repeat
	if c := len(noticesOf(st)); c != 1 {
		t.Fatalf("a repeat within 10 minutes was stored: %d notices, want 1", c)
	}
	for i := 0; i < noticeDailyCap+1; i++ {
		n.NotifyPR(ctx, "p-1", "", "", 0, KindReviewManual, "manual review wanted", "card-"+strconvI(i))
	}
	manual, capNotice := 0, 0
	for _, e := range noticesOf(st) {
		if e.Payload.Rule == KindReviewManual {
			if strings.HasPrefix(e.Text, "more ") {
				capNotice++
			} else {
				manual++
			}
		}
	}
	if manual != noticeDailyCap || capNotice != 1 {
		t.Errorf("%d manual notices and %d cap notices, want %d and 1", manual, capNotice, noticeDailyCap)
	}
	n.NotifyPR(ctx, "p-1", "", "", 2, "unit:failure", "a real failure", "")
	if last := noticesOf(st); last[len(last)-1].Text != "a real failure · PR #2" {
		t.Error("one kind's cap silenced another kind")
	}
	if d := n.guard.Dropped(time.Now()); d["repeat"] != 1 || d["cap"] != 1 {
		t.Errorf("drops %v, want repeat=1, cap=1", d)
	}
}

func strconvI(i int) string { return strconv.Itoa(i) }

// blockingStore is a store whose RaiseNotice waits until released.
type blockingStore struct {
	Store
	release chan struct{}
	fail    bool
}

func (b *blockingStore) RaiseNotice(ctx context.Context, pid string, in NoticeIn) (Result, error) {
	if b.fail {
		return Result{}, errors.New("database down")
	}
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return Result{}, nil
}

// TC-1066
func TestBellDoesNotWaitOnTheStore(t *testing.T) {
	n, st, phones := notifyFixture(t, 200)
	bs := &blockingStore{Store: st, release: make(chan struct{})}
	defer close(bs.release)
	n.st = bs
	n.noticeQ = make(chan queuedNotice, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go n.runNotices(ctx)

	done := make(chan struct{})
	go func() {
		for i := 0; i < 4; i++ { // the worker holds one, the queue one, two overflow
			n.NotifyPR(context.Background(), "p-1", "", "", 10+i, "unit:failure", "line "+strconvI(i), "")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("NotifyPR waited on a blocked store")
	}
	if len(*phones) != 4 {
		t.Errorf("sent %d WhatsApp messages, want 4", len(*phones))
	}
	d := n.guard.Dropped(time.Now())
	if d["queue"] < 1 {
		t.Errorf("drops %v, want at least one queue drop", d)
	}
	n.guard.mu.Lock()
	counted := n.guard.count["p-1|unit:failure"]
	n.guard.mu.Unlock()
	if counted+d["queue"] != 4 {
		t.Errorf("the cap counted %d and the queue dropped %d; a dropped notice must not use the cap", counted, d["queue"])
	}

	// A store error is a store drop.
	m := &notifier{st: &blockingStore{Store: NewMemStore(1), fail: true}}
	m.NotifyPR(context.Background(), "p-1", "", "", 1, "unit:failure", "x", "")
	if d := m.guard.Dropped(time.Now()); d["store"] != 1 {
		t.Errorf("drops %v, want store=1", d)
	}
}

// TC-1067
func TestNoticeHintAndLiveListener(t *testing.T) {
	if got := sseName(NoticeRaised); got != "notice" {
		t.Errorf("sseName(NoticeRaised) = %q, want notice", got)
	}
	b, err := os.ReadFile("static/live.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	if !strings.Contains(js, `addEventListener("notice"`) {
		t.Error("live.js does not listen for the notice hint")
	}
	open := js[strings.Index(js, `es.addEventListener("open"`):]
	open = open[:strings.Index(open, "});")]
	if !strings.Contains(open, `get("ui/notices/bell")`) {
		t.Error("live.js's open handler does not re-read the bell; a rebuilt stream sends no Last-Event-ID")
	}
}

// markCookie is the read mark a response set, or nil.
func markCookie(w *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == noticeCookie() {
			return c
		}
	}
	return nil
}

// TC-1068
func TestSeenMarkRules(t *testing.T) {
	s, st := newTestServer(t)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		raiseN(t, st, "p-1", NoticeIn{Kind: "unit:failure", Text: "n" + strconvI(i)})
	}
	_, high, epoch, _ := st.NoticesAfter(ctx, 0)
	cs := boCookies()
	seen := func(seq string, mark string) *httptest.ResponseRecorder {
		c := append([]*http.Cookie{}, cs...)
		if mark != "" {
			c = append(c, &http.Cookie{Name: noticeCookie(), Value: mark})
		}
		return do(t, s, "POST", "/ui/notices/seen", url.Values{"seq": {seq}}, c...)
	}

	// Above the highest: clamped, and the answer's bell has no badge.
	w := seen(strconvI(high+50), "")
	if c := markCookie(w); c == nil || c.Value != epoch+"."+strconvI(high) || !c.Secure || !c.HttpOnly || c.Path != "/" {
		t.Fatalf("the mark set is %+v, want %s.%d, Secure, HttpOnly, Path=/", c, epoch, high)
	}
	if !strings.HasPrefix(noticeCookie(), "__Host-") {
		t.Errorf("with secure cookies the mark is named %q, want a __Host- name", noticeCookie())
	}
	if body := w.Body.String(); !strings.Contains(body, `id="bellSlot"`) && !strings.Contains(body, "#bellSlot") || strings.Contains(body, "bell-n") {
		t.Errorf("the seen answer must carry the bell with no badge: %s", body)
	}
	// Below the cookie: the cookie is kept.
	if c := markCookie(seen("1", epoch+"."+strconvI(high))); c == nil || c.Value != epoch+"."+strconvI(high) {
		t.Errorf("a POST below the mark moved it back: %+v", c)
	}
	// A negative, malformed, other-epoch or too-high cookie gets the default mark:
	// the notices are a minute old, so every one counts as unread.
	for _, bad := range []string{epoch + ".-3", "garbage", "other-epoch." + strconvI(high), epoch + "." + strconvI(high+9)} {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: noticeCookie(), Value: bad})
		if m, _, _ := s.noticeMark(r); m >= high-2 {
			t.Errorf("cookie %q gave mark %d; want the default, below the three new notices", bad, m)
		}
	}
	// Sign-out expires the mark with a Secure cookie, or a browser keeps a __Host- one.
	w = do(t, s, "POST", "/auth/logout", url.Values{}, cs...)
	if c := markCookie(w); c == nil || c.MaxAge >= 0 || !c.Secure {
		t.Errorf("sign-out's mark cookie is %+v, want an expiring Secure cookie", c)
	}
	t.Setenv("GAOS_COOKIE_SECURE", "0")
	if noticeCookie() != "gaos_notice_seen" {
		t.Errorf("on plain HTTP the mark is %q, want gaos_notice_seen", noticeCookie())
	}
}

// TC-1069
func TestNotificationRoutesNeedTheSession(t *testing.T) {
	s, _ := newTestServer(t)
	for _, r := range []struct{ method, path string }{
		{"GET", "/notifications"}, {"GET", "/ui/bo/notifications"}, {"GET", "/ui/notices/bell"}, {"POST", "/ui/notices/seen"},
	} {
		w := do(t, s, r.method, r.path, url.Values{})
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s signed out answered %d, want 401", r.method, r.path, w.Code)
		}
	}
	if w := pageGet(t, s, "/notifications", nil); w.Code == http.StatusOK && strings.Contains(w.Body.String(), `data-view="notifications"`) {
		t.Error("GET /notifications signed out rendered the page")
	}
	req := httptest.NewRequest("POST", "/ui/notices/seen", strings.NewReader("seq=1"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	for _, c := range boCookies() {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	s.routes().ServeHTTP(w, req)
	if w.Code != http.StatusForbidden || markCookie(w) != nil {
		t.Errorf("a cross-site seen POST answered %d, want 403 and no mark", w.Code)
	}
}

// TC-1070
func TestNotificationsPageRendersLinks(t *testing.T) {
	s, st := newTestServer(t)
	raiseN(t, st, "p-1", NoticeIn{Kind: "review:high", Text: `<script>alert(1)</script> held · loop/api#3`, Card: "wf-1", Ref: "loop/api#3"})
	raiseN(t, st, "p-1", NoticeIn{Kind: "unit:failure", Text: "no result · PR #5040", Ref: "#5040"})
	raiseN(t, st, "p-1", NoticeIn{Kind: "pr:failure", Text: "odd ref", Ref: "../../evil#4"})
	st.mu.Lock()
	st.events[len(st.events)-1].DeskID = "p-gone" // a notice of a product that no longer exists
	st.mu.Unlock()
	w := do(t, s, "GET", "/ui/bo/notifications", nil, boCookies()...)
	body := w.Body.String()
	if w.Code != 200 {
		t.Fatalf("GET /ui/bo/notifications answered %d", w.Code)
	}
	for _, want := range []string{`href="c/wf-1"`, `href="https://github.com/loop/api/pull/3"`, `rel="noopener noreferrer"`, "&lt;script&gt;", "p-gone", `hx-post="ui/notices/seen"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if strings.Contains(body, "<script>alert") {
		t.Error("a notice's text was not escaped")
	}
	if strings.Contains(body, "pull/5040") || strings.Contains(body, "evil") && strings.Contains(body, "github.com/../") {
		t.Error("a #n ref or a malformed entry got a pull-request link")
	}
	if strings.Count(body, "github.com/") != 1 {
		t.Errorf("want exactly one pull-request link, got %d", strings.Count(body, "github.com/"))
	}
}

// TC-1071
func TestUnreadIsZeroSignedOut(t *testing.T) {
	s, st := newTestServer(t)
	raiseN(t, st, "p-1", NoticeIn{Kind: "unit:failure", Text: "fresh"})
	for _, p := range []string{"/", "/ui/needs"} {
		if body := do(t, s, "GET", p, nil).Body.String(); strings.Contains(body, "bellSlot") || strings.Contains(body, "bell-n") {
			t.Errorf("signed-out %s carries the bell", p)
		}
	}
	body := do(t, s, "GET", "/ui/bo/inbox", nil, boCookies()...).Body.String()
	if !strings.Contains(body, `id="bellSlot"`) || !strings.Contains(body, `<span class="bell-n" aria-hidden="true">1</span>`) {
		t.Errorf("signed in, the bar's bell does not show one unread notice")
	}
}

// TC-1072
func TestBellOnlyNoticeIsKeptNotSent(t *testing.T) {
	n, st, phones := notifyFixture(t, 200)
	ctx := context.Background()
	card := TaskRecord{ID: "wf-pr-p-1-bundle-e5de3ceb", DeskID: "p-1", DedupKey: "bundle:task:ABC-1"}
	// The test planner's line, to the task's QA and to the group (D-104 §5.2).
	n.notifyTo(ctx, card, KindBundlePlanned, "A test plan is ready: 16 draft case(s), 0 link(s)", "6281200000555@s.whatsapp.net", "ext:qa")
	n.notifyTo(ctx, card, KindBundlePlanned, "A test plan is ready: 3 draft case(s), 0 link(s)", "", "group")
	n.Notify(ctx, card, KindBundlePlanned, "A test plan is ready: 1 draft case(s), 1 link(s)")
	if len(*phones) != 0 {
		t.Fatalf("a bell-only notice reached WhatsApp: %v", *phones)
	}
	ns := noticesOf(st)
	if len(ns) != 3 || ns[0].Text != "A test plan is ready: 16 draft case(s), 0 link(s) · card wf-pr-p-1-bundle-e5de3ceb" || ns[0].Payload.Rule != KindBundlePlanned {
		t.Fatalf("notices %+v, want the three test-plan lines kept in GAOS", ns)
	}
	if c := countType(st, ContactNotified); c != 0 {
		t.Errorf("a bell-only notice left %d ContactNotified; nothing was sent", c)
	}
	if notifyKinds[KindBundlePlanned] {
		t.Error("bundle:planned is still a Notify-on box on the Contacts page")
	}
	if err := ValidContact(Contact{GitHubLogin: "dev", Destination: "555@g.us", NotifyOn: []string{KindBundlePlanned, "unit:failure"}}); err != nil {
		t.Errorf("a contact that opted into bundle:planned before D-129 is refused: %v", err)
	}
}

// TC-1080 (D-130): the bell keeps the alert's headline, never its findings.
func TestTheBellKeepsOnlyTheAlertsHeadline(t *testing.T) {
	ctx := context.Background()
	n, st, _ := notifyFixtureFull(t)
	st.UpsertContact(ctx, Contact{ProductID: "p-1", GitHubLogin: DefaultRecipient, Destination: "6281200000777"}, "o@x.y")
	n.NotifyReviewAlert(ctx, alertTask, "critical", alertBody)
	ns, _ := st.Notices(ctx, 10)
	if len(ns) != 1 || ns[0].Text != "Review posted (critical): a person must take over · card "+alertTask.ID || ns[0].Kind != "review:critical" {
		t.Fatalf("notices %+v, want the headline alone", ns)
	}
	if strings.Contains(ns[0].Text, "charge") || strings.Contains(ns[0].Text, "\n") {
		t.Errorf("the notice carries a finding: %q", ns[0].Text)
	}
}
