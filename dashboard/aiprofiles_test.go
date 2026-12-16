package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testAIKeyBase64() string {
	b := make([]byte, 32)
	for i := range b {
		b[i] = byte(i + 1)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func TestAIProfileCryptoSealOpenAndAAD(t *testing.T) {
	sealer, err := newAIProfileSealerFromBase64(testAIKeyBase64())
	if err != nil {
		t.Fatalf("newAIProfileSealerFromBase64: %v", err)
	}
	blob, err := sealer.Seal("t1", "p1", "auth", []byte(`{"login_id":"u","secret_key":"s"}`))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if strings.Contains(blob, "secret_key") {
		t.Fatalf("sealed blob leaked plaintext")
	}
	plain, err := sealer.Open("t1", "p1", "auth", blob)
	if err != nil || string(plain) != `{"login_id":"u","secret_key":"s"}` {
		t.Fatalf("Open: got %q err=%v", plain, err)
	}
	if _, err := sealer.Open("t2", "p1", "auth", blob); err == nil {
		t.Fatalf("Open with wrong tenant AAD must fail")
	}
	if _, err := sealer.Open("t1", "p2", "auth", blob); err == nil {
		t.Fatalf("Open with wrong profile AAD must fail")
	}
	if _, err := newAIProfileSealerFromBase64("short"); err == nil {
		t.Fatalf("short key must be rejected")
	}
}

func TestAIProfileCRUDAndDefaultInvariant(t *testing.T) {
	st := NewMemStore(1)
	ctx := context.Background()
	p1 := AIProfile{ID: "p1", Name: "Primary", GatewayType: aiGatewayAIManager, BaseURL: "https://gw1.example.com", AuthType: aiAuthNone, DefaultTier: aiTierHeavy, Chain: []FallbackStep{{Provider: "pool-a"}}}
	if _, err := st.SaveAIProfile(ctx, p1, -1, false, "admin@example.com"); err != nil {
		t.Fatalf("Save p1: %v", err)
	}
	// First profile becomes default automatically; deleting it is refused.
	if _, err := st.DeleteAIProfile(ctx, "p1", "admin@example.com"); err != errAIProfileDeleteDefault {
		t.Fatalf("delete default: got %v want errAIProfileDeleteDefault", err)
	}
	p2 := AIProfile{ID: "p2", Name: "Backup", GatewayType: aiGatewayAIManager, BaseURL: "https://gw2.example.com", AuthType: aiAuthNone, DefaultTier: aiTierStandard, Chain: []FallbackStep{{Provider: "pool-b"}}}
	if _, err := st.SaveAIProfile(ctx, p2, -1, false, "admin@example.com"); err != nil {
		t.Fatalf("Save p2: %v", err)
	}
	if _, err := st.SetDefaultAIProfile(ctx, "p2", "admin@example.com"); err != nil {
		t.Fatalf("SetDefault p2: %v", err)
	}
	list, _ := st.AIProfiles(ctx)
	if len(list) != 2 || list[0].ID != "p2" || !list[0].IsDefault || list[1].IsDefault {
		t.Fatalf("unexpected default order: %+v", list)
	}
	// Stale rev on update is rejected.
	if _, err := st.SaveAIProfile(ctx, p2, 999, true, "admin@example.com"); err != errAIProfileStale {
		t.Fatalf("stale rev: got %v want errAIProfileStale", err)
	}
	// Now p1 is non-default and can be deleted.
	if _, err := st.DeleteAIProfile(ctx, "p1", "admin@example.com"); err != nil {
		t.Fatalf("Delete p1: %v", err)
	}
	// Regression: SetAdapter holds MemStore.mu.Lock() while calling Target(); must not deadlock.
	router := &AIProfileRouter{Store: st, Tenant: "t1", Switch: st.AIFlag()}
	st.SetAdapter(&AIMAdapter{Router: router, Tenant: "t1"})
}

func TestAIProfileTierPairFallbackChain(t *testing.T) {
	type seenReq struct {
		ReqID      string
		Provider   string
		Model      string
		NoFallback bool
		NewSession bool
		SessionID  string
	}
	var seen []seenReq
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat":
			var body ChatRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			seen = append(seen, seenReq{
				ReqID:      r.Header.Get("X-Request-ID"),
				Provider:   body.Provider,
				Model:      body.Model,
				NoFallback: body.NoFallback,
				NewSession: body.NewSession,
				SessionID:  body.SessionID,
			})
			switch len(seen) {
			case 1:
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"weekly limit","error_code":"quota_exhausted"}`))
			case 2:
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"error":"worker down"}`))
			default:
				w.WriteHeader(http.StatusAccepted)
			}
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/requests/"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"---gaos-handoff\nstatus: done\ntask: t-1\nrun: r-1\nsummary: ok\n---","provider":"backup-a","model":"m-backup","session_id":"s-new"}`))
		}
	}))
	defer srv.Close()

	st := NewMemStore(1)
	sealer, _ := newAIProfileSealerFromBase64(testAIKeyBase64())
	router := &AIProfileRouter{Store: st, Sealer: sealer, Tenant: "t1", Switch: switchedOnFlag(), AllowPrivate: true}
	_, err := st.SaveAIProfile(context.Background(), AIProfile{
		ID:          "chain-1",
		Name:        "Tier Chain",
		GatewayType: aiGatewayAIManager,
		BaseURL:     srv.URL,
		AuthType:    aiAuthNone,
		DefaultTier: aiTierStandard,
		IsDefault:   true,
		Chain: []FallbackStep{
			{Provider: "pool-a", HeavyModel: "heavy-1", StandardModel: "std-1", FallbackOn: []string{aiFallbackQuota, aiFallbackUnavailable}},
			{Provider: "pool-a", HeavyModel: "heavy-2", StandardModel: "std-2", FallbackOn: []string{aiFallbackQuota, aiFallbackUnavailable}},
			{Provider: "backup-a", FallbackOn: []string{aiFallbackQuota, aiFallbackUnavailable}},
		},
	}, -1, false, "admin@example.com")
	if err != nil {
		t.Fatalf("SaveAIProfile: %v", err)
	}

	ad := &AIMAdapter{Router: router, Tenant: "t1", PollEvery: time.Millisecond, Deadline: 5 * time.Second}
	pkt := Packet{DeskID: "p-1", TaskID: "t-1", RunID: "r-1", Parts: []PacketPart{{Kind: KindTask, Path: "task.md", Body: "do work"}}}
	cleared, _, err := Screen(EgressPolicy{}, Target{}, pkt)
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	att, err := ad.turn(context.Background(), cleared, "existing-sess")
	if err != nil {
		t.Fatalf("turn: %v", err)
	}
	if len(seen) != 3 {
		t.Fatalf("attempts = %d, want 3", len(seen))
	}
	if seen[0].Model != "std-1" || seen[1].Model != "std-2" || seen[2].Provider != "backup-a" {
		t.Fatalf("unexpected chain models/providers: %+v", seen)
	}
	if seen[0].ReqID == seen[1].ReqID || seen[1].ReqID == seen[2].ReqID {
		t.Fatalf("per-step X-Request-ID must be distinct: %+v", seen)
	}
	if !seen[2].NewSession || seen[2].SessionID != "" {
		t.Fatalf("cross-provider fallback must start a new session: %+v", seen[2])
	}
	if att.Provider != "backup-a" || att.Model != "m-backup" {
		t.Fatalf("Attempt must record winning provider/model: got %q/%q", att.Provider, att.Model)
	}
}

