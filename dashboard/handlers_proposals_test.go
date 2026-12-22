package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// The Policy proposals page (D-152, docs/designs/policy-proposals.md §6).

func proposalForm() url.Values {
	return url.Values{"product": {"p-1"}, "kind": {"be"}, "severity": {"high"}, "title": {"Do not compare JSON columns as text"},
		"finding": {"A saved change answers a conflict."}, "rule": {"SHOULD NOT compare a JSON column as text."}, "scope": {"internal/**"},
		"example": {"if a < b {\n\tx()\n}"}, "ref": {"loop/laundry-api#12"}}
}

// TC-1350
func TestPolicyProposalRoutes(t *testing.T) {
	srv, st := newTestServer(t)
	post := func(path string, v url.Values, signedIn bool) int {
		if signedIn {
			return do(t, srv, "POST", path, v, boCookies()...).Code
		}
		return do(t, srv, "POST", path, v).Code
	}
	if c := post("/proposals", proposalForm(), false); c != http.StatusUnauthorized {
		t.Errorf("signed out: %d", c)
	}
	autoFixAdminsFile(t, 0o600, "someone@else.test")
	if c := post("/proposals", proposalForm(), true); c != http.StatusForbidden {
		t.Errorf("not an admin: %d", c)
	}
	autoFixAdminsFile(t, 0o600, testEmail)
	for name, c := range map[string]struct {
		k, v string
		code int
	}{
		"a secret":       {"rule", "password=Zx81kQpL0vNm77Tr", 422},
		"a low severity": {"severity", "low", 422},
		"no finding":     {"finding", " ", 422},
		"a long title":   {"title", strings.Repeat("x", gapTitleMax+1), 422},
		"a bad link":     {"ref", "https://evil.example/x", 422},
		"a bad kind":     {"kind", "qa", 422},
		"no product":     {"product", "p-99", 404},
		"too much":       {"finding", strings.Repeat("x", 40<<10), 400},
	} {
		f := proposalForm()
		f.Set(c.k, c.v)
		if got := post("/proposals", f, true); got != c.code {
			t.Errorf("%s: %d, want %d", name, got, c.code)
		}
	}
	if n := len(mustProposals(t, st)); n != 0 {
		t.Fatalf("refused forms made %d proposal(s)", n)
	}
	if c := post("/proposals", proposalForm(), true); c != http.StatusOK {
		t.Fatalf("adding: %d", c)
	}
	if c := post("/proposals", proposalForm(), true); c != 422 {
		t.Errorf("the same title again: %d", c)
	}
	p := proposalOf(t, st, "PP-1")
	if p.Example != "if a < b {\n\tx()\n}" || p.Occurrences[0].Repo != "loop/laundry-api" || p.Occurrences[0].Number != 12 || p.Status != proposalOpen {
		t.Errorf("stored %+v", p)
	}
	for _, c := range []struct {
		path, value, rev string
		code             int
	}{
		{"/proposals/PP-9/approve", "x", "1", 404},
		{"/proposals/PP-1/approve", "x", "7", 409},
		{"/proposals/PP-1/approve", "", "1", 422},
		{"/proposals/PP-1/approve", "token=Zx81kQpL0vNm77Tr", "1", 422},
		{"/proposals/PP-1/explode", "x", "1", 422},
		{"/proposals/PP-1/approve", "Compare JSON by value", "1", 200},
		{"/proposals/PP-1/add", "GO-606", "2", 200},
		{"/proposals/PP-1/reopen", "", "3", 200},
		{"/proposals/PP-1/dismiss", "covered elsewhere", "4", 200},
		{"/proposals/PP-1/redact", "", "5", 200},
	} {
		if got := post(c.path, url.Values{"value": {c.value}, "rev": {c.rev}}, true); got != c.code {
			t.Errorf("%s %q rev %s: %d, want %d", c.path, c.value, c.rev, got, c.code)
		}
	}
	// In the past nothing is decided.
	if c := post("/replay/floor?t=1", nil, true); c != http.StatusOK {
		t.Fatalf("the replay did not start: %d", c)
	}
	f := proposalForm()
	f.Set("title", "Another")
	for path, v := range map[string]url.Values{"/proposals": f, "/proposals/PP-1/reopen": {"rev": {"6"}}} {
		if c := post(path, v, true); c != http.StatusConflict {
			t.Errorf("%s in the past: %d", path, c)
		}
	}
}

