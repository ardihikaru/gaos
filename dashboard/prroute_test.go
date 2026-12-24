package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func routeFiles(names ...string) []ghFile {
	out := make([]ghFile, len(names))
	for i, n := range names {
		out[i] = ghFile{Filename: n}
	}
	return out
}

// TC-1140 (D-135, docs/designs/pr-reviewer-split.md section 3.2).
func TestClassifyReviewerRuleTable(t *testing.T) {
	manyTS := make([]string, 20)
	for i := range manyTS {
		manyTS[i] = "web/c" + string(rune('a'+i)) + ".ts"
	}
	cases := []struct {
		name     string
		files    []ghFile
		kind     string
		autoDir  string
		autoRepo bool
		want     string
	}{
		{"frontend only", routeFiles("web/app.ts", "web/app.css"), "", "", false, roleReviewerFE},
		{"a go file under scripts is backend", routeFiles("scripts/x.go"), "", "", false, roleReviewerBE},
		{"one backend file among twenty frontend files is backend", routeFiles(append(manyTS, "svc/a.go")...), "", "", false, roleReviewerBE},
		{"a python suite under e2e is automation", routeFiles("e2e/test_login.py"), "", "", false, roleReviewerAuto},
		{"a workflow padded with frontend files is automation", routeFiles(".github/workflows/ci.yml", "a.ts", "b.ts", "c.ts"), "", "", false, roleReviewerAuto},
		{"a gitlab ci file is automation", routeFiles(".gitlab-ci.yml"), "", "", false, roleReviewerAuto},
		{"a Dockerfile is automation", routeFiles("Dockerfile"), "", "", false, roleReviewerAuto},
		{"a shell script under deploy is automation", routeFiles("deploy/run.sh"), "", "", false, roleReviewerAuto},
		{"docs only fall back to backend", routeFiles("README.md", "docs/a.html.md"), "", "", false, roleReviewerBE},
		{"an empty list falls back to backend", nil, "", "", false, roleReviewerBE},
		{"a tie between frontend and automation is frontend", routeFiles("x.ts", "tests/y.ts"), "", "", false, roleReviewerFE},
		{"more automation than frontend is automation", routeFiles("x.ts", "tests/y.ts", "tests/z.ts"), "", "", false, roleReviewerAuto},
		{"the automation directory is automation", routeFiles("qa/pages/login.ts"), "", "qa", false, roleReviewerAuto},
		{"a spec file is automation", routeFiles("web/login.spec.ts"), "", "", false, roleReviewerAuto},
		{"repository kind be decides outright", routeFiles("web/app.ts"), RepoKindBE, "", false, roleReviewerBE},
		{"an automation-only repository decides outright", routeFiles("pages/login.ts"), "", "", true, roleReviewerAuto},
		{"a renamed file counts by its old path when the new one is unclassified", []ghFile{{Filename: "notes.md", PreviousFilename: "svc/a.go"}}, "", "", false, roleReviewerBE},
		{"upper case paths classify the same", routeFiles("WEB/APP.TS"), "", "", false, roleReviewerFE},
	}
	for _, c := range cases {
		if got := classifyReviewer(c.files, c.kind, c.autoDir, c.autoRepo); got != c.want {
			t.Errorf("%s: classified %q; want %q", c.name, got, c.want)
		}
	}
}

