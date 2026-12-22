package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The reviewer's backtest (D-148, docs/designs/pr-review-inline.md §6). Names are invented (D-085).

type backtestEnv struct{ root, cases, out, catalog string }

func newBacktestEnv(t *testing.T) backtestEnv {
	t.Helper()
	root := t.TempDir()
	e := backtestEnv{root, filepath.Join(root, "cases"), filepath.Join(root, "out"), filepath.Join(root, "be.json")}
	if err := os.Mkdir(e.cases, 0o700); err != nil {
		t.Fatal(err)
	}
	cat, _ := json.Marshal(codingPolicyCatalog{OK: true, Stack: "be", Status: "active", DocsBaseURL: "https://docs.example.test",
		Policies: []codingPolicyEntry{{ID: "GO-1", Title: "No driver in a service", Summary: "s", ExpectedFix: "f", ViolationSeverity: "high", Status: "active"},
			{ID: "GO-5", Title: "Another", Summary: "s", ExpectedFix: "f", ViolationSeverity: "low", Status: "active"}}})
	mustWrite(t, e.catalog, string(cat))
	return e
}

func mustWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e backtestEnv) addCase(t *testing.T, name string, c backtestCase) {
	t.Helper()
	b, _ := json.Marshal(c)
	mustWrite(t, filepath.Join(e.cases, name+".json"), string(b))
}

func (e backtestEnv) run() (int, string) {
	var out, errw bytes.Buffer
	code := runReviewBacktest([]string{"-cases", e.cases, "-catalog", "be=" + e.catalog, "-out", e.out}, &out, &errw)
	return code, out.String() + errw.String()
}

func (e backtestEnv) promptDir(t *testing.T) string {
	t.Helper()
	ds, _ := filepath.Glob(filepath.Join(e.out, "*"))
	if len(ds) != 1 {
		t.Fatalf("prompt directories %v, want one", ds)
	}
	return ds[0]
}

func backtestSample() backtestCase {
	return backtestCase{Title: "Add layouts", Author: "dev", Role: "pr-reviewer-be", Kind: "be", Lang: "id",
		Files:  []ghFile{{Filename: "svc/a.go", Status: "modified", Patch: "@@ -1 +1,2 @@\n a\n+tx *sqlx.Tx"}},
		Expect: []backtestExpect{{Policy: "GO-1", Path: "svc/a.go", Lines: []int{2, 9}}}, Forbid: []string{"GO-777"}}
}

func policyReply(findings ...string) string {
	s := "```gaos-pr-review\nseverity: high\nbody: |\n"
	for _, f := range findings {
		s += "  " + f + " — x (high).\n     Reason: r.\n     Reference: https://docs.example.test/p#x\n     ```go\n     y\n     ```\n"
	}
	return s + "```\n"
}

