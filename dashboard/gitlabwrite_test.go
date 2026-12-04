package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// glRepoFake is a small GitLab repository for the write path (D-115): project
// 77 at acme/route-api, branches, files per ref, the Commits API, compare and
// merge requests.
type glRepoFake struct {
	mu         sync.Mutex
	ciPath     string
	visibility string
	files      map[string]map[string]string // ref (sha or branch) → path → content
	branches   map[string]string            // name → head sha
	messages   map[string]string            // sha → commit message
	diffs      [][2]string                  // the compare answer: old_path, new_path
	race       bool                         // the commit POST answers 400 after the branch appears
	commits    []map[string]any
	compareQ   url.Values
	mrPosts    []map[string]any
	mrPuts     []map[string]any
	notes      []string
	deleted    []string
	openMRs    []map[string]any
	mrState    string
}

func newGLRepoFake() *glRepoFake {
	return &glRepoFake{visibility: "private", mrState: "opened",
		files:    map[string]map[string]string{"p0": {"server/a.go": "package a\n", ".gitlab-ci.yml": "stages: [test]\n"}},
		branches: map[string]string{"main": "p0"}, messages: map[string]string{}}
}

func (f *glRepoFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.EscapedPath(), "/api/v4")
	out := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	body := func() map[string]any {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		return b
	}
	const pp = "/projects/77"
	switch {
	case p == "/projects/acme%2Froute-api":
		out(map[string]any{"id": 77})
	case p == pp:
		out(map[string]any{"default_branch": "main", "visibility": f.visibility, "ci_config_path": f.ciPath})
	case strings.HasPrefix(p, pp+"/repository/branches/"):
		name, _ := url.PathUnescape(strings.TrimPrefix(p, pp+"/repository/branches/"))
		if r.Method == http.MethodDelete {
			f.deleted = append(f.deleted, name)
			w.WriteHeader(204)
			return
		}
		sha, ok := f.branches[name]
		if !ok {
			w.WriteHeader(404)
			return
		}
		out(map[string]any{"protected": name == "main", "commit": map[string]string{"id": sha}})
	case strings.HasPrefix(p, pp+"/repository/files/"):
		fp, _ := url.PathUnescape(strings.TrimPrefix(p, pp+"/repository/files/"))
		ref := r.URL.Query().Get("ref")
		if sha, ok := f.branches[ref]; ok {
			ref = sha
		}
		c, ok := f.files[ref][fp]
		if !ok {
			w.WriteHeader(404)
			return
		}
		out(map[string]string{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(c))})
	case p == pp+"/repository/commits" && r.Method == http.MethodPost:
		b := body()
		f.commits = append(f.commits, b)
		branch, _ := b["branch"].(string)
		if f.race {
			f.branches[branch] = "theirs"
			w.WriteHeader(400)
			return
		}
		sha := "c" + string(rune('0'+len(f.commits)))
		f.branches[branch] = sha
		f.messages[sha], _ = b["commit_message"].(string)
		out(map[string]string{"id": sha})
	case p == pp+"/repository/compare":
		f.compareQ = r.URL.Query()
		var ds []map[string]string
		for _, d := range f.diffs {
			ds = append(ds, map[string]string{"old_path": d[0], "new_path": d[1]})
		}
		out(map[string]any{"diffs": ds})
	case strings.HasPrefix(p, pp+"/repository/commits/"):
		sha, _ := url.PathUnescape(strings.TrimPrefix(p, pp+"/repository/commits/"))
		out(map[string]string{"message": f.messages[sha]})
	case p == pp+"/merge_requests" && r.Method == http.MethodPost:
		f.mrPosts = append(f.mrPosts, body())
		w.WriteHeader(201)
		out(map[string]any{"iid": 12, "web_url": "https://" + glTestHost + "/acme/route-api/-/merge_requests/12"})
	case p == pp+"/merge_requests":
		out(f.openMRs)
	case p == pp+"/merge_requests/12" && r.Method == http.MethodPut:
		f.mrPuts = append(f.mrPuts, body())
		out(map[string]any{"iid": 12})
	case p == pp+"/merge_requests/12/notes" && r.Method == http.MethodPost:
		b := body()
		s, _ := b["body"].(string)
		f.notes = append(f.notes, s)
		w.WriteHeader(201)
		out(map[string]any{"id": 1})
	case p == pp+"/merge_requests/12":
		out(map[string]any{"iid": 12, "project_id": 77, "state": f.mrState})
	default:
		w.WriteHeader(404)
	}
}

