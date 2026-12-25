package main

// The answer link of an inbox item (docs/designs/inbox-answer-link.md, D-180).

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// alWorld is a server with the QA tool as a client and open inbox items it asked on its product.
type alWorld struct {
	t   *testing.T
	srv *server
	st  *MemStore
	pid string
	n   int
}

func newALWorld(t *testing.T, ids ...string) *alWorld {
	t.Helper()
	srv, st, pids := apiFixture(t, qaWithOrigin)
	w := &alWorld{t: t, srv: srv, st: st, pid: pids[0]}
	for _, id := range ids {
		if code, _ := mustAsk(t, srv, w.pid, askJSON(id)); code != 201 && code != 200 {
			t.Fatalf("ask %s answered %d", id, code)
		}
	}
	return w
}

var alURL = regexp.MustCompile(`/ro/([^#/]+)(?:#jawab=([A-Za-z0-9_-]{43}))?$`)

// mint asks for a link as the QA tool and returns the reply, the token and the answer key.
func (w *alWorld) mint(token, kind, target string, answer bool) (rec *httptest.ResponseRecorder, tok, key string, out map[string]any) {
	w.t.Helper()
	body := fmt.Sprintf(`{"kind":%q,"targetId":%q,"ttlHours":2`, kind, target)
	if answer {
		body += `,"answer":true`
	}
	rec = call(w.t, w.srv, "POST", "/v1/products/"+w.pid+"/readonly-links", token, body+"}")
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if u, _ := out["url"].(string); u != "" {
		if m := alURL.FindStringSubmatch(u); m != nil {
			tok, key = m[1], m[2]
		}
	}
	return rec, tok, key, out
}

func (w *alWorld) link(id string) (tok, key string) {
	w.t.Helper()
	rec, tok, key, _ := w.mint(tokQA, "inbox", id, true)
	if rec.Code != 200 || tok == "" || key == "" {
		w.t.Fatalf("the answer link of %s answered %d %s", id, rec.Code, rec.Body)
	}
	return tok, key
}

