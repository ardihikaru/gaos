package main

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// withGitLabHost configures a GitLab host for one test (PR 2 reads it from GAOS_GITLAB_HOST).
func withGitLabHost(t *testing.T, host string) {
	t.Helper()
	old := configuredGitLabHost
	configuredGitLabHost = func() string { return host }
	t.Cleanup(func() { configuredGitLabHost = old })
}

// oldGHOwnerRepo is ghOwnerRepo as it was before D-113, kept here to compare against.
func oldGHOwnerRepo(entry string) (string, string, bool) {
	parts := strings.Split(strings.TrimSpace(entry), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// TC-954: for every GitHub entry the old repository regexp accepts, ghOwnerRepo answers what it
// answered before; an entry only the old split accepted is the one deliberate narrowing.
func TestGhOwnerRepoUnchangedForGitHub(t *testing.T) {
	for _, e := range []string{
		"acme/api", "acme-org/sample-service", "a/b", "A/B", "acme_org/repo_x", "acme.org/repo.js",
		"o/r.git", "0/1", "acme/route-api", "acme/route-automation", "loop/laundry-api", "x-y/z_w",
		"Acme/Api", "a1/b2", "org.name/re.po", "--/x", "a/-b", "a./b.", "_/_", "acme/a.b.c",
		"o/" + strings.Repeat("r", 100), strings.Repeat("o", 100) + "/r", " acme/api ", "acme/api\n",
		"a-b-c/d-e-f", "ACME/API", "x/y", "dot/..", "../dot", "a/b-c.d_e",
	} {
		wo, wr, wok := oldGHOwnerRepo(e)
		o, r, ok := ghOwnerRepo(e)
		if o != wo || r != wr || ok != wok {
			t.Errorf("ghOwnerRepo(%q) = %q %q %v, was %q %q %v", e, o, r, ok, wo, wr, wok)
		}
	}
	// The one narrowing: the old split accepted characters the old regexp never did.
	if _, _, ok := ghOwnerRepo("a b/c"); ok {
		t.Error(`ghOwnerRepo("a b/c") must now be refused (repo-refused), as repoOK refuses it`)
	}
}

// TC-955: the grammar of an entry, GitHub and GitLab.
func TestParseRepo(t *testing.T) {
	// No GitLab host: a GitLab-shaped entry does not parse, a GitHub one does.
	if ref, ok := parseRepo("acme/api"); !ok || ref.Forge != forgeGitHub || ref.Path != "acme/api" {
		t.Errorf("acme/api parsed as %+v %v", ref, ok)
	}
	if _, ok := parseRepo("gitlab.example.com/group/project"); ok {
		t.Error("a GitLab entry must not parse while no GitLab host is configured")
	}
	withGitLabHost(t, "gitlab.example.com")
	long := "gitlab.example.com/" + strings.Repeat("a", 90) + "/" + strings.Repeat("b", 90) + "/cc"
	for entry, want := range map[string]string{
		"acme/api":                                             forgeGitHub,
		"gitlab.example.com/group/project":                     forgeGitLab,
		"GitLab.Example.com/group/sub/project":                 forgeGitLab,
		"gitlab.example.com/a/b/c/d/e/f":                       forgeGitLab,
		"gitlab.example.com/project":                           "", // one segment: not a project path
		"gitlab.example.com/group/../project":                  "",
		"gitlab.example.com/group/./project":                   "",
		"gitlab.example.com/-group/project":                    "",
		"gitlab.example.com/group/pro ject":                    "",
		"gitlab.example.com:8443/group/project":                "", // a host with a port
		"other.example.com/group/project":                      "", // not the configured host
		"gitlab.example.com/" + strings.Repeat("a/", 21) + "z": "", // more than 20 segments
		long:    "", // over 200 characters
		"a b/c": "", // the narrowed GitHub entry
	} {
		ref, ok := parseRepo(entry)
		switch {
		case want == "" && ok:
			t.Errorf("%q must be refused, parsed as %+v", entry, ref)
		case want != "" && (!ok || ref.Forge != want):
			t.Errorf("%q parsed as %+v %v, want forge %s", entry, ref, ok, want)
		}
	}
	if len(long) <= gitLabEntryMax {
		t.Fatalf("the long entry is %d characters; the case needs more than %d", len(long), gitLabEntryMax)
	}
}

// TC-956: every key built as owner+"/"+repo round-trips for a nested GitLab path.
func TestKeysRoundTripNestedRepo(t *testing.T) {
	withGitLabHost(t, "gitlab.example.com")
	entry := "gitlab.example.com/a/b/c"
	owner, repo, ok := ghOwnerRepo(entry)
	if !ok || owner != "gitlab.example.com/a/b" || repo != "c" || owner+"/"+repo != entry {
		t.Fatalf("ghOwnerRepo(%q) = %q %q %v", entry, owner, repo, ok)
	}
	ev := PREvent{Org: owner, Repo: repo, PRNumber: 7}
	o, r, n, ok := prKeyParts(ev.Key(prJobReviewer))
	if !ok || o != owner || r != repo || n != 7 {
		t.Errorf("prKeyParts(%q) = %q %q %d %v", ev.Key(prJobReviewer), o, r, n, ok)
	}
	if o, r, n, ok := parsePRRef(entry + "#7"); !ok || o+"/"+r != entry || n != 7 {
		t.Errorf("parsePRRef = %q %q %d %v", o, r, n, ok)
	}
	if k := pullRequestKey("p-1", entry, 7); k != "p-1/"+entry+"#7" {
		t.Errorf("pullRequestKey = %q", k)
	}
	if k := reviewDefectKey("p-1", owner, repo, 7); k != "p-1/review:"+entry+"#7" {
		t.Errorf("reviewDefectKey = %q", k)
	}
	if !repoOK(entry) || !validTargetRepos([]string{entry, "acme/api"}) {
		t.Error("a GitLab entry on the configured host must be a valid target repository")
	}
}

// TC-957: a pull request's page is built and read back on both forges, and nothing else is read.
func TestPRURLRoundTrip(t *testing.T) {
	if u := prWebURL("acme/api", 7); u != "https://github.com/acme/api/pull/7" {
		t.Errorf("prWebURL GitHub = %q", u)
	}
	if e, n, ok := parsePRURL("https://github.com/acme/api/pull/7"); !ok || e != "acme/api" || n != 7 {
		t.Errorf("parsePRURL GitHub = %q %d %v", e, n, ok)
	}
	if _, _, ok := parsePRURL("https://gitlab.example.com/a/b/-/merge_requests/3"); ok {
		t.Error("a GitLab page must not parse while no GitLab host is configured")
	}
	if u := prPageURL("loop/ŵŵ", 2); u != "https://github.com/loop/ŵŵ/pull/2" {
		t.Errorf("prPageURL must keep today's GitHub address for any non-GitLab entry, got %q", u)
	}
	withGitLabHost(t, "gitlab.example.com")
	entry := "gitlab.example.com/a/b"
	u := prWebURL(entry, 3)
	if u != "https://gitlab.example.com/a/b/-/merge_requests/3" || prPageURL(entry, 3) != u {
		t.Fatalf("prWebURL GitLab = %q", u)
	}
	if e, n, ok := parsePRURL(u); !ok || e != entry || n != 3 {
		t.Errorf("parsePRURL GitLab = %q %d %v", e, n, ok)
	}
	if got := prURLsIn("see " + u + " and https://github.com/acme/api/pull/7."); len(got) != 2 {
		t.Errorf("prURLsIn found %v, want both links", got)
	}
	for _, bad := range []string{
		"http://gitlab.example.com/a/b/-/merge_requests/3", "https://u@gitlab.example.com/a/b/-/merge_requests/3",
		"https://gitlab.example.com/a/b/-/merge_requests/3?x=1", "https://gitlab.example.com/a/b/-/issues/3",
		"https://gitlab.example.com/a/-/merge_requests/3", "https://gitlab.example.com/a/b/-/merge_requests/0",
		"https://other.example.com/a/b/-/merge_requests/3",
	} {
		if _, _, ok := parsePRURL(bad); ok {
			t.Errorf("%q must be refused", bad)
		}
	}
}

// TC-958: with GitHub alone configured, every per-repo gate answers what its nil check answered,
// and a repository whose forge has no client is skipped.
func TestNoTokenPathsStillSkip(t *testing.T) {
	ctx := context.Background()
	gh := &ghClient{token: "ghp_" + strings.Repeat("a", 30)}
	ghw := &ghWriter{}
	on, off, writeOnly := newForges(gh, nil), newForges(nil, nil), newForges(nil, ghw)
	if off != nil {
		t.Fatal("newForges with no client must be a literal nil")
	}
	for _, c := range []struct {
		name        string
		holder      any
		entry       string
		read, write bool
	}{
		{"no client", nil, "acme/api", false, false},
		{"review token", on, "acme/api", true, false},
		{"write token only", writeOnly, "acme/api", true, true},
		{"an entry the regexp refuses", on, "a b/c", true, false},
	} {
		if got := forgeHas(c.holder, c.entry); got != c.read {
			t.Errorf("%s: forgeHas = %v, want %v", c.name, got, c.read)
		}
		if got := forgeHasWrite(c.holder, c.entry); got != c.write {
			t.Errorf("%s: forgeHasWrite = %v, want %v", c.name, got, c.write)
		}
	}
	// A GitLab entry on a GitHub-only router has no forge: skipped, and a call answers errNoForge.
	withGitLabHost(t, "gitlab.example.com")
	if forgeHas(on, "gitlab.example.com/a/b") || forgeHasWrite(writeOnly, "gitlab.example.com/a/b") {
		t.Error("a GitLab entry must be skipped while GitLab has no client")
	}
	if _, err := on.pullRequest(ctx, "gitlab.example.com/a", "b", 1); err != errNoForge {
		t.Errorf("a GitLab call on a GitHub-only router answered %v, want errNoForge", err)
	}
	// The flow's gates: no client, no read.
	var f *prFlow = &prFlow{}
	if _, _, err := f.prepare(ctx, "acme", "api", 1); err != errGitHubOff {
		t.Errorf("prepare with no client answered %v, want errGitHubOff", err)
	}
	if _, _, why := reviewFileContext(ctx, nil, nil, "acme", "api", 1, ghPR{}); why != "; no GitHub reader" {
		t.Errorf("the review context with no reader answered %q, want the no-reader skip", why)
	}
	var none *forges
	if _, _, why := reviewFileContext(ctx, none, on, "acme", "api", 1, ghPR{}); why != "; no GitHub reader" {
		t.Errorf("the review context with a nil router answered %q, want the no-reader skip", why)
	}
}

type valueFake struct{}

func (valueFake) pullRequest(context.Context, string, string, int) (ghPR, error) { return ghPR{}, nil }
func (valueFake) pullFiles(context.Context, string, string, int) ([]ghFile, error) {
	return nil, nil
}

// TC-959: forgeHas never panics and reads a typed nil router as absent.
func TestForgeHasTypedNil(t *testing.T) {
	var nilRouter *forges
	var src prSource = nilRouter // a typed nil in an interface
	if forgeHas(src, "acme/api") || forgeHasWrite(nilRouter, "acme/api") {
		t.Error("a nil *forges in an interface must be absent")
	}
	if !forgeHas(valueFake{}, "acme/api") {
		t.Error("a fake passed by value must read as present")
	}
	if !forgeHas(&valueFake{}, "acme/api") {
		t.Error("a fake passed by pointer must read as present")
	}
	var none prSource
	if forgeHas(none, "acme/api") {
		t.Error("a nil interface must be absent")
	}
}

// goFiles parses the package's non-test files.
func goFiles(t *testing.T) map[string]*ast.File {
	t.Helper()
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fs := token.NewFileSet()
	out := map[string]*ast.File{}
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fs, p, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		out[p] = f
	}
	return out
}

// TC-960: no new holder of a concrete forge client: the router is the only way in.
func TestNoNewConcreteForgeHolder(t *testing.T) {
	allowedFile := func(p string) bool {
		return strings.HasPrefix(p, "github") || strings.HasPrefix(p, "gitlab") || p == "forge.go"
	}
	allowedField := map[string]bool{"defectFixer.gh": true, "fixPRPoller.fg": true}
	for p, f := range goFiles(t) {
		if allowedFile(p) {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				return true
			}
			for _, fld := range st.Fields.List {
				star, ok := fld.Type.(*ast.StarExpr)
				if !ok {
					continue
				}
				id, ok := star.X.(*ast.Ident)
				if !ok || (id.Name != "ghClient" && id.Name != "ghWriter" && id.Name != "forges") {
					continue
				}
				for _, name := range fld.Names {
					if key := ts.Name.Name + "." + name.Name; !allowedField[key] {
						t.Errorf("%s: field %s is a concrete *%s; hold a forge interface instead (D-113)", p, key, id.Name)
					}
				}
			}
			return true
		})
	}
}

