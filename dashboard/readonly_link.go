package main

// Tokenized read-only view links for external integrations (such as qa-tool).
//
// A QA-scoped bearer client mints a time-bounded, item-scoped link via
// POST /v1/products/{id}/readonly-links. Anyone with that link can view ONLY
// that single defect, inbox item, or board card at GET /ro/{token} (publicly
// /app/ro/{token}) without signing into the back office. The route is GET-only,
// sets no session cookie, and enforces domain-separated HMAC-SHA256 signing.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"strings"
	"time"
)

const (
	roTokenVersion = "v1"
	roDefaultTTL   = 168 // 7 days in hours
	roMinTTL       = 1
	roMaxTTL       = 720 // 30 days in hours
	roMaxBody      = 8 << 10
)

type roTokenPayload struct {
	ProductID string `json:"p"`
	Kind      string `json:"k"` // defect | inbox | task
	TargetID  string `json:"t"`
	Exp       int64  `json:"e"`
}

type apiReadOnlyLinkBody struct {
	Kind     string `json:"kind"`
	TargetID string `json:"targetId"`
	TTLHours int    `json:"ttlHours"`
}

type apiReadOnlyLinkOut struct {
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expiresAt"`
}

// readonlyKey derives a domain-separated HMAC-SHA256 key from the server's
// back-office signing key so read-only link tokens can never be confused with
// back-office session cookies.
func (s *server) readonlyKey() ([]byte, bool) {
	if s == nil || s.auth == nil || len(s.auth.key) == 0 {
		return nil, false
	}
	m := hmac.New(sha256.New, s.auth.key)
	m.Write([]byte("gaos-readonly-link-v1"))
	return m.Sum(nil), true
}

func signROToken(key []byte, p roTokenPayload) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(raw)
	signed := roTokenVersion + "." + body
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(signed))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return signed + "." + sig, nil
}

var (
	errROInvalid = errors.New("invalid token")
	errROExpired = errors.New("token expired")
)

func verifyROToken(key []byte, tok string, now time.Time) (roTokenPayload, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[0] != roTokenVersion {
		return roTokenPayload{}, errROInvalid
	}
	signed := parts[0] + "." + parts[1]
	wantSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return roTokenPayload{}, errROInvalid
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(signed))
	if !hmac.Equal(mac.Sum(nil), wantSig) {
		return roTokenPayload{}, errROInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return roTokenPayload{}, errROInvalid
	}
	var p roTokenPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return roTokenPayload{}, errROInvalid
	}
	if p.ProductID == "" || p.TargetID == "" || !validROKind(p.Kind) {
		return roTokenPayload{}, errROInvalid
	}
	if now.Unix() > p.Exp {
		return roTokenPayload{}, errROExpired
	}
	return p, nil
}

func validROKind(k string) bool {
	return k == "defect" || k == "inbox" || k == "task"
}

func (s *server) roPublicBase() string {
	if s.nt != nil && s.nt.publicURL != "" {
		return strings.TrimRight(s.nt.publicURL, "/")
	}
	return "/app"
}