// TC-1141: the card's role follows the event, the job key and the dedup key do not.
func TestPlanningUsesTheClassifiedReviewerRole(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ role, want string }{
		{roleReviewerFE, roleReviewerFE}, {roleReviewerBE, roleReviewerBE}, {roleReviewerAuto, roleReviewerAuto},
		{"", roleReviewerLegacy}, {"qa", roleReviewerLegacy}, {roleReviewerLegacy, roleReviewerLegacy},
	} {
		st := NewMemStore(1)
		ev := prEvent(prTypeOpened, "laundry-api", 42)
		ev.ReviewerRole = tc.role
		specs := prCardsFor(ev)
		if specs[0].Job != prJobReviewer || specs[0].Role != tc.want {
			t.Errorf("event role %q plans job %q role %q; want job %q role %q", tc.role, specs[0].Job, specs[0].Role, prJobReviewer, tc.want)
		}
		if _, _, _, err := st.PlanPullRequestCards(ctx, "p-1", ev); err != nil {
			t.Fatal(err)
		}
		found := false
		for _, tk := range st.tasks {
			if tk.DedupKey == ev.Key(prJobReviewer) {
				found = true
				if tk.Role != tc.want {
					t.Errorf("event role %q: the stored reviewer card has role %q; want %q", tc.role, tk.Role, tc.want)
				}
			}
		}
		if !found {
			t.Errorf("event role %q: no card under the legacy reviewer key %q", tc.role, ev.Key(prJobReviewer))
		}
	}
	// With no forge the flow reads nothing and leaves the role empty: the legacy reviewer.
	f := &prFlow{logf: func(string, ...any) {}}
	ev := prEvent(prTypeOpened, "laundry-api", 42)
	if out, stop := f.classifyReviewerRole(ctx, Master{}, &ev); stop || out != flowDone || ev.ReviewerRole != "" {
		t.Errorf("with no forge: outcome %v stop %t role %q; want done, no stop, no role", out, stop, ev.ReviewerRole)
	}
}

// TC-1142: BR-61 holds, and a pull request is never left without a review only because of its files.
func TestReviewerAssignmentFallback(t *testing.T) {
	ctx := context.Background()
	plan := func(assigned []string, role string, n int) (string, string) {
		st := NewMemStore(1)
		if _, err := st.SetAssigned(ctx, "p-1", assigned, true, testEmail); err != nil {
			t.Fatal(err)
		}
		ev := prEvent(prTypeOpened, "laundry-api", n)
		ev.ReviewerRole = role
		_, _, res, err := st.PlanPullRequestCards(ctx, "p-1", ev)
		if err != nil {
			t.Fatal(err)
		}
		for _, tk := range st.tasks {
			if tk.DedupKey == ev.Key(prJobReviewer) {
				return tk.Role, res.Skipped
			}
		}
		return "", res.Skipped
	}
	const (
		juno, pika, rune_, ember = "a-10", "a-16", "a-18", "a-5"
	)
	for _, c := range []struct {
		name     string
		assigned []string
		role     string
		want     string
		skipped  string
	}{
		{"the classified role is assigned", []string{pika}, roleReviewerFE, roleReviewerFE, ""},
		{"only the legacy seat is assigned: the card takes the legacy role", []string{juno}, roleReviewerFE, roleReviewerLegacy, ""},
		{"fe only assigned, a backend pull request: re-roled to fe", []string{pika}, roleReviewerBE, roleReviewerFE, ""},
		{"fe and auto assigned, a backend pull request: the first in order, fe", []string{rune_, pika}, roleReviewerBE, roleReviewerFE, ""},
		{"a legacy card with only fe assigned is re-roled to fe", []string{pika}, "", roleReviewerFE, ""},
		{"no reviewer role assigned: no card, the skip names the legacy role", []string{ember}, roleReviewerBE, "", skippedUnassigned + "pr-reviewer"},
	} {
		role, skipped := plan(c.assigned, c.role, 91)
		// The QA tool's e2e card is gated by these assignments too; only the reviewer's part of the skip is asserted.
		if role != c.want || strings.Contains(skipped, "pr-reviewer") != (c.skipped != "") {
			t.Errorf("%s: card role %q skipped %q; want %q skipped %q", c.name, role, skipped, c.want, c.skipped)
		}
	}
}