// post sends the form as the page's script does: same-host Origin, each request from its own source
// unless the headers say otherwise.
func (w *alWorld) post(tok string, f url.Values, hdr ...string) (int, map[string]any) {
	w.t.Helper()
	w.n++
	req := httptest.NewRequest("POST", "/ro/"+tok+"/answer", strings.NewReader(f.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	req.Header.Set("Origin", "http://"+req.Host)
	req.Header.Set("X-Real-IP", fmt.Sprintf("198.51.100.%d", w.n%250+1))
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	w.srv.routes().ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out == nil {
		out = map[string]any{}
	}
	return rec.Code, out
}

func alForm(key, choice, text, name string) url.Values {
	return url.Values{"key": {key}, "choice": {choice}, "text": {text}, "name": {name}}
}

func (w *alWorld) item(id string) ExternalItem {
	w.t.Helper()
	x, err := w.st.ExternalGet(w.t.Context(), w.pid, id)
	if err != nil {
		w.t.Fatalf("ExternalGet %s: %v", id, err)
	}
	return x
}

func (w *alWorld) answers() int {
	n := 0
	w.st.mu.Lock()
	defer w.st.mu.Unlock()
	for _, e := range w.st.events {
		if e.Type == ExternalQuestionAnswered {
			n++
		}
	}
	return n
}

func (w *alWorld) get(path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	w.srv.routes().ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	return rec
}

func (w *alWorld) expire(id string) {
	w.st.mu.Lock()
	defer w.st.mu.Unlock()
	for i := range w.st.events {
		if q := w.st.events[i].Payload.Question; q != nil && q.ExternalID == id {
			q.Deadline = time.Now().Unix() - 5
		}
	}
	w.st.expireExternalLocked(time.Now().Unix())
}

// TestAnswerLinkIsIssuedOnlyForAnOpenItemOfTheAsker: the mint route gives an answer link, a read-only
// address with the answer key in its fragment, only to the client that asked an open inbox item; the
// key is bound to the token and to the client's own token (TC-1533).
func TestAnswerLinkIsIssuedOnlyForAnOpenItemOfTheAsker(t *testing.T) {
	w := newALWorld(t, "al-1", "al-2", "al-done", "al-late")
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	rec, tok, key, out := w.mint(tokQA, "inbox", "al-1", true)
	if rec.Code != 200 || key == "" || out["answer"] != true {
		t.Fatalf("the answer link answered %d %s", rec.Code, rec.Body)
	}
	if _, plain, noKey, plainOut := w.mint(tokQA, "inbox", "al-1", false); plain != tok || noKey != "" || plainOut["answer"] != nil ||
		strings.Contains(plainOut["url"].(string), "#") {
		t.Errorf("a link without answer must be the same read-only address with no fragment: %v (token equal %v)", plainOut, plain == tok)
	}
	qa := w.srv.apiClientNamed(ClientQATools)
	if want, ok := w.srv.answerKey(tok, qa); !ok || want != key {
		t.Errorf("the key in the link is not the token's answer key")
	}
	if _, tok2, key2, _ := w.mint(tokQA, "inbox", "al-2", true); tok2 == tok || key2 == key {
		t.Errorf("two items share a token or a key")
	}
	other := *qa
	other.sum = sumOf(tokOut)
	if k, _ := w.srv.answerKey(tok, &other); k == key {
		t.Errorf("the key does not depend on the asking client's token")
	}
	if _, ok := w.srv.answerKey(tok, nil); ok {
		t.Errorf("a key was made for no client")
	}
	if l := logs.String(); !strings.Contains(l, "api: answer link issued") || !strings.Contains(l, `"al-1" by qa-tools`) || strings.Contains(l, tok) || strings.Contains(l, key) {
		t.Errorf("the issue log line is wrong or carries the token or the key: %s", l)
	}

	if rec, _, _, out := w.mint(tokAdmin, "inbox", "al-1", true); rec.Code != 403 || out["error"] != "answer-not-allowed" {
		t.Errorf("the admin token answered %d %s; want 403 answer-not-allowed", rec.Code, rec.Body)
	}
	for _, kind := range []string{"task", "defect"} {
		if rec, _, _, out := w.mint(tokQA, kind, "al-1", true); rec.Code != 422 || out["error"] != "answer-not-allowed" {
			t.Errorf("kind %s answered %d %s; want 422 answer-not-allowed", kind, rec.Code, rec.Body)
		}
	}
	// an item another client asked, an unknown item and an id that is no inbox id: one body
	if _, _, _, err := w.st.AskExternal(t.Context(), w.pid, ExternalAsk{ExternalID: "al-theirs", Title: "x", Question: "x?",
		Options: defaultExternalOptions(), AskedBy: "hikaru-app"}); err != nil {
		t.Fatal(err)
	}
	unknown, _, _, _ := w.mint(tokQA, "inbox", "al-none", true)
	for _, id := range []string{"al-theirs", "al\nforged line"} {
		rec, _, _, _ := w.mint(tokQA, "inbox", id, true)
		if rec.Code != 404 || unknown.Code != 404 || rec.Body.String() != unknown.Body.String() {
			t.Errorf("%q answered %d %s; want the 404 of an unknown item, %s", id, rec.Code, rec.Body, unknown.Body)
		}
	}
	if _, err := w.st.AnswerExternal(t.Context(), w.pid, "al-done", ExternalAnswer{Choice: 1, By: AnswerSource{Kind: SourceKindGAOS, Client: ClientBackOffice, Actor: testEmail}}); err != nil {
		t.Fatal(err)
	}
	w.expire("al-late")
	for _, id := range []string{"al-done", "al-late"} {
		if rec, _, _, out := w.mint(tokQA, "inbox", id, true); rec.Code != 409 || out["error"] != "not-open" {
			t.Errorf("%s answered %d %s; want 409 not-open", id, rec.Code, rec.Body)
		}
		if rec, _, key, _ := w.mint(tokQA, "inbox", id, false); rec.Code != 200 || key != "" {
			t.Errorf("a read-only link of %s answered %d", id, rec.Code)
		}
	}
}

// TestAnswerLinkPageCarriesTheHiddenForm: the page of an open inbox item carries the answer form,
// hidden, with nothing chosen and no address to post to natively; no other page does; the page's
// policy lets only its own scripts run (TC-1534).
func TestAnswerLinkPageCarriesTheHiddenForm(t *testing.T) {
	w := newALWorld(t, "al-1", "al-done", "al-late")
	if _, _, _, err := w.st.AskExternal(t.Context(), w.pid, ExternalAsk{ExternalID: "al-x", Title: "t", Question: "q?",
		Options: []QuestionOption{{Label: "<i>Ya</i>", Description: `"quoted" <desc>`}, {Label: "Tidak"}}}); err != nil {
		t.Fatal(err)
	}
	tok, key := w.link("al-x")
	rec := w.get("/ro/" + tok)
	body := rec.Body.String()
	for _, want := range []string{`<section class="ans" id="roAnswer" aria-labelledby="roAnsH" hidden>`, `name="choice" value="1" required><b>&lt;i&gt;Ya&lt;/i&gt;</b><small>&#34;quoted&#34; &lt;desc&gt;</small>`,
		`name="choice" value="2" required><b>Tidak</b></label>`, `name="choice" value="4" required><b>Jawaban lain (tulis sendiri)</b>`, `<textarea id="roAnsText" name="text" maxlength="4000"`,
		`name="name" required maxlength="64"`, "Tidak diverifikasi. Dicatat bersama jawaban dan terlihat oleh siapa pun yang memegang tautan pertanyaan ini.",
		"Hanya bisa dikirim satu kali dan tidak bisa diubah.", `/^#jawab=([A-Za-z0-9_-]{43})$/.exec(location.hash)`, `history.replaceState(null, "", location.pathname + location.search)`,
		`window.addEventListener("hashchange", take)`, `credentials: "omit"`, `window.roAnswerClose = function(why)`, `p.textContent = msg`,
		`<span class="badge ro" id="roBadge">GAOS · Read-only</span>`, `<span id="roFootTail"> No write actions are available on this page.</span>`,
		`if (d.status && d.status !== "open" && window.roAnswerClose) window.roAnswerClose(d.status);`, `window.roAnswerClose("gone")`} {
		if rec.Code != 200 || !strings.Contains(body, want) {
			t.Errorf("the page of an open item (%d) lacks %q", rec.Code, want)
		}
	}
	for _, bad := range []string{" checked", "<form action", `action="`, `value="3" required`, key, "ZgotmplZ", "<i>Ya</i>"} {
		if strings.Contains(body, bad) {
			t.Errorf("the page of an open item carries %q", bad)
		}
	}
	csp := rec.Header().Get("Content-Security-Policy")
	nonce := regexp.MustCompile(`script-src 'nonce-([0-9a-f]{32})';`).FindStringSubmatch(csp)
	if nonce == nil || !strings.HasPrefix(csp, "default-src 'none';") || !strings.Contains(csp, "connect-src 'self'") || !strings.Contains(csp, "form-action 'none'") ||
		!strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "base-uri 'none'") || strings.Contains(csp, "script-src 'unsafe") {
		t.Fatalf("the page's policy is %q", csp)
	}
	if n, with := strings.Count(body, "<script"), strings.Count(body, `<script nonce="`+nonce[1]+`">`); n == 0 || n != with {
		t.Errorf("%d scripts, %d with this response's nonce", n, with)
	}
	if again := w.get("/ro/" + tok).Header().Get("Content-Security-Policy"); again == csp {
		t.Errorf("two responses share a nonce")
	}
	if rec.Header().Get("Referrer-Policy") != "no-referrer" || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("the page's headers changed: %v", rec.Header())
	}

	if _, err := w.st.AnswerExternal(t.Context(), w.pid, "al-done", ExternalAnswer{Choice: 1, By: AnswerSource{Kind: SourceKindGAOS, Client: ClientBackOffice, Actor: testEmail}}); err != nil {
		t.Fatal(err)
	}
	w.expire("al-late")
	for _, id := range []string{"al-done", "al-late"} {
		_, tok, _, _ := w.mint(tokQA, "inbox", id, false)
		if r := w.get("/ro/" + tok); r.Code != 200 || strings.Contains(r.Body.String(), `id="roAnswer"`) || strings.Contains(r.Body.String(), testEmail) {
			t.Errorf("the page of %s (%d) carries the form or the operator's account", id, r.Code)
		}
	}
	w.st.mu.Lock()
	w.st.tasks = append(w.st.tasks, TaskRecord{ID: "t-plain", DeskID: w.pid, Status: StatusDone, Title: "biasa"})
	w.st.mu.Unlock()
	if rec, tok, _, _ := w.mint(tokQA, "task", "t-plain", false); rec.Code != 200 || strings.Contains(w.get("/ro/"+tok).Body.String(), `id="roAnswer"`) {
		t.Errorf("a card's page (%d) carries the form", rec.Code)
	}
}

