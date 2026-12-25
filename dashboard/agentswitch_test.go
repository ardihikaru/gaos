package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The agents' switches (D-151, docs/designs/agent-switches.md §9).

// unitAgentOn switches a product's unit-test creator on, for a test about the card it plans.
func unitAgentOn(t *testing.T, s Store, pid string) {
	t.Helper()
	if _, err := s.SetUnitTestAgent(context.Background(), pid, true, "ops"); err != nil {
		t.Fatal(err)
	}
	if ms, ok := s.(*MemStore); ok { // D-169: it writes with auto-fix's permission
		ms.mu.Lock()
		defer ms.mu.Unlock()
		af := &ms.masterPtr(pid).AutoFix
		if af.Enabled = true; !containsFold(af.TargetRepos, "loop/laundry-api") {
			af.TargetRepos = append(af.TargetRepos, "loop/laundry-api")
		}
	}
}

// unitTarget adds an auto-fix target, for a merge there to plan the creator's card (D-169).
func unitTarget(s *MemStore, pid, repo string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	af := &s.masterPtr(pid).AutoFix
	af.TargetRepos = append(af.TargetRepos, repo)
}

func fineToken() forgeTokens { return forgeTokens{GitHub: tokenKindFine} }

func cardStatusByKey(s *MemStore, key string) string {
	if c := cardByKey(s, key); c != nil {
		return c.Status
	}
	return "none"
}

// TC-1328
func TestAgentSwitchesAreOffByDefaultAndPersist(t *testing.T) {
	ctx := context.Background()
	s := NewMemStore(1)
	for _, m := range s.masters {
		if m.UnitTestAgent || m.AutoFix.Enabled {
			t.Errorf("%s starts with auto-fix %t and the unit-test creator %t; want both off", m.ID, m.AutoFix.Enabled, m.UnitTestAgent)
		}
	}
	unitAgentOn(t, s, "p-1")
	if !masterOf(t, s, "p-1").UnitTestAgent || masterOf(t, s, "p-2").UnitTestAgent {
		t.Error("the switch is not the product's own")
	}
	if r, err := s.SetUnitTestAgent(ctx, "p-1", true, "ops"); err != nil || len(r.NewEvents) != 0 || r.Master == nil {
		t.Errorf("an equal value: events %d, record written %t, err %v; want none, true and nil", len(r.NewEvents), r.Master != nil, err)
	}
	if _, err := s.SetUnitTestAgent(ctx, "p-404", true, "ops"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown product answered %v", err)
	}
	if _, err := s.SetAutoFixEnabled(ctx, "p-404", false, "ops", fineToken()); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown product answered %v", err)
	}

	arc := arcadeTestTarget(t)
	first := newArcadeTestStore(t, arc, "conf-agent-switch")
	unitAgentOn(t, first, "p-1")
	if _, err := first.SetAutoFix(ctx, "p-1", func() AutoFix { a := fixAF(); a.Enabled = false; return a }(), "ops", fineToken()); err != nil {
		t.Fatal(err)
	}
	if _, err := first.SetAutoFixEnabled(ctx, "p-1", true, "ops", fineToken()); err != nil {
		t.Fatal(err)
	}
	second, err := NewArcadeStoreFor(ctx, arc, 1, "conf-agent-switch")
	if err != nil {
		t.Fatal(err)
	}
	if m := masterOf(t, second, "p-1"); !m.UnitTestAgent || !m.AutoFix.Enabled {
		t.Errorf("after a reload: creator %t, auto-fix %t; want both on", m.UnitTestAgent, m.AutoFix.Enabled)
	}
	if m := masterOf(t, second, "p-2"); m.UnitTestAgent || m.AutoFix.Enabled {
		t.Error("another product came back on")
	}
}

