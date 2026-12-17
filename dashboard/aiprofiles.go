package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Flexible AI Profiles & Single-Gate ("1 Pintu") Routing (docs/designs/ai-profiles.md).
//
// Every outbound AI call in GAOS resolves through AIProfileRouter -> active Default AIProfile.
// Credentials are AES-256-GCM sealed in ArcadeDB (write-only, never rendered to HTML/JSON).

const (
	aiGatewayAIManager = "ai-manager"
	aiAuthBasic        = "basic"
	aiAuthBearer       = "bearer"
	aiAuthNone         = "none"

	aiTierHeavy    = "heavy"
	aiTierStandard = "standard"

	aiFallbackQuota       = "quota"
	aiFallbackUnavailable = "unavailable"

	noticeAIProfile = "ai:profile"

	maxAIProfiles   = 20
	maxAIChainSteps = 8
)

var (
	aiProfileIDRe              = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	errAIProfileNotFound       = reject("AI profile not found.")
	errAIProfileDeleteDefault  = reject("Cannot delete the active default AI profile; set another profile as default first.")
	errAIProfileSecretRequired = reject("Changing the gateway URL or auth type requires entering fresh credentials.")
	errAIProfileStale          = reject("The AI profile changed since this page was loaded; reload and try again.")
)

// FallbackStep is one ordered step in an AI profile's tier-pair fallback chain.
type FallbackStep struct {
	Provider      string   `json:"provider"`
	HeavyModel    string   `json:"heavy_model,omitempty"`
	StandardModel string   `json:"standard_model,omitempty"`
	FallbackOn    []string `json:"fallback_on,omitempty"`
}

// ModelForTier resolves HeavyModel or StandardModel for tier, falling back to the other if only one is set.
func (s FallbackStep) ModelForTier(tier string) string {
	if strings.EqualFold(strings.TrimSpace(tier), aiTierStandard) {
		if s.StandardModel != "" {
			return s.StandardModel
		}
		return s.HeavyModel
	}
	if s.HeavyModel != "" {
		return s.HeavyModel
	}
	return s.StandardModel
}

// ShouldFallback reports whether this step advances on kind ("quota" or "unavailable").
func (s FallbackStep) ShouldFallback(kind string) bool {
	if len(s.FallbackOn) == 0 {
		return kind == aiFallbackQuota || kind == aiFallbackUnavailable
	}
	for _, f := range s.FallbackOn {
		if strings.EqualFold(f, kind) {
			return true
		}
	}
	return false
}

// staleStepModels returns the models of one step that the gateway says its provider does not
// offer, with the list that is offered. A provider the gateway does not list, or lists without
// models, is not judged: only a positive list can prove a name stale.
func staleStepModels(st FallbackStep, infos []VendorInfo) (stale, offered []string) {
	for _, in := range infos {
		if !strings.EqualFold(strings.TrimSpace(in.Name), strings.TrimSpace(st.Provider)) || len(in.Models) == 0 {
			continue
		}
		for _, m := range []string{st.HeavyModel, st.StandardModel} {
			if m != "" && !slices.Contains(in.Models, m) && !slices.Contains(stale, m) {
				stale = append(stale, m)
			}
		}
		return stale, in.Models
	}
	return nil, nil
}

// staleChainModels is staleStepModels over a chain, one sentence per stale step.
func staleChainModels(chain []FallbackStep, infos []VendorInfo) []string {
	var out []string
	for i, st := range chain {
		if stale, offered := staleStepModels(st, infos); len(stale) > 0 {
			out = append(out, fmt.Sprintf("step %d (%s): %s not offered; offered: %s",
				i+1, st.Provider, strings.Join(quoteAll(stale), ", "), strings.Join(offered, ", ")))
		}
	}
	return out
}

func quoteAll(in []string) []string {
	out := make([]string, len(in))
	for i, v := range in {
		out[i] = strconv.Quote(v)
	}
	return out
}

// AIProfileCredentials holds plaintext secrets in memory only; never serialized to UI/logs.
type AIProfileCredentials struct {
	LoginID     string `json:"login_id,omitempty"`
	SecretKey   string `json:"secret_key,omitempty"`
	BearerToken string `json:"bearer_token,omitempty"`
	AdminKey    string `json:"admin_key,omitempty"`
}

