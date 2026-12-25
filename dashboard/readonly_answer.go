package main

// The answer link of an inbox item (D-180, docs/designs/inbox-answer-link.md): a person with no
// account answers the item from its read-only page.
//
// The right to answer is the answer key, an HMAC of the read-only token under its own derived key.
// It travels only in the URL fragment (#jawab=KEY), which a browser never sends, and in the body of
// POST /ro/{token}/answer, which the page's script makes. So the key is in no access log, and the
// token in the path can only read, as before. Nothing is stored per link: an item is answered once,
// and Store.AnswerExternal refuses a second answer under the store's lock.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	answerBodyMax  = 64 << 10 // 4000 characters, percent-encoded, and the other fields
	answerFragment = "jawab"
)

// roAnswerForm is the form on the page of an open inbox item. It is rendered hidden: the server
// cannot know whether the visitor holds the key, so the page's script shows it when the address
// carries one. It holds nothing secret.
type roAnswerForm struct {
	Options []QuestionOption // as offered; value 1..n
	Nonce   string
}

// answerKey is the right to answer the item a token names: 43 characters, never part of a path. It
// is bound to the token and to the asking client's own token, so replacing that client's token, or
// removing the client, ends every answer link it was given, and nothing else.
func (s *server) answerKey(token string, cl *apiClient) (string, bool) {
	if s == nil || s.auth == nil || len(s.auth.key) == 0 || cl == nil {
		return "", false
	}
	d := hmac.New(sha256.New, s.auth.key)
	d.Write([]byte("gaos-answer-link-v1"))
	m := hmac.New(sha256.New, d.Sum(nil))
	m.Write(cl.sum[:])
	m.Write([]byte(token))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)), true
}

