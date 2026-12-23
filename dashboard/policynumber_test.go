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
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The number and the draft of a proposed policy (D-157, docs/designs/policy-numbers.md).

type numEntry struct {
	ID         string   `json:"id"`
	SeriesName string   `json:"series_name"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Status     string   `json:"status"`
	Scope      []string `json:"scope"`
	SourceFile string   `json:"source_file"`
	DocsPath   string   `json:"docs_path,omitempty"`
}

func numBE() []numEntry {
	sql := func(id, title, status string) numEntry {
		return numEntry{id, "Storage and SQL", title, "A query MUST be cancelled and its rows closed.", status,
			[]string{"shop-backend/internal/storage/**"}, "policies/600-storage-sql.md", "go-policies/storage-sql.html"}
	}
	return []numEntry{
		{"GO-101", "Architecture", "Keep handlers thin", "Handlers only route.", "active", []string{"shop-backend/internal/**"}, "policies/100-architecture.md", "go-policies/architecture.html"},
		sql("GO-601", "Cancel every query", "active"), sql("GO-602", "Compare JSON columns by value", "active"), sql("GO-606", "Old rule", "deprecated"),
	}
}

func numJSON(es []numEntry) []byte {
	b, _ := json.Marshal(map[string]any{"policies": es})
	return b
}

func numIndex(t *testing.T, kind string, es []numEntry) *policyIndex {
	t.Helper()
	x, err := parsePolicyIndex(kind, "acme/rules", numJSON(es), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return x
}

type fakeIndex struct {
	mu    sync.Mutex
	body  []byte
	err   error
	calls atomic.Int32
	hold  chan struct{}
}

func (f *fakeIndex) set(body []byte, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body, f.err = body, err
}

func (f *fakeIndex) policyIndexFile(ctx context.Context, owner, repo string) ([]byte, error) {
	f.calls.Add(1)
	if f.hold != nil {
		<-f.hold
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.body, f.err
}

func numProposal(kind string) PolicyProposal {
	p := PolicyProposal{ID: "PP-2", ProductID: "p-1", Kind: kind, Title: "Do not compare JSON columns as `text <> text`",
		Rule: "MUST compare a JSON column by value & never as text.", Scope: "internal/storage/**/*.{go,sql}, shop-backend/pkg/**",
		Example: "if equal(a, b) {\n\tx()\n}", Severity: "critical", Status: proposalOpen,
		Occurrences: []PolicyOccurrence{{Repo: "acme/shop-backend", Number: 12, Path: "internal/storage/a.go", Line: 4}}}
	if kind != policyKindBE {
		p.Scope, p.Occurrences[0].Repo, p.Occurrences[0].Path = "src/pages/**", "acme/shop-web", "src/pages/List.tsx"
	}
	return p
}

// TC-1391
func TestThePolicyDraftHasTheRepositorysFormat(t *testing.T) {
	be := proposalDraft(numProposal(policyKindBE), "GO-607", numIndex(t, policyKindBE, numBE()))
	want := "---\n\n## GO-607 — Do not compare JSON columns as `text <> text`\n\n" +
		"- **Severity:** `blocker`\n- **Violation Severity:** `critical`\n- **Verifiers:** _Unverified_\n" +
		"- **Scope:** `shop-backend/internal/storage/**/*.{go,sql}`, `shop-backend/pkg/**`\n" +
		"- **Docs Anchor:** `go-policies/storage-sql.html#go-607`\n\n" +
		"### Rule\nMUST compare a JSON column by value &amp; never as text.\n\n" +
		"### When Violated — Expected Fix\nTODO: what the developer changes.\n\n" +
		"### Examples\n```go\n// ❌ VIOLATION\n// TODO: the code that breaks the rule\n\n// ✅ EXPECTED\nif equal(a, b) {\n\tx()\n}\n```\n\n" +
		"### Detection Cue\nTODO: what a reviewer looks for in the diff.\n"
	if be != want {
		t.Errorf("backend:\n%s\nwant\n%s", be, want)
	}
	fe := proposalDraft(numProposal(policyKindFE), "FE-807", nil)
	for _, w := range []string{"---\n\n<a id=\"fe-807\"></a>\n## FE-807 — ", "- **Scope:** `shop-web/src/pages/**`\n- **Source:** `acme/shop-web#12` (the pull request it was found on; GAOS proposal PP-2)\n\n### Rule\n", "```tsx\n// ❌"} {
		if !strings.Contains(fe, w) {
			t.Errorf("frontend misses %q:\n%s", w, fe)
		}
	}
	if strings.Contains(fe, "Docs Anchor") || strings.Contains(be, "Source:") || strings.Contains(be, "<a id") {
		t.Error("one kind's lines are in the other's draft")
	}
	bare := proposalDraft(PolicyProposal{ID: "PP-3", Kind: policyKindAuto, Title: "T", Severity: "high", Occurrences: []PolicyOccurrence{{}}}, "", nil)
	for _, w := range []string{`<a id="at-___"></a>`, "## AT-___ — T", "**Scope:** TODO", "**Source:** TODO", "### Rule\nTODO", "```ts\n"} {
		if !strings.Contains(bare, w) {
			t.Errorf("a bare proposal misses %q:\n%s", w, bare)
		}
	}
	if d := proposalDraft(PolicyProposal{Kind: policyKindBE, Title: "T", Severity: "high"}, "GO-607", nil); !strings.Contains(d, "**Docs Anchor:** TODO") {
		t.Errorf("no index: %s", d)
	}
}

// TC-1392
func TestAHostileProposalStaysInItsPlaceInTheDraft(t *testing.T) {
	p := numProposal(policyKindFE)
	p.Title = "\\`<img src=x onerror=alert(1)>\\`"
	p.Scope = "src/**`\n## FE-101 — x"
	p.Example = "## FE-102 — y\n<a id=\"fe-103\"></a>\n---\n- **Severity:** `low`\n### Rule\n```\n<b>"
	for _, rule := range []string{"## FE-104 — z", "- **Severity:** `low`", "<a id=\"fe-105\"></a>", "```js", "1. one", "> quote", "\\`<script>\\`", "a ` <b> c"} {
		p.Rule = rule
		d := proposalDraft(p, "FE-807", nil)
		if n := len(regexp.MustCompile(`(?m)^## `).FindAllString(d, -1)); n != 1 {
			t.Errorf("rule %q: %d headings\n%s", rule, n, d)
		}
		if n := len(regexp.MustCompile(`(?m)^### `).FindAllString(d, -1)); n != 4 {
			t.Errorf("rule %q: %d sections", rule, n)
		}
		if n := len(regexp.MustCompile(`(?m)^<a id=`).FindAllString(d, -1)); n != 1 {
			t.Errorf("rule %q: %d anchors", rule, n)
		}
		if n := len(regexp.MustCompile(`(?m)^- \*\*Severity:`).FindAllString(d, -1)); n != 1 {
			t.Errorf("rule %q: %d severities", rule, n)
		}
		if head, _, _ := strings.Cut(d, "### Examples"); strings.Contains(head, "<img") || strings.Contains(head, "<script") || strings.Contains(head, "<b>") || strings.Contains(head, "\n```") || strings.Contains(head, "\n1. ") {
			t.Errorf("rule %q leaves its place:\n%s", rule, head)
		}
		if !strings.Contains(d, "````tsx\n") {
			t.Errorf("the fence is not longer than the one inside")
		}
	}
	if got := mdLine("a <b> `x <y>` & c"); got != "a &lt;b&gt; `x <y>` &amp; c" {
		t.Errorf("code span: %q", got)
	}
	if got := mdParagraph("`x` first"); got != "`x` first" {
		t.Errorf("a rule that starts with a code span: %q", got)
	}
}

// TC-1393
func TestTheNextPolicyNumber(t *testing.T) {
	x := numIndex(t, policyKindBE, append(numBE(), numEntry{ID: "GO-799", SeriesName: "Full"}))
	for _, c := range []struct {
		series string
		held   []string
		want   string
	}{
		{"GO-600", nil, "GO-607"}, // the last one is retired, and 603 to 605 are a gap
		{"GO-600", []string{"GO-607", "GO-608", "GO-610"}, "GO-609"},
		{"GO-100", []string{"GO-607"}, "GO-102"},
		{"GO-700", nil, ""},
		{"GO-300", nil, ""},
	} {
		held := map[string]bool{}
		for _, h := range c.held {
			held[h] = true
		}
		if got, ok := x.nextNumber(c.series, held); got != c.want || ok != (c.want != "") {
			t.Errorf("%s with %v held: %q %v, want %q", c.series, c.held, got, ok, c.want)
		}
	}
	held := numbersHeld([]PolicyProposal{
		{ID: "PP-1", Status: proposalOpen, DraftID: "GO-607"}, {ID: "PP-2", Status: proposalApproved, DraftID: "GO-608"},
		{ID: "PP-3", Status: proposalDismissed, DraftID: "GO-609"}, {ID: "PP-4", Status: proposalAdded, PolicyID: "GO-610"}}, "PP-1")
	if len(held) != 2 || !held["GO-608"] || !held["GO-610"] {
		t.Errorf("held: %v", held)
	}
}

// TC-1394
func TestAProposalKeepsItsNumber(t *testing.T) {
	st, ctx := NewMemStore(1), context.Background()
	recordGaps(t, st, gapSource("c1", 7), gapAt("Gap one", 1), gapAt("Gap two", 2))
	x := numIndex(t, policyKindBE, numBE())
	number := func(id string, x *policyIndex, series string, next bool) (string, error) {
		_, err := st.NumberPolicyProposal(ctx, id, proposalOf(t, st, id).Rev, x, series, next, testEmail)
		return proposalOf(t, st, id).DraftID, err
	}
	var wg sync.WaitGroup
	for _, id := range []string{"PP-1", "PP-2"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := st.NumberPolicyProposal(ctx, id, 1, x, "GO-600", false, testEmail); err != nil {
				t.Errorf("%s: %v", id, err)
			}
		}()
	}
	wg.Wait()
	a, b := proposalOf(t, st, "PP-1").DraftID, proposalOf(t, st, "PP-2").DraftID
	if a == b || !strings.Contains("GO-607 GO-608", a) || !strings.Contains("GO-607 GO-608", b) {
		t.Fatalf("two at once: %s and %s", a, b)
	}
	rev := proposalOf(t, st, "PP-1").Rev
	if got, err := number("PP-1", x, "GO-600", true); err != nil || got != a || proposalOf(t, st, "PP-1").Rev != rev {
		t.Errorf("a free number was not kept: %s %v", got, err)
	}
	grown := numIndex(t, policyKindBE, append(numBE(), numEntry{ID: a, Title: "Another"}))
	if got, err := number("PP-1", grown, "GO-600", false); err != nil || got != a {
		t.Errorf("a published number was left without being asked: %s %v", got, err)
	}
	if got, err := number("PP-1", grown, "GO-600", true); err != nil || got != "GO-609" {
		t.Errorf("the next number: %s %v", got, err)
	}
	if got, err := number("PP-1", x, "GO-100", false); err != nil || got != "GO-102" {
		t.Errorf("another series: %s %v", got, err)
	}
	if _, err := st.NumberPolicyProposal(ctx, "PP-1", 1, x, "GO-600", false, testEmail); !errors.Is(err, errProposalStale) {
		t.Errorf("an old revision: %v", err)
	}
	if _, err := number("PP-1", x, "GO-300", false); !errors.Is(err, ErrRejected) {
		t.Errorf("an unknown series: %v", err)
	}
	if _, err := number("PP-1", numIndex(t, policyKindFE, []numEntry{{ID: "FE-101"}}), "FE-100", false); !errors.Is(err, ErrRejected) {
		t.Errorf("another kind's index: %v", err)
	}
	if _, err := (readOnly{}).NumberPolicyProposal(ctx, "PP-1", 1, x, "GO-600", false, testEmail); !errors.Is(err, ErrRejected) {
		t.Errorf("in a replay: %v", err)
	}
	decide := func(id, action, value string) error {
		_, err := st.DecidePolicyProposal(ctx, id, action, value, proposalOf(t, st, id).Rev, testEmail)
		return err
	}
	if err := decide("PP-1", proposalApprove, "One"); err != nil {
		t.Fatal(err)
	}
	if err := decide("PP-1", proposalAdd, b); !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), "PP-2") {
		t.Errorf("another proposal's number: %v", err)
	}
	if err := decide("PP-1", proposalAdd, "GO-102"); err != nil {
		t.Fatal(err)
	}
	if p := proposalOf(t, st, "PP-1"); p.DraftID != "" || p.PolicyID != "GO-102" {
		t.Errorf("added: %+v", p)
	}
	if _, err := number("PP-1", x, "GO-600", false); !errors.Is(err, ErrRejected) {
		t.Errorf("an added proposal got a number: %v", err)
	}
	if err := decide("PP-2", proposalDismiss, "no"); err != nil || proposalOf(t, st, "PP-2").DraftID != "" {
		t.Errorf("a dismissed proposal keeps its number: %v", err)
	}
}

// TC-1395
func TestTheRecommendedPolicySeries(t *testing.T) {
	x := numIndex(t, policyKindBE, numBE())
	for _, c := range []struct {
		name string
		p    PolicyProposal
		want string
		near string
	}{
		{"by words", PolicyProposal{Title: "Compare JSON columns by value"}, "GO-600", "GO-602"},
		{"by path", PolicyProposal{Title: "Zzz", Scope: "shop-backend/internal/storage/x/**"}, "GO-600", ""},
		{"by the place", PolicyProposal{Title: "Zzz", Occurrences: []PolicyOccurrence{{Path: "internal/storage/a.go"}}}, "GO-600", ""},
		{"none", PolicyProposal{Title: "Zzz"}, "", ""},
	} {
		order, near, ok := x.rank(c.p)
		if ok != (c.want != "") || len(order) != 2 || (ok && order[0] != c.want) || near.ID != c.near {
			t.Errorf("%s: %v %q %v", c.name, order, near.ID, ok)
		}
	}
}

// TC-1396
func TestThePolicyIndexIsCheckedAndKept(t *testing.T) {
	long := strings.Repeat("x", 500)
	x := numIndex(t, policyKindBE, append(numBE(), numEntry{ID: "FE-101"}, numEntry{ID: "GO-200"}, numEntry{ID: "GO-1x1"}, numEntry{ID: "GO-601", Title: "twice"},
		numEntry{ID: "GO-301", SeriesName: "a\n" + long, Title: "b\u202e\n" + long, SourceFile: "policies/600-x.md", DocsPath: "../../x.html"}))
	s := x.find("GO-300")
	if len(x.Policies) != 5 || len(x.Series) != 3 || x.Policies["GO-601"].Title == "twice" {
		t.Errorf("%d policies, %d series", len(x.Policies), len(x.Series))
	}
	if s.File != "" || s.DocsPath != "" || len(s.Name) > gapTitleMax || strings.ContainsAny(s.Name+x.Policies["GO-301"].Title, "\n\u202e") {
		t.Errorf("a bad entry: %+v", s)
	}
	for _, bad := range []string{"", "[]", "{", `{"policies":[]}`, `{"policies":[{"id":"FE-101"}]}`} {
		if _, err := parsePolicyIndex(policyKindBE, "a/b", []byte(bad), time.Now()); !errors.Is(err, errPolicyBad) {
			t.Errorf("%q: %v", bad, err)
		}
	}

	ctx := context.Background()
	gh := &fakeIndex{body: numJSON(numBE()), hold: make(chan struct{})}
	n := newPolicyNumbers(gh, map[string]string{policyKindBE: "acme/rules"})
	now := time.Now()
	n.now = func() time.Time { return now }
	if _, err := n.index(ctx, policyKindBE, false, time.Millisecond); !errors.Is(err, errPolicySlow) {
		t.Errorf("a slow read: %v", err)
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if x, err := n.index(ctx, policyKindBE, true, 5*time.Second); err != nil || x == nil {
				t.Errorf("a shared read: %v", err)
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	if c := gh.calls.Load(); c != 1 {
		t.Errorf("%d reads at once", c)
	}
	close(gh.hold)
	wg.Wait()
	before := gh.calls.Load()
	step := func(name string, fresh bool, reads int32, wantErr bool) {
		t.Helper()
		x, err := n.index(ctx, policyKindBE, fresh, 5*time.Second)
		if (err != nil) != wantErr || x == nil {
			t.Errorf("%s: %v, index %v", name, err, x != nil)
		}
		if c := gh.calls.Load() - before; c != reads {
			t.Errorf("%s: %d reads, want %d", name, c, reads)
		}
		before = gh.calls.Load()
	}
	step("kept", false, 0, false)
	step("Sync reads", true, 1, false)
	gh.set(nil, &ghError{Status: 404})
	now = now.Add(2 * time.Hour)
	step("too old, and GitHub refuses", false, 1, true)
	step("within the pause", false, 0, true)
	step("Sync ignores the pause", true, 1, true)
	now = now.Add(2 * time.Minute)
	step("after the pause", false, 1, true)

	for want, err := range map[string]error{"cannot read": &ghError{Status: 404}, "Try again": &ghError{Status: 403, Limited: true}, "no usable": errPolicyBad, "Set GAOS_POLICY_REPOS": errPolicyNoRepo, "not configured": errPolicyNoGH} {
		if got := policyIndexProblem(err, policyKindFE, "acme/web"); !strings.Contains(got, want) {
			t.Errorf("%v: %q", err, got)
		}
	}
	if _, err := newPolicyNumbers(nil, map[string]string{policyKindBE: "a/b"}).index(ctx, policyKindBE, true, time.Second); !errors.Is(err, errPolicyNoGH) {
		t.Errorf("no client: %v", err)
	}
	if _, err := (*policyNumbers)(nil).index(ctx, policyKindBE, true, time.Second); !errors.Is(err, errPolicyNoRepo) {
		t.Errorf("none: %v", err)
	}

	body := append(numJSON(numBE()), []byte(strings.Repeat(" ", 100<<10))...) // larger than fileAt takes
	asked := ""
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.String()
		fmt.Fprintf(w, `{"type":"file","encoding":"base64","content":%q}`, base64.StdEncoding.EncodeToString(body))
	}))
	defer ts.Close()
	c := &ghClient{base: ts.URL, token: "t", hc: ts.Client()}
	if raw, err := c.policyIndexFile(ctx, "acme", "rules"); err != nil || len(raw) != len(body) || asked != "GET /repos/acme/rules/contents/policies/index.json" {
		t.Errorf("the client: %d bytes, %v, asked %q", len(raw), err, asked)
	}
	body = make([]byte, policyIndexBytes+1)
	if _, err := c.policyIndexFile(ctx, "acme", "rules"); !errors.Is(err, errPolicyBad) {
		t.Errorf("too large: %v", err)
	}
}

// TC-1397
func TestThePolicyNumberBlockAndSync(t *testing.T) {
	srv, st := newTestServer(t)
	autoFixAdminsFile(t, 0o600, testEmail)
	gh := &fakeIndex{body: numJSON(numBE())}
	srv.policyNumbers = newPolicyNumbers(gh, map[string]string{policyKindBE: "acme/rules"})
	post := func(path string, kv ...string) (int, string) {
		t.Helper()
		v := url.Values{}
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		w := do(t, srv, "POST", path+"?id="+strings.Split(path, "/")[2], v, boCookies()...)
		return w.Code, w.Body.String()
	}
	page := func(id string) string {
		return do(t, srv, "GET", "/ui/bo/proposals?id="+id, nil, boCookies()...).Body.String()
	}
	has := func(name, body string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s misses %q", name, w)
			}
		}
	}
	add := func(title string) {
		t.Helper()
		f := proposalForm()
		f.Set("title", title)
		f.Set("scope", "internal/storage/**")
		if c := do(t, srv, "POST", "/proposals", f, boCookies()...).Code; c != 200 {
			t.Fatalf("adding: %d", c)
		}
	}
	add("Compare JSON columns by value")
	b := page("PP-1")
	has("the page", b, "Suggested, not saved yet", `value="GO-607" selected`, "Storage and SQL", "GO-602", "Read from acme/rules", "## GO-607 — ", "600-storage-sql.md", ">Sync<")
	if p := proposalOf(t, st, "PP-1"); p.DraftID != "" || p.Rev != 1 {
		t.Errorf("reading the page wrote: %+v", p)
	}
	if c := do(t, srv, "POST", "/proposals/PP-1/sync", url.Values{"rev": {"1"}}).Code; c != http.StatusUnauthorized {
		t.Errorf("signed out: %d", c)
	}
	autoFixAdminsFile(t, 0o600, "someone@else.test")
	if c, _ := post("/proposals/PP-1/sync", "rev", "1"); c != http.StatusForbidden {
		t.Errorf("not an admin: %d", c)
	}
	if b := page("PP-1"); strings.Contains(b, ">Sync<") || !strings.Contains(b, "GO-607") {
		t.Error("a reader's page")
	}
	autoFixAdminsFile(t, 0o600, testEmail)
	for _, c := range []struct {
		id, rev, number string
		code            int
	}{{"PP-1", "1", "evil", 422}, {"PP-1", "1", "GO-301", 422}, {"PP-1", "9", "GO-607", 409}, {"PP-9", "1", "GO-607", 404}} {
		if got, _ := post("/proposals/"+c.id+"/sync", "rev", c.rev, "number", c.number); got != c.code {
			t.Errorf("%+v: %d", c, got)
		}
	}
	reads := gh.calls.Load()
	c, b := post("/proposals/PP-1/sync", "rev", "1", "number", "GO-607")
	if c != 200 || gh.calls.Load() != reads+1 || proposalOf(t, st, "PP-1").DraftID != "GO-607" {
		t.Errorf("Sync: %d, %d reads", c, gh.calls.Load()-reads)
	}
	has("after Sync", b, "PP-1 is now GO-607.", "GO-607 saved")
	_, b = post("/proposals/PP-1/sync", "rev", "2", "number", "GO-607")
	has("Sync again", b, "GO-607 is still free")

	// Approving gives the second one its number: 607 is held, and 608 was published after the page was read.
	add("Close every row")
	page("PP-2")
	gh.set(numJSON(append(numBE(), numEntry{ID: "GO-607", Title: "Compare JSON columns by value"}, numEntry{ID: "GO-608", Title: "New"})), nil)
	c, b = post("/proposals/PP-2/approve", "rev", "1", "value", "Rows", "number", "GO-608")
	if p := proposalOf(t, st, "PP-2"); c != 200 || p.Status != proposalApproved || p.DraftID != "GO-609" {
		t.Errorf("approving: %d %+v", c, p)
	}
	has("approving", b, "PP-2 was approved. Its policy number is GO-609. GO-608 was taken meanwhile.", `value="GO-609"`)

	_, b = post("/proposals/PP-1/sync", "rev", "2", "number", "GO-607")
	has("published", b, "GO-607 is published now", "with this proposal", "Take the next number", "approve the proposal, then")
	if proposalOf(t, st, "PP-1").DraftID != "GO-607" {
		t.Error("Sync left a published number by itself")
	}
	if _, b = post("/proposals/PP-1/approve", "rev", "2", "value", "JSON", "number", "GO-607"); !strings.Contains(b, "It is this policy") {
		t.Error("an approved proposal cannot be marked from the block")
	}
	post("/proposals/PP-1/sync", "rev", "3", "number", "GO-607", "next", "1")
	if got := proposalOf(t, st, "PP-1").DraftID; got != "GO-610" {
		t.Errorf("the next number: %s", got)
	}

	// GitHub away: approving stands, Sync says why, and a saved number stays.
	add("Third")
	gh.set(nil, &ghError{Status: 404})
	c, b = post("/proposals/PP-3/approve", "rev", "1", "value", "Third")
	if p := proposalOf(t, st, "PP-3"); c != 200 || p.Status != proposalApproved || p.DraftID != "" {
		t.Errorf("approving without GitHub: %d %+v", c, p)
	}
	has("approving without GitHub", b, "PP-3 was approved. It has no policy number yet: The GitHub review account cannot read")
	if c, b = post("/proposals/PP-1/sync", "rev", "4", "number", "GO-610"); c != 422 || !strings.Contains(b, "cannot read") || proposalOf(t, st, "PP-1").DraftID != "GO-610" {
		t.Errorf("Sync without GitHub: %d", c)
	}
	srv.policyNumbers = nil
	b = page("PP-1")
	has("not configured", b, "Set GAOS_POLICY_REPOS", "The saved number stays", "## GO-610 — ")
	has("not configured, no number", page("PP-3"), "## GO-___ — ")
	f := proposalForm()
	f.Set("title", "Fourth")
	do(t, srv, "POST", "/proposals", f, boCookies()...)
	if c, b = post("/proposals/PP-4/approve", "rev", "1", "value", "Fourth"); c != 200 || strings.Contains(b, "no policy number yet") {
		t.Errorf("approving where no repository is set: %d", c)
	}
}

// TC-1398
func TestThePolicyRepositoriesSetting(t *testing.T) {
	for _, c := range []struct{ set, sync, want string }{
		{"", "", "map[]"},
		{"be=acme/go-rules, fe = acme/web.rules ,auto=acme/e2e_rules", "acme/other", "map[auto:acme/e2e_rules be:acme/go-rules fe:acme/web.rules]"},
		{"fe=acme/web", "acme/go-rules", "map[be:acme/go-rules fe:acme/web]"},
		{"be=acme/..,fe=https://evil.test/x,auto=-a/b,qa=acme/x,,fe=acme", "acme/../x", "map[]"},
	} {
		t.Setenv("GAOS_POLICY_REPOS", c.set)
		t.Setenv("GAOS_POLICY_SYNC_GITHUB_REPO", c.sync)
		if got := fmt.Sprint(policyReposFromEnv(t.Logf)); got != c.want {
			t.Errorf("%q, %q: %s, want %s", c.set, c.sync, got, c.want)
		}
	}
}