func (c AIProfileCredentials) chatEmpty() bool {
	return strings.TrimSpace(c.LoginID) == "" &&
		strings.TrimSpace(c.SecretKey) == "" &&
		strings.TrimSpace(c.BearerToken) == ""
}

// AIProfile is the persisted AI connection + tier-pair fallback chain.
type AIProfile struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Description    string         `json:"description,omitempty"`
	GatewayType    string         `json:"gateway_type"`
	BaseURL        string         `json:"base_url"`
	AuthType       string         `json:"auth_type"`
	AuthSealed     string         `json:"-"`
	AdminKeySealed string         `json:"-"`
	HasAuth        bool           `json:"has_auth"`
	HasAdminKey    bool           `json:"has_admin_key"`
	DefaultTier    string         `json:"default_tier"`
	Chain          []FallbackStep `json:"chain"`
	Local          bool           `json:"local"`
	IsDefault      bool           `json:"is_default"`
	Rev            int            `json:"rev"`
	ChangedBy      string         `json:"changed_by,omitempty"`
	ChangedAt      int64          `json:"changed_at,omitempty"`
}

// Clone deep-copies the profile's slice fields.
func (p AIProfile) Clone() AIProfile {
	c := p
	if p.Chain != nil {
		c.Chain = make([]FallbackStep, len(p.Chain))
		for i, st := range p.Chain {
			cp := st
			if st.FallbackOn != nil {
				cp.FallbackOn = append([]string(nil), st.FallbackOn...)
			}
			c.Chain[i] = cp
		}
	}
	return c
}

// PrimaryProvider returns the first step's provider in the fallback chain, or VendorClaude if empty.
func (p AIProfile) PrimaryProvider() string {
	if len(p.Chain) > 0 {
		if prov := strings.TrimSpace(p.Chain[0].Provider); prov != "" {
			return prov
		}
	}
	return VendorClaude
}

// PrimaryModel returns the first step's model for DefaultTier, or "" if empty.
func (p AIProfile) PrimaryModel() string {
	if len(p.Chain) == 0 {
		return ""
	}
	return p.Chain[0].ModelForTier(p.DefaultTier)
}

// Providers returns the ordered, deduplicated list of providers in the fallback chain.
func (p AIProfile) Providers() []string {
	seen := make(map[string]bool, len(p.Chain))
	out := make([]string, 0, len(p.Chain))
	for _, st := range p.Chain {
		prov := strings.TrimSpace(st.Provider)
		if prov == "" || seen[prov] {
			continue
		}
		seen[prov] = true
		out = append(out, prov)
	}
	if len(out) == 0 {
		return []string{VendorClaude}
	}
	return out
}

// ChainSummary returns a human-readable arrow-separated chain summary (e.g. "antigravity -> claude").
func (p AIProfile) ChainSummary() string {
	return strings.Join(p.Providers(), " -> ")
}

// AIProfileInput is the validated create/update payload.
type AIProfileInput struct {
	ID          string               `json:"id"`
	Name        string               `json:"name"`
	Description string               `json:"description"`
	GatewayType string               `json:"gateway_type"`
	BaseURL     string               `json:"base_url"`
	AuthType    string               `json:"auth_type"`
	Credentials AIProfileCredentials `json:"credentials"`
	DefaultTier string               `json:"default_tier"`
	Chain       []FallbackStep       `json:"chain"`
	Local       bool                 `json:"local"`
	IsDefault   bool                 `json:"is_default"`
	Rev         int                  `json:"rev"`
}

func aiAllowPrivateURLs() bool {
	v := strings.TrimSpace(os.Getenv("GAOS_AI_ALLOW_PRIVATE_URLS"))
	if v == "" {
		return true // private deployments commonly reach ai-manager over WireGuard/LAN
	}
	return strings.EqualFold(v, "true") || v == "1"
}

