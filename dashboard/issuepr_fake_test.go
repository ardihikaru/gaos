package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeIssueGH is a GitHub with one repository, o/r, for the pull request of a repository card. Trees
// and blobs are real: a hash names its content, as on GitHub.
type fakeIssueGH struct {
	mu      sync.Mutex
	blobs   map[string]string
	trees   map[string]map[string]ghTreeNode // a commit's or a tree's sha
	refs    map[string]string
	pulls   []ghPR
	asked   map[int][]string
	private bool
	def     string
	calls   []string
	bodies  map[string]map[string]any
	// fail answers a call ("METHOD path-suffix") with a status; lose does the work and drops the answer.
	fail  map[string]int
	lose  map[string]bool
	linkR string // createLinkedBranch: "" works, "refuse", "null"
	bend  bool   // the stored tree differs from what was sent
	on    func(call string)
	cut   bool // trees answer truncated
	// D-156: the reviews a pull request has, and what a merge does ("" merges).
	reviews []ghReviewRead
	labels  map[int][]string
}

const (
	fakePinned = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	fakeHead   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func newFakeIssueGH(files map[string]string) *fakeIssueGH {
	g := &fakeIssueGH{blobs: map[string]string{}, trees: map[string]map[string]ghTreeNode{}, asked: map[int][]string{}, private: true, def: "main",
		refs: map[string]string{"main": fakeHead, "develop": fakePinned}, bodies: map[string]map[string]any{}, fail: map[string]int{}, lose: map[string]bool{}}
	g.trees[fakePinned], g.trees[fakeHead] = map[string]ghTreeNode{}, map[string]ghTreeNode{}
	for p, text := range files {
		g.put(fakePinned, p, "100644", text)
	}
	return g
}

func (g *fakeIssueGH) put(commit, p, mode, text string) {
	sha := gitBlobSHA([]byte(text))
	g.blobs[sha] = text
	g.trees[commit][p] = ghTreeNode{mode, "blob", sha, int64(len(text))}
}

func (g *fakeIssueGH) writer(t *testing.T) *issuePRWriter {
	t.Helper()
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	return &issuePRWriter{newGHWriter(ghConfig{base: srv.URL, token: "fake"})}
}

func (g *fakeIssueGH) count(prefix string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, c := range g.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// writes are the calls that change something, in order.
func (g *fakeIssueGH) writes() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []string
	for _, c := range g.calls {
		if !strings.HasPrefix(c, "GET ") {
			out = append(out, strings.TrimPrefix(c, "POST "))
		}
	}
	return strings.Join(out, " ")
}

func (g *fakeIssueGH) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	path := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/repos/o/r"), "/")
	call := r.Method + " " + path
	if g.on != nil {
		g.on(call)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, call)
	var in map[string]any
	_ = json.Unmarshal(raw, &in)
	g.bodies[call] = in
	if code := g.fail[call]; code != 0 {
		fakeJSON(w, code, map[string]string{"message": "secret text of GitHub"})
		return
	}
	status, out := g.answer(r.Method, path, r.URL.Query(), in)
	if g.lose[call] {
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			c.Close()
		}
		return
	}
	fakeJSON(w, status, out)
}

