package main

import (
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The Re-sync of a pull-request row (D-124, docs/designs/pr-resync-and-drawer.md §2.2). Names are
// invented (D-085).

type resyncEnv struct {
	srv    *server
	st     *MemStore
	gh     *fakeGHRead
	p      *fixPRPoller
	bodies *[]string
}

const resyncForm = "Sumber task:\n\n- [x] Task manager\n\nKode (jika dari task manager): **%s**\n\nCross-repo checklist:\n%s\n"

// newResyncEnv is product p-1 following loop/laundry-api, listed for the PR template, three review
// rows, a fake forge, a poller over both, and the signed-in test account on the auto-fix admin list.
func newResyncEnv(t *testing.T) *resyncEnv {
	t.Helper()
	srv, _ := newTestServer(t)
	st := bundleStore(t, "loop/laundry-api#1", "loop/laundry-api#2", "loop/laundry-api#3")
	st.mu.Lock()
	m := st.masterPtr("p-1")
	m.Repos = append(m.Repos, "loop/laundry-api")
	st.mu.Unlock()
	t.Setenv("GAOS_PR_TEMPLATE_PRODUCTS", "p-1")
	admins := filepath.Join(t.TempDir(), "admins")
	if err := os.WriteFile(admins, []byte(testEmail+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", admins)
	gh := &fakeGHRead{state: map[int]string{}, body: map[int]string{}}
	hs := httptest.NewServer(gh)
	t.Cleanup(hs.Close)
	p := newFixPRPoller(st, &ghClient{token: "ghp_" + strings.Repeat("a", 30), base: hs.URL, hc: hs.Client(), logf: func(string, ...any) {}})
	p.logf = func(string, ...any) {}
	var bodies []string
	p.alert = prAlerter{post: recordPoster{&bodies}}
	srv.store, srv.prResync = st, p
	return &resyncEnv{srv: srv, st: st, gh: gh, p: p, bodies: &bodies}
}

// alerted makes a row as the missing-code alert leaves it: seen, alerted, no code, no bundle.
func (e *resyncEnv) alerted(t *testing.T, ref, state string, opened time.Time) string {
	t.Helper()
	k := keyOf(ref)
	e.st.mu.Lock()
	r := e.st.pullRequests[k]
	r.State, r.OpenedAt, r.Alerted, r.TemplateSeen = state, opened.Unix(), alertNoTaskCode, true
	e.st.pullRequests[k] = r
	e.st.mu.Unlock()
	return k
}

func (e *resyncEnv) post(t *testing.T, key string) (int, string, string) {
	t.Helper()
	rec := do(t, e.srv, "POST", "/products/p-1/prs/resync", url.Values{"key": {key}}, boCookies()...)
	return rec.Code, rec.Body.String(), rec.Header().Get("HX-Trigger")
}

func (e *resyncEnv) hits() int {
	e.gh.mu.Lock()
	defer e.gh.mu.Unlock()
	return e.gh.hits
}

// TC-1044
func TestResyncOfAMergedRowRecordsOnlyItsCode(t *testing.T) {
	e := newResyncEnv(t)
	k := e.alerted(t, "loop/laundry-api#1", PRStateMerged, time.Now().Add(-48*time.Hour))
	e.st.mu.Lock()
	before := e.st.pullRequests[k].CheckedAt
	sib := e.st.pullRequests[keyOf("loop/laundry-api#2")]
	sib.State = PRStateMerged
	e.st.pullRequests[keyOf("loop/laundry-api#2")] = sib
	e.st.mu.Unlock()
	e.gh.state[1] = "merged"
	e.gh.body[1] = strings.Replace(resyncForm, "%s", "SHOP-FEATURE-00042", 1)
	e.gh.body[1] = strings.Replace(e.gh.body[1], "%s", "- https://github.com/loop/laundry-api/pull/2", 1)

	code, body, trig := e.post(t, k)
	if code != 200 || trig != "prs-changed" {
		t.Fatalf("a re-sync of a merged row answered %d with HX-Trigger %q, want 200 and prs-changed: %s", code, trig, body)
	}
	if !strings.Contains(body, "Task code found: SHOP-FEATURE-00042.") {
		t.Fatalf("the toast does not name the code found: %s", body)
	}
	row, _ := rowOf(t, e.st, k)
	if row.TaskCode != "SHOP-FEATURE-00042" || row.BundleKey != "task:SHOP-FEATURE-00042" {
		t.Fatalf("the merged row was not keyed to its task: code %q, bundle %q", row.TaskCode, row.BundleKey)
	}
	if row.State != PRStateMerged || row.CheckedAt != before {
		t.Fatalf("a merged row's state or check time moved: state %q, checked %d (was %d)", row.State, row.CheckedAt, before)
	}
	if s, _ := rowOf(t, e.st, keyOf("loop/laundry-api#2")); s.BundleKey != "" {
		t.Fatalf("a merged row's re-sync pulled in the row its body links: %q", s.BundleKey)
	}
	if e.hits() != 1 || len(*e.bodies) != 0 {
		t.Fatalf("the re-sync made %d forge read(s) and posted %d comment(s), want one and none", e.hits(), len(*e.bodies))
	}
	// The page now shows the code, not the chip, and offers no Re-sync for the row.
	page := prSection(do(t, e.srv, "GET", "/ui/bo/prs?state=merged", nil, boCookies()...).Body.String())
	if strings.Contains(page, "no task code</span>") || strings.Contains(page, "/prs/resync") {
		t.Fatal("after the re-sync the row still shows the chip or the Re-sync button")
	}
}

// TC-1045
func TestResyncOfAnOpenRowIsAPollRead(t *testing.T) {
	e := newResyncEnv(t)
	trBind(t, e.st)
	e.p.tracker = trTestLink(t, e.st, trFlowFake())
	k := e.alerted(t, "loop/laundry-api#1", PRStateOpen, time.Now().Add(-time.Hour))
	e.gh.state[1] = "ready"
	e.gh.body[1] = strings.Replace(strings.Replace(resyncForm, "%s", trCodeMissing, 1), "%s", "", 1)

	if code, body, _ := e.post(t, k); code != 200 || !strings.Contains(body, "Task code found: "+trCodeMissing+".") {
		t.Fatalf("a re-sync of an open row answered %d: %s", code, body)
	}
	row, _ := rowOf(t, e.st, k)
	if row.CheckedAt == 0 || row.State != PRStateOpen || row.TaskCode != trCodeMissing {
		t.Fatalf("an open row was not recorded as a poll would: checked %d, state %q, code %q", row.CheckedAt, row.State, row.TaskCode)
	}
	if len(*e.bodies) != 1 || !strings.Contains((*e.bodies)[0], trCodeMissing+" is not an open task") {
		t.Fatalf("an open row naming an unknown code got %d comment(s), want the one unknown-code comment: %v", len(*e.bodies), *e.bodies)
	}

	// While a poll reads the row, a re-sync reads nothing.
	k2 := e.alerted(t, "loop/laundry-api#2", PRStateOpen, time.Now().Add(-time.Hour))
	e.p.mu.Lock()
	e.p.takeRowLocked("row:" + k2)
	e.p.mu.Unlock()
	hits := e.hits()
	if code, body, _ := e.post(t, k2); code != 409 || !strings.Contains(body, "GAOS is reading this pull request right now") || e.hits() != hits {
		t.Fatalf("a re-sync of a row a poll holds answered %d and read %d time(s): %s", code, e.hits()-hits, body)
	}
	e.p.releaseRow("row:" + k2)

	// An open row the poller no longer reads (past 90 days) records its code only.
	k3 := e.alerted(t, "loop/laundry-api#3", PRStateOpen, time.Now().Add(-100*24*time.Hour))
	e.gh.state[3] = "ready"
	e.gh.body[3] = strings.Replace(strings.Replace(resyncForm, "%s", "SHOP-FEATURE-00043", 1), "%s", "", 1)
	n := len(*e.bodies)
	if code, body, _ := e.post(t, k3); code != 200 {
		t.Fatalf("a re-sync of a 100-day-old open row answered %d: %s", code, body)
	}
	if r3, _ := rowOf(t, e.st, k3); r3.TaskCode != "SHOP-FEATURE-00043" || r3.CheckedAt != 0 || len(*e.bodies) != n {
		t.Fatalf("a row past 90 days was recorded as a poll: code %q, checked %d, %d new comment(s)", r3.TaskCode, r3.CheckedAt, len(*e.bodies)-n)
	}
}

// TC-1046
func TestResyncRefusesWithoutAReason(t *testing.T) {
	e := newResyncEnv(t)
	k := e.alerted(t, "loop/laundry-api#1", PRStateMerged, time.Now().Add(-48*time.Hour))
	e.gh.state[1] = "merged"
	e.gh.body[1] = strings.Replace(strings.Replace(resyncForm, "%s", "", 1), "%s", "", 1)
	want := func(name string, code int, text string) {
		t.Helper()
		got, body, _ := e.post(t, k)
		if got != code || (text != "" && !strings.Contains(body, text)) {
			t.Fatalf("%s: answered %d, want %d with %q: %s", name, got, code, text, body)
		}
		if got >= 500 {
			t.Fatalf("%s: a 5xx toast is never shown (htmx swaps only 2xx-4xx)", name)
		}
	}

	if rec := do(t, e.srv, "POST", "/products/p-1/prs/resync", url.Values{"key": {k}}); rec.Code != 401 {
		t.Fatalf("no session: answered %d, want 401", rec.Code)
	}
	admins := os.Getenv("GAOS_AUTOFIX_ADMINS")
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	want("not an admin", 403, "Only accounts on the auto-fix admin list can re-sync a pull request.")
	t.Setenv("GAOS_AUTOFIX_ADMINS", admins)

	if rec := do(t, e.srv, "POST", "/products/p-1/prs/resync", url.Values{"key": {"p-1/loop/laundry-api#404"}}, boCookies()...); rec.Code != 404 || !strings.Contains(rec.Body.String(), "No such pull request.") {
		t.Fatalf("an unknown key: answered %d: %s", rec.Code, rec.Body)
	}
	t.Setenv("GAOS_PR_TEMPLATE_PRODUCTS", "p-2")
	want("not template-listed", 422, "This product does not read the pull-request template")
	t.Setenv("GAOS_PR_TEMPLATE_PRODUCTS", "p-1")

	p := e.srv.prResync
	e.srv.prResync = nil
	want("no poller", 422, "Reading pull requests from the forge is not configured.")
	nf := newFixPRPoller(e.st, nil)
	e.srv.prResync = nf
	want("a poller with no forge", 422, "Reading pull requests from the forge is not configured.")
	e.srv.prResync = p

	e.st.mu.Lock()
	m := e.st.masterPtr("p-1")
	repos := m.Repos
	m.Repos = nil
	e.st.mu.Unlock()
	want("an unfollowed repository", 422, "GAOS no longer follows this repository for this product.")
	e.st.mu.Lock()
	e.st.masterPtr("p-1").Repos = repos
	e.st.mu.Unlock()

	e.gh.mu.Lock()
	e.gh.limit = true
	e.gh.mu.Unlock()
	want("a forge error", 424, "The forge could not be read; try again in a minute.")
	if _, body, _ := e.post(t, k); strings.Contains(body, "403") || strings.Contains(body, "rate") {
		t.Fatalf("a forge error's text reached the page: %s", body)
	}
	e.gh.mu.Lock()
	e.gh.limit = false
	e.gh.mu.Unlock()

	// The rate: a busy refusal spends nothing; ten reads a minute, the eleventh refused.
	e.p.mu.Lock()
	e.p.resyncs = nil
	e.p.takeRowLocked("row:" + k)
	e.p.mu.Unlock()
	want("busy", 409, "GAOS is reading this pull request right now.")
	e.p.releaseRow("row:" + k)
	for i := 0; i < resyncPerMinute; i++ {
		want("a re-sync within the rate", 200, "The pull request still names no task code.")
	}
	hits := e.hits()
	want("the eleventh re-sync in a minute", 429, "Too many re-syncs in the last minute.")
	if e.hits() != hits {
		t.Fatal("a re-sync over the rate read the forge")
	}

	// A row that names a code is not re-synced.
	e.st.mu.Lock()
	r := e.st.pullRequests[k]
	r.TaskCode, r.BundleKey = "SHOP-FEATURE-00044", "task:SHOP-FEATURE-00044"
	e.st.pullRequests[k] = r
	e.st.mu.Unlock()
	want("a row with a code", 409, "This pull request already names a task code.")

	// Replay: refused before any forge read.
	evs, _ := e.st.Events(context.Background())
	if len(evs) == 0 {
		t.Fatal("fixture: no event to replay to")
	}
	if _, err := e.st.Replay(context.Background(), evs[0].Seq); err != nil {
		t.Fatal(err)
	}
	hits = e.hits()
	want("replay", 409, "This view is a replay; nothing is written.")
	if e.hits() != hits {
		t.Fatal("a re-sync in replay read the forge")
	}
}
