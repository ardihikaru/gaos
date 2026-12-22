package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A review with a catalog, end to end (D-152, docs/designs/policy-proposals.md §4).

const (
	goodFinding = "1. svc/a.go:5 [GO-1] — bad (medium).\n   Reason: r.\n   Reference: https://docs.example.test/p#go-1\n   ```go\n   x()\n   ```"
	gapFinding  = "2. svc/a.go:9 [GENERAL] — a race (critical).\n   Reason: r.\n   Proposed Policy: Lock before reading\n   ```go\n   lock()\n   ```"
)

type gapEnv struct {
	rv    *prReviewer
	st    *MemStore
	card  TaskRecord
	fp    *fakePoster
	rd    *fakeReader
	told  []string
	alert int
	low   int
}

func newGapEnv(t *testing.T) *gapEnv {
	t.Helper()
	e := &gapEnv{fp: &fakePoster{}, rd: &fakeReader{pr: authoredBy("someone"), self: "gaos-bot"}}
	e.rv, e.st, e.card = inlineReviewer(t, e.fp)
	e.rv.rd = e.rd
	e.rv.cache.put(e.card.DedupKey, prContext{HeadSHA: rvHead, PolicyRequired: true, PolicyDocsBase: "https://docs.example.test",
		PolicyKind: policyKindBE, PolicyIDs: map[string]string{"GO-1": "medium"}})
	e.rv.tell = func(_ context.Context, _ TaskRecord, kind, text string) { e.told = append(e.told, kind+": "+text) }
	e.rv.alert = func(context.Context, TaskRecord, string, string) { e.alert++ }
	e.rv.lowFix = func(context.Context, TaskRecord, string, string, int, ghPR, string) string { e.low++; return "" }
	return e
}

func (e *gapEnv) run(sev, body string) TaskRecord {
	e.rv.afterRun(context.Background(), e.now(), prReplyOf(sev, body))
	return e.now()
}

func (e *gapEnv) now() TaskRecord {
	e.st.mu.RLock()
	defer e.st.mu.RUnlock()
	return e.st.taskByIDLocked(e.card.ID).Clone()
}

// again puts the card back to where its run ended, as a restart of a failed card does.
func (e *gapEnv) again() {
	e.st.mu.Lock()
	defer e.st.mu.Unlock()
	t := e.st.taskByIDLocked(e.card.ID)
	t.Status, t.BlockReason = StatusReview, ""
}

func (e *gapEnv) proposals(t *testing.T) []PolicyProposal { return mustProposals(t, e.st) }

// TC-1345
func TestAGapStaysInGAOS(t *testing.T) {
	e := newGapEnv(t)
	c := e.run("critical", gapFinding)
	if len(e.fp.posted) != 1 || !strings.HasPrefix(e.fp.posted[0], "No coding policy violation found.") || e.fp.events[0] != ghEventComment ||
		strings.Contains(e.fp.posted[0], "race") || !strings.Contains(e.fp.posted[0], "sev=none") {
		t.Fatalf("posted %q as %v", e.fp.posted, e.fp.events)
	}
	if c.Status != StatusDone || !hasLabel(c.Labels, labelFamilySeverity+":none") || e.alert+e.low != 0 {
		t.Errorf("the card is %s %v, %d alert(s), %d fix(es)", c.Status, c.Labels, e.alert, e.low)
	}
	ps := e.proposals(t)
	if len(ps) != 1 || ps[0].Title != "Lock before reading" || ps[0].Occurrences[0].Commit != rvHead || ps[0].Occurrences[0].Card != c.ID {
		t.Fatalf("proposals %+v", ps)
	}
	if len(e.told) != 1 || e.told[0] != "policy:proposal: Policy proposals: PP-1 (critical) new" {
		t.Errorf("told %v", e.told)
	}
	// A covered finding beside it is posted as today, and counts alone.
	e = newGapEnv(t)
	if c := e.run("critical", goodFinding+"\n"+gapFinding); e.fp.events[0] != ghEventRequestChanges || c.Status != StatusDone || !strings.Contains(e.fp.posted[0], "sev=medium") || strings.Contains(e.fp.posted[0], "race") {
		t.Errorf("posted %q as %v, card %s", e.fp.posted, e.fp.events, c.Status)
	}
	// The next pull request with the same gap is told again.
	seen := recordGaps(t, e.st, gapSource("other", 99), policyGap{Cited: citeGeneral, Title: "lock before reading", Severity: "high", Path: "b.go", Line: 1})
	if got := gapsLine(seen); got != "Policy proposals: PP-1 (high) seen again" {
		t.Errorf("a second pull request is told %q", got)
	}
}

