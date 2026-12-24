package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestCodingPolicyClientFetchesCachesAndFiltersBE(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer secret-tok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Query().Get("kind") != "be" {
			_, _ = w.Write([]byte(`{"ok":true,"stack":"fe","status":"tbd","policies":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"ok": true,
			"stack": "be",
			"status": "active",
			"language": "id",
			"docs_base_url": "https://docs.example.test",
			"total": 1,
			"policies": [{
				"id": "GO-502",
				"title": "Transaction err Shadowing",
				"violation_severity": "critical",
				"summary": "Never shadow err inside a transaction.",
				"expected_fix": "Use = instead of :=.",
				"examples": "var err error\nres, err = store.Save(ctx)",
				"docs_url": "https://docs.example.test/policies/service.html#go-502",
				"status": "active"
			}]
		}`))
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	cli := newCodingPolicyClient(srv.URL, "secret-tok", nil)
	cli.now = func() time.Time { return now }

	// Non-BE repo kinds return nil without making an HTTP request.
	if cat := cli.Fetch(context.Background(), RepoKindFullstack, "acme", "web"); cat != nil {
		t.Fatalf("fullstack repo must not fetch backend coding policy, got %+v", cat)
	}
	if cat := cli.Fetch(context.Background(), "", "acme", "scripts"); cat != nil {
		t.Fatalf("unset repo kind must not fetch backend coding policy, got %+v", cat)
	}
	if hits.Load() != 0 {
		t.Fatalf("non-BE calls hit HTTP %d times, want 0", hits.Load())
	}

	// BE repo fetches once and serves subsequent calls from cache.
	cat1 := cli.Fetch(context.Background(), RepoKindBE, "acme", "service-api")
	if cat1 == nil || len(cat1.Policies) != 1 || cat1.Policies[0].ID != "GO-502" {
		t.Fatalf("expected GO-502 catalog, got %+v", cat1)
	}
	cat2 := cli.Fetch(context.Background(), RepoKindBE, "acme", "service-api")
	if cat2 == nil || hits.Load() != 1 {
		t.Fatalf("expected cached catalog with 1 HTTP hit, got hits=%d", hits.Load())
	}

	// Advancing past TTL refreshes from server.
	now = now.Add(codingPolicyCacheTTL + time.Second)
	_ = cli.Fetch(context.Background(), RepoKindBE, "acme", "service-api")
	if hits.Load() != 2 {
		t.Fatalf("expected cache refresh after TTL, got hits=%d", hits.Load())
	}
}

func TestCodingPolicyPartRespectsEgressBudget(t *testing.T) {
	cat := &codingPolicyCatalog{
		DocsBaseURL: "https://docs.example.test",
		Policies:    make([]codingPolicyEntry, 0, 80),
	}
	// Include one illustrative secret-looking example and many large policies.
	cat.Policies = append(cat.Policies, codingPolicyEntry{
		ID:                "GO-206",
		Title:             "No Hardcoded Secrets",
		ViolationSeverity: "critical",
		Summary:           "Never commit credentials.",
		ExpectedFix:       "Load from env.",
		Examples:          "```go\nAPI_KEY=ghp_1234567890abcdefghijklmnopqrstuvwxyz\n```",
		DocsURL:           "https://docs.example.test/policies/general.html#go-206",
		Status:            "active",
	})
	for i := 0; i < 79; i++ {
		cat.Policies = append(cat.Policies, codingPolicyEntry{
			ID:                fmt.Sprintf("GO-%03d", 300+i),
			Title:             "Policy rule with long text and fence",
			ViolationSeverity: "medium",
			Summary:           strings.Repeat("rule detail ", 40),
			ExpectedFix:       strings.Repeat("expected fix ", 30),
			Examples:          "```go\n" + strings.Repeat("x := 1\n", 40) + "```",
			DocsURL:           fmt.Sprintf("https://docs.example.test/p/%d", i),
			Status:            "active",
		})
	}
	md := renderCodingPolicyPart(cat)
	if md == "" {
		t.Fatalf("renderCodingPolicyPart returned empty markdown")
	}
	if len(md) > codingPolicyMaxBytes {
		t.Fatalf("rendered coding policy is %d bytes, exceeds cap %d", len(md), codingPolicyMaxBytes)
	}
	if strings.Contains(md, "```") {
		t.Fatalf("rendered coding policy must neutralize triple backticks")
	}
	if strings.Contains(md, "ghp_1234567890") {
		t.Fatalf("secret-triggering illustrative example must be omitted from coding-policy.md")
	}
	_, v, err := Screen(EgressPolicy{MaxBytes: defaultMaxBytes, MaxPartBytes: defaultPartBytes}, Target{Provider: "anthropic"}, Packet{
		TaskID: "t-1", RunID: "r-1", Role: "pr-reviewer",
		Parts: []PacketPart{
			{Path: ".gaos/packet/task.md", Kind: KindTask, Body: "# Review PR"},
			{Path: codingPolicyPacketPath, Kind: KindContext, Body: md},
		},
	})
	if err != nil || !v.Allowed {
		t.Fatalf("coding policy part failed egress screen: err=%v verdict=%+v", err, v)
	}
}

func TestPRReviewContractIndonesianAndPolicyEvidence(t *testing.T) {
	c := prReviewContractWith("t-1", "r-1", "pr-reviewer", prReviewOpts{
		Lang:                  "id",
		RequirePolicyEvidence: true,
	})
	for _, want := range []string{
		"Bahasa Indonesia wajib",
		"WAJIB BUKTI CODING POLICY & CONTOH KODE UNTUK SEMUA SEVERITY",
		"Alasan:",
		"Referensi:",
		"Contoh Perbaikan:",
		".gaos/packet/context/coding-policy.md",
	} {
		if !strings.Contains(c, want) {
			t.Fatalf("Indonesian policy contract missing %q", want)
		}
	}

	// Verify nested ```go ... ``` inside gaos-pr-review parses without truncation.
	reply := "```gaos-pr-review\nseverity: critical\nbody: |\n" +
		"  1. internal/svc/pay.go:88 [GO-502] — Shadowing `err` (critical).\n" +
		"     Alasan: Transaksi akan di-COMMIT saat error.\n" +
		"     Referensi: [GO-502](https://docs.example.test/kebijakan-golang/service-layer.html#go-502)\n" +
		"     Contoh Perbaikan:\n" +
		"     ```go\n" +
		"     var err error\n" +
		"     res, err = svc.storage.Save(ctx)\n" +
		"     ```\n" +
		"```\n```gaos-handoff\ntask: t-1\n```"
	rv, err := parsePRReview(reply)
	if err != nil {
		t.Fatalf("parsePRReview failed on nested code fence: %v", err)
	}
	if rv.Severity != "critical" || !strings.Contains(rv.Body, "res, err = svc.storage.Save(ctx)") {
		t.Fatalf("parsePRReview truncated nested code fence: %+v", rv)
	}
}

func TestReviewAlertFindingsSupportsIndonesianAlasan(t *testing.T) {
	body := strings.Join([]string{
		"1. internal/svc/pay.go:10 [GO-201] — urutan import belum sesuai (low).",
		"   Alasan: ini bukan masalah (high) di runtime.",
		"2. internal/svc/pay.go:88 [GO-502] — variabel err tertimpa (critical).",
		"   Alasan: transaksi tidak rollback saat gagal.",
	}, "\n")
	got := reviewAlertFindings(body)
	if len(got) != 1 || !strings.Contains(got[0], "GO-502") {
		t.Fatalf("reviewAlertFindings with Alasan: got %v, want only GO-502 critical finding", got)
	}
}

func TestValidatePolicyReviewEnforcesEvidenceAndCodeExample(t *testing.T) {
	validBody := strings.Join([]string{
		"1. internal/svc/pay.go:12 [GO-201] — Urutan import tidak sesuai 4 grup (low).",
		"   Alasan: Import stdlib tercampur dengan internal.",
		"   Referensi: [GO-201](https://docs.example.test/kebijakan-golang/konvensi-umum-go.html#go-201)",
		"   Contoh Perbaikan:",
		"   ```go",
		"   import (",
		"       \"context\"",
		"   )",
		"   ```",
		"2. internal/svc/pay.go:88 [GO-502] — Variabel err tertimpa (critical).",
		"   Alasan: FinishTransaction membaca err == nil.",
		"   Referensi: [GO-502](https://docs.example.test/kebijakan-golang/service-layer.html#go-502)",
		"   Contoh Perbaikan:",
		"   ```go",
		"   var err error",
		"   res, err = svc.storage.Save(ctx)",
		"   ```",
	}, "\n")
	if err := validatePolicyReview(validBody, "https://docs.example.test"); err != nil {
		t.Fatalf("valid review rejected: %v", err)
	}

	cases := map[string]string{
		"no numbered items": "- [GO-502] missing numbering\n```go\nx = 1\n```",
		"missing policy id": "1. a.go:1 — bad code (low).\n   Referensi: https://docs.example.test/p\n   ```go\n   x = 1\n   ```",
		"missing url":       "1. a.go:1 [GO-201] — bad imports (low).\n   ```go\n   import \"fmt\"\n   ```",
		"wrong docs host":   "1. a.go:1 [GO-201] — bad imports (low).\n   Referensi: https://evil.example/phish\n   ```go\n   import \"fmt\"\n   ```",
		"missing code":      "1. a.go:1 [GO-201] — bad imports (low).\n   Referensi: https://docs.example.test/p",
	}
	for name, body := range cases {
		if err := validatePolicyReview(body, "https://docs.example.test"); err == nil {
			t.Fatalf("case %q: expected validation failure, got nil", name)
		}
	}
}

func TestPRReviewerRejectsMissingPolicyEvidenceOnBERepo(t *testing.T) {
	st := NewMemStore(1)
	ctx := context.Background()
	f := &fakePoster{}
	cache := &prContextCache{}
	key := "acme/api#9:pr-reviewer"
	cache.put(key, prContext{
		Title:          "Fix billing",
		Diff:           "+x := 1",
		CodingPolicyMD: "# Policy\n## [GO-502] No shadowing",
		PolicyDocsBase: "https://docs.example.test",
		PolicyRequired: true,
	})
	rv := &prReviewer{st: st, gh: f, cache: cache, logf: func(string, ...any) {}}
	card := TaskRecord{
		ID:       "t-pol-1",
		DeskID:   "p-1",
		Role:     "pr-reviewer",
		DedupKey: key,
		Status:   StatusReview,
		Labels:   []string{LabelPRReviewAuto},
	}

	// Missing policy evidence + example on a low finding must NOT post and must fail the card.
	badReply := prReplyOf("low", "1. internal/pay.go:10 — import order looks off (low). Alasan: tidak rapi.")
	rv.afterRun(ctx, card, badReply)
	if len(f.posted) != 0 {
		t.Fatalf("expected 0 posted reviews when policy evidence is missing, got %d", len(f.posted))
	}

	// Complete policy evidence + reference URL + code example posts normally.
	goodBody := strings.Join([]string{
		"1. internal/pay.go:10 [GO-201] — Urutan import tidak sesuai (low).",
		"   Alasan: Stdlib dan internal tercampur.",
		"   Referensi: [GO-201](https://docs.example.test/kebijakan-golang/konvensi-umum-go.html#go-201)",
		"   Contoh Perbaikan:",
		"   ```go",
		"   import \"context\"",
		"   ```",
	}, "\n")
	rv.afterRun(ctx, card, prReplyOf("low", goodBody))
	if len(f.posted) != 1 {
		t.Fatalf("expected 1 posted review when policy evidence is complete, got %d", len(f.posted))
	}
}

// A catalog that no longer fits at full detail must keep EVERY policy at a leaner tier
// instead of cutting the tail (46 realistic policies lost their last 12 at the old cap).
func TestRenderCodingPolicyPartKeepsEveryPolicyWhenCatalogGrows(t *testing.T) {
	cat := &codingPolicyCatalog{DocsBaseURL: "https://docs.example.test"}
	for i := 0; i < 46; i++ {
		cat.Policies = append(cat.Policies, codingPolicyEntry{
			ID:                fmt.Sprintf("GO-%03d", 100+i*13),
			Title:             "Realistic policy title",
			ViolationSeverity: "medium",
			Summary:           strings.Repeat("rule detail ", 33),
			ExpectedFix:       strings.Repeat("expected fix ", 26),
			Examples:          "```go\n" + strings.Repeat("x := 1\n", 40) + "```",
			DocsURL:           fmt.Sprintf("https://docs.example.test/p/%d", i),
			Status:            "active",
		})
	}
	md := renderCodingPolicyPart(cat)
	if len(md) > codingPolicyMaxBytes {
		t.Fatalf("rendered %d bytes, exceeds cap %d", len(md), codingPolicyMaxBytes)
	}
	for _, p := range cat.Policies {
		if !strings.Contains(md, "["+p.ID+"]") {
			t.Fatalf("policy %s was dropped from the rendered catalog (%d bytes)", p.ID, len(md))
		}
	}
	if strings.Contains(md, "Catalog truncated") {
		t.Fatalf("no truncation notice expected when every policy fits at a leaner tier")
	}
	// Small catalogs still render at full detail, with examples.
	small := &codingPolicyCatalog{Policies: cat.Policies[:3]}
	if md := renderCodingPolicyPart(small); !strings.Contains(md, "- Example:") {
		t.Fatalf("a catalog that fits must keep examples")
	}
}

// Past what even the id-only tier can hold, the cut is explicit: omitted IDs are listed.
func TestRenderCodingPolicyPartNamesOmittedPolicies(t *testing.T) {
	cat := &codingPolicyCatalog{}
	for i := 0; i < 600; i++ {
		cat.Policies = append(cat.Policies, codingPolicyEntry{
			ID: fmt.Sprintf("GO-%04d", i), Title: strings.Repeat("t", 40), ViolationSeverity: "high",
			DocsURL: "https://docs.example.test/" + strings.Repeat("p", 60), Status: "active",
		})
	}
	md := renderCodingPolicyPart(cat)
	if len(md) > codingPolicyMaxBytes {
		t.Fatalf("rendered %d bytes, exceeds cap %d", len(md), codingPolicyMaxBytes)
	}
	if !strings.Contains(md, "Catalog truncated") || !strings.Contains(md, "more)") {
		t.Fatalf("expected an explicit omitted-IDs notice naming the tail")
	}
}

// feAutoCatalogServer answers kind=fe and kind=auto with a small active catalog, anything else with tbd.
func feAutoCatalogServer(t *testing.T, requests *atomic.Int32, kinds *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		k := r.URL.Query().Get("kind")
		*kinds = append(*kinds, k)
		if k != "fe" && k != "auto" {
			_, _ = w.Write([]byte(`{"ok":true,"status":"tbd","policies":[]}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"ok":true,"stack":%q,"status":"active","docs_base_url":"https://docs.example.test","total":1,"policies":[{"id":"%s-001","title":"A rule","violation_severity":"medium","summary":"Do the thing.","expected_fix":"Fix it.","docs_url":"https://docs.example.test/p.html#x","status":"active"}]}`, k, strings.ToUpper(k))
	}))
}

