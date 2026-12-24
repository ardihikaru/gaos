package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Cleaning up the Notifications page (D-173, docs/designs/notifications-cleanup.md).

const clearDayS = int64(24 * 3600)

// agedNotices raises one notice per age in days, oldest first, and answers their seqs.
func agedNotices(t *testing.T, st *MemStore, now int64, ages ...int64) []int {
	t.Helper()
	var seqs []int
	for _, a := range ages {
		raiseN(t, st, "p-1", NoticeIn{Kind: "unit:failure", Text: "aged " + strconvI(int(a)) + "d"})
		st.mu.Lock()
		e := &st.events[len(st.events)-1]
		e.At = now - a*clearDayS
		seqs = append(seqs, e.Seq)
		st.mu.Unlock()
	}
	return seqs
}

func listed(t *testing.T, s Store) string {
	t.Helper()
	ns, err := s.Notices(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range ns {
		out = append(out, strings.TrimPrefix(n.Text, "aged "))
	}
	return strings.Join(out, " ")
}

// TC-1516
func TestClearNoticesByRange(t *testing.T) {
	ctx, now := context.Background(), time.Now().Unix()
	for _, c := range []struct {
		name  string
		in    func(seqs []int) NoticeClear
		match int
		left  string
	}{
		{"until keeps its bound", func(q []int) NoticeClear { return NoticeClear{Until: now - 10*clearDayS, Upto: q[3]} }, 1, "0d 5d 10d"},
		{"from takes its bound", func(q []int) NoticeClear { return NoticeClear{From: now - 5*clearDayS, Upto: q[3]} }, 2, "10d 20d"},
		{"everything", func(q []int) NoticeClear { return NoticeClear{Upto: q[3]} }, 4, ""},
		{"nothing raised after the dialog opened", func(q []int) NoticeClear { return NoticeClear{Upto: q[2]} }, 3, "0d"},
		{"an upto past the stream", func(q []int) NoticeClear { return NoticeClear{Upto: q[3] + 1000} }, 4, ""},
	} {
		st := NewMemStore(1)
		q := agedNotices(t, st, now, 20, 10, 5, 0)
		in := c.in(q)
		n, _, _ := st.CountNotices(ctx, in)
		if n != c.match {
			t.Errorf("%s: %d match, want %d", c.name, n, c.match)
		}
		in.Count = n + 1
		if _, err := st.ClearNotices(ctx, in, "ops@example.test"); !errors.Is(err, errNoticesChanged) || countType(st, NoticesCleared) != 0 {
			t.Errorf("%s: a clear of another count answered %v and wrote %d event(s)", c.name, err, countType(st, NoticesCleared))
		}
		in.Count = n
		res, err := st.ClearNotices(ctx, in, "ops@example.test")
		if err != nil || len(res.NewEvents) != 1 {
			t.Fatalf("%s: ClearNotices: %v, %d event(s)", c.name, err, len(res.NewEvents))
		}
		if e := res.NewEvents[0]; e.Payload.Actor != "ops" || strings.Contains(e.Text, "ops") || e.Payload.Cleared.Upto > q[3] {
			t.Errorf("%s: the event names %q, says %q and reaches %d", c.name, e.Payload.Actor, e.Text, e.Payload.Cleared.Upto)
		}
		if got := listed(t, st); got != c.left {
			t.Errorf("%s: listed %q, want %q", c.name, got, c.left)
		}
	}
	st := NewMemStore(1)
	if _, err := st.ClearNotices(ctx, NoticeClear{Upto: 9}, "ops@example.test"); !errors.Is(err, errNoticesChanged) {
		t.Errorf("a clear of no notices answered %v", err)
	}
}

// TC-1517
func TestAClearSurvivesARestart(t *testing.T) {
	ctx, now := context.Background(), time.Now().Unix()
	st := NewMemStore(1)
	q := agedNotices(t, st, now, 20, 11, 1)
	if _, err := st.ClearNotices(ctx, NoticeClear{Until: now - 10*clearDayS, Upto: q[2], Count: 2}, "ops@example.test"); err != nil {
		t.Fatal(err)
	}
	raiseN(t, st, "p-1", NoticeIn{Kind: "unit:failure", Text: "later"})
	r := restartFrom(t, st)
	for i := range r.events {
		r.events[i].At = st.events[i].At // restartFrom drops the time
	}
	if got := listed(t, r); got != "later 1d" || got != listed(t, st) {
		t.Errorf("after a restart the page lists %q, want %q", got, listed(t, st))
	}
	n, high, _, _ := r.NoticesAfter(ctx, 0)
	_, wantHigh, _, _ := st.NoticesAfter(ctx, 0)
	if n != 2 || high != wantHigh {
		t.Errorf("after a restart NoticesAfter(0) = %d, %d; want 2, %d", n, high, wantHigh)
	}
	if c, ok, _ := r.LastNoticeClear(ctx); !ok || c.By != "ops" || c.Count != 2 {
		t.Errorf("after a restart the last clear is %+v, %v", c, ok)
	}
	if got := len(noticesOf(r)); got != 4 {
		t.Errorf("the stream holds %d NoticeRaised, want all 4 (BR-04)", got)
	}
}

// TC-1518
func TestAClearKeepsTheReadMarkAndTheDropGuard(t *testing.T) {
	ctx, now := context.Background(), time.Now().Unix()
	s, st := newTestServer(t)
	q := agedNotices(t, st, now, 0, 0, 0)
	_, _, epoch, _ := st.NoticesAfter(ctx, 0)
	st.mu.Lock()
	drop := st.aiDropLocked("p-1", aiPROpened, "acme/api#1", reviewerRoles[0])
	st.mu.Unlock()
	if len(drop) != 1 {
		t.Fatalf("the first drop raised %d notices, want 1", len(drop))
	}
	high := drop[0].Seq
	if _, err := st.ClearNotices(ctx, NoticeClear{Upto: high, From: now - clearDayS, Count: 4}, "ops@example.test"); err != nil {
		t.Fatal(err)
	}
	if _, h, _, _ := st.NoticesAfter(ctx, 0); h != high {
		t.Errorf("a clear moved the highest seq to %d, want %d: a read mark would go stale", h, high)
	}
	r, _ := http.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: noticeCookie(), Value: epoch + "." + strconvI(high)})
	if m, _, _ := s.noticeMark(r); m != high {
		t.Errorf("after a clear the read mark is %d, want %d", m, high)
	}
	st.mu.Lock()
	again := st.aiDropLocked("p-1", aiPROpened, "acme/api#1", reviewerRoles[0])
	st.mu.Unlock()
	if len(again) != 0 {
		t.Error("a cleared drop notice was raised again")
	}
	if q[0] >= high {
		t.Fatal("the fixture is out of order")
	}
	if got := sseName(NoticesCleared); got != "notice" {
		t.Errorf("sseName(NoticesCleared) = %q, want notice", got)
	}
}

