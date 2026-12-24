package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The automation script builder's repository (D-170, docs/designs/builders-follow-policy.md §3). Every
// name is invented (D-085).

// TC-1495
func TestTheAutomationTargetIsAnAutomationOnlyRepository(t *testing.T) {
	dir := map[string]string{"acme/mono": "automation"}
	for _, c := range []struct {
		name   string
		listed []string
		dirs   map[string]string
		repos  []string
		kinds  map[string]string
		want   string
		why    string
	}{
		{"nothing", nil, nil, []string{"acme/api"}, nil, "", "no repository of kind"},
		{"the kind alone", nil, nil, []string{"acme/api", "acme/specs"}, map[string]string{"acme/specs": "automation"}, "acme/specs", ""},
		{"two of the kind", nil, nil, []string{"acme/a", "acme/b"}, map[string]string{"acme/a": "automation", "acme/b": "automation"}, "", "more than one"},
		{"two of the kind, one listed", []string{"acme/B"}, nil, []string{"acme/a", "acme/b"}, map[string]string{"acme/a": "automation", "acme/b": "automation"}, "acme/B", ""},
		{"listed with no kind", []string{"acme/specs"}, nil, []string{"acme/api"}, nil, "acme/specs", ""},
		{"listed as a backend", []string{"acme/specs"}, nil, []string{"acme/specs"}, map[string]string{"acme/specs": "be"}, "", "acme/specs is not of kind"},
		{"listed with a directory", []string{"acme/mono"}, dir, []string{"acme/mono"}, map[string]string{"acme/mono": "fullstack"}, "acme/mono", ""},
		{"a monorepo stays when another repository takes the kind", []string{"acme/mono"}, dir, []string{"acme/mono", "acme/specs"}, map[string]string{"acme/specs": "automation"}, "acme/mono", ""},
	} {
		m := Master{Repos: c.repos, RepoKinds: c.kinds, AutoFix: AutoFix{AutomationRepos: c.listed, AutomationDirs: c.dirs}}
		got, why := automationTarget(m)
		if got != c.want || !strings.Contains(why, c.why) || (got == "") != (why != "") {
			t.Errorf("%s: target %q (%q), want %q (%q)", c.name, got, why, c.want, c.why)
		}
	}
}

// TC-1496
func TestACreateNeedsTheAutomationRepositoryAndARunDoesNot(t *testing.T) {
	ctx := context.Background()
	lock := func(st *MemStore) {
		st.mu.Lock()
		m := st.masterPtr("p-1")
		m.Repos = append(m.Repos, "loop/laundry-auto")
		m.RepoKinds = map[string]string{"loop/laundry-auto": RepoKindBE}
		st.mu.Unlock()
	}
	for _, body := range []string{"QA-case: CART-12", "no case"} {
		qa := &fakeQAJobs{statuses: []string{"running"}}
		r, st, _, e2e := e2eFixture(t, qa, body)
		lock(st)
		r.Tick(ctx)
		c := taskByID(t, st, e2e)
		if len(qa.started) != 0 || c.Status != StatusBlocked || !strings.Contains(c.BlockReason, `loop/laundry-auto is not of kind "Automation only"`) {
			t.Errorf("%s: started %v, card %s %q; want BLOCKED on the kind", body, qa.started, c.Status, c.BlockReason)
		}
		for _, tk := range st.tasks {
			if tk.Role == jobAutomationPlanner {
				t.Errorf("%s: a planner turn was spent on a product with no automation repository", body)
			}
		}
	}
	qa := &fakeQAJobs{statuses: []string{"running"}}
	r, st, _, _ := e2eFixture(t, qa, "QA-case: CART-12")
	lock(st)
	if _, _, _, err := st.PlanPullRequestCards(ctx, "p-1", stagingEvent("laundry-api", sha("7"))); err != nil {
		t.Fatal(err)
	}
	r.Tick(ctx)
	if len(qa.started) != 1 || !strings.HasSuffix(qa.started[0], "|run") {
		t.Errorf("started %v, want the run and nothing else", qa.started)
	}
}

