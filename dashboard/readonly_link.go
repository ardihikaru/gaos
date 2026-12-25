package main

// Tokenized read-only view links for external integrations (such as qa-tool).
//
// A QA-scoped bearer client mints a time-bounded, item-scoped link via
// POST /v1/products/{id}/readonly-links. Anyone with that link can view ONLY
// that single defect, inbox item, or board card at GET /ro/{token} (publicly
// /app/ro/{token}) without signing into the back office. The page and its poll
// are GET-only, set no session cookie, and enforce domain-separated HMAC-SHA256
// signing. The token can only read. The one write, POST /ro/{token}/answer,
// needs a second secret that is never part of a path (readonly_answer.go, D-180).

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"log"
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
	// Answer asks for an answer link (D-180): the same address plus the answer key in its fragment.
	Answer bool `json:"answer"`
}

type apiReadOnlyLinkOut struct {
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expiresAt"`
	Answer    bool   `json:"answer,omitempty"`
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
	if body.Answer {
		// Only the client that asked an open inbox item gets its answer link; the admin token has
		// no client and never answers (D-083).
		if cl == nil {
			apiErr(w, http.StatusForbidden, "answer-not-allowed", "the admin token cannot issue an answer link")
			return
		}
		if body.Kind != "inbox" {
			apiErr(w, http.StatusUnprocessableEntity, "answer-not-allowed", "only an inbox item can have an answer link")
			return
		}
		if !apiInboxID.MatchString(body.TargetID) {
			apiErr(w, http.StatusNotFound, "not-found", "no such inbox item")
			return
		}
		x, err := s.store.ExternalGet(r.Context(), pid, body.TargetID)
		if err != nil || effectiveAsker(x.QuestionPayload) != cl.Name {
			apiErr(w, http.StatusNotFound, "not-found", "no such inbox item")
			return
		}
		if x.Status != ExtOpen {
			apiErr(w, http.StatusConflict, "not-open", "that question is already answered or expired")
			return
		}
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
	out := apiReadOnlyLinkOut{URL: s.roPublicBase() + "/ro/" + tok, ExpiresAt: exp}
	if body.Answer {
		ak, ok := s.answerKey(tok, cl)
		if !ok {
			apiErr(w, http.StatusServiceUnavailable, "signing-unavailable", "signing key is not configured")
			return
		}
		out.URL, out.Answer = out.URL+"#"+answerFragment+"="+ak, true
		log.Printf("api: answer link issued %q/%q by %s expires %d", pid, body.TargetID, cl.Name, exp)
	}
	apiJSON(w, http.StatusOK, out)
}

type roViewData struct {
	Kind      string
	ProductID string
	TargetID  string
	Title     string
	Status    string
	Meta      [][2]string
	Body      string
	ExpiresAt string
	// Timeline is the stepper of a policy task card or an inbox item; nil for every other item.
	Timeline *roTimeline
	// Answer is the hidden answer form of an open inbox item (D-180); nil for everything else.
	Answer *roAnswerForm
	// Nonce is this response's script nonce; the page's policy allows no other script.
	Nonce string
}

var roPageTmpl = template.Must(template.New("ro").Funcs(template.FuncMap{"inc": func(i int) int { return i + 1 }}).Parse(`<!doctype html>
<html lang="en" data-theme="dark">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="robots" content="noindex,nofollow">
<meta name="color-scheme" content="dark light">
<title>{{with .Timeline}}{{.TitleMark}}{{end}}GAOS Read-Only · {{.Title}}</title>
<script nonce="{{.Nonce}}">
(function(){
  try{
    var m = document.cookie.match(/(?:^|;\s*)gaos_theme=(dark|light)/);
    var t = m ? m[1] : (localStorage.getItem("gaos_theme") || "");
    if (t === "light" || t === "dark") {
      document.documentElement.setAttribute("data-theme", t);
    }
  }catch(e){}
})();
</script>
<style>
  :root {
    --bg: #151310;
    --panel: #1C1A16;
    --panel-2: #232019;
    --line: #37322A;
    --line-soft: #2B2721;
    --ink: #EFE8DA;
    --ink-2: #B3A992;
    --ink-3: #807867;
    --brass: #CFA047;
    --ro-bg: rgba(123, 166, 220, .16);
    --ro-fg: #7BA6DC;
    --ro-line: rgba(123, 166, 220, .32);
    --shadow: 0 24px 46px -24px rgba(0, 0, 0, .75);
    --ease-out: cubic-bezier(0.23, 1, 0.32, 1);
  }
  [data-theme="light"] {
    --bg: #E4E2D8;
    --panel: #FAF8F2;
    --panel-2: #F0EDE3;
    --line: #CBC5B4;
    --line-soft: #DAD5C6;
    --ink: #22211C;
    --ink-2: #55524A;
    --ink-3: #7C7767;
    --brass: #8A6716;
    --ro-bg: rgba(44, 99, 166, .12);
    --ro-fg: #2C63A6;
    --ro-line: rgba(44, 99, 166, .28);
    --shadow: 0 12px 28px -18px rgba(34, 33, 28, .18);
  }
  *, *::before, *::after { box-sizing: border-box; }
  body { font-family: system-ui, -apple-system, sans-serif; background: var(--bg); color: var(--ink); margin: 0; padding: 24px; min-height: 100vh; }
  .wrap { max-width: 820px; margin: 0 auto; background: var(--panel); border: 1px solid var(--line); border-radius: 12px; padding: 24px; box-shadow: var(--shadow); }
  .top { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; margin-bottom: 14px; }
  .badge { display: inline-block; padding: 2px 9px; border-radius: 999px; font-size: 12px; font-weight: 600; background: var(--panel-2); color: var(--ink-2); border: 1px solid var(--line-soft); }
  .ro { background: var(--ro-bg); color: var(--ro-fg); border-color: var(--ro-line); }
  .theme-btn { margin-left: auto; flex-shrink: 0; display: inline-flex; align-items: center; gap: 6px; padding: 5px 10px; border-radius: 8px; border: 1px solid var(--line); background: var(--panel-2); color: var(--ink-2); font: inherit; font-size: 12px; font-weight: 500; cursor: pointer; transition: transform 120ms var(--ease-out), border-color 120ms ease, color 120ms ease; }
  .theme-btn svg { width: 15px; height: 15px; fill: none; stroke: currentColor; stroke-width: 1.8; stroke-linecap: round; stroke-linejoin: round; }
  .theme-btn:active { transform: scale(.97); }
  .theme-btn:focus-visible { outline: 2px solid var(--brass); outline-offset: 2px; }
  @media (hover:hover) and (pointer:fine) {
    .theme-btn:hover { border-color: var(--brass); color: var(--ink); }
  }
  [data-theme="dark"] .i-moon, [data-theme="dark"] .lbl-dark { display: none; }
  [data-theme="light"] .i-sun, [data-theme="light"] .lbl-light { display: none; }
  h1 { font-size: 20px; margin: 0 0 14px; line-height: 1.3; word-break: break-word; color: var(--ink); }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: 6px 16px; margin: 0 0 16px; font-size: 13px; }
  dt { color: var(--ink-3); font-weight: 500; }
  dd { margin: 0; color: var(--ink); font-family: ui-monospace, SFMono-Regular, monospace; word-break: break-word; }
  pre { background: var(--panel-2); color: var(--ink); border: 1px solid var(--line); border-radius: 8px; padding: 14px; font-size: 13px; line-height: 1.5; white-space: pre-wrap; word-break: break-word; overflow-x: auto; margin: 0; }
  .foot { margin-top: 16px; font-size: 12px; color: var(--ink-3); }
  @media (max-width: 520px) {
    body { padding: 14px; }
    .wrap { padding: 16px; }
    dl { grid-template-columns: 1fr; gap: 2px; }
    dd { margin-bottom: 8px; }
  }
  @media (prefers-reduced-motion: reduce) {
    .theme-btn { transition: none; }
    .theme-btn:active { transform: none; }
  }
</style>
</head>
<body>
<main class="wrap">
  <div class="top">
    <span class="badge ro" id="roBadge">GAOS · Read-only</span>
    <span class="badge">{{.Kind}}</span>
    {{if .Status}}<span class="badge" id="roStatus">{{.Status}}</span>{{end}}
    <button type="button" class="theme-btn" id="roThemeBtn" aria-label="Switch to light theme" title="Switch theme (T)">
      <svg class="i-sun" viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="4.2"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6l1.4 1.4M17 17l1.4 1.4M18.4 5.6L17 7M7 17l-1.4 1.4"/></svg>
      <svg class="i-moon" viewBox="0 0 24 24" aria-hidden="true"><path d="M20 14.5A8.5 8.5 0 1 1 9.5 4a6.8 6.8 0 0 0 10.5 10.5Z"/></svg>
      <span class="lbl-light">Light</span>
      <span class="lbl-dark">Dark</span>
    </button>
  </div>
  <h1>{{.Title}}</h1>
  <dl>
    <dt>Product</dt><dd>{{.ProductID}}</dd>
    <dt>Reference</dt><dd>{{.TargetID}}</dd>
    {{range .Meta}}<dt>{{index . 0}}</dt><dd>{{index . 1}}</dd>{{end}}
  </dl>
  {{with .Timeline}}{{template "tl" .}}{{end}}
  {{if .Body}}<pre>{{.Body}}</pre>{{end}}
  {{with .Answer}}{{template "ans" .}}{{end}}
  <p class="foot"><span id="roFootLead">{{if .Timeline}}Read-only link{{else}}Read-only snapshot link{{end}}</span>. Expires {{.ExpiresAt}}.<span id="roFootTail"> No write actions are available on this page.</span></p>
</main>
<script nonce="{{.Nonce}}">
(function(){
  var btn = document.getElementById("roThemeBtn");
  function apply(t, persist) {
    document.documentElement.setAttribute("data-theme", t);
    if (btn) {
      btn.setAttribute("aria-label", t === "dark" ? "Switch to light theme" : "Switch to dark theme");
      btn.setAttribute("aria-pressed", t === "light" ? "true" : "false");
    }
    if (persist) {
      try {
        document.cookie = "gaos_theme=" + t + ";path=/;max-age=31536000;samesite=lax";
        localStorage.setItem("gaos_theme", t);
      } catch(e) {}
    }
  }
  function toggle() {
    apply(document.documentElement.getAttribute("data-theme") === "dark" ? "light" : "dark", true);
  }
  apply(document.documentElement.getAttribute("data-theme") || "dark", false);
  if (btn) btn.addEventListener("click", toggle);
  document.addEventListener("keydown", function(e) {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    var tag = e.target && e.target.tagName;
    if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return;
    if (e.key === "t" || e.key === "T") toggle();
  });
})();
</script>
</body>
</html>`))

func (s *server) loadROItem(ctx context.Context, p roTokenPayload) (roViewData, error) {
	v := roViewData{
		Kind:      p.Kind,
		ProductID: p.ProductID,
		TargetID:  p.TargetID,
		ExpiresAt: pageTime(p.Exp),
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
		// The answer is on the journey's answered step, which the poll keeps current (D-180).
		parts := []string{}
		if item.Question != "" {
			parts = append(parts, item.Question)
		}
		if item.Context != "" {
			parts = append(parts, item.Context)
		}
		v.Body = strings.Join(parts, "\n\n")
		tl := buildInboxTimeline(item)
		v.Timeline = &tl
		if item.Status == ExtOpen {
			v.Answer = &roAnswerForm{Options: item.Options}
		}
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
		if card.UpdatedAt > 0 {
			v.Meta = append(v.Meta, [2]string{"Terakhir diperbarui", pageTime(card.UpdatedAt)})
		}
		if hasLabel(card.Labels, LabelSourcePolicy) {
			if steps, terr := s.store.PolicyTimeline(ctx, p.ProductID, p.TargetID); terr == nil {
				tl := buildROTimeline(steps, card.Status)
				v.Timeline = &tl
			}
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
	// The page shows text that others wrote and, with an answer link, handles a secret: only its own
	// scripts run, and they may call this origin only.
	data.Nonce = roNonce()
	if data.Timeline != nil {
		data.Timeline.Nonce = data.Nonce
	}
	if data.Answer != nil {
		data.Answer.Nonce = data.Nonce
	}
	w.Header().Set("Content-Security-Policy", roPageCSP(data.Nonce))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = roPageTmpl.Execute(w, data)
}
