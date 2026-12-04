package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// D-104's uses end to end against a fake tracker behind the contract (D-118): the code check and its
// alert (TC-845), the login step of the notifier (TC-846), the QA's notice and the write-back
// (TC-847), two profiles (TC-1012), the code from the key (TC-1015) and the alias (TC-1019).

const (
	trCodeOK       = "DEMO-FEATURE-00001"
	trCodeDeleted  = "DEMO-FEATURE-00002"
	trCodeOther    = "OTHER-FEATURE-00003"
	trCodeArchived = "DEMO-FEATURE-00004"
	trCodeMissing  = "DEMO-FEATURE-09999"
	trNumberDev    = "6281234567890"
	trNumberQA     = "6289876543210"
)

func trFlowFake() *fakeTracker {
	return &fakeTracker{
		tasks: map[string]trTaskRow{
			trCodeOK:       {Code: trCodeOK, State: taskStateActive, ProductCode: "DEMO", QAID: "u-qa"},
			trCodeDeleted:  {Code: trCodeDeleted, State: taskStateDeleted, ProductCode: "DEMO"},
			trCodeOther:    {Code: trCodeOther, State: taskStateActive, ProductCode: "OTHER"},
			trCodeArchived: {Code: trCodeArchived, State: taskStateArchived, ProductCode: "DEMO"},
		},
		users: []trPerson{
			{ID: "u-dev", Username: "dev.one", Name: "Dev One", Role: "Developer", WhatsApp: trNumberDev, WAActive: true, GitHub: "dev", Checked: true},
			{ID: "u-qa", Username: "qa.one", Name: "QA One", Role: "QA", WhatsApp: trNumberQA, WAActive: true, GitHub: "qa-one", Checked: true},
		},
	}
}

// trBindOn binds a product of st to DEMO on profile acme.
func trBindOn(t *testing.T, st Store, id string) {
	t.Helper()
	if _, err := st.SetThirdParty(context.Background(), id, ThirdPartyLink{Kind: ThirdPartyTaskTracker, Enabled: true, Connection: "acme", ProductCode: "DEMO"}, testEmail); err != nil {
		t.Fatal(err)
	}
}

// trBind binds p-1 of st to DEMO on profile acme and lists it for the PR template.
func trBind(t *testing.T, st *MemStore) {
	t.Helper()
	t.Setenv("GAOS_PR_TEMPLATE_PRODUCTS", "p-1")
	if _, err := st.SetThirdParty(context.Background(), "p-1", ThirdPartyLink{Kind: ThirdPartyTaskTracker, Enabled: true, Connection: "acme", ProductCode: "DEMO"}, testEmail); err != nil {
		t.Fatal(err)
	}
}