// TC-1329
func TestAProductSavedBeforeTheSwitchesIsResetOnce(t *testing.T) {
	ctx := context.Background()
	// In memory: the write fails, another save follows, and the reset is still owed.
	s, ms, desk := arcadeOver(t, (&fakeGraph{}).handler)
	ms.mu.Lock()
	m := ms.masterPtr(desk)
	m.AutoFix = fixAF()
	m.AutoFix.Enabled, m.SwitchReset, m.SwitchResetWasOn = false, true, true
	ms.mu.Unlock()
	g := &flakyGraph{refuse: "com.arcadedb.exception.ValidationException"}
	s.arc = testArcade(t, g.handler)
	g.set(func() { g.readOnly = true })
	s.resetAgentSwitches(ctx)
	if m := masterOf(t, ms, desk); !m.SwitchReset || !m.SwitchResetWasOn || m.AutoFix.Enabled {
		t.Fatalf("after a failed write: owed %t, was on %t, auto-fix %t; want true, true, false", m.SwitchReset, m.SwitchResetWasOn, m.AutoFix.Enabled)
	}
	fg := &fakeGraph{}
	s2 := &ArcadeStore{arc: testArcade(t, fg.handler), tenant: "t-reset", proj: ms}
	if _, err := s2.SetAssigned(ctx, desk, []string{"a-10"}, true, testEmail); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(fg.take(), "\n"), "unitTestAgent") {
		t.Error("a save before the reset stored its marker; the reset would never be recorded")
	}
	s2.resetAgentSwitches(ctx)
	if !strings.Contains(strings.Join(fg.take(), "\n"), "unitTestAgent") {
		t.Error("the reset did not store its marker")
	}
	ms.mu.RLock()
	seq := ms.seq
	ms.mu.RUnlock()
	s2.resetAgentSwitches(ctx)
	if ms.seq != seq {
		t.Error("a second reset emitted an event")
	}

	// Over a real graph: a product stored without the property, auto-fix on, no slug, a waiting card.
	arc := arcadeTestTarget(t)
	const tenant = "conf-switch-reset"
	first := newArcadeTestStore(t, arc, tenant)
	unitAgentOn(t, first, "p-1")
	af := fixAF()
	af.BaseBranch = "develop"
	af.TargetRepos = append(af.TargetRepos, "loop/laundry-api") // D-169: a merge there plans the card
	if _, err := first.SetAutoFix(ctx, "p-1", af, "ops", fineToken()); err != nil {
		t.Fatal(err)
	}
	ev := prEvent(prTypeMerged, "laundry-api", 71)
	if _, _, _, err := first.PlanPullRequestCards(ctx, "p-1", ev); err != nil {
		t.Fatal(err)
	}
	if err := arc.Command(ctx, "UPDATE Product REMOVE unitTestAgent, slug WHERE tenantId = :t", map[string]any{"t": tenant}, nil); err != nil {
		t.Fatal(err)
	}
	boot := func() *ArcadeStore {
		st, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	resets := func(st *ArcadeStore) (n int) {
		for _, e := range streamOf(st.proj, AutoFixConfigured) {
			if e.Payload.Reason == switchResetReason && e.Payload.Actor == "gaos" {
				n++
			}
		}
		return n
	}
	b1 := boot()
	got := masterOf(t, b1, "p-1")
	if got.AutoFix.Enabled || got.UnitTestAgent || got.SwitchReset || got.AutoFix.BaseBranch != "develop" || len(got.AutoFix.AllowedGlobs) == 0 {
		t.Errorf("after the reset: %+v", got.AutoFix)
	}
	if st := cardStatusByKey(b1.proj, ev.Key(prJobUnitTest)); st != StatusCanceled {
		t.Errorf("the waiting unit-test card is %s after the reset; want CANCELED", st)
	}
	if n := resets(b1); n != 1 {
		t.Errorf("%d reset events; want 1, for the one product that had auto-fix on", n)
	}
	head := b1.proj.seq
	b2 := boot()
	if resets(b2) > 1 || b2.proj.seq != head {
		t.Errorf("a second boot moved the stream from %d to %d; want no reset", head, b2.proj.seq)
	}
	if _, err := b2.SetAutoFixEnabled(ctx, "p-1", true, "ops", fineToken()); err != nil {
		t.Fatal(err)
	}
	if !masterOf(t, boot(), "p-1").AutoFix.Enabled {
		t.Error("auto-fix switched on after the reset did not survive a restart")
	}
}