func slugifyAIProfileID(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

// validateAIGatewayURL checks scheme/origin and blocks link-local/metadata/unspecified IPs.
func validateAIGatewayURL(raw string, allowPrivate bool) error {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" || len(raw) > 512 {
		return reject("Gateway URL is required (at most 512 characters).")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return reject("Gateway URL must be a valid http(s) origin.")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return reject("Gateway URL must not contain userinfo, query parameters, or fragments.")
	}
	if u.Path != "" && u.Path != "/" {
		return reject("Gateway URL must be a scheme://host[:port] origin without a path.")
	}
	if urlHost(raw) == "" {
		return reject("Gateway URL host is not valid.")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		if err := checkAIAllowedIP(ip, allowPrivate); err != nil {
			return reject(err.Error())
		}
	}
	return nil
}

func checkAIAllowedIP(ip net.IP, allowPrivate bool) error {
	if ip == nil {
		return errors.New("invalid gateway IP")
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	// Always block link-local / cloud metadata (169.254.0.0/16, fe80::/10), unspecified (0.0.0.0/8, ::), and multicast.
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return fmt.Errorf("gateway address %s is not allowed (link-local/metadata/unspecified)", ip.String())
	}
	if len(ip) == 4 && ip[0] == 0 {
		return fmt.Errorf("gateway address %s is not allowed", ip.String())
	}
	if !allowPrivate {
		// Block loopback, RFC1918/ULA private, and CGNAT (100.64.0.0/10).
		if ip.IsLoopback() || ip.IsPrivate() || (len(ip) == 4 && ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127) {
			return fmt.Errorf("private/loopback gateway address %s is not allowed (set GAOS_AI_ALLOW_PRIVATE_URLS=true)", ip.String())
		}
	}
	return nil
}

// safeAITransport returns an http.Transport with dial-time IP validation (prevents DNS rebinding SSRF).
func safeAITransport(allowPrivate bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        16,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("resolve %s: %w", host, err)
			}
			for _, ip := range ips {
				if err := checkAIAllowedIP(ip.IP, allowPrivate); err != nil {
					return nil, err
				}
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
		},
	}
}

func (in *AIProfileInput) normalizeAndValidate(allowPrivate bool) error {
	in.ID = strings.ToLower(strings.TrimSpace(in.ID))
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.GatewayType = strings.ToLower(strings.TrimSpace(in.GatewayType))
	if in.GatewayType == "" {
		in.GatewayType = aiGatewayAIManager
	}
	in.AuthType = strings.ToLower(strings.TrimSpace(in.AuthType))
	if in.AuthType == "" {
		in.AuthType = aiAuthBasic
	}
	in.DefaultTier = strings.ToLower(strings.TrimSpace(in.DefaultTier))
	if in.DefaultTier == "" {
		in.DefaultTier = aiTierHeavy
	}
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	if in.ID == "" {
		in.ID = slugifyAIProfileID(in.Name)
	}
	if !aiProfileIDRe.MatchString(in.ID) {
		return reject("Profile ID must be 1–48 lowercase letters, digits, or hyphens.")
	}
	if in.Name == "" || len(in.Name) > 120 {
		return reject("Profile name is required (at most 120 characters).")
	}
	if len(in.Description) > 500 {
		return reject("Description must be at most 500 characters.")
	}
	if in.GatewayType != aiGatewayAIManager {
		return reject(fmt.Sprintf("Unsupported gateway type %q (supported: %q).", in.GatewayType, aiGatewayAIManager))
	}
	if err := validateAIGatewayURL(in.BaseURL, allowPrivate); err != nil {
		return err
	}
	switch in.AuthType {
	case aiAuthBasic, aiAuthBearer, aiAuthNone:
	default:
		return reject("Auth type must be basic, bearer, or none.")
	}
	if in.DefaultTier != aiTierHeavy && in.DefaultTier != aiTierStandard {
		return reject("Default tier must be heavy or standard.")
	}
	if len(in.Chain) == 0 {
		return reject("Fallback chain must contain at least one step.")
	}
	if len(in.Chain) > maxAIChainSteps {
		return reject(fmt.Sprintf("Fallback chain may contain at most %d steps.", maxAIChainSteps))
	}
	for i := range in.Chain {
		st := &in.Chain[i]
		st.Provider = strings.TrimSpace(st.Provider)
		st.HeavyModel = strings.TrimSpace(st.HeavyModel)
		st.StandardModel = strings.TrimSpace(st.StandardModel)
		if st.Provider == "" || len(st.Provider) > 64 {
			return reject(fmt.Sprintf("Step %d: provider is required (at most 64 characters).", i+1))
		}
		if len(st.FallbackOn) == 0 {
			st.FallbackOn = []string{aiFallbackQuota, aiFallbackUnavailable}
		} else {
			clean := make([]string, 0, len(st.FallbackOn))
			for _, f := range st.FallbackOn {
				f = strings.ToLower(strings.TrimSpace(f))
				if f != aiFallbackQuota && f != aiFallbackUnavailable {
					return reject(fmt.Sprintf("Step %d: fallback trigger must be quota or unavailable.", i+1))
				}
				clean = append(clean, f)
			}
			st.FallbackOn = clean
		}
	}
	return nil
}

