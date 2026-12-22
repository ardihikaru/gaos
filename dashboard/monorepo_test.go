package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// The monorepo (D-116, design docs/designs/gitlab-forge.md §4.6).

func TestAutomationDirValidation(t *testing.T) {
	base := AutoFix{AutomationRepos: []string{"loop/mono"}, TargetRepos: []string{"loop/mono"}}
	cases := []struct {
		name string
		dirs map[string]string
		glob []string
		want string // "" = accepted
	}{
		{"one segment", map[string]string{"loop/mono": "automation"}, nil, ""},
		{"four segments", map[string]string{"loop/mono": "a/b-c/d_e/f9"}, nil, ""},
		{"five segments", map[string]string{"loop/mono": "a/b/c/d/e"}, nil, "The automation directory of loop/mono is invalid."},
		{"dot-dot", map[string]string{"loop/mono": "../x"}, nil, "The automation directory of loop/mono is invalid."},
		{"leading slash", map[string]string{"loop/mono": "/automation"}, nil, "The automation directory of loop/mono is invalid."},
		{"capitals", map[string]string{"loop/mono": "Automation"}, nil, "The automation directory of loop/mono is invalid."},
		{"glob metacharacter", map[string]string{"loop/mono": "auto*"}, nil, "The automation directory of loop/mono is invalid."},
		{"segment of 33", map[string]string{"loop/mono": strings.Repeat("a", 33)}, nil, "The automation directory of loop/mono is invalid."},
		{"not an automation repo", map[string]string{"loop/other": "automation"}, nil, "The automation directory of loop/other is invalid."},
		{"allowed glob reaches in", map[string]string{"loop/mono": "automation"}, []string{"**/*.go"}, "An allowed glob reaches into the automation directory automation/ of loop/mono."},
		{"allowed glob under it", map[string]string{"loop/mono": "automation"}, []string{"automation/**"}, "An allowed glob reaches into the automation directory automation/ of loop/mono."},
		{"allowed glob beside it", map[string]string{"loop/mono": "automation"}, []string{"server/**", "backoffice/*.js"}, ""},
	}
	for _, c := range cases {
		a := base
		a.AutomationDirs, a.AllowedGlobs = c.dirs, c.glob
		err := validateAutoFix(a, forgeTokens{GitHub: ""})
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("%s: validateAutoFix answered %q; want %q", c.name, got, c.want)
		}
	}
	if _, err := parseAutomationDirs([]string{"loop/mono"}); err == nil || err.Error() != "Each automation directory line is '<repository> <directory>'." {
		t.Errorf("a line without a directory answered %v", err)
	}
	m, err := parseAutomationDirs([]string{"Loop/Mono automation"})
	if err != nil || m["loop/mono"] != "automation" {
		t.Errorf("the form line read %v, %v; want loop/mono -> automation", m, err)
	}
	// Clone copies the map: a change to the copy never reaches the original.
	a := base
	a.AutomationDirs = map[string]string{"loop/mono": "automation"}
	c := a.Clone()
	c.AutomationDirs["loop/mono"] = "changed"
	if a.AutomationDirs["loop/mono"] != "automation" {
		t.Errorf("Clone shares the AutomationDirs map")
	}
	// The AutoFixConfigured reason names the directories.
	st := NewMemStore(1)
	res, err := st.SetAutoFix(context.Background(), "p-1", a, "op@example.com", forgeTokens{GitHub: ""})
	if err != nil || len(res.NewEvents) == 0 || !strings.Contains(res.NewEvents[0].Payload.Reason, "dirs=loop/mono:automation") {
		t.Errorf("the auto-fix event reason does not name the directory: %v %+v", err, res.NewEvents)
	}
}

func TestAutomationOnly(t *testing.T) {
	af := AutoFix{TargetRepos: []string{"loop/mono", "loop/api"}, AutomationRepos: []string{"loop/mono", "loop/specs"}}
	if !automationOnly(af, "loop/specs") || !automationOnly(af, "loop/mono") {
		t.Fatalf("an automation repository without a directory must be automation-only")
	}
	af.AutomationDirs = map[string]string{"loop/mono": "automation"}
	if automationOnly(af, "Loop/Mono") {
		t.Errorf("a repository with an automation directory is not automation-only")
	}
	if automationOnly(af, "loop/api") {
		t.Errorf("a repository that is no automation repository is not automation-only")
	}
	m := Master{AutoFix: af}
	if !unitFixTarget(m, "loop/mono") {
		t.Errorf("a fix target with an automation directory must be a unit fix target")
	}
	m.AutoFix.AutomationDirs = nil
	if unitFixTarget(m, "loop/mono") {
		t.Errorf("a fix target that is a whole automation repository is no unit fix target")
	}
}

