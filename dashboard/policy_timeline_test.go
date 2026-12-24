package main

import (
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// The deploy step, the timeline and the read-only stepper (docs/designs/policy-timeline-and-deploy.md).
// Every name, id, token and sha here is a fixture.

const hookToken = "deploy-token-sentinel-0123456789"

// fakeHook is the docs host's deploy hook: POST /deploy starts a build, GET /deploy/<id> reports it.
type fakeHook struct {
	mu       sync.Mutex
	srv      *httptest.Server
	posts    int
	gets     int
	postCode int      // when set, the POST answers this and no build starts
	states   []string // what successive GETs answer; the last one repeats
	sha      string
	auths    []string
}

func newFakeHook(t *testing.T, states ...string) *fakeHook {
	t.Helper()
	h := &fakeHook{states: states, sha: "abcdef1234567890abcdef1234567890abcdef12"}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.auths = append(h.auths, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "Bearer "+hookToken {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/deploy":
			h.posts++
			if h.postCode != 0 {
				http.Error(w, "x", h.postCode)
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"d-1","state":"running"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/deploy/d-1":
			i := h.gets
			if i >= len(h.states) {
				i = len(h.states) - 1
			}
			h.gets++
			_, _ = w.Write([]byte(`{"id":"d-1","sha":"` + h.sha + `","state":"` + h.states[i] + `","startedAt":1,"finishedAt":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(h.srv.Close)
	return h
}

// withHook switches the deploy step on against h.
func (w *psWorld) withHook(t *testing.T, h *fakeHook) {
	t.Helper()
	tf := filepath.Join(t.TempDir(), "deploy-token")
	if err := os.WriteFile(tf, []byte(hookToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GAOS_POLICY_SYNC_DEPLOY_URL", h.srv.URL+"/deploy")
	t.Setenv("GAOS_POLICY_SYNC_DEPLOY_TOKEN_FILE", tf)
	t.Setenv("GAOS_POLICY_SYNC_DEPLOY_ALLOW_PRIVATE", "1")
	op, om := psDeployPoll, psDeployMax
	psDeployPoll, psDeployMax = 5*time.Millisecond, 2*time.Second
	t.Cleanup(func() { psDeployPoll, psDeployMax = op, om })
}

func (w *psWorld) steps(t *testing.T) []TimelineStep {
	t.Helper()
	s, err := w.st.PolicyTimeline(t.Context(), "p-1", w.taskID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestPolicyDeployHappyPath: after both merges the worker triggers the hook with the bearer token,
// polls until ok, and only then closes the card DONE, noting the 7-character sha (TC-1169).
func TestPolicyDeployHappyPath(t *testing.T) {
	w := newPSWorld(t)
	h := newFakeHook(t, "running", "running", "succeeded")
	w.withHook(t, h)
	w.post(t, psEventBody)
	if !policySyncPass(t.Context(), w.st) {
		t.Fatal("no card was run")
	}
	if c := w.card(t); c.Status != StatusDone || c.BlockReason != "" {
		t.Fatalf("got %s %q, want DONE", c.Status, c.BlockReason)
	}
	if h.posts != 1 || h.gets != 3 {
		t.Errorf("the hook saw %d POST and %d GET, want 1 and 3", h.posts, h.gets)
	}
	text := w.eventText(t)
	for _, want := range []string{"deploy docs app dipicu", "deploy selesai (abcdef1)"} {
		if !strings.Contains(text, want) {
			t.Errorf("the events lack %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, hookToken) || strings.Contains(text, "abcdef12") {
		t.Errorf("a token or a long sha reached an event")
	}
}

// TestPolicyDeployUnsetKeepsTheOldBehaviour: without GAOS_POLICY_SYNC_DEPLOY_URL the card closes at
// the merge and no deploy step appears (TC-1170).
func TestPolicyDeployUnsetKeepsTheOldBehaviour(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	policySyncPass(t.Context(), w.st)
	if w.card(t).Status != StatusDone || strings.Contains(w.eventText(t), "deploy") {
		t.Errorf("an unset hook must leave the card done at the merge with no deploy step; got %s", w.card(t).Status)
	}
	for _, st := range w.steps(t) {
		if strings.HasPrefix(st.Kind, "deploy") {
			t.Errorf("an unexpected deploy step %+v", st)
		}
	}
}

// TestPolicyDeployFailures: a refused token, a build that reports failed and a config that is not
// allowed are permanent, FAILED with a closed code, and never print the token (TC-1171).
func TestPolicyDeployFailures(t *testing.T) {
	cases := []struct {
		name string
		prep func(t *testing.T, w *psWorld, h *fakeHook)
		code string
	}{
		{"401 on trigger", func(t *testing.T, w *psWorld, h *fakeHook) { h.postCode = 401 }, psBlockDeploy},
		{"403 on trigger", func(t *testing.T, w *psWorld, h *fakeHook) { h.postCode = 403 }, psBlockDeploy},
		{"build failed", func(t *testing.T, w *psWorld, h *fakeHook) { h.states = []string{"running", "failed"} }, psBlockDeploy},
		{"unknown state", func(t *testing.T, w *psWorld, h *fakeHook) { h.states = []string{"weird"} }, psBlockDeploy},
		{"wrong token", func(t *testing.T, w *psWorld, h *fakeHook) {
			tf := filepath.Join(t.TempDir(), "bad")
			_ = os.WriteFile(tf, []byte("not-the-token"), 0o600)
			t.Setenv("GAOS_POLICY_SYNC_DEPLOY_TOKEN_FILE", tf)
		}, psBlockDeploy},
		{"private host not allowed", func(t *testing.T, w *psWorld, h *fakeHook) {
			t.Setenv("GAOS_POLICY_SYNC_DEPLOY_ALLOW_PRIVATE", "")
		}, psBlockConfig},
		{"token file missing", func(t *testing.T, w *psWorld, h *fakeHook) {
			t.Setenv("GAOS_POLICY_SYNC_DEPLOY_TOKEN_FILE", filepath.Join(t.TempDir(), "absent"))
		}, psBlockConfig},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newPSWorld(t)
			h := newFakeHook(t, "ok")
			w.withHook(t, h)
			tc.prep(t, w, h)
			w.post(t, psEventBody)
			policySyncPass(t.Context(), w.st)
			c := w.card(t)
			if c.Status != StatusFailed || c.BlockReason != tc.code {
				t.Fatalf("got %s %q, want FAILED %s", c.Status, c.BlockReason, tc.code)
			}
			text := w.eventText(t)
			if strings.Contains(text, hookToken) || strings.Contains(text, "not-the-token") {
				t.Errorf("a token reached an event")
			}
			if !strings.Contains(text, "gagal ("+tc.code+")") {
				t.Errorf("the closed failure step is missing:\n%s", text)
			}
			if w.gh.merged() != 1 || w.gitea.merged() != 1 {
				t.Errorf("the merges stay merged; got %d and %d", w.gh.merged(), w.gitea.merged())
			}
		})
	}
}

// TestPolicyDeployTransientResumesOnlyTheDeploy: a 503 from the hook requeues the card; the re-run
// finds both repositories applied, opens no new PR and only repeats the deploy (TC-1172).
func TestPolicyDeployTransientResumesOnlyTheDeploy(t *testing.T) {
	w := newPSWorld(t)
	h := newFakeHook(t, "ok")
	w.withHook(t, h)
	h.postCode = 503
	w.post(t, psEventBody)
	policySyncPass(t.Context(), w.st)
	if c := w.card(t); c.Status != StatusReady || c.Retry != 1 {
		t.Fatalf("after a 503: %s retry %d, want READY 1", c.Status, c.Retry)
	}
	h.mu.Lock()
	h.postCode = 0
	h.mu.Unlock()
	policySyncPass(t.Context(), w.st)
	if w.card(t).Status != StatusDone {
		t.Fatalf("the resume must finish, got %s", w.card(t).Status)
	}
	if len(w.gh.prs) != 1 || len(w.gitea.prs) != 1 || h.posts != 2 {
		t.Errorf("prs %d/%d posts %d, want 1/1 and 2", len(w.gh.prs), len(w.gitea.prs), h.posts)
	}
}

// TestPolicyDeploySlowIsTransient: a build that is still running when the poll budget ends requeues
// the card instead of failing it (TC-1173).
func TestPolicyDeploySlowIsTransient(t *testing.T) {
	w := newPSWorld(t)
	h := newFakeHook(t, "running")
	w.withHook(t, h)
	psDeployMax = 60 * time.Millisecond
	w.post(t, psEventBody)
	policySyncPass(t.Context(), w.st)
	if c := w.card(t); c.Status != StatusReady || c.Retry != 1 {
		t.Fatalf("got %s retry %d, want READY 1", c.Status, c.Retry)
	}
}

var closedStep = regexp.MustCompile(`^(Masuk backlog|Diklaim worker|PR \S+ #\d+ dibuka|PR \S+ #\d+ ter-merge|PR \S+ sudah diterapkan|Deploy docs app dipicu|Deploy selesai|Selesai|Gagal|Status: [A-Z_]+)$`)

// TestPolicyTimelineOrderAndClosedVocabulary: a full run reads back as nine ordered steps, every label
// in the closed set, times that never go backwards, no verifier or note anywhere (TC-1174).
func TestPolicyTimelineOrderAndClosedVocabulary(t *testing.T) {
	w := newPSWorld(t)
	h := newFakeHook(t, "ok")
	w.withHook(t, h)
	w.post(t, psEventBody)
	policySyncPass(t.Context(), w.st)
	steps := w.steps(t)
	var kinds []string
	var prev int64
	for _, st := range steps {
		kinds = append(kinds, st.Kind)
		if !closedStep.MatchString(st.Label) {
			t.Errorf("label %q is outside the closed vocabulary", st.Label)
		}
		if st.At < prev || st.At == 0 {
			t.Errorf("step %q at %d after %d", st.Label, st.At, prev)
		}
		prev = st.At
		if st.Column == "" || st.Status == "" {
			t.Errorf("step %q lacks a column or a status", st.Label)
		}
	}
	want := "backlog,claimed,pr-opened,pr-merged,pr-opened,pr-merged,deploy-start,deploy-done,done"
	if got := strings.Join(kinds, ","); got != want {
		t.Fatalf("kinds %s, want %s", got, want)
	}
	b, _ := json.Marshal(steps)
	for _, leak := range []string{"Lead Sintetis", "dicek", "Editor B", hookToken} {
		if strings.Contains(string(b), leak) {
			t.Errorf("the timeline leaks %q", leak)
		}
	}
	if steps[0].Column != "backlog" || steps[len(steps)-1].Column != "done" || steps[len(steps)-1].Status != StatusDone {
		t.Errorf("first %+v last %+v", steps[0], steps[len(steps)-1])
	}
}

// TestPolicyTimelineDegradesForAnOldCard: a card whose events carry no closed step notes shows its
// status transitions, and an unknown card is ErrNotFound (TC-1175).
func TestPolicyTimelineDegradesForAnOldCard(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	w.st.mu.Lock()
	for _, to := range []string{StatusReady, StatusDispatched, StatusRunning, StatusReview, StatusDone} {
		w.st.moveTaskLocked(w.taskID, to, "policy-sync:"+strings.ToLower(to))
	}
	w.st.mu.Unlock()
	steps := w.steps(t)
	var labels []string
	for _, st := range steps {
		labels = append(labels, st.Label)
	}
	if got := strings.Join(labels, "|"); got != "Masuk backlog|Status: READY|Status: DISPATCHED|Status: RUNNING|Status: REVIEW|Status: DONE" {
		t.Errorf("got %s", got)
	}
	if m := milestonesOf(steps); m.DoneAt == 0 || m.DeployedAt != 0 {
		t.Errorf("milestones %+v", m)
	}
	if _, err := w.st.PolicyTimeline(t.Context(), "p-1", "nope"); err != ErrNotFound {
		t.Errorf("an unknown card: %v, want ErrNotFound", err)
	}
	if _, err := w.st.PolicyTimeline(t.Context(), "p-2", w.taskID); err != ErrNotFound {
		t.Errorf("another product's card: %v, want ErrNotFound", err)
	}
}

// TestPolicyEventsAnswerCarriesMilestones: the answers gain milestones, 0 before the work and set after
// it, and every older field keeps its name (TC-1176).
func TestPolicyEventsAnswerCarriesMilestones(t *testing.T) {
	w := newPSWorld(t)
	h := newFakeHook(t, "ok")
	w.withHook(t, h)
	w.post(t, psEventBody)
	rec := call(t, w.srv, "GET", "/v1/products/p-1/policy-events/GO-209:3", tokTasks, "")
	o := policyOut(t, rec.Body.String())
	if o.Milestones != (apiMilestones{}) {
		t.Errorf("before the work: %+v", o.Milestones)
	}
	policySyncPass(t.Context(), w.st)
	rec = call(t, w.srv, "GET", "/v1/products/p-1/policy-events/GO-209:3", tokTasks, "")
	o = policyOut(t, rec.Body.String())
	m := o.Milestones
	if m.MergedAt == 0 || m.DeployStartedAt == 0 || m.DeployedAt == 0 || m.DoneAt == 0 || m.DeployedAt < m.DeployStartedAt || m.DoneAt < m.DeployedAt {
		t.Errorf("after the work: %+v", m)
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(rec.Body.Bytes(), &raw)
	for _, k := range []string{"taskId", "created", "status", "column", "updatedAt", "viewUrl", "milestones"} {
		if _, ok := raw[k]; !ok {
			t.Errorf("the answer lost %q", k)
		}
	}
}

func (w *psWorld) roGet(t *testing.T, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	w.srv.routes().ServeHTTP(rec, req)
	return rec
}

func (w *psWorld) roToken(t *testing.T, kind, target string, exp time.Time) string {
	t.Helper()
	key, ok := w.srv.readonlyKey()
	if !ok {
		t.Fatal("no signing key")
	}
	tok, err := signROToken(key, roTokenPayload{ProductID: "p-1", Kind: kind, TargetID: target, Exp: exp.Unix()})
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// TestReadOnlyPolicyPageShowsTheStepper: the page of a policy card is server-rendered with the
// stepper, in the page's time, with a progress count, and carries no verifier name or note (TC-1177).
func TestReadOnlyPolicyPageShowsTheStepper(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	tok := w.roToken(t, "task", w.taskID, time.Now().Add(time.Hour))
	rec := w.roGet(t, "GET", "/ro/"+tok)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "Perjalanan tugas") || !strings.Contains(body, "Masuk backlog") || !strings.Contains(html.UnescapeString(body), "+07:00") {
		t.Fatalf("pending card page: %d %s", rec.Code, body)
	}
	if !strings.Contains(body, `<li class="tl-step" data-state="active"`) || !strings.Contains(body, `<li class="tl-step" data-state="expected"`) || !strings.Contains(body, "Langkah 1 dari 5") {
		t.Errorf("a pending card shows one done step, the active one and the muted ahead (1 of 5)")
	}
	if strings.Contains(body, "Lead Sintetis") || strings.Contains(body, "dicek") || strings.Contains(body, "Editor B") || strings.Contains(body, "ZgotmplZ") {
		t.Errorf("the page leaks a name or a note, or the template filtered a value")
	}
	if rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("the page must set no cookie and be no-store")
	}
	// after the work: terminal, no expected steps, 100 %
	policySyncPass(t.Context(), w.st)
	body = w.roGet(t, "GET", "/ro/"+tok).Body.String()
	if !strings.Contains(body, `data-terminal="1"`) || strings.Contains(body, `<li class="tl-step" data-state="expected"`) || !strings.Contains(body, "--p:100%") || !strings.Contains(body, "Total waktu") {
		t.Errorf("a done card is terminal, complete and shows its total time:\n%s", body)
	}
}

// TestReadOnlyTimelineRoute: the poll answers JSON for a policy card, GET only, with no cookie, and
// refuses another kind, a bad token and an expired one (TC-1178).
func TestReadOnlyTimelineRoute(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	tok := w.roToken(t, "task", w.taskID, time.Now().Add(time.Hour))
	rec := w.roGet(t, "GET", "/ro/"+tok+"/timeline")
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("poll: %d %s %v", rec.Code, rec.Header().Get("Content-Type"), rec.Header())
	}
	var tl roTimeline
	if err := json.Unmarshal(rec.Body.Bytes(), &tl); err != nil || tl.Done != 1 || tl.Total != 5 || tl.Terminal || tl.Status != StatusPending {
		t.Errorf("poll body %s (%v)", rec.Body, err)
	}
	for _, leak := range []string{"Lead Sintetis", "dicek", "Editor B"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("the poll leaks %q", leak)
		}
	}
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		if r := w.roGet(t, m, "/ro/"+tok+"/timeline"); r.Code != http.StatusMethodNotAllowed && r.Code != http.StatusNotFound {
			t.Errorf("%s answered %d, want 405", m, r.Code)
		}
	}
	if r := w.roGet(t, "GET", "/ro/"+tok+"x/timeline"); r.Code != 404 {
		t.Errorf("a tampered token answered %d", r.Code)
	}
	if r := w.roGet(t, "GET", "/ro/"+w.roToken(t, "task", w.taskID, time.Now().Add(-time.Hour))+"/timeline"); r.Code != 410 {
		t.Errorf("an expired token answered %d, want 410", r.Code)
	}
	if r := w.roGet(t, "GET", "/ro/"+w.roToken(t, "defect", w.taskID, time.Now().Add(time.Hour))+"/timeline"); r.Code != 404 {
		t.Errorf("a defect token answered %d, want 404", r.Code)
	}
	// a task card that is not a policy card has no timeline and its page has no stepper
	w.st.mu.Lock()
	w.st.tasks = append(w.st.tasks, TaskRecord{ID: "t-plain", DeskID: "p-1", Status: StatusPending, Title: "biasa"})
	w.st.mu.Unlock()
	plain := w.roToken(t, "task", "t-plain", time.Now().Add(time.Hour))
	if r := w.roGet(t, "GET", "/ro/"+plain+"/timeline"); r.Code != 404 {
		t.Errorf("a plain card answered %d, want 404", r.Code)
	}
	if r := w.roGet(t, "GET", "/ro/"+plain); r.Code == 200 && strings.Contains(r.Body.String(), "Perjalanan tugas") {
		t.Errorf("a plain card must not show the stepper")
	}
}

// TestReadOnlyStepperLayout: states, the expected steps, the progress figure and the escaping of a hostile
// label, for 0, 1 and many steps and for a failed card (TC-1179).
func TestReadOnlyStepperLayout(t *testing.T) {
	one := []TimelineStep{{At: 1000, Kind: "backlog", Label: "Masuk backlog", Status: StatusPending, Column: "backlog"}}
	tl := buildROTimeline(one, StatusPending)
	if tl.Done != 1 || tl.Total != 5 || tl.Percent != 20 || tl.Steps[1].State != "active" || tl.Steps[2].State != "expected" || tl.Terminal {
		t.Errorf("one step: %+v", tl)
	}
	if z := buildROTimeline(nil, StatusPending); z.Done != 0 || z.Percent != 0 || len(z.Steps) == 0 {
		t.Errorf("zero steps: %+v", z)
	}
	failed := []TimelineStep{
		{At: 1000, Kind: "backlog", Label: "Masuk backlog", Status: StatusPending, Column: "backlog"},
		{At: 1004, Kind: "failed", Label: "Gagal", Status: StatusFailed, Column: "done", Detail: psBlockDeploy},
	}
	f := buildROTimeline(failed, StatusFailed)
	if !f.Terminal || f.Steps[1].State != "failed" || f.Steps[1].Delta != "+4 dtk" || len(f.Steps) != 2 || f.Percent == 100 {
		t.Errorf("failed card: %+v", f)
	}
	// the outcome: running, done, failed, and cancelled, which is neither done nor failed
	for status, want := range map[string]string{StatusPending: roRun, StatusDone: roDone, StatusFailed: roFail, StatusCanceled: roStop} {
		if o := buildROTimeline(one, status); o.Outcome != want || o.Heading != "Perjalanan tugas" || o.Since != "masuk backlog" {
			t.Errorf("a %s card has outcome %q, heading %q, since %q; want %q", status, o.Outcome, o.Heading, o.Since, want)
		}
	}
	var fb strings.Builder
	if err := roPageTmpl.Execute(&fb, roViewData{Kind: "task", Title: "t", Timeline: &f}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<section class="tl" id="roTl" aria-labelledby="roTlH" data-terminal="1" data-state="failed">`, `data-s="fail">Gagal</span>`, "<title>✕ GAOS Read-Only"} {
		if !strings.Contains(fb.String(), want) {
			t.Errorf("a failed card's first paint lacks %q", want)
		}
	}
	c := buildROTimeline(one, StatusCanceled)
	var cb strings.Builder
	if err := roPageTmpl.Execute(&cb, roViewData{Kind: "task", Title: "t", Timeline: &c}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`data-terminal="1" data-state="">`, `data-s="stop">Dibatalkan</span>`, "<title>GAOS Read-Only"} {
		if !strings.Contains(cb.String(), want) {
			t.Errorf("a cancelled card's first paint lacks %q", want)
		}
	}
	if got := roDelta(125); got != "+2 mnt" {
		t.Errorf("roDelta(125) = %q", got)
	}
	hostile := []TimelineStep{
		{At: 1000, Kind: "backlog", Label: "Masuk backlog", Status: StatusPending, Column: "backlog"},
		{At: 1002, Kind: "pr-opened", Label: "PR <img src=x onerror=alert(1)>/" + strings.Repeat("r", 100) + " #1 dibuka", Status: StatusRunning, Column: "working"},
	}
	var sb strings.Builder
	h := buildROTimeline(hostile, StatusRunning)
	if err := roPageTmpl.Execute(&sb, roViewData{Kind: "task", Title: "t", Timeline: &h}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sb.String(), "<img src=x") || !strings.Contains(sb.String(), "&lt;img") {
		t.Errorf("a label must be escaped")
	}
}