func TestAIProfileHandlersSecurityAndRender(t *testing.T) {
	adminFile := filepath.Join(t.TempDir(), "admins")
	if err := os.WriteFile(adminFile, []byte("boss@example.com\n"), 0o600); err != nil {
		t.Fatalf("write admin file: %v", err)
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", adminFile)
	st := NewMemStore(1)
	sealer, _ := newAIProfileSealerFromBase64(testAIKeyBase64())
	rend, err := NewRenderer(false, "")
	if err != nil {
		t.Fatalf("newRenderer: %v", err)
	}
	router := &AIProfileRouter{Store: st, Sealer: sealer, Tenant: "t1", Switch: st.AIFlag(), AllowPrivate: true}
	s := &server{store: st, rend: rend, aiSealer: sealer, aiRouter: router, aiTenant: "t1"}

	postForm := func(path, email string, vals url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req = req.WithContext(context.WithValue(req.Context(), sessionKey{}, session{Email: email}))
		rec := httptest.NewRecorder()
		switch {
		case path == "/integrations/ai-profiles":
			s.handleAIProfileSave(rec, req)
		case strings.HasSuffix(path, "/default"):
			req.SetPathValue("id", strings.Split(strings.TrimPrefix(path, "/integrations/ai-profiles/"), "/")[0])
			s.handleAIProfileDefault(rec, req)
		case strings.HasSuffix(path, "/delete"):
			req.SetPathValue("id", strings.Split(strings.TrimPrefix(path, "/integrations/ai-profiles/"), "/")[0])
			s.handleAIProfileDelete(rec, req)
		}
		return rec
	}

	chain := `[{"provider":"pool-a","heavy_model":"m-heavy","standard_model":"m-std","fallback_on":["quota","unavailable"]}]`
	vals := url.Values{
		"name":         {"Main Pool"},
		"base_url":     {"https://gw-a.example.com"},
		"auth_type":    {"basic"},
		"login_id":     {"u1"},
		"secret_key":   {"super-secret-value"},
		"default_tier": {"heavy"},
		"chain_json":   {chain},
	}

	// Non-admin is refused with 403.
	if rec := postForm("/integrations/ai-profiles", "viewer@example.com", vals); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin save: got %d want 403", rec.Code)
	}
	// Admin saves profile; rendered HTML must never contain the plaintext secret.
	rec := postForm("/integrations/ai-profiles", "boss@example.com", vals)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin save: got %d (%s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret-value") {
		t.Fatalf("rendered integrations page leaked plaintext secret")
	}

	// Anti-exfiltration guard: editing BaseURL with blank secret must be rejected with 422.
	editHijack := url.Values{
		"mode":         {"edit"},
		"id":           {"main-pool"},
		"rev":          {"1"},
		"name":         {"Main Pool"},
		"base_url":     {"https://attacker.example.com"},
		"auth_type":    {"basic"},
		"default_tier": {"heavy"},
		"chain_json":   {chain},
	}
	if rec := postForm("/integrations/ai-profiles", "boss@example.com", editHijack); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("URL change with blank secret: got %d want 422", rec.Code)
	}
}
