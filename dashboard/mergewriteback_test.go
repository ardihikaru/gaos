package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

// D-132 §4-§5.1: the merge write-back's sweep against a fake tracker and a fake gateway.

const mergeRepo = "loop/laundry-api" // a repository p-1 of NewMemStore follows

type mergeEnv struct {
	t    *testing.T
	st   *MemStore
	f    *fakeTracker
	l    *trackerLink
	n    *notifier
	p    *fixPRPoller
	sent *[]sentMsg
	now  time.Time
	logs []string
}

// newMergeEnv: p-1 bound to DEMO on profile acme, the directory loaded, the task trCodeOK assigned to
// u-dev (GitHub login "dev", number trNumberDev), RecordMerge answering RECORDED.
func newMergeEnv(t *testing.T) *mergeEnv {
	t.Helper()
	n, st, sent := notifyFixtureFull(t)
	trBind(t, st)
	f := trFlowFake()
	t1 := f.tasks[trCodeOK]
	t1.Assignees, t1.Title, t1.URL = []string{"u-dev"}, "Export the ledger", "https://tracker.example/tasks/"+trCodeOK
	f.tasks[trCodeOK] = t1
	l := trTestLink(t, st, f)
	n.tracker = l
	c, _ := l.conn("acme")
	if err := c.people.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	e := &mergeEnv{t: t, st: st, f: f, l: l, n: n, sent: sent, now: time.Now()}
	e.p = &fixPRPoller{st: st, tracker: l, alert: prAlerter{nt: n}, now: func() time.Time { return e.now },
		logf: func(f string, a ...any) { e.logs = append(e.logs, f) }}
	return e
}

// open writes an open review row; merge moves it to merged (the poll's step) with its code.
func (e *mergeEnv) open(n int, author, code string) string {
	e.t.Helper()
	if _, err := e.st.UpsertPullRequest(context.Background(), PullRequest{ProductID: "p-1", Repo: mergeRepo, Number: n,
		Kind: PRKindReview, Author: author, TaskCode: code, OpenedAt: e.now.Unix(), BundleKey: "task:" + code}); err != nil {
		e.t.Fatal(err)
	}
	return pullRequestKey("p-1", mergeRepo, n)
}

func (e *mergeEnv) merge(n int, author, code string) string {
	e.t.Helper()
	key := e.open(n, author, code)
	if _, err := e.st.AdvancePullRequest(context.Background(), "p-1", key, PRFields{State: PRStateMerged, CheckedAt: e.now.Unix(), CodeBefore: code}); err != nil {
		e.t.Fatal(err)
	}
	return key
}

func (e *mergeEnv) sweep() { e.p.mergeSweep(context.Background(), []string{"p-1"}, e.now) }

func (e *mergeEnv) row(key string) PullRequest {
	e.t.Helper()
	r, _ := rowOf(e.t, e.st, key)
	return r
}

func (e *mergeEnv) notices() []Notice {
	ns, _ := e.st.Notices(context.Background(), 50)
	return ns
}

// TC: one call with the binding's product code, the PR URL and the person; one T1; no second call.
func TestMergeSweepRecorded(t *testing.T) {
	e := newMergeEnv(t)
	key := e.merge(7, "dev", trCodeOK)
	e.sweep()
	calls := e.f.mergeCalls()
	if len(calls) != 1 || calls[0] != (trMergeReq{Code: trCodeOK, Product: "DEMO", PRURL: "https://github.com/loop/laundry-api/pull/7", Person: "u-dev"}) {
		t.Fatalf("the tracker received %+v, want one plain RecordMerge for u-dev", calls)
	}
	if r := e.row(key); r.MergeNote != MergeRecorded {
		t.Errorf("the carrier is %q, want recorded", r.MergeNote)
	}
	if len(*e.sent) != 1 || (*e.sent)[0].Phone != trNumberDev+"@s.whatsapp.net" ||
		!strings.HasPrefix((*e.sent)[0].Message, "PR loop/laundry-api#7, linked to task "+trCodeOK) ||
		!strings.Contains((*e.sent)[0].Message, "its deployment status is now MERGED") {
		t.Errorf("the author got %+v, want one T1 on their own number", *e.sent)
	}
	e.sweep()
	if len(e.f.mergeCalls()) != 1 || len(*e.sent) != 1 {
		t.Errorf("a second pass called again (%d) or sent again (%d)", len(e.f.mergeCalls()), len(*e.sent))
	}
}