// TC-1147 (D-136): fe and auto are requested only when they have a URL, an unknown kind never is.
func TestCodingPolicyClientFetchesFEAndAutoKinds(t *testing.T) {
	var n atomic.Int32
	var kinds []string
	srv := feAutoCatalogServer(t, &n, &kinds)
	defer srv.Close()
	ctx := context.Background()

	cli := newCodingPolicyClient(srv.URL, "", nil)
	if cat := cli.Fetch(ctx, policyKindFE, "acme", "web"); cat != nil || n.Load() != 0 {
		t.Fatalf("fe with no URL: catalog %v after %d request(s); want nil and none", cat, n.Load())
	}
	// Give fe and auto their URL; this is what turns them on.
	cli.setEndpoint(policyKindFE, srv.URL, "")
	cli.setEndpoint(policyKindAuto, srv.URL, "")
	if cat := cli.Fetch(ctx, "qa", "acme", "web"); cat != nil || n.Load() != 0 {
		t.Fatalf("an unknown kind made %d request(s); want none", n.Load())
	}
	if cat := cli.Fetch(ctx, policyKindFE, "acme", "web"); cat == nil || cat.Policies[0].ID != "FE-001" {
		t.Fatalf("fe catalog %+v; want FE-001", cat)
	}
	if cat := cli.Fetch(ctx, policyKindAuto, "acme", "web"); cat == nil || cat.Policies[0].ID != "AUTO-001" {
		t.Fatalf("auto catalog %+v; want AUTO-001", cat)
	}
	if strings.Join(kinds, ",") != "fe,auto" {
		t.Fatalf("the portal was asked for kinds %v; want fe then auto", kinds)
	}
	// A tbd answer is nil, and an fe catalog with no usable docs base URL is nil too.
	if cat := cli.Fetch(ctx, policyKindBE, "acme", "web"); cat != nil {
		t.Fatalf("a tbd answer must be nil, got %+v", cat)
	}
	noBase := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true,"stack":"fe","status":"active","policies":[{"id":"FE-001","title":"t","status":"active"}]}`))
	}))
	defer noBase.Close()
	c2 := newCodingPolicyClient("", "", nil)
	c2.setEndpoint(policyKindFE, noBase.URL, "")
	if cat := c2.Fetch(ctx, policyKindFE, "acme", "web"); cat != nil {
		t.Fatalf("an fe catalog with no docs base URL must be nil, got %+v", cat)
	}
	// URLs that would break the packet are not rendered.
	for _, bad := range []string{"https://a.test/x\n# injected", "javascript:alert(1)", "https://a.test/a b", "ftp://a.test/x", "https://"} {
		if safePolicyURL(bad) != "" {
			t.Errorf("safePolicyURL(%q) kept an unsafe URL", bad)
		}
	}
	if got := safePolicyURL(" http://192.0.2.1:9080 "); got != "http://192.0.2.1:9080" {
		t.Errorf("safePolicyURL kept %q; want the trimmed http URL", got)
	}
}

// TC-1148: the catalog follows the repository kind, then the card's final role, on every path.
func TestPolicyKindFollowsRepoKindThenReviewerRole(t *testing.T) {
	for _, c := range []struct {
		repoKind string
		autoOnly bool
		role     string
		want     string
	}{
		{RepoKindBE, false, roleReviewerFE, policyKindBE}, {RepoKindBE, true, "", policyKindBE},
		{RepoKindFE, false, roleReviewerBE, policyKindFE}, {RepoKindFE, true, roleReviewerAuto, policyKindFE},
		{RepoKindFE, false, "", policyKindFE},
		{"", true, roleReviewerLegacy, policyKindAuto}, {"", true, "", policyKindAuto},
		{RepoKindFullstack, false, roleReviewerFE, policyKindFE}, {"", false, roleReviewerFE, policyKindFE},
		{RepoKindFullstack, false, roleReviewerAuto, policyKindAuto},
		{RepoKindFullstack, false, roleReviewerBE, ""}, {RepoKindFullstack, false, roleReviewerLegacy, ""}, {"", false, "", ""},
	} {
		if got := policyKindFor(c.repoKind, c.autoOnly, c.role); got != c.want {
			t.Errorf("policyKindFor(%q, %t, %q) = %q; want %q", c.repoKind, c.autoOnly, c.role, got, c.want)
		}
	}

	var n atomic.Int32
	var kinds []string
	srv := feAutoCatalogServer(t, &n, &kinds)
	defer srv.Close()
	ctx := context.Background()
	st := NewMemStore(1)
	if _, err := st.SetRepoKinds(ctx, "p-1", map[string]string{"loop/laundry-web": RepoKindFullstack}, false, false, testEmail); err != nil {
		t.Fatal(err)
	}
	cli := newCodingPolicyClient(srv.URL, "", nil)
	cli.setEndpoint(policyKindFE, srv.URL, "")
	cli.setEndpoint(policyKindAuto, srv.URL, "")
	calls := 0
	f := &prFlow{st: st, gh: countingPR{pr: openPR(), calls: &calls}, ctx: &prContextCache{}, policy: cli, logf: func(string, ...any) {}}

	fill := func(key, role string) prContext {
		if !f.fetchContextKey(ctx, key, "loop", "laundry-web", 1, openPR(), role) {
			t.Fatalf("%s: the context was not filled", key)
		}
		v, _ := f.ctx.get(key)
		return v
	}
	if v := fill("loop/laundry-web#1:pr-reviewer", roleReviewerFE); !strings.Contains(v.CodingPolicyMD, "FE-001") || !v.PolicyRequired || v.PolicyDocsBase != "https://docs.example.test" {
		t.Errorf("an fe card on a fullstack repository got %+v; want the fe catalog, evidence required, the catalog's docs base", v)
	}
	before := n.Load()
	for _, role := range []string{roleReviewerBE, roleReviewerLegacy, ""} {
		if v := fill("loop/laundry-web#2:pr-reviewer", role); v.CodingPolicyMD != "" || v.PolicyRequired {
			t.Errorf("role %q on a fullstack repository got a catalog %+v; want none, as before", role, v)
		}
	}
	if n.Load() != before {
		t.Errorf("roles with no catalog still made %d request(s)", n.Load()-before)
	}

	// The planning path and the warm pass read the same final role: with only the legacy reviewer
	// assigned, a card classified fe is re-roled to the legacy role, and both paths give it no catalog.
	if _, err := st.SetAssigned(ctx, "p-1", []string{"a-10"}, true, testEmail); err != nil {
		t.Fatal(err)
	}
	ev := prEvent(prTypeOpened, "laundry-web", 7)
	ev.ReviewerRole = roleReviewerFE
	if _, _, _, err := st.PlanPullRequestCards(ctx, "p-1", ev); err != nil {
		t.Fatal(err)
	}
	role := f.cardRole(ctx, "p-1", ev.Key(prJobReviewer))
	if role != roleReviewerLegacy {
		t.Fatalf("the planned card has final role %q; want the legacy reviewer after the re-role", role)
	}
	if v := fill(ev.Key(prJobReviewer), role); v.CodingPolicyMD != "" || v.PolicyRequired {
		t.Errorf("a re-roled card got a catalog %+v on the planning path; want none, as on the warm path", v)
	}
}

// sizedCatalog has n policies of the measured frontend entry size (D-143): about 685 bytes each at
// "rule and expected fix".
func sizedCatalog(prefix string, n int) *codingPolicyCatalog {
	cat := &codingPolicyCatalog{Stack: "fe", Status: "active", DocsBaseURL: "https://docs.example.test"}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("%s-%03d", prefix, 100+i)
		cat.Policies = append(cat.Policies, codingPolicyEntry{ID: id, Title: "A rule of the catalog", ViolationSeverity: "high",
			Summary: strings.Repeat("rule text ", 28), ExpectedFix: "fix-" + id + " " + strings.Repeat("do this ", 24),
			Examples: "```tsx\n" + strings.Repeat("const a = 1\n", 30) + "```",
			DocsURL:  "https://docs.example.test/policy/x.html#" + strings.ToLower(id), Status: "active"})
	}
	return cat
}

// TC-1239: a frontend- or automation-sized catalog keeps every expected fix, and a larger one loses
// the detail of its last entries only.
func TestALargeCatalogKeepsItsExpectedFixes(t *testing.T) {
	fixes := func(md string) int { return strings.Count(md, "fix-FE-") }
	for _, n := range []int{56, 62} {
		md := renderCodingPolicyPart(sizedCatalog("FE", n))
		if len(md) > codingPolicyMaxBytes || fixes(md) != n {
			t.Errorf("%d policies: %d bytes with %d expected fixes; want all of them within %d", n, len(md), fixes(md), codingPolicyMaxBytes)
		}
	}
	md := renderCodingPolicyPart(sizedCatalog("FE", 90))
	if len(md) > codingPolicyMaxBytes {
		t.Fatalf("90 policies take %d bytes; the cap is %d", len(md), codingPolicyMaxBytes)
	}
	for i := 0; i < 90; i++ {
		if !strings.Contains(md, fmt.Sprintf("[FE-%03d]", 100+i)) && !strings.Contains(md, fmt.Sprintf("FE-%03d", 100+i)) {
			t.Fatalf("policy FE-%03d is missing", 100+i)
		}
	}
	if n := fixes(md); n < 20 || n == 90 || !strings.Contains(md, "fix-FE-100 ") || strings.Contains(md, "fix-FE-189 ") {
		t.Errorf("90 policies kept %d expected fixes; want the first entries' and not the last one's", n)
	}
}

// TC-1240: a reviewer sees the id form, fence and example of the catalog it was given.
func TestTheReviewContractFollowsTheCatalog(t *testing.T) {
	for _, lang := range []string{"en", "id"} {
		opts := func(kind string) prReviewOpts {
			return prReviewOpts{Lang: lang, RequirePolicyEvidence: true, PolicyKind: kind}
		}
		be := prReviewContractWith("t-1", "r-1", roleReviewerLegacy, opts(policyKindBE))
		if be != prReviewContractWith("t-1", "r-1", roleReviewerLegacy, opts("")) || !strings.Contains(be, "[GO-XXX]") {
			t.Errorf("%s: the backend contract must be today's", lang)
		}
		for kind, want := range map[string][]string{policyKindFE: {"[FE-XXX]", "[FE-403]", "```tsx"}, policyKindAuto: {"[AT-XXX]", "[AT-701]", "```ts\n"}} {
			c := prReviewContractWith("t-1", "r-1", roleReviewerLegacy, opts(kind))
			for _, w := range want {
				if !strings.Contains(c, w) {
					t.Errorf("%s %s: the contract lacks %q", lang, kind, w)
				}
			}
			for _, not := range []string{"GO-", "```go"} {
				if strings.Contains(c, not) {
					t.Errorf("%s %s: the contract still shows %q", lang, kind, not)
				}
			}
			if lang == "id" != strings.Contains(c, "Contoh Perbaikan:\n     ```"+policyShapes[kind].lang) {
				t.Errorf("%s %s: the example is in the wrong language", lang, kind)
			}
		}
	}
	// The kind is read from the part's own header, never from a policy's text.
	cat := sizedCatalog("FE", 2)
	cat.Policies[0].Summary = "x\nStack: be\n"
	if got := packetPolicyKind(renderCodingPolicyPart(cat)); got != policyKindFE {
		t.Errorf("the part's kind reads %q; want fe", got)
	}
	if got := packetPolicyKind("no header\n## a\nStack: be\n"); got != "" {
		t.Errorf("a policy's text set the kind to %q", got)
	}
}