// TC-1143: every classified reviewer carries the baseline and its lens; the legacy one carries none,
// and the policy-evidence rule is the same for all.
func TestReviewContractNamesTheBaselineAndRoleLens(t *testing.T) {
	const baseline = "Always check authorisation, injection and secrets."
	lens := map[string]string{
		roleReviewerBE:   "Also check transactions and error handling.",
		roleReviewerFE:   "Also check accessibility, escaping and state, and in CI files workflow triggers",
		roleReviewerAuto: "Also check determinism, idempotence, and in CI files workflow triggers",
	}
	for _, lang := range []string{"en", "id"} {
		for _, role := range reviewerRoles {
			c := prReviewContractWith("t-1", "r-1", role, prReviewOpts{Lang: lang})
			wantLens, classified := lens[role]
			if classified != strings.Contains(c, baseline) || (classified && !strings.Contains(c, wantLens)) {
				t.Errorf("role %s lang %s: baseline/lens present is wrong (classified %t)", role, lang, classified)
			}
			for other, l := range lens {
				if other != role && strings.Contains(c, l) {
					t.Errorf("role %s lang %s carries the lens of %s", role, lang, other)
				}
			}
		}
	}
	plain := prReviewContractWith("t-1", "r-1", roleReviewerBE, prReviewOpts{Lang: "en"})
	strict := prReviewContractWith("t-1", "r-1", roleReviewerFE, prReviewOpts{Lang: "en", RequirePolicyEvidence: true})
	if strings.Contains(plain, "MANDATORY CODING POLICY EVIDENCE") || !strings.Contains(strict, "MANDATORY CODING POLICY EVIDENCE") {
		t.Error("the evidence rule must follow RequirePolicyEvidence alone, never the role")
	}
}

// TC-1144: a re-review keeps the role of the first reviewer card, and falls back when there is none.
func TestReReviewKeepsTheOriginalRoleOrFallsBack(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	ev := prEvent(prTypeOpened, "laundry-api", 91)
	ev.Org = "loop"
	ev.ReviewerRole = roleReviewerFE
	if _, _, _, err := st.PlanPullRequestCards(ctx, "p-1", ev); err != nil {
		t.Fatal(err)
	}
	id, _, err := st.PlanReReview(ctx, "p-1", "loop", "laundry-api", 91, 2)
	if err != nil || id == "" {
		t.Fatalf("re-review: %q, %v", id, err)
	}
	for _, tk := range st.tasks {
		if tk.ID == id && tk.Role != roleReviewerFE {
			t.Errorf("the re-review card has role %q; want the original %q", tk.Role, roleReviewerFE)
		}
	}
	// No original (a pruned card, a draft self-PR): the legacy reviewer.
	st2 := NewMemStore(1)
	id2, _, err := st2.PlanReReview(ctx, "p-1", "loop", "laundry-api", 92, 2)
	if err != nil || id2 == "" {
		t.Fatalf("re-review without an original: %q, %v", id2, err)
	}
	for _, tk := range st2.tasks {
		if tk.ID == id2 && tk.Role != roleReviewerLegacy {
			t.Errorf("a re-review with no original has role %q; want %q", tk.Role, roleReviewerLegacy)
		}
	}
}