// TC-961: the git-object primitives are called only by the GitHub write and the revision write, and
// createCommit also by a repository card's pull request.
func TestPrimitivesOnlyInRevision(t *testing.T) {
	prims := map[string]bool{"createBlob": true, "createTree": true, "createCommit": true, "createRef": true, "createCatalogRef": true}
	for p, f := range goFiles(t) {
		if p == "githubwrite.go" || p == "prrevision.go" {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			// A repository card's pull request makes its commit on the pinned one, before any branch (D-155).
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && prims[sel.Sel.Name] && !(p == "githubissuepr.go" && sel.Sel.Name == "createCommit") {
				t.Errorf("%s calls %s: write through commitFiles (D-115)", p, sel.Sel.Name)
			}
			return true
		})
	}
}

// TC-1389 (D-156, BR-82): a pull request is merged by a policy card's own client and by mergePull, nothing else.
func TestOnlyTwoPlacesMerge(t *testing.T) {
	calls := 0
	for p, f := range goFiles(t) {
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && strings.Contains(lit.Value, "pulls/%d/merge") && p != "githubissuepr.go" && p != "policysync_git.go" {
				t.Errorf("%s names GitHub's merge call", p)
			}
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "mergePull" {
				if calls++; p != "repository_pr_watch.go" {
					t.Errorf("%s calls mergePull; only a click on Merge may (sendMerge)", p)
				}
			}
			return true
		})
	}
	if calls != 1 {
		t.Errorf("mergePull is called in %d places", calls)
	}
}

// TC-962: the fixer writes and reads through fw and rd, and falls back to its GitHub writer.
func TestDefectFixerFallsBackToGh(t *testing.T) {
	if (&defectFixer{}).writer() != nil || (&defectFixer{}).reader() != nil {
		t.Error("a fixer with no client must have no writer and no reader")
	}
	w := &ghWriter{}
	p := &defectFixer{gh: w}
	if got, ok := p.writer().(*ghWriter); !ok || got != w {
		t.Errorf("the writer falls back to gh, got %T", p.writer())
	}
	if got, ok := p.reader().(*forges); !ok || got.ghw != w || got.gh != nil {
		t.Errorf("the reader falls back to gh's reads, got %#v", p.reader())
	}
	fw := newForges(nil, w)
	p.fw, p.rd = fw, fw
	if p.writer() != forgeWriter(fw) || p.reader() != forgeReader(fw) {
		t.Error("set fw and rd must win over the fallback")
	}
}