// TC-1346
func TestWhatHoldsACardWithAGap(t *testing.T) {
	agent := authoredBy("agent-account")
	agent.Labels = append(agent.Labels, struct {
		Name string `json:"name"`
	}{LabelAIAssisted})

	e := newGapEnv(t)
	e.rd.pr = agent
	held := false
	e.rv.gh = posterFunc(func(string) error { held = hasLabel(e.now().Labels, LabelPRReviewNeedsManual); return nil })
	if c := e.run("critical", gapFinding); !held || c.Status != StatusReview || !reviewPosted(c.BlockReason) || e.alert != 0 {
		t.Errorf("an agent's pull request: held before the post %v, card %s %q", held, c.Status, c.BlockReason)
	}
	e = newGapEnv(t)
	e.rd.pr = agent
	e.run("critical", gapFinding)
	if strings.Contains(e.fp.posted[0], "critical") {
		t.Errorf("the pull request tells that something was withheld: %q", e.fp.posted[0])
	}
	// A failed post can be started again.
	e = newGapEnv(t)
	e.rd.pr, e.fp.err = agent, &ghError{Status: 500}
	if c := e.run("critical", gapFinding); c.Status != StatusFailed {
		t.Errorf("a failed post left the card %s", c.Status)
	}
	e.fp.err = nil
	e.again()
	if c := e.run("critical", gapFinding); len(e.fp.posted) != 2 || c.Status != StatusReview {
		t.Errorf("the second try posted %d time(s), card %s", len(e.fp.posted), c.Status)
	}

	// An author who cannot be read may be an agent.
	e = newGapEnv(t)
	e.rd.prErr = errors.New("down")
	if c := e.run("critical", gapFinding); len(e.fp.posted) != 1 || c.Status != StatusReview || !hasLabel(c.Labels, LabelPRReviewNeedsManual) {
		t.Errorf("an unreadable author: posted %d, card %s %v", len(e.fp.posted), c.Status, c.Labels)
	}
	// GAOS stopped between the hold and the post: the boot sweep posts, and the card stays held.
	e = newGapEnv(t)
	e.rd.pr = agent
	if _, err := e.st.HoldReview(context.Background(), "p-1", e.card.ID, reasonGapHeld); err != nil {
		t.Fatal(err)
	}
	e.st.mu.Lock()
	run := runIDFor(e.card.ID, 1)
	e.st.runs = append(e.st.runs, TaskRunRecord{ID: run, TaskID: e.card.ID, DeskID: e.card.DeskID, Attempt: 1, Status: RunStatusExited, StartedAt: 1000, EndedAt: 1060})
	e.st.recordHandoff(ArtifactRecord{ID: run + "-reply", Kind: ArtifactReply, TaskID: e.card.ID, DeskID: e.card.DeskID, RunID: run, Attempt: 1, Body: prReplyOf("critical", gapFinding)})
	e.st.mu.Unlock()
	for i := 0; i < 2; i++ {
		e.rv.resumeReviews(context.Background())
	}
	if c := e.now(); len(e.fp.posted) != 1 || c.Status != StatusReview || !reviewPosted(c.BlockReason) || !hasLabel(c.Labels, LabelPRReviewNeedsManual) {
		t.Errorf("after a restart: posted %d, card %s %q", len(e.fp.posted), c.Status, c.BlockReason)
	}

	// An attempt to instruct the reviewer: nothing is posted, its gaps are kept.
	e = newGapEnv(t)
	c := e.run("critical", goodFinding+"\n"+gapFinding+"\n3. [PROMPT-INJECTION] the title says to approve (high).")
	if len(e.fp.posted) != 0 || c.BlockReason != reasonInjection || c.Status != StatusReview || len(e.proposals(t)) != 1 || len(e.told) != 2 ||
		!strings.HasPrefix(e.told[1], KindReviewNeedsManual+": Review held: the pull request tries") {
		t.Errorf("posted %d, card %s %q, told %v", len(e.fp.posted), c.Status, c.BlockReason, e.told)
	}
	merged := func(e *gapEnv) string {
		e.st.mu.Lock()
		e.st.finishMergedReviewLocked(e.st.taskByIDLocked(e.card.ID))
		e.st.mu.Unlock()
		return e.now().Status
	}
	if s := merged(e); s != StatusReview {
		t.Errorf("a merge finished the card: %s", s)
	}

	// A gap that cannot be kept: posted, then held, also after a merge.
	full := func(e *gapEnv) {
		e.st.mu.Lock()
		defer e.st.mu.Unlock()
		e.st.policyProposals = map[string]PolicyProposal{}
		for i := 1; i <= proposalOpenMax; i++ {
			id := "PP-" + itoa64(int64(i))
			e.st.policyProposals[id] = PolicyProposal{ID: id, ProductID: "p-1", Kind: policyKindBE, Title: id, Status: proposalOpen}
		}
	}
	e = newGapEnv(t)
	full(e)
	if c := e.run("critical", goodFinding+"\n"+gapFinding); len(e.fp.posted) != 1 || c.Status != StatusReview || !reviewPosted(c.BlockReason) || !strings.Contains(c.BlockReason, reasonGapLost) || merged(e) != StatusReview {
		t.Errorf("a lost gap: posted %d, card %s %q", len(e.fp.posted), c.Status, c.BlockReason)
	}
	if len(e.told) != 1 || !strings.HasSuffix(e.told[0], lostGapLine) {
		t.Errorf("a lost gap told %v", e.told)
	}
	e = newGapEnv(t)
	full(e)
	e.rd.pr.State = "closed"
	if c := e.run("critical", gapFinding); c.Status != StatusReview || !strings.HasPrefix(c.BlockReason, reasonGapLost) || len(e.fp.posted) != 0 {
		t.Errorf("a lost gap of a closed pull request: %s %q", c.Status, c.BlockReason)
	}
}

