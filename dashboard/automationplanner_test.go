package main

// D-111, the automation planner (docs/designs/notify-links-contacts-automation-planner.md §7).

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TC-929: an e2e card with no case hands over to the planner, and waits on it.
func TestAnE2ECardWithNoCaseHandsOverToThePlanner(t *testing.T) {
	ctx := context.Background()
	qa := &fakeQAJobs{statuses: []string{"succeeded"}}
	r, st, _, e2e := e2eFixture(t, qa, "no case named here")
	r.Tick(ctx)
	key := plannerKey("p-1", "pr:loop/laundry-api#50")
	var planner TaskRecord
	for _, tk := range st.tasks {
		if tk.DedupKey == key {
			planner = tk
		}
	}
	if planner.ID != plannerCardID("p-1", "pr:loop/laundry-api#50") || planner.Role != jobAutomationPlanner {
		t.Fatalf("no planner card was planned for the pull request, got %+v", planner)
	}
	card, _ := st.APICardGet(ctx, "p-1", e2e, "", "")
	if card.Status != StatusBlocked || card.BlockReason != "automation planner "+planner.ID+" is deciding the case" {
		t.Errorf("the e2e card is %s %q; want BLOCKED waiting on the planner", card.Status, card.BlockReason)
	}
	if len(qa.started) != 0 {
		t.Errorf("no job may start without a case: %v", qa.started)
	}
	// Released while the planner is open: it waits again, and no second planner is planned.
	if reason, handed := r.handToPlanner(ctx, "p-1", card); !handed || !strings.Contains(reason, planner.ID) {
		t.Errorf("a release while the planner is open must wait on it, got %q %v", reason, handed)
	}
	// The planner named a case, and a person released the card: that case starts.
	st.mu.Lock()
	st.taskByIDLocked(e2e).BlockReason = plannedReason("CART-12", "create", "")
	st.mu.Unlock()
	if c, m, _ := plannedCaseFromReason(plannedReason("CART-12", "create", "")); c != "CART-12" || m != "create" {
		t.Errorf("the planned reason reads back as %q %q", c, m)
	}
	if c, m, n := plannedCaseFromReason(plannedReason("CART-12", "update", "the filter is new")); c != "CART-12" || m != "update" || n != "the filter is new" {
		t.Errorf("an update's note must survive in the reason, got %q %q %q", c, m, n)
	}
	if c, _, _ := plannedCaseFromReason("the QA tool said qa-planned case:X mode:create"); c != "" {
		t.Error("a planned case is read only from the reason's start")
	}
	// An assigned product without the role: the planner is not started and today's reason stays.
	st2 := NewMemStore(1)
	st2.mu.Lock()
	m := st2.masterPtr("p-1")
	m.AssignedSet, m.Assigned = true, nil
	st2.mu.Unlock()
	if _, created, res, _ := st2.PlanAutomationPlanner(ctx, "p-1", "pr:loop/x#1", "", 1); created || res.Skipped != "unassigned:automation-planner" {
		t.Errorf("an unassigned role must refuse the planner, got created=%v skipped=%q", created, res.Skipped)
	}
	// The open-card cap is Brain Town's, not the planner's (v0.74.2): a full GAOS_PR_MAX_OPEN refuses
	// nothing here.
	t.Setenv("GAOS_PR_MAX_OPEN", "1")
	if _, created, res, _ := NewMemStore(1).PlanAutomationPlanner(ctx, "p-1", "task:RUN-9", "", 1); !created {
		t.Errorf("a full open-card cap must not refuse the planner, got skipped=%q", res.Skipped)
	}
	// The daily cap.
	t.Setenv("GAOS_PLANNER_DAILY", "1")
	st3 := NewMemStore(1)
	if _, created, _, _ := st3.PlanAutomationPlanner(ctx, "p-1", "pr:loop/x#1", "", 100); !created {
		t.Fatal("the first planner of the day must be planned")
	}
	if _, created, res, _ := st3.PlanAutomationPlanner(ctx, "p-1", "pr:loop/x#2", "", 200); created || res.Skipped != "daily" {
		t.Errorf("GAOS_PLANNER_DAILY=1 must refuse a second planner the same day, got created=%v skipped=%q", created, res.Skipped)
	}
}

