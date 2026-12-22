package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	srv := httptest.NewServer(knowsWhatItAccepted(func(w http.ResponseWriter, r *http.Request) {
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

func TestCentralizedAIProfileSyncsAndGatesChainWorkspaces(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	st.AIFlag().Store(true)
	sealer, _ := newAIProfileSealerFromBase64(testAIKeyBase64())

	// Fake gateway tracking workspace provisions per vendor.
	synced := map[string]map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vendor := r.URL.Query().Get("provider")
		if vendor == "" {
			vendor = VendorClaude
		}
		if synced[vendor] == nil {
			synced[vendor] = map[string]string{}
		}
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/admin/workspaces/") && strings.HasSuffix(r.URL.Path, "/files"):
			wsID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/admin/workspaces/"), "/files")
			d, ok := synced[vendor][wsID]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(WorkspaceManifest{ID: wsID, Digest: d})
		case r.Method == http.MethodPost && r.URL.Path == "/admin/workspaces/provision":
			var body struct {
				ID    string          `json:"id"`
				Files []WorkspaceFile `json:"files"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			bf := make([]BlueprintFile, len(body.Files))
			for i, f := range body.Files {
				sum := sha256.Sum256([]byte(f.Content))
				bf[i] = BlueprintFile{Path: f.Path, Content: f.Content, SHA256: hex.EncodeToString(sum[:])}
			}
			d := BlueprintDigest(bf)
			synced[vendor][body.ID] = d
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"workspace": WorkspaceManifest{ID: body.ID, Digest: d, Created: true}})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/admin/workspaces/") && strings.HasSuffix(r.URL.Path, "/files"):
			wsID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/admin/workspaces/"), "/files")
			var body struct {
				Files []WorkspaceFile `json:"files"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			bf := make([]BlueprintFile, len(body.Files))
			for i, f := range body.Files {
				sum := sha256.Sum256([]byte(f.Content))
				bf[i] = BlueprintFile{Path: f.Path, Content: f.Content, SHA256: hex.EncodeToString(sum[:])}
			}
			d := BlueprintDigest(bf)
			synced[vendor][wsID] = d
			_ = json.NewEncoder(w).Encode(WorkspaceManifest{ID: wsID, Digest: d})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	adminSealed, _ := sealer.Seal("t1", "agy-primary", "admin", []byte("adm-key"))
	prof := AIProfile{
		ID:             "agy-primary",
		Name:           "Antigravity Primary",
		GatewayType:    aiGatewayAIManager,
		BaseURL:        srv.URL,
		AuthType:       aiAuthNone,
		AdminKeySealed: adminSealed,
		HasAdminKey:    true,
		DefaultTier:    aiTierHeavy,
		IsDefault:      true,
		Chain: []FallbackStep{
			{Provider: VendorAntigravity, HeavyModel: "gemini-2.5-pro", FallbackOn: []string{aiFallbackQuota, aiFallbackUnavailable}},
			{Provider: VendorClaude, HeavyModel: "claude-sonnet-4-6", FallbackOn: []string{aiFallbackQuota, aiFallbackUnavailable}},
		},
	}
	if _, err := st.SaveAIProfile(ctx, prof, -1, false, "admin@example.com"); err != nil {
		t.Fatalf("SaveAIProfile: %v", err)
	}
	router := &AIProfileRouter{Store: st, Sealer: sealer, Tenant: "t1", Switch: st.AIFlag(), AllowPrivate: true}
	ad := &AIMAdapter{Router: router, Tenant: "t1"}
	st.SetAdapter(ad)

	// Product keeps default empty m.Vendors (which previously meant Claude-only).
	deskID := st.desks[0].ID
	if _, err := st.PublishBlueprint(ctx, deskID); err != nil {
		t.Fatalf("PublishBlueprint: %v", err)
	}

	// Negative: before syncing, blueprintGate must refuse because antigravity has no Blueprint.
	st.mu.RLock()
	_, drift := st.blueprintGate(deskID)
	st.mu.RUnlock()
	if drift == nil || drift.Rule != RuleBlueprintDrift || !strings.Contains(drift.Reason, "Antigravity") {
		t.Fatalf("expected blueprint drift naming Antigravity, got %+v", drift)
	}

	// Positive: SyncBlueprint syncs every provider in the active profile's chain (antigravity + claude).
	if _, err := st.SyncBlueprint(ctx, deskID); err != nil {
		t.Fatalf("SyncBlueprint: %v", err)
	}
	wsID := ad.WorkspaceFor(deskID)
	revID := ad.ReviewWorkspaceFor(deskID)
	for _, v := range []string{VendorAntigravity, VendorClaude} {
		if synced[v][wsID] == "" || synced[v][revID] == "" {
			t.Fatalf("expected both main and review workspaces synced for %s, got %+v", v, synced[v])
		}
	}
	st.mu.RLock()
	_, drift = st.blueprintGate(deskID)
	st.mu.RUnlock()
	if drift != nil {
		t.Fatalf("expected drift cleared after sync, got %+v", drift)
	}
}

func TestCentralizedAIProfileDispatchSessionAndCloseRunProvider(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	st.AIFlag().Store(true)
	sealer, _ := newAIProfileSealerFromBase64(testAIKeyBase64())

	profAgy := AIProfile{
		ID:          "agy-default",
		Name:        "Antigravity Default",
		GatewayType: aiGatewayAIManager,
		BaseURL:     "https://gw.example.com",
		AuthType:    aiAuthNone,
		DefaultTier: aiTierHeavy,
		IsDefault:   true,
		Chain: []FallbackStep{
			{Provider: VendorAntigravity, HeavyModel: "gemini-2.5-pro", FallbackOn: []string{aiFallbackQuota, aiFallbackUnavailable}},
		},
	}
	if _, err := st.SaveAIProfile(ctx, profAgy, -1, false, "admin@example.com"); err != nil {
		t.Fatalf("SaveAIProfile agy: %v", err)
	}
	router := &AIProfileRouter{Store: st, Sealer: sealer, Tenant: "t1", Switch: st.AIFlag(), AllowPrivate: true}
	ad := &AIMAdapter{Router: router, Tenant: "t1", Model: "claude-sonnet-4-6"}
	st.SetAdapter(ad)

	deskID := st.desks[0].ID
	st.mu.RLock()
	gotVendor, gotModel := st.vendorForLocked(deskID, "implementer")
	st.mu.RUnlock()
	if gotVendor != VendorAntigravity || gotModel != "gemini-2.5-pro" {
		t.Fatalf("vendorForLocked: got %q/%q want antigravity/gemini-2.5-pro", gotVendor, gotModel)
	}

	// Seed one task so Board() and sessionForLocked() have a task to inspect.
	taskID := "t-agy-1"
	st.mu.Lock()
	st.tasks = append(st.tasks, TaskRecord{
		ID: taskID, DeskID: deskID, Title: "Test Antigravity task", Role: "implementer", Status: StatusReady,
	})
	st.mu.Unlock()

	// Board cards reflect the centralized default AI profile's primary provider.
	board, err := st.Board(ctx, deskID)
	if err != nil {
		t.Fatalf("Board: %v", err)
	}
	if len(board.Cards) == 0 || board.Cards[0].Vendor != VendorAntigravity {
		t.Fatalf("board card vendor = %q, want antigravity", board.Cards[0].Vendor)
	}

	// closeRun persists att.Provider, and sessionForLocked resumes matching antigravity sessions.
	runID := runIDFor(taskID, 1)
	now := time.Now().Unix()
	st.mu.Lock()
	st.startRun(TaskRunRecord{
		ID: runID, TaskID: taskID, DeskID: deskID, Attempt: 1,
		Status: RunStatusRunning, Provider: VendorClaude, StartedAt: now,
	})
	st.closeRun(runID, Attempt{
		Provider: VendorAntigravity, Model: "gemini-2.5-pro", SessionID: "sess-agy-1", ExitClass: ExitRan,
	}, nil)
	var recorded string
	for _, r := range st.runs {
		if r.ID == runID {
			recorded = r.Provider
		}
	}
	sessID, reason := st.sessionForLocked(taskID, ad, VendorAntigravity, "gemini-2.5-pro", now+10)
	st.mu.Unlock()
	if recorded != VendorAntigravity {
		t.Fatalf("closeRun did not persist att.Provider: got %q want antigravity", recorded)
	}
	if sessID != "sess-agy-1" || reason != "" {
		t.Fatalf("expected antigravity session resume, got sess=%q reason=%q", sessID, reason)
	}

	// Negative: switching default AI profile to Claude opens a new session (SessionVendor).
	profClaude := AIProfile{
		ID:          "claude-default",
		Name:        "Claude Default",
		GatewayType: aiGatewayAIManager,
		BaseURL:     "https://gw.example.com",
		AuthType:    aiAuthNone,
		DefaultTier: aiTierHeavy,
		IsDefault:   true,
		Chain:       []FallbackStep{{Provider: VendorClaude, HeavyModel: "claude-sonnet-4-6"}},
	}
	if _, err := st.SaveAIProfile(ctx, profClaude, -1, false, "admin@example.com"); err != nil {
		t.Fatalf("SaveAIProfile claude: %v", err)
	}
	st.mu.RLock()
	v2, m2 := st.vendorForLocked(deskID, "implementer")
	sess2, reason2 := st.sessionForLocked(taskID, ad, v2, m2, now+20)
	st.mu.RUnlock()
	if v2 != VendorClaude || sess2 != "" || reason2 != SessionVendor {
		t.Fatalf("switching default profile must open new session: v=%q sess=%q reason=%q", v2, sess2, reason2)
	}
}

func TestCentralizedAIProfileSwitchProbeAndTarget(t *testing.T) {
	ctx := context.Background()
	st := NewMemStore(1)
	// Switch starts OFF; probeAdapter must still validate against the active profile's chain.
	st.AIFlag().Store(false)
	sealer, _ := newAIProfileSealerFromBase64(testAIKeyBase64())

	providers := []string{VendorAntigravity}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/providers" {
			var list []map[string]any
			for _, p := range providers {
				list = append(list, map[string]any{"name": p, "available": true})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"providers": list})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	profAgy := AIProfile{
		ID:          "agy-only",
		Name:        "Antigravity Only",
		GatewayType: aiGatewayAIManager,
		BaseURL:     srv.URL,
		AuthType:    aiAuthNone,
		DefaultTier: aiTierHeavy,
		Local:       true,
		IsDefault:   true,
		Chain:       []FallbackStep{{Provider: VendorAntigravity, HeavyModel: "gemini-2.5-pro"}},
	}
	if _, err := st.SaveAIProfile(ctx, profAgy, -1, false, "admin@example.com"); err != nil {
		t.Fatalf("SaveAIProfile: %v", err)
	}
	router := &AIProfileRouter{Store: st, Sealer: sealer, Tenant: "t1", Switch: st.AIFlag(), AllowPrivate: true}
	ad := &AIMAdapter{Router: router, Tenant: "t1", Provider: "anthropic", Local: false}
	st.SetAdapter(ad)

	// Positive: probeAdapter passes when gateway only exposes antigravity (no claude).
	if err := probeAdapter(ctx, ad); err != nil {
		t.Fatalf("probeAdapter with antigravity-only gateway failed: %v", err)
	}

	// Egress target reflects live profile (Provider=antigravity, Local=true).
	st.mu.RLock()
	tgt := st.egressTargetLocked()
	st.mu.RUnlock()
	if tgt.Provider != VendorAntigravity || !tgt.Local {
		t.Fatalf("egressTargetLocked: got %+v want {Provider:antigravity Local:true}", tgt)
	}

	// Negative: probeAdapter fails when gateway exposes none of the active profile's chain providers.
	providers = []string{VendorClaude}
	if err := probeAdapter(ctx, ad); err == nil {
		t.Fatalf("probeAdapter must fail when gateway lacks all providers in active profile chain")
	}
}

// TC-1220: ai-manager's 400 "model ... is not offered by provider ..." is its own typed error.
func TestStatusErrorTypesAModelNotOfferedBadRequest(t *testing.T) {
	err := statusError(http.StatusBadRequest, []byte(`{"error":"model \"old\" is not offered by provider antigravity; allowed: new"}`))
	if !errors.Is(err, ErrModelNotOffered) {
		t.Fatalf("a 400 naming a model the provider does not offer must be ErrModelNotOffered, got %v", err)
	}
	if !strings.Contains(err.Error(), `model "old" is not offered`) {
		t.Fatalf("the gateway's own sentence must stay as detail, got %q", err.Error())
	}
	if other := statusError(http.StatusBadRequest, []byte(`{"error":"prompt is empty"}`)); errors.Is(other, ErrModelNotOffered) {
		t.Fatalf("an unrelated 400 must not be ErrModelNotOffered, got %v", other)
	}
}

// TC-1221: a step naming a retired model is skipped and the next step serves the turn; when
// every step is stale the real error surfaces instead of an empty attempt.
func TestAProfileStepWithARetiredModelFallsThroughToTheNextStep(t *testing.T) {
	run := func(stepModels ...string) (int, string, error) {
		var posts int
		srv := httptest.NewServer(knowsWhatItAccepted(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/chat":
				var body ChatRequest
				_ = json.NewDecoder(r.Body).Decode(&body)
				posts++
				if body.Model == "retired" {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":"model \"retired\" is not offered by provider pool-a; allowed: current"}`))
					return
				}
				w.WriteHeader(http.StatusAccepted)
			case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/requests/"):
				_, _ = w.Write([]byte(`{"text":"---gaos-handoff\nstatus: done\ntask: t-1\nrun: r-1\nsummary: ok\n---","provider":"pool-a","model":"current","session_id":"s"}`))
			}
		}))
		defer srv.Close()
		st := NewMemStore(1)
		sealer, _ := newAIProfileSealerFromBase64(testAIKeyBase64())
		router := &AIProfileRouter{Store: st, Sealer: sealer, Tenant: "t1", Switch: switchedOnFlag(), AllowPrivate: true}
		var chain []FallbackStep
		for _, m := range stepModels {
			chain = append(chain, FallbackStep{Provider: "pool-a", HeavyModel: m})
		}
		if _, err := st.SaveAIProfile(context.Background(), AIProfile{ID: "p", Name: "P", GatewayType: aiGatewayAIManager,
			BaseURL: srv.URL, AuthType: aiAuthNone, DefaultTier: aiTierHeavy, IsDefault: true, Chain: chain}, -1, false, "a@example.com"); err != nil {
			t.Fatalf("SaveAIProfile: %v", err)
		}
		ad := &AIMAdapter{Router: router, Tenant: "t1", PollEvery: time.Millisecond, Deadline: 5 * time.Second}
		cleared, _, err := Screen(EgressPolicy{}, Target{}, Packet{DeskID: "p-1", TaskID: "t-1", RunID: "r-1",
			Parts: []PacketPart{{Kind: KindTask, Path: "task.md", Body: "do work"}}})
		if err != nil {
			t.Fatalf("Screen: %v", err)
		}
		att, err := ad.turn(context.Background(), cleared, "")
		return posts, att.Model, err
	}
	posts, model, err := run("retired", "current")
	if err != nil || posts != 2 || model != "current" {
		t.Fatalf("a retired model must fall through to the next step: posts=%d model=%q err=%v", posts, model, err)
	}
	if _, _, err := run("retired", "retired"); !errors.Is(err, ErrModelNotOffered) {
		t.Fatalf("when every step is stale the last error must surface, got %v", err)
	}
}

// TC-1222: saving a profile, and its Test button, know which models the gateway offers.
func TestAIProfileSaveAndTestKnowWhichModelsTheGatewayOffers(t *testing.T) {
	adminFile := filepath.Join(t.TempDir(), "admins")
	if err := os.WriteFile(adminFile, []byte("boss@example.com\n"), 0o600); err != nil {
		t.Fatalf("write admin file: %v", err)
	}
	t.Setenv("GAOS_AUTOFIX_ADMINS", adminFile)
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/providers" {
			_, _ = w.Write([]byte(`{"providers":[{"name":"pool-a","available":true,"default_model":"current","models":["current","newer"]}]}`))
		}
	}))
	defer gw.Close()
	st := NewMemStore(1)
	sealer, _ := newAIProfileSealerFromBase64(testAIKeyBase64())
	rend, err := NewRenderer(false, "")
	if err != nil {
		t.Fatalf("newRenderer: %v", err)
	}
	router := &AIProfileRouter{Store: st, Sealer: sealer, Tenant: "t1", Switch: st.AIFlag(), AllowPrivate: true}
	s := &server{store: st, rend: rend, aiSealer: sealer, aiRouter: router, aiTenant: "t1"}
	post := func(path, id string, vals url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(vals.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req = req.WithContext(context.WithValue(req.Context(), sessionKey{}, session{Email: "boss@example.com"}))
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		if strings.HasSuffix(path, "/test") {
			s.handleAIProfileTest(rec, req)
		} else {
			s.handleAIProfileSave(rec, req)
		}
		return rec
	}
	form := func(id, base, model string) url.Values {
		return url.Values{"id": {id}, "name": {"P " + id}, "base_url": {base}, "auth_type": {"none"}, "default_tier": {"heavy"},
			"is_default": {"1"}, "chain_json": {`[{"provider":"pool-a","heavy_model":"` + model + `"}]`}}
	}

	rec := post("/integrations/ai-profiles", "", form("stale", gw.URL, "retired"))
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `retired\" not offered`) {
		t.Fatalf("a model the gateway does not offer must be refused with 422 naming it: got %d %s", rec.Code, rec.Body.String())
	}
	if rec := post("/integrations/ai-profiles", "", form("good", gw.URL, "newer")); rec.Code != http.StatusOK {
		t.Fatalf("a model the gateway offers must save: got %d %s", rec.Code, rec.Body.String())
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	if rec := post("/integrations/ai-profiles", "", form("offline", deadURL, "anything")); rec.Code != http.StatusOK {
		t.Fatalf("an unreachable gateway must not block a save: got %d %s", rec.Code, rec.Body.String())
	}

	// The Test button: a profile saved while the gateway was away, naming a model it does not offer.
	if rec := post("/integrations/ai-profiles", "", form("late", gw.URL, "newer")); rec.Code != http.StatusOK {
		t.Fatalf("seed profile: got %d", rec.Code)
	}
	p, _ := st.AIProfiles(context.Background())
	for _, x := range p {
		if x.ID == "late" {
			x.Chain[0].HeavyModel = "retired"
			if _, err := st.SaveAIProfile(context.Background(), x, x.Rev, true, "boss@example.com"); err != nil {
				t.Fatalf("rewrite chain: %v", err)
			}
		}
	}
	rec = post("/integrations/ai-profiles/late/test", "late", url.Values{})
	if !strings.Contains(rec.Body.String(), `pool-a: model &#34;retired&#34; not offered`) {
		t.Fatalf("the Test button must flag a stale model: %s", rec.Body.String())
	}
}

// TC-1226: the first step's model belongs to the first step's provider. A later step that names no
// model takes its provider's default; it is not sent a model another provider hosts.
func TestALaterChainStepWithNoModelDoesNotInheritTheFirstStepsModel(t *testing.T) {
	var models []string
	srv := httptest.NewServer(knowsWhatItAccepted(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat":
			var body ChatRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			models = append(models, body.Provider+"="+body.Model)
			if len(models) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"weekly limit","error_code":"quota_exhausted"}`))
				return
			}
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/requests/"):
			_, _ = w.Write([]byte(`{"text":"---gaos-handoff\nstatus: done\ntask: t-1\nrun: r-1\nsummary: ok\n---","provider":"backup-a","model":"m","session_id":"s"}`))
		}
	}))
	defer srv.Close()
	st := NewMemStore(1)
	sealer, _ := newAIProfileSealerFromBase64(testAIKeyBase64())
	router := &AIProfileRouter{Store: st, Sealer: sealer, Tenant: "t1", Switch: switchedOnFlag(), AllowPrivate: true}
	if _, err := st.SaveAIProfile(context.Background(), AIProfile{ID: "p", Name: "P", GatewayType: aiGatewayAIManager,
		BaseURL: srv.URL, AuthType: aiAuthNone, DefaultTier: aiTierHeavy, IsDefault: true,
		Chain: []FallbackStep{{Provider: "pool-a", HeavyModel: "hosted-by-a"}, {Provider: "backup-a"}}}, -1, false, "a@example.com"); err != nil {
		t.Fatalf("SaveAIProfile: %v", err)
	}
	ad := &AIMAdapter{Router: router, Tenant: "t1", PollEvery: time.Millisecond, Deadline: 5 * time.Second}
	// p.Model is what vendorForLocked gives the packet: the first step's model.
	cleared, _, err := Screen(EgressPolicy{}, Target{}, Packet{DeskID: "p-1", TaskID: "t-1", RunID: "r-1", Model: "hosted-by-a",
		Parts: []PacketPart{{Kind: KindTask, Path: "task.md", Body: "do work"}}})
	if err != nil {
		t.Fatalf("Screen: %v", err)
	}
	if _, err := ad.turn(context.Background(), cleared, ""); err != nil {
		t.Fatalf("turn: %v", err)
	}
	if len(models) != 2 || models[0] != "pool-a=hosted-by-a" || models[1] != "backup-a=" {
		t.Fatalf("the first step keeps the packet's model and a later step with none sends none: %v", models)
	}
}