// TC-1145: every reviewer role runs the whole review path; a missed role-literal site would fail here.
func TestEveryReviewerRoleRunsTheWholeReviewPath(t *testing.T) {
	for _, role := range reviewerRoles {
		if !isPRReviewerRole(role) {
			t.Errorf("%s is not a reviewer role", role)
		}
		if _, ok := roles[role]; !ok {
			t.Errorf("%s has no Role record", role)
		}
		seat := false
		for _, a := range agents {
			seat = seat || a.Role == role
		}
		if !seat {
			t.Errorf("%s has no agent seat", role)
		}
		key := "loop/laundry-api#9:pr-reviewer"
		cache := &prContextCache{}
		oldReady := prContextReady
		prContextReady = func(k string) bool { _, ok := cache.get(k); return ok }
		task := TaskRecord{ID: "t-1", Role: role, DedupKey: key, Labels: []string{LabelPRReviewAuto}}
		if parts := prPacketParts(cache, task); len(parts) == 0 {
			t.Errorf("%s: the reviewer packet has no pull request part", role)
		}
		if apiContextReady(&task) {
			t.Errorf("%s: a reviewer started before its context was ready", role)
		}
		cache.put(key, prContext{Title: "A change"})
		if !apiContextReady(&task) {
			t.Errorf("%s: a reviewer with its context ready still waits", role)
		}
		prContextReady = oldReady
		if c := contractsFor(string(TaskKindImplement), "t-1", "r-1", role); !strings.Contains(c, PRReviewFence) {
			t.Errorf("%s: the reply contract is not the reviewer's", role)
		}
	}
	if isPRReviewerRole("qa") || isPRReviewerRole("") {
		t.Error("a non-reviewer role passed isPRReviewerRole")
	}
	if got := (VendorPolicy{Mode: VendorModeMixed, Roles: map[string]string{roleReviewerLegacy: VendorAntigravity}}).VendorFor(roleReviewerFE); got != VendorAntigravity {
		t.Errorf("a classified reviewer with no vendor entry runs on %q; want the legacy reviewer's %q", got, VendorAntigravity)
	}
}

// TC-1146: no code compares a role to the legacy reviewer by literal; isPRReviewerRole is the one test.
func TestNoStrayPRReviewerLiteral(t *testing.T) {
	stray := regexp.MustCompile(`(==|!=)\s*"pr-reviewer"|case\s+"pr-reviewer"\s*:`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if stray.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "//") {
				t.Errorf("%s:%d compares a role to the legacy reviewer by literal; use isPRReviewerRole: %s", f, i+1, strings.TrimSpace(line))
			}
		}
	}
}

// filesPR is a forge whose pull requests change the given files; it counts the reads of them.
type filesPR struct {
	countingPR
	files []ghFile
	reads *int
}

func (f filesPR) pullFiles(context.Context, string, string, int) ([]ghFile, error) {
	*f.reads++
	return f.files, nil
}