// newTestGLWriter builds a writer against the fake; product p-1 lists the entry.
func newTestGLWriter(t *testing.T, f *glRepoFake) *glWriter {
	t.Helper()
	withGitLabHost(t, glTestHost)
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	st := NewMemStore(1)
	st.mu.Lock()
	m := st.masterPtr("p-1")
	m.Repos = append(m.Repos, glTestEntry)
	st.mu.Unlock()
	return &glWriter{c: &glClient{host: glTestHost, base: srv.URL + "/api/v4", token: "glpat-" + strings.Repeat("b", 20),
		hc: srv.Client(), logf: func(string, ...any) {}, st: st, ids: map[string]int64{}, ciCache: map[string]glCISetEntry{}}}
}

func fixWrite(files ...FileChange) FileWrite {
	return FileWrite{Kind: writeKindFix, Branch: "gaos/fix-d1", ParentSHA: "p0",
		Message: fixCommitMessage("fix: export", "p-1/d1"), Trailer: "p-1/d1", Files: files}
}

func TestGitLabCommitFilesCreate(t *testing.T) {
	ctx := context.Background()
	f := newGLRepoFake()
	w := newTestGLWriter(t, f)
	o, r := glOwnerRepo(t)

	sha, created, err := w.commitFiles(ctx, o, r, fixWrite(
		FileChange{Path: "server/a.go", Content: "package a // fixed\n"},
		FileChange{Path: "server/a_test.go", Content: "package a\n", Mode: "100755"}))
	if err != nil || !created || sha == "" {
		t.Fatalf("a new fix branch answered %q %v %v; want a commit, created", sha, created, err)
	}
	c := f.commits[0]
	acts, _ := c["actions"].([]any)
	if c["branch"] != "gaos/fix-d1" || c["start_sha"] != "p0" || len(acts) != 2 {
		t.Fatalf("the commit POST is %v; want branch gaos/fix-d1 from p0 with two actions", c)
	}
	a0, a1 := acts[0].(map[string]any), acts[1].(map[string]any)
	got, _ := base64.StdEncoding.DecodeString(a0["content"].(string))
	if a0["action"] != "update" || a1["action"] != "create" || string(got) != "package a // fixed\n" ||
		a0["encoding"] != "base64" || a1["execute_filemode"] != true {
		t.Errorf("the actions are %v and %v; want update (base64) then create (executable)", a0, a1)
	}
	if !hasTrailer(c["commit_message"].(string), "p-1/d1") {
		t.Errorf("the commit message %q lost its trailer", c["commit_message"])
	}

	// Step 0's guards refuse before anything is written.
	refused := []struct {
		name string
		fw   FileWrite
	}{
		{"a fix branch outside gaos/fix-", func() FileWrite { x := fixWrite(FileChange{Path: "server/b.go"}); x.Branch = "feat/x"; return x }()},
		{"a fix into a CI file", fixWrite(FileChange{Path: ".gitlab-ci.yml", Content: "x"})},
		{"a fix into the automation directory", func() FileWrite {
			x := fixWrite(FileChange{Path: "automation/docs/x.md"})
			x.Dir = "automation"
			return x
		}()},
		{"a catalog write to a repository not listed", FileWrite{Kind: writeKindCatalog, Branch: "gaos/catalog-x", ParentSHA: "p0",
			Files: []FileChange{{Path: "docs/test-catalog/a/b.md"}}, Allowed: []string{"acme/other"}}},
		{"a catalog write outside the catalog path", FileWrite{Kind: writeKindCatalog, Branch: "gaos/catalog-x", ParentSHA: "p0",
			Files: []FileChange{{Path: "server/a.go"}}, Allowed: []string{glTestEntry}}},
		{"a catalog write outside the directory's catalog", FileWrite{Kind: writeKindCatalog, Branch: "gaos/catalog-x", ParentSHA: "p0",
			Files: []FileChange{{Path: "docs/test-catalog/a/b.md"}}, Allowed: []string{glTestEntry}, Dir: "automation"}},
	}
	n := len(f.commits)
	for _, c := range refused {
		if _, _, err := w.commitFiles(ctx, o, r, c.fw); err == nil {
			t.Errorf("%s was written; want a refusal", c.name)
		}
	}
	// A file the root CI configuration includes is a CI file too.
	f.files["p0"][".gitlab-ci.yml"] = "include:\n  - local: ci/build.yml\n"
	f.files["p0"]["ci/build.yml"] = "build: {}\n"
	var fr *forgeRefusal
	if _, _, err := w.commitFiles(ctx, o, r, fixWrite(FileChange{Path: "ci/build.yml", Content: "x"})); !errors.As(err, &fr) || fr.Reason != "ci-file" {
		t.Errorf("a fix into an included CI file answered %v; want the refusal ci-file", err)
	}
	if len(f.commits) != n {
		t.Errorf("a refused write reached the Commits API (%d posts, want %d)", len(f.commits), n)
	}
	// A catalog write under the directory's catalog is written, with the GitLab-only trailer.
	cat := FileWrite{Kind: writeKindCatalog, Branch: "gaos/catalog-pkg", ParentSHA: "p0", Message: "test-catalog: pkg [skip ci]",
		Trailer: "PKG", Files: []FileChange{{Path: "automation/docs/test-catalog/svc/pkg.md", Content: "# pkg\n"}},
		Allowed: []string{glTestEntry}, Dir: "automation"}
	if _, created, err := w.commitFiles(ctx, o, r, cat); err != nil || !created {
		t.Fatalf("the catalog write answered %v %v; want created", created, err)
	}
	if msg := f.commits[len(f.commits)-1]["commit_message"].(string); !strings.Contains(msg, "[skip ci]") || !strings.Contains(msg, catalogTrailer("PKG")) {
		t.Errorf("the catalog commit message is %q; want [skip ci] and %q", msg, catalogTrailer("PKG"))
	}
}