func (g *fakeIssueGH) answer(method, path string, q url.Values, in map[string]any) (int, any) {
	str := func(k string) string { s, _ := in[k].(string); return s }
	id := path[strings.LastIndex(path, "/")+1:]
	switch {
	case method == "GET" && path == "user":
		return 200, map[string]any{"login": "octo-writer"}
	case method == "GET" && path == "":
		return 200, map[string]any{"default_branch": g.def, "private": g.private, "node_id": "R_1"}
	case method == "GET" && strings.HasPrefix(path, "git/trees/"):
		t, ok := g.trees[id]
		if !ok {
			return 404, nil
		}
		list := []map[string]any{{"path": "a-folder", "mode": "040000", "type": "tree", "sha": "x"}}
		for p, n := range t {
			list = append(list, map[string]any{"path": p, "mode": n.Mode, "type": n.Type, "sha": n.SHA, "size": n.Size})
		}
		return 200, map[string]any{"tree": list, "truncated": g.cut}
	case method == "GET" && strings.HasPrefix(path, "git/blobs/"):
		b, ok := g.blobs[id]
		if !ok {
			return 404, nil
		}
		return 200, map[string]any{"encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(b))}
	case method == "GET" && strings.HasPrefix(path, "git/ref/heads/"):
		sha, ok := g.refs[strings.TrimPrefix(path, "git/ref/heads/")]
		if !ok {
			return 404, nil
		}
		return 200, map[string]any{"object": map[string]any{"sha": sha}}
	case method == "GET" && strings.HasPrefix(path, "git/commits/"):
		return 200, map[string]any{"message": "m", "tree": map[string]any{"sha": id}}
	case method == "GET" && strings.HasPrefix(path, "issues/"):
		return 200, map[string]any{"number": 7, "node_id": "I_7"}
	case method == "GET" && path == "pulls":
		var out []ghPR
		for _, p := range g.pulls {
			if "o:"+p.Head.Ref == q.Get("head") {
				out = append(out, p)
			}
		}
		return 200, out
	case method == "GET" && strings.HasSuffix(path, "/reviews"):
		return 200, g.reviews
	case method == "GET" && strings.HasPrefix(path, "labels/"):
		return 200, map[string]any{"name": id}
	case method == "POST" && strings.HasSuffix(path, "/labels"):
		n := atoiDefault(strings.Split(path, "/")[1], 0)
		if g.labels == nil {
			g.labels = map[int][]string{}
		}
		for _, x := range in["labels"].([]any) {
			g.labels[n] = append(g.labels[n], x.(string))
		}
		return 200, []any{}
	case method == "PUT" && strings.HasSuffix(path, "/merge"):
		for i := range g.pulls {
			if p := &g.pulls[i]; itoa(p.Number) == strings.Split(path, "/")[1] {
				switch {
				case p.Merged:
					return 405, nil
				case str("sha") != p.Head.SHA:
					return 409, nil
				}
				p.Merged, p.State, p.MergeCommitSHA, p.MergedBy.Login = true, "closed", fakeHead, "octo-writer"
				return 200, map[string]any{"merged": true, "sha": fakeHead}
			}
		}
		return 404, nil
	case method == "GET" && strings.HasPrefix(path, "pulls/"):
		for _, p := range g.pulls {
			if itoa(p.Number) == id {
				return 200, p
			}
		}
		return 404, nil
	case path == "git/trees":
		t := map[string]ghTreeNode{}
		for p, n := range g.trees[str("base_tree")] {
			t[p] = n
		}
		items, _ := in["tree"].([]any)
		for _, x := range items {
			it := x.(map[string]any)
			p := it["path"].(string)
			if text, ok := it["content"].(string); ok {
				if g.bend {
					text += "bent"
				}
				sha := gitBlobSHA([]byte(text))
				g.blobs[sha] = text
				t[p] = ghTreeNode{it["mode"].(string), "blob", sha, int64(len(text))}
			} else {
				delete(t, p)
			}
		}
		var names []string
		for p, n := range t {
			names = append(names, p+n.Mode+n.SHA)
		}
		sort.Strings(names)
		sha := gitBlobSHA([]byte(strings.Join(names, "\n")))
		g.trees[sha] = t
		return 201, map[string]any{"sha": sha}
	case path == "git/commits":
		sha := gitBlobSHA([]byte(str("tree") + str("message")))
		g.trees[sha] = g.trees[str("tree")]
		return 201, map[string]any{"sha": sha}
	case path == "graphql":
		v := in["variables"].(map[string]any)
		name := v["name"].(string)
		if g.linkR == "refuse" {
			return 200, map[string]any{"errors": []any{map[string]any{"type": "FORBIDDEN"}}, "data": nil}
		}
		if _, there := g.refs[name]; there || g.linkR == "null" {
			return 200, map[string]any{"data": map[string]any{"createLinkedBranch": map[string]any{"linkedBranch": nil}}}
		}
		g.refs[name] = v["oid"].(string)
		return 200, map[string]any{"data": map[string]any{"createLinkedBranch": map[string]any{"linkedBranch": map[string]any{"id": "LB"}}}}
	case path == "git/refs":
		name := strings.TrimPrefix(str("ref"), "refs/heads/")
		if _, there := g.refs[name]; there {
			return 422, nil
		}
		g.refs[name] = str("sha")
		return 201, map[string]any{}
	case path == "pulls":
		var p ghPR
		p.Number, p.State, p.Title, p.Body = 100+len(g.pulls), "open", str("title"), str("body")
		p.Head.Ref, p.Base.Ref, p.User.Login = str("head"), str("base"), "octo-writer"
		p.Head.SHA = g.refs[p.Head.Ref]
		can := true
		p.Head.Repo.FullName, p.Base.Repo.FullName, p.Mergeable, p.MergeableState = "o/r", "o/r", &can, "clean"
		g.pulls = append(g.pulls, p)
		return 201, map[string]any{"number": p.Number}
	case strings.HasSuffix(path, "/requested_reviewers"):
		n := atoiDefault(strings.Split(path, "/")[1], 0)
		who, _ := in["reviewers"].([]any)
		var list []map[string]any
		for _, x := range who {
			g.asked[n] = append(g.asked[n], x.(string))
			list = append(list, map[string]any{"login": x})
		}
		return 201, map[string]any{"requested_reviewers": list}
	}
	return 500, map[string]any{"message": "the fake has no " + method + " " + path}
}

// fakeCheckout is the worker's side: the files of a checkout.
type fakeCheckout struct {
	mu      sync.Mutex
	files   map[string]checkoutFile // Content is what is on disk
	ignored []string
	hidden  map[string]bool // on disk, but named by an ignore rule
	reads   int
	err     error
	onRead  func(paths []string, content bool)
	delay   time.Duration
}

// sameAs starts from the pinned commit's files, so a test only writes what the agent did.
func (g *fakeIssueGH) checkout() *fakeCheckout {
	w := &fakeCheckout{files: map[string]checkoutFile{}, hidden: map[string]bool{}}
	for p, n := range g.trees[fakePinned] {
		if n.Type == "blob" {
			w.files[p] = checkoutFile{Path: p, Mode: n.Mode, SHA: n.SHA, Size: n.Size, Content: []byte(g.blobs[n.SHA])}
		}
	}
	return w
}

func (w *fakeCheckout) put(p, text string) {
	w.files[p] = checkoutFile{Path: p, Mode: "100644", SHA: gitBlobSHA([]byte(text)), Size: int64(len(text)), Content: []byte(text)}
}

func (w *fakeCheckout) readCheckout(ctx context.Context, at checkoutPlace, paths []string, content bool) (checkoutListing, error) {
	if w.onRead != nil {
		w.onRead(paths, content)
	}
	time.Sleep(w.delay)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reads++
	if w.err != nil {
		return checkoutListing{}, w.err
	}
	out := checkoutListing{Ignored: w.ignored, IgnoredCount: len(w.ignored)}
	if paths == nil {
		for p, f := range w.files {
			if !w.hidden[p] {
				f.Content = nil
				out.Files = append(out.Files, f)
			}
		}
		return out, nil
	}
	for _, p := range paths {
		f, ok := w.files[p]
		if !ok {
			f = checkoutFile{Path: p, Missing: true}
		}
		if !content {
			f.Content = nil
		}
		out.Files = append(out.Files, f)
	}
	return out, nil
}
