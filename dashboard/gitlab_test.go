package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const glTestHost = "gitlab.example.com"
const glTestEntry = glTestHost + "/acme/route-api"

// glFake is a small GitLab: one project (id 77) with one merge request (!5).
type glFake struct {
	mu        sync.Mutex
	version   string
	projectID int64
	mr        map[string]any
	member    map[string]any // nil: 404
	files     int
	posts     []string // "notes:<body>" or "discussions:<body>"
	calls     []string
}

func newGLFake() *glFake {
	return &glFake{version: "16.11.2-ee", projectID: 77, files: 2,
		mr: map[string]any{"iid": 5, "project_id": 77, "source_project_id": 77, "target_project_id": 77,
			"title": "Fix export", "description": "body", "state": "opened", "draft": false,
			"web_url": "https://" + glTestHost + "/acme/route-api/-/merge_requests/5", "labels": []string{"ai-assisted"},
			"changes_count": "2", "merge_commit_sha": nil, "source_branch": "feat/x", "target_branch": "main",
			"sha": "abc123", "author": map[string]any{"id": 9, "username": "alice"}},
		member: map[string]any{"access_level": 30, "state": "active"}}
}

func (f *glFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4")
	f.calls = append(f.calls, r.Method+" "+p)
	if r.Header.Get("PRIVATE-TOKEN") == "" {
		w.WriteHeader(401)
		return
	}
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case p == "/version":
		out(map[string]string{"version": f.version})
	case p == "/personal_access_tokens/self":
		out(map[string]string{"expires_at": "2027-06-01"})
	case p == "/user":
		out(map[string]string{"username": "gaos-bot"})
	case p == "/projects/acme%2Froute-api":
		if f.projectID == 0 {
			w.WriteHeader(404)
			return
		}
		out(map[string]any{"id": f.projectID})
	case p == "/projects/77/merge_requests/5":
		out(f.mr)
	case p == "/projects/77/members/all/9":
		if f.member == nil {
			w.WriteHeader(404)
			return
		}
		out(f.member)
	case p == "/projects/77/merge_requests/5/diffs":
		var ds []map[string]any
		page := r.URL.Query().Get("page")
		start := 0
		if page == "2" {
			start = 100
		} else if page == "3" {
			start = 200
		} else if page == "4" {
			start = 300
		}
		for i := start; i < f.files && i < start+100; i++ {
			ds = append(ds, map[string]any{"old_path": "a.go", "new_path": "a.go", "diff": "@@\n+x\n-y\n+z"})
		}
		out(ds)
	case p == "/projects/77/merge_requests/5/notes" && r.Method == http.MethodPost,
		p == "/projects/77/merge_requests/5/discussions" && r.Method == http.MethodPost:
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		kind := p[strings.LastIndex(p, "/")+1:]
		f.posts = append(f.posts, kind+":"+b["body"])
		w.WriteHeader(201)
		out(map[string]any{"id": 1})
	default:
		w.WriteHeader(404)
	}
}

// newTestGL builds a client against the fake and a store whose product p-1 lists the entry.
func newTestGL(t *testing.T, f *glFake) (*glClient, *MemStore) {
	t.Helper()
	withGitLabHost(t, glTestHost)
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	st := NewMemStore(1)
	st.mu.Lock()
	m := st.masterPtr("p-1")
	m.Repos = append(m.Repos, glTestEntry)
	st.mu.Unlock()
	c := &glClient{host: glTestHost, base: srv.URL + "/api/v4", token: "glpat-" + strings.Repeat("a", 20),
		hc: srv.Client(), logf: func(string, ...any) {}, st: st, ids: map[string]int64{}}
	return c, st
}

func glOwnerRepo(t *testing.T) (string, string) {
	t.Helper()
	o, r, ok := ghOwnerRepo(glTestEntry)
	if !ok {
		t.Fatalf("the GitLab entry %q does not split", glTestEntry)
	}
	return o, r
}