// ---- MemStore methods ----

func (s *MemStore) AIProfiles(ctx context.Context) ([]AIProfile, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AIProfile, 0, len(s.aiProfiles))
	for _, p := range s.aiProfiles {
		out = append(out, p.Clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDefault != out[j].IsDefault {
			return out[i].IsDefault
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func (s *MemStore) restoreAIProfiles(list []AIProfile) {
	if s.aiProfiles == nil {
		s.aiProfiles = map[string]AIProfile{}
	}
	for _, p := range list {
		s.aiProfiles[p.ID] = p.Clone()
	}
}

// defaultAIProfileLocked returns the persisted default AIProfile, if any. Caller holds s.mu.
// Reading s.aiProfiles directly avoids calling back into AIProfileRouter/Store while s.mu is held.
func (s *MemStore) defaultAIProfileLocked() (AIProfile, bool) {
	if len(s.aiProfiles) == 0 {
		return AIProfile{}, false
	}
	var first AIProfile
	hasFirst := false
	for _, p := range s.aiProfiles {
		if p.IsDefault {
			return p.Clone(), true
		}
		if !hasFirst || p.Name < first.Name {
			first, hasFirst = p, true
		}
	}
	return first.Clone(), hasFirst
}

// workspaceVendorsLocked returns every vendor whose workspace must stay synced for m.
// When a persisted default AIProfile exists, every provider in its fallback chain is synced;
// otherwise falls back to m.Vendors (legacy env-only deployments and M16 tests).
func (s *MemStore) workspaceVendorsLocked(m *Master) []string {
	if prof, ok := s.defaultAIProfileLocked(); ok {
		return prof.Providers()
	}
	if m == nil {
		return []string{VendorClaude}
	}
	return m.Vendors.Vendors()
}

// egressTargetLocked returns the live egress Target, reflecting the active default AIProfile
// without needing SetAdapter to be re-run after runtime profile switches.
func (s *MemStore) egressTargetLocked() Target {
	if prof, ok := s.defaultAIProfileLocked(); ok {
		return Target{Provider: prof.PrimaryProvider(), Local: prof.Local}
	}
	return s.target
}

// cardVendorLocked returns the vendor badge shown on a task card for m.
func (s *MemStore) cardVendorLocked(m *Master, role string) string {
	if prof, ok := s.defaultAIProfileLocked(); ok {
		return prof.PrimaryProvider()
	}
	if m == nil {
		return VendorClaude
	}
	return m.Vendors.VendorFor(role)
}

func (s *MemStore) SaveAIProfile(ctx context.Context, p AIProfile, expectRev int, isUpdate bool, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.aiProfiles == nil {
		s.aiProfiles = map[string]AIProfile{}
	}
	prev, exists := s.aiProfiles[p.ID]
	if isUpdate && !exists {
		return Result{}, errAIProfileNotFound
	}
	if isUpdate && expectRev >= 0 && prev.Rev != expectRev {
		return Result{}, errAIProfileStale
	}
	if !exists && len(s.aiProfiles) >= maxAIProfiles {
		return Result{}, reject(fmt.Sprintf("At most %d AI profiles are allowed.", maxAIProfiles))
	}
	if !exists && len(s.aiProfiles) == 0 {
		p.IsDefault = true
	} else if exists && prev.IsDefault {
		p.IsDefault = true
	}
	var changed []AIProfile
	if p.IsDefault {
		for id, cur := range s.aiProfiles {
			if id != p.ID && cur.IsDefault {
				cur.IsDefault = false
				cur.Rev++
				s.aiProfiles[id] = cur
				changed = append(changed, cur.Clone())
			}
		}
	}
	p.Rev = prev.Rev + 1
	p.ChangedBy = actorHandle(actor)
	p.ChangedAt = time.Now().Unix()
	s.aiProfiles[p.ID] = p.Clone()
	changed = append(changed, p.Clone())

	verb := "added"
	if exists {
		verb = "updated"
	}
	ev := s.raiseLocked(aiNoticeSubject, NoticeIn{
		Kind: noticeAIProfile,
		Text: fmt.Sprintf("AI profile %q %s by %s", p.Name, verb, p.ChangedBy),
	})
	return Result{
		Floor:      s.floor(),
		NewEvents:  []Event{ev},
		AIProfiles: changed,
		Toast:      fmt.Sprintf("AI profile %q saved.", p.Name),
	}, nil
}

func (s *MemStore) SetDefaultAIProfile(ctx context.Context, id string, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target, ok := s.aiProfiles[id]
	if !ok {
		return Result{}, errAIProfileNotFound
	}
	now := time.Now().Unix()
	who := actorHandle(actor)
	var changed []AIProfile
	for k, cur := range s.aiProfiles {
		if k != id && cur.IsDefault {
			cur.IsDefault = false
			cur.Rev++
			cur.ChangedBy = who
			cur.ChangedAt = now
			s.aiProfiles[k] = cur
			changed = append(changed, cur.Clone())
		}
	}
	target.IsDefault = true
	target.Rev++
	target.ChangedBy = who
	target.ChangedAt = now
	s.aiProfiles[id] = target
	changed = append(changed, target.Clone())

	ev := s.raiseLocked(aiNoticeSubject, NoticeIn{
		Kind: noticeAIProfile,
		Text: fmt.Sprintf("Default AI profile switched to %q by %s", target.Name, who),
	})
	return Result{
		Floor:      s.floor(),
		NewEvents:  []Event{ev},
		AIProfiles: changed,
		Toast:      fmt.Sprintf("Default AI profile set to %q. Sync any product Blueprint if the gateway host changed.", target.Name),
	}, nil
}

func (s *MemStore) DeleteAIProfile(ctx context.Context, id string, actor string) (Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	target, ok := s.aiProfiles[id]
	if !ok {
		return Result{}, errAIProfileNotFound
	}
	if target.IsDefault {
		return Result{}, errAIProfileDeleteDefault
	}
	delete(s.aiProfiles, id)
	ev := s.raiseLocked(aiNoticeSubject, NoticeIn{
		Kind: noticeAIProfile,
		Text: fmt.Sprintf("AI profile %q deleted by %s", target.Name, actorHandle(actor)),
	})
	return Result{
		Floor:           s.floor(),
		NewEvents:       []Event{ev},
		DeleteAIProfile: id,
		Toast:           fmt.Sprintf("AI profile %q deleted.", target.Name),
	}, nil
}

// ---- ArcadeStore persistence ----

func (s *ArcadeStore) AIProfiles(ctx context.Context) ([]AIProfile, error) {
	return s.proj.AIProfiles(ctx)
}

func (s *ArcadeStore) SaveAIProfile(ctx context.Context, p AIProfile, expectRev int, isUpdate bool, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.SaveAIProfile(ctx, p, expectRev, isUpdate, actor) })
}

func (s *ArcadeStore) SetDefaultAIProfile(ctx context.Context, id string, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.SetDefaultAIProfile(ctx, id, actor) })
}

