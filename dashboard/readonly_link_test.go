package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReadOnlyTokenSignAndVerify(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Unix(1_700_000_000, 0).UTC()
	want := roTokenPayload{
		ProductID: "p-6",
		Kind:      "inbox",
		TargetID:  "qa-blocked-job-1",
		Exp:       now.Add(time.Hour).Unix(),
	}
	tok, err := signROToken(key, want)
	if err != nil {
		t.Fatalf("signROToken: %v", err)
	}
	got, err := verifyROToken(key, tok, now)
	if err != nil {
		t.Fatalf("verifyROToken: %v", err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if _, err := verifyROToken(key, tok+"x", now); err != errROInvalid {
		t.Fatalf("tampered token err = %v, want %v", err, errROInvalid)
	}
	if _, err := verifyROToken(key, tok, now.Add(2*time.Hour)); err != errROExpired {
		t.Fatalf("expired token err = %v, want %v", err, errROExpired)
	}
}

func TestReadOnlyLinkMintAndView(t *testing.T) {
	s, _ := newTestServer(t)
	const qaTok = "gaos_test_qa_token_0123456789abcdef012345"
	sum := sha256.Sum256([]byte(qaTok))
	s.api = &apiConfig{
		qaSum:      sum,
		hasQA:      true,
		qaProducts: map[string]bool{"p-1": true},
		clients: []*apiClient{{
			Name:     "qa-tools",
			scope:    scopeQA,
			sum:      sum,
			products: map[string]bool{"p-1": true},
		}},
	}
	s.nt = &notifier{publicURL: "https://gaos.example.test/app"}

	// Seed an external inbox item on p-1 so GET /ro/{token} can render it.
	_, _, _, err := s.store.AskExternal(t.Context(), "p-1", ExternalAsk{
		ExternalID: "qa-blocked-job-42",
		Title:      "Blocked: TC-AUDLOG-010",
		Question:   "Staging has no non-admin account configured.",
		Context:    "See PR #164 for details.",
		Options:    []QuestionOption{{Label: "Fixed — retry"}, {Label: "Mark blocked"}},
	})
	if err != nil {
		t.Fatalf("AskExternal: %v", err)
	}

	h := s.routes()

	// Mint without auth → 401.
	req := httptest.NewRequest(http.MethodPost, "/v1/products/p-1/readonly-links",
		bytes.NewBufferString(`{"kind":"inbox","targetId":"qa-blocked-job-42"}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated mint status = %d, want 401", w.Code)
	}

	// Mint with QA token → 200 + tokenized URL.
	req = httptest.NewRequest(http.MethodPost, "/v1/products/p-1/readonly-links",
		bytes.NewBufferString(`{"kind":"inbox","targetId":"qa-blocked-job-42","ttlHours":24}`))
	req.Header.Set("Authorization", "Bearer "+qaTok)
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("mint status = %d body=%s", w.Code, w.Body.String())
	}
	var out apiReadOnlyLinkOut
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode mint reply: %v", err)
	}
	if !strings.HasPrefix(out.URL, "https://gaos.example.test/app/ro/v1.") {
		t.Fatalf("unexpected readonly URL: %q", out.URL)
	}
	tok := strings.TrimPrefix(out.URL, "https://gaos.example.test/app/ro/")

	// Open GET /ro/{token} completely signed-out (no cookie) → 200 HTML.
	vreq := httptest.NewRequest(http.MethodGet, "/ro/"+tok, nil)
	vw := httptest.NewRecorder()
	h.ServeHTTP(vw, vreq)
	if vw.Code != http.StatusOK {
		t.Fatalf("GET /ro/{token} status = %d body=%s", vw.Code, vw.Body.String())
	}
	if got := vw.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Fatalf("Referrer-Policy = %q, want no-referrer", got)
	}
	if got := vw.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	body := vw.Body.String()
	for _, want := range []string{
		"GAOS · Read-only",
		"Blocked: TC-AUDLOG-010",
		"Staging has no non-admin account configured.",
		`data-theme="dark"`,
		`[data-theme="light"]`,
		`id="roThemeBtn"`,
		`gaos_theme`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("HTML missing %q", want)
		}
	}

	// Tampered token → 404.
	tw := httptest.NewRecorder()
	h.ServeHTTP(tw, httptest.NewRequest(http.MethodGet, "/ro/"+tok+"bad", nil))
	if tw.Code != http.StatusNotFound {
		t.Fatalf("tampered GET /ro status = %d, want 404", tw.Code)
	}
}