func TestGitLabRefusesOldVersion(t *testing.T) {
	for v, ok := range map[string]bool{"15.6.9": false, "14.10.0": false, "15.7.0": true, "16.0.1-ee": true, "": false, "x.y": false} {
		if glVersionOK(v) != ok {
			t.Errorf("glVersionOK(%q) = %v, want %v", v, !ok, ok)
		}
	}
	f := newGLFake()
	f.version = "15.6.0"
	c, _ := newTestGL(t, f)
	if err := c.startCheck(context.Background()); err == nil || err.Error() != "GitLab older than 15.7" {
		t.Errorf("a 15.6 server answered %v, want GitLab older than 15.7", err)
	}
	f.version = "16.11.2-ee"
	if err := c.startCheck(context.Background()); err != nil {
		t.Errorf("a 16.11 server answered %v, want nil", err)
	}
}

func TestGitLabProjectPin(t *testing.T) {
	f := newGLFake()
	c, st := newTestGL(t, f)
	o, r := glOwnerRepo(t)
	ctx := context.Background()
	id, err := c.projectID(ctx, o, r)
	if err != nil || id != 77 {
		t.Fatalf("the first pin answered %d %v, want 77", id, err)
	}
	ms, _ := st.Masters(ctx)
	var pinned int64
	for _, m := range ms {
		if m.ID == "p-1" {
			pinned = m.GitLabProjects[glTestEntry]
		}
	}
	if pinned != 77 {
		t.Fatalf("the product pins %d, want 77", pinned)
	}
	if id, err := c.projectID(ctx, o, r); err != nil || id != 77 {
		t.Errorf("the same id again answered %d %v", id, err)
	}
	// A restart (a fresh client) and a path that now names another project: refused.
	f.projectID = 88
	c2 := &glClient{host: c.host, base: c.base, token: c.token, hc: c.hc, logf: c.logf, st: st, ids: map[string]int64{}}
	if _, err := c2.projectID(ctx, o, r); !errors.Is(err, errProjectChanged) {
		t.Errorf("a different id after a restart answered %v, want project-id-changed", err)
	}
	if err := c.checkProject(ctx, o, r, 99); !errors.Is(err, errProjectMismatch) {
		t.Errorf("a frame naming another id answered %v, want project-id-mismatch", err)
	}
	// A transient error pins nothing; a 404 is token-cannot-read.
	st2 := NewMemStore(1)
	st2.mu.Lock()
	st2.masterPtr("p-1").Repos = append(st2.masterPtr("p-1").Repos, glTestEntry)
	st2.mu.Unlock()
	down := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }))
	defer down.Close()
	c3 := &glClient{host: c.host, base: down.URL + "/api/v4", token: c.token, hc: down.Client(), logf: c.logf, st: st2, ids: map[string]int64{}}
	if _, err := c3.projectID(ctx, o, r); err == nil || !lookupTransient(err) {
		t.Errorf("a 502 answered %v, want a transient error", err)
	}
	if ms, _ := st2.Masters(ctx); len(ms[0].GitLabProjects) != 0 {
		t.Errorf("a transient error pinned %v", ms[0].GitLabProjects)
	}
	f.projectID = 0
	c4 := &glClient{host: c.host, base: c.base, token: c.token, hc: c.hc, logf: c.logf, st: st2, ids: map[string]int64{}}
	if _, err := c4.projectID(ctx, o, r); !errors.Is(err, errTokenCannotRead) {
		t.Errorf("a 404 answered %v, want token-cannot-read", err)
	}
}