// apiReadOnlyLinkCreate serves POST /v1/products/{id}/readonly-links.
func (s *server) apiReadOnlyLinkCreate(w http.ResponseWriter, r *http.Request) {
	scope, cl, ok := s.apiGate(w, r, scopeQA)
	if !ok {
		return
	}
	pid, ok := s.apiProduct(w, r, scope, cl)
	if !ok {
		return
	}
	key, ok := s.readonlyKey()
	if !ok {
		apiErr(w, http.StatusServiceUnavailable, "signing-unavailable", "signing key is not configured")
		return
	}
	var body apiReadOnlyLinkBody
	if !apiDecodeLimit(w, r, &body, roMaxBody) {
		return
	}
	body.Kind = strings.TrimSpace(strings.ToLower(body.Kind))
	body.TargetID = strings.TrimSpace(body.TargetID)
	if !validROKind(body.Kind) {
		apiErr(w, http.StatusUnprocessableEntity, "invalid-kind", "kind must be defect, inbox, or task")
		return
	}
	if body.TargetID == "" || len(body.TargetID) > 160 {
		apiErr(w, http.StatusUnprocessableEntity, "invalid-target", "targetId is required (max 160 chars)")
		return
	}
	ttl := body.TTLHours
	if ttl <= 0 {
		ttl = roDefaultTTL
	}
	if ttl < roMinTTL {
		ttl = roMinTTL
	}
	if ttl > roMaxTTL {
		ttl = roMaxTTL
	}
	exp := time.Now().UTC().Add(time.Duration(ttl) * time.Hour).Unix()
	tok, err := signROToken(key, roTokenPayload{
		ProductID: pid,
		Kind:      body.Kind,
		TargetID:  body.TargetID,
		Exp:       exp,
	})
	if err != nil {
		apiErr(w, http.StatusInternalServerError, "sign-failed", "could not sign token")
		return
	}
	apiJSON(w, http.StatusOK, apiReadOnlyLinkOut{
		URL:       s.roPublicBase() + "/ro/" + tok,
		ExpiresAt: exp,
	})
}

type roViewData struct {
	Kind       string
	ProductID  string
	TargetID   string
	Title      string
	Status     string
	Meta       [][2]string
	Body       string
	ExpiresAt  string
}