func (s *ArcadeStore) DeleteAIProfile(ctx context.Context, id string, actor string) (Result, error) {
	return s.mutate(ctx, func() (Result, error) { return s.proj.DeleteAIProfile(ctx, id, actor) })
}

func (s *ArcadeStore) writeAIProfile(ctx context.Context, tx *ArcadeTx, p AIProfile) error {
	chainBytes, _ := json.Marshal(p.Chain)
	return s.upsert(ctx, tx, "AiProfile", p.ID, map[string]any{
		"name":           p.Name,
		"description":    p.Description,
		"gatewayType":    p.GatewayType,
		"baseURL":        p.BaseURL,
		"authType":       p.AuthType,
		"authSealed":     p.AuthSealed,
		"adminKeySealed": p.AdminKeySealed,
		"defaultTier":    p.DefaultTier,
		"chainJSON":      string(chainBytes),
		"local":          p.Local,
		"isDefault":      p.IsDefault,
		"rev":            p.Rev,
		"changedBy":      p.ChangedBy,
		"changedAt":      p.ChangedAt,
	})
}

func (s *ArcadeStore) deleteAIProfileRow(ctx context.Context, tx *ArcadeTx, id string) error {
	return tx.Command(ctx, `DELETE VERTEX AiProfile WHERE tenantId = :t AND id = :id`,
		map[string]any{"t": s.tenant, "id": id}, nil)
}