func TestGitLabPullRequestMapping(t *testing.T) {
	f := newGLFake()
	c, _ := newTestGL(t, f)
	o, r := glOwnerRepo(t)
	pr, err := c.pullRequest(context.Background(), o, r, 5)
	if err != nil {
		t.Fatalf("pullRequest answered %v", err)
	}
	if pr.Number != 5 || pr.Title != "Fix export" || pr.Body != "body" || pr.State != "open" || pr.Merged || pr.Draft {
		t.Errorf("the merge request mapped wrong: %+v", pr)
	}
	if pr.User.Login != "gitlab:alice" || pr.Head.Ref != "feat/x" || pr.Head.SHA != "abc123" || pr.Base.Ref != "main" {
		t.Errorf("author or refs mapped wrong: %+v", pr)
	}
	if pr.Head.Repo.FullName != glTestEntry || pr.Base.Repo.FullName != glTestEntry {
		t.Errorf("a same-project MR names %q / %q, want the entry twice", pr.Head.Repo.FullName, pr.Base.Repo.FullName)
	}
	if len(pr.Labels) != 1 || pr.Labels[0].Name != "ai-assisted" || pr.MergeCommitSHA != "" || pr.ChangedFiles != 2 {
		t.Errorf("labels, merge sha or count mapped wrong: %+v", pr)
	}
	if pr.HTMLURL != prWebURL(glTestEntry, 5) {
		t.Errorf("the page is %q, want %q", pr.HTMLURL, prWebURL(glTestEntry, 5))
	}
	f.mr["state"], f.mr["merge_commit_sha"] = "merged", "def456"
	if pr, _ := c.pullRequest(context.Background(), o, r, 5); !pr.Merged || pr.State != "closed" || pr.MergeCommitSHA != "def456" {
		t.Errorf("a merged MR mapped to %+v", pr)
	}
	f.mr["source_project_id"] = 12
	t.Setenv("GAOS_PR_ALLOW_FORKS", "1")
	if _, err := c.pullRequest(context.Background(), o, r, 5); !errors.Is(err, errFork) || lookupTransient(err) {
		t.Errorf("a fork answered %v, want the fork refusal whatever GAOS_PR_ALLOW_FORKS says", err)
	}
	f.mr["source_project_id"], f.mr["project_id"] = 77, 99
	if _, err := c.pullRequest(context.Background(), o, r, 5); !errors.Is(err, errProjectMismatch) {
		t.Errorf("an MR of another project answered %v, want project-id-mismatch", err)
	}
	if s, err := c.selfLogin(context.Background()); err != nil || s != "gitlab:gaos-bot" {
		t.Errorf("selfLogin answered %q %v", s, err)
	}
}

func TestGitLabAssociation(t *testing.T) {
	for _, c := range []struct {
		level int
		state string
		want  string
	}{{50, "active", "OWNER"}, {40, "active", "OWNER"}, {30, "active", "MEMBER"}, {20, "active", "NONE"},
		{10, "active", "NONE"}, {5, "active", "NONE"}, {40, "blocked", "NONE"}, {30, "awaiting", "NONE"}} {
		if got := glAssociation(c.level, c.state); got != c.want {
			t.Errorf("level %d %s is %q, want %q", c.level, c.state, got, c.want)
		}
	}
	f := newGLFake()
	c, _ := newTestGL(t, f)
	o, r := glOwnerRepo(t)
	f.member = nil
	if pr, err := c.pullRequest(context.Background(), o, r, 5); err != nil || pr.AuthorAssociation != "NONE" {
		t.Errorf("a 404 member answered %q %v, want NONE", pr.AuthorAssociation, err)
	}
	if got, err := c.association(context.Background(), "/projects/77", 0); got != "NONE" || err != nil {
		t.Errorf("no author answered %q %v; never empty", got, err)
	}
}

func TestGitLabTooManyFiles(t *testing.T) {
	f := newGLFake()
	c, _ := newTestGL(t, f)
	o, r := glOwnerRepo(t)
	files, err := c.pullFiles(context.Background(), o, r, 5)
	if err != nil || len(files) != 2 || files[0].Additions != 2 || files[0].Deletions != 1 {
		t.Fatalf("two files answered %d %v (%+v)", len(files), err, files)
	}
	f.files = 301
	if _, err := c.pullFiles(context.Background(), o, r, 5); !errors.Is(err, errTooManyFiles) || lookupTransient(err) {
		t.Errorf("301 files answered %v, want too-many-files, not transient", err)
	}
}

func TestGitLabHostileNames(t *testing.T) {
	for _, b := range []string{"a/../b", "x?y", "x#y", "x%2Fy", "..", "/x", "x/", "a b", "x.lock", "x@{1}"} {
		if glRefOK(b) {
			t.Errorf("glRefOK(%q) accepted a hostile name", b)
		}
	}
	for _, b := range []string{"main", "feat/x", "gaos/fix-1", "release-1.2"} {
		if !glRefOK(b) {
			t.Errorf("glRefOK(%q) refused a valid name", b)
		}
	}
	f := newGLFake()
	c, _ := newTestGL(t, f)
	o, r := glOwnerRepo(t)
	n := len(f.calls)
	if _, err := c.branchProtected(context.Background(), o, r, "x?y"); err == nil {
		t.Error("a hostile branch reached a call")
	}
	if len(f.calls) != n {
		t.Errorf("a hostile branch made %d calls", len(f.calls)-n)
	}
}

