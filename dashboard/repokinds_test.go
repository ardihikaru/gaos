package main

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// Release B, phase B1: repository kinds (D-103 §2).

// TC-819
func TestRepoKindsAreSavedAndValidated(t *testing.T) {
	st := NewMemStore(1)
	ctx := context.Background()
	if _, err := st.SetAssigned(ctx, "p-1", []string{"a-5"}, true, testEmail); err != nil {
		t.Fatal(err)
	}
	for name, kinds := range map[string]map[string]string{
		"not a repository of the product": {"loop/elsewhere": "be"},
		"an unknown kind":                 {"loop/laundry-api": "frontend"},
	} {
		if _, err := st.SetRepoKinds(ctx, "p-1", kinds, false, false, testEmail); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	res, err := st.SetRepoKinds(ctx, "p-1", map[string]string{"Loop/Laundry-API": "be", "loop/laundry-web": "fullstack"}, true, false, testEmail)
	if err != nil {
		t.Fatal(err)
	}
	m := masterOf(t, st, "p-1")
	if m.RepoKinds["loop/laundry-api"] != "be" || m.RepoKinds["loop/laundry-web"] != "fullstack" || !m.StagingCreates || m.AutoMergeSpecs {
		t.Errorf("saved %v staging=%t merge=%t", m.RepoKinds, m.StagingCreates, m.AutoMergeSpecs)
	}
	want := "repository kinds by "
	if len(res.NewEvents) != 1 || !strings.Contains(res.NewEvents[0].Text, want) ||
		!strings.Contains(res.NewEvents[0].Text, "loop/laundry-api=be loop/laundry-web=fullstack; staging creates on; spec auto-merge off") {
		t.Errorf("the event reads %+v", res.NewEvents)
	}
	// The map replaces: an empty value drops a kind.
	if _, err := st.SetRepoKinds(ctx, "p-1", map[string]string{"loop/laundry-api": "be", "loop/laundry-web": ""}, false, false, testEmail); err != nil {
		t.Fatal(err)
	}
	m = masterOf(t, st, "p-1")
	if len(m.RepoKinds) != 1 || m.StagingCreates {
		t.Errorf("after a replace %v staging=%t", m.RepoKinds, m.StagingCreates)
	}
	// Assignment is untouched.
	if !m.AssignedSet || strings.Join(m.Assigned, ",") != "a-5" {
		t.Errorf("kinds changed the assignment: %v %t", m.Assigned, m.AssignedSet)
	}
	// And the route: action=kinds, admins only, assignment untouched.
	srv, st2 := newTestServer(t)
	autoFixAdminsFile(t, 0o600, testEmail)
	body := url.Values{"product": {"p-1"}, "action": {"kinds"}, "kind.loop/laundry-web": {"fullstack"}, "autoMergeSpecs": {"on"}}.Encode()
	rec := formPost(t, srv, "/agents/assign", body, true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Repository kinds") {
		t.Fatalf("the kinds form answered %d", rec.Code)
	}
	if m := masterOf(t, st2, "p-1"); m.RepoKinds["loop/laundry-web"] != "fullstack" || !m.AutoMergeSpecs || m.AssignedSet {
		t.Errorf("the route saved %v merge=%t assignedSet=%t", m.RepoKinds, m.AutoMergeSpecs, m.AssignedSet)
	}
}

// TC-820: kinds and the two switches survive a restart on ArcadeDB.
func TestRepoKindsSurviveARestart(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := t.Context()
	tenant := "conf-repo-kinds-restart"
	first := newArcadeTestStore(t, arc, tenant)
	if _, err := first.SetRepoKinds(ctx, "p-1", map[string]string{"loop/laundry-api": "be"}, true, true, testEmail); err != nil {
		t.Fatal(err)
	}
	// D-140: the per-row setter persists through the same property.
	if _, err := first.SetRepoKind(ctx, "p-1", "loop/laundry-web", "fullstack", testEmail); err != nil {
		t.Fatal(err)
	}
	second, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatal(err)
	}
	m := masterOf(t, second, "p-1")
	if m.RepoKinds["loop/laundry-web"] != "fullstack" {
		t.Errorf("the per-row kind did not survive a reopen: %v", m.RepoKinds)
	}
	if m.RepoKinds["loop/laundry-api"] != "be" || !m.StagingCreates || !m.AutoMergeSpecs {
		t.Errorf("after a reopen %v staging=%t merge=%t", m.RepoKinds, m.StagingCreates, m.AutoMergeSpecs)
	}
	if o := masterOf(t, second, "p-2"); o.RepoKinds != nil || o.StagingCreates || o.AutoMergeSpecs {
		t.Errorf("an untouched product reopened with %v %t %t", o.RepoKinds, o.StagingCreates, o.AutoMergeSpecs)
	}
}