// TC-1330
func TestAMergePlansAUnitTestCardOnlyWhenTheCreatorIsOn(t *testing.T) {
	ctx := context.Background()
	for _, on := range []bool{false, true} {
		s := NewMemStore(1)
		if on {
			unitAgentOn(t, s, "p-1")
		}
		if p, _, _, err := s.PlanPullRequestCards(ctx, "p-1", prEvent(prTypeOpened, "laundry-api", 8)); err != nil || len(p) != 2 {
			t.Errorf("creator %t: an opened pull request planned %v err %v; want its review and e2e cards", on, p, err)
		}
		ev := prEvent(prTypeMerged, "laundry-api", 8)
		_, _, res, err := s.PlanPullRequestCards(ctx, "p-1", ev)
		planned := cardByKey(s, ev.Key(prJobUnitTest)) != nil
		if err != nil || planned != on || strings.Contains(res.Skipped, skippedUnitCreator) == on {
			t.Errorf("creator %t: a merge planned a unit-test card %t, skipped %q, err %v", on, planned, res.Skipped, err)
		}
	}
}

// TC-1331
func TestTheAPIRefusesAUnitTestCardWhileTheCreatorIsOff(t *testing.T) {
	pr := openPR()
	pr.State, pr.Merged = "closed", true
	srv, st, calls := tasksFixture(t, pr) // the creator is on
	post := func(ext, ref string) *httptest.ResponseRecorder {
		return call(t, srv, http.MethodPost, "/v1/products/p-1/tasks", tokTasks, taskBody(APIKindUnitTest, ext, ref))
	}
	w := post("u1", "loop/laundry-api#61")
	if w.Code != http.StatusCreated {
		t.Fatalf("with the creator on: %d %s; want 201", w.Code, w.Body.String())
	}
	id := taskOut(t, w.Body.String()).TaskID
	if _, err := st.SetUnitTestAgent(context.Background(), "p-1", false, "ops"); err != nil {
		t.Fatal(err)
	}
	*calls = 0
	if w = post("u2", "loop/laundry-api#62"); w.Code != http.StatusConflict || errCode(w.Body.String()) != "agent-off" || *calls != 0 {
		t.Errorf("with the creator off: %d %s after %d forge reads; want 409 agent-off and none", w.Code, w.Body.String(), *calls)
	}
	if w = post("u1", "loop/laundry-api#61"); w.Code != http.StatusOK || taskOut(t, w.Body.String()).TaskID != id {
		t.Errorf("a repeated request answered %d %s; want its own card", w.Code, w.Body.String())
	}
	// The locked check, for a switch that moved during the forge read.
	_, _, _, err := st.PlanAPICard(context.Background(), "p-1", APICardIn{Client: "plat", ExternalID: "u3", Kind: APIKindUnitTest,
		Owner: "loop", Repo: "laundry-api", Number: 63}, 1000)
	if errCodeOf(err) != "agent-off" {
		t.Errorf("PlanAPICard answered %v; want agent-off", err)
	}
}

// TC-1332
func TestSwitchingTheCreatorOffCancelsItsWaitingCards(t *testing.T) {
	t.Setenv("GAOS_PR_MAX_OPEN", "3")
	ctx := context.Background()
	s := NewMemStore(1)
	unitAgentOn(t, s, "p-1")
	key := func(n int) string { return prEvent(prTypeMerged, "laundry-api", n).Key(prJobUnitTest) }
	for n, status := range map[int]string{1: StatusPending, 2: StatusReady, 3: StatusBlocked, 4: StatusRunning, 5: StatusDone} {
		if _, _, _, err := s.PlanPullRequestCards(ctx, "p-1", prEvent(prTypeMerged, "laundry-api", n)); err != nil {
			t.Fatal(err)
		}
		setStatus(s, cardByKey(s, key(n)).ID, status)
	}
	s.mu.Lock()
	s.tasks = append(s.tasks, TaskRecord{ID: "by-hand", DeskID: "p-1", Role: "unit-test", Status: StatusReady})
	s.mu.Unlock()
	r, err := s.SetUnitTestAgent(ctx, "p-1", false, "ops")
	if err != nil || !strings.Contains(r.Toast, "3 waiting card(s) canceled") {
		t.Errorf("off answered %q %v; want three cards canceled", r.Toast, err)
	}
	for n, want := range map[int]string{1: StatusCanceled, 2: StatusCanceled, 3: StatusCanceled, 4: StatusRunning, 5: StatusDone} {
		if got := cardStatusByKey(s, key(n)); got != want {
			t.Errorf("card %d is %s; want %s", n, got, want)
		}
	}
	if got := cardStatus(s, "by-hand"); got != StatusReady {
		t.Errorf("a card a person wrote is %s; want READY", got)
	}
	if p, _, res, err := s.PlanPullRequestCards(ctx, "p-1", prEvent(prTypeOpened, "laundry-api", 9)); err != nil || res.Capped || len(p) != 2 {
		t.Errorf("a review after the switch: planned %v capped %t err %v; want room for it", p, res.Capped, err)
	}
}

