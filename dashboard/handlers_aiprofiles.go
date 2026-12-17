package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Back-office HTMX handlers for AI Profiles (/app/integrations, docs/designs/ai-profiles.md).
// Every mutation and Test probe requires an authenticated autoFixAdmin session and POST.

var errAIProfileAdmin = errors.New("only an auto-fix admin may manage AI profiles")

func (s *server) requireAIProfileAdmin(w http.ResponseWriter, r *http.Request) (session, Store, bool) {
	ss, ok := sessionOf(r)
	if !ok || ss.Email == "" {
		s.requireBO(w, r)
		return session{}, nil, false
	}
	if !autoFixAdmin(ss.Email) {
		s.failStatus(w, r, errAIProfileAdmin, http.StatusForbidden)
		return session{}, nil, false
	}
	st := s.mut(r)
	if _, replay := st.(readOnly); replay {
		s.failStatus(w, r, reject(replayRefusal), http.StatusConflict)
		return session{}, nil, false
	}
	return ss, st, true
}

// POST /integrations/ai-profiles — create or update an AI profile.
func (s *server) handleAIProfileSave(w http.ResponseWriter, r *http.Request) {
	ss, st, ok := s.requireAIProfileAdmin(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	if err := r.ParseForm(); err != nil {
		s.failStatus(w, r, reject("The form could not be read."), http.StatusBadRequest)
		return
	}
	isUpdate := r.PostFormValue("mode") == "edit"
	expectRev := -1
	if rawRev := strings.TrimSpace(r.PostFormValue("rev")); rawRev != "" {
		if n, err := strconv.Atoi(rawRev); err == nil {
			expectRev = n
		}
	}
	var chain []FallbackStep
	if err := json.Unmarshal([]byte(r.PostFormValue("chain_json")), &chain); err != nil {
		s.failStatus(w, r, reject("The fallback chain could not be read."), http.StatusBadRequest)
		return
	}
	in := AIProfileInput{
		ID:          r.PostFormValue("id"),
		Name:        r.PostFormValue("name"),
		Description: r.PostFormValue("description"),
		GatewayType: r.PostFormValue("gateway_type"),
		BaseURL:     r.PostFormValue("base_url"),
		AuthType:    r.PostFormValue("auth_type"),
		DefaultTier: r.PostFormValue("default_tier"),
		Local:       r.PostFormValue("local") == "1",
		IsDefault:   r.PostFormValue("is_default") == "1",
		Chain:       chain,
		Credentials: AIProfileCredentials{
			LoginID:     strings.TrimSpace(r.PostFormValue("login_id")),
			SecretKey:   strings.TrimSpace(r.PostFormValue("secret_key")),
			BearerToken: strings.TrimSpace(r.PostFormValue("bearer_token")),
			AdminKey:    strings.TrimSpace(r.PostFormValue("admin_key")),
		},
	}
	if err := in.normalizeAndValidate(aiAllowPrivateURLs()); err != nil {
		s.failStatus(w, r, err, http.StatusUnprocessableEntity)
		return
	}

	var prev AIProfile
	var found bool
	if list, err := s.store.AIProfiles(r.Context()); err == nil {
		for _, item := range list {
			if item.ID == in.ID {
				prev = item
				found = true
				break
			}
		}
	}
	if isUpdate && !found {
		s.failStatus(w, r, errAIProfileNotFound, http.StatusNotFound)
		return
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

	// A model the gateway does not offer would fail every turn with a 400 (the stale-name outage):
	// refuse it here. Only a gateway that answers with a model list can prove a name stale.
	if cl := s.gatewayClientForSave(r.Context(), in, found, prev); cl != nil {
		if infos, err := cl.ProviderInfo(r.Context()); err == nil {
			if stale := staleChainModels(in.Chain, infos); len(stale) > 0 {
				s.failStatus(w, r, reject("The gateway does not offer: "+strings.Join(stale, "; ")+"."), http.StatusUnprocessableEntity)
				return
			}
		}
	}

	// Seal or preserve secrets with strict anti-exfiltration check:
	// if BaseURL or AuthType changes, blank credentials are refused!
	urlOrAuthChanged := found && (!strings.EqualFold(prev.BaseURL, in.BaseURL) || prev.AuthType != in.AuthType)
	switch {
	case in.AuthType == aiAuthNone:
		p.AuthSealed = ""
		p.HasAuth = false
	case !in.Credentials.chatEmpty():
		if in.AuthType == aiAuthBasic && (in.Credentials.LoginID == "" || in.Credentials.SecretKey == "") {
			s.failStatus(w, r, reject("Basic auth requires both login ID and secret key."), http.StatusUnprocessableEntity)
			return
		}
		if in.AuthType == aiAuthBearer && in.Credentials.BearerToken == "" {
			s.failStatus(w, r, reject("Bearer auth requires a token."), http.StatusUnprocessableEntity)
			return
		}
		if s.aiSealer == nil {
			s.failStatus(w, r, reject(errAIProfileNoKey.Error()), http.StatusServiceUnavailable)
			return
		}
		plain, _ := json.Marshal(AIProfileCredentials{
			LoginID:     in.Credentials.LoginID,
			SecretKey:   in.Credentials.SecretKey,
			BearerToken: in.Credentials.BearerToken,
		})
		sealed, err := s.aiSealer.Seal(s.aiTenant, p.ID, "auth", plain)
		if err != nil {
			s.failStatus(w, r, err, http.StatusInternalServerError)
			return
		}
		p.AuthSealed = sealed
		p.HasAuth = true
	case found:
		if urlOrAuthChanged {
			s.failStatus(w, r, errAIProfileSecretRequired, http.StatusUnprocessableEntity)
			return
		}
		p.AuthSealed = prev.AuthSealed
		p.HasAuth = prev.AuthSealed != ""
	default:
		s.failStatus(w, r, reject(fmt.Sprintf("Credentials are required for auth type %q.", in.AuthType)), http.StatusUnprocessableEntity)
		return
	}

	if in.Credentials.AdminKey != "" {
		if s.aiSealer == nil {
			s.failStatus(w, r, reject(errAIProfileNoKey.Error()), http.StatusServiceUnavailable)
			return
		}
		sealed, err := s.aiSealer.Seal(s.aiTenant, p.ID, "admin", []byte(in.Credentials.AdminKey))
		if err != nil {
			s.failStatus(w, r, err, http.StatusInternalServerError)
			return
		}
		p.AdminKeySealed = sealed
		p.HasAdminKey = true
	} else if found && !urlOrAuthChanged {
		p.AdminKeySealed = prev.AdminKeySealed
		p.HasAdminKey = prev.AdminKeySealed != ""
	}

	res, err := st.SaveAIProfile(r.Context(), p, expectRev, isUpdate, ss.Email)
	if err != nil {
		if errors.Is(err, errAIProfileStale) {
			s.failStatus(w, r, err, http.StatusConflict)
			return
		}
		s.fail(w, r, err)
		return
	}
	if s.aiRouter != nil {
		s.aiRouter.RefreshCache(r.Context())
	}
	if a, ok := s.adapter.(*AIMAdapter); ok {
		a.InvalidateVendorCache()
	}
	log.Printf("ai-profiles: saved %q by %s", p.ID, actorHandle(ss.Email))
	s.renderBOView(w, r, res, "integrations")
}

// gatewayClientForSave is a client able to ask the gateway for its model list about the profile
// being saved: the stored profile's own when its address and auth are unchanged, or one built
// from the credentials just typed. Nil when neither exists, so the save is not blocked on a guess.
func (s *server) gatewayClientForSave(ctx context.Context, in AIProfileInput, found bool, prev AIProfile) *AIMClient {
	if s.aiRouter == nil {
		return nil
	}
	if in.Credentials.chatEmpty() {
		if !found || !strings.EqualFold(prev.BaseURL, in.BaseURL) || prev.AuthType != in.AuthType {
			if in.AuthType != aiAuthNone {
				return nil
			}
		} else if cl, _, err := s.aiRouter.ClientFor(ctx, in.ID, true); err == nil {
			return cl
		} else {
			return nil
		}
	}
	return &AIMClient{
		Switch: switchedOnFlag(),
		Base:   in.BaseURL,
		Creds: AIMCredentials{AuthType: in.AuthType, Login: in.Credentials.LoginID, Secret: in.Credentials.SecretKey,
			BearerToken: in.Credentials.BearerToken},
		HTTP: &http.Client{
			Timeout:       15 * time.Second,
			Transport:     safeAITransport(s.aiRouter.AllowPrivate),
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// POST /integrations/ai-profiles/{id}/default
func (s *server) handleAIProfileDefault(w http.ResponseWriter, r *http.Request) {
	ss, st, ok := s.requireAIProfileAdmin(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	res, err := st.SetDefaultAIProfile(r.Context(), id, ss.Email)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if s.aiRouter != nil {
		s.aiRouter.RefreshCache(r.Context())
	}
	if a, ok := s.adapter.(*AIMAdapter); ok {
		a.InvalidateVendorCache()
	}
	log.Printf("ai-profiles: default=%q by %s", id, actorHandle(ss.Email))
	s.renderBOView(w, r, res, "integrations")
}

// POST /integrations/ai-profiles/{id}/delete
func (s *server) handleAIProfileDelete(w http.ResponseWriter, r *http.Request) {
	ss, st, ok := s.requireAIProfileAdmin(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	res, err := st.DeleteAIProfile(r.Context(), id, ss.Email)
	if err != nil {
		if errors.Is(err, errAIProfileDeleteDefault) {
			s.failStatus(w, r, err, http.StatusConflict)
			return
		}
		s.fail(w, r, err)
		return
	}
	log.Printf("ai-profiles: deleted %q by %s", id, actorHandle(ss.Email))
	s.renderBOView(w, r, res, "integrations")
}

// POST /integrations/ai-profiles/{id}/test — read-only GET /v1/providers probe.
func (s *server) handleAIProfileTest(w http.ResponseWriter, r *http.Request) {
	_, _, ok := s.requireAIProfileAdmin(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if s.aiRouter == nil {
		s.fail(w, r, reject("AI profile router is not configured."))
		return
	}
	cl, p, err := s.aiRouter.ClientFor(r.Context(), id, true)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	infos, err := cl.ProviderInfo(r.Context())
	if err != nil {
		s.fail(w, r, reject(fmt.Sprintf("%s: connection test failed — %v", p.Name, err)))
		return
	}
	avail := map[string]bool{}
	for _, in := range infos {
		avail[strings.ToLower(in.Name)] = in.Available
	}
	var stepNotes []string
	for _, st := range p.Chain {
		note := st.Provider + ": ok"
		if !avail[strings.ToLower(st.Provider)] {
			note = st.Provider + ": unavailable"
		} else if stale, _ := staleStepModels(st, infos); len(stale) > 0 {
			// Reachable, but it names a model the provider no longer offers: every turn would be a 400.
			note = fmt.Sprintf("%s: model %s not offered", st.Provider, strings.Join(quoteAll(stale), ", "))
		}
		stepNotes = append(stepNotes, note)
	}
	res := Result{
		Toast: fmt.Sprintf("%s connected (%s).", p.Name, strings.Join(stepNotes, ", ")),
	}
	s.renderBOView(w, r, res, "integrations")
}