// TC-845
func TestTaskCodeValidationAlert(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(100_000, 0)
	n, _, phones := notifyFixture(t, 200)
	st := bundleStore(t, "loop/laundry-api#1", "loop/laundry-api#2", "loop/laundry-api#3", "loop/laundry-api#4",
		"loop/laundry-api#5", "loop/laundry-api#6", "loop/laundry-api#7")
	n.st = st
	trBind(t, st)
	f := trFlowFake()
	l := trTestLink(t, st, f)
	var bodies []string
	run := func(l *trackerLink, ref, code string, opened time.Duration) {
		t.Helper()
		st.mu.Lock()
		r := st.pullRequests[keyOf(ref)]
		r.OpenedAt = now.Add(-opened).Unix()
		st.pullRequests[keyOf(ref)] = r
		st.mu.Unlock()
		row, _, err := st.ApplyBundleLinks(ctx, "p-1", keyOf(ref), prTemplate{Present: true, TaskCode: code}, now.Unix())
		if err != nil {
			t.Fatal(err)
		}
		p := &fixPRPoller{st: st, logf: func(string, ...any) {}, alert: prAlerter{post: recordPoster{&bodies}, nt: n}, tracker: l}
		p.maybeAlertUnknown(ctx, row, now)
	}

	run(l, "loop/laundry-api#1", trCodeMissing, 5*time.Minute)
	if len(bodies) != 0 || f.calls() != 0 {
		t.Errorf("a row inside its 10-minute grace was checked or alerted: %v, %d call(s)", bodies, f.calls())
	}
	run(l, "loop/laundry-api#1", trCodeMissing, 11*time.Minute)
	run(l, "loop/laundry-api#1", trCodeMissing, 12*time.Minute)
	if len(bodies) != 1 || !strings.Contains(bodies[0], trCodeMissing+" is not an open task of this product in the task tracker") || len(*phones) != 1 ||
		!strings.Contains((*phones)[0], "does not know") {
		t.Fatalf("an unknown code: %d comment(s) %v and %d line(s), want one of each, once", len(bodies), bodies, len(*phones))
	}
	if got := bundleRow(t, st, "loop/laundry-api#1").Alerted; got != alertUnknownTask {
		t.Errorf("the row must record the alert, got %q", got)
	}
	if bundleRow(t, st, "loop/laundry-api#1").BundleKey != "task:"+trCodeMissing {
		t.Error("a row with an unknown code must keep its bundle")
	}
	for i, code := range []string{trCodeDeleted, trCodeOther, trCodeArchived} {
		bodies = nil
		run(l, "loop/laundry-api#"+itoa(i+2), code, time.Hour)
		if len(bodies) != 1 {
			t.Errorf("%s gave %d comment(s), want one", code, len(bodies))
		}
		if len(bodies) == 1 && !strings.Contains(bodies[0], code+" is not an open task of this product in the task tracker") {
			t.Errorf("every failing case must get the one text, which names no owner: %v", bodies)
		}
	}
	// A row alerted for a missing code is told once more when its code is wrong; the cache spares a call.
	calls := f.calls()
	if _, err := st.SetPRAlerted(ctx, "p-1", keyOf("loop/laundry-api#5"), alertNoTaskCode); err != nil {
		t.Fatal(err)
	}
	bodies = nil
	run(l, "loop/laundry-api#5", trCodeMissing, time.Hour)
	if len(bodies) != 1 || f.calls() != calls {
		t.Errorf("a row alerted no-task-code with a wrong code: %d comment(s), %d new call(s); want one comment from the cache", len(bodies), f.calls()-calls)
	}
	bodies = nil
	run(l, "loop/laundry-api#6", trCodeOK, time.Hour)
	if len(bodies) != 0 {
		t.Errorf("a valid code was alerted: %v", bodies)
	}

	// The tracker refusing the credential: no alert, and after it nothing is called.
	down := &fakeTracker{force: "16"}
	l2 := trTestLink(t, st, down)
	bodies = nil
	run(l2, "loop/laundry-api#7", "DEMO-FEATURE-08888", time.Hour)
	run(l2, "loop/laundry-api#7", "DEMO-FEATURE-08888", time.Hour)
	if len(bodies) != 0 || down.calls() != 1 || bundleRow(t, st, "loop/laundry-api#7").Alerted != "" {
		t.Errorf("with the breaker open: %d comment(s) and %d call(s); want none and one", len(bodies), down.calls())
	}
	// A product not in GAOS_PR_TEMPLATE_PRODUCTS is never checked.
	t.Setenv("GAOS_PR_TEMPLATE_PRODUCTS", "p-2")
	l3 := trTestLink(t, st, trFlowFake())
	run(l3, "loop/laundry-api#7", "DEMO-FEATURE-07777", time.Hour)
	if len(bodies) != 0 {
		t.Error("a product outside the template list was checked")
	}
}