func TestGitLabReviewEvents(t *testing.T) {
	f := newGLFake()
	c, _ := newTestGL(t, f)
	o, r := glOwnerRepo(t)
	ctx := context.Background()
	if err := c.postReview(ctx, o, r, 5, "looks fine", ghEventComment); err != nil {
		t.Fatal(err)
	}
	if err := c.postReview(ctx, o, r, 5, "fix this", ghEventRequestChanges); err != nil {
		t.Fatal(err)
	}
	if err := c.postReview(ctx, o, r, 5, "ok", "APPROVE"); err == nil {
		t.Error("APPROVE was not refused: GAOS never approves")
	}
	if err := c.postReviewAt(ctx, o, r, 5, "stale", ghEventComment, "other-sha"); ghErrorClass(err) != "refused" {
		t.Errorf("a moved head answered %v, want a 422 (the stale-review path)", err)
	}
	want := []string{"notes:looks fine", "discussions:fix this"}
	if strings.Join(f.posts, "|") != strings.Join(want, "|") {
		t.Errorf("the posts are %q, want %q", f.posts, want)
	}
}

func TestGitLabBodiesNoQuickActions(t *testing.T) {
	in := "Summary\n/approve\n  /merge\n- item\n    /close\n/label ~x\n/ready\nping @all and @alice\nCloses #1\nFixes group/other#2\na/b path stays"
	out := glSafeBody(in)
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimLeft(l, " \t"), "/") {
			t.Errorf("a line still starts with a quick action: %q", l)
		}
	}
	for _, bad := range []string{"@all", "@alice", "Closes #1", "Fixes group/other#2"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q survived the neutraliser: %q", bad, out)
		}
	}
	if !strings.Contains(out, "a/b path stays") || !strings.Contains(out, "&#64;all") {
		t.Errorf("the text changed more than it should: %q", out)
	}
	// Every send path goes through it.
	f := newGLFake()
	c, _ := newTestGL(t, f)
	o, r := glOwnerRepo(t)
	ctx := context.Background()
	_ = c.postReview(ctx, o, r, 5, "/approve", ghEventComment)
	_ = c.postReview(ctx, o, r, 5, "/merge", ghEventRequestChanges)
	_ = c.postComment(ctx, o, r, 5, "/close @all")
	for _, p := range f.posts {
		body := p[strings.Index(p, ":")+1:]
		if strings.HasPrefix(body, "/") || strings.Contains(body, "@all") {
			t.Errorf("a posted body was not neutralised: %q", p)
		}
	}
}

func TestGitLabReviewedRefused(t *testing.T) {
	withGitLabHost(t, glTestHost)
	var logs []string
	f := &prFlow{st: NewMemStore(1), logf: func(format string, a ...any) { logs = append(logs, format) }}
	o, r := glOwnerRepo(t)
	ev := PREvent{Kind: forgeGitLab, Type: prTypeReviewed, Org: o, Repo: r, PRNumber: 5}
	if got := f.onReviewed(context.Background(), Master{ID: "p-1"}, ev); got != flowDone {
		t.Errorf("a GitLab pr.reviewed answered %v, want flowDone", got)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "revise") {
		t.Errorf("the refusal logged %q", logs)
	}
}