// TC: an open sibling holds the wait past 24 hours, with no notice; once it merges there is one call
// and one notice that names both pull requests.
func TestMergeSweepWaitsForSiblings(t *testing.T) {
	e := newMergeEnv(t)
	first := e.merge(7, "dev", trCodeOK)
	sib := e.open(8, "dev", trCodeOK)
	e.now = e.now.Add(30 * time.Hour)
	e.sweep()
	if len(e.f.mergeCalls()) != 0 || len(*e.sent) != 0 || e.row(first).MergeNote != MergePending {
		t.Fatalf("an open sibling did not hold the wait: %d call(s), %d line(s), %q", len(e.f.mergeCalls()), len(*e.sent), e.row(first).MergeNote)
	}
	e.now = time.Now() // the sibling merges now; the wait is ready from here
	if _, err := e.st.AdvancePullRequest(context.Background(), "p-1", sib, PRFields{State: PRStateMerged, CheckedAt: 1, CodeBefore: trCodeOK}); err != nil {
		t.Fatal(err)
	}
	e.sweep()
	if len(e.f.mergeCalls()) != 1 {
		t.Fatalf("%d call(s), want one for the whole wait", len(e.f.mergeCalls()))
	}
	a, b := e.row(first), e.row(sib)
	notes := map[string]bool{a.MergeNote: true, b.MergeNote: true}
	if !notes[MergeRecorded] || !notes[MergeGrouped] {
		t.Errorf("the wait's rows are %q and %q, want one recorded and one grouped", a.MergeNote, b.MergeNote)
	}
	if len(*e.sent) != 1 || !strings.Contains((*e.sent)[0].Message, "loop/laundry-api#7") || !strings.Contains((*e.sent)[0].Message, "loop/laundry-api#8") {
		t.Errorf("the notice must name both pull requests: %+v", *e.sent)
	}
}

// TC: a task of another product (or one the tracker does not know) is never written; the author is
// told unless the open pull request was already alerted.
func TestMergeSweepUnknownCode(t *testing.T) {
	e := newMergeEnv(t)
	key := e.merge(7, "dev", trCodeOther)
	e.sweep()
	if len(e.f.mergeCalls()) != 0 || e.row(key).MergeNote != MergeUnknown || len(*e.sent) != 1 ||
		!strings.Contains((*e.sent)[0].Message, "does not know task "+trCodeOther) {
		t.Errorf("another product's task: %d call(s), %q, %+v", len(e.f.mergeCalls()), e.row(key).MergeNote, *e.sent)
	}
	key2 := e.merge(9, "dev", trCodeMissing)
	if _, err := e.st.SetPRAlerted(context.Background(), "p-1", key2, alertUnknownTask); err != nil {
		t.Fatal(err)
	}
	e.sweep()
	if e.row(key2).MergeNote != MergeUnknown || len(*e.sent) != 1 {
		t.Errorf("an already-alerted code was told again: %+v", *e.sent)
	}
}

// TC: no linked person, or a person not assigned, gives T3 and no call; an empty assignee list skips
// the check; a directory not loaded yet keeps the wait pending.
func TestMergeSweepAuthorChecks(t *testing.T) {
	e := newMergeEnv(t)
	e.merge(7, "stranger", trCodeOK)
	e.sweep()
	if len(e.f.mergeCalls()) != 0 {
		t.Errorf("an author with no tracker account was written for")
	}
	if ns := e.notices(); len(ns) != 1 || !strings.Contains(ns[0].Text, "no linked account") {
		t.Errorf("the bell holds %+v, want the no-account notice", ns)
	}
	e2 := newMergeEnv(t)
	e2.merge(7, "qa-one", trCodeOK) // u-qa is not an assignee
	e2.sweep()
	if ns := e2.notices(); len(e2.f.mergeCalls()) != 0 || len(*e2.sent) != 0 || len(ns) != 1 || !strings.Contains(ns[0].Text, "not assigned to the task") {
		t.Errorf("a non-assignee: %d call(s), sent %+v, bell %+v; want the bell only", len(e2.f.mergeCalls()), *e2.sent, ns)
	}
	e3 := newMergeEnv(t)
	t1 := e3.f.tasks[trCodeOK]
	t1.Assignees = nil
	e3.f.set(func(f *fakeTracker) { f.tasks[trCodeOK] = t1 })
	e3.merge(7, "qa-one", trCodeOK)
	e3.sweep()
	if len(e3.f.mergeCalls()) != 1 {
		t.Errorf("a tracker that reports no assignees must leave the check to the tracker: %d call(s)", len(e3.f.mergeCalls()))
	}
	e4 := newMergeEnv(t)
	c, _ := e4.l.conn("acme")
	c.people.clear()
	key := e4.merge(7, "dev", trCodeOK)
	e4.sweep()
	if len(e4.f.mergeCalls()) != 0 || e4.row(key).MergeNote != MergePending {
		t.Errorf("an unloaded directory must keep the wait pending: %q", e4.row(key).MergeNote)
	}
}