// TC-1519
func TestTheClearFormIsParsed(t *testing.T) {
	now := time.Date(2026, 12, 25, 1, 0, 0, 0, pageZone) // still the 24th in UTC
	day := time.Date(2026, 12, 25, 0, 0, 0, 0, pageZone).Unix()
	for _, c := range []struct {
		form string
		want NoticeClear
		err  string
	}{
		{"mode=older&days=10&upto=9", NoticeClear{Until: now.Unix() - 10*clearDayS, Upto: 9}, ""},
		{"mode=date&side=before&date=2026-12-25&upto=9", NoticeClear{Until: day, Upto: 9}, ""},
		{"mode=date&side=since&date=2026-12-25&upto=9", NoticeClear{From: day, Upto: 9}, ""},
		{"mode=all&days=x&date=x&upto=9", NoticeClear{Upto: 9}, ""},
		{"mode=older&days=0&upto=9", NoticeClear{}, "Enter a number of days from 1 to 3650."},
		{"mode=older&days=3651&upto=9", NoticeClear{}, "Enter a number of days from 1 to 3650."},
		{"mode=older&days=&upto=9", NoticeClear{}, "Enter a number of days from 1 to 3650."},
		{"mode=date&side=before&date=1970-01-01&upto=9", NoticeClear{}, "Choose a date from 2000-01-01 to today."},
		{"mode=date&side=since&date=2026-12-26&upto=9", NoticeClear{}, "Choose a date from 2000-01-01 to today."},
		{"mode=date&side=since&date=&upto=9", NoticeClear{}, "Choose a date from 2000-01-01 to today."},
		{"mode=date&date=2026-12-01&upto=9", NoticeClear{}, "Choose Before or Since."},
		{"upto=9", NoticeClear{}, "Choose which notifications to clear."},
		{"mode=all", NoticeClear{}, "The form is incomplete. Close it and open it again."},
		{"mode=all&upto=-1", NoticeClear{}, "The form is incomplete. Close it and open it again."},
	} {
		q, _ := url.ParseQuery(c.form)
		got, err := parseNoticeClear(q.Get, now)
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if got != c.want || msg != c.err {
			t.Errorf("%s reads as %+v, %q; want %+v, %q", c.form, got, msg, c.want, c.err)
		}
	}
}