// TC-1333
func TestTheAutoFixSwitchKeepsEveryOtherSetting(t *testing.T) {
	ctx := context.Background()
	s := NewMemStore(1)
	if _, err := s.SetAutoFixEnabled(ctx, "p-1", true, "ops", fineToken()); !errors.Is(err, ErrRejected) || masterOf(t, s, "p-1").AutoFix.Enabled {
		t.Errorf("on without the preconditions answered %v", err)
	}
	a := fixAF()
	a.Enabled, a.FixCap, a.TriageCap = false, 0, 0
	s.mu.Lock()
	s.masterPtr("p-1").AutoFix = a.Clone()
	s.mu.Unlock()
	if _, err := s.SetAutoFixEnabled(ctx, "p-1", true, "ops", forgeTokens{}); !errors.Is(err, ErrRejected) {
		t.Errorf("on without a write token answered %v", err)
	}
	for _, on := range []bool{true, false} {
		r, err := s.SetAutoFixEnabled(ctx, "p-1", on, "ops", fineToken())
		if err != nil || len(r.NewEvents) != 1 || r.NewEvents[0].Type != AutoFixConfigured {
			t.Fatalf("auto-fix %t: %+v %v; want one AutoFixConfigured", on, r.NewEvents, err)
		}
		want := a.Clone()
		want.Enabled = on
		w, _ := json.Marshal(want)
		if g, _ := json.Marshal(masterOf(t, s, "p-1").AutoFix); string(g) != string(w) {
			t.Errorf("auto-fix %t stored %s; want %s", on, g, w)
		}
	}
}

// TC-1334
func TestOffHoldsDuringAnOutageAndOnWaitsForTheGraph(t *testing.T) {
	ctx := context.Background()
	g := &flakyGraph{down: true}
	s, ms, desk := arcadeOver(t, g.handler)
	ms.mu.Lock()
	ms.masterPtr(desk).AutoFix = fixAF()
	ms.mu.Unlock()
	if _, err := s.SetAutoFixEnabled(ctx, desk, false, "ops", fineToken()); err != nil {
		t.Errorf("off during an outage answered %v; want success", err)
	}
	if masterOf(t, ms, desk).AutoFix.Enabled || waitingN(s) != 1 {
		t.Errorf("off during an outage: auto-fix %t, %d writes wait; want off and one", masterOf(t, ms, desk).AutoFix.Enabled, waitingN(s))
	}
	if _, err := s.SetAutoFixEnabled(ctx, desk, true, "ops", fineToken()); !errors.Is(err, errWaiting) || masterOf(t, ms, desk).AutoFix.Enabled {
		t.Errorf("on during an outage answered %v; want errWaiting and still off", err)
	}
	if _, err := s.SetUnitTestAgent(ctx, desk, true, "ops"); !errors.Is(err, errWaiting) || masterOf(t, ms, desk).UnitTestAgent {
		t.Errorf("the creator on during an outage answered %v; want errWaiting and still off", err)
	}
	g.set(func() { g.down = false })
	drainAll(s)
	if n := len(g.texts()); n != 1 || waitingN(s) != 0 {
		t.Errorf("after the outage the graph holds %d events and %d writes wait; want 1 and 0", n, waitingN(s))
	}
	// A second "off" writes the record again, which repairs a write the graph refused.
	fg := &fakeGraph{}
	s.arc = testArcade(t, fg.handler)
	if _, err := s.SetAutoFixEnabled(ctx, desk, false, "ops", fineToken()); err != nil || !strings.Contains(strings.Join(fg.take(), "\n"), "autoFix") {
		t.Errorf("a second off did not write the product (err %v)", err)
	}
}