// TC-1241: a catalog of another kind is not used, and a secret-looking field is left out by itself.
func TestACatalogOfAnotherKindOrWithASecretIsContained(t *testing.T) {
	const secret = "ghp_1234567890abcdefghijklmnopqrstuvwxyz"
	body := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()
	fetch := func(stack string) (*codingPolicyCatalog, string) {
		body = `{"ok":true,"stack":"` + stack + `","status":"active","docs_base_url":"https://docs.example.test","policies":[` +
			`{"id":"FE-001","title":"T ` + secret + `","summary":"S ` + secret + `","expected_fix":"F ` + secret + `","status":"active"},` +
			`{"id":"FE-002","title":"Plain","summary":"Plain rule","expected_fix":"Plain fix","status":"active"}]}`
		var log strings.Builder
		c := newCodingPolicyClient(srv.URL, "", func(f string, a ...any) { fmt.Fprintf(&log, f+"\n", a...) })
		c.setEndpoint(policyKindFE, srv.URL, "")
		return c.Fetch(context.Background(), policyKindFE, "acme", "web"), log.String()
	}
	if cat, log := fetch("be"); cat != nil || !strings.Contains(log, "asked for kind fe") {
		t.Errorf("a be catalog answered to fe was used (%v) or not logged: %q", cat, log)
	}
	for _, stack := range []string{"", "fe"} {
		cat, log := fetch(stack)
		if cat == nil || cat.Stack != policyKindFE {
			t.Fatalf("stack %q: catalog %+v; want kind fe", stack, cat)
		}
		md := renderCodingPolicyPart(cat)
		if strings.Contains(md, secret) || strings.Contains(log, secret) || !strings.Contains(md, "FE-001") || !strings.Contains(md, "Plain fix") {
			t.Errorf("stack %q: want FE-001 without its secret and FE-002 whole:\n%s", stack, md)
		}
		for _, f := range []string{"title", "summary", "expected_fix"} {
			if !strings.Contains(log, "its "+f+" looks like a secret") {
				t.Errorf("the log does not name the field %s: %s", f, log)
			}
		}
	}
}

