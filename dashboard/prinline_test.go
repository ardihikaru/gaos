package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Findings on the line (D-148, docs/designs/pr-review-inline.md §4). Names are invented (D-085).

// TC-1289
func TestPatchLines(t *testing.T) {
	keys := func(m map[int]bool) string {
		var out []string
		for i := 0; i < 200; i++ {
			if m[i] {
				out = append(out, fmt.Sprint(i))
			}
		}
		return strings.Join(out, " ")
	}
	for _, tc := range []struct{ name, patch, want string }{
		{"added, context and deleted", "@@ -10,3 +10,3 @@ func x()\n a\n-b\n+c\n d", "10 11 12"},
		{"two hunks", "@@ -1,1 +1,2 @@\n a\n+b\n@@ -20,2 +21,2 @@\n c\n+d", "1 2 21 22"},
		{"no counts", "@@ -0,0 +1 @@\n+only", "1"},
		{"no newline mark", "@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+b\n\\ No newline at end of file", "1"},
		{"a malformed header ends the file", "@@ -1 +1 @@\n+a\n@@ broken @@\n+b", "1"},
		{"no header", "+x", ""},
		{"empty", "", ""},
	} {
		if got := keys(patchLines(tc.patch)); got != tc.want {
			t.Errorf("%s: lines %q, want %q", tc.name, got, tc.want)
		}
	}
}

func shownLines(path string, ns ...int) map[string]map[int]bool {
	m := map[int]bool{}
	for _, n := range ns {
		m[n] = true
	}
	return map[string]map[int]bool{path: m}
}

// TC-1290
func TestSplitReview(t *testing.T) {
	lines := shownLines("svc/a.go", 5, 9)
	for _, tc := range []struct {
		name, first string
		line        int // 0: stays in the summary
	}{
		{"plain", "1. svc/a.go:5 [GO-1] — bad (high).", 5},
		{"path in backticks", "1. `svc/a.go`:5 [GO-1] — bad (high).", 5},
		{"anchor in backticks", "1. `svc/a.go:5` [GO-1] — bad (high).", 5},
		{"bold", "1. **svc/a.go:9** [GO-1] — bad (high).", 9},
		{"range", "1. svc/a.go:5-8 [GO-1] — bad (high).", 5},
		{"off the diff", "1. svc/a.go:6 [GO-1] — bad (high).", 0},
		{"unknown path", "1. svc/b.go:5 [GO-1] — bad (high).", 0},
		{"no anchor", "1. [GO-1] — bad (high).", 0},
	} {
		body := tc.first + "\n   Reason: r."
		sum, cs := splitReview(body, lines, "en")
		if tc.line == 0 {
			if cs != nil || sum != body {
				t.Errorf("%s: got %d comment(s), summary %q; want the body unchanged", tc.name, len(cs), sum)
			}
			continue
		}
		if len(cs) != 1 || cs[0].Path != "svc/a.go" || cs[0].Line != tc.line || cs[0].Body != "[GO-1] — bad (high).\nReason: r." {
			t.Errorf("%s: comments %+v", tc.name, cs)
		}
	}

	mixed := "Two things.\n\n1. svc/a.go:5 [GO-1] — first (high).\n   Example Fix:\n   ```Suggestion\n1. not a finding\n   x\n   ```\n2. svc/b.go:7 [GO-2] — second (low).\n   Reason: q."
	sum, cs := splitReview(mixed, lines, "id")
	if len(cs) != 1 || strings.Contains(strings.ToLower(cs[0].Body), "suggestion") || !strings.Contains(cs[0].Body, "```") || !strings.Contains(cs[0].Body, "not a finding") {
		t.Errorf("a suggestion fence or a fenced number was read wrong: %+v", cs)
	}
	for _, want := range []string{"Two things.", "GAOS menemukan 2 temuan; 1 ada di barisnya.", "- `svc/a.go:5` [GO-1] — first (high).", "2. svc/b.go:7 [GO-2] — second (low).\n   Reason: q."} {
		if !strings.Contains(sum, want) {
			t.Errorf("the summary lacks %q:\n%s", want, sum)
		}
	}

	var many []string
	for i := 1; i <= inlineCommentMax+2; i++ {
		many = append(many, fmt.Sprintf("%d. svc/a.go:5 [GO-1] — n%d (low).", i, i))
	}
	sum, cs = splitReview(strings.Join(many, "\n"), lines, "en")
	if len(cs) != inlineCommentMax || !strings.Contains(sum, "GAOS found 32 point(s); 30 are on the lines.") || !strings.Contains(sum, "32. svc/a.go:5 [GO-1] — n32 (low).") {
		t.Errorf("past the bound: %d comments, summary %q", len(cs), sum)
	}

	// The split, the alert and the validator count the same findings.
	fenced := "1. svc/a.go:5 [GENERAL] — a (high).\n   ```go\n2. a numbered line of code\n   ```\n2. svc/a.go:9 [GENERAL] — b (critical).\n   ```go\n   y\n   ```"
	_, items := reviewItems(fenced)
	if err := validatePolicyReview(fenced, ""); len(items) != 2 || len(reviewAlertFindings(fenced)) != 2 || err != nil {
		t.Errorf("items %d, alert %d, validator %v; want 2, 2, nil", len(items), len(reviewAlertFindings(fenced)), err)
	}
	// An unclosed fence does not swallow the next finding.
	if _, items := reviewItems("1. a (low).\n   ```go\n2. b (high)."); len(items) != 2 {
		t.Errorf("an unclosed fence left %d finding(s), want 2", len(items))
	}
}

