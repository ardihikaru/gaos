package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

var fakeAt = checkoutPlace{Vendor: "claude-ardi", Workspace: "gaos-t-p-task-1", Commit: fakePinned}

func prepared(t *testing.T, g *fakeIssueGH, w checkoutReader) (repositoryChange, error) {
	t.Helper()
	return prepareRepositoryChange(t.Context(), w, g.writer(t), fakeAt, "o/r", "develop")
}

func changeText(c repositoryChange) string {
	var out []string
	for _, f := range c.Files {
		out = append(out, f.Kind+" "+f.Path)
	}
	return strings.Join(out, ", ")
}

// TC-1364.
func TestTheChangeIsWhatDiffersFromThePinnedCommit(t *testing.T) {
	base := map[string]string{"keep.go": "k", "edit.go": "a\nb\n", "gone.go": "g", "run.sh": "echo\n", "tracked.log": "t", "same.log": "s"}
	g := newFakeIssueGH(base)
	g.trees[fakePinned]["link"] = ghTreeNode{"120000", "blob", "1111", 4}
	g.trees[fakePinned]["sub"] = ghTreeNode{"160000", "commit", "2222", 0}
	w := g.checkout()
	w.put("edit.go", "a\nB\n")
	w.put("new/n.go", "package n\n")
	delete(w.files, "gone.go")
	run := w.files["run.sh"]
	run.Mode = "100755"
	w.files["run.sh"] = run
	w.put("tracked.log", "t2") // tracked although an ignore rule names it
	w.hidden["tracked.log"], w.hidden["same.log"] = true, true
	w.ignored = []string{"node_modules/", "same.log", "tracked.log"}
	c, err := prepared(t, g, w)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := changeText(c), "changed edit.go, deleted gone.go, new new/n.go, changed run.sh, changed tracked.log"; got != want {
		t.Fatalf("the change is %q, want %q; a wrong list is a wrong pull request", got, want)
	}
	if !c.Sendable() || c.Digest == "" || c.Default != "main" || c.Files[0].Text != "a\nB\n" || c.Files[3].Mode != "100755" {
		t.Fatalf("a plain change is not ready to send: %+v", c)
	}
	if strings.Join(c.Ignored, " ") != "node_modules/" || c.IgnoredCount != 1 {
		t.Fatalf("ignored = %d %v; only node_modules/ is left out", c.IgnoredCount, c.Ignored)
	}
	again, _ := prepared(t, g, w)
	w.put("new/n.go", "package m\n")
	other, _ := prepared(t, g, w)
	if again.Digest != c.Digest || other.Digest == c.Digest {
		t.Fatal("the digest does not name exactly the files that were shown")
	}

	if c, err := prepared(t, g, g.checkout()); err != nil || len(c.Files) != 0 || c.Sendable() {
		t.Fatalf("an untouched checkout gives %q, %v; want no change", changeText(c), err)
	}

	// Content that changed between the list and the read.
	w = g.checkout()
	w.put("edit.go", "x")
	w.onRead = func(_ []string, content bool) {
		if content {
			f := w.files["edit.go"]
			f.Content = []byte("y")
			w.files["edit.go"] = f
		}
	}
	if _, err := prepared(t, g, w); err == nil {
		t.Fatal("content that does not match the listed hash was accepted")
	}

	// A list GitHub cut short must never read as "the other files are new" or "there is no CI".
	g.cut = true
	if _, err := prepared(t, g, w); !errors.Is(err, errTreeTooLarge) {
		t.Fatalf("a truncated tree gives %v, want too many files", err)
	}
	g.cut = false
	w = g.checkout()
	for i := range changeMaxAsked + 1 {
		g.put(fakePinned, fmt.Sprintf("many/%d", i), "100644", "x")
	}
	if _, err := prepared(t, g, w); !errors.Is(err, errTreeTooLarge) {
		t.Fatalf("%d missing paths give %v, want too many files", changeMaxAsked+1, err)
	}
	w = g.checkout()
	w.files["sub"] = checkoutFile{Path: "sub", Mode: "other"}
	if c, err := prepared(t, g, w); err != nil || c.Sendable() || changeText(c) != "changed sub" {
		t.Fatalf("a filled submodule folder gives %q, %v; want it refused", changeText(c), err)
	}
}

