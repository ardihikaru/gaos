package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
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
	if got := len(noticesOf(r)); got != 2 {
		t.Errorf("the stream holds %d NoticeRaised, want the 2 that were not cleared (D-175)", got)
	}
}

// TC-1518
func TestAClearKeepsTheReadMark(t *testing.T) {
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
	if len(again) != 1 {
		t.Error("a deleted drop notice still stops the same line")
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
		{"upto=9", NoticeClear{}, "Choose which notifications to delete."},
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
		{"mode=older&days=10&upto=" + upto, 422, "There is nothing to delete."},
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
	for _, want := range []string{"Deleted 2 notifications.", `data-view="notifications"`, "#bellSlot", "aged 1d", "Last clean-up "} {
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
	for _, want := range []string{`value="10"`, "1 of 2 notifications will be deleted. 1 stays.", "Delete 1 notification<", `name="upto" value="` + strconvI(q[1]) + `"`, `name="expect" value="1"`} {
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
		"mode=all":           "2 of 2 notifications will be deleted. None stay.",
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
	if strings.Contains(b, button) || !strings.Contains(b, "They were deleted.") || !strings.Contains(b, "by ops: 2 notifications deleted.") {
		t.Error("the emptied page must say it was cleared and by whom, and offer no clean-up")
	}
}

// seqsOf is the seqs of the stream's events, of all types or of one.
func seqsOf(st *MemStore, only EventType) (out []int) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	for _, e := range st.events {
		if only == "" || e.Type == only {
			out = append(out, e.Seq)
		}
	}
	return out
}

// TC-1524
func TestAClearDeletesTheNotices(t *testing.T) {
	ctx, now := context.Background(), time.Now().Unix()
	_, st := newTestServer(t)
	q := agedNotices(t, st, now, 20, 15, 5, 1)
	st.mu.Lock()
	sw := st.raiseLocked(aiNoticeSubject, NoticeIn{Kind: noticeAISwitch, Text: "off by ops"})
	pol := st.raiseLocked("p-1", NoticeIn{Kind: kindPolicyProposal, Text: "Policy proposal accepted"})
	st.log(&st.desks[0], "a line of its own", KindInfo)
	st.mu.Unlock()
	desk := st.desks[0].ID
	raiseN(t, st, desk, NoticeIn{Kind: "unit:failure", Text: "carries nothing"})
	if ns := noticesOf(st); len(ns[len(ns)-1].Payload.Logs) != 0 {
		t.Error("a notice took a desk's log lines, and they would be deleted with it")
	}
	st.mu.Lock()
	st.events[len(st.events)-1].Payload.Logs = []LogLine{{}} // one written before v0.132.0
	old := st.events[len(st.events)-1].Seq
	if e := st.emit(TaskLabeled, desk, "the next event", KindInfo, EventPayload{}); len(e.Payload.Logs) != 1 {
		t.Error("the desk's log line is not on its next event")
	}
	st.mu.Unlock()
	top := old
	before := seqsOf(st, "")

	// The last ten days first, then everything: the second clear reaches less far.
	r, err := st.ClearNotices(ctx, NoticeClear{From: now - 10*clearDayS, Upto: top, Count: 5}, "ops@example.test")
	if want := []SeqRange{{q[2], q[3]}}; err != nil || !reflect.DeepEqual(r.NoticeDeletes, want) {
		t.Fatalf("the first clear deletes %v, %v; want %v", r.NoticeDeletes, err, want)
	}
	if r, err = st.ClearNotices(ctx, NoticeClear{Upto: top, Count: 2}, "ops@example.test"); err != nil || !reflect.DeepEqual(r.NoticeDeletes, []SeqRange{{q[0], q[1]}}) {
		t.Fatalf("the second clear deletes %v, %v; want %v", r.NoticeDeletes, err, []SeqRange{{q[0], q[1]}})
	}
	if got, want := seqsOf(st, NoticeRaised), []int{sw.Seq, pol.Seq, old}; !reflect.DeepEqual(got, want) {
		t.Errorf("the stream keeps the notices %v, want the records %v", got, want)
	}
	if got := listed(t, st); got != "" {
		t.Errorf("the page still lists %q", got)
	}
	var want []int
	for _, n := range before {
		if n < q[0] || n > q[3] {
			want = append(want, n)
		}
	}
	all := seqsOf(st, "")
	if got := all[:len(all)-2]; !reflect.DeepEqual(got, want) {
		t.Errorf("the other events are %v, want %v", got, want)
	}
	if _, h, _, _ := st.NoticesAfter(ctx, 0); h != top {
		t.Errorf("the highest seq is %d after two clears, want %d: a read mark would go stale", h, top)
	}
	raiseN(t, st, "p-1", NoticeIn{Kind: "unit:failure", Text: "new"})
	if now := seqsOf(st, ""); now[len(now)-1] != all[len(all)-1]+1 {
		t.Errorf("the next notice is %d, want a number never used", now[len(now)-1])
	}
	if got := listed(t, st); got != "new" {
		t.Errorf("the page lists %q, want the new one", got)
	}
	if _, err := st.Replay(ctx, q[1]); !errors.Is(err, ErrNotFound) {
		t.Errorf("a replay to a deleted notice answered %v, want not found", err)
	}
	st.mu.RLock()
	idx := st.timingIdx
	st.mu.RUnlock()
	for task := range idx {
		st.mu.RLock()
		for _, e := range st.taskEventsLocked(task) {
			if e.Type == NoticeRaised || e.Type == NoticesCleared {
				t.Errorf("the timing of %s reads event %d, a %s: the index points beside its events", task, e.Seq, e.Type)
			}
		}
		st.mu.RUnlock()
	}
}

// TC-1525
func TestTheDatabaseDeletesWhatAClearNames(t *testing.T) {
	ctx := context.Background()
	type stmt struct {
		Command string         `json:"command"`
		Params  map[string]any `json:"params"`
	}
	var mu sync.Mutex
	var sent []stmt
	refuse := false
	s, ms, _ := arcadeOver(t, func(w http.ResponseWriter, r *http.Request) {
		var b stmt
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &b)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/begin/"):
			w.Header().Set("arcadedb-session-id", "AS-fake")
			w.WriteHeader(http.StatusNoContent)
			sent = append(sent, stmt{Command: "begin"})
		case strings.HasPrefix(r.URL.Path, "/api/v1/commit/"):
			w.WriteHeader(http.StatusNoContent)
			sent = append(sent, stmt{Command: "commit"})
		case strings.HasPrefix(r.URL.Path, "/api/v1/rollback/"):
			w.WriteHeader(http.StatusNoContent)
		case refuse && strings.HasPrefix(b.Command, "DELETE"):
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":"refused"}`)
		default:
			if strings.HasPrefix(b.Command, "DELETE") || strings.HasPrefix(b.Command, "INSERT INTO Event") {
				sent = append(sent, b)
			}
			io.WriteString(w, `{"result":[]}`)
		}
	})
	take := func() (out []string) {
		mu.Lock()
		defer mu.Unlock()
		for _, x := range sent {
			line := strings.Fields(x.Command)[0]
			if line == "DELETE" {
				if want := "DELETE FROM Event WHERE tenantId = :t AND type = 'NoticeRaised' AND seq >= :a AND seq <= :b"; x.Command != want || x.Params["t"] != "t-writes" {
					t.Errorf("the delete is %q for tenant %v", x.Command, x.Params["t"])
				}
				line += fmt.Sprintf(" %v-%v", x.Params["a"], x.Params["b"])
			}
			out = append(out, line)
		}
		sent = nil
		return out
	}
	q := agedNotices(t, ms, time.Now().Unix(), 20, 15)
	ms.mu.Lock()
	ms.raiseLocked(aiNoticeSubject, NoticeIn{Kind: noticeAISwitch, Text: "off by ops"})
	ms.mu.Unlock()
	q = append(q, agedNotices(t, ms, time.Now().Unix(), 12)...)
	if _, err := s.ClearNotices(ctx, NoticeClear{Upto: q[2], Count: 4}, "ops@example.test"); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("[begin INSERT DELETE %d-%d DELETE %d-%d commit]", q[0], q[1], q[2], q[2])
	if got := fmt.Sprint(take()); got != want {
		t.Errorf("a clear sent %s, want %s: one transaction, and no range over a record", got, want)
	}

	// A write that waits: nothing is deleted, in memory either, and nobody is told so.
	q = agedNotices(t, ms, time.Now().Unix(), 3)
	s.waiting = []waitingWrite{{at: time.Now()}}
	if _, err := s.ClearNotices(ctx, NoticeClear{Upto: q[0], Count: 1}, "ops@example.test"); !errors.Is(err, errWaiting) || listed(t, ms) != "3d" {
		t.Errorf("a clear during an outage answered %v and lists %q, want a refusal that changes nothing", err, listed(t, ms))
	}
	s.waiting = nil

	// The boot: a clear of v0.131.0 left its notices in the database.
	ms.mu.Lock()
	ms.emit(NoticesCleared, noticeSubject, "Notifications cleared: 1", KindInfo, EventPayload{Actor: "ops", Cleared: &NoticeClear{Upto: q[0], Count: 1}})
	ms.mu.Unlock()
	take()
	again := restartFrom(t, ms)
	s.purgeCleared(ctx)
	if got, want := fmt.Sprint(take()), fmt.Sprintf("[begin DELETE %d-%d commit]", q[0], q[0]); got != want {
		t.Errorf("the boot sent %s, want %s", got, want)
	}
	if s.purgeCleared(ctx); len(take()) != 0 {
		t.Error("a boot with nothing to delete wrote to the database")
	}
	refuse, s.proj = true, again
	if s.purgeCleared(ctx); listed(t, again) != "" || strings.Contains(fmt.Sprint(take()), "commit") {
		t.Error("a refused delete at boot was committed, or shows the cleared notices")
	}
}