// linePoster is a pinPoster that also takes comments on lines.
type linePoster struct {
	pinPoster
	inline       [][]inlineComment
	inlineBodies []string
	inlineEvents []string
	inlinePins   []string
	inlineStatus int
}

func (p *linePoster) postReviewInline(_ context.Context, _, _ string, _ int, body, event, commit string, cs []inlineComment) error {
	p.inline, p.inlineBodies = append(p.inline, cs), append(p.inlineBodies, body)
	p.inlineEvents, p.inlinePins = append(p.inlineEvents, event), append(p.inlinePins, commit)
	if p.inlineStatus != 0 {
		return &ghError{Status: p.inlineStatus}
	}
	return nil
}

const lineFindings = "1. svc/a.go:5 [GO-1] — bad (medium).\n   Reason: r.\n2. svc/a.go:77 [GO-2] — elsewhere (low).\n   Reason: q."

// inlineReviewer is a reviewer of a person's pull request on a configured product, with svc/a.go:5 on the diff.
func inlineReviewer(t *testing.T, gh prPoster) (*prReviewer, *MemStore, TaskRecord) {
	t.Helper()
	st, card := prReviewFixture(t)
	if _, err := st.SetAssigned(context.Background(), "p-1", []string{"a-10", "a-13"}, true, testEmail); err != nil {
		t.Fatal(err)
	}
	cache := &prContextCache{}
	cache.put(card.DedupKey, prContext{HeadSHA: rvHead, Lines: shownLines("svc/a.go", 5)})
	return &prReviewer{st: st, gh: gh, cache: cache, logf: func(string, ...any) {},
		rd: &fakeReader{pr: authoredBy("someone"), self: "gaos-bot"}}, st, card
}

// TC-1296
func TestInlineReviewIsPostedOnTheLine(t *testing.T) {
	lp := &linePoster{}
	rv, st, card := inlineReviewer(t, lp)
	alerted := ""
	rv.alert = func(_ context.Context, _ TaskRecord, _, body string) { alerted = body }
	rv.afterRun(context.Background(), card, prReplyOf("high", lineFindings))
	if len(lp.inline) != 1 || len(lp.posted) != 0 {
		t.Fatalf("%d inline and %d one-body post(s), want 1 and 0", len(lp.inline), len(lp.posted))
	}
	cs, body := lp.inline[0], lp.inlineBodies[0]
	if len(cs) != 1 || cs[0].Path != "svc/a.go" || cs[0].Line != 5 || cs[0].Body != "[GO-1] — bad (medium).\nReason: r." {
		t.Errorf("comments %+v", cs)
	}
	if lp.inlinePins[0] != rvHead || lp.inlineEvents[0] != ghEventRequestChanges {
		t.Errorf("pin %q event %q", lp.inlinePins[0], lp.inlineEvents[0])
	}
	if h, _, ok := parseReviewMarker(body); !ok || h != markerHash(card.ID) || !strings.Contains(body, "add the label `"+LabelReReview1+"`") || !strings.Contains(body, "2. svc/a.go:77 [GO-2]") {
		t.Errorf("the summary lacks its marker, the closing line or the finding off the diff:\n%s", body)
	}
	if !strings.Contains(alerted, "1. svc/a.go:5") || !strings.Contains(alerted, "Reason: r.") {
		t.Errorf("the alert must read the whole review, got %q", alerted)
	}
	if c := cardByKey(st, card.DedupKey); !hasLabel(c.Labels, LabelPRReviewNeedsManual) {
		t.Errorf("the high review left labels %v", c.Labels)
	}

	// The request GitHub gets.
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := &ghClient{base: srv.URL, hc: srv.Client(), token: "t", logf: func(string, ...any) {}}
	if err := c.postReviewInline(context.Background(), "acme", "api", 7, "sum", ghEventComment, "abc", cs); err != nil {
		t.Fatal(err)
	}
	first, _ := got["comments"].([]any)
	if len(first) != 1 {
		t.Fatalf("the request carries comments %v", got["comments"])
	}
	if m := first[0].(map[string]any); got["commit_id"] != "abc" || m["path"] != "svc/a.go" || m["line"] != 5.0 || m["side"] != "RIGHT" {
		t.Errorf("the request is %v", got)
	}
	if err := c.postReviewInline(context.Background(), "acme", "api", 7, "sum", "APPROVE", "abc", cs); err == nil {
		t.Error("APPROVE was not refused: GAOS never approves")
	}
}

