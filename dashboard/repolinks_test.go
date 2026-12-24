package main

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// Linked repositories (D-127, docs/designs/product-repositories.md §2.6). Names are invented (D-085).

func refusalOf(t *testing.T, err error) repoRefusal {
	t.Helper()
	var rr repoRefusal
	if !errors.As(err, &rr) {
		t.Fatalf("want a repoRefusal, got %v", err)
	}
	return rr
}

// TC-1049
func TestSetRepoLinkedLinks(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	res, err := st.SetRepoLinked(ctx, "p-1", "  acme/route-api ", true, 0, nil, testEmail)
	if err != nil {
		t.Fatal(err)
	}
	m := masterOf(t, st, "p-1")
	if m.Repos[len(m.Repos)-1] != "acme/route-api" {
		t.Fatalf("the trimmed entry was not appended: %v", m.Repos)
	}
	if len(res.NewEvents) == 0 || res.NewEvents[0].Type != RecordUpdated || res.NewEvents[0].Payload.Rule != "repo-link" {
		t.Fatalf("a link must emit RecordUpdated with rule repo-link: %+v", res.NewEvents)
	}
	if strings.Contains(res.NewEvents[0].Text, "@") || !strings.Contains(res.NewEvents[0].Text, "acme/route-api linked by") {
		t.Fatalf("the event names the entry and the alias, never the email: %q", res.NewEvents[0].Text)
	}
	if res.Toast != "Linked acme/route-api." {
		t.Fatalf("toast %q", res.Toast)
	}
	if _, err := st.SetRepoLinked(ctx, "p-1", "ACME/route-api", true, 0, nil, testEmail); refusalOf(t, err).Status != 409 ||
		!strings.HasPrefix(err.Error(), "Already linked") {
		t.Fatalf("a duplicate in another case: %v", err)
	}
	_, err = st.SetRepoLinked(ctx, "p-2", "acme/route-api", true, 0, nil, testEmail)
	if rr := refusalOf(t, err); rr.Status != 409 || !strings.Contains(rr.Msg, st.productName("p-1")) {
		t.Fatalf("another product's repository: %v", err)
	}
	for _, bad := range []string{"../x", "a/..", "a b", "loop/x", "", "acme"} {
		if _, err := st.SetRepoLinked(ctx, "p-1", bad, true, 0, nil, testEmail); refusalOf(t, err).Status != 422 {
			t.Errorf("%q: %v, want 422", bad, err)
		}
	}
	if _, err := st.SetRepoLinked(ctx, "p-1", "acme/.github", true, 0, nil, testEmail); err != nil {
		t.Fatalf("a leading dot is a real repository: %v", err)
	}
	st.mu.Lock()
	mp := st.masterPtr("p-3")
	for i := len(mp.Repos); i < repoLinkCap; i++ {
		mp.Repos = append(mp.Repos, "fill/r"+string(rune('a'+i/26))+string(rune('a'+i%26)))
	}
	st.mu.Unlock()
	if _, err := st.SetRepoLinked(ctx, "p-3", "acme/one-more", true, 0, nil, testEmail); refusalOf(t, err).Status != 422 {
		t.Fatalf("the 65th: %v", err)
	}

	// GitLab: a kept pin that differs is refused with the way out; otherwise the pin is stored.
	withGitLabHost(t, glTestHost)
	st.mu.Lock()
	st.masterPtr("p-2").GitLabProjects = map[string]int64{strings.ToLower(glTestEntry): 5}
	st.mu.Unlock()
	_, err = st.SetRepoLinked(ctx, "p-2", glTestEntry, true, 6, nil, testEmail)
	if rr := refusalOf(t, err); rr.Status != 409 || !strings.Contains(rr.Msg, "Unlink it, then link it again") {
		t.Fatalf("a re-pointed GitLab path: %v", err)
	}
	other := glTestHost + "/acme/other"
	if _, err := st.SetRepoLinked(ctx, "p-2", other, true, 7, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	if masterOf(t, st, "p-2").GitLabProjects[strings.ToLower(other)] != 7 {
		t.Fatal("the GitLab project id read at link time was not pinned")
	}

	// Creation (§2.7): only an admin names a repository, with the link's checks.
	_, err = st.CreateProduct(ctx, ProductDraft{Name: "Squat", Repo: "acme/fresh"})
	if rr := refusalOf(t, err); rr.Status != 403 {
		t.Fatalf("a non-admin naming a repository: %v", err)
	}
	if _, err := st.CreateProduct(ctx, ProductDraft{Name: "Squat", Repo: "acme/route-api", Admin: true}); refusalOf(t, err).Status != 409 {
		t.Fatalf("an admin naming another product's repository: %v", err)
	}
	r, err := st.CreateProduct(ctx, ProductDraft{Name: "Empty Repo"})
	if err != nil || len(r.Master.Repos) != 1 || !isPlaceholder(r.Master.Repos[0]) {
		t.Fatalf("an empty field keeps the placeholder: %v %+v", err, r.Master)
	}
}

// TC-1050
func TestSetRepoLinkedUnlinks(t *testing.T) {
	ctx := context.Background()
	withGitLabHost(t, glTestHost)
	st := NewMemStore(1)
	first := masterOf(t, st, "p-1").Repos[0]
	gl1, gl2 := glTestHost+"/acme/one", glTestHost+"/acme/two"
	for _, e := range []string{"acme/kinded", gl1, gl2} {
		if _, err := st.SetRepoLinked(ctx, "p-1", e, true, 9, nil, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	st.mu.Lock()
	m := st.masterPtr("p-1")
	m.RepoKinds = map[string]string{"acme/kinded": "be"}
	m.AutoFix.TargetRepos = []string{gl2}
	m.Repos = append(m.Repos, "not a repository!")
	st.mu.Unlock()

	if _, err := st.SetRepoLinked(ctx, "p-1", "ACME/Kinded", false, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{gl1, gl2} {
		if _, err := st.SetRepoLinked(ctx, "p-1", e, false, 0, nil, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	got := masterOf(t, st, "p-1")
	if indexFold(got.Repos, "acme/kinded") >= 0 || got.RepoKinds["acme/kinded"] != "" {
		t.Fatalf("the entry or its kind survived: %v %v", got.Repos, got.RepoKinds)
	}
	if got.GitLabProjects[strings.ToLower(gl1)] != 0 {
		t.Fatal("the pin of an entry no list names must go")
	}
	if got.GitLabProjects[strings.ToLower(gl2)] != 9 || indexFold(got.AutoFix.TargetRepos, gl2) < 0 {
		t.Fatal("an auto-fix target keeps its pin and its place in the auto-fix list")
	}
	if _, err := st.SetRepoLinked(ctx, "p-1", "not a repository!", false, 0, nil, testEmail); err != nil {
		t.Fatalf("a stored entry that does not parse must be unlinkable: %v", err)
	}
	res, err := st.SetRepoLinked(ctx, "p-1", first, false, 0, nil, testEmail)
	if err != nil {
		t.Fatalf("the placeholder must be unlinkable: %v", err)
	}
	if len(masterOf(t, st, "p-1").Repos) > 0 && !strings.Contains(res.NewEvents[0].Text, "is now the primary repository") {
		t.Fatalf("unlinking index 0 must name the new primary: %q", res.NewEvents[0].Text)
	}
	if _, err := st.SetRepoLinked(ctx, "p-1", "x/y", false, 0, nil, testEmail); refusalOf(t, err).Msg != "Not linked: x/y." {
		t.Fatalf("an unknown entry: %v", err)
	}

	// BR-10: emptying the list of a product in the minimum band crosses down to insufficient.
	r, err := st.CreateProduct(ctx, ProductDraft{Name: "Banded"})
	if err != nil {
		t.Fatal(err)
	}
	id := r.Master.ID
	st.mu.Lock()
	bm := st.masterPtr(id)
	bm.BRD = BRD{Problem: strings.Repeat("a long enough problem ", 3), Goals: []string{"g"}, Rules: []string{"a", "b", "c"}, OutOfScope: []string{"o"}}
	bm.Decisions = []Decision{{Title: "d"}}
	st.mu.Unlock()
	if _, err := st.SetRepoLinked(ctx, id, "acme/banded", true, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetRepoLinked(ctx, id, "loop/banded", false, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	res, err = st.SetRepoLinked(ctx, id, "acme/banded", false, 0, nil, testEmail)
	if err != nil {
		t.Fatal(err)
	}
	dropped := false
	for _, e := range res.NewEvents {
		dropped = dropped || e.Type == ReadinessDropped
	}
	if !dropped {
		t.Fatalf("unlinking the last repository from the minimum band must emit ReadinessDropped: %+v", res.NewEvents)
	}
}

// ---------------------------------------------------------------- the route

// ghRepoFake answers GET /repos/{owner}/{repo} per token: the review and the write token may differ.
type ghRepoFake struct {
	mu     sync.Mutex
	hits   int
	status int             // non-zero: answer this status
	full   string          // full_name to answer ("" = the asked one)
	noPerm bool            // omit permissions
	push   map[string]bool // token prefix → push
	priv   bool
	delay  time.Duration
	limit  bool // answer the non-2xx status as a rate limit (D-139)
}

func (f *ghRepoFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.hits++
	st, full, noPerm, priv, delay, limit := f.status, f.full, f.noPerm, f.priv, f.delay, f.limit
	push := f.push[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")[:8]]
	f.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	if st != 0 {
		if limit {
			w.Header().Set("Retry-After", "0")
			w.Header().Set("X-RateLimit-Remaining", "0")
		}
		if st >= 300 && st < 400 {
			w.Header().Set("Location", "https://example.invalid/")
		}
		w.WriteHeader(st)
		return
	}
	if full == "" {
		full = strings.TrimPrefix(r.URL.EscapedPath(), "/repos/")
		full, _ = url.PathUnescape(full)
	}
	out := map[string]any{"full_name": full, "private": priv}
	if !noPerm {
		out["permissions"] = map[string]bool{"push": push, "pull": true}
	}
	_ = json.NewEncoder(w).Encode(out)
}

type repoEnv struct {
	srv *server
	st  *MemStore
	gh  *ghRepoFake
	bt  *btConsumer
}

const (
	reviewTok = "ghp_rev" + "iewreviewreviewreviewrev"
	writeTok  = "ghp_wri" + "tewritewritewritewritewr"
)

// noRedirect is the test client with the GitHub client's own rule: a redirect is answered, not followed.
func noRedirect(hs *httptest.Server) *http.Client {
	c := hs.Client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func newRepoEnv(t *testing.T, withWrite bool) *repoEnv {
	t.Helper()
	srv, st := newTestServer(t)
	admins := filepath.Join(t.TempDir(), "admins")
	if err := os.WriteFile(admins, []byte(testEmail+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", admins)
	gh := &ghRepoFake{push: map[string]bool{reviewTok[:8]: true, writeTok[:8]: true}, priv: true}
	hs := httptest.NewServer(gh)
	t.Cleanup(hs.Close)
	quiet := func(string, ...any) {}
	srv.codeSrc = &forges{gh: &ghClient{token: reviewTok, base: hs.URL, hc: noRedirect(hs), logf: quiet}}
	if withWrite {
		srv.fixWriter = &forges{ghw: &ghWriter{c: &ghClient{token: writeTok, base: hs.URL, hc: noRedirect(hs), logf: quiet}}}
	}
	bt := &btConsumer{repos: map[string]bool{"x": true}, reposAt: time.Now()}
	srv.btConsumer = bt
	return &repoEnv{srv: srv, st: st, gh: gh, bt: bt}
}

func (e *repoEnv) post(t *testing.T, action, entry string, cookies ...*http.Cookie) (int, string) {
	t.Helper()
	if cookies == nil {
		cookies = boCookies()
	}
	rec := do(t, e.srv, "POST", "/products/p-1/repos", url.Values{"action": {action}, "entry": {entry}, "tab": {"brd"}}, cookies...)
	return rec.Code, html.UnescapeString(rec.Body.String())
}

func (e *repoEnv) hits() int {
	e.gh.mu.Lock()
	defer e.gh.mu.Unlock()
	return e.gh.hits
}

// TC-1051
func TestRepoLinkRouteRefuses(t *testing.T) {
	e := newRepoEnv(t, true)
	before := len(masterOf(t, e.st, "p-1").Repos)
	expect := func(name string, code int, body string, wantCode int, wantText string) {
		t.Helper()
		if code != wantCode || !strings.Contains(body, wantText) {
			t.Errorf("%s: answered %d, want %d with %q: %s", name, code, wantCode, wantText, body)
		}
	}

	// Not an admin.
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	c, b := e.post(t, "link", "acme/route-api")
	expect("non-admin", c, b, 403, "Only an auto-fix admin can change the linked repositories.")
	admins := filepath.Join(t.TempDir(), "admins")
	_ = os.WriteFile(admins, []byte(testEmail+"\n"), 0o600)
	t.Setenv("GAOS_AUTOFIX_ADMINS", admins)

	rec := do(t, e.srv, "POST", "/products/p-1/repos", url.Values{"action": {"link"}, "entry": {strings.Repeat("a", 5<<10)}}, boCookies()...)
	expect("5 KiB body", rec.Code, rec.Body.String(), 400, "The form could not be read.")
	c, b = e.post(t, "drop", "acme/route-api")
	expect("unknown action", c, b, 400, "Unknown action.")
	rec = do(t, e.srv, "POST", "/products/p-404/repos", url.Values{"action": {"link"}, "entry": {"acme/route-api"}}, boCookies()...)
	expect("unknown product", rec.Code, rec.Body.String(), 404, "No such product.")
	if e.hits() != 0 {
		t.Fatalf("a refusal before the read check made %d forge call(s)", e.hits())
	}

	// The read check.
	e.gh.status = 404
	c, b = e.post(t, "link", "acme/route-api")
	expect("404", c, b, 422, "The token GAOS reads with cannot read acme/route-api. Give its account access first.")
	e.gh.status = 301
	c, b = e.post(t, "link", "acme/route-api")
	expect("301", c, b, 422, "acme/route-api has moved")
	e.gh.status = 500
	c, b = e.post(t, "link", "acme/route-api")
	expect("500", c, b, 424, "The forge did not answer; try again in a minute.")
	e.gh.status, e.gh.full = 0, "acme/elsewhere"
	c, b = e.post(t, "link", "acme/route-api")
	expect("wrong full_name", c, b, 422, "The forge's answer for acme/route-api was not that repository.")
	e.gh.full, e.gh.noPerm = "", true
	c, b = e.post(t, "link", "acme/route-api")
	expect("no permissions", c, b, 422, "was not that repository")
	e.gh.noPerm = false
	old := repoLinkTimeout
	repoLinkTimeout, e.gh.delay = 20*time.Millisecond, 200*time.Millisecond
	c, b = e.post(t, "link", "acme/route-api")
	expect("timeout", c, b, 424, "The forge did not answer")
	repoLinkTimeout, e.gh.delay = old, 0
	c, b = e.post(t, "link", "loop/x")
	expect("placeholder", c, b, 422, "placeholder")

	// The rate window: the attempts above count (6 reached the window); the rest up to 10 pass, the 11th is refused.
	e.gh.status = 404
	for i := 0; i < 4; i++ {
		e.post(t, "link", "acme/route-api")
	}
	c, b = e.post(t, "link", "acme/route-api")
	expect("11th", c, b, 429, "Too many link attempts in the last minute.")
	e.gh.status = 0

	// No review client: a write client alone is not enough.
	e2 := newRepoEnv(t, true)
	e2.srv.codeSrc = nil
	c, b = e2.post(t, "link", "acme/route-api")
	expect("no review client", c, b, 422, "No review token for GitHub on this instance: GAOS could not review its pull requests.")

	// A replay refuses before any forge call.
	e3 := newRepoEnv(t, true)
	evs, _ := e3.st.Events(context.Background())
	if _, err := e3.st.Replay(context.Background(), evs[0].Seq); err != nil {
		t.Fatal(err)
	}
	c, b = e3.post(t, "link", "acme/route-api")
	expect("replay", c, b, 409, "This view is a replay; nothing is written.")
	if e3.hits() != 0 {
		t.Error("a replay made a forge call")
	}

	// A cross-site POST is refused by the gate.
	r := httptest.NewRequest("POST", "/products/p-1/repos", strings.NewReader("action=link&entry=acme%2Froute-api"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	for _, ck := range boCookies() {
		r.AddCookie(ck)
	}
	w := httptest.NewRecorder()
	e.srv.routes().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("a cross-site POST answered %d, want 403", w.Code)
	}
	if n := len(masterOf(t, e.st, "p-1").Repos); n != before {
		t.Fatalf("a refusal changed the list: %d → %d", before, n)
	}
}

// TC-1052
func TestRepoLinkRouteLinks(t *testing.T) {
	e := newRepoEnv(t, true)
	c, b := e.post(t, "link", "acme/route-api")
	if c != 200 || !strings.Contains(b, "Linked acme/route-api. The write token's account can push to it.") {
		t.Fatalf("a link answered %d: %s", c, b)
	}
	if e.bt.repos != nil {
		t.Fatal("a link must clear the Brain Town reader's ownership cache")
	}
	// The note follows the WRITE token, not the review one.
	e.gh.push[writeTok[:8]] = false
	_, b = e.post(t, "link", "acme/second")
	if !strings.Contains(b, "The write token's account cannot push to it") {
		t.Fatalf("the note must follow the write router: %s", b)
	}
	// The owner warning: the product's real repositories are acme/*; a public repository warns too.
	e.gh.priv = false
	_, b = e.post(t, "link", "other/thing")
	if !strings.Contains(b, "It is a public repository.") || !strings.Contains(b, "None of this product's other repositories shares its owner (other).") {
		t.Fatalf("warnings: %s", b)
	}
	// Another product's auto-fix repository warns.
	e.gh.priv = true
	e.st.mu.Lock()
	e.st.masterPtr("p-2").AutoFix.AutomationRepos = []string{"acme/shared-e2e"}
	e.st.mu.Unlock()
	_, b = e.post(t, "link", "acme/shared-e2e")
	if !strings.Contains(b, "lists it as an auto-fix target or automation repository.") {
		t.Fatalf("another product's auto-fix list: %s", b)
	}
	// No write client.
	e2 := newRepoEnv(t, false)
	_, b = e2.post(t, "link", "acme/route-api")
	if !strings.Contains(b, "No write token for GitHub on this instance: reviews only.") {
		t.Fatalf("no write client: %s", b)
	}
	// Unlink: no forge call.
	n := e.hits()
	e.bt.repos = map[string]bool{}
	c, b = e.post(t, "unlink", "acme/route-api")
	if c != 200 || !strings.Contains(b, "Unlinked acme/route-api.") || e.hits() != n || e.bt.repos != nil {
		t.Fatalf("an unlink answered %d (%d forge calls, cache %v): %s", c, e.hits()-n, e.bt.repos, b)
	}

	// The block, as an admin and as a non-admin.
	page := func() string {
		rec := do(t, e.srv, "GET", "/products/p-1?tab=brd", nil, boCookies()...)
		if rec.Code != 200 {
			t.Fatalf("product page %d", rec.Code)
		}
		return html.UnescapeString(rec.Body.String())
	}
	p := page()
	for _, want := range []string{"Repositories", "acme/second", "· primary", "placeholder: unlink it once a real repository is linked",
		"Only pull requests in these repositories start GAOS", `name="action" value="unlink"`, `name="action" value="link"`,
		"becomes the primary repository.", "repositories</span>"} {
		if !strings.Contains(p, want) {
			t.Errorf("the admin's block lacks %q", want)
		}
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	p = page()
	if strings.Contains(p, `value="unlink"`) || strings.Contains(p, `value="link"`) || !strings.Contains(p, "acme/second") {
		t.Error("a non-admin sees the list and no form")
	}
	if repoCountText(0) != "no repository linked" || repoCountText(1) != "1 repository" || repoCountText(2) != "2 repositories" {
		t.Error("the header count text")
	}
}

// TC-1053
func TestLinkedRepoGatesTheFlow(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	if _, err := st.SetRepoLinked(ctx, "p-1", "acme/route-api", true, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	ok := ghPR{AuthorAssociation: "MEMBER"}
	ok.Head.Repo.FullName, ok.Base.Repo.FullName = "acme/route-api", "acme/route-api"
	flow := &prFlow{st: st, gh: fakePRSource{pr: ok}, logf: func(string, ...any) {}}
	ev := func(kind string, n int) PREvent {
		e := prEvent(kind, "route-api", n)
		e.Org, e.QA = "acme", QANo
		return e
	}
	flow.handle(ctx, ev(prTypeOpened, 7))
	after7 := len(prCards(t, st, "p-1"))
	if after7 == 0 {
		t.Fatal("a pull request in a linked repository planned nothing")
	}
	flow.handle(ctx, ev(prTypeMerged, 5)) // opened before the link: reviewed at merge (D-116)
	merged := false
	for k := range prCards(t, st, "p-1") {
		merged = merged || strings.Contains(k, "5-"+prJobReviewerMerged)
	}
	if !merged {
		t.Fatalf("the merge of a pull request opened before the link must plan the review at merge: %v", prCards(t, st, "p-1"))
	}
	before := len(prCards(t, st, "p-1"))
	if _, err := st.SetRepoLinked(ctx, "p-1", "acme/route-api", false, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	if flow.handle(ctx, ev(prTypeOpened, 8)) != flowDone || len(prCards(t, st, "p-1")) != before {
		t.Fatal("after an unlink a new pull request must plan nothing")
	}
	m := masterOf(t, st, "p-1")
	if indexFold(defectOwnedRepos(m), "acme/route-api") >= 0 {
		t.Fatal("an unlinked repository that no auto-fix list names is no defect target")
	}
	st.mu.Lock()
	st.masterPtr("p-1").AutoFix.TargetRepos = []string{"acme/route-api"}
	st.mu.Unlock()
	if indexFold(defectOwnedRepos(masterOf(t, st, "p-1")), "acme/route-api") < 0 {
		t.Fatal("an auto-fix target stays a defect target after the unlink")
	}
}

// TC-1054
func TestRepoLinksSurviveARestart(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := t.Context()
	tenant := "conf-repo-links-restart"
	first := newArcadeTestStore(t, arc, tenant)
	for _, e := range []string{"acme/keep", "acme/drop"} {
		if _, err := first.SetRepoLinked(ctx, "p-1", e, true, 0, nil, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := first.SetRepoLinked(ctx, "p-1", "acme/drop", false, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	second, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatal(err)
	}
	m := masterOf(t, second, "p-1")
	if indexFold(m.Repos, "acme/keep") < 0 || indexFold(m.Repos, "acme/drop") >= 0 {
		t.Errorf("after a reopen the list is %v", m.Repos)
	}
}

// TC-1198
func TestRepoChecksSurviveAnArcadeRoundTrip(t *testing.T) {
	arc := arcadeTestTarget(t)
	ctx := t.Context()
	tenant := "conf-repo-checks-restart"
	first := newArcadeTestStore(t, arc, tenant)
	if _, err := first.SetRepoLinked(ctx, "p-1", "acme/keep", true, 0, &RepoCheck{Read: true, Write: checkWriteYes, At: 111}, testEmail); err != nil {
		t.Fatal(err)
	}
	// A repeat check with the same state still moves At, and that must reach the database.
	if _, err := first.SetRepoCheck(ctx, "p-1", "acme/keep", RepoCheck{Read: true, Write: checkWriteYes, Note: "n", At: 222}, testEmail); err != nil {
		t.Fatal(err)
	}
	second, err := NewArcadeStoreFor(ctx, arc, 1, tenant)
	if err != nil {
		t.Fatal(err)
	}
	got := masterOf(t, second, "p-1").RepoChecks["acme/keep"]
	if !got.Read || got.Write != checkWriteYes || got.At != 222 || got.Note != "n" || got.By == "" {
		t.Fatalf("after a reopen the check is %+v", got)
	}
}

// TC-1055
func TestRepoFactsGitHub(t *testing.T) {
	var path string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.EscapedPath()
		switch {
		case strings.Contains(path, "missing"):
			w.WriteHeader(404)
		case strings.Contains(path, "moved"):
			w.Header().Set("Location", "https://example.invalid/")
			w.WriteHeader(301)
		case strings.Contains(path, "other"):
			_, _ = w.Write([]byte(`{"full_name":"acme/elsewhere","permissions":{"push":true}}`))
		case strings.Contains(path, "bare"):
			_, _ = w.Write([]byte(`{"full_name":"acme/bare"}`))
		default:
			_, _ = w.Write([]byte(`{"full_name":"acme/route-api","private":true,"permissions":{"push":` +
				map[bool]string{true: "true", false: "false"}[strings.Contains(r.Header.Get("Authorization"), "wri")] + `}}`))
		}
	}))
	defer hs.Close()
	quiet := func(string, ...any) {}
	f := &forges{gh: &ghClient{token: reviewTok, base: hs.URL, hc: noRedirect(hs), logf: quiet},
		ghw: &ghWriter{c: &ghClient{token: writeTok, base: hs.URL, hc: noRedirect(hs), logf: quiet}}}
	ctx := context.Background()
	facts, err := f.repoReadable(ctx, "acme/route-api")
	if err != nil || !facts.Private || path != "/repos/acme/route-api" {
		t.Fatalf("a matching repository: %+v %v (path %s)", facts, err, path)
	}
	for _, e := range []string{"acme/other", "acme/bare"} {
		if _, err := f.repoReadable(ctx, e); !errors.Is(err, errNotThatRepo) {
			t.Errorf("%s: %v, want errNotThatRepo", e, err)
		}
	}
	var ge *ghError
	if _, err := f.repoReadable(ctx, "acme/missing"); !errors.As(err, &ge) || ge.Status != 404 {
		t.Errorf("404: %v", err)
	}
	if _, err := f.repoReadable(ctx, "acme/moved"); !errors.As(err, &ge) || ge.Status != 301 {
		t.Errorf("301: %v", err)
	}
	if w, err := f.repoWritable(ctx, "acme/route-api"); err != nil || w != writeYes {
		t.Errorf("the write client's push: %v %v", w, err)
	}
	f.ghw.c.token = "ghp_" + strings.Repeat("z", 30)
	if w, _ := f.repoWritable(ctx, "acme/route-api"); w != writeNo {
		t.Errorf("no push: %v", w)
	}
	if _, err := (&forges{gh: f.gh}).repoWritable(ctx, "acme/route-api"); !errors.Is(err, errNoForge) {
		t.Errorf("no write client: %v", err)
	}
}

// TC-1056
func TestProjectFactsGitLab(t *testing.T) {
	withGitLabHost(t, glTestHost)
	var paths []string
	level := `{"project_access":{"access_level":40},"group_access":null}`
	hs := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.EscapedPath())
		_, _ = w.Write([]byte(`{"id":42,"path_with_namespace":"acme/route-api","visibility":"internal","permissions":` + level + `}`))
	}))
	defer hs.Close()
	mk := func() *glClient {
		return &glClient{host: glTestHost, base: hs.URL + "/api/v4", token: "glpat-" + strings.Repeat("a", 20),
			hc: hs.Client(), logf: func(string, ...any) {}, ids: map[string]int64{}}
	}
	gl, glw := mk(), mk()
	f := &forges{gl: gl, glw: &glWriter{c: glw}}
	ctx := context.Background()
	facts, err := f.repoReadable(ctx, glTestEntry)
	if err != nil || facts.ProjectID != 42 || !facts.Internal || paths[0] != "/api/v4/projects/acme%2Froute-api" {
		t.Fatalf("read: %+v %v %v", facts, err, paths)
	}
	if len(gl.ids) != 0 {
		t.Fatal("projectFacts must not cache an id")
	}
	if _, err := f.repoReadable(ctx, glTestHost+"/acme/other"); !errors.Is(err, errNotThatRepo) {
		t.Fatalf("another path: %v", err)
	}
	for lv, want := range map[string]writeAccess{
		`{"project_access":{"access_level":40},"group_access":null}`: writeYes,
		`{"project_access":{"access_level":20},"group_access":null}`: writeNo,
		`{"project_access":null,"group_access":null}`:                writeUnknown,
	} {
		level = lv
		if w, err := f.repoWritable(ctx, glTestEntry); err != nil || w != want {
			t.Errorf("%s: %v %v, want %v", lv, w, err, want)
		}
	}
	gl.ids[strings.ToLower(glTestEntry)] = 42
	f.forgetGitLab(glTestEntry)
	if len(gl.ids) != 0 {
		t.Fatal("forgetGitLab must evict the cached id")
	}
}

// ---------------------------------------------------------------- the re-check (D-139)

// checkEvents are the repo-check events of the store, oldest first.
func checkEvents(t *testing.T, st *MemStore) []Event {
	t.Helper()
	evs, err := st.Events(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var out []Event
	for _, e := range evs {
		// Events() drops the payload, so a repo-check event is found by its text.
		if e.Type == RecordUpdated && strings.Contains(e.Text, " checked by ") {
			out = append(out, e)
		}
	}
	return out
}

// TC-1193
func TestACheckRecordsReadAndWriteAndEmitsAnEventEachTime(t *testing.T) {
	e := newRepoEnv(t, true)
	if c, b := e.post(t, "link", "acme/route-api"); c != 200 {
		t.Fatalf("link: %d %s", c, b)
	}
	key := "acme/route-api"
	got := masterOf(t, e.st, "p-1").RepoChecks[key]
	if !got.Read || got.Write != checkWriteYes || got.By == "" || strings.Contains(got.By, "@") || got.At == 0 {
		t.Fatalf("a link stores the first check, with an alias: %+v", got)
	}
	if n := len(checkEvents(t, e.st)); n != 0 {
		t.Fatalf("a link emits its own event, not a repo-check one: %d", n)
	}
	// A repeat check that finds the same state still emits one event, without ", changed".
	c, b := e.post(t, "check", "ACME/Route-Api")
	if c != 200 || !strings.Contains(b, "acme/route-api") {
		t.Fatalf("check: %d %s", c, b)
	}
	evs := checkEvents(t, e.st)
	if len(evs) != 1 || strings.Contains(evs[0].Text, ", changed") || strings.Contains(evs[0].Text, "@") {
		t.Fatalf("one event per check, unchanged, no email: %+v", evs)
	}
	// The write token loses its push right: the state changes and the event says so.
	e.gh.push[writeTok[:8]] = false
	e.post(t, "check", "acme/route-api")
	evs = checkEvents(t, e.st)
	if len(evs) != 2 || !strings.HasSuffix(evs[1].Text, ", changed") || !strings.Contains(evs[1].Text, "read-only") {
		t.Fatalf("a changed write state is marked: %+v", evs)
	}
	if masterOf(t, e.st, "p-1").RepoChecks[key].Write != checkWriteNo {
		t.Fatal("the stored write state must follow the probe")
	}
	// The token is revoked: an access answer is a result, recorded with its text; no write probe runs.
	e.gh.status = 404
	hits := e.hits()
	c, b = e.post(t, "check", "acme/route-api")
	got = masterOf(t, e.st, "p-1").RepoChecks[key]
	if c != 200 || got.Read || got.Write != checkWriteUnknown || !strings.Contains(got.Note, "cannot read acme/route-api") {
		t.Fatalf("an access answer is recorded as unreadable: %d %+v", c, got)
	}
	if e.hits()-hits != 1 {
		t.Fatalf("a failed read runs no write probe: %d forge calls", e.hits()-hits)
	}
	if !strings.Contains(b, "cannot read acme/route-api") {
		t.Fatalf("the toast carries the answer: %s", b)
	}
}

// TC-1194
func TestACheckTimeoutOrRateLimitRecordsNothingAndAReplayIsRefusedFirst(t *testing.T) {
	e := newRepoEnv(t, true)
	e.post(t, "link", "acme/route-api")
	before := masterOf(t, e.st, "p-1").RepoChecks["acme/route-api"]
	nev := len(checkEvents(t, e.st))
	expect := func(name string, code int, body string, wantCode int, wantText string) {
		t.Helper()
		if code != wantCode || !strings.Contains(body, wantText) {
			t.Errorf("%s: answered %d, want %d with %q: %s", name, code, wantCode, wantText, body)
		}
	}
	// A repository that is not linked: refused before any forge call.
	n := e.hits()
	c, b := e.post(t, "check", "acme/never-linked")
	expect("not linked", c, b, 404, "Not linked: acme/never-linked.")
	if e.hits() != n {
		t.Error("a check of an unlinked entry made a forge call")
	}
	// A timeout.
	old := repoLinkTimeout
	repoLinkTimeout, e.gh.delay = 20*time.Millisecond, 200*time.Millisecond
	c, b = e.post(t, "check", "acme/route-api")
	expect("timeout", c, b, 424, "The forge did not answer")
	repoLinkTimeout, e.gh.delay = old, 0
	// A rate limit is a 403 that is not a permission answer.
	e.gh.status, e.gh.limit = 403, true
	c, b = e.post(t, "check", "acme/route-api")
	expect("rate limit", c, b, 424, "rate-limiting")
	e.gh.status, e.gh.limit = 0, false
	// A permission 403 is a result.
	e.gh.status = 403
	c, _ = e.post(t, "check", "acme/route-api")
	if c != 200 || masterOf(t, e.st, "p-1").RepoChecks["acme/route-api"].Read {
		t.Errorf("a permission 403 is recorded as unreadable: %d", c)
	}
	e.gh.status = 0
	if got := len(checkEvents(t, e.st)); got != nev+1 {
		t.Errorf("only the recorded result left an event: %d new", got-nev)
	}
	_ = before
	// A replay refuses before any forge call.
	e3 := newRepoEnv(t, true)
	evs, _ := e3.st.Events(context.Background())
	if _, err := e3.st.Replay(context.Background(), evs[0].Seq); err != nil {
		t.Fatal(err)
	}
	c, b = e3.post(t, "check", "acme/route-api")
	expect("replay", c, b, 409, "This view is a replay; nothing is written.")
	if e3.hits() != 0 {
		t.Error("a replay made a forge call")
	}
}

// TC-1195
func TestOnlyAnAutoFixAdminCanCheckAndTheWindowIsShared(t *testing.T) {
	e := newRepoEnv(t, true)
	e.post(t, "link", "acme/route-api")
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	c, b := e.post(t, "check", "acme/route-api")
	if c != 403 || !strings.Contains(b, "Only an auto-fix admin") {
		t.Fatalf("a non-admin check answered %d: %s", c, b)
	}
	admins := filepath.Join(t.TempDir(), "admins")
	_ = os.WriteFile(admins, []byte(testEmail+"\n"), 0o600)
	t.Setenv("GAOS_AUTOFIX_ADMINS", admins)
	// One link plus nine checks fill the window; the tenth check is refused, and so is a link.
	for i := 0; i < 9; i++ {
		if c, b := e.post(t, "check", "acme/route-api"); c != 200 {
			t.Fatalf("check %d answered %d: %s", i, c, b)
		}
	}
	if c, b := e.post(t, "check", "acme/route-api"); c != 429 {
		t.Fatalf("the window is shared with link: %d %s", c, b)
	}
	if c, _ := e.post(t, "link", "acme/another"); c != 429 {
		t.Fatalf("a link is refused by the same window: %d", c)
	}
}

// TC-1196
func TestLinkingStoresTheFirstCheckAndUnlinkingDeletesIt(t *testing.T) {
	st := NewMemStore(1)
	ctx := context.Background()
	first := &RepoCheck{Read: true, Write: checkWriteYes, At: 100, By: "someone@example.test"}
	res, err := st.SetRepoLinked(ctx, "p-1", "acme/route-api", true, 0, first, testEmail)
	if err != nil {
		t.Fatal(err)
	}
	got := masterOf(t, st, "p-1").RepoChecks["acme/route-api"]
	if !got.Read || got.By == "someone@example.test" || strings.Contains(got.By, "@") {
		t.Fatalf("the store sets By to the alias: %+v", got)
	}
	if len(res.NewEvents) == 0 || res.Master == nil {
		t.Fatalf("one mutation, one Result with the master: %+v", res)
	}
	if _, err := st.SetRepoLinked(ctx, "p-1", "acme/route-api", false, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	if _, ok := masterOf(t, st, "p-1").RepoChecks["acme/route-api"]; ok {
		t.Fatal("an unlink deletes the check")
	}
	if _, err := st.SetRepoLinked(ctx, "p-1", "acme/route-api", true, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	if _, ok := masterOf(t, st, "p-1").RepoChecks["acme/route-api"]; ok {
		t.Fatal("a re-link without a check starts unchecked")
	}
	// A check of an unlinked entry is a refusal, and a repeat check still returns the master.
	if _, err := st.SetRepoCheck(ctx, "p-1", "acme/never", RepoCheck{Read: true}, testEmail); refusalOf(t, err).Status != 404 {
		t.Fatal("a check of an unlinked entry is a 404")
	}
	r1, err := st.SetRepoCheck(ctx, "p-1", "acme/route-api", RepoCheck{Read: true, Write: checkWriteYes}, testEmail)
	if err != nil || r1.Master == nil {
		t.Fatalf("SetRepoCheck always returns the master: %+v %v", r1, err)
	}
}

// TC-1197
func TestACheckOfAReplacedGitLabProjectIsRecordedAsUnreadable(t *testing.T) {
	withGitLabHost(t, glTestHost)
	st := NewMemStore(1)
	ctx := context.Background()
	if _, err := st.SetRepoLinked(ctx, "p-2", glTestEntry, true, 6, &RepoCheck{Read: true, Write: checkWriteNone}, testEmail); err != nil {
		t.Fatal(err)
	}
	c := RepoCheck{Read: false, Write: checkWriteUnknown, Note: "names another GitLab project", At: 200}
	if _, err := st.SetRepoCheck(ctx, "p-2", glTestEntry, c, testEmail); err != nil {
		t.Fatal(err)
	}
	m := masterOf(t, st, "p-2")
	if m.GitLabProjects[strings.ToLower(glTestEntry)] != 6 {
		t.Fatalf("a check never writes a pin: %v", m.GitLabProjects)
	}
	if got := m.RepoChecks[strings.ToLower(glTestEntry)]; got.Read {
		t.Fatalf("the replaced project is recorded as unreadable: %+v", got)
	}
}

// ---------- D-140: the kind control of one repository ----------

func (e *repoEnv) postKind(t *testing.T, entry, kind string, cookies ...*http.Cookie) (int, string) {
	t.Helper()
	if cookies == nil {
		cookies = boCookies()
	}
	rec := do(t, e.srv, "POST", "/products/p-1/repos", url.Values{"action": {"kind"}, "entry": {entry}, "kind": {kind}, "tab": {"brd"}}, cookies...)
	return rec.Code, html.UnescapeString(rec.Body.String())
}

// TC-1209
func TestTheKindRouteIsAdminOnlyAndNeverCallsTheForge(t *testing.T) {
	e := newRepoEnv(t, true)
	for _, r := range []string{"acme/route-api", "acme/route-web"} {
		if _, err := e.st.SetRepoLinked(context.Background(), "p-1", r, true, 0, nil, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(name string, code int, body string, wantCode int, wantText string) {
		t.Helper()
		if code != wantCode || !strings.Contains(body, wantText) {
			t.Errorf("%s: answered %d, want %d with %q: %s", name, code, wantCode, wantText, body)
		}
	}
	// A non-admin is refused.
	admins := os.Getenv("GAOS_AUTOFIX_ADMINS")
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	c, b := e.postKind(t, "acme/route-api", "be")
	expect("a viewer", c, b, 403, "Only an auto-fix admin")
	t.Setenv("GAOS_AUTOFIX_ADMINS", admins)
	// Unlinked and bad kinds are refused with their own words; the 422 never echoes the input.
	c, b = e.postKind(t, "acme/elsewhere", "be")
	expect("not linked", c, b, 404, "Not linked: acme/elsewhere.")
	c, b = e.postKind(t, "acme/route-api", "zzz-kind")
	expect("a bad kind", c, b, 422, "A repository kind is be, fe, fullstack or automation.")
	if strings.Contains(b, "zzz-kind") {
		t.Errorf("the 422 must not echo the submitted kind: %s", b)
	}
	// A set, an unchanged value and a downgrade each answer in their words.
	c, b = e.postKind(t, "ACME/Route-API", "be")
	expect("a set", c, b, 200, "acme/route-api: Backend only. Its pull requests go to the backend reviewer")
	if m := masterOf(t, e.st, "p-1"); m.RepoKinds["acme/route-api"] != "be" {
		t.Errorf("the route stored %v", m.RepoKinds)
	}
	c, b = e.postKind(t, "acme/route-api", "be")
	expect("unchanged", c, b, 200, "acme/route-api is already backend only.")
	c, b = e.postKind(t, "acme/route-api", "")
	expect("a downgrade", c, b, 200, "It no longer gets the backend reviewer or the backend coding policy.")
	// Ten kind changes make no forge call and spend none of the link window.
	for i := 0; i < 10; i++ {
		kind := []string{"be", "fullstack", ""}[i%3]
		if c, b := e.postKind(t, "acme/route-web", kind); c != 200 {
			t.Fatalf("change %d answered %d: %s", i, c, b)
		}
	}
	if e.hits() != 0 {
		t.Errorf("a kind change made %d forge calls", e.hits())
	}
	if c, b := e.post(t, "link", "acme/third"); c != 200 {
		t.Errorf("the link window was spent by kind changes: %d %s", c, b)
	}
	// The "stop creating API specs" line needs a Frontend-and-backend repository other than the one changed.
	e4 := newRepoEnv(t, true)
	if _, err := e4.st.SetRepoLinked(context.Background(), "p-1", "acme/route-solo", true, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	e4.postKind(t, "acme/route-solo", "fullstack")
	if c, b := e4.postKind(t, "acme/route-solo", "be"); c != 200 || strings.Contains(b, "stop creating API specs") {
		t.Fatalf("the only fullstack repository became be, none is left to stop: %d %s", c, b)
	}
	if _, err := e4.st.SetRepoLinked(context.Background(), "p-1", "acme/route-two", true, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	e4.postKind(t, "acme/route-two", "fullstack")
	e4.postKind(t, "acme/route-solo", "")
	if c, b := e4.postKind(t, "acme/route-solo", "be"); c != 200 || !strings.Contains(b, "stop creating API specs") {
		t.Fatalf("a first be next to a fullstack repository says so: %d %s", c, b)
	}
	// A replay refuses before anything is written.
	e3 := newRepoEnv(t, true)
	evs, _ := e3.st.Events(context.Background())
	if _, err := e3.st.Replay(context.Background(), evs[0].Seq); err != nil {
		t.Fatal(err)
	}
	c, b = e3.postKind(t, "loop/laundry-api", "be")
	expect("replay", c, b, 409, "This view is a replay; nothing is written.")
}

// kindSelect is the select element of one repository's kind control.
func kindSelect(t *testing.T, page, entry string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<select[^>]*id="kind-` + regexp.QuoteMeta(kindSlug(entry)) + `".*?</select>`).FindString(page)
	return m
}

// TC-1210
func TestTheRepositoriesBlockShowsEachKindAndOnlyAdminsGetTheSelect(t *testing.T) {
	e := newRepoEnv(t, true)
	ctx := context.Background()
	for _, r := range []string{"Acme/Route-API", "acme/route-web", "acme/route-tests"} {
		if _, err := e.st.SetRepoLinked(ctx, "p-1", r, true, 0, nil, testEmail); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.st.SetRepoKind(ctx, "p-1", "acme/route-api", "be", testEmail); err != nil { // lower-case key, mixed-case entry
		t.Fatal(err)
	}
	if _, err := e.st.SetRepoKind(ctx, "p-1", "acme/route-web", "fullstack", testEmail); err != nil {
		t.Fatal(err)
	}
	page := func() string {
		rec := do(t, e.srv, "GET", "/products/p-1?tab=brd", nil, boCookies()...)
		if rec.Code != 200 {
			t.Fatalf("the product page answered %d", rec.Code)
		}
		return rec.Body.String()
	}
	adminPage := page()
	selected := func(sel string) string {
		m := regexp.MustCompile(`<option[^>]*\bselected\b[^>]*>`).FindString(sel)
		if v := regexp.MustCompile(`value="([^"]*)"`).FindStringSubmatch(m); v != nil {
			return v[1]
		}
		return "?"
	}
	for entry, want := range map[string]string{"Acme/Route-API": "be", "acme/route-web": "fullstack", "acme/route-tests": ""} {
		sel := kindSelect(t, adminPage, entry)
		if sel == "" {
			t.Fatalf("an admin gets a kind select for %s", entry)
		}
		if got := selected(sel); got != want {
			t.Errorf("%s: the select shows %q, the stored kind is %q (a mixed-case entry must still find its kind)", entry, got, want)
		}
		if !strings.Contains(sel, `value="fullstack"`) || !strings.Contains(sel, `value="be"`) {
			t.Errorf("%s: the select lacks an option: %s", entry, sel)
		}
	}
	if !regexp.MustCompile(`(?s)<select[^>]*data-kind-guard="be"[^>]*id="kind-acme-route-api"|<select[^>]*id="kind-acme-route-api"[^>]*data-kind-guard="be"`).MatchString(adminPage) {
		t.Error("a Backend-only row must carry data-kind-guard so leaving it asks first")
	}
	if strings.Contains(kindSelect(t, adminPage, "acme/route-web"), "data-kind-guard") {
		t.Error("only a Backend-only row carries the guard")
	}
	// The seeded placeholder entries have no control: there is nothing to check or review there.
	if strings.Contains(adminPage, `id="kind-loop-laundry-api"`) {
		t.Error("a placeholder entry must not get a kind control")
	}
	if !strings.Contains(plainText(adminPage), "What is a kind?") {
		t.Error("the block must carry the guide")
	}
	// The select id follows the entry, not its row: unlinking a row above keeps it.
	if _, err := e.st.SetRepoLinked(ctx, "p-1", "acme/route-api", false, 0, nil, testEmail); err != nil {
		t.Fatal(err)
	}
	if kindSelect(t, page(), "acme/route-web") == "" {
		t.Error("the id of a kind select must derive from its entry")
	}
	// The Unlink confirmation names the loss.
	if !strings.Contains(html.UnescapeString(page()), "Its kind and its AI review setting are forgotten.") {
		t.Error("the unlink confirmation must say the kind is forgotten")
	}
	// A viewer who is not an admin sees the words, never a select.
	t.Setenv("GAOS_AUTOFIX_ADMINS", "")
	viewer := page()
	if kindSelect(t, viewer, "acme/route-web") != "" || strings.Contains(viewer, `name="kind"`) {
		t.Error("a viewer must not get a kind select")
	}
	if !strings.Contains(plainText(viewer), "Frontend and backend") {
		t.Error("a viewer sees the kind as words")
	}
}