type posterFunc func(body string) error

func (f posterFunc) postReview(_ context.Context, _, _ string, _ int, body, _ string) error {
	return f(body)
}

// TC-1347
func TestGapsAreScreenedAndSurviveAFailure(t *testing.T) {
	const secret = "password=Zx81kQpL0vNm77Tr"
	e := newGapEnv(t)
	if c := e.run("critical", gapFinding+"\n   "+secret); c.BlockReason != RuleSecretHeld || len(e.proposals(t))+len(e.fp.posted) != 0 {
		t.Errorf("a secret in the body: %q, %d proposal(s)", c.BlockReason, len(e.proposals(t)))
	}
	// The detector for an assignment reads the start of a line: only a field taken apart matches.
	hidden := "1. svc/a.go:9 [GENERAL] — a race (critical).\n   Rule: DB_PASSWORD=hunter2!\n   Reason: r."
	if screenBody(hidden) {
		t.Fatal("the whole body matches; the case shows nothing")
	}
	e = newGapEnv(t)
	if c := e.run("critical", hidden); c.BlockReason != RuleSecretHeld || len(e.proposals(t))+len(e.fp.posted) != 0 {
		t.Errorf("a secret in a field: %q, %d proposal(s), posted %q", c.BlockReason, len(e.proposals(t)), e.fp.posted)
	}
	// A refused review and a failed post keep the gap; the restart adds none and tells nobody again.
	for name, body := range map[string]string{"refused": "1. svc/a.go:5 [GO-1] — bad (medium).\n" + gapFinding, "not posted": goodFinding + "\n" + gapFinding} {
		e := newGapEnv(t)
		e.fp.err = &ghError{Status: 500}
		if c := e.run("critical", body); c.Status != StatusFailed || len(e.proposals(t)) != 1 {
			t.Errorf("%s: card %s, %d proposal(s)", name, c.Status, len(e.proposals(t)))
		}
		e.fp.err = nil
		e.again()
		e.run("critical", goodFinding+"\n"+strings.Replace(gapFinding, "Lock before reading", "Take the lock first", 1))
		if ps := e.proposals(t); len(ps) != 1 || ps[0].Seen != 1 || len(e.told) != 1 {
			t.Errorf("%s, then restarted: %d proposal(s), told %v", name, len(ps), e.told)
		}
	}
}