// TC: a pr:merged line never reaches a group: each of these leaves the bell entry and sends nothing.
func TestMergeSweepNeverToAGroup(t *testing.T) {
	cases := []struct {
		name  string
		setup func(e *mergeEnv)
	}{
		{"a Contact with a group id", func(e *mergeEnv) { e.contact("120363012345678901@g.us") }},
		{"a Contact tracker with no number", func(e *mergeEnv) {
			e.contact(DestTracker)
			c, _ := e.l.conn("acme")
			c.people.clear()
			c.people.mu.Lock()
			c.people.loaded = true
			c.people.mu.Unlock()
		}},
		{"a product WhatsApp does not cover", func(e *mergeEnv) { e.n.wa.cfg.products = map[string]bool{} }},
	}
	for _, cs := range cases {
		e := newMergeEnv(t)
		cs.setup(e)
		e.merge(7, "dev", trCodeOK)
		e.sweep()
		if len(*e.sent) != 0 {
			t.Errorf("%s: the gateway received %+v", cs.name, *e.sent)
		}
		if ns := e.notices(); len(ns) == 0 {
			t.Errorf("%s: no bell entry", cs.name)
		}
	}
	// No Contact and no tracker person at all: bell only.
	e := newMergeEnv(t)
	t1 := e.f.tasks[trCodeOK]
	t1.Assignees = nil
	e.f.set(func(f *fakeTracker) { f.tasks[trCodeOK] = t1 })
	e.merge(7, "nobody", trCodeOK)
	e.sweep()
	if len(*e.sent) != 0 || len(e.notices()) == 0 {
		t.Errorf("an author nobody can reach: %+v", *e.sent)
	}
}

func (e *mergeEnv) contact(dest string) {
	e.t.Helper()
	e.st.mu.Lock()
	e.st.contacts.contacts = append(e.st.contacts.contacts, Contact{ProductID: "p-1", GitHubLogin: "dev", DisplayName: "Dev", Channel: "whatsapp", Destination: dest})
	e.st.mu.Unlock()
}

// needsDevDone makes RecordMerge answer NEEDS_DEV_DONE with a nonce.
func (e *mergeEnv) needsDevDone() {
	e.f.set(func(f *fakeTracker) {
		f.merge = func(r trMergeReq) trMergeAnswer {
			return trMergeAnswer{Outcome: mergeOutcomeNeedsDevDone, Task: f.tasks[r.Code], Nonce: "nonce-" + r.Person}
		}
	})
}

// TC: NEEDS_DEV_DONE mints a link: the hash and the snapshot stored, never the token; the link on
// line 2 of a line to the person's own number; the bell without it.
func TestMergeSweepNeedsDevDone(t *testing.T) {
	e := newMergeEnv(t)
	e.needsDevDone()
	key := e.merge(7, "dev", trCodeOK)
	e.sweep()
	r := e.row(key)
	if r.MergeNote != MergeConfirm || r.ConfirmHash == "" || r.ConfirmPerson != "u-dev" || confirmTaskOf(r.ConfirmTask).Nonce != "nonce-u-dev" {
		t.Fatalf("the carrier is %+v, want confirm with the hash, the person and the nonce", r)
	}
	if len(*e.sent) != 1 || (*e.sent)[0].Phone != trNumberDev+"@s.whatsapp.net" {
		t.Fatalf("the link went to %+v, want the person's own number", *e.sent)
	}
	lines := strings.Split((*e.sent)[0].Message, "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[1], "https://gaos.example/app/m#") {
		t.Fatalf("the link is not line 2: %q", (*e.sent)[0].Message)
	}
	token := strings.TrimPrefix(lines[1], "https://gaos.example/app/m#")
	if confirmHashOf(token) != r.ConfirmHash || strings.Contains(r.ConfirmTask, token) {
		t.Errorf("the stored hash is not the token's, or the token is stored")
	}
	for _, n := range e.notices() {
		if strings.Contains(n.Text, "/m") || strings.Contains(n.Text, token) || strings.Contains(n.Text, "(") {
			t.Errorf("the bell holds the link or a parenthesis: %q", n.Text)
		}
	}
	for _, l := range e.logs {
		if strings.Contains(l, token) {
			t.Errorf("a log line holds the token")
		}
	}
	// The token survives the longest texts: a 300-byte task link and long names.
	e2 := newMergeEnv(t)
	e2.needsDevDone()
	t1 := e2.f.tasks[trCodeOK]
	t1.Title = strings.Repeat("Long title ", 40)
	e2.f.set(func(f *fakeTracker) { f.tasks[trCodeOK] = t1 })
	e2.merge(7, "dev", trCodeOK)
	e2.sweep()
	if len(*e2.sent) != 1 || !strings.Contains(strings.Split((*e2.sent)[0].Message, "\n")[1], "/m#") ||
		len(strings.Split((*e2.sent)[0].Message, "\n")[1]) != len("https://gaos.example/app/m#")+43 {
		t.Errorf("a long title cut the link: %q", (*e2.sent)[0].Message)
	}
}