func stagingEvent(repo, commit string) PREvent {
	return PREvent{Kind: "staging", Type: prTypeStaging, Org: "loop", Repo: repo, Commit: commit}
}

// TC-821
func TestRunCardsCarryTheRepositoryKind(t *testing.T) {
	st := NewMemStore(1)
	ctx := context.Background()
	if _, err := st.SetRepoKinds(ctx, "p-1", map[string]string{"loop/laundry-api": "be"}, false, false, testEmail); err != nil {
		t.Fatal(err)
	}
	planned, _, _, _, err := st.PlanStagingCards(ctx, "p-1", stagingEvent("laundry-api", strings.Repeat("a", 40)))
	if err != nil || len(planned) != 1 {
		t.Fatalf("planned %v err %v", planned, err)
	}
	if c := prCards(t, st, "p-1")[planned[0]]; !hasLabel(c.Labels, LabelE2EKindBE) {
		t.Errorf("the staging run is labelled %v, want e2e-kind:be", c.Labels)
	}
	// A repository with no kind: no label.
	planned, _, _, _, _ = st.PlanStagingCards(ctx, "p-1", stagingEvent("laundry-web", strings.Repeat("b", 40)))
	if c := prCards(t, st, "p-1")[planned[0]]; repoKindOf(c.Labels) != "" {
		t.Errorf("an unconfigured repository's run is labelled %v", c.Labels)
	}
	// A pull request's automation card: no label.
	opened, _, _, _ := st.PlanPullRequestCards(ctx, "p-1", prEvent(prTypeOpened, "laundry-api", 61))
	for _, id := range opened {
		if c := prCards(t, st, "p-1")[id]; repoKindOf(c.Labels) != "" {
			t.Errorf("a pr.opened card %s is labelled %v", id, c.Labels)
		}
	}
	// The operator cannot set it.
	if _, err := st.SetTaskLabel(ctx, "p-1", opened[0], LabelE2EKindFullstack, testEmail); err == nil {
		t.Error("an operator set a repository-kind label")
	}
}

// capsServer answers the QA tool's capabilities route; it counts the calls.
func capsServer(t *testing.T, code *int, body *string, calls *int) *qaOutbound {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		w.WriteHeader(*code)
		_, _ = w.Write([]byte(*body))
	}))
	t.Cleanup(srv.Close)
	o := newQaOutbound(srv.URL, "tok-tok-tok-tok-tok-tok-tok-tok-tok-tok", nil)
	if o == nil {
		t.Skip("the test URL is not an allowed outbound origin")
	}
	return o
}