func (s *ArcadeStore) loadAIProfiles(ctx context.Context) ([]AIProfile, error) {
	var rows []struct {
		ID             string `json:"id"`
		Name           string `json:"name"`
		Description    string `json:"description"`
		GatewayType    string `json:"gatewayType"`
		BaseURL        string `json:"baseURL"`
		AuthType       string `json:"authType"`
		AuthSealed     string `json:"authSealed"`
		AdminKeySealed string `json:"adminKeySealed"`
		DefaultTier    string `json:"defaultTier"`
		ChainJSON      string `json:"chainJSON"`
		Local          bool   `json:"local"`
		IsDefault      bool   `json:"isDefault"`
		Rev            int    `json:"rev"`
		ChangedBy      string `json:"changedBy"`
		ChangedAt      int64  `json:"changedAt"`
	}
	if err := s.arc.Query(ctx,
		`SELECT id, name, description, gatewayType, baseURL, authType, authSealed, adminKeySealed,
		        defaultTier, chainJSON, local, isDefault, rev, changedBy, changedAt
		 FROM AiProfile WHERE tenantId = :t`,
		map[string]any{"t": s.tenant}, &rows); err != nil {
		return nil, err
	}
	out := make([]AIProfile, 0, len(rows))
	for _, r := range rows {
		p := AIProfile{
			ID:             r.ID,
			Name:           r.Name,
			Description:    r.Description,
			GatewayType:    r.GatewayType,
			BaseURL:        r.BaseURL,
			AuthType:       r.AuthType,
			AuthSealed:     r.AuthSealed,
			AdminKeySealed: r.AdminKeySealed,
			HasAuth:        r.AuthSealed != "",
			HasAdminKey:    r.AdminKeySealed != "",
			DefaultTier:    r.DefaultTier,
			Local:          r.Local,
			IsDefault:      r.IsDefault,
			Rev:            r.Rev,
			ChangedBy:      r.ChangedBy,
			ChangedAt:      r.ChangedAt,
		}
		_ = json.Unmarshal([]byte(r.ChainJSON), &p.Chain)
		out = append(out, p)
	}
	return out, nil
}

func (readOnly) SaveAIProfile(context.Context, AIProfile, int, bool, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}

func (readOnly) SetDefaultAIProfile(context.Context, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}

func (readOnly) DeleteAIProfile(context.Context, string, string) (Result, error) {
	return Result{}, reject(replayRefusal)
}

// ---- Single-Gate AIProfileRouter ----

// AIProfileRouter is the single gate ("1 pintu") resolving the active AIProfile and constructing
// its AIMClient with Switch (AIFlag), trafficWrap, dial-time SSRF protection, and no redirects.
type AIProfileRouter struct {
	Store        Store
	Sealer       *aiProfileSealer
	Tenant       string
	Switch       *atomic.Bool
	AllowPrivate bool

	mu             sync.RWMutex
	fallback       *bootFallbackProfile // strictly in-memory legacy env compat
	activeLocal    atomic.Bool
	activeProvider string
}

