package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// glUnitFake is a GitLab with project 77, merge request !5 (source feat/x, head
// ucSHAn(1)), its pipelines, their jobs and test reports.
type glUnitFake struct {
	mu        sync.Mutex
	pipelines []map[string]any
	jobs      map[int64][]map[string]any
	reports   map[int64]map[string]any // nil entry: 404
}

func (f *glUnitFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4")
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case p == "/projects/acme%2Froute-api":
		out(map[string]any{"id": 77})
	case p == "/projects/77/merge_requests/5":
		out(map[string]any{"iid": 5, "project_id": 77, "source_project_id": 77, "target_project_id": 77,
			"state": "merged", "source_branch": "feat/x", "target_branch": "main", "sha": ucSHAn(1),
			"author": map[string]any{"id": 9, "username": "alice"}})
	case p == "/projects/77/members/all/9":
		out(map[string]any{"access_level": 30, "state": "active"})
	case p == "/projects/77/pipelines":
		if r.URL.Query().Get("sha") != ucSHAn(1) {
			out([]any{})
			return
		}
		out(f.pipelines)
	case strings.HasPrefix(p, "/projects/77/pipelines/"):
		rest := strings.TrimPrefix(p, "/projects/77/pipelines/")
		var id int64
		var tail string
		if i := strings.IndexByte(rest, '/'); i > 0 {
			fmt.Sscan(rest[:i], &id)
			tail = rest[i+1:]
		}
		switch tail {
		case "jobs":
			if r.URL.Query().Get("include_retried") != "true" {
				w.WriteHeader(400)
				return
			}
			out(f.jobs[id])
		case "test_report":
			rep, ok := f.reports[id]
			if !ok || rep == nil {
				w.WriteHeader(404)
				return
			}
			out(rep)
		default:
			w.WriteHeader(404)
		}
	default:
		w.WriteHeader(404)
	}
}