// TC-822
func TestKindAndAutoMergeAreSentOnlyWithTheCapability(t *testing.T) {
	ctx := context.Background()
	code, body, calls := 200, `{"capabilities":["kind","auto-merge"]}`, 0
	o := capsServer(t, &code, &body, &calls)
	if c := o.capabilities(ctx); !c["kind"] || !c["auto-merge"] {
		t.Fatalf("capabilities %v", c)
	}
	o.capabilities(ctx)
	if calls != 1 {
		t.Errorf("%d calls inside the cache window, want 1", calls)
	}
	// After the window an error keeps the last known set.
	o.capsAt = time.Now().Add(-qaCapsTTL - time.Second)
	code, body = 500, "no"
	if c := o.capabilities(ctx); !c["kind"] {
		t.Errorf("an error dropped the last known set: %v", c)
	}
	// A 404 is the empty set.
	o.capsAt = time.Now().Add(-qaCapsTTL - time.Second)
	code = 404
	if c := o.capabilities(ctx); len(c) != 0 {
		t.Errorf("a 404 answered %v", c)
	}
	// The body: omitempty keeps today's shape when nothing is set.
	b, _ := json.Marshal(qaStartIn{Product: "p-1", CaseCode: "A-1", Mode: "run"})
	if string(b) != `{"product":"p-1","caseCode":"A-1","mode":"run"}` {
		t.Errorf("an empty request reads %s", b)
	}
	yes := true
	b, _ = json.Marshal(qaStartIn{Product: "p-1", CaseCode: "A-1", Mode: "create", Kind: "be", AutoMerge: &yes})
	if !strings.Contains(string(b), `"kind":"be"`) || !strings.Contains(string(b), `"auto_merge":true`) {
		t.Errorf("a full request reads %s", b)
	}
	// The runner sends the kind only to a tool that lists it.
	for _, tc := range []struct {
		caps     map[string]bool
		wantKind string
	}{{nil, ""}, {map[string]bool{"kind": true}, "be"}} {
		st := NewMemStore(1)
		_, _ = st.SetRepoKinds(ctx, "p-1", map[string]string{"loop/laundry-api": "be"}, false, false, testEmail)
		if _, _, _, _, err := st.PlanStagingCards(ctx, "p-1", stagingEvent("laundry-api", strings.Repeat("c", 40))); err != nil {
			t.Fatal(err)
		}
		qa := &fakeQAJobs{statuses: []string{"running"}, caps: tc.caps}
		r := newQAJobRunner(st, qa, &prContextCache{}, nil, nil)
		r.autoMerge = func(context.Context, string) bool { return true }
		r.Tick(ctx)
		if len(qa.ins) != 1 || qa.ins[0].Kind != tc.wantKind || qa.ins[0].AutoMerge != nil {
			t.Errorf("caps %v sent %+v, want kind %q and no auto_merge on a run", tc.caps, qa.ins, tc.wantKind)
		}
	}
}

// TC-823
func TestNoKindIsTodaysBehaviour(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	planned, _, creates, _, err := st.PlanStagingCards(ctx, "p-1", stagingEvent("laundry-api", strings.Repeat("d", 40)))
	if err != nil || len(planned) != 1 || creates != 0 {
		t.Fatalf("planned %v creates %d err %v", planned, creates, err)
	}
	qa := &fakeQAJobs{statuses: []string{"succeeded"}, caps: map[string]bool{"kind": true, "auto-merge": true}}
	r := newQAJobRunner(st, qa, &prContextCache{}, nil, nil)
	r.Tick(ctx)
	if len(qa.ins) != 1 || qa.ins[0] != (qaStartIn{Product: "p-1", CaseCode: "*", Mode: "run"}) {
		t.Errorf("sent %+v, want today's run of every case", qa.ins)
	}
	r.Tick(ctx)
	c := prCards(t, st, "p-1")[planned[0]]
	if c.Status != StatusDone || strings.Contains(c.Reason, "kind not sent") {
		t.Errorf("the run ended %s %q", c.Status, c.Reason)
	}
}