func TestGitLabFrameMatch(t *testing.T) {
	withGitLabHost(t, glTestHost)
	st := NewMemStore(1)
	st.mu.Lock()
	st.masterPtr("p-1").Repos = append(st.masterPtr("p-1").Repos, glTestEntry)
	st.mu.Unlock()
	c := newBTConsumer(btConsumerConfig{enabled: true, cursor: filepath.Join(t.TempDir(), "cursor"),
		kinds: map[string]bool{"gitlab": true}}, st)
	frame := func(host, path string, pid int) string {
		g := map[string]any{"host": host, "pathWithNamespace": path, "projectId": pid}
		if pid == 0 {
			delete(g, "projectId")
		}
		b, _ := json.Marshal(map[string]any{"seq": 7, "id": "gl-1", "type": "pr.opened", "source": "gitlab",
			"orgLogin": "decoy", "productKey": "route-api",
			"payload": map[string]any{"task": map[string]any{"title": "Fix"}, "data": map[string]any{"pr": 5, "draft": false, "gitlab": g}}})
		return string(b)
	}
	var id int64
	c.handle(frame(glTestHost, "acme/route-api", 77), "pr.opened", &id)
	if len(c.out) != 1 {
		t.Fatalf("an owned GitLab frame was not handed over")
	}
	ev := <-c.out
	if ev.Org != glTestHost+"/acme" || ev.Repo != "route-api" || ev.ProjectID != 77 || ev.PRNumber != 5 || ev.Kind != "gitlab" {
		t.Errorf("the frame was read wrong: %+v", ev)
	}
	// Incomplete, another host, a sibling subgroup with the same name, a 201-character path: markers only.
	long := "acme/" + strings.Repeat("x", 200)
	for _, fr := range []string{
		frame(glTestHost, "acme/route-api", 0),
		frame("", "acme/route-api", 77),
		frame("gitlab.other.test", "acme/route-api", 77),
		frame(glTestHost, "acme/other/route-api", 77),
		frame(glTestHost, long, 77),
	} {
		c.handle(fr, "pr.opened", &id)
	}
	if n := onlyMarkers(t, c); n != 5 {
		t.Errorf("%d markers, want 5 (incomplete, no host, other host, sibling subgroup, too long)", n)
	}
	// The products cannot be read: the event is handed over and the flow answers flowRetry.
	bad := failingMasters{Store: st}
	c2 := newBTConsumer(btConsumerConfig{enabled: true, cursor: filepath.Join(t.TempDir(), "cursor"),
		kinds: map[string]bool{"gitlab": true}}, bad)
	c2.handle(frame(glTestHost, "acme/route-api", 77), "pr.opened", &id)
	if len(c2.out) != 1 {
		t.Fatal("an unknown ownership must be handed over for the flow to retry")
	}
	flow := &prFlow{st: bad, logf: func(string, ...any) {}}
	if got := flow.handle(context.Background(), <-c2.out); got != flowRetry {
		t.Errorf("the flow answered %v with unreadable products, want flowRetry", got)
	}
	// The project id must be the pinned one.
	fk := newGLFake()
	gl, _ := newTestGL(t, fk)
	gl.st = st
	fg := (*forges)(nil).withGitLab(gl)
	flow2 := &prFlow{st: st, gh: fg, ctx: &prContextCache{}, logf: func(string, ...any) {}}
	o, r := glOwnerRepo(t)
	if got := flow2.handle(context.Background(), PREvent{Kind: "gitlab", Type: prTypeOpened, Org: o, Repo: r, PRNumber: 5, ProjectID: 99}); got != flowDone {
		t.Errorf("a frame naming another project answered %v, want flowDone (skipped)", got)
	}
}

