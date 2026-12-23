package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

// What proves an added policy proposal (D-159, docs/designs/policy-evidence.md).

// addedProposal stores a proposal that was added as policyID, first seen at firstSeen.
func addedProposal(st *MemStore, id, kind, status, policyID string, firstSeen int64) PolicyProposal {
	p := PolicyProposal{ID: id, ProductID: "p-1", Kind: kind, Title: "Title of " + id, Severity: "high", Status: status, PolicyID: policyID, FirstSeenAt: firstSeen, Rev: 1, Seen: 1}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.policyProposals == nil {
		st.policyProposals = map[string]PolicyProposal{}
	}
	st.policyProposals[id] = p
	return p
}

func planPolicy(t *testing.T, st Store, product, client, ext string, at int64) string {
	t.Helper()
	id, _, _ := strings.Cut(ext, ":")
	c, _, _, err := st.PlanPolicyCard(context.Background(), product, PolicyEventIn{Client: client, ExternalID: ext, PolicyID: id, Severity: "low", Delta: "{}"}, at)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func evidenceNames(st Store) map[string]string {
	names := map[string]string{}
	ps, _ := st.Products(context.Background())
	for _, p := range ps {
		names[p.ID] = p.Name
	}
	return names
}

// casePolicyCards runs against both stores, and after a restart of the second (TC-1423).
func casePolicyCards(t *testing.T, s Store) {
	planPolicy(t, s, "p-1", "portal", "GO-607:1", 1000)
	planPolicy(t, s, "p-1", "portal", "GO-607:2", 3000)
	planPolicy(t, s, "p-2", "other", "GO-607:1", 2000)
	got, err := s.PolicyCards(context.Background())
	if err != nil || len(got) != 3 || got[0].PlannedAt != 3000 || got[1].ProductID != "p-2" || got[1].Client != "other" || got[2].PolicyID != "GO-607" || got[0].Title == "" || got[0].ChangedAt == 0 {
		t.Fatalf("the policy cards: %+v %v", got, err)
	}
	if a, ok := s.(*ArcadeStore); ok {
		again, err := NewArcadeStoreFor(context.Background(), a.arc, 1, a.tenant)
		if err != nil {
			t.Fatal(err)
		}
		if after, _ := again.PolicyCards(context.Background()); !reflect.DeepEqual(got, after) {
			t.Errorf("the cards after a restart:\n%+v\nwant\n%+v", after, got)
		}
	}
}

// TC-1423
func TestThePolicyCardsOfAPolicy(t *testing.T) {
	for ref, want := range map[string]string{"portal:GO-607:1": "GO-607", "portal:GO-60:1": "", "portal:GO-6071:1": "", "portal:GO-607": "", "other:GO-607:1": "", "portal:FE-101:1": "", "": ""} {
		if got := policyOfRef(ref, "portal"); got != want {
			t.Errorf("the policy of %q: %q, want %q", ref, got, want)
		}
	}
	if policyOfRef(":GO-607:1", "") != "" {
		t.Error("a card without a client names a policy")
	}
	st := NewMemStore(1)
	casePolicyCards(t, st)
	st.mu.Lock()
	for i := range st.tasks {
		if st.tasks[i].APIAt == 1000 {
			st.tasks[i].Labels = []string{LabelSourceAPI}
		}
	}
	st.mu.Unlock()
	if got, _ := st.PolicyCards(context.Background()); len(got) != 2 {
		t.Errorf("a card without the label counts: %d cards", len(got))
	}
}

// TC-1424
func TestTheEvidenceOfAnAddedProposal(t *testing.T) {
	srv, st := newTestServer(t)
	ctx, now, names := context.Background(), time.Now(), evidenceNames(st)
	gh := &fakeIndex{body: numJSON(numBE())}
	srv.policyNumbers = newPolicyNumbers(gh, map[string]string{policyKindBE: "acme/rules"})
	srv.policyNumbers.now = func() time.Time { return now.Add(-2 * time.Minute) }
	at := now.Unix()
	pp := addedProposal(st, "PP-1", policyKindBE, proposalAdded, "GO-607", at-100)
	if _, err := srv.policyNumbers.index(ctx, policyKindBE, true, time.Second); err != nil {
		t.Fatal(err)
	}
	e := srv.proposalEvidence(ctx, pp, names, true, now)
	if e.Published || e.Problem != "" || e.Repo != "acme/rules" || e.Read == "" || len(e.Cards) != 0 || !strings.Contains(e.None, "No card for GO-607 yet") {
		t.Errorf("not listed and no card: %+v", e)
	}
	gh.set(numJSON(append(numBE(), numEntry{ID: "GO-607", Title: "Compare by value", SourceFile: "policies/600-storage-sql.md"})), nil)
	e = srv.proposalEvidence(ctx, pp, names, true, now)
	if !e.Published || e.Title != "Compare by value" || e.FileURL != "https://github.com/acme/rules/blob/HEAD/policies/600-storage-sql.md" {
		t.Errorf("published after the index was kept: %+v", e)
	}
	reads := gh.calls.Load()
	srv.proposalEvidence(ctx, pp, names, true, now)
	if gh.calls.Load() != reads {
		t.Error("a listed policy is read again")
	}
	planPolicy(t, st, "p-1", "portal", "GO-607:1", at-500) // before the proposal
	planPolicy(t, st, "p-1", "portal", "GO-607:2", at-50)
	planPolicy(t, st, "p-1", "portal", "GO-606:1", at)
	for i := range 5 {
		planPolicy(t, st, "p-2", "other", fmt.Sprintf("GO-607:%d", i+1), at+int64(i))
	}
	e = srv.proposalEvidence(ctx, pp, names, true, now)
	if len(e.Cards) != evidenceCardsMax || e.More != 2 || e.Cards[0].ProductID != "p-1" || e.Cards[0].Older || !e.Cards[1].Older || e.Cards[1].ProductID != "p-1" || e.Cards[2].ProductID != "p-2" || e.Cards[2].Client != "other" || e.Cards[0].Product != names["p-1"] {
		t.Errorf("the cards: %d and %d more, first %+v", len(e.Cards), e.More, e.Cards[0])
	}
	gh.set(nil, &ghError{Status: 404})
	srv.policyNumbers = newPolicyNumbers(gh, map[string]string{policyKindBE: "acme/rules"})
	if e = srv.proposalEvidence(ctx, pp, names, true, now); e.Published || !strings.Contains(e.Problem, "cannot read") || len(e.Cards) == 0 {
		t.Errorf("GitHub away: %+v", e)
	}
	fe := addedProposal(st, "PP-2", policyKindFE, proposalAdded, "FE-101", at)
	if e = srv.proposalEvidence(ctx, fe, names, true, now); e.None != "Policy cards exist for backend policies only." || !strings.Contains(e.Problem, "GAOS_POLICY_REPOS") {
		t.Errorf("a frontend policy: %+v", e)
	}
}

// TC-1425
func TestTheListOfAddedProposals(t *testing.T) {
	srv, st := newTestServer(t)
	autoFixAdminsFile(t, 0o600, testEmail)
	at := time.Now().Unix()
	addedProposal(st, "PP-1", policyKindBE, proposalAdded, "GO-607", at-100)
	addedProposal(st, "PP-2", policyKindBE, proposalAdded, "GO-608", at-100)
	addedProposal(st, "PP-3", policyKindBE, proposalApproved, "", at-100)
	card := planPolicy(t, st, "p-1", "portal", "GO-607:1", at)
	planPolicy(t, st, "p-1", "portal", "GO-608:1", at-500) // older
	planPolicy(t, st, "p-2", "other", "GO-608:1", at)      // another product
	get := func(path string) string { return do(t, srv, "GET", path, nil, boCookies()...).Body.String() }
	list := get("/ui/bo/proposals?status=added")
	if !strings.Contains(list, "GO-607") || !strings.Contains(list, "GO-608") || !strings.Contains(list, `id="ev-`+card+`" data-timing-open="ui/timing/p-1/`+card+`"`) {
		t.Error("the list lacks the policy id or the timeline button")
	}
	if n := strings.Count(list, "data-timing-open"); n != 1 {
		t.Errorf("%d timeline buttons, want 1: an older or another product's card counts", n)
	}
	one := get("/ui/bo/proposals?id=PP-1")
	for _, w := range []string{"<h4>Evidence</h4>", `href="c/` + card + `"`, "sent by portal", `action="proposals/PP-1/view" target="_blank" rel="noopener">`} {
		if !strings.Contains(one, w) {
			t.Errorf("the proposal lacks %q", w)
		}
	}
	if strings.Contains(one, "/ro/") {
		t.Error("the page holds a read-only link nobody asked for")
	}
	if strings.Contains(get("/ui/bo/proposals?id=PP-3"), "<h4>Evidence</h4>") {
		t.Error("an approved proposal has evidence")
	}
}

// TC-1426
func TestTheReadOnlyPageOfAPolicyCard(t *testing.T) {
	srv := readOnlyTestServer(t)
	st := srv.store.(*MemStore)
	at := time.Now().Unix()
	addedProposal(st, "PP-1", policyKindBE, proposalAdded, "GO-607", at)
	addedProposal(st, "PP-2", policyKindBE, proposalApproved, "GO-607", at)
	card, other := planPolicy(t, st, "p-1", "portal", "GO-607:1", at), planPolicy(t, st, "p-1", "portal", "GO-606:1", at)
	ask := func(proposal, card, email string) (int, string) {
		w := do(t, srv, "POST", "/proposals/"+proposal+"/view", url.Values{"card": {card}}, srv.auth.cookie(email))
		return w.Code, w.Header().Get("Location")
	}
	autoFixAdminsFile(t, 0o600, testEmail+"\n"+testReadOnlyEmail)
	for _, c := range []struct {
		name, proposal, card, email string
		code                        int
	}{{"another policy's card", "PP-1", other, testEmail, 404}, {"no card", "PP-1", "", testEmail, 404}, {"a proposal that is not added", "PP-2", card, testEmail, 404},
		{"a read-only session", "PP-1", card, testReadOnlyEmail, http.StatusForbidden}} {
		if code, to := ask(c.proposal, c.card, c.email); code != c.code || to != "" {
			t.Errorf("%s: %d %q, want %d", c.name, code, to, c.code)
		}
	}
	if b := do(t, srv, "GET", "/ui/bo/proposals?id=PP-1", nil, srv.auth.cookie(testReadOnlyEmail)).Body.String(); strings.Contains(b, "/view\"") || !strings.Contains(b, "sent by portal") {
		t.Error("a read-only session is offered the link, or does not see the card")
	}
	code, to := ask("PP-1", card, testEmail)
	key, _ := srv.readonlyKey()
	_, tok, _ := strings.Cut(to, "/ro/")
	p, err := verifyROToken(key, tok, time.Now())
	if code != http.StatusSeeOther || err != nil || p.TargetID != card || p.ProductID != "p-1" || p.Kind != "task" {
		t.Fatalf("the link: %d %+v %v", code, p, err)
	}
	if _, err := verifyROToken(key, tok, time.Now().Add(roDefaultTTL*time.Hour+time.Minute)); !errors.Is(err, errROExpired) {
		t.Errorf("after 7 days: %v", err)
	}
	if w := do(t, srv, "GET", "/ro/"+tok, nil); w.Code != 200 || !strings.Contains(w.Body.String(), "GO-607") {
		t.Errorf("signed out, the page answered %d", w.Code)
	}
	_, tok, _ = strings.Cut(srv.policyAnswer(context.Background(), "p-1", TaskRecord{ID: card}, false, 1).ViewURL, "/ro/")
	if _, err := verifyROToken(key, tok, time.Now().Add(29*24*time.Hour)); err != nil {
		t.Errorf("the portal's link ends too early: %v", err)
	}
	autoFixAdminsFile(t, 0o600, "someone@else.test")
	if code, _ := ask("PP-1", card, testEmail); code != http.StatusForbidden {
		t.Errorf("not an admin: %d", code)
	}
	autoFixAdminsFile(t, 0o600, testEmail)
	do(t, srv, "POST", "/replay/floor?t=1", nil, srv.auth.cookie(testEmail))
	if code, _ := ask("PP-1", card, testEmail); code != http.StatusConflict {
		t.Errorf("in a replay: %d", code)
	}
}

// TC-1427
func TestTheSheetOfAPolicyCardShowsItsJourney(t *testing.T) {
	w := newPSWorld(t)
	h := newFakeHook(t, "succeeded")
	w.withHook(t, h)
	id := w.post(t, psEventBody)
	sheet := func(id string) string {
		return do(t, w.srv, "GET", "/ui/timing/p-1/"+id, nil, boCookies()...).Body.String()
	}
	if b := sheet(id); !strings.Contains(b, "The worker takes it") || !strings.Contains(b, "Not yet:") {
		t.Error("a waiting card does not say what comes")
	}
	policySyncPass(t.Context(), w.st)
	b := sheet(id)
	for _, want := range []string{"Policy sync", "Planned", "Taken by the worker", `href="https://github.com/org/golang-coding-policy/pull/`, "Pull request ardy/docs-portal #", "merged", "Documentation deploy started", "Documentation deployed", "abcdef1", "Finished", "<dt>Worker</dt>", "<dt>Waiting</dt>"} {
		if !strings.Contains(b, want) {
			t.Errorf("the sheet lacks %q", want)
		}
	}
	modal := b[strings.Index(b, `id="timingModal"`):]
	for _, no := range []string{"The AI", "AI progress", "With the AI", "no AI", "· AI ", "Attempts", "github.com/ardy", "dibuka"} {
		if strings.Contains(modal, no) {
			t.Errorf("the sheet still says %q", no)
		}
	}
	t.Setenv("GAOS_POLICY_SYNC_GITEA_REPO", "org/golang-coding-policy")
	if policyPullURL("org/golang-coding-policy", 3) != "" {
		t.Error("an equal name on the other forge gets a GitHub link")
	}
	rows := policyRows([]TimelineStep{{Kind: "status", Status: StatusReady}, {Kind: "pr-merged", Repo: "a/b"}, {Kind: "failed", Detail: "policy-sync-forge"}}, StatusFailed)
	if len(rows) != 3 || rows[0].Words != "Moved to READY" || rows[1].Words != "a/b already had the change" || rows[2].Mark != "failed" || rows[2].Label != "policy-sync-forge" {
		t.Errorf("the words of the other steps: %+v", rows)
	}
	if rows = policyRows([]TimelineStep{{Kind: "backlog"}, {Kind: "claimed"}}, StatusRunning); rows[2].Mark != "now" || rows[3].Mark != "next" {
		t.Errorf("a running card: %+v", rows)
	}
	for kind := range roAheadWords {
		if policyAheadWords[kind] == "" {
			t.Errorf("no words for the coming step %s", kind)
		}
	}
	srv, st := newTestServer(t)
	const ordinary = "t-ordinary"
	st.mu.Lock()
	st.tasks = append(st.tasks, TaskRecord{ID: ordinary, DeskID: "p-1", Title: "Ordinary", Status: StatusReady})
	st.mu.Unlock()
	if b := do(t, srv, "GET", "/ui/timing/p-1/"+ordinary, nil, boCookies()...).Body.String(); !strings.Contains(b, "AI progress") || !strings.Contains(b, "Attempts") || strings.Contains(b, "Policy sync") {
		t.Error("an ordinary card's sheet changed")
	}
}

// TC-1428
func TestAnOpenSheetFollowsAPolicyCard(t *testing.T) {
	w := newPSWorld(t)
	id := w.post(t, psEventBody)
	view := func() *LiveView {
		ai, err := w.st.AIProgress(t.Context(), "p-1", id)
		if err != nil {
			t.Fatal(err)
		}
		v := buildLiveView("p-1", id, ai)
		if !w.srv.policySheet(t.Context(), "p-1", id, v, nil) {
			t.Fatal("the card is not taken for a policy card")
		}
		return v
	}
	first := view()
	if first.URL == "" || !strings.HasSuffix(first.URL, "seen="+url.QueryEscape(first.Seen)) {
		t.Errorf("an open card's sheet does not refresh: %q", first.URL)
	}
	policySyncPass(t.Context(), w.st)
	last := view()
	if last.Seen == first.Seen || last.URL != "" {
		t.Errorf("after the worker: %q then %q, refresh %q", first.Seen, last.Seen, last.URL)
	}
	b := do(t, w.srv, "GET", "/ui/timing/p-1/"+id+"/live?seen="+url.QueryEscape(first.Seen), nil, boCookies()...).Body.String()
	if !strings.Contains(b, "Finished") || !strings.Contains(b, "<dt>Worker</dt>") || strings.Contains(b, "With the AI") {
		t.Error("the refresh does not bring the journey")
	}
	if b = do(t, w.srv, "GET", "/ui/timing/p-1/"+id+"/live?seen="+url.QueryEscape(last.Seen), nil, boCookies()...).Body.String(); strings.Contains(b, "<dt>Worker</dt>") {
		t.Error("an unchanged card sends everything again")
	}
}