// TC-824
func TestEveryReasonCarriesTheCase(t *testing.T) {
	ctx := context.Background()
	qa := &fakeQAJobs{statuses: []string{"awaiting_approval"}}
	r, st, _, e2e := e2eFixture(t, qa, "QA-case: CART-12\n")
	r.Tick(ctx) // started
	r.Tick(ctx) // waits for approval
	var reason string
	cards, _ := st.PRCards(ctx, "p-1")
	for _, c := range cards {
		if c.ID == e2e {
			reason = c.BlockReason
		}
	}
	if caseFromReason(reason) != "CART-12" || jobIDFromReason(reason) != "job-1" {
		t.Fatalf("the waiting reason %q lost the job or the case", reason)
	}
	// A restart adopts the job with its case: the row it records names it.
	st.mu.Lock()
	st.masterPtr("p-1").AutoFix.AutomationRepos = []string{"loop/laundry-auto"}
	st.mu.Unlock()
	qa2 := &fakeQAJobs{statuses: []string{"awaiting_approval"}, pr: "https://github.com/loop/laundry-auto/pull/9"}
	r2 := newQAJobRunner(st, qa2, &prContextCache{}, nil, nil)
	r2.Tick(ctx)
	r2.Tick(ctx)
	if len(qa2.started) != 0 {
		t.Errorf("an adopted job was started again: %v", qa2.started)
	}
	rows, _ := st.PullRequests(ctx, "p-1")
	found := false
	for _, row := range rows {
		found = found || (row.Kind == PRKindQA && row.Number == 9 && row.QACase == "CART-12")
	}
	if !found {
		t.Errorf("the adopted job's row does not name its case: %+v", rows)
	}
}

// ---------- D-140: the kind of one repository, the guide, the bulk save ----------