func TestFixRefusesAutomationDir(t *testing.T) {
	af := AutoFix{AllowedGlobs: []string{"**/*.go"}, TestGlobs: []string{"**/*_test.go"},
		AutomationRepos: []string{"loop/mono"}, AutomationDirs: map[string]string{"loop/mono": "automation"}}
	in := "automation/specs/a.go"
	if !pathForbidden(af.forRepo("loop/mono").ForbiddenGlobs, in) {
		t.Errorf("a fix path under the automation directory is not forbidden")
	}
	if pathForbidden(af.forRepo("loop/mono").ForbiddenGlobs, "server/a.go") {
		t.Errorf("a fix path outside the automation directory is forbidden")
	}
	if pathForbidden(af.forRepo("loop/other").ForbiddenGlobs, in) {
		t.Errorf("another repository's fix path is forbidden by this repository's directory")
	}
	if len(af.ForbiddenGlobs) != 0 {
		t.Errorf("forRepo changed the product's own forbidden globs: %v", af.ForbiddenGlobs)
	}
	packet := map[string]DefectContextFile{in: {Path: in, Repo: "loop/mono"}}
	_, err := checkFix(FixReply{Summary: "s", Before: "b", After: "a", Edits: []fixEdit{{Path: in, Find: "a", Replace: "b"}}},
		packet, af.forRepo("loop/mono"),
		func(string) (ghTreeEntry, error) { return ghTreeEntry{Exists: true}, nil }, fixGuard{})
	var fb *fixBlock
	if !errors.As(err, &fb) || fb.Reason != BlockLimits || fb.Detail != "a path is forbidden" {
		t.Errorf("checkFix on a path under the automation directory answered %v; want a path is forbidden", err)
	}
}

// qaSource is a pull-request source whose files and errors a test sets.
type qaSource struct {
	files   []ghFile
	fileErr error
}

func (q qaSource) pullRequest(context.Context, string, string, int) (ghPR, error) {
	pr := ghPR{AuthorAssociation: "MEMBER", Merged: true}
	pr.Head.Repo.FullName, pr.Base.Repo.FullName = "loop/laundry-api", "loop/laundry-api"
	return pr, nil
}
func (q qaSource) pullFiles(context.Context, string, string, int) ([]ghFile, error) {
	return q.files, q.fileErr
}