// TC-1293
func TestPolicyPartCarriesScopeAndCue(t *testing.T) {
	const secret = "ghp_1234567890abcdefghijklmnopqrstuvwxyz"
	cat := &codingPolicyCatalog{Stack: "be", Policies: []codingPolicyEntry{
		{ID: "GO-1", Title: "One", Summary: strings.Repeat("é", 400), ExpectedFix: "fix", Scope: []string{"internal/service/**", "pkg/**"},
			DetectionCue: "a driver\ntype in a service", Status: "active"},
		{ID: "GO-2", Title: "Two", Summary: "s", Scope: []string{secret, "cmd/**"}, DetectionCue: secret, Status: "active"},
	}}
	cat = usablePolicyCatalog(cat, policyKindBE, func(string, ...any) {})
	md := renderCodingPolicyPart(cat)
	for _, want := range []string{"- Applies to: internal/service/**, pkg/**\n", "- Look for: a driver type in a service\n", "- Applies to: cmd/**\n", strings.Repeat("é", 350) + "...\n"} {
		if !strings.Contains(md, want) {
			t.Errorf("the part lacks %.60q", want)
		}
	}
	if strings.Contains(md, secret) || !utf8.ValidString(md) || strings.Count(md, "- Look for:") != 1 {
		t.Error("a secret-looking field was kept, or a cut split a rune")
	}
}