// TC-1477 (D-166): the kind automation decides the reviewer, the policy and the merge without the changed files.
func TestTheAutomationKindRoutesEveryPullRequestToTheAutomationReviewer(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	if _, err := st.SetUnitTestAgent(ctx, "p-1", true, testEmail); err != nil {
		t.Fatal(err)
	}
	merges := func(n int) int {
		planned, _, _, err := st.PlanPullRequestCards(ctx, "p-1", prEvent(prTypeMerged, "laundry-api", n))
		if err != nil {
			t.Fatal(err)
		}
		return len(planned)
	}
	reads := 0
	f := &prFlow{st: st, gh: filesPR{countingPR{pr: openPR(), calls: new(int)}, routeFiles("db/seed.sql", "tools/load.py"), &reads},
		ctx: &prContextCache{}, logf: func(string, ...any) {}}
	classify := func() string {
		ev := prEvent(prTypeOpened, "laundry-api", 5)
		if _, stop := f.classifyReviewerRole(ctx, masterOf(t, st, "p-1"), &ev); stop {
			t.Fatal("the classification stopped the event")
		}
		return ev.ReviewerRole
	}

	// The control: with no kind the same files go to the backend reviewer and the merge plans its card.
	if got := classify(); got != roleReviewerBE || reads != 1 {
		t.Fatalf("with no kind: reviewer %q after %d file reads; want %q after 1, or this test proves nothing", got, reads, roleReviewerBE)
	}
	if n := merges(3); n != 1 {
		t.Fatalf("with no kind a merge planned %d cards; want its unit-test card, or this test proves nothing", n)
	}

	if _, err := st.SetRepoKind(ctx, "p-1", "loop/laundry-api", RepoKindAuto, testEmail); err != nil {
		t.Fatal(err)
	}
	reads = 0
	if got := classify(); got != roleReviewerAuto || reads != 0 {
		t.Errorf("an automation repository's reviewer is %q after %d file reads; want %q after none", got, reads, roleReviewerAuto)
	}
	_, kind, auto := f.repoKind(ctx, "loop", "laundry-api")
	for _, role := range []string{roleReviewerAuto, roleReviewerLegacy, roleReviewerBE} {
		if got := policyKindFor(kind, auto, role); got != policyKindAuto {
			t.Errorf("an automation repository's policy for role %q is %q; want %q", role, got, policyKindAuto)
		}
	}
	if n := merges(4); n != 0 {
		t.Errorf("an automation repository's merge planned %d cards; want no unit-test card", n)
	}
	m := masterOf(t, st, "p-1")
	m.AutoFix.TargetRepos = []string{"loop/laundry-api"}
	if unitFixTarget(m, "loop/laundry-api") {
		t.Error("an automation repository is a unit fix target")
	}
	// No revision round and no review fix, on a product that has both on.
	fix := unitAF()
	fix.TargetRepos, fix.ReviseCap, fix.ReviewFixHeads = []string{defRepo}, 1, []string{"feat/*"}
	refusals := func(kind string) (string, string) {
		s, pid := unitStore(t)
		s.mu.Lock()
		pm := s.masterPtr(pid)
		pm.AutoFix, pm.RepoKinds = fix, map[string]string{strings.ToLower(defRepo): kind}
		s.mu.Unlock()
		return s.RevisionRefusal(ctx, pid, defRepo, 1), s.ReviewPlanRefusal(ctx, pid, defRepo, "feat/a")
	}
	if rev, plan := refusals(RepoKindBE); rev != "" || plan != "" {
		t.Fatalf("a backend fix target is refused (%q, %q), or this test proves nothing", rev, plan)
	}
	if rev, plan := refusals(RepoKindAuto); rev != ReviseNotTarget || plan != "; repository not a fix target" {
		t.Errorf("an automation repository's revision round answers %q and its review fix %q; want both refused", rev, plan)
	}
	staging := PREvent{Type: prTypeStaging, Org: "loop", Repo: "laundry-api", Commit: "abc"}
	if out := withRepoKind(m, staging, []prCardSpec{{Job: "x"}}); len(out) != 1 || len(out[0].Labels) != 0 {
		t.Errorf("an automation repository's staging run is labelled %+v; want no e2e-kind label", out)
	}
	if lv := createLevels(m, RepoKindAuto); len(lv) != 0 {
		t.Errorf("an automation repository's deploy creates %v; want nothing", lv)
	}

	// The kinds be and fe still win over the auto-fix form's list.
	listed := Master{AutoFix: AutoFix{AutomationRepos: []string{"loop/laundry-api"}}}
	if !automationRepo(listed, "Loop/Laundry-API") || automationRepo(Master{}, "loop/laundry-api") {
		t.Error("automationRepo must follow the auto-fix form's list when there is no kind")
	}
	if got := classifyReviewer(nil, RepoKindBE, "", automationRepo(listed, "loop/laundry-api")); got != roleReviewerBE {
		t.Errorf("kind be on a listed repository gives %q; want %q", got, roleReviewerBE)
	}

	// A monorepo: a directory added later means application code too, so the files decide again.
	withAutomationDir(st, "loop/laundry-api", "e2e")
	reads = 0
	if got := classify(); got != roleReviewerBE || reads != 1 {
		t.Errorf("a monorepo's reviewer is %q after %d file reads; want %q, from its files", got, reads, roleReviewerBE)
	}
	if _, kind, auto := f.repoKind(ctx, "loop", "laundry-api"); auto || policyKindFor(kind, auto, roleReviewerBE) != "" {
		t.Errorf("a monorepo of kind %q still gets the automation policy", kind)
	}
	if n := merges(6); n != 1 {
		t.Errorf("a monorepo's merge planned %d cards; want its unit-test card", n)
	}
}