// TC-930: the plan's rules.
func TestTheAutomationPlanIsValidated(t *testing.T) {
	epics := map[string]bool{"PKGRM": true}
	cases := map[string]bool{"TC-PKGRM-001": false, "TC-PKGRM-002": true}
	epic := func(code, path, content string) *automationEpic {
		return &automationEpic{Code: code, Title: "Package procedures", Path: path, Content: content}
	}
	ok := "docs/test-catalog/route-backend/package-ppo.md"
	for _, c := range []struct {
		name   string
		p      automationPlan
		fromPR bool
		want   string
	}{
		{"catalog", automationPlan{Decision: "catalog", Epic: epic("PKGPPO", ok, "# x"), Summary: "s"}, false, ""},
		{"catalog old code", automationPlan{Decision: "catalog", Epic: epic("PKGRM", ok, "# x"), Summary: "s"}, false, "not a new code"},
		{"catalog bad path", automationPlan{Decision: "catalog", Epic: epic("PKGPPO", "docs/../.github/workflows/x.md", "# x"), Summary: "s"}, false, "docs/test-catalog"},
		{"catalog outside", automationPlan{Decision: "catalog", Epic: epic("PKGPPO", ".github/workflows/x.yml", "# x"), Summary: "s"}, false, "docs/test-catalog"},
		{"catalog empty", automationPlan{Decision: "catalog", Epic: epic("PKGPPO", ok, ""), Summary: "s"}, false, "empty or too long"},
		{"catalog secret", automationPlan{Decision: "catalog", Epic: epic("PKGPPO", ok, "token ghp_0123456789abcdefghijABCDEFGHIJ012345"), Summary: "s"}, false, "credential"},
		{"automate create", automationPlan{Decision: "automate", Automate: &automationAutomate{CaseCode: "TC-PKGRM-001", Mode: "create"}, Summary: "s"}, true, ""},
		{"automate create automated", automationPlan{Decision: "automate", Automate: &automationAutomate{CaseCode: "TC-PKGRM-002", Mode: "create"}, Summary: "s"}, true, "already automated"},
		{"automate update", automationPlan{Decision: "automate", Automate: &automationAutomate{CaseCode: "TC-PKGRM-002", Mode: "update", Note: "n"}, Summary: "s"}, true, ""},
		{"automate update no note", automationPlan{Decision: "automate", Automate: &automationAutomate{CaseCode: "TC-PKGRM-002", Mode: "update"}, Summary: "s"}, true, "note"},
		{"automate unknown", automationPlan{Decision: "automate", Automate: &automationAutomate{CaseCode: "TC-X-001", Mode: "create"}, Summary: "s"}, true, "unknown case"},
		{"automate bundle", automationPlan{Decision: "automate", Automate: &automationAutomate{CaseCode: "TC-PKGRM-001", Mode: "create"}, Summary: "s"}, false, "pull request's planner"},
		{"none", automationPlan{Decision: "none", Summary: "s"}, false, ""},
		{"none with epic", automationPlan{Decision: "none", Epic: epic("PKGPPO", ok, "# x"), Summary: "s"}, false, "no epic"},
		{"no summary", automationPlan{Decision: "none"}, false, "summary"},
		{"bad decision", automationPlan{Decision: "link", Summary: "s"}, false, "catalog, automate or none"},
	} {
		err := validAutomationPlan(c.p, epics, cases, c.fromPR)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: got %v, want an error naming %q", c.name, err, c.want)
		}
	}
	if _, err := parseAutomationPlan("no block"); err == nil {
		t.Error("a reply with no plan block must be unreadable")
	}
}