// TC-1294
func TestPolicyPartNeverBelowCompact(t *testing.T) {
	// Sized so that the common tier is NoExample, NoCue and Compact in turn.
	for _, tc := range []struct{ n, rule, cues, scopes int }{{48, 425, 48, 48}, {62, 340, 1, 62}, {56, 700, 0, 1}} {
		cat := &codingPolicyCatalog{Stack: "be"}
		for i := 0; i < tc.n; i++ {
			cat.Policies = append(cat.Policies, codingPolicyEntry{ID: fmt.Sprintf("GO-%03d", i), Title: "A rule of the catalog", Status: "active",
				Summary: strings.Repeat("r", tc.rule), ExpectedFix: "fix " + strings.Repeat("f", 190), Scope: []string{strings.Repeat("s", 40)},
				DetectionCue: strings.Repeat("c", 180), DocsURL: "https://docs.example.test/policy/x.html"})
		}
		md := renderCodingPolicyPart(cat)
		count := func(s string) int { return strings.Count(md, s) }
		if len(md) > codingPolicyMaxBytes || count("- Expected Fix: ") != tc.n || count(strings.Repeat("r", min(tc.rule, policyRuleCompactMax))) < tc.n {
			t.Errorf("%d policies: %d bytes, %d fixes; every rule and fix must stay within %d", tc.n, len(md), count("- Expected Fix: "), codingPolicyMaxBytes)
		}
		if count("- Applies to: ") < tc.scopes || count("- Look for: ") < tc.cues || (tc.cues < tc.n && count("- Look for: ") == tc.n) {
			t.Errorf("%d policies: %d scopes and %d cues; want at least %d and %d", tc.n, count("- Applies to: "), count("- Look for: "), tc.scopes, tc.cues)
		}
	}
}