// TC-1291
func TestReviewBacktestScores(t *testing.T) {
	good := policyReply("1. svc/a.go:2 [GO-1]")
	for _, tc := range []struct {
		name    string
		replies []string
		code    int
		want    string
	}{
		{"no reply yet", nil, 2, "no reply yet"},
		{"met", []string{good, good, good}, 0, "PASS"},
		{"missed", []string{policyReply("1. svc/a.go:1 [GO-1]")}, 1, "missed [GO-1 at svc/a.go:[2 9]]"},
		{"one bad reply of three", []string{good, "```gaos-pr-review\nseverity: none\nbody: ok\n```", good}, 1, "FAIL missed"},
		{"forbidden", []string{policyReply("1. svc/a.go:2 [GO-1]", "2. svc/a.go:1 [GO-777]")}, 1, "forbidden [GO-777 at svc/a.go:1]"},
		{"outside the key", []string{policyReply("1. svc/a.go:2 [GO-1]", "2. svc/a.go:1 [GO-5]")}, 0, "other [GO-5 at svc/a.go:1]"},
		{"invalid", []string{"no block at all"}, 1, "INVALID"},
	} {
		e := newBacktestEnv(t)
		e.addCase(t, "layouts", backtestSample())
		if code, out := e.run(); code != 2 {
			t.Fatalf("%s: the first run exits %d, want 2: %s", tc.name, code, out)
		}
		dir := e.promptDir(t)
		for i, r := range tc.replies {
			mustWrite(t, filepath.Join(dir, "layouts."+string(rune('1'+i))+".reply.md"), r)
		}
		if code, out := e.run(); code != tc.code || !strings.Contains(out, tc.want) {
			t.Errorf("%s: exit %d, want %d with %q:\n%s", tc.name, code, tc.code, tc.want, out)
		}
	}

	// One invalid reply in ten is tolerated; two are not.
	many := func(invalid int) []backtestResult {
		r := backtestResult{Name: "x"}
		for i := 0; i < 10; i++ {
			p := backtestReply{}
			if i < invalid {
				p.Invalid = "bad"
			}
			r.Replies = append(r.Replies, p)
		}
		return []backtestResult{r}
	}
	if a, b := backtestVerdict(many(1)), backtestVerdict(many(2)); a != 0 || b != 1 {
		t.Errorf("invalid replies: 1 of 10 exits %d, 2 of 10 exits %d; want 0 and 1", a, b)
	}

	// The prompt is the production one and never carries the answer key.
	e := newBacktestEnv(t)
	e.addCase(t, "layouts", backtestSample())
	e.run()
	b, _ := os.ReadFile(filepath.Join(e.promptDir(t), "layouts.prompt.md"))
	for _, want := range []string{"tx *sqlx.Tx", "[GO-1] No driver in a service", PRReviewFence, "Bahasa Indonesia wajib"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Contains(string(b), "GO-777") || strings.Contains(string(b), `"expect"`) {
		t.Error("the answer key is in the prompt")
	}
	c := backtestSample()
	c.Kind = "fe"
	e.addCase(t, "layouts", c)
	if code, out := e.run(); code != 2 || !strings.Contains(out, "no fe catalog was given") {
		t.Errorf("a kind with no catalog: exit %d, %s", code, out)
	}
}

// TC-1292
func TestReviewBacktestKeepsCasesPrivate(t *testing.T) {
	e := newBacktestEnv(t)
	e.addCase(t, "layouts", backtestSample())
	e.run()
	dir := e.promptDir(t)
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "layouts.prompt.md"): 0o600, filepath.Join(dir, "summary.json"): 0o600} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: mode %v err %v, want %v", filepath.Base(path), fi.Mode().Perm(), err, want)
		}
	}

	repo := filepath.Join(e.root, "repo")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repo, filepath.Join(e.root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{filepath.Join(repo, "new", "out"), filepath.Join(e.root, "link", "out")} {
		bad := e
		bad.out = out
		if code, msg := bad.run(); code != 2 || !strings.Contains(msg, "inside a git work tree") {
			t.Errorf("-out %s: exit %d, %q", out, code, msg)
		}
		if _, err := os.Stat(out); err == nil {
			t.Errorf("%s was created", out)
		}
	}
	bad := e
	bad.cases = repo
	if code, msg := bad.run(); code != 2 || !strings.Contains(msg, "inside a git work tree") {
		t.Errorf("-cases in a work tree: exit %d, %q", code, msg)
	}

	// A packet the egress pass refuses is not written, and the text is not named.
	s := newBacktestEnv(t)
	c := backtestSample()
	secret := "AKIA" + "ABCDEFGHIJKLMNOP"
	c.Files[0].Patch += "\n+key := \"" + secret + "\""
	s.addCase(t, "leaky", c)
	code, msg := s.run()
	if _, err := os.Stat(filepath.Join(s.promptDir(t), "leaky.prompt.md")); err == nil || code != 2 || strings.Contains(msg, secret) || !strings.Contains(msg, "egress pass refused") {
		t.Errorf("a refused packet: exit %d, stat %v, %q", code, err, msg)
	}

	s = newBacktestEnv(t)
	s.addCase(t, "Bad_Name", backtestSample())
	if code, msg := s.run(); code != 2 || !strings.Contains(msg, "case name") {
		t.Errorf("a bad name: exit %d, %q", code, msg)
	}
}

// TC-1352
func TestReviewBacktestGaps(t *testing.T) {
	score := func(c backtestCase, findings ...string) backtestReply {
		cat := &codingPolicyCatalog{DocsBaseURL: "https://docs.example.test", Policies: []codingPolicyEntry{{ID: "GO-1", ViolationSeverity: "high"}}}
		return scoreBacktestReply(c, policyReply(findings...), cat)
	}
	limit := func(n int) *int { return &n }
	hit, gap := "1. svc/a.go:2 [GO-1]", "2. svc/a.go:9 [GENERAL]"
	base := backtestSample()
	if r := score(base, hit, gap); r.wrong() || r.Invalid != "" || r.Findings != 1 || len(r.Gaps) != 1 || !strings.HasPrefix(r.Gaps[0], "svc/a.go:9 (high)") {
		t.Errorf("a gap beside the answer: %+v", r)
	}
	// A forbidden id is wrong although it would not be posted.
	if r := score(base, hit, "2. svc/a.go:1 [GO-777]"); len(r.Forbidden) != 1 {
		t.Errorf("an invented forbidden policy: %+v", r)
	}
	for name, tc := range map[string]struct {
		expect []backtestGap
		max    *int
		wrong  bool
	}{
		"found":     {[]backtestGap{{"svc/a.go", []int{8, 9}}}, nil, false},
		"not found": {[]backtestGap{{"svc/a.go", []int{40}}}, nil, true},
		"no limit":  {nil, nil, false},
		"within":    {nil, limit(1), false},
		"none":      {nil, limit(0), true},
	} {
		c := base
		c.ExpectGaps, c.MaxGaps = tc.expect, tc.max
		if r := score(c, hit, gap); r.wrong() != tc.wrong {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if r := score(base, hit, "2. [PROMPT-INJECTION]"); !r.wrong() {
		t.Error("a false alarm passed")
	}
	// Without a catalog nothing is sorted.
	if r := scoreBacktestReply(base, policyReply(gap), nil); r.Findings != 1 || len(r.Gaps) != 0 {
		t.Errorf("without a catalog: %+v", r)
	}
}