// fakeCatalog records what the catalog write did.
type fakeCatalog struct {
	private, exists, risky bool
	pushOnly               bool // a secret-using workflow on push and pull_request only
	found                  bool
	refused                error
	refs, prs, messages    []string
}

func (f *fakeCatalog) head(context.Context, string, string, string) (string, string, error) {
	return "main", "sha0", f.refused
}
func (f *fakeCatalog) repoPrivate(context.Context, string, string) (bool, error) {
	return f.private, nil
}
func (f *fakeCatalog) commit(context.Context, string, string, string) (ghCommit, error) {
	return ghCommit{Tree: "t0"}, nil
}
func (f *fakeCatalog) treeEntry(context.Context, string, string, string, string) (ghTreeEntry, error) {
	return ghTreeEntry{Exists: f.exists}, nil
}
func (f *fakeCatalog) workflows(context.Context, string, string, string) (map[string]string, []string, error) {
	if f.risky {
		return map[string]string{".github/workflows/ci.yml": "on: [pull_request_target]\njobs:\n  a:\n    steps:\n      - run: echo ${{ secrets.TOKEN }}\n"}, nil, nil
	}
	if f.pushOnly {
		return map[string]string{".github/workflows/e2e.yml": "on:\n  pull_request:\n  push:\n    branches: [main]\njobs:\n  a:\n    steps:\n      - run: echo ${{ secrets.TOKEN }}\n"}, nil, nil
	}
	return map[string]string{}, nil, nil
}
func (f *fakeCatalog) createBlob(context.Context, string, string, string) (string, error) {
	return "b", nil
}
func (f *fakeCatalog) createTree(context.Context, string, string, string, []ghTreeItem) (string, error) {
	return "t", nil
}
func (f *fakeCatalog) createCommit(_ context.Context, _, _, message, _, _ string) (string, error) {
	f.messages = append(f.messages, message)
	return "c", nil
}
func (f *fakeCatalog) createCatalogRef(_ context.Context, _, _, branch, _ string, _ []string) error {
	f.refs = append(f.refs, branch)
	return nil
}
func (f *fakeCatalog) findPR(context.Context, string, string, string) (int, string, bool, error) {
	if f.found || len(f.prs) > 0 {
		return 7, "https://github.com/acme/route-automation/pull/7", true, nil
	}
	return 0, "", false, nil
}
func (f *fakeCatalog) createPR(_ context.Context, _, _, title, _, _, _ string) (int, string, error) {
	f.prs = append(f.prs, title)
	return 7, "https://github.com/acme/route-automation/pull/7", nil
}
func (f *fakeCatalog) addLabels(context.Context, string, string, int, []string) error { return nil }

// The forge write surface (D-115): the fake's own primitives, through the GitHub write's helper.
func (f *fakeCatalog) fileEntry(ctx context.Context, owner, repo, sha, path string) (ghTreeEntry, error) {
	return f.treeEntry(ctx, owner, repo, sha, path)
}
func (f *fakeCatalog) ciFiles(ctx context.Context, owner, repo, sha string) (string, map[string]string, []string, error) {
	files, unreadable, err := f.workflows(ctx, owner, repo, sha)
	return ciFileKindGitHub, files, unreadable, err
}
func (f *fakeCatalog) commitFiles(ctx context.Context, owner, repo string, fw FileWrite) (string, bool, error) {
	return ghCommitFilesFromPrimitives(ctx, f, owner, repo, fw)
}