// TC: each precondition refuses with T3 and mints nothing; with the opt-in the link is sent; a failed
// send clears the token.
func TestMergeSweepLinkPreconditions(t *testing.T) {
	for _, cs := range []struct {
		name, want string
		setup      func(e *mergeEnv)
	}{
		{"an http public URL", "no public https address", func(e *mergeEnv) { e.n.publicURL = "http://localhost:8080" }},
		{"a public-http gateway", "not private enough", func(e *mergeEnv) { e.n.wa.cfg.publicHTTP = true }},
		{"no number", "no WhatsApp number", func(e *mergeEnv) {
			e.f.set(func(f *fakeTracker) { f.users[0].WAActive = false })
			c, _ := e.l.conn("acme")
			_ = c.people.refresh(context.Background())
		}},
		{"no nonce", "issued no confirmation", func(e *mergeEnv) {
			e.f.set(func(f *fakeTracker) {
				f.merge = func(r trMergeReq) trMergeAnswer { return trMergeAnswer{Outcome: mergeOutcomeNeedsDevDone} }
			})
		}},
		{"confirmations off", "does not accept confirmations", func(e *mergeEnv) {
			c, _ := e.l.conn("acme")
			c.cl.devDoneOffUntil = time.Now().Add(time.Hour)
		}},
	} {
		e := newMergeEnv(t)
		e.needsDevDone()
		cs.setup(e)
		key := e.merge(7, "dev", trCodeOK)
		e.sweep()
		r := e.row(key)
		if r.MergeNote != MergeRefused || r.ConfirmHash != "" {
			t.Errorf("%s: the carrier is %q with hash %q, want refused and no token", cs.name, r.MergeNote, r.ConfirmHash)
		}
		found := false
		for _, n := range e.notices() {
			found = found || strings.Contains(n.Text, cs.want)
		}
		if !found {
			t.Errorf("%s: no notice says %q", cs.name, cs.want)
		}
	}
	e := newMergeEnv(t)
	e.needsDevDone()
	e.n.wa.cfg.publicHTTP, e.n.wa.cfg.confirmLinkHTTP = true, true
	e.merge(7, "dev", trCodeOK)
	e.sweep()
	if len(*e.sent) != 1 || !strings.Contains((*e.sent)[0].Message, "/m#") {
		t.Errorf("with the opt-in the link must be sent: %+v", *e.sent)
	}
	// A failed send clears the token.
	n, st, _ := notifyFixture(t, http.StatusInternalServerError)
	e2 := newMergeEnv(t)
	n.st, n.tracker, n.publicURL = e2.st, e2.l, "https://gaos.example/app"
	_ = st
	e2.n, e2.p.alert.nt = n, n
	e2.needsDevDone()
	key := e2.merge(7, "dev", trCodeOK)
	e2.sweep()
	if r := e2.row(key); r.MergeNote != MergeRefused || r.ConfirmHash != "" {
		t.Errorf("after a failed send the carrier is %q with hash %q, want refused and no token", r.MergeNote, r.ConfirmHash)
	}
}