func TestGitLabCreateRace(t *testing.T) {
	ctx := context.Background()
	f := newGLRepoFake()
	f.race = true
	w := newTestGLWriter(t, f)
	o, r := glOwnerRepo(t)
	// The branch appeared between the read and the write and is not ours: the
	// 400 goes to adoption, which refuses it as the GitHub path does.
	_, _, err := w.commitFiles(ctx, o, r, fixWrite(FileChange{Path: "server/a.go", Content: "x"}))
	var fb *fixBlock
	if !errors.As(err, &fb) || fb.Reason != BlockBranchExists {
		t.Fatalf("a 400 with a branch that appeared answered %v; want the branch-exists block", err)
	}
	// A 400 with no branch behind it is an ordinary failure.
	f2 := newGLRepoFake()
	w2 := newTestGLWriter(t, f2)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/repository/commits") {
			rw.WriteHeader(400)
			return
		}
		f2.ServeHTTP(rw, req)
	}))
	t.Cleanup(srv.Close)
	w2.c.base, w2.c.hc = srv.URL+"/api/v4", srv.Client()
	_, _, err = w2.commitFiles(ctx, o, r, fixWrite(FileChange{Path: "server/a.go", Content: "x"}))
	var ge *ghError
	if !errors.As(err, &ge) || ge.Status != 400 {
		t.Errorf("a 400 with no branch answered %v; want the 400 itself", err)
	}
}

func TestGitLabAdoption(t *testing.T) {
	ctx := context.Background()
	withGitLabHost(t, glTestHost)
	o, r := glOwnerRepo(t)
	setup := func() (*glRepoFake, *glWriter) {
		f := newGLRepoFake()
		f.branches["gaos/fix-d1"] = "h1"
		f.files["h1"] = map[string]string{"server/a.go": "package a // fixed\n"}
		f.messages["h1"] = fixCommitMessage("fix: export", "p-1/d1")
		f.diffs = [][2]string{{"server/a.go", "server/a.go"}}
		return f, newTestGLWriter(t, f)
	}
	write := fixWrite(FileChange{Path: "server/a.go", Content: "package a // fixed\n"})

	f, w := setup()
	sha, created, err := w.commitFiles(ctx, o, r, write)
	if err != nil || created || sha != "h1" {
		t.Fatalf("our own branch answered %q %v %v; want it adopted (h1, not created)", sha, created, err)
	}
	if f.compareQ.Get("straight") != "false" || f.compareQ.Get("from") != "p0" {
		t.Errorf("the compare query is %v; want a merge-base compare from the parent", f.compareQ)
	}
	if len(f.commits) != 0 {
		t.Errorf("adoption wrote a commit")
	}
	// A moved base: ParentSHA is the new base head; the merge-base diff still lists only our file.
	f, w = setup()
	f.files["p1"] = f.files["p0"]
	moved := write
	moved.ParentSHA = "p1"
	if sha, _, err := w.commitFiles(ctx, o, r, moved); err != nil || sha != "h1" {
		t.Errorf("a moved base answered %q %v; want the branch adopted", sha, err)
	}

	refuse := map[string]func(*glRepoFake){
		"an extra file":     func(f *glRepoFake) { f.diffs = append(f.diffs, [2]string{"server/b.go", "server/b.go"}) },
		"changed content":   func(f *glRepoFake) { f.files["h1"]["server/a.go"] = "package a // theirs\n" },
		"a missing trailer": func(f *glRepoFake) { f.messages["h1"] = "fix: export\n" },
	}
	for name, mutate := range refuse {
		f, w := setup()
		mutate(f)
		_, _, err := w.commitFiles(ctx, o, r, write)
		var fb *fixBlock
		if !errors.As(err, &fb) || fb.Reason != BlockBranchExists {
			t.Errorf("%s answered %v; want the branch-exists block", name, err)
		}
	}
}