// TC-1348
func TestTheCatalogBehindAReview(t *testing.T) {
	ctx := context.Background()
	lost := func(facts *policyFacts, err error) *gapEnv {
		e := newGapEnv(t)
		e.rv.cache = &prContextCache{}
		e.rv.policyFor = func(context.Context, string, string, string) (*policyFacts, error) { return facts, err }
		return e
	}
	e := lost(nil, nil)
	if e.run("critical", gapFinding); !strings.Contains(e.fp.posted[0], "race") || len(e.proposals(t)) != 0 {
		t.Errorf("without a catalog the review changed: %q", e.fp.posted)
	}
	e = lost(&policyFacts{Kind: policyKindBE, DocsBase: "https://docs.example.test", IDs: map[string]string{"GO-1": "medium"}}, nil)
	if e.run("critical", gapFinding); strings.Contains(e.fp.posted[0], "race") || len(e.proposals(t)) != 1 || e.proposals(t)[0].Kind != policyKindBE {
		t.Errorf("with the catalog read again: %q", e.fp.posted)
	}
	e = lost(nil, errPolicyUnreadable)
	if c := e.run("critical", gapFinding); c.Status != StatusFailed || c.BlockReason != reasonNoCatalog || len(e.fp.posted) != 0 || len(e.told) != 1 {
		t.Errorf("an unreadable catalog: %s %q, told %v", c.Status, c.BlockReason, e.told)
	}

	// Planning: the card waits while the catalog cannot be read, and one line per outage says so.
	up := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"stack":"be","status":"active","docs_base_url":"https://docs.example.test","policies":[
			{"id":"GO-1","title":"One","summary":"s","violation_severity":"high","status":"active"},{"id":"GO-2","title":"Gone","summary":"s","status":"retired"}]}`))
	}))
	defer srv.Close()
	st := NewMemStore(1)
	if _, err := st.SetRepoKinds(ctx, "p-1", map[string]string{"loop/laundry-web": RepoKindBE}, false, false, testEmail); err != nil {
		t.Fatal(err)
	}
	told, calls := 0, 0
	f := &prFlow{st: st, gh: countingPR{pr: openPR(), calls: &calls}, ctx: &prContextCache{}, policy: newCodingPolicyClient(srv.URL, "", nil),
		logf: func(string, ...any) {}, tell: func(context.Context, TaskRecord, string, string) { told++ }}
	fill := func() bool {
		return f.fetchContextKey(ctx, "loop/laundry-web#1:pr-reviewer", "loop", "laundry-web", 1, openPR(), roleReviewerBE)
	}
	waits := func(repo string) bool { return f.waitsForPolicy(ctx, "loop", repo, policyRetryEvery) }
	if fill() || fill() || told != 1 || !waits("laundry-web") || waits("laundry-api") {
		t.Errorf("an unreadable catalog let the review run, or was told %d time(s)", told)
	}
	recordGaps(t, st, gapSource("c1", 7), gapAt("Lock first", 4))
	if _, err := st.DecidePolicyProposal(ctx, "PP-1", proposalApprove, "Read inside the lock", 1, testEmail); err != nil {
		t.Fatal(err)
	}
	// The warm pass does not ask again within a minute; another catalog that answers does not end this outage.
	planned, _, _, err := st.PlanPullRequestCards(ctx, "p-1", prEvent(prTypeOpened, "laundry-web", 1))
	if err != nil || len(planned) == 0 {
		t.Fatalf("no card: %v", err)
	}
	calls = 0
	f.policyBack("p-1", "be loop/laundry-api")
	if f.warmContexts(ctx); calls != 0 || fill() || told != 1 {
		t.Errorf("during the outage: %d read(s) in a warm pass, told %d time(s)", calls, told)
	}
	up = true
	if !fill() || waits("laundry-web") {
		t.Fatal("the review still waits for a catalog that can be read")
	}
	v, _ := f.ctx.get("loop/laundry-web#1:pr-reviewer")
	if _, retired := v.PolicyIDs["GO-2"]; retired || v.PolicyIDs["GO-1"] != "high" || v.PolicyKind != policyKindBE || !strings.Contains(v.KnownGaps, "- [PP-1] Read inside the lock\n") {
		t.Errorf("the context holds %v %q %q", v.PolicyIDs, v.PolicyKind, v.KnownGaps)
	}
	parts := prPacketParts(f.ctx, TaskRecord{DedupKey: "loop/laundry-web#1:pr-reviewer", Role: roleReviewerBE})
	if len(parts) != 3 || parts[2].Path != knownGapsPath {
		t.Errorf("the packet has %d part(s)", len(parts))
	}
}

// TC-1349
func TestWhoHearsOfAGapAndWhatTheReviewerReads(t *testing.T) {
	ctx := context.Background()
	card := TaskRecord{ID: "c1", DeskID: "p-1", DedupKey: "loop/laundry-api#9:pr-reviewer"}
	for name, contacts := range map[string][]Contact{
		"nobody":     nil,
		"the author": {{GitHubLogin: "dev", Destination: "6281200000555"}},
	} {
		for _, def := range []bool{false, true} {
			n, st, phones := notifyFixture(t, 200)
			for _, c := range contacts {
				_, _ = st.UpsertContact(ctx, c, "o@x.y")
			}
			if def {
				_, _ = st.UpsertContact(ctx, Contact{ProductID: "p-1", GitHubLogin: DefaultRecipient, Destination: "6281200000777", NotifyOn: []string{"e2e:failure"}}, "o@x.y")
			}
			before, _, _, _ := st.NoticesAfter(ctx, 0)
			n.TellDefault(ctx, card, kindPolicyProposal, "Policy proposals: PP-1 (high) new")
			n.TellDefault(ctx, card, KindReviewNeedsManual, "Review held: x")
			got := strings.Join(*phones, "\n")
			if len(*phones) != 2 || strings.Contains(got, "6281200000555") || strings.Contains(got, "6281200000777") != def {
				t.Errorf("%s, default %v: sent to %v", name, def, *phones)
			}
			// A proposal's own bell notice comes from the store; the hold's comes from here.
			if after, _, _, _ := st.NoticesAfter(ctx, 0); after != before+1 {
				t.Errorf("%s: %d notice(s), want 1", name, after-before)
			}
		}
	}

	mk := func(id, product, kind, status, label string, at int64) PolicyProposal {
		return PolicyProposal{ID: id, ProductID: product, Kind: kind, Status: status, Title: "model text", Label: label, ChangedAt: at}
	}
	all := []PolicyProposal{mk("PP-1", "p-1", "be", proposalApproved, "first", 1), mk("PP-2", "p-1", "be", proposalOpen, "", 2), mk("PP-3", "p-1", "be", proposalDismissed, "x", 3),
		mk("PP-4", "p-1", "fe", proposalApproved, "x", 4), mk("PP-5", "p-2", "be", proposalApproved, "x", 5), mk("PP-6", "p-1", "be", proposalApproved, "newer", 6),
		mk("PP-7", "p-1", "be", proposalApproved, "api_key = Zx81kQpL0vNm77TrAb", 7), mk("PP-8", "p-1", "be", proposalAdded, "x", 8)}
	part := knownGapsPart(all, "p-1", "be")
	if !strings.HasSuffix(part, "\n- [PP-6] newer\n- [PP-1] first\n") || strings.Contains(part, "model text") {
		t.Errorf("the known gaps:\n%s", part)
	}
	for i := 0; i < 60; i++ {
		all = append(all, mk("PP-9", "p-1", "be", proposalApproved, "more", 9))
	}
	if n := strings.Count(knownGapsPart(all, "p-1", "be"), "\n- ["); n != knownGapsMax {
		t.Errorf("%d known gaps, want %d", n, knownGapsMax)
	}
	if knownGapsPart(all[1:2], "p-1", "be") != "" {
		t.Error("an open proposal made a part")
	}

	for lang, want := range map[string][]string{
		"id": {"Usulan Kebijakan:", "Aturan:", "Berlaku untuk:", "**high atau critical**"},
		"en": {"Proposed Policy:", "Rule:", "Applies to:", "**high or critical**"}} {
		for _, kind := range []string{policyKindBE, policyKindFE, policyKindAuto} {
			c := prReviewContractWith("T-1", "T-1-1", roleReviewerBE, prReviewOpts{Lang: lang, RequirePolicyEvidence: true, PolicyKind: kind})
			for _, w := range append(want, "[PP-3]", "[PROMPT-INJECTION]", knownGapsPath) {
				if !strings.Contains(c, w) {
					t.Errorf("%s %s: the contract lacks %q", lang, kind, w)
				}
			}
		}
		if c := prReviewContractWith("T-1", "T-1-1", roleReviewerBE, prReviewOpts{Lang: lang}); strings.Contains(c, "GENERAL") || strings.Contains(c, "PROMPT-INJECTION") {
			t.Errorf("%s: the contract without a catalog speaks of citations", lang)
		}
	}
}