func kindStore(t *testing.T) *MemStore {
	t.Helper()
	st := NewMemStore(1)
	for _, r := range []string{"acme/route-api", "Acme/Route-Web"} {
		if _, err := st.SetRepoLinked(context.Background(), "p-1", r, true, 0, nil, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// TC-1207
func TestSetRepoKindChangesOneRepositoryAndKeepsTheRest(t *testing.T) {
	st := kindStore(t)
	ctx := context.Background()
	if _, err := st.SetRepoKinds(ctx, "p-1", map[string]string{"acme/route-api": "fullstack", "acme/route-web": "fullstack"}, true, true, testEmail); err != nil {
		t.Fatal(err)
	}
	res, err := st.SetRepoKind(ctx, "p-1", "ACME/Route-API", "be", testEmail)
	if err != nil {
		t.Fatal(err)
	}
	m := masterOf(t, st, "p-1")
	if m.RepoKinds["acme/route-api"] != "be" || m.RepoKinds["acme/route-web"] != "fullstack" || !m.StagingCreates || !m.AutoMergeSpecs {
		t.Errorf("one kind changed, the rest must stay: %v staging=%t merge=%t", m.RepoKinds, m.StagingCreates, m.AutoMergeSpecs)
	}
	if len(res.NewEvents) != 1 {
		t.Fatalf("one change, one event: %+v", res.NewEvents)
	}
	text := res.NewEvents[0].Text
	if !strings.Contains(text, "kind of acme/route-api frontend and backend → backend only by ") || strings.Contains(text, testEmail) {
		t.Errorf("the event must read <prev> → <new> with the stored spelling and the alias, never the email: %q", text)
	}
	// An unchanged kind writes nothing and emits nothing.
	res, err = st.SetRepoKind(ctx, "p-1", "acme/route-api", "be", testEmail)
	if err != nil || len(res.NewEvents) != 0 || res.Master == nil {
		t.Errorf("an unchanged kind: err=%v events=%d master=%v", err, len(res.NewEvents), res.Master != nil)
	}
	// An empty kind clears one row; the last one leaves no map.
	if _, err := st.SetRepoKind(ctx, "p-1", "acme/route-api", "", testEmail); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetRepoKind(ctx, "p-1", "acme/route-web", "", testEmail); err != nil {
		t.Fatal(err)
	}
	if m := masterOf(t, st, "p-1"); m.RepoKinds != nil || !m.StagingCreates {
		t.Errorf("after clearing both: %v staging=%t", m.RepoKinds, m.StagingCreates)
	}
}

// TC-1208
func TestSetRepoKindRefusesAnUnlinkedRepositoryABadKindAndAReplay(t *testing.T) {
	st := kindStore(t)
	ctx := context.Background()
	rr := refusalOf(t, func() error { _, err := st.SetRepoKind(ctx, "p-1", "acme/elsewhere", "be", testEmail); return err }())
	if rr.Status != http.StatusNotFound || rr.Msg != "Not linked: acme/elsewhere." {
		t.Errorf("an unlinked entry: %d %q", rr.Status, rr.Msg)
	}
	if _, err := st.SetRepoKind(ctx, "p-9", "acme/route-api", "be", testEmail); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown product stays ErrNotFound: %v", err)
	}
	for _, bad := range []string{"frontend", "FULLSTACK ", "Be", "zzz-kind"} {
		rr := refusalOf(t, func() error { _, err := st.SetRepoKind(ctx, "p-1", "acme/route-api", bad, testEmail); return err }())
		if rr.Status != http.StatusUnprocessableEntity || rr.Msg != "A repository kind is be, fe or fullstack." {
			t.Errorf("kind %q: %d %q", bad, rr.Status, rr.Msg)
		}
	}
	if m := masterOf(t, st, "p-1"); m.RepoKinds != nil {
		t.Errorf("a refusal must store nothing: %v", m.RepoKinds)
	}
	if _, err := (readOnly{st}).SetRepoKind(ctx, "p-1", "acme/route-api", "be", testEmail); err == nil {
		t.Error("the replay store must refuse a kind change")
	}
}

// TC-1211
func TestTheKindGuideStatesEveryEffectAndFollowsTheInstancePolicy(t *testing.T) {
	// The instance line follows the client the reviewer uses, with Fetch's predicate.
	if g := kindGuideOf(nil); g != (KindGuide{}) {
		t.Errorf("no client offers nothing: %+v", g)
	}
	cl := func(url string, disabled bool, kinds ...string) *codingPolicyClient {
		c := &codingPolicyClient{baseURL: url, disabled: disabled, kinds: map[string]bool{}}
		for _, k := range kinds {
			c.kinds[k] = true
		}
		return c
	}
	for name, tc := range map[string]struct {
		c    *codingPolicyClient
		want KindGuide
	}{
		"no base url":         {cl("", false), KindGuide{}},
		"disabled":            {cl("http://policy.invalid/x", true, "fe"), KindGuide{}},
		"backend only":        {cl("http://policy.invalid/x", false), KindGuide{Backend: true}},
		"frontend listed":     {cl("http://policy.invalid/x", false, "fe"), KindGuide{Backend: true, Frontend: true}},
		"automation listed":   {cl("http://policy.invalid/x", false, "auto"), KindGuide{Backend: true, Automation: true}},
		"both optional kinds": {cl("http://policy.invalid/x", false, "fe", "auto"), KindGuide{Backend: true, Frontend: true, Automation: true}},
	} {
		if got := kindGuideOf(tc.c); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
	// The sentences a change answers with, verbatim (§2.2).
	on, off := KindGuide{Backend: true}, KindGuide{}
	for name, tc := range map[string]struct{ got, want string }{
		"be with policy": {kindToast("acme/route-api", "", "be", on, false, false),
			"acme/route-api: Backend only. Its pull requests go to the backend reviewer with the backend coding policy. Its staging runs cover the API and GraphQL cases when the QA tool supports kinds."},
		"be without policy": {kindToast("acme/route-api", "", "be", off, false, false),
			"acme/route-api: Backend only. Its pull requests go to the backend reviewer; this instance has no coding policy to attach. Its staging runs cover the API and GraphQL cases when the QA tool supports kinds."},
		"first be": {kindToast("acme/route-api", "fullstack", "be", on, true, false),
			"acme/route-api: Backend only. Its pull requests go to the backend reviewer with the backend coding policy. Its staging runs cover the API and GraphQL cases when the QA tool supports kinds. Frontend-and-backend repositories of this product stop creating API specs."},
		"fullstack": {kindToast("acme/route-web", "", "fullstack", on, false, false),
			"acme/route-web: Frontend and backend. Its reviewer is chosen from the changed files. Its staging runs cover every case and may write browser specs."},
		"none after be": {kindToast("acme/route-api", "be", "", on, false, false),
			"acme/route-api: No kind. Its reviewer is chosen from the changed files, with no backend coding policy. Its staging runs cover every case. It no longer gets the backend reviewer or the backend coding policy."},
		"unchanged": {kindToast("acme/route-api", "be", "be", on, false, false), "acme/route-api is already backend only."},
		"shared": {kindToast("acme/route-web", "fullstack", "", on, false, true),
			"acme/route-web: No kind. Its reviewer is chosen from the changed files, with no backend coding policy. Its staging runs cover every case. Only the first product that lists it gets its events."},
	} {
		if tc.got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", name, tc.got, tc.want)
		}
	}
	// The guide on the page, in the block and in the Agents panel, names every effect and carries no secret.
	e := newRepoEnv(t, true)
	c := cl("http://policy.invalid:9080/catalog", false, "fe")
	c.token = "tok-secret-value"
	e.srv.flow = &prFlow{policy: c}
	if _, err := e.st.SetRepoLinked(context.Background(), "p-1", "acme/route-api", true, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"block": "/products/p-1?tab=brd", "agents panel": "/ui/bo/agents?product=p-1"} {
		rec := do(t, e.srv, "GET", path, nil, boCookies()...)
		if rec.Code != 200 {
			t.Fatalf("%s answered %d", name, rec.Code)
		}
		text := plainText(rec.Body.String())
		for _, want := range []string{"backend reviewer", "first assigned reviewer", "coding policy", "not posted", "when it supports kinds",
			"create missing automation", "Backend coding policy available", "Frontend policy available", "Automation policy off"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: the guide lacks %q", name, want)
			}
		}
		if strings.Contains(rec.Body.String(), "policy.invalid") || strings.Contains(rec.Body.String(), "tok-secret-value") {
			t.Errorf("%s: the page leaks the policy URL or token", name)
		}
	}
}

// TC-1212
func TestTheBulkSaveAppliesOnlyTheRowsTheUserChanged(t *testing.T) {
	srv, st := newTestServer(t)
	autoFixAdminsFile(t, 0o600, testEmail)
	ctx := context.Background()
	for _, r := range []string{"acme/route-api", "acme/route-web"} {
		if _, err := st.SetRepoLinked(ctx, "p-1", r, true, 0, nil, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	// The Agents form was rendered with no kind set; meanwhile another admin sets one per row.
	if _, err := st.SetRepoKind(ctx, "p-1", "acme/route-api", "be", testEmail); err != nil {
		t.Fatal(err)
	}
	stale := url.Values{"product": {"p-1"}, "action": {"kinds"}, "stagingCreates": {"on"},
		"kind.acme/route-api": {""}, "orig.acme/route-api": {""}, // untouched in the form: must not revert the change above
		"kind.acme/route-web": {"fullstack"}, "orig.acme/route-web": {""}} // changed in the form: applied
	if rec := formPost(t, srv, "/agents/assign", stale.Encode(), true); rec.Code != http.StatusOK {
		t.Fatalf("the stale save answered %d", rec.Code)
	}
	m := masterOf(t, st, "p-1")
	if m.RepoKinds["acme/route-api"] != "be" || m.RepoKinds["acme/route-web"] != "fullstack" || !m.StagingCreates {
		t.Errorf("a stale form must not revert a per-row change, and must apply its own: %v staging=%t", m.RepoKinds, m.StagingCreates)
	}
	// A form without orig fields (an older client) applies every row, as before.
	old := url.Values{"product": {"p-1"}, "action": {"kinds"}, "kind.acme/route-api": {"fullstack"}, "kind.acme/route-web": {""}}
	if rec := formPost(t, srv, "/agents/assign", old.Encode(), true); rec.Code != http.StatusOK {
		t.Fatalf("the older form answered %d", rec.Code)
	}
	if m := masterOf(t, st, "p-1"); m.RepoKinds["acme/route-api"] != "fullstack" || len(m.RepoKinds) != 1 {
		t.Errorf("without orig every row applies: %v", m.RepoKinds)
	}
}

// plainText strips tags and collapses white space, so a test reads the words a person reads.
func plainText(s string) string {
	s = regexp.MustCompile(`(?s)<[^>]*>`).ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(html.UnescapeString(s)), " ")
}

// TC-1242: a repository of kind fe is reviewed as frontend whatever changed, and its staging runs are
// labelled with the QA tool's existing vocabulary.
func TestAFrontendRepositoryKeepsItsReviewerAndPolicy(t *testing.T) {
	files := []ghFile{{Filename: "schema/a.graphql"}, {Filename: "db/a.sql"}, {Filename: "Dockerfile"}, {Filename: ".github/workflows/ci.yml"}}
	if got := classifyReviewer(files, RepoKindFE, "", false); got != roleReviewerFE {
		t.Errorf("a frontend repository's reviewer is %q; want %q", got, roleReviewerFE)
	}
	if got := classifyReviewer(files, "", "", false); got == roleReviewerFE {
		t.Error("the same files with no kind must not pick the frontend reviewer, or this test proves nothing")
	}
	if !strings.Contains(reviewerLensRules(roleReviewerFE), "in CI files workflow triggers, untrusted inputs") {
		t.Error("the frontend lens lacks the CI checks its repository's workflow changes need")
	}

	// The flow reads no changed file to decide, and the card gets the frontend catalog even after the
	// assignment gate gave it to another reviewer.
	st := kindStore(t)
	ctx := context.Background()
	if _, err := st.SetRepoKind(ctx, "p-1", "Acme/Route-Web", RepoKindFE, testEmail); err != nil {
		t.Fatal(err)
	}
	f := &prFlow{st: st, gh: countingPR{pr: openPR(), calls: new(int)}, ctx: &prContextCache{}, logf: func(string, ...any) {}}
	ev := prEvent(prTypeOpened, "route-web", 5)
	ev.Org = "acme"
	if _, stop := f.classifyReviewerRole(ctx, masterOf(t, st, "p-1"), &ev); stop || ev.ReviewerRole != roleReviewerFE {
		t.Errorf("the flow classified %q; want %q", ev.ReviewerRole, roleReviewerFE)
	}
	_, kind, auto := f.repoKind(ctx, "acme", "route-web")
	if got := policyKindFor(kind, auto, roleReviewerLegacy); got != policyKindFE {
		t.Errorf("a re-roled card's catalog is %q; want fe", got)
	}

	m := masterOf(t, st, "p-1")
	stg := PREvent{Type: prTypeStaging, Org: "acme", Repo: "route-web", Commit: "abc"}
	out := withRepoKind(m, stg, []prCardSpec{{Job: "x"}})
	if len(out[0].Labels) != 1 || out[0].Labels[0] != LabelE2EKindFullstack {
		t.Errorf("a frontend staging run is labelled %v; want %s", out[0].Labels, LabelE2EKindFullstack)
	}
	if lv := createLevels(m, RepoKindFE); !lv["WEB"] || !lv["E2E"] || lv["API"] {
		t.Errorf("a frontend create is for %v; want WEB and E2E only", lv)
	}
	for want, got := range map[string]string{
		"acme/w: Frontend only. Its pull requests go to the frontend reviewer with the frontend coding policy. Its staging runs cover every case and may write browser specs.":                        kindToast("acme/w", "", "fe", KindGuide{Backend: true, Frontend: true}, false, false),
		"acme/w: Frontend only. Its pull requests go to the frontend reviewer; this instance has no frontend coding policy to attach. Its staging runs cover every case and may write browser specs.": kindToast("acme/w", "", "fe", KindGuide{Backend: true}, false, false),
	} {
		if got != want {
			t.Errorf("toast:\n got %q\nwant %q", got, want)
		}
	}
	if got := kindToast("acme/w", "fe", "", KindGuide{}, false, false); !strings.HasSuffix(got, "It no longer always gets the frontend reviewer.") {
		t.Errorf("leaving fe says %q", got)
	}
}