// TC-1364: the call to ai-manager itself, with an answer over the 1 MiB the other calls allow.
func TestReadingACheckoutThroughAIManager(t *testing.T) {
	status, body := 200, ""
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Grant   string
			Content bool
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if r.Method != "POST" || r.URL.Path != "/admin/workspaces/"+fakeAt.Workspace+"/checkout" || r.URL.Query().Get("provider") != "claude-ardi" ||
			len(in.Grant) != 64 || strings.Contains(r.URL.String(), in.Grant) || r.Header.Get("Authorization") != "Bearer key" {
			t.Errorf("the checkout request is %s %s", r.Method, r.URL)
		}
		rw.WriteHeader(status)
		_, _ = rw.Write([]byte(body))
	}))
	defer srv.Close()
	ad := &AIMAdapter{Client: &AIMClient{Base: srv.URL, Creds: AIMCredentials{AdminKey: "key"}, HTTP: srv.Client(), Switch: switchedOnFlag()}}
	body = `{"files":[{"path":"a","mode":"100644","sha":"s","size":1,"content":"` + strings.Repeat("QUFB", 500000) + `"}]}`
	if got, err := ad.readCheckout(t.Context(), fakeAt, nil, false); err != nil || len(got.Files) != 1 || len(got.Files[0].Content) != 1500000 {
		t.Fatalf("a 2 MB answer was not read whole: %d files, %v", len(got.Files), err)
	}
	for _, c := range []struct {
		status int
		body   string
		want   string
	}{
		{409, `{"code":"no-checkout"}`, "gone"}, {403, `{"code":"bad-grant"}`, "key"}, {413, `{"code":"too-large"}`, "too many"},
		{504, `{"code":"timeout"}`, "too long"}, {404, `404 page not found`, "does not support"}, {502, `x`, "did not answer"}, {200, `x`, "could not be read"},
	} {
		status, body = c.status, c.body
		_, err := ad.readCheckout(t.Context(), fakeAt, nil, false)
		var e *repoPRError
		if !errors.As(err, &e) || e.Code != "worker-unread" || !strings.Contains(e.Text, c.want) {
			t.Errorf("%d %s gives %+v, want a sentence with %q", c.status, c.body, err, c.want)
		}
	}
}