// TestAnswerLinkAnswersOnce: a holder of the link answers the item once, under a name they typed; the
// answer is recorded as given by link, shown on the journey, pushed to the asker with its source, and
// the same answer again writes nothing (TC-1535).
func TestAnswerLinkAnswersOnce(t *testing.T) {
	w := newALWorld(t, "al-1", "al-own")
	h := &hook{status: 200}
	worker, _ := hookWorker(t, w.st, h)
	w.srv.inbox = worker
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)

	tok, key := w.link("al-1")
	form := alForm(key, "2", "  bukan bug,\r\nsalah data  ", "  Budi   Santoso ")
	code, out := w.post(tok, form)
	if code != 200 || out["ok"] != true {
		t.Fatalf("the answer answered %d %v", code, out)
	}
	select {
	case <-worker.kick:
	default:
		t.Errorf("the delivery worker was not nudged")
	}
	x := w.item("al-1")
	want := AnswerSource{Kind: SourceKindLink, Client: ClientQATools, Actor: "Budi Santoso"}
	if x.Status != ExtAnswered || x.Choice != 2 || x.Text != "bukan bug,\nsalah data" || x.AnsweredBy == nil || *x.AnsweredBy != want {
		t.Fatalf("the item is %s choice %d text %q by %+v; want answered, 2, by %+v", x.Status, x.Choice, x.Text, x.AnsweredBy, want)
	}
	w.st.mu.Lock()
	var actor string
	for _, e := range w.st.events {
		if e.Type == ExternalQuestionAnswered {
			actor = e.Payload.Actor
		}
	}
	w.st.mu.Unlock()
	if actor != "qa-tools/link/Budi Santoso" {
		t.Errorf("the event's actor is %q", actor)
	}
	if l := logs.String(); !strings.Contains(l, `ro: answer "`+w.pid+`"/"al-1" ok peer=`) || strings.Contains(l, tok) || strings.Contains(l, key) || strings.Contains(l, "Budi") || strings.Contains(l, "salah data") {
		t.Errorf("the answer's log line is wrong, or carries the token, the key, the name or the note: %s", l)
	}

	// the page has no form and its answered step shows the answer; the poll carries the same
	body := w.get("/ro/" + tok).Body.String()
	const detail = "Reject · lewat tautan jawaban oleh Budi Santoso (nama tidak diverifikasi)"
	for _, wantS := range []string{`data-detail="` + detail + `"`, "<p class=\"tl-note\">bukan bug,\nsalah data</p>", "Dijawab"} {
		if !strings.Contains(body, wantS) {
			t.Errorf("the page of the answered item lacks %q", wantS)
		}
	}
	if strings.Contains(body, `id="roAnswer"`) {
		t.Errorf("the page of an answered item still has the form")
	}
	var tl roTimeline
	_ = json.Unmarshal(w.get("/ro/"+tok+"/timeline").Body.Bytes(), &tl)
	if len(tl.Steps) < 2 || tl.Steps[1].Detail != detail || tl.Steps[1].Note != "bukan bug,\nsalah data" || tl.Status != ExtAnswered {
		t.Errorf("the poll's answered step is %+v", tl.Steps)
	}

	// the same answer again is accepted and writes nothing; a different one is refused
	before := w.answers()
	if code, out := w.post(tok, form); code != 200 || out["ok"] != true || w.answers() != before {
		t.Errorf("the same answer again answered %d %v and wrote %d event(s)", code, out, w.answers()-before)
	}
	for _, f := range []url.Values{alForm(key, "1", "bukan bug,\nsalah data", "Budi Santoso"), alForm(key, "2", "bukan bug,\nsalah data", "Orang Lain"), alForm(key, "2", "lain", "Budi Santoso")} {
		if code, out := w.post(tok, f); code != 409 || out["error"] != "answered" || w.answers() != before {
			t.Errorf("a different answer answered %d %v", code, out)
		}
	}
	if x := w.item("al-1"); x.Choice != 2 || x.AnsweredBy.Actor != "Budi Santoso" {
		t.Errorf("the first answer changed: %+v", x)
	}

	// the machine API reports the source, and the QA tool's own answer is no retry of it
	if _, got := getState(t, w.srv, w.pid, "al-1"); got.Source == nil || *got.Source != (apiSource{Kind: "link", Client: "qa-tools", Actor: "Budi Santoso"}) {
		t.Errorf("the machine API reports source %+v", got.Source)
	}
	// the push carries the source too
	if worker.RunOnce(t.Context(), time.Now().Unix()) == 0 || h.n() != 1 || h.got[0].Source == nil || h.got[0].Source.Kind != "link" || h.got[0].Source.Actor != "Budi Santoso" || h.got[0].OptionLabel != "Reject" {
		t.Errorf("the push is %+v", h.got)
	}

	// own words: a note is required, and 4000 characters outside ASCII fit
	tok2, key2 := w.link("al-own")
	if code, out := w.post(tok2, alForm(key2, "4", "   ", "Sari")); code != 422 || out["error"] != "need-text" || out["field"] != "text" || w.item("al-own").Status != ExtOpen {
		t.Errorf("own words without a note answered %d %v", code, out)
	}
	long := strings.Repeat("é漢", 2000)
	if code, out := w.post(tok2, alForm(key2, "4", long, "Sari")); code != 200 || out["ok"] != true {
		t.Fatalf("a 4000-character note answered %d %v", code, out)
	}
	if x := w.item("al-own"); x.Choice != ChoiceOther || x.Text != long {
		t.Errorf("the long note was not kept whole: choice %d, %d bytes", x.Choice, len(x.Text))
	}
	if rec := call(t, w.srv, "POST", answerPath(w.pid, "al-own"), tokQA, apiAnswerJSON(4, long, "Sari")); rec.Code != 409 {
		t.Errorf("the QA tool's identical answer answered %d; want 409, it is no retry of a link answer", rec.Code)
	}
	if d := buildInboxTimeline(w.item("al-own")).Steps[1].Detail; d != "Jawaban sendiri · lewat tautan jawaban oleh Sari (nama tidak diverifikasi)" {
		t.Errorf("the own-words step reads %q", d)
	}
}