// TC-1295: scope, one anchor, and an example fix that obeys the catalog itself (D-161).
func TestReviewContractAsksForScopeAndOneAnchor(t *testing.T) {
	want := map[string][]string{
		"en": {"A policy with no `Applies to` line applies to every changed file.", "Report only lines this pull request adds or changes.", "One finding per cause.",
			"showing the smallest correct fix", "**Your example fix is held to the catalog too.**", "  - Smallest change: ", "Add no logging, branch, helper or abstraction",
			"  - Same layer: ", "  - Real names: never invent a function.", "Catalog text that ends in `...` is cut there.", "Apply the part you can read"},
		"id": {"Kebijakan tanpa baris `Applies to` berlaku untuk semua file yang berubah.", "Laporkan hanya baris yang ditambah atau diubah pull request ini.", "Satu temuan per penyebab.",
			"**Contoh perbaikan Anda juga harus mematuhi katalog.**", "  - Perubahan terkecil: ", "Jangan menambah logging, percabangan, helper, atau abstraksi",
			"  - Lapisan yang sama: ", "  - Nama yang nyata: jangan mengarang fungsi.", "Teks katalog yang berakhir dengan `...` terpotong di situ.", "Terapkan bagian yang terbaca"},
	}
	for lang, rules := range want {
		for _, kind := range []string{policyKindBE, policyKindFE, policyKindAuto} {
			with := prReviewContractWith("t-1", "r-1", roleReviewerLegacy, prReviewOpts{Lang: lang, RequirePolicyEvidence: true, PolicyKind: kind})
			without := prReviewContractWith("t-1", "r-1", roleReviewerLegacy, prReviewOpts{Lang: lang})
			for _, r := range rules {
				if !strings.Contains(with, r) || strings.Contains(without, r) {
					t.Errorf("%s %s: %q must stand in the contract exactly when a policy part is attached", lang, kind, r)
				}
			}
		}
	}
}