// TC-1520
func TestClearNoticesOverHTTP(t *testing.T) {
	s, st := newTestServer(t)
	q := agedNotices(t, st, time.Now().Unix(), 20, 11, 1)
	upto := strconvI(q[2])
	post := func(form string, cookies ...*http.Cookie) (int, string) {
		v, _ := url.ParseQuery(form)
		w := do(t, s, "POST", "/ui/notices/clear", v, cookies...)
		return w.Code, w.Body.String()
	}
	for _, c := range []struct {
		form string
		code int
		says string
	}{
		{"mode=older&days=0&expect=2&upto=" + upto, 422, "Enter a number of days"},
		{"mode=older&days=10&upto=" + upto, 422, "There is nothing to clear."},
		{"mode=older&days=10&expect=1&upto=" + upto, 409, `data-n="2"`},
		{"mode=all&expect=3&upto=" + upto + "&pad=" + strings.Repeat("x", 9000), 400, "The form could not be read."},
	} {
		if code, body := post(c.form, boCookies()...); code != c.code || !strings.Contains(body, c.says) {
			t.Errorf("%.60s answered %d without %q, want %d", c.form, code, c.says, c.code)
		}
	}
	ok := "mode=older&days=10&expect=2&upto=" + upto
	if code, _ := post(ok); code != 401 {
		t.Errorf("signed out answered %d, want 401", code)
	}
	ro := readOnlyTestServer(t)
	if w := do(t, ro, "POST", "/ui/notices/clear", url.Values{"mode": {"all"}}, ro.auth.cookie(testReadOnlyEmail)); w.Code != 403 {
		t.Errorf("a read-only account answered %d, want 403", w.Code)
	}
	if n := countType(st, NoticesCleared); n != 0 {
		t.Fatalf("the refusals wrote %d event(s)", n)
	}
	code, body := post(ok, boCookies()...)
	if code != 200 {
		t.Fatalf("the clear answered %d", code)
	}
	for _, want := range []string{"Cleared 2 notifications.", `data-view="notifications"`, "#bellSlot", "aged 1d", "Last cleared "} {
		if !strings.Contains(body, want) {
			t.Errorf("the answer lacks %q", want)
		}
	}
	if strings.Contains(body, "aged 20d") {
		t.Error("the answer still lists a cleared notice")
	}
}

// TC-1521
func TestTheCleanUpDialog(t *testing.T) {
	const button = `id="noticesClearBtn"`
	page := func(s *server, c ...*http.Cookie) string {
		return do(t, s, "GET", "/ui/bo/notifications", nil, c...).Body.String()
	}
	s, st := newTestServer(t)
	if b := page(s, boCookies()...); strings.Contains(b, button) || !strings.Contains(b, "No notifications yet.") {
		t.Error("a page that never had a notice offers a clean-up or lacks its first-use text")
	}
	q := agedNotices(t, st, time.Now().Unix(), 20, 1)
	if !strings.Contains(page(s, boCookies()...), button) {
		t.Error("the page has notices and no Clean up button")
	}
	ro := readOnlyTestServer(t)
	raiseN(t, ro.store, "p-1", NoticeIn{Kind: "unit:failure", Text: "x"})
	if strings.Contains(page(ro, ro.auth.cookie(testReadOnlyEmail)), button) {
		t.Error("a read-only account is offered the clean-up")
	}

	d := do(t, s, "GET", "/ui/notices/clear", nil, boCookies()...).Body.String()
	for _, want := range []string{`value="10"`, "1 of 2 notifications will be cleared. 1 stays.", "Clear 1 notification<", `name="upto" value="` + strconvI(q[1]) + `"`, `name="expect" value="1"`} {
		if !strings.Contains(d, want) {
			t.Errorf("the dialog lacks %q", want)
		}
	}
	tag := func(id string) string {
		i := strings.Index(d, `id="`+id+`"`)
		if i < 0 {
			t.Fatalf("the dialog has no %s", id)
		}
		return d[strings.LastIndex(d[:i], "<") : i+strings.Index(d[i:], ">")]
	}
	if f, c := tag("noticesClearForm"), tag("ncCount"); !strings.Contains(f, "hx-post") || strings.Contains(f, "hx-get") || strings.Contains(f, "hx-trigger") ||
		!strings.Contains(c, "hx-get") || strings.Contains(c, "hx-post") || strings.Contains(c, "change") {
		t.Errorf("one element must not both count and clear: %s / %s", f, c)
	}
	for query, want := range map[string]string{
		"mode=older&days=30": "No notification matches.",
		"mode=older&days=":   "Enter a number of days from 1 to 3650.",
		"mode=all":           "2 of 2 notifications will be cleared. None stay.",
	} {
		w := do(t, s, "GET", "/ui/notices/clear/count?upto="+strconvI(q[1])+"&"+query, nil, boCookies()...)
		if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, want) || !strings.Contains(b, `hx-swap-oob="true"`) || strings.Contains(b, `data-n="0"`) == (query == "mode=all") {
			t.Errorf("the count of %s answered %d %s, want %q", query, w.Code, b, want)
		}
	}

	if _, err := st.ClearNotices(context.Background(), NoticeClear{Upto: q[1], Count: 2}, "ops@example.test"); err != nil {
		t.Fatal(err)
	}
	b := page(s, boCookies()...)
	if strings.Contains(b, button) || !strings.Contains(b, "They were cleared.") || !strings.Contains(b, "by ops: 2 notifications.") {
		t.Error("the emptied page must say it was cleared and by whom, and offer no clean-up")
	}
}