// TC-846
func TestNotifyLoginThroughTracker(t *testing.T) {
	ctx := context.Background()
	n, st, phones := notifyFixture(t, 200)
	trBind(t, st)
	l := trTestLink(t, st, trFlowFake())
	if err := l.conns["acme"].people.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	n.tracker = l
	task := TaskRecord{ID: "wf-pr-p-1-x-1-pr-reviewer", DeskID: "p-1", DedupKey: "loop/laundry-api#9:pr-reviewer"}

	n.Notify(ctx, task, "review:high", "review held")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], trNumberDev+"@s.whatsapp.net") {
		t.Fatalf("a login with no contact must reach its tracker person: %v", *phones)
	}
	n.NotifyPR(ctx, "p-1", "loop", "laundry-api", 9, "pr:"+alertUnknownTask, "A pull request names a task code the task tracker does not know", "")
	if len(*phones) != 2 || !strings.Contains((*phones)[1], trNumberDev+"@s.whatsapp.net") {
		t.Errorf("NotifyPR must take the same step: %v", *phones)
	}
	aliases := ""
	for _, e := range st.events {
		if e.Type == ContactNotified {
			aliases += fmt.Sprintf("%+v\n", e)
		}
	}
	if !strings.Contains(aliases, "ext:dev-one") {
		t.Errorf("the notice is not recorded under the ext: alias: %s", aliases)
	}
	if strings.Contains(fmt.Sprintf("%+v", st.events), trNumberDev) {
		t.Error("a tracker number reached the event stream")
	}

	*phones = nil
	n.Notify(ctx, TaskRecord{ID: "wf-e2e-1", DeskID: "p-1", DedupKey: "loop/laundry-api#9:e2e-auto"}, "e2e:approval", "approve the spec")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], testGroup) {
		t.Errorf("an approval must stay with the group: %v", *phones)
	}
	*phones = nil
	n.NotifyPR(ctx, "p-1", "loop", "laundry-api", 9, "bundle:failure", "A test plan failed", "")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], testGroup) {
		t.Errorf("a bundle kind must stay with the group: %v", *phones)
	}

	// A contact that filters the kind out keeps its opt-out: the group, not the tracker.
	if _, err := st.UpsertContact(ctx, Contact{GitHubLogin: "dev", DisplayName: "Dev", Destination: "6281200000555@s.whatsapp.net", NotifyOn: []string{"e2e:failure"}}, "o@x.y"); err != nil {
		t.Fatal(err)
	}
	*phones = nil
	n.Notify(ctx, task, "review:high", "review held")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], testGroup) || strings.Contains((*phones)[0], trNumberDev) {
		t.Errorf("a contact that filters the kind out must send it to the group: %v", *phones)
	}
	// A contact that wants it wins over the tracker.
	st.UpsertContact(ctx, Contact{GitHubLogin: "dev", DisplayName: "Dev", Destination: "6281200000555@s.whatsapp.net"}, "o@x.y")
	*phones = nil
	n.Notify(ctx, task, "review:high", "review held")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], "6281200000555@s.whatsapp.net") {
		t.Errorf("a contact must win over the tracker: %v", *phones)
	}
	// Not ready (the binding disabled): the group.
	st.DeleteContact(ctx, "", "dev", "o@x.y")
	st.SetThirdParty(ctx, "p-1", ThirdPartyLink{Kind: ThirdPartyTaskTracker, Connection: "acme", ProductCode: "DEMO"}, testEmail)
	*phones = nil
	n.Notify(ctx, task, "review:high", "review held")
	if len(*phones) != 1 || !strings.Contains((*phones)[0], testGroup) {
		t.Errorf("with the binding disabled the line must go to the group: %v", *phones)
	}
}