func TestQAMRClassification(t *testing.T) {
	inside := []ghFile{{Filename: "automation/tests/a.spec.ts"}, {Filename: "automation/docs/test-catalog/x.md"}}
	cases := []struct {
		name  string
		files []ghFile
		want  bool
	}{
		{"all inside", inside, true},
		{"one outside", append(append([]ghFile{}, inside...), ghFile{Filename: "server/main.go"}), false},
		{"renamed in from outside", []ghFile{{Filename: "automation/a.go", PreviousFilename: "server/a.go"}}, false},
		{"renamed inside", []ghFile{{Filename: "automation/b.ts", PreviousFilename: "automation/a.ts"}}, true},
		{"a CI file inside", []ghFile{{Filename: "automation/.gitlab-ci.yml"}}, false},
		{"no files", nil, false},
	}
	for _, c := range cases {
		if got := qaMR(c.files, "automation", nil); got != c.want {
			t.Errorf("%s: qaMR answered %v; want %v", c.name, got, c.want)
		}
	}
	if qaMR(inside, "", nil) {
		t.Errorf("a repository without a directory has no QA merge request")
	}
	if qaMR(inside, "automation", map[string]bool{"automation/docs/test-catalog/x.md": true}) {
		t.Errorf("a file in the resolved CI set must not be QA")
	}

	ctx := context.Background()
	setup := func(t *testing.T) *MemStore {
		t.Helper()
		st := NewMemStore(1)
		af := AutoFix{TargetRepos: []string{"loop/laundry-api"}, AutomationRepos: []string{"loop/laundry-api"},
			AutomationDirs: map[string]string{"loop/laundry-api": "automation"}}
		if _, err := st.SetAutoFix(ctx, "p-1", af, "op@example.com", forgeTokens{GitHub: ""}); err != nil {
			t.Fatal(err)
		}
		unitAgentOn(t, st, "p-1")
		return st
	}
	jobs := func(st *MemStore, n string) []string {
		cards, _ := st.PRCards(ctx, "p-1")
		var out []string
		for _, c := range cards {
			if strings.Contains(c.DedupKey, "#"+n+":") {
				out = append(out, keyJob(c.DedupKey))
			}
		}
		return out
	}
	quiet := func(string, ...any) {}

	// Open: a QA merge request plans nothing and writes no row.
	st := setup(t)
	flow := &prFlow{st: st, gh: qaSource{files: inside}, logf: quiet}
	if got := flow.handle(ctx, prEvent(prTypeOpened, "laundry-api", 50)); got != flowDone {
		t.Fatalf("a QA merge request at open answered %v; want flowDone", got)
	}
	if j := jobs(st, "50"); len(j) != 0 {
		t.Errorf("a QA merge request at open planned %v; want nothing", j)
	}
	if st.hasReviewRowLocked("p-1", "loop/laundry-api", 50) {
		t.Errorf("a QA merge request at open got a review row")
	}
	// Merge after application code was pushed: a review at merge, comments only.
	flow.gh = qaSource{files: append(append([]ghFile{}, inside...), ghFile{Filename: "server/main.go"})}
	if got := flow.handle(ctx, prEvent(prTypeMerged, "laundry-api", 50)); got != flowDone {
		t.Fatalf("the merge answered %v; want flowDone", got)
	}
	if j := jobs(st, "50"); len(j) != 2 || !containsFold(j, prJobReviewerMerged) || !containsFold(j, prJobUnitTest) {
		t.Errorf("a merge that is no longer QA planned %v; want the review at merge and the unit test", j)
	}
	// Merge that is still QA: nothing.
	st = setup(t)
	flow = &prFlow{st: st, gh: qaSource{files: inside}, logf: quiet}
	if got := flow.handle(ctx, prEvent(prTypeMerged, "laundry-api", 51)); got != flowDone || len(jobs(st, "51")) != 0 {
		t.Errorf("a QA merge request at merge answered %v and planned %v; want flowDone and nothing", got, jobs(st, "51"))
	}
	// An application merge request at open is planned as before.
	flow.gh = qaSource{files: []ghFile{{Filename: "server/main.go"}}}
	if flow.handle(ctx, prEvent(prTypeOpened, "laundry-api", 52)); len(jobs(st, "52")) != 2 {
		t.Errorf("an application merge request at open planned %v; want the review and the e2e card", jobs(st, "52"))
	}
	// A transient read retries; a list that is too large is planned as an ordinary one.
	flow.gh = qaSource{fileErr: &ghError{Status: 502}}
	if got := flow.handle(ctx, prEvent(prTypeOpened, "laundry-api", 53)); got != flowRetry {
		t.Errorf("a transient file read answered %v; want flowRetry", got)
	}
	flow.gh = qaSource{fileErr: errTooManyFiles}
	if flow.handle(ctx, prEvent(prTypeOpened, "laundry-api", 54)); len(jobs(st, "54")) != 2 {
		t.Errorf("a file list that is too large planned %v; want an ordinary merge request's cards", jobs(st, "54"))
	}
}

func TestCatalogPathWithDir(t *testing.T) {
	epic := func(p string) automationPlan {
		return automationPlan{Decision: "catalog", Summary: "s",
			Epic: &automationEpic{Code: "PKGPPO", Title: "P", Path: p, Content: "# P"}}
	}
	none := map[string]bool{}
	if err := validAutomationPlanIn(epic("automation/docs/test-catalog/route/p.md"), none, none, true, "automation"); err != nil {
		t.Errorf("a path under the directory answered %v; want accepted", err)
	}
	for _, p := range []string{"docs/test-catalog/route/p.md", "automation/../docs/test-catalog/route/p.md", "server/docs/test-catalog/route/p.md"} {
		err := validAutomationPlanIn(epic(p), none, none, true, "automation")
		if err == nil || err.Error() != "the epic path is not under automation/docs/test-catalog/" {
			t.Errorf("%s answered %v; want the epic path is not under automation/docs/test-catalog/", p, err)
		}
	}
	if err := validAutomationPlanIn(epic("docs/test-catalog/route/p.md"), none, none, true, ""); err != nil {
		t.Errorf("without a directory the root path answered %v; want accepted", err)
	}
	if l := catalogLayout("automation"); !strings.Contains(l, "One file per epic: automation/docs/test-catalog/") {
		t.Errorf("the planner's layout does not name the directory: %q", l)
	}
	if catalogLayout("") != plannerCatalogLayout {
		t.Errorf("without a directory the layout changed")
	}
}