// TC-1351
func TestPolicyProposalsPage(t *testing.T) {
	srv, st := newTestServer(t)
	autoFixAdminsFile(t, 0o600, testEmail)
	get := func(path string) string {
		w := do(t, srv, "GET", path, nil, boCookies()...)
		if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s answered %d, Cache-Control %q", path, w.Code, w.Header().Get("Cache-Control"))
		}
		return w.Body.String()
	}
	if b := get("/proposals"); !strings.Contains(b, "No proposal yet.") || !strings.Contains(b, "Add a proposal") {
		t.Error("the empty page says nothing")
	}
	const markup = `<img src=x onerror=alert(1)>`
	g := policyGap{Cited: citeGeneral, Title: "Title " + markup, Rule: "Rule " + markup, Example: "a ``` b", Severity: "critical", Path: "s.go", Line: 4, Finding: "Finding " + markup}
	recordGaps(t, st, gapSource("c1", 7), g)
	recordGaps(t, st, policyGapSource{Card: "c2", Owner: "bad owner", Repo: `x"y`, Number: 8}, gapAt("Second", 2))
	for i := 0; i < 11; i++ {
		recordGaps(t, st, gapSource("c3", 9), gapAt("Many "+itoa64(int64(i)), 100+i))
	}
	list := get("/proposals")
	if n := strings.Count(list, `<tr class="af-r">`); n != tablePageSize || !strings.Contains(list, `Policy proposals <span class="n">13</span>`) {
		t.Errorf("the list: %d row(s) on a page, want %d, and 13 in the menu", n, tablePageSize)
	}
	if b := get("/proposals?severity=critical"); strings.Count(b, `<tr class="af-r">`) != 1 || strings.Contains(b, markup) || !strings.Contains(b, "Title &lt;img") {
		t.Error("the severity filter, or markup in a title")
	}
	if b := get("/proposals?status=added"); !strings.Contains(b, "No proposal matches.") {
		t.Error("an empty filter says nothing")
	}
	if b := get("/proposals?id=PP-999"); !strings.Contains(b, "There is no such proposal.") {
		t.Error("an unknown id says nothing")
	}
	one := get("/proposals?id=PP-1")
	for _, want := range []string{"Finding &lt;img", `href="https://github.com/loop/laundry-api/pull/7"`, "s.go:4", "## GO-___ — Title &amp;lt;img", "````\na ``` b\n````", `proposals/PP-1/approve?id=PP-1`, `data-copy="ppDraft"`, "Check every line and link"} {
		if !strings.Contains(one, want) {
			t.Errorf("the detail lacks %q", want)
		}
	}
	if strings.Contains(one, markup) {
		t.Error("markup of a finding reached the page")
	}
	if i := strings.Index(one, `id="ppLabel"`); i < 0 || strings.Contains(one[i:i+120], "value=\"Title") {
		t.Error("the label must start empty")
	}
	if two := get("/proposals?id=PP-2"); strings.Contains(two, `/pull/8`) {
		t.Error("an invalid repository became a link")
	}
	// Another signed-in person reads it and can decide nothing.
	autoFixAdminsFile(t, 0o600, "someone@else.test")
	if b := get("/proposals?id=PP-1"); strings.Contains(b, "proposals/PP-1/") || !strings.Contains(b, "Only an auto-fix admin can decide") || !strings.Contains(b, "Finding &lt;img") {
		t.Error("a person who is not an admin")
	}
}