func TestTokenLoaderGitLab(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	good := "glpat-" + strings.Repeat("b", 20)
	cases := map[string]struct {
		path string
		ok   bool
	}{
		"good":       {write("good", good+"\n\n", 0o600), true},
		"mode 644":   {write("m644", good, 0o644), false},
		"empty":      {write("empty", "  \n", 0o600), false},
		"short":      {write("short", "glpat-abc", 0o600), false},
		"deploy":     {write("deploy", "gldt-"+strings.Repeat("c", 20), 0o600), false},
		"trigger":    {write("trigger", "glptt-"+strings.Repeat("c", 20), 0o600), false},
		"runner":     {write("runner", "glrt-"+strings.Repeat("c", 20), 0o600), false},
		"github":     {write("github", "ghp_"+strings.Repeat("c", 36), 0o600), false},
		"brain town": {write("bt", "bt_live_"+strings.Repeat("c", 20), 0o600), false},
		"gaos":       {write("gaos", apiTokenPrefix+strings.Repeat("c", 32), 0o600), false},
		"other":      {write("other", strings.Repeat("c", 30), 0o600), false},
	}
	for name, c := range cases {
		t.Setenv("GAOS_GITLAB_TEST_FILE", c.path)
		tok, why := glTokenFromVar("GAOS_GITLAB_TEST_FILE")
		if (tok != "") != c.ok || (why == "") != c.ok || (c.ok && tok != good) {
			t.Errorf("%s: answered token=%v why=%q", name, tok != "", why)
		}
		if strings.Contains(why, "glpat-") && strings.Contains(why, strings.Repeat("b", 20)) {
			t.Errorf("%s: the reason carries the token", name)
		}
	}
	// The host, and the two tokens must be two tokens.
	for raw, ok := range map[string]bool{"gitlab.example.com": true, "https://gitlab.example.com": false,
		"gitlab.example.com:8443": false, "gitlab.example.com/x": false, "localhost": false} {
		t.Setenv("GAOS_GITLAB_HOST", raw)
		h, why := glHostFromEnv()
		if (h != "") != ok || (why == "") != ok {
			t.Errorf("GAOS_GITLAB_HOST=%q answered %q %q", raw, h, why)
		}
	}
	t.Setenv("GAOS_GITLAB_HOST", glTestHost)
	t.Setenv("GAOS_GITLAB_TOKEN_FILE", cases["good"].path)
	t.Setenv("GAOS_GITLAB_WRITE_TOKEN_FILE", write("same", good, 0o600))
	if cfg := glConfigFromEnv(); cfg.token != "" || !strings.Contains(cfg.why, "same token") {
		t.Errorf("one token in two files answered %q", cfg.why)
	}
	t.Setenv("GAOS_GITLAB_WRITE_TOKEN_FILE", "")
	if cfg := glConfigFromEnv(); cfg.token != good || cfg.host != glTestHost {
		t.Errorf("a good configuration answered %q", cfg.why)
	}
}

func TestEgressGitLabFamily(t *testing.T) {
	find := func(name string) detector {
		for _, d := range detectors {
			if d.name == name {
				return d
			}
		}
		t.Fatalf("no detector %q", name)
		return detector{}
	}
	gl, reg := find("gitlab-token"), find("gitlab-runner-registration")
	if gl.class != ClassCredentials || reg.class != ClassCredentials {
		t.Error("the GitLab detectors must be credentials")
	}
	for _, p := range []string{"pat", "dt", "ptt", "rt", "cbt", "ft", "ffct", "oas", "imt", "agent", "soat"} {
		if s := "token: gl" + p + "-" + strings.Repeat("A1_b", 6); !gl.re.MatchString(s) {
			t.Errorf("gl%s- is not detected", p)
		}
	}
	if !reg.re.MatchString("GR1348941" + strings.Repeat("z", 20)) {
		t.Error("a runner registration token is not detected")
	}
	if gl.re.MatchString("glpat-short") || gl.re.MatchString("the gitlab host") {
		t.Error("the detector matches what is not a token")
	}
}

func TestTrafficPathGitLab(t *testing.T) {
	base := trafficBasePath("https://" + glTestHost + "/api/v4")
	for _, c := range []struct{ path, want string }{
		{"/api/v4/projects/77", "{base}/projects/{n}"},
		{"/api/v4/projects/77/repository/files/internal%2Fsecret.go", "{base}/projects/{n}/repository/files/{path}"},
		{"/api/v4/projects/77/repository/tree", "{base}/projects/{n}/repository/tree"},
		{"/api/v4/projects/77/repository/branches/feat%2Fx", "{base}/projects/{n}/repository/branches/{ref}"},
		{"/api/v4/projects/77/repository/commits/0123456789abcdef0123456789abcdef01234567", "{base}/projects/{n}/repository/commits/{id}"},
		{"/api/v4/projects/77/repository/compare", "{base}/projects/{n}/repository/compare"},
		{"/api/v4/projects/77/merge_requests/5", "{base}/projects/{n}/merge_requests/{n}"},
		{"/api/v4/projects/77/merge_requests/5/notes", "{base}/projects/{n}/merge_requests/{n}/notes"},
		{"/api/v4/projects/77/merge_requests/5/discussions", "{base}/projects/{n}/merge_requests/{n}/discussions"},
		{"/api/v4/projects/77/pipelines/123", "{base}/projects/{n}/pipelines/{n}"},
		{"/api/v4/projects/77/pipelines/123/jobs", "{base}/projects/{n}/pipelines/{n}/jobs"},
	} {
		if got := trafficPath(base, c.path); got != c.want {
			t.Errorf("%s templated as %q, want %q", c.path, got, c.want)
		}
	}
}