// Local reports the cached locality of the active default profile without acquiring Store locks.
func (r *AIProfileRouter) Local() bool {
	return r != nil && r.activeLocal.Load()
}

// Target reports the cached egress Target (Provider + Local) without acquiring Store locks.
func (r *AIProfileRouter) Target(fallbackProvider string, fallbackLocal bool) Target {
	if r == nil {
		return Target{Provider: fallbackProvider, Local: fallbackLocal}
	}
	r.mu.RLock()
	prov := r.activeProvider
	r.mu.RUnlock()
	if prov == "" {
		prov = fallbackProvider
	}
	return Target{Provider: prov, Local: r.activeLocal.Load()}
}

func (r *AIProfileRouter) cacheActive(p AIProfile) {
	r.activeLocal.Store(p.Local)
	r.mu.Lock()
	if len(p.Chain) > 0 {
		r.activeProvider = p.PrimaryProvider()
	} else {
		r.activeProvider = ""
	}
	r.mu.Unlock()
}

// RefreshCache updates the cached locality and primary provider from the current default profile.
func (r *AIProfileRouter) RefreshCache(ctx context.Context) {
	if r == nil {
		return
	}
	if p, _, err := r.ActiveProfile(ctx, ""); err == nil {
		r.cacheActive(p)
	}
}

type bootFallbackProfile struct {
	profile AIProfile
	creds   AIMCredentials
}

// SetBootFallback registers an in-memory default profile built from legacy env vars (never written
// unsealed to ArcadeDB). Used only when Store has 0 persisted AIProfile rows.
func (r *AIProfileRouter) SetBootFallback(p AIProfile, creds AIMCredentials) {
	r.mu.Lock()
	p.IsDefault = true
	p.HasAuth = creds.Login != "" || creds.BearerToken != ""
	p.HasAdminKey = creds.AdminKey != ""
	r.fallback = &bootFallbackProfile{profile: p, creds: creds}
	r.mu.Unlock()
	r.cacheActive(p)
}

// ActiveProfile returns the active default profile (or profileID override if given).
func (r *AIProfileRouter) ActiveProfile(ctx context.Context, profileID string) (AIProfile, AIMCredentials, error) {
	if r == nil {
		return AIProfile{}, AIMCredentials{}, errors.New("AI profile router is not configured")
	}
	if r.Store != nil {
		list, err := r.Store.AIProfiles(ctx)
		if err == nil && len(list) > 0 {
			for _, p := range list {
				if (profileID != "" && p.ID == profileID) || (profileID == "" && p.IsDefault) {
					if profileID == "" {
						r.cacheActive(p)
					}
					creds, cerr := r.unsealCreds(p)
					return p, creds, cerr
				}
			}
			if profileID == "" {
				p := list[0]
				r.cacheActive(p)
				creds, cerr := r.unsealCreds(p)
				return p, creds, cerr
			}
		}
	}
	r.mu.RLock()
	fb := r.fallback
	r.mu.RUnlock()
	if fb != nil && (profileID == "" || fb.profile.ID == profileID) {
		return fb.profile.Clone(), fb.creds, nil
	}
	return AIProfile{}, AIMCredentials{}, errAIProfileNotFound
}

func (r *AIProfileRouter) unsealCreds(p AIProfile) (AIMCredentials, error) {
	c := AIMCredentials{AuthType: p.AuthType}
	if p.AuthSealed != "" {
		plain, err := r.Sealer.Open(r.Tenant, p.ID, "auth", p.AuthSealed)
		if err != nil {
			return c, err
		}
		var pc AIProfileCredentials
		if err := json.Unmarshal(plain, &pc); err != nil {
			return c, errAIProfileDecrypt
		}
		c.Login, c.Secret, c.BearerToken = pc.LoginID, pc.SecretKey, pc.BearerToken
	}
	if p.AdminKeySealed != "" {
		plain, err := r.Sealer.Open(r.Tenant, p.ID, "admin", p.AdminKeySealed)
		if err != nil {
			return c, err
		}
		c.AdminKey = strings.TrimSpace(string(plain))
	}
	return c, nil
}