func (f *glUnitFake) set(fn func(*glUnitFake)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func glPipe(id int64, source, ref, status string) map[string]any {
	return map[string]any{"id": id, "sha": ucSHAn(1), "source": source, "ref": ref, "status": status}
}

func glJobOf(id int64, name, status string) map[string]any {
	return map[string]any{"id": id, "name": name, "status": status}
}

// glUnitEnv is product p-1 with the GitLab entry as fix target, gitlab-pipeline on
// (job "server"), a poller wired to the fake, and one due watch of !5.
type glUnitEnv struct {
	s    *MemStore
	pid  string
	f    *glUnitFake
	p    *fixPRPoller
	key  string
	said []string
}

func newGLUnitEnv(t *testing.T) *glUnitEnv {
	t.Helper()
	withGitLabHost(t, glTestHost)
	old := autoFixNow
	autoFixNow = func() int64 { return ucNow.Unix() }
	t.Cleanup(func() { autoFixNow = old })
	e := &glUnitEnv{f: &glUnitFake{jobs: map[int64][]map[string]any{}, reports: map[int64]map[string]any{}}, pid: "p-1"}
	srv := httptest.NewTLSServer(e.f)
	t.Cleanup(srv.Close)
	e.s = NewMemStore(1)
	e.s.mu.Lock()
	m := e.s.masterPtr(e.pid)
	m.Repos = append(m.Repos, glTestEntry)
	m.AutoFix = AutoFix{Enabled: true, TargetRepos: []string{glTestEntry}, BaseBranch: "main", FixCap: 3, TriageCap: 5}
	m.Assigned, m.AssignedSet = []string{"a-11", "a-12", "a-13"}, true
	m.UnitChecks = UnitChecks{Enabled: true, Source: unitSourceGitLab, CheckName: "server"}
	e.s.mu.Unlock()
	gl := &glClient{host: glTestHost, base: srv.URL + "/api/v4", token: "glpat-" + strings.Repeat("a", 20),
		hc: srv.Client(), logf: func(string, ...any) {}, st: e.s, ids: map[string]int64{}}
	e.p = newFixPRPollerForges(e.s, (*forges)(nil).withGitLab(gl))
	e.p.logf = func(string, ...any) {}
	e.p.now = func() time.Time { return ucNow }
	e.p.unitNotify = func(_ context.Context, _ string, pr int, text, _ string) {
		e.said = append(e.said, fmt.Sprintf("%d|%s", pr, text))
	}
	w := UnitWatch{Repo: strings.ToLower(glTestEntry), PR: 5, SHA: ucSHAn(1), Base: "main", MergedAt: ucNow.Add(-10 * time.Minute).Unix()}
	if _, err := e.s.PlantUnitWatch(context.Background(), e.pid, w); err != nil {
		t.Fatal(err)
	}
	e.key = unitWatchKey(e.pid, strings.ToLower(glTestEntry), ucSHAn(1))
	return e
}

func (e *glUnitEnv) poll(t *testing.T) UnitWatch {
	t.Helper()
	ctx := context.Background()
	m, err := e.s.Master(ctx, e.pid)
	if err != nil {
		t.Fatal(err)
	}
	e.s.mu.RLock()
	w := e.s.unitWatches[e.key]
	e.s.mu.RUnlock()
	e.p.unitCheck(ctx, m, w, ucNow)
	e.s.mu.RLock()
	defer e.s.mu.RUnlock()
	return e.s.unitWatches[e.key]
}

// TC-989
func TestUnitSourceName(t *testing.T) {
	for src, want := range map[string]string{"": unitSourceGitHub, "github-actions": unitSourceGitHub,
		"jenkins": unitSourceJenkins, "gitlab-pipeline": unitSourceGitLab, "gitlab": unitSourceGitHub} {
		if got := (UnitChecks{Source: src}).SourceName(); got != want {
			t.Errorf("the source %q reads %q; want %q", src, got, want)
		}
	}
	if err := validateUnitChecks(UnitChecks{Source: "gitlab-pipeline", CheckName: "server"}); err != nil {
		t.Errorf("gitlab-pipeline with job server answered %v; want nil", err)
	}
	if err := validateUnitChecks(UnitChecks{Source: "gitlab"}); err == nil || err.Error() != "The source is GitHub Actions, Jenkins or a GitLab pipeline." {
		t.Errorf("the source gitlab answered %v; want the source refusal", err)
	}
}

// TC-990
func TestSetUnitChecksForge(t *testing.T) {
	ctx := context.Background()
	e := newGLUnitEnv(t)
	gitlabOnly := "A GitLab pipeline reads GitLab repositories only; every fix-target repository must be on GitLab."
	githubOnly := "GitHub Actions reads GitHub repositories only; every fix-target repository must be on GitHub."
	// A GitLab target under github-actions is refused; gitlab-pipeline and jenkins are saved.
	if _, err := e.s.SetUnitChecks(ctx, e.pid, UnitChecks{Source: unitSourceGitHub}, testEmail); err == nil || err.Error() != githubOnly {
		t.Errorf("github-actions over a GitLab target answered %v; want %q", err, githubOnly)
	}
	if _, err := e.s.SetUnitChecks(ctx, e.pid, UnitChecks{Enabled: true, Source: unitSourceGitLab, CheckName: "server"}, testEmail); err != nil {
		t.Errorf("gitlab-pipeline over a GitLab target answered %v; want nil", err)
	}
	if _, err := e.s.SetUnitChecks(ctx, e.pid, UnitChecks{Source: unitSourceJenkins}, testEmail); err != nil {
		t.Errorf("jenkins over a GitLab target answered %v; want nil", err)
	}
	// A GitHub target beside it: gitlab-pipeline is refused, only Jenkins remains.
	e.s.mu.Lock()
	m := e.s.masterPtr(e.pid)
	m.AutoFix.TargetRepos = append(m.AutoFix.TargetRepos, "acme/route-api")
	e.s.mu.Unlock()
	_, err := e.s.SetUnitChecks(ctx, e.pid, UnitChecks{Source: unitSourceGitLab}, testEmail)
	if err == nil || !errors.Is(err, ErrRejected) || err.Error() != gitlabOnly {
		t.Errorf("gitlab-pipeline over a mixed target list answered %v; want %q", err, gitlabOnly)
	}
	if _, err := e.s.SetUnitChecks(ctx, e.pid, UnitChecks{Source: unitSourceJenkins}, testEmail); err != nil {
		t.Errorf("jenkins over a mixed target list answered %v; want nil", err)
	}
}

// TC-991
func TestGitLabUnitPicksNewestBranchPipeline(t *testing.T) {
	ctx := context.Background()
	e := newGLUnitEnv(t)
	o, r := glOwnerRepo(t)
	gl := e.p.fg.gitlab()
	e.f.set(func(f *glUnitFake) {
		f.pipelines = []map[string]any{
			glPipe(10, "push", "feat/x", "failed"),
			glPipe(11, "push", "main", "success"), // another ref: never kept
			glPipe(12, "merge_request_event", "refs/merge-requests/5/head", "success"),
			glPipe(13, "merge_request_event", "refs/merge-requests/6/head", "success"), // another MR
			glPipe(14, "schedule", "feat/x", "success"),                                // another source
		}
	})
	pipes, err := gl.unitPipelines(ctx, o, r, ucSHAn(1), "feat/x", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(pipes) != 2 || pipes[0].ID != 12 || pipes[1].ID != 10 {
		t.Fatalf("the kept pipelines are %+v; want 12 (MR pipeline) then 10 (branch pipeline)", pipes)
	}
	// The newest (12) decides and passes; the older 10 failed the job: superseded-after-failure.
	e.f.set(func(f *glUnitFake) {
		f.jobs[12] = []map[string]any{glJobOf(120, "server", "success"), glJobOf(121, "lint", "failed")}
		f.jobs[10] = []map[string]any{glJobOf(100, "server", "failed")}
	})
	w := e.poll(t)
	if w.State != UnitWatchDone || w.Outcome != UnitPassed {
		t.Fatalf("the watch is %s/%s; want done/passed", w.State, w.Outcome)
	}
	if len(e.said) != 1 || !strings.Contains(e.said[0], glUnitSupersededNote) {
		t.Errorf("the notices are %q; want one naming %s", e.said, glUnitSupersededNote)
	}
	// A retried job inside the newest pipeline: the latest attempt decides, the retry is said.
	e2 := newGLUnitEnv(t)
	e2.f.set(func(f *glUnitFake) {
		f.pipelines = []map[string]any{glPipe(20, "push", "feat/x", "success")}
		f.jobs[20] = []map[string]any{glJobOf(201, "server", "success"), glJobOf(200, "server", "failed")}
	})
	if w := e2.poll(t); w.Outcome != UnitPassed {
		t.Errorf("a pass after a retry is %s; want passed", w.Outcome)
	}
	if len(e2.said) != 1 || !strings.Contains(e2.said[0], glUnitRetriedNote) {
		t.Errorf("the notices are %q; want one naming %s", e2.said, glUnitRetriedNote)
	}
	// No pipeline of the MR on the SHA: delayed while young (unitNoRun), never a pass.
	e3 := newGLUnitEnv(t)
	e3.f.set(func(f *glUnitFake) { f.pipelines = []map[string]any{glPipe(30, "push", "main", "success")} })
	if w := e3.poll(t); w.State != UnitWatchPending || w.Reads != 1 {
		t.Errorf("a watch with no pipeline is %s (reads %d); want pending after one answered read", w.State, w.Reads)
	}
}

// TC-992
func TestGitLabUnitJobStates(t *testing.T) {
	for status, want := range map[string]string{"created": "wait", "pending": "wait", "running": "wait",
		"waiting_for_resource": "wait", "success": "passed", "failed": "failed", "canceled": "inconclusive",
		"skipped": "inconclusive", "manual": "inconclusive", "weird": "inconclusive"} {
		if got := glUnitState(status); got != want {
			t.Errorf("the job status %q maps to %q; want %q", status, got, want)
		}
	}
	for status, want := range map[string]string{"running": UnitWatchPending, "canceled": UnitInconclusive, "manual": UnitInconclusive} {
		e := newGLUnitEnv(t)
		e.f.set(func(f *glUnitFake) {
			f.pipelines = []map[string]any{glPipe(40, "push", "feat/x", "running")}
			f.jobs[40] = []map[string]any{glJobOf(400, "server", status)}
		})
		w := e.poll(t)
		got := w.Outcome
		if w.State == UnitWatchPending {
			got = UnitWatchPending
		}
		if got != want {
			t.Errorf("a %s job left the watch %s; want %s", status, got, want)
		}
	}
	// No job of that name: inconclusive.
	e := newGLUnitEnv(t)
	e.f.set(func(f *glUnitFake) {
		f.pipelines = []map[string]any{glPipe(41, "push", "feat/x", "success")}
		f.jobs[41] = []map[string]any{glJobOf(410, "lint", "success")}
	})
	if w := e.poll(t); w.Outcome != UnitInconclusive {
		t.Errorf("a pipeline without the job left the watch %s; want inconclusive", w.Outcome)
	}
}

// TC-993
func TestGitLabUnitTestReport(t *testing.T) {
	e := newGLUnitEnv(t)
	e.f.set(func(f *glUnitFake) {
		f.pipelines = []map[string]any{glPipe(50, "push", "feat/x", "failed")}
		f.jobs[50] = []map[string]any{glJobOf(500, "server", "failed")}
		f.reports[50] = map[string]any{"total_count": 12, "failed_count": 1, "test_suites": []any{
			map[string]any{"name": "server", "test_cases": []any{
				map[string]any{"status": "success", "name": "TestOK", "classname": "app/internal/a"},
				map[string]any{"status": "failed", "name": "TestExport", "classname": "app/internal/report", "system_output": "export_test.go:41: got 2 want 3"},
			}}}}
	})
	w := e.poll(t)
	if w.Outcome != UnitFailed {
		t.Fatalf("a failed job with a report left the watch %s; want failed", w.Outcome)
	}
	ds, _ := e.s.Defects(context.Background(), e.pid)
	found := false
	for _, d := range ds {
		found = found || strings.Contains(d.UnitTests, "TestExport")
	}
	if !found {
		t.Errorf("no unit defect names TestExport; defects %+v", ds)
	}
	// A failed job with no report: inconclusive and the daily line, nothing filed.
	e2 := newGLUnitEnv(t)
	e2.f.set(func(f *glUnitFake) {
		f.pipelines = []map[string]any{glPipe(51, "push", "feat/x", "failed")}
		f.jobs[51] = []map[string]any{glJobOf(510, "server", "failed")}
	})
	if w := e2.poll(t); w.Outcome != UnitInconclusive {
		t.Errorf("a failed job without a report left the watch %s; want inconclusive", w.Outcome)
	}
	if len(e2.said) != 1 || !strings.Contains(e2.said[0], "without a JUnit report") {
		t.Errorf("the notices are %q; want the JUnit daily line", e2.said)
	}
}

// TC-994
func TestUnitSystemOutputEgress(t *testing.T) {
	long := strings.Repeat("x", 9000)
	if got := glUnitOutput(long); len(got) > glUnitOutputMax {
		t.Errorf("a 9000-byte output was kept at %d bytes; want at most %d", len(got), glUnitOutputMax)
	}
	secret := "db: password=" + strings.Repeat("Zq9", 8)
	if got := glUnitOutput(secret); got != glUnitWithheld {
		t.Errorf("an output with a credential was kept as %q; want it withheld", got)
	}
	key := "token glpat-" + strings.Repeat("b", 24)
	if got := glUnitOutput(key); got != glUnitWithheld {
		t.Errorf("an output with a GitLab token was kept as %q; want it withheld", got)
	}
	anns := glUnitAnnotations(glTestReport{TotalCount: 3, TestSuites: []struct {
		Name      string       `json:"name"`
		TestCases []glTestCase `json:"test_cases"`
	}{{Name: "s", TestCases: []glTestCase{{Status: "error", Name: "TestBoom", SystemOutput: secret}}}}})
	if len(anns) != 2 || anns[0].Title != unitTotalTitle || anns[0].Message != "3" || anns[1].Message != glUnitWithheld {
		t.Errorf("the annotations are %+v; want the total notice then a withheld failure", anns)
	}
}