func TestGitLabCreatePR(t *testing.T) {
	ctx := context.Background()
	f := newGLRepoFake()
	w := newTestGLWriter(t, f)
	o, r := glOwnerRepo(t)
	if _, _, found, err := w.findPR(ctx, o, r, "gaos/fix-d1"); err != nil || found {
		t.Fatalf("findPR with no open merge request answered %v %v", found, err)
	}
	n, u, err := w.createPR(ctx, o, r, "fix: export /close", "gaos/fix-d1", "main", "Fixes #3\n/approve\ncc @alice")
	if err != nil || n != 12 || !strings.HasSuffix(u, "/-/merge_requests/12") {
		t.Fatalf("createPR answered %d %q %v", n, u, err)
	}
	p := f.mrPosts[0]
	desc, _ := p["description"].(string)
	if p["title"] != "Draft: fix: export /close" || p["remove_source_branch"] != true || p["source_branch"] != "gaos/fix-d1" ||
		p["target_branch"] != "main" || strings.Contains(desc, "\n/approve") || strings.Contains(desc, "@alice") ||
		strings.Contains(desc, "Fixes #3") {
		t.Errorf("the merge request POST is %v; want a draft title, remove_source_branch, and a neutralised description", p)
	}
	if err := w.addLabels(ctx, o, r, 12, []string{"ai-assisted", "gaos"}); err != nil || f.mrPuts[0]["add_labels"] != "ai-assisted,gaos" {
		t.Errorf("addLabels sent %v (%v); want add_labels ai-assisted,gaos", f.mrPuts, err)
	}
	if err := w.addComment(ctx, o, r, 12, "/merge now"); err != nil || len(f.notes) != 1 || strings.HasPrefix(f.notes[0], "/") {
		t.Errorf("addComment posted %v (%v); want one neutralised note", f.notes, err)
	}
	if err := w.closePR(ctx, o, r, 12); err != nil || f.mrPuts[1]["state_event"] != "close" {
		t.Errorf("closePR sent %v (%v); want state_event close", f.mrPuts, err)
	}
	for state, want := range map[string]string{"opened": "open", "merged": FixPRMerged, "closed": FixPRClosed, "locked": FixPRClosed} {
		f.mrState = state
		if got, err := w.prState(ctx, o, r, 12); err != nil || got != want {
			t.Errorf("prState of %s is %q %v; want %q", state, got, err, want)
		}
	}
	if private, err := w.repoPrivate(ctx, o, r); err != nil || !private {
		t.Errorf("a private project reads private=%v %v", private, err)
	}
	f.visibility = "internal"
	if private, _ := w.repoPrivate(ctx, o, r); private {
		t.Errorf("an internal project reads private (BR-67: only private is private)")
	}
}

func TestGitLabDeleteRefPrefix(t *testing.T) {
	ctx := context.Background()
	f := newGLRepoFake()
	w := newTestGLWriter(t, f)
	o, r := glOwnerRepo(t)
	for _, b := range []string{"gaos/catalog-x", "feature/x", "main", "gaos/fix-../main"} {
		if err := w.deleteRef(ctx, o, r, b); err == nil {
			t.Errorf("deleteRef %q was accepted; only a gaos/fix- branch is deleted", b)
		}
	}
	if err := w.deleteRef(ctx, o, r, "gaos/fix-d1"); err != nil || len(f.deleted) != 1 || f.deleted[0] != "gaos/fix-d1" {
		t.Errorf("deleteRef gaos/fix-d1 answered %v and deleted %v", err, f.deleted)
	}
}