// ClientFor builds an AIMClient for the resolved profile, attaching Switch, trafficWrap,
// dial-time SSRF protection, and redirect refusal.
func (r *AIProfileRouter) ClientFor(ctx context.Context, profileID string, probe bool) (*AIMClient, AIProfile, error) {
	p, creds, err := r.ActiveProfile(ctx, profileID)
	if err != nil {
		return nil, AIProfile{}, err
	}
	sw := r.Switch
	if probe {
		sw = switchedOnFlag()
	}
	tr := safeAITransport(r.AllowPrivate)
	hc := &http.Client{
		Timeout:   30 * time.Second,
		Transport: trafficWrap("ai-manager", p.BaseURL, tr),
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &AIMClient{
		Switch: sw,
		Base:   p.BaseURL,
		Creds:  creds,
		HTTP:   hc,
	}, p, nil
}

// SeedAIProfilesFromFile idempotently seeds profiles from GAOS_AI_PROFILES_SEED_FILE when Store has 0 rows.
func SeedAIProfilesFromFile(ctx context.Context, st Store, sealer *aiProfileSealer, tenant, path, defaultBaseURL string, defaultCreds AIMCredentials, allowPrivate bool) (int, error) {
	path = strings.TrimSpace(path)
	if path == "" || st == nil {
		return 0, nil
	}
	existing, err := st.AIProfiles(ctx)
	if err != nil || len(existing) > 0 {
		return 0, err
	}
	if sealer == nil {
		return 0, errAIProfileNoKey
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("GAOS_AI_PROFILES_SEED_FILE %s: %w", path, err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return 0, nil
	}
	var seed struct {
		Profiles []AIProfileInput `json:"profiles"`
	}
	if err := json.Unmarshal(raw, &seed); err != nil {
		return 0, fmt.Errorf("GAOS_AI_PROFILES_SEED_FILE %s: %w", path, err)
	}
	added := 0
	for _, in := range seed.Profiles {
		if strings.TrimSpace(in.BaseURL) == "" {
			in.BaseURL = defaultBaseURL
		}
		if in.AuthType == "" {
			in.AuthType = aiAuthBasic
		}
		if in.AuthType == aiAuthBasic && in.Credentials.chatEmpty() && defaultCreds.Login != "" {
			in.Credentials.LoginID = defaultCreds.Login
			in.Credentials.SecretKey = defaultCreds.Secret
		}
		if in.Credentials.AdminKey == "" && defaultCreds.AdminKey != "" {
			in.Credentials.AdminKey = defaultCreds.AdminKey
		}
		if err := in.normalizeAndValidate(allowPrivate); err != nil {
			return added, fmt.Errorf("seed profile %q: %w", in.Name, err)
		}
		p := AIProfile{
			ID:          in.ID,
			Name:        in.Name,
			Description: in.Description,
			GatewayType: in.GatewayType,
			BaseURL:     in.BaseURL,
			AuthType:    in.AuthType,
			DefaultTier: in.DefaultTier,
			Chain:       in.Chain,
			Local:       in.Local,
			IsDefault:   in.IsDefault,
		}
		if in.AuthType != aiAuthNone && !in.Credentials.chatEmpty() {
			plain, _ := json.Marshal(AIProfileCredentials{
				LoginID:     in.Credentials.LoginID,
				SecretKey:   in.Credentials.SecretKey,
				BearerToken: in.Credentials.BearerToken,
			})
			sealed, err := sealer.Seal(tenant, p.ID, "auth", plain)
			if err != nil {
				return added, err
			}
			p.AuthSealed = sealed
			p.HasAuth = true
		}
		if in.Credentials.AdminKey != "" {
			sealed, err := sealer.Seal(tenant, p.ID, "admin", []byte(in.Credentials.AdminKey))
			if err != nil {
				return added, err
			}
			p.AdminKeySealed = sealed
			p.HasAdminKey = true
		}
		if _, err := st.SaveAIProfile(ctx, p, -1, false, "boot-seed"); err != nil {
			return added, err
		}
		added++
	}
	return added, nil
}