// TC-847
func TestTestPlanReadyAndWriteBack(t *testing.T) {
	ctx := context.Background()
	st := bundleStore(t, "loop/laundry-api#1", "loop/laundry-api#2", "loop/laundry-api#3")
	trBind(t, st)
	for _, ref := range []string{"loop/laundry-api#1", "loop/laundry-api#2"} {
		st.ApplyBundleLinks(ctx, "p-1", keyOf(ref), prTemplate{Present: true, TaskCode: trCodeOK}, 1)
	}
	st.AdvancePullRequest(ctx, "p-1", keyOf("loop/laundry-api#1"), PRFields{State: PRStateMerged, CheckedAt: time.Now().Unix()})
	st.AdvancePullRequest(ctx, "p-1", keyOf("loop/laundry-api#2"), PRFields{State: PRStateClosed, CheckedAt: time.Now().Unix()})
	card, _, _, err := st.PlanBundleCard(ctx, "p-1", "task:"+trCodeOK, 1)
	if err != nil {
		t.Fatal(err)
	}
	walkTo(t, st, card.ID, StatusReview)
	f := trFlowFake()
	l := trTestLink(t, st, f)
	if err := l.conns["acme"].people.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	var sent []caseProposalIn
	var direct []string
	tp := &testPlanner{st: qaCatalogStore{st}, qa: fakeProposer{sent: &sent, codes: map[string]bool{}}, logf: func(string, ...any) {}, tracker: l,
		direct: func(_ context.Context, _ TaskRecord, kind, text, dest, alias string) {
			direct = append(direct, kind+"|"+dest+"|"+alias+"|"+text)
		}}
	reply := "```" + TestPlanFence + "\n" + `{"cases":[{"action":"create","epic":"OUTREG","title":"t","scenario":"s","polarity":"+","level":"E2E","priority":"P2"},{"action":"link","caseCode":"TC-OUTREG-004","note":"n"}]}` + "\n```"
	c, _ := st.APICardGet(ctx, "p-1", card.ID, "", "")
	tp.afterRun(ctx, c, reply)
	if done, _ := st.APICardGet(ctx, "p-1", card.ID, "", ""); done.Status != StatusDone {
		t.Fatalf("the planner card is %s, want DONE", done.Status)
	}
	if len(direct) != 1 || !strings.HasPrefix(direct[0], KindBundlePlanned+"|"+trNumberQA+"@s.whatsapp.net|ext:qa-one|A test plan is ready: 1 draft case(s), 1 link(s)") {
		t.Errorf("the QA notice is %v; want one bundle:planned line to the task's QA", direct)
	}
	if len(f.comments) != 1 {
		t.Fatalf("the write-back wrote %d comment(s), want one", len(f.comments))
	}
	code, text, _ := strings.Cut(f.comments[0], "|")
	marker := "[gaos bundle task:" + trCodeOK + " · card " + card.ID + "]"
	if code != trCodeOK || !strings.Contains(text, "finished: 1 merged, 1 closed without merging") ||
		!strings.Contains(text, "https://github.com/loop/laundry-api/pull/1") || strings.Contains(text, "/pull/2") ||
		!strings.Contains(text, "TC-OUTREG-004") || !strings.HasSuffix(text, marker) || utf8.RuneCountInString(text) > trCommentRunes {
		t.Errorf("the write-back on %s reads %q", code, text)
	}

	// Another product's task, or a pr: bundle: nothing is written and nobody is told.
	f.comments, direct = nil, nil
	tp.afterDone(ctx, c, "p-1", "task:"+trCodeOther, nil, 1, 0, 0, nil)
	tp.afterDone(ctx, c, "p-1", "task:"+trCodeMissing, nil, 1, 0, 0, nil)
	tp.afterDone(ctx, c, "p-1", "pr:loop/laundry-api#3", nil, 1, 0, 0, nil)
	if len(f.comments) != 0 || len(direct) != 0 {
		t.Errorf("another product's task, an unknown task or a pr: bundle got %v and %v", f.comments, direct)
	}
	// A plan with no cases writes back but tells nobody.
	tp.afterDone(ctx, c, "p-1", "task:"+trCodeOK, nil, 0, 0, 2, nil)
	if len(f.comments) != 1 || len(direct) != 0 {
		t.Errorf("an empty plan: %d comment(s), %d line(s); want one and none", len(f.comments), len(direct))
	}

	// The text: case codes filtered, at most ten URLs, cut to 1500 runes with the marker kept.
	var rows []PullRequest
	for i := 0; i < 30; i++ {
		rows = append(rows, PullRequest{BundleKey: "task:X-1", Kind: PRKindReview, State: PRStateMerged,
			Repo: "loop/" + strings.Repeat("ŵ", 80), Number: i + 1})
	}
	long := trackerWriteBack("task:X-1", "card-1", rows, 1, 1, 0, []string{"TC-OK-001", "bad code<script>", "TC-OK-002"})
	if utf8.RuneCountInString(long) > trCommentRunes || !strings.HasSuffix(long, "[gaos bundle task:X-1 · card card-1]") {
		t.Errorf("a long write-back is %d runes or lost its marker", utf8.RuneCountInString(long))
	}
	short := trackerWriteBack("task:X-1", "card-1", rows[:12], 1, 1, 0, []string{"TC-OK-001", "bad code<script>", "TC-OK-002"})
	if strings.Count(short, "https://github.com/") != 10 || !strings.Contains(short, "… and 2 more") ||
		!strings.Contains(short, "TC-OK-001, TC-OK-002") || strings.Contains(short, "<script>") {
		t.Errorf("the write-back must list ten URLs, say how many more, and keep only valid case codes: %s", short)
	}
}