// TC: one live link per task and person.
func TestMergeSweepOneLiveLinkPerTaskAndPerson(t *testing.T) {
	e := newMergeEnv(t)
	e.needsDevDone()
	e.merge(7, "dev", trCodeOK)
	e.sweep()
	later := e.merge(8, "dev", trCodeOK)
	e.sweep()
	if r := e.row(later); r.MergeNote != MergeGrouped || len(e.f.mergeCalls()) != 1 || len(*e.sent) != 1 {
		t.Errorf("a second merge by the same person: %q, %d call(s), %d line(s); want grouped under the live link", r.MergeNote, len(e.f.mergeCalls()), len(*e.sent))
	}
	t1 := e.f.tasks[trCodeOK]
	t1.Assignees = []string{"u-dev", "u-qa"}
	e.f.set(func(f *fakeTracker) { f.tasks[trCodeOK] = t1 })
	other := e.merge(9, "qa-one", trCodeOK)
	e.sweep()
	if r := e.row(other); r.MergeNote != MergeConfirm || r.ConfirmPerson != "u-qa" {
		t.Errorf("another person's merge got %q for %q, want their own link", r.MergeNote, r.ConfirmPerson)
	}
}

// TC: an interrupted mint is cleared; an expired link (unused, or an accept stuck 30 s) is finished
// with T3 and holds no person and no nonce; a younger accept is left alone.
func TestMergeSweepMaintenance(t *testing.T) {
	e := newMergeEnv(t)
	e.needsDevDone()
	key := e.merge(7, "dev", trCodeOK)
	if _, err := e.st.SetMergeState(context.Background(), "p-1", key, MergePatch{IfNote: MergePending, Note: MergeMinting,
		Hash: "h-old", Person: "u-dev", Expires: e.now.Add(confirmTTL - 3*time.Minute).Unix()}); err != nil {
		t.Fatal(err)
	}
	e.p.mergeMaintain(context.Background(), []PullRequest{e.row(key)}, e.now)
	if r := e.row(key); r.MergeNote != MergePending || r.ConfirmHash != "" {
		t.Errorf("an interrupted mint is %q with hash %q, want pending and cleared", r.MergeNote, r.ConfirmHash)
	}
	e.sweep() // a fresh link
	r := e.row(key)
	e.now = time.Unix(r.ConfirmExpires, 0).Add(time.Second)
	e.st.mu.Lock()
	x := e.st.pullRequests[key]
	x.ConfirmUsedAt, x.ConfirmOutcome = e.now.Add(-5*time.Second).Unix(), confirmAccepting
	e.st.pullRequests[key] = x
	e.st.mu.Unlock()
	e.p.mergeMaintain(context.Background(), []PullRequest{e.row(key)}, e.now)
	if r := e.row(key); r.MergeNote != MergeConfirm {
		t.Errorf("an accept younger than 30 s was expired: %q", r.MergeNote)
	}
	e.now = e.now.Add(time.Minute)
	sentBefore := len(*e.sent)
	e.p.mergeMaintain(context.Background(), []PullRequest{e.row(key)}, e.now)
	r = e.row(key)
	if r.MergeNote != MergeExpired || r.ConfirmPerson != "" || confirmTaskOf(r.ConfirmTask).Nonce != "" || len(*e.sent) != sentBefore+1 ||
		!strings.Contains((*e.sent)[len(*e.sent)-1].Message, "nobody confirmed within 24 hours") {
		t.Errorf("an expired link is %+v; want expired, no person, no nonce and one T3", r)
	}
}

// TC: an open breaker, the merge pause, an unchecked GetTask and an unavailable RecordMerge keep the
// wait pending; nextTry holds a started wait for 5 minutes; after 24 h it is skipped with T3; the
// budget holds and no wait starts with one call left.
func TestMergeSweepPendingAndGiveUp(t *testing.T) {
	e := newMergeEnv(t)
	key := e.merge(7, "dev", trCodeOK)
	e.f.set(func(f *fakeTracker) { f.mergeForce = "14" })
	e.sweep()
	if r := e.row(key); r.MergeNote != MergePending {
		t.Fatalf("an unavailable tracker left %q, want pending", r.MergeNote)
	}
	calls := e.f.calls()
	e.sweep()
	if e.f.calls() != calls {
		t.Errorf("a started wait was tried again before 5 minutes")
	}
	e.f.set(func(f *fakeTracker) { f.mergeForce = "" })
	e.now = e.now.Add(6 * time.Minute)
	c, _ := e.l.conn("acme")
	c.cl.mergeMu.Lock()
	c.cl.mergePauseUntil = time.Time{}
	c.cl.mergeMu.Unlock()
	e.f.set(func(f *fakeTracker) { f.mergeForce = "12" })
	e.sweep()
	if paused, why := c.cl.mergePaused(e.now); !paused || why != "nomerge" || e.row(key).MergeNote != MergePending {
		t.Errorf("an unimplemented RecordMerge must pause and stay pending: %v %q %q", paused, why, e.row(key).MergeNote)
	}
	e.now = e.now.Add(25 * time.Hour)
	e.sweep()
	if r := e.row(key); r.MergeNote != MergeSkipped {
		t.Errorf("after 24 hours the wait is %q, want skipped", r.MergeNote)
	}
	// nomerge is a cause no developer can fix: the give-up stays in the bell.
	for _, m := range *e.sent {
		if strings.Contains(m.Message, "could not record it") {
			t.Errorf("a nomerge give-up reached WhatsApp: %q", m.Message)
		}
	}
	// The budget: six waits, five calls a pass, never a wait started with one call left.
	e2 := newMergeEnv(t)
	for i := 0; i < 6; i++ {
		code := "DEMO-FEATURE-0010" + itoa(i)
		e2.f.set(func(f *fakeTracker) {
			f.tasks[code] = trTaskRow{Code: code, State: taskStateActive, ProductCode: "DEMO", Assignees: []string{"u-dev"}}
		})
		e2.merge(20+i, "dev", code)
	}
	before := e2.f.calls()
	e2.sweep()
	if got := e2.f.calls() - before; got != 4 {
		t.Errorf("one pass made %d calls, want 4 (two waits of two calls; the fifth call would start a third)", got)
	}
}