// TC-1335
func TestNothingAutomaticHappensWhileAnAgentIsOff(t *testing.T) {
	ctx := context.Background()
	// A unit-test card that came back to ready.
	s := NewMemStore(1)
	unitAgentOn(t, s, "p-1")
	ev := prEvent(prTypeMerged, "laundry-api", 5)
	if _, _, _, err := s.PlanPullRequestCards(ctx, "p-1", ev); err != nil {
		t.Fatal(err)
	}
	card := cardByKey(s, ev.Key(prJobUnitTest))
	setStatus(s, card.ID, StatusRunning)
	if _, err := s.SetUnitTestAgent(ctx, "p-1", false, "ops"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.taskByIDLocked(card.ID).AutoDispatch = true
	s.mu.Unlock()
	inInput := func() bool {
		for _, n := range s.schedulerInput(1).Tasks {
			if n.ID == card.ID {
				return true
			}
		}
		return false
	}
	t.Setenv("GAOS_API_AUTORUN_PRODUCTS", "p-1")
	for _, c := range []struct {
		runner, status string
		want           bool
	}{{"on", StatusReady, false}, {"on", StatusPending, true}, {"manual", StatusReady, true}} {
		t.Setenv("GAOS_RUNNER", c.runner)
		setStatus(s, card.ID, c.status)
		if got := inInput(); got != c.want {
			t.Errorf("runner %s, card %s: the scheduler sees it %t; want %t", c.runner, c.status, got, c.want)
		}
	}
	claim := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.apiClaimLocked("p-1", s.taskByIDLocked(card.ID), false)
	}
	if err := claim(); err == nil || !strings.Contains(err.Error(), "unit-test creator is off") {
		t.Errorf("the unattended start answered %v", err)
	}
	// A person's start passes the switch: it meets dispatch's own next gate.
	if _, err := s.dispatchNow(ctx, "p-1", card.ID); err == nil || strings.Contains(err.Error(), "creator") {
		t.Errorf("a person's start answered %v; want no word about the switch", err)
	}

	off := func(e *fixEnv) {
		if _, err := e.s.SetAutoFixEnabled(ctx, e.pid, false, "ops", fineToken()); err != nil {
			t.Error(err)
		}
	}
	ended := func(name string, e *fixEnv) {
		t.Helper()
		if c := e.now(); c.Status != StatusBlocked || c.BlockReason != BlockAutoFixOff {
			t.Errorf("%s: the card is %s %q; want BLOCKED autofix-off", name, c.Status, c.BlockReason)
		}
	}
	const repo = "/repos/acme-org/sample-service"
	// A reply while off is final: a restart after "on" opens nothing.
	e := newFixEnv(t)
	off(e)
	e.run(fixReplyText(goodFix()))
	ended("a reply while off", e)
	if _, err := e.s.SetAutoFixEnabled(ctx, e.pid, true, "ops", fineToken()); err != nil {
		t.Fatal(err)
	}
	e.fx.resumeFixPRs(ctx)
	if len(e.gh.calls) != 0 {
		t.Errorf("a restart after on called GitHub: %v", e.gh.calls)
	}
	// Off during the checks: no commit. Off after the commit: no pull request, and the branch goes.
	for name, at := range map[string]string{"before the commit": "GET " + repo, "before the pull request": "POST " + repo + "/git/commits"} {
		e := newFixEnv(t)
		done := false
		e.gh.onCall = func(key string) {
			if !done && strings.HasPrefix(key, at) {
				done = true
				off(e)
			}
		}
		e.run(fixReplyText(goodFix()))
		ended(name, e)
		if !done || len(e.gh.prs) != 0 || e.gh.count("POST "+repo+"/pulls") != 0 {
			t.Errorf("off %s: flipped %t, %d pull requests", name, done, len(e.gh.prs))
		}
		if _, left := e.gh.refs[fxBranch]; left {
			t.Errorf("off %s left the branch", name)
		}
		if name == "before the commit" && e.gh.count("POST "+repo+"/git/") != 0 {
			t.Errorf("off before the commit still wrote: %v", e.gh.calls)
		}
	}
	// A record a crash left, resumed while off.
	e = newFixEnv(t)
	reply, _ := json.Marshal(goodFix())
	if _, err := e.s.UpsertFixPR(ctx, FixPR{ID: fixPRID(e.defect()), ProductID: e.pid, DefectKey: e.key, TaskID: e.card.ID, Repo: defRepo,
		State: FixPRPreparing, Reply: string(reply)}); err != nil {
		t.Fatal(err)
	}
	off(e)
	e.fx.resumeFixPRs(ctx)
	ended("a resumed record", e)
	if recs, _ := e.s.FixPRs(ctx, e.pid); len(recs) != 1 || recs[0].State != FixPRClosed || len(e.gh.calls) != 0 {
		t.Errorf("a resumed record: %+v, calls %v; want it closed and none", recs, e.gh.calls)
	}
	// A revision: off right before the push. The round closes, and its card is never claimed again.
	rv, d := revisionEnv(t, 2, nil)
	rv.gh.onCall = func(key string) {
		if key == "POST "+repo+"/git/commits" {
			off(rv)
		}
	}
	rv.run(fixReplyText(goodFix()))
	ended("a revision", rv)
	if rv.gh.count("PATCH "+repo+"/git/refs/heads/"+rvBranch) != 0 || !defectFinal(rv.defect().State) {
		t.Errorf("a revision pushed, or its round is still %s", rv.defect().State)
	}
	setStatus(rv.s, d.FixTask, StatusReady)
	rv.s.mu.Lock()
	rv.s.masterPtr(rv.pid).AutoFix.Enabled = true
	err := rv.s.autoClaimLocked(rv.pid, rv.s.taskByIDLocked(d.FixTask), false)
	rv.s.mu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "is closed") {
		t.Errorf("a card of a closed round was claimed: %v", err)
	}
}