// TC-931: what the planner's reply does, the catalog write's guards, the handoff and the model pin.
func TestTheAutomationPlannerAfterRun(t *testing.T) {
	ctx := context.Background()
	e := automationEpic{Code: "PKGPPO", Title: "Package procedures", Path: "docs/test-catalog/route-backend/package-ppo.md", Content: "# x"}
	repos := []string{"acme/route-automation"}
	// The catalog write's refusals, in order.
	for _, c := range []struct {
		f     *fakeCatalog
		repos []string
		want  string
	}{
		{&fakeCatalog{private: true}, nil, "catalog-no-repo"},
		{&fakeCatalog{private: false}, repos, "catalog-public"},
		{&fakeCatalog{private: true, exists: true}, repos, "catalog-file-exists"},
		{&fakeCatalog{private: true, risky: true}, repos, "ci-secrets"},
	} {
		if _, err := openCatalogPR(ctx, c.f, c.repos, e, "s", nil); err == nil || err.Error() != c.want {
			t.Errorf("want %s, got %v", c.want, err)
		}
		if len(c.f.refs) != 0 {
			t.Errorf("%s: a refused write created a branch %v", c.want, c.f.refs)
		}
	}
	// A secret-using workflow on push and pull_request only does not refuse (v0.74.3): the commit
	// carries "[skip ci]", which GitHub honours for both.
	f := &fakeCatalog{private: true, pushOnly: true}
	u, err := openCatalogPR(ctx, f, repos, e, "s", []string{"https://github.com/acme/route-backend/pull/9"})
	if err != nil || u == "" || len(f.refs) != 1 || f.refs[0] != "gaos/catalog-pkgppo" || len(f.prs) != 1 {
		t.Fatalf("the catalog write: %q %v refs %v prs %v", u, err, f.refs, f.prs)
	}
	if len(f.messages) != 1 || !strings.HasSuffix(f.messages[0], " [skip ci]") {
		t.Errorf("the catalog commit must carry [skip ci], got %v", f.messages)
	}
	if _, err := openCatalogPR(ctx, f, repos, e, "s", nil); err != nil || len(f.refs) != 1 {
		t.Errorf("a second write for the same epic must reuse the open pull request, refs %v err %v", f.refs, err)
	}
	// The ref guards never cross.
	w := &ghWriter{}
	if err := w.createRef(ctx, "acme", "route-automation", "gaos/catalog-x", "s"); err == nil {
		t.Error("createRef must refuse a gaos/catalog- branch")
	}
	if err := w.createCatalogRef(ctx, "acme", "route-automation", "gaos/fix-x", "s", repos); err == nil {
		t.Error("createCatalogRef must refuse a gaos/fix- branch")
	}
	if err := w.createCatalogRef(ctx, "acme", "route-backend", "gaos/catalog-x", "s", repos); err == nil {
		t.Error("createCatalogRef must refuse a repository that is not an automation repository")
	}
	// afterRun on a pull request's planner: each outcome leaves the e2e card BLOCKED.
	for _, c := range []struct {
		reply      string
		wantPlan   string
		wantE2E    string
		wantStatus string
		wantKind   string
	}{
		{"```" + AutomationPlanFence + "\n" + `{"decision":"none","summary":"covered"}` + "\n```", "none: nothing to automate", "found nothing to automate", StatusDone, KindAutomationRoutine},
		{"```" + AutomationPlanFence + "\n" + `{"decision":"automate","automate":{"caseCode":"TC-OUTREG-004","mode":"create"},"summary":"s"}` + "\n```", "automate: TC-OUTREG-004 create", "qa-planned case:TC-OUTREG-004 mode:create", StatusDone, KindAutomationRoutine},
		{"```" + AutomationPlanFence + "\n" + `{"decision":"catalog","epic":{"code":"PKGPPO","title":"P","path":"docs/test-catalog/route-backend/p.md","content":"# P"},"summary":"s"}` + "\n```", "catalog: catalog-no-writer", "the automation planner failed (catalog: catalog-no-writer)", StatusFailed, KindAutomationPlanned},
		{"no block at all", "automation-plan-unreadable", "the automation planner failed", StatusFailed, ""},
	} {
		qa := &fakeQAJobs{statuses: []string{"succeeded"}}
		r, st, _, e2e := e2eFixture(t, qa, "no case named here")
		r.Tick(ctx)
		var pid string
		for _, tk := range st.tasks {
			if tk.Role == jobAutomationPlanner {
				pid = tk.ID
			}
		}
		walkTo(t, st, pid, StatusReview)
		var lines []string
		ap := &automationPlanner{st: qaCatalogStore{st}, logf: func(string, ...any) {},
			notify: func(_ context.Context, _ TaskRecord, kind, text string) { lines = append(lines, kind+" "+text) }}
		pc, _ := st.APICardGet(ctx, "p-1", pid, "", "")
		ap.afterRun(ctx, pc, c.reply)
		done, _ := st.APICardGet(ctx, "p-1", pid, "", "")
		if done.Status != c.wantStatus || !strings.HasPrefix(done.BlockReason, c.wantPlan) {
			t.Errorf("reply %.40q: the planner is %s %q; want %s %q", c.reply, done.Status, done.BlockReason, c.wantStatus, c.wantPlan)
		}
		card, _ := st.APICardGet(ctx, "p-1", e2e, "", "")
		if card.Status != StatusBlocked || !strings.Contains(card.BlockReason, c.wantE2E) {
			t.Errorf("reply %.40q: the e2e card is %s %q; want BLOCKED with %q", c.reply, card.Status, card.BlockReason, c.wantE2E)
		}
		if c.wantKind != "" && (len(lines) != 1 || !strings.HasPrefix(lines[0], c.wantKind+" ")) {
			t.Errorf("reply %.40q: want one %s line, got %v", c.reply, c.wantKind, lines)
		}
	}
	// The test planner hands a bundle over.
	st := bundleStore(t, "loop/laundry-api#1")
	st.ApplyBundleLinks(ctx, "p-1", keyOf("loop/laundry-api#1"), prTemplate{Present: true, TaskCode: "RUN-1"}, 1)
	card, _, _, err := st.PlanBundleCard(ctx, "p-1", "task:RUN-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	walkTo(t, st, card.ID, StatusReview)
	tp := &testPlanner{st: qaCatalogStore{st}, qa: fakeProposer{sent: new([]caseProposalIn), err: errors.New("unused"), codes: map[string]bool{}}, logf: func(string, ...any) {}}
	c, _ := st.APICardGet(ctx, "p-1", card.ID, "", "")
	tp.afterRun(ctx, c, "```"+TestPlanFence+"\n"+`{"cases":[{"action":"handoff","note":"no epic covers package procedures"}]}`+"\n```")
	done, _ := st.APICardGet(ctx, "p-1", card.ID, "", "")
	if done.Status != StatusDone || !strings.HasPrefix(done.BlockReason, "handed to the automation planner ") {
		t.Errorf("a handoff must end the test planner DONE naming the planner, got %s %q", done.Status, done.BlockReason)
	}
	var handed TaskRecord
	for _, tk := range st.tasks {
		if tk.DedupKey == plannerKey("p-1", "task:RUN-1") {
			handed = tk
		}
	}
	if handed.ID == "" || handoffNoteOf(handed.Title) != "no epic covers package procedures" {
		t.Errorf("the handoff must plan the bundle's planner with the note, got %+v", handed)
	}
	// The model pin.
	st.mu.Lock()
	_, model := st.vendorForLocked("p-1", jobAutomationPlanner)
	_, other := st.vendorForLocked("p-1", "test-planner")
	st.mu.Unlock()
	if model != "claude-opus-5-5" || other != "" {
		t.Errorf("the planner runs on claude-opus-5-5 and no other role changes, got %q and %q", model, other)
	}
	t.Setenv("GAOS_MODEL_AUTOMATION_PLANNER", "claude-sonnet-5-5")
	if plannerModel() != "claude-sonnet-5-5" {
		t.Error("GAOS_MODEL_AUTOMATION_PLANNER overrides the planner's model")
	}
	t.Setenv("GAOS_MODEL_AUTOMATION_PLANNER", "Bad Model!")
	if plannerModel() != "claude-opus-5-5" {
		t.Error("a malformed override is ignored")
	}
}