func TestGitLabCIForbiddenGlobs(t *testing.T) {
	for _, p := range []string{".gitlab-ci.yml", "svc/.gitlab-ci.yml", ".gitlab/ci/build.yml", ".github/workflows/x.yml"} {
		if !pathForbidden(nil, p) {
			t.Errorf("%s is not built-in forbidden", p)
		}
	}
	base := AutoFix{AllowedGlobs: []string{"server/**"}, TestGlobs: []string{"**/*_test.go"}}
	for _, g := range []string{".gitlab-ci.yml", "**/.gitlab-ci.yml", ".gitlab/**", "svc/.gitlab/ci.yml"} {
		a := base
		a.AllowedGlobs = []string{"server/**", g}
		if err := validateAutoFix(a, forgeTokens{}); err == nil || !strings.Contains(err.Error(), "GitLab CI configuration") {
			t.Errorf("the allowed glob %q answered %v; want the GitLab CI refusal", g, err)
		}
	}
	a := base
	a.AllowedGlobs = []string{"**"}
	if err := validateAutoFix(a, forgeTokens{}); err != nil {
		t.Errorf("a broad allowed glob ** is refused (%v); the built-in list keeps it off CI files instead", err)
	}
}

func TestGitLabCIIncludes(t *testing.T) {
	locals, refused := glCIIncludes(strings.Join([]string{
		"include:",
		"  - local: /ci/a.yml",
		"  - 'ci/b.yml'",
		"  - project: group/other",
		"    file: x.yml",
		"  - remote: https://example.com/x.yml",
		"  - template: Auto-DevOps.gitlab-ci.yml",
		"  - component: gitlab.example.com/c/x@1",
		"  - local: ci/*.yml",
		"  - local: ci/$ENV.yml",
		"child:",
		"  trigger:",
		"    include:",
		"      - local: ci/child.yml",
		"      - artifact: gen.yml",
		"        job: gen",
		"other:",
		"  trigger:",
		"    include: ci/child2.yml",
		"flow:",
		"  trigger:",
		"    include: {local: x.yml}",
	}, "\n"))
	if strings.Join(locals, ",") != "ci/a.yml,ci/b.yml,ci/child.yml,ci/child2.yml" {
		t.Errorf("the local includes are %v", locals)
	}
	want := map[string]bool{"ci-include-project": true, "ci-include-remote": true, "ci-include-template": true,
		"ci-include-component": true, "ci-include-wildcard": true, "ci-include-variable": true,
		"ci-include-artifact": true, "ci-include-flow": true}
	got := map[string]bool{}
	for _, r := range refused {
		got[r] = true
	}
	for k := range want {
		if !got[k] {
			t.Errorf("the refusals %v miss %s", refused, k)
		}
	}
	if l, r := glCIIncludes("include: 'ci/one.yml'\n"); len(l) != 1 || l[0] != "ci/one.yml" || len(r) != 0 {
		t.Errorf("the string form reads %v %v", l, r)
	}

	// The resolution follows the files, from a custom ci_config_path, and refuses a foreign one.
	ctx := context.Background()
	f := newGLRepoFake()
	f.ciPath = "build/pipeline.yml"
	f.files["p0"]["build/pipeline.yml"] = "include: build/more.yml\n"
	f.files["p0"]["build/more.yml"] = "include:\n  - local: build/last.yml\n"
	f.files["p0"]["build/last.yml"] = "job: {}\n"
	w := newTestGLWriter(t, f)
	o, r := glOwnerRepo(t)
	kind, files, refusals, err := w.ciFiles(ctx, o, r, "p0")
	if err != nil || kind != ciFileKindGitLab || len(files) != 3 || len(refusals) != 0 {
		t.Errorf("the custom CI path resolved %v %d files %v %v; want gitlab-ci, three files, no refusal", kind, len(files), refusals, err)
	}
	f.ciPath = "x.yml@group/other"
	if _, _, refusals, _ := w.ciFiles(ctx, o, r, "p0"); len(refusals) != 1 || refusals[0] != "ci-config-path" {
		t.Errorf("a foreign ci_config_path answered %v; want ci-config-path", refusals)
	}
	f.ciPath = ""
	f.files["p0"][".gitlab-ci.yml"] = "include: c0.yml\n"
	for i := 0; i < 12; i++ {
		f.files["p0"][fmt.Sprintf("c%d.yml", i)] = fmt.Sprintf("include: c%d.yml\n", i+1)
	}
	if _, _, refusals, _ := w.ciFiles(ctx, o, r, "p0"); len(refusals) == 0 || refusals[len(refusals)-1] != "ci-too-many-files" {
		t.Errorf("a chain of more than %d files answered %v; want ci-too-many-files", glCIMaxFiles, refusals)
	}
}