// trTwoLinks is a link with two profiles: acme (p-1, DEMO) to fa and beta (p-2, BETA) to fb.
func trTwoLinks(t *testing.T, st Store, fa, fb *fakeTracker) *trackerLink {
	t.Helper()
	root := t.TempDir()
	writeProfile(t, root, "acme", trProfileFiles(startFakeTracker(t, fa), "p-1 DEMO\n"))
	writeProfile(t, root, "beta", trProfileFiles(startFakeTracker(t, fb), "p-2 BETA\n"))
	ps, _ := loadTrackerProfiles(root, func(string, ...any) {})
	return newTrackerLink(st, ps)
}

// TC-1012: two products on two profiles each reach their own tracker's people, and one profile's
// open breaker leaves the other product ready.
func TestTrackerTwoConnectionsIsolated(t *testing.T) {
	ctx := context.Background()
	n, st, phones := notifyFixture(t, 200)
	t.Setenv("GAOS_PR_TEMPLATE_PRODUCTS", "p-1,p-2")
	fa := trFlowFake()
	fb := &fakeTracker{users: []trPerson{{ID: "b-dev", Username: "dev.beta", Name: "Dev Beta", WhatsApp: "6287700000001", WAActive: true, GitHub: "dev", Checked: true}}}
	l := trTwoLinks(t, st, fa, fb)
	st.SetThirdParty(ctx, "p-1", ThirdPartyLink{Kind: ThirdPartyTaskTracker, Enabled: true, Connection: "acme", ProductCode: "DEMO"}, testEmail)
	st.SetThirdParty(ctx, "p-2", ThirdPartyLink{Kind: ThirdPartyTaskTracker, Enabled: true, Connection: "beta", ProductCode: "BETA"}, testEmail)
	for _, name := range []string{"acme", "beta"} {
		if err := l.conns[name].people.refresh(ctx); err != nil {
			t.Fatal(err)
		}
	}
	n.tracker = l
	_ = phones
	book := n.contactBook(ctx)
	d1, _ := n.viaTracker(ctx, book, "p-1", "dev", "review:high", "", "group")
	d2, _ := n.viaTracker(ctx, book, "p-2", "dev", "review:high", "", "group")
	if d1 != trNumberDev+"@s.whatsapp.net" || d2 != "6287700000001@s.whatsapp.net" {
		t.Fatalf("each product must reach its own tracker's person: %q %q", d1, d2)
	}
	l.conns["acme"].cl.openUntil = time.Now().Add(time.Hour)
	m1, _ := st.Master(ctx, "p-1")
	m2, _ := st.Master(ctx, "p-2")
	if _, _, ok := l.ready(m1); ok {
		t.Error("p-1 is ready although its profile's breaker is open")
	}
	if _, c, ok := l.ready(m2); !ok || c.name != "beta" {
		t.Error("one profile's open breaker made the other product not ready")
	}
}