// TC-1297
func TestInlineRefusalFallsBackToOneBody(t *testing.T) {
	for _, tc := range []struct {
		name         string
		inline, body int
		posts        int
		status, why  string
	}{
		{"a line is refused", 422, 0, 1, StatusDone, "changes requested"},
		{"the commit is gone", 422, 422, 1, StatusFailed, "review-stale"},
		{"the forge is down", 500, 0, 0, StatusFailed, "github-"},
	} {
		lp := &linePoster{inlineStatus: tc.inline}
		lp.status = tc.body
		rv, st, card := inlineReviewer(t, lp)
		rv.afterRun(context.Background(), card, prReplyOf("medium", lineFindings))
		c := cardByKey(st, card.DedupKey)
		if len(lp.inline) != 1 || len(lp.posted) != tc.posts || c.Status != tc.status || !strings.HasPrefix(c.BlockReason, tc.why) {
			t.Errorf("%s: %d inline, %d one-body post(s), card %s %q", tc.name, len(lp.inline), len(lp.posted), c.Status, c.BlockReason)
		}
		if tc.posts == 1 && (!strings.Contains(lp.posted[0], "1. svc/a.go:5 [GO-1]") || lp.pins[0] != rvHead) {
			t.Errorf("%s: the fallback is not the whole review at the same commit: %q", tc.name, lp.posted[0])
		}
	}
}

// TC-1298
func TestReviewStaysOneBody(t *testing.T) {
	agent := authoredBy("agent-account")
	agent.Labels = append(agent.Labels, struct {
		Name string `json:"name"`
	}{LabelAIAssisted})
	for name, set := range map[string]func(rv *prReviewer, card *TaskRecord){
		"an agent's pull request": func(rv *prReviewer, _ *TaskRecord) { rv.rd = &fakeReader{pr: agent, self: "gaos-bot"} },
		"an unreadable author":    func(rv *prReviewer, _ *TaskRecord) { rv.rd = &fakeReader{prErr: errors.New("down")} },
		"no cached context":       func(rv *prReviewer, _ *TaskRecord) { rv.cache = &prContextCache{} },
		"no line on the diff": func(rv *prReviewer, card *TaskRecord) {
			rv.cache.put(card.DedupKey, prContext{HeadSHA: rvHead, Lines: shownLines("other.go", 5)})
		},
	} {
		lp := &linePoster{}
		rv, _, card := inlineReviewer(t, lp)
		set(rv, &card)
		rv.afterRun(context.Background(), card, prReplyOf("medium", lineFindings))
		if len(lp.inline) != 0 || len(lp.posted) != 1 || !strings.Contains(lp.posted[0], "1. svc/a.go:5 [GO-1]") {
			t.Errorf("%s: %d inline and %d one-body post(s), want the whole review in one body", name, len(lp.inline), len(lp.posted))
		}
	}
	withGitLabHost(t, "gitlab.example.test")
	rv := &prReviewer{gh: &linePoster{}}
	pc := prContext{HeadSHA: rvHead, Lines: shownLines("svc/a.go", 5)}
	if _, cs, _ := rv.inlineSplit("gitlab.example.test/team", "api", lineFindings, pc, false); cs != nil {
		t.Error("a GitLab review was split")
	}
	if _, cs, _ := rv.inlineSplit("acme", "api", lineFindings, pc, true); cs != nil {
		t.Error("a review at merge was split")
	}
	if _, cs, _ := rv.inlineSplit("acme", "api", lineFindings, pc, false); len(cs) != 1 {
		t.Error("the control was not split")
	}
}

// TC-1299
func TestInlinePiecesAreScreenedAgain(t *testing.T) {
	// The env-assignment detector anchors to the start of a line, where the split puts this text.
	leak := "1. svc/a.go:5 DB_PASSWORD=hunter2x\n   Reason: r (medium)."
	if screenBody("1. svc/a.go:5 DB_PASSWORD=hunter2x\n   Reason: r (medium).") {
		t.Skip("the whole body is caught already; the second screen has nothing to add")
	}
	lp := &linePoster{}
	rv, st, card := inlineReviewer(t, lp)
	rv.afterRun(context.Background(), card, prReplyOf("medium", leak))
	c := cardByKey(st, card.DedupKey)
	if len(lp.inline)+len(lp.posted) != 0 || c.Status != StatusReview || c.BlockReason != RuleSecretHeld {
		t.Errorf("%d post(s), card %s %q; want nothing posted and a secret hold", len(lp.inline)+len(lp.posted), c.Status, c.BlockReason)
	}
}