// TC-1497
func TestTheQAToolIsToldTheRepositoryAndAMismatchFailsTheCard(t *testing.T) {
	ctx := context.Background()
	for _, able := range []bool{true, false} {
		qa := &fakeQAJobs{statuses: []string{"running"}, caps: map[string]bool{"repository": able}}
		r, _, _, _ := e2eFixture(t, qa, "QA-case: A-1")
		r.Tick(ctx)
		want := map[bool]string{true: "loop/laundry-auto"}[able]
		if len(qa.ins) != 1 || qa.ins[0].Repository != want {
			t.Errorf("capability %v: sent %+v, want repository %q", able, qa.ins, want)
		}
	}
	for pr, want := range map[string]string{
		"https://github.com/loop/laundry-api/pull/4":  StatusFailed,
		"https://github.com/loop/Laundry-Auto/pull/4": StatusDone,
		"": StatusDone,
	} {
		qa := &fakeQAJobs{statuses: []string{"succeeded"}, pr: pr}
		r, st, _, e2e := e2eFixture(t, qa, "QA-case: A-1")
		r.Tick(ctx)
		r.Tick(ctx)
		c := taskByID(t, st, e2e)
		if c.Status != want || (want == StatusFailed && c.BlockReason != qaRepositoryMismatch) {
			t.Errorf("a spec in %q ended %s %q, want %s", pr, c.Status, c.BlockReason, want)
		}
	}
	// The tool's own refusal, on the wire.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"another repository","code":"repository-mismatch"}`))
	}))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)
	out := &qaOutbound{base: base, token: "t", hc: srv.Client()}
	if _, code, err := out.startAutomation(ctx, qaStartIn{Product: "p-1", CaseCode: "A-1", Mode: "create", Repository: "loop/laundry-auto"}); code != 409 || !errors.Is(err, errQARepository) {
		t.Errorf("a repository-mismatch answered %d %v", code, err)
	}
	qa := &fakeQAJobs{statuses: []string{"running"}, startErr: errQARepository}
	r, st, _, e2e := e2eFixture(t, qa, "QA-case: A-1")
	r.Tick(ctx)
	if c := taskByID(t, st, e2e); c.Status != StatusFailed || c.BlockReason != qaRepositoryMismatch {
		t.Errorf("a refused repository ended %s %q", c.Status, c.BlockReason)
	}
}

// TC-1498
func TestTheProductPageSaysWhereTheBuilderWrites(t *testing.T) {
	m := Master{ID: "p-9", Repos: []string{"acme/api", "acme/specs"}, RepoKinds: map[string]string{"acme/specs": RepoKindAuto}}
	n := repoNotes(m, []Master{m}, nil)
	if n["acme/specs"] != "the automation script builder writes here" || n["acme/api"] != "" {
		t.Errorf("notes %v", n)
	}
	m.AutoFix.AutomationRepos, m.RepoKinds = []string{"acme/specs"}, map[string]string{"acme/specs": RepoKindFE}
	if got := repoNotes(m, []Master{m}, nil)["acme/specs"]; !strings.Contains(got, "does not write here: acme/specs is not of kind") {
		t.Errorf("the note is %q", got)
	}
	if got := prRepos(&Master{Repos: []string{"acme/specs"}, RepoKinds: map[string]string{"acme/specs": RepoKindAuto}}, PRKindQA); len(got) != 1 || got[0] != "acme/specs" {
		t.Errorf("a repository locked by its kind gets no QA rows: %v", got)
	}
}

func taskByID(t *testing.T, st *MemStore, id string) TaskRecord {
	t.Helper()
	st.mu.Lock()
	defer st.mu.Unlock()
	c := st.taskByIDLocked(id)
	if c == nil {
		t.Fatalf("no card %s", id)
	}
	return c.Clone()
}
