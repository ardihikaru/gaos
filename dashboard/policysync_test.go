package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// The policy-sync worker (policysync.go) against in-memory forges. Every name, id and token here is
// a fixture; no network is touched.

// fakeRepo is a forge in memory: a main branch, other branches, pull requests. fail lets a test break
// one operation (by name, the nth time it is called).
type fakeRepo struct {
	mu       sync.Mutex
	label    string
	branches map[string]map[string]string
	prs      []*fakePR
	calls    map[string]int
	fail     func(op string, n int) error
}

type fakePR struct {
	psPR
	head   string
	state  string // open, merged, closed
	title  string
	author string
}

func newFakeRepo(label string, files map[string]string) *fakeRepo {
	m := map[string]string{}
	for k, v := range files {
		m[k] = v
	}
	return &fakeRepo{label: label, branches: map[string]map[string]string{"main": m}, calls: map[string]int{}}
}

func (f *fakeRepo) hit(op string) error {
	f.calls[op]++
	if f.fail != nil {
		return f.fail(op, f.calls[op])
	}
	return nil
}

func (f *fakeRepo) Label() string { return f.label }
func (f *fakeRepo) BranchHead(_ context.Context, b string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.hit("head"); err != nil {
		return "", err
	}
	return "sha-" + b, nil
}
func (f *fakeRepo) ReadFile(_ context.Context, ref, p string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.hit("read"); err != nil {
		return "", false, err
	}
	v, ok := f.branches[ref][p]
	return v, ok, nil
}
func (f *fakeRepo) BranchExists(_ context.Context, b string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.branches[b]
	return ok, f.hit("exists")
}
func (f *fakeRepo) CreateBranch(_ context.Context, b, from, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.hit("branch"); err != nil {
		return err
	}
	c := map[string]string{}
	for k, v := range f.branches[from] {
		c[k] = v
	}
	f.branches[b] = c
	return nil
}
func (f *fakeRepo) WriteFile(_ context.Context, b, p, content, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.hit("write"); err != nil {
		return err
	}
	f.branches[b][p] = content
	return nil
}
func (f *fakeRepo) OpenPR(_ context.Context, head string) (psPR, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.hit("findpr"); err != nil {
		return psPR{}, false, err
	}
	for _, p := range f.prs {
		if p.head == head && p.state == "open" {
			return p.psPR, true, nil
		}
	}
	return psPR{}, false, nil
}
func (f *fakeRepo) CreatePR(_ context.Context, title, _, head, _ string) (psPR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.hit("createpr"); err != nil {
		return psPR{}, err
	}
	n := len(f.prs) + 1
	p := &fakePR{psPR: psPR{Number: n, URL: "https://forge.example.test/" + f.label + "/pulls/" + string(rune('0'+n))}, head: head, state: "open", title: title}
	f.prs = append(f.prs, p)
	return p.psPR, nil
}
func (f *fakeRepo) ClosePR(_ context.Context, n int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.hit("closepr"); err != nil {
		return err
	}
	f.prs[n-1].state = "closed"
	return nil
}
func (f *fakeRepo) MergePR(_ context.Context, n int, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.hit("merge"); err != nil {
		return err
	}
	p := f.prs[n-1]
	for k, v := range f.branches[p.head] {
		f.branches["main"][k] = v
	}
	p.state = "merged"
	return nil
}
func (f *fakeRepo) DeleteBranch(_ context.Context, b string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.branches, b)
	return f.hit("delbranch")
}
func (f *fakeRepo) merged() int {
	n := 0
	for _, p := range f.prs {
		if p.state == "merged" {
			n++
		}
	}
	return n
}

func psPolicyFiles() map[string]string {
	return map[string]string{"policies/index.json": psFixtureIndex, "policies/200-general-go.md": psFixtureMD, "policies/README.md": psFixtureReadme}
}
func psDocsFiles() map[string]string {
	return map[string]string{docsCatalogPath: psFixtureIndex, "docs/kebijakan-golang/konvensi-umum-go.html": psFixturePage, docsIkhtisarPath: psFixtureIkhtisar}
}