func TestPreconditionsPerForge(t *testing.T) {
	withGitLabHost(t, glTestHost)
	base := AutoFix{AllowedGlobs: []string{"server/**"}, TestGlobs: []string{"**/*_test.go"}}
	gh := "acme/route-api"
	cases := []struct {
		name    string
		targets []string
		auto    []string
		ci, glc bool
		tok     forgeTokens
		want    string
	}{
		{"github ok", []string{gh}, nil, true, false, forgeTokens{GitHub: tokenKindFine}, ""},
		{"no targets is GitHub as before", nil, nil, true, false, forgeTokens{GitHub: tokenKindFine}, ""},
		{"github, no statement", []string{gh}, nil, false, false, forgeTokens{GitHub: tokenKindFine}, "Confirm that the repositories' CI"},
		{"github, no token", []string{gh}, nil, true, false, forgeTokens{GitLab: true}, "GitHub write token"},
		{"gitlab ok", []string{glTestEntry}, nil, false, true, forgeTokens{GitLab: true}, ""},
		{"gitlab, no token", []string{glTestEntry}, nil, false, true, forgeTokens{GitHub: tokenKindFine}, "GitLab write token (GAOS_GITLAB_WRITE_TOKEN_FILE)"},
		{"gitlab, no statement", []string{glTestEntry}, nil, false, false, forgeTokens{GitLab: true}, "Confirm the GitLab CI statement"},
		{"github target, gitlab automation repo, no statement", []string{gh}, []string{glTestEntry}, true, false, forgeTokens{GitHub: tokenKindFine}, "Confirm the GitLab CI statement"},
		{"both forges, both tokens, both statements", []string{gh, glTestEntry}, nil, true, true, forgeTokens{GitHub: tokenKindFine, GitLab: true}, ""},
		{"a target that does not parse", []string{"gitlab.other.example/a/b"}, nil, true, true, forgeTokens{GitHub: tokenKindFine, GitLab: true}, "a path on the configured GitLab host"},
	}
	for _, c := range cases {
		a := base
		a.TargetRepos, a.AutomationRepos, a.CIConfirmed, a.CIConfirmedGitLab = c.targets, c.auto, c.ci, c.glc
		err := autoFixPreconditions(a, c.tok)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused with %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: answered %v; want %q", c.name, err, c.want)
		}
	}
	if got := (forgeTokens{GitHub: tokenKindFine, GitLab: true}).reason(); got != tokenKindFine+"+gitlab" {
		t.Errorf("the token reason is %q", got)
	}
	if got := (forgeTokens{}).reason(); got != "none" {
		t.Errorf("the empty token reason is %q, want none", got)
	}

	// The write token must be its own token, not the review token's value under another file.
	dir := t.TempDir()
	tok := "glpat-" + strings.Repeat("c", 20)
	for _, n := range []string{"review", "write"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(tok+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GAOS_GITLAB_HOST", glTestHost)
	t.Setenv("GAOS_GITLAB_TOKEN_FILE", filepath.Join(dir, "review"))
	t.Setenv("GAOS_GITLAB_WRITE_TOKEN_FILE", filepath.Join(dir, "write"))
	if c := glWriteConfigFromEnv(); c.token != "" || !strings.Contains(c.why, "same token") {
		t.Errorf("the same token in two files configured the writer (%q); want it refused", c.why)
	}
	if err := os.WriteFile(filepath.Join(dir, "write"), []byte("glpat-"+strings.Repeat("d", 20)), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := glWriteConfigFromEnv(); c.token == "" {
		t.Errorf("a distinct write token was refused: %s", c.why)
	}
}
