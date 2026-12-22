package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Since D-134 a store with no saved row starts on, so the tests written before the switch keep their
// meaning. The tests of the switch turn it off themselves.

// aiOffStore is a store switched off by an admin.
func aiOffStore(t *testing.T) *MemStore {
	t.Helper()
	s := NewMemStore(1)
	switchAI(t, s, false)
	return s
}

func switchAI(t *testing.T, s Store, on bool) {
	t.Helper()
	cur, err := s.AISwitch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetAISwitch(context.Background(), on, cur.Rev, "op@example.test"); err != nil {
		t.Fatalf("switching %t: %v", on, err)
	}
}

func aiNotices(t *testing.T, s Store, kind string) []Notice {
	t.Helper()
	all, err := s.Notices(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []Notice
	for _, n := range all {
		if n.Kind == kind {
			out = append(out, n)
		}
	}
	return out
}

func TestTheAISwitchCanBeForcedOffAndOffAlwaysWins(t *testing.T) {
	aiDefaultOn = false
	defer func() { aiDefaultOn = true }()
	ctx := context.Background()
	s := NewMemStore(1)
	sw, _ := s.AISwitch(ctx)
	if sw.On || sw.Rev != 0 || newProjection().aiEnabled() {
		t.Fatalf("a new store with the default forced off reads %+v; want off, never changed", sw)
	}
	switchAI(t, s, true)
	shown, _ := s.AISwitch(ctx)
	if _, err := s.SetAISwitch(ctx, false, 0, "op@example.test"); err != nil {
		t.Fatalf("off with an old revision: %v; off always applies", err)
	}
	if _, err := s.SetAISwitch(ctx, true, shown.Rev, "op@example.test"); !errors.Is(err, errAIStale) {
		t.Fatalf("a slow on after an off answered %v; want the stale refusal", err)
	}
	sw, _ = s.AISwitch(ctx)
	if sw.On || strings.Contains(sw.ChangedBy, "@") || sw.ChangedBy == "" {
		t.Fatalf("the switch reads %+v; want off, changed by a handle and never the email", sw)
	}
	if len(aiNotices(t, s, noticeAISwitch)) != 2 {
		t.Fatalf("each change raises one notice, got %d", len(aiNotices(t, s, noticeAISwitch)))
	}
}

func TestOffAPullRequestPlansNoAgentCard(t *testing.T) {
	ctx := context.Background()
	s := aiOffStore(t)
	for i := 0; i < 2; i++ { // a redelivery raises nothing more
		if _, _, _, err := s.PlanPullRequestCards(ctx, "p-1", prEvent(prTypeOpened, "laundry-api", 42)); err != nil {
			t.Fatal(err)
		}
	}
	for id, c := range prCards(t, s, "p-1") {
		if strings.HasSuffix(id, "-"+prJobReviewer) {
			t.Fatalf("a reviewer card was planned while off: %+v", c)
		}
	}
	if s.taskByDedupKeyLocked(prEvent(prTypeOpened, "laundry-api", 42).Key(prJobE2EBuild)) == nil {
		t.Fatal("the QA tool's card involves no agent and must still be planned")
	}
	ns := aiNotices(t, s, noticeAIDropped)
	if len(ns) != 1 || !strings.Contains(ns[0].Text, "pr-reviewer agent dropped, AI manager is currently disabled") ||
		ns[0].Ref != "loop/laundry-api#42" {
		t.Fatalf("notices %+v; want one naming the reviewer and the pull request", ns)
	}
	unitAgentOn(t, s, "p-1")
	_, _, res, err := s.PlanPullRequestCards(ctx, "p-1", prEvent(prTypeMerged, "laundry-api", 43))
	if err != nil || !strings.Contains(res.Skipped, skipAIOff) {
		t.Fatalf("merge while off: %v, skipped %q", err, res.Skipped)
	}
	if ns = aiNotices(t, s, noticeAIDropped); len(ns) != 2 || !strings.Contains(ns[0].Text, "unit-test agent") {
		t.Fatalf("notices %+v; want the unit-test drop", ns)
	}
}

func TestOffTheOtherIntakesRecordNothing(t *testing.T) {
	ctx := context.Background()

	t.Run("api", func(t *testing.T) {
		s := aiOffStore(t)
		before := len(s.tasks)
		_, created, res, err := s.PlanAPICard(ctx, "p-1", APICardIn{Client: "plat", ExternalID: "e1",
			Kind: APIKindPRReview, Owner: "loop", Repo: "laundry-api", Number: 12, Dispatch: true}, 1000)
		if err != nil || created || res.Skipped != skipAIOff || len(s.tasks) != before {
			t.Fatalf("created %t, skipped %q, err %v, %d new task(s)", created, res.Skipped, err, len(s.tasks)-before)
		}
		if len(aiNotices(t, s, noticeAIDropped)) != 1 {
			t.Fatal("the request raised no notice")
		}
	})

	t.Run("review submitted", func(t *testing.T) {
		s, pid := reviseStore(t, 2)
		switchAI(t, s, false)
		res, err := s.PlanRevision(ctx, pid, reviseIn(91))
		if err != nil || len(res.Defects) != 0 || len(defectCards(s, pid)) != 0 || res.Skipped != "; "+skipAIOff {
			t.Fatalf("a revision while off: %+v, %v", res, err)
		}
		if ns := aiNotices(t, s, noticeAIDropped); len(ns) != 1 || !strings.Contains(ns[0].Text, "fixer agent dropped") {
			t.Fatalf("notices %+v", ns)
		}
	})

	t.Run("unit test failure", func(t *testing.T) {
		s, pid := unitOnStore(t, UnitChecks{})
		switchAI(t, s, false)
		res, w := failOn(t, s, pid, "develop", 1, 1000, UnitDefectIn{Total: 1, Failing: uf("TestTotal")})
		if len(res.Defects) != 0 || len(s.defects) != 0 || len(defectCards(s, pid)) != 0 || w.Outcome != "refused:"+skipAIOff {
			t.Fatalf("a unit failure while off: %+v, watch %+v", res, w)
		}
		if ns := aiNotices(t, s, noticeAIDropped); len(ns) != 1 || !strings.Contains(ns[0].Text, "triager agent dropped") {
			t.Fatalf("notices %+v", ns)
		}
	})

	t.Run("defect report, then the same report when on", func(t *testing.T) {
		s, pid := qaFixtureRepo(t)
		importCases(t, s, pid, false, qaCase(defCase1))
		switchAI(t, s, false)
		item := defItem(DefectKindXfail, "DEF-101", defCase1)
		out := report(t, s, pid, item)
		if len(out.Rejected) != 1 || out.Rejected[0].Reason != skipAIOff || len(s.defects) != 0 || len(defectCards(s, pid)) != 0 {
			t.Fatalf("off: %+v, %d record(s)", out, len(s.defects))
		}
		if len(aiNotices(t, s, noticeAIDropped)) != 1 {
			t.Fatal("the report raised no notice")
		}
		switchAI(t, s, true)
		if out = report(t, s, pid, item); out.Applied != 1 || len(defectCards(s, pid)) != 1 {
			t.Fatalf("on: %+v; want the ordinary record and triage card", out)
		}
	})
}

func TestOffNoTurnStarts(t *testing.T) {
	t.Setenv("GAOS_RUNNER", "on")
	ctx := context.Background()
	s := aiOffStore(t)
	f, ad := newFakeAIM(t)
	ad.Client.Switch = s.AIFlag()
	s.SetAdapter(ad)

	for i := range s.desks {
		if s.desks[i].State == StateIdle {
			_, err := s.DispatchTask(ctx, i)
			assertRejected(t, err, aiOffRefusal+"; nothing is dispatched.")
			break
		}
	}
	_, err := s.dispatchNow(ctx, "p-1", "nothing")
	assertRejected(t, err, aiOffRefusal+"; nothing is dispatched.")
	s.RunOnce(ctx, ad)
	autoFixPass(ctx, s, nil)
	apiAutoPass(ctx, s)

	if _, err := ad.Client.Providers(ctx); !errors.Is(err, errAIMOff) {
		t.Fatalf("providers while off answered %v", err)
	}
	if err := ad.Client.DeleteSession(ctx, VendorClaude, "0f0e0d0c-0b0a-4909-8807-060504030201"); !errors.Is(err, errAIMOff) {
		t.Fatalf("a session delete while off answered %v", err)
	}
	unwired := *ad.Client
	unwired.Switch = nil
	if err := unwired.Submit(ctx, "r1", ChatRequest{Prompt: "x"}); !errors.Is(err, errAIMOff) {
		t.Fatalf("a client nobody wired answered %v; nil is off", err)
	}
	if len(f.bodies) != 0 || len(f.auth) != 0 {
		t.Fatalf("the gateway saw %d turn(s) and %d request(s) while off", len(f.bodies), len(f.auth))
	}
	// The result of a turn already running is still read.
	if _, _, err := ad.Client.Result(ctx, "running-turn"); errors.Is(err, errAIMOff) {
		t.Fatal("the result of a running turn must still be polled")
	}
}

func TestTheAISwitchRoute(t *testing.T) {
	autoFixAdminsFile(t, 0o600, testEmail)
	srv, s := newTestServer(t)
	switchAI(t, s, false)
	f, ad := newFakeAIM(t)
	ad.Client.Switch = s.AIFlag()
	s.SetAdapter(ad)
	srv.adapter = ad

	post := func(on string) int {
		sw, _ := s.AISwitch(context.Background())
		return formPost(t, srv, "/integrations/aimanager", "on="+on+"&rev="+strconv.Itoa(sw.Rev), true).Code
	}
	on := func() bool { sw, _ := s.AISwitch(context.Background()); return sw.On }

	f.down = true
	if code := post("1"); code != http.StatusUnprocessableEntity || on() {
		t.Fatalf("an unreachable gateway: %d, on=%t; want 422 and still off", code, on())
	}
	f.down = false
	if code := formPost(t, srv, "/integrations/aimanager", "on=1&rev=99", true).Code; code != http.StatusConflict || on() {
		t.Fatalf("a stale page: %d, on=%t", code, on())
	}
	if code := post("1"); code != http.StatusOK || !on() {
		t.Fatalf("switching on: %d, on=%t", code, on())
	}
	if code := post("0"); code != http.StatusOK || on() {
		t.Fatalf("switching off: %d, on=%t", code, on())
	}
	prune := formPost(t, srv, "/conversations/prune", "confirm=PRUNE&card=p-1/x", true)
	if prune.Code != http.StatusConflict {
		t.Fatalf("a prune while off answered %d; want 409", prune.Code)
	}

	autoFixAdminsFile(t, 0o600, "someone@else.test")
	if code := post("1"); code != http.StatusForbidden || on() {
		t.Fatalf("a non-admin: %d, on=%t; want 403", code, on())
	}
}

// A turn already running is collected after the switch goes off; nothing new is sent.
func TestOffARunningTurnIsStillCollected(t *testing.T) {
	s, f, ad, desk := turnStore(t)
	ad.Client.Switch = s.AIFlag()
	run := runIDFor("t-1", 1)
	f.reply = chatReply(handoffBlock("t-1", run), "0.3", "")
	s.mu.Lock()
	s.runs = append(s.runs, TaskRunRecord{ID: run, TaskID: "t-1", DeskID: desk, Attempt: 1, Status: RunStatusRunning,
		Invocation: ad.Mode(), RequestID: ad.RequestIDFor(run), StartedAt: time.Now().Unix()})
	s.mu.Unlock()
	f.seed(ad.RequestIDFor(run))
	switchAI(t, s, false)
	if _, err := s.Reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := waitForRun(t, s, run, RunStatusExited); r.FailureSignature != "" || len(f.bodies) != 0 {
		t.Fatalf("the running turn closed as %+v with %d new turn(s)", r, len(f.bodies))
	}
}

// Neither of the switch's notices is ever sent over WhatsApp.
func TestTheAINoticesStayInGAOS(t *testing.T) {
	for _, k := range []string{noticeAIDropped, noticeAISwitch} {
		if !bellOnlyNotice(k) {
			t.Errorf("%s is not bell-only", k)
		}
	}
}

func TestTheAISwitchUnderArcade(t *testing.T) {
	arc := arcadeTestTarget(t)
	aiDefaultOn = false
	defer func() { aiDefaultOn = true }()
	ctx := context.Background()
	const tenant = "conf-ai-switch"
	reopen := func() Store {
		s, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		return s
	}
	first := newArcadeTestStore(t, arc, tenant)
	if first.AIFlag().Load() {
		t.Fatal("a database with no row must read off")
	}
	in := APICardIn{Client: "plat", ExternalID: "e1", Kind: APIKindPRReview, Owner: "loop", Repo: "laundry-api", Number: 12}
	if _, _, res, err := first.PlanAPICard(ctx, "p-1", in, 1000); err != nil || res.Skipped != skipAIOff {
		t.Fatalf("api while off: %q, %v", res.Skipped, err)
	}
	if len(aiNotices(t, reopen(), noticeAIDropped)) != 1 {
		t.Fatal("the drop notice did not survive a reload")
	}
	switchAI(t, first, true)
	second := reopen()
	if sw, _ := second.AISwitch(ctx); !sw.On || sw.Rev != 1 || !second.AIFlag().Load() {
		t.Fatalf("after a reload the switch reads %+v", sw)
	}
	// A sync holds the store's lock across gateway calls; the gates must not take it.
	_, ad := newFakeAIM(t)
	ad.Client.Switch = second.AIFlag()
	second.(interface{ SetAdapter(Adapter) }).SetAdapter(ad)
	second.SavePolicy(ctx, "p-1", Policy{Key: "go-style", Kind: PolicyCoding, Title: "Go style", Body: "gofmt"})
	if _, err := second.PublishBlueprint(ctx, "p-1"); err != nil {
		t.Fatalf("publish: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := second.SyncBlueprint(ctx, "p-1")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("sync: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the sync did not return")
	}
	switchAI(t, second, false)
	if reopen().AIFlag().Load() {
		t.Fatal("off did not survive a reload")
	}
}

// TC-1136 (D-134): with nothing forced, a new store reads on.
func TestANewStoreStartsWithTheAIManagerOn(t *testing.T) {
	ctx := context.Background()
	s := NewMemStore(1)
	sw, err := s.AISwitch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !sw.On || sw.Rev != 0 || !s.AIFlag().Load() {
		t.Fatalf("a new store reads %+v, flag %t; want on, never changed", sw, s.AIFlag().Load())
	}
}

// TC-1137: a saved off row survives the default flip.
func TestASavedOffSwitchSurvivesTheDefaultFlip(t *testing.T) {
	s := NewMemStore(1)
	s.restoreAISwitch(AISwitch{On: false, Rev: 3, ChangedBy: "op", ChangedAt: 1})
	sw, _ := s.AISwitch(context.Background())
	if sw.On || sw.Rev != 3 || s.AIFlag().Load() {
		t.Fatalf("a saved off row reads %+v, flag %t; want off, rev 3", sw, s.AIFlag().Load())
	}
}

// TC-1138: GAOS_AI_DEFAULT keeps a store with no row off.
func TestTheEnvOverrideKeepsANewStoreOff(t *testing.T) {
	for v, want := range map[string]bool{"": true, "on": true, "1": true, "off": false, "OFF": false, "0": false, "false": false, " False ": false} {
		t.Setenv("GAOS_AI_DEFAULT", v)
		if got := aiDefaultFromEnv(); got != want {
			t.Errorf("GAOS_AI_DEFAULT=%q gives %t; want %t", v, got, want)
		}
	}
}

// TC-1139: a failed boot check turns a default-on switch off for the boot and writes no row; an
// admin's on keeps the old rule.
func TestAFailedBootSmokeOnADefaultOnSwitchDowngradesToOff(t *testing.T) {
	ctx := context.Background()
	s := NewMemStore(1)
	if !downgradeUnsetSwitch(s) {
		t.Fatal("a never-changed switch was not downgraded")
	}
	if sw, _ := s.AISwitch(ctx); sw.On || sw.Rev != 0 {
		t.Fatalf("after the downgrade the switch reads %+v; want off, rev 0 (no row written)", sw)
	}
	admin := NewMemStore(1)
	switchAI(t, admin, false)
	switchAI(t, admin, true)
	if downgradeUnsetSwitch(admin) || !admin.AIFlag().Load() {
		t.Fatal("a switch an admin turned on was downgraded; the boot must fail instead")
	}
}

// TC-1237 (D-142): a switch that is off only because the boot check failed comes back when the
// gateway answers. An off an admin or GAOS_AI_DEFAULT chose is left alone.
func TestABootDowngradeRecoversWhenTheGatewayAnswers(t *testing.T) {
	ctx := context.Background()
	f, ad := newFakeAIM(t)
	s := NewMemStore(1)
	ad.Client.Switch = s.AIFlag()
	downgradeUnsetSwitch(s)

	f.down = true
	if done, on := recoverBootSwitch(ctx, s, ad); done || on || s.AIFlag().Load() {
		t.Fatalf("with the gateway down the retry says done=%t on=%t; want to stay off and try again", done, on)
	}
	f.down = false
	if done, on := recoverBootSwitch(ctx, s, ad); !done || !on {
		t.Fatalf("with the gateway back the retry says done=%t on=%t; want on", done, on)
	}
	if sw, _ := s.AISwitch(ctx); !sw.On || sw.Rev != 0 || sw.BootOff {
		t.Fatalf("after the recovery the switch reads %+v; want on, rev 0 (no row written)", sw)
	}

	admin := NewMemStore(1)
	downgradeUnsetSwitch(admin)
	switchAI(t, admin, false)
	if done, on := recoverBootSwitch(ctx, admin, ad); !done || on || admin.bootSwitchOn() || admin.AIFlag().Load() {
		t.Fatal("the retry turned on a switch an admin turned off")
	}

	aiDefaultOn = false
	defer func() { aiDefaultOn = true }()
	forced := NewMemStore(1)
	if done, on := recoverBootSwitch(ctx, forced, ad); !done || on || forced.AIFlag().Load() {
		t.Fatal("the retry turned on a store GAOS_AI_DEFAULT=off started off")
	}
}

// TC-1238: the switch is always shown; an account that may not use it is told why.
func TestTheSwitchSaysWhyItIsDisabled(t *testing.T) {
	srv, s := newTestServer(t)
	downgradeUnsetSwitch(s)
	const form, off = `hx-post="integrations/aimanager"`, `disabled aria-describedby="aimWhy">Switch on</button>`
	const unlisted, noList = "this account is not on the list", "This deployment has no usable admin list"
	page := func() string { return do(t, srv, "GET", "/ui/bo/integrations", nil, boCookies()...).Body.String() }
	check := func(who string, want, not []string) {
		t.Helper()
		b := page()
		for _, w := range want {
			if !strings.Contains(b, w) {
				t.Errorf("%s: the page does not say %q", who, w)
			}
		}
		for _, n := range not {
			if strings.Contains(b, n) {
				t.Errorf("%s: the page must not say %q", who, n)
			}
		}
	}

	autoFixAdminsFile(t, 0o600, testEmail)
	check("an admin", []string{form, "GAOS tries again every minute"}, []string{off, unlisted, noList})
	autoFixAdminsFile(t, 0o600, "someone@else.test")
	check("an unlisted account", []string{off, unlisted}, []string{form, noList})
	autoFixAdminsFile(t, 0o644, testEmail)
	check("a loose list", []string{off, noList}, []string{form, unlisted})
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	check("no list", []string{off, noList}, []string{form, unlisted})
}