// apiClientNamed is the machine client of that name, or nil.
func (s *server) apiClientNamed(name string) *apiClient {
	if s == nil || s.api == nil {
		return nil
	}
	for _, c := range s.api.clients {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// roNonce is one response's script nonce.
func roNonce() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// roPageCSP is the read-only page's policy: its own scripts only, calls to this origin only, no
// native form post, no framing.
func roPageCSP(nonce string) string {
	return "default-src 'none'; script-src 'nonce-" + nonce + "'; style-src 'unsafe-inline'; connect-src 'self'; " +
		"img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}

var (
	// A name is unaccented letters and digits with spaces and a few marks; it may not hold, as a word
	// between any of those marks, a word that reads as GAOS's own. No "@": an e-mail address is
	// never a name here, so this route can never say which addresses are back-office accounts.
	answerName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 .'_-]{0,63}$`)
	answerNotMe = regexp.MustCompile(`(?i)(^|[^a-z0-9])(operator|admin|administrator|gaos)([^a-z0-9]|$)`)
	answerSpace = regexp.MustCompile(`\s+`)
)

func answerJSON(w http.ResponseWriter, code int, body map[string]any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func answerRefuse(w http.ResponseWriter, code int, kind, msg, field string) {
	body := map[string]any{"error": kind, "message": msg}
	if field != "" {
		body["field"] = field
	}
	answerJSON(w, code, body)
}

// handleReadOnlyAnswer serves POST /ro/{token}/answer. The gate's origin check has already run.
func (s *server) handleReadOnlyAnswer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", backOfficeCSP)
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if !s.answerLimit.allow(jenkinsSource(r)) {
		answerRefuse(w, http.StatusTooManyRequests, "limited", "Terlalu banyak percobaan. Tunggu sebentar.", "")
		return
	}
	key, ok := s.readonlyKey()
	if !ok {
		answerRefuse(w, http.StatusServiceUnavailable, "unavailable", "Belum tersimpan. Coba kirim lagi.", "")
		return
	}
	tok := strings.TrimSpace(r.PathValue("token"))
	p, err := verifyROToken(key, tok, time.Now().UTC())
	if err != nil {
		if errors.Is(err, errROExpired) {
			answerRefuse(w, http.StatusGone, "expired-link", "Tautan kedaluwarsa.", "")
			return
		}
		answerRefuse(w, http.StatusNotFound, "not-found", "Tautan tidak lagi tersedia.", "")
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		answerRefuse(w, http.StatusUnsupportedMediaType, "bad-type", "Formulir tidak dikenali.", "")
		return
	}
	// The server sets only a header timeout: a slow body gets 30 seconds.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(30 * time.Second))
	r.Body = http.MaxBytesReader(w, r.Body, answerBodyMax)
	if err := r.ParseForm(); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			answerRefuse(w, http.StatusRequestEntityTooLarge, "too-large", "Jawaban terlalu panjang.", "text")
			return
		}
		answerRefuse(w, http.StatusBadRequest, "bad-form", "Formulir tidak terbaca.", "")
		return
	}
	f := r.PostForm // never the query string: nothing typed may reach an access log
	const cannot = "Tautan ini tidak bisa menjawab."
	if p.Kind != "inbox" || !apiInboxID.MatchString(p.TargetID) {
		answerRefuse(w, http.StatusForbidden, "forbidden", cannot, "")
		return
	}
	done := func(code int, kind, msg, field string) {
		log.Printf("ro: answer %q/%q %s peer=%s xff=%q", p.ProductID, p.TargetID, kind, r.RemoteAddr,
			qaTrim(inboxText(r.Header.Get("X-Forwarded-For")), 200))
		if kind == "ok" {
			answerJSON(w, code, map[string]any{"ok": true})
			return
		}
		answerRefuse(w, code, kind, msg, field)
	}
	const notSaved = "Belum tersimpan. Coba kirim lagi."
	x, err := s.store.ExternalGet(r.Context(), p.ProductID, p.TargetID)
	if errors.Is(err, ErrNotFound) {
		done(http.StatusNotFound, "not-found", "Tautan tidak lagi tersedia.", "")
		return
	} else if err != nil {
		done(http.StatusServiceUnavailable, "unavailable", notSaved, "")
		return
	}
	// The key is bound to the asking client as it is now: its token, and its right to the product.
	asker := s.apiClientNamed(effectiveAsker(x.QuestionPayload))
	want, ok := s.answerKey(tok, asker)
	if !ok || !asker.products[p.ProductID] || subtle.ConstantTimeCompare([]byte(f.Get("key")), []byte(want)) != 1 {
		done(http.StatusForbidden, "forbidden", cannot, "")
		return
	}
	choice, _ := strconv.Atoi(strings.TrimSpace(f.Get("choice")))
	text := strings.TrimSpace(inboxText(f.Get("text")))
	name := strings.TrimSpace(answerSpace.ReplaceAllString(inboxText(f.Get("name")), " "))
	// closed answers for an item that is no longer open: the same answer again is a retry after a
	// lost reply, and is accepted; anything else lost to whoever answered first, or to the deadline.
	closed := func(x ExternalItem) {
		a := x.AnsweredBy
		switch {
		case x.Status == ExtAnswered && a != nil && a.Kind == SourceKindLink && a.Actor == name && x.Choice == choice && x.Text == text:
			done(http.StatusOK, "ok", "", "")
		case x.Status == ExtExpired:
			done(http.StatusConflict, "expired", "Pertanyaan ini sudah kedaluwarsa. Jawaban Anda tidak dikirim.", "")
		default:
			done(http.StatusConflict, "answered", "Pertanyaan ini sudah dijawab lebih dulu. Jawaban Anda tidak dikirim.", "")
		}
	}
	if x.Status != ExtOpen {
		closed(x)
		return
	}
	switch {
	case !answerName.MatchString(name) || answerNotMe.MatchString(name):
		done(http.StatusUnprocessableEntity, "bad-name", "Isi nama Anda sendiri: huruf, angka, spasi atau titik, paling banyak 64 karakter.", "name")
		return
	case choice != ChoiceOther && (choice < 1 || choice > len(x.Options)):
		done(http.StatusUnprocessableEntity, "bad-choice", "Pilih salah satu jawaban.", "choice")
		return
	case choice == ChoiceOther && text == "":
		done(http.StatusUnprocessableEntity, "need-text", "Tulis jawaban Anda di kolom catatan.", "text")
		return
	case utf8.RuneCountInString(text) > externalTextMax:
		done(http.StatusUnprocessableEntity, "bad-text", "Catatan paling banyak 4000 karakter.", "text")
		return
	case secretInStrings([]any{name}) != "":
		done(http.StatusUnprocessableEntity, "secret", "Nama terlihat memuat rahasia (kunci atau token). Isi nama Anda.", "name")
		return
	case secretInStrings([]any{text}) != "":
		done(http.StatusUnprocessableEntity, "secret", "Catatan terlihat memuat rahasia (kunci atau token). Hapus lalu kirim lagi.", "text")
		return
	}
	by := AnswerSource{Kind: SourceKindLink, Client: asker.Name, Actor: name}
	_, err = s.mut(r).AnswerExternal(r.Context(), p.ProductID, p.TargetID, ExternalAnswer{Choice: choice, Text: text, By: by})
	if ac, isClosed := asAnswerClosed(err); isClosed {
		closed(ac.Item)
		return
	}
	switch {
	case err == nil:
		s.inbox.Kick() // tell the asker soon; never wait for it
		done(http.StatusOK, "ok", "", "")
	case errors.Is(err, ErrNotFound):
		done(http.StatusNotFound, "not-found", "Tautan tidak lagi tersedia.", "")
	default: // a store that is replaying refuses every write
		done(http.StatusServiceUnavailable, "unavailable", notSaved, "")
	}
}

func init() {
	template.Must(roPageTmpl.New("ans").Parse(roAnswerHTML))
}

const roAnswerHTML = `<section class="ans" id="roAnswer" aria-labelledby="roAnsH" hidden>
<style>
  .ans { margin: 18px 0 4px; padding: 16px; border: 1px solid var(--brass); border-radius: 10px; background: var(--panel-2); }
  .ans h2 { font-size: 15px; margin: 0 0 12px; color: var(--ink); }
  .ans form { display: grid; gap: 14px; }
  .ans fieldset { border: 0; margin: 0; padding: 0; min-width: 0; display: grid; gap: 6px; }
  .ans legend, .ans-lab { padding: 0; margin: 0 0 6px; font-size: 13px; font-weight: 600; color: var(--ink); }
  .ans-opt { display: grid; grid-template-columns: 18px 1fr; column-gap: 10px; align-items: start; min-height: 44px; padding: 11px 12px; border: 1px solid var(--line); border-radius: 8px; background: var(--panel); cursor: pointer; transition: border-color 120ms ease; }
  .ans-opt input { margin: 2px 0 0; width: 18px; height: 18px; accent-color: var(--brass); }
  .ans-opt:has(input:checked) { border-color: var(--brass); }
  .ans-opt:has(input:focus-visible) { outline: 2px solid var(--brass); outline-offset: 2px; }
  .ans-opt b { font-size: 14px; font-weight: 600; color: var(--ink); overflow-wrap: anywhere; }
  .ans-opt small { grid-column: 2; font-size: 12px; color: var(--ink-2); overflow-wrap: anywhere; }
  .ans-field { display: grid; }
  .ans textarea, .ans input[type="text"] { width: 100%; font: inherit; font-size: 14px; color: var(--ink); background: var(--panel); border: 1px solid var(--line); border-radius: 8px; padding: 10px 12px; }
  .ans textarea { min-height: 96px; resize: vertical; line-height: 1.5; }
  .ans textarea:focus-visible, .ans input[type="text"]:focus-visible { outline: 2px solid var(--brass); outline-offset: 1px; border-color: var(--brass); }
  .ans-hint { margin: 6px 0 0; font-size: 12px; color: var(--ink-2); }
  .ans-go { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 14px; }
  .ans-btn { min-height: 44px; padding: 0 18px; border-radius: 8px; border: 1px solid var(--brass); background: var(--brass); color: var(--panel); font: inherit; font-size: 14px; font-weight: 600; cursor: pointer; transition: transform 120ms var(--ease-out), opacity 120ms ease; }
  .ans-btn:active { transform: scale(.97); }
  .ans-btn:focus-visible { outline: 2px solid var(--ink); outline-offset: 2px; }
  .ans-btn[disabled] { opacity: .6; cursor: default; transform: none; }
  .ans-err, .ans-note { margin: 0 0 12px; padding: 10px 12px; border-radius: 8px; font-size: 13px; line-height: 1.5; color: var(--ink); border: 1px solid var(--line); background: var(--panel); }
  .ans-err { border-color: #E0675C; }
  [data-theme="light"] .ans-err { border-color: #B3372D; }
  .ans-note { margin: 18px 0 4px; }
  @media (prefers-reduced-motion: reduce) { .ans-opt, .ans-btn { transition: none; } .ans-btn:active { transform: none; } }
</style>
<h2 id="roAnsH">Jawab pertanyaan ini</h2>
<p class="ans-err" id="roAnsErr" role="alert" hidden></p>
<form id="roAnsForm" novalidate>
  <fieldset>
    <legend>Pilih jawaban</legend>
    {{range $i, $o := .Options}}<label class="ans-opt"><input type="radio" name="choice" value="{{inc $i}}" required><b>{{$o.Label}}</b>{{if $o.Description}}<small>{{$o.Description}}</small>{{end}}</label>
    {{end}}<label class="ans-opt"><input type="radio" name="choice" value="4" required><b>Jawaban lain (tulis sendiri)</b></label>
  </fieldset>
  <div class="ans-field"><label class="ans-lab" for="roAnsText">Catatan</label><textarea id="roAnsText" name="text" maxlength="4000" aria-describedby="roAnsTextHint"></textarea><p class="ans-hint" id="roAnsTextHint">Wajib bila memilih "Jawaban lain".</p></div>
  <div class="ans-field"><label class="ans-lab" for="roAnsName">Nama Anda</label><input type="text" id="roAnsName" name="name" required maxlength="64" autocomplete="name" aria-describedby="roAnsNameHint"><p class="ans-hint" id="roAnsNameHint">Tidak diverifikasi. Dicatat bersama jawaban dan terlihat oleh siapa pun yang memegang tautan pertanyaan ini.</p></div>
  <div class="ans-go"><button type="submit" class="ans-btn" id="roAnsBtn">Kirim jawaban</button><span class="ans-hint" style="margin:0">Hanya bisa dikirim satu kali dan tidak bisa diubah.</span></div>
</form>
<script nonce="{{.Nonce}}">
(function(){
  var box = document.getElementById("roAnswer"), form = document.getElementById("roAnsForm");
  if (!box || !form || !window.fetch) return;
  var err = document.getElementById("roAnsErr"), btn = document.getElementById("roAnsBtn"), text = document.getElementById("roAnsText");
  var badge = document.getElementById("roBadge");
  // The footer comes after this script in the page, so it is looked up when it is needed.
  function foot(answering) {
    var lead = document.getElementById("roFootLead"), tail = document.getElementById("roFootTail");
    if (lead) lead.textContent = answering ? "This link can answer this question once" : "Read-only link";
    if (tail) tail.hidden = answering;
  }
  var CLOSED = {answered: "Pertanyaan ini sudah dijawab. Formulir ditutup.", expired: "Pertanyaan ini sudah kedaluwarsa. Formulir ditutup.", gone: "Tautan tidak lagi tersedia. Formulir ditutup."};
  var STORE = "roAnswer:" + location.pathname, key = "", sending = false, shut = false;
  function keep(k) { try { if (k) sessionStorage.setItem(STORE, k); else sessionStorage.removeItem(STORE); } catch (e) {} }
  // The right to answer arrives in the fragment, which is never sent to the server. It is taken out of
  // the address at once, so copying the address passes on the page and not the right; this tab keeps it.
  function take() {
    var m = /^#jawab=([A-Za-z0-9_-]{43})$/.exec(location.hash);
    if (m) { key = m[1]; keep(key); try { history.replaceState(null, "", location.pathname + location.search); } catch (e) {} }
    else if (!key) { try { key = sessionStorage.getItem(STORE) || ""; } catch (e) {} }
    if (!key || shut) return;
    box.hidden = false;
    if (badge) badge.textContent = "GAOS · Answer link";
    foot(true);
  }
  // close ends the form for good and keeps what was typed readable.
  function close(msg) {
    if (shut) return;
    shut = true; keep(""); key = "";
    [].forEach.call(form.elements, function(el) { el.disabled = true; });
    btn.parentNode.hidden = true; err.hidden = true;
    var p = document.createElement("p"); p.className = "ans-note"; p.setAttribute("role", "status"); p.textContent = msg;
    box.insertBefore(p, form);
    if (badge) badge.textContent = "GAOS · Read-only";
    foot(false);
  }
  // The stepper's poll calls this when the item is no longer open, or when the link stopped working.
  // While an answer is on its way, that answer's own reply decides.
  window.roAnswerClose = function(why) { if (!sending && !box.hidden) close(CLOSED[why] || CLOSED.answered); };
  function say(msg, field) {
    if (shut) return;
    err.textContent = msg; err.hidden = false; btn.disabled = false; btn.textContent = "Kirim jawaban";
    var el = field && form.querySelector('[name="' + field + '"]'); if (el) el.focus();
  }
  form.addEventListener("change", function() { var c = form.querySelector('input[name="choice"]:checked'); text.required = !!c && c.value === "4"; });
  form.addEventListener("submit", function(e) {
    e.preventDefault();
    if (sending || shut || !key) return;
    if (!form.reportValidity()) return;
    sending = true; err.hidden = true; btn.disabled = true; btn.textContent = "Mengirim…";
    var c = form.querySelector('input[name="choice"]:checked');
    var body = new URLSearchParams({key: key, choice: c ? c.value : "", text: text.value, name: document.getElementById("roAnsName").value});
    fetch(location.pathname.replace(/\/+$/, "") + "/answer", {method: "POST", credentials: "omit", cache: "no-store", body: body}).then(function(r) {
      return r.json().catch(function() { return {}; }).then(function(d) { return {code: r.status, d: d}; });
    }).then(function(x) {
      if (x.d && x.d.ok) { keep(""); location.reload(); return; }
      sending = false;
      var msg = (x.d && x.d.message) || "Belum tersimpan. Coba kirim lagi.";
      if (x.code === 409 || x.code === 403 || x.code === 404 || x.code === 410) { close(msg); return; }
      say(msg, x.d && x.d.field);
    }).catch(function() { sending = false; say("Tidak terhubung. Coba kirim lagi."); });
  });
  window.addEventListener("hashchange", take);
  take();
  document.addEventListener("DOMContentLoaded", function() { if (!box.hidden && !shut) foot(true); });
})();
</script>
</section>`