// TestAnswerLinkRefusals: everything that must not answer does not, and says why (TC-1536).
func TestAnswerLinkRefusals(t *testing.T) {
	w := newALWorld(t, "al-1", "al-2", "al-late", "al-bo")
	tok, key := w.link("al-1")
	tok2, key2 := w.link("al-2")
	ok := alForm(key, "1", "catatan", "Budi")
	refused := func(what string, code int, out map[string]any, wantCode int, wantErr string) {
		t.Helper()
		if code != wantCode || (wantErr != "" && out["error"] != wantErr) || w.item("al-1").Status != ExtOpen {
			t.Errorf("%s answered %d %v (item %s); want %d %s and the item open", what, code, out, w.item("al-1").Status, wantCode, wantErr)
		}
	}

	// the gate: only the page's own origin may post
	for _, o := range []string{"null", "https://evil.example", ""} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/ro/"+tok+"/answer", strings.NewReader(ok.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if o != "" {
			req.Header.Set("Origin", o)
		} else {
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		w.srv.routes().ServeHTTP(rec, req)
		refused("Origin "+o, rec.Code, nil, 403, "")
	}
	// the key
	for name, k := range map[string]string{"no key": "", "a wrong key": strings.Repeat("A", 43), "another item's key": key2} {
		code, out := w.post(tok, alForm(k, "1", "", "Budi"))
		refused(name, code, out, 403, "forbidden")
	}
	_ = tok2
	// the key is bound to the asking client's token and to its right to the product
	qa := w.srv.apiClientNamed(ClientQATools)
	old := qa.sum
	qa.sum = sumOf(tokOut)
	code, out := w.post(tok, ok)
	refused("after the client's token was replaced", code, out, 403, "forbidden")
	qa.sum = old
	delete(qa.products, w.pid)
	code, out = w.post(tok, ok)
	refused("after the client lost the product", code, out, 403, "forbidden")
	qa.products[w.pid] = true
	// the token
	code, out = w.post(tok+"x", ok)
	refused("a tampered token", code, out, 404, "not-found")
	rokey, _ := w.srv.readonlyKey()
	sign := func(kind, target string, exp time.Time) string {
		s, err := signROToken(rokey, roTokenPayload{ProductID: w.pid, Kind: kind, TargetID: target, Exp: exp.Unix()})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	gone := sign("inbox", "al-1", time.Now().Add(-time.Hour))
	gk, _ := w.srv.answerKey(gone, qa)
	code, out = w.post(gone, alForm(gk, "1", "", "Budi"))
	refused("an expired token", code, out, 410, "expired-link")
	card := sign("task", "al-1", time.Now().Add(time.Hour))
	ck, _ := w.srv.answerKey(card, qa)
	code, out = w.post(card, alForm(ck, "1", "", "Budi"))
	refused("a card's token with its own key", code, out, 403, "forbidden")
	none := sign("inbox", "al-none", time.Now().Add(time.Hour))
	nk, _ := w.srv.answerKey(none, qa)
	code, out = w.post(none, alForm(nk, "1", "", "Budi"))
	refused("an unknown item", code, out, 404, "not-found")
	// the body
	code, out = w.post(tok, ok, "Content-Type", "application/json")
	refused("a JSON body", code, out, 415, "bad-type")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/ro/"+tok+"/answer?"+ok.Encode(), strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+req.Host)
	w.srv.routes().ServeHTTP(rec, req)
	refused("fields in the query string", rec.Code, nil, 403, "")
	code, out = w.post(tok, alForm(key, "1", strings.Repeat("x", 70<<10), "Budi"))
	refused("a body over 64 KiB", code, out, 413, "too-large")
	// the name: one message, whatever is wrong with it
	var nameMsg string
	for _, n := range []string{"", "budi@example.test", testEmail, "Operator GAOS", "admin", "si_admin-1", "GAOS", strings.Repeat("a", 65), "Büdi", "ｏｐｅｒａｔｏｒ", "<b>x</b>", "-budi"} {
		code, out := w.post(tok, alForm(key, "1", "", n))
		refused("the name "+n, code, out, 422, "bad-name")
		if msg, _ := out["message"].(string); nameMsg == "" {
			nameMsg = msg
		} else if msg != nameMsg || out["field"] != "name" {
			t.Errorf("the name %q got its own message %q", n, msg)
		}
	}
	for _, n := range []string{"Budi", "Administrasi 2", "O'Neil Jr.", "qa_dev-7"} {
		if !answerName.MatchString(n) || answerNotMe.MatchString(n) {
			t.Errorf("the honest name %q is refused", n)
		}
	}
	// the choice, the note, a secret
	for _, c := range []string{"", "0", "3x", "5", "-1", "9"} {
		code, out := w.post(tok, alForm(key, c, "", "Budi"))
		refused("the choice "+c, code, out, 422, "bad-choice")
	}
	code, out = w.post(tok, alForm(key, "1", strings.Repeat("é", 4001), "Budi"))
	refused("a note of 4001 characters", code, out, 422, "bad-text")
	var logs bytes.Buffer
	log.SetOutput(&logs)
	const secret = "ghp_0123456789abcdefghijABCDEFGHIJ012345"
	code, out = w.post(tok, alForm(key, "1", "token: "+secret, "Budi"))
	log.SetOutput(os.Stderr)
	refused("a note with a secret", code, out, 422, "secret")
	if out["field"] != "text" || strings.Contains(logs.String(), secret) || !strings.Contains(logs.String(), " secret peer=") {
		t.Errorf("the secret refusal names field %v, or its log line is wrong: %s", out["field"], logs.String())
	}
	// other methods
	for _, m := range []string{"GET", "PUT", "DELETE", "PATCH"} {
		rec := httptest.NewRecorder()
		w.srv.routes().ServeHTTP(rec, httptest.NewRequest(m, "/ro/"+tok+"/answer", nil))
		if rec.Code == 200 {
			t.Errorf("%s answered 200", m)
		}
	}
	// a store that is replaying refuses the write, and the page is told to try again
	w.st.mu.Lock()
	last := w.st.events[len(w.st.events)-1].Seq
	w.st.mu.Unlock()
	if _, err := w.st.Replay(t.Context(), last); err != nil {
		t.Fatal(err)
	}
	code, out = w.post(tok, ok)
	if _, err := w.st.Replay(t.Context(), -1); err != nil {
		t.Fatal(err)
	}
	refused("a replaying store", code, out, 503, "unavailable")
	// past its deadline
	tokLate, keyLate := w.link("al-late")
	w.expire("al-late")
	if code, out := w.post(tokLate, alForm(keyLate, "1", "", "Budi")); code != 409 || out["error"] != "expired" {
		t.Errorf("an item past its deadline answered %d %v", code, out)
	}
	// answered in the back office first: 409, and the operator's account is never shown
	tokBO, keyBO := w.link("al-bo")
	if _, err := w.st.AnswerExternal(t.Context(), w.pid, "al-bo", ExternalAnswer{Choice: 1, Text: "ya", By: AnswerSource{Kind: SourceKindGAOS, Client: ClientBackOffice, Actor: testEmail}}); err != nil {
		t.Fatal(err)
	}
	if code, out := w.post(tokBO, alForm(keyBO, "1", "ya", testEmail)); code != 409 || out["error"] != "answered" {
		t.Errorf("an item answered in the back office answered %d %v", code, out)
	}
	page, poll := w.get("/ro/"+tokBO).Body.String(), w.get("/ro/"+tokBO+"/timeline").Body.String()
	if strings.Contains(page, testEmail) || strings.Contains(poll, testEmail) || !strings.Contains(poll, `"detail":"Approve · di GAOS"`) || !strings.Contains(poll, `"note":"ya"`) {
		t.Errorf("the journey of a back-office answer names the account or lacks the answer: %s", poll)
	}
	// the 31st request of a minute from one source
	var last429 int
	for i := 0; i < 31; i++ {
		last429, out = w.post(tok, alForm("", "1", "", "Budi"), "X-Real-IP", "203.0.113.9")
	}
	if last429 != 429 || out["error"] != "limited" {
		t.Errorf("the 31st request answered %d %v; want 429 limited", last429, out)
	}
	// and after all of it, the honest answer still works
	if code, out := w.post(tok, ok); code != 200 || out["ok"] != true {
		t.Errorf("the honest answer answered %d %v", code, out)
	}
}