// TC: a code that changed at the merge read is refused with T3, never called.
func TestMergeSweepCodeChanged(t *testing.T) {
	e := newMergeEnv(t)
	key := e.open(7, "dev", trCodeOK)
	if _, err := e.st.AdvancePullRequest(context.Background(), "p-1", key, PRFields{State: PRStateMerged, CheckedAt: 1, CodeBefore: "DEMO-FEATURE-00777"}); err != nil {
		t.Fatal(err)
	}
	e.sweep()
	if r := e.row(key); r.MergeNote != MergeRefused || len(e.f.mergeCalls()) != 0 || len(*e.sent) != 1 ||
		!strings.Contains((*e.sent)[0].Message, "task code changed when the pull request merged") {
		t.Errorf("a changed code: %q, %d call(s), %+v", r.MergeNote, len(e.f.mergeCalls()), *e.sent)
	}
}

// TC: a write the page made between the sweep's read and its write is not overwritten.
func TestMergeSweepCASConflict(t *testing.T) {
	e := newMergeEnv(t)
	key := e.merge(7, "dev", trCodeOK)
	stale := mergeWait{product: "p-1", code: trCodeOK, rows: []PullRequest{e.row(key)}, carrier: e.row(key)}
	if _, err := e.st.SetMergeState(context.Background(), "p-1", key, MergePatch{IfNote: MergePending, Note: MergeOff}); err != nil {
		t.Fatal(err)
	}
	if e.p.mergeFinish(context.Background(), stale, MergePending, MergeRecorded, nil) {
		t.Error("a write from a stale read went through")
	}
	if r := e.row(key); r.MergeNote != MergeOff {
		t.Errorf("the row is %q, want the newer write kept", r.MergeNote)
	}
}

// TC: tracker text in a WhatsApp line is defanged and made one line.
func TestMergeTrackerTextDefanged(t *testing.T) {
	e := newMergeEnv(t)
	e.f.set(func(f *fakeTracker) {
		f.merge = func(r trMergeReq) trMergeAnswer {
			return trMergeAnswer{Outcome: mergeOutcomeRefused, Reason: "see evil.example/x\nor https://evil.example now"}
		}
	})
	e.merge(7, "dev", trCodeOK)
	e.sweep()
	if len(*e.sent) != 1 {
		t.Fatalf("%d line(s)", len(*e.sent))
	}
	msg := strings.SplitN((*e.sent)[0].Message, "\n", 2)[0]
	if strings.Contains(msg, "evil.example") || strings.Contains(msg, "https://evil") {
		t.Errorf("the tracker's reason stayed a link: %q", msg)
	}
	if !strings.Contains(msg, "evil[.]example") || !strings.Contains(msg, "hxxps[:]//") {
		t.Errorf("the reason was not defanged: %q", msg)
	}
}

// TC: pr:merged is not a Contacts page choice.
func TestPRMergedNotOnContactsPage(t *testing.T) {
	for _, d := range notifyKindDocs {
		if d.Kind == KindPRMerged {
			t.Fatalf("pr:merged is on the Contacts page")
		}
	}
	if notifyKinds[KindPRMerged] {
		t.Error("a contact can opt into pr:merged")
	}
}