var roPageTmpl = template.Must(template.New("ro").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow">
<title>GAOS Read-Only · {{.Title}}</title>
<style>
  body { font-family: system-ui, -apple-system, sans-serif; background: #f8fafc; color: #0f172a; margin: 0; padding: 24px; }
  .wrap { max-width: 820px; margin: 0 auto; background: #fff; border: 1px solid #e2e8f0; border-radius: 12px; padding: 24px; box-shadow: 0 1px 2px rgba(15,23,42,.04); }
  .top { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-bottom: 12px; }
  .badge { display: inline-block; padding: 2px 8px; border-radius: 999px; font-size: 12px; font-weight: 600; background: #e2e8f0; color: #334155; }
  .ro { background: #dbeafe; color: #1e40af; }
  h1 { font-size: 20px; margin: 0 0 12px; line-height: 1.3; word-break: break-word; }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: 6px 16px; margin: 0 0 16px; font-size: 13px; }
  dt { color: #64748b; font-weight: 500; }
  dd { margin: 0; font-family: ui-monospace, SFMono-Regular, monospace; word-break: break-word; }
  pre { background: #f1f5f9; border: 1px solid #e2e8f0; border-radius: 8px; padding: 14px; font-size: 13px; white-space: pre-wrap; word-break: break-word; overflow-x: auto; margin: 0; }
  .foot { margin-top: 16px; font-size: 12px; color: #64748b; }
</style>
</head>
<body>
<main class="wrap">
  <div class="top">
    <span class="badge ro">GAOS · Read-only</span>
    <span class="badge">{{.Kind}}</span>
    {{if .Status}}<span class="badge">{{.Status}}</span>{{end}}
  </div>
  <h1>{{.Title}}</h1>
  <dl>
    <dt>Product</dt><dd>{{.ProductID}}</dd>
    <dt>Reference</dt><dd>{{.TargetID}}</dd>
    {{range .Meta}}<dt>{{index . 0}}</dt><dd>{{index . 1}}</dd>{{end}}
  </dl>
  {{if .Body}}<pre>{{.Body}}</pre>{{end}}
  <p class="foot">Read-only snapshot link. Expires {{.ExpiresAt}} UTC. No write actions are available on this page.</p>
</main>
</body>
</html>`))

func (s *server) loadROItem(ctx context.Context, p roTokenPayload) (roViewData, error) {
	v := roViewData{
		Kind:      p.Kind,
		ProductID: p.ProductID,
		TargetID:  p.TargetID,
		ExpiresAt: time.Unix(p.Exp, 0).UTC().Format("2006-01-02 15:04"),
	}
	switch p.Kind {
	case "defect":
		d, err := s.store.DefectByKey(ctx, p.ProductID, p.TargetID)
		if err != nil {
			// Also allow lookup by CaseID when a caller passed the case code.
			list, lerr := s.store.Defects(ctx, p.ProductID)
			if lerr != nil {
				return v, err
			}
			found := false
			for _, item := range list {
				if strings.EqualFold(item.CaseID, p.TargetID) || strings.EqualFold(item.DefectID, p.TargetID) {
					d = item
					found = true
					break
				}
			}
			if !found {
				return v, ErrNotFound
			}
		}
		v.Title = d.Title
		if v.Title == "" {
			v.Title = d.CaseID
		}
		v.Status = d.Kind
		if d.CaseID != "" {
			v.Meta = append(v.Meta, [2]string{"Case", d.CaseID})
		}
		if d.DefectID != "" {
			v.Meta = append(v.Meta, [2]string{"Defect ID", d.DefectID})
		}
		if d.Spec != "" {
			v.Meta = append(v.Meta, [2]string{"Spec", d.Spec})
		}
		if len(d.TargetRepos) > 0 {
			v.Meta = append(v.Meta, [2]string{"Target repos", strings.Join(d.TargetRepos, ", ")})
		}
		if len(d.Operations) > 0 {
			v.Meta = append(v.Meta, [2]string{"Operations", strings.Join(d.Operations, ", ")})
		}
		if !d.ExcerptWithheld {
			v.Body = d.Excerpt
		}
		return v, nil

	case "inbox":
		item, err := s.store.ExternalGet(ctx, p.ProductID, p.TargetID)
		if err != nil {
			return v, err
		}
		v.Title = item.Title
		if v.Title == "" {
			v.Title = item.ExternalID
		}
		v.Status = item.Status
		if item.Source != "" {
			v.Meta = append(v.Meta, [2]string{"Source", item.Source})
		}
		if lbl := item.OptionLabel(); lbl != "" {
			v.Meta = append(v.Meta, [2]string{"Answer", lbl})
		}
		if item.Text != "" {
			v.Meta = append(v.Meta, [2]string{"Note", item.Text})
		}
		parts := []string{}
		if item.Question != "" {
			parts = append(parts, item.Question)
		}
		if item.Context != "" {
			parts = append(parts, item.Context)
		}
		v.Body = strings.Join(parts, "\n\n")
		return v, nil

	case "task":
		card, err := s.store.BoardCard(ctx, p.ProductID, p.TargetID)
		if err != nil {
			return v, err
		}
		v.Title = card.Label
		if v.Title == "" {
			v.Title = card.ID
		}
		v.Status = card.Status
		if card.Column != "" {
			v.Meta = append(v.Meta, [2]string{"Column", card.Column})
		}
		if card.Role != "" {
			v.Meta = append(v.Meta, [2]string{"Role", card.Role})
		}
		if len(card.Labels) > 0 {
			v.Meta = append(v.Meta, [2]string{"Labels", strings.Join(card.Labels, ", ")})
		}
		return v, nil
	}
	return v, ErrNotFound
}

// handleReadOnlyView serves GET /ro/{token} (publicly /app/ro/{token}).
func (s *server) handleReadOnlyView(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", backOfficeCSP)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")

	key, ok := s.readonlyKey()
	if !ok {
		http.Error(w, "read-only links unavailable", http.StatusServiceUnavailable)
		return
	}
	tok := strings.TrimSpace(r.PathValue("token"))
	payload, err := verifyROToken(key, tok, time.Now().UTC())
	if err != nil {
		if errors.Is(err, errROExpired) {
			http.Error(w, "this read-only link has expired", http.StatusGone)
			return
		}
		http.Error(w, "read-only link not found", http.StatusNotFound)
		return
	}
	data, err := s.loadROItem(r.Context(), payload)
	if err != nil {
		http.Error(w, "linked item not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = roPageTmpl.Execute(w, data)
}