const psEventBody = `{"externalId":"GO-209:3","policyId":"GO-209","violationSeverity":"high",` +
	`"verifiers":[{"displayName":"Lead Sintetis","role":"Lead","verifiedAtWib":"2026-12-17 10:00 WIB","note":"dicek"}],` +
	`"editedBy":{"displayName":"Editor B","role":"Head"},"editedAtWib":"2026-12-17 14:00 WIB"}`

// psWorld is a server, its store, two fake forges and the worker's environment switched on.
type psWorld struct {
	srv       *server
	st        *MemStore
	gh, gitea *fakeRepo
	token     string
	taskID    string
	productID string
	opened    int
}

func newPSWorld(t *testing.T) *psWorld {
	t.Helper()
	srv, st, _ := tasksFixture(t, openPR())
	w := &psWorld{srv: srv, st: st, productID: "p-1", token: "gitea-token-sentinel-0123456789"}
	w.gh = newFakeRepo("org/golang-coding-policy", psPolicyFiles())
	w.gitea = newFakeRepo("ardy/docs-portal", psDocsFiles())
	dir := t.TempDir()
	tf := filepath.Join(dir, "gitea-token")
	if err := os.WriteFile(tf, []byte(w.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GAOS_API_AUTORUN_PRODUCTS", "p-1")
	t.Setenv("GAOS_API_AUTORUN_DAILY", "50")
	t.Setenv("GAOS_POLICY_SYNC_GITHUB_REPO", "org/golang-coding-policy")
	t.Setenv("GAOS_POLICY_SYNC_GITEA_URL", "https://git.example.test/gitea")
	t.Setenv("GAOS_POLICY_SYNC_GITEA_REPO", "ardy/docs-portal")
	t.Setenv("GAOS_POLICY_SYNC_GITEA_TOKEN_FILE", tf)
	t.Setenv("GAOS_GITHUB_WRITE_TOKEN_FILE", tf)
	old := psOpenRepos
	psOpenRepos = func(psConfig) (psRepo, psRepo, error) { return w.gh, w.gitea, nil }
	oldB := psBackoff
	psBackoff = []int64{0, 0}
	t.Cleanup(func() { psOpenRepos, psBackoff = old, oldB })
	return w
}

// post sends a policy event and returns the card id.
func (w *psWorld) post(t *testing.T, body string) string {
	t.Helper()
	rec := call(t, w.srv, "POST", "/v1/products/p-1/policy-events", tokTasks, body)
	if rec.Code != 201 && rec.Code != 200 {
		t.Fatalf("the event answered %d %s", rec.Code, rec.Body)
	}
	w.taskID = policyOut(t, rec.Body.String()).TaskID
	return w.taskID
}

func (w *psWorld) card(t *testing.T) TaskRecord {
	t.Helper()
	c := w.st.taskByID(w.taskID)
	if c == nil {
		t.Fatal("no card")
	}
	return *c
}

func (st *MemStore) taskByID(id string) *TaskRecord {
	st.mu.RLock()
	defer st.mu.RUnlock()
	for i := range st.tasks {
		if st.tasks[i].ID == id {
			c := st.tasks[i].Clone()
			return &c
		}
	}
	return nil
}

func (w *psWorld) eventText(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	w.st.mu.RLock()
	defer w.st.mu.RUnlock()
	for _, e := range w.st.events {
		b.WriteString(e.Text + "\n" + e.Payload.Reason + "\n")
	}
	return b.String()
}

// TestPolicyEventStoresTheDeltaAndSetsAutoDispatch: the body's new verifier fields are kept on the
// card, the card is autoDispatch, and the answer keeps its shape (TC-1155).
func TestPolicyEventStoresTheDeltaAndSetsAutoDispatch(t *testing.T) {
	w := newPSWorld(t)
	id := w.post(t, psEventBody)
	c := w.card(t)
	if !c.AutoDispatch || c.Status != StatusPending || c.Story != "" {
		t.Errorf("the card must be pending, autoDispatch, with no Story (the board lane), got %+v", c)
	}
	d, err := parsePSDelta(c.PolicyDelta)
	if err != nil || d.PolicyID != "GO-209" || d.Severity != "high" || len(d.Verifiers) != 1 ||
		d.Verifiers[0].VerifiedAtWIB != "2026-12-17 10:00 WIB" || d.Verifiers[0].Note != "dicek" {
		t.Errorf("the delta did not round-trip: %+v %v", d, err)
	}
	for _, bad := range []string{
		strings.Replace(psEventBody, `"note":"dicek"`, `"note":"`+strings.Repeat("x", 301)+`"`, 1),
		strings.Replace(psEventBody, `"verifiedAtWib":"2026-12-17 10:00 WIB"`, `"verifiedAtWib":"`+strings.Repeat("x", 41)+`"`, 1),
		strings.Replace(psEventBody, `"note":"dicek"`, `"note":"a\nb"`, 1),
	} {
		if rec := call(t, w.srv, "POST", "/v1/products/p-1/policy-events", tokTasks, strings.Replace(bad, "GO-209:3", "GO-209:7", 1)); rec.Code != 422 {
			t.Errorf("an invalid verifier answered %d %s, want 422", rec.Code, rec.Body)
		}
	}
	// the read-only page shows the card, never the notes or the verifiers' names
	rec := call(t, w.srv, "GET", "/v1/products/p-1/policy-events/GO-209:3", tokTasks, "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "Lead Sintetis") || strings.Contains(rec.Body.String(), "dicek") || !strings.Contains(rec.Body.String(), id) {
		t.Errorf("GET answered %d %s", rec.Code, rec.Body)
	}
}

// TestPolicySyncHappyPath: both repositories get a branch, a PR, a merge and a deleted branch, and the
// card ends DONE (TC-1156).
func TestPolicySyncHappyPath(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	before := w.card(t)
	if !policySyncPass(t.Context(), w.st) {
		t.Fatal("the pass found no card")
	}
	c := w.card(t)
	if c.Status != StatusDone || c.BlockReason != "" || c.LeaseUntil != 0 {
		t.Fatalf("the card must be done and unleased, got %s %q", c.Status, c.BlockReason)
	}
	for _, r := range []*fakeRepo{w.gh, w.gitea} {
		if r.merged() != 1 || len(r.branches) != 1 {
			t.Errorf("%s: merged=%d branches=%d, want 1 merged and only main left", r.label, r.merged(), len(r.branches))
		}
		if !strings.Contains(r.prs[0].title, "GO-209") || r.prs[0].head != "gaos/policy-sync-go-209-r3" {
			t.Errorf("%s: pr %q on %q", r.label, r.prs[0].title, r.prs[0].head)
		}
	}
	if !strings.Contains(w.gh.branches["main"]["policies/200-general-go.md"], "Lead Sintetis (Lead, 2026-12-17 10:00 WIB)") ||
		!strings.Contains(w.gitea.branches["main"]["docs/kebijakan-golang/konvensi-umum-go.html"], `data-violation-severity="high"`) {
		t.Errorf("the merged content is not the plan's")
	}
	text := w.eventText(t)
	if !strings.Contains(text, "org/golang-coding-policy PR #1 merged") || !strings.Contains(text, "ardy/docs-portal PR #1 merged") {
		t.Errorf("the events must say which repository is done:\n%s", text)
	}
	if strings.Contains(text, w.token) {
		t.Errorf("a token reached an event")
	}
	_, at, _ := w.st.PolicyCardGet(t.Context(), "p-1", "GO-209:3", "plat")
	if at == 0 || before.Status == c.Status {
		t.Errorf("updatedAt must move with the card, got %d", at)
	}
	// a second pass finds nothing to do
	if policySyncPass(t.Context(), w.st) {
		t.Errorf("a done card must not be claimed again")
	}
}

// TestPolicySyncNoOpRerun: when the files already say it, no PR is opened and the card is DONE
// (TC-1157).
func TestPolicySyncNoOpRerun(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	policySyncPass(t.Context(), w.st)
	// the same delta again as a new revision of the card
	w.post(t, strings.Replace(psEventBody, "GO-209:3", "GO-209:4", 1))
	policySyncPass(t.Context(), w.st)
	c := w.card(t)
	if c.Status != StatusDone {
		t.Fatalf("got %s", c.Status)
	}
	if len(w.gh.prs) != 1 || len(w.gitea.prs) != 1 {
		t.Errorf("an unchanged delta must open no PR, got %d and %d", len(w.gh.prs), len(w.gitea.prs))
	}
	if !strings.Contains(w.eventText(t), "already applied") {
		t.Errorf("the events must say it was already applied")
	}
}

// TestPolicySyncPartialFailureResumes: repo 1 merged, repo 2 failed transiently, the card requeues
// and the re-run finishes only repo 2 (TC-1158).
func TestPolicySyncPartialFailureResumes(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	w.gitea.fail = func(op string, n int) error {
		if op == "merge" && n == 1 {
			return &psError{Op: "gitea merge pr", Status: 503, transient: true}
		}
		return nil
	}
	policySyncPass(t.Context(), w.st)
	c := w.card(t)
	if c.Status != StatusReady || c.Retry != 1 || w.gh.merged() != 1 || w.gitea.merged() != 0 {
		t.Fatalf("after the first run: status %s retry %d gh %d gitea %d", c.Status, c.Retry, w.gh.merged(), w.gitea.merged())
	}
	if text := w.eventText(t); !strings.Contains(text, "done: org/golang-coding-policy PR #1 merged") {
		t.Errorf("the failure event must say repository 1 is done:\n%s", text)
	}
	policySyncPass(t.Context(), w.st)
	c = w.card(t)
	if c.Status != StatusDone || w.gh.merged() != 1 || len(w.gh.prs) != 1 {
		t.Fatalf("the resume must finish, got %s; gh prs %d merged %d", c.Status, len(w.gh.prs), w.gh.merged())
	}
	if w.gitea.merged() != 1 || len(w.gitea.prs) != 1 {
		t.Errorf("the half-done PR of repository 2 must be adopted, got %d prs %d merged", len(w.gitea.prs), w.gitea.merged())
	}
	if len(w.gitea.branches) != 1 {
		t.Errorf("no branch may be left behind")
	}
}

// TestPolicySyncFailsAfterTheRetryBudget: three transient failures end FAILED with a closed reason
// that the API shows as just "failed" (TC-1159).
func TestPolicySyncFailsAfterTheRetryBudget(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	w.gh.fail = func(op string, n int) error {
		if op == "head" {
			return &psError{Op: "github branch head", Status: 502, transient: true}
		}
		return nil
	}
	for i := 0; i < 3; i++ {
		if !policySyncPass(t.Context(), w.st) {
			t.Fatalf("pass %d found no card", i+1)
		}
	}
	c := w.card(t)
	if c.Status != StatusFailed || c.BlockReason != psBlockRetries || apiPublicReason(c) != "failed" || columnOf(c.Status) == "" {
		t.Fatalf("got %s %q", c.Status, c.BlockReason)
	}
	if policySyncPass(t.Context(), w.st) {
		t.Errorf("a failed card is not claimed until an operator sends it back")
	}
	// an operator's retry (FAILED -> READY) gets a fresh budget
	w.gh.fail = nil
	w.st.mu.Lock()
	w.st.moveTaskLocked(c.ID, StatusReady, "retry")
	w.st.mu.Unlock()
	policySyncPass(t.Context(), w.st)
	if w.card(t).Status != StatusDone {
		t.Errorf("the sent-back card must finish, got %s", w.card(t).Status)
	}
}

// TestPolicySyncParityRefusal: a catalog that does not match, or a policy the files do not know,
// fails the card for good and writes nothing (TC-1160).
func TestPolicySyncParityRefusal(t *testing.T) {
	w := newPSWorld(t)
	w.gitea.branches["main"][docsIkhtisarPath] = "<tbody></tbody>" // no row for GO-209
	w.post(t, psEventBody)
	policySyncPass(t.Context(), w.st)
	c := w.card(t)
	if c.Status != StatusFailed || c.BlockReason != psBlockParity {
		t.Fatalf("got %s %q, want failed %s", c.Status, c.BlockReason, psBlockParity)
	}
	if len(w.gitea.prs) != 0 || w.gitea.merged() != 0 {
		t.Errorf("a refused plan must open no PR in the repository it refused")
	}
	if w.gh.merged() != 1 {
		t.Errorf("repository 1 was valid and is merged; the event must say so")
	}
	if !strings.Contains(w.eventText(t), "done: org/golang-coding-policy PR #1 merged") {
		t.Errorf("the failure must say which repository is done")
	}
}

// TestPolicySyncAdoptsOrRebuildsALeftoverBranch: a leftover branch with the plan's content is
// adopted; one with other content is closed and rebuilt (TC-1161).
func TestPolicySyncAdoptsOrRebuildsALeftoverBranch(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	// a stale branch with wrong content and an open PR
	w.gh.branches["gaos/policy-sync-go-209-r3"] = map[string]string{"policies/README.md": "stale"}
	w.gh.prs = append(w.gh.prs, &fakePR{psPR: psPR{Number: 1, URL: "u"}, head: "gaos/policy-sync-go-209-r3", state: "open"})
	policySyncPass(t.Context(), w.st)
	if w.card(t).Status != StatusDone {
		t.Fatalf("got %s", w.card(t).Status)
	}
	if w.gh.prs[0].state != "closed" || w.gh.merged() != 1 || strings.Contains(w.gh.branches["main"]["policies/README.md"], "stale") {
		t.Errorf("the stale PR must be closed and a new one merged: %+v", w.gh.prs)
	}
}

// TestPolicySyncGates: the product list, the runner, the daily cap and an incomplete config each
// leave the card untouched (TC-1162).
func TestPolicySyncGates(t *testing.T) {
	cases := []struct {
		name string
		set  func(t *testing.T, w *psWorld)
	}{
		{"product not listed", func(t *testing.T, w *psWorld) { t.Setenv("GAOS_API_AUTORUN_PRODUCTS", "p-9") }},
		{"autorun list empty", func(t *testing.T, w *psWorld) { t.Setenv("GAOS_API_AUTORUN_PRODUCTS", "") }},
		{"runner off", func(t *testing.T, w *psWorld) { t.Setenv("GAOS_RUNNER", "off") }},
		{"config incomplete", func(t *testing.T, w *psWorld) { t.Setenv("GAOS_POLICY_SYNC_GITEA_REPO", "") }},
		{"daily cap", func(t *testing.T, w *psWorld) {
			t.Setenv("GAOS_API_AUTORUN_DAILY", "1")
			w.st.mu.Lock()
			w.st.tasks = append(w.st.tasks, TaskRecord{ID: "other", DeskID: "p-1", AutoDispatch: true, AutoAt: autoFixNow()})
			w.st.mu.Unlock()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newPSWorld(t)
			w.post(t, psEventBody)
			tc.set(t, w)
			if policySyncPass(t.Context(), w.st) {
				t.Errorf("the worker must not run")
			}
			if c := w.card(t); c.Status != StatusPending || c.Attempt != 0 {
				t.Errorf("the card must be untouched, got %s attempt %d", c.Status, c.Attempt)
			}
			if len(w.gh.prs)+len(w.gitea.prs) != 0 {
				t.Errorf("no forge call may happen")
			}
		})
	}
	// runner on and manual both work
	for _, mode := range []string{"on", "manual"} {
		w := newPSWorld(t)
		t.Setenv("GAOS_RUNNER", mode)
		w.post(t, psEventBody)
		if !policySyncPass(t.Context(), w.st) || w.card(t).Status != StatusDone {
			t.Errorf("runner=%s must run the worker", mode)
		}
	}
}

// TestPolicySyncCrashRecovery: a card left RUNNING with an expired lease is taken again, one with a
// live lease is not (TC-1163).
func TestPolicySyncCrashRecovery(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	w.st.mu.Lock()
	c := w.st.taskByIDLocked(w.taskID)
	c.Status, c.LeaseUntil, c.AutoAt = StatusRunning, autoFixNow()+300, autoFixNow()
	w.st.mu.Unlock()
	if policySyncPass(t.Context(), w.st) {
		t.Fatalf("a live lease must hold the card")
	}
	w.st.mu.Lock()
	w.st.taskByIDLocked(w.taskID).LeaseUntil = autoFixNow() - 1
	w.st.mu.Unlock()
	if !policySyncPass(t.Context(), w.st) || w.card(t).Status != StatusDone {
		t.Errorf("an expired lease must be recovered, got %s", w.card(t).Status)
	}
}

// TestPolicyCardIsStillNeverDispatchedByTheScheduler: the worker is the only consumer; the generic
// unattended pass and the scheduler's filter keep refusing source:policy (TC-1164).
func TestPolicyCardIsStillNeverDispatchedByTheScheduler(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	if labelsAllowDispatch(w.card(t).Labels) {
		t.Fatalf("labelsAllowDispatch must keep refusing source:policy")
	}
	w.st.mu.Lock()
	w.st.moveTaskLocked(w.taskID, StatusReady, "test")
	w.st.mu.Unlock()
	if n := apiAutoPass(t.Context(), w.st); n != 0 {
		t.Errorf("apiAutoPass started %d policy cards", n)
	}
	if _, err := w.st.APIAutoDispatch(t.Context(), "p-1", w.taskID); err == nil || !errors.Is(err, ErrRejected) {
		t.Errorf("the unattended claim must refuse the card, got %v", err)
	}
}

// TestPolicySyncUnreadableDeltaFails: a card with a broken delta fails with its own code (TC-1165).
func TestPolicySyncUnreadableDeltaFails(t *testing.T) {
	w := newPSWorld(t)
	w.post(t, psEventBody)
	w.st.mu.Lock()
	w.st.taskByIDLocked(w.taskID).PolicyDelta = `{"policyId":"GO-209"}`
	w.st.mu.Unlock()
	policySyncPass(t.Context(), w.st)
	if c := w.card(t); c.Status != StatusFailed || c.BlockReason != psBlockDelta {
		t.Errorf("got %s %q", c.Status, c.BlockReason)
	}
}

// TestPolicySyncProvidersSpeakTheForgeAPIs drives the GitHub and Gitea clients against httptest
// servers: paths, auth, merge, branch deletion, and that an error never carries the token or the
// server's body (TC-1166).
func TestPolicySyncProvidersSpeakTheForgeAPIs(t *testing.T) {
	const tok = "tok-sentinel-abcdef0123456789"
	var mu sync.Mutex
	var seen []string
	h := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+tok && r.Header.Get("Authorization") != "token "+tok {
			w.WriteHeader(401)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/merge") && r.Method == "PUT", strings.HasSuffix(r.URL.Path, "/merge") && r.Method == "POST":
			w.WriteHeader(500)
			_, _ = w.Write([]byte("server says " + tok))
		case strings.Contains(r.URL.Path, "/contents/policies/index.json") && r.Method == "GET":
			_ = json.NewEncoder(w).Encode(map[string]any{"sha": "abc", "type": "file", "encoding": "base64", "content": "aGVsbG8="})
		case strings.Contains(r.URL.Path, "/contents/") && r.Method == "GET":
			w.WriteHeader(404)
		case r.Method == "DELETE":
			w.WriteHeader(204)
		case r.URL.Path == "/redirect":
			http.Redirect(w, r, "http://127.0.0.1:1/", 302)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"number": 7, "html_url": "https://x.example.test/7", "object": map[string]string{"sha": "s1"}, "commit": map[string]string{"id": "c1"}})
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(h))
	defer srv.Close()
	id := psIdentity{Name: "bot", Email: "bot@example.test"}
	gh, err := newPSGitHub(srv.URL, "org/repo", tok, id, true)
	if err != nil {
		t.Fatal(err)
	}
	gi, err := newPSGitea(srv.URL, "ardy/repo", tok, id, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, repo := range []psRepo{gh, gi} {
		c, ok, err := repo.ReadFile(t.Context(), "main", "policies/index.json")
		if err != nil || !ok || c != "hello" {
			t.Errorf("%s read: %q %v %v", repo.Label(), c, ok, err)
		}
		if _, ok, err := repo.ReadFile(t.Context(), "main", "policies/none.md"); err != nil || ok {
			t.Errorf("%s: a missing file is (not found, nil), got %v %v", repo.Label(), ok, err)
		}
		if sha, err := repo.BranchHead(t.Context(), "main"); err != nil || sha == "" {
			t.Errorf("%s head: %q %v", repo.Label(), sha, err)
		}
		pr, err := repo.CreatePR(t.Context(), "t", "b", "gaos/x", "main")
		if err != nil || pr.Number != 7 {
			t.Errorf("%s create pr: %+v %v", repo.Label(), pr, err)
		}
		err = repo.MergePR(t.Context(), 7, "t")
		if err == nil || strings.Contains(err.Error(), tok) || strings.Contains(err.Error(), "server says") || !psIsTransient(err) {
			t.Errorf("%s merge: want a transient error with no server text, got %v", repo.Label(), err)
		}
		if err := repo.DeleteBranch(t.Context(), "gaos/x"); err != nil {
			t.Errorf("%s delete: %v", repo.Label(), err)
		}
	}
	// wrong token: permanent, no body
	bad, _ := newPSGitea(srv.URL, "ardy/repo", "other-token-value", id, true)
	if _, err := bad.BranchHead(t.Context(), "main"); err == nil || psIsTransient(err) || strings.Contains(err.Error(), "other-token-value") {
		t.Errorf("a 401 is permanent and says nothing of the token, got %v", err)
	}
	// SSRF: plain http and a non-public dial are refused by default
	if _, err := newPSGitea("http://git.example.test", "a/b", tok, id, false); err == nil {
		t.Errorf("an http Gitea URL must be refused")
	}
	if _, err := newPSGitea("https://user:pw@git.example.test", "a/b", tok, id, false); err == nil {
		t.Errorf("credentials in the URL must be refused")
	}
	pub := newPSHTTP(tok, "token", false)
	if _, err := pub.do(t.Context(), "probe", "GET", srv.URL+"/x", nil, nil); err == nil {
		t.Errorf("a loopback host must be refused at dial time")
	}
	// a redirect is never followed
	if st, err := newPSHTTP(tok, "token", true).do(t.Context(), "probe", "GET", srv.URL+"/redirect", nil, nil); err == nil || st != 302 {
		t.Errorf("a redirect must surface as an error, got %d %v", st, err)
	}
}

// TestPolicySyncDefaultReposRefuseABadTokenFile: an unreadable file or a classic GitHub token stops
// the card with the config code, and the error never contains the token (TC-1167).
func TestPolicySyncDefaultReposRefuseABadTokenFile(t *testing.T) {
	dir := t.TempDir()
	classic := filepath.Join(dir, "classic")
	secret := "ghp_" + strings.Repeat("a", 36)
	_ = os.WriteFile(classic, []byte(secret), 0o600)
	cfg := psConfig{GitHubRepo: "o/r", GiteaURL: "https://g.example.test", GiteaRepo: "a/b", GiteaTokenFile: classic, GitHubTokenFile: classic, Branch: "main"}
	_, _, err := (func(psConfig) (psRepo, psRepo, error) { return defaultPSOpenRepos(cfg) })(cfg)
	var pp *psPermanent
	if !errors.As(err, &pp) || pp.code != psBlockConfig || strings.Contains(err.Error(), secret) {
		t.Errorf("a classic token must be refused with the config code, got %v", err)
	}
	cfg.GitHubTokenFile = filepath.Join(dir, "missing")
	if _, _, err := defaultPSOpenRepos(cfg); err == nil || strings.Contains(err.Error(), dir) && strings.Contains(err.Error(), secret) {
		t.Errorf("a missing token file must be refused, got %v", err)
	}
}

// TestPolicyDeltaSurvivesARestart (ArcadeDB half): the delta rides the Task record through a reopen
// (TC-1168).
func TestPolicyDeltaSurvivesARestart(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := t.Context()
	tenant := "conf-policy-delta"
	first := newArcadeTestStore(t, arc, tenant)
	ms, _ := first.Masters(ctx)
	pid := ms[0].ID
	in := PolicyEventIn{Client: "plat", ExternalID: "GO-209:3", PolicyID: "GO-209", Severity: "high", Delta: `{"policyId":"GO-209","severity":"high"}`}
	card, created, _, err := first.PlanPolicyCard(ctx, pid, in, nowUnix())
	if err != nil || !created || card.PolicyDelta != in.Delta || !card.AutoDispatch {
		t.Fatalf("plan: %+v %v %v", card, created, err)
	}
	second, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := second.PolicyCardGet(ctx, pid, "GO-209:3", "plat")
	if err != nil || got.PolicyDelta != in.Delta || !got.AutoDispatch {
		t.Errorf("the delta did not survive a reopen: %+v %v", got, err)
	}
}