func agentPost(t *testing.T, srv *server, pid, query string, v url.Values, session bool) *httptest.ResponseRecorder {
	t.Helper()
	return formPost(t, srv, "/products/"+pid+"/agent-switch"+query, v.Encode(), session)
}

// TC-1336
func TestTheAgentSwitchRoute(t *testing.T) {
	srv, s, pid := defectServer(t)
	srv.writeTokenKind = tokenKindFine
	unitOn := url.Values{"agent": {"unit-test"}, "on": {"1"}}
	fixOn := url.Values{"agent": {"autofix"}, "on": {"1"}, "confirm": {"1"}}
	autoFixAdminsFile(t, 0o600, "admin@example.test")
	if w := agentPost(t, srv, pid, "", unitOn, false); w.Code != http.StatusUnauthorized {
		t.Errorf("no session answered %d; want 401", w.Code)
	}
	if w := agentPost(t, srv, pid, "", unitOn, true); w.Code != http.StatusForbidden {
		t.Errorf("an account that is not an admin answered %d; want 403", w.Code)
	}
	autoFixAdminsFile(t, 0o600, testEmail)
	for name, c := range map[string]struct {
		pid  string
		v    url.Values
		code int
		want string
	}{
		"an unknown product":        {"p-404", unitOn, 404, "no such product"},
		"an unknown agent":          {pid, url.Values{"agent": {"qa"}, "on": {"1"}}, 422, "The agent is autofix or unit-test."},
		"no value":                  {pid, url.Values{"agent": {"unit-test"}}, 422, "The switch is on (1) or off (0)."},
		"auto-fix unconfirmed":      {pid, url.Values{"agent": {"autofix"}, "on": {"1"}}, 422, "Confirm the repositories and the CI statement first."},
		"auto-fix without settings": {pid, fixOn, 422, "Auto-fix needs at least one allowed path."},
	} {
		if w := agentPost(t, srv, c.pid, "", c.v, true); w.Code != c.code || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s answered %d without %q; want %d", name, w.Code, c.want, c.code)
		}
	}
	if m := masterOf(t, s, pid); m.UnitTestAgent || m.AutoFix.Enabled {
		t.Fatal("a refused request switched an agent on")
	}
	w := agentPost(t, srv, pid, "?product="+pid+"&section=waiting", unitOn, true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `id="afAgents"`) || !strings.Contains(w.Body.String(), "Unit-test creator is on for") ||
		!strings.Contains(w.Body.String(), "agent-switch?product="+pid+"&amp;section=waiting") {
		t.Errorf("on answered %d without the page, its toast or its filter", w.Code)
	}
	a := fixAF()
	a.Enabled = false
	if _, err := s.SetAutoFix(context.Background(), pid, a, "ops", fineToken()); err != nil {
		t.Fatal(err)
	}
	if w := agentPost(t, srv, pid, "", fixOn, true); w.Code != http.StatusOK {
		t.Errorf("auto-fix on answered %d", w.Code)
	}
	if m := masterOf(t, s, pid); !m.UnitTestAgent || !m.AutoFix.Enabled {
		t.Errorf("stored: creator %t, auto-fix %t; want both on", m.UnitTestAgent, m.AutoFix.Enabled)
	}
	// Without htmx the answer is JSON; auto-fix off needs no confirmation.
	req := httptest.NewRequest(http.MethodPost, "/products/"+pid+"/agent-switch", strings.NewReader("agent=autofix&on=0"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range boCookies() {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	srv.routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok":"Auto-fix is off for`) || masterOf(t, s, pid).AutoFix.Enabled {
		t.Errorf("off without htmx answered %d %s", rec.Code, rec.Body.String())
	}
	if _, err := s.Replay(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	if w := agentPost(t, srv, pid, "", unitOn, true); w.Code != http.StatusConflict {
		t.Errorf("in replay it answered %d; want 409", w.Code)
	}
}

// TC-1337
func TestTheAutoFixPageShowsTheSwitches(t *testing.T) {
	f := newAFFixture(t)
	autoFixAdminsFile(t, 0o600, testEmail)
	block := func() string {
		page := afGet(t, f, "/ui/bo/autofix?product="+f.pid)
		i := strings.Index(page, `id="afAgents"`)
		if i < 0 {
			t.Fatal("the page has no switches")
		}
		if live := strings.Index(page, `id="afLive"`); live < 0 || live > i {
			t.Error("the switches are not after the polled part")
		}
		page = page[i:]
		if j := strings.Index(page, "<details"); j > 0 {
			page = page[:j]
		}
		return page
	}
	want := func(name string, parts ...string) {
		t.Helper()
		b := block()
		for _, p := range parts {
			if !strings.Contains(b, p) {
				t.Errorf("%s: the block does not show %q", name, p)
			}
		}
	}
	set := func(fn func(m *Master)) {
		f.s.mu.Lock()
		fn(f.s.masterPtr(f.pid))
		f.s.mu.Unlock()
	}
	want("auto-fix on, creator off", "Triages reported defects", "Switch off", "Merged pull requests get no unit-test card.", "Switch on")
	if strings.Contains(block(), " disabled>") {
		t.Error("an admin sees a disabled button")
	}
	set(func(m *Master) { m.UnitTestAgent = true })
	want("both on", "A pull request merged into an auto-fix target gets a draft with unit tests")
	set(func(m *Master) { m.AutoFix.Enabled = false })
	want("off and ready, creator on", "Defects are recorded and wait.", `name="confirm" value="1" required>`, "pkg/**", "auto-fix is off, so no card is planned")
	set(func(m *Master) { m.Assigned, m.AssignedSet = []string{"a-10"}, true })
	want("no unit-test agent", "On, but no unit-test agent is assigned to this product")
	set(func(m *Master) { m.AutoFix.AllowedGlobs = nil })
	want("off, not ready", "Before it can be switched on: Auto-fix needs at least one allowed path.", `type="button" disabled`)
	set(func(m *Master) { m.AutoFix.Enabled = true })
	want("on, not ready", "On, but it cannot work: Auto-fix needs at least one allowed path.")
	autoFixAdminsFile(t, 0o600, "admin@example.test")
	want("not an admin", "Only an auto-fix admin can change these")
	if b := block(); strings.Count(b, `<button class="btn"`) != strings.Count(b, " disabled>") {
		t.Error("an account that is not an admin sees a button it can press")
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	want("no admin list", "no usable admin list")
	if live := afGet(t, f, "/ui/bo/autofix/live?product="+f.pid); strings.Contains(live, "afAgents") {
		t.Error("the poll replaces the switches")
	}
}