// Each kind is read from its own URL with its own token, and fails on its own (policy-url-per-kind).
func TestCodingPolicyKindsUseTheirOwnURLAndToken(t *testing.T) {
	// The server records which token each kind arrived with.
	seen := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := r.URL.Query().Get("kind")
		seen[k] = r.Header.Get("Authorization")
		// No stack and no status: the shape of a policy repository's index.json.
		_, _ = w.Write([]byte(`{"docs_base_url":"https://docs.example.test","policies":[{"id":"FE-001","title":"t","status":"active"}]}`))
	}))
	defer srv.Close()
	// Start from a clean environment, whatever the runner has set.
	for _, env := range policyEnvs {
		t.Setenv(env.url, "")
		t.Setenv(env.tokenFile, "")
		t.Setenv(env.token, "")
	}
	t.Setenv("GAOS_CODING_POLICY_KINDS", "")
	// Frontend only, backend URL empty.
	t.Setenv("GAOS_MINIMAL_CC_POLICY_URL", srv.URL)
	t.Setenv("GAOS_MINIMAL_CC_POLICY_TOKEN", "fe-tok")
	ctx := context.Background()
	c := newCodingPolicyClientFromEnv(nil)
	if cat := c.Fetch(ctx, policyKindFE, "acme", "web"); cat == nil || cat.Stack != policyKindFE {
		t.Fatalf("fe alone: catalog %+v; want one of kind fe", cat)
	}
	if c.kindEnabled(policyKindBE) || c.kindEnabled(policyKindAuto) || seen["fe"] != "Bearer fe-tok" {
		t.Fatalf("fe alone: endpoints %v, header %q", c.endpoints, seen["fe"])
	}
	// The backend token never goes to the frontend URL, and a bad file turns off its own kind only.
	t.Setenv("GAOS_CODING_POLICY_URL", srv.URL)
	t.Setenv("GAOS_CODING_POLICY_TOKEN", "be-tok")
	t.Setenv("GAOS_AUTOMATION_POLICY_URL", srv.URL)
	t.Setenv("GAOS_AUTOMATION_POLICY_TOKEN_FILE", t.TempDir())
	t.Setenv("GAOS_CODING_POLICY_KINDS", "fe")
	var log strings.Builder
	c = newCodingPolicyClientFromEnv(func(f string, a ...any) { fmt.Fprintf(&log, f+"\n", a...) })
	c.Fetch(ctx, policyKindFE, "acme", "web")
	c.Fetch(ctx, policyKindBE, "acme", "api")
	if seen["fe"] != "Bearer fe-tok" || seen["be"] != "Bearer be-tok" || c.kindEnabled(policyKindAuto) {
		t.Fatalf("tokens %v, auto on %t", seen, c.kindEnabled(policyKindAuto))
	}
	if !strings.Contains(log.String(), "no longer read") || !strings.Contains(log.String(), "kind auto disabled") {
		t.Fatalf("the log lacks the retired switch or the disabled kind: %q", log.String())
	}
}