// TC-1015: the write-back's task code is read from the bundle key, never from the rows.
func TestTaskCodeComesFromTheKey(t *testing.T) {
	ctx := context.Background()
	st := bundleStore(t, "loop/laundry-api#1", "loop/laundry-api#2")
	trBind(t, st)
	f := trFlowFake()
	f.tasks["DEMO-FEATURE-00009"] = trTaskRow{Code: "DEMO-FEATURE-00009", State: taskStateActive, ProductCode: "DEMO", QAID: "u-qa"}
	l := trTestLink(t, st, f)
	tp := &testPlanner{st: st, logf: func(string, ...any) {}, tracker: l}
	// A row whose code was edited to another task after planning: the key still decides.
	rows := []PullRequest{{BundleKey: "task:" + trCodeOK, TaskCode: "DEMO-FEATURE-00009", Kind: PRKindReview, State: PRStateMerged, Repo: "loop/laundry-api", Number: 1}}
	tp.afterDone(ctx, TaskRecord{ID: "c-1"}, "p-1", "task:"+trCodeOK, rows, 0, 0, 0, nil)
	if len(f.comments) != 1 || !strings.HasPrefix(f.comments[0], trCodeOK+"|") {
		t.Fatalf("the write-back went to %v, want %s from the key", f.comments, trCodeOK)
	}
	// A planned bundle still under a prefix GAOS no longer issues: its suffix is the code.
	f.comments = nil
	tp.afterDone(ctx, TaskRecord{ID: "c-2"}, "p-1", "legacy:"+trCodeOK, nil, 0, 0, 0, nil)
	if len(f.comments) != 1 || !strings.HasPrefix(f.comments[0], trCodeOK+"|") {
		t.Errorf("a legacy-prefix bundle wrote %v, want its suffix's task", f.comments)
	}
	// A pr: bundle has no code, whatever its rows carry.
	f.comments = nil
	rows[0].BundleKey = "pr:loop/laundry-api#1"
	tp.afterDone(ctx, TaskRecord{ID: "c-3"}, "p-1", "pr:loop/laundry-api#1", rows, 1, 0, 0, nil)
	if len(f.comments) != 0 {
		t.Errorf("a pr: bundle wrote back: %v", f.comments)
	}
	if bundleTaskCode("pr:a/b#1") != "" || bundleTaskCode("task:X-1") != "X-1" || bundleTaskCode("nokey") != "" {
		t.Error("bundleTaskCode does not follow the key rule")
	}
}

// TC-1019: the stored alias is ext: plus the sanitised username.
func TestTrackerAliasIsSanitised(t *testing.T) {
	ctx := context.Background()
	n, st, _ := notifyFixture(t, 200)
	trBind(t, st)
	f := trFlowFake()
	f.users[0].Username = "dev:one two\nthree"
	l := trTestLink(t, st, f)
	if err := l.conns["acme"].people.refresh(ctx); err != nil {
		t.Fatal(err)
	}
	n.tracker = l
	_, alias := n.viaTracker(ctx, n.contactBook(ctx), "p-1", "dev", "review:high", "", "group")
	if !strings.HasPrefix(alias, "ext:") || alias != "ext:"+sanitizeIDPart(f.users[0].Username) || strings.ContainsAny(alias[4:], ": \n") {
		t.Errorf("the alias is %q, want ext: and the sanitised username", alias)
	}
}