// TC-1365.
func TestAnUnsafeChangeIsRefusedWhole(t *testing.T) {
	seed := map[string]string{"ok.go": "x\n", "old.yml": "password: hunter2hunter2\n"}
	// whole prepares a change of ok.go plus what the case does.
	whole := func(t *testing.T, change func(*fakeIssueGH, *fakeCheckout)) repositoryChange {
		t.Helper()
		g := newFakeIssueGH(seed)
		w := g.checkout()
		w.put("ok.go", "y\n")
		change(g, w)
		c, err := prepared(t, g, w)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := whole(t, func(*fakeIssueGH, *fakeCheckout) {}); !c.Sendable() {
		t.Fatalf("the control is refused: %+v", c)
	}
	refusedFile := func(c repositoryChange, p string) bool {
		for _, f := range c.Files {
			if f.Path == p {
				return f.Refused != "" && f.Text == "" && !c.Sendable()
			}
		}
		return false
	}

	paths := []string{".github/x", "CODEOWNERS", ".gitlab-ci.yml", ".gitlab/x", "Jenkinsfile", "Jenkinsfile.prod", ".circleci/config", "azure-pipelines-x.yml",
		"bitbucket-pipelines.yml", ".drone.yml", ".travis.yml", ".buildkite/x", ".woodpecker.yml", ".woodpecker/x", "appveyor.yml", "cloudbuild.yaml",
		"CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", "GEMINI.md", ".claude/x", ".mcp.json", ".cursor/x", ".cursorrules", ".windsurfrules", ".gemini/x",
		".codex/x", ".agents/x", ".clinerules", ".clinerules/x", ".roo/x", ".gitattributes", ".vscode/x", ".devcontainer/x", ".husky/x", ".githooks/x",
		".idea/x", ".envrc", ".pre-commit-config.yaml", ".gitmodules", ".env", ".env.local", "server.pem", "id_rsa", "a b.go", "a\\b.go"}
	for _, p := range paths {
		for _, name := range []string{p, "deep/er/" + strings.ToUpper(p)} {
			c := whole(t, func(_ *fakeIssueGH, w *fakeCheckout) { w.put(name, "x\n") })
			if !refusedFile(c, name) {
				t.Errorf("a new %s is not refused", name)
			}
			if why, _ := refusedPath(name); why == "" {
				t.Errorf("%s has no reason, so deleting it would pass", name)
			}
		}
	}
	c := whole(t, func(g *fakeIssueGH, w *fakeCheckout) { g.put(fakePinned, "CODEOWNERS", "100644", "* @a\n") })
	if !refusedFile(c, "CODEOWNERS") || changeText(c) != "deleted CODEOWNERS, changed ok.go" {
		t.Errorf("deleting CODEOWNERS is not refused: %s", changeText(c))
	}
	for _, p := range []string{"github/x", "claude/x.go", "docs/codeowners.md", "pkg/env.go", "jenkins/file.go"} {
		if why, _ := refusedPath(p); why != "" {
			t.Errorf("%s is refused: %s", p, why)
		}
	}
	const pat = "ghp_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	if why, hide := refusedPath("x/" + pat); why == "" || !hide || strings.Contains(why, pat) {
		t.Errorf("a token as a file name is %q, hidden %v", why, hide)
	}

	for name, change := range map[string]func(*fakeCheckout){
		"symlink": func(w *fakeCheckout) { w.files["f"] = checkoutFile{Path: "f", Mode: "120000", SHA: "1"} },
		"special": func(w *fakeCheckout) { w.files["f"] = checkoutFile{Path: "f", Mode: "other"} },
		"large":   func(w *fakeCheckout) { w.put("f", strings.Repeat("x\n", changeMaxFile/2)+"x") },
		"binary":  func(w *fakeCheckout) { w.put("f", "\xff\xfe") },
	} {
		if c := whole(t, func(_ *fakeIssueGH, w *fakeCheckout) { change(w) }); !refusedFile(c, "f") {
			t.Errorf("%s is not refused: %+v", name, c.Files)
		}
	}
	if c := whole(t, func(_ *fakeIssueGH, w *fakeCheckout) {
		for i := range changeMaxFiles {
			w.put(fmt.Sprintf("n%d", i), "x")
		}
	}); c.Refused == "" || len(c.Files) != changeMaxFiles || c.More != 1 || c.Sendable() {
		t.Errorf("51 files: refused %q, %d shown, %d more", c.Refused, len(c.Files), c.More)
	}
	if c := whole(t, func(_ *fakeIssueGH, w *fakeCheckout) {
		for i := range 5 {
			w.put(fmt.Sprintf("n%d", i), strings.Repeat("x\n", 110<<10))
		}
	}); c.Refused == "" || c.Sendable() {
		t.Error("more than 1 MiB together is not refused")
	}

	// The secret rule: file, line, refused.
	for _, x := range []struct {
		file, line string
		refuse     bool
	}{
		{"a.go", "token = getToken()", false}, {"a.go", "AccessToken: accessToken,", false}, {"a.go", `Password: "secret",`, false},
		{"a.go", `apiKey := "abcdefghijkl9"`, true}, {"a.json", `"token": "abcdefghijkl9"`, true}, {"a.ts", "const secret = `abcdefghijkl9`", true},
		{"a.go", `password := "correct horse"`, true}, {"a.xml", "<password>hunter22</password>", true},
		{"a.go", "x := `" + pat + "`", true}, {"a.go", "// github_pat_11AAAAAAA0aaaaaaaaaaaa_AAAAAAAAAAAAAAAAAAAAAAAAAAAA", true},
		{"a.go", "-----BEGIN RSA PRIVATE KEY-----", true}, {"a.go", "u := \"https://ci:s3cr3tpass@git.example.com\"", true},
		{"a.yml", "db_password: hunter2hunter2", true}, {"a.go", "db_password: hunter2hunter2", false},
		{"a.go", "x\u202ey", true}, {"a.go", "x\U000E0041y", true}, {"a.go", "x\u2063y", true}, {"a.go", "é 漢字 emoji 🙂", false},
	} {
		c := whole(t, func(_ *fakeIssueGH, w *fakeCheckout) { w.put(x.file, "first\n"+x.line+"\n") })
		if refusedFile(c, x.file) != x.refuse {
			t.Errorf("%s with %q: refused %v, want %v", x.file, x.line, !x.refuse, x.refuse)
		}
		for _, f := range c.Files {
			if f.Refused != "" && (!strings.Contains(f.Refused, "Line 2") || strings.Contains(f.Refused, x.line)) {
				t.Errorf("the reason %q must give the line's number and never its text", f.Refused)
			}
		}
	}
	if c := whole(t, func(_ *fakeIssueGH, w *fakeCheckout) { w.put("old.yml", "password: hunter2hunter2\nport: 1\n") }); !c.Sendable() {
		t.Error("a secret line that was already on the branch refuses the change")
	}

	// CI, at each of the three commits.
	for name, place := range map[string]func(g *fakeIssueGH, w *fakeCheckout, p string){
		"pinned": func(g *fakeIssueGH, w *fakeCheckout, p string) {
			g.put(fakePinned, p, "100644", "x")
			w.put(p, "x")
			g.refs["develop"] = fakeHead
		},
		"default": func(g *fakeIssueGH, _ *fakeCheckout, p string) { g.put(fakeHead, p, "100644", "x") },
		"source": func(g *fakeIssueGH, _ *fakeCheckout, p string) {
			g.trees["cccc"] = map[string]ghTreeNode{}
			g.put("cccc", p, "100644", "x")
			g.refs["develop"] = "cccc"
		},
	} {
		for _, p := range []string{".github/workflows/ci.yml", ".github/workflows/ci.yaml", ".github/actions/a/action.yml", "Jenkinsfile", ".gitlab-ci.yml", ".circleci/config.yml", "build/cloudbuild.yaml"} {
			c := whole(t, func(g *fakeIssueGH, w *fakeCheckout) { place(g, w, p) })
			if c.Sendable() || !strings.Contains(c.Refused, p) {
				t.Errorf("%s at the %s commit: %q", p, name, c.Refused)
			}
		}
	}
	if c := whole(t, func(g *fakeIssueGH, _ *fakeCheckout) { g.put(fakeHead, ".github/workflows/.gitkeep", "100644", "") }); !c.Sendable() {
		t.Errorf("an empty workflows folder refuses: %s", c.Refused)
	}
	if c := whole(t, func(g *fakeIssueGH, _ *fakeCheckout) { g.private = false }); c.Sendable() || c.Refused == "" {
		t.Error("a public repository is not refused")
	}
	if c := whole(t, func(g *fakeIssueGH, _ *fakeCheckout) { delete(g.refs, "develop") }); c.Sendable() || c.Refused == "" {
		t.Error("a source branch that is gone is not refused")
	}
	for _, call := range []string{"GET ", "GET git/ref/heads/develop", "GET git/ref/heads/main", "GET git/trees/" + fakeHead} {
		g := newFakeIssueGH(seed)
		w := g.checkout()
		w.put("ok.go", "y\n")
		g.fail[call] = 500
		if c, err := prepared(t, g, w); err == nil {
			t.Errorf("%q could not be read and the change is sendable %v; no answer is not \"no CI\"", call, c.Sendable())
		}
	}
}
