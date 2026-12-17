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
